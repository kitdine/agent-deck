"""Explicit fixture observation assignments and fail-closed classifications."""

from dataclasses import dataclass

BASELINES = {
    "i1": ("warm", "claude"), "i2": ("anonymous-usage", "antigravity"), "codex": ("matched", "codex"),
}
CLIENTS = ("codex", "claude", "antigravity")
RECEIPTS = "quota-visibility-v1.json"
FAULT = "quota-delivery-fault-v1"
SNAPSHOT = "desktop-snapshot-v1.json"
NS = 1_000_000_000
STEP_WINDOW = 180 * NS
BARRIER_WINDOW = 30 * NS
WITHDRAWAL_LIMIT = 600 * NS
WITHDRAWAL_LIMIT_WINDOW = 630 * NS
RESTART_DOWNTIME = 1200 * NS
STOPPED_DOWNTIME = 600 * NS


def full_refresh(scenario, index, step):
    baseline = BASELINES.get(scenario)
    return index == 0 or (baseline is not None and step == baseline[0])


def destinations_match(row):
    """Whether the exact bytes captured from the source are present at readback."""
    if not isinstance(row, dict):
        return None
    source, dest = row.get("source_sha256"), row.get("destination_sha256")
    stamp = row.get("readback", {})
    if not isinstance(source, str) or not isinstance(dest, str) or not isinstance(stamp.get("uptime_ns"), int):
        return None
    return row.get("bytes_match") is True and source == dest


def sample_timing(group, start, end, *, allow_unlocked=False):
    """Bound request, lock, seal and return to one observation interval."""
    if not isinstance(start, int) or not isinstance(end, int):
        return None
    stages = {}
    for stage in ("requested", "sealed", "returning"):
        rows = [row for row in group if row.get("stage") == stage]
        if len(rows) != 1:
            return None
        stages[stage] = rows[0]
    if any(row.get("stage") == "barrier-timeout" for row in group):
        return None
    pids = [row.get("pid") for row in group]
    if any(type(pid) is not int or pid <= 0 for pid in pids):
        return None
    if len(set(pids)) != 1:
        return False
    request, seal, returned = (stages[stage].get("uptime_ns") for stage in stages)
    authorized = stages["sealed"].get("authorized_uptime_ns")
    if authorized is None and allow_unlocked:
        authorized = seal
    times = (start, request, authorized, seal, returned, end)
    if not all(isinstance(value, int) for value in times):
        return None
    return list(times) == sorted(times)


def baseline_state(client, ack, rows, samples, start, next_start=None):
    """Shared first-publication proof for advancement and collection."""
    by_file = {row["file"]: row for row in rows}
    receipt = by_file.get(RECEIPTS, {})
    allowed = receipt.get("receipt_readback", {}).get(client)
    if not isinstance(ack, dict) or not isinstance(allowed, dict) or not isinstance(start, int):
        return None
    counts = ack.get("windows")
    if not isinstance(counts, dict) or not isinstance(counts.get(client), int):
        return None
    envelope, revision = ack.get("desktop_envelope"), ack.get("desktop_revision")
    if envelope is False or counts[client] <= 0 or allowed.get("allowed") is False:
        return False
    if envelope is not True or not isinstance(revision, int) or ack.get("full_refresh") is not True:
        return None
    if allowed.get("allowed") is not True or destinations_match(receipt) is not True:
        return None
    key = {field: allowed.get(field) for field in ("publication_id", "withdrawal_sequence")}
    if not all(isinstance(value, int) for value in key.values()):
        return None
    draft = by_file.get(f"quota-snapshot-v1.{client}.{key['publication_id']}.json")
    if destinations_match(draft) is not True or draft["destination_sha256"] == "absent":
        return None
    acknowledged = ack.get("uptime_ns")
    if not isinstance(acknowledged, int):
        return None
    boundary = max(row["readback"]["uptime_ns"] for row in (receipt, draft))
    end = min(start + STEP_WINDOW, next_start - 1) if isinstance(next_start, int) else start + STEP_WINDOW
    if not start <= acknowledged <= boundary < end:
        return False
    providers = []
    for provider in ("snapshot", "timeline"):
        proofs = []
        for event in samples:
            if (event.get("stage"), event.get("provider")) != ("sealed", provider):
                continue
            sample = event.get("sample")
            if not isinstance(sample, str) or event.get("publications", {}).get(client) != key:
                continue
            group = [item for item in samples if item.get("sample") == sample and item.get("provider") == provider]
            counts = [entry.get("windows") for entry in event.get("entries", [])]
            if not counts or not all(isinstance(row, dict) and isinstance(row.get(client), int) for row in counts):
                proofs.append(None)
            else:
                proofs.append(False if any(row[client] <= 0 for row in counts)
                              else sample_timing(group, boundary + 1, end))
        providers.append(merge_truth(proofs))
    return require_all(providers)


