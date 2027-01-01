"""Isolated quota fixture orchestration and A8 observation collection."""

import argparse
import ctypes
from contextlib import nullcontext
from datetime import datetime, timedelta, timezone
import fcntl
from functools import cache
import hashlib
import json
import os
from pathlib import Path
import plistlib
import pwd
import re
import secrets
import shutil
import sqlite3
import signal
import stat
import subprocess
import sys
import tempfile
import time

SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))
from macos_widget_acceptance import LSREGISTER, PLUGIN, digest, hosts, physical, require, run, verified_signature
from quota_native_evidence import adjudicate_withdrawal, collect_findings, live_pause, sleep_duration
from quota_native_matrix import BASELINES, RESTART_DOWNTIME, baseline_state, full_refresh, reload_binding


REPO = SCRIPTS.parent
TIMELINE = REPO / "cmd/agentdeck/testdata/quota-native-timeline.json"
PREFIX = "agentdeck-menubar-acceptance."
ID_PREFIX = "com.kitdine.agentdeck.acceptance.quota."
KIND = "com.kitdine.agentdeck.acceptance.widget.quota"
SNAPSHOT = "desktop-snapshot-v1.json"
RECEIPTS = "quota-visibility-v1.json"
FAULT = "quota-delivery-fault-v1"
LOCK = "quota-authorization-v1.lock"
DRAFT = re.compile(r"quota-snapshot-v1\.(claude|codex|antigravity)\.[1-9][0-9]*\.json")
FAULTS = {
    "none": set(),
    "snapshot-write": {"snapshot"},
    "deny-write": {"deny"},
    "approval-write": {"approval"},
    "all-writes": {"snapshot", "deny"},
    "all-channels": {"snapshot", "deny", "fault"},
}
CLOCK = "acceptance-clock.json"
CONTROL = "quota-acceptance-control.json"
LEGACY_ARCHIVE = "000-legacy-snapshot.json"
SYSTEM = {"PATH": "/usr/bin:/bin", "LANG": "en_US_POSIX", "LC_ALL": "en_US_POSIX",
          "DEVELOPER_DIR": "/Applications/Xcode.app/Contents/Developer"}


@cache
def boot_session():
    # This identifies a boot, not the machine. Native commands are separate
    # processes, so a reboot between commands cannot reuse a cached ID.
    if sys.platform != "darwin":
        return None
    buffer = ctypes.create_string_buffer(64)
    size = ctypes.c_size_t(len(buffer))
    if ctypes.CDLL(None).sysctlbyname(b"kern.bootsessionuuid", buffer, ctypes.byref(size), None, 0) == 0:
        return buffer.value.decode("ascii") or None
    return None


def stamp():
    return {"wall_ns": time.time_ns(), "boot_session": boot_session(),
            "uptime_ns": time.clock_gettime_ns(time.CLOCK_UPTIME_RAW) if hasattr(time, "CLOCK_UPTIME_RAW") else None,
            "continuous_ns": time.clock_gettime_ns(time.CLOCK_MONOTONIC_RAW) if hasattr(time, "CLOCK_MONOTONIC_RAW") else None}


def file_id(path, directory=True):
    info = path.lstat()
    require(info.st_uid == os.geteuid() and not path.is_symlink(), f"Unowned or linked path: {path}")
    if directory:
        physical(path)
        require(stat.S_IMODE(info.st_mode) == 0o700, f"Expected mode 0700: {path}")
    else:
        require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1
                and stat.S_IMODE(info.st_mode) == 0o600, f"Unsafe file: {path}")
    return {"device": info.st_dev, "inode": info.st_ino}


def run_roots(manifest):
    paths = {".", "home", "home/.agentdeck-dev", "home/app-group", "home/bin", "events", "tmp"}
    require(set(manifest["roots"]) == paths, "Unexpected run root inventory")
    for name, expected in manifest["roots"].items():
        if name == "home/.agentdeck-dev" and manifest.get("parked"):
            yield "home/.agentdeck-dev-parked", expected
        else:
            yield name, expected


def read(path, limit=8 << 20):
    try:
        expected = file_id(path, False)
    except FileNotFoundError:
        return None
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as reader:
        info = os.fstat(fd)
        require((info.st_dev, info.st_ino) == (expected["device"], expected["inode"]),
                f"Replaced file: {path}")
        data = reader.read(limit + 1)
    require(len(data) <= limit, f"File exceeds fixture limit: {path}")
    return data


def document(path):
    data = read(path)
    require(data is not None, f"Missing fixture file: {path}")
    return json.loads(data)


def new_json(path, value):
    with path.open("xb") as output:
        output.write(json.dumps(value, sort_keys=True).encode() + b"\n")


def replace(path, data, expected_id):
    """Replace a previously recorded file or claim an unoccupied name."""
    with tempfile.NamedTemporaryFile(dir=path.parent, prefix=".quota-stage-", delete=False) as output:
        temp = Path(output.name)
        try:
            output.write(data)
            output.flush()
            os.fsync(output.fileno())
            if expected_id is None:
                os.link(temp, path, follow_symlinks=False)
                temp.unlink()
            else:
                require(file_id(path, False) == expected_id, f"Fixture file replaced: {path}")
                os.replace(temp, path)
        finally:
            temp.unlink(missing_ok=True)
    return file_id(path, False)


def write_control(run_dir, path, value, book):
    prior = book.get(str(path.relative_to(run_dir)))
    actual = replace(path, json.dumps(value, sort_keys=True).encode() + b"\n", prior)
    book[str(path.relative_to(run_dir))] = actual


def admit_identity(app, extension, team, group, kind, real_container_exists):
    match = re.fullmatch(re.escape(ID_PREFIX) + r"([a-z0-9]{12})", app)
    require(match and extension == app + ".widget" and kind == KIND + "." + match[1], "Wrong isolated App, extension or Widget kind")
    require(re.fullmatch("[A-Z0-9]{10}", team) and group == team + ".group." + app,
            "Wrong isolated App Group or signing team")
    require(not real_container_exists, "A production App Group container exists for this team")
    return match[1]


def signed_artifact(path, expected_marker):
    bin_path = path / "Contents/MacOS" / plistlib.loads((path / "Contents/Info.plist").read_bytes())["CFBundleExecutable"]
    require(bin_path.resolve(strict=True) == bin_path and bin_path.parent == path / "Contents/MacOS",
            "Unexpected signed executable location")
    require(expected_marker in bin_path.read_bytes(), f"Debug quota fixture marker absent: {path}")
    return verified_signature(path, environment=SYSTEM, deep=True)


def artifact_digest(app):
    result = hashlib.sha256()
    for item in sorted(app.rglob("*")):
        info = item.lstat()
        name = str(item.relative_to(app))
        if item.is_symlink():
            require(item.resolve(strict=True).is_relative_to(app), f"Bundle link escaped: {name}")
            payload = os.readlink(item)
        elif stat.S_ISDIR(info.st_mode):
            payload = ""
        else:
            require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1, f"Unsafe bundle entry: {name}")
            with item.open("rb") as source:
                payload = hashlib.file_digest(source, "sha256").hexdigest()
        result.update(json.dumps([name, info.st_mode, payload]).encode())
    return result.hexdigest()


def clean_candidate(expected):
    git = ["git", "-C", REPO]
    candidate = run(*git, "rev-parse", "HEAD", env=SYSTEM, capture_output=True).stdout.decode().strip()
    require(expected == candidate and not run(*git, "status", "--porcelain", env=SYSTEM, capture_output=True).stdout,
            "Fixture acceptance requires the clean exact candidate")
    return candidate


def build_facts(app, revision):
    plug = app / "Contents/PlugIns/AgentDeckWidget.appex"
    executables = {
        "app": app / "Contents/MacOS/AgentDeck",
        "widget": plug / "Contents/MacOS/AgentDeckWidget",
        "helper": app / "Contents/Helpers/agentdeck",
    }
    result = {"version": 1, "candidate": revision, "unsigned_bundle_sha256": artifact_digest(app)}
    for name, path in executables.items():
        require(path.is_file() and path.resolve(strict=True) == path and path.is_relative_to(app),
                f"Missing physical build output: {name}")
        with path.open("rb") as source:
            result[name] = hashlib.file_digest(source, "sha256").hexdigest()
    return result


