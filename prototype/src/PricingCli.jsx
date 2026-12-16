import { PRICING_CLI_FRESHNESS, PRICING_CLI_MAPPING, PRICING_CLI_REPORT, PRICING_CLI_REPORT_LOWER_BOUND, PRICING_CLI_REPORT_LOWER_BOUND_JSON, jsonCommandArgs } from "./pricingCli.js";

// codex-auto-review-pricing 的「计价」页签。独立成组件，Cli.jsx 只多一个导入、一个页签按钮和一个分支，
// 与其他专题在 Cli.jsx 中的改动互不相邻。每个标本先列文本，再列生成它的 JSON。
export function PricingCli({ lang }) {
  return <>
    <p className="cli-note">{lang === "zh" ? "codex-auto-review-pricing 候选字符标本。上半为 F-PRICING-1（时钟 2026-08-18T12:00Z，合成标签 acme-route-alias 只存在于夹具身份表；生产条目 codex-auto-review 没有已证实区间）；下半为 F-PRICING-2（时钟 2027-01-07T12:00Z）的价目表时效。文本都由下方的 JSON 生成。合成数据，时区固定 UTC，不证明任何运行时行为。" : "codex-auto-review-pricing candidate character specimens. The upper half is F-PRICING-1 (clock 2026-08-18T12:00Z; the synthetic label acme-route-alias exists only in the fixture identity table; the production entry codex-auto-review has no confirmed interval). The lower half is F-PRICING-2 (clock 2027-01-07T12:00Z) price catalog age. Each text is generated from the JSON below it. Synthetic data, fixed to UTC; no runtime behavior is proven."}</p>
    {PRICING_CLI_MAPPING.map((item) => (
      <div className="terminal" key={item.id} data-cli-pricing={item.id}>
        <div className="terminal-bar"><i /><i /><i /><span>{item.title}</span></div>
        <pre tabIndex={0}><code><b>$ {item.command}</b>{"\n"}{item.text}{"\n\n"}<b>$ agentdeck --format json {jsonCommandArgs(item.command)}</b>{" (excerpt)\n"}{item.json}</code></pre>
      </div>
    ))}
    {PRICING_CLI_FRESHNESS.map((item) => (
      <div className="terminal" key={item.id} data-cli-price-freshness={item.id}>
        <div className="terminal-bar"><i /><i /><i /><span>{item.title}</span></div>
        <pre tabIndex={0}><code><b>{item.unitSample ? "# renderer unit sample · basis_at=null · not command output" : "$ agentdeck price status"}</b>{"\n"}{item.text}{"\n\n"}<b>{item.unitSample ? "# the same unit sample as JSON" : "$ agentdeck --format json price status"}</b>{" (data.freshness)\n"}{item.json}</code></pre>
      </div>
    ))}
    <div className="terminal" data-cli-price-report>
      <div className="terminal-bar"><i /><i /><i /><span>{lang === "zh" ? "费用报告 · 过期提示" : "Cost report · stale notice"}</span></div>
      <pre tabIndex={0}><code><b>$ {PRICING_CLI_REPORT.command}</b>{"\n"}{PRICING_CLI_REPORT.text}{"\n\n"}{PRICING_CLI_REPORT.json}{"\n\n"}<b>{lang === "zh" ? "# 依据只是下限时的同一行" : "# The same line when the basis is only a lower bound"}</b>{"\n"}{PRICING_CLI_REPORT_LOWER_BOUND}{"\n\n"}{PRICING_CLI_REPORT_LOWER_BOUND_JSON}</code></pre>
    </div>
  </>;
}
