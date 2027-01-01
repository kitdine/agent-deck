"""Pure A8 observations. An omitted field never proves a negative."""

from collections import defaultdict
from datetime import datetime
from hashlib import sha256
import json

from quota_native_matrix import (
    BARRIER_WINDOW, CLIENTS, FAULT, NS, PROVIDERS, RECEIPTS, SNAPSHOT, STEP_WINDOW, WITHDRAWAL_LIMIT,
    need,
    baseline_state,
    collection_cells, destinations_match, displayed_record, handoff_point, matrix, merge_truth,
    observation_cells, observed_offset, original_figures, reload_binding, require_all, sample_timing, state_truth,
)


class Findings:
    def __init__(self):
        self.failures = []
        self.missing = []

    def __call__(self, name, observed):
        if observed is None:
            self.missing.append(name)
        elif not observed:
            self.failures.append(name)


def sampled_lifecycle(events):
    """A sample is usable only when its own request and return are observed."""
    stages = defaultdict(list)
    for event in events:
        stages[event.get("stage")].append(event)
    if stages["barrier-timeout"]:
        return None
    names = ("requested", "sealed", "returning")
    if any(len(stages[name]) != 1 for name in names):
        return None
    order = [stages[name][0].get("uptime_ns") for name in names]
    if any(not isinstance(value, int) for value in order):
        return None
    return order == sorted(order)


def adjudicate_withdrawal(boundary_ns, target, prior, samples, *, lifecycles=None):
    """Unexpected sealed old values are decisive even if their return is missing."""
    if not isinstance(boundary_ns, int) or prior is None:
        return [], ["withdrawal_boundary_or_prior_publication_missing"]
    failures, covered = [], set()
    for sample in samples:
        if sample.get("stage") != "sealed" or sample.get("provider") not in PROVIDERS:
            continue
        at = sample.get("authorized_uptime_ns")
        if not isinstance(at, int) or at <= boundary_ns:
            continue
        provider = sample["provider"]
        entries = sample.get("entries")
        if not isinstance(entries, list) or not entries or any(
                not isinstance(entry, dict) or not isinstance(entry.get("windows"), dict) for entry in entries):
            continue
        publication = sample.get("publications", {}).get(target)
        counts = [entry["windows"].get(target, 0) for entry in entries]
        if not all(type(count) is int and count >= 0 for count in counts):
            continue
        has_values = any(count > 0 for count in counts)
        if publication == prior and has_values:
            failures.append(f"{provider}: sealed old {target} publication after authorization boundary")
        elif publication is None and has_values:
            continue
        if lifecycles is None or sampled_lifecycle(lifecycles.get(sample.get("sample"), [])) is True:
            covered.add(provider)
    return sorted(set(failures)), sorted(set(PROVIDERS) - covered)


def publication(receipt):
    if not isinstance(receipt, dict):
        return None
    names = ("publication_id", "withdrawal_sequence")
    return {k: receipt[k] for k in names} if all(isinstance(receipt.get(k), int) for k in names) else None


def readback(rows, name, field):
    for row in reversed(rows):
        if row.get("file") == name and field in row:
            return row
    return {}


def classify_delivery(kind, target, prior, rows):
    """Return the observed delivery claim and its destination readback time."""
    if prior is None:
        return None, None
    receipt = readback(rows, "quota-visibility-v1.json", "receipt_readback")
    state = readback(rows, "quota-delivery-fault-v1", "fault_readback")
    current = receipt.get("receipt_readback", {}).get(target)
    mark = state.get("fault_readback", {}).get(target)
    if kind == "deny":
        return (None, None) if publication(current) is None else (
            current.get("allowed") is False and current["withdrawal_sequence"] > prior["withdrawal_sequence"],
            receipt.get("readback", {}).get("uptime_ns"))
    if kind in {"approved", "retained"}:
        if publication(current) is None:
            return None, None
        allowed = current.get("allowed") is True
        changed = current["publication_id"] > prior["publication_id"]
        unchanged = publication(current) == prior
        return allowed and (changed if kind == "approved" else unchanged), receipt.get("readback", {}).get("uptime_ns")
    if kind == "removed":
        name = f"quota-snapshot-v1.{target}.{prior['publication_id']}.json"
        observed = readback(rows, name, "destination_sha256")
        return (None, None) if not observed else (
            observed["destination_sha256"] == "absent", observed.get("readback", {}).get("uptime_ns"))
    expired = {"publication_id": prior["publication_id"],
               "withdrawal_sequence": prior["withdrawal_sequence"] + 1, "state": 2}
    if kind == "blocked":
        if publication(current) is None:
            return None, None
        if current.get("allowed") is False or publication(current) != prior or mark == expired:
            return False, None
        read = readback(rows, FAULT, "destination_sha256")
        if not read or (read["destination_sha256"] != "absent" and mark is None):
            return None, None
        draft = readback(rows, f"quota-snapshot-v1.{target}.{prior['publication_id']}.json", "destination_sha256")
        return (draft["destination_sha256"] != "absent", None) if draft else (None, None)
    if mark is None or mark.get("state") == 0:
        return None, None
    expected = expired if kind == "expired" else dict(expired, state=1)
    return mark == expected, state.get("readback", {}).get("uptime_ns")


def view_proof(observations, surface):
    rows = [row for row in observations if row.get("surface") == surface]
    if any(row.get("result") == "contradicts" and row.get("screenshot") for row in rows):
        return False
    if any(row.get("result") == "matches" and row.get("view") in {"last-delivered", "newly-observed"}
           and row.get("screenshot") and isinstance(row.get("from_wall_ns"), int)
           and isinstance(row.get("to_wall_ns"), int)
           and 0 <= row["from_wall_ns"] <= row["to_wall_ns"] for row in rows):
        return True
    return None


def live_pause(events, provider, point, step, now):
    ended = {event.get("sample") for event in events
             if event.get("stage") in {"barrier-timeout", "released", "returning"}}
    return any(event.get("step") == step and event.get("provider") == provider
               and event.get("stage") == point and event.get("sample") not in ended
               and isinstance(event.get("uptime_ns"), int) and isinstance(now, int)
               and 0 <= now - event["uptime_ns"] < BARRIER_WINDOW for event in events)


def hold_state(events, provider, point):
    matching = [event for event in events if event.get("provider") == provider]
    if any(event.get("stage") == "barrier-timeout" for event in matching):
        return None
    one = [event.get("uptime_ns") for event in matching if event.get("stage") == point]
    two = [event.get("uptime_ns") for event in matching if event.get("stage") == "released"]
    if len(one) != 1 or len(two) != 1 or not all(isinstance(value, int) for value in one + two):
        return None
    return 0 < two[0] - one[0] <= BARRIER_WINDOW


def barrier_evidence(events, provider, point, boundary):
    held = hold_state(events, provider, point)
    if held is not True:
        return held
    lifecycle = sampled_lifecycle(events)
    if lifecycle is not True:
        return lifecycle
    if not isinstance(boundary, int):
        return None
    marks = {row["stage"]: row.get("uptime_ns") for row in events}
    seal = next(event.get("authorized_uptime_ns") for event in events if event.get("stage") == "sealed")
    if not isinstance(seal, int):
        return None
    if point == "before-lock":
        return marks[point] < boundary < marks["released"] <= seal <= marks["returning"]
    return seal <= marks[point] < boundary < marks["released"] <= marks["returning"]


