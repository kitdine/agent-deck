// 会话页条件标本的合成会话。标题与项目全部虚构。
export const AUX_SCOPES = ["work", "auxiliary", "all"];

const item = (index, client, project, title, model, minutes, kind = "work") => ({
  id: `case-${index}`, client, project, title, model, minutes, kind, days: 0, ago: 3 + index * 17,
  reason: kind === "auxiliary" ? "maintenance_origin" : "default_work",
});

const NAMES = ["agent-deck", "ai-tools", "teslector", "headroom", "codegraph", "@chatgpt", "acme-internal-gateway-eu-west-production", "billing-jobs", "docs-site", "@temporary", "@home", "@chat", "infra-live", "notebook", "ranker"];
const projects = (count) =>
  NAMES.slice(0, count).flatMap((name, index) => {
    const client = index % 3 === 1 ? "claude" : "codex";
    const project = name === "@chat" ? null : name;
    const model = client === "claude" ? "claude-opus-5-5" : "gpt-6.2-sol";
    const rows = index < 2 ? 2 : 1;
    return Array.from({ length: rows }, (_, n) => item(index * 2 + n, client, project, n === 0 && index < 4 ? ["计价改用 models.dev", "菜单栏逐页确认", "新增规则组", "整理发布说明"][index] : "", model, 190 - index * 12 - n * 30));
  });

const LONG = "把菜单栏的构成与归因两页重新分工，并补齐所有条件下的空、缺价、超长名称与窄宽度展示，然后出图逐页确认";
const CASES = {
  projects1: () => projects(1),
  projects6: () => projects(6),
  projects9: () => projects(9),
  projects15: () => projects(15),
  titles: () => [
    item(0, "codex", "agent-deck", "计价改用 models.dev", "gpt-6.2-sol", 106),
    item(1, "claude", "agent-deck", "", "claude-opus-5-5", 45),
    item(2, "claude", "acme-internal-gateway-eu-west-production", LONG, "claude-opus-5-5-long-context-preview", 62),
    item(3, "codex", "acme-internal-gateway-eu-west-production", "", "gpt-6.2-sol", 22),
    item(4, "codex", "@chatgpt", "整理购物清单", "gpt-6-luna", 8),
    item(5, "claude", null, "", "claude-opus-5-5", 14),
  ],
  // 详情：带标题、人工修正过、超长标题且没有时长、没有标题
  details: () => [
    { ...item(0, "claude", "ai-tools", "计价改用 models.dev", "claude-opus-5-5", 106), id: "4f2c9a1e-7b3d-4c58-9e20-d6a15f80b7c3" },
    { ...item(1, "codex", "agent-deck", "菜单栏逐页确认", "gpt-6.2-sol", 45), id: "0a7e61d4-2f9b-4e13-8c75-b3d94ae2f601", automatic: "auxiliary", override: true, revision: 2, reason: "maintenance_origin" },
    { ...item(2, "claude", "acme-internal-gateway-eu-west-production", LONG, "claude-opus-5-5-long-context-preview", null), id: "c81d5b27-90ef-4a36-b1f4-27e8d03c6a95" },
    { ...item(3, "codex", "teslector", "", "gpt-6.2-sol", 108), id: "e93f0c48-16ab-4d72-a5c9-81b6f27d4e30" },
    { ...item(4, "claude", "claude-mem", "", "claude-haiku-5-5", 8, "auxiliary"), id: "7d20e5f9-b84c-4617-93da-0c5e1fa8362b" },
  ],
  auxKinds: () => [
    item(0, "claude", "claude-mem", "", "claude-haiku-5-5", 4, "auxiliary"),
    item(1, "codex", "@codex-background", "", null, null, "auxiliary"),
    item(2, "claude", "@claude-background", "", null, null, "auxiliary"),
    item(3, "codex", "agent-deck", "", "codex-auto-review", 2, "auxiliary"),
    item(4, "claude", "claude-mem", "", "claude-haiku-5-5", 6, "auxiliary"),
    item(5, "codex", "agent-deck", "计价改用 models.dev", "gpt-6.2-sol", 106),
    item(6, "claude", "ai-tools", "新增规则组", "claude-opus-5-5", 45),
  ],
  durations: () => [
    item(0, "codex", "agent-deck", "计价改用 models.dev", "gpt-6.2-sol", 106),
    item(1, "claude", "agent-deck", "菜单栏逐页确认", "claude-opus-5-5", null),
    item(2, "claude", null, "", "claude-opus-5-5", null),
    item(3, "codex", "headroom", "", "gpt-6.2-sol", 62),
  ],
  durationsNone: () => [
    item(0, "codex", "agent-deck", "计价改用 models.dev", "gpt-6.2-sol", null),
    item(1, "claude", null, "", "claude-opus-5-5", null),
  ],
};

export const SESSION_CASES = Object.keys(CASES);
export const sessionCase = (id) => CASES[id]?.() ?? null;
