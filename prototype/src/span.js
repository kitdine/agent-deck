// 面板里的时距与时长只有一种写法：6d17h、3h16m、12m。倒计时、到期与会话时长共用。
export function spanText(minutes) {
  const whole = Math.max(0, Math.floor(minutes));
  if (whole < 60) return `${whole}m`;
  const hours = Math.floor(whole / 60);
  if (hours < 24) return whole % 60 ? `${hours}h${whole % 60}m` : `${hours}h`;
  const days = Math.floor(hours / 24);
  return hours % 24 ? `${days}d${hours % 24}h` : `${days}d`;
}
