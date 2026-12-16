import assert from "node:assert/strict";
import test from "node:test";
import {
  PRICING_CLI_FRESHNESS, PRICING_CLI_MAPPING, PRICING_CLI_REPORT, PRICING_CLI_REPORT_LOWER_BOUND, PRICING_CLI_REPORT_LOWER_BOUND_JSON,
  failureCounts, freshnessText, identityNoteText, mappedLine, mappingSummaryLines, modelMappingLines, orderedMappedModels, reportLine, unpricedText,
  MODEL_NOT_RECORDED, NO_MODEL_DOCTOR_CHECKS, doctorCheckLine, jsonCommandOf,
} from "./pricingCli.js";
import { judgePriceFreshness, priceFreshnessFailureShown } from "./priceFreshnessHealth.js";
import { F_PRICING_SPLIT_ROWS, FIXTURE_ROWS } from "./breakdownCases.js";
import { groupCounts, orderedMappings } from "./pricingBasis.js";
import { WIDGET_PRICING, orderedGroups } from "./widgetPricing.js";

const m = Object.fromEntries(PRICING_CLI_MAPPING.map((item) => [item.id, item]));
const f = Object.fromEntries(PRICING_CLI_FRESHNESS.map((item) => [item.id, item]));
const lineOf = (text, label) => text.split("\n").filter((line) => line.trimStart().startsWith(label));

test("every invocation's MODEL MAPPING is rebuilt from its JSON model_resolution", () => {
  for (const item of PRICING_CLI_MAPPING.filter((entry) => entry.id.startsWith("invocation-"))) {
    const json = JSON.parse(item.json);
    if (!json.model_resolution) {
      assert.equal(lineOf(item.text, "MODEL MAPPING").length, 0, item.id);
      continue;
    }
    const lines = modelMappingLines(json.model_resolution);
    assert.ok(item.text.includes(`MODEL MAPPING     ${lines[0]}`), item.id);
    for (const rest of lines.slice(1)) assert.ok(item.text.includes(`\n                    ${rest}`), `${item.id}: ${rest}`);
  }
});

test("unconfirmed identities say why: no interval, outside the interval, or the route is not covered", () => {
  const mapping = (id) => lineOf(m[id].text, "MODEL MAPPING")[0].replace(/^\s*MODEL MAPPING\s+/, "");
  assert.equal(mapping("invocation-auto-review"), "Display name · no source confirms the model behind codex-auto-review");
  assert.equal(mapping("invocation-outside"), "Display name · no confirmed interval for acme-route-alias covers this time");
  assert.equal(mapping("invocation-api-key-unproven"), "Display name · the interval at this time covers the official API key route; this call: API key, route not proven official (unattributed)");
  assert.equal(mapping("invocation-third-party"), "Display name · the interval at this time covers the official API key route; this call: third-party route");
  assert.equal(mapping("invocation-unknown-route"), "Display name · the interval at this time covers the official API key route; this call: route not proven official (unattributed)");
  assert.equal(mapping("invocation-subscription-out-of-scope"), "Display name · the interval at this time covers the official API key route; this call: official personal subscription route");
  // 同一时刻（03:00，区间内）的四个负例：凭据相同而端点不同的两笔（api_key 已证官方 vs 未证）结论不同。
  const details = ["invocation-api-key-unproven", "invocation-third-party", "invocation-unknown-route", "invocation-subscription-out-of-scope"].map((id) => JSON.parse(m[id].json).model_resolution);
  assert.ok(details.every((item) => item.unproven_detail === "route_not_covered" && item.state === "display_name"));
  assert.equal(m["invocation-api-key-unproven"].dto.route.channel, m["invocation-mapped"].dto.route.channel);
  assert.notEqual(m["invocation-api-key-unproven"].dto.route.endpoint, m["invocation-mapped"].dto.route.endpoint);
  assert.equal(JSON.parse(m["invocation-mapped"].json).model_resolution.state, "confirmed_alias");
});

