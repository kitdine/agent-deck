// 尺寸合同自检：ux/widget.md 的 size-as-depth 表是规范面，这个 board 是它声明的
// 渲染面，两面必须说同一件事。W-F12 就是它们各说各话——文档写 medium 三期各带
// cost 与 tokens、20 根柱子、large 的 peak 带日期，specimen 三条全不是。
//
// 截图证明不了这些：30 根柱子和 20 根柱子在缩略图上分不出来，缺一行 token 也看不出
// 是缺了还是本来就没有。这里逐条数出来。
//
// 也查 ellipsis。溢出量具只看容器有没有被裁，看不见一行文字被 text-overflow 吃掉——
// peak 的日期第一版就是这样悄悄少了 8px，DOM 里有、屏幕上没有。
import { catalogs } from "./i18n.js";
import { quota, quotaMeta } from "./data.js";

// 这三个数是从 ux/widget.md:133-135 抄下来的，故意不从 Widgets.jsx import：
// 共用一个常量的话，把常量改错会同时挪动渲染和期望，断言就永远为真。断言要能失败，
// 期望值就必须独立于被测代码。
const SMALL_BUCKETS = 7;
const MEDIUM_BUCKETS = 20;
const LARGE_BUCKETS = 90;

// 套餐放在哪（claude-local-quota ux/menubar.md「套餐的位置」与状态矩阵）。逐状态照文档与
// 样例含义抄写，不调用 quotaPlan.js，否则就是拿实现验实现。
const LONG_PLAN = "A".repeat(64);
// Claude：[胶囊, 身份区域的登录套餐]，null 表示不出现；"conflict" 表示来源冲突文案。
const CLAUDE_PLAN_PLACE = {
  unifiedReal: ["Max 5x", null],
  claudeLocalConfirmed: ["Max 5x", null],
  claudeLocalUsageFailedRetained: ["Max 5x", null],
  claudeLocalUnconfirmed: [null, "Max 5x"],
  claudeLocalManyModels: [null, "Max 5x"],
  claudeLocalContextChanged: [null, "Max 5x"],
  claudeLocalRawPlan: [null, "claude_team · default_claude_team"],
  // 既有状态的 Claude 身份没有关联结论，一律留在身份区域
  normal: [null, "Pro"], bothOfficial: [null, "Pro"], codexPlus: [null, "Pro"], prose: [null, "Pro"], stale: [null, "Pro"],
  parseFailed: [null, "Pro"], parseFailedMissingLine: [null, "Pro"], parseFailedTimezone: [null, "Pro"],
  identityUnconfirmed: [null, "Pro"], identityConfirmed: [null, "Pro"], expiredMailbox: [null, "Pro"],
  contextChanged: [null, "Pro"], contextKeyReset: [null, "Pro"], contextRecovered: [null, "Pro"],
  planConflict: [null, "conflict"], longPlan: [null, LONG_PLAN],
  // 没有可显示的身份邮箱或身份对象
  identityUnknown: [null, null], claudeApiKey: [null, null], signedOut: [null, null], neverProbed: [null, null], readingOff: [null, null],
};
// Codex：胶囊与本主题之前相同。
const CODEX_PILL = { normal: null, neverProbed: null, readingOff: null, codexPlus: "plus", longPlan: LONG_PLAN };
const codexPill = (variant) => (variant in CODEX_PILL ? CODEX_PILL[variant] : "Pro 100");

