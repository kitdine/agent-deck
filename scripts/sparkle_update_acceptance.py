#!/usr/bin/env python3
"""Observation and scenario logic for the Sparkle update acceptance.

scripts/test-sparkle-update-acceptance.sh is the entry point. This module keeps
the parts that decide a result: the loopback feed and its request log, the
per-process packet attribution, the counterexample feeds, the authorization
rules, and the scenarios. The UI test (AgentDeckUpdateAcceptanceTests) only
performs the clicks a scenario asks for over the loopback bridge, so every
verdict is reached here.

Nothing in this module runs outside a GitHub-hosted runner: `main` refuses
before it parses a command, writes a file, or starts a process.
"""
import argparse
import base64
import contextlib
import ipaddress
import json
import os
import platform
import plistlib
import queue
import re
import shutil
import signal
import socket
import stat
import subprocess
import sys
import threading
import time
import xml.etree.ElementTree as ET
from collections import Counter
from datetime import datetime, timezone
from functools import partial
from html import escape
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from socketserver import TCPServer
from uuid import uuid4

from sparkle_acceptance_log import log_command, mark_log_boundary, parse_log
from sparkle_rehearsal_probes import (
    ProbeError, RehearsalProbes, clear_job_widget_registrations, widget_registration_paths,
    widget_reload_evidence, widget_reload_verdict,
)

ROOT = Path(__file__).resolve().parent.parent
BUNDLE_ID = "com.kitdine.agentdeck"
WIDGET_ID = "com.kitdine.agentdeck.widget"
UPDATER_LABEL = f"{BUNDLE_ID}-sparkle-updater"
AUTHORIZATION_RIGHTS = (
    f"{BUNDLE_ID}.sparkle2-auth",
    "com.apple.ServiceManagement.daemons.modify",
)
OLD_VERSION, OLD_BUILD = "0.11.0", "110099"
NEW_VERSION, NEW_BUILD = "0.11.2", "110299"
INSTALLED = Path("/Applications/AgentDeck.app")
SPARKLE_NS = "http://www.andymatuschak.org/xml-namespaces/sparkle"
SCENARIOS = ("privacy", "flow", "reject", "failure", "authorization", "schema", "a7")

# A due check starts as soon as the updater does, so a control that answers
# inside this window makes an equally long silent window conclusive.
OBSERVE_SECONDS = 45
UI_TIMEOUT = 60
UPDATE_TIMEOUT = 180
# Sparkle's own UI test waits this long for a silent update to be staged.
STAGE_SECONDS = 30
REGISTRATION_SECONDS = 40
# Observed and reported, never judged (review record, Round 2, F3).
REGISTERED_BEFORE = "首次重启前登记的版本"
WIDGET_DIAGNOSTIC = "Widget 刷新日志（诊断，不参与判定）"

# Written before the backup and looked for after the restore.
SCHEMA_RECORD = "acceptance-record"

CHECK_ITEM = "Check for Updates…"
PENDING_ITEM = "Update Available…"
PERMISSION_TEXT = "Check for updates automatically?"
DECLINE_BUTTON = "Don’t Check"
ACCEPT_BUTTON = "Check Automatically"
ALERT_WINDOW = "SUUpdateAlert"
STATUS_WINDOW = "SUStatus"
INSTALL_BUTTON = "SPUUserUpdateChoiceInstall"
SKIP_BUTTON = "SPUUserUpdateChoiceSkip"
LATER_BUTTON = "SPUUserUpdateChoiceDismiss"
RELAUNCH_BUTTON = "SUStatusInstallAndRelaunch"
ERROR_TEXT = "Update Error!"
ERROR_BUTTON = "Cancel Update"
SETTINGS_PANE = "General"
CHECK_TOGGLE = "Automatically check for updates"
DOWNLOAD_TOGGLE = "Automatically download and install"

# What a Sparkle request may carry. An unexpected name fails the scenario and
# names the header, so a new one is judged instead of passing unseen.
ALLOWED_HEADERS = {
    "host", "accept", "accept-language", "accept-encoding", "user-agent",
    "connection", "cache-control", "pragma", "priority",
}
# Only AgentDeck-specific names back up the PID tree for short-lived children.
# Generic Sparkle process names belong to many unrelated applications.
APP_PROCESS_NAMES = {"AgentDeck", "agentdeck", "AgentDeckWidget"}
# System processes that send what another process asked for, to a target that
# process chose: name lookups, background URL sessions, Private Relay, and
# WebKit's network process. Services that choose what to fetch, such as
# trustd, are outside this set. Only the pktap name may be truncated.
RESOLVER = "mDNSResponder"
BACKGROUND_SESSION_PROXY = "nsurlsessiond"
PROXY_IDLE_LIMIT = 300
WEBKIT_NETWORKING = "com.apple.WebKit.Networking"
WEBKIT_NETWORKING_PATH = ("/System/Library/Frameworks/WebKit.framework/Versions/A/XPCServices/"
                          f"{WEBKIT_NETWORKING}.xpc/Contents/MacOS/{WEBKIT_NETWORKING}")
PROXY_EXECUTABLES = {
    RESOLVER: {"/usr/sbin/mDNSResponder"},
    BACKGROUND_SESSION_PROXY: {"/usr/libexec/nsurlsessiond"},
    "networkserviceproxy": {"/usr/libexec/networkserviceproxy"},
    WEBKIT_NETWORKING: {WEBKIT_NETWORKING_PATH, "/System/Volumes/Preboot/Cryptexes/OS" + WEBKIT_NETWORKING_PATH},
}
PROXY_BASENAMES = {basename[:width]: basename for basename in PROXY_EXECUTABLES for width in (15, 16, len(basename))}
PROXY_NAMES = {basename[:16] for basename in PROXY_EXECUTABLES}
# Address ownership is only a label for human review, never a pass condition.
APPLE_NETWORK = ipaddress.ip_network("17.0.0.0/8")

# What Sparkle 2.11.0 logs. SULogError writes the whole error chain, and these
# descriptions are not localized (SUUpdateValidator.m 355 and 366, AppInstaller.m
# 315 and 832, SUPlainInstaller.m 251 and 281).
VALIDATION_FAILED = "Update validation was a failure"
REJECTED_SIGNATURE = "the public key shipped with the update doesn't match the signature"
REJECTED_CODE = "has a valid (Ed)DSA signature, but the app is also signed with Code Signing, which is corrupted"
EARLIER_STAGES = ("An error occurred while downloading the update", "Failed to unarchive")
FINAL_STAGE_FAILED = "Failed to finalize installation"
SWAP_FAILED = "Invoking fallback from failing to replace original item"
MOVE_FAILED = "Failed to move the old app at"
# EPERM, which an immutable flag causes; a missing or busy file reports another.
NOT_PERMITTED = re.compile(r"NSPOSIXErrorDomain Code=1\b|you don.t have permission")


class Refused(Exception):
    pass


class Failure(Exception):
    """A scenario condition did not hold. The scenario stops here."""


class NotExecuted(Exception):
    """A declared precondition is missing. Never counted as a pass."""


class Interrupted(BaseException):
    """A termination signal. Not an Exception, so nothing mistakes it for a result."""

    def __init__(self, signum, detail=""):
        super().__init__(f"收到信号 {signum}{'；' + detail if detail else ''}")
        self.signum = signum


TERMINATION_SIGNALS = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)


@contextlib.contextmanager
def signals(handler):
    """Signal handlers belong to the main thread; elsewhere this changes nothing."""
    if threading.current_thread() is not threading.main_thread():
        yield
        return
    previous = {signum: signal.signal(signum, handler) for signum in TERMINATION_SIGNALS}
    try:
        yield
    finally:
        for signum, old in previous.items():
            signal.signal(signum, old)


def interruptible():
    """Turns a termination signal into an unwind, so every `with` block closes."""
    def stop(signum, _):
        raise Interrupted(signum)
    return signals(stop)


@contextlib.contextmanager
def shielded():
    """Holds termination signals back and lists them for the block's owner."""
    received = []
    with signals(lambda signum, _: received.append(signum)):
        yield received


def require_hosted_runner(environment):
    if environment.get("GITHUB_ACTIONS") != "true" or environment.get("RUNNER_ENVIRONMENT") != "github-hosted":
        raise Refused(
            "the update acceptance runs only on a GitHub-hosted runner "
            "(GITHUB_ACTIONS=true and RUNNER_ENVIRONMENT=github-hosted); there is no override")


def check(condition, message):
    if not condition:
        raise Failure(message)


def wait_for(predicate, timeout, message, interval=0.5, clock=time):
    deadline = clock.monotonic() + timeout
    while True:
        value = predicate()
        if value:
            return value
        if clock.monotonic() >= deadline:
            raise Failure(f"{message}（等待 {timeout} 秒）")
        clock.sleep(interval)


# --- Loopback feed ---------------------------------------------------------

class LoopbackHTTPServer(ThreadingHTTPServer):
    def server_bind(self):
        # HTTPServer.server_bind calls getfqdn() even on numeric addresses.
        # Neither HTTP handler needs reverse DNS or macOS local-network access.
        TCPServer.server_bind(self)
        self.server_name, self.server_port = self.server_address[:2]


class Feed:
    """Serves one named variant of the feed and records every request.

    `localhost` can resolve to either loopback family, so both are bound to the
    same port. Stopping closes both sockets: that is the unreachable service.
    """

    def __init__(self, root, port):
        self.root, self.port = Path(root), port
        self.variant, self.delay = "good", 0.0
        self.requests, self.lock, self.servers = [], threading.Lock(), []

    def start(self):
        check(not self.servers, "回环服务已在运行")
        feed = self

        class Handler(BaseHTTPRequestHandler):
            def answer(self):
                variant, delay = feed.variant, feed.delay
                # completed stays None unless the whole body was sent.
                entry = {
                    "time": time.time(), "method": self.command, "path": self.path,
                    "headers": [[name, value] for name, value in self.headers.items()],
                    "client": self.client_address[0], "client_port": self.client_address[1],
                    # Where the connection really arrived, not where it should have.
                    **dict(zip(("server", "server_port"), self.connection.getsockname())),
                    "variant": variant, "completed": None,
                }
                with feed.lock:
                    feed.requests.append(entry)
                name = self.path.split("?", 1)[0].lstrip("/")
                source = feed.root / variant / name
                # Only the two files a variant holds are ever served.
                if "/" in name or name.startswith(".") or not source.is_file():
                    self.send_error(404)
                    return
                if name == "appcast.xml" and delay:
                    time.sleep(delay)
                self.send_response(200)
                self.send_header("Content-Type", "application/xml" if name.endswith(".xml") else "application/zip")
                self.send_header("Content-Length", str(source.stat().st_size))
                self.send_header("Cache-Control", "no-store")
                self.end_headers()
                if self.command != "HEAD":
                    with source.open("rb") as stream, contextlib.suppress(BrokenPipeError, ConnectionResetError):
                        shutil.copyfileobj(stream, self.wfile)
                        entry["completed"] = time.time()

            do_GET = do_HEAD = do_POST = do_PUT = answer

            def log_message(self, *_):
                pass

        class IPv6Server(LoopbackHTTPServer):
            address_family = socket.AF_INET6

        self.servers = [LoopbackHTTPServer(("127.0.0.1", self.port), Handler)]
        self.port = self.servers[0].server_address[1]
        try:
            self.servers.append(IPv6Server(("::1", self.port), Handler))
        except OSError:
            self.servers.pop().server_close()
            raise
        for server in self.servers:
            server.daemon_threads = True
            threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.1}, daemon=True).start()

    def stop(self):
        for server in self.servers:
            server.shutdown()
            server.server_close()
        self.servers = []

    def since(self, start, end=None):
        with self.lock:
            return [r for r in self.requests if r["time"] >= start and (end is None or r["time"] < end)]


def split_requests(requests):
    """(appcast, ZIP) counts. Any other request is a failure of its own."""
    appcast = [r for r in requests if r["path"].split("?", 1)[0] == "/appcast.xml"]
    archive = [r for r in requests if r["path"].split("?", 1)[0].endswith(".zip")]
    check(len(appcast) + len(archive) == len(requests),
          f"出现 appcast 与 ZIP 之外的请求：{sorted({r['path'] for r in requests} - {r['path'] for r in appcast + archive})}")
    return len(appcast), len(archive)


def downloads(requests):
    """ZIP responses whose whole body went out."""
    return [r for r in requests if r["path"].split("?", 1)[0].endswith(".zip") and r["completed"]]


def request_violations(requests, archive_name, private_values):
    """Everything in the requests that the approved scope does not allow."""
    found = []
    for request in requests:
        where = f"{request['method']} {request['path']}"
        if request["method"] != "GET":
            found.append(f"{where}：只允许 GET")
        if request["path"] not in ("/appcast.xml", f"/{archive_name}"):
            found.append(f"{where}：不是验收 appcast 或对应 ZIP，或带有参数")
        for name, value in request["headers"]:
            if name.lower() not in ALLOWED_HEADERS:
                found.append(f"{where}：未列入允许范围的请求头 {name}")
            for label, private in private_values.items():
                if private and private.lower() in value.lower():
                    found.append(f"{where}：请求头 {name} 含有{label}")
        agent = dict((n.lower(), v) for n, v in request["headers"]).get("user-agent", "")
        if not re.fullmatch(r"AgentDeck/[0-9.]+ Sparkle/[0-9.]+", agent):
            found.append(f"{where}：User-Agent 不是 Sparkle 标准格式：{agent!r}")
    return found


# --- Per-process packet attribution ----------------------------------------

PACKET = re.compile(r"^(?P<time>\d+\.\d+)\s+(?:\((?P<meta>[^)]*)\)\s+)?(?P<rest>(?:IP6?|ARP|ethertype).*)$")
ENDPOINTS = re.compile(r"^IP6?\s+(?P<source>\S+)\s+>\s+(?P<target>\S+?):\s+(?P<detail>.*)$")
TCP_FLAGS = re.compile(r"^Flags \[([^\]]*)\]")
QUERY = re.compile(r"(?:^|\s)([A-Z][A-Za-z0-9]*)(?: \(Q[UM]\))?\? (\S+)")
# A packet and the event it proves are this close; both use the wall clock.
ATTRIBUTION_SECONDS = 5
FLOW_SECONDS = 60


def background_session_sources(root):
    """Look for Swift and Objective-C background URLSession constructors."""
    constructor = re.compile(r"\bbackground\s*\(\s*withIdentifier\s*:|\bbackgroundSessionConfiguration(?:WithIdentifier)?\b")
    paths = (path for name in ("AgentDeckApp", "AgentDeckShared", "AgentDeckWidget")
             for path in (Path(root) / "apps/macos" / name).rglob("*")
             if path.suffix in {".swift", ".m", ".mm", ".h"})
    return sorted(str(path.relative_to(root)) for path in paths if constructor.search(path.read_text(encoding="utf-8")))


def endpoint(value):
    """tcpdump -n prints address.port; ICMP prints the bare address."""
    host, _, port = value.rpartition(".")
    if port.isdigit() and (":" in host or host.count(".") == 3):
        return host, int(port)
    return value, None


def is_loopback(host):
    return host.startswith("127.") or host in ("::1", "localhost") or host.startswith("fe80::1%lo")


def same_endpoint(one, other):
    """The same address and port, whatever way an IPv6 address is written."""
    def plain(host):
        with contextlib.suppress(ValueError):
            return ipaddress.ip_address(host.split("%", 1)[0])
        return host
    return one[1] == other[1] and plain(one[0]) == plain(other[0])


def is_dhcp_request(source, target, detail):
    """A client's DHCP message by ports and content. The system writes it below
    the socket layer, so it never names a process. TCP never matches."""
    return (source[1], target[1]) == (68, 67) and detail.startswith("BOOTP/DHCP, Request") or (
        source[1], target[1]) == (546, 547) and detail.startswith("dhcp6 ")


def parse_packets(text):
    """Every IP packet, or a failure: a line that cannot be read is not silence.

    `direction` is "out", "in", or None when pktap did not say. `opens` marks a
    packet that can begin a flow: a SYN without ACK, whatever other flags it
    carries (ECN setup prints as [SEW]), or any datagram. `proxy` names a system
    proxy that sent the packet without saying for whom.
    """
    packets = []
    for line in text.splitlines():
        match = PACKET.match(line)
        ends = match and ENDPOINTS.match(match["rest"])
        if not ends:
            check(not re.match(r"\d+\.\d+ .*\bIP6? ", line), f"无法解读抓包中的 IP 记录：{line[:160]}")
            continue
        meta = match["meta"] or ""
        # proc is the socket's process, eproc the one it acts for (for example
        # mDNSResponder resolving a name on behalf of the App). tcpdump prints
        # "eproc :" when only a UUID is known, which names nobody.
        named = [(role, name, int(pid)) for role, name, pid in re.findall(r"\b(e?proc) ([^:,()]*):(\d+)", meta)]
        proxies = {pid: PROXY_BASENAMES[name][:16] for role, name, pid in named
                   if role == "proc" and name in PROXY_BASENAMES}
        effective_owners = [(name, pid) for role, name, pid in named if role == "eproc" and pid]
        effective_count = len(re.findall(r"(?:^|[ ,])eproc(?=[: ,]|$)", meta))
        proxy_pid = (next(iter(proxies)) if len(proxies) == 1
                     and len(re.findall(r"(?:^|[ ,])proc(?=[: ,]|$)", meta)) == 1 else None)
        other_origin = any(pid != proxy_pid for _, pid in effective_owners)
        source, target = endpoint(ends["source"]), endpoint(ends["target"])
        directions = set(re.findall(r"(?:^|[ ,])(in|out)(?=$|[ ,])", meta))
        tcp = TCP_FLAGS.match(ends["detail"])
        flags = set(tcp[1]) if tcp else set()
        questions = QUERY.findall(ends["detail"])
        packets.append({
            "raw_line": line, "time": float(match["time"]), "owners": {(name, pid) for _, name, pid in named},
            "proxy": next(iter(proxies.values())) if proxies and not other_origin else None, "proxied": bool(proxies),
            "proxy_sender": next(iter(proxies.values())) if proxies else None, "proxy_pid": proxy_pid,
            "effective_owners": effective_owners, "effective_count": effective_count,
            "queries": [name for _, name in questions],
            "protocol": "tcp" if tcp else "udp" if source[1] is not None and target[1] is not None else None,
            "direction": directions.pop() if len(directions) == 1 else None,
            "source": source, "target": target,
            "opens": "S" in flags and "." not in flags if tcp else source[1] is not None and target[1] is not None,
            "dhcp": not tcp and is_dhcp_request(source, target, ends["detail"]),
        })
    return packets


