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
import random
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
    def test_compare_entrypoint_requires_pinned_inputs(self):
        result = subprocess.run(["/bin/bash", str(SCRIPT), "compare"], capture_output=True,
                                env=dict(os.environ, AGENTDECK_RESIDENT_PYTHON=sys.executable))
        self.assertEqual(result.returncode, 2)
        self.assertIn(b"test-resident.sh compare", result.stderr)
        self.assertIn(b"--fixture-sha256", result.stderr)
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
    """The CLI of a run is one file, unless an answer says otherwise."""
    calls = {**{name: [{"status": 0, "code": None, "in_window": True}] for name in HARNESS["CLI_CALLS"]}, **changed}
    return {name: [{"image": CLI, **each} for each in attempts] for name, attempts in calls.items()}


def drain_record(took=850, began=150, finished=True, within=True):
    return {"finished": finished, "within_budget": within, "ms": took, "began_ms": began}


def drained(*records, asked=100, ended=1_000, slept=0, faults=(), status=0):
    """What was seen of an exit: asked and ended in milliseconds of the run."""
    return {"ms": ended - asked + slept, "status": status, "in_time": True, "drain": {
        "records": list(records), "asked_ms": asked, "ended_ms": ended, "slept_ms": slept, "query_faults": list(faults)}}


def update_step(listed=True, **fields):
    return {"session": "s", "listed": listed, "complete": listed is not None, "publication": "p", "workers": [7], "still_working": False,
            "why": None, "slept_ms": 0, **fields}


def lifecycle_phase(name, **fields):
    phase = {"phase": name, "calls": lifecycle_calls(), "two_workers_ms": 0, "foreign_scan_owners": [],
             "app_alive": name != "not_started", "reader_seen": name != "not_started",
             "observed": dict.fromkeys(HARNESS["OBSERVATIONS"].get(name, {}), True)}
    if name in ("quit", "crashed"):
        phase.update(app_alive=False, exit=drained(drain_record()) if name == "quit" else {"ms": 900, "drain": None, "status": -signal.SIGKILL, "in_time": True},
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

    def test_an_exit_that_was_noticed_late_is_missing(self):
        for name, keys in (("quit", [f"quit:{route}" for route in HARNESS["ROUTES"]]), ("crashed", ["crashed"])):
            with self.subTest(phase=name):
                self.assertEqual(self.judge(name, exit={**lifecycle_phase(name)["exit"], "in_time": False}),
                                 {"verdict": "incomplete", "failures": [], "missing": [self.WIDGET, *(f"{key}:exit_in_time" for key in keys)]})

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
            ("crashed", {"exit": {"ms": 10, "drain": None, "status": 0, "in_time": True}}, "app_exit_status"),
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
                                  ([{"status": 2, "code": None}], "exit_2"), ([], "not_run"),
                                  ([{**other, "status": 0}], "runtime_error"), ([{**other, "status": 0}, ok], "failed_before_success"),
                                  # Another executable says nothing of this one.
                                  ([busy, {**ok, "image": NEW}], "state_busy"), ([busy, {**ok, "image": NEW}, ok], None), ([other, {**ok, "image": NEW}], "runtime_error")):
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
class StandIns(unittest.TestCase):
    """The observer with a stand-in: shell scripts take the place of the App
    and the CLI. No AgentDeck App is built, registered or opened. Nothing here
    signals a process that the test itself did not start."""
    OBSERVER = "Lifecycle"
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
        observer = HARNESS[self.OBSERVER](args, self.work, private, HARNESS["Darwin"](),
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


class LifecycleTests(StandIns):
    COMMIT = StandIns.COMMIT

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

    def leaving_late(self, commands="echo \"{}\"\n"):
        observer = self.lifecycle(self.APP + 'trap "" TERM\nwhile [ ! -e "$HOME/go" ]; do sleep 0.05; done\nrm "$HOME/open"; wait; exit 0\n', commands)
        observer.drain_log = lambda _began: ("", None)
        return observer

    def no_sample_before_the_end(self, observer):
        """From now on, none that could show the App."""
        sample, idle = observer.sample, threading.Event()
        observer.sample = lambda: sample() if observer.app_exit.done.is_set() else idle.set()
        self.assertTrue(idle.wait(self.PATIENCE))

    def let_go(self, observer):
        (self.home / "go").touch()
        self.assertTrue(observer.app_exit.done.wait(self.PATIENCE))

    def leave_with_little_time(self, observer, until):
        """The record of an exit for which there is less than half a second.
        What comes instead of the commands beside it gets `over`, `ask_until`
        and a moment when that time is up."""
        ask_to_leave, ask_until = observer.ask_to_leave, observer.ask_until

        def asked(route, little=0.4):
            result = ask_to_leave(route)
            observer.args.timeout = little
            return result

        def instead(over):
            little, observer.args.timeout = observer.args.timeout, self.PATIENCE
            return until(over, ask_until, time.monotonic() + little)
        observer.ask_to_leave, observer.ask_until = asked, instead
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1), redirect_stdout(io.StringIO()):
            observer.launch()
            observer.leave("quit", "sigterm")
        return observer.phases[-1]

    def verdict_of_a_run(self, observer, exit_phase):
        """(exit code, result) of a run() in which every other phase was as it
        should be."""
        steps, output = ("watch", "run_calls", "launch", "observed", "automatic_update", "leave", "suspend", "sleep", "upgrade", "prepare", "replace_beside_the_cli"), io.StringIO()
        phases = handoff_run() if self.OBSERVER == "Handoff" else lifecycle_run()
        at = 0 if self.OBSERVER == "Handoff" else next(at for at, each in enumerate(phases) if each.get("route") == "sigterm")
        observer.phases, observer.args.real_sleep = [*phases[:at], exit_phase, *phases[at + 1:]], True
        with redirect_stdout(output), ExitStack() as stack:
            for step in steps:
                stack.enter_context(patch.object(observer, step, lambda *_: None, create=True))
            stack.enter_context(patch.object(observer, "phase", lambda *_, **__: nullcontext({})))
            status = observer.run()
        return status, json.loads(output.getvalue())

    def test_an_app_that_was_seen_after_its_time_did_not_exit(self):
        """HRS-T9-R7-F1. A sample shows the App when its time is up. It ends by
        itself before any command beside the exit has got through, so nobody
        but the sampler has looked at it in between: the commands began late,
        or the state was busy, or that sample was the last thing to be told."""
        class ToldLater(list):
            told, seen = threading.Event(), threading.Event()

            def append(self, sample):
                if sample["at"] >= self.limit and self.pid in sample["processes"]:
                    self.seen.set()
                    self.told.wait(StandIns.PATIENCE)
                super().append(sample)

        def seen_and_gone(observer, limit):
            pid = observer.app_exit.process.pid
            observer.wait_until(lambda: observer.samples[-1]["at"] >= limit and pid in observer.samples[-1]["processes"], "no sample of the App")
            self.let_go(observer)

        def begins_late(observer, over, ask_until, limit):
            seen_and_gone(observer, limit)
            return ask_until(over)

        def busy_first(observer, over, ask_until, limit):
            finish_call, codes = observer.finish_call, []

            def finished(*call):
                result = finish_call(*call)
                if not codes:
                    seen_and_gone(observer, limit)
                    (self.home / "busy").unlink()
                codes.append(result["code"])
                return result
            # Not for the one that was started before the exit.
            self.assertTrue(all(each.done.wait(self.PATIENCE) for each in observer.started if each is not observer.app_exit))
            (self.home / "busy").touch()
            with patch.object(observer, "finish_call", finished):
                result = ask_until(over)
            self.assertEqual((codes[0], codes[-1]), ("state_busy", None))
            return result

        def told_last(observer, over, ask_until, limit):
            samples = ToldLater(observer.samples)
            samples.limit, samples.pid, observer.samples = limit, observer.app_exit.process.pid, samples
            self.assertTrue(samples.seen.wait(self.PATIENCE))
            self.let_go(observer)
            try:
                return ask_until(over)
            finally:
                samples.told.set()
        for mode, key in (("Lifecycle", "quit:sigterm"), ("Handoff", "quit:1")):
            for until in (begins_late, busy_first, told_last):
                with self.subTest(mode=mode, until=until.__name__), patch.object(self, "OBSERVER", mode):
                    ToldLater.told.clear(), ToldLater.seen.clear()
                    observer = self.leaving_late('if [ -e "$HOME/busy" ]; then\n  echo \'{"error":{"code":"state_busy"}}\' >&2\n  exit 1\nfi\necho "{}"\n')
                    phase = self.leave_with_little_time(observer, lambda *rest, until=until, observer=observer: until(observer, *rest))
                    status, result = self.verdict_of_a_run(observer, phase)
                    self.assertEqual((status, result["mode"], result["verdict"], result["failures"]), (1, mode.lower(), "fail", [f"{key}:app_did_not_exit"]))
                    # It went as it should, only too late.
                    self.assertEqual((observer.app_exit.process.returncode, phase["exit"]), (0, None))
                self.doCleanups()
                self.setUp()

    def test_an_end_that_was_noticed_late_is_not_known_to_be_in_time(self):
        """Nobody saw the App after its time was up, and the samples that came
        after its end show none. That proves neither that it was late nor that
        it was not, and is missing, not failed."""
        for late in (True, False):
            observer = self.leaving_late()

            def until(over, ask_until, limit, late=late, observer=observer):
                if late:
                    self.no_sample_before_the_end(observer)
                    time.sleep(max(0, limit - time.monotonic()))
                self.let_go(observer)
                time.sleep(max(0, limit - time.monotonic()))
                return ask_until(over)
            phase = self.leave_with_little_time(observer, until)
            with self.subTest(late=late):
                self.assertEqual((phase["exit"] or {}).get("status"), 0)
                self.assertEqual((HARNESS["judge_phase"](phase), "exit_in_time" in HARNESS["unproven"](phase)), ([], late))
                status, result = self.verdict_of_a_run(observer, phase)
                self.assertEqual((status, result["failures"], "quit:sigterm:exit_in_time" in result["missing"]), (3, [], late))
            self.doCleanups()
            self.setUp()

    def test_a_sample_tells_whether_the_app_itself_was_there(self):
        """Not whether its end was noticed, and not whether ps lists its PID."""
        observer = self.lifecycle(watch=False)
        observer.sample()
        self.assertFalse(observer.samples[-1]["app_runs"])
        child = subprocess.Popen(["/bin/sleep", "60"])
        self.addCleanup(child.wait)
        observer.app_exit = SimpleNamespace(process=child, number=observer.kernel.identity(child.pid)[0], began=time.monotonic(), done=threading.Event())
        observer.sample()
        self.assertTrue(observer.samples[-1]["app_runs"])
        # Another process under the same PID is not the App.
        observer.app_exit.number += 1
        observer.sample()
        self.assertFalse(observer.samples[-1]["app_runs"])
        observer.app_exit.number -= 1
        child.kill()
        until = time.monotonic() + self.PATIENCE
        while observer.kernel.identity(child.pid) is not None:
            self.assertLess(time.monotonic(), until)
        # It waits to be reaped, and nobody has noticed.
        runs, asked = observer.runs, []
        with patch.object(observer, "runs", lambda each: asked.append(time.monotonic()) or runs(each)):
            observer.sample()
        self.assertEqual((observer.samples[-1]["app_runs"], child.pid in observer.samples[-1]["processes"], observer.app_exit.done.is_set()), (False, True, False))
        # One that is found was there at the time of the sample, not only before.
        self.assertGreaterEqual(asked[0], observer.samples[-1]["at"])
        observer.app_exit = None

    def test_an_app_that_ends_just_after_its_time_was_up_did_not_exit(self):
        """The commands beside the exit go on after that was settled. What the
        App does meanwhile came too late, and the exit is not taken for one.
        They tell it alone here: no sample is taken."""
        observer = self.leaving_late()
        ask_to_leave, ask_until, settled = observer.ask_to_leave, observer.ask_until, []

        def asked(route):
            result = ask_to_leave(route)
            self.no_sample_before_the_end(observer)
            # The time for the exit is the next thing that is read from it.
            observer.args.timeout = 0.2
            return result

        def until(over):
            observer.args.timeout = self.PATIENCE

            def looked():
                stops = over()
                if stops and not settled:
                    settled.append(observer.alive())
                    (self.home / "go").touch()
                    self.assertTrue(observer.app_exit.done.wait(self.PATIENCE))
                return stops
            return ask_until(looked)
        observer.ask_to_leave, observer.ask_until = asked, until
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1), redirect_stdout(io.StringIO()):
            observer.launch()
            observer.leave("quit", "sigterm")
        phase, = observer.phases
        self.assertEqual((settled, observer.app_exit.process.returncode, phase["exit"]), ([True], 0, None))
        self.assertEqual(HARNESS["judge_phase"](phase), ["app_did_not_exit"])

    def test_an_exit_that_no_command_waited_for_is_looked_at_once(self):
        """Each of them had failed before. The App had ended by then or not."""
        for ends in (True, False):
            observer = self.leaving_late()

            def until(_over, ends=ends, observer=observer):
                if ends:
                    (self.home / "go").touch()
                    self.assertTrue(observer.app_exit.done.wait(self.PATIENCE))
                return {name: [] for name in HARNESS["CLI_CALLS"]}
            observer.ask_until = until
            with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1, DRAIN_BUDGET_MS=300, STOP_SECONDS=1), redirect_stdout(io.StringIO()):
                observer.launch()
                try:
                    observer.leave("quit", "sigterm")
                except TypeError as error:
                    self.fail(f"an end that nobody had seen was used: {error}")
            with self.subTest(ends=ends):
                self.assertEqual(observer.phases[0]["exit"] is not None and observer.phases[0]["exit"]["status"], 0 if ends else False)
                self.assertEqual("app_did_not_exit" in HARNESS["judge_phase"](observer.phases[0]), not ends)
            self.doCleanups()
            self.setUp()

    def test_a_scan_just_after_its_time_was_up_excuses_no_update(self):
        """Nor does one that ends then tell that none was running."""
        for working, verdict in ((False, ("failed", "a_source_change_was_not_followed")), (True, ("missing", "a_scan_was_still_running"))):
            observer = self.lifecycle(watch=False)
            began, wait_until = time.monotonic(), observer.wait_until
            observer.args.timeout = 0 if working else self.PATIENCE
            observer.samples = [{"at": began + 10, "workers": [7] if working else [], "processes": {}}]
            observer.followed = lambda _session: {"listed": False, "complete": True, "publication": "p", "why": None}

            def decided(test, *rest, working=working, observer=observer, began=began):
                def looked():
                    stops = test()
                    if stops:
                        # One begins, or a long time goes by without any.
                        observer.samples.append({"at": began + 100, "workers": [] if working else [8], "processes": {}})
                    return stops
                return wait_until(looked, *rest)
            observer.wait_until = decided
            with self.subTest(working=working):
                seen = observer.observe_update("a session", began, began)
                self.assertEqual(seen["still_working"], working)
                self.assertEqual(HARNESS["automatic_update"]("on", {"client_excluded": False, "on": seen}), verdict)
            self.doCleanups()
            self.setUp()

    def test_a_wait_that_gives_up_does_not_look_again(self):
        """Every other wait ends the run when its time is up, and what comes
        just after that does not go on with it."""
        observer, asked = self.lifecycle(watch=False), []
        for wait in (lambda: HARNESS["wait_for"](lambda: asked.append(1) or True, None, SimpleNamespace(timeout=0), "too late"),
                     lambda: (setattr(observer.args, "timeout", 0), observer.wait_until(lambda: asked.append(1) or True, "too late"))):
            with self.assertRaisesRegex(HARNESS["Refusal"], "too late"):
                wait()
        self.assertEqual(asked, [])

        def one():
            observation = HARNESS["ExitObservation"].__new__(HARNESS["ExitObservation"])
            vars(observation).update(error=None, at=time.monotonic(), began=time.monotonic() - 1, image=CLI, process=SimpleNamespace(pid=7, args=["x"], returncode=0))
            observation.done = EndsTooLate(lambda: observation.done.set())
            return observation
        for name in ("x.out", "x.err"):
            (self.work / name).touch()
        late = one()
        with self.assertRaises(subprocess.TimeoutExpired):
            observer.finish_call("x", late)
        self.assertTrue(late.done.is_set())
        # Beside an exit it is asked and not waited for.
        late, looks = one(), iter([False])
        late.done = SimpleNamespace(is_set=lambda: next(looks, True), wait=lambda _timeout: True)
        observer.cli_call = lambda _name: ("x", late)
        with self.assertRaises(subprocess.TimeoutExpired):
            observer.ask_until(lambda: True)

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
        # And once more, while the path is never without a bundle.
        inode = (observer.app / "content").stat().st_ino
        with patch.object(observer, "move", lambda *_: self.fail("the path was without a bundle")):
            self.assertEqual(observer.swap_at_once(), {})
        self.assertNotIn((observer.app / "content").stat().st_ino, (inode, self.inode))
        observer.check_app()
        observer.close()
        self.assert_only_the_original(observer)

    def test_only_two_bundles_of_the_run_change_places(self):
        observer, _ = self.swapping()
        other = self.work / "other"
        observer.copy_bundle(observer.app, other)
        for path in (observer.app, other):
            path.rename(self.root / "moved")
            self.foreign(path)
            with self.subTest(path=path.name), self.assertRaisesRegex(HARNESS["Refusal"], "left alone"):
                observer.exchange(observer.app, other)
            self.assertEqual((path / "content").read_text(), "foreign")
            HARNESS["shutil"].rmtree(path)
            (self.root / "moved").rename(path)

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
        attempts = [HARNESS["Seen"](began_ms=began, ended_ms=ended) for began, ended in
                    ((1_000, 1_990), (1_000, 2_020), (1_000, 2_200), (2_100, 2_200), (2_900, 3_500), (1_000, 4_000), (3_010, 3_500))]
        # The second one may have ended before: its end is seen a moment late.
        self.assertEqual([each["in_window"] for each in observer.within({"scan": attempts}, 2, 3)["scan"]], [False, False, True, True, True, True, False])
        # The answers themselves are left as they were.
        self.assertFalse(any("in_window" in each for each in attempts))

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
        # Two processes, made of one file.
        self.assertEqual([len({each[name] for each in calls["maintain"]}) for name in ("pid", "image")], [2, 1])
        self.assertEqual(len(calls["scan"]), 1)

    def test_only_the_reader_of_the_running_app_counts(self):
        """Not one that an App before it left behind, and none of a sample
        that is older than the App."""
        observer = self.lifecycle(watch=False)
        app, reader, parent, old = [1, "app"], [10, "reader"], [10, "call"], [1, "reader"]
        self.assertEqual(observer.readers({"at": 5, "processes": {11: old}}), [])
        observer.app_exit = SimpleNamespace(began=5, process=SimpleNamespace(pid=10), done=SimpleNamespace(is_set=lambda: True))
        for at, processes, expected in ((5, {10: app, 11: reader}, [11]), (4.9, {10: app, 11: reader}, []), (5, {10: app, 11: old}, []), (5, {11: old}, []),
                                        (5, {10: app, 11: parent, 12: [11, "reader"], 13: old}, [12]), (5, {10: app, 11: parent}, []), (5, {}, [])):
            with self.subTest(at=at, processes=processes):
                self.assertEqual(observer.readers({"at": at, "processes": processes}), expected)
        # That is what a launch waits for and what a phase says it saw.
        observer.samples = [{"at": at, "processes": {10: app, 11: each}, "locks": {}, "born": {}, "workers": [], "stale": []} for at, each in ((4, reader), (5, old), (6, old), (7, old))]
        observer.wait_until = lambda test, _failure: self.assertTrue(test())
        for later, expected in (({11: old}, False), ({11: reader}, True)):
            with redirect_stdout(io.StringIO()), observer.phase("upgraded"):
                observer.samples += [{**observer.samples[0], "at": 8, "processes": {10: app, **later}}] * 2
            self.assertEqual(observer.phases[-1]["reader_seen"], expected)
        observer.app_exit = None

    def test_an_upgraded_app_is_made_of_the_new_bundle(self):
        observer = self.lifecycle(watch=False)
        entry = HARNESS["entry_id"]
        old = entry(observer.executable)

        @HARNESS["contextmanager"]
        def phase(name, **fields):
            record = {"phase": name, **fields}
            yield record
            observer.phases.append(record)
        observer.phase, observer.run_calls, observer.observed = phase, dict, lambda _record: None
        observer.kernel.path = lambda _pid: str(observer.executable)
        with patch.dict(HARNESS, image_identity=entry):
            # The new files are there in both cases. What runs is asked, too.
            for image, expected in ((lambda: entry(observer.executable), True), (lambda: old, False)):
                def launch(image=image):
                    observer.app_exit = SimpleNamespace(image=image(), process=SimpleNamespace(pid=7), done=SimpleNamespace(is_set=lambda: True))
                observer.launch = launch
                observer.upgrade("exchange")
                HARNESS["shutil"].rmtree(observer.work / "next.bundle")
                observer.made.pop(observer.work / "next.bundle")
                self.assertEqual(observer.phases[-1]["new_bundle"], expected)
        observer.app_exit = None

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


def scan_event(kind="scan_completed", skipped=False, reason=None):
    return {"type": kind, "domain": "session", "skipped": skipped, "reason": reason}


# What a process was made of, in every record: the CLI of a lifecycle run, and
# the one in the bundle from before the replacement and in the one after it.
CLI, OLD, NEW = (1, 1), (1, 2), (1, 3)


def look(**fields):
    """Of a watch, at one moment, and whether the time of the wait before it
    was up."""
    return {"at_ms": 1_000.0, "pid": 7, "image": OLD, "alive": True, "after_ms": 50.0, "told": True, "reported": False, "lock": "held", "events": (),
            "overdue": False, **fields}


def held(**fields):
    """Of a command that pauses, at one moment: what its lock was is only
    asked when it has come there, and not when it is let go. Nor is whether
    the time for that was up."""
    return {"at_ms": 1_000.0, "pid": 7, "image": OLD, "alive": True, "after_ms": 20.0, "paused": True, "overdue": False, **fields}


# One thing at a time that leaves open whether it was held at that moment: it
# had not paused, it had ended, or it may have gone on by itself.
NOT_PAUSED, ENDED, TOO_LATE = {"paused": False}, {"alive": False}, {"after_ms": 110_000.0}
# The two looks, when its lock is looked at and when it is let go. What can
# follow on what: an end is for good, and time only goes on.
LOOKS = (({}, {}), ({}, ENDED), ({}, TOO_LATE), (NOT_PAUSED, NOT_PAUSED), (NOT_PAUSED, {}), (NOT_PAUSED, ENDED), (NOT_PAUSED, TOO_LATE),
         (ENDED, ENDED), (TOO_LATE, TOO_LATE), (TOO_LATE, {**ENDED, **TOO_LATE}))


def answered(image=OLD, **fields):
    """What a command came to, all else being right."""
    return {"pid": 7, "image": image, "began_ms": 950.0, "ended_ms": 1_900.0, "status": 0, "code": None, "overdue": False, "resource": None, "reason": None,
            "told": True, "installed_data": False, "listed": None, "events": None, **fields}


NEXT = answered(NEW, installed_data=True)


def refusal(reason, status=1):
    return {"status": status, "code": "state_ownership_refused", "resource": "state_root", "reason": reason}


def roots(touched):
    """The two records that show these roots, and no others, changed."""
    return {"roots_before": dict.fromkeys(HARNESS["ROOTS"]), "roots_after": {name: "changed" if touched.get(name) else None for name in HARNESS["ROOTS"]}}


def cli_case(outcome, how="move", point="start", answer=(), touched=None, **records):
    """What is seen of a command with this outcome, all else being right.
    `answer` is what it says otherwise, and every other record can be given."""
    said, left = {}, {}
    case = {"how": how, "point": point, "bundles": {"old": OLD, "new": NEW}, "lock_before": {"lock": "free"}, "lock_after": {"lock": "free"},
            "replaced": {"path_missing": how == "move"}, "path_after": {"path_missing": how == "move"}, "next_command": NEXT, "next_isolated": {"isolated": False}}
    if HARNESS["CLI_POINTS"][point]:
        case.update(lock_look=held(lock="held" if point == "within_recheck_under_lock" else "free"), release_look=held())
    if point == "between_rounds":
        done = (scan_event(),)
        case.update(watch_before=look(events=done), watch_beside=look(), asked=look(alive=outcome == "stopped"))
        left["installed"], said["events"] = True, ()
        if how == "exchange":
            case.update(watch_through=look(events=done), watch_after=look(), next_command={**NEXT, "listed": True})
            said["events"] = done
        else:
            case["watch_end"] = look()
    if outcome.startswith("refused:"):
        said.update(refusal(outcome.split(":")[1]))
    elif outcome.startswith("error:"):
        said.update(status=1, code=outcome.split(":")[1])
    elif outcome == "installed":
        said["installed_data"] = left["installed"] = True
    elif outcome in HARNESS["ROOTS"]:
        left[outcome] = True
    if outcome == "not_started":
        case["start_error"] = {"error": "ENOENT"}
    else:
        case["answer"] = answered(**{"image": NEW if how == "exchange" and point == "start" else OLD, **said, **dict(answer)})
    return {**case, **roots(left if touched is None else touched), **records}