def publisher_seconds(ack, client):
    if ack is None or not isinstance(ack.get("pid"), int):
        return None
    facts = ack.get("withdrawal_timing", {}).get(client)
    if not isinstance(facts, dict):
        return None
    seconds = facts.get("elapsed")
    return seconds if type(seconds) in (int, float) else None


CLOCK_ROUNDING_NS = 1_000_000
MAX_UPTIME_SECONDS = (2**64 - 1) // NS


def delta_ns(before, after, clock="uptime_ns"):
    start, end = (before or {}).get(clock), (after or {}).get(clock)
    return end - start if type(start) is int and type(end) is int else None


def boot_elapsed(before, after):
    """Align Python observations across processes on Darwin's same-boot clock."""
    elapsed = delta_ns(before, after, "continuous_ns")
    if not (before or {}).get("boot_session") or not (after or {}).get("boot_session") or elapsed is None:
        return None, None
    return before["boot_session"] == after["boot_session"] and elapsed >= 0, elapsed


def same_session(before, after):
    if any(not isinstance((event or {}).get("process_session"), str) or not event["process_session"]
           or type(event.get("pid")) is not int for event in (before, after)):
        return None
    return (before["pid"], before["process_session"]) == (after["pid"], after["process_session"])


def counter_sample(ack, client):
    seconds = publisher_seconds(ack, client)
    if seconds is None:
        return None, None, None
    if not 0 <= seconds <= MAX_UPTIME_SECONDS:
        return False, None, None
    elapsed = round(seconds * NS)
    tick = ack["withdrawal_timing"][client].get("checked_at")
    arrival = ack.get("uptime_ns")
    if type(arrival) is not int or type(tick) not in (int, float):
        return None, elapsed, None
    if not 0 <= tick <= MAX_UPTIME_SECONDS:
        return False, elapsed, None
    if tick == 0 and ack["withdrawal_timing"][client].get("paused") == 1:
        return True, elapsed, arrival
    if tick == 0:
        return None, elapsed, None
    observed = round(tick * NS)
    return 0 < observed <= arrival, elapsed, observed


def timing_proof(ack, first, origin, rule, client, *, point=None):
    """Bound the publisher's claims by sampled uptime, including the delivery endpoint."""
    current_ok, elapsed, tick = counter_sample(ack, client)
    first_ok, previous, first_tick = counter_sample(first, client)
    session = same_session(first, ack)
    if require_all((current_ok, first_ok, session)) is not True:
        return require_all((current_ok, first_ok, session))
    start = (origin or {}).get("uptime_ns")
    if type(start) is not int:
        return None
    if not (start <= first_tick <= tick and 0 <= elapsed - previous <= tick - first_tick + CLOCK_ROUNDING_NS):
        return False
    if previous > first_tick - start + CLOCK_ROUNDING_NS or elapsed > tick - start + CLOCK_ROUNDING_NS:
        return False
    if not rule.check(True, elapsed):
        return False
    end = tick if point is None else (point or {}).get("uptime_ns")
    if type(end) is not int:
        return None
    if not tick <= end or end - first_tick < rule.earliest:
        return False
    # Below-limit observations constrain the counter, not the age of an
    # episode whose process may have slept or skipped one or more checks.
    if rule.earliest > 0:
        return rule.latest is None or end - first_tick <= rule.latest
    return True


def launch_proof(ack, launch):
    if not ack or not launch:
        return None
    began = (launch.get("started") or {}).get("uptime_ns")
    identified = (launch.get("identified") or {}).get("uptime_ns")
    at = ack.get("uptime_ns")
    if any(type(value) is not int for value in (launch.get("pid"), launch.get("version"), ack.get("pid"),
                                                 began, identified, at)):
        return None
    if not isinstance(ack.get("process_session"), str) or not ack["process_session"]:
        return None
    return launch["pid"] == ack["pid"] and began <= identified and began <= at


def restart_budget(ack, original, launch, pending, client):
    valid, elapsed, tick = counter_sample(ack, client)
    session = same_session(original, ack)
    bound = launch_proof(ack, launch)
    if session is True or elapsed is not None and elapsed >= WITHDRAWAL_LIMIT:
        return False
    if bound is False or valid is False:
        return False
    if session is None or bound is None or valid is None:
        return None
    started = launch["started"]["uptime_ns"]
    return require_all((0 <= elapsed <= tick - started + CLOCK_ROUNDING_NS, pending))


def downtime_proof(process, launch, logged, rule):
    if not process or process.get("confirmed") is not True or not launch or not logged:
        return None
    host = process.get("host") or {}
    old, new = host.get("version"), launch.get("version")
    if type(host.get("pid")) is not int or type(launch.get("pid")) is not int or type(old) is not int or type(new) is not int:
        return None
    aligned, elapsed = boot_elapsed(process.get("exit"), launch.get("started"))
    if aligned is not True:
        return aligned
    claimed = logged.get("elapsed_ns")
    if type(claimed) is not int:
        return None
    uptime = delta_ns(process.get("exit"), launch.get("started"))
    if uptime is None:
        return None
    # Wall time can be adjusted. Uptime may advance less than the continuous
    # clock while the machine sleeps, but both must be ordered on this boot.
    return old != new and 0 <= uptime <= elapsed + CLOCK_ROUNDING_NS and claimed == elapsed and rule.check(True, elapsed)


def reload_proof(events, dispatched, *, expected, rows):
    """A request counts only when it names the committed destination readback."""
    intents = [e for e in events if isinstance(e.get("reload_intent"), str)]
    production = [e for e in dispatched if e.get("reload_origin") == "production"]
    if len(intents) > expected or len(production) > expected:
        return False
    if not expected:
        return None  # An absent log alone does not establish absence of intent.
    by_id = {e["reload_intent"]: e for e in intents}
    missing = len(by_id) != expected or len(production) != expected
    for event in production:
        intent = by_id.get(event.get("reload_request"))
        files = (intent or {}).get("source_files")
        if not isinstance(files, dict) or not {RECEIPTS, SNAPSHOT, FAULT} <= files.keys():
            missing = True
            continue
        indexed = {row["file"]: row for row in rows}
        matches = [destinations_match(indexed.get(name)) for name in files]
        if False in matches or any(name in indexed and "destination_sha256" in indexed[name]
                                   and indexed[name]["destination_sha256"] != sha for name, sha in files.items()):
            return False
        binding = reload_binding(intent, rows)
        when = event.get("uptime_ns")
        if binding is None or not isinstance(when, int) or any(key not in event for key in binding):
            missing = True
            continue
        if any(event[key] != value for key, value in binding.items()) or when < binding["readback_uptime_ns"]:
            return False
    if missing:
        return None
    return True


