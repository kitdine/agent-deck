// 小组件标本的余量测量：量的是浏览器里网页原型的排版，不是原生渲染。
// spare：正文可用高度减去必需高度。走势图按最小高度计入必需高度，另列实际画出的高度。
// lines：每一行文字的自然宽度与可用宽度。
const LINES = ".widget > header, .widget > footer, .rd-foot-note, .w-eyebrow, .rd-headline-row, .w-support, .w-model, .w-row > div:first-child, .w-axis, .w-coverage > div:first-child, .w-hero, .w-periods > div > *, .w-divider, .rd-c-row > div small";
const round = (value) => Math.round(value * 10) / 10;

function neededHeight(body) {
  const compare = body.querySelector(".rd-c");
  const saved = [body, compare].filter(Boolean).map((node) => [node, node.getAttribute("style")]);
  body.style.flex = "0 0 auto";
  if (compare) compare.style.setProperty("grid-template-rows", "16px repeat(4, max-content)", "important");
  const chart = body.querySelector(".area");
  const chartStyle = chart?.getAttribute("style");
  if (chart) chart.style.flex = "0 0 64px";
  const height = body.getBoundingClientRect().height;
  for (const [node, style] of saved) style == null ? node.removeAttribute("style") : node.setAttribute("style", style);
  if (chart) chart.setAttribute("style", chartStyle);
  return height;
}

function naturalWidth(node) {
  const copy = node.cloneNode(true);
  copy.style.cssText += ";position:absolute;visibility:hidden;width:max-content;max-width:none;min-width:0;";
  if (getComputedStyle(node).whiteSpace === "normal") copy.style.whiteSpace = "nowrap";
  for (const child of copy.querySelectorAll("*")) { child.style.overflow = "visible"; child.style.maxWidth = "none"; }
  if (getComputedStyle(node).display === "grid") copy.style.gridTemplateColumns = `repeat(${node.childElementCount}, max-content)`;
  node.parentElement.append(copy);
  const width = copy.getBoundingClientRect().width;
  copy.remove();
  return width;
}

export function measureWidget(card) {
  const body = card.querySelector(".widget-body");
  const available = body.getBoundingClientRect().height;
  const needed = neededHeight(body);
  const chart = body.querySelector(".area, .mini-bars");
  const lines = [...card.querySelectorAll(LINES)].filter((node) => node.textContent.trim() && !node.matches(".visually-hidden")).map((node) => {
    const limit = node.getBoundingClientRect().width;
    const width = naturalWidth(node);
    return { text: node.innerText.replace(/\s+/g, " ").trim(), width: round(width), limit: round(limit), slack: round(limit - width), session: node.matches(".rd-session-row") };
  });
  return {
    available: round(available), needed: round(needed), spare: round(available - needed),
    chart: chart ? round(chart.getBoundingClientRect().height) : null,
    session: lines.find((line) => line.session)?.slack ?? null,
    tightest: lines.sort((left, right) => left.slack - right.slack).slice(0, 3),
  };
}