def writers_case(**records):
    return {"how": "move", "bundles": {"old": OLD, "new": NEW}, "lock_before": {"lock": "free"}, "lock_look": held(lock="held"), "release_look": held(),
            "scans": (answered(OLD), answered(NEW)), "workers": {"pids": [7]}, "retries": (), "isolated": {"isolated": False}, **records}


def expected_at(how, point):
    """What H4 says of a command there, in the words of the verdict."""
    if how == "exchange" and not point.startswith("explicit"):
        return {"stopped" if point == "between_rounds" else "installed"}
    return HARNESS["WITHOUT_THE_PATH"][point]


def installed_cli_phase(how, **fields):
    return {"phase": "installed_cli", "how": how, "two_workers_ms": 0, "foreign_scan_owners": [],
            "cases": {point: cli_case(sorted(expected_at(how, point))[0], how, point) for point in HARNESS["CLI_POINTS"]}, "writers": writers_case(),
            "at_rest": {"locks": [], "descendants": [], "unsettled": [], "ownership_lock": "free"}, **fields}


def handoff_run():
    def leave():
        return lifecycle_phase("quit", route="terminate", at_rest={"locks": [], "descendants": [], "unsettled": [], "ownership_lock": None})
    # Only the exits are told apart by their order.
    return [leave(), *(phase for how in HARNESS["REPLACEMENTS"] for phase in (lifecycle_phase("upgraded", how=how), leave())),
            *(installed_cli_phase(how) for how in HARNESS["REPLACEMENTS"]),
            {"phase": "set_up", "commands": {name: answered() for name in ("register", "scan", "sessions")}}]


UNRESOLVED, NO_RECEIPT = HARNESS["UNRESOLVED"], HARNESS["NO_RECEIPT"]
REFUSED = ("refused:", "not_started", "start_failed:")


class World:
    """One way in which a command that keeps to H4 can have come to what was
    seen: how far it had got when its bundle was replaced, and what became of
    it. `outcome` is how it ends, `root` the state it uses, and `faults` the
    looks at the ownership lock that this way does not explain."""
    def __init__(self, outcome, root=None, faults=()):
        self.outcome, self.root, self.faults = outcome, root, frozenset(faults)


# How far a command has got, and what it comes to when the path goes then:
# before its start, before and in the selection of the root, before and in both
# looks that follow, the last one with the lock, and past all that.
STAGES = ("not_started", "default_isolated", "default_isolated", UNRESOLVED, NO_RECEIPT, UNRESOLVED, NO_RECEIPT, "installed")
OWN_LOCK = 6


def path_was(case):
    return {("move", True, True): "gone", ("exchange", False, False): "whole"}.get(
        (case["how"], case["replaced"]["path_missing"], case["path_after"]["path_missing"]), "unknown")


def was_there(record):
    """Whether it stood at its pause at the moment of this one record."""
    return bool(record) and record["paused"] and record["alive"] and not record["after_ms"] >= 110_000


def worlds_of_a_call(case):
    """Of every call but a watch. What is not known for certain may have been
    any way."""
    path, lookup, before = path_was(case), HARNESS["CLI_POINTS"][case["point"]], case["lock_before"]["lock"]
    looked, held = (was_there(case.get(name)) for name in ("lock_look", "release_look"))
    # Once it was seen there, it cannot be before that any more.
    stages = {"start": [0], "before_selection": [1]}.get(case["point"], [lookup + 1] if held else range(lookup + 1 if looked else 1, 8))
    faults = set()
    if looked:
        lock = case["lock_look"]["lock"]
        under = not case["point"].startswith("explicit") and lookup + 1 == OWN_LOCK
        if under and lock == "free":
            faults = {"no_ownership_lock_while_it_used_the_state"}
        # Somebody else's only if there was one before.
        elif not under and lock == "held" and before == "free":
            faults = {"ownership_lock_held_before_it_was_due"}
    if case["point"].startswith("explicit"):
        return [World("explicit", "explicit", faults)]
    found = []
    for stage in stages:
        # Whenever it opens its state later, it looks again.
        again = {UNRESOLVED, NO_RECEIPT}
        ends = {"gone": {STAGES[stage]} | (again if STAGES[stage] == "installed" else set()), "whole": {"installed"},
                "unknown": {"installed", *STAGES[stage:], *again}}[path]
        found += [World(end, end if end in HARNESS["ROOTS"] else None, faults) for end in ends]
    return found


# How far a watch has got: before the selection of its root, before the lock,
# with the lock, listening to signals in its first round, past a round that
# said something, past one that read all sessions.
SAID, READ = 4, 5


def worlds_of_a_watch(case):
    path, first, later = path_was(case), case["watch_before"], case.get("watch_after")
    foreign, found = case["lock_before"]["lock"] != "free", []
    for stage in range(6):
        if first["told"] != (stage >= SAID) or HARNESS["completed"](first["events"]) != (stage == READ):
            continue
        if first["lock"] == "held" and stage < 2 and not foreign:
            continue
        early = {"no_ownership_lock_before_the_replacement"} if first["lock"] == "free" and first["alive"] and stage >= 2 else set()
        ends = {"stopped"} | ({HARNESS["NOT_YET_LISTENING"]} if not case["answer"]["told"] else set())
        for then in range(stage, 6) if later else [stage]:
            late = set()
            if later:
                if later["told"] != (then >= SAID) or later["lock"] == "held" and then < 2 and not foreign:
                    continue
                late = {"no_ownership_lock_after_the_replacement"} if later["lock"] == "free" and later["alive"] and then >= 2 else set()
            if path != "gone" or stage:
                # It uses the installed state. Once it is over its first round,
                # the next one begins without the path, and that is its end.
                found += [World(end, "installed", early | late) for end in
                          (set() if path == "gone" and stage == READ else ends) | ({UNRESOLVED, NO_RECEIPT} if path != "whole" else set())]
            if path != "whole" and not stage and not (later and later["lock"] == "held" and not foreign):
                found += [World(end, "default_isolated", early) for end in ends]
    return found


def every(**choices):
    return (dict(zip(choices, values)) for values in itertools.product(*choices.values()))