def record_build(args):
    revision = clean_candidate(args.candidate)
    app = Path(args.debug_app)
    out = Path(args.out)
    require(app.is_absolute() and app.resolve(strict=True) == app and app.name == "AgentDeck.app",
            "Expected the physical build output")
    require(out.is_absolute() and out.parent.resolve(strict=True) == out.parent and not os.path.lexists(out),
            "Build receipt needs an unoccupied physical output path")
    new_json(out, build_facts(app, revision))


def check_build_receipt(source, revision, receipt):
    facts = document(receipt)
    expected = build_facts(source, revision)
    require(facts == expected, "Debug App, extension and helper must all match the same candidate build receipt")
    return expected


def prepare_bundle(args):
    """Make a fresh signed Debug copy from a separately built artifact."""
    revision = clean_candidate(args.candidate)
    source = Path(args.debug_app)
    target = Path(args.out)
    identity = os.environ.get("AGENTDECK_QUOTA_FIXTURE_SIGN_IDENTITY", "").strip()
    require(identity and not identity.startswith("-") and re.fullmatch("[A-Z0-9]{10}", args.team),
            "A dedicated team signing identity is required")
    require(source.resolve(strict=True) == source and source.name == "AgentDeck.app",
            "Expected physical Debug AgentDeck.app source")
    require(target.is_absolute() and target.parent.resolve(strict=True) == target.parent
            and target.name == "AgentDeck.app" and not os.path.lexists(target), "Use an unoccupied physical output path")
    plug = Path("Contents/PlugIns/AgentDeckWidget.appex")
    allowed = ((source, "AgentDeck", b"agentdeck-debug-quota-native-host-v1"),
               (source / plug, "AgentDeckWidget", b"agentdeck-debug-quota-native-widget-v1"))
    require(all((bundle / "Contents/MacOS" / tool).resolve(strict=True).is_relative_to(source)
                and marker in (bundle / "Contents/MacOS" / tool).read_bytes()
                for bundle, tool, marker in allowed), "Release or mismatched fixture artifact")
    require(b"seed-quota-fixture" in (source / "Contents/Helpers/agentdeck").read_bytes(),
            "Debug App must embed the tagged Go helper")
    go = shutil.which("go")
    require(go, "Go is required to inspect the fixture helper's embedded revision")
    revision_info = run(go, "version", "-m", source / "Contents/Helpers/agentdeck",
                        capture_output=True, text=True).stdout
    require(f"build\tvcs.revision={revision}" in revision_info and "build\tvcs.modified=false" in revision_info,
            "Fixture helper was built from a different or modified revision")
    facts = check_build_receipt(source, revision, Path(args.build_receipt))
    token = secrets.token_hex(6)
    app_id = ID_PREFIX + token
    group = args.team + ".group." + app_id
    account_groups = Path(pwd.getpwuid(os.geteuid()).pw_dir) / "Library/Group Containers"
    real_group = account_groups / (args.team + ".group.com.kitdine.agentdeck")
    admit_identity(app_id, app_id + ".widget", args.team, group, KIND + "." + token, os.path.lexists(real_group))
    require(not os.path.lexists(account_groups / group), "Proposed test group is already occupied")
    target.mkdir(mode=0o700)
    run("/usr/bin/ditto", source, target, env=SYSTEM)
    require(build_facts(target, revision) == facts, "Debug App changed while copying")
    sign = ("/usr/bin/codesign", "--force", "--timestamp=none", "--sign", identity)
    run(*sign, target / "Contents/Helpers/agentdeck", env=SYSTEM, capture_output=True)
    for framework in (target / "Contents/Frameworks").iterdir():
        if framework.suffix in {".framework", ".dylib"}:
            run(*sign, framework, env=SYSTEM, capture_output=True)
    for bundle, identifier, template in ((target / plug, app_id + ".widget", "AgentDeckWidget"),
                                          (target, app_id, "AgentDeck")):
        plist = bundle / "Contents/Info.plist"
        values = plistlib.loads(plist.read_bytes())
        values["CFBundleIdentifier"] = identifier
        values["CFBundleDisplayName"] = "AgentDeck Quota Fixture"
        values["AgentDeckAppGroupIdentifier"] = group
        values["AgentDeckQuotaFixtureCandidate"] = revision
        values["AgentDeckQuotaFixtureWidgetKind"] = KIND + "." + token
        plist.write_bytes(plistlib.dumps(values))
        entitlement = REPO / f"apps/macos/{template}.entitlements"
        with tempfile.NamedTemporaryFile(prefix="quota-entitlement-") as file:
            file.write(entitlement.read_bytes().replace(b"$(AGENTDECK_APP_GROUP)", group.encode()))
            file.flush()
            run(*sign, "--entitlements", file.name, bundle, env=SYSTEM, capture_output=True)
    fingerprint = artifact_digest(target)
    candidate_identity(target, fingerprint, revision)
    print(json.dumps({"app": str(target), "sha256": fingerprint, "test_bundle": app_id, "test_group": group}))


def candidate_identity(app, expected_digest, candidate):
    require(app.resolve(strict=True) == app and app.name == "AgentDeck.app", "Use a physical signed AgentDeck.app")
    extension = app / "Contents/PlugIns/AgentDeckWidget.appex"
    require(list((app / "Contents/PlugIns").iterdir()) == [extension], "Expected a single dedicated extension")
    require(artifact_digest(app) == expected_digest, "Bundle digest differs from the recorded candidate")
    info = plistlib.loads((app / "Contents/Info.plist").read_bytes())
    widget = plistlib.loads((extension / "Contents/Info.plist").read_bytes())
    require(not info.get("LSEnvironment") and not widget.get("LSEnvironment"), "Bundle contains launch environment")
    require(info.get("AgentDeckQuotaFixtureCandidate") == candidate == widget.get("AgentDeckQuotaFixtureCandidate"),
            "Signed fixture parts do not name the exact candidate")
    kind = info.get("AgentDeckQuotaFixtureWidgetKind")
    require(kind == widget.get("AgentDeckQuotaFixtureWidgetKind"), "Signed fixture parts declare different kinds")
    require(info.get("CFBundleExecutable") == "AgentDeck" and widget.get("CFBundleExecutable") == "AgentDeckWidget",
            "Unexpected fixture executable")
    team, app_rights = signed_artifact(app, b"agentdeck-debug-quota-native-host-v1")
    widget_team, widget_rights = signed_artifact(extension, b"agentdeck-debug-quota-native-widget-v1")
    group = info.get("AgentDeckAppGroupIdentifier")
    require(group == widget.get("AgentDeckAppGroupIdentifier") and team == widget_team and
            app_rights.get("com.apple.security.application-groups") == [group] and
            widget_rights.get("com.apple.security.application-groups") == [group] and
            widget_rights.get("com.apple.security.app-sandbox") is True, "Signing entitlements do not isolate the pair")
    actual_home = Path(pwd.getpwuid(os.geteuid()).pw_dir).resolve(strict=True)
    groups = actual_home / "Library/Group Containers"
    prod = groups / (team + ".group.com.kitdine.agentdeck")
    run_id = admit_identity(info["CFBundleIdentifier"], widget["CFBundleIdentifier"], team, group,
                            kind, os.path.lexists(prod))
    helper = app / "Contents/Helpers/agentdeck"
    require(helper.resolve(strict=True) == helper and b"seed-quota-fixture" in helper.read_bytes(),
            "Expected the tagged fixture helper")
    return run_id, groups / group, info["CFBundleIdentifier"]


def bundle_inode(path):
    physical(path)
    value = path.lstat()
    return {"device": value.st_dev, "inode": value.st_ino}


def verify_registered_bundle(run_dir, manifest):
    app = run_dir / "AgentDeck.app"
    extension = app / "Contents/PlugIns/AgentDeckWidget.appex"
    require(bundle_inode(app) == manifest["app_id"] and bundle_inode(extension) == manifest["extension_id"],
            "Fixture App or extension directory was replaced")
    require(artifact_digest(app) == manifest["digest"], "Fixture artifact digest changed")
    return app


