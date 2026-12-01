// 会话页的项目归拢与「按项目」聚合。只产出标签，不带路径。
// 以 @ 开头的是归拢出来的组，其余就是项目名。
const GROUPS = {
  "@chatgpt": { zh: "ChatGPT Work", en: "ChatGPT Work" },
  "@codex-background": { zh: "Codex 后台", en: "Codex background" },
  "@claude-background": { zh: "Claude 后台", en: "Claude background" },
  "@temporary": { zh: "临时目录", en: "Temporary folder" },
  "@home": { zh: "主目录", en: "Home folder" },
  "@chat-codex": { zh: "Codex 对话", en: "Codex chat" },
  "@chat-claude": { zh: "Claude 对话", en: "Claude chats" },
};

// 没有项目的会话归「<客户端> 对话」，所以每个会话都有一个组。
export const projectKey = (item) => item.project ?? `@chat-${item.client}`;
export const projectLabel = (key, lang) => GROUPS[key]?.[lang] ?? key;

const PROJECT_LIMIT = 12;

// 时长降序，最多 12 项，其余只给数量。
export function projectRows(sessions) {
  const rows = new Map();
  for (const item of sessions) {
    const key = projectKey(item);
    const row = rows.get(key) ?? { key, sessions: 0, minutes: 0, missing: 0 };
    row.sessions += 1;
    if (item.minutes === null) row.missing += 1;
    else row.minutes += item.minutes;
    rows.set(key, row);
  }
  const sorted = [...rows.values()].sort((a, b) => b.minutes - a.minutes || b.sessions - a.sessions || (a.key < b.key ? -1 : 1));
  return { projects: sorted.slice(0, PROJECT_LIMIT), more: Math.max(0, sorted.length - PROJECT_LIMIT), total: sorted.length };
}
