#!/usr/bin/env python3
"""Tests the acceptance's own judgement without an App, a replacement, or tcpdump.

A simulated Sparkle on a virtual clock stands in for the runner. Each scenario
must pass against correct behaviour and fail against the specific misbehaviour
it exists to catch. None of this is acceptance evidence.
"""
import base64
import contextlib
import io
import json
import os
import re
import plistlib
import signal
import socket
import subprocess
import tempfile
import threading
import time
import unittest
import urllib.error
import urllib.request
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import MagicMock, Mock, patch

import sparkle_update_acceptance as acceptance
from sparkle_acceptance_log import LogBoundary, LogBoundaryError, MARKER_CATEGORY, MARKER_SUBSYSTEM, mark_log_boundary
from sparkle_update_acceptance import Failure, Interrupted
from sparkle_rehearsal_probes import ProbeError, RehearsalProbes, widget_reload_evidence, widget_reload_verdict

HOSTED = {"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted"}
AGENT = f"AgentDeck/{acceptance.OLD_VERSION} Sparkle/2.11.0"
WIDGET_TARGET = f"{acceptance.BUNDLE_ID}::{acceptance.WIDGET_ID}"
WIDGET_CLIENT_LOG = f"reloadTimelines(ofKind:) - reloaded timelines of kind '{acceptance.WIDGET_ID}.magnitude'"
# Runner substitutions use the format verified in the formal-install fixture.
WIDGET_HANDLING_LOG = (f"[{WIDGET_TARGET}:{acceptance.WIDGET_ID}.magnitude:1001] Reload with configuration "
                       "[externalRequest([source:<BSProcessHandle: 0xabcdef; AgentDeck:123; valid: YES>], "
                       "reason: WidgetCenterServer)-immediate-budgeted-1]")
WIDGET_DISCOVERY_LOG = f"Added extensions: [<WidgetExtension - identifier: {WIDGET_TARGET}, version: 110299>]"
WIDGET_IGNORE_LOG = f"Ignoring restricted or unknown extension {acceptance.BUNDLE_ID}"
WIDGET_RUN_LOG = Path(__file__).with_name("testdata") / "sparkle-widget-rehearsal-51561150587.ndjson"
WIDGET_SUCCESS_LOG = WIDGET_RUN_LOG.with_name("sparkle-widget-real-success.ndjson")
WIDGET_SKEW_LOG = WIDGET_RUN_LOG.with_name("sparkle-widget-rehearsal-51583355661.ndjson")
LOG_BOOT = "00000000-0000-0000-0000-000000000001"


def simulated_boundary(now):
    return LogBoundary(now, LOG_BOOT, round(now * 1_000_000))


def log_row(timestamp, pid, process, message, **fields):
    stamp = acceptance.datetime.fromtimestamp(timestamp, acceptance.timezone.utc)
    return {"timestamp": stamp.strftime("%Y-%m-%d %H:%M:%S.%f%z"), "processID": pid,
            "processImagePath": process, "eventMessage": message,
            "bootUUID": LOG_BOOT, "machTimestamp": round(timestamp * 1_000_000), **fields}




class World:
    """Clock, feed log, preferences, processes, and Sparkle's decisions."""

    def __init__(self, **faults):
        self.now, self.faults = 1000.0, faults
        self.requests, self.preferences, self.version = [], {}, None
        self.app, self.next_pid, self.uid = None, 100, os.getuid()
        self.owner, self.shown, self.staged = "501:80", set(), False
        self.due_at, self.pending, self.flagged, self.reachable = None, False, False, True
        self.job, self.root_installer, self.allowed = False, False, False
        self.port, self.variant, self.delay = 8000, "good", 0.0
        self.front, self.registered, self.started = None, None, {}
        self.reloads, self.sparkle, self.replaced = [], [], None
        self.background_failed_at = self.downloaded_at = self.stopped_at = None
        self.used_later = False

    def briefly_after(self, start):
        return start is not None and 8 <= self.now - start < 9

    # clock
    def time(self):
        return self.now

    monotonic = time

    def sleep(self, seconds):
        self.now += seconds
        self.tick()

    def tick(self):
        if self.due_at is not None and self.now >= self.due_at:
            self.due_at = None
            self.scheduled_check()

    # Sparkle
    def request(self, path):
        broken = path.endswith(".zip") and self.faults.get("broken_download")
        self.requests.append({"time": self.now, "method": "GET", "path": path, "variant": self.variant,
                              "headers": [["Host", "localhost"], ["User-Agent", AGENT]], "pid": self.app,
                              "client": "127.0.0.1", "client_port": 50000 + len(self.requests),
                              "server": "127.0.0.1", "server_port": self.port, "completed": None if broken else self.now})

    def say(self, *messages, process="Autoupdate"):
        self.sparkle += [{"time": self.now, "pid": 9, "process": process, "message": message} for message in messages]

    def fetch(self, background=False):
        if self.reachable:
            self.request("/appcast.xml")
        elif not self.faults.get("missing_background" if background else "missing_manual"):
            pid = 987 if self.faults.get("other_connection") else self.app
            port = 9999 if self.faults.get("other_port") else self.port
            self.sparkle.append({"time": self.now, "pid": pid, "process": "AgentDeck",
                                 "message": f"Error: Could not connect to the server. (null) (URL http://localhost:{port}/appcast.xml)"})
            if background:
                self.background_failed_at = self.now
                if self.faults.get("noisy_background"):
                    self.shown.add("error")
        return self.reachable

    def scheduled_check(self):
        self.preferences["SULastCheckTime"] = "now"
        if not self.fetch(background=True) or self.preferences.get("SUSkippedVersion"):
            return
        if self.preferences.get("SUAutomaticallyUpdate") == "1":
            self.request(f"/AgentDeck_v{acceptance.NEW_VERSION}_universal.zip")
            self.staged = self.owner != "0:0" or self.faults.get("installs_without_interaction", False)
            if self.owner == "0:0" and not self.faults.get("unarchive_failed"):
                self.shown.add("downloaded")
                self.downloaded_at = self.now
                if self.faults.get("retried"):
                    self.fetch()
        elif self.delay > 3:
            self.pending = True
        else:
            self.shown.add("alert")

    def launch(self):
        self.app, self.next_pid = self.next_pid, self.next_pid + 1
        self.shown, self.pending, self.front = set(), False, self.app
        self.started[self.app] = self.now
        if not self.faults.get("stale_registration"):
            self.registered = self.version
        if self.version == acceptance.OLD_VERSION or not self.faults.get("no_reload"):
            # Reload logs follow launch and must survive NDJSON's microsecond precision.
            logged_at = self.now + 0.001
            if self.version == acceptance.OLD_VERSION or not self.faults.get("foreign_reload"):
                self.reloads.append({"time": logged_at, "pid": self.app, "process": "AgentDeck", "message": WIDGET_CLIENT_LOG})
            service = WIDGET_HANDLING_LOG.replace("AgentDeck:123;", f"AgentDeck:{self.app};")
            if self.version == acceptance.NEW_VERSION:
                service = self.faults.get("widget_service_log", service)
            self.reloads.append({"time": logged_at, "pid": 5, "process": "chronod", "category": "timeline.store",
                                 "message": service})
        asked = "SUEnableAutomaticChecks" in self.preferences
        if self.preferences.get("SUHasLaunchedBefore") and not asked:
            self.shown.add("prompt")
        self.preferences["SUHasLaunchedBefore"] = "1"
        enabled = self.preferences.get("SUEnableAutomaticChecks") == "1" or self.faults.get("always_checks")
        if enabled and "SULastCheckTime" not in self.preferences and not self.faults.get("never_checks"):
            self.due_at = self.now + 1
        if self.faults.get("slow_launch"):
            # Slower than the whole window; the request comes well after it.
            self.due_at = self.now + 70 if self.preferences.get("SUEnableAutomaticChecks") != "1" else self.now + 51
            self.sleep(50)

    def replace(self):
        if self.flagged and not self.faults.get("ignores_flag"):
            if self.faults.get("fails_early"):
                self.say("Error: Failed to start installer")
                return
            code = 2 if self.faults.get("fails_for_another_reason") else 1
            self.say(f'{acceptance.SWAP_FAILED} with error: Error Domain=NSPOSIXErrorDomain Code={code} "Failed to renamex_np"',
                     f"Error: {acceptance.FINAL_STAGE_FAILED} (null)",
                     f"Error: {acceptance.MOVE_FAILED} /simulated/AgentDeck.app to a temporary location at /x")
            return
        self.version, self.replaced = acceptance.NEW_VERSION, self.now
        if self.owner == "0:0" and self.faults.get("loses_owner"):
            self.owner = "501:80"

    def stop_app(self):
        if self.faults.get("requests_on_quit") and "SULastCheckTime" in self.preferences:
            self.fetch()
        self.app = None
        self.stopped_at = self.now
        self.due_at = None
        if self.staged:
            self.staged = False
            self.replace()


class Bridge:
    def __init__(self, world):
        self.world = world

    def call(self, action, **arguments):
        self.world.sleep(0.2)
        return getattr(self, action.replace("-", "_"))(**arguments)

    def visible(self, window=None, text=None, button=None, **_):
        shown = self.world.shown
        if self.world.faults.get("transient_background_error") and self.world.briefly_after(self.world.background_failed_at):
            shown = shown | {"error"}
        if "downloaded" in shown:
            if text == "A new version of AgentDeck is ready to install!" and not self.world.faults.get("not_downloaded"):
                return "text"
            if button == "Install Update" and not self.world.faults.get("installing"):
                return "button"
        if text == acceptance.PERMISSION_TEXT and "prompt" in shown or text == acceptance.ERROR_TEXT and "error" in shown:
            return "text"
        if window and "alert" in shown:
            return "window"
        if button == acceptance.RELAUNCH_BUTTON and (
                "ready" in shown or "downloaded" in shown and self.world.faults.get("premature_relaunch")):
            return "button"
        return None

    def wait(self, **target):
        kind = self.visible(**target)
        if not kind:
            raise Failure(f"not found {target}")
        return kind

    front = wait

    def background(self):
        if not self.world.faults.get("always_in_front"):
            self.world.front = 1

    def frontmost(self):
        return self.world.front

    def absent(self, duration=0, **target):
        deadline = self.world.monotonic() + duration
        while True:
            if self.visible(**target):
                raise Failure(f"still present {target}")
            remaining = deadline - self.world.monotonic()
            if remaining <= 0:
                return
            self.world.sleep(min(0.25, remaining))

    def status_item(self):
        assert self.world.app is not None

    def launch(self, path, arguments):
        assert "-SU" not in " ".join(arguments), "a Sparkle preference must not come from the command line"
        self.world.launch()
        return self.world.app

    def screenshot(self, name):
        pass

    def toggle(self, label, on, window):
        assert window == acceptance.SETTINGS_PANE
        key = "SUEnableAutomaticChecks" if label == acceptance.CHECK_TOGGLE else "SUAutomaticallyUpdate"
        self.world.preferences[key] = "1" if on else "0"

    def close(self, window):
        assert window == acceptance.ALERT_WINDOW
        self.world.shown.discard("alert")

    def menu(self, choose=None, screenshot=None):
        world = self.world
        titles = [acceptance.PENDING_ITEM if world.pending else acceptance.CHECK_ITEM]
        if choose == "Quit AgentDeck":
            world.stop_app()
        elif choose in (acceptance.CHECK_ITEM, acceptance.PENDING_ITEM):
            if "prompt" in world.shown:
                if not world.faults.get("prompt_stays_behind"):
                    world.front = world.app
                if world.faults.get("prompt_click_requests"):
                    world.fetch()
                return titles
            if world.pending:
                world.pending = world.faults.get("keeps_pending", False)
                world.shown.add("alert")
                return titles
            world.preferences.pop("SUSkippedVersion", None)
            if world.faults.get("click_enables_checks"):
                world.preferences["SUEnableAutomaticChecks"] = "1"
            world.preferences["SULastCheckTime"] = "now"
            world.shown.add("alert" if world.fetch() else "error")
            if world.used_later and world.faults.get("duplicate_after_later"):
                world.fetch()
            world.used_later = False
            if world.faults.get("late_request"):
                world.due_at = world.now + 20
        return titles

    def click(self, button, window=None, text=None):
        world = self.world
        if button == acceptance.ERROR_BUTTON:
            assert text == acceptance.ERROR_TEXT
            world.shown.discard("error")
        elif button == acceptance.DECLINE_BUTTON:
            assert text == acceptance.PERMISSION_TEXT
            world.shown.discard("prompt")
            world.preferences["SUEnableAutomaticChecks"] = "0"
        elif button == acceptance.ACCEPT_BUTTON:
            assert text == acceptance.PERMISSION_TEXT
            world.shown.discard("prompt")
            world.preferences["SUEnableAutomaticChecks"] = "1"
            world.due_at = world.now + 1
        elif button == acceptance.LATER_BUTTON:
            if world.preferences.get("SUEnableAutomaticChecks") != "1":
                raise Failure("Remind Me Later is hidden")
            assert window == acceptance.ALERT_WINDOW
            world.used_later = True
            world.shown.discard("alert")
        elif button == acceptance.SKIP_BUTTON:
            world.shown.discard("alert")
            if not world.faults.get("forgets_skip"):
                world.preferences["SUSkippedVersion"] = acceptance.NEW_BUILD
        elif button == acceptance.INSTALL_BUTTON:
            world.shown.discard("alert")
            world.request(f"/AgentDeck_v{acceptance.NEW_VERSION}_universal.zip")
            if world.variant != "good" and not world.faults.get("accepts_bad_zip"):
                world.shown.add("error")
                if world.faults.get("broken_download"):
                    world.say("Error: An error occurred while downloading the update. Please try again later.", process="AgentDeck")
                elif world.faults.get("cannot_unpack"):
                    world.say("Failed to unarchive file")
                else:
                    reasons = [acceptance.REJECTED_SIGNATURE, acceptance.REJECTED_CODE]
                    if world.faults.get("wrong_stage"):
                        reasons.reverse()
                    world.say(f"Error: {acceptance.VALIDATION_FAILED} (null)", f"Error: {reasons[world.variant == 'bad-code']}")
                return
            if world.owner == "0:0":
                world.job = world.root_installer = not world.faults.get("submit_refused")
            world.shown.add("ready")
        elif button == acceptance.RELAUNCH_BUTTON:
            world.root_installer = world.job = False
            world.stop_app()
            world.replace()
            if world.version == acceptance.NEW_VERSION:
                world.launch()
                if world.faults.get("unrelated_relaunch"):
                    world.started[world.app] -= 3600


class Host:
    def __init__(self, world):
        self.world, self.installed = world, Path("/simulated/AgentDeck.app")

    def proxy_executables(self):
        return self.world.faults.get("proxy_executables", [])

    def app_processes(self):
        path = str(self.installed / "Contents/MacOS/AgentDeck")
        return [{"pid": self.world.app, "ppid": 1, "uid": self.world.uid, "path": path}] if self.world.app else []

    def updaters(self):
        if self.world.root_installer:
            return [{"pid": 9, "ppid": 1, "uid": 0, "path": "/x/Autoupdate"}]
        return [{"pid": 9, "ppid": 1, "uid": self.world.uid, "path": "/x/Autoupdate"}] if self.world.staged else []

    def signal(self, pid, value=None):
        if pid == self.world.app:
            self.world.stop_app()

    def alive(self, pid):
        return self.world.app == pid

    def tree(self, roots):
        return set(roots)

    def install(self, source, owner=None):
        world = self.world
        world.version, world.staged, world.job, world.root_installer = acceptance.OLD_VERSION, False, False, False
        world.owner = "0:0" if owner else "501:80"
        world.registered = world.version

    def reset_preferences(self):
        self.world.preferences = {}

    def preference(self, key):
        return self.world.preferences.get(key)

    def set_preference(self, key, value):
        self.world.preferences[key] = "1" if value else "0"

    def make_check_due(self):
        self.world.preferences.pop("SULastCheckTime", None)

    def make_check_recent(self):
        self.world.preferences["SULastCheckTime"] = "now"

    def bundle_access(self, app):
        inaccessible = self.world.owner == "0:0" and self.world.faults.get("unreadable")
        return {"key": {".": {"mode": "0755", "owner": self.world.owner, "accessible": True}},
                "inspected": 2, "inaccessible_count": int(bool(inaccessible)),
                "inaccessible_examples": {"Contents/unreadable": {"accessible": False}} if inaccessible else {},
                "unscanned": {}}

    def identity(self):
        old = self.world.version == acceptance.OLD_VERSION
        return {"version": self.world.version, "build": acceptance.OLD_BUILD if old else acceptance.NEW_BUILD,
                "team": "TEAM", "owner": self.world.owner, "inode": 1 if old else 2}

    def signature_report(self):
        return {"exit": 0, "stdout": "", "stderr": ""}

    def signature_valid(self):
        return self.signature_report()["exit"] == 0

    def immutable(self):
        return self.world.flagged

    def widget_registration_text(self, artifact=None):
        fault = self.world.faults.get("prelaunch_query_fault")
        if fault and artifact == "widget-registration-before-first-launch.txt":
            result = SimpleNamespace(returncode=3 if fault == "exit" else 0,
                                     stdout="Path=/Applications/Other.app/Widget.appex\n" if fault == "parse" else "(no matches)\n",
                                     stderr="synthetic pluginkit diagnostic\n")
            if fault == "artifact":
                (self.work / "evidence" / artifact).mkdir()
            host = acceptance.Host(self.work, self.installed)
            with patch.object(host, "run", return_value=result):
                return host.widget_registration_text(artifact)
        registration = self.widget_registration()
        if self.world.app is None and self.world.faults.get("foreign_before_restart"):
            raw = (f"     {acceptance.WIDGET_ID}({acceptance.NEW_VERSION})\n"
                   "        Path = /Applications/Other.app/Contents/PlugIns/AgentDeckWidget.appex\n        UUID = foreign\n")
        elif registration:
            raw = (f"     {acceptance.WIDGET_ID}({registration['version']})\n"
                   f"        Path = {self.installed}/Contents/PlugIns/AgentDeckWidget.appex\n        UUID = U\n")
        else:
            raw = "(no matches)\n"
        if artifact:
            (self.work / "evidence" / artifact).write_text(raw, encoding="utf-8")
        return raw

    def widget_registration(self, artifact=None):
        if artifact:
            return acceptance.parse_registration(self.widget_registration_text(artifact))
        failure = self.world.faults.get("widget_registration_failure")
        if failure and (reason := failure(self.world)):
            raise Failure(reason)
        faults = self.world.faults
        if (faults.get("unregistered") or
                (faults.get("unregistered_before_restart") and self.world.app is None) or
                (faults.get("unregistered_after_auto_restart") and self.world.app is not None
                 and self.world.version == acceptance.NEW_VERSION and self.world.preferences.get("SUAutomaticallyUpdate") == "1")):
            return None
        return {"version": self.world.registered, "uuid": "U"}

    def extension_identity(self, app=None):
        version = acceptance.NEW_VERSION if app else self.world.version
        if not app and self.world.faults.get("old_extension"):
            version = acceptance.OLD_VERSION
        # The same version, built from other code.
        other = not app and version == acceptance.NEW_VERSION and self.world.faults.get("other_extension")
        return {"version": version, "cdhash": f"hash-{version}{'-other' if other else ''}"}

    def started(self, pid):
        return self.world.started[pid]

    def log_boundary(self):
        return simulated_boundary(self.world.now)

    def widget_reload_log(self, boundary, pid, timeout):
        if self.world.faults.get("widget_log_failure"):
            raise Failure("synthetic log query failed")
        return "".join(json.dumps(log_row(entry["time"], entry["pid"], entry["process"], entry["message"],
                                           category=entry.get("category", ""))) + "\n" for entry in self.world.reloads)

    def sparkle_log(self, boundary):
        refused = [{"time": boundary.wall_time, "pid": 9, "process": "AgentDeck", "message": "Submit error: denied"}]
        return ([e for e in self.world.sparkle if e["time"] >= boundary.wall_time]
                + (refused if self.world.faults.get("submit_refused") else []))

    def system_job(self):
        if self.world.faults.get("preexisting_job") and not self.world.started:
            return 0
        if self.world.faults.get("job_during_download_window") and self.world.briefly_after(self.world.downloaded_at):
            return 0
        if self.world.faults.get("premature_job") and self.world.owner == "0:0" and "downloaded" in self.world.shown:
            return 0  # launchd knows the job even if there is no running PID.
        return (81 if self.world.faults.get("unrelated_job") else 9) if self.world.job else None

    def authorization_prompts(self):
        if self.world.faults.get("prompt_after_quit") and self.world.app is None and self.world.briefly_after(self.world.stopped_at):
            return {77}
        prompt = (self.world.faults.get("prompts") and self.world.job
                  or self.world.faults.get("silent_path_prompts") and "downloaded" in self.world.shown)
        return {77} if prompt else set()

    def run(self, *command, **_):
        if command[0] == "chflags":
            self.world.flagged = command[1] == "uchg"
        return SimpleNamespace(returncode=0, stdout="", stderr="")