class HandoffJudgementTests(unittest.TestCase):
    ROOTS = HARNESS["ROOTS"]
    LOCKS = ("free", "held", None)
    PATHS = tuple(itertools.product((False, True), repeat=2))
    TRACES = tuple(dict(zip(HARNESS["ROOTS"], each)) for each in itertools.product((False, True), repeat=3))
    # What a command can answer: each way to fail, each refusal, and success
    # with and without the session that only the installed state has. A text
    # is why it did not even start.
    OTHER = "receipt_other_executable"
    FAILED = ({"status": 1, "code": "runtime_error"}, {"status": 0, "code": "runtime_error"}, {"status": 1}, {"status": -signal.SIGKILL}, {"status": -signal.SIGTERM},
              {"status": -signal.SIGTERM, "overdue": True}, refusal(OTHER), refusal("receipt_missing", 0), {**refusal("receipt_missing"), "resource": "client_config"})
    REFUSED = (refusal("executable_unresolved"), refusal("receipt_missing"))
    ANSWERS = ("ENOENT", "EACCES", *FAILED, *REFUSED, {"installed_data": True}, {})
    # One of each outcome: what an answer comes to is enumerated by itself, and
    # the rules are given no more of it.
    LATE = {"overdue": True, "installed_data": True}
    ENDS = ("ENOENT", "EACCES", FAILED[0], refusal(OTHER), *REFUSED, {"installed_data": True}, {}, LATE)
    NEXTS = (NEXT, None, {**NEXT, "status": 1}, {**NEXT, "code": "runtime_error"}, {**NEXT, "installed_data": False}, {**NEXT, "image": OLD},
             {**NEXT, "overdue": True}, {**NEXT, "overdue": True, "status": -signal.SIGTERM, "installed_data": False})

    def drawn(self, **choices):
        """Evidence that is read by a rule of its own and by no other: one
        value of each for every case of the rest, always the same ones. They
        come round after a prime number of cases, so never in step with the
        rest. The second result has every combination that was drawn."""
        draw = random.Random(1).randrange
        met = [tuple(draw(len(values)) for values in choices.values()) for _ in range(4_999)]
        rounds = itertools.cycle([{name: values[index] for (name, values), index in zip(choices.items(), each)} for each in met])
        return lambda: dict(next(rounds)), set(met)

    def assert_each_with_each(self, met, *sizes):
        for one, other in itertools.combinations(range(len(sizes)), 2):
            self.assertEqual(len({(each[one], each[other]) for each in met}), sizes[one] * sizes[other])

    @staticmethod
    def touched(case):
        return {name: case["roots_after"][name] != case["roots_before"][name] for name in HARNESS["ROOTS"]}

    def outcome(self, case):
        """Written once more, from the answer alone."""
        if case.get("start_error"):
            reason = case["start_error"]["error"]
            return {"ENOENT": "not_started"}.get(reason, f"start_failed:{reason}")
        answer = case["answer"]
        if answer["overdue"]:
            return "did_not_end"
        asked = bool(case.get("asked")) and case["asked"]["alive"]
        ended_by_us = asked and answer["status"] == -15
        if answer["code"]:
            refused = (answer["code"], answer["resource"]) == ("state_ownership_refused", "state_root") and (answer["status"] == 1 or ended_by_us)
            return f"refused:{answer['reason']}" if refused else f"error:{answer['code']}"
        if answer["status"]:
            return HARNESS["NOT_YET_LISTENING"] if ended_by_us and not answer["told"] else f"error:{answer['status']}"
        if case["point"] == "between_rounds":
            return "stopped" if asked else "ended_on_its_own"
        touched = self.touched(case)
        used = {root for root in ("default_isolated", "explicit") if touched[root]} | ({"installed"} if answer["installed_data"] else set())
        return used.pop() if len(used) == 1 else "unknown"

    @staticmethod
    def took(case):
        """How long it went on after it was asked to end."""
        return case["answer"]["ended_ms"] - case["asked"]["at_ms"] if case.get("asked") and case["asked"]["alive"] else 0

    def wrong(self, case, worlds):
        """Every failure there has to be, and why there can be no other: what
        no world explains."""
        outcome, touched, watch = self.outcome(case), self.touched(case), case.get("watch_before")
        found = set() if any(each.outcome == outcome for each in worlds) else {f"came_out_as:{outcome}"}
        used = {each.root for each in worlds} | ({"installed"} if watch else set())
        if outcome.startswith(REFUSED):
            used = {"installed"} if watch else set()
        found |= {f"{root}_state_changed" for root in self.ROOTS if touched[root] and root not in used}
        if touched["installed"] and touched["default_isolated"]:
            found.add("both_default_states_changed")
        # A look at the lock that is wrong whichever way it came to this.
        ways = [each for each in worlds if each.outcome == outcome] or worlds
        ways = [each for each in ways if each.root == "installed" or not (watch and touched["installed"])] or ways
        found |= frozenset.intersection(*(each.faults for each in ways))
        found |= {f"ownership_lock_held_{when}" for when, name in (("before_the_start", "lock_before"), ("after_the_end", "lock_after")) if case[name]["lock"] == "held"}
        found |= self.too_late(case)
        if watch and (watch["reported"] or not watch["alive"]):
            found.add("ended_before_the_replacement")
        if self.took(case) > 11_000:
            found.add("took_too_long_to_stop")
        then = case["next_command"]
        if then and then["overdue"]:
            found.add("next_command:did_not_end")
        if then and (then["status"], then["code"], then["installed_data"]) != (0, None, True):
            found.add("next_command:not_the_installed_state")
        if case["next_isolated"]["isolated"]:
            found.add("next_command:default_isolated_state_changed")
        return found

    @staticmethod
    def too_late(case):
        """What had not come when the time for it was up."""
        names = {"lock_look": "neither_paused_nor_ended_in_time", "watch_before": "no_completed_scan_in_time_before_the_replacement",
                 "watch_through": "no_completed_scan_in_time_beside_the_replacement", "watch_after": "no_completed_scan_in_time_after_the_replacement"}
        found = {text for name, text in names.items() if case.get(name) and case[name]["overdue"]}
        # Only where it had to end by itself: over its first round, and without its path.
        if case.get("watch_end") and case["watch_end"]["overdue"] and path_was(case) == "gone" and case["watch_before"]["events"][-1:] == (scan_event(),):
            found.add("went_on_without_its_path")
        return found

    def explained(self, case, worlds):
        """Whether one single world explains all of it."""
        outcome, touched = self.outcome(case), self.touched(case)
        traces = {root for root in self.ROOTS if touched[root]}
        return any(each.outcome == outcome and not each.faults and traces <= {each.root} for each in worlds)

    def complete(self, case):
        """That nothing is left open, whatever it says."""
        locks = [case[name]["lock"] for name in ("lock_before", "lock_after", "lock_look", "watch_before", "watch_after") if case.get(name)]
        known = path_was(case) != "unknown" and None not in locks and case["next_command"] is not None and case["next_command"]["image"] == NEW
        if case.get("answer"):
            known = known and case["answer"]["image"] == (NEW if (case["how"], case["point"]) == ("exchange", "start") else OLD)
        if case.get("release_look"):
            known = known and was_there(case["release_look"])
        if case.get("watch_before"):
            first, outcome, done = case["watch_before"]["events"], self.outcome(case), scan_event()
            known = known and bool(first) and first[-1] == done
            if case["how"] == "exchange":
                rounds = (first + case["watch_beside"]["events"], case["watch_through"]["events"], case["answer"]["events"])
                known = known and all(each and each[-1] == done for each in rounds) and case["next_command"]["listed"] is True
            known = known and not (outcome.startswith("refused:") and case["watch_beside"]["reported"]) and outcome != HARNESS["NOT_YET_LISTENING"]
            known = known and not 10_000 < self.took(case) <= 11_000
        return known

    def check(self, cases, worlds_of):
        """The invariants, for every one of these cases."""
        count, seen, bad, known = 0, set(), [], {}
        for case in cases:
            count += 1
            key = repr([case.get(name) for name in ("how", "point", "replaced", "path_after", "lock_before", "lock_look", "release_look", "watch_before", "watch_after")]
                       + [case.get("watch_before") and case["answer"]["told"]])
            worlds = known.get(key) or known.setdefault(key, worlds_of(case))
            failures, missing = HARNESS["judge_cli"](case)
            wrong = self.wrong(case, worlds)
            seen |= wrong
            # What is proven is there, all of it, and nothing that is not.
            fine = set(failures) == wrong and len(failures) == len(wrong)
            # Nothing fails that a command which keeps to H4 can have shown.
            fine = fine and (case["lock_before"]["lock"] == "held" or self.rest_is_wrong(case) or bool(failures) != self.explained(case, worlds))
            # What is open is missing, and never silently fine.
            if not fine or bool(missing) == self.complete(case):
                bad.append((case, sorted(wrong), failures, missing))
                if len(bad) == 3:
                    break
        self.assertEqual(bad, [], f"after {count} cases")
        return count, seen

    def rest_is_wrong(self, case):
        """What tells against it beside how it went."""
        then, watch = case["next_command"], case.get("watch_before")
        return (case["lock_after"]["lock"] == "held" or self.took(case) > 11_000 or case["next_isolated"]["isolated"]
                or bool(self.too_late(case))
                or bool(then) and (then["status"], then["code"], then["installed_data"], then["overdue"]) != (0, None, True, False)
                or bool(watch) and (watch["reported"] or not watch["alive"]))

    def test_every_answer_has_its_outcome(self):
        """Nothing else says what came of a command, and no rule sees more of
        its answer than that."""
        statuses = ({"status": 2}, refusal("executable_unresolved", 2), refusal("executable_unresolved", -signal.SIGKILL), refusal(self.OTHER, -15), {"status": -15, "code": "runtime_error"},
                    *({**each, "overdue": True} for each in ({}, {"status": 1, "code": "state_busy"}, refusal("receipt_missing"))))
        outcomes = set()
        for answer, point, asked, told, data, traces in itertools.product(
                (*self.ANSWERS, *statuses), ("start", "explicit_started", "between_rounds"), (True, False), (True, False), (True, False), self.TRACES):
            case = {**cli_case("not_started", "move", point), **roots(traces)}
            if isinstance(answer, str):
                case["start_error"] = {"error": answer}
            else:
                case.update(start_error=None, answer=answered(**{"installed_data": data, "told": told, "events": (), **answer}))
            if point == "between_rounds":
                case["asked"] = look(alive=asked)
            outcome = self.outcome(case)
            self.assertEqual(HARNESS["evidence_about"](case)["outcome"], outcome, case)
            outcomes.add(outcome)
        self.assertEqual(outcomes, {"not_started", "start_failed:EACCES", *self.ROOTS, "unknown", "stopped", "ended_on_its_own", "did_not_end", HARNESS["NOT_YET_LISTENING"],
                                    UNRESOLVED, NO_RECEIPT, "refused:" + self.OTHER, *(f"error:{each}" for each in ("runtime_error", "state_ownership_refused", 1, 2, -9, -15))})

    def test_every_evidence_of_a_call(self):
        """Every place, both replacements, every outcome, every trace in the
        three roots, every state of the path and of the lock, and every state
        of the pause at each of the two looks by itself."""
        pauses = [{"lock_look": held(lock=lock, **first), "release_look": held(**second)} for lock in self.LOCKS for first, second in LOOKS]
        draw, met = self.drawn(next_command=self.NEXTS, next_isolated=({"isolated": False}, {"isolated": True}), lock_after=[{"lock": each} for each in self.LOCKS],
                               image=(OLD, OLD, NEW), overdue=(False, True))

        def cases():
            for point, lookup in HARNESS["CLI_POINTS"].items():
                if point == "between_rounds":
                    continue
                for how in HARNESS["REPLACEMENTS"]:
                    base = cli_case("not_started", how, point)
                    for answer, traces, (after, later), before, pause in itertools.product(
                            self.ENDS, map(roots, self.TRACES), self.PATHS, [{"lock": each} for each in self.LOCKS], pauses if lookup else [{}]):
                        rest = draw()
                        image, overdue = rest.pop("image"), rest.pop("overdue")
                        if pause:
                            pause = {**pause, "lock_look": {**pause["lock_look"], "overdue": overdue}}
                        if isinstance(answer, str):
                            said = {"start_error": {"error": answer}}
                        else:
                            said = {"start_error": None, "answer": answered(image, **answer)}
                        yield {**base, **traces, **pause, "replaced": {"path_missing": after}, "path_after": {"path_missing": later}, "lock_before": before, **said, **rest}
        count, seen = self.check(cases(), worlds_of_a_call)
        self.assertEqual((count, len(met)), ((3 + 6 * 30) * 2 * 9 * 8 * 4 * 3, 8 * 2 * 3 * 3 * 2))
        self.assertLessEqual({"ownership_lock_held_before_it_was_due", "no_ownership_lock_while_it_used_the_state", "both_default_states_changed",
                              "ownership_lock_held_before_the_start", "ownership_lock_held_after_the_end", "next_command:not_the_installed_state",
                              "came_out_as:did_not_end", "next_command:did_not_end", "neither_paused_nor_ended_in_time",
                              "next_command:default_isolated_state_changed", *(f"{root}_state_changed" for root in self.ROOTS)}, seen)

    def test_every_evidence_of_a_watch(self):
        """Both replacements, every end, before, beside and after the
        replacement and after it was asked to, with everything that was seen of
        its output, its lock and its scans until then."""
        done, pending = (scan_event(),), (scan_event("scan_pending", reason="source_unreadable"),)
        ends = [(asked, each) for asked in (True, False) for each in ({}, self.FAILED[0], {"status": -signal.SIGTERM}, refusal(self.OTHER), *self.REFUSED, refusal("receipt_missing", -15))]
        # Only one that was there can still be there when its time is up.
        ends.append((True, {"overdue": True}))
        scans = ((), done, pending)
        draw, met = self.drawn(next_command=self.NEXTS, next_isolated=({"isolated": False}, {"isolated": True}), lock_after=[{"lock": each} for each in self.LOCKS],
                               beside=scans, through=scans, last=scans, listed=(True, False, None), took=(100, 10_000, 10_001, 11_000, 11_001),
                               explicit=(False, False, False, True), image=(OLD, OLD, NEW), reported=(False, True),
                               late_before=(False, True), late_through=(False, True), late_after=(False, True))
        read, base = set(), {how: cli_case("stopped", how, "between_rounds") for how in HARNESS["REPLACEMENTS"]}

        def cases():
            for choice in every(how=HARNESS["REPLACEMENTS"], end=ends, installed=(False, True), isolated=(False, True), path=self.PATHS, lock_before=self.LOCKS,
                                first=(((), False), ((), True), (pending, True), (done, True)), lock=self.LOCKS, alive=((True, False), (False, False), (True, True)),
                                told=(False, True), later=(None, *itertools.product((False, True), self.LOCKS, (True, False))), reported=(False, True),
                                went_on=(False, True)):
                how, (asked, answer), (before, told), later = (choice[name] for name in ("how", "end", "first", "later"))
                # Output does not go away again, and one that is asked is there.
                if (how == "exchange") != (later is not None) or told > choice["told"] or later and not told <= later[0] <= choice["told"]:
                    continue
                # It has to end by itself only after a move.
                if later and (asked and not later[2] or choice["reported"] or choice["went_on"]):
                    continue
                rest = draw()
                # Beside an exchange only the gap reads it.
                beside_reported = rest.pop("reported") if later else choice["reported"]
                beside, through = ((rest.pop(name), ())[not (later and later[0])] for name in ("beside", "through"))
                last, listed, took, image, *late = (rest.pop(name) for name in ("last", "listed", "took", "image", "late_before", "late_through", "late_after"))
                alive, reported = choice["alive"]
                case = {**base[how], **rest, **roots({"installed": choice["installed"], "default_isolated": choice["isolated"], "explicit": rest.pop("explicit")}),
                        "replaced": {"path_missing": choice["path"][0]}, "path_after": {"path_missing": choice["path"][1]}, "lock_before": {"lock": choice["lock_before"]},
                        "watch_before": look(told=told, lock=choice["lock"], alive=alive, reported=reported, events=before, overdue=late[0]),
                        "watch_beside": look(reported=beside_reported, events=beside), "asked": look(alive=asked),
                        "answer": answered(image, **{"told": choice["told"], "ended_ms": 1_000.0 + took, "events": last if later and choice["told"] else (), **answer})}
                if case["next_command"]:
                    case["next_command"] = {**case["next_command"], "listed": listed if later else None}
                if not later:
                    case["watch_end"] = look(overdue=choice["went_on"])
                else:
                    case.update(watch_through=look(events=through, overdue=late[1]), watch_after=look(told=later[0], lock=later[1], alive=later[2], overdue=late[2]))
                    read.add(json.dumps([before, beside, through, case["answer"]["events"], listed]))
                yield case
        count, seen = self.check(cases(), worlds_of_a_watch)
        # What a rule reads together is met together, each with each.
        self.assertEqual((count, len(read)), (300_672, 3 * 3 * 3 * 3 * 3))
        self.assert_each_with_each(met, 8, 2, 3, 3, 3, 3, 3, 5, 4, 3, 2, 2, 2, 2)
        self.assertLessEqual({"no_ownership_lock_before_the_replacement", "no_ownership_lock_after_the_replacement", "ended_before_the_replacement",
                              "took_too_long_to_stop", "came_out_as:did_not_end", "next_command:did_not_end", "came_out_as:error:-15", "came_out_as:ended_on_its_own", "came_out_as:stopped",
                              "default_isolated_state_changed", "went_on_without_its_path",
                              *(f"no_completed_scan_in_time_{when}_the_replacement" for when in ("before", "beside", "after"))}, seen)

    def test_every_evidence_of_two_scans(self):
        """What the runs of each of the two bundles came to, each in its time
        or after it, and who tried again, beside every state of the pause of the old one at each look and
        the new one ending before, just after and after the other went on."""
        busy, done, failed, lied = ({"status": 1, "code": "state_busy"}, {}, {"status": 1, "code": "runtime_error"}, {"status": 0, "code": "runtime_error"})
        retries = [(), *(((image, each),) for image in (OLD, NEW) for each in (busy, done, failed)), ((OLD, busy), (NEW, done)), ((NEW, done), (OLD, done))]
        draw, met = self.drawn(lock_before=[{"lock": each} for each in self.LOCKS], isolated=({"isolated": False}, {"isolated": True}), workers=({"pids": []}, {"pids": [7]}),
                               overdue=(False, True), again_overdue=(False, True))
        answers = (None, *({**each, "overdue": overdue} for each in (busy, done, failed, lied) for overdue in (False, True)))

        def expected(name, image, runs):
            """(failures, missing) of what this bundle answered, in order."""
            said = [each for each, answer in ((answer.get("code"), answer) for made_of, answer in runs if made_of == image)]
            if not said:
                return [f"{name}:not_run"], []
            if said == ["state_busy"]:
                return [], [f"{name}:was_busy_and_this_bundle_did_not_try_again"]
            if said[-1]:
                return [f"{name}:{said[-1]}"], []
            return [f"{name}:failed_before_success"] if {*said} - {None, "state_busy"} else [], []
        count = 0
        for old, new, tries, (began, ended), lock, (first, second), image in itertools.product(
                answers, answers, retries,
                ((950.0, 900.0), (950.0, 1_050.0), (950.0, 1_050.1), (1_000.1, 1_900.0)), self.LOCKS, LOOKS, (OLD, NEW)):
            runs = [(made_of, answer) for made_of, answer in ((OLD, old), (NEW, new)) if answer is not None]
            rest, count = draw(), count + 1
            overdue, tries = rest.pop("overdue"), [(made_of, {**answer, "overdue": rest["again_overdue"]}) for made_of, answer in tries]
            del rest["again_overdue"]
            failures, missing = HARNESS["judge_both_writers"](writers_case(
                scans=tuple(answered(made_of, **{"began_ms": began, "ended_ms": ended, **answer}) for made_of, answer in runs),
                # Whoever tries again does so after the old one went on.
                retries=tuple(answered(made_of, **{"began_ms": 2_000.0, "ended_ms": 2_100.0, **answer}) for made_of, answer in tries),
                lock_look=held(lock=lock, overdue=overdue, **first), release_look=held(**{"image": image, **second}), **rest))
            (wrong, open_), (also, more) = expected("old", OLD, [*runs, *tries]), expected("new", NEW, [*runs, *tries])
            wrong, open_, there = {*wrong, *also}, {*open_, *more}, second == {}
            wrong |= {f"{'old' if made_of == OLD else 'new'}:did_not_end" for made_of, answer in (*runs, *tries) if answer["overdue"]}
            wrong |= {name for name, holds in (("default_isolated_state_changed", rest["isolated"]["isolated"]), ("neither_paused_nor_ended_in_time", overdue), ("ownership_lock_held_before_the_start", rest["lock_before"]["lock"] == "held"),
                                               ("no_ownership_lock_while_it_used_the_state", first == {} and lock == "free")) if holds}
            open_ |= {name for name, holds in (("old_scan_not_known_to_have_been_held", not there), ("no_scan_worker_was_seen", not rest["workers"]["pids"]),
                                               ("not_known_to_run_at_the_same_time", not there or image != OLD or new is None or began > 1_000 or ended <= 1_050),
                                               ("ownership_lock_before_the_start_not_readable", rest["lock_before"]["lock"] is None),
                                               ("ownership_lock_while_it_was_held_not_readable", lock is None)) if holds}
            if (sorted(failures), sorted(missing)) != (sorted(wrong), sorted(open_)):
                self.fail((old, new, tries, began, ended, lock, first, second, image, rest, failures, missing))
        self.assertEqual((count, len(met)), (9 * 9 * 9 * 4 * 3 * 10 * 2, 3 * 2 * 2 * 2 * 2))

    def test_every_evidence_of_an_exit_of_the_app(self):
        """Each thing that goes wrong beside each that is not known."""
        met, late, unknown = drained(drain_record()), drained(drain_record(26_000), ended=26_200), drained(ended=26_000)
        rest = {"locks": [], "descendants": [], "unsettled": [], "ownership_lock": None}
        fields = {
            "exit": ((met, (), ()), ({**met, "status": 1}, ("app_exit_status",), ()), (late, ("drain_budget_missed",), ()),
                     (unknown, (), ("drain_duration:no_record",)), ({**unknown, "status": 1}, ("app_exit_status",), ("drain_duration:no_record",)), (None, ("app_did_not_exit",), ()),
                     ({**met, "in_time": False}, (), ("exit_in_time",)), ({**late, "in_time": False}, ("drain_budget_missed",), ("exit_in_time",))),
            "children_at_exit": (([], (), ()), ([7], ("children_outlived_the_app",), ())),
            "left": (([], (), ()), ([7], ("processes_left_behind",), ())),
            "started_after_exit": (([], (), ()), ([7], ("work_replayed_after_exit",), ())),
            "kept_cli": (({"status": 0, "code": None}, (), ()), *((each, ("cli_started_before_the_exit_did_not_finish",), ()) for each in
                                                                 (None, {"status": 1, "code": None}, {"status": 0, "code": "runtime_error"}))),
            "request": (([100, 101], (), ()), (None, (), ("request_time",))),
            "scan_across_the_request": (({"began_ms": 50, "ended_ms": 400}, (), ()), (None, (), ("cli_running_across_the_exit",))),
            "calls": ((lifecycle_calls(), (), ()), (lifecycle_calls(read=[{"status": 0, "code": "runtime_error"}]), ("read:runtime_error",), ()), ({}, tuple(f"{name}:not_run" for name in HARNESS["CLI_CALLS"]), ())),
            "two_workers_ms": ((0, (), ()), (2_001, ("more_than_one_scan_writer",), ())),
            "foreign_scan_owners": (([], (), ()), ([7], ("scan_lock_held_by_a_dead_or_foreign_process",), ())),
            "at_rest": ((rest, (), ()), (None, (), ("at_rest:not_observed",)), ({**rest, "locks": ["scan.lock"], "unsettled": [8]}, ("lock_left_behind:scan.lock",), ("at_rest:processes_of_unknown_origin",)),
                        ({**rest, "descendants": [7]}, ("processes_left_behind",), ())),
        }
        count = 0
        others = ["set_up", *(f"quit:{number}" for number in (2, 3))] + [f"{name}:{how}" for name in ("upgraded", "installed_cli") for how in HARNESS["REPLACEMENTS"]]
        for choice in itertools.product(*fields.values()):
            count += 1
            result = HARNESS["judge_handoff"]([lifecycle_phase("quit", route="terminate", **{name: value for name, (value, _, _) in zip(fields, choice)})])
            failures, missing = ({f"quit:1:{each}" for _, *both in choice for each in both[which]} for which in (0, 1))
            if (set(result["failures"]), set(result["missing"])) != (failures, missing | {*others, *HARNESS["ELSEWHERE"]}) or \
                    result["verdict"] != ("fail" if failures else "incomplete"):
                self.fail((choice, result))
        self.assertEqual(count, 8 * 2 * 2 * 2 * 4 * 2 * 2 * 3 * 2 * 2 * 4)

    def test_a_rule_is_given_its_own_evidence_and_no_other(self):
        """What the enumerations leave to turns: a rule that does not get some
        evidence cannot depend on it."""
        place = ("how", "point", "replaced", "path_after", "release_look", "watch_before")
        told = {
            "CLI_SIGNALS": {
                "outside_the_protocol": ("outcome",), "not_of_this_call": ("point", "outcome", "touched"),
                "although_the_path_was_whole": ("how", "point", "replaced", "path_after", "outcome", "touched"),
                "after_it_had_chosen": ("point", "lock_before", "lock_look", "release_look", "watch_before", "watch_after", "outcome", "touched"),
                "other_than_its_place_allows": (*place, "outcome", "touched"), "changed_although_refused": ("point", "outcome", "touched"),
                "changed_both_default_roots": ("touched",), "lock_held_before_the_start": ("lock_before",), "lock_held_after_the_end": ("lock_after",),
                "no_lock_when_due": ("point", "lock_look"), "lock_held_too_early": ("point", "lock_before", "lock_look"),
                "not_at_its_pause_in_time": ("lock_look",), "scan_not_completed_in_time": ("watch_before", "watch_through", "watch_after"),
                "went_on_without_its_path": (*place, "watch_end"), "next_did_not_end": ("next_command",),
                "watch_without_its_lock": ("how", "replaced", "path_after", "lock_before", "watch_before", "watch_after", "outcome", "touched"),
                "ended_before_the_replacement": ("watch_before",), "too_long_to_stop": ("asked", "answer"), "next_is_not_installed": ("next_command",),
                "next_changed_the_isolated_root": ("next_isolated",)},
            "CLI_GAPS": {
                "place_not_known": place, "another_bundle_ran": ("how", "point", "bundles", "answer", "next_command"), "lock_not_readable": ("lock_before", "lock_look"),
                "later_locks_not_readable": ("lock_after", "watch_before", "watch_after"), "order_not_known": ("watch_beside", "outcome"),
                "change_not_read": ("how", "watch_before", "watch_beside", "watch_through", "answer", "next_command"), "did_not_listen_yet": ("outcome",),
                "near_the_limit_to_stop": ("asked", "answer"), "next_not_run": ("next_command",)},
            "WRITER_SIGNALS": {"a_scan_did_not_end": ("bundles", "scans", "retries"), "not_at_its_pause_in_time": ("lock_look",), "a_scan_failed": ("bundles", "scans", "retries"), "scans_changed_the_isolated_root": ("isolated",), "lock_held_before_the_start": ("lock_before",),
                               "no_lock_when_due": ("point", "lock_look")},
            "WRITER_GAPS": {"no_other_try": ("bundles", "scans", "retries"), "old_scan_not_held": ("release_look",), "not_together": ("release_look", "bundles", "scans"),
                            "lock_not_readable": ("lock_before", "lock_look"), "no_worker_seen": ("workers",)}}
        self.assertEqual({table: {rule.__name__: HARNESS["evidence_of"](rule) for rule in HARNESS[table]} for table in told}, told)
        self.assertEqual(HARNESS["evidence_of"](HARNESS["what_came_of_it"]), ("point", "start_error", "asked", "answer", "touched"))
        # And there is such a record: a name that nobody writes reads as None.
        for kind, names, more in (("CLI", "OF_A_COMMAND", {"how", "point", "touched", "outcome"}), ("WRITER", "OF_TWO_SCANS", {"point"})):
            self.assertLessEqual({name for table in ("SIGNALS", "GAPS") for each in told[f"{kind}_{table}"].values() for name in each}, {*HARNESS[names], *more})
        seen = HARNESS["evidence_about"](cli_case("installed"))
        given = []
        HARNESS["told_by"]([lambda outcome, lock_after: given.append((outcome, lock_after)) or ()], seen)
        self.assertEqual(given, [("installed", {"lock": "free"})])

    def test_what_h4_says(self):
        """Written down once more, so that no change of the table goes unseen."""
        gap = [{"not_started"}, *[{"default_isolated"}] * 2, *[{UNRESOLVED}, {NO_RECEIPT}] * 2, {UNRESOLVED, NO_RECEIPT}, *[{"explicit"}] * 2]
        self.assertEqual([HARNESS["WITHOUT_THE_PATH"][point] for point in HARNESS["CLI_POINTS"]], gap)
        self.assertEqual([HARNESS["CLI_POINTS"][point] for point in HARNESS["CLI_POINTS"]], [None, None, 1, 2, 3, 4, 5, None, None, 1])
        for how, point in itertools.product(HARNESS["REPLACEMENTS"], HARNESS["CLI_POINTS"]):
            for outcome in expected_at(how, point):
                with self.subTest(how=how, point=point, outcome=outcome):
                    self.assertEqual(HARNESS["judge_cli"](cli_case(outcome, how, point)), ([], []))

    def test_what_is_open_by_name(self):
        unsure, done = "not_known_where_the_command_stood", (scan_event(),)

        def watch(how="exchange", outcome="stopped", **fields):
            return HARNESS["judge_cli"](cli_case(outcome, how, "between_rounds", **fields))

        def call(**fields):
            return HARNESS["judge_cli"](cli_case(UNRESOLVED, "move", "before_recheck", **fields))
        unread = {"lock": None}
        for verdict, missing in (
                (call(lock_look=held(lock=None), lock_before=unread, lock_after=unread, next_command=None),
                 ["ownership_lock_before_the_start_not_readable", "ownership_lock_while_it_was_held_not_readable", "ownership_lock_after_the_end_not_readable", "next_command:not_run"]),
                (call(release_look=held(paused=False)), [unsure]),
                (call(answer={"image": NEW}, next_command={**NEXT, "image": OLD}), ["not_known_to_run_from_the_bundle_of_its_place", "next_command:not_known_to_run_from_the_new_bundle"]),
                (watch(watch_before=look(events=done, lock=None), watch_after=look(lock=None)),
                 ["ownership_lock_before_the_replacement_not_readable", "ownership_lock_after_the_replacement_not_readable"]),
                (watch(watch_before=look()), [unsure, "an_earlier_change_was_outstanding"]),
                # Something was read between the look and the replacement.
                (watch(watch_beside=look(events=(scan_event("scan_pending"),))), ["an_earlier_change_was_outstanding"]),
                (watch(watch_through=look()), ["the_round_beside_the_replacement_is_not_known_to_be_over"]),
                (watch(answer={"events": ()}), ["no_completed_scan_after_the_replacement"]),
                (watch(next_command=NEXT), ["the_change_is_not_known_to_be_in_the_state"]), (watch(answer={"ended_ms": 11_000.1}), ["too_close_to_the_limit_to_stop"]),
                (watch("move", NO_RECEIPT, watch_beside=look(reported=True)), ["it_may_have_refused_before_the_replacement"]),
                (watch("move", "stopped", answer={"status": -15, "told": False}, watch_before=look(told=False)),
                 [unsure, "asked_to_end_before_it_listened"])):
            self.assertEqual(verdict, ([], missing))

    def test_a_record_stays_what_it_was(self):
        """Nothing is changed, added or taken back, and no moment comes twice."""
        once, seen = HARNESS["Once"](how="move"), HARNESS["Seen"](alive=True)
        once["lock_look"] = seen
        for change in (lambda: once.__setitem__("lock_look", {}), lambda: once.__setitem__("how", "move"), lambda: seen.__setitem__("alive", False), lambda: seen.__setitem__("more", 1),
                       *(lambda each=each, name=name: getattr(each, name)({"alive": False}) for each in (once, seen) for name in ("update", "__ior__")),
                       *(lambda each=each, name=name: getattr(each, name)("alive") for each in (once, seen) for name in ("pop", "setdefault", "__delitem__")),
                       *(lambda each=each, name=name: getattr(each, name)() for each in (once, seen) for name in ("clear", "popitem"))):
            with self.assertRaisesRegex(TypeError, "was seen"):
                change()
        self.assertEqual((once, json.dumps(once)), ({"how": "move", "lock_look": {"alive": True}}, '{"how": "move", "lock_look": {"alive": true}}'))

    def test_what_a_watch_said_of_its_scans(self):
        lines = [json.dumps(each) for each in (scan_event(), {**scan_event(), "domain": "usage"}, {"schema_version": 1, "command": "watch", "data": None},
                                               {**scan_event("scan_pending", reason="source_unreadable"), "changes": 2})]
        text = "\n".join([*lines, "[1]", '{"type":"scan_completed","domain":"session"']).encode()
        self.assertEqual(HARNESS["scan_events"](text, "session"), [scan_event(), scan_event("scan_pending", reason="source_unreadable")])
        for events, expected in (([], False), ([scan_event()], True), ([scan_event("scan_pending")], False), ([scan_event(skipped=True)], False),
                                 ([scan_event(reason="source_unreadable")], False), ([scan_event("scan_pending"), scan_event()], True), ([scan_event(), scan_event("scan_pending")], False)):
            with self.subTest(events=events):
                self.assertEqual(HARNESS["completed"](events), expected)

    def test_what_is_left_at_rest(self):
        """Every evidence of it. What is left is said whatever else is open."""
        judge = HARNESS["judge_rest"]
        for locks, left, unsettled, lock, owned in itertools.product(([], ["scan.lock", "state.lock"]), ([], [7]), ([], [8]), self.LOCKS, (False, True)):
            failures = [f"lock_left_behind:{name}" for name in locks] + ["processes_left_behind"] * len(left) + ["ownership_lock_held_at_rest"] * (lock == "held")
            # Where there is such a lock, what it was has to be known.
            missing = ["at_rest:processes_of_unknown_origin"] * len(unsettled) + ["at_rest:ownership_lock_not_readable"] * (owned and lock is None)
            with self.subTest(locks=locks, left=left, unsettled=unsettled, lock=lock, owned=owned):
                self.assertEqual(judge({"locks": locks, "descendants": left, "unsettled": unsettled, "ownership_lock": lock}, owned), (failures, missing))
        self.assertEqual(judge(None, True), ([], ["at_rest:not_observed"]))
        phases = handoff_run()
        phases[5]["at_rest"]["ownership_lock"] = None
        self.assertEqual(HARNESS["judge_handoff"](phases)["missing"][2:], ["installed_cli:move:at_rest:ownership_lock_not_readable"])

    def test_a_complete_run_still_is_no_pass(self):
        self.assertEqual(HARNESS["judge_handoff"](handoff_run()),
                         {"verdict": "incomplete", "failures": [], "missing": list(HARNESS["ELSEWHERE"])})

    def test_everything_that_was_not_run_is_missing(self):
        names = ["quit:1", "upgraded:move", "quit:2", "upgraded:exchange", "quit:3", "installed_cli:move", "installed_cli:exchange", "set_up"]
        for index, name in enumerate(names):
            phases = handoff_run()
            del phases[index]
            # Nothing tells which one of three alike was left out.
            with self.subTest(name=name):
                self.assertEqual(HARNESS["judge_handoff"](phases)["missing"][2:], ["quit:3" if name.startswith("quit") else name])
        phase = installed_cli_phase("move", writers=None)
        del phase["cases"]["start"]
        self.assertEqual(HARNESS["judge_installed_cli"](phase), ([], ["start:not_run", "writers:not_run"]))
        self.assertEqual(HARNESS["judge_installed_cli"]({**phase, "cases": None})[1],
                         [f"{point}:not_run" for point in HARNESS["CLI_POINTS"]] + ["writers:not_run"])

    def test_each_broken_property_fails_the_run(self):
        def writers(**fields):
            return {"writers": writers_case(**fields)}
        busy = {"status": 1, "code": "state_busy"}
        over = HARNESS["WORKER_HANDOVER_MS"]
        for index, fields, failures, missing in (
                (0, {"children_at_exit": [7]}, ["quit:1:children_outlived_the_app"], []),
                (2, {"left": [7]}, ["quit:2:processes_left_behind"], []),
                (4, {"at_rest": {**handoff_run()[0]["at_rest"], "locks": ["scan.lock"]}}, ["quit:3:lock_left_behind:scan.lock"], []),
                (4, {"at_rest": None}, [], ["quit:3:at_rest:not_observed"]),
                (1, {"new_bundle": False}, ["upgraded:move:old_bundle_still_running"], []),
                (1, {"calls_without_a_bundle": {}}, [], [f"upgraded:move:calls_without_a_bundle:{name}" for name in HARNESS["CLI_CALLS"]]),
                (3, {"calls_without_a_bundle": {}}, [], []),
                (3, {"reader_seen": False}, ["upgraded:exchange:no_read_only_child"], []),
                (5, {"two_workers_ms": over}, [], []),
                (5, {"two_workers_ms": over + 1}, ["installed_cli:move:more_than_one_scan_writer"], []),
                (6, {"foreign_scan_owners": [7]}, ["installed_cli:exchange:scan_lock_held_by_a_dead_or_foreign_process"], []),
                (6, {"at_rest": {**installed_cli_phase("move")["at_rest"], "ownership_lock": "held"}}, ["installed_cli:exchange:ownership_lock_held_at_rest"], []),
                (5, writers(scans=(answered(OLD), answered(NEW, **busy)), retries=(answered(NEW),)), [], []),
                (5, writers(scans=(answered(OLD), answered(NEW, **busy)), retries=(answered(NEW, **busy),)), ["installed_cli:move:writers:new:state_busy"], []),
                (5, writers(scans=(answered(OLD, **busy), answered(NEW)), retries=(answered(NEW),)), [], ["installed_cli:move:writers:old:was_busy_and_this_bundle_did_not_try_again"]),
                (5, writers(scans=(answered(OLD),)), ["installed_cli:move:writers:new:not_run"], ["installed_cli:move:writers:not_known_to_run_at_the_same_time"]),
                (5, writers(lock_look=held(lock="free")), ["installed_cli:move:writers:no_ownership_lock_while_it_used_the_state"], []),
                # Over its time is over its time, whatever came of it afterwards.
                (5, writers(scans=(answered(OLD, overdue=True), answered(NEW))), ["installed_cli:move:writers:old:did_not_end"], []),
                (5, writers(scans=(answered(OLD, **busy, overdue=True), answered(NEW)), retries=(answered(OLD),)), ["installed_cli:move:writers:old:did_not_end"], []),
                (6, writers(scans=(answered(OLD), answered(NEW, **busy, overdue=True))),
                 ["installed_cli:exchange:writers:new:did_not_end"], ["installed_cli:exchange:writers:new:was_busy_and_this_bundle_did_not_try_again"]),
                (7, {"commands": {"register": answered(overdue=True)}}, ["set_up:register:did_not_end"], []),
                (5, writers(isolated={"isolated": True}), ["installed_cli:move:writers:default_isolated_state_changed"], []),
                (5, writers(workers={"pids": []}), [], ["installed_cli:move:writers:no_scan_worker_was_seen"]),
                (5, {**writers(workers={"pids": []}), "two_workers_ms": over + 1}, ["installed_cli:move:more_than_one_scan_writer"], ["installed_cli:move:writers:no_scan_worker_was_seen"])):
            phases = handoff_run()
            phases[index] = {**phases[index], **fields}
            with self.subTest(index=index, fields=fields):
                self.assertEqual(HARNESS["judge_handoff"](phases), {
                    "verdict": "fail" if failures else "incomplete", "failures": failures, "missing": [*HARNESS["ELSEWHERE"], *missing]})


class OverItsTime(threading.Event):
    """The end of one that is still there when its time is up. That is so at
    once, however fast this machine is, and until it is asked to end."""
    def __init__(self, asked):
        super().__init__()
        self.asked = asked

    def wait(self, timeout=None):
        return self.asked.is_set() and super().wait(timeout)


class EndsTooLate(threading.Event):
    """The end of one that is still there when its time is up, and no more once
    that is decided: it ends before anybody can look again."""
    def __init__(self, end):
        super().__init__()
        self.end = end

    def wait(self, timeout=None):
        there = not self.is_set()
        self.end()
        return not there


