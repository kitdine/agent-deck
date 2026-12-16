import assert from "node:assert/strict";
import test from "node:test";
import {
  PRICE_HEALTH_CROSSED_READ_AT, PRICE_HEALTH_INPUTS, PRICE_HEALTH_NOW, PRICE_HEALTH_ROWS,
  formatPriceHealthTime, judgePriceFreshness, priceDoctorJson, priceDoctorText, priceFreshnessCopy, priceFreshnessFailureShown, refreshPublishedPriceFreshness,
} from "./priceFreshnessHealth.js";
import { MENUBAR_CASES } from "./menubarCases.js";

const pick = ({ status, code, reason, count }) => ({ status, code, reason, count });

test("F-PRICING-2 health rows: status, code, reason and count", () => {
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceStale), { status: "warning", code: "price_catalog_stale", reason: "price_catalog_stale", count: 37 });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceStaleFailed), { status: "warning", code: "price_catalog_stale", reason: "price_update_failed", count: 37 });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceStaleUnconfirmed), { status: "warning", code: "price_catalog_stale", reason: "price_catalog_unconfirmed", count: 48 });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceCurrentFailed), { status: "ok", code: undefined, reason: "price_update_failed", count: 18 });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceUnverifiedFailed), { status: "ok", code: undefined, reason: "price_update_failed", count: 2 });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceCurrent), { status: "ok", code: undefined, reason: undefined, count: 0 });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceTimeMissing), { status: "warning", code: "price_catalog_age_unknown", reason: "price_catalog_time_missing", count: undefined });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceTimeFuture), { status: "warning", code: "price_catalog_age_unknown", reason: "price_catalog_time_in_future", count: undefined });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceFailedNoTime), { status: "ok", code: undefined, reason: "price_update_failed", count: 0 });
  assert.deepEqual(pick(PRICE_HEALTH_ROWS.priceCurrentOneDayFailed), { status: "ok", code: undefined, reason: "price_update_failed", count: 1 });
});

test("time anomalies with a last failure keep the anomaly reason, warning status and no days, and still name the failure", () => {
  const missing = PRICE_HEALTH_ROWS.priceTimeMissingFailed;
  const future = PRICE_HEALTH_ROWS.priceTimeFutureFailed;
  assert.deepEqual(pick(missing), { status: "warning", code: "price_catalog_age_unknown", reason: "price_catalog_time_missing", count: undefined });
  assert.deepEqual(pick(future), { status: "warning", code: "price_catalog_age_unknown", reason: "price_catalog_time_in_future", count: undefined });
  assert.equal(missing.last_update_outcome, "failed");
  assert.equal(future.last_update_outcome, "failed");
  // 未来时刻晚于失败时刻，按常规比较会把失败当成已被取代；时刻异常时不比较，照实提示。
  assert.ok(Date.parse(future.last_update_at) < Date.parse(future.basis_at));
  assert.equal(priceFreshnessFailureShown(missing), true);
  assert.equal(priceFreshnessFailureShown(future), true);
  assert.equal(priceFreshnessFailureShown(PRICE_HEALTH_ROWS.priceTimeMissing), false);
  assert.equal(priceFreshnessFailureShown(PRICE_HEALTH_ROWS.priceTimeFuture), false);
  for (const lang of ["zh", "en"]) {
    for (const row of [missing, future]) {
      const copy = priceFreshnessCopy(row, lang);
      assert.doesNotMatch(`${copy.cause} ${copy.failure}`, /\d+ ?(天|days?)\b/);
      assert.ok(copy.failure, `${row.reason} ${lang} has a separate failure paragraph`);
    }
  }
  const zhMissing = priceFreshnessCopy(missing, "zh");
  assert.equal(zhMissing.cause, "价目表缺少可用的时刻记录，无法计算时效。");
  assert.equal(zhMissing.failure, "最近一次更新于 2026年12月31日 23:30 UTC 失败，现有价目表没有改动。");
  assert.equal(zhMissing.next, "在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。");
  const zhFuture = priceFreshnessCopy(future, "zh");
  assert.equal(zhFuture.cause, "这份价目表在本机首次出现的时刻晚于本机当前时间，无法计算时效。");
  assert.match(zhFuture.next, /^先核对系统时间/);
  assert.equal(priceFreshnessCopy(PRICE_HEALTH_ROWS.priceTimeFuture, "en").cause, "The price catalog's last online confirmation is later than this Mac's clock, so its age cannot be computed.");
  assert.equal(priceFreshnessCopy(PRICE_HEALTH_ROWS.priceTimeFuture, "en").failure, undefined);
});

