#!/bin/bash
set -euo pipefail

mode=${1:-}
case "$mode" in
  control|lifecycle|handoff|compare) shift ;;
  *) printf 'usage: %s {control|lifecycle|handoff|compare} [options]\n' "$0" >&2; exit 2 ;;
esac

# Keep the shell entry portable to the system Bash. Python owns child
# lifetimes, monotonic timing, the Darwin resource sampler and JSON output.
python=${AGENTDECK_RESIDENT_PYTHON:-$(command -v python3 || true)}
case "$python" in /*) ;; *) printf '%s\n' 'an absolute Python 3.11+ path is required' >&2; exit 2 ;; esac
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
    printf '%s\n' 'a Python interpreter outside the Apple developer tool shims is required' >&2
    exit 2 ;;
esac
exec "$python" -I -B - "$0" "$mode" "$@" <<'PY'
import argparse
import base64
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
import plistlib
import pwd
import re
import shutil
import select
import signal
import sqlite3
import stat
import statistics
import struct
import subprocess
import sys
import tempfile
import threading
import time
import uuid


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


def entry_id(path):
    """Which entry this is, whatever its name: (volume, inode)."""
    info = os.lstat(path)
    return info.st_dev & 0xffffffff, info.st_ino


def rename(source, target, flags):
    libc = ctypes.CDLL("/usr/lib/libSystem.B.dylib", use_errno=True)
    if libc.renamex_np(os.fsencode(source), os.fsencode(target), ctypes.c_uint(flags)) != 0:
        error = ctypes.get_errno()
        raise OSError(error, os.strerror(error), str(target))


def rename_new(source, target):
    """A rename that never replaces what is at the target, not even an empty
    directory (RENAME_EXCL)."""
    rename(source, target, 4)


def rename_swap(one, other):
    """Two existing entries change places at once (RENAME_SWAP)."""
    rename(one, other, 2)


def remove_made(path, identity):
    """Removes a tree this run made, and nothing that took its place. It is
    moved aside first: what is then looked at is what is removed."""
    if not os.path.lexists(path):
        return
    aside = path.with_name(f"{path.name}.removing")
    if entry_id(path) == identity:
        rename_new(path, aside)
        if entry_id(aside) == identity:
            shutil.rmtree(aside)
            return
        rename_new(aside, path)
    raise Refusal(f"{path} is not what this run made; it was left alone")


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


def transient_state(state):
    """What is there only while something uses this state root."""
    return [name for name in (*STATE_LOCKS, ".scan-runtime-parent") if os.path.lexists(state / name)]


def lock_state(path):
    """"held" or "free" of a lock that the kernel keeps, or None without the
    file. That the file is there says nothing. For this moment it is taken, so
    it is asked only where a program that wants it waits for it."""
    try:
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        return None
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return "free"
    except BlockingIOError:
        return "held"
    finally:
        os.close(fd)


def no_runtime(home, state_name=".agentdeck"):
    state = home / state_name
    for name in transient_state(state):
        raise Polluted(f"same_root_runtime_or_transient_state:{name}")
    if lock_state(state / "scan-maintenance.lock") == "held":
        raise Polluted("same_root_runtime:scan-maintenance.lock")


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


def isolated_env(root, home, work, tz, state_name=".agentdeck"):
    paths = {
        "HOME": home,
        "CFFIXED_USER_HOME": home,
        "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": work / "account",
        "AGENTDECK_STATE_DIR": home / state_name,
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
  (subpath {p(str(Path(env["TMPDIR"]).parent / "traces"))}) (literal "/dev/null"))
(deny file-read* (subpath {p(str(Path(env["TMPDIR"]).parent / "original-state"))}))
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
    version, settings, lines = go_build(target.read_bytes(), "candidate")
    if (settings.get("vcs.revision") != want_commit or settings.get("GOOS") != "darwin"
            or "agentdeck_acceptance" not in re.split(r'[,\s"]+', settings.get("-tags", ""))):
        raise Refusal("candidate requires a matching embedded commit and agentdeck_acceptance build tag")
    if require_clean and settings.get("vcs.modified") != "false":
        raise Refusal("formal scenarios require a clean VCS build")
    return {"sha256": digest, "commit": want_commit, "build": build, "settings": settings,
            "go_version": version,
            "sqlite_module": next((line.split("\t")[2] for line in lines
                                   if line.startswith("dep\tmodernc.org/sqlite\t")), None)}


def go_build(data, label):
    """(Go version, build settings, lines) a native AgentDeck CLI carries."""
    marker = b"path\tgithub.com/kitdine/agent-deck/cmd/agentdeck\n"
    start_marker = bytes.fromhex("3077af0c9274080241e1c107e6d618e6")
    end_marker = bytes.fromhex("f932433186182072008242104116d8f2")
    header = data.find(b"\xff Go buildinf:")
    if data[:4] != b"\xcf\xfa\xed\xfe" or header < 0 or header + 32 > len(data) or not data[header + 15] & 2:
        raise Refusal(f"{label} is not a native AgentDeck Go CLI artifact")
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
        raise Refusal(f"{label} lacks AgentDeck CLI module build information")
    lines = module[16:-16].decode("utf-8").splitlines()
    settings = dict(row[6:].split("=", 1) for row in lines if row.startswith("build\t"))
    return version.decode("ascii"), settings, lines


class Darwin:
    # sys/resource.h rusage_info_v6. Only fields with stable, documented units
    # are exported. ri_proc_start_abstime is used solely as a PID birth token.
    def __init__(self):
        self.lib = ctypes.CDLL("/usr/lib/libSystem.B.dylib", use_errno=True)
        self.lib.proc_pid_rusage.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_void_p]
        self.lib.proc_pidinfo.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_uint64, ctypes.c_void_p, ctypes.c_int]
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
        for clock in (self.lib.mach_absolute_time, self.lib.mach_continuous_time):
            clock.restype = ctypes.c_uint64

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

    def identity(self, pid):
        """(number, parent's number, version, parent's version at the fork).
        The kernel gives no number and no version twice. A version changes
        with every exec. Both facts about the parent outlive it, but an exec
        after its end replaces the number by launchd's, not the version
        (PROC_PIDUNIQIDENTIFIERINFO)."""
        raw = (ctypes.c_uint64 * 7)()
        size = ctypes.sizeof(raw)
        if self.lib.proc_pidinfo(pid, 17, 0, raw, size) != size:
            return None
        return raw[2], raw[3], raw[4] & 0xffffffff, raw[4] >> 32

    def signal(self, pid, number, value):
        """Signals the process with this number, or nobody. The kernel itself
        compares PID and version while it holds the process, so a PID that
        changed hands in between is not hit."""
        for _ in range(10):
            process = self.identity(pid)
            if process is None or process[0] != number:
                return False
            token = (ctypes.c_uint32 * 8)()
            token[5], token[7] = pid, process[2]
            error = self.lib.proc_signal_with_audittoken(ctypes.byref(token), ctypes.c_int(value))
            if error != errno.ESRCH:
                return error == 0
            # It ended or called exec since. Look again.
        return False

    def image(self, pid):
        """(volume, inode) of the file mapped lowest: the main executable of a
        process that has not run yet (PROC_PIDREGIONPATHINFO)."""
        raw = ctypes.create_string_buffer(1272)
        if self.lib.proc_pidinfo(pid, 8, 0, raw, len(raw)) != len(raw):
            return None
        return struct.unpack_from("<I4xQ", raw, 96)

    def directory(self, pid):
        """The working directory (PROC_PIDVNODEPATHINFO)."""
        raw = ctypes.create_string_buffer(2352)
        if self.lib.proc_pidinfo(pid, 9, 0, raw, len(raw)) != len(raw):
            return None
        return os.fsdecode(raw.raw[152:1176].split(b"\0", 1)[0])

    def stopped(self, pid):
        """pbi_status is SSTOP (PROC_PIDTBSDINFO)."""
        raw = (ctypes.c_uint32 * 34)()
        return self.lib.proc_pidinfo(pid, 3, 0, raw, ctypes.sizeof(raw)) == ctypes.sizeof(raw) and raw[1] == 4

    def born(self, pid):
        """When it was forked, on the clock of time.monotonic()."""
        try:
            raw = self.raw_usage(pid)
        except OSError:
            # Such as ps, which runs as root.
            return None
        return None if raw is None else mach_ns(raw[10], self.timebase) / 1e9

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
            # An enclosing section keeps it until its own end.
            handler = previous[received[0]]
            (handler if callable(handler) else on_signal)(received[0], None)


def note_exit(pid):
    with closing(select.kqueue()) as queue:
        event = select.kevent(pid, filter=select.KQ_FILTER_PROC,
                              flags=select.KQ_EV_ADD | select.KQ_EV_ONESHOT,
                              fflags=select.KQ_NOTE_EXIT)
        queue.control([event], 0)
        queue.control(None, 1)


class Spawned:
    """What ExitObservation needs of a subprocess.Popen."""
    def __init__(self, argv, pid):
        self.args, self.pid, self.returncode = argv, pid, None


def spawn_suspended(argv, env, cwd, out, err):
    """A child in a session of its own that has not run one instruction yet.
    Nothing but its standard streams is handed down. SIGCONT lets it run."""
    libc = ctypes.CDLL("/usr/lib/libSystem.B.dylib", use_errno=True)

    def check(error):
        if error != 0:
            raise OSError(error, os.strerror(error), argv[0])

    def strings(values):
        return (ctypes.c_char_p * (len(values) + 1))(*map(os.fsencode, values), None)
    attributes, actions, pid = ctypes.c_void_p(), ctypes.c_void_p(), ctypes.c_int()
    every, none = ctypes.c_uint32(0xffffffff), ctypes.c_uint32(0)
    with ExitStack() as scope, open(os.devnull, "rb") as empty:
        check(libc.posix_spawnattr_init(ctypes.byref(attributes)))
        scope.callback(libc.posix_spawnattr_destroy, ctypes.byref(attributes))
        check(libc.posix_spawn_file_actions_init(ctypes.byref(actions)))
        scope.callback(libc.posix_spawn_file_actions_destroy, ctypes.byref(actions))
        check(libc.posix_spawnattr_setsigdefault(ctypes.byref(attributes), ctypes.byref(every)))
        check(libc.posix_spawnattr_setsigmask(ctypes.byref(attributes), ctypes.byref(none)))
        # SETSIGDEF, SETSIGMASK, START_SUSPENDED, SETSID, CLOEXEC_DEFAULT
        check(libc.posix_spawnattr_setflags(ctypes.byref(attributes), ctypes.c_short(0x04 | 0x08 | 0x80 | 0x400 | 0x4000)))
        for target, stream in enumerate((empty, out, err)):
            check(libc.posix_spawn_file_actions_adddup2(ctypes.byref(actions), stream.fileno(), target))
        check(libc.posix_spawn_file_actions_addchdir_np(ctypes.byref(actions), os.fsencode(cwd)))
        check(libc.posix_spawn(ctypes.byref(pid), os.fsencode(argv[0]), ctypes.byref(actions), ctypes.byref(attributes),
                               strings(argv), strings([f"{key}={value}" for key, value in env.items()])))
    return Spawned(argv, pid.value)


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

    def start(self, argv, env, cwd, log=None):
        with defer_interrupts(), ExitStack() as streams:
            pipe = subprocess.PIPE
            output = streams.enter_context(log.open("wb")) if log is not None else pipe
            errors = streams.enter_context(log.with_suffix(".stderr").open("wb")) if log is not None else pipe
            process = subprocess.Popen(argv, env=env, cwd=cwd,
                                       stdin=subprocess.DEVNULL if log is not None else pipe,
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
        # The number first: if the PID changes hands after it was read, the
        # birth differs or the kernel finds nobody with that number.
        process = self.kernel.identity(pid)
        current = self.kernel.usage(pid)
        if process is not None and current is not None and current[0] == self.owned.get(pid):
            self.kernel.signal(pid, process[0], value)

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
def sqlite_blockers(state, usage_only=False):
    with ExitStack() as scope:
        opened = []
        for name in (("agentdeck.sqlite3",) if usage_only else ("agentdeck.sqlite3", "sessions.sqlite3")):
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


def trace_metrics(directory, comparison=False):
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
                if comparison:
                    raise MissingComparison("trace:empty_file")
                if directory.name != "cancel":
                    raise Refusal(f"{directory.name}: missing perftrace header")
                # Keep a missing trace distinct from a zero-event trace.
                # Lock and client exit timings are observed externally.
                incomplete += 1
                continue
            metadata = json.loads(header)
            role = metadata["role"]
            if comparison and (metadata.get("v") != 1 or metadata.get("clock") != "CLOCK_UPTIME_RAW"
                               or role not in ("collector", "helper", "cli")):
                raise Refusal("trace:unsupported_header")
            for line in stream:
                event = json.loads(line)
                if event["stage"] in {"usage.publication_wait", "publication.commit", "ingest.read",
                                      "scan.end", "usage.publication", "scan.discovery"} or (comparison and
                        (event["stage"] in {"usage.settlement", "usage.settlement_wait", "trace.invalid"}
                         or event["stage"].startswith("tx.core."))):
                    spans.setdefault(role + "/" + event["stage"], []).append(event)
    if not files:
        if comparison:
            raise MissingComparison("trace:no_perftrace")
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


def quiesce(tree, args, resident_pid=None):
    requested = time.monotonic()
    wait_for(lambda: tree.tree_samples and tree.tree_samples[-1][0] >= requested
             and not (set(tree.tree_samples[-1][1]) - {resident_pid}), tree, args, "owned CLI tree did not quiesce")


def cancel_under_contention(tree, start_scan, home, args, *, state_name=".agentdeck",
                            resident_pid=None, usage_only=False):
    lock = home / state_name / "scan.lock"
    quiesce(tree, args, resident_pid)
    with (sqlite_blockers(lock.parent, usage_only=True) if usage_only else sqlite_blockers(lock.parent)):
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
        if usage_only and observation.at > cancelled + args.timeout:
            raise Refusal("cancel:deadline_exceeded")
        if status == 0:
            raise Refusal("cancel probe unexpectedly completed successfully")
        return {"blocker_overlap_ms": ms(cancelled - seen),
                "cancel_to_scan_lock_release_ms": ms(unlocked - cancelled),
                "cancel_to_cli_exit_ms": ms(observation.at - cancelled),
                "cli_exit_status": status, "exit_observer": observation.method,
                "signal": "SIGTERM", "latest_progress_at_cancel": progress,
                "sqlite_lock_wait_proven": False}


@contextmanager
def restored_inputs(args, home, original, state_name=".agentdeck"):
    state = home / state_name
    if os.path.lexists(state):
        raise Refusal(f"isolation: {state} is not this run's; it was left alone")
    identity = None
    try:
        if original.exists():
            with defer_interrupts():
                state.mkdir(mode=0o700)
                identity = entry_id(state)
            shutil.copytree(original, state, copy_function=shutil.copy2, dirs_exist_ok=True)
        if input_digest(home) != args.input_identity:
            raise Refusal("restored input differs from the frozen input")
        no_runtime(home, state_name)
        yield
    finally:
        with defer_interrupts():
            # Without an original the candidate itself made it, in a home that
            # had none when this trial began.
            if not getattr(args, "compare_cleanup_unverified", False) and (
                    identity is not None or not original.exists() and os.path.lexists(state)):
                remove_made(state, identity or entry_id(state))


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
    work = None
    try:
        with defer_interrupts():
            work = Path(tempfile.mkdtemp(prefix="m.", dir=root))
            identity = entry_id(work)
        yield work
    finally:
        # A restore error or uncatchable interruption must leave the original
        # at its recovery path. Never remove that last copy automatically.
        with defer_interrupts():
            if work is not None and not (work / "original-state").exists():
                remove_made(work, identity)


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
                    rename_new(state, original)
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
                        rename_new(original, state)


# compare runs the real private protocol against the same pinned helper used
# for finite calls. The enclosing bundle-shaped directory has only the helper.
COMPARE_STATE = ".agentdeck-dev"
COMPARE_SCENARIOS = ("upgrade-first", "ready-zero", "ready-change", "unready-zero", "unready-change", "settlement")
COMPARE_EDITS = ("first", "repeat", "add", "change", "remove", "move", "restore")
COMPARE_CASES = {"duplicate_key", "null_tokens", "telemetry_only", "same_id_across_clients",
                 "unfinished", "proved_takeover_or_correction"}
COMPARE_TELEMETRY_DIGESTS = ("telemetry_sha256", "telemetry_sessions_sha256")
COMPARE_SETTLEMENT_COUNTS = ("owned", "retracted", "restored", "contributions_before", "contributions_after")
COMPARE_BUILD_FIELDS = {"version", "commit", "branch", "build_time", "go_version"}
COMPARE_DATABASES = ("agentdeck.sqlite3", "sessions.sqlite3")
HEX256 = re.compile(r"[a-f0-9]{64}")


def parse_compare(argv):
    parser = argparse.ArgumentParser(prog="test-resident.sh compare")
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--build", required=True)
    parser.add_argument("--scenario", choices=COMPARE_SCENARIOS, required=True)
    parser.add_argument("--fixture-sha256", required=True)
    parser.add_argument("--baseline-id", help="previous reference identity; reference is always collected afresh")
    parser.add_argument("--pairs", type=int, default=11)
    parser.add_argument("--reads", type=int, default=5)
    parser.add_argument("--idle-seconds", type=float, default=10)
    parser.add_argument("--hold-ms", type=int, default=150)
    parser.add_argument("--timeout", type=float, default=120)
    parser.add_argument("--min-idle", type=float, default=85)
    parser.add_argument("--max-foreign-cpu", type=float, default=75)
    args = parser.parse_args(argv)
    if (not re.fullmatch(r"[a-f0-9]{40}", args.commit) or not args.build.strip()
            or any(not HEX256.fullmatch(value) for value in (args.sha256, args.fixture_sha256))
            or args.baseline_id is not None and not HEX256.fullmatch(args.baseline_id)):
        parser.error("invalid candidate, fixture or reference identity")
    if (args.pairs < 1 or args.reads < 2 or not 0.25 <= args.idle_seconds <= 3600
            or not 20 <= args.hold_ms <= 2000 or not 2 <= args.timeout <= 3600
            or not 0 < args.min_idle < 100 or not 0 < args.max_foreign_cpu <= 100):
        parser.error("invalid sample counts or timing options")
    return args


def canonical_digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=True,
                                     separators=(",", ":"), allow_nan=False).encode("ascii")).hexdigest()


def compare_input_file(path, limit):
    info = path.lstat()
    if (not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_uid != os.geteuid()
            or info.st_mode & 0o022 or not 0 < info.st_size <= limit or path.resolve() != path):
        raise Refusal("isolation: unsafe comparison input file")
    return path.read_bytes()


def compare_fixture(args, entry):
    if os.path.lexists(entry / "PARTIAL"):
        raise Refusal("isolation: incomplete corpus clone")
    raw = compare_input_file(entry / "compare.json", 1024 * 1024)
    if hashlib.sha256(raw).hexdigest() != args.fixture_sha256:
        raise Refusal("comparison fixture differs from pinned digest")
    fixture = object_fields(json.loads(raw))
    day = datetime.now(timezone.utc).date().isoformat()
    if (fixture.get("version") != 1 or fixture.get("scenario") != args.scenario
            or fixture.get("day_utc") != day or not isinstance(fixture.get("steps"), list)):
        raise Refusal("comparison fixture schema, scenario or UTC business day mismatch")
    wanted = (COMPARE_EDITS if args.scenario == "settlement" else
              ("append",) if args.scenario.endswith("-change") else ("scan",))
    if tuple(object_fields(step).get("operation") for step in fixture["steps"]) != wanted:
        raise Refusal("comparison fixture does not define the required ordered steps")
    if args.scenario == "settlement":
        cases = fixture.get("cases")
        if (not isinstance(cases, dict) or set(cases) != COMPARE_CASES or
                any(not isinstance(steps, list) or not steps or
                    any(step not in wanted for step in steps) for steps in cases.values())):
            raise Refusal("settlement fixture lacks the required correctness cases")
    for step in fixture["steps"]:
        tokens = step.get("today_tokens")
        if (not isinstance(tokens, dict)
                or any(not isinstance(key, str) or not re.fullmatch(r"[a-z0-9_]{1,64}", key)
                       or type(value) is not int or value < 0 for key, value in tokens.items())):
            raise Refusal("comparison fixture lacks independent today token totals")
        fields = ("ledger_sha256",)
        if args.scenario == "settlement" or any(key in step for key in COMPARE_TELEMETRY_DIGESTS):
            fields += COMPARE_TELEMETRY_DIGESTS
        if any(not isinstance(step.get(key), str) or not HEX256.fullmatch(step[key]) for key in fields):
            raise Refusal("comparison fixture lacks independent ledger or settlement digests")
        if args.scenario == "settlement" and any(type(step.get(key)) is not int or step[key] < 0
                for key in ("sources", "active_threads_before", "active_threads", *COMPARE_SETTLEMENT_COUNTS)):
            raise Refusal("settlement fixture lacks fixed workload and contribution counts")
        op = step["operation"]
        if op in ("append", "add", "change", "remove", "move", "restore"):
            source = step.get("source")
            if (not isinstance(source, str) or Path(source).is_absolute()
                    or ".." in Path(source).parts or len(Path(source).parts) < 3
                    or Path(source).parts[:2] not in ((".codex", "sessions"), (".claude", "projects"))
                    or Path(source).suffix != ".jsonl"):
                raise Refusal("comparison edit is not a Codex or Claude source")
            step["source"] = Path(source)
        if op in ("append", "add", "change"):
            if type(step.get("mtime_ns")) is not int or not 0 < step["mtime_ns"] < (1 << 63):
                raise Refusal("comparison fixture lacks a fixed edit mtime")
            blob = step.get("blob")
            if not isinstance(blob, str) or not re.fullmatch(r"[A-Za-z0-9_-]{1,48}", blob):
                raise Refusal("comparison fixture has an invalid edit blob")
            if not isinstance(step.get("blob_sha256"), str) or not HEX256.fullmatch(step["blob_sha256"]):
                raise Refusal("comparison fixture lacks the edit blob digest")
            step["content"] = compare_input_file(entry / "edits" / blob, 16 * 1024 * 1024)
            if hashlib.sha256(step["content"]).hexdigest() != step["blob_sha256"]:
                raise Refusal("comparison edit differs from pinned digest")
    if args.scenario == "settlement":
        first, repeat, _, change, remove, move, restore = fixture["steps"]
        if (first["sources"] != repeat["sources"] or first["ledger_sha256"] != repeat["ledger_sha256"]
                or first["telemetry_sha256"] != repeat["telemetry_sha256"]
                or first["telemetry_sessions_sha256"] != repeat["telemetry_sessions_sha256"]
                or first["active_threads"] != repeat["active_threads_before"]
                or first["owned"] + first["restored"] == 0
                or first["contributions_after"] != repeat["contributions_before"]
                or repeat["contributions_before"] != repeat["contributions_after"]
                or any(repeat[key] for key in ("owned", "retracted", "restored"))
                or move["source"] != restore["source"] or move["source"] == remove["source"]
                or any(step["ledger_sha256"] != change["ledger_sha256"] for step in (remove, move, restore))):
            raise Refusal("settlement fixture does not require zero repeat and retained history")
    return fixture


def compare_tuple(value):
    return isinstance(value, str) and HEX256.fullmatch(value) is not None


def compare_day(day):
    end = datetime.fromisoformat(day).date().toordinal() + 1
    return day + "T00:00:00Z", datetime.fromordinal(end).date().isoformat() + "T00:00:00Z"


class MissingComparison(Refusal):
    pass


def compare_today(snapshot, tokens, window, cached):
    header = object_fields(snapshot.get("header"))
    generation = object_fields(header.get("generation"))
    usage = object_fields(object_fields(object_fields(snapshot.get("payload")).get("data")).get("usage"))
    identifier = publication_id(snapshot)
    if not identifier or identifier == cached:
        return "cached_or_missing_id"
    if (header.get("freshness") != "current" or not compare_tuple(generation.get("state_identity"))
            or any(type(generation.get(epoch)) is not int or generation[epoch] <= 0
                   for epoch in ("core_epoch", "session_epoch"))):
        return "unverified_generation"
    if header.get("timezone") != "UTC" or (header.get("window_start"), header.get("window_end")) != window:
        return "wrong_business_day"
    if usage.get("available") is not True:
        return "usage_unavailable"
    measured = usage.get("tokens")
    if not isinstance(measured, dict) or measured != tokens or any(type(value) is not int for value in measured.values()):
        return "wrong_tokens"
    if not any(tokens.values()) and not compare_usage_complete(snapshot):
        return "unproven_zero"
    return None


def comparison_exit(observer, deadline, label):
    remaining = max(0, deadline - time.monotonic())
    if not observer.done.wait(remaining) or observer.at is not None and observer.at > deadline:
        raise Refusal(f"{label}:deadline_exceeded")
    status = observer.wait(0)
    if status != 0:
        raise Refusal(f"{label}:exit_{status}")
    return observer.at


def comparison_round(log, observer, started, timeout, step, window, cached, row):
    failures, missing = row["failures"], row["missing"]
    deadline = started + timeout
    publications = {}
    result, terminal_at = None, None
    exited = False
    with log.open("rb") as stream:
        while True:
            if not exited:
                # Decide once, before reading. A child that exits during a
                # read may have completed that line after our read saw EOF.
                checked = time.monotonic()
                exited = observer.done.is_set()
                if exited:
                    try:
                        ended = comparison_exit(observer, deadline, "bootstrap")
                        row["metrics"]["bootstrap_exit_ms"] = ms(ended - started)
                    except Refusal as error:
                        failures.append(str(error))
                elif checked >= deadline:
                    failures.append("bootstrap:deadline_exceeded")
                    break
            offset = stream.tell()
            line = stream.readline(32 * 1024 * 1024)
            observed = time.monotonic()
            if not line.endswith(b"\n"):
                if exited:
                    if line:
                        failures.append("bootstrap:truncated_event")
                    break
                stream.seek(offset)
                observer.done.wait(max(0, min(0.002, deadline - observed)))
                continue
            event = object_fields(json.loads(line))
            data = object_fields(event.get("data"))
            if event.get("schema_version") != 2 or event.get("command") != "desktop.bootstrap":
                failures.append("bootstrap:invalid_envelope")
                continue
            if event.get("type") == "terminal":
                if result is not None:
                    failures.append("bootstrap:duplicate_terminal")
                else:
                    result, terminal_at = data, observed
                continue
            if event.get("type") != "publication":
                continue
            identifier = publication_id(data)
            if identifier and identifier in publications:
                failures.append("bootstrap:duplicate_publication")
                continue
            rejection = compare_today(data, step["today_tokens"], window, cached)
            elapsed = ms(observed - started)
            row["publications"].append({"ms": elapsed, "today_rejection": rejection, **serving_shape(data)})
            if result is not None:
                failures.append("bootstrap:publication_after_terminal")
            if identifier:
                publications[identifier] = (data, rejection)
            if rejection is None:
                row["metrics"].setdefault("today_first_ms", elapsed)
    if result is None:
        missing.append("bootstrap:terminal")
        return None
    row["metrics"]["terminal_ms"] = ms(terminal_at - started)
    if any(object_fields(result.get(domain)).get("state") != "completed" for domain in ("usage", "session")):
        failures.append("bootstrap:domain_failed")
    usage = object_fields(result.get("usage"))
    if usage.get("source_issues"):
        failures.append("bootstrap:usage_source_issues")
    changes = object_fields(usage.get("changes"))
    for key in ("imported", "updated", "removed", "replaced", "source_resets"):
        if type(changes.get(key)) is int and changes[key] >= 0:
            row["metrics"]["usage_changes_" + key] = changes[key]
    stages = object_fields(result.get("stages"))
    if type(stages.get("worker_cpu_time_ms")) is int and stages["worker_cpu_time_ms"] >= 0:
        row["metrics"]["worker_cpu_ms"] = stages["worker_cpu_time_ms"]
    else:
        missing.append("bootstrap:worker_cpu")
    if "today_first_ms" not in row["metrics"]:
        missing.append("bootstrap:today_callback")
    row["metrics"]["effective_today_publications"] = sum(item[1] is None for item in publications.values())
    final = object_fields(result.get("final_publication"))
    if final.get("state") in ("failed", "not_attempted"):
        failures.append("bootstrap:final_publication_" + final["state"])
    elif final.get("state") != "succeeded":
        missing.append("bootstrap:final_publication_outcome")
    else:
        identifier = final.get("publication_id")
        if not isinstance(identifier, str) or identifier not in publications:
            missing.append("bootstrap:final_publication_callback")
        else:
            snapshot, rejection = publications[identifier]
            if identifier != next(reversed(publications)) or rejection or not compare_usage_complete(snapshot):
                failures.append("bootstrap:invalid_final_publication")
            generation = object_fields(object_fields(snapshot.get("header")).get("generation"))
            for key in ("core_schema", "session_schema"):
                if type(generation.get(key)) is int and generation[key] > 0:
                    row["metrics"][key] = generation[key]
            return identifier
    return None


def compare_trace(trace, row):
    spans = trace.get("spans", {})
    ends = spans.get("collector/scan.end", [])
    settlements = spans.get("collector/usage.settlement", [])
    metrics, missing = row["metrics"], row["missing"]
    if trace.get("incomplete") or any(stage.endswith("/trace.invalid") for stage in spans):
        row["failures"].append("trace:invalid")
    if len(ends) != 1:
        missing.append("trace:unique_scan_end")
    else:
        counters = object_fields(ends[0].get("n"))
        for key in ("read_bytes", "read_calls", "decoded_records", "transactions", "transaction_rollbacks",
                    "plain_read_bytes", "compressed_read_bytes", "decompressed_bytes", "verification_read_bytes",
                    "snapshot_read_bytes", "log_read_bytes", "usage_imported", "body_batches",
                    "priority_body_batches", "confirmation_batches", "usage_coverage_batches"):
            if type(counters.get(key)) is int and counters[key] >= 0:
                metrics[key] = counters[key]
            else:
                missing.append("trace:" + key)
        discovery = spans.get("collector/scan.discovery", [])
        if len(discovery) == 1 and type(object_fields(discovery[0].get("n")).get("sources")) is int:
            metrics["sources"] = discovery[0]["n"]["sources"]
    writes = [event for stage, events in spans.items() if stage.startswith("collector/tx.core.") for event in events]
    metrics["core_transactions"] = len(writes)
    metrics["core_transaction_rollbacks"] = sum(event.get("err") == "rollback" for event in writes)
    if not writes:
        missing.append("trace:core_transactions")
    if len(settlements) != 1:
        missing.append("trace:unique_settlement")
    else:
        settled = settlements[0]
        values = object_fields(settled.get("n"))
        if type(settled.get("dur")) is int and settled["dur"] >= 0:
            metrics["settlement_ms"] = settled["dur"] / 1_000_000
        else:
            missing.append("trace:settlement_duration")
        for key in ("owned", "retracted", "restored"):
            if type(values.get(key)) is int and values[key] >= 0:
                metrics["settlement_" + key] = values[key]
            else:
                missing.append("trace:settlement_" + key)
    waits = []
    commits = spans.get("collector/publication.commit", [])
    metrics["durable_publications"] = len(commits)
    if not commits:
        missing.append("trace:publication_commit")
    for event in spans.get("collector/usage.publication_wait", []):
        duration = event.get("dur")
        if type(duration) is int and duration >= 0:
            waits.append(duration / 1_000_000)
        else:
            missing.append("trace:invalid_write_wait")
    metrics["usage_write_wait_ms"] = waits
    settlement_wait = spans.get("collector/usage.settlement_wait", [])
    if len(settlement_wait) == 1 and type(settlement_wait[0].get("dur")) is int and settlement_wait[0]["dur"] >= 0:
        metrics["settlement_write_wait_ms"] = settlement_wait[0]["dur"] / 1_000_000
    else:
        missing.append("trace:settlement_writer_wait")


def compare_usage_complete(snapshot):
    coverage = object_fields(object_fields(snapshot.get("header")).get("usage_coverage"))
    return (coverage.get("state") == "complete" and type(coverage.get("sources")) is int
            and type(coverage.get("committed")) is int and coverage["sources"] == coverage["committed"] >= 0)


def compare_cache(state):
    path = state / "desktop-serving-snapshot.json"
    if not os.path.lexists(path):
        return None
    document = object_fields(json.loads(compare_input_file(path, 16 * 1024 * 1024)))
    body = base64.b64decode(document.get("body", ""), validate=True)
    if hashlib.sha256(body).hexdigest() != document.get("checksum"):
        raise Refusal("comparison: serving cache checksum mismatch")
    snapshot = object_fields(json.loads(body))
    identifier = publication_id(snapshot)
    if not identifier:
        raise Refusal("comparison: serving cache has no publication ID")
    return {"id": identifier, "usage_complete": compare_usage_complete(snapshot)}


def compare_db(path):
    try:
        info = path.lstat()
    except FileNotFoundError as error:
        raise MissingComparison("audit:database_missing") from error
    if (path.resolve() != path or not stat.S_ISREG(info.st_mode) or info.st_nlink != 1
            or info.st_uid != os.geteuid() or info.st_mode & 0o022):
        raise Refusal("audit:unsafe_database")
    return closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=0))


def compare_digest_rows(connection, query):
    # One compact JSON array and LF per row, sorted by the fixed SQL key.
    digest = hashlib.sha256()
    count = 0
    for record in connection.execute(query):
        digest.update(json.dumps(record, ensure_ascii=True, separators=(",", ":")).encode("ascii") + b"\n")
        count += 1
    return digest.hexdigest(), count


COMPARE_LEDGER = """
SELECT client, session_id, event_id, event_at, model, input_tokens, cached_input_tokens,
       output_tokens, cache_read_tokens, cache_creation_tokens, cache_write_tokens,
       cache_write_5m_tokens, cache_write_1h_tokens
FROM usage_events ORDER BY 1,2,3,4,5,6,7,8,9,10,11,12,13
"""
COMPARE_TELEMETRY = """
SELECT o.observation_key, o.thread_id, o.state, o.input_tokens, o.output_tokens,
       o.cached_tokens, o.cache_write_tokens, o.reason, c.event_key
FROM telemetry_observations o LEFT JOIN telemetry_contributions c USING (observation_key)
ORDER BY o.observation_key
"""


COMPARE_TELEMETRY_SESSIONS = """
SELECT client, session_id, source_kind, model, first_at, last_at
FROM telemetry_sessions ORDER BY client, session_id
"""
COMPARE_ORPHAN_CONTRIBUTIONS = """
SELECT count(*) FROM telemetry_contributions c
LEFT JOIN telemetry_observations o USING (observation_key)
LEFT JOIN usage_events e USING (event_key)
WHERE o.observation_key IS NULL OR e.event_key IS NULL OR o.state != 'otel_owned'
"""


def compare_active_threads(db):
    count, = db.execute("SELECT count(DISTINCT thread_id) FROM telemetry_observations "
                        "WHERE thread_id<>'' AND state IN ('pending','otel_owned')").fetchone()
    return count


def compare_audit(state, step, row):
    with compare_db(state / COMPARE_DATABASES[0]) as db:
        # Also reject a replaced database before Python opens any probe.
        if db.execute("PRAGMA journal_mode").fetchone() != ("wal",):
            raise Refusal("audit:database_not_wal")
        ledger, rows = compare_digest_rows(db, COMPARE_LEDGER)
        row["metrics"]["usage_rows"] = rows
        row["audit"]["history_matches"] = ledger == step["ledger_sha256"]
        if not row["audit"]["history_matches"]:
            row["failures"].append("audit:history_mismatch")
        if "telemetry_sha256" in step:
            telemetry, count = compare_digest_rows(db, COMPARE_TELEMETRY)
            sessions, session_count = compare_digest_rows(db, COMPARE_TELEMETRY_SESSIONS)
            orphan, = db.execute(COMPARE_ORPHAN_CONTRIBUTIONS).fetchone()
            row["metrics"].update(observations=count, telemetry_sessions=session_count)
            row["audit"]["telemetry_matches"] = telemetry == step["telemetry_sha256"]
            row["audit"]["telemetry_sessions_match"] = sessions == step["telemetry_sessions_sha256"]
            if not row["audit"]["telemetry_matches"]:
                row["failures"].append("audit:telemetry_mismatch")
            if not row["audit"]["telemetry_sessions_match"]:
                row["failures"].append("audit:telemetry_sessions_mismatch")
            if orphan:
                row["failures"].append("audit:orphaned_contributions")
        if "active_threads" in step:
            active = compare_active_threads(db)
            row["metrics"]["active_threads"] = active
            if active != step["active_threads"]:
                row["failures"].append("audit:active_threads_mismatch")
        pages, = db.execute("PRAGMA page_count").fetchone()
        page_size, = db.execute("PRAGMA page_size").fetchone()
        free, = db.execute("PRAGMA freelist_count").fetchone()
        row["metrics"].update(core_allocated_bytes=pages * page_size, core_free_bytes=free * page_size)
    for suffix, field in (("", "core_file_bytes"), ("-wal", "core_wal_bytes")):
        path = state / (COMPARE_DATABASES[0] + suffix)
        row["metrics"][field] = path.stat().st_size if path.exists() else 0


def compare_source(home, step, undo, parked, work):
    op = step["operation"]
    if "source" not in step:
        return
    path = home / step["source"]
    if not path.is_relative_to(home) or path.resolve() != path or not path.parent.is_dir():
        raise Refusal("isolation: comparison source path escaped")
    with defer_interrupts():
        if op == "add":
            with path.open("xb") as stream:
                identity = entry_id(path)

                def remove():
                    if entry_id(path) != identity:
                        raise Refusal("isolation: added source was replaced")
                    path.unlink()
                undo.callback(remove)
                stream.write(step["content"])
        elif op in ("append", "change"):
            original = compare_input_file(path, 16 * 1024 * 1024)
            info, identity = path.stat(), entry_id(path)
            backup = work / ("source-" + op + ".backup")
            with backup.open("xb") as saved:
                saved.write(original)
            os.utime(backup, ns=(info.st_atime_ns, info.st_mtime_ns))

            def restore():
                if entry_id(path) != identity:
                    raise Refusal("isolation: edited source was replaced")
                path.write_bytes(backup.read_bytes())
                os.utime(path, ns=(info.st_atime_ns, info.st_mtime_ns))
                backup.unlink()

            undo.callback(restore)
            with path.open("ab" if op == "append" else "wb") as stream:
                stream.write(step["content"])
        elif op in ("remove", "move"):
            if not path.is_file() or path.stat().st_nlink != 1:
                raise Refusal("isolation: comparison source is not a physical file")
            saved = work / ("source-" + op)
            rename_new(path, saved)
            parked[path] = saved

            def restore():
                if saved.exists():
                    rename_new(saved, path)
            undo.callback(restore)
        elif op == "restore":
            rename_new(parked.pop(path), path)
        if op in ("append", "add", "change"):
            os.utime(path, ns=(step["mtime_ns"], step["mtime_ns"]))


def compare_root_identity(home, state):
    info = state.stat()
    value = "\0".join(("agentdeck-resident-root-v1", str(state), str(home),
                       str(info.st_dev & ((1 << 64) - 1)), str(info.st_ino)))
    return hashlib.sha256(os.fsencode(value)).hexdigest()


def compare_pipe_io(stream, count, deadline, outgoing=None):
    fd = stream.fileno()
    result = bytearray() if outgoing is None else memoryview(outgoing)
    written = 0
    while (len(result) if outgoing is None else written) < count:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise Refusal("resident:deadline_exceeded")
        reads, writes, _ = select.select([fd] if outgoing is None else [],
                                         [] if outgoing is None else [fd], [], remaining)
        if not (reads or writes) or time.monotonic() > deadline:
            raise Refusal("resident:deadline_exceeded")
        try:
            if outgoing is not None:
                written += os.write(fd, result[written:])
            else:
                chunk = os.read(fd, count - len(result))
                if not chunk:
                    raise Refusal("resident:unexpected_eof")
                result.extend(chunk)
        except BlockingIOError:
            continue
        except BrokenPipeError as error:
            raise Refusal("resident:broken_pipe") from error
    return result


def compare_unique_object(pairs):
    value = dict(pairs)
    if len(value) != len(pairs):
        raise Refusal("resident:duplicate_field")
    return value


class ComparisonReader:
    def __init__(self, process, observer, timeout):
        self.process, self.observer = process, observer
        self.timeout = min(timeout, 30)
        self.session = uuid.uuid4().hex
        self.request = 0
        os.set_blocking(process.stdin.fileno(), False)
        os.set_blocking(process.stdout.fileno(), False)

    def exchange(self, frame, reply=True, *, deadline=None):
        frame["session"] = self.session
        if deadline is None:
            deadline = time.monotonic() + self.timeout
        body = json.dumps(frame).encode("ascii")
        data = struct.pack(">I", len(body)) + body
        compare_pipe_io(self.process.stdin, len(data), deadline, data)
        if not reply:
            return deadline
        size, = struct.unpack(">I", compare_pipe_io(self.process.stdout, 4, deadline))
        if not 0 < size <= (8 << 20):
            raise Refusal("resident:invalid_reply_size")
        raw = compare_pipe_io(self.process.stdout, size, deadline)
        reply = object_fields(json.loads(raw, object_pairs_hook=compare_unique_object))
        if reply.get("session") != self.session:
            raise Refusal("resident:wrong_session")
        return reply

    def hello(self, build, home, state, *, deadline=None):
        digest = compare_root_identity(home, state)
        expected = {"type": "ack", "protocol": 1, "session": self.session, "build": build,
                    "root_identity": digest}
        response = self.exchange(dict(expected, type="hello"), deadline=deadline)
        if response != expected:
            raise Refusal("resident:wrong_ack")

    def read(self, *, deadline=None):
        now = time.monotonic()
        if deadline is None:
            deadline = now + self.timeout
        remaining_ms = int(min(self.timeout, deadline - now) * 1000)
        if remaining_ms < 1:
            raise Refusal("resident:deadline_exceeded")
        self.request += 1
        reply = self.exchange({"type": "request", "id": self.request, "op": "serving",
                               "remaining_ms": remaining_ms, "params": {"recent_limit": 6}}, deadline=deadline)
        if type(reply.get("id")) is not int or reply["id"] != self.request or reply.get("type") != "result":
            raise Refusal("resident:unexpected_reply")
        payload = {"type", "id", "session"}
        if set(reply) == payload | {"miss"} and reply["miss"] is True:
            return None
        if set(reply) != payload | {"data"} or not isinstance(reply["data"], dict):
            raise Refusal("resident:invalid_result")
        return reply["data"]

    def stop(self):
        started = time.monotonic()
        deadline = self.exchange({"type": "stop"}, reply=False)
        ended = comparison_exit(self.observer, deadline, "resident_stop")
        if ended < started:
            raise Refusal("resident_stop:already_exited")
        return ms(ended - started)


def compare_json_reply(log, label):
    value = object_fields(json.loads(log.read_bytes()))
    if (value.get("schema_version") != 1 or value.get("command") != label
            or value.get("error") is not None or not isinstance(value.get("data"), dict)):
        raise Refusal("finite:invalid_" + label + "_envelope")
    return value


def compare_state_location(value, state, migration):
    if value.get("state_root") != str(state) or value.get("installed") is not False:
        raise Refusal("isolation: wrong state-location")
    if value.get("migration_required", False) is not migration:
        raise Refusal("comparison: seed migration status differs from scenario")


def compare_envelope(value, final, wanted, window):
    snapshot = object_fields(value.get("data"))
    if (value.get("schema_version") != 1 or value.get("command") != "desktop.serving"
            or value.get("error") is not None
            or publication_id(snapshot) != final or compare_today(snapshot, wanted, window, None)
            or not compare_usage_complete(snapshot)):
        raise Refusal("comparison: serving read does not match final usage publication")


def compare_fingerprint(identity, fixture_hash, input_identity, host, plan):
    return canonical_digest([identity, fixture_hash, input_identity, host, plan])


def compare_stats(pairs):
    distributions = {}
    for pair in pairs:
        if not pair["eligible"]:
            continue
        for arm, steps in pair["arms"].items():
            for step, item in steps.items():
                for label, value in item["metrics"].items():
                    if isinstance(value, list):
                        for index, reading in enumerate(value):
                            series = distributions.setdefault((arm, step, label, index), [])
                            series.append(reading)
                    else:
                        distributions.setdefault((arm, step, label, None), []).append(value)
    result = {}
    for (arm, step, label, index), values in distributions.items():
        metric = label if index is None else f"{label}[{index}]"
        sorted_values = sorted(values)
        result.setdefault(arm, {}).setdefault(step, {})[metric] = {
            "raw": values, "n": len(values), "median": statistics.median(values),
            "p95": sorted_values[math.ceil(0.95 * len(values)) - 1] if len(values) > 1 else None,
        }
    return result


def comparison_pair(index, steps, invoke):
    order = ("finite", "resident") if index % 2 else ("resident", "finite")
    pair = {"pair": index, "order": order, "arms": {}, "failures": [], "missing": [], "pollution": []}
    for arm in order:
        try:
            pair["arms"][arm] = invoke(arm)
        except Polluted as error:
            pair["pollution"].append(str(error))
            break
        except Interrupted:
            raise
        except (Refusal, OSError, subprocess.SubprocessError):
            pair["failures"].append(arm + ":input_or_runner_failed")
            break
    for arm in order:
        observed = pair["arms"].get(arm, {})
        for step in steps:
            row = observed.get(step)
            prefix = f"{arm}/{step}:"
            if row is None:
                pair["missing"].append(prefix + "not_observed")
                continue
            for key in ("failures", "missing", "pollution"):
                pair[key].extend(prefix + item for item in row[key])
    pair["eligible"] = not (pair["failures"] or pair["missing"] or pair["pollution"])
    return pair


def compare_report(pairs, requested, baseline, previous):
    failures = sum(bool(pair["failures"]) for pair in pairs)
    eligible = sum(pair["eligible"] for pair in pairs)
    drift = previous is not None and previous != baseline
    emit("comparison_summary", eligible_pairs=eligible, failed_pairs=failures,
         missing_pairs=sum(bool(pair["missing"]) for pair in pairs),
         polluted_pairs=sum(bool(pair["pollution"]) for pair in pairs),
         baseline={"id": baseline, "previous": previous, "drift": drift, "source": "current_finite_arm",
                   "status": "rebuilt" if drift and eligible == requested and not failures else
                             "rebuild_incomplete" if drift else "collected" if eligible == requested else "incomplete"},
         d4_gate={"status": "thresholds_unset", "decision_source": None, "baseline_id": baseline,
                  "measurement_policy": None, "thresholds": None},
         d4_write_wait=D4_WRITE_WAIT, d4_process_energy=D4_ENERGY, distributions=compare_stats(pairs))
    return 1 if failures else 0 if eligible == requested else 3


def compare_row():
    return {"metrics": {}, "audit": {}, "publications": [], "failures": [], "missing": [], "pollution": []}


class CompareArm:
    def __init__(self, args, arm, fixture, trial, binary, home, work, env, kernel):
        self.args, self.arm, self.fixture, self.trial = args, arm, fixture, trial
        self.home, self.state = home, home / COMPARE_STATE
        self.binary, self.work, self.env = binary, work, env
        self.tree = Tree(kernel, binary, args.max_foreign_cpu)
        self.reader = None
        self.resident_process = None
        self.bursts = 0
        self.sampling = False
        self.window = compare_day(fixture["day_utc"])
        self.rows = {}
        self.launch_number = 0
        self.state_identity = entry_id(self.state)
        self.image = entry_id(binary)
        self.trace_root = work / "traces" / trial.name
        self.trace_root.mkdir(mode=0o700)
        account = Path(pwd.getpwuid(os.geteuid()).pw_dir).resolve()
        profile = sandbox(env, binary, Path(env["TMPDIR"]) / "ad-s", account)
        self.prefix = ["/usr/bin/sandbox-exec", "-p", profile, str(binary)]
        self.foreground = self.prefix + ["--state-dir", str(self.state)]

    def check_paths(self):
        if (self.state.resolve() != self.state or self.binary.resolve() != self.binary
                or self.home.resolve() != self.home or entry_id(self.state) != self.state_identity
                or entry_id(self.binary) != self.image):
            raise Refusal("isolation: comparison image or state root changed")

    def launch(self, label, arguments, trace=None):
        self.check_paths()
        self.launch_number += 1
        log = self.trial / f"{label}-{self.launch_number}.json"
        env = self.env if trace is None else dict(self.env, AGENTDECK_PERF_OUT=str(trace))
        started = time.monotonic()
        child = self.tree.start(self.foreground + list(arguments), env, self.home, log)
        return child, log, started

    def finite(self, label, arguments, *, deadline=None):
        if deadline is not None and time.monotonic() >= deadline:
            raise Refusal(label + ":deadline_exceeded")
        child, log, started = self.launch(label, ("--format", "json", *arguments))
        limit = started + self.args.timeout if deadline is None else deadline
        elapsed = comparison_exit(self.tree.exits[child.pid], limit, label) - started
        return compare_json_reply(log, label), ms(elapsed)

    def location(self, migration):
        value, _ = self.finite("desktop.state-location", ("desktop", "state-location"))
        compare_state_location(value["data"], self.state, migration)

    def preflight(self):
        upgrade = self.args.scenario == "upgrade-first"
        self.location(upgrade)
        version, _ = self.finite("version", ("version",))
        self.build = version["data"]
        if set(self.build) != COMPARE_BUILD_FIELDS or any(not isinstance(v, str) for v in self.build.values()):
            raise Refusal("comparison: version identity is malformed")
        ready = self.args.scenario.startswith("ready-")
        unready = self.args.scenario.startswith("unready-")
        cached_file = self.state / "desktop-serving-snapshot.json"
        if (ready or upgrade or unready) and cached_file.exists() != ready:
            raise Refusal("comparison: seed cache presence differs from scenario")
        if ready or unready:
            # Serving identity includes the DB inodes. Verify a new publication
            # at this exact root after restoring the seed for each arm.
            child, log, started = self.launch("prewarm", ("--format", "ndjson", "desktop", "bootstrap"))
            ids = []
            observer = self.tree.exits[child.pid]
            result = terminal(log, started, observer, self.args.timeout, ids)
            comparison_exit(observer, started + self.args.timeout, "prewarm")
            self.settled()
            if not ids or not ids[-1] or not fully_prepared(result["publications"][-1]):
                raise Refusal("comparison: prewarm did not publish a prepared generation")
            if unready:
                cached_file.unlink()
        settled = wait_for_scanner_quiet(self.tree.kernel, self.args.max_foreign_cpu)
        if settled["status"] != "settled":
            raise Polluted("scanner_settle_timeout")
        before = power_state()
        power_pollution(self.tree.pollution, self.args.power, before, before)
        if self.tree.pollution:
            raise Polluted(",".join(sorted(self.tree.pollution)))
        return upgrade

    def start_measurement(self):
        if self.sampling:
            return
        self.tree.start_sampling(self.args.min_idle)
        wait_for(lambda: any("host_idle_percent" in sample for sample in self.tree.host_samples),
                 self.tree, self.args, "comparison:host_cpu_unobserved", timeout=8)
        if self.tree.pollution:
            raise Polluted(",".join(sorted(self.tree.pollution)))
        self.sampling = True

    def readiness(self):
        ready = self.args.scenario.startswith("ready-")
        unready = self.args.scenario.startswith("unready-")
        cached = compare_cache(self.state)
        if ready:
            value, _ = self.finite("desktop.serving", READS["serving_v2"])
            snapshot = value["data"]
            header = object_fields(snapshot.get("header"))
            if (not cached or publication_id(snapshot) != cached["id"] or not fully_prepared(serving_shape(snapshot))
                    or header.get("timezone") != "UTC"
                    or (header.get("window_start"), header.get("window_end")) != self.window):
                raise Refusal("comparison: ready seed is not a verified serving hit")
        if unready:
            value, _ = self.finite("desktop.serving", READS["serving_v2"])
            observed = read_diagnostics("serving_v2", value, [])
            if cached or value.get("partial") is not True or observed["observed_path"] != "today_only_fallback":
                raise Refusal("comparison: unready seed did not take today's fallback")
        return cached

    def scan(self, step, row, upgrade):
        self.tree.phase = step["operation"]
        trace = self.trace_root / step["operation"]
        trace.mkdir(mode=0o700)
        cached = self.readiness()
        if self.args.scenario == "settlement":
            with compare_db(self.state / COMPARE_DATABASES[0]) as db:
                before, = db.execute("SELECT count(*) FROM telemetry_contributions").fetchone()
                row["metrics"]["contributions_before"] = before
                active = compare_active_threads(db)
                row["metrics"]["active_threads_before"] = active
                if active != step["active_threads_before"]:
                    row["failures"].append("audit:start_active_threads_mismatch")
        self.start_measurement()
        if upgrade:
            response, elapsed = self.finite("state.migrate", ("state", "migrate"))
            if response["data"].get("migrated") is not True:
                raise Refusal("comparison: migration did not complete")
            row["metrics"]["migration_ms"] = elapsed
            self.location(False)
        child, log, started = self.launch("bootstrap", ("--format", "ndjson", "desktop", "bootstrap"), trace)
        observer = self.tree.exits[child.pid]
        try:
            final = comparison_round(log, observer, started, self.args.timeout, step, self.window,
                                     cached["id"] if cached else None, row)
        except (ValueError, TypeError):
            row["failures"].append("bootstrap:malformed_stream")
            final = None
        if final is not None:
            migration_ms = row["metrics"].get("migration_ms", 0)
            row["metrics"]["round_with_settlement_ms"] = migration_ms + row["metrics"]["terminal_ms"]
            if "today_first_ms" in row["metrics"]:
                row["metrics"]["today_first_including_migration_ms"] = migration_ms + row["metrics"]["today_first_ms"]
            if self.args.scenario.startswith("ready-") and len(row["publications"]) != 1:
                row["failures"].append("bootstrap:ready_not_final_only")
        if any(failure.endswith("deadline_exceeded") for failure in row["failures"]):
            # Leave this stage before trying another wait for the same process.
            return None
        self.settled()
        if observer.cpu_ns is not None:
            row["metrics"]["finite_bootstrap_cpu_ms"] = observer.cpu_ns / 1_000_000
        else:
            row["missing"].append("bootstrap:client_cpu")
        try:
            compare_trace(trace_metrics(trace, comparison=True), row)
        except MissingComparison as error:
            row["missing"].append(str(error))
        except OSError:
            row["missing"].append("trace:unavailable")
        except (ValueError, KeyError, Refusal):
            row["failures"].append("trace:malformed_or_unfinished")
        if "sources" in step and row["metrics"].get("sources") != step["sources"]:
            if "sources" in row["metrics"]:
                row["failures"].append("trace:unexpected_source_count")
            else:
                row["missing"].append("trace:source_count")
        try:
            compare_audit(self.state, step, row)
            if self.args.scenario == "settlement":
                with compare_db(self.state / COMPARE_DATABASES[0]) as db:
                    after, = db.execute("SELECT count(*) FROM telemetry_contributions").fetchone()
                row["metrics"]["contributions_after"] = after
                for key in COMPARE_SETTLEMENT_COUNTS:
                    metric = key if key.startswith("contributions_") else "settlement_" + key
                    if metric in row["metrics"] and row["metrics"][metric] != step[key]:
                        row["failures"].append("audit:unexpected_" + metric)
                if step["operation"] == "repeat" and (
                        after != row["metrics"]["contributions_before"]
                        or any(row["metrics"].get("settlement_" + key, 0) for key in ("owned", "retracted", "restored"))):
                    row["failures"].append("audit:repeat_changed_contributions")
        except MissingComparison as error:
            row["missing"].append(str(error))
        except sqlite3.Error:
            row["failures"].append("audit:database_error")
        cache = compare_cache(self.state)
        if final is not None and not cache:
            row["missing"].append("bootstrap:final_readback_missing")
        elif final is not None and (cache["id"] != final or not cache["usage_complete"]):
            row["failures"].append("bootstrap:final_readback_mismatch")
        return final

    def require_reader_alive(self):
        if self.reader is not None and self.reader.observer.done.is_set():
            if self.reader.observer.error is not None:
                raise Refusal("resident:exit_observation_failed")
            raise Refusal("resident:exited_before_stop")

    def settled(self):
        pid = self.reader.process.pid if self.reader else None

        def drained():
            self.require_reader_alive()
            return not transient_state(self.state) and not (set(self.tree.snapshot(capture=False)) - {pid})

        wait_for(drained, self.tree, self.args, "comparison:worker_drain_deadline_exceeded")

    def reads(self, step, final, row):
        self.tree.phase = "reads"
        metrics = row["metrics"]
        metrics.update(read_starts=0, resident_misses=0, repeat_reads_ms=[], finite_read_exit_ms=[])
        cold = self.bursts == 0
        self.bursts += 1
        for index in range(self.args.reads):
            began = time.monotonic()
            deadline = began + min(30, self.args.timeout)
            value = None
            if self.arm == "resident":
                if self.reader is None:
                    self.check_paths()
                    process = self.tree.start(self.prefix + ["desktop-resident"], self.env, self.home)
                    metrics["read_starts"] += 1
                    self.resident_process = process
                    self.reader = ComparisonReader(process, self.tree.exits[process.pid], self.args.timeout)
                    self.reader.hello(self.build, self.home, self.state, deadline=deadline)
                self.check_paths()
                value = self.reader.read(deadline=deadline)
                if value is None:
                    metrics["resident_misses"] += 1
                    if "resident:prepared_read_missed" not in row["missing"]:
                        row["missing"].append("resident:prepared_read_missed")
            if value is None:
                metrics["read_starts"] += 1
                value, elapsed = self.finite("desktop.serving", READS["serving_v2"], deadline=deadline)
                metrics["finite_read_exit_ms"].append(elapsed)
            compare_envelope(value, final, step["today_tokens"], self.window)
            ended = time.monotonic()
            if ended > deadline:
                raise Refusal("comparison:read_deadline_exceeded")
            duration = ms(ended - began)
            if index == 0:
                metrics["cold_first_read_ms" if cold else "warm_first_read_ms"] = duration
            else:
                metrics["repeat_reads_ms"].append(duration)

    def rest(self, row):
        self.tree.phase = "idle"
        self.settled()
        start = time.monotonic()

        def idle_window():
            self.require_reader_alive()
            recent = [stamp for stamp, _ in self.tree.tree_samples if stamp >= start]
            return len(recent) >= 2 and recent[-1] - recent[0] >= self.args.idle_seconds

        wait_for(idle_window, self.tree, self.args, "comparison:idle_sampling_deadline_exceeded",
                 timeout=self.args.idle_seconds + 8)
        samples = self.tree.tree_samples.copy()
        end = samples[-1][0]
        self.require_reader_alive()
        pid = self.reader.process.pid if self.reader else None
        expected = {pid} if pid is not None else set()
        if any(set(live) != expected for stamp, live in samples if start <= stamp <= end):
            raise MissingComparison("comparison:idle_tree_membership_unverified")
        idle = sample_idle(samples, start, end, self.tree.kernel.energy_reason)
        for key in ("observations", "duration_ms", "cpu_ms", "peak_rss_bytes",
                    "package_idle_wakeups_s", "interrupt_wakeups_s"):
            row["metrics"]["idle_" + key] = idle[key]

        self.tree.phase = "contention"
        def start_scan(label):
            return self.launch(label, ("--format", "ndjson", "desktop", "bootstrap"))

        cancel = cancel_under_contention(self.tree, start_scan, self.home, self.args,
                                        state_name=COMPARE_STATE, resident_pid=pid, usage_only=True)
        for key in ("blocker_overlap_ms", "cancel_to_scan_lock_release_ms", "cancel_to_cli_exit_ms"):
            row["metrics"][key] = cancel[key]
        row["audit"]["cancel_wait_scope"] = "usage_wal_observed_scan_lock"
        self.settled()
        self.tree.phase = "exit"
        if self.reader:
            row["metrics"]["resident_stop_to_exit_ms"] = self.reader.stop()
            self.reader = None
        self.settled()
        self.tree.stop_sampling()
        self.tree.check_sampler()
        self.tree.sample(self.args.min_idle, final=True)

    def run(self):
        row = self.rows["preflight"] = compare_row()
        self.before_power = power_state()
        clock_before = power_clock()
        try:
            upgrade = self.preflight()
            undo = ExitStack()
            parked = {}
            try:
                for step in self.fixture["steps"]:
                    row = self.rows[step["operation"]] = compare_row()
                    row["fixture_cases"] = sorted(case for case, operations in self.fixture.get("cases", {}).items()
                                                   if step["operation"] in operations)
                    compare_source(self.home, step, undo, parked, self.trial)
                    final = self.scan(step, row, upgrade)
                    if final is None or any(item.endswith("deadline_exceeded") for item in row["failures"]):
                        return self.rows
                    self.reads(step, final, row)
                row = self.rows["rest"] = compare_row()
                self.rest(row)
            finally:
                # Keep source undo and process cleanup in the same interrupt
                # barrier. If either fails, retain the frozen material.
                with defer_interrupts():
                    self.args.compare_source_restore_unverified = True
                    self.close(row)
                    undo.close()
                    self.args.compare_source_restore_unverified = False
        except Interrupted:
            row["missing"].append("comparison:interrupted")
            raise
        except Polluted as error:
            row["pollution"].append(str(error))
        except MissingComparison as error:
            row["missing"].append(str(error))
        except subprocess.TimeoutExpired:
            row["failures"].append("comparison:command_deadline_exceeded")
        except (OSError, ValueError, TypeError, KeyError, sqlite3.Error, subprocess.SubprocessError):
            row["failures"].append("comparison:io_or_protocol_error")
        except Refusal as error:
            row["failures"].append(str(error))
        finally:
            try:
                self.close(row)
                power_pollution(self.tree.pollution, self.args.power, self.before_power, power_state())
            except (OSError, Refusal, subprocess.SubprocessError):
                row["failures"].append("comparison:final_observation_unavailable")
            if datetime.now(timezone.utc).date().isoformat() != self.fixture["day_utc"]:
                self.tree.pollution.add("business_day_changed")
            slept = asleep_ms(clock_before, power_clock())
            if slept >= 100:
                self.tree.pollution.add("host_slept")
            row["pollution"].extend(sorted(self.tree.pollution))
            emit("comparison_arm", slept_ms=slept, arm=self.arm, trial=self.trial.name, observations=self.rows,
                 host_samples=self.tree.host_samples, cpu_accounting=self.tree.cpu_coverage())
        return self.rows

    def close(self, row):
        if getattr(self, "closed", False):
            return
        self.closed = True
        self.args.compare_cleanup_unverified = True
        with defer_interrupts():
            try:
                self.tree.close()
                if any(not observer.done.is_set() for observer in self.tree.launches) or self.tree.snapshot(capture=False):
                    raise Refusal("comparison:owned_processes_remain")
                self.args.compare_cleanup_unverified = False
            except (OSError, Refusal, subprocess.SubprocessError) as error:
                row["failures"].append("comparison:process_cleanup_unverified")
                raise Refusal("comparison:cannot_prove_owned_process_cleanup") from error
            finally:
                if self.resident_process is not None:
                    for stream in (self.resident_process.stdin, self.resident_process.stdout, self.resident_process.stderr):
                        stream.close()


def run_compare(args, script):
    if sys.platform != "darwin":
        raise Refusal("macOS process accounting and sandbox required")
    root = run_root(args.root)
    entry = root / "input"
    home = entry / "home"
    state = home / COMPARE_STATE
    check_directory(entry, "comparison input", root)
    check_directory(home, "comparison HOME", root)
    check_directory(state, "comparison seed", root)
    if os.path.lexists(home / ".agentdeck"):
        raise Refusal("isolation: comparison HOME contains another state root")
    fixture = compare_fixture(args, entry)
    with exclusive():
        if any(root.glob("m.*/original-state")):
            raise Polluted("previous_control_restore_pending")
        no_runtime(home, COMPARE_STATE)
        args.input_identity = input_digest(home)
        for name in COMPARE_DATABASES:
            path = state / name
            if not path.is_file():
                raise Refusal("comparison fixture lacks a frozen database pair")
            with path.open("rb") as database:
                header = database.read(20)
                if header[:16] != b"SQLite format 3\0" or header[18:20] != b"\x02\x02":
                    raise Refusal("comparison fixture database is not in WAL mode")
        with private_work(root) as work:
            binary = work / "Fixture.app/Contents/Helpers/agentdeck"
            binary.parent.mkdir(mode=0o700, parents=True)
            identity = candidate(args.binary, args.commit, args.sha256, args.build, binary, require_clean=True)
            (work / "traces").mkdir(mode=0o700)
            kernel = Darwin()
            args.power = power_state()
            host = {"machine": command("/usr/sbin/sysctl", "-n", "hw.model"),
                    "os": command("/usr/bin/sw_vers", "-buildVersion"), "architecture": os.uname().machine,
                    "memory_bytes": int(command("/usr/sbin/sysctl", "-n", "hw.memsize")),
                    "logical_cpus": kernel.cpu_count, "power": args.power, "sqlite_probe": sqlite3.sqlite_version,
                    "host_tag": canonical_digest(os.uname().nodename)}
            plan = {key: getattr(args, key) for key in ("scenario", "pairs", "reads", "idle_seconds",
                                                        "hold_ms", "timeout", "min_idle", "max_foreign_cpu")}
            plan.update(day_utc=fixture["day_utc"], clock="monotonic", journal="WAL", script_sha256=sha256(script))
            baseline = compare_fingerprint(identity, args.fixture_sha256, args.input_identity, host, plan)
            emit("run", mode="compare", candidate=identity, fixture_sha256=args.fixture_sha256,
                 input=args.input_identity, host=host, plan=plan, baseline_id=baseline)
            initial_pollution = set()
            power_pollution(initial_pollution, args.power, args.power, args.power)
            if initial_pollution:
                raise Polluted(",".join(sorted(initial_pollution)))
            original = work / "original-state"
            try:
                with defer_interrupts():
                    rename_new(state, original)
                env = isolated_env(root, home, work, "UTC", COMPARE_STATE)
                env["AGENTDECK_TEST_HOME"] = str(home)
                env["GODEBUG"] = "containermaxprocs=0"
                pairs = []

                def invoke(arm):
                    if (getattr(args, "compare_cleanup_unverified", False)
                            or getattr(args, "compare_source_restore_unverified", False)):
                        raise Polluted("comparison:process_cleanup_unverified")
                    with restored_inputs(args, home, original, COMPARE_STATE):
                        if sha256(binary) != args.sha256:
                            raise Refusal("comparison: candidate copy changed")
                        trial = work / f"pair-{index}-{arm}"
                        trial.mkdir(mode=0o700)
                        return CompareArm(args, arm, fixture, trial, binary, home, work, env, kernel).run()

                steps = ("preflight", *(step["operation"] for step in fixture["steps"]), "rest")
                for index in range(1, args.pairs + 1):
                    pair = comparison_pair(index, steps, invoke)
                    emit("comparison_pair", **{key: value for key, value in pair.items() if key != "arms"})
                    pairs.append(pair)
                    if pair["failures"] or getattr(args, "compare_cleanup_unverified", False):
                        break
                return compare_report(pairs, args.pairs, baseline, args.baseline_id)
            finally:
                with defer_interrupts():
                    if original.exists():
                        if getattr(args, "compare_cleanup_unverified", False) or getattr(args, "compare_source_restore_unverified", False):
                            emit("comparison_recovery", reason="cleanup_unverified", directory=str(work))
                        else:
                            rename_new(original, state)
                            if input_digest(home) != args.input_identity:
                                raise Refusal("comparison: frozen input did not restore")