def checked_run(run_dir):
    require(run_dir.is_absolute() and run_dir.parent == Path("/private/tmp")
            and re.fullmatch(re.escape(PREFIX) + r"[a-z0-9]{12}", run_dir.name), "Invalid run reference")
    physical(run_dir)
    manifest = document(run_dir / "run.json")
    for name, expected in run_roots(manifest):
        require(file_id(run_dir / name) == expected, f"Run directory was replaced: {name}")
    if manifest.get("parked"):
        require(not os.path.lexists(run_dir / "home/.agentdeck-dev"), "Parked state root name is occupied")
    require(run_dir.name == PREFIX + manifest["run"], "Run references a different fixture")
    if manifest.get("group_id"):
        require(file_id(Path(manifest["group"])) == manifest["group_id"], "Test App Group was replaced")
    return manifest


def register(app, before=False):
    args = ["--before-registration"] if before else []
    run("/bin/bash", SCRIPTS / "check-macos-widget-registration.sh", *args, app,
        env=dict(SYSTEM, AGENTDECK_PLUGINKIT=PLUGIN))


def process_path(pid):
    library = ctypes.CDLL("/usr/lib/libproc.dylib", use_errno=True)
    buffer = ctypes.create_string_buffer(4096)
    if library.proc_pidpath(pid, buffer, len(buffer)) <= 0:
        return None
    return os.fsdecode(buffer.value)


def process_version(pid):
    library = ctypes.CDLL("/usr/lib/libproc.dylib", use_errno=True)
    buffer = ctypes.create_string_buffer(512)
    # PROC_PIDUNIQIDENTIFIERINFO contains a 16-byte UUID preceding p_uniqueid.
    if library.proc_pidinfo(pid, 17, 0, buffer, len(buffer)) < 24:
        return None
    return int.from_bytes(buffer.raw[16:24], sys.byteorder)


def recorded_process(expected, inspect=process_path, version=process_version):
    pid = expected["pid"]
    executable = inspect(pid)
    if executable is None:
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            return False
        raise RuntimeError("PID is still present without a provable executable")
    require(executable == expected["path"] and version(pid) == expected["version"],
            "PID identity changed. Keep process for inspection")
    return True


def signal_host(record, sig):
    if recorded_process(record):
        os.kill(record["pid"], sig)


def owned_host_is_quiet(host, suspended):
    if not host:
        return False
    if not recorded_process(host):
        return not suspended
    if not suspended:
        return False
    result = run("/bin/ps", "-o", "state=", "-p", str(host["pid"]), env=SYSTEM, capture_output=True)
    return result.stdout.strip().startswith(b"T") and recorded_process(host)


def seed(run_dir, manifest, index):
    require(not checked_run(run_dir).get("parked"), "Cannot seed an unavailable state root")
    app = verify_registered_bundle(run_dir, manifest)
    home = str(run_dir / "home")
    env = dict(SYSTEM, HOME=home, CFFIXED_USER_HOME=home, TMPDIR=str(run_dir / "tmp"),
               AGENTDECK_QUOTA_FIXTURE_RUN=manifest["run"], PATH=str(run_dir / "home/bin"))
    helper = app / "Contents/Helpers/agentdeck"
    return json.loads(run(helper, "seed-quota-fixture", manifest["scenario"], str(index),
                          env=env, cwd=home, capture_output=True, timeout=70).stdout)


def launch(run_dir, manifest):
    require(not checked_run(run_dir).get("parked"), "Cannot launch with an unavailable state root")
    app = verify_registered_bundle(run_dir, manifest)
    require(not hosts(manifest["bundle"]), "Test host identity already running")
    register(app)
    identifier = manifest["run"]
    executable = app / "Contents/MacOS/AgentDeck"
    home = run_dir / "home"
    env = dict(SYSTEM, HOME=str(home), CFFIXED_USER_HOME=str(home), TMPDIR=str(run_dir / "tmp"),
               AGENTDECK_TEST_HOME=str(home).removeprefix("/private"), AGENTDECK_QUOTA_FIXTURE_RUN=identifier)
    with tempfile.NamedTemporaryFile(dir=run_dir / "events", prefix="host-", delete=False) as log:
        started = stamp()
        proc = subprocess.Popen([executable], env=env, cwd=home, stdin=subprocess.DEVNULL,
                                stdout=log, stderr=log, start_new_session=True)
        try:
            record = {"pid": proc.pid, "path": str(executable), "version": process_version(proc.pid),
                      "started": started, "identified": stamp()}
            require(record["version"] is not None and recorded_process(record),
                    "Unable to establish launched process identity")
            return record
        except BaseException:
            # The original Popen handle still names our unreaped direct child.
            # No pid obtained later from a file is used for this recovery.
            try:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=3)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=3)
            except (OSError, subprocess.SubprocessError) as error:
                manifest["unverified_child"] = {"pid": proc.pid, "rollback": str(error)}
            else:
                manifest["launch_rollback"] = {"pid": proc.pid, "returncode": proc.returncode}
            store_manifest(run_dir, manifest)
            raise


def register_fixture(run_dir, manifest, app):
    register(app, before=True)
    extension = app / "Contents/PlugIns/AgentDeckWidget.appex"
    actions = (("launch_services", (LSREGISTER, "-f", app)), ("pluginkit", (PLUGIN, "-a", extension)))
    for name, command in actions:
        manifest["registration"][name] = "attempted"
        store_manifest(run_dir, manifest)
        run(*command, env=SYSTEM, capture_output=True)
        manifest["registration"][name] = "complete"
        store_manifest(run_dir, manifest)


def unregister_fixture(run_dir, manifest, app):
    extension = app / "Contents/PlugIns/AgentDeckWidget.appex"
    failures = []
    actions = (("pluginkit", (PLUGIN, "-r", extension)), ("launch_services", (LSREGISTER, "-u", app)))
    for name, command in actions:
        if manifest["registration"].get(name) not in {"attempted", "complete"}:
            continue
        try:
            verify_registered_bundle(run_dir, manifest)
            if name == "pluginkit":
                register(app, before=True)
            run(*command, env=SYSTEM, capture_output=True)
        except (RuntimeError, OSError, subprocess.SubprocessError) as error:
            failures.append(f"{name}: {error}")
        else:
            manifest["registration"][name] = "rolled_back"
        finally:
            store_manifest(run_dir, manifest)
    return failures


def activate_fixture(run_dir, manifest, app):
    try:
        register_fixture(run_dir, manifest, app)
        manifest["host"] = launch(run_dir, manifest)
        store_manifest(run_dir, manifest)
    except BaseException as error:
        failures = cleanup_fixture(run_dir, manifest, app)
        if failures:
            error.add_note("Unfinished fixture rollback: " + "; ".join(failures))
        raise


def receipt_channels(before, after):
    if after is None:
        return {"deny", "approval"}
    try:
        old = json.loads(before)["clients"] if before is not None else {}
        new = json.loads(after)["clients"]
        channels = set()
        for name in set(old) | set(new):
            a, b = old.get(name), new.get(name)
            if a != b:
                channels.add("approval" if b and b["allowed"] else "deny")
        return channels or {"approval"}
    except (ValueError, KeyError, TypeError):
        return {"deny", "approval"}


def destinations(source, destination):
    names = {SNAPSHOT: "snapshot", FAULT: "fault", RECEIPTS: None}
    for entry in set(source.iterdir()) | {source / p.name for p in destination.iterdir()}:
        if DRAFT.fullmatch(entry.name):
            names[entry.name] = "snapshot"
    for client in ("codex", "claude", "antigravity"):
        names[f"quota-pending-v1.{client}"] = "deny"
    # Withdrawals lead. New drafts lead approval. Never construct a new receipt.
    prior = read(destination / RECEIPTS)
    current = read(source / RECEIPTS)
    for receipt in (prior, current):
        if receipt is None:
            continue
        try:
            for client, item in json.loads(receipt)["clients"].items():
                draft = f"quota-snapshot-v1.{client}.{item['publication_id']}.json"
                if item.get("allowed") is True and DRAFT.fullmatch(draft):
                    names[draft] = "snapshot"
        except (ValueError, KeyError, TypeError, AttributeError):
            continue
    order = sorted(name for name in names if name not in {RECEIPTS, FAULT})
    channels = receipt_channels(prior, current)
    if "deny" in channels:
        return [(RECEIPTS, channels), (FAULT, {"fault"})] + [(name, {names[name]}) for name in order]
    return [(name, {names[name]}) for name in order] + [(RECEIPTS, channels), (FAULT, {"fault"})]


