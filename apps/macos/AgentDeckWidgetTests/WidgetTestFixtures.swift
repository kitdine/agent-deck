import CryptoKit
import Foundation
import XCTest

/// A fixture that the project copies into the test bundle.
func widgetEnvelopeFixture(_ name: String) throws -> DesktopWireEnvelopeV1 {
	let bundle = Bundle(for: WidgetFixtureBundleMarker.self)
	let url = try XCTUnwrap(bundle.url(forResource: name, withExtension: "json"), "\(name).json is not a resource of the test bundle")
	return try decodeDesktopWireEnvelopeV1(Data(contentsOf: url))
}

func widgetFixture(_ name: String) throws -> WidgetDesktopSnapshotV1 {
	let envelope = try widgetEnvelopeFixture(name)
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONEncoder().encode(AppGroupDesktopSnapshotV1(envelope: envelope))
	)
}

func snapshotWithoutClient(_ snapshot: WidgetDesktopSnapshotV1, client: String) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var usage = try XCTUnwrap(object["usage"] as? [String: Any])
	var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
	let scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
	presentation["scopes"] = scopes.filter { ($0["client"] as? String) != client }
	usage["presentation"] = presentation
	object["usage"] = usage
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONSerialization.data(withJSONObject: object)
	)
}

func snapshotWithEmptyToday(_ snapshot: WidgetDesktopSnapshotV1, client: String) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var usage = try XCTUnwrap(object["usage"] as? [String: Any])
	var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
	var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
	let index = try XCTUnwrap(scopes.firstIndex { ($0["client"] as? String) == client })
	var periods = try XCTUnwrap(scopes[index]["periods"] as? [String: Any])
	var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
	let today = try XCTUnwrap(items.firstIndex { ($0["period"] as? String) == "today" })
	var totals = try XCTUnwrap(items[today]["totals"] as? [String: Any])
	for key in ["tokens", "input_tokens", "output_tokens", "cached_read_tokens", "cache_write_tokens", "events", "sessions"] {
		totals[key] = 0
	}
	items[today]["totals"] = totals
	periods["items"] = items
	scopes[index]["periods"] = periods
	presentation["scopes"] = scopes
	usage["presentation"] = presentation
	object["usage"] = usage
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONSerialization.data(withJSONObject: object)
	)
}

func snapshotWithPartial(_ snapshot: WidgetDesktopSnapshotV1) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	object["partial"] = true
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONSerialization.data(withJSONObject: object)
	)
}

/// Sets both the client-level observed_at and, matching the real wire
/// (BuildSubscription stamps every window from the same probe cycle with the
/// same instant in the ordinary case), each of that client's windows' own
/// observed_at -- quotaFooterReadingTime reads from the windows actually
/// displayed, not the client-level aggregate.
func snapshotWithQuotaObservedAt(_ snapshot: WidgetDesktopSnapshotV1, values: [String: String]) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
	var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
	for index in clients.indices {
		guard let client = clients[index]["client"] as? String, let value = values[client] else { continue }
		clients[index]["observed_at"] = value
		if var windows = clients[index]["windows"] as? [[String: Any]] {
			for windowIndex in windows.indices {
				windows[windowIndex]["observed_at"] = value
			}
			clients[index]["windows"] = windows
		}
	}
	subscription["clients"] = clients
	object["subscription"] = subscription
	return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
}

/// Sets one client's own `stale` flag, leaving every other field (including
/// the snapshot-wide generatedAt) untouched -- for proving the quota
/// qualifier derives from this producer-computed flag rather than the
/// generic snapshot-age ladder.
func snapshotWithQuotaStale(_ snapshot: WidgetDesktopSnapshotV1, client: String, stale: Bool) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
	var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
	let clientIndex = try XCTUnwrap(clients.firstIndex { ($0["client"] as? String) == client })
	clients[clientIndex]["stale"] = stale
	subscription["clients"] = clients
	object["subscription"] = subscription
	return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
}

