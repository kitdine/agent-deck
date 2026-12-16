// codex-auto-review-pricing（成员 B，健康页 B1）：价目表时效检查行的唯一规则。
//
// 一行检查由三类输入决定，重建快照与读取已发布快照都调用同一个 judgePriceFreshness：
//   1. 依据时刻 basis_at 与依据性质 age_basis（online_confirmation 确切 / content_lower_bound 下限）；
//   2. 最近一次更新尝试 last_update_outcome、last_update_at（失败记录可能没有可用时刻）；
//   3. 当前时刻 now。
// 时效决定 status 与 code（是否点小点）；依据性质决定天数的措辞；最近一次尝试只决定是否追加一段「更新失败」。
// 失败是否提示的规则只有一条：
//   - 依据时刻可用：失败晚于依据时刻，或失败记录没有可用时刻（无法证明已被之后的确认取代），就提示；
//   - 依据时刻缺失或晚于本机：没有可比的依据，只要最近一次尝试是失败就照实提示。原因码仍是时刻异常的原因码，
//     status 仍为 warning，不显示天数。
// 已发布快照随行带出前两类输入，所以同一时刻读取与重建得到完全相同的行。
//
// 时刻显示：原生按本机当前时区显示并带时区缩写；原型与夹具固定 UTC，所以标本写「UTC」。
// 年份只在该时刻与当前时刻不在同一年（按显示时区）时写出。
//
// 数据全部合成，F-PRICING-2 的时钟为 2027-01-07T12:00:00Z。

export const PRICE_STALE_AFTER_HOURS = 720;
const HOUR = 3600 * 1000;

const recovery = { resource: "price_catalog", action_kind: "update_prices", recovery_command: "agentdeck price update" };

const usableTime = (iso) => (iso == null ? NaN : Date.parse(iso));

function lastUpdateFields(lastUpdate) {
  if (!lastUpdate || lastUpdate.outcome === "none") return { last_update_outcome: "none" };
  return Number.isNaN(usableTime(lastUpdate.at))
    ? { last_update_outcome: lastUpdate.outcome }
    : { last_update_outcome: lastUpdate.outcome, last_update_at: lastUpdate.at };
}

export function judgePriceFreshness({ basisAt = null, ageBasis = null, lastUpdate = { outcome: "none" } }, now) {
  const nowMs = Date.parse(now);
  const base = { name: "price_freshness" };
  const last = lastUpdateFields(lastUpdate);
  const basisMs = usableTime(basisAt);
  if (Number.isNaN(basisMs)) {
    return { ...base, status: "warning", code: "price_catalog_age_unknown", reason: "price_catalog_time_missing", ...recovery, ...last };
  }
  const carried = { basis_at: basisAt, age_basis: ageBasis };
  if (basisMs > nowMs) {
    return { ...base, status: "warning", code: "price_catalog_age_unknown", reason: "price_catalog_time_in_future", ...recovery, ...carried, ...last };
  }
  const ageMs = nowMs - basisMs;
  const count = Math.floor(ageMs / (24 * HOUR));
  const failedMs = usableTime(last.last_update_at);
  const failedAfterBasis = last.last_update_outcome === "failed" && (Number.isNaN(failedMs) || failedMs > basisMs);
  if (ageMs > PRICE_STALE_AFTER_HOURS * HOUR) {
    const reason = failedAfterBasis ? "price_update_failed" : ageBasis === "content_lower_bound" ? "price_catalog_unconfirmed" : "price_catalog_stale";
    return { ...base, status: "warning", code: "price_catalog_stale", reason, count, ...recovery, ...carried, ...last };
  }
  if (failedAfterBasis) {
    return { ...base, status: "ok", reason: "price_update_failed", count, ...recovery, ...carried, ...last };
  }
  return { ...base, status: "ok", count, ...carried, ...last };
}

// 读取已发布快照：只用行内随带的输入与当前时刻，不读数据库。缺少依据时刻的行原样返回。
export function refreshPublishedPriceFreshness(check, now) {
  if (check.name !== "price_freshness" || check.basis_at == null) return check;
  return judgePriceFreshness({
    basisAt: check.basis_at,
    ageBasis: check.age_basis,
    lastUpdate: check.last_update_outcome && check.last_update_outcome !== "none" ? { outcome: check.last_update_outcome, at: check.last_update_at } : { outcome: "none" },
  }, now);
}

// 这一行是否要追加「最近一次更新失败」：judgePriceFreshness 已把可比较时的结论写进 reason；
// 时刻异常时没有可比的依据，按最近一次尝试照实判断。
export function priceFreshnessFailureShown(check) {
  if (check.reason === "price_update_failed") return true;
  return check.code === "price_catalog_age_unknown" && check.last_update_outcome === "failed";
}

export const PRICE_HEALTH_NOW = "2027-01-07T12:00:00Z";
// 已发布快照跨阈值场景：2027-01-07T12:00Z 构建时为 28 天（正常），2027-01-10T12:00Z 读取时为 31 天（过期）。
export const PRICE_HEALTH_CROSSED_READ_AT = "2027-01-10T12:00:00Z";

