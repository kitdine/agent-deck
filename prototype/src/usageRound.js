// Synthetic App observations. The sequence is local to the stage, not a wire field.
const completed = { usage: "completed", coverage: "complete", count: 3 };
export const samples = {
  complete: completed,
  one: { ...completed, count: 1 },
  large: { ...completed, count: 1234567890 },
  partial: { ...completed, coverage: "partial" },
  sessionFailed: { ...completed, sessionFailed: true },
  bothIssues: { ...completed, coverage: "partial", sessionFailed: true },
  zero: { ...completed, count: 0 },
  missing: { ...completed, count: undefined },
  invalid: { ...completed, count: -1 },
  unknown: { ...completed, coverage: "unknown" },
  unlinked: { ...completed, linked: false },
  usageFailed: { ...completed, usage: "failed" },
  cancelled: { ...completed, usage: "cancelled" },
  sessionOnly: { usage: "absent" },
  restored: { usage: "restored" },
  running: { usage: "running" },
};

export function noticeFor(sample) {
  if (sample?.usage !== "completed" || sample.linked === false ||
      !["complete", "partial"].includes(sample.coverage) ||
      !Number.isSafeInteger(sample.count) || sample.count <= 0) return null;
  return { count: sample.count, partial: sample.coverage === "partial" };
}

export function observe(current, event) {
  if (event.type === "cli" || event.round < current.round) return current;
  if (event.round === current.round && !["running", "restored"].includes(current.key)) return current;
  return { round: event.round, key: event.type === "start" ? "running" : event.key };
}
