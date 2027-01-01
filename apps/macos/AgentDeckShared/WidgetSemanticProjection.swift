import Foundation

public enum AppGroupWidgetKind: String, CaseIterable, Codable, Hashable, Sendable {
	case magnitude
	case composition
	case trust
	case rhythm
	case quota
	case clientComparison

	public var widgetKitKindIdentifier: String {
		"com.kitdine.agentdeck.widget.\(rawValue)"
	}
}

public struct WidgetSemanticProjection: Equatable, Sendable {
	private let values: [AppGroupWidgetKind: Data]
	private let generatedAt: Date?
	/// Only deadlines for logins or identity plans a configured Large widget can show.
	let shownSignInDeadlines: [String: Date]

	public init(snapshot: AppGroupDesktopSnapshotV1) throws {
		let encoder = JSONEncoder()
		encoder.outputFormatting = [.sortedKeys]
		let data = try encoder.encode(snapshot)
		guard let root = try JSONSerialization.jsonObject(with: data) as? [String: Any],
			let usage = root["usage"] as? [String: Any],
			let presentation = usage["presentation"] as? [String: Any]
		else {
			throw WidgetSemanticProjectionError.invalidSnapshot
		}

		let quota = Self.quotaSemantics(root["subscription"], access: snapshot.subscription)
		generatedAt = DesktopTimestamp.date(from: snapshot.generatedAt)
		shownSignInDeadlines = Dictionary(uniqueKeysWithValues: DesktopSubscriptionClientV1.supportedClients.compactMap { client in
			guard case let .record(record) = snapshot.subscription.quotaAccess(for: client),
				let deadline = record.shownSignInDeadline else { return nil }
			return (client, deadline)
		})

		var projections = [AppGroupWidgetKind: Data]()
		for kind in AppGroupWidgetKind.allCases where kind != .clientComparison {
			let object = Self.semanticObject(
				kind: kind,
				root: root,
				subscription: quota,
				usage: usage,
				presentation: presentation,
				snapshot: snapshot
			)
			projections[kind] = try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
		}
		let comparison = ComparisonProjection(
			partial: snapshot.partial,
			periods: WidgetClientComparison.Period.allCases.map { period in
				WidgetClientComparison(
					available: snapshot.usage.available, presentation: snapshot.usage.presentation,
					from: snapshot.usage.from, to: snapshot.usage.to, period: period
				)
			}
		)
		projections[.clientComparison] = try encoder.encode(comparison)
		values = projections
	}

	private struct ComparisonProjection: Encodable {
		let partial: Bool
		let periods: [WidgetClientComparison]
	}

	public func affectedKinds(comparedTo previous: WidgetSemanticProjection, at publicationTime: Date) -> Set<AppGroupWidgetKind> {
		var kinds = Set(AppGroupWidgetKind.allCases.filter { values[$0] != previous.values[$0] })
		// Compare the two publications at the same time. An unchanged heartbeat
		// within one age band needs no reload. Every usage card states the age of
		// its snapshot, with or without a reading of the usage.
		if WidgetUsageAge(generatedAt: generatedAt, now: publicationTime)
			!= WidgetUsageAge(generatedAt: previous.generatedAt, now: publicationTime) {
			kinds.formUnion([.magnitude, .composition, .trust, .rhythm, .clientComparison])
		}
		// A local read renews the deadline on every beat. A later deadline alone
		// changes nothing on screen unless it brings an expired sign-in back.
		let clients = Set(previous.shownSignInDeadlines.keys).union(shownSignInDeadlines.keys)
		let signInChanged = clients.contains { client in
			let old = previous.shownSignInDeadlines[client]
			let new = shownSignInDeadlines[client]
			let oldShown = old.map { $0 > publicationTime } ?? false
			let newShown = new.map { $0 > publicationTime } ?? false
			if oldShown != newShown { return true }
			if let old, let new, newShown { return new < old }
			return false
		}
		if signInChanged { kinds.insert(.quota) }
		return kinds
	}

	private static func quotaSemantics(_ raw: Any?, access: AppGroupSubscriptionV1) -> Any {
		guard var subscription = raw as? [String: Any], let clients = subscription["clients"] as? [[String: Any]] else {
			return raw ?? NSNull()
		}
		subscription.removeValue(forKey: "selected_clients")
		let supported = DesktopSubscriptionClientV1.supportedClients
		if access.available, access.reading {
			subscription["selection"] = supported.map { client in
				switch access.quotaAccess(for: client) {
				case .record: "selected"
				case .notRead: "off"
				case .notSelected: "unselected"
				case .unavailable: access.selectedClients?.contains(client) == true ? "selected" : "unknown"
				}
			}
		}
		// Widget-owned slot ordering is independent of the producer's order.
		subscription["clients"] = supported.compactMap { client -> [String: Any]? in
			guard case .record = access.quotaAccess(for: client),
				var record = clients.first(where: { $0["client"] as? String == client }) else { return nil }
			if var identity = record["identity"] as? [String: Any] {
				identity.removeValue(forKey: "current_until")
				record["identity"] = identity
			}
			return record
		}
		return subscription
	}