def producer_proof(scenario, name, payload):
    producer = (payload or {}).get("production_projection", {}).get("presentation")
    if not producer or not producer.get("root"):
        return None
    if name in {"invalid-settings", "verified-root"}:
        available = producer.get("available")
        return not available if isinstance(available, bool) else None
    if not isinstance(producer.get("transaction"), dict):
        return None
    rows = producer.get("clients")
    if not isinstance(rows, list) or any(not isinstance(row, dict) or not isinstance(row.get("client"), str)
                                         or not isinstance(row.get("windows"), list) for row in rows):
        return None
    windows = {c["client"]: c["windows"] for c in rows}
    claude = windows.get("claude", [])
    short = next((w for w in claude if w.get("key") == "five_hour"), {})
    week = next((w for w in claude if w.get("key") == "seven_day"), {})
    if scenario == "stopped" and name in {"past-reset", "past-identity-cutoff"}:
        if not short or not week:
            return False
        return (short["used_percent"] == 82 and short.get("display", {}).get("previous_period") is True
                and week["used_percent"] == 57 and week.get("display", {}).get("previous_period") is False)
    if scenario == "healthy-cadence" and name in {"reset", "weekly-expiry", "due", "due-plus-interval"}:
        display = week.get("display") or {}
        start, now = display.get("expected_update_at"), payload.get("fixture_time")
        seconds = display.get("effective_interval_seconds")
        if not isinstance(start, str) or not isinstance(now, str) or not isinstance(seconds, int):
            return None
        previous_period = (short.get("display") or {}).get("previous_period")
        expired = display.get("expired")
        if not isinstance(expired, bool) or name in {"reset", "weekly-expiry"} and not isinstance(previous_period, bool):
            return None
        try:
            offset = (datetime.fromisoformat(now) - datetime.fromisoformat(start)).total_seconds()
        except (TypeError, ValueError):
            return None
        initial = name in {"reset", "weekly-expiry"}
        should_expire = name in {"weekly-expiry", "due-plus-interval"}
        return (seconds == (300 if initial else 3600) and (not initial or previous_period)
                and offset == (seconds if should_expire else 0) and expired == should_expire)
    if scenario == "healthy-cadence" and name in {"five-minute", "fifteen-minute", "thirty-minute", "idle-double"}:
        seconds = {"five-minute": 300, "fifteen-minute": 900, "thirty-minute": 1800, "idle-double": 3600}[name]
        return bool(week) and week.get("display", {}).get("effective_interval_seconds") == seconds
    if scenario == "i1" and name in {"missed-round", "reset"}:
        window = week if name == "missed-round" else short
        field = "expired" if name == "missed-round" else "previous_period"
        return (window.get("display") or {}).get(field)
    if scenario == "i1" and name in {"idle-40", "idle-60"}:
        seconds = 2400 if name == "idle-40" else 3600
        return bool(week) and week.get("display", {}).get("effective_interval_seconds") == seconds
    clients = {client["client"]: client for client in rows}
    counts = (payload or {}).get("simulated_calls")
    if scenario == "upgrade" and name in {"failed", "codex-failed", "no-windows"}:
        client = "claude" if name == "failed" else "codex"
        subject = clients.get(client)
        if not isinstance(counts, dict) or not isinstance(subject, dict) or "failure" not in subject:
            return None
        expected = "success-empty" if name == "no-windows" else "failure-without-figures"
        return require_all([counts.get(client + ".usage", 0) == 1, state_truth(expected, subject)])
    if name == "cold" and scenario != "upgrade":
        return not any(windows.values())
    if scenario == "codex" and name in {"identity-only", "usage-only", "matched", "conflict"}:
        if counts is None:
            return None
        identity, usage = counts.get("codex.identity", 0), counts.get("codex.usage", 0)
        return (identity, usage) == {"identity-only": (1, 0), "usage-only": (0, 1)}.get(name, (1, 1))
    if scenario == "i2" and name in {"anonymous-usage", "warm", "switch", "partial"}:
        agy = clients.get("antigravity", {})
        values = agy.get("windows") or []
        if not values or counts is None:
            return None
        if name in {"warm", "switch"}:
            return (len(values) == 4 and counts.get("agy.statusline", 0) > 0
                    and all(w.get("source") == "antigravity_statusline" for w in values)
                    and any(w["used_percent"] is None for w in values))
        if name == "anonymous-usage":
            return (len(values) == 4 and counts.get("agy.usage", 0) == 1 and not agy.get("attribution_confirmed")
                    and all(w.get("source") == "antigravity_quota" for w in values))
        return counts.get("agy.usage", 0) == 1 and any(w.get("source") == "antigravity_quota" for w in values)
    if name in {"fail", "long-failure", "offline", "failed"}:
        target = {"i2": "antigravity", "codex": "codex"}.get(scenario, "claude")
        subject = clients.get(target)
        return None if subject is None else bool(subject.get("failure") and subject.get("windows"))
    if name in {"signout", "file-b"}:
        target = {"i2": "antigravity", "key-reset": "antigravity", "codex": "codex"}.get(scenario, "claude")
        subject = clients.get(target)
        if subject is None:
            return None
        delivery = (subject.get("delivery") or {}).get("kind")
        return None if not delivery else not subject.get("windows") and delivery == "withdrawal"
    if name.startswith("unchanged") or name == "priming":
        return None if counts is None else counts.get("claude.usage", 0) == 1
    return None


def legacy_archive(record):
    proof = record.get("upgrade") or {}
    data = record.get("legacy_archive")
    if proof.get("provenance") != "isolated" or not isinstance(data, bytes):
        return None, None
    if sha256(data).hexdigest() != proof.get("snapshot_sha256"):
        return False, None
    try:
        old = json.loads(data)
        clients = old["subscription"]["clients"]
        if old.get("schema_version") != 1 or not all(
                original_figures(displayed_record(clients, client)) for client in CLIENTS):
            return False, None
    except (ValueError, KeyError, TypeError, AttributeError):
        return False, None
    return True, clients


def effective_plan(record):
    display = record.get("plan_display")
    identity_plan = (record.get("identity") or {}).get("plan")
    if isinstance(display, dict):
        if display.get("state") in {"known", "raw_only"}:
            return display.get("short_name")
        if display.get("state") in {"conflict", "unrecognized"}:
            return None
    return record.get("plan") or identity_plan


def legacy_truth(phase, actual, old, previous=None, *, persisted=False):
    figures = original_figures(actual)
    if figures is None:
        return None
    if phase == "decided":
        return not figures
    archived = original_figures(old)
    if not archived:
        return None
    if figures != archived:
        return False
    identity = (actual.get("identity") or {}).get("email_masked")
    old_identity = (old.get("identity") or {}).get("email_masked")
    attribution = actual.get("attribution_confirmed")
    if "unconfirmed" in phase:
        # Persisted masks remain useful for a later explicit account switch.
        # The same mask is permissible in provider bytes when attribution is
        # false: the reader uses that bit to suppress visible name and plan.
        if attribution is not False or identity not in (None, old_identity) or effective_plan(actual):
            return False
    elif (identity, attribution, effective_plan(actual)) != (
            old_identity, old.get("attribution_confirmed"), effective_plan(old)):
        return False
    if phase.endswith("failure"):
        return bool(actual.get("failure"))
    if phase == "legacy-cleared":
        if actual.get("failure"):
            return False
        return bool(previous.get("failure")) if isinstance(previous, dict) else None
    if phase == "legacy" and persisted:
        return actual.get("failure") == old.get("failure")
    return True