export function runContract() {
  const params = new URLSearchParams(window.location.search);
  if (params.get("contract") !== "1") return;
  const lang = params.get("lang") === "en" ? "en" : "zh";
  const dict = catalogs[lang];

  window.setTimeout(async () => {
    const results = [];
    const check = (name, condition) => results.push(`${condition ? "PASS" : "FAIL"}  ${name}`);
    const report = () => {
      const box = document.createElement("pre");
      box.id = "contract-out";
      box.style.cssText = "position:fixed;inset:0;z-index:9999;margin:0;padding:16px;overflow:auto;background:#000;color:#0f0;font:12px ui-monospace;white-space:pre-wrap";
      const failed = results.filter((line) => line.startsWith("FAIL")).length;
      box.textContent = `${results.join("\n")}\n\n${failed === 0 ? "ALL PASS" : failed + " FAILED"}`;
      document.body.appendChild(box);
    };

    if (params.get("surface") === "cli") {
      const active = document.querySelector(".cli-tabs button.active")?.textContent;
      const json = document.querySelector("[data-cli-quota-json] pre")?.textContent;
      // 落点按需求从 URL 推出：显式且有效的 cliTab=json 压过其他参数；否则沿用既有次序。
      const jsonStates = ["claudeLocalConfirmed", "claudeLocalUnconfirmed", "claudeLocalContextChanged"];
      const textStates = ["claudeLocalConfirmed", "claudeLocalUnconfirmed"];
      const isCase = params.get("cliCase") === "fileIdentityChanged";
      const available = isCase || jsonStates.includes(params.get("quota"));
      const earlier = ["auxiliary", "ownership", "engine", "launchservices", "scan"].find((key) => params.has(key));
      const expectedTab = params.get("cliTab") === "json" && available
        ? "quota json"
        : earlier ?? (params.has("health") ? "recovery" : available && !textStates.includes(params.get("quota")) ? "quota json" : textStates.includes(params.get("quota")) ? "quota" : "stats");
      check(`CLI 落在 ${expectedTab} 页签`, active === expectedTab);
      if (available && expectedTab === "quota json") {
        // 名称与无窗口取值照架构 A2、A3、A4、A9 抄写，不从标本数据派生。
        const value = JSON.parse((json ?? "$\n{}").slice((json ?? "$\n{}").indexOf("\n") + 1));
        check("JSON 里没有任何待定名称占位", !/name pending|<!--/.test(json ?? ""));
        check(
          "身份来源与套餐来源都是 claude_local_config",
          value.identity?.source === "claude_local_config" && value.identity?.plan_display?.source === "claude_local_config",
        );
        const state = isCase ? "fileIdentityChanged" : params.get("quota");
        if (state === "claudeLocalConfirmed" || state === "claudeLocalUnconfirmed") {
          check("窗口键为 five_hour、seven_day、seven_day_model:fable", value.windows.map((item) => item.key).join(",") === "five_hour,seven_day,seven_day_model:fable");
          check("最紧窗口键指向 seven_day_model:fable", value.tightest_window_key === "seven_day_model:fable");
        } else {
          check("无窗口时 failure 为 null", value.failure === null);
          check("无窗口时重置次数与套餐原因都是 not_reported", value.reset_allowance === null && value.reset_allowance_reason === "not_reported" && value.plan_reason === "not_reported");
          check("无窗口时没有来源、观测时间与最紧窗口键", value.windows.length === 0 && [value.source, value.observed_at, value.tightest_window_key].every((item) => item === null));
          check(
            state === "claudeLocalContextChanged" ? "已失效时 quota_context 是失效对象" : "换号缓存滞后时 quota_context 为 null",
            state === "claudeLocalContextChanged"
              ? value.quota_context?.reason === "context_changed" && typeof value.quota_context?.invalidated_at === "string"
              : value.quota_context === null,
          );
          const text = document.querySelector("[data-cli-quota-case-text] pre")?.textContent ?? "";
          check(
            "无窗口时文本不折叠成一行：头行与归属句",
            text.slice(text.indexOf("Claude, ")) === "Claude, plan not reported\n  account attribution cannot be confirmed",
          );
        }
      }
      if (isCase && expectedTab === "quota json") {
        const value = JSON.parse((json ?? "$\n{}").slice((json ?? "$\n{}").indexOf("\n") + 1));
        check("文件账号已切换：不带任何窗口，也没有最紧窗口键", Array.isArray(value.windows) && value.windows.length === 0 && value.tightest_window_key === null);
        check("文件账号已切换：归属未确认", value.attribution_confirmed === false);
        check(
          "文件账号已切换：身份是已识别的账号 B 且关联未确认",
          value.identity?.state === "identified" && value.identity?.email_masked === "n***w@example.test" && value.identity?.quota_association === "unconfirmed",
        );
        check("文件账号已切换：没有来源、观测时间、失败与失效上下文", [value.source, value.observed_at, value.failure, value.quota_context].every((item) => item === null));
        check("文件账号已切换：账号 A 的窗口与邮箱都不出现", !/five_hour|Fable|claude_local_cache|c\*\*\*e@/.test(json ?? ""));
        const text = document.querySelector("[data-cli-quota-case-text] pre")?.textContent ?? "";
        check(
          "文件账号已切换：文本只有 Claude 头行与归属句",
          text.slice(text.indexOf("Claude, ")) === "Claude, plan not reported\n  account attribution cannot be confirmed",
        );
      }
      // 两个 quota 页签上的每一份 `agentdeck quota` 文本：Claude 段没有重置次数行，有重置
      // 次数的 Codex 段照旧。期望行照实现的写法抄写。
      const quotaTexts = [...document.querySelectorAll("[data-cli-quota] pre, [data-cli-quota-case-text] pre")]
        .map((node) => node.textContent)
        .filter((text) => text.includes("Claude, "));
      if (quotaTexts.length) {
        check("CLI 文本的 Claude 段没有 reset allowance 行", quotaTexts.every((text) => !text.slice(text.indexOf("Claude, ")).includes("reset allowance")));
        check(
          "CLI 文本的 Codex 段保留 reset allowance 行",
          quotaTexts.every((text) => text.slice(0, text.indexOf("Claude, ")).includes("\n  reset allowance: 3 remaining, total not reported\n")),
        );
      }
      report();
      return;
    }

    if (params.get("surface") !== "widgets") {
      await document.fonts.ready;
      const chips = [...document.querySelectorAll('[data-testid="rhythm-summary"] [data-stat-chip]')];
      check("Popover 节律保留四个 stat chip", chips.length === 4);
      // 当前网格的最大单元是 15 时；原生 hourWindow 显示该小时及下一小时。
      // 期望独立于标本的峰值选择与 formatter，不能沿用它的两小时派生范围。
      const expected = lang === "en" ? "3:00\u202fPM–4:00\u202fPM" : "15:00–16:00";
      const peak = document.querySelector('[data-testid="rhythm-summary"] [data-stat-chip="peak-window"] [data-stat-line="value"]');
      check("Popover peak 与原生本地化一小时窗口同形", peak?.textContent === expected);
      const lines = [...document.querySelectorAll('[data-testid="menubar-popover"] [data-stat-line]')];
      check("Popover stat chip 的文字在正常布局中完整可见", lines.length >= 8 && lines.every((line) => line.scrollWidth <= line.clientWidth + 1));
      if (params.get("tab") === "quota") {
        // 官方重置次数：没有值的卡不画这一行（任何状态、两端同一规则），有值的卡照旧。
        const label = lang === "en" ? "Official resets" : "官方重置次数";
        const left = lang === "en" ? "3 left" : "剩 3 次";
        const cards = [...document.querySelectorAll(".quota-client")];
        const entries = quota(params.get("quota") || "normal").clients;
        const shows = (card) => card.textContent.includes(label) || !!card.querySelector(".quota-allowance");
        const claudeCard = cards.find((card) => card.dataset.client === "claude");
        check("Claude 卡不出现官方重置次数（标签、原因与占位都没有）", !claudeCard || !shows(claudeCard));
        check(
          "没有重置次数的卡都不画这一行",
          cards.every((card) => entries.find((entry) => entry.client === card.dataset.client)?.reset_allowance != null || !shows(card)),
        );
        const holders = cards.filter(
          (card) =>
            card.dataset.client === "codex" &&
            entries.find((entry) => entry.client === "codex")?.reset_allowance != null &&
            entries.find((entry) => entry.client === "codex")?.failure !== "probe_disabled",
        );
        if (holders.length) {
          check(
            "有重置次数的 Codex 卡仍显示它与剩余次数",
            holders.every((card) => {
              const row = card.querySelector(".quota-allowance");
              return !!row && row.getBoundingClientRect().height > 0 && row.textContent.includes(label) && row.textContent.includes(left);
            }),
          );
        }
      }
      if (params.get("tab") === "quota") {
        const variant = params.get("quota") || "normal";
        const entries = quota(variant).clients;
        const words = lang === "en"
          ? {
              plan: "Plan",
              prefix: "Sign-in plan",
              missing: "not reported by quota source",
              conflict: "Plan sources disagree",
              help: "Claude Max 5x (raw value claude_max)",
              org: "Organization: Kitdine Labs",
              orgLabel: "Organization",
              forbiddenOrg: "Workspace",
              codexRaw: "raw value prolite",
              assocConfirmed: "Same account as quota",
              assocUnconfirmed: "Not confirmed as the quota account",
              oldAssoc: ["Same account as this quota", "Not confirmed as the account behind this quota"],
              attribution: "account attribution unconfirmed",
              stale: "Stale",
              justRead: "just read",
              sources: {
                codex_app_server: "Codex app-server",
                claude_local_cache: "Claude local cache",
                claude_usage_prose: "Claude /usage",
                claude_statusline: "Claude status line",
              },
            }
          : {
              plan: "套餐",
              prefix: "登录套餐",
              missing: "额度来源不提供套餐",
              conflict: "套餐来源不一致",
              help: "Claude Max 5x（原值 claude_max）",
              org: "组织: Kitdine Labs",
              orgLabel: "组织",
              forbiddenOrg: "工作区",
              codexRaw: "原值 prolite",
              assocConfirmed: "与额度同一账号",
              assocUnconfirmed: "与额度的账号关联未确认",
              oldAssoc: ["与此卡额度为同一账号", "与此卡额度的账号关联未确认"],
              attribution: "无法确认账号归属",
              stale: "已过期",
              justRead: "刚刚读取",
              sources: {
                codex_app_server: "Codex app-server",
                claude_local_cache: "Claude 本地缓存",
                claude_usage_prose: "Claude /usage",
                claude_statusline: "Claude 状态栏",
              },
            };
        const formatReadTime = (observedAt) => {
          if (observedAt == null) return null;
          const mins = Math.max(0, Math.round((quotaMeta.now - observedAt) / 60));
          if (mins < 1) return words.justRead;
          const fmt = new Intl.RelativeTimeFormat(lang === "en" ? "en-US" : "zh-Hans", { numeric: "auto" });
          const rel =
            mins < 60
              ? fmt.format(-mins, "minute")
              : mins < 1440
                ? fmt.format(-Math.round(mins / 60), "hour")
                : fmt.format(-Math.round(mins / 1440), "day");
          return lang === "en" ? `read ${rel}` : `${rel}读取`;
        };
        const isCurrentId = (id) =>
          id?.state === "identified" &&
          id.freshness === "current" &&
          typeof id.current_until === "number" &&
          quotaMeta.now < id.current_until;
        const hasIdEmail = (id) => !!id?.email_masked && (id.state === "identified" || id.state === "unknown");
        const sourceNames = [...Object.values(words.sources), "claude 本地缓存", "claude local cache", "claude /usage"];

        const cards = [...document.querySelectorAll(".quota-client")];
        const byClient = (card) => entries.find((item) => item.client === card.dataset.client);

        // 统一卡片规则 1–7（两端同一顺序、同一类名、同一文案、同一样式）
        check(
          "任何额度卡顶部都不单独显示无法确认账号归属",
          cards.every((card) => !card.querySelector(":scope > .quota-attribution")),
        );

        const slotRank = (node) => {
          if (node.classList.contains("card-head")) return 0;
          if (node.classList.contains("quota-failure")) return 1;
          if (node.classList.contains("data-row")) return 2;
          if (node.classList.contains("quota-missing")) {
            return node.querySelector(":scope > span")?.textContent === words.plan ? 5 : 2;
          }
          if (node.classList.contains("quota-allowance")) return 3;
          if (node.classList.contains("quota-observed")) return 4;
          if (node.classList.contains("quota-identity") || node.classList.contains("quota-attribution-foot")) return 6;
          return -1;
        };
        check(
          "两端额度卡直接子元素顺序与类名统一",
          cards.every((card) => {
            const ranks = [...card.children].map(slotRank);
            return ranks.length >= 2 && ranks[0] === 0 && ranks.every((rank, idx) => rank >= 0 && (idx === 0 || rank >= ranks[idx - 1]));
          }),
        );

        const codexForStyle = cards.find((card) => card.dataset.client === "codex");
        const claudeForStyle = cards.find((card) => card.dataset.client === "claude");
        if (
          codexForStyle?.querySelector(".data-row") &&
          claudeForStyle?.querySelector(".data-row") &&
          codexForStyle.querySelector(".quota-identity-details") &&
          claudeForStyle.querySelector(".quota-identity-details")
        ) {
          const cardLook = (card) => {
            const pick = (sel, props) => {
              const node = card.querySelector(sel);
              if (!node) return "";
              const style = getComputedStyle(node);
              return props.map((prop) => style[prop]).join(",");
            };
            return [
              pick(".card-head strong", ["fontSize", "fontWeight", "color"]),
              pick(".card-head small", ["fontSize", "color"]),
              pick(".data-row span", ["fontSize", "color"]),
              pick(".quota-identity", ["fontSize", "borderTopWidth", "paddingTop"]),
              pick(".quota-identity-row", ["fontSize"]),
              pick(".quota-identity-details", ["fontSize", "color", "display", "flexWrap"]),
            ].join("|");
          };
          check("两端额度卡标题、窗口与登录信息样式一致", cardLook(codexForStyle) === cardLook(claudeForStyle));
        }

        check(
          "标题右侧只写读取时间，来源名只在悬停与无障碍名称中",
          cards.every((card) => {
            const entry = byClient(card);
            const small = card.querySelector(".card-head small");
            if (!entry || !small) return false;
            const visible = small.textContent ?? "";
            if (sourceNames.some((name) => visible.includes(name))) return false;
            if (entry.failure === "probe_disabled" || entry.quota_context?.reason || entry.observed_at == null) {
              return visible === "—" && small.getAttribute("title") == null && small.getAttribute("aria-label") == null;
            }
            const age = formatReadTime(entry.observed_at);
            const wantVisible = entry.stale ? `${age} · ${words.stale}` : age;
            const src = entry.source ? words.sources[entry.source] ?? null : null;
            const wantHelp = [src, age, entry.stale ? words.stale : null].filter(Boolean).join(" · ");
            return visible === wantVisible && small.getAttribute("title") === wantHelp && small.getAttribute("aria-label") === wantHelp;
          }),
        );

        check(
          "窗口进度条下只在读取时间与标题不同时显示自己的时间，来源在悬停",
          cards.every((card) => {
            const entry = byClient(card);
            if (!entry || entry.failure === "probe_disabled" || entry.quota_context?.reason) return true;
            const headAge = formatReadTime(entry.observed_at);
            const rows = [...card.querySelectorAll(":scope > .data-row")];
            if (rows.length !== entry.windows.length) return false;
            return rows.every((row, idx) => {
              const win = entry.windows[idx];
              const winAge = formatReadTime(win.observed_at);
              const meta = row.querySelector(".quota-window-meta");
              if (!winAge || winAge === headAge) return !meta;
              if (!meta) return false;
              const visible = meta.textContent ?? "";
              if (sourceNames.some((name) => visible.includes(name))) return false;
              const srcKey = win.source ?? entry.source;
              const src = srcKey ? words.sources[srcKey] ?? null : null;
              const wantHelp = [src, winAge].filter(Boolean).join(" · ");
              return visible === winAge && meta.getAttribute("title") === wantHelp && meta.getAttribute("aria-label") === wantHelp;
            });
          }),
        );

        check(
          "官方重置次数排在本地观察到重置之前，无数据不显示",
          cards.every((card) => {
            const entry = byClient(card);
            if (!entry || entry.failure === "probe_disabled") return true;
            const allow = card.querySelector(".quota-allowance");
            const obs = card.querySelector(".quota-observed");
            if ((entry.observed_reset_at != null) !== !!obs) return false;
            if (allow && obs && !(allow.compareDocumentPosition(obs) & Node.DOCUMENT_POSITION_FOLLOWING)) return false;
            return true;
          }),
        );

        check(
          "登录信息固定两行，两端统一使用组织标签",
          cards.every((card) => {
            const entry = byClient(card);
            if (!entry) return false;
            if (card.textContent.includes(words.forbiddenOrg)) return false;
            const idNode = card.querySelector(".quota-identity");
            if (!entry.identity || entry.failure === "probe_disabled") return !idNode;
            if (!idNode) return false;
            if (idNode.querySelector(".quota-identity-context, .quota-identity-meta, p.quota-identity-assoc")) return false;
            const kids = [...idNode.children];
            if (kids.length < 1 || kids.length > 2) return false;
            if (!kids[0].classList.contains("quota-identity-row")) return false;
            if (kids.length === 2 && !kids[1].classList.contains("quota-identity-details")) return false;
            const orgNode = idNode.querySelector(".quota-identity-org");
            const wantOrg = hasIdEmail(entry.identity) && entry.identity.organization_name
              ? `${words.orgLabel}: ${entry.identity.organization_name}`
              : null;
            return (orgNode?.textContent ?? null) === wantOrg;
          }),
        );

        check(
          "登录信息第二行按统一规则与文案显示关联项、分隔符与读取时间",
          cards.every((card) => {
            const entry = byClient(card);
            if (!entry || !entry.identity || entry.failure === "probe_disabled") return true;
            if (words.oldAssoc.some((old) => card.textContent.includes(old))) return false;
            const idNode = card.querySelector(".quota-identity");
            if (!idNode) return false;
            const id = entry.identity;
            const emailOk = hasIdEmail(id);
            const current = isCurrentId(id);
            const assocNode = idNode.querySelector(".quota-identity-assoc");
            if (emailOk && id.state === "identified") {
              const wantAssoc = current && id.quota_association === "confirmed" && entry.windows.length > 0 ? words.assocConfirmed : words.assocUnconfirmed;
              if (assocNode?.textContent !== wantAssoc) return false;
            } else if (assocNode) {
              return false;
            }
            const timeNode = idNode.querySelector(".quota-identity-time");
            const reasonNode = idNode.querySelector(".quota-identity-reason");
            if (current && (timeNode || reasonNode)) return false;
            if (!current && id.observed_at != null && !timeNode) return false;
            if (!current && id.unknown_reason && !reasonNode) return false;
            const details = idNode.querySelector(".quota-identity-details");
            if (details) {
              // 除第一项外，每项左侧自带分隔点；折到行首的分隔点落在被裁掉的留白里。
              const left = details.getBoundingClientRect().left + 12;
              const parts = [...details.children];
              for (let i = 0; i < parts.length; i += 1) {
                const seps = parts[i].querySelectorAll(":scope > .quota-identity-sep");
                if (!parts[i].classList.contains("quota-identity-item") || seps.length !== (i === 0 ? 0 : 1)) return false;
                if (i === 0) continue;
                if (seps[0].textContent !== " · ") return false;
                const sameLine = Math.abs(parts[i].getBoundingClientRect().top - parts[i - 1].getBoundingClientRect().top) < 2;
                if (!sameLine && seps[0].getBoundingClientRect().right > left + 1) return false;
              }
            }
            return true;
          }),
        );

        check(
          "没有可显示关联项且归属未确认时在卡片底部同一位置显示归属句",
          cards.every((card) => {
            const entry = byClient(card);
            if (!entry) return false;
            const attrNodes = [...card.querySelectorAll(".quota-attribution")];
            const foot = card.querySelector(".quota-attribution-foot");
            if (entry.failure === "probe_disabled") return attrNodes.length === 0 && !foot;
            const needsFallback =
              !(hasIdEmail(entry.identity) && entry.identity.state === "identified") && entry.attribution_confirmed === false;
            if (!needsFallback) return attrNodes.length === 0 && !foot;
            if (entry.identity) {
              return !foot && attrNodes.length === 1 && attrNodes[0].closest(".quota-identity-details") != null && attrNodes[0].textContent === words.attribution;
            }
            return !!foot && card.lastElementChild === foot && attrNodes.length === 1 && attrNodes[0].textContent === words.attribution && !card.querySelector(".quota-identity");
          }),
        );

        check(
          "窗口标签任何宽度都带型号，跨度完整可见",
          cards.every((card) => {
            const entry = byClient(card);
            const labels = [...card.querySelectorAll(".quota-window-label")];
            if (!entry || labels.length !== card.querySelectorAll(".data-row").length) return false;
            return labels.every((label, i) => {
              const model = label.querySelector(".quota-window-model");
              const span = label.querySelector(".quota-window-span");
              return !!span && !!model === !!entry.windows[i].label && span.scrollWidth <= span.clientWidth + 1 &&
                span.getBoundingClientRect().right <= label.getBoundingClientRect().right + 1 &&
                (!model || model.scrollWidth <= model.clientWidth + 1 || entry.windows.filter((item) => item.label && item.window_minutes === entry.windows[i].window_minutes).length < 2 || / #\d+$/.test(span.textContent)) &&
                new Set(labels.map((item) => item.textContent)).size === labels.length;
            });
          }),
        );

        if (variant === "quotaEdgeCases" && params.get("width") === "280") {
          check(
            "同跨度的长名称截断时带序号",
            [...document.querySelectorAll('.quota-client[data-client="claude"] .quota-window-span')].filter((node) => / #[0-9]+$/.test(node.textContent)).length >= 2,
          );
        }

        check(
          "额度百分比整数不带小数",
          cards.every((card) => {
            const entry = byClient(card);
            const values = [...card.querySelectorAll(".data-row strong")].map((node) => node.textContent);
            return !!entry && values.every((text, i) => /[.,]/.test(text) === (Math.abs(Math.round(entry.windows[i].used_percent) - entry.windows[i].used_percent) >= 0.05));
          }),
        );

        check(
          "统一额度卡内容不超出卡片宽度",
          cards.every((card) => {
            const cardBox = card.getBoundingClientRect();
            const targets = card.querySelectorAll(".card-head small, .quota-window-meta, .quota-identity-details, .quota-attribution-foot");
            return [...targets].every((node) => node.getBoundingClientRect().right <= cardBox.right + 1);
          }),
        );

        check(
          "没有套餐的缺失行两端都不画，来源冲突与不可安全显示的提示保留",
          cards.every((card) => {
            const entry = byClient(card);
            const display = entry?.plan_display;
            // 额度侧提示与窗口、失效状态无关，只有整卡折叠（读取关闭）或无窗口的定稿卡不画。
            const notice =
              entry?.failure !== "probe_disabled" &&
              !(entry?.native_empty_card === true && entry.windows.length === 0) &&
              (display?.state === "conflict" ||
                (display?.state === "missing" && display.reason === "unsafe_value") ||
                (display === undefined && !entry?.plan && entry?.plan_reason === "unsafe_value"));
            const rows = [...card.querySelectorAll(".quota-missing > span")].filter((label) => label.textContent === words.plan);
            return !card.textContent.includes(words.missing) && rows.length === (notice ? 1 : 0);
          }),
        );
        const claude = cards.find((card) => card.dataset.client === "claude");
        if (claude && variant in CLAUDE_PLAN_PLACE) {
          const [wantPill, wantRow] = CLAUDE_PLAN_PLACE[variant];
          const pills = claude.querySelectorAll(".card-head .quota-plan");
          check("Claude 标题胶囊按套餐位置规则出现", wantPill == null ? pills.length === 0 : pills.length === 1 && pills[0].textContent === wantPill);
          const row = claude.querySelector(".quota-identity-plan");
          const wantText = wantRow == null ? null : `${words.prefix}: ${wantRow === "conflict" ? words.conflict : wantRow}`;
          check("Claude 身份区域的登录套餐按规则出现", (row?.textContent ?? null) === wantText);
          if (wantPill != null) {
            const pill = pills[0];
            check(
              "胶囊取身份侧套餐时，悬停与朗读是身份侧的完整名与原值",
              pill?.getAttribute("title") === words.help && pill?.getAttribute("aria-label") === words.help,
            );
            const identity = claude.querySelector(".quota-identity");
            check(
              "胶囊取身份侧套餐时，身份区域只留组织与关联、朗读也不再重复套餐",
              identity?.querySelector(".quota-identity-org")?.textContent === words.org &&
                identity?.querySelector(".quota-identity-details")?.textContent === `${words.org} · ${words.assocConfirmed}` &&
                !identity.textContent.includes("Max 5x") &&
                !(identity.getAttribute("aria-label") ?? "").includes(words.prefix),
            );
            // 与 Codex 同一位置、同一元素与样式
            const other = cards.find((card) => card.dataset.client === "codex")?.querySelector(".card-head .quota-plan");
            const look = (node) => {
              const style = getComputedStyle(node);
              return [node.previousElementSibling?.tagName, style.fontSize, style.fontWeight, style.color, style.backgroundColor, style.borderTopWidth, style.borderRadius, node.getBoundingClientRect().height].join("|");
            };
            if (other) check("Claude 胶囊与 Codex 胶囊同位置同样式", !!pill && look(pill) === look(other));
            const head = claude.querySelector(".card-head").getBoundingClientRect();
            const box = pill?.getBoundingClientRect();
            check("胶囊在标题行内且完整显示", !!box && box.left >= head.left && box.right <= head.right + 0.5 && pill.scrollWidth <= pill.clientWidth + 1);
          }
        }
        const codex = cards.find((card) => card.dataset.client === "codex");
        if (codex) {
          const pill = codex.querySelector(".card-head .quota-plan");
          const want = variant === "quotaEdgeCases" ? null : codexPill(variant);
          check(
            "Codex 标题胶囊与此前一致",
            (pill?.textContent ?? null) === want && (want !== "Pro 100" || (pill.getAttribute("title") ?? "").includes(words.codexRaw)),
          );
          // 额度侧来源冲突时没有胶囊，身份侧套餐按规则 3 留在登录行。
          check("Codex 身份区域的登录套餐按规则出现", !!codex.querySelector(".quota-identity-plan") === (variant === "quotaEdgeCases"));
        }
      }
      if (params.get("quota") === "claudeLocalContextChanged") {
        // 原生门控：无窗口的失效卡不出现额度级套餐行与官方重置次数行，顶部不出现归属句。
        const claude = document.querySelector('.quota-client[data-client="claude"]');
        const words = lang === "en"
          ? { discarded: "Discarded", resets: "Official resets", planReason: "not reported by quota source", plan: "Sign-in plan: Max 5x", assoc: "Not confirmed as the quota account" }
          : { discarded: "已失效", resets: "官方重置次数", planReason: "额度来源不提供套餐", plan: "登录套餐: Max 5x", assoc: "与额度的账号关联未确认" };
        const missing = [...(claude?.querySelectorAll(".quota-missing") ?? [])];
        check("L3 的缺失行只有已失效这一行", missing.length === 1 && missing[0].querySelector("b")?.textContent === words.discarded);
        check("L3 不出现官方重置次数行", !!claude && !claude.textContent.includes(words.resets) && !claude.querySelector(".quota-allowance"));
        check("L3 不出现额度级套餐行", !!claude && !claude.textContent.includes(words.planReason) && !claude.querySelector(".quota-plan"));
        check("L3 没有顶部归属句、本地观察到重置与窗口行", !!claude && !claude.querySelector(".quota-attribution, .quota-observed, .data-row"));
        check(
          "L3 身份区域仍显示新登录、登录套餐与未确认的关联项",
          claude?.querySelector(".quota-identity-email")?.textContent === "n***w@example.test" &&
            claude?.querySelector(".quota-identity-plan")?.textContent === words.plan &&
            claude?.querySelector(".quota-identity-assoc")?.textContent === words.assoc,
        );
        check("L3 的 Codex 卡仍有官方重置次数", !!document.querySelector('.quota-client[data-client="codex"] .quota-allowance'));
      }
      if (params.get("quota") === "claudeLocalUsageFailedRetained") {
        const claude = document.querySelector('.quota-client[data-client="claude"]');
        const failure = claude?.querySelector(".quota-failure");
        const box = failure?.getBoundingClientRect();
        check("探测失败行可见且用既有原因文案", failure?.textContent === (lang === "en" ? "probe failed" : "探测失败") && box.width > 0 && box.height > 0);
        check("保留的三个窗口仍在，且失败行排在窗口之前", claude?.querySelectorAll(".data-row").length === 3 && !!(failure?.compareDocumentPosition(claude.querySelector(".data-row")) & Node.DOCUMENT_POSITION_FOLLOWING));
        check("保留窗口有证据且身份当前：不显示归属句", !!claude && !claude.querySelector(".quota-attribution"));
        check(
          "关联项仍是同一账号",
          claude?.querySelector(".quota-identity-assoc")?.textContent === (lang === "en" ? "Same account as quota" : "与额度同一账号"),
        );
        check(
          "标题右侧只显示读取时间且悬停指向本地缓存",
          claude?.querySelector(".card-head small")?.textContent === (lang === "en" ? "read 2 minutes ago" : "2分钟前读取") &&
            (claude?.querySelector(".card-head small")?.getAttribute("title") ?? "").startsWith(lang === "en" ? "Claude local cache · " : "Claude 本地缓存 · "),
        );
        check("Codex 卡没有失败行", !document.querySelector('.quota-client[data-client="codex"] .quota-failure'));
      }
      if (params.get("quota") === "claudeLocalRawPlan") {
        const plan = document.querySelector('.quota-client[data-client="claude"] .quota-identity-plan');
        const expectedPlan = lang === "en" ? "Sign-in plan: claude_team · default_claude_team" : "登录套餐: claude_team · default_claude_team";
        check("未收录套餐的两个原值都写在登录套餐行上", plan?.textContent === expectedPlan);
        check("套餐行完整可见，没有被省略", !!plan && plan.scrollWidth <= plan.clientWidth + 1);
        check(
          "套餐的悬停说明与朗读同样列出两个原值",
          [plan?.title, plan?.closest(".quota-identity")?.getAttribute("aria-label")].every((text) => (text ?? "").includes("claude_team · default_claude_team")),
        );
      }
      // 收窄真实行宽，证明文字会缩小而非直接 ellipsis；再越过原生最小比例，
      // 证明它会停止缩小。这只改本轮探针的 DOM，结束后恢复实际布局。
      for (const kind of ["label", "value", "note"]) {
        const line = lines.find((node) => node.dataset.statLine === kind);
        if (!line) continue;
        const base = kind === "value" ? 12 : 10;
        const minimum = kind === "value" ? 0.7 : 0.72;
        const range = document.createRange();
        range.selectNodeContents(line);
        const originalWidth = line.style.width;
        const originalFont = line.style.fontSize;
        line.style.fontSize = `${base}px`;
        const natural = range.getBoundingClientRect().width;
        line.style.width = `${natural * 0.85}px`;
        await new Promise((resolve) => window.setTimeout(resolve, 100));
        const fitted = parseFloat(getComputedStyle(line).fontSize);
        check(`Popover ${kind} 收窄后缩放并保留完整文字`, fitted < base && fitted >= base * minimum - 0.01 && line.scrollWidth <= line.clientWidth + 1);
        line.style.width = `${natural * 0.5}px`;
        await new Promise((resolve) => window.setTimeout(resolve, 100));
        check(`Popover ${kind} 不低于原生最小缩放比例`, Math.abs(parseFloat(getComputedStyle(line).fontSize) - base * minimum) < 0.05);
        line.style.width = originalWidth;
        line.style.fontSize = originalFont;
      }
      report();
      return;
    }
    const card = (size) =>
      [...document.querySelectorAll(`.widget-${size}`)].find((node) =>
        (node.getAttribute("aria-label") ?? "").startsWith(dict.widgets.kinds.magnitude.title),
      );
    const clipped = (node) => !!node && node.scrollWidth > node.clientWidth + 1;

    const small = card("small");
    const medium = card("medium");
    const large = card("large");
    check("三个尺寸的用量卡片都在", !!small && !!medium && !!large);

    // small：7 桶 sparkline
    check(
      `small 的 sparkline 是 ${SMALL_BUCKETS} 桶`,
      small.querySelectorAll(".mini-bars > i").length === SMALL_BUCKETS,
    );

    // medium：三期各带 cost 与 tokens、20 根柱子、轴跟着这 20 天
    const rows = [...medium.querySelectorAll(".w-periods > div")];
    check("medium 是三期对比", rows.length === 3);
    check(
      "medium 三期各有一个成本",
      rows.every((row) => !!row.querySelector("strong")?.textContent.trim()),
    );
    check(
      "medium 三期各有一个 token 值，紧跟在成本下面",
      rows.every((row) => {
        const cost = row.querySelector("strong");
        const tokens = row.querySelector("small");
        return (
          !!tokens?.textContent.trim() &&
          !!cost &&
          cost.compareDocumentPosition(tokens) & Node.DOCUMENT_POSITION_FOLLOWING
        );
      }),
    );
    check(
      `medium 的柱状图正好 ${MEDIUM_BUCKETS} 根`,
      medium.querySelectorAll(".mini-bars > i").length === MEDIUM_BUCKETS,
    );
    check("medium 的柱状图带日期轴", medium.querySelectorAll(".w-axis span").length === 2);

    // large：90 桶填充线，三个 stat chip，peak 带日期
    check("large 的图表是填充线而不是柱子", !!large.querySelector(".area") && !large.querySelector(".area i"));
    const areaLine = large.querySelector(".area .area-line");
    check(
      `large 的填充线取满 ${LARGE_BUCKETS} 天`,
      (areaLine?.getAttribute("d") ?? "").split(/[ML]/).filter(Boolean).length === LARGE_BUCKETS,
    );
    const chips = [...large.querySelectorAll(".w-stats > div")];
    check("large 有三个 stat chip", chips.length === 3);
    const peakChip = chips.find((chip) => (chip.querySelector("span")?.textContent ?? "").startsWith(dict.usage.peak));
    check("large 有 peak chip", !!peakChip);
    check("large 的 peak 带日期", !!peakChip?.querySelector("em")?.textContent.trim());

    // 三个 chip 都不能被 ellipsis 吃掉，日期在里面才算真的在屏幕上
    check(
      "stat chip 的标签与值都没有被 ellipsis 截断",
      chips.every((chip) => !clipped(chip.querySelector("span")) && !clipped(chip.querySelector("strong"))),
    );

    // 额度卡。期望值从 ux/widget-quota.md 的 size-as-depth 表抄下，
    // 不从 Widgets.jsx import；两边共用一个常量会让断言永远为真。
    const quotaCard = (size) =>
      [...document.querySelectorAll(`.widget-${size}`)].find((node) =>
        (node.getAttribute("aria-label") ?? "").startsWith(dict.widgets.kinds.quota.title),
      );
    const qSmall = quotaCard("small");
    const qMedium = quotaCard("medium");
    const qLarge = quotaCard("large");
    check("三个尺寸的额度卡片都在", !!qSmall && !!qMedium && !!qLarge);

    const widgetClientGroup = [...document.querySelectorAll(".stage-group")].find(
      (node) => node.querySelector(":scope > span")?.textContent === dict.states.widgetClient,
    );
    check("small / medium 有 Codex / Claude 两个配置选项", widgetClientGroup?.querySelectorAll("button").length === 2);

    const quotaVariant = params.get("quota") ?? "normal";
    const configuredClient = params.get("widgetClient") ?? "codex";
    const largeClients = [...qLarge.querySelectorAll(".w-quota-client")];

    if (quotaVariant === "codexPlus") {
      // Codex Plus：Codex 四个窗口（已用 45/62/12/4），Claude 两个（22/3）。
      // small / medium 呈现的是"配置选定的那一端"，所以期望值必须跟着配置走。
      // 先前这两条写死了 Codex 的数字，于是这块契约只在默认配置下跑过；把
      // 小组件配置成 Claude 时它报错，报的却是自己的假设，不是产品的行为。
      const CODEX_WINDOWS = 4;
      const CLAUDE_WINDOWS = 2;
      const CODEX_WORST = "62%";
      const CLAUDE_WORST = "22%";
      const configuredWindows = configuredClient === "claude" ? CLAUDE_WINDOWS : CODEX_WINDOWS;
      const configuredWorst = configuredClient === "claude" ? CLAUDE_WORST : CODEX_WORST;

      // small：选定端 + 已用最高的那个窗口，不是返回顺序里的第一个。
      check(
        `small 只显示选定的 ${configuredClient}`,
        qSmall.querySelector("header small")?.textContent === dict.clients[configuredClient],
      );
      check("small 只显示一个窗口", qSmall.querySelectorAll(".w-track").length === 1);
      check(
        `small 显示的是 ${configuredClient} 已用最高的窗口`,
        qSmall.querySelector(".w-headline")?.textContent.trim() === configuredWorst,
      );
      check("small 不显示另一端", qSmall.querySelectorAll(".w-quota-client").length === 0);

      // medium：同一个选定端的完整内容——所有窗口加官方重置次数。
      check(
        `medium 只显示选定的 ${configuredClient}`,
        qMedium.querySelector("header small")?.textContent === dict.clients[configuredClient],
      );
      check(
        `medium 显示该端全部 ${configuredWindows} 个窗口`,
        qMedium.querySelectorAll(".w-quota-row").length === configuredWindows,
      );
      check("medium 不显示另一端", qMedium.querySelectorAll(".w-quota-client").length === 0);

      // large：两端同时在，上下等分。
      check("large 上下排列 2 个端", largeClients.length === 2);
      check(
        "large 端顺序是 Codex 然后 Claude",
        largeClients.map((node) => node.dataset.client).join(",") === "codex,claude",
      );
      const largeCodex = largeClients.find((node) => node.dataset.client === "codex");
      const largeClaude = largeClients.find((node) => node.dataset.client === "claude");
      check(`large Codex 显示 ${CODEX_WINDOWS} 个窗口`, largeCodex?.querySelectorAll(".w-quota-row").length === CODEX_WINDOWS);
      check(`large Claude 显示 ${CLAUDE_WINDOWS} 个窗口`, largeClaude?.querySelectorAll(".w-quota-row").length === CLAUDE_WINDOWS);
      // 重置次数属于 popover，不属于小组件。这条断言不是多余的重复：
      // 它是在防止有人日后"顺手"把它加回来——小组件没有展开的位置。
      check(
        "小组件三个尺寸都不出现官方重置次数",
        [qSmall, qMedium, qLarge].every((card) => !card.textContent.includes(dict.quota.allowance)),
      );
      // 上下等分：两块高度一致，且一起填满卡片。只断言"等高"是不够的——
      // 容器不撑开时两块同样等高，却挤在顶部、底下留一大片空白，断言照样通过。
      // 所以必须同时量"是否填满"，那才是"上下各自居中"真正依赖的性质。
      const heights = largeClients.map((node) => Math.round(node.getBoundingClientRect().height));
      check("large 两端等高", heights.length === 2 && Math.abs(heights[0] - heights[1]) <= 1);
      const split = qLarge.querySelector(".w-quota-split");
      const body = qLarge.querySelector(".widget-body");
      const splitBox = split?.getBoundingClientRect();
      const bodyBox = body?.getBoundingClientRect();
      check(
        "large 的上下两半填满卡片，不是挤在顶部",
        !!splitBox && !!bodyBox && bodyBox.height - splitBox.height <= 1,
      );
    } else if (["claudeLocalConfirmed", "claudeLocalUnconfirmed", "claudeLocalRawPlan"].includes(quotaVariant)) {
      // claude-local-quota：Codex 三个窗口（已用 79/12/4），Claude 三个（22/18/41），
      // 第三个是按模型窗口。期望值照抄需求里的各尺寸取舍，不从标本数据派生。
      const claudeRows = [...(qLarge.querySelector('.w-quota-client[data-client="claude"]')?.querySelectorAll(".w-quota-row") ?? [])];
      check("large Claude 显示 3 个窗口", claudeRows.length === 3);
      check("large Claude 第三行是 Fable 按模型窗口", (claudeRows[2]?.querySelector("span")?.textContent ?? "").startsWith("Fable · "));
      if (configuredClient === "claude") {
        check("small 显示 Claude 最紧窗口 41%", qSmall.querySelector(".w-headline")?.textContent.trim() === "41%");
        check("small 最紧窗口标签带额度名 Fable", (qSmall.querySelector(".w-eyebrow")?.textContent ?? "").startsWith("Fable · "));
        // medium 显示全部窗口，按来源顺序（ux/widget.md 第 3 节）。
        const mediumNames = [...qMedium.querySelectorAll(".w-quota-row span")].map((node) => node.textContent.split(" · ")[0]);
        const expectedMedium = lang === "en" ? ["5h window", "7d window", "Fable"] : ["5 小时窗", "7 天窗", "Fable"];
        check("medium 按来源顺序显示 Claude 全部 3 个窗口", mediumNames.join("|") === expectedMedium.join("|"));
      }
      // 页脚取本尺寸实际显示的窗口里最旧的观测。确认态三个窗口同一时刻；未确认态的
      // 5 小时窗早一分钟，只有 small（只显示 Fable）仍是 2m。
      const footer = (card) => card.querySelector(":scope > footer")?.textContent.trim();
      const read = (age) => (lang === "en" ? `read ${age}` : `${age}读取`);
      const stalest = quotaVariant === "claudeLocalUnconfirmed" ? "3m" : "2m";
      if (configuredClient === "claude") {
        check("small 页脚是它显示的那个窗口的时间 2m", footer(qSmall) === read("2m"));
        check(`medium 页脚是显示窗口里最旧的时间 ${stalest}`, footer(qMedium) === read(stalest));
      }
      check(`large 页脚是显示窗口里最旧的时间 ${stalest}`, footer(qLarge) === read(stalest));
      const suffix = lang === "en" ? "quota unconfirmed" : "与额度关联未确认";
      const claudeLogin = qLarge.querySelector('.w-quota-client[data-client="claude"] .w-quota-signed-in');
      check("large Claude 有当前登录行", !!claudeLogin);
      check(
        "large Claude 登录行的关联后缀只在未确认时出现",
        (claudeLogin?.textContent ?? "").includes(suffix) === (quotaVariant === "claudeLocalUnconfirmed"),
      );
    } else if (quotaVariant === "claudeLocalManyModels") {
      check(
        "按模型窗口键是 seven_day_model:<slug>",
        quota("claudeLocalManyModels").clients[1].windows.map((item) => item.key).join(",") ===
          "five_hour,seven_day,seven_day_model:fable,seven_day_model:opus-5-5-1m-context",
      );
      // 固定尺寸放下全部内容：两个按额度命名的窗口在 medium 与 large 上都显示。
      const names = (rows) => rows.map((row) => row.querySelector("span").textContent.split(" · ")[0]);
      const span5h = lang === "en" ? "5h window" : "5 小时窗";
      const span7d = lang === "en" ? "7d window" : "7 天窗";
      const claudeBlockRows = [...(qLarge.querySelector('.w-quota-client[data-client="claude"]')?.querySelectorAll(".w-quota-row") ?? [])];
      check("large Claude 按来源顺序显示全部 4 个窗口", names(claudeBlockRows).join("|") === [span5h, span7d, "Fable", "Opus 5.5 (1M context)"].join("|"));
      const lowest = Math.max(...claudeBlockRows.map((row) => row.getBoundingClientRect().bottom));
      const largeLogin = qLarge.querySelector('.w-quota-client[data-client="claude"] .w-quota-signed-in');
      check("large Claude 末行不压到登录行", !!largeLogin && lowest <= largeLogin.getBoundingClientRect().top + 0.5);
      check("large 页脚是最旧的时间 3m", qLarge.querySelector(":scope > footer")?.textContent.trim() === (lang === "en" ? "read 3m" : "3m读取"));
      if (configuredClient === "claude") {
        const mediumRows = [...qMedium.querySelectorAll(".w-quota-row")];
        check("medium 带归属句时仍按来源顺序显示全部 4 个窗口", names(mediumRows).join("|") === [span5h, span7d, "Fable", "Opus 5.5 (1M context)"].join("|"));
        const line = qMedium.querySelector(".w-attribution");
        check("medium 末行不被归属短句盖住", !!line && Math.max(...mediumRows.map((row) => row.getBoundingClientRect().bottom)) <= line.getBoundingClientRect().top + 0.5);
        check("medium 页脚是最旧的时间 3m", qMedium.querySelector(":scope > footer")?.textContent.trim() === (lang === "en" ? "read 3m" : "3m读取"));
        check("small 仍显示最紧的 Fable 41% 且页脚 2m", qSmall.querySelector(".w-headline")?.textContent.trim() === "41%" && qSmall.querySelector(":scope > footer")?.textContent.trim() === (lang === "en" ? "read 2m" : "2m读取"));
      }
      check("小组件没有“还有几项”之类的追加行", [qMedium, qLarge].every((card) => !/\+\s?\d/.test(card.textContent)));
    } else if (quotaVariant === "claudeLocalUsageFailedRetained") {
      const largeClaude = qLarge.querySelector('.w-quota-client[data-client="claude"]');
      check("探测失败后 large 保留 Claude 额度窗口", !!largeClaude?.querySelector(".w-quota-row"));
      check("large 页脚显示部分数据不可用", qLarge.querySelector("footer")?.textContent.includes(dict.status.partial));
      if (configuredClient === "claude") {
        check("small 和 medium 保留选定的 Claude 额度窗口", !!qSmall.querySelector(".w-headline") && !!qMedium.querySelector(".w-quota-row"));
      }
      check(
        "small 和 medium 只为选定的失败客户端显示部分数据不可用",
        [qSmall, qMedium].every((card) => (card.querySelector("footer")?.textContent.includes(dict.status.partial) ?? false) === (configuredClient === "claude")),
      );
    } else if (quotaVariant === "claudeLocalContextChanged") {
      // 身份变化后沿用既有失效规则：失效端在 large 上不生成块，因此新登录与归属短句都不出现。
      check("large 只剩 Codex 块", largeClients.map((node) => node.dataset.client).join(",") === "codex");
      check(
        "large 上没有 Claude 的名称、新登录邮箱与归属短句",
        !!qLarge && !qLarge.textContent.includes("Claude") && !qLarge.textContent.includes("n***w@example.test") && !qLarge.querySelector(".w-attribution"),
      );
      if (configuredClient === "claude") {
        check("small 与 medium 选 Claude 时无任何百分比", [qSmall, qMedium].every((card) => !/\d+%/.test(card.textContent)));
        check("small 与 medium 页脚说明登录已变化", [qSmall, qMedium].every((card) => card.textContent.includes(dict.widgets.quotaContextChanged)));
      }
    } else if (quotaVariant === "normal") {
      // 门禁：Codex 非 official，只有 Claude 有数据。缺失端不留占位。
      check("gate 下 large 只显示有数据的 Claude", largeClients.map((node) => node.dataset.client).join(",") === "claude");
      // 只有一个端时不拉满：等分是两端之间的关系，一个端没有对手可分，
      // 拉满只会得到一大片空的底色。整体居中，底色贴着内容。
      const soleBox = largeClients[0]?.getBoundingClientRect();
      const soleBody = qLarge.querySelector(".widget-body")?.getBoundingClientRect();
      check(
        "large 只有一个端时该端不被拉满整张卡",
        !!soleBox && !!soleBody && soleBody.height - soleBox.height > 20,
      );
      if (configuredClient === "codex") {
        check("small 配置到无数据端时不偷换成另一端", !qSmall.querySelector(".w-headline"));
        check("medium 配置到无数据端时不偷换成另一端", !qMedium.querySelector(".w-quota-row"));
      }
    }

    // 版式合同（ux/widget.md「放下全部内容，且居中填满」）。阈值照抄文档，不从版式
    // 代码里取：内容占比 medium 3 行起 ≥85%、large 3 行起 ≥75%；上下留白差 ≤1pt；
    // 行距相等；文字不小于 8.5pt；单行时各行进度条左右对齐；归属句、登录行、页脚不被压住。
    for (const [size, card] of [["medium", qMedium], ["large", qLarge]]) {
      const groups = [...card.querySelectorAll(".w-fit-group")];
      if (!groups.length) continue;
      const box = (node) => node.getBoundingClientRect();
      const body = box(card.querySelector(".widget-body"));
      const lone = size === "large" && groups.length === 1;
      const measured = groups.map((group) => {
        const parts = [...group.querySelectorAll(":scope > header, .w-quota-row, :scope > .w-attribution, :scope > .w-quota-signed-in")];
        const top = Math.min(...parts.map((node) => box(node).top));
        const bottom = Math.max(...parts.map((node) => box(node).bottom));
        const frame = size === "medium" || lone ? body : box(group);
        const rows = [...group.querySelectorAll(".w-quota-row")];
        const gaps = rows.slice(1).map((row, index) => box(row).top - box(rows[index]).bottom);
        const bars = rows.map((row) => box(row.querySelector(".w-track")));
        const headline = group.classList.contains("is-headline");
        const unnamed = rows.every((row) => !row.querySelector("span").textContent.includes("·"));
        // 大号百分比只属于两种情形：medium 的单个窗口，large 单独端块的单个窗口。
        const single = rows.length === 1 && (size === "medium" || lone);
        return {
          formOk: single ? !unnamed || headline : !headline,
          // 大号百分比大于名称上限 12pt，且 medium 与 large 都不超过 52pt。
          headlineOk:
            !headline ||
            rows.every((row) => {
              const px = parseFloat(getComputedStyle(row.querySelector("strong")).fontSize);
              return px > 12 && px <= 52.05;
            }),
          rows: rows.length,
          content: bottom - top,
          fill: (bottom - top) / frame.height,
          offCenter: Math.abs(top - frame.top - (frame.bottom - bottom)),
          gapSpread: gaps.length ? Math.max(...gaps) - Math.min(...gaps) : 0,
          stacked: parts.every((node, index) => index === 0 || box(node).top >= box(parts[index - 1]).bottom - 0.75),
          inside: parts.every((node) => box(node).top >= frame.top - 0.75 && box(node).bottom <= frame.bottom + 0.75),
          barsAligned:
            !group.classList.contains("is-one-line") ||
            (Math.max(...bars.map((bar) => bar.left)) - Math.min(...bars.map((bar) => bar.left)) < 0.6 &&
              Math.max(...bars.map((bar) => bar.right)) - Math.min(...bars.map((bar) => bar.right)) < 0.6),
        };
      });
      const need = size === "medium" ? 0.85 : 0.75;
      check(`${size} 版式：3 行及以上时内容占比达标`, measured.every((item) => item.rows < 3 || item.fill >= need));
      if (size === "large" && measured.every((item) => item.rows >= 3)) {
        check("large 版式：两块内容合计占内容区至少 75%", measured.reduce((sum, item) => sum + item.content, 0) / body.height >= 0.75);
      }
      check(`${size} 版式：内容上下居中`, measured.every((item) => item.offCenter <= 1));
      check(`${size} 版式：各窗口行等距`, measured.every((item) => item.gapSpread <= 0.6));
      check(`${size} 版式：大号百分比只用于单个窗口（medium 与 large 单块）`, measured.every((item) => item.formOk));
      check(`${size} 版式：大号百分比在 12pt 与 52pt 之间`, measured.every((item) => item.headlineOk));
      check(`${size} 版式：标题、行、短句与登录行互不压叠且在框内`, measured.every((item) => item.stacked && item.inside));
      check(`${size} 版式：单行时进度条左右对齐`, measured.every((item) => item.barsAligned));
      const texts = [...card.querySelectorAll(".widget-body *")].filter((node) => [...node.childNodes].some((child) => child.nodeType === 3 && child.textContent.trim()));
      check(`${size} 版式：内容区文字不小于 8.5pt`, texts.every((node) => parseFloat(getComputedStyle(node).fontSize) >= 8.5));
      check(
        `${size} 版式：名称、倒计时、百分比与登录行没有被截断`,
        // 按小数宽度比：不足 1px 的溢出就会出现省略号，取整的 scrollWidth 看不出来。
        [...card.querySelectorAll(".w-quota-row span, .w-quota-row b, .w-quota-row strong, .w-quota-signed-in span")].every((node) => {
          const text = document.createRange();
          text.selectNodeContents(node);
          return text.getBoundingClientRect().width <= box(node).width + 0.05;
        }),
      );
    }

    // large 双块：两个端块的名称、百分比、倒计时字号与条粗相同。
    {
      const styles = [...qLarge.querySelectorAll(".w-fit-group")].map((group) => {
        const row = group.querySelector(".w-quota-row");
        return [
          ...["span", "strong", "b"].map((tag) => parseFloat(getComputedStyle(row.querySelector(tag)).fontSize)),
          row.querySelector(".w-track").getBoundingClientRect().height,
        ];
      });
      if (styles.length === 2) {
        check("large 版式：两个端块字号与条粗一致", styles[0].every((value, index) => Math.abs(value - styles[1][index]) <= 0.05));
      }
      // large 的百分比比同一端 medium 窗口行的百分比稍大（medium 大号百分比除外），且不超过 14。
      const mediumGroup = qMedium.querySelector(".w-fit-group:not(.is-headline)");
      const client = configuredClient;
      const block = qLarge.querySelector(`.w-quota-client[data-client="${client}"]`);
      const size = (node) => parseFloat(getComputedStyle(node.querySelector(".w-quota-row strong")).fontSize);
      // 字号由全部端块一起决定，所以只在每个端块都不超过 3 行的主场景里比较。
      const mainCase = [...qLarge.querySelectorAll(".w-fit-group")].every((group) => group.querySelectorAll(".w-quota-row").length <= 3);
      if (mediumGroup && block && mainCase && !block.classList.contains("is-headline")) {
        check("large 版式：百分比比同场景 medium 稍大", size(block) > size(mediumGroup));
      }
      const rowBlocks = [...qLarge.querySelectorAll(".w-fit-group:not(.is-headline)")];
      if (rowBlocks.length) check("large 版式：窗口行百分比不超过 14pt", rowBlocks.every((group) => size(group) <= 14.05));
    }
    // 颜色：进度条 75% 以下蓝、75% 起紫、90% 起告警色；百分比数字平时是正文色，75% 起
    // 紫、90% 起告警色。数字对它实际压着的底色要读得清：正文字号 4.5:1，大号 3:1。
    {
      const probe = document.createElement("i");
      const colorOf = (node, variable) => {
        node.parentElement.appendChild(probe);
        probe.style.color = `var(${variable})`;
        const value = getComputedStyle(probe).color;
        probe.remove();
        return value;
      };
      // 计算后的颜色可能是 rgb()、rgba() 或 color(srgb …)，借画布换成 8 位通道。
      const paint = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
      const rgba = (value) => {
        paint.clearRect(0, 0, 1, 1);
        paint.fillStyle = value;
        paint.fillRect(0, 0, 1, 1);
        const [r, g, b, a] = paint.getImageData(0, 0, 1, 1).data;
        return { r, g, b, a: a / 255 };
      };
      const backdrop = (node) => {
        const layers = [];
        for (let element = node; element; element = element.parentElement) {
          const color = rgba(getComputedStyle(element).backgroundColor);
          if (color.a > 0) layers.push(color);
          if (color.a >= 1) break;
        }
        return layers.reverse().reduce(
          (under, over) => ({ r: over.r * over.a + under.r * (1 - over.a), g: over.g * over.a + under.g * (1 - over.a), b: over.b * over.a + under.b * (1 - over.a) }),
          { r: 255, g: 255, b: 255 },
        );
      };
      const luminance = ({ r, g, b }) => {
        const channel = (value) => (value / 255 <= 0.03928 ? value / 255 / 12.92 : ((value / 255 + 0.055) / 1.055) ** 2.4);
        return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
      };
      const ratio = (one, other) => {
        const [high, low] = [luminance(one), luminance(other)].sort((x, y) => y - x);
        return (high + 0.05) / (low + 0.05);
      };
      const pairs = [qSmall, qMedium, qLarge].flatMap((card) => {
        const rows = [...card.querySelectorAll(".w-quota-row")].map((row) => [row.querySelector("strong"), row.querySelector(".w-track i")]);
        const headline = card.querySelector(".w-headline.quota-digits");
        return headline ? [...rows, [headline, card.querySelector(".w-track i")]] : rows;
      });
      const wrong = pairs.filter(([digits, bar]) => {
        const percent = parseFloat(digits.textContent);
        const ink = colorOf(digits, percent >= 90 ? "--quota-digit-warn" : percent >= 75 ? "--quota-digit-high" : "--text");
        const fill = colorOf(digits, percent >= 90 ? "--warn" : percent >= 75 ? "--model-b" : "--model-a");
        return getComputedStyle(digits).color !== ink || getComputedStyle(bar).backgroundColor !== fill;
      });
      const faint = pairs.filter(([digits]) => {
        const style = getComputedStyle(digits);
        const px = parseFloat(style.fontSize);
        // WCAG 的大字：24px 起，或加粗时 18.66px 起。
        const need = px >= 24 || (px >= 18.66 && Number(style.fontWeight) >= 700) ? 3 : 4.5;
        return ratio(rgba(style.color), backdrop(digits)) < need;
      });
      if (pairs.length) {
        check("进度条蓝、紫、告警色；百分比数字为正文色、紫、告警色", wrong.length === 0);
        check("百分比数字对比度：正文字号 4.5:1，大号 3:1", faint.length === 0);
      }
    }

    // 套餐只在 large 端块标题上，两端同一规则；放不下时省略套餐，别的什么都不动。
    {
      const planOf = (client) => largeClients.find((node) => node.dataset.client === client)?.querySelector(":scope > header .w-quota-plan");
      const claudeBlockNode = largeClients.find((node) => node.dataset.client === "claude");
      const codexBlockNode = largeClients.find((node) => node.dataset.client === "codex");
      if (claudeBlockNode) {
        const planConfirmed =
          quotaVariant === "claudeLocalConfirmed" ||
          quotaVariant === "claudeLocalUsageFailedRetained" ||
          quotaVariant === "unifiedReal";
        const want = planConfirmed ? "Max 5x" : null;
        const plan = planOf("claude");
        check("large 的 Claude 套餐只在关联已确认且为单个值时出现", want == null ? !plan : plan?.textContent === want);
        if (want != null && codexBlockNode && planOf("codex")) {
          const look = (node) => {
            const style = getComputedStyle(node);
            return [node.tagName, node.className, node.previousElementSibling?.tagName, style.fontSize, style.color, style.fontWeight].join("|");
          };
          // 套餐节点缺失时记一条 FAIL，而不是让整份合同抛异常。
          check("large 的 Claude 套餐与 Codex 同位置同样式", !!plan && look(plan) === look(planOf("codex")));
        }
      }
      if (codexBlockNode) {
        // 舞台参数 codexRows=2 换成 Plus 的样例载荷
        const want = new URLSearchParams(window.location.search).get("codexRows") === "2" ? "plus" : codexPill(quotaVariant);
        check("large 的 Codex 套餐与此前一致", (planOf("codex")?.textContent ?? null) === want);
      }
      check("small 与 medium 不显示任何套餐", [qSmall, qMedium].every((card) => !card.querySelector(".w-quota-plan") && !/Max 5x|Pro 100|\bplus\b/.test(card.textContent)));
      const withPlan = largeClients.filter((node) => node.querySelector(":scope > header .w-quota-plan"));
      if (withPlan.length) {
        const snapshot = () =>
          [...qLarge.querySelectorAll(".w-quota-row, .w-quota-row span, .w-quota-row b, .w-quota-row strong, .w-track, .w-quota-signed-in, .w-quota-client > header, .w-quota-client > header strong, :scope > footer")]
            .map((node) => {
              const box = node.getBoundingClientRect();
              return [box.x, box.y, box.width, box.height].map((value) => value.toFixed(2)).join(",");
            })
            .join(";");
        const before = snapshot();
        const plans = withPlan.map((node) => node.querySelector(":scope > header .w-quota-plan"));
        plans.forEach((plan) => (plan.style.display = "none"));
        const without = snapshot();
        plans.forEach((plan) => (plan.style.display = ""));
        check("套餐不挤压窗口、读数、标题与页脚", before === without);
        check(
          "套餐单行、在标题行与端块内，放不下时以省略号结束",
          plans.every((plan) => {
            const header = plan.closest("header").getBoundingClientRect();
            const block = plan.closest(".w-quota-client").getBoundingClientRect();
            const box = plan.getBoundingClientRect();
            const style = getComputedStyle(plan);
            return (
              box.height <= header.height + 0.5 &&
              box.top >= header.top - 0.5 &&
              box.right <= block.right + 0.5 &&
              style.whiteSpace === "nowrap" &&
              (plan.scrollWidth <= plan.clientWidth + 1 || style.textOverflow === "ellipsis")
            );
          }),
        );
      }
    }

    // 归属说明的存在性。量具只证明没有溢出，证明不了该在的内容在不在——
    // 上一轮正是这样：NO OVERFLOW 全绿，而三个尺寸一个字都没显示。
    // 断言按"看得见的文本"写，title 与辅助名称不算数。
    const visibleAttribution = (node) => {
      const line = node?.querySelector(".w-attribution");
      if (!line) return false;
      const box = line.getBoundingClientRect();
      return line.textContent.trim() === dict.quota.attributionShort && box.width > 0 && box.height > 0;
    };
    const claudeBlock = largeClients.find((node) => node.dataset.client === "claude");
    const codexBlock = largeClients.find((node) => node.dataset.client === "codex");

    // Claude 归属已确认的标本：此时的合同反过来，三个尺寸都不许出现这句。
    const claudeConfirmed =
      quotaVariant === "claudeLocalConfirmed" ||
      quotaVariant === "claudeLocalRawPlan" ||
      quotaVariant === "claudeLocalUsageFailedRetained" ||
      quotaVariant === "unifiedReal";
    const claudeAttributionOk = (node) => (claudeConfirmed ? !node?.querySelector(".w-attribution") : visibleAttribution(node));
    check(
      claudeConfirmed ? "large 的 Claude 端块归属已确认时不带归属说明" : "large 的 Claude 端块带可见的归属说明",
      !claudeBlock || claudeAttributionOk(claudeBlock),
    );
    check("large 的 Codex 端块不带归属说明（它有 accountId）", !codexBlock || !codexBlock.querySelector(".w-attribution"));
    if (configuredClient === "claude" && qSmall?.querySelector(".w-headline")) {
      check(claudeConfirmed ? "small 配置为 Claude 且已确认时不带归属说明" : "small 配置为 Claude 时带可见的归属说明", claudeAttributionOk(qSmall));
      check(claudeConfirmed ? "medium 配置为 Claude 且已确认时不带归属说明" : "medium 配置为 Claude 时带可见的归属说明", claudeAttributionOk(qMedium));
    }
    if (configuredClient === "codex" && qSmall?.querySelector(".w-headline")) {
      check("small 配置为 Codex 时不带归属说明", !qSmall.querySelector(".w-attribution"));
      check("medium 配置为 Codex 时不带归属说明", !qMedium.querySelector(".w-attribution"));
    }
    check(
      "归属说明没有被 ellipsis 截断，也没有溢出所在卡片",
      [...document.querySelectorAll(".w-attribution")].every((node) => {
        const card = node.closest(".widget");
        const box = node.getBoundingClientRect();
        const cardBox = card.getBoundingClientRect();
        return !clipped(node) && box.right <= cardBox.right + 0.5 && box.bottom <= cardBox.bottom + 0.5;
      }),
    );

    // 左色条不是唯一的区分：每块必须仍有端名，颜色不可见时也能读懂。
    check(
      "large 每个端块都有明文端名",
      largeClients.every((node) => !!node.querySelector("header strong")?.textContent.trim()),
    );
    check(
      "额度行标签没有被 ellipsis 截断",
      [...document.querySelectorAll(".w-quota-row span")].every((node) => !clipped(node)),
    );

    report();
  }, 600);
}
