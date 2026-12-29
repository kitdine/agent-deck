"""Inert hosted-XCTest orchestration tests. No helper, Apple tool or service."""
import contextlib
import copy
import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("guard", Path(__file__).with_name("resident-xcode-harness.py"))
g = importlib.util.module_from_spec(spec)
spec.loader.exec_module(g)


def result(target, suite, names):
    return {"name": target, "children": [{"name": suite, "children": [
        {"name": name + "()", "nodeType": "Test Case", "result": "Passed"} for name in names]}]}


class HostedTests(unittest.TestCase):
    def setUp(self):
        block = patch.object(g.subprocess, "Popen", side_effect=AssertionError("no process allowed"))
        block.start()
        self.addCleanup(block.stop)
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name).resolve()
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
        source.write_text("".join("    func " + n + "() {}\n" for n in self.names))
        self.cases = {
            "resident": [result(g.SHARED, "ResidentHelperSessionTests", self.names)],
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
        with patch.object(g, "root_identity", return_value="private"):
            for override in (dict(SkipTestIdentifiers=["x"]), dict(OnlyTestIdentifiers=["x"]),
                             dict(TestHostPath=str(self.r / g.APP_PRODUCT)),
                             dict(DependentProductPaths=[str(self.r / g.APP_PRODUCT)]),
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

    def standalone_signatures(self, display, rc=0, verify=0):
        app = self.r / g.APP_PRODUCT
        self.inner.write_bytes(bytes.fromhex("cffaedfe"))
        inventory = {"entries": {str(self.inner.relative_to(app)): ["file"]}}

        def run(command, **kwargs):
            if "--display" in command:
                return g.subprocess.CompletedProcess(command, rc, display)
            if "-archs" in command:
                self.assertNotEqual(command[-1], str(app))
                return g.subprocess.CompletedProcess(command, 0, "arm64\n")
            self.assertEqual(command[-3:-1], ["--verify", "--strict"])
            return g.subprocess.CompletedProcess(command, verify)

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
              "Signature=adhoc\nTeamIdentifier=not set\n")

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
            if output:
                output.write(json.dumps({"testNodes": self.cases[name.removesuffix("-parse")]}).encode())
                return
            self.calls.append(name)
            self.assertEqual(argv[-1], "test-without-building")
            self.assertNotIn("build", argv)
            self.assertNotIn("-scheme", argv)
            self.assertEqual(argv[argv.index("-xctestrun")+1], str(projected if name == "resident" else original))
            if name == "resident":
                self.assertIn("-only-testing:" + g.SUITE, argv)
                if self.prove:
                    (self.r / g.HANDSHAKE).write_text(g.inheritance_identity(self.r) + "\n" + g.sha(self.inner) + "\n")
                self.assertEqual(env["TEST_RUNNER_AGENTDECK_RESIDENT_XCTEST_ROOT"], str(self.r))
                self.assertNotIn("AGENTDECK_NATIVE_FIXTURE_ROOT", env)
            elif name == "ordinary":
                self.assertIn("-skip-testing:" + g.SUITE, argv)
                self.assertEqual(env["TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT"], str(self.f))
            else:
                self.assertEqual(env["TEST_RUNNER_AGENTDECK_SETTINGS_RESTART_PHASE"], name[-1])
                self.assertEqual(env["HOME"], str(self.f / "restart"))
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

    def test_one_seal_four_passes_one_final(self):
        self.simulate()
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
            g.dump(self.e / (phase + "-passed.json"), dict(passed=16, skipped=0, result_sha="e" * 64))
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
        self.assertEqual(len(json.loads(public.getvalue())["stages"]), 17)
        g.dump(self.e / "cleanup-products.json", dict(checked={}, rejected=[]))
        with self.assertRaisesRegex(ValueError, "missing hosted cleanup"):
            g.hosted_summary(self.e)
        g.dump(self.e / "cleanup-products.json", cleanup)
        (self.e / "restart2-parse.exit").unlink()
        with self.assertRaisesRegex(ValueError, "missing hosted"):
            g.hosted_summary(self.e)

    def build_products(self):
        import plistlib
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
        phase = self.r / "build/DerivedData/Build/Intermediates.noindex/AgentDeck.build/Debug/AgentDeck.build/Script-A60000000000000000000005.sh"
        phase.parent.mkdir(parents=True)
        phase.write_text("#!/bin/sh\n" + g.EMBED_SCRIPT + "\n")
        return widget, info

    def test_original_product_shape_and_identity(self):
        import plistlib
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