def destination_decision(rows, client):
    receipt = readback(rows, RECEIPTS, "destination_sha256")
    if not isinstance(receipt.get("readback", {}).get("uptime_ns"), int):
        return None
    raw = receipt.get("receipt_readback")
    pending = readback(rows, f"quota-pending-v1.{client}", "destination_sha256")
    if isinstance(raw, dict):
        if client in raw:
            return True
    elif receipt.get("destination_sha256") != "absent":
        return True if receipt.get("unreadable_receipt") is True else None
    # The explicit absent readback includes the per-client pending leaf.
    if not pending or not isinstance(pending.get("readback", {}).get("uptime_ns"), int):
        return None
    return pending["destination_sha256"] != "absent"


def projection(event, client):
    entries = event.get("entries")
    if not isinstance(entries, list) or not entries:
        return []
    out = []
    for entry in entries:
        counts, quota = entry.get("windows"), entry.get("quota")
        if not isinstance(counts, dict):
            out.append(None)
        elif isinstance(quota, dict):
            row = displayed_record(quota.get("clients"), client)
            if row is not None and (not isinstance(row.get("windows"), list) or len(row["windows"]) != counts.get(client, 0)):
                row = None
            out.append(row)
        else:
            out.append({"windows": []} if "quota" in entry and quota is None and counts.get(client, 0) == 0 else None)
    return out


def no_approved_draft(rows, client):
    receipt = readback(rows, RECEIPTS, "destination_sha256")
    if not isinstance(receipt.get("readback", {}).get("uptime_ns"), int):
        return None
    if receipt.get("destination_sha256") == "absent":
        return True
    items = receipt.get("receipt_readback")
    if not isinstance(items, dict):
        return None
    item = items.get(client)
    if item is None or item.get("allowed") is False:
        return True
    key = publication(item)
    if key is None or item.get("allowed") is not True:
        return None
    draft = readback(rows, f"quota-snapshot-v1.{client}.{key['publication_id']}.json", "destination_sha256")
    if not isinstance(draft.get("readback", {}).get("uptime_ns"), int):
        return None
    if draft["destination_sha256"] == "absent":
        return True
    slot = readback(rows, FAULT, "fault_readback").get("fault_readback", {}).get(client)
    return (isinstance(slot, dict) and slot.get("state") == 2
            and slot.get("publication_id") == key["publication_id"]
            and slot.get("withdrawal_sequence") == key["withdrawal_sequence"] + 1)


def zero_windows(event, client):
    entries = event.get("entries")
    if not isinstance(entries, list) or not entries:
        return None
    counts = [entry.get("windows") for entry in entries]
    if any(isinstance(row, dict) and isinstance(row.get(client), int) and row[client] > 0 for row in counts):
        return False
    return True if all(isinstance(row, dict) and row.get(client, 0) == 0 for row in counts) else None


def readonly_projection(rows, client):
    row = readback(rows, SNAPSHOT, "legacy_readback")
    value = row.get("legacy_readback")
    return (displayed_record(value, client), row.get("readback"))


def absence_proof(source, coverage):
    if any(isinstance(event.get("reload_intent"), str) or event.get("reload_origin") == "production" for event in source):
        return True, None
    if not isinstance(coverage, dict):
        return None, None
    opened, closed = coverage.get("opened"), coverage.get("closed")
    if not all(isinstance(value, int) for value in (opened, closed)):
        return None, None
    if closed <= opened or coverage.get("continuous_source") is not True:
        return None, None
    return False, {"uptime_ns": closed}


def same_legacy_codex_login(archived, exposure, *, failed):
    """The private input uses the same synthetic account in both RPC rounds."""
    if not isinstance(archived, dict) or not isinstance(exposure, dict):
        return None
    account = (archived.get("identity") or {}).get("email_masked")
    current = exposure.get("identity") or {}
    masked = current.get("email_masked")
    if archived.get("attribution_confirmed") is not True or not isinstance(account, str):
        return None
    if not isinstance(masked, str):
        return None
    return masked == account and current.get("state") == "identified" and (
        failed or current.get("quota_association") == "confirmed")