test("a failure record without a usable time is shown without a time and cannot be ordered against the basis", () => {
  const row = PRICE_HEALTH_ROWS.priceFailedNoTime;
  assert.equal(row.last_update_at, undefined);
  const zh = priceFreshnessCopy(row, "zh");
  assert.equal(zh.cause, "价目表在 24 小时内做过在线确认，仍在 30 天内。");
  assert.equal(zh.failure, "最近一次更新失败，记录里没有失败时刻；现有价目表没有改动。");
  const en = priceFreshnessCopy(row, "en");
  assert.equal(en.cause, "The price catalog was confirmed online within the last 24 hours, still within 30 days.");
  assert.equal(en.failure, "The last update failed, and the record has no time for it; the current catalog is unchanged.");
  const garbled = judgePriceFreshness({ ...PRICE_HEALTH_INPUTS.priceCurrentFailed, lastUpdate: { outcome: "failed", at: "not-a-time" } }, PRICE_HEALTH_NOW);
  assert.equal(garbled.reason, "price_update_failed");
  assert.equal(garbled.last_update_at, undefined);
});

test("0 and 1 day wording in both languages, exact and lower bound", () => {
  assert.equal(priceFreshnessCopy(PRICE_HEALTH_ROWS.priceCurrentOneDayFailed, "en").cause, "The price catalog was last confirmed online 1 day ago, still within 30 days.");
  assert.equal(priceFreshnessCopy(PRICE_HEALTH_ROWS.priceCurrentOneDayFailed, "zh").cause, "价目表最近一次在线确认是 1 天前，仍在 30 天内。");
  const lower = (basisAt) => judgePriceFreshness({ basisAt, ageBasis: "content_lower_bound", lastUpdate: { outcome: "failed", at: "2027-01-07T11:30:05Z" } }, PRICE_HEALTH_NOW);
  assert.match(priceFreshnessCopy(lower("2027-01-07T09:00:00Z"), "zh").cause, /在本机出现不到 1 天，仍在 30 天内。$/);
  assert.match(priceFreshnessCopy(lower("2027-01-07T09:00:00Z"), "en").cause, /and was first seen here less than a day ago, still within 30 days\.$/);
  assert.match(priceFreshnessCopy(lower("2027-01-06T09:00:00Z"), "en").cause, /and is at least 1 day old, still within 30 days\.$/);
  assert.match(priceFreshnessCopy(lower("2027-01-06T09:00:00Z"), "zh").cause, /至少已有 1 天，仍在 30 天内。$/);
  for (const row of Object.values(PRICE_HEALTH_ROWS)) {
    for (const lang of ["zh", "en"]) {
      const copy = priceFreshnessCopy(row, lang);
      if (!copy) continue;
      assert.doesNotMatch(copy.cause, /\b0 days?\b|\b1 days\b|至少已有 0 天|是 0 天前/);
    }
  }
});

test("current-with-failure rows are already healthy: next names the failure note, not the check, and the read-only note is present", () => {
  for (const state of ["priceCurrentFailed", "priceUnverifiedFailed", "priceFailedNoTime", "priceCurrentOneDayFailed"]) {
    const zh = priceFreshnessCopy(PRICE_HEALTH_ROWS[state], "zh");
    const en = priceFreshnessCopy(PRICE_HEALTH_ROWS[state], "en");
    assert.equal(zh.next, "在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后不再显示这条失败说明。", state);
    assert.doesNotMatch(zh.next, /恢复正常/);
    assert.doesNotMatch(en.next, /this check clears/);
    assert.equal(zh.effect, "只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。");
    assert.ok(en.effect);
  }
  for (const state of ["priceStale", "priceStaleFailed", "priceStaleUnconfirmed", "priceTimeMissing", "priceTimeFuture"]) {
    assert.match(priceFreshnessCopy(PRICE_HEALTH_ROWS[state], "zh").next, /成功后此项恢复正常。$/, state);
  }
});

