import { useEffect, useId, useRef, useState } from "react";
import { CaretDown, CaretLeft, CaretRight, MagnifyingGlass, X } from "@phosphor-icons/react";
import { catalogs } from "./i18n.js";
import { pickerClients, projectProviderSwitchPicker, providerSwitchTargetID } from "./providerSwitchPicker.js";
import "./providerSwitchPicker.css";

// Keep new copy local until the picker is wired into the shared catalog.
const pickerCopy = {
  en: {
    title: "Switch provider", back: "Usage", client: "Client", current: "Current provider", lastRead: "Last read",
    search: "Search providers or credentials", clear: "Clear search", filters: "Availability", available: "Available",
    unavailable: "Unavailable", hidden: (count) => `${count} unavailable`, targets: (count) => `${count} targets`,
    inspect: (provider) => `View targets for ${provider}`, noRoute: "Provider unavailable", noOptions: "No available switches",
    noMatch: "No matching providers", locked: "No available results. Choose All to see why.", selected: "Selected",
    direct: "direct", wrapper: "wrapper", confirm: "Confirm switch", close: "Close", requested: "Requested target",
    busy: "Switching…", succeeded: (client, provider) => `Switched ${client} to ${provider}`,
    failed: "Switch failed", unknown: "The switch result could not be confirmed",
    failedDetail: "The switch did not complete. AgentDeck state is unchanged as far as the helper reported.",
    unknownDetail: "The helper did not return a confirmed result.", missingCredential: "No credential available",
    credentialMismatch: "Credential is not bound to this client",
  },
  zh: {
    title: "切换 Provider", back: "用量", client: "客户端", current: "当前使用", lastRead: "上次读取",
    search: "搜索 Provider 或凭据", clear: "清空搜索", filters: "筛选可用性", available: "可用",
    unavailable: "不可用", hidden: (count) => `${count} 项不可用`, targets: (count) => `${count} 个目标`,
    inspect: (provider) => `查看 ${provider} 的目标`, noRoute: "Provider 不可用", noOptions: "没有可用的切换目标",
    noMatch: "没有匹配的 Provider", locked: "没有可用结果，切换到「全部」查看原因", selected: "已选",
    direct: "直连", wrapper: "包装器", confirm: "确认切换", close: "关闭", requested: "本次目标",
    busy: "正在切换…", succeeded: (client, provider) => `已将 ${client} 切换到 ${provider}`,
    failed: "切换失败", unknown: "无法确认切换结果",
    failedDetail: "切换未完成。就助手所报告的范围而言，AgentDeck 状态没有改变。",
    unknownDetail: "未收到能确认这次切换的响应。", missingCredential: "缺少凭据", credentialMismatch: "凭据未绑定此客户端",
  },
};

export function ProviderSwitchPicker(props) {
  return <Picker key={props.client} {...props} />;
}

