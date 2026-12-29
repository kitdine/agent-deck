import { useEffect, useState } from "react";
import { MENUBAR_CASES, MENUBAR_PAGES, caseQuery, menubarCase } from "./menubarCases.js";
import { StageControls, useStagePrefs } from "./Stage.jsx";
import "./cases.css";

const fromHash = () => (menubarCase(window.location.hash.slice(1)) ?? MENUBAR_CASES[0]).id;

// 菜单栏条件总览：左侧按页与组列出全部条件，右侧是可以直接操作的那一页。
export function Cases() {
  const prefs = useStagePrefs();
  const [id, setId] = useState(fromHash);
  useEffect(() => {
    const onHash = () => setId(fromHash());
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  const item = menubarCase(id);
  const src = `${window.location.pathname}${caseQuery(item)}`;
  return (
    <main className="cases" data-theme={prefs.theme}>
      <StageControls prefs={prefs} showState={false} showQuota={false} />
      <div className="cases-body">
        <nav aria-label="条件">
          {MENUBAR_PAGES.map((page) => (
            <details key={page.id} open={page.id === item.page || undefined}>
              <summary>
                {page.title} <small>{page.groups.reduce((sum, group) => sum + group.cases.length, 0)}</small>
              </summary>
              {page.groups.map((group) => (
                <section key={group.title}>
                  <h3>{group.title}</h3>
                  {group.cases.map((entry) => (
                    <a key={entry.id} href={`#${entry.id}`} aria-current={entry.id === id ? "true" : undefined} title={entry.id}>
                      {entry.title}
                    </a>
                  ))}
                </section>
              ))}
            </details>
          ))}
        </nav>
        <section className="cases-view">
          <header>
            <strong>{item.title}</strong>
            <code>{item.id}</code>
            <a href={src} target="_blank" rel="noreferrer">
              单独打开
            </a>
          </header>
          <iframe key={id} title={item.id} style={{ maxWidth: item.viewportWidth }} src={`${src}&embed=1`} />
        </section>
      </div>
    </main>
  );
}
