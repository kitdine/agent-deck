import Foundation

private final class WidgetBundleToken: NSObject {}

enum WidgetCopy {
	static let resourceBundle = Bundle(for: WidgetBundleToken.self)

	static let allKeys = [
		"Magnitude", "Composition", "Trust", "Rhythm", "Quota",
		"Usage", "Breakdown", "Attribution", "Activity", "Compact usage title", "Mix", "Compact rhythm title",
		"All clients", "Client", "Period", "Today", "7 days", "30 days", "Card 7 days", "Card 30 days", "Column today",
		"Some data unavailable", "Stale", "Usage data unavailable for this client", "Updated over 15 minutes ago", "Updated over 6 hours ago", "No activity",
		"Data unavailable", "No spend in this period", "No model usage in this period",
		"No attribution data", "No activity in the last 30 days", "Cost incomplete", "No estimate",
		"Tokens", "Sessions", "Average per day", "Avg / day", "Peak", "Cache hit", "Top model", "%@ of %@", "Usage trend", "Date range",
		"Trend", "Rising", "Falling", "Steady", "Cost (USD)", "%@ tied",
		"Input", "Output", "Cache read", "Cache write", "cache write is billed", "Client subtotals",
		"Models", "Token mix", "Determinable", "Inferred", "Unattributed", "Pricing coverage", "By provider", "%lld more provider", "%lld more providers",
		"Share unavailable", "Above zero, displayed as %@", "Tiny share", "Pricing unavailable", "Nothing to price",
		"%@ unpriced event", "%@ unpriced events",
		"Measurement quality", "determinate cost", "Unpriced identifiers", "Usage without a model name", "Cost remains visibly incomplete",
		"Coverage · %lld mapped", "Coverage · %lld mapped · %lld unpriced", "Pricing basis", "Pricing basis · dated mappings",
		"response record", "Pricing channel separator", "official %@", "personal subscription",
		"%lld call", "%lld calls", "%@ confirmed, target has no price", "%lld without a target price", "%lld missing other prices",
		"Other %@", ", ", "%@, %@", "%lld more mapping", "%lld more mappings", "%lld more unpriced", "Other %lld unpriced identifiers",
		"Experimental model", "Model not confirmed", "Model without a price", "Some calls have no price",
		"Active days", "Active", "Busiest", "Busiest at", "Quietest", "Activity by hour", "Hour of week",
		"Low", "High", "90-day activity", "Updated now", "Updated %@", "Last updated %@", "Badge unpriced items",
		"Not read", "Not applicable", "No quota window to show", "Quota owner unclear", "Quota window", "Claude and GPT",
		"Gemini", "5-hour", "7-day", QuotaWindowSpan.daysKey, QuotaWindowSpan.hoursKey,
		"Reset not reported", "resets in %@", "resetting now", "now", "Usage percentage unavailable",
		"Selected clients", "Second client", "Unavailable",
		"Not selected in Settings", "Quota not observed yet", "Discarded",
		"Not signed in to a subscription", "Not a subscription sign-in", "Personal subscription quota is unavailable for this route",
		"Choose the clients shown by this widget.", "See subscription quota windows for Codex, Claude, or Antigravity.",
		"Sign-in changed", "Prior quota unlinked", "Signed in %@", "Sign-in link unverified", "partly hidden", "No quota data",
		"Unknown client", "The saved client choice was not recognized", "An unrecognized saved client choice was skipped",
		"read %@", "Oldest reading %@", "Read time unknown", "Partial data", "Quota windows exceed available space",
		"Choose a supported widget size",
		"No Widget data yet", "Open AgentDeck to refresh",
		"Widget storage unavailable", "Open AgentDeck to retry",
		"Widget data could not be read", "Will retry on the next refresh",
		"Widget data is from a newer AgentDeck", "Upgrade AgentDeck to refresh",
		"All usage", "Session scope", "Session scope unavailable", "Work", "Aux", "Auxiliary", "All", "sessions", "session", "Unknown",
		"Short 30 days", "Short updated now", "Short some data unavailable", "Short session count", "Sessions unavailable",
		"Short busiest hours", "Short top model", "Determinable tokens",
		"Client comparison", "Comparison title", "Compare usage across Codex, Claude, and Antigravity.",
		"Tokens · same scale", "Same scale", "Amount", "Trend and peak", "All priced", "No trend data", "Calls, no tokens", "Peak %@", "Peak hour",
		"Comparison cost incomplete", "Comparison no estimate", "Comparison pricing unavailable", "Comparison unpriced calls",
		"From the same snapshot", "Update time unknown", "Choose the extra large widget size", "OpenCode", "Source observed %@",
		"opencode.reconciliation.compact_counts", "opencode.reconciliation.compact_unavailable", "opencode.reconciliation.compact_pending",
		"opencode.reconciliation.accessibility_limit", "opencode.reconciliation.accessibility_mixed",
		"opencode.reconciliation.accessibility_unavailable_limit", "opencode.reconciliation.accessibility_unavailable",
		"opencode.reconciliation.accessibility_pending", "opencode.reconciliation.accessibility_some_over_budget",
		"Usage unavailable for this client", "Data not read",
		"Snapshot has no entry for this client", "Snapshot has conflicting client entries",
		"Usage periods unavailable", "No entry for this period", "Selected period has conflicting entries",
	]

