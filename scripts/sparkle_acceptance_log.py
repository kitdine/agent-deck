"""Bound a runner's unified-log observations with an in-band marker."""
from dataclasses import dataclass
from datetime import datetime
import json
from pathlib import Path
import sys
import time
from uuid import uuid4

MARKER_SUBSYSTEM = "com.kitdine.agentdeck.acceptance"
MARKER_CATEGORY = "log-boundary"
# This margin only affects retrieval. The boot UUID and monotonic marker
# decide membership, even if the runner's wall clocks are off by a second.
QUERY_MARGIN = 10


class LogBoundaryError(Exception):
    """The log's monotonic boundary could not be established."""


@dataclass(frozen=True)
class LogBoundary:
    wall_time: float
    boot: str
    ticks: int

    @property
    def query_start(self):
        return self.wall_time - QUERY_MARGIN

    def includes(self, entry):
        return (entry.get("bootUUID") == self.boot and type(entry.get("machTimestamp")) is int
                and entry["machTimestamp"] > self.ticks)


def log_command(start, predicate):
    stamp = datetime.fromtimestamp(start).strftime("%Y-%m-%d %H:%M:%S")
    return ("/usr/bin/log", "show", "--start", stamp, "--info", "--debug", "--style", "ndjson", "--predicate", predicate)


def raw_log_events(text):
    for line in text.splitlines():
        if line.startswith("{"):
            entry = json.loads(line)
            if entry.get("eventMessage") is not None:
                yield entry


def mark_log_boundary(work, run, clock=time):
    token = uuid4().hex
    wall_time = clock.time()
    started = clock.monotonic()
    evidence = {"marker": token, "wall_time": wall_time, "bootUUID": None, "machTimestamp": None}
    try:
        run(Path(work) / "log-boundary", token, timeout=5)
        predicate = (f'subsystem == "{MARKER_SUBSYSTEM}" AND category == "{MARKER_CATEGORY}" '
                     f'AND eventMessage == "{token}"')
        deadline = clock.monotonic() + 10
        while (remaining := deadline - clock.monotonic()) > 0:
            raw = run(*log_command(wall_time - QUERY_MARGIN, predicate), timeout=remaining).stdout
            for entry in raw_log_events(raw):
                if (entry["eventMessage"] == token and entry.get("subsystem") == MARKER_SUBSYSTEM
                        and entry.get("category") == MARKER_CATEGORY):
                    boot, ticks = entry.get("bootUUID"), entry.get("machTimestamp")
                    evidence.update(bootUUID=boot, machTimestamp=ticks)
                    if isinstance(boot, str) and boot and type(ticks) is int and ticks > 0:
                        return LogBoundary(wall_time, boot, ticks)
                    raise LogBoundaryError("unified log marker is missing its boot UUID or machTimestamp")
            clock.sleep(min(0.25, max(0, deadline - clock.monotonic())))
        raise LogBoundaryError("the acceptance boundary marker did not appear in the unified log")
    except Exception as error:
        evidence["error"] = f"{type(error).__name__}: {error}"
        raise
    finally:
        evidence["wait_seconds"] = round(clock.monotonic() - started, 3)
        record = json.dumps(evidence, ensure_ascii=False)
        try:
            with (Path(work) / "evidence/log-boundaries.jsonl").open("a", encoding="utf-8") as stream:
                stream.write(record + "\n")
        except OSError as error:
            print(f"could not save unified-log boundary evidence: {error} | {record}", file=sys.stderr)


def parse_log(text, boundary=None):
    entries = []
    for entry in raw_log_events(text):
        if boundary is not None and not boundary.includes(entry):
            continue
        logged = datetime.strptime(entry["timestamp"], "%Y-%m-%d %H:%M:%S.%f%z").timestamp()
        path = entry.get("processImagePath", "")
        entries.append({"time": logged, "pid": entry["processID"], "message": entry["eventMessage"],
                        "path": path, "process": Path(path).name,
                        "category": entry.get("category", ""), "level": entry.get("messageType", "")})
    return entries
