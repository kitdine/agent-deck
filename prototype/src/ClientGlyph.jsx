import { Asterisk, Planet, TerminalWindow } from "@phosphor-icons/react";
import { catalogs } from "./i18n.js";

// 列表里用形状加颜色代替客户端名；形状不同，所以不靠颜色也分得开。
// 通用符号，不是任何厂商的标志（原生对应 SF Symbols 的 terminal 与 asterisk）。
export const GLYPHS = {
  codex: { Icon: TerminalWindow, tone: "model-a" },
  claude: { Icon: Asterisk, tone: "model-d" },
  antigravity: { Icon: Planet, tone: "model-b" },
};

export function ClientGlyph({ client, lang, size = 13, tone, decorative = false }) {
  const glyph = GLYPHS[client];
  if (!glyph) return null;
  const { Icon } = glyph;
  return (
    <Icon
      size={size}
      weight="bold"
      className={`client-glyph tone-text-${tone ?? glyph.tone}`}
      data-client-glyph={client}
      {...(decorative ? { "aria-hidden": true } : { role: "img", "aria-label": catalogs[lang].clients[client] })}
    />
  );
}
