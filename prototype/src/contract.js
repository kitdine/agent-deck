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
import { largeRows, mediumRows } from "./quotaRows.js";
import { quota } from "./data.js";

// 这三个数是从 ux/widget.md:133-135 抄下来的，故意不从 Widgets.jsx import：
// 共用一个常量的话，把常量改错会同时挪动渲染和期望，断言就永远为真。断言要能失败，
// 期望值就必须独立于被测代码。
const SMALL_BUCKETS = 7;
const MEDIUM_BUCKETS = 20;
const LARGE_BUCKETS = 90;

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
            "无窗口时文本不折叠成一行：头行、归属句与重置次数",
            text.slice(text.indexOf("Claude, ")) === "Claude, plan not reported\n  account attribution cannot be confirmed\n  reset allowance: not reported",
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
          "文件账号已切换：文本只有 Claude 头行、归属句与重置次数",
          text.slice(text.indexOf("Claude, ")) === "Claude, plan not reported\n  account attribution cannot be confirmed\n  reset allowance: not reported",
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
      if (params.get("quota") === "claudeLocalContextChanged") {
        // 原生门控：无窗口的失效卡不出现额度级套餐行与官方重置次数行，其余照旧。
        const claude = document.querySelector('.quota-client[data-client="claude"]');
        const words = lang === "en"
          ? { discarded: "Discarded", resets: "Official resets", planReason: "not reported by quota source", plan: "Sign-in plan: Max 5x", assoc: "Not confirmed as the account behind this quota" }
          : { discarded: "已失效", resets: "官方重置次数", planReason: "额度来源不提供套餐", plan: "登录套餐: Max 5x", assoc: "与此卡额度的账号关联未确认" };
        const missing = [...(claude?.querySelectorAll(".quota-missing") ?? [])];
        check("L3 的缺失行只有已失效这一行", missing.length === 1 && missing[0].querySelector("b")?.textContent === words.discarded);
        check("L3 不出现官方重置次数行", !!claude && !claude.textContent.includes(words.resets) && !claude.querySelector(".quota-allowance"));
        check("L3 不出现额度级套餐行", !!claude && !claude.textContent.includes(words.planReason) && !claude.querySelector(".quota-plan"));
        check("L3 保留归属句且没有本地观察到重置与窗口行", !!claude?.querySelector(".quota-attribution") && !claude.querySelector(".quota-observed, .data-row"));
        check(
          "L3 身份区域仍显示新登录、登录套餐与未确认的行 d",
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
          "行 d 仍是同一账号",
          claude?.querySelector(".quota-identity-assoc")?.textContent === (lang === "en" ? "Same account as this quota" : "与此卡额度为同一账号"),
        );
        check("来源行仍指向本地缓存", (claude?.querySelector(".card-head small")?.textContent ?? "").startsWith(lang === "en" ? "claude local cache · " : "claude 本地缓存 · "));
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
        check("medium 显示 Claude 全部 3 个窗口", qMedium.querySelectorAll(".w-quota-row").length === 3);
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
      // 取舍规则本身用合成窗口检查：Codex 原样返回，只有 Claude 受上限约束。
      const synthetic = (client, count, confirmed = false) => ({
        client,
        attribution_confirmed: confirmed,
        windows: Array.from({ length: count }, (_, i) => ({ key: `s${i}`, label: i < 2 ? null : `M${i}`, used_percent: i })),
      });
      const codexNine = synthetic("codex", 9);
      check(
        "Codex 任意多个窗口在 medium 与 large 都原样保留",
        mediumRows(codexNine) === codexNine.windows && largeRows(codexNine, 2) === codexNine.windows && largeRows(codexNine, 1) === codexNine.windows,
      );
      const keys = (rows) => rows.map((row) => row.key).join(",");
      check("Claude medium 带归属句 3 行，否则 4 行", mediumRows(synthetic("claude", 9)).length === 3 && mediumRows(synthetic("claude", 9, true)).length === 4);
      check("large 双块时 Claude 块 4 行", largeRows(synthetic("claude", 5), 2).length === 4);
      check("Claude large 单个端块 11 行", largeRows(synthetic("claude", 12), 1).length === 11);
      check("超出时先留两个通用窗口，再按已用比例从高到低", keys(largeRows(synthetic("claude", 5), 2)) === "s0,s1,s4,s3");
      check("放得下时保持来源顺序", keys(largeRows(synthetic("claude", 4), 2)) === "s0,s1,s2,s3");
      // 容量：medium 带归属短句时 3 行——两个通用窗口加已用最高的按模型窗口；large 的
      // Claude 块放得下全部 4 行。超出的行直接不显示，没有“还有几项”。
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
        check("medium 只保留两个通用窗口与已用最高的 Fable", names(mediumRows).join("|") === [span5h, span7d, "Fable"].join("|"));
        const line = qMedium.querySelector(".w-attribution");
        check("medium 末行不被归属短句盖住", !!line && Math.max(...mediumRows.map((row) => row.getBoundingClientRect().bottom)) <= line.getBoundingClientRect().top + 0.5);
        check("medium 页脚是最旧的时间 3m", qMedium.querySelector(":scope > footer")?.textContent.trim() === (lang === "en" ? "read 3m" : "3m读取"));
        check("small 仍显示最紧的 Fable 41% 且页脚 2m", qSmall.querySelector(".w-headline")?.textContent.trim() === "41%" && qSmall.querySelector(":scope > footer")?.textContent.trim() === (lang === "en" ? "read 2m" : "2m读取"));
      }
      check("小组件没有“还有几项”之类的追加行", [qMedium, qLarge].every((card) => !/\+\s?\d/.test(card.textContent)));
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
    const claudeConfirmed = quotaVariant === "claudeLocalConfirmed" || quotaVariant === "claudeLocalRawPlan";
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
