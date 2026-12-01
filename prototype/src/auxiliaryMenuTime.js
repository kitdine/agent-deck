import { formatDate } from './i18n.js';
// Shared specimens use a fixed UTC data day, not the viewer's local timezone.
export function syntheticSnapshotTime(dataDay) {
  const value=new Date(dataDay);
  value.setUTCHours(14,30,0,0);
  return value.toISOString();
}
// 「M月D日 HH:mm」。产品里是本地时间；标本固定用数据日的时钟，截图才不随时区变。
export function formatSnapshotTime(value,lang) {
  return formatDate(new Date(value),lang,{month:'short',day:'numeric',hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
}