@dataclass(frozen=True)
class Expectation:
    mode: str
    value: str = ""
    earliest: int = 0
    latest: int | None = STEP_WINDOW

    def check(self, observed, offset):
        if self.mode == "n/a":
            return True
        if observed is None:
            return None
        matches = observed if self.mode == "required" else not observed
        if not matches:
            return False
        if offset is None:
            return None
        return self.earliest <= offset and (self.latest is None or offset <= self.latest)


def need(value, earliest=0, latest=STEP_WINDOW):
    return Expectation("required", value, earliest, latest)


def forbid(value):
    return Expectation("forbidden", value)


NA = Expectation("n/a")
SURFACES = ("menu-bar", "small", "medium", "large", "extra-large")
PROVIDERS = ("snapshot", "timeline")
ROUTES = {"unknown-route", "third-party", "official-route"}
WITHDRAWALS = {"deny", "expired", "removed", "approved"}

# Additional evidence must have a cell even when its observation is missing.
PRODUCER_CASES = {
    "i1": {"cold", "missed-round", "reset", "idle-40", "idle-60"},
    "i2": {"cold", "anonymous-usage", "warm", "switch", "partial"},
    "codex": {"identity-only", "usage-only", "matched", "conflict"},
    "healthy-cadence": {"reset", "weekly-expiry", "five-minute", "fifteen-minute",
                        "thirty-minute", "idle-double", "due", "due-plus-interval"},
    "stopped": {"past-reset", "past-identity-cutoff"},
    "upgrade": {"codex-failed", "no-windows"},
}


def producer_detail(scenario, name):
    return (name in PRODUCER_CASES.get(scenario, ()) or name.startswith("unchanged")
            or name in {"fail", "long-failure", "offline", "failed", "signout", "file-b",
                        "invalid-settings", "verified-root", "priming"}
            and (name != "offline" or scenario != "upgrade"))


def handoff_point(action):
    return tuple(action.removeprefix("pause-").split("-", 1)) if action.startswith("pause-") else None

# Each scenario chooses its projections here. Unknown actions fail matrix
# construction. 'proof' requires a complete observed snapshot, not success.
ACTIONS = {
    "observe": "proof", "interval-5": "plan", "interval-15": "plan", "interval-30": "plan",
    "claude-a": "figures", "claude-b": "changed-account", "claude-repeat": "unchanged-amounts",
    "claude-fail": "failed", "claude-reset-clock": "previous-period", "claude-partial": "figures",
    "claude-unreadable": "anonymous", "claude-file-a": "figures", "claude-file-b": "withdrawn",
    "late": "same-values", "claude-signout": "withdrawn", "agy-usage": "anonymous",
    "agy-a": "named", "agy-b": "changed-account", "agy-partial": "figures", "agy-fail": "failed",
    "agy-signout": "withdrawn", "agy-key-reset": "withdrawn", "agy-key-missing": "withdrawn",
    "codex-matched": "named", "codex-identity": "retained-anonymous", "codex-usage": "anonymous",
    "codex-fail": "failed", "codex-conflict": "anonymous", "codex-b": "changed-account",
    "codex-signout": "withdrawn", "restart": "proof", "all": "figures",
    "quit": "stopped", "suspend": "stopped", "manual": "human", "comparison-timeout": "same-values",
    "wal-uncommitted": "same-values", "invalid-settings": "withheld-section",
    "root-unavailable": "withheld-section", "root-restored": "proof",
    "unknown-route": "route-unknown", "third-party": "route-third-party", "official-route": "route-official",
    "interrupt-approval": "stopped", "retry": "withdrawn", "deny-readback": "withdrawn",
    "recover": "withdrawn", "old-release": "legacy", "codex-empty": "success-empty",
    "lease-held": "anonymous", "lease-released": "anonymous", "disabled": "withdrawn",
    "release-widget": "withdrawn", "pause-snapshot-before-lock": "proof", "pause-timeline-before-lock": "proof",
    "pause-snapshot-after-lock": "proof", "pause-timeline-after-lock": "proof",
}

