import Foundation

public enum AppGroupWidgetKind: String, CaseIterable, Codable, Hashable, Sendable {
	case magnitude
	case composition
	case trust
	case rhythm
	case quota

	public var widgetKitKindIdentifier: String {
		"com.kitdine.agentdeck.widget.\(rawValue)"
	}
}

public struct WidgetSemanticProjection: Equatable, Sendable {
	private let values: [AppGroupWidgetKind: Data]
	/// Each quota client's sign-in deadline, in snapshot order. It is not shown:
	/// it only decides when a shown sign-in is withdrawn, and the timeline reads
	/// it from the file itself. `values` holds a placeholder in its place.
	private let signInDeadlines: [Date?]
	/// The deadlines a Widget timeline withdraws something at, by client.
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

		let quota = Self.quotaSemantics(root["subscription"])
		signInDeadlines = quota.deadlines
		shownSignInDeadlines = Dictionary(snapshot.subscription.clients.compactMap { client in
			client.shownSignInDeadline.map { (client.client, $0) }
		}, uniquingKeysWith: { first, _ in first })
		var projections = [AppGroupWidgetKind: Data]()
		for kind in AppGroupWidgetKind.allCases {
			let object = try Self.semanticObject(
				kind: kind,
				root: root,
				subscription: quota.subscription,
				usage: usage,
				presentation: presentation
			)
			projections[kind] = try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
		}
		values = projections
	}

	public func affectedKinds(comparedTo previous: WidgetSemanticProjection, at publicationTime: Date) -> Set<AppGroupWidgetKind> {
		var kinds = Set(AppGroupWidgetKind.allCases.filter { values[$0] != previous.values[$0] })
		// A local read renews the deadline on every beat. A later deadline alone
		// changes nothing on screen unless it brings an expired sign-in back.
		let sameSignIns = zip(previous.signInDeadlines, signInDeadlines).allSatisfy { old, new in
			guard let old, let new else { return old == new }
			return new >= old && (old > publicationTime) == (new > publicationTime)
		}
		if !sameSignIns { kinds.insert(.quota) }
		return kinds
	}

	private static func quotaSemantics(_ raw: Any?) -> (subscription: Any, deadlines: [Date?]) {
		guard var subscription = raw as? [String: Any], var clients = subscription["clients"] as? [[String: Any]] else {
			return (raw ?? NSNull(), [])
		}
		let selected = subscription.removeValue(forKey: "selected_clients") as? [String]
		if subscription["available"] as? Bool == true, subscription["reading"] as? Bool == true {
			let visibleClients = Set(clients.compactMap { $0["client"] as? String })
			subscription["selection"] = DesktopSubscriptionClientV1.supportedClients.map { client in
				if let selected { return selected.contains(client) ? "selected" : "unselected" }
				return visibleClients.contains(client) ? "selected" : "unknown"
			}
		}
		// Anything that is not a timestamp stays in the projection as it is.
		let deadlines = clients.indices.map { index -> Date? in
			guard var identity = clients[index]["identity"] as? [String: Any],
				let deadline = (identity["current_until"] as? String).flatMap(AppGroupQuotaClient.timestamp) else { return nil }
			identity["current_until"] = "deadline"
			clients[index]["identity"] = identity
			return deadline
		}
		subscription["clients"] = clients
		return (subscription, deadlines)
	}

	private static func semanticObject(
		kind: AppGroupWidgetKind,
		root: [String: Any],
		subscription: Any,
		usage: [String: Any],
		presentation: [String: Any]
	) throws -> [String: Any] {
		let base: [String: Any] = [
			"schema_version": root["schema_version"] ?? NSNull(),
			"partial": root["partial"] ?? NSNull(),
		]
		if kind == .quota {
			return base.merging(["subscription": subscription]) { _, new in new }
		}

		if kind == .magnitude {
			// Magnitude alone shows session counts, so a new summary batch (or
			// the same numbers turning stale) reloads only that kind.
			return base.merging([
				"usage": try semanticUsage(kind: kind, usage: usage, presentation: presentation),
				"session_scope_summary": root["session_scope_summary"] ?? NSNull(),
			]) { _, new in new }
		}
		return base.merging(["usage": try semanticUsage(kind: kind, usage: usage, presentation: presentation)]) { _, new in new }
	}

	private static func semanticUsage(
		kind: AppGroupWidgetKind,
		usage: [String: Any],
		presentation: [String: Any]
	) throws -> [String: Any] {
		let scopes = presentation["scopes"] as? [[String: Any]] ?? []
		let semanticScopes: [[String: Any]]
		switch kind {
		case .magnitude:
			semanticScopes = scopes.map { scope in
				var result = selected(scope, keys: ["client", "daily"])
				result["periods"] = periodView(scope["periods"], itemKeys: ["period", "totals", "average_per_day", "peak", "cache_hit_share"])
				return result
			}
		case .composition:
			semanticScopes = scopes.map { scope in
				var result = selected(scope, keys: ["client"])
				result["periods"] = periodView(scope["periods"], itemKeys: ["period", "models", "totals"])
				return result
			}
		case .trust:
			semanticScopes = scopes.map { selected($0, keys: ["client", "quality", "pricing"]) }
		case .rhythm:
			semanticScopes = scopes.map { selected($0, keys: ["client", "daily", "hourly", "rhythm"]) }
		case .quota:
			semanticScopes = []
		}

		var semanticPresentation: [String: Any] = [
			"available": presentation["available"] ?? NSNull(),
			"scopes": semanticScopes,
		]
		if kind == .composition {
			semanticPresentation["client_subtotals"] = presentation["client_subtotals"] ?? NSNull()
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

	private static func periodView(_ raw: Any?, itemKeys: Set<String>) -> [String: Any] {
		guard let periods = raw as? [String: Any] else { return [:] }
		var result = selected(periods, keys: ["available"])
		result["items"] = (periods["items"] as? [[String: Any]] ?? []).map {
			selected($0, keys: itemKeys)
		}
		return result
	}
}

public enum WidgetSemanticProjectionError: Error, Equatable, Sendable {
	case invalidSnapshot
}