test("a confirmed identity without a price and an unknown label are worded differently", () => {
  assert.match(lineOf(m["invocation-no-rate"].text, "MODEL MAPPING")[0], /Confirmed alias · acme-route-alias → fixture-unlisted-model · official API key route · .* · no price for fixture-unlisted-model$/);
  assert.equal(lineOf(m["invocation-unknown-label"].text, "MODEL MAPPING").length, 0);
  assert.equal(JSON.parse(m["invocation-unknown-label"].json).model_resolution, undefined);
  const mapped = [{ client: "codex", model: "acme-route-alias", evidence_class: "scoped_vendor_identity", resolved_model: "fixture-unlisted-model", calls: 1, priced_calls: 0, rate_missing_calls: 1, rule_id: "r", effective_from: "2026-08-12T00:00:00Z", effective_until: "2026-08-18T06:00:00Z", scope: { endpoint: "official", include_channels: ["api_key"] } }];
  const unpriced = [
    { client: "codex", model: "acme-route-alias", missing_components: ["model_unresolved"], unmapped_unpriced_calls: 0, unmapped_reasons: [] },
    { client: "codex", model: "fixture-mystery-model", missing_components: ["model_unresolved"], unmapped_unpriced_calls: 1, unmapped_reasons: ["model_unresolved"] },
  ];
  assert.equal(unpricedText(unpriced, mapped), "acme-route-alias (confirmed model has no price), fixture-mystery-model (no price for this model)");
  assert.match(mappingSummaryLines((name) => `${name} `, mapped, unpriced)[0], /· no price for fixture-unlisted-model$/);
});

test("an empty unpriced_models prints no UNPRICED line, as on the mainline; MAPPED lines still print", () => {
  const label = (name) => `${name} `;
  assert.deepEqual(mappingSummaryLines(label, [], []), []);
  const mapped = [{ client: "codex", model: "acme-route-alias", evidence_class: "scoped_vendor_identity", resolved_model: "gpt-5.4", calls: 1, priced_calls: 1, rate_missing_calls: 0, rule_id: "r", effective_from: "2026-08-12T00:00:00Z", effective_until: "2026-08-18T06:00:00Z", scope: { endpoint: "official", include_channels: ["api_key"] } }];
  const lines = mappingSummaryLines(label, mapped, []);
  assert.equal(lines.length, 1);
  assert.ok(lines[0].startsWith("MAPPED acme-route-alias → gpt-5.4 · "), lines[0]);
});

test("CARP-CLI-R2-F1: a response fact whose confirmed target has no price names the target in the detail and the summary", () => {
  const detail = m["invocation-response-fact-no-rate"];
  const resolution = JSON.parse(detail.json).model_resolution;
  assert.equal(resolution.state, "response_fact");
  assert.equal(resolution.effective_from, null);
  assert.equal(resolution.rate_missing, true);
  assert.equal(JSON.parse(detail.json).priced_model, "fixture-unlisted-model");
  assert.equal(lineOf(detail.text, "MODEL MAPPING")[0].replace(/^\s*MODEL MAPPING\s+/, ""), "Response fact · acme-route-alias → fixture-unlisted-model · this response only · no price for fixture-unlisted-model");
  // 有费率的单笔响应事实不带缺价后缀。
  assert.equal(lineOf(m["invocation-response-fact"].text, "MODEL MAPPING")[0].replace(/^\s*MODEL MAPPING\s+/, ""), "Response fact · acme-route-alias → gpt-5.4 · this response only");
  // 汇总：没有区间的映射组也写出已证目标与缺价；未知标签保留自己的短语。
  const summary = m["summary-response-fact"];
  const json = JSON.parse(summary.json);
  assert.equal(json.mapped_models[0].evidence_class, "response_fact");
  assert.equal(json.mapped_models[0].effective_from, null);
  assert.equal(lineOf(summary.text, "MAPPED")[0], "MAPPED                   acme-route-alias → fixture-unlisted-model · 1 call · response fact, per response · no price for fixture-unlisted-model");
  assert.equal(lineOf(summary.text, "UNPRICED")[0], "UNPRICED                 acme-route-alias (confirmed model has no price), fixture-mystery-model (no price for this model)");
  // 负例：把已证目标缺价的那一项改成「没经映射」，短语回到未知模型的写法。
  const asUnknown = json.unpriced_models.map((item) => item.model === "acme-route-alias" ? { ...item, unmapped_unpriced_calls: 1, unmapped_reasons: ["model_unresolved"] } : item);
  assert.equal(unpricedText(asUnknown, []), "acme-route-alias (no price for this model), fixture-mystery-model (no price for this model)");
  // 与菜单栏同一夹具：responseFactNoRate 行的映射组与 CLI 的计数一致。
  const row = FIXTURE_ROWS.responseFactNoRate;
  assert.deepEqual(groupCounts(row.mappings[0]), groupCounts({ calls: json.mapped_models[0].calls, priced_calls: json.mapped_models[0].priced_calls, rate_missing_calls: json.mapped_models[0].rate_missing_calls }));
});

