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
BATCH_BUDGET = 1200  # Leave 10 minutes for variation below the 30-minute Go timeout.
# Darwin arm64 runner seconds from release preflight 50096725033, rounded up
# after allowing for the larger T2 inventory and the measured Linux cost of its new cases.
# Quota also allows for the Linux cost of the retention cases, and scanruntime for
# the container case that took 425 seconds in run 52505480195.
PACKAGE_WEIGHTS = {
    "cmd/agentdeck": 4600,
    "internal/usage": 5300,
    "internal/quota": 2750,
    "internal/backup": 3000,
    "internal/scanruntime": 5800,
    "internal/store": 1650,
    "internal/desktop": 1050,
    "cmd/agentdeck-perf": 650,
    "internal/session": 400,
    "internal/sessionorigin": 280,
    "internal/provider": 250,
    "internal/doctor": 125,
    "internal/telemetry": 145,
    "internal/extension": 63,
    "internal/ingest": 85,
    "internal/installation": 27,
    "internal/platform": 14,
    "tools/genprices": 13,
}
# Linux runner seconds from CI run 49866474351, with heavy packages recalibrated
# from run 52467763982. Scanruntime and store use the complete run 52505480195;
# quota adds the retention cases measured in run 52505655010.
# Release preflight uses its own runner weights.
LINUX_PACKAGE_WEIGHTS = {
    "internal/usage": 7800,
    "cmd/agentdeck": 5600,
    "internal/quota": 3400,
    "internal/backup": 3000,
    "internal/scanruntime": 5900,
    "internal/store": 2300,
    "internal/desktop": 1350,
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
# Spread the longest observed cases in each Linux package across its batches.
# Refresh these rounded estimates from the per-batch timing summaries. Cases share
# a batch only when a package has more entries than shards. Plans report unused weights.
LINUX_LONG_CASE_WEIGHTS = {
    "cmd/agentdeck": {
        "TestOnlyWritingCommandsUpgradeOldState": 910,
        "TestRunWithUnreadableSourceIsExactOnlyWhenProvenUnchanged": 360,
        "TestWatchFollowsHiddenAndReturningSources": 115,
        "TestUsageOnlyWatchUpgradesOnceAndThenLeavesTheSessionsAlone": 110,
    },
    "internal/backup": {
        "TestRestoreRejectsInvalidOriginState": 265,
        "TestRestoreRejectsMismatchedStorageClaims": 250,
        "TestAntigravityProofPortable": 175,
        "TestBackupRestoreRejectsInvalidSourceRowEvidence": 160,
        "TestLogicalRecordPages": 150,
    },
    "internal/desktop": {
        "TestServingBootstrapKeepsTheSlotsEvidence": 95,
        "TestServingColdReadAfterAProvenZero": 65,
    },
    "internal/quota": {
        "TestSampleClaudeAccountWriteGate": 1050,
        "TestAntigravitySuspendedBaseline": 330,
        "TestQuotaRetentionProjection": 175,
        "TestSampleClaudePrunedResetReachesFinish": 90,
        "TestQuotaDeliveryRefusesRebind": 65,
        "TestSampleClaudeEndpointSourceSelection": 65,
        "TestClaudeScheduleExpiredRetainedWindowsStopFastRetries": 55,
    },
    "internal/scanruntime": {
        "TestServingWithdrawsAReplacedContainer": 430,
        "TestUnlistedDirectoryBesideSourceOfItsName": 210,
        "TestSourcePathChangesAgreeAcrossScans": 170,
        "TestServingProvesContainersBeforePublishing": 170,
        "TestDatabaseEmptyCandidateNeedsItsContainer": 155,
        "TestDatabaseCallsAreCancelable": 150,
        "TestDatabaseSliceYieldsToWhatWaits": 85,
        "TestRoundsBackfillRequestFactsOnce": 80,
    },
    "internal/store": {
        "TestVersionChecksDuringAnotherUpgrade": 120,
        "TestHistoricalReadmissionBoundedWithoutStarvation": 90,
        "TestI3OwnershipLegacyEvidence": 85,
    },
    "internal/usage": {
        "TestLogicalRecordPages": 230,
        "TestUsageAdapterConformance": 220,
        "TestLogicalUsageChangesAmountsOnlyByProof": 145,
        "TestCompressedHistoryCancellationResumesWithoutOpeningCommittedFiles": 135,
        "TestRecognitionAntigravityUnknownPrefixColdParity": 130,
        "TestClaudeReplayKeepsConflictingRevisionsPending": 118,
        "TestLogicalUsageRefusesUnidentifiedRecords": 102,
        "TestCodexParserRevisionKeepsUnprovedRecords": 92,
    },
}
# Prioritize measured Darwin outliers. Until the first post-T2 arm64 run,
# use conservative Linux CI timings for T2 and quota retention cases absent from the Darwin logs.
# Refresh this table from the complete Darwin timing summaries.
MACOS_LONG_CASE_WEIGHTS = {
    "cmd/agentdeck": {
        "TestOnlyWritingCommandsUpgradeOldState": 650,
        "TestRunWithUnreadableSourceIsExactOnlyWhenProvenUnchanged": 365,
        "TestWatchFollowsHiddenAndReturningSources": 130,
        "TestIsolatedEndToEndFlow": 120,
        "TestAntigravityACPUnreadableRootWarningsDoctorWatchAndPrivacy": 105,
    },
    "cmd/agentdeck-perf": {
        "TestAppendDrivesExactIngestCounters": 370,
        "TestBatchTemplateStartIsANoOpAndBindsTheSourceTree": 180,
    },
    "internal/backup": {
        "TestRestoreRejectsInvalidOriginState": 400,
        "TestRestoreRejectsMismatchedStorageClaims": 280,
        "TestAntigravityProofPortable": 205,
        "TestAntigravityProofAcceptancePersistenceBackup": 185,
    },
    "internal/quota": {
        "TestSampleClaudeAccountWriteGate": 700,
        "TestAntigravitySuspendedBaseline": 330,
        "TestQuotaRetentionProjection": 175,
        "TestSampleClaudePrunedResetReachesFinish": 75,
        "TestSampleClaudeEndpointSourceSelection": 75,
    },
    "internal/scanruntime": {
        "TestServingWithdrawsAReplacedContainer": 430,
        "TestUnlistedDirectoryBesideSourceOfItsName": 210,
        "TestServingProvesContainersBeforePublishing": 190,
        "TestSourcePathChangesAgreeAcrossScans": 180,
        "TestDatabaseEmptyCandidateNeedsItsContainer": 170,
        "TestDatabaseCallsAreCancelable": 165,
        "TestDatabaseFailureIsVisibleToTheRequest": 165,
        "TestSweepRequestWaitsForItsOwnSweep": 125,
        "TestDatabaseSliceYieldsToWhatWaits": 110,
        "TestRoundsBackfillRequestFactsOnce": 90,
        "TestRoundsReportHiddenSourceOfReadableIndex": 90,
        "TestServingBatchesAdmitOnlyBodies": 85,
    },
    "internal/store": {
        "TestVersionChecksDuringAnotherUpgrade": 130,
        "TestHistoricalReadmissionBoundedWithoutStarvation": 125,
        "TestI3OwnershipLegacyEvidence": 95,
    },
    "internal/usage": {
        "TestLogicalRecordPages": 250,
        "TestUsageAdapterConformance": 240,
        "TestLogicalUsageChangesAmountsOnlyByProof": 160,
        "TestCompressedHistoryCancellationResumesWithoutOpeningCommittedFiles": 145,
        "TestRecognitionAntigravityUnknownPrefixColdParity": 140,
    },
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


def report_elapsed(directory, batches, all_timings=False):
    tests = []
    print("Race package elapsed:")
    for index, batch in enumerate(batches):
        package = batch["package"]
        planned = set(batch["tests"])
        duration = "not reported"
        completed = {}
        log = directory / f"batch-{index}.jsonl"
        with suppress(OSError):
            for record in events(log, allow_plain=True):
                elapsed, test = record.get("Elapsed"), record.get("Test")
                if (record.get("Package") != package or elapsed is None
                        or record.get("Action") not in ("pass", "fail", "skip")):
                    continue
                if not test:
                    duration = f"{elapsed:.3f}s"
                elif test in planned and CASE.fullmatch(test):
                    completed[test] = elapsed
        estimate = f", {batch['estimated_seconds']:.0f}s estimated" if "estimated_seconds" in batch else ""
        print(f"  {package}: {duration}{estimate} | {len(completed)}/{len(planned)} timed top-level tests, "
              f"total {sum(completed.values()):.3f}s")
        ranked = sorted(completed.items(), key=lambda item: (-item[1], item[0]))
        for test, elapsed in (ranked if all_timings else ranked[:5]):
            print(f"    {elapsed:.3f}s  {test}")
        tests.extend((elapsed, package, test) for test, elapsed in completed.items())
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


def report_unused_case_weights(tests, case_weights, *, platform, full_inventory):
    unused = []
    for package, weights in sorted(case_weights.items()):
        names = tests.get(PACKAGE_PREFIX + package)
        if names is None and not full_inventory:
            continue
        missing = sorted(weights.keys() - set(names or ()))
        if missing:
            unused.append(f"  {package}: {', '.join(missing)}")
    if unused:
        table = f"{platform.upper()}_LONG_CASE_WEIGHTS"
        print(f"Unused {platform} race test weights for this inventory:", *unused,
              f"Update {table} after a rename or removal.", sep="\n", file=sys.stderr)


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


def split_batches(package, names, weight, case_weights, target, limit):
    known = sorted((name for name in names if name in case_weights),
                   key=lambda name: (-case_weights[name], name))
    rest = sorted((name for name in names if name not in case_weights),
                  key=lambda name: (hashlib.sha256(name.encode()).digest(), name))
    # The known cases are part of the package total, so only the remainder is
    # estimated by count. A one-second floor keeps every unmeasured case visible.
    per_case = max(1.0, (weight - sum(case_weights[name] for name in known)) / max(1, len(rest)))
    first_count = min(max(math.ceil(weight / target), len(known)), limit)
    for count in range(first_count, limit + 1):
        groups = [[] for _ in range(count)]
        loads = [0.0] * count
        # Longest first, so each known case gets a batch of its own while any is empty.
        for name in known:
            index = min(range(count), key=lambda i: (loads[i], i))
            groups[index].append(name)
            loads[index] += case_weights[name]
        for name in rest:
            index = min(range(count), key=lambda i: (loads[i], len(groups[i]), i))
            groups[index].append(name)
            loads[index] += per_case
        if max(loads) <= BATCH_BUDGET:
            return [(load, package, sorted(group), True) for load, group in zip(loads, groups)]
    raise ValueError(f"cannot plan {package} within {BATCH_BUDGET}s per race batch across {limit} shards")


def make_shards(tests, shard_count, *, linux_ci=False, workers=1):
    require(shard_count > 0, "invalid race shard count")
    require(workers > 0, "race worker count must be positive")
    doctor = PACKAGE_PREFIX + "internal/doctor"
    if linux_ci and doctor in tests:
        tests = dict(tests)
        tests[doctor] = [name for name in tests[doctor] if name not in MAC_DOCTOR]
    package_weights = LINUX_PACKAGE_WEIGHTS if linux_ci else PACKAGE_WEIGHTS
    long_case_weights = LINUX_LONG_CASE_WEIGHTS if linux_ci else MACOS_LONG_CASE_WEIGHTS
    # Smaller Linux batches spread the slow CI samples across more shards.
    batch_target = 600 if linux_ci else 750
    batches = []
    for package, names in tests.items():
        require(names, f"no race cases remain for {package}")
        suffix = package.removeprefix(PACKAGE_PREFIX)
        weight = package_weights.get(suffix, 1)
        case_weights = long_case_weights.get(suffix, {})
        if len(names) > 1 and (suffix in SPLIT_PACKAGES or case_weights or weight > BATCH_BUDGET):
            batches.extend(split_batches(package, names, weight, case_weights, batch_target,
                                         min(len(names), shard_count)))
        else:
            weight = max(weight, case_weights.get(names[0], 0)) if len(names) == 1 else weight
            require(weight <= BATCH_BUDGET, f"{package} exceeds the {BATCH_BUDGET}s race batch budget")
            filtered = linux_ci and package == doctor
            batches.append((weight, package, sorted(names), filtered))

    shards = [{} for _ in range(shard_count)]
    shard_weights = [[] for _ in shards]
    totals = [0.0] * shard_count
    for weight, package, names, filtered in sorted(batches, key=lambda batch: (-batch[0], *batch[1:3])):
        target = min((i for i in range(shard_count) if package not in shards[i]),
                     key=lambda i: (totals[i], len(shards[i]), i))
        shards[target][package] = {"package": package, "tests": names, "filtered": filtered,
                                   "estimated_seconds": weight}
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


def execute(directory, batches, workers, *, all_timings=False):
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
    best_effort(report_elapsed, directory, batches, all_timings)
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
                if args.linux_ci:
                    report_unused_case_weights(tests, LINUX_LONG_CASE_WEIGHTS, platform="Linux",
                                               full_inventory="./..." in args.packages)
                elif build["GOOS"] == "darwin":
                    report_unused_case_weights(tests, MACOS_LONG_CASE_WEIGHTS, platform="macOS",
                                               full_inventory="./..." in args.packages)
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
                    execute(work, state["batches"], args.workers, all_timings=build["GOOS"] == "darwin")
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