# lifecycle: an isolated App on a real desktop, and the CLI beside it.
#
# It launches the App it is given, so it belongs to a machine where that is
# allowed and an operator sits in front of the screen. What only eyes can tell
# is asked on the terminal; what was not answered is missing, never passed.
#
# What a run takes for granted:
# - One person runs it in one session and stays in front of the screen.
# - Until it ends nobody changes the acceptance HOME, the run's own directory
#   or the input fixture other than by the steps of this script, and no other
#   process writes to any of them. One of those steps changes a source: the
#   script adds two session files of its own below .codex/sessions in the HOME.
#   They stay there.
# - The App bundle and the separate CLI come from this build, and their digests
#   were recorded when that build was complete.
# The script does not defend against anything else. Two such cases are known and
# left as they are: a library inside the bundle whose path leads out of it
# through a link, and `control` taking over a state directory that somebody
# else made during a trial that began without one.
#
# It never says "pass". It lists what failed and what is missing, and a person
# decides. What cannot be told is missing: a drain within a second of its
# budget, a publication that is not there or incomplete, and the setting turned
# on again around a sleep. While the setting is off, all that it can show is that
# no publication with the change was seen.
#
# Once the assembled candidate carries Sparkle, the load paths of its libraries
# are read and checked once at assembly, as an item of the assembly checklist;
# this script does not do that.
ACCEPTANCE_HOME = re.compile(r"/private/tmp/agentdeck-menubar-acceptance\.[A-Za-z0-9]{6}/home")
DRAIN_BUDGET_MS = 25_000
# The App reads the duration, cuts it to whole milliseconds and then writes the
# record; the end of a process is seen a moment after it. How much later either
# is, nothing tells. Up to this much is allowed for, in both directions.
DRAIN_SLACK_MS = 1_000
# EOF: the reader ends its query and clears its pools by itself.
ORPHAN_READER_MS = 10_000
# A newly started worker meets the running one at the scan lock and leaves.
WORKER_HANDOVER_MS = 2_000
# Nothing may start again for this long after the last command beside the exit.
QUIET_MS = 2_000
# The App starts updates for source changes at least 30 seconds apart. Only
# after that is a change that was not read one that it did not follow.
AUTOMATIC_MS = 45_000
PUBLICATION_BYTES = 8 << 20
# A command that waits for nothing may meet a running round. Once the state is
# quiet, the same command has to succeed.
BUSY_RETRY_SECONDS = 60
# The end of a command is seen a moment after it. One that ended this shortly
# after the request is not proven to have been running then.
REQUEST_SLACK = 0.05
# The system log may show a record a moment after it was written.
LOG_ATTEMPTS = 5
# What a process that was asked to end gets before it is ended.
STOP_SECONDS = 5
ROUTES = ("user", "terminate", "sigterm")
CLI_CALLS = {
    "scan": ("--format", "ndjson", "scan"),
    "read": ("--format", "json", "desktop", "snapshot", "--wire-version", "2"),
    "maintain": ("--format", "json", "usage", "rebuild"),
}
DISPLAYS = {"menu_bar_display": "菜单栏面板显示的数据完整，并与 CLI 一致"}
# The App this mode starts carries no extension, so no Widget on the screen can
# be this run's. It is asked about nowhere and always reported as missing.
NOT_OBSERVED_HERE = "widget_display:needs_separate_evidence_of_the_same_candidate"
# Both literals are compiled only under DEBUG && !AGENTDECK_PERF, in the code
# that leaves no way to the account's own state while AGENTDECK_TEST_HOME is
# set. A Release or Perf App has neither (AgentDeckApp/AgentDeckApp.swift).
ISOLATING_BUILD = (
    b"AgentDeck Debug requires an isolated AGENTDECK_TEST_HOME or AGENTDECK_ALLOW_DEBUG_REAL_STATE=1.\n",
    b"com.kitdine.agentdeck.acceptance-prefs.",
)
DEBUG_APP_GROUP = "N2FZ2FNRTU.group.com.kitdine.agentdeck.debug"
APP_GROUP_ENTITLEMENT = b"com.apple.security.application-groups"
OBSERVATIONS = {
    "running": {
        **DISPLAYS,
        "panel_closed": "打开面板后关闭，App 继续运行，再打开时数据仍在",
    },
    "suspended": DISPLAYS,
    "slept": DISPLAYS,
    "upgraded": DISPLAYS,
}