def locked(path, expected, shared=False):
    flags = os.O_RDONLY if shared else os.O_RDWR
    fd = os.open(path, flags | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        st = os.fstat(fd)
        require({"device": st.st_dev, "inode": st.st_ino} == expected, f"Lock replaced: {path}")
        fcntl.flock(fd, (fcntl.LOCK_SH if shared else fcntl.LOCK_EX) | fcntl.LOCK_NB)
    except BaseException:
        os.close(fd)
        raise
    return os.fdopen(fd, "rb" if shared else "rb+")


def bridge(source, destination, blocked, ownership):
    physical(source)
    physical(destination)
    output = []
    source_lock = source / LOCK
    source_guard = locked(source_lock, file_id(source_lock, False), shared=True) if source_lock.exists() else nullcontext()
    with source_guard, locked(destination / LOCK, ownership[LOCK]):
        require(source_lock.exists() or not any((source / name).exists() for name in (RECEIPTS, FAULT)),
                "Quota source exists without its authorization lock")
        for name, channels in destinations(source, destination):
            left, target = source / name, destination / name
            before = read(target)
            existing = ownership.get(name)
            if before is not None:
                require(existing is not None and file_id(target, False) == existing, f"Occupied bridge file: {name}")
            else:
                require(existing is None, f"Missing owned bridge file: {name}")
            data = read(left)
            record = dict(stamp(), file=name, channels=sorted(channels), source_sha256=digest(data),
                          before_sha256=digest(before))
            if before != data:
                if channels & blocked:
                    record["error"] = "injected-channel-failure"
                elif data is None:
                    require(file_id(target, False) == existing, f"Bridge file was replaced: {name}")
                    target.unlink()
                    del ownership[name]
                else:
                    ownership[name] = replace(target, data, existing)
            after = read(target)
            record.update(readback=stamp(), destination_sha256=digest(after), bytes_match=data == after)
            if name == RECEIPTS and after is not None:
                try:
                    record["receipt_readback"] = json.loads(after)["clients"]
                except (ValueError, KeyError, TypeError):
                    record["unreadable_receipt"] = True
            if name == FAULT and after is not None:
                record["fault_readback"] = decode_fault_readback(after)
            if name == SNAPSHOT and after is not None:
                try:
                    subscription = json.loads(after)["subscription"]
                    if isinstance(subscription.get("clients"), list):
                        record["legacy_readback"] = subscription["clients"]
                except (ValueError, KeyError, TypeError, AttributeError):
                    pass
            output.append(record)
    return output


def decode_fault_readback(data):
    signed_clients = {"claude", "codex", "antigravity"}
    lines = data.splitlines(keepends=True)
    if len(lines) != 3 or any(len(line) != 57 for line in lines):
        return {}
    slots = {}
    for line in lines:
        try:
            client, state, publication, withdrawal = line.decode("ascii").split()
            if client not in signed_clients or client in slots or int(state) not in (0, 1, 2):
                return {}
            slots[client] = {"state": int(state), "publication_id": int(publication),
                             "withdrawal_sequence": int(withdrawal)}
        except (UnicodeError, ValueError):
            return {}
    return slots


def store_manifest(run_dir, manifest):
    path = run_dir / "run.json"
    expected = file_id(path, False) if path.exists() else None
    replace(path, json.dumps(manifest, sort_keys=True).encode(), expected)


def sync_bridge(run_dir, manifest, phase, blocked):
    actual = checked_run(run_dir)
    require(actual["run"] == manifest["run"], "Different fixture")
    group = Path(manifest["group"])
    stamp_path = run_dir / "events" / f"{phase}-bridge.json"
    require(not os.path.lexists(stamp_path), "Bridge step already recorded")
    try:
        output = bridge(run_dir / "home/app-group", group, blocked, manifest["group_files"])
    except (OSError, RuntimeError) as error:
        new_json(run_dir / "events" / f"{phase}-bridge-error.json", dict(stamp(), error=str(error)))
        raise
    finally:
        store_manifest(run_dir, manifest)
    new_json(stamp_path, output)
    return output


def write_widget_control(run_dir, manifest, index, action, now):
    group = Path(manifest["group"])
    payloads = {CLOCK: {"schema_version": 1, "now": now, "time_zone": "UTC"},
                CONTROL: {"version": 1, "run": manifest["run"], "step": index, "action": action}}
    for name, value in payloads.items():
        manifest["group_files"][name] = replace(group / name, json.dumps(value).encode(),
                                               manifest["group_files"].get(name))
    store_manifest(run_dir, manifest)


def wait_ack(path, process, deadline):
    while time.monotonic() < deadline:
        if not recorded_process(process):
            return None
        data = read(path)
        if data is not None:
            return json.loads(data)
        time.sleep(0.15)
    return None


def native_start(args):
    require(sys.platform == "darwin", "Native A8 requires macOS")
    candidate = clean_candidate(args.candidate)
    require(args.app is not None and args.sha256 is not None, "Provide the signed fixture --app and its build-time --sha256")
    app = Path(args.app)
    run_id, group, bundle = candidate_identity(app, args.sha256, candidate)
    require(not os.path.lexists(group), "Test App Group already exists")
    registrations = run(PLUGIN, "-m", "-A", "-D", "-vv", "-i", bundle + ".widget",
                        env=SYSTEM, capture_output=True, text=True).stdout
    require(all(not line.strip() or re.fullmatch(r"\(?0 plug-ins?\)?[.]?", line.strip())
                for line in registrations.splitlines()), "Dedicated extension identity has a prior registration")
    require(not hosts(bundle), "Test host identity is in use")
    run_dir = Path("/private/tmp") / (PREFIX + run_id)
    run_dir.mkdir(mode=0o700)
    for name in ("home", "home/.agentdeck-dev", "home/app-group", "home/bin",
                 "home/.gemini", "home/.gemini/antigravity-cli", "events", "tmp"):
        (run_dir / name).mkdir(mode=0o700)
    new_json(run_dir / "home/.gemini/antigravity-cli/settings.json", {})
    shutil.copyfile(SCRIPTS / "quota-fixture-codex.sh", run_dir / "home/bin/codex")
    (run_dir / "home/bin/codex").chmod(0o700)
    private = (".", "home", "home/.agentdeck-dev", "home/app-group", "home/bin", "events", "tmp")
    roots = {name: file_id(run_dir / name) for name in private}
    new_json(run_dir / "home/quota-native-binding.json",
             {"run": run_id, "home": roots["home"], "state": roots["home/.agentdeck-dev"]})
    work_app = run_dir / app.name
    run("/usr/bin/ditto", app, work_app, env=SYSTEM)
    candidate_identity(work_app, args.sha256, candidate)
    manifest = {"run": run_id, "roots": roots, "candidate": candidate, "digest": args.sha256,
                "scenario": args.case, "fault": args.fault, "group": str(group), "bundle": bundle,
                "step": -1, "home_files": {}, "group_files": {}, "registration": {}, "initial_fault": args.fault,
                "app_id": bundle_inode(work_app),
                "extension_id": bundle_inode(work_app / "Contents/PlugIns/AgentDeckWidget.appex")}
    store_manifest(run_dir, manifest)
    print(run_dir, flush=True)
    group.mkdir(mode=0o700)
    manifest["group_id"] = file_id(group)
    for directory in (group, run_dir):
        with (directory / LOCK).open("xb"):
            pass
    manifest["group_files"][LOCK] = file_id(group / LOCK, False)
    manifest["lock"] = file_id(run_dir / LOCK, False)
    store_manifest(run_dir, manifest)
    # An upgrade run records the old installed Widget before registering
    # or opening the new copy. Step cold activates it after that handoff.
    if args.case != "upgrade":
        prepare_step(run_dir, manifest, 0)
        activate_fixture(run_dir, manifest, work_app)


def timeline(scenario):
    fixture = json.loads(TIMELINE.read_bytes())
    return datetime.fromisoformat(fixture["anchor"]), fixture["cases"][scenario]


def prepare_step(run_dir, manifest, index):
    anchor, steps = timeline(manifest["scenario"])
    name, seconds, action = steps[index]
    home = run_dir / "home"
    now = (anchor + timedelta(seconds=seconds)).isoformat()
    write_control(run_dir, home / "clock.json", {"now": now}, manifest["home_files"])
    write_control(run_dir, home / "codex-mode.json", {"action": action}, manifest["home_files"])
    store_manifest(run_dir, manifest)
    checked_run(run_dir)
    if action == "root-restored":
        move_state(run_dir, manifest, False)
    if action not in MANUAL_ACTIONS | {"root-unavailable", "wal-uncommitted"}:
        output = seed(run_dir, manifest, index)
        new_json(run_dir / "events" / f"{index:03d}-producer.json", dict(output, observed=stamp()))
    return name, action, now


MANUAL_ACTIONS = {"manual", "old-release"}


def move_state(run_dir, manifest, park):
    active = run_dir / "home/.agentdeck-dev"
    parked = run_dir / "home/.agentdeck-dev-parked"
    source, target = (active, parked) if park else (parked, active)
    require(bool(manifest.get("parked")) != park, "Wrong state root move order")
    require(file_id(source) == manifest["roots"]["home/.agentdeck-dev"]
            and not os.path.lexists(target), "Cannot move a replaced root or overwrite an occupied path")
    # Darwin's exclusive rename prevents overwrite even if the target name
    # changes after the admission checks.
    libc = ctypes.CDLL(None, use_errno=True)
    require(libc.renamex_np(os.fsencode(source), os.fsencode(target), 0x00000004) == 0,
            "Exclusive state root rename refused")
    manifest["parked"] = park
    store_manifest(run_dir, manifest)


def begin_wal_fixture(run_dir, manifest):
    state = run_dir / "home/.agentdeck-dev"
    require(file_id(state) == manifest["roots"]["home/.agentdeck-dev"],
            "Uncommitted fixture requires the registered state root")
    path = state / "agentdeck.sqlite3"
    file_id(path, False)
    connection = sqlite3.connect(path.as_uri() + "?mode=rw", uri=True, timeout=2)
    try:
        require(connection.execute("PRAGMA journal_mode").fetchone() == ("wal",), "Fixture database is not in WAL mode")
        connection.execute("BEGIN IMMEDIATE")
        cursor = connection.execute("UPDATE settings SET value = ? WHERE key = ?", ("invalid", "quota.probe"))
        require(cursor.rowcount == 1, "Fixture needs a single existing quota.probe setting")
        return connection
    except BaseException:
        connection.close()
        raise


def native_step(run_dir, manifest, name, sample_widget=False):
    app = verify_registered_bundle(run_dir, manifest)
    anchor, steps = timeline(manifest["scenario"])
    index = manifest["step"] + 1
    require(index < len(steps) and steps[index][0] == name, "Step differs from the next registered timeline entry")
    if manifest["registration"].get("pluginkit") == "complete":
        register(app)
    baseline = BASELINES.get(manifest["scenario"])
    if baseline:
        baseline_name, client = baseline
        baseline_index = next(i for i, (label, _, _) in enumerate(steps) if label == baseline_name)
        if index > baseline_index and not manifest.get("first_publication"):
            evidence_dir = run_dir / "events"
            app_path = evidence_dir / f"{baseline_index:03d}-app.json"
            bridge_path = evidence_dir / f"{baseline_index:03d}-bridge.json"
            if app_path.exists() and bridge_path.exists():
                record = document(app_path)
                start = document(evidence_dir / f"{baseline_index:03d}-step.json").get("uptime_ns")
                value = baseline_state(client, record, document(bridge_path),
                                       [e for e in widget_events(manifest) if e.get("step") == baseline_index],
                                       start, stamp()["uptime_ns"])
            else:
                value = None
            require(value is True, "First publication for the target client is not proven. Preserve the cold-step evidence and observe its approved Widget draft before advancing.")
            manifest["first_publication"] = {"step": baseline_index, "client": client}
            store_manifest(run_dir, manifest)
    if index == 0 and manifest["scenario"] == "upgrade":
        require(read(run_dir / "events/000-upgrade.json") is not None,
                "Record the old Widget before advancing the upgrade")
        new_json(run_dir / "events/000-step.json", dict(stamp(), name=name, index=index, action="old-release"))
        manifest["step"] = index
        store_manifest(run_dir, manifest)
        return
    if manifest["scenario"] == "handoff-race" and name == "withdraw":
        prior = steps[index - 1][2].removeprefix("pause-")
        expected_provider, expected_point = prior.split("-", 1)
        require(live_pause(widget_events(manifest), expected_provider, expected_point,
                           index - 1, stamp()["uptime_ns"]),
                "Wait for a live matching provider pause; a timeout cannot authorize the next stage")
    if index == 0:
        _, seconds, action = steps[index]
        now = (anchor + timedelta(seconds=seconds)).isoformat()
    else:
        if name == "restart-after-20m":
            stopped = manifest.get("stopped_at", {})
            now_stamp = stamp()
            previously, current = stopped.get("continuous_ns"), now_stamp.get("continuous_ns")
            require(stopped.get("boot_session") and stopped["boot_session"] == now_stamp["boot_session"]
                    and isinstance(previously, int) and isinstance(current, int) and current - previously >= RESTART_DOWNTIME,
                    "Keep the App stopped for 20 real minutes before the restart observation")
        started = stamp()
        _, action, now = prepare_step(run_dir, manifest, index)
    paths = run_dir / "events"
    if index == 0:
        path = paths / "000-producer.json"
        started = (document(path).get("observed") or stamp()) if path.exists() else stamp()
    fault = manifest["fault"] if manifest["scenario"] in {"withdrawal-failure", "withdrawal-restart"} and index > 0 else "none"
    if action == "recover":
        fault = "none"
        manifest["fault"] = "none"
    if action == "deny-readback" and fault != "deny-write":
        action = "retry"
    if action == "deny-readback":
        fault = "none"
    new_json(paths / f"{index:03d}-step.json",
             dict(started, name=name, index=index, action=steps[index][2], effective_action=action))
    if action == "root-unavailable":
        move_state(run_dir, manifest, True)
    request = {"version": 1, "step": index, "action": action, "fault": fault,
               "full_refresh": full_refresh(manifest["scenario"], index, name)}
    write_widget_control(run_dir, manifest, index, action, now)
    if action not in MANUAL_ACTIONS | {"wal-uncommitted", "quit", "suspend", "restart"}:
        write_control(run_dir, run_dir / "home/host-request.json", request, manifest["home_files"])
    host = manifest.get("host")
    if action == "quit" and host:
        requested_exit = stamp()
        signal_host(host, signal.SIGTERM)
        until = time.monotonic() + 8
        while recorded_process(host) and time.monotonic() < until:
            time.sleep(0.1)
        require(not recorded_process(host), "Unable to verify fixture App exit")
        manifest["stopped_at"] = stamp()
        new_json(paths / f"{index:03d}-process.json", {
            "confirmed": True, "host": host, "signal_at": requested_exit, "exit": manifest["stopped_at"],
        })
    elif action == "suspend" and host:
        requested_suspend = stamp()
        signal_host(host, signal.SIGSTOP)
        manifest["suspended"] = True
        stop_deadline = time.monotonic() + 2
        while time.monotonic() < stop_deadline and not owned_host_is_quiet(host, True):
            time.sleep(0.05)
    elif action == "restart":
        if host:
            signal_host(host, signal.SIGCONT)
            signal_host(host, signal.SIGTERM)
            until = time.monotonic() + 8
            while recorded_process(host) and time.monotonic() < until:
                time.sleep(0.1)
        if host:
            require(not recorded_process(host), "Old fixture process still running before restart")
        write_control(run_dir, run_dir / "home/host-request.json", request, manifest["home_files"])
        if manifest["scenario"] == "upgrade" and not host:
            activate_fixture(run_dir, checked_run(run_dir), app)
            manifest = checked_run(run_dir)
        else:
            manifest["host"] = launch(run_dir, checked_run(run_dir))
        new_json(paths / f"{index:03d}-launch.json", manifest["host"])
        if name == "restart-after-20m":
            stopped = manifest["stopped_at"]
            started = manifest["host"]["started"]
            new_json(paths / f"{index:03d}-downtime.json", {
                "elapsed_ns": started["continuous_ns"] - stopped["continuous_ns"],
            })
        manifest["suspended"] = False
        host = manifest["host"]
    elif action in MANUAL_ACTIONS:
        new_json(paths / f"{index:03d}-manual.json", {"required": action, "evidence": "missing"})
    ack = None
    pending = begin_wal_fixture(run_dir, manifest) if action == "wal-uncommitted" else None
    try:
        if pending is not None:
            write_control(run_dir, run_dir / "home/host-request.json", request, manifest["home_files"])
        if host and not manifest.get("suspended") and action not in MANUAL_ACTIONS | {"quit", "suspend"}:
            ack = wait_ack(run_dir / "home" / f"host-ack-{index}.json", host, time.monotonic() + 60)
            if ack is not None:
                new_json(paths / f"{index:03d}-app.json", ack)
            elif action == "interrupt-approval" and not recorded_process(host):
                reached = any(event.get("source_operation") == "approvalWrite" and event.get("step") == index
                              for event in host_events(paths, "source-"))
                if reached:
                    new_json(paths / f"{index:03d}-process.json", {"confirmed": True, "host": host, "exit": stamp()})
    finally:
        if pending is not None:
            pending.rollback()
            pending.close()
    blocked = FAULTS[fault]
    quiet_before = stamp() if owned_host_is_quiet(host, manifest.get("suspended")) else None
    new_outputs = sync_bridge(run_dir, manifest, f"{index:03d}", blocked)
    if quiet_before is not None and owned_host_is_quiet(host, manifest.get("suspended")):
        quiet_after = stamp()
        new_json(paths / f"{index:03d}-quiet.json", {
            "opened": quiet_before["uptime_ns"], "closed": quiet_after["uptime_ns"], "observed": quiet_after,
            "pid": host["pid"], "version": host["version"],
            "source": "owned-host-suspended" if manifest.get("suspended") else "owned-host-exited",
        })
        if action == "suspend":
            new_json(paths / f"{index:03d}-process.json", {
                "confirmed": True, "host": host, "signal": "SIGSTOP",
                "signal_at": requested_suspend, "suspended": quiet_before,
            })
    if any("error" in row for row in new_outputs):
        print("Bridge recorded a channel write fault", file=sys.stderr)
    if host and not manifest.get("suspended") and action not in {"quit", "suspend"} and recorded_process(host):
        intents = [event for event in host_events(paths, "source-") if event.get("step") == index]
        requests = production_reload_requests(intents, new_outputs)
        if sample_widget or action.startswith("pause-") or action == "release-widget":
            requests.append({"id": secrets.token_hex(16), "origin": "sample"})
        if ack is not None or requests:
            write_control(run_dir, run_dir / "home/widget-reload.json",
                          {"step": index, "requests": requests}, manifest["home_files"])
    manifest["step"] = index
    store_manifest(run_dir, manifest)


def production_reload_requests(intents, rows):
    requests = []
    for event in intents:
        identity = event.get("reload_intent")
        bound = reload_binding(event, rows)
        if isinstance(identity, str) and bound is not None:
            requests.append(dict(id=identity, origin="production", **bound))
    return requests


def host_events(directory, prefix):
    return [document(path) for path in sorted(directory.glob(f"{prefix}*.json"))]


def reload_interval(fields, source, next_at=None):
    """Require closed host checkpoints and reconcile every attempted event."""
    events = fields["source_events"]
    opened = [event for event in events if event.get("reload_observation") == "opened"]
    closed = [event for event in events if event.get("reload_observation") == "closed"]
    if len(opened) != 1 or len(closed) != 1:
        quiet = fields.get("quiet") or {}
        start, end = quiet.get("opened"), quiet.get("closed")
        if (quiet.get("source") not in {"owned-host-suspended", "owned-host-exited"}
                or not all(isinstance(value, int) for value in (start, end, quiet.get("pid"), quiet.get("version"),
                                                                fields["step"].get("uptime_ns")))
                or fields.get("app")
                or not fields["step"]["uptime_ns"] <= start < end or isinstance(next_at, int) and end >= next_at):
            return None, events
        inside = [event for event in source if isinstance(event.get("uptime_ns"), int)
                  and start <= event["uptime_ns"] <= end]
        return dict(quiet, continuous_source=True), events + inside
    first, last = opened[0], closed[0]
    start, end = first.get("uptime_ns"), last.get("uptime_ns")
    counts = (first.get("reload_attempts"), last.get("reload_attempts"))
    ack = fields.get("app") or {}
    bridge = [row.get("readback", {}).get("uptime_ns") for row in fields.get("bridge", [])]
    began = fields["step"].get("uptime_ns")
    session = first.get("process_session")
    if (not session or any(row.get("process_session") != session or row.get("pid") != first.get("pid")
                           for row in (last, ack))
            or not bridge or not all(isinstance(value, int)
                    for value in (began, start, end, ack.get("uptime_ns"), *counts, *bridge))):
        return None, events
    if not began <= start <= ack["uptime_ns"] <= max(bridge) <= end or start >= end:
        return None, events
    if isinstance(next_at, int) and end >= next_at:
        return None, events
    inside = [event for event in source if isinstance(event.get("uptime_ns"), int)
              and start <= event["uptime_ns"] <= end]
    attempted = [event for event in inside if "reload_intent" in event or "reload_request" in event]
    complete = counts[1] - counts[0] == len(attempted) and all(
        event.get("process_session") == session and event.get("pid") == first.get("pid") for event in attempted)
    return {"opened": start, "closed": end, "continuous_source": complete}, events + inside


def sleep_interval(source, lower, upper):
    if not isinstance(lower, int) or not isinstance(upper, int):
        return {}
    events = [event for event in source if event.get("sleep_event") in {"will-sleep", "did-wake"}
              and isinstance(event.get("uptime_ns"), int) and lower <= event["uptime_ns"] <= upper]
    starts = [dict(event, kind="will-sleep") for event in events if event["sleep_event"] == "will-sleep"]
    ends = [dict(event, kind="did-wake") for event in events if event["sleep_event"] == "did-wake"]
    return {"start": starts[0], "end": ends[0]} if len(starts) == len(ends) == 1 else {}


def sleep_reload_interval(sleep, source, host):
    aligned, slept = sleep_duration(sleep, host)
    if aligned is not True or slept <= 0:
        return None, []
    first, last = sleep["start"], sleep["end"]
    inside = [event for event in source if isinstance(event.get("continuous_ns"), int)
              and first["continuous_ns"] <= event["continuous_ns"] <= last["continuous_ns"]]
    attempted = [event for event in inside if "reload_intent" in event or "reload_request" in event]
    counts = first.get("reload_attempts"), last.get("reload_attempts")
    if any(type(count) is not int for count in counts):
        return None, attempted
    complete = counts[1] - counts[0] == len(attempted) and all(
        event.get("pid") == first["pid"] and event.get("process_session") == first["process_session"]
        for event in attempted)
    return {"opened": first["continuous_ns"], "closed": last["continuous_ns"],
            "continuous_source": complete}, attempted


def observations(events, steps, manifest):
    source = host_events(events, "source-")
    records = {}
    for index, (name, _, _) in enumerate(steps):
        prefix = f"{index:03d}-"
        if not (events / f"{prefix}step.json").exists():
            continue
        fields = {}
        for kind in ("step", "app", "bridge", "producer", "process", "upgrade", "launch", "quiet", "downtime"):
            path = events / f"{prefix}{kind}.json"
            if path.exists():
                fields[kind] = document(path)
        fields["additional_readbacks"] = [
            row for path in sorted(events.glob(prefix + "collect-*-bridge.json")) for row in document(path)
        ]
        fields["source_events"] = [event for event in source if event.get("step") == index]
        fields["reload_events"] = [event for event in fields["source_events"] if event.get("reload_request")]
        if index == 0 and "upgrade" in fields:
            fields["legacy_archive"] = read(events / LEGACY_ARCHIVE)
        next_step = read(events / f"{index + 1:03d}-step.json")
        fields["reload_coverage"], fields["reload_window_events"] = reload_interval(
            fields, source, json.loads(next_step).get("uptime_ns") if next_step is not None else None)
        fields["views"] = host_events(events, prefix + "view-")
        if name == "sleep":
            fields["sleep"] = sleep_interval(fields["source_events"], fields["step"].get("uptime_ns"),
                                             json.loads(next_step).get("uptime_ns") if next_step else None)
        if name == "after-lid" and manifest["scenario"] == "stopped":
            lower = records.get(index - 1, {}).get("step", {}).get("uptime_ns")
            fields["sleep"] = sleep_interval(source, lower, fields["step"].get("uptime_ns"))
            coverage, logged = sleep_reload_interval(fields["sleep"], source, records.get(index - 2, {}).get("app"))
            fields["reload_coverage"] = coverage
            fields["reload_window_events"] = fields["source_events"] + logged
        records[index] = fields
    return records



def widget_events(manifest):
    group = Path(manifest["group"])
    values = []
    for path in sorted(group.iterdir()):
        if re.fullmatch(r"quota-evidence-[0-9A-Fa-f-]{36}\.json", path.name):
            try:
                value = document(path)
            except (ValueError, RuntimeError):
                continue
            if value.get("run") == manifest["run"]:
                values.append(value)
    return values


def native_collect(run_dir, manifest, out):
    require(out.is_absolute() and out.parent.resolve(strict=True) == out.parent,
            "Evidence parent must be a physical directory")
    require(not out.is_relative_to(run_dir) and not out.is_relative_to(Path(manifest["group"])),
            "Choose a durable evidence path outside the run")
    require(not os.path.lexists(out), "Evidence output already exists")
    bridge_failure = None
    if manifest["registration"].get("pluginkit") == "complete":
        try:
            register(verify_registered_bundle(run_dir, manifest))
            fault = manifest["fault"] if manifest["step"] > 0 else "none"
            sync_bridge(run_dir, manifest, f"{manifest['step']:03d}-collect-" + secrets.token_hex(4), FAULTS[fault])
        except (RuntimeError, OSError, subprocess.SubprocessError) as error:
            bridge_failure = str(error)
    samples = widget_events(manifest)
    events = run_dir / "events"
    out.mkdir(mode=0o700)
    for source in sorted(events.glob("*.json")):
        data = read(source, 16 << 20)
        if data is not None:
            with (out / source.name).open("xb") as copy:
                copy.write(data)
    for source in sorted(events.glob("*.png")):
        data = read(source, 32 << 20)
        if data is not None:
            with (out / source.name).open("xb") as copy:
                copy.write(data)
    new_json(out / "widget-provider.json", samples)
    anchor, steps = timeline(manifest["scenario"])
    records = observations(events, steps, manifest)
    teardown = {key: manifest[key] for key in ("registration", "cleanup_errors", "unverified_child", "launch_rollback")
                if key in manifest}
    report = collect_findings(manifest["scenario"], manifest["initial_fault"], steps, records, samples,
                              teardown=teardown, bridge_failure=bridge_failure)
    new_json(out / "summary.json", {
        "candidate": manifest["candidate"], "artifact_sha256": manifest["digest"], "run": manifest["run"],
        "scenario": manifest["scenario"], "fixture_anchor": anchor.isoformat(), "through_step": manifest["step"],
        "failures": sorted(set(report.failures)), "missing": sorted(set(report.missing)), "captured_at": stamp(),
        "teardown": teardown,
        "notes": ["Only completed provider samples in the recorded event interval are observed.",
                  "No provider event proves a WidgetKit delivery or redraw.",
                  "Real account switch unverified. Historical I2 root cause unlocated."],
    })
    print(out / "summary.json")


def read_legacy_snapshot(path):
    require(path.resolve(strict=True) == path, "Use a physical old fixture snapshot")
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as source:
        info = os.fstat(fd)
        require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid == os.geteuid(),
                "Old fixture snapshot must be an owned regular file")
        raw = source.read((8 << 20) + 1)
    require(len(raw) <= 8 << 20, "Old fixture snapshot exceeds the Widget limit")
    values = json.loads(raw)
    require(values.get("schema_version") == 1 and isinstance(values.get("subscription"), dict),
            "Expected a v1 old Widget snapshot with a subscription")
    return raw

