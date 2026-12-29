"""Runner-only diagnostics. The acceptance scenarios do not call these probes."""
import json
import os
import re
import shutil
import signal
import subprocess
import time
from pathlib import Path
from uuid import uuid4

from sparkle_acceptance_log import LogBoundaryError, log_command, mark_log_boundary


class ProbeError(Exception):
    """The probe did not obtain enough evidence for a conclusion."""


def widget_registration_paths(text):
    lines = [line.strip() for line in text.splitlines() if line.strip()]
    fields = [line for line in lines if re.match(r"Path\s*=", line)]
    if any(not field.startswith("Path = ") for field in fields):
        raise ProbeError("could not determine Widget registration paths")
    if not fields and any(not re.fullmatch(r"(?:\(?0 plug-ins?\)?\.?|\(no matches\))", line) for line in lines):
        raise ProbeError("could not determine Widget registration paths")
    needs_path = False
    for line in lines:
        if entry := re.match(r"^\W*([\w.-]+)\(", line):
            if needs_path:
                raise ProbeError("could not determine Widget registration paths")
            needs_path = entry[1] == "com.kitdine.agentdeck.widget"
        elif line.startswith("Path = "):
            needs_path = False
    if needs_path:
        raise ProbeError("could not determine Widget registration paths")
    return [field.removeprefix("Path = ") for field in fields]


def clear_job_widget_registrations(paths, read_paths, unregister, work, keep=None):
    """Only remove literal Widget registration paths owned by this runner job."""
    roots = set()
    temporary = Path("/tmp")
    physical_temporary = temporary.resolve()
    for value in (work, os.environ.get("RUNNER_TEMP"), os.environ.get("GITHUB_WORKSPACE")):
        if not value or not Path(value).is_absolute():
            continue
        root = Path(value)
        physical = root.resolve()
        if physical == Path("/"):
            continue
        roots.update(((root, physical), (physical, physical)))
        if physical.is_relative_to(physical_temporary):
            roots.add((temporary / physical.relative_to(physical_temporary), physical))

    stale = list(dict.fromkeys(path for path in paths if path != keep))
    foreign = []
    for path in stale:
        candidate = Path(path)
        if (not candidate.is_absolute()
                or candidate.parts[-3:] != ("Contents", "PlugIns", "AgentDeckWidget.appex")
                or not candidate.parent.parent.parent.name.endswith(".app")
                or not any(candidate.is_relative_to(root) and candidate.resolve().is_relative_to(physical)
                           for root, physical in roots)):
            foreign.append(path)
    if foreign:
        raise ProbeError("Widget registrations outside this job: " + ", ".join(foreign))
    if not stale:
        return paths

    for path in stale:
        unregister(path)
    remaining = read_paths()
    unexpected = [path for path in remaining if path != keep]
    if unexpected:
        raise ProbeError("Widget registrations remain after job cleanup: " + ", ".join(unexpected))
    return remaining


def widget_reload_evidence(entries, pid, bundle_id, widget_id):
    """Classify the same bounded log observations in rehearsal and in flow."""
    observed = {"client": [], "handled": [], "arrived": [], "ignored": [], "unknown": []}
    ignored = f"Ignoring restricted or unknown extension {bundle_id}"
    target = re.escape(f"{bundle_id}::{widget_id}")
    # The verified chronod record refers to a specific timeline instance and
    # identifies the requesting process in the externalRequest source handle.
    handling = re.compile(rf"^\[{target}:[^\]\r\n]+\] Reload with configuration \[externalRequest\("
                          r"\[source:<BSProcessHandle: 0x[0-9a-fA-F]+; AgentDeck:(\d+); valid: YES>\],"
                          r" reason: WidgetCenterServer\)")
    arrival = re.compile(r"^(?:Setting|Error setting) last requested reload date for key: "
                         rf"<_ReloadStateKey: extensionBundleIdentifier={re.escape(widget_id)}, kind=([^>]+)>:")
    for entry in entries:
        if entry["pid"] == pid and entry["message"].startswith("reloadTimelines(ofKind:) - reloaded timelines of kind "):
            observed["client"].append(entry)
            continue
        if entry["process"] != "chronod" or bundle_id not in entry["message"]:
            continue
        message = entry["message"]
        request = handling.match(message)
        dated = arrival.match(message)
        if message == ignored:
            observed["ignored"].append(entry)
        elif dated:
            if dated[1] != "all":
                observed["arrived"].append(entry)
        elif (entry.get("level", "").casefold() in {"error", "fault"}
              or message.endswith(" for reason: extensionChanged")):
            continue
        elif request and request[1] == str(pid):
            observed["handled"].append(entry)
        elif "reload" in message.casefold():
            observed["unknown"].append(entry)
    return observed