class StepEvidence:
    def __init__(self, scenario, fault, index, step, record, next_step, prior_record,
                 plan, lifecycles, local_samples, old, previous, archive):
        self.scenario, self.fault, self.index = scenario, fault, index
        self.name, _, self.action = step
        self.record, self.next_step, self.prior_record = record, next_step, prior_record
        self.plan, self.lifecycles, self.samples = plan, lifecycles, local_samples
        self.old, self.previous, self.archive = old, previous, archive
        self.ack = record.get("app") or {}
        self.rows = record.get("bridge", [])
        self.receipt = (readback(self.rows, RECEIPTS, "destination_sha256")
                        or readback(self.rows, RECEIPTS, "receipt_readback"))
        self.raw_producer = record.get("producer") or {}
        producer = self.raw_producer.get("production_projection", {}).get("presentation")
        self.producer = producer if producer and producer.get("root") and isinstance(producer.get("transaction"), dict) else {}
        self.source = record.get("source_events", [])
        self.start = (record.get("step") or {}).get("uptime_ns")
        self.end = None if not isinstance(self.start, int) else self.start + STEP_WINDOW
        following = (next_step or {}).get("uptime_ns")
        if isinstance(following, int) and self.end is not None:
            self.end = min(self.end, following - 1)

    def timed(self, rule, value, event=None, *, offset=None):
        if offset is None:
            offset = observed_offset(self.record, event)
        result = rule.check(value, offset)
        event_uptime = (event or {}).get("uptime_ns")
        if result is True and isinstance(self.end, int) and isinstance(event_uptime, int):
            return event_uptime <= self.end
        return result

    def receipt_value(self, client, signal):
        old = self.old.get(client)
        when = self.receipt.get("readback")
        item = self.receipt.get("receipt_readback", {}).get(client)
        if signal == "initial-approval":
            return baseline_state(client, self.ack, self.rows, self.samples, self.start,
                                  (self.next_step or {}).get("uptime_ns")), when
        if signal == "current-approval":
            if not publication(item):
                return None, when
            if item.get("allowed") is not True:
                return False, when
            draft = readback(self.rows, f"quota-snapshot-v1.{client}.{item['publication_id']}.json", "destination_sha256")
            matched = destinations_match(draft)
            return (matched and draft["destination_sha256"] != "absent" if matched is not None else None), when
        if signal == "retained-denial":
            earlier = readback(self.prior_record.get("bridge", []), RECEIPTS, "receipt_readback")
            prior_denial = earlier.get("receipt_readback", {}).get(client)
            if not publication(item) or not publication(prior_denial):
                return None, when
            return item.get("allowed") is False and item == prior_denial, when
        value, point = classify_delivery(signal, client, old, self.rows)
        if signal in {"approved", "retained"} and value is True:
            draft = readback(self.rows, f"quota-snapshot-v1.{client}.{item['publication_id']}.json", "destination_sha256")
            matched = destinations_match(draft)
            if matched is not True or draft["destination_sha256"] == "absent":
                value = False if draft and isinstance(draft.get("readback", {}).get("uptime_ns"), int) else None
        if signal == "blocked" and point is None:
            return value, when
        return value, {"uptime_ns": point}

    def boundary(self, client):
        signal = self.plan["clients"][client]["receipt"].value
        if signal not in {"deny", "expired", "removed", "approved"}:
            return None
        value, stamp = self.receipt_value(client, signal)
        return stamp.get("uptime_ns") if value is True and stamp else None

    def provider_state(self, cell, previous, *, legacy=False):
        client, rule = cell.subject, cell.expectation
        provider = cell.detail if legacy else cell.channel
        observations = []
        captured = self.receipt.get("receipt_readback", {}).get(client)
        receipt_rule = self.plan["clients"][client]["receipt"].value
        for event in self.samples:
            if (event.get("stage"), event.get("provider")) != ("sealed", provider):
                continue
            projected = projection(event, client)
            if not projected:
                continue
            seal = event.get("publications", {}).get(client)
            if legacy:
                old = displayed_record(self.archive, client)
                prior, _ = readonly_projection(self.prior_record.get("bridge", []), client)
                if rule.value == "legacy-cleared":
                    # The preceding step is the observed failed Codex legacy update.
                    previous = prior
                states = []
                for entry, row in zip(event["entries"], projected):
                    carried = entry.get("legacy")
                    if not isinstance(carried, list):
                        states.append(None)
                    elif rule.value == "decided":
                        states.append(client not in carried)
                    elif client not in carried:
                        states.append(False)
                    else:
                        states.append(legacy_truth(rule.value, row, old, previous))
                result = require_all(states)
            else:
                generation = (captured or {}).get("generation")
                if publication(captured) and seal == publication(captured) and type(generation) is int:
                    projected = [dict(row, delivery={"generation": generation}) if row is not None else None
                                 for row in projected]
                result = require_all(state_truth(rule.value, row, previous) for row in projected)
                if result is True and receipt_rule in {"current-approval", "initial-approval", "retained"}:
                    result = seal == publication(captured) if publication(seal) and publication(captured) else None
            if result is False:
                observations.append(False)  # Do not bury a contrary seal behind a missing return.
                continue
            fallback = legacy or rule.value in {"empty", "withdrawn"}
            if event.get("authorized_uptime_ns") is None:
                if not fallback:
                    observations.append(None)
                    continue
                result = require_all((result, no_approved_draft(self.rows, client))) if rule.value != "decided" else result
                read_at = self.receipt.get("readback", {}).get("uptime_ns")
                if not isinstance(read_at, int):
                    observations.append(None)
                    continue
                start = max(read_at + 1, self.start) if isinstance(self.start, int) else None
            else:
                start = self.start
            group = self.lifecycles.get(event.get("sample"), [])
            verdict = require_all((result, sample_timing(group, start, self.end, allow_unlocked=fallback)))
            observations.append(verdict)
            if verdict is True and not legacy and original_figures(projected[0]):
                self.remember(client, provider, projected[0])
        return merge_truth(observations)

    def remember(self, client, channel, row):
        self.new_previous[(client, channel)] = row
        if row.get("attribution_confirmed") is True and (row.get("identity") or {}).get("email_masked"):
            self.new_previous[(client, channel, "named")] = row

    def reference(self, client, channel, state):
        key = (client, channel, "named") if state == "changed-account" else (client, channel)
        return self.previous.get(key)

    def view_state(self, surface, view, rule):
        outcomes = []
        for item in self.record.get("views", []):
            if item.get("surface") != surface or item.get("view") != view:
                continue
            value = view_proof([item], surface)
            start, end = item.get("from_wall_ns"), item.get("to_wall_ns")
            if self.name == "old":
                at = (self.record.get("upgrade") or {}).get("captured_at_ns")
                outcomes.append(False if value is False else
                                require_all((value, 0 <= at - end <= at - start <= STEP_WINDOW))
                                if all(isinstance(t, int) for t in (at, start, end)) else None)
                continue
            following = (self.next_step or {}).get("wall_ns")
            if value is False or isinstance(following, int) and isinstance(end, int) and end >= following:
                outcomes.append(False)
            else:
                outcomes.append(require_all(rule.check(value, observed_offset(self.record, {"wall_ns": t}, "wall_ns"))
                                            for t in (start, end)))
        return merge_truth(outcomes)

    def restart_retry(self, client, operation):
        # The follow-up may observe the already retried order from startup.
        # Events from before the owned launch or after this ACK cannot prove it.
        stages = [(self.index, self.record)]
        if self.name == "after-restart":
            stages.append((self.index - 1, self.prior_record))
        launched = ((self.launch or {}).get("started") or {}).get("uptime_ns")
        acknowledged = self.ack.get("uptime_ns")
        if type(launched) is not int or type(acknowledged) is not int:
            return None
        for index, record in stages:
            began = (record.get("step") or {}).get("uptime_ns")
            if type(began) is not int:
                continue
            for event in record.get("source_events", []):
                when = event.get("uptime_ns")
                if (event.get("step") == index and event.get("source_operation") == operation
                        and event.get("client") == client and same_session(event, self.ack) is True
                        and type(when) is int and max(launched, began) <= when <= acknowledged):
                    return True
        return None

    def restart_pending(self, client):
        carried = self.fault == "all-writes"
        # A delivery attempt under all-channels still tries the slot write.
        # Under all-writes the slot can already be marked. The targeted
        # draft-removal fallback is logged when the renewed refusal fails.
        attempted = self.restart_retry(client, "draftRemove" if carried else "faultWrite")
        signalled = (self.ack.get("withdrawal_timing", {}).get(client) or {}).get("signalled")
        acknowledged = signalled == (1 if carried else 0) if type(signalled) in (int, float) else None
        if not carried:
            return require_all((attempted, acknowledged))

        original = self.old.get(client)
        slot = readback(self.rows, FAULT, "destination_sha256")
        marked, _ = classify_delivery("pending", client, original, self.rows)
        retained, _ = classify_delivery("retained", client, original, self.rows)

        def ordered_readback(row, value):
            if row.get("destination_sha256") == "absent":
                return None if value is None else False
            when = row.get("readback")
            delta = delta_ns(self.ack, when)
            return require_all((self.timed(need("restart readback"), value, when),
                                destinations_match(row), None if delta is None else delta >= 0))

        return require_all((attempted, acknowledged, ordered_readback(slot, marked),
                            ordered_readback(self.receipt, retained)))

    def timing(self, client, rule, *, point=None):
        if self.name in {"restart-after-20m", "after-restart"}:
            pending = self.restart_pending(client)
            if self.name == "after-restart":
                startup = self.restart_fault.ack if self.restart_fault else None
                pending = require_all((pending, same_session(startup, self.ack)))
            return restart_budget(self.ack, self.first_fault.ack if self.first_fault else None,
                                  self.launch, pending, client)
        restarted = self.name == "restart-limit"
        origin = (self.launch or {}).get("started") if restarted else (
            self.first_fault.record.get("step") if self.first_fault else None)
        reference = self.restart_fault if restarted else self.first_fault
        first = reference.ack if reference else None
        actual = self.prior_record.get("app") if self.name == "stop-before-limit" else self.ack
        verdict = timing_proof(actual, first, origin, rule, client, point=point)
        prior = self.prior_record.get("app")
        left_ok, left, left_at = counter_sample(prior, client)
        right_ok, right, right_at = counter_sample(actual, client)
        if left_ok is True and right_ok is True and same_session(prior, actual) is True:
            verdict = require_all((verdict, 0 <= right - left <= right_at - left_at + CLOCK_ROUNDING_NS))
        if self.name == "stop-before-limit":
            verdict = require_all((verdict, stopped_at_boundary(actual, self.record.get("process"))))
        return verdict

    def fault_state(self, channel, client, rule):
        old = self.old.get(client)
        values = []
        for row in self.rows + self.record.get("additional_readbacks", []):
            if row.get("file") != FAULT:
                continue
            slot = row.get("fault_readback", {}).get(client)
            if isinstance(slot, dict) and old is not None:
                expected = 1 if channel == "pending" else 2
                state = slot.get("state")
                if state == 0 and rule.mode == "required":
                    value = None
                else:
                    value = (state == expected and slot.get("publication_id") == old["publication_id"]
                             and slot.get("withdrawal_sequence") == old["withdrawal_sequence"] + 1)
            elif row.get("destination_sha256") == "absent":
                value = False if rule.mode == "forbidden" else None
            else:
                value = None
            when = row.get("readback")
            if channel != "expired" or rule.mode != "required" or value is not True:
                values.append(self.timed(rule, value, when))
                continue
            ack_delta = delta_ns(self.ack, when)
            ordered = ack_delta >= 0 if ack_delta is not None else None
            within_step = self.timed(need("expiry readback"), value, when)
            values.append(require_all((within_step, ordered, self.timing(client, rule, point=when))))
        return merge_truth(values)

    def evaluate(self, cell, contexts, all_samples):
        channel, client, rule, detail = cell.channel, cell.subject, cell.expectation, cell.detail
        label = rule.value
        if channel == "step":
            return label, True if self.record.get("step") else None
        if channel == "ack":
            if not self.ack:
                return label, None
            effective = self.record.get("step", {}).get("effective_action", self.action)
            if type(self.ack.get("step")) is not int or not isinstance(self.ack.get("action"), str):
                return label, None
            matching = self.ack["step"] == self.index and self.ack["action"] == effective
            matching = require_all((matching, same_session(self.ack, self.ack)))
            if matching and self.scenario == "upgrade" and self.name == "cold":
                envelope = self.ack.get("desktop_envelope")
                full = self.ack.get("full_refresh")
                matching = require_all((envelope if type(envelope) is bool else None,
                                        full if type(full) is bool else None))
            return label, self.timed(rule, matching, self.ack)
        if channel == "launch":
            launch = self.record.get("launch")
            value = launch_proof(self.ack, launch)
            acknowledged = self.timed(rule, value, self.ack)
            began = self.timed(rule, value, (launch or {}).get("started"))
            identified = self.timed(rule, value, (launch or {}).get("identified"))
            return label, require_all((acknowledged, began, identified))
        if channel == "downtime":
            return label, downtime_proof(self.prior_record.get("process"), self.record.get("launch"),
                                          self.record.get("downtime"), rule)
        if channel == "stopped_duration":
            start_phase = contexts.get(self.index - 1)
            if not start_phase:
                return label, None
            if detail == "close-lid":
                prior_ack = contexts[self.index - 2].ack if self.index - 2 in contexts else None
                value, duration = sleep_duration(self.record.get("sleep"), prior_ack)
                sleep = self.record.get("sleep") or {}
                before, after = sleep.get("start") or {}, sleep.get("end") or {}
                left = delta_ns(start_phase.record.get("step"), before)
                right = delta_ns(after, self.record.get("step"))
                ordered = None if left is None or right is None else min(left, right) >= 0
                return label, rule.check(require_all((value, ordered)), duration)
            process = start_phase.record.get("process") or {}
            quiet = self.record.get("quiet") or {}
            if process.get("confirmed") is not True:
                return label, None
            host = process.get("host") or {}
            source = "owned-host-exited" if detail == "quit" else "owned-host-suspended"
            boundary = process.get("exit" if detail == "quit" else "suspended")
            observed = quiet.get("observed")
            good, duration = boot_elapsed(boundary, observed)
            if good is not True:
                return label, good
            if any(type(value) is not int for value in (host.get("pid"), quiet.get("pid"),
                                                       host.get("version"), quiet.get("version"))):
                return label, None
            same = quiet.get("source") == source and (quiet["pid"], quiet["version"]) == (host["pid"], host["version"])
            aligned = delta_ns(boundary, observed)
            valid_time = self.timed(need("quiet readback"), True, observed)
            return label, rule.check(require_all((same, valid_time, None if aligned is None else
                                                   0 <= aligned <= duration + CLOCK_ROUNDING_NS)), duration)
        if channel == "bridge":
            row = readback(self.rows, client, "destination_sha256")
            value = destinations_match(row)
            if row.get("error") == "injected-channel-failure" and injection_covers(self.fault, self.name, row.get("channels", [])):
                value = None if value is None else not value
            return f"{client} bridge readback", self.timed(rule, value, row.get("readback"))
        if channel in {"producer", "app"}:
            raw = self.ack if channel == "app" else self.producer
            when = self.ack if channel == "app" else self.raw_producer.get("observed")
            available = raw.get("quota_available" if channel == "app" else "available")
            actual = displayed_record(raw.get("clients"), client)
            value = state_truth(rule.value, actual, self.reference(client, channel, rule.value), available=available)
            if channel == "app":
                envelope = raw.get("desktop_envelope")
                if envelope is False:
                    value = False
                elif envelope is not True or not isinstance(raw.get("desktop_revision"), int):
                    value = None if value is not False else False
            if original_figures(actual) and value is not False:
                self.remember(client, channel, actual)
            shown = "App" if channel == "app" else channel
            return f"{client} {shown} {rule.value}" + (" and revision" if channel == "app" else ""), self.timed(rule, value, when)
        if channel == "producer_detail":
            value = producer_proof(self.scenario, self.name, self.raw_producer)
            if client == "codex" and self.scenario == "upgrade" and self.name in {"codex-failed", "no-windows"}:
                value = require_all((value, same_legacy_codex_login(
                    displayed_record(self.archive, client), displayed_record(self.producer.get("clients"), client),
                    failed=self.name == "codex-failed")))
            return f"{client} producer {label}", self.timed(rule, value, self.raw_producer.get("observed"))
        if channel in PROVIDERS or channel == "legacy_provider":
            return f"{client} {detail or channel} {label}", self.provider_state(
                cell, self.reference(client, channel, label), legacy=channel == "legacy_provider")
        if channel == "receipt":
            value, at = self.receipt_value(client, label)
            name = {"initial-approval": "first complete App and Widget publication",
                    "current-approval": "current receipt and its approved draft"}.get(label, label + " destination readback")
            # The first-publication predicate already checked all boundaries.
            return f"{client} {name}", value if label == "initial-approval" else self.timed(rule, value, at)
        if channel in {"expired", "pending"}:
            name = ("expiry signal at its production budget" if rule.mode == "required" else "premature or blocked expiry signal") \
                if channel == "expired" else "pending slot for the original publication"
            return f"{client} {name}", self.fault_state(channel, client, rule)
        if channel == "reload":
            requests = self.record.get("reload_events", [])
            if rule.mode == "forbidden":
                value, at = absence_proof(self.record.get("reload_window_events", self.source + requests),
                                          self.record.get("reload_coverage"))
                if self.scenario == "stopped" and self.name == "after-lid":
                    # The closed sleep interval precedes this post-wake step.
                    return f"{client} production reload during {self.name}", None if value is None else not value
                return f"{client} production reload during {self.name}", self.timed(rule, value, at)
            value = reload_proof(self.source, requests, expected=1, rows=self.rows)
            triggered = next((e for e in requests if e.get("reload_origin") == "production"), None)
            if value is True:
                coverage = self.record.get("reload_coverage") or {}
                start, end, when = coverage.get("opened"), coverage.get("closed"), triggered.get("uptime_ns")
                if coverage.get("continuous_source") is not True or not all(isinstance(t, int) for t in (start, end, when)):
                    value = None
                elif not start <= when <= end or not isinstance(self.end, int) or end > self.end:
                    value = False
            return f"{client} one production reload for its bridged publication", self.timed(rule, value, triggered)
        if channel == "clock":
            return f"{client} bounded production withdrawal counter", self.timing(client, rule)
        if channel == "view":
            return f"{client} {detail} observed figure", self.view_state(client, detail, rule)
        if channel == "legacy_import":
            return label, legacy_archive(self.record)[0]
        if channel == "legacy":
            actual, at = readonly_projection(self.rows, client)
            old = displayed_record(self.archive, client)
            prior, _ = readonly_projection(self.prior_record.get("bridge", []), client)
            decided = destination_decision(self.rows, client)
            value = require_all((None if decided is None else decided == (label == "decided"),
                                 legacy_truth(label, actual, old, prior, persisted=True)))
            return f"{client} destination {label}", self.timed(rule, value, at)
        if channel == "withdrawal":
            boundary = self.boundary(client)
            before = self.old.get(client)
            bad, _ = adjudicate_withdrawal(boundary, client, before, [s for s in all_samples if s.get("provider") == detail])
            if bad:
                return bad[0], False
            signal = self.plan["clients"][client]["receipt"].value
            if self.scenario == "handoff-race":
                # The linked release cell checks positive evidence on both providers.
                return f"{client} {detail} after {signal} readback", True if isinstance(boundary, int) else None
            results = []
            for event in self.samples:
                if event.get("stage") != "sealed" or event.get("provider") != detail or not isinstance(boundary, int):
                    continue
                when = event.get("authorized_uptime_ns")
                zero = zero_windows(event, client)
                eligible = when is None and zero is True and no_approved_draft(self.rows, client) is True
                if not eligible and (not isinstance(when, int) or when <= boundary):
                    continue
                position = event.get("publications", {}).get(client)
                safe = zero if signal != "approved" else publication(position) is not None and position != before
                group = self.lifecycles.get(event.get("sample"), [])
                results.append(require_all((safe, sample_timing(group, boundary + 1, self.end, allow_unlocked=eligible))))
            return f"{client} {detail} after {signal} readback", merge_truth(results)
        if channel == "barrier":
            provider, point = handoff_point(self.action)
            withdrawn = contexts.get(self.index + 1)
            release = contexts.get(self.index + 2)
            boundary = withdrawn.boundary(client) if withdrawn else None
            values = []
            for group in self.lifecycles.values():
                if not any(row.get("step") == self.index and row.get("provider") == provider
                           and row.get("stage") == point for row in group):
                    continue
                seal = next((e for e in group if e.get("stage") == "sealed"), {})
                held = barrier_evidence(group, provider, point, boundary)
                end = min(self.start + STEP_WINDOW, release.end) if self.start is not None and release and release.end else None
                actual_release = next((row.get("uptime_ns") for row in group if row.get("stage") == "released"), None)
                seen_release = None if not release or not all(isinstance(t, int) for t in (
                    release.start, actual_release, end)) else release.start <= actual_release <= end
                original = self.old.get(client)
                sealed = seal.get("publications", {}).get(client)
                empty = zero_windows(seal, client)
                content = empty if point == "before-lock" else (
                    not empty and sealed == original if empty is not None and original else None)
                values.append(require_all((held, seen_release, content,
                                           sample_timing(group, self.start, end, allow_unlocked=point == "before-lock"))))
            return label, merge_truth(values)
        if channel == "fresh":
            withdrawn = contexts.get(self.index - 1)
            pause = contexts.get(self.index - 2)
            boundary = withdrawn.boundary(client) if withdrawn else None
            past = set() if pause is None else {event.get("sample") for event in pause.samples}
            releases = [event.get("uptime_ns") for key in past for event in self.lifecycles.get(key, [])
                        if event.get("stage") == "released" and isinstance(event.get("uptime_ns"), int)]
            anchor = max(boundary, self.start, *releases) + 1 if releases and isinstance(boundary, int) and isinstance(self.start, int) else None
            values = []
            for event in self.samples:
                identity = event.get("sample")
                if event.get("stage") != "sealed" or event.get("provider") != detail or not isinstance(identity, str):
                    continue
                value = require_all((identity not in past, zero_windows(event, client),
                                     sample_timing(self.lifecycles[identity], anchor, self.end,
                                                   allow_unlocked=no_approved_draft(self.rows, client) is True)))
                values.append(value)
            return f"{client} fresh {detail} after barrier release", merge_truth(values)
        if channel == "process":
            process = self.record.get("process") or {}
            at = process.get("suspended" if self.action == "suspend" else "exit")
            value = process.get("confirmed")
            if value is True and self.action in {"quit", "suspend"}:
                offset = delta_ns(process.get("signal_at"), at)
                value = None if offset is None else 0 <= offset <= STEP_WINDOW
            return label, self.timed(rule, value, at)
        if channel == "lease":
            expected = self.action.removeprefix("lease-")
            prior_hold = [e for e in self.prior_record.get("source_events", []) if e.get("writer_lease") == "held"]
            outcomes = []
            for event in self.source:
                if "writer_lease" not in event:
                    continue
                value = event.get("writer_lease") == expected
                if value and expected == "released":
                    linked = []
                    for before in prior_hold:
                        offset = delta_ns(before, event)
                        linked.append(require_all((same_session(before, event), None if offset is None else offset > 0)))
                    value = merge_truth(linked)
                outcomes.append(self.timed(rule, value, event))
            return label, merge_truth(outcomes)
        if channel == "wal":
            return label, self.timed(rule, wal_app_proof(self.prior_record.get("app"), self.ack), self.ack)
        if channel == "section":
            available = self.ack.get("quota_available")
            return label, self.timed(rule, not available if isinstance(available, bool) else None, self.ack)
        if channel == "sleep":
            before = self.prior_record.get("app")
            return label, sleep_proof(before, self.ack, publisher_seconds(before, client),
                                      publisher_seconds(self.ack, client), self.prior_record.get("sleep"))
        if channel == "comparison":
            return label, comparison_timeout_proof(self.source, self.prior_record.get("app") or {}, self.ack,
                                                    rule, start=self.start, end=self.end)
        if channel == "replay":
            replay = [e["replayed_revision"] for e in self.source if isinstance(e.get("replayed_revision"), int)]
            return label, replay_proof(replay, (self.prior_record.get("app") or {}).get("desktop_revision"),
                                       self.ack.get("desktop_revision"))
        raise ValueError(f"Unregistered step evidence evaluator: {channel}")


