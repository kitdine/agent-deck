import { useState } from "react";
import { WarningCircle } from "@phosphor-icons/react";
import { Card, Line, MiddleText, ModelRows, More, Note } from "./Breakdown.jsx";
import { breakdownParams, coverageText, percentText, shareOf } from "./breakdownCases.js";
import { catalogs } from "./i18n.js";
import { hoverReasonCodes } from "./pricingBasis.js";
import { moneyText } from "./money.js";

const QUALITY_TONE = { determinable: "good", inferred: "model-b", unattributed: "warn" };
const TIER_TONE = ["model-a", "model-b", "model-c", "model-d"];
const NAMES_SHOWN = 6;

const shareLabelOf = (share, lang) => (share == null ? null : percentText(share, lang));

// 一档归因质量：名称、金额、占比、条。
function QualityLine({ tier, total, lang, dict }) {
  const share = shareOf(tier.cost, total);
  return (
    <Line
      dot={false}
      tone={QUALITY_TONE[tier.quality]}
      label={dict.attribution[tier.quality]}
      value={moneyText(tier.cost, tier.status, lang)}
      share={share}
      shareLabel={shareLabelOf(share, lang)}
      bar={share != null}
      strong="share"
    />
  );
}

// 一个服务商：金额、占总金额的比例；条长是同一个比例，条内按质量分色。
function Provider({ item, index, total, showShare, lang, dict }) {
  const tiers = item.tiers.filter((tier) => tier.cost > 0);
  const share = shareOf(item.cost, total);
  const name = item.provider === "unknown" ? dict.attribution.unknownProvider : item.provider;
  return (
    <Line
      id={`at-provider-${index}`}
      dot={false}
      label={<MiddleText text={name} />}
      value={moneyText(item.cost, item.status, lang)}
      share={share}
      shareLabel={showShare ? percentText(share, lang) : null}
      segments={tiers.map((tier) => ({ tone: QUALITY_TONE[tier.quality], share: shareOf(tier.cost, item.cost) }))}
      hintTitle={name}
      hint={tiers.length === 0 ? undefined : tiers.map((tier) => `${dict.attribution[tier.quality]} ${moneyText(tier.cost, tier.status, lang)} · ${percentText(shareOf(tier.cost, item.cost), lang)}`)}
    />
  );
}

function Tiers({ data, lang, dict }) {
  if (new Set(data.tiers.map((item) => item.tier)).size < 2) return null;
  return (
    <Card id="tiers" title={dict.tiers}>
      {data.tiers.map((item, index) => {
        const share = shareOf(item.cost, data.totals.cost);
        return (
          <Line
            key={item.tier}
            tone={item.tier === "unknown" ? "warn" : TIER_TONE[index % TIER_TONE.length]}
            label={dict.tierNames[item.tier]}
            value={moneyText(item.cost, item.status, lang)}
            share={share}
            shareLabel={shareLabelOf(share, lang)}
            bar={share != null}
          />
        );
      })}
    </Card>
  );
}

function Coverage({ coverage, lang, dict }) {
  const [expanded, setExpanded] = useState(breakdownParams().expanded);
  const names = coverage.unpriced;
  return (
    <div data-pricing-card>
      <Card id="coverage" title={dict.attribution.coverage} trailing={<strong className="tone-text-info">{coverageText(coverage.share, lang)}</strong>}>
        <div className="bar-track">
          <i className="tone-info" style={{ width: `${coverage.share}%` }} />
        </div>
        {names.length > 0 && (
          <ul className="pricing-chips">
            {(expanded ? names : names.slice(0, NAMES_SHOWN)).map((name) => (
              <li key={name} className="is-unpriced">
                {name}
              </li>
            ))}
          </ul>
        )}
        <More rest={names.length - NAMES_SHOWN} expanded={expanded} onToggle={() => setExpanded((value) => !value)} dict={dict.breakdown.panel} />
      </Card>
    </div>
  );
}

// 归因：只讲金额。归得准不准、钱在哪个服务商、哪个模型、有多少算得出来。
// 悬停的原因行：有映射的标签，其余未证实调用改用「其余调用」的句子；目标缺价已由映射行说明，不再重复「没有价格」。

export function AttributionPanel({ data, lang, state, width }) {
  const dict = catalogs[lang];
  const panel = dict.breakdown.panel;
  const narrow = String(width) === "280";
  // partial 指某个数据域读不出来。这里让归因成为缺失的那个域：
  // 其余面板照常，用户能明确看到哪一块没有数据，而不是整屏都变灰。
  if (state === "partial" || data.missing) {
    return (
      <section className="panel">
        <div className="card">
          <div className="domain-missing">
            <WarningCircle size={20} />
            <strong>{dict.status.partial}</strong>
            <small>{dict.attribution.quality}</small>
          </div>
        </div>
      </section>
    );
  }
  if (state === "empty" || data.models.length === 0) return <Note text={dict.status.emptyOther} />;
  const known = data.totals.cost;
  const rows = [...data.models].sort((a, b) => (b.cost ?? -1) - (a.cost ?? -1) || b.tokens - a.tokens);
  // 没有任何一行有金额占比时，条与占比没有东西可画，整列收起。
  const shared = rows.some((item) => shareOf(item.cost, known) != null);
  return (
    <section className="panel" data-bd="money">
      <Card id="quality" title={dict.attribution.quality}>
        {data.quality.map((tier) => (
          <QualityLine key={tier.quality} tier={tier} total={known} lang={lang} dict={dict} />
        ))}
      </Card>
      {data.providers.length > 0 && (
        <Card id="providers" title={dict.attribution.byProvider}>
          {data.providers.map((item, index) => (
            <Provider key={item.provider} item={item} index={index} total={known} showShare={!narrow && data.providers.some((other) => shareOf(other.cost, known) != null)} lang={lang} dict={dict} />
          ))}
        </Card>
      )}
      <Card id="cost-models" title={dict.attribution.byModel}>
        <ModelRows
          data={data}
          lang={lang}
          rows={rows}
          idPrefix="at"
          read={(item) => {
            const share = shareOf(item.cost, known);
            const value = moneyText(item.cost, item.status, lang);
            return {
              value,
              share,
              bar: shared,
              shareLabel: narrow || !shared ? null : percentText(share, lang),
              hint: [
                share == null ? panel.hintMoney(value) : panel.hintMoney(value, percentText(share, lang)),
                ...(item.mappings ? panel.hintMappings(item.mappings, item.refYear) : []),
                ...hoverReasonCodes(item).map((reason) => panel.hintReasons[reason]),
              ],
            };
          }}
        />
      </Card>
      <Tiers data={data} lang={lang} dict={panel} />
      <Coverage coverage={data.coverage} lang={lang} dict={dict} />
    </section>
  );
}
