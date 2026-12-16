#!/usr/bin/env python3
"""Plan and audit CI race tests using the target platform's Go test inventory."""

import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager, suppress
import hashlib
import json
import math
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile

PACKAGE_PREFIX = "github.com/kitdine/agent-deck/"
PACKAGE_WEIGHTS = {
    "cmd/agentdeck": 2532,
    "internal/usage": 1969,
    "internal/quota": 1609,
    "internal/backup": 1478,
    "internal/scanruntime": 1241,
    "internal/store": 718,
    "internal/desktop": 495,
    "cmd/agentdeck-perf": 379,
    "internal/session": 229,
    "internal/sessionorigin": 225,
    "internal/provider": 195,
    "internal/doctor": 109,
    "internal/telemetry": 93,
    "internal/extension": 63,
    "internal/ingest": 34,
    "internal/installation": 23,
    "internal/platform": 14,
    "tools/genprices": 12,
}
# Runner seconds from Linux CI run 49866474351, rounded up after summing
# completed batches for each package. Release preflight keeps the Mac weights.
LINUX_PACKAGE_WEIGHTS = {
    "internal/usage": 3178,
    "cmd/agentdeck": 2874,
    "internal/quota": 1605,
    "internal/backup": 1205,
    "internal/scanruntime": 962,
    "internal/store": 728,
    "internal/desktop": 504,
    "cmd/agentdeck-perf": 385,
    "internal/session": 220,
    "internal/provider": 194,
    "internal/sessionorigin": 186,
    "internal/telemetry": 93,
    "internal/doctor": 77,
    "internal/extension": 69,
    "internal/ingest": 37,
    "internal/installation": 23,
    "internal/platform": 14,
    "tools/genprices": 11,
    "internal/perftrace": 3,
    "internal/sessionorigin/adapters/claudemem": 3,
    "internal/activity": 3,
    "internal/usagehook": 2,
    "internal/watch": 2,
    "internal/shellconfig": 2,
    "internal/credentialvault": 2,
    "internal/hookrefusal": 2,
    "internal/providermeta": 2,
    "internal/output": 2,
    "internal/buildinfo": 2,
    "internal/errdefs": 2,
}
SPLIT_PACKAGES = {
    "cmd/agentdeck", "internal/usage", "internal/quota", "internal/backup", "internal/scanruntime",
}
MAC_DOCTOR = frozenset({"TestDoctorIncludesLaunchServicesDiagnostic", "TestRegistrationCommandBoundsAndReaps"})
# These packages exercise short timing budgets or native system calls.
SERIAL_PACKAGES = {"internal/telemetry", "internal/doctor"}
NON_PTY = frozenset({
    "TestSessionBrowserInventedResultCheckSeparatesTitleFromResults",
    "TestCodexSessionTreeInteractiveWithoutATerminalFailsBeforeReading",
})
CASE = re.compile(r"(?:Test|Example|Fuzz)\w*")
PTY_DECLARATION = re.compile(r"^func[ \t]+(Test\w+)[ \t]*\(", re.MULTILINE)


def require(condition, message):
    if not condition:
        raise ValueError(message)


def go_output(*args):
    return subprocess.check_output([os.environ.get("GO_TEST_BIN", "go"), *args], text=True)


def context():
    build = json.loads(go_output("env", "-json", "GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS", "GOVERSION"))
    build["commit"] = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    return build


def go_test(log, *args):
    env = dict(os.environ, AGENTDECK_GO_TEST_LOG=str(log), AGENTDECK_GO_TEST_FAILURE_SUMMARY="0")
    subprocess.run(["bash", "scripts/run-go-test.sh", "-race", "-p", "1", "-json", *args],
                   env=env, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True, check=True)


def inventory_from_events(packages, events):
    tests = {package: [] for package in packages}
    ended = Counter()
    no_files = set()
    for event in events:
        package = event.get("Package")
        if package not in tests:
            require(package is None, f"unlisted package in test inventory: {package}")
            continue
        if event["Action"] == "output":
            line = event["Output"].removesuffix("\n")
            if CASE.fullmatch(line):
                tests[package].append(line)
            if line.startswith("?") and line.endswith("[no test files]"):
                no_files.add(package)
        elif event["Action"] == "pass" or event["Action"] == "skip":
            ended[package] += 1
        elif event["Action"] == "fail":
            raise ValueError(f"test inventory failed for {package}")
    require(ended == Counter({package: 1 for package in packages}), "incomplete or duplicate package inventory")
    for package, names in tests.items():
        require(len(names) == len(set(names)), f"duplicate top-level test in {package}")
        require(names or package in no_files, f"empty test inventory for {package}")
    runnable = {package: sorted(names) for package, names in tests.items() if names}
    require(runnable, "empty test inventory")
    return runnable


