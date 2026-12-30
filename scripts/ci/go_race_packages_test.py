from collections import Counter
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest import mock

import go_race_packages as race


def case(package, test=None, action="run"):
    event = {"Package": package, "Action": action}
    if test is not None:
        event["Test"] = test
    return event


def batch(package, *tests, filtered=True):
    return {"package": package, "tests": list(tests), "filtered": filtered}


class GoRacePackagesTest(unittest.TestCase):
    def test_each_test_is_assigned_once_for_both_shard_counts(self):
        names = ["cmd/agentdeck", "cmd/agentdeck-perf", "internal/activity", "internal/backup",
                 "internal/desktop", "internal/doctor", "internal/extension", "internal/installation",
                 "internal/platform", "internal/provider", "internal/quota", "internal/scanruntime",
                 "internal/session", "internal/sessionorigin", "internal/store", "internal/telemetry",
                 "internal/usage", "internal/watch", "tools/genprices"]
        tests = {race.PACKAGE_PREFIX + pkg: [f"Test{i}" for i in range(64)] for pkg in names}
        added = race.PACKAGE_PREFIX + "internal/usage"
        tests[added].extend(["ExampleReport", "FuzzLedger"])
        for count, linux_ci, store_batches in ((6, False, 3), (8, True, 4)):
            with self.subTest(count=count):
                shards, weights = race.make_shards(tests, count, linux_ci=linux_ci)
                self.assertEqual(len(shards), count)
                self.assertTrue(all(shards))
                self.assertEqual(Counter((b["package"], name) for shard in shards for b in shard for name in b["tests"]),
                                 Counter((p, name) for p, test_names in tests.items() for name in test_names))
                for shard in shards:
                    self.assertEqual(len(shard), len({b["package"] for b in shard}))
                self.assertEqual(
                    race.make_shards(dict(reversed(list(tests.items()))), count, linux_ci=linux_ci),
                    (shards, weights),
                )
                self.assertLessEqual(max(b["estimated_seconds"] for shard in shards for b in shard), 1200)
                for suffix in ("cmd/agentdeck", "internal/usage", "internal/quota", "internal/backup",
                               "internal/scanruntime"):
                    slices = [b for shard in shards for b in shard if b["package"] == race.PACKAGE_PREFIX + suffix]
                    self.assertGreater(len(slices), 1, suffix)
                    self.assertTrue(all(b["filtered"] for b in slices))
                store = [b for shard in shards for b in shard if b["package"].endswith("/internal/store")]
                self.assertEqual(len(store), store_batches)
                self.assertTrue(all(b["filtered"] for b in store))
                self.assertLess(max(weights) - min(weights), 800)

    def test_platform_package_weights_select_different_batch_counts(self):
        quota = race.PACKAGE_PREFIX + "internal/quota"
        tests = {quota: [f"Test{i}" for i in range(60)],
                 **{f"other/package{i}": ["TestOnly"] for i in range(8)}}
        for linux_ci, expected_count, expected_weight in ((True, 6, 3400), (False, 4, 2750)):
            with self.subTest(linux_ci=linux_ci):
                shards, _ = race.make_shards(tests, 8, linux_ci=linux_ci, workers=2)
                batches = [b for shard in shards for b in shard if b["package"] == quota]
                self.assertEqual(len(batches), expected_count)
                self.assertAlmostEqual(sum(b["estimated_seconds"] for b in batches), expected_weight)
                self.assertCountEqual([name for b in batches for name in b["tests"]], tests[quota])

    def test_macos_release_plan_respects_budget_and_spreads_long_cases(self):
        scan = race.PACKAGE_PREFIX + "internal/scanruntime"
        known = {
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
        }
        tests = {scan: [*known, *(f"TestScan{i}" for i in range(288))]}
        shards, _ = race.make_shards(tests, 6, workers=2)
        self.assertEqual(len(shards), 6)
        self.assertTrue(all(len(shard) == 1 for shard in shards))
        batches = [shard[0] for shard in shards]
        self.assertCountEqual([name for b in batches for name in b["tests"]], tests[scan])
        self.assertAlmostEqual(sum(b["estimated_seconds"] for b in batches), 5800)
        for b in batches:
            self.assertLessEqual(b["estimated_seconds"], 1200)
            selected = set(b["tests"]).intersection(known)
            self.assertAlmostEqual(
                b["estimated_seconds"], sum(known[name] for name in selected)
                + (len(b["tests"]) - len(selected)) * (5800 - sum(known.values())) / 288,
            )
        # More cases than shards: the longest stays alone and the rest even out.
        placed = sorted(sorted(set(b["tests"]).intersection(known), key=known.get) for b in batches)
        self.assertIn(["TestServingWithdrawsAReplacedContainer"], placed)
        self.assertLessEqual(max(sum(known[name] for name in names) for names in placed), 430)
        with mock.patch.dict(race.PACKAGE_WEIGHTS, {"internal/scanruntime": 6001}):
            with self.assertRaisesRegex(ValueError, "cannot plan .* within 1200s per race batch"):
                race.make_shards(tests, 5, workers=2)
            expanded, _ = race.make_shards(tests, 6, workers=2)
            self.assertCountEqual([name for shard in expanded for b in shard for name in b["tests"]], tests[scan])

    def test_linux_long_cases_are_separated_and_their_cost_is_counted_once(self):
        scan, quota = (race.PACKAGE_PREFIX + suffix for suffix in ("internal/scanruntime", "internal/quota"))
        scan_long = [
            "TestDatabaseCallsAreCancelable", "TestDatabaseEmptyCandidateNeedsItsContainer",
            "TestDatabaseSliceYieldsToWhatWaits", "TestRoundsBackfillRequestFactsOnce",
            "TestServingProvesContainersBeforePublishing", "TestServingWithdrawsAReplacedContainer",
            "TestSourcePathChangesAgreeAcrossScans", "TestUnlistedDirectoryBesideSourceOfItsName",
        ]
        quota_long = ["TestSampleClaudeAccountWriteGate", "TestSampleClaudeEndpointSourceSelection",
                      "TestClaudeScheduleExpiredRetainedWindowsStopFastRetries",
                      "TestSampleClaudePrunedResetReachesFinish", "TestQuotaDeliveryRefusesRebind",
                      "TestAntigravitySuspendedBaseline", "TestQuotaRetentionProjection"]
        tests = {
            scan: scan_long + [f"TestScan{i}" for i in range(275)],
            quota: quota_long + [f"TestQuota{i}" for i in range(420)],
        }
        shards, _ = race.make_shards(tests, 8, linux_ci=True, workers=2)
        for package, long_cases, total, count in ((scan, scan_long, 5900, 8), (quota, quota_long, 3400, 7)):
            with self.subTest(package=package):
                batches = [b for shard in shards for b in shard if b["package"] == package]
                self.assertEqual(len(batches), count)
                self.assertCountEqual([name for b in batches for name in b["tests"]], tests[package])
                for b in batches:
                    self.assertLessEqual(b["estimated_seconds"], 1200)
                    self.assertLessEqual(len(set(b["tests"]).intersection(long_cases)), 1,
                                         f"long cases share a batch: {set(b['tests']).intersection(long_cases)}")
                self.assertAlmostEqual(sum(b["estimated_seconds"] for b in batches), total)
        gate, = [b for shard in shards for b in shard if quota_long[0] in b["tests"]]
        self.assertEqual(gate["estimated_seconds"], 1050)
        self.assertEqual(gate["tests"], quota_long[:1])

    def test_linux_upgrade_case_uses_measured_slow_runner_weight(self):
        package = race.PACKAGE_PREFIX + "cmd/agentdeck"
        upgrade = "TestOnlyWritingCommandsUpgradeOldState"
        tests = {package: [upgrade, *(f"TestCLI{i}" for i in range(500))]}
        shards, _ = race.make_shards(tests, 8, linux_ci=True, workers=2)
        selected, = [b for shard in shards for b in shard if upgrade in b["tests"]]
        self.assertEqual(selected["tests"], [upgrade])
        self.assertEqual(selected["estimated_seconds"], 910)

    def test_batch_budget_forces_extra_splits_or_rejects_an_impossible_plan(self):
        package = race.PACKAGE_PREFIX + "internal/scanruntime"
        tests = {package: [f"TestCase{i}" for i in range(10)], "example.test/other": ["TestOther"]}
        # An exaggerated per-case floor makes the initial count too small.
        with (mock.patch.object(race, "BATCH_BUDGET", 3),
              mock.patch.dict(race.LINUX_PACKAGE_WEIGHTS, {"internal/scanruntime": 1})):
            shards, _ = race.make_shards(tests, 4, linux_ci=True)
            estimates = sorted(b["estimated_seconds"] for shard in shards for b in shard if b["package"] == package)
            self.assertEqual(estimates, [2, 2, 3, 3])
            with self.assertRaisesRegex(ValueError, r"cannot plan .* within 3s per race batch across 3 shards"):
                race.make_shards(tests, 3, linux_ci=True)
        known = race.PACKAGE_PREFIX + "internal/quota"
        with self.assertRaisesRegex(ValueError, r"exceeds the 1200s race batch budget"):
            race.make_shards({known: ["TestSampleClaudeAccountWriteGate"]}, 1, linux_ci=True)
        pair = ["TestSampleClaudeAccountWriteGate", "TestSampleClaudeEndpointSourceSelection"]
        ((shared,),), _ = race.make_shards({known: pair}, 1, linux_ci=True)
        self.assertEqual((shared["tests"], shared["estimated_seconds"]), (pair, 1050 + 65))
        with self.assertRaisesRegex(ValueError, r"cannot plan .* within 1200s per race batch across 1 shards"):
            race.make_shards({known: [*pair, "TestAntigravitySuspendedBaseline"]}, 1, linux_ci=True)

    def test_partitions_reject_missing_duplicate_and_empty_inventory(self):
        inventory = {"example.test/one": ["TestRed", "TestBlue"]}
        just_red = batch("example.test/one", "TestRed")
        for shards in ([[just_red]], [[just_red], [just_red]], [[just_red], []]):
            with self.subTest(shards=shards), self.assertRaisesRegex(ValueError, "exactly once"):
                race.check_partition(inventory, shards)
        with self.assertRaisesRegex(ValueError, "empty"):
            race.make_shards({}, 8)

    def test_linux_only_reserves_the_mac_doctor_tests(self):
        doctor = race.PACKAGE_PREFIX + "internal/doctor"
        tests = {doctor: ["TestPortable", "TestDoctorIncludesLaunchServicesDiagnostic",
                          "TestRegistrationCommandBoundsAndReaps"]}
        linux, _ = race.make_shards(tests, 1, linux_ci=True)
        self.assertEqual(linux, [[dict(batch(doctor, "TestPortable"), estimated_seconds=77)]])
        release, _ = race.make_shards(tests, 1)
        self.assertEqual(release, [[dict(batch(doctor, *sorted(tests[doctor]), filtered=False),
                                         estimated_seconds=125)]])

    def test_go_inventory_accepts_examples_and_fuzz_seeds_but_not_benchmarks(self):
        first, second = "example.test/one", "example.test/two"
        observed = [dict(case(first, action="output"), Output=f"{name}\n")
                    for name in ("TestGo", "Example", "FuzzTokens", "BenchmarkGo")]
        observed.extend((case(first, action="pass"),
                         dict(case(second, action="output"), Output=f"?   \t{second}\t[no test files]\n"),
                         case(second, action="skip")))
        self.assertEqual(race.inventory_from_events([first, second], observed),
                         {first: ["Example", "FuzzTokens", "TestGo"]})
        for events in (observed[:-1], observed + [observed[0]], [case(first, action="pass")]):
            with self.subTest(events=events), self.assertRaises(ValueError):
                race.inventory_from_events([first, second], events)

    def test_mac_selection_tracks_new_tests_in_pty_files_only(self):
        cli, doctor = (race.PACKAGE_PREFIX + suffix for suffix in ("cmd/agentdeck", "internal/doctor"))
        non_pty = ["TestSessionBrowserInventedResultCheckSeparatesTitleFromResults",
                   "TestCodexSessionTreeInteractiveWithoutATerminalFailsBeforeReading"]
        tests = {cli: ["TestNewPTY", "TestOldPTY", "TestOther", *non_pty],
                 doctor: ["TestOther", *race.MAC_DOCTOR]}
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "new_pty_darwin_test.go"
            path.write_text("".join(f"func {name}(t *testing.T) {{}}\n"
                                    for name in ("TestOldPTY", *non_pty)))
            for add in (False, True):
                if add:
                    with path.open("a") as output:
                        output.write("func TestNewPTY(t *testing.T) {}\n")
                selected = race.mac_selection([path], tests)
                self.assertEqual(selected[0]["tests"], ["TestNewPTY", "TestOldPTY"] if add else ["TestOldPTY"])
                self.assertEqual(selected[1]["tests"], sorted(race.MAC_DOCTOR))
            with self.assertRaisesRegex(ValueError, "Go test inventory"):
                race.mac_selection([path], {**tests, cli: ["TestOldPTY"]})

    def test_execution_requires_exactly_one_start_and_completion(self):
        pkg = "example.test/one"
        plan = [batch(pkg, "TestOne", "TestTwo")]
        run_one, end_one = case(pkg, "TestOne"), case(pkg, "TestOne", "pass")
        run_two, end_two = case(pkg, "TestTwo"), case(pkg, "TestTwo", "skip")
        package_pass = case(pkg, action="pass")
        race.check_execution(plan, [run_one, run_two, end_one,
                                    case(pkg, "TestTwo/child"), end_two, package_pass])
        for failure in (
            [package_pass],
            [run_one, end_one, package_pass],
            [run_one, run_two, end_one, package_pass],
            [run_one, run_two, run_two, end_one, end_two, package_pass],
            [run_one, run_two, end_one, end_two, end_two, package_pass],
            [run_one, run_two, end_one, end_two],
            [run_one, run_two, case(pkg, "TestExtra"), end_one, end_two, package_pass],
            [run_one, run_two, end_one, end_two, case("example.test/other", action="pass"), package_pass],
        ):
            with self.subTest(failure=failure), self.assertRaises(ValueError):
                race.check_execution(plan, failure)

    def test_package_enumeration_fails_before_any_test_invocation(self):
        with mock.patch.object(race, "go_output", side_effect=subprocess.CalledProcessError(7, "go list")):
            with mock.patch.object(race, "go_test") as run:
                with self.assertRaises(subprocess.CalledProcessError):
                    race.inventory(None, ["./..."])
                run.assert_not_called()

    def test_go_wrapper_runs_instrumented_json_and_propagates_compiler_status(self):
        log = Path("test.jsonl")
        failure = subprocess.CalledProcessError(1, "go test")
        with mock.patch.object(race.subprocess, "run", side_effect=failure) as command:
            with self.assertRaises(subprocess.CalledProcessError):
                race.go_test(log, "example.test/pkg")
        args, kwargs = command.call_args
        self.assertEqual(args[0], ["bash", "scripts/run-go-test.sh", "-race", "-p", "1", "-json", "example.test/pkg"])
        self.assertIs(kwargs.get("check"), True)
        self.assertEqual(kwargs["env"]["AGENTDECK_GO_TEST_LOG"], str(log))
        self.assertEqual(kwargs["stdout"], subprocess.DEVNULL)
        self.assertEqual(kwargs["stderr"], subprocess.PIPE)

    def test_platform_plan_summarizes_unused_long_case_weights_once(self):
        package = race.PACKAGE_PREFIX + "internal/present"
        tests = {package: ["TestStillPresent", "TestRenamed"]}
        weights = {"internal/present": {"TestOldName": 50, "TestStillPresent": 30},
                   "internal/removed": {"TestFromRemovedPackage": 10}}
        present = "  internal/present: TestOldName"
        removed = "  internal/removed: TestFromRemovedPackage"

        for platform, label, flags, unused in (
            ("linux", "Linux", ["--linux-ci"], [present, removed]),
            ("linux", "Linux", ["--linux-ci", "./internal/present"], [present]),
            ("darwin", "macOS", [], [present, removed]),
        ):
            with (self.subTest(platform=platform, flags=flags),
                  mock.patch.object(race.sys, "argv", ["go_race_packages.py", "plan", "--shards", "1", *flags]),
                  mock.patch.object(race, "context", return_value={"GOOS": platform}),
                  mock.patch.object(race, "inventory", return_value=tests),
                  mock.patch.object(race, "LINUX_LONG_CASE_WEIGHTS", weights),
                  mock.patch.object(race, "MACOS_LONG_CASE_WEIGHTS", weights),
                  mock.patch.object(race, "output") as output,
                  mock.patch("sys.stdout", new_callable=io.StringIO),
                  mock.patch("sys.stderr", new_callable=io.StringIO) as stderr):
                race.main()
                self.assertEqual(stderr.getvalue().splitlines(), [
                    f"Unused {label} race test weights for this inventory:", *unused,
                    f"Update {label.upper()}_LONG_CASE_WEIGHTS after a rename or removal.",
                ])
                self.assertEqual([call.args[0] for call in output.call_args_list], ["indices", "shard_0"])
                manifest = json.loads(output.call_args.args[1])
                self.assertEqual(manifest["batches"][0]["tests"], sorted(tests[package]))

    def test_run_publishes_only_after_audited_execution_for_its_own_shard(self):
        build = {"GOOS": "linux", "commit": "a" * 40}
        manifest = {"shard": 1, "build": build, "batches": [batch("example.test/pkg", "TestOne")]}
        for selected, execution_error, status in (
            (1, None, None),
            (1, ValueError("partial test run"), 1),
            (1, subprocess.CalledProcessError(7, "go test"), 7),
            (2, None, 1),
        ):
            with (self.subTest(selected=selected, execution_error=execution_error),
                  mock.patch.object(race.sys, "argv", ["go_race_packages.py", "run", str(selected), "--workers", "2"]),
                  mock.patch.dict(os.environ, {"RACE_PLAN": json.dumps(manifest)}),
                  mock.patch.object(race, "context", return_value=build),
                  mock.patch.object(race, "output") as output,
                  mock.patch.object(race, "report_linux_skips") as report_skips,
                  mock.patch.object(race, "execute", side_effect=execution_error) as execute):
                if execution_error or selected != manifest["shard"]:
                    with self.assertRaises(SystemExit) as error:
                        race.main()
                    self.assertEqual(error.exception.code, status)
                    output.assert_not_called()
                    if selected != manifest["shard"]:
                        execute.assert_not_called()
                else:
                    race.main()
                    self.assertEqual(execute.call_args.args[1:], (manifest["batches"], 2))
                    self.assertEqual(execute.call_args.kwargs, {"all_timings": False})
                    output.assert_called_once_with("shard_1", "success")
                if selected == manifest["shard"]:
                    report_skips.assert_called_once_with(execute.call_args.args[0])
                else:
                    report_skips.assert_not_called()

    def test_darwin_shard_prints_every_completed_top_level_timing(self):
        package = "example.test/one"
        tests = [f"TestCase{i}" for i in range(8)]
        build = {"GOOS": "darwin", "GOARCH": "arm64", "commit": "a" * 40}
        manifest = {"shard": 4, "build": build, "batches": [batch(package, *tests)]}

        def run_go(log, *args):
            self.assertEqual(args[0], "-timeout=30m")
            records = [dict(case(package, tests[0], "output"), Output="/private/tmp/fixture")]
            for i, name in enumerate(tests):
                records.extend((case(package, name), dict(case(package, name, "skip" if i == 0 else "pass"),
                                                          Elapsed=i)))
            records.append(dict(case(package, "TestCase1/child", "pass"), Elapsed=999))
            records.append(dict(case(package, action="pass"), Elapsed=29))
            log.write_text("".join(json.dumps(record) + "\n" for record in records))

        with (mock.patch.object(race.sys, "argv", ["go_race_packages.py", "run", "4", "--workers", "2"]),
              mock.patch.dict(os.environ, {"RACE_PLAN": json.dumps(manifest)}),
              mock.patch.object(race, "context", return_value=build),
              mock.patch.object(race, "go_test", side_effect=run_go),
              mock.patch.object(race, "output") as output,
              mock.patch("sys.stdout", new_callable=io.StringIO) as stdout):
            race.main()
        output.assert_called_once_with("shard_4", "success")
        timing = stdout.getvalue()
        self.assertIn("29.000s | 8/8 timed top-level tests, total 28.000s", timing)
        self.assertEqual(re.findall(r"^    [\d.]+s  (\w+)$", timing, re.M), list(reversed(tests)))
        self.assertNotIn("/private/tmp", timing)
        self.assertNotIn("TestCase1/child", timing)

    def test_parallel_batch_logs_are_independent_and_compile_failure_propagates(self):
        first, second = "example.test/one", "example.test/two"

        def simulate(log, *args):
            pkg = args[-1]
            name = {first: "TestOne", second: "TestTwo"}[pkg]
            self.assertEqual(args, ("-timeout=30m", "-run", f"^({name})$", pkg))
            try:
                barrier.wait(timeout=2)
            except threading.BrokenBarrierError:
                self.fail("the two planned package processes did not run concurrently")
            failed = pkg == second and compile_failure
            status = "fail" if failed else "pass"
            log.write_text("".join(json.dumps(event) + "\n" for event in (
                case(pkg, name), dict(case(pkg, name, "output"), Output=f"fixture output for {pkg}\n"),
                dict(case(pkg, name, status), Elapsed=0.75),
                dict(case(pkg, action=status), Elapsed=1.5),
            )))
            if failed:
                raise subprocess.CalledProcessError(2, "go test")

        plan = [batch(first, "TestOne"), batch(second, "TestTwo")]
        for compile_failure in (False, True):
            with self.subTest(compile_failure=compile_failure), tempfile.TemporaryDirectory() as temporary:
                work = Path(temporary)
                barrier = threading.Barrier(2)
                with (mock.patch.object(race, "go_test", side_effect=simulate),
                      mock.patch("sys.stdout", new_callable=io.StringIO) as results,
                      mock.patch("sys.stderr", new_callable=io.StringIO) as diagnostics):
                    if compile_failure:
                        with self.assertRaises(subprocess.CalledProcessError):
                            race.execute(work, plan, 2)
                    else:
                        race.execute(work, plan, 2)
                self.assertEqual({path.name for path in work.glob("*.jsonl")}, {"batch-0.jsonl", "batch-1.jsonl"})
                self.assertIn(f"{first}: 1.500s | 1/1 timed top-level tests, total 0.750s", results.getvalue())
                self.assertIn(f"{second}: 1.500s | 1/1 timed top-level tests, total 0.750s", results.getvalue())
                self.assertIn(f"{second}.TestTwo", results.getvalue())
                self.assertNotIn(f"fixture output for {first}", diagnostics.getvalue())
                if not compile_failure:
                    self.assertEqual(diagnostics.getvalue(), "")

    def test_elapsed_top_ten_include_failing_tests_across_all_logs(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            plans = [
                dict(batch("example.test/one", *(f"Test{n}" for n in range(1, 8))), estimated_seconds=60),
                batch("example.test/two", *(f"Test{n}" for n in range(8, 16))),
                batch("example.test/three", "TestNotStarted"),
            ]
            for i, plan in enumerate(plans[:2]):
                package = plan["package"]
                records = [dict(case(package, f"Test{n}", "fail" if n == 13 else "pass"), Elapsed=n)
                           for n in range(1 + 7 * i, 8 + 7 * i)]
                records.append(dict(case(package, "Test14/child", "pass"), Elapsed=99))
                records.append(dict(case(package, "TestUnexpected", "pass"), Elapsed=200))
                records.append(dict(case(package, "Test15", "output"), Output="/private/tmp/test-path"))
                if i == 0:
                    records.append(dict(case(package, action="pass"), Elapsed=50))
                (directory / f"batch-{i}.jsonl").write_text("".join(f"{json.dumps(event)}\n" for event in records))
            with mock.patch("sys.stdout", new_callable=io.StringIO) as stdout:
                race.report_elapsed(directory, plans)
            timing = stdout.getvalue()
            self.assertIn("example.test/one: 50.000s, 60s estimated | 7/7 timed top-level tests, total 28.000s", timing)
            self.assertIn("example.test/two: not reported | 7/8 timed top-level tests, total 77.000s", timing)
            self.assertIn("example.test/three: not reported | 0/1 timed top-level tests, total 0.000s", timing)
            self.assertIn("    14.000s  Test14\n    13.000s  Test13", timing)
            self.assertNotIn("    2.000s  Test2\n", timing)
            self.assertNotIn("Test14/child", timing)
            self.assertNotIn("TestUnexpected", timing)
            self.assertNotIn("/private/tmp", timing)
            slowest = timing.split("Slowest 10 completed top-level race tests:\n", 1)[1].splitlines()
            self.assertEqual([int(line.split(".")[0]) for line in slowest], list(range(14, 4, -1)))
            self.assertIn("example.test/two.Test13", slowest[1])

    def test_linux_skip_report_includes_passing_batches_and_subtest_reasons(self):
        package = "example.test/shell"
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            records = [
                dict(case(package, "TestShells/fish", "output"), Output="    shell_test.go:78: fish not installed\n"),
                case(package, "TestShells/fish", "skip"),
                dict(case(package, "TestShells/bash", "output"), Output="    shell_test.go:82: bash setup\n"),
                case(package, "TestShells/bash", "pass"),
                case(package, action="pass"),
            ]
            (directory / "batch-0.jsonl").write_text("".join(f"{json.dumps(record)}\n" for record in records))
            with mock.patch("sys.stderr", new_callable=io.StringIO) as stderr:
                race.report_linux_skips(directory)
            summary = stderr.getvalue()
            self.assertIn("Skipped Linux race tests: 1", summary)
            self.assertIn("example.test/shell.TestShells/fish — shell_test.go:78: fish not installed", summary)
            self.assertNotIn("bash setup", summary)

    def test_two_failed_batches_replay_in_order_after_all_batches_finish(self):
        first = subprocess.CalledProcessError(7, "go test")
        second = subprocess.CalledProcessError(9, "go test")
        doctor = race.PACKAGE_PREFIX + "internal/doctor"
        long_output = [f"first batch line {index}\n" for index in range(500)]
        logs = {
            "fixture/first": [dict(case("fixture/first", "TestOne", "output"), Output="::error::first chunk"),
                              dict(case("fixture/first", "TestOne", "output"), Output=" continued\n\n"),
                              *(dict(case("fixture/first", "TestOne", "output"), Output=line) for line in long_output),
                              case("fixture/first", "TestOne", "fail")],
            "fixture/second": [case("fixture/second", "TestTwo"),
                               dict(case("fixture/second", "TestTwo", "output"), Output="second output\n"),
                               case("fixture/second", action="fail")],
            doctor: [case(doctor, "TestSerial"), dict(case(doctor, "TestSerial", "output"), Output="passing output\n"),
                     case(doctor, "TestSerial", "pass"), case(doctor, action="pass")],
        }

        def run(log, *args):
            package = args[-1]
            log.write_text("".join(f"{json.dumps(record)}\n" for record in logs[package]))
            print(f"fixture completed {package}", file=sys.stderr)
            if package != doctor:
                raise first if package == "fixture/first" else second

        with tempfile.TemporaryDirectory() as temporary:
            console = io.StringIO()
            with (mock.patch.object(race, "go_test", side_effect=run),
                  mock.patch.object(race.secrets, "token_hex", side_effect=("first-token", "second-token", "summary-token")),
                  mock.patch("sys.stderr", console), mock.patch("sys.stdout", console),
                  self.assertRaises(subprocess.CalledProcessError) as caught):
                race.execute(Path(temporary), [batch("fixture/first", "TestOne"), batch("fixture/second", "TestTwo"),
                                               batch(doctor, "TestSerial")], 2)
        self.assertIs(caught.exception, first)
        output = console.getvalue()
        groups = ("::group::Go race output: fixture/first\n::stop-commands::first-token\n"
                  "::error::first chunk continued\n\n" + "".join(long_output)
                  + "::first-token::\n::endgroup::\n::group::Go race output: fixture/second\n"
                  "::stop-commands::second-token\nsecond output\n::second-token::\n::endgroup::\n")
        self.assertIn(groups, output)
        self.assertEqual(output.count("::group::"), 2)
        self.assertLess(output.index(f"fixture completed {doctor}"), output.index("::group::"))
        self.assertLess(output.rindex("::endgroup::"), output.index("Failed tests:"))
        self.assertIn("::stop-commands::summary-token\nFailed tests:\n  fixture/first TestOne\n"
                      "Unfinished tests:\n  fixture/second TestTwo\n"
                      "Failed packages:\n  fixture/first\n  fixture/second\n::summary-token::\n", output)
        self.assertLess(output.index("Failed packages:"), output.index("Race package elapsed:"))
        self.assertNotIn("passing output", output)

    def test_replay_pauses_commands_and_resumes_on_its_own_line(self):
        raw = '::error::untrusted diagnostic\n##[endgroup]\nno final newline'
        log_entry = json.dumps({"Output": raw}) + "\n"
        with tempfile.TemporaryDirectory() as directory:
            log = Path(directory) / "race.jsonl"
            log.write_text(log_entry)
            with (mock.patch("sys.stderr", new_callable=io.StringIO) as console,
                  mock.patch.object(race.secrets, "token_hex", return_value="unique-token") as token):
                race.replay_batch("fixture", log, subprocess.CalledProcessError(1, "go test"))
        token.assert_called_once_with(16)
        self.assertEqual(console.getvalue(), "::group::Go race output: fixture\n"
                         "::stop-commands::unique-token\n" + raw + "\n::unique-token::\n::endgroup::\n")

    def test_replay_restores_commands_and_closes_group_after_partial_write(self):
        class BrokenConsole(io.StringIO):
            def write(self, text):
                if text == "fixture payload":
                    super().write("fixture half")
                    raise RuntimeError("interrupted output")
                return super().write(text)

        with tempfile.TemporaryDirectory() as directory:
            log = Path(directory) / "race.jsonl"
            log.write_text(json.dumps({"Output": "fixture payload"}) + "\n")
            console = BrokenConsole()
            with (mock.patch("sys.stderr", console),
                  mock.patch.object(race.secrets, "token_hex", return_value="unique-token"),
                  self.assertRaisesRegex(RuntimeError, "interrupted output")):
                race.replay_batch("fixture", log, subprocess.CalledProcessError(1, "go test"))
        self.assertEqual(console.getvalue(), "::group::Go race output: fixture\n"
                         "::stop-commands::unique-token\nfixture half\n::unique-token::\n::endgroup::\n")

    def test_diagnostic_errors_preserve_original_failure(self):
        failure = subprocess.CalledProcessError(7, "go test")
        with tempfile.TemporaryDirectory() as temporary:
            work = Path(temporary)
            with (mock.patch.object(race, "replay_batch", side_effect=RuntimeError("formatter broke")),
                  mock.patch.object(race, "report_elapsed", side_effect=RuntimeError("timing broke")),
                  mock.patch.object(race, "go_test", side_effect=failure),
                  mock.patch("sys.stderr", new_callable=io.StringIO) as stderr,
                  self.assertRaises(Exception) as caught):
                race.execute(work, [batch("fixture", "TestOne")], 1)
        self.assertIs(caught.exception, failure)
        self.assertIn("formatter broke", stderr.getvalue())
        self.assertIn("timing broke", stderr.getvalue())

    def test_serial_packages_run_alone_after_parallel_batches_even_after_a_failure(self):
        doctor, telemetry = (race.PACKAGE_PREFIX + "internal/" + name for name in ("doctor", "telemetry"))
        first, second = "example.test/one", "example.test/two"
        barrier = threading.Barrier(2)
        finished = []
        mutex = threading.Lock()

        def simulate(log, *args):
            package = args[-1]
            if package in (first, second):
                try:
                    barrier.wait(timeout=2)
                except threading.BrokenBarrierError:
                    self.fail("parallel packages did not run together")
            else:
                with mutex:
                    expected = {first, second} if package == doctor else {first, second, doctor}
                    self.assertEqual(set(finished), expected)
            status = "fail" if package == first else "pass"
            log.write_text("".join(f"{json.dumps(event)}\n" for event in (
                case(package, "TestOne"),
                dict(case(package, "TestOne", status), Elapsed=1),
                dict(case(package, action=status), Elapsed=2),
            )))
            with mutex:
                finished.append(package)
            if package == first:
                raise subprocess.CalledProcessError(9, "go test")

        with tempfile.TemporaryDirectory() as directory:
            with (mock.patch.object(race, "go_test", side_effect=simulate),
                  mock.patch("sys.stdout", new_callable=io.StringIO) as stdout,
                  self.assertRaises(subprocess.CalledProcessError) as failure):
                race.execute(Path(directory), [batch(pkg, "TestOne") for pkg in (doctor, first, telemetry, second)], 2)
            self.assertEqual(failure.exception.returncode, 9)
            self.assertEqual(finished[-2:], [doctor, telemetry])
            for package in (first, second, doctor, telemetry):
                self.assertIn(f"{package}: 2.000s", stdout.getvalue())
                self.assertIn(f"{package}.TestOne", stdout.getvalue())

    def test_estimates_longest_parallel_lane_and_adds_serial_work(self):
        telemetry = race.PACKAGE_PREFIX + "internal/telemetry"
        weights = [(telemetry, 25), ("long", 150), ("medium", 130), ("short", 40)]
        self.assertEqual(race.estimate_shard(weights, 2), 195)
        self.assertEqual(race.estimate_shard(weights, 1), 345)

    def test_real_go_failures_keep_test_output_and_runtime_diagnostics(self):
        source = """package fixture

import (
    "fmt"
    "os"
    "sync"
    "syscall"
    "testing"
    "time"
)

func TestMain(m *testing.M) {
    if os.Getenv("FIXTURE_PACKAGE_EXIT") == "1" {
        fmt.Println("fixture TestMain package failure")
        for i := 0; i < 160; i++ { fmt.Printf("fixture package noise %d\\n", i) }
        os.Exit(7)
    }
    status := m.Run()
    if os.Getenv("FIXTURE_PACKAGE_EXIT") == "2" {
        fmt.Println("fixture TestMain failed after an assertion")
        os.Exit(7)
    }
    os.Exit(status)
}

func TestAFirst(t *testing.T) { t.Fatalf("fixture first assertion mismatch: want %d got %d", 3, 4) }
func TestMiddle(t *testing.T) {
    for i := 0; i < 250; i++ { fmt.Printf("before middle %d\\n", i) }
    t.Error("fixture assertion between two long stretches")
    for i := 0; i < 250; i++ { fmt.Printf("after middle %d\\n", i) }
}
func TestExitAfterFailure(t *testing.T) {
    fmt.Println("fixture unfinished test abrupt exit cause")
    os.Exit(7)
}
func TestKilled(t *testing.T) {
    fmt.Println("fixture before its own signal")
    if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil { t.Fatal(err) }
}
func TestNested(t *testing.T) {
    t.Run("child", func(t *testing.T) { t.Fatal("fixture subtest assertion mismatch") })
}

var shared int
func leftAccess() { shared = 1 }
func rightAccess() { shared = 2 }

func TestRace(t *testing.T) {
    var wg sync.WaitGroup
    start := make(chan struct{})
    wg.Add(2)
    go func() { <-start; leftAccess(); wg.Done() }()
    go func() { <-start; rightAccess(); wg.Done() }()
    close(start)
    wg.Wait()
    for i := 0; i < 160; i++ { fmt.Printf("fixture trailing output %d\\n", i) }
}
func TestLastAssert(t *testing.T) { t.Fatal("fixture assertion after a race report") }

func recursePanic(depth int) {
    if depth == 0 { panic("fixture panic message") }
    recursePanic(depth-1)
}
func TestPanic(t *testing.T) { recursePanic(100) }
func TestTimeout(t *testing.T) {
    for i := 0; i < 30; i++ { go func() { select {} }() }
    time.Sleep(5 * time.Second)
}
"""
        source += "".join(f'func TestZZPass{i}(t *testing.T) {{ t.Log("passing fixture {i}") }}\n'
                          for i in range(120))
        runner = """
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path
import go_race_packages as race

go_test = race.go_test
mode = os.environ.get("FIXTURE_MODE")
if mode != "inventory":
    race.go_test = lambda log, *_: go_test(log, *sys.argv[1:])
with tempfile.TemporaryDirectory(prefix="race-fixture-", dir=".") as directory:
    work = Path(directory)
    log = work / ("inventory.jsonl" if mode == "inventory" else "batch-0.jsonl")
    selected = sys.argv[sys.argv.index("-run") + 1]
    test = "TestZZPass0" if selected == "^TestZZPass0$" and mode != "audit" else "TestFixture"
    try:
        if mode == "inventory":
            race.inventory(log, ["."])
        else:
            race.execute(work, [{"package": "example.test/fixture", "tests": [test], "filtered": False}], 1)
    except (subprocess.CalledProcessError, ValueError) as error:
        original = "".join(record.get("Output", "") for record in race.events(log, allow_plain=True))
        print("FIXTURE_OUTPUT=" + json.dumps(original))
        print("FIXTURE_ERROR=" + str(error))
        sys.exit(error.returncode if isinstance(error, subprocess.CalledProcessError) else 1)
"""
        repo = Path(__file__).resolve().parents[2]
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            (directory / "scripts").mkdir()
            shutil.copyfile(repo / "scripts/run-go-test.sh", directory / "scripts/run-go-test.sh")
            (directory / "go.mod").write_text("module example.test/fixture\n\ngo 1.22\n")
            (directory / "fixture_test.go").write_text(source)
            (directory / "broken_test.go").write_text(
                "//go:build fixture_broken\n\npackage fixture\nvar _ = fixtureUndefinedSymbol\n",
            )
            env = dict(os.environ, PYTHONPATH=str(Path(race.__file__).resolve().parent),
                       GOMAXPROCS="2", GOTOOLCHAIN="local")
            cache = subprocess.check_output(["go", "env", "GOCACHE"], env=env, text=True).strip()
            env["GOCACHE"] = cache
            lines = source.splitlines()
            for scenario, selector, flags, markers in (
                ("assertion before 120 passing tests", "^(TestAFirst|TestZZPass[0-9]+)$", [],
                 ("example.test/fixture TestAFirst", "fixture first assertion mismatch")),
                ("subtest assertion", "^TestNested$", [],
                 ("example.test/fixture TestNested/child", "fixture subtest assertion mismatch")),
                ("race", "^TestRace$", [],
                 ("WARNING: DATA RACE", "==================", ".leftAccess()", ".rightAccess()",
                  f"fixture_test.go:{lines.index('func leftAccess() { shared = 1 }') + 1}",
                  f"fixture_test.go:{lines.index('func rightAccess() { shared = 2 }') + 1}")),
                ("assertion after race", "^(TestRace|TestLastAssert|TestZZPass[0-9]+)$", [],
                 ("WARNING: DATA RACE", "example.test/fixture TestLastAssert",
                  "fixture assertion after a race report", "passing fixture 119")),
                ("mid-output assertion", "^TestMiddle$", [],
                 ("example.test/fixture TestMiddle", "fixture assertion between two long stretches")),
                ("unfinished test after prior assertion", "^(TestAFirst|TestExitAfterFailure)$", [],
                 ("fixture first assertion mismatch", "example.test/fixture TestExitAfterFailure",
                  "fixture unfinished test abrupt exit cause")),
                ("panic", "^TestPanic$", [], ("panic: fixture panic message", "goroutine ", ".TestPanic(")),
                ("timeout", "^TestTimeout$", ["-timeout=150ms"],
                 ("panic: test timed out", "goroutine ", ".TestTimeout(")),
                ("compile failure", "^TestCompile$", ["-tags=fixture_broken"],
                 ("broken_test.go:4:", "undefined: fixtureUndefinedSymbol")),
                ("inventory compile failure", "^TestCompile$", [],
                 ("broken_test.go:4:", "undefined: fixtureUndefinedSymbol")),
                ("process killed", "^TestKilled$", [],
                 ("fixture before its own signal", "signal: killed", "example.test/fixture TestKilled")),
                ("execution audit failure", "^TestZZPass0$", [], ("passing fixture 0",)),
                ("TestMain exit", "^TestZZPass0$", [],
                 ("Failed packages:\n  example.test/fixture", "fixture TestMain package failure")),
                ("TestMain exit after failed test", "^TestAFirst$", [],
                 ("fixture first assertion mismatch", "fixture TestMain failed after an assertion")),
                ("passing batch", "^TestZZPass0$", [], ()),
            ):
                with self.subTest(scenario=scenario):
                    completed = subprocess.run(
                        [sys.executable, "-c", runner, "-run", selector, *flags, "."],
                        cwd=directory, env=dict(
                            env,
                            FIXTURE_MODE={
                                "inventory compile failure": "inventory", "execution audit failure": "audit",
                            }.get(scenario, "execute"),
                            GOFLAGS="-tags=fixture_broken" if scenario == "inventory compile failure" else "",
                            FIXTURE_PACKAGE_EXIT={
                                "TestMain exit": "1", "TestMain exit after failed test": "2",
                            }.get(scenario, "0"),
                        ),
                        capture_output=True, text=True, timeout=180,
                    )
                    self.assertFalse(list(directory.glob("race-fixture-*")))
                    if scenario == "passing batch":
                        self.assertEqual(completed.returncode, 0, completed.stdout + completed.stderr)
                        self.assertNotIn("::group::", completed.stderr)
                        self.assertNotIn("passing fixture", completed.stdout + completed.stderr)
                        self.assertIn("Race package elapsed:", completed.stdout)
                        continue
                    self.assertEqual(completed.returncode, 1, completed.stdout + completed.stderr)
                    if scenario == "execution audit failure":
                        self.assertIn("FIXTURE_ERROR=race execution differs from plan", completed.stdout)
                    for marker in markers:
                        self.assertIn(marker, completed.stderr)
                    fixture = next(line for line in completed.stdout.splitlines() if line.startswith("FIXTURE_OUTPUT="))
                    original = json.loads(fixture.partition("=")[2])
                    group = "race inventory" if scenario == "inventory compile failure" else "example.test/fixture"
                    heading = f"::group::Go race output: {group}\n"
                    marker = re.search(re.escape(heading) + r"::stop-commands::([0-9a-f]{32})\n", completed.stderr)
                    self.assertIsNotNone(marker, completed.stderr)
                    terminator = f"::{marker[1]}::\n::endgroup::\n"
                    shown, _ = completed.stderr[marker.end():].split(terminator, 1)
                    self.assertEqual(shown, original + ("\n" if original and not original.endswith("\n") else ""))

if __name__ == "__main__":
    unittest.main()