class ModelCLI:
    """Resolves the installation and its state as the CLI does (internal/installation,
    internal/platform), in a thread. `faults` are what it may do wrong."""
    def __init__(self, observer, *faults):
        self.observer, self.faults = observer, faults
        # The numbers of the commands that are still there when their time is
        # up, and then end by themselves, as well as any other.
        self.late = ()
        self.real, self.ownership = observer.account / ".agentdeck", observer.ownership
        self.lock = threading.Lock()
        # No process has such a number, so the kernel is not asked for it.
        self.pids = itertools.count(1_000_001)
        observer.runs = lambda observation: not observation.done.is_set()
        # What was at the path when the observer last looked at a command.
        self.looked, look = None, observer.look_at

        def look_at(observation, **values):
            seen = look(observation, **values)
            self.looked = self.at_path()
            return seen
        observer.look_at = look_at
        # It is made of the file itself, whatever that holds. StandIns puts it back.
        of_a_script = HARNESS["image_identity"]
        HARNESS["image_identity"] = lambda path: (HARNESS["entry_id"] if Path(path).is_relative_to(observer.bundle.parent) else of_a_script)(path)

    def __call__(self, *arguments, explicit=None, pause=None, held=lambda: None):
        observer = self.observer
        observer.calls += 1
        label = f"cli{observer.calls}"
        if not observer.installed.exists():
            raise FileNotFoundError(2, "No such file or directory", str(observer.installed))
        observer.check_installed()
        observation = HARNESS["ExitObservation"].__new__(HARNESS["ExitObservation"])
        observation.done, observation.began, observation.error = threading.Event(), time.monotonic(), None
        observation.asked, observation.process = threading.Event(), SimpleNamespace(returncode=None, pid=next(self.pids), args=arguments)
        observation.image = self.looked = first = HARNESS["image_identity"](observer.installed)
        observation.send_signal, late = lambda _value: observation.asked.set(), observer.calls in self.late
        if late:
            observation.done = OverItsTime(observation.asked)
        out, err = ((observer.work / (label + end)).open("w", buffering=1) for end in (".out", ".err"))
        held()

        def run():
            with out, err, self.early():
                status = self.run(arguments, explicit, pause, out, err, observation.asked, first)
            if late:
                observation.asked.wait()
            observation.process.returncode, observation.at = status, time.monotonic()
            observation.done.set()
        threading.Thread(target=run, daemon=True).start()
        return label, observation

    def at_path(self):
        # In one step: the bundle may go at any moment.
        try:
            return HARNESS["entry_id"](self.observer.installed)
        except FileNotFoundError:
            return None

    def early(self):
        """Its lock from the first moment on, which is a fault."""
        if "takes its lock too early" not in self.faults or not self.ownership.exists():
            return nullcontext()
        shared = self.ownership.open()
        fcntl.flock(shared, fcntl.LOCK_SH)
        return shared

    def run(self, arguments, explicit, pause, out, err, asked, first):
        try:
            return self.goes_on(arguments, explicit, pause, out, err, asked, first)
        except TimeoutError:
            # As when its pause is over: the account cannot be looked up.
            if "uses the isolated root then" in self.faults:
                root = self.real.with_name(".agentdeck-dev")
                root.mkdir()
                self.write(root)
                return 0
            err.write(json.dumps({"error": {"code": "state_ownership_refused", "details": {"resource": "state_root", "reason": "real_root_unresolved"}}}) + "\n")
            return 1

    def goes_on(self, arguments, explicit, pause, out, err, asked, first):
        lookups = itertools.count(1)

        def lookup():
            if pause is not None and next(lookups) == pause[0] and "never pauses" not in self.faults:
                while "hangs before its pause" in self.faults:
                    # Until long after the time for that, and then it goes on.
                    if (pause[1] / "release").exists():
                        return
                    time.sleep(0.002)
                (pause[1] / "reached").touch()
                while not (pause[1] / "release").exists():
                    if "gives up its pause when its bundle goes" in self.faults and image() != first:
                        raise TimeoutError
                    time.sleep(0.002)

        def missing():
            return not self.observer.installed.exists() and "overlooks the missing path" not in self.faults
        image = self.at_path

        def replaced():
            # And looked at since, or it may be ahead of that look.
            while self.looked == first:
                time.sleep(0.002)

        def resolve():
            if missing():
                return "executable_unresolved"
            if "knows only the old bundle" in self.faults and image() != first:
                return "receipt_other_executable"
            lookup()
            return "receipt_missing" if missing() else None

        def refuse(reason):
            err.write(json.dumps({"error": {"code": "state_ownership_refused", "details": {"resource": "state_root", "reason": reason}}}) + "\n")
            if "writes although it was refused" in self.faults:
                self.write(self.real)
            return 1

        def fail():
            err.write(json.dumps({"error": {"code": "runtime_error"}}) + "\n")
            return 1

        if arguments[0] == "install":
            self.ownership.parent.mkdir(parents=True)
            self.ownership.touch()
            return 0
        if explicit is not None:
            lookup()
            root = self.real if "ignores the explicit root" in self.faults else (
                self.real.with_name(".agentdeck-dev") if "takes the isolated root for the explicit one" in self.faults else explicit)
            root.mkdir(exist_ok=True)
            self.write(root)
            return 0
        if "watch" in arguments and "has not begun when its bundle goes" in self.faults:
            replaced()
        if resolve() is not None:
            root = self.real.with_name(".agentdeck-dev")
            root.mkdir()
            (root / "db").write_text("x")
            if "watch" in arguments:
                asked.wait()
                return -15 if "does not listen to the signal" in self.faults else 0
            return 0
        lookup()
        if (reason := resolve()) is not None:
            return refuse(reason)
        lookup()
        with self.ownership.open() as shared:
            if "takes no lock" not in self.faults:
                fcntl.flock(shared, fcntl.LOCK_SH)
            if "keeps its lock" in self.faults:
                self.kept = os.dup(shared.fileno())
            if (reason := resolve()) is not None:
                return refuse(reason)
            self.real.mkdir(exist_ok=True)
            scans = 0
            for rounds in itertools.count():
                if "watch" in arguments and not rounds and "tells of another domain first" in self.faults:
                    out.write(json.dumps({**scan_event(), "domain": "usage"}) + "\n")
                if "watch" in arguments and f"is in round {rounds} when its bundle goes" in self.faults:
                    replaced()
                    while rounds and not self.fresh():
                        time.sleep(0.002)
                read = self.read(arguments)
                if "scan" in arguments:
                    # The other one is still there for a while.
                    time.sleep(0.1)
                    if "is busy when it was held" in self.faults and pause is not None:
                        err.write(json.dumps({"error": {"code": "state_busy"}}) + "\n")
                        return 1
                if "watch" not in arguments:
                    out.write("\n".join(read) + "\n" if "session" in arguments else "{}\n")
                    return 0
                if read:
                    scans += 1
                    pending = rounds and "never completes another scan" in self.faults
                    out.write(json.dumps(scan_event("scan_pending", reason="source_unreadable") if pending else scan_event()) + "\n")
                    if scans == 3 and "fails after its scan" in self.faults:
                        return fail()
                if f"is in round {rounds + 1} when its bundle goes" in self.faults:
                    # That one begins, with its look at the bundle, before the exchange.
                    continue
                if asked.wait(0.01):
                    return fail() if "fails when it is stopped" in self.faults else -15 if "does not listen to the signal" in self.faults else 0
                if image() != first:
                    replaced()
                if (reason := resolve()) is not None:
                    return refuse(reason)

    @staticmethod
    def write(root):
        with (root / "db").open("a") as stream:
            stream.write("x")

    def fresh(self):
        db = self.real / "db"
        known = db.read_text().split() if db.exists() else []
        return [path.stem for path in (self.observer.account / ".codex/sessions").glob("*.jsonl") if path.stem not in known]

    def read(self, arguments):
        """The sessions of the state after it was brought up to date, or only
        the new ones for a command that looks for changes."""
        with self.lock:
            db = self.real / "db"
            known = db.read_text().split() if db.exists() else []
            if "session" in arguments:
                return known
            fresh = self.fresh()
            if fresh:
                db.write_text("\n".join(known + fresh))
            return fresh


class Scripted:
    """Takes the place of a command of the stand-in, and never runs: between
    two looks of the observer it does what the test says, and nothing else. It
    keeps an account of its own of what was so at each look. What has to come
    of it is told from that account and never from the records."""
    def __init__(self, case, observer, lock=lambda _running: "free"):
        self.observer, self.runs, self.looks, self.records = observer, [], [], []
        # {moment: what happens then}, set by the test for every command.
        self.then, self.answers = {}, iter(())
        # {number of a wait: what happens once it is decided, before anybody
        # can look again}. One that is not to pause does so only there.
        self.decided, self.waits, self.pauses = {}, 0, True
        until, wait_until = observer.until, observer.wait_until

        def counted(*arguments):
            self.waits += 1
            self.happens(f"wait {self.waits}")
            return until(*arguments)

        def decided(test, *rest):
            def looked():
                stops = test()
                for each in self.decided.pop(self.waits, ()) if stops else ():
                    each()
                return stops
            return wait_until(looked, *rest)
        observer.until, observer.wait_until = counted, decided
        account, records, read = self, self.records, HARNESS["lock_state"]

        class Recorded(HARNESS["Once"]):
            """Keeps what every record was when it was given."""
            def __setitem__(self, name, value):
                super().__setitem__(name, value)
                records.append((self, name, json.dumps(value)))

        def lock_state(path):
            if path != observer.ownership:
                return read(path)
            running = [each for each in account.runs if each.there]
            account.looks.append({"lock": lock(running[0] if running else None), "pid": running[0].process.pid if running else None,
                                  "paused": bool(running) and running[0].paused, "told": bool(running) and running[0].told})
            return account.looks[-1]["lock"]
        patcher = patch.dict(HARNESS, lock_state=lock_state, Once=Recorded, image_identity=HARNESS["entry_id"])
        patcher.start()
        case.addCleanup(patcher.stop)
        observer.runs, observer.installed_call = lambda observation: observation.there, self
        for name in ("take_away", "put_back", "add_session"):
            self.around(name)
        answer = observer.answer

        def over(label, observation, *rest, **more):
            self.happens("asked to end" if "watch" in observation.process.args else "let go")
            if observation.there and not observation.answer.get("late"):
                self.end(observation)
            return answer(label, observation, *rest, **more)
        observer.answer = over

    def around(self, name):
        step = getattr(self.observer, name)

        def stepped(*arguments):
            self.happens("before " + name)
            result = step(*arguments)
            self.happens("after " + name)
            return result
        setattr(self.observer, name, stepped)

    def happens(self, moment):
        for each in self.then.pop(moment, ()):
            each()

    def __call__(self, *arguments, explicit=None, pause=None, held=lambda: None):
        """It is made of what is at the path now."""
        observer = self.observer
        observer.calls += 1
        label = f"cli{observer.calls}"
        if not observer.installed.exists():
            raise FileNotFoundError(2, "No such file or directory", str(observer.installed))
        answer = next(self.answers, {"installed": True})
        observation = HARNESS["ExitObservation"].__new__(HARNESS["ExitObservation"])
        vars(observation).update(
            done=EndsTooLate(lambda: self.end(observation)) if answer.get("late") else threading.Event(), root=explicit, began=time.monotonic(), error=None, at=None, label=label, answer=answer, there=True, paused=False, told=False,
            image=HARNESS["entry_id"](observer.installed), place=pause and pause[1], send_signal=lambda _value: None,
            process=SimpleNamespace(returncode=None, pid=1_000_001 + len(self.runs), args=arguments))
        for end in (".out", ".err"):
            (observer.work / (label + end)).touch()
        self.runs.append(observation)
        held()
        self.happens("started")
        if pause is not None and observation.there and self.pauses:
            self.pause(observation)
        return label, observation

    def pause(self, observation):
        (observation.place / "reached").touch()
        observation.paused = True

    def tell(self, observation, event):
        if observation.there:
            observation.told = True
            with (self.observer.work / (observation.label + ".out")).open("a") as out:
                out.write(json.dumps(event) + "\n")

    def end(self, observation):
        """Writes its answer, leaves its traces and ends. Once."""
        if not observation.there:
            return
        answer, work = observation.answer, self.observer.work
        if answer.get("code"):
            (work / (observation.label + ".err")).write_text(json.dumps({"error": {"code": answer["code"], "details": {
                "resource": "state_root", "reason": answer.get("reason")}}}) + "\n")
        if answer.get("installed"):
            with (work / (observation.label + ".out")).open("a") as out:
                out.write("\n".join([self.observer.marker, *self.observer.added]) + "\n")
        for root in (answer.get("isolated") and self.observer.account / ".agentdeck-dev", answer.get("explicit") and observation.root):
            if root:
                root.mkdir(exist_ok=True)
                (root / "db").write_text("x")
        observation.process.returncode, observation.at, observation.there = answer.get("status", 0), time.monotonic() + answer.get("lasts", 0), False
        observation.done.set()


class HandoffRecordTests(StandIns):
    """The observer beside commands that end, and bundles that change places,
    between any two of its looks. What was seen once has to be in the verdict,
    and a thing that one process showed says nothing of another one."""
    OBSERVER = "Handoff"

    def scripted(self, **options):
        observer = self.lifecycle(watch=False)
        for target in (observer.bundle, observer.following):
            observer.make_bundle(target)
        (observer.account / ".agentdeck").mkdir()
        observer.ownership.parent.mkdir(parents=True)
        observer.ownership.touch()
        observer.marker, observer.args.timeout, observer.scans_over, observer.workers_since = "the-first-session", 0.02, lambda: None, lambda _at: [7]
        return observer, Scripted(self, observer, **options)

    def assert_records_stay(self, account, runs, names):
        """Every record is what it was when it was given, in the order of their
        moments, and those of a process are of the one that was there. `names`
        has {record: which of the runs it is about}."""
        moments = []
        for case, name, text in account.records:
            self.assertEqual(json.dumps(case[name]), text, name)
            for index, each in enumerate(case[name] if isinstance(case[name], tuple) else [case[name]]):
                if isinstance(each, dict):
                    self.assertIsInstance(each, HARNESS["Seen"], name)
                    moments += [each["at_ms"]] if "at_ms" in each else []
                    if "pid" in each:
                        run = runs[names[name][index] if isinstance(names[name], tuple) else names[name]]
                        self.assertEqual((each["pid"], each["image"]), (run.process.pid, run.image), name)
        self.assertEqual(moments, sorted(moments))
        account.records.clear()
        account.looks.clear()

    def test_a_paused_command_that_ends_between_any_two_looks(self):
        gave_up = {"status": 1, "code": "state_ownership_refused", "reason": "real_root_unresolved"}
        endings = ("started", "before take_away", "after take_away", None)
        situation = {}
        observer, account = self.scripted(lock=lambda running: situation["lock"] if running else situation["before"])
        count, points = 0, {point: lookup for point, lookup in HARNESS["CLI_POINTS"].items() if lookup}
        for how, (point, lookup), ends, lock, before, answer in itertools.product(
                HARNESS["REPLACEMENTS"], points.items(), endings, ("free", "held", None), ("free", "held"), (gave_up, {"isolated": True}, {"installed": True})):
            first, count = len(account.runs), count + 1
            situation.update(lock=lock, before=before)
            account.answers = iter([answer])
            account.then = {} if ends is None else {ends: [lambda: account.end(account.runs[first])]}
            case = observer.command(how, point)
            # Its own account of the one look at its lock.
            seen = account.looks[1]
            there, due = ends != "started", lookup == 5
            self.assertEqual((seen["paused"], seen["pid"] is not None), (there, there))
            facts = {"ownership_lock_held_before_the_start", "ownership_lock_held_after_the_end"} if before == "held" else set()
            if there and due and seen["lock"] == "free":
                facts.add("no_ownership_lock_while_it_used_the_state")
            if there and not due and seen["lock"] == "held" and before == "free":
                facts.add("ownership_lock_held_before_it_was_due")
            gone = {"came_out_as:refused:real_root_unresolved"} if answer is gave_up else set()
            if answer == {"isolated": True} and (how == "exchange" or there and lookup > 1 or point.startswith("explicit")):
                gone = {"came_out_as:default_isolated", "default_isolated_state_changed"}
            failures, missing = HARNESS["judge_cli"](case)
            with self.subTest(how=how, point=point, ends=ends, lock=lock, before=before, answer=answer):
                self.assertLessEqual(facts | gone, set(failures))
                self.assertEqual({each for each in failures if "ownership_lock" in each}, facts)
                self.assertEqual("not_known_where_the_command_stood" in missing, ends is not None)
                self.assertFalse([each for each in missing if "bundle" in each])
                own, then = account.runs[first:]
                self.assert_records_stay(account, (own, then), {"lock_look": 0, "release_look": 0, "answer": 0, "next_command": 1})
        self.assertEqual(count, 2 * 6 * 4 * 3 * 2 * 3)

    def test_a_watch_that_ends_between_any_two_looks(self):
        situation = {"looks": iter(())}
        observer, account = self.scripted(lock=lambda running: next(situation["looks"]) if running else "free")
        event, count = {"type": "scan_completed", "domain": "session", "skipped": False, "reason": ""}, 0
        refused = {"status": 1, "code": "state_ownership_refused", "reason": "executable_unresolved"}
        for how, ends, tells, locks, answer in itertools.product(
                HARNESS["REPLACEMENTS"], ("started", "before take_away", "after take_away", "a change later", None), (True, False),
                itertools.product(("free", "held"), repeat=2), (refused, {"status": -9}, {"status": -15}, {})):
            first, count, changes = len(account.runs), count + 1, itertools.count()
            situation["looks"] = iter(locks)
            own, add, added = (lambda: account.runs[first]), observer.add_session, []

            def add_session(home):
                # The first one is there before it starts. It reads each of
                # the others at once, and may end beside the last one.
                result, change = add(home), next(changes)
                added.append(result)
                if change and tells:
                    account.tell(own(), event)
                if change == 2 and ends == "a change later":
                    account.end(own())
                return result
            account.answers = iter([answer])
            account.then = {"started": ([lambda: account.tell(own(), event)] if tells else []) + ([lambda: account.end(own())] if ends == "started" else [])}
            if ends and "take_away" in ends:
                account.then[ends] = [lambda: account.end(own())]
            observer.add_session = add_session
            case = observer.command(how, "between_rounds")
            observer.add_session = add
            looks = [each for each in account.looks if each["pid"] == own().process.pid]
            # Each look, and whether it was known by then to use the state: it
            # had told of a scan, or had been seen with a lock of its own.
            facts, known = set(), False
            for when, each in zip(("before", "after"), looks):
                known = known or each["told"]
                if known and each["lock"] == "free":
                    facts.add(f"no_ownership_lock_{when}_the_replacement")
                known = known or each["lock"] == "held"
            failures, missing = HARNESS["judge_cli"](case)
            # It tells of each change at once or not at all, so a wait for
            # that is too long exactly while it is there and says nothing.
            there = {None: ("before", "beside", "after"), "a change later": ("before", "beside"), "started": ()}.get(ends, ("before",))
            late = {f"no_completed_scan_in_time_{when}_the_replacement" for when in there if not tells and (how == "exchange" or when == "before")}
            if how == "move" and tells and ends in (None, "a change later"):
                late.add("went_on_without_its_path")
            with self.subTest(how=how, ends=ends, tells=tells, locks=locks, answer=answer):
                self.assertEqual({each for each in failures if "in_time" in each or "went_on" in each}, late)
                self.assertEqual({each for each in failures if "ownership_lock" in each}, facts)
                self.assertEqual("ended_before_the_replacement" in failures, ends == "started")
                # By itself is one thing, and when it was asked is another.
                asked = not ends or how == "move" and ends == "a change later"
                self.assertEqual(case["asked"]["alive"], asked)
                outcome = {1: "refused:executable_unresolved", -9: "error:-9", -15: "error:-15" if tells or not asked else None, 0: None if asked else "ended_on_its_own"}[answer.get("status", 0)]
                if outcome and not (outcome.startswith("refused") and how == "move"):
                    self.assertIn("came_out_as:" + outcome, failures)
                if answer is refused and how == "move" and not asked:
                    self.assertIn("it_may_have_refused_before_the_replacement", missing)
                self.assertFalse([each for each in missing if "bundle" in each])
                own_records = dict.fromkeys(("watch_before", "watch_beside", "watch_through", "watch_after", "watch_end", "asked", "answer"), 0)
                self.assert_records_stay(account, account.runs[first:], {**own_records, "next_command": 1})
        self.assertEqual(count, 2 * 5 * 2 * 4 * 4)

    def test_what_a_watch_tells_beside_a_look_is_told_apart(self):
        """After the look at it and before the replacement: that is not of the
        round that comes next, and it may leave something outstanding."""
        observer, account = self.scripted()
        done = {"type": "scan_completed", "domain": "session", "skipped": False, "reason": ""}
        for event, expected in (({**done, "type": "scan_pending", "reason": "source_unreadable"}, "an_earlier_change_was_outstanding"),
                                (done, "the_round_beside_the_replacement_is_not_known_to_be_over")):
            first = len(account.runs)
            account.then = {"started": [lambda: account.tell(account.runs[first], done)], "before take_away": [lambda event=event: account.tell(account.runs[first], event)]}
            case = observer.command("exchange", "between_rounds")
            with self.subTest(expected=expected):
                self.assertEqual([len(case[name]["events"]) for name in ("watch_before", "watch_beside", "watch_through", "answer")], [1, 1, 0, 0])
                self.assertEqual([each for each in HARNESS["judge_cli"](case)[1] if "change" in each or "round" in each], [expected])

    def test_two_scans_whoever_tries_again(self):
        """The old one ends between any two looks, and the bundles may have
        changed places again when a busy one is tried once more."""
        situation = {}
        observer, account = self.scripted(lock=lambda running: situation["lock"] if running else "free")
        busy, failed, done, count = {"status": 1, "code": "state_busy"}, {"status": 1, "code": "runtime_error"}, {}, 0
        for how, ends, lock, old, new, again, back, lasts in itertools.product(
                HARNESS["REPLACEMENTS"], ("started", "before take_away", "after take_away", None), ("free", "held"), (busy, failed, done), (busy, failed, done),
                (busy, failed, done), (False, True), (0, 1)):
            tries = [old, new].count(busy)
            if not tries and (again is not done or back):
                continue
            first, count = len(account.runs), count + 1
            situation["lock"] = lock
            account.answers = iter([old, {**new, "lasts": lasts}, *[again] * tries])
            account.then = {} if ends is None else {ends: [lambda: account.end(account.runs[first])]}
            over = itertools.count()
            observer.scans_over = lambda: next(over) and back and observer.exchange(observer.bundle, observer.following)
            writers = observer.two_writers(how)
            runs = account.runs[first:]
            self.assertEqual(len(runs), 2 + tries)
            failures, missing = HARNESS["judge_both_writers"](writers)
            facts, open_ = {"no_ownership_lock_while_it_used_the_state"} if ends != "started" and lock == "free" else set(), set()
            for name, image in (("old", runs[0].image), ("new", runs[1].image)):
                said = [each.answer.get("code") for each in runs if each.image == image]
                if said == ["state_busy"]:
                    open_.add(f"{name}:was_busy_and_this_bundle_did_not_try_again")
                elif said[-1]:
                    facts.add(f"{name}:{said[-1]}")
                elif "runtime_error" in said:
                    facts.add(f"{name}:failed_before_success")
            if ends:
                open_.add("old_scan_not_known_to_have_been_held")
            if ends or not lasts:
                open_.add("not_known_to_run_at_the_same_time")
            with self.subTest(how=how, ends=ends, lock=lock, old=old, new=new, again=again, back=back, lasts=lasts):
                self.assertNotEqual(runs[0].image, runs[1].image)
                self.assertEqual({each.image for each in runs[2:]}, {runs[0].image if back else runs[1].image} if tries else set())
                self.assertEqual((set(failures), set(missing)), (facts, open_))
                self.assert_records_stay(account, runs, {"lock_look": 0, "release_look": 0, "scans": (0, 1), "retries": (2, 3)})
        self.assertEqual(count, 2 * 4 * 2 * 2 * (5 * 3 * 2 + 4))

    # What each outcome that H4 allows looks like, as an answer.
    RIGHT = {"installed": {"installed": True}, "default_isolated": {"isolated": True}, "explicit": {"explicit": True}, "stopped": {},
             **{each: {"status": 1, "code": "state_ownership_refused", "reason": each.split(":")[1]} for each in (UNRESOLVED, NO_RECEIPT)}}
    # Every wait of a command that the time may decide: for a pause, each scan
    # of a watch, and its end after a move. {part: (number, what is said then)}
    WAITS = {how: {**{point: ((1, "neither_paused_nor_ended_in_time"),) for point, lookup in HARNESS["CLI_POINTS"].items() if lookup},
                   "writers": ((1, "neither_paused_nor_ended_in_time"),),
                   "between_rounds": ((1, "no_completed_scan_in_time_before_the_replacement"), *later)}
             for how, later in (("move", ((2, "went_on_without_its_path"),)),
                                ("exchange", tuple((number, f"no_completed_scan_in_time_{when}_the_replacement") for number, when in ((2, "beside"), (3, "after")))))}

    def verdict_of(self, how, part, seen):
        """Of the whole run, in which everything else was as it should be."""
        phases = handoff_run()
        phase = phases[5 + HARNESS["REPLACEMENTS"].index(how)]
        if part == "writers":
            phase["writers"] = seen
        else:
            phase["cases"][part] = seen
        return HARNESS["judge_handoff"](phases)

    def play(self, observer, account, how, part, number=None, ends=False):
        """A command that does all it should. Only what the wait of this number
        is for does not come before that wait is decided by the time, and then
        it comes, or the command ends, before anybody can look again."""
        done, first, changes = {"type": "scan_completed", "domain": "session", "skipped": False, "reason": ""}, len(account.runs), itertools.count()
        watch, add, came = part == "between_rounds", observer.add_session, []
        account.waits, account.pauses, account.then, account.decided = 0, number is None or watch, {}, {}

        def own():
            return account.runs[first]

        def tell():
            came.append(True)
            account.tell(own(), done)

        def too_late():
            # Nothing but the time can have decided it.
            self.assertEqual((own().there, own().paused, len(came)), (True, False, number - 1 if watch and how == "exchange" else 0 if number == 1 else 1))
            if ends or how == "move" and number == 2:
                account.end(own())
            else:
                tell() if watch else account.pause(own())

        def add_session(home):
            # It tells of each change at once: the first one is there before it starts.
            result, change = add(home), next(changes)
            if watch and change and number != change + 1:
                tell()
            return result
        if number is not None:
            account.decided = {number: [too_late]}
        if watch:
            account.then["started"] = [tell] if number != 1 else []
            if how == "move" and number != 2:
                # Its next look at the path comes after the observer's.
                account.then["wait 2"] = [lambda: account.end(own())]
        observer.add_session = add_session
        if part == "writers":
            account.answers = iter([{}, {"lasts": 1}])
            seen = observer.two_writers(how)
        else:
            account.answers = iter([self.RIGHT[sorted(expected_at(how, part))[0]]] * (how != "move" or part != "start"))
            seen = observer.command(how, part)
        observer.add_session = add
        self.assertEqual(account.decided, {}, "that wait was not decided")
        return seen

    def test_nothing_that_comes_after_its_time_was_up_takes_that_back(self):
        """HRS-T9-R6-F1, for every wait for a command. In the moment between
        the look that found its time up and the return from the wait, what was
        waited for comes, or the command ends. That came too late."""
        situation, count = {}, 0
        observer, account = self.scripted(lock=lambda running: "held" if running and situation["part"] in ("between_rounds", "writers", "within_recheck_under_lock") else "free")
        judges = {"writers": HARNESS["judge_both_writers"]}
        for how, parts in self.WAITS.items():
            for part, waits in parts.items():
                situation["part"] = part
                with self.subTest(how=how, part=part, late=None):
                    # All of it in time is fine.
                    seen = self.play(observer, account, how, part)
                    self.assertEqual(judges.get(part, HARNESS["judge_cli"])(seen), ([], []))
                    self.assertEqual(self.verdict_of(how, part, seen), {"verdict": "incomplete", "failures": [], "missing": list(HARNESS["ELSEWHERE"])})
                for (number, wrong), ends in itertools.product(waits, (False, True)):
                    count += 1
                    with self.subTest(how=how, part=part, late=number, ends=ends):
                        seen = self.play(observer, account, how, part, number, ends)
                        failures, missing = judges.get(part, HARNESS["judge_cli"])(seen)
                        self.assertIn(wrong, failures)
                        if not ends:
                            # That it was late is all that is wrong with it.
                            self.assertEqual(failures, [wrong])
                        if not ends and part != "between_rounds":
                            self.assertEqual(([seen["lock_look"][name] for name in ("stopped_by", "overdue", "paused", "alive")], missing), (["its_time_was_up", True, True, True], []))
                        result = self.verdict_of(how, part, seen)
                        self.assertEqual((result["verdict"], f"installed_cli:{how}:{part}:{wrong}" in result["failures"]), ("fail", True))
        self.assertEqual(count, 2 * (6 * 2 + 2 + 2 + 3))

    def test_an_end_just_after_its_time_was_up_is_no_end_in_time(self):
        """The same of every wait for the end of a command: the command beside
        the replacement, the next one, both scans, and one that tries again."""
        observer, account = self.scripted(lock=lambda running: "held" if running and account.part in ("between_rounds", "writers", "within_recheck_under_lock") else "free")
        late, busy = {"late": True}, {"status": 1, "code": "state_busy"}
        for how, part in itertools.product(HARNESS["REPLACEMENTS"], HARNESS["CLI_POINTS"]):
            right, account.part = self.RIGHT[sorted(expected_at(how, part))[0]] if (how, part) != ("move", "start") else None, part
            for which, answers, wrong in (("itself", [{**(right or {}), **late}], "came_out_as:did_not_end"),
                                          ("the next one", [right, {"installed": True, **late}], "next_command:did_not_end")):
                if right is None and which == "itself":
                    continue
                account.waits, account.answers, first = 0, iter([each for each in answers if each is not None]), len(account.runs)
                account.then = {"started": [lambda first=first: account.tell(account.runs[first], scan_event())]} if part == "between_rounds" else {}
                with self.subTest(how=how, part=part, late=which):
                    seen = observer.command(how, part)
                    self.assertIn(wrong, HARNESS["judge_cli"](seen)[0])
                    self.assertIn(f"installed_cli:{how}:{part}:{wrong}", self.verdict_of(how, part, seen)["failures"])
        account.part = "writers"
        for how, (answers, wrong) in itertools.product(HARNESS["REPLACEMENTS"], (
                ([late, {"lasts": 1}], "old:did_not_end"), ([{}, late], "new:did_not_end"), ([busy, {"lasts": 1}, late], "new:did_not_end"), ([{**busy, **late}, {"lasts": 1}], "old:did_not_end"))):
            account.waits, account.answers, account.then = 0, iter(answers), {}
            with self.subTest(how=how, answers=answers):
                seen = observer.two_writers(how)
                self.assertEqual(HARNESS["judge_both_writers"](seen)[0], [wrong])
                self.assertEqual(self.verdict_of(how, "writers", seen)["failures"], [f"installed_cli:{how}:writers:{wrong}"])

    def test_a_wait_is_decided_once(self):
        """By the look that stopped it. The time counts only when nothing else
        was there at that look."""
        observer, _ = self.scripted()
        for came, ended, time_up, expected in ((True, False, False, "it_came"), (True, True, True, "it_came"), (False, True, False, "it_ended"),
                                               (False, True, True, "it_ended"), (False, False, True, "its_time_was_up")):
            looks, observation = [], SimpleNamespace(done=SimpleNamespace(is_set=lambda ended=ended: looks.append("end") or ended))
            observer.args.timeout = 0 if time_up else self.PATIENCE
            with self.subTest(came=came, ended=ended, time_up=time_up):
                waited = observer.until(lambda came=came: looks.append("it") or came, observation)
                self.assertEqual((waited, looks), ({"stopped_by": expected, "overdue": expected == "its_time_was_up"}, ["it"] if came else ["it", "end"]))
                self.assertIsInstance(waited, HARNESS["Seen"])