	private static func semanticObject(
		kind: AppGroupWidgetKind,
		root: [String: Any],
		subscription: Any,
		usage: [String: Any],
		presentation: [String: Any],
		snapshot: AppGroupDesktopSnapshotV1
	) -> [String: Any] {
		if kind == .quota {
			return ["schema_version": root["schema_version"] ?? NSNull(), "subscription": subscription]
		}
		let base: [String: Any] = [
			"schema_version": root["schema_version"] ?? NSNull(),
			"partial": root["partial"] ?? NSNull(),
		]
		let usage = semanticUsage(
			kind: kind, usage: usage, presentation: presentation, typedScopes: snapshot.usage.presentation.scopes
		)
		if kind == .magnitude {
			// Magnitude alone shows session counts, so a new summary batch (or
			// the same numbers turning stale) reloads only that kind. So does a
			// newer snapshot beside the same batch, which then shows its own time.
			let snapshotTime = DesktopTimestamp.date(from: snapshot.generatedAt)
			let summary = snapshot.sessionScopeSummary
			let retained: [Bool] = (summary?.items ?? []).map { item in
				guard summary?.stale == false, let time = DesktopTimestamp.date(from: item.generatedAt) else { return true }
				return WidgetSessionSummaryAge.isRetained(generatedAt: time, snapshotAt: snapshotTime)
			}
			return base.merging([
				"usage": usage,
				"session_scope_summary": root["session_scope_summary"] ?? NSNull(),
				"session_scope_retained": retained,
			]) { _, new in new }
		}
		return base.merging(["usage": usage]) { _, new in new }
	}

	/// What a card says about the source beside its figures: the time it was
	/// observed and, on magnitude and composition, the sessions still to be
	/// reconciled. These are the derived readings, as in the comparison. The raw
	/// state behind them changes with scans that leave the card as it is.
	private static func sourceDisclosure(kind: AppGroupWidgetKind, scope: DesktopUsageScopeV1) -> [String: Any] {
		var result = [String: Any]()
		if let observation = scope.widgetRetainedObservation { result["observed_at"] = observation }
		if kind == .magnitude || kind == .composition, scope.client == "opencode",
			let counts = WidgetReconciliationCounts(scope.reconciliation) {
			result["reconciliation"] = [
				"unavailable": counts.unavailable, "pending": counts.pending,
				"over_budget": scope.reconciliation?.isOverReadBudget == true,
			] as [String: Any]
		}
		return result
	}

	/// What a card says where it has no tokens to show: whether calls were made,
	/// and why it has no reading at all. Trust and rhythm take these from a period
	/// they do not show, so each is kept only while the card says it.
	private static func idleDisclosure(kind: AppGroupWidgetKind, scope: DesktopUsageScopeV1) -> [String: Any] {
		func totals(_ period: WidgetClientComparison.Period) -> DesktopPresentationTotalsV1? {
			guard scope.periods.available else { return nil }
			return scope.periods.items.first { $0.period == period.rawValue }?.totals
		}
		switch kind {
		case .magnitude, .composition:
			return ["calls": scope.periods.items.map { $0.totals.events > 0 }]
		case .trust:
			let today = totals(.today)
			if let today, today.tokens == 0, today.events == 0 { return ["no_activity": true] }
			guard scope.quality.available else { return ["has_periods": scope.periods.available] }
			let tiers = scope.quality.items.filter { $0.period == WidgetClientComparison.Period.today.rawValue && $0.provider == nil }
				.flatMap(\.tiers)
			guard tiers.allSatisfy({ $0.value.tokens == 0 }) else { return [:] }
			return ["calls": (today?.events ?? 0) > 0]
		case .rhythm:
			guard scope.rhythm.available else { return ["has_periods": scope.periods.available] }
			var result: [String: Any] = ["daily_calls": scope.daily.items.contains { $0.value.events > 0 }]
			if scope.rhythm.activeDays == 0 || scope.rhythm.intensities.allSatisfy({ $0 == 0 }) {
				result["calls"] = (totals(.thirtyDays)?.events ?? 0) > 0
			}
			return result
		case .quota, .clientComparison:
			return [:]
		}
	}

