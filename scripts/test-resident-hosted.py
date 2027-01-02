"""Inert hosted-XCTest orchestration tests. No builds or services. Project parsing uses plutil."""
import contextlib
import copy
from datetime import datetime, timedelta, timezone
import functools
import hashlib
import importlib.util
import io
import json
import os
import plistlib
import random
import re
import shlex
import shutil
import struct
import subprocess
import sys
import time
from pathlib import Path
import tempfile
import threading
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("guard", Path(__file__).with_name("resident-xcode-harness.py"))
g = importlib.util.module_from_spec(spec)
spec.loader.exec_module(g)


# Inventory of the checksum-verified 2.11.0 macOS slice. Keep this independent
# of the guard's allowlist. Only payload bytes are inert.
def sparkle_fixture(framework):
    links = {
        "Autoupdate": "Versions/Current/Autoupdate",
        "Headers": "Versions/Current/Headers",
        "Modules": "Versions/Current/Modules",
        "PrivateHeaders": "Versions/Current/PrivateHeaders",
        "Resources": "Versions/Current/Resources",
        "Sparkle": "Versions/Current/Sparkle",
        "Updater.app": "Versions/Current/Updater.app",
        "Versions/Current": "B",
        "XPCServices": "Versions/Current/XPCServices",
    }
    binaries = {
        "Autoupdate", "Sparkle", "Updater.app/Contents/MacOS/Updater",
        "XPCServices/Downloader.xpc/Contents/MacOS/Downloader",
        "XPCServices/Installer.xpc/Contents/MacOS/Installer",
    }
    resources = {
        "Modules/module.modulemap", "Modules/module.private.modulemap", "Resources/Info.plist",
        "Resources/ReleaseNotesColorStyle.css", "Resources/SUUpdateAlert.nib",
        "Resources/SUUpdatePermissionPrompt.nib", "Updater.app/Contents/Info.plist",
        "Updater.app/Contents/PkgInfo", "Updater.app/Contents/_CodeSignature/CodeResources",
        "XPCServices/Downloader.xpc/Contents/Info.plist",
        "XPCServices/Downloader.xpc/Contents/_CodeSignature/CodeResources",
        "XPCServices/Installer.xpc/Contents/Info.plist",
        "XPCServices/Installer.xpc/Contents/_CodeSignature/CodeResources", "_CodeSignature/CodeResources",
    }
    resources.update("Headers/" + name for name in (
        "SPUAppcastSigningValidationStatus.h", "SPUDownloadData.h", "SPUStandardUpdaterController.h",
        "SPUStandardUserDriver.h", "SPUStandardUserDriverDelegate.h", "SPUUpdateCheck.h",
        "SPUUpdatePermissionRequest.h", "SPUUpdater.h", "SPUUpdaterDelegate.h", "SPUUpdaterSettings.h",
        "SPUUserDriver.h", "SPUUserUpdateState.h", "SUAppcast.h", "SUAppcastItem.h", "SUErrors.h", "SUExport.h",
        "SUStandardVersionComparator.h", "SUUpdatePermissionResponse.h", "SUUpdater.h", "SUUpdaterDelegate.h",
        "SUVersionComparisonProtocol.h", "SUVersionDisplayProtocol.h", "Sparkle.h",
    ))
    resources.update("PrivateHeaders/" + name for name in (
        "SPUAppcastItemStateResolver.h", "SPUGentleUserDriverReminders.h", "SPUInstallationType.h",
        "SPUStandardUserDriver+Private.h", "SPUUserAgent+Private.h", "SUAppcastItem+Private.h",
        "SUInstallerLauncher+Private.h",
    ))
    resources.update("Resources/" + locale + ".lproj/Sparkle.strings" for locale in (
        "Base", "ar", "ca", "cs", "da", "de", "el", "es", "fa", "fi", "fr", "he", "hr", "hu", "is", "it", "ja",
        "ko", "nb", "nl", "nn", "pl", "pt-BR", "pt-PT", "ro", "ru", "sk", "sl", "sv", "th", "tr", "uk", "vi",
        "zh_CN", "zh_HK", "zh_TW",
    ))
    for name in resources | binaries:
        path = framework / "Versions/B" / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes((bytes.fromhex("cffaedfe") if name in binaries else b"") + name.encode())
    for name, target in links.items():
        (framework / name).symlink_to(target)


def macho(kind, cpus=(0x01000007, 0x0100000c)):
    header = struct.pack(">II", 0xcafebabe, len(cpus))
    body = b""
    for cpu in cpus:
        header += struct.pack(">5I", cpu, 0, 8 + 20 * len(cpus) + len(body), 32, 0)
        body += struct.pack("<8I", 0xfeedfacf, cpu, 0, kind, 0, 0, 0, 0)
    return header + body


def staged_symbols(package, products):
    library = dict(LibraryIdentifier="macos-arm64_x86_64", LibraryPath="Sparkle.framework", DebugSymbolsPath="dSYMs")
    (package / "Info.plist").write_bytes(plistlib.dumps(dict(AvailableLibraries=[library])))
    symbols = package / "macos-arm64_x86_64/dSYMs"
    for name in ("Sparkle.framework", "Updater.app", "Autoupdate", "Downloader.xpc", "Installer.xpc"):
        bundle = symbols / (name + ".dSYM")
        binary = bundle / "Contents/Resources/DWARF" / Path(name).stem
        binary.parent.mkdir(parents=True)
        binary.write_bytes(macho(10) + name.encode())
        (bundle / "Contents/Info.plist").write_bytes(plistlib.dumps({"CFBundleName": name}))
        for arch in ("aarch64", "x86_64"):
            relocation = binary.parents[1] / "Relocations" / arch / (binary.name + ".yml")
            relocation.parent.mkdir(parents=True)
            relocation.write_text(arch)
        shutil.copytree(bundle, products / bundle.name)
    return symbols


def result(target, suite, names):
    return {"name": target, "children": [{"name": suite, "children": [
        {"name": name + "()", "nodeType": "Test Case", "result": "Passed"} for name in names]}]}