def collect_findings(scenario, fault, steps, records, samples, *, teardown=None, bridge_failure=None):
    """Classify exactly the cells in the registry, including absent observations."""
    findings = Findings()
    groups, step_samples = defaultdict(list), defaultdict(list)
    for event in samples:
        if isinstance(event.get("sample"), str):
            groups[event["sample"]].append(event)
        step_samples[event.get("step")].append(event)
    contexts, prior, episode, previous = {}, {}, {}, {}
    first_fault = restart_fault = launch = None
    _, archive = legacy_archive(records.get(0, {})) if scenario == "upgrade" else (None, None)
    for index, step in enumerate(steps):
        name, _, _ = step
        record, prior_record = records.get(index, {}), records.get(index - 1, {})
        plan = matrix(scenario, index, step, fault)
        for client in CLIENTS:
            if name in {"switch", "withdraw", "interrupt"} or client not in episode or not scenario.startswith("withdrawal-"):
                episode[client] = prior.get(client)
        context = StepEvidence(scenario, fault, index, step, record, records.get(index + 1, {}).get("step"),
                               prior_record, plan, groups, step_samples[index], dict(episode), previous, archive)
        contexts[index] = context
        if name == "switch" and scenario.startswith("withdrawal-"):
            first_fault = context
        if name == "restart-after-20m":
            launch = record.get("launch")
            restart_fault = context
        context.first_fault, context.restart_fault, context.launch = first_fault, restart_fault, launch
        context.new_previous = {}
        for client, item in context.receipt.get("receipt_readback", {}).items():
            if item.get("allowed") is True and publication(item):
                prior[client] = publication(item)

    for index, context in contexts.items():
        for cell in observation_cells(scenario, index, steps[index], fault, context.plan):
            if cell.expectation.mode != "n/a":
                label, value = context.evaluate(cell, contexts, samples)
                findings(f"{index} {context.name}: {label}", value)
        previous.update(context.new_previous)

    if teardown is not None:
        for cell in collection_cells(teardown):
            label = cell.expectation.value
            value = {
                "collection_bridge": lambda: True if bridge_failure is None else None,
                "rollback": lambda: True if cell.detail == "rolled_back" else None,
                "cleanup_error": lambda: False,
                "child": lambda: True if teardown.get("unverified_child") is None else None,
            }[cell.channel]()
            if cell.channel == "collection_bridge":
                if bridge_failure is not None:
                    findings(f"{label}: {bridge_failure}", value)
            else:
                findings(f"teardown: {label}", value)
    return findings