def verified_legacy_source(run_dir, manifest):
    app = verify_registered_bundle(run_dir, manifest)
    run_id, group, bundle = candidate_identity(app, manifest["digest"], manifest["candidate"])
    require((run_id, str(group), bundle) == (manifest["run"], manifest["group"], manifest["bundle"]),
            "Old run's signed isolation does not match its ledger")
    require(file_id(group) == manifest.get("group_id"), "Old test group identity changed")
    source = run_dir / "home/app-group" / SNAPSHOT
    raw = read_legacy_snapshot(source)
    physical_id = file_id(source, False)
    return raw, {"run": run_id, "group": group.name, "bundle": bundle,
                 "candidate": manifest["candidate"], "artifact_sha256": manifest["digest"],
                 "snapshot_sha256": digest(raw), "snapshot_id": physical_id,
                 "root_id": manifest["roots"]["home/app-group"]}


def export_legacy(run_dir, manifest):
    require(manifest.get("step", -1) >= 0 and manifest.get("registration", {}).get("pluginkit") == "complete",
            "The old fixture must have a recorded step and active dedicated registration")
    register(verify_registered_bundle(run_dir, manifest))
    raw, provenance = verified_legacy_source(run_dir, manifest)
    phase = run_dir / "events" / f"{manifest['step']:03d}-bridge.json"
    bridge = next((row for row in document(phase) if row.get("file") == SNAPSHOT), {})
    require(bridge.get("bytes_match") is True and bridge.get("destination_sha256") == digest(raw),
            "Old fixture snapshot was not read back in its signed test group")
    path = run_dir / "events" / f"legacy-export-{secrets.token_hex(6)}.json"
    new_json(path, dict(provenance, step=manifest["step"], captured_at_ns=time.time_ns()))
    print(path)