/// Sets one specific window's own observed_at, leaving the client-level
/// aggregate and every other window untouched -- for exercising the mixed-age
/// case a partial update leaves behind.
func snapshotWithWindowObservedAt(_ snapshot: WidgetDesktopSnapshotV1, client: String, windowKey: String, value: String) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
	var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
	let clientIndex = try XCTUnwrap(clients.firstIndex { ($0["client"] as? String) == client })
	var windows = try XCTUnwrap(clients[clientIndex]["windows"] as? [[String: Any]])
	let windowIndex = try XCTUnwrap(windows.firstIndex { ($0["key"] as? String) == windowKey })
	windows[windowIndex]["observed_at"] = value
	clients[clientIndex]["windows"] = windows
	subscription["clients"] = clients
	object["subscription"] = subscription
	return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
}

/// Every client with reading off: no windows, and failure == probe_disabled,
/// matching the desktop wire's real shape for that state (subscription.go).
func snapshotWithQuotaReadingOff(_ snapshot: WidgetDesktopSnapshotV1) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
	var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
	for index in clients.indices {
		clients[index]["windows"] = []
		clients[index]["failure"] = "probe_disabled"
		clients[index]["tightest_window_key"] = NSNull()
	}
	subscription["clients"] = clients
	object["subscription"] = subscription
	return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
}

func snapshotWithPricedToday(_ snapshot: WidgetDesktopSnapshotV1, client: String) throws -> WidgetDesktopSnapshotV1 {
	try editingScope(of: snapshot, client: client) { scope in
		var quality = try XCTUnwrap(scope["quality"] as? [String: Any])
		var qualityItems = try XCTUnwrap(quality["items"] as? [[String: Any]])
		let aggregate = try XCTUnwrap(qualityItems.firstIndex {
			($0["period"] as? String) == "today" && ($0["provider"] == nil || $0["provider"] is NSNull)
		})
		var tiers = try XCTUnwrap(qualityItems[aggregate]["tiers"] as? [[String: Any]])
		let shares = ["determinable": "62.50", "inferred": "25.00", "unattributed": "12.50"]
		let costs = ["determinable": "1.250000000", "inferred": "0.500000000", "unattributed": "0.250000000"]
		for position in tiers.indices {
			let name = try XCTUnwrap(tiers[position]["quality"] as? String)
			tiers[position]["share"] = try XCTUnwrap(shares[name])
			var value = try XCTUnwrap(tiers[position]["value"] as? [String: Any])
			value["provider_cost"] = try XCTUnwrap(costs[name])
			value["cost_incomplete"] = false
			tiers[position]["value"] = value
		}
		qualityItems[aggregate]["tiers"] = tiers
		quality["items"] = qualityItems
		scope["quality"] = quality
		try setTodayPricing(in: &scope, coverage: "100.00", unpriced: [])
	}
}

func snapshotWithUnpricedToday(_ snapshot: WidgetDesktopSnapshotV1, client: String) throws -> WidgetDesktopSnapshotV1 {
	try editingScope(of: snapshot, client: client) { scope in
		try setTodayPricing(in: &scope, coverage: "0.00", unpriced: ["claude/claude-sonnet-5", "codex/gpt-5"])
	}
}

private func setTodayPricing(in scope: inout [String: Any], coverage: String, unpriced: [String]) throws {
	var pricing = try XCTUnwrap(scope["pricing"] as? [String: Any])
	var items = try XCTUnwrap(pricing["items"] as? [[String: Any]])
	let today = try XCTUnwrap(items.firstIndex { ($0["period"] as? String) == "today" })
	let events = try XCTUnwrap(items[today]["priced_events"] as? Int) + XCTUnwrap(items[today]["unpriced_events"] as? Int)
	items[today]["priced_events"] = unpriced.isEmpty ? events : 0
	items[today]["unpriced_events"] = unpriced.isEmpty ? 0 : events
	items[today]["coverage"] = coverage
	items[today]["unpriced_identifiers"] = unpriced
	pricing["items"] = items
	scope["pricing"] = pricing
}

private func editingScope(
	of snapshot: WidgetDesktopSnapshotV1, client: String, _ edit: (inout [String: Any]) throws -> Void
) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var usage = try XCTUnwrap(object["usage"] as? [String: Any])
	var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
	var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
	let index = try XCTUnwrap(scopes.firstIndex { ($0["client"] as? String) == client })
	try edit(&scopes[index])
	presentation["scopes"] = scopes
	usage["presentation"] = presentation
	object["usage"] = usage
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONSerialization.data(withJSONObject: object)
	)
}

