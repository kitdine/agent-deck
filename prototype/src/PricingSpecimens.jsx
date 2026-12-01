import { useEffect, useLayoutEffect, useRef } from "react";
import { Popover, moneyView } from "./Popover.jsx";
import { moneyStatus, moneyText } from "./money.js";
import "./pricingSpecimens.css";

// 金额的四种写法：完整、一端部分、一端没有、都没有。每列从菜单栏图标到面板是同一份数据。
const COLUMNS = ["complete", "normal", "split", "none"];

function MenuBarItem({ money, lang, theme }) {
  const total = moneyView(money, "all", "today").totals.cost;
  return (
    <div className={`pricing-menubar is-${theme}`}>
      <img src="/agentdeck-ad.png" alt="" width={17} height={17} />
      <strong>{moneyText(total, moneyStatus(money, "all"), lang)}</strong>
    </div>
  );
}

export function PricingSpecimens() {
  const query = new URLSearchParams(window.location.search);
  const lang = query.get("lang") === "en" ? "en" : "zh";
  const theme = query.get("theme") === "light" ? "light" : "dark";
  const width = query.get("width") === "280" ? "280" : "420";
  const board = useRef(null);
  useLayoutEffect(() => {
    const root = board.current;
    const texts = [...root.querySelectorAll(".pricing-menubar strong, .segmented.clients b, .hero strong, .bd-primary, .data-row b")];
    const clipped = texts.some((node) => node.scrollWidth > node.clientWidth + 1);
    root.dataset.pricingLayout = `${texts.length}:${clipped ? "overflow" : "fit"}`;
  }, []);
  useEffect(() => document.documentElement.setAttribute("data-theme", theme), [theme]);
  return (
    <main className="pricing-specimens" data-theme={theme} ref={board} lang={lang === "zh" ? "zh-Hans" : "en"}>
      {COLUMNS.map((money) => (
        <section key={money} data-money={money} style={{ width: `${width}px` }}>
          <MenuBarItem money={money} lang={lang} theme={theme} />
          <Popover lang={lang} width={width} money={money} initialTab="breakdown" embedded />
        </section>
      ))}
    </main>
  );
}
