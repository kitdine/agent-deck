import SwiftUI
import WidgetKit

@main
enum AgentDeckWidgetEntryPoint {
	@MainActor static func main() {
		#if DEBUG && !AGENTDECK_PERF
		if QuotaNativeWidgetSampler.isDedicatedIdentity {
			QuotaNativeWidgetBundle.main()
			return
		}
		#endif
		AgentDeckWidgetBundle.main()
	}
}

#if DEBUG && !AGENTDECK_PERF
private struct QuotaNativeWidgetBundle: WidgetBundle {
	var body: some Widget {
		QuotaWidget(kind: QuotaNativeWidgetSampler.dedicatedKind, loader: .init(reader: nil))
	}
}
#endif

struct AgentDeckWidgetBundle: WidgetBundle {
	var body: some Widget {
		MagnitudeWidget()
		CompositionWidget()
		TrustWidget()
		RhythmWidget()
		QuotaWidget()
		ClientComparisonWidget()
	}
}

private struct ClientComparisonWidget: Widget {
	var body: some WidgetConfiguration {
		AppIntentConfiguration(
			kind: "com.kitdine.agentdeck.widget.clientComparison",
			intent: ClientComparisonWidgetIntent.self,
			provider: ClientComparisonTimelineProvider()
		) { entry in
			AgentDeckWidgetView(entry: entry)
		}
		.configurationDisplayName("Client comparison")
		.description("Compare usage across Codex, Claude, and Antigravity.")
		.supportedFamilies(WidgetLayoutContract.supportedFamilies(.clientComparison))
	}
}

private struct MagnitudeWidget: Widget {
	var body: some WidgetConfiguration {
		AppIntentConfiguration(kind: "com.kitdine.agentdeck.widget.magnitude", intent: ClientPeriodWidgetIntent.self, provider: ClientPeriodTimelineProvider(kind: .magnitude)) { entry in
			AgentDeckWidgetView(entry: entry)
		}
		.configurationDisplayName("Magnitude")
		.description("How much am I spending?")
		.supportedFamilies(WidgetLayoutContract.supportedFamilies(.magnitude))
	}
}

private struct CompositionWidget: Widget {
	var body: some WidgetConfiguration {
		AppIntentConfiguration(kind: "com.kitdine.agentdeck.widget.composition", intent: ClientPeriodWidgetIntent.self, provider: ClientPeriodTimelineProvider(kind: .composition)) { entry in
			AgentDeckWidgetView(entry: entry)
		}
		.configurationDisplayName("Composition")
		.description("Where does it go?")
		.supportedFamilies(WidgetLayoutContract.supportedFamilies(.composition))
	}
}

private struct TrustWidget: Widget {
	var body: some WidgetConfiguration {
		AppIntentConfiguration(kind: "com.kitdine.agentdeck.widget.trust", intent: ClientWidgetIntent.self, provider: ClientTimelineProvider(kind: .trust)) { entry in
			AgentDeckWidgetView(entry: entry)
		}
		.configurationDisplayName("Trust")
		.description("Is the number real?")
		.supportedFamilies(WidgetLayoutContract.supportedFamilies(.trust))
	}
}

private struct RhythmWidget: Widget {
	var body: some WidgetConfiguration {
		AppIntentConfiguration(kind: "com.kitdine.agentdeck.widget.rhythm", intent: ClientWidgetIntent.self, provider: ClientTimelineProvider(kind: .rhythm)) { entry in
			AgentDeckWidgetView(entry: entry)
		}
		.configurationDisplayName("Rhythm")
		.description("When do I actually work?")
		.supportedFamilies(WidgetLayoutContract.supportedFamilies(.rhythm))
	}
}

private struct QuotaWidget: Widget {
	var kind = "com.kitdine.agentdeck.widget.quota"
	var loader = WidgetSnapshotLoader()
	var body: some WidgetConfiguration {
		AppIntentConfiguration(kind: kind, intent: QuotaWidgetIntent.self, provider: QuotaTimelineProvider(loader: loader)) { entry in
			AgentDeckWidgetView(entry: entry)
		}
		.configurationDisplayName("Quota")
		.description("See subscription quota windows for Codex, Claude, or Antigravity.")
		.supportedFamilies(WidgetLayoutContract.quotaFamilies)
	}
}
