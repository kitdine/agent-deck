import { useLayoutEffect, useRef, useState } from "react";
import { CaretDown, CaretUp } from "@phosphor-icons/react";
import { GLYPHS } from "./ClientGlyph.jsx";
import { Hint } from "./Hint.jsx";
import { breakdownParams, percentText, shareOf } from "./breakdownCases.js";
import { catalogs, formatNumber, formatTokens } from "./i18n.js";
import "./breakdown.css";

const SHOWN = 4;
const TONES = ["model-a", "model-b", "model-c", "model-d"];
const MIX_TONE = { input: "model-a", output: "model-b", cacheRead: "model-c", cacheWrite: "warn" };

// 原生用中间省略：放不下时从中间去掉字符，首尾都保留。
export function MiddleText({ text }) {
  const node = useRef(null);
  useLayoutEffect(() => {
    const span = node.current;
    span.textContent = text;
    for (let keep = text.length - 1; keep > 1 && span.scrollWidth > span.clientWidth; keep -= 1) {
      span.textContent = `${text.slice(0, Math.ceil(keep / 2))}…${text.slice(-Math.floor(keep / 2))}`;
    }
  });
  return <span className="bd-model" ref={node} />;
}

// 一行：名称、数值、占比、条。条长是 share；segments 在这段长度里再按比例分色。
export function Line({ id, tone, label, dot = true, value, share, shareLabel, segments, bar = true, strong = "value", hintTitle, hint, prefersHintAbove }) {
  const parts = segments?.filter((part) => part.share > 0) ?? [{ share: 1, tone }];
  const body = (
    <>
      <span className="bd-line" data-strong={strong}>
        <span className="bd-name">
          {dot && <i className={`dot tone-${tone}`} />}
          {label}
        </span>
        <span className="bd-primary">{value}</span>
        {shareLabel != null && <span className="bd-share">{shareLabel}</span>}
      </span>
      {bar && (
        <span className="bd-bar">
          {share > 0 && (
            <span style={{ width: `min(100%, max(${Math.max(share, 1.5)}%, ${parts.length * 2}px))` }}>
              {parts.map((part) => (
                <i key={part.tone} className={`tone-${part.tone}`} style={{ flex: `${part.share} 1 0` }} />
              ))}
            </span>
          )}
        </span>
      )}
    </>
  );
  if (!hint) return <div className="bd-row">{body}</div>;
  return (
    <Hint as="div" id={id} role="group" className="bd-row" titled prefersAbove={prefersHintAbove} label={hintTitle} lines={[hintTitle, ...hint]}>
      {body}
    </Hint>
  );
}

export function More({ rest, expanded, onToggle, dict }) {
  if (rest <= 0) return null;
  return (
    <button type="button" className="bd-more" aria-expanded={expanded} onClick={onToggle}>
      {expanded ? dict.less : dict.more(rest)}
      {expanded ? <CaretUp size={11} /> : <CaretDown size={11} />}
    </button>
  );
}

// 模型行：前 4 个，其余可展开。构成用 Token，归因用金额，只有 read 不同。
export function ModelRows({ data, lang, rows, read, idPrefix }) {
  const dict = catalogs[lang].breakdown.panel;
  const [expanded, setExpanded] = useState(breakdownParams().expanded);
  return (
    <>
      {(expanded ? rows : rows.slice(0, SHOWN)).map((item, index) => {
        const name = item.model || dict.unknownModel;
        const client = catalogs[lang].clients[item.client];
        const provider = item.client === "opencode" ? item.provider : null;
        const suffix = [data.client === "all" ? client : null, provider].filter(Boolean).join(" · ");
        return (
          <Line
            key={provider ? `${item.client}/${item.model}/${provider}` : `${item.client}/${item.model}`}
            id={`${idPrefix}-${index}`}
            tone={TONES[index % TONES.length]}
            label={
              <>
                <MiddleText text={name} />
                {suffix && <span className="bd-client">· {suffix}</span>}
              </>
            }
            hintTitle={[name, client, provider].filter(Boolean).join(" · ")}
            {...read(item)}
          />
        );
      })}
      <More rest={rows.length - SHOWN} expanded={expanded} onToggle={() => setExpanded((value) => !value)} dict={dict} />
    </>
  );
}

