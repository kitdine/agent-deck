import Foundation

private final class WidgetBundleToken: NSObject {}

enum WidgetCopy {
	static let resourceBundle = Bundle(for: WidgetBundleToken.self)

	static let allKeys = [
		"Magnitude", "Composition", "Trust", "Rhythm", "Quota",
		"Usage", "Breakdown", "Attribution", "Activity", "Compact usage title", "Mix", "Compact rhythm title",
		"All clients", "Client", "Period", "Today", "7 days", "30 days",
		"Some data unavailable", "Stale", "Usage data unavailable for this client", "Updated over 15 minutes ago", "Updated over 6 hours ago", "No activity",
		"Data unavailable", "No spend in this period", "No model usage in this period",
		"No attribution data", "No activity in the last 30 days", "Cost incomplete", "No estimate",
		"Tokens", "Sessions", "Average per day", "Peak", "Cache hit", "Top model", "of", "Usage trend", "Date range",
		"Trend", "Rising", "Falling", "Steady", "Cost (USD)", "%@ peak days",
		"Input", "Output", "Cache read", "Cache write", "Cache write is billed", "Client subtotals",
		"Models", "Token mix", "Determinable", "Inferred", "Unattributed", "Pricing coverage", "By provider",
		"Share unavailable", "Above zero, displayed as %@", "Tiny share", "Pricing unavailable", "Nothing to price",
		"%@ unpriced event", "%@ unpriced events",
		"Measurement quality", "Determinate cost", "Unpriced identifiers", "Usage without a model name", "Cost remains visibly incomplete",
		"Pricing coverage · %lld mapped", "Pricing coverage · %lld mapped · %lld unpriced", "Pricing basis", "Pricing basis · dated mappings",
		"response record", "Pricing channel separator", "official %@", "personal subscription",
		"%lld call", "%lld calls", "%@ confirmed, target has no price", "%lld without a target price", "%lld missing other prices",
		"Other %@", ", ", "%@, %@", "%lld more mapping", "%lld more mappings", "%lld more unpriced", "Other %lld unpriced identifiers",
		"Experimental model", "Model not confirmed", "Model without a price", "Some calls have no price",
		"Active days", "Busiest", "Busiest at", "Quietest", "Activity by hour", "Hour of week",
		"Low", "High", "90-day context", "Updated now", "Updated %@", "Last updated %@", "unpriced",
		"Not read", "Not applicable", "No quota window to show", "Quota window", "Claude and GPT",
		"Gemini", "%lld-hour", "%lld-day", QuotaWindowSpan.daysKey, QuotaWindowSpan.hoursKey,
		"Reset unknown", "resets in %@", "Usage percentage unavailable",
		"Second client", "Unavailable", "Quota unavailable", "No reading yet", "Invalidated", "Update failed", "Unconfirmed",
		"Pending", "Last", "Expired", "No %", "Last period %@",
		"Not selected in Settings",
		"Not signed in to a subscription", "Not a subscription sign-in", "Personal subscription quota is unavailable for this route",
		"Choose the clients shown by this widget.", "See subscription quota windows for Codex, Claude, or Antigravity.",
		"Sign-in changed", "Prior quota unlinked", "Signed in %@", "Sign-in link unverified", "partly hidden",
		"Unknown client", "The saved client choice was not recognized", "An unrecognized saved client choice was skipped",
		"Just now", "%lld min ago", "%lld h ago", "%lld d ago", "Oldest %@", "Read time unknown", "Quota windows exceed available space",
		"Choose a supported widget size",
		"No Widget data yet", "Open AgentDeck to refresh",
		"Widget storage unavailable", "Open AgentDeck to retry",
		"Widget data could not be read", "Will retry on the next refresh",
		"Widget data is from a newer AgentDeck", "Upgrade AgentDeck to refresh",
		"All usage", "Session scope", "Session scope unavailable", "Work", "Aux", "Auxiliary", "All", "sessions", "session", "Unknown",
		"Client comparison", "Compare usage across Codex, Claude, and Antigravity.",
		"Tokens · same scale", "Amount", "Token trend", "All priced", "No trend data", "No token peak", "Peak %@",
		"All three from one snapshot", "Update time unknown", "Choose the extra large widget size",
		"Usage unavailable for this client", "Data not read",
		"Snapshot has no entry for this client", "Snapshot has conflicting client entries",
		"Usage periods unavailable", "Selected period missing", "Selected period has conflicting entries",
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

	/// How long ago a reading was taken, in the largest whole unit.
	static func quotaReadingAge(_ time: WidgetQuotaReadingTime, now: Date, oldest: Bool = false, bundle: Bundle? = nil) -> String {
		guard !time.hasUnknownTime, let observed = time.observedAt.flatMap(WidgetTimelinePolicy.date) else {
			return text("Read time unknown", bundle: bundle)
		}
		let minutes = Int64(max(0, now.timeIntervalSince(observed)) / 60)
		let age = switch minutes {
		case 0: text("Just now", bundle: bundle)
		case ..<60: format("%lld min ago", [minutes], bundle: bundle)
		case ..<1440: format("%lld h ago", [minutes / 60], bundle: bundle)
		default: format("%lld d ago", [minutes / 1440], bundle: bundle)
		}
		return oldest ? format("Oldest %@", value: age, bundle: bundle) : age
	}

	static func spokenLogin(_ login: WidgetSurfaceModel.Login, bundle: Bundle? = nil) -> String {
		let spoken = login.email.replacingOccurrences(of: "***", with: " \(text("partly hidden", bundle: bundle)) ")
		let label = format("Signed in %@", value: spoken.split(whereSeparator: \.isWhitespace).joined(separator: " "), bundle: bundle)
		return login.associationUnconfirmed ? label + ", " + text("Sign-in link unverified", bundle: bundle) : label
	}

	static func period(_ period: WidgetPeriod, bundle: Bundle? = nil) -> String {
		switch period {
		case .today: text("Today", bundle: bundle)
		case .sevenDays: text("7 days", bundle: bundle)
		case .thirtyDays: text("30 days", bundle: bundle)
		}
	}
}