def process_role(arguments):
    words = arguments.split()
    if "desktop-resident" in words:
        return "reader"
    if "scan-worker" in words:
        return "worker"
    if "telemetry" in words and "serve" in words:
        return "listener"
    return "call"


def app_processes(rows, app_pid, paths, bundles):
    """{pid: (ppid, role)} for the App, what it started, and any helper that
    still runs from one of the bundles without it."""
    found = {app_pid} & rows.keys()
    while more := {pid for pid, (parent, _) in rows.items() if parent in found} - found:
        found |= more
    found |= {pid for pid in rows if (path := paths.get(pid)) and
              any(path.startswith(bundle + "/Contents/Helpers/") for bundle in bundles)}
    return {pid: (rows[pid][0], "app" if pid == app_pid else process_role(rows[pid][1])) for pid in sorted(found)}


def intervals(samples, field):
    """Collapse samples to [start_ms, end_ms, key, value] runs. A run ends with
    the first sample that no longer shows it."""
    start, runs, current = samples[0]["at"] if samples else 0, [], {}
    for sample in samples:
        now, seen = ms(sample["at"] - start), dict(sample[field])
        for key in [key for key in current if key not in seen or current[key][1] != seen[key]]:
            since, value = current.pop(key)
            runs.append([since, now, key, value])
        for key, value in seen.items():
            current.setdefault(key, (now, value))
    end = ms(samples[-1]["at"] - start) if samples else 0
    return sorted([*runs, *([since, end, key, value] for key, (since, value) in current.items())],
                  key=lambda run: (run[0], str(run[2])))


