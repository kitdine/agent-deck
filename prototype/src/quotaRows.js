// 固定尺寸小组件里一端显示哪些窗口行。
//
// 只有 Claude 受行数上限约束：它是本主题里窗口数会增长的一端。Codex 的窗口取舍
// 与本主题之前完全相同——全部按来源顺序显示。上限在原型里按中英文严格实测取较紧者：
//   medium            4 行；带归属短句时 3 行（第 4 行会画到短句上面）
//   large，双块        Claude 块 4 行（Codex 块不受限）
//   large，单个端块    Claude 块 11 行
export const CLAUDE_MEDIUM_ROWS = 4;
export const CLAUDE_MEDIUM_ROWS_WITH_ATTRIBUTION = 3;
export const CLAUDE_LARGE_ROWS_PER_BLOCK = 4;
export const CLAUDE_LARGE_ROWS_SINGLE_BLOCK = 11;

// 放得下就保持来源顺序原样；放不下时先留通用窗口（没有额度名），再按已用比例从高到
// 低补按模型窗口。超出的行直接不显示，不加“还有几项”之类的元素。
function fitWindows(windows, capacity) {
  if (windows.length <= capacity) return windows;
  const shared = windows.filter((window) => !window.label);
  const perModel = windows.filter((window) => window.label).sort((a, b) => b.used_percent - a.used_percent);
  return [...shared, ...perModel].slice(0, capacity);
}

export function mediumRows(entry) {
  if (entry.client !== "claude") return entry.windows;
  return fitWindows(entry.windows, entry.attribution_confirmed === false ? CLAUDE_MEDIUM_ROWS_WITH_ATTRIBUTION : CLAUDE_MEDIUM_ROWS);
}

export function largeRows(entry, blockCount) {
  if (entry.client !== "claude") return entry.windows;
  return fitWindows(entry.windows, blockCount > 1 ? CLAUDE_LARGE_ROWS_PER_BLOCK : CLAUDE_LARGE_ROWS_SINGLE_BLOCK);
}