# Overrides are the contract for a named step, not inferred from existing data.
SCENES = {
    ("i1", "cold"): "empty", ("i2", "cold"): "empty",
    ("i1", "missed-round"): "expired", ("i1", "offline"): "failed",
    ("i1", "reset"): "previous-period", ("i2", "expiry"): "figures",
    ("i1", "same-generation-recovered"): "same-generation",
    ("i2", "same-generation-recovered"): "same-generation",
    ("healthy-cadence", "initial-interval"): "empty",
    ("healthy-cadence", "weekly-expiry"): "expired",
    ("healthy-cadence", "due"): "plan", ("healthy-cadence", "due-plus-interval"): "expired",
    ("healthy-cadence", "clock-back"): "figures",
    ("read-failure", "long-failure"): "failed",
    ("stopped", "after-quit"): "stopped", ("stopped", "close-lid"): "stopped",
    ("stopped", "after-lid"): "stopped", ("stopped", "after-suspend"): "stopped",
    ("stopped", "past-reset"): "stopped", ("stopped", "past-identity-cutoff"): "stopped",
    ("stopped", "switch-stopped"): "stopped", ("stopped", "widget-first"): "stopped",
    ("stopped", "resume-same"): "retained-figures",
    ("stopped", "resume-different"): "withdrawn", ("stopped", "app-first"): "anonymous",
    ("section-unavailable", "verified-root"): "withheld-section", ("section-unavailable", "cold"): "figures",
    ("section-unavailable", "root-restored"): "retained-figures",
    ("withdrawal-restart", "restart-after-20m"): "withdrawn",
    ("key-reset", "restart"): "withdrawn",
    ("claude-file-veto", "file-unreadable"): "withdrawn",
    ("claude-file-veto", "restart"): "withdrawn",
    ("same-account-interrupt", "before-restart"): "stopped",
    ("same-account-interrupt", "restart"): "figures",
    ("withdrawal-failure", "sleep"): "withdrawn",
    ("upgrade", "cold"): "legacy", ("upgrade", "unattempted"): "legacy",
    ("upgrade", "one-client"): "figures", ("upgrade", "same-account"): "anonymous",
    ("upgrade", "first-allowed"): "figures",
}

VIEW_BOTH = frozenset({
    "switch", "signout", "withdraw", "after-quit", "after-lid", "after-suspend", "past-reset",
    "past-identity-cutoff", "resume-same", "resume-different", "widget-first", "app-first",
    "before-restart", "restart", "before-limit", "at-limit", "after-limit", "after-restart",
    "restart-limit", "recover", "confirm", "first-allowed", "replace-account",
})
PRE_LIMIT = ("switch", "readback-failure", "before-sleep", "sleep", "after-sleep", "before-limit",
             "before-restart", "stop-before-limit", "restart-after-20m", "after-restart")
LIMIT = ("at-limit", "after-limit", "restart-limit")
STOPPED_PROBES = {
    "after-quit": "quit",
    "after-suspend": "suspend",
    "after-lid": "close-lid",
}
NO_APP_ACK = {"quit", "suspend", "interrupt-approval", "old-release", "manual"}
STOPPED_APP_STEPS = {"past-reset", "past-identity-cutoff", "switch-stopped"}


def expects_app_ack(scenario, name, action):
    return action not in NO_APP_ACK and not (scenario == "stopped" and name in STOPPED_APP_STEPS)


def limit_window(name):
    return 24 * 3600 * NS if name == "after-limit" else WITHDRAWAL_LIMIT_WINDOW


def case_client(scenario, action):
    if action.startswith("codex-") or scenario == "codex":
        return "codex"
    if action.startswith("agy-") or action in ROUTES or scenario in {"i2", "key-reset"}:
        return "antigravity"
    return "claude"