def import_legacy(source_run, receipt_path, revision, package_digest, start, end):
    old = checked_run(source_run)
    require(Path(receipt_path).parent == source_run / "events" and re.fullmatch(
        r"legacy-export-[a-f0-9]{12}\.json", Path(receipt_path).name), "Old proof was not exported by the isolated run")
    with locked(source_run / LOCK, old["lock"], shared=True):
        old = checked_run(source_run)
        receipt = document(Path(receipt_path))
        captured = receipt.get("captured_at_ns")
        require(isinstance(captured, int) and start >= 0 and start <= end <= captured <= time.time_ns()
                and captured - start <= 180_000_000_000, "Old observation is not in the isolated capture window")
        require((old["candidate"], old["digest"]) == (revision, package_digest), "Old candidate or signed digest differs")
        raw, provenance = verified_legacy_source(source_run, old)
        require(all(receipt.get(key) == value for key, value in provenance.items()),
                "Old isolated snapshot or owner does not match its export receipt")
        return raw, dict(provenance, captured_at_ns=captured, receipt=Path(receipt_path).name)



def native_observe(run_dir, manifest, args):
    old = manifest["scenario"] == "upgrade" and manifest["step"] < 0 and not manifest.get("host")
    require(manifest["step"] >= 0 or old, "Run a named step before recording an observation")
    require(args.from_ns <= args.to_ns and args.from_ns >= 0, "Invalid observation interval")
    index = 0 if old else manifest["step"]
    prefix = f'{index:03d}-view-{secrets.token_hex(6)}'
    provenance = None
    old_raw = None
    previous = None
    if old:
        prior = read(run_dir / "events/000-upgrade.json")
        previous = json.loads(prior) if prior is not None else None
        try:
            require(args.screenshot and args.view == "last-delivered" and args.result != "unknown"
                    and args.old_revision and re.fullmatch("[a-f0-9]{40}", args.old_revision)
                    and args.old_sha256 and re.fullmatch("[a-f0-9]{64}", args.old_sha256)
                    and args.old_read_time, "Missing the prior bundle identity, raw read time or observed image")
            instant = datetime.fromisoformat(args.old_read_time)
            require(instant.tzinfo is not None, "Old read time must include its UTC offset")
            require(args.old_run and args.old_receipt and not args.old_snapshot,
                    "An isolated old run export receipt is required")
            old_run = Path(args.old_run)
            require(old_run != run_dir, "Old and new fixture identities must differ")
            picture = Path(args.screenshot)
            require(picture.parent == old_run / "events" and picture.resolve(strict=True) == picture,
                    "The old screenshot must be in the proven old run's private events directory")
            old_raw, provenance = import_legacy(old_run, args.old_receipt, args.old_revision,
                                                args.old_sha256, args.from_ns, args.to_ns)
            if previous is not None and previous.get("provenance") == "isolated":
                for key in ("run", "group", "bundle", "snapshot_sha256", "captured_at_ns"):
                    require(previous[key] == provenance[key], "Previous old observation belongs to a different capture")
                require(previous["old_read_time"] == args.old_read_time, "Previous old Widget read time differs")
        except (OSError, RuntimeError, ValueError, KeyError, subprocess.SubprocessError) as error:
            provenance = None
            missing = str(error)
            print("Old Widget provenance missing; no snapshot or image imported", file=sys.stderr)
    picture_name = None
    if args.screenshot and (not old or provenance is not None):
        screenshot = Path(args.screenshot)
        require(screenshot.is_file() and not screenshot.is_symlink(), "Screenshot must be an explicit regular file")
        require(screenshot.stat().st_size <= 32 << 20, "Screenshot is too large")
        data = read(screenshot, 32 << 20) if old else screenshot.read_bytes()
        require(data and data.startswith(b"\x89PNG\r\n\x1a\n"), "Screenshot must be PNG")
        picture_name = f"{prefix}.png"
        with (run_dir / "events" / picture_name).open("xb") as output:
            output.write(data)
    new_json(run_dir / "events" / f"{prefix}.json", {
        "source": "operator", "surface": args.surface, "view": args.view, "result": args.result,
        "from_wall_ns": args.from_ns, "to_wall_ns": args.to_ns, "screenshot": picture_name,
    })
    if old and (previous is None or previous.get("provenance") != "isolated"):
        evidence = {"recorded_before_launch": True, "old_revision": args.old_revision, "old_sha256": args.old_sha256,
                    "old_read_time": args.old_read_time, "view": f"{prefix}.json"}
        if provenance is None:
            evidence.update(provenance="missing", reason=missing)
        else:
            archive = run_dir / "events" / LEGACY_ARCHIVE
            require(digest(old_raw) == provenance["snapshot_sha256"], "Old snapshot digest differs from the isolation proof")
            existing = read(archive)
            require(existing is None or existing == old_raw, "Old evidence archive already contains different bytes")
            if existing is None:
                replace(archive, old_raw, None)
            source = run_dir / "home/app-group" / SNAPSHOT
            group = Path(manifest["group"])
            manifest["home_files"]["home/app-group/" + SNAPSHOT] = replace(source, old_raw, None)
            manifest["group_files"][SNAPSHOT] = replace(group / SNAPSHOT, old_raw, None)
            store_manifest(run_dir, manifest)
            evidence.update(provenance)
            evidence["provenance"] = "isolated"
        proof = run_dir / "events/000-upgrade.json"
        replace(proof, json.dumps(evidence).encode() + b"\n", file_id(proof, False) if proof.exists() else None)