def injection_covers(fault, name, channels):
    if name == "recover":
        return False
    blockers = {"snapshot-write": {"snapshot"}, "deny-write": {"deny"},
                "approval-write": {"approval"}, "all-writes": {"snapshot", "deny"},
                "all-channels": {"snapshot", "deny", "fault"}}
    return bool(blockers.get(fault, set()).intersection(channels))


def wal_app_proof(before, actual):
    if not before or not actual:
        return None
    old, new = before.get("windows"), actual.get("windows")
    if not isinstance(old, dict) or not isinstance(new, dict) or not any(old.values()):
        return None
    if old != new:
        return False
    if not all(isinstance(row.get(key), int) for row in (before, actual)
               for key in ("desktop_revision", "core_epoch")):
        return None
    return before["desktop_revision"] == actual["desktop_revision"] and before["core_epoch"] == actual["core_epoch"]


def sleep_duration(sleep, host):
    begin, end = ((sleep or {}).get(name) for name in ("start", "end"))
    if not begin or not end or begin.get("kind") != "will-sleep" or end.get("kind") != "did-wake":
        return None, None
    awake = delta_ns(begin, end)
    total = delta_ns(begin, end, "continuous_ns")
    same = require_all((same_session(begin, end), same_session(host, begin)))
    if awake is None or total is None:
        return None if same is not False else False, None
    slept = total - awake
    return require_all((same, 0 <= awake <= total)), slept


