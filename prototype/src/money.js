// 面板金额的唯一写法：完整 $19.58，部分 ≈$19.58，没有 —。不带任何计价名词。
import { formatCost } from "./i18n.js";

export const MONEY_SCENARIOS = ["normal", "complete", "partial", "split", "none"];

const STATUS = {
  // 默认标本：Codex 和 Antigravity 有未计价的模型标识，Claude 全部计价。
  normal: { all: "partial", codex: "partial", claude: "exact", antigravity: "partial", models: { "gpt-5.5": "exact" } },
  complete: {},
  partial: { all: "partial", codex: "partial", claude: "partial", antigravity: "partial" },
  // 一端完全没有金额：合计只含另一端。
  split: { all: "partial", codex: "none", claude: "partial", antigravity: "none" },
  none: { all: "none", codex: "none", claude: "none", antigravity: "none" },
};

export function moneyStatus(scenario, client) {
  return STATUS[scenario]?.[client] ?? "exact";
}

export function modelMoneyStatus(scenario, model) {
  return STATUS[scenario]?.models?.[model.model] ?? moneyStatus(scenario, model.client);
}

// 一端没有金额时，合计只是另一端；同屏的峰值、档位、归因跟着同一个总额缩放。
export function moneyFactor(scenario, client, claudeCost, allCost) {
  return scenario === "split" && client === "all" && allCost > 0 ? claudeCost / allCost : 1;
}

export function moneyText(value, status, lang, options) {
  if (status === "none" || value == null) return "—";
  return `${status === "partial" ? "≈" : ""}${formatCost(value, lang, options)}`;
}
