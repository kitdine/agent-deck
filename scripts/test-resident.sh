#!/bin/bash
set -euo pipefail

case "${1:-}" in
  control) shift ;;
  lifecycle|handoff|compare) printf '%s: 尚未实现\n' "$1" >&2; exit 2 ;;
  *) printf 'usage: %s {control|lifecycle|handoff|compare} [options]\n' "$0" >&2; exit 2 ;;
esac

# Keep the shell entry portable to the system Bash. Python owns child
# lifetimes, monotonic timing, the Darwin resource sampler and JSON output.
python=${AGENTDECK_RESIDENT_PYTHON:-$(command -v python3 || true)}
case "$python" in /*) ;; *) printf '%s\n' 'control requires an absolute Python 3.11+ path' >&2; exit 2 ;; esac
links=0
while :; do
  directory=$(cd -P -- "${python%/*}/" && pwd -P)
  python="$directory/${python##*/}"
  [[ -L "$python" ]] || break
  links=$((links + 1))
  if [[ "$links" -gt 40 ]]; then
    printf '%s\n' 'control Python path contains a symlink loop' >&2
    exit 2
  fi
  target=$(/usr/bin/readlink "$python")
  case "$target" in /*) python=$target ;; *) python="$directory/$target" ;; esac
done
case "$python" in
  /usr/bin/*|/bin/*|/Library/Developer/*|*.app/Contents/Developer/*)
    printf '%s\n' 'control requires a Python interpreter outside the Apple developer tool shims' >&2
    exit 2 ;;
esac
exec "$python" -I -B - "$0" "$@" <<'PY'
import argparse
from contextlib import closing, contextmanager, ExitStack
import ctypes
from datetime import datetime, timezone
import errno
import fcntl
import hashlib
import json
import math
import os
from pathlib import Path
import pwd
import re
import shutil
import select
import signal
import sqlite3
import stat
import statistics
import subprocess
import sys
import tempfile
import threading
import time


if sys.version_info < (3, 11):
    sys.exit("control requires Python 3.11 or newer")


TMP = Path("/private/tmp")
STOP_SIGNALS = (signal.SIGTERM, signal.SIGINT, signal.SIGHUP)
# internal/store/schema_probe.go: immutable SQLite probe, APFS clone,
# bounded WAL-mark read, and deletion of its private snapshot.
SCHEMA_TOOLS = ("/usr/bin/sqlite3", "/bin/cp", "/bin/cat", "/bin/rm")
D4_ENERGY = {"status": "exempt", "reason": "user_decision_2026_12_29",
             "d4_scope": "available_metrics_only"}
SCANNER_SETTLE_TIMEOUT = 12.0
SCANNER_SETTLE_INTERVAL = 0.25
SCANNER_QUIET_CPU_PERCENT = 5.0
SESSION_WRITE_WAIT_MISSING = "product_has_no_session_write_wait_interval"
D4_WRITE_WAIT = {"scope": "usage_only", "decision_date": "2026-12-29",
                 "session_write_wait": "excluded_by_user_decision",
                 "session_write_wait_missing_reason": SESSION_WRITE_WAIT_MISSING}
STATE_LOCKS = ("scan.lock", "state.lock", "quota-refresh.lock")
READS = {
    "snapshot_v1": ("desktop", "snapshot", "--wire-version", "1"),
    "serving_v2": ("desktop", "snapshot", "--wire-version", "2"),
    "session_scope_batch": ("desktop", "session-scope", "--scope", "all", "--batch"),
}
READ_COMMANDS = {
    "snapshot_v1": "desktop.snapshot",
    "serving_v2": "desktop.serving",
    "session_scope_batch": "desktop.session-scope-batch",
}


class Refusal(Exception):
    pass


class IncompleteRefresh(Refusal):
    pass


class Polluted(Refusal):
    pass


class Interrupted(Refusal):
    pass


def emit(record, **data):
    print(json.dumps(dict(schema=1, record=record, **data), sort_keys=True, allow_nan=False),
          flush=True)


def command(*argv):
    return subprocess.check_output(argv, encoding="utf-8", errors="replace", timeout=10,
                                   env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"}).strip()


def ms(seconds):
    return round(seconds * 1_000, 3)


def sha256(path):
    with path.open("rb") as stream:
        digest = hashlib.sha256()
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def protected(path):
    parts = {part.casefold() for part in path.parts}
    return any(part.endswith((".app", ".appex")) for part in parts) or bool(
        parts & {"applications", "group containers", "containers", ".agentdeck-corpus"})


def check_directory(path, label, parent=None):
    if not path.is_absolute() or path.resolve(strict=True) != path or protected(path):
        raise Refusal(f"isolation: {label} is not a physical private directory")
    if parent is not None and (path == parent or not path.is_relative_to(parent)):
        raise Refusal(f"isolation: {label} is outside the private run root")
    info = path.stat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.geteuid() or info.st_mode & 0o022:
        raise Refusal(f"isolation: {label} has unsafe ownership or permissions")


def run_root(path):
    if path.parent != TMP or not re.fullmatch(r"ad-r\.[A-Za-z0-9]{6,12}", path.name):
        raise Refusal("isolation: use a fresh /private/tmp/ad-r.XXXXXX directory")
    check_directory(path, "run root")
    if stat.S_IMODE(path.stat().st_mode) != 0o700:
        raise Refusal("isolation: run root must have mode 0700")
    return path


def inventory(home, writable=False):
    """Reject links, special files, embedded app containers and foreign owners."""
    def onerror(error):
        raise error

    for directory, dirs, files in os.walk(home, onerror=onerror):
        for name in sorted(dirs + files):
            path = Path(directory) / name
            info = path.lstat()
            directory_entry = stat.S_ISDIR(info.st_mode)
            regular = stat.S_ISREG(info.st_mode) and info.st_nlink == 1
            if protected(path) or info.st_uid != os.geteuid() or not (regular or directory_entry):
                raise Refusal(f"isolation: unsafe input entry {path.relative_to(home)}")
            if writable and info.st_mode & 0o022:
                raise Refusal(f"isolation: shared writable input entry {path.relative_to(home)}")
            if regular:
                yield path, info


def input_digest(home):
    digest = hashlib.sha256()
    byte_count = 0
    file_count = 0
    for path, info in sorted(inventory(home, writable=True)):
        key = json.dumps([str(path.relative_to(home)), sha256(path), info.st_size,
                          info.st_mtime_ns, stat.S_IMODE(info.st_mode)], ensure_ascii=True)
        digest.update(key.encode("ascii") + b"\n")
        byte_count += info.st_size
        file_count += 1
    return {"sha256": digest.hexdigest(), "files": file_count, "bytes": byte_count}


def no_runtime(home):
    state = home / ".agentdeck"
    for name in (*STATE_LOCKS, ".scan-runtime-parent"):
        if os.path.lexists(state / name):
            raise Polluted(f"same_root_runtime_or_transient_state:{name}")
    maintenance = state / "scan-maintenance.lock"
    if maintenance.exists():
        fd = os.open(maintenance, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as error:
            raise Polluted("same_root_runtime:scan-maintenance.lock") from error
        finally:
            os.close(fd)


@contextmanager
def exclusive():
    # Keep one stable inode for this account. Unlinking it could admit a second
    # runner while another process still has the old inode locked.
    lock = TMP / f"agentdeck-resident-control-{os.geteuid()}.lock"
    fd = os.open(lock, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
    try:
        info = os.fstat(fd)
        if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid()
                or info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o600):
            raise Refusal("isolation: unsafe control lock")
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as error:
            raise Polluted("another_control_run") from error
        yield
    finally:
        os.close(fd)


def isolated_env(root, home, work, tz):
    paths = {
        "HOME": home,
        "CFFIXED_USER_HOME": home,
        "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": work / "account",
        "AGENTDECK_STATE_DIR": home / ".agentdeck",
        "TMPDIR": work / "tmp",
        "CODEX_HOME": home / ".codex",
        "CLAUDE_CONFIG_DIR": home / ".claude",
        "XDG_CONFIG_HOME": home / ".config",
        "XDG_DATA_HOME": home / ".local/share",
        "XDG_STATE_HOME": home / ".local/state",
        "XDG_CACHE_HOME": home / ".cache",
        "GEMINI_CLI_HOME": home,
        "ZDOTDIR": home,
    }
    for label, path in paths.items():
        # Check before mkdir as well, including missing descendants of a symlink.
        if (not path.is_relative_to(root) or path == root or path.resolve() != path
                or protected(path)):
            raise Refusal(f"isolation: {label} escapes or aliases the run root")
        if label in {"AGENTDECK_ACCEPTANCE_ACCOUNT_HOME", "TMPDIR"}:
            path.mkdir(mode=0o700, parents=True, exist_ok=True)
        if path.exists():
            check_directory(path, label, root)
    for relative in (".gemini", ".agy", ".config/opencode", ".local/share/opencode",
                     "Library/Application Support"):
        path = home / relative
        if os.path.lexists(path):
            check_directory(path, relative, root)
    # A fallback under /tmp/ad-s-* would evade the private socket rule.
    if len(os.fsencode(paths["TMPDIR"] / "ad-s" / ("0" * 24) / "w")) >= 104:
        raise Refusal("isolation: private worker socket exceeds Darwin path limit")
    env = {key: str(value) for key, value in paths.items()}
    env.update(PATH="/usr/bin:/bin", LC_ALL="C", TZ=tz)
    return env


def sandbox(env, binary, worker_dir, account_home):
    p = json.dumps
    tools = " ".join(f"(literal {p(path)})" for path in SCHEMA_TOOLS)
    return f"""(version 1)
(allow default)
(deny file-write*)
(allow file-write* (subpath {p(env["AGENTDECK_STATE_DIR"])})
  (subpath {p(env["TMPDIR"])}) (subpath {p(env["AGENTDECK_ACCEPTANCE_ACCOUNT_HOME"])})
  (subpath {p(str(binary.parent / "traces"))}) (literal "/dev/null"))
(deny file-read* (subpath {p(str(binary.parent / "original-state"))}))
(deny file-read* (subpath {p(str(account_home))}) (subpath "/Users")
  (subpath "/Applications") (subpath "/Library/Group Containers")
  (subpath "/usr/local") (subpath "/opt/homebrew"))
(deny process-exec)
(allow process-exec (literal {p(str(binary))}) {tools})
(deny network*)
(allow network* (local unix-socket (subpath {p(str(worker_dir))})))
(allow network-outbound (remote unix-socket (subpath {p(str(worker_dir))})))
"""


def candidate(path, want_commit, want_sha, build, target, require_clean):
    if (not path.is_absolute() or path.resolve(strict=True) != path or protected(path)
            or not path.is_file() or not os.access(path, os.X_OK)):
        raise Refusal("candidate must be a physical, executable CLI file")
    account = Path(pwd.getpwuid(os.geteuid()).pw_dir).resolve()
    if path.is_relative_to(account) and (
            {part.casefold() for part in path.relative_to(account).parts} & {
                ".agentdeck", ".codex", ".claude", ".gemini", ".agy", ".local", "library"}):
        raise Refusal("candidate must be a build artifact outside account/client installation directories")
    shutil.copyfile(path, target)
    target.chmod(0o500)
    digest = sha256(target)
    if digest != want_sha:
        raise Refusal("candidate digest differs from the pinned SHA-256")
    data = target.read_bytes()
    marker = b"path\tgithub.com/kitdine/agent-deck/cmd/agentdeck\n"
    start_marker = bytes.fromhex("3077af0c9274080241e1c107e6d618e6")
    end_marker = bytes.fromhex("f932433186182072008242104116d8f2")
    header = data.find(b"\xff Go buildinf:")
    if data[:4] != b"\xcf\xfa\xed\xfe" or header < 0 or header + 32 > len(data) or not data[header + 15] & 2:
        raise Refusal("candidate is not a native AgentDeck Go CLI artifact")
    # Go's inline buildinfo header is followed by two varint-length strings.
    cursor = header + 32

    def encoded_string():
        nonlocal cursor
        length = 0
        for shift in range(0, 35, 7):
            if cursor >= len(data):
                break
            byte = data[cursor]
            cursor += 1
            length |= (byte & 127) << shift
            if byte < 128:
                end = cursor + length
                if end > len(data) or length > 64 * 1024:
                    break
                value = data[cursor:end]
                cursor = end
                return value
        raise Refusal("malformed Go build information")

    version, module = encoded_string(), encoded_string()
    if not module.startswith(start_marker + marker) or not module.endswith(end_marker):
        raise Refusal("candidate lacks AgentDeck CLI module build information")
    lines = module[16:-16].decode("utf-8").splitlines()
    settings = dict(row[6:].split("=", 1) for row in lines if row.startswith("build\t"))
    if (settings.get("vcs.revision") != want_commit or settings.get("GOOS") != "darwin"
            or "agentdeck_acceptance" not in re.split(r'[,\s"]+', settings.get("-tags", ""))):
        raise Refusal("candidate requires a matching embedded commit and agentdeck_acceptance build tag")
    if require_clean and settings.get("vcs.modified") != "false":
        raise Refusal("formal scenarios require a clean VCS build")
    return {"sha256": digest, "commit": want_commit, "build": build, "settings": settings,
            "go_version": version.decode("ascii"),
            "sqlite_module": next((line.split("\t")[2] for line in lines
                                   if line.startswith("dep\tmodernc.org/sqlite\t")), None)}


class Darwin:
    # sys/resource.h rusage_info_v6. Only fields with stable, documented units
    # are exported. ri_proc_start_abstime is used solely as a PID birth token.
    def __init__(self):
        self.lib = ctypes.CDLL("/usr/lib/libSystem.B.dylib", use_errno=True)
        self.lib.proc_pid_rusage.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_void_p]
        self.lib.proc_pidpath.argtypes = [ctypes.c_int, ctypes.c_void_p, ctypes.c_uint32]
        self.lib.mach_host_self.restype = ctypes.c_uint
        self.host = self.lib.mach_host_self()
        self.cpu_count = os.cpu_count() or 1
        self.energy_reason = ("darwin_x86_64_energy_counter_unavailable"
                              if os.uname().machine == "x86_64" else None)
        ratio = (ctypes.c_uint32 * 2)()
        if self.lib.mach_timebase_info(ctypes.byref(ratio)) != 0 or not all(ratio):
            raise Refusal("Darwin CPU timebase unavailable")
        self.timebase = tuple(ratio)
        own = self.raw_usage(os.getpid())
        if own is None:
            raise Refusal("Darwin sampler could not inspect its own CPU clock")
        self.cpu_unit = cpu_counter_unit(own[2] + own[3], time.process_time_ns(), self.timebase)
        self.lib.proc_listallpids.argtypes = [ctypes.c_void_p, ctypes.c_int]

    def raw_usage(self, pid):
        # Include the neural counters and all reserved words in the SDK's
        # current v6 ABI. The kernel writes the entire struct on success.
        raw = (ctypes.c_uint64 * 58)()
        if self.lib.proc_pid_rusage(pid, 6, ctypes.byref(raw)) != 0:
            error = ctypes.get_errno()
            if error == errno.ESRCH:
                return None
            raise OSError(error, f"proc_pid_rusage failed for owned PID {pid}")
        return raw

    def usage(self, pid):
        raw = self.raw_usage(pid)
        if raw is None:
            return None
        cpu, descendants = raw[2] + raw[3], raw[12] + raw[13]
        if self.cpu_unit == "mach_ticks":
            cpu, descendants = mach_ns(cpu, self.timebase), mach_ns(descendants, self.timebase)
        return raw[10], cpu, raw[8], raw[4], raw[5], raw[42], descendants, raw[11]

    def pids(self):
        # Independent of ps, including when the sampler's ps fails to start.
        count = self.lib.proc_listallpids(None, 0)
        if count <= 0:
            raise Refusal("Darwin PID enumeration failed")
        raw = (ctypes.c_int * (count + 64))()
        count = self.lib.proc_listallpids(raw, ctypes.sizeof(raw))
        if count <= 0 or count >= len(raw):
            raise Refusal("Darwin PID enumeration did not fit")
        return raw[:count]

    def path(self, pid):
        raw = ctypes.create_string_buffer(4096)
        size = self.lib.proc_pidpath(pid, raw, len(raw))
        return os.fsdecode(raw.value) if size > 0 else None

    def ticks(self):
        raw = (ctypes.c_uint32 * 4)()
        count = ctypes.c_uint(4)
        if self.lib.host_statistics(self.host, 3, ctypes.byref(raw),
                                    ctypes.byref(count)) != 0 or count.value != 4:
            raise Refusal("host CPU sampler failed")
        return tuple(raw)


def mach_ns(ticks, timebase):
    numerator, denominator = timebase
    return ticks * numerator // denominator


def cpu_counter_unit(counter, reference_ns, timebase):
    # Confirm the libproc ABI against the process CPU clock on this kernel.
    # Some counters are already in ns; applying a non-unity ratio twice
    # would bias both idle CPU and host pollution accounting.
    scaled = mach_ns(counter, timebase)
    raw_error = abs(counter - reference_ns)
    scaled_error = abs(scaled - reference_ns)
    if min(raw_error, scaled_error) > max(2_000_000, reference_ns * 0.15):
        raise Refusal("Darwin CPU counter disagrees with process CPU clock")
    return "mach_ticks" if scaled_error < raw_error else "nanoseconds"


def idle_percent(before, after):
    diff = [(now - prev) % (2**32) for prev, now in zip(before, after)]
    return 100 * diff[2] / sum(diff) if any(diff) else None


@contextmanager
def defer_interrupts():
    received = []
    previous = {value: signal.signal(value, lambda number, _frame: received.append(number))
                for value in STOP_SIGNALS}
    try:
        yield
    finally:
        for value, handler in previous.items():
            signal.signal(value, handler)
        if received:
            on_signal(received[0], None)


def note_exit(pid):
    with closing(select.kqueue()) as queue:
        event = select.kevent(pid, filter=select.KQ_FILTER_PROC,
                              flags=select.KQ_EV_ADD | select.KQ_EV_ONESHOT,
                              fflags=select.KQ_NOTE_EXIT)
        queue.control([event], 0)
        queue.control(None, 1)


class ExitObservation:
    def __init__(self, process):
        self.process = process
        self.done = threading.Event()
        self.reap_lock = threading.Lock()
        self.at = None
        self.method = None
        self.cpu_ns = None
        self.error = None
        threading.Thread(target=self.observe, daemon=True).start()

    def observe(self):
        try:
            try:
                note_exit(self.process.pid)
                self.at = time.monotonic()
                self.method = "kqueue_note_exit"
            except OSError:
                self.method = "wait4"
            # Nobody else reaps this PID, including the signal path. The
            # kernel keeps it allocated until wait4 returns its exit usage.
            while True:
                with self.reap_lock:
                    pid, status, usage = os.wait4(self.process.pid, os.WNOHANG)
                    if pid:
                        if self.at is None:
                            self.at = time.monotonic()
                        self.process.returncode = os.waitstatus_to_exitcode(status)
                        self.cpu_ns = round((usage.ru_utime + usage.ru_stime) * 1_000_000_000)
                        return
                time.sleep(0.002)
        except OSError as error:
            self.error = error
        finally:
            self.done.set()

    def send_signal(self, value):
        with self.reap_lock:
            if self.process.returncode is None and self.error is None:
                try:
                    os.kill(self.process.pid, value)
                except ProcessLookupError:
                    pass

    def wait(self, timeout):
        if not self.done.wait(timeout):
            raise subprocess.TimeoutExpired(self.process.args, timeout)
        if self.error is not None:
            raise self.error
        return self.process.returncode


class WorkerExit:
    def __init__(self, kernel, pid, birth):
        self.final_cpu_ns = None
        threading.Thread(target=self.observe, args=(kernel, pid, birth), daemon=True).start()

    def observe(self, kernel, pid, birth):
        try:
            if not (row := kernel.usage(pid)) or row[0] != birth:
                return
            note_exit(pid)
            row = kernel.usage(pid)
        except OSError:
            return
        if row is not None and row[0] == birth:
            self.final_cpu_ns = process_cpu_total(row)


def process_table(timeout=10):
    result = subprocess.run(["/usr/bin/time", "-p", "/bin/ps", "-axo",
                             "pid=,ppid=,pgid=,%cpu=,time=,ucomm="],
                            capture_output=True, text=True, errors="replace", check=True,
                            timeout=timeout, env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"})
    cpu = sum(float(value) for value in re.findall(r"^(?:user|sys) ([0-9.]+)$",
                                                 result.stderr, re.MULTILINE))
    return result.stdout, cpu


def ps_cpu_ns(value):
    days, sep, clock = value.partition("-")
    seconds = int(days) * 86400 if sep else 0
    elapsed = 0.0
    for part in (clock if sep else value).split(":"):
        elapsed = elapsed * 60 + float(part)
    return round((seconds + elapsed) * 1_000_000_000)


def process_rows(table):
    rows = {}
    for line in table.splitlines():
        pid, parent, group, cpu, clock, name = line.split(None, 5)
        rows[int(pid)] = (int(parent), int(group), float(cpu), name, ps_cpu_ns(clock))
    return rows


def security_scanners(rows, kernel):
    scanners = {}
    for pid, (_, _, cpu, name, cpu_ns) in rows.items():
        kind = name.strip().casefold()
        if kind == "syspolicyd":
            recognized = kernel.path(pid) == "/usr/libexec/syspolicyd"
        elif kind == "xprotectservice":
            path = (kernel.path(pid) or "").casefold()
            recognized = path.startswith((
                "/system/library/privateframeworks/xprotectframework.framework/",
                "/system/library/coreservices/xprotect.app/",
                "/library/apple/system/library/coreservices/xprotect.app/",
            )) and path.endswith("/xprotectservice.xpc/contents/macos/xprotectservice")
        else:
            continue
        if recognized:
            scanners[pid] = (kind, cpu, cpu_ns)
    return scanners


def scanner_cpu_delta(before, after):
    delta = {}
    for pid, (name, _, cpu) in after.items():
        previous = before.get(pid)
        # ps gives lifetime CPU. Do not charge a newly visible service's
        # lifetime to this interval if we could not observe its earlier value.
        if previous is not None and previous[0] == name and cpu >= previous[2]:
            delta[name] = delta.get(name, 0) + cpu - previous[2]
    return delta


def wait_for_scanner_quiet(kernel, process_limit):
    # Gate on observable CPU slope plus the unchanged single-process ceiling.
    # A timed-out ps collection shares the same wall-time budget as polling.
    started = time.monotonic()
    deadline = started + SCANNER_SETTLE_TIMEOUT
    quiet = observations = 0
    maximum = scanner_ns = None

    def observe():
        left = deadline - time.monotonic()
        if left <= 0:
            raise subprocess.TimeoutExpired("/bin/ps", 0)
        table, _ = process_table(min(10, left))
        return security_scanners(process_rows(table), kernel)

    try:
        previous = observe()
        then = time.monotonic()
        while quiet < 2 and time.monotonic() < deadline:
            time.sleep(min(SCANNER_SETTLE_INTERVAL, max(0, deadline - time.monotonic())))
            current = observe()
            now = time.monotonic()
            maximum = max((cpu for _, cpu, _ in current.values()), default=0)
            scanner_ns = sum(scanner_cpu_delta(previous, current).values())
            unknown_delta = any(pid not in previous or name != previous[pid][0] or cpu < previous[pid][2]
                                for pid, (name, _, cpu) in current.items())
            active = (unknown_delta or maximum >= process_limit or
                      scanner_ns * 100 > SCANNER_QUIET_CPU_PERCENT * (now - then) * 1_000_000_000)
            quiet = 0 if active else quiet + 1
            observations += 1
            then, previous = now, current
    except subprocess.TimeoutExpired:
        quiet = 0
    return {"status": "settled" if quiet >= 2 and time.monotonic() <= deadline else "timeout",
            "wait_ms": ms(time.monotonic() - started), "observations": observations,
            "quiet_intervals": quiet, "last_max_ps_cpu_percent": maximum,
            "last_scanner_cpu_ms": None if scanner_ns is None else scanner_ns / 1_000_000}


def process_cpu_total(row):
    # Own CPU plus waited descendants. A child still in the table is counted
    # until its CPU moves into this kernel counter or the parent's wait4.
    return row[1] + row[6]


class Tree:
    def __init__(self, kernel, binary, process_cpu, *, cold_scan=False):
        self.kernel = kernel
        self.cold_scan = cold_scan
        self.scanner_points = []
        self.binary = str(binary)
        self.process_cpu = process_cpu
        self.children = {}
        self.exits = {}
        self.launches = []
        self.worker_exits = {}
        self.orphan_cpu = {}
        self.owned = {}
        self.tree_samples = []
        self.host_samples = []
        self.pollution = set()
        self.host_before = None
        self.ps_cpu = 0
        self.phase = "preflight"
        self.stop = threading.Event()
        self.sampling_error = None

    def start(self, argv, env, cwd, log):
        with defer_interrupts():
            with log.open("wb") as output, log.with_suffix(".stderr").open("wb") as errors:
                process = subprocess.Popen(argv, env=env, cwd=cwd, stdin=subprocess.DEVNULL,
                                           stdout=output, stderr=errors, start_new_session=True)
            self.children[process.pid] = process
            observation = ExitObservation(process)
            self.exits[process.pid] = observation
            self.launches.append(observation)
        return process

    def snapshot(self, capture=True):
        started = time.monotonic()
        phase = self.phase
        table, ps_cpu = process_table()
        rows = process_rows(table)
        observed_scanners = security_scanners(rows, self.kernel) if capture else {}
        scanners = observed_scanners if self.cold_scan else {}
        seen = {pid for pid, child in self.children.copy().items()
                if pid in rows and rows[pid][0] == os.getpid() and child.returncode is None}
        # A detached T2 worker is identified by this exact private executable
        # path even after reparenting. Its descendants include schema tools.
        workers = {pid for pid in rows if self.kernel.path(pid) == self.binary}
        seen.update(workers)
        while True:
            more = {pid for pid, (parent, group, _, _, _) in rows.items()
                    if parent in seen or group in seen} - seen
            if not more:
                break
            seen.update(more)

        live = {}
        for pid in sorted(seen):
            usage = self.kernel.usage(pid)
            if usage is not None:
                self.owned[pid] = usage[0]
                live[pid] = usage
        if capture:
            monitors = {os.getpid()}
            while True:
                more = {pid for pid, (parent, _, _, _, _) in rows.items() if parent in monitors} - monitors
                if not more:
                    break
                monitors.update(more)
            foreign = sorted(((cpu, pid, name) for pid, (_, _, cpu, name, _) in rows.items()
                              if pid not in seen and pid not in monitors and pid not in scanners), reverse=True)
            now = time.monotonic()
            self.ps_cpu += ps_cpu
            self.tree_samples.append((now, live))
            if self.cold_scan:
                self.scanner_points.append((now, scanners))
            self.last_tree_cpu_ns = self.account_cpu(live, workers, rows)
            scanner_peaks = {}
            for kind, cpu, _ in observed_scanners.values():
                scanner_peaks[kind] = max(scanner_peaks.get(kind, 0), cpu)
            self.host_samples.append({
                "phase": phase, "end_phase": self.phase, "sample_duration_ms": ms(now - started),
                "max_foreign_cpu_percent": foreign[0][0] if foreign else 0,
                "security_scanner_ps_cpu_percent": scanner_peaks,
                "top_foreign": [{"pid": pid, "process": name, "cpu_percent": cpu}
                                for cpu, pid, name in foreign[:5] if cpu > 0],
                "tree_processes": len(live), "tree_rss_bytes": sum(row[2] for row in live.values()),
            })
            if foreign and foreign[0][0] >= self.process_cpu:
                self.pollution.add("other_process_cpu")
        return live

    def account_cpu(self, live, workers, rows):
        # Snapshot retired direct children once. wait4 includes those born and
        # reaped entirely between ps samples, and children they waited for.
        reaped = {}
        retired = 0
        for observer in self.launches.copy():
            if observer.done.is_set() and observer.cpu_ns is not None:
                reaped[observer.process.pid] = observer
                retired += observer.cpu_ns
        direct = self.exits.copy()
        for pid in (workers & live.keys()) - direct.keys():
            row = live[pid]
            identity = (pid, row[0])
            if identity not in self.worker_exits:
                self.worker_exits[identity] = WorkerExit(self.kernel, *identity)
            # A visible zombie whose known launcher just reaped can already
            # be included in the launcher's final accounting.
            parent = rows[pid][0]
            if identity in self.orphan_cpu or (parent not in live and not (row[7] and parent in direct)):
                self.orphan_cpu[identity] = process_cpu_total(row)

        total = retired
        for pid, row in live.items():
            launched = direct.get(pid)
            if launched is not None and reaped.get(pid) is launched:
                continue
            parent = rows[pid][0]
            if launched is None and row[7] and (parent in live or parent in direct):
                # Count a waited descendant on the parent. Dropping a zombie
                # until wait completes is safer than double-charging it.
                continue
            if (pid, row[0]) not in self.orphan_cpu:
                total += process_cpu_total(row)
        for identity, last in self.orphan_cpu.items():
            # A reparented worker cannot be included in the CLI's wait4.
            # Use the exit counter when Darwin keeps it observable.
            final = self.worker_exits[identity].final_cpu_ns
            total += max(last, final if final is not None else 0)
        return total

    def cpu_coverage(self):
        return {
            "wait4_children": sum(observer.cpu_ns is not None for observer in self.launches),
            "reparented_workers": len(self.orphan_cpu),
            "reparented_worker_final_counter_missing": sum(
                self.worker_exits[identity].final_cpu_ns is None for identity in self.orphan_cpu),
        }

    def sample(self, min_idle, *, final=False):
        self.snapshot()
        now = time.monotonic()
        ticks = self.kernel.ticks()
        own_cpu = time.process_time_ns() + round(self.ps_cpu * 1_000_000_000)
        scanners = self.scanner_points[-1][1] if self.cold_scan else {}
        if self.host_before is None:
            self.host_before = (now, ticks, own_cpu, self.last_tree_cpu_ns, scanners)
            return
        then, before, own_before, tree_before, scanner_before = self.host_before
        if now <= then or (not final and now - then < 0.2):
            return
        idle = idle_percent(before, ticks)
        if idle is None:
            if now - then > 3:
                raise Refusal("host CPU sampler did not advance for three seconds")
            return
        # The asynchronous ps and wait4 observations can overlap a reap.
        # Do not reset the charged watermark when a snapshot briefly misses
        # that CPU, or charge it again in the following window.
        tree_now = max(tree_before, self.last_tree_cpu_ns)
        self.host_before = (now, ticks, own_cpu, tree_now, scanners)
        capacity = (now - then) * self.kernel.cpu_count * 1_000_000_000
        tree_cpu = tree_now - tree_before
        scanner_cpu = sum(scanner_cpu_delta(scanner_before, scanners).values())
        accounted = 100 * (tree_cpu + scanner_cpu + own_cpu - own_before) / capacity
        external_idle = min(100, idle + accounted)
        self.host_samples[-1].update(host_idle_percent=idle,
                                     estimated_external_idle_percent=external_idle,
                                     accounted_cpu_percent=accounted,
                                     tree_cpu_accounted_ns=tree_cpu,
                                     cold_scanner_cpu_accounted_ns=scanner_cpu)
        if external_idle < min_idle:
            self.pollution.add("host_cpu_busy")

    def start_sampling(self, min_idle):
        def run():
            try:
                while not self.stop.is_set():
                    self.sample(min_idle)
                    self.stop.wait(0.12)
            except (OSError, Refusal, ValueError, subprocess.SubprocessError) as error:
                self.sampling_error = error

        self.sampler = threading.Thread(target=run, daemon=True)
        self.sampler.start()

    def check_sampler(self):
        if self.sampling_error is not None:
            raise Refusal(f"process sampling failed: {self.sampling_error}")

    def stop_sampling(self):
        self.stop.set()
        if hasattr(self, "sampler"):
            self.sampler.join()

    def signal_owned(self, pid, value):
        current = self.kernel.usage(pid)
        if current is not None and current[0] == self.owned.get(pid):
            try:
                os.kill(pid, value)
            except ProcessLookupError:
                pass

    def discover_detached(self):
        for pid in self.kernel.pids():
            if self.kernel.path(pid) == self.binary:
                usage = self.kernel.usage(pid)
                if usage is not None:
                    self.owned[pid] = usage[0]

    def close(self):
        # Make interrupts pending through cleanup and use previously recorded
        # identities before any fresh enumeration that could fail.
        with defer_interrupts():
            self.stop.set()
            discovery_error = None
            for value in (signal.SIGTERM, signal.SIGKILL):
                for observer in self.launches:
                    if not observer.done.is_set():
                        observer.send_signal(value)
                for pid in list(self.owned):
                    self.signal_owned(pid, value)
                self.stop_sampling()
                try:
                    self.snapshot(capture=False)
                except (OSError, ValueError, Refusal, subprocess.SubprocessError):
                    try:
                        self.discover_detached()
                    except (OSError, Refusal) as error:
                        discovery_error = error
                for pid in list(self.owned):
                    self.signal_owned(pid, value)
                if value == signal.SIGTERM:
                    time.sleep(0.05)
            for observer in self.launches:
                observer.wait(5)
            if discovery_error is not None:
                raise Refusal(f"unable to verify detached worker cleanup: {discovery_error}")


def sample_idle(samples, window_start, end, energy_reason=None):
    window = [(stamp, live) for stamp, live in samples if window_start <= stamp <= end]
    if len(window) < 2:
        raise Refusal("idle process-tree sampling produced fewer than two observations")
    # Deltas for the same instance only. A first/last observation across a
    # birth or death bounds coverage; report it with the raw observations.
    values = {pid: [] for _, live in window for pid in live}
    for stamp, live in window:
        for pid, row in live.items():
            values[pid].append((stamp, row))
    totals = [0, 0, 0]
    for readings in values.values():
        for (_, previous), (_, current) in zip(readings, readings[1:]):
            if previous[0] == current[0]:
                for i, index in enumerate((1, 3, 4)):
                    totals[i] += max(0, current[index] - previous[index])
    wall = window[-1][0] - window[0][0]
    return {
        "observations": len(window),
        "duration_ms": ms(wall),
        "cpu_ms": totals[0] / 1_000_000,
        "peak_rss_bytes": max(sum(row[2] for row in live.values()) for _, live in window),
        "package_idle_wakeups_s": totals[1] / wall,
        "interrupt_wakeups_s": totals[2] / wall,
        "energy_nj": None,
        "energy_missing_reason": D4_ENERGY["reason"],
        "energy_platform_reason": energy_reason,
        "pid_counts": [len(live) for _, live in window],
    }


# Only product-owned enum values may cross the diagnostics boundary.
READ_WARNING_CODES = frozenset({
    "health_unavailable", "provider_candidates_unavailable", "provider_unavailable",
    "sessions_close_failed", "sessions_unavailable", "source_coverage_partial",
    "source_coverage_unknown", "source_update_pending", "state_close_failed",
    "subscription_unavailable", "usage_unavailable", "work_signals_unavailable",
    "state_missing", "state_unavailable", "generation_unavailable", "generation_changed",
})
TODAY_ONLY_WARNINGS = {"sessions_unavailable", "work_signals_unavailable", "health_unavailable"}
COVERAGE_STATES = {"complete", "partial", "update_pending", "unknown"}


def warning_diagnostics(warnings):
    if not isinstance(warnings, list):
        warnings = []
    codes = sorted({code for code in warnings if isinstance(code, str) and code in READ_WARNING_CODES})
    return {"warning_codes": codes,
            "unrecognized_warning_count": sum(not isinstance(code, str) or code not in READ_WARNING_CODES
                                              for code in warnings)}


def object_fields(value):
    return value if isinstance(value, dict) else {}


def serving_shape(snapshot):
    snapshot = object_fields(snapshot)
    header, payload = object_fields(snapshot.get("header")), object_fields(snapshot.get("payload"))
    state = {}
    for domain in ("usage", "session"):
        coverage = object_fields(header.get(f"{domain}_coverage")).get("state")
        state[f"{domain}_coverage"] = coverage if isinstance(coverage, str) and coverage in COVERAGE_STATES else None
    freshness = header.get("freshness")
    prepared = header.get("session_prepared")
    partial = payload.get("partial")
    return {"freshness": freshness if freshness in ("current", "stale") else None,
            "session_prepared": prepared if isinstance(prepared, bool) else None,
            "partial": partial if isinstance(partial, bool) else None,
            **state, **warning_diagnostics(payload.get("warnings"))}


def fully_prepared(shape):
    return (shape["session_prepared"] is True and shape["partial"] is False
            and shape["freshness"] == "current"
            and shape["usage_coverage"] == shape["session_coverage"] == "complete")


def publication_id(snapshot):
    # Used for in-process matching only. Never put an ID into public evidence.
    identifier = object_fields(object_fields(snapshot).get("header")).get("publication_id")
    return identifier if isinstance(identifier, str) and re.fullmatch(r"[a-f0-9]{32}", identifier) else None


def read_diagnostics(label, envelope, publication_ids):
    result = {"read": label, **warning_diagnostics(envelope.get("warnings"))}
    data = object_fields(envelope.get("data"))
    if label == "serving_v2":
        result.update(serving_shape(data))
        result.update(warning_diagnostics(envelope.get("warnings")))
        reply_id = publication_id(data)
        match = publication_ids.index(reply_id) + 1 if reply_id and reply_id in publication_ids else None
        result["round_publication_index"] = match
        if match:
            result["observed_path"] = "published_snapshot_read"
        elif TODAY_ONLY_WARNINGS.issubset(result["warning_codes"]) and result["session_prepared"] is False:
            result["observed_path"] = "today_only_fallback"
        else:
            result["observed_path"] = "unmatched_serving_read"
    elif label == "snapshot_v1":
        for domain in ("usage", "sessions"):
            available = object_fields(data.get(domain)).get("available")
            result[f"{domain}_available"] = available if isinstance(available, bool) else None
    elif label == "session_scope_batch":
        views = data.get("views")
        if isinstance(views, list):
            result["view_count"] = len(views)
            result["unavailable_view_count"] = sum(isinstance(view, dict) and view.get("available") is False
                                                   for view in views)
    return result


class PartialRead(Refusal):
    def __init__(self, label, envelope, publication_ids):
        super().__init__(f"{label}: partial read envelope")
        self.diagnostics = read_diagnostics(label, envelope, publication_ids)


def check_read(label, value, publication_ids):
    if value.get("command") != READ_COMMANDS[label]:
        raise Refusal(f"{label}: unexpected read envelope")
    if value.get("partial"):
        raise PartialRead(label, value, publication_ids)


def failure_signature(path):
    # No CLI payload or paths leave the root. A known error class is enough
    # to distinguish an OS sandbox refusal, a wire issue or startup failure.
    with path.with_suffix(".stderr").open("rb") as stream:
        stderr = stream.read(16384).lower()
    for text, code in ((b"operation not permitted", "permission"),
                       (b"permission denied", "permission"),
                       (b"unknown command", "unknown_command"),
                       (b"read-only", "read_only"),
                       (b"timeout", "timeout"),
                       (b"ownership", "ownership")):
        if text in stderr:
            return code
    return "other_stderr" if stderr else "no_stderr"


def terminal(path, started, exit_observation, timeout, publication_ids=None, diagnostic=None):
    """Follow real T2 bootstrap NDJSON, recording first publication and terminal."""
    first = None
    terminal_at = None
    result = None
    publications = []
    if diagnostic is None:
        diagnostic = {}
    diagnostic.update(publications=publications, publication_count=0,
                      terminal_received=False, completed=False)

    def read_available(stream):
        nonlocal first, terminal_at, result
        while True:
            offset = stream.tell()
            line = stream.readline()
            if not line.endswith(b"\n"):
                stream.seek(offset)
                return
            event = json.loads(line)
            if event.get("schema_version") != 2 or event.get("command") != "desktop.bootstrap":
                raise Refusal("unexpected bootstrap stream schema")
            if event["type"] == "publication":
                observed = time.monotonic()
                if first is None:
                    first = observed
                snapshot = event["data"]
                publications.append({"elapsed_ms": ms(observed - started), **serving_shape(snapshot)})
                diagnostic["publication_count"] = len(publications)
                if publication_ids is not None:
                    publication_ids.append(publication_id(snapshot))
            if event["type"] == "terminal":
                if result is not None:
                    raise Refusal("duplicate bootstrap terminal")
                result, terminal_at = event["data"], time.monotonic()
                diagnostic["terminal_received"] = True

    with path.open("rb") as stream:
        while not exit_observation.done.wait(0.002):
            read_available(stream)
            if time.monotonic() - started > timeout:
                raise Refusal("bootstrap timed out")
        read_available(stream)
    status = exit_observation.process.returncode
    if result is None:
        raise Refusal(f"{path.stem} has no round terminal (exit {status}, "
                      f"{failure_signature(path)})")
    domains = {domain: {"state": result[domain].get("state"),
                        "error_code": result[domain].get("error_code")}
               for domain in ("usage", "session")}
    completed = status == 0 and all(value["state"] == "completed"
                                               for value in domains.values())
    diagnostic["completed"] = completed
    if not completed:
        raise IncompleteRefresh(f"{path.stem} did not complete: {domains}")
    return {"terminal_ms": ms(terminal_at - started), "domains": domains,
            "first_publication_ms": ms(first - started) if first is not None else None,
            "exit_ms": ms(exit_observation.at - started), "exit_observer": exit_observation.method,
            "stages": result["stages"], "publication_count": len(publications),
            "publications": publications, "completed": completed}


def lock_owner(path):
    try:
        with path.open("rb") as stream:
            token = stream.read(80).strip()
    except FileNotFoundError:
        return None
    match = re.fullmatch(rb"v1:([1-9][0-9]*):[a-f0-9]{32}", token)
    if match is None:
        raise Polluted("same_root_runtime:unknown_scan_lock_owner")
    return int(match[1])


@contextmanager
def sqlite_blockers(state):
    with ExitStack() as scope:
        opened = []
        for name in ("agentdeck.sqlite3", "sessions.sqlite3"):
            path = state / name
            connection = sqlite3.connect(path.as_uri() + "?mode=rw", uri=True, timeout=0)
            scope.callback(connection.close)
            mode = connection.execute("PRAGMA journal_mode").fetchone()[0]
            if mode != "wal":
                raise Refusal("contention input is not in WAL mode")
            try:
                connection.execute("BEGIN IMMEDIATE")
            except sqlite3.OperationalError as error:
                if error.sqlite_errorcode & 255 in (sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED):
                    raise Polluted("same_root_runtime:sqlite_writer") from error
                raise
            opened.append(connection)
        yield opened


def trace_metrics(directory):
    spans = {}
    incomplete = 0
    files = 0
    for path in sorted(directory.glob("*.jsonl")):
        files += 1
        with path.open("rb") as stream:
            try:
                fcntl.flock(stream, fcntl.LOCK_SH | fcntl.LOCK_NB)
            except BlockingIOError as error:
                raise Refusal("T2 perftrace still owned by a running writer") from error
            header = stream.readline()
            if not header:
                if directory.name != "cancel":
                    raise Refusal(f"{directory.name}: missing perftrace header")
                # Keep a missing trace distinct from a zero-event trace.
                # Lock and client exit timings are observed externally.
                incomplete += 1
                continue
            role = json.loads(header)["role"]
            for line in stream:
                event = json.loads(line)
                if event["stage"] in {"usage.publication_wait", "publication.commit", "ingest.read",
                                      "scan.end", "usage.publication", "scan.discovery"}:
                    spans.setdefault(role + "/" + event["stage"], []).append(event)
    if not files:
        raise Refusal(f"{directory.name}: no perftrace produced")
    return {"files": files, "incomplete": incomplete, "spans": spans}


def wait_for(test, tree, args, failure, timeout=None):
    until = time.monotonic() + (args.timeout if timeout is None else timeout)
    while True:
        if time.monotonic() >= until:
            raise Refusal(failure)
        value = test()
        if value:
            return value
        if tree is not None:
            tree.check_sampler()
        time.sleep(0.005)


def latest_progress(path):
    with path.open("rb") as stream:
        stream.seek(max(0, path.stat().st_size - 8192))
        tail = stream.read().split(b"\n")
    for line in reversed(tail[:-1]):
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if (event.get("command") == "desktop.bootstrap" and event.get("schema_version") == 2
                and event.get("type") == "progress"):
            data = event["data"]
            return {"stage": data.get("stage"), "sequence": data.get("sequence"),
                    "usage": data.get("usage", {}).get("state"),
                    "session": data.get("session", {}).get("state")}
    return None


def quiesce(tree, args):
    requested = time.monotonic()
    wait_for(lambda: tree.tree_samples and tree.tree_samples[-1][0] >= requested
             and not tree.tree_samples[-1][1], tree, args, "owned CLI tree did not quiesce")


def cancel_under_contention(tree, start_scan, home, args):
    lock = home / ".agentdeck/scan.lock"
    quiesce(tree, args)
    with sqlite_blockers(lock.parent):
        process, log, _ = start_scan("cancel")
        observation = tree.exits[process.pid]

        def running_under_lock():
            if observation.done.is_set():
                raise Refusal("cancel: CLI exited before contention was observed")
            owner = lock_owner(lock)
            if owner is None:
                return False
            if tree.kernel.path(owner) != tree.binary:
                if lock_owner(lock) != owner:
                    return False
                raise Polluted("same_root_runtime:foreign_scan_lock")
            return owner

        owner = wait_for(running_under_lock, tree, args, "owned scan lock was not observed")
        seen = time.monotonic()
        time.sleep(args.hold_ms / 1_000)
        def active_progress():
            if lock_owner(lock) != owner or observation.done.is_set():
                raise Refusal("cancel: scan did not stay active behind the blockers")
            progress = latest_progress(log)
            return progress if progress and progress["stage"] in {"checking", "importing", "statistics"} else None

        progress = wait_for(active_progress, tree, args, "cancel: no active T2 progress behind blockers")
        cancelled = time.monotonic()
        observation.send_signal(signal.SIGTERM)

        def released():
            current = lock_owner(lock)
            if current not in (owner, None):
                raise Polluted("same_root_runtime:scan_lock_owner_changed")
            return current is None

        wait_for(released, tree, args, "scan lock did not release after cancelling")
        unlocked = time.monotonic()
        remaining = max(0, args.timeout - (unlocked - cancelled))
        status = observation.wait(remaining)
        if status == 0:
            raise Refusal("cancel probe unexpectedly completed successfully")
        return {"blocker_overlap_ms": ms(cancelled - seen),
                "cancel_to_scan_lock_release_ms": ms(unlocked - cancelled),
                "cancel_to_cli_exit_ms": ms(observation.at - cancelled),
                "cli_exit_status": status, "exit_observer": observation.method,
                "signal": "SIGTERM", "latest_progress_at_cancel": progress,
                "sqlite_lock_wait_proven": False}


@contextmanager
def restored_inputs(args, home, original):
    state = home / ".agentdeck"
    try:
        if original.exists():
            shutil.copytree(original, state, copy_function=shutil.copy2)
        if input_digest(home) != args.input_identity:
            raise Refusal("restored input differs from the frozen input")
        no_runtime(home)
        yield
    finally:
        with defer_interrupts():
            if state.exists():
                shutil.rmtree(state)


@contextmanager
def appended_source(args, home):
    if args.append is None:
        yield
        return
    source = home / args.append
    if not source.is_file() or source.resolve() != source:
        raise Refusal("single-source target is absent or is not physical")
    with source.open("r+b") as stream:
        info = os.fstat(stream.fileno())
        stream.seek(0, os.SEEK_END)
        try:
            stream.write(args.delta)
            stream.flush()
            yield
        finally:
            with defer_interrupts():
                stream.truncate(info.st_size)
                stream.flush()
                os.utime(source, ns=(info.st_atime_ns, info.st_mtime_ns))


def clone_for_cold_start(binary, target):
    # cp -c requests APFS copy-on-write, falling back to a physical copy if
    # cloning is unavailable. Either way this has a new executable inode.
    command("/bin/cp", "-c", str(binary), str(target))
    if binary.samefile(target):
        raise Refusal("cold-start executable aliases the candidate")
    target.chmod(0o500)


def version_execution(tree, command_line, env, home, log, timeout):
    started = time.monotonic()
    process = tree.start(command_line + ["--version"], env, home, log)
    observed = tree.exits[process.pid]
    if observed.wait(timeout) != 0 or not log.stat().st_size:
        raise Refusal("CLI startup probe failed")
    return ms(observed.at - started)


def scanner_window(points):
    totals = {"syspolicyd": 0, "xprotectservice": 0}
    peak = {"syspolicyd": 0, "xprotectservice": 0}
    for (_, before), (_, after) in zip(points, points[1:]):
        for name, value in scanner_cpu_delta(before, after).items():
            totals[name] += value
    for _, scanners in points:
        for name, cpu, _ in scanners.values():
            peak[name] = max(peak[name], cpu)
    return {
        "elapsed_ms": ms(points[-1][0] - points[0][0]) if len(points) >= 2 else None,
        "cpu_ms": {name: value / 1_000_000 if len(points) >= 2 else None for name, value in totals.items()},
        "peak_ps_cpu_percent": peak,
    }


def power_state():
    output = command("/usr/bin/pmset", "-g", "batt")
    source = re.search(r"^Now drawing from '([^']+)'", output)
    mode = re.search(r"^\s*lowpowermode\s+(\S+)", command("/usr/bin/pmset", "-g"), re.MULTILINE)
    return {"source": source[1] if source else None, "low_power_mode": mode[1] if mode else None}


def power_pollution(pollution, initial, before, after):
    if initial != before or before != after:
        pollution.add("power_state_changed")
    sources = {before["source"], after["source"]}
    if "Battery Power" in sources:
        pollution.add("battery_power")
    if sources - {"AC Power", "Battery Power"}:
        pollution.add("power_source_unknown")


def run_cold_phase(args, work, home, binary, kernel, env, initial_power, foreground):
    samples = []
    failed = 0
    eligible = 0
    for index in range(1, args.cold_attempts + 1) if args.cold_samples else ():
        if eligible >= args.cold_samples:
            break
        cold_binary = work / f"cold-executable-{index}"
        tree = None
        try:
            clone_for_cold_start(binary, cold_binary)
            before = wait_for_scanner_quiet(kernel, args.max_foreign_cpu)
            sample = {"attempt": index, "scanner_settle_before": before}
            if before["status"] != "settled":
                sample.update(eligibility="polluted", pollution=["scanner_busy_before_cold"])
            else:
                power_before = power_state()
                tree = Tree(kernel, cold_binary, args.max_foreign_cpu, cold_scan=True)
                tree.phase = "cold"
                tree.sample(args.min_idle)
                baseline = tree.host_samples[-1].get("security_scanner_ps_cpu_percent", {})
                if max(baseline.values(), default=0) >= args.max_foreign_cpu:
                    tree.pollution.add("scanner_busy_at_cold_launch")
                tree.start_sampling(args.min_idle)
                first_exec = version_execution(tree, foreground(cold_binary), env, home,
                                               work / f"cold-{index}.json", args.timeout)
                tree.stop_sampling()
                tree.check_sampler()
                tree.sample(args.min_idle, final=True)
                if not any("host_idle_percent" in row for row in tree.host_samples):
                    tree.pollution.add("insufficient_cold_host_observations")
                power_pollution(tree.pollution, initial_power, power_before, power_state())
                after = wait_for_scanner_quiet(kernel, args.max_foreign_cpu)
                if after["status"] != "settled":
                    tree.pollution.add("scanner_settle_timeout_after_cold")
                sample.update(first_exec_ms=first_exec, scanner_window=scanner_window(tree.scanner_points),
                              scanner_settle_after=after, host_samples=tree.host_samples,
                              eligibility="polluted" if tree.pollution else "eligible",
                              pollution=sorted(tree.pollution))
        except Interrupted:
            raise
        except (OSError, ValueError, Refusal, subprocess.SubprocessError) as error:
            sample = {"attempt": index, "eligibility": "failed", "error": str(error)}
            failed += 1
        finally:
            if tree is not None:
                tree.close()
            cold_binary.unlink(missing_ok=True)
        emit("cold_sample", **sample)
        samples.append({key: value for key, value in sample.items()
                        if key in {"attempt", "eligibility", "first_exec_ms"}})
        eligible += int(sample["eligibility"] == "eligible")
    return cold_distribution(samples, args.cold_samples), failed


def prepare_warm_phase(args, work, home, binary, kernel, env, foreground):
    # A fresh shared executable has the same first-exec scan. Prime it
    # outside every timed load trial, then require observable quiet again.
    tree = Tree(kernel, binary, args.max_foreign_cpu)
    try:
        version_execution(tree, foreground(binary), env, home, work / "version-prime.json", args.timeout)
    finally:
        tree.close()
    return wait_for_scanner_quiet(kernel, args.max_foreign_cpu)


@contextmanager
def prepare_trial_state(args, trial, home, binary, kernel, env, foreground, evidence):
    expected = ("ready" if args.scenario.startswith("ready-") else
                "unready" if args.scenario.startswith("unready-") else None)
    if expected is None:
        # Never prewarm the upgrade seed with the candidate: that would
        # consume the measured migration.
        with appended_source(args, home):
            yield
        return

    state = home / ".agentdeck"
    cache = state / "desktop-serving-snapshot.json"
    prewarm_diagnostic = {}
    evidence.update(expected=expected, status="verifying", prewarm=prewarm_diagnostic)
    tree = Tree(kernel, binary, args.max_foreign_cpu)
    warmed_ids = []
    try:
        log = trial / "untimed-state-prewarm.ndjson"
        started = time.monotonic()
        proc = tree.start(foreground + ["--format", "ndjson", "desktop", "bootstrap"], env, home, log)
        warmed = terminal(log, started, tree.exits[proc.pid], args.timeout, warmed_ids, prewarm_diagnostic)
        if not warmed_ids or not warmed_ids[-1] or not fully_prepared(warmed["publications"][-1]):
            raise Refusal("untimed prewarm did not emit a fully prepared publication")
        # Don't replace the sampled state while its prep worker is alive.
        wait_for(lambda: not os.path.lexists(state / "scan.lock") and not tree.snapshot(capture=False),
                 None, args, "untimed prewarm worker did not drain")
        if expected == "unready":
            cache.unlink()
        with appended_source(args, home):
            log = trial / "untimed-readiness.json"
            proc = tree.start(foreground + ["--format", "json", *READS["serving_v2"]], env, home, log)
            if tree.exits[proc.pid].wait(args.timeout) != 0:
                raise Refusal("untimed readiness read failed")
            envelope = json.loads(log.read_bytes())
            if envelope.get("command") != READ_COMMANDS["serving_v2"]:
                raise Refusal("unexpected untimed readiness envelope")
            diagnostics = read_diagnostics("serving_v2", envelope, warmed_ids)
            same_publication = diagnostics["round_publication_index"] == len(warmed_ids)
            evidence.update(read=diagnostics, matches_prewarm_publication=same_publication)
            if expected == "ready":
                valid = same_publication and not envelope.get("partial") and fully_prepared(diagnostics)
            else:
                valid = (not os.path.lexists(cache) and envelope.get("partial") is True
                         and diagnostics["observed_path"] == "today_only_fallback")
            if not valid:
                raise Refusal(f"{expected} preflight did not verify the requested serving path")
            evidence["status"] = "verified"
            recovery = wait_for_scanner_quiet(kernel, args.max_foreign_cpu)
            evidence["scanner_settle_after_prewarm"] = recovery
            if recovery["status"] != "settled":
                raise Polluted("scanner_settle_timeout_after_state_prewarm")
            yield
    finally:
        tree.close()


def check_measured_ready(scenario, refresh):
    if scenario.startswith("ready-"):
        publications = refresh["publications"]
        if len(publications) != 1 or not fully_prepared(publications[0]):
            raise Refusal("ready round did not take the final-only prepared publication path")


def process_trials(args, work, home, original, binary, kernel, env, initial_power):
    account = Path(pwd.getpwuid(os.geteuid()).pw_dir).resolve()
    worker_dir = Path(env["TMPDIR"]) / "ad-s"

    def foreground(executable):
        return ["/usr/bin/sandbox-exec", "-p", sandbox(env, executable, worker_dir, account),
                str(executable), "--state-dir", env["AGENTDECK_STATE_DIR"]]

    warm_foreground = foreground(binary)
    (work / "traces").mkdir(mode=0o700)
    data = []
    rejected = 0
    failed = 0
    eligible = 0
    refresh_counts = {"completed": 0, "incomplete": 0}
    cancel_release = []
    cold, cold_failed = run_cold_phase(args, work, home, binary, kernel, env, initial_power, foreground)
    # Do not start the warm primer on an already-busy scanner, or start
    # load while work triggered by the primer is still observable.
    before_prime = wait_for_scanner_quiet(kernel, args.max_foreign_cpu)
    settled = before_prime
    if before_prime["status"] == "settled":
        settled = prepare_warm_phase(args, work, home, binary, kernel, env, foreground)
    load_ready = settled["status"] == "settled"
    emit("load_preflight", scanner_settle_before_prime=before_prime,
         scanner_settle_after_prime=settled if before_prime["status"] == "settled" else None,
         status="ready" if load_ready else "skipped_scanner_not_quiet")
    for index in range(1, args.trials + 1) if load_ready else ():
        phase = "restore"
        readiness = {}
        round_sample = None
        round_diagnostic = {}
        publication_ids = []
        try:
            with restored_inputs(args, home, original), ExitStack() as preparation:
                phase = "readiness"
                trial = work / f"trial-{index}"
                trial.mkdir(mode=0o700)
                preparation.enter_context(prepare_trial_state(args, trial, home, binary, kernel, env,
                                                               warm_foreground, readiness))
                phase = "preflight"
                tree = Tree(kernel, binary, args.max_foreign_cpu)
                trace_root = work / "traces" / f"trial-{index}"
                trace_root.mkdir(mode=0o700)
                try:
                    before_power = power_state()

                    def launch(label, arguments, traced=False):
                        log = trial / f"{label}.json"
                        child_env = env
                        if traced:
                            trace = trace_root / label
                            trace.mkdir(mode=0o700)
                            child_env = dict(env, AGENTDECK_PERF_OUT=str(trace))
                        started = time.monotonic()
                        process = tree.start(warm_foreground + list(arguments), child_env, home, log)
                        return process, log, started

                    def start_scan(label):
                        return launch(label, ("--format", "ndjson", "desktop", "bootstrap"), traced=True)

                    tree.start_sampling(args.min_idle)
                    wait_for(lambda: any("host_idle_percent" in row for row in tree.host_samples),
                             tree, args, "no host CPU observation before load", timeout=8)
                    emit("preflight", trial=index, power=before_power,
                         top_foreign=tree.host_samples[-1].get("top_foreign", []))
                    tree.phase = phase = "startup"
                    startup = {"warm_exec_ms": [
                        version_execution(tree, warm_foreground, env, home, trial / f"version-{n}.json",
                                          args.timeout) for n in range(args.reads)
                    ]}
                    tree.phase = phase = "round"
                    process, log, started = start_scan("round")
                    round_sample = terminal(log, started, tree.exits[process.pid], args.timeout,
                                            publication_ids, round_diagnostic)
                    refresh_counts["completed"] += 1
                    check_measured_ready(args.scenario, round_sample)
                    tree.phase = phase = "idle"
                    idle_start = time.monotonic()

                    def idle_window_ready():
                        points = [stamp for stamp, _ in tree.tree_samples if stamp >= idle_start]
                        return len(points) >= 2 and points[-1] - points[0] >= args.idle_seconds

                    wait_for(idle_window_ready, tree, args, "idle window timed out",
                             timeout=args.idle_seconds + 8)
                    idle = sample_idle(tree.tree_samples.copy(), idle_start, tree.tree_samples[-1][0],
                                       kernel.energy_reason)
                    tree.phase = phase = "reads"
                    reads = {}
                    for label, argv in READS.items():
                        latencies = []
                        for iteration in range(args.reads + 1):
                            process, log, started = launch(f"{label}-{iteration}", ("--format", "json", *argv))
                            observed = tree.exits[process.pid]
                            if observed.wait(args.timeout) != 0:
                                raise Refusal(f"{label}: CLI read failed")
                            elapsed = ms(observed.at - started)
                            value = json.loads(log.read_bytes())
                            check_read(label, value, publication_ids)
                            latencies.append(elapsed)
                            tree.check_sampler()
                        reads[label] = {"first_in_burst_ms": latencies[0], "repeat_ms": latencies[1:],
                                        "starts": len(latencies)}
                    tree.phase = phase = "contention"
                    cancel = cancel_under_contention(tree, start_scan, home, args)
                    tree.phase = phase = "exit"
                    quiesce(tree, args)
                    tree.stop_sampling()
                    tree.check_sampler()
                    final_power = power_state()
                    power_pollution(tree.pollution, initial_power, before_power, final_power)
                    trace = {label: trace_metrics(trace_root / label) for label in ("round", "cancel")}
                    waits = [event["dur"] / 1_000_000
                             for stage, events in trace["round"]["spans"].items()
                             if stage.endswith("/usage.publication_wait")
                             for event in events if "dur" in event]
                    eligibility = "polluted" if tree.pollution else "eligible"
                    sample = {"trial": index, "eligibility": eligibility,
                              "pollution": sorted(tree.pollution), "host_samples": tree.host_samples,
                              "cpu_accounting": tree.cpu_coverage(),
                              "startup": startup, "readiness": readiness,
                              "reads": reads, "refresh": round_sample, "idle": idle,
                              "locks": {"cancel": cancel, "write_wait": {
                                  "usage_publication_wait_ms": waits,
                                  "session_write_wait_ms": None,
                                  "session_write_wait_missing_reason": SESSION_WRITE_WAIT_MISSING}},
                              "trace": trace}
                finally:
                    tree.close()
            emit("sample", **sample)
            cancel_release.append({"trial": index, "eligibility": eligibility,
                                   "ms": cancel["cancel_to_scan_lock_release_ms"]})
            if eligibility == "polluted":
                rejected += 1
            else:
                eligible += 1
                # Keep the metric-bearing groups. summarize chooses their
                # numeric series; the raw publication trail is diagnostic.
                data.append({key: sample[key] for key in
                             ("eligibility", "startup", "refresh", "idle", "reads", "locks")})
        except Polluted as error:
            rejected += 1
            emit("sample", trial=index, eligibility="polluted", pollution=[str(error)], readiness=readiness)
        except Interrupted:
            raise
        except (OSError, ValueError, KeyError, Refusal, subprocess.SubprocessError) as error:
            if isinstance(error, IncompleteRefresh) and phase == "round":
                refresh_counts["incomplete"] += 1
            failed += 1
            evidence = {"readiness": readiness}
            if round_sample is not None:
                evidence["refresh"] = round_sample
            elif round_diagnostic:
                evidence["refresh"] = round_diagnostic
            if isinstance(error, PartialRead):
                evidence["read_diagnostics"] = error.diagnostics
            emit("sample", trial=index, eligibility="failed", phase=phase, error=str(error), **evidence)
        if args.target_eligible is not None and eligible >= args.target_eligible:
            break

    target = args.target_eligible or 1
    emit("summary", counts={"eligible": eligible, "polluted": rejected, "failed": failed},
         refresh_counts=refresh_counts, cancel_to_scan_lock_release_samples=cancel_release,
         target_eligible=target, power_end=power_state(), distributions=summarize(data),
         cold_startup=cold, cold_failed=cold_failed,
         load_status="executed" if load_ready else "skipped_scanner_not_quiet",
         load_sample_status="has_eligible_load_samples" if eligible else "no_eligible_load_samples",
         d4_write_wait=D4_WRITE_WAIT, d4_process_energy=D4_ENERGY)
    if failed or cold_failed:
        return 1
    return 0 if eligible >= target and cold["n"] >= args.cold_samples else 3


def cold_distribution(samples, requested):
    values = sorted(sample["first_exec_ms"] for sample in samples
                    if sample["eligibility"] == "eligible" and "first_exec_ms" in sample)
    complete = len(values) >= requested
    enough_for_p95 = complete and len(values) >= 2
    return {"definition": "first_exec_of_independent_executable_copy",
            "requested": requested, "attempted": len(samples),
            "observed": sum("first_exec_ms" in sample for sample in samples), "n": len(values),
            "status": ("disabled" if not requested else "insufficient_eligible_samples" if not complete
                       else "complete" if enough_for_p95 else "insufficient_for_p95"),
            "median_ms": statistics.median(values) if values else None,
            "p95_ms": values[math.ceil(0.95 * len(values)) - 1] if enough_for_p95 else None}


# The raw record also contains structured observations (including publication
# dictionaries). Only named measurement series enter numeric distributions.
SUMMARY_METRICS = {
    "startup": ("warm_exec_ms",),
    "refresh": ("first_publication_ms", "terminal_ms", "exit_ms", "publication_count"),
    "idle": ("observations", "duration_ms", "cpu_ms", "peak_rss_bytes",
             "package_idle_wakeups_s", "interrupt_wakeups_s", "energy_nj"),
    "cancel": ("blocker_overlap_ms", "cancel_to_scan_lock_release_ms", "cancel_to_cli_exit_ms"),
    "write_wait": ("usage_publication_wait_ms", "session_write_wait_ms"),
}
READ_METRICS = ("first_in_burst_ms", "repeat_ms", "starts")


def summarize(samples):
    def describe(values):
        known = sorted(v for v in values if v is not None)
        return {"n": len(known), "missing": len(values) - len(known),
                "median": statistics.median(known) if known else None,
                "p95": known[math.ceil(0.95 * len(known)) - 1] if known else None}

    series = {}
    for sample in samples:
        if sample["eligibility"] != "eligible":
            continue
        groups = {"startup": sample["startup"], "refresh": sample["refresh"],
                  "idle": sample["idle"], **sample["reads"], **sample["locks"]}
        for group, fields in groups.items():
            keys = SUMMARY_METRICS.get(group, READ_METRICS if group in sample["reads"] else ())
            for key in keys:
                if key not in fields:
                    continue
                value = fields[key]
                values = value if isinstance(value, list) else [value]
                if all(v is None or type(v) is int or (type(v) is float and math.isfinite(v)) for v in values):
                    series.setdefault(f"{group}.{key}", []).extend(values)
    return {name: describe(values) for name, values in series.items()}


@contextmanager
def private_work(root):
    work = Path(tempfile.mkdtemp(prefix="m.", dir=root))
    try:
        yield work
    finally:
        # A restore error or uncatchable interruption must leave the original
        # at its recovery path. Never remove that last copy automatically.
        with defer_interrupts():
            if not (work / "original-state").exists():
                shutil.rmtree(work)


def on_signal(number, _frame):
    raise Interrupted(f"interrupted by signal {number}")


def parse(argv):
    parser = argparse.ArgumentParser(prog="test-resident.sh control")
    parser.add_argument("--root", required=True, type=Path, help="private /private/tmp/ad-r.XXXXXX; input at input/home")
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--build", required=True, help="verbatim candidate build invocation")
    parser.add_argument("--scenario", required=True,
                        choices=("synthetic", "upgrade-first", "ready-zero", "ready-change",
                                 "unready-zero", "unready-change"))
    parser.add_argument("--append", type=Path, help="existing single source relative to input/home")
    parser.add_argument("--trials", type=int, default=11, help="maximum attempts")
    parser.add_argument("--target-eligible", type=int,
                        help="stop after this many eligible samples, up to --trials")
    parser.add_argument("--reads", type=int, default=5, help="extra warm reads per read path and trial")
    parser.add_argument("--cold-samples", type=int, help="requested eligible first executions on new copies")
    parser.add_argument("--cold-attempts", type=int, help="separate maximum attempt budget for cold starts")
    parser.add_argument("--idle-seconds", type=float, default=10)
    parser.add_argument("--hold-ms", type=int, default=150)
    parser.add_argument("--timeout", type=float, default=120)
    parser.add_argument("--min-idle", type=float, default=85, help="host pollution floor in percent")
    parser.add_argument("--max-foreign-cpu", type=float, default=75, help="single foreign process CPU percent")
    parser.add_argument("--tz", default="UTC")
    args = parser.parse_args(argv)
    if (not re.fullmatch(r"[a-f0-9]{40}", args.commit)
            or not re.fullmatch(r"[a-f0-9]{64}", args.sha256) or not args.build.strip()):
        parser.error("commit/build/sha256 must identify an exact candidate")
    if (args.trials < 1 or args.reads < 1 or not 0.25 <= args.idle_seconds <= 3_600
            or not 20 <= args.hold_ms <= 2_000 or not 2 <= args.timeout <= 3_600
            or not 0 < args.min_idle < 100 or not 0 < args.max_foreign_cpu <= 100):
        parser.error("invalid timing, sample-count or pollution setting")
    if args.cold_samples is None:
        args.cold_samples = min(11, args.trials)
    if args.cold_attempts is None:
        args.cold_attempts = math.ceil(args.cold_samples * 1.4)
    if not 0 <= args.cold_samples <= args.cold_attempts:
        parser.error("--cold-samples must be within --cold-attempts")
    if args.target_eligible is not None and not 1 <= args.target_eligible <= args.trials:
        parser.error("--target-eligible must be within the attempt budget")
    if not re.fullmatch(r"[A-Za-z0-9_+/-]+", args.tz) or ".." in args.tz:
        parser.error("invalid timezone")
    if args.scenario.endswith("-change") != (args.append is not None):
        parser.error("only change scenarios require --append and input/delta")
    if args.append is not None and (args.append.is_absolute() or ".." in args.append.parts
                                    or args.append.parts[:1] not in ((".codex",), (".claude",))):
        parser.error("--append must identify a relative Codex or Claude source")
    return args


def run(args, script):
    if sys.platform != "darwin":
        raise Refusal("macOS process accounting and sandbox required")
    root = run_root(args.root)
    entry = root / "input"
    home = entry / "home"
    check_directory(entry, "input directory", root)
    check_directory(home, "input HOME", root)
    if os.path.lexists(entry / "PARTIAL"):
        raise Refusal("isolation: incomplete corpus clone")
    with exclusive():
        if any(root.glob("m.*/original-state")):
            raise Polluted("previous_control_restore_pending")
        no_runtime(home)
        args.input_identity = input_digest(home)
        if args.append is not None:
            delta = entry / "delta"
            info = delta.lstat()
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_size > 16 * 1024 * 1024:
                raise Refusal("isolation: invalid input/delta")
            args.delta = delta.read_bytes()
            if not args.delta:
                raise Refusal("empty input/delta")
        state = home / ".agentdeck"
        cache = state / "desktop-serving-snapshot.json"
        if args.scenario.startswith("ready-") and not cache.is_file():
            raise Refusal("ready seed lacks a serving snapshot")
        if args.scenario.startswith("unready-") and cache.exists():
            raise Refusal("unready seed contains a serving snapshot")
        if args.scenario != "synthetic" and any(
                not (state / name).is_file() for name in ("agentdeck.sqlite3", "sessions.sqlite3")):
            raise Refusal("formal seed lacks one or both frozen databases")

        # Keep the fixture's source paths and file identities across trials.
        # Only the AgentDeck state is replaced and the optional append undone.
        with private_work(root) as work:
            binary = work / "agentdeck"
            identity = candidate(args.binary, args.commit, args.sha256, args.build, binary,
                                 require_clean=args.scenario != "synthetic")
            original = work / "original-state"
            try:
                if state.exists():
                    state.rename(original)
                env = isolated_env(root, home, work, args.tz)
                kernel = Darwin()
                power = power_state()
                emit("run", mode="control", scenario=args.scenario, candidate=identity,
                     input=args.input_identity, delta_sha256=hashlib.sha256(args.delta).hexdigest()
                     if args.append is not None else None,
                     machine=command("/usr/sbin/sysctl", "-n", "hw.model"),
                     os=command("/usr/bin/sw_vers", "-buildVersion"),
                     script_sha256=sha256(script), architecture=os.uname().machine,
                     logical_cpus=kernel.cpu_count,
                     memory_bytes=int(command("/usr/sbin/sysctl", "-n", "hw.memsize")),
                     power_start=power, sqlite_blocker_version=sqlite3.sqlite_version,
                     cpu_timebase=kernel.timebase, rusage_cpu_counter_unit=kernel.cpu_unit,
                     energy_missing_reason=D4_ENERGY["reason"], energy_platform_reason=kernel.energy_reason,
                     d4_process_energy=D4_ENERGY, d4_write_wait=D4_WRITE_WAIT,
                     clock={"interval": "monotonic", "timezone": args.tz,
                            "start_utc": datetime.now(timezone.utc).isoformat()},
                     plan={"trials": args.trials, "target_eligible": args.target_eligible,
                           "cold_samples": args.cold_samples, "cold_attempts": args.cold_attempts,
                           "scanner_settle_timeout_seconds": SCANNER_SETTLE_TIMEOUT,
                           "extra_warm_reads": args.reads,
                           "idle_seconds": args.idle_seconds, "hold_ms": args.hold_ms,
                           "min_idle_percent": args.min_idle, "foreign_cpu_percent": args.max_foreign_cpu,
                           "bootstrap_trace": "existing T2 CLI perftrace", "sqlite_blocker_mode": "WAL"})
                return process_trials(args, work, home, original, binary, kernel, env, power)
            finally:
                with defer_interrupts():
                    if original.exists():
                        if state.exists():
                            raise Refusal(f"isolation: original state retained for recovery at {original}")
                        original.rename(state)


def main(argv, script):
    for value in STOP_SIGNALS:
        signal.signal(value, on_signal)
    os.umask(0o077)
    try:
        return run(parse(argv), script)
    except Polluted as error:
        emit("refused", reason="polluted", pollution=[str(error)])
        return 3
    except (OSError, ValueError, Refusal, subprocess.SubprocessError) as error:
        emit("refused", reason="aborted", error=str(error))
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[2:], Path(sys.argv[1])))
PY