def events(log, *, allow_plain=False):
    with log.open(encoding="utf-8", errors="replace") as lines:
        for line in lines:
            try:
                record = json.loads(line)
            except ValueError:
                if not allow_plain:
                    raise
                record = None
            yield {"Output": line} if allow_plain and not isinstance(record, dict) else record


def best_effort(report, *args):
    try:
        return report(*args)
    except Exception as error:
        with suppress(Exception):
            name = getattr(report, "__name__", "report Go race results")
            print(f"Could not {name} ({type(error).__name__}): {error}", file=sys.stderr)


@contextmanager
def pause_workflow_commands():
    token = secrets.token_hex(16)
    line_start = True

    def write(text):
        nonlocal line_start
        if text:
            line_start = False
            sys.stderr.write(text)
            line_start = text.endswith("\n")

    try:
        print(f"::stop-commands::{token}", file=sys.stderr)
        yield write
    finally:
        if not line_start:
            print(file=sys.stderr)
        print(f"::{token}::", file=sys.stderr)


def replay_batch(package, log, error):
    failed, running, packages = set(), set(), set()
    print(f"::group::Go race output: {package}", file=sys.stderr)
    try:
        with pause_workflow_commands() as write:
            records = events(log, allow_plain=True) if log.is_file() else ({"Output": getattr(error, "stderr", "")},)
            for record in records:
                write(record.get("Output") or "")
                action, test = record.get("Action"), record.get("Test")
                name = record.get("Package") or record.get("ImportPath") or package
                if test:
                    key = f"{name} {test}"
                    if action == "run":
                        running.add(key)
                    elif action in ("pass", "fail", "skip"):
                        running.discard(key)
                        if action == "fail":
                            failed.add(key)
                elif action in ("fail", "build-fail"):
                    packages.add(name)
    finally:
        print("::endgroup::", file=sys.stderr)
    return failed, running, packages or {package}


def report_failures(batches):
    failed, running, packages = set(), set(), set()
    for package, log, error in batches:
        summary = best_effort(replay_batch, package, log, error)
        if summary:
            failed.update(summary[0])
            running.update(summary[1])
            packages.update(summary[2])
        else:
            packages.add(package)
    with pause_workflow_commands() as write:
        for label, names in (("Failed tests", failed), ("Unfinished tests", running), ("Failed packages", packages)):
            write(f"{label}:\n")
            for name in sorted(names):
                write(f"  {name}\n")


def report_elapsed(directory, batches):
    packages, tests = {}, []
    for log in sorted(directory.glob("batch-*.jsonl")):
        for record in events(log, allow_plain=True):
            elapsed, package, test = record.get("Elapsed"), record.get("Package"), record.get("Test")
            if not package or elapsed is None or record.get("Action") not in ("pass", "fail", "skip"):
                continue
            if not test:
                packages[package] = elapsed
            elif "/" not in test:
                tests.append((elapsed, package, test))
    print("Race package elapsed:")
    for batch in batches:
        package = batch["package"]
        duration = f"{packages[package]:.3f}s" if package in packages else "not reported"
        print(f"  {package}: {duration}")
    print("Slowest 10 completed top-level race tests:")
    for elapsed, package, test in sorted(tests, key=lambda entry: (-entry[0], *entry[1:]))[:10]:
        print(f"  {elapsed:.3f}s  {package}.{test}")
    sys.stdout.flush()


def report_linux_skips(directory):
    skipped = {}
    for log in sorted(directory.glob("batch-*.jsonl")):
        messages = {}
        for record in events(log, allow_plain=True):
            package, test = record.get("Package"), record.get("Test")
            if not package or not test:
                continue
            key = package, test
            action = record.get("Action")
            if action == "output":
                for line in (record.get("Output") or "").splitlines():
                    if re.match(r"^\s+[^\s:]+\.go:\d+:", line):
                        messages[key] = line.strip()
            elif action in ("pass", "fail", "skip"):
                message = messages.pop(key, "no reason recorded")
                if action == "skip":
                    skipped[key] = message
    with pause_workflow_commands() as write:
        write(f"Skipped Linux race tests: {len(skipped)}\n")
        for (package, test), message in sorted(skipped.items()):
            write(f"  {package}.{test} — {message}\n")


