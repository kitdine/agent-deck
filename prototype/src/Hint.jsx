import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useRef, useState } from "react";

// 说明文字的唯一出口：悬停或键盘聚焦停留 1 秒后出现，离开、滚动、按键或点击即消失。
// 浮在面板坐标系里且不吃指针，所以出现与消失都不移动任何内容。
export const HINT_DELAY = 1000;

const HintContext = createContext(null);
// ?hint=<id> 让某一条说明直接展开，只供标本截图。
const pinnedHint = () => new URLSearchParams(window.location.search).get("hint");

export function useHintLayer(rootRef) {
  const [hint, setHint] = useState(null);
  const bubble = useRef(null);
  const [place, setPlace] = useState(null);
  const hide = useCallback(() => setHint(null), []);

  useLayoutEffect(() => {
    if (!hint || !rootRef.current || !bubble.current) {
      setPlace(null);
      return;
    }
    const root = rootRef.current.getBoundingClientRect();
    const anchor = hint.node.getBoundingClientRect();
    const box = bubble.current.getBoundingClientRect();
    const gap = 6;
    const left = anchor.left - root.left + anchor.width / 2 - box.width / 2;
    const below = anchor.bottom - root.top + gap;
    const above = anchor.top - root.top - gap - box.height;
    const top = (hint.prefersAbove && above >= 8) || below + box.height > root.height - 8 ? above : below;
    setPlace({ left: Math.max(12, Math.min(left, root.width - box.width - 14)), top: Math.max(8, top) });
  }, [hint, rootRef]);

  useEffect(() => {
    if (!hint) return undefined;
    const onKey = (event) => event.key === "Escape" && hide();
    window.addEventListener("keydown", onKey);
    window.addEventListener("mousedown", hide);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("mousedown", hide);
    };
  }, [hint, hide]);

  const layer = hint && (
    <div
      className="hint-bubble"
      role="tooltip"
      ref={bubble}
      style={place ? { left: place.left, top: place.top } : { visibility: "hidden" }}
    >
      {hint.lines.map((line, index) => (index === 0 && hint.lines.length > 1 && hint.titled ? <strong key={line}>{line}</strong> : <span key={line}>{line}</span>))}
    </div>
  );
  return { show: setHint, hide, layer };
}

export const HintProvider = HintContext.Provider;

export function Hint({ id, lines, titled = false, label, prefersAbove = false, as: Tag = "span", className, children, ...rest }) {
  const context = useContext(HintContext);
  const node = useRef(null);
  const timer = useRef(null);
  const text = lines.join("\u0000");
  const stop = useCallback(() => {
    window.clearTimeout(timer.current);
    context?.hide();
  }, [context]);
  const start = () => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => context?.show({ node: node.current, lines, titled, prefersAbove }), HINT_DELAY);
  };
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useEffect(() => {
    if (pinnedHint() !== id || lines.length === 0) return undefined;
    const pin = window.setTimeout(() => context?.show({ node: node.current, lines, titled, prefersAbove }), 120);
    return () => window.clearTimeout(pin);
  }, [id, text, prefersAbove]);
  if (lines.length === 0) return <Tag className={className} {...rest}>{children}</Tag>;
  return (
    <Tag
      ref={node}
      className={className}
      data-hint={id}
      tabIndex={Tag === "button" ? undefined : 0}
      aria-label={`${label ? `${label}. ` : ""}${lines.join(". ")}`}
      onMouseEnter={start}
      onMouseLeave={stop}
      onFocus={start}
      onBlur={stop}
      {...rest}
    >
      {children}
    </Tag>
  );
}