class SimulatedFeed:
    def __init__(self, world):
        self.__dict__["world"] = world

    def __getattr__(self, name):
        return getattr(self.world, name)

    def __setattr__(self, name, value):
        setattr(self.world, name, value)

    def since(self, start, end=None):
        return [r for r in self.world.requests if r["time"] >= start]

    def stop(self):
        self.world.reachable = False

    def start(self):
        self.world.reachable = True


class SimulatedCapture:
    """Sees each request of the App, printed the way tcpdump would print it.

    `meta` rewrites what pktap says about those packets, `shift` moves them in
    time, `to` sends them elsewhere, `detail` changes what they are, and `extra`
    adds whole lines.
    """

    def __init__(self, world):
        self.world = world

    def packets(self):
        faults, lines = self.world.faults, []
        for request in self.world.requests:
            meta = faults.get("meta", "proc AgentDeck:{pid}, svc BE, out").format(pid=request["pid"], other=request["pid"] + 5000)
            lines.append(f"{request['time'] + faults.get('shift', 0):.6f} ({meta}) IP 127.0.0.1.{request['client_port']} > "
                         f"{faults.get('to', f'127.0.0.1.{self.world.port}')}: {faults.get('detail', 'Flags [S], seq 1, win 65535, length 0')}")
        return acceptance.parse_packets("\n".join([*lines, *faults.get("extra", ())]))

    finish = packets


class SimulatedRights:
    def __init__(self, *_):
        pass

    def __enter__(self):
        return self

    def __exit__(self, *_):
        pass