def longest_ms(samples, test):
    """The longest unbroken run of samples that show it."""
    longest, since = 0, None
    for sample in samples:
        since = (sample["at"] if since is None else since) if test(sample) else None
        longest = max(longest, ms(sample["at"] - since) if since is not None else 0)
    return longest


# What the CLI was asked while the phase's own event was going on.
WINDOWS = {"quit": "calls_requested_during_exit", "crashed": "calls_requested_during_exit",
           "suspended": "calls_while_suspended", "upgraded": "calls_without_a_bundle"}


def judge_calls(calls, names=tuple(CLI_CALLS)):
    """The CLI works in every phase. A busy answer counts only once the same
    command of the same executable has succeeded after it: another one says
    nothing of this one. An error that a command reported is one whatever it
    exits with."""
    def failed(attempt):
        return attempt["status"] != 0 or attempt["code"] is not None

    failures = []
    for name in names:
        by_image = {}
        for attempt in calls.get(name) or []:
            by_image.setdefault(attempt["image"], []).append(attempt)
        if not by_image:
            failures.append(f"{name}:not_run")
        for attempts in by_image.values():
            if failed(attempts[-1]):
                failures.append(f"{name}:{attempts[-1]['code'] or 'exit_%s' % attempts[-1]['status']}")
            elif any(failed(a) and a["code"] != "state_busy" for a in attempts[:-1]):
                failures.append(f"{name}:failed_before_success")
    return list(dict.fromkeys(failures))


def judge_writers(phase):
    failures = []
    if phase.get("two_workers_ms", 0) > WORKER_HANDOVER_MS:
        failures.append("more_than_one_scan_writer")
    if phase.get("foreign_scan_owners"):
        failures.append("scan_lock_held_by_a_dead_or_foreign_process")
    return failures


def unseen_in_window(phase):
    """The commands that were never under way during the phase's own event. An
    App killed outright leaves no time to start one: the scan that was running
    then is asked about instead. Two bundles that change places at once leave
    no time without one."""
    if phase["phase"] not in WINDOWS or phase["phase"] == "crashed" or phase.get("how") == "exchange":
        return []
    calls = phase.get(WINDOWS[phase["phase"]]) or {}
    return [name for name in CLI_CALLS if not any(attempt.get("in_window") for attempt in calls.get(name) or [])]


def drain_starts(records, asked_ms, ended_ms, slept_ms):
    """When the App began to drain, by each of its records; nothing when the
    clocks no longer tell. They go apart with a sleep, and a moment outside the
    time in which it can have begun shows that they did."""
    began = [each["began_ms"] for each in records]
    return began if abs(slept_ms) <= 1 and all(asked_ms <= at <= ended_ms for at in began) else []


def drain_budget(records, asked_ms, ended_ms, slept_ms, query_faults):
    """("failed" | "met" | "missing", why) of the 25 seconds from the begin of
    the drain to the end of the process, from all that was seen of one exit:
    the App's records of any query, the earliest moment of the request, the end
    of the process, the time asleep since the request, and the queries that
    went wrong. The order in which they came does not matter.

    None of these times is exact, so they only say that the drain took at least
    and at most so long. At least: the duration in a record, which was written
    before the process was gone. At most: the time from before anybody asked to
    the end. The time from the begin that a record tells to the end says both,
    with DRAIN_SLACK_MS either way. When 25 seconds lie in between, it is
    missing."""
    whole = [ended_ms - at for at in drain_starts(records, asked_ms, ended_ms, slept_ms)]
    at_least = max([0, *(each["ms"] for each in records), *(took - DRAIN_SLACK_MS for took in whole)])
    at_most = min([ended_ms - asked_ms + max(0, slept_ms), *(took + DRAIN_SLACK_MS for took in whole)])
    if any(not each["within_budget"] for each in records):
        return "failed", "the_app_said_so"
    if at_least > DRAIN_BUDGET_MS:
        return "failed", "took_longer"
    if at_most <= DRAIN_BUDGET_MS:
        return "met", "took_no_longer"
    if whole:
        return "missing", "too_close_to_the_budget"
    if records:
        return "missing", "only_a_lower_bound"
    return "missing", "log_query_failed" if query_faults else "no_record"


# on: the setting is on and a source changes. off: it is off and another one
# changes. on_again: it is turned on, and nothing changes any more.
AUTOMATIC_STEPS = ("on", "off", "on_again")


def automatic_update(step, seen):
    """("failed" | "met" | "missing", why) of one step. What counts is whether
    a full publication lists the session that this script added: then a round
    has read that change, both domains were complete, and the result was put in
    place. That it is not listed says something only if the publication is
    complete and the sessions of this client are not excluded. A worker process
    tells none of that. It may serve several rounds or fail in one, and another
    cause may have started it, so it never fails or passes a step."""
    each = seen.get(step)
    if seen.get("client_excluded"):
        return "missing", "the_sessions_of_this_client_are_excluded"
    if each is None:
        return "missing", "not_taken"
    if step == "on_again":
        # Waking up asks for the same reconciliation as the setting.
        if abs(each["slept_ms"]) > 1:
            return "missing", "the_setting_and_a_wake_cannot_be_told_apart"
        # Listed before the setting came back, it says nothing of what came then.
        if (seen.get("off") or {}).get("listed") is not False:
            return "missing", "the_change_was_not_known_to_be_outstanding"
    if each["listed"]:
        if step == "off":
            return "failed", "a_source_change_was_followed_while_automatic_updates_were_off"
        return ("met", "followed") if each["complete"] else ("missing", "publication_incomplete")
    if each["listed"] is None:
        return "missing", each["why"]
    if seen.get("client_excluded") is None:
        return "missing", "exclusions_not_readable"
    if step == "off":
        # Not that nothing was scanned: a short scan that published nothing may
        # have come and gone between two samples.
        return ("missing", "a_worker_of_unknown_cause") if each["workers"] else ("met", "no_publication_with_the_change_was_seen")
    if each["still_working"]:
        return "missing", "a_scan_was_still_running"
    return "failed", ("a_source_change_was_not_followed" if step == "on" else
                      "the_outstanding_change_was_not_followed_after_automatic_updates_came_back")


def unproven(phase):
    """What nothing tells either way. What is known to have failed is never
    here: judge_phase has it."""
    if phase["phase"] == "running":
        verdicts = {step: automatic_update(step, phase.get("automatic_update") or {}) for step in AUTOMATIC_STEPS}
        return [f"automatic_update:{step}:{why}" for step, (verdict, why) in verdicts.items() if verdict == "missing"]
    if phase["phase"] not in ("quit", "crashed"):
        return []
    gaps = []
    if phase.get("exit") and not phase["exit"]["in_time"]:
        # Nobody saw the App after its time was up, and its end was noticed only
        # then. It may have ended just before that.
        gaps.append("exit_in_time")
    if phase.get("request") is None:
        gaps.append("request_time")
    if phase["phase"] == "quit" and phase.get("exit"):
        verdict, why = drain_budget(**phase["exit"]["drain"])
        if verdict == "missing":
            gaps.append(f"drain_duration:{why}")
    if not phase.get("scan_across_the_request"):
        gaps.append("cli_running_across_the_exit")
    return gaps


def judge_phase(phase):
    name = phase["phase"]
    failures = judge_calls(phase.get("calls", {}))
    if name in WINDOWS:
        window = phase.get(WINDOWS[name]) or {}
        failures += [f"{WINDOWS[name]}:{failure}" for failure in judge_calls(window) if not failure.endswith(":not_run")]
    failures += judge_writers(phase)
    if name in ("quit", "crashed"):
        ended = phase.get("exit")
        if ended is None:
            failures.append("app_did_not_exit")
        elif name == "quit":
            if ended["status"] != 0:
                failures.append("app_exit_status")
            if drain_budget(**ended["drain"])[0] == "failed":
                failures.append("drain_budget_missed")
        elif ended["status"] != -signal.SIGKILL:
            failures.append("app_exit_status")
        # After a crash nobody waits for them; they have to end alone.
        if name == "quit" and phase.get("children_at_exit"):
            failures.append("children_outlived_the_app")
        if phase.get("left"):
            failures.append("processes_left_behind")
        if phase.get("started_after_exit"):
            failures.append("work_replayed_after_exit")
        kept = phase.get("kept_cli")
        if kept is None or kept["status"] != 0 or kept["code"] is not None:
            failures.append("cli_started_before_the_exit_did_not_finish")
    else:
        if name != "not_started" and not phase.get("app_alive"):
            failures.append("app_not_running")
        if name in ("running", "suspended", "slept", "upgraded") and not phase.get("reader_seen"):
            failures.append("no_read_only_child")
    if name == "running":
        verdicts = [automatic_update(step, phase.get("automatic_update") or {}) for step in AUTOMATIC_STEPS]
        failures += [why for verdict, why in verdicts if verdict == "failed"]
    if name == "slept" and not phase.get("slept_ms", 0) > 0:
        failures.append("no_real_sleep_observed")
    if name == "upgraded" and not phase.get("new_bundle"):
        failures.append("old_bundle_still_running")
    return failures


def judge_lifecycle(phases, real_sleep):
    """Every phase has to be run and hold, and every question to be answered
    yes. Simulated and real power events never stand in for each other. Without
    a Widget of its own this mode alone never amounts to a pass."""
    failures, missing = [], [NOT_OBSERVED_HERE]
    wanted = ["not_started", "running", *(f"quit:{route}" for route in ROUTES), "crashed", "suspended", "upgraded", "slept"]
    by_name = {}
    for phase in phases:
        key = phase["phase"] + (f":{phase['route']}" if phase["phase"] == "quit" else "")
        by_name.setdefault(key, phase)
        failures += [f"{key}:{failure}" for failure in judge_phase(phase)]
        missing += [f"{key}:{WINDOWS[phase['phase']]}:{name}" for name in unseen_in_window(phase)]
        missing += [f"{key}:{gap}" for gap in unproven(phase)]
        for question in OBSERVATIONS.get(phase["phase"], {}):
            answer = phase.get("observed", {}).get(question)
            if answer is None:
                missing.append(f"{key}:{question}")
            elif not answer:
                failures.append(f"{key}:{question}")
    missing += [name for name in wanted if name not in by_name]
    if real_sleep and "slept" in missing:
        failures.append("slept:not_run")
    return {"verdict": "fail" if failures else "incomplete",
            "failures": failures, "missing": missing}


def acceptance_home(path):
    if not ACCEPTANCE_HOME.fullmatch(str(path)):
        raise Refusal("isolation: --home must be /private/tmp/agentdeck-menubar-acceptance.XXXXXX/home")
    check_directory(path.parent, "acceptance root")
    check_directory(path, "acceptance HOME", path.parent)
    if stat.S_IMODE(path.stat().st_mode) != 0o700:
        raise Refusal("isolation: acceptance HOME must have mode 0700")
    for _ in inventory(path, writable=True):
        pass
    return path


def app_slices(data):
    """The images of a thin or universal 64-bit Mach-O executable."""
    if data[:4] == b"\xca\xfe\xba\xbe":
        count = int.from_bytes(data[4:8], "big")
        if not 0 < count <= 8:
            raise Refusal("isolation: --app has a malformed executable")
        rows = [[int.from_bytes(data[start + at:start + at + 4], "big") for at in (8, 12)]
                for start in range(8, 8 + 20 * count, 20)]
        images = [data[offset:offset + size] for offset, size in rows]
    else:
        images = [data]
    if any(image[:4] != b"\xcf\xfa\xed\xfe" for image in images):
        raise Refusal("isolation: --app has no native executable")
    return images


def outside_code(image, file, bundle):
    """A library or search path of this image that leads out of the bundle and
    the system: dyld would load it without any digest noticing."""
    bases = {"@loader_path": file.parent, "@executable_path": bundle / "Contents/MacOS"}
    if image[12:16] == b"\2\0\0\0":
        bases["@executable_path"] = file.parent
    at = 32
    for _ in range(int.from_bytes(image[16:20], "little")):
        kind, size = struct.unpack_from("<2I", image, at)
        if size < 8 or at + size > len(image):
            raise Refusal("isolation: --app has a malformed executable")
        # LC_LOAD_DYLIB, WEAK, REEXPORT, LAZY, UPWARD and LC_RPATH
        if kind & 0x7fffffff in (0x0c, 0x18, 0x1f, 0x20, 0x23, 0x1c):
            start = at + struct.unpack_from("<I", image, at + 8)[0]
            name = os.fsdecode(image[start:at + size].split(b"\0", 1)[0])
            base, _, rest = name.partition("/")
            if ".." in rest.split("/") and base not in bases:
                return name
            inside = base == "@rpath" or base in bases and Path(os.path.normpath(bases[base] / rest)).is_relative_to(bundle)
            if not inside and not (name + "/").startswith(("/usr/lib/", "/System/Library/")):
                return name
        at += size
    return None