def widget_reload_verdict(observed):
    if not observed["client"]:
        return "not_completed", "no WidgetKit client reload log for the probe PID"
    if observed["handled"]:
        return "positive", "chronod handled an externalRequest from this AgentDeck PID via WidgetCenterServer"
    if observed["arrived"]:
        return "manual_review", "chronod saw a kind-specific reload request but did not confirm handling"
    if observed["unknown"]:
        return "manual_review", "unrecognized chronod reload records require manual review"
    return "negative", "client logged a reload; no confirmed chronod handling in the observation window"


class RehearsalProbes:
    LABEL_PREFIX = "com.kitdine.agentdeck.rehearsal-auth."
    JOB_ABSENT = "Could not find service"
    APPLICATIONS = Path("/Applications")
    APP_PREFIX = "AgentDeck-Rehearsal-"

    def __init__(self, work, shielded):
        self.work = Path(work)
        self.directory = self.work / "rehearsal"
        self.evidence = self.work / "evidence"
        self.shielded = shielded
        self.job_state = self.directory / "job.json"
        self.widget_state = self.directory / "widget.json"

    def save(self, name, text):
        (self.evidence / name).write_text(text, encoding="utf-8")

    def state(self, path, value):
        self.directory.mkdir(mode=0o700, exist_ok=True)
        partial = path.with_name(f".{path.name}.{uuid4().hex}")
        try:
            with partial.open("x", encoding="utf-8") as stream:
                json.dump(value, stream)
                stream.flush()
                os.fsync(stream.fileno())
            os.link(partial, path)
        finally:
            partial.unlink(missing_ok=True)

    def run(self, *command, timeout=15, artifact=None, required=True):
        completed = subprocess.run([str(part) for part in command], capture_output=True, text=True,
                                   errors="replace", timeout=timeout)
        if artifact:
            self.save(artifact, f"exit={completed.returncode}\nstdout:\n{completed.stdout}\nstderr:\n{completed.stderr}")
        if required and completed.returncode:
            raise ProbeError(f"{command[0]}: exit {completed.returncode}: {completed.stderr.strip()[-400:]}")
        return completed

    def system_agent_pids(self):
        rows = self.run("/bin/ps", "-axo", "pid=,comm=", timeout=4).stdout.splitlines()
        return {int(pid) for pid, path in (row.strip().split(None, 1) for row in rows)
                if Path(path).name == "SecurityAgent"}

    def job(self, label, artifact=None):
        result = self.run("/usr/bin/sudo", "-n", "/bin/launchctl", "print", f"system/{label}",
                          artifact=artifact, required=False)
        if result.returncode == 0:
            return True
        if f'{self.JOB_ABSENT} "{label}"' in result.stderr + result.stdout:
            return False
        raise ProbeError(f"launchctl print: {result.stderr.strip() or result.stdout.strip()}")

    def cleanup_job(self):
        if not self.job_state.is_file():
            return "not_needed"
        label = json.loads(self.job_state.read_text(encoding="utf-8"))
        if not isinstance(label, str) or not re.fullmatch(re.escape(self.LABEL_PREFIX) + r"[0-9a-f]{32}", label):
            raise ProbeError("invalid rehearsal job cleanup marker")
        if self.job(label):
            self.run("/usr/bin/sudo", "-n", "/bin/launchctl", "bootout", f"system/{label}",
                     artifact="authorization-bootout.txt", required=False)
        if self.job(label, "authorization-cleanup-job.txt"):
            raise ProbeError("rehearsal system job remains registered")
        self.job_state.unlink()
        return "verified_absent"

    def build_authorization(self):
        self.directory.mkdir(mode=0o700, exist_ok=True)
        self.run("/usr/bin/xcrun", "clang", "-fobjc-arc", "-Wall", "-Wextra", "-Werror",
                 "-framework", "Foundation", "-framework", "Security", "-framework", "ServiceManagement",
                 Path(__file__).with_name("sparkle-rehearsal-authorization.m"), "-o", self.directory / "authorization-probe",
                 timeout=45, artifact="authorization-compile.txt")

    def authorization(self):
        """Called with the two allow rules already read back, as the runner user."""
        result = {"status": "not_completed", "cleanup": "not_needed", "steps": {}}
        if os.geteuid() == 0:
            return dict(result, reason="authorization probe requires the runner's ordinary user")
        executable = self.directory / "authorization-probe"
        self.directory.mkdir(mode=0o700, exist_ok=True)
        label = self.LABEL_PREFIX + uuid4().hex
        result["label"] = label
        initial, seen = set(), set()
        launched = False
        uid = self.directory / "authorization-uid"
        job_stderr = self.directory / "authorization-job-stderr"
        try:
            initial = self.system_agent_pids()
            if initial:
                raise ProbeError("SecurityAgent was already running before the probe")
            if self.job(label, "authorization-preflight-job.txt"):
                raise ProbeError("the private rehearsal job label is already occupied")
            self.state(self.job_state, label)
            stdout = self.evidence / "authorization-steps.txt"
            stderr = self.evidence / "authorization-errors.txt"
            with stdout.open("w") as out, stderr.open("w") as err:
                with subprocess.Popen([str(executable), label, str(uid), str(job_stderr)], stdout=out, stderr=err) as process:
                    launched = True
                    try:
                        deadline = time.monotonic() + 48
                        while process.poll() is None:
                            seen |= self.system_agent_pids()
                            if seen or time.monotonic() >= deadline:
                                break
                            time.sleep(0.25)
                    finally:
                        if process.poll() is None:
                            process.kill()
                        result["exit"] = process.wait(timeout=5)
            seen |= self.system_agent_pids()
            trace = stdout.read_text(encoding="utf-8")
            result["steps"] = self.authorization_statuses(trace)
            pending = [name for name in re.findall(r"^begin (\w+)$", trace, re.MULTILINE)
                       if name not in result["steps"]]
            result["key_lines"] = [line for line in trace.splitlines()
                                   if line.startswith("result ") or line in {f"begin {name}" for name in pending}]
            submit = result["steps"].get("SMJobSubmit")
            if submit == 0:
                deadline = time.monotonic() + 10
                while time.monotonic() < deadline:
                    if uid.is_file() and uid.stat().st_size:
                        break
                    time.sleep(0.25)
            try:
                result["registered_after"] = self.job(label, "authorization-observed-job.txt")
            except (OSError, ProbeError, subprocess.TimeoutExpired) as error:
                result["registration_error"] = str(error)
            if seen:
                result.update(status="negative", reason="a SecurityAgent process appeared")
            elif pending:
                result.update(reason=f"authorization API timed out: {pending[-1]}", timed_out=pending[-1])
            elif result["steps"].get("AuthorizationCopyRights") not in (None, 0):
                result.update(status="negative", reason="AuthorizationCopyRights denied or cancelled")
            elif submit not in (None, 0):
                reason = "SMJobSubmit authorization failed (4)" if submit == 4 else f"SMJobSubmit rejected the system job ({submit})"
                result.update(status="negative", reason=reason)
            elif submit == 0:
                raw_uid = uid.read_text(encoding="utf-8", errors="replace") if uid.is_file() else ""
                value = raw_uid.strip()
                result["uid"] = int(value) if value.isascii() and value.isdecimal() else None
                if result["uid"] is not None:
                    result.update(status="positive" if result["uid"] == 0 else "negative",
                                  reason="system job ran as root" if result["uid"] == 0 else "system job UID was not root")
                else:
                    result["reason"] = "SMJobSubmit accepted the job but no readable UID was produced"
            else:
                result["reason"] = "authorization sequence ended before observing SMJobSubmit"
        except (OSError, ProbeError, subprocess.TimeoutExpired) as error:
            result["reason"] = str(error)
        finally:
            result["security_agent_before"] = sorted(initial)
            result["security_agent_seen"] = sorted(seen)
            result["helper_launched"] = launched
            received = self.finish(result, self.cleanup_job, "authorization-cleanup.txt")
            for file, artifact in ((uid, "authorization-uid.txt"), (job_stderr, "authorization-job-stderr.txt")):
                if file.is_file():
                    try:
                        raw = file.read_bytes()
                        (self.evidence / artifact).write_bytes(raw)
                        if file == uid:
                            result.setdefault("key_lines", []).append("UID stdout: " + raw[:128].decode(errors="replace").rstrip())
                    except OSError as error:
                        result.setdefault("artifact_errors", []).append(f"{artifact}: {error}")
            self.save("authorization-probe.json", json.dumps(result, indent=2) + "\n")
            if received:
                signal.raise_signal(received[0])
        return result

    @staticmethod
    def authorization_statuses(text):
        return {name: int(code) for name, code in re.findall(r"^result (\w+) (-?\d+)$", text, re.MULTILINE)}

    def finish(self, result, cleanup, artifact):
        with self.shielded() as received:
            try:
                result["cleanup"] = cleanup()
                self.save(artifact, f"{result['cleanup']}\n")
            except (OSError, ValueError, ProbeError, subprocess.TimeoutExpired) as error:
                result["cleanup"] = "failed"
                self.save(artifact, f"failed: {error}\n")
        return received

    def widget_registration(self, widget_id, artifact=None):
        result = self.run("/usr/bin/pluginkit", "-m", "-A", "-D", "-vv", "-i", widget_id, artifact=artifact)
        return widget_registration_paths(result.stdout)

    def cleanup_widget(self, widget_id):
        if not self.widget_state.is_file():
            return "not_needed"
        path = json.loads(self.widget_state.read_text(encoding="utf-8"))
        if not isinstance(path, str) or not re.fullmatch(re.escape(str(self.APPLICATIONS / self.APP_PREFIX)) + r"[0-9a-f]{32}\.app", path):
            raise ProbeError("invalid copied Widget App cleanup marker")
        app = Path(path)
        extension = app / "Contents/PlugIns/AgentDeckWidget.appex"
        if str(extension) in self.widget_registration(widget_id):
            self.run("/usr/bin/pluginkit", "-r", extension, artifact="widget-unregister.txt", required=False)
        if str(extension) in self.widget_registration(widget_id, "widget-cleanup-registration.txt"):
            raise ProbeError("copied Widget extension is still registered")
        if os.path.lexists(app):
            shutil.rmtree(app)
        self.widget_state.unlink()
        return "verified_unregistered_and_removed"

    def sign_widget_copy(self, app):
        contents = app / "Contents"
        frameworks = contents / "Frameworks"
        sparkle = frameworks / "Sparkle.framework/Versions/Current"
        nested = sorted((sparkle / "XPCServices").glob("*.xpc"))
        nested += [sparkle / "Autoupdate", sparkle / "Updater.app", contents / "Helpers/agentdeck"]
        nested += sorted(frameworks.glob("*.framework"))
        nested += [contents / "PlugIns/AgentDeckWidget.appex", app]
        for target in nested:
            self.run("/usr/bin/codesign", "--force", "--sign", "-", "--timestamp=none", "--options", "0",
                     "--preserve-metadata=entitlements", "--generate-entitlement-der", target)
        self.run("/usr/bin/codesign", "--verify", "--deep", "--strict", app, artifact="widget-copy-verification.txt")
        for name, target in (("host", app), ("extension", nested[-2])):
            signed = self.run("/usr/bin/codesign", "--display", "--verbose=4", target,
                              artifact=f"widget-copy-{name}-signature.txt").stderr
            if "Signature=adhoc" not in signed or re.search(r"flags=[^\n]*\bruntime\b", signed):
                raise ProbeError(f"Widget probe {name} is not ad-hoc without Hardened Runtime")

    def log_boundary(self):
        return mark_log_boundary(self.work, self.run, clock=time)

    def wait_for_widget_discovery(self, boundary, bundle_id, widget_id, parse_log):
        identifier = f"<WidgetExtension - identifier: {bundle_id}::{widget_id},"
        predicate = ('process == "chronod" AND eventMessage BEGINSWITH "Added extensions:" '
                     f'AND eventMessage CONTAINS "{identifier}"')
        deadline = time.monotonic() + 10
        while (remaining := deadline - time.monotonic()) > 0:
            try:
                raw = self.run(*log_command(boundary.query_start, predicate), timeout=remaining).stdout
            except subprocess.TimeoutExpired:
                break
            self.save("widget-chronod-discovery.ndjson", raw)
            for entry in parse_log(raw, boundary):
                if (entry["process"] == "chronod" and entry["message"].startswith("Added extensions:")
                        and identifier in entry["message"]):
                    return entry
            time.sleep(min(0.25, max(0, deadline - time.monotonic())))
        raise ProbeError("no chronod Added extensions record for the copied Widget within 10 seconds")

    def widget(self, bundle_id, widget_id, reload_predicate, parse_log):
        result = {"status": "not_completed", "cleanup": "not_needed", "client": 0, "chronod": 0}
        source = self.work / "candidates/new/AgentDeck.app"
        app = self.APPLICATIONS / f"{self.APP_PREFIX}{uuid4().hex}.app"
        extension = app / "Contents/PlugIns/AgentDeckWidget.appex"
        try:
            original = self.run("/usr/bin/codesign", "--display", "--verbose=4", source).stderr
            if "Signature=adhoc" not in original:
                raise ProbeError("Widget probe requires an ad-hoc rehearsal candidate")
            if os.path.lexists(self.APPLICATIONS / "AgentDeck.app"):
                raise ProbeError("runner already has the canonical AgentDeck App")
            initial = self.widget_registration(widget_id, "widget-registration-before.txt")
            clear_job_widget_registrations(
                initial, lambda: self.widget_registration(widget_id, "widget-registration-after-job-cleanup.txt"),
                lambda path: self.run("/usr/bin/pluginkit", "-r", path, required=False), self.work)
            if os.path.lexists(app):
                raise ProbeError("the private rehearsal App path already exists")
            self.state(self.widget_state, str(app))
            self.run("/usr/bin/ditto", source, app, timeout=35, artifact="widget-copy.txt")
            self.sign_widget_copy(app)
            registering = self.log_boundary()
            self.run("/usr/bin/pluginkit", "-a", extension, artifact="widget-register.txt")
            if self.widget_registration(widget_id, "widget-registration-after.txt") != [str(extension)]:
                raise ProbeError("Widget extension was not registered uniquely at the copied path")

            discovery = self.wait_for_widget_discovery(registering, bundle_id, widget_id, parse_log)
            result["registration_seen_at"] = discovery["time"]
            result["key_lines"] = [f'chronod discovery: {discovery["message"]}']
            reload_boundary = self.log_boundary()
            result["started_at"] = time.time()
            with (self.evidence / "widget-reload-command.txt").open("w") as output:
                with subprocess.Popen([str(app / "Contents/MacOS/AgentDeck"), "--reload-widget-timelines"],
                                      stdout=output, stderr=output) as process:
                    result["pid"] = process.pid
                    try:
                        result["exit"] = process.wait(timeout=10)
                    finally:
                        if process.poll() is None:
                            process.kill()
                            process.wait(timeout=5)
            if result["exit"] != 0:
                raise ProbeError(f"Widget reload executable exited {result['exit']}")

            pid = result["pid"]
            deadline = time.monotonic() + 25
            while True:
                log = log_command(reload_boundary.query_start, reload_predicate(pid))
                raw = self.run(*log, timeout=45).stdout
                self.save("widget-reload-matches.ndjson", raw)
                observed = widget_reload_evidence(parse_log(raw, reload_boundary), pid, bundle_id, widget_id)
                status, reason = widget_reload_verdict(observed)
                if status == "positive" or time.monotonic() >= deadline:
                    break
                time.sleep(3)
            result.update(status=status, reason=reason, client=len(observed["client"]),
                          chronod=len(observed["handled"]), arrived=len(observed["arrived"]),
                          ignored=len(observed["ignored"]), unknown=len(observed["unknown"]))
            for group, label in (("client", f"client PID {pid}"), ("handled", "chronod"),
                                 ("arrived", "chronod arrival"), ("ignored", "chronod note"),
                                 ("unknown", "chronod unrecognized")):
                result["key_lines"].extend(f'{label}: {entry["message"]}' for entry in observed[group][:3])
            try:
                broad = self.run(*log_command(reload_boundary.query_start,
                                              f'process == "chronod" AND eventMessage CONTAINS "{bundle_id}"'), timeout=45)
                self.save("widget-chronod-by-bundle.ndjson", broad.stdout)
            except (OSError, ProbeError, subprocess.TimeoutExpired) as error:
                result["broad_log_error"] = str(error)
                self.save("widget-chronod-query-error.txt", f"{error}\n")
        except (OSError, ValueError, ProbeError, LogBoundaryError, subprocess.TimeoutExpired) as error:
            result["reason"] = str(error)
        finally:
            received = self.finish(result, lambda: self.cleanup_widget(widget_id), "widget-cleanup.txt")
            self.save("widget-probe.json", json.dumps(result, indent=2) + "\n")
            if received:
                signal.raise_signal(received[0])
        return result