function Picker({
  lang, client, routes, options, pending, operation, schema, lastRead, refreshFailure,
  onChangeClient, onBack, onSelect, onConfirm, onCancel, onRetry, onDismiss,
}) {
  const dict = catalogs[lang];
  const copy = pickerCopy[lang];
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("available");
  const [expanded, setExpanded] = useState(null);
  const search = useRef(null);
  const list = useRef(null);
  const close = useRef(null);
  const searchID = useId();
  const panelID = useId();
  const model = projectProviderSwitchPicker({ client, routes, options, query, filter, pending, operation, schema, lastRead });
  const { currentRoute, confirmingTarget, allowsBrowsing, allowsChoosing, hasRetryableResult } = model;
  const active = model.operation;
  const selectedID = confirmingTarget ? providerSwitchTargetID(confirmingTarget) : null;

  useEffect(() => {
    if (hasRetryableResult) close.current?.focus();
    else if (allowsBrowsing) search.current?.focus();
  }, [hasRetryableResult, allowsBrowsing]);

  const mode = (target) => target.viaWrapper ? copy.wrapper : copy.direct;
  const details = (target) => [dict.clients[target.client], mode(target), target.credential].filter(Boolean).join(" · ");
  const reason = (code) => {
    if (code === "credential_missing") return copy.missingCredential;
    if (code === "credential_client_mismatch") return copy.credentialMismatch;
    return dict.reasons[code] ?? (code ? `${copy.unavailable} · ${code}` : copy.unavailable);
  };

  function resetList() {
    setExpanded(null);
    if (list.current) list.current.scrollTop = 0;
  }

  function changeClient(next) {
    if (next !== client) {
      if (confirmingTarget) onCancel();
      onChangeClient(next);
    } else search.current?.focus();
  }

  function cancel() {
    onCancel();
    search.current?.focus();
  }

  function confirm() {
    if (allowsChoosing && confirmingTarget) onConfirm(confirmingTarget);
  }

  function retry() {
    if (hasRetryableResult && !schema) onRetry(active.target);
  }

  function onKeyDown(event) {
    if (event.defaultPrevented || event.nativeEvent.isComposing || event.keyCode === 229) return;
    const { key, target } = event;
    const consume = () => {
      event.preventDefault();
      event.stopPropagation();
    };
    if (key === "Escape") {
      consume();
      if (hasRetryableResult) onDismiss();
      else if (confirmingTarget) cancel();
      else if (allowsBrowsing) onBack();
      return;
    }
    if (allowsBrowsing && target.closest("[data-picker-client]")) {
      if (key === "ArrowLeft" || key === "ArrowRight") {
        consume();
        changeClient(key === "ArrowLeft" ? "codex" : "claude");
      }
      return;
    }
    if (target.closest(".psp-actions") && key === "Enter") {
      consume();
      if (schema && hasRetryableResult) onDismiss();
      else if (hasRetryableResult) retry();
      else confirm();
      return;
    }
    if (!allowsBrowsing) return;
    if (target === search.current && (key === "ArrowDown" || key === "Enter")) {
      consume();
      const first = list.current?.querySelector("[data-picker-row]:not(:disabled)");
      first?.focus();
      if (key === "Enter") first?.click();
    } else if (target.matches("[data-picker-row]") && (key === "ArrowUp" || key === "ArrowDown")) {
      consume();
      const rows = Array.from(list.current.querySelectorAll("[data-picker-row]:not(:disabled)"));
      const next = rows.indexOf(target) + (key === "ArrowUp" ? -1 : 1);
      (next < 0 ? search.current : rows[next])?.focus();
    }
  }

  function optionRow(option, nested = false) {
    const id = providerSwitchTargetID(option);
    const label = nested ? option.credential || mode(option) : option.provider;
    const metadata = [nested ? null : option.credential, nested && !option.credential ? null : mode(option),
      option.ready ? null : reason(option.reasonCode)].filter(Boolean).join(" · ");
    const fullLabel = [nested ? option.provider : null, label, metadata].filter(Boolean).join(" · ");
    const selected = selectedID === id;
    const contents = <>
      <span className="psp-row-copy"><b>{label}</b>{metadata && <small>{metadata}</small>}</span>
      {selected && <span className="psp-selected-label">{copy.selected}</span>}
    </>;
    const className = `psp-row${nested ? " psp-nested" : ""}${selected ? " psp-selected" : ""}`;
    if (!option.ready) return <div className={`${className} psp-unavailable`} key={id} title={fullLabel}>{contents}</div>;
    return <button type="button" className={className} key={id} data-picker-row="option" aria-label={fullLabel}
      title={fullLabel} aria-pressed={selected} disabled={!allowsChoosing} onClick={() => onSelect(option)}>{contents}</button>;
  }

  function groupRow(group) {
    const { provider, directOption, disclosedOptions, readyOptions } = group;
    const open = expanded === provider;
    const selected = group.options.some((option) => selectedID === providerSwitchTargetID(option));
    const summary = readyOptions.length ? copy.targets(readyOptions.length) : reason(group.options.find((option) => option.reasonCode)?.reasonCode);
    const label = directOption ? copy.inspect(provider) : `${provider} · ${summary}`;
    const Chevron = open ? CaretDown : CaretRight;
    return <div className="psp-group" key={provider}>
      <div className="psp-group-head">
        {directOption && optionRow(directOption)}
        {disclosedOptions.length ? <button type="button" data-picker-row="disclosure"
          className={`${directOption ? "psp-disclose" : "psp-row"}${selected && !directOption ? " psp-selected" : ""}`}
          aria-expanded={open} aria-label={label} title={label} disabled={!allowsBrowsing}
          onClick={() => setExpanded(open ? null : provider)}>
          {!directOption && <span className="psp-row-copy"><b>{provider}</b><small>{summary}</small></span>}
          {selected && !directOption && <span className="psp-selected-label">{copy.selected}</span>}
          <Chevron size={12} aria-hidden="true" />
        </button> : !directOption && optionRow(group.options[0])}
      </div>
      {open && disclosedOptions.map((option) => optionRow(option, true))}
    </div>;
  }

  function operationTitle() {
    switch (active.kind) {
      case "inFlight": return copy.busy;
      case "succeeded": return copy.succeeded(dict.clients[active.target.client], active.target.provider);
      case "failed": return [copy.failed, active.code].filter(Boolean).join(" · ");
      case "indeterminate": return copy.unknown;
      default: return null;
    }
  }

  const currentProvider = currentRoute?.provider ?? copy.noRoute;
  const operationDetail = active.detail ?? {
    failed: copy.failedDetail,
    indeterminate: copy.unknownDetail,
  }[active.kind];
  const unavailable = model.unavailable.length;
  const empty = model.available.length === 0 && (filter === "available" || !unavailable);
  return <section className="provider-switch-picker" aria-label={copy.title} onKeyDown={onKeyDown}>
    <header className="psp-header">
      <button type="button" className="psp-back" disabled={!allowsBrowsing} onClick={onBack}><CaretLeft size={12} aria-hidden="true" />{copy.back}</button>
      <h2>{copy.title}</h2>
    </header>
    <div className="psp-clients" role="tablist" aria-label={copy.client}>
      {pickerClients.map((value) => <button type="button" key={value} id={`${panelID}-${value}`} data-picker-client
        role="tab" aria-controls={panelID} aria-selected={value === client} tabIndex={value === client ? 0 : -1}
        disabled={!allowsBrowsing} onClick={() => changeClient(value)}>{dict.clients[value]}</button>)}
    </div>
    <div role="tabpanel" id={panelID} aria-labelledby={`${panelID}-${client}`}>
      <div className="psp-current" data-picker-current>
        <span>{model.showsLastRead ? copy.lastRead : copy.current}</span>
        <b title={currentProvider}>{currentProvider}</b>
        {currentRoute && <span>{mode(currentRoute)}</span>}
      </div>
      {schema && <p className="psp-notice" role="status">{dict.status.schemaSignalSwitchUnavailable}</p>}
      <div className="psp-search">
        <MagnifyingGlass size={15} aria-hidden="true" />
        <label className="psp-visually-hidden" htmlFor={searchID}>{copy.search}</label>
        <input id={searchID} ref={search} type="search" placeholder={copy.search} value={query} autoComplete="off"
          disabled={!allowsBrowsing} onChange={(event) => { setQuery(event.target.value); resetList(); }} />
        {query && <button type="button" aria-label={copy.clear} disabled={!allowsBrowsing} onClick={() => {
          setQuery("");
          resetList();
          search.current?.focus();
        }}><X size={14} aria-hidden="true" /></button>}
      </div>
      <div className="psp-filters" role="group" aria-label={copy.filters}>
        {[["available", copy.available, model.available.length], ["all", dict.clients.all, model.allCount]].map(([value, label, count]) =>
          <button type="button" key={value} aria-pressed={value === filter} disabled={!allowsBrowsing}
            onClick={() => { if (value !== filter) { setFilter(value); resetList(); } }}>{label} {count}</button>)}
        {filter === "available" && unavailable > 0 && <span>{copy.hidden(unavailable)}</span>}
      </div>
      <div className="psp-list" ref={list} role="group" aria-label={dict.footer.providers}>
        {model.available.map(groupRow)}
        {filter === "all" && unavailable > 0 && <>
          <h3>{copy.unavailable}</h3>
          {model.unavailable.map(groupRow)}
        </>}
        {empty && <p className="psp-empty">{unavailable ? copy.locked : model.hasGroups ? copy.noMatch : copy.noOptions}</p>}
      </div>
      {refreshFailure && <p className="psp-notice" role="status">{refreshFailure}</p>}
      {confirmingTarget && <div className="psp-feedback" data-picker-confirmation>
        <div className="psp-comparison">
          <div><small>{dict.footer.current}</small> <b>{currentProvider}</b></div>
          <span aria-hidden="true">→</span>
          <div><small>{dict.footer.switchTo}</small> <b>{confirmingTarget.provider}</b></div>
        </div>
        <p className="psp-details">{details(confirmingTarget)}</p>
        <div className="psp-actions">
          <button type="button" onClick={cancel}>{dict.confirm.cancel}</button>
          <button type="button" className="psp-primary" disabled={!allowsChoosing} onClick={confirm}>{copy.confirm}</button>
        </div>
      </div>}
      {active.target && <div className="psp-feedback" data-picker-operation={active.kind}>
        <div className="psp-operation-title" role="status">{operationTitle()}</div>
        {operationDetail && <p className="psp-details">{operationDetail}</p>}
        <div><small>{copy.requested}</small> <b>{active.target.provider}</b></div>
        <p className="psp-details">{details(active.target)}</p>
        {hasRetryableResult && <div className="psp-actions">
          <button type="button" ref={close} onClick={onDismiss}>{copy.close}</button>
          <button type="button" className="psp-primary" disabled={schema} onClick={retry}>{dict.retry}</button>
        </div>}
      </div>}
    </div>
  </section>;
}
