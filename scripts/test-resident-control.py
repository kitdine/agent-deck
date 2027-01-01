#!/usr/bin/env python3
"""Focused tests for the macOS CLI control harness."""
from contextlib import closing, ExitStack, nullcontext, redirect_stdout
import fcntl
import hashlib
import io
import itertools
import json
import os
import pwd
from pathlib import Path
from types import SimpleNamespace
import signal
import socket
import sqlite3
import struct
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import patch


SCRIPT = Path(os.environ.get("RESIDENT_TEST_SCRIPT", Path(__file__).with_name("test-resident.sh")))
SOURCE = SCRIPT.read_text().split("<<'PY'\n", 1)[1].rsplit("\nPY", 1)[0]
HARNESS = {"__name__": "resident_control"}
exec(compile(SOURCE, str(SCRIPT), "exec"), HARNESS)
DARWIN = sys.platform == "darwin"


@unittest.skipUnless(DARWIN, "Darwin control measurement")
class ControlTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(subprocess.check_output(
            ["/usr/bin/mktemp", "-d", "/private/tmp/ad-r.XXXXXX"], text=True).strip())
        self.addCleanup(HARNESS["shutil"].rmtree, self.root)
        self.home = self.root / "input/home"
        self.home.mkdir(mode=0o700, parents=True)
        self.work = self.root / "m"
        self.work.mkdir(mode=0o700)

    def test_refuses_each_external_effective_path(self):
        env = HARNESS["isolated_env"]
        for label, path in [
            ("TMPDIR", self.work / "tmp"),
            ("AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", self.work / "account"),
            ("AGENTDECK_STATE_DIR", self.home / ".agentdeck"),
            ("CODEX_HOME", self.home / ".codex"),
            ("CLAUDE_CONFIG_DIR", self.home / ".claude"),
            ("XDG_DATA_HOME", self.home / ".local/share"),
        ]:
            with self.subTest(label=label), tempfile.TemporaryDirectory(dir="/private/tmp") as other:
                target = Path(other)
                path.parent.mkdir(parents=True, exist_ok=True)
                if path.is_dir():
                    path.rmdir()
                path.symlink_to(target, target_is_directory=True)
                try:
                    with self.assertRaisesRegex(HARNESS["Refusal"], f"isolation: {label}"):
                        env(self.root, self.home, self.work, "UTC")
                    self.assertEqual(list(target.iterdir()), [])
                finally:
                    path.unlink()

    def test_rejects_real_and_symlink_run_roots(self):
        with self.assertRaises(HARNESS["Refusal"]):
            HARNESS["run_root"](Path.home())
        alias = Path(subprocess.check_output(
            ["/usr/bin/mktemp", "-d", "/private/tmp/ad-r.XXXXXX"], text=True).strip())
        alias.rmdir()
        alias.symlink_to(self.root, target_is_directory=True)
        try:
            with self.assertRaisesRegex(HARNESS["Refusal"], "run root"):
                HARNESS["run_root"](alias)
        finally:
            alias.unlink()

    def test_input_inventory_rejects_links_and_containers(self):
        source = self.home / "source"
        source.write_bytes(b"sample")
        fixtures = self.home / "fixtures"
        fixtures.mkdir()
        operations = (
            (lambda path: path.symlink_to(source), "link"),
            (lambda path: os.link(source, path), "hard"),
            (lambda path: os.mkfifo(path), "fifo"),
            (lambda path: path.mkdir(), "AgentDeck.app"),
        )
        for make, name in operations:
            with self.subTest(name=name):
                path = fixtures / name
                make(path)
                try:
                    with self.assertRaisesRegex(HARNESS["Refusal"], "unsafe input entry"):
                        HARNESS["input_digest"](self.home)
                finally:
                    if name.endswith(".app"):
                        path.rmdir()
                    else:
                        path.unlink()

    def test_each_trial_restores_state_and_keeps_source_inode_after_failure(self):
        source = self.home / ".codex" / "fixture.jsonl"
        source.parent.mkdir()
        source.write_bytes(b"initial\n")
        state = self.home / ".agentdeck"
        state.mkdir()
        (state / "seed").write_bytes(b"frozen")
        before = source.stat()
        identity = HARNESS["input_digest"](self.home)
        original = self.work / "original-state"
        state.rename(original)
        args = SimpleNamespace(input_identity=identity, append=Path(".codex/fixture.jsonl"),
                               delta=b"pending\n")
        with self.assertRaisesRegex(RuntimeError, "fixture failure"):
            with (HARNESS["restored_inputs"](args, self.home, original),
                  HARNESS["appended_source"](args, self.home)):
                self.assertEqual(source.read_bytes(), b"initial\npending\n")
                (state / "seed").write_bytes(b"new")
                raise RuntimeError("fixture failure")
        self.assertFalse(state.exists())
        self.assertEqual((original / "seed").read_bytes(), b"frozen")
        self.assertEqual(source.read_bytes(), b"initial\n")
        self.assertEqual(source.stat().st_ino, before.st_ino)
        self.assertEqual(source.stat().st_mtime_ns, before.st_mtime_ns)
        with HARNESS["restored_inputs"](args, self.home, original):
            self.assertEqual((state / "seed").read_bytes(), b"frozen")

    def test_same_root_runtime_is_polluted_without_removing_its_lock(self):
        state = self.home / ".agentdeck"
        state.mkdir()
        lock = state / "scan-maintenance.lock"
        lock.touch()
        with lock.open("rb") as holder:
            fcntl.flock(holder, fcntl.LOCK_EX | fcntl.LOCK_NB)
            with self.assertRaisesRegex(HARNESS["Polluted"], "same_root_runtime"):
                HARNESS["no_runtime"](self.home)
        self.assertTrue(lock.exists())
        HARNESS["no_runtime"](self.home)

    def test_parallel_control_is_reported_as_polluted(self):
        with patch.dict(HARNESS, TMP=self.root), HARNESS["exclusive"]():
            with self.assertRaisesRegex(HARNESS["Polluted"], "another_control_run"):
                with HARNESS["exclusive"]():
                    self.fail("a second control acquired the lease")

    def test_heavy_foreign_load_is_marked(self):
        class Kernel:
            def ticks(self):
                return (0, 0, 100, 0)

            def path(self, _):
                return None

        tree = HARNESS["Tree"](Kernel(), self.work / "candidate", 75)
        with patch.dict(HARNESS, process_table=lambda: ("88888 1 88888 95.0 0:00.00 external-worker", 0)):
            tree.sample(85)
        self.assertIn("other_process_cpu", tree.pollution)
        self.assertEqual(tree.host_samples[0]["max_foreign_cpu_percent"], 95.0)
        self.assertEqual(tree.host_samples[0]["top_foreign"],
                         [{"pid": 88888, "process": "external-worker", "cpu_percent": 95.0}])

    def test_polluted_samples_excluded_from_distributions(self):
        summarize = HARNESS["summarize"]
        eligible = dict(startup={"warm_exec_ms": [11, 13]},
                        reads={}, refresh={}, idle={}, locks={})
        polluted = dict(eligible, startup={"warm_exec_ms": [500, 510]})
        stats = summarize([dict(eligible, eligibility="eligible"),
                           dict(polluted, eligibility="polluted")])
        self.assertEqual(stats["startup.warm_exec_ms"], {"n": 2, "missing": 0, "median": 12, "p95": 13})

    def test_sampling_error_is_not_an_empty_tree(self):
        class Kernel:
            def ticks(self):
                return (0, 0, 100, 0)

        tree = HARNESS["Tree"](Kernel(), self.work / "candidate", 75)
        with patch.dict(HARNESS, process_table=lambda: ("invalid row", 0)):
            with self.assertRaises(ValueError):
                tree.sample(85)
        self.assertEqual(tree.tree_samples, [])

    def test_cleanup_signals_only_owned_processes_even_after_interruption(self):
        def stop(child):
            if child.poll() is None:
                child.kill()
            child.wait(timeout=5)

        tree = HARNESS["Tree"](HARNESS["Darwin"](), self.work / "unused", 75)
        env = {"PATH": "/usr/bin:/bin"}
        executable = str(Path(sys.executable).resolve())
        with ExitStack() as children:
            sibling = subprocess.Popen([executable, "-I", "-c", "import time; time.sleep(15)"], env=env)
            children.callback(stop, sibling)
            log = self.work / "pids"
            code = ("import os, signal, time; pid=os.fork(); "
                    "signal.signal(signal.SIGTERM, signal.SIG_IGN); "
                    "print(str(pid), flush=True) if pid else None; time.sleep(15)")
            parent = tree.start([executable, "-I", "-c", code], env, self.home, log)
            children.callback(stop, parent)
            until = time.monotonic() + 5
            while not log.stat().st_size and time.monotonic() < until:
                time.sleep(0.02)
            child_pid = int(log.read_text())
            observed = tree.snapshot(capture=False)
            self.assertIn(parent.pid, observed)
            self.assertIn(child_pid, observed)
            self.assertNotIn(sibling.pid, observed)
            real_signal = os.kill
            signals = []

            def record(pid, sig):
                signals.append((pid, sig))
                real_signal(pid, sig)

            by_number = tree.kernel.signal

            def record_number(pid, number, sig):
                signals.append((pid, sig))
                return by_number(pid, number, sig)

            with patch.object(os, "kill", record), patch.object(tree.kernel, "signal", record_number):
                try:
                    raise HARNESS["Interrupted"]("fixture interruption")
                except HARNESS["Interrupted"]:
                    tree.close()
            self.assertIsNone(sibling.poll(), "cleanup must leave an unrelated same-executable PID alive")
            self.assertIsNotNone(parent.poll())
            self.assertIn((child_pid, signal.SIGKILL), signals)
            self.assertTrue({pid for pid, _ in signals} <= {parent.pid, child_pid}, signals)

    def test_known_pid_cleaned_when_ps_times_out_and_second_signal_arrives(self):
        real_kill = os.kill
        owned = subprocess.Popen(["/bin/sh", "-c", "trap '' TERM; echo ready; exec /bin/sleep 15"],
                                 stdout=subprocess.PIPE, text=True)
        try:
            self.assertEqual(owned.stdout.readline(), "ready\n")
            kernel = HARNESS["Darwin"]()
            tree = HARNESS["Tree"](kernel, self.work / "unused", 75)
            tree.owned[owned.pid] = kernel.usage(owned.pid)[0]
            sent = []

            def kill(pid, value):
                sent.append((pid, value))
                real_kill(pid, value)
            by_number = kernel.signal

            def kill_number(pid, number, value):
                sent.append((pid, value))
                return by_number(pid, number, value)

            def broken_ps():
                signal.raise_signal(signal.SIGHUP)
                raise subprocess.TimeoutExpired("/bin/ps", 0)

            with (patch.dict(HARNESS, process_table=broken_ps), patch.object(os, "kill", kill),
                  patch.object(kernel, "signal", kill_number)):
                with self.assertRaisesRegex(HARNESS["Interrupted"], "interrupted"):
                    tree.close()
            self.assertIn((owned.pid, signal.SIGKILL), sent)
            self.assertTrue(all(pid == owned.pid for pid, _ in sent))
            self.assertIsNotNone(owned.wait(timeout=2))
        finally:
            if owned.poll() is None:
                owned.kill()
            owned.wait(timeout=2)
            owned.stdout.close()

    def test_distributed_host_load_and_overhead_in_each_phase(self):
        class Kernel:
            cpu_count = 12

            def __init__(self):
                self.samples = iter(((0, 0, 0, 0), (98, 0, 2, 0)))

            def ticks(self):
                return next(self.samples)

            def path(self, _pid):
                return None

        class Clock:
            def __init__(self, own):
                self.wall = iter((0, 0, 0, 1, 1, 1))
                self.cpu = iter((0, own))

            def monotonic(self):
                return next(self.wall)

            def process_time_ns(self):
                return next(self.cpu)

        table = "\n".join(f"{88000 + i} 1 {88000 + i} 70.0 0:00.00 burner" for i in range(12))
        for phase in ("startup", "round", "reads", "contention", "exit"):
            with self.subTest(phase=phase):
                tree = HARNESS["Tree"](Kernel(), self.work / "candidate", 75)
                tree.phase = phase
                with patch.dict(HARNESS, process_table=lambda: (table, 0), time=Clock(0)):
                    tree.sample(85)
                    tree.sample(85)
                self.assertIn("host_cpu_busy", tree.pollution)
                self.assertNotIn("other_process_cpu", tree.pollution)

        tree = HARNESS["Tree"](Kernel(), self.work / "candidate", 75)
        with patch.dict(HARNESS, process_table=lambda: ("", 0), time=Clock(11_000_000_000)):
            tree.sample(85)
            tree.sample(85)
        self.assertNotIn("host_cpu_busy", tree.pollution)

    def test_reaped_short_process_cpu_is_excluded_from_external_load(self):
        class Kernel:
            cpu_count = 10

            def __init__(self):
                self.samples = iter(((0, 0, 0, 0), (20, 0, 80, 0)))

            def ticks(self):
                return next(self.samples)

            def path(self, _pid):
                return None

        wall = iter((0, 0, 0, 1, 1, 1))
        tree = HARNESS["Tree"](Kernel(), self.work / "unused", 75)
        short = SimpleNamespace(process=SimpleNamespace(pid=9), done=threading.Event(), cpu_ns=800_000_000)
        tree.launches.append(short)
        clock = SimpleNamespace(monotonic=lambda: next(wall), process_time_ns=lambda: 0)
        with patch.dict(HARNESS, process_table=lambda: ("", 0), time=clock):
            tree.sample(85)
            short.done.set()
            tree.sample(85)
        self.assertEqual(tree.host_samples[-1]["tree_cpu_accounted_ns"], 800_000_000)
        self.assertEqual(tree.host_samples[-1]["estimated_external_idle_percent"], 88)
        self.assertNotIn("host_cpu_busy", tree.pollution)

    def test_wait4_counts_waited_grandchild_between_samples(self):
        tree = HARNESS["Tree"](HARNESS["Darwin"](), self.work / "unused", 75)
        try:
            child = tree.start(["/bin/sh", "-c", "/usr/bin/awk 'BEGIN {for(i=0;i<500000;i++){x+=sqrt(i)}}'; exit $?"],
                               {"PATH": "/bin:/usr/bin"}, self.home, self.work / "short.json")
            observed = tree.exits[child.pid]
            self.assertEqual(observed.wait(10), 0)
            self.assertGreater(observed.cpu_ns, 10_000_000)
            self.assertEqual(tree.account_cpu({}, set(), {}), observed.cpu_ns)
        finally:
            tree.close()

    def test_new_worker_cpu_and_reparented_tail_are_counted_once(self):
        tree = HARNESS["Tree"](None, self.work / "candidate", 75)
        direct = SimpleNamespace(process=SimpleNamespace(pid=40), done=threading.Event(), cpu_ns=None)
        tree.launches.append(direct)
        tree.exits[40] = direct

        def usage(birth, cpu, descendants=0, exit_stamp=0):
            return (birth, cpu, 0, 0, 0, 0, descendants, exit_stamp)

        watcher = SimpleNamespace(final_cpu_ns=None)
        live = {40: usage(1, 20), 41: usage(2, 90, 10)}
        rows = {40: (1,), 41: (40,)}
        with patch.dict(HARNESS, WorkerExit=lambda *_: watcher):
            self.assertEqual(tree.account_cpu(live, {40, 41}, rows), 120)
            direct.cpu_ns = 30
            direct.done.set()
            self.assertEqual(tree.account_cpu({41: usage(2, 120, 20)}, {41}, {41: (1,)}), 170)
            watcher.final_cpu_ns = 155
            self.assertEqual(tree.account_cpu({}, set(), {}), 185)
            self.assertEqual(tree.account_cpu({}, set(), {}), 185)

            retired = HARNESS["Tree"](None, self.work / "candidate", 75)
            direct.cpu_ns = 155
            retired.launches.append(direct)
            retired.exits[40] = direct
            self.assertEqual(retired.account_cpu({41: usage(12, 115, 20, 200)}, {41}, {41: (40,)}), 155)
            self.assertEqual(retired.orphan_cpu, {})

    def test_tree_cpu_watermark_does_not_recharge_a_reap_gap(self):
        ticks = iter(((0, 0, 0, 0), (10, 0, 90, 0), (20, 0, 180, 0), (30, 0, 270, 0)))
        elapsed = iter((0, 1, 2, 3))
        charged = iter((0, 800, 700, 800))
        kernel = SimpleNamespace(cpu_count=1, ticks=lambda: next(ticks))
        clock = SimpleNamespace(monotonic=lambda: next(elapsed), process_time_ns=lambda: 0)
        tree = HARNESS["Tree"](kernel, self.work / "candidate", 75)

        def snapshot():
            tree.last_tree_cpu_ns = next(charged)
            tree.host_samples.append({})

        with patch.dict(HARNESS, time=clock), patch.object(tree, "snapshot", snapshot):
            for _ in range(4):
                tree.sample(85)
        self.assertEqual([row["tree_cpu_accounted_ns"] for row in tree.host_samples[1:]], [800, 0, 0])

    def test_scanner_exclusion_is_cold_only_and_checks_system_path(self):
        class Kernel:
            cpu_count = 10

            def __init__(self, path):
                self.samples = iter(((0, 0, 0, 0), (20, 0, 80, 0)))
                self.executable = path

            def ticks(self):
                return next(self.samples)

            def path(self, _):
                return self.executable

        for cold, binary, expects_pollution in (
                (False, "/usr/libexec/syspolicyd", True),
                (True, "/usr/libexec/syspolicyd", False),
                (True, "/fixture/syspolicyd", True)):
            with self.subTest(cold=cold, binary=binary):
                wall = iter((0, 0, 0, 1, 1, 1))
                tables = iter(("7 1 7 0.0 0:00.00 syspolicyd", "7 1 7 88.0 0:01.10 syspolicyd"))
                tree = HARNESS["Tree"](Kernel(binary), self.work / "candidate", 75, cold_scan=cold)
                clock = SimpleNamespace(monotonic=lambda: next(wall), process_time_ns=lambda: 0)
                with patch.dict(HARNESS, process_table=lambda: (next(tables), 0), time=clock):
                    tree.sample(85)
                    tree.sample(85)
                self.assertEqual("other_process_cpu" in tree.pollution, expects_pollution)
                self.assertEqual(bool(tree.pollution), expects_pollution)
                if not expects_pollution:
                    self.assertEqual(tree.host_samples[-1]["cold_scanner_cpu_accounted_ns"], 1_100_000_000)
                    self.assertEqual(HARNESS["scanner_window"](tree.scanner_points)["cpu_ms"]["syspolicyd"],
                                     1100)

    def test_scanner_gate_checks_cpu_slope_and_honors_deadline(self):
        for crosses, percent, matches in ((False, 70, "settled"), (True, 70, "timeout"),
                                          (False, 76, "timeout")):
            with self.subTest(crosses=crosses, percent=percent):
                clock = SimpleNamespace(now=0.0, sample=0)
                clock.monotonic = lambda: clock.now

                def sleep(seconds):
                    clock.now += seconds

                def table(_timeout):
                    clock.sample += 1
                    # Ps stays below the external process threshold while
                    # actual scanner CPU advances during the first interval.
                    elapsed = clock.sample * 0.20 if crosses else min(clock.sample, 2) * 0.20
                    return f"9 1 9 {percent}.0 0:{elapsed:05.2f} syspolicyd", 0

                clock.sleep = sleep
                kernel = SimpleNamespace(path=lambda pid: "/usr/libexec/syspolicyd")
                with patch.dict(HARNESS, process_table=table, time=clock, SCANNER_SETTLE_TIMEOUT=0.8):
                    result = HARNESS["wait_for_scanner_quiet"](kernel, 75)
                self.assertEqual(result["status"], matches)
                self.assertEqual(result["wait_ms"], 800 if matches == "timeout" else 750)
                self.assertEqual(result["quiet_intervals"], 0 if matches == "timeout" else 2)

    def test_newly_visible_scanner_does_not_charge_lifetime_cpu(self):
        scanner = {9: ("syspolicyd", 0, 3_000_000_000_000)}
        self.assertEqual(HARNESS["scanner_cpu_delta"]({}, scanner), {})
        clock = SimpleNamespace(now=0.0, sample=0)
        clock.monotonic = lambda: clock.now

        def sleep(seconds):
            clock.now += seconds

        def table(_timeout):
            clock.sample += 1
            return ("" if clock.sample == 1 else "9 1 9 0.0 50:00.00 syspolicyd"), 0

        clock.sleep = sleep
        kernel = SimpleNamespace(path=lambda pid: "/usr/libexec/syspolicyd")
        with patch.dict(HARNESS, process_table=table, time=clock):
            result = HARNESS["wait_for_scanner_quiet"](kernel, 75)
        self.assertEqual((result["status"], result["wait_ms"]), ("settled", 750))

    def test_no_workload_launch_when_scanner_cannot_settle(self):
        args = SimpleNamespace(cold_samples=0, cold_attempts=0, trials=1, target_eligible=None,
                               max_foreign_cpu=75)
        power = {"source": "AC Power"}
        env = HARNESS["isolated_env"](self.root, self.home, self.work, "UTC")
        for before_prime in ("timeout", "settled"):
            with self.subTest(before_prime=before_prime):
                emitted = []
                work = self.work / before_prime
                work.mkdir()

                def prepare(*_):
                    self.assertEqual(before_prime, "settled")
                    return {"status": "timeout"}

                with patch.dict(HARNESS, wait_for_scanner_quiet=lambda *_: {"status": before_prime},
                                prepare_warm_phase=prepare,
                                restored_inputs=lambda *_: self.fail("workload ran before scanner settled"),
                                power_state=lambda: power, emit=lambda record, **data: emitted.append((record, data))):
                    self.assertEqual(HARNESS["process_trials"](args, work, self.home, self.work / "seed",
                                                               work / "candidate", None, env, power), 3)
                self.assertEqual([record for record, _ in emitted], ["load_preflight", "summary"])
                self.assertEqual(emitted[1][1]["load_status"], "skipped_scanner_not_quiet")
                self.assertEqual(emitted[1][1]["counts"], {"eligible": 0, "polluted": 0, "failed": 0})

    def test_run_root_requires_owner_only_mode(self):
        self.root.chmod(0o755)
        with self.assertRaisesRegex(HARNESS["Refusal"], "mode 0700"):
            HARNESS["run_root"](self.root)

    def test_incomplete_clone_refused_before_candidate(self):
        (self.home.parent / "PARTIAL").write_text("fixture")
        def reached_candidate():
            raise HARNESS["Refusal"]("entered candidate setup despite PARTIAL")

        with patch.dict(HARNESS, exclusive=reached_candidate):
            with self.assertRaisesRegex(HARNESS["Refusal"], "incomplete corpus clone"):
                HARNESS["run"](SimpleNamespace(root=self.root), SCRIPT)

    def test_interruption_preserves_last_copy_of_original_state(self):
        with self.assertRaisesRegex(HARNESS["Interrupted"], "fixture interrupt"):
            with HARNESS["private_work"](self.root) as work:
                original = work / "original-state"
                original.mkdir()
                (original / "seed").write_bytes(b"frozen")
                raise HARNESS["Interrupted"]("fixture interrupt")
        self.assertTrue((original / "seed").is_file(), "last frozen state copy was removed")
        self.assertEqual((original / "seed").read_bytes(), b"frozen")

    def test_candidate_sha_commit_tags_and_clean_state(self):
        source = self.work / "build"
        destination = self.work / "candidate"
        commit = "1" * 40

        def encoded(data):
            size, length = len(data), bytearray()
            while size >= 128:
                length.append((size & 127) | 128)
                size >>= 7
            length.append(size)
            return bytes(length) + data

        def put(revision=commit, tag="agentdeck_acceptance", dirty=False):
            module = ("path\tgithub.com/kitdine/agent-deck/cmd/agentdeck\n"
                      "dep\tmodernc.org/sqlite\tv1.2.3\t\n"
                      f"build\tGOOS=darwin\nbuild\t-tags={tag}\n"
                      f"build\tvcs.revision={revision}\nbuild\tvcs.modified={str(dirty).lower()}\n")
            header = b"\xff Go buildinf:" + b"\x08\x02" + bytes(16)
            magic = bytes.fromhex("3077af0c9274080241e1c107e6d618e6")
            end = bytes.fromhex("f932433186182072008242104116d8f2")
            source.write_bytes(b"\xcf\xfa\xed\xfe" + header + encoded(b"go1.27.5")
                               + encoded(magic + module.encode() + end))
            source.chmod(0o700)
            if destination.exists():
                destination.chmod(0o700)
            return HARNESS["sha256"](source)

        def identify(digest, require_clean=True):
            return HARNESS["candidate"](source, commit, digest, "fixture build", destination,
                                        require_clean=require_clean)

        expected = put()
        self.assertEqual(identify(expected)["sqlite_module"], "v1.2.3")
        destination.chmod(0o700)
        with self.assertRaisesRegex(HARNESS["Refusal"], "pinned SHA-256"):
            identify("f" * 64)
        with self.assertRaisesRegex(HARNESS["Refusal"], "matching embedded commit"):
            identify(put(revision="2" * 40))
        with self.assertRaisesRegex(HARNESS["Refusal"], "acceptance build tag"):
            identify(put(tag="other"))
        with self.assertRaisesRegex(HARNESS["Refusal"], "clean VCS build"):
            identify(put(dirty=True))
        self.assertEqual(identify(put(dirty=True), require_clean=False)["settings"]["vcs.modified"], "true")

    def test_sandbox_allows_the_schema_tools_but_denies_external_access(self):
        binary = self.work / "fixture-executable"
        env = HARNESS["isolated_env"](self.root, self.home, self.work, "UTC")
        state = Path(env["AGENTDECK_STATE_DIR"])
        state.mkdir()
        (state / "seed").write_text("test\n")
        hidden = self.work / "original-state"
        hidden.mkdir()
        forbidden = hidden / "source"
        forbidden.write_text("sentinel\n")
        profile = HARNESS["sandbox"](env, binary, Path(env["TMPDIR"]) / "ad-s",
                                     Path(pwd.getpwuid(os.geteuid()).pw_dir))
        # Use the Apple-signed system shell in place rather than copying it.
        profile = profile.replace(f'(literal "{binary}")', '(literal "/bin/zsh")')
        prefix = ["/usr/bin/sandbox-exec", "-p", profile, "/bin/zsh", "-f", "-c"]

        def run(script, *argv):
            return subprocess.run([*prefix, script, "sandbox-test", *argv], env=env,
                                  capture_output=True, text=True, timeout=5)

        good = run('cd -- "$1" && /bin/cp -c seed copy && /bin/cat copy && /bin/rm copy && '
                   '/usr/bin/sqlite3 -batch -init /dev/null :memory: "SELECT 42"', str(state))
        self.assertEqual((good.returncode, good.stdout), (0, "test\n42\n"), good.stderr)
        self.assertNotEqual(run("/usr/bin/true").returncode, 0)
        self.assertNotEqual(run('read -r line < "$1"', str(forbidden)).returncode, 0)
        self.assertNotEqual(run('echo denied > "$1"', str(self.home / "external-write")).returncode, 0)
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            listener.listen()
            port = str(listener.getsockname()[1])
            code = 'zmodload zsh/net/tcp && ztcp 127.0.0.1 "$1"'
            positive = subprocess.run(["/bin/zsh", "-f", "-c", code, "probe", port],
                                      env=env, capture_output=True, text=True, timeout=5)
            self.assertEqual(positive.returncode, 0, positive.stderr)
            self.assertNotEqual(run(code, port).returncode, 0, "sandbox allowed TCP")

    def test_cancel_timestamps_are_independent_and_start_at_sigterm(self):
        for exit_delay, lock_delay in ((0.005, 0.025), (0.035, 0.020)):
            with self.subTest(exit_delay=exit_delay):
                clock = SimpleNamespace(now=100.0, when_sent=None)
                clock.monotonic = lambda: clock.now

                def delay(seconds):
                    clock.now += seconds

                clock.sleep = delay
                log = self.work / "cancel.json"
                log.write_text(json.dumps({"schema_version": 2, "command": "desktop.bootstrap",
                                          "type": "progress", "data": {"stage": "checking"}}) + "\n")

                def send(value):
                    self.assertEqual(value, signal.SIGTERM)
                    clock.when_sent = clock.now
                    observed.at = clock.now + exit_delay

                def wait(_timeout):
                    clock.now = max(clock.now, observed.at)
                    return -15

                observed = SimpleNamespace(done=SimpleNamespace(is_set=lambda: clock.when_sent is not None
                                                               and clock.now >= observed.at),
                                           method="kqueue_note_exit", wait=wait, at=None,
                                           send_signal=send)
                tree = SimpleNamespace(exits={125: observed}, binary="/fixture/agentdeck",
                                       kernel=SimpleNamespace(path=lambda _: "/fixture/agentdeck"),
                                       check_sampler=lambda: None)

                def lock_owner(_lock):
                    if clock.when_sent is not None and clock.now >= clock.when_sent + lock_delay:
                        return None
                    return 125

                launch = lambda _label: (SimpleNamespace(pid=125, send_signal=send), log, clock.now)
                args = SimpleNamespace(hold_ms=150, timeout=5)
                with patch.dict(HARNESS, time=clock, quiesce=lambda *_: None,
                                sqlite_blockers=lambda *_: nullcontext(), lock_owner=lock_owner):
                    result = HARNESS["cancel_under_contention"](tree, launch, self.home, args)
                self.assertEqual(result["cancel_to_cli_exit_ms"], exit_delay * 1000)
                self.assertAlmostEqual(result["cancel_to_scan_lock_release_ms"], lock_delay * 1000, delta=5.001)
                self.assertEqual(result["blocker_overlap_ms"], 150)
                self.assertEqual(result["latest_progress_at_cancel"]["stage"], "checking")
                self.assertFalse(result["sqlite_lock_wait_proven"])

    def test_trial_budget_replaces_polluted_attempt_with_an_eligible_one(self):
        emitted = []
        trees = []
        read_fixture = {"command": "desktop.snapshot", "partial": False}
        recorded_round = {"terminal_ms": 100, "completed": True, "publication_count": 1,
                          "publications": [HARNESS["serving_shape"](serving_fixture("a" * 32))]}

        class FixtureTree:
            def __init__(self, *_):
                self.exits = {}
                self.tree_samples = [(100, {}), (100.6, {})]
                self.host_samples = [{"host_idle_percent": 95}]
                self.pollution = {"host_cpu_busy"} if not trees else set()
                trees.append(self)
                self.closed = False

            def start_sampling(self, _):
                pass

            def stop_sampling(self):
                pass

            def check_sampler(self):
                pass

            def cpu_coverage(self):
                return {}

            def close(self):
                self.closed = True

            def start(self, argv, _env, _cwd, log):
                log.write_text(json.dumps(read_fixture))
                pid = len(self.exits) + 1
                self.exits[pid] = SimpleNamespace(wait=lambda _: 0, at=100.1)
                return SimpleNamespace(pid=pid)

        args = SimpleNamespace(scenario="synthetic", max_foreign_cpu=75, trials=3, target_eligible=1,
                               cold_samples=0, cold_attempts=0, reads=1, timeout=5, idle_seconds=0.5,
                               append=None, min_idle=85,
                               input_identity=HARNESS["input_digest"](self.home))
        env = HARNESS["isolated_env"](self.root, self.home, self.work, "UTC")
        power = {"source": "AC Power"}
        (self.work / "candidate").write_bytes(b"candidate")
        kernel = SimpleNamespace(energy_reason="fixture")

        def completed_wait(predicate, *_args, **_kwargs):
            self.assertTrue(predicate())

        patches = dict(Tree=FixtureTree, time=SimpleNamespace(monotonic=lambda: 100),
                       READS={"snapshot_v1": ("desktop", "snapshot")},
                       terminal=lambda *_: recorded_round, wait_for=completed_wait,
                       cancel_under_contention=lambda *a: {"cancel_to_cli_exit_ms": 6,
                                                           "cancel_to_scan_lock_release_ms": 25},
                       quiesce=lambda *_: None, trace_metrics=lambda _: {"spans": {}},
                       wait_for_scanner_quiet=lambda *_: {"status": "settled"},
                       prepare_warm_phase=lambda *_: {"status": "settled"},
                       power_state=lambda: power, emit=lambda label, **d: emitted.append((label, d)))

        def run_trial(work):
            with patch.dict(HARNESS, patches):
                return HARNESS["process_trials"](args, work, self.home, self.work / "original-state",
                                                 self.work / "candidate", kernel, env, power)

        status = run_trial(self.work)
        self.assertEqual(status, 0)
        self.assertEqual([record for record, _ in emitted],
                         ["load_preflight", "preflight", "sample", "preflight", "sample", "summary"])
        summary = emitted[-1][1]
        self.assertEqual(summary["counts"], {"eligible": 1, "polluted": 1, "failed": 0})
        self.assertEqual(summary["refresh_counts"], {"completed": 2, "incomplete": 0})
        self.assertNotIn("refresh.completed", summary["distributions"])
        self.assertEqual(summary["distributions"]["snapshot_v1.first_in_burst_ms"]["n"], 1)
        self.assertEqual(summary["cold_startup"]["status"], "disabled")
        self.assertEqual([row["ms"] for row in summary["cancel_to_scan_lock_release_samples"]], [25, 25])
        self.assertEqual(summary["d4_process_energy"]["status"], "exempt")
        self.assertEqual(summary["d4_write_wait"],
                         {"scope": "usage_only", "decision_date": "2026-12-29",
                          "session_write_wait": "excluded_by_user_decision",
                          "session_write_wait_missing_reason": "product_has_no_session_write_wait_interval"})
        write_wait = emitted[2][1]["locks"]["write_wait"]
        self.assertIsNone(write_wait["session_write_wait_ms"])
        self.assertEqual(write_wait["session_write_wait_missing_reason"],
                         "product_has_no_session_write_wait_interval")
        self.assertTrue(all(tree.closed for tree in trees))

        # The identical reporting path must retain the safe round and read
        # evidence when a subsequent read falls back after the terminal.
        emitted.clear()
        args.trials = 1
        patches["READS"] = {"serving_v2": ("desktop", "snapshot", "--wire-version", "2")}
        snapshot = serving_fixture("b" * 32, prepared=False)
        read_fixture = {"command": "desktop.serving", "partial": True, "data": snapshot,
                        "warnings": snapshot["payload"]["warnings"] + ["/Users/private"]}
        partial_work = self.work / "partial"
        partial_work.mkdir()
        self.assertEqual(run_trial(partial_work), 1)
        failed = next(data for record, data in emitted if record == "sample")
        self.assertEqual((failed["eligibility"], failed["phase"]), ("failed", "reads"))
        self.assertIn("read_diagnostics", failed)
        self.assertEqual(failed["read_diagnostics"]["observed_path"], "today_only_fallback")
        self.assertEqual(failed["refresh"]["publications"], recorded_round["publications"])
        self.assertNotIn("/Users/private", json.dumps(failed))

    def test_trial_prepares_before_append_and_verifies_both_cache_modes(self):
        identifier = "a" * 32
        other = "b" * 32
        for scenario, expected_ready, valid in (("ready-change", True, True),
                                                 ("unready-change", False, True),
                                                 ("ready-change", True, False)):
            with self.subTest(scenario=scenario, valid=valid):
                home = self.home / f"fixture-{scenario}-{valid}"
                state = home / ".agentdeck"
                state.mkdir(parents=True)
                (home / ".codex").mkdir()
                source = home / ".codex/source"
                source.write_bytes(b"before")
                cache = state / "desktop-serving-snapshot.json"
                ops = []

                class FixtureTree:
                    exits = {5: SimpleNamespace(wait=lambda _: 0)}

                    def start(self, argv, _env, _cwd, log):
                        if argv[-1] == "bootstrap":
                            self_prime()
                        else:
                            self_verify(log)
                        return SimpleNamespace(pid=5)

                    def snapshot(self, capture):
                        return {}

                    def close(self):
                        ops.append("close")

                def self_prime():
                    ops.append("prewarm")
                    self.assertEqual(source.read_bytes(), b"before")
                    cache.write_bytes(b"written by prewarm")

                def self_verify(log):
                    ops.append("verify")
                    self.assertEqual(source.read_bytes(), b"beforeafter")
                    self.assertEqual(cache.exists(), expected_ready)
                    if expected_ready:
                        data = serving_fixture(identifier if valid else other)
                    else:
                        data = serving_fixture(other, prepared=False)
                    log.write_text(json.dumps({"command": "desktop.serving",
                                               "partial": data["payload"]["partial"],
                                               "warnings": data["payload"]["warnings"], "data": data}))

                def terminal_verify(_log, _started, _exit, _timeout, ids, _diagnostic):
                    ids.append(identifier)
                    return {"publications": [HARNESS["serving_shape"](serving_fixture(identifier))]}

                def settle(*_):
                    ops.append("settle")
                    return {"status": "settled"}

                def wait_pass(predicate, *_):
                    self.assertTrue(predicate())

                args = SimpleNamespace(scenario=scenario, append=Path(".codex/source"), delta=b"after",
                                       max_foreign_cpu=75, timeout=5)
                evidence = {}
                with patch.dict(HARNESS, Tree=lambda *_: FixtureTree(), terminal=terminal_verify,
                                wait_for=wait_pass, wait_for_scanner_quiet=settle):
                    ctx = HARNESS["prepare_trial_state"](args, self.work, home, self.work / "cli",
                                                         None, {}, [], evidence)
                    if valid:
                        with ctx:
                            ops.append("measured")
                            self.assertEqual(source.read_bytes(), b"beforeafter")
                        self.assertEqual(ops, ["prewarm", "verify", "settle", "measured", "close"])
                        self.assertEqual(evidence["status"], "verified")
                    else:
                        with self.assertRaisesRegex(HARNESS["Refusal"], "ready preflight"):
                            with ctx:
                                self.fail("measured a trial without verified prewarm publication")
                        self.assertEqual(ops, ["prewarm", "verify", "close"])
                self.assertEqual(source.read_bytes(), b"before")

    def serving_trial_flow(self, scenario, *, fault=None, trials=2, cold_samples=0):
        """Exercise script orchestration and NDJSON with only OS edges replaced."""
        case = self.work / f"{scenario}-{fault or 'ok'}"
        case.mkdir()
        home = self.root / f"home-{scenario}-{fault or 'ok'}"
        home.mkdir()
        state = home / ".agentdeck"
        state.mkdir()
        core = state / "agentdeck.sqlite3"
        core.write_text("frozen database")
        (state / "sessions.sqlite3").write_text("frozen sessions")
        source_dir = home / ".codex"
        source_dir.mkdir()
        source = source_dir / "sealed-source"
        source.write_bytes(b"original")
        cache = state / "desktop-serving-snapshot.json"
        if scenario.startswith("ready-"):
            cache.write_text("pre-existing unverified publication")
        frozen = HARNESS["input_digest"](home)
        original = case / "original-state"
        state.rename(original)
        binary = case / "candidate"
        binary.write_bytes(b"fixture")
        env = HARNESS["isolated_env"](self.root, home, case, "UTC")
        clock = SimpleNamespace(monotonic=lambda: 100.0, sleep=lambda _: None)
        power = {"source": "AC Power", "low_power_mode": "0"}
        prepare_id, partial_id, first_id, final_id, fallback_id = (v * 32 for v in "abcde")
        history = []
        measured_count = 0
        prewarm_started = False
        publisher = {"schema_version": 2, "command": "desktop.bootstrap"}

        def publication(snapshot):
            return dict(publisher, type="publication", data=snapshot)

        def complete():
            return dict(publisher, type="terminal",
                        data={"usage": {"state": "completed"}, "session": {"state": "completed"}, "stages": {}})

        class FixtureTree:
            def __init__(self, *_args, **_kwargs):
                self.exits = {}
                self.scanner_points = [(100, {}), (100.6, {})]
                self.tree_samples = [
                    (100, {5: (1, 10_000_000, 2_048, 10, 20, 0)}),
                    (100.5, {5: (1, 16_000_000, 4_096, 12, 25, 0)}),
                ]
                self.host_samples = [{"host_idle_percent": 95}]
                self.pollution = set()

            def start_sampling(self, _):
                pass

            def sample(self, *_args, **_kwargs):
                pass

            def stop_sampling(self):
                pass

            def check_sampler(self):
                pass

            def cpu_coverage(self):
                return {}

            def close(self):
                pass

            def snapshot(self, capture):
                if fault == "undrained":
                    return {123: "not yet exited"}
                return {}

            def start(self, argv, _env, _cwd, log):
                nonlocal prewarm_started, measured_count
                label = log.stem
                history.append(label)
                if label == "untimed-state-prewarm":
                    prewarm_started = True
                    cache.write_text("new publication")
                    stage = serving_fixture(partial_id, prepared=False)
                    stage["payload"]["warnings"].append("/Users/private/session-owner")
                    stage["payload"]["data"] = {"session": "/Users/private/session-owner"}
                    records = [publication(stage)]
                    if fault not in {"missing_final", "missing_terminal"}:
                        records.append(publication(serving_fixture(prepare_id)))
                    if fault != "missing_terminal":
                        records.append(complete())
                elif label == "untimed-readiness":
                    data = serving_fixture(prepare_id if scenario.startswith("ready-") else fallback_id,
                                           prepared=scenario.startswith("ready-") or fault == "unexpected_ready")
                    if fault == "stale":
                        data["header"]["freshness"] = "stale"
                    if fault == "incomplete_coverage":
                        data["header"]["usage_coverage"]["state"] = "unknown"
                    records = [{"command": "desktop.serving", "partial": data["payload"]["partial"],
                                "warnings": data["payload"]["warnings"], "data": data}]
                elif label == "round":
                    measured_count += 1
                    records = []
                    if scenario.startswith(("unready-", "upgrade-")) or fault == "measured_fallback":
                        records.append(publication(serving_fixture(first_id, prepared=False)))
                    if fault != "measured_missing_terminal":
                        records.extend([publication(serving_fixture(final_id)), complete()])
                elif label.startswith("snapshot_v1"):
                    records = [{"command": "desktop.snapshot", "partial": False, "data": {}}]
                elif label.startswith("serving_v2"):
                    records = [{"command": "desktop.serving", "partial": False, "warnings": [],
                                "data": serving_fixture(final_id)}]
                elif label.startswith("session_scope_batch"):
                    records = [{"command": "desktop.session-scope-batch", "partial": False, "data": {"views": []}}]
                else:
                    self.assert_version_argument(argv)
                    records = [{"version": "fixture"}]
                log.write_text("".join(json.dumps(record) + "\n" for record in records))
                log.with_suffix(".stderr").write_text("")
                duration = (int(label.removeprefix("cold-")) * .1
                            if label.startswith("cold-") else measured_count * .1)
                pid = len(self.exits) + 1
                done = threading.Event()
                done.set()
                self.exits[pid] = SimpleNamespace(wait=lambda _: 0, done=done, at=100 + duration,
                                                  process=SimpleNamespace(returncode=0), method="fixture")
                return SimpleNamespace(pid=pid)

            @staticmethod
            def assert_version_argument(argv):
                if argv[-1] != "--version":
                    raise AssertionError(f"unhandled fixture command: {argv[-1]}")

        def settle(*_):
            if prewarm_started and fault == "unsettled":
                return {"status": "timeout", "wait_ms": 12_000}
            return {"status": "settled"}

        def wait_once(predicate, _tree, _args, reason, **_kw):
            value = predicate()
            if not value:
                raise HARNESS["Refusal"](reason)
            return value

        def cancel(*_):
            return {"cancel_to_cli_exit_ms": 5 * measured_count,
                    "cancel_to_scan_lock_release_ms": 20 * measured_count, "blocker_overlap_ms": 15}

        def trace(_path):
            return {"spans": {"collector/usage.publication_wait": [{"dur": measured_count * 1_000_000}]}}

        options = SimpleNamespace(scenario=scenario, trials=trials, target_eligible=trials, cold_samples=cold_samples,
                                  cold_attempts=cold_samples, reads=1, timeout=5, idle_seconds=.5, min_idle=85,
                                  max_foreign_cpu=75, append=Path(".codex/sealed-source")
                                  if scenario.endswith("-change") else None, delta=b" appended",
                                  input_identity=frozen)
        capture = io.StringIO()
        with (patch.dict(HARNESS, Tree=FixtureTree, time=clock, prepare_warm_phase=lambda *_: {"status": "settled"},
                         wait_for_scanner_quiet=settle, wait_for=wait_once, quiesce=lambda *_: None,
                         trace_metrics=trace, power_state=lambda: power, cancel_under_contention=cancel),
              redirect_stdout(capture)):
            exit_status = HARNESS["process_trials"](options, case, home, original, binary,
                                                       SimpleNamespace(energy_reason="fixture"), env, power)
        self.assertEqual(source.read_bytes(), b"original")
        self.assertFalse(state.exists())
        return exit_status, list(map(json.loads, capture.getvalue().splitlines())), history

    def test_all_serving_scenarios_emit_summary_for_two_eligible_trials(self):
        scenarios = ("ready-zero", "ready-change", "unready-zero", "unready-change", "upgrade-first")

        def distribution(n, median, p95, missing=0):
            return {"n": n, "median": median, "p95": p95, "missing": missing}

        for scenario in scenarios:
            with self.subTest(scenario=scenario):
                try:
                    status, records, history = self.serving_trial_flow(scenario, cold_samples=2)
                except TypeError as error:
                    self.fail(f"numeric summary crashed for valid {scenario} samples: {error}")
                self.assertEqual(status, 0, records)
                self.assertEqual([row["record"] for row in records],
                                 ["cold_sample", "cold_sample", "load_preflight", "preflight", "sample",
                                  "preflight", "sample", "summary"])
                self.assertEqual(history.count("untimed-state-prewarm"), 0 if scenario == "upgrade-first" else 2)
                samples = [row for row in records if row["record"] == "sample"]
                summary = records[-1]
                pubs = 1 if scenario.startswith("ready-") else 2
                for sample in samples:
                    self.assertEqual(sample["eligibility"], "eligible")
                    self.assertEqual(sample["refresh"]["publication_count"], pubs)
                self.assertEqual(summary["counts"], {"eligible": 2, "polluted": 0, "failed": 0})
                self.assertEqual(summary["load_sample_status"], "has_eligible_load_samples")
                self.assertEqual(summary["refresh_counts"], {"completed": 2, "incomplete": 0})
                self.assertEqual(summary["cold_startup"]["status"], "complete")
                self.assertEqual((summary["cold_startup"]["n"], summary["cold_startup"]["median_ms"],
                                  summary["cold_startup"]["p95_ms"]), (2, 150, 200))
                self.assertEqual(summary["cancel_to_scan_lock_release_samples"],
                                 [{"trial": 1, "eligibility": "eligible", "ms": 20},
                                  {"trial": 2, "eligibility": "eligible", "ms": 40}])
                expected = {
                    "startup.warm_exec_ms": distribution(2, 50, 100),
                    "refresh.first_publication_ms": distribution(2, 0, 0),
                    "refresh.publication_count": distribution(2, pubs, pubs),
                    "refresh.exit_ms": distribution(2, 150, 200),
                    "refresh.terminal_ms": distribution(2, 0, 0),
                    "idle.observations": distribution(2, 2, 2),
                    "idle.duration_ms": distribution(2, 500, 500),
                    "idle.cpu_ms": distribution(2, 6, 6),
                    "idle.peak_rss_bytes": distribution(2, 4_096, 4_096),
                    "idle.package_idle_wakeups_s": distribution(2, 4, 4),
                    "idle.interrupt_wakeups_s": distribution(2, 10, 10),
                    "idle.energy_nj": distribution(0, None, None, missing=2),
                    "cancel.blocker_overlap_ms": distribution(2, 15, 15),
                    "cancel.cancel_to_scan_lock_release_ms": distribution(2, 30, 40),
                    "cancel.cancel_to_cli_exit_ms": distribution(2, 7.5, 10),
                    "write_wait.usage_publication_wait_ms": distribution(2, 1.5, 2),
                    "write_wait.session_write_wait_ms": distribution(0, None, None, missing=2),
                }
                for route in ("snapshot_v1", "serving_v2", "session_scope_batch"):
                    expected[f"{route}.first_in_burst_ms"] = distribution(2, 150, 200)
                    expected[f"{route}.repeat_ms"] = distribution(2, 150, 200)
                    expected[f"{route}.starts"] = distribution(2, 2, 2)
                stats = summary["distributions"]
                self.assertEqual(set(stats), set(expected))
                self.assertEqual(stats, expected)

    def test_measured_round_without_terminal_retains_publication_trace(self):
        status, records, history = self.serving_trial_flow("unready-zero", fault="measured_missing_terminal", trials=1)
        self.assertEqual(status, 1)
        sample = next(record for record in records if record["record"] == "sample")
        self.assertEqual((sample["phase"], sample["eligibility"]), ("round", "failed"))
        self.assertIn("has no round terminal", sample["error"])
        self.assertEqual(sample["readiness"]["status"], "verified")
        self.assertIn("refresh", sample)
        self.assertEqual(sample["refresh"], {
            "completed": False,
            "publication_count": 1,
            "terminal_received": False,
            "publications": [{
                "elapsed_ms": 0,
                "freshness": "current",
                "partial": True,
                "session_prepared": False,
                "usage_coverage": "complete",
                "session_coverage": "complete",
                "warning_codes": ["health_unavailable", "sessions_unavailable", "work_signals_unavailable"],
                "unrecognized_warning_count": 0,
            }],
        })
        self.assertEqual(history[-1], "round")
        self.assertEqual(records[-1]["counts"], {"eligible": 0, "polluted": 0, "failed": 1})
        self.assertEqual(records[-1]["distributions"], {})

    def test_no_eligible_trials_still_emit_explicit_summary(self):
        with patch.dict(HARNESS, power_pollution=lambda reasons, *_: reasons.add("battery_power")):
            status, records, _ = self.serving_trial_flow("ready-zero")
        self.assertEqual(status, 3)
        summary = records[-1]
        self.assertEqual(summary["record"], "summary")
        self.assertEqual(summary["load_sample_status"], "no_eligible_load_samples")
        self.assertEqual(summary["counts"], {"eligible": 0, "polluted": 2, "failed": 0})
        self.assertEqual(summary["distributions"], {})

    def test_readiness_gates_stop_the_trial_at_the_expected_boundary(self):
        for scenario, fault, stopped_after, eligibility, message in (
            ("ready-zero", "stale", "untimed-readiness", "failed", "requested serving path"),
            ("ready-zero", "incomplete_coverage", "untimed-readiness", "failed", "requested serving path"),
            ("unready-zero", "unexpected_ready", "untimed-readiness", "failed", "requested serving path"),
            ("ready-zero", "unsettled", "untimed-readiness", "polluted", "scanner_settle_timeout_after_state_prewarm"),
            ("ready-zero", "undrained", "untimed-state-prewarm", "failed", "prewarm worker did not drain"),
        ):
            with self.subTest(fault=fault):
                status, records, history = self.serving_trial_flow(scenario, fault=fault, trials=1)
                self.assertEqual(status, 3 if eligibility == "polluted" else 1)
                sample = next(row for row in records if row["record"] == "sample")
                self.assertEqual(sample["eligibility"], eligibility)
                self.assertEqual(history[-1], stopped_after)
                self.assertNotIn("round", history)
                self.assertIn(message, sample["error"] if eligibility == "failed" else sample["pollution"])
                self.assertIn("readiness", sample)
                self.assertEqual(records[-1]["refresh_counts"], {"completed": 0, "incomplete": 0})

    def test_missing_final_prewarm_keeps_sanitized_publication_evidence(self):
        for fault, terminal_received, message in (
                ("missing_final", True, "did not emit a fully prepared publication"),
                ("missing_terminal", False, "has no round terminal")):
            with self.subTest(fault=fault):
                status, records, history = self.serving_trial_flow("ready-zero", fault=fault, trials=1)
                self.assertEqual(status, 1)
                self.assertEqual(history, ["untimed-state-prewarm"])
                failed = next(row for row in records if row["record"] == "sample")
                self.assertIn(message, failed["error"])
                self.assertIn("readiness", failed)
                self.assertIn("prewarm", failed["readiness"])
                evidence = failed["readiness"]["prewarm"]
                self.assertEqual(evidence["publication_count"], 1)
                self.assertIs(evidence["terminal_received"], terminal_received)
                self.assertIs(evidence["completed"], terminal_received)
                publication = evidence["publications"][0]
                self.assertIs(publication["session_prepared"], False)
                self.assertEqual(publication["warning_codes"],
                                 ["health_unavailable", "sessions_unavailable", "work_signals_unavailable"])
                self.assertEqual(publication["unrecognized_warning_count"], 1)
                self.assertNotIn("/Users/private", json.dumps(failed))
                self.assertNotIn("b" * 32, json.dumps(failed))

    def test_ready_measured_guard_rejects_late_fallback_in_trial_flow(self):
        status, records, history = self.serving_trial_flow("ready-zero", fault="measured_fallback", trials=1)
        self.assertEqual(status, 1)
        failed = next(row for row in records if row["record"] == "sample")
        self.assertEqual((failed["phase"], failed["eligibility"]), ("round", "failed"))
        self.assertIn("final-only prepared publication", failed["error"])
        self.assertIn("readiness", failed)
        self.assertEqual(failed["readiness"]["status"], "verified")
        self.assertEqual(failed["refresh"]["publication_count"], 2)
        self.assertEqual(history[-1], "round")
        self.assertEqual(records[-1]["counts"], {"eligible": 0, "polluted": 0, "failed": 1})

    def test_pid_birth_mismatch_does_not_signal(self):
        sent = []

        class Kernel:
            def identity(self, _pid):
                return 7, 1, 3, 2

            def usage(self, _pid):
                return (2, 0, 0, 0, 0, 0)

            def signal(self, *what):
                sent.append(what)

        tree = HARNESS["Tree"](Kernel(), self.work / "candidate", 75)
        with patch.object(os, "kill") as kill:
            for birth, signalled in ((1, []), (2, [(41000, 7, signal.SIGKILL)])):
                tree.owned[41000] = birth
                tree.signal_owned(41000, signal.SIGKILL)
                self.assertEqual(sent, signalled)
            kill.assert_not_called()

    def test_control_removes_only_what_it_made(self):
        state, original = self.home / ".agentdeck", self.work / "original-state"
        state.mkdir()
        (state / "foreign").write_text("kept")
        with self.assertRaisesRegex(HARNESS["Refusal"], "left alone"):
            with HARNESS["restored_inputs"](SimpleNamespace(input_identity=None), self.home, original):
                self.fail("a foreign state was taken for the run's own")
        self.assertEqual((state / "foreign").read_text(), "kept")
        # Another one took its place while the trial ran, or just before it.
        HARNESS["shutil"].rmtree(state)
        original.mkdir()
        (original / "seed").write_bytes(b"frozen")
        mkdir = Path.mkdir

        def foreign():
            mkdir(state)
            (state / "foreign").write_text("kept")
        with patch.dict(HARNESS, input_digest=lambda _home: None):
            with self.assertRaisesRegex(HARNESS["Refusal"], "left alone"):
                with HARNESS["restored_inputs"](SimpleNamespace(input_identity=None), self.home, original):
                    HARNESS["shutil"].rmtree(state)
                    foreign()
            self.assertEqual((state / "foreign").read_text(), "kept")
            HARNESS["shutil"].rmtree(state)
            with patch.object(Path, "mkdir", lambda path, **options: (foreign(), mkdir(path, **options))), self.assertRaises(FileExistsError):
                with HARNESS["restored_inputs"](SimpleNamespace(input_identity=None), self.home, original):
                    self.fail("a foreign state was taken for the run's own")
            self.assertEqual((state / "foreign").read_text(), "kept")

        with self.assertRaisesRegex(HARNESS["Refusal"], "left alone"):
            with HARNESS["private_work"](self.root) as work:
                work.rename(self.root / "moved")
                work.mkdir()
                (work / "foreign").write_text("kept")
        self.assertEqual((work / "foreign").read_text(), "kept")
        with HARNESS["private_work"](self.root) as own:
            (own / "own").write_text("")
        self.assertEqual([path for path in self.root.iterdir() if path.name.startswith("m.")], [work])