test("UNPRICED phrase rule: unexplained calls first, then a rate-missing group, then the bare model", () => {
  const group = (extra) => ({ client: "codex", model: "x", evidence_class: "scoped_vendor_identity", resolved_model: "t", rule_id: "r", effective_from: "2026-08-12T00:00:00Z", effective_until: "2026-08-18T06:00:00Z", scope: { endpoint: "official", include_channels: ["api_key"] }, calls: 2, priced_calls: 1, rate_missing_calls: 0, ...extra });
  const item = (extra) => ({ client: "codex", model: "x", missing_components: [], unmapped_unpriced_calls: 0, unmapped_reasons: [], ...extra });
  assert.equal(unpricedText([item({ unmapped_unpriced_calls: 1, unmapped_reasons: ["model_unresolved", "model_mapping_unproven"] })], [group({ rate_missing_calls: 1 })]), "x (model not confirmed)");
  assert.equal(unpricedText([item({ unmapped_unpriced_calls: 2, unmapped_reasons: ["model_experimental", "model_mapping_unproven"] })], []), "x (experimental model)");
  assert.equal(unpricedText([item({})], [group({ rate_missing_calls: 1 })]), "x (confirmed model has no price)");
  // 组内只缺其他价格组件：UNPRICED 只写名字，MAPPED 行写出其余次数。
  assert.equal(unpricedText([item({ missing_components: ["cache_write"] })], [group({})]), "x");
  assert.match(mappedLine(group({})), / · 1 with other components unpriced$/);
  assert.match(mappedLine(group({ calls: 3, rate_missing_calls: 1 })), / · 1 without a price for t · 1 with other components unpriced$/);
});

test("CARP-ARCH-R1-F2: an official endpoint without credential evidence is not covered, while billing keeps its existing inference", () => {
  const call = m["invocation-official-no-credential"];
  const resolution = JSON.parse(call.json).model_resolution;
  assert.equal(resolution.state, "display_name");
  assert.equal(resolution.unproven_detail, "route_not_covered");
  assert.deepEqual(resolution.route, { endpoint: "official", channel: null, attribution: "exact" });
  assert.match(call.text, /this call: official endpoint, credential not proven \(exact\)$/m);
  // 计费渠道仍是现有 catalogSubscription 的推定，与身份层的凭据证据分开。
  assert.match(call.text, /BILLING PATH {6}Personal subscription · Exact attribution/);
  assert.match(call.text, /PLAN STATUS {7}Included/);
  // 与凭据已证为个人订阅的那笔对照：说明不同，结论相同（都不命中 API key 区间）。
  assert.notEqual(lineOf(call.text, "MODEL MAPPING")[0], lineOf(m["invocation-subscription-out-of-scope"].text, "MODEL MAPPING")[0]);
});

