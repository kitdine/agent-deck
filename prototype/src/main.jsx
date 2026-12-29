import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App.jsx";
import { WidgetGallery } from "./Widgets.jsx";
import { ReadabilityBoard } from "./Readability.jsx";
import { StateBoard } from "./States.jsx";
import { CliSurface } from "./Cli.jsx";
import { AntigravityCli } from "./AntigravityCli.jsx";
import { PricingSpecimens } from "./PricingSpecimens.jsx";
import { QuotaStabilitySpecimens } from "./QuotaStabilitySpecimens.jsx";
import { Cases } from "./Cases.jsx";
import { runCase } from "./menubarCases.js";
import "./styles.css";
import { runContract } from "./contract.js";
import { runMeasure } from "./measure.js";
import { runProbe } from "./probe.js";
import { runScanProbe } from "./scan-probe.js";
import { runHealthRecoveryProbe } from "./health-recovery-probe.js";

const params = new URLSearchParams(window.location.search);
const surface = params.get("surface");
const Surface =
  surface === "quota-stability" ? QuotaStabilitySpecimens :
  surface === "widget-readability" ? ReadabilityBoard :
  surface === "cases" ? Cases :
  surface === "pricing-menubar" ? PricingSpecimens :
    surface === "widgets" ? WidgetGallery : surface === "states" ? StateBoard :
      surface === "cli" ? (params.has("agyCli") ? AntigravityCli : CliSurface) : App;

if (import.meta.env.DEV && new URLSearchParams(window.location.search).get("widgetContrast") === "1") {
  import("./widget-contrast-probe.js").then(({ runWidgetContrastProbe }) => runWidgetContrastProbe());
}

runContract();
runMeasure();
runProbe();
runScanProbe();
runHealthRecoveryProbe();
runCase();

createRoot(document.getElementById("root")).render(
  <StrictMode>
    <Surface />
  </StrictMode>,
);
