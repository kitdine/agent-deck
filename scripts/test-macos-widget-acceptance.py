"""Offline tests. No macOS service, signing identity or real container is used.

Run from the repository root: python3 -I -B scripts/test-macos-widget-acceptance.py
The module under test is loaded by path, so isolated mode (-I, which drops the
script directory from sys.path) needs no PYTHONPATH.
"""

import importlib.util
import os
from pathlib import Path
import plistlib
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


def load_widget_module():
    path = Path(__file__).resolve().with_name("macos_widget_acceptance.py")
    spec = importlib.util.spec_from_file_location("macos_widget_acceptance", path)
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


widget = load_widget_module()


class WidgetAcceptanceTests(unittest.TestCase):
    def setUp(self):
        private = tempfile.TemporaryDirectory(dir="/private/tmp")
        self.addCleanup(private.cleanup)
        self.root = Path(private.name)
        self.home = self.root / "isolated"
        self.group = self.root / "stub-container"
        self.group.mkdir()
        self.snapshot = self.group / widget.SNAPSHOT
        self.clock = self.group / widget.CLOCK
        self.create_fixture()
        self.hosts = []
        self.app = self.root / "copy/AgentDeck.app"
        self.extension = self.app / "Contents/PlugIns/AgentDeckWidget.appex"
        overrides = patch.multiple(widget, APP=self.app, EXTENSION=self.extension,
                                   hosts=lambda: self.hosts, run=self.command)
        overrides.start()
        self.addCleanup(overrides.stop)
        native = patch.object(subprocess, "run", side_effect=AssertionError("unexpected native command"))
        native.start()
        self.addCleanup(native.stop)
        self.commands = []
        self.bad_registration = False

    def create_fixture(self):
        self.source = self.home / "app-group" / widget.SNAPSHOT
        self.source.parent.mkdir(parents=True, exist_ok=True)
        self.source.write_text('{"usage":{"available":true},"generated_at":"2027-01-02T12:00:00Z"}')
        self.clock_source = self.home / ".agentdeck-acceptance/clock.json"
        self.clock_source.parent.mkdir(exist_ok=True)
        self.clock_source.write_text('{"schema_version":1,"now":"2027-01-02T12:00:00Z"}')

    def command(self, *args, **kwargs):
        self.commands.append(args)
        if "--before-registration" in args and self.bad_registration:
            raise RuntimeError("other registration")
        if args[0] == "/usr/bin/open":
            self.assertIn("AGENTDECK_TEST_HOME=" + str(self.home), args)
            self.hosts = [str(self.app)]
        if args[0] == "/usr/bin/osascript":
            self.assertEqual(args[-1], str(self.app))
            self.hosts = []
        if "--reload-widget-timelines" in args:
            self.assertEqual(self.snapshot.read_bytes(), self.source.read_bytes())
            self.assertEqual(self.clock.read_bytes(), self.clock_source.read_bytes())

    def bridge(self):
        self.hosts = [str(self.app)]
        return widget.Bridge(self.group, self.home / "backup", widget.exclusive)

    def test_refresh_and_restore_existing_and_absent(self):
        self.snapshot.write_bytes(b"prior")
        bridge = self.bridge()
        bridge.publish(self.home)
        self.source.write_bytes(self.source.read_bytes() + b"\n")
        bridge.publish(self.home)
        self.assertEqual(self.snapshot.read_bytes(), self.source.read_bytes())
        bridge.restore()
        self.assertEqual(self.snapshot.read_bytes(), b"prior")
        self.assertFalse(self.clock.exists())

    def test_conflict_blocks_both_writes_and_restore(self):
        self.clock.write_bytes(b"prior clock")
        bridge = self.bridge()
        bridge.publish(self.home)
        original = self.snapshot.read_bytes()
        self.clock.write_bytes(b"other writer")
        self.source.write_bytes(original + b" ")
        with self.assertRaisesRegex(RuntimeError, widget.digest(b"other writer")):
            bridge.publish(self.home)
        self.assertEqual(self.snapshot.read_bytes(), original)
        self.assertEqual(self.clock.read_bytes(), b"other writer")
        self.clock.write_bytes(self.clock_source.read_bytes())
        with self.assertRaisesRegex(RuntimeError, "stopped"):
            bridge.restore()
        self.assertEqual((bridge.backup / widget.CLOCK).read_bytes(), b"prior clock")

    def test_recheck_before_rename(self):
        bridge = self.bridge()
        checks = 0

        def before_write():
            nonlocal checks
            checks += 1
            if checks == 2:
                self.snapshot.write_bytes(b"intervening")

        bridge.exclusive = before_write
        with self.assertRaisesRegex(RuntimeError, "expected absent"):
            bridge.publish(self.home)
        self.assertEqual(list(self.group.iterdir()), [self.snapshot])
        self.assertEqual(self.snapshot.read_bytes(), b"intervening")

    def test_restore_detects_destination_or_backup_drift(self):
        self.snapshot.write_bytes(b"prior")
        bridge = self.bridge()
        bridge.publish(self.home)
        (bridge.backup / widget.SNAPSHOT).write_bytes(b"tampered")
        with self.assertRaisesRegex(RuntimeError, "Backup changed"):
            bridge.restore()
        self.assertEqual(self.snapshot.read_bytes(), self.source.read_bytes())
        self.clock.write_bytes(b"changed")
        with self.assertRaisesRegex(RuntimeError, "expected .*found"):
            bridge.restore()
        self.assertEqual(self.snapshot.read_bytes(), self.source.read_bytes())

    def test_refuse_other_host_and_links(self):
        self.hosts = ["unrelated"]
        with self.assertRaisesRegex(RuntimeError, "isolated Debug host"):
            widget.exclusive()
        self.clock.symlink_to(self.clock_source)
        with self.assertRaisesRegex(RuntimeError, "Unsafe file"):
            self.bridge()
        self.clock.unlink()
        os.link(self.clock_source, self.clock)
        with self.assertRaisesRegex(RuntimeError, "Unsafe file"):
            widget.read_file(self.clock)

    def create_bundle_skeleton(self, app_id=None, extension_id=None, group=None):
        if self.app.exists():
            shutil.rmtree(self.app)
        group = group or ("ABCDEFGHIJ" + widget.GROUP_SUFFIX)
        pairs = [
            (self.extension, extension_id or (widget.HOST_ID + ".widget")),
            (self.app, app_id or widget.HOST_ID),
        ]
        for bundle, identifier in pairs:
            contents = bundle / "Contents"
            contents.mkdir(parents=True, exist_ok=True)
            (contents / "Info.plist").write_bytes(plistlib.dumps(dict(
                CFBundleIdentifier=identifier, AgentDeckAppGroupIdentifier=group)))
        helpers = self.app / "Contents/Helpers"
        helpers.mkdir(parents=True, exist_ok=True)
        (helpers / "agentdeck").write_bytes(b"stub-helper")
        frameworks = self.app / "Contents/Frameworks"
        frameworks.mkdir(parents=True, exist_ok=True)
        (frameworks / "libstub.dylib").write_bytes(b"stub-dylib")
        return group

    def snapshot_tree(self, root):
        if not root.exists():
            return {}
        entries = {}
        for path in sorted(root.rglob("*")):
            rel = str(path.relative_to(root))
            entries[rel] = None if path.is_dir() else path.read_bytes()
        return entries

    def make_fake_codesign(self, team="ABCDEFGHIJ", readback=None):
        calls = []
        signed = {}

        def fake_sign(*args, **kwargs):
            calls.append(args)
            output, error = b"", b""
            if args[0] == "codesign":
                if "--entitlements" in args and "--force" in args:
                    signed[args[-1]] = args[-2].read_bytes()
                elif "-dv" in args:
                    error = f"TeamIdentifier={team}\n"
                elif "-d" in args:
                    bundle = args[-1]
                    output = readback(bundle, signed[bundle]) if readback else signed[bundle]
            return subprocess.CompletedProcess(args, 0, output, error)

        return fake_sign, calls, signed

    def test_guard_signing(self):
        self.create_bundle_skeleton(app_id="release")
        fake_sign, calls, signed = self.make_fake_codesign()
        with patch.dict(os.environ, AGENTDECK_ACCEPTANCE_SIGN_IDENTITY="-"), \
                patch.object(widget, "run", side_effect=fake_sign):
            with self.assertRaisesRegex(RuntimeError, "ad-hoc"):
                widget.sign_copy(self.home)
        with patch.dict(os.environ, AGENTDECK_ACCEPTANCE_SIGN_IDENTITY="fixture"), \
                patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, b"", b"")), \
                patch.object(widget, "run", side_effect=fake_sign):
            with self.assertRaisesRegex(RuntimeError, "Unexpected identity"):
                widget.sign_copy(self.home)
        self.assertFalse(calls)
        self.assertFalse(signed)
        self.assertFalse(self.commands)

    def test_refuse_non_debug_identity_before_signing(self):
        cases = [
            ("app_release_id", "com.kitdine.agentdeck", widget.HOST_ID + ".widget", self.app),
            ("extension_release_id", widget.HOST_ID, "com.kitdine.agentdeck.widget", self.extension),
        ]
        for label, app_id, extension_id, bad_bundle in cases:
            with self.subTest(case=label):
                self.create_bundle_skeleton(app_id=app_id, extension_id=extension_id)
                app_before = self.snapshot_tree(self.app)
                home_before = self.snapshot_tree(self.home)
                fake_sign, calls, signed = self.make_fake_codesign()
                with patch.dict(os.environ, AGENTDECK_ACCEPTANCE_SIGN_IDENTITY="fixture"), \
                        patch.object(subprocess, "run",
                                     return_value=subprocess.CompletedProcess([], 1, b"", b"not signed at all")), \
                        patch.object(widget, "run", side_effect=fake_sign):
                    with self.assertRaisesRegex(RuntimeError, f"Unexpected identity: {re.escape(str(bad_bundle))}"):
                        widget.sign_copy(self.home)
                self.assertEqual(calls, [])
                self.assertEqual(signed, {})
                self.assertEqual(self.snapshot_tree(self.app), app_before)
                self.assertEqual(self.snapshot_tree(self.home), home_before)

    def test_signed_entitlements_readback_verification(self):
        group = self.create_bundle_skeleton()

        def drop_key(bundle, data):
            if bundle != self.extension:
                return data
            parsed = plistlib.loads(data)
            parsed.pop("com.apple.security.app-sandbox")
            return plistlib.dumps(parsed)

        def add_key(bundle, data):
            if bundle != self.extension:
                return data
            parsed = plistlib.loads(data)
            parsed["com.apple.security.network.client"] = True
            return plistlib.dumps(parsed)

        def mismatch_value(bundle, data):
            if bundle != self.app:
                return data
            parsed = plistlib.loads(data)
            parsed["com.apple.security.application-groups"] = ["ABCDEFGHIJ.group.com.kitdine.agentdeck.other"]
            return plistlib.dumps(parsed)

        def fail_command(bundle, data):
            if bundle == self.extension:
                raise subprocess.CalledProcessError(
                    1, ["codesign", "-d", "--entitlements", ":-", bundle], stderr=b"readback failed")
            return data

        def invalid_plist(bundle, data):
            return b"not-a-plist" if bundle == self.extension else data

        failure_cases = [
            ("missing_key", drop_key, RuntimeError, "Signed entitlements changed", [self.extension]),
            ("extra_key", add_key, RuntimeError, "Signed entitlements changed", [self.extension]),
            ("mismatched_value", mismatch_value, RuntimeError, "Signed entitlements changed", [self.extension, self.app]),
            ("readback_command_failed", fail_command, subprocess.CalledProcessError, None, [self.extension]),
            ("readback_invalid_plist", invalid_plist, plistlib.InvalidFileException, None, [self.extension]),
        ]
        for label, readback, exc_type, pattern, expected_signed in failure_cases:
            with self.subTest(case=label):
                fake_sign, calls, signed = self.make_fake_codesign(readback=readback)
                with patch.dict(os.environ, AGENTDECK_ACCEPTANCE_SIGN_IDENTITY="fixture"), \
                        patch.object(subprocess, "run",
                                     return_value=subprocess.CompletedProcess([], 1, b"", b"not signed at all")), \
                        patch.object(widget, "run", side_effect=fake_sign):
                    if pattern is not None:
                        with self.assertRaisesRegex(exc_type, pattern):
                            widget.sign_copy(self.home)
                    else:
                        with self.assertRaises(exc_type) as ctx:
                            widget.sign_copy(self.home)
                        if exc_type is subprocess.CalledProcessError:
                            self.assertEqual(ctx.exception.returncode, 1)
                self.assertEqual(list(signed), expected_signed)
                self.assertFalse(any(cmd[0] == "bash" for cmd in calls))
                self.assertFalse((self.home / (self.extension.stem + ".plist")).exists())
                self.assertFalse((self.home / (self.app.stem + ".plist")).exists())

        with self.subTest(case="matching_readback"):
            fake_sign, calls, signed = self.make_fake_codesign()
            with patch.dict(os.environ, AGENTDECK_ACCEPTANCE_SIGN_IDENTITY="fixture"), \
                    patch.object(subprocess, "run",
                                 return_value=subprocess.CompletedProcess([], 1, b"", b"not signed at all")), \
                    patch.object(widget, "run", side_effect=fake_sign):
                self.assertEqual(widget.sign_copy(self.home), group)
            self.assertEqual(list(signed), [self.extension, self.app])
            self.assertIn(("bash", widget.SCRIPTS / "check-widget-sandbox.sh"), calls)
            self.assertFalse((self.home / (self.extension.stem + ".plist")).exists())
            self.assertFalse((self.home / (self.app.stem + ".plist")).exists())

    def test_signing_order_and_team_check(self):
        group = self.create_bundle_skeleton()
        unsigned = subprocess.CompletedProcess([], 1, b"", b"not signed at all")

        fake_sign, calls, signed = self.make_fake_codesign(team="OTHER")
        with patch.dict(os.environ, AGENTDECK_ACCEPTANCE_SIGN_IDENTITY="fixture"), \
                patch.object(subprocess, "run", return_value=unsigned), \
                patch.object(widget, "run", side_effect=fake_sign):
            with self.assertRaisesRegex(RuntimeError, "Wrong signing team"):
                widget.sign_copy(self.home)
        self.assertEqual(list(signed), [self.extension])
        self.assertFalse(any(cmd[0] == "bash" for cmd in calls))

        fake_sign, calls, signed = self.make_fake_codesign(team="ABCDEFGHIJ")
        with patch.dict(os.environ, AGENTDECK_ACCEPTANCE_SIGN_IDENTITY="fixture"), \
                patch.object(subprocess, "run", return_value=unsigned), \
                patch.object(widget, "run", side_effect=fake_sign):
            self.assertEqual(widget.sign_copy(self.home), group)
        self.assertEqual(list(signed), [self.extension, self.app])
        self.assertTrue(plistlib.loads(signed[self.extension])["com.apple.security.app-sandbox"])

    def test_refuse_unready_snapshot_before_writing(self):
        bridge = self.bridge()
        self.source.write_text('{"usage":{"available":true},"generated_at":"wrong"}')
        with self.assertRaisesRegex(RuntimeError, "fixture snapshot"):
            bridge.publish(self.home)
        self.assertEqual(list(self.group.iterdir()), [])

    def test_stubbed_lifecycle_and_registration_order(self):
        group = "ABCDEFGHIJ" + widget.GROUP_SUFFIX
        parent = self.root / "Library/Group Containers"
        parent.mkdir(parents=True)
        self.group.rename(parent / group)
        self.group = parent / group
        self.snapshot = self.group / widget.SNAPSHOT
        self.clock = self.group / widget.CLOCK
        with patch.object(Path, "home", return_value=self.root), \
                patch.object(widget, "sign_copy", return_value=group), \
                patch("builtins.input", side_effect=["refresh", "done"]):
            self.bad_registration = True
            with self.assertRaisesRegex(RuntimeError, "other registration"):
                widget.accept("F-PRICING-1", self.home)
            self.assertFalse(any(cmd[0] in (widget.PLUGIN, widget.LSREGISTER) for cmd in self.commands))
            self.bad_registration = False
            self.commands.clear()
            widget.accept("F-PRICING-1", self.home)
        pre = next(i for i, cmd in enumerate(self.commands) if "--before-registration" in cmd)
        registered = self.commands.index((widget.PLUGIN, "-a", self.extension))
        self.assertLess(pre, registered)
        self.assertEqual(self.commands[registered + 1],
                         ("bash", widget.SCRIPTS / "check-macos-widget-registration.sh", self.app))
        self.assertEqual(sum("--reload-widget-timelines" in cmd for cmd in self.commands), 2)
        self.assertIn((widget.PLUGIN, "-r", self.extension), self.commands)
        self.assertIn((widget.LSREGISTER, "-u", self.app), self.commands)
        self.assertEqual(list(self.group.iterdir()), [])
        self.assertFalse(self.hosts)


if __name__ == "__main__":
    unittest.main()