test("A3-SPLIT: the CLI, the menu bar and the Widget rebuild the same groups, order and remainder", () => {
  const json = JSON.parse(m["stats-split"].json);
  // CLI 的 JSON 已按真实起点排列：S1（00:00）在 S2（09:00）前，尽管两段的 UTC 日期相同。
  assert.deepEqual(json.mapped_models.map((item) => item.resolved_model), ["gpt-5.4", "fixture-late-model"]);
  assert.deepEqual(orderedMappedModels([...json.mapped_models].reverse()), json.mapped_models);
  const row = F_PRICING_SPLIT_ROWS.split;
  const menubar = orderedMappings(row.mappings);
  const widget = orderedGroups(WIDGET_PRICING.split.mapped[0].groups);
  assert.deepEqual(menubar.map((item) => item.effective_from), json.mapped_models.map((item) => item.effective_from));
  assert.deepEqual(widget.map((item) => item.effectiveFrom), json.mapped_models.map((item) => item.effective_from));
  json.mapped_models.forEach((cli, index) => {
    const counts = groupCounts(cli);
    assert.deepEqual(groupCounts(menubar[index]), counts);
    assert.deepEqual(groupCounts({ calls: widget[index].calls, priced_calls: widget[index].pricedCalls, rate_missing_calls: widget[index].rateMissingCalls }), counts);
    assert.equal(menubar[index].rule_id, cli.rule_id);
    assert.equal(widget[index].ruleId, cli.rule_id);
  });
  const rest = json.unpriced_models[0];
  assert.equal(rest.unmapped_unpriced_calls, row.unmapped_unpriced_calls);
  assert.deepEqual(rest.unmapped_reasons, row.unmapped_reasons);
  assert.equal(rest.unmapped_unpriced_calls, WIDGET_PRICING.split.mapped[0].unmappedUnpricedCalls);
  assert.deepEqual(rest.unmapped_reasons, WIDGET_PRICING.split.mapped[0].unmappedReasons);
  // 重建恒等式（本夹具没经映射的调用都未计价）：总次数 = 各组次数之和 + unmapped_unpriced_calls；已计价合计 = 2。
  const total = json.mapped_models.reduce((sum, item) => sum + item.calls, 0) + rest.unmapped_unpriced_calls;
  assert.equal(total, row.calls);
  assert.equal(json.mapped_models.reduce((sum, item) => sum + item.priced_calls, 0), 2);
  assert.equal(lineOf(m["stats-split"].text, "UNPRICED")[0], "UNPRICED split-alias (model not confirmed)");
  assert.match(lineOf(m["stats-split"].text, "MAPPED")[1], / · 1 without a price for fixture-late-model$/);
});

test("free policy decides first from the original label: a response fact does not take the free result away", () => {
  const free = m["invocation-free-response-fact"];
  assert.equal(free.dto.observed_model, "codex-auto-review");
  assert.equal(free.dto.priced_model, "gpt-5.4");
  assert.match(free.text, /COST {14}USD 0\.00/);
  assert.match(free.text, /PLAN STATUS {7}Auto-review · No extra charge · No quota used · openai\.codex\.guardian\.free\.2026-10-06/);
  assert.match(free.text, /BILLING PATH {6}Personal subscription · Exact attribution/);
  assert.equal(lineOf(free.text, "MODEL MAPPING").length, 0);
});

test("usage stats and usage summary print MAPPED then UNPRICED from the same JSON DTO", () => {
  for (const id of ["stats", "summary", "summary-response-fact", "stats-split", "stats-no-model", "summary-no-model"]) {
    const json = JSON.parse(m[id].json);
    const text = m[id].text;
    const mappedAt = text.indexOf("MAPPED");
    const unpricedAt = text.lastIndexOf("UNPRICED ");
    assert.ok(json.mapped_models.length === 0 ? mappedAt < 0 && unpricedAt > 0 : mappedAt > 0 && unpricedAt > mappedAt, id);
    const expected = mappingSummaryLines((name) => name, json.mapped_models, json.unpriced_models);
    // PR122 的「UNPRICED MODELS」是另一个区块的标题，不是本专题的 UNPRICED 行。
    const actual = text.split("\n").filter((line) => /^(MAPPED|UNPRICED) /.test(line) && line !== "UNPRICED MODELS").map((line) => line.replace(/^(MAPPED|UNPRICED)\s+/, "$1"));
    assert.deepEqual(actual, expected, id);
  }
  assert.deepEqual(JSON.parse(m.stats.json), JSON.parse(m.summary.json));
  assert.equal(lineOf(m.stats.text, "MAPPED")[0], "MAPPED   acme-route-alias → gpt-5.4 · 2 calls · official API key route · 2026-08-12 00:00:00 UTC to 2026-08-18 06:00:00 UTC · fixture.acme-route-alias.gpt-5.4");
  assert.equal(lineOf(m.stats.text, "UNPRICED")[0], "UNPRICED acme-route-alias (model not confirmed), codex-auto-review (model not confirmed)");
});