class HandoffTests(StandIns):
    OBSERVER = "Handoff"

    def installation(self, *faults):
        observer = self.lifecycle(watch=False)
        observer.installed_call = ModelCLI(observer, *faults)
        observer.scans_over = lambda: None
        observer.workers_since = lambda _at: [1]
        observer.locks_of = observer.account / ".agentdeck"
        observer.set_up()
        return observer

    def verdicts(self, observer, points, how="move"):
        return {point: HARNESS["judge_cli"](observer.command(how, point)) for point in points}

    def test_every_command_beside_both_replacements(self):
        observer = self.installation()
        for how in HARNESS["REPLACEMENTS"]:
            images = [HARNESS["entry_id"](each / "Contents/Helpers/agentdeck") for each in (observer.bundle, observer.following)]
            with self.subTest(how=how):
                self.assertEqual(self.verdicts(observer, HARNESS["CLI_POINTS"], how), dict.fromkeys(HARNESS["CLI_POINTS"], ([], [])))
                writers = observer.two_writers(how)
                self.assertEqual(HARNESS["judge_both_writers"](writers), ([], []))
                # Eleven replacements: the other bundle is at the path now.
                self.assertEqual([HARNESS["entry_id"](each / "Contents/Helpers/agentdeck") for each in (observer.following, observer.bundle)], images)

    def test_a_command_that_does_otherwise_fails(self):
        refused, started = ("before_recheck", "within_recheck", "before_recheck_under_lock", "within_recheck_under_lock"), ("before_selection", "within_selection")
        for fault, points, wrong in (
                ("overlooks the missing path", (*started, *refused), "came_out_as:installed"),
                ("writes although it was refused", refused, "installed_state_changed"),
                ("ignores the explicit root", ("explicit_before_start", "explicit_started"), "came_out_as:unknown"),
                ("takes no lock", ("within_recheck_under_lock",), "no_ownership_lock_while_it_used_the_state"),
                ("takes its lock too early", ("within_selection", *refused[:3], "explicit_started"), "ownership_lock_held_before_it_was_due"),
                ("keeps its lock", ("within_recheck_under_lock",), "ownership_lock_held_after_the_end")):
            observer = self.installation(*([] if fault == "keeps its lock" else [fault]))
            if fault == "keeps its lock":
                observer.installed_call.faults = (fault,)
            for point in points:
                with self.subTest(fault=fault, point=point):
                    self.assertIn(wrong, HARNESS["judge_cli"](observer.command("move", point))[0])
            if fault == "keeps its lock":
                # Nothing runs now, and the lock is not free.
                observer.installed_call.faults = ()
                wrong = "ownership_lock_held_before_the_start"
                self.assertIn(wrong, HARNESS["judge_cli"](observer.command("move", "start"))[0])
                self.assertIn(wrong, HARNESS["judge_both_writers"](observer.two_writers("move"))[0])
                os.close(observer.installed_call.kept)
            self.doCleanups()
            self.setUp()

    def test_a_command_that_never_pauses_proves_nothing(self):
        observer = self.installation("never pauses")
        for how in HARNESS["REPLACEMENTS"]:
            for point in [point for point, lookup in HARNESS["CLI_POINTS"].items() if lookup]:
                with self.subTest(how=how, point=point):
                    self.assertEqual(HARNESS["judge_cli"](observer.command(how, point)), ([], ["not_known_where_the_command_stood"]))
            self.assertEqual(HARNESS["judge_both_writers"](observer.two_writers(how)),
                             ([], ["old_scan_not_known_to_have_been_held", "not_known_to_run_at_the_same_time"]))

    def test_a_wrong_root_is_a_failure_without_a_pause(self):
        for fault, wrong in (("ignores the explicit root", "installed"), ("takes the isolated root for the explicit one", "default_isolated")):
            observer = self.installation("never pauses", fault)
            for how in HARNESS["REPLACEMENTS"]:
                case = observer.command(how, "explicit_started")
                with self.subTest(fault=fault, how=how):
                    self.assertEqual([name for name, touched in HARNESS["evidence_about"](case)["touched"].items() if touched], [wrong])
                    failures, missing = HARNESS["judge_cli"](case)
                    self.assertIn(f"{wrong}_state_changed", failures)
                    self.assertEqual(missing, ["not_known_where_the_command_stood"])
            self.doCleanups()
            self.setUp()

    def test_how_a_watch_goes_on_after_an_exchange(self):
        for fault, expected in (("fails after its scan", (["came_out_as:error:runtime_error"], [])),
                                ("fails when it is stopped", (["came_out_as:error:runtime_error"], [])),
                                ("never completes another scan", ([f"no_completed_scan_in_time_{when}_the_replacement" for when in ("beside", "after")],
                                                                  ["the_round_beside_the_replacement_is_not_known_to_be_over"]))):
            observer = self.installation(fault)
            # Nothing else is waited for.
            observer.args.timeout = 1
            case = observer.command("exchange", "between_rounds")
            with self.subTest(fault=fault):
                self.assertEqual(HARNESS["judge_cli"](case), expected)
            self.doCleanups()
            self.setUp()

    def watched(self, how, *faults, timeout=None):
        """What is said of a watch with these faults, and what was seen of it.
        With a timeout that is the time of the waits that are to be too short:
        for its first scan, and after a move for its end."""
        observer, waits = self.installation(*faults), itertools.count()
        until = observer.until

        def briefly(*arguments):
            with patch.object(observer.args, "timeout", timeout if how == "move" or not next(waits) else self.PATIENCE):
                return until(*arguments)
        if timeout:
            observer.until = briefly
        case = observer.command(how, "between_rounds")
        self.doCleanups()
        self.setUp()
        return HARNESS["judge_cli"](case), case

    def test_a_watch_in_its_first_round_is_not_between_two(self):
        """It is refused as it should be, and holds its lock, and still nothing
        tells that it was between two rounds. That its first scan took longer
        than it may is a failure of its own."""
        unsure, late = "not_known_where_the_command_stood", "no_completed_scan_in_time_before_the_replacement"
        verdict, case = self.watched("move", "is in round 0 when its bundle goes", timeout=0.25)
        self.assertEqual((case["watch_before"]["events"], case["watch_before"]["lock"], case["outcome"]), ((), "held", UNRESOLVED))
        self.assertEqual(verdict, ([late], [unsure]))
        verdict, _ = self.watched("exchange", "is in round 0 when its bundle goes", timeout=0.25)
        self.assertEqual(verdict, ([late], [unsure, "an_earlier_change_was_outstanding"]))
        # What is proven beside that stays a failure.
        verdict, _ = self.watched("move", "is in round 0 when its bundle goes", "overlooks the missing path", "fails when it is stopped", timeout=0.25)
        self.assertEqual(verdict, (["came_out_as:error:runtime_error", late], [unsure]))
        verdict, _ = self.watched("exchange", "is in round 0 when its bundle goes", "fails when it is stopped", timeout=0.25)
        self.assertEqual(verdict, (["came_out_as:error:runtime_error", late], [unsure, "an_earlier_change_was_outstanding"]))

    def test_a_watch_that_has_not_begun_proves_nothing(self):
        late = "no_completed_scan_in_time_before_the_replacement"
        # Without its bundle it chooses the isolated root, and that is right.
        verdict, case = self.watched("move", "has not begun when its bundle goes", timeout=0.25)
        self.assertEqual((case["watch_before"]["lock"], HARNESS["evidence_about"](case)["touched"]["default_isolated"], case["outcome"]), ("free", True, "stopped"))
        self.assertEqual(verdict, ([late], ["not_known_where_the_command_stood"]))
        # Nor does the signal, as long as it has said nothing.
        verdict, case = self.watched("move", "has not begun when its bundle goes", "does not listen to the signal", timeout=0.25)
        self.assertEqual((case["answer"]["status"], case["answer"]["told"]), (-15, False))
        self.assertEqual(verdict, ([late], ["not_known_where_the_command_stood", "asked_to_end_before_it_listened"]))

    def test_a_watch_that_told_of_a_scan_is_not_excused_from_the_signal(self):
        """HRS-T9-R3-F1. Its first round was over only after the replacement,
        and the signal ended it: where it stood is open, how it ended is not."""
        unsure, wrong = "not_known_where_the_command_stood", ["came_out_as:error:-15", "no_completed_scan_in_time_before_the_replacement"]
        first, deaf = "is in round 0 when its bundle goes", ("overlooks the missing path", "does not listen to the signal")
        verdict, case = self.watched("move", first, *deaf, timeout=0.25)
        self.assertEqual([case["watch_before"][name] for name in ("events", "told", "lock")] + [case["asked"]["alive"]], [(), False, "held", True])
        self.assertEqual(verdict, (wrong, [unsure]))
        verdict, _ = self.watched("exchange", first, *deaf, timeout=0.25)
        self.assertEqual(verdict, (wrong, [unsure, "an_earlier_change_was_outstanding"]))
        # A scan of any domain counts, here one from before the replacement.
        verdict, case = self.watched("move", "tells of another domain first", first, *deaf, timeout=0.25)
        self.assertEqual((case["watch_before"]["events"], case["watch_before"]["told"]), ((), True))
        self.assertEqual(verdict, (wrong, [unsure]))

    def test_an_old_scan_without_its_lock_fails_whenever_the_new_one_ends(self):
        """HRS-T9-R3-F2. The new one is over before the old one goes on: that
        they ran together is open, that the old one had no lock is not."""
        for quick in (False, True):
            observer = self.installation("takes no lock")
            call, pauses = observer.installed_call, []

            def waiting(*arguments, **options):
                label, observation = call(*arguments, **options)
                if options.get("pause"):
                    pauses.append(options["pause"][1])
                elif quick and pauses and not (pauses[0] / "release").exists():
                    self.assertTrue(observation.done.wait(self.PATIENCE))
                return label, observation
            observer.installed_call = waiting
            for how in HARNESS["REPLACEMENTS"]:
                pauses.clear()
                writers = observer.two_writers(how)
                with self.subTest(quick=quick, how=how):
                    self.assertEqual([writers["lock_look"][name] for name in ("paused", "alive", "lock")], [True, True, "free"])
                    self.assertEqual([writers["release_look"][name] for name in ("paused", "alive")], [True, True])
                    self.assertEqual(HARNESS["judge_both_writers"](writers), (
                        ["no_ownership_lock_while_it_used_the_state"], ["not_known_to_run_at_the_same_time"] if quick else []))
            self.doCleanups()
            self.setUp()

    def test_a_watch_that_ends_beside_the_replacement(self):
        """Between the look that found it running and the replacement: every
        end of it is a failure or leaves the order open, and none is fine."""
        for how, ending, expected in (
                ("move", "refused", ([], ["it_may_have_refused_before_the_replacement"])),
                ("exchange", "refused", (["came_out_as:" + UNRESOLVED], ["the_round_beside_the_replacement_is_not_known_to_be_over", "it_may_have_refused_before_the_replacement"])),
                ("move", 0, (["came_out_as:ended_on_its_own"], [])), ("move", -9, (["came_out_as:error:-9"], [])),
                ("exchange", 0, (["came_out_as:ended_on_its_own"], ["the_round_beside_the_replacement_is_not_known_to_be_over"]))):
            observer = self.installation()
            observer.args.timeout = 1
            call, take_away, watches = observer.installed_call, observer.take_away, []

            def noted(*arguments, **options):
                label, observation = call(*arguments, **options)
                if "watch" in arguments:
                    watches.append((label, observation))
                return label, observation

            def ending_first(how):
                # Its own end comes first. The model runs on and is not asked.
                (label, observation), = watches
                observation.asked.set()
                self.assertTrue(observation.done.wait(self.PATIENCE))
                observation.process.returncode = 1 if ending == "refused" else ending
                if ending == "refused":
                    (observer.work / (label + ".err")).write_text(json.dumps({"error": {"code": "state_ownership_refused", "details": {
                        "resource": "state_root", "reason": "executable_unresolved"}}}) + "\n")
                take_away(how)
            observer.installed_call, observer.take_away = noted, ending_first
            case = observer.command(how, "between_rounds")
            with self.subTest(how=how, ending=ending):
                self.assertEqual((case["watch_before"]["alive"], case["asked"]["alive"]), (True, False))
                failures, missing = HARNESS["judge_cli"](case)
                self.assertEqual((failures, sorted(missing)), (expected[0], sorted(expected[1])))
            self.doCleanups()
            self.setUp()

    def test_only_a_round_after_the_exchange_meets_the_new_bundle(self):
        refused = (["came_out_as:refused:receipt_other_executable"], ["no_completed_scan_after_the_replacement"])
        # It looked at the old bundle, and reads the next session all the same.
        verdict, case = self.watched("exchange", "is in round 1 when its bundle goes", "knows only the old bundle")
        self.assertEqual(case["watch_through"]["events"], (scan_event(),))
        self.assertEqual(verdict, refused)
        verdict, _ = self.watched("exchange", "is in round 1 when its bundle goes")
        self.assertEqual(verdict, ([], []))

    def test_a_watch_that_overlooks_the_missing_path_fails(self):
        verdict, case = self.watched("move", "overlooks the missing path", timeout=0.25)
        self.assertTrue(case["asked"]["alive"])
        self.assertEqual(verdict, (["came_out_as:stopped", "went_on_without_its_path"], []))

    def test_a_pause_that_may_have_been_over_proves_nothing(self):
        observer = self.installation()
        for fields, missing, apart in (({}, [], []), ({"PAUSE_MS": 0}, ["not_known_where_the_command_stood"],
                                                      ["old_scan_not_known_to_have_been_held", "not_known_to_run_at_the_same_time"])):
            with patch.dict(HARNESS, fields):
                self.assertEqual(HARNESS["judge_cli"](observer.command("exchange", "before_recheck")), ([], missing))
                self.assertEqual(HARNESS["judge_both_writers"](observer.two_writers("exchange")), ([], apart))

    def test_what_is_seen_of_a_pause_is_seen_each_by_itself(self):
        """And at each of the two moments: the second look says what is so
        then, and the first one stays."""
        observer = self.installation()
        for paused, ended, then_paused, then_ended in itertools.product((False, True), repeat=4):
            if not (paused or ended) or paused > then_paused or ended > then_ended:
                continue
            observer.cases += 1
            (lookup, place), reached, release = observer.hold(3)
            observation = SimpleNamespace(done=threading.Event(), began=time.monotonic(), image=OLD, process=SimpleNamespace(pid=7))

            def come_to(has_paused, has_ended):
                if has_paused:
                    (place / "reached").touch()
                if has_ended:
                    observation.done.set()
            with self.subTest(paused=paused, ended=ended, then_paused=then_paused, then_ended=then_ended):
                come_to(paused, ended)
                first = reached(observation)
                come_to(then_paused, then_ended)
                second = release(observation)
                self.assertEqual((lookup, first["paused"], first["alive"], first["lock"]), (3, paused, not ended, "free"))
                self.assertEqual((second["paused"], second["alive"], (place / "release").exists()), (then_paused, not then_ended, True))
                for each in (first, second):
                    self.assertEqual((each["pid"], each["image"]), (7, OLD))
                self.assertLessEqual(first["at_ms"], second["at_ms"])

    def given_up(self, how, point, *faults):
        """A command that stops waiting by itself, after its lock was looked at
        and before it is let go."""
        observer = self.installation("gives up its pause when its bundle goes", *faults)
        call, take_away, calls = observer.installed_call, observer.take_away, []
        observer.installed_call = lambda *arguments, **options: calls.append(call(*arguments, **options)) or calls[-1]

        def until_it_ended(how):
            take_away(how)
            self.assertTrue(calls[-1][1].done.wait(self.PATIENCE))
        observer.take_away = until_it_ended
        case = observer.command(how, point)
        self.doCleanups()
        self.setUp()
        self.assertEqual([[case[look][name] for name in ("paused", "alive")] for look in ("lock_look", "release_look")], [[True, True], [True, False]])
        return HARNESS["judge_cli"](case)

    def test_what_was_seen_of_the_lock_outlives_the_command(self):
        """HRS-T9-R4-F1. It was there when its lock was looked at and was gone
        when it was to be let go. Where it stood is open then. What was proven
        before is not: no lock where it is due, one that comes too early, and
        that it had chosen the installed state."""
        unsure, gave_up = ["not_known_where_the_command_stood"], "came_out_as:refused:real_root_unresolved"
        for how in HARNESS["REPLACEMENTS"]:
            for point, faults, wrong in (("within_recheck_under_lock", ["takes no lock"], [gave_up, "no_ownership_lock_while_it_used_the_state"]),
                                         ("before_recheck", ["takes its lock too early"], [gave_up, "ownership_lock_held_before_it_was_due"]),
                                         ("explicit_started", ["takes its lock too early"], [gave_up, "ownership_lock_held_before_it_was_due"]),
                                         ("before_recheck", ["uses the isolated root then"], ["came_out_as:default_isolated", "default_isolated_state_changed"]),
                                         # Nothing else is wrong with this one.
                                         ("within_recheck_under_lock", [], [gave_up])):
                with self.subTest(how=how, point=point, faults=faults):
                    self.assertEqual(self.given_up(how, point, *faults), (wrong, unsure))
        # Before its first choice nothing shows that it had made one.
        self.assertEqual(self.given_up("move", "within_selection", "uses the isolated root then"), ([], unsure))

    def test_a_busy_scan_is_not_made_good_by_the_other_bundle(self):
        """HRS-T9-R4-F2. The old scan was busy, and whoever tries again is made
        of the bundle that is at the path by then."""
        for back in (False, True):
            observer = self.installation("is busy when it was held")
            for how in HARNESS["REPLACEMENTS"]:
                observer.scans_over = lambda: None
                old, new = (HARNESS["entry_id"](each / "Contents/Helpers/agentdeck") for each in (observer.bundle, observer.following))
                if back:
                    # The old one is at the path again when it is tried.
                    rounds = itertools.count()
                    observer.scans_over = lambda: next(rounds) and observer.exchange(observer.bundle, observer.following)
                writers = observer.two_writers(how)
                with self.subTest(how=how, back=back):
                    self.assertEqual([(each["image"], each["code"]) for each in (*writers["scans"], *writers["retries"])],
                                     [(old, "state_busy"), (new, None), (old if back else new, None)])
                    self.assertEqual(HARNESS["judge_both_writers"](writers), ([], [] if back else ["old:was_busy_and_this_bundle_did_not_try_again"]))
            self.doCleanups()
            self.setUp()

    def test_a_command_that_does_not_end_is_still_judged(self):
        """It is ended, and what was seen of it until then is not lost."""
        observer = self.installation("takes no lock")
        call, end, ended = observer.installed_call, observer.end, []

        def deaf(*arguments, **options):
            label, observation = call(*arguments, **options)
            if "watch" in arguments:
                observation.stop, observation.send_signal = observation.send_signal, lambda _value: None
            return label, observation

        def last(observations):
            ended.extend(observations)
            for each in observations:
                each.stop(signal.SIGKILL)
                self.assertTrue(each.done.wait(self.PATIENCE))
        observer.installed_call, observer.end, observer.args.timeout = deaf, last, 1
        case = observer.command("exchange", "between_rounds")
        observer.end = end
        self.assertEqual(len(ended), 1)
        self.assertEqual(HARNESS["judge_cli"](case), (
            ["came_out_as:did_not_end", "no_ownership_lock_before_the_replacement", "no_ownership_lock_after_the_replacement"], []))

    def cli_part(self, *faults, late=(), back=False, marked=False):
        """(exit code, failures, what is missing beside all of the App's side,
        how many commands were started) of a whole run with two places."""
        observer, output, rounds = self.lifecycle(watch=False), io.StringIO(), itertools.count()
        observer.workers_since, model, until = lambda _at: [1], ModelCLI(observer, *faults), observer.until
        if "hangs before its pause" in faults:
            wait_until = observer.wait_until

            def soon_over(paused, observation):
                def waiting(test, *rest):
                    def looked():
                        stops = test()
                        if stops and marked:
                            # Decided, and only now there is the mark of its pause.
                            self.assertEqual((paused(), observation.done.is_set()), (False, False))
                            paused.__self__.touch()
                        return stops
                    return wait_until(looked, *rest)
                with patch.object(observer.args, "timeout", 0.05), patch.object(observer, "wait_until", waiting):
                    return until(paused, observation)
            observer.until = soon_over
        observer.installed_call, model.late = model, late
        # Once after the set-up, and before, after and long after each pair of
        # scans. Right after them the old bundle may come to the path again.
        observer.scans_over = lambda: next(rounds) % 3 == 2 and back and observer.exchange(observer.bundle, observer.following)
        observer.launch = observer.leave = observer.upgrade = lambda *_: None
        points = {name: HARNESS["CLI_POINTS"][name] for name in ("start", "within_recheck_under_lock")}
        with patch.dict(HARNESS, CLI_POINTS=points, ORPHAN_READER_MS=300, QUIET_MS=300), redirect_stdout(output):
            status = observer.run()
        result = json.loads(output.getvalue().splitlines()[-1])
        self.assertEqual(result["verdict"], "fail" if status == 1 else "incomplete")
        # And it is cleaned up as after any other run.
        self.finish(observer)
        self.assertEqual(list((self.work / "i").iterdir()), [])
        self.doCleanups()
        self.setUp()
        app = {*HARNESS["ELSEWHERE"], "quit:1", "quit:2", "quit:3", "upgraded:move", "upgraded:exchange"}
        self.assertLessEqual(app, {*result["missing"]})
        return status, result["failures"], [each for each in result["missing"] if each not in app], observer.calls

    def test_what_goes_over_its_time_fails_the_run_whatever_comes_of_it(self):
        """HRS-T9-R5-F1. It was still there when its time was up, and came to a
        proper end by itself before it was told to. The commands of a run are
        1 to 3 for the set-up, then for a move and for an exchange: one that
        starts, the next one, one that is held, the next one, and two scans."""
        move, exchange = ("installed_cli:%s:" % how for how in HARNESS["REPLACEMENTS"])
        nothing_measured = ["installed_cli:move", "installed_cli:exchange"]
        self.assertEqual(self.cli_part(), (3, [], [], 15))
        for late, failures, missing, calls in (
                ((1,), ["set_up:register:did_not_end"], nothing_measured, 1), ((2,), ["set_up:scan:did_not_end"], nothing_measured, 2),
                ((3,), ["set_up:sessions:did_not_end"], nothing_measured, 3),
                ((5,), [move + "start:next_command:did_not_end"], [], 15),
                ((8,), [move + "writers:old:did_not_end"], [], 15), ((9,), [move + "writers:new:did_not_end"], [], 15),
                ((10, 13, 14, 15), [exchange + "start:came_out_as:did_not_end", exchange + "within_recheck_under_lock:next_command:did_not_end",
                                    exchange + "writers:old:did_not_end", exchange + "writers:new:did_not_end"], [], 15)):
            with self.subTest(late=late):
                self.assertEqual(self.cli_part(late=late), (1, failures, missing, calls))

    def test_a_busy_scan_over_its_time_is_not_made_good(self):
        """HRS-T9-R5-F1. By no other try, of this bundle or of the other one,
        and one that tries again has its time as well."""
        busy, failure, other = "is busy when it was held", "installed_cli:%s:writers:%s:did_not_end", "installed_cli:%s:writers:old:was_busy_and_this_bundle_did_not_try_again"
        # In a run with a third try of each pair: 8 to 10, and 15 to 17.
        for back, late, failures in ((False, (8, 15), [failure % (how, "old") for how in HARNESS["REPLACEMENTS"]]),
                                     (True, (8, 15), [failure % (how, "old") for how in HARNESS["REPLACEMENTS"]]),
                                     (False, (10,), [failure % ("move", "new")]), (True, (10,), [failure % ("move", "old")])):
            with self.subTest(back=back, late=late):
                self.assertEqual(self.cli_part(busy, late=late, back=back), (1, failures, [] if back else [other % how for how in HARNESS["REPLACEMENTS"]], 17))

    def test_one_that_neither_pauses_nor_ends_in_its_time_fails_the_run(self):
        """It goes on as it should once it is let go. That says where it stood
        as little as one that never pauses, and it took too long as well."""
        status, failures, missing, _ = self.cli_part("hangs before its pause")
        self.assertEqual((status, failures), (1, [f"installed_cli:{how}:{part}:neither_paused_nor_ended_in_time" for how in HARNESS["REPLACEMENTS"]
                                                  for part in ("within_recheck_under_lock", "writers")]))
        self.assertEqual(missing, [f"installed_cli:{how}:{each}" for how in HARNESS["REPLACEMENTS"] for each in (
            "within_recheck_under_lock:not_known_where_the_command_stood", "writers:old_scan_not_known_to_have_been_held", "writers:not_known_to_run_at_the_same_time")])

    def test_a_pause_just_after_its_time_was_up_fails_the_run(self):
        """HRS-T9-R6-F1, as it was found: a command and a scan, each beside a
        move and an exchange. The mark of the pause comes between the look that
        found the time up and the return from the wait. It is seen in the same
        record and proves where the command stood, and it was late all the same."""
        status, failures, missing, calls = self.cli_part("hangs before its pause", marked=True)
        self.assertEqual((status, failures, missing, calls), (1, [
            f"installed_cli:{how}:{part}:neither_paused_nor_ended_in_time" for how in HARNESS["REPLACEMENTS"] for part in ("within_recheck_under_lock", "writers")], [], 15))

    def test_a_process_that_has_ended_is_not_there(self):
        """Its end is noticed a moment later. Its lock is free by then."""
        observer = self.lifecycle(watch=False)
        child = subprocess.Popen(["/bin/sleep", "60"])
        self.addCleanup(child.wait)
        observation = SimpleNamespace(process=child, number=observer.kernel.identity(child.pid)[0], image=OLD, began=time.monotonic(), done=threading.Event())
        self.assertTrue(observer.look_at(observation)["alive"])
        # Another process under the same PID is not this one.
        self.assertFalse(observer.look_at(SimpleNamespace(**{**vars(observation), "number": observation.number + 1}))["alive"])
        child.kill()
        until = time.monotonic() + self.PATIENCE
        while observer.look_at(observation)["alive"]:
            self.assertLess(time.monotonic(), until)
        # Nobody has noticed, and nobody has waited for it.
        self.assertFalse(observation.done.is_set())
        self.assertTrue(self.exists(child.pid))

    def test_only_a_start_that_made_no_process_is_an_answer(self):
        observer = self.installation()
        call = observer.installed_call

        def broken(*_arguments, **_options):
            # Only this one: whatever comes after it works.
            observer.installed_call = call
            observer.started.append(SimpleNamespace(done=SimpleNamespace(is_set=lambda: True)))
            raise FileNotFoundError(2, "No such file or directory", "another")
        observer.installed_call = broken
        with self.assertRaises(FileNotFoundError):
            observer.command("move", "start")
        observer.started.pop()

    def test_the_two_scans_are_told_from_what_ran_before(self):
        # The worker of one that tries again is none of theirs, either.
        observer, order = self.installation("is busy when it was held"), []
        observer.scans_over = lambda: order.append("over")
        call, since = observer.installed_call, observer.workers_since
        observer.installed_call = lambda *arguments, **options: order.append("call") or call(*arguments, **options)
        observer.workers_since = lambda at: order.append("workers") or since(at)
        self.assertEqual(observer.two_writers("move")["lock_look"]["lock"], "held")
        self.assertEqual(order, ["over", "call", "call", "over", "workers", "call"])

    def test_a_watch_that_has_no_lock_fails(self):
        observer = self.installation("takes no lock")
        self.assertEqual(HARNESS["judge_cli"](observer.command("exchange", "between_rounds")),
                         (["no_ownership_lock_before_the_replacement", "no_ownership_lock_after_the_replacement"], []))

    def test_what_the_commands_leave_in_the_isolated_root_is_seen(self):
        observer = self.installation()
        call = observer.installed_call

        def leaving(*arguments, **options):
            (observer.account / ".agentdeck-dev").mkdir(exist_ok=True)
            return call(*arguments, **options)
        observer.installed_call = leaving
        case = observer.command("exchange", "within_recheck")
        self.assertTrue(case["next_isolated"]["isolated"])
        self.assertTrue(observer.two_writers("exchange")["isolated"]["isolated"])
        observer.installed_call = call
        self.assertFalse(observer.command("exchange", "within_recheck")["next_isolated"]["isolated"])

    def test_what_held_does_comes_before_the_first_instruction(self):
        observer = self.lifecycle(watch=False)
        tool, seen = self.native(self.work / "tool"), []

        def held():
            # Stopped, registered and proven, and it still runs without its path.
            process = observer.started[-1].process
            seen.append((observer.kernel.stopped(process.pid), observer.kernel.identity(process.pid)[0] in observer.numbers))
            tool.rename(self.work / "gone")
        observation = observer.start([str(tool), "0"], {}, "held", lambda: self.assertEqual(seen, []), held)
        self.assertEqual((observation.wait(self.PATIENCE), seen), (0, [(True, True)]))
        # Nothing is at the path any more, so nothing more starts from it.
        with self.assertRaises(FileNotFoundError):
            observer.start([str(tool), "0"], {}, "gone", lambda: self.fail("it was made"))

    def test_only_the_installation_of_the_run_is_started(self):
        observer = self.lifecycle(watch=False)
        observer.make_bundle(observer.bundle)
        observer.check_installed()
        other = self.root / "other"
        HARNESS["shutil"].copytree(observer.bundle, other)
        for change, back in ((lambda: observer.bundle.rename(self.root / "moved") and other.rename(observer.bundle),
                              lambda: observer.bundle.rename(other) and (self.root / "moved").rename(observer.bundle)),
                             (lambda: observer.account.rename(self.root / "moved") and observer.account.mkdir(mode=0o700),
                              lambda: observer.account.rmdir() or (self.root / "moved").rename(observer.account)),
                             (lambda: observer.installed.chmod(0o700) or observer.installed.write_text("#!/bin/sh\n"), lambda: None)):
            change()
            with self.subTest(change=change), self.assertRaisesRegex(HARNESS["Refusal"], "stand-in installation is not"):
                observer.installed_call("version")
            self.assertEqual(observer.started.pop().process.returncode, -signal.SIGKILL)
            back()

    def test_the_stand_in_is_given_its_own_account_and_no_other(self):
        observer = self.lifecycle(cli="/usr/bin/env\n", watch=False)
        observer.make_bundle(observer.bundle)
        with patch.dict(os.environ, {"AGENTDECK_STATE_DIR": "/nonexistent"}):
            label, observation = observer.installed_call("version", pause=(3, self.work))
        observation.wait(self.PATIENCE)
        env = dict(line.split("=", 1) for line in observer.output(label).decode().splitlines() if "=" in line)
        self.assertEqual({env.get(name) for name in ("HOME", "CFFIXED_USER_HOME", "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME")}, {str(self.work / "account")})
        self.assertEqual(env["AGENTDECK_ACCEPTANCE_ACCOUNT_PAUSE"], f"3:{self.work}")
        self.assertNotIn("AGENTDECK_STATE_DIR", env)

    def test_an_installation_that_does_not_work_is_no_evidence(self):
        for status, known, reason in ((1, True, "did not work: install"), (0, False, "does not use its own state")):
            observer = self.lifecycle(watch=False)
            observer.installed_call = lambda *_: (None, None)
            observer.answer = lambda *_: {"status": status, "code": None, "overdue": False, "installed_data": known}
            with self.subTest(reason=reason), self.assertRaisesRegex(HARNESS["Refusal"], reason):
                observer.set_up()
            self.doCleanups()
            self.setUp()

    def test_what_is_left_at_rest_is_seen(self):
        observer = self.lifecycle(watch=False)
        observer.scans_over = lambda: None

        def rest():
            record = {}
            observer.at_rest(record)
            return {name: value for name, value in record["at_rest"].items() if name != "at_ms"}
        nothing = {"locks": [], "descendants": [], "unsettled": [], "ownership_lock": None}
        self.assertEqual(rest(), nothing)
        # That the file is there says nothing: the kernel keeps this lock.
        maintenance, observer.ownership = observer.state / "scan-maintenance.lock", self.work / "ownership.lock"
        for path, name in ((maintenance, "locks"), (observer.ownership, "ownership_lock")):
            path.touch()
            with path.open() as holder:
                self.assertNotIn(rest()[name], (["scan-maintenance.lock"], "held"))
                fcntl.flock(holder, fcntl.LOCK_SH)
                self.assertIn(rest()[name], (["scan-maintenance.lock"], "held"))
        (observer.state / "scan.lock").write_text("v1:1:" + "0" * 32)
        # The cleanup of the observer ends it, too.
        child = subprocess.Popen(["/bin/sleep", "60"])
        self.addCleanup(child.wait)
        self.addCleanup(child.kill)
        observer.owned[observer.kernel.identity(child.pid)[0]] = child.pid
        with patch.object(observer, "strays", lambda _unsettled: [8]):
            self.assertEqual(rest(), {"locks": ["scan.lock"], "descendants": [child.pid], "unsettled": [8], "ownership_lock": "free"})

    def test_a_worker_of_a_moved_bundle_still_counts(self):
        observer = self.lifecycle(watch=False)
        for path, expected in ((observer.cli, True), (observer.helper, True), (observer.installed, True),
                               (observer.previous / "Contents/Helpers/agentdeck", True), (self.work / "x", False), ("/usr/bin/true", False)):
            self.assertEqual(observer.runs_helper(str(path)), expected, path)
        self.assertFalse(observer.runs_helper(None))

    def test_the_whole_run(self):
        observer = self.lifecycle(self.APP + self.LEAVES, 'sleep 0.3\necho "{}"\n', watch=False)
        observer.drain_log = lambda _began: ("", None)
        observer.installed_call = ModelCLI(observer)
        observer.workers_since = lambda _at: [1]
        # The kernel shows the interpreter in place of the script.
        path = observer.kernel.path
        observer.kernel.path = lambda pid: str(observer.executable) if observer.alive() and pid == observer.app_exit.process.pid else path(pid)
        ask, routes, roots = observer.ask_to_leave, [], []

        def ask_to_leave(route):
            routes.append(route)
            return ask("sigterm")
        rest = observer.at_rest

        def at_rest(record):
            rest(record)
            roots.append((record["phase"], observer.locks_of))
        observer.ask_to_leave, observer.at_rest = ask_to_leave, at_rest
        output = io.StringIO()
        with patch.dict(HARNESS, ORPHAN_READER_MS=300, QUIET_MS=300, LOG_ATTEMPTS=1), redirect_stdout(output):
            status = observer.run()
        *phases, result = [json.loads(line) for line in output.getvalue().splitlines()]
        self.assertEqual([each["phase"] for each in phases], ["quit", "upgraded", "quit", "upgraded", "quit", "set_up", "installed_cli", "installed_cli"])
        self.assertEqual([each["how"] for each in phases if "how" in each], ["move", "exchange"] * 2)
        self.assertEqual((status, result["mode"], result["failures"], result["missing"]), (3, "handoff", [], list(HARNESS["ELSEWHERE"])))
        # Sparkle's way, and the locks of the App's own state and then of the stand-in's.
        self.assertEqual(routes, ["terminate"] * 3)
        self.assertEqual(roots, [("quit", observer.state)] * 3 + [("installed_cli", observer.account / ".agentdeck")] * 2)
        self.finish(observer)
        self.assertEqual(list((self.work / "i").iterdir()), [])

    def finish(self, observer):
        with patch.dict(HARNESS, ORPHAN_READER_MS=200, STOP_SECONDS=2):
            observer.close()

    def test_the_entry_runs_this_mode(self):
        argv = ["--app", "/a", "--home", "/h", "--cli", "/c", "--app-sha256", "c" * 64, *LifecycleTests.ARGUMENTS]
        called = []
        with patch.dict(HARNESS, run_lifecycle=lambda args, _script, observer: called.append((args, observer)) or 3), patch.object(signal, "signal"), \
                patch.object(os, "umask"):
            self.assertEqual(HARNESS["main"](argv, SCRIPT, "handoff"), 3)
        (args, observer), = called
        self.assertIs(observer, HARNESS["Handoff"])
        self.assertFalse(hasattr(args, "real_sleep"))
        for refused in ([*argv, "--real-sleep"], [*argv, "--timeout", "1"]):
            with self.subTest(refused=refused[-2:]), patch("sys.stderr", io.StringIO()), self.assertRaises(SystemExit):
                HARNESS["parse_lifecycle"](refused, "handoff")
        result = subprocess.run(["/bin/bash", str(SCRIPT), "handoff", *argv], env=dict(os.environ, AGENTDECK_RESIDENT_PYTHON=sys.executable),
                                capture_output=True, text=True, timeout=20)
        self.assertEqual((result.returncode, json.loads(result.stdout)["reason"]), (1, "aborted"), result.stderr)


