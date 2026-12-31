#!/usr/bin/env python3
"""Focused tests for the macOS CLI control harness."""
from contextlib import ExitStack, nullcontext, redirect_stdout
import fcntl
import io
import json
import os
import pwd
from pathlib import Path
from types import SimpleNamespace
import signal
import socket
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

            with patch.object(os, "kill", record):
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

            def broken_ps():
                signal.raise_signal(signal.SIGHUP)
                raise subprocess.TimeoutExpired("/bin/ps", 0)

            with patch.dict(HARNESS, process_table=broken_ps), patch.object(os, "kill", kill):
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
        class Kernel:
            def usage(self, _pid):
                return (2, 0, 0, 0, 0, 0)

        tree = HARNESS["Tree"](Kernel(), self.work / "candidate", 75)
        tree.owned[41000] = 1
        with patch.object(os, "kill") as kill:
            tree.signal_owned(41000, signal.SIGKILL)
            kill.assert_not_called()


def serving_fixture(identifier, prepared=True):
    warnings = [] if prepared else ["sessions_unavailable", "work_signals_unavailable", "health_unavailable"]
    return {"header": {"publication_id": identifier, "freshness": "current", "session_prepared": prepared,
                       "usage_coverage": {"state": "complete"}, "session_coverage": {"state": "complete"}},
            "payload": {"partial": not prepared, "warnings": warnings}}


class EntrypointTests(unittest.TestCase):
    def test_unimplemented_modes_exit_nonzero(self):
        for mode in ("lifecycle", "handoff", "compare"):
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


if __name__ == "__main__":
    unittest.main()
