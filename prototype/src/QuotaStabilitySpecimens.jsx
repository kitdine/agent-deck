import { useStagePrefs } from "./Stage.jsx";
import { Popover } from "./Popover.jsx";
import { QuotaCandidate } from "./Readability.jsx";
import { quotaStabilityPayload } from "./quotaStability.js";
import "./quotaStability.css";

export function QuotaStabilitySpecimens() {
  const { lang, theme } = useStagePrefs();
  const params = new URLSearchParams(window.location.search);
  const size = params.get("size");
  const scenario = params.get("scenario");
  if (["small", "medium", "large", "xl"].includes(size)) {
    return (
      <main className="rd quota-stability-stage" data-theme={theme} data-quota-stability={scenario}>
        <QuotaCandidate size={size} lang={lang} primary="antigravity" secondary="claude" preserveXLSpan
          payload={quotaStabilityPayload(scenario)} />
      </main>
    );
  }
  return (
    <main className="quota-stability-stage" data-theme={theme} data-quota-stability={scenario}>
      <Popover lang={lang} width="420" initialTab="quota" agy="confirmed"
        quotaPresentation={quotaStabilityPayload(scenario)} />
    </main>
  );
}
