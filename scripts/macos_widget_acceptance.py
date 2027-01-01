"""Interactive Debug-only pricing acceptance. One isolated fixture per run."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import plistlib
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time

SCRIPTS = Path(__file__).resolve().parent
MACOS = SCRIPTS.parent / "apps/macos"
BUILD = MACOS / "build"
APP = BUILD / "widget-acceptance/AgentDeck.app"
EXTENSION = APP / "Contents/PlugIns/AgentDeckWidget.appex"
HOST_ID = "com.kitdine.agentdeck.debug"
GROUP_SUFFIX = ".group.com.kitdine.agentdeck.debug"
LSREGISTER = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
PLUGIN = "/usr/bin/pluginkit"
SNAPSHOT = "desktop-snapshot-v1.json"
CLOCK = "acceptance-clock.json"
FILES = (SNAPSHOT, CLOCK)


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def run(*args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def physical(directory):
    require(directory.resolve(strict=True) == directory and directory.is_dir()
            and directory.stat().st_uid == os.geteuid(), f"Unsafe directory: {directory}")


def read_file(path):
    try:
        info = path.lstat()
    except FileNotFoundError:
        return None
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid == os.geteuid(),
            f"Unsafe file: {path}")
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), "rb") as source:
        require(os.path.samestat(info, os.fstat(source.fileno())), f"File replaced: {path}")
        return source.read()


def digest(data):
    return "absent" if data is None else hashlib.sha256(data).hexdigest()


class Bridge:
    """Guard both files before each rename or deletion, including rollback."""

    def __init__(self, group, backup, exclusive):
        self.group = group
        self.backup = backup
        self.exclusive = exclusive
        self.stopped = False
        exclusive()
        physical(group)
        backup.mkdir(mode=0o700)
        self.original = {}
        for name in FILES:
            data = read_file(group / name)
            self.original[name] = digest(data)
            if data is not None:
                (backup / name).write_bytes(data)
        self.expected = self.original.copy()
        self.record()

    def record(self):
        manifest = self.backup / "digests.json"
        tmp = manifest.with_suffix(".tmp")
        tmp.write_text(json.dumps(dict(original=self.original, expected=self.expected)))
        tmp.replace(manifest)

    def check(self):
        require(not self.stopped, "Bridge stopped. Preserve both SHA-256 records and backups.")
        self.stopped = True
        self.exclusive()
        physical(self.group)
        for name, expected in self.expected.items():
            current = digest(read_file(self.group / name))
            require(current == expected, f"{name}: expected {expected}, found {current}. Stop and keep backups.")
        self.stopped = False

    def replace(self, name, data):
        self.check()
        target = self.group / name
        after = digest(data)
        if self.expected[name] == after:
            return
        if data is None:
            target.unlink()
        else:
            with tempfile.NamedTemporaryFile(dir=self.group, prefix=f".{name}.", delete=False) as output:
                temp = Path(output.name)
                try:
                    output.write(data)
                    output.flush()
                    os.fsync(output.fileno())
                    self.check()
                    temp.replace(target)
                finally:
                    temp.unlink(missing_ok=True)
        self.expected[name] = after
        self.record()
        self.check()

    def publish(self, home):
        sources = {SNAPSHOT: home / "app-group" / SNAPSHOT,
                   CLOCK: home / ".agentdeck-acceptance/clock.json"}
        values = {}
        for name, source in sources.items():
            physical(source.parent)
            values[name] = read_file(source)
            require(values[name] and isinstance(json.loads(values[name]), dict), f"Invalid fixture {name}")
        clock = json.loads(values[CLOCK])
        snapshot = json.loads(values[SNAPSHOT])
        require(clock.get("schema_version") == 1 and clock.get("now")
                and snapshot.get("generated_at") == clock["now"]
                and snapshot.get("usage", {}).get("available") is True, "Waiting for the fixture snapshot")
        for name in FILES:
            self.replace(name, values[name])
            print(f"{name} source and bridge SHA-256: {self.expected[name]}", flush=True)

    def restore(self):
        self.check()
        original = {name: read_file(self.backup / name) for name in FILES}
        require(all(digest(original[name]) == self.original[name] for name in FILES), "Backup changed")
        for name in FILES:
            self.replace(name, original[name])


def registration(before=False):
    args = ["--before-registration"] if before else []
    run("bash", SCRIPTS / "check-macos-widget-registration.sh", *args, APP,
        env=dict(os.environ, AGENTDECK_PLUGINKIT=PLUGIN))


def hosts(bundle_id=HOST_ID):
    # Ask LaunchServices by bundle ID. Process names alone cannot prove ownership.
    script = """ObjC.import('AppKit')
    const apps = $.NSRunningApplication.runningApplicationsWithBundleIdentifier('%s')
    const paths = []
    for (let i = 0; i < apps.count; i++) {
      paths.push(ObjC.unwrap(apps.objectAtIndex(i).bundleURL.path))
    }
    JSON.stringify(paths)""" % bundle_id
    return json.loads(run("/usr/bin/osascript", "-l", "JavaScript", "-e", script,
                          capture_output=True, text=True).stdout)


def exclusive():
    registration()
    require(hosts() == [str(APP)], "Expected only the isolated Debug host. Check running applications.")


def verified_signature(bundle, *, environment=None, deep=False):
    flags = ["--deep"] if deep else []
    run("codesign", "--verify", "--strict", *flags, bundle, env=environment, capture_output=True)
    details = run("codesign", "-dv", bundle, env=environment, capture_output=True, text=True)
    team = next((line.removeprefix("TeamIdentifier=") for line in details.stderr.splitlines()
                 if line.startswith("TeamIdentifier=")), "")
    actual = run("codesign", "-d", "--entitlements", ":-", bundle, env=environment, capture_output=True)
    return team, plistlib.loads(actual.stdout)


def sign_copy(home):
    identity = os.environ.get("AGENTDECK_ACCEPTANCE_SIGN_IDENTITY")
    if not identity:
        listing = run("security", "find-identity", "-v", "-p", "codesigning", capture_output=True, text=True)
        match = re.search(r'"((?:Developer ID Application|Apple Development): [^"]+)"', listing.stdout)
        require(match, "No team signing identity")
        identity = match[1]
    require(identity.strip() and not identity.strip().startswith("-"), "No ad-hoc signing")
    entitlements = {}
    group = None
    for bundle, identifier in ((EXTENSION, HOST_ID + ".widget"), (APP, HOST_ID)):
        physical(bundle)
        info = plistlib.loads(read_file(bundle / "Contents/Info.plist"))
        require(info["CFBundleIdentifier"] == identifier, f"Unexpected identity: {bundle}")
        current = info["AgentDeckAppGroupIdentifier"]
        require(re.fullmatch(r"[A-Z0-9]{10}" + re.escape(GROUP_SUFFIX), current)
                and group in (None, current), "Unexpected Debug App Group")
        group = current
        result = subprocess.run(["codesign", "-d", "--entitlements", ":-", bundle], capture_output=True)
        template = MACOS / (bundle.stem + ".entitlements")
        expected = plistlib.loads(template.read_bytes().replace(b"$(AGENTDECK_APP_GROUP)", group.encode()))
        # CODE_SIGNING_ALLOWED=NO can leave no embedded entitlement blob.
        # In that case expand only the checked-in Debug target template.
        if result.stdout:
            require(result.returncode == 0 and plistlib.loads(result.stdout) == expected,
                    f"Unexpected build entitlements: {bundle}")
        elif result.returncode:
            require(b"not signed at all" in result.stderr, f"Cannot inspect entitlements: {bundle}")
        require(expected.get("com.apple.security.application-groups") == [group]
                and (bundle != EXTENSION or expected.get("com.apple.security.app-sandbox") is True),
                "Unexpected sandbox or App Group entitlements")
        entitlements[bundle] = expected

    sign = ["codesign", "--force", "--timestamp=none", "--sign", identity]
    run(*sign, APP / "Contents/Helpers/agentdeck")
    for item in (APP / "Contents/Frameworks").iterdir():
        if item.suffix in (".framework", ".dylib"):
            run(*sign, item)
    for bundle, expected in entitlements.items():
        file = home / (bundle.stem + ".plist")
        file.write_bytes(plistlib.dumps(expected))
        run(*sign, "--entitlements", file, bundle)
        file.unlink()
        team, actual = verified_signature(bundle)
        require(team == group.split(".")[0], "Wrong signing team")
        require(actual == expected, "Signed entitlements changed")
    run("bash", SCRIPTS / "check-widget-sandbox.sh")
    print(f"Verified Debug team and group: {group}", flush=True)
    return group


def wait_for(predicate, message):
    for _ in range(60):
        if predicate():
            return
        time.sleep(1)
    raise RuntimeError(message)


def accept(fixture, home):
    require(not hosts(), "Quit other Debug hosts before starting")
    run("bash", SCRIPTS / "build-macos-app.sh",
        env=dict(os.environ, AGENTDECK_APP_CONFIGURATION="Debug", AGENTDECK_GO_TAGS="pricingacceptance",
                 AGENTDECK_MACOS_BUILD_DIR=str(APP.parent)))
    built = APP.parent / "DerivedData/Build/Products/Debug/AgentDeck.app"
    run("ditto", built, APP)
    group = sign_copy(home)
    helper = APP / "Contents/Helpers/agentdeck"
    isolated = dict(HOME=str(home), PATH="/usr/bin:/bin", LANG="en_US.UTF-8")
    run(helper, "acceptance", "seed-pricing", "--fixture", fixture, env=isolated)
    run(helper, "usage", "scan", env=isolated)
    run(helper, "session", "scan", env=isolated)
    registration(before=True)
    require(not hosts(), "Another Debug host started")
    bridge = None
    launched = False
    try:
        run(LSREGISTER, "-f", APP)
        run(PLUGIN, "-a", EXTENSION)
        registration()
        run("/usr/bin/open", "-n", "--env", f"AGENTDECK_TEST_HOME={home}", APP)
        launched = True
        wait_for(lambda: (home / "app-group" / SNAPSHOT).is_file(), "No isolated snapshot")
        exclusive()
        container = Path.home() / "Library/Group Containers" / group
        bridge = Bridge(container, home / "backup", exclusive)
        while True:
            bridge.publish(home)
            run(APP / "Contents/MacOS/AgentDeck", "--reload-widget-timelines", env=isolated)
            answer = input("Inspect the menu bar and Trust widgets. Type refresh or remove widgets and type done: ")
            if answer == "done":
                break
            require(answer == "refresh", "Unexpected selection")
    finally:
        if bridge and not bridge.stopped:
            bridge.restore()
        if launched and str(APP) in hosts():
            # Target this exact running copy. Never quit an app by bundle ID.
            exclusive()
            script = """ObjC.import('AppKit')
            function run(argv) {
              const apps = $.NSRunningApplication.runningApplicationsWithBundleIdentifier('%s')
              if (apps.count !== 1 || ObjC.unwrap(apps.firstObject.bundleURL.path) !== argv[0]
                  || !apps.firstObject.terminate) throw Error('Cannot quit isolated host')
            }""" % HOST_ID
            run("/usr/bin/osascript", "-l", "JavaScript", "-e", script, str(APP))
            wait_for(lambda: str(APP) not in hosts(), "Isolated host has not quit")
        run(PLUGIN, "-r", EXTENSION)
        run(LSREGISTER, "-u", APP)


def main():
    parser = argparse.ArgumentParser(description="Requires an assigned native host slot and an unlocked desktop.")
    parser.add_argument("--fixture", required=True,
                        choices=("F-PRICING-1", "F-PRICING-3", "F-PRICING-3-complete", "unproven"))
    args = parser.parse_args()
    require(sys.stdin.isatty(), "Interactive acceptance requires a terminal")
    run("git", "-C", SCRIPTS.parent, "check-ignore", "-q", APP)
    BUILD.mkdir(exist_ok=True)
    physical(BUILD)
    # Exclusive creation also prevents overwriting a previously interrupted run.
    APP.parent.mkdir(mode=0o700)
    home = Path(tempfile.mkdtemp(prefix="agentdeck-menubar-acceptance.", dir="/private/tmp"))
    print(f"Isolated HOME: {home}", flush=True)
    try:
        accept(args.fixture, home)
    except BaseException:
        print(f"Stopped. Preserve {home} and {APP.parent} for recovery.", file=sys.stderr)
        raise
    shutil.rmtree(APP.parent)
    shutil.rmtree(home)


if __name__ == "__main__":
    main()