test("price list and price status identity notes are rebuilt from their JSON", () => {
  const list = JSON.parse(m["price-list"].json).identities[0];
  assert.equal(identityNoteText(list), m["price-list"].text);
  assert.equal(list.used_for_pricing, false);
  assert.deepEqual(list.intervals, []);
  const mapped = JSON.parse(m["price-list-mapped"].json).identities[0];
  assert.equal(identityNoteText(mapped, ["(gpt-5.4 rows, the same as agentdeck price list gpt-5.4)"]), m["price-list-mapped"].text);
  assert.deepEqual(mapped.intervals[0].scope, { endpoint: "official", include_channels: ["api_key"] });
  const status = JSON.parse(m["price-status-identity"].json).model_identities;
  assert.match(m["price-status-identity"].text, new RegExp(`model identities · ${status.entries} entry · ${status.intervals} confirmed intervals · ${status.unpriced_targets} targets without a price`));
});

const statusOf = (item) => item.text.split("\n").filter((line) => !/^[+|]/.test(line) && line !== "").join("\n");

test("price status freshness text is rebuilt from the JSON object", () => {
  for (const item of PRICING_CLI_FRESHNESS) assert.equal(statusOf(item), freshnessText(JSON.parse(item.json).freshness), item.id);
});

// CARP-ARCH-R2-F2 / CARP-CLI-R4-F3：没有年龄依据（情形 1）只改时效行。STATUS 表与既有字段照旧，不另造成功信封或说明句；
// 当前目录真损坏时 price status 按基线报错，没有时效标本。
test("a catalog without age evidence keeps the STATUS table and only changes the age lines", () => {
  for (const item of PRICING_CLI_FRESHNESS) {
    assert.deepEqual(Object.keys(JSON.parse(item.json)), ["freshness"], item.id);
    assert.match(item.text, /^\| available \| 312 /m, item.id);
    assert.doesNotMatch(item.text, /recorded time that cannot be read|not used for pricing/, item.id);
  }
  for (const id of ["time-missing", "time-missing-failed"]) {
    assert.equal(JSON.parse(f[id].json).freshness.unknown_reason, "time_missing", id);
    assert.match(f[id].text, /^CATALOG AGE {7}unknown · the catalog has no usable recorded time$/m, id);
  }
  assert.equal(JSON.parse(f["time-missing-failed"].json).freshness.last_update.outcome, "failed");
});

// 用户 2026-12-08 决定保留现有报错：只缺年龄依据的 price status 画面只是渲染器单元样板，不能当作命令输出呈现。
test("only the two age-missing samples are unit samples and never carry a command header", () => {
  assert.deepEqual(PRICING_CLI_FRESHNESS.filter((item) => item.unitSample).map((item) => item.id), ["time-missing", "time-missing-failed"]);
  for (const item of PRICING_CLI_FRESHNESS) {
    assert.equal(/渲染器单元样板（不是命令输出）$/.test(item.title), item.unitSample, item.id);
  }
});

// CARP-CLI-R4-F1：usage summary 只接受位置参数 daily|weekly|monthly（主线 main.go），不接受 --period。
test("usage summary specimens use the positional period in both the text and the JSON command", () => {
  const summaries = PRICING_CLI_MAPPING.filter((item) => item.command.startsWith("agentdeck usage summary"));
  assert.deepEqual(summaries.map((item) => item.id), ["summary", "summary-response-fact", "summary-no-model"]);
  for (const item of summaries) {
    assert.equal(item.command, "agentdeck usage summary daily", item.id);
    assert.equal(jsonCommandOf(item.command), "agentdeck --format json usage summary daily", item.id);
  }
  for (const item of PRICING_CLI_MAPPING) assert.doesNotMatch(item.command, /usage summary .*--period/, item.id);
});