	static func text(_ key: String, bundle: Bundle? = nil) -> String {
		NSLocalizedString(key, bundle: bundle ?? resourceBundle, comment: "")
	}

	static func format(_ key: String, value: String, bundle: Bundle? = nil) -> String {
		String(format: text(key, bundle: bundle), value)
	}

	static func format(_ key: String, _ arguments: [any CVarArg], bundle: Bundle? = nil) -> String {
		String(format: text(key, bundle: bundle), arguments: arguments)
	}

	static func client(_ client: WidgetClient, bundle: Bundle? = nil) -> String {
		client == .all ? text("All clients", bundle: bundle) : DesktopPresentationModelV1.clientDisplayLabel(client.rawValue)
	}

	static func quotaClient(_ client: WidgetClient?, bundle: Bundle? = nil) -> String {
		client.map { Self.client($0, bundle: bundle) } ?? text("Unavailable", bundle: bundle)
	}

	static func quotaReadTime(
		_ stamp: String, now: Date, oldest: Bool = false, bundle: Bundle? = nil, locale: Locale = .current
	) -> String? {
		guard let observed = WidgetTimelinePolicy.date(stamp) else { return nil }
		let formatter = RelativeDateTimeFormatter()
		formatter.locale = locale
		formatter.unitsStyle = .abbreviated
		let relative = formatter.localizedString(for: min(observed, now), relativeTo: now)
		return format(oldest ? "Oldest reading %@" : "read %@", value: relative, bundle: bundle)
	}

	static func spokenLogin(_ login: WidgetSurfaceModel.Login, bundle: Bundle? = nil) -> String {
		let spoken = login.email.replacingOccurrences(of: "***", with: " \(text("partly hidden", bundle: bundle)) ")
		let label = format("Signed in %@", value: spoken.split(whereSeparator: \.isWhitespace).joined(separator: " "), bundle: bundle)
		return login.associationUnconfirmed ? label + ", " + text("Sign-in link unverified", bundle: bundle) : label
	}

	/// The period as a card writes it. The widget editor names its choices
	/// with "7 days" and "30 days".
	static func period(_ period: WidgetPeriod, bundle: Bundle? = nil) -> String {
		switch period {
		case .today: text("Today", bundle: bundle)
		case .sevenDays: text("Card 7 days", bundle: bundle)
		case .thirtyDays: text("Card 30 days", bundle: bundle)
		}
	}
}