def expected_delivery(scenario, name, action, fault):
    if scenario.startswith("withdrawal-"):
        if name == "confirm":
            return "approved"
        if name == "recover" or (name == "readback-failure" and fault == "deny-write"):
            return "deny"
        if name == "switch":
            return {"deny-write": "removed", "all-writes": "pending", "all-channels": "blocked"}.get(fault, "deny")
        if name in LIMIT:
            if fault == "all-writes":
                return "expired"
            if fault == "all-channels":
                return "blocked"
        return None
    if scenario == "same-account-interrupt" and name in {"interrupt", "before-restart", "restart"}:
        return "approved" if name == "restart" else "retained"
    if scenario == "stopped" and name == "resume-different":
        return "deny"
    if SCENES.get((scenario, name), ACTIONS[action]) == "stopped":
        return "retained"
    if scenario == "section-unavailable" and action == "third-party":
        return "deny"
    if scenario == "upgrade" and action == "disabled":
        return None
    if scenario in {"key-reset", "claude-file-veto"} and name in {"file-unreadable", "restart"}:
        return "retained-denial"
    if action in {"claude-file-b", "agy-key-reset", "codex-signout", "agy-signout", "claude-signout", "disabled"}:
        return "deny"
    return None


def matrix(scenario, index, step, fault):
    name, _, action = step
    state = SCENES[(scenario, name)] if (scenario, name) in SCENES else ACTIONS[action]
    target = case_client(scenario, action)
    clients = {}
    delivery = expected_delivery(scenario, name, action, fault)
    handoff = handoff_point(action)
    route = scenario == "section-unavailable" and action in ROUTES
    legacy_step = scenario == "upgrade" and name != "old"
    unsampled = scenario == "handoff-race" and name == "withdraw"
    closed = state == "stopped" or scenario.startswith("withdrawal-") and fault in {"all-writes", "all-channels"} and (
        name in PRE_LIMIT or delivery == "blocked")
    phase = "before" if name in PRE_LIMIT else "limit" if name in LIMIT else None
    fault_case = scenario.startswith("withdrawal-") and fault in {"all-writes", "all-channels"}
    for client in CLIENTS:
        selected = client == target or action == "all" or scenario == "section-unavailable" and name == "cold"
        if state in {"stopped", "legacy", "human"}:
            app = NA
        else:
            app_state = ("same-root-unreadable" if scenario == "section-unavailable" and name in {"invalid-settings", "verified-root"}
                         else state)
            app = need(app_state) if selected else NA
        widget_state = ("stopped" if state == "stopped" else "proof" if state in {"human", "withheld-section"}
                        else "withdrawn" if delivery in {"deny", "expired", "removed"} and client == target
                        else "same-values" if closed and state != "stopped" and name not in LIMIT else state)
        if delivery == "blocked":
            widget_state = "same-values"
        if scenario == "withdrawal-restart" and name == "stop-before-limit" and not fault_case:
            widget_state = "withdrawn"
        widget = need(widget_state) if selected and name != "old" else NA
        if route:
            widget_state = {"unknown-route": "retained-anonymous", "third-party": "withdrawn",
                            "official-route": "retained-figures"}[action] if selected else "same-values"
            widget = need(widget_state)
            if not selected:
                app = need("same-values")
        if legacy_step:
            # Per-client legacy rules use the verified import and decision history.
            widget = NA if name not in {"one-client", "first-allowed", "replace-account", "disable"} or not selected else widget
        if unsampled or handoff:
            widget = NA
        if name == "release-snapshot" or name == "release-timeline":
            if selected:
                widget = need("withdrawn")
        receipt = need(delivery) if client == target and delivery else NA
        if route and not selected:
            receipt = need("retained")
        if receipt == NA and widget.mode == "required" and widget_state in {
            "figures", "plan", "same-values", "same-generation", "changed-account", "anonymous",
            "named", "failed", "previous-period", "expired", "retained-figures",
            "retained-anonymous", "unchanged-amounts",
        } and scenario != "upgrade":
            receipt = need("current-approval")
        if scenario == "upgrade" and name in {"one-client", "first-allowed"} and selected:
            receipt = need("current-approval")
        baseline = BASELINES.get(scenario)
        if baseline == (name, client):
            receipt = need("initial-approval")
        expired = NA
        pending = NA
        counter = NA
        if fault_case and client == target:
            if phase == "before":
                expired = forbid("expired")
                pending = need("pending") if fault == "all-writes" else forbid("pending")
                counter = (need("pending-budget", 589 * NS, 591 * NS) if name in {"before-restart", "stop-before-limit"}
                           else need("pending-budget", 0, WITHDRAWAL_LIMIT - 1))
            elif phase == "limit":
                expired = need("expired", WITHDRAWAL_LIMIT, limit_window(name)) if fault == "all-writes" else forbid("expired")
                counter = need("limit-budget", WITHDRAWAL_LIMIT, limit_window(name))
        reload = NA
        if client == target:
            if delivery in {"deny", "removed", "approved"} or (delivery == "expired" and name != "after-limit") or name in {
                "resume-same", "resume-different", "app-first", "first-allowed",
            }:
                reload = need("one-readback")
            elif scenario == "upgrade" and name in {"failed", "codex-failed", "no-windows", "disable"}:
                reload = need("one-readback")
            elif closed and not (scenario == "stopped" and name == "close-lid"):
                reload = forbid("production-reload")
        producer = need(state) if selected and state not in {"legacy", "stopped", "human", "withheld-section"} and action not in {
            "quit", "suspend", "old-release", "manual", "root-unavailable", "wal-uncommitted",
        } else NA
        if route and not selected:
            producer = need("same-values")
        if scenario in {"key-reset", "claude-file-veto"} and name in {"file-unreadable", "restart"}:
            producer = need("anonymous") if selected else NA
        if legacy_step and name in {"codex-failed", "no-windows"} and selected:
            producer = need("failure-without-figures" if name == "codex-failed" else "success-empty")
            app = NA
        elif legacy_step and name == "failed" and selected:
            producer, app = need("failure-without-figures"), NA
        elif legacy_step and name not in {"one-client", "first-allowed", "replace-account"}:
            producer, app = NA, NA
        clients[client] = {
            "producer": producer, "producer_detail": need("specialized readback") if client == target and producer_detail(scenario, name) else NA,
            "app": app, "snapshot": widget, "timeline": widget, "receipt": receipt,
            "pending": pending, "expired": expired, "reload": reload, "clock": counter,
        }
    views = {surface: {"last-delivered": need("picture") if name == "old" or name in VIEW_BOTH else NA,
                       "newly-observed": NA if name == "old" else need("picture")} for surface in SURFACES}
    return {"target": target, "clients": clients, "views": views,
            "bridge": need("readback") if name != "old" else NA}