class ScenarioTests(unittest.TestCase):
    def test_each_run_of_the_app_is_a_pid_with_its_own_lifetime(self):
        world = World()
        context = acceptance.Context("/unused", SimulatedFeed(world), Bridge(world), Host(world), clock=world)
        began, _ = context.launch()
        self.assertEqual(context.processes, [{"pid": 100, "start": began + 0.2, "end": None}])
        world.sleep(5)
        context.quit()
        ended = world.now
        world.sleep(5)
        again, _ = context.launch()
        # The simulated App starts as soon as it is asked to.
        self.assertEqual(context.processes, [{"pid": 100, "start": began + 0.2, "end": ended},
                                              {"pid": 101, "start": again + 0.2, "end": None}])

    def test_an_unowned_or_reused_pid_never_receives_a_quit_or_signal(self):
        world = World()
        bridge, host = Bridge(world), Host(world)
        context = acceptance.Context("/unused", SimulatedFeed(world), bridge, host, clock=world)
        def mismatched_launch(*_args, **_kwargs):
            world.launch()
            world.started[999] = world.now
            return 999

        with patch.object(bridge, "launch", side_effect=mismatched_launch):
            with self.assertRaisesRegex(Failure, "不对应本场景"):
                context.launch()
        self.assertEqual(context.processes, [])
        with self.assertRaisesRegex(Failure, "拒绝结束"):
            context.quit()
        with self.assertRaisesRegex(Failure, "拒绝结束"):
            context.quit_if_running()
        self.assertEqual(world.app, 100)

        world.stop_app()
        context.launch()
        world.started[world.app] += 1
        with self.assertRaisesRegex(Failure, "拒绝结束"):
            context.quit_if_running()
        self.assertEqual(world.app, 101)
        world.started[world.app] -= 1
        context.quit_if_running()
        self.assertIsNone(world.app)
        self.assertTrue(any(step["measured"].get("PID") == 101 and "SIGTERM" in step["step"] for step in context.steps))

    def outcome(self, name, capture=None, *, widget_artifacts=None, **faults):
        faults.setdefault("proxy_executables", [(300, 900, "/usr/sbin/mDNSResponder")])
        world = World(**faults)
        with tempfile.TemporaryDirectory() as work:
            (Path(work) / "evidence").mkdir()
            host = Host(world)
            host.work = Path(work)
            context = acceptance.Context(work, SimulatedFeed(world), Bridge(world), host, capture or SimulatedCapture(world), clock=world)
            context.proxy_attribution_proven = True
            original = acceptance.AuthorizationRights
            acceptance.AuthorizationRights = SimulatedRights
            try:
                with contextlib.redirect_stdout(io.StringIO()):
                    result = acceptance.run_scenario(name, context)
                if widget_artifacts is not None:
                    widget_artifacts.update({path.name: path.read_text(encoding="utf-8")
                                             for path in (Path(work) / "evidence").glob("widget-*") if path.is_file()})
                return result
            finally:
                acceptance.AuthorizationRights = original

    def test_correct_behaviour_passes(self):
        for name in ("privacy", "flow", "reject", "failure", "authorization"):
            with self.subTest(name):
                result = self.outcome(name)
                self.assertEqual((result["status"], result["reason"]), ("passed", None))
                self.assertGreater(len(result["steps"]), 2)

    def test_each_misbehaviour_fails_its_scenario(self):
        outside = "1000.500000 ({}) IP 192.168.1.5.50900 > 93.184.216.34.443: Flags [{}], seq 1, length 0"
        cases = [
            ("privacy", {"always_checks": True}, "期望零请求"),
            ("privacy", {"never_checks": True}, "正向对照"),
            ("privacy", {"prompt_click_requests": True}, "产生了请求"),
            ("privacy", {"click_enables_checks": True}, "自动检查开关由"),
            ("privacy", {"slow_launch": True}, "干净偏好下首次启动：期望零请求"),
            ("privacy", {"late_request": True}, "期望 1 次 appcast"),
            ("privacy", {"requests_on_quit": True}, "观察之后、退出或下一步之前又有请求"),
            ("privacy", {"always_in_front": True}, "对照不成立"),
            ("privacy", {"prompt_stays_behind": True}, "没有把询问窗口带到前台"),
            ("privacy", {"meta": "svc BE, out"}, "没有把 App"),
            ("flow", {"meta": "svc BE, out"}, "回环请求归到 App"),
            ("reject", {"meta": "svc BE, out"}, "回环请求归到 App"),
            ("failure", {"meta": "svc BE, out"}, "回环请求归到 App"),
            ("authorization", {"meta": "svc BE, out"}, "回环请求归到 App"),
            # The App's name on another PID, no direction, the answer's
            # direction, and a time at which nothing was asked for.
            ("flow", {"meta": "proc AgentDeck:{other}, out"}, "回环请求归到 App"),
            ("flow", {"meta": "proc AgentDeck:{pid}, svc BE"}, "回环请求归到 App"),
            ("flow", {"meta": "proc AgentDeck:{pid}, in"}, "回环请求归到 App"),
            ("flow", {"shift": 30}, "回环请求归到 App"),
            ("flow", {"to": "127.0.0.2.8000"}, "回环请求归到 App"),
            ("flow", {"to": "127.0.0.1.9000"}, "回环请求归到 App"),
            ("flow", {"detail": "UDP, length 9"}, "回环请求归到 App"),
            ("flow", {"extra": [outside.format("proc AgentDeck:100, out", "S")]}, "非回环目标：['93.184.216.34:443']"),
            # Any packet of the App counts, whether or not it opens a flow.
            ("flow", {"extra": [outside.format("proc AgentDeck:100, svc BE", ".")]}, "非回环目标：['93.184.216.34:443（方向未知）']"),
            *((name, {"extra": [outside.format("svc BE, out", flags)]}, "有新连接无法排除来自 App：['93.184.216.34:443']")
              for name in ("privacy", "flow", "reject", "failure", "authorization") for flags in ("S", "SEW")),
            ("flow", {"extra": [outside.format("svc BE", "SEW")]}, "有新连接无法排除来自 App：['93.184.216.34:443（方向未知）']"),
            ("flow", {"forgets_skip": True}, "跳过的版本仍被后台提示"),
            ("flow", {"keeps_pending": True}, "菜单项没有复原"),
            ("flow", {"missing_background": True}, "后台检查连接回环服务失败"),
            ("flow", {"noisy_background": True}, "still present"),
            ("flow", {"transient_background_error": True}, "still present"),
            ("flow", {"duplicate_after_later": True}, "稍后提醒后手动再查"),
            ("flow", {"unrelated_relaunch": True}, "新进程不是本场景请求安装后启动"),
            ("flow", {"other_connection": True}, "后台检查连接回环服务失败"),
            ("flow", {"other_port": True}, "后台检查连接回环服务失败"),
            ("flow", {"missing_manual": True}, "手动检查连接回环服务失败"),
            ("flow", {"unregistered": True}, "系统登记的扩展不是新版"),
            ("flow", {"stale_registration": True}, "系统登记的扩展不是新版"),
            ("flow", {"old_extension": True}, "磁盘上的扩展不是新版候选"),
            ("flow", {"other_extension": True}, "正常替换并重启后：磁盘上的扩展不是新版候选"),
            ("reject", {"accepts_bad_zip": True}, "没有拒绝"),
            ("reject", {"broken_download": True}, "没有完整下载"),
            ("reject", {"cannot_unpack": True}, "Sparkle 没有记录"),
            ("reject", {"wrong_stage": True}, "Sparkle 没有记录"),
            ("failure", {"fails_early": True}, "Sparkle 没有记录"),
            ("failure", {"fails_for_another_reason": True}, "不是受控标志"),
            ("failure", {"ignores_flag": True}, "旧版发生变化"),
            ("authorization", {"installs_without_interaction": True}, "旧版发生变化"),
            ("authorization", {"broken_download": True}, "ZIP 没有完整传输"),
            ("authorization", {"unarchive_failed": True}, "没有观察到保留的已下载更新"),
            ("authorization", {"not_downloaded": True}, "没有观察到保留的已下载更新"),
            ("authorization", {"installing": True}, "没有观察到保留的已下载更新"),
            ("authorization", {"retried": True}, "有多次检查或下载"),
            ("authorization", {"submit_refused": True}, "阶段「系统域提交」"),
            ("authorization", {"prompts": True}, "阶段「自定义授权项」"),
            ("authorization", {"silent_path_prompts": True}, "不允许交互时弹出了授权窗口"),
            ("authorization", {"premature_job": True}, "不允许交互时提交了系统域安装"),
            ("authorization", {"job_during_download_window": True}, "不允许交互时提交了系统域安装"),
            ("authorization", {"prompt_after_quit": True}, "不允许交互时弹出了授权窗口"),
            ("authorization", {"premature_relaunch": True}, "still present"),
            ("authorization", {"preexisting_job": True}, "授权对照开始前已经存在系统域任务"),
            ("authorization", {"unrelated_job": True}, "没有观察到以 root 运行的系统域安装器"),
            ("authorization", {"unreadable": True}, "普通用户不能读取或执行"),
            ("authorization", {"loses_owner": True}, "归属不是 root"),
        ]
        for name, faults, reason in cases:
            with self.subTest(scenario=name, faults=faults):
                result = self.outcome(name, **faults)
                self.assertEqual(result["status"], "failed")
                self.assertIn(reason, str(result["reason"]))

    LOOKUP = "{:.6f} ({}) IP 192.168.1.5.50901 > 192.168.1.1.53: 1+ A? example.com. (29)"

    def test_a_proxied_lookup_belongs_to_its_effective_process(self):
        cases = (
            ("", "passed", "系统自身流量（须人工判读）"),
            ("eproc AgentDeck:100, ", "failed", "App 出站"),
            ("eproc :100, ", "failed", "App 出站"),
            ("eproc curl:777, ", "passed", "已标注其他发起者"),
            ("eproc :, ", "failed", "归属未决"),
            ("eproc :0, ", "failed", "归属未决"),
            ("eproc :300, ", "passed", "系统自身流量（须人工判读）"),
            ("eproc :301, ", "passed", "已标注其他发起者"),
        )
        for name in ("privacy", "flow", "reject", "failure", "authorization"):
            for origin, status, verdict in cases:
                with self.subTest(scenario=name, origin=origin):
                    extra = [self.LOOKUP.format(1010, f"proc mDNSResponder:300, {origin}out")]
                    result = self.outcome(name, extra=extra)
                    self.assertEqual(result["status"], status, result["reason"])
                    row, = result["proxied"]
                    self.assertEqual(row["verdict"], verdict)
            for meta, reason in (("svc BE, out", "新连接"),
                                 ("proc mDNSResponder:300, svc BE", "发送方向"),
                                 ("proc nsurlsessiond:301, out", "系统发送路径"),
                                 ("proc networkservicepr:301, out", "系统发送路径"),
                                 ("proc com.apple.WebKit:301, out", "系统发送路径")):
                with self.subTest(scenario=name, meta=meta):
                    result = self.outcome(name, extra=[self.LOOKUP.format(1010, meta)])
                    self.assertEqual(result["status"], "failed")
                    self.assertIn(reason, result["reason"])

    def test_system_proxy_path_needs_matching_name_and_bracketed_lifetime(self):
        packet = {"proxy_sender": "mDNSResponder", "proxy_pid": 300, "time": 1010}
        system = {"path": "/usr/sbin/mDNSResponder", "first_seen": 1000, "last_seen": 1015}
        self.assertEqual(acceptance.system_proxy_path(packet, {300: [system]}), system["path"])
        for record in (dict(system, first_seen=1011), dict(system, last_seen=1009),
                       dict(system, path="/usr/sbin/trustd"), dict(system, path="/usr/local/sbin/mDNSResponder")):
            with self.subTest(record=record):
                self.assertIsNone(acceptance.system_proxy_path(packet, {300: [record]}))
        self.assertIsNone(acceptance.system_proxy_path(packet, {301: [system]}))

    def test_rehearsal_system_proxy_executables_match_full_basename_and_location(self):
        # Both WebKit paths appeared in rehearsal-09's process samples.
        webkit = ("/System/Volumes/Preboot/Cryptexes/OS/System/Library/Frameworks/"
                  "WebKit.framework/Versions/A/XPCServices/")
        networking = webkit + "com.apple.WebKit.Networking.xpc/Contents/MacOS/com.apple.WebKit.Networking"
        web_content = webkit + "com.apple.WebKit.WebContent.xpc/Contents/MacOS/com.apple.WebKit.WebContent"
        gpu = webkit + "com.apple.WebKit.GPU.xpc/Contents/MacOS/com.apple.WebKit.GPU"
        cases = (
            ("mDNSResponder", "/usr/sbin/mDNSResponder", True),
            ("nsurlsessiond", "/usr/libexec/nsurlsessiond", True),
            ("networkservicepr", "/usr/libexec/networkserviceproxy", True),
            ("networkservicep", "/usr/libexec/networkserviceproxy", True),
            ("com.apple.WebKit", networking, True),
            ("com.apple.WebKi", networking, True),
            ("com.apple.WebKit", web_content, False),
            ("com.apple.WebKi", gpu, False),
            ("networkservicepr", "/usr/sbin/networkserviceproxy", False),
        )
        for name, path, allowed in cases:
            with self.subTest(name=name, path=path):
                packet, = acceptance.parse_packets(self.LOOKUP.format(1010, f"proc {name}:300, out"))
                record = {"path": path, "first_seen": 1000, "last_seen": 1020}
                self.assertTrue(packet["proxied"])
                self.assertEqual(acceptance.system_proxy_path(packet, {300: [record]}), path if allowed else None)
                row, = acceptance.proxied_traffic([packet], 1000, {300: [record]}, attribution_proven=True)
                self.assertEqual(row["verdict"], "系统自身流量（须人工判读）" if allowed else "归属未决")

        paths = (networking, web_content, gpu, "/usr/sbin/networkserviceproxy", "/usr/libexec/networkserviceproxy")
        rows = "\n".join(f"{pid} Thu Dec 24 09:00:00 2026 {path}" for pid, path in enumerate(paths, 300))
        host = acceptance.Host("/unused")
        with (patch.object(host, "run", return_value=SimpleNamespace(stdout=rows)),
              patch.object(Path, "resolve", lambda path, *, strict: path)):
            sampled = [(pid, path) for pid, _, path in host.proxy_executables()]
        self.assertEqual(sampled, [(300, networking), (304, "/usr/libexec/networkserviceproxy")])

    def test_own_system_traffic_requires_control_system_path_and_no_eproc(self):
        line = "1010.000000 (proc mDNSResponder:300, out) IP 192.168.1.5.50901 > 17.248.1.2.443: Flags [S], seq 1, length 0"
        [packet] = acceptance.parse_packets(line)
        history = {300: [{"path": "/usr/sbin/mDNSResponder", "first_seen": 1000, "last_seen": 1015}]}
        cases = [
            (packet, history, True, "系统自身流量"),
            (packet, {}, True, "归属未决"),
            (packet, history, False, "归属未决"),
            (dict(packet, direction=None), history, True, "归属未决"),
            (dict(packet, effective_count=1), history, True, "归属未决"),
            (dict(packet, target=("192.168.64.1", 53)), history, True, "系统自身流量（须人工判读）"),
        ]
        for candidate, paths, proven, verdict in cases:
            with self.subTest(verdict=verdict, proven=proven):
                row, = acceptance.proxied_traffic([candidate], 1000, paths, attribution_proven=proven)
                self.assertEqual(row["verdict"], verdict)

    def test_proxy_self_eproc_remains_system_traffic_and_requires_review(self):
        line = self.LOOKUP.format(1010, "proc mDNSResponder:300, eproc mDNSResponder:300, out")
        history = {300: [{"path": "/usr/sbin/mDNSResponder", "first_seen": 1000, "last_seen": 1015}]}
        for origin, verdict in (("mDNSResponder:300", "系统自身流量（须人工判读）"),
                                ("nsurlsessiond:301", "已标注其他发起者"),
                                ("AgentDeck:300", "App 出站")):
            with self.subTest(origin=origin):
                packet, = acceptance.parse_packets(line.replace("eproc mDNSResponder:300", f"eproc {origin}"))
                row, = acceptance.proxied_traffic([packet], 1000, history, attribution_proven=True)
                self.assertEqual(row["verdict"], verdict)
                self.assertEqual(row["eproc"], origin)
                self.assertEqual(row["eproc_shape"], "有 PID")
        result = self.outcome("flow", extra=[line, line])
        self.assertEqual(result["status"], "passed")
        measured = result["steps"][-1]["measured"]
        self.assertEqual(measured.get("其中须人工判读"), "2 条")
        self.assertIn("其中须人工判读：2 条", acceptance.render_results([result]))

    def test_run_51607051602_aggregate_cannot_verify_missing_eproc_or_pid(self):
        fixture = Path(__file__).with_name("testdata") / "sparkle-privacy-run-51607051602.json"
        archive = json.loads(fixture.read_text(encoding="utf-8"))
        strict, conditional = {}, {}
        history = {}
        for pid, entry in enumerate(archive["entries"], 300):
            host, port = entry["target"].rsplit(":", 1)
            packet = {"proxy_sender": entry["process"], "proxied": True, "proxy_pid": None, "time": 10, "direction": "out",
                      "target": (host, int(port)), "owners": set(), "effective_owners": [], "effective_count": 0,
                      "queries": entry["queries"].split()}
            row, = acceptance.proxied_traffic([packet], 0, {}, attribution_proven=True)
            strict[row["verdict"]] = strict.get(row["verdict"], 0) + entry["count"]
            history[pid] = [{"path": archive["later_snapshot_paths"][entry["process"]], "first_seen": 0, "last_seen": 20}]
            row, = acceptance.proxied_traffic([dict(packet, proxy_pid=pid)], 0, history, attribution_proven=True)
            conditional[row["verdict"]] = conditional.get(row["verdict"], 0) + entry["count"]
        self.assertEqual(strict, {"归属未决": 925})
        self.assertEqual(conditional, {"系统自身流量": 915, "系统自身流量（须人工判读）": 10})

    def test_proxy_evidence_preserves_header_masks_local_data_and_aligns_table(self):
        line = self.LOOKUP.format(1010, "proc mDNSResponder:300, eproc :, out").replace(
            "example.com", "private-host.ghp_" + "s" * 36 + ".example.com")
        packets = acceptance.parse_packets(line)
        history = {300: [{"path": "/usr/sbin/mDNSResponder", "first_seen": 1000, "last_seen": 1015}]}
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            (work / "evidence").mkdir()
            with patch.object(acceptance, "private_values", return_value={"主机名": "private-host"}):
                rows = acceptance.proxy_packet_evidence(work, "flow", packets, 1000, history, attribution_proven=True)
            saved = json.loads((work / "evidence/flow-proxy-packets.jsonl").read_text())
        self.assertIn("proc mDNSResponder:300, eproc :, out", saved["raw"])
        self.assertNotIn("private-host", saved["raw"])
        self.assertNotIn("ghp_", saved["raw"])
        self.assertEqual(saved["eproc_field_count"], 1)
        self.assertEqual(saved["eproc_shape"], "只有 UUID")
        self.assertEqual(saved["verdict"], "归属未决")
        table = acceptance.render_proxied([{"scenario": "flow", "proxied": rows}]).splitlines()
        self.assertEqual(len(table), 3)
        self.assertIn("PID | 路径 | eproc | 依据", table[0])
        self.assertIn("/usr/sbin/mDNSResponder", table[2])
        self.assertEqual({line.count("|") for line in table}, {12})

    def test_proxied_traffic_without_an_originator_is_listed_whatever_the_result(self):
        for moment in (1001.199, 1001.2, 1002, 9000):
            with self.subTest(moment=moment):
                extra = [self.LOOKUP.format(moment, "proc mDNSResponder:300, out")]
                result = self.outcome("flow", extra=extra, proxy_executables=[])
                self.assertEqual(result["status"], "failed")
                self.assertEqual([entry["verdict"] for entry in result["proxied"]], ["归属未决"])
                self.assertIn("example.com", acceptance.render_proxied([result]))
        self.assertEqual(acceptance.render_proxied([{"scenario": "schema", "proxied": None}]), "本次未取得")
        result = self.outcome("flow", extra=[self.LOOKUP.format(1010, "proc mDNSResponder:300, out")])
        self.assertEqual(result["status"], "passed")
        self.assertIn("1 条系统自身流量", result["steps"][-1]["measured"]["结论不含"])

    def test_flow_keeps_widget_refresh_diagnostic_for_all_results_and_errors(self):
        marker = "诊断，不参与判定"
        unknown = WIDGET_HANDLING_LOG.replace("WidgetCenterServer", "newReason")
        cases = [
            ("positive", {}, None, "externalRequest"),
            ("not_completed", {"no_reload": True}, None, "no WidgetKit client reload log"),
            ("not_completed", {"foreign_reload": True}, None, "no WidgetKit client reload log"),
            ("negative", {"widget_service_log": WIDGET_IGNORE_LOG}, None, WIDGET_IGNORE_LOG),
            ("manual_review", {"widget_service_log": unknown}, None, unknown),
            ("not_completed", {"widget_log_failure": True}, None, "synthetic log query failed"),
            ("not_completed", {}, ValueError("synthetic classification failed"), "synthetic classification failed"),
        ]
        for expected, faults, classification_error, evidence in cases:
            with self.subTest(expected=expected, faults=faults, classification_error=classification_error):
                artifacts = {}
                classify = (patch.object(acceptance, "widget_reload_evidence", side_effect=classification_error)
                            if classification_error else contextlib.nullcontext())
                with classify:
                    result = self.outcome("flow", widget_artifacts=artifacts, **faults)
                self.assertEqual((result["status"], result["reason"]), ("passed", None))
                diagnostic = [step for step in result["steps"] if "Widget 刷新日志" in step["step"]]
                self.assertEqual(len(diagnostic), 2)
                for step in diagnostic:
                    self.assertIn(marker, step["step"])
                    self.assertEqual(step["measured"]["分类"], expected)
                self.assertIn("widget-reload.log", artifacts)
                self.assertEqual(artifacts["widget-reload.log"].count(marker), 2)
                self.assertIn(evidence, artifacts["widget-reload.log"])
                if not faults.get("widget_log_failure"):
                    for step in diagnostic:
                        raw_name = step["measured"]["原始日志"]
                        self.assertIn(raw_name, artifacts)
                        if faults.get("widget_service_log"):
                            messages = [json.loads(line)["eventMessage"] for line in artifacts[raw_name].splitlines()]
                            self.assertIn(evidence, messages)

    def test_required_log_boundary_failure_fails_acceptance_scenario(self):
        original = Host.log_boundary
        for scenario, occurrence, step in (
            ("flow", 1, "background connection failure"),
            ("flow", 2, "manual connection failure"),
            ("reject", 1, "bad signature rejection"),
            ("reject", 2, "bad code rejection"),
            ("failure", 1, "controlled installation failure"),
            ("authorization", 1, "authorized installation"),
        ):
            with self.subTest(scenario=scenario, step=step):
                calls = []
                reason = f"synthetic missing marker for {step}"

                def boundary(host):
                    calls.append(host.world.now)
                    if len(calls) == occurrence:
                        raise LogBoundaryError(reason)
                    return original(host)

                with patch.object(Host, "log_boundary", boundary):
                    result = self.outcome(scenario)
                self.assertEqual(result["status"], "failed")
                self.assertIn(reason, result["reason"])
                self.assertEqual(len(calls), occurrence)

    def test_missing_widget_log_boundary_is_only_a_flow_diagnostic(self):
        original = Host.log_boundary

        def boundary(host):
            if host.world.reachable:
                raise LogBoundaryError("synthetic missing Widget marker")
            return original(host)

        artifacts = {}
        with patch.object(Host, "log_boundary", boundary):
            result = self.outcome("flow", widget_artifacts=artifacts)
        self.assertEqual((result["status"], result["reason"]), ("passed", None))
        self.assertEqual(artifacts["widget-reload.log"].count("synthetic missing Widget marker"), 2)
        self.assertEqual({name for name in artifacts if name.startswith("widget-reload")}, {"widget-reload.log"})

    def test_flow_fails_when_restarted_app_exits_after_registration(self):
        original = Host.widget_reload_log
        for automatic, stage in ((False, "正常替换并重启后"), (True, "退出安装后首次启动")):
            with self.subTest(automatic=automatic):
                stopped = []

                def exit_during_diagnostic(host, start, pid, timeout):
                    raw = original(host, start, pid, timeout)
                    if (host.world.preferences.get("SUAutomaticallyUpdate") == "1") == automatic:
                        stopped.append(pid)
                        host.world.stop_app()
                    return raw

                with patch.object(Host, "widget_reload_log", exit_during_diagnostic):
                    result = self.outcome("flow")
                self.assertEqual(result["status"], "failed")
                pid, = stopped
                self.assertIn(f"{stage}：新版 App {pid} 没有保持运行", result["reason"])
                self.assertTrue(any(step["step"] == f"{stage}：新版扩展已注册" for step in result["steps"]))

    def test_flow_retains_widget_diagnostic_after_last_query_times_out(self):
        original = Host.widget_reload_log

        def slow_query(host, start, pid, timeout):
            if timeout < 6:
                host.world.sleep(timeout)
                raise subprocess.TimeoutExpired(["/usr/bin/log", "show"], timeout)
            host.world.sleep(6)
            return original(host, start, pid, timeout)

        artifacts = {}
        with patch.object(Host, "widget_reload_log", slow_query):
            result = self.outcome("flow", widget_artifacts=artifacts, widget_service_log=WIDGET_IGNORE_LOG)
        self.assertEqual((result["status"], result["reason"]), ("passed", None))
        diagnostic = [step["measured"] for step in result["steps"] if "Widget 刷新日志" in step["step"]]
        self.assertEqual(len(diagnostic), 2)
        for details in diagnostic:
            self.assertEqual(details["分类"], "negative")
            self.assertIn("TimeoutExpired", details["末次查询错误"])
            self.assertIn(WIDGET_IGNORE_LOG, artifacts[details["原始日志"]])
        self.assertEqual(artifacts["widget-reload.log"].count("末次查询错误"), 2)

    def test_flow_widget_registration_is_required_after_both_restarts(self):
        for fault, reason in (
            ("unregistered", "正常替换并重启后：系统登记的扩展不是新版"),
            ("unregistered_after_auto_restart", "退出安装后首次启动：系统登记的扩展不是新版"),
        ):
            with self.subTest(fault=fault):
                result = self.outcome("flow", no_reload=True, **{fault: True})
                self.assertEqual(result["status"], "failed")
                self.assertIn(reason, result["reason"])

    def test_flow_waits_through_temporary_post_restart_registration_errors(self):
        calls = []

        def temporary_failure(world):
            calls.append(world.now)
            return "命令失败：pluginkit：connection interrupted" if world.now - calls[0] < 4 else None

        result = self.outcome("flow", widget_registration_failure=temporary_failure)
        self.assertEqual((result["status"], result["reason"]), ("passed", None))
        self.assertGreaterEqual(calls[-1] - calls[0], 4)

    def test_flow_reports_persistent_post_restart_registration_errors_after_the_wait(self):
        path = "/Applications/Other.app/Contents/PlugIns/AgentDeckWidget.appex"
        calls = []

        def persistent_failure(world):
            calls.append(world.now)
            return ("命令失败：pluginkit：connection interrupted" if len(calls) == 1
                    else f"Widget registrations outside this job: {path}")

        result = self.outcome("flow", widget_registration_failure=persistent_failure)
        self.assertEqual(result["status"], "failed")
        self.assertIn("系统登记的扩展不是新版", result["reason"])
        self.assertIn(path, result["reason"])
        self.assertAlmostEqual(calls[-1] - calls[0], acceptance.REGISTRATION_SECONDS)

    def test_flow_without_prelaunch_registration_preserves_all_three_raw_queries(self):
        artifacts = {}
        result = self.outcome("flow", unregistered_before_restart=True, widget_artifacts=artifacts)
        self.assertEqual((result["status"], result["reason"]), ("passed", None))
        step, = [s["measured"] for s in result["steps"] if acceptance.REGISTERED_BEFORE in s["measured"]]
        self.assertEqual(step[acceptance.REGISTERED_BEFORE], "无登记")
        for name, expected in (("before-replacement", f"({acceptance.OLD_VERSION})"),
                               ("before-first-launch", "(no matches)"),
                               ("after-first-launch", f"({acceptance.NEW_VERSION})")):
            artifact = f"widget-registration-{name}.txt"
            self.assertIn(artifact, artifacts)
            self.assertIn(expected, artifacts[artifact])

    def test_flow_requires_successfully_recorded_prelaunch_query(self):
        stem = "widget-registration-before-first-launch"
        for fault, code, detail in (("exit", 3, "退出码 3"), ("parse", 0, "could not determine"),
                                    ("artifact", 0, "无法保存 Widget 登记查询证据")):
            with self.subTest(fault=fault):
                artifacts = {}
                result = self.outcome("flow", prelaunch_query_fault=fault, widget_artifacts=artifacts)
                self.assertEqual(result["status"], "failed")
                self.assertIn("首次重启前", result["reason"])
                self.assertIn(detail, result["reason"])
                query = json.loads(artifacts.get(stem + ".query.json", "{}"))
                stdout = "Path=/Applications/Other.app/Widget.appex\n" if fault == "parse" else "(no matches)\n"
                self.assertEqual(query, {"exit": code, "stdout": stdout, "stderr": "synthetic pluginkit diagnostic\n"})
                self.assertEqual(artifacts.get(stem + ".stderr.txt"), query["stderr"])
                self.assertEqual(artifacts.get(stem + ".txt"), None if fault == "artifact" else query["stdout"])
                self.assertNotIn("widget-registration-after-first-launch.txt", artifacts)

    def test_flow_rejects_a_pathless_widget_block_without_requiring_unique_prelaunch_registration(self):
        widget = acceptance.WIDGET_ID
        path = "/simulated/AgentDeck.app/Contents/PlugIns/AgentDeckWidget.appex"
        complete = f"  {widget}(0.11.2)\n    Path = {path}\n    UUID = present\n"
        incomplete = f"  {widget}(0.11.0)\n    UUID = missing-path\n"
        original = Host.widget_registration_text

        for snapshot, expected in ((complete + incomplete, "failed"), (incomplete + complete, "failed"),
                                   (incomplete, "failed"), (complete + complete, "passed")):
            with self.subTest(snapshot=snapshot):
                def query(host, artifact=None):
                    if artifact == "widget-registration-before-first-launch.txt":
                        (host.work / "evidence" / artifact).write_text(snapshot)
                        return snapshot
                    return original(host, artifact)

                with patch.object(Host, "widget_registration_text", query):
                    result = self.outcome("flow")
                self.assertEqual(result["status"], expected, result["reason"])
                if expected == "failed":
                    self.assertIn("could not determine Widget registration paths", result["reason"])

    def test_flow_rejects_foreign_registration_before_first_launch(self):
        artifacts = {}
        path = "/Applications/Other.app/Contents/PlugIns/AgentDeckWidget.appex"
        result = self.outcome("flow", foreign_before_restart=True, widget_artifacts=artifacts)
        self.assertEqual(result["status"], "failed")
        self.assertIn(path, result["reason"])
        self.assertIn(path, artifacts["widget-registration-before-first-launch.txt"])
        self.assertNotIn("widget-registration-after-first-launch.txt", artifacts)

    def test_a_scenario_without_any_request_has_no_control(self):
        original = acceptance.RUNNERS["flow"]
        acceptance.RUNNERS["flow"] = lambda _: None
        try:
            self.assertIn("缺少正向对照", str(self.outcome("flow")["reason"]))
        finally:
            acceptance.RUNNERS["flow"] = original

    def test_a7_is_not_executed_while_its_own_part_is_unfinished(self):
        original = acceptance.a7_missing
        try:
            for missing, reason in (([], "验收脚本尚未完成"), (["H1"], "GT4-impl 未成立")):
                acceptance.a7_missing = lambda missing=missing: missing
                with self.subTest(missing):
                    result = self.outcome("a7")
                    self.assertEqual(result["status"], "not_executed")
                    self.assertIn(reason, result["reason"])
        finally:
            acceptance.a7_missing = original

    def test_a7_without_t4_is_not_executed_and_never_passes(self):
        with tempfile.TemporaryDirectory() as root:
            source = Path(root) / "apps/macos/AgentDeckApp/AgentDeckApp.swift"
            source.parent.mkdir(parents=True)
            source.write_text("applicationWillTerminate")
            self.assertEqual(len(acceptance.a7_missing(Path(root))), 2)
            source.write_text("func applicationShouldTerminate")
            (Path(root) / "scripts").mkdir()
            (Path(root) / "scripts/test-resident.sh").touch()
            self.assertEqual(acceptance.a7_missing(Path(root)), [])
        skipped = {"scenario": "a7", "status": "not_executed", "reason": "x", "steps": []}
        passed = {"scenario": "flow", "status": "passed", "reason": None, "steps": []}
        self.assertEqual(acceptance.exit_status([passed, skipped], None), 0)
        self.assertEqual(acceptance.exit_status([skipped], "a7"), 1)
        self.assertEqual(acceptance.exit_status([skipped], None), 1)
        self.assertEqual(acceptance.exit_status([], None), 1)
        self.assertIn("未执行", acceptance.render_results([skipped]))

    def test_cli_results_outside_h4_are_not_accepted(self):
        self.assertEqual(acceptance.classify_cli(0, "", False), "ok")
        self.assertEqual(acceptance.classify_cli(None, "", True), "path_missing")
        refused = '{"code":"state_ownership_refused","reason":"receipt_missing"}'
        self.assertEqual(acceptance.classify_cli(1, refused, False), "ownership_refused_during_window")
        self.assertIsNone(acceptance.classify_cli(1, '{"code":"state_ownership_refused","reason":"owned_by_other"}', False))
        self.assertIsNone(acceptance.classify_cli(1, '{"code":"state_busy"}', False))


class RefusalTests(unittest.TestCase):
    def test_every_command_refuses_outside_a_hosted_runner(self):
        for environment in ({}, {**HOSTED, "RUNNER_ENVIRONMENT": "self-hosted"}, {**HOSTED, "GITHUB_ACTIONS": "1"},
                            {"GITHUB_ACTIONS": "true"}):
            with tempfile.TemporaryDirectory() as directory, contextlib.redirect_stderr(io.StringIO()) as errors:
                work = Path(directory) / "work"
                for command in ("run", "rehearse"):
                    self.assertEqual(acceptance.main([command, "--work-dir", str(work)], environment), 3)
                self.assertFalse(work.exists())
                self.assertIn("no override", errors.getvalue())


