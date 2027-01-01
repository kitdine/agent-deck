// 固定小数位的写法，与原生和 Go 的 %.Nf 一致：恰好一半时取偶。toFixed 在这时总是进位。
// 二进制下能恰好落在一半的，只有 1 / 2^(N+1) 的奇数倍。
export function fixedHalfEven(value, digits) {
  const halves = value * 2 ** (digits + 1);
  if (!Number.isInteger(halves) || halves % 2 === 0) return value.toFixed(digits);
  const scale = 10 ** digits;
  const floor = Math.floor(value * scale);
  return ((floor % 2 === 0 ? floor : floor + 1) / scale).toFixed(digits);
}

// 额度百分比的唯一写法，菜单栏、小组件与 CLI 标本共用：整数不带小数，否则一位。
export function quotaPercent(value) {
  return `${Math.abs(Math.round(value) - value) < 0.05 ? value.toFixed(0) : fixedHalfEven(value, 1)}%`;
}