test("F-PRICING-2 scenario states and ages", () => {
  const pick = (id) => { const x = f[id].fields; return [x.state, x.unknown_reason ?? null, x.age_days, x.basis]; };
  assert.deepEqual(pick("bundled-stale"), ["stale", null, 37, "online_confirmation"]);
  assert.deepEqual(pick("download-current"), ["current", null, 18, "online_confirmation"]);
  assert.deepEqual(pick("redownload-same"), ["current", null, 0, "online_confirmation"]);
  assert.deepEqual(pick("file-unverified"), ["unverified", null, 2, "content_lower_bound"]);
  assert.deepEqual(pick("file-of-confirmed"), ["current", null, 18, "online_confirmation"]);
  assert.deepEqual(pick("file-reimported-stale"), ["stale", null, 48, "content_lower_bound"]);
  assert.deepEqual(pick("update-failed"), ["stale", null, 37, "online_confirmation"]);
  assert.deepEqual(pick("legacy-unverified"), ["unverified", null, 7, "content_lower_bound"]);
  assert.deepEqual(pick("current-failed"), ["current", null, 18, "online_confirmation"]);
  assert.deepEqual(pick("current-one-day"), ["current", null, 1, "online_confirmation"]);
  assert.deepEqual(pick("time-missing"), ["unknown", "time_missing", null, "none"]);
  assert.deepEqual(pick("time-missing-failed"), ["unknown", "time_missing", null, "none"]);
  assert.deepEqual(pick("unknown"), ["unknown", "time_in_future", null, "online_confirmation"]);
  assert.deepEqual(pick("future-first-seen-failed"), ["unknown", "time_in_future", null, "content_lower_bound"]);
});

test("CARP-ARCH-R1-F5: a file import of the bundled bytes keeps the bundled confirmation instead of a lower bound", () => {
  const same = f["file-of-bundled"].fields;
  const bundled = f["bundled-stale"].fields;
  assert.equal(same.basis, "online_confirmation");
  assert.equal(same.confirmation_source, "bundled_snapshot");
  assert.equal(same.confirmed_online_at, bundled.confirmed_online_at);
  assert.equal(same.state, bundled.state);
  assert.equal(same.age_days, bundled.age_days);
  assert.equal(same.last_update.acquisition, "file");
  // 不同字节的文件导入仍是下限；之后的在线重下载按新确认恢复。
  assert.equal(f["file-unverified"].fields.basis, "content_lower_bound");
  assert.equal(f["redownload-same"].fields.state, "current");
  assert.doesNotMatch(f["file-of-bundled"].text, /NO ONLINE CONFIRMATION/);
  assert.match(f["file-of-bundled"].text, /CONFIRMED ONLINE  2026-11-30 14:26:17 UTC · bundled snapshot/);
});

test("lower-bound wording never guesses where the content came from, even after a later failed download", () => {
  for (const item of PRICING_CLI_FRESHNESS) {
    assert.doesNotMatch(lineOf(statusOf(item), "FIRST SEEN").join(""), /file import|bundled|download/, item.id);
    assert.doesNotMatch(lineOf(statusOf(item), "CATALOG AGE").join(""), /\(content date unknown\)|\(file import\)$/, item.id);
  }
  for (const id of ["file-unverified", "lower-bound-then-failed", "legacy-unverified"]) {
    assert.match(statusOf(f[id]), /NO ONLINE CONFIRMATION ON RECORD \(file import, or recorded before AgentDeck kept confirmations\)/, id);
    assert.match(statusOf(f[id]), /\nNo online confirmation is on record for this content\. Run `agentdeck price update` /, id);
  }
  assert.doesNotMatch(PRICING_CLI_REPORT_LOWER_BOUND, /file import/);
  assert.equal(PRICING_CLI_REPORT_LOWER_BOUND, reportLine(JSON.parse(PRICING_CLI_REPORT_LOWER_BOUND_JSON).price_catalog));
  assert.equal(PRICING_CLI_REPORT.text.split("\n")[2], reportLine(JSON.parse(PRICING_CLI_REPORT.json).price_catalog));
});