class ObservationTests(unittest.TestCase):
    def test_both_http_services_bind_only_loopback_without_reverse_dns(self):
        with patch.object(socket, "getfqdn", return_value="reverse-dns-was-called") as reverse:
            feed = acceptance.Feed("/unused", 0)
            feed.start()
            try:
                bridge = acceptance.Bridge()
                try:
                    self.assertEqual([s.socket.getsockname()[0] for s in feed.servers], ["127.0.0.1", "::1"])
                    self.assertEqual(bridge.server.socket.getsockname()[0], "127.0.0.1")
                    self.assertTrue(all(s.socket.getsockname()[1] == feed.port for s in feed.servers))
                    reverse.assert_not_called()
                finally:
                    bridge.close()
            finally:
                feed.stop()

    def test_unrelated_sparkle_processes_are_neither_evidence_nor_cleanup_targets(self):
        host = acceptance.Host("/unused", "/candidate/AgentDeck.app")
        world = World()
        ctx = acceptance.Context("/unused", SimulatedFeed(world), None, host, clock=world)
        others = [{"pid": pid, "ppid": 1, "uid": uid, "path": "/other/" + name}
                  for pid, uid, name in [(81, os.getuid(), "Updater"), (82, os.getuid(), "Autoupdate"), (83, 0, "Autoupdate")]]
        host.processes = lambda: others
        signals = []
        host.signal = signals.append
        host.log = lambda *_: others
        self.assertEqual(host.sparkle_log(0), [])
        self.assertEqual(host.updaters(), [])
        ctx.quit_if_running()
        self.assertEqual(signals, [])
        packets = acceptance.parse_packets("\n".join(
            f"1000.1 (proc {Path(p['path']).name}:{p['pid']}, out) IP 192.168.1.5.50900 > 93.184.216.34.443: Flags [S], seq 1, length 0"
            for p in others))
        self.assertEqual(acceptance.outside_targets(packets, set()), [])
        self.assertTrue(acceptance.outside_targets(packets, {81}))
        own = dict(others[2], pid=84, path="/candidate/AgentDeck.app/Contents/Frameworks/Sparkle.framework/Autoupdate")
        others.append(own)
        self.assertEqual(host.updaters(), [own])
        self.assertEqual(host.sparkle_log(0), [own])
        with self.assertRaisesRegex(Failure, "安装器没有退出"):
            ctx.quit_if_running()
        others.append(dict(own, pid=85, path="/candidate/AgentDeck.app/Contents/MacOS/AgentDeck"))
        with self.assertRaisesRegex(Failure, "拒绝结束本场景未启动的 App"):
            ctx.quit_if_running()
        self.assertEqual(signals, [])

    def test_sampling_keeps_installers_and_unregistered_app_descendants_in_the_network_verdict(self):
        host = acceptance.Host("/unused", "/candidate/AgentDeck.app")
        ctx = acceptance.Context("/unused", None, None, host)
        # First only an installer remains after the old App exits. Next the
        # new App and its short-lived child appear before registration.
        snapshots = [
            [(81, 1, "/candidate/AgentDeck.app/Contents/Frameworks/Sparkle.framework/Autoupdate"), (82, 81, "/child")],
            [(83, 1, "/candidate/AgentDeck.app/Contents/MacOS/AgentDeck"), (84, 83, "/child")],
            [(85, 1, "/other/Autoupdate")],
        ]
        index = 0

        def processes():
            return [{"pid": pid, "ppid": parent, "uid": 501, "path": path} for pid, parent, path in snapshots[index]]

        def next_sample(_):
            nonlocal index
            index += 1

        host.processes = processes
        ctx.sampler_stop = SimpleNamespace(is_set=lambda: index >= len(snapshots), wait=next_sample)
        ctx.sample_processes()
        self.assertEqual(ctx.processes, [])
        self.assertEqual(ctx.pids, {81, 82, 83, 84})
        for pid, name in [(81, "Autoupdate"), (82, "InstallerChild"), (84, "AppChild"), (85, "Autoupdate")]:
            with self.subTest(pid=pid):
                packet = acceptance.parse_packets(
                    f"1000.5 (proc {name}:{pid}, out) IP 192.168.1.5.50900 > 93.184.216.34.443: Flags [.], length 0")
                self.assertEqual(acceptance.outside_targets(packet, ctx.pids), ["93.184.216.34:443"] if pid != 85 else [])

    CAPTURE = "\n".join([
        "1700000000.100000 (proc AgentDeck:501, svc BE, out) IP 127.0.0.1.50000 > 127.0.0.1.8000: Flags [S], seq 1, length 0",
        "1700000000.200000 (proc AgentDeck:501, out) IP6 ::1.50001 > ::1.8000: Flags [S], seq 1, length 0",
        "1700000000.300000 (proc curl:777, svc BE, out) IP 192.168.1.5.50002 > 140.82.112.3.443: Flags [S], seq 1, length 0",
        "1700000000.400000 (proc mDNSResponder:300, eproc agentdeck:888, out) IP 192.168.1.5.5353 > 192.168.1.1.53: 1+ A? example.com. (29)",
        "1700000000.500000 (proc AgentDeck:501, in) IP 140.82.112.3.443 > 192.168.1.5.50009: Flags [.], length 0",
        "1700000000.600000 IP6 fe80::1.5353 > ff02::fb.5353: 0 PTR (QM)? _x._tcp.local. (40)",
        "not a packet",
    ])

    def test_packets_are_attributed_by_process_and_effective_process(self):
        packets = acceptance.parse_packets(self.CAPTURE)
        self.assertEqual(len(packets), 6)
        at = 1700000000

        def seen(port, pid, client="127.0.0.1", time=at + 0.1, start=at, end=None, server=None, served=8000):
            request = {"client": client, "client_port": port, "server": server or client, "server_port": served, "time": time}
            return not acceptance.unattributed_requests(packets, [request], [{"pid": pid, "start": start, "end": end}])
        self.assertTrue(seen(50000, 501))
        self.assertTrue(seen(50001, 501, client="::1"))
        self.assertTrue(seen(50000, 501, end=at + 0.1))
        for missed in (dict(port=50000, pid=777), dict(port=50003, pid=501), dict(port=50002, pid=777),
                       # A server that is not where the packet went, by address or port.
                       dict(port=50000, pid=501, server="127.0.0.2"), dict(port=50000, pid=501, served=8001),
                       # Another address, another moment, and a PID before and after its process.
                       dict(port=50000, pid=501, client="127.0.0.3", server="127.0.0.1"), dict(port=50000, pid=501, time=at + 9),
                       dict(port=50000, pid=501, start=at + 0.2), dict(port=50000, pid=501, end=at + 0.05)):
            with self.subTest(missed):
                self.assertFalse(seen(**missed))
        self.assertEqual(acceptance.outside_targets(packets, {777}, set()), ["140.82.112.3:443"])
        self.assertEqual(acceptance.outside_targets(packets, {501}, set()), [])
        # A helper that is already gone is still recognised by name.
        self.assertEqual(acceptance.outside_targets(packets, set()), ["192.168.1.1:53"])

    def test_lines_and_flows_that_cannot_be_attributed_are_failures(self):
        with self.assertRaisesRegex(Failure, "无法解读"):
            acceptance.parse_packets("1700000000.1 (proc AgentDeck:501, out) IP truncated-ip - 9 bytes missing")

        def line(detail, source=50, target=443, meta="svc BE, out", at=1700000001.0, ends=("192.168.1.5", "1.2.3.4"), ip="IP"):
            return f"{at} ({meta}) {ip} {ends[0]}.{source} > {ends[1]}.{target}: {detail}"

        def flows(*lines, pids=()):
            return acceptance.ownerless_flows(acceptance.parse_packets("\n".join(lines)), set(pids))
        syn, there = "Flags [S], seq 1", ["1.2.3.4:443"]
        # A SYN without ACK opens a connection, whatever else is set.
        for flags in ("S", "SEW", "SE", "SW", "SP"):
            with self.subTest(flags):
                self.assertEqual(flows(line(f"Flags [{flags}], seq 1")), there)
        for flags in ("S.", "S.E", ".", "R", "F.", "P.", "none"):
            with self.subTest(flags):
                self.assertEqual(flows(line(f"Flags [{flags}], seq 1")), [])
        self.assertEqual(flows(line("UDP, length 9")), there)
        # Without a direction either end can be the remote one; inbound is not ours.
        self.assertEqual(flows(line(syn, meta="svc BE")), ["1.2.3.4:443（方向未知）"])
        self.assertEqual(flows(line(syn, meta="svc BE", ends=("1.2.3.4", "127.0.0.1"))), ["127.0.0.1:443（方向未知）"])
        self.assertEqual(flows(line(syn, meta="svc BE, in")), [])
        self.assertEqual(flows(line(syn, ends=("127.0.0.1", "127.0.0.1"))), [])
        # Somebody else's flow is excused only near the packet that names them.
        known = line("Flags [.], ack 1", meta="proc curl:7, out")
        self.assertEqual(flows(known, line(syn)), [])
        self.assertEqual(flows(known, line(syn, source=51)), there)
        self.assertEqual(flows(known, line(syn, at=1700000090.0)), there)
        self.assertEqual(flows(known, line(syn), pids={7}), there)
        # Nor by the same ports of the other protocol, nor by a proxy that names nobody.
        self.assertEqual(flows(known, line("UDP, length 9")), there)
        self.assertEqual(flows(line("UDP, length 9", meta="proc curl:7, out"), line(syn)), there)
        self.assertEqual(flows(line("UDP, length 9", meta="proc curl:7, out"), line("UDP, length 9")), [])
        self.assertEqual(flows(line("UDP, length 9", meta="proc mDNSResponder:7, out"), line("UDP, length 9")), there)
        self.assertEqual(flows(line("UDP, length 9", meta="proc mDNSResponder:7, eproc curl:8, out"), line("UDP, length 9")), [])
        self.assertEqual(flows(line("Flags [.], ack 1", meta="proc AgentDeck:7, out"), line(syn)), there)
        # DHCP is excused by protocol, both ports, and content, not by a port.
        self.assertEqual(flows(line("BOOTP/DHCP, Request from 1:2:3", 68, 67), line("dhcp6 solicit (xid=1)", 546, 547)), [])
        for other in (line(syn, 68, 67), line("UDP, length 9", 68, 67), line("BOOTP/DHCP, Request", 50, 67),
                      line("BOOTP/DHCP, Reply", 68, 67), line(syn, 546, 547), line("UDP, length 9", 546, 547),
                      line("dhcp6 solicit", 50, 547), line("dhcp6 solicit", 68, 67)):
            with self.subTest(other):
                self.assertEqual(len(flows(other)), 1)
        self.assertEqual(len(flows(line("BOOTP/DHCP, Request", 68, 67, meta="proc AgentDeck:7, out"))), 0)
        self.assertEqual(acceptance.outside_targets(acceptance.parse_packets(
            line("BOOTP/DHCP, Request", 68, 67, meta="proc AgentDeck:7, out")), set()), ["1.2.3.4:67"])

    def test_requests_outside_the_approved_scope_are_reported(self):
        archive = "AgentDeck_v0.11.2_universal.zip"

        def request(path="/appcast.xml", method="GET", agent=AGENT, **headers):
            return {"method": method, "path": path, "headers": [["User-Agent", agent], *([k, v] for k, v in headers.items())]}

        private = {"用户名": "runner", "主目录": "/Users/runner"}
        self.assertEqual(acceptance.request_violations(
            [request(), request(f"/{archive}", Accept="*/*")], archive, private), [])
        for bad in (request("/appcast.xml?osVersion=26.0"), request("/notes.html"), request(method="POST"),
                    request(agent="AgentDeck"), request(Accept="runner"), request(Cookie="a=b")):
            self.assertTrue(acceptance.request_violations([bad], archive, private), bad)
        with self.assertRaises(Failure):
            acceptance.split_requests([request("/notes.html")])

    def test_feed_serves_its_variant_records_requests_and_becomes_unreachable(self):
        with tempfile.TemporaryDirectory() as root:
            for variant in ("good", "bad-code"):
                (Path(root) / variant).mkdir()
                (Path(root) / variant / "appcast.xml").write_text(variant)
            feed = acceptance.Feed(root, 0)
            feed.start()
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            fetch = lambda host, name="appcast.xml": opener.open(f"http://{host}:{feed.port}/{name}", timeout=5).read()
            try:
                self.assertEqual(fetch("127.0.0.1"), b"good")
                feed.variant = "bad-code"
                self.assertEqual(fetch("[::1]"), b"bad-code")
                for missing in ("../good/appcast.xml", "other.xml"):
                    with self.assertRaises(urllib.error.HTTPError) as refused:
                        fetch("127.0.0.1", missing)
                    refused.exception.close()
                self.assertEqual(len(feed.since(0)), 4)
                # Both ends as the server saw them, for either loopback family.
                self.assertEqual([(r["client"], r["server"], r["server_port"]) for r in feed.since(0)[:2]],
                                 [("127.0.0.1", "127.0.0.1", feed.port), ("::1", "::1", feed.port)])
                # The answer reaches the client before the record is closed.
                acceptance.wait_for(lambda: [bool(r["completed"]) for r in feed.since(0)] == [True, True, False, False], 5, "completed")
            finally:
                feed.stop()
            with self.assertRaises(urllib.error.URLError):
                fetch("127.0.0.1")


    def test_an_interrupted_download_is_not_a_download(self):
        with tempfile.TemporaryDirectory() as root:
            (Path(root) / "good").mkdir()
            (Path(root) / "good/a.zip").write_bytes(bytes(32 << 20))
            feed = acceptance.Feed(root, 0)
            feed.start()
            try:
                for read_all in (False, True):
                    with socket.create_connection(("127.0.0.1", feed.port), 5) as client:
                        client.sendall(b"GET /a.zip HTTP/1.0\r\n\r\n")
                        while client.recv(1 << 20) and read_all:
                            pass
                acceptance.wait_for(lambda: len(acceptance.downloads(feed.since(0))) == 1, 5, "one complete download")
                self.assertEqual(len(feed.since(0)), 2)
            finally:
                feed.stop()


class CaptureTests(unittest.TestCase):
    """The real Capture with stand-ins for sudo and tcpdump."""

    END = "3 packets captured\n9 packets received by filter\n{} packets dropped by kernel\n"

    def capture(self, directory, reads=((0, "", ""),), status=0, end=END.format(0), dies=False):
        reads, state = reads if callable(reads) else list(reads), SimpleNamespace(pid=1, returncode=None)
        path = Path(directory) / "x.pcapng"

        def popen(command, stdout, **_):
            path.touch()
            stdout.write(b"tcpdump: listening on pktap\n")
            stdout.flush()
            if dies:
                state.returncode = 1
            return state

        def run(command, **_):
            if command == ["sudo", "--version"]:
                return subprocess.CompletedProcess(command, 0, "Sudo version fixture\nsecond line\n", "")
            if "kill" in command:
                # Model non-pty sudo ignoring SIGINT on macOS. SIGKILL only
                # kills sudo, so tcpdump never reports a clean shutdown.
                if command[-2] == "-TERM":
                    with path.with_suffix(".log").open("ab") as log:
                        log.write(end.encode())
                    state.returncode = status
                elif command[-2] == "-KILL":
                    state.returncode = -signal.SIGKILL
                return subprocess.CompletedProcess(command, 0)
            code, out, err = reads() if callable(reads) else reads.pop(0) if len(reads) > 1 else reads[0]
            return subprocess.CompletedProcess(command, code, out, err)

        def wait(timeout=None):
            if state.returncode is None:
                raise subprocess.TimeoutExpired("sudo", timeout)
            return state.returncode

        state.poll = lambda: state.returncode
        state.wait = wait
        return acceptance.Capture(path, run, popen, lambda _: None)

    def test_capture_stops_through_sudo_without_forced_kill(self):
        with tempfile.TemporaryDirectory() as directory:
            with self.capture(directory) as capture:
                capture.stop()
                self.assertEqual(capture.process.returncode, 0)
                self.assertIn(self.END.format(0), capture.path.with_suffix(".log").read_text())

    def test_capture_drains_tail_batch_before_stopping(self):
        line = ObservationTests.CAPTURE.splitlines()[0]
        with tempfile.TemporaryDirectory() as directory:
            elapsed = 0

            def pause(seconds):
                nonlocal elapsed
                self.assertIsNone(capture.process.poll())
                elapsed += seconds

            # The final batch remains in libpcap until the one-second read.
            # A normal exit with zero kernel drops does not report this loss.
            with self.capture(directory, lambda: (0, line if elapsed >= 1 else "", "")) as capture:
                capture.pause = pause
                self.assertEqual(len(capture.finish()), 1)

            with self.capture(directory) as capture:
                capture.pause = lambda _: setattr(capture.process, "returncode", 0)
                with self.assertRaisesRegex(Failure, "收尾等待期间退出"):
                    capture.finish()

    def test_capture_reports_stop_diagnostics_even_on_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            with self.capture(directory, status=1) as capture, contextlib.redirect_stdout(io.StringIO()) as output:
                with self.assertRaisesRegex(Failure, "没有正常结束"):
                    capture.finish()
            self.assertRegex(output.getvalue(), r"tcpdump stop: \d+\.\d{3}s")
            self.assertIn("sudo: Sudo version fixture", output.getvalue())
            self.assertIn("0 packets dropped by kernel", output.getvalue())

    def test_an_incomplete_or_unreadable_capture_is_never_empty(self):
        line = ObservationTests.CAPTURE.splitlines()[0]
        with tempfile.TemporaryDirectory() as directory:
            with self.capture(directory, [(0, line, "")]) as capture:
                self.assertEqual(len(capture.finish()), 1)
            for reason, options in (
                    ("读取抓包失败", {"reads": [(1, "", "bad dump file format")]}),
                    ("读取抓包失败", {"reads": [(1, line, "truncated dump file")]}),
                    ("已经退出", {"dies": True}),
                    ("没有正常结束", {"status": 1}),
                    ("没有给出丢包统计", {"end": ""}),
                    ("丢失了 4 个包", {"end": self.END.format(4)})):
                with self.subTest(reason=reason, options=options), self.assertRaisesRegex(Failure, reason):
                    with self.capture(directory, **options) as capture:
                        capture.finish()
            # A block that is still being written is read again, for a while.
            with self.capture(directory, [(1, "", "truncated dump file"), (0, line, "")]) as capture:
                self.assertEqual(len(capture.packets()), 1)

    def test_a_failed_read_fails_every_scenario_that_runs_alone(self):
        for name in ("flow", "reject", "failure", "authorization"):
            with self.subTest(name), tempfile.TemporaryDirectory() as directory:
                with self.capture(directory, [(1, "", "permission denied")]) as capture:
                    result = ScenarioTests.outcome(self, name, capture=capture)
                self.assertEqual(result["status"], "failed")
                self.assertIn("读取抓包失败", result["reason"])
                with self.capture(directory) as capture:
                    result = ScenarioTests.outcome(self, name, capture=capture)
                self.assertIn("零出站结论不成立", result["reason"])