test("freshness and failure stay separate paragraphs", () => {
  const zh = priceFreshnessCopy(PRICE_HEALTH_ROWS.priceCurrentFailed, "zh");
  assert.equal(zh.cause, "价目表最近一次在线确认是 18 天前，仍在 30 天内。");
  assert.equal(zh.failure, "最近一次更新于 1月7日 11:30 UTC 失败，现有价目表没有改动。");
  const stale = priceFreshnessCopy(PRICE_HEALTH_ROWS.priceStale, "zh");
  assert.equal(stale.failure, undefined);
});

test("failure time: display time zone, year only when it differs from now", () => {
  assert.equal(formatPriceHealthTime("2027-01-07T11:30:05Z", PRICE_HEALTH_NOW, "zh"), "1月7日 11:30 UTC");
  assert.equal(formatPriceHealthTime("2027-01-07T11:30:05Z", PRICE_HEALTH_NOW, "en"), "Jan 7, 11:30 UTC");
  assert.equal(formatPriceHealthTime("2026-12-31T23:30:00Z", PRICE_HEALTH_NOW, "en"), "Dec 31, 2026, 23:30 UTC");
  // 原生按本机时区：同一个 instant 在东八区落到 2027 年，与当前时刻同年，不写年份。
  assert.equal(formatPriceHealthTime("2026-12-31T23:30:00Z", PRICE_HEALTH_NOW, "zh", "Asia/Shanghai"), "1月1日 07:30 GMT+8");
  assert.equal(formatPriceHealthTime("2027-01-07T11:30:05Z", PRICE_HEALTH_NOW, "en", "America/Los_Angeles"), "Jan 7, 03:30 PST");
});

test("published snapshot crossing the threshold reads exactly like a rebuild at the same time", () => {
  const published = judgePriceFreshness(PRICE_HEALTH_INPUTS.priceStaleCrossed, PRICE_HEALTH_NOW);
  assert.deepEqual(pick(published), { status: "ok", code: undefined, reason: "price_update_failed", count: 28 });
  const read = refreshPublishedPriceFreshness(published, PRICE_HEALTH_CROSSED_READ_AT);
  const rebuilt = judgePriceFreshness(PRICE_HEALTH_INPUTS.priceStaleCrossed, PRICE_HEALTH_CROSSED_READ_AT);
  assert.deepEqual(read, rebuilt);
  assert.deepEqual(pick(read), { status: "warning", code: "price_catalog_stale", reason: "price_update_failed", count: 31 });
  assert.deepEqual(priceFreshnessCopy(read, "zh", { now: PRICE_HEALTH_CROSSED_READ_AT }), priceFreshnessCopy(rebuilt, "zh", { now: PRICE_HEALTH_CROSSED_READ_AT }));
});

test("every published row reads like a rebuild, including the time anomalies and the failure without a time", () => {
  for (const [state, inputs] of Object.entries(PRICE_HEALTH_INPUTS)) {
    for (const at of [PRICE_HEALTH_NOW, PRICE_HEALTH_CROSSED_READ_AT, "2027-03-01T00:00:00Z"]) {
      const published = judgePriceFreshness(inputs, PRICE_HEALTH_NOW);
      const read = refreshPublishedPriceFreshness(published, at);
      if (inputs.basisAt == null) assert.deepEqual(read, published, state);
      else assert.deepEqual(read, judgePriceFreshness(inputs, at), `${state} at ${at}`);
    }
  }
});

test("threshold boundary is 720 hours of elapsed time", () => {
  const inputs = { basisAt: "2026-12-08T12:00:00Z", ageBasis: "online_confirmation" };
  assert.equal(judgePriceFreshness(inputs, "2027-01-07T12:00:00.000Z").status, "ok");
  assert.equal(judgePriceFreshness(inputs, "2027-01-07T12:00:00.001Z").status, "warning");
});