func snapshotWithModels(
	_ snapshot: WidgetDesktopSnapshotV1,
	modelsByScopeAndPeriod: [String: [String: [(client: String?, model: String, tokens: Int64, share: String)]]]
) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var usage = try XCTUnwrap(object["usage"] as? [String: Any])
	var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
	var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
	for scopeIndex in scopes.indices {
		guard let client = scopes[scopeIndex]["client"] as? String,
			let byPeriod = modelsByScopeAndPeriod[client]
		else { continue }
		var periods = try XCTUnwrap(scopes[scopeIndex]["periods"] as? [String: Any])
		var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
		for periodIndex in items.indices {
			guard let periodName = items[periodIndex]["period"] as? String,
				let entries = byPeriod[periodName]
			else { continue }
			let totalTokens = entries.reduce(Int64(0)) { $0 + $1.tokens }
			if var totals = items[periodIndex]["totals"] as? [String: Any] {
				totals["tokens"] = totalTokens
				items[periodIndex]["totals"] = totals
			}
			items[periodIndex]["models"] = entries.map { entry in
				[
					"client": entry.client ?? NSNull(),
					"model": entry.model,
					"value": [
						"tokens": entry.tokens,
						"events": Int64(1),
						"provider_cost": String(format: "%.6f", Double(entry.tokens) / 1_000),
						"cost_incomplete": false,
					] as [String: Any],
					"share": entry.share,
				] as [String: Any]
			}
		}
		periods["items"] = items
		scopes[scopeIndex]["periods"] = periods
	}
	presentation["scopes"] = scopes
	usage["presentation"] = presentation
	object["usage"] = usage
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONSerialization.data(withJSONObject: object)
	)
}

private final class WidgetFixtureBundleMarker {}

func identityWidgetFixture(_ edit: (inout [[String: Any]]) -> Void = { _ in }) throws -> WidgetDesktopSnapshotV1 {
	let original = try widgetFixture("snapshot-complete")
	var root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? [String: Any])
	var sub = try XCTUnwrap(root["subscription"] as? [String: Any])
	var clients = try XCTUnwrap(sub["clients"] as? [[String: Any]])
	for i in clients.indices {
		clients[i]["identity"] = [
			"state": "identified", "freshness": "current", "current_until": "2026-08-13T10:00:30Z",
			"email_masked": "a***e@\(String(repeating: "long.", count: 20))example.test",
		]
	}
	edit(&clients)
	sub["clients"] = clients
	root["subscription"] = sub
	return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: root))
}

/// Parts of one scope+period's totals: (tokens, input, output, cacheRead, cacheWrite).
typealias WidgetTokenParts = (tokens: Int64, input: Int64, output: Int64, cacheRead: Int64, cacheWrite: Int64)

func snapshotWithTokenParts(_ snapshot: WidgetDesktopSnapshotV1, _ overrides: [String: [String: WidgetTokenParts]]) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var usage = try XCTUnwrap(object["usage"] as? [String: Any])
	var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
	var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
	for (client, periods) in overrides {
		let index = try XCTUnwrap(scopes.firstIndex { ($0["client"] as? String) == client })
		var scopePeriods = try XCTUnwrap(scopes[index]["periods"] as? [String: Any])
		var items = try XCTUnwrap(scopePeriods["items"] as? [[String: Any]])
		for (period, parts) in periods {
			let at = try XCTUnwrap(items.firstIndex { ($0["period"] as? String) == period })
			var totals = try XCTUnwrap(items[at]["totals"] as? [String: Any])
			totals["tokens"] = parts.tokens
			totals["input_tokens"] = parts.input
			totals["output_tokens"] = parts.output
			totals["cached_read_tokens"] = parts.cacheRead
			totals["cache_write_tokens"] = parts.cacheWrite
			items[at]["totals"] = totals
		}
		scopePeriods["items"] = items
		scopes[index]["periods"] = scopePeriods
	}
	presentation["scopes"] = scopes
	usage["presentation"] = presentation
	object["usage"] = usage
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONSerialization.data(withJSONObject: object)
	)
}

