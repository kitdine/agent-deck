import { useReducer } from "react";
import { Info } from "@phosphor-icons/react";
import { samples, noticeFor, observe } from "./usageRound.js";
import "./usageRound.css";

const labels = {
  complete: ["合计 3 条", "3 records"], one: ["单条", "One record"], large: ["大数", "Large count"],
  partial: ["部分来源未读", "Some sources unread"], sessionFailed: ["会话失败", "Session failed"],
  bothIssues: ["部分未读且会话失败", "Partial and session failed"],
  zero: ["零条", "Zero"], missing: ["缺少计数", "Missing count"], invalid: ["无效计数", "Invalid count"],
  unknown: ["范围未知", "Unknown coverage"], unlinked: ["无法关联", "Unlinked result"],
  usageFailed: ["用量失败", "Usage failed"], cancelled: ["已取消", "Cancelled"],
  sessionOnly: ["仅会话", "Session only"], restored: ["启动恢复", "Restored at launch"],
  running: ["扫描中", "Scanning"],
};

export function useUsageRound(params) {
  const key = params.get("usageRound");
  const enabled = Object.hasOwn(samples, key) &&
    !["serving", "scan", "case", "surface", "agy"].some((name) => params.has(name));
  const [state, send] = useReducer(observe, { round: 1, key });
  if (!enabled) return null;
  const sample = samples[state.key];
  const phase = sample.sessionFailed || sample.usage === "failed" ? "failed"
    : state.key === "restored" ? "disk" : state.key === "running" ? "rebuilding" : "memory";
  const start = () => send({ type: "start", round: state.round + 1 });
  const finish = (key) => send({ type: "end", round: state.round + Number(!["running", "restored"].includes(state.key)), key });
  return { ...state, phase, start, finish, send, notice: noticeFor(sample) };
}

export function UsageRoundControls({ model, lang }) {
  const zh = lang === "zh";
  const { key, round, start, finish, send } = model;
  return <section className="scan-stage-controls" data-usage-stage={round}>
    <label>{zh ? "合成用量轮次" : "Synthetic usage round"} {round}
      <select value={key} onChange={(e) => finish(e.target.value)}>
        {Object.entries(labels).map(([id, text]) => <option key={id} value={id}>{text[zh ? 0 : 1]}</option>)}
      </select>
    </label>
    <button data-round-start onClick={start}>{zh ? "另一客户端触发更新" : "Another client starts an update"}</button>
    <button data-round-finish onClick={() => finish("complete")}>{zh ? "返回合计 3 条" : "Return 3 records"}</button>
    <button data-round-late onClick={() => send({ type: "end", round: round - 1, key: "one" })}>{zh ? "上轮迟到" : "Late result"}</button>
    <button data-round-cli onClick={() => send({ type: "cli", round: round + 1, key: "one" })}>{zh ? "仅 CLI 收到" : "CLI only"}</button>
  </section>;
}

export function UsageRoundNotice({ notice, lang }) {
  if (!notice) return null;
  const zh = lang === "zh";
  const n = notice.count.toLocaleString(zh ? "zh-CN" : "en-US");
  return <div className="usage-round-note" data-usage-notice>
    <Info size={16} weight="bold" aria-hidden="true" />
    <div>
      <div className="usage-round-scope">{zh ? "本轮用量扫描 · 所有客户端合计" : "This usage scan · All clients combined"}</div>
      <strong>{zh ? `跳过了 ${n} 条格式损坏的记录` : `Skipped ${n} malformed ${notice.count === 1 ? "record" : "records"}`}</strong>
      {notice.partial && <div className="usage-round-detail">{zh
        ? "部分来源未能读取，仅统计本轮已返回的记录。"
        : "Some sources couldn’t be read. Only reported counts are included."}</div>}
    </div>
  </div>;
}