class ControlTests(unittest.TestCase):
    """prove_capture with the real Capture and stand-ins for curl and tcpdump."""

    def prove(self, local=None, outside=None, requests=1, completed=True, exits=(0, 0), peer="140.82.112.3", final=True):
        """`local` and `outside` replace what the capture shows of each curl."""
        feed = SimpleNamespace(port=8000, lock=threading.Lock(), requests=[])
        feed.since = lambda start: [r for r in feed.requests if r["time"] >= start]
        shown, started = [], []

        def popen(command, **_):
            is_local, pid, port, now = "localhost" in command[-1], 700 + len(started), 50000 + len(started), time.time()
            started.append(command)
            if is_local:
                feed.requests += [{"time": now, "client": "127.0.0.1", "client_port": port, "server": "127.0.0.1", "server_port": 8000,
                                   "completed": now if completed else None}] * requests
            own, target, line = ("127.0.0.1", ("127.0.0.1", 8000), local) if is_local else ("192.168.1.5", (peer, 443), outside)
            line = line or "{now:.6f} (proc curl:{pid}, out) IP {own}.{port} > {to}.{at}: Flags [SEW], seq 1, length 0"
            shown.append(line.format(now=now, early=now - 100, pid=pid, other=pid + 50, own=own, port=port, to=target[0], at=target[1]))
            return SimpleNamespace(pid=pid, returncode=exits[len(started) - 1],
                                   communicate=lambda timeout: (f"{target[0]} {target[1]} {own} {port}", None))

        original = acceptance.wait_for
        # One attempt: the stand-in capture does not change while it is polled.
        acceptance.wait_for = lambda predicate, _, message, **__: original(predicate, 0, message)
        try:
            with tempfile.TemporaryDirectory() as work:
                (Path(work) / "control.pcapng").touch()
                capture = CaptureTests.capture(CaptureTests(), work, lambda: (
                    0, "\n".join(shown if final or capture.process.poll() is None else shown[:1]), ""))
                acceptance.prove_capture(work, feed, capture, popen)
                self.assertEqual((len(started), feed.requests), (2, []))
        finally:
            acceptance.wait_for = original

    def test_both_controls_are_needed(self):
        self.prove()
        packet = "{now:.6f} (proc curl:{pid}, out) IP {own}.{port} > {to}.{at}: Flags [S], seq 1"
        lookup = "{now:.6f} (proc curl:{pid}, out) IP {own}.5353 > 192.168.1.1.53: 1+ A? github.com. (28)"
        for reason, options in (
                ("curl 退出码 22", {"exits": (22, 0)}),
                ("curl 退出码 6", {"exits": (0, 6)}),
                ("没有恰好完成一次", {"requests": 0}),
                ("没有恰好完成一次", {"requests": 2}),
                ("没有恰好完成一次", {"completed": False}),
                ("不能归因回环请求", {"local": lookup}),
                ("不能归因回环请求", {"local": packet.replace("{pid}", "{other}")}),
                ("不能归因回环请求", {"local": packet.replace("proc curl:{pid}, ", "")}),
                ("不能归因回环请求", {"local": packet.replace("{to}", "127.0.0.2")}),
                ("不能归因回环请求", {"local": packet.replace("{at}", "8001")}),
                ("不能归因回环请求", {"local": packet.replace("Flags [S], seq 1", "UDP, length 9")}),
                ("连到了本机", {"peer": "127.0.0.1"}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("Flags [S], seq 1", "UDP, length 9")}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("{own}", "192.168.1.6")}),
                ("抓不到已知的非回环连接", {"outside": lookup}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("{pid}", "{other}")}),
                ("抓不到已知的非回环连接", {"outside": packet.replace(", out", ", in")}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("{to}", "140.82.112.4")}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("{at}", "80")}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("{port}", "49999")}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("[S]", "[.]")}),
                ("抓不到已知的非回环连接", {"outside": packet.replace("{now:.6f}", "{early:.6f}")}),
                ("最终的抓包里没有非回环对照", {"final": False})):
            with self.subTest(reason=reason, options=options), self.assertRaisesRegex(Failure, reason):
                self.prove(**options)


class RunTests(unittest.TestCase):
    """command_run with stand-ins for the controls and the scenarios."""

    def results(self, prove=lambda *_: None, broken=None, proxy_control=lambda *_: None):
        def run_with_ui(name, *_):
            if name == "reject" and broken:
                raise broken
            if name == "a7":
                return {"scenario": name, "status": "not_executed", "reason": "T4 未装配", "steps": []}
            return {"scenario": name, "status": "passed", "reason": None, "steps": []}
        original = acceptance.prove_capture, acceptance.run_with_ui
        with tempfile.TemporaryDirectory() as work, contextlib.redirect_stdout(io.StringIO()):
            build = dict.fromkeys(("commit", "team", "xcode", "sparkle", "old_build", "new_build", "old_sha256", "new_sha256"), "V")
            (Path(work) / "build.json").write_text(json.dumps({**build, "port": "0"}))
            acceptance.prove_capture, acceptance.run_with_ui = prove, run_with_ui
            try:
                with patch.object(acceptance, "prove_proxy_attribution", side_effect=proxy_control):
                    status = acceptance.command_run(SimpleNamespace(work_dir=work, scenario=None))
            except Interrupted:
                status = "interrupted"
            finally:
                acceptance.prove_capture, acceptance.run_with_ui = original
            self.assertTrue((Path(work) / "evidence/summary.md").is_file())
            return status, {r["scenario"]: r["status"] for r in json.loads((Path(work) / "evidence/results.json").read_text())}

    def test_missing_proxy_attribution_blocks_acceptance_before_scenarios(self):
        def refuse(*_):
            raise Failure("synthetic missing eproc control")
        status, results = self.results(proxy_control=refuse)
        self.assertEqual((status, set(results.values()), len(results)), (1, {"not_executed"}, len(acceptance.SCENARIOS)))

    def test_shared_resolver_control_checks_its_packet_and_helper(self):
        expected = {"origin": "eproc resolver-control:777, ", "time": 1000.5, "port": 53,
                    "path": "/usr/sbin/mDNSResponder", "exit_code": 0, "app": None}
        for changes, reason in (
            ({}, None),
            ({"origin": ""}, "未观察到"),
            ({"origin": "eproc :, "}, "未观察到"),
            ({"origin": "eproc resolver-control:778, "}, "未观察到"),
            ({"extra": "AAAA"}, "1/2 条"),
            ({"extra": "Type65"}, "1/2 条"),
            ({"extra": "Type65", "extra_origin": "eproc resolver-control:778, "}, "1/2 条"),
            ({"extra": "Type65", "extra_origin": "eproc resolver-control:777, "}, None),
            ({"extra": "AAAA", "extra_direction": "in"}, None),
            ({"extra": "AAAA", "extra_meta": "svc fixture-private-host, out"}, "1/2 条"),
            ({"extra": "Type65", "extra_meta": "proc mDNSResponder:300, eproc resolver-control:777"}, "1/2 条"),
            ({"time": 1000.125}, "未观察到"),
            ({"time": 1001.5}, "未观察到"),
            ({"unrelated": True}, "未观察到"),
            ({"port": 5353}, "未观察到"),
            ({"path": "/usr/local/sbin/mDNSResponder"}, "未观察到"),
            ({"exit_code": 7}, "对照助手失败"),
            ({"app": 501}, "没有已启动的 App"),
        ):
            with self.subTest(changes=changes), tempfile.TemporaryDirectory() as directory:
                case = expected | changes
                clock = World(proxy_executables=[(300, 900, case["path"])])
                clock.app = case["app"]
                work = Path(directory)
                (work / "evidence").mkdir()
                capture = MagicMock()
                capture.__enter__.return_value = capture

                def launch(command, **_):
                    self.assertEqual(Path(command[0]).name, "resolver-control")
                    name = "unrelated.example.com" if case.get("unrelated") else command[1]

                    def communicate(timeout):
                        clock.sleep(1)
                        lines = [(f'{case["time"]} (proc mDNSResponder:300, {case["origin"]}out) '
                                  f'IP 192.168.1.2.50000 > 192.168.1.1.{case["port"]}: 1+ A? {name}. (70)')]
                        if query_type := case.get("extra"):
                            eproc = case.get("extra_origin", "")
                            direction = case.get("extra_direction", "out")
                            meta = case.get("extra_meta", f"proc mDNSResponder:300, {eproc}{direction}")
                            lines.append(f"1000.6 ({meta}) "
                                         f"IP 192.168.1.2.50000 > 192.168.1.1.53: 1+ {query_type}? {name}. (70)")

                        def finish():
                            self.assertEqual(clock.now, 1001.25)
                            clock.sleep(2)
                            return acceptance.parse_packets("\n".join(lines))
                        capture.finish.side_effect = finish
                        return None, "synthetic status"

                    return contextlib.nullcontext(SimpleNamespace(pid=777, returncode=case["exit_code"], communicate=communicate))

                def invoke():
                    with patch.object(acceptance, "private_values", return_value={"fixture": "fixture-private-host"}):
                        return acceptance.prove_proxy_attribution(work, Host(clock), capture_factory=factory,
                                                                  popen=launch, clock=clock)

                def open_capture(*_, **__):
                    clock.sleep(0.25)
                    return capture
                factory = Mock(side_effect=open_capture)
                if reason:
                    with self.assertRaisesRegex(Failure, reason):
                        invoke()
                else:
                    outcome = invoke()
                    self.assertEqual(outcome["status"], "passed")
                    self.assertEqual(clock.now, 1003.25)
                    count = 2 if case.get("extra_origin") else 1
                    self.assertEqual((outcome["query_count"], outcome["attributed_query_count"]), (count, count))
                if reason == "1/2 条":
                    saved = json.loads((work / "evidence/proxy-control.json").read_text())
                    self.assertEqual((saved["status"], saved["query_count"], saved["attributed_query_count"]),
                                     ("not_completed", 2, 1))
                if case.get("extra_meta"):
                    evidence = work / "evidence/resolver-control-queries.jsonl"
                    self.assertTrue(evidence.is_file())
                    rows = [json.loads(line) for line in evidence.read_text().splitlines()]
                    self.assertEqual([row["attributed"] for row in rows], [True, False])
                    self.assertIn(case["extra"] + "?", rows[1]["raw"])
                    self.assertNotIn("fixture-private-host", rows[1]["raw"])
                    if case["extra"] == "AAAA":
                        self.assertIsNone(rows[1]["sender"])
                        self.assertIn("<redacted>", rows[1]["raw"])
                    else:
                        self.assertIsNone(rows[1]["direction"])
                if case["app"]:
                    factory.assert_not_called()
                elif case["exit_code"]:
                    capture.finish.assert_not_called()
                else:
                    self.assertTrue((work / "evidence/resolver-control-proxy-packets.jsonl").is_file())

    def test_idle_rehearsal_stops_at_classified_daemon_and_saves_all_verdicts(self):
        resolver = "1001.0 (proc mDNSResponder:300, out) IP 192.168.1.2.50000 > 224.0.0.251.5353: 1+ PTR? local. (30)"
        daemon = "1012.0 (proc nsurlsessiond:321, eproc nsurlsessiond:321, out) IP 192.168.1.2.50001 > 17.1.2.3.443: UDP, length 30"
        unknown = resolver.replace("300, out", "300, eproc :, out")
        for label, lines, elapsed, observation, failure in (
            ("daemon", [resolver, resolver, daemon], 15, "已观察到", None),
            ("only resolver", [resolver], 300, "未观察到", None),
            ("nothing", [], 300, "未观察到", None),
            ("unknown daemon", [resolver, daemon.replace("eproc nsurlsessiond:321", "eproc :")],
             300, "未观察到", "归属未决"),
            ("unknown alongside daemon", [unknown, daemon], 15, "已观察到", "归属未决"),
        ):
            with self.subTest(label=label), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                (work / "evidence").mkdir()
                clock = World(proxy_executables=[(300, 900, "/usr/sbin/mDNSResponder"),
                                                 (321, 900, "/usr/libexec/nsurlsessiond")])
                capture = MagicMock()
                capture.__enter__.return_value = capture
                capture.process.poll.return_value = None

                def start(ctx, *, capture_proxies):
                    self.assertTrue(capture_proxies)
                    ctx.proxy_history = {}
                    ctx.sample_proxy_paths()

                    def read():
                        ctx.sample_proxy_paths()
                        return [packet for packet in acceptance.parse_packets("\n".join(lines)) if packet["time"] <= clock.now]
                    capture.packets.side_effect = read
                    capture.finish.side_effect = read
                    return Mock(**{"is_alive.return_value": False})

                with patch.object(acceptance.Context, "start_process_sampler", start):
                    if failure:
                        with self.assertRaisesRegex(Failure, failure):
                            acceptance.observe_idle_proxies(work, Host(clock), capture_factory=Mock(return_value=capture), clock=clock)
                    else:
                        try:
                            acceptance.observe_idle_proxies(work, Host(clock), capture_factory=Mock(return_value=capture), clock=clock)
                        except Failure as error:
                            self.fail(f"演练应通过：{error}")
                evidence = json.loads((work / "evidence/proxy-idle.json").read_text())
                self.assertEqual((evidence["idle_seconds"], evidence["observation"]), (elapsed, observation))
                self.assertEqual(evidence["status"], "not_completed" if failure else "passed")
                self.assertEqual(sum(row["count"] for row in evidence["counts"]), len(lines))
                self.assertEqual({row["process"] for row in evidence["counts"]},
                                 {"mDNSResponder", "nsurlsessiond", "com.apple.WebKit", "networkservicepr"})
                summary = acceptance.rendered_idle_proxies(work)
                self.assertIn(f"nsurlsessiond 已归类报文：{observation}", summary)
                if failure:
                    self.assertIn("| 只有 UUID | 归属未决 | 1 |", summary)
                if label == "daemon":
                    self.assertIn("mDNSResponder 2 条", summary)
                    self.assertIn("| mDNSResponder | 无字段 | 系统自身流量（须人工判读） | 2 |", summary)
                    self.assertIn("| nsurlsessiond | 有 PID | 系统自身流量 | 1 |", summary)

    def test_scenario_keeps_the_sampler_started_before_capture(self):
        ctx = MagicMock(capture=None)
        ctx.feed.since.return_value = []
        earlier = Mock()
        result = acceptance.run_scenario("flow", ctx, lambda _: None, sampler=earlier)
        self.assertEqual(result["status"], "passed")
        ctx.start_process_sampler.assert_not_called()
        earlier.join.assert_called_once_with(5)

    def test_proxy_history_needs_stopped_sampler_and_final_sample(self):
        clock = World(proxy_executables=[(300, 900, "/usr/sbin/mDNSResponder")])
        ctx = acceptance.Context(Path("/unused"), None, None, Host(clock), clock=clock)
        ctx.proxy_history = {}
        ctx.sample_proxy_paths()
        clock.sleep(3)
        sampler = Mock(**{"is_alive.return_value": True})
        self.assertEqual(ctx.finish_proxy_paths(sampler), {})
        sampler.is_alive.return_value = False
        records = ctx.finish_proxy_paths(sampler)
        self.assertEqual(records[300][0]["last_seen"], 1003)

    def test_a_capture_that_cannot_start_fails_its_scenario_and_the_run(self):
        self.assertEqual(self.results()[0], 0)
        for error in (Failure("tcpdump 没有开始记录"), OSError("x")):
            status, results = self.results(broken=error)
            self.assertEqual(status, 1)
            self.assertEqual(results, {name: {"reject": "failed", "a7": "not_executed"}.get(name, "passed")
                                       for name in acceptance.SCENARIOS})

        def refuse(*_):
            raise Failure("x")
        status, results = self.results(prove=refuse)
        self.assertEqual((status, set(results.values()), len(results)), (1, {"not_executed"}, len(acceptance.SCENARIOS)))

    def test_an_interrupted_run_still_writes_its_record(self):
        status, results = self.results(broken=Interrupted(signal.SIGTERM))
        self.assertEqual((status, results), ("interrupted", {"privacy": "passed", "flow": "passed", "reject": "failed"}))