test("0 and 1 day wording, failure without a time, and a future first-seen time", () => {
  assert.match(statusOf(f["redownload-same"]), /^CATALOG AGE {7}less than a day since last online confirmation · stale after 30 days$/m);
  assert.match(statusOf(f["current-one-day"]), /^CATALOG AGE {7}1 day since last online confirmation · stale after 30 days$/m);
  assert.match(statusOf(f["failed-no-time"]), /^LAST UPDATE {7}failed \(time not recorded\) · download · server returned an error · catalog unchanged$/m);
  assert.match(statusOf(f["failed-no-time"]), /\nThe catalog is still within 30 days\. Run `agentdeck price update` to download and confirm the current models\.dev catalog\.$/);
  assert.match(statusOf(f["future-first-seen-failed"]), /^CATALOG AGE {7}unknown · the first-seen time \(2027-02-01 00:00:00 UTC\) is later than this Mac's clock$/m);
  assert.match(statusOf(f["unknown"]), /^CATALOG AGE {7}unknown · the last online confirmation \(2027-02-01 00:00:00 UTC\) is later than this Mac's clock$/m);
  assert.match(statusOf(f["time-missing-failed"]), /^LAST UPDATE {7}failed 2026-12-31 23:30:00 UTC · download · network unavailable · catalog unchanged\nRun `agentdeck price update` to download and confirm the current models\.dev catalog when the network is available\.$/m);
});

test("CLI and health page apply the same freshness and failure rule", () => {
  for (const item of PRICING_CLI_FRESHNESS) {
    const x = item.fields;
    const row = judgePriceFreshness({
      basisAt: x.basis_at,
      ageBasis: x.basis === "none" ? null : x.basis,
      lastUpdate: x.last_update.outcome === "none" ? { outcome: "none" } : { outcome: x.last_update.outcome, at: x.last_update.at },
    }, "2027-01-07T12:00:00Z");
    assert.equal(row.status, ["stale", "unknown"].includes(x.state) ? "warning" : "ok", item.id);
    assert.equal(row.count ?? null, x.age_days, item.id);
    assert.equal(priceFreshnessFailureShown(row), failureCounts(x), item.id);
    if (x.state === "unknown") assert.equal(row.reason, `price_catalog_${x.unknown_reason}`, item.id);
  }
});

// CARP-CLI-R3-F1：PR #122 的输入 client=antigravity、model=""、missing_components=["output"]。修复前两个报告的 UNPRICED 行为空。
test("usage without a model name reads (no model) in both reports, and doctor --full still reports it on its own row", () => {
  for (const id of ["stats-no-model", "summary-no-model"]) {
    const json = JSON.parse(m[id].json);
    assert.deepEqual(json.unpriced_models.map((item) => [item.client, item.model, item.missing_components]), [["antigravity", "", ["output"]]], id);
    const line = m[id].text.split("\n").find((entry) => /^UNPRICED +\S/.test(entry) && entry !== "UNPRICED MODELS");
    assert.ok(line, id);
    assert.equal(line.replace(/^UNPRICED\s+/, ""), MODEL_NOT_RECORDED, id);
    assert.equal(unpricedText(json.unpriced_models, json.mapped_models), "(no model)", id);
  }
  assert.deepEqual(JSON.parse(m["stats-no-model"].json), JSON.parse(m["summary-no-model"].json));
  // PR122 已有的条目不变。
  assert.match(m["stats-no-model"].text, /^Antigravity\/\(no model\) · output$/m);
  // doctor --full：没有模型名的调用不计入 unpriced_models，model_not_recorded 是独立的 ok 信息行并带次数。
  const checks = JSON.parse(m["doctor-full-no-model"].json).checks;
  assert.deepEqual(checks.find((check) => check.name === "unpriced_models"), { name: "unpriced_models", status: "ok" });
  assert.deepEqual(checks.find((check) => check.name === "model_not_recorded"), { name: "model_not_recorded", status: "ok", code: "model_not_recorded", count: 1 });
  assert.deepEqual(m["doctor-full-no-model"].text.split("\n").slice(1), NO_MODEL_DOCTOR_CHECKS.map(doctorCheckLine));
  assert.match(m["doctor-full-no-model"].text, /^model_not_recorded: ok \(model_not_recorded; count=1\)$/m);
  assert.match(m["doctor-full-no-model"].text, /^unpriced_models: ok$/m);
});