@dataclass(frozen=True)
class Cell:
    channel: str
    subject: str
    expectation: Expectation
    detail: str = ""


def observation_cells(scenario, index, step, fault, plan):
    """All step findings are emitted by evaluating these assignments."""
    name, _, action = step
    target = plan["target"]
    yield Cell("step", "", need("step not recorded"))
    yield Cell("ack", "", need("App acknowledgement") if expects_app_ack(scenario, name, action) else NA)
    if action == "restart":
        yield Cell("launch", "", need("owned host launch and startup acknowledgement"))
    if name == "restart-after-20m" and scenario == "withdrawal-restart":
        yield Cell("downtime", "", need("twenty minutes between verified exit and launch", RESTART_DOWNTIME, None))
    if scenario == "stopped" and name in STOPPED_PROBES:
        yield Cell("stopped_duration", "", need("more than ten minutes stopped", STOPPED_DOWNTIME + 1, None),
                   STOPPED_PROBES[name])
    for filename in (SNAPSHOT, RECEIPTS, FAULT):
        yield Cell("bridge", filename, plan["bridge"])
    for client, checks in plan["clients"].items():
        for channel, expectation in checks.items():
            yield Cell(channel, client, expectation)
        if checks["receipt"].value in WITHDRAWALS:
            for provider in PROVIDERS:
                yield Cell("withdrawal", client, need(provider), provider)
        if scenario == "upgrade" and name != "old":
            phase = legacy_phase(name, client)
            yield Cell("legacy", client, need(phase))
            for provider in PROVIDERS:
                yield Cell("legacy_provider", client, need(phase), provider)
    for surface, views in plan["views"].items():
        for view, expectation in views.items():
            yield Cell("view", surface, expectation, view)
    special = {
        "old-release": ("legacy_import", "prelaunch isolated old-bundle and read-time evidence"),
        "wal-uncommitted": ("wal", "WAL App windows and revision retained"),
        "comparison-timeout": ("comparison", "timed out without advancing desktop revision"),
        "late": ("replay", "replay rejected after observing the newer revision"),
        "quit": ("process", "owned host quit observed"),
        "suspend": ("process", "owned host suspend observed"),
        "interrupt-approval": ("process", "owned host interrupt-approval observed"),
        "lease-held": ("lease", "writer lease held"),
        "lease-released": ("lease", "writer lease released"),
    }
    if action in special:
        channel, label = special[action]
        yield Cell(channel, target, need(label, BARRIER_WINDOW, None) if channel == "comparison" else need(label))
    if handoff_point(action):
        yield Cell("barrier", target, need("linked barrier release and authorization"))
    if scenario == "handoff-race" and action == "release-widget":
        for provider in PROVIDERS:
            yield Cell("fresh", target, need(provider), provider)
    if scenario == "section-unavailable" and name in {"invalid-settings", "verified-root", "root-unavailable"}:
        yield Cell("section", target, need("App quota section unavailable"))
    if scenario == "withdrawal-failure" and name == "after-sleep" and fault in {"all-writes", "all-channels"}:
        yield Cell("sleep", target, need("pre-deadline sleep paused withdrawal budget"))