export const PRICE_HEALTH_INPUTS = {
  priceStale: { basisAt: "2026-11-30T14:26:17Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "none" } },
  priceStaleFailed: { basisAt: "2026-11-30T14:26:17Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "failed", at: "2027-01-07T11:30:05Z" } },
  priceStaleUnconfirmed: { basisAt: "2026-11-20T07:00:00Z", ageBasis: "content_lower_bound", lastUpdate: { outcome: "succeeded", at: "2027-01-07T08:00:00Z" } },
  priceStaleCrossed: { basisAt: "2026-12-10T08:00:00Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "failed", at: "2027-01-06T09:00:00Z" } },
  priceCurrentFailed: { basisAt: "2026-12-20T09:10:02Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "failed", at: "2027-01-07T11:30:05Z" } },
  priceUnverifiedFailed: { basisAt: "2027-01-04T18:00:41Z", ageBasis: "content_lower_bound", lastUpdate: { outcome: "failed", at: "2027-01-07T11:30:05Z" } },
  priceTimeMissing: { basisAt: null, ageBasis: null, lastUpdate: { outcome: "none" } },
  priceTimeFuture: { basisAt: "2027-02-01T00:00:00Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "succeeded", at: "2027-02-01T00:00:00Z" } },
  priceCurrent: { basisAt: "2027-01-07T11:00:00Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "succeeded", at: "2027-01-07T11:00:00Z" } },
  // 时刻异常与最近一次失败并存；失败时刻在上一年，文案写出年份。
  priceTimeMissingFailed: { basisAt: null, ageBasis: null, lastUpdate: { outcome: "failed", at: "2026-12-31T23:30:00Z" } },
  // 晚于本机的是「在本机首次出现」的时刻（下限依据），并且最近一次下载失败。
  priceTimeFutureFailed: { basisAt: "2027-02-01T00:00:00Z", ageBasis: "content_lower_bound", lastUpdate: { outcome: "failed", at: "2027-01-07T11:30:05Z" } },
  // 不满 1 天，且最近一次失败的记录没有可用时刻。
  priceFailedNoTime: { basisAt: "2027-01-07T02:00:00Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "failed" } },
  // 恰好 1 天（26 小时），最近一次失败晚于依据。
  priceCurrentOneDayFailed: { basisAt: "2027-01-06T10:00:00Z", ageBasis: "online_confirmation", lastUpdate: { outcome: "failed", at: "2027-01-07T11:30:05Z" } },
};

// 每个原型状态展示的那一行。跨阈值状态展示的是读取时（2027-01-10T12:00Z）的结果。
export const PRICE_HEALTH_ROWS = Object.fromEntries(Object.entries(PRICE_HEALTH_INPUTS).map(([state, inputs]) => {
  if (state === "priceStaleCrossed") {
    const published = judgePriceFreshness(inputs, PRICE_HEALTH_NOW);
    return [state, refreshPublishedPriceFreshness(published, PRICE_HEALTH_CROSSED_READ_AT)];
  }
  return [state, judgePriceFreshness(inputs, PRICE_HEALTH_NOW)];
}));

// 每一行展示时对应的当前时刻（跨阈值状态是读取时刻）。
export const PRICE_HEALTH_ROW_NOW = Object.fromEntries(Object.keys(PRICE_HEALTH_INPUTS).map((state) => [state, state === "priceStaleCrossed" ? PRICE_HEALTH_CROSSED_READ_AT : PRICE_HEALTH_NOW]));

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function timeParts(ms, timeZone) {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone, year: "numeric", month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZoneName: "short",
  }).formatToParts(new Date(ms));
  return Object.fromEntries(parts.map((part) => [part.type, part.value]));
}

// 失败时刻的显示：按显示时区（原生为本机时区，原型为 UTC）写月日、时分与时区缩写；与当前时刻不同年时写出年份。
export function formatPriceHealthTime(iso, now, lang, timeZone = "UTC") {
  const at = timeParts(Date.parse(iso), timeZone);
  const showYear = at.year !== timeParts(Date.parse(now), timeZone).year;
  if (lang === "zh") return `${showYear ? `${at.year}年` : ""}${at.month}月${at.day}日 ${at.hour}:${at.minute} ${at.timeZoneName}`;
  return `${MONTHS[Number(at.month) - 1]} ${at.day}${showYear ? `, ${at.year}` : ""}, ${at.hour}:${at.minute} ${at.timeZoneName}`;
}

function ageSentence(check, zh) {
  const n = check.count;
  if (check.age_basis === "content_lower_bound") {
    const head = zh
      ? "这份价目表没有在线确认记录（来自文件导入，或是 AgentDeck 开始记录确认之前的数据），"
      : "This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) ";
    if (n === 0) return head + (zh ? "在本机出现不到 1 天" : "and was first seen here less than a day ago");
    return head + (zh ? `至少已有 ${n} 天` : `and is at least ${n} ${n === 1 ? "day" : "days"} old`);
  }
  if (n === 0) return zh ? "价目表在 24 小时内做过在线确认" : "The price catalog was confirmed online within the last 24 hours";
  return zh ? `价目表最近一次在线确认是 ${n} 天前` : `The price catalog was last confirmed online ${n} ${n === 1 ? "day" : "days"} ago`;
}

// 健康页与 doctor 共用的文案，四段各管一件事：
//   cause   时效（或时刻异常）本身；
//   failure 最近一次更新失败（只在 priceFreshnessFailureShown 时出现），与时效分开成段；
//   next    下一步，以及这一步完成后清除的是哪一个提示；
//   effect  只读说明，凡是展开的行都带。
// 返回 null 表示这一行只显示「正常」，不展开。
export function priceFreshnessCopy(check, lang, { now = PRICE_HEALTH_NOW, timeZone = "UTC" } = {}) {
  const zh = lang === "zh";
  const failed = priceFreshnessFailureShown(check);
  if (check.status === "ok" && !failed) return null;

  const failure = !failed
    ? undefined
    : check.last_update_at
      ? (zh ? `最近一次更新于 ${formatPriceHealthTime(check.last_update_at, now, lang, timeZone)} 失败，现有价目表没有改动。` : `The last update failed on ${formatPriceHealthTime(check.last_update_at, now, lang, timeZone)}; the current catalog is unchanged.`)
      : (zh ? "最近一次更新失败，记录里没有失败时刻；现有价目表没有改动。" : "The last update failed, and the record has no time for it; the current catalog is unchanged.");
  const effect = zh ? "只有运行这条命令时才联网；健康检查和菜单栏只读本地记录。" : "Only that command contacts the network; health checks and the menu bar read local records only.";

  let cause;
  if (check.code === "price_catalog_age_unknown") {
    const which = check.age_basis === "content_lower_bound"
      ? (zh ? "这份价目表在本机首次出现的时刻" : "The time this catalog was first seen on this Mac")
      : (zh ? "价目表最近一次在线确认的时刻" : "The price catalog's last online confirmation");
    cause = check.reason === "price_catalog_time_in_future"
      ? (zh ? `${which}晚于本机当前时间，无法计算时效。` : `${which} is later than this Mac's clock, so its age cannot be computed.`)
      : (zh ? "价目表缺少可用的时刻记录，无法计算时效。" : "The price catalog has no usable recorded time, so its age cannot be computed.");
  } else {
    const window = check.status === "warning" ? (zh ? "，已超过 30 天。" : ", which is over 30 days.") : (zh ? "，仍在 30 天内。" : ", still within 30 days.");
    cause = `${ageSentence(check, zh)}${window}`;
  }

  let next;
  if (check.status === "ok") {
    // 时效正常、只有失败说明：在线更新成功后消失的是失败说明，这一行本来就是正常。
    next = zh ? "在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后不再显示这条失败说明。" : "Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this failure note goes away after it succeeds.";
  } else if (check.reason === "price_catalog_time_in_future") {
    next = failed
      ? (zh ? "先核对系统时间，再在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。" : "Check the system clock, then run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds.")
      : (zh ? "先核对系统时间，再在终端运行 agentdeck price update 重新确认；成功后此项恢复正常。" : "Check the system clock, then run agentdeck price update in a terminal to confirm the catalog again; this check clears after it succeeds.");
  } else {
    next = zh ? "在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。" : "Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds.";
  }
  return { cause, failure, next, effect };
}

// doctor 的英文文本，与健康页英文文案同源。
// doctor JSON 的 count 是 omitempty：0 天时省略，其余字段与行数据相同。
export function priceDoctorJson(check) {
  return Object.fromEntries(Object.entries(check).filter(([key, value]) => !(key === "count" && value === 0)));
}

// 头部与主线 renderDoctorText 相同：括号内依次是 code 与非零的 count，与有没有 reason 无关（CARP-CLI-R4-F2）。
export function priceDoctorText(check, options) {
  const details = [check.code, check.count ? `count=${check.count}` : null].filter(Boolean);
  const head = `price_freshness: ${check.status}${details.length > 0 ? ` (${details.join("; ")})` : ""}`;
  const copy = priceFreshnessCopy(check, "en", options);
  if (!copy) return head;
  const lines = [head];
  if (check.reason) lines.push(`  reason: ${check.reason}`);
  lines.push(`  cause: ${copy.cause}`);
  if (copy.failure) lines.push(`  failure: ${copy.failure}`);
  lines.push(`  next: ${copy.next.replace(" in a terminal", "")}`);
  if (check.recovery_command) lines.push(`  recovery: ${check.recovery_command}`);
  lines.push(`  effect: ${copy.effect.replace("health checks and the menu bar", "doctor and the menu bar")}`);
  return lines.join("\n");
}