def inventory(log, patterns):
    packages = go_output("list", "-mod=vendor", "-race", "-p", "1", *patterns).splitlines()
    require(packages and len(set(packages)) == len(packages), "empty or duplicate Go package list")
    try:
        go_test(log, "-list", ".", *packages)
        return inventory_from_events(packages, events(log))
    except Exception as error:
        best_effort(report_failures, [("race inventory", log, error)])
        raise


def check_partition(tests, shards):
    expected = Counter({(package, name): 1 for package, names in tests.items() for name in names})
    actual = Counter((batch["package"], name) for shard in shards
                     for batch in shard for name in batch["tests"])
    require(all(shards) and actual == expected, "race shards are empty or do not cover each test exactly once")


def is_serial(package):
    return package.removeprefix(PACKAGE_PREFIX) in SERIAL_PACKAGES


def estimate_shard(weighted_packages, workers):
    lanes = [0.0] * workers
    serial = 0.0
    for package, weight in weighted_packages:
        if is_serial(package):
            serial += weight
        else:
            lane = min(range(workers), key=lanes.__getitem__)
            lanes[lane] += weight
    return max(lanes) + serial


def make_shards(tests, shard_count, *, linux_ci=False, workers=1):
    require(shard_count > 0, "invalid race shard count")
    require(workers > 0, "race worker count must be positive")
    doctor = PACKAGE_PREFIX + "internal/doctor"
    if linux_ci and doctor in tests:
        tests = dict(tests)
        tests[doctor] = [name for name in tests[doctor] if name not in MAC_DOCTOR]
    package_weights = LINUX_PACKAGE_WEIGHTS if linux_ci else PACKAGE_WEIGHTS
    # Smaller Linux batches spread the slow CI samples across more shards.
    batch_target = 600 if linux_ci else 750
    batches = []
    for package, names in tests.items():
        require(names, f"no race cases remain for {package}")
        suffix = package.removeprefix(PACKAGE_PREFIX)
        weight = package_weights.get(suffix, 1)
        if suffix in SPLIT_PACKAGES and len(names) > 1:
            count = min(math.ceil(weight / batch_target), len(names), shard_count)
            ordered = sorted(names, key=lambda name: hashlib.sha256(name.encode()).digest())
            for start in range(count):
                group = sorted(ordered[start::count])
                batches.append((weight * len(group) / len(names), package, group, True))
        else:
            filtered = linux_ci and package == doctor
            batches.append((weight, package, sorted(names), filtered))

    shards = [{} for _ in range(shard_count)]
    shard_weights = [[] for _ in shards]
    totals = [0.0] * shard_count
    for weight, package, names, filtered in sorted(batches, key=lambda batch: (-batch[0], *batch[1:3])):
        target = min((i for i in range(shard_count) if package not in shards[i]),
                     key=lambda i: (totals[i], len(shards[i]), i))
        shards[target][package] = {"package": package, "tests": names, "filtered": filtered}
        shard_weights[target].append((package, weight))
        totals[target] += weight
    result = [list(shard.values()) for shard in shards]
    check_partition(tests, result)
    return result, [estimate_shard(weights, workers) for weights in shard_weights]


def mac_selection(files, tests):
    names = [name for path in files for name in PTY_DECLARATION.findall(path.read_text())]
    require(NON_PTY <= set(names) and len(names) == len(set(names)), "ambiguous or stale Darwin PTY inventory")
    pty = set(names) - NON_PTY
    cli, doctor = (PACKAGE_PREFIX + suffix for suffix in ("cmd/agentdeck", "internal/doctor"))
    require(pty and pty <= set(tests[cli]) and MAC_DOCTOR <= set(tests[doctor]),
            "Darwin race selection does not match the Go test inventory")
    return [{"package": cli, "tests": sorted(pty), "filtered": True},
            {"package": doctor, "tests": sorted(MAC_DOCTOR), "filtered": True}]


def check_execution(batches, records):
    packages = {batch["package"] for batch in batches}
    expected = Counter({(batch["package"], name): 1 for batch in batches for name in batch["tests"]})
    started, ended, passed = Counter(), Counter(), Counter()
    require(packages and expected and len(packages) == len(batches), "empty or duplicate execution plan")
    for event in records:
        package, test, action = event.get("Package"), event.get("Test"), event["Action"]
        if package is None:
            continue
        require(package in packages, f"unplanned package executed: {package}")
        if not test:
            if action == "pass":
                passed[package] += 1
            continue
        if "/" in test:
            continue
        entry = package, test
        if action == "run":
            started[entry] += 1
        elif action in ("pass", "skip"):
            require(started[entry] == 1, f"unexpected completion for {package}.{test}")
            ended[entry] += 1
        elif action == "fail":
            raise ValueError(f"race test failed: {package}.{test}")

    require(started == expected and ended == expected,
            f"race execution differs from plan: missing={list((expected - ended).elements())}, "
            f"extra or duplicate={list((started - expected).elements())}, "
            f"missing starts={list((expected - started).elements())}, "
            f"extra completions={list((ended - expected).elements())}")
    require(passed == Counter({package: 1 for package in packages}), "missing or duplicate package success")


