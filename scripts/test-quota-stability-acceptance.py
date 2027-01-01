"""Exercise quota fixture decisions without signing, launching, or registering."""

from copy import deepcopy
from hashlib import sha256
import json
import os
import secrets
import shutil
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import quota_stability_acceptance as fixture
import quota_native_evidence as evidence
import quota_native_matrix as expectations


_old_umask = None


def setUpModule():
    global _old_umask
    _old_umask = os.umask(0o077)


def tearDownModule():
    os.umask(_old_umask)


class AdmissionTests(unittest.TestCase):
    def test_module_makes_json_files_private_without_a_shell_wrapper(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as temporary:
            file = Path(temporary) / "private.json"
            fixture.new_json(file, {})
            self.assertEqual(file.stat().st_mode & 0o777, 0o600)

    def test_each_native_identity_and_real_container_are_independent_gates(self):
        token = "abc123def456"
        app = fixture.ID_PREFIX + token
        pair = [app, app + ".widget", "ABCDEF1234",
                "ABCDEF1234.group." + app, fixture.KIND + "." + token, False]
        self.assertEqual(fixture.admit_identity(*pair), token)
        replacements = ["com.kitdine.agentdeck", app + ".wrong", "BAD",
                        "ABCDEF1234.group.com.kitdine.agentdeck", fixture.KIND, True]
        for index, replacement in enumerate(replacements):
            with self.subTest(index=index), self.assertRaises(RuntimeError):
                changed = pair[:]
                changed[index] = replacement
                fixture.admit_identity(*changed)

    def test_path_identity_rejects_replacement_and_links(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary).resolve()
            home = directory / "home"
            home.mkdir(mode=0o700)
            prior = fixture.file_id(home)
            retired = directory / "old-home"
            home.rename(retired)
            home.mkdir(mode=0o700)
            self.assertNotEqual(fixture.file_id(home), prior)
            home.rmdir()
            home.symlink_to(retired)
            with self.assertRaises(RuntimeError):
                fixture.file_id(home)

    def test_run_reference_pins_the_unique_registered_roots(self):
        run = secrets.token_hex(6)
        root = Path("/private/tmp") / (fixture.PREFIX + run)
        root.mkdir(mode=0o700)
        self.addCleanup(shutil.rmtree, root)
        names = (".", "home", "home/.agentdeck-dev", "home/app-group", "home/bin", "events", "tmp")
        for name in names[1:]:
            (root / name).mkdir(mode=0o700)
        manifest = {"run": run, "roots": {name: fixture.file_id(root / name) for name in names}}
        fixture.new_json(root / "run.json", manifest)
        self.assertEqual(fixture.checked_run(root), manifest)
        state = root / "home/.agentdeck-dev"
        state.rename(state.with_name("other-state"))
        state.mkdir(mode=0o700)
        with self.assertRaisesRegex(RuntimeError, "was replaced"):
            fixture.checked_run(root)

    def test_pid_path_and_version_must_both_match(self):
        sample = {"pid": 121, "path": "/private/tmp/fixture/AgentDeck", "version": 123}
        self.assertTrue(fixture.recorded_process(sample, lambda _: sample["path"], lambda _: 123))
        with self.assertRaises(RuntimeError):
            fixture.recorded_process(sample, lambda _: "/Applications/AgentDeck.app", lambda _: 123)
        with self.assertRaises(RuntimeError):
            fixture.recorded_process(sample, lambda _: sample["path"], lambda _: 124)


class BridgeTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        root = Path(temporary.name).resolve()
        self.source = root / "source"
        self.destination = root / "destination"
        self.source.mkdir(mode=0o700)
        self.destination.mkdir(mode=0o700)
        (self.destination / fixture.LOCK).touch(mode=0o600)
        (self.source / fixture.LOCK).touch(mode=0o600)
        self.ownership = {fixture.LOCK: fixture.file_id(self.destination / fixture.LOCK, False)}

    def put(self, name, data):
        file = self.source / name
        file.write_bytes(data)
        file.chmod(0o600)

    def bridge(self, faults=()):
        return fixture.bridge(self.source, self.destination, set(faults), self.ownership)

    def test_bridge_uses_independent_bytes_without_timestamp_refresh_or_splicing(self):
        data = {
            fixture.SNAPSHOT: b'{ "generated_at":"2026-10-12T10:35:00Z","clients":["old-only"] }\n',
            fixture.RECEIPTS: b'{ "clients":{"claude":{"allowed":true,"publication_id":4,"withdrawal_sequence":0}}}\n',
            fixture.FAULT: b"claude old-fault-marker\n",
        }
        for name, content in data.items():
            self.put(name, content)
        self.bridge()
        for name, content in data.items():
            self.assertEqual((self.destination / name).read_bytes(), content)
        later = b'{ "clients":{"claude":{"allowed":false,"publication_id":4,"withdrawal_sequence":1}}}\n'
        self.put(fixture.SNAPSHOT, b'{ "generated_at":"2026-10-12T10:44:00Z","clients":["new-only"] }')
        self.put(fixture.RECEIPTS, later)
        self.put(fixture.FAULT, b"claude later-fault-marker\n")
        self.bridge({"snapshot", "fault"})
        self.assertEqual((self.destination / fixture.SNAPSHOT).read_bytes(), data[fixture.SNAPSHOT])
        self.assertEqual((self.destination / fixture.RECEIPTS).read_bytes(), later)
        self.assertEqual((self.destination / fixture.FAULT).read_bytes(), data[fixture.FAULT])

    def test_fault_slot_advances_with_receipt_and_snapshot_blocked(self):
        self.put(fixture.RECEIPTS, b'{"clients":{"claude":{"allowed":false}}}')
        self.put(fixture.SNAPSHOT, b'{"generated_at":"new"}')
        self.put(fixture.FAULT, b"expired")
        records = self.bridge(fixture.FAULTS["all-writes"])
        self.assertEqual((self.destination / fixture.FAULT).read_bytes(), b"expired")
        self.assertFalse((self.destination / fixture.RECEIPTS).exists())
        self.assertFalse((self.destination / fixture.SNAPSHOT).exists())
        self.assertEqual({row["file"] for row in records if "error" in row}, {fixture.RECEIPTS, fixture.SNAPSHOT})

    def test_occupied_file_is_neither_deleted_nor_replaced(self):
        path = self.destination / fixture.SNAPSHOT
        path.touch(mode=0o600)
        self.put(fixture.SNAPSHOT, b"synthetic new bytes")
        with self.assertRaisesRegex(RuntimeError, "Occupied"):
            self.bridge()
        self.assertEqual(path.read_bytes(), b"")


class VerdictTests(unittest.TestCase):
    old = {"publication_id": 5, "withdrawal_sequence": 2}

    def sample(self, provider, time, publication, count):
        return {"provider": provider, "stage": "sealed", "authorized_uptime_ns": time,
                "publications": {"claude": publication} if publication else {},
                "entries": [{"windows": {"claude": count}}]}

    def test_prior_or_unproven_samples_are_missing(self):
        records = [self.sample("snapshot", 19, self.old, 1), self.sample("timeline", 20, self.old, 1),
                   self.sample("timeline", None, None, 0), self.sample("timeline", 21, None, 1)]
        self.assertEqual(fixture.adjudicate_withdrawal(20, "claude", self.old, records),
                         ([], ["snapshot", "timeline"]))
        self.assertEqual(fixture.adjudicate_withdrawal(None, "claude", self.old, records),
                         ([], ["withdrawal_boundary_or_prior_publication_missing"]))

    def test_later_clean_samples_do_not_erase_failure(self):
        records = [self.sample("snapshot", 30, self.old, 1), self.sample("snapshot", 31, None, 0),
                   self.sample("timeline", 32, None, 0)]
        for sample_order in (records, list(reversed(records))):
            self.assertEqual(fixture.adjudicate_withdrawal(20, "claude", self.old, sample_order),
                             (["snapshot: sealed old claude publication after authorization boundary"], []))

    def test_two_request_paths_report_independently(self):
        records = [self.sample("snapshot", 30, None, 0)]
        self.assertEqual(fixture.adjudicate_withdrawal(20, "claude", self.old, records), ([], ["timeline"]))


class TimelineTests(unittest.TestCase):
    def test_fixed_split_rounds_idle_and_partial_update(self):
        cases = json.loads(fixture.TIMELINE.read_bytes())["cases"]
        self.assertEqual(cases["codex"][1:3], [["identity-only", 300, "codex-identity"],
                                                ["usage-only", 600, "codex-usage"]])
        self.assertEqual([step for step in cases["i1"] if step[0].startswith("idle-")],
                         [["idle-40", 2400, "observe"], ["idle-60", 3600, "observe"]])
        self.assertEqual(sum(step[2] == "claude-repeat" for step in cases["i1"][:9]), 6)
        self.assertIn(["partial", 900, "agy-partial"], cases["i2"])
        self.assertIn(["anonymous-usage", 0, "agy-usage"], cases["i2"])


class MatrixTests(unittest.TestCase):
    old = {"publication_id": 5, "withdrawal_sequence": 2}
    denied = {"allowed": False, "publication_id": 5, "withdrawal_sequence": 3}

    def receipt(self, value):
        return {"file": fixture.RECEIPTS, "receipt_readback": {"claude": value},
                "readback": {"uptime_ns": 100}, "destination_sha256": "receipt"}

    def slot(self, state):
        return {"file": fixture.FAULT, "fault_readback": {"claude": {
            "publication_id": 5, "withdrawal_sequence": 3, "state": state}},
            "readback": {"uptime_ns": 100}, "destination_sha256": "slot"}

    def draft(self, occupied):
        return {"file": "quota-snapshot-v1.claude.5.json", "destination_sha256": "draft" if occupied else "absent",
                "readback": {"uptime_ns": 100}}

    def test_each_delivery_strategy_classifies_true_false_and_missing(self):
        allowed = self.receipt(dict(self.old, allowed=True))
        choices = (
            ("deny", [self.receipt(self.denied)], [allowed]),
            ("removed", [self.draft(False)], [self.draft(True)]),
            ("retained", [allowed], [self.receipt(self.denied)]),
            ("approved", [self.receipt(dict(self.old, allowed=True, publication_id=6))], [allowed]),
            ("pending", [self.slot(1)], [self.slot(2)]),
            ("expired", [self.slot(2)], [self.slot(1)]),
            ("blocked", [allowed, self.slot(0), self.draft(True)], [allowed, self.slot(2), self.draft(True)]),
        )
        for kind, correct, contrary in choices:
            for rows, wanted in ((correct, True), (contrary, False), ([], None)):
                with self.subTest(kind=kind, wanted=wanted):
                    self.assertIs(evidence.classify_delivery(kind, "claude", self.old, rows)[0], wanted)
            self.assertEqual(evidence.classify_delivery(kind, "claude", None, correct), (None, None))

    def test_collection_requires_expected_signal_even_without_a_signal_to_iterate(self):
        steps = [["warm", 0, "all"], ["switch", 300, "claude-file-b"]]
        allowed = self.receipt(dict(self.old, allowed=True))
        prefix = "1 switch: claude deny destination readback"
        records = {0: {"bridge": [allowed]}, 1: {"app": {"step": 1}}}
        for bridge, bucket in (([], "missing"), ([allowed], "failures")):
            records[1]["bridge"] = bridge
            outcome = evidence.collect_findings("withdrawal-failure", "snapshot-write", steps, records, [])
            self.assertIn(prefix, getattr(outcome, bucket))
        records[1]["bridge"] = [self.receipt(self.denied)]
        wrong = {"provider": "snapshot", "stage": "sealed", "step": 1, "authorized_uptime_ns": 101,
                 "publications": {"claude": self.old}, "entries": [{"windows": {"claude": 1}}]}
        outcome = evidence.collect_findings("withdrawal-failure", "snapshot-write", steps, records, [wrong])
        self.assertTrue(any("sealed old" in msg for msg in outcome.failures))
        self.assertTrue(any("timeline after deny" in msg for msg in outcome.missing))

    def test_offline_collect_writes_missing_when_old_galleries_still_seal(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as temporary:
            root = Path(temporary).resolve()
            run = root / "run"
            events = run / "events"
            events.mkdir(parents=True)
            manifest = {"candidate": "1" * 40, "digest": "2" * 64, "run": "run", "scenario": "withdrawal-failure",
                        "registration": {"pluginkit": "complete"}, "group": str(root / "group"),
                        "initial_fault": "snapshot-write", "fault": "snapshot-write", "step": 1}
            for index in (0, 1):
                fixture.new_json(events / f"{index:03d}-step.json", {"index": index})
                fixture.new_json(events / f"{index:03d}-app.json", {"step": index})
                fixture.new_json(events / f"{index:03d}-view-dummy.json", {
                    "surface": "small", "view": "unknown", "result": "unknown",
                })
            fixture.new_json(events / "000-bridge.json", [self.receipt(dict(self.old, allowed=True))])
            samples = []
            for provider in evidence.PROVIDERS:
                samples.extend({"provider": provider, "stage": stage, "step": 1,
                                "sample": provider, "uptime_ns": monotonic,
                                "authorized_uptime_ns": 20, "publications": {"claude": self.old},
                                "entries": [{"windows": {"claude": 1}}]}
                               for stage, monotonic in (("requested", 10), ("sealed", 20), ("returning", 30)))
            with patch.object(fixture, "register"), patch.object(fixture, "verify_registered_bundle"), \
                    patch.object(fixture, "sync_bridge"), patch.object(fixture, "widget_events", return_value=samples):
                fixture.native_collect(run, manifest, root / "out")
            summary = fixture.document(root / "out/summary.json")
            self.assertIn("1 switch: claude deny destination readback", summary["missing"])
            self.assertIn("1 switch: small newly-observed observed figure", summary["missing"])
            self.assertIn("1 switch: extra-large newly-observed observed figure", summary["missing"])
            self.assertNotIn("1 switch: snapshot request, seal and return", summary["missing"])
            self.assertEqual(summary["teardown"]["registration"]["pluginkit"], "complete")
            self.assertIn("teardown: pluginkit rollback not observed", summary["missing"])

    def test_operator_dimensions_require_bounded_known_image(self):
        base = {"surface": "small", "screenshot": "sample.png", "view": "last-delivered",
                "result": "matches", "from_wall_ns": 20, "to_wall_ns": 21}
        for rows, expected in (([base], True), ([dict(base, screenshot=None)], None),
                               ([dict(base, result="unknown")], None), ([dict(base, view="unknown")], None),
                               ([dict(base, from_wall_ns=22)], None), ([dict(base, surface="large")], None),
                               ([base, dict(base, result="contradicts")], False)):
            self.assertIs(evidence.view_proof(rows, "small"), expected)

    def test_barrier_event_order_failure_and_absence_matrix(self):
        for point in ("before-lock", "after-lock"):
            def example(boundary):
                seal = 40 if point == "before-lock" else 15
                return [
                    {"provider": "snapshot", "stage": "requested", "uptime_ns": 10},
                    {"provider": "snapshot", "stage": point, "uptime_ns": 20},
                    {"provider": "snapshot", "stage": "released", "uptime_ns": 30},
                    {"provider": "snapshot", "stage": "sealed", "uptime_ns": seal, "authorized_uptime_ns": seal},
                    {"provider": "snapshot", "stage": "returning", "uptime_ns": 50},
                ]
            events = example(25)
            timeout = {"provider": "snapshot", "stage": "barrier-timeout", "uptime_ns": 31}
            self.assertIsNone(evidence.hold_state(events + [timeout], "snapshot", point))
            live = {"provider": "snapshot", "stage": point, "step": 4, "sample": "sample", "uptime_ns": 20}
            self.assertTrue(evidence.live_pause([live], "snapshot", point, 4, 25))
            self.assertFalse(evidence.live_pause([live, dict(timeout, sample="sample")], "snapshot", point, 4, 32))
            self.assertFalse(evidence.live_pause([live], "snapshot", point, 4, 30_000_000_020))
            self.assertFalse(evidence.live_pause([live], "snapshot", point, 5, 25))
            for group, boundary, wanted in ((events, 25, True), (events, 8, False), (events, None, None),
                                            (events + [timeout], 25, None), (events[:-1], 25, None),
                                            ([event for event in events if event["stage"] != "released"], 25, None)):
                with self.subTest(point=point, expected=wanted):
                    self.assertIs(evidence.barrier_evidence(group, "snapshot", point, boundary), wanted)

    def test_required_scenarios_request_full_refresh_before_their_first_publication(self):
        for scenario, (name, client) in expectations.BASELINES.items():
            _, steps = fixture.timeline(scenario)
            index = next(i for i, step in enumerate(steps) if step[0] == name)
            with self.subTest(scenario=scenario):
                self.assertTrue(expectations.full_refresh(scenario, 0, steps[0][0]))
                self.assertTrue(expectations.full_refresh(scenario, index, name))
                self.assertFalse(expectations.full_refresh(scenario, index + 1, steps[index + 1][0]))
                app = {"desktop_envelope": True, "desktop_revision": 9, "full_refresh": True,
                       "windows": {client: 1}, "uptime_ns": 35}
                position = {"publication_id": 5, "withdrawal_sequence": 1}
                name = f"quota-snapshot-v1.{client}.5.json"
                bridge = [
                    {"file": fixture.RECEIPTS, "receipt_readback": {client: dict(position, allowed=True)},
                     "source_sha256": "receipt", "destination_sha256": "receipt", "bytes_match": True,
                     "readback": {"uptime_ns": 41}},
                    {"file": name, "source_sha256": "draft", "destination_sha256": "draft", "bytes_match": True,
                     "readback": {"uptime_ns": 40}},
                ]
                samples = []
                for provider in evidence.PROVIDERS:
                    samples.extend({"sample": provider, "provider": provider, "stage": stage, "uptime_ns": at, "pid": 89,
                                    "publications": {client: position},
                                    "authorized_uptime_ns": 50, "entries": [{"windows": {client: 1}}]}
                                   for stage, at in (("requested", 49), ("sealed", 50), ("returning", 51)))
                self.assertIs(expectations.baseline_state(client, app, bridge, samples, 1), True)
                self.assertIsNone(expectations.baseline_state(client, app, bridge, samples[:3], 1))
                self.assertIsNone(expectations.baseline_state(client, app, bridge[:1], samples, 1))
                self.assertFalse(expectations.baseline_state(client, dict(app, desktop_envelope=False), bridge, samples, 1))
                for stage in ("requested", "sealed", "returning"):
                    late = deepcopy(samples)
                    for event in late:
                        if event["stage"] == stage:
                            event["uptime_ns"] += 300 * evidence.NS
                    self.assertFalse(expectations.baseline_state(client, app, bridge, late, 1))

    def test_all_matrix_cells_classify_present_absent_opposite_and_time_bounds(self):
        cases = json.loads(fixture.TIMELINE.read_bytes())["cases"]
        modes = set()
        for scenario, steps in cases.items():
            faults = tuple(fixture.FAULTS) if scenario.startswith("withdrawal-") else ("none",)
            for fault in faults:
                for index, step in enumerate(steps):
                    plan = expectations.matrix(scenario, index, step, fault)
                    cells = [cell.expectation for cell in expectations.observation_cells(scenario, index, step, fault, plan)]
                    for cell in cells:
                        modes.add(cell.mode)
                        if cell.mode == "n/a":
                            self.assertTrue(cell.check(None, None))
                            continue
                        seen = cell.mode == "required"
                        self.assertTrue(cell.check(seen, cell.earliest))
                        self.assertTrue(cell.check(seen, cell.latest if cell.latest is not None else cell.earliest + 1))
                        self.assertIsNone(cell.check(None, cell.earliest))
                        self.assertIsNone(cell.check(seen, None))
                        self.assertFalse(cell.check(not seen, cell.earliest))
                        self.assertFalse(cell.check(seen, cell.earliest - 1))
                        if cell.latest is not None:
                            self.assertFalse(cell.check(seen, cell.latest + 1))
        self.assertEqual(modes, {"required", "forbidden", "n/a"})

    def test_lifecycle_timeout_is_missing_despite_request_seal_and_return(self):
        group = [{"stage": stage, "uptime_ns": clock} for stage, clock in (
            ("requested", 10), ("sealed", 20), ("returning", 30))]
        self.assertIs(evidence.sampled_lifecycle(group), True)
        self.assertIsNone(evidence.sampled_lifecycle(group + [{"stage": "barrier-timeout", "uptime_ns": 25}]))
        self.assertIs(evidence.sampled_lifecycle([dict(group[0], uptime_ns=22), *group[1:]]), False)

    def test_i1_unpublished_warm_producer_and_both_view_kinds_are_explicit(self):
        steps = json.loads(fixture.TIMELINE.read_bytes())["cases"]["i1"]
        warm = {"production_projection": {"presentation": {
            "root": "synthetic-root", "transaction": {"core_epoch": 3, "revision": 10}, "available": True,
            "clients": [{"client": "claude", "windows": []}],
        }}, "observed": {"uptime_ns": 12}}
        self.assertIsNone(evidence.producer_proof("i1", "warm", warm))
        records = {1: {"producer": warm, "step": {"uptime_ns": 10, "wall_ns": 10}}}
        outcome = evidence.collect_findings("i1", "none", steps, records, [])
        self.assertIn("1 warm: claude producer figures", outcome.failures)
        plan = expectations.matrix("i1", 19, steps[19], "none")
        self.assertEqual(steps[19][0], "switch")
        self.assertEqual(plan["views"]["small"]["last-delivered"].mode, "required")
        self.assertEqual(plan["views"]["small"]["newly-observed"].mode, "required")
        record = {"view": "last-delivered", "surface": "small", "screenshot": "test.png", "result": "matches",
                  "from_wall_ns": 11, "to_wall_ns": 12}
        result = evidence.collect_findings("i1", "none", steps, {
            19: {"views": [record], "step": {"wall_ns": 10, "uptime_ns": 10}},
        }, [])
        self.assertIn("19 switch: small newly-observed observed figure", result.missing)
        self.assertNotIn("19 switch: small last-delivered observed figure", result.missing)

    def test_wal_cold_read_lost_all_app_windows_is_failure(self):
        timeline = json.loads(fixture.TIMELINE.read_bytes())["cases"]["section-unavailable"]
        before = {"desktop_envelope": True, "windows": {"claude": 2}, "desktop_revision": 9, "core_epoch": 3}
        after = {"desktop_envelope": True, "windows": {}, "desktop_revision": None, "core_epoch": 3}
        records = {0: {"app": before, "step": {"uptime_ns": 1}},
                   1: {"app": after, "step": {"uptime_ns": 3}}}
        result = evidence.collect_findings("section-unavailable", "none", timeline, records, [])
        self.assertIn("1 wal-uncommitted: WAL App windows and revision retained", result.failures)
        self.assertIsNone(evidence.wal_app_proof(before, dict(before, desktop_revision=None)))
        self.assertIs(evidence.wal_app_proof(before, before), True)
        self.assertIsNone(evidence.wal_app_proof(dict(before, core_epoch=None), dict(before, core_epoch=None)))

    def test_expired_slot_read_back_at_120_seconds_is_failure(self):
        steps = json.loads(fixture.TIMELINE.read_bytes())["cases"]["withdrawal-failure"]
        index = next(i for i, step in enumerate(steps) if step[0] == "before-limit")
        old = self.receipt(dict(self.old, allowed=True))
        ack = {"step": index, "action": "retry", "pid": 1, "process_session": "test",
               "uptime_ns": 120_000_000_000,
               "withdrawal_timing": {"claude": {"elapsed": 120}}}
        row = self.slot(2)
        row["readback"]["uptime_ns"] = 120_000_000_001
        records = {0: {"bridge": [old]},
                   1: {"bridge": [self.slot(1)], "app": dict(ack, step=1)},
                   index: {"bridge": [row], "app": ack,
                           "step": {"uptime_ns": 119_000_000_000, "effective_action": "retry"}}}
        outcome = evidence.collect_findings("withdrawal-failure", "all-writes", steps, records, [])
        self.assertIn(f"{index} before-limit: claude premature or blocked expiry signal", outcome.failures)

    def test_production_reload_counts_independent_of_sampling(self):
        files = {fixture.RECEIPTS: "receipt", fixture.SNAPSHOT: "snapshot", fixture.FAULT: "fault"}
        rows = [dict(file=name, source_sha256=sha, destination_sha256=sha, bytes_match=True,
                     readback={"uptime_ns": 100}) for name, sha in files.items()]
        production = {"reload_intent": "original", "source_files": files}
        binding = {"destination_files": files, "readback_uptime_ns": 100}
        sample = {"reload_request": "original", "reload_origin": "sample", "uptime_ns": 101, **binding}
        requested = dict(sample, reload_origin="production")
        for intents, events, wanted in (([production], [requested, sample], True),
                                       ([], [sample], None), ([production], [sample], None),
                                       ([production], [dict(requested, readback_uptime_ns=99)], False),
                                       ([production], [dict(requested, uptime_ns=99)], False),
                                       ([production, production], [requested], False)):
            self.assertIs(evidence.reload_proof(intents, events, expected=1, rows=rows), wanted)
        self.assertEqual(fixture.production_reload_requests([production], rows),
                         [{"id": "original", "origin": "production", **binding}])
        for index, row in enumerate(rows):
            mismatched = rows[:index] + [dict(row, destination_sha256="old", bytes_match=False)] + rows[index + 1:]
            self.assertEqual(fixture.production_reload_requests([production], mismatched), [])
            self.assertIs(evidence.reload_proof([production], [requested], expected=1, rows=mismatched), False)
            self.assertIs(evidence.reload_proof([production], [sample], expected=1, rows=mismatched), None)

    def test_replay_is_only_judged_after_observing_the_newer_revision(self):
        for values, before, after, wanted in (
            ([2], 7, 7, True), ([2], 7, 8, True), ([2], 7, 2, False),
            ([7], 7, 7, None), ([], 7, 7, None), ([2], None, 2, None),
        ):
            self.assertIs(evidence.replay_proof(values, before, after), wanted)

    def test_planned_interval_needs_actual_production_wall_and_window(self):
        producer = {"production_projection": {"presentation": {
            "root": "fixture", "transaction": {}, "clients": [{
                "client": "claude", "windows": [{
                    "key": "seven_day", "display": {"effective_interval_seconds": 2400},
                }],
            }],
        }}}
        self.assertIs(evidence.producer_proof("i1", "idle-40", producer), True)
        self.assertIs(evidence.producer_proof("i1", "idle-60", producer), False)
        self.assertIs(evidence.producer_proof("i1", "idle-40", None), None)
        self.assertIs(evidence.producer_proof("upgrade", "no-windows", producer), None)
        windows = producer["production_projection"]["presentation"]["clients"][0]["windows"]
        windows[0]["display"] = {"expected_update_at": "2026-10-12T10:40:00Z", "effective_interval_seconds": 300,
                                  "expired": False}
        windows.append({"key": "five_hour", "display": {"previous_period": True}})
        producer["fixture_time"] = "2026-10-12T10:40:00Z"
        self.assertIs(evidence.producer_proof("healthy-cadence", "reset", producer), True)
        self.assertIs(evidence.producer_proof("healthy-cadence", "weekly-expiry", producer), False)
        producer["fixture_time"] = "2026-10-12T10:45:00Z"
        windows[0]["display"]["expired"] = True
        self.assertIs(evidence.producer_proof("healthy-cadence", "weekly-expiry", producer), True)
        self.assertIs(evidence.producer_proof("i1", "missed-round", producer), True)
        windows[0]["display"]["expired"] = False
        self.assertIs(evidence.producer_proof("i1", "missed-round", producer), False)
        self.assertIs(evidence.producer_proof("i1", "reset", producer), True)
        windows[1]["display"]["previous_period"] = False
        self.assertIs(evidence.producer_proof("i1", "reset", producer), False)

    def test_transport_timeout_requires_the_entered_helper_and_same_revision(self):
        blocked = {"comparison_helper_blocked": "bound-request"}
        origin = {"pid": 7, "process_session": "fixture-app"}
        returned = dict(origin, comparison_transport_returned=True, comparison_elapsed_ns=30_000_000_000,
                        comparison_started_continuous_ns=1, comparison_finished_continuous_ns=30_000_000_001,
                        uptime_ns=30_000_000_002, continuous_ns=30_000_000_002, comparison_decoded=False)
        revision = dict(origin, desktop_revision=7)
        rule = expectations.need("timeout", 30_000_000_000, None)
        for sequence, after, expected in (([blocked, returned], revision, True),
                                          ([returned], revision, None),
                                          ([blocked, returned], dict(revision, desktop_revision=8), False),
                                          ([blocked, dict(returned, comparison_decoded=True)], revision, False),
                                          ([blocked, dict(returned, comparison_elapsed_ns=1)], revision, False),
                                          ([blocked, dict(returned, comparison_finished_continuous_ns=2)], revision, False)):
            self.assertIs(evidence.comparison_timeout_proof(sequence, revision, after, rule, start=1,
                                                           end=180 * evidence.NS), expected)

    def test_running_budget_requires_pid_counter_and_reboot_bound(self):
        ns = evidence.NS

        def ack(seconds, *, sampled_at=None, pid=4):
            checked = (10 + seconds) if sampled_at is None else sampled_at
            return {"pid": pid, "process_session": str(pid), "uptime_ns": round(checked * ns),
                    "withdrawal_timing": {"claude": {"elapsed": seconds, "checked_at": checked}}}

        first = ack(0)
        origin = {"uptime_ns": 10 * ns}
        early = expectations.need("pending", 0, 600 * ns - 1)
        limit = expectations.need("expiry", 600 * ns, 630 * ns)
        boundary = expectations.need("stopped", 589 * ns, 591 * ns)
        for rule, frame, wanted in (
            (early, ack(599), True), (early, ack(600), False),
            (limit, ack(600), True), (limit, ack(600, sampled_at=70), False),
            (limit, ack(600, sampled_at=609.9999), False),
            (limit, ack(600, sampled_at=700), False), (limit, ack(631), False),
            (limit, ack(600, pid=5), False), (limit, None, None),
            (boundary, ack(590), True), (boundary, ack(599), False),
            (boundary, ack(590, sampled_at=660), False),
        ):
            with self.subTest(rule=rule.value, frame=frame):
                self.assertIs(evidence.timing_proof(frame, first, origin, rule, "claude"), wanted)
        launch = {"pid": 7, "version": 2, "started": {"uptime_ns": 900 * ns}, "identified": {"uptime_ns": 901 * ns}}
        for frame, pending, wanted in (
            (ack(10, pid=7, sampled_at=910), True, True), (ack(590, pid=7, sampled_at=910), True, False),
            (ack(602, pid=7, sampled_at=1502), True, False), (ack(10, sampled_at=910), True, False),
            (ack(1, pid=7, sampled_at=910), None, None),
        ):
            self.assertIs(evidence.restart_budget(frame, first, launch, pending, "claude"), wanted)
        self.assertIs(evidence.restart_budget(ack(10, sampled_at=910), first, dict(launch, pid=4), True, "claude"), False)
        self.assertIs(evidence.timing_proof(ack(100, sampled_at=160), ack(10, sampled_at=100),
                                            origin, early, "claude"), False)
        self.assertIs(evidence.timing_proof(ack(20, sampled_at=30), ack(12, sampled_at=15),
                                            origin, early, "claude"), False)
        real = ack(590)
        exit_record = {"confirmed": True, "host": {"pid": 4}, "exit": {"uptime_ns": real["uptime_ns"] + ns}}
        self.assertIs(evidence.stopped_at_boundary(real, exit_record), True)
        self.assertIs(evidence.stopped_at_boundary(real, dict(exit_record, host={"pid": 6})), False)
        self.assertIsNone(evidence.stopped_at_boundary(real, {}))
        host = {"process_session": "4", "pid": 4}
        sleep = {"start": dict(host, kind="will-sleep", continuous_ns=100, uptime_ns=100),
                 "end": dict(host, kind="did-wake", continuous_ns=300, uptime_ns=110)}
        starting = dict(host, uptime_ns=100, continuous_ns=100)
        finishing = dict(host, uptime_ns=120, continuous_ns=310)
        self.assertIs(evidence.sleep_proof(starting, finishing, 580, 580, sleep), True)
        self.assertIs(evidence.sleep_proof(starting, finishing, 580, 595, sleep), False)
        self.assertIs(evidence.sleep_proof(starting, finishing, 580, 580, None), None)
        self.assertIs(evidence.sleep_proof(starting, dict(finishing, process_session="5"), 580, 580, sleep), False)


class CompleteA8Tests(unittest.TestCase):
    """Assemble wire-shaped observations and run the actual collector.

    The matrix selects which instruments to exercise. The inputs are snapshots,
    receipts, fault slots, request events and time intervals, not verdicts.
    """

    ns = evidence.NS
    clients = expectations.CLIENTS
    teardown = {"registration": {"pluginkit": "rolled_back", "launch_services": "rolled_back"},
                "cleanup_errors": []}

    def readback(self, name, at, sha="fixture-bytes", **data):
        return dict(file=name, source_sha256=sha, destination_sha256=sha, bytes_match=True,
                    readback={"uptime_ns": at}, **data)

    @staticmethod
    def figures(client, state="named", before=None):
        source, readings = {
            "codex": ("codex_app_server", (("codex", 0), ("codex_secondary", 82))),
            "claude": ("claude_local_cache", (("five_hour", 82), ("seven_day", 57))),
            "antigravity": ("antigravity_statusline", tuple(
                ("agy:" + sha256(key.encode()).hexdigest(), percent)
                for key, percent in (("vision", 0), ("fast", 46), ("medium", None), ("pro", 82)))),
        }[client]
        base = deepcopy(before) if before and before["windows"] else {
            "client": client, "applicable": True, "applicable_reason": None, "quota_context": None,
            "attribution_confirmed": True, "failure": None, "plan": "pro",
            "identity": {"email_masked": "f***a@example.test"},
            "delivery": {"kind": "snapshot", "generation": 1},
            "windows": [
                {"key": key, "used_percent": value, "observed_at": "2026-10-12T10:35:00Z",
                 "resets_at": "2026-10-12T13:35:00Z", "source": source,
                 "display": {"expected_update_at": "2026-10-12T10:40:00Z", "effective_interval_seconds": 300,
                             "expired": False, "previous_period": False}}
                for key, value in readings
            ],
        }
        if state in {"empty", "withdrawn", "success-empty", "failure-without-figures", "route-third-party"}:
            base.update(windows=[], identity=None, attribution_confirmed=False)
        if state in {"anonymous", "retained-anonymous", "same-root-unreadable", "route-unknown"}:
            base.update(identity=None, attribution_confirmed=False)
        if state in {"changed-account", "named"}:
            base.update(attribution_confirmed=True, identity={
                "email_masked": "f***b@example.test" if state == "changed-account" else "f***a@example.test"})
        if state == "route-unknown":
            base.update(applicable=True, applicable_reason="route_unknown", quota_context=None)
        if state == "route-official" and before:
            base.update(applicable=True, applicable_reason=None, quota_context=None)
        if state == "route-third-party":
            base.update(applicable=False, applicable_reason="non_subscription", quota_context={"reason": "non_subscription"})
        if state in {"failed", "failure-without-figures"}:
            base["failure"] = "probe_failed"
        if state == "success-empty":
            base["failure"] = None
        if state in {"previous-period", "expired"}:
            base["windows"][0]["display"]["previous_period"] = state == "previous-period"
            base["windows"][1]["display"]["expired"] = state == "expired"
        return base

    def sample(self, events, at, index, provider, rows, approved, *, legacy=(), locked=True, point=None):
        sample = f"{index}-{provider}"
        lock_time = at + (self.ns // 20 if point is None else self.ns)
        returned = at + self.ns // 10 if point is None else at + 20 * self.ns
        if point == "before-lock":
            lock_time = returned - self.ns
        stamped = {"sample": sample, "step": index, "provider": provider, "pid": 89 if provider == "snapshot" else 90}
        events.append(dict(stamped, stage="requested", uptime_ns=at))
        if point:
            events.append(dict(stamped, stage=point, uptime_ns=at + 2 * self.ns))
            events.append(dict(stamped, stage="released", uptime_ns=returned - 2 * self.ns))
        events.append(dict(stamped, stage="sealed", uptime_ns=lock_time,
                           authorized_uptime_ns=lock_time if locked else None,
                           publications={c: evidence.publication(item) for c, item in approved.items()},
                           entries=[{"windows": {r["client"]: len(r["windows"]) for r in rows},
                                     "quota": {"clients": deepcopy(rows)} if rows else None, "legacy": list(legacy)}]))
        events.append(dict(stamped, stage="returning", uptime_ns=returned))

    def source_projection(self, case, name, step_time, rows):
        calls = {}
        by_client = {row["client"]: row for row in rows}
        claude = by_client["claude"]
        if name in {"reset", "weekly-expiry", "due", "due-plus-interval"} and case == "healthy-cadence":
            initial = name in {"reset", "weekly-expiry"}
            expired = name in {"weekly-expiry", "due-plus-interval"}
            interval = 300 if initial else 3600
            due = step_time - (fixture.timedelta(seconds=interval) if expired else fixture.timedelta())
            claude["windows"][0]["display"]["previous_period"] = initial
            claude["windows"][1]["display"].update(expected_update_at=due.isoformat(),
                                                    effective_interval_seconds=interval, expired=expired)
        intervals = {"five-minute": 300, "fifteen-minute": 900, "thirty-minute": 1800,
                     "idle-double": 3600, "idle-40": 2400, "idle-60": 3600}
        if name in intervals:
            claude["windows"][1]["display"]["effective_interval_seconds"] = intervals[name]
        if case == "i1" and name == "missed-round":
            claude["windows"][1]["display"]["expired"] = True
        if case == "stopped" and name in {"past-reset", "past-identity-cutoff"}:
            claude["windows"][0]["display"]["previous_period"] = True
            claude["windows"][1]["display"]["previous_period"] = False
        if case == "codex":
            identity, usage = {"identity-only": (1, 0), "usage-only": (0, 1)}.get(name, (1, 1))
            calls.update({"codex.identity": identity, "codex.usage": usage})
        if case == "i2" and name in {"warm", "switch", "anonymous-usage", "partial"}:
            source = "antigravity_statusline" if name in {"warm", "switch"} else "antigravity_quota"
            calls.update({"agy.statusline": 2} if name in {"warm", "switch"} else {"agy.usage": 1})
            for window in by_client["antigravity"]["windows"]:
                window["source"] = source
        if name.startswith("unchanged") or name in {"priming", "failed"}:
            calls["claude.usage"] = 1
        if name in {"codex-failed", "no-windows"}:
            calls["codex.usage"] = 1
            by_client["codex"]["identity"] = {"email_masked": "f***a@example.test", "state": "identified",
                                             "quota_association": "confirmed" if name == "no-windows" else "unconfirmed"}
        if name in {"signout", "file-b"}:
            target = expectations.case_client(case, "observe")
            by_client[target]["delivery"] = {"kind": "withdrawal", "generation": 1}
        return {"root": "fixture-root", "transaction": {"core_epoch": 1, "revision": 2}, "clients": rows,
                "available": name not in {"invalid-settings", "verified-root", "root-unavailable"}}, calls

    def complete(self, case, fault="none"):
        anchor, steps = fixture.timeline(case)
        records, events, previous, latest = {}, [], {}, {}
        approved, position = {}, 10
        old_rows = [self.figures(c) for c in self.clients]
        archive = json.dumps({"schema_version": 1, "subscription": {"clients": old_rows}}).encode()
        episode = None
        schedules = {
            "withdrawal-failure": (100, 400, 405, 970, 971, 973, 1003, 1005, 1007, 1015, 1025),
            "withdrawal-restart": (100, 400, 990, 991, 2193, 2203, 2796, 2805, 2815),
            "stopped": (100, 110, 771, 781, 791, 795, 805, 1466, 1476, 1486, 1496, 1506, 1516, 1526, 1536),
        }
        wall_skew = 0
        version = 1
        for index, step in enumerate(steps):
            name, seconds, action = step
            at = (schedules[case][index] if case in schedules else 100 + 10 * index) * self.ns
            if (case, name) in {("stopped", "after-lid"), ("withdrawal-failure", "after-sleep")}:
                wall_skew += (660 if case == "stopped" else 60) * self.ns

            def stamp(when):
                return {"uptime_ns": when, "continuous_ns": when + wall_skew,
                        "wall_ns": when + wall_skew, "boot_session": "fixture-boot"}

            if action == "restart":
                version += 1
            active = expectations.expects_app_ack(case, name, action)
            host = {"pid": 70 + version, "version": version}
            session = f"fixture-boot-process-{version}"
            origin = dict(pid=host["pid"], process_session=session)
            lag = 32 * self.ns if name == "comparison-timeout" else 0
            read_at = at + lag + self.ns // 10
            reload_at = at + lag + self.ns // 7
            effective = "retry" if action == "deny-readback" and fault != "deny-write" else action
            plan = expectations.matrix(case, index, step, fault)
            target = plan["target"]
            fields = {"step": dict(stamp(at), effective_action=effective), "views": []}
            records[index] = fields
            for surface, views in plan["views"].items():
                for view, cell in views.items():
                    if cell.mode != "n/a":
                        begin = at - 3 if name == "old" else at + wall_skew + lag + 1
                        fields["views"].append({"surface": surface, "view": view, "from_wall_ns": begin,
                                               "to_wall_ns": begin + 1, "result": "matches", "screenshot": "fixture.png"})
            if name == "old":
                fields.update(legacy_archive=archive, upgrade={"provenance": "isolated", "captured_at_ns": at - 1,
                                                               "snapshot_sha256": sha256(archive).hexdigest()})
                continue
            if case.startswith("withdrawal-") and name == "switch":
                episode = deepcopy(approved[target])
            legacy, rendered = [], {channel: {} for channel in ("producer", "app", *evidence.PROVIDERS)}
            for client, channels in plan["clients"].items():
                for channel, state in rendered.items():
                    wanted = channels[channel].value
                    if not wanted and case != "upgrade":
                        continue
                    if not wanted and channel in ("app", "producer"):
                        continue
                    before = previous.get((client, channel))
                    if case == "section-unavailable" and channel in evidence.PROVIDERS and name == "third-party" and client == target:
                        wanted = "withdrawn"
                    state[client] = self.figures(client, wanted, before)
                signal = channels["receipt"].value
                old = approved.get(client)
                if signal in {"current-approval", "initial-approval", "approved"} and (
                        not old or old["allowed"] is False or signal == "approved"):
                    position += 1
                    approved[client] = {"allowed": True, "publication_id": position, "withdrawal_sequence":
                                        (old or {}).get("withdrawal_sequence", 0), "generation": 1}
                if signal == "deny" and old:
                    approved[client] = dict(old, allowed=False, withdrawal_sequence=old["withdrawal_sequence"] + 1)

            if case == "upgrade":
                phases = {client: expectations.legacy_phase(name, client) for client in self.clients}
                for client, phase in phases.items():
                    if phase == "decided":
                        old = approved.get(client)
                        if old is None or name == "disable":
                            position += 1
                            allowed = name not in {"disable", "replace-account"}
                            approved[client] = {"allowed": allowed, "publication_id": position,
                                                "withdrawal_sequence": 0, "generation": 1}
                        if name == "disable":
                            for provider in evidence.PROVIDERS:
                                rendered[provider].pop(client, None)
                        continue
                    old = deepcopy(next(row for row in old_rows if row["client"] == client))
                    if "unconfirmed" in phase:
                        old.update(attribution_confirmed=False, plan=None)
                    if phase.endswith("failure"):
                        old["failure"] = "probe_failed"
                    legacy.append(old)
                    for provider in evidence.PROVIDERS:
                        rendered[provider][client] = deepcopy(old)
            withdrawal = case.startswith("withdrawal-")
            double_fault = fault in {"all-writes", "all-channels"}
            slots = {client: {"publication_id": 0, "withdrawal_sequence": 0, "state": 0}
                     for client in self.clients} if withdrawal else {}
            rule = plan["clients"][target]
            if episode and (rule["pending"].mode == "required" or rule["expired"].mode == "required"):
                slots[target] = {"publication_id": episode["publication_id"],
                                 "withdrawal_sequence": episode["withdrawal_sequence"] + 1,
                                 "state": 2 if rule["expired"].mode == "required" else 1}
            slot_digest = sha256(json.dumps(slots, sort_keys=True).encode()).hexdigest() if slots else "absent"
            bridge = [self.readback(fixture.SNAPSHOT, read_at, f"snapshot-{index}", legacy_readback=legacy),
                      self.readback(fixture.RECEIPTS, read_at, f"receipt-{index}" if approved else "absent",
                                    receipt_readback=deepcopy(approved)),
                      self.readback(fixture.FAULT, read_at, slot_digest, fault_readback=slots)]
            for client in self.clients:
                pending = self.readback(f"quota-pending-v1.{client}", read_at, "absent")
                if withdrawal and double_fault and episode and client == target and name not in {"recover", "confirm"}:
                    pending.update(source_sha256="journal-for-original-publication", bytes_match=False,
                                   channels=["deny"], error="injected-channel-failure")
                bridge.append(pending)
                item = approved.get(client)
                if item and item["allowed"]:
                    draft = f"quota-snapshot-v1.{client}.{item['publication_id']}.json"
                    bridge.append(self.readback(draft, read_at,
                                                "absent" if client == target and fault == "deny-write" and
                                                case.startswith("withdrawal-") and index > 0 and name != "confirm" else "draft"))
            fields["bridge"] = bridge

            producer = rendered["producer"]
            for client in self.clients:
                producer.setdefault(client, self.figures(client, "empty"))
            if case == "stopped" and name in {"past-reset", "past-identity-cutoff"}:
                producer["claude"] = self.figures("claude")
            projection, calls = self.source_projection(case, name, anchor + fixture.timedelta(seconds=seconds),
                                                       list(producer.values()))
            fields["producer"] = {"production_projection": {"presentation": projection},
                                  "fixture_time": (anchor + fixture.timedelta(seconds=seconds)).isoformat(),
                                  "observed": {"uptime_ns": at + 1}, "simulated_calls": calls}
            app = rendered["app"]
            rev = index + 1
            if name in {"comparison-timeout", "wal-uncommitted", "late"}:
                rev = records[index - 1]["app"]["desktop_revision"]
            if name == "wal-uncommitted":
                app = {r["client"]: deepcopy(r) for r in records[index - 1]["app"]["clients"]}
            elapsed = {"switch": 0, "readback-failure": 5, "before-restart": 590, "before-sleep": 570,
                       "sleep": 570, "after-sleep": 570, "before-limit": 599, "at-limit": 600, "after-limit": 601,
                       "after-restart": 10, "restart-limit": 600}.get(name, 0)
            ack_at = at + lag + self.ns // 20
            timing = {}
            if withdrawal and double_fault and name in expectations.PRE_LIMIT + expectations.LIMIT:
                timing[target] = {"elapsed": elapsed, "checked_at": ack_at / self.ns,
                                  "signalled": slots[target]["state"]}
            ack = dict(stamp(ack_at), **origin, step=index, action=effective, desktop_envelope=True,
                       quota_available=projection["available"],
                       full_refresh=expectations.full_refresh(case, index, name) or action == "restart",
                       core_epoch=1, desktop_revision=rev, windows={c: len(r["windows"]) for c, r in app.items()},
                       clients=list(app.values()), withdrawal_timing=timing)
            if active:
                fields["app"] = ack
            source = []
            fields.update(source_events=source, reload_events=[])
            if rule["reload"].value == "one-readback" or active and rule["reload"].mode == "forbidden":
                source.append(dict(origin, reload_observation="opened", reload_attempts=0, uptime_ns=at))
                if rule["reload"].value == "one-readback":
                    files = {row["file"]: row["source_sha256"] for row in bridge
                             if row["file"] in {fixture.SNAPSHOT, fixture.FAULT, fixture.RECEIPTS}}
                    intent = dict(origin, reload_intent=f"intent-{index}", source_files=files, uptime_ns=at + lag + 1)
                    request = dict(origin, reload_request=f"intent-{index}", reload_origin="production",
                                   uptime_ns=reload_at, destination_files=files, readback_uptime_ns=read_at)
                    source.extend([intent, request])
                    fields["reload_events"] = [request]
                source.append(dict(origin, reload_observation="closed", reload_attempts=len(source) - 1,
                                   uptime_ns=reload_at + 1))
                fields["reload_coverage"], fields["reload_window_events"] = fixture.reload_interval(fields, source)
            if action in {"quit", "suspend", "interrupt-approval"}:
                moment = stamp(at + 1)
                fields["process"] = {"confirmed": True, "host": host, "signal_at": stamp(at),
                                     "suspended" if action == "suspend" else "exit": moment}
            if action in {"lease-held", "lease-released"}:
                source.append(dict(origin, writer_lease=action.removeprefix("lease-"), uptime_ns=at + 1))
            if action == "late":
                source.append({"replayed_revision": rev - 1})
            if action == "comparison-timeout":
                source.extend([{"comparison_helper_blocked": "fixture"},
                               dict(stamp(at + 31 * self.ns + 1), **origin, comparison_transport_returned=True,
                                    comparison_started_continuous_ns=at + wall_skew + self.ns,
                                    comparison_finished_continuous_ns=at + wall_skew + 31 * self.ns,
                                    comparison_elapsed_ns=30 * self.ns, comparison_decoded=False)])
            if name in {"sleep", "after-lid"}:
                if name == "sleep":
                    first = stamp(at + self.ns)
                    last = dict(stamp(at + self.ns + 1), continuous_ns=first["continuous_ns"] + 60 * self.ns + 1)
                else:
                    first = dict(stamp(at - 3 * self.ns), continuous_ns=at - 3 * self.ns)
                    last = stamp(at - self.ns)
                begin = dict(first, **origin, kind="will-sleep", sleep_event="will-sleep", reload_attempts=0)
                end = dict(last, **origin, kind="did-wake", sleep_event="did-wake", reload_attempts=0)
                fields["sleep"] = {"start": begin, "end": end}
                if name == "after-lid":
                    fields["reload_coverage"], fields["reload_window_events"] = fixture.sleep_reload_interval(
                        fields["sleep"], [begin, end], records[index - 2]["app"])
            elif not active and rule["reload"].mode == "forbidden":
                source_kind = ("owned-host-suspended" if case == "stopped" and name not in {"quit", "after-quit"}
                               else "owned-host-exited")
                fields["quiet"] = dict(host, source=source_kind, opened=at + 1, closed=reload_at,
                                       observed=stamp(reload_at))
                fields["reload_coverage"], fields["reload_window_events"] = fixture.reload_interval(fields, source)
            if action == "restart":
                fields["launch"] = dict(host, started=stamp(at + 1), identified=stamp(at + 2))
            if name == "restart-after-20m":
                exited = records[index - 1]["process"]["exit"]["continuous_ns"]
                fields["downtime"] = {"elapsed_ns": fields["launch"]["started"]["continuous_ns"] - exited}
            if withdrawal and double_fault and active and name in expectations.PRE_LIMIT + expectations.LIMIT:
                operations = [("denyWrite", ""), ("draftRemove", target)]
                # all-writes keeps its delivered mark until it advances;
                # all-channels gets no delivered mark and keeps attempting it.
                if fault == "all-channels" or name in {"switch", "at-limit", "restart-limit"}:
                    operations.append(("faultWrite", target))
                for offset, (operation, client) in enumerate(operations, 1):
                    logged = at + offset * self.ns // 100
                    source.append(dict(origin, step=index, uptime_ns=logged, source_operation=operation, client=client))
                    if operation != "faultWrite" or fault == "all-channels":
                        source.append(dict(origin, step=index, uptime_ns=logged + self.ns // 1000,
                                           injected_failure=operation))
            pause = expectations.handoff_point(action)
            if pause:
                provider, point = pause
                stamped = {c: item for c, item in approved.items() if item["allowed"]}
                rows = [deepcopy(latest.get((target, provider), self.figures(target)))]
                if point == "before-lock":
                    stamped.pop(target, None)
                    rows = []
                # Started at step +2, withdrawal at +11, released at +20.
                self.sample(events, at + 2 * self.ns, index, provider, rows, stamped, point=point)
            elif not (case == "handoff-race" and name == "withdraw"):
                for provider in evidence.PROVIDERS:
                    display = rendered[provider]
                    has_legacy = [item["client"] for item in legacy]
                    sealed = {c: item for c, item in approved.items() if item["allowed"] and c in display
                              and display[c]["windows"] and c not in has_legacy
                              and not (episode and rule["expired"].mode == "required" and c == target)}
                    self.sample(events, at + lag + self.ns // 5, index, provider, list(display.values()), sealed,
                                legacy=has_legacy, locked=bool(sealed))
                    latest.update({(c, provider): row for c, row in display.items() if row["windows"]})
            for channel, shapes in rendered.items():
                previous.update({(c, channel): row for c, row in shapes.items() if row["windows"]})
        return steps, records, events

    def outcome(self, case, fixture_data, fault="none"):
        return evidence.collect_findings(case, fault, *fixture_data, teardown=self.teardown)

    def test_complete_evidence_through_every_scenario_and_fault(self):
        for case in json.loads(fixture.TIMELINE.read_bytes())["cases"]:
            for fault in fixture.FAULTS if case.startswith("withdrawal-") else ("none",):
                with self.subTest(case=case, fault=fault):
                    result = self.outcome(case, self.complete(case, fault), fault)
                    self.assertEqual((result.failures, result.missing), ([], []))

    def test_withdrawal_cannot_expire_after_only_sixty_observed_seconds(self):
        data = self.complete("withdrawal-failure", "all-writes")
        index = next(i for i, row in enumerate(data[0]) if row[0] == "at-limit")
        records = data[1]
        switch = records[1]["app"]
        ack = records[index]["app"]
        # A sampled counter with the claimed 600 seconds still inside the
        # nominal band has to agree with the physical 60-second interval.
        when = switch["uptime_ns"] + 60 * self.ns
        ack["uptime_ns"] = when
        ack["withdrawal_timing"]["claude"]["checked_at"] = when / self.ns
        observed = self.outcome("withdrawal-failure", data, "all-writes")
        self.assertIn(f"{index} at-limit: claude bounded production withdrawal counter", observed.failures)
        self.assertIn(f"{index} at-limit: claude expiry signal at its production budget", observed.failures)

    def test_restart_ledger_cannot_claim_twenty_minutes_from_twenty_seconds(self):
        data = self.complete("withdrawal-restart", "all-writes")
        index = next(i for i, row in enumerate(data[0]) if row[0] == "restart-after-20m")
        records = data[1]
        launch = records[index]["launch"]["started"]
        exit_at = records[index - 1]["process"]["exit"]
        for key in ("uptime_ns", "continuous_ns"):
            exit_at[key] = launch[key] - 20 * self.ns
        self.assertGreaterEqual(records[index]["downtime"]["elapsed_ns"], 1200 * self.ns)
        observed = self.outcome("withdrawal-restart", data, "all-writes")
        self.assertIn(f"{index} restart-after-20m: twenty minutes between verified exit and launch", observed.failures)
        records[index]["downtime"]["elapsed_ns"] = 20 * self.ns
        self.assertIn(f"{index} restart-after-20m: twenty minutes between verified exit and launch",
                      self.outcome("withdrawal-restart", data, "all-writes").failures)
        data = self.complete("withdrawal-restart", "all-writes")
        data[1][index]["downtime"]["elapsed_ns"] += 1
        self.assertIn(f"{index} restart-after-20m: twenty minutes between verified exit and launch",
                      self.outcome("withdrawal-restart", data, "all-writes").failures)

    @staticmethod
    def restart_clock_label(index):
        name = {4: "restart-after-20m", 5: "after-restart"}[index]
        return f"{index} {name}: claude bounded production withdrawal counter"

    def test_restart_carries_pending_slot_without_another_write(self):
        case, fault = "withdrawal-restart", "all-writes"
        data = self.complete(case, fault)
        records = data[1]
        first_mark = next(row for row in records[1]["bridge"] if row["file"] == fixture.FAULT)
        for stage in (4, 5):
            current = records[stage]
            source = current["source_events"]
            self.assertFalse(any(event.get("source_operation") == "faultWrite" for event in source))
            self.assertTrue(any(event.get("source_operation") == "draftRemove" and event.get("client") == "claude"
                                and event["pid"] == current["app"]["pid"] for event in source))
            slot = next(row for row in current["bridge"] if row["file"] == fixture.FAULT)
            self.assertEqual(slot["source_sha256"], first_mark["destination_sha256"])
            self.assertEqual(slot["destination_sha256"], first_mark["destination_sha256"])
        # An expired mark is a new delivery at the restarted deadline.
        self.assertTrue(any(event.get("source_operation") == "faultWrite" for event in records[6]["source_events"]))
        result = self.outcome(case, data, fault)
        self.assertEqual((result.failures, result.missing), ([], []))
        # If the follow-up does not retry again, the same new session has the
        # startup retry and the follow-up independently reads the bound slot.
        records[5]["source_events"] = []
        result = self.outcome(case, data, fault)
        self.assertEqual((result.failures, result.missing), ([], []))

    def test_restart_rejects_wrong_publication_sequence_or_readback(self):
        case, fault = "withdrawal-restart", "all-writes"
        for stage in (4, 5):
            for field in ("publication_id", "withdrawal_sequence", "destination_sha256", "expired_state",
                          "retained_receipt", "before_ack", "reported_signal"):
                with self.subTest(stage=stage, field=field):
                    data = self.complete(case, fault)
                    record = data[1][stage]
                    row = next(row for row in record["bridge"] if row["file"] == fixture.FAULT)
                    if field == "destination_sha256":
                        row[field] = "different-destination"
                    elif field == "expired_state":
                        row["fault_readback"]["claude"]["state"] = 2
                    elif field == "retained_receipt":
                        receipt = next(row for row in record["bridge"] if row["file"] == fixture.RECEIPTS)
                        receipt["receipt_readback"]["claude"]["publication_id"] += 1
                    elif field == "before_ack":
                        row["readback"]["uptime_ns"] = record["app"]["uptime_ns"] - 1
                    elif field == "reported_signal":
                        record["app"]["withdrawal_timing"]["claude"]["signalled"] = 0
                    else:
                        row["fault_readback"]["claude"][field] += 1
                    self.assertIn(self.restart_clock_label(stage), self.outcome(case, data, fault).failures)

    def test_restart_requires_new_ack_and_post_launch_clock(self):
        case, fault = "withdrawal-restart", "all-writes"
        for stage in (4, 5):
            with self.subTest(stage=stage):
                data = self.complete(case, fault)
                data[1][stage].pop("app")
                result = self.outcome(case, data, fault)
                self.assertIn(self.restart_clock_label(stage), result.missing)
                self.assertIn(f"{stage} {data[0][stage][0]}: App acknowledgement", result.missing)
                data = self.complete(case, fault)
                ack = data[1][stage]["app"]
                ack["withdrawal_timing"]["claude"]["elapsed"] = 590
                self.assertIn(self.restart_clock_label(stage), self.outcome(case, data, fault).failures)
        data = self.complete(case, fault)
        follow_up = data[1][5]
        follow_up["app"]["process_session"] = "other-session-same-pid"
        for event in follow_up["source_events"]:
            event["process_session"] = follow_up["app"]["process_session"]
        self.assertIn(self.restart_clock_label(5), self.outcome(case, data, fault).failures)

    def test_restart_needs_a_targeted_retry_in_the_new_session(self):
        case, fault = "withdrawal-restart", "all-writes"
        for mode in ("batch-only", "other-client", "older-pid", "older-session", "before-launch",
                     "after-ack", "wrong-step", "not-withdrawal", "missing-slot"):
            with self.subTest(mode=mode):
                data = self.complete(case, fault)
                for stage in (4, 5):
                    rec = data[1][stage]
                    retry = next(e for e in rec["source_events"] if e.get("source_operation") == "draftRemove")
                    if mode == "batch-only":
                        rec["source_events"].remove(retry)
                    elif mode == "other-client":
                        retry["client"] = "codex"
                    elif mode == "older-pid":
                        retry["pid"] = data[1][1]["app"]["pid"]
                    elif mode == "older-session":
                        retry["process_session"] = data[1][1]["app"]["process_session"]
                    elif mode == "before-launch":
                        retry["uptime_ns"] = data[1][4]["launch"]["started"]["uptime_ns"] - 1
                    elif mode == "after-ack":
                        retry["uptime_ns"] = data[1][5]["app"]["uptime_ns"] + 1
                    elif mode == "wrong-step":
                        retry["step"] = 1
                    elif mode == "not-withdrawal":
                        retry["source_operation"] = "faultWrite"
                    elif mode == "missing-slot":
                        rec["bridge"] = [row for row in rec["bridge"] if row["file"] != fixture.FAULT]
                result = self.outcome(case, data, fault)
                for stage in (4, 5):
                    self.assertIn(self.restart_clock_label(stage), result.missing)

    def test_all_channels_restart_still_needs_a_failed_slot_write_attempt(self):
        case, fault = "withdrawal-restart", "all-channels"
        data = self.complete(case, fault)
        for stage in (4, 5):
            rec = data[1][stage]
            self.assertTrue(any(event.get("source_operation") == "faultWrite" and event.get("client") == "claude"
                                for event in rec["source_events"]))
        complete = self.outcome(case, data, fault)
        self.assertEqual((complete.failures, complete.missing), ([], []))
        for stage in (4, 5):
            rec = data[1][stage]
            rec["source_events"] = [event for event in rec["source_events"] if event.get("source_operation") != "faultWrite"]
        observed = self.outcome(case, data, fault)
        for stage in (4, 5):
            self.assertIn(self.restart_clock_label(stage), observed.missing)

    def test_cold_upgrade_ack_is_missing_even_when_old_widget_reads_succeed(self):
        data = self.complete("upgrade")
        cold = 1
        self.assertEqual(data[0][cold][0], "cold")
        self.assertEqual({e["provider"] for e in data[2] if e["step"] == cold and e["stage"] == "returning"},
                         set(evidence.PROVIDERS))
        data[1][cold].pop("app")
        observed = self.outcome("upgrade", data)
        self.assertIn("1 cold: App acknowledgement", observed.missing)
        self.assertIn("1 cold: owned host launch and startup acknowledgement", observed.missing)
        self.assertNotIn("1 cold: codex destination legacy", observed.missing)
        data = self.complete("upgrade")
        data[1][cold]["app"]["desktop_envelope"] = False
        self.assertIn("1 cold: App acknowledgement", self.outcome("upgrade", data).failures)

    def test_each_live_ack_has_an_independent_missing_cell(self):
        cases = json.loads(fixture.TIMELINE.read_bytes())["cases"]
        for case in cases:
            fault = "all-writes" if case.startswith("withdrawal-") else "none"
            data = self.complete(case, fault)
            for index, (name, _, action) in enumerate(data[0]):
                if not expectations.expects_app_ack(case, name, action):
                    self.assertNotIn("app", data[1][index])
                    continue
                with self.subTest(case=case, step=name):
                    ack = data[1][index].pop("app")
                    try:
                        observed = self.outcome(case, data, fault)
                        self.assertIn(f"{index} {name}: App acknowledgement", observed.missing)
                    finally:
                        data[1][index]["app"] = ack

    def test_required_readbacks_cannot_be_replaced_by_provider_frames(self):
        variants = (
            ("i1", "none", "warm", "initial-approval", "first complete App and Widget publication"),
            ("i2", "none", "warm", "current-approval", "current receipt and its approved draft"),
            ("handoff-race", "none", "withdraw", "deny", "deny destination readback"),
            ("same-account-interrupt", "none", "restart", "approved", "approved destination readback"),
            ("stopped", "none", "after-quit", "retained", "retained destination readback"),
            ("key-reset", "none", "file-unreadable", "retained-denial", "retained-denial destination readback"),
            ("withdrawal-failure", "deny-write", "switch", "removed", "removed destination readback"),
            ("withdrawal-failure", "all-writes", "switch", "pending", "pending destination readback"),
            ("withdrawal-failure", "all-writes", "at-limit", "expired", "expired destination readback"),
            ("withdrawal-failure", "all-channels", "switch", "blocked", "blocked destination readback"),
        )
        tested = set()
        for case, fault, name, signal, label in variants:
            with self.subTest(case=case, fault=fault, signal=signal):
                data = self.complete(case, fault)
                index = next(i for i, row in enumerate(data[0]) if row[0] == name)
                plan = expectations.matrix(case, index, data[0][index], fault)
                client = plan["target"]
                self.assertEqual(plan["clients"][client]["receipt"].value, signal)
                tested.add(signal)
                rows = data[1][index]["bridge"]
                if signal == "removed":
                    rows[:] = [row for row in rows if not row["file"].startswith(f"quota-snapshot-v1.{client}.")]
                else:
                    file = fixture.FAULT if signal in {"pending", "expired", "blocked"} else fixture.RECEIPTS
                    rows[:] = [row for row in rows if row["file"] != file]
                observed = self.outcome(case, data, fault)
                self.assertIn(f"{index} {name}: {client} {label}", observed.missing)
                if signal == "expired":
                    self.assertIn(f"{index} {name}: {client} expiry signal at its production budget", observed.missing)
                if signal == "pending":
                    self.assertIn(f"{index} {name}: {client} pending slot for the original publication", observed.missing)
        registered = set()
        for case, steps in json.loads(fixture.TIMELINE.read_bytes())["cases"].items():
            for fault in fixture.FAULTS if case.startswith("withdrawal-") else ("none",):
                for index, step in enumerate(steps):
                    plan = expectations.matrix(case, index, step, fault)
                    registered.update(cell.expectation.value for cell in
                                      expectations.observation_cells(case, index, step, fault, plan)
                                      if cell.channel == "receipt" and cell.expectation.mode == "required")
        self.assertEqual(registered, tested)

    def test_normal_fault_slot_and_missing_draft_do_not_substitute_for_receipts(self):
        for name, label in (("switch", "pending slot for the original publication"),
                            ("at-limit", "expiry signal at its production budget")):
            data = self.complete("withdrawal-failure", "all-writes")
            index = next(i for i, row in enumerate(data[0]) if row[0] == name)
            slot = next(row for row in data[1][index]["bridge"] if row["file"] == fixture.FAULT)
            slot["fault_readback"]["claude"] = {"publication_id": 0, "withdrawal_sequence": 0, "state": 0}
            self.assertIn(f"{index} {name}: claude {label}",
                          self.outcome("withdrawal-failure", data, "all-writes").missing)
        data = self.complete("codex")
        rows = data[1][0]["bridge"]
        rows[:] = [item for item in rows if not item["file"].startswith("quota-snapshot-v1.codex.")]
        self.assertIn("0 matched: codex first complete App and Widget publication", self.outcome("codex", data).missing)

    def test_required_artifact_and_event_receipts_stay_missing_with_other_evidence(self):
        examples = (
            ("i1", "warm", "bridge", "desktop-snapshot-v1.json bridge readback"),
            ("stopped", "quit", "process", "owned host quit observed"),
            ("stopped", "suspend", "process", "owned host suspend observed"),
            ("same-account-interrupt", "interrupt", "process", "owned host interrupt-approval observed"),
            ("upgrade", "cold", "launch", "owned host launch and startup acknowledgement"),
            ("upgrade", "lease-held", "source_events", "writer lease held"),
            ("upgrade", "lease-released", "source_events", "writer lease released"),
            ("read-failure", "comparison-timeout", "source_events", "timed out without advancing desktop revision"),
            ("upgrade", "no-windows", "reload_events", "codex one production reload for its bridged publication"),
            ("upgrade", "no-windows", "source_events", "codex one production reload for its bridged publication"),
            ("upgrade", "no-windows", "reload_coverage", "codex one production reload for its bridged publication"),
            ("stopped", "after-suspend", "quiet", "more than ten minutes stopped"),
        )
        for case, name, field, label in examples:
            with self.subTest(case=case, step=name, field=field):
                data = self.complete(case)
                index = next(i for i, row in enumerate(data[0]) if row[0] == name)
                data[1][index].pop(field)
                self.assertIn(f"{index} {name}: {label}", self.outcome(case, data).missing)
        data = self.complete("upgrade")
        data[1][1]["app"]["pid"] += 1
        self.assertIn("1 cold: owned host launch and startup acknowledgement",
                      self.outcome("upgrade", data).failures)
        data = self.complete("withdrawal-restart", "all-writes")
        for stage in (4, 5):
            data[1][stage]["source_events"] = []
        self.assertIn("5 after-restart: claude bounded production withdrawal counter",
                      self.outcome("withdrawal-restart", data, "all-writes").missing)
        for stage in ("requested", "sealed", "returning"):
            with self.subTest(provider_receipt=stage):
                data = self.complete("i1")
                data[2][:] = [e for e in data[2] if not (e["step"] == 1 and e["provider"] == "snapshot" and e["stage"] == stage)]
                result = self.outcome("i1", data)
                self.assertIn("1 warm: claude first complete App and Widget publication", result.missing)
                self.assertIn("1 warm: claude snapshot figures", result.missing)

    def test_each_counter_stage_rejects_claims_above_its_observed_time(self):
        for case in ("withdrawal-failure", "withdrawal-restart"):
            data = self.complete(case, "all-writes")
            covered = set()
            for i, (name, _, _) in enumerate(data[0]):
                if name not in expectations.PRE_LIMIT + expectations.LIMIT:
                    continue
                modified = deepcopy(data)
                records = modified[1]
                ack = records[i if name != "stop-before-limit" else i - 1]["app"]
                claim = ack["withdrawal_timing"]["claude"]
                if name in {"restart-after-20m", "after-restart"}:
                    claim["elapsed"] = 590
                elif name == "switch":
                    claim["elapsed"] = 60
                else:
                    start = records[4 if name == "restart-limit" else 1]["app"]["uptime_ns"]
                    claim["checked_at"] = (start + 1) / self.ns
                with self.subTest(case=case, stage=name):
                    observed = self.outcome(case, modified, "all-writes")
                    self.assertIn(f"{i} {name}: claude bounded production withdrawal counter", observed.failures)
                    covered.add(name)
            self.assertNotEqual(covered, set())

    def test_physical_stopped_intervals_need_more_than_ten_minutes(self):
        for name in ("after-quit", "after-suspend", "after-lid"):
            for seconds in (20, 600):
                with self.subTest(step=name, actual_seconds=seconds):
                    data = self.complete("stopped")
                    index = next(i for i, row in enumerate(data[0]) if row[0] == name)
                    frame = data[1][index]
                    if name == "after-lid":
                        begin, end = (frame["sleep"][key] for key in ("start", "end"))
                        end["continuous_ns"] = begin["continuous_ns"] + (end["uptime_ns"] - begin["uptime_ns"]) + seconds * self.ns
                    else:
                        kind = "exit" if name == "after-quit" else "suspended"
                        endpoint = data[1][index - 1]["process"][kind]
                        end = frame["quiet"]["observed"]
                        endpoint["continuous_ns"] = end["continuous_ns"] - seconds * self.ns
                        endpoint["uptime_ns"] = end["uptime_ns"] - seconds * self.ns
                    self.assertIn(f"{index} {name}: more than ten minutes stopped", self.outcome("stopped", data).failures)

    def test_reboot_or_different_owned_process_cannot_align_stop_and_start(self):
        for field, replacement in (("boot_session", "new-boot"), ("continuous_ns", 0)):
            data = self.complete("withdrawal-restart")
            index = 4
            data[1][index]["launch"]["started"][field] = replacement
            self.assertIn("4 restart-after-20m: twenty minutes between verified exit and launch",
                          self.outcome("withdrawal-restart", data).failures)
        data = self.complete("stopped")
        data[1][2]["quiet"]["version"] += 1
        self.assertIn("2 after-quit: more than ten minutes stopped", self.outcome("stopped", data).failures)

    def test_sleep_comparison_and_barrier_use_measured_intervals(self):
        data = self.complete("withdrawal-failure", "all-writes")
        sleeper = data[1][4]["sleep"]
        begin, end = sleeper["start"], sleeper["end"]
        end["continuous_ns"] = begin["continuous_ns"] + end["uptime_ns"] - begin["uptime_ns"]
        self.assertIn("5 after-sleep: pre-deadline sleep paused withdrawal budget",
                      self.outcome("withdrawal-failure", data, "all-writes").failures)
        data = self.complete("read-failure")
        index = next(i for i, row in enumerate(data[0]) if row[0] == "comparison-timeout")
        event = next(e for e in data[1][index]["source_events"] if e.get("comparison_transport_returned"))
        event["comparison_finished_continuous_ns"] = event["comparison_started_continuous_ns"] + self.ns
        self.assertIn(f"{index} comparison-timeout: timed out without advancing desktop revision",
                      self.outcome("read-failure", data).failures)
        data = self.complete("handoff-race")
        visit = [e for e in data[2] if e["sample"] == "1-snapshot"]
        phase = next(e for e in visit if e["stage"] == "before-lock")
        released = next(e for e in visit if e["stage"] == "released")
        released["uptime_ns"] = phase["uptime_ns"] + 31 * self.ns
        data[1][4]["step"]["uptime_ns"] = released["uptime_ns"] + self.ns
        sealed = next(e for e in visit if e["stage"] == "sealed")
        sealed.update(uptime_ns=released["uptime_ns"] + 1, authorized_uptime_ns=released["uptime_ns"] + 1)
        next(e for e in visit if e["stage"] == "returning")["uptime_ns"] = released["uptime_ns"] + 2
        self.assertIn("1 snapshot-before-lock: linked barrier release and authorization", self.outcome("handoff-race", data).failures)

    def test_ordinary_deadlines_follow_step_readback_and_wall_timestamps(self):
        data = self.complete("i1")
        name = "claude producer figures"
        window = data[1][1]
        late = window["step"]["uptime_ns"] + 181 * self.ns
        window["producer"]["observed"]["uptime_ns"] = late
        next(r for r in window["bridge"] if r["file"] == fixture.SNAPSHOT)["readback"]["uptime_ns"] = late
        window["app"]["uptime_ns"] = late
        window["views"][0]["to_wall_ns"] += 181 * self.ns
        observed = self.outcome("i1", data)
        for label in (name, "App acknowledgement", "claude App figures and revision",
                      "desktop-snapshot-v1.json bridge readback", "menu-bar newly-observed observed figure"):
            self.assertIn(f"1 warm: {label}", observed.failures)
        data = self.complete("upgrade")
        release = next(i for i, row in enumerate(data[0]) if row[0] == "lease-released")
        releasing = next(event for event in data[1][release]["source_events"] if "writer_lease" in event)
        holding = next(event for event in data[1][release - 1]["source_events"] if "writer_lease" in event)
        holding["uptime_ns"] = releasing["uptime_ns"] + 1
        self.assertIn(f"{release} lease-released: writer lease released", self.outcome("upgrade", data).failures)
        data = self.complete("stopped")
        process = data[1][1]["process"]
        process["signal_at"]["uptime_ns"] = process["exit"]["uptime_ns"] + 1
        self.assertIn("1 quit: owned host quit observed", self.outcome("stopped", data).failures)

    def test_quiet_interval_cannot_substitute_for_active_host_journal(self):
        data = self.complete("withdrawal-failure", "all-writes")
        index = 1
        record = data[1][index]
        at = record["step"]["uptime_ns"]
        record["source_events"] = []
        record["quiet"] = {"source": "owned-host-exited", "pid": record["app"]["pid"], "version": 1,
                           "opened": at + self.ns, "closed": at + 2 * self.ns}
        record["reload_coverage"], record["reload_window_events"] = fixture.reload_interval(record, [])
        self.assertIn("1 switch: claude production reload during switch",
                      self.outcome("withdrawal-failure", data, "all-writes").missing)
        data = self.complete("stopped")
        after_lid = data[1][5]
        after_lid["sleep"]["end"]["reload_attempts"] += 1
        after_lid["reload_coverage"], after_lid["reload_window_events"] = fixture.sleep_reload_interval(
            after_lid["sleep"], [], data[1][3]["app"])
        self.assertIn("5 after-lid: claude production reload during after-lid", self.outcome("stopped", data).missing)

    def test_expiry_readback_cannot_precede_the_expiry_acknowledgement(self):
        data = self.complete("withdrawal-failure", "all-writes")
        index = 7
        frame = data[1][index]
        ack = frame["app"]
        ack["withdrawal_timing"]["claude"]["checked_at"] = (ack["uptime_ns"] - 1) / self.ns
        next(row for row in frame["bridge"] if row["file"] == fixture.FAULT)["readback"]["uptime_ns"] = ack["uptime_ns"] - 1
        result = self.outcome("withdrawal-failure", data, "all-writes")
        self.assertIn("7 at-limit: claude expiry signal at its production budget", result.failures)

    def test_suspension_requires_a_stopped_owned_process_and_sample_clock_requires_one_pid(self):
        with patch.object(fixture, "recorded_process", return_value=False):
            self.assertFalse(fixture.owned_host_is_quiet({"pid": 70}, True))
            self.assertTrue(fixture.owned_host_is_quiet({"pid": 70}, False))
        data = self.complete("i1")
        sample = next(event for event in data[2] if event["step"] == 1 and event["provider"] == "snapshot"
                      and event["stage"] == "returning")
        sample["pid"] += 1
        self.assertIn("1 warm: claude first complete App and Widget publication", self.outcome("i1", data).failures)

    def test_lock_before_zero_windows_and_distinct_fresh_samples(self):
        data = self.complete("handoff-race")
        result = self.outcome("handoff-race", data)
        self.assertFalse(any("snapshot-before-lock" in line for line in result.failures + result.missing))
        data[2][:] = [event for event in data[2] if not (
            event["step"] == 3 and event["provider"] == "timeline")]
        self.assertIn("3 release-snapshot: claude fresh timeline after barrier release", self.outcome("handoff-race", data).missing)
        bad = next(event for event in data[2] if event["step"] == 1 and event["stage"] == "sealed")
        prior = next(event for event in data[2] if event["step"] == 0 and event["stage"] == "sealed")
        bad.update(entries=prior["entries"], publications=prior["publications"])
        data[2][:] = [event for event in data[2] if event["sample"] != bad["sample"] or event["stage"] != "returning"]
        self.assertTrue(any("sealed old claude" in line for line in self.outcome("handoff-race", data).failures))

    def test_missing_healthy_cadence_de_reaches_collection(self):
        data = self.complete("healthy-cadence")
        index = next(i for i, step in enumerate(data[0]) if step[0] == "reset")
        record = data[1][index]["producer"]["production_projection"]["presentation"]
        week = next(c for c in record["clients"] if c["client"] == "claude")["windows"][1]
        week["display"].pop("expected_update_at")
        name = f"{index} reset: claude producer specialized readback"
        self.assertIn(name, self.outcome("healthy-cadence", data).missing)
        week["display"]["expected_update_at"] = "2026-10-12T10:39:00Z"
        self.assertIn(name, self.outcome("healthy-cadence", data).failures)

    def test_cold_empty_requires_timed_destination_absence(self):
        data = self.complete("i1")
        case = "0 cold: claude snapshot empty"
        self.assertNotIn(case, self.outcome("i1", data).missing)
        claimed = deepcopy(data)
        rows = claimed[1][0]["bridge"]
        item = {"allowed": True, "publication_id": 5, "withdrawal_sequence": 1}
        next(row for row in rows if row["file"] == fixture.RECEIPTS)["receipt_readback"] = {"claude": item}
        next(row for row in rows if row["file"] == fixture.RECEIPTS)["destination_sha256"] = "receipt"
        rows.append(self.readback("quota-snapshot-v1.claude.5.json", rows[0]["readback"]["uptime_ns"]))
        self.assertIn(case, self.outcome("i1", claimed).failures)
        rows = data[1][0]["bridge"]
        rows[:] = [row for row in rows if row["file"] != fixture.RECEIPTS]
        self.assertIn(case, self.outcome("i1", data).missing)

    def test_first_publication_gate_and_collector_share_request_and_return_bounds(self):
        good = self.complete("i1")
        label = "1 warm: claude first complete App and Widget publication"
        for stage, shift in (("requested", -30 * self.ns), ("sealed", 300 * self.ns),
                             ("returning", 300 * self.ns)):
            data = deepcopy(good)
            victim = next(row for row in data[2] if row["step"] == 1 and row["provider"] == "snapshot"
                          and row["stage"] == stage)
            victim["uptime_ns"] += shift
            self.assertIn(label, self.outcome("i1", data).failures)
        data = deepcopy(good)
        data[2][:] = [row for row in data[2] if row["step"] != 1 or row["stage"] != "returning"]
        self.assertIn(label, self.outcome("i1", data).missing)

    def test_old_archive_and_codex_clear_hint_are_independent(self):
        data = self.complete("upgrade")
        missing = deepcopy(data)
        missing[1][0].pop("legacy_archive")
        self.assertIn("1 cold: codex destination legacy", self.outcome("upgrade", missing).missing)
        tampered = deepcopy(data)
        tampered[1][0]["legacy_archive"] += b" "
        self.assertIn("0 old: prelaunch isolated old-bundle and read-time evidence", self.outcome("upgrade", tampered).failures)
        index = next(i for i, step in enumerate(data[0]) if step[0] == "no-windows")
        current = next(c for c in data[1][index]["bridge"][0]["legacy_readback"] if c["client"] == "codex")
        current["failure"] = "probe_failed"
        self.assertIn(f"{index} no-windows: codex destination legacy-cleared", self.outcome("upgrade", data).failures)
        current["failure"] = None
        current["windows"][0]["observed_at"] = "2026-10-12T10:50:00Z"
        self.assertIn(f"{index} no-windows: codex destination legacy-cleared", self.outcome("upgrade", data).failures)
        data[1][index]["reload_events"] = []
        self.assertIn(f"{index} no-windows: codex one production reload for its bridged publication",
                      self.outcome("upgrade", data).missing)
        data = self.complete("upgrade")
        producers = data[1][index]["producer"]["production_projection"]["presentation"]["clients"]
        next(row for row in producers if row["client"] == "codex")["identity"]["email_masked"] = "f***b@example.test"
        self.assertIn(f"{index} no-windows: codex producer specialized readback", self.outcome("upgrade", data).failures)

    def test_unaffected_upgrade_peer_compares_to_archive_after_an_earlier_changed_frame(self):
        data = self.complete("upgrade")
        index = next(i for i, step in enumerate(data[0]) if step[0] == "one-client")
        for step in (index - 1, index):
            peer = next(c for c in data[1][step]["bridge"][0]["legacy_readback"] if c["client"] == "antigravity")
            peer["windows"][0]["observed_at"] = "2026-10-12T10:55:00Z"
        self.assertIn(f"{index} one-client: antigravity destination legacy", self.outcome("upgrade", data).failures)

    def test_route_actor_and_peer_authorization(self):
        data = self.complete("section-unavailable")
        index = next(i for i, step in enumerate(data[0]) if step[0] == "unknown-route")
        producer = data[1][index]["producer"]["production_projection"]["presentation"]
        agy = next(c for c in producer["clients"] if c["client"] == "antigravity")
        agy["applicable_reason"] = None
        peer = next(row for row in data[1][index]["bridge"] if row["file"] == fixture.RECEIPTS)
        peer["receipt_readback"]["codex"]["allowed"] = False
        result = self.outcome("section-unavailable", data)
        self.assertIn(f"{index} unknown-route: antigravity producer route-unknown", result.failures)
        self.assertIn(f"{index} unknown-route: codex retained destination readback", result.failures)

    def test_negative_reload_needs_closed_window_without_an_unlogged_attempt(self):
        index, start = 1, 100 * self.ns
        session = {"pid": 9, "process_session": "a"}
        opened = dict(session, reload_observation="opened", uptime_ns=start + 1, reload_attempts=0)
        closed = dict(session, reload_observation="closed", uptime_ns=start + 4, reload_attempts=0)
        fields = {"step": {"uptime_ns": start}, "app": dict(session, uptime_ns=start + 2),
                  "bridge": [self.readback(fixture.RECEIPTS, start + 3)], "source_events": [opened, closed]}
        coverage, rows = fixture.reload_interval(fields, fields["source_events"])
        self.assertIs(evidence.absence_proof(rows, coverage)[0], False)
        closed["reload_attempts"] = 1
        coverage, rows = fixture.reload_interval(fields, fields["source_events"])
        self.assertIsNone(evidence.absence_proof(rows, coverage)[0])
        data = self.complete("withdrawal-failure", "all-writes")
        record = data[1][index]
        record.pop("reload_coverage")
        label = "1 switch: claude production reload during switch"
        self.assertIn(label, self.outcome("withdrawal-failure", data, "all-writes").missing)
        record["reload_window_events"] = [{"reload_intent": "unexpected"}]
        self.assertIn(label, self.outcome("withdrawal-failure", data, "all-writes").failures)


class RollbackTests(unittest.TestCase):
    def test_partial_registration_rolls_back_both_paths_independently(self):
        root = Path("/private/tmp/private-fixture")
        app = root / "AgentDeck.app"
        commands = []
        manifest = {"registration": {}}

        def native(*args, **kwargs):
            commands.append(args[:2])
            if args[:2] in ((fixture.PLUGIN, "-a"), (fixture.PLUGIN, "-r")):
                raise OSError("simulated PlugInKit failure")

        with patch.object(fixture, "register"), patch.object(fixture, "store_manifest"), \
                patch.object(fixture, "verify_registered_bundle", return_value=app), patch.object(fixture, "run", side_effect=native):
            with self.assertRaisesRegex(OSError, "simulated PlugInKit failure"):
                fixture.activate_fixture(root, manifest, app)
        self.assertEqual(commands, [(fixture.LSREGISTER, "-f"), (fixture.PLUGIN, "-a"),
                                    (fixture.PLUGIN, "-r"), (fixture.LSREGISTER, "-u")])
        self.assertEqual(manifest["registration"], {"launch_services": "rolled_back", "pluginkit": "attempted"})
        self.assertIn("pluginkit", manifest["cleanup_errors"][0])

    def test_pid_proof_failure_terminates_direct_child_only(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as temporary:
            root = Path(temporary)
            (root / "events").mkdir()
            app = root / "AgentDeck.app"
            manifest = {"run": "abc123def456", "bundle": fixture.ID_PREFIX + "abc123def456"}
            process = Mock(pid=1234, returncode=-15)
            process.poll.return_value = None
            with patch.object(fixture, "checked_run", return_value=manifest), \
                    patch.object(fixture, "verify_registered_bundle", return_value=app), \
                    patch.object(fixture, "hosts", return_value=[]), patch.object(fixture, "register"), \
                    patch.object(fixture, "store_manifest"), patch.object(fixture, "process_version", return_value=None), \
                    patch.object(fixture.subprocess, "Popen", return_value=process):
                with self.assertRaisesRegex(RuntimeError, "proc"):
                    fixture.launch(root, manifest)
            process.terminate.assert_called_once_with()
            process.wait.assert_called_once_with(timeout=3)
            process.kill.assert_not_called()
            self.assertEqual(manifest["launch_rollback"], {"pid": 1234, "returncode": -15})


class ArtifactTests(unittest.TestCase):
    def test_verified_import_archives_immutable_private_bytes(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as directory:
            root = Path(directory).resolve()
            run = root / "new"
            old = root / "old"
            group = root / "group"
            for leaf in (run / "events", run / "home/app-group", old / "events", group):
                leaf.mkdir(parents=True, mode=0o700)
            shot = old / "events" / "screen.png"
            shot.write_bytes(b"\x89PNG\r\n\x1a\nsynthetic header")
            data = b'{ "schema_version": 1, "subscription": {"clients": []} }\n'
            manifest = {"scenario": "upgrade", "step": -1, "group": str(group),
                        "home_files": {}, "group_files": {}}
            args = fixture.argparse.Namespace(
                result="matches", view="last-delivered", surface="small", from_ns=5, to_ns=6,
                screenshot=str(shot), old_revision="a" * 40, old_sha256="b" * 64,
                old_read_time="2026-10-12T10:35:00Z", old_run=str(old), old_receipt="receipt",
                old_snapshot=None,
            )
            with patch.object(fixture, "import_legacy", return_value=(data, {
                    "snapshot_sha256": sha256(data).hexdigest(), "captured_at_ns": 6})), \
                    patch.object(fixture, "store_manifest"):
                fixture.native_observe(run, manifest, args)
            archive = run / "events" / fixture.LEGACY_ARCHIVE
            target = group / fixture.SNAPSHOT
            self.assertEqual(fixture.read(archive), data)
            self.assertEqual(archive.stat().st_mode & 0o777, 0o600)
            self.assertEqual(fixture.read(target), data)
            fixture.replace(target, b"new", fixture.file_id(target, False))
            self.assertEqual(fixture.read(archive), data)

    def test_missing_and_mismatched_build_receipts_refuse_each_native_input(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as temporary:
            root = Path(temporary).resolve()
            app = root / "AgentDeck.app"
            paths = [app / "Contents/MacOS/AgentDeck",
                     app / "Contents/PlugIns/AgentDeckWidget.appex/Contents/MacOS/AgentDeckWidget",
                     app / "Contents/Helpers/agentdeck"]
            for index, path in enumerate(paths):
                path.parent.mkdir(parents=True)
                path.write_bytes(f"fresh {index}".encode())
            receipt = root / "build.json"
            revision = "1" * 40
            with self.assertRaisesRegex(RuntimeError, "Missing fixture file"):
                fixture.check_build_receipt(app, revision, receipt)
            fixture.new_json(receipt, fixture.build_facts(app, revision))
            self.assertEqual(fixture.check_build_receipt(app, revision, receipt)["candidate"], revision)
            for file in paths:
                with self.subTest(file=file.name):
                    data = file.read_bytes()
                    file.write_bytes(data + b" stale")
                    try:
                        with self.assertRaisesRegex(RuntimeError, "same candidate build receipt"):
                            fixture.check_build_receipt(app, revision, receipt)
                    finally:
                        file.write_bytes(data)


    def test_unproven_old_input_never_opens_a_snapshot_or_image(self):
        from types import SimpleNamespace
        with tempfile.TemporaryDirectory(dir="/private/tmp") as temporary:
            root = Path(temporary)
            (root / "events").mkdir()
            args = SimpleNamespace(from_ns=1, to_ns=2, view="last-delivered", result="matches",
                                   screenshot="/untrusted/old.png", old_snapshot="/untrusted/snapshot.json",
                                   old_read_time="2026-10-12T10:35:00Z", old_run=None, old_receipt=None,
                                   old_revision="a" * 40, old_sha256="b" * 64, surface="small")
            manifest = {"scenario": "upgrade", "step": -1}
            with patch.object(fixture, "read_legacy_snapshot", side_effect=AssertionError("untrusted snapshot opened")):
                fixture.native_observe(root, manifest, args)
            record = fixture.document(root / "events/000-upgrade.json")
            self.assertEqual(record["provenance"], "missing")
            self.assertFalse(list((root / "events").glob("*.png")))
            self.assertFalse((root / "home/app-group/desktop-snapshot-v1.json").exists())

    def test_old_export_binds_root_identity_digest_and_capture_window(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as temporary:
            root = Path(temporary)
            (root / "events").mkdir()
            lock = root / fixture.LOCK
            lock.touch(mode=0o600)
            manifest = {"lock": fixture.file_id(lock, False), "candidate": "a" * 40, "digest": "b" * 64}
            receipt = root / "events/legacy-export-a1b2c3d4e5f6.json"
            value = {"run": "abc123def456", "root_id": {"device": 7, "inode": 8},
                     "bundle": fixture.ID_PREFIX + "abc123def456", "snapshot_sha256": "sample"}
            fixture.new_json(receipt, dict(value, captured_at_ns=120))
            with patch.object(fixture, "checked_run", return_value=manifest), \
                    patch.object(fixture, "verified_legacy_source", return_value=(b"synthetic", value)), \
                    patch.object(fixture.time, "time_ns", return_value=121):
                result, signal = fixture.import_legacy(root, receipt, "a" * 40, "b" * 64, 100, 110)
                self.assertEqual(result, b"synthetic")
                self.assertEqual(signal["root_id"], value["root_id"])
                with self.assertRaisesRegex(RuntimeError, "capture window"):
                    fixture.import_legacy(root, receipt, "a" * 40, "b" * 64, 100, 122)
                with self.assertRaisesRegex(RuntimeError, "Old candidate"):
                    fixture.import_legacy(root, receipt, "a" * 40, "c" * 64, 100, 110)
                with patch.object(fixture, "verified_legacy_source", return_value=(b"changed", dict(value, snapshot_sha256="changed"))):
                    with self.assertRaisesRegex(RuntimeError, "does not match"):
                        fixture.import_legacy(root, receipt, "a" * 40, "b" * 64, 100, 110)
                with patch.object(fixture, "verified_legacy_source", return_value=(b"synthetic", dict(value, root_id={"device": 7, "inode": 9}))):
                    with self.assertRaisesRegex(RuntimeError, "does not match"):
                        fixture.import_legacy(root, receipt, "a" * 40, "b" * 64, 100, 110)

    def test_old_snapshot_import_preserves_exact_bytes_and_rejects_links(self):
        with tempfile.TemporaryDirectory(dir="/private/tmp") as temporary:
            root = Path(temporary).resolve()
            raw = b'{"schema_version":1,"subscription":{"generated_at":"original"}}\n'
            source = root / "isolated-old.json"
            source.write_bytes(raw)
            self.assertEqual(fixture.read_legacy_snapshot(source), raw)
            copy = root / "link"
            copy.symlink_to(source)
            with self.assertRaisesRegex(RuntimeError, "physical"):
                fixture.read_legacy_snapshot(copy)
            source.write_bytes(b'{"schema_version":1}')
            with self.assertRaisesRegex(RuntimeError, "old Widget snapshot"):
                fixture.read_legacy_snapshot(source)


if __name__ == "__main__":
    unittest.main(verbosity=2)