test("a failure older than the basis is not reported", () => {
  const row = judgePriceFreshness({ basisAt: "2027-01-06T00:00:00Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "failed", at: "2027-01-05T00:00:00Z" } }, PRICE_HEALTH_NOW);
  assert.equal(row.reason, undefined);
  assert.equal(priceFreshnessCopy(row, "en"), null);
});

test("copy: unknown omits age; lower bound says no confirmation on record", () => {
  for (const state of ["priceTimeMissing", "priceTimeFuture"]) {
    for (const lang of ["zh", "en"]) {
      const { cause } = priceFreshnessCopy(PRICE_HEALTH_ROWS[state], lang);
      assert.doesNotMatch(cause, /\d+ ?(天|days)/, `${state} ${lang}`);
    }
  }
  const lower = priceFreshnessCopy(PRICE_HEALTH_ROWS.priceStaleUnconfirmed, "zh").cause;
  assert.match(lower, /没有在线确认记录/);
  assert.doesNotMatch(lower, /从未在线更新|从未在线确认/);
  assert.equal(priceFreshnessCopy(PRICE_HEALTH_ROWS.priceCurrent, "zh"), null);
});

test("doctor text is derived from the same row", () => {
  assert.equal(priceDoctorText(PRICE_HEALTH_ROWS.priceCurrent), "price_freshness: ok");
  assert.match(priceDoctorText(PRICE_HEALTH_ROWS.priceStaleFailed), /^price_freshness: warning \(price_catalog_stale; count=37\)\n  reason: price_update_failed\n  cause: [^\n]+\n  failure: The last update failed on Jan 7, 11:30 UTC/);
  assert.match(priceDoctorText(PRICE_HEALTH_ROWS.priceTimeMissingFailed), /^price_freshness: warning \(price_catalog_age_unknown\)\n  reason: price_catalog_time_missing\n  cause: [^\n]+\n  failure: The last update failed on Dec 31, 2026, 23:30 UTC/);
  assert.match(priceDoctorText(PRICE_HEALTH_ROWS.priceCurrentFailed), /^price_freshness: ok \(count=18\)\n  reason: price_update_failed\n[\s\S]*\n  next: Run agentdeck price update to download and confirm the current models\.dev catalog; this failure note goes away after it succeeds\.\n  recovery: agentdeck price update\n  effect: Only that command contacts the network; doctor and the menu bar read local records only\.$/);
});

// CARP-CLI-R4-F2：主线 renderDoctorText 只在 Count 非零时写 count=N，JSON 的 count 为 omitempty。
test("doctor head writes count only when it is not zero, whatever the reason", () => {
  const noTime = PRICE_HEALTH_ROWS.priceFailedNoTime;
  assert.equal(noTime.count, 0);
  const text = priceDoctorText(noTime);
  assert.match(text, /^price_freshness: ok\n  reason: price_update_failed\n  cause: [^\n]+\n  failure: [^\n]+/);
  assert.doesNotMatch(text, /count=0/);
  assert.ok(!("count" in priceDoctorJson(noTime)));
  const eighteen = judgePriceFreshness({ basisAt: "2026-12-20T09:10:02Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "succeeded", at: "2026-12-20T09:10:02Z" } }, PRICE_HEALTH_NOW);
  assert.equal(eighteen.reason, undefined);
  assert.equal(priceDoctorText(eighteen), "price_freshness: ok (count=18)");
  assert.equal(priceDoctorJson(eighteen).count, 18);
  assert.equal(priceDoctorText(PRICE_HEALTH_ROWS.priceCurrentOneDayFailed).split("\n")[0], "price_freshness: ok (count=1)");
  assert.equal(priceDoctorText(PRICE_HEALTH_ROWS.priceTimeMissing).split("\n")[0], "price_freshness: warning (price_catalog_age_unknown)");
});

// 用户 2026-12-08「沿用现有桌面恢复」：时刻缺失只在当前目录损坏时出现，App 里能看到这一行的只有「已有发布被恢复、随后刷新失败」，
// 所以这两张健康页标本用原型已有的刷新失败呈现；其余价目表时效标本不带刷新状态（architecture.md §B4「目录损坏时的桌面」）。
test("only the two time-missing health specimens show the retained refresh failure", () => {
  const priceCases = MENUBAR_CASES.filter((item) => /^(health|notice)-price-/.test(item.id));
  assert.equal(priceCases.length, 15);
  assert.deepEqual(priceCases.filter((item) => item.q.refresh !== undefined).map((item) => [item.id, item.q.refresh]),
    [["health-price-time-missing", "failed"], ["health-price-time-missing-failed", "failed"]]);
});