def cleanup_fixture(run_dir, manifest, app):
    failures = []
    host = manifest.get("host")
    try:
        if host and recorded_process(host):
            signal_host(host, signal.SIGCONT)
            signal_host(host, signal.SIGTERM)
            until = time.monotonic() + 10
            while recorded_process(host) and time.monotonic() < until:
                time.sleep(0.1)
            require(not recorded_process(host), "Fixture host is still running")
        manifest.pop("host", None)
    except (OSError, RuntimeError) as error:
        failures.append(f"host: {error}")
    if manifest.get("unverified_child"):
        failures.append("host: unable to prove the unverified child was stopped; no PID-only signal sent")
    if manifest.get("parked"):
        try:
            move_state(run_dir, manifest, False)
        except (OSError, RuntimeError) as error:
            failures.append(f"state root: {error}")
    failures.extend(unregister_fixture(run_dir, manifest, app))
    manifest["cleanup_errors"] = failures
    store_manifest(run_dir, manifest)
    return failures


def native_stop(run_dir, manifest):
    app = verify_registered_bundle(run_dir, manifest)
    failures = cleanup_fixture(run_dir, manifest, app)
    require(not failures, "Unfinished fixture cleanup: " + "; ".join(failures))
    print(f"Fixture stopped; preserved owned evidence at {run_dir}")