def execute(directory, batches, workers):
    require(batches and len({batch["package"] for batch in batches}) == len(batches),
            "empty execution plan or duplicate package")
    require(workers > 0, "race worker count must be positive")

    def run_batch(batch, log):
        tests = batch["tests"]
        require(tests and len(tests) == len(set(tests)) and all(CASE.fullmatch(name) for name in tests),
                "empty or invalid race selection")
        args = ["-timeout=30m"]
        if batch["filtered"]:
            args.extend(("-run", "^(" + "|".join(re.escape(name) for name in tests) + ")$"))
        go_test(log, *args, batch["package"])
        check_execution([batch], events(log))

    def run_checked(item):
        index, batch = item
        log = directory / f"batch-{index}.jsonl"
        try:
            run_batch(batch, log)
        except Exception as error:
            with suppress(Exception):
                print(f"Race batch {batch['package']} failed.", file=sys.stderr, flush=True)
            return batch["package"], log, error
        return None

    parallel, serial = [], []
    for item in enumerate(batches):
        (serial if is_serial(item[1]["package"]) else parallel).append(item)
    with ThreadPoolExecutor(max_workers=workers) as pool:
        results = list(pool.map(run_checked, parallel))
    results.extend(run_checked(item) for item in serial)
    failures = [result for result in results if result is not None]
    if failures:
        best_effort(report_failures, failures)
    best_effort(report_elapsed, directory, batches)
    if failures:
        raise failures[0][2]


def output(key, value):
    with Path(os.environ["GITHUB_OUTPUT"]).open("a") as target:
        print(f"{key}={value}", file=target)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    subcommands = parser.add_subparsers(dest="command", required=True)
    plan = subcommands.add_parser("plan")
    plan.add_argument("--shards", type=int, required=True, choices=range(1, 9))
    plan.add_argument("--workers", type=int, default=1)
    plan.add_argument("--linux-ci", action="store_true")
    plan.add_argument("packages", nargs="*", default=["./..."])
    run = subcommands.add_parser("run")
    run.add_argument("shard", type=int, choices=range(8))
    run.add_argument("--workers", type=int, default=1)
    subcommands.add_parser("mac")
    args = parser.parse_args()

    try:
        with tempfile.TemporaryDirectory(prefix="ad-race-") as directory:
            work = Path(directory)
            build = context()
            log = work / "inventory.jsonl"
            if args.command == "plan":
                require(not args.linux_ci or build["GOOS"] == "linux", "CI race inventory requires Linux")
                tests = inventory(log, args.packages)
                shards, totals = make_shards(tests, args.shards, linux_ci=args.linux_ci, workers=args.workers)
                output("indices", json.dumps(list(range(args.shards))))
                for index, (batches, weight) in enumerate(zip(shards, totals)):
                    state = {"shard": index, "build": build, "batches": batches}
                    output(f"shard_{index}", json.dumps(state, separators=(",", ":")))
                    print(f"Shard {index}: {sum(len(batch['tests']) for batch in batches)} tests, "
                          f"{weight:.0f}s estimated")
            elif args.command == "run":
                state = json.loads(os.environ["RACE_PLAN"])
                require(state["shard"] == args.shard and state["build"] == build,
                        "race inventory belongs to another shard, platform, toolchain or commit")
                try:
                    execute(work, state["batches"], args.workers)
                finally:
                    if build["GOOS"] == "linux":
                        best_effort(report_linux_skips, work)
                output(f"shard_{args.shard}", "success")
            else:
                require(build["GOOS"] == "darwin", "Mac race requires the Darwin test inventory")
                tests = inventory(log, ("./cmd/agentdeck", "./internal/doctor"))
                files = sorted(Path("cmd/agentdeck").glob("*_pty_darwin_test.go"))
                execute(work, mac_selection(files, tests), 1)
                output("mac_race", "success")
    except subprocess.CalledProcessError as error:
        status = error.returncode if error.returncode > 0 else 128 - error.returncode
        parser.exit(status, f"race checks failed: {error}\n")
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.exit(1, f"race checks failed: {error}\n")


if __name__ == "__main__":
    main()