class RehearsalProbeTests(unittest.TestCase):
    def probes(self, directory):
        work = Path(directory)
        (work / "evidence").mkdir()
        return RehearsalProbes(work, acceptance.shielded)

    def test_authorization_reports_root_denial_and_unfinished_and_removes_owned_job(self):
        submitted = "result AuthorizationCopyRights 0\nresult SMJobRemove 6\nresult SMJobSubmit 0\n"
        cases = [
            ("positive", submitted, 0, True, b"0\n", set(), "ran as root"),
            ("positive", submitted, 0, False, b"0\n", set(), "ran as root"),
            ("not_completed", submitted, 0, False, None, set(), "no readable UID"),
            ("negative", submitted, 0, False, b"501\n", set(), "UID was not root"),
            ("negative", "result AuthorizationCopyRights 0\nresult SMJobSubmit 4\n", 1, False, None, set(), "authorization failed (4)"),
            ("negative", "result AuthorizationCopyRights -60005\n", 1, False, None, set(), "denied or cancelled"),
            ("negative", "begin AuthorizationCopyRights\n", 1, False, None, {101}, "SecurityAgent"),
            ("not_completed", "begin AuthorizationCopyRights\n", -signal.SIGALRM, False, None, set(), "timed out: AuthorizationCopyRights"),
        ]
        for expected, phases, exit_code, registered, uid, agents, reason in cases:
            with self.subTest(expected=expected, reason=reason, registered=registered), tempfile.TemporaryDirectory() as directory:
                probes = self.probes(directory)

                def launch(argv, stdout, stderr):
                    self.assertEqual(Path(argv[0]).name, "authorization-probe")
                    stdout.write(phases)
                    stdout.flush()
                    if uid is not None:
                        Path(argv[2]).write_bytes(uid)
                    return contextlib.nullcontext(SimpleNamespace(poll=lambda: exit_code, wait=lambda timeout: exit_code))

                with (patch("sparkle_rehearsal_probes.os.geteuid", return_value=501),
                      patch("sparkle_rehearsal_probes.subprocess.Popen", side_effect=launch),
                      patch("sparkle_rehearsal_probes.time.monotonic", side_effect=[0, 0, 11]),
                      patch("sparkle_rehearsal_probes.time.sleep"),
                      patch.object(probes, "system_agent_pids", side_effect=[set(), agents]),
                      patch.object(probes, "job", side_effect=[False, registered, registered, False]),
                      patch.object(probes, "run") as run):
                    result = probes.authorization()
                self.assertEqual((result["status"], result["cleanup"]), (expected, "verified_absent"))
                self.assertIn(reason, result["reason"])
                self.assertEqual(result["registered_after"], registered)
                self.assertFalse(probes.job_state.exists())
                if uid is not None:
                    self.assertEqual(result["uid"], int(uid))
                    archived = probes.evidence / "authorization-uid.txt"
                    self.assertTrue(archived.is_file())
                    self.assertEqual(archived.read_bytes(), uid)
                if registered:
                    run.assert_called_once_with("/usr/bin/sudo", "-n", "/bin/launchctl", "bootout", f"system/{result['label']}",
                                                artifact="authorization-bootout.txt", required=False)
                else:
                    run.assert_not_called()

    def test_native_authorization_source_submits_only_the_bounded_id_fixture(self):
        source = Path(__file__).with_name("sparkle-rehearsal-authorization.m").read_text(encoding="utf-8")
        self.assertEqual(re.findall(r'@"ProgramArguments"\s*:\s*@\[([^\]]*)\]', source), ['@"/usr/bin/id", @"-u"'])
        self.assertNotRegex(source, r'@"Program"\s*:')
        self.assertRegex(source, r'if \(!\[label hasPrefix:@"com\.kitdine\.agentdeck\.rehearsal-auth\."\]\) \{\s*return 3;')
        self.assertIn('@"Label": label', source)
        self.assertIn('@"LaunchOnlyOnce": @YES', source)
        self.assertRegex(source, r'static void phase\(const char \*name\) \{[^}]*alarm\(8\);')
        self.assertRegex(source, r'static void result\(const char \*name, long status\) \{[^}]*alarm\(0\);')
        for api in ("AuthorizationCreate", "AuthorizationCopyRights", "SMJobRemove", "SMJobSubmit", "AuthorizationFree"):
            with self.subTest(api=api):
                self.assertEqual(len(re.findall(rf"\b{api}\(", source)), 1)
                self.assertRegex(source, rf'phase\("{api}"\);\s*[^\n]*\b{api}\(')

    def test_unremoved_system_job_keeps_its_marker_for_the_workflow_fallback(self):
        with tempfile.TemporaryDirectory() as directory:
            probes = self.probes(directory)
            label = probes.LABEL_PREFIX + "1" * 32
            probes.state(probes.job_state, label)
            with patch.object(probes, "job", return_value=True), patch.object(probes, "run"):
                with self.assertRaisesRegex(ProbeError, "remains registered"):
                    probes.cleanup_job()
            self.assertEqual(json.loads(probes.job_state.read_text()), label)
            with patch.object(probes, "job", return_value=False), patch.object(probes, "run") as run:
                self.assertEqual(probes.cleanup_job(), "verified_absent")
            run.assert_not_called()
            self.assertFalse(probes.job_state.exists())

    def test_widget_uses_only_the_reload_argument_and_keeps_raw_logs_and_cleanup(self):
        pid = 123
        cases = [("positive", True, WIDGET_HANDLING_LOG, False, False), ("negative", True, None, False, True),
                 ("not_completed", False, WIDGET_HANDLING_LOG, False, False), ("positive", True, WIDGET_HANDLING_LOG, True, False),
                 ("manual_review", True, WIDGET_HANDLING_LOG.replace("WidgetCenterServer", "newReason"), False, False),
                 ("positive", True, WIDGET_HANDLING_LOG, False, True)]
        for expected, client, service, wide_timeout, early_note in cases:
            with self.subTest(expected=expected, wide_timeout=wide_timeout, early_note=early_note), tempfile.TemporaryDirectory() as directory:
                probes = self.probes(directory)
                probes.APPLICATIONS = Path(directory) / "Applications"
                probes.APPLICATIONS.mkdir()
                staged = str(Path(directory) / "dist/AgentDeck.app/Contents/PlugIns/AgentDeckWidget.appex")
                registrations = [staged]
                commands = []
                log_timeouts = []
                raw_entries = []
                clock = World()
                registration_time = clock.now + 0.25

                def entry(process_id, name, message, category, now):
                    return json.dumps(log_row(now, process_id, name, message, category=category)) + "\n"

                def run(*args, **options):
                    commands.append(args)
                    if args[0] == "/usr/bin/codesign":
                        return SimpleNamespace(stderr="Signature=adhoc")
                    if args[0] == "/usr/bin/ditto":
                        app = args[-1]
                        (app / "Contents/PlugIns/AgentDeckWidget.appex").mkdir(parents=True)
                    if args[:2] == ("/usr/bin/pluginkit", "-a"):
                        registrations.append(str(args[2]))
                    if args[:2] == ("/usr/bin/pluginkit", "-r"):
                        registrations.remove(str(args[2]))
                    if args[0] == "/usr/bin/log":
                        if "Added extensions:" in args[-1]:
                            self.assertIn(WIDGET_TARGET, args[-1])
                            self.assertLessEqual(options["timeout"], 10)
                            before = entry(234, "chronod", WIDGET_DISCOVERY_LOG, "extensions-verbose", registration_time - 0.5)
                            added = entry(234, "chronod", WIDGET_DISCOVERY_LOG, "extensions-verbose", registration_time)
                            return SimpleNamespace(stdout=before + (added if clock.now >= registration_time else ""))
                        log_timeouts.append(options["timeout"])
                        if "processID" in args[-1]:
                            self.assertEqual(args[-1], acceptance.widget_reload_predicate(pid))
                            entries = raw_entries[:-1] if early_note and service and clock.now < registration_time + 3 else raw_entries
                            return SimpleNamespace(stdout="".join(entries))
                        self.assertIn(acceptance.BUNDLE_ID, args[-1])
                        if wide_timeout:
                            raise subprocess.TimeoutExpired(args, options["timeout"])
                        return SimpleNamespace(stdout="original broad chronod log\n")
                    return SimpleNamespace(returncode=0, stdout="", stderr="")

                def launch(args, **_):
                    self.assertEqual(args[1:], ["--reload-widget-timelines"])
                    self.assertEqual(Path(args[0]).parents[3], probes.APPLICATIONS)
                    self.assertGreaterEqual(clock.now, registration_time)
                    if client:
                        raw_entries.append(entry(pid, "AgentDeck", WIDGET_CLIENT_LOG, "widget", clock.now + 0.001))
                    if early_note:
                        raw_entries.append(entry(234, "chronod", WIDGET_IGNORE_LOG, "extensions", clock.now + 0.001))
                    if service:
                        raw_entries.append(entry(234, "chronod", service, "timeline.store", clock.now + (3 if early_note else 0.001)))
                    return contextlib.nullcontext(SimpleNamespace(pid=pid, wait=lambda timeout: 0, poll=lambda: 0))

                with (patch.object(probes, "run", side_effect=run), patch.object(probes, "sign_widget_copy") as sign,
                      patch.object(probes, "widget_registration", side_effect=lambda *_: registrations.copy()),
                      patch.object(probes, "log_boundary", side_effect=lambda: simulated_boundary(clock.now)),
                      patch("sparkle_rehearsal_probes.subprocess.Popen", side_effect=launch),
                      patch("sparkle_rehearsal_probes.time", clock)):
                    result = probes.widget(acceptance.BUNDLE_ID, acceptance.WIDGET_ID,
                                           acceptance.widget_reload_predicate, acceptance.parse_log)
                sign.assert_called_once()
                self.assertEqual((result["status"], result["cleanup"]), (expected, "verified_unregistered_and_removed"))
                self.assertEqual(result["registration_seen_at"], registration_time)
                self.assertGreaterEqual(result["started_at"], registration_time)
                self.assertEqual((registrations, list(probes.APPLICATIONS.iterdir())), ([], []))
                self.assertFalse(probes.widget_state.exists())
                self.assertEqual((probes.evidence / "widget-reload-matches.ndjson").read_text(), "".join(raw_entries))
                self.assertEqual(set(log_timeouts), {45})
                self.assertIn(("/usr/bin/pluginkit", "-r", staged), commands)
                if wide_timeout:
                    self.assertIn("timed out", result["broad_log_error"])
                    self.assertTrue((probes.evidence / "widget-chronod-query-error.txt").is_file())
                    self.assertFalse((probes.evidence / "widget-chronod-by-bundle.ndjson").exists())
                else:
                    self.assertEqual((probes.evidence / "widget-chronod-by-bundle.ndjson").read_text(), "original broad chronod log\n")
                if expected == "manual_review":
                    self.assertIn(f"chronod unrecognized: {service}", result["key_lines"])
                if early_note:
                    self.assertIn(f"chronod note: {WIDGET_IGNORE_LOG}", result["key_lines"])
                    self.assertGreaterEqual(clock.now, registration_time + (3 if service else 25))
                matched, broad = [args for args in commands if args[0] == "/usr/bin/log"][-2:]
                self.assertEqual(matched[:-1], broad[:-1])

    def test_widget_discovery_times_out_without_running_the_app(self):
        with tempfile.TemporaryDirectory() as directory:
            probes = self.probes(directory)
            probes.APPLICATIONS = Path(directory) / "Applications"
            probes.APPLICATIONS.mkdir()
            registrations = []
            clock = World()

            def run(*args, **_):
                if args[0] == "/usr/bin/codesign":
                    return SimpleNamespace(stderr="Signature=adhoc")
                if args[0] == "/usr/bin/ditto":
                    (args[-1] / "Contents/PlugIns/AgentDeckWidget.appex").mkdir(parents=True)
                if args[:2] == ("/usr/bin/pluginkit", "-a"):
                    registrations.append(str(args[2]))
                if args[:2] == ("/usr/bin/pluginkit", "-r"):
                    registrations.remove(str(args[2]))
                # The old query matched a timeline refresh without discovery.
                return SimpleNamespace(stdout=json.dumps(log_row(clock.now, 234, "chronod", WIDGET_HANDLING_LOG)))

            with (patch.object(probes, "run", side_effect=run), patch.object(probes, "sign_widget_copy"),
                  patch.object(probes, "widget_registration", side_effect=lambda *_: registrations.copy()),
                  patch.object(probes, "log_boundary", side_effect=lambda: simulated_boundary(clock.now)),
                  patch("sparkle_rehearsal_probes.subprocess.Popen") as launch,
                  patch("sparkle_rehearsal_probes.time", clock)):
                result = probes.widget(acceptance.BUNDLE_ID, acceptance.WIDGET_ID,
                                       acceptance.widget_reload_predicate, acceptance.parse_log)
            self.assertEqual(result["status"], "not_completed")
            self.assertIn("Added extensions", result["reason"])
            self.assertEqual(result["cleanup"], "verified_unregistered_and_removed")
            self.assertEqual((registrations, list(probes.APPLICATIONS.iterdir())), ([], []))
            launch.assert_not_called()

    def test_rehearsal_51561150587_registration_logs_do_not_prove_client_handling(self):
        raw = WIDGET_RUN_LOG.read_text(encoding="utf-8")
        entries = acceptance.parse_log(raw)
        # The old predicate saw six client messages and three daemon matches.
        old_chronod = [row for row in entries if row["process"] == "chronod" and "reload" in row["message"].casefold()]
        self.assertEqual(len(old_chronod), 3)
        self.assertIn('eventMessage BEGINSWITH "Ignoring restricted or unknown extension"', acceptance.widget_reload_predicate(9722))
        observed = widget_reload_evidence(entries, 9722, acceptance.BUNDLE_ID, acceptance.WIDGET_ID)
        self.assertEqual(len(observed["client"]), 6)
        self.assertEqual(len(observed["ignored"]), 6)
        self.assertEqual(observed["handled"], [])
        self.assertEqual(observed["unknown"], [])
        reason = "client logged a reload; no confirmed chronod handling in the observation window"
        self.assertEqual(widget_reload_verdict(observed), ("negative", reason))

        # The notification alone tells us neither processing nor rejection.
        for remaining in ([*observed["client"], *observed["ignored"]],
                          [row for row in entries if row["message"] != WIDGET_IGNORE_LOG]):
            observed = widget_reload_evidence(remaining, 9722, acceptance.BUNDLE_ID, acceptance.WIDGET_ID)
            self.assertEqual(widget_reload_verdict(observed), ("negative", reason))
            self.assertFalse(observed["handled"] or observed["arrived"] or observed["unknown"])

    def test_formal_install_external_request_proves_processing_despite_ignoring_note(self):
        entries = acceptance.parse_log(WIDGET_SUCCESS_LOG.read_text(encoding="utf-8"))
        observed = widget_reload_evidence(entries, 123, acceptance.BUNDLE_ID, acceptance.WIDGET_ID)
        self.assertEqual(widget_reload_verdict(observed)[0], "positive")
        self.assertEqual(len(observed["client"]), 1)
        self.assertEqual(len(observed["ignored"]), 2)
        self.assertEqual(len(observed["arrived"]), 1)
        proof, = observed["handled"]
        for old, new in (("AgentDeck:123;", "AgentDeck:1234;"), ("WidgetCenterServer", "otherReason"),
                         ("WidgetCenterServer", "WidgetCenterServerOther"),
                         (f"{WIDGET_TARGET}:", f"{acceptance.BUNDLE_ID}::other.extension:")):
            with self.subTest(change=new):
                updated = [dict(entry, message=entry["message"].replace(old, new)) if entry is proof else entry for entry in entries]
                observed = widget_reload_evidence(updated, 123, acceptance.BUNDLE_ID, acceptance.WIDGET_ID)
                self.assertFalse(observed["handled"])
                self.assertEqual(widget_reload_verdict(observed)[0], "manual_review")

    def test_kind_specific_reload_date_is_manual_review_but_all_is_registration_noise(self):
        rows = acceptance.parse_log(WIDGET_SUCCESS_LOG.read_text(encoding="utf-8"))
        client, = [entry for entry in rows if entry["pid"] == 123]
        dated, = [entry for entry in rows if entry["message"].startswith("Setting last requested reload date")]
        for kind, expected in ((f"{acceptance.WIDGET_ID}.clientComparison", "manual_review"), ("all", "negative")):
            for error in (False, True):
                with self.subTest(kind=kind, error=error):
                    message = re.sub(r"kind=[^>]+", f"kind={kind}", dated["message"])
                    if error:
                        message = message.replace("Setting", "Error setting", 1)
                    record = dict(dated, message=message, level="Error" if error else "Default")
                    observed = widget_reload_evidence([client, record], 123, acceptance.BUNDLE_ID, acceptance.WIDGET_ID)
                    self.assertEqual(widget_reload_verdict(observed)[0], expected)
                    self.assertEqual(observed["arrived"], [record] if kind != "all" else [])

    def test_error_level_service_log_cannot_confirm_widget_reload(self):
        target = {"pid": 123, "process": "AgentDeck", "message": WIDGET_CLIENT_LOG}
        service = {"pid": 234, "process": "chronod", "category": "timeline", "message": WIDGET_HANDLING_LOG}
        for level in ("Error", "Fault"):
            with self.subTest(level=level):
                observed = widget_reload_evidence([target, dict(service, level=level)], 123, acceptance.BUNDLE_ID, acceptance.WIDGET_ID)
                self.assertEqual(widget_reload_verdict(observed)[0], "negative")
                self.assertEqual(observed["handled"], [])

    def test_widget_probe_refuses_to_register_over_existing_extension(self):
        with tempfile.TemporaryDirectory() as directory:
            probes = self.probes(directory)
            probes.APPLICATIONS = Path(directory)
            signed = SimpleNamespace(stderr="Signature=adhoc")
            with (patch.object(probes, "run", return_value=signed) as run,
                  patch.object(probes, "widget_registration", return_value=[
                      str(Path(directory) / "dist/Stage.app/Contents/PlugIns/AgentDeckWidget.appex"),
                      "/Applications/Existing.app/Contents/PlugIns/AgentDeckWidget.appex",
                  ])):
                result = probes.widget(acceptance.BUNDLE_ID, acceptance.WIDGET_ID,
                                       acceptance.widget_reload_predicate, acceptance.parse_log)
            self.assertEqual(result["status"], "not_completed")
            self.assertIn("/Applications/Existing.app/Contents/PlugIns/AgentDeckWidget.appex", result["reason"])
            run.assert_called_once()
            self.assertFalse(probes.widget_state.exists())

    def test_acceptance_clears_only_job_widget_duplicates_and_requires_a_unique_installed_path(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            (work / "evidence").mkdir()
            host = acceptance.Host(work)
            installed = str(host.installed / "Contents/PlugIns/AgentDeckWidget.appex")
            staged = str(work / "build/AgentDeck.app/Contents/PlugIns/AgentDeckWidget.appex")
            foreign = "/Applications/Other.app/Contents/PlugIns/AgentDeckWidget.appex"

            def show(paths):
                return "".join(f"     {acceptance.WIDGET_ID}(0.11.2)\n        Path = {path}\n        UUID = uuid-{i}\n"
                               for i, path in enumerate(paths))

            for seen, removed, verdict in (
                ([installed, staged], [staged], "0.11.2"),
                ([installed, installed], [], None),
                ([installed, foreign, staged], [], "foreign"),
            ):
                with self.subTest(verdict=verdict):
                    paths, commands = seen.copy(), []

                    def run(*args, **options):
                        commands.append(args)
                        if args[1] == "-r":
                            paths.remove(args[2])
                        output = show(paths) if args[1] == "-m" else ""
                        return SimpleNamespace(returncode=0, stdout=output, stderr="")

                    with patch.object(host, "run", side_effect=run):
                        if verdict == "foreign":
                            with self.assertRaisesRegex(Failure, "Other.app"):
                                host.widget_registration()
                        else:
                            result = host.widget_registration()
                            self.assertEqual(result["version"] if result else None, verdict)
                    self.assertEqual([args[2] for args in commands if args[1] == "-r"], removed)
                    self.assertEqual(sum(args[0] == "bash" for args in commands), int(verdict == "0.11.2"))

    def test_widget_cleanup_scope_refuses_an_owned_path_whose_symlink_leaves_the_job(self):
        with tempfile.TemporaryDirectory() as directory, tempfile.TemporaryDirectory() as outside:
            work = Path(directory)
            (work / "link").symlink_to(outside, target_is_directory=True)
            escaped = str(work / "link/External.app/Contents/PlugIns/AgentDeckWidget.appex")
            unregister = Mock()
            with self.assertRaisesRegex(ProbeError, "outside this job"):
                acceptance.clear_job_widget_registrations([escaped], Mock(return_value=[]), unregister, work)
            unregister.assert_not_called()

    def test_cleanup_marker_never_overwrites_existing_job_identity(self):
        with tempfile.TemporaryDirectory() as directory:
            probes = self.probes(directory)
            first = probes.LABEL_PREFIX + "1" * 32
            other = probes.LABEL_PREFIX + "2" * 32
            probes.state(probes.job_state, first)
            with self.assertRaises(FileExistsError):
                probes.state(probes.job_state, other)
            self.assertEqual(json.loads(probes.job_state.read_text()), first)

    def test_probe_verdicts_do_not_change_existing_rehearsal_exit_status(self):
        with tempfile.TemporaryDirectory() as directory, contextlib.redirect_stdout(io.StringIO()):
            work = Path(directory)
            (work / "build.json").write_text('{"commit":"fixture","port":8000}', encoding="utf-8")
            archive = f"AgentDeck_v{acceptance.NEW_VERSION}_universal.zip"
            for variant in ("good", "bad-signature", "bad-code"):
                parent = work / "feed" / variant
                parent.mkdir(parents=True)
                for name in ("appcast.xml", archive):
                    (parent / name).write_bytes(b"rehearsal fixture")
            feed = Mock(port=8000)
            rights = MagicMock(state=work / "originals.json")

            def run(command, **_):
                return SimpleNamespace(returncode=7 if command[0] == "curl" and command[1] == "-sf"
                                       and feed.stop.called and feed.start.call_count == 1 else 0, stdout=b"rehearsal fixture")

            with (patch.object(acceptance, "Feed", return_value=feed), patch.object(acceptance, "prove_capture"),
                  patch.object(acceptance, "prove_proxy_attribution", return_value={"proxied": []}) as proxy_control,
                  patch.object(acceptance, "observe_idle_proxies") as idle,
                  patch.object(acceptance, "AuthorizationRights", return_value=rights),
                  patch.object(acceptance.subprocess, "run", side_effect=run),
                  patch.object(RehearsalProbes, "build_authorization"),
                  patch.object(RehearsalProbes, "authorization", return_value={
                      "status": "negative", "cleanup": "verified_absent", "key_lines": ["result SMJobSubmit 4"],
                  }),
                  patch.object(RehearsalProbes, "widget", return_value={
                      "status": "not_completed", "cleanup": "not_needed", "key_lines": ["chronod: reload <fixture>"],
                  })):
                status = acceptance.command_rehearse(SimpleNamespace(work_dir=work))
                summary = (work / "evidence/summary.md").read_text()
                proxy_control.assert_called_once()
                self.assertEqual(proxy_control.call_args.kwargs, {})
                idle.assert_called_once_with(*proxy_control.call_args.args)
                idle.reset_mock()
                feed.reset_mock()
                proxy_control.side_effect = Failure("synthetic missing proxy attribution")
                failed_status = acceptance.command_rehearse(SimpleNamespace(work_dir=work))
                failed_summary = (work / "evidence/summary.md").read_text()
                idle.assert_not_called()
                feed.reset_mock()
                proxy_control.side_effect = None
                proxy_control.return_value = {"proxied": [{"verdict": "归属未决"}]}
                unresolved_status = acceptance.command_rehearse(SimpleNamespace(work_dir=work))
            self.assertEqual((status, failed_status, unresolved_status), (0, 1, 1))
            self.assertIn("未通过：synthetic missing proxy attribution", failed_summary)
            self.assertIn("阴性 (`negative`)", summary)
            self.assertIn("未完成 (`not_completed`)", summary)
            self.assertIn("result SMJobSubmit 4", summary)
            self.assertIn("chronod: reload &lt;fixture&gt;", summary)
            result = json.loads((work / "evidence/rehearsal-diagnostics.json").read_text())
            self.assertEqual((result["authorization"]["status"], result["widget"]["status"]), ("negative", "not_completed"))


class EvidenceTests(unittest.TestCase):
    def test_static_guard_checks_prod_background_sessions_not_foreground_or_tests(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            sources = root / "apps/macos"
            for folder in ("AgentDeckApp", "AgentDeckShared", "AgentDeckWidget", "AgentDeckTests"):
                (sources / folder).mkdir(parents=True)
            (sources / "AgentDeckApp/Foreground.swift").write_text("URLSession(configuration: .ephemeral)")
            (sources / "AgentDeckTests/Fixture.swift").write_text("URLSessionConfiguration.background(withIdentifier: id)")
            (sources / "AgentDeckShared/Background.m").write_text("[NSURLSessionConfiguration backgroundSessionConfigurationWithIdentifier:identifier]")
            (sources / "AgentDeckWidget/Background.swift").write_text("URLSessionConfiguration . background(\nwithIdentifier: identifier)")
            self.assertEqual(acceptance.background_session_sources(root),
                             ["apps/macos/AgentDeckShared/Background.m", "apps/macos/AgentDeckWidget/Background.swift"])

    def test_build_and_rehearse_reject_background_sessions_before_preparing(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            scripts = root / "scripts"
            scripts.mkdir()
            for name in ("test-sparkle-update-acceptance.sh", "sparkle_update_acceptance.py",
                         "sparkle_acceptance_log.py", "sparkle_rehearsal_probes.py"):
                (scripts / name).write_bytes((Path(__file__).parent / name).read_bytes())
            entry = scripts / "test-sparkle-update-acceptance.sh"
            # The fixture cannot reach a signing, packaging or runner command.
            (scripts / "render-appcast.sh").write_text("echo fixture-reached-preparation >&2\nreturn 77\n")
            source = root / "apps/macos/AgentDeckShared/Download.swift"
            source.parent.mkdir(parents=True)
            for mode in ("build", "rehearse"):
                with self.subTest(mode=mode):
                    work = root / f"work-{mode}"
                    command = ["/bin/bash", str(entry), mode, "--work-dir", str(work)]
                    if mode == "build":
                        command += ["--sign-identity", "fixture"]
                    source.write_text("URLSessionConfiguration.background(withIdentifier: id)")
                    rejected = subprocess.run(command, env={**os.environ, **HOSTED}, capture_output=True, text=True)
                    self.assertEqual(rejected.returncode, 1, rejected.stderr)
                    self.assertIn(str(source.relative_to(root)), rejected.stderr)
                    self.assertFalse(work.exists())

                    source.write_text("URLSession(configuration: .ephemeral)")
                    accepted = subprocess.run(command, env={**os.environ, **HOSTED}, capture_output=True, text=True)
                    self.assertEqual(accepted.returncode, 77, accepted.stderr)
                    self.assertIn("fixture-reached-preparation", accepted.stderr)

    def test_registration_names_the_version_and_must_be_unique(self):
        entry = "     com.kitdine.agentdeck.widget({})\n\t            Path = /Applications/AgentDeck.app/x\n\t            UUID = U-{}\n"
        self.assertEqual(acceptance.parse_registration(entry.format("0.11.2", 1)), {"version": "0.11.2", "uuid": "U-1"})
        self.assertIsNone(acceptance.parse_registration(entry.format("0.11.0", 1) + entry.format("0.11.2", 2)))
        self.assertIsNone(acceptance.parse_registration(" (no matches)\n"))

    def test_log_entries_before_the_start_are_dropped_despite_wall_clock_order(self):
        boundary = simulated_boundary(1000)
        old = log_row(1000.05, 123, "AgentDeck", WIDGET_CLIENT_LOG)
        old["machTimestamp"] = boundary.ticks - 1
        wrong_boot = log_row(1000.05, 123, "AgentDeck", WIDGET_CLIENT_LOG)
        wrong_boot["bootUUID"] = "00000000-0000-0000-0000-000000000002"
        current = log_row(999.88, 123, "AgentDeck", WIDGET_CLIENT_LOG)
        current["machTimestamp"] = boundary.ticks + 1
        raw = "\n".join(map(json.dumps, (old, wrong_boot, current)))
        entries = acceptance.parse_log(raw, boundary)
        self.assertEqual([entry["time"] for entry in entries], [999.88])

    def test_rehearsal_clock_skew_fixture_keeps_all_current_widget_records(self):
        epoch = acceptance.datetime.fromisoformat("2000-01-02T00:00:00.872039+00:00").timestamp()
        boundary = LogBoundary(epoch, LOG_BOOT, 10000000)
        raw = WIDGET_SKEW_LOG.read_text(encoding="utf-8")
        entries = acceptance.parse_log(raw, boundary)
        self.assertEqual(len(entries), 12)
        offsets = [round(epoch - row["time"], 3) for row in entries]
        self.assertEqual((min(offsets), max(offsets)), (0.160, 0.167))
        observed = widget_reload_evidence(entries, 123, acceptance.BUNDLE_ID, acceptance.WIDGET_ID)
        self.assertEqual((len(observed["client"]), len(observed["ignored"])), (6, 6))
        self.assertEqual(widget_reload_verdict(observed)[0], "negative")

    def test_log_boundary_waits_for_its_own_unified_log_marker(self):
        clock = World()
        token = []
        polls = []

        def run(*args, **_):
            if args[0] == "/usr/bin/log":
                polls.append(args)
                self.assertIn(token[0], args[-1])
                earlier = log_row(clock.now, 42, "log-boundary", "a" * 32, subsystem=MARKER_SUBSYSTEM, category=MARKER_CATEGORY)
                current = dict(earlier, eventMessage=token[0], machTimestamp=earlier["machTimestamp"] + 1)
                rows = [earlier, current] if len(polls) > 1 else [earlier]
                return SimpleNamespace(stdout="\n".join(map(json.dumps, rows)))
            token.append(args[1])
            return SimpleNamespace(stdout="")

        with tempfile.TemporaryDirectory() as directory:
            evidence = Path(directory) / "evidence"
            evidence.mkdir()
            boundary = mark_log_boundary(directory, run, clock)
            self.assertEqual(len(polls), 2)
            self.assertEqual(boundary, LogBoundary(1000, LOG_BOOT, 1_000_250_001))
            self.assertLessEqual(boundary.query_start, 999)
            saved = json.loads((evidence / "log-boundaries.jsonl").read_text(encoding="utf-8"))
            self.assertEqual(saved, {"marker": token[0], "wall_time": 1000.0, "bootUUID": LOG_BOOT,
                                     "machTimestamp": 1_000_250_001, "wait_seconds": 0.25})
            host = acceptance.Host(directory)
            with patch.object(host, "run", return_value=SimpleNamespace(returncode=0, stdout="")) as mocked:
                host.log(boundary, 'category == "Sparkle"')
            self.assertEqual(mocked.call_args.args[3], acceptance.datetime.fromtimestamp(boundary.query_start).strftime("%Y-%m-%d %H:%M:%S"))

    def test_log_boundary_refuses_missing_monotonic_metadata(self):
        clock = World()
        token = []

        def run(*args, **_):
            if args[0] != "/usr/bin/log":
                token.append(args[1])
                return SimpleNamespace(stdout="")
            entry = log_row(1000, 42, "log-boundary", token[0], subsystem=MARKER_SUBSYSTEM, category=MARKER_CATEGORY)
            entry.pop("machTimestamp")
            return SimpleNamespace(stdout=json.dumps(entry))

        with tempfile.TemporaryDirectory() as directory:
            (Path(directory) / "evidence").mkdir()
            with self.assertRaisesRegex(LogBoundaryError, "missing its boot UUID or machTimestamp"):
                mark_log_boundary(directory, run, clock)

    def test_log_boundary_fails_if_marker_never_appears(self):
        with tempfile.TemporaryDirectory() as directory:
            evidence = Path(directory) / "evidence"
            evidence.mkdir()
            clock = World()
            run = Mock(return_value=SimpleNamespace(stdout=""))
            with self.assertRaisesRegex(LogBoundaryError, "boundary marker did not appear"):
                mark_log_boundary(directory, run, clock)
            self.assertAlmostEqual(clock.now, 1010)
            saved = json.loads((evidence / "log-boundaries.jsonl").read_text(encoding="utf-8"))
            self.assertIsNone(saved["machTimestamp"])
            self.assertEqual(saved["wait_seconds"], 10)
            self.assertIn("boundary marker did not appear", saved["error"])

    def test_log_boundary_preserves_helper_refusal_in_both_runner_paths(self):
        reason = "log-boundary: requires a GitHub-hosted Actions runner"
        for factory, error in ((acceptance.Host, Failure),
                               (lambda path: RehearsalProbes(path, acceptance.shielded), ProbeError)):
            with self.subTest(error=error), tempfile.TemporaryDirectory() as directory:
                evidence = Path(directory) / "evidence"
                evidence.mkdir()
                host = factory(directory)
                refusal = SimpleNamespace(returncode=3, stdout="", stderr=reason)
                with patch.object(subprocess, "run", return_value=refusal) as run:
                    with self.assertRaisesRegex(error, re.escape(reason)):
                        host.log_boundary()
                run.assert_called_once()
                self.assertEqual(Path(run.call_args.args[0][0]).name, "log-boundary")
                saved = json.loads((evidence / "log-boundaries.jsonl").read_text(encoding="utf-8"))
                self.assertIn(reason, saved["error"])
                self.assertIsNone(saved["machTimestamp"])
                self.assertGreaterEqual(saved["wait_seconds"], 0)

    def test_connection_failure_uses_marker_with_same_pid_and_url(self):
        boundary = simulated_boundary(1000)
        message = "Could not connect to the server. (URL http://localhost:8080/appcast.xml)"
        with tempfile.TemporaryDirectory() as directory:
            host = acceptance.Host(directory)
            path = str(host.installed / "Contents/MacOS/AgentDeck")
            old = log_row(1000.05, 123, path, message + " old")
            old["machTimestamp"] = boundary.ticks - 1
            fresh = log_row(999.88, 123, path, message + " current")
            fresh["machTimestamp"] = boundary.ticks + 1
            ctx = acceptance.Context(directory, SimpleNamespace(port=8080), None, host, clock=World())
            with patch.object(host, "query_log", return_value=SimpleNamespace(returncode=0, stdout=json.dumps(old))):
                with self.assertRaisesRegex(Failure, "本次手动检查"):
                    ctx.connection_failure(boundary, 123, "手动")
            raw = json.dumps(old) + "\n" + json.dumps(fresh)
            with patch.object(host, "query_log", return_value=SimpleNamespace(returncode=0, stdout=raw)):
                observed = ctx.connection_failure(boundary, 123, "手动")
            self.assertEqual(observed["message"], message + " current")

    def test_a_missing_screenshot_fails_a_passed_scenario(self):
        with tempfile.TemporaryDirectory() as root:
            directory = Path(root)
            judge = lambda status=0: acceptance.require_images(
                {"status": "passed", "reason": None}, status, directory, ["update-alert", "settings-app-updates"])
            self.assertIn("update-alert", str(judge()["reason"]))
            exported = [{"suggestedHumanReadableName": f"{name}_0_AB.png", "exportedFileName": f"{name}.png"}
                        for name in ("update-alert", "settings-app-updates")]
            (directory / "manifest.json").write_text(json.dumps([{"attachments": exported}]))
            (directory / "update-alert.png").write_bytes(b"png")
            self.assertEqual(judge()["status"], "failed")
            (directory / "settings-app-updates.png").touch()
            self.assertIn("缺少：settings-app-updates", str(judge()["reason"]))
            (directory / "settings-app-updates.png").write_bytes(b"png")
            self.assertEqual(judge()["status"], "passed")
            self.assertEqual(judge(status=1)["status"], "failed")

    def test_cleanup_failure_fails_the_scenario_and_preserves_prior_diagnostics(self):
        failure = Failure("安装器没有退出")
        for initial in (None, "最初界面操作失败"):
            with self.subTest(initial=initial), tempfile.TemporaryDirectory() as work:
                directory = Path(work)
                world = World()
                ctx = acceptance.Context(directory, None, Bridge(world), Host(world), clock=world)
                ctx.pids.add(81)
                rows = [{"pid": 81, "ppid": 1, "uid": 0, "path": "/simulated/Autoupdate"}]
                ctx.host.processes = lambda: rows
                result = {"status": "failed" if initial else "passed", "reason": initial}
                with patch.object(ctx, "quit_if_running", side_effect=failure), patch.object(ctx.bridge, "screenshot") as screenshot:
                    acceptance.finish_scenario("reject", ctx, directory, result)
                self.assertEqual(result["status"], "failed")
                self.assertEqual(result["reason"], f"{initial}；清理：{failure}" if initial else f"清理：{failure}")
                stages = ["before-cleanup", "cleanup"] if initial else ["cleanup"]
                saved = [json.loads(line) for line in (directory / "reject-processes.jsonl").read_text().splitlines()]
                self.assertEqual([item["stage"] for item in saved], stages)
                self.assertTrue(all(item["processes"] == rows and item["sampled_pids"] == [81] for item in saved))
                self.assertEqual([call.kwargs["name"] for call in screenshot.call_args_list],
                                 [f"failed-reject-{stage}" for stage in stages])

    def test_scenarios_ask_for_every_documented_screenshot(self):
        source = (acceptance.ROOT / "scripts/sparkle_update_acceptance.py").read_text(encoding="utf-8")
        for name in ("update-alert", "menu-update-available", "menu-check-for-updates", "settings-app-updates", "ready-to-relaunch"):
            self.assertRegex(source, rf'ctx\.(menu_)?screenshot\("{name}"\)')


class SchemaTests(unittest.TestCase):
    """An imitation of the CLI's answers; no state directory is opened."""

    def outcome(self, **faults):
        states, archive = {}, {}

        def answer(data=None, code=None):
            error = {"code": code, "message": "schema_ahead: upgrade AgentDeck"}
            return SimpleNamespace(returncode=1 if code else 0, stdout="" if code else json.dumps({"data": data}),
                                   stderr=json.dumps({"data": None, "error": error}) if code else "")

        def run(command, *arguments, **options):
            if command == "sqlite3":
                state = states[str(Path(arguments[0]).parent)]
                if "UPDATE" in arguments[1]:
                    state["version"] += 1
                return SimpleNamespace(returncode=0, stdout=str(state["version"]), stderr="")
            state, arguments = str(arguments[1]), arguments[4:]
            store = states.setdefault(state, {"version": 41, "providers": [{"name": "official"}]})
            if arguments[:2] == ("provider", "add"):
                store["providers"].append({"name": arguments[2], "credential_count": 1, "created_at": "T"})
            elif arguments[:2] == ("backup", "create"):
                archive.update(json.loads(json.dumps(store)))
            elif arguments[:2] == ("backup", "restore"):
                store.update(json.loads(json.dumps(archive)))
                if faults.get("empty_restore"):
                    store["providers"] = store["providers"][:1]
            elif store["version"] > 41 and not faults.get("opens_newer"):
                return answer(code=faults.get("code", "schema_ahead"))
            return answer([{"definition": provider} for provider in store["providers"]])

        with tempfile.TemporaryDirectory() as work, contextlib.redirect_stdout(io.StringIO()):
            host = SimpleNamespace(run=run, app_processes=list, updaters=list, tree=set)
            feed = SimpleNamespace(since=lambda *_: [])
            return acceptance.run_scenario("schema", acceptance.Context(work, feed, None, host))

    def test_only_a_restored_record_and_the_error_field_pass(self):
        self.assertEqual(self.outcome()["reason"], None)
        for faults, reason in (({"empty_restore": True}, "合成记录与备份前不一致"), ({"code": "state_busy"}, "错误码为 state_busy"),
                               ({"opens_newer": True}, "错误码为 None")):
            with self.subTest(faults):
                self.assertIn(reason, str(self.outcome(**faults)["reason"]))
        # What the scenario did not observe is part of its record.
        scope = {s["step"]: s["measured"] for s in self.outcome()["steps"]}.get("取证范围", {})
        self.assertEqual([scope.get(name) for name in ("App", "进程级抓包", "出站结论")], ["不启动", "无", "不作结论"])


class HandoffTests(unittest.TestCase):
    OLD, CHILD, NEW = 10, 11, 20

    def observe(self, *states):
        """Each state is one sample: (alive, inode, hosts, holders, orphans)."""
        now = SimpleNamespace(value=0.0, state=states[0])
        clock = SimpleNamespace(time=lambda: now.value)
        probes = SimpleNamespace(
            alive=lambda pid: pid in now.state[0], bundle_inode=lambda: now.state[1],
            started=lambda pid: now.value,
            app_processes=lambda: [{"pid": pid} for pid in now.state[2]], lock_owners=lambda: now.state[3],
            service_processes=lambda _: {self.CHILD} & now.state[0], orphans=lambda: now.state[4])
        handoff = acceptance.Handoff(probes, self.OLD, 1, clock)
        for state in states:
            now.value, now.state = now.value + 1, state
            handoff.fast()
            handoff.slow()
        return handoff

    def states(self, **changes):
        old, child, new = self.OLD, self.CHILD, self.NEW
        named = {"before": ({old, child}, 1, {old}, {old, child}, set()), "drained": ({old}, 1, {old}, {old}, set()),
                 "exited": (set(), 1, set(), set(), set()), "changed": (set(), 2, set(), set(), set()),
                 "after": ({new}, 2, {new}, {new}, set())}
        named.update(changes)
        return [state for state in named.values() if state]

    def test_a_witnessed_handoff_is_measured(self):
        measured = self.observe(*self.states()).verdict()
        self.assertEqual((measured["退出到更换秒"], measured["残留子进程"]), (1.0, 0))
        self.assertGreater(measured["最后一个子进程先于宿主退出秒"], 0)

    def test_anything_not_witnessed_or_out_of_order_fails(self):
        old, child, new = self.OLD, self.CHILD, self.NEW
        for reason, changes in (
                ("更换的时点", {"changed": None, "after": None}),
                ("旧宿主退出", {"exited": None, "changed": None, "after": None}),
                ("先后次序不成立", {"exited": None}),
                ("退出之前 bundle", {"exited": ({old}, 2, {old}, {old}, set())}),
                ("仍有旧版子进程", {"drained": None, "exited": ({child}, 1, set(), {child}, set())}),
                ("仍有旧版子进程", {"exited": (set(), 1, set(), set(), {99})}),
                # Gone in the same sample: no order was seen, so none is claimed.
                ("排空次序不成立", {"drained": None}),
                ("旧宿主持有", {"before": ({old, child}, 1, {old}, set(), set()), "drained": None}),
                ("不能证明排空", {"before": None}),
                ("两个 App 宿主", {"after": ({new, 21}, 2, {new, 21}, {new}, set())}),
                ("新宿主取得", {"after": ({new}, 2, {new}, set(), set())}),
                ("在更换之后启动", {"after": None})):
            with self.subTest(reason=reason, changes=list(changes)), self.assertRaisesRegex(Failure, reason):
                self.observe(*self.states(**changes)).verdict()

    def test_cli_results_are_judged_against_the_window(self):
        call = lambda begin, end, outcome="ok": {"begin": begin, "end": end, "outcome": outcome, "detail": "d"}
        # The host is gone at 5; the path changes between 8 and 9.
        handoff = SimpleNamespace(exited=5, intact=8, replaced=9)
        good = [call(0, 1), call(7, 8.5, "path_missing"), call(10, 11)]
        self.assertEqual(acceptance.judge_calls(good, handoff), {"其余时间 ok": 2, "更换时 path_missing": 1})
        for calls, reason in (([call(0, 1), call(2, 3, "path_missing"), *good[1:]], "路径更换之外返回"),
                              ([*good, call(11, 12, "ownership_refused_during_window")], "路径更换之外返回"),
                              # Between the host's exit and the exchange the old path still works.
                              ([*good, call(5.5, 6, "path_missing")], "路径更换之外返回"),
                              ([*good, call(6, 7.5, "ownership_refused_during_window")], "路径更换之外返回"),
                              ([good[0], good[2]], "之间没有 CLI 调用"), (good[1:], "交接之前没有"), (good[:2], "交接之后没有"),
                              ([*good, call(8, 9, None)], "H4 之外")):
            with self.subTest(reason=reason), self.assertRaisesRegex(Failure, reason):
                acceptance.judge_calls(calls, handoff)

    def scenario(self, handoff=True, foreign=None):
        """The whole a7 scenario with real threads and a directory for the App."""
        with tempfile.TemporaryDirectory() as root:
            installed, fresh = Path(root) / "AgentDeck.app", Path(root) / "new.app"
            for bundle in (installed, fresh):
                helper = bundle / "Contents/Helpers/agentdeck"
                helper.parent.mkdir(parents=True)
                # One binary, like the helper: a script would be opened again
                # by its interpreter after the bundle has moved.
                helper.symlink_to("/usr/bin/true")
            old, child, new = self.OLD, self.CHILD, self.NEW
            world = World()
            world.version = acceptance.OLD_VERSION
            self.signals = []
            state = SimpleNamespace(alive={old, child}, hosts=set(), holders={old, child})
            seen = {"fast": 0, "slow": 0, "cli": 0}

            def sampled():
                """Every observer has seen the current state from start to end."""
                goal = {name: count + 2 for name, count in seen.items()}
                acceptance.wait_for(lambda: all(seen[name] >= goal[name] for name in seen), 60, "sampled", interval=0.01)

            class Observed(acceptance.Handoff):
                def fast(self):
                    super().fast()
                    seen["fast"] += 1

                def slow(self):
                    super().slow()
                    seen["slow"] += 1

            def classified(*arguments):
                seen["cli"] += 1
                return classify(*arguments)

            def exchange():
                sampled()
                state.alive, state.holders = {old}, {old}
                sampled()
                state.hosts, state.holders, state.alive = set(), set(), set()
                sampled()
                if handoff:
                    installed.rename(Path(root) / "old.app")
                    fresh.rename(installed)
                sampled()
                world.version = acceptance.NEW_VERSION
                world.now = time.time()
                world.started[new] = int(world.now)
                world.app = new
                world.request("/appcast.xml")
                if foreign == "packet":
                    world.requests[-1]["pid"] = new + 1
                state.alive, state.hosts, state.holders = {new}, {new}, {new}

            class Bridge:
                def call(self, action, **_):
                    if action == "status-item":
                        return True
                    if action == "launch":
                        world.started[old] = int(time.time())
                        state.hosts = {old}
                        return old
                    acceptance.check(all(seen.values()), "restart asked for before every observer had started")
                    threading.Thread(target=exchange, daemon=True).start()

            def sleep(seconds):
                if seconds != 10:
                    return time.sleep(min(seconds, 0.05))
                sampled()
                # A different instance takes the same path after the handoff.
                if foreign == "pid":
                    world.started[new + 1] = int(time.time())
                    state.hosts = {new + 1}
                elif foreign == "reused":
                    world.started[new] += 1

            def signal_app(pid):
                self.signals.append(pid)
                state.hosts.discard(pid)
                state.alive.discard(pid)

            host = SimpleNamespace(
                installed=installed, run=lambda *_, **__: SimpleNamespace(returncode=0), alive=lambda pid: pid in state.alive,
                app_processes=lambda: [{"pid": pid, "uid": 0, "path": str(installed)} for pid in state.hosts],
                lock_owners=lambda: set(state.holders),
                started=world.started.__getitem__, signal=signal_app, identity=Host(world).identity, signature_valid=lambda: True,
                service_processes=lambda _: {child} & state.alive, tree=set, orphans=set, updaters=list, proxy_executables=list,
                bundle_inode=lambda: acceptance.Host.bundle_inode(host))
            clock = SimpleNamespace(time=time.time, monotonic=time.monotonic, sleep=sleep)
            (Path(root) / "evidence").mkdir(exist_ok=True)
            context = acceptance.Context(root, SimulatedFeed(world), Bridge(), host, SimulatedCapture(world), clock)
            context.proxy_attribution_proven = True
            self.context = context
            context.begin = lambda **_: {**host.identity(), "inode": installed.stat().st_ino}
            context.start_install = context.ready_to_relaunch = lambda: None
            original, classify, observer = acceptance.a7_blocked, acceptance.classify_cli, acceptance.Handoff
            acceptance.a7_blocked, acceptance.classify_cli, acceptance.Handoff = lambda: None, classified, Observed
            try:
                with contextlib.redirect_stdout(io.StringIO()):
                    return acceptance.run_scenario("a7", context)
            finally:
                acceptance.a7_blocked, acceptance.classify_cli, acceptance.Handoff = original, classify, observer

    def test_the_scenario_observes_from_before_the_restart(self):
        result = self.scenario()
        self.assertEqual((result["status"], result["reason"]), ("passed", None))
        self.assertEqual(self.signals, [self.NEW])
        self.assertEqual([p["pid"] for p in self.context.processes], [self.OLD, self.NEW])
        self.assertTrue(all(p["end"] is not None for p in self.context.processes))
        self.assertIn("1 个回环请求全部归到 App", str(result["steps"]))
        self.assertIn("更换的时点", str(self.scenario(handoff=False)["reason"]))

    def test_a7_never_adopts_a_different_process_or_its_request(self):
        for foreign in ("pid", "reused"):
            with self.subTest(foreign):
                result = self.scenario(foreign=foreign)
                self.assertEqual(result["status"], "failed")
                self.assertIn("交接时观察到的新宿主", result["reason"])
                self.assertEqual([p["pid"] for p in self.context.processes], [self.OLD])
                with self.assertRaisesRegex(Failure, "拒绝结束本场景未启动的 App"):
                    self.context.quit_if_running()
                self.assertEqual(self.signals, [])
        result = self.scenario(foreign="packet")
        self.assertEqual(result["status"], "failed")
        self.assertIn("回环请求归到 App", result["reason"])
        self.assertEqual(self.signals, [self.NEW])
        with self.assertRaisesRegex(Failure, "拒绝结束本场景未启动的 App"):
            self.context.stop_app(self.NEW + 1)
        self.assertEqual(self.signals, [self.NEW])


class BuildTests(unittest.TestCase):
    def test_candidate_permission_evidence_reports_modes_and_inaccessible_paths(self):
        with tempfile.TemporaryDirectory() as root:
            app = Path(root) / "AgentDeck.app"
            contents = app / "Contents"
            contents.mkdir(parents=True)
            metadata = contents / "Info.plist"
            metadata.touch()
            app.chmod(0o755)
            contents.chmod(0o700)
            metadata.chmod(0o600)
            host = acceptance.Host(root, app)
            record = host.bundle_access(app)
            self.assertEqual([record["key"][path]["mode"] for path in (".", "Contents", "Contents/Info.plist")],
                             ["0755", "0700", "0600"])
            self.assertEqual(record["key"]["Contents/Helpers/agentdeck"], {"errno": 2})
            self.assertEqual((record["inspected"], record["inaccessible_count"]), (3, 0))

            resources = contents / "Resources"
            resources.mkdir()
            for index in range(14):
                (resources / f"item-{index:02}").touch()
            (contents / "alias").symlink_to(resources, target_is_directory=True)
            with patch.object(os, "access", side_effect=lambda path, _: Path(path).parent != resources):
                inaccessible = host.bundle_access(app)
            self.assertEqual((inaccessible["inspected"], inaccessible["inaccessible_count"]), (19, 14))
            self.assertIn("Contents/Resources/item-00", inaccessible["inaccessible_examples"])
            self.assertEqual(len(inaccessible["inaccessible_examples"]), 10)

    def test_bundle_permission_report_marks_directories_it_could_not_scan(self):
        with tempfile.TemporaryDirectory() as root:
            app = Path(root) / "AgentDeck.app"
            (app / "Contents").mkdir(parents=True)
            list_entries = Path.iterdir

            def deny_contents(path):
                if path.name == "Contents":
                    raise PermissionError(13, "fixture denies listing")
                return list_entries(path)

            with patch.object(Path, "iterdir", deny_contents):
                report = acceptance.Host(root, app).bundle_access(app)
            self.assertEqual((report["inspected"], report["unscanned"]), (2, {"Contents": 13}))

    def test_bundle_signature_evidence_keeps_codesign_error(self):
        with tempfile.TemporaryDirectory() as root:
            app = Path(root) / "AgentDeck.app"
            host = acceptance.Host(root, app)
            stderr = "AgentDeck.app: a sealed resource is missing"
            with patch.object(host, "run", return_value=SimpleNamespace(returncode=1, stdout="", stderr=stderr)) as run:
                self.assertEqual(host.signature_report(), {"exit": 1, "stdout": "", "stderr": stderr})
                run.assert_called_once_with("codesign", "--verify", "--deep", "--strict", app, check_status=False)
                self.assertFalse(host.signature_valid())

    def test_counterexample_changes_only_signature_and_length(self):
        signature = base64.b64encode(bytes(range(64))).decode()
        source_text = (f'<rss xmlns:sparkle="{acceptance.SPARKLE_NS}"><channel><item><sparkle:version>110299</sparkle:version>'
                       f'<enclosure url="http://localhost:1/a.zip" length="7" sparkle:edSignature="{signature}"/>'
                       '</item></channel></rss>')
        with tempfile.TemporaryDirectory() as root:
            source, target = Path(root) / "a.xml", Path(root) / "b.xml"
            source.write_text(source_text)
            broken = acceptance.broken_signature(signature)
            acceptance.rewrite_enclosure(source, target, signature=broken)
            self.assertEqual(acceptance.read_enclosure(target), (broken, 7))
            self.assertNotEqual(broken, signature)
            self.assertEqual(len(base64.b64decode(broken)), 64)
            acceptance.rewrite_enclosure(source, target, signature=signature, length=9)
            self.assertEqual(acceptance.read_enclosure(target), (signature, 9))
            self.assertIn("<sparkle:version>110299</sparkle:version>", target.read_text())

    def test_template_has_a_source_for_every_field(self):
        template = (acceptance.ROOT / "scripts/sparkle-update-acceptance-record.md").read_text(encoding="utf-8")
        build = dict.fromkeys(("port", "commit", "team", "xcode", "sparkle", "old_build", "new_build", "old_sha256", "new_sha256"), "V")
        environment = dict.fromkeys(("GITHUB_EVENT_NAME", "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT", "GITHUB_REF", "GITHUB_SHA",
                                     "GITHUB_WORKFLOW_REF", "RUN_WORKFLOW_SHA", "TARGET_SHA", "CANDIDATE_BRANCHES",
                                     "CANDIDATE_PULLS", "ImageOS", "ImageVersion"), "V")
        with tempfile.TemporaryDirectory() as root:
            (Path(root) / "build.json").write_text(acceptance.json.dumps(build))
            values = acceptance.summary_values(Path(root), [], environment)
        filled = acceptance.fill_template(template.split("-->", 1)[1], values)
        self.assertNotIn("{{", filled)
        self.assertIn("首次重启前登记的扩展版本 | 本次未取得 |", filled)
        self.assertIn("App 只解析名称而不连接", filled)
        self.assertIn("App 经系统代理访问 Apple 自身服务", filled)
        self.assertIn("### 系统代理归属对照\n\n本次未取得", filled)
        self.assertIn("判读结论（含场景、目标和依据） **待填写**", filled)
        self.assertIn("mDNS 组播只在本地链路内传播", filled)
        self.assertIn("修复前场景末尾约 1 秒的出站可能未被记录", filled)
        self.assertEqual(filled.count("待填写"), 4)


class AuthorizationTests(unittest.TestCase):
    def test_system_job_distinguishes_absent_stopped_running_and_failed_query(self):
        host = acceptance.Host("/unused")
        with patch.object(host, "run") as run:
            label = acceptance.UPDATER_LABEL
            run.return_value = SimpleNamespace(returncode=113, stdout="", stderr=f'Could not find service "{label}" in domain for system')
            self.assertIsNone(host.system_job())
            run.return_value = SimpleNamespace(returncode=0, stdout=f"system/{label} = {{\n\tstate = waiting\n}}", stderr="")
            self.assertEqual(host.system_job(), 0)
            run.return_value = SimpleNamespace(returncode=0, stdout=f"system/{label} = {{\n\tpid = 42\n}}", stderr="")
            self.assertEqual(host.system_job(), 42)
            run.return_value = SimpleNamespace(returncode=1, stdout="", stderr="sudo: a password is required")
            with self.assertRaisesRegex(Failure, "无法查询"):
                host.system_job()

    """The rights are a dictionary here; no real policy is read or written."""

    def setUp(self):
        self.original = {"class": "user", "group": "admin", "created": 1.0, "version": 1}
        self.policy = {acceptance.AUTHORIZATION_RIGHTS[1]: dict(self.original)}
        self.calls, self.ignored, self.hook = [], set(), lambda *_: None
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name) / "authorization"
        self.state = self.directory / "originals.json"

    def run_security(self, command, input=None, capture_output=True):
        verb, right = command[command.index("authorizationdb") + 1:][:2]
        self.calls.append((verb, right))
        self.hook(verb, right)
        if verb == "read":
            if right not in self.policy:
                return subprocess.CompletedProcess(command, 1, b"", b"NO (-60005)")
            return subprocess.CompletedProcess(command, 0, plistlib.dumps(self.policy[right]), b"YES (0)")
        if (verb, right) in self.ignored:
            return subprocess.CompletedProcess(command, 1, b"", b"NO (-60005)")
        if verb == "remove":
            self.policy.pop(right, None)
        else:
            rule = {"class": "rule", "rule": ["allow"]} if command[-1] == "allow" else plistlib.loads(input)
            self.policy[right] = {**rule, "modified": 9.0, "version": 2}
        return subprocess.CompletedProcess(command, 0, b"", b"YES (0)")

    def rights(self):
        return acceptance.AuthorizationRights(self.directory, run=self.run_security)

    def test_restores_a_rule_and_removes_a_right_that_did_not_exist(self):
        custom, system = acceptance.AUTHORIZATION_RIGHTS
        with self.rights():
            self.assertTrue(all(acceptance.is_allow_rule(self.policy[right]) for right in (custom, system)))
        self.assertNotIn(custom, self.policy)
        self.assertIn(("remove", custom), self.calls)
        self.assertNotIn(("remove", system), self.calls)
        self.assertEqual(self.policy[system]["group"], "admin")

    def test_refused_write_restores_and_names_the_stage(self):
        custom, system = acceptance.AUTHORIZATION_RIGHTS
        self.ignored = {("write", system)}
        with self.assertRaisesRegex(Failure, "改写授权策略"), self.rights():
            self.fail("the body must not run")
        self.assertNotIn(custom, self.policy)
        self.assertEqual(self.policy[system], self.original)

    def test_incomplete_restore_is_a_failure(self):
        self.ignored = {("remove", acceptance.AUTHORIZATION_RIGHTS[0])}
        with self.assertRaisesRegex(Failure, "没有恢复为不存在"), self.rights():
            pass
        # The other right was still restored, and the record stays for a retry.
        self.assertEqual(self.policy[acceptance.AUTHORIZATION_RIGHTS[1]]["group"], "admin")
        self.assertTrue(self.state.exists())
        self.ignored.clear()
        self.assertTrue(self.rights().restore())
        self.assertNotIn(acceptance.AUTHORIZATION_RIGHTS[0], self.policy)
        self.assertFalse(self.state.exists())

    def assert_restored(self):
        custom, system = acceptance.AUTHORIZATION_RIGHTS
        self.assertNotIn(custom, self.policy)
        self.assertEqual((self.policy[system]["class"], self.policy[system]["group"]), ("user", "admin"))
        self.assertFalse(self.state.exists())

    def test_a_termination_signal_in_the_window_restores_both_rights(self):
        for number in acceptance.TERMINATION_SIGNALS:
            with self.subTest(number), self.assertRaises(Interrupted) as stopped, acceptance.interruptible(), self.rights():
                self.assertEqual(self.state.stat().st_mode & 0o777, 0o600)
                os.kill(os.getpid(), number)
                time.sleep(5)
            self.assertEqual(stopped.exception.signum, number)
            self.assert_restored()

    def test_a_signal_between_the_writes_or_during_the_restore_still_restores(self):
        custom, system = acceptance.AUTHORIZATION_RIGHTS
        for moment in (("write", custom), ("remove", custom)):
            fired = []

            def interrupt(*call):
                if call == moment and not fired:
                    fired.append(call)
                    os.kill(os.getpid(), signal.SIGTERM)
            self.hook = interrupt
            with self.subTest(moment), self.assertRaises(Interrupted), acceptance.interruptible(), self.rights():
                pass
            self.assertTrue(fired)
            self.assert_restored()

    def test_every_command_unwinds_on_a_termination_signal(self):
        original, unwound = acceptance.command_restore, []

        def stopped(_):
            try:
                os.kill(os.getpid(), signal.SIGTERM)
                time.sleep(5)
            finally:
                unwound.append(True)
        acceptance.command_restore = stopped
        # Without the handler the signal would end this test run instead.
        previous = signal.signal(signal.SIGTERM, lambda *_: None)
        try:
            with contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(acceptance.main(["restore", "--work-dir", "/unused"], HOSTED), 128 + signal.SIGTERM)
        finally:
            acceptance.command_restore = original
            signal.signal(signal.SIGTERM, previous)
        self.assertTrue(unwound)

    def test_a_killed_run_leaves_a_record_the_cleanup_restores(self):
        self.rights().open()
        self.assertTrue(self.state.exists())
        # Another process: nothing but the file is left of the first one.
        self.assertTrue(self.rights().restore())
        self.assert_restored()
        self.assertFalse(self.rights().restore())
        with contextlib.redirect_stdout(io.StringIO()) as shown:
            self.assertEqual(acceptance.main(["restore", "--work-dir", str(self.directory.parent)], HOSTED), 0)
        self.assertIn("没有需要恢复", shown.getvalue())

    def test_both_the_first_and_the_restore_error_are_reported(self):
        custom, system = acceptance.AUTHORIZATION_RIGHTS
        self.ignored = {("write", system), ("remove", custom)}
        with self.assertRaisesRegex(Failure, f"改写授权策略：{system}.*恢复授权策略失败：{custom}"), self.rights():
            self.fail("the body must not run")
        self.setUp()
        self.ignored = {("remove", custom)}
        with self.assertRaisesRegex(Failure, f"scenario.*恢复授权策略失败：{custom}"), self.rights():
            raise Failure("scenario")
        self.setUp()
        self.ignored = {("remove", custom)}
        with self.assertRaisesRegex(Interrupted, f"收到信号.*恢复授权策略失败：{custom}"), acceptance.interruptible(), self.rights():
            os.kill(os.getpid(), signal.SIGTERM)
            time.sleep(5)

    def test_other_read_errors_are_not_absence(self):
        broken = lambda *_, **__: subprocess.CompletedProcess([], 1, b"", b"NO (-60008)")
        with self.assertRaisesRegex(Failure, "无法读取授权项"), acceptance.AuthorizationRights(self.directory, run=broken):
            self.fail("the body must not run")


if __name__ == "__main__":
    unittest.main()