def legacy_phase(name, client):
    # The old slot is independent per client. These actions prescribe the
    # first step where a decision is permitted and required for each client.
    if name == "disable":
        return "decided"
    if client == "codex":
        if name in {"one-client", "same-account", "first-allowed", "replace-account"}:
            return "decided"
        if name == "codex-failed":
            return "legacy-failure"
        if name == "no-windows":
            return "legacy-cleared"
    if client == "claude":
        if name in {"first-allowed", "replace-account"}:
            return "decided"
        if name in {"failed", "codex-failed", "no-windows", "lease-held", "lease-released", "one-client", "same-account"}:
            return "legacy-failure"
    return "legacy"


def collection_cells(teardown):
    yield Cell("collection_bridge", "", need("collection bridge could not establish readback"))
    for service in ("launch_services", "pluginkit"):
        status = teardown.get("registration", {}).get(service, "")
        yield Cell("rollback", service, need(f"{service} rollback not observed"), status)
    for error in teardown.get("cleanup_errors", []):
        yield Cell("cleanup_error", "", forbid(error))
    yield Cell("child", "", need("unverified fixture child exit"))


def reload_binding(intent, rows):
    files = intent.get("source_files")
    if not isinstance(files, dict) or not {RECEIPTS, SNAPSHOT, FAULT} <= files.keys():
        return None
    indexed = {row["file"]: row for row in rows}
    timestamps = []
    for name, sha in files.items():
        row = indexed.get(name)
        if destinations_match(row) is not True or row["destination_sha256"] != sha:
            return None
        timestamps.append(row["readback"]["uptime_ns"])
    return {"destination_files": files, "readback_uptime_ns": max(timestamps)}


def displayed_record(clients, target):
    if not isinstance(clients, list) or any(not isinstance(row, dict) or not isinstance(row.get("client"), str)
                                           for row in clients):
        return None
    # An explicitly captured complete projection means an absent client has
    # no figures. An absent projection does not establish that state.
    return next((row for row in clients if row["client"] == target), {"windows": []})


def original_figures(record):
    if not isinstance(record, dict) or not isinstance(record.get("windows"), list):
        return None
    windows = record["windows"]
    fields = ("key", "used_percent", "observed_at", "resets_at")
    # The Widget and Swift JSONEncoder omit optional null fields. A real
    # window still has its key and original read time; no clock is generated.
    if any(not isinstance(window, dict) or not isinstance(window.get("key"), str)
           or not isinstance(window.get("observed_at"), str) for window in windows):
        return None
    return sorted((tuple(window.get(key) for key in fields) for window in windows), key=lambda row: row[0])