def serving_fixture(identifier, prepared=True):
    warnings = [] if prepared else ["sessions_unavailable", "work_signals_unavailable", "health_unavailable"]
    return {"header": {"publication_id": identifier, "freshness": "current", "session_prepared": prepared,
                       "usage_coverage": {"state": "complete"}, "session_coverage": {"state": "complete"}},
            "payload": {"partial": not prepared, "warnings": warnings}}


class EntrypointTests(unittest.TestCase):
    def test_unimplemented_modes_exit_nonzero(self):
        for mode in ("handoff", "compare"):
            with self.subTest(mode=mode):
                result = subprocess.run(["/bin/bash", str(SCRIPT), mode], capture_output=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("尚未实现", result.stderr.decode())
                self.assertEqual(result.stdout, b"")

    def test_idle_values_only_use_same_birth_counters(self):
        sample = HARNESS["sample_idle"](
            [(10.0, {4: (51, 6_000_000, 8000, 8, 20, 19)}),
             (10.5, {4: (51, 8_000_000, 7000, 9, 22, 21)}),
             (11.0, {4: (52, 9_000_000, 6000, 14, 29, 25)})], 10, 11)
        self.assertEqual(sample["cpu_ms"], 2)
        self.assertEqual(sample["peak_rss_bytes"], 8000)
        self.assertEqual(sample["package_idle_wakeups_s"], 1)
        self.assertEqual(sample["interrupt_wakeups_s"], 2)
        self.assertIsNone(sample["energy_nj"])
        self.assertEqual(sample["energy_missing_reason"], "user_decision_2026_12_29")

    def test_energy_unavailable_is_null_even_on_an_empty_tree(self):
        sample = HARNESS["sample_idle"]([(10, {}), (11, {})], 10, 11, "intel counter unavailable")
        self.assertIsNone(sample["energy_nj"])
        self.assertEqual(sample["energy_missing_reason"], "user_decision_2026_12_29")
        self.assertEqual(sample["energy_platform_reason"], "intel counter unavailable")
        self.assertEqual(HARNESS["mach_ns"](24, (125, 3)), 1000)
        unit = HARNESS["cpu_counter_unit"]
        self.assertEqual(unit(24_000_000, 1_000_000_000, (125, 3)), "mach_ticks")
        self.assertEqual(unit(1_000_000_000, 1_000_000_000, (125, 3)), "nanoseconds")

    def test_pollution_threshold_defaults_are_unchanged(self):
        try:
            args = HARNESS["parse"]([
                "--root", "/private/tmp/ad-r.FIXTURE", "--binary", "/private/tmp/candidate",
                "--commit", "a" * 40, "--sha256", "b" * 64, "--build", "test", "--scenario", "synthetic",
            ])
        except SystemExit as error:
            self.fail(f"default thresholds no longer parse: exit {error.code}")
        self.assertEqual((args.max_foreign_cpu, args.min_idle), (75, 85))

    def test_cold_excludes_attempts_when_scanners_are_busy(self):
        for before, peak, after, reason in (
                ("timeout", 0, "settled", "scanner_busy_before_cold"),
                ("settled", 88, "settled", "scanner_busy_at_cold_launch"),
                ("settled", 0, "timeout", "scanner_settle_timeout_after_cold")):
            with self.subTest(reason=reason), tempfile.TemporaryDirectory() as temporary:
                work = Path(temporary)
                candidate = work / "candidate"
                candidate.write_bytes(b"fixture")
                launched = []
                emitted = []
                settle = iter((before, after))

                class ProbeTree:
                    def __init__(self, *_args, **_kwargs):
                        self.host_samples = [{"host_idle_percent": 95,
                                              "security_scanner_ps_cpu_percent": {"xprotectservice": peak}}]
                        self.scanner_points = [(100, {}), (101, {})]
                        self.pollution = set()

                    def sample(self, *_args, **_kwargs):
                        pass

                    start_sampling = sample

                    def check_sampler(self):
                        pass

                    stop_sampling = close = check_sampler

                def execute(*args):
                    launched.append(args)
                    return 100.0

                options = SimpleNamespace(cold_attempts=1, cold_samples=1, timeout=5,
                                          max_foreign_cpu=75, min_idle=85)
                power = {"source": "AC Power"}
                with patch.dict(HARNESS, Tree=ProbeTree, version_execution=execute, power_state=lambda: power,
                                wait_for_scanner_quiet=lambda *_: {"status": next(settle)},
                                emit=lambda _, **data: emitted.append(data)):
                    summary, failed = HARNESS["run_cold_phase"](options, work, work, candidate, None,
                                                               {}, power, lambda _: [])
                self.assertEqual(len(launched), int(before == "settled"))
                self.assertIn(reason, emitted[0]["pollution"])
                self.assertEqual(summary["n"], 0)
                self.assertEqual(failed, 0)

    def test_ready_measurement_rejects_intermediate_or_partial_publication(self):
        ready = HARNESS["serving_shape"](serving_fixture("a" * 32))
        early = HARNESS["serving_shape"](serving_fixture("b" * 32, prepared=False))
        HARNESS["check_measured_ready"]("ready-zero", {"publications": [ready]})
        for publications in ([], [early], [early, ready], [ready, ready]):
            with self.subTest(count=len(publications)):
                with self.assertRaisesRegex(HARNESS["Refusal"], "final-only"):
                    HARNESS["check_measured_ready"]("ready-change", {"publications": publications})

    def test_partial_read_reports_only_allowlisted_codes_and_path_evidence(self):
        identifier = "a" * 32
        snapshot = serving_fixture(identifier, prepared=False)
        snapshot["payload"]["data"] = {"session_name": "sensitive topic", "path": "/Users/private"}
        snapshot["header"]["session_coverage"]["state"] = "untrusted_state"
        envelope = {"command": "desktop.serving", "partial": True, "data": snapshot,
                    "warnings": ["health_unavailable", "sessions_unavailable", "work_signals_unavailable",
                                 "/Users/private", "secret_label"]}
        for identifiers, branch, ordinal in (([], "today_only_fallback", None),
                                              ([identifier], "published_snapshot_read", 1)):
            with self.subTest(branch=branch):
                with self.assertRaises(HARNESS["PartialRead"]) as error:
                    HARNESS["check_read"]("serving_v2", envelope, identifiers)
                diagnostic = error.exception.diagnostics
                self.assertEqual(diagnostic["observed_path"], branch)
                self.assertEqual(diagnostic["round_publication_index"], ordinal)
                self.assertEqual(diagnostic["unrecognized_warning_count"], 2)
                self.assertEqual(diagnostic["warning_codes"],
                                 ["health_unavailable", "sessions_unavailable", "work_signals_unavailable"])
                self.assertEqual(diagnostic["usage_coverage"], "complete")
                self.assertIsNone(diagnostic["session_coverage"])
                self.assertIs(diagnostic["session_prepared"], False)
                serialized = json.dumps(diagnostic)
                for forbidden in ("sensitive topic", "/Users/private", "untrusted_state", "secret_label", identifier):
                    self.assertNotIn(forbidden, serialized)

    def test_cold_phase_executes_each_distinct_clone_through_launcher(self):
        with tempfile.TemporaryDirectory() as temporary:
            work = Path(temporary)
            candidate = work / "candidate"
            candidate.write_bytes(b"fixture")
            launches = []
            emitted = []

            class ProbeTree:
                def __init__(self, _kernel, binary, _process_limit, *, cold_scan):
                    self.binary = binary
                    self.host_samples = [{"host_idle_percent": 95}]
                    self.scanner_points = [(100, {}), (101, {})]
                    self.pollution = {"host_cpu_busy"} if not launches else set()
                    self.exits = {}
                    self.cold_scan = cold_scan

                def start(self, argv, _env, _cwd, log):
                    exe = Path(argv[3])
                    launches.append((exe, exe.samefile(candidate), argv[-1], self.cold_scan))
                    log.write_text("version")
                    self.exits[42] = SimpleNamespace(wait=lambda _: 0, at=100.2)
                    return SimpleNamespace(pid=42)

                def sample(self, _min_idle, **_kwargs):
                    pass

                start_sampling = sample

                def check_sampler(self):
                    pass

                stop_sampling = close = check_sampler

            args = SimpleNamespace(cold_attempts=3, cold_samples=2, timeout=5,
                                   max_foreign_cpu=75, min_idle=85)
            power = {"source": "AC Power"}

            def foreground(executable):
                return ["/usr/bin/sandbox-exec", "-p", "profile", str(executable)]

            with patch.dict(HARNESS, Tree=ProbeTree, time=SimpleNamespace(monotonic=lambda: 100),
                            power_state=lambda: power,
                            wait_for_scanner_quiet=lambda *_: {"status": "settled"},
                            emit=lambda record, **data: emitted.append((record, data))):
                summary, failed = HARNESS["run_cold_phase"](args, work, work, candidate, None,
                                                           {}, power, foreground)
            self.assertEqual(launches, [(work / f"cold-executable-{i}", False, "--version", True)
                                        for i in range(1, 4)])
            self.assertEqual(summary["attempted"], 3)
            self.assertEqual(summary["n"], 2)
            self.assertEqual(summary["p95_ms"], 200)
            self.assertEqual([row["eligibility"] for _, row in emitted],
                             ["polluted", "eligible", "eligible"])
            self.assertEqual(failed, 0)

    def test_cold_p95_requires_enough_eligible_independent_executions(self):
        good = {"eligibility": "eligible", "first_exec_ms": 100}
        bad = {"eligibility": "polluted", "first_exec_ms": 900}
        stats = HARNESS["cold_distribution"]([good, bad], 2)
        self.assertEqual((stats["n"], stats["status"], stats["p95_ms"]),
                         (1, "insufficient_eligible_samples", None))
        self.assertIsNone(HARNESS["cold_distribution"]([good], 1)["p95_ms"])

    def test_power_change_and_battery_are_pollution(self):
        on_ac = {"source": "AC Power", "low_power_mode": "0"}
        low_power = {"source": "AC Power", "low_power_mode": "1"}
        battery = {"source": "Battery Power", "low_power_mode": "0"}
        for before, after, reason in ((on_ac, battery, {"battery_power", "power_state_changed"}),
                                      (battery, battery, {"battery_power"}),
                                      (on_ac, low_power, {"power_state_changed"}),
                                      (on_ac, on_ac, set())):
            with self.subTest(before=before, after=after):
                pollution = set()
                HARNESS["power_pollution"](pollution, before, before, after)
                self.assertEqual(pollution, reason)

    def test_terminal_requires_both_domains_and_consumes_independent_exit_timestamp(self):
        with tempfile.TemporaryDirectory() as temporary:
            log = Path(temporary) / "round.json"
            done = threading.Event()
            done.set()
            exit_observation = SimpleNamespace(done=done, process=SimpleNamespace(returncode=0),
                                               at=100.125, method="kqueue_note_exit")
            result = {"usage": {"state": "completed"}, "session": {"state": "completed"},
                      "stages": {}}

            def write():
                log.write_text(json.dumps({"schema_version": 2, "command": "desktop.bootstrap",
                                           "type": "terminal", "data": result}) + "\n")

            write()
            with patch.dict(HARNESS, time=SimpleNamespace(monotonic=lambda: 100.4)):
                sample = HARNESS["terminal"](log, 100, exit_observation, 2)
                self.assertEqual(sample["exit_ms"], 125)
                self.assertEqual(sample["terminal_ms"], 400)
                result["session"] = {"state": "failed", "error_code": "fixture"}
                write()
                with self.assertRaisesRegex(HARNESS["Refusal"], "did not complete"):
                    HARNESS["terminal"](log, 100, exit_observation, 2)

    def test_only_numeric_measurements_enter_summary(self):
        sample = {
            "eligibility": "eligible",
            "startup": {"warm_exec_ms": [5, None, 8], "raw_numeric_metadata": [1, 2]},
            "refresh": {"publication_count": 2, "publications": [{"partial": True}, {"partial": False}],
                        "terminal_ms": True, "exit_ms": float("inf")},
            "reads": {"serving_v2": {"repeat_ms": [7, {"path": "not a metric"}]}},
            "idle": {"energy_nj": None, "pid_counts": [2, 1]},
            "locks": {"cancel": {"latest_progress_at_cancel": None},
                      "write_wait": {"usage_publication_wait_ms": [6, float("nan")]}},
        }
        summary = HARNESS["summarize"]([sample])
        for invalid in ("refresh.terminal_ms", "refresh.exit_ms", "write_wait.usage_publication_wait_ms"):
            self.assertNotIn(invalid, summary)
        self.assertEqual(summary, {
            "startup.warm_exec_ms": {"n": 2, "missing": 1, "median": 6.5, "p95": 8},
            "refresh.publication_count": {"n": 1, "missing": 0, "median": 2, "p95": 2},
            "idle.energy_nj": {"n": 0, "missing": 1, "median": None, "p95": None},
        })

    def test_p95_uses_upper_rank_of_eligible_samples(self):
        sample = {"eligibility": "eligible", "startup": {"warm_exec_ms": list(range(1, 21))},
                  "reads": {}, "refresh": {}, "idle": {}, "locks": {}}
        self.assertEqual(HARNESS["summarize"]([sample])["startup.warm_exec_ms"],
                         {"n": 20, "missing": 0, "median": 10.5, "p95": 19})

    def test_apple_python_shim_refused_before_execution(self):
        result = subprocess.run(["/bin/bash", str(SCRIPT), "control", "--help"],
                                env=dict(os.environ, AGENTDECK_RESIDENT_PYTHON="/usr/bin/python3"),
                                capture_output=True, text=True, timeout=5)
        self.assertIn("outside the Apple developer tool shims", result.stderr)
        self.assertNotEqual(result.returncode, 0)

    def test_unobservable_idle_window_is_an_error(self):
        with self.assertRaisesRegex(HARNESS["Refusal"], "fewer than two"):
            HARNESS["sample_idle"]([(1, {})], 1, 1)


def lifecycle_calls(**changed):
    return {**{name: [{"status": 0, "code": None, "in_window": True}] for name in HARNESS["CLI_CALLS"]}, **changed}


def drain_record(took=850, began=150, finished=True, within=True):
    return {"finished": finished, "within_budget": within, "ms": took, "began_ms": began}


def drained(*records, asked=100, ended=1_000, slept=0, faults=(), status=0):
    """What was seen of an exit: asked and ended in milliseconds of the run."""
    return {"ms": ended - asked + slept, "status": status, "drain": {
        "records": list(records), "asked_ms": asked, "ended_ms": ended, "slept_ms": slept, "query_faults": list(faults)}}


def update_step(listed=True, **fields):
    return {"session": "s", "listed": listed, "complete": listed is not None, "publication": "p", "workers": [7], "still_working": False,
            "why": None, "slept_ms": 0, **fields}


def lifecycle_phase(name, **fields):
    phase = {"phase": name, "calls": lifecycle_calls(), "two_workers_ms": 0, "foreign_scan_owners": [],
             "app_alive": name != "not_started", "reader_seen": name != "not_started",
             "observed": dict.fromkeys(HARNESS["OBSERVATIONS"].get(name, {}), True)}
    if name in ("quit", "crashed"):
        phase.update(app_alive=False, exit=drained(drain_record()) if name == "quit" else {"ms": 900, "drain": None, "status": -signal.SIGKILL},
                     children_at_exit=[], left=[], started_after_exit=[], request=[100, 101],
                     kept_cli={"status": 0, "code": None}, scan_across_the_request={"began_ms": 50, "ended_ms": 400})
    phase.update({"slept": {"slept_ms": 31_000}, "upgraded": {"new_bundle": True},
                  "running": {"automatic_update": {"client_excluded": False, "on": update_step(), "off": update_step(False, workers=[]), "on_again": update_step()}}}.get(name, {}))
    if name in HARNESS["WINDOWS"]:
        phase[HARNESS["WINDOWS"][name]] = lifecycle_calls()
    return {**phase, **fields}


def lifecycle_run():
    return [lifecycle_phase("not_started"), lifecycle_phase("running"),
            *(lifecycle_phase("quit", route=route) for route in HARNESS["ROUTES"]),
            *(lifecycle_phase(name) for name in ("crashed", "suspended", "slept", "upgraded"))]


def native_image(*strings, magic=b"\xcf\xfa\xed\xfe", loads=()):
    """`loads` are (load command, path) pairs: 0xc a library, 0x1c a search path."""
    commands = b""
    for kind, name in loads:
        text = name.encode() + b"\0"
        text += bytes(-len(text) % 8)
        commands += struct.pack("<6I", kind | (0x80000000 if kind == 0x1c else 0), 24 + len(text), 24, 0, 0, 0) + text
    header = magic + bytes(8) + struct.pack("<3I", 2, len(loads), len(commands)) + bytes(8)
    return header + commands + b"\0".join(strings) + b"\0"


def go_helper(commit="a" * 40, modified="false"):
    """The build information as `go build` lays it out inline."""
    def text(value):
        length, size = b"", len(value)
        while size >= 128:
            length, size = length + bytes([size & 127 | 128]), size >> 7
        return length + bytes([size]) + value
    module = "path\tgithub.com/kitdine/agent-deck/cmd/agentdeck\n" + "".join(
        f"build\t{key}={value}\n" for key, value in
        {"GOOS": "darwin", "vcs.revision": commit, "vcs.modified": modified}.items())
    wrapped = bytes.fromhex("3077af0c9274080241e1c107e6d618e6") + module.encode() + bytes.fromhex("f932433186182072008242104116d8f2")
    return native_image() + b"\xff Go buildinf:\x08\x02" + bytes(16) + text(b"go1.27.5") + text(wrapped)


def acceptance_bundle(path, executable=None, helper=None, **info):
    """Files only, never run: the bytes that the admission reads."""
    suffix = path.stem.removeprefix("AgentDeckAcceptance-")
    for part in ("MacOS", "Helpers"):
        (path / "Contents" / part).mkdir(parents=True)
    (path / "Contents/Info.plist").write_bytes(HARNESS["plistlib"].dumps(
        {"CFBundleIdentifier": "com.kitdine.agentdeck.acceptance." + suffix, "CFBundleExecutable": "AgentDeck",
         "AgentDeckAppGroupIdentifier": HARNESS["DEBUG_APP_GROUP"], **info}))
    for name, data in (("MacOS/AgentDeck", executable or native_image(*HARNESS["ISOLATING_BUILD"])),
                       ("Helpers/agentdeck", helper or go_helper())):
        (path / "Contents" / name).write_bytes(data)
        (path / "Contents" / name).chmod(0o700)
    return path


class LifecycleJudgementTests(unittest.TestCase):
    WIDGET = HARNESS["NOT_OBSERVED_HERE"]

    def judge(self, phase=None, real_sleep=True, **fields):
        phases = lifecycle_run()
        for each in phases:
            if each["phase"] == phase:
                each.update(fields)
        return HARNESS["judge_lifecycle"](phases, real_sleep)

    def test_a_complete_run_lacks_only_the_widget(self):
        # The App has no extension here: an operator's yes could be about the
        # installed App's Widget, so the mode asks nothing and claims nothing.
        self.assertEqual(self.judge(), {"verdict": "incomplete", "failures": [], "missing": [self.WIDGET]})
        self.assertNotIn("Widget", "".join(text for each in HARNESS["OBSERVATIONS"].values() for text in each.values()))

    def test_a_failure_inside_the_event_is_not_made_good_by_a_later_success(self):
        refused = {"status": 1, "code": "state_ownership_refused", "in_window": True}
        late = {"status": 0, "code": None, "in_window": False}
        for phase, field in (("quit", "calls_requested_during_exit"), ("crashed", "calls_requested_during_exit"),
                             ("suspended", "calls_while_suspended"), ("upgraded", "calls_without_a_bundle")):
            for attempts, failure in (([refused], "state_ownership_refused"), ([refused, late], "failed_before_success")):
                with self.subTest(phase=phase, attempts=attempts):
                    result = self.judge(phase, **{field: lifecycle_calls(read=attempts)})
                    self.assertEqual(result["verdict"], "fail")
                    self.assertEqual({":".join(each.split(":")[-3:]) for each in result["failures"]}, {f"{field}:read:{failure}"})

    def test_a_command_that_missed_the_event_is_missing(self):
        late = [{"status": 0, "code": None, "in_window": False}]
        for phase, field in (("suspended", "calls_while_suspended"), ("upgraded", "calls_without_a_bundle")):
            for window, names in ((lifecycle_calls(maintain=late), ["maintain"]), ({}, ["scan", "read", "maintain"]),
                                  (None, ["scan", "read", "maintain"])):
                with self.subTest(phase=phase, window=window):
                    result = self.judge(phase, **{field: window})
                    self.assertEqual((result["verdict"], result["failures"]), ("incomplete", []))
                    self.assertEqual(result["missing"], [self.WIDGET, *(f"{phase}:{field}:{name}" for name in names)])
        self.assertEqual(self.judge("quit", calls_requested_during_exit=lifecycle_calls(scan=late))["missing"],
                         [self.WIDGET, *(f"quit:{route}:calls_requested_during_exit:scan" for route in HARNESS["ROUTES"])])
        # Nothing can be started while a killed App ends.
        self.assertEqual(self.judge("crashed", calls_requested_during_exit=lifecycle_calls(scan=late))["missing"], [self.WIDGET])

    def test_busy_inside_the_event_may_get_through_after_it(self):
        busy = {"status": 1, "code": "state_busy", "in_window": True}
        late = {"status": 0, "code": None, "in_window": False}
        for attempts, failures in (([busy, late], []), ([busy], ["suspended:calls_while_suspended:maintain:state_busy"])):
            with self.subTest(attempts=attempts):
                result = self.judge("suspended", calls_while_suspended=lifecycle_calls(maintain=attempts))
                self.assertEqual((result["failures"], result["missing"]), (failures, [self.WIDGET]))

    def test_each_broken_property_fails_the_run(self):
        updates = lifecycle_phase("running")["automatic_update"]
        silent, late = update_step(False, workers=[]), drained(drain_record(24_000, 150), ended=26_151)
        for phase, fields, failure in (
            ("quit", {"exit": None}, "app_did_not_exit"),
            ("quit", {"exit": late}, "drain_budget_missed"),
            ("quit", {"exit": drained(drain_record(), status=-signal.SIGTERM)}, "app_exit_status"),
            ("quit", {"children_at_exit": [7]}, "children_outlived_the_app"),
            ("quit", {"left": [7]}, "processes_left_behind"),
            ("quit", {"started_after_exit": [7]}, "work_replayed_after_exit"),
            ("quit", {"kept_cli": {"status": 1, "code": "runtime_error"}}, "cli_started_before_the_exit_did_not_finish"),
            ("crashed", {"left": [7]}, "processes_left_behind"),
            ("crashed", {"exit": {"ms": 10, "drain": None, "status": 0}}, "app_exit_status"),
            ("running", {"reader_seen": False}, "no_read_only_child"),
            ("running", {"app_alive": False}, "app_not_running"),
            ("running", {"two_workers_ms": 2_001}, "more_than_one_scan_writer"),
            ("running", {"foreign_scan_owners": [7]}, "scan_lock_held_by_a_dead_or_foreign_process"),
            ("slept", {"slept_ms": 0}, "no_real_sleep_observed"),
            ("upgraded", {"new_bundle": False}, "old_bundle_still_running"),
            ("running", {"observed": {"panel_closed": False}}, "panel_closed"),
            # Known to be too long by what the App said alone.
            ("quit", {"exit": drained(drain_record(25_000, 150, False, False), ended=60_000, slept=30_000)}, "drain_budget_missed"),
            ("running", {"automatic_update": {**updates, "on": silent}}, "a_source_change_was_not_followed"),
            ("running", {"automatic_update": {**updates, "off": update_step(), "on_again": None}},
             "a_source_change_was_followed_while_automatic_updates_were_off"),
            ("running", {"automatic_update": {**updates, "on_again": silent}},
             "the_outstanding_change_was_not_followed_after_automatic_updates_came_back"),
        ):
            with self.subTest(phase=phase, failure=failure):
                result = self.judge(phase, **fields)
                self.assertEqual(result["verdict"], "fail")
                self.assertTrue(result["failures"])
                self.assertEqual({each.rsplit(":", 1)[1] for each in result["failures"]}, {failure})

    def test_the_budget_is_met_at_exactly_25_seconds(self):
        budget, close = HARNESS["drain_budget"], ("missing", "too_close_to_the_budget")
        for records, asked, ended, slept, verdict in (
                # The App was busy for a while before it began; that is not the
                # drain. Its begin and the end are known to within a second.
                ([drain_record(23_900, 6_000)], 0, 30_000, 0, ("met", "took_no_longer")),
                ([drain_record(23_900, 6_000)], 0, 30_000.001, 0, close),
                ([drain_record(24_990, 6_000)], 0, 32_000, 0, close),
                ([drain_record(24_990, 6_000)], 0, 32_000.001, 0, ("failed", "took_longer")),
                # Really 25,000.5 ms, which the record cut to 24,999, and really
                # 24,999.9 ms, of which the end was seen 1.1 ms late.
                ([drain_record(24_999, 40_100.8)], 0, 65_100.5, 0, close),
                ([drain_record(24_999, 40_100.9)], 0, 65_101, 0, close),
                # Without the App's record: what contains the drain was short enough.
                ([], 0, 25_000, 0, ("met", "took_no_longer")),
                ([], 0, 25_000.001, 0, ("missing", "no_record")),
                ([], 100, 20_100, 5_000, ("met", "took_no_longer")),
                ([], 100, 20_100, 5_001, ("missing", "no_record"))):
            with self.subTest(records=records, ended=ended, slept=slept):
                self.assertEqual(budget(records, asked, ended, slept, []), verdict)
        # A crash has no drain.
        self.assertEqual(self.judge("crashed")["missing"], [self.WIDGET])

    def test_every_kind_of_evidence_of_the_drain(self):
        """Each kind of observation alone and with each other kind: what proves
        a miss always fails, and nothing passes without a time that contains
        the whole drain."""
        began, seen = 40_000, {"failed": 0, "met": 0, "missing": 0}
        for deadline, completion, clocks, whole, request, fault in itertools.product(
                (None, "over"), (None, "said_over", "long", "short"), ("usable", "slept", "impossible"),
                ("within", "close_below", "close_above", "over"), ("within", "over"), (None, "exit_1")):
            records = []
            moment = began if clocks != "impossible" else 10
            if deadline:
                records.append(drain_record(25_000, moment, False, False))
            if completion:
                records.append({"said_over": drain_record(27_000, moment, True, False), "long": drain_record(25_001, moment),
                                "short": drain_record(900, moment)}[completion])
            ended = began + {"within": 24_000, "close_below": 24_001, "close_above": 26_000, "over": 26_001}[whole]
            slept = 30_000 if clocks == "slept" else 0
            asked = ended + slept - (25_000 if request == "within" else 56_001)
            # Nobody can have asked after the drain began: then the clocks do not tell it.
            usable = bool(records) and clocks == "usable" and asked <= began
            proves_a_miss = bool(deadline) or completion in ("said_over", "long") or usable and whole == "over"
            contains_the_drain = usable and whole == "within" or request == "within"
            expected = "failed" if proves_a_miss else "met" if contains_the_drain else "missing"
            with self.subTest(deadline=deadline, completion=completion, clocks=clocks, whole=whole, request=request, fault=fault):
                answers = {HARNESS["drain_budget"](list(order), asked, ended, slept, [fault] if fault else [])
                           for order in itertools.permutations(records)}
                self.assertEqual(len(answers), 1)
                (verdict, why), = answers
                self.assertEqual(verdict, expected)
                if verdict == "missing":
                    self.assertEqual(why, "too_close_to_the_budget" if usable else "only_a_lower_bound" if records else "log_query_failed" if fault else "no_record")
                result = self.judge("quit", exit=drained(*records, asked=asked, ended=ended, slept=slept, faults=[fault] if fault else []))
                self.assertEqual(any("drain_budget_missed" in each for each in result["failures"]), verdict == "failed")
                self.assertEqual(any("drain_duration" in each for each in result["missing"]), verdict == "missing")
            seen[verdict] += 1
        self.assertTrue(all(seen.values()), seen)

    def test_the_verdict_on_the_drain_agrees_with_what_happened(self):
        """Exits whose real drain is known, seen through what the script gets:
        a duration cut to whole milliseconds, a record written after it was
        read, and an end that is seen late."""
        budget, seen = HARNESS["DRAIN_BUDGET_MS"], set()
        for wait, logged, writing, rest, watching, sleep, visible in itertools.product(
                (0, 3_000, 40_000), (900.7, 24_000, 24_899.9, 24_999.8, 25_000.5, 27_000), (0, 0.8, 900), (0, 0.1, 0.7, 100.2, 6_000),
                (0, 1.1, 900), (0, 5_000, 30_000), ((), ("deadline",), ("completion",), ("deadline", "completion"))):
            # Asked at 0. Every sleep falls after the record: no duration shows it.
            took = logged + writing + rest + sleep
            # The App looks at the budget just before it reads the duration.
            within, began, records = logged < budget + 1, wait + logged + writing - int(logged), []
            if "deadline" in visible and not within:
                records.append(drain_record(budget, wait + writing, False, False))
            if "completion" in visible:
                records.append(drain_record(int(logged), began, True, within))
            verdict, _ = HARNESS["drain_budget"](records, 0, wait + logged + writing + rest + watching, sleep, [])
            self.assertIn(verdict, ("failed" if took > budget else "met", "missing"), (wait, logged, writing, rest, watching, sleep, visible))
            seen.add(verdict)
        self.assertEqual(seen, {"failed", "met", "missing"})

    def test_a_record_once_read_stays(self):
        def line(record, pid=7):
            return json.dumps({"eventMessage": f"app_drain finished={str(record['finished']).lower()} within_budget="
                               f"{str(record['within_budget']).lower()} duration_ms={record['ms']}", "processID": pid,
                               "subsystem": "com.kitdine.agentdeck", "machTimestamp": (record["began_ms"] + record["ms"]) * 1_000_000})
        missed, end = drain_record(25_000, 2_000, False, False), drain_record(27_000, 2_000, True, False)
        for answers, count, faults in (
                ((line(missed), None), ("", None), ("", None)), 1, []), (((line(missed), None), ("", "exit_64"), ("", "timeout")), 1, ["exit_64", "timeout"]), \
                (((line(missed), "exit_1"), (line(missed), None), (line(end), None)), 2, ["exit_1"]), ((("", "exit_1"), (line(missed), None), ("", None)), 1, ["exit_1"]):
            for order in itertools.permutations(answers):
                observer, left = HARNESS["Lifecycle"].__new__(HARNESS["Lifecycle"]), iter(order)
                observer.epoch, observer.kernel, observer.asleep = 0, SimpleNamespace(timebase=(1, 1)), lambda: 0
                observer.app_exit = SimpleNamespace(process=SimpleNamespace(pid=7))
                observer.drain_log = lambda _began: next(left)
                with self.subTest(order=order), patch.dict(HARNESS, LOG_ATTEMPTS=3), patch.object(HARNESS["time"], "sleep", lambda _seconds: None):
                    seen = observer.drain_seen(1, 30, 0)
                    self.assertEqual(HARNESS["drain_budget"](**seen)[0], "failed")
                    if not any(text == line(end) for text, _ in order[:2]):
                        self.assertEqual((len(seen["records"]), sorted(seen["query_faults"])), (count, faults))

    def test_what_is_known_of_a_source_change(self):
        """Every answer of the three steps, and what none of them depends on."""
        judge = HARNESS["automatic_update"]
        for step, listed, complete, workers, working, before, slept, excluded in itertools.product(
                ("on", "off", "on_again"), (True, False, None), (True, False), ([], [7], [7, 8, 9]), (True, False), (True, False, None),
                (0, 30_000), (True, False, None)):
            if listed is False and not complete:
                # An incomplete publication never says that it is not there.
                continue
            seen = {"client_excluded": excluded, "on": update_step(), "off": update_step(before, workers=[])}
            seen[step] = update_step(listed, complete=complete, workers=workers, still_working=working, slept_ms=slept,
                                     why="publication_incomplete" if listed is None else None)
            if excluded or step == "on_again" and (slept or before is not False) or listed is None or not listed and excluded is None:
                expected = "missing"
            elif step == "off":
                expected = "failed" if listed else "missing" if workers else "met"
            elif listed:
                expected = "met" if complete else "missing"
            else:
                expected = "missing" if working else "failed"
            case = (step, listed, complete, workers, working, before, slept, excluded)
            verdict, why = judge(step, seen)
            self.assertEqual(verdict, expected, case)
            self.assertTrue(why, case)
            if step == "on_again" and slept and not excluded:
                self.assertEqual(why, "the_setting_and_a_wake_cannot_be_told_apart")
        for step in HARNESS["AUTOMATIC_STEPS"]:
            self.assertEqual(judge(step, {}), ("missing", "not_taken"))
        # It says what was seen, and not that the setting stopped anything.
        self.assertEqual(judge("off", lifecycle_phase("running")["automatic_update"]), ("met", "no_publication_with_the_change_was_seen"))

    def test_a_request_nobody_saw_proves_nothing_about_its_moment(self):
        routes = HARNESS["ROUTES"]
        for ended, gaps in ((1_000, ["request_time", "cli_running_across_the_exit"]),
                            # It may be the operator who took this long.
                            (40_000, ["request_time", "drain_duration:no_record", "cli_running_across_the_exit"])):
            with self.subTest(ended=ended):
                result = self.judge("quit", request=None, scan_across_the_request=None, exit=drained(ended=ended))
                self.assertEqual((result["verdict"], result["failures"]), ("incomplete", []))
                self.assertEqual(result["missing"], [self.WIDGET, *(f"quit:{route}:{gap}" for route in routes for gap in gaps)])

    def test_only_a_scan_on_both_sides_of_the_request_spans_it(self):
        def scan(began, ended):
            return {"began_ms": began, "ended_ms": ended}
        spanning, request = HARNESS["spanning"], [200, 202]
        # The scan of before ended at 150; the next began at 300 and outlived
        # every later sign of the exit.
        self.assertIsNone(spanning([scan(10, 150), scan(300, 5_000)], request))
        for began, ended, spans in ((10, 400, True), (200, 400, False), (199, 400, True), (10, 202, False), (10, 252, False), (10, 253, True)):
            with self.subTest(began=began, ended=ended):
                self.assertEqual(spanning([scan(began, ended)], request), scan(began, ended) if spans else None)
        self.assertIsNone(spanning([scan(10, 400)], None))

    def test_a_busy_app_does_not_make_the_request_later(self):
        # Asked at 200 ms; the main thread got to it at 500 ms. All that is
        # known of the request is that nobody asked before 100 ms.
        observer = HARNESS["Lifecycle"].__new__(HARNESS["Lifecycle"])
        observer.epoch, observer.kernel, observer.asleep = 0, SimpleNamespace(timebase=(1, 1)), lambda: 0
        observer.app_exit = SimpleNamespace(process=SimpleNamespace(pid=7))
        observer.drain_log = lambda _began: (json.dumps({
            "eventMessage": "app_drain finished=true within_budget=true duration_ms=1500", "processID": 7,
            "subsystem": "com.kitdine.agentdeck", "machTimestamp": 2_000_000_000}), None)

        def starts(*arguments):
            seen = observer.drain_seen(*arguments)
            self.assertEqual([each["ms"] for each in seen["records"]], [1_500])
            return HARNESS["drain_starts"](seen["records"], seen["asked_ms"], seen["ended_ms"], seen["slept_ms"])
        self.assertEqual(starts(0.1, 2.1, 0), [500])
        drain = 0.5
        request = observer.request_seen(0.1, None, None, drain)
        self.assertEqual(request, (0.1, 0.5))
        bounds = [observer.clock(each) for each in request]
        for began, ended, spans in ((300, 900, False), (120, 900, False), (50, 900, True), (50, 520, False)):
            with self.subTest(began=began, ended=ended):
                scan = {"began_ms": began, "ended_ms": ended}
                self.assertEqual(HARNESS["spanning"]([scan], bounds), scan if spans else None)
        # Outside the time in which it can have begun, or across a sleep.
        for before, ended, asleep in ((0.6, 2.1, 0), (0.1, 0.4, 0), (0.1, 2.1, -1)):
            with self.subTest(before=before, ended=ended, asleep=asleep):
                self.assertEqual(starts(before, ended, asleep), [])

    def test_the_drain_began_where_the_app_says_it_did(self):
        def entry(message, **fields):
            return json.dumps({"eventMessage": message, "processID": 7, "subsystem": "com.kitdine.agentdeck",
                               "machTimestamp": 50_000_000_000, **fields})
        def began(*arguments):
            return next((each["began"] for each in HARNESS["drain_records"](*arguments)), None)
        record = "app_drain finished=true within_budget=true duration_ms=1500"
        self.assertEqual(began("Filtering\n" + entry(record) + '\n{"count":1,"finished":1}', 7, (1, 1)), 48.5)
        self.assertEqual(began(entry(record.replace("budget=true", "budget=false")), 7, (1, 1)), 48.5)
        # Apple silicon counts in ticks of 125/3 ns.
        self.assertEqual(began(entry(record, machTimestamp=1_200_000_000), 7, (125, 3)), 48.5)
        # The record of the missed deadline comes by itself, before the end.
        late = entry("app_drain finished=false within_budget=false duration_ms=25000", machTimestamp=73_500_000_000)
        self.assertEqual(HARNESS["drain_records"](late, 7, (1, 1)), [{"finished": False, "within_budget": False, "ms": 25_000, "began": 48.5}])
        for refused in (entry(record, processID=8), entry(record, subsystem="other"), entry("said: " + record),
                        entry(record.replace("finished=true", "finished=maybe")), "", "{}", "[]", "null"):
            with self.subTest(refused=refused):
                self.assertIsNone(began(refused, 7, (1, 1)))

    def test_children_of_a_crashed_app_may_take_a_moment_to_end(self):
        self.assertEqual(self.judge("crashed", children_at_exit=[7])["failures"], [])

    def test_busy_counts_only_when_the_same_command_then_succeeds(self):
        busy, ok = {"status": 1, "code": "state_busy"}, {"status": 0, "code": None}
        other = {"status": 1, "code": "runtime_error"}
        for attempts, failure in (([busy, busy, ok], None), ([busy], "state_busy"), ([other, ok], "failed_before_success"),
                                  ([{"status": 2, "code": None}], "exit_2"), ([], "not_run")):
            with self.subTest(attempts=attempts):
                result = self.judge("suspended", calls=lifecycle_calls(maintain=attempts))
                self.assertEqual(result["failures"], [f"suspended:maintain:{failure}"] if failure else [])

    def test_nothing_unobserved_or_not_run_passes(self):
        answers = dict.fromkeys(HARNESS["OBSERVATIONS"]["running"], True)
        for phase, fields, missing in (
            ("running", {"observed": {**answers, "menu_bar_display": None}}, ["running:menu_bar_display"]),
            ("crashed", {"scan_across_the_request": None}, ["crashed:cli_running_across_the_exit"]),
            ("running", {"automatic_update": None}, [f"running:automatic_update:{step}:not_taken" for step in HARNESS["AUTOMATIC_STEPS"]]),
            ("running", {"automatic_update": {"client_excluded": False, "on": update_step(), "off": None, "on_again": None}},
             ["running:automatic_update:off:not_taken", "running:automatic_update:on_again:not_taken"]),
        ):
            with self.subTest(missing=missing):
                self.assertEqual(self.judge(phase, **fields), {"verdict": "incomplete", "failures": [], "missing": [self.WIDGET, *missing]})
        for index, name in enumerate(("not_started", "running", "quit:user", "quit:terminate", "quit:sigterm", "crashed", "suspended")):
            phases = lifecycle_run()
            del phases[index]
            with self.subTest(name=name):
                result = HARNESS["judge_lifecycle"](phases, True)
                self.assertEqual((result["verdict"], result["missing"]), ("incomplete", [self.WIDGET, name]))

    def test_a_gap_never_hides_a_failure_beside_it(self):
        # Everything that can be missing of an exit is, and something failed.
        unknown = {"request": None, "scan_across_the_request": None, "calls_requested_during_exit": {}}
        for fields, failure in (({"exit": drained(drain_record(25_000, 150, False, False), ended=60_000, slept=30_000)}, "drain_budget_missed"),
                                ({"exit": None}, "app_did_not_exit"),
                                ({"kept_cli": {"status": 1, "code": "x"}}, "cli_started_before_the_exit_did_not_finish")):
            with self.subTest(failure=failure):
                result = self.judge("quit", **unknown, **fields)
                self.assertEqual(result["verdict"], "fail")
                self.assertEqual(result["failures"], [f"quit:{route}:{failure}" for route in HARNESS["ROUTES"]])
                self.assertFalse(any("drain_duration" in gap for gap in result["missing"]))
                self.assertEqual(sum("request_time" in gap for gap in result["missing"]), 3)

    def test_a_simulated_power_event_never_stands_in_for_real_sleep(self):
        phases = [each for each in lifecycle_run() if each["phase"] != "slept"]
        self.assertEqual(HARNESS["judge_lifecycle"](phases, False), {"verdict": "incomplete", "failures": [], "missing": [self.WIDGET, "slept"]})
        self.assertEqual(HARNESS["judge_lifecycle"](phases, True)["failures"], ["slept:not_run"])

    def test_sleep_is_the_part_uptime_does_not_count(self):
        self.assertEqual(HARNESS["asleep_ms"]((100.0, 50.0), (160.0, 70.0)), 40_000)

    def test_processes_are_found_by_parent_and_by_bundle(self):
        app = "/b/AgentDeckAcceptance-x.app"
        helper = app + "/Contents/Helpers/agentdeck"
        rows = {10: (1, "AgentDeck"), 11: (10, helper + " desktop-resident"), 12: (10, helper + " telemetry serve --owner app"),
                13: (1, helper + " --state-dir /s scan-worker"), 14: (11, "/bin/cat"), 15: (1, "/other/agentdeck desktop-resident"),
                16: (1, helper + " desktop quota-refresh")}
        paths = {11: helper, 12: helper, 13: helper, 15: "/other/agentdeck", 16: helper}
        found = HARNESS["app_processes"]
        self.assertEqual(found(rows, 10, paths, (app,)),
                         {10: (1, "app"), 11: (10, "reader"), 12: (10, "listener"), 13: (1, "worker"), 14: (11, "call"), 16: (1, "call")})
        # Without the App its helpers are still this run's.
        self.assertEqual(list(found(rows, None, paths, (app,))), [11, 12, 13, 16])

    def test_intervals_show_when_an_owner_changes(self):
        samples = [{"at": 5 + at, "locks": locks} for at, locks in
                   ((0, {}), (1, {"scan.lock": 7}), (2, {"scan.lock": 7}), (3, {"scan.lock": 8}), (4, {}), (5, {"state.lock": 8}))]
        self.assertEqual(HARNESS["intervals"](samples, "locks"),
                         [[1000, 3000, "scan.lock", 7], [3000, 4000, "scan.lock", 8], [5000, 5000, "state.lock", 8]])

    def test_two_workers_count_only_while_they_stay_together(self):
        samples = [{"at": at, "two": two} for at, two in ((0, True), (1, True), (2, False), (3, True), (4.5, True))]
        self.assertEqual(HARNESS["longest_ms"](samples, lambda each: each["two"]), 1_500)


@unittest.skipUnless(DARWIN, "Darwin process observation")
class LifecycleTests(unittest.TestCase):
    """The observer with a stand-in: shell scripts take the place of the App
    and the CLI. No AgentDeck App is built, registered or opened. Nothing here
    signals a process that the test itself did not start."""
    COMMIT = "a" * 40
    # The system examines every executable file before its first run, one after
    # the other: about half a second each, also for those of other tests.
    PATIENCE = 60

    @staticmethod
    def exists(pid):
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            return False
        return True

    def pid_in(self, name):
        path = self.home / name
        until = time.monotonic() + self.PATIENCE
        while not (path.exists() and path.read_text().strip()):
            self.assertLess(time.monotonic(), until, f"{name} was not written")
            time.sleep(0.01)
        return int(path.read_text())

    def setUp(self):
        self.root = Path(subprocess.check_output(
            ["/usr/bin/mktemp", "-d", "/private/tmp/agentdeck-menubar-acceptance.XXXXXX"], text=True).strip())
        self.addCleanup(HARNESS["shutil"].rmtree, self.root)
        self.home = self.root / "home"
        self.home.mkdir(mode=0o700)
        (self.home / ".agentdeck-dev").mkdir(mode=0o700)
        self.work = self.root / "l"
        self.work.mkdir(mode=0o700)
        # The kernel shows the interpreter of a script. Only this comparison
        # is told so: what belongs to the run is never derived from it.
        real = HARNESS["image_identity"]

        def image_identity(path):
            first = Path(path).read_bytes().split(b"\n", 1)[0]
            return real(first[2:].decode()) if first.startswith(b"#!") else real(path)
        patcher = patch.dict(HARNESS, image_identity=image_identity)
        patcher.start()
        self.addCleanup(patcher.stop)

    def script(self, name, text):
        path = self.root / name
        path.write_text("#!/bin/sh\n" + text)
        path.chmod(0o700)
        return path

    def native(self, path):
        """A native executable that only this test has: it waits as long as it
        is told to. The system runs a copy of its own tool only signed anew."""
        HARNESS["shutil"].copyfile("/bin/sleep", path)
        path.chmod(0o700)
        subprocess.run(["/usr/bin/codesign", "--force", "--sign", "-", path], check=True, stderr=subprocess.DEVNULL)
        subprocess.run([path, "0"], check=True)
        return path

    def lifecycle(self, app="exit 0\n", cli='echo "{}"\n', timeout=PATIENCE, watch=True, helper=None, say=None, tell=None):
        source = acceptance_bundle(self.root / "AgentDeckAcceptance-x.app", ("#!/bin/sh\n" + app).encode())
        (source / "content").write_text("old")
        if helper is not None:
            (source / "Contents/Helpers/agentdeck").unlink()
            helper(source / "Contents/Helpers/agentdeck")
        private = self.work / "agentdeck"
        private.write_text("#!/bin/sh\n" + cli)
        private.chmod(0o700)
        args = SimpleNamespace(app=source, home=self.home, timeout=timeout, commit=self.COMMIT, sha256=HARNESS["sha256"](private),
                               app_sha256=HARNESS["bundle_digest"](source), suspend_seconds=0.3)
        observer = HARNESS["Lifecycle"](args, self.work, private, HARNESS["Darwin"](),
                                        SimpleNamespace(say=say, tell=tell, observe=lambda questions: dict.fromkeys(questions, True)))
        self.addCleanup(self.close, observer)
        # As install() does, but a script would not be admitted.
        observer.copy_bundle(source, observer.app)
        if watch:
            observer.watch()
        return observer

    @staticmethod
    def close(observer):
        with patch.dict(HARNESS, ORPHAN_READER_MS=200, STOP_SECONDS=2):
            try:
                observer.close()
            except HARNESS["Refusal"]:
                # The test that provokes one looks at it itself.
                pass

    def leave(self, app, route="sigterm", cli='sleep 0.3\necho "{}"\n', quiet=300, log=False, **options):
        observer = self.lifecycle(app, cli, **options)
        if not log:
            # A stand-in writes none, and asking the system takes seconds.
            observer.drain_log = lambda _began: ("", None)
        output = io.StringIO()
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=quiet, LOG_ATTEMPTS=1), redirect_stdout(output):
            observer.launch()
            observer.leave("crashed" if route == "sigkill" else "quit", route)
        phase, = observer.phases
        self.assertTrue(any("reader" in (role for _, role in each["processes"].values()) for each in observer.samples))
        self.assertEqual(json.loads(output.getvalue())["phase"], phase["phase"])
        return phase

    # $0 of the reader carries the command the real child is started with.
    READER = "sh -c 'while [ -e \"$1\" ]; do sleep 0.05; done' desktop-resident \"$HOME/open\" &\n"
    APP = ': > "$HOME/open"\n' + READER
    LEAVES = 'trap \'rm "$HOME/open"; wait; exit 0\' TERM\nwhile :; do sleep 0.05; done\n'

    def test_an_app_that_reaps_its_child_passes(self):
        phase = self.leave(self.APP + self.LEAVES, log=True)
        # The system understood the question, and there was no such record.
        self.assertEqual(json.loads((self.work / "drain.out").read_text().splitlines()[-1]), {"count": 0, "finished": 1})
        self.assertEqual(HARNESS["judge_phase"](phase), [])
        self.assertEqual(HARNESS["unproven"](phase), [])
        self.assertEqual(phase["scan_across_the_request"]["began_ms"], phase["kept_cli"]["began_ms"])
        self.assertEqual(phase["leaving_by_ms"], phase["request"][1])
        self.assertLess(phase["exit"]["ms"], 5_000)
        self.assertFalse(phase["app_alive"])

        for name in HARNESS["CLI_CALLS"]:
            self.assertTrue(any(each["in_window"] for each in phase["calls_requested_during_exit"][name]), name)

    def test_an_app_that_never_ends_is_ended_before_the_next_phase(self):
        observer = self.lifecycle(self.APP + 'echo $$ > "$HOME/app"\ntrap "" TERM\nwhile :; do sleep 0.05; done\n')
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, DRAIN_BUDGET_MS=300, STOP_SECONDS=1), redirect_stdout(io.StringIO()):
            observer.launch()
            first = self.pid_in("app")
            with self.assertRaisesRegex(HARNESS["Refusal"], "still running"):
                observer.launch()
            # The first run of a file just written is slow: the system reads it.
            observer.run_calls()
            observer.args.timeout = 3
            observer.leave("quit", "sigterm")
            self.assertFalse(self.exists(first))
        (self.home / "open").unlink()
        self.assertIsNone(observer.phases[0]["exit"])
        self.assertIn("app_did_not_exit", HARNESS["judge_phase"](observer.phases[0]))

    # What is executed

    def test_only_the_runs_own_copy_is_executed(self):
        observer = self.lifecycle('echo "$0" > "$HOME/ran"\n' + self.APP + self.LEAVES)
        # Whatever becomes of the operator's bundle after it was copied.
        for name in ("Contents/MacOS/AgentDeck", "content"):
            (observer.args.app / name).write_text('#!/bin/sh\n: > "$HOME/foreign"\n')
        try:
            observer.launch()
        except HARNESS["Refusal"] as error:
            self.fail(f"something else was run: {error}")
        self.assertEqual((self.home / "ran").read_text().strip(), str(self.work / "AgentDeckAcceptance-x.app/Contents/MacOS/AgentDeck"))
        self.assertFalse((self.home / "foreign").exists())

    def test_the_admitted_copy_is_compared(self):
        observer = self.lifecycle(watch=False)
        HARNESS["remove_made"](observer.app, observer.made.pop(observer.app))
        # Changed after it was admitted and before it was copied.
        with patch.dict(HARNESS, admit_app=lambda *_: self.fail("the copy was not compared")):
            (observer.args.app / "content").write_text("new")
            with self.assertRaisesRegex(HARNESS["Refusal"], "not the pinned bundle"):
                observer.install()
        HARNESS["remove_made"](observer.app, observer.made.pop(observer.app))
        (observer.args.app / "content").write_text("old")
        # The pinned bytes, but nothing that may run: the copy is asked again.
        with self.assertRaisesRegex(HARNESS["Refusal"], "no native executable"):
            observer.install()

    def test_an_app_that_changed_after_its_admission_is_not_launched(self):
        observer = self.lifecycle(': > "$HOME/ran"\n')
        (observer.app / "content").write_text("new")
        with patch.dict(HARNESS, spawn_suspended=lambda *_: self.fail("a process was made")), \
                self.assertRaisesRegex(HARNESS["Refusal"], "not the bundle that was admitted"):
            observer.launch()
        self.assertEqual(observer.started, [])

    def replaced_while_held(self, replace):
        spawn = HARNESS["spawn_suspended"]

        def spawned(*arguments):
            process = spawn(*arguments)
            self.addCleanup(self.reap, process)
            # Time enough for one that is not held to run. While the system
            # still examines the file it lets nobody replace it.
            until = time.monotonic() + self.PATIENCE
            while True:
                time.sleep(0.2)
                try:
                    replace()
                    return process
                except PermissionError:
                    if time.monotonic() >= until:
                        raise
        return patch.dict(HARNESS, spawn_suspended=spawned)

    @staticmethod
    def reap(process):
        """Ends a child of this test that the observer did not register."""
        try:
            if os.waitpid(process.pid, os.WNOHANG)[0] == 0:
                os.kill(process.pid, signal.SIGKILL)
                os.waitpid(process.pid, 0)
        except ChildProcessError:
            pass

    def finish(self, observer):
        """The cleanup, which has to find and end everything."""
        with patch.dict(HARNESS, ORPHAN_READER_MS=200, STOP_SECONDS=2):
            try:
                observer.close()
            except HARNESS["Refusal"] as error:
                self.fail(f"the cleanup gave up: {error}")

    def assert_nothing_ran(self, observer):
        held, = observer.started
        self.assertEqual(held.process.returncode, -signal.SIGKILL)
        self.assertFalse((self.home / "ran").exists(), "an instruction of it ran")

    def test_a_new_process_waits_to_be_let_go(self):
        ran, (inherited, other) = self.home / "ran", os.pipe()
        self.addCleanup(os.close, inherited)
        self.addCleanup(os.close, other)
        os.set_inheritable(other, True)
        with (self.root / "out").open("wb") as out, (self.root / "err").open("wb") as err:
            process = HARNESS["spawn_suspended"](
                ["/bin/sh", "-c", f'pwd > "$1"; echo "$A" >> "$1"; (: >&{other}) 2> /dev/null || echo closed >> "$1"', "sh", str(ran)],
                {"A": "given"}, self.home, out, err)
        self.addCleanup(self.reap, process)
        time.sleep(0.5)
        self.assertFalse(ran.exists(), "it ran before it was let go")
        self.assertEqual(os.getsid(process.pid), process.pid)
        os.kill(process.pid, signal.SIGCONT)
        self.assertEqual(os.waitstatus_to_exitcode(os.waitpid(process.pid, 0)[1]), 0)
        self.assertEqual(ran.read_text().splitlines(), [str(self.home), "given", "closed"])

    def test_an_app_replaced_between_the_check_and_the_start_does_not_run(self):
        observer = self.lifecycle(': > "$HOME/ran"\n')
        other = self.script("other", "exit 0\n")
        with self.replaced_while_held(lambda: other.replace(observer.executable)), \
                self.assertRaisesRegex(HARNESS["Refusal"], "not the bundle that was admitted"):
            observer.launch()
        self.assert_nothing_ran(observer)

    def test_a_cli_that_is_not_the_pinned_one_does_not_run(self):
        observer = self.lifecycle(cli=': > "$HOME/ran"\n')
        other = self.script("other", ': > "$HOME/ran"\n')
        other.replace(observer.cli)
        observer.cli.write_text(observer.cli.read_text() + "exit 0\n")
        with self.assertRaisesRegex(HARNESS["Refusal"], "not the pinned one"):
            observer.cli_call("scan")
        self.assert_nothing_ran(observer)

    def test_the_process_is_made_of_the_file_that_was_checked(self):
        observer = self.lifecycle(watch=False)
        tool, same = self.native(self.work / "tool"), self.native(self.work / "same")
        observer.start([str(tool), "0"], {}, "right", lambda: None)
        self.assertEqual(observer.started[0].wait(self.PATIENCE), 0)
        # The same bytes under the same name, but another file.
        with self.replaced_while_held(lambda: same.replace(tool)), \
                self.assertRaisesRegex(HARNESS["Refusal"], "was replaced before it ran"):
            observer.start([str(tool), "0"], {}, "wrong", lambda: None)
        self.assertEqual(observer.started[1].process.returncode, -signal.SIGKILL)

    def test_only_a_tool_of_the_system_is_run_as_one(self):
        observer = self.lifecycle(watch=False)
        observer.system_tool("/bin/echo", "x", name="echo").wait(self.PATIENCE)
        self.assertEqual((self.work / "echo.out").read_text(), "x\n")
        with self.assertRaisesRegex(HARNESS["Refusal"], "not the system's"):
            observer.system_tool(str(self.script("tool", ': > "$HOME/ran"\n')), name="tool")
        self.assertEqual(observer.started[1].process.returncode, -signal.SIGKILL)

    def test_a_home_that_was_replaced_is_refused(self):
        observer = self.lifecycle(': > "$HOME/ran"\n', watch=False)
        observer.check_home()
        self.home.rename(self.root / "moved")
        self.home.mkdir(mode=0o700)
        with self.assertRaisesRegex(HARNESS["Refusal"], "not the directory that was admitted"):
            observer.launch()
        self.assertEqual(observer.started, [])

    def test_the_cli_and_the_app_are_held_to_the_same_home(self):
        state = self.home / ".agentdeck-dev"
        state.rmdir()
        observer = self.lifecycle(': > "$HOME/ran"\n', 'mkdir -p "$2"\n: > "$HOME/ran"\n', watch=False)
        # The first command makes the state root, and the next finds the same.
        for _ in range(2):
            self.assertEqual(observer.finish_call(*observer.cli_call("scan"))["status"], 0)
        other = self.root / "other"
        (other / state.name).mkdir(parents=True, mode=0o700)
        for path, reason in ((self.home, "acceptance HOME is not|not the directory"), (state, "state root is not")):
            for replace in (lambda: path.symlink_to(other), lambda: path.mkdir(mode=0o700)):
                path.rename(self.root / "moved")
                replace()
                for start in (observer.launch, lambda: observer.cli_call("scan")):
                    with self.subTest(path=path.name, link=path.is_symlink()), self.assertRaisesRegex(HARNESS["Refusal"], reason):
                        start()
                path.unlink() if path.is_symlink() else path.rmdir()
                (self.root / "moved").rename(path)
        self.assertFalse((other / "ran").exists(), "a command ran in another home")
        self.assertEqual([each.process.returncode for each in observer.started], [0, 0] + [-signal.SIGKILL] * 4)
        self.assertEqual(observer.finish_call(*observer.cli_call("scan"))["status"], 0)

    def test_the_app_is_given_its_home_and_no_way_out_of_it(self):
        observer = self.lifecycle('/usr/bin/env > "$HOME/env"\n' + self.APP + self.LEAVES)
        with patch.dict(os.environ, {"AGENTDECK_ALLOW_DEBUG_REAL_STATE": "1"}):
            observer.launch()
        env = dict(line.split("=", 1) for line in (self.home / "env").read_text().splitlines())
        self.assertEqual({env[name] for name in ("HOME", "CFFIXED_USER_HOME", "AGENTDECK_TEST_HOME")}, {str(self.home)})
        self.assertNotIn("AGENTDECK_ALLOW_DEBUG_REAL_STATE", env)

    # What is signalled

    def test_a_signal_reaches_the_numbered_process_or_nobody(self):
        kernel = HARNESS["Darwin"]()
        child = subprocess.Popen(["/bin/sleep", "60"])
        self.addCleanup(child.wait)
        self.addCleanup(child.kill)
        number, parent, version, origin = kernel.identity(child.pid)
        self.assertEqual(parent, kernel.identity(os.getpid())[0])
        self.assertFalse(kernel.signal(child.pid, number + 1, signal.SIGKILL))
        # The PID changes hands after it was looked at: at first it still shows
        # the process that was meant, then the one that has it now.
        looks = iter([(number - 1, parent, version - 1, origin)])
        with patch.object(kernel, "identity", lambda _pid: next(looks, (number, parent, version, origin))):
            self.assertFalse(kernel.signal(child.pid, number - 1, signal.SIGKILL))
        time.sleep(0.1)
        self.assertIsNone(child.poll(), "a process with a reused PID was hit")
        self.assertTrue(kernel.signal(child.pid, number, signal.SIGTERM))
        self.assertEqual(child.wait(5), -signal.SIGTERM)
        self.assertFalse(kernel.signal(child.pid, number, signal.SIGTERM))

    def test_every_started_process_ends_with_the_run(self):
        # The CLI hands its round to a worker in a session of its own and is
        # gone; the next call hangs. Another process belongs to somebody else.
        (self.root / "worker.py").write_text(
            "import os, signal, sys, time\nos.setsid()\nsignal.signal(signal.SIGTERM, signal.SIG_IGN)\n"
            "open(sys.argv[1], 'w').write(str(os.getpid()))\ntime.sleep(60)\n")
        observer = self.lifecycle(
            cli=f'if [ "$5" = scan ]; then\n  {sys.executable} -IS {self.root}/worker.py "$HOME/worker" &\n'
                '  while [ ! -s "$HOME/worker" ]; do sleep 0.02; done\n  exit 0\nfi\n'
                'trap "" TERM\necho $$ > "$HOME/hung"\nwhile :; do sleep 0.05; done\n')
        bystander = subprocess.Popen(["/bin/sleep", "60"], cwd=self.home)
        self.addCleanup(bystander.wait)
        self.addCleanup(bystander.kill)
        observer.finish_call(*observer.cli_call("scan"))
        worker = self.pid_in("worker")
        observer.args.timeout = 1
        with self.assertRaises(subprocess.TimeoutExpired):
            observer.finish_call(*observer.cli_call("read"))
        hung = self.pid_in("hung")
        # Both are this test's own, whatever the observer makes of them.
        for pid in (worker, hung):
            self.addCleanup(observer.kernel.signal, pid, (observer.kernel.identity(pid) or (0,))[0], signal.SIGKILL)
        self.assertTrue(self.exists(worker) and self.exists(hung))
        self.finish(observer)
        self.assertFalse(self.exists(hung), "a timed out command outlived the run")
        self.assertFalse(self.exists(worker), "a detached worker outlived the run")
        self.assertIsNone(bystander.poll(), "a process of somebody else was ended")

    def orphan(self, tool):
        """A process whose parent came and went without any sample of it."""
        observer = self.lifecycle(cli=f'/bin/sh -c \'"$0" 60 & echo $! > "$HOME/orphan"\' {tool}\necho "{{}}"\n', watch=False)
        observer.finish_call(*observer.cli_call("scan"))
        pid = self.pid_in("orphan")
        number = observer.kernel.identity(pid)[0]
        # Only ever this process, which this test started.
        self.addCleanup(observer.kernel.signal, pid, number, signal.SIGKILL)
        return observer, pid

    def test_a_worker_whose_parent_nobody_saw_is_ended(self):
        # Like every AgentDeck worker it runs an executable of this run alone.
        observer, pid = self.orphan(self.native(self.work / "tool"))
        bystander = subprocess.Popen(["/bin/sleep", "60"], cwd=self.home)
        self.addCleanup(bystander.wait)
        self.addCleanup(bystander.kill)
        self.finish(observer)
        self.assertFalse(self.exists(pid), "the worker outlived the run")
        self.assertIsNone(bystander.poll(), "a process of somebody else was ended")

    def test_a_tool_that_became_itself_after_its_parent_was_gone_is_followed(self):
        # The exec makes launchd its parent by number.
        observer = self.lifecycle(cli='echo $$ > "$HOME/cli"\nwhile [ ! -e "$HOME/go" ]; do sleep 0.02; done\n'
                                  '(sleep 0.3; echo $$ > "$HOME/ready"; exec /bin/sleep 60) &\necho $! > "$HOME/late"\nexit 0\n', watch=False)
        call = observer.cli_call("scan")
        self.pid_in("cli")
        # Seen once itself, but never while it had this child.
        observer.follow(observer.kernel.pids())
        (self.home / "go").touch()
        observer.finish_call(*call)
        pid = self.pid_in("late")
        number = observer.kernel.identity(pid)[0]
        self.addCleanup(observer.kernel.signal, pid, number, signal.SIGKILL)
        self.pid_in("ready")
        until = time.monotonic() + self.PATIENCE
        while observer.kernel.path(pid) != "/bin/sleep" and time.monotonic() < until:
            time.sleep(0.01)
        # The path alone shows that the exec happened.
        self.assertEqual(observer.kernel.path(pid), "/bin/sleep")
        self.assertEqual(observer.kernel.identity(pid)[:2], (number, 1))
        self.finish(observer)
        self.assertFalse(self.exists(pid), "the tool outlived the run")

    def test_what_cannot_be_settled_is_reported_and_not_signalled(self):
        observer, pid = self.orphan("/bin/sleep")
        sent = []
        with patch.dict(HARNESS, ORPHAN_READER_MS=100, STOP_SECONDS=0.1), \
                patch.object(observer.kernel, "signal", lambda *what: sent.append(what)), \
                self.assertRaisesRegex(HARNESS["Refusal"], rf"cleanup is incomplete.*not signalled: \[{pid}\]"):
            observer.close()
        self.assertEqual(sent, [])
        self.assertTrue(self.exists(pid))
        self.assertTrue(observer.app.exists(), "a bundle went while the run was not over")

    def test_an_interrupt_at_the_start_leaves_no_process_unregistered(self):
        observer = self.lifecycle("trap 'exit 0' TERM\nwhile :; do sleep 0.05; done\n")
        previous = signal.signal(signal.SIGTERM, HARNESS["on_signal"])
        self.addCleanup(signal.signal, signal.SIGTERM, previous)
        with self.replaced_while_held(lambda: os.kill(os.getpid(), signal.SIGTERM)), self.assertRaises(HARNESS["Interrupted"]):
            observer.launch()
        self.assertTrue(observer.alive(), "the cleanup does not know the App")
        with self.replaced_while_held(lambda: os.kill(os.getpid(), signal.SIGTERM)), self.assertRaises(HARNESS["Interrupted"]):
            observer.cli_call("scan")
        self.assertEqual(len(observer.started), 2, "the cleanup does not know the command")
        self.finish(observer)
        self.assertFalse(observer.alive())

    # What is moved and removed

    def assert_only_the_original(self, observer, *left):
        self.assertTrue(observer.args.app.exists(), "the operator's bundle was moved")
        self.assertEqual((observer.args.app / "content").stat().st_ino, self.inode, "the operator's bundle was touched")
        self.assertEqual(HARNESS["bundle_digest"](observer.args.app), observer.args.app_sha256)
        self.assertEqual(sorted(path.name for path in self.work.iterdir() if path.is_dir() and path.name not in ("account", "t")), sorted(left))

    def swapping(self):
        observer = self.lifecycle()
        self.inode = (observer.args.app / "content").stat().st_ino
        return observer, (observer.app / "content").stat().st_ino

    def test_the_replacement_never_touches_the_operators_bundle(self):
        observer, inode = self.swapping()
        gap = observer.swap()
        self.assertNotIn((observer.app / "content").stat().st_ino, (inode, self.inode))
        self.assertEqual([each["in_window"] for attempts in gap.values() for each in attempts], [True] * 3)
        observer.check_app()
        observer.close()
        self.assert_only_the_original(observer)

    def test_an_interrupted_copy_is_removed(self):
        run = subprocess.run

        def half_copied(argv, **options):
            if argv[0] != "/bin/cp":
                return run(argv, **options)
            (Path(argv[-1]) / "content").write_text("ol")
            raise HARNESS["Interrupted"]("interrupted by signal 15")
        observer, _ = self.swapping()
        with patch.object(subprocess, "run", half_copied), self.assertRaises(HARNESS["Interrupted"]):
            observer.swap()
        self.assertTrue(observer.app.exists(), "the bundle was moved before its copy was complete")
        observer.close()
        self.assert_only_the_original(observer)

    def test_an_interrupt_without_a_bundle_leaves_no_copy(self):
        observer, _ = self.swapping()

        def interrupted():
            self.assertFalse(observer.app.exists())
            raise HARNESS["Interrupted"]("interrupted by signal 15")
        with patch.object(observer, "run_calls", interrupted), self.assertRaises(HARNESS["Interrupted"]):
            observer.swap()
        observer.close()
        self.assert_only_the_original(observer)

    def foreign(self, path, name="content"):
        path.mkdir()
        if name is not None:
            (path / name).write_text("foreign")

    def test_a_path_somebody_else_took_meanwhile_is_not_overwritten(self):
        # An empty directory is what a plain rename would replace.
        for name in (None, "content"):
            with self.subTest(name=name):
                observer, _ = self.swapping()
                with patch.object(observer, "run_calls", lambda: self.foreign(observer.app, name) or {}), self.assertRaises(FileExistsError):
                    observer.swap()
                observer.close()
                self.assert_only_the_original(observer, observer.app.name)
                self.assertEqual([path.name for path in observer.app.iterdir()], [name] if name else [])
                self.doCleanups()
                self.setUp()

    def test_what_took_the_place_of_a_bundle_is_not_removed(self):
        observer, _ = self.swapping()
        observer.swap()
        HARNESS["shutil"].rmtree(observer.app)
        self.foreign(observer.app)
        with self.assertRaisesRegex(HARNESS["Refusal"], "not the bundle that was admitted"):
            observer.check_app()
        with self.assertRaisesRegex(HARNESS["Refusal"], "left alone"):
            observer.close()
        self.assertEqual((observer.app / "content").read_text(), "foreign")
        # The other copies are still this run's own.
        self.assert_only_the_original(observer, observer.app.name)
        with self.assertRaisesRegex(HARNESS["Refusal"], "left alone"):
            observer.made[observer.app] = (0, 0)
            observer.move(observer.app, self.work / "elsewhere")
        self.assertTrue(observer.app.exists())

    # When it happened

    def test_the_window_of_an_event_has_two_ends(self):
        observer = self.lifecycle(watch=False)
        observer.epoch = 0
        attempts = [{"began_ms": began, "ended_ms": ended} for began, ended in
                    ((1_000, 1_990), (1_000, 2_020), (1_000, 2_200), (2_100, 2_200), (2_900, 3_500), (1_000, 4_000), (3_010, 3_500))]
        observer.within({"scan": attempts}, 2, 3)
        # The second one may have ended before: its end is seen a moment late.
        self.assertEqual([each["in_window"] for each in attempts], [False, False, True, True, True, True, False])

    def test_an_app_killed_by_the_signal_fails(self):
        phase = self.leave(self.APP + "while :; do sleep 0.05; done\n")
        (self.home / "open").unlink()
        self.assertIn("app_exit_status", HARNESS["judge_phase"](phase))

    def test_a_crash_is_recorded_as_one(self):
        phase = self.leave(self.APP + "while :; do sleep 0.05; done\n", route="sigkill")
        (self.home / "open").unlink()
        self.assertEqual(phase["exit"]["status"], -signal.SIGKILL)
        self.assertEqual(HARNESS["judge_phase"](phase), [])
        self.assertEqual(HARNESS["unproven"](phase), [])

    def leave_by_hand(self, first_scan_ends, logged, busy=0):
        """The operator's way out. The App takes its time, and its reader is
        there until the end, so every outside sign of the request is late. Its
        main thread gets to the request only after `busy` seconds."""
        slow = 'trap \'sleep 1.2; rm "$HOME/open"; wait; exit 0\' TERM\nwhile :; do sleep 0.05; done\n'
        observer, seen = None, {}

        def say(_text):
            # Nobody is told to leave before the scan is under way.
            seen["ready"] = len(observer.started)

        def tell(_text):
            self.assertEqual(seen["ready"], len(observer.started) - 1)
            if first_scan_ends:
                observer.started[-1].wait(self.PATIENCE)
            observer.app_exit.send_signal(signal.SIGTERM)
            seen["at"] = time.monotonic()

        def drain_log(_began):
            if not logged:
                return "", None
            ticks = (observer.app_exit.at + observer.asleep()) * 1e9 * observer.kernel.timebase[1] / observer.kernel.timebase[0]
            return json.dumps({"eventMessage": "app_drain finished=true within_budget=true duration_ms="
                               f"{int((observer.app_exit.at - seen['at'] - busy) * 1000)}", "processID": observer.app_exit.process.pid,
                               "subsystem": "com.kitdine.agentdeck", "machTimestamp": round(ticks)}), None
        observer = self.lifecycle(self.APP + slow, 'sleep 0.6\necho "{}"\n', say=say, tell=tell)
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1), patch.object(observer, "drain_log", drain_log), \
                redirect_stdout(io.StringIO()):
            observer.launch()
            observer.leave("quit", "user")
        phase, = observer.phases
        self.assertEqual(HARNESS["judge_phase"](phase), [])
        return phase, observer.clock(seen["at"])

    def test_a_scan_that_began_after_the_request_does_not_count_for_it(self):
        phase, asked = self.leave_by_hand(first_scan_ends=True, logged=True)
        # There was one, and it ran on long after.
        self.assertTrue(any(each["began_ms"] > asked and each["ended_ms"] > asked + 500 for each in phase["calls_requested_during_exit"]["scan"]))
        self.assertLess(abs(phase["request"][1] - asked), 50)
        self.assertEqual((phase["scan_across_the_request"], phase["scan_across_the_drain"]), (None, None))
        self.assertEqual(HARNESS["unproven"](phase), ["cli_running_across_the_exit"])

    def test_time_asleep_counts_for_the_bound(self):
        observer = self.lifecycle(self.APP + self.LEAVES)
        slept = iter((0,))
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1), patch.object(observer, "drain_log", lambda _began: ("", None)), \
                patch.object(observer, "asleep", lambda: next(slept, 30)), redirect_stdout(io.StringIO()):
            observer.launch()
            observer.leave("quit", "sigterm")
        phase, = observer.phases
        self.assertGreater(phase["exit"]["ms"], 30_000)
        self.assertEqual(HARNESS["unproven"](phase), ["drain_duration:no_record"])

    def start_over(self):
        """Before each case of a test, so that a failed one does not spoil the next."""
        self.doCleanups()
        self.setUp()

    def test_what_the_app_said_of_its_drain_outlives_a_sleep(self):
        # The moments are lost to the sleep, the duration and the budget not.
        for finished, within, ms, slept, verdict in (
                ("true", "false", 29_500, 30, ["failed", "the_app_said_so"]),
                ("false", "false", 25_000, 30, ["failed", "the_app_said_so"]),
                # Written before the process was gone: what came then is not in it.
                ("true", "true", 900, 30, ["missing", "only_a_lower_bound"]),
                ("false", "false", 25_000, 0, ["failed", "the_app_said_so"]),
                (None, None, 0, 30, ["missing", "no_record"])):
            with self.subTest(finished=finished, within=within, slept=slept):
                self.start_over()
                observer = self.lifecycle(self.APP + self.LEAVES)
                readings, asked_from = iter((0,)), []

                def drain_log(began):
                    asked_from.append(observer.app_exit.at - began)
                    return ("" if finished is None else json.dumps({
                        "eventMessage": f"app_drain finished={finished} within_budget={within} duration_ms={ms}", "machTimestamp": 0,
                        "processID": observer.app_exit.process.pid, "subsystem": "com.kitdine.agentdeck"})), None
                with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1), patch.object(observer, "drain_log", drain_log), \
                        patch.object(observer, "asleep", lambda: next(readings, slept)), redirect_stdout(io.StringIO()):
                    observer.launch()
                    observer.leave("quit", "sigterm")
                phase, = observer.phases
                self.assertEqual((list(phase["drain_budget"]), phase["drain_began_ms"]), (verdict, None))
                self.assertEqual((HARNESS["judge_phase"](phase), HARNESS["unproven"](phase)), (
                    ["drain_budget_missed"] if verdict[0] == "failed" else [], [f"drain_duration:{verdict[1]}"] if verdict[0] == "missing" else []))
                # Looked up from before the request by the time of day.
                self.assertGreater(asked_from[0], slept)

    # What a round puts in place at its end, by the names of the product's own
    # types (ServingSnapshot in internal/desktop).
    PUBLISH = '''import base64, hashlib, json, os, pathlib, sys, uuid
home, state, limit = pathlib.Path(sys.argv[1]), sys.argv[2], int(sys.argv[3])
sessions = [json.loads(path.read_text().splitlines()[0]) for path in home.glob(".codex/sessions/*.jsonl")]
sessions = [] if state == "without" else sessions
items = sorted(({"client": "codex", "session_id": each["payload"]["id"], "last_at": each["timestamp"]} for each in sessions),
               key=lambda each: each["last_at"], reverse=True)
body = json.dumps({"header": {"publication_id": uuid.uuid4().hex, "session_prepared": state != "today",
                              "usage_coverage": {"state": "complete"}, "session_coverage": {"state": "partial" if state in ("partial", "without") else "complete"}},
                   "payload": {"data": {"sessions": {"available": True, "total": len(items), "items": items[:limit]}}}}).encode()
made = home / ".agentdeck-dev" / uuid.uuid4().hex
made.write_text(json.dumps({"body": base64.b64encode(body).decode(), "checksum": "0" if state == "damaged" else hashlib.sha256(body).hexdigest()}))
os.replace(made, home / ".agentdeck-dev/desktop-serving-snapshot.json")
'''

    def publish(self, state="complete", limit=6):
        script = self.root / "publish.py"
        script.write_text(self.PUBLISH)
        subprocess.run([sys.executable, "-I", "-B", script, self.home, state, str(limit)], check=True)

    def index(self, *excluded):
        """The part of the session index that holds what is left out of it."""
        with closing(sqlite3.connect(self.home / ".agentdeck-dev/sessions.sqlite3")) as index, index:
            index.execute("PRAGMA journal_mode=WAL")
            index.execute("CREATE TABLE IF NOT EXISTS session_exclusions (kind TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(kind, value))")
            index.executemany("INSERT INTO session_exclusions VALUES (?, ?)", excluded)

    def watching(self, off="", back="true"):
        """An App that follows one source folder while it is told to. `work` is
        a worker that gets nothing done, `scan` one that publishes at its end."""
        (self.root / "publish.py").write_text(self.PUBLISH)
        return self.APP + f'''trap 'rm "$HOME/open"; exit 0' TERM
work() {{ (exec -a scan-worker "${{0%/MacOS/*}}/Helpers/agentdeck" "${{1:-1}}") & }}
scan() {{ work; (sleep 0.2; exec "{sys.executable}" -I -B "$HOME/../publish.py" "$HOME" "${{1:-complete}}" 6) & }}
size() {{ cat "$HOME"/.codex/sessions/*.jsonl 2> /dev/null | wc -c; }}
seen=$(size); was=on
while :; do
  sleep 0.05
  if [ -e "$HOME/off" ]; then is=off; else is=on; fi
  if [ $was = off ] && [ $is = on ]; then {back}; seen=$(size); fi
  if [ $is = off ]; then now=$(size); if [ "$now" != "$seen" ]; then seen=$now; {off or ":"}; fi
  elif [ "$(size)" != "$seen" ]; then seen=$(size); [ -e "$HOME/deaf" ] || scan; fi
  was=$is
done
'''

    def update_automatically(self, answers=("", ""), deaf=False, published="complete", excluded=(), slept=0, **app):
        given = iter(answers)
        if published:
            self.publish(published)
        self.index(*excluded)

        def say(text):
            answer = next(given, "n")
            if answer == "":
                (self.home / "off").unlink() if "重新打开" in text else (self.home / "off").touch()
            return answer
        observer = self.lifecycle(self.watching(**app), helper=self.native, say=say)
        if deaf:
            (self.home / "deaf").touch()
        # Its first run is slow: the system examines the file.
        subprocess.run([observer.helper, "0"], check=True)
        record = {}
        readings = iter((0,))
        with patch.dict(HARNESS, AUTOMATIC_MS=1_500, QUIET_MS=400), patch.object(observer, "asleep", lambda: next(readings, slept)):
            observer.launch()
            observer.args.timeout = 3
            observer.automatic_update(record)
        phase = lifecycle_phase("running", **record)
        return observer, record["automatic_update"], HARNESS["judge_phase"](phase), HARNESS["unproven"](phase)

    def test_automatic_updates_follow_their_setting(self):
        # A worker more, whatever started it, changes nothing and is said.
        observer, seen, failures, gaps = self.update_automatically(back="work; scan")
        self.assertEqual((failures, gaps), ([], []))
        self.assertEqual([seen[step]["listed"] for step in HARNESS["AUTOMATIC_STEPS"]], [True, False, True])
        self.assertEqual([len(seen[step]["workers"]) for step in HARNESS["AUTOMATIC_STEPS"]], [1, 0, 2])
        self.assertEqual(seen["off"]["publication"], seen["on"]["publication"])
        self.assertNotEqual(seen["on_again"]["publication"], seen["off"]["publication"])
        # What is outstanding when the setting comes back is the change of before.
        self.assertEqual(seen["on_again"]["session"], seen["off"]["session"])
        self.assertGreaterEqual(seen["off"]["waited_ms"], 1_500)
        # Files of its own, in the HOME, that it names and that have no usage.
        sources = {source.stem: source.read_text() for source in (self.home / ".codex/sessions").iterdir()}
        self.assertEqual(set(sources), {seen["on"]["session"], seen["off"]["session"]})
        for session, text in sources.items():
            line, = map(json.loads, text.splitlines())
            self.assertEqual((line["type"], line["payload"]["id"]), ("session_meta", session))
            self.assertNotIn("token", text)

    def test_automatic_updates_that_do_not_follow_it_fail(self):
        for app, failures, gaps in (
                (dict(back="scan", deaf=True), ["a_source_change_was_not_followed"], []),
                (dict(back="scan", off="sleep 0.5; scan"), ["a_source_change_was_followed_while_automatic_updates_were_off"],
                 ["automatic_update:on_again:the_change_was_not_known_to_be_outstanding"]),
                # Seen in an incomplete one it was followed all the same, also
                # when there is none any more.
                (dict(back="scan", off='sleep 0.5; scan partial; sleep 1; rm "$HOME/.agentdeck-dev/desktop-serving-snapshot.json"'),
                 ["a_source_change_was_followed_while_automatic_updates_were_off"],
                 ["automatic_update:on_again:the_change_was_not_known_to_be_outstanding"]),
                (dict(), ["the_outstanding_change_was_not_followed_after_automatic_updates_came_back"], []),
                # A worker ran, and nothing came of it.
                (dict(back="work"), ["the_outstanding_change_was_not_followed_after_automatic_updates_came_back"], [])):
            with self.subTest(app=app):
                self.start_over()
                self.assertEqual(self.update_automatically(**app)[2:], (failures, gaps))

    def test_an_update_that_cannot_be_told_is_missing(self):
        self.untold((dict(back="scan", off="work"), ["off:a_worker_of_unknown_cause"]),
                    (dict(back="scan partial"), ["on_again:publication_incomplete"]),
                    (dict(back="scan without"), ["on_again:publication_incomplete"]),
                    (dict(back="scan damaged"), ["on_again:publication_not_readable"]),
                    (dict(back="scan today"), ["on_again:publication_not_readable"]),
                    (dict(back="work 20"), ["on_again:a_scan_was_still_running"]))

    def test_an_absence_that_proves_nothing_is_missing(self):
        outstanding = "on_again:the_change_was_not_known_to_be_outstanding"
        self.untold((dict(back="scan", slept=30), ["on_again:the_setting_and_a_wake_cannot_be_told_apart"]),
                    (dict(deaf=True, published=None), ["on:no_publication", "off:no_publication", outstanding]),
                    (dict(deaf=True, published="without"), ["on:publication_incomplete", "off:publication_incomplete", outstanding]),
                    (dict(excluded=[("client", "codex")]), [f"{step}:the_sessions_of_this_client_are_excluded" for step in HARNESS["AUTOMATIC_STEPS"]]))

    def untold(self, *cases):
        for app, gaps in cases:
            with self.subTest(app=app):
                self.start_over()
                self.assertEqual(self.update_automatically(**app)[2:], ([], ["automatic_update:" + gap for gap in gaps]))

    def test_sessions_that_are_left_out_of_the_index(self):
        path, excluded = self.home / ".agentdeck-dev/sessions.sqlite3", HARNESS["codex_excluded"]
        self.assertIsNone(excluded(path))
        self.index(("client", "claude"), ("path", "/somewhere"), ("session", "codex"))
        self.assertIs(excluded(path), False)
        self.index(("client", "codex"))
        self.assertIs(excluded(path), True)
        self.assertEqual([each.name for each in path.parent.iterdir()], [path.name])
        # Beside one that has it open, and has not moved its log into the file.
        with closing(sqlite3.connect(path)) as held:
            with held:
                held.execute("DELETE FROM session_exclusions WHERE value='codex'")
            self.assertTrue(Path(f"{path}-wal").exists())
            self.assertIs(excluded(path), False)
        path.write_bytes(b"not an index")
        self.assertIsNone(excluded(path))

    def test_what_a_publication_says_of_a_session(self):
        observer, path = self.lifecycle(watch=False), self.home / ".agentdeck-dev/desktop-serving-snapshot.json"

        def listed(session):
            observer.published = None
            return observer.followed(session)["listed"]
        session, _ = observer.change_source()
        self.assertIsNone(listed(session))
        self.assertEqual(observer.followed(session)["why"], "no_publication")
        self.publish("without")
        self.assertIsNone(listed(session))
        self.assertEqual(observer.followed(session)["why"], "publication_incomplete")
        self.publish("partial")
        self.assertEqual((listed(session), observer.followed(session)["complete"]), (True, False))
        self.publish()
        self.assertIs(listed(session), True)
        later, _ = observer.change_source()
        self.assertIs(listed(later), False)
        # The list holds the newest only. One that has to be among them and is
        # not was not read; one that may have been pushed out says nothing.
        observer.added.update({later: "9999-12-31T00:00:00Z"})
        self.publish(limit=1)
        unknown = HARNESS["publication"](path)[2]
        pushed_out, = {session, later} - set(unknown)
        observer.added[pushed_out] = "9999-12-31T00:00:00Z"
        self.assertIs(listed(pushed_out), False)
        observer.added[pushed_out] = "2000-01-01T00:00:00Z"
        self.assertIsNone(listed(pushed_out))
        for state in ("today", "damaged"):
            self.publish(state)
            self.assertIsNone(listed(session), state)
        # Nothing but a file of this state is read.
        self.publish()
        path.rename(self.home / "elsewhere")
        path.symlink_to(self.home / "elsewhere")
        self.assertIsNone(listed(session))
        for text in ("", "{}", "[]", '{"body": 1}', '{"body": "e30=", "checksum": "' + hashlib.sha256(b"{}").hexdigest() + '"}'):
            path.unlink()
            path.write_text(text)
            self.assertIsNone(listed(session), text)

    def test_a_step_the_operator_could_not_take_is_missing(self):
        for answers, gaps in ((("n",), ["off", "on_again"]), (("", "n"), ["on_again"])):
            with self.subTest(answers=answers):
                self.start_over()
                self.assertEqual(self.update_automatically(answers, back="scan")[2:], ([], [f"automatic_update:{gap}:not_taken" for gap in gaps]))

    def test_a_query_of_the_log_that_goes_wrong_is_said(self):
        observer = self.lifecycle(watch=False)
        observer.app_exit = SimpleNamespace(process=SimpleNamespace(pid=7))
        run, asked = observer.start, []

        def start(argv, env, name, check):
            asked.append(argv)
            return run(["/bin/sh", "-c", script], env, name, lambda: None)
        observer.args.timeout = 1
        with patch.object(observer, "start", start), patch.dict(HARNESS, image_identity=lambda path: observer.kernel.image(observer.started[-1].process.pid)):
            for script, answer in (("echo said", ("said\n", None)), ("echo said; exit 64", ("said\n", "exit_64")), ("echo said; exec sleep 30", ("said\n", "timeout"))):
                with self.subTest(script=script):
                    self.assertEqual(observer.drain_log(time.monotonic()), answer)
                    self.assertTrue(observer.started[-1].done.is_set())
        observer.app_exit = None
        self.assertEqual({argv[0] for argv in asked}, {"/usr/bin/log"})

    def test_a_source_is_changed_only_in_the_home_of_the_run(self):
        observer = self.lifecycle(watch=False)
        self.home.rename(self.root / "moved")
        self.home.mkdir(mode=0o700)
        with self.assertRaisesRegex(HARNESS["Refusal"], "not the directory that was admitted"):
            observer.change_source()
        self.assertEqual(list(self.home.iterdir()), [])

    def test_what_is_missing_is_said_and_is_no_pass(self):
        late = drained(drain_record(25_000, 150, False, False), ended=60_000)
        for changed, code, verdict in (({}, 3, "incomplete"), ({"exit": late}, 1, "fail")):
            with self.subTest(verdict=verdict):
                self.start_over()
                observer, output = self.lifecycle(watch=False), io.StringIO()
                observer.phases = [each for each in lifecycle_run() if each["phase"] != "slept"]
                next(each for each in observer.phases if each["phase"] == "quit").update(request=None, **changed)
                observer.args.real_sleep = False
                steps = ("watch", "run_calls", "launch", "observed", "automatic_update", "leave", "suspend", "upgrade")
                with redirect_stdout(output), ExitStack() as stack:
                    for step in steps:
                        stack.enter_context(patch.object(observer, step, lambda *_: None))
                    stack.enter_context(patch.object(observer, "phase", lambda *_, **__: nullcontext({})))
                    self.assertEqual(observer.run(), code)
                result = json.loads(output.getvalue())
                self.assertEqual((result["record"], result["verdict"]), ("result", verdict))
                self.assertEqual(result["missing"], [HARNESS["NOT_OBSERVED_HERE"], "quit:user:request_time", "slept"])
                self.assertEqual(result["failures"], ["quit:user:drain_budget_missed"] if changed else [])

    def test_the_scan_that_was_running_at_the_request_is_named(self):
        phase, asked = self.leave_by_hand(first_scan_ends=False, logged=True)
        self.assertEqual(HARNESS["unproven"](phase), [])
        scan = phase["scan_across_the_request"]
        self.assertTrue(scan["began_ms"] < asked < scan["ended_ms"])
        self.assertLess(phase["request"][0], asked)
        self.assertEqual(list(phase["drain_budget"]), ["met", "took_no_longer"])

    def test_a_scan_of_a_busy_apps_waiting_time_does_not_count(self):
        # It began after the request, was there when the App got to it, and
        # went on: only the App's own beginning lies within it.
        phase, asked = self.leave_by_hand(first_scan_ends=True, logged=True, busy=0.5)
        scan = phase["scan_across_the_drain"]
        self.assertTrue(asked < scan["began_ms"] < phase["drain_began_ms"] < scan["ended_ms"])
        self.assertLess(abs(phase["drain_began_ms"] - asked - 500), 50)
        self.assertIsNone(phase["scan_across_the_request"])
        self.assertEqual(HARNESS["unproven"](phase), ["cli_running_across_the_exit"])
        self.assertGreater(phase["drain_began_ms"] - phase["request"][0], 450)
        # What was over before the App began was not asked during its drain.
        self.assertEqual(phase["leaving_by_ms"], phase["drain_began_ms"])
        for attempts in phase["calls_requested_during_exit"].values():
            for each in attempts:
                self.assertEqual(each["in_window"], each["ended_ms"] > phase["drain_began_ms"] + 50 and each["began_ms"] < phase["ended_ms"])

    def test_a_tool_that_asked_has_done_so_when_it_returns(self):
        observer = self.lifecycle(self.APP + self.LEAVES, 'sleep 0.6\necho "{}"\n')
        tool = observer.system_tool

        def asked(*argv, name):
            self.assertEqual((argv[0], name), ("/usr/bin/osascript", "terminate"))
            observer.app_exit.send_signal(signal.SIGTERM)
            return tool("/bin/echo", "true", name=name)
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1), patch.object(observer, "drain_log", lambda _began: ("", None)), \
                patch.object(observer, "system_tool", asked), redirect_stdout(io.StringIO()):
            observer.launch()
            observer.leave("quit", "terminate")
        phase, = observer.phases
        asked = next(each for each in observer.started if each.process.args[0] == "/bin/echo")
        self.assertIsNotNone(phase["request"], "what the tool said was not used")
        self.assertEqual(phase["request"][1], observer.clock(asked.at))
        self.assertLess(phase["request"][0], observer.clock(asked.began))
        self.assertEqual((HARNESS["judge_phase"](phase), HARNESS["unproven"](phase)), ([], []))
        # Whichever is known first: it was sent, or the App had begun.
        for drain, latest in ((asked.at - 0.1, asked.at - 0.1), (asked.at + 0.1, asked.at)):
            self.assertEqual(observer.request_seen(0, None, asked, drain), (0, latest))
        # One that was refused, or has not returned, tells nothing.
        (self.work / "terminate.out").write_text("false\n")
        self.assertIsNone(observer.request_seen(0, None, asked, None))
        self.assertIsNone(observer.request_seen(0, None, SimpleNamespace(done=threading.Event()), None))

    def test_without_the_apps_own_record_the_request_stays_unknown(self):
        phase, _ = self.leave_by_hand(first_scan_ends=False, logged=False)
        self.assertEqual((phase["request"], phase["drain_began_ms"], phase["scan_across_the_drain"]), (None, None, None))
        self.assertEqual(HARNESS["unproven"](phase), ["request_time", "cli_running_across_the_exit"])
        # The reader was there until the App ended, so nothing was seen to
        # happen during the exit.
        self.assertGreater(phase["leaving_by_ms"], phase["ended_ms"] - 500)

    def test_work_begun_after_the_exit_is_told_from_what_was_left(self):
        helper = '"${0%/MacOS/*}/Helpers/agentdeck" 30'
        for before, field, failure in ((True, "children_at_exit", "children_outlived_the_app"),
                                       (False, "started_after_exit", "work_replayed_after_exit")):
            with self.subTest(before=before):
                work = f"{helper} &\n" if before else f'(while [ -e "$HOME/open" ]; do sleep 0.05; done; sleep 0.3; {helper} & wait) &\n'
                phase = self.leave(self.APP + work + 'trap \'rm "$HOME/open"; exit 0\' TERM\nwhile :; do sleep 0.05; done\n',
                                   helper=self.native, quiet=3_000)
                self.assertEqual(len(phase[field]), 1)
                self.assertEqual(phase["started_after_exit" if before else "children_at_exit"], [])
                self.assertIn(failure, HARNESS["judge_phase"](phase))
                self.doCleanups()
                self.setUp()

    def test_the_simulated_power_event_lasts_while_the_app_is_stopped(self):
        observer = self.lifecycle(self.APP + self.LEAVES)
        with redirect_stdout(io.StringIO()):
            observer.launch()
            observer.suspend()
        phase, = observer.phases
        self.assertEqual((HARNESS["judge_phase"](phase), HARNESS["unseen_in_window"](phase)), ([], []))
        # Somebody lets it run again in the middle.
        calls = observer.run_calls
        with patch.object(observer, "run_calls", lambda: (calls(), observer.app_exit.send_signal(signal.SIGCONT))[0]), \
                redirect_stdout(io.StringIO()), self.assertRaisesRegex(HARNESS["Refusal"], "did not stay suspended"):
            observer.suspend()

    def test_a_busy_command_is_repeated_and_its_code_kept(self):
        observer = self.lifecycle(cli='if [ "$3" = --format ] && [ "$5" = usage ] && [ ! -e "$HOME/met" ]; then\n  : > "$HOME/met"\n'
                                  '  echo \'{"error":{"code":"state_busy"}}\' >&2\n  exit 1\nfi\necho "{}"\n')
        calls = observer.run_calls()
        self.assertEqual([(each["status"], each["code"]) for each in calls["maintain"]], [(1, "state_busy"), (0, None)])
        self.assertEqual(len(calls["scan"]), 1)

    def test_an_app_that_ends_at_launch_is_refused(self):
        observer = self.lifecycle("exit 4\n")
        with self.assertRaisesRegex(HARNESS["Refusal"], "ended at launch"):
            observer.launch()

    # What is admitted

    def test_only_an_isolated_home_is_accepted(self):
        accept = HARNESS["acceptance_home"]
        self.assertEqual(accept(self.home), self.home)
        for refused in (Path.home(), self.root, self.home / ".agentdeck-dev"):
            with self.subTest(refused=refused.name), self.assertRaises(HARNESS["Refusal"]):
                accept(refused)
        self.home.chmod(0o755)
        with self.assertRaisesRegex(HARNESS["Refusal"], "0700"):
            accept(self.home)
        self.home.chmod(0o700)
        (self.home / "link").symlink_to("/")
        with self.assertRaisesRegex(HARNESS["Refusal"], "unsafe input entry"):
            accept(self.home)

    def test_only_an_acceptance_copy_is_accepted(self):
        accept, prefix = HARNESS["acceptance_app"], "com.kitdine.agentdeck"
        good = acceptance_bundle(self.root / "AgentDeckAcceptance-ok.app")
        self.assertEqual(accept(good), (good / "Contents/MacOS/AgentDeck", good / "Contents/Helpers/agentdeck"))
        outside = self.root / "AgentDeck"
        outside.write_bytes(native_image(*HARNESS["ISOLATING_BUILD"]))
        outside.chmod(0o700)
        for name, reason, info in (
            ("AgentDeck.app", "AgentDeckAcceptance", dict(CFBundleIdentifier=prefix)),
            ("AgentDeckAcceptance-real.app", "no acceptance identity", dict(CFBundleIdentifier=prefix)),
            ("AgentDeckAcceptance-one.app", "no acceptance identity", dict(CFBundleIdentifier=prefix + ".acceptance.two")),
            ("AgentDeckAcceptance-absolute.app", "names another executable", dict(CFBundleExecutable=str(outside))),
            ("AgentDeckAcceptance-upward.app", "names another executable", dict(CFBundleExecutable="../../../AgentDeck")),
            ("AgentDeckAcceptance-helper.app", "names another executable", dict(CFBundleExecutable="../Helpers/agentdeck")),
        ):
            with self.subTest(name=name), self.assertRaisesRegex(HARNESS["Refusal"], reason):
                accept(acceptance_bundle(self.root / name, **info))
        widget = acceptance_bundle(self.root / "AgentDeckAcceptance-widget.app")
        (widget / "Contents/PlugIns").mkdir()
        with self.assertRaisesRegex(HARNESS["Refusal"], "extensions"):
            accept(widget)
        executable = good / "Contents/MacOS/AgentDeck"
        executable.unlink()
        executable.symlink_to(outside)
        with self.assertRaisesRegex(HARNESS["Refusal"], "lacks its executable or helper"):
            accept(good)
        (good / "Contents/MacOS/AgentDeck").unlink()
        with self.assertRaises((HARNESS["Refusal"], FileNotFoundError)):
            accept(good)

    def admit(self, name, prepare=None, commit=COMMIT, **options):
        bundle = acceptance_bundle(self.root / f"AgentDeckAcceptance-{name}.app", **options)
        if prepare is not None:
            prepare(bundle)
        HARNESS["admit_app"](bundle, commit, HARNESS["bundle_digest"](bundle))
        return bundle

    def test_only_a_build_that_isolates_itself_is_admitted(self):
        build = HARNESS["ISOLATING_BUILD"]
        good = self.admit("ok")

        def universal(*images):
            rows, offset = b"", 4096
            for image in images:
                rows += b"".join(value.to_bytes(4, "big") for value in (0, 0, offset, len(image), 12))
                offset += len(image)
            return (b"\xca\xfe\xba\xbe" + len(images).to_bytes(4, "big") + rows).ljust(4096, b"\0") + b"".join(images)
        debug = native_image(*build)
        self.admit("fat", executable=universal(debug, debug))
        # Each of these has the acceptance name, identifier and layout, and
        # the digest that was asked for.
        for name, reason, options in (
            ("release", "no Debug build", dict(executable=native_image(b"com.kitdine.agentdeck"))),
            ("perf", "no Debug build", dict(executable=native_image(build[0]))),
            ("half", "no Debug build", dict(executable=universal(debug, native_image(b"x86")))),
            ("script", "no native executable", dict(executable=b"#!/bin/sh\n" + b"\0".join(build))),
            ("entitled", "entitled to an App Group", dict(executable=native_image(*build, HARNESS["APP_GROUP_ENTITLEMENT"]))),
            ("group", "Debug App Group", dict(AgentDeckAppGroupIdentifier="N2FZ2FNRTU.group.com.kitdine.agentdeck")),
            ("environment", "environment of its own", dict(LSEnvironment={"AGENTDECK_ALLOW_DEBUG_REAL_STATE": "1"})),
            ("other", "pinned clean commit", dict(helper=go_helper("b" * 40))),
            ("dirty", "pinned clean commit", dict(helper=go_helper(modified="true"))),
            ("nogo", "Go CLI artifact", dict(helper=native_image(b"helper"))),
        ):
            with self.subTest(name=name), self.assertRaisesRegex(HARNESS["Refusal"], reason):
                self.admit(name, **options)
        with self.assertRaisesRegex(HARNESS["Refusal"], "links outside itself"):
            self.admit("links", lambda bundle: (bundle / "Contents/Frameworks").symlink_to("/System/Library/Frameworks"))
        with self.assertRaisesRegex(HARNESS["Refusal"], "shares a file"):
            self.admit("shared", lambda bundle: os.link(bundle / "Contents/MacOS/AgentDeck", self.root / "second-name"))
        # The helper proves nothing about the Swift part: another Debug App
        # around the same helper is told apart only by the recorded digest.
        swift = acceptance_bundle(self.root / "AgentDeckAcceptance-swift.app", native_image(*build, b"another commit"))
        with self.assertRaisesRegex(HARNESS["Refusal"], "--app-sha256 pins"):
            HARNESS["admit_app"](swift, self.COMMIT, HARNESS["bundle_digest"](good))

    def test_no_code_is_loaded_from_outside_the_bundle(self):
        build = HARNESS["ISOLATING_BUILD"]
        self.admit("inside", executable=native_image(*build, loads=(
            (0xc, "/usr/lib/libSystem.B.dylib"), (0x18, "/System/Library/Frameworks/AppKit.framework/AppKit"),
            (0xc, "@rpath/AgentDeckShared.framework/Versions/A/AgentDeckShared"),
            (0x1c, "@executable_path/../Frameworks"), (0x1c, "@loader_path/../Frameworks"), (0x1c, "/usr/lib/swift"))))
        for number, load in enumerate(((0xc, "/opt/homebrew/lib/libx.dylib"), (0x18, "/usr/local/lib/libx.dylib"), (0x1c, str(self.root)),
                                       (0x1c, "@executable_path/../../.."), (0xc, "@loader_path/../../../../libx.dylib"),
                                       (0xc, "@rpath/../../../libx.dylib"), (0xc, "/usr/lib/../local/lib/libx.dylib"), (0xc, "libx.dylib"))):
            with self.subTest(load=load), self.assertRaisesRegex(HARNESS["Refusal"], "loads code from outside"):
                self.admit(f"outside{number}", executable=native_image(*build, loads=(load,)))

        def framework(bundle):
            (bundle / "Contents/Frameworks").mkdir()
            (bundle / "Contents/Frameworks/Shared").write_bytes(native_image(loads=((0x1c, "/private/tmp"),)))
        with self.assertRaisesRegex(HARNESS["Refusal"], "Frameworks/Shared loads code from outside: /private/tmp"):
            self.admit("framework", framework)

    def test_the_digest_covers_every_entry(self):
        bundle = acceptance_bundle(self.root / "AgentDeckAcceptance-ok.app")
        digest, seen = HARNESS["bundle_digest"], set()
        for change in (lambda: None, lambda: (bundle / "new").write_text("x"), lambda: (bundle / "new").write_text("y"),
                       lambda: (bundle / "new").chmod(0o700), lambda: (bundle / "empty").mkdir() or (bundle / "empty").chmod(0o755), lambda: (bundle / "empty").chmod(0o700),
                       lambda: (bundle / "link").symlink_to("new"), lambda: (bundle / "new").rename(bundle / "other") and (bundle / "link").unlink()):
            change()
            seen.add(digest(bundle))
        self.assertEqual(len(seen), 8)

    def test_a_build_can_record_the_digest_it_is_pinned_by(self):
        bundle = acceptance_bundle(self.root / "AgentDeckAcceptance-ok.app")
        output = io.StringIO()
        with redirect_stdout(output):
            self.assertEqual(HARNESS["describe_app"]([str(bundle)]), 0)
        self.assertEqual(json.loads(output.getvalue())["sha256"], HARNESS["bundle_digest"](bundle))
        for refused in ([], [str(self.root)], ["AgentDeckAcceptance-ok.app"]):
            with self.subTest(refused=refused), self.assertRaises((HARNESS["Refusal"], OSError)):
                HARNESS["describe_app"](refused)

    def test_the_build_markers_are_compiled_only_where_the_home_is_isolated(self):
        source = Path(__file__).resolve().parents[1] / "apps/macos/AgentDeckApp/AgentDeckApp.swift"
        conditions, found = [], {marker: [] for marker in HARNESS["ISOLATING_BUILD"]}
        for line in source.read_text().splitlines():
            word, _, rest = line.strip().partition(" ")
            if word == "#if":
                conditions.append(rest)
            elif word in ("#else", "#elseif"):
                conditions[-1] = f"not ({conditions[-1]})"
            elif word == "#endif":
                conditions.pop()
            for marker in found:
                if marker.decode().replace("\n", "\\n") in line:
                    found[marker].append("DEBUG && !AGENTDECK_PERF" in conditions)
        self.assertEqual(list(found.values()), [[True], [True]])

    def test_the_drain_record_is_what_the_app_writes(self):
        source = Path(__file__).resolve().parents[1] / "apps/macos/AgentDeckShared/DesktopLog.swift"
        line, = (line for line in source.read_text().splitlines() if "app_drain " in line)
        message = line.split(', "', 1)[1].rsplit('")', 1)[0]
        for name, value in (("finished", "true"), ("withinBudget", "true"), ("durationMilliseconds", "1500")):
            message = message.replace(f"\\({name}, privacy: .public)", value)
        self.assertEqual(HARNESS["DRAIN_RECORD"].fullmatch(message).groups(), ("true", "true", "1500"))
        self.assertIn('subsystem = "com.kitdine.agentdeck"', source.read_text())

    ARGUMENTS = ["--commit", "a" * 40, "--sha256", "b" * 64, "--build", "x", "--app-build", "x"]

    def run_entry(self, app, cli, pinned=None, **replaced):
        args = HARNESS["parse_lifecycle"](["--app", str(app), "--home", str(self.home), "--cli", str(cli), *self.ARGUMENTS,
                                           "--app-sha256", pinned or HARNESS["bundle_digest"](app)])
        before = sorted(path.name for path in self.root.iterdir())

        def started(*_arguments, **_options):
            raise AssertionError("something was started")
        with patch.object(subprocess, "Popen", side_effect=started), patch.dict(HARNESS, spawn_suspended=started, **replaced):
            try:
                HARNESS["run_lifecycle"](args, SCRIPT)
            finally:
                self.assertEqual(sorted(path.name for path in self.root.iterdir()), before)

    def test_a_refused_app_is_refused_before_anything_runs(self):
        for name, reason, executable, pinned in (("real", "no Debug build", native_image(b"com.kitdine.agentdeck"), None),
                                                 ("other", "--app-sha256 pins", None, "c" * 64)):
            app = acceptance_bundle(self.root / f"AgentDeckAcceptance-{name}.app", executable)
            with self.subTest(name=name), self.assertRaisesRegex(HARNESS["Refusal"], reason):
                self.run_entry(app, "/nonexistent", pinned, Operator=lambda: self.fail("the operator was asked"))

    def test_a_refused_cli_leaves_nothing_behind(self):
        app = acceptance_bundle(self.root / "AgentDeckAcceptance-ok.app")
        with self.assertRaisesRegex(HARNESS["Refusal"], "digest"):
            self.run_entry(app, self.script("other", "exit 0\n"), Operator=lambda: SimpleNamespace(terminal=True), exclusive=nullcontext)

    def test_the_admitted_copy_is_installed_and_everything_goes_again(self):
        app = acceptance_bundle(self.root / "AgentDeckAcceptance-ok.app")
        args = HARNESS["parse_lifecycle"](["--app", str(app), "--home", str(self.home), "--cli", "/c", *self.ARGUMENTS,
                                           "--app-sha256", HARNESS["bundle_digest"](app)])
        installed, output = [], io.StringIO()

        def run(observer):
            installed.append((observer.executable, HARNESS["bundle_digest"](observer.app)))
            return 3
        with patch.dict(HARNESS, Operator=lambda: SimpleNamespace(terminal=True), exclusive=nullcontext, candidate=lambda *_, **__: {}), \
                patch.object(HARNESS["Lifecycle"], "run", run), redirect_stdout(output):
            self.assertEqual(HARNESS["run_lifecycle"](args, SCRIPT), 3)
        (executable, digest), = installed
        records = [json.loads(line) for line in output.getvalue().splitlines()]
        self.assertEqual([each["record"] for each in records], ["run", "evidence"])
        work = Path(records[1]["directory"])
        self.assertEqual((executable.is_relative_to(work), digest), (True, args.app_sha256))
        self.assertEqual(records[1]["registered_app_copy"], records[0]["app_copy"])
        self.assertEqual(sorted(path.name for path in work.iterdir()), ["account", "t"])

    def test_the_simulated_event_must_outlast_the_drain(self):
        argv = ["--app", "/a", "--home", "/h", "--cli", "/c", "--app-sha256", "c" * 64, *self.ARGUMENTS]
        self.assertEqual(HARNESS["parse_lifecycle"](argv).suspend_seconds, 40)
        for refused in ([*argv, "--suspend-seconds", "25"], [*argv, "--app-sha256", "c"], [*argv, "--app-build", " "]):
            with self.subTest(refused=refused[-2:]), patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                HARNESS["parse_lifecycle"](refused)

    def test_the_entry_refuses_before_it_launches_anything(self):
        result = subprocess.run(["/bin/bash", str(SCRIPT), "lifecycle", "--app", "/Applications/AgentDeck.app", "--home", str(Path.home()),
                                 "--cli", "/nonexistent", "--app-sha256", "c" * 64, *self.ARGUMENTS],
                                env=dict(os.environ, AGENTDECK_RESIDENT_PYTHON=sys.executable), capture_output=True, text=True, timeout=20)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(json.loads(result.stdout)["reason"], "aborted")
        self.assertIn("--home", result.stdout)


if __name__ == "__main__":
    unittest.main()
