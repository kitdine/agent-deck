// 套餐标在哪里（claude-local-quota ux/menubar.md「套餐的位置」），菜单栏卡片与 large 小组件共用。
// 只看载荷，不管文案与样式。两端同一规则：
//   1. 额度侧有套餐：标题胶囊显示它。
//   2. 额度侧没有套餐，投影至少有一个窗口，身份为 identified 且为当前，与此卡额度的关联已确认，身份侧套餐是单个
//      可显示的值：标题胶囊显示身份侧套餐，身份区域不再重复它。
//   3. 其余情形没有胶囊，身份侧套餐仍在身份区域。
//   4. 没有套餐不画缺失行；只有额度侧自己报了来源冲突或原值不可安全显示时保留提示。

export function identityIsCurrent(identity, now) {
  return (
    identity?.state === "identified" &&
    identity.freshness === "current" &&
    typeof identity.current_until === "number" &&
    now < identity.current_until
  );
}

// 卡片能说「与额度同一账号」的条件，关联项与胶囊共用：没有窗口就没有可以确认的额度。
export function quotaAssociationConfirmed(entry, now) {
  return (
    identityIsCurrent(entry.identity, now) &&
    entry.identity.quota_association === "confirmed" &&
    (entry.windows?.length ?? 0) > 0
  );
}

// 额度侧套餐的情况："plan" 有可显示的套餐；"conflict" 来源冲突；"unsafe" 原值不可安全显示；
// "none" 额度侧没有套餐。缺 plan_display 键的旧快照回退到 plan / plan_reason。
export function quotaSidePlan(entry) {
  const display = entry.plan_display;
  if (display === undefined) return entry.plan ? "plan" : entry.plan_reason === "unsafe_value" ? "unsafe" : "none";
  if (display === null) return "none";
  if (display.state === "conflict") return "conflict";
  if (display.state !== "missing" && display.short_name) return "plan";
  return display.reason === "unsafe_value" ? "unsafe" : "none";
}

// 胶囊放得下的只有一个值：两个安全原值须完整显示，胶囊会截断。
export function isSingleValuePlan(display) {
  return (
    !!display &&
    (display.state === "known" || display.state === "raw_only") &&
    !!display.short_name &&
    !(display.state === "raw_only" && (display.raw?.length ?? 0) > 1)
  );
}

// 规则 2：能放进胶囊时返回身份侧的 plan_display，否则 null。额度侧报了冲突或不可显示的原值时
// 不拿身份侧的套餐顶替它。
export function identityPillPlan(entry, now) {
  if (quotaSidePlan(entry) !== "none") return null;
  if (!quotaAssociationConfirmed(entry, now)) return null;
  const display = entry.identity.plan_display;
  return isSingleValuePlan(display) ? display : null;
}

// 重置凭据的状态文案；字典没有的状态（包括与继承属性同名的）没有文案，不显示也不朗读。
export function creditStatusLabel(labels, status) {
  return Object.hasOwn(labels, status) ? labels[status] : null;
}