func snapshotWithUnavailablePeriods(_ snapshot: WidgetDesktopSnapshotV1, client: String) throws -> WidgetDesktopSnapshotV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
	var usage = try XCTUnwrap(object["usage"] as? [String: Any])
	var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
	var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
	let index = try XCTUnwrap(scopes.firstIndex { ($0["client"] as? String) == client })
	var periods = try XCTUnwrap(scopes[index]["periods"] as? [String: Any])
	periods["available"] = false
	scopes[index]["periods"] = periods
	presentation["scopes"] = scopes
	usage["presentation"] = presentation
	object["usage"] = usage
	return try JSONDecoder().decode(
		WidgetDesktopSnapshotV1.self,
		from: JSONSerialization.data(withJSONObject: object)
	)
}

func quotaIntent(_ primary: QuotaWidgetClient? = nil, _ secondary: QuotaWidgetSecondaryClient? = nil) -> QuotaWidgetIntent {
	let intent = QuotaWidgetIntent()
	intent.client = primary
	intent.secondClient = secondary
	return intent
}

/// The producer's versioned Antigravity quota specimen alongside the legacy
/// peers. Tests can change one slot of the same App Group wire at a time.
func antigravityWidgetFixture(
	selected: [String]? = ["codex", "claude", "antigravity"],
	reading: Bool = true,
	edit: (inout [[String: Any]]) throws -> Void = { _ in }
) throws -> WidgetDesktopSnapshotV1 {
	let specimenURL = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
		.appendingPathComponent("../../../desktop/fixtures/v1/subscription-antigravity.json").standardizedFileURL
	let specimen = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: Data(contentsOf: specimenURL))
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(widgetFixture("snapshot-complete"))) as? [String: Any])
	var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
	var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
	let agy = try JSONSerialization.jsonObject(with: JSONEncoder().encode(AppGroupSubscriptionV1(specimen))) as? [String: Any]
	clients += try XCTUnwrap(agy?["clients"] as? [[String: Any]])
	try edit(&clients)
	subscription["selected_clients"] = selected
	subscription["reading"] = reading
	subscription["clients"] = clients
	object["subscription"] = subscription
	return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
}

/// The App Group file the v0.10.0 host writes, byte for byte. Its sources at tag
/// v0.10.0 (DesktopWire, AppGroupSnapshotStore, AppGroupSnapshotBytes and
/// WidgetSessionScopeBatch) were compiled together with this program and given
/// that tag's synthetic desktop/fixtures/v1/snapshot-complete.json:
///
///     let published = ISO8601DateFormatter().date(from: "2026-08-13T10:00:05Z")!
///     let summaries = AppGroupSessionScopeSummarySetV1(stale: false, reason: nil, items: [
///         .init(scope: .work, count: 4, unknownCount: 1, client: "all", period: "today",
///               publicationID: "v0.10.0-fixture", generatedAt: "2026-08-13T10:00:02Z"),
///         .init(scope: .work, count: 3, unknownCount: nil, client: "codex", period: "7d",
///               publicationID: "v0.10.0-fixture", generatedAt: "2026-08-13T10:00:02Z"),
///     ])
///     try AppGroupSnapshotStore(directoryURL: directory).write(
///         AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(input),
///                                   sessionScopeSummary: summaries, publicationTime: published),
///         publicationTime: published)
///
/// It stands for data already on a user's Mac, so it is never regenerated from
/// newer code: a reader that cannot take it is the defect. The digest says so.
func v0100PublishedSnapshotFile() throws -> Data {
	let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
		.appendingPathComponent("Fixtures/desktop-snapshot-v0.10.0.json")
	// The repository ends every text file with a newline; the store wrote none.
	let data = try Data(contentsOf: url).dropLast()
	XCTAssertEqual(
		SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined(),
		"038cd2be037e733fbff67f99a0b4c62dc42e032a00c304d8e4d9e61361141041",
		"the v0.10.0 snapshot must stay exactly as v0.10.0 wrote it"
	)
	return Data(data)
}