def owned(packet, pids, names):
    return any(pid in pids or name in names for name, pid in packet["owners"])


def leaves(packet):
    """Whether the packet went to another host, or could have: without a
    direction, either end may be the remote one."""
    if packet["direction"] == "in":
        return False
    ends = [packet["target"]] if packet["direction"] == "out" else [packet["source"], packet["target"]]
    return any(not is_loopback(host) for host, _ in ends)


def show(packet):
    return f"{packet['target'][0]}:{packet['target'][1]}" + ("" if packet["direction"] else "（方向未知）")


def outside_targets(packets, pids, names=APP_PROCESS_NAMES):
    """Non-loopback targets the App or one of its children sent to.

    Names count here, and only here: they can add a violation, never excuse one.
    """
    return sorted({show(packet) for packet in packets if leaves(packet) and owned(packet, pids, names)})


def ownerless_flows(packets, pids, names=APP_PROCESS_NAMES):
    """New flows to other hosts that cannot be shown not to be the App's.

    A flow is somebody else's once one of its packets, close in time, names
    another process. If one names the App, the ownerless packet is the App's.
    A proxy that does not say whom it acts for is not another process.
    """
    def key(packet):
        return packet["protocol"], frozenset((packet["source"], packet["target"]))
    others = {}
    for packet in packets:
        if packet["owners"] and not packet["proxy"] and not owned(packet, pids, names):
            others.setdefault(key(packet), []).append(packet["time"])
    return sorted({show(packet) for packet in packets
                   if packet["opens"] and leaves(packet) and not packet["owners"] and not packet["dhcp"]
                   and not any(abs(seen - packet["time"]) <= FLOW_SECONDS for seen in others.get(key(packet), []))})


def system_proxy_path(packet, history):
    """Use the pktap sender PID and path observations bracketing this packet."""
    expected = PROXY_BASENAMES.get(packet["proxy_sender"])
    allowed = PROXY_EXECUTABLES.get(expected, ())
    matches = [record["path"] for record in history.get(packet.get("proxy_pid"), ())
               if record["first_seen"] <= packet["time"] <= record["last_seen"]
               and record["path"] in allowed]
    return matches[0] if len(matches) == 1 else None


def apple_address(host):
    with contextlib.suppress(ValueError):
        return ipaddress.ip_address(host) in APPLE_NETWORK
    return False


def safe_proxy_text(value, private):
    """Keep tcpdump's header wording while masking identifiers and opaque tokens."""
    for item in sorted(set(private.values()) - {""}, key=len, reverse=True):
        value = re.sub(rf"(?<![A-Za-z0-9]){re.escape(item)}(?![A-Za-z0-9])", "<redacted>", value, flags=re.I)
    return re.sub(r"(?i)gh[pousr]_[A-Za-z0-9]{20,}|AKIA[A-Z0-9]{16}|[A-Za-z0-9_+=-]{32,}",
                  "<redacted>", value)


def proxy_observation(packet, since, system_proxies, app_pids, attribution_proven):
    path = system_proxy_path(packet, system_proxies)
    if owned(packet, app_pids, APP_PROCESS_NAMES):
        verdict, basis = "App 出站", "发送者或 eproc 属于 App"
    elif not path:
        verdict, basis = "归属未决", "未核实系统发送路径"
    elif packet["effective_count"] != len(packet["effective_owners"]):
        verdict, basis = "归属未决", "有 eproc 但无法识别有效 PID"
    elif any(pid != packet["proxy_pid"] for _, pid in packet["effective_owners"]):
        verdict, basis = "已标注其他发起者", "eproc 未归到 App"
    elif not attribution_proven:
        verdict, basis = "归属未决", "系统代理归属对照未成立"
    elif packet["direction"] != "out":
        verdict, basis = "归属未决", "无法核实发送方向"
    elif apple_address(packet["target"][0]):
        verdict, basis = "系统自身流量", "已核实系统发送者，eproc 缺失或指向自身"
    else:
        verdict, basis = "系统自身流量（须人工判读）", "已核实系统发送者，eproc 缺失或指向自身，目标未确认为 Apple"
    if packet["time"] < since:
        basis += "（App 首次启动前）"
    return path, verdict, basis


def eproc_shape(packet):
    count, valid = packet["effective_count"], len(packet["effective_owners"])
    if not count:
        return "无字段"
    if count == valid:
        return "有 PID"
    if valid:
        return "有 PID 及未识别字段"
    if re.search(r"\beproc :(?=[ ,)]|$)", packet.get("raw_line", "")):
        return "只有 UUID"
    return "无有效 PID"


def proxied_traffic(packets, since, system_proxies, app_pids=(), *, attribution_proven=False, private=None):
    """Classify and group every potentially outbound proxy packet."""
    listed = {}
    private = private if private is not None else private_values()
    for packet in packets:
        if not packet["proxied"] or not leaves(packet):
            continue
        path, verdict, basis = proxy_observation(packet, since, system_proxies, app_pids, attribution_proven)
        queries = safe_proxy_text(" ".join(packet["queries"]), private)
        origin = ", ".join(f"{safe_proxy_text(name, private)}:{pid}" for name, pid in packet["effective_owners"])
        if packet["effective_count"] != len(packet["effective_owners"]):
            origin = f"{origin}, 无有效 PID" if origin else "有 eproc，无有效 PID"
        key = verdict, packet["proxy_sender"], show(packet), queries, packet["proxy_pid"], path, origin, eproc_shape(packet), basis
        if key not in listed:
            listed[key] = [packet["time"], 0]
        listed[key][0] = min(listed[key][0], packet["time"])
        listed[key][1] += 1
    return [{"verdict": verdict, "process": process, "target": target, "queries": queries,
             "pid": pid, "path": path, "eproc": origin, "eproc_shape": shape, "basis": basis, "time": when, "count": count}
            for (verdict, process, target, queries, pid, path, origin, shape, basis), (when, count) in listed.items()]