@unittest.skipUnless(Path("/usr/bin/plutil").is_file(), "Xcode project parser requires macOS plutil")
class ProjectTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.source = Path(tmp.name).resolve()
        self.project = self.source / g.PROJECT
        repo = Path(__file__).resolve().parents[1]
        config = g.MAC / "Config/AgentDeck.xcconfig"
        (self.source / config).parent.mkdir(parents=True)
        shutil.copyfile(repo / config, self.source / config)
        for relative in ("project.pbxproj", "xcshareddata/xcschemes/AgentDeck.xcscheme",
                         "xcshareddata/xcschemes/AgentDeckUpdateAcceptance.xcscheme",
                         "project.xcworkspace/xcshareddata/swiftpm/Package.resolved"):
            dest = self.project / relative
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(repo / g.PROJECT / relative, dest)
        self.lock = self.project / "project.xcworkspace/xcshareddata/swiftpm/Package.resolved"

    def test_hosted_merged_project_with_locked_sparkle(self):
        before = g.sha(self.lock)
        cfg = g.configure_project(self.source, hosted=True)
        self.assertEqual(cfg["bundle"], g.DEBUG_ID)
        self.assertEqual(g.sha(self.lock), before)
        self.assertTrue((self.project / "project.xcworkspace/contents.xcworkspacedata").is_file())

    def test_private_schemes_exclude_update_acceptance(self):
        g.configure_project(self.source)
        self.assertEqual({p.stem for p in (self.project / "xcshareddata/xcschemes").glob("*.xcscheme")},
                         {"ResidentAppBuild", "ResidentSharedTests"})
        data = g.xcode_project(self.project / "project.pbxproj")
        objects = data["objects"]
        self.assertFalse(self.lock.exists())
        self.assertFalse(any("Package" in obj["isa"] or "productRef" in obj for obj in objects.values()))
        ref, = [key for key, obj in objects.items() if obj.get("lastKnownFileType") == "wrapper.xcframework"]
        self.assertEqual((self.source / g.MAC / objects[ref]["path"]).resolve(), self.source.parent / g.OFFLINE_PACKAGE)
        app, = [o for o in objects.values() if o["isa"] == "PBXNativeTarget" and o["name"] == "AgentDeck"]
        self.assertCountEqual([objects[p].get("name", objects[p]["isa"]) for p in app["buildPhases"]
                               for key in objects[p].get("files", []) if objects[key].get("fileRef") == ref],
                              ["PBXFrameworksBuildPhase", "Embed Frameworks"])

    def test_shared_scheme_rejected_before_either_projection(self):
        extra = self.project / "xcshareddata/xcschemes/ExtraValidation.xcscheme"
        shutil.copyfile(extra.with_name("AgentDeck.xcscheme"), extra)
        for hosted in (True, False):
            with self.subTest(hosted=hosted), self.assertRaisesRegex(ValueError, "unexpected shared schemes"):
                g.configure_project(self.source, hosted=hosted)
            self.assertFalse((self.project / "project.xcworkspace/contents.xcworkspacedata").exists())

    def test_early_rejections_omit_private_paths(self):
        workspace = self.project / "project.xcworkspace/contents.xcworkspacedata"
        workspace.write_text("private-marker")
        for filename, message in ((workspace, "workspace definition already exists"),
                                  (self.lock, "Sparkle lock missing or unreadable")):
            if filename == self.lock:
                self.lock.unlink()
            evidence = self.source / filename.name
            evidence.mkdir()
            with self.assertRaisesRegex(ValueError, "^" + message + "$"):
                g.configure_project(self.source, hosted=True)
            with patch.object(g, "hosted_prepare", side_effect=lambda *args: g.configure_project(self.source, True)), \
                 self.assertRaises(ValueError) as caught:
                g.hosted_action("hosted-prepare", self.source, self.source, evidence)
            self.assertEqual(str(caught.exception), message)
            self.assertIn(str(filename), (evidence / "prepare-error.log").read_text())
            (evidence / "prepare.log").write_text(f"resident XCTest guard: {caught.exception}\n")
            (evidence / "invocation.exit").write_text("1")
            public = io.StringIO()
            with contextlib.redirect_stdout(public):
                g.hosted_summary(evidence)
            self.assertIn(message, json.loads(public.getvalue())["diagnostics"]["prepare"])
            self.assertNotIn(str(self.source), public.getvalue())
            self.assertNotIn("private-marker", public.getvalue())
            if filename == workspace:
                self.assertEqual(workspace.read_text(), "private-marker")
                workspace.unlink()

    def test_package_checksum_before_unpacking(self):
        def corrupt(root, log, tool, *args, **kwargs):
            self.assertEqual(tool, "/usr/bin/curl")
            self.assertEqual(kwargs["url"], g.SPARKLE_URL)
            Path(args[args.index("--output") + 1]).write_bytes(b"unverified")
            return b"200 "
        with patch.object(g, "package_command", side_effect=corrupt) as command, \
             self.assertRaisesRegex(ValueError, "^Sparkle download failed$"):
            g.prepare_sparkle(self.source, self.source)
        self.assertIn("checksum mismatch", (self.source / "package.log").read_text())
        self.assertEqual(command.call_count, 1)
        self.assertFalse((self.source / g.OFFLINE_PACKAGE).exists())

    redirect = b"https://release-assets.githubusercontent.com/download?private-marker"

    def test_checked_redirect_and_offline_unpack(self):
        calls = []
        timeouts = []

        def run(argv, **kwargs):
            self.assertEqual(argv[:2], ["/usr/bin/sandbox-exec", "-p"])
            self.assertIn("(deny file-write*", argv[2])
            self.assertIn("lsregister", argv[2])
            self.assertNotIn("private-marker", str(argv))
            calls.append(argv[3])
            if argv[3] == "/usr/bin/curl":
                self.assertNotIn("--location", argv)
                self.assertIn("--globoff", argv)
                self.assertEqual(argv[argv.index("--proto") + 1], "=https")
                url = g.SPARKLE_URL.encode() if len(calls) == 1 else self.redirect
                self.assertEqual(kwargs["input"], b'url = "' + url + b'"\n')
                timeouts.append((kwargs["timeout"], argv[argv.index("--max-time") + 1]))
                if len(calls) == 1:
                    return subprocess.CompletedProcess(argv, 0, b"302 " + self.redirect, b"")
                Path(argv[argv.index("--output") + 1]).write_bytes(b"verified")
            else:
                self.assertEqual(argv[3], "/usr/bin/unzip")
                self.assertIn("(deny network*)", argv[2])
                sparkle_fixture(self.source / g.OFFLINE_PACKAGE / g.SPARKLE_SLICE)
            return subprocess.CompletedProcess(argv, 0, b"200 ", b"")

        with patch.object(g.subprocess, "run", side_effect=run), \
             patch.object(g.time, "monotonic", side_effect=[5, 5, 76]), \
             patch.object(g, "SPARKLE_SHA256", g.hashlib.sha256(b"verified").hexdigest()):
            self.assertGreater(g.prepare_sparkle(self.source, self.source)["paths"], 150)
        self.assertEqual(calls, ["/usr/bin/curl", "/usr/bin/curl", "/usr/bin/unzip"])
        self.assertEqual(timeouts, [(120, "120.000"), (49, "49.000")])
        self.assertFalse((self.source / "SourcePackages/Sparkle.zip").exists())
        self.assertNotIn("private-marker", (self.source / "package.log").read_text())

    def test_redirect_refused_before_request(self):
        for url in (b"https://unlisted.example/a", b"http://github.com/a", b"https://github.com.evil.example/a",
                    b"https://github.com@unlisted.example/a", b"https://github.com:444/a",
                    b'https://github.com/a"\nurl="https://unlisted.example/', b"https://github.com\\@example.org/a"):
            with self.subTest(url=url), patch.object(g, "package_command", side_effect=[b"302 " + self.redirect,
                    b"307 " + url, b"200 "]) as command:
                with self.assertRaisesRegex(ValueError, "destination"):
                    g.download_sparkle(self.source, io.BytesIO(), self.source / "archive")
                self.assertEqual(command.call_count, 2)

    def test_redirect_limits_and_timeout(self):
        with patch.object(g, "package_command", return_value=b"302 " + self.redirect) as command:
            with self.assertRaisesRegex(ValueError, "too many"):
                g.download_sparkle(self.source, io.BytesIO(), self.source / "archive")
            self.assertEqual(command.call_count, 5)
            command.reset_mock()
            with patch.object(g.time, "monotonic", side_effect=[1, 2, 121]), \
                 self.assertRaisesRegex(ValueError, "timed out"):
                g.download_sparkle(self.source, io.BytesIO(), self.source / "archive")
            self.assertEqual(command.call_count, 1)

    def test_private_package_failures(self):
        for stage in ("download", "extraction"):
            root = self.source / stage
            root.mkdir()

            def fail(argv, **kwargs):
                if stage == "extraction" and argv[3] == "/usr/bin/curl":
                    Path(argv[argv.index("--output") + 1]).write_bytes(b"verified")
                    return subprocess.CompletedProcess(argv, 0, b"200 ", b"")
                return subprocess.CompletedProcess(argv, 6, b"", b"private-offline " + self.redirect)

            public = io.StringIO()
            with self.subTest(stage=stage), patch.object(g.subprocess, "run", side_effect=fail) as run, \
                 patch.object(g, "SPARKLE_SHA256", g.hashlib.sha256(b"verified").hexdigest()), \
                 contextlib.redirect_stdout(public), contextlib.redirect_stderr(public), \
                 self.assertRaises(ValueError) as caught:
                g.prepare_sparkle(root, root)
            self.assertEqual(str(caught.exception), f"Sparkle {stage} failed")
            self.assertEqual(public.getvalue(), "")
            self.assertEqual(run.call_count, 1 if stage == "download" else 2)
            private = (root / "package.log").read_text()
            self.assertIn("private-offline", private)
            self.assertIn("sandbox-exec", private)
            self.assertIn(str(root), private)
            self.assertNotIn("private-marker", private)

    @unittest.skipUnless(Path("/usr/bin/sandbox-exec").exists(), "requires Darwin sandbox")
    def test_offline_profile_limits_updater_access(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as name:
            root = Path(name)
            source = root / g.OFFLINE_PACKAGE / g.SPARKLE_SLICE
            staged = (root / g.APP_PRODUCT).parent / "Sparkle.framework"
            embedded = root / g.APP_PRODUCT / g.SPARKLE
            sparkle_fixture(source)
            profile = g.sandbox_rules(root, Path("/Applications/Xcode.app/Contents/Developer"), "build")
            self.assertIn("(deny network*)", profile)
            self.assertIn("lsregister", profile)
            self.assertIn(g.private_exec(root, ()), profile)

            def allowed(tool, *args):
                return subprocess.run(["/usr/bin/sandbox-exec", "-p", profile, tool, *map(str, args)],
                                      capture_output=True).returncode == 0

            for target in (staged, embedded):
                target.parent.mkdir(parents=True, exist_ok=True)
                self.assertTrue(allowed("/bin/cp", "-RP", source, target))
                self.assertEqual(os.readlink(target / "Updater.app"), "Versions/Current/Updater.app")
            other = staged / "Other.app"
            other.mkdir()
            (other / "probe").touch()
            member = "Versions/B/Updater.app/Contents/Info.plist"
            self.assertTrue(allowed("/bin/cat", source / member))
            self.assertTrue(allowed("/bin/cat", source / "Updater.app/Contents/Info.plist"))
            self.assertFalse(allowed("/bin/cat", other / "probe"))
            self.assertFalse(allowed("/usr/bin/touch", source / member))
            self.assertFalse(allowed("/usr/bin/touch", source / "Versions/B/Sparkle"))
            self.assertTrue(allowed("/usr/bin/touch", staged / (member + ".new")))
            self.assertTrue(allowed("/usr/bin/touch", embedded / (member + ".new")))
            self.assertFalse(allowed("/usr/bin/touch", other / "new"))

    def test_reject_different_package_revision(self):
        lock = g.load(self.lock)
        lock["pins"][0]["state"]["revision"] = "0" * 40
        g.dump(self.lock, lock)
        with self.assertRaisesRegex(ValueError, "pin"):
            g.configure_project(self.source, hosted=True)

    def test_reject_foreign_routing(self):
        pbx = self.project / "project.pbxproj"
        original = pbx.read_text()
        for old, new in (('projectDirPath = "";', 'projectDirPath = "foreign";'),
                         ("github.com/sparkle-project", "example.invalid/other"),
                         ("exactVersion", "branch"), ("packageReferences = (", "packageReferences = (OTHER,")):
            with self.subTest(old=old), self.assertRaises(ValueError):
                pbx.write_text(original.replace(old, new))
                g.configure_project(self.source, hosted=True)


class SelectorTests(unittest.TestCase):
    repo = Path(__file__).resolve().parents[1]
    routing = "AgentDeckSharedTests/ResidentReadRoutingTests"
    drain = "AgentDeckAppTests/ResidentAppDrainTests"
    handoff = "AgentDeckAppTests/ResidentHandoffTests"
    method = "testPairedReadsReuseOneChildAndSendTheOriginalSelectors"

    def test_shell_accepts_only_current_classes_and_methods(self):
        script = self.repo / "scripts/test-resident-xcode.sh"
        text = script.read_text()
        # Exercise only the admission prefix. Never create a build root or
        # call the developer toolchain, even for a successful selection.
        prefix = text[:text.index("root=$(mktemp")]
        self.assertIn('"-only-testing:$selector" test-without-building', text)
        self.assertIn('results "$private_source" "$selector"', text)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "scripts").mkdir()
            (root / "scripts/selector.sh").write_text(prefix)
            shutil.copyfile(self.repo / "scripts/resident-xcode-harness.py", root / "scripts/resident-xcode-harness.py")
            (root / g.TEST_SOURCE).parent.mkdir(parents=True)
            (root / "apps/macos/AgentDeckAppTests").mkdir(parents=True)
            for source in (*g.SUITE_SOURCES.values(), *g.APP_SUITES.values()):
                shutil.copyfile(self.repo / source, root / source)
            # The route an App suite is handed to. It only records the request.
            (root / "scripts/test-macos-app.sh").write_text(f'printf "%s\\n" "$@" > {root}/handed\n')
            drained = self.drain + "/testTheRunningAppCatchesSIGTERM"
            for args, status in [([self.drain], 0), ([drained], 0), ([self.drain + "/testMissing"], 2),
                                 ([self.handoff], 0), ([self.handoff + "/testAnExchangedBundleNeverOpensTheLock"], 0),
                                 ([self.handoff + "/testTheRunningAppCatchesSIGTERM"], 2), (["AgentDeckSharedTests/ResidentHandoffTests"], 2),
                                 (["AgentDeckSharedTests/ResidentAppDrainTests"], 2), (["AgentDeckAppTests/AppUpdaterTests"], 2),
                                 (["--allow-xcode-registration", self.drain], 2), ([self.routing], 0), ([self.routing + "/" + self.method], 0),
                                 ([g.SUITE], 0), ([g.SUITE + "/testEmbeddedHelperHandshakeAndMiss"], 0),
                                 (["--allow-xcode-registration", g.SUITE], 0),
                                 (["--allow-xcode-registration", self.routing], 2),
                                 ([self.routing, g.SUITE], 2), ([self.routing + "/../" + self.method], 2),
                                 ([self.routing + "/test*"], 2), ([self.routing + "/testEmbeddedHelperHandshakeAndMiss"], 2),
                                 (["AgentDeckSharedTests/ResidentScanDrainTests"], 2),
                                 (["AgentDeckAppTests/ResidentReadRoutingTests"], 2)]:
                with self.subTest(args=args):
                    handed = root / "handed"
                    handed.unlink(missing_ok=True)
                    run = subprocess.run(["/bin/bash", str(root / "scripts/selector.sh"), *args], capture_output=True)
                    self.assertEqual(run.returncode, status, run.stderr)
                    wanted = ["--only-testing", *args] if status == 0 and args[0].startswith("AgentDeckAppTests/") else None
                    self.assertEqual(handed.read_text().splitlines() if handed.exists() else None, wanted)

    def test_an_app_suite_never_enters_the_private_route(self):
        # That route neither builds nor launches a test host.
        with self.assertRaisesRegex(ValueError, "selector"):
            g.main(["selector", str(self.repo), self.drain, "0"])
        with self.assertRaisesRegex(ValueError, "selector"):
            g.main(["selector", str(self.repo), self.handoff, "0"])
        g.main(["app-selector", str(self.repo), self.drain])
        g.main(["app-selector", str(self.repo), self.handoff])
        with self.assertRaisesRegex(ValueError, "selector"):
            g.main(["app-selector", str(self.repo), self.routing])

    @unittest.skipUnless(Path("/usr/bin/sandbox-exec").exists(), "requires Darwin sandbox")
    def test_shell_gives_only_the_result_reader_no_bootstrap(self):
        # The real end of the script, with inert tools that tell what they get.
        text = (self.repo / "scripts/test-resident-xcode.sh").read_text()
        parts = [text[text.index(start):text.index(end)] for start, end in (
            ("isolated=(", "goroot="), ("run_stage() {", '"$python" -I -S -B "$guard" canaries'), ("runner_env=(", "\"$python\" -I -S -B \"$guard\" test-before"))]
        with tempfile.TemporaryDirectory(prefix="agentdeck-macos-xctest.", dir="/private/tmp") as tmp:
            root = Path(tmp)
            (root / "tmp").mkdir()
            (root / "test-run.sb").write_text("(version 1)(allow default)")
            for name in ("xcodebuild", "xcresulttool"):
                tool = root / name
                tool.write_text(f"#!{sys.executable} -ISB\nimport json, os, sys\n"
                                f"json.dump([sys.argv[1:], dict(os.environ), os.confstr(65537)], open({str(tool) + '.json'!r}, 'w'))\nprint('read')\n")
                tool.chmod(0o700)
            names = dict(root=root, home=root / "home", developer="/D", helper_sha="sha", root_id="1:2", arch="arch", test_plan="plan", evidence=root,
                         selector=self.routing, xcodebuild=root / "xcodebuild", xcresulttool=root / "xcresulttool",
                         python="/usr/bin/true", guard="guard", repo_root="repo", private_source="source")
            script = "set -euo pipefail\n" + "".join(f"{name}={shlex.quote(str(value))}\n" for name, value in names.items())
            script += (self.repo / "scripts/macos-build-lock.sh").read_text() + "".join(parts) + text[text.index("test_started=1"):]
            ran = subprocess.run(["/bin/bash", "-c", script], capture_output=True, stdin=subprocess.DEVNULL)
            self.assertEqual((ran.returncode, ran.stderr), (0, b""))
            self.assertEqual((root / "test-results.json").read_text(), "read\n")
            seen = {name: json.loads((root / (name + ".json")).read_text()) for name in ("xcodebuild", "xcresulttool")}
            self.assertEqual({name: env.get("XPC_NULL_BOOTSTRAP") for name, (_, env, _) in seen.items()}, dict(xcodebuild=None, xcresulttool="1"))
            self.assertEqual({name: folder == tmp + "/tmp/" for name, (_, _, folder) in seen.items()}, dict(xcodebuild=False, xcresulttool=True))
            self.assertEqual(seen["xcresulttool"][0], ["get", "test-results", "tests", "--path", tmp + "/Resident.xcresult"])
            self.assertEqual(seen["xcodebuild"][0][-1], "test-without-building")

    def test_explicit_class_and_exact_method_only(self):
        for selected in (self.routing, self.routing + "/" + self.method):
            try:
                suite, names = g.selector(self.repo, selected, "0")
            except ValueError as error:
                self.fail(f"routing selector refused: {error}")
            self.assertEqual(suite, self.routing)
            self.assertIn(self.method, names)
            if selected == self.routing:
                self.assertGreaterEqual(len(names), 20)
            else:
                self.assertEqual(names, {self.method})
        for bad in (self.routing + "/test*", self.routing + "/test?", self.routing + "/../" + self.method,
                    self.routing + "/" + self.method + "/../" + self.method,
                    self.routing + "/" + self.method + "/more", self.routing + "/" + self.method + "()",
                    self.routing + "/testEmbeddedHelperHandshakeAndMiss", self.routing + "/", g.SUITE + "/" + self.method,
                    "AgentDeckAppTests/ResidentAppDrainTests", "AgentDeckSharedTests/ResidentRefreshIntentTests"):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                g.selector(self.repo, bad, "0")
        with self.assertRaisesRegex(ValueError, "registration"):
            g.selector(self.repo, self.routing, "1")

    def test_routing_results_match_only_selected_cases(self):
        methods = g.test_names(self.repo, self.routing)
        with tempfile.TemporaryDirectory() as tmp, contextlib.redirect_stdout(io.StringIO()):
            path = Path(tmp) / "results.json"
            def check(selected, suite, names, target=g.SHARED, status="Passed"):
                tree = result(target, suite, names)
                for case in tree["children"][0]["children"]:
                    case["result"] = status
                g.dump(path, dict(testNodes=[tree]))
                return g.results(self.repo, selected, path)
            cls = "ResidentReadRoutingTests"
            single = self.routing + "/" + self.method
            self.assertEqual(check(self.routing, cls, methods), dict(passed=len(methods), skipped=0))
            self.assertEqual(check(single, cls, [self.method]), dict(passed=1, skipped=0))
            for args in ((self.routing, cls, []), (self.routing, cls, methods - {self.method}),
                         (single, cls, methods), (single, cls, [self.method, self.method]),
                         (single, "ResidentHelperSessionTests", [self.method]), (single, cls, [self.method], g.APP_TESTS),
                         (single, cls, [self.method], g.SHARED, "Skipped"), (single, cls, [self.method], g.SHARED, "Failed"),
                         (g.SUITE + "/testEmbeddedHelperHandshakeAndMiss", cls, ["testEmbeddedHelperHandshakeAndMiss"])):
                with self.subTest(selected=args[0], suite=args[1]), self.assertRaises(ValueError):
                    check(*args)

    def test_empty_and_duplicate_routing_sources_are_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            file = repo / g.SUITE_SOURCES[self.routing]
            file.parent.mkdir(parents=True)
            for count in (0, 2):
                file.write_text("final class ResidentReadRoutingTests: XCTestCase {\n" +
                                "    func testRead() {}\n" * count + "}\n")
                with self.assertRaises(ValueError):
                    g.selector(repo, self.routing, "0")

    def test_unlisted_class_stays_closed_even_if_source_exists(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            file = repo / g.TEST_SOURCE.with_name("ResidentScanDrainTests.swift")
            file.parent.mkdir(parents=True)
            file.write_text("final class ResidentScanDrainTests: XCTestCase {\n    func testRead() {}\n}\n")
            for suffix in ("", "/testRead"):
                with self.assertRaisesRegex(ValueError, "unsupported resident XCTest selector"):
                    g.selector(repo, "AgentDeckSharedTests/ResidentScanDrainTests" + suffix, "0")

    @unittest.skipUnless(Path("/usr/bin/sandbox-exec").exists(), "requires Darwin sandbox")
    def test_routing_policy_only_allows_the_inert_fixture(self):
        with tempfile.TemporaryDirectory(prefix="agentdeck-macos-xctest.case-1 with space.", dir="/private/tmp") as tmp:
            root = Path(tmp)
            developer = Path("/Applications/Xcode.app/Contents/Developer")
            regular = g.sandbox_rules(root, developer, "test-run")
            routing = g.sandbox_rules(root, developer, "routing-run", (root / g.INNER_HELPER,))
            self.assertIn("(deny network*)", routing)
            self.assertIn("(deny file-map-executable ", routing)
            folder = root / "tmp/agentdeck-read-routing.123aBC"
            folder.mkdir(parents=True)
            helpers = folder / "RoutingFixture.app/Contents/Helpers"
            helper = helpers / "agentdeck"
            def allowed(profile, *args):
                return subprocess.run(["/usr/bin/sandbox-exec", "-p", profile, *args], capture_output=True).returncode == 0
            self.assertFalse(allowed(regular, "/bin/mkdir", "-p", helpers))
            self.assertTrue(allowed(routing, "/bin/mkdir", "-p", helpers))
            self.assertTrue(allowed(routing, "/usr/bin/touch", helper))
            self.assertTrue(allowed(routing, "/bin/chmod", "0700", helper))
            self.assertTrue(allowed(routing, "/bin/test", "-x", helper))
            self.assertTrue(allowed(routing, "/bin/cat", helper))
            self.assertFalse(allowed(regular, "/bin/test", "-x", helper))
            unrelated = folder / "agentdeck"
            unrelated.touch(mode=0o700)
            self.assertFalse(allowed(routing, "/bin/test", "-x", unrelated))
            embedded = root / g.INNER_HELPER
            embedded.parent.mkdir(parents=True)
            embedded.touch(mode=0o700)
            self.assertFalse(allowed(routing, "/bin/test", "-x", embedded))
            home = folder / "home"
            home.mkdir()
            alias = home / "Current.app"
            other = root / "tmp/agentdeck-read-routing.aBc123/RoutingFixture.app"
            self.assertTrue(allowed(routing, "/bin/mkdir", "-p", other / "Contents/Helpers"))
            self.assertTrue(allowed(routing, "/usr/bin/touch", other / "Contents/Helpers/agentdeck"))
            self.assertTrue(allowed(routing, "/bin/chmod", "0700", other / "Contents/Helpers/agentdeck"))
            for bundle in (folder / "RoutingFixture.app", other):
                self.assertTrue(allowed(routing, "/bin/ln", "-s", bundle, alias))
                self.assertTrue(allowed(routing, "/bin/cat", alias / "Contents/Helpers/agentdeck"))
                self.assertTrue(allowed(routing, "/bin/test", "-x", alias / "Contents/Helpers/agentdeck"))
                self.assertTrue(allowed(routing, "/bin/rm", alias))
            self.assertFalse(allowed(routing, "/usr/bin/touch", helpers / "other"))
            self.assertFalse(allowed(routing, "/bin/mkdir", folder / "Other.app"))
            self.assertFalse(allowed(routing, "/bin/mkdir", root / "tmp/RoutingFixture.app"))
            self.assertFalse(allowed(routing, "/bin/mkdir", home / "Other.app"))
            self.assertTrue(allowed(routing, "/bin/mv", folder / "RoutingFixture.app", home / "old.app"))
            self.assertTrue(allowed(routing, "/bin/cat", home / "old.app/Contents/Helpers/agentdeck"))
            self.assertFalse(allowed(routing, "/bin/test", "-x", home / "old.app/Contents/Helpers/agentdeck"))

    def test_resident_policies_write_nothing_outside_the_root(self):
        with tempfile.TemporaryDirectory(prefix="agentdeck-macos-xctest.", dir="/private/tmp") as tmp:
            root, temp = Path(tmp, "root"), Path(tmp, "T")
            slot = temp / "TemporaryItems/NSIRD_xcodebuild_aB3dE6"
            root.mkdir()
            slot.mkdir(parents=True)
            (slot / "x.plist").touch()
            with patch.object(g, "mac_temporary", return_value=temp):
                profiles = [g.sandbox_rules(root, Path("/Applications/Xcode.app/Contents/Developer"), stage, files)
                            for stage, files in (("test-run", ()), ("routing-run", (root / g.INNER_HELPER,)))]
            for profile in profiles:
                def allowed(*args):
                    return subprocess.run(["/usr/bin/sandbox-exec", "-p", profile, *args], capture_output=True,
                                          stdin=subprocess.DEVNULL).returncode == 0
                self.assertTrue(allowed("/bin/mkdir", "-p", root / "tmp/a"))
                for args in (("/bin/mkdir", temp / "x"), ("/bin/mkdir", slot.parent / "NSIRD_xcodebuild_123456"),
                             ("/usr/bin/touch", slot / "x.plist"), ("/usr/bin/touch", slot / "y.plist"),
                             ("/bin/chmod", "0500", slot), ("/bin/chmod", "0500", slot.parent), ("/bin/rm", slot / "x.plist"),
                             ("/bin/mv", slot / "x.plist", root / "x.plist"), ("/bin/rmdir", slot.parent),
                             ("/usr/bin/touch", f"/private/var/tmp/{Path(tmp).name}"),
                             *(("/bin/sh", "-c", ": > /dev/" + name) for name in ("null", "zero", "ptmx", "tty")),
                             ("/usr/bin/script", "-q", root / "tmp/typescript", "/usr/bin/true")):
                    self.assertFalse(allowed(*args), args)

    # The rules of a local run for one fixed input. A change here is a change of
    # the local sandbox and needs its own decision.
    LOCAL_RULES = {
        "go": "bacd2f1c5fab9de378b24e3ae64c5d4d5a4cc702d25ad07a3eb2bb7fe45b34ef",
        "embedded": "195c5e89884d7c37d71a8e235e37145875b9777f80db2ece8f8f73dd6ee9e93a",
        "inspect": "bafde8a03bba1d6c373d7b09e10fcd9858de8248e5d41b3ee63f034d71c41571",
        "build": "557dfa4c7bb5193eb92934cc1c743ce59d7baeb7b8d26076ad741ccf6e58821b",
        "test-build": "88a6461917e519e3d90ddb9cdd530021f81580e813af9dfd667da991da8b6e8d",
        "registration": "3d87c4388fbf755fe49209b43d619d21e617522023b8b8b2a86bcb5550f57433",
        "test-run": "df309a8eb99cccfb9ce39cf490fe6ac0aad1964c91dd91dd86a38be8b43667f9",
        "routing-run": "0a953dcf025eda2d076d37b469972d8d312add7ae1224a975bf6024d7551a04c",
    }

    @staticmethod
    def fixed_rules(stage, **options):
        root = Path("/private/tmp/agentdeck-macos-xctest.FIXED")
        folders = {"DARWIN_USER_TEMP_DIR": Path("/private/var/folders/ab/cd/T"), "DARWIN_USER_CACHE_DIR": Path("/private/var/folders/ab/cd/C")}
        with patch.object(g, "mac_temporary", side_effect=folders.get), patch.object(g, "canonical", side_effect=lambda path: path), \
                patch.object(g.pwd, "getpwuid", return_value=type("User", (), dict(pw_dir="/Users/nobody"))):
            return g.sandbox_rules(root, Path("/Applications/Xcode.app/Contents/Developer"), stage, (root / "tool",), **options)

    def test_local_rules_are_pinned(self):
        for stage, digest in self.LOCAL_RULES.items():
            with self.subTest(stage=stage):
                self.assertEqual(hashlib.sha256(self.fixed_rules(stage).encode()).hexdigest(), digest)

    def test_hosted_rules_add_one_exception_to_the_test_stages(self):
        release = (' (require-all (process-path "/Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild") (require-any '
                   '(literal "/dev/null") (literal "/dev/ptmx") '
                   '(require-all (regex #"^/dev/ttys[0-9]+$") (extension "com.apple.sandbox.pty")) '
                   '(regex #"^/private/var/folders/ab/cd/T/TemporaryItems/NSIRD_xcodebuild_' + "[A-Za-z0-9]" * 6 + '(/|$)")))')
        for stage in self.LOCAL_RULES:
            with self.subTest(stage=stage):
                text = self.fixed_rules(stage, hosted=True)
                self.assertEqual(text.count(release), 1 if stage in ("test-run", "routing-run") else 0)
                self.assertEqual(text.replace(release, ""), self.fixed_rules(stage))

    @unittest.skipUnless(Path("/usr/bin/sandbox-exec").exists(), "requires Darwin sandbox")
    def test_hosted_release_serves_one_program_and_nothing_near_it(self):
        # This interpreter stands in for xcodebuild. It cannot run under the whole
        # profile everywhere, so take the one rule that holds the release.
        name = g.ctypes.create_string_buffer(4096)
        g.ctypes.CDLL("/usr/lib/libproc.dylib").proc_pidpath(os.getpid(), name, len(name))
        code = """if True:
            import json, os, sys
            root, temp, terminal = sys.argv[1:]
            slot, result = temp + "/TemporaryItems/NSIRD_xcodebuild_123456", {}
            def attempt(label, action):
                try: action(); result[label] = True
                except PermissionError: result[label] = False
            def spawn(path, target):
                files = [(os.POSIX_SPAWN_OPEN, 1, target, os.O_RDWR, 0)] if target else []
                if os.waitstatus_to_exitcode(os.waitpid(os.posix_spawn(path[0], path, {}, file_actions=files), 0)[1]): raise PermissionError
            def create(path): os.close(os.open(path, os.O_CREAT | os.O_WRONLY, 0o600))
            def atomic():
                os.mkdir(slot); create(slot + "/x"); os.rename(slot + "/x", root + "/x"); os.rmdir(slot)
            attempt("atomic", atomic)
            attempt("null", lambda: os.close(os.open("/dev/null", os.O_WRONLY)))
            attempt("spawn-null", lambda: spawn(["/usr/bin/true"], "/dev/null"))
            attempt("terminal", lambda: spawn(["/usr/bin/true"], os.ttyname(os.openpty()[1])))
            attempt("foreign-terminal", lambda: os.close(os.open(terminal, os.O_WRONLY | os.O_NOCTTY)))
            attempt("zero", lambda: os.close(os.open("/dev/zero", os.O_WRONLY)))
            for label in ("TemporaryItems/NSIRD_xctest_123456", "TemporaryItems/NSIRD_xcodebuild_1234567", "TemporaryItems/NSIRD_xcodebuild_12345",
                          "TemporaryItems/other", "NSIRD_xcodebuild_123456", "12345678-1234-1234-1234-123456789ABC"):
                attempt(label, lambda: os.mkdir(temp + "/" + label))
            attempt("items", lambda: os.chmod(temp + "/TemporaryItems", 0o700))
            attempt("child", lambda: spawn(["/bin/mkdir", slot], None))
            print(json.dumps(result))
        """
        with tempfile.TemporaryDirectory(prefix="agentdeck-macos-xctest.", dir="/private/tmp") as tmp:
            root, temp = Path(tmp, "root"), Path(tmp, "T")
            root.mkdir()
            (temp / "TemporaryItems").mkdir(parents=True)
            developer = Path("/Applications/Xcode.app/Contents/Developer")
            terminal, other = os.openpty()
            try:
                for hosted, program in ((True, os.fsdecode(name.value)), (True, "/usr/bin/true"), (False, None)):
                    for stage in ("test-run", "routing-run"):
                        with self.subTest(hosted=hosted, program=program, stage=stage), patch.object(g, "mac_temporary", return_value=temp):
                            lines = g.sandbox_rules(root, developer, stage, hosted=hosted).splitlines()
                            rule = next(line for line in lines if line.startswith("(deny file-write* (require-not (require-any "))
                            if program:
                                rule = rule.replace(g.quote(developer / "usr/bin/xcodebuild"), g.quote(program))
                                self.assertIn(g.quote(program), rule)
                            output = subprocess.run(["/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)" + rule, sys.executable,
                                                     "-I", "-S", "-B", "-c", code, root, temp, os.ttyname(other)],
                                                    capture_output=True, stdin=subprocess.DEVNULL, check=True).stdout
                            found = json.loads(output)
                            served = {"atomic", "null", "spawn-null", "terminal"} if program and program != "/usr/bin/true" else set()
                            self.assertEqual({label for label, done in found.items() if done}, served)
                            self.assertEqual(len(found), 14)
                            self.assertEqual(os.listdir(temp / "TemporaryItems"), [])
            finally:
                os.close(terminal)
                os.close(other)

    @unittest.skipUnless(Path("/usr/bin/sandbox-exec").exists(), "requires Darwin sandbox")
    def test_a_process_without_a_bootstrap_takes_its_temporary_folder_from_tmpdir(self):
        # The result reader depends on this. NSTemporaryDirectory asks confstr too.
        with tempfile.TemporaryDirectory(prefix="agentdeck-macos-xctest.", dir="/private/tmp") as tmp:
            Path(tmp, "tmp").mkdir()
            env = g.hosted_env(Path(tmp), Path("/Applications/Xcode.app/Contents/Developer"))
            for extra, inside in (({}, False), (dict(XPC_NULL_BOOTSTRAP="1"), True)):
                found = subprocess.run(["/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", sys.executable, "-I", "-S", "-c",
                                        "import os; print(os.confstr(65537))"], env=dict(env, **extra), check=True,
                                       capture_output=True, text=True).stdout.strip()
                self.assertEqual(found == tmp + "/tmp/", inside, found)

    def test_stage_processes_follow_only_the_descendants_of_the_stage(self):
        stranger = subprocess.Popen(["/bin/sleep", "20"], start_new_session=True)
        orphan = None
        try:
            record, started = {}, time.time()
            # The child starts a grandchild, which outlives it as an orphan.
            code = ("import os, subprocess, time; time.sleep(.1); p = subprocess.Popen(['/bin/sleep', '5'], stdout=2); "
                    "print(os.getpid(), p.pid, flush=True); time.sleep(.2)")
            with g.stage_processes(record):
                output = subprocess.run([sys.executable, "-I", "-S", "-c", code], stdout=subprocess.PIPE, check=True).stdout
                time.sleep(.2)
            ended = time.time()
            child, orphan = map(int, output.split())
            lives = {pid: (born, seen) for pid, born, seen, _ in record["spans"]}
            self.assertEqual(set(lives), {child, orphan})
            self.assertTrue(started - .1 <= lives[child][0] <= lives[orphan][0] <= lives[child][1] < lives[orphan][1] <= ended)
            self.assertGreater(lives[orphan][1] - lives[child][1], .1)
            self.assertIsNone(record["gap"])
        finally:
            stranger.kill()
            stranger.wait()
            if orphan:
                with contextlib.suppress(ProcessLookupError):
                    os.kill(orphan, 9)

    def test_stage_processes_sample_a_whole_tree_and_once_more_at_the_end(self):
        for last in (False, True):
            watch = g.StageProcesses()
            tree = subprocess.Popen(["/bin/sh", "-c", "/bin/sleep 5 & echo $!; wait"], stdout=subprocess.PIPE)
            leaf = int(tree.stdout.readline())
            try:
                if last:
                    watch.done.set()
                    watch.run()
                else:
                    watch.sample()
                self.assertEqual([span[0] for span in watch.spans], [tree.pid, leaf])
            finally:
                os.kill(leaf, 9)
                tree.communicate()

    def test_stage_processes_see_children_that_live_for_milliseconds(self):
        record = {}
        with g.stage_processes(record):
            subprocess.run(["/bin/bash", "-c", "for i in {1..50}; do /usr/bin/true; done"], check=True)
        # Leave room for a busy machine; sampling by time alone sees a few.
        self.assertGreater(len(record["spans"]), 40)

    def test_stage_processes_failures_do_not_reach_the_stage(self):
        class Stuck(g.StageProcesses):
            def join(self, timeout=None):
                pass

            def is_alive(self):
                return True

        seen = [[1, 2.0, 3.0, {5, 4}]]
        for gap, broken in (
            ("observer-start", patch.object(g.ctypes, "CDLL", side_effect=OSError)),
            ("observer-start", patch.object(g.StageProcesses, "start", side_effect=RuntimeError)),
            ("observer-stopped", patch.object(g.StageProcesses, "sample", side_effect=OSError)),
            ("observer-stopped", patch.object(g.StageProcesses, "sample", lambda watch: (watch.spans.extend(seen), 1 / 0))),
            ("observer-late", patch.object(g, "StageProcesses", Stuck)),
            ("observer-empty", patch.object(g.StageProcesses, "sample")),
            (None, patch.object(g.StageProcesses, "sample", lambda watch: watch.spans.__setitem__(slice(None), seen))),
        ):
            with self.subTest(gap=gap):
                record = dict(gap=None, spans=[])
                with broken, patch.object(g.threading, "excepthook") as reported:
                    try:
                        with g.stage_processes(record):
                            time.sleep(.05)
                    except Exception as error:
                        self.fail(f"the watcher reached the stage: {error!r}")
                reported.assert_not_called()
                self.assertEqual(record["gap"], gap)
                if gap is None:
                    self.assertEqual(record["spans"], [[1, 2.0, 3.0, [4, 5]]])
        with self.assertRaises(KeyError), g.stage_processes({}):
            raise KeyError

    def watch(self, *processes):
        # An observer over a table of processes: number -> parent, birth, threads.
        table = dict(processes)

        class Library:
            def proc_listchildpids(self, pid, pids, size):
                found = [child for child, info in table.items() if info[0] == pid]
                pids[:len(found)] = found
                return len(found)

            def proc_pidinfo(self, pid, flavor, arg, buffer, size):
                if pid not in table:
                    return 0
                parent, born, threads = table[pid]
                if flavor == 28:
                    buffer[:len(threads)] = threads
                    return 8 * len(threads)
                g.struct.pack_into("I", buffer, 16, parent)
                g.struct.pack_into("QQ", buffer, 120, int(born), round(born % 1 * 1e6))
                return size

        table[os.getpid()] = (1, 50, [1])
        with patch.object(g.ctypes, "CDLL", return_value=Library()), patch.object(g.StageProcesses, "watch"):
            watch = g.StageProcesses()
        watch.watch = lambda pid: None
        return watch, table

    def at(self, watch, moment):
        with patch.object(g.time, "time", return_value=moment):
            watch.sample()

    def test_a_reused_process_number_is_another_process(self):
        me = os.getpid()
        text = "Sandbox: xctest(777) deny(1) file-write-data /dev/ptmx"

        def rows(watch, moment, thread):
            stamp = datetime.fromtimestamp(moment).astimezone().strftime("%Y-%m-%d %H:%M:%S.%f%z")
            event = dict(processID=0, subsystem="com.apple.sandbox.reporting", category="violation", timestamp=stamp,
                         threadID=thread, eventMessage=text)
            found = g.public_denials([event], 100, 120, watch.spans)
            return len(found["rows"]), found["unbound_events"]

        watch, table = self.watch()
        table[777] = (me, 105, [7])
        self.at(watch, 110)
        # Another process gets the number before the next look.
        table[777] = (1, 112, [8])
        self.at(watch, 114)
        self.assertEqual(watch.spans, [[777, 105, 110, {7}]])
        self.assertEqual([rows(watch, *event) for event in ((103, 6), (109, 7), (113, 8), (111, 8), (111, 7))],
                         [(0, 1), (1, 0), (0, 1), (0, 1), (1, 0)])
        # The same number, back in the stage, is one more process of it.
        table[777] = (me, 115, [9])
        self.at(watch, 116)
        self.assertEqual(watch.spans, [[777, 105, 110, {7}], [777, 115, 116, {9}]])
        self.assertEqual(rows(watch, 113, 8), (0, 1))

    def test_a_number_reused_between_two_looks_is_not_taken_over(self):
        me = os.getpid()
        # The number changes after its threads were read, and before the check.
        watch, table = self.watch()
        table[777] = (me, 105, [7])
        self.at(watch, 110)
        identity = watch.identity

        def reused(pid):
            if pid == 777:
                table[777] = (1, 112, [8])
            return identity(pid)
        table[777] = (me, 105, [7, 6])
        watch.identity = reused
        self.at(watch, 114)
        self.assertEqual((watch.spans, watch.alive), ([[777, 105, 110, {7}]], []))
        # A listed child that is no longer a child of its parent.
        watch, table = self.watch()
        table[777], identity = (me, 105, [7]), watch.identity
        watch.identity = reused
        self.at(watch, 110)
        self.assertEqual(watch.spans, [])
        # A parent whose number already means a stranger with children.
        watch, table = self.watch()
        table[777] = (me, 105, [7])
        self.at(watch, 110)
        children = watch.children

        def stolen(pid):
            if pid == 777:
                table.update({777: (1, 112, [8]), 778: (777, 113, [9])})
            return children(pid)
        watch.children = stolen
        self.at(watch, 114)
        self.assertEqual([span[:3] for span in watch.spans], [[777, 105, 114]])

    def test_children_from_before_the_stage_are_known_by_birth(self):
        me = os.getpid()
        watch, table = self.watch((777, (me, 60, [7])), (778, (777, 61, [8])))
        self.at(watch, 110)
        self.assertEqual(watch.spans, [])
        table[777] = (me, 112, [9])
        self.at(watch, 114)
        self.assertEqual([span[:2] for span in watch.spans], [[777, 112], [778, 61]])

    def test_an_unreadable_process_list_is_a_failure(self):
        for count in (-1, 1024):
            watch, _ = self.watch()
            watch.library = unittest.mock.Mock(proc_listchildpids=lambda *_: count)
            with self.assertRaises(ValueError):
                watch.sample()

    def test_stage_processes_know_the_threads_of_a_process(self):
        watch = g.StageProcesses()
        self.assertIn(threading.get_native_id(), watch.threads(os.getpid()))
        self.assertEqual(watch.threads(0x7ffffff0), [])

    def test_a_probe_tells_who_was_refused_and_when(self):
        with tempfile.TemporaryDirectory() as tmp:
            path, started = Path(tmp).resolve() / "resident.probe1", time.time()
            pid, born, ended, target = g.sandbox_probe(path)
            self.assertTrue(started - .001 <= born < ended <= time.time())
            self.assertEqual(target, str(path))
            with self.assertRaises(ProcessLookupError):
                os.kill(pid, 0)
            # Without the rule the same command reads the file.
            with patch.object(g, "quote", return_value='"/x"'), self.assertRaises(g.DiagnosticGap) as caught:
                g.sandbox_probe(path)
            self.assertEqual(str(caught.exception), "probe-failed")

    log_gaps = {"log-query": "the kernel log cannot be queried here",
                "log-silent": "the kernel log answers, but does not show the refusals of our probes"}

    def test_sandbox_denials_bind_real_events_to_the_stage(self):
        # Inert tools under a synthetic profile. The kernel charges a refused
        # spawn to the caller, which is how a test runner fails to start.
        profile = ('(version 1)(allow default)(deny file-write* (literal "/dev/null") (literal "/dev/ptmx"))'
                   '(deny process-exec (literal "/bin/date"))')
        inner = ("import os\nfor path, actions in (('/bin/date', []), ('/usr/bin/true', [(os.POSIX_SPAWN_OPEN, 1, '/dev/null', 1, 0)])):\n"
                 "    try: os.posix_spawn(path, [path], {}, file_actions=actions)\n    except PermissionError: pass\n")
        command = ["/usr/bin/sandbox-exec", "-p", profile]
        run, probe, own, logged = subprocess.run, g.sandbox_probe, [], []

        def probed(path):
            found = probe(path)
            own.append(found[0])
            return found

        def asked(argv, **options):
            # Ask the log only about processes that this test has started.
            if argv[0] == "/usr/bin/log":
                spans = json.loads((evidence / "resident-processes.json").read_text())["spans"]
                own.extend(span[0] for span in spans)
                ours = " OR ".join(f'eventMessage CONTAINS "({pid}) deny"' for pid in own)
                argv = [*argv[:-1], f"{argv[-1]} AND ({ours})"]
                answer = run(argv, **options)
                logged.append(answer.stdout)
                return answer
            return run(argv, **options)

        with tempfile.TemporaryDirectory() as tmp:
            evidence = Path(tmp)
            # A stranger with the same refusals at the same time.
            stranger = subprocess.Popen([*command, sys.executable, "-I", "-S", "-c", "import time\nwhile True:\n    " +
                                         inner.replace("\n", "\n    ") + "time.sleep(.05)"], stdin=subprocess.DEVNULL)
            own.append(stranger.pid)
            try:
                time.sleep(.3)
                with patch.object(g, "sandbox_probe", probed), patch.object(subprocess, "run", asked), \
                        self.assertRaises(SystemExit) as caught:
                    # The clock of the log may be behind: refusals from the very beginning would be missing.
                    g.hosted_stage(evidence, "resident", [*command, sys.executable, "-I", "-S", "-c", "import time; time.sleep(.5)\n" +
                                                          inner + "time.sleep(.2)\nraise SystemExit(65)"], None)
            finally:
                stranger.kill()
                stranger.wait()
            self.assertEqual(caught.exception.code, 65)
            found = g.hosted_diagnostics(evidence)["phase_denials"]["resident"]
            if found.get("unavailable") in self.log_gaps:
                self.skipTest(self.log_gaps[found["unavailable"]])
            self.assertLessEqual({int(pid) for pid in re.findall(rb"\((\d+)\) deny", b"".join(logged))}, set(own))
            self.assertEqual([(row["process"], row["operation"], row["kind"], row["target"], row["count"]) for row in found.get("rows", ())
                              if row["operation"] != "file-read-data"],
                             [("unlisted", "process-exec", "exec", "/bin/*", 1), ("unlisted", "file-write-data", "device", "/dev/null", 1)])
            self.assertGreater(found["unbound_events"], 0)

    def test_the_case_with_the_real_log_tells_why_it_is_skipped(self):
        for gap, skipped in (("log-query", ["the kernel log cannot be queried here"]),
                             ("log-silent", ["the kernel log answers, but does not show the refusals of our probes"]),
                             ("log-incomplete", []), ("probe-failed", [])):
            with self.subTest(gap=gap), patch.object(g, "sandbox_denials", return_value=dict(unavailable=gap)):
                outcome = unittest.TestResult()
                type(self)("test_sandbox_denials_bind_real_events_to_the_stage").run(outcome)
                self.assertEqual([reason for _, reason in outcome.skipped], skipped)
                self.assertEqual((len(outcome.failures), outcome.errors), (0 if skipped else 1, []))


class HostedTests(unittest.TestCase):
    def setUp(self):
        block = patch.object(g.subprocess, "Popen", side_effect=AssertionError("no process allowed"))
        block.start()
        self.addCleanup(block.stop)
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name).resolve()
        self.addCleanup(g.make_writable, self.base)
        self.r, self.e, self.f = (self.base / name for name in ("root", "evidence", "fixture"))
        self.dev = self.base / "developer"
        self.products = (self.r / g.APP_PRODUCT).parent
        self.products.mkdir(parents=True)
        self.e.mkdir()
        self.f.mkdir()
        self.dev.mkdir()
        (self.dev / "xctest").touch()
        self.fixed = self.r / g.FIXED_HELPER
        self.inner = self.r / g.INNER_HELPER
        for p in (self.fixed, self.inner):
            p.parent.mkdir(parents=True)
            p.write_bytes(b"inert helper fixture")
        self.fixed.chmod(0o700)
        self.inner.chmod(0o755)
        pin = self.fixed.stat()
        g.dump(self.e / "helper-input.json", dict(sha256=g.sha(self.fixed), dev=pin.st_dev, inode=pin.st_ino))
        g.dump(self.e / "binding.json", dict(fixture="fixture"))
        g.dump(self.r / "configuration.json", dict(developer=str(self.dev)))
        self.targets = []
        for name in g.HOSTED_TARGETS:
            (self.products / (name + ".xctest")).mkdir()
            self.targets.append(dict(BlueprintName=name, TestBundlePath="__TESTROOT__/Debug/" + name + ".xctest",
                TestHostPath="__TESTROOT__/Debug/AgentDeck.app" if name == g.APP_TESTS else str(self.dev / "xctest")))
        self.plan = dict(TestConfigurations=[dict(TestTargets=self.targets)])
        self.names = ["testEmbeddedHelperHandshakeAndMiss"] + ["testCase" + str(i) for i in range(15)]
        source = self.r / "source" / g.TEST_SOURCE
        source.parent.mkdir(parents=True, exist_ok=True)
        source.write_text("final class ResidentHelperSessionTests: XCTestCase {\n" +
                          "".join("    func " + n + "() {}\n" for n in self.names) + "}\n")
        self.routing_names = ["testRead" + str(i) for i in range(20)]
        source.with_name("ResidentReadRoutingTests.swift").write_text(
            "final class ResidentReadRoutingTests: XCTestCase, @unchecked Sendable {\n" +
            "".join("    func " + n + "() async throws {}\n" for n in self.routing_names) + "}\n")
        self.cases = {
            "resident": [result(g.SHARED, "ResidentHelperSessionTests", self.names)],
            "routing": [result(g.SHARED, "ResidentReadRoutingTests", self.routing_names)],
            "ordinary": [result(name, "Ordinary", ["testOne"]) for name in g.HOSTED_TARGETS],
            **{"restart" + i: [result(g.APP_TESTS, "SettingsRestartAcceptanceTests", ["testRestartPhase" + i])]
               for i in ("1", "2")}}
        self.calls = []
        self.prove = True
        canary = self.r / g.INHERITANCE_CANARY
        canary.write_bytes(b"resident inheritance\n")
        canary.chmod(0o600)
        (self.r / "test-run.sb").write_text("inert")
        g.dump(self.e / "inheritance.json", dict(id=g.inheritance_identity(self.r), profile=g.sha(self.r / "test-run.sb")))
        helper = self.f / "AgentDeck.app/Contents/Helpers/agentdeck"
        helper.parent.mkdir(parents=True)
        for path in (helper, self.f / "native-driver", self.f / "quota-guard-peer", self.f / "quota-command-peer"):
            path.touch(mode=0o700)
        (self.e / "fixture-go.log").write_text(
            f"NATIVE_RECEIPT fake {helper} {self.f}/account/Library/Application Support/AgentDeck/ownership.lock\n"
            "--- PASS: TestNativeOwnershipFixture (0.01s)\n")

    def test_selector_cannot_enable_local_execution(self):
        with patch.dict(os.environ, {"AGENTDECK_HOSTED_DESKTOP": "github-hosted", "CI": "true"}, clear=True):
            with self.assertRaises(ValueError):
                g.hosted_context(self.base)

    def test_hosted_events_are_admitted_per_workflow(self):
        # An admitted event reaches the runner check, which Linux then fails on every host.
        prefix = "kitdine/agent-deck/.github/workflows/"
        def admitted(workflow, event, **changes):
            env = {"AGENTDECK_HOSTED_DESKTOP": "github-hosted", "GITHUB_REPOSITORY": "kitdine/agent-deck",
                   "GITHUB_JOB": "desktop", "GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": event,
                   "GITHUB_WORKFLOW_REF": prefix + workflow + "@refs/heads/topic",
                   "RUNNER_OS": "Linux", "RUNNER_ARCH": "ARM64", **changes}
            with patch.dict(os.environ, env, clear=True), self.assertRaises(ValueError) as refusal:
                g.hosted_context(self.base)
            message = str(refusal.exception)
            self.assertIn(message, ("runner OS or ARM64 mismatch", "not a hosted AgentDeck desktop job"))
            return message == "runner OS or ARM64 mismatch"

        for workflow, events in (("ci.yml", {"push", "pull_request", "workflow_dispatch"}),
                                 ("release-preflight.yml", {"workflow_dispatch"}), ("release.yml", set())):
            for event in ("push", "pull_request", "workflow_dispatch", "pull_request_target", "schedule", ""):
                with self.subTest(workflow=workflow, event=event):
                    self.assertEqual(admitted(workflow, event), event in events)
        for name, value in (("AGENTDECK_HOSTED_DESKTOP", "self-hosted"), ("GITHUB_REPOSITORY", "fork/agent-deck"),
                            ("GITHUB_JOB", "verify"), ("GITHUB_ACTIONS", "false"),
                            ("GITHUB_WORKFLOW_REF", "fork/agent-deck/.github/workflows/ci.yml@refs/heads/main")):
            with self.subTest(manual_run_with=name):
                self.assertFalse(admitted("ci.yml", "workflow_dispatch", **{name: value}))

    def prepared_profiles(self, selected, *, hosted=False):
        # Fake project and tool files; use the real preparation, policy
        # generation and fingerprinting, without starting any child.
        root = self.base / "agentdeck-macos-xctest.prepare-1 with space"
        root.mkdir()
        developer = self.base / "Toolchain.app/Contents/Developer"
        for item in ("usr/bin/xcodebuild", "usr/bin/xcresulttool", "Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk/SDKSettings.plist",
                     *("Toolchains/XcodeDefault.xctoolchain/usr/bin/" + tool for tool in ("swiftc", "clang", "clang++"))):
            path = developer / item
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"inert")
        (developer.parent / "version.plist").write_bytes(plistlib.dumps(
            dict(CFBundleShortVersionString="26.4", ProductBuildVersion="inert")))
        with patch.object(g, "source_files", return_value={}), patch.object(g, "hosted_context", return_value={}), \
             patch.object(g, "configure_project", return_value={"script": "inert"}), \
             patch.object(g, "prepare_sparkle", return_value={}), patch.object(g, "root_identity", return_value="fixture"), \
             patch.object(g, "mac_temporary", side_effect=lambda kind: self.base / kind):
            g.prepare(self.r / "source", root, self.e, developer, selected, "0", hosted=hosted)
        return root

    def test_standalone_routing_method_selects_isolated_profile(self):
        root = self.prepared_profiles(g.ROUTING_SUITE + "/testRead1")
        profile = (root / "test-run.sb").read_text()
        self.assertIn("agentdeck-read-routing", profile)
        self.assertIn("(deny file-map-executable ", profile)
        self.assertEqual(profile, (self.e / "test-run.sb").read_text())
        self.assertNotIn("agentdeck-read-routing", (root / "build.sb").read_text())

    def test_hosted_prepare_requires_routing_source_before_snapshot(self):
        (self.r / "source" / g.SUITE_SOURCES[g.ROUTING_SUITE]).unlink()
        with self.assertRaisesRegex(ValueError, "missing resident XCTest source"):
            self.prepared_profiles(g.SUITE, hosted=True)
        self.assertFalse((self.e / "source.json").exists())

    def test_hosted_routing_profile_protects_inputs_and_evidence(self):
        root = self.prepared_profiles(g.SUITE, hosted=True)
        config = root / "source" / g.MAC / "Config/AgentDeck.xcconfig"
        config.parent.mkdir(parents=True)
        config.write_text("AGENTDECK_DEVELOPMENT_TEAM = N2FZ2FNRTU")
        developer = Path("/Applications/Xcode.app/Contents/Developer")
        with patch.object(g, "hosted_context"), patch.object(g, "prepare"), \
             patch.object(g, "canonical", side_effect=lambda p: p), patch.object(g, "root_identity", side_effect=str):
            g.hosted_prepare(self.r / "source", root, self.e, developer, self.f)
        policy = (root / "routing-run.sb").read_text()
        self.assertEqual(policy, (self.e / "routing-run.sb").read_text())
        products = (root / g.APP_PRODUCT).parent.parent
        for path in (products, root / "source", root / "configuration.json", self.e, root / "routing-run.sb"):
            self.assertIn(g.subpath(path), policy)
        self.assertIn("(deny file-write-unlink " + g.literals(*[p for p in products.parents if p.is_relative_to(root)]) + ")", policy)
        self.assertNotIn("agentdeck-read-routing", (root / "test-run.sb").read_text())
        self.assertEqual({path.stem for path in root.glob("*.sb")}, set(g.HOSTED_PROFILES))

    def test_only_a_hosted_preparation_writes_the_release(self):
        root = self.prepared_profiles(g.SUITE, hosted=True)
        hosted = {path.name: path.read_text() for path in root.glob("*.sb")}
        self.assertEqual({name for name, text in hosted.items() if "NSIRD_xcodebuild_" in text}, {"test-run.sb", "routing-run.sb"})
        self.assertEqual(hosted, {path.name: path.read_text() for path in self.e.glob("*.sb")})
        shutil.rmtree(root)
        for selected in (g.SUITE, g.ROUTING_SUITE):
            root = self.prepared_profiles(selected)
            for path in root.glob("*.sb"):
                self.assertNotIn("process-path", path.read_text())
            shutil.rmtree(root)

    def test_a_copied_runner_environment_does_not_make_a_local_run_hosted(self):
        # Every variable of a real job, set by hand on some other machine.
        env = {"AGENTDECK_HOSTED_DESKTOP": "github-hosted", "GITHUB_REPOSITORY": "kitdine/agent-deck", "GITHUB_JOB": "desktop",
               "GITHUB_ACTIONS": "true", "GITHUB_EVENT_NAME": "push", "RUNNER_OS": "macOS", "RUNNER_ARCH": "ARM64", "CI": "true",
               "GITHUB_WORKFLOW_REF": "kitdine/agent-deck/.github/workflows/ci.yml@refs/heads/main", "GITHUB_SHA": "a" * 40,
               "GITHUB_WORKSPACE": "/Users/runner/work/agent-deck/agent-deck", "GITHUB_RUN_ID": "1", "GITHUB_RUN_ATTEMPT": "1"}
        workspace = Path(env["GITHUB_WORKSPACE"])
        home = type("User", (), dict(pw_dir="/Users/somebody"))
        with patch.dict(os.environ, env, clear=True), patch.object(g.sys, "platform", "darwin"), \
                patch.object(g.os, "uname", return_value=type("Machine", (), dict(machine="arm64"))), \
                patch.object(g, "canonical", side_effect=lambda path: path), patch.object(g, "prepare") as prepare:
            with patch.object(g.pwd, "getpwuid", return_value=home), self.assertRaisesRegex(ValueError, "runner home"):
                g.hosted_prepare(workspace, self.r, self.e, self.dev, self.f)
            # Even with the account and the folder of a runner, its worker must be an ancestor.
            home.pw_dir = "/Users/runner"
            with patch.object(g.pwd, "getpwuid", return_value=home), \
                    patch.object(g, "runner_worker", side_effect=ValueError("missing runner worker")) as worker, \
                    self.assertRaisesRegex(ValueError, "missing runner worker"):
                g.hosted_prepare(workspace, self.r, self.e, self.dev, self.f)
        worker.assert_called_once()
        prepare.assert_not_called()

    def test_no_hosted_phase_starts_outside_the_runner(self):
        # The hosted phases run without a sandbox and hand the App no HOME. A
        # prepared root does not carry that to another machine.
        (self.r / "configuration.json").write_text(json.dumps(dict(
            opt_in=False, selector=g.SUITE, bundle=g.DEBUG_ID, evidence=str(g.canonical(self.e)), repo=str(self.base),
            developer=str(self.dev), hosted={})))
        (self.e / "binding.json").write_text(json.dumps(dict(root="r", fixture="r", config=g.sha(self.r / "configuration.json"))))
        with patch.dict(os.environ, {"AGENTDECK_HOSTED_DESKTOP": "github-hosted", "CI": "true"}, clear=True), \
                patch.object(g, "root_identity", return_value="r"), patch.object(g, "record_helper_pair"), \
                patch.object(g, "hosted_stage") as stage:
            for phase in g.PHASES:
                with self.subTest(phase=phase):
                    refusal = "none"
                    try:
                        g.hosted_run(self.r, self.e, self.f, phase)
                    except Exception as error:
                        refusal = str(error)
                    self.assertEqual(refusal, "not a hosted AgentDeck desktop job")
        stage.assert_not_called()

    def test_local_routes_hand_the_same_homes_to_the_tests_as_before(self):
        def handed(name, start, end):
            script = Path(__file__).with_name(name).read_text()
            return [dict(re.findall(r'TEST_RUNNER_(\w*HOME)="?(?:\w+=)?(\$\w+)', block.split(end, 1)[0]))
                    for block in script.split(start)[1:]]
        # The plain route: the App learns only its test home, for the tests and for both restarts.
        self.assertEqual(handed("test-macos-app.sh", "\tmacos_child env \\\n", "\t\txcodebuild \\\n"),
                         [dict(AGENTDECK_TEST_HOME="$test_home"), dict(AGENTDECK_TEST_HOME="$restart_home")])
        # The resident route has no App: its bundle runs in the sandbox with an isolated HOME.
        self.assertEqual(handed("test-resident-xcode.sh", "\nrunner_env=(", "\n\"$python\""),
                         [dict(HOME="$home", CFFIXED_USER_HOME="$home", AGENTDECK_TEST_HOME="$home")])

    def test_routing_profile_digest_changes_with_policy(self):
        root = self.prepared_profiles(g.SUITE, hosted=True)
        (root / "goroot").mkdir()
        (root / "source/vendor").mkdir()
        for name in ("go.mod", "go.sum", "vendor/inert"):
            (root / "source" / name).touch()
        profile = root / "routing-run.sb"
        before, _ = g.private_inputs(root)
        self.assertEqual(before["profiles"].get("routing-run"), g.sha(profile))
        profile.write_text("changed")
        after, _ = g.private_inputs(root)
        self.assertNotEqual(before, after)

    def test_routing_canary_must_be_hidden(self):
        root = self.prepared_profiles(g.SUITE, hosted=True)
        def probe(argv, **kwargs):
            visible = argv[-1].endswith("/home") or argv[2].endswith("/routing-run.sb")
            return subprocess.CompletedProcess(argv, 0 if visible else 1, "", "No such file or directory")
        with patch.object(g.subprocess, "run", side_effect=probe) as spy, \
             self.assertRaisesRegex(ValueError, "routing-run exposed the isolation canary"):
            g.canaries(root, self.e, "0")
        self.assertEqual([c.args[0][-1] for c in spy.call_args_list if c.args[0][2].endswith("/routing-run.sb")],
                         [str(root / "home"), str(root / "hidden-canary")])

    def test_finish_rejects_post_test_helper_and_app_drift(self):
        self.inner.write_bytes(b"changed after test")
        g.dump(self.e / "sealed-app.json", {"app": "before"})
        with patch.object(g.subprocess, "run", return_value=subprocess.CompletedProcess([], 1)), \
             patch.object(g, "verify_compiled_inputs"), patch.object(g, "app_facts", return_value={"app": "after"}), \
             self.assertRaisesRegex(ValueError, "physical Helper comparison failed; sealed App changed"):
            g.finish(self.r / "source", self.r, self.e)
        self.assertEqual(g.load(self.e / "test-finish.json")["failures"],
                         ["test-after physical Helper comparison failed", "sealed App changed during XCTest"])

    def test_projected_plan_preserves_original(self):
        original = copy.deepcopy(self.plan)
        with patch.object(g, "root_identity", return_value="private"):
            selected, env = g.hosted_plans(self.r, self.dev, self.plan)
        self.assertEqual(original, self.plan)
        target, = selected["TestConfigurations"][0]["TestTargets"]
        self.assertEqual(target["BlueprintName"], g.SHARED)
        self.assertEqual(target["EnvironmentVariables"], env)
        self.assertEqual(env["AGENTDECK_RESIDENT_EMBEDDED_SHA256"], g.sha(self.inner))
        self.assertEqual(len(env), 7)

    def test_plan_rejects_filters_hosts_dependencies_and_missing_targets(self):
        foreign_app = self.products / "Foreign.app"
        foreign_app.mkdir()
        with patch.object(g, "root_identity", return_value="private"):
            for override in (dict(SkipTestIdentifiers=["x"]), dict(OnlyTestIdentifiers=["x"]),
                             dict(TestHostPath=str(self.r / g.APP_PRODUCT)),
                             dict(DependentProductPaths=[str(foreign_app)]),
                             dict(EnvironmentVariables={"AGENTDECK_ALLOW_DEBUG_REAL_STATE": "1"}),
                             dict(TestBundlePath=str(self.products / (g.APP_TESTS + ".xctest")))):
                with self.subTest(change=override):
                    bad = copy.deepcopy(self.plan)
                    bad["TestConfigurations"][0]["TestTargets"][0].update(override)
                    with self.assertRaises(ValueError):
                        g.hosted_plans(self.r, self.dev, bad)
            self.targets.pop()
            with self.assertRaises(ValueError):
                g.hosted_plans(self.r, self.dev, self.plan)

    def test_hosted_plan_accepts_scheme_wide_dependencies_and_prunes_resident_projection(self):
        (self.products / "AgentDeckShared.framework").mkdir()
        (self.products / g.WIDGET).mkdir()
        (self.products / "Sparkle.framework").mkdir()
        embedded_app_tests = self.r / g.APP_PRODUCT / "Contents/PlugIns" / (g.APP_TESTS + ".xctest")
        embedded_app_tests.mkdir(parents=True)
        base_deps = [
            "__TESTROOT__/Debug/AgentDeck.app",
            "__TESTROOT__/Debug/AgentDeckWidget.appex",
            "__TESTROOT__/Debug/AgentDeckShared.framework",
            "__TESTROOT__/Debug/Sparkle.framework",
            "__TESTROOT__/Debug/AgentDeckSharedTests.xctest",
            "__TESTROOT__/Debug/AgentDeckWidgetTests.xctest",
        ]
        v2_targets = []
        for t in self.targets:
            item = dict(t)
            if item["BlueprintName"] == g.APP_TESTS:
                item["TestBundlePath"] = "__TESTHOST__/Contents/PlugIns/AgentDeckAppTests.xctest"
                item["DependentProductPaths"] = base_deps + ["__TESTHOST__/Contents/PlugIns/AgentDeckAppTests.xctest"]
            else:
                item["DependentProductPaths"] = base_deps + [
                    "__TESTROOT__/Debug/AgentDeck.app/Contents/PlugIns/AgentDeckAppTests.xctest"
                ]
            v2_targets.append(item)
        v2_plan = {
            "__xctestrun_metadata__": {"FormatVersion": 2},
            "TestConfigurations": [{"Name": "Config 1", "IsEnabled": True, "TestTargets": v2_targets}],
        }
        v1_plan = {
            "__xctestrun_metadata__": {"FormatVersion": 1},
            **{t["BlueprintName"]: {k: v for k, v in t.items() if k != "BlueprintName"} for t in v2_targets},
        }
        for label, plan in (("v2", v2_plan), ("v1", v1_plan)):
            with self.subTest(format=label), patch.object(g, "root_identity", return_value="private"):
                original = copy.deepcopy(plan)
                projected, env = g.hosted_plans(self.r, self.dev, plan)
                self.assertEqual(plan, original)
                selected = (projected["TestConfigurations"][0]["TestTargets"][0]
                            if label == "v2" else projected[g.SHARED])
                self.assertEqual(selected["DependentProductPaths"], [
                    str(self.products / "AgentDeckShared.framework"),
                    str(self.products / "AgentDeckSharedTests.xctest"),
                ])
                self.assertEqual(selected["TestBundlePath"], str(self.products / "AgentDeckSharedTests.xctest"))
                self.assertEqual(selected["TestHostPath"], str(self.dev / "xctest"))
                self.assertEqual(selected["EnvironmentVariables"], env)
                if label == "v1":
                    self.assertNotIn(g.APP_TESTS, projected)
                    self.assertNotIn(g.WIDGET_TESTS, projected)

    def test_hosted_plan_rejects_unlisted_external_missing_and_hosted_shared_entries(self):
        foreign_app = self.products / "Foreign.app"
        foreign_fw = self.products / "Foreign.framework"
        sparkle_pkg = self.r / "build/DerivedData" / g.OFFLINE_PACKAGE / g.SPARKLE_SLICE
        other_pkg = self.r / "build/DerivedData/SourcePackages/artifacts/other/Other.xcframework"
        outside = self.r / "source/secret-outside"
        for path in (foreign_app, foreign_fw, sparkle_pkg, other_pkg, outside):
            path.mkdir(parents=True, exist_ok=True)
        cases = [
            (g.SHARED, {"DependentProductPaths": [str(foreign_app)]},
             dict(reason="unexpected target dependency", target=g.SHARED, detail="unlisted-product")),
            (g.APP_TESTS, {"DependentProductPaths": [str(foreign_fw)]},
             dict(reason="unexpected target dependency", target=g.APP_TESTS, detail="unlisted-product")),
            (g.SHARED, {"DependentProductPaths": [str(sparkle_pkg)]},
             dict(reason="unexpected target dependency", target=g.SHARED, detail="sourcepackages-sparkle")),
            (g.SHARED, {"DependentProductPaths": [str(other_pkg)]},
             dict(reason="unexpected target dependency", target=g.SHARED, detail="sourcepackages-other")),
            (g.WIDGET_TESTS, {"DependentProductPaths": [str(outside)]},
             dict(reason="unexpected target dependency", target=g.WIDGET_TESTS, detail="outside-products")),
            (g.SHARED, {"DependentProductPaths": ["__TESTROOT__/Debug/Missing.framework"]},
             dict(reason="missing plan path", target=g.SHARED, detail="DependentProductPaths")),
            (g.SHARED, {"IsAppHostedTestBundle": True},
             dict(reason="unexpected logic test host", target=g.SHARED, detail="app-hosted-flag")),
            (g.APP_TESTS, {"CommandLineArguments": ["-NSTreatUnknownArgumentsAsOpen", "NO"]},
             dict(reason="filtered or unsupported test target", target=g.APP_TESTS, detail="CommandLineArguments")),
            (g.SHARED, {"TestingEnvironmentVariables": {"HOME": "/private/secret"}},
             dict(reason="test environment overrides isolation", target=g.SHARED, detail="runner-key")),
        ]
        with patch.object(g, "root_identity", return_value="private"):
            for target_name, override, expected in cases:
                with self.subTest(target=target_name, override=override):
                    bad = copy.deepcopy(self.plan)
                    for item in bad["TestConfigurations"][0]["TestTargets"]:
                        if item["BlueprintName"] == target_name:
                            item.update(override)
                    with self.assertRaises(g.PlanError) as caught:
                        g.hosted_plans(self.r, self.dev, bad)
                    self.assertEqual(caught.exception.summary(), expected)

    def test_hosted_plan_rejects_aliases_dotdot_and_misplaced_testhost(self):
        fw = self.products / "AgentDeckShared.framework"
        fw.mkdir()
        (self.r / "tmp").mkdir()
        alias_fw = self.r / "tmp/Alias.framework"
        alias_fw.symlink_to(fw)
        alias_bundle = self.r / "tmp/AliasTests.xctest"
        alias_bundle.symlink_to(self.products / (g.SHARED + ".xctest"))
        alias_host = self.r / "tmp/AliasApp.app"
        alias_host.symlink_to(self.r / g.APP_PRODUCT)
        embedded_app_tests = self.r / g.APP_PRODUCT / "Contents/PlugIns" / (g.APP_TESTS + ".xctest")
        embedded_app_tests.mkdir(parents=True)
        cases = [
            (g.SHARED, {"DependentProductPaths": [str(alias_fw)]},
             dict(reason="non-canonical plan path", target=g.SHARED, detail="DependentProductPaths")),
            (g.APP_TESTS, {"DependentProductPaths": [str(alias_fw)]},
             dict(reason="non-canonical plan path", target=g.APP_TESTS, detail="DependentProductPaths")),
            (g.SHARED, {"TestBundlePath": str(alias_bundle)},
             dict(reason="non-canonical plan path", target=g.SHARED, detail="TestBundlePath")),
            (g.APP_TESTS, {"TestHostPath": str(alias_host)},
             dict(reason="non-canonical plan path", target=g.APP_TESTS, detail="TestHostPath")),
            (g.SHARED, {"DependentProductPaths": ["__TESTROOT__/Debug/../Debug/AgentDeckShared.framework"]},
             dict(reason="non-canonical plan path", target=g.SHARED, detail="DependentProductPaths")),
            (g.SHARED, {"DependentProductPaths": ["__TESTHOST__/Contents/PlugIns/AgentDeckAppTests.xctest"]},
             dict(reason="unresolved test dependency", target=g.SHARED, detail="DependentProductPaths")),
            (g.SHARED, {"TestBundlePath": "__TESTHOST__/Contents/PlugIns/AgentDeckAppTests.xctest"},
             dict(reason="unresolved test dependency", target=g.SHARED, detail="TestBundlePath")),
            (g.WIDGET_TESTS, {"DependentProductPaths": ["__TESTHOST__/Contents/PlugIns/AgentDeckAppTests.xctest"]},
             dict(reason="unresolved test dependency", target=g.WIDGET_TESTS, detail="DependentProductPaths")),
            (g.APP_TESTS, {"TestHostPath": "__TESTHOST__"},
             dict(reason="unresolved test dependency", target=g.APP_TESTS, detail="TestHostPath")),
            (g.SHARED, {"DependentProductPaths": ["__PLATFORMS__/MacOSX.platform"]},
             dict(reason="unresolved test dependency", target=g.SHARED, detail="DependentProductPaths")),
        ]
        with patch.object(g, "root_identity", return_value="private"):
            for target_name, override, expected in cases:
                with self.subTest(target=target_name, override=override):
                    bad = copy.deepcopy(self.plan)
                    for item in bad["TestConfigurations"][0]["TestTargets"]:
                        if item["BlueprintName"] == target_name:
                            item.update(override)
                    with self.assertRaises(g.PlanError) as caught:
                        g.hosted_plans(self.r, self.dev, bad)
                    self.assertEqual(caught.exception.summary(), expected)

    def test_plan_issue_diagnostic_is_recorded_and_redacted(self):
        self.build_products()
        self.inner.write_bytes(macho(2))
        self.fixed.write_bytes(self.inner.read_bytes())
        g.pin_helper(self.r, self.e)
        bad = copy.deepcopy(self.plan)
        bad["TestConfigurations"][0]["TestTargets"][1]["CommandLineArguments"] = ["private-secret-arg"]
        (self.products.parent / "AgentDeck.xctestrun").write_bytes(plistlib.dumps(bad))
        (self.e / "invocation.exit").write_text("1")
        with patch.object(g, "hosted_seal", side_effect=lambda root, e: g.seal_products(root, e, self.dev)), \
             patch.object(g, "root_identity", return_value="fixture"), \
             patch.object(g.subprocess, "run", side_effect=self.signature_tool), \
             (self.e / "resident-stage.log").open("w") as log, contextlib.redirect_stderr(log), \
             self.assertRaises(g.ProductError):
            g.hosted_groups(self.r, self.e, self.f, True)
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn("private-secret-arg", public.getvalue())
        self.assertNotIn(str(self.base), public.getvalue())
        diag = json.loads(public.getvalue())["diagnostics"]
        self.assertEqual(diag["plan_issue"], dict(
            reason="filtered or unsupported test target", target=g.APP_TESTS, detail="CommandLineArguments"))
        # Untrusted values in plan-issue.json must be sanitized by the allowlist.
        g.dump(self.e / "plan-issue.json", dict(reason="private-reason", target="/private/path", detail="private-detail"))
        sanitized = g.hosted_diagnostics(self.e)["plan_issue"]
        self.assertEqual(sanitized, dict(reason="invalid", target="plan", detail="none"))
        self.assertNotIn("private-", str(sanitized))

    def test_post_seal_failure_diagnostics_export_counts_and_safe_markers(self):
        (self.e / "invocation.exit").write_text("65")
        (self.e / "fixtures.log").write_text("go build: /private/secret/path: Permission denied\n")
        (self.e / "resident-stage.log").write_text("resident XCTest guard: missing in-process inheritance and handshake proof\n")
        (self.e / "resident.exit").write_text("65")
        (self.e / "resident.log").write_text("Test Suite 'private-suite' failed\n** TEST FAILED ** /private/secret\nOperation not permitted\n")
        g.dump(self.e / "resident-results.json", {"testNodes": [{"name": g.SHARED, "children": [{
            "name": "ResidentHelperSessionTests", "children": [
                {"name": "testPrivateOne()", "nodeType": "Test Case", "result": "Passed"},
                {"name": "testPrivateTwo()", "nodeType": "Test Case", "result": "Failed"},
                {"name": "testPrivateThree()", "nodeType": "Test Case", "result": "Skipped"},
            ]}]}]})
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        text = public.getvalue()
        for forbidden in ("/private/secret", "private-suite", "testPrivateOne", "testPrivateTwo"):
            self.assertNotIn(forbidden, text)
        diag = json.loads(text)["diagnostics"]
        self.assertEqual(diag["fixtures"], ["Permission denied"])
        self.assertIn("missing in-process inheritance and handshake proof", diag["resident-stage"])
        self.assertEqual(diag["phase_results"]["resident"], dict(passed=1, failed=1, skipped=1, other=0))
        self.assertEqual(diag.get("phase_targets"), dict(resident={
            g.SHARED: dict(passed=1, failed=1, skipped=1, other=0),
            **{name: dict(passed=0, failed=0, skipped=0, other=0) for name in (g.APP_TESTS, g.WIDGET_TESTS)}}))
        # The log words themselves say nothing reliable, so they are only counted.
        self.assertNotIn("phase_logs", diag)
        self.assertEqual(diag["phase_exit"]["resident"]["lines"], 3)

    def test_failed_cases_are_public_only_as_digests(self):
        def failed(method, *messages, result="Failed", kind="Test Case", nested=False):
            notes = [dict(name=text, nodeType="Failure Message") for text in messages]
            return dict(name=method + "()", nodeType=kind, result=result,
                        children=[dict(name="Run 1", nodeType="Test Case Run", children=notes)] if nested else notes)
        kinds = {
            'PrivateTests.swift:12: XCTAssertEqual failed: ("private-a") is not equal to ("private-b") - Crash: private': "assertion",
            "PrivateTests.swift:13: XCTUnwrap failed: expected non-nil value of type \"Private\"": "unwrap",
            "PrivateTests.swift:14: failed - private explanation": "explicit",
            'PrivateTests.swift:15: failed: caught error: "timedOut"': "thrown-timeout",
            '<unknown>:0: failed: caught error: "private timedOut"': "thrown-error",
            "PrivateTests.swift:16: Asynchronous wait failed: Exceeded timeout of 5 seconds": "timeout",
            "Test exceeded execution time allowance of 1 minute": "timeout",
            "Crash: AgentDeck (4321): private frame": "crash",
            "/private/tmp/secret: XCTAssertEqual failed": "other",
        }
        digest = lambda text: hashlib.sha256(text.encode()).hexdigest()[:12]
        cases = [failed("testKind" + str(i), text) for i, text in enumerate(kinds)]
        cases += [failed("testPassed", "private", result="Passed"), failed("testMany", *["Crash: a", "Crash: b"] + ["P.swift:%d: failed" % i for i in range(1, 11)]),
                  failed("testNested", "P.swift:1: failed", nested=True), failed("testSilent")]
        def publish(nodes, phase="ordinary"):
            (self.e / "invocation.exit").write_text("65")
            (self.e / (phase + ".exit")).write_text("65")
            (self.e / (phase + ".log")).write_text("")
            (self.e / (phase + "-results.json")).write_text(nodes if isinstance(nodes, str) else json.dumps(dict(testNodes=nodes)))
            (self.e / (phase + ".argv.json")).write_text("[]")
            public = io.StringIO()
            with contextlib.redirect_stdout(public):
                g.hosted_summary(self.e)
            return public.getvalue(), json.loads(public.getvalue())["diagnostics"]
        text, diag = publish([dict(name="Plan", children=[dict(name=g.APP_TESTS, children=[dict(name="PrivateTests", children=cases)]),
                                                          dict(name="ForeignTests", children=[dict(name="PrivateTests", children=[failed("testForeign")])])])])
        for word in ("rivate", "secret", "testKind", "testMany", "testForeign", "Foreign", ".swift", "4321"):
            self.assertNotIn(word, text)
        found = diag.get("phase_failures", {}).get("ordinary", {})
        rows = {row["case"]: row for row in found.get("cases", ())}
        name = g.APP_TESTS + "/PrivateTests/"
        self.assertEqual(len(rows), len(kinds) + 4)
        for i, (message, kind) in enumerate(kinds.items()):
            place = re.match(r"PrivateTests\.swift:\d+", message)
            self.assertEqual(rows.get(digest(name + "testKind" + str(i))), dict(target=g.APP_TESTS, case=digest(name + "testKind" + str(i)), omitted=0,
                failures=[dict(kind=kind, count=1, **(dict(at=digest(place[0])) if place else {}))]), message)
        many = rows[digest(name + "testMany")]
        self.assertEqual((many["failures"][0], len(many["failures"]), many["omitted"]), (dict(kind="crash", count=2), 8, 3))
        self.assertEqual(rows[digest(name + "testNested")]["failures"], [dict(kind="explicit", at=digest("P.swift:1"), count=1)])
        self.assertEqual(rows[digest(name + "testSilent")]["failures"], [])
        self.assertEqual(rows[digest("unlisted/PrivateTests/testForeign")]["target"], "unlisted")
        # What did not run is said, not left to be concluded from a missing key.
        self.assertEqual(diag.get("phases_not_run"), ["resident", "routing", "restart1", "restart2"])
        _, diag = publish([dict(name=g.APP_TESTS, children=[failed("test" + str(i)) for i in range(45)])])
        self.assertEqual((len(diag["phase_failures"]["ordinary"]["cases"]), diag["phase_failures"]["ordinary"]["omitted"]), (40, 5))
        for i, bad in enumerate(([dict(name=g.APP_TESTS, children=[dict(failed("testBad"), children=[3])])], [dict(name="x", children=7)])):
            (self.e / "bad.json").write_text(json.dumps(dict(testNodes=bad)))
            try:
                found = g.public_phase_failures(self.e / "bad.json")
            except (TypeError, AttributeError) as error:
                self.fail(f"damaged results aborted the summary: {error}")
            self.assertEqual(found, dict(unavailable="unreadable-results"), i)

    def test_digests_lead_back_to_the_names_in_the_source(self):
        def names(repo, *wanted):
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                g.main(["case-names", str(repo), *wanted])
            return [line.split(" ", 1) for line in out.getvalue().splitlines()]
        repo = self.base / "names"
        for directory in ("AgentDeckTests", "AgentDeckAppTests", "AgentDeckWidgetTests"):
            (repo / g.MAC / directory).mkdir(parents=True)
        (repo / g.MAC / "AgentDeckAppTests/A.swift").write_text(
            "@MainActor\nfinal class ATests: XCTestCase {\n\tfunc testOne() async throws {}\n\t@MainActor func testTwo() {}\n\tfunc testHelper(_ x: Int) {}\n}\n"
            "extension BTests {\n\tfunc testThree() {}\n}\n")
        self.assertEqual([name for _, name in names(repo)], [g.APP_TESTS + "/" + name for name in ("ATests/testOne", "ATests/testTwo", "BTests/testThree")])
        # One algorithm on both sides, for a case and for a place.
        result = dict(testNodes=[dict(name=g.APP_TESTS, children=[dict(name="ATests", children=[dict(name="testTwo()", nodeType="Test Case", result="Failed",
            children=[dict(name="A.swift:4: XCTAssertTrue failed", nodeType="Failure Message")])])])])
        g.dump(self.e / "names.json", result)
        row, = g.public_phase_failures(self.e / "names.json")["cases"]
        self.assertEqual(names(repo, row["case"], row["failures"][0]["at"]), [[row["case"], g.APP_TESTS + "/ATests/testTwo"], [row["failures"][0]["at"], "A.swift:4"]])
        # Lines count from one to the last.
        self.assertEqual([name for line in (0, 1, 9, 10) for _, name in names(repo, g.public_digest(f"A.swift:{line}"))], ["A.swift:1", "A.swift:9"])
        # In the real source every case has its own digest, and the suites have the known sizes.
        real = names(Path(__file__).resolve().parent.parent)
        self.assertEqual(len({digest for digest, _ in real}), len(real))
        for suite in (g.SUITE, g.ROUTING_SUITE):
            self.assertEqual({name.rsplit("/", 1)[1] for _, name in real if name.startswith(suite + "/")}, g.test_names(Path(__file__).resolve().parent.parent, suite))

    def test_parse_stage_failure_exports_redacted_markers(self):
        (self.e / "invocation.exit").write_text("65")
        (self.e / "resident-stage.exit").write_text("65")
        (self.e / "resident-stage.log").write_text("")
        (self.e / "resident.exit").write_text("0")
        (self.e / "resident.log").write_text("Test Suite passed\n")
        (self.e / "resident-parse.exit").write_text("65")
        (self.e / "resident-parse.log").write_text(
            "Error: /private/secret/resident.xcresult: Permission denied\nOperation not permitted\n"
        )
        (self.e / "routing-parse.exit").write_text("0")
        (self.e / "routing-parse.log").write_text("Permission denied\n")
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        text = public.getvalue()
        self.assertNotIn("/private/secret", text)
        self.assertNotIn("resident.xcresult", text)
        diag = json.loads(text)["diagnostics"]
        self.assertNotIn("phase_logs", diag)
        self.assertEqual(diag.get("phase_facts"), {"resident-parse": []})
        self.assertEqual(diag["phase_exit"], {"resident-parse": dict(
            exit_code=65, lines=2, unavailable="evidence-missing")})

    # What NSLog and os_log put before a line of xcodebuild, and its lifetime.
    native = "2026-12-30 11:22:33.444 xcodebuild[12:3f45] "
    moment = datetime(2026, 12, 30, 11, 22, 33, 444000).timestamp()
    spans = [[12, moment - 5, moment + 5, [7]]]

    def phase_facts(self, text, root=None):
        try:
            return g.public_phase_facts(text, root, self.spans)
        except ValueError as error:
            self.fail(f"log text aborted the summary: {error}")

    def phase_diagnostics(self, log, name="resident", code="65"):
        (self.e / "invocation.exit").write_text("65")
        (self.e / (name + ".exit")).write_text(code)
        (self.e / (name + ".log")).write_text(log)
        g.dump(self.e / (name + "-processes.json"), dict(gap=None, spans=self.spans))
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        return public.getvalue(), json.loads(public.getvalue())["diagnostics"]

    def assert_closed_vocabulary(self, facts):
        # Independent of the parser: the whole result is a listed constant or a number.
        labels = {label for label, _ in g.PHASE_PATH_BASES} | {"<other-path>", "...", "<root>", "<other-xctest-root>"}
        names = (labels | g.PHASE_PATH_NAMES | {"*", "", "<uuid>", *g.PHASE_FOLDER_NAMES} | {"*" + suffix for suffix in g.PHASE_PATH_SUFFIXES}
                 | {prefix + "*" for prefix in g.PHASE_PATH_PREFIXES})
        for row in facts:
            self.assertLessEqual(set(row), {"line", "count", "process", "origin", "domains", "paths", "identifiers",
                                            "operation", "kind", "target", "first_ms"})
            self.assertTrue(type(row.get("line", 0)) is int and type(row["count"]) is int)
            self.assertIn(row.get("process", "unlisted"), (*g.PHASE_TOOLS, "unlisted"))
            self.assertEqual(row.get("origin", "unconfirmed"), "unconfirmed")
            self.assertIn(row.get("operation", "unlisted"), g.PHASE_SBPL | {"unlisted"})
            self.assertIn(row.get("kind", "other"), ("exec", "network", "mach", "device", "file", "other"))
            self.assertLessEqual(set(row.get("identifiers", ())), {*g.PHASE_IDENTIFIERS, "com.apple.*"})
            target = row.get("target", "none")
            services = {*g.PHASE_IDENTIFIERS, *(name + ".*" for name in g.PHASE_IDENTIFIERS), "com.apple.*"}
            named = {"none", "unlisted", "redacted", "remote", "local"} | (services if row.get("kind") == "mach" else set())
            for item in row.get("domains", ()):
                self.assertIn(item["domain"], g.PHASE_DOMAINS | {"other"})
                self.assertLessEqual(set(item), {"domain", "code"})
                self.assertIn(item.get("code", "other"), {"other", *g.PHASE_CODES.get(item["domain"], ())})
            for path in (*row.get("paths", ()), *([] if target in named else [target])):
                label = next((label for label in sorted(labels, key=len, reverse=True)
                              if path == label or path.startswith(label + "/")), None)
                self.assertIsNotNone(label, path)
                self.assertLessEqual(set(path.removeprefix(label).split("/")), names)

    def test_phase_facts_never_publish_log_text(self):
        # Real framework shapes. Every CANARY part is private text: a credential,
        # a path component, a host, a test name or arbitrary prose.
        shapes = [
            "error: Failed to save '/Users/CANARYuser/Library/Caches/CANARYdir/CANARYfile.log': Operation not permitted",
            "error: open /private/var/folders/24/CANARYhash/T/CANARYchild/CANARY.db failed",
            "error: /private/CANARY one/CANARY two/CANARY.json: Permission denied",
            "error: \"/private/CANARY:colon/CANARY.txt\" couldn\u2019t be opened",
            "error: headers {\"Authorization\": \"CANARYvalue\", \"api_key\" : \"CANARY value\", 'cookie': 'CANARY'}",
            "error: GITHUB_TOKEN=CANARYtoken Authorization: Bearer CANARY.CANARY.CANARY password='CANARY pass'",
            "error: HTTPS://CANARY.example/dl?sig=CANARY ssh://CANARY@CANARY/x \x1b]8;;https://e/?t=CANARY\x07link\x1b]8;;\x07",
            "error: file:///private/CANARY/leak.db and https://user:CANARY@example.com/dev/null",
            "Test Suite 'CANARYSuite' started at 2026-12-30", "Test Case '-[CANARYSuite testCANARY]' failed (0.1 seconds).",
            "/Users/CANARY/x.swift:12: error: -[CANARYSuite testCANARY] : XCTAssertEqual failed: (\"CANARY\") - CANARY",
            "Testing failed:", "\tCANARYSuite.testCANARY()", "\t\tCANARY encountered an error (CANARY)", "CANARY tail text",
            "Error Domain=CANARYErrorDomain Code=77 \"CANARY\" UserInfo={NSFilePath=/Users/CANARY/a, NSCANARY=CANARY}",
            "Error Domain=NSCocoaErrorDomain Code=513 \"You don\u2019t have permission to save the file \u201cCANARY\u201d in the "
            "folder \u201cCANARYfolder\u201d.\" UserInfo={NSURL=file:///private/CANARY, NSUserStringVariant=(CANARY)}",
            "Sandbox: CANARY(12) deny(1) mach-lookup com.apple.CANARY.service", "deny(1) CANARY-op /private/CANARY",
            "deny(1) canary-op CANARY", "error: lookup com.apple.lsd.CANARY and com.apple.CANARY failed",
            "error: agentdeck-macos-xctest.CANARY and \u201cagentdeck-macos-xctest.CANARY\u201d",
            "error: ~/CANARY/x ~CANARY/x /tmp/agentdeck-macos-xctest.CANARY/CANARY/tmp /Applications/CANARY.app/Contents",
            "error: CANARY \"\" '' \u201c\u201d Error Domain= Code= deny(1) com.apple. / ~ // \"/\"",
            "error: {\"path\":\"\\/Users\\/CANARY\\/x\"} C:\\CANARY \\u0043ANARY",
        ]
        text, diag = self.phase_diagnostics("".join(prefix + shape + "\n" for shape in shapes for prefix in ("", self.native)))
        self.assertNotIn("canary", text.lower())
        self.assertEqual(diag["phase_exit"]["resident"]["unconfirmed_lines"], len(shapes))
        self.assert_closed_vocabulary(diag["phase_facts"]["resident"])
        # Unseen shapes: recombine fragments without regard for any grammar.
        rng = random.Random(20261230)
        fragments = [piece for shape in shapes for piece in re.findall(r"\s+|[^\s\w]+|\w+", shape)]
        noise = ["error: " + "".join(rng.choices(fragments, k=40)) for _ in range(300)]
        for shape in (*shapes, *noise):
            with self.subTest(shape=shape):
                facts, _ = self.phase_facts(self.native + shape.replace("\n", " "))
                denials = [row for operation in ("file-write-data", "mach-lookup", "network-outbound", "canary-op")
                           for row in self.denials(*(f"{shape[:20]}(12) deny(1) {operation} {target}"
                                                     for target in (shape, "/" + shape, "com.apple." + shape)))["rows"]]
                self.assertNotIn("canary", json.dumps([facts, denials]).lower())
                self.assert_closed_vocabulary([*facts, *denials])

    def violation(self, text, after=1.0, **changes):
        # The shape and the envelope of a kernel report.
        stamp = datetime.fromtimestamp(self.moment + after, timezone.utc).strftime("%Y-%m-%d %H:%M:%S.%f+0000")
        return dict(dict(processID=0, subsystem="com.apple.sandbox.reporting", category="violation",
                         timestamp=stamp, threadID=99, eventMessage="Sandbox: " + text), **changes)

    def denials(self, *events, root=None):
        return g.public_denials([event if isinstance(event, dict) else self.violation(event) for event in events],
                                self.moment, self.moment + 9, self.spans, root)

    def test_phase_facts_come_only_from_lines_that_name_their_writer(self):
        event = "Error Domain=NSPOSIXErrorDomain Code=1 \"Operation not permitted\" UserInfo={NSFilePath=/dev/null}"
        fact = dict(domains=[dict(domain="NSPOSIXErrorDomain", code=1)], paths=["/dev/null"], origin="unconfirmed")
        unknown = [
            # Recorded echoes of sandbox-exec, with the headings of a test log inside.
            "sandbox-exec: SYNTH\nTesting failed:\nFailed to open /dev/null: Operation not permitted\n\nBacktrace: \n"
            "/private/tmp/a.sb:2:2:\n\t(error \"SYNTH\\nTesting failed:\")",
            "sandbox-exec: execvp() of '/usr/bin/xctest' failed: Operation not permitted",
            # A quotation of a test, and errors whose writer is not stated.
            "a.swift:1: error: -[A.B testC] : XCTAssertEqual failed: (\"x\nTesting failed:\n" + event + "\")",
            "Test Case '-[A.B testC]' failed (0.1 seconds).", "** TEST EXECUTE FAILED **",
            "xctest: Error: /dev/null: Operation not permitted", "xcodebuild: error: " + event, event,
            "xcodebuild[12:3f45] " + event, "x " + self.native + event, "\t" + self.native + event,
            self.native.replace("12:3f45", "12") + event,
            # The full prefix of a process that is not of this stage, or was not at that time.
            self.native.replace("12:", "13:") + event, self.native.replace("11:22:33", "11:22:22") + event,
            self.native.replace("11:22:33", "11:22:44") + event, self.native.replace("2026-12-30", "2026-13-30") + event,
            "Sandbox: xctest(12) deny(1) file-write-data /dev/null",
        ]
        for text in unknown:
            with self.subTest(text=text):
                count = len(text.splitlines())
                for before, after in (("", ""), (self.native + event + "\n", ""), ("", "\n" + self.native + event)):
                    facts, info = self.phase_facts(before + text + after)
                    expected = [dict(fact, line=1 if before else count + 1, count=1)] if before or after else []
                    self.assertEqual(facts, expected)
                    self.assertEqual((info["unconfirmed_lines"], info["unknown_lines"]), (len(expected), count))
        self.assertEqual(self.phase_facts(self.native.replace("xcodebuild", "private") + event)[0],
                         [dict(fact, line=1, count=1)])
        # An explicit zone wins over the zone of this machine.
        zoned = datetime.fromtimestamp(self.moment, timezone(timedelta(hours=5))).strftime("%Y-%m-%d %H:%M:%S.444+0500")
        self.assertEqual(self.phase_facts(self.native.replace(self.native[:23], zoned) + event)[1]["unconfirmed_lines"], 1)
        self.assertEqual(g.public_phase_facts(self.native + event)[1]["unknown_lines"], 1)
        # Unknown lines take no row, whatever their number or place.
        for lines in ([*unknown * 30, self.native + event], [self.native + event, *unknown * 30]):
            facts, info = self.phase_facts("\n".join(lines))
            self.assertEqual([dict(row, line=0) for row in facts], [dict(fact, line=0, count=1)])
            self.assertEqual((info["rows"], info["omitted_rows"], info["unconfirmed_lines"]), (1, 0, 1))

    def test_phase_facts_read_no_meaning_from_prose(self):
        for text in ("Could not connect to testmanagerd while launching the test runner", "Operation not permitted",
                     "Failed to save: Permission denied", "There is a problem launching using posix_spawn (error code: 1).",
                     "The operation couldn\u2019t be completed. (NSPOSIXErrorDomain error 1.)", "xctest crashed", "deny(1) mach-lookup x"):
            with self.subTest(text=text):
                self.assertEqual(self.phase_facts(self.native + text), ([], dict(
                    lines=1, unconfirmed_lines=1, unknown_lines=0, rows=0, omitted_rows=0)))

    @staticmethod
    def result(*rows, **changes):
        return dict(dict(rows=list(rows), omitted_rows=0, unconfirmed_rows=[], omitted_unconfirmed_rows=0, stage_processes=1,
                         unbound_events=0, unbound_listed_events=0), **changes)

    def test_sandbox_denials_name_the_refused_target(self):
        root = "/tmp/agentdeck-macos-xctest.Ab12Cd34"
        temp = "/private/var/folders/x1/abc/T"
        for text, operation, kind, target in (
            # Shapes recorded from the kernel for inert tools; names and roots are synthetic.
            ("file-write-create " + temp + "/TemporaryItems/NSIRD_xcodebuild_aB3dE6",
             "file-write-create", "file", "<darwin-temp>/TemporaryItems/NSIRD_xcodebuild_*"),
            ("file-write-create " + temp + "/TemporaryItems/NSIRD_private_aB3dE6",
             "file-write-create", "file", "<darwin-temp>/TemporaryItems/NSIRD_*"),
            ("file-write-create " + temp + "/com.apple.dt.Xcode/TestReport/private",
             "file-write-create", "file", "<darwin-temp>/com.apple.dt.Xcode/TestReport/*"),
            ("file-write-create " + temp + "/0FDDB049-7571-4B1C-8E0E-0123456789AB",
             "file-write-create", "file", "<darwin-temp>/<uuid>"),
            (f"file-write-data /private{root}/a private name.app", "file-write-data", "file", "<root>/*.app"),
            ("file-write-data /dev/null", "file-write-data", "device", "/dev/null"),
            ("file-write-data /dev/ptmx", "file-write-data", "device", "/dev/ptmx"),
            ("file-ioctl /dev/ttys012", "file-ioctl", "device", "/dev/ttys*"),
            ("file-write-data /dev/private", "file-write-data", "device", "/dev/*"),
            ("process-exec* /usr/bin/open", "process-exec", "exec", "/usr/bin/*"),
            ("mach-lookup com.apple.lsd.mapdb", "mach-lookup", "mach", "com.apple.lsd.mapdb"),
            ("mach-lookup com.apple.lsd.private", "mach-lookup", "mach", "com.apple.lsd.*"),
            ("mach-lookup com.apple.private-name", "mach-lookup", "mach", "com.apple.*"),
            ("mach-lookup private.name", "mach-lookup", "mach", "unlisted"),
            ("network-outbound remote:*:9", "network-outbound", "network", "remote"),
            ("network-bind local:*:0", "network-bind", "network", "local"),
            ("network-outbound /private/var/run/mDNSResponder", "network-outbound", "network", "/var/run/mDNSResponder"),
            ("network-outbound private", "network-outbound", "network", "unlisted"),
            ("file-write-data <private>", "file-write-data", "file", "redacted"),
            ("private-operation", "unlisted", "other", "none"),
        ):
            with self.subTest(text=text):
                expected = dict(process="xctest", operation=operation, kind=kind, target=target, count=2, first_ms=1000)
                result = self.denials(*["xctest(12) deny(1) " + text] * 2, root=root)
                self.assertEqual(result, self.result(expected))
                self.assert_closed_vocabulary(result["rows"])

    def test_sandbox_denials_belong_to_a_process_of_the_stage(self):
        event = "xctest(12) deny(1) file-write-data /dev/null"
        self.assertEqual(self.denials("private(12) deny(1) file-write-data /dev/null")["rows"][0]["process"], "unlisted")
        # Same names and targets, but another process, another life of the same
        # number, or not a report of the kernel.
        for other, listed in (
            ("xctest(13) deny(1) file-write-data /dev/null", 1), (self.violation(event, 5.5), 1),
            ("private(13) deny(1) file-write-data /dev/null", 0), (self.violation(event, processID=12), 0),
            (self.violation(event, subsystem="x"), 0), (self.violation(event, category="x"), 0),
            (self.violation("", eventMessage="x Sandbox: " + event), 0),
            (self.violation("xctest(13) deny(1) file-write-data /dev/null", threadID=7), 1),
        ):
            with self.subTest(other=other):
                self.assertEqual(self.denials(other), self.result(unbound_events=1, unbound_listed_events=listed))
        # After the last check only a thread that was seen proves the process.
        self.assertEqual(len(self.denials(self.violation(event, 5.5, threadID=7))["rows"]), 1)
        # The query is cut to seconds, so the edges of the stage are checked again.
        for after in (-.5, 9.5):
            self.assertEqual(self.denials(self.violation(event, after))["unbound_events"], 0)
            self.assertEqual(self.denials(self.violation(event, after))["rows"], [])
        # The kernel folds repeats of one refusal and tells them later.
        def folded(text, after=2.0, threadID=99):
            return self.violation("", after, threadID=threadID, eventMessage="3 duplicate reports for Sandbox: " + text)
        # Neither the time nor the thread of that report is that of the refusal.
        weak = dict(operation="file-write-data", kind="device", target="/dev/null", count=3)
        for late in (folded(event), folded(event, threadID=7), folded(event, 9.5)):
            self.assertEqual(self.denials(late), self.result(unconfirmed_rows=[weak]))
            both = self.denials(event, late)
            self.assertEqual(([row["count"] for row in both["rows"]], both["unconfirmed_rows"]), ([1], [weak]))
        for after, unbound in ((2.0, 1), (9.5, 0)):
            self.assertEqual(self.denials(folded(event.replace("12", "13"), after)),
                             self.result(unbound_events=unbound, unbound_listed_events=unbound))
        young = [[12, self.moment + 3, self.moment + 5, []]]
        for early in (folded(event), json.loads(json.dumps(self.violation(event, 2)))):
            self.assertEqual(g.public_denials([early], self.moment, self.moment + 9, young)["unbound_events"], 1)
        # Refused reads give way to anything else; the order stays that of time.
        reads = [self.violation(f"xctest(12) deny(1) file-read-data /usr/{a}/{b}", .1) for a in ("bin", "lib")
                 for b in sorted(g.PHASE_PATH_NAMES)[:30]]
        many = self.denials(*reads, event)
        self.assertEqual((len(many["rows"]), many["omitted_rows"], many["rows"][-1]["target"]), (40, 21, "/dev/null"))

    def test_diagnostics_without_a_result_name_the_gap_and_keep_the_exit(self):
        seen = self.violation("xctest(12) deny(1) file-write-data /dev/null")
        found = self.result(dict(process="xctest", operation="file-write-data", kind="device", target="/dev/null", count=1,
                                 first_ms=1000))
        dump, test = g.dump, self

        def receipt(tries, pid=5, operation="file-read-data", after=10.5, path="", repeats="", **changes):
            text = f"{repeats}Sandbox: cat({pid}) deny(1) {operation} {self.e.resolve()}/{self.stage}.probe{tries}{path}"
            return self.violation("", after, eventMessage=text, **changes)

        def log(*events, finished=1, missing=0, attempt=1, probe=receipt):
            def answer(argv, tries):
                if tries < attempt:
                    return json.dumps(dict(count=0, finished=1)).encode()
                stage = [probe(tries)] if probe else []
                lines = [*events, *stage, dict(count=len(events) + len(stage) + missing, finished=finished)]
                return "\n".join(line if isinstance(line, str) else json.dumps(line) for line in lines).encode()
            return answer

        def broken(error):
            def answer(argv, tries):
                raise error
            return answer

        def full(kind):
            def write(path, value):
                if path.name.endswith(kind):
                    path.write_text("{")
                    raise OSError(28, "No space left on device")
                dump(path, value)
            return write

        denied, late = subprocess.CalledProcessError(64, "log"), subprocess.TimeoutExpired("log", 90)
        # Refusals that look like the one of our probe.
        others = [functools.partial(receipt, **changes) for changes in (
            dict(pid=6), dict(operation="file-read-metadata"), dict(after=8.9), dict(after=12.1), dict(path="0"), dict(path="/x"),
            dict(repeats="2 duplicate reports for "), dict(processID=5), dict(subsystem="x"), dict(category="x"))]
        both = "observer-start", "observer-stopped", "observer-late", "observer-empty"
        for gap, answer, writer, denials, lines, *probe in (
            *((None, log(seen, probe=other), dump, "log-silent", 1) for other in others),
            # The probe was not refused, and somebody else was at a similar path.
            *((None, log(probe=functools.partial(receipt, pid=6)), dump, "probe-failed", 1, code) for code in (0, 71, -9)),
            *((None, log(seen), dump, "probe-failed", 1, code) for code in (0, 71, OSError(), subprocess.TimeoutExpired("cat", 10))),
            (None, log(seen, probe=lambda tries: receipt(1), attempt=2), dump, found, 1),
            # The clock of the log is behind or ahead of the time of day.
            *((None, log(seen, probe=functools.partial(receipt, after=after)), dump, found, 1) for after in (9.1, 11.9)),
            (None, log(seen), dump, found, 1), (None, log(seen, attempt=3), dump, found, 1), (None, log(), dump, self.result(), 1),
            *((gap, log(seen), dump, gap, gap) for gap in both),
            (None, broken(denied), dump, "log-query", 1), (None, broken(late), dump, "log-query", 1),
            (None, broken(OSError()), dump, "log-query", 1), (None, lambda *_: b"not json\n", dump, "log-parse", 1),
            (None, lambda *_: b"", dump, "log-parse", 1), (None, log("[1]"), dump, "log-parse", 1),
            (None, log(dict(eventMessage="x")), dump, "log-parse", 1), (None, log(seen, finished=0), dump, "log-incomplete", 1),
            (None, log(seen, missing=1), dump, "log-incomplete", 1), (None, log(seen, probe=None), dump, "log-silent", 1),
            (None, log(seen, attempt=4), dump, "log-silent", 1),
            (None, log(seen), full("-denials.json"), "evidence-missing", 1),
            (None, log(seen), full("-processes.json"), found, "evidence-missing"),
        ):
            self.stage = "resident-parse" if denials == "log-parse" else "resident"
            with self.subTest(gap=gap, denials=denials, lines=lines, probe=probe):
                for path in self.e.glob(self.stage + "[.-]*"):
                    path.unlink()
                queries, probes, killed, limits = [], [], [], []

                class Probe:
                    pid = 5

                    def __init__(self, argv, **options):
                        test.assertEqual((argv[0], argv[3], argv[-1] in argv[2]), ("/usr/bin/sandbox-exec", "/bin/cat", True))
                        test.assertTrue(Path(argv[-1]).is_file())
                        probes.append(argv)

                    def wait(self, timeout=None):
                        limits.append(timeout)
                        if probe and timeout and isinstance(probe[0], Exception):
                            raise probe[0]
                        return probe[0] if probe else 1

                    def kill(self):
                        killed.append(self.pid)

                @contextlib.contextmanager
                def processes(record):
                    yield
                    record.update(gap=gap, spans=self.spans)

                def run(argv, **options):
                    if argv[0] == "/usr/bin/log":
                        queries.append(argv)
                        return subprocess.CompletedProcess(argv, 0, answer(argv, len(queries)))
                    options["stderr"].write((self.native + "/dev/null\n").encode())
                    return subprocess.CompletedProcess(argv, 65)

                clock = iter([self.moment, self.moment + 9])
                with patch.object(g.subprocess, "run", run), patch.object(g.time, "sleep"), \
                        patch.object(g.subprocess, "Popen", Probe), \
                        patch.object(g.StageProcesses, "identity", lambda _, pid: (os.getpid(), self.moment + 10)), \
                        patch.object(g, "dump", writer), patch.object(g, "stage_processes", processes), \
                        patch.object(g.time, "time", lambda: next(clock, self.moment + 11)):
                    try:
                        g.hosted_stage(self.e, self.stage, ["tool"], g.SAFE_ENV)
                    except SystemExit as error:
                        self.assertEqual(error.code, 65)
                    except Exception as error:
                        self.fail(f"diagnostics replaced the exit: {error!r}")
                try:
                    diagnostics = g.hosted_diagnostics(self.e)
                except ValueError as error:
                    self.fail(f"a cut file aborted the summary: {error}")
                self.assertEqual(diagnostics["phase_denials"][self.stage],
                                 dict(unavailable=denials) if isinstance(denials, str) else denials)
                info = diagnostics["phase_exit"][self.stage]
                self.assertEqual(info, dict(exit_code=65, lines=1, unavailable=lines) if isinstance(lines, str) else dict(
                    exit_code=65, lines=1, unconfirmed_lines=1, unknown_lines=0, rows=1, omitted_rows=0))
                self.assertEqual(len(queries), 0 if gap or denials == "probe-failed" else 3 if denials == "log-silent" else len(probes))
                self.assertEqual((len(killed), limits), (len(probes), [10, None] * len(probes)))
                for query in queries:
                    self.assertEqual([query[query.index(option) + 1] for option in ("--start", "--end")],
                                     [f"@{int(self.moment)}", f"@{int(self.moment + 11) + 1}"])

    def test_diagnostics_belong_to_failed_test_stages(self):
        for name, status in (("ordinary", 0), ("restart1", 65), ("ordinary-parse", 64), ("resident", 65),
                             ("routing-parse", 64), ("peer-build", 65)):
            calls = []

            def denials(*args):
                calls.append(args[1])
                return dict(rows=[])
            with patch.object(g.subprocess, "run", return_value=subprocess.CompletedProcess([], status)), \
                    patch.object(g, "sandbox_denials", denials):
                try:
                    g.hosted_stage(self.e, name, ["tool"], g.SAFE_ENV)
                    code = 0
                except SystemExit as error:
                    code = error.code or "raised"
            self.assertEqual(code, status)
            # Only a stage inside our sandbox has refusals to look for.
            self.assertEqual(calls, [name] if name in ("resident", "routing-parse") else [])
        self.assertEqual(g.hosted_diagnostics(self.e).get("phase_denials"), {
            "resident": dict(rows=[]), "routing-parse": dict(rows=[]),
            "restart1": dict(unavailable="not-sandboxed"), "ordinary-parse": dict(unavailable="not-sandboxed")})

    def test_the_stage_ends_when_its_command_does(self):
        # Closing the observer takes time that belongs to nobody.
        clock = [100.0]

        @contextlib.contextmanager
        def slow(record):
            yield
            clock[0] += 50
        with patch.object(g.subprocess, "run", return_value=subprocess.CompletedProcess([], 65)), \
                patch.object(g.time, "time", lambda: clock[0]), patch.object(g, "stage_processes", slow), \
                patch.object(g, "sandbox_denials", return_value={}) as denials, self.assertRaises(SystemExit):
            g.hosted_stage(self.e, "resident", ["tool"], g.SAFE_ENV)
        self.assertEqual(denials.call_args.args[2:4], (100, 100))

    def test_phase_fact_fields_are_bounded(self):
        names = ("null", "zero", "tty", "ptmx", "random", "urandom", "fd", "stdin", "stdout", "stderr")
        facts = g.public_line_facts("error: " + " ".join("/dev/" + name for name in names))
        self.assertEqual(facts["paths"], ["/dev/" + name for name in names[:8]])
        # A path keeps its base and as many components.
        deep = g.public_line_facts("error: /usr/" + "/".join(["bin", "lib"] * 5))
        self.assertEqual(deep["paths"], ["/usr/" + "/".join(["bin", "lib"] * 4)])

    def test_phase_root_is_told_from_the_fixture_root(self):
        root, fixture = ("/private/tmp/agentdeck-macos-xctest." + name for name in ("Ab12Cd34", "Ef56Gh78"))
        log = self.native + f"error: {root}/tmp/a {fixture}/tmp/b \u201cagentdeck-macos-xctest.Ef56Gh78\u201d\n"

        def paths(name="resident"):
            text, diag = self.phase_diagnostics(log, name)
            self.assertNotIn("Ab12", text)
            self.assertNotIn("Ef56", text)
            return diag["phase_facts"][name][0]["paths"]

        unknown = [".../<xctest-root>", "<xctest-root>/tmp/*"]
        self.assertEqual(paths(), unknown)
        argv = self.e / "resident.argv.json"
        known = [".../<other-xctest-root>", "<root>/tmp/*", "<other-xctest-root>/tmp/*"]
        # With and without a sandbox, and for the reader, the bundle names the root.
        for name, command in (("resident", ["/usr/bin/sandbox-exec", "-f", root + "/test-run.sb", "xcodebuild", "-resultBundlePath"]),
                              ("ordinary", ["xcodebuild", "-resultBundlePath"]), ("restart1-parse", ["xcresulttool", "--path"])):
            (self.e / (name + ".argv.json")).write_text(json.dumps([*command, f"{root}/{name.removesuffix('-parse')}.xcresult", "x"]))
            self.assertEqual(paths(name), known, name)
        for bad in ("[]", "{}", "[1, \"-f\", 2]", "not json", json.dumps(["x", root + "/ordinary.xcresult"]),
                    json.dumps(["x", "/a/b/resident.xcresult"]), json.dumps([root + "/a/resident.xcresult"])):
            argv.write_text(bad)
            self.assertEqual(paths(), unknown, bad)

    def test_phase_facts_read_nserror_domains_and_codes(self):
        line = ('error = Error Domain=NSCocoaErrorDomain Code=513 "You don\u2019t have permission to save in \u201cT\u201d." '
                "UserInfo={NSFilePath=/dev/null, NSUnderlyingError=0x1 {Error Domain=NSPOSIXErrorDomain Code=1 "
                '"Operation not permitted"}}\n')
        rows, _ = self.phase_facts(self.native + line)
        self.assertEqual(rows, [dict(
            line=1, count=1, origin="unconfirmed",
            domains=[dict(domain="NSCocoaErrorDomain", code=513), dict(domain="NSPOSIXErrorDomain", code=1)],
            paths=[".../T", "/dev/null"])])

    def test_phase_facts_take_codes_only_from_listed_values_in_nserror_positions(self):
        def domains(line):
            return g.public_line_facts(line).get("domains", [])

        posix = dict(domain="NSPOSIXErrorDomain", code=1)
        cocoa = dict(domain="NSCocoaErrorDomain", code=513)
        # Free text cannot supply a code, listed or not.
        for text in ("Error Domain=NSPOSIXErrorDomain Code=963214", "Error Domain=NSPOSIXErrorDomain Code=1",
                     "NSPOSIXErrorDomain error 963214", "NSPOSIXErrorDomain, code: 1"):
            for line in (f'Error Domain=NSCocoaErrorDomain Code=513 "{text}" UserInfo={{}}',
                         f"Error Domain=NSCocoaErrorDomain Code=513 \"x\" UserInfo={{NSLocalizedDescription={text}}}"):
                with self.subTest(line=line):
                    self.assertEqual(domains(line), [cocoa])
        for line, expected in (
            ("[MT] Error: Error Domain=NSPOSIXErrorDomain Code=1 \"x\"", [posix]),
            ("NSUnderlyingError=0x6f {Error Domain=NSPOSIXErrorDomain Code=1 \"x\"}", [posix]),
            ("NSLocalizedDescription = Error Domain=NSPOSIXErrorDomain Code=1", []),
            ("(NSPOSIXErrorDomain error 1.)", []),
            # A number without a listed meaning stays unpublished in any position.
            ("Error Domain=NSPOSIXErrorDomain Code=963214 \"x\"", [dict(domain="NSPOSIXErrorDomain", code="other")]),
            ("Error Domain=NSCocoaErrorDomain Code=1 \"x\"", [dict(domain="NSCocoaErrorDomain", code="other")]),
            ("Error Domain=NSPOSIXErrorDomain Code=01 \"x\"", [dict(domain="NSPOSIXErrorDomain", code="other")]),
            ("Error Domain=XCTHTestRunnerErrorDomain Code=7 \"x\"", [dict(domain="XCTHTestRunnerErrorDomain", code="other")]),
            ("Error Domain=Private.Domain Code=1 \"x\"", [dict(domain="other")]),
        ):
            with self.subTest(line=line):
                self.assertEqual(domains(line), expected)
        text, _ = self.phase_diagnostics(
            'Error Domain=NSCocoaErrorDomain Code=963214 "NSCocoaErrorDomain error 963214" '
            "UserInfo={NSLocalizedDescription=Error Domain=NSCocoaErrorDomain Code=963214}\n")
        self.assertNotIn("963214", text)

    def test_phase_facts_survive_empty_quotes(self):
        try:
            facts = g.public_line_facts('x "" \'\' \u201c\u201d: /dev/null')
        except TypeError:
            self.fail("empty quotes must not abort the summary")
        self.assertEqual(facts, dict(paths=["/dev/null"]))

    def test_phase_facts_keep_denials_in_any_position(self):
        def rows(*lines):
            return self.phase_facts("".join(self.native + line + "\n" for line in lines))

        # Identical facts collapse, and a denial outranks any number of other rows.
        noise = [f"Error Domain=NSPOSIXErrorDomain Code={code} \"x\"" for code in range(40, 80)]
        for domain, code in (("NSCocoaErrorDomain", 513), ("NSPOSIXErrorDomain", 1), ("NSPOSIXErrorDomain", 13)):
            found, info = rows(*noise, f"Error Domain={domain} Code={code} \"x\"", *noise)
            self.assertEqual(len(found), 24)
            self.assertIn(dict(line=41, count=1, origin="unconfirmed", domains=[dict(domain=domain, code=code)]), found)
            self.assertEqual([row["line"] for row in found], sorted(row["line"] for row in found))
            self.assertEqual(found[0]["count"], 2)
            self.assertEqual(info, dict(lines=81, unconfirmed_lines=81, unknown_lines=0, rows=41, omitted_rows=17))
        # An error outranks a line that only names a path or a service.
        names = [f"/usr/bin/{name}" for name in sorted(g.PHASE_PATH_NAMES)[:30]]
        self.assertIn(31, [row["line"] for row in rows(*names, noise[0])[0]])
        self.assertEqual(rows("x com.apple.testmanagerd.control")[0], [dict(
            line=1, count=1, origin="unconfirmed", identifiers=["com.apple.testmanagerd.control"])])

    def test_phase_exit_reports_a_signal_only_for_a_signalled_process(self):
        for name, status, code, signal in (("resident", 137, 137, None), ("routing", 255, 255, None),
                                           ("ordinary", -9, 137, 9), ("restart1", 65, 65, None)):
            with self.subTest(status=status):
                with patch.object(g.subprocess, "run", return_value=subprocess.CompletedProcess([], status)), \
                        patch.object(g, "sandbox_denials", return_value={}), self.assertRaises(SystemExit) as caught:
                    g.hosted_stage(self.e, name, ["tool"], g.SAFE_ENV)
                self.assertEqual(caught.exception.code, code)
                exit_info = g.hosted_diagnostics(self.e)["phase_exit"][name]
                self.assertEqual(exit_info["exit_code"], code)
                self.assertEqual(exit_info.get("signal"), signal)
        with patch.object(g.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)):
            g.hosted_stage(self.e, "restart2", ["tool"], g.SAFE_ENV)
        self.assertEqual([path.name for path in self.e.glob("*.signal")], ["ordinary.signal"])

    def signature_tool(self, command, *, display=None, rc=0, verify=0, arch="arm64", **kwargs):
        if "--display" in command:
            return subprocess.CompletedProcess(command, rc, self.signed if display is None else display)
        if "-archs" in command:
            self.assertNotEqual(command[-1], str(self.r / g.APP_PRODUCT))
            return subprocess.CompletedProcess(command, 0, arch + "\n")
        self.assertIn("--verify", command)
        self.assertIn("--strict", command)
        path = Path(command[-1])
        main = path.suffix == ".app" or path.parent.name == "MacOS" or path.parent.parent.name == "Versions"
        if main and "--ignore-resources" not in command:
            return subprocess.CompletedProcess(command, 1, "code has no resources but signature indicates they must be present")
        return subprocess.CompletedProcess(command, verify, "")

    def standalone_signatures(self, display, rc=0, verify=0):
        app = self.r / g.APP_PRODUCT
        self.inner.write_bytes(bytes.fromhex("cffaedfe"))
        inventory = {"entries": {str(self.inner.relative_to(app)): ["file"]}}

        def run(command, **kwargs):
            return self.signature_tool(command, display=display, rc=rc, verify=verify, **kwargs)

        with patch.object(g.subprocess, "run", side_effect=run) as tool:
            g.check_signatures(self.r, self.e, inventory)
            self.assertEqual([c.args[0][-1] for c in tool.call_args_list if "--display" in c.args[0]],
                             list(map(str, (app, self.fixed, self.inner))))

    def test_standalone_unsigned_and_linker_adhoc(self):
        self.standalone_signatures("binary: code object is not signed at all\n", rc=1)
        self.standalone_signatures(self.signed)

    def test_standalone_rejects_identity_entitlements_and_invalid_signature(self):
        for text in (self.signed + "Authority=example", self.signed + "Entitlements=present",
                     self.signed.replace("+0", "+7"), self.signed.replace("not set", "TEAM")):
            with self.subTest(text=text), self.assertRaises(ValueError):
                self.standalone_signatures(text)
        with self.assertRaises(ValueError):
            self.standalone_signatures(self.signed, verify=1)

    signed = ("CodeDirectory v=20400 flags=0x20002(adhoc,linker-signed) hashes=20+0 location=embedded\n"
              "Signature=adhoc\nTeamIdentifier=not set\nSealed Resources=none\n")

    def test_linker_signature_without_resource_seal(self):
        app = self.r / g.APP_PRODUCT
        for path in (app, app / "Contents/MacOS/AgentDeck", app / "Contents/Frameworks/Shared.framework/Versions/A/Shared",
                     self.products / "AgentDeckWidget.appex/Contents/MacOS/AgentDeckWidget",
                     self.products / "AgentDeckSharedTests.xctest/Contents/MacOS/AgentDeckSharedTests"):
            with self.subTest(bundle=path.name), patch.object(g.subprocess, "run", side_effect=self.signature_tool):
                try:
                    result = g.inspect_signature(self.r, path, hosted=path != app)
                except ValueError as error:
                    self.fail(f"valid unsealed bundle rejected: {error}")
                self.assertEqual(result["kind"], "linker-adhoc")
                self.assertTrue(result["verified"])

    def test_signature_double_models_missing_seal(self):
        command = ["/usr/bin/codesign", "--verify", "--strict"]
        main = str(self.r / g.APP_PRODUCT / "Contents/MacOS/AgentDeck")
        self.assertEqual(self.signature_tool(command + [main]).returncode, 1)
        self.assertEqual(self.signature_tool(command + ["--ignore-resources", main]).returncode, 0)
        self.assertEqual(self.signature_tool(command + [str(self.fixed)]).returncode, 0)
        with self.assertRaisesRegex(ValueError, "resource seal"):
            g.hosted_signature(self.signed.replace("Resources=none", "Resources=version2"), 0, "arm64", True)

    def test_unsigned_hosted_architecture_rejected(self):
        def run(argv, **kwargs):
            return self.signature_tool(argv, display="inert: code object is not signed at all\n",
                                       rc=1, arch="x86_64", **kwargs)
        with patch.object(g.subprocess, "run", side_effect=run), \
             self.assertRaisesRegex(ValueError, "unexpected Mach-O architecture"):
            g.inspect_signature(self.r, self.inner, hosted=True)

    def test_inspection_uses_selected_developer_directory(self):
        with patch.object(g.subprocess, "run", side_effect=self.signature_tool) as tool:
            g.inspect_signature(self.r, self.inner, hosted=True)
        self.assertEqual(tool.call_count, 3)
        for call in tool.call_args_list:
            self.assertEqual(call.kwargs["env"].get("DEVELOPER_DIR"), str(self.dev))
        self.assertEqual(tool.call_args_list[1].args[0][-3],
                         str(self.dev / "Toolchains/XcodeDefault.xctoolchain/usr/bin/lipo"))

    def test_signature_rejects_wrong_arch_authority_entitlements_and_corruption(self):
        signed = self.signed
        self.assertEqual(g.hosted_signature(signed, 0, "arm64", True), "linker-adhoc")
        for text, arch, verified in ((signed, "x86_64", True), (signed, "arm64", False),
                                     (signed + "Authority=example", "arm64", True),
                                     (signed.replace("+0", "+7"), "arm64", True),
                                     (signed.replace("linker-signed", "unknown"), "arm64", True)):
            with self.assertRaises(ValueError):
                g.hosted_signature(text, 0, arch, verified)

    def test_wrong_fd_refused_before_lockf(self):
        with patch.object(g.os, "fstat", side_effect=OSError("closed descriptor")):
            with self.assertRaises(OSError):
                g.verify_locks(self.r, self.e)

    def test_nonzero_builder_stops_even_with_embedded_file(self):
        (self.e / "nested.exit").write_text("65\n")
        with patch.object(g, "hosted_inputs", return_value={}), self.assertRaisesRegex(ValueError, "nested"):
            g.hosted_groups(self.r, self.e, self.f, True)
        self.assertFalse((self.e / "sealed-products.json").exists())

    def test_helper_immutable(self):
        g.current_helper(self.r, self.e)
        changed = self.fixed.with_suffix(".new")
        changed.write_bytes(self.fixed.read_bytes())
        changed.chmod(0o700)
        changed.replace(self.fixed)
        with self.assertRaises(ValueError):
            g.current_helper(self.r, self.e)
        self.inner.write_bytes(b"other")
        with patch.object(g.subprocess, "run", return_value=g.subprocess.CompletedProcess([], 1)):
            with self.assertRaises(ValueError):
                g.record_helper_pair(self.r, self.e, "mutant")
        self.assertEqual(g.load(self.e / "mutant-helper.json")["cmp_exit"], 1)

    def simulate(self, fail=None, mutate_after=None):
        original = self.products.parent / "all.xctestrun"
        projected = self.products.parent / "resident.xctestrun"
        original.touch()
        projected.touch()
        def seal(root, evidence):
            self.calls.append("seal")
            _, runner = g.hosted_plans(root, self.dev, self.plan)
            g.dump(evidence / "plans.json", dict(original=str(original), projected=str(projected),
                   runner=runner, original_sha=g.sha(original), projected_sha=g.sha(projected)))

        def stage(evidence, name, argv, env, output=None):
            # Only the reader of a sandboxed bundle goes without a bootstrap: a test
            # run needs one, and the other bundles are read without these limits.
            self.assertEqual(env.get("XPC_NULL_BOOTSTRAP"), "1" if name in ("resident-parse", "routing-parse") else None, name)
            # The resident groups and their readers run inside our sandbox. The App
            # does not start its tests there, so the others are plain commands.
            profile = dict(resident="test-run.sb", routing="routing-run.sb").get(name.removesuffix("-parse"))
            tool = str(self.dev / "usr/bin" / ("xcresulttool" if output else "xcodebuild"))
            self.assertEqual(argv[:4] if profile else argv[:1],
                             ["/usr/bin/sandbox-exec", "-f", str(self.r / profile), tool] if profile else [tool], name)
            self.assertEqual(any("sandbox" in item or item.endswith(".sb") for item in argv), bool(profile), name)
            if not profile:
                # What keeps them away from the real state of a user instead.
                home = str(self.f / ("home" if name.startswith("ordinary") else "restart"))
                for key, value in dict(HOME=home, CFFIXED_USER_HOME=home, AGENTDECK_TEST_HOME=home,
                                       TMPDIR=str(self.f / "tmp") + "/").items():
                    # The App must see the HOME of its account: a test refuses that one.
                    host = None if "HOME" in key and not key.startswith("AGENTDECK") else value
                    self.assertEqual((env.get(key), env.get("TEST_RUNNER_" + key)), (value, host), name)
                self.assertNotIn("AGENTDECK_ALLOW_DEBUG_REAL_STATE", env)
            if output:
                self.assertEqual(name in ("resident-parse", "routing-parse"), env["TMPDIR"] == str(self.r / "tmp") + "/")
                output.write(json.dumps({"testNodes": self.cases[name.removesuffix("-parse")]}).encode())
                return
            self.calls.append(name)
            self.assertEqual(argv[-1], "test-without-building")
            self.assertNotIn("build", argv)
            self.assertNotIn("-scheme", argv)
            self.assertEqual(argv[argv.index("-xctestrun")+1], str(projected if name in ("resident", "routing") else original))
            if name in ("resident", "routing"):
                expected = g.SUITE if name == "resident" else "AgentDeckSharedTests/ResidentReadRoutingTests"
                self.assertEqual([a for a in argv if a.startswith("-only-testing:")], ["-only-testing:" + expected])
                if self.prove and name == "resident":
                    (self.r / g.HANDSHAKE).write_text(g.inheritance_identity(self.r) + "\n" + g.sha(self.inner) + "\n")
                self.assertEqual(env.get("TEST_RUNNER_AGENTDECK_RESIDENT_XCTEST_ROOT"), str(self.r))
                for key in ("HOME", "CFFIXED_USER_HOME"):
                    self.assertEqual(env.get("TEST_RUNNER_" + key), str(self.r / "home"), name)
                self.assertNotIn("AGENTDECK_NATIVE_FIXTURE_ROOT", env)
            elif name == "ordinary":
                self.assertIn("-skip-testing:" + g.SUITE, argv)
                self.assertIn("-skip-testing:AgentDeckSharedTests/ResidentReadRoutingTests", argv)
                self.assertEqual(env["TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT"], str(self.f))
            else:
                self.assertEqual(env["TEST_RUNNER_AGENTDECK_SETTINGS_RESTART_PHASE"], name[-1])
            (evidence / (name + ".log")).write_text("")
            if name == fail:
                raise SystemExit(65)

        def check(root, evidence, name):
            self.calls.append(name)
            if name == mutate_after:
                raise ValueError("changed product")
        with patch.object(g, "hosted_seal", seal), patch.object(g, "hosted_stage", stage), \
             patch.object(g, "hosted_check", check), patch.object(g, "root_identity", return_value="fixture"), \
             contextlib.redirect_stdout(io.StringIO()):
            for resident in (True, False):
                g.hosted_groups(self.r, self.e, self.f, resident)

    def test_one_seal_five_passes_one_final(self):
        self.simulate()
        self.assertEqual(g.PHASES, ("resident", "routing", "ordinary", "restart1", "restart2"))
        self.assertEqual(g.load(self.e / "routing-passed.json")["passed"], 20)
        self.assertEqual(self.calls, ["seal"] + [x for p in g.PHASES for x in (p+"-before", p, p+"-after")] + ["final"])

    def test_65_not_replaced_by_integrity_error(self):
        with self.assertRaises(SystemExit) as err:
            self.simulate("resident", "resident-after")
        self.assertEqual(err.exception.code, 65)
        self.assertEqual(self.calls[-1], "resident-after")
        self.assertNotIn("ordinary", self.calls)

    def test_ordinary_exit_blocks_success_even_with_passing_results(self):
        with self.assertRaises(SystemExit) as err:
            self.simulate("ordinary")
        self.assertEqual(err.exception.code, 65)
        self.assertEqual(self.calls[-1], "ordinary-after")
        self.assertFalse((self.e / "ordinary-passed.json").exists())

    def test_drift_stops_restarts(self):
        with self.assertRaisesRegex(ValueError, "changed product"):
            self.simulate(mutate_after="ordinary-after")
        self.assertNotIn("restart1", self.calls)

    def test_missing_method_blocks_ordinary(self):
        self.cases["resident"][0]["children"][0]["children"].pop()
        with self.assertRaises(ValueError):
            self.simulate()
        self.assertNotIn("ordinary", self.calls)

    def test_incomplete_routing_blocks_ordinary(self):
        self.cases["routing"][0]["children"][0]["children"].pop()
        with self.assertRaises(ValueError):
            self.simulate()
        self.assertNotIn("ordinary", self.calls)
        self.assertFalse((self.e / "routing-passed.json").exists())

    def test_ordinary_rejects_routing_replay(self):
        self.cases["ordinary"].extend(self.cases["routing"])
        with self.assertRaisesRegex(ValueError, "duplicate"):
            self.simulate()

    def test_routing_marker_requires_all_cases_before_ordinary(self):
        for phase, passed in (("resident", 16), ("routing", 19)):
            path = self.e / (phase + "-results.json")
            g.dump(path, dict(testNodes=self.cases[phase]))
            g.dump(self.e / (phase + "-passed.json"), dict(passed=passed, skipped=0, result_sha=g.sha(path)))
        with patch.object(g, "inheritance_check"), patch.object(g, "hosted_run") as run, \
             patch.object(g, "hosted_check"), self.assertRaisesRegex(ValueError, "resident gate missing"):
            g.hosted_groups(self.r, self.e, self.f, False)
        run.assert_not_called()

    def test_routing_results_cannot_change_after_pass(self):
        for phase, passed in (("resident", 16), ("routing", len(self.routing_names))):
            path = self.e / (phase + "-results.json")
            g.dump(path, dict(testNodes=self.cases[phase]))
            g.dump(self.e / (phase + "-passed.json"), dict(passed=passed, skipped=0, result_sha=g.sha(path)))
        g.dump(self.e / "routing-results.json", dict(testNodes=[]))
        with patch.object(g, "inheritance_check"), patch.object(g, "hosted_run") as run, \
             patch.object(g, "hosted_check"), self.assertRaisesRegex(ValueError, "resident gate missing"):
            g.hosted_groups(self.r, self.e, self.f, False)
        run.assert_not_called()

    def test_standalone_plan_binds_routing_selector_and_shared_target(self):
        config = dict(root_id="fixture", developer=str(self.dev), selector=g.ROUTING_SUITE + "/testRead1", opt_in=False)
        g.dump(self.r / "configuration.json", config)
        (self.e / "embedded.sha256").write_text("fake")
        (self.e / "test-build.log").write_text("    Target 'AgentDeckSharedTests' in project 'AgentDeck'\n"
                                              "    Target 'AgentDeckShared' in project 'AgentDeck'\n")
        g.dump(self.e / "sealed-app.json", {})
        source = self.products.parent / "Shared.xctestrun"
        target = next(t for t in self.targets if t["BlueprintName"] == g.SHARED)
        with patch.object(g, "app_facts", return_value={}):
            for change in ({"BlueprintName": g.APP_TESTS}, {"OnlyTestIdentifiers": ["ResidentHelperSessionTests"]},
                           {"SkipTestIdentifiers": ["ResidentReadRoutingTests"]}):
                source.write_bytes(plistlib.dumps(dict(TestConfigurations=[dict(TestTargets=[dict(target, **change)])])))
                with self.assertRaises(ValueError):
                    g.test_plan(self.r, self.e)
            source.write_bytes(plistlib.dumps(dict(TestConfigurations=[dict(TestTargets=[target])])))
            g.test_plan(self.r, self.e)
        projected = plistlib.loads((self.e / "ResidentSharedTests.checked.xctestrun").read_bytes())
        only, = projected["TestConfigurations"][0]["TestTargets"]
        self.assertEqual(only["BlueprintName"], g.SHARED)
        self.assertEqual(only["EnvironmentVariables"]["AGENTDECK_TEST_HOME"], str(self.r / "home"))

    def test_restart_skip_blocks_success(self):
        self.cases["restart2"][0]["children"][0]["children"][0]["result"] = "Skipped"
        with self.assertRaises(ValueError):
            self.simulate()
        self.assertFalse((self.e / "restart2-passed.json").exists())

    def test_restart1_skip_stops_restart2(self):
        self.cases["restart1"][0]["children"][0]["children"][0]["result"] = "Skipped"
        with self.assertRaises(ValueError):
            self.simulate()
        self.assertNotIn("restart2", self.calls)

    def test_ordinary_lost_target_blocks_restarts(self):
        self.cases["ordinary"].pop()
        with self.assertRaises(ValueError):
            self.simulate()
        self.assertNotIn("restart1", self.calls)

    def test_duplicate_handshake(self):
        methods = self.cases["resident"][0]["children"][0]["children"]
        methods.append(methods[0])
        with self.assertRaises(ValueError):
            self.simulate()
        self.assertNotIn("ordinary", self.calls)

    def test_skipped_handshake(self):
        self.cases["resident"][0]["children"][0]["children"][0]["result"] = "Skipped"
        with self.assertRaises(ValueError):
            self.simulate()
        self.assertNotIn("ordinary", self.calls)

    def test_real_process_ancestry_required(self):
        with patch.object(g, "canonical", side_effect=lambda p: p):
            g.runner_worker(3, lambda pid: Path("/Users/runner/runners/v/bin/Runner.Worker"), lambda pid: 1)
            for name in ("/bin/bash", "/Users/runner/work/repo/bin/Runner.Worker"):
                with self.assertRaises(ValueError):
                    g.runner_worker(3, lambda pid: Path(name), lambda pid: 1)

    def test_preexisting_derived_data(self):
        stale = self.r / "build/DerivedData"
        self.fixed.unlink()
        self.assertTrue(stale.is_dir())
        for name in ("go", "build"):
            (self.r / (name + ".sb")).write_text("synthetic")
        cfg = dict(root_id="fake", evidence=str(self.e), developer=str(self.dev), script="abc")
        g.dump(self.r / "configuration.json", cfg)
        with patch.object(g, "root_identity", return_value="fake"), patch.object(g, "sandbox_rules", return_value="synthetic"), \
             patch.object(Path, "cwd", return_value=self.r / "source"), patch.dict(os.environ, {"DEVELOPER_DIR": str(self.dev)}):
            with self.assertRaisesRegex(ValueError, "preexisting"):
                g.nested_ready(self.r, self.e)

    def test_unknown_plan_metadata(self):
        self.plan["__xctestrun_metadata__"] = {"FormatVersion": 99}
        with self.assertRaisesRegex(ValueError, "version"):
            g.hosted_plans(self.r, self.dev, self.plan)

    def test_ordinary_rejects_second_resident(self):
        self.cases["ordinary"].extend(self.cases["resident"])
        with self.assertRaisesRegex(ValueError, "duplicate"):
            self.simulate()

    def test_complete_redacted_report(self):
        for stage in ("app-build", "go-build", "go-helper-buildinfo", "nested", "peer-build", "cleanup",
                      "invocation", "fixtures", "resident-stage", "ordinary-stage", *g.PHASES):
            (self.e / (stage + ".exit")).write_text("0")
        for phase in g.PHASES:
            g.dump(self.e / (phase + "-passed.json"), dict(passed=20 if phase == "routing" else 16,
                                                         skipped=0, result_sha="e" * 64))
            (self.e / (phase + "-parse.exit")).write_text("0")
        g.dump(self.e / "configuration.json", dict(hosted=dict(head="a"*40, tree="b"*40),
               xcode_version="26.4", xcode_build="synthetic", repo="/private/not-for-publication"))
        g.dump(self.e / "leaks.json", [])
        g.dump(self.e / "handshake.json", dict(verified=True))
        for phase in ("app-build", *g.PHASES):
            g.dump(self.e / (phase + "-nodes.json"), {g.LS_NODE: 0, g.POLICY_NODE: 0})
        g.dump(self.e / "plans.json", dict(original_sha="c"*64, projected_sha="d"*64))
        g.dump(self.e / "signatures.json", {"fixture": dict(kind="linker-adhoc", display="private")})
        g.dump(self.e / "build-proof.json", dict(automatic_app_tasks=1, xcode="private"))
        cleanup = dict(checked={name: {"exit": 0} for name in ("app", "widget", "embedded", "fixture")},
                       rejected=[])
        g.dump(self.e / "cleanup-products.json", cleanup)
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn("private/", public.getvalue())
        self.assertNotIn(str(self.base), public.getvalue())
        self.assertEqual(len(json.loads(public.getvalue())["stages"]), 19)
        g.dump(self.e / "routing-passed.json", dict(passed=0, skipped=0, result_sha="e" * 64))
        with self.assertRaisesRegex(ValueError, "missing hosted stage"):
            g.hosted_summary(self.e)
        g.dump(self.e / "cleanup-products.json", dict(checked={}, rejected=[]))
        with self.assertRaisesRegex(ValueError, "missing hosted cleanup"):
            g.hosted_summary(self.e)
        g.dump(self.e / "cleanup-products.json", cleanup)
        (self.e / "restart2-parse.exit").unlink()
        with self.assertRaisesRegex(ValueError, "missing hosted"):
            g.hosted_summary(self.e)

    def build_products(self):
        app = self.r / g.APP_PRODUCT
        widget = app / "Contents/PlugIns" / g.WIDGET
        for item in self.products.glob("*.xctest"):
            exe = item / "Contents/MacOS" / item.stem
            exe.parent.mkdir(parents=True)
            exe.touch()
        for item, suffix in ((app, ""), (widget, ".widget"), (self.products / g.WIDGET, ".widget")):
            exe = item / "Contents/MacOS" / item.stem
            exe.parent.mkdir(parents=True)
            exe.touch()
            info = dict(CFBundleExecutable=item.stem, CFBundleIdentifier=g.DEBUG_ID + suffix,
                        AgentDeckAppGroupIdentifier=g.DEBUG_GROUP, CFBundlePackageType="XPC!" if suffix else "APPL")
            (item / "Contents/Info.plist").write_bytes(plistlib.dumps(info))
        for file in ("Resources/Assets.car", "Frameworks/AgentDeckShared.framework/Versions/A/AgentDeckShared"):
            path = app / "Contents" / file
            path.parent.mkdir(parents=True)
            path.touch()
        artifact = self.r / "build/DerivedData/SourcePackages/artifacts/sparkle/Sparkle/Sparkle.xcframework"
        framework = artifact / "macos-arm64_x86_64/Sparkle.framework"
        sparkle_fixture(framework)
        shutil.copytree(framework, app / g.SPARKLE, symlinks=True)
        shutil.copytree(framework, self.products / "Sparkle.framework", symlinks=True)
        phase = self.r / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build/Script-A60000000000000000000005.sh"
        phase.parent.mkdir(parents=True)
        phase.write_text("#!/bin/sh\n" + g.EMBED_SCRIPT + "\n")
        return widget, info

    def standalone_products(self):
        for item in self.products.glob("*.xctest"):
            shutil.rmtree(item)
        shutil.rmtree(self.products / g.WIDGET)
        shutil.rmtree(self.r / g.APP_PRODUCT / "Contents/PlugIns")
        (self.r / "build/DerivedData/SourcePackages").rename(self.r / "SourcePackages")

    def standalone_configuration(self):
        pbx = self.r / "source" / g.PROJECT / "project.pbxproj"
        native = self.dev / "usr/bin/xcodebuild"
        for path in (pbx, native):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.touch()
        g.dump(self.r / "configuration.json", dict(root_id="synthetic", developer=str(self.dev),
               xcode_sha256=g.sha(native), private_pbx=g.sha(pbx), bundle=g.DEBUG_ID, group=g.DEBUG_GROUP,
               script="A60000000000000000000005"))

    def test_standalone_seal_rejects_changed_sparkle_resource(self):
        self.build_products()
        self.standalone_products()
        self.standalone_configuration()
        resource = self.r / g.APP_PRODUCT / g.SPARKLE / "Versions/B/Resources/Info.plist"
        resource.write_bytes(b"changed")
        def run(argv, **kwargs):
            if argv[0] == "/usr/bin/cmp":
                return subprocess.CompletedProcess(argv, 0)
            return self.signature_tool(argv, **kwargs)
        with patch.object(g, "root_identity", return_value="synthetic"), patch.object(g.subprocess, "run", side_effect=run), \
             self.assertRaisesRegex(g.ProductError, "Sparkle artifact mismatch: resource"):
            g.app_facts(self.r, self.e, inspect_signature=True)
        self.assertFalse((self.e / "built-app-info.plist").exists())

    def test_standalone_seal_collects_identity_helper_and_staging_errors(self):
        self.build_products()
        self.standalone_products()
        self.standalone_configuration()
        app = self.r / g.APP_PRODUCT
        info = app / "Contents/Info.plist"
        info.write_bytes(plistlib.dumps(dict(plistlib.loads(info.read_bytes()), AgentDeckAppGroupIdentifier="other")))
        (app / "Contents/Resources/Assets.car").unlink()
        self.fixed.unlink()
        staged = self.products / "Sparkle.framework"
        shutil.rmtree(staged)
        staged.symlink_to("missing")
        (self.products / "unknown").write_bytes(macho(6))
        (self.products / "Other.app").mkdir()
        with patch.object(g, "root_identity", return_value="synthetic"), patch.object(g.subprocess, "run", side_effect=self.signature_tool), \
             self.assertRaises(g.ProductError) as caught:
            g.app_facts(self.r, self.e, inspect_signature=True)
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["incorrect App identity or group", "incomplete App", "fixed Helper drifted",
                               "embedded Helper mismatch", "unexpected staged Sparkle link", "unexpected staged Mach-O",
                               "unexpected executable bundle"])

    def support_products(self):
        platform = self.dev / "Platforms/MacOSX.platform/Developer"
        dest = self.r / g.APP_PRODUCT / "Contents/Frameworks"
        for folder, names in (("Frameworks", ("XCTest", "Testing", "XCUIAutomation")),
                              ("PrivateFrameworks", ("XCUnit", "XCTAutomationSupport", "XCTestCore", "XCTestSupport"))):
            for name in names:
                source = platform / "Library" / folder / (name + ".framework")
                version = source / "Versions/A"
                for item in ("Resources/Info.plist", "Resources/version.plist", "_CodeSignature/CodeResources",
                             "Modules/module.modulemap"):
                    (version / item).parent.mkdir(parents=True, exist_ok=True)
                    (version / item).write_text(name + item)
                (version / name).write_bytes(macho(6) + name.encode())
                (source / "Versions/Current").symlink_to("A")
                for item in (name, "Resources", "Modules"):
                    (source / item).symlink_to("Versions/Current/" + item)
                shutil.copytree(source, dest / source.name, symlinks=True, ignore=shutil.ignore_patterns("Modules"))
        (platform / "usr/lib").mkdir(parents=True)
        for name in ("libXCTestSwiftSupport.dylib", "libXCTestBundleInject.dylib"):
            path = platform / "usr/lib" / name
            path.write_bytes(macho(6) + name.encode())
            shutil.copyfile(path, dest / name)
        return dest

    def native_products(self):
        app = self.r / g.APP_PRODUCT
        binaries = {self.inner, app / "Contents/MacOS/AgentDeck",
                    app / "Contents/PlugIns/AgentDeckWidget.appex/Contents/MacOS/AgentDeckWidget",
                    self.products / "AgentDeckWidget.appex/Contents/MacOS/AgentDeckWidget",
                    app / "Contents/Frameworks/AgentDeckShared.framework/Versions/A/AgentDeckShared",
                    self.products / "AgentDeckShared.framework/Versions/A/AgentDeckShared"}
        for bundle in self.products.glob("*.xctest"):
            binaries.add(bundle / "Contents/MacOS" / bundle.stem)
        for path in binaries:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(macho(2, (0x0100000c,)))
        return binaries

    def test_staged_symbols_and_xcode_support_keep_native_checks(self):
        self.build_products()
        staged_symbols(self.r / "build/DerivedData" / g.OFFLINE_PACKAGE, self.products)
        self.support_products()
        for item in ("Sparkle.xcframework-macos.signature", "AgentDeck.swiftmodule/arm64-apple-macos.swiftdoc",
                     "AgentDeck.swiftmodule/Project/arm64-apple-macos.swiftsourceinfo", "AgentDeck.xctestrun"):
            path = self.products / item
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(plistlib.dumps({}) if item.endswith(".signature") else b"\x00\x01metadata")
        binaries = self.native_products()
        inventory = g.hosted_inventory(self.r)
        with patch.object(g, "inspect_signature", return_value={"kind": "linker-adhoc"}) as inspect:
            g.hosted_signatures(self.r, inventory)
        self.assertEqual({call.args[1] for call in inspect.call_args_list},
                         binaries | {self.fixed, self.r / "resident-pipe-peer"})
        self.assertEqual(sum("/DWARF/" in path for path in inventory["vendor"]), 5)

    def test_symbol_content_location_and_type(self):
        self.build_products()
        source = staged_symbols(self.r / "build/DerivedData" / g.OFFLINE_PACKAGE, self.products)
        name = "Sparkle.framework.dSYM/Contents/Resources/DWARF/Sparkle"
        staged = self.products / name
        original = staged.read_bytes()
        for hosted, check in ((True, g.hosted_inventory), (False, g.check_bundle_tree)):
            if not hosted:
                self.standalone_products()
                source = self.r / g.OFFLINE_PACKAGE / "macos-arm64_x86_64/dSYMs"
            with self.subTest(hosted=hosted):
                check(self.r)
                staged.write_bytes(original + b"changed")
                with self.assertRaisesRegex(ValueError, "vendor artifact mismatch"):
                    check(self.r)
                mixed = bytearray(macho(10))
                struct.pack_into("<I", mixed, 48 + 32 + 12, 6)  # arm64 is a dylib instead of a dSYM.
                for data in (macho(2), mixed, macho(10, (0x0100000c,))):
                    (source / name).write_bytes(data)
                    staged.write_bytes(data)
                    with self.assertRaisesRegex(ValueError, "symbol type"):
                        check(self.r)
                (source / name).write_bytes(original)
                staged.unlink()
                staged.symlink_to("../../../Info.plist")
                with self.assertRaises((ValueError, OSError)):
                    check(self.r)
                staged.unlink()
                staged.write_bytes(original)
                extra = staged.with_name("Unknown")
                extra.write_bytes(macho(2))
                with self.assertRaisesRegex(ValueError, "vendor contents"):
                    check(self.r)
                extra.unlink()
                bundle = self.products / "Updater.app.dSYM"
                other = self.products / "moved"
                bundle.rename(other)
                with self.assertRaisesRegex(ValueError, "incomplete Sparkle symbols"):
                    check(self.r)
                bundle.symlink_to("moved")
                with self.assertRaisesRegex(ValueError, "vendor directory"):
                    check(self.r)
                bundle.unlink()
                other.rename(bundle)

    def test_symbols_require_declared_directory(self):
        self.build_products()
        source = self.r / "build/DerivedData" / g.OFFLINE_PACKAGE
        staged_symbols(source, self.products)
        info = source / "Info.plist"
        manifest = plistlib.loads(info.read_bytes())
        del manifest["AvailableLibraries"][0]["DebugSymbolsPath"]
        info.write_bytes(plistlib.dumps(manifest))
        with self.assertRaisesRegex(ValueError, "symbols declaration"):
            g.hosted_inventory(self.r)

    def test_symbol_collection_reports_missing_redirected_and_wrong_type(self):
        self.build_products()
        source = staged_symbols(self.r / "build/DerivedData" / g.OFFLINE_PACKAGE, self.products)
        shutil.rmtree(self.products / "Installer.xpc.dSYM")
        redirected = self.products / "Updater.app.dSYM"
        redirected.rename(self.products / "moved")
        redirected.symlink_to("moved")
        name = "Autoupdate.dSYM/Contents/Resources/DWARF/Autoupdate"
        for base in (source, self.products):
            (base / name).write_bytes(macho(6))
        with self.assertRaises(g.ProductError) as caught:
            g.sparkle_symbols(self.r, hosted=True)
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["incomplete Sparkle symbols", "unexpected vendor directory", "unexpected Sparkle symbol type"])

    def test_product_bundle_inventory_rejects_retargeted_alias(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        alias = app / g.SPARKLE / "Updater.app"
        alias.unlink()
        alias.symlink_to("Versions/B/Updater.app")
        with self.assertRaisesRegex(g.ProductError, "unexpected Sparkle link"):
            g.product_bundles(app)

    def test_unknown_macho_never_trusted_by_suffix(self):
        self.build_products()
        self.inner.write_bytes(macho(2, (0x0100000c,)))
        for name in ("Unknown.dSYM/Contents/Resources/DWARF/Unknown", "Nested/Autoupdate.dSYM/Contents/Resources/DWARF/Autoupdate",
                     "AgentDeck.app/Contents/Frameworks/libswift_Concurrency.dylib",
                     "AgentDeck.app/Contents/MacOS/__preview.dylib", "Sparkle.xcframework-macos.signature"):
            with self.subTest(name=name):
                path = self.products / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(macho(6, (0x0100000c,)))
                with patch.object(g, "inspect_signature", return_value={"kind": "linker-adhoc"}), \
                     self.assertRaisesRegex(ValueError, "unexpected product Mach-O"):
                    g.hosted_signatures(self.r, g.hosted_inventory(self.r))
                path.unlink()
        self.standalone_products()
        (self.products / "Autoupdate.dSYM").write_bytes(macho(2))
        with self.assertRaises((OSError, ValueError)):
            g.check_bundle_tree(self.r)

    def test_xcode_support_tampering(self):
        self.build_products()
        dest = self.support_products()
        for name in ("XCTest.framework/Versions/A/XCTest", "Testing.framework/Versions/A/_CodeSignature/CodeResources",
                     "XCUnit.framework/Versions/A/Resources/Info.plist", "libXCTestSwiftSupport.dylib",
                     "libXCTestBundleInject.dylib"):
            path = dest / name
            original = path.read_bytes()
            with self.subTest(name=name):
                path.write_bytes(macho(6) + b"tampered")
                with self.assertRaisesRegex(ValueError, "vendor artifact mismatch|XCTest support"):
                    g.hosted_inventory(self.r)
                path.write_bytes(original)
        binary = dest / "libXCTestSwiftSupport.dylib"
        binary.rename(dest / "other")
        binary.symlink_to("other")
        with self.assertRaisesRegex(ValueError, "XCTest support"):
            g.hosted_inventory(self.r)
        binary.unlink()
        (dest / "other").rename(binary)
        (dest / "XCTest.framework/Versions/A/extra").write_bytes(macho(6))
        with self.assertRaisesRegex(ValueError, "vendor contents"):
            g.hosted_inventory(self.r)

    def test_support_link_cannot_redirect_inside_framework(self):
        self.build_products()
        link = self.support_products() / "XCTest.framework/XCTest"
        link.unlink()
        link.symlink_to("Versions/Current/Resources/Info.plist")
        self.assertTrue(link.resolve().is_file())
        with self.assertRaisesRegex(ValueError, "vendor artifact mismatch"):
            g.hosted_inventory(self.r)

    def test_unexpected_support_resource_is_a_counted_rejection(self):
        self.build_products()
        extra = self.support_products() / "XCUnit.framework/Versions/A/Resources/Extra.plist"
        extra.write_bytes(b"inert")
        with self.assertRaises(g.ProductError) as caught:
            g.hosted_inventory(self.r)
        self.assertIn("unexpected vendor contents", str(caught.exception))

    def test_hard_link_is_reported_before_skipping(self):
        directory = self.base / "inventory"
        directory.mkdir()
        file = directory / "plain"
        file.touch()
        os.link(file, self.r / "outside")
        with self.assertRaises(g.ProductError) as caught:
            g.private_inventory(directory)
        self.assertEqual(caught.exception.summary["issues"], [
            dict(bundle="products", reason="external hard link", signature="none", verification="unchecked", count=1)])

    def test_unreadable_directory_is_reported(self):
        directory = self.base / "inventory/restricted"
        directory.mkdir(parents=True)
        (directory / "inert").touch()
        mode = directory.stat().st_mode & 0o777
        try:
            directory.chmod(0)
            with self.assertRaisesRegex(g.ProductError, "unreadable directory"):
                g.private_inventory(directory.parent)
        finally:
            directory.chmod(mode)

    def test_inventory_rejects_special_unreadable_and_unsafe_entries(self):
        directory = self.base / "inventory"
        directory.mkdir()
        os.mkfifo(directory / "special")
        (directory / "hidden").touch()
        (directory / "dangling").symlink_to("missing")
        with patch.object(g, "sha", side_effect=PermissionError("private-marker")), self.assertRaises(g.ProductError) as caught:
            g.private_inventory(directory)
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["unexpected App object", "unreadable product entry", "unsafe App link"])
        self.assertNotIn("private-marker", str(caught.exception))

    def test_nested_vendor_links_count_once_per_file(self):
        self.build_products()
        dest = self.support_products()
        staged_symbols(self.r / "build/DerivedData" / g.OFFLINE_PACKAGE, self.products)
        for index, path in enumerate((dest / "XCUnit.framework/Versions/A/Resources/Info.plist",
                                      self.products / "Autoupdate.dSYM/Contents/Info.plist")):
            os.link(path, self.r / f"outside-{index}")
        for path in (dest / "Testing.framework/Resources", self.products / "Updater.app.dSYM/Contents/Info.plist"):
            path.unlink()
            path.symlink_to("missing")
        with self.assertRaises(g.ProductError) as caught:
            g.hosted_inventory(self.r)
        rows = caught.exception.summary["issues"]
        for bundle in ("framework", "symbols"):
            for reason in ("external hard link", "unsafe App link"):
                self.assertIn(dict(bundle=bundle, reason=reason, signature="none", verification="unchecked", count=1), rows)
        os.link(dest / "Testing.framework/Versions/A/Resources/Info.plist", self.r / "outside-third")
        with self.assertRaises(g.ProductError) as caught:
            g.hosted_inventory(self.r)
        self.assertIn(dict(bundle="framework", reason="external hard link", signature="none",
                           verification="unchecked", count=2), caught.exception.summary["issues"])

    def test_repeated_inventory_rejects_new_unlisted_objects_and_metadata(self):
        directory = self.base / "inventory"
        directory.mkdir()
        before = g.private_inventory(directory)
        directory.chmod(0o755 if before["mode"] != "0o755" else 0o700)
        os.mkfifo(directory / "new-fifo")
        checks = g.ProductChecks()
        g.check_seal_contents(directory, before, checks)
        with self.assertRaises(g.ProductError) as caught:
            checks.finish()
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["unexpected App object", "sealed inventory metadata changed"])
        directory.rename(directory.with_name("moved"))
        directory.symlink_to("moved")
        checks = g.ProductChecks()
        g.check_seal_contents(directory, before, checks)
        with self.assertRaisesRegex(g.ProductError, "unsafe product path"):
            checks.finish()

    def test_signature_scan_requires_all_known_files_and_never_inspects_unknown(self):
        unknown = self.products / "unknown"
        unknown.write_bytes(macho(6))
        inventory = dict(entries={"Debug/unknown": ["file"], "Debug/missing": ["file"]}, vendor=[])
        def inspect(root, path, **kwargs):
            if path == self.fixed:
                return dict(kind="unsigned")
            raise subprocess.TimeoutExpired("inert", 1)
        with patch.object(g, "inspect_signature", side_effect=inspect) as sign, \
             self.assertRaises(g.ProductError) as caught:
            g.hosted_signatures(self.r, inventory)
        self.assertEqual([call.args[1] for call in sign.call_args_list], [self.fixed, self.r / "resident-pipe-peer"])
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["unexpected product Mach-O", "unreadable product entry", "missing embedded Mach-O",
                               "unexpected arm64 Go signature", "signature inspection error"])
        with self.assertRaisesRegex(ValueError, "cannot skip signatures"):
            g.inspect_products(self.r, inventory, g.ProductChecks(), hosted=True, skip=(self.fixed,))

    def test_hosted_inventory_accumulates_invalid_layout(self):
        widget, _ = self.build_products()
        shutil.rmtree(self.products / "AgentDeckAppTests.xctest")
        (self.products / "AgentDeckSharedTests.xctest/Contents/MacOS/AgentDeckSharedTests").unlink()
        (widget / "Contents/Info.plist").write_bytes(b"broken")
        (self.r / g.APP_PRODUCT / "Contents/Resources/Assets.car").unlink()
        phase, = (self.r / "build/DerivedData/Build/Intermediates.noindex").rglob("Script-*.sh")
        phase.write_text("#!/bin/sh\n# different\n")
        (self.products / "Unknown.appex").symlink_to(g.WIDGET)
        with self.assertRaises(g.ProductError) as caught:
            g.hosted_inventory(self.r)
        issues = {(row["bundle"], row["reason"]) for row in caught.exception.summary["issues"]}
        self.assertTrue({("test", "unexpected product bundle set"), ("test", "missing XCTest executable"),
                         ("widget", "unexpected bundled identity"), ("app", "incomplete App"),
                         ("products", "unexpected generated Embed script"), ("widget", "unsafe product path")} <= issues)

    def test_sparkle_missing_framework_and_changed_entry_type(self):
        self.build_products()
        shutil.rmtree(self.r / g.APP_PRODUCT / g.SPARKLE)
        path = self.products / "Sparkle.framework/Versions/B/Resources/Info.plist"
        path.unlink()
        path.mkdir()
        link = self.products / "Sparkle.framework/Resources"
        link.unlink()
        link.symlink_to("Versions/B/Resources")
        with self.assertRaises(g.ProductError) as caught:
            g.hosted_inventory(self.r)
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["missing physical Sparkle framework", "unexpected Sparkle entry type", "unexpected Sparkle link"])

    def test_embedded_sparkle_rejects_extra_plain_resource(self):
        self.build_products()
        extra = self.r / g.APP_PRODUCT / g.SPARKLE / "Versions/B/Resources/unlisted.plist"
        extra.write_bytes(b"unexpected non-code resource")
        with self.assertRaisesRegex(g.ProductError, "incomplete Sparkle framework or unexpected content"):
            g.hosted_inventory(self.r)

    def test_seal_collects_inventory_and_signature_failures(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        support = self.support_products()
        (support / "XCTest.framework/Versions/A/Resources/Info.plist").write_text("private-marker")
        (app / g.SPARKLE / "Versions/B/Resources/Info.plist").write_text("private-marker")
        (self.products / "private-marker").write_bytes(macho(6))
        self.inner.write_bytes(macho(2))
        bad = [self.products / g.WIDGET / "Contents/MacOS/AgentDeckWidget",
               app / "Contents/PlugIns" / g.WIDGET / "Contents/MacOS/AgentDeckWidget"]
        test = self.products / "AgentDeckSharedTests.xctest/Contents/MacOS/AgentDeckSharedTests"
        for binary in [*bad, test]:
            binary.write_bytes(macho(2))

        def run(argv, **kwargs):
            path = Path(argv[-1])
            display = self.signed + ("Entitlements=private-marker\n" if path == test else "")
            return self.signature_tool(argv, display=display, verify=int(path in bad), **kwargs)

        (self.e / "invocation.exit").write_text("1")
        with patch.object(g, "hosted_seal", side_effect=lambda root, e: g.seal_products(root, e, self.dev)), \
             patch.object(g, "project_hosted_plan", return_value={}), patch.object(g, "hosted_run") as start, \
             patch.object(g.subprocess, "run", side_effect=run), \
             (self.e / "resident-stage.log").open("w") as log, contextlib.redirect_stderr(log), \
             self.assertRaises(ValueError):
            g.hosted_groups(self.r, self.e, self.f, True)
        start.assert_not_called()
        for name in ("sealed-products.json", "signatures.json", "plans.json"):
            self.assertFalse((self.e / name).exists())
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn("private-marker", public.getvalue())
        self.assertNotIn(str(self.base), public.getvalue())
        diagnostics = json.loads(public.getvalue())["diagnostics"]
        self.assertNotIn("signature", diagnostics["resident-stage"])
        self.assertIn("product_issues", diagnostics)
        info = diagnostics["product_issues"]
        self.assertEqual(info["omitted"], 0)
        self.assertEqual(info["total"], 6)
        self.assertCountEqual([row["reason"] for row in info["issues"]], [
            "vendor artifact mismatch", "Sparkle artifact mismatch: resource", "unexpected product Mach-O",
            "signature verification failed", "signature entitlements"])
        self.assertIn(dict(bundle="widget", signature="linker-adhoc", verification="failed",
                           reason="signature verification failed", count=2), info["issues"])
        self.assertIn(dict(bundle="test", signature="linker-adhoc", verification="passed",
                           reason="signature entitlements", count=1), info["issues"])

    def test_issue_summary_is_bounded_and_redacted(self):
        checks = g.ProductChecks()
        for owner in ("A.app", "B.appex", "C.xctest", "D.framework", "E.xpc"):
            for reason in ("vendor artifact mismatch", "unexpected product Mach-O", "external hard link"):
                checks.reject(Path(owner), reason, 3)
        # A reduced public bound must never affect the private rows.
        with patch.object(g, "ISSUE_LIMIT", 12):
            with self.assertRaises(g.ProductError) as caught:
                checks.finish()
            report = caught.exception.summary
            self.assertEqual((len(report["issues"]), report["omitted"]), (15, 0))
            g.dump(self.e / "product-issues.json", report)
            bounded = g.hosted_diagnostics(self.e)["product_issues"]
            self.assertEqual(len(bounded["issues"]), 12)
            self.assertEqual(bounded["omitted"], 9)
        report["issues"][0]["reason"] = "private-marker"
        report["issues"][1]["path"] = "private-marker"
        report["issues"][2]["bundle"] = ["private-marker"]
        g.dump(self.e / "product-issues.json", report)
        public = g.hosted_diagnostics(self.e)["product_issues"]
        self.assertNotIn("private-marker", str(public))
        self.assertEqual((public["total"], public["omitted"]), (45, 6))

    def test_public_capacity_covers_every_valid_issue_key(self):
        import itertools
        keys = itertools.product(g.ISSUE_BUNDLES, g.ISSUE_REASONS, g.ISSUE_SIGNATURES, g.ISSUE_VERIFICATIONS)
        report = g.ProductError({key: 1 for key in keys}).summary
        path = self.e / "product-issues.json"
        g.dump(path, report)
        public = g.public_product_issues(path)
        self.assertEqual(public["omitted"], 0)
        self.assertEqual(len(public["issues"]), report["total"])

    def failed_seal_summary(self, run):
        (self.e / "invocation.exit").write_text("1")
        with patch.object(g, "hosted_seal", side_effect=lambda root, e: g.seal_products(root, e, self.dev)), \
             patch.object(g, "project_hosted_plan", return_value={}), patch.object(g.subprocess, "run", side_effect=run), \
             (self.e / "resident-stage.log").open("w") as log, contextlib.redirect_stderr(log), \
             self.assertRaises(g.ProductError):
            g.hosted_groups(self.r, self.e, self.f, True)
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn(str(self.base), public.getvalue())
        self.assertNotIn("private-marker", public.getvalue())
        summary = json.loads(public.getvalue())["diagnostics"]["product_issues"]
        self.assertEqual(summary, g.load(self.e / "product-issues.json"))
        self.assertEqual(summary["omitted"], 0)
        return summary

    def test_summary_includes_all_fifteen_support_symbols_and_signature_groups(self):
        self.build_products()
        self.native_products()
        staged_symbols(self.r / "build/DerivedData" / g.OFFLINE_PACKAGE, self.products)
        dest = self.support_products()
        paths = [*dest.glob("*.framework/Versions/A/*"), *dest.glob("*.dylib"),
                 *self.products.glob("*.dSYM/Contents/Resources/DWARF/*")]
        binaries = [p for p in paths if p.is_file() and not p.is_symlink() and p.name != "AgentDeckShared"]
        self.assertEqual(len(binaries), 14)
        for path in binaries:
            path.write_bytes(path.read_bytes() + b"changed")
        summary = self.failed_seal_summary(lambda argv, **kw: self.signature_tool(argv, verify=1, **kw))
        self.assertEqual((len(summary["issues"]), summary["total"]), (15, 65))
        for bundle, count in (("test", 3), ("widget", 2)):
            self.assertIn(dict(bundle=bundle, reason="signature verification failed", signature="linker-adhoc",
                               verification="failed", count=count), summary["issues"])
        self.assertIn(dict(bundle="symbols", reason="vendor artifact mismatch", signature="none",
                           verification="unchecked", count=5), summary["issues"])

    def test_widget_flags_survive_many_other_inventory_errors(self):
        widget, _ = self.build_products()
        self.native_products()
        staged_symbols(self.r / "build/DerivedData" / g.OFFLINE_PACKAGE, self.products)
        dest = self.support_products()
        app = self.r / g.APP_PRODUCT
        (dest / "libUnknown.dylib").write_bytes(macho(6))
        (dest / "libXCTestSwiftSupport.dylib").write_bytes(macho(6))
        (app / "Contents/_CodeSignature").mkdir()
        (app / "Contents/_CodeSignature/CodeResources").touch()
        (app / "Contents/Resources/Assets.car").unlink()
        (app / "Contents/Info.plist").write_bytes(plistlib.dumps(dict(CFBundleIdentifier="wrong")))
        (app / "Contents/PkgInfo").symlink_to("private-marker")
        (dest / "XCTest.framework/Versions/A/Resources/extra").write_bytes(macho(6))
        (dest / "Testing.framework/Versions/A/_CodeSignature/CodeResources").write_bytes(b"wrong")
        for item in ("Sparkle", "Resources/Info.plist", "extra"):
            (dest / "Sparkle.framework/Versions/B" / item).write_bytes(macho(6))
        (self.products / "Autoupdate.dSYM/Contents/Resources/DWARF/Autoupdate").write_bytes(macho(10))
        (self.products / "Unknown.xpc").mkdir()
        bad = widget / "Contents/MacOS/AgentDeckWidget"
        def run(argv, **kwargs):
            path = Path(argv[-1])
            display = self.signed.replace("0x20002(adhoc,linker-signed)", "0x2(adhoc)") if path == bad else self.signed
            if path.name == "AgentDeckSharedTests":
                display += "Entitlements=private-marker\n"
            arch = "arm64 x86_64" if path == self.products / "AgentDeckShared.framework/Versions/A/AgentDeckShared" else "arm64"
            return self.signature_tool(argv, display=display, arch=arch, **kwargs)
        rows = self.failed_seal_summary(run)["issues"]
        self.assertGreater(len(rows), 12)
        self.assertIn(dict(bundle="widget", reason="signature flags or special slots", signature="adhoc",
                           verification="passed", count=1), rows)
        self.assertIn(dict(bundle="test", reason="signature entitlements", signature="linker-adhoc",
                           verification="passed", count=1), rows)

    def test_resource_drift_during_and_after_seal(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        assets = app / "Contents/Resources/Assets.car"
        self.inner.write_bytes(macho(2))
        before = g.hosted_inventory(self.r)
        def modify(root, path, **kwargs):
            if path == self.inner:
                assets.write_bytes(b"changed")
            return {"kind": "linker-adhoc"}
        with patch.object(g, "project_hosted_plan", return_value={}), patch.object(g, "inspect_signature", side_effect=modify), \
             self.assertRaisesRegex(ValueError, "product changed during seal"):
            g.seal_products(self.r, self.e, self.dev)
        self.assertNotEqual(before, g.hosted_inventory(self.r))
        self.assertFalse((self.e / "sealed-products.json").exists())
        self.standalone_products()
        (app / "Contents/_CodeSignature").mkdir()
        inventory = g.private_inventory(app, {str(g.SPARKLE / p) for p in g.SPARKLE_BUNDLES | {g.SPARKLE_ALIAS}})
        inventory["vendor"] = g.sparkle_files(self.r, app, inventory)
        with patch.object(g.subprocess, "run", side_effect=self.signature_tool), \
             self.assertRaisesRegex(ValueError, "product signature material"):
            g.check_signatures(self.r, self.e, inventory)

    def test_sealed_resource_and_peer_drift_reported_together(self):
        self.build_products()
        self.inner.write_bytes(macho(2))
        self.fixed.write_bytes(self.inner.read_bytes())
        g.pin_helper(self.r, self.e)
        peer = self.r / "resident-pipe-peer"
        peer.write_bytes(macho(2))
        g.dump(self.e / "peer.json", g.sha(peer))
        (self.products.parent / "native.xctestrun").write_bytes(plistlib.dumps(self.plan))
        with patch.object(g, "root_identity", return_value="fixture"), \
             patch.object(g.subprocess, "run", side_effect=self.signature_tool):
            g.seal_products(self.r, self.e, self.dev)
        self.assertTrue((self.e / "sealed-products.json").is_file())
        self.assertTrue((self.e / "plans.json").is_file())
        self.assertEqual(len(g.load(self.e / "signatures.json")), 3)
        with patch.object(g, "hosted_inputs"), patch.object(g.subprocess, "run", return_value=subprocess.CompletedProcess([], 0)):
            g.hosted_check(self.r, self.e, "before")
            added = self.r / g.APP_PRODUCT / "Contents/Resources/new"
            added.touch()
            with self.assertRaisesRegex(g.ProductError, "sealed product drift"):
                g.hosted_check(self.r, self.e, "added")
            self.assertEqual(g.hosted_diagnostics(self.e)["product_issues"]["total"], 1)
            added.unlink()
            peer.write_bytes(b"changed")
            (self.r / g.APP_PRODUCT / "Contents/Resources/Assets.car").write_bytes(b"changed")
            with self.assertRaisesRegex(ValueError, "sealed product drift"):
                g.hosted_check(self.r, self.e, "after")
        rows = g.hosted_diagnostics(self.e)["product_issues"]["issues"]
        self.assertCountEqual([row["bundle"] for row in rows], ["app", "peer"])

    def test_hosted_recheck_collects_helper_errors(self):
        self.build_products()
        self.inner.chmod(0o700)
        self.fixed.unlink()
        peer = self.r / "resident-pipe-peer"
        peer.touch()
        g.dump(self.e / "peer.json", g.sha(peer))
        g.dump(self.e / "sealed-products.json", g.hosted_inventory(self.r))
        with patch.object(g, "hosted_inputs"), self.assertRaises(g.ProductError) as caught:
            g.hosted_check(self.r, self.e, "invalid")
        self.assertTrue((self.e / "product-issues.json").is_file())
        self.assertEqual(caught.exception.summary, g.load(self.e / "product-issues.json"))
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["embedded Helper mismatch", "fixed Helper drifted", "invalid embedded Helper"])

    def test_bad_native_plan_does_not_hide_inventory_errors(self):
        self.build_products()
        (self.products / "private-marker").write_bytes(macho(2))
        self.inner.write_bytes(macho(2))
        with patch.object(g.subprocess, "run", side_effect=self.signature_tool), \
             (self.e / "resident-stage.log").open("w") as log, contextlib.redirect_stderr(log), \
             self.assertRaises(g.ProductError) as caught:
            g.seal_products(self.r, self.e, self.dev)
        self.assertEqual(g.hosted_diagnostics(self.e)["native xctestrun count"], 0)
        self.assertIn("unexpected product Mach-O", str(caught.exception))
        self.assertIn("invalid native test plan", str(caught.exception))
        self.assertNotIn("private-marker", str(caught.exception))

    def test_failed_helper_pair_still_checks_built_products(self):
        self.build_products()
        self.fixed.unlink()
        self.inner.write_bytes(macho(2))
        (self.products / "extra").write_bytes(macho(6))
        (self.r / g.APP_PRODUCT / "Contents/Resources/Assets.car").unlink()
        with patch.object(g, "hosted_commands", return_value={"developer": str(self.dev)}), \
             patch.object(g, "hosted_stage") as stage, \
             patch.object(g.subprocess, "run", side_effect=self.signature_tool) as tools, \
             self.assertRaises(Exception) as caught:
            g.hosted_seal(self.r, self.e)
        self.assertIsInstance(caught.exception, g.ProductError)
        stage.assert_not_called()
        self.assertEqual({call.args[0][-1] for call in tools.call_args_list}, {str(self.inner)})
        self.assertCountEqual([row["reason"] for row in caught.exception.summary["issues"]],
                              ["fixed Helper drifted", "embedded Helper mismatch", "incomplete App",
                               "unexpected product Mach-O"])

    def test_seal_failure_emits_only_fixed_product_classes(self):
        self.build_products()
        staged_symbols(self.r / "build/DerivedData" / g.OFFLINE_PACKAGE, self.products)
        dest = self.support_products()
        (dest / "libXCTestBundleInject.dylib").write_bytes(macho(6))
        (self.products / "private-marker").write_bytes(macho(1, (0x0100000c,)))
        self.inner.write_bytes(macho(2, (0x0100000c,)))
        (self.e / "invocation.exit").write_text("1")
        with (self.e / "resident-stage.log").open("w") as log, contextlib.redirect_stderr(log), \
             patch.object(g, "hosted_seal", side_effect=lambda root, _: g.hosted_inventory(root)), \
             self.assertRaisesRegex(ValueError, "XCTest support"):
            print("product-class private-marker x86_64 products unlisted 100", file=log)
            print("product-class dylib private-marker app match 100", file=log)
            g.hosted_groups(self.r, self.e, self.f, resident=True)
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn(str(self.base), public.getvalue())
        self.assertNotIn("private-marker", public.getvalue())
        rows = json.loads(public.getvalue())["diagnostics"]["product_classes"]
        for kind, arch, owner, status, n in (("dsym", ["arm64", "x86_64"], "symbols", "match", 5),
                                            ("dylib", ["arm64", "x86_64"], "app", "mismatch", 1),
                                            ("signature", ["none"], "framework", "match", 9),
                                            ("object", ["arm64"], "products", "unlisted", 1),
                                            ("execute", ["arm64"], "helper", "native", 1)):
            self.assertIn(dict(kind=kind, architectures=arch, bundle=owner, vendor=status, count=n), rows)

    def test_standalone_staged_sparkle_must_match(self):
        self.build_products()
        self.standalone_products()
        self.assertEqual(g.check_bundle_tree(self.r), self.r / g.APP_PRODUCT)
        (self.products / "Sparkle.framework/Versions/B/Sparkle").write_bytes(b"wrong")
        with self.assertRaisesRegex(ValueError, "artifact mismatch"):
            g.check_bundle_tree(self.r)

    def test_vendor_binary_and_foreign_bundle_rejected(self):
        self.build_products()
        framework = self.r / g.APP_PRODUCT / g.SPARKLE
        binary = framework / "Versions/B/Updater.app/Contents/MacOS/Updater"
        binary.write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError, "artifact mismatch"):
            g.hosted_inventory(self.r)
        (framework / "Versions/B/Other.app").mkdir()
        with self.assertRaisesRegex(ValueError, "product bundle set"):
            g.hosted_inventory(self.r)

    def test_wrong_alias_and_extra_bundle_in_both_routes(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        for hosted, check in ((True, g.hosted_inventory), (False, g.check_bundle_tree)):
            if not hosted:
                self.standalone_products()
            for framework in (app / g.SPARKLE, self.products / "Sparkle.framework"):
                alias = framework / "Updater.app"
                actual = os.readlink(alias)
                alias.unlink()
                for target in ("Versions/B/Updater.app", "Versions/Current/XPCServices/Installer.xpc", "..", None):
                    with self.subTest(hosted=hosted, target=target, placement=framework.parent.name):
                        if target:
                            alias.symlink_to(target)
                        else:
                            alias.mkdir()
                        with self.assertRaisesRegex(ValueError, "Sparkle link"):
                            check(self.r)
                        if target:
                            alias.unlink()
                        else:
                            alias.rmdir()
                alias.symlink_to(actual)
                extra = framework / "Versions/B/Extra.xpc"
                extra.mkdir()
                with self.assertRaisesRegex(ValueError, "bundle"):
                    check(self.r)
                extra.rmdir()

    def test_missing_vendor_resource_and_redirected_source(self):
        self.build_products()
        source = self.r / "build/DerivedData" / g.OFFLINE_PACKAGE / g.SPARKLE_SLICE
        link = source / "Versions/Current"
        link.unlink()
        link.symlink_to("./B")
        with self.assertRaisesRegex(ValueError, "source links"):
            g.hosted_inventory(self.r)
        link.unlink()
        link.symlink_to("B")
        (self.r / g.APP_PRODUCT / g.SPARKLE / "Versions/B/_CodeSignature/CodeResources").unlink()
        with self.assertRaisesRegex(ValueError, "incomplete Sparkle"):
            g.hosted_inventory(self.r)

    def test_release_and_stripped_layout_through_both_guards(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        framework = app / g.SPARKLE
        self.assertEqual(len(list(framework.rglob("*"))), 150)
        for binary in (self.fixed, self.inner, self.r / "resident-pipe-peer"):
            binary.write_bytes(bytes.fromhex("cffaedfe") + b"inert helper")
        g.pin_helper(self.r, self.e)
        checked = []

        def inspect(argv, **kwargs):
            if argv[0] == "/usr/bin/cmp":
                self.assertEqual(Path(argv[-2]).read_bytes(), Path(argv[-1]).read_bytes())
                return subprocess.CompletedProcess(argv, 0)
            elif "--display" in argv:
                checked.append(Path(argv[-1]))
            return self.signature_tool(argv, **kwargs)

        with patch.object(g.subprocess, "run", side_effect=inspect):
            for stripped in (False, True):
                if stripped:
                    for directory in ("Headers", "PrivateHeaders", "Modules"):
                        (framework / directory).unlink()
                        shutil.rmtree(framework / "Versions/B" / directory)
                inventory = g.hosted_inventory(self.r)
                self.assertIn(str((framework / "Updater.app").relative_to(self.products.parent)), inventory["vendor"])
                self.assertEqual(set(g.hosted_signatures(self.r, inventory)),
                                 {str(g.FIXED_HELPER), str(g.INNER_HELPER), "resident-pipe-peer"})
                self.check_structure(stripped)
            self.standalone_products()
            self.standalone_configuration()
            with patch.object(g, "root_identity", return_value="synthetic"):
                for stripped in (True, False):
                    if not stripped:
                        shutil.rmtree(framework)
                        shutil.copytree(self.products / "Sparkle.framework", framework, symlinks=True)
                    checked.clear()
                    facts = g.app_facts(self.r, self.e, inspect_signature=True)
                    self.assertIn(str(g.SPARKLE / "Updater.app"), facts["app"]["vendor"])
                    self.assertEqual(checked, [app, self.fixed, self.inner])

    def check_structure(self, stripped):
        (self.e / "invocation.exit").write_text("1")
        with (self.e / "cleanup.log").open("w") as log, contextlib.redirect_stderr(log):
            g.sparkle_structure(self.r)
            print("sparkle-structure foreign private=42", file=log)
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn(str(self.base), public.getvalue())
        structure = json.loads(public.getvalue())["diagnostics"]["sparkle_structure"]
        self.assertEqual(set(structure), {"input", "staged", "embedded"})
        self.assertEqual(structure["input"]["links"], 9)
        self.assertEqual(structure["embedded"]["links"], 6 if stripped else 9)
        for counts in structure.values():
            self.assertEqual((counts["alias"], counts["current"], counts["wrong_links"]), (1, 1, 0))
            self.assertEqual((counts["bundles"], counts["binaries"], counts["signatures"]), (3, 5, 4))

    def test_exact_arm64_slice_only(self):
        import struct
        data = b"inert"
        self.fixed.write_bytes(struct.pack(">12I", 0xcafebabe, 2, 7, 0, 48, 1, 0,
                                           0x0100000c, 0, 49, len(data), 0) + b"x" + data)
        self.inner.write_bytes(data)
        self.assertTrue(g.matches_package_file(self.fixed, self.inner))
        self.inner.write_bytes(b"other")
        self.assertFalse(g.matches_package_file(self.fixed, self.inner))

    def test_redacted_failure_categories(self):
        (self.e / "invocation.exit").write_text("65")
        (self.e / "resident-stage.log").write_text("resident XCTest guard: unexpected XCTest bundle private-value\nresident XCTest guard: native xctestrun count=2 expected=1")
        (self.e / "app-build.log").write_text("    Target 'private-value' in project 'AgentDeck'\n"
                                              "RegisterWithLaunchServices /private-value\n")
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn("private-value", public.getvalue())
        diag = json.loads(public.getvalue())["diagnostics"]
        self.assertIn("XCTest bundle", diag["resident-stage"])
        self.assertEqual(diag["other_targets"], 1)
        self.assertEqual(diag["native xctestrun count"], 2)
        self.assertEqual(diag["node_lines"][g.LS_NODE], 1)

    def test_original_product_shape_and_identity(self):
        widget, info = self.build_products()
        original = g.hosted_inventory(self.r)
        self.inner.write_bytes(b"changed")
        self.assertNotEqual(original, g.hosted_inventory(self.r))
        info["AgentDeckAppGroupIdentifier"] = "production"
        (widget / "Contents/Info.plist").write_bytes(plistlib.dumps(info))
        with self.assertRaisesRegex(ValueError, "identity"):
            g.hosted_inventory(self.r)

    def test_no_success_from_empty_summary(self):
        (self.e / "invocation.exit").write_text("0")
        (self.r / "configuration.json").rename(self.r / "fixture.json")
        with self.assertRaisesRegex(ValueError, "missing hosted"):
            g.hosted_summary(self.e)

    def test_unsafe_bundle_and_drift(self):
        with self.assertRaisesRegex(ValueError, "product bundle set"):
            g.hosted_inventory(self.r)
        forbidden = self.products / "Foreign.app"
        forbidden.mkdir()
        with self.assertRaisesRegex(ValueError, "executable bundle"):
            g.private_inventory(self.products, {p.name for p in self.products.iterdir() if p != forbidden})

    def test_build_failure_refuses_seal(self):
        for key, status in (("nested", 0), ("app-build", 65)):
            (self.e / (key + ".exit")).write_text(str(status))
        with patch.object(g, "hosted_inputs", return_value={}), self.assertRaisesRegex(ValueError, "app-build"):
            g.hosted_seal(self.r, self.e)

    def test_cleanup_identical_for_success_and_late_65(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        targets = [app, app / "Contents/PlugIns" / g.WIDGET, self.products / g.WIDGET]
        g.dump(self.e / "binding.json", dict(root="root", fixture="fixture"))
        g.dump(self.e / "nested-locks.json", {})
        (self.e / "app-build.started").write_text(str(app) + "\n")
        (self.e / "app-build.log").write_text("")
        with patch.object(g, "hosted_binding"), patch.object(g, "verify_locks") as locks, \
             patch.object(g, "root_identity", side_effect=lambda x: x.name), patch.object(g, "hosted_leaks"), \
             patch.object(g.subprocess, "run", return_value=g.subprocess.CompletedProcess([], 0)) as tool:
            for status in (0, 65, None):
                tool.reset_mock()
                if status is None:
                    (self.e / "app-build.exit").unlink()
                else:
                    (self.e / "app-build.exit").write_text(str(status))
                g.hosted_clean(self.r, self.e, self.f)
                locks.assert_called_with(self.r, self.e)
                self.assertEqual([c.args[0] for c in tool.call_args_list],
                                 [[str(g.LS_TOOL), "-u", str(path)] for path in targets])
                if status is not None:
                    self.assertEqual((self.e / "app-build.exit").read_text(), str(status))

    def test_only_bound_fixture_is_in_cleanup_scope(self):
        self.build_products()
        (self.e / "app-build.started").write_text(str(self.r / g.APP_PRODUCT))
        (self.e / "app-build.log").write_text("")
        (self.e / "fixtures.exit").write_text("0")
        with patch.object(g.subprocess, "run", return_value=g.subprocess.CompletedProcess([], 0)) as tool:
            g.hosted_unregister(self.r, self.e, self.f)
            self.assertEqual(tool.call_count, 4)
            self.assertEqual(tool.call_args.args[0], [str(g.LS_TOOL), "-u", str(self.f / "AgentDeck.app")])
            tool.reset_mock()
            (self.e / "fixture-go.log").write_text("wrong receipt")
            with self.assertRaises(ValueError):
                g.hosted_unregister(self.r, self.e, self.f)
            self.assertEqual(tool.call_count, 3)

    def test_wrong_sealed_inode_refused(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        (self.e / "app-build.started").write_text(str(app))
        (self.e / "app-build.log").write_text("")
        sealed = g.hosted_inventory(self.r)
        sealed["entries"]["Debug/AgentDeck.app"][2] += 1
        g.dump(self.e / "sealed-products.json", sealed)
        with patch.object(g.subprocess, "run", return_value=g.subprocess.CompletedProcess([], 0)) as tool:
            with self.assertRaises(ValueError):
                g.hosted_unregister(self.r, self.e, self.f)
            self.assertNotIn(str(app), [call.args[0][-1] for call in tool.call_args_list])

    def test_no_marker_no_unregister(self):
        self.build_products()
        g.hosted_unregister(self.r, self.e, self.f)

    def test_foreign_widget_never_targeted(self):
        self.build_products()
        app = self.r / g.APP_PRODUCT
        (self.e / "app-build.started").write_text(str(app))
        (self.e / "app-build.log").write_text("")
        (self.products / g.WIDGET / "Contents/Info.plist").write_bytes(b"wrong identity")
        (app / "Contents/PlugIns/Foreign.appex").mkdir()
        with patch.object(g.subprocess, "run", return_value=g.subprocess.CompletedProcess([], 0)) as tool:
            with self.assertRaisesRegex(ValueError, "unverified native product"):
                g.hosted_unregister(self.r, self.e, self.f)
            self.assertEqual([c.args[0][-1] for c in tool.call_args_list],
                             [str(app), str(app / "Contents/PlugIns" / g.WIDGET)])

    def test_partial_cleanup_manifest_before_app_exists(self):
        app = self.r / g.APP_PRODUCT
        app.rename(self.base / "unused")
        description = self.r / "build/DerivedData/build.xcbuilddata"
        description.mkdir()
        manifest = description / "manifest.json"
        log = f"Build description path: {description}\n"
        (self.e / "app-build.started").write_text(str(app))
        (self.e / "app-build.exit").write_text("65")
        (self.e / "app-build.log").write_text(log)
        g.dump(manifest, {"commands": {"register": {"description": f"{g.LS_NODE} {app}"}}})
        with patch.object(g.subprocess, "run") as tool:
            g.hosted_unregister(self.r, self.e, self.f)
            tool.assert_not_called()
        self.assertEqual(g.load(self.e / "cleanup-products.json"), {"checked": {}, "rejected": []})
        with self.assertRaises(FileNotFoundError):
            g.registration_manifest(self.r, log)
        g.dump(manifest, {"commands": {"register": {"description": f"{g.LS_NODE} {self.base}/Other.app"}}})
        with self.assertRaisesRegex(ValueError, "unverified native product"):
            g.hosted_unregister(self.r, self.e, self.f)
        self.assertEqual(g.load(self.e / "cleanup-products.json")["rejected"], ["nodes"])

    def test_node_scope_and_partial_build(self):
        app = self.r / g.APP_PRODUCT
        plans = {g.LS_NODE: [app], g.POLICY_NODE: [app, self.products / g.WIDGET]}
        with patch.object(g, "registration_manifest", side_effect=lambda root, log, name, *, complete: plans[name]):
            log = "Build description path: inert\n" + "".join(
                f"{key} {path} (in target 'fake')\n" for key, paths in plans.items() for path in paths)
            self.assertEqual(g.hosted_nodes(self.r, self.e, "app-build", log),
                             {g.LS_NODE: 1, g.POLICY_NODE: 2})
            partial = log.split(g.POLICY_NODE)[0]
            g.hosted_nodes(self.r, self.e, "app-build", partial, complete=False)
            with self.assertRaises(ValueError):
                g.hosted_nodes(self.r, self.e, "app-build", partial)
            for key in plans:
                with self.assertRaises(ValueError):
                    g.hosted_nodes(self.r, self.e, "app-build", f"{key} {self.products}/Unknown.app\n")
                for phase in g.PHASES:
                    with self.assertRaises(ValueError):
                        g.hosted_nodes(self.r, self.e, phase, f"{key} {app}\n")

    def test_indented_policy_node_during_test_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "unexpected registration or policy"):
            g.hosted_nodes(self.r, self.e, "ordinary", f"    {g.POLICY_NODE} {self.r / g.APP_PRODUCT}\n")

    def test_build_test_nodes_require_proven_noop(self):
        tests = [self.products / (name + ".xctest") for name in (g.SHARED, g.WIDGET_TESTS)]
        tests.append(self.r / g.APP_PRODUCT / "Contents/PlugIns/AgentDeckAppTests.xctest")
        (self.e / "app-build.argv").write_bytes(b"DisableExecutionPolicyExceptionRegistration=YES\0xcodebuild\0")
        log = "".join(f"{g.POLICY_NODE} {path} (in target '{path.stem}' from project 'AgentDeck')\n" for path in tests)
        notes = [f"note: {g.POLICY_SKIPPED} (in target '{path.stem}' from project 'AgentDeck')\n" for path in tests]
        with patch.object(g, "registration_manifest", side_effect=lambda r, l, n, **kw: tests if n == g.POLICY_NODE else []):
            for invalid in ([], notes[:-1], notes[1:] + notes[1:2]):
                with self.assertRaisesRegex(ValueError, "policy skip"):
                    g.hosted_nodes(self.r, self.e, "app-build", log + "".join(invalid))
            full = log + "".join(notes)
            self.assertEqual(g.hosted_nodes(self.r, self.e, "app-build", full)[g.POLICY_NODE], 3)
            with self.assertRaisesRegex(ValueError, "unexpected build node"):
                g.hosted_nodes(self.r, self.e, "app-build", full + f"{g.POLICY_NODE} {self.products}/Other.xctest\n")
            (self.e / "app-build.argv").write_bytes(b"xcodebuild\0")
            with self.assertRaisesRegex(ValueError, "policy skip"):
                g.hosted_nodes(self.r, self.e, "app-build", full)
        builder = Path(__file__).with_name("build-macos-app.sh").read_text()
        self.assertEqual(builder.count("DisableExecutionPolicyExceptionRegistration=YES"), 1)
        # Hosted build-for-testing must not nest sandbox-exec around xcodebuild,
        # because SwiftPM's manifest loader runs its own inner sandbox-exec.
        self.assertIn('xcode_runner=("${isolated[@]}" DisableExecutionPolicyExceptionRegistration=YES "$developer/usr/bin/xcodebuild")', builder)

    def test_hosted_prepare_freezes_source_and_policies_while_keeping_helper_build_writable(self):
        root = self.prepared_profiles(g.SUITE, hosted=True)
        config = root / "source" / g.MAC / "Config/AgentDeck.xcconfig"
        config.parent.mkdir(parents=True)
        config.write_text("AGENTDECK_DEVELOPMENT_TEAM = N2FZ2FNRTU")
        workspace = root / "source" / g.PROJECT / "project.xcworkspace"
        pin = workspace / "xcshareddata/swiftpm/Package.resolved"
        pin.parent.mkdir(parents=True)
        pin.write_text('{"pins": []}\n')
        pin.chmod(0o600)
        script = root / "source/scripts/helper.sh"
        script.parent.mkdir(parents=True)
        script.write_text("#!/bin/sh\n")
        script.chmod(0o700)
        developer = Path("/Applications/Xcode.app/Contents/Developer")
        with patch.object(g, "hosted_context"), patch.object(g, "prepare"), \
             patch.object(g, "canonical", side_effect=lambda p: p), patch.object(g, "root_identity", side_effect=str):
            g.hosted_prepare(self.r / "source", root, self.e, developer, self.f)
        # Private source (outside apps/macos/build), configuration and all policies are read-only.
        self.assertEqual(script.stat().st_mode & 0o777, 0o500)
        self.assertEqual(pin.stat().st_mode & 0o777, 0o400)
        self.assertEqual((root / "configuration.json").stat().st_mode & 0o222, 0)
        for name in g.HOSTED_PROFILES:
            self.assertEqual((root / f"{name}.sb").stat().st_mode & 0o222, 0)
        with self.assertRaises(PermissionError):
            (workspace / "xcuserdata").mkdir()
        with self.assertRaises(PermissionError):
            pin.write_text("rewritten")
        # Excluded apps/macos/build and DerivedData remain writable for locks, Go helper, and Xcode outputs.
        helper_dir = root / g.FIXED_HELPER.parent
        self.assertEqual(helper_dir.stat().st_mode & 0o777, 0o700)
        (helper_dir / ".agentdeck-worktree.lock").write_text("lock")
        derived = root / "build/DerivedData/SourcePackages/marker"
        derived.parent.mkdir(parents=True)
        derived.write_text("ok")

    def test_nested_ready_freezes_hosted_goroot_and_rejects_writable_source(self):
        root = self.prepared_profiles(g.SUITE, hosted=True)
        config = root / "source" / g.MAC / "Config/AgentDeck.xcconfig"
        config.parent.mkdir(parents=True)
        config.write_text("AGENTDECK_DEVELOPMENT_TEAM = N2FZ2FNRTU")
        (root / "source/vendor").mkdir()
        for name in ("go.mod", "go.sum", "vendor/inert"):
            (root / "source" / name).touch()
        (root / "goroot/bin").mkdir(parents=True)
        go_bin = root / "goroot/bin/go"
        go_bin.write_bytes(b"inert")
        go_bin.chmod(0o700)
        developer = Path("/Applications/Xcode.app/Contents/Developer")
        with patch.object(g, "hosted_context"), patch.object(g, "prepare"), \
             patch.object(g, "canonical", side_effect=lambda p: p), patch.object(g, "root_identity", side_effect=str):
            g.hosted_prepare(self.r / "source", root, self.e, developer, self.f)
        cfg = g.load(root / "configuration.json")
        # Prepare a complete valid nested_ready environment, then toggle only source writability.
        with patch.object(g, "root_identity", return_value=cfg["root_id"]), \
             patch.object(g, "sandbox_rules", side_effect=lambda r, d, n, f: (r / f"{n}.sb").read_text()), \
             patch.object(Path, "cwd", return_value=root / "source"), \
             patch.dict(os.environ, {"DEVELOPER_DIR": cfg["developer"]}), \
             patch.object(g, "verify_locks"):
            (root / "source").chmod(0o700)
            (root / "source/go.mod").chmod(0o600)
            with self.assertRaisesRegex(ValueError, "readonly private input violated"):
                g.nested_ready(root, self.e)
            (root / "source/go.mod").chmod(0o400)
            (root / "source").chmod(0o500)
            g.nested_ready(root, self.e)
        self.assertEqual(go_bin.stat().st_mode & 0o777, 0o500)
        self.assertEqual((root / "goroot").stat().st_mode & 0o222, 0)
        self.assertTrue((self.e / "private-inputs.before.json").is_file())

    def test_hosted_inputs_requires_readonly_and_records_redacted_drift(self):
        root = self.prepared_profiles(g.SUITE, hosted=True)
        (root / "goroot/bin").mkdir(parents=True)
        (root / "goroot/bin/go").write_bytes(b"inert")
        (root / "source/vendor").mkdir()
        workspace = root / "source" / g.PROJECT / "project.xcworkspace"
        workspace.mkdir(parents=True)
        for name in ("go.mod", "go.sum", "vendor/inert"):
            (root / "source" / name).touch()
        g.freeze_tree(root / "source", excluded=g.FIXED_HELPER.parent.relative_to("source"))
        g.freeze_tree(root / "goroot")
        g.freeze_file(root / "configuration.json")
        for name in g.HOSTED_PROFILES:
            g.freeze_file(root / f"{name}.sb")
        before, before_files = g.private_inputs(root)
        g.dump(self.e / "private-inputs.before.json", before)
        g.dump(self.e / "private-source.before.json", before_files)
        g.dump(self.e / "source.json", {"tracked": ["0o644", "a" * 64]})
        cfg = {"repo": str(self.r / "source")}
        with patch.object(g, "hosted_binding", return_value=cfg), patch.object(g, "verify_locks"), \
             patch.object(g, "source_files", return_value={"tracked": ["0o644", "a" * 64]}):
            g.hosted_inputs(root, self.e)
            # Negative case isolated to readonly check: before/after match if writable, so only readonly rejects.
            (root / "routing-run.sb").chmod(0o600)
            with self.assertRaisesRegex(ValueError, "readonly private input violated"):
                g.hosted_inputs(root, self.e)
            g.freeze_file(root / "routing-run.sb")
            # Simulate a process restoring write bits and creating Xcode user workspace state.
            g.make_writable(root / "source")
            userdata = workspace / "xcuserdata/secret-user.xcuserdatad/UserInterfaceState.xcuserstate"
            userdata.parent.mkdir(parents=True)
            userdata.write_text("state")
            g.freeze_tree(root / "source", excluded=g.FIXED_HELPER.parent.relative_to("source"))
            with self.assertRaisesRegex(ValueError, "private input or toolchain changed"):
                g.hosted_inputs(root, self.e)
        (self.e / "invocation.exit").write_text("1")
        (self.e / "resident-stage.log").write_text("resident XCTest guard: private input or toolchain changed\n")
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn("secret-user", public.getvalue())
        self.assertNotIn("UserInterfaceState", public.getvalue())
        diag = json.loads(public.getvalue())["diagnostics"]
        self.assertIn("private input or toolchain changed", diag["resident-stage"])
        self.assertNotIn("private input link leaves its tree", diag["resident-stage"])
        self.assertEqual(diag["input_drift"]["keys"], ["source"])
        self.assertEqual(diag["input_drift"]["source_changes"],
                         [{"area": "xcodeproj-workspace-userdata", "change": "added", "count": 3}])

    def test_hosted_diagnostics_distinguishes_fingerprint_drift_from_escaping_symlink(self):
        (self.e / "invocation.exit").write_text("1")
        (self.e / "resident-stage.log").write_text("resident XCTest guard: private input link leaves its tree: secret/link\n")
        public = io.StringIO()
        with contextlib.redirect_stdout(public):
            g.hosted_summary(self.e)
        self.assertNotIn("secret/link", public.getvalue())
        diag = json.loads(public.getvalue())["diagnostics"]
        self.assertIn("private input link leaves its tree", diag["resident-stage"])
        self.assertNotIn("private input or toolchain changed", diag["resident-stage"])
        self.assertNotIn("input_drift", diag)

    def test_hosted_prepare_wrapper_preserves_fixed_readonly_category(self):
        for index, (raw, expected) in enumerate((
            ("readonly private input violated", "readonly private input violated"),
            ("unsafe readonly file", "readonly private input violated"),
            ("unsafe readonly root", "readonly private input violated"),
            ("secret /private/path failure", "hosted project preparation failed"),
        )):
            ev = self.base / f"prep-ev-{index}"
            ev.mkdir()
            with self.subTest(raw=raw):
                with patch.object(g, "hosted_prepare", side_effect=ValueError(raw)), \
                     self.assertRaises(ValueError) as caught:
                    g.hosted_action("hosted-prepare", self.r / "source", self.r, ev, self.dev, self.f)
                self.assertEqual(str(caught.exception), expected)
                self.assertIn(raw, (ev / "prepare-error.log").read_text())
                (ev / "prepare.log").write_text(f"resident XCTest guard: {caught.exception}\n")
                (ev / "invocation.exit").write_text("1")
                public = io.StringIO()
                with contextlib.redirect_stdout(public):
                    g.hosted_summary(ev)
                self.assertNotIn("/private/path", public.getvalue())
                prep_diag = json.loads(public.getvalue())["diagnostics"]["prepare"]
                if expected == "readonly private input violated":
                    self.assertIn("readonly private input", prep_diag)
                    self.assertNotIn("hosted project preparation failed", prep_diag)
                else:
                    self.assertIn("hosted project preparation failed", prep_diag)
                    self.assertNotIn("readonly private input", prep_diag)

    def test_standalone_cleanup_does_not_thaw_while_hosted_cleanup_thaws_safely(self):
        standalone_root = self.base / "agentdeck-macos-xctest.cleanup-standalone"
        (standalone_root / "nested").mkdir(parents=True)
        (standalone_root / "nested/file").write_text("writable")
        with patch.object(g, "root_identity", return_value="standalone-id"), \
             patch.object(g, "make_writable", side_effect=AssertionError("standalone cleanup must not thaw")):
            g.main(["cleanup", str(standalone_root), "standalone-id"])
        self.assertFalse(standalone_root.exists())

        victim_root = self.base / "agentdeck-macos-xctest.cleanup-ro"
        external = self.base / "external-readonly"
        external.mkdir(mode=0o700)
        external_file = external / "keep"
        external_file.write_text("stay")
        external.chmod(0o500)
        (victim_root / "source/nested").mkdir(parents=True)
        (victim_root / "source/nested/file").write_text("frozen")
        (victim_root / "source/escape").symlink_to(external)
        g.freeze_tree(victim_root / "source")
        with patch.object(g, "root_identity", return_value="wrong-id"):
            with self.assertRaisesRegex(ValueError, "refusing cleanup"):
                g.main(["hosted-cleanup", str(victim_root), "expected-id"])
        self.assertEqual((victim_root / "source").stat().st_mode & 0o222, 0)
        with patch.object(g, "root_identity", return_value="expected-id"):
            g.main(["hosted-cleanup", str(victim_root), "expected-id"])
        self.assertFalse(victim_root.exists())
        self.assertEqual(external.stat().st_mode & 0o777, 0o500)
        self.assertIn('hosted_guard hosted-cleanup "$root" "$root_id"',
                      Path(__file__).with_name("test-macos-app.sh").read_text())
        self.assertIn('"$guard" cleanup "$root" "$root_id"',
                      Path(__file__).with_name("test-resident-xcode.sh").read_text())

    def test_inheritance_missing_or_mismatch(self):
        g.inheritance_check(self.r, self.e)
        with self.assertRaises(FileNotFoundError):
            g.inheritance_check(self.r, self.e, after=True)
        (self.r / g.HANDSHAKE).write_text("stale\n")
        with self.assertRaises(ValueError):
            g.inheritance_check(self.r, self.e, after=True)
        with self.assertRaises(ValueError):
            g.inheritance_check(self.r, self.e)
        (self.r / g.INHERITANCE_CANARY).chmod(0o644)
        with self.assertRaises(ValueError):
            g.inheritance_identity(self.r)

    def test_no_in_process_proof_no_ordinary(self):
        self.prove = False
        with self.assertRaises(FileNotFoundError):
            self.simulate()
        self.assertNotIn("ordinary", self.calls)

    def test_single_profile_contains_embedded_limits(self):
        with patch.object(g, "mac_temporary", return_value=self.base / "scratch"), \
             patch.object(g.pwd, "getpwuid", return_value=type("User", (), {"pw_dir": str(self.base / "home")})):
            profile = g.sandbox_rules(self.r, self.dev, "test-run", [self.inner, self.r / "resident-pipe-peer"])
        self.assertIn("(deny network*)", profile)
        self.assertIn(f"(deny file-write* (require-not (require-any {g.subpath(self.r)})))", profile)
        self.assertIn(f"(deny file-read-data {g.literals(self.r / g.INHERITANCE_CANARY)} (with errno 1))", profile)
        self.assertIn(g.literals(self.inner, self.r / "resident-pipe-peer"), profile)
        self.assertIn("lsregister", profile)

    def test_shell_selector_and_swift_inheritance_order(self):
        script = Path(__file__).with_name("test-macos-app.sh").read_text()
        self.assertEqual([line.strip().split()[0] for line in script.splitlines() if "-skip-testing:" in line],
                         ["-skip-testing:" + g.SUITE])
        self.assertLess(script.index("Hosted desktop requires"), script.index("if xcodebuild -version"))
        self.assertIn("AGENTDECK_HOSTED_DESKTOP:-} != github-hosted", script)
        source = (Path(__file__).resolve().parent.parent / g.TEST_SOURCE).read_text()
        self.assertNotIn('"/usr/bin/sandbox-exec"', source)
        init = source.split("private struct ResidentXCTestFixture", 1)[1].split("static func checkedRoot", 1)[0]
        self.assertIn("try Self.requireInheritedSandbox(root)", init)
        self.assertIn("descriptor == -1 && errno == EPERM", source)
        self.assertEqual(len(g.test_names(Path(__file__).resolve().parent.parent)), 16)

    def test_fixture_registration_skip_is_not_a_pass(self):
        (self.e / "fixture-go.log").write_text("--- SKIP: TestNativeOwnershipFixture (0.00s)")
        with self.assertRaisesRegex(ValueError, "registration"):
            self.simulate()
        self.assertNotIn("ordinary", self.calls)

    def test_wrong_cleanup_root_refused(self):
        g.dump(self.e / "binding.json", dict(root="root", fixture="other"))
        with patch.object(g, "hosted_binding", return_value={}), patch.object(g, "root_identity", return_value="root"):
            with self.assertRaisesRegex(ValueError, "cleanup roots"):
                g.hosted_clean(self.r, self.e, self.f)

    def test_replay_copy_in_log_is_rejected(self):
        def simulate_copy(stage):
            if stage == "ordinary-after":
                (self.e / "ordinary.log").write_text("Copy App/Contents/Frameworks/shared src")
        with patch.object(self, "calls", wraps=self.calls) as calls:
            calls.append.side_effect = simulate_copy
            with self.assertRaisesRegex(ValueError, "product work"):
                self.simulate()


if __name__ == "__main__":
    unittest.main(verbosity=2)