def bundle_digest(path):
    """One digest of every name, mode, link and byte below a bundle."""
    def onerror(error):
        raise error

    digest = hashlib.sha256()
    for directory, folders, files in os.walk(path, onerror=onerror):
        folders.sort()
        for name in sorted(files + folders):
            entry = Path(directory, name)
            info = entry.lstat()
            if stat.S_ISLNK(info.st_mode):
                if not entry.resolve().is_relative_to(path):
                    raise Refusal("isolation: --app links outside itself")
                content = "link " + os.readlink(entry)
            elif stat.S_ISDIR(info.st_mode):
                content = f"folder {stat.S_IMODE(info.st_mode):o}"
            elif stat.S_ISREG(info.st_mode):
                # A second name could lie outside and change the file there.
                if info.st_nlink != 1:
                    raise Refusal("isolation: --app shares a file with another name")
                content = f"{stat.S_IMODE(info.st_mode):o} {sha256(entry)}"
            else:
                raise Refusal("isolation: --app holds something that is no file")
            digest.update(f"{entry.relative_to(path)}\0{content}\n".encode("utf-8", "surrogateescape"))
    return digest.hexdigest()


def admit_app(path, commit, pinned):
    """Proves from the bytes alone, before anything of it runs, that this App
    can only use the home it is given, and that it is the one its build
    recorded. The helper names its commit itself; the Swift part does not, so
    only the recorded digest of the whole bundle ties the two together."""
    acceptance_app(path)
    if bundle_digest(path) != pinned:
        raise Refusal("isolation: --app is not the bundle that --app-sha256 pins")
    executable, helper = acceptance_app(path)
    with (path / "Contents/Info.plist").open("rb") as stream:
        info = plistlib.load(stream)
    if info.get("AgentDeckAppGroupIdentifier") != DEBUG_APP_GROUP:
        raise Refusal("isolation: --app does not name the Debug App Group")
    if "LSEnvironment" in info:
        raise Refusal("isolation: --app brings an environment of its own")
    for image in app_slices(executable.read_bytes()):
        if not all(marker in image for marker in ISOLATING_BUILD):
            raise Refusal("isolation: --app is no Debug build; it would use this account's own state")
        # The acceptance copy is signed again without entitlements.
        if APP_GROUP_ENTITLEMENT in image:
            raise Refusal("isolation: --app is entitled to an App Group")
    for file in sorted(path.rglob("*")):
        if file.is_symlink() or not file.is_file():
            continue
        data = file.read_bytes()
        if data[:4] not in (b"\xcf\xfa\xed\xfe", b"\xca\xfe\xba\xbe"):
            continue
        for image in app_slices(data):
            if (name := outside_code(image, file, path)) is not None:
                raise Refusal(f"isolation: {file.relative_to(path)} loads code from outside: {name}")
    settings = go_build(helper.read_bytes(), "--app helper")[1]
    if settings.get("vcs.revision") != commit or settings.get("vcs.modified") != "false" or settings.get("GOOS") != "darwin":
        raise Refusal("isolation: --app does not carry a helper of the pinned clean commit")
    if bundle_digest(path) != pinned:
        raise Refusal("isolation: --app changed while it was checked")


def acceptance_app(path):
    """Only a renamed acceptance copy: never the installed App or a build that
    would answer for it."""
    match = re.fullmatch(r"AgentDeckAcceptance-([a-z0-9]+)\.app", path.name)
    if match is None or not path.is_absolute() or path.resolve(strict=True) != path:
        raise Refusal("isolation: --app must be a physical AgentDeckAcceptance-<suffix>.app")
    if any(part.casefold() in {"applications", "caskroom"} for part in path.parts):
        raise Refusal("isolation: --app is in an installation directory")
    with (path / "Contents/Info.plist").open("rb") as stream:
        info = plistlib.load(stream)
    if info.get("CFBundleIdentifier") != "com.kitdine.agentdeck.acceptance." + match[1]:
        raise Refusal("isolation: --app has no acceptance identity")
    # The name is fixed: joined to a path, an absolute one would replace it.
    if info.get("CFBundleExecutable") != "AgentDeck":
        raise Refusal("isolation: --app names another executable")
    if (path / "Contents/PlugIns").exists():
        raise Refusal("isolation: --app still carries its extensions")
    executable, helper = path / "Contents/MacOS/AgentDeck", path / "Contents/Helpers/agentdeck"
    for each in (executable, helper):
        if each.resolve() != each or not stat.S_ISREG(each.lstat().st_mode) or not os.access(each, os.X_OK):
            raise Refusal("isolation: --app lacks its executable or helper")
    return executable, helper


# handoff: what an update of the App meets, on the same terms as lifecycle.
#
# The App is asked from outside to leave, the way Sparkle does, and its bundle
# is replaced only once it is gone. Then the CLI of a stand-in installation is
# started while its own bundle is replaced. Both kinds of replacement happen
# only between copies that this run made. None of it is Sparkle itself.
REPLACEMENTS = ("move", "exchange")
# Where the command stands when its bundle is taken away: the account lookup at
# which it is held, or None. An acceptance build pauses at the n-th one. The
# CLI looks the account up once inside every resolution, between finding its
# own executable and looking for the recorded one, and on its own after the
# default root was chosen (2) and before the ownership lock is taken (4).
# Inside the last resolution (5) it holds that lock.
CLI_POINTS = {
    "start": None,
    "before_selection": None,
    "within_selection": 1,
    "before_recheck": 2,
    "within_recheck": 3,
    "before_recheck_under_lock": 4,
    "within_recheck_under_lock": 5,
    "between_rounds": None,
    "explicit_before_start": None,
    "explicit_started": 1,
}
UNRESOLVED, NO_RECEIPT = "refused:executable_unresolved", "refused:receipt_missing"
# What H4 says comes of the command while the path is missing. Between two
# rounds nothing tells where the next resolution was, so both reasons are right.
# Two bundles that change places leave the path whole: then everything goes on
# with the installed state, and a watch until it is stopped.
WITHOUT_THE_PATH = {
    "start": {"not_started"},
    "before_selection": {"default_isolated"},
    "within_selection": {"default_isolated"},
    "before_recheck": {UNRESOLVED},
    "within_recheck": {NO_RECEIPT},
    "before_recheck_under_lock": {UNRESOLVED},
    "within_recheck_under_lock": {NO_RECEIPT},
    "between_rounds": {UNRESOLVED, NO_RECEIPT},
    "explicit_before_start": {"explicit"},
    "explicit_started": {"explicit"},
}
ROOTS = ("installed", "default_isolated", "explicit")
SESSIONS = ("--format", "json", "session", "list")
WATCH = ("--format", "ndjson", "watch", "--interval", "200ms")
# A watch that is asked to end finishes what it is at and exits with 0. Its end
# is seen a moment late, so up to DRAIN_SLACK_MS more tells nothing.
WATCH_STOP_MS = 10_000
# A command that is held gives up after two minutes (resolver_acceptance.go).
# Its start is seen a moment late.
PAUSE_MS = 110_000
# No run of this script tells these, whatever it finds.
ELSEWHERE = ("sparkle_replacement:needs_the_assembled_candidate",
             "ownership_lock_of_the_app:needs_ResidentHandoffTests_of_the_same_candidate")
PROTOCOL = {"installed", "stopped"}.union(*WITHOUT_THE_PATH.values())
# A watch that was asked to end and was ended by that signal before it can have
# listened to it.
NOT_YET_LISTENING = "ended_before_it_listened"


# What is judged of a command beside a replacement, in two layers, as
# docs/topics/helper-resident-service/architecture.md lists them. The names of
# the arguments are what a rule reads: it is given that evidence and nothing
# else. All but `how`, `point`, `touched` and `outcome` are one record each, of
# one moment: the name says which. So a rule that needs to know whether the
# command was there when its lock was looked at reads that look and no later
# one. A rule of the first layer says what is proven to be wrong, and no other
# rule and no missing evidence takes that back. One of the second layer says
# what nothing tells, and only ever adds to what is missing.
OF_A_COMMAND = ("bundles", "roots_before", "lock_before", "replaced", "start_error", "lock_look", "release_look",
                "watch_before", "watch_beside", "session", "watch_through", "watch_after", "watch_end", "asked", "answer",
                "path_after", "lock_after", "roots_after", "next_command", "next_isolated")
OF_TWO_SCANS = ("bundles", "lock_before", "lock_look", "release_look", "scans", "workers", "retries", "isolated")


def what_changed(roots_before, roots_after):
    return {root: roots_before[root] != roots_after[root] for root in ROOTS}


def what_came_of_it(point, start_error, asked, answer, touched):
    """The outcome, from what the command answered and the traces it left. An
    error that it reported is its outcome, whatever it exits with. "unknown"
    when it says that it succeeded and nothing shows where."""
    if start_error is not None:
        return "not_started" if start_error["error"] == "ENOENT" else "start_failed:" + start_error["error"]
    if answer["overdue"]:
        return "did_not_end"
    status, code = answer["status"], answer["code"]
    asked = asked is not None and asked["alive"]
    if code == "state_ownership_refused" and answer["resource"] == "state_root" and (status == 1 or status == -signal.SIGTERM and asked):
        # It no longer listens to signals when it reports this.
        return f"refused:{answer['reason']}"
    if status == -signal.SIGTERM and asked and code is None and not answer["told"]:
        return NOT_YET_LISTENING
    if status != 0 or code is not None:
        return f"error:{code or status}"
    if point == "between_rounds":
        return "stopped" if asked else "ended_on_its_own"
    isolated = [root for root in ROOTS[1:] if touched[root]]
    if answer["installed_data"]:
        return "installed" if not isolated else "unknown"
    return isolated[0] if len(isolated) == 1 else "unknown"


# What some of the rules take for granted, each proven by evidence of its own.

def never_gone(how, replaced, path_after):
    return how == "exchange" and not replaced["path_missing"] and not path_after["path_missing"]


def gone_since(how, replaced, path_after):
    return how == "move" and replaced["path_missing"] and path_after["path_missing"]


def was_held(look):
    """At the moment of this look it had paused, it was there, and it cannot
    have gone on by itself. Nothing that was seen later takes that back."""
    return look is not None and look["paused"] and look["alive"] and look["after_ms"] < PAUSE_MS


def had_chosen(point, lock_before, lock_look, release_look, watch_before, watch_after):
    """That it had settled on the installed state while its path was whole:
    one look that shows it is enough. A lock that nobody held before this
    watch started is its own."""
    if point == "between_rounds":
        return watch_before["told"] or lock_before["lock"] == "free" and any(look is not None and look["lock"] == "held" for look in (watch_before, watch_after))
    return any(was_held(look) for look in (lock_look, release_look)) and CLI_POINTS[point] > 1


def at_its_place(how, point, replaced, path_after, release_look, watch_before):
    """Where it stood when its bundle was replaced. One that was still held
    when it was let go had been held through the replacement, and a watch that
    was once over its first round stays over it."""
    if not never_gone(how, replaced, path_after) and not gone_since(how, replaced, path_after):
        return False
    if point == "between_rounds":
        return completed(watch_before["events"])
    return CLI_POINTS[point] is None or was_held(release_look)


def time_to_stop(asked, answer):
    """How long it took to end since it was asked to, if it was."""
    return answer["ended_ms"] - asked["at_ms"] if asked is not None and asked["alive"] else None


# First layer: what is proven to be wrong.

def beyond(point, outcome, touched, allowed):
    """What it did that is not among the outcomes it may have there."""
    if outcome not in allowed:
        yield f"came_out_as:{outcome}"
    # A watch used the installed state before, and it still closes it.
    roots = allowed | {"installed"} if allowed & {"installed", "stopped"} or point == "between_rounds" else allowed
    yield from (f"{root}_state_changed" for root in ROOTS if touched[root] and root not in roots)


def outside_the_protocol(outcome):
    if outcome not in PROTOCOL | {NOT_YET_LISTENING}:
        yield f"came_out_as:{outcome}"


def not_of_this_call(point, outcome, touched):
    """An explicit root is the only one, wherever the command stood. No other
    call uses that one, and a path that was there can be started."""
    if point.startswith("explicit"):
        yield from beyond(point, outcome, touched, {"explicit"})
    else:
        if outcome == "explicit" or outcome == "not_started" and point != "start":
            yield f"came_out_as:{outcome}"
        if touched["explicit"]:
            yield "explicit_state_changed"


def although_the_path_was_whole(how, point, replaced, path_after, outcome, touched):
    if never_gone(how, replaced, path_after) and not point.startswith("explicit"):
        yield from beyond(point, outcome, touched, {"stopped", NOT_YET_LISTENING} if point == "between_rounds" else {"installed"})


def after_it_had_chosen(point, lock_before, lock_look, release_look, watch_before, watch_after, outcome, touched):
    if had_chosen(point, lock_before, lock_look, release_look, watch_before, watch_after):
        if outcome == "default_isolated":
            yield "came_out_as:default_isolated"
        if touched["default_isolated"]:
            yield "default_isolated_state_changed"


def other_than_its_place_allows(how, point, replaced, path_after, release_look, watch_before, outcome, touched):
    """A watch that goes on for the whole timeout without its path comes out as
    stopped here: every round begins with a look at the path."""
    if gone_since(how, replaced, path_after) and at_its_place(how, point, replaced, path_after, release_look, watch_before):
        yield from beyond(point, outcome, touched, WITHOUT_THE_PATH[point])


def changed_although_refused(point, outcome, touched):
    if outcome.startswith(("refused:", "not_started", "start_failed:")):
        yield from (f"{root}_state_changed" for root in ROOTS if touched[root] and (root != "installed" or point != "between_rounds"))


def changed_both_default_roots(touched):
    if touched["installed"] and touched["default_isolated"]:
        yield "both_default_states_changed"


def lock_held_before_the_start(lock_before):
    if lock_before["lock"] == "held":
        yield "ownership_lock_held_before_the_start"


def lock_held_after_the_end(lock_after):
    if lock_after["lock"] == "held":
        yield "ownership_lock_held_after_the_end"


def no_lock_when_due(point, lock_look):
    if point == "within_recheck_under_lock" and was_held(lock_look) and lock_look["lock"] == "free":
        yield "no_ownership_lock_while_it_used_the_state"


def lock_held_too_early(point, lock_before, lock_look):
    if point != "within_recheck_under_lock" and was_held(lock_look) and lock_look["lock"] == "held" and lock_before["lock"] == "free":
        yield "ownership_lock_held_before_it_was_due"


def not_at_its_pause_in_time(lock_look):
    """It had neither paused nor ended when the time for that was up. Whatever
    it came to later does not take that back."""
    if lock_look is not None and lock_look["overdue"]:
        yield "neither_paused_nor_ended_in_time"


def scan_not_completed_in_time(watch_before, watch_through, watch_after):
    """It had neither completed the scan that was waited for nor ended when the
    time for that was up. One that it told of later came too late."""
    for when, look in (("before", watch_before), ("beside", watch_through), ("after", watch_after)):
        if look is not None and look["overdue"]:
            yield f"no_completed_scan_in_time_{when}_the_replacement"


def went_on_without_its_path(how, point, replaced, path_after, release_look, watch_before, watch_end):
    """Every round begins with a look at the path, so a watch that was over its
    first one has to end by itself. It was still there when the time for that
    was up, whatever it reported at its end."""
    if watch_end is not None and watch_end["overdue"] and at_its_place(how, point, replaced, path_after, release_look, watch_before):
        yield "went_on_without_its_path"


def watch_without_its_lock(how, replaced, path_after, lock_before, watch_before, watch_after, outcome, touched):
    """A watch keeps the lock from before its first scan to its end. Without a
    sign that it uses the installed state it may not have come to that yet.
    Only that state is ever refused for want of an installation, and a watch
    uses one state all the time."""
    due, installed = False, never_gone(how, replaced, path_after) or outcome in (UNRESOLVED, NO_RECEIPT) or touched["installed"]
    for when, look in (("before", watch_before), ("after", watch_after)):
        if look is not None:
            due = due or look["told"] and (when == "before" or installed)
            if due and look["lock"] == "free" and look["alive"]:
                yield f"no_ownership_lock_{when}_the_replacement"
            due = due or look["lock"] == "held" and lock_before["lock"] == "free"


def ended_before_the_replacement(watch_before):
    if watch_before is not None and (watch_before["reported"] or not watch_before["alive"]):
        yield "ended_before_the_replacement"


def too_long_to_stop(asked, answer):
    if (time_to_stop(asked, answer) or 0) > WATCH_STOP_MS + DRAIN_SLACK_MS:
        yield "took_too_long_to_stop"


def next_did_not_end(next_command):
    """Nor does an exit with 0 that came after its time was up."""
    if next_command is not None and next_command["overdue"]:
        yield "next_command:did_not_end"


def next_is_not_installed(next_command):
    if next_command is not None and (next_command["status"] != 0 or next_command["code"] is not None or not next_command["installed_data"]):
        yield "next_command:not_the_installed_state"


def next_changed_the_isolated_root(next_isolated):
    if next_isolated is not None and next_isolated["isolated"]:
        yield "next_command:default_isolated_state_changed"


CLI_SIGNALS = (outside_the_protocol, not_of_this_call, although_the_path_was_whole, after_it_had_chosen, other_than_its_place_allows,
               changed_although_refused, changed_both_default_roots, lock_held_before_the_start, lock_held_after_the_end, no_lock_when_due,
               lock_held_too_early, not_at_its_pause_in_time, scan_not_completed_in_time, went_on_without_its_path, watch_without_its_lock,
               ended_before_the_replacement, too_long_to_stop, next_did_not_end, next_is_not_installed, next_changed_the_isolated_root)


# Second layer: what nothing tells.

def place_not_known(how, point, replaced, path_after, release_look, watch_before):
    if not at_its_place(how, point, replaced, path_after, release_look, watch_before):
        yield "not_known_where_the_command_stood"


def another_bundle_ran(how, point, bundles, answer, next_command):
    """What it was made of was seen before it ran. One that starts after an
    exchange is of the new bundle, as is the next command in any case."""
    if answer is not None and answer["image"] != bundles["new" if how == "exchange" and point == "start" else "old"]:
        yield "not_known_to_run_from_the_bundle_of_its_place"
    if next_command is not None and next_command["image"] != bundles["new"]:
        yield "next_command:not_known_to_run_from_the_new_bundle"


def lock_not_readable(lock_before, lock_look):
    if lock_before["lock"] is None:
        yield "ownership_lock_before_the_start_not_readable"
    if lock_look is not None and lock_look["lock"] is None:
        yield "ownership_lock_while_it_was_held_not_readable"


def later_locks_not_readable(lock_after, watch_before, watch_after):
    if lock_after["lock"] is None:
        yield "ownership_lock_after_the_end_not_readable"
    yield from (f"ownership_lock_{when}_the_replacement_not_readable" for when, look in (("before", watch_before), ("after", watch_after))
                if look is not None and look["lock"] is None)


def order_not_known(watch_beside, outcome):
    """One that ended before the replacement had written its answer by then."""
    if watch_beside is not None and watch_beside["reported"] and outcome.startswith("refused:"):
        yield "it_may_have_refused_before_the_replacement"


def change_not_read(how, watch_before, watch_beside, watch_through, answer, next_command):
    """Why it is not known that a round which began after the replacement read
    the session that was added last. A round looks at the bundle when it
    begins, so the one that was under way says nothing of the new bundle, and a
    session is added for it alone. No event names a session. But when all
    before it was completed, the last one is the only change there is, so the
    next completed scan is the one that read it, and the state has it. Each
    record has what was said since the one before it."""
    if how == "move" or watch_through is None:
        return
    if not completed((*watch_before["events"], *watch_beside["events"])):
        yield "an_earlier_change_was_outstanding"
    elif not completed(watch_through["events"]):
        yield "the_round_beside_the_replacement_is_not_known_to_be_over"
    elif not completed(answer["events"]):
        yield "no_completed_scan_after_the_replacement"
    elif next_command is None or next_command["listed"] is not True:
        yield "the_change_is_not_known_to_be_in_the_state"


def did_not_listen_yet(outcome):
    if outcome == NOT_YET_LISTENING:
        yield "asked_to_end_before_it_listened"


def near_the_limit_to_stop(asked, answer):
    if WATCH_STOP_MS < (time_to_stop(asked, answer) or 0) <= WATCH_STOP_MS + DRAIN_SLACK_MS:
        yield "too_close_to_the_limit_to_stop"


def next_not_run(next_command):
    if next_command is None:
        yield "next_command:not_run"


CLI_GAPS = (place_not_known, another_bundle_ran, lock_not_readable, later_locks_not_readable, order_not_known, change_not_read,
            did_not_listen_yet, near_the_limit_to_stop, next_not_run)


def scan_events(text, domain):
    """What a watch said of its scans of one domain, in order."""
    found = []
    for line in text.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if isinstance(event, dict) and event.get("domain") == domain:
            found.append(Seen({key: event.get(key) for key in ("type", "domain", "skipped", "reason")}))
    return found