def state_truth(state, record, prior=None, *, available=None, delivery=None):
    if state == "unsupported":
        return None
    if state == "withheld-section":
        return available is False if isinstance(available, bool) else None
    if state == "same-root-unreadable":
        figures, previous = original_figures(record), original_figures(prior)
        if figures is None or previous is None:
            return None
        return figures == previous and record.get("attribution_confirmed") is False
    figures = original_figures(record)
    if figures is None:
        return None
    if state in {"empty", "withdrawn"}:
        return not figures
    if state in {"success-empty", "failure-without-figures"}:
        return not figures and bool(record.get("failure")) == (state == "failure-without-figures")
    if state.startswith("route-"):
        applicable = record.get("applicable")
        attributed = record.get("attribution_confirmed")
        if type(applicable) is not bool or type(attributed) is not bool:
            return None
        reason = record.get("applicable_reason")
        context = (record.get("quota_context") or {}).get("reason")
        masked = (record.get("identity") or {}).get("email_masked")
        if state == "route-third-party":
            return not applicable and reason == "non_subscription" and context == "non_subscription" and not masked and not attributed and not figures
        previous = original_figures(prior)
        if not previous:
            return None
        if state == "route-unknown":
            return applicable and reason == "route_unknown" and context is None and not masked and not attributed and figures == previous
        return (applicable and reason is None and context is None and figures == previous
                and masked == (prior.get("identity") or {}).get("email_masked")
                and attributed == prior.get("attribution_confirmed"))
    if state in {"figures", "proof", "plan", "human"}:
        return any(isinstance(figure[1], (int, float)) for figure in figures)
    if state in {"previous-period", "expired"}:
        field = "previous_period" if state == "previous-period" else "expired"
        shown = [(window.get("display") or {}).get(field) for window in record["windows"]]
        if not shown:
            return False
        if not any(isinstance(v, bool) for v in shown):
            return None
        return True if True in shown else None if None in shown else False
    if state == "failed":
        if not figures:
            return False
        return bool(record["failure"]) if "failure" in record else None
    if state in {"anonymous", "named"}:
        belongs = record.get("attribution_confirmed")
        if not figures:
            return False
        return belongs == (state == "named") if isinstance(belongs, bool) else None
    if state == "same-generation":
        prior_delivery = (prior or {}).get("delivery", {})
        current_delivery = delivery or record.get("delivery", {})
        generations = [item.get("generation") for item in (prior_delivery, current_delivery) if isinstance(item, dict)]
        if not figures:
            return False
        return (len(generations) == 2 and generations[0] == generations[1]
                if len(generations) == 2 and all(isinstance(g, int) for g in generations) else None)
    if state == "changed-account":
        current_mask = (record.get("identity") or {}).get("email_masked")
        previous_mask = ((prior or {}).get("identity") or {}).get("email_masked")
        if not figures:
            return False
        if not isinstance(current_mask, str) or not isinstance(previous_mask, str):
            return None
        return current_mask != previous_mask and record.get("attribution_confirmed") is True
    if state in {"same-values", "stopped", "legacy"}:
        previous = original_figures(prior)
        if not previous:
            return None
        if previous != figures:
            return False
        if state in {"stopped", "same-values"} and "identity" in prior:
            def visible_account(fact):
                identity = fact.get("identity") or {}
                return (identity.get("email_masked"), fact.get("plan"))
            return visible_account(prior) == visible_account(record)
        return True
    if state in {"retained-figures", "retained-anonymous", "unchanged-amounts"}:
        previous = original_figures(prior)
        if not previous:
            return None
        if state == "unchanged-amounts":
            return [(key, percent, reset) for key, percent, _, reset in figures] == [
                (key, percent, reset) for key, percent, _, reset in previous]
        if state == "retained-anonymous":
            return figures == previous and record.get("attribution_confirmed") is False and not (
                record.get("identity") or {}).get("email_masked")
        return figures == previous
    return None


def observed_offset(record, event, clock="uptime_ns"):
    start = (record.get("step") or {}).get(clock)
    at = (event or {}).get(clock)
    if isinstance(start, int) and isinstance(at, int):
        return at - start
    return None


def merge_truth(values):
    """Do not erase a contrary sample because another was unobserved."""
    values = tuple(values)
    return False if False in values else True if True in values else None


def require_all(values):
    """A conjunction of required observations preserves both failure and absence."""
    values = tuple(values)
    return False if False in values else None if None in values else True