	private static func semanticUsage(
		kind: AppGroupWidgetKind,
		usage: [String: Any],
		presentation: [String: Any],
		typedScopes: [DesktopUsageScopeV1]
	) -> [String: Any] {
		let scopes = presentation["scopes"] as? [[String: Any]] ?? []
		let semanticScopes: [[String: Any]]
		switch kind {
		case .magnitude:
			semanticScopes = scopes.map { scope in
				var result = selected(scope, keys: ["client"])
				result["daily"] = familyView(scope["daily"]) {
					valueView($0, itemKeys: ["date"], valueKeys: ["tokens", "provider_cost", "cost_incomplete"])
				}
				result["periods"] = familyView(scope["periods"]) { item in
					let cost: Set<String> = ["provider_cost", "known_provider_cost", "pricing_complete"]
					var period = selected(item, keys: ["period", "cache_hit_share"])
					period["totals"] = selectedObject(item["totals"], keys: cost.union(["tokens", "sessions", "unpriced_components"]))
					period["average_per_day"] = selectedObject(item["average_per_day"], keys: ["provider_cost", "known_provider_cost"])
					if let rawPeak = item["peak"] as? [String: Any] {
						var peak = selected(rawPeak, keys: ["date"])
						peak["totals"] = selectedObject(rawPeak["totals"], keys: cost)
						period["peak"] = peak
					}
					return period
				}
				return result
			}
		case .composition:
			semanticScopes = scopes.map { scope in
				var result = selected(scope, keys: ["client"])
				result["periods"] = familyView(scope["periods"]) { item in
					var period = selected(item, keys: ["period"])
					period["totals"] = selectedObject(item["totals"], keys: [
						"tokens", "input_tokens", "output_tokens", "cached_read_tokens", "cache_write_tokens",
					])
					period["models"] = (item["models"] as? [[String: Any]] ?? []).map {
						valueView($0, itemKeys: ["client", "model", "provider_id", "model_id", "share"], valueKeys: ["tokens"])
					}
					return period
				}
				return result
			}
		case .trust:
			semanticScopes = scopes.map { scope in
				var result = selected(scope, keys: ["client"])
				result["quality"] = familyView(scope["quality"], period: "today") { item in
					var quality = selected(item, keys: ["period", "provider"])
					quality["tiers"] = (item["tiers"] as? [[String: Any]] ?? []).map {
						valueView($0, itemKeys: ["quality", "share"], valueKeys: ["tokens", "provider_cost", "cost_incomplete"])
					}
					return quality
				}
				result["pricing"] = familyView(scope["pricing"], period: "today") { item in
					var pricing = selected(item, keys: ["period", "priced_events", "unpriced_events", "unpriced_identifiers"])
					// Missing and empty additions have the same old presentation.
					if let mappings = item["mapped_identifiers"] as? [[String: Any]], !mappings.isEmpty {
						pricing["mapped_identifiers"] = mappings
					}
					if let reasons = item["unpriced_reasons"] as? [String: String], !reasons.isEmpty {
						pricing["unpriced_reasons"] = reasons
					}
					return pricing
				}
				return result
			}
		case .rhythm:
			semanticScopes = scopes.map { scope in
				// Preserve the hourly invalidation contract for the existing Rhythm card.
				var result = selected(scope, keys: ["client", "hourly"])
				result["daily"] = familyView(scope["daily"]) { valueView($0, itemKeys: ["date"], valueKeys: ["tokens"]) }
				result["rhythm"] = selectedObject(scope["rhythm"], keys: [
					"available", "intensities", "active_days", "busiest_day", "quietest_day",
				])
				return result
			}
		case .quota, .clientComparison:
			semanticScopes = []
		}

		var semanticPresentation: [String: Any] = [
			"available": presentation["available"] ?? NSNull(),
			"scopes": semanticScopes,
			"source": typedScopes.map { sourceDisclosure(kind: kind, scope: $0) },
			"idle": typedScopes.map { idleDisclosure(kind: kind, scope: $0) },
		]
		if kind == .composition {
			semanticPresentation["client_subtotals"] = familyView(presentation["client_subtotals"]) {
				valueView($0, itemKeys: ["client", "period"], valueKeys: ["provider_cost", "cost_incomplete"])
			}
		}
		return [
			"available": usage["available"] ?? NSNull(),
			"presentation": semanticPresentation,
		]
	}

	private static func selected(_ object: [String: Any], keys: Set<String>) -> [String: Any] {
		Dictionary(uniqueKeysWithValues: keys.compactMap { key in
			object[key].map { (key, $0) }
		})
	}

	private static func selectedObject(_ raw: Any?, keys: Set<String>) -> [String: Any] {
		selected(raw as? [String: Any] ?? [:], keys: keys)
	}

	private static func valueView(_ item: [String: Any], itemKeys: Set<String>, valueKeys: Set<String>) -> [String: Any] {
		var result = selected(item, keys: itemKeys)
		result["value"] = selectedObject(item["value"], keys: valueKeys)
		return result
	}

	private static func familyView(
		_ raw: Any?, period: String? = nil, projectItem: ([String: Any]) -> [String: Any]
	) -> [String: Any] {
		guard let family = raw as? [String: Any] else { return [:] }
		var result = selected(family, keys: ["available"])
		let items = family["items"] as? [[String: Any]] ?? []
		result["items"] = items.filter { period == nil || ($0["period"] as? String) == period }.map(projectItem)
		return result
	}
}

public enum WidgetSemanticProjectionError: Error, Equatable, Sendable {
	case invalidSnapshot
}