class ComparisonTests(unittest.TestCase):
    COMMIT = "a" * 40
    PUBLICATION = "9" * 32
    DAY = HARNESS["datetime"].now(HARNESS["timezone"].utc).date().isoformat()
    WINDOW = HARNESS["compare_day"](DAY)
    TOKENS = {"input_tokens": 17}
    BUILD = dict.fromkeys(HARNESS["COMPARE_BUILD_FIELDS"], "fixture")

    @classmethod
    def snapshot(cls, identifier=None, tokens=None):
        return {"header": {"publication_id": identifier or cls.PUBLICATION,
                           "freshness": "current", "session_prepared": True,
                           "generation": {"state_identity": "a" * 64, "core_epoch": 2, "session_epoch": 3},
                           "timezone": "UTC", "window_start": cls.WINDOW[0], "window_end": cls.WINDOW[1],
                           "usage_coverage": {"state": "complete", "sources": 1, "committed": 1},
                           "session_coverage": {"state": "complete"}},
                "payload": {"partial": False, "data": {"usage": {"available": True,
                                                                "tokens": cls.TOKENS if tokens is None else tokens}}}}

    @staticmethod
    def emit_event(kind, data):
        return json.dumps({"schema_version": 2, "command": "desktop.bootstrap", "type": kind, "data": data})

    @classmethod
    def terminal(cls, state="succeeded", identifier=PUBLICATION, **fields):
        return {"usage": {"state": "completed"}, "session": {"state": "completed"},
                "final_publication": {"state": state, "publication_id": identifier},
                "stages": {"worker_cpu_time_ms": 8}, **fields}

    @staticmethod
    def exit_at(status, at, ready=True):
        done = threading.Event()
        if ready:
            done.set()
        return SimpleNamespace(done=done, at=at, cpu_ns=3_000_000, error=None, wait=lambda _timeout: status)

    def run_round(self, lines, status=0, offset=0.03, clock=time.monotonic):
        row = HARNESS["compare_row"]()
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "stream"
            path.write_text("".join(line + "\n" for line in lines))
            started = clock()
            with patch.dict(HARNESS, time=SimpleNamespace(monotonic=clock)):
                final = HARNESS["comparison_round"](path, self.exit_at(status, started + offset),
                                                    started, 1, {"today_tokens": self.TOKENS},
                                                    self.WINDOW, "8" * 32, row)
        return final, row

    def test_stream_drains_bytes_written_between_read_and_observed_exit(self):
        complete = (self.emit_event("publication", self.snapshot()) + "\n"
                    + self.emit_event("terminal", self.terminal()) + "\n").encode()
        for initial in (b"", complete[:len(complete) // 3]):
            with self.subTest(initial_bytes=len(initial)), tempfile.TemporaryDirectory() as temp:
                path = Path(temp) / "bootstrap.ndjson"
                path.write_bytes(initial)
                started = time.monotonic()
                observer = self.exit_at(0, started + 0.01, ready=False)
                row = HARNESS["compare_row"]()

                class CompletingStream:
                    def __enter__(self):
                        self.reader = path.open("rb")
                        return self

                    def __exit__(self, *_errors):
                        self.reader.close()

                    def tell(self):
                        return self.reader.tell()

                    def seek(self, offset):
                        self.reader.seek(offset)

                    def readline(self, limit):
                        data = self.reader.readline(limit)
                        if not observer.done.is_set():
                            # The child completed the write after this read
                            # had already returned its empty or partial bytes.
                            with path.open("ab") as writer:
                                writer.write(complete[len(initial):])
                            observer.done.set()
                        return data

                final = HARNESS["comparison_round"](SimpleNamespace(open=lambda _: CompletingStream()),
                                                    observer, started, 1, {"today_tokens": self.TOKENS},
                                                    self.WINDOW, None, row)
                self.assertEqual(final, self.PUBLICATION)
                self.assertEqual(row["failures"], [])
                self.assertEqual(row["missing"], [])
                self.assertEqual(len(row["publications"]), 1)

    def test_expired_stream_wait_is_not_reopened_by_a_later_exit(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "bootstrap.ndjson"
            path.write_text(self.emit_event("publication", self.snapshot()) + "\n"
                            + self.emit_event("terminal", self.terminal()) + "\n")
            observer = self.exit_at(0, 100.5, ready=False)
            looks = itertools.chain((False,), itertools.repeat(True))
            observer.done = SimpleNamespace(is_set=lambda: next(looks), wait=lambda _: True)
            row = HARNESS["compare_row"]()
            with patch.dict(HARNESS, time=SimpleNamespace(monotonic=lambda: 101)):
                final = HARNESS["comparison_round"](path, observer, 100, 1,
                                                    {"today_tokens": self.TOKENS}, self.WINDOW, None, row)
        self.assertIsNone(final)
        self.assertEqual(row["failures"], ["bootstrap:deadline_exceeded"])
        self.assertEqual(row["publications"], [])

    def test_draining_a_real_partial_tail_records_truncation_without_losing_terminal(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "bootstrap.ndjson"
            path.write_text(self.emit_event("publication", self.snapshot()) + "\n"
                            + self.emit_event("terminal", self.terminal()) + "\n" + '{"type":')
            started = time.monotonic()
            row = HARNESS["compare_row"]()
            final = HARNESS["comparison_round"](path, self.exit_at(0, started), started, 1,
                                                {"today_tokens": self.TOKENS}, self.WINDOW, None, row)
        self.assertEqual(final, self.PUBLICATION)
        self.assertEqual(row["failures"], ["bootstrap:truncated_event"])
        self.assertEqual(row["missing"], [])

    def test_completed_usage_with_source_issues_is_still_a_failure(self):
        terminal = self.terminal()
        terminal["usage"]["source_issues"] = [{"code": "source_read_failed"}]
        final, row = self.run_round([self.emit_event("publication", self.snapshot()),
                                     self.emit_event("terminal", terminal)])
        self.assertEqual(final, self.PUBLICATION)
        self.assertEqual(row["failures"], ["bootstrap:usage_source_issues"])
        self.assertEqual(row["missing"], [])

    def test_stop_cannot_use_an_exit_observed_before_the_stop_request(self):
        reader = object.__new__(HARNESS["ComparisonReader"])
        reader.observer = self.exit_at(0, 99)
        reader.exchange = lambda _frame, *, reply: 110
        with patch.dict(HARNESS, time=SimpleNamespace(monotonic=lambda: 100)):
            with self.assertRaisesRegex(HARNESS["Refusal"], "resident_stop:already_exited"):
                reader.stop()

    def test_usage_only_cancel_rejects_an_exit_after_the_cancellation_deadline(self):
        with tempfile.TemporaryDirectory() as temp:
            home = Path(temp)
            log = home / "scan"
            log.write_text(self.emit_event("progress", {"stage": "checking"}) + "\n")
            clock = SimpleNamespace(now=100, cancelled=None)
            clock.monotonic = lambda: clock.now

            def sleep(seconds):
                clock.now += seconds

            def send(value):
                self.assertEqual(value, signal.SIGTERM)
                clock.cancelled = clock.now

            def late_exit(remaining):
                self.assertEqual(remaining, 2)
                observer.at = clock.cancelled + remaining + 0.25
                return -15

            clock.sleep = sleep
            observer = SimpleNamespace(done=threading.Event(), at=None, send_signal=send,
                                       wait=late_exit, method="fixture")
            tree = SimpleNamespace(exits={7: observer}, binary="fixture",
                                   kernel=SimpleNamespace(path=lambda _: "fixture"), check_sampler=lambda: None)

            def blocks(state, *, usage_only):
                self.assertEqual(state, home / ".agentdeck-dev")
                self.assertTrue(usage_only)
                return nullcontext()

            with patch.dict(HARNESS, time=clock, quiesce=lambda *_: None, sqlite_blockers=blocks,
                            lock_owner=lambda _: 7 if clock.cancelled is None else None):
                with self.assertRaisesRegex(HARNESS["Refusal"], "cancel:deadline_exceeded"):
                    HARNESS["cancel_under_contention"](
                        tree, lambda _: (SimpleNamespace(pid=7), log, clock.now),
                        home, SimpleNamespace(hold_ms=150, timeout=2),
                        state_name=".agentdeck-dev", usage_only=True)

    def test_first_valid_callback_and_final_terminal_are_distinct(self):
        wrong = self.snapshot(identifier="1" * 32, tokens={"input_tokens": 1})
        today = self.snapshot(identifier="2" * 32)
        ticks = itertools.count(100, 0.01)
        final, row = self.run_round([self.emit_event("publication", each) for each in (wrong, today, self.snapshot())]
                                    + [self.emit_event("terminal", self.terminal())],
                                    clock=lambda: next(ticks))
        self.assertEqual(final, self.PUBLICATION)
        self.assertEqual([event["today_rejection"] for event in row["publications"]], ["wrong_tokens", None, None])
        self.assertEqual(row["metrics"]["today_first_ms"], row["publications"][1]["ms"])
        self.assertLessEqual(row["metrics"]["today_first_ms"], row["metrics"]["terminal_ms"])
        self.assertEqual(row["metrics"]["effective_today_publications"], 2)
        self.assertEqual((row["failures"], row["missing"]), ([], []))

    def test_today_rejects_cached_wrong_day_invalid_generation_unavailable_and_unproven_zero(self):
        judge = HARNESS["compare_today"]
        start = self.snapshot()
        self.assertEqual(judge(start, self.TOKENS, self.WINDOW, self.PUBLICATION), "cached_or_missing_id")
        self.assertEqual(judge(start, self.TOKENS, ("old", "day"), None), "wrong_business_day")
        start["header"]["generation"]["core_epoch"] = 0
        self.assertEqual(judge(start, self.TOKENS, self.WINDOW, None), "unverified_generation")
        start = self.snapshot()
        start["payload"]["data"]["usage"]["available"] = False
        self.assertEqual(judge(start, self.TOKENS, self.WINDOW, None), "usage_unavailable")
        zero = {"input_tokens": 0}
        start = self.snapshot(tokens=zero)
        start["header"]["usage_coverage"]["committed"] = 0
        self.assertEqual(judge(start, zero, self.WINDOW, None), "unproven_zero")
        start["header"]["usage_coverage"]["committed"] = 1
        self.assertIsNone(judge(start, zero, self.WINDOW, None))

    def test_late_exit_zero_is_failure_despite_complete_stream(self):
        lines = [self.emit_event("publication", self.snapshot()), self.emit_event("terminal", self.terminal())]
        _, row = self.run_round(lines, offset=1.1)
        self.assertIn("bootstrap:deadline_exceeded", row["failures"])

    def test_observation_wait_outcome_is_not_reopened_after_timeout(self):
        observer = self.exit_at(0, None)
        class Wait:
            def wait(self, _timeout):
                # The process exits in the gap after the bounded wait stops.
                observer.at = time.monotonic()
                return False
        observer.done = Wait()
        with self.assertRaisesRegex(HARNESS["Refusal"], "deadline_exceeded"):
            HARNESS["comparison_exit"](observer, time.monotonic() + 1, "finite")

    def test_failed_final_and_process_exit_remain_failures_with_missing_today(self):
        _, row = self.run_round([self.emit_event("terminal", self.terminal(state="failed"))], status=4)
        self.assertIn("bootstrap:final_publication_failed", row["failures"])
        self.assertIn("bootstrap:exit_4", row["failures"])
        self.assertIn("bootstrap:today_callback", row["missing"])

    def test_missing_or_unmatched_final_is_never_replaced_by_other_publication(self):
        content = [self.emit_event("publication", self.snapshot())]
        result = self.terminal()
        del result["final_publication"]
        final, row = self.run_round(content + [self.emit_event("terminal", result)])
        self.assertIsNone(final)
        self.assertIn("bootstrap:final_publication_outcome", row["missing"])
        final, row = self.run_round(content + [self.emit_event("terminal", self.terminal(identifier="7" * 32))])
        self.assertIsNone(final)
        self.assertIn("bootstrap:final_publication_callback", row["missing"])

    def test_duplicate_terminal_cannot_clear_failure_and_stale_final_cannot_win(self):
        publication = self.emit_event("publication", self.snapshot())
        failed = self.emit_event("terminal", self.terminal(state="not_attempted"))
        success = self.emit_event("terminal", self.terminal())
        _, row = self.run_round([publication, failed, success])
        self.assertEqual(set(row["failures"]), {"bootstrap:duplicate_terminal",
                                                "bootstrap:final_publication_not_attempted"})
        newer = self.emit_event("publication", self.snapshot(identifier="1" * 32))
        _, row = self.run_round([publication, publication, success, newer])
        self.assertEqual(set(row["failures"]), {"bootstrap:duplicate_publication",
                                                "bootstrap:publication_after_terminal",
                                                "bootstrap:invalid_final_publication"})

    def test_finite_and_resident_reads_require_matching_final_publication(self):
        value = {"schema_version": 1, "command": "desktop.serving", "data": self.snapshot()}
        check = HARNESS["compare_envelope"]
        check(value, self.PUBLICATION, self.TOKENS, self.WINDOW)
        for update in ({"schema_version": 7}, {"command": "desktop.snapshot"},
                       {"error": {"code": "blocked"}}, {"data": self.snapshot(identifier="1" * 32)}):
            with self.subTest(update=update.keys()), self.assertRaises(HARNESS["Refusal"]):
                check(dict(value, **update), self.PUBLICATION, self.TOKENS, self.WINDOW)

    def test_state_location_must_be_uninstalled_expected_physical_root_and_migration(self):
        path = Path("/fixture/home/.agentdeck-dev")
        inspect = HARNESS["compare_state_location"]
        value = {"installed": False, "state_root": str(path)}
        inspect(value, path, False)
        for override in ({"installed": True}, {"installed": None}, {"state_root": str(path.parent)},
                         {"migration_required": True}):
            with self.subTest(override=override), self.assertRaises(HARNESS["Refusal"]):
                inspect(dict(value, **override), path, False)

    @staticmethod
    def traces():
        end = dict.fromkeys(("read_bytes", "read_calls", "decoded_records", "transactions", "transaction_rollbacks",
                             "plain_read_bytes", "compressed_read_bytes", "decompressed_bytes",
                             "verification_read_bytes", "snapshot_read_bytes", "log_read_bytes", "usage_imported",
                             "body_batches", "priority_body_batches", "confirmation_batches", "usage_coverage_batches"), 0)
        return {"collector/scan.end": [{"n": end}],
                "collector/publication.commit": [{}],
                "collector/tx.core.settle_telemetry": [{"dur": 2900000}],
                "collector/scan.discovery": [{"n": {"sources": 1}}],
                "collector/usage.publication_wait": [{"dur": 2000000}],
                "collector/usage.settlement": [{"dur": 3000000, "n": {"owned": 0, "retracted": 0, "restored": 0}}],
                "collector/usage.settlement_wait": [{"dur": 1000000}]}

    def test_trace_requires_observed_zero_and_counts_both_writer_waits_separately(self):
        spans = self.traces()
        row = HARNESS["compare_row"]()
        HARNESS["compare_trace"]({"spans": spans}, row)
        self.assertEqual(row["missing"], [])
        self.assertEqual([row["metrics"][key] for key in ("read_bytes", "body_batches", "usage_write_wait_ms",
                                                         "settlement_write_wait_ms", "settlement_ms")],
                         [0, 0, [2.0], 1.0, 3.0])
        del spans["collector/scan.end"][0]["n"]["read_bytes"]
        del spans["collector/usage.settlement_wait"]
        spans["collector/trace.invalid"] = [{}]
        row = HARNESS["compare_row"]()
        HARNESS["compare_trace"]({"spans": spans}, row)
        self.assertNotIn("read_bytes", row["metrics"])
        self.assertEqual(row["missing"], ["trace:read_bytes", "trace:settlement_writer_wait"])
        self.assertEqual(row["failures"], ["trace:invalid"])

    def test_trace_format_rejects_other_clocks_and_distinguishes_missing_files(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            with self.assertRaisesRegex(HARNESS["MissingComparison"], "no_perftrace"):
                HARNESS["trace_metrics"](directory, comparison=True)
            (directory / "trace.jsonl").write_text('{"role":"collector","v":1,"clock":"wall"}\n')
            with self.assertRaisesRegex(HARNESS["Refusal"], "unsupported_header"):
                HARNESS["trace_metrics"](directory, comparison=True)

    def test_same_iteration_is_paired_and_pollution_discards_both_arms(self):
        called = []

        def invoke(arm):
            called.append(arm)
            row = HARNESS["compare_row"]()
            row["metrics"]["elapsed"] = len(called)
            if len(called) == 3:
                row["pollution"].append("external_process")
            return {"scan": row}

        pairs = [HARNESS["comparison_pair"](n, ("scan",), invoke) for n in (1, 2)]
        self.assertEqual(called, ["finite", "resident", "resident", "finite"])
        self.assertFalse(pairs[1]["eligible"])
        stats = HARNESS["compare_stats"](pairs)
        self.assertEqual(stats["finite"]["scan"]["elapsed"], {"raw": [1], "n": 1, "median": 1, "p95": None})
        self.assertEqual(stats["resident"]["scan"]["elapsed"]["raw"], [2])

    def test_baseline_drift_uses_only_new_reference_and_never_judges_thresholds(self):
        row = HARNESS["compare_row"]()
        row["metrics"]["elapsed"] = 4
        pair = HARNESS["comparison_pair"](1, ("scan",), lambda arm: {"scan": row})
        summary = io.StringIO()
        with redirect_stdout(summary):
            status = HARNESS["compare_report"]([pair], 1, "new", "previous")
        value = json.loads(summary.getvalue())
        self.assertEqual(status, 0)
        self.assertEqual(value["baseline"], {"id": "new", "previous": "previous", "drift": True,
                                             "source": "current_finite_arm", "status": "rebuilt"})
        self.assertEqual(value["d4_gate"], {"status": "thresholds_unset", "decision_source": None,
                                            "baseline_id": "new", "measurement_policy": None, "thresholds": None})
        self.assertEqual(value["distributions"]["finite"]["scan"]["elapsed"]["raw"], [4])
        self.assertNotIn("pass", summary.getvalue().lower())

    def test_missing_and_failure_have_distinct_exit_codes_and_rebuild_cannot_be_claimed(self):
        for failure in (False, True):
            row = HARNESS["compare_row"]()
            row["missing"].append("trace:usage")
            if failure:
                row["failures"].append("bootstrap:domain_failed")
            pair = HARNESS["comparison_pair"](1, ("scan", "rest"), lambda _arm: {"scan": row})
            summary = io.StringIO()
            with self.subTest(failure=failure), redirect_stdout(summary):
                self.assertEqual(HARNESS["compare_report"]([pair], 1, "new", "old"), 1 if failure else 3)
            out = json.loads(summary.getvalue())
            self.assertEqual(out["baseline"]["status"], "rebuild_incomplete")
            self.assertEqual(out["failed_pairs"], int(failure))
            self.assertEqual(out["missing_pairs"], 1)
            self.assertEqual(out["distributions"], {})

    def test_pipe_checks_ack_fields_and_per_request_correlation(self):
        with tempfile.TemporaryDirectory() as temp:
            home = Path(temp).resolve()
            state = home / ".agentdeck-dev"
            state.mkdir()
            reader = object.__new__(HARNESS["ComparisonReader"])
            reader.session, reader.request, reader.timeout = "a" * 32, 0, 2

            def echo(frame, *, deadline=None):
                self.assertEqual(frame["type"], "hello")
                return dict(frame, type="ack")

            reader.exchange = echo
            reader.hello(self.BUILD, home, state)
            reader.exchange = lambda frame, deadline=None: dict(echo(frame), root_identity="other")
            with self.assertRaisesRegex(HARNESS["Refusal"], "wrong_ack"):
                reader.hello(self.BUILD, home, state)
            reader.exchange = lambda frame, deadline=None: dict(type="result", id=frame["id"], session=reader.session, miss=True)
            self.assertIsNone(reader.read())
            reader.exchange = lambda frame, deadline=None: {"type": "result", "id": frame["id"] - 1,
                                              "session": reader.session, "data": {}}
            with self.assertRaisesRegex(HARNESS["Refusal"], "unexpected_reply"):
                reader.read()

    def test_finite_read_and_resident_fallback_share_one_absolute_deadline(self):
        arm = object.__new__(HARNESS["CompareArm"])
        arm.arm = "resident"
        arm.tree = SimpleNamespace(phase="scan")
        arm.args = SimpleNamespace(reads=2, timeout=120)
        arm.window, arm.bursts = self.WINDOW, 0
        arm.check_paths = lambda: None
        observed = []
        value = {"schema_version": 1, "command": "desktop.serving", "data": self.snapshot()}

        def miss(*, deadline):
            observed.append(("resident", deadline))
            return None

        def fallback(*_args, deadline):
            observed.append(("finite", deadline))
            return value, 1

        arm.reader = SimpleNamespace(read=miss)
        arm.finite = fallback
        clock = itertools.count(100, 0.01)
        with patch.dict(HARNESS, time=SimpleNamespace(monotonic=lambda: next(clock))):
            arm.reads({"today_tokens": self.TOKENS}, self.PUBLICATION, HARNESS["compare_row"]())
        self.assertEqual([arm for arm, _ in observed], ["resident", "finite"] * 2)
        self.assertEqual(observed[0][1], observed[1][1])
        self.assertEqual(observed[2][1], observed[3][1])
        self.assertAlmostEqual(observed[0][1], 130)
        self.assertAlmostEqual(observed[2][1], 130.02)

    def test_transport_rejects_overlength_duplicate_members_wrong_session_and_eof(self):
        for payload, failure in (
            (struct.pack(">I", (8 << 20) + 1), "invalid_reply_size"),
            (b'{"session":"abc","session":"abc"}', "duplicate_field"),
            (b'{"session":"wrong"}', "wrong_session"),
            (b"", "unexpected_eof"),
        ):
            with self.subTest(failure=failure), ExitStack() as streams:
                def pipes():
                    r, w = os.pipe()
                    return streams.enter_context(os.fdopen(r, "rb", 0)), streams.enter_context(os.fdopen(w, "wb", 0))
                child_in, parent_out = pipes()
                parent_in, child_out = pipes()
                proc = SimpleNamespace(stdin=parent_out, stdout=parent_in)
                reader = HARNESS["ComparisonReader"](proc, None, 2)
                if payload:
                    data = payload if failure == "invalid_reply_size" else struct.pack(">I", len(payload)) + payload
                    child_out.write(data)
                child_out.close()
                with self.assertRaisesRegex(HARNESS["Refusal"], failure):
                    reader.exchange({"type": "stop"})
                size, = struct.unpack(">I", child_in.read(4))
                self.assertEqual(json.loads(child_in.read(size))["session"], reader.session)


@unittest.skipUnless(DARWIN, "Darwin filesystem isolation")
class ComparisonStandIns(unittest.TestCase):
    COMMIT, PUBLICATION, DAY, WINDOW, TOKENS, BUILD = (
        ComparisonTests.COMMIT, ComparisonTests.PUBLICATION, ComparisonTests.DAY,
        ComparisonTests.WINDOW, ComparisonTests.TOKENS, ComparisonTests.BUILD,
    )
    snapshot = ComparisonTests.snapshot
    emit_event = staticmethod(ComparisonTests.emit_event)
    terminal = ComparisonTests.terminal
    exit_at = staticmethod(ComparisonTests.exit_at)
    traces = staticmethod(ComparisonTests.traces)

    def setUp(self):
        self.root = Path(subprocess.check_output(
            ["/usr/bin/mktemp", "-d", "/private/tmp/ad-r.XXXXXX"], text=True).strip())
        self.addCleanup(HARNESS["shutil"].rmtree, self.root)
        self.entry = self.root / "input"
        self.home = self.entry / "home"
        self.state = self.home / ".agentdeck-dev"
        self.state.mkdir(parents=True, mode=0o700)
        self.fixture_path = self.entry / "compare.json"
        self.ledger = hashlib.sha256(b"").hexdigest()
        for name in HARNESS["COMPARE_DATABASES"]:
            with closing(sqlite3.connect(self.state / name)) as db:
                db.execute("PRAGMA journal_mode=WAL")
                db.execute("""CREATE TABLE usage_events (
                    client,session_id,event_id,event_at,model,input_tokens,cached_input_tokens,output_tokens,
                    cache_read_tokens,cache_creation_tokens,cache_write_tokens,cache_write_5m_tokens,cache_write_1h_tokens,
                    event_key
                )""")
                db.execute("""CREATE TABLE telemetry_observations (
                    observation_key,thread_id,state,input_tokens,output_tokens,cached_tokens,cache_write_tokens,reason
                )""")
                db.execute("CREATE TABLE telemetry_contributions (observation_key,event_key)")
                db.execute("CREATE TABLE telemetry_sessions (client,session_id,source_kind,model,first_at,last_at)")
        self.artifact = self.root / "candidate"
        self.artifact.write_bytes(b"stand-in")
        self.artifact.chmod(0o500)
        self.power = {"source": "AC Power", "low_power_mode": "0"}
        self.starts = []
        self.actions = []
        self.behavior = None

    def arguments(self, fixture=None):
        fixture = fixture or {"version": 1, "scenario": "upgrade-first", "day_utc": self.DAY,
                              "steps": [{"operation": "scan", "today_tokens": self.TOKENS,
                                         "ledger_sha256": self.ledger}]}
        self.fixture_path.write_text(json.dumps(fixture))
        self.fixture_path.chmod(0o600)
        return HARNESS["parse_compare"]([
            "--root", str(self.root), "--binary", str(self.artifact), "--commit", self.COMMIT,
            "--sha256", HARNESS["sha256"](self.artifact), "--build", "fixture",
            "--fixture-sha256", HARNESS["sha256"](self.fixture_path), "--scenario", fixture["scenario"],
            "--reads", "2", "--pairs", "2", "--idle-seconds", "0.25", "--timeout", "2",
        ])

    def run_fixture(self, args):
        tester = self

        class Tree:
            def __init__(self, kernel, binary, _limit):
                self.kernel, self.binary = kernel, str(binary)
                self.pollution, self.host_samples, self.tree_samples = set(), [], []
                self.exits, self.launches = {}, []
                self.pid, self.reader_pid = 0, None
                self.phase = "preflight"
                self.migration = args.scenario == "upgrade-first"
                self.cached = None

            def start(self, argv, env, cwd, log=None):
                tester.assertEqual(argv[0], "/usr/bin/sandbox-exec")
                tester.assertEqual(argv[3], self.binary)
                tester.assertIn("(deny network*)", argv[2])
                tester.assertIn('(subpath "/Users")', argv[2])
                tester.assertEqual(env["HOME"], str(tester.home))
                tester.assertEqual(env["AGENTDECK_TEST_HOME"], env["HOME"])
                tester.assertNotEqual(env["AGENTDECK_ACCEPTANCE_ACCOUNT_HOME"], env["HOME"])
                tester.assertEqual(cwd, tester.home)
                self.pid += 1
                pid = self.pid
                executable = argv[-1]
                tester.starts.append((self.phase, executable))
                if log is None:
                    tester.assertEqual(argv[4:], ["desktop-resident"])
                    self.reader_pid = pid
                    process = SimpleNamespace(pid=pid, stdin=io.BytesIO(), stdout=io.BytesIO(), stderr=io.BytesIO(),
                                              tree=self)
                else:
                    tester.assertEqual(argv[4:6], ["--state-dir", str(tester.state)])
                    process = SimpleNamespace(pid=pid)
                process.returncode = 0
                observation = tester.exit_at(0, time.monotonic())
                observation.process, observation.method = process, "fixture"
                if log is None:
                    observation.done.clear()
                    process.returncode = None
                self.exits[pid] = observation
                self.launches.append(observation)
                if log is None:
                    return process
                if executable == "bootstrap":
                    measured = "AGENTDECK_PERF_OUT" in env
                    self.cached = tester.snapshot(identifier=f"{pid:032x}", tokens=tester.TOKENS)
                    persisted = (tester.snapshot("8" * 32, tester.TOKENS)
                                 if measured and tester.behavior == "readback_mismatch" else self.cached)
                    tester.write_cache_seed(persisted)
                    terminal = tester.terminal(identifier=f"{pid:032x}")
                    if tester.behavior == "failed_final":
                        terminal["final_publication"]["state"] = "failed"
                    if tester.behavior == "missing_callback":
                        self.cached["payload"]["data"]["usage"]["tokens"] = {"input_tokens": 5}
                    events = []
                    if measured and tester.behavior == "extra_ready_publication":
                        events.append(tester.emit_event("publication", tester.snapshot("7" * 32, tester.TOKENS)))
                    events.extend((tester.emit_event("publication", self.cached), tester.emit_event("terminal", terminal)))
                    log.write_text("\n".join(events) + "\n")
                    if measured:
                        spans = tester.traces()
                        if args.scenario == "settlement" and self.phase == "first":
                            with closing(sqlite3.connect(tester.state / HARNESS["COMPARE_DATABASES"][0])) as db:
                                db.execute("INSERT INTO telemetry_contributions VALUES ('fixture','event')")
                                db.execute("UPDATE telemetry_observations SET state='otel_owned'")
                                db.execute("INSERT INTO usage_events VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                                           ("codex", "thread", "request", tester.WINDOW[0], "fixture",
                                            17, 0, 0, 0, 0, 0, 0, 0, "event"))
                                db.execute("INSERT INTO telemetry_sessions VALUES (?,?,?,?,?,?)",
                                           ("codex", "thread", "codex-otel-background", "fixture",
                                            tester.WINDOW[0], tester.WINDOW[0]))
                                db.commit()
                            spans["collector/usage.settlement"][0]["n"]["owned"] = 1
                        if self.phase == "repeat" and tester.behavior == "repeat_changes":
                            spans["collector/usage.settlement"][0]["n"]["owned"] = 1
                        if tester.behavior in ("corrupt_db", "missing_db", "missing_schema"):
                            database = tester.state / HARNESS["COMPARE_DATABASES"][0]
                            if tester.behavior == "missing_db":
                                database.unlink()
                            elif tester.behavior == "corrupt_db":
                                database.write_bytes(b"corrupted fixture database" * 100)
                            else:
                                with closing(sqlite3.connect(database)) as db:
                                    db.execute("DROP TABLE usage_events")
                        if tester.behavior == "missing_trace":
                            del spans["collector/usage.settlement"]
                        path = Path(env["AGENTDECK_PERF_OUT"]) / "collector.jsonl"
                        events = [{"role": "collector", "v": 1, "clock": "CLOCK_UPTIME_RAW"}] + [
                            dict(event, stage=stage.split("/", 1)[1])
                                                            for stage, events in spans.items() for event in events]
                        path.write_text("".join(json.dumps(event) + "\n" for event in events))
                    return process
                if executable == "state-location":
                    data = {"installed": tester.behavior == "wrong_root", "state_root": str(tester.state),
                            "migration_required": self.migration}
                    label = "desktop.state-location"
                elif executable == "migrate":
                    self.migration, data, label = False, {"migrated": True}, "state.migrate"
                elif executable == "version":
                    data, label = tester.BUILD, "version"
                else:
                    if (tester.state / "desktop-serving-snapshot.json").exists():
                        data = self.cached
                        if self.phase == "scan" and tester.behavior == "bad_ready_hit":
                            data = tester.snapshot("6" * 32, tester.TOKENS)
                    else:
                        data = tester.snapshot()
                        data["header"].update(session_prepared=False, publication_id="0" * 32)
                        data["payload"]["warnings"] = list(HARNESS["TODAY_ONLY_WARNINGS"])
                        data["payload"]["partial"] = True
                    label = "desktop.serving"
                log.write_text(json.dumps({"schema_version": 1, "command": label, "data": data,
                                           "partial": bool(data.get("payload", {}).get("partial")),
                                           "warnings": data.get("payload", {}).get("warnings", [])}))
                return process

            def start_sampling(self, _idle):
                tester.actions.append("sample_start")
                self.host_samples.append({"host_idle_percent": 100})

            def sample(self, _idle, final=False):
                if tester.behavior == "polluted":
                    self.pollution.add("host_cpu_busy")

            def snapshot(self, capture=False):
                return {self.reader_pid: (1, 2, 3, 4, 5)} if self.reader_pid else {}

            def check_sampler(self):
                if not self.tree_samples and self.phase == "idle":
                    start = time.monotonic()
                    if self.reader_pid and tester.behavior == "early_resident_exit":
                        observer = self.exits[self.reader_pid]
                        observer.process.returncode = 9
                        observer.done.set()
                        self.reader_pid = None
                    live = {} if tester.behavior == "idle_tree_unknown" else self.snapshot()
                    self.tree_samples = [(start + 0.01, live), (start + 0.31, live)]

            def stop_sampling(self):
                pass

            def close(self):
                if self.reader_pid:
                    self.exits[self.reader_pid].done.set()
                    self.reader_pid = None
                tester.actions.append("close")
                if tester.behavior == "cleanup":
                    raise HARNESS["Refusal"]("fixture cleanup unknown")

            def cpu_coverage(self):
                return {"wait4_children": len(self.launches)}

        class Reader:
            def __init__(self, process, observer, _timeout):
                self.process = process
                self.observer = observer

            def hello(self, build, home, state, *, deadline=None):
                tester.assertIsNotNone(deadline)
                tester.assertEqual((build, home, state), (tester.BUILD, tester.home, tester.state))

            def read(self, *, deadline=None):
                tester.assertIsNotNone(deadline)
                if tester.behavior == "miss":
                    return None
                return {"schema_version": 1, "command": "desktop.serving", "data": self.process.tree.cached}

            def stop(self):
                tester.actions.append("stop")
                self.process.tree.reader_pid = None
                self.observer.done.set()
                return 1

        def candidate(path, commit, digest, _build, target, require_clean):
            self.assertTrue(require_clean)
            self.assertEqual((path, commit, digest), (self.artifact, self.COMMIT, HARNESS["sha256"](self.artifact)))
            target.write_bytes(path.read_bytes())
            target.chmod(0o500)
            return {"commit": commit, "sha256": digest}

        def cancel(tree, _start, home, _args, **kwargs):
            self.assertEqual(kwargs, {"state_name": ".agentdeck-dev", "resident_pid": tree.reader_pid, "usage_only": True})
            self.assertEqual(home, self.home)
            return {"blocker_overlap_ms": 1, "cancel_to_scan_lock_release_ms": 2, "cancel_to_cli_exit_ms": 3}

        base_datetime = HARNESS["datetime"]
        class ClockDate(base_datetime):
            @classmethod
            def now(cls, tz):
                now = base_datetime.now(tz)
                if tester.behavior == "day_rollover" and tester.starts:
                    return base_datetime.fromordinal(now.date().toordinal() + 1).replace(tzinfo=tz)
                return now

        clocks = itertools.cycle(((100, 100), (101, 100.25)))
        clock = (lambda: next(clocks)) if self.behavior == "host_sleep" else HARNESS["power_clock"]
        output = io.StringIO()
        old_umask = os.umask(0o077)
        self.addCleanup(os.umask, old_umask)
        with patch.dict(HARNESS, Tree=Tree, ComparisonReader=Reader, candidate=candidate,
                        exclusive=nullcontext, power_state=lambda: self.power, power_clock=clock,
                        datetime=ClockDate, Darwin=lambda: SimpleNamespace(cpu_count=2, energy_reason="fixture"),
                        command=lambda *argv: "1", wait_for_scanner_quiet=lambda *_: {"status": "settled"},
                        cancel_under_contention=cancel), redirect_stdout(output):
            status = HARNESS["main"]([*self.argv(args)], SCRIPT, "compare")
        return status, [json.loads(line) for line in output.getvalue().splitlines()]

    @staticmethod
    def argv(args):
        for key in ("root", "binary", "commit", "sha256", "build", "scenario", "fixture_sha256",
                    "pairs", "reads", "idle_seconds", "timeout"):
            yield "--" + key.replace("_", "-")
            yield str(getattr(args, key))

    def test_full_paired_upgrade_uses_same_seed_and_measures_only_one_reader_for_burst(self):
        args = self.arguments()
        before = HARNESS["input_digest"](self.home)
        code, records = self.run_fixture(args)
        self.assertEqual(code, 0, records)
        self.assertEqual(HARNESS["input_digest"](self.home), before)
        self.assertEqual(list(self.root.glob("m.*")), [])
        self.assertEqual(sum(item[1] == "desktop-resident" for item in self.starts), 2)
        self.assertEqual(sum(item[1] == "migrate" for item in self.starts), 4)
        summary = records[-1]
        self.assertEqual(summary["eligible_pairs"], 2)
        self.assertEqual(summary["distributions"]["finite"]["scan"]["read_starts"]["raw"], [2, 2])
        self.assertEqual(summary["distributions"]["resident"]["scan"]["read_starts"]["raw"], [1, 1])
        self.assertEqual(summary["d4_gate"]["status"], "thresholds_unset")

    def write_cache_seed(self, value=None):
        body = json.dumps(self.snapshot() if value is None else value).encode("utf-8")
        (self.state / "desktop-serving-snapshot.json").write_text(json.dumps({
            "body": HARNESS["base64"].b64encode(body).decode("ascii"),
            "checksum": hashlib.sha256(body).hexdigest()}))

    def edit_blob(self):
        content = b"fixture input\n"
        path = self.entry / "edits/new"
        path.parent.mkdir(exist_ok=True)
        path.write_bytes(content)
        return {"blob": "new", "blob_sha256": hashlib.sha256(content).hexdigest(),
                "mtime_ns": 1_800_000_000_000_000_000}

    def test_ready_and_unready_zero_and_single_source_restore_the_identical_input(self):
        original = self.home / ".codex/sessions/old.jsonl"
        original.parent.mkdir(parents=True)
        original.write_bytes(b"base")
        blob = self.edit_blob()
        for scenario in ("ready-zero", "ready-change", "unready-zero", "unready-change"):
            if scenario.startswith("ready-"):
                self.write_cache_seed()
            else:
                (self.state / "desktop-serving-snapshot.json").unlink(missing_ok=True)
            before = HARNESS["input_digest"](self.home)
            step = {"operation": "scan", "today_tokens": self.TOKENS, "ledger_sha256": self.ledger}
            if scenario.endswith("-change"):
                step.update(blob, operation="append", source=".codex/sessions/old.jsonl")
            fixture = {"version": 1, "scenario": scenario, "day_utc": self.DAY, "steps": [step]}
            with self.subTest(scenario=scenario):
                code, records = self.run_fixture(self.arguments(fixture))
                self.assertEqual(code, 0, records)
                self.assertEqual(records[-1]["eligible_pairs"], 2)
                self.assertEqual(HARNESS["input_digest"](self.home), before)

    def settlement_fixture(self):
        directory = self.home / ".codex/sessions"
        directory.mkdir(parents=True)
        for name in ("removed.jsonl", "moved.jsonl"):
            (directory / name).write_bytes(b"source")
        blob = self.edit_blob()
        with closing(sqlite3.connect(self.state / HARNESS["COMPARE_DATABASES"][0])) as db:
            db.execute("INSERT INTO telemetry_observations VALUES ('fixture','thread','pending',17,0,NULL,NULL,'')")
            db.commit()

        def digest(row):
            return hashlib.sha256(json.dumps(row, separators=(",", ":")).encode("ascii") + b"\n").hexdigest()

        ledger = digest(["codex", "thread", "request", self.WINDOW[0], "fixture", 17, 0, 0, 0, 0, 0, 0, 0])
        telemetry = digest(["fixture", "thread", "otel_owned", 17, 0, None, None, "", "event"])
        sessions = digest(["codex", "thread", "codex-otel-background", "fixture", self.WINDOW[0], self.WINDOW[0]])
        steps = []
        for op in HARNESS["COMPARE_EDITS"]:
            step = {"operation": op, "today_tokens": self.TOKENS, "ledger_sha256": ledger,
                    "telemetry_sha256": telemetry, "telemetry_sessions_sha256": sessions,
                    "active_threads_before": 1, "active_threads": 1, "sources": 1,
                    "owned": int(op == "first"), "retracted": 0, "restored": 0,
                    "contributions_before": int(op != "first"), "contributions_after": 1}
            if op in ("add", "change"):
                step.update(blob, source=".codex/sessions/new.jsonl")
            if op == "remove":
                step["source"] = ".codex/sessions/removed.jsonl"
            if op in ("move", "restore"):
                step["source"] = ".codex/sessions/moved.jsonl"
            steps.append(step)
        cases = {case: ["first", "repeat"] for case in HARNESS["COMPARE_CASES"]}
        return {"version": 1, "scenario": "settlement", "day_utc": self.DAY, "steps": steps, "cases": cases}

    def test_settlement_calls_every_ordered_step_and_keeps_case_bindings(self):
        fixture = self.settlement_fixture()
        before = HARNESS["input_digest"](self.home)
        code, records = self.run_fixture(self.arguments(fixture))
        self.assertEqual(code, 0, records)
        first_arm = next(record for record in records if record["record"] == "comparison_arm")
        self.assertEqual(first_arm["observations"]["repeat"]["fixture_cases"], sorted(fixture["cases"]))
        self.assertEqual(first_arm["observations"]["repeat"]["metrics"]["settlement_owned"], 0)
        self.assertEqual(first_arm["observations"]["repeat"]["metrics"]["contributions_after"], 1)
        for scope in ("finite", "resident"):
            self.assertTrue(set(HARNESS["COMPARE_EDITS"]) <= set(records[-1]["distributions"][scope]))
        self.assertEqual(HARNESS["input_digest"](self.home), before)

    def assert_observed(self, records, phase, classification, reason):
        rows = (arm["observations"].get(phase) for arm in records if arm["record"] == "comparison_arm")
        self.assertTrue(any(row and reason in row[classification] for row in rows), records)

    def test_empty_today_token_object_runs_and_requires_complete_coverage(self):
        self.TOKENS = {}
        args = self.arguments()
        try:
            fixture = HARNESS["compare_fixture"](args, self.entry)
        except HARNESS["Refusal"] as error:
            self.fail(f"product-shaped zero-token fixture was rejected: {error}")
        want = fixture["steps"][0]["today_tokens"]
        self.assertEqual(want, {})
        today = self.snapshot(tokens={})
        self.assertIsNone(HARNESS["compare_today"](today, want, self.WINDOW, None))
        today["header"]["usage_coverage"]["committed"] = 0
        self.assertEqual(HARNESS["compare_today"](today, want, self.WINDOW, None), "unproven_zero")
        del today["payload"]["data"]["usage"]["tokens"]
        self.assertEqual(HARNESS["compare_today"](today, want, self.WINDOW, None), "wrong_tokens")
        code, records = self.run_fixture(args)
        self.assertEqual(code, 0, records)
        self.assertEqual(records[-1]["eligible_pairs"], 2)

    def test_ready_round_rejects_an_extra_publication_even_when_the_final_one_is_correct(self):
        self.write_cache_seed()
        self.behavior = "extra_ready_publication"
        fixture = {"version": 1, "scenario": "ready-zero", "day_utc": self.DAY,
                   "steps": [{"operation": "scan", "today_tokens": self.TOKENS, "ledger_sha256": self.ledger}]}
        code, records = self.run_fixture(self.arguments(fixture))
        self.assertEqual(code, 1, records)
        self.assert_observed(records, "scan", "failures", "bootstrap:ready_not_final_only")

    def test_ready_seed_requires_a_verified_hit_after_the_untimed_prewarm(self):
        self.write_cache_seed()
        self.behavior = "bad_ready_hit"
        fixture = {"version": 1, "scenario": "ready-zero", "day_utc": self.DAY,
                   "steps": [{"operation": "scan", "today_tokens": self.TOKENS, "ledger_sha256": self.ledger}]}
        code, records = self.run_fixture(self.arguments(fixture))
        self.assertEqual(code, 1, records)
        self.assert_observed(records, "scan", "failures", "comparison: ready seed is not a verified serving hit")
        self.assertNotIn("sample_start", self.actions)
        self.assertNotIn(("scan", "bootstrap"), self.starts)

    def test_settlement_rejects_wrong_initial_active_threads(self):
        fixture = self.settlement_fixture()
        fixture["steps"][0]["active_threads_before"] = 2
        code, records = self.run_fixture(self.arguments(fixture))
        self.assertEqual(code, 1, records)
        self.assert_observed(records, "first", "failures", "audit:start_active_threads_mismatch")

    def test_repeat_rejects_contribution_changes_even_when_final_ledger_is_unchanged(self):
        self.behavior = "repeat_changes"
        code, records = self.run_fixture(self.arguments(self.settlement_fixture()))
        self.assertEqual(code, 1, records)
        self.assert_observed(records, "repeat", "failures", "audit:repeat_changed_contributions")

    def test_settlement_requires_all_six_case_bindings(self):
        fixture = self.settlement_fixture()
        del fixture["cases"]["null_tokens"]
        with self.assertRaisesRegex(HARNESS["Refusal"], "required correctness cases"):
            HARNESS["compare_fixture"](self.arguments(fixture), self.entry)

    def test_settlement_requires_zero_repeat_and_retained_history(self):
        fixture = self.settlement_fixture()
        repeat = fixture["steps"][1]
        for step, key, value in ((repeat, "owned", 1), (fixture["steps"][-1], "ledger_sha256", "0" * 64)):
            original = step[key]
            with self.subTest(operation=step["operation"]), self.assertRaisesRegex(HARNESS["Refusal"], "retained history"):
                step[key] = value
                try:
                    HARNESS["compare_fixture"](self.arguments(fixture), self.entry)
                finally:
                    step[key] = original

    def test_frozen_database_without_wal_is_refused_before_candidate_start(self):
        with closing(sqlite3.connect(self.state / HARNESS["COMPARE_DATABASES"][0])) as db:
            self.assertEqual(db.execute("PRAGMA journal_mode=DELETE").fetchone(), ("delete",))
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 1, records)
        self.assertEqual(self.starts, [])
        self.assertEqual(records[-1]["error"], "comparison fixture database is not in WAL mode")

    def test_successful_terminal_does_not_replace_a_mismatching_durable_readback(self):
        self.behavior = "readback_mismatch"
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 1, records)
        self.assert_observed(records, "scan", "failures", "bootstrap:final_readback_mismatch")

    def test_mismatching_idle_tree_without_an_exit_is_missing(self):
        self.behavior = "idle_tree_unknown"
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 3, records)
        self.assert_observed(records, "rest", "missing", "comparison:idle_tree_membership_unverified")
        self.assertEqual(records[-1]["failed_pairs"], 0)

    def test_observed_resident_exit_before_stop_fails_instead_of_becoming_missing(self):
        self.behavior = "early_resident_exit"
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 1, records)
        self.assert_observed(records, "rest", "failures", "resident:exited_before_stop")
        self.assertNotIn("stop", self.actions)
        self.assertEqual(records[-1]["failed_pairs"], 1)
        self.assertEqual(records[-1]["missing_pairs"], 0)

    def test_broken_database_and_missing_schema_are_failures_while_missing_file_is_missing(self):
        for behavior in ("corrupt_db", "missing_schema", "missing_db"):
            with self.subTest(behavior=behavior):
                self.behavior = behavior
                code, records = self.run_fixture(self.arguments())
                if behavior == "missing_db":
                    self.assertEqual(code, 3, records)
                    self.assert_observed(records, "scan", "missing", "audit:database_missing")
                    self.assertEqual(records[-1]["failed_pairs"], 0)
                else:
                    self.assertEqual(code, 1, records)
                    self.assert_observed(records, "scan", "failures", "audit:database_error")
                    self.assertEqual(records[-1]["failed_pairs"], 1)

    def test_upgrade_can_verify_both_telemetry_digests_without_a_settlement_workload(self):
        step = {"operation": "scan", "today_tokens": self.TOKENS, "ledger_sha256": self.ledger,
                "telemetry_sha256": self.ledger}
        fixture = {"version": 1, "scenario": "upgrade-first", "day_utc": self.DAY, "steps": [step]}
        with self.assertRaisesRegex(HARNESS["Refusal"], "ledger or settlement digests"):
            HARNESS["compare_fixture"](self.arguments(fixture), self.entry)
        step["telemetry_sessions_sha256"] = self.ledger
        code, records = self.run_fixture(self.arguments(fixture))
        self.assertEqual(code, 0, records)
        arm = next(record for record in records if record["record"] == "comparison_arm")
        self.assertTrue(arm["observations"]["scan"]["audit"]["telemetry_matches"])
        self.assertTrue(arm["observations"]["scan"]["audit"]["telemetry_sessions_match"])
        step["telemetry_sessions_sha256"] = "0" * 64
        code, records = self.run_fixture(self.arguments(fixture))
        self.assertEqual(code, 1, records)
        self.assert_observed(records, "scan", "failures", "audit:telemetry_sessions_mismatch")

    def test_crossing_the_utc_day_invalidates_the_pair(self):
        self.behavior = "day_rollover"
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 3, records)
        self.assert_observed(records, "rest", "pollution", "business_day_changed")
        self.assertEqual(records[-1]["distributions"], {})

    def test_host_sleep_invalidates_the_pair(self):
        self.behavior = "host_sleep"
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 3, records)
        self.assert_observed(records, "rest", "pollution", "host_slept")
        self.assertEqual(records[-1]["distributions"], {})

    def test_wrong_root_refuses_before_migration_scan_or_resident_launch(self):
        self.behavior = "wrong_root"
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 1, records)
        self.assertTrue(self.starts)
        self.assertTrue(all(label == "state-location" for _, label in self.starts))
        self.assertIn("isolation: wrong state-location", records[1]["observations"]["preflight"]["failures"])

    def test_polluted_or_missing_pair_cannot_yield_a_distribution(self):
        for behavior, key in (("polluted", "polluted_pairs"), ("missing_trace", "missing_pairs"),
                              ("miss", "missing_pairs")):
            with self.subTest(behavior=behavior):
                self.behavior = behavior
                code, records = self.run_fixture(self.arguments())
                self.assertEqual(code, 3, records)
                self.assertEqual(records[-1][key], 2)
                self.assertEqual(records[-1]["distributions"], {})

    def test_refuses_battery_and_seed_with_a_different_root_before_launch(self):
        args = self.arguments()
        self.power = {"source": "Battery Power", "low_power_mode": "0"}
        code, records = self.run_fixture(args)
        self.assertEqual(code, 3, records)
        self.assertEqual(records[-1]["pollution"], ["battery_power"])
        self.assertEqual(self.starts, [])
        self.power["source"] = "AC Power"
        (self.home / ".agentdeck").mkdir(mode=0o700)
        code, records = self.run_fixture(args)
        self.assertEqual(code, 1, records)
        self.assertIn("another state root", records[-1]["error"])
        self.assertEqual(self.starts, [])

    def test_late_read_error_leaves_the_first_successful_read_in_raw_record(self):
        arm = object.__new__(HARNESS["CompareArm"])
        arm.arm = "finite"
        arm.tree = SimpleNamespace(phase="scan")
        arm.args = SimpleNamespace(reads=2, timeout=120)
        arm.window, arm.bursts = self.WINDOW, 0
        good = {"schema_version": 1, "command": "desktop.serving", "data": self.snapshot()}
        bad = dict(good, error={"code": "refused"})
        answers = iter(((good, 1), (bad, 2)))
        arm.finite = lambda *_args, **_kwargs: next(answers)
        row = HARNESS["compare_row"]()
        with self.assertRaisesRegex(HARNESS["Refusal"], "serving read"):
            arm.reads({"today_tokens": self.TOKENS}, self.PUBLICATION, row)
        self.assertEqual(row["metrics"]["finite_read_exit_ms"], [1, 2])
        self.assertIn("cold_first_read_ms", row["metrics"])
        self.assertEqual(row["metrics"]["repeat_reads_ms"], [])

    def test_unverified_cleanup_keeps_frozen_state_and_blocks_next_arm(self):
        self.behavior = "cleanup"
        code, records = self.run_fixture(self.arguments())
        self.assertEqual(code, 1, records)
        self.assertEqual(len(list(self.root.glob("m.*/original-state"))), 1)
        self.assertEqual(sum(row["record"] == "comparison_arm" for row in records), 1)
        self.assertEqual(records[-1]["reason"], "cleanup_unverified")

    def test_fixture_rejects_bad_digest_partial_clone_link_and_escaped_edit(self):
        refusal = HARNESS["Refusal"]
        inspect = HARNESS["compare_fixture"]
        args = self.arguments()
        with self.assertRaisesRegex(refusal, "pinned digest"):
            inspect(SimpleNamespace(**dict(vars(args), fixture_sha256="0" * 64)), self.entry)
        incomplete = self.entry / "PARTIAL"
        incomplete.touch()
        with self.assertRaisesRegex(refusal, "incomplete corpus"):
            inspect(args, self.entry)
        incomplete.unlink()
        os.link(self.fixture_path, self.entry / "other")
        with self.assertRaisesRegex(refusal, "unsafe comparison input"):
            inspect(args, self.entry)
        (self.entry / "other").unlink()
        fixture = {"version": 1, "scenario": "ready-change", "day_utc": self.DAY,
                   "steps": [{"operation": "append", "source": "../../secret", "today_tokens": self.TOKENS,
                              "ledger_sha256": self.ledger}]}
        with self.assertRaisesRegex(refusal, "not a Codex or Claude source"):
            inspect(self.arguments(fixture), self.entry)

    def test_audit_rejects_corrupt_history_independently_of_current_day(self):
        row = HARNESS["compare_row"]()
        step = {"ledger_sha256": "1" * 64, "telemetry_sha256": "2" * 64, "telemetry_sessions_sha256": "3" * 64,
                "active_threads": 1}
        with closing(sqlite3.connect(self.state / HARNESS["COMPARE_DATABASES"][0])) as db:
            db.execute("INSERT INTO telemetry_contributions VALUES ('missing','missing')")
            db.commit()
        HARNESS["compare_audit"](self.state, step, row)
        self.assertEqual(row["failures"], ["audit:history_mismatch", "audit:telemetry_mismatch",
                                           "audit:telemetry_sessions_mismatch", "audit:orphaned_contributions",
                                           "audit:active_threads_mismatch"])
        self.assertEqual(row["metrics"]["observations"], 0)

    def test_source_sequence_removes_moves_restores_and_undoes_on_interrupt(self):
        parent = self.home / ".codex/sessions"
        parent.mkdir(parents=True)
        deleted, moved, added = (parent / f"{name}.jsonl" for name in ("deleted", "moved", "new"))
        for path in (deleted, moved):
            path.write_bytes(b"seed")
        before = HARNESS["input_digest"](self.home)
        work = self.root / "work"
        work.mkdir()
        with self.assertRaises(HARNESS["Interrupted"]), ExitStack() as undo:
            parked = {}
            for op, path in (("add", added), ("change", moved), ("remove", deleted),
                             ("move", moved), ("restore", moved)):
                step = {"operation": op, "source": path.relative_to(self.home), "content": b"changed",
                        "mtime_ns": 1_800_000_000_000_000_000}
                HARNESS["compare_source"](self.home, step, undo, parked, work)
            self.assertFalse(deleted.exists())
            self.assertEqual((added.read_bytes(), moved.read_bytes()), (b"changed", b"changed"))
            raise HARNESS["Interrupted"]("fixture")
        self.assertEqual(HARNESS["input_digest"](self.home), before)
        self.assertEqual(list(work.iterdir()), [])


if __name__ == "__main__":
    unittest.main()