def sleep_proof(first, last, before, after, sleep):
    if before is None or after is None:
        return None
    valid, slept = sleep_duration(sleep, first)
    if valid is not True:
        return valid
    start, end = sleep["start"], sleep["end"]
    edges = (delta_ns(first, start), delta_ns(end, last),
             delta_ns(first, start, "continuous_ns"), delta_ns(end, last, "continuous_ns"))
    awake = delta_ns(first, last)
    if None in edges or awake is None:
        return None
    return require_all((same_session(first, last), slept > 0, min(edges) >= 0,
                        0 <= before <= after < WITHDRAWAL_LIMIT / NS,
                        (after - before) * NS <= awake + CLOCK_ROUNDING_NS))


def stopped_at_boundary(ack, process):
    if not ack or not process or not process.get("confirmed"):
        return None
    seconds = publisher_seconds(ack, "claude")
    watched = process.get("host", {}).get("pid")
    exited = process.get("exit", {}).get("uptime_ns")
    at = ack.get("uptime_ns")
    if seconds is None or not all(isinstance(value, int) for value in (watched, exited, at)):
        return None
    return watched == ack["pid"] and 0 <= exited - at <= 2_000_000_000 and 589 <= seconds <= 591


def replay_proof(replayed, previous, present):
    if not replayed or not isinstance(previous, int) or not isinstance(present, int):
        return None
    if any(not isinstance(value, int) or value >= previous for value in replayed):
        return None  # A newer publication was not established before replay.
    return present >= previous

def comparison_timeout_proof(events, before, after, rule, *, start, end):
    entered = [e for e in events if isinstance(e.get("comparison_helper_blocked"), str)]
    returned = [e for e in events if e.get("comparison_transport_returned") is True]
    if len(entered) != 1 or len(returned) != 1:
        return None
    event = returned[0]
    began = event.get("comparison_started_continuous_ns")
    finished = event.get("comparison_finished_continuous_ns")
    observed = event.get("continuous_ns")
    elapsed = event.get("comparison_elapsed_ns")
    requested = event.get("uptime_ns")
    previous, present = before.get("desktop_revision"), after.get("desktop_revision")
    if not all(type(value) is int for value in (began, finished, observed, elapsed, requested, previous, present, start, end)):
        return None
    decoded = event.get("comparison_decoded")
    if type(decoded) is not bool:
        return None
    duration = finished - began
    return require_all((same_session(event, after), began <= finished <= observed, start <= requested <= end,
                        rule.check(not decoded and duration == elapsed and previous == present, duration)))
