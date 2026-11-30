// 额度百分比的唯一写法，菜单栏、小组件与 CLI 标本共用，与原生和 Go 的 %.1f 一致：整数不带小数，
// 否则一位；恰好一半（二进制下只有 .25 与 .75）时取偶。
export function quotaPercent(value) {
  if (Math.abs(Math.round(value) - value) < 0.05) return `${value.toFixed(0)}%`;
  if (Number.isInteger(value * 4) && (value * 4) % 2 !== 0) {
    const tenths = Math.floor(value * 10);
    return `${((tenths % 2 === 0 ? tenths : tenths + 1) / 10).toFixed(1)}%`;
  }
  return `${value.toFixed(1)}%`;
}
