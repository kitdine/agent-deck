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
		shownSignInDeadlines = Dictionary(uniqueKeysWithValues: DesktopSubscriptionClientV1.supportedClients.compactMap { client in
			guard case let .record(record) = snapshot.subscription.quotaAccess(for: client),
				let deadline = record.shownSignInDeadline else { return nil }
			return (client, deadline)
		})

		var projections = [AppGroupWidgetKind: Data]()
		for kind in AppGroupWidgetKind.allCases {
			let object = try Self.semanticObject(
				kind: kind,
				root: root,
				subscription: quota,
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