def proxy_packet_evidence(work, name, packets, since, system_proxies, app_pids=(), *, attribution_proven=False):
    evidence = work / "evidence"
    private = private_values()
    (evidence / f"{name}-proxy-executables.json").write_text(
        json.dumps({pid: [dict(item, path=safe_proxy_text(item["path"], private)) for item in records]
                    for pid, records in system_proxies.items()}, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    with (evidence / f"{name}-proxy-packets.jsonl").open("w", encoding="utf-8") as output:
        for packet in packets:
            if not packet["proxied"] or not leaves(packet):
                continue
            path, verdict, basis = proxy_observation(packet, since, system_proxies, app_pids, attribution_proven)
            row = {"raw": safe_proxy_text(packet["raw_line"], private), "pid": packet["proxy_pid"], "path": path,
                   "effective_pids": [pid for _, pid in packet["effective_owners"]],
                   "eproc_field_count": packet["effective_count"], "eproc_shape": eproc_shape(packet),
                   "verdict": verdict, "basis": basis}
            output.write(json.dumps(row, ensure_ascii=False) + "\n")
    return proxied_traffic(packets, since, system_proxies, app_pids,
                           attribution_proven=attribution_proven, private=private)


def sent_by(packet, processes):
    """Whether one of these processes, in its own lifetime, sent the packet.

    A process is a PID between its start and its end: a PID alone can be used
    again, and a name alone can belong to anyone.
    """
    return packet["direction"] == "out" and any(
        pid == process["pid"] and process["start"] <= packet["time"] <= (process["end"] or float("inf"))
        for _, pid in packet["owners"] for process in processes)


def unattributed_requests(packets, requests, processes):
    """Feed requests this capture did not see leaving one of these processes.

    The feed knows both ends of the connection and the time of each request, so
    every one of them is a control: a capture that missed it, or lost its
    process, proves no silence.
    """
    def matches(packet, request):
        return (sent_by(packet, processes) and packet["protocol"] == "tcp"
                and same_endpoint(packet["target"], (request["server"], request["server_port"]))
                and same_endpoint(packet["source"], (request["client"], request["client_port"]))
                and abs(packet["time"] - request["time"]) <= ATTRIBUTION_SECONDS)
    return [request for request in requests if not any(matches(packet, request) for packet in packets)]


def connected(packets, control):
    """The control's own TCP connection to the peer it reported, not merely a
    packet of the same process: a name lookup is no connection."""
    return any(sent_by(packet, [control["process"]]) and packet["protocol"] == "tcp" and packet["opens"]
               and same_endpoint(packet["target"], control["remote"]) and same_endpoint(packet["source"], control["local"])
               for packet in packets)


class Capture:
    """One pktap capture. tcpdump needs root; the runner has passwordless sudo.

    A capture that ends early, loses packets, or cannot be read raises, so an
    empty list always means that nothing was sent. `control` is the outside
    connection made during it; the final record must still hold it.
    """

    def __init__(self, path, run=subprocess.run, popen=subprocess.Popen, pause=time.sleep, timeout=None):
        self.path, self.process, self.run, self.popen, self.pause = Path(path), None, run, popen, pause
        self.control = None
        self.timeout = timeout

    def __enter__(self):
        # Headers are enough, and a larger buffer keeps a ZIP download from
        # crowding packets out.
        with self.path.with_suffix(".log").open("wb") as log:
            self.process = self.popen(
                ["sudo", "-n", "tcpdump", "-i", "pktap,all", "-B", "32768", "-s", "512", "-U", "-w", str(self.path)],
                stdout=log, stderr=log, start_new_session=True)
        try:
            wait_for(lambda: self.path.exists() and b"listening on" in self.path.with_suffix(".log").read_bytes(),
                     self.timeout or 20, "tcpdump 没有开始记录")
        except Failure:
            self.stop()
            raise
        return self

    def stop(self):
        if self.process and self.process.poll() is None:
            # Non-pty sudo can discard SIGINT on macOS. It relays SIGTERM
            # to tcpdump, which uses the same cleanup handler for both.
            options = {"timeout": self.timeout} if self.timeout else {}
            self.run(["sudo", "-n", "kill", "-TERM", str(self.process.pid)], check=False, **options)
            try:
                self.process.wait(self.timeout or 20)
            except subprocess.TimeoutExpired:
                self.run(["sudo", "-n", "kill", "-KILL", str(self.process.pid)], check=False, **options)
                with contextlib.suppress(subprocess.TimeoutExpired):
                    self.process.wait(self.timeout or 20)

    def __exit__(self, *_):
        self.stop()

    def finish(self):
        """Ends the capture and returns its packets."""
        started = time.monotonic()
        try:
            check(self.process.poll() is None, "抓包在场景结束前已经退出，之后的出站没有记录")
            # SIGTERM breaks the libpcap loop before the last buffered batch
            # is read. The default read interval is one second.
            self.pause(2)
            check(self.process.poll() is None, "抓包在收尾等待期间退出，无法确认已读取尾部报文")
            self.stop()
        finally:
            elapsed = time.monotonic() - started
            tail = version = "unavailable"
            with contextlib.suppress(OSError):
                tail = self.path.with_suffix(".log").read_bytes()[-512:].decode(errors="replace").strip()
            with contextlib.suppress(OSError, subprocess.SubprocessError):
                result = self.run(["sudo", "--version"], capture_output=True, text=True, errors="replace", timeout=5)
                if result.returncode == 0 and result.stdout:
                    version = result.stdout.splitlines()[0]
            print(f"tcpdump stop: {elapsed:.3f}s, own sudo launcher PID: {self.process.pid}, "
                  f"exit: {self.process.returncode}, sudo: {version}, log tail: {tail!r}", flush=True)
        check(self.process.returncode == 0, f"抓包没有正常结束（退出码 {self.process.returncode}）")
        dropped = re.search(rb"(\d+) packets? dropped by kernel", self.path.with_suffix(".log").read_bytes())
        check(dropped, "抓包没有给出丢包统计，不能证明记录完整")
        check(int(dropped[1]) == 0, f"抓包丢失了 {int(dropped[1])} 个包，不能证明记录完整")
        packets = self.packets()
        check(self.control is None or connected(packets, self.control), "最终的抓包里没有非回环对照的连接")
        return packets

    def packets(self):
        """Readable while the capture is still running because of -U."""
        for _ in range(5):
            result = self.run(
                ["sudo", "-n", "tcpdump", "-r", str(self.path), "-n", "-tt", "-k", "NPD"],
                capture_output=True, text=True, errors="replace", **({"timeout": self.timeout} if self.timeout else {}))
            # Only a running capture can end in a half-written block.
            if result.returncode == 0 or self.process.poll() is not None or "truncated" not in result.stderr:
                break
            self.pause(1)
        check(result.returncode == 0, f"读取抓包失败（退出码 {result.returncode}）：{result.stderr.strip()[-200:]}")
        return parse_packets(result.stdout)


# --- Counterexample feeds ---------------------------------------------------

def rewrite_enclosure(source, target, signature=None, length=None):
    """Copies an appcast, changing only the ZIP signature and length."""
    ET.register_namespace("sparkle", SPARKLE_NS)
    tree = ET.parse(source)
    enclosures = tree.getroot().findall("./channel/item/enclosure")
    check(len(enclosures) == 1, "appcast 须恰好含一个 enclosure")
    if signature is not None:
        enclosures[0].set(f"{{{SPARKLE_NS}}}edSignature", signature)
    if length is not None:
        enclosures[0].set("length", str(length))
    tree.write(target, encoding="utf-8", xml_declaration=True)


def read_enclosure(source):
    enclosure = ET.parse(source).getroot().find("./channel/item/enclosure")
    return enclosure.get(f"{{{SPARKLE_NS}}}edSignature"), int(enclosure.get("length"))


def broken_signature(signature):
    """A well-formed Ed25519 signature that cannot belong to the same ZIP."""
    raw = bytearray(base64.b64decode(signature, validate=True))
    check(len(raw) == 64, "edSignature 须为 64 字节")
    raw[0] ^= 0xFF
    return base64.b64encode(bytes(raw)).decode()


# --- Authorization rules -----------------------------------------------------

# securityd stamps these on every write, so a restored rule never matches them.
VOLATILE_RULE_KEYS = {"created", "modified", "version", "identifier", "requirement"}


def parse_rule(data):
    return {key: value for key, value in plistlib.loads(data).items() if key not in VOLATILE_RULE_KEYS}


def is_allow_rule(rule):
    return rule.get("class") == "allow" or (rule.get("class") == "rule" and rule.get("rule") == ["allow"])


class AuthorizationRights:
    """Opens the two rights and puts back exactly what was there before.

    Sparkle's own right does not exist on a clean runner until Sparkle first
    asks for it. Its original state is then "absent", and restoring means
    removing it, not writing a saved rule.

    The originals are on disk before the first write and stay there until both
    rights read back as they were. A run that is killed in between leaves them
    for the workflow's cleanup step (`restore`). They are rules, not secrets,
    and live outside the uploaded evidence directory.
    """

    def __init__(self, directory, rights=AUTHORIZATION_RIGHTS, run=subprocess.run):
        self.directory, self.rights, self.run = Path(directory), rights, run
        self.state = self.directory / "originals.json"

    def read(self, right):
        result = self.run(["security", "authorizationdb", "read", right], capture_output=True)
        if result.returncode == 0:
            return result.stdout
        # -60005 is errAuthorizationDenied, the documented answer for a right
        # that is not defined. Any other error is not evidence of absence.
        check(b"-60005" in result.stdout + result.stderr, f"无法读取授权项 {right}")
        return None

    def save(self, originals):
        self.directory.mkdir(mode=0o700, exist_ok=True)
        partial = self.state.with_suffix(".partial")
        partial.unlink(missing_ok=True)
        with os.fdopen(os.open(partial, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as stream:
            json.dump({right: None if rule is None else base64.b64encode(rule).decode()
                       for right, rule in originals.items()}, stream)
            stream.flush()
            os.fsync(stream.fileno())
        partial.replace(self.state)

    def open(self):
        check(not self.state.exists(), "上一次改写的授权项尚未恢复")
        self.save({right: self.read(right) for right in self.rights})
        for right in self.rights:
            result = self.run(["sudo", "-n", "security", "authorizationdb", "write", right, "allow"], capture_output=True)
            current = self.read(right) if result.returncode == 0 else None
            check(current is not None and is_allow_rule(parse_rule(current)),
                  f"改写授权策略：{right} 写入失败，或读回的规则不是放行")

    def restore_one(self, right, original):
        if original is None:
            self.run(["sudo", "-n", "security", "authorizationdb", "remove", right], capture_output=True)
        else:
            self.run(["sudo", "-n", "security", "authorizationdb", "write", right], input=original, capture_output=True)
        current = self.read(right)
        same = current is None if original is None else current is not None and parse_rule(current) == parse_rule(original)
        check(same, f"{right} 没有恢复为{'不存在' if original is None else '原定义'}")

    def restore(self):
        """Every right is tried, whatever happens to the others."""
        if not self.state.exists():
            return False
        problems = []
        with shielded() as received:
            for right, saved in json.loads(self.state.read_text(encoding="utf-8")).items():
                try:
                    self.restore_one(right, None if saved is None else base64.b64decode(saved))
                except Exception as error:
                    problems.append(str(error) if isinstance(error, Failure) else f"{right}：{type(error).__name__}: {error}")
            if not problems:
                self.state.unlink()
        failed = "恢复授权策略失败：" + "；".join(problems) if problems else ""
        if received:
            raise Interrupted(received[0], failed)
        check(not problems, failed)
        return True

    def close(self, error):
        """Restores after `error`. If that fails too, both are reported."""
        try:
            self.restore()
        except Failure as problem:
            if error is None:
                raise
            if isinstance(error, Interrupted):
                raise Interrupted(error.signum, str(problem)) from error
            raise Failure(f"{error}；{problem}") from error

    def __enter__(self):
        try:
            self.open()
        except BaseException as error:
            self.close(error)
            raise
        return self

    def __exit__(self, _, error, __):
        self.close(error)


# --- UI bridge ---------------------------------------------------------------

class Bridge:
    """Hands one UI command at a time to the UI test and waits for its answer."""

    def __init__(self):
        self.commands, self.answers, self.counter = queue.Queue(), queue.Queue(), 0
        self.events = []
        bridge = self

        class Handler(BaseHTTPRequestHandler):
            def reply(self, value):
                body = json.dumps(value).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def do_GET(self):
                try:
                    self.reply(bridge.commands.get(timeout=5))
                except queue.Empty:
                    self.reply({"id": 0, "action": "idle"})

            def do_POST(self):
                bridge.answers.put(json.loads(self.rfile.read(int(self.headers["Content-Length"]))))
                self.reply({})

            def log_message(self, *_):
                pass

        self.server = LoopbackHTTPServer(("127.0.0.1", 0), Handler)
        self.server.daemon_threads = True
        self.port = self.server.server_address[1]
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def call(self, action, timeout=UI_TIMEOUT, **arguments):
        self.counter += 1
        identifier = self.counter
        self.commands.put({"id": identifier, "action": action, "timeout": timeout, **arguments})
        deadline = time.monotonic() + timeout + 60
        while True:
            try:
                answer = self.answers.get(timeout=max(0.1, deadline - time.monotonic()))
            except queue.Empty:
                raise Failure(f"界面操作没有回应：{action} {arguments}") from None
            # A late answer to a command that already timed out is not this one.
            self.events.extend({"command": answer.get("id"), "event": event} for event in answer.get("events", []))
            if answer.get("id") == identifier:
                break
        check(answer.get("ok"), f"界面操作失败：{action} {arguments}：{answer.get('error')}")
        return answer.get("value")

    def close(self):
        self.server.shutdown()
        self.server.server_close()


# --- Host --------------------------------------------------------------------

class Host:
    """Everything a scenario does to, or reads from, the disposable runner."""

    def __init__(self, work, installed=INSTALLED):
        self.work, self.installed = Path(work), Path(installed)

    def run(self, *command, check_status=True, **options):
        result = subprocess.run([str(part) for part in command], capture_output=True, text=True, errors="replace", **options)
        if check_status:
            check(result.returncode == 0, f"命令失败：{Path(str(command[0])).name}：{(result.stderr or result.stdout).strip()[-400:]}")
        return result

    def processes(self):
        rows = []
        for line in self.run("ps", "-axo", "pid=,ppid=,uid=,comm=").stdout.splitlines():
            fields = line.split(None, 3)
            if len(fields) == 4:
                rows.append({"pid": int(fields[0]), "ppid": int(fields[1]), "uid": int(fields[2]), "path": fields[3]})
        return rows

    def proxy_executables(self):
        rows = self.run("ps", "-axo", "pid=,lstart=,comm=", env={**os.environ, "LC_ALL": "C"}, timeout=3).stdout
        found = []
        for line in rows.splitlines():
            fields = line.split(None, 6)
            if len(fields) != 7 or Path(fields[6]).name not in PROXY_EXECUTABLES:
                continue
            with contextlib.suppress(OSError, ValueError):
                path = Path(fields[6])
                if path.is_absolute():
                    resolved = str(path.resolve(strict=True))
                    if resolved in PROXY_EXECUTABLES[path.name]:
                        start = datetime.strptime(" ".join(fields[1:6]), "%a %b %d %H:%M:%S %Y").timestamp()
                        found.append((int(fields[0]), start, resolved))
        return found

    def app_processes(self):
        return [p for p in self.processes() if p["path"] == str(self.installed / "Contents/MacOS/AgentDeck")]

    def tree(self, roots):
        rows, found = self.processes(), set(roots)
        while True:
            more = {p["pid"] for p in rows if p["ppid"] in found} - found
            if not more:
                return found
            found |= more

    def updater_paths(self):
        framework = self.installed / "Contents/Frameworks/Sparkle.framework"
        return {(framework / tool).resolve() for tool in ("Autoupdate", "Updater.app/Contents/MacOS/Updater")}

    def updaters(self):
        paths = self.updater_paths()
        return [p for p in self.processes() if Path(p["path"]).name in ("Autoupdate", "Updater")
                and Path(p["path"]).resolve() in paths]

    def signal(self, pid, value=signal.SIGTERM):
        with contextlib.suppress(ProcessLookupError):
            os.kill(pid, value)

    def install(self, source, owner=None):
        check(not self.app_processes(), "重新安装前 App 仍在运行")
        self.run("sudo", "-n", "/bin/rm", "-rf", self.installed)
        self.run("ditto", source, self.installed)
        if owner:
            self.run("sudo", "-n", "chown", "-R", owner, self.installed)

    def reset_preferences(self):
        self.run("defaults", "delete", BUNDLE_ID, check_status=False)
        left = self.run("defaults", "read", BUNDLE_ID, check_status=False)
        check(left.returncode != 0, "偏好没有清空")
        # Sparkle keeps a staged download and its installation state here.
        shutil.rmtree(Path.home() / "Library/Caches" / BUNDLE_ID / "org.sparkle-project.Sparkle", ignore_errors=True)

    def preference(self, key):
        result = self.run("defaults", "read", BUNDLE_ID, key, check_status=False)
        return result.stdout.strip() if result.returncode == 0 else None

    def set_preference(self, key, value):
        self.run("defaults", "write", BUNDLE_ID, key, "-bool", "YES" if value else "NO")

    def make_check_due(self):
        """No recorded check counts as overdue (SPUUpdater.m 583-584)."""
        self.run("defaults", "delete", BUNDLE_ID, "SULastCheckTime", check_status=False)
        check(self.preference("SULastCheckTime") is None, "SULastCheckTime 没有删除")

    def make_check_recent(self):
        stamp = datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S +0000")
        self.run("defaults", "write", BUNDLE_ID, "SULastCheckTime", "-date", stamp)

    def bundle_access(self, app):
        """Audit every physical entry, without traversing directory symlinks."""
        paths = (
            ".", "Contents", "Contents/Info.plist", "Contents/_CodeSignature/CodeResources",
            "Contents/MacOS/AgentDeck", "Contents/Helpers/agentdeck",
            "Contents/PlugIns/AgentDeckWidget.appex/Contents/Info.plist",
            "Contents/Frameworks/Sparkle.framework/Sparkle",
            "Contents/Frameworks/Sparkle.framework/Autoupdate",
            "Contents/Frameworks/Sparkle.framework/Updater.app/Contents/MacOS/Updater",
        )
        def inspect(path, executable=False):
            try:
                status = path.stat()
            except OSError as error:
                return {"errno": error.errno}
            return {"mode": f"{stat.S_IMODE(status.st_mode):04o}",
                    "owner": f"{status.st_uid}:{status.st_gid}",
                    "accessible": os.access(path, os.R_OK | (os.X_OK if executable or stat.S_ISDIR(status.st_mode) else 0))}

        key = {relative: inspect(app / relative, relative not in (".", "Contents")
                                 and Path(relative).name not in ("Info.plist", "CodeResources")) for relative in paths}
        inaccessible_count, inspected = 0, 0
        examples, unscanned = {}, {}
        pending = [app]
        while pending:
            path = pending.pop()
            relative = str(path.relative_to(app))
            details = inspect(path)
            inspected += 1
            if not details.get("accessible"):
                inaccessible_count += 1
                if len(examples) < 10:
                    examples[relative] = details
            if not path.is_symlink() and path.is_dir():
                try:
                    pending.extend(sorted(path.iterdir(), reverse=True))
                except OSError as error:
                    unscanned[relative] = error.errno
        return {"key": key, "inspected": inspected, "inaccessible_count": inaccessible_count,
                "inaccessible_examples": examples, "unscanned": unscanned}

    def identity(self):
        """Version, build, code directory hash, team, and owner on disk."""
        with contextlib.suppress(OSError, plistlib.InvalidFileException, KeyError):
            info = plistlib.loads((self.installed / "Contents/Info.plist").read_bytes())
            shown = self.run("codesign", "--display", "--verbose=4", self.installed, check_status=False).stderr
            fields = dict(line.split("=", 1) for line in shown.splitlines() if "=" in line)
            status = self.installed.stat()
            return {
                "version": info["CFBundleShortVersionString"], "build": info["CFBundleVersion"],
                "cdhash": fields.get("CDHash"), "team": fields.get("TeamIdentifier"),
                "owner": f"{status.st_uid}:{status.st_gid}", "inode": status.st_ino,
            }
        return None

    def immutable(self):
        return bool(self.installed.stat().st_flags & stat.UF_IMMUTABLE)

    def signature_valid(self):
        return self.signature_report()["exit"] == 0

    def signature_report(self):
        result = self.run("codesign", "--verify", "--deep", "--strict", self.installed, check_status=False)
        return {"exit": result.returncode, "stdout": result.stdout.strip(), "stderr": result.stderr.strip()}

    def extension_identity(self, app=None):
        """Version and code directory hash of the extension inside one App."""
        extension = Path(app or self.installed) / "Contents/PlugIns/AgentDeckWidget.appex"
        with contextlib.suppress(OSError, plistlib.InvalidFileException, KeyError):
            info = plistlib.loads((extension / "Contents/Info.plist").read_bytes())
            shown = self.run("codesign", "--display", "--verbose=4", extension, check_status=False).stderr
            return {"version": info["CFBundleShortVersionString"],
                    "cdhash": dict(line.split("=", 1) for line in shown.splitlines() if "=" in line).get("CDHash")}
        return None

    def widget_registration_text(self, artifact=None):
        result = self.run("/usr/bin/pluginkit", "-m", "-A", "-D", "-vv", "-i", WIDGET_ID, check_status=False)
        if artifact:
            path = self.work / "evidence" / artifact
            status = {"exit": result.returncode, "stdout": result.stdout, "stderr": result.stderr}
            paths = ((path.with_suffix(".query.json"), json.dumps(status, ensure_ascii=False, indent=2) + "\n"),
                     (path, result.stdout), (path.with_suffix(".stderr.txt"), result.stderr))
            errors = []
            for destination, content in paths:
                try:
                    destination.write_text(content, encoding="utf-8")
                except OSError as error:
                    errors.append(f"{destination.name}：{error.strerror}")
            check(not errors, f"无法保存 Widget 登记查询证据（退出码 {result.returncode}）：{'；'.join(errors)}")
        check(result.returncode == 0, f"读取 Widget 扩展登记失败（退出码 {result.returncode}）：{result.stderr.strip()}")
        return result.stdout

    def widget_registration(self, artifact=None):
        """The one registration at the installed path, with the version it was made for."""
        expected = str(self.installed / "Contents/PlugIns/AgentDeckWidget.appex")
        snapshot = ""

        def read_paths():
            nonlocal snapshot
            snapshot = self.widget_registration_text(artifact)
            return widget_registration_paths(snapshot)

        def unregister(path):
            result = self.run("/usr/bin/pluginkit", "-r", path, check_status=False)
            with (self.work / "evidence/widget-registration-cleanup.log").open("a", encoding="utf-8") as evidence:
                evidence.write(f"pluginkit -r {path}: exit={result.returncode}\n{result.stdout}{result.stderr}\n")

        try:
            paths = clear_job_widget_registrations(read_paths(), read_paths, unregister, self.work, keep=expected)
        except ProbeError as error:
            raise Failure(str(error)) from error
        if paths != [expected]:
            return None
        single = self.run("bash", ROOT / "scripts/check-macos-widget-registration.sh", self.installed, check_status=False)
        return parse_registration(snapshot) if single.returncode == 0 else None

    def started(self, pid):
        """When a process started, to the second."""
        shown = self.run("ps", "-o", "lstart=", "-p", pid, env={**os.environ, "LC_ALL": "C"}).stdout.strip()
        return datetime.strptime(shown, "%a %b %d %H:%M:%S %Y").timestamp()

    def log_boundary(self):
        return mark_log_boundary(self.work, self.run)

    def query_log(self, boundary, predicate, **options):
        return self.run(*log_command(boundary.query_start, predicate), check_status=False, **options)

    def log(self, boundary, predicate):
        result = self.query_log(boundary, predicate)
        check(result.returncode == 0, "无法读取统一日志")
        return parse_log(result.stdout, boundary)

    def sparkle_log(self, boundary):
        paths = self.updater_paths() | {(self.installed / "Contents/MacOS/AgentDeck").resolve()}
        return [entry for entry in self.log(boundary, 'category == "Sparkle"')
                if entry["path"] and Path(entry["path"]).resolve() in paths]

    def widget_reload_log(self, boundary, pid, timeout):
        result = self.query_log(boundary, widget_reload_predicate(pid), timeout=timeout)
        detail = (result.stderr or result.stdout).strip()[-400:]
        check(result.returncode == 0, f"无法读取统一日志（退出码 {result.returncode}）：{detail}")
        return result.stdout

    # Handoff probes

    def alive(self, pid):
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            return False
        except PermissionError:
            pass
        return True

    def bundle_inode(self):
        try:
            return self.installed.stat().st_ino
        except FileNotFoundError:
            return None

    def orphans(self):
        """Processes started from the bundle that no longer have a parent."""
        inside = str(self.installed) + "/Contents/Helpers/"
        return {p["pid"] for p in self.processes() if p["ppid"] == 1 and p["path"].startswith(inside)}

    def service_processes(self, pid):
        """UNFINISHED, see A7_UNFINISHED: every descendant, not only the service."""
        return self.tree({pid}) - {pid}

    def lock_owners(self):
        """UNFINISHED, see A7_UNFINISHED: who has the file open, not who holds
        the lock or in which mode."""
        lock = Path.home() / "Library/Application Support/AgentDeck/ownership.lock"
        shown = self.run("lsof", "-nPw", "-F", "p", "--", lock, check_status=False).stdout
        return {int(line[1:]) for line in shown.splitlines() if re.fullmatch(r"p\d+", line)}

    def system_job(self):
        result = self.run("sudo", "-n", "launchctl", "print", f"system/{UPDATER_LABEL}", check_status=False)
        if result.returncode != 0:
            check(f'Could not find service "{UPDATER_LABEL}"' in result.stderr + result.stdout,
                  f"无法查询系统域任务：{(result.stderr or result.stdout).strip()[-300:]}")
            return None
        match = re.search(r"^\s*pid = (\d+)$", result.stdout, re.MULTILINE)
        return int(match[1]) if match else 0

    def authorization_prompts(self):
        """The system process behind the dialog. It can outlive an earlier one."""
        return {p["pid"] for p in self.processes() if Path(p["path"]).name == "SecurityAgent"}


def parse_registration(text):
    """pluginkit -vv: `id(version)`, then indented fields. One entry only."""
    entries = re.findall(rf"^\W*{re.escape(WIDGET_ID)}\(([^)]*)\)", text, re.MULTILINE)
    uuids = re.findall(r"^\s*UUID = (\S+)", text, re.MULTILINE)
    return {"version": entries[0], "uuid": uuids[0]} if len(entries) == 1 and len(uuids) == 1 else None


def widget_reload_predicate(pid):
    return (f'(subsystem == "com.apple.chrono" AND processID == {int(pid)} AND eventMessage CONTAINS[c] "reload") OR '
            f'(process == "chronod" AND eventMessage CONTAINS "{BUNDLE_ID}" AND '
            '(eventMessage CONTAINS[c] "reload" OR eventMessage BEGINSWITH "Ignoring restricted or unknown extension"))')


def json_error_code(result):
    """The error code of one CLI answer, read from its JSON field."""
    for text in (result.stdout, result.stderr):
        with contextlib.suppress(ValueError, KeyError, TypeError):
            return json.loads(text)["error"]["code"]
    return None


# --- Scenario support ----------------------------------------------------------

class Context:
    def __init__(self, work, feed, bridge, host, capture=None, clock=time):
        self.work, self.feed, self.bridge, self.host = Path(work), feed, bridge, host
        self.capture, self.clock = capture, clock
        self.archive = f"AgentDeck_v{NEW_VERSION}_universal.zip"
        self.steps, self.pids, self.started = [], set(), clock.time()
        self.images, self.claim = [], None
        # Every run of the App: its PID, its start, and its end once it is gone.
        self.processes = []
        self.relaunch_requested = None
        # What system proxies sent during the capture; None without one.
        self.proxied = None
        self.proxy_history = None
        self.proxy_attribution_proven = False
        self.sampler_stop = threading.Event()

    # Recording

    def record(self, step, **measured):
        self.steps.append({"step": step, "measured": measured})
        print(f"  ok  {step} {json.dumps(measured, ensure_ascii=False)}", flush=True)

    def start_process_sampler(self, *, capture_proxies):
        if capture_proxies:
            self.proxy_history = {}
            self.sample_proxy_paths()
        sampler = threading.Thread(target=self.sample_processes, daemon=True)
        sampler.start()
        return sampler

    def sample_processes(self):
        """Observe the installed App and its installers independently of cleanup ownership."""
        while not self.sampler_stop.is_set():
            with contextlib.suppress(Failure, OSError):
                roots = {p["pid"] for p in self.host.app_processes()} | {p["pid"] for p in self.host.updaters()}
                self.pids |= self.host.tree(roots)
            if self.proxy_history is not None:
                self.sample_proxy_paths()
            self.sampler_stop.wait(0.5)

    def sample_proxy_paths(self):
        before = self.clock.time()
        with contextlib.suppress(Failure, OSError, subprocess.TimeoutExpired):
            observations = self.host.proxy_executables()
            after = self.clock.time()
            for pid, start, path in observations:
                records = self.proxy_history.setdefault(pid, {})
                record = records.setdefault((start, path), {"start": start, "path": path, "first_seen": after})
                record["last_seen"] = before

    def finish_proxy_paths(self, sampler):
        self.sampler_stop.set()
        sampler.join(5)
        if sampler.is_alive():
            return {}
        self.sample_proxy_paths()
        return self.proxy_path_history()

    def proxy_path_history(self):
        # Copy the mappings before taking a live view of the sampler's records.
        return {pid: [record.copy() for record in records.copy().values()]
                for pid, records in self.proxy_history.copy().items()}

    def identify(self, pid, expected=None):
        process = {"pid": pid, "start": self.host.started(pid), "end": None}
        if expected is not None:
            check((pid, process["start"]) == expected, "当前进程不是交接时观察到的新宿主")
        self.pids.add(pid)
        self.processes.append(process)

    def own_process(self, pid):
        active = next((p for p in self.processes if p["pid"] == pid and p["end"] is None), None)
        check(active and active["start"] == self.host.started(pid), "拒绝结束本场景未启动的 App")
        return active

    def close_ended(self):
        alive = {p["pid"] for p in self.host.app_processes()}
        for process in self.processes:
            if process["end"] is None and process["pid"] not in alive:
                process["end"] = self.clock.time()

    # App lifecycle

    def begin(self, checks=None, downloads=None, owner=None):
        """Clean preferences and a freshly installed old version."""
        self.quit_if_running()
        self.feed.variant, self.feed.delay = "good", 0.0
        source = self.work / "candidates/old/AgentDeck.app"
        if owner:
            self.record("赋予 root 归属前候选包权限", 候选=self.host.bundle_access(source))
        self.host.install(source, owner)
        if owner:
            access = self.host.bundle_access(self.host.installed)
            self.record("赋予 root 归属后安装包权限", 当前用户=os.getuid(), 安装包=access)
            identity, signature = self.host.identity(), self.host.signature_report()
            self.record("root 归属后的身份读取与独立签名验证", 身份=identity, 签名验证=signature)
            check(not access["inaccessible_count"] and not access["unscanned"] and all(
                entry.get("accessible") for entry in access["key"].values()), "普通用户不能读取或执行 root 归属候选的包内容")
        else:
            identity = self.host.identity()
            signature = {"exit": 0 if self.host.signature_valid() else 1}
        self.host.reset_preferences()
        if checks is not None:
            # An answered prompt and an earlier launch, as a settled install has.
            self.host.set_preference("SUHasLaunchedBefore", True)
            self.host.set_preference("SUEnableAutomaticChecks", checks)
        if downloads is not None:
            self.host.set_preference("SUAutomaticallyUpdate", downloads)
        check(identity and identity["version"] == OLD_VERSION and identity["build"] == OLD_BUILD and signature["exit"] == 0,
              "重新安装的旧版身份或签名不符")
        return identity

    def launch(self):
        check(not self.host.app_processes(), "拒绝在现有 App 进程上启动")
        start = self.clock.time()
        pid = self.bridge.call("launch", path=str(self.host.installed), arguments=["-AppleLanguages", "(en)", "-AppleLocale", "en_US"])
        running = wait_for(self.host.app_processes, 20, "App 没有启动", clock=self.clock)
        check(len(running) == 1 and running[0]["pid"] == pid, "运行的 App 不对应本场景的 XCUITest 启动")
        self.identify(pid)
        self.record("登记本场景启动的 App", PID=pid, 启动时间=self.processes[-1]["start"], 路径=running[0]["path"])
        self.bridge.call("status-item")
        return start, running[0]

    def quit(self):
        """The user's own quit, through the menu."""
        running = self.host.app_processes()
        check(len(running) == 1, "退出前应恰有一个 App 进程")
        pid = running[0]["pid"]
        self.own_process(pid)
        self.bridge.call("menu", choose="Quit AgentDeck")
        self.wait_app_exit(pid, 40, "状态栏菜单")
        self.settle_claim()

    def stop_app(self, pid):
        process = self.own_process(pid)
        self.host.signal(pid)
        self.record("仅向本场景已登记的 App 发送 SIGTERM", PID=pid, 启动时间=process["start"])
        self.wait_app_exit(pid, 40, "SIGTERM")

    def wait_app_exit(self, pid, timeout, method):
        wait_for(lambda: not self.host.alive(pid), timeout, f"App {pid} 没有退出", clock=self.clock)
        self.close_ended()
        self.record("已观察到 App PID 退出", PID=pid, 方式=method)

    def quit_if_running(self):
        running = self.host.app_processes()
        check(len(running) <= 1, "清理前发现多个 App 进程")
        if running:
            self.stop_app(running[0]["pid"])
        wait_for(lambda: not self.host.app_processes(), 40, "上一个场景的 App 没有退出", clock=self.clock)
        self.close_ended()
        # Sparkle launches independent jobs. Never signal them by name or path.
        wait_for(lambda: not self.host.updaters(), 40, "上一个场景的安装器没有退出", clock=self.clock)
        self.clock.sleep(1)
        self.settle_claim()

    # Observation

    def count(self, start, end=None):
        return split_requests(self.feed.since(start, end))

    def settle_claim(self):
        """A count holds until the App has quit, not just until its window ended."""
        if self.claim:
            start, expected, step = self.claim
            self.claim = None
            actual = self.count(start)
            check(actual == expected, f"{step}：观察之后、退出或下一步之前又有请求，期望 {expected}，实测 {actual}")

    def expect_silence(self, start, step):
        """Counts from `start`, but the window begins now, when the launch or
        action has been seen to finish. A slow launch cannot use it up."""
        self.settle_claim()
        observed = self.clock.time()
        self.clock.sleep(OBSERVE_SECONDS)
        appcast, archive = self.count(start)
        check((appcast, archive) == (0, 0), f"{step}：期望零请求，实测 appcast {appcast}、ZIP {archive}")
        self.claim = (start, (0, 0), step)
        self.record(step, 观察秒数=round(self.clock.time() - observed), appcast=0, ZIP=0)

    def relaunch_due(self):
        self.quit()
        self.host.make_check_due()
        return self.launch()

    def manual_check(self, step, preference):
        """One click makes one appcast request and changes no preference. The
        update window is closed, and the count must still hold when the App quits."""
        self.settle_claim()
        start = self.clock.time()
        self.bridge.call("menu", choose=CHECK_ITEM)
        self.bridge.call("wait", window=ALERT_WINDOW)
        # Sparkle hides Remind Me Later when automatic checks are off. The
        # window's close button is also Dismiss, without recording a skip.
        self.bridge.call("close", window=ALERT_WINDOW)
        self.bridge.call("absent", window=ALERT_WINDOW)
        observed = self.clock.time()
        self.clock.sleep(OBSERVE_SECONDS)
        appcast, archive = self.count(start)
        check((appcast, archive) == (1, 0), f"{step}：期望 1 次 appcast、0 次 ZIP，实测 {appcast}、{archive}")
        actual = self.host.preference("SUEnableAutomaticChecks")
        check(actual == preference, f"{step}：自动检查开关由 {preference} 变为 {actual}")
        self.claim = (start, (1, 0), step)
        self.record(step, 之后观察秒数=round(self.clock.time() - observed), appcast=1, ZIP=0, 自动检查开关=actual or "未作答")

    def dismiss_alert(self, button=LATER_BUTTON):
        self.bridge.call("click", window=ALERT_WINDOW, button=button)
        self.bridge.call("absent", window=ALERT_WINDOW)

    def screenshot(self, name):
        self.images.append(name)
        self.bridge.call("screenshot", name=name)

    def menu_screenshot(self, name):
        self.images.append(name)
        return self.bridge.call("menu", screenshot=name)

    # Updates

    def start_install(self):
        self.bridge.call("menu", choose=CHECK_ITEM)
        self.bridge.call("click", window=ALERT_WINDOW, button=INSTALL_BUTTON)

    def ready_to_relaunch(self):
        self.bridge.call("wait", button=RELAUNCH_BUTTON, timeout=UPDATE_TIMEOUT)

    def install_and_relaunch(self, old_pid):
        self.own_process(old_pid)
        self.relaunch_requested = (old_pid, int(self.clock.time()))
        self.bridge.call("click", window=STATUS_WINDOW, button=RELAUNCH_BUTTON)
        self.wait_app_exit(old_pid, UPDATE_TIMEOUT, "Sparkle 安装并重启")

    def wait_replaced(self, before, step):
        def replaced():
            now = self.host.identity()
            return now if now and now["version"] == NEW_VERSION and now["build"] == NEW_BUILD else None
        after = wait_for(replaced, UPDATE_TIMEOUT, f"{step}：磁盘上的版本没有变为 {NEW_VERSION}", clock=self.clock)
        check(self.host.signature_valid(), f"{step}：新版代码签名无效")
        check(after["team"] == before["team"], f"{step}：新旧版本的 Team ID 不同")
        return after

    def wait_relaunched(self, old_pid, *, expected=None):
        def relaunched():
            running = self.host.app_processes()
            return running[0] if len(running) == 1 and running[0]["pid"] != old_pid else None
        process = wait_for(relaunched, UPDATE_TIMEOUT, "新版没有启动", clock=self.clock)
        self.clock.sleep(5)
        check([p["pid"] for p in self.host.app_processes()] == [process["pid"]], "新版启动后没有保持运行")
        if expected is None:
            check(self.relaunch_requested and self.relaunch_requested[0] == old_pid
                  and self.host.started(process["pid"]) >= self.relaunch_requested[1],
                  "新进程不是本场景请求安装后启动的 App")
        self.close_ended()
        self.identify(process["pid"], expected)
        self.record("登记 Sparkle 重启的 App", 旧PID=old_pid, 新PID=process["pid"], 启动时间=self.processes[-1]["start"])
        return process

    def sparkle_says(self, boundary, *expected, process=None, timeout=40):
        """Waits until Sparkle has logged every expected text; returns its log."""
        def logged():
            entries = self.host.sparkle_log(boundary)
            said = [e["message"] for e in entries if process is None or e["process"] == process]
            return [e["message"] for e in entries] if all(any(text in line for line in said) for text in expected) else None
        return wait_for(logged, timeout, f"Sparkle 没有记录：{'、'.join(expected)}", interval=3, clock=self.clock)

    def connection_failure(self, boundary, pid, kind):
        # SULog+NSError.m logs the underlying URL error with its failing URL.
        url = f"(URL http://localhost:{self.feed.port}/appcast.xml)"

        def failed():
            return next((e for e in self.host.sparkle_log(boundary)
                         if e["pid"] == pid and url in e["message"]
                         and re.search(r"could(?: not|n['’]t) connect to the server", e["message"], re.I)), None)

        return wait_for(failed, OBSERVE_SECONDS, f"没有观察到本次{kind}检查连接回环服务失败", interval=2, clock=self.clock)

    def expect_unchanged(self, before, step):
        now = self.host.identity()
        check(now == before, f"{step}：旧版发生变化，{before} → {now}")
        check(self.host.signature_valid(), f"{step}：旧版代码签名失效")


# --- Scenarios -------------------------------------------------------------------

def privacy(ctx):
    # The control comes first: silence only means something once the same due
    # condition has been seen to produce a request, attributed to the App.
    ctx.begin(checks=True)
    ctx.host.make_check_due()
    start, _ = ctx.launch()
    observed = ctx.clock.time()
    ctx.clock.sleep(OBSERVE_SECONDS)
    requests = ctx.feed.since(start)
    appcast, archive = split_requests(requests)
    check(appcast >= 1, "正向对照：开启自动检查且已到期时没有观察到请求，零请求结论不成立")
    check(archive == 0, "默认设置下发现更新后自动下载了 ZIP")
    check(not unattributed_requests(ctx.capture.packets(), requests, ctx.processes[-1:]),
          "pktap 没有把 App 对回环服务的请求归到它的进程")
    ctx.record("正向对照：已到期且开启自动检查", 观察秒数=OBSERVE_SECONDS, appcast=appcast, ZIP=0,
               首个请求延迟秒=round(requests[0]["time"] - observed, 1), 归因="已归到 App 进程")

    # Answered with a refusal.
    ctx.begin()
    start, _ = ctx.launch()
    ctx.expect_silence(start, "干净偏好下首次启动")
    start, process = ctx.relaunch_due()
    ctx.bridge.call("wait", text=PERMISSION_TEXT)
    ctx.expect_silence(start, "第二次启动，询问尚未回答")
    ctx.screenshot("permission-prompt")
    # The control: another App is in front, so being in front afterwards is a change.
    ctx.bridge.call("background")
    check(ctx.bridge.call("frontmost") != process["pid"], "对照不成立：点击「检查更新…」之前 App 已在前台")
    ctx.bridge.call("menu", choose=CHECK_ITEM)
    ctx.bridge.call("front", text=PERMISSION_TEXT)
    wait_for(lambda: ctx.bridge.call("frontmost") == process["pid"], 10, "点击「检查更新…」没有把询问窗口带到前台", clock=ctx.clock)
    ctx.clock.sleep(5)
    check(ctx.count(start) == (0, 0), "询问窗口已显示时点击「检查更新…」产生了请求")
    ctx.record("询问窗口已显示时点击「检查更新…」", appcast=0, ZIP=0, 点击前="其他 App 在前台", 点击后="询问窗口在前台")
    start = ctx.clock.time()
    ctx.bridge.call("click", text=PERMISSION_TEXT, button=DECLINE_BUTTON)
    ctx.expect_silence(start, "拒绝询问之后")
    check(ctx.host.preference("SUEnableAutomaticChecks") == "0", "拒绝询问没有写入关闭")
    start, _ = ctx.relaunch_due()
    ctx.expect_silence(start, "拒绝后重启，检查已到期")
    ctx.bridge.call("absent", text=PERMISSION_TEXT)
    ctx.manual_check("拒绝后点一次「检查更新…」", "0")
    start, _ = ctx.relaunch_due()
    ctx.expect_silence(start, "拒绝后点过一次，再重启")

    # A click before the prompt ever appeared does not answer it.
    ctx.begin()
    ctx.launch()
    ctx.manual_check("首启询问尚未弹出时点一次「检查更新…」", None)
    start, _ = ctx.relaunch_due()
    ctx.bridge.call("wait", text=PERMISSION_TEXT)
    ctx.expect_silence(start, "首启点过之后的第二次启动，照常询问")

    # Consent, then a change of mind in Settings.
    ctx.settle_claim()
    start = ctx.clock.time()
    ctx.bridge.call("click", text=PERMISSION_TEXT, button=ACCEPT_BUTTON)
    wait_for(lambda: ctx.count(start)[0], OBSERVE_SECONDS, "同意后没有发生定时检查", clock=ctx.clock)
    ctx.clock.sleep(5)
    appcast, archive = ctx.count(start)
    check(archive == 0, "同意后的定时检查自动下载了 ZIP")
    check(ctx.host.preference("SUEnableAutomaticChecks") == "1", "同意询问没有写入开启")
    ctx.record("同意询问后的定时检查", appcast=appcast, ZIP=0)
    ctx.quit()
    ctx.launch()
    ctx.bridge.call("menu", choose="Settings…")
    ctx.bridge.call("toggle", window=SETTINGS_PANE, label=CHECK_TOGGLE, on=False)
    wait_for(lambda: ctx.host.preference("SUEnableAutomaticChecks") == "0", 10, "设置中的关闭没有生效", clock=ctx.clock)
    start, _ = ctx.relaunch_due()
    ctx.expect_silence(start, "同意后在设置中关闭，再重启")


def flow(ctx):
    before = ctx.begin(checks=True)
    # Remind Me Later is only offered with automatic checks enabled. Keep the
    # scheduled check out of the way until we've exercised Later and Skip.
    ctx.host.make_check_recent()
    ctx.launch()
    ctx.bridge.call("menu", choose=CHECK_ITEM)
    ctx.bridge.call("wait", window=ALERT_WINDOW)
    ctx.screenshot("update-alert")
    ctx.dismiss_alert()
    checked_again = ctx.clock.time()
    ctx.bridge.call("menu", choose=CHECK_ITEM)
    ctx.bridge.call("wait", window=ALERT_WINDOW)
    check(ctx.count(checked_again) == (1, 0), "稍后提醒后手动再查没有恰好请求一次 appcast")
    ctx.record("稍后提醒后再次检查仍提供同一更新", appcast=1, ZIP=0)

    ctx.dismiss_alert(SKIP_BUTTON)
    ctx.quit()
    ctx.host.make_check_due()
    ctx.feed.delay = 5
    start, _ = ctx.launch()
    wait_for(lambda: ctx.count(start)[0], OBSERVE_SECONDS, "跳过后没有发生定时检查", clock=ctx.clock)
    ctx.clock.sleep(15)
    ctx.bridge.call("absent", window=ALERT_WINDOW)
    titles = ctx.bridge.call("menu")
    check(CHECK_ITEM in titles and PENDING_ITEM not in titles, f"跳过的版本仍被后台提示：{titles}")
    ctx.record("跳过此版本后定时检查不再提示", appcast=ctx.count(start)[0])

    # Unreachable service: a scheduled check stays quiet, a manual one explains.
    ctx.quit()
    ctx.host.reset_preferences()
    ctx.host.set_preference("SUHasLaunchedBefore", True)
    ctx.host.set_preference("SUEnableAutomaticChecks", True)
    ctx.host.make_check_due()
    ctx.feed.stop()
    try:
        background_start = ctx.host.log_boundary()
        _, process = ctx.launch()
        background = ctx.connection_failure(background_start, process["pid"], "后台")
        ctx.bridge.call("absent", text=ERROR_TEXT, window=ALERT_WINDOW, duration=20)
        manual_start = ctx.host.log_boundary()
        ctx.bridge.call("menu", choose=CHECK_ITEM)
        ctx.bridge.call("wait", text=ERROR_TEXT)
        ctx.screenshot("update-service-unreachable")
        ctx.bridge.call("click", text=ERROR_TEXT, button=ERROR_BUTTON)
        ctx.bridge.call("absent", text=ERROR_TEXT)
        manual = ctx.connection_failure(manual_start, process["pid"], "手动")
        ctx.expect_unchanged(before, "更新服务不可达")
    finally:
        ctx.feed.start()
    ctx.record("更新服务不可达：后台不打扰，手动检查显示错误，旧版不变", PID=process["pid"],
               后台连接失败=background["time"], 手动连接失败=manual["time"], 静默观察秒数=20)

    # A reply later than three seconds is no longer near launch, so Sparkle
    # leaves the reminder to the menu.
    ctx.feed.delay = 5
    start, process = ctx.relaunch_due()
    wait_for(lambda: ctx.count(start)[0], OBSERVE_SECONDS, "没有发生定时检查", clock=ctx.clock)
    wait_for(lambda: PENDING_ITEM in ctx.bridge.call("menu"), 40, "菜单项没有变为「有可用更新…」", interval=3, clock=ctx.clock)
    ctx.menu_screenshot("menu-update-available")
    ctx.bridge.call("menu", choose=PENDING_ITEM)
    ctx.bridge.call("wait", window=ALERT_WINDOW)
    titles = ctx.menu_screenshot("menu-check-for-updates")
    check(CHECK_ITEM in titles and PENDING_ITEM not in titles, f"看到更新窗口后菜单项没有复原：{titles}")
    check(ctx.count(start)[1] == 0, "尚未选择安装就请求了 ZIP")
    ctx.record("后台发现更新：菜单项变化并在看到窗口后复原")

    # Normal replacement and relaunch.
    ctx.feed.delay = 0
    installing = ctx.clock.time()
    ctx.bridge.call("click", window=ALERT_WINDOW, button=INSTALL_BUTTON)
    ctx.ready_to_relaunch()
    ctx.screenshot("ready-to-relaunch")
    widget_boundary = widget_diagnostic_boundary(ctx.host)
    ctx.install_and_relaunch(process["pid"])
    relaunched = ctx.wait_relaunched(process["pid"])
    after = ctx.wait_replaced(before, "正常替换")
    check(ctx.count(installing)[1] == 1, "正常替换应恰好请求一次 ZIP")
    expect_widget_registration(ctx, relaunched["pid"], "正常替换并重启后", widget_boundary)
    ctx.record("正常替换与重启", 替换前=before["version"], 替换后=after["version"], 旧进程已退出=True,
               新进程=relaunched["pid"] != process["pid"], ZIP=1)

    # Automatic download, installed when the user quits.
    before = ctx.begin(checks=False)
    ctx.host.make_check_recent()
    ctx.launch()
    ctx.bridge.call("menu", choose="Settings…")
    ctx.bridge.call("toggle", window=SETTINGS_PANE, label=CHECK_TOGGLE, on=True)
    ctx.bridge.call("toggle", window=SETTINGS_PANE, label=DOWNLOAD_TOGGLE, on=True)
    ctx.screenshot("settings-app-updates")
    wait_for(lambda: ctx.host.preference("SUAutomaticallyUpdate") == "1", 10, "自动下载没有开启", clock=ctx.clock)
    start, _ = ctx.relaunch_due()
    wait_for(lambda: ctx.count(start)[1], UPDATE_TIMEOUT, "自动下载没有请求 ZIP", clock=ctx.clock)
    wait_for(lambda: any(Path(p["path"]).name == "Autoupdate" for p in ctx.host.updaters()),
             UPDATE_TIMEOUT, "安装器没有启动", clock=ctx.clock)
    ctx.clock.sleep(STAGE_SECONDS)
    ctx.expect_unchanged(before, "退出之前")
    observe_widget_registration(ctx, "退出安装替换前", "widget-registration-before-replacement.txt")
    ctx.quit()
    after = ctx.wait_replaced(before, "退出时安装")
    ctx.clock.sleep(15)
    check(not ctx.host.app_processes(), "退出时安装不应主动重启 App")
    # Release App registers its own extension at launch. Absence before
    # launch is an observation, but a different registered path is a failure.
    registration = observe_widget_registration(ctx, "退出安装后、首次重启前", "widget-registration-before-first-launch.txt",
                                              require_installed_path=True)
    check_extension(ctx, "退出安装后、首次重启前")
    ctx.record("开启自动下载后的退出时安装", 替换前=before["version"], 替换后=after["version"], 自动重启=False,
               **{REGISTERED_BEFORE: registration})
    widget_boundary = widget_diagnostic_boundary(ctx.host)
    _, process = ctx.launch()
    expect_widget_registration(ctx, process["pid"], "退出安装后首次启动", widget_boundary,
                               artifact="widget-registration-after-first-launch.txt")


def is_new(registration):
    return bool(registration) and registration["version"] in (NEW_VERSION, NEW_BUILD)


def observe_widget_registration(ctx, step, artifact, *, require_installed_path=False):
    try:
        snapshot = ctx.host.widget_registration_text(artifact)
        paths = widget_registration_paths(snapshot)
    except (Failure, ProbeError, OSError) as error:
        ctx.record(f"{step}：扩展登记观察", 原文=artifact, 错误=str(error))
        if require_installed_path:
            raise Failure(f"{step}：未取得可核实的 Widget 登记查询：{error}") from error
        return "查询失败"
    ctx.record(f"{step}：扩展登记观察", 原文=artifact, 路径=paths)
    if require_installed_path:
        expected = str(ctx.host.installed / "Contents/PlugIns/AgentDeckWidget.appex")
        other = [path for path in paths if path != expected]
        check(not other, f"{step}：Widget 已登记到其它路径：{other}")
    registration = parse_registration(snapshot)
    return registration["version"] if registration else "无登记" if not paths else "登记版本未唯一取得"


def wait_widget_registration(ctx, message, artifact=None):
    """Allow the registry to settle, retaining the final observation for diagnostics."""
    last = None

    def registered():
        nonlocal last
        try:
            registration = last = ctx.host.widget_registration(artifact)
        except Failure as error:
            last = str(error)
            return None
        return registration if is_new(registration) else None

    try:
        return wait_for(registered, REGISTRATION_SECONDS, message, clock=ctx.clock)
    except Failure as error:
        raise Failure(f"{error}，最后一次为 {last}") from None


def check_extension(ctx, step):
    """The extension on disk is the new candidate's, by code directory hash."""
    installed = ctx.host.extension_identity()
    expected = ctx.host.extension_identity(ctx.work / "candidates/new/AgentDeck.app")
    check(installed and installed["cdhash"] and installed == expected and installed["version"] == NEW_VERSION,
          f"{step}：磁盘上的扩展不是新版候选，期望 {expected}，实测 {installed}")
    return installed


def widget_diagnostic_boundary(host):
    try:
        return host.log_boundary()
    except Exception as error:
        return error


def expect_widget_registration(ctx, pid, step, boundary, artifact=None):
    installed = check_extension(ctx, step)
    registration = wait_widget_registration(ctx, f"{step}：系统登记的扩展不是新版", artifact)
    ctx.record(f"{step}：新版扩展已注册", 登记的版本=registration["version"],
               扩展代码摘要=installed["cdhash"], 新版进程=pid)
    record_widget_reload_diagnostic(ctx, pid, step, boundary)
    check(any(process["pid"] == pid for process in ctx.host.app_processes()),
          f"{step}：新版 App {pid} 没有保持运行")


def record_widget_reload_diagnostic(ctx, pid, step, boundary):
    """Keep raw reload observations without setting a scenario verdict."""
    evidence = ctx.work / "evidence"
    raw_path = evidence / f"widget-reload-{pid}.ndjson"
    label = f"{step}：{WIDGET_DIAGNOSTIC}"
    detail = {"分类": "not_completed", "新版进程": pid}
    observed = None
    try:
        if isinstance(boundary, Exception):
            raise boundary
        deadline = ctx.clock.monotonic() + 60
        while True:
            remaining = deadline - ctx.clock.monotonic()
            if remaining <= 0:
                break
            raw = ctx.host.widget_reload_log(boundary, pid, timeout=min(15, remaining))
            raw_path.write_text(raw, encoding="utf-8")
            detail["原始日志"] = raw_path.name
            observed = widget_reload_evidence(parse_log(raw, boundary), pid, BUNDLE_ID, WIDGET_ID)
            status, reason = widget_reload_verdict(observed)
            detail.update(分类=status, 原因=reason, 记录数={group: len(rows) for group, rows in observed.items()})
            if status == "positive":
                break
            ctx.clock.sleep(min(5, max(0, deadline - ctx.clock.monotonic())))
    except subprocess.TimeoutExpired as error:
        detail["末次查询错误"] = f"{type(error).__name__}: {error}"
    except Exception as error:
        detail.update(分类="not_completed", 错误=f"{type(error).__name__}: {error}")
    try:
        with (evidence / "widget-reload.log").open("a", encoding="utf-8") as stream:
            stream.write(f"# {label}，PID {pid}\n")
            stream.write(json.dumps(detail, ensure_ascii=False) + "\n")
            if observed is not None:
                for group, rows in observed.items():
                    for entry in rows:
                        stream.write(f"{group}: {entry['message']}\n")
    except OSError as error:
        detail["记录错误"] = str(error)
    ctx.record(label, **detail)


def reject(ctx):
    for variant, label, reason in (("bad-signature", "ZIP 的 EdDSA 签名无效", REJECTED_SIGNATURE),
                                   ("bad-code", "ZIP 签名有效但内部代码签名损坏", REJECTED_CODE)):
        before = ctx.begin(checks=False)
        ctx.feed.variant = variant
        boundary = ctx.host.log_boundary()
        start, _ = ctx.launch()
        ctx.start_install()
        # Reaching the relaunch button would mean validation accepted the ZIP.
        shown = ctx.bridge.call("wait", text=ERROR_TEXT, button=RELAUNCH_BUTTON, timeout=UPDATE_TIMEOUT)
        check(shown == "text", f"{label}：没有拒绝，出现了安装并重启")
        # The same window reports a broken download, so the stage comes from
        # the feed (the whole ZIP went out) and from the installer's own log.
        check(downloads(ctx.feed.since(start)), f"{label}：反例 ZIP 没有完整下载，拒绝结论不成立")
        said = ctx.sparkle_says(boundary, VALIDATION_FAILED, reason, process="Autoupdate")
        earlier = [line for line in said if any(text in line for text in EARLIER_STAGES)]
        check(not earlier, f"{label}：在下载或解包阶段就已失败：{earlier[:2]}")
        ctx.screenshot(f"rejected-{variant}")
        ctx.bridge.call("click", text=ERROR_TEXT, button=ERROR_BUTTON)
        ctx.bridge.call("absent", text=ERROR_TEXT)
        ctx.quit()
        ctx.clock.sleep(15)
        ctx.expect_unchanged(before, label)
        ctx.record(f"拒绝：{label}", 下载="完整", 拒绝阶段="解包后的签名校验", 依据=reason, 替换前=before["version"],
                   替换后=before["version"], 旧版代码签名="未变且有效")


def failure(ctx):
    before = ctx.begin(checks=False)
    boundary = ctx.host.log_boundary()
    _, process = ctx.launch()
    ctx.start_install()
    ctx.ready_to_relaunch()
    ctx.host.run("chflags", "uchg", ctx.host.installed)
    try:
        check(ctx.host.immutable(), "受控标志没有加上")
        ctx.install_and_relaunch(process["pid"])
        wait_for(lambda: not any(Path(p["path"]).name == "Autoupdate" for p in ctx.host.updaters()), UPDATE_TIMEOUT,
                 "安装器没有在失败后结束", clock=ctx.clock)
        ctx.expect_unchanged(before, "可控安装失败")
        # The final stage is where the bundle is exchanged. Both ways to do it
        # must have been tried on the flagged bundle and refused for the flag.
        said = ctx.sparkle_says(boundary, FINAL_STAGE_FAILED, SWAP_FAILED, f"{MOVE_FAILED} {ctx.host.installed}",
                                process="Autoupdate")
        check(any(NOT_PERMITTED.search(line) for line in said if SWAP_FAILED in line),
              "替换失败的原因不是受控标志（EPERM）")
        check(ctx.host.immutable(), "受控标志在失败之前已被去掉")
    finally:
        ctx.host.run("chflags", "nouchg", ctx.host.installed)
    ctx.record("可控安装失败：到达实际替换并被受控标志阻止，旧版留在原位", 注入="chflags uchg", 失败阶段=FINAL_STAGE_FAILED,
               失败原因="EPERM", 版本=before["version"])
    ctx.quit_if_running()
    _, process = ctx.launch()
    ctx.start_install()
    ctx.ready_to_relaunch()
    ctx.install_and_relaunch(process["pid"])
    ctx.wait_relaunched(process["pid"])
    after = ctx.wait_replaced(before, "失败后再次更新")
    ctx.record("旧版仍可用，再次更新成功", 替换前=before["version"], 替换后=after["version"])


def authorization(ctx):
    # Before any policy is changed: without interaction Sparkle must defer.
    ctx.record("新版候选包权限", 候选=ctx.host.bundle_access(ctx.work / "candidates/new/AgentDeck.app"))
    before = ctx.begin(checks=True, downloads=True, owner="root:wheel")
    check(before["owner"] == "0:0", "未验证授权延迟：旧版不属于 root")
    ctx.host.make_check_due()
    prompts = ctx.host.authorization_prompts()
    check(ctx.host.system_job() is None, "授权对照开始前已经存在系统域任务")
    start, process = ctx.launch()
    check(process["uid"] == os.getuid() != 0, "App 应以普通用户运行")

    def no_interaction():
        check(ctx.host.authorization_prompts() <= prompts, "不允许交互时弹出了授权窗口")
        check(ctx.host.system_job() is None, "不允许交互时提交了系统域安装")

    def downloaded_without_interaction():
        no_interaction()
        return downloads(ctx.feed.since(start))

    def quiet_for(seconds):
        deadline = ctx.clock.monotonic() + seconds

        def quiet():
            no_interaction()
            return ctx.clock.monotonic() >= deadline

        wait_for(quiet, seconds, "授权静默观察未完成", interval=1, clock=ctx.clock)

    wait_for(downloaded_without_interaction, UPDATE_TIMEOUT, "未验证授权延迟：ZIP 没有完整传输", clock=ctx.clock)
    quiet_for(STAGE_SECONDS)
    # Sparkle 2.11 SPUCoreBasedUpdateDriver.m:235-247 retains the downloaded
    # update only on AuthorizeLater. The immediate reminder must be in the
    # downloaded stage (ready title, but still Install Update, not Install and
    # Relaunch). Never start another check to produce this evidence.
    if PENDING_ITEM in ctx.bridge.call("menu"):
        ctx.bridge.call("menu", choose=PENDING_ITEM)
    try:
        ctx.bridge.call("wait", text="A new version of AgentDeck is ready to install!")
        ctx.bridge.call("wait", button="Install Update")
    except Failure as error:
        raise Failure(f"未验证授权延迟：没有观察到保留的已下载更新：{error}") from None
    check(ctx.count(start) == (1, 1), "未验证授权延迟：有多次检查或下载")
    ctx.bridge.call("absent", button=RELAUNCH_BUTTON)
    no_interaction()
    ctx.quit()
    quiet_for(20)
    ctx.expect_unchanged(before, "不允许弹框时")
    ctx.record("需要授权且不允许弹框：不安装", ZIP="完整", 延迟依据="同次下载后恢复到已下载、未安装的提示",
               系统域任务="未观察到", 授权窗口="未观察到新增 SecurityAgent", 安装前观察秒数=STAGE_SECONDS,
               退出后观察秒数=20, 版本=before["version"], 归属=before["owner"])

    stage = "改写授权策略"
    with AuthorizationRights(ctx.work / "authorization"):
        ctx.record("两个授权项已放行", 授权项=list(AUTHORIZATION_RIGHTS))
        before = ctx.begin(checks=False, owner="root:wheel")
        check(before["owner"] == "0:0" and ctx.host.system_job() is None, "授权安装前没有干净的 root 归属旧版")
        try:
            boundary = ctx.host.log_boundary()
            _, process = ctx.launch()
            check(process["uid"] == os.getuid() != 0, "App 应以普通用户运行")
            stage = "自定义授权项"
            ctx.start_install()
            # Submission happens before the ZIP is extracted, so watch the job
            # and the prompt together with the button.
            def observed():
                nonlocal stage
                check(ctx.host.authorization_prompts() <= prompts, "出现了授权弹框")
                log = [entry["message"] for entry in ctx.host.sparkle_log(boundary)]
                check(not any("Failed copying system domain rights" in line for line in log), "Sparkle 没有取得自定义授权项")
                if any("Submit error" in line for line in log):
                    stage = "系统域提交"
                    raise Failure("SMJobSubmit 被拒绝")
                job_pid = ctx.host.system_job()
                if job_pid is not None:
                    stage = "系统域提交"
                return next((p for p in ctx.host.updaters() if p["pid"] == job_pid and p["uid"] == 0
                             and Path(p["path"]).name == "Autoupdate"), None)
            installer = wait_for(observed, UPDATE_TIMEOUT, "没有观察到以 root 运行的系统域安装器", interval=1, clock=ctx.clock)
            ctx.record("观察到系统域任务与 root 安装器是同一进程", 任务=UPDATER_LABEL, PID=installer["pid"], 路径=installer["path"])
            stage = "安装与替换"
            ctx.ready_to_relaunch()
            ctx.install_and_relaunch(process["pid"])
            try:
                relaunched = ctx.wait_relaunched(process["pid"])
                after = ctx.wait_replaced(before, "授权后替换")
            finally:
                ctx.record("尝试替换后的安装包权限与签名", 安装包=ctx.host.bundle_access(ctx.host.installed),
                           身份=ctx.host.identity(), 签名验证=ctx.host.signature_report())
            check(after["owner"] == "0:0", f"替换后归属不是 root：{after['owner']}")
            check(relaunched["uid"] == os.getuid(), "新版不是以普通用户运行")
        except Failure as error:
            raise Failure(f"授权后替换失败，阶段「{stage}」：{error}") from None
        ctx.record("已授权：系统域安装完成并替换", 系统域任务=UPDATER_LABEL, 安装器用户="root", 替换前=before["version"],
                   替换后=after["version"], 归属=after["owner"], 代码签名="有效")
        ctx.quit_if_running()
    ctx.record("两个授权项已恢复")


def schema(ctx):
    """A simulated bump: the database claims a version the old CLI is too old for.

    Only the CLI runs here, never the App, and there is no capture. That the
    runner can attribute traffic is known from prove_capture at the start of the
    run; about this scenario's own traffic nothing is claimed.
    """
    helper = ctx.work / "candidates/old/AgentDeck.app/Contents/Helpers/agentdeck"
    root = ctx.work / "schema"
    shutil.rmtree(root, ignore_errors=True)
    source, restored, archive = root / "state", root / "restored", root / "pre-upgrade.adb"
    root.mkdir(mode=0o700)
    database = "agentdeck.sqlite3"

    def cli(state, *arguments, **options):
        return ctx.host.run(helper, "--state-dir", state, "--format", "json", *arguments, **options)

    def recorded(state):
        """The synthetic provider alone: the built-in entries exist in any state."""
        listed = json.loads(cli(state, "provider", "list").stdout)["data"]
        return [entry["definition"] for entry in listed if entry["definition"]["name"] == SCHEMA_RECORD]

    # A disposable phrase for a disposable archive of synthetic state.
    phrase = "acceptance-only\n"
    cli(source, "state", "migrate")
    cli(source, "provider", "add", SCHEMA_RECORD, "--endpoint", "https://acceptance.invalid", "--clients", "claude",
        input="acceptance-placeholder\n")
    written = recorded(source)
    check(len(written) == 1 and written[0].get("credential_count") == 1, "备份前没有写入合成记录")
    cli(source, "backup", "create", archive, input=phrase)
    supported = int(ctx.host.run("sqlite3", source / database, "SELECT version FROM schema_metadata").stdout)
    ctx.host.run("sqlite3", source / database, f"UPDATE schema_metadata SET version = {supported + 1}")
    refused = cli(source, "provider", "list", check_status=False)
    code = json_error_code(refused)
    check(refused.returncode != 0 and code == "schema_ahead", f"核心 schema 高于旧版支持值时错误码为 {code}，不是 schema_ahead")
    cli(restored, "backup", "restore", archive, input=phrase)
    again = recorded(restored)
    check(again == written, f"恢复后的合成记录与备份前不一致：{written} → {again}")
    ctx.record("模拟提升核心 schema：旧版拒绝，按手册备份恢复到空目录后可读", 性质="模拟提升，不证明数据可降级",
               旧版支持=supported, 模拟值=supported + 1, 错误码=code, 恢复的合成记录=SCHEMA_RECORD)
    ctx.record("取证范围", App="不启动", 进程级抓包="无", 依赖="本次运行开头的全局抓包对照", 出站结论="不作结论")


def a7_missing(root=ROOT):
    """GT4-impl, read from the candidate. T4 delivers both; T6 implements neither."""
    missing = []
    app = (root / "apps/macos/AgentDeckApp/AgentDeckApp.swift").read_text(encoding="utf-8")
    if "applicationShouldTerminate" not in app:
        missing.append("H1 统一退出路径（applicationShouldTerminate）")
    if not (root / "scripts/test-resident.sh").is_file():
        missing.append("T4 交接模拟（scripts/test-resident.sh handoff）")
    return missing


# UNFINISHED until helper-resident-service is implemented. Its read-only child is
# started on demand and may be rebuilt, so A7 still needs, from that code:
#   1. a step in a7() after ctx.launch() that makes the App start the child;
#   2. Host.service_processes() to return that child alone, not every descendant;
#   3. Host.lock_owners() to prove the lock and its mode, not just an open file.
# Whoever delivers one removes it here. While any is left a7 is 未执行, even
# when GT4-impl holds, and never a pass.
A7_UNFINISHED = ("主动触发只读服务启动", "识别目标只读服务", "证明 ownership.lock 的持锁模式")


def a7_blocked():
    """Why A7 cannot be judged, or None."""
    if missing := a7_missing():
        return "GT4-impl 未成立，候选缺少：" + "、".join(missing)
    if A7_UNFINISHED:
        return "联合前提已成立，但验收脚本尚未完成：" + "、".join(A7_UNFINISHED)
    return None


def classify_cli(returncode, output, missing_path):
    """The H4 outcome of one CLI call, or None when H4 does not allow it."""
    if missing_path:
        return "path_missing"
    if returncode == 0:
        return "ok"
    if "state_ownership_refused" in output and re.search(r"executable_unresolved|receipt_missing", output):
        return "ownership_refused_during_window"
    return None


class Handoff:
    """Orders what happens while the App is replaced, from its own samples.

    `fast` samples the old host, its children, and the bundle often enough to
    see both states in between: children gone while the host lives, and host
    gone while the bundle is unchanged. `slow` lists processes and lock owners.
    An order that no sample saw stays None and is never a zero.
    """

    def __init__(self, probes, pid, inode, clock=time):
        self.probes, self.pid, self.inode, self.clock = probes, pid, inode, clock
        self.children, self.ended = set(), {}
        self.drained = self.exited = self.changed = self.replaced = self.relaunched = self.fresh = None
        self.intact = self.fresh_started = None
        self.between = self.early = self.held_before = self.held_after = self.held_together = False
        self.orphans, self.together = set(), 0

    def fast(self):
        alive = self.probes.alive(self.pid)
        for child in list(self.children - set(self.ended)):
            if not self.probes.alive(child):
                self.ended[child] = self.clock.time()
        # The host is asked again after its children: only an answer that comes
        # later than their end proves that they ended first.
        if self.children - set(self.ended):
            self.drained = None
        elif self.children and self.drained is None and self.probes.alive(self.pid):
            self.drained = self.clock.time()
        # Before and after the read: the bounds of the exchange stay outside it.
        asked, inode, now = self.clock.time(), self.probes.bundle_inode(), self.clock.time()
        if not alive and self.exited is None:
            self.exited = now
        if inode == self.inode:
            self.intact = asked
            self.between = self.between or self.exited is not None
            return
        self.changed = self.changed or now
        if inode is not None:
            self.replaced = self.replaced or now
        # Asked again after the bundle was read, so an exit in between is not
        # mistaken for an early replacement.
        if self.exited is None and self.probes.alive(self.pid):
            self.early = True

    def slow(self):
        hosts = {p["pid"] for p in self.probes.app_processes()}
        self.together = max(self.together, len(hosts))
        if self.pid in hosts and self.exited is None:
            self.children |= self.probes.service_processes(self.pid)
        fresh = hosts - {self.pid}
        if fresh and self.relaunched is None:
            self.fresh, self.relaunched = next(iter(fresh)), self.clock.time()
            self.fresh_started = self.probes.started(self.fresh)
        if self.exited is not None:
            self.orphans |= self.probes.orphans()
        holders = self.probes.lock_owners()
        old, new = self.pid in holders, self.fresh in holders
        self.held_before = self.held_before or old and self.exited is None
        self.held_after = self.held_after or new
        self.held_together = self.held_together or old and new

    def verdict(self):
        check(self.held_before, "交接前没有观察到旧宿主持有 ownership.lock，写入所有权无从归因")
        check(self.children, "没有观察到旧宿主的只读子进程，不能证明排空")
        check(not self.early, "宿主退出之前 bundle 已被更换")
        check(self.exited is not None, "没有观察到旧宿主退出")
        check(self.changed is not None and self.replaced is not None, "没有观察到 bundle 更换的时点")
        check(self.between, "没有观察到「宿主已退出、bundle 尚未更换」的状态，先后次序不成立")
        left = {child for child in self.children if self.ended.get(child, float("inf")) > self.exited} | self.orphans
        check(not left, f"宿主退出后仍有旧版子进程：{sorted(left)}")
        check(self.drained is not None, "没有观察到「子进程已全部退出、宿主仍在」的状态，排空次序不成立")
        check(self.relaunched is not None and self.relaunched >= self.replaced, "没有观察到新版在更换之后启动")
        check(self.together <= 1 and not self.held_together, "同时出现两个 App 宿主或写入所有者")
        check(self.held_after, "没有观察到新宿主取得 ownership.lock")
        return {"最后一个子进程先于宿主退出秒": round(self.exited - max(self.ended.values()), 3),
                "退出到更换秒": round(self.changed - self.exited, 3), "路径更换窗口秒": round(self.replaced - self.intact, 3),
                "更换到新宿主秒": round(self.relaunched - self.replaced, 3),
                "旧版子进程": len(self.children), "残留子进程": 0, "同时存在的宿主": self.together,
                "写入所有权": "旧宿主持有 → 旧宿主退出 → 新宿主持有"}


def judge_calls(calls, handoff):
    """Every call must succeed, except those H4 explains.

    H4 knows a missing path and a refusal that follows from one. The path can
    only have been missing between the last sample with the old bundle and the
    first with the new one, so only a call that overlaps that moment may report
    it. The time from the host's exit to that moment excuses nothing.
    """
    outcomes = {}
    for call in calls:
        exchange = call["end"] >= handoff.intact and call["begin"] <= handoff.replaced
        check(call["outcome"], f"CLI 返回了 H4 之外的结果：{call['detail']}")
        check(call["outcome"] == "ok" or exchange, f"CLI 在路径更换之外返回了 {call['outcome']}：{call['detail']}")
        name = f"{'更换时' if exchange else '其余时间'} {call['outcome']}"
        outcomes[name] = outcomes.get(name, 0) + 1
    check(any(c["end"] >= handoff.exited and c["begin"] <= handoff.replaced for c in calls), "宿主退出到新版出现之间没有 CLI 调用")
    check(any(c["outcome"] == "ok" and c["end"] < handoff.exited for c in calls), "交接之前没有成功的 CLI 调用")
    check(any(c["outcome"] == "ok" and c["begin"] > handoff.replaced for c in calls), "交接之后没有成功的 CLI 调用")
    return outcomes


def a7(ctx):
    if blocked := a7_blocked():
        raise NotExecuted(blocked)
    # N5: the handoff simulation covers the window this scenario cannot hit.
    simulated = ctx.host.run("bash", ROOT / "scripts/test-resident.sh", "handoff", check_status=False)
    check(simulated.returncode == 0, "T4 交接模拟未通过")
    before = ctx.begin(checks=False)
    helper = ctx.host.installed / "Contents/Helpers/agentdeck"
    ctx.host.run(helper, "--format", "json", "install", "register", "--channel", "homebrew_cask", "--executable", helper)
    _, process = ctx.launch()
    ctx.start_install()
    ctx.ready_to_relaunch()

    handoff, calls, errors, stop = Handoff(ctx.host, process["pid"], before["inode"], ctx.clock), [], [], threading.Event()

    def call_cli():
        for arguments in (("version",), ("provider", "list")):
            begin = ctx.clock.time()
            try:
                result = subprocess.run([str(helper), "--format", "json", *arguments], capture_output=True, text=True, timeout=60)
                detail = (result.stdout + result.stderr)[-300:]
                outcome = classify_cli(result.returncode, result.stdout + result.stderr, False)
            except FileNotFoundError:
                outcome, detail = classify_cli(None, "", True), ""
            except subprocess.TimeoutExpired:
                outcome, detail = None, "60 秒没有返回"
            calls.append({"begin": begin, "end": ctx.clock.time(), "outcome": outcome, "detail": f"{' '.join(arguments)}：{detail}"})

    def repeat(action, pause):
        # A sampler that dies must not leave a quiet, incomplete record.
        try:
            while not stop.is_set():
                action()
                stop.wait(pause)
        except Exception as error:
            errors.append(f"{type(error).__name__}: {error}")

    observers = [threading.Thread(target=repeat, args=each, daemon=True)
                 for each in ((handoff.fast, 0.002), (handoff.slow, 0.05), (call_cli, 0))]
    for observer in observers:
        observer.start()
    try:
        # The record starts before the restart is asked for.
        wait_for(lambda: errors or handoff.held_before and handoff.children and calls, 60,
                 "触发重启前没有同时观察到旧宿主的所有权、子进程与 CLI 调用", clock=ctx.clock)
        ctx.bridge.call("click", window=STATUS_WINDOW, button=RELAUNCH_BUTTON)
        wait_for(lambda: errors or handoff.held_after, UPDATE_TIMEOUT, "没有观察到新宿主取得 ownership.lock", clock=ctx.clock)
        ctx.clock.sleep(10)
    finally:
        stop.set()
        for observer in observers:
            observer.join(70)
    check(not errors, f"交接观测中断：{errors[:2]}")
    after = ctx.wait_replaced(before, "联合验收")
    measured = handoff.verdict()
    # Bind cleanup and packet attribution to the same post-exchange host
    # observed taking ownership, even if another instance appears at that path.
    ctx.wait_relaunched(process["pid"], expected=(handoff.fresh, handoff.fresh_started))
    outcomes = judge_calls(calls, handoff)
    ctx.record("Sparkle 退出走 H1，排空并退出后才更换 bundle", **measured, CLI结果=outcomes, 替换后=after["version"],
               交接模拟="通过", 命中路径缺失窗口=any("path_missing" in name for name in outcomes))


RUNNERS = {"privacy": privacy, "flow": flow, "reject": reject, "failure": failure,
           "authorization": authorization, "schema": schema, "a7": a7}
TITLES = {"privacy": "隐私与默认值", "flow": "标准流程", "reject": "校验拒绝", "failure": "可控安装失败与恢复",
          "authorization": "需要授权", "schema": "数据兼容", "a7": "A7 联合验收"}


# --- Running and reporting -----------------------------------------------------------

def private_values():
    return {"用户名": os.environ.get("USER", ""), "主目录": str(Path.home()), "主机名": socket.gethostname().split(".")[0]}


def run_scenario(name, ctx, scenario=None, *, sampler=None):
    """Runs one scenario and always returns a result, never a bare exception."""
    result = {"scenario": name, "status": "passed", "reason": None}
    sampler = sampler or ctx.start_process_sampler(capture_proxies=ctx.capture is not None)
    try:
        (scenario or RUNNERS[name])(ctx)
        if ctx.capture is not None:
            # The record runs until the App has quit, not until the last step.
            ctx.quit_if_running()
            packets, requests = ctx.capture.finish(), ctx.feed.since(ctx.started)
            system_proxies = ctx.finish_proxy_paths(sampler)
            since = min([p["start"] for p in ctx.processes], default=ctx.started)
            ctx.proxied = proxy_packet_evidence(ctx.work, name, packets, since, system_proxies, ctx.pids,
                                               attribution_proven=ctx.proxy_attribution_proven)
            check(requests, "本场景没有观察到 App 的请求，抓包缺少正向对照，零出站结论不成立")
            missed = unattributed_requests(packets, requests, ctx.processes)
            check(not missed, f"抓包没有把 {len(missed)} 个回环请求归到 App，零出站结论不成立")
            ownerless = ownerless_flows(packets, ctx.pids)
            check(not ownerless, f"有新连接无法排除来自 App：{ownerless[:5]}")
            outside = outside_targets(packets, ctx.pids)
            check(not outside, f"App 或其子进程连接了非回环目标：{outside}")
            undecided = [entry for entry in ctx.proxied if entry["verdict"] == "归属未决"]
            check(not undecided, "系统代理报文归属未决：" + "；".join(
                f"{entry['process']} → {entry['target']}（{entry['basis']}，{entry['count']} 条）" for entry in undecided[:5]))
            aside = sum(entry["count"] for entry in ctx.proxied if entry["verdict"].startswith("系统自身流量"))
            manual = sum(entry["count"] for entry in ctx.proxied if entry["verdict"] == "系统自身流量（须人工判读）")
            ctx.record("进程级出站记录", 正向对照=f"{len(requests)} 个回环请求全部归到 App", 非回环目标=0, 记录包数=len(packets),
                       结论不含=f"{aside} 条系统自身流量，见「系统代理报文」", 其中须人工判读=f"{manual} 条")
        violations = request_violations(ctx.feed.since(ctx.started), ctx.archive, private_values())
        check(not violations, "请求超出允许范围：" + "；".join(sorted(set(violations))[:5]))
    except NotExecuted as reason:
        result.update(status="not_executed", reason=str(reason))
    except Failure as reason:
        result.update(status="failed", reason=str(reason))
    except Exception as error:  # An unexpected error is a failure, not a crash that loses the record.
        result.update(status="failed", reason=f"{type(error).__name__}: {error}")
    finally:
        ctx.sampler_stop.set()
        sampler.join(5)
    result["steps"], result["proxied"] = ctx.steps, ctx.proxied
    return result


def exit_status(results, selected):
    """An unmet precondition fails a run only when that scenario was asked for."""
    if not results or any(r["status"] == "failed" for r in results):
        return 1
    if selected and any(r["status"] == "not_executed" for r in results):
        return 1
    return 0 if any(r["status"] == "passed" for r in results) else 1


def describe(value):
    if isinstance(value, bool):
        return "是" if value else "否"
    if isinstance(value, dict):
        return "，".join(f"{key} {item}" for key, item in value.items())
    if isinstance(value, list):
        return "、".join(map(str, value))
    return str(value)


def cell(text):
    return str(text).replace("|", "\\|").replace("\n", " ")


def render_results(results):
    words = {"passed": "通过", "failed": "未通过", "not_executed": "未执行"}
    lines = ["| 场景 | 结论 | 原因 |", "| --- | --- | --- |"]
    lines += [f"| `{r['scenario']}` {TITLES[r['scenario']]} | {words[r['status']]} | {cell(r['reason'] or '—')} |" for r in results]
    for result in results:
        if result["steps"]:
            lines += ["", f"### `{result['scenario']}`", "", "| 操作 | 实测值 |", "| --- | --- |"]
            lines += [f"| {cell(s['step'])} | {cell('；'.join(f'{k}：{describe(v)}' for k, v in s['measured'].items()) or '符合')} |"
                      for s in result["steps"]]
    return "\n".join(lines)


def render_proxied(results):
    rows = []
    for result in results:
        for entry in sorted(result.get("proxied") or (), key=lambda item: item["time"]):
            stamp = datetime.fromtimestamp(entry["time"], timezone.utc).strftime("%Y-%m-%d %H:%M:%S.%f")[:-3]
            fields = (f"`{result['scenario']}`", entry["verdict"], entry["process"], stamp, entry["target"],
                      entry["queries"] or "—", entry["count"], entry["pid"] or "—", entry["path"] or "—",
                      entry["eproc"] or "无", entry["basis"])
            rows.append("| " + " | ".join(cell(value) for value in fields) + " |")
    if not rows:
        return "本次未取得"
    columns = ("场景", "处理", "进程", "首次时间（UTC）", "目标", "查询名", "条数", "PID", "路径", "eproc", "依据")
    header = ["| " + " | ".join(columns) + " |", "| " + " | ".join("---" for _ in columns) + " |"]
    return "\n".join(header + rows)


def fill_template(template, values):
    """Replaces every {{name}}. A name without a value stays visible as 待填写."""
    return re.sub(r"\{\{([a-z0-9_]+)\}\}", lambda match: str(values.get(match[1]) or "**待填写**"), template)


def summary_values(work, results, environment):
    build = json.loads((work / "build.json").read_text(encoding="utf-8"))
    observed = [step["measured"][REGISTERED_BEFORE] for result in results for step in result["steps"]
                if REGISTERED_BEFORE in step["measured"]]
    values = {
        "proxy_control": rendered_proxy_control(work),
        "registered_before": observed[-1] if observed else "本次未取得",
        "event": environment.get("GITHUB_EVENT_NAME"), "run_id": environment.get("GITHUB_RUN_ID"),
        "run_attempt": environment.get("GITHUB_RUN_ATTEMPT"),
        "run_date": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M UTC"),
        "run_ref": environment.get("GITHUB_REF"), "run_sha": environment.get("GITHUB_SHA"),
        "workflow_ref": environment.get("GITHUB_WORKFLOW_REF"),
        "workflow_sha": environment.get("RUN_WORKFLOW_SHA") or environment.get("GITHUB_WORKFLOW_SHA"),
        "target_sha": environment.get("TARGET_SHA"), "checked_out": build["commit"],
        "branches": environment.get("CANDIDATE_BRANCHES"), "pulls": environment.get("CANDIDATE_PULLS"),
        "macos": f"{platform.mac_ver()[0]}（{platform.machine()}）",
        "image": f"{environment.get('ImageOS', '')} {environment.get('ImageVersion', '')}".strip(),
        "results": render_results(results), "proxied": render_proxied(results),
    }
    values.update({key: build[key] for key in build if key != "commit"})
    return values


def free_port():
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


def resolver_control_query(packet, control):
    """Select possible outgoing queries before judging their pktap metadata."""
    return (packet["direction"] != "in" and packet["target"][1] == 53
            and control["start"] <= packet["time"] <= control["end"]
            and control["name"] in [name.rstrip(",").rstrip(".").lower() for name in packet["queries"]])


def resolver_control_matches(packet, control, history):
    """The actual system resolver named the known foreground client's PID."""
    return (packet["proxy_sender"] == RESOLVER and packet["direction"] == "out"
            and packet["effective_count"] == 1 and len(packet["effective_owners"]) == 1
            and packet["effective_owners"][0][1] == control["pid"]
            and system_proxy_path(packet, history) is not None)


def record_resolver_control_queries(work, queries, control, history):
    private = private_values()
    attributed = 0
    with (work / "evidence/resolver-control-queries.jsonl").open("w", encoding="utf-8") as output:
        for packet in queries:
            matches = resolver_control_matches(packet, control, history)
            attributed += matches
            row = {"raw": safe_proxy_text(packet["raw_line"], private), "direction": packet["direction"],
                   "sender": packet["proxy_sender"], "pid": packet["proxy_pid"], "path": system_proxy_path(packet, history),
                   "effective_pids": [pid for _, pid in packet["effective_owners"]],
                   "eproc_shape": eproc_shape(packet), "attributed": matches}
            output.write(json.dumps(row, ensure_ascii=False) + "\n")
    return attributed


def prove_proxy_attribution(work, host, *, capture_factory=Capture, popen=subprocess.Popen, clock=time):
    """Both run modes use the same foreground control without an idle wait."""
    work = Path(work)
    ctx = Context(work, None, None, host, clock=clock)
    sampler = None
    control = {"name": f"ad-resolver-{uuid4().hex[:16]}.example.com"}
    outcome = {"status": "not_completed", "control": control, "proxied": []}
    try:
        check(not host.app_processes(), "归属对照要求没有已启动的 App")
        sampler = ctx.start_process_sampler(capture_proxies=True)
        with capture_factory(work / "proxy-control.pcapng", timeout=4) as capture:
            control["start"] = clock.time()
            with popen([str(work / "resolver-control"), control["name"]],
                       stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True) as client:
                control["pid"] = client.pid
                try:
                    _, stderr = client.communicate(timeout=10)
                except BaseException:
                    if client.poll() is None:
                        client.kill()
                        client.wait(timeout=5)
                    raise
            control["end"] = clock.time()
            check(client.returncode == 0, f"前台 DNS 对照助手失败：{stderr.strip()}")
            packets = capture.finish()
        history = ctx.finish_proxy_paths(sampler)
        queries = [packet for packet in packets if resolver_control_query(packet, control)]
        attributed = record_resolver_control_queries(work, queries, control, history)
        demonstrated = bool(queries) and attributed == len(queries)
        outcome.update(query_count=len(queries), attributed_query_count=attributed)
        outcome["proxied"] = proxy_packet_evidence(work, "resolver-control", packets, 0, history, attribution_proven=demonstrated)
        check(demonstrated, f"未观察到完整的 mDNSResponder 查询归属（{attributed}/{len(queries)} 条指向对照 PID）")
        outcome["status"] = "passed"
    except (Failure, OSError, subprocess.SubprocessError) as error:
        outcome["reason"] = str(error)
    finally:
        ctx.sampler_stop.set()
        if sampler is not None:
            sampler.join(5)
        (work / "evidence/proxy-control.json").write_text(json.dumps(outcome, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    check(outcome["status"] == "passed", outcome.get("reason", "归属对照未完成"))
    return outcome


def rendered_proxy_control(work):
    saved = work / "evidence/proxy-control.json"
    if not saved.is_file():
        return "本次未取得"
    outcome = json.loads(saved.read_text(encoding="utf-8"))
    control = outcome["control"]
    state = "通过" if outcome["status"] == "passed" else f"未完成：{outcome.get('reason', '—')}"
    return (f"{state}。前台 URLSession 对照 PID：{control.get('pid', '—')}。"
            f"匹配查询归属：{outcome.get('attributed_query_count', '—')}/{outcome.get('query_count', '—')} 条。\n\n"
            + render_proxied([{"scenario": "proxy-control", "proxied": outcome["proxied"]}]))


def classified_background_session(packet, history, app_pids):
    if packet["proxy_sender"] != BACKGROUND_SESSION_PROXY or not leaves(packet):
        return False
    _, verdict, _ = proxy_observation(packet, 0, history, app_pids, attribution_proven=True)
    return verdict in ("系统自身流量", "系统自身流量（须人工判读）", "已标注其他发起者")


def proxy_counts(rows):
    counts = Counter()
    for row in rows:
        counts[row["process"], row["eproc_shape"], row["verdict"]] += row["count"]
    for process in PROXY_NAMES - {process for process, _, _ in counts}:
        counts[process, "—", "—"] = 0
    return [{"process": process, "eproc_shape": shape, "verdict": verdict, "count": count}
            for (process, shape, verdict), count in sorted(counts.items())]


def observe_idle_proxies(work, host, *, capture_factory=Capture, clock=time):
    """After the common control passed, look for classified nsurlsessiond traffic."""
    ctx = Context(work, None, None, host, clock=clock)
    sampler = None
    outcome = {"status": "not_completed", "observation": "未完成", "idle_seconds": 0, "proxied": []}
    try:
        check(not host.app_processes(), "演练静置要求没有已启动的 App")
        sampler = ctx.start_process_sampler(capture_proxies=True)
        with capture_factory(work / "proxy-idle.pcapng", timeout=4) as capture:
            start = clock.monotonic()
            deadline = start + PROXY_IDLE_LIMIT
            cutoff = clock.time() + PROXY_IDLE_LIMIT
            while clock.monotonic() < deadline:
                check(capture.process.poll() is None, "静置抓包提前退出")
                packets = capture.packets()
                history = ctx.proxy_path_history()
                if any(packet["time"] <= cutoff and classified_background_session(packet, history, ctx.pids)
                       for packet in packets):
                    break
                clock.sleep(max(0, min(5, deadline - clock.monotonic())))
            outcome["idle_seconds"] = round(min(PROXY_IDLE_LIMIT, clock.monotonic() - start), 2)
            packets = capture.finish()
        history = ctx.finish_proxy_paths(sampler)
        outcome["proxied"] = proxy_packet_evidence(work, "proxy-idle", packets, 0, history, ctx.pids, attribution_proven=True)
        observed = any(packet["time"] <= cutoff and classified_background_session(packet, history, ctx.pids)
                       for packet in packets)
        outcome["observation"] = "已观察到" if observed else "未观察到"
        check(not any(row["verdict"] in ("归属未决", "App 出站") for row in outcome["proxied"]),
              "演练静置观察到归属未决或属于 App 的代理报文")
        outcome["status"] = "passed"
    except (Failure, OSError, subprocess.SubprocessError) as error:
        outcome["reason"] = str(error)
    finally:
        ctx.sampler_stop.set()
        if sampler is not None:
            sampler.join(5)
        outcome["counts"] = proxy_counts(outcome["proxied"])
        (work / "evidence/proxy-idle.json").write_text(json.dumps(outcome, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    check(outcome["status"] == "passed", outcome.get("reason", "静置取证未完成"))
    return outcome


def rendered_idle_proxies(work):
    saved = work / "evidence/proxy-idle.json"
    if not saved.is_file():
        return "本次未取得"
    outcome = json.loads(saved.read_text(encoding="utf-8"))
    totals = Counter()
    for row in outcome["counts"]:
        totals[row["process"]] += row["count"]
    counts = "、".join(f"{process} {count} 条" for process, count in sorted(totals.items()))
    lines = [f"静置 {outcome['idle_seconds']} 秒。nsurlsessiond 已归类报文：{outcome['observation']}。",
             "", f"代理出站条数：{counts}。", "",
             "| 进程 | eproc 形态 | 归类结果 | 条数 |", "| --- | --- | --- | --- |"]
    lines.extend(f"| {row['process']} | {row['eproc_shape']} | {row['verdict']} | {row['count']} |" for row in outcome["counts"])
    lines += ["", render_proxied([{"scenario": "proxy-idle", "proxied": outcome["proxied"]}])]
    return "\n".join(lines)


def command_run(options):
    work = Path(options.work_dir).resolve()
    evidence = work / "evidence"
    evidence.mkdir(exist_ok=True)
    selected = [options.scenario] if options.scenario else list(SCENARIOS)
    build = json.loads((work / "build.json").read_text(encoding="utf-8"))
    host, results = Host(work), []
    feed = Feed(work / "feed", int(build["port"]))
    feed.start()
    try:
        try:
            prove_capture(work, feed)
            if any(name not in ("schema", "a7") or (name == "a7" and not a7_blocked()) for name in selected):
                prove_proxy_attribution(work, host)
                host.proxy_attribution_proven = True
        except Failure as error:
            # Without attribution no zero-request conclusion is possible, so no
            # scenario starts.
            results += [{"scenario": name, "status": "not_executed", "reason": f"取证前提不成立：{error}", "steps": []}
                        for name in selected]
        for name in selected[len(results):]:
            print(f"scenario {name}", flush=True)
            try:
                results.append(run_with_ui(name, work, feed, host))
            except Interrupted as error:
                results.append({"scenario": name, "status": "failed", "reason": f"运行被中断：{error}", "steps": []})
                raise
            except Exception as error:
                # It started, so a capture or UI session that broke is a failure.
                reason = str(error) if isinstance(error, Failure) else f"{type(error).__name__}: {error}"
                results.append({"scenario": name, "status": "failed", "reason": f"取证中断：{reason}", "steps": []})
            print(f"  {results[-1]['status']}: {results[-1]['reason'] or ''}", flush=True)
    finally:
        feed.stop()
        (evidence / "requests.json").write_text(json.dumps(feed.requests, indent=1), encoding="utf-8")
        (evidence / "results.json").write_text(json.dumps(results, ensure_ascii=False, indent=1), encoding="utf-8")
        template = (ROOT / "scripts/sparkle-update-acceptance-record.md").read_text(encoding="utf-8")
        (evidence / "summary.md").write_text(
            fill_template(template, summary_values(work, results, os.environ)), encoding="utf-8")
    return exit_status(results, options.scenario)


def control_request(arguments, popen=subprocess.Popen):
    """One curl that must succeed. Returns its process and the peer it used."""
    start = time.time()
    curl = popen(["curl", "-sS", "-o", "/dev/null", "--noproxy", "*", "--max-time", "20",
                  "-w", "%{remote_ip} %{remote_port} %{local_ip} %{local_port}", *arguments], stdout=subprocess.PIPE, text=True)
    shown, _ = curl.communicate(timeout=30)
    check(curl.returncode == 0, f"对照请求没有成功（curl 退出码 {curl.returncode}）：{arguments[-1]}")
    fields = shown.split()
    check(len(fields) == 4 and fields[1].isdigit() and fields[3].isdigit(), f"对照请求没有给出连接的两端：{arguments[-1]}")
    return {"process": {"pid": curl.pid, "start": start, "end": time.time()},
            "remote": (fields[0], int(fields[1])), "local": (fields[2], int(fields[3]))}


def prove_outside(capture, popen=subprocess.Popen):
    """A finished HTTPS request to another host must show up as a connection of
    its own process, now and again when the capture is finished."""
    control = control_request(["https://github.com/"], popen)
    check(not is_loopback(control["remote"][0]), "非回环对照连到了本机")
    wait_for(lambda: connected(capture.packets(), control), 20, "pktap 抓不到已知的非回环连接")
    capture.control = control


def prove_capture(work, feed, capture=None, popen=subprocess.Popen):
    """Both controls: a loopback and a non-loopback request reach their process."""
    begin, path = time.time(), Path(work) / "control.pcapng"
    with capture or Capture(path) as running:
        local = control_request(["--fail", f"http://localhost:{feed.port}/appcast.xml"], popen)
        prove_outside(running, popen)
        requests, packets = feed.since(begin), running.finish()
        check(len(requests) == 1 and requests[0]["completed"], "回环对照的请求没有恰好完成一次")
        check(not unattributed_requests(packets, requests, [local["process"]]), "pktap 不能归因回环请求")
    path.unlink()
    with feed.lock:
        feed.requests.clear()


def missing_images(directory, names):
    """Names without a readable image in an exported attachment directory."""
    try:
        tests = json.loads((directory / "manifest.json").read_text(encoding="utf-8"))
        exported = [(a["suggestedHumanReadableName"], directory / a["exportedFileName"]) for t in tests for a in t["attachments"]]
    except (OSError, ValueError, KeyError, TypeError):
        return list(names)
    return [name for name in names if not any(
        re.match(rf"{re.escape(name)}(?:[_.]|$)", shown) and path.is_file() and path.stat().st_size for shown, path in exported)]


def run_with_ui(name, work, feed, host):
    """One UI test session per scenario. Its xcresult must show one real pass."""
    evidence = work / "evidence"
    if name == "schema" or (name == "a7" and a7_blocked()):
        ctx = Context(work, feed, None, host)
        result = run_scenario(name, ctx)
        if result["status"] == "failed":
            collect_failure_state(name, ctx, evidence, "without-ui", ui=False)
        return result
    bridge = Bridge()
    result_bundle = work / f"{name}.xcresult"
    ctx = Context(work, feed, bridge, host)
    ctx.proxy_attribution_proven = getattr(host, "proxy_attribution_proven", False)
    result = {"scenario": name, "status": "passed", "reason": None, "steps": ctx.steps}
    environment = {**os.environ,
                   "TEST_RUNNER_GITHUB_ACTIONS": os.environ["GITHUB_ACTIONS"],
                   "TEST_RUNNER_RUNNER_ENVIRONMENT": os.environ["RUNNER_ENVIRONMENT"],
                   "TEST_RUNNER_AGENTDECK_ACCEPTANCE_BRIDGE": f"http://127.0.0.1:{bridge.port}/"}
    tests = sampler = None
    cleanup_attempted = False
    try:
        with (evidence / f"{name}-ui.log").open("wb") as log:
            tests = subprocess.Popen(
                ["xcodebuild", "test-without-building", "-project", str(ROOT / "apps/macos/AgentDeck.xcodeproj"),
                 "-scheme", "AgentDeckUpdateAcceptance", "-destination", "platform=macOS",
                 "-derivedDataPath", str(work / "ui-derived-data"), "-resultBundlePath", str(result_bundle)],
                env=environment, stdout=log, stderr=log)
            print(f"  launched xcodebuild PID {tests.pid}", flush=True)
            sampler = ctx.start_process_sampler(capture_proxies=True)
            with Capture(work / f"{name}.pcapng") as capture:
                ctx.capture = capture
                try:
                    # Every capture carries its own controls: this one for other
                    # hosts, and the App's own feed requests in run_scenario.
                    prove_outside(capture)
                    bridge.call("ready", timeout=240)
                    result = run_scenario(name, ctx, sampler=sampler)
                except Failure as error:
                    result = {"scenario": name, "status": "failed", "reason": str(error), "steps": ctx.steps}
                except Interrupted:
                    # Leave no active candidate that this session can prove it
                    # owns, even if cancellation lands during a UI command.
                    try:
                        ctx.quit_if_running()
                    except Failure as error:
                        print(f"  interrupted cleanup: {error}", flush=True)
                    raise
                cleanup_attempted = True
                finish_scenario(name, ctx, evidence, result)
                with contextlib.suppress(Failure):
                    bridge.call("finish", timeout=20)
            try:
                tests.wait(120)
            except subprocess.TimeoutExpired:
                tests.terminate()
                tests.wait(30)
            print(f"  observed own xcodebuild PID {tests.pid} exit {tests.returncode}", flush=True)
    except Exception as error:
        detail = f"取证中断：{type(error).__name__}: {error}"
        reason = result.get("reason")
        result.update(status="failed", reason=f"{reason}；{detail}" if reason else detail)
        if cleanup_attempted or not ctx.processes:
            collect_failure_state(name, ctx, evidence, "infrastructure", ui=False)
        else:
            finish_scenario(name, ctx, evidence, result, ui=False)
    finally:
        if sampler is not None:
            ctx.sampler_stop.set()
            sampler.join(5)
        try:
            if tests is not None and tests.poll() is None:
                tests.kill()
                tests.wait(30)
        finally:
            bridge.close()
        if bridge.events:
            (evidence / f"{name}-system-dialogs.json").write_text(json.dumps(bridge.events, indent=2), encoding="utf-8")
            ctx.record("runner 系统弹框处理", 事件=bridge.events)
    if tests is None:
        return result
    counts = subprocess.run(["xcrun", "xcresulttool", "get", "test-results", "summary", "--path", str(result_bundle)],
                            capture_output=True, text=True)
    passed = 0
    if counts.returncode == 0:
        try:
            passed = json.loads(counts.stdout)["passedTests"]
        except (ValueError, TypeError, KeyError) as error:
            print(f"  invalid UI summary for {name}: {error}", flush=True)
    if result["status"] == "passed" and (tests.returncode != 0 or passed != 1):
        result.update(status="failed", reason=f"UI 测试没有恰好通过一个用例（退出码 {tests.returncode}，通过 {passed}）")
    images = evidence / f"{name}-screenshots"
    exported = subprocess.run(["xcrun", "xcresulttool", "export", "attachments", "--path", str(result_bundle),
                               "--output-path", str(images)], capture_output=True, text=True)
    result = require_images(result, exported.returncode, images, ctx.images)
    if result["status"] == "failed" and not (evidence / f"{name}-processes.jsonl").exists():
        collect_failure_state(name, ctx, evidence, "after-ui", ui=False)
    if result["status"] == "failed":
        problems = [f"{label} (exit {tool.returncode}): {tool.stderr.strip()}"
                    for label, tool in (("test-results summary", counts), ("attachment export", exported))
                    if tool.returncode != 0]
        if problems:
            (evidence / f"{name}-xcresulttool-errors.log").write_text("\n".join(problems) + "\n", encoding="utf-8")
    return result


def finish_scenario(name, ctx, evidence, result, *, ui=True):
    if result["status"] == "failed":
        collect_failure_state(name, ctx, evidence, "before-cleanup", ui=ui)
    try:
        ctx.quit_if_running()
    except Exception as error:
        reason = result.get("reason")
        result.update(status="failed", reason=f"{reason}；清理：{error}" if reason else f"清理：{error}")
        collect_failure_state(name, ctx, evidence, "cleanup", ui=ui)


def collect_failure_state(name, ctx, evidence, stage, *, ui=True):
    """Diagnostics never replace the original failure or signal any process."""
    snapshot = {"stage": stage, "registered": ctx.processes, "sampled_pids": sorted(ctx.pids)}
    try:
        snapshot["processes"] = ctx.host.processes()  # pid, ppid, uid, path; no command arguments
    except Exception as error:
        snapshot["process_error"] = f"{type(error).__name__}: {error}"
    if ui:
        try:
            ctx.bridge.call("screenshot", name=f"failed-{name}-{stage}", timeout=20)
        except Exception as error:
            snapshot["diagnostic_error"] = f"{type(error).__name__}: {error}"
    try:
        with (evidence / f"{name}-processes.jsonl").open("a", encoding="utf-8") as stream:
            stream.write(json.dumps(snapshot, ensure_ascii=False) + "\n")
    except OSError as error:
        print(f"  could not save {name} {stage} diagnostics: {error}", flush=True)


def require_images(result, status, directory, names):
    """A scenario whose required screenshots cannot be reviewed has not passed."""
    lost = missing_images(directory, names)
    if result["status"] == "passed" and (status != 0 or lost):
        result.update(status="failed", reason=f"规定的截图没有导出（退出码 {status}），缺少：{'、'.join(lost) or '无'}")
    return result


# --- Commands used while building ---------------------------------------------------

def command_counterexample(options):
    if options.kind == "signature":
        signature, _ = read_enclosure(options.source)
        rewrite_enclosure(options.source, options.target, signature=broken_signature(signature))
    else:
        signature = sys.stdin.read().strip()
        check(len(base64.b64decode(signature, validate=True)) == 64, "sign_update 没有给出有效签名")
        rewrite_enclosure(options.source, options.target, signature=signature, length=Path(options.archive).stat().st_size)
    return 0


def command_rehearse(options):
    """Runs the rehearsal controls and separately reports two diagnostics."""
    work = Path(options.work_dir).resolve()
    evidence = work / "evidence"
    evidence.mkdir(exist_ok=True)
    build = json.loads((work / "build.json").read_text(encoding="utf-8"))
    steps, status = [], 0
    feed = Feed(work / "feed", int(build["port"]))
    probes = RehearsalProbes(work, shielded)
    diagnostics = {}

    def incomplete(error):
        return {"status": "not_completed", "reason": str(error), "cleanup": "not_needed"}

    def served():
        for variant in ("good", "bad-signature", "bad-code"):
            feed.variant = variant
            for name in ("appcast.xml", f"AgentDeck_v{NEW_VERSION}_universal.zip"):
                fetched = subprocess.run(["curl", "-sf", f"http://localhost:{feed.port}/{name}"], capture_output=True)
                check(fetched.returncode == 0 and fetched.stdout == (work / "feed" / variant / name).read_bytes(),
                      f"回环服务没有原样提供 {variant}/{name}")
        feed.variant = "good"
        feed.stop()
        down = subprocess.run(["curl", "-sf", f"http://localhost:{feed.port}/appcast.xml"], capture_output=True)
        feed.start()
        check(down.returncode == 7, "停止后的回环服务仍可连接")

    def rights():
        try:
            probes.build_authorization()
        except Exception as error:
            diagnostics["authorization"] = incomplete(error)
        rights = AuthorizationRights(work / "authorization", run=partial(subprocess.run, timeout=15))
        opened = False
        try:
            with rights:
                opened = True
                if "authorization" not in diagnostics:
                    try:
                        diagnostics["authorization"] = probes.authorization()
                    except Exception as error:
                        diagnostics["authorization"] = incomplete(error)
        except (Failure, OSError, subprocess.TimeoutExpired) as error:
            diagnostics.setdefault("authorization", incomplete(error))
            raise Failure(str(error)) from error
        finally:
            record = evidence / "authorization-probe.json"
            result = diagnostics.get("authorization")
            if result is None and record.is_file():
                result = json.loads(record.read_text(encoding="utf-8"))
            if result:
                result["rights"] = ("restore_pending" if rights.state.exists() else
                                    "restored_and_read_back" if opened else "setup_incomplete_no_pending_state")
                probes.save(record.name, json.dumps(result, indent=2) + "\n")

        # A separate process still exercises the existing recovery path.
        try:
            rights.open()
            restored = subprocess.run([sys.executable, "-B", __file__, "restore", "--work-dir", str(work)], timeout=90)
        except (OSError, subprocess.TimeoutExpired) as error:
            raise Failure(f"兜底清理未完成：{error}") from error
        check(restored.returncode == 0, "兜底清理没有恢复授权项")

    def proxy_controls():
        host = Host(work)
        outcome = prove_proxy_attribution(work, host)
        observe_idle_proxies(work, host)
        check(not any(row["verdict"] in ("归属未决", "App 出站") for row in outcome["proxied"]),
              "演练对照观察到归属未决或属于 App 的代理报文")

    try:
        feed.start()
        for title, action in (("回环服务提供三组 feed，停止后不可达", served),
                              ("pktap 归因回环与非回环对照", lambda: prove_capture(work, feed)),
                              ("系统代理归属对照与无 App 静置", proxy_controls),
                              ("两个授权项改写、读回、恢复，以及中断后的兜底恢复", rights)):
            try:
                action()
                steps.append((title, "通过"))
            except Failure as error:
                steps.append((title, f"未通过：{error}"))
                status = 1
    finally:
        feed.stop()
    try:
        diagnostics["widget"] = probes.widget(BUNDLE_ID, WIDGET_ID, widget_reload_predicate, parse_log)
    except Exception as error:
        diagnostics["widget"] = incomplete(error)
    probes.save("rehearsal-diagnostics.json", json.dumps(diagnostics, indent=2) + "\n")
    lines = ["## 演练结果", "", "ad-hoc 签名，只运行复制包的 Widget 重载命令，不启动常规 App 或执行替换。**不是验收证据。**", "",
             f"候选提交 `{build['commit']}`", "", "| 检查 | 结果 |", "| --- | --- |",
             "| 两个候选、appcast 与反例 ZIP | 通过 |", "| UI 测试编译 | 通过 |"]
    lines += [f"| {title} | {cell(outcome)} |" for title, outcome in steps]
    lines += ["", "### 系统代理归属对照", "", rendered_proxy_control(work),
              "", "### 系统代理静置观察", "", rendered_idle_proxies(work)]

    labels = {"positive": "观察到", "negative": "阴性", "not_completed": "未完成", "manual_review": "需人工判读"}
    lines += ["", "### 诊断探测（独立记录）", "", "| 探测 | 结论 | 原因 | 清理 |", "| --- | --- | --- | --- |"]
    for name, result in diagnostics.items():
        value = result["status"]
        lines.append(f"| {name} | {labels[value]} (`{value}`) | {cell(result.get('reason', '—'))} | {result['cleanup']} |")
    for name, result in diagnostics.items():
        witnesses = result.get("key_lines", [])
        if result.get("broad_log_error"):
            witnesses = [*witnesses, f"chronod 补充日志查询失败：{result['broad_log_error']}"]
        if witnesses:
            lines += ["", f"#### {name} 关键原始行", "",
                      "<pre>" + escape("\n".join(line[:500] for line in witnesses[:12])) + "</pre>"]
    (evidence / "summary.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
    print("\n".join(lines))
    return status


def command_restore(options):
    """The workflow's fallback after a run that could not restore by itself."""
    restored = AuthorizationRights(Path(options.work_dir).resolve() / "authorization").restore()
    print("两个授权项已恢复并读回一致" if restored else "没有需要恢复的授权项")
    return 0


def command_restore_rehearsal(options):
    probes = RehearsalProbes(Path(options.work_dir).resolve(), shielded)
    results = {}
    problems = []
    with shielded() as received:
        for name, cleanup in (("authorization", probes.cleanup_job), ("widget", lambda: probes.cleanup_widget(WIDGET_ID))):
            try:
                results[name] = cleanup()
            except Exception as error:
                results[name] = f"failed: {error}"
                problems.append(results[name])
        probes.evidence.mkdir(parents=True, exist_ok=True)
        probes.save("rehearsal-fallback-cleanup.json", json.dumps(results, indent=2) + "\n")
    if received:
        raise Interrupted(received[0], "；".join(problems))
    check(not problems, "；".join(problems))
    return 0


def main(arguments, environment):
    if arguments == ["check-foreground-sessions"]:
        sources = background_session_sources(ROOT)
        if sources:
            print("background URLSession invalidates pktap attribution: " + ", ".join(sources), file=sys.stderr)
            return 1
        print("ok - App and Widget sources do not use background URLSession")
        return 0
    try:
        require_hosted_runner(environment)
    except Refused as error:
        print(f"refused: {error}", file=sys.stderr)
        return 3
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    commands = parser.add_subparsers(required=True)
    run = commands.add_parser("run")
    run.add_argument("--work-dir", required=True)
    run.add_argument("--scenario", choices=SCENARIOS)
    run.set_defaults(action=command_run)
    rehearse = commands.add_parser("rehearse")
    rehearse.add_argument("--work-dir", required=True)
    rehearse.set_defaults(action=command_rehearse)
    restore = commands.add_parser("restore")
    restore.add_argument("--work-dir", required=True)
    restore.set_defaults(action=command_restore)
    cleanup = commands.add_parser("restore-rehearsal")
    cleanup.add_argument("--work-dir", required=True)
    cleanup.set_defaults(action=command_restore_rehearsal)
    port = commands.add_parser("port")
    port.set_defaults(action=lambda _: print(free_port()) or 0)
    counterexample = commands.add_parser("counterexample")
    counterexample.add_argument("kind", choices=("signature", "code"))
    counterexample.add_argument("source")
    counterexample.add_argument("target")
    counterexample.add_argument("--archive")
    counterexample.set_defaults(action=command_counterexample)
    options = parser.parse_args(arguments)
    try:
        with interruptible():
            return options.action(options)
    except Failure as error:
        print(f"failed: {error}", file=sys.stderr)
        return 1
    except Interrupted as error:
        print(f"interrupted: {error}", file=sys.stderr)
        return 128 + error.signum


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:], os.environ))
