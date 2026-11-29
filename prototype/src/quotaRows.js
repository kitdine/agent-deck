// 固定尺寸小组件放不下全部窗口时留哪些行。
//
// 平时不省略任何窗口：版式先收紧到单行最小尺寸（quotaLayout.js）。只有连单行也
// 放不下、画布本身容纳不了时才用这里的取舍：先留通用窗口（没有额度名），再按已用
// 比例从高到低补按额度命名的窗口。Codex 与 Claude 同一规则。超出的行直接不显示，
// 不加“还有几项”之类的元素。
export function fitWindows(windows, capacity) {
  if (windows.length <= capacity) return windows;
  const shared = windows.filter((window) => !window.label);
  const named = windows.filter((window) => window.label).sort((a, b) => b.used_percent - a.used_percent);
  return [...shared, ...named].slice(0, capacity);
}