def completed(events):
    """The last of them says that everything there was has been read."""
    return bool(events) and events[-1]["type"] == "scan_completed" and events[-1]["skipped"] is False and not events[-1]["reason"]


def evidence_of(rule):
    """The names of what a rule reads."""
    return rule.__code__.co_varnames[:rule.__code__.co_argcount]


def told_by(rules, seen):
    """All that these rules say, each of them given its own evidence only."""
    found = []
    for rule in rules:
        found += rule(*[seen[name] for name in evidence_of(rule)])
    return list(dict.fromkeys(found))


def evidence_about(case):
    """All that the rules may read of a command: what was seen, each under its
    own name and None where there was nothing to see, and what that comes to."""
    seen = {**dict.fromkeys(OF_A_COMMAND), **case}
    seen["touched"] = what_changed(seen["roots_before"], seen["roots_after"])
    seen["outcome"] = what_came_of_it(*(seen[name] for name in evidence_of(what_came_of_it)))
    return seen


def judge_cli(case):
    """(failures, missing) of one command beside one replacement."""
    seen = evidence_about(case)
    return told_by(CLI_SIGNALS, seen), told_by(CLI_GAPS, seen)


# The same of two scans that wrote to one state, one from each bundle.

def of_the_bundle(bundles, name, runs):
    """What the runs of this very bundle answered, in order. Which one a run
    was made of is what counts, and not who it was meant to be."""
    return [each for each in runs if each["image"] == bundles[name]]


def a_scan_did_not_end(bundles, scans, retries):
    """In its time. What it answered then, and who got through afterwards, is
    another matter. Every run is of one of the two bundles."""
    for each in (*scans, *retries):
        if each["overdue"]:
            yield ("old" if each["image"] == bundles["old"] else "new") + ":did_not_end"


def a_scan_failed(bundles, scans, retries):
    for name in ("old", "new"):
        attempts = of_the_bundle(bundles, name, (*scans, *retries))
        # That is a gap: busy is an answer, and nothing more came of this one.
        if not only_busy(attempts):
            yield from judge_calls({name: attempts}, (name,))


def only_busy(attempts):
    return len(attempts) == 1 and attempts[0]["code"] == "state_busy"


def scans_changed_the_isolated_root(isolated):
    if isolated["isolated"]:
        yield "default_isolated_state_changed"


def no_other_try(bundles, scans, retries):
    """The other bundle may have got through since. That is only said."""
    yield from (f"{name}:was_busy_and_this_bundle_did_not_try_again" for name in ("old", "new") if only_busy(of_the_bundle(bundles, name, (*scans, *retries))))


def old_scan_not_held(release_look):
    if not was_held(release_look):
        yield "old_scan_not_known_to_have_been_held"


def not_together(release_look, bundles, scans):
    """The old one was there when it was let go, and so has to be the new one.
    The end is seen a moment after it, so one that was seen to end this shortly
    after the other went on may have been over before."""
    if not was_held(release_look) or release_look["image"] != bundles["old"] or not any(
            each["began_ms"] <= release_look["at_ms"] and each["ended_ms"] > release_look["at_ms"] + ms(REQUEST_SLACK)
            for each in of_the_bundle(bundles, "new", scans)):
        yield "not_known_to_run_at_the_same_time"


def no_worker_seen(workers):
    if not workers["pids"]:
        yield "no_scan_worker_was_seen"


WRITER_SIGNALS = (a_scan_did_not_end, a_scan_failed, scans_changed_the_isolated_root, lock_held_before_the_start, no_lock_when_due,
                  not_at_its_pause_in_time)
WRITER_GAPS = (no_other_try, old_scan_not_held, not_together, lock_not_readable, no_worker_seen)


def judge_both_writers(writers):
    seen = {**dict.fromkeys(OF_TWO_SCANS), **writers, "point": "within_recheck_under_lock"}
    return told_by(WRITER_SIGNALS, seen), told_by(WRITER_GAPS, seen)


def judge_rest(rest, owned=False):
    """(failures, missing) once everything that was started is over. `owned`:
    there is an ownership lock whose state can be told."""
    if rest is None:
        return [], ["at_rest:not_observed"]
    failures = [f"lock_left_behind:{name}" for name in rest["locks"]]
    if rest["descendants"]:
        failures.append("processes_left_behind")
    if rest["ownership_lock"] == "held":
        failures.append("ownership_lock_held_at_rest")
    # They may be somebody else's. Nothing tells.
    missing = ["at_rest:processes_of_unknown_origin"] if rest["unsettled"] else []
    if owned and rest["ownership_lock"] is None:
        missing.append("at_rest:ownership_lock_not_readable")
    return failures, missing


def judge_set_up(phase):
    """What made the stand-in installation. A command of it that fails in time
    ends the run at once, so only the time is left to judge."""
    return [f"{name}:did_not_end" for name, answer in phase["commands"].items() if answer["overdue"]]


def judge_installed_cli(phase):
    """(failures, missing) of every command beside one kind of replacement and
    of the two scans after it."""
    failures, missing = judge_writers(phase), []
    parts = {point: (judge_cli, (phase.get("cases") or {}).get(point)) for point in CLI_POINTS}
    parts["writers"] = judge_both_writers, phase.get("writers")
    for name, (judge, seen) in parts.items():
        wrong, unknown = ([], ["not_run"]) if seen is None else judge(seen)
        failures += [f"{name}:{each}" for each in wrong]
        missing += [f"{name}:{each}" for each in unknown]
    return failures, missing


def judge_handoff(phases):
    """Every exit, replacement and command has to be run and hold."""
    failures, missing, seen = [], list(ELSEWHERE), []
    for phase in phases:
        name = phase["phase"]
        key = (f"quit:{1 + sum(each.startswith('quit:') for each in seen)}" if name == "quit" else
               name if name == "set_up" else f"{name}:{phase['how']}")
        seen.append(key)
        if name == "installed_cli":
            wrong, unknown = judge_installed_cli(phase)
        elif name == "set_up":
            wrong, unknown = judge_set_up(phase), []
        else:
            wrong = judge_phase(phase)
            unknown = [*(f"{WINDOWS[name]}:{each}" for each in unseen_in_window(phase)), *unproven(phase)]
        if name not in ("upgraded", "set_up"):
            left, unsure = judge_rest(phase.get("at_rest"), name == "installed_cli")
            wrong, unknown = wrong + left, unknown + unsure
        failures += [f"{key}:{each}" for each in wrong]
        missing += [f"{key}:{each}" for each in unknown]
    wanted = [f"quit:{number}" for number in range(1, 2 + len(REPLACEMENTS))]
    wanted += ["set_up", *(f"{name}:{how}" for name in ("upgraded", "installed_cli") for how in REPLACEMENTS)]
    missing += [key for key in wanted if key not in seen]
    return {"verdict": "fail" if failures else "incomplete", "failures": failures, "missing": missing}


def image_identity(path):
    """What Darwin.image shows of a process that runs this file."""
    return entry_id(path)


def spanning(attempts, request):
    """The one scan that had been running before the earliest moment the
    request can have been made and ended after the latest."""
    if request is None:
        return None
    return next((each for each in attempts if each["began_ms"] < request[0] and
                 each["ended_ms"] > request[1] + ms(REQUEST_SLACK)), None)


DRAIN_RECORD = re.compile(r"app_drain finished=(true|false) within_budget=(true|false) duration_ms=([0-9]+)")


def drain_records(text, pid, timebase):
    """What this App logged of its drain (DesktopLogger.recordDrain): once when
    the budget is over, and once at the end. Each tells when the drain began, on
    the clock that runs through sleep. The App's main thread may have been busy,
    so the request can be older by any time. Both are written before the process
    is gone."""
    records = []
    for line in text.splitlines():
        try:
            entry = json.loads(line)
            match = DRAIN_RECORD.fullmatch(entry["eventMessage"])
            if match and entry["processID"] == pid and entry["subsystem"] == "com.kitdine.agentdeck":
                records.append({"finished": match[1] == "true", "within_budget": match[2] == "true", "ms": int(match[3]),
                                "began": mach_ns(entry["machTimestamp"], timebase) / 1e9 - int(match[3]) / 1_000})
        except (ValueError, KeyError, TypeError):
            continue
    return records


def publication(path):
    """(id, complete, sessions, all) of the full publication the state holds: whether
    both domains were complete, {session: last activity} of those it lists, and
    whether these are all there are. None without one, as before the first.
    What cannot be read, or has no sessions yet, is a ValueError."""
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        return None
    except OSError as error:
        raise ValueError("the publication cannot be read") from error
    with open(descriptor, "rb") as stream:
        if not stat.S_ISREG(os.fstat(descriptor).st_mode):
            raise ValueError("the publication is not a file")
        contents = stream.read(PUBLICATION_BYTES + 1)
    try:
        document = json.loads(contents)
        body = base64.b64decode(document["body"], validate=True)
        if hashlib.sha256(body).hexdigest() != document["checksum"]:
            raise ValueError("the publication is damaged")
        value = json.loads(body)
        header, sessions = value["header"], value["payload"]["data"]["sessions"]
        # One of today only is made in the middle of a round.
        if not header["session_prepared"] or not sessions["available"]:
            raise ValueError("the publication is not a full one")
        items = {each["session_id"]: each.get("last_at", "") for each in sessions["items"]}
        return (header["publication_id"], all(header[each]["state"] == "complete" for each in ("usage_coverage", "session_coverage")),
                items, sessions["total"] <= len(sessions["items"]))
    except (KeyError, TypeError, AttributeError) as error:
        raise ValueError("the publication is not understood") from error


def codex_excluded(path):
    """Whether the index leaves out every Codex session (`session exclude`).
    None when it cannot be read. Nothing is written beside it."""
    try:
        # Without its log nobody has it open, and a read-only reader could not
        # make one.
        alone = not os.path.lexists(f"{path}-wal")
        with closing(sqlite3.connect(path.as_uri() + "?mode=ro" + "&immutable=1" * alone, uri=True, timeout=1)) as index:
            return index.execute("SELECT COUNT(*) FROM session_exclusions WHERE kind='client' AND value='codex'").fetchone()[0] > 0
    except sqlite3.Error:
        return None


def last_error(text):
    """The error of the last answer that has one."""
    found = {}
    for line in text.splitlines():
        try:
            error = json.loads(line).get("error")
        except (ValueError, AttributeError):
            continue
        found = error if isinstance(error, dict) else found
    return found


