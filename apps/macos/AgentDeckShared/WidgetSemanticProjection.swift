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
	private let showsUsage: Bool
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

		let subscription = snapshot.subscription
		let quota = try Self.quotaSemantics(subscription)
		generatedAt = DesktopTimestamp.date(from: snapshot.generatedAt)
		showsUsage = snapshot.usage.available && snapshot.usage.presentation.available && !snapshot.usage.presentation.scopes.isEmpty
		// A published login stands until it is replaced or withdrawn, so only a
		// legacy section has a deadline to deliver ahead of.
		let legacy = if case .legacy = subscription.origin.kind { true } else { false }
		shownSignInDeadlines = !legacy ? [:] : Dictionary(uniqueKeysWithValues: DesktopSubscriptionClientV1.supportedClients.compactMap { client in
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
				presentation: presentation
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
		// within one age band needs no reload.
		if WidgetUsageAge(generatedAt: generatedAt, now: publicationTime)
			!= WidgetUsageAge(generatedAt: previous.generatedAt, now: publicationTime) {
			kinds.insert(.clientComparison)
			if showsUsage || previous.showsUsage { kinds.formUnion([.magnitude, .composition, .trust, .rhythm]) }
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

	/// Whether the quota Widget would show something else.
	static func quotaChanged(from old: AppGroupSubscriptionV1?, to new: AppGroupSubscriptionV1?) throws -> Bool {
		func value(_ subscription: AppGroupSubscriptionV1?) throws -> Data {
			try JSONSerialization.data(withJSONObject: subscription.map(quotaSemantics) ?? NSNull(), options: [.sortedKeys, .fragmentsAllowed])
		}
		return try value(old) != value(new)
	}

	private static func quotaSemantics(_ access: AppGroupSubscriptionV1) throws -> Any {
		let raw = try JSONSerialization.jsonObject(with: JSONEncoder().encode(access))
		guard var subscription = raw as? [String: Any], let clients = subscription["clients"] as? [[String: Any]] else {
			return raw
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
		presentation: [String: Any]
	) -> [String: Any] {
		if kind == .quota {
			return ["schema_version": root["schema_version"] ?? NSNull(), "subscription": subscription]
		}
		let base: [String: Any] = [
			"schema_version": root["schema_version"] ?? NSNull(),
			"partial": root["partial"] ?? NSNull(),
		]
		let usage = semanticUsage(kind: kind, usage: usage, presentation: presentation)
		if kind == .magnitude {
			// Magnitude alone shows session counts, so a new summary batch (or
			// the same numbers turning stale) reloads only that kind.
			return base.merging([
				"usage": usage,
				"session_scope_summary": root["session_scope_summary"] ?? NSNull(),
			]) { _, new in new }
		}
		return base.merging(["usage": usage]) { _, new in new }
	}

	private static func semanticUsage(
		kind: AppGroupWidgetKind,
		usage: [String: Any],
		presentation: [String: Any]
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
						valueView($0, itemKeys: ["client", "model", "share"], valueKeys: ["tokens"])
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