def run_native(args):
    require(sys.platform == "darwin", "Native A8 requires macOS")
    if args.command == "start":
        return native_start(args)
    run_dir = Path(args.run)
    manifest = checked_run(run_dir)
    with locked(run_dir / LOCK, manifest["lock"]):
        if args.command == "step":
            native_step(run_dir, manifest, args.name, args.sample_widget)
        elif args.command == "stop":
            native_stop(run_dir, manifest)
        elif args.command == "collect":
            native_collect(run_dir, manifest, Path(args.out))
        elif args.command == "export-old":
            export_legacy(run_dir, manifest)
        else:
            native_observe(run_dir, manifest, args)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    start = commands.add_parser("start")
    start.add_argument("--case", required=True, choices=sorted(json.loads(TIMELINE.read_bytes())["cases"]))
    start.add_argument("--candidate", required=True)
    start.add_argument("--app", default=os.environ.get("AGENTDECK_QUOTA_FIXTURE_APP"))
    start.add_argument("--sha256", default=os.environ.get("AGENTDECK_QUOTA_FIXTURE_SHA256"))
    start.add_argument("--fault", choices=sorted(FAULTS), default="none")
    for name in ("step", "collect", "stop", "observe", "export-old"):
        sub = commands.add_parser(name)
        sub.add_argument("--run", required=True)
        if name == "step":
            sub.add_argument("--name", required=True)
            sub.add_argument("--sample-widget", action="store_true")
        if name == "collect":
            sub.add_argument("--out", required=True)
        if name == "observe":
            sub.add_argument("--surface", required=True, choices=("menu-bar", "small", "medium", "large", "extra-large"))
            sub.add_argument("--view", required=True, choices=("last-delivered", "newly-observed", "unknown"))
            sub.add_argument("--from-ns", type=int, required=True)
            sub.add_argument("--to-ns", type=int, required=True)
            sub.add_argument("--screenshot")
            sub.add_argument("--result", choices=("matches", "contradicts", "unknown"), default="unknown")
            sub.add_argument("--old-revision")
            sub.add_argument("--old-sha256")
            sub.add_argument("--old-read-time")
            sub.add_argument("--old-snapshot", help=argparse.SUPPRESS)
            sub.add_argument("--old-run")
            sub.add_argument("--old-receipt")
    prepare = commands.add_parser("prepare")
    prepare.add_argument("--candidate", required=True)
    prepare.add_argument("--debug-app", required=True)
    prepare.add_argument("--build-receipt", required=True)
    prepare.add_argument("--out", required=True)
    prepare.add_argument("--team", required=True)
    recorded = commands.add_parser("record-build")
    recorded.add_argument("--candidate", required=True)
    recorded.add_argument("--debug-app", required=True)
    recorded.add_argument("--out", required=True)
    commands.add_parser("self-test")
    inspect = commands.add_parser("digest")
    inspect.add_argument("--app", required=True)
    args = parser.parse_args()
    try:
        if args.command == "self-test":
            run(sys.executable, "-I", "-B", SCRIPTS / "test-quota-stability-acceptance.py")
        elif args.command == "prepare":
            prepare_bundle(args)
        elif args.command == "record-build":
            record_build(args)
        elif args.command == "digest":
            print(artifact_digest(Path(args.app).resolve(strict=True)))
        else:
            run_native(args)
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
        print(f"quota fixture: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