def process_arguments():
    table = subprocess.run(["/bin/ps", "-axww", "-o", "pid=,ppid=,args="], capture_output=True, text=True,
                           errors="replace", check=True, timeout=10, env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"}).stdout
    rows = {}
    for line in table.splitlines():
        pid, parent, *arguments = line.split(None, 2)
        rows[int(pid)] = (int(parent), arguments[0] if arguments else "")
    return rows


def asleep_ms(before, after):
    """Continuous time minus uptime, which stops while the Mac sleeps."""
    return ms((after[0] - before[0]) - (after[1] - before[1]))


def power_clock():
    return time.clock_gettime(time.CLOCK_MONOTONIC_RAW), time.clock_gettime(time.CLOCK_UPTIME_RAW)


class Once(dict):
    """Records by the names of their moments. Each is given once and stays."""
    def __setitem__(self, name, value):
        if name in self:
            raise TypeError(f"{name} was seen before")
        super().__setitem__(name, value)

    def stays(self, *_arguments, **_values):
        raise TypeError("what was seen stays as it was seen")
    __delitem__ = __ior__ = clear = pop = popitem = setdefault = update = stays


class Seen(Once):
    """What was seen at one moment, or of one process until its end. What is
    seen later is a record of its own."""
    __setitem__ = Once.stays


class Operator:
    """Asks on the terminal; standard input carries this program."""
    def __init__(self):
        try:
            self.terminal = open("/dev/tty", "r+b", buffering=0)
        except OSError:
            self.terminal = None

    def say(self, text):
        if self.terminal is None:
            return None
        self.terminal.write((text + "\n").encode())
        return self.terminal.readline().decode(errors="replace").strip().casefold()

    def tell(self, text):
        """Without waiting for an answer."""
        if self.terminal is not None:
            self.terminal.write((text + "\n").encode())

    def observe(self, questions):
        return {key: {"y": True, "n": False}.get(self.say(f"{text}？[y/n，其他表示未观察]"))
                for key, text in questions.items()}


class Lifecycle:
    """What it may touch:
    - it runs only its own copies of the App and the CLI, each proven while the
      new process has not run an instruction yet, and tools of the system;
    - it signals only processes it started and what the kernel proves to descend
      from them, by number and never by PID or name;
    - it moves and removes only paths it made, each checked to be still that."""
    MODE = "lifecycle"

    def __init__(self, args, work, cli, kernel, operator):
        self.args, self.work, self.cli, self.kernel, self.operator = args, work, cli, kernel, operator
        self.app = work / args.app.name
        self.executable, self.helper = self.app / "Contents/MacOS/AgentDeck", self.app / "Contents/Helpers/agentdeck"
        # Where the App keeps its state, and the root whose locks are sampled.
        self.state = self.locks_of = args.home / ".agentdeck-dev"
        for name in ("account", "t"):
            (work / name).mkdir(mode=0o700)
        self.work_id, self.home_id, self.state_id = entry_id(work), entry_id(args.home), None
        self.epoch = time.monotonic()
        self.app_exit = None
        self.samples, self.sampling_error = [], None
        self.stop, self.sampler = threading.Event(), None
        self.calls, self.phases, self.added, self.published = 0, [], {}, None
        # The processes this run started, the numbers and versions of those and
        # of all that descends from them, and {number: pid} of the descendants.
        self.started, self.numbers, self.versions, self.owned = [], set(), set(), {}
        self.first = None
        # {path: identity} of the bundles this run made.
        self.made = {}

    # Files

    def copy_bundle(self, source, target):
        """A complete, checked copy, or a refusal and a path the cleanup knows."""
        with defer_interrupts():
            target.mkdir(mode=0o700)
            self.made[target] = entry_id(target)
        subprocess.run(["/bin/cp", "-Rpc", f"{source}/.", str(target)], check=True, timeout=self.args.timeout,
                       env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"})
        if bundle_digest(target) != self.args.app_sha256:
            raise Refusal("isolation: the copy of --app is not the pinned bundle")

    def move(self, source, target):
        """Moves a bundle of this run to a free path."""
        with defer_interrupts():
            if entry_id(source) != self.made[source]:
                raise Refusal(f"{source} is not what this run made; it was left alone")
            rename_new(source, target)
            self.made[target] = self.made.pop(source)
            if entry_id(target) != self.made[target]:
                raise Refusal(f"{target} is not what this run made; it was left alone")

    def exchange(self, one, other):
        """Two bundles of this run change places. Neither name is ever free."""
        def check():
            for path in (one, other):
                if entry_id(path) != self.made[path]:
                    raise Refusal(f"{path} is not what this run made; it was left alone")
        with defer_interrupts():
            check()
            rename_swap(one, other)
            self.made[one], self.made[other] = self.made[other], self.made[one]
            check()

    def install(self):
        """Only this copy is ever run. The operator's bundle is done with."""
        self.copy_bundle(self.args.app, self.app)
        admit_app(self.app, self.args.commit, self.args.app_sha256)

    def check_app(self):
        if entry_id(self.app) != self.made.get(self.app) or bundle_digest(self.app) != self.args.app_sha256:
            raise Refusal("isolation: the copy of --app is not the bundle that was admitted")

    def remove_bundles(self):
        with ExitStack() as scope:
            for path, identity in self.made.items():
                scope.callback(remove_made, path, identity)

    # Processes

    def start(self, argv, env, name, check, held=lambda: None):
        """Runs argv once `check` has found the right bytes. They are looked at
        while the new process is held before its first instruction, and it has
        to be made of the very file that was looked at. What `held` does comes
        after that and still before the first instruction. An interrupt is held
        back until the process is registered."""
        file = Path(argv[0])
        with defer_interrupts(), (self.work / (name + ".out")).open("wb") as out, \
                (self.work / (name + ".err")).open("wb") as err:
            process = spawn_suspended(argv, env, self.args.home, out, err)
            try:
                observation = ExitObservation(process)
            except BaseException:
                os.kill(process.pid, signal.SIGKILL)
                os.waitpid(process.pid, 0)
                raise
            self.started.append(observation)
            try:
                own, child = self.kernel.identity(os.getpid()), self.kernel.identity(process.pid)
                if own is None or child is None or (child[1], child[3]) != (own[0], own[2]):
                    raise Refusal("this system does not tell what a process descends from")
                self.numbers.add(child[0])
                self.versions.add(child[2])
                self.first = child[0] if self.first is None else self.first
                check()
                # What it is made of is known now, whatever its path names later.
                observation.number, observation.image = child[0], self.kernel.image(process.pid)
                if observation.image != image_identity(file):
                    raise Refusal(f"isolation: {file} was replaced before it ran")
                held()
            except BaseException:
                observation.send_signal(signal.SIGKILL)
                observation.wait(STOP_SECONDS)
                raise
            observation.send_signal(signal.SIGCONT)
            observation.began = time.monotonic()
        return observation

    def check_cli(self):
        self.check_home()
        if not stat.S_ISREG(self.cli.lstat().st_mode) or sha256(self.cli) != self.args.sha256:
            raise Refusal("isolation: the copy of --cli is not the pinned one")

    def check_home(self):
        check_directory(self.args.home, "acceptance HOME", self.args.home.parent)
        if entry_id(self.args.home) != self.home_id:
            raise Refusal("isolation: --home is not the directory that was admitted")
        # The first command of the run may be what makes the state root.
        if self.state_id is not None or os.path.lexists(self.state):
            check_directory(self.state, "state root", self.args.home)
            self.state_id = self.state_id or entry_id(self.state)
            if entry_id(self.state) != self.state_id:
                raise Refusal("isolation: the state root is not the one this run began with")

    def system_tool(self, *argv, name):
        def check():
            info = os.lstat(argv[0])
            if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
                raise Refusal(f"isolation: {argv[0]} is not the system's")
        return self.start(list(argv), {"PATH": "/usr/bin:/bin", "LC_ALL": "C"}, name, check)

    def follow(self, pids):
        """Registers what descends from this run. Either the kernel names a
        registered process as the parent, also when that is gone by now, or
        the process runs an executable that exists only inside this run's own
        directory. The second covers every AgentDeck worker whose parent came
        and went between two samples. Returns the orphans that neither can
        settle: launchd has them now, but did not start them."""
        unsettled, direct = [], {each.process.pid for each in self.started if not each.done.is_set()}
        rows = sorted((process, pid) for pid in pids if (process := self.kernel.identity(pid)) is not None)
        alive, launchd = {process[0] for process, _ in rows}, self.kernel.identity(1)
        for (number, parent, version, origin), pid in rows:
            if number in self.numbers:
                self.versions.add(version)
                continue
            if self.first is None or number <= self.first or pid in direct:
                continue
            path = self.kernel.path(pid)
            own = (parent in self.numbers or origin in self.versions or
                   path is not None and path.startswith(str(self.work) + "/"))
            # Asked again: the path has to belong to the same process.
            if (self.kernel.identity(pid) or (None,))[0] != number:
                continue
            if own:
                self.numbers.add(number)
                self.versions.add(version)
                self.owned[number] = pid
            elif (parent == 1 or parent not in alive) and (launchd is None or origin != launchd[2]):
                unsettled.append((number, pid))
        return unsettled

    def strays(self, unsettled):
        """Tools of the system that were left by a parent nobody saw. They work
        in this run's HOME, which proves nothing certain: never signalled."""
        places = (str(self.args.home), str(self.work))
        return [pid for number, pid in unsettled if (place := self.kernel.directory(pid)) is not None and
                any(place == each or place.startswith(each + "/") for each in places) and
                (self.kernel.identity(pid) or (None,))[0] == number]

    def living(self):
        """({number: pid} of the descendants still there, strays)"""
        unsettled = self.follow(self.kernel.pids())
        # A list first: the sampler may add to it meanwhile.
        return ({number: pid for number, pid in list(self.owned.items())
                 if (self.kernel.identity(pid) or (None,))[0] == number}, self.strays(unsettled))

    def end(self, observations):
        """Asks processes this run started to end, and ends the ones that do
        not. The App gets the time its own drain may take."""
        for each in observations:
            each.send_signal(signal.SIGCONT)
            each.send_signal(signal.SIGTERM)
        until = time.monotonic() + (DRAIN_BUDGET_MS / 1000 if self.app_exit in observations else 0) + STOP_SECONDS
        for each in observations:
            if not each.done.wait(max(0, until - time.monotonic())):
                each.send_signal(signal.SIGKILL)
        for each in observations:
            each.wait(STOP_SECONDS)

    def end_descendants(self):
        """What the started processes left behind, such as the worker of an
        accepted round. It may finish, is then asked, and is ended last. The
        run is over only when none is left; what cannot be settled is said."""
        for value, seconds in ((None, ORPHAN_READER_MS / 1000), (signal.SIGTERM, STOP_SECONDS), (signal.SIGKILL, STOP_SECONDS)):
            until, asked = time.monotonic() + seconds, set()
            while True:
                left, strays = self.living()
                if not left and not strays:
                    return
                for number, pid in left.items():
                    if value is not None and number not in asked:
                        self.kernel.signal(pid, number, value)
                        asked.add(number)
                if time.monotonic() >= until:
                    break
                time.sleep(0.05)
        raise Refusal(f"cleanup is incomplete; still there: {sorted(left.values())}; "
                      f"not provably of this run and not signalled: {sorted(strays)}")

    def close(self):
        """Every way out of a run ends here. Each step is taken even if the
        one before it failed, except that the bundles stay while a process may
        still run from them."""
        with defer_interrupts(), ExitStack() as scope:
            def processes_then_bundles():
                self.end_descendants()
                self.remove_bundles()
            scope.callback(processes_then_bundles)
            scope.callback(lambda: self.end([each for each in self.started if not each.done.is_set()]))
            self.stop.set()
            if self.sampler is not None:
                self.sampler.join()

    # Commands

    def clock(self, at):
        return ms(at - self.epoch)

    def cli_call(self, name):
        self.calls += 1
        env = {"HOME": str(self.args.home), "CFFIXED_USER_HOME": str(self.args.home), "PATH": "/usr/bin:/bin", "LC_ALL": "C",
               "TMPDIR": str(self.work / "t"), "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": str(self.work / "account")}
        label = f"cli{self.calls}"
        return label, self.start([str(self.cli), "--state-dir", str(self.state), *CLI_CALLS[name]], env, label, self.check_cli)

    def output(self, label):
        return (self.work / (label + ".out")).read_bytes() + b"\n" + (self.work / (label + ".err")).read_bytes()

    def finish_call(self, label, observation):
        """What this one process answered, and what it was made of."""
        status = observation.wait(self.args.timeout)
        return Seen(pid=observation.process.pid, image=observation.image, status=status, code=last_error(self.output(label)).get("code"),
                    began_ms=self.clock(observation.began), ended_ms=self.clock(observation.at), app_alive=self.alive())

    def run_calls(self):
        """Every command in turn; a busy one again until it gets through."""
        results = {}
        for name in CLI_CALLS:
            attempts = results[name] = []
            until = time.monotonic() + BUSY_RETRY_SECONDS
            while True:
                attempts.append(self.finish_call(*self.cli_call(name)))
                if attempts[-1]["code"] != "state_busy" or time.monotonic() >= until:
                    break
                time.sleep(1)
        return results

    def ask_until(self, over):
        """Keeps every command under way until it is over, and then lets each
        get to its end. A failure is that command's last word."""
        results = {name: [] for name in CLI_CALLS}
        running, due, busy, left = {}, {}, {}, set(CLI_CALLS)
        while left:
            for name in sorted(left):
                now = time.monotonic()
                if name not in running:
                    if now >= due.get(name, now):
                        running[name] = self.cli_call(name)
                    continue
                label, observation = running[name]
                if not observation.done.is_set():
                    if now - observation.began > self.args.timeout:
                        raise subprocess.TimeoutExpired(observation.process.args, self.args.timeout)
                    continue
                del running[name]
                results[name].append(self.finish_call(label, observation))
                if results[name][-1]["code"] == "state_busy":
                    due[name] = now + 1
                    if now - busy.setdefault(name, observation.began) >= BUSY_RETRY_SECONDS:
                        left.discard(name)
                    continue
                busy.pop(name, None)
                if results[name][-1]["status"] != 0 or over():
                    left.discard(name)
            time.sleep(0.005)
        return results

    def within(self, calls, start, end):
        """The same answers, each with whether the command was under way in
        between."""
        return {name: [Seen(attempt, in_window=attempt["began_ms"] < self.clock(end) and attempt["ended_ms"] > self.clock(start + REQUEST_SLACK))
                       for attempt in attempts] for name, attempts in calls.items()}

    # Observation

    def runs(self, observation):
        """Asked of the kernel, and not whether its end was noticed: that is a
        moment later, and its locks are free by then. A process that has begun
        to end is not found any more, before it gives up any lock."""
        return (self.kernel.identity(observation.process.pid) or (None,))[0] == observation.number

    def alive(self):
        return self.app_exit is not None and not self.app_exit.done.is_set()

    def runs_helper(self, path):
        return path in (str(self.cli), str(self.helper))

    def sample(self):
        now, rows = time.monotonic(), process_arguments()
        # Asked after the time of this sample, so the App was there at that time.
        app_runs = self.app_exit is not None and self.runs(self.app_exit)
        self.follow(rows)
        paths = {pid: self.kernel.path(pid) for pid in rows}
        found = app_processes(rows, self.app_exit.process.pid if self.alive() else None, paths, (str(self.app),))
        locks = {}
        for name in STATE_LOCKS:
            try:
                owner = lock_owner(self.locks_of / name)
            except Polluted:
                owner = -1
            if owner is not None:
                locks[name] = owner
        self.samples.append({
            "at": now, "app_runs": app_runs, "processes": {pid: [parent, role] for pid, (parent, role) in found.items()}, "locks": locks,
            "born": {pid: self.kernel.born(pid) for pid in found},
            "workers": [pid for pid in rows if self.runs_helper(paths[pid]) and process_role(rows[pid][1]) == "worker"],
            "stale": [pid for pid in locks.values() if pid > 0 and pid not in rows]})

    def watch(self):
        def loop():
            try:
                while not self.stop.wait(0.1):
                    self.sample()
            except (OSError, ValueError, Refusal, subprocess.SubprocessError) as error:
                self.sampling_error = error
        self.sampler = threading.Thread(target=loop, daemon=True)
        self.sampler.start()

    def readers(self, sample):
        """The read-only children of the App that was started last, and of no
        other one, in a sample that was taken since."""
        if self.app_exit is None or sample["at"] < self.app_exit.began:
            return []
        found = sample["processes"]

        def descends(pid):
            while pid in found and pid != self.app_exit.process.pid:
                pid = found[pid][0]
            return pid == self.app_exit.process.pid
        return [pid for pid, (_, role) in found.items() if role == "reader" and descends(pid)]

    def wait_until(self, test, failure, timeout=None):
        def checked():
            if self.sampling_error is not None:
                raise self.sampling_error
            return test()
        return wait_for(checked, None, self.args, failure, timeout)

    def launch(self):
        if self.alive():
            raise Refusal("the App of the phase before is still running")
        env = {"HOME": str(self.args.home), "CFFIXED_USER_HOME": str(self.args.home), "TMPDIR": str(self.work / "t"),
               "USER": pwd.getpwuid(os.geteuid()).pw_name, "PATH": "/usr/bin:/bin", "LANG": "zh_CN.UTF-8",
               "AGENTDECK_TEST_HOME": str(self.args.home), "AGENTDECK_RESIDENT_READS": "1"}

        def check():
            self.check_home()
            self.check_app()
        check()
        # Assigned with interrupts held back: the cleanup has to know which of
        # its processes is the App and is owed the time to drain.
        with defer_interrupts():
            self.app_exit = self.start([str(self.executable)], env, f"app{time.monotonic_ns()}", check)
        self.wait_until(lambda: self.samples and self.readers(self.samples[-1]) or not self.alive(), "the App started no read-only child")
        if not self.alive():
            raise Refusal(f"the App ended at launch (exit {self.app_exit.process.returncode})")

    @contextmanager
    def phase(self, name, **fields):
        first = len(self.samples)
        record = Once(phase=name, **fields)
        yield record
        self.wait_until(lambda: len(self.samples) > first + 1, "the sampler stopped")
        seen = self.samples[first:]
        record = dict(
            record, app_alive=self.alive(), reader_seen=any(self.readers(s) for s in seen),
            two_workers_ms=longest_ms(seen, lambda s: len(s["workers"]) > 1),
            # One sample can fall between a worker's exit and its cleanup.
            foreign_scan_owners=sorted({pid for a, b in zip(seen, seen[1:]) for pid in set(a["stale"]) & set(b["stale"])}),
            samples_from_ms=self.clock(seen[0]["at"]),
            process_intervals=intervals(seen, "processes"), lock_intervals=intervals(seen, "locks"))
        emit("phase", **record)
        self.phases.append(record)

    # Exit

    def ask_to_leave(self, route):
        """(not before, not after, the process that asks) of the request. Only
        a signal has both at once: it is there when the call returns."""
        before = time.monotonic()
        if route == "user":
            self.operator.tell("现在从菜单栏面板选择「退出」")
            return before, None, None
        if route == "terminate":
            # The object found by PID has to be this App before it is asked.
            identity = "com.kitdine.agentdeck.acceptance." + self.app.stem.removeprefix("AgentDeckAcceptance-")
            script = ("ObjC.import('AppKit'); const app = $.NSRunningApplication."
                      f"runningApplicationWithProcessIdentifier({self.app_exit.process.pid}); "
                      f"!app.isNil() && ObjC.unwrap(app.bundleIdentifier) === {json.dumps(identity)} && app.terminate")
            return before, None, self.system_tool("/usr/bin/osascript", "-l", "JavaScript", "-e", script, name="terminate")
        self.app_exit.send_signal(signal.SIGTERM if route == "sigterm" else signal.SIGKILL)
        return before, time.monotonic(), None

    def drain_log(self, began):
        """(the App's own records of its drain from the system log, what went
        wrong with the query or None). What it printed counts either way."""
        query = (f'processIdentifier == {self.app_exit.process.pid} AND subsystem == "com.kitdine.agentdeck" '
                 'AND category == "desktop" AND eventMessage BEGINSWITH "app_drain "')
        since = time.time() - (time.monotonic() - began) - 5
        tool = self.system_tool("/usr/bin/log", "show", "--start", f"@{int(since)}", "--info", "--style", "ndjson",
                                "--predicate", query, name="drain")
        try:
            status = tool.wait(self.args.timeout)
            fault = f"exit_{status}" if status else None
        except subprocess.TimeoutExpired:
            self.end([tool])
            fault = "timeout"
        return (self.work / "drain.out").read_text(errors="replace"), fault

    def asleep(self):
        """How far the clock that runs through sleep is ahead of the other."""
        # Read one after the other: an interruption only makes it smaller.
        return mach_ns(max(self.kernel.lib.mach_continuous_time() - self.kernel.lib.mach_absolute_time() for _ in range(5)),
                       self.kernel.timebase) / 1e9

    def drain_seen(self, before, ended, asleep):
        """What is known of the drain, as drain_budget takes it. A record that
        was read once stays, whatever a later query answers."""
        records, faults = {}, []
        for attempt in range(LOG_ATTEMPTS):
            if attempt:
                time.sleep(1)
            # The log goes by the time of day, which went on through a sleep.
            text, fault = self.drain_log(before - max(0, self.asleep() - asleep))
            faults += [fault] if fault else []
            records.update({(each["finished"], each["within_budget"], each["ms"], each["began"]): each
                            for each in drain_records(text, self.app_exit.process.pid, self.kernel.timebase)})
            if any(each["finished"] for each in records.values()):
                break
        return {"records": [{"finished": each["finished"], "within_budget": each["within_budget"], "ms": each["ms"],
                             "began_ms": self.clock(each["began"] - asleep)} for each in records.values()],
                "asked_ms": self.clock(before), "ended_ms": self.clock(ended),
                "slept_ms": ms(self.asleep() - asleep), "query_faults": faults}

    def accepted(self, asked):
        """The tool has returned, and with it the request was sent."""
        return asked.done.is_set() and (self.work / "terminate.out").read_text().strip() == "true"

    def request_seen(self, before, after, asked, drain):
        """(earliest, latest) moment of the request, or None when nothing tells
        that it had been made. Nothing tells how long the App then took to
        begin, so only what was done before asking bounds it from below."""
        if after is not None:
            return before, after
        latest = [] if drain is None else [drain]
        if asked is not None and self.accepted(asked):
            latest.append(asked.at)
        return (before, min(latest)) if latest else None

    def leaving_by(self, known, before, ended):
        """From when on the App is known to have been leaving. Without such a
        moment: once the read-only child is seen to be gone."""
        if known is not None:
            return known
        there = [sample["at"] for sample in self.samples if before <= sample["at"] < ended and
                 any(role == "reader" for _, role in sample["processes"].values())]
        return next((sample["at"] for sample in self.samples if there and there[-1] < sample["at"] < ended), ended)

    def leave(self, name, route):
        with self.phase(name, route=route) as record:
            if route == "user":
                self.operator.say("准备好从菜单栏面板退出后按回车，看到下一行提示再选择「退出」")
            kept, asleep = self.cli_call("scan"), self.asleep()
            before, after, asked = self.ask_to_leave(route)
            until, left_alone = time.monotonic() + self.args.timeout, None

            def over():
                """Whether the App has ended or its time is up. Which of them it
                was is settled by the first look that finds either: the commands
                go on for a while, and an end meanwhile came too late. There is
                no look before a command has got through: see the samples."""
                nonlocal left_alone
                if asked is not None and asked.done.is_set() and not self.accepted(asked):
                    raise Refusal("NSRunningApplication.terminate() was not accepted")
                if left_alone is None:
                    left_alone = True if self.app_exit.done.is_set() else False if time.monotonic() >= until else None
                return left_alone is not None

            during = self.ask_until(over)
            if left_alone is None:
                # Every command failed first, so nobody has looked yet.
                left_alone = self.app_exit.done.is_set()
            # Past the budget the App may still be finishing safely, so it had
            # the whole timeout. Now it is ended here: a later phase would
            # start a second App beside it.
            if not left_alone:
                self.end([self.app_exit])
            ended = self.app_exit.at
            quiet = max(ended + ORPHAN_READER_MS / 1000, time.monotonic() + QUIET_MS / 1000)
            self.wait_until(lambda: self.samples[-1]["at"] >= quiet, "the sampler stopped")
            # The sampler looked all the while, whatever became of the commands.
            # An App that was there once its time was up did not exit in time,
            # and no end that somebody found later takes that back.
            if any(sample["at"] >= until and sample["app_runs"] for sample in self.samples):
                left_alone = False
            # A sample is taken after its time, so this one shows nothing that
            # was still there only before the exit.
            at = next(i for i, sample in enumerate(self.samples) if sample["at"] >= ended)
            later = self.samples[at:]
            # An accepted round belongs to the state, not to the App.
            fresh = {pid for sample in later for pid in sample["processes"] if self.born_after(ended, pid, sample)}
            record["children_at_exit"] = [pid for pid in self.own_children(later[0]) if pid not in fresh]
            record["left"] = self.own_children(later[-1])
            record["started_after_exit"] = sorted(fresh)
            # Two moments, each with its own evidence: when somebody asked, and
            # when the App began. The budget counts from the second.
            seen, drain = self.drain_seen(before, ended, asleep) if left_alone and name == "quit" else None, None
            if seen is not None:
                record["drain_began_ms"] = max(drain_starts(*(seen[each] for each in (
                    "records", "asked_ms", "ended_ms", "slept_ms"))), default=None)
                drain = None if record["drain_began_ms"] is None else self.epoch + record["drain_began_ms"] / 1_000
                record["drain_budget"] = drain_budget(**seen)
            request = self.request_seen(before, after, asked, drain) if left_alone else None
            record["request"] = None if request is None else [self.clock(each) for each in request]
            # `ms` is never too short: from before the request, with any sleep.
            record["exit"] = {"ms": ms(ended - before + max(0, self.asleep() - asleep)), "drain": seen,
                              "status": self.app_exit.wait(0), "in_time": ended < until} if left_alone else None
            leaving = self.leaving_by(drain if drain is not None else request and request[1], before, ended)
            record["leaving_by_ms"], record["ended_ms"] = self.clock(leaving), self.clock(ended)
            record["kept_cli"] = self.finish_call(*kept)
            scans = (record["kept_cli"], *during["scan"])
            record["scan_across_the_request"] = spanning(scans, record["request"])
            # Says less: it may have begun after the request. Not judged.
            record["scan_across_the_drain"] = spanning(
                scans, None if drain is None else [self.clock(drain - REQUEST_SLACK), self.clock(drain)])
            record[WINDOWS[name]] = self.within(during, leaving, ended)
            self.at_rest(record)
            record["calls"] = self.run_calls()
            self.check_app()

    def born_after(self, ended, pid, sample):
        """Forked after the App's end. Without a birth it was too short-lived
        to ask about; then a PID never seen before the end counts."""
        born = sample["born"].get(pid)
        return born > ended if born is not None else not any(
            pid in each["processes"] for each in self.samples if each["at"] < ended)

    @staticmethod
    def own_children(sample):
        return [pid for pid, (_, role) in sample["processes"].items() if role not in ("app", "worker")]

    def at_rest(self, _record):
        """Every command beside the exit has ended, and no other has begun."""

    # Other phases

    def observed(self, record):
        record["observed"] = self.operator.observe(OBSERVATIONS[record["phase"]])

    def change_source(self):
        """The one kind of change of the input that belongs to a run: a new
        session without any usage. Returns its id and the moment."""
        self.check_home()
        return self.add_session(self.args.home)

    def add_session(self, home):
        session = str(uuid.uuid4())
        source = home / ".codex/sessions" / (session + ".jsonl")
        source.parent.mkdir(parents=True, exist_ok=True)
        now, at = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"), time.monotonic()
        with source.open("x") as stream:
            stream.write(json.dumps({"timestamp": now, "type": "session_meta", "payload": {"id": session, "timestamp": now}}) + "\n")
        self.added[session] = now
        return session, at

    def workers_since(self, at):
        """Distinct workers of the samples. One that lived between two samples
        is not among them."""
        return sorted({pid for sample in self.samples if sample["at"] >= at for pid in sample["workers"]})

    def quiet(self, since):
        return self.samples[-1]["at"] - max([since, *(sample["at"] for sample in self.samples if sample["workers"])]) >= QUIET_MS / 1000

    def scans_over(self):
        since = time.monotonic()
        self.wait_until(lambda: self.samples and self.quiet(since), "a scan did not end")

    def followed(self, session):
        """What the publication in place says of a session of this run:
        listed is None when it cannot tell, and then it says why."""
        path = self.state / "desktop-serving-snapshot.json"
        try:
            info = path.lstat()
            key = (info.st_ino, info.st_mtime_ns, info.st_size)
        except FileNotFoundError:
            key = ()
        try:
            if self.published is None or self.published[0] != key:
                self.published = None
                self.published = key, publication(path)
            value = self.published[1]
        except ValueError:
            return {"listed": None, "complete": False, "publication": None, "why": "publication_not_readable"}
        if value is None:
            return {"listed": None, "complete": False, "publication": None, "why": "no_publication"}
        name, complete, sessions, everything = value
        listed, why = session in sessions, None
        if not listed and not complete:
            listed, why = None, "publication_incomplete"
        # The newest come first, and only some of them fit.
        elif not listed and not everything and min(sessions.values(), default="") >= self.added[session]:
            listed, why = None, "the_list_is_too_short"
        return {"listed": listed, "complete": complete, "publication": name, "why": why}

    def observe_update(self, session, at, until):
        """What became of a change: once it was followed or the time is up, and
        no scan runs any more, or when one still does long after."""
        def over():
            now = time.monotonic()
            found = self.followed(session)
            # Listed once, it was followed, whatever is in place later.
            if not seen.get("listed") or found["listed"] and found["complete"]:
                seen.update(found)
            # Of this look: a scan that begins after the last one is no excuse.
            seen["still_working"] = not self.quiet(at)
            return (seen["listed"] and seen["complete"] or now >= until) and not seen["still_working"] or now >= until + self.args.timeout
        seen = {"session": session}
        # Every publication is a new file, so an unchanged one is not read again.
        self.published = None
        self.wait_until(over, "the sampler stopped", until - time.monotonic() + self.args.timeout + 5)
        # Only said: what started them, and what came of it, is not known.
        seen.update(waited_ms=ms(time.monotonic() - at), workers=self.workers_since(at))
        return seen

    def automatic_update(self, record):
        """Whether source changes are followed as the setting says. Neither a
        command nor the operator asks for a scan meanwhile. That a change is
        followed at all is seen first, or its absence would tell nothing."""
        seen = record["automatic_update"] = dict.fromkeys(AUTOMATIC_STEPS)
        patience = max(self.args.timeout, AUTOMATIC_MS / 1000)
        self.scans_over()
        seen["client_excluded"] = codex_excluded(self.state / "sessions.sqlite3")
        if seen["client_excluded"]:
            return
        session, at = self.change_source()
        seen["on"] = self.observe_update(session, at, at + patience)
        if self.operator.say("在设置中关闭「自动更新本地数据」，不要手动刷新；完成后按回车，做不到则输入 n") != "":
            return
        self.scans_over()
        asleep = self.asleep()
        session, at = self.change_source()
        seen["off"] = self.observe_update(session, at, at + AUTOMATIC_MS / 1000)
        at = time.monotonic()
        if self.operator.say("重新打开「自动更新本地数据」；完成后按回车，做不到则输入 n") != "":
            return
        seen["on_again"] = dict(self.observe_update(session, at, time.monotonic() + patience), slept_ms=ms(self.asleep() - asleep))

    def suspend(self):
        with self.phase("suspended", power="simulated") as record:
            pid = self.app_exit.process.pid
            self.app_exit.send_signal(signal.SIGSTOP)
            try:
                self.wait_until(lambda: self.kernel.stopped(pid), "the App was not suspended", STOP_SECONDS)
                stopped = time.monotonic()
                calls = self.run_calls()
                time.sleep(self.args.suspend_seconds)
                resumed = time.monotonic()
                if not self.kernel.stopped(pid):
                    raise Refusal("the App did not stay suspended")
            finally:
                self.app_exit.send_signal(signal.SIGCONT)
            record[WINDOWS["suspended"]] = self.within(calls, stopped, resumed)
            record["calls"] = self.run_calls()
            self.observed(record)

    def sleep(self):
        with self.phase("slept", power="real") as record:
            before = power_clock()
            self.operator.say("请让 Mac 真实睡眠至少 30 秒，唤醒并解锁后按回车")
            record["slept_ms"] = asleep_ms(before, power_clock())
            record["calls"] = self.run_calls()
            self.observed(record)

    def swap(self):
        """Replaces the bundle while nothing of it runs, and returns what the
        CLI answered while there was none. All of it happens to this run's own
        copies; both moves are atomic and need a free path."""
        following, previous = self.work / "next.bundle", self.work / "previous.bundle"
        self.copy_bundle(self.app, following)
        self.move(self.app, previous)
        removed = time.monotonic()
        gap = self.run_calls()
        replaced = time.monotonic()
        self.move(following, self.app)
        return self.within(gap, removed, replaced)

    def swap_at_once(self):
        """The same while the path is never without a bundle."""
        following = self.work / "next.bundle"
        self.copy_bundle(self.app, following)
        self.exchange(self.app, following)
        return {}

    def upgrade(self, how="move"):
        files = self.executable, self.helper
        old = [entry_id(each) for each in files]
        gap = self.swap() if how == "move" else self.swap_at_once()
        self.launch()
        with self.phase("upgraded", simulated=True, how=how) as record:
            new = [entry_id(each) for each in files]
            # The files are others, and the App that runs is made of them.
            record["new_bundle"] = (not set(old) & set(new) and self.app_exit.image == image_identity(self.executable) and
                                    self.kernel.path(self.app_exit.process.pid) == str(self.executable))
            record[WINDOWS["upgraded"]] = gap
            record["calls"] = self.run_calls()
            self.observed(record)

    def run(self):
        self.watch()
        with self.phase("not_started") as record:
            record["calls"] = self.run_calls()
        for route in ROUTES:
            self.launch()
            if route == "user":
                with self.phase("running") as record:
                    record["calls"] = self.run_calls()
                    self.observed(record)
                    self.automatic_update(record)
                    record["automatic_update_verdicts"] = {
                        step: automatic_update(step, record.get("automatic_update") or {}) for step in AUTOMATIC_STEPS}
            self.leave("quit", route)
        self.launch()
        self.leave("crashed", "sigkill")
        self.launch()
        self.suspend()
        if self.args.real_sleep:
            self.sleep()
        self.leave("quit", "terminate")
        self.upgrade()
        self.leave("quit", "sigterm")
        result = judge_lifecycle(self.phases, self.args.real_sleep)
        emit("result", mode=self.MODE, ownership_lock="not_observable_in_an_isolated_app", **result)
        return {"fail": 1, "incomplete": 3}[result["verdict"]]


class Handoff(Lifecycle):
    """Beside what Lifecycle may touch: a stand-in installation inside this
    run's own directory. Its CLI is the pinned copy, and its account, receipt
    and state lie there too, so nothing of the real account is ever asked."""
    MODE = "handoff"

    def __init__(self, *arguments):
        super().__init__(*arguments)
        place = self.work / "i"
        place.mkdir(mode=0o700)
        self.account, self.account_id = self.work / "account", entry_id(self.work / "account")
        self.bundle, self.following, self.previous = (place / name for name in ("AgentDeck.app", "next.bundle", "previous.bundle"))
        self.installed = self.bundle / "Contents/Helpers/agentdeck"
        self.ownership = self.account / "Library/Application Support/AgentDeck/ownership.lock"
        self.marker, self.cases = None, 0

    def observed(self, record):
        """What the panel shows is asked by lifecycle."""

    def runs_helper(self, path):
        # A process of a bundle that was moved is shown under the new name.
        return super().runs_helper(path) or path is not None and path.startswith(str(self.bundle.parent) + "/")

    def at_rest(self, record):
        """What is left once nothing that was started runs any more."""
        self.scans_over()
        left, strays = self.living()
        state = self.locks_of
        held = ["scan-maintenance.lock"] if lock_state(state / "scan-maintenance.lock") == "held" else []
        record["at_rest"] = self.moment(locks=transient_state(state) + held, descendants=sorted(left.values()), unsettled=strays,
                                        ownership_lock=lock_state(self.ownership))

    # Records. Nothing is added to one later, and none takes another's place.

    def moment(self, **values):
        """What was seen, each before the moment that the record names."""
        return Seen(values, at_ms=self.clock(time.monotonic()))

    def look_at(self, observation, **values):
        """The same of one process: which one, what it is made of, and, asked
        after everything else, whether it is there and for how long it has
        been. So it was there all the time in which the rest was seen."""
        alive, now = self.runs(observation), time.monotonic()
        return Seen(values, pid=observation.process.pid, image=observation.image, alive=alive, after_ms=ms(now - observation.began), at_ms=self.clock(now))

    def until(self, test, observation):
        """Waits for it, for the end of the process, or for the time to be up.
        What stopped the wait is decided once, by the look that stopped it, and
        returned as a record. Nobody looks again to tell: what comes after that
        is another thing that was seen, and does not take it back. The run goes
        on in any case."""
        over = time.monotonic() + self.args.timeout

        def stopped_by():
            # In this order: the time counts only when nothing else was there.
            return "it_came" if test() else "it_ended" if observation.done.is_set() else "its_time_was_up" if time.monotonic() >= over else None
        by = self.wait_until(stopped_by, "the sampler stopped", self.args.timeout + 5)
        return Seen(stopped_by=by, overdue=by == "its_time_was_up")

    # The stand-in installation

    def make_bundle(self, target):
        with defer_interrupts():
            target.mkdir(mode=0o700)
            self.made[target] = entry_id(target)
        helper = target / "Contents/Helpers/agentdeck"
        helper.parent.mkdir(mode=0o700, parents=True)
        shutil.copyfile(self.cli, helper)
        helper.chmod(0o500)

    def check_installed(self):
        self.check_home()
        check_directory(self.account, "stand-in account", self.work)
        if (entry_id(self.account) != self.account_id or entry_id(self.bundle) != self.made.get(self.bundle)
                or not stat.S_ISREG(self.installed.lstat().st_mode) or sha256(self.installed) != self.args.sha256):
            raise Refusal("isolation: the stand-in installation is not what this run made")

    def installed_call(self, *arguments, explicit=None, pause=None, held=lambda: None):
        self.calls += 1
        label = f"cli{self.calls}"
        env = {"HOME": str(self.account), "CFFIXED_USER_HOME": str(self.account), "PATH": "/usr/bin:/bin", "LC_ALL": "C",
               "TMPDIR": str(self.work / "t"), "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": str(self.account)}
        if pause is not None:
            env["AGENTDECK_ACCEPTANCE_ACCOUNT_PAUSE"] = "%d:%s" % pause
        root = () if explicit is None else ("--state-dir", str(explicit))
        return label, self.start([str(self.installed), *root, *arguments], env, label, self.check_installed, held)

    def answer(self, label, observation, session=None, events=lambda: None):
        """The end of a command of the stand-in, and whether it knew the
        session that only the installed state has, and the one asked about.
        One that does not end is ended here, and that is what came of it:
        everything that was seen before still has to be judged."""
        overdue = not observation.done.wait(self.args.timeout)
        if overdue:
            self.end([observation])
        call, output = self.finish_call(label, observation), self.output(label)
        error = last_error(output)
        details = error.get("details") or {}
        return Seen(call, overdue=overdue, resource=details.get("resource"), reason=details.get("reason"), told=self.told(label),
                    installed_data=self.marker is not None and self.marker.encode() in output,
                    listed=None if session is None else session.encode() in output, events=events())

    def told(self, label):
        """Whether it wrote anything to its standard output. A watch writes
        nothing there but what it did in a scan of any domain."""
        return (self.work / (label + ".out")).stat().st_size > 0

    def set_up(self):
        """Registers the first bundle as an installed App, and lets it read a
        session into the state of that account. Returns what each command came
        to, and ends with the first that went over its time."""
        for target in (self.bundle, self.following):
            self.make_bundle(target)
        self.marker, _ = self.add_session(self.account)
        commands = Once()
        for name, arguments in (("register", ("install", "register", "--channel", "homebrew_cask", "--executable", str(self.installed))),
                                ("scan", CLI_CALLS["scan"]), ("sessions", SESSIONS)):
            commands[name] = last = self.answer(*self.installed_call(*arguments))
            if last["overdue"]:
                return commands
            if last["status"] != 0:
                raise Refusal(f"the stand-in installation did not work: {arguments[0]} {last['code'] or last['status']}")
        if not last["installed_data"]:
            raise Refusal("the stand-in installation does not use its own state")
        self.scans_over()
        return commands

    def prepare(self):
        """Whether anything can be measured beside the stand-in installation.
        When not, the verdict says so, and what was seen of the App stays."""
        with self.phase("set_up", simulated=True) as record:
            record["commands"] = self.set_up()
        return not judge_set_up(record)

    # Its bundle is replaced

    def take_away(self, how):
        """The moment that matters: the old bundle is no longer at the path."""
        if how == "move":
            self.move(self.bundle, self.previous)
        else:
            self.exchange(self.bundle, self.following)

    def put_back(self, how):
        """The new one is there. The old one is the next one to come."""
        if how == "move":
            self.move(self.following, self.bundle)
            self.move(self.previous, self.following)

    def contents(self, root):
        return input_digest(root)["sha256"] if os.path.lexists(root) else None

    def hold(self, lookup):
        """(where a command pauses, a look at it once it does, a look at it
        right before it is let go). Each is a record of its own moment."""
        place = self.work / f"p{self.cases}"
        place.mkdir(mode=0o700)
        paused = (place / "reached").exists

        def reached(observation):
            waited = self.until(paused, observation)
            # In this order: it had paused before its lock was looked at.
            return self.look_at(observation, **waited, paused=paused(), lock=lock_state(self.ownership))

        def release(observation):
            seen = self.look_at(observation, paused=paused())
            (place / "release").touch()
            return seen
        return (lookup, place), reached, release

    def bundles(self):
        """What a command of either bundle is made of."""
        return self.moment(old=image_identity(self.installed), new=image_identity(self.following / "Contents/Helpers/agentdeck"))

    def command(self, how, point):
        """One command, its bundle taken away where the point says, and the
        next one after the new bundle is there."""
        self.cases += 1
        roots = dict(zip(ROOTS, (self.account / ".agentdeck", self.account / ".agentdeck-dev", self.work / f"x{self.cases}")))
        # Nothing else changes these roots or takes their lock from here on. Of
        # the commands before, only a scan starts a worker, and the end of that
        # was waited for.
        self.wait_until(lambda: not transient_state(roots["installed"]), "the installed state stayed in use")
        case = Once(how=how, point=point)

        def contents():
            return self.moment(**{name: self.contents(root) for name, root in roots.items()})

        def path():
            return self.moment(path_missing=not os.path.lexists(self.installed))

        def replace():
            self.take_away(how)
            case["replaced"] = path()
        case["bundles"], case["roots_before"] = self.bundles(), contents()
        case["lock_before"] = self.moment(lock=lock_state(self.ownership))
        explicit = roots["explicit"] if point.startswith("explicit") else None
        if point == "start":
            replace()
            started = len(self.started)
            try:
                call = self.installed_call(*SESSIONS)
            except OSError as error:
                if len(self.started) != started:
                    # There was a process. Something else went wrong.
                    raise
                case["start_error"] = self.moment(error=errno.errorcode.get(error.errno, str(error.errno)))
            else:
                case["answer"] = self.answer(*call)
        elif point == "between_rounds":
            self.watch_through(case, replace, how)
        elif CLI_POINTS[point] is None:
            case["answer"] = self.answer(*self.installed_call(*SESSIONS, explicit=explicit, held=replace))
        else:
            pause, reached, release = self.hold(CLI_POINTS[point])
            label, observation = self.installed_call(*SESSIONS, explicit=explicit, pause=pause)
            case["lock_look"] = reached(observation)
            replace()
            case["release_look"] = release(observation)
            case["answer"] = self.answer(label, observation)
        case["path_after"] = path()
        case["lock_after"] = self.moment(lock=lock_state(self.ownership))
        case["roots_after"] = contents()
        self.put_back(how)
        # The next command starts without one.
        self.put_isolated_aside()
        # It reads the state and scans nothing, so a session it lists was read
        # by what ran before it.
        case["next_command"] = self.answer(*self.installed_call(*SESSIONS), case["session"]["added"] if "session" in case else None)
        case["next_isolated"] = self.moment(isolated=self.put_isolated_aside())
        # Only said: the verdict asks for it again.
        case["outcome"] = evidence_about(case)["outcome"]
        return case

    def put_isolated_aside(self):
        """Whether the account had a default isolated root. It is kept."""
        root = self.account / ".agentdeck-dev"
        if not os.path.lexists(root):
            return False
        rename_new(root, self.work / f"d{self.cases}.{sum(1 for _ in self.work.glob(f'd{self.cases}.*'))}")
        return True

    def watch_through(self, case, replace, how):
        """A command that looks for changes again and again, in the middle of
        that. What it said before the replacement is over by then. After an
        exchange it gets one session for the round that may be under way, and
        one more for a round that begins later, and is asked to end. Beside a
        move it has to end by itself, and is asked to only when it does not."""
        # It says something only of a round that found a change.
        self.add_session(self.account)
        label, observation = self.installed_call(*WATCH)
        known = 0

        def events():
            return tuple(scan_events(self.output(label), "session"))[known:]

        def new_events():
            """Those since this was asked last."""
            nonlocal known
            found = events()
            known += len(found)
            return found

        def reported():
            return bool(last_error(self.output(label)))

        def look():
            # In this order: what it told was told before the lock was looked at.
            return {"told": self.told(label), "reported": reported(), "lock": lock_state(self.ownership)}
        waited = self.until(lambda: completed(events()), observation)
        case["watch_before"] = self.look_at(observation, **waited, events=new_events(), **look())
        replace()
        case["watch_beside"] = self.look_at(observation, reported=reported(), events=new_events())
        if how == "exchange":
            self.add_session(self.account)
            waited = self.until(lambda: completed(events()), observation)
            case["watch_through"] = self.look_at(observation, **waited, events=new_events())
            case["session"] = self.moment(added=self.add_session(self.account)[0])
            waited = self.until(lambda: completed(events()), observation)
            case["watch_after"] = self.look_at(observation, **waited, **look())
        else:
            case["watch_end"] = self.look_at(observation, **self.until(lambda: False, observation))
        case["asked"] = self.look_at(observation)
        if case["asked"]["alive"]:
            observation.send_signal(signal.SIGTERM)
        case["answer"] = self.answer(label, observation, events=new_events)

    def two_writers(self, how):
        """A scan from the old bundle, held with the lock of the state, and one
        from the new bundle. Then both go on together."""
        self.cases += 1
        # A worker that is seen from here on is one of these two scans.
        self.scans_over()
        case, (pause, reached, release) = Once(how=how), self.hold(CLI_POINTS["within_recheck_under_lock"])
        case["bundles"], case["lock_before"] = self.bundles(), self.moment(lock=lock_state(self.ownership))
        since = time.monotonic()
        old = self.installed_call(*CLI_CALLS["scan"], pause=pause)
        case["lock_look"] = reached(old[1])
        self.add_session(self.account)
        self.take_away(how)
        self.put_back(how)
        new = self.installed_call(*CLI_CALLS["scan"])
        case["release_look"] = release(old[1])
        case["scans"] = self.answer(*old), self.answer(*new)
        self.scans_over()
        case["workers"] = self.moment(pids=self.workers_since(since), since_ms=self.clock(since))
        # Busy is an answer when it gets through afterwards. Only the bundle at
        # the path can try: that says nothing of the old one.
        case["retries"] = tuple(self.answer(*self.installed_call(*CLI_CALLS["scan"])) for each in case["scans"] if each["code"] == "state_busy")
        case["isolated"] = self.moment(isolated=self.put_isolated_aside())
        return case

    def replace_beside_the_cli(self, how):
        with self.phase("installed_cli", how=how, simulated=True) as record:
            record["cases"] = cases = Once()
            for point in CLI_POINTS:
                cases[point] = self.command(how, point)
            record["writers"] = self.two_writers(how)
            self.at_rest(record)

    def run(self):
        self.watch()
        self.launch()
        self.leave("quit", "terminate")
        for how in REPLACEMENTS:
            self.upgrade(how)
            self.leave("quit", "terminate")
        self.locks_of = self.account / ".agentdeck"
        if self.prepare():
            for how in REPLACEMENTS:
                self.replace_beside_the_cli(how)
        result = judge_handoff(self.phases)
        emit("result", mode=self.MODE, **result)
        return {"fail": 1, "incomplete": 3}[result["verdict"]]


def parse_lifecycle(argv, mode="lifecycle"):
    parser = argparse.ArgumentParser(prog="test-resident.sh " + mode)
    parser.add_argument("--app", required=True, type=Path, help="AgentDeckAcceptance-<suffix>.app; read and copied, never run or moved")
    parser.add_argument("--app-sha256", required=True,
                        help="digest of --app that its build recorded with `lifecycle --digest <bundle>`")
    parser.add_argument("--app-build", required=True, help="verbatim build invocation of --app")
    parser.add_argument("--home", required=True, type=Path, help="/private/tmp/agentdeck-menubar-acceptance.XXXXXX/home")
    parser.add_argument("--cli", required=True, type=Path, help="separate CLI of the same candidate, tag agentdeck_acceptance")
    parser.add_argument("--commit", required=True)
    parser.add_argument("--sha256", required=True, help="digest of --cli")
    parser.add_argument("--build", required=True, help="verbatim candidate build invocation")
    if mode == "lifecycle":
        parser.add_argument("--suspend-seconds", type=float, default=40, help="length of the simulated power event")
        parser.add_argument("--real-sleep", action="store_true", help="also ask the operator to put the Mac to sleep; evidence for the assembled candidate needs it")
    parser.add_argument("--timeout", type=float, default=120)
    args = parser.parse_args(argv)
    if (not re.fullmatch(r"[a-f0-9]{40}", args.commit) or not args.build.strip() or not args.app_build.strip()
            or any(not re.fullmatch(r"[a-f0-9]{64}", each) for each in (args.sha256, args.app_sha256))):
        parser.error("commit, both builds and both digests must identify an exact candidate")
    if not 30 <= args.timeout <= 3_600:
        parser.error("timeout must be 30..3600")
    if mode == "lifecycle" and not DRAIN_BUDGET_MS / 1000 < args.suspend_seconds <= 600:
        parser.error("the simulated power event must outlast the drain budget")
    return args


def describe_app(argv):
    """For the build that makes the acceptance copy: the digest to record
    beside its commit. Reads only."""
    if len(argv) != 1:
        raise Refusal("usage: lifecycle --digest <AgentDeckAcceptance-suffix.app>")
    path = Path(argv[0])
    acceptance_app(path)
    emit("app_digest", app=path.name, sha256=bundle_digest(path))
    return 0


def run_lifecycle(args, script, observer=Lifecycle):
    if sys.platform != "darwin":
        raise Refusal("macOS required")
    acceptance_home(args.home)
    admit_app(args.app, args.commit, args.app_sha256)
    if args.app.stat().st_dev != args.home.stat().st_dev:
        raise Refusal("--app and --home must be on one volume: the bundle is cloned")
    operator = Operator()
    if operator.terminal is None:
        raise Refusal(f"{observer.MODE} needs an operator at a terminal")
    with exclusive():
        kernel = Darwin()
        # The identifier is one: two running copies would answer for each other.
        if any((path := kernel.path(pid)) and f"/{args.app.name}/Contents/MacOS/" in path for pid in kernel.pids()):
            raise Polluted("the acceptance App is already running")
        work = None
        try:
            with defer_interrupts():
                work = Path(tempfile.mkdtemp(prefix="l.", dir=args.home.parent))
                identity = entry_id(work)
            cli = candidate(args.cli, args.commit, args.sha256, args.build, work / "agentdeck", require_clean=True)
            lifecycle = observer(args, work, work / "agentdeck", kernel, operator)
            lifecycle.install()
            emit("run", mode=observer.MODE, candidate=cli, app_sha256=args.app_sha256, app_build=args.app_build,
                 app_executable_sha256=sha256(lifecycle.executable), app_helper_sha256=sha256(lifecycle.helper),
                 app_copy=str(lifecycle.app), script_sha256=sha256(script),
                 os=command("/usr/bin/sw_vers", "-buildVersion"), architecture=os.uname().machine,
                 drain_budget_ms=DRAIN_BUDGET_MS, **{name: getattr(args, name) for name in ("suspend_seconds", "real_sleep") if hasattr(args, name)},
                 start_utc=datetime.now(timezone.utc).isoformat())
        except BaseException:
            # Nothing was started yet, so nothing is evidence.
            with defer_interrupts():
                if work is not None:
                    remove_made(work, identity)
            raise
        try:
            return lifecycle.run()
        finally:
            try:
                lifecycle.close()
            finally:
                # LaunchServices may still list the copy that ran.
                emit("evidence", directory=str(work), registered_app_copy=str(lifecycle.app))


def main(argv, script, mode="control"):
    for value in STOP_SIGNALS:
        signal.signal(value, on_signal)
    os.umask(0o077)
    try:
        if mode == "lifecycle" and argv[:1] == ["--digest"]:
            return describe_app(argv[1:])
        if mode == "lifecycle":
            return run_lifecycle(parse_lifecycle(argv), script)
        if mode == "handoff":
            return run_lifecycle(parse_lifecycle(argv, mode), script, Handoff)
        if mode == "compare":
            return run_compare(parse_compare(argv), script)
        return run(parse(argv), script)
    except Polluted as error:
        emit("refused", reason="polluted", pollution=[str(error)])
        return 3
    except (OSError, ValueError, Refusal, subprocess.SubprocessError) as error:
        emit("refused", reason="aborted", error=str(error))
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[3:], Path(sys.argv[1]), sys.argv[2]))
PY