export function Card({ id, title, trailing, children }) {
  return (
    <div className="card" data-bd-card={id}>
      <div className="card-head">
        <span>{title}</span>
        {trailing}
      </div>
      {children}
    </div>
  );
}

export function Note({ text }) {
  return (
    <section className="panel">
      <div className="card">
        <p className="empty-note">{text}</p>
      </div>
    </section>
  );
}

function TokenMix({ data, lang, dict }) {
  const total = data.mix.reduce((sum, item) => sum + item.tokens, 0);
  return (
    <Card id="mix" title={dict.tokenMix}>
      {/* 缓存读常占 98% 以上：非零的类别至少画 5pt，否则堆叠条只剩一种颜色。 */}
      <div className="stack">
        {data.mix
          .filter((item) => item.tokens > 0)
          .map((item) => (
            <i key={item.key} className={`tone-${MIX_TONE[item.key]}`} style={{ flex: `${shareOf(item.tokens, total)} 1 0`, minWidth: 5 }} />
          ))}
      </div>
      <div className="mix-list">
        {data.mix.map((item) => {
          const label = (
            <>
              <i className={`dot tone-${MIX_TONE[item.key]}`} />
              {dict.mixNames[item.key]}
            </>
          );
          return (
            <div key={item.key}>
              {item.hour > 0 ? (
                <Hint id="bd-mix-write" label={dict.mixNames[item.key]} lines={[dict.hintWrite(formatTokens(item.hour))]}>
                  {label}
                </Hint>
              ) : (
                <span>{label}</span>
              )}
              <b>{formatTokens(item.tokens)}</b>
              <small>{percentText(shareOf(item.tokens, total) ?? 0, lang)}</small>
            </div>
          );
        })}
      </div>
    </Card>
  );
}

// 构成：只讲 Token。金额在归因页。
export function BreakdownPanel({ data, lang, state, width }) {
  const dict = catalogs[lang].breakdown.panel;
  const narrow = String(width) === "280";
  if (data.missing) return <Note text={dict.unavailable} />;
  if (state === "empty" || data.models.length === 0) return <Note text={dict.empty} />;
  const rows = [...data.models].sort((a, b) => b.tokens - a.tokens);
  const tokenRead = (tokens) => {
    const share = shareOf(tokens, data.totals.tokens) ?? 0;
    const shareLabel = percentText(share, lang);
    const value = formatTokens(tokens);
    return { value, share, shareLabel: narrow ? null : shareLabel, hint: [dict.hintTokens(value, shareLabel)] };
  };
  return (
    <section className="panel" data-bd="tokens">
      <Card id="models" title={dict.models}>
        <ModelRows
          data={data}
          lang={lang}
          rows={rows}
          idPrefix="bd"
          read={(item) => {
            const row = tokenRead(item.tokens);
            return { ...row, hint: [...row.hint, dict.hintCalls(formatNumber(item.calls, lang), item.calls)] };
          }}
        />
      </Card>
      <TokenMix data={data} lang={lang} dict={dict} />
      {data.client === "all" && (
        <Card id="clients" title={dict.subtotals}>
          {data.clients.map((item) => (
            <Line
              key={item.client}
              id={`bd-client-${item.client}`}
              tone={GLYPHS[item.client].tone}
              label={catalogs[lang].clients[item.client]}
              hintTitle={catalogs[lang].clients[item.client]}
              prefersHintAbove
              {...tokenRead(item.tokens)}
            />
          ))}
        </Card>
      )}
    </section>
  );
}
