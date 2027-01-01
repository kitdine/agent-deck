import Foundation
import XCTest
@testable import AgentDeckShared

final class AppGroupSnapshotStoreTests: XCTestCase {
	func testAtomicStorePersistsOnlyWidgetSafeProjection() throws {
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)

		let projection = AppGroupDesktopSnapshotV1(envelope: envelope)
		try store.write(projection)

		XCTAssertEqual(try store.read(), projection)
		let encoded = try String(contentsOf: store.snapshotURL, encoding: .utf8)
		XCTAssertFalse(encoded.contains("session_id"))
		XCTAssertFalse(encoded.contains("session-1"))
		XCTAssertFalse(encoded.contains("recovery_command"))
		XCTAssertFalse(encoded.contains("credential"))
		XCTAssertEqual(projection.nextRefreshAt, "2026-08-13T10:01:00Z")
		XCTAssertEqual(projection.usage.presentation.scopes.map(\.client), ["all", "codex", "claude", "antigravity"])
		XCTAssertEqual(
			projection.usage.presentation.scopes.first?.periods.items.map(\.period),
			["today", "7d", "30d"]
		)
		XCTAssertFalse(encoded.contains("projects"))
	}

	func testWidgetProjectionPreservesCLIWireValuesAcrossCoverageStates() throws {
		let complete = try desktopFixtureData("snapshot-complete.json")
		let wires = try [
			("complete", complete),
			("unpriced", unpricedUsage(complete)),
			("empty client", desktopFixtureData("snapshot-empty-client.json")),
			("schema ahead", desktopFixtureData("snapshot-schema-ahead.json"))
		]
		for (name, wire) in wires {
			let envelope = try decodeDesktopWireEnvelopeV1(wire)
			let widget = AppGroupDesktopSnapshotV1(envelope: envelope)
			XCTAssertEqual(widget.partial, envelope.partial, name)
			XCTAssertEqual(widget.usage.available, envelope.data.usage.available, name)
			XCTAssertEqual(widget.usage.tokens, envelope.data.usage.tokens, name)
			XCTAssertEqual(widget.usage.counts, envelope.data.usage.counts, name)
			XCTAssertEqual(widget.usage.providerCost, envelope.data.usage.providerCost, name)
			XCTAssertEqual(widget.usage.catalogBaseCost, envelope.data.usage.catalogBaseCost, name)
			XCTAssertEqual(widget.usage.pricingComplete, envelope.data.usage.pricingComplete, name)
			XCTAssertEqual(widget.usage.presentation, envelope.data.usage.presentation, name)
			let expected = envelope.data.subscription
			let legacy = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from:
				JSONSerialization.data(withJSONObject: legacySubscription(widget.subscription)))
			XCTAssertEqual(legacy.selectedClients, expected.selectedClients, name)
			XCTAssertEqual(legacy.reading, expected.reading, name)
			XCTAssertEqual(legacy.available, expected.available, name)
			XCTAssertEqual(legacy.clients.map(\.client), expected.clients.map(\.client), name)
			for (projected, source) in zip(legacy.clients, expected.clients) {
				XCTAssertEqual(projected.windows.map(\.usedPercent), source.windows.map(\.usedPercent), name)
				XCTAssertEqual(projected.windows.map(\.source), source.windows.map(\.source), name)
				XCTAssertEqual(projected.failure, source.failure, name)
				XCTAssertEqual(projected.tightestWindowKey, source.tightestWindowKey, name)
				XCTAssertNil(projected.resetAllowance, name)
			}
		}
	}

	func testAntigravityAppGroupFiltersPrivateQuotaAndKeepsSelectionStates() throws {
		typealias Object = [String: Any]
		let fixture = try desktopFixtureData("subscription-antigravity.json")
		var subscription = try XCTUnwrap(JSONSerialization.jsonObject(with: fixture) as? Object)
		XCTAssertEqual((subscription["projection"] as? Object)?["boot"] as? String, "fixture-boot")
		var clients = try XCTUnwrap(subscription["clients"] as? [Object])
		var windows = try XCTUnwrap(clients[0]["windows"] as? [Object])
		windows[0]["shared"] = true
		clients[0]["windows"] = windows
		clients[0]["credits_reported"] = true
		clients[0]["credits_source"] = "antigravity_credits"
		clients[0]["failure_detail"] = "shape_invalid"
		subscription["clients"] = clients
		let decoder = JSONDecoder()
		let encoder = JSONEncoder()
		let upstream = try decoder.decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: subscription))
		XCTAssertEqual(upstream.clients[0].windows[0].poolKey, "synthetic-private-pool")
		XCTAssertEqual(upstream.clients[0].windows[0].precisionPP, 0.125)
		XCTAssertEqual(upstream.clients[0].creditsReported, true)
		let output = try encoder.encode(AppGroupSubscriptionV1(upstream))
		let stored = try decoder.decode(AppGroupSubscriptionV1.self, from: output)
		XCTAssertEqual(stored.selectedClients, ["antigravity"])
		XCTAssertEqual(stored.clients[0].windows.map(\.key), upstream.clients[0].windows.map(\.key))
		XCTAssertEqual(stored.clients[0].windows.map(\.usedPercent), [nil, 0])
		XCTAssertEqual(stored.clients[0].windows.map(\.shared), [true, false])
		XCTAssertEqual(stored.clients[0].windows.map(\.observedAt), ["2026-08-13T09:58:00Z", "2026-08-13T10:00:00Z"])
		let raw = String(decoding: output, as: UTF8.self)
		for forbidden in ["remaining_amount", "pool_key", "precision_pp", "synthetic-private-pool", "credits_reported", "antigravity_credits", "failure_detail", "fixture-boot"] {
			XCTAssertFalse(raw.contains(forbidden), forbidden)
		}
		for selection in [nil, [], ["antigravity"]] as [[String]?] {
			let off = DesktopSubscriptionSnapshotV1(available: true, reading: false, clients: [], selectedClients: selection)
			let roundTrip = try decoder.decode(AppGroupSubscriptionV1.self, from: encoder.encode(AppGroupSubscriptionV1(off)))
			XCTAssertEqual(roundTrip.selectedClients, selection)
			XCTAssertFalse(roundTrip.reading)
		}
	}

	func testLegacySharedWindowsUseOnlyTheirOwnClientKeys() throws {
		let windows = Data(#"[{"key":"codex","used_percent":12},{"key":"five_hour","used_percent":0},{"key":"seven_day","used_percent":null,"shared":false}]"#.utf8)
		let values = try JSONDecoder().decode([AppGroupQuotaWindow].self, from: windows)
		XCTAssertEqual(values.map { $0.isShared(for: "codex") }, [true, false, false])
		XCTAssertEqual(values.map { $0.isShared(for: "claude") }, [false, true, false])
		XCTAssertEqual(values.map { $0.isShared(for: "antigravity") }, [false, false, false])
	}

	func testSelectedClientsChangesOnlyQuotaWidgetSemantics() throws {
		let page = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let legacy = page.replacingSubscription(.init(available: true, clients: []))
		let selected = page.replacingSubscription(.init(available: true, clients: [], selectedClients: ["antigravity"]))
		let empty = page.replacingSubscription(.init(available: true, clients: [], selectedClients: []))
		let samples = try [legacy, selected, empty].map { try WidgetSemanticProjection(snapshot: .init(envelope: $0)) }
		XCTAssertEqual(samples[1].affectedKinds(comparedTo: samples[0], at: .now), [.quota])
		XCTAssertEqual(samples[2].affectedKinds(comparedTo: samples[1], at: .now), [.quota])
	}

	private func unpricedUsage(_ wire: Data) throws -> Data {
		typealias Object = [String: Any]
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: wire) as? Object)
		var data = try XCTUnwrap(root["data"] as? Object)
		var usage = try XCTUnwrap(data["usage"] as? Object)
		var presentation = try XCTUnwrap(usage["presentation"] as? Object)
		var scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
		for scope in scopes.indices {
			var pricing = try XCTUnwrap(scopes[scope]["pricing"] as? Object)
			var items = try XCTUnwrap(pricing["items"] as? [Object])
			for item in items.indices {
				items[item]["unpriced_events"] = items[item]["priced_events"]
				items[item]["priced_events"] = 0
				items[item]["coverage"] = "0.00"
				items[item]["unpriced_identifiers"] = ["codex/gpt-5"]
			}
			pricing["items"] = items
			scopes[scope]["pricing"] = pricing
		}
		presentation["scopes"] = scopes
		usage["presentation"] = presentation
		usage["pricing_complete"] = false
		data["usage"] = usage
		root["data"] = data

		let unpriced = try JSONSerialization.data(withJSONObject: root)
		let decoded = try decodeDesktopWireEnvelopeV1(unpriced).data.usage
		XCTAssertTrue(decoded.available)
		XCTAssertFalse(decoded.pricingComplete)
		let today = try XCTUnwrap(decoded.presentation.scopes.first?.pricing.items.first)
		XCTAssertGreaterThan(today.unpricedEvents, 0)
		XCTAssertFalse(today.unpricedIdentifiers.isEmpty)
		return unpriced
	}

	private func legacySubscription(_ stored: AppGroupSubscriptionV1) throws -> [String: Any] {
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(stored)) as? [String: Any])
		let clients = try XCTUnwrap(object["clients"] as? [[String: Any]])
		object["clients"] = clients.map { $0.filter { !["identity", "plan_display", "quota_context"].contains($0.key) } }
		return object
	}

	func testLegacyPlanAndReasonSurviveAnAppGroupFileRoundTrip() throws {
		typealias Object = [String: Any]
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")) as? Object)
		var data = try XCTUnwrap(root["data"] as? Object)
		var subscription = try XCTUnwrap(data["subscription"] as? Object)
		var clients = try XCTUnwrap(subscription["clients"] as? [Object])
		let codexIndex = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "codex" })
		let claudeIndex = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "claude" })
		clients[codexIndex]["plan"] = "prolite"
		clients[codexIndex]["plan_reason"] = NSNull()
		clients[claudeIndex]["plan"] = NSNull()
		clients[claudeIndex]["plan_reason"] = "not_reported"
		subscription["clients"] = clients
		data["subscription"] = subscription
		root["data"] = data
		let envelope = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: root))
		// Use the pre-plan_display subscription so a new short name cannot satisfy this check.
		let legacy = envelope.replacingSubscription(envelope.data.subscription.legacyWidgetSubscription)
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		try store.write(AppGroupDesktopSnapshotV1(envelope: legacy))
		let stored = try store.read().subscription.clients
		let codex = try XCTUnwrap(stored.first { $0.client == "codex" })
		let claude = try XCTUnwrap(stored.first { $0.client == "claude" })
		XCTAssertEqual(codex.plan, "prolite")
		XCTAssertNil(codex.planReason)
		XCTAssertNil(claude.plan)
		XCTAssertEqual(claude.planReason, .notReported)
		XCTAssertEqual(codex.planDisplay, .absent)
	}

	func testSubscriptionStorageWhitelistsNewMembersWithoutLosingLegacyQuota() throws {
		typealias Object = [String: Any]
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")) as? Object)
		var payload = try XCTUnwrap(root["data"] as? Object)
		var sub = try XCTUnwrap(payload["subscription"] as? Object)
		var records = try XCTUnwrap(sub["clients"] as? [Object])
		let i = try XCTUnwrap(records.firstIndex { $0["client"] as? String == "claude" })
		var identity = try XCTUnwrap(records[i]["identity"] as? Object)
		identity["state"] = "identified"
		identity["freshness"] = "current"
		identity["current_until"] = "2026-08-13T10:02:00Z"
		identity["email_masked"] = "a***e@example.test"
		identity["organization_name"] = "forbidden-workspace-sentinel"
		identity["quota_association"] = "confirmed"
		identity["plan_display"] = records[0]["plan_display"]
		records[i]["identity"] = identity
		records[i]["quota_context"] = ["reason": "signed_out", "invalidated_at": "forbidden-context-time"]
		records[i]["failure_detail"] = "missing_line"
		records[i].removeValue(forKey: "plan_display")
		sub["clients"] = records
		payload["subscription"] = sub
		root["data"] = payload
		let source = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: root))
		let input = source.data.subscription
		XCTAssertNotNil(input.projection.value?.revision)
		XCTAssertEqual(input.clients[i].identity.value?.organizationName.value, "forbidden-workspace-sentinel")
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let publication = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		try store.write(AppGroupDesktopSnapshotV1(envelope: source, publicationTime: publication), publicationTime: publication)
		let data = try Data(contentsOf: store.snapshotURL)
		let file = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? Object)
		let output = try XCTUnwrap(file["subscription"] as? Object)
		XCTAssertEqual(Set(output.keys), ["available", "reading", "clients", "selected_clients"])
		XCTAssertEqual(output["selected_clients"] as? [String], ["codex", "claude"])
		let clients = try XCTUnwrap(output["clients"] as? [Object])
		let id = try XCTUnwrap(clients[i]["identity"] as? Object)
		// claude-local-quota A13: Claude's quota_association is stored like Codex's.
		let allowed: Set<String> = ["state", "freshness", "current_until", "email_masked", "quota_association", "plan_display"]
		// Negative control: the same allowlist must reject the richer upstream object.
		XCTAssertTrue(Set(identity.keys).subtracting(allowed).contains("organization_name"))
		XCTAssertEqual(Set(id.keys), allowed.subtracting(["plan_display"]), "discarded quota keeps no sign-in plan")
		XCTAssertEqual(id["quota_association"] as? String, "confirmed")
		// The same sign-in beside live quota keeps the plan, as its state and short name only.
		records[i]["quota_context"] = NSNull()
		sub["clients"] = records
		payload["subscription"] = sub
		root["data"] = payload
		let live = AppGroupDesktopSnapshotV1(envelope: try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: root)), publicationTime: publication)
		let liveSubscription = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(live.subscription)) as? Object)
		let liveID = try XCTUnwrap((liveSubscription["clients"] as? [Object])?[i]["identity"] as? Object)
		XCTAssertEqual(Set(liveID.keys), allowed)
		XCTAssertEqual(Set(try XCTUnwrap(liveID["plan_display"] as? Object).keys), ["state", "short_name"])
		var contaminated = id
		contaminated["source"] = "synthetic-leak"
		XCTAssertEqual(Set(contaminated.keys).subtracting(allowed), ["source"])
		XCTAssertEqual(id["email_masked"] as? String, "a***e@example.test")
		let ctx = try XCTUnwrap(clients[i]["quota_context"] as? Object)
		XCTAssertEqual(Set(ctx.keys), ["reason"])
		XCTAssertNil(clients[i]["failure_detail"])
		XCTAssertNil(clients[i]["plan_display"])
		XCTAssertTrue(clients[0]["quota_context"] is NSNull)
		XCTAssertEqual(Set(try XCTUnwrap(clients[0]["plan_display"] as? Object).keys), ["state", "short_name"])
		let raw = String(decoding: data, as: UTF8.self)
		for forbidden in ["fixture-boot", "forbidden-workspace-sentinel", "forbidden-context-time",
			"\"projection\"", "\"revision\"", "organization_kind", "attempted_at", "failure_at"] {
			XCTAssertFalse(raw.contains(forbidden), forbidden)
		}
		let restored = try store.read().subscription
		XCTAssertEqual(restored.clients.map { $0.windows.map(\.key) }, input.clients.map { $0.windows.map(\.key) })
		XCTAssertEqual(restored.clients.map(\.plan), input.clients.map(\.plan))
		XCTAssertTrue(clients.allSatisfy { $0["reset_allowance"] == nil })
		XCTAssertEqual(restored.clients[i].planDisplay, .absent)
		XCTAssertEqual(restored.clients[0].quotaContext, .null)
		XCTAssertEqual(restored.clients[i].quotaContext.value?.reason, .signedOut)
	}

	func testWriterDropsHistoricalAndUnmaskedMailboxesBeforeSerialization() throws {
		typealias Object = [String: Any]
		let file = desktopFixtureURL("../../../internal/desktop/testdata/subscription-identity-v1.json").standardizedFileURL
		var source = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? Object)
		var records = try XCTUnwrap(source["clients"] as? [Object])
		let index = try XCTUnwrap(records.firstIndex { $0["identity"] is Object })
		let client = try XCTUnwrap(records[index]["client"] as? String)
		var identity = try XCTUnwrap(records[index]["identity"] as? Object)
		for (state, freshness, email) in [("identified", "current", "private@example.test"),
			("identified", "last_read", "p***e@example.test"), ("signed_out", "current", "p***e@example.test")] {
			identity["state"] = state
			identity["freshness"] = freshness
			identity["email_masked"] = email
			records[index]["identity"] = identity
			source["clients"] = records
			let upstream = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: source))
			XCTAssertEqual(upstream.clients.first { $0.client == client }?.identity.value?.emailMasked.value, email)
			let bytes = try JSONEncoder().encode(AppGroupSubscriptionV1(upstream))
			XCTAssertFalse(String(decoding: bytes, as: UTF8.self).contains(email))
			let stored = try JSONDecoder().decode(AppGroupSubscriptionV1.self, from: bytes)
			XCTAssertEqual(stored.clients.first { $0.client == client }?.identity.value?.emailMasked, .null)
		}
	}

	func testSubscriptionAdditionsRoundTripMissingNullAndValue() throws {
		typealias Object = [String: Any]
		let fixture = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")) as? Object)
		let payload = try XCTUnwrap(fixture["data"] as? Object)
		let source = try XCTUnwrap(payload["subscription"] as? Object)
		let clients = try XCTUnwrap(source["clients"] as? [Object])
		let first = try XCTUnwrap(clients.first)
		let identity = try XCTUnwrap(clients.compactMap { $0["identity"] as? Object }.first)
		let objectValues: Object = ["plan_display": try XCTUnwrap(first["plan_display"] as? Object),
			"identity": identity, "quota_context": ["invalidated_at": "private-time", "reason": "identity_key_reset"]]
		for mode in ["absent", "null", "value"] {
			var client = first
			for (key, object) in objectValues {
				switch mode {
				case "absent": client.removeValue(forKey: key)
				case "null": client[key] = NSNull()
				default: client[key] = object
				}
			}
			let data = try JSONSerialization.data(withJSONObject: ["available": true, "clients": [client]])
			let projected = AppGroupSubscriptionV1(try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: data))
			let bytes = try JSONEncoder().encode(projected)
			let root = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? Object)
			let stored = try XCTUnwrap((root["clients"] as? [Object])?.first)
			for key in objectValues.keys {
				switch mode {
				case "absent": XCTAssertNil(stored[key], key)
				case "null": XCTAssertTrue(stored[key] is NSNull, key)
				default: XCTAssertNotNil(stored[key] as? Object, key)
				}
			}
			XCTAssertEqual(try JSONDecoder().decode(AppGroupSubscriptionV1.self, from: bytes), projected)
		}
	}

	func testFirstPublicationReloadsEveryWidgetKindExactlyOnce() async throws {
		let all: Set<AppGroupWidgetKind> = [.magnitude, .composition, .trust, .rhythm, .quota, .clientComparison]
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let recorder = TimelineReloadRecorder()
		let store = AppGroupSnapshotStore(
			directoryURL: temporaryDirectory,
			atomicReplace: { temporaryURL, destinationURL in
				try FileManager.default.moveItem(at: temporaryURL, to: destinationURL)
			}
		)
		let publisher = WidgetSnapshotPublisher(
			store: store,
			reloader: WidgetTimelineReloader { recorder.record($0) }
		)

		let result = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: envelope), generation: 1)

		XCTAssertEqual(result, .published(affectedKinds: all))
		XCTAssertEqual(recorder.calls, [all])
	}

	func testGeneratedAndScheduleFieldsDoNotReloadWidgets() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let changed = try snapshot(from: original) { object in
			object["generated_at"] = "2026-08-13T11:00:00Z"
			object["next_refresh_at"] = "2026-08-13T11:01:00Z"
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(
			store: AppGroupSnapshotStore(directoryURL: directory),
			reloader: WidgetTimelineReloader { recorder.record($0) }
		)

		_ = await publisher.publish(original, generation: 1)
		let result = await publisher.publish(changed, generation: 2)

		XCTAssertEqual(result, .published(affectedKinds: []))
		XCTAssertEqual(recorder.calls, [Set(AppGroupWidgetKind.allCases)])
	}

	func testCodexAssociationStorageAndQuotaOnlyReloads() async throws {
		typealias Object = [String: Any]
		let file = desktopFixtureURL("../../../internal/desktop/testdata/subscription-identity-v1.json").standardizedFileURL
		var upstream = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? Object)
		var clients = try XCTUnwrap(upstream["clients"] as? [Object])
		let codex = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "codex" })
		var identity = try XCTUnwrap(clients[codex]["identity"] as? Object)
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { recorder.record($0) })

		let inputs: [Any?] = [nil, NSNull(), "unconfirmed", "confirmed", "future", NSNull()]
		for (i, association) in inputs.enumerated() {
			identity["quota_association"] = association
			clients[codex]["identity"] = identity
			upstream["clients"] = clients
			let source = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: upstream))
			let result = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: envelope.replacingSubscription(source)), generation: UInt64(i + 1))
			let expectedKinds: Set<AppGroupWidgetKind>
			switch i {
			case 0: expectedKinds = Set(AppGroupWidgetKind.allCases)
			case inputs.count - 1: expectedKinds = [] // Unknown already wrote null.
			default: expectedKinds = [.quota]
			}
			XCTAssertEqual(result, .published(affectedKinds: expectedKinds))
			let bytes = try Data(contentsOf: store.snapshotURL)
			let root = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? Object)
			let sub = try XCTUnwrap(root["subscription"] as? Object)
			let storedClients = try XCTUnwrap(sub["clients"] as? [Object])
			let storedID = try XCTUnwrap(storedClients[codex]["identity"] as? Object)
			switch association as? String {
			case "confirmed", "unconfirmed": XCTAssertEqual(storedID["quota_association"] as? String, association as? String)
			default:
				if association == nil { XCTAssertNil(storedID["quota_association"]) }
				else { XCTAssertTrue(storedID["quota_association"] is NSNull) }
			}
		}

		var plan = try XCTUnwrap(clients[codex]["plan_display"] as? Object)
		plan["short_name"] = "Another short name"
		clients[codex]["plan_display"] = plan
		upstream["clients"] = clients
		let updated = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: upstream))
		let result = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: envelope.replacingSubscription(updated)), generation: UInt64(inputs.count + 1))
		XCTAssertEqual(result, .published(affectedKinds: [.quota]))
		XCTAssertEqual(recorder.calls.last, [.quota])
		XCTAssertEqual(try store.read().subscription.clients[codex].planDisplay.value?.shortName.value, "Another short name")
	}

	func testSubscriptionChangeReloadsOnlyQuota() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let changed = try snapshot(from: original) { object in
			var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
			var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
			clients[0]["stale"] = true
			subscription["clients"] = clients
			object["subscription"] = subscription
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(
			store: AppGroupSnapshotStore(directoryURL: directory),
			reloader: WidgetTimelineReloader { recorder.record($0) }
		)

		_ = await publisher.publish(original, generation: 1)
		let result = await publisher.publish(changed, generation: 2)

		XCTAssertEqual(result, .published(affectedKinds: [.quota]))
		XCTAssertEqual(recorder.calls.last, [.quota])
	}

	func testIdentityWriteReloadsOnlyQuotaAndPrivateChangesReloadNothing() async throws {
		let data = try desktopFixtureData("snapshot-complete.json")
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
		var payload = try XCTUnwrap(root["data"] as? [String: Any])
		var sub = try XCTUnwrap(payload["subscription"] as? [String: Any])
		var records = try XCTUnwrap(sub["clients"] as? [[String: Any]])
		let index = try XCTUnwrap(records.firstIndex { $0["client"] as? String == "claude" })
		var identity = try XCTUnwrap(records[index]["identity"] as? [String: Any])
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { recorder.record($0) })
		let initial = AppGroupDesktopSnapshotV1(envelope: try decodeDesktopWireEnvelopeV1(data))
		_ = await publisher.publish(initial, generation: 1)
		identity["state"] = "identified"
		identity["freshness"] = "current"
		identity["current_until"] = "2026-08-13T10:02:00Z"
		identity["email_masked"] = "s***e@example.test"
		func candidate() throws -> AppGroupDesktopSnapshotV1 {
			records[index]["identity"] = identity
			sub["clients"] = records
			payload["subscription"] = sub
			root["data"] = payload
			return AppGroupDesktopSnapshotV1(envelope: try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: root)))
		}
		let visible = try candidate()
		let changed = await publisher.publish(visible, generation: 2)
		XCTAssertEqual(changed, .published(affectedKinds: [.quota]))
		XCTAssertEqual(try store.read().subscription.clients[index].identity.value?.emailMasked.value, "s***e@example.test")
		identity["organization_name"] = "Private workspace"
		sub["projection"] = ["core_epoch": 2, "boot": "next-boot", "revision": 15, "mono": 100]
		let privateOnly = try candidate()
		XCTAssertEqual(visible, privateOnly)
		let unchanged = await publisher.publish(privateOnly, generation: 3)
		XCTAssertEqual(unchanged, .published(affectedKinds: []))
		XCTAssertEqual(recorder.calls, [Set(AppGroupWidgetKind.allCases), [.quota]])
	}

	/// The local read renews the sign-in deadline on every 30 s beat. Only a
	/// move that changes what a Widget shows reloads it; the stored bytes always
	/// carry the newest deadline.
	func testRenewedSignInDeadlineReloadsQuotaOnlyWhenItChangesWhatIsShown() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		for client in ["codex", "claude"] {
			func published(_ until: Any?, email: String = "c***e@example.test") throws -> AppGroupDesktopSnapshotV1 {
				try snapshot(from: original) { root in
					var subscription = try XCTUnwrap(root["subscription"] as? [String: Any])
					var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
					let index = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == client })
					var identity: [String: Any] = ["state": "identified", "freshness": "current",
						"quota_association": "confirmed", "email_masked": email]
					if let until { identity["current_until"] = until }
					clients[index]["identity"] = identity
					subscription["clients"] = clients
					root["subscription"] = subscription
				}
			}
			let steps: [(name: String, from: Any?, to: Any?, reloads: Bool)] = [
				("renewed", "2026-08-13T10:10:00Z", "2026-08-13T10:10:30Z", false),
				("unchanged", "2026-08-13T10:10:00Z", "2026-08-13T10:10:00Z", false),
				("backward", "2026-08-13T10:10:30Z", "2026-08-13T10:10:00Z", true),
				("expired comes back", "2026-08-13T10:00:00Z", "2026-08-13T10:10:30Z", true),
				("expired stays expired", "2026-08-13T09:50:00Z", "2026-08-13T09:59:00Z", false),
				("expires", "2026-08-13T10:10:00Z", "2026-08-13T09:59:00Z", true),
				("appears", NSNull(), "2026-08-13T10:10:30Z", true),
				("key appears", nil, "2026-08-13T10:10:30Z", true),
				("disappears", "2026-08-13T10:10:00Z", NSNull(), true),
				("unreadable", "2026-08-13T10:10:00Z", "not-a-date", true),
			]
			for step in steps {
				let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
				defer { try? FileManager.default.removeItem(at: directory) }
				let store = AppGroupSnapshotStore(directoryURL: directory)
				let recorder = TimelineReloadRecorder()
				let publisher = WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { recorder.record($0) }, now: { now })
				_ = await publisher.publish(try published(step.from), generation: 1)
				let result = await publisher.publish(try published(step.to), generation: 2)
				XCTAssertEqual(result, .published(affectedKinds: step.reloads ? [.quota] : []), "\(client) \(step.name)")
				XCTAssertEqual(recorder.calls.count, step.reloads ? 2 : 1, "\(client) \(step.name)")
				let stored = try store.read().subscription.clients.first { $0.client == client }?.identity.value?.currentUntil.value
				XCTAssertEqual(stored, step.to as? String, "\(client) \(step.name)")
			}
			// A renewal does not hide any other change.
			let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
			defer { try? FileManager.default.removeItem(at: directory) }
			let publisher = WidgetSnapshotPublisher(store: AppGroupSnapshotStore(directoryURL: directory), reloader: WidgetTimelineReloader { _ in }, now: { now })
			_ = await publisher.publish(try published("2026-08-13T10:10:00Z"), generation: 1)
			let changed = await publisher.publish(try published("2026-08-13T10:10:30Z", email: "n***w@example.test"), generation: 2)
			XCTAssertEqual(changed, .published(affectedKinds: [.quota]), client)
		}
	}

	/// A Widget timeline hides the sign-in at the deadline it was delivered with,
	/// so a renewal that only moves the file forward must reach it before then,
	/// once per delivered deadline rather than on every 30 s beat.
	func testRenewedSignInReachesTheDeliveredTimelineBeforeItExpires() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let start = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		let stamp = ISO8601DateFormatter()
		func snapshot(_ client: String, until: Date, email: Bool = true, plan: Bool = false) throws -> AppGroupDesktopSnapshotV1 {
			try self.snapshot(from: original) { root in
				var subscription = try XCTUnwrap(root["subscription"] as? [String: Any])
				var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
				let index = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == client })
				for other in clients.indices { clients[other]["identity"] = NSNull() }
				if clients[index]["windows"] as? [Any] == nil || (clients[index]["windows"] as! [Any]).isEmpty { XCTFail("fixture has windows") }
				clients[index]["plan"] = NSNull()
				clients[index]["plan_display"] = NSNull()
				clients[index]["quota_context"] = NSNull()
				var identity: [String: Any] = ["state": "identified", "freshness": "current", "quota_association": "confirmed",
					"current_until": stamp.string(from: until), "email_masked": email ? "c***e@example.test" : NSNull()]
				if plan { identity["plan_display"] = ["state": "known", "short_name": "Max 5x"] }
				clients[index]["identity"] = identity
				subscription["clients"] = clients
				root["subscription"] = subscription
			}
		}
		for client in ["codex", "claude"] {
			// The real intervals are 5, 15 and 30 min, so 10, 30 and 60 min; one minute is the reviewer's case.
			for (lifetime, email, plan, beats, most) in client == "codex" ? [(600.0, true, false, 120, 7)]
				: [(600, true, false, 120, 7), (600, false, true, 120, 7), (600, true, true, 120, 7), (1800, true, true, 240, 4), (3600, true, false, 240, 2), (60, true, true, 120, 60)] {
				let name = "\(client) \(lifetime) email \(email) plan \(plan)"
				let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
				defer { try? FileManager.default.removeItem(at: directory) }
				let store = AppGroupSnapshotStore(directoryURL: directory)
				let recorder = TimelineReloadRecorder()
				let clock = PublicationTestClock(start)
				let publisher = WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { recorder.record($0) }, now: { clock.date })
				var delivered = Date.distantPast, reloads = 0, hidden = [TimeInterval](), longestRun = 0, run = 0
				for beat in 0 ... beats {
					let now = start.addingTimeInterval(Double(beat) * 30)
					clock.date = now
					// What the delivered timeline shows just before this beat.
					if beat > 0, delivered < now { hidden.append(Double(beat) * 30) }
					let before = recorder.calls.count
					_ = await publisher.publish(try snapshot(client, until: now.addingTimeInterval(lifetime), email: email, plan: plan), generation: UInt64(beat + 1))
					if recorder.calls.count > before, recorder.calls.last?.contains(.quota) == true {
						if beat > 0 { reloads += 1; run += 1; longestRun = max(longestRun, run) }
						let stored = try XCTUnwrap(store.read().subscription.clients.first { $0.client == client }?.identity.value)
						delivered = try XCTUnwrap(stored.currentUntil.value.flatMap(DesktopTimestamp.date))
						if plan { XCTAssertEqual(stored.plan.value?.shortName.value, "Max 5x", name) }
					} else { run = 0 }
					XCTAssertGreaterThan(delivered, now, "\(name): hidden after beat \(beat)")
				}
				XCTAssertEqual(hidden, [], name)
				XCTAssertGreaterThan(reloads, 0, name)
				XCTAssertLessThanOrEqual(reloads, most, name)
				XCTAssertLessThanOrEqual(longestRun, 1, "\(name): never on two beats in a row")
				print("F1 reloads over \(beats / 2) min:", name, reloads)
			}

			func pair(_ first: AppGroupDesktopSnapshotV1?, at: Date = start) async throws -> (WidgetSnapshotPublisher, TimelineReloadRecorder, PublicationTestClock, URL) {
				let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
				addTeardownBlock { try? FileManager.default.removeItem(at: directory) }
				let store = AppGroupSnapshotStore(directoryURL: directory)
				if let first { try store.write(first, publicationTime: at) }
				let recorder = TimelineReloadRecorder(), clock = PublicationTestClock(at)
				return (WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { recorder.record($0) }, now: { clock.date }), recorder, clock, directory)
			}
			// After a restart nothing says what was delivered: the first valid sign-in reloads once.
			let stored = try snapshot(client, until: start.addingTimeInterval(500))
			let (publisher, recorder, clock, _) = try await pair(stored)
			_ = await publisher.publish(try snapshot(client, until: start.addingTimeInterval(600)), generation: 1)
			XCTAssertEqual(recorder.calls, [[.quota]], "\(client) restart")
			clock.date = start.addingTimeInterval(30)
			_ = await publisher.publish(try snapshot(client, until: start.addingTimeInterval(630)), generation: 2)
			XCTAssertEqual(recorder.calls.count, 1, "\(client) restart: once")
			// A retained republish carries no new deadline.
			clock.date = start.addingTimeInterval(595)
			_ = await publisher.publish(try snapshot(client, until: start.addingTimeInterval(630)), generation: 3)
			XCTAssertEqual(recorder.calls.count, 2, "\(client): the file was renewed past the delivered deadline")
			for (generation, second) in [(4, 600.0), (5, 620), (6, 640), (7, 700)] {
				clock.date = start.addingTimeInterval(second)
				_ = await publisher.publish(try snapshot(client, until: start.addingTimeInterval(630)), generation: UInt64(generation))
			}
			XCTAssertEqual(recorder.calls.count, 2, "\(client): a retained deadline does not reload")
			// An expired sign-in left over from before the restart stays quiet.
			let (late, lateCalls, _, _) = try await pair(stored, at: start.addingTimeInterval(900))
			_ = await late.publish(stored, generation: 1)
			XCTAssertEqual(lateCalls.calls, [], client)
		}
	}

	/// Both clients' sign-ins share one quota timeline: whichever is about to be
	/// withdrawn reloads it, and that one reload delivers the other as well.
	func testEitherClientsDeliveredDeadlineReloadsTheSharedQuotaTimeline() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let start = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		let stamp = ISO8601DateFormatter()
		let lifetimes: [[String: TimeInterval]] = [["codex": 600, "claude": 180], ["codex": 180, "claude": 600]]
		for lifetime in lifetimes {
			func published(_ deadlines: [String: Date]) throws -> AppGroupDesktopSnapshotV1 {
				try snapshot(from: original) { root in
					var subscription = try XCTUnwrap(root["subscription"] as? [String: Any])
					var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
					for index in clients.indices {
						let name = try XCTUnwrap(clients[index]["client"] as? String)
						clients[index]["quota_context"] = NSNull()
						clients[index]["identity"] = ["state": "identified", "freshness": "current", "quota_association": "confirmed",
							"email_masked": "\(name.prefix(1))***\(name.suffix(1))@example.test", "current_until": stamp.string(from: try XCTUnwrap(deadlines[name]))]
					}
					subscription["clients"] = clients
					root["subscription"] = subscription
				}
			}
			let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
			defer { try? FileManager.default.removeItem(at: directory) }
			let store = AppGroupSnapshotStore(directoryURL: directory)
			let recorder = TimelineReloadRecorder(), clock = PublicationTestClock(start)
			let publisher = WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { recorder.record($0) }, now: { clock.date })
			func deadlines(at now: Date) -> [String: Date] { lifetime.mapValues { now.addingTimeInterval($0) } }
			_ = await publisher.publish(try published(deadlines(at: start)), generation: 1)
			XCTAssertEqual(recorder.calls.count, 1, "\(lifetime)")
			// The short one runs out first: once, shortly before its delivered deadline.
			for (generation, second) in [(2, 30.0), (3, 90), (4, 150), (5, 180)] {
				clock.date = start.addingTimeInterval(second)
				_ = await publisher.publish(try published(deadlines(at: clock.date)), generation: UInt64(generation))
				XCTAssertEqual(recorder.calls.count, second < 150 ? 1 : 2, "\(lifetime) at \(second)")
				let stored = try store.read().subscription.clients
				for (name, seconds) in lifetime {
					XCTAssertEqual(stored.first { $0.client == name }?.identity.value?.currentUntil.value, stamp.string(from: clock.date.addingTimeInterval(seconds)), "\(lifetime) \(name)")
				}
			}
			XCTAssertEqual(recorder.calls.last, [.quota], "\(lifetime)")
		}
	}

	func testKindSemanticFieldsRouteToAffectedWidgets() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))

		let magnitude = try snapshot(from: original) { object in
			var usage = try XCTUnwrap(object["usage"] as? [String: Any])
			var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
			var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
			var periods = try XCTUnwrap(scopes[0]["periods"] as? [String: Any])
			var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
			var totals = try XCTUnwrap(items[0]["totals"] as? [String: Any])
			totals["tokens"] = 987_654
			items[0]["totals"] = totals
			periods["items"] = items
			scopes[0]["periods"] = periods
			presentation["scopes"] = scopes
			usage["presentation"] = presentation
			object["usage"] = usage
		}
		let composition = try snapshot(from: original) { object in
			var usage = try XCTUnwrap(object["usage"] as? [String: Any])
			var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
			var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
			var periods = try XCTUnwrap(scopes[0]["periods"] as? [String: Any])
			var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
			var models = try XCTUnwrap(items[0]["models"] as? [[String: Any]])
			models[0]["share"] = "31.5"
			items[0]["models"] = models
			periods["items"] = items
			scopes[0]["periods"] = periods
			presentation["scopes"] = scopes
			usage["presentation"] = presentation
			object["usage"] = usage
		}
		let trust = try snapshot(from: original) { object in
			var usage = try XCTUnwrap(object["usage"] as? [String: Any])
			var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
			var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
			var quality = try XCTUnwrap(scopes[0]["quality"] as? [String: Any])
			var items = try XCTUnwrap(quality["items"] as? [[String: Any]])
			var tiers = try XCTUnwrap(items[0]["tiers"] as? [[String: Any]])
			tiers[0]["share"] = "22.2"
			items[0]["tiers"] = tiers
			quality["items"] = items
			scopes[0]["quality"] = quality
			presentation["scopes"] = scopes
			usage["presentation"] = presentation
			object["usage"] = usage
		}
		let rhythm = try snapshot(from: original) { object in
			var usage = try XCTUnwrap(object["usage"] as? [String: Any])
			var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
			var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
			var value = try XCTUnwrap(scopes[0]["rhythm"] as? [String: Any])
			value["active_days"] = 6
			scopes[0]["rhythm"] = value
			presentation["scopes"] = scopes
			usage["presentation"] = presentation
			object["usage"] = usage
		}

		try await assertAffectedKinds(original: original, changed: magnitude, expected: [.magnitude, .composition])
		try await assertAffectedKinds(original: original, changed: composition, expected: [.composition])
		try await assertAffectedKinds(original: original, changed: trust, expected: [.trust])
		try await assertAffectedKinds(original: original, changed: rhythm, expected: [.rhythm])
	}

	func testTrustReloadsForPricingIdentityChangesWithTheSameAmountsAndCoverage() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))

		func editPricing(_ period: String = "today", _ edit: (inout [String: Any]) -> Void) throws -> AppGroupDesktopSnapshotV1 {
			try snapshot(from: original) { object in
				var usage = try XCTUnwrap(object["usage"] as? [String: Any])
				var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
				var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
				var pricing = try XCTUnwrap(scopes[0]["pricing"] as? [String: Any])
				var items = try XCTUnwrap(pricing["items"] as? [[String: Any]])
				let index = try XCTUnwrap(items.firstIndex { $0["period"] as? String == period })
				edit(&items[index])
				pricing["items"] = items
				scopes[0]["pricing"] = pricing
				presentation["scopes"] = scopes
				usage["presentation"] = presentation
				object["usage"] = usage
			}
		}

		func withMapping(_ target: String, reason: String = "model_unresolved", period: String = "today") throws -> AppGroupDesktopSnapshotV1 {
			try editPricing(period) { item in
				item["priced_events"] = 2
				item["unpriced_events"] = 1
				item["unpriced_identifiers"] = ["codex/unknown-label"]
				item["unpriced_reasons"] = ["codex/unknown-label": reason]
				item["mapped_identifiers"] = [[
					"identifier": "codex/alias", "unmapped_unpriced_calls": 0, "unmapped_reasons": [],
					"groups": [["evidence_class": "response_fact", "resolved_model": target, "calls": 2, "priced_calls": 2, "rate_missing_calls": 0]],
				]]
			}
		}

		let legacy = try editPricing { $0["mapped_identifiers"] = nil }
		try await assertAffectedKinds(original: legacy, changed: original, expected: [],
			context: "an empty current mapping list means the same thing as the old omitted key")
		let a = try withMapping("gpt-5.4")
		let b = try withMapping("gpt-5.6-luna")
		try await assertAffectedKinds(original: a, changed: b, expected: [.trust], context: "target-only change")
		try await assertAffectedKinds(original: a, changed: withMapping("gpt-5.4", reason: "component_unmetered"),
			expected: [.trust], context: "reason-only change")
		try await assertAffectedKinds(original: original, changed: withMapping("gpt-5.4", period: "7d"),
			expected: [], context: "Trust only displays today's pricing")
	}

	func testClientComparisonReloadsForConsumedFieldsAndIgnoresOtherScopesAndBuckets() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		typealias Object = [String: Any]

		func editScope(_ client: String = "codex", _ edit: (inout Object) throws -> Void) throws -> AppGroupDesktopSnapshotV1 {
			try snapshot(from: original) { root in
				var usage = try XCTUnwrap(root["usage"] as? Object)
				var presentation = try XCTUnwrap(usage["presentation"] as? Object)
				var scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
				let index = try XCTUnwrap(scopes.firstIndex { $0["client"] as? String == client })
				try edit(&scopes[index])
				presentation["scopes"] = scopes
				usage["presentation"] = presentation
				root["usage"] = usage
			}
		}

		func editItem(_ family: String, client: String = "codex", last: Bool = false,
			_ edit: (inout Object) throws -> Void) throws -> AppGroupDesktopSnapshotV1 {
			try editScope(client) { scope in
				var group = try XCTUnwrap(scope[family] as? Object)
				var items = try XCTUnwrap(group["items"] as? [Object])
				let index = try XCTUnwrap(last ? items.indices.last : items.indices.first)
				try edit(&items[index])
				group["items"] = items
				scope[family] = group
			}
		}

		let cases: [(String, AppGroupDesktopSnapshotV1, Set<AppGroupWidgetKind>)] = [
			("concrete period tokens", try editItem("periods") {
				var totals = try XCTUnwrap($0["totals"] as? Object)
				totals["tokens"] = 9_999
				$0["totals"] = totals
			}, [.magnitude, .composition, .clientComparison]),
			("credible partial amount", try editItem("periods") {
				var totals = try XCTUnwrap($0["totals"] as? Object)
				totals["known_provider_cost"] = "3.25"
				$0["totals"] = totals
			}, [.magnitude, .clientComparison]),
			("raw token slices", try editItem("periods") {
				var totals = try XCTUnwrap($0["totals"] as? Object)
				totals["input_tokens"] = 1_123
				$0["totals"] = totals
			}, [.composition]),
			("period unavailable", try editScope {
				var periods = try XCTUnwrap($0["periods"] as? Object)
				periods["available"] = false
				$0["periods"] = periods
			}, [.magnitude, .composition, .clientComparison]),
			("selected period missing", try editScope {
				var periods = try XCTUnwrap($0["periods"] as? Object)
				var items = try XCTUnwrap(periods["items"] as? [Object])
				items.removeAll { $0["period"] as? String == "7d" }
				periods["items"] = items
				$0["periods"] = periods
			}, [.magnitude, .composition, .clientComparison]),
			("unpriced events", try editItem("pricing") { $0["unpriced_events"] = 3 }, [.trust, .clientComparison]),
			("30-day priced events", try editItem("pricing", last: true) { $0["priced_events"] = 12 }, [.clientComparison]),
			("aggregate pricing", try editItem("pricing", client: "all") { $0["unpriced_events"] = 3 }, [.trust]),
			("precomputed coverage alone", try editItem("pricing") { $0["coverage"] = "0.00" }, []),
			("pricing unavailable", try editScope {
				var pricing = try XCTUnwrap($0["pricing"] as? Object)
				pricing["available"] = false
				$0["pricing"] = pricing
			}, [.trust, .clientComparison]),
			("visible daily tokens", try editItem("daily", last: true) {
				var value = try XCTUnwrap($0["value"] as? Object)
				value["tokens"] = 1_991
				$0["value"] = value
			}, [.magnitude, .rhythm, .clientComparison]),
			("outside the comparison date range", try editItem("daily") {
				var value = try XCTUnwrap($0["value"] as? Object)
				value["tokens"] = 3_400
				$0["value"] = value
			}, [.magnitude, .rhythm]),
			("daily monetary value", try editItem("daily", last: true) {
				var value = try XCTUnwrap($0["value"] as? Object)
				value["provider_cost"] = "1.14"
				$0["value"] = value
			}, [.magnitude]),
			("hourly tokens", try editItem("hourly") {
				var value = try XCTUnwrap($0["value"] as? Object)
				value["tokens"] = 9_000
				$0["value"] = value
			}, [.rhythm, .clientComparison]),
			("hourly monetary value", try editItem("hourly") {
				var value = try XCTUnwrap($0["value"] as? Object)
				value["provider_cost"] = "1.14"
				$0["value"] = value
			}, [.rhythm]),
			("through hour", try editScope {
				var hourly = try XCTUnwrap($0["hourly"] as? Object)
				var items = try XCTUnwrap(hourly["items"] as? [Object])
				var next = try XCTUnwrap(items.last)
				next["hour"] = items.count
				hourly["through_hour"] = items.count
				items.append(next)
				hourly["items"] = items
				$0["hourly"] = hourly
			}, [.rhythm, .clientComparison]),
			("producer day labels", try snapshot(from: original) {
				var usage = try XCTUnwrap($0["usage"] as? Object)
				usage["from"] = "2026-08-14T00:00:00Z"
				usage["to"] = "2026-08-15T00:00:00Z"
				$0["usage"] = usage
			}, [.clientComparison]),
			("partial usage disclosure", try snapshot(from: original) { $0["partial"] = true },
				[.magnitude, .composition, .trust, .rhythm, .clientComparison]),
		]
		for (context, changed, expected) in cases {
			try await assertAffectedKinds(original: original, changed: changed, expected: expected, context: context)
		}
	}

	/// The source lines are readings of the cards too. Each pair of fixtures
	/// differs in nothing else that a card draws.
	func testUsageCardsReloadForTheSourceLinesTheyShow() async throws {
		typealias Object = [String: Any]
		func published(_ name: String) throws -> AppGroupDesktopSnapshotV1 {
			try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(
				desktopFixtureData("snapshot-opencode-widget-\(name).json")
			))
		}
		func editing(_ source: AppGroupDesktopSnapshotV1, _ family: String, _ values: Object) throws -> AppGroupDesktopSnapshotV1 {
			try snapshot(from: source) { root in
				var usage = try XCTUnwrap(root["usage"] as? Object)
				var presentation = try XCTUnwrap(usage["presentation"] as? Object)
				var scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
				let index = try XCTUnwrap(scopes.firstIndex { $0["client"] as? String == "opencode" })
				scopes[index][family] = try XCTUnwrap(scopes[index][family] as? Object).merging(values) { _, new in new }
				presentation["scopes"] = scopes
				usage["presentation"] = presentation
				root["usage"] = usage
			}
		}
		let usual = try published("four-usage")
		let counted = try published("mixed-geometry")
		let observed = try published("observed-geometry")
		let counts: Set<AppGroupWidgetKind> = [.magnitude, .composition, .clientComparison]
		let all = counts.union([.trust, .rhythm])
		let cases: [(String, AppGroupDesktopSnapshotV1, AppGroupDesktopSnapshotV1, Set<AppGroupWidgetKind>)] = [
			("sessions wait", usual, counted, counts),
			("no session waits", counted, usual, counts),
			("the source failed", usual, observed, all),
			("the source failed while sessions waited", counted, observed, all),
			("the same counts again", counted, counted, []),
			("the same observation again", observed, observed, []),
			("another reason, which only the description names", counted,
				try editing(counted, "reconciliation", ["reason": "source_changed"]), [.magnitude, .composition]),
			("a later scan with the same counts", counted,
				try editing(counted, "reconciliation", ["as_of": "2026-12-08T11:00:00Z"]), []),
			("a later scan of a complete history", usual,
				try editing(usual, "history_coverage", ["as_of": "2026-12-08T11:00:00Z"]), []),
		]
		for (context, original, changed, expected) in cases {
			try await assertAffectedKinds(original: original, changed: changed, expected: expected, context: context)
		}
	}

	/// Go published each pair: a scan found a call without tokens on an earlier
	/// day. No card gains a token, and rhythm says another thing of its days.
	func testRhythmReloadsForLateCallsWithoutTokens() async throws {
		func published(_ name: String) throws -> AppGroupDesktopSnapshotV1 {
			try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-opencode-\(name).json")))
		}
		let idle = try published("zero")
		let quarter = try published("widget-late-call-quarter")
		let month = try published("widget-late-call-month")
		let days: Set<AppGroupWidgetKind> = [.magnitude, .rhythm]
		let periods = days.union([.composition, .clientComparison])
		let cases: [(String, AppGroupDesktopSnapshotV1, AppGroupDesktopSnapshotV1, Set<AppGroupWidgetKind>)] = [
			("the first call of the 90 days", idle, quarter, days),
			("no call of the 90 days", quarter, idle, days),
			("the first call of the 30 days", quarter, month, periods),
			("no call of the 30 days", month, quarter, periods),
		]
		for (context, original, changed, expected) in cases {
			try await assertAffectedKinds(original: original, changed: changed, expected: expected, context: context)
		}
	}

	/// The host may publish a newer snapshot beside the batch it last collected.
	/// From a minute on, magnitude shows the time of that batch.
	func testMagnitudeReloadsWhenItsSessionCountsBecomeOlderThanTheSnapshot() async throws {
		let views = try XCTUnwrap(WidgetBatchFixture.load().batches["auxiliary"])
		guard case let .accepted(batch) = await WidgetSessionScopeBatchCollector(
			reader: ScriptedWidgetScopeReader(views: views), now: widgetBatchNow
		).collect(default: views[0].default) else { return XCTFail("the producer's batch was rejected") }
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		func published(_ time: String, _ summary: AppGroupSessionScopeSummarySetV1) throws -> AppGroupDesktopSnapshotV1 {
			try snapshot(from: AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: summary)) { $0["generated_at"] = time }
		}
		let stale = batch.retained(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable)
		let cases: [(String, AppGroupDesktopSnapshotV1, AppGroupDesktopSnapshotV1, Set<AppGroupWidgetKind>)] = [
			("within the minute", try published("2026-08-13T10:00:00Z", batch), try published("2026-08-13T10:00:59Z", batch), []),
			("a minute later", try published("2026-08-13T10:00:59Z", batch), try published("2026-08-13T10:01:00Z", batch), [.magnitude]),
			("later still", try published("2026-08-13T10:01:00Z", batch), try published("2026-08-13T10:10:00Z", batch), []),
			("a kept batch", try published("2026-08-13T10:00:00Z", stale), try published("2026-08-13T10:10:00Z", stale), []),
		]
		for (context, original, changed, expected) in cases {
			try await assertAffectedKinds(original: original, changed: changed, expected: expected, now: widgetBatchNow(), context: context)
		}
	}

	func testClientComparisonReloadsAtUsageAgeBandsUsingOnePublicationClock() async throws {
		let updated = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let now = try XCTUnwrap(DesktopTimestamp.date(from: updated.generatedAt))
		let kinds: Set<AppGroupWidgetKind> = [.magnitude, .composition, .trust, .rhythm, .clientComparison]
		for (stamp, expected) in [
			("2026-08-13T09:46:00Z", Set<AppGroupWidgetKind>()),
			("2026-08-13T09:45:00Z", kinds),
			("2026-08-13T03:59:59Z", kinds),
		] {
			let previous = try snapshot(from: updated) { $0["generated_at"] = stamp }
			try await assertAffectedKinds(original: previous, changed: updated, expected: expected, now: now, context: stamp)
		}
	}

	/// Go published both: no usage could be read, and the cards state the age of
	/// the snapshot alone.
	func testUnreadUsageReloadsAtItsAgeBands() async throws {
		let first = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-opencode-widget-unread.json")))
		let later = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-opencode-widget-unread-later.json")))
		XCTAssertFalse(first.usage.available || later.usage.available)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: later.generatedAt))
		let kinds: Set<AppGroupWidgetKind> = [.magnitude, .composition, .trust, .rhythm, .clientComparison]
		let cases: [(String, AppGroupDesktopSnapshotV1, Set<AppGroupWidgetKind>)] = [
			("seven hours before", first, kinds),
			("a quarter of an hour before", try snapshot(from: first) { $0["generated_at"] = "2026-12-08T11:45:00Z" }, kinds),
			("less than that before", try snapshot(from: first) { $0["generated_at"] = "2026-12-08T11:45:01Z" }, []),
			("the same publication", later, []),
		]
		for (context, original, expected) in cases {
			try await assertAffectedKinds(original: original, changed: later, expected: expected, now: now, context: context)
		}
	}

	/// While the App publishes at its usual pace no card turns old, and no
	/// publication reloads one for its time.
	func testRegularPublicationsOfTheSameUsageReloadNothing() async throws {
		for name in ["unread-later", "four-usage"] {
			let source = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-opencode-widget-\(name).json")))
			let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
			defer { try? FileManager.default.removeItem(at: directory) }
			let clock = PublicationTestClock(try XCTUnwrap(DesktopTimestamp.date(from: source.generatedAt)))
			let recorder = TimelineReloadRecorder()
			let publisher = WidgetSnapshotPublisher(
				store: AppGroupSnapshotStore(directoryURL: directory),
				reloader: WidgetTimelineReloader { recorder.record($0) }, now: { clock.date }
			)
			_ = await publisher.publish(source, generation: 1)
			// Ten minutes apart for eight hours.
			for generation in UInt64(2) ... 49 {
				clock.date = clock.date.addingTimeInterval(10 * 60)
				let stamp = ISO8601DateFormatter().string(from: clock.date)
				let next = try snapshot(from: source) { $0["generated_at"] = stamp }
				let result = await publisher.publish(next, generation: generation)
				XCTAssertEqual(result, .published(affectedKinds: []), "\(name) \(stamp)")
			}
			XCTAssertEqual(recorder.calls, [Set(AppGroupWidgetKind.allCases)], name)
		}
	}

	func testWarmStartKeepsTodayPublicationQuietAndReloadsWhenHistoryArrives() async throws {
		let full = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let today = try snapshot(from: full) { root in
			var usage = try XCTUnwrap(root["usage"] as? [String: Any])
			var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
			var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
			for index in scopes.indices {
				var periods = try XCTUnwrap(scopes[index]["periods"] as? [String: Any])
				let items = try XCTUnwrap(periods["items"] as? [[String: Any]])
				periods["items"] = items.filter { $0["period"] as? String == "today" }
				scopes[index]["periods"] = periods
				scopes[index]["daily"] = ["available": false, "items": []]
			}
			presentation["scopes"] = scopes
			usage["presentation"] = presentation
			root["usage"] = usage
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: full.generatedAt))
		try store.write(today, publicationTime: now)
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(store: store, reloader: .init { recorder.record($0) }, now: { now })
		let unchanged = await publisher.publish(today, generation: 1)
		XCTAssertEqual(unchanged, .published(affectedKinds: []))
		XCTAssertTrue(recorder.calls.isEmpty)
		let recovered = await publisher.publish(full, generation: 2)
		let expected: Set<AppGroupWidgetKind> = [.magnitude, .composition, .rhythm, .clientComparison]
		XCTAssertEqual(recovered, .published(affectedKinds: expected))
		XCTAssertEqual(recorder.calls, [expected])
	}

	func testRetainedIdentityPlanExpiresDuringRepublicationBeforeCommit() async throws {
		let deadline = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:02:00Z"))
		let before = deadline.addingTimeInterval(-1)
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let retained = try snapshot(from: AppGroupDesktopSnapshotV1(envelope: envelope)) { root in
			var subscription = try XCTUnwrap(root["subscription"] as? [String: Any])
			var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
			let claude = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "claude" })
			clients[claude]["plan_display"] = NSNull()
			clients[claude]["identity"] = [
				"state": "identified", "freshness": "current", "quota_association": "confirmed",
				"current_until": "2026-08-13T10:02:00Z",
				"email_masked": "c***e@example.test",
				"plan_display": ["state": "known", "short_name": "Max 5x"],
			]
			subscription["clients"] = clients
			root["subscription"] = subscription
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		try store.write(retained, publicationTime: before)
		let cached = try store.read()
		XCTAssertEqual(cached.subscription.clients.first { $0.client == "claude" }?.identity.value?.plan.value?.shortName.value, "Max 5x")

		let clock = PublicationTestClock(before)
		let barrier = PublicationBarrier()
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { recorder.record($0) },
			now: { clock.date }, beforeCommit: { await barrier.waitOnce() })
		let publication = Task { await publisher.publish(cached, generation: 1) }
		await barrier.waitUntilBlocked()
		clock.date = deadline
		await barrier.resume()

		let result = await publication.value
		XCTAssertEqual(result, .published(affectedKinds: [.quota]))
		XCTAssertEqual(recorder.calls, [[.quota]])
		let after = try XCTUnwrap(store.read().subscription.clients.first { $0.client == "claude" }?.identity.value)
		XCTAssertEqual(after.plan, .absent)
		XCTAssertEqual(after.emailMasked.value, "c***e@example.test")
		let repeatResult = await publisher.publish(cached, generation: 2)
		XCTAssertEqual(repeatResult, .published(affectedKinds: []))

		try store.write(cached, publicationTime: deadline.addingTimeInterval(1))
		XCTAssertEqual(try store.read().subscription.clients.first { $0.client == "claude" }?.identity.value?.plan, .absent)
	}

	func testAntigravityInvalidationPublishesOnlyNewSafeIdentityAndKeepsPeer() async throws {
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let fixture = try desktopFixtureData("subscription-antigravity.json")
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		typealias Object = [String: Any]
		func candidate(discarded: Bool, selected: [String]) throws -> AppGroupDesktopSnapshotV1 {
			var wire = try XCTUnwrap(JSONSerialization.jsonObject(with: fixture) as? Object)
			var clients = try XCTUnwrap(wire["clients"] as? [Object])
			clients[0]["identity"] = [
				"state": "identified", "freshness": "current", "current_until": "2026-08-13T10:05:00Z",
				"source": "antigravity_local_config", "email_masked": discarded ? "n***w@example.test" : "o***d@example.test",
				"organization_name": "private-organization-sentinel", "quota_association": "unconfirmed",
			]
			if discarded {
				clients[0]["windows"] = []
				clients[0]["tightest_window_key"] = NSNull()
				clients[0]["quota_context"] = ["reason": "context_changed", "invalidated_at": "2026-08-13T10:00:00Z"]
			}
			wire["clients"] = clients
			let subscription = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: wire))
			let codex = try XCTUnwrap(envelope.data.subscription.clients.first { $0.client == "codex" })
			return AppGroupDesktopSnapshotV1(envelope: envelope.replacingSubscription(.init(
				available: true, clients: [codex] + subscription.clients, selectedClients: selected
			)), publicationTime: now)
		}

		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let reloads = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(store: store, reloader: .init { reloads.record($0) }, now: { now })
		let first = try candidate(discarded: false, selected: ["codex", "antigravity"])
		let second = try candidate(discarded: true, selected: ["codex", "antigravity"])
		_ = await publisher.publish(first, generation: 1)
		let result = await publisher.publish(second, generation: 2)
		XCTAssertEqual(result, .published(affectedKinds: [.quota]))
		let older = await publisher.publish(first, generation: 1)
		XCTAssertEqual(older, .superseded)
		let bytes = try Data(contentsOf: store.snapshotURL)
		let text = String(decoding: bytes, as: UTF8.self)
		for privateValue in ["o***d@example.test", "private-organization-sentinel", "remaining_amount", "credits_reported"] {
			XCTAssertFalse(text.contains(privateValue), privateValue)
		}
		let snapshot = try store.read()
		let record = try XCTUnwrap(snapshot.subscription.clients.first { $0.client == "antigravity" })
		XCTAssertEqual(record.quotaContext.value?.reason, .contextChanged)
		XCTAssertTrue(record.windows.isEmpty)
		XCTAssertEqual(record.identity.value?.emailMasked.value, "n***w@example.test")
		XCTAssertEqual(record.shownLoginDeadline, now.addingTimeInterval(300))
		XCTAssertEqual(snapshot.subscription.quotaAccess(for: "codex"), first.subscription.quotaAccess(for: "codex"))
		let excluded = try candidate(discarded: true, selected: ["codex"])
		let selection = await publisher.publish(excluded, generation: 3)
		XCTAssertEqual(selection, .published(affectedKinds: [.quota]))
		XCTAssertNil(try WidgetSemanticProjection(snapshot: excluded).shownSignInDeadlines["antigravity"])
		XCTAssertEqual(reloads.calls, [Set(AppGroupWidgetKind.allCases), [.quota], [.quota]])
	}

	func testNewerPublicationSupersedesOlderSuspendedBeforeCommit() async throws {
		let original = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let newer = try snapshot(from: original) { object in
			object["partial"] = true
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let barrier = PublicationBarrier()
		let recorder = TimelineReloadRecorder()
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let publisher = WidgetSnapshotPublisher(
			store: store,
			reloader: WidgetTimelineReloader { recorder.record($0) },
			beforeCommit: { await barrier.waitOnce() }
		)

		let olderTask = Task { await publisher.publish(original, generation: 1) }
		await barrier.waitUntilBlocked()
		let newerResult = await publisher.publish(newer, generation: 2)
		await barrier.resume()
		let olderResult = await olderTask.value

		XCTAssertEqual(newerResult, .published(affectedKinds: Set(AppGroupWidgetKind.allCases)))
		XCTAssertEqual(olderResult, .superseded)
		XCTAssertEqual(try store.read(), newer)
		XCTAssertEqual(recorder.calls, [Set(AppGroupWidgetKind.allCases)])
	}

	func testNewerPreCommitFailureStillSupersedesOlderSuspendedWrite() async throws {
		let snapshot = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let barrier = PublicationBarrier()
		let recorder = TimelineReloadRecorder()
		let store = AppGroupSnapshotStore(
			directoryURL: directory,
			atomicReplace: { _, _ in throw ReplacementError.failed }
		)
		let publisher = WidgetSnapshotPublisher(
			store: store, reloader: WidgetTimelineReloader { recorder.record($0) },
			beforeCommit: { await barrier.waitOnce() }
		)

		let olderTask = Task { await publisher.publish(snapshot, generation: 1) }
		await barrier.waitUntilBlocked()
		let newerResult = await publisher.publish(snapshot, generation: 2)
		await barrier.resume()
		let olderResult = await olderTask.value

		XCTAssertEqual(
			newerResult,
			.failedBeforeCommit(retainedVerifiedGeneration: nil, issue: .storageUnavailable)
		)
		XCTAssertEqual(olderResult, .superseded)
		XCTAssertEqual(recorder.calls, [])
	}

	func testPostCommitDurabilityFailureIsIndeterminateAndReloadsNothing() async throws {
		let snapshot = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let recorder = TimelineReloadRecorder()
		let store = AppGroupSnapshotStore(
			directoryURL: directory,
			atomicReplace: { temporaryURL, destinationURL in
				try FileManager.default.moveItem(at: temporaryURL, to: destinationURL)
			},
			durabilitySync: { _, _ in throw ReplacementError.failed }
		)
		let publisher = WidgetSnapshotPublisher(
			store: store,
			reloader: WidgetTimelineReloader { recorder.record($0) }
		)

		let result = await publisher.publish(snapshot, generation: 1)

		XCTAssertEqual(
			result,
			.indeterminateAfterCommit(attemptedGeneration: 1, issue: .storageUnavailable)
		)
		let verifiedGeneration = await publisher.lastVerifiedGeneration
		XCTAssertEqual(verifiedGeneration, nil)
		XCTAssertEqual(recorder.calls, [])
		XCTAssertEqual(store.readExisting(), .known(snapshot))
	}

	func testUnknownBaselineRepairsMalformedFileAndReloadsEveryKind() async throws {
		let snapshot = try AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		try Data("not-json".utf8).write(to: directory.appendingPathComponent(AppGroupSnapshotStore.fileName))
		let recorder = TimelineReloadRecorder()
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let publisher = WidgetSnapshotPublisher(
			store: store,
			reloader: WidgetTimelineReloader { recorder.record($0) }
		)

		let result = await publisher.publish(snapshot, generation: 1)

		XCTAssertEqual(result, .published(affectedKinds: Set(AppGroupWidgetKind.allCases)))
		XCTAssertEqual(try store.read(), snapshot)
	}

	func testBoundedReaderRejectsSymlinkAndNPlusOneBytes() throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		let target = directory.appendingPathComponent("target")
		try Data("safe".utf8).write(to: target)
		let link = directory.appendingPathComponent("link")
		try FileManager.default.createSymbolicLink(at: link, withDestinationURL: target)
		XCTAssertThrowsError(try AppGroupSnapshotBytes.readBounded(at: link)) { error in
			XCTAssertEqual(error as? AppGroupSnapshotByteReadError, .unsafeFile)
		}

		let oversized = directory.appendingPathComponent("oversized")
		try Data(repeating: 0, count: AppGroupSnapshotBytes.maximumBytes + 1).write(to: oversized)
		XCTAssertThrowsError(try AppGroupSnapshotBytes.readBounded(at: oversized)) { error in
			XCTAssertEqual(error as? AppGroupSnapshotByteReadError, .oversized)
		}
	}

	func testBoundedReaderRejectsPathReplacementBetweenLstatAndOpen() throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		let snapshotURL = directory.appendingPathComponent("snapshot")
		try Data("original".utf8).write(to: snapshotURL)

		XCTAssertThrowsError(
			try AppGroupSnapshotBytes.readBounded(at: snapshotURL) {
				try FileManager.default.removeItem(at: snapshotURL)
				try Data("replacement".utf8).write(to: snapshotURL)
			}
		) { error in
			XCTAssertEqual(error as? AppGroupSnapshotByteReadError, .unsafeFile)
		}
	}

	func testProjectionFiltersRawDiagnosticTextAndUnknownCodes() throws {
		let envelope = try decodeDesktopWireEnvelopeV1(modifiedPartialFixture())
		let projection = AppGroupDesktopSnapshotV1(envelope: envelope)
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)

		try store.write(projection)

		XCTAssertEqual(
			projection.issueCodes,
			["provider_unavailable", "sessions_unavailable", "usage_unavailable"]
		)
		XCTAssertEqual(projection.health.issueCodes, ["database_missing"])
		let encoded = try String(contentsOf: store.snapshotURL, encoding: .utf8)
		XCTAssertTrue(encoded.contains("database_missing"))
		XCTAssertFalse(encoded.contains("diagnostic path /Users/example/secret"))
		XCTAssertFalse(encoded.contains("health check detail /Users/example/secret"))
		XCTAssertFalse(encoded.contains("recovery_command"))
		XCTAssertFalse(encoded.contains("unrecognized_private_code"))
	}

	func testPrepareWriteCleansOnlyBoundedStaleSnapshotTemporaryFiles() throws {
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let projection = AppGroupDesktopSnapshotV1(envelope: envelope)
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		try store.write(projection)

		let fileManager = FileManager.default
		let staleDate = Date().addingTimeInterval(-(AppGroupSnapshotStore.abandonedTemporaryFileMinimumAge + 60))
		var staleURLs = [URL]()
		for _ in 0 ..< (AppGroupSnapshotStore.abandonedTemporaryFileCleanupLimit + 4) {
			let url = directory.appendingPathComponent(
				"\(AppGroupSnapshotStore.abandonedTemporaryFilePrefix)\(UUID().uuidString)\(AppGroupSnapshotStore.abandonedTemporaryFileSuffix)"
			)
			try Data("orphan".utf8).write(to: url)
			try fileManager.setAttributes([.modificationDate: staleDate], ofItemAtPath: url.path)
			staleURLs.append(url)
		}

		let freshURL = directory.appendingPathComponent(
			"\(AppGroupSnapshotStore.abandonedTemporaryFilePrefix)\(UUID().uuidString)\(AppGroupSnapshotStore.abandonedTemporaryFileSuffix)"
		)
		try Data("active".utf8).write(to: freshURL)
		let malformedURL = directory.appendingPathComponent(
			"\(AppGroupSnapshotStore.abandonedTemporaryFilePrefix)not-a-uuid\(AppGroupSnapshotStore.abandonedTemporaryFileSuffix)"
		)
		try Data("unrelated".utf8).write(to: malformedURL)
		try fileManager.setAttributes([.modificationDate: staleDate], ofItemAtPath: malformedURL.path)
		let targetURL = directory.appendingPathComponent("symlink-target")
		try Data("target".utf8).write(to: targetURL)
		let symlinkURL = directory.appendingPathComponent(
			"\(AppGroupSnapshotStore.abandonedTemporaryFilePrefix)\(UUID().uuidString)\(AppGroupSnapshotStore.abandonedTemporaryFileSuffix)"
		)
		try fileManager.createSymbolicLink(at: symlinkURL, withDestinationURL: targetURL)

		let prepared = try store.prepareWrite(projection)
		store.discard(prepared)

		let remainingStale = staleURLs.filter { fileManager.fileExists(atPath: $0.path) }
		XCTAssertEqual(remainingStale.count, 4, "cleanup must remain bounded per publication")
		XCTAssertTrue(fileManager.fileExists(atPath: freshURL.path), "fresh temporary files may still be active")
		XCTAssertTrue(fileManager.fileExists(atPath: malformedURL.path), "only the exact UUID temporary-file pattern is eligible")
		XCTAssertTrue(fileManager.fileExists(atPath: symlinkURL.path), "cleanup must not follow or remove symlinks")
		XCTAssertEqual(try store.read(), projection, "cleanup must never touch the destination snapshot")
	}

	func testPrivatePermissionsExistBeforePublicationAndOnFinalCache() throws {
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let projection = AppGroupDesktopSnapshotV1(envelope: envelope)
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let recorder = FileModeRecorder()
		let store = AppGroupSnapshotStore(
			directoryURL: temporaryDirectory,
			atomicReplace: { temporaryURL, destinationURL in
				try recorder.record(modeAt: temporaryURL)
				try FileManager.default.moveItem(at: temporaryURL, to: destinationURL)
			}
		)

		try store.write(projection)

		XCTAssertEqual(recorder.mode, 0o600)
		XCTAssertEqual(try fileMode(at: temporaryDirectory), 0o700)
		XCTAssertEqual(try fileMode(at: store.snapshotURL), 0o600)
	}

	func testFailedReplacementPreservesPreviousCache() throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let partial = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-partial.json"))
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let originalStore = AppGroupSnapshotStore(directoryURL: temporaryDirectory)
		let original = AppGroupDesktopSnapshotV1(envelope: complete)
		try originalStore.write(original)

		let failingStore = AppGroupSnapshotStore(
			directoryURL: temporaryDirectory,
			atomicReplace: { _, _ in throw ReplacementError.failed }
		)
		XCTAssertThrowsError(try failingStore.write(AppGroupDesktopSnapshotV1(envelope: partial)))
		XCTAssertEqual(try originalStore.read(), original)
	}

	func testReadRejectsUnsupportedCacheSchemaVersion() throws {
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let projection = AppGroupDesktopSnapshotV1(envelope: envelope)
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)
		try store.write(projection)

		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: store.snapshotURL)) as? [String: Any])
		object["schema_version"] = AppGroupDesktopSnapshotV1.schemaVersion + 1
		try JSONSerialization.data(withJSONObject: object).write(to: store.snapshotURL)

		XCTAssertThrowsError(try store.read()) { error in
			XCTAssertEqual(
				error as? AppGroupSnapshotStoreError,
				.unsupportedSchemaVersion(AppGroupDesktopSnapshotV1.schemaVersion + 1)
			)
		}
	}

	func testReadRejectsMalformedCacheData() throws {
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)
		try FileManager.default.createDirectory(at: temporaryDirectory, withIntermediateDirectories: true)
		try Data("not-json".utf8).write(to: store.snapshotURL)

		XCTAssertThrowsError(try store.read())
	}

	private func modifiedPartialFixture() throws -> Data {
		let fixture = try desktopFixtureData("snapshot-partial.json")
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: fixture) as? [String: Any])
		object["warnings"] = [
			"provider_unavailable",
			"sessions_unavailable",
			"usage_unavailable",
			"diagnostic path /Users/example/secret",
		]
		var data = try XCTUnwrap(object["data"] as? [String: Any])
		var health = try XCTUnwrap(data["health"] as? [String: Any])
		health["checks"] = [
			[
				"name": "health check detail /Users/example/secret",
				"status": "error",
				"code": "database_missing",
				"recovery_command": "do-not-persist",
			],
			[
				"name": "another private detail",
				"status": "error",
				"code": "unrecognized_private_code",
			],
		]
		data["health"] = health
		object["data"] = data
		return try JSONSerialization.data(withJSONObject: object)
	}

	private func fileMode(at url: URL) throws -> Int {
		let attributes = try FileManager.default.attributesOfItem(atPath: url.path)
		let permissions = try XCTUnwrap(attributes[.posixPermissions] as? NSNumber)
		return permissions.intValue & 0o777
	}

	private func snapshot(
		from source: AppGroupDesktopSnapshotV1,
		mutating body: (inout [String: Any]) throws -> Void
	) throws -> AppGroupDesktopSnapshotV1 {
		let data = try JSONEncoder().encode(source)
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
		try body(&object)
		return try JSONDecoder().decode(
			AppGroupDesktopSnapshotV1.self,
			from: JSONSerialization.data(withJSONObject: object)
		)
	}

	private func assertAffectedKinds(
		original: AppGroupDesktopSnapshotV1,
		changed: AppGroupDesktopSnapshotV1,
		expected: Set<AppGroupWidgetKind>,
		now: Date = Date(),
		context: String = ""
	) async throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(
			store: AppGroupSnapshotStore(directoryURL: directory),
			reloader: WidgetTimelineReloader { recorder.record($0) }, now: { now }
		)
		_ = await publisher.publish(original, generation: 1)
		let result = await publisher.publish(changed, generation: 2)
		XCTAssertEqual(result, .published(affectedKinds: expected), context)
		let first = Set(AppGroupWidgetKind.allCases)
		XCTAssertEqual(recorder.calls, expected.isEmpty ? [first] : [first, expected], context)
	}
}

private final class FileModeRecorder: @unchecked Sendable {
	private let lock = NSLock()
	private var capturedMode: Int?

	var mode: Int? {
		lock.lock()
		defer { lock.unlock() }
		return capturedMode
	}

	func record(modeAt url: URL) throws {
		let attributes = try FileManager.default.attributesOfItem(atPath: url.path)
		let permissions = try XCTUnwrap(attributes[.posixPermissions] as? NSNumber)
		lock.lock()
		capturedMode = permissions.intValue & 0o777
		lock.unlock()
	}
}

private enum ReplacementError: Error {
	case failed
}

private final class TimelineReloadRecorder: @unchecked Sendable {
	private let lock = NSLock()
	private var recordedCalls = [Set<AppGroupWidgetKind>]()

	var calls: [Set<AppGroupWidgetKind>] {
		lock.lock()
		defer { lock.unlock() }
		return recordedCalls
	}

	func record(_ kinds: Set<AppGroupWidgetKind>) {
		lock.lock()
		recordedCalls.append(kinds)
		lock.unlock()
	}
}

private final class PublicationTestClock: @unchecked Sendable {
	private let lock = NSLock()
	private var value: Date
	init(_ date: Date) { value = date }
	var date: Date {
		get { lock.withLock { value } }
		set { lock.withLock { value = newValue } }
	}
}

private actor PublicationBarrier {
	private var blocked = false
	private var entryWaiters = [CheckedContinuation<Void, Never>]()
	private var release: CheckedContinuation<Void, Never>?

	func waitOnce() async {
		guard !blocked else { return }
		blocked = true
		let waiters = entryWaiters
		entryWaiters = []
		for waiter in waiters {
			waiter.resume()
		}
		await withCheckedContinuation { continuation in
			release = continuation
		}
	}

	func waitUntilBlocked() async {
		guard !blocked else { return }
		await withCheckedContinuation { continuation in
			entryWaiters.append(continuation)
		}
	}

	func resume() {
		release?.resume()
		release = nil
	}
}

// MARK: Task 7 — Widget session-scope batch

/// The Go producer's own `desktop session-scope` output for each batch
/// (internal/desktop/widget_summary_test.go), keyed by confirmed default.
struct WidgetBatchFixture: Decodable {
	struct OracleRow: Decodable, Equatable { let count: Int; let unknown: Int }
	let asOf: String
	let batches: [String: [DesktopSessionScopeViewV1]]
	let popover: DesktopSessionScopeViewV1
	let oracle: [String: [String: OracleRow]]

	enum CodingKeys: String, CodingKey { case asOf = "as_of", batches, popover, oracle }

	init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		asOf = try container.decode(String.self, forKey: .asOf)
		let raw = try container.decode([String: [AnyEnvelope]].self, forKey: .batches)
		batches = raw.mapValues { $0.map(\.view) }
		popover = try container.decode(AnyEnvelope.self, forKey: .popover).view
		oracle = try container.decode([String: [String: OracleRow]].self, forKey: .oracle)
	}

	/// Decodes one envelope through the production decoder.
	struct AnyEnvelope: Decodable {
		let view: DesktopSessionScopeViewV1
		init(from decoder: Decoder) throws {
			let value = try decoder.singleValueContainer().decode(JSONValue.self)
			view = try decodeDesktopSessionScopeEnvelopeV1(JSONEncoder().encode(value))
		}
	}

	static func load() throws -> WidgetBatchFixture {
		try JSONDecoder().decode(WidgetBatchFixture.self, from: desktopFixtureData("session-scope-batch.json"))
	}
}

/// A minimal JSON tree so a fixture envelope can be re-encoded byte-for-byte
/// enough for the production envelope decoder.
indirect enum JSONValue: Codable {
	case null, bool(Bool), number(Double), int(Int64), string(String), array([JSONValue]), object([String: JSONValue])

	init(from decoder: Decoder) throws {
		let container = try decoder.singleValueContainer()
		if container.decodeNil() { self = .null }
		else if let value = try? container.decode(Bool.self) { self = .bool(value) }
		else if let value = try? container.decode(Int64.self) { self = .int(value) }
		else if let value = try? container.decode(Double.self) { self = .number(value) }
		else if let value = try? container.decode(String.self) { self = .string(value) }
		else if let value = try? container.decode([JSONValue].self) { self = .array(value) }
		else { self = .object(try container.decode([String: JSONValue].self)) }
	}

	func encode(to encoder: Encoder) throws {
		var container = encoder.singleValueContainer()
		switch self {
		case .null: try container.encodeNil()
		case let .bool(value): try container.encode(value)
		case let .number(value): try container.encode(value)
		case let .int(value): try container.encode(value)
		case let .string(value): try container.encode(value)
		case let .array(value): try container.encode(value)
		case let .object(value): try container.encode(value)
		}
	}
}

/// Answers each selection from a scripted table of views and records every
/// read, so a test sees exactly which selections, pins and instants the host
/// asked for. `override` replaces the answer for one read index.
actor ScriptedWidgetScopeReader: WidgetSessionScopeReading {
	struct Read: Equatable, Sendable {
		let selection: DesktopSessionScopeSelectionV1
		let generationID: String?
		let asOf: String
	}

	private var views: [DesktopSessionScopeSelectionV1: DesktopSessionScopeViewV1]
	private var overrides: [Int: Result<DesktopSessionScopeViewV1, HelperExecutionError>]
	private(set) var reads = [Read]()

	init(
		views: [DesktopSessionScopeViewV1],
		overrides: [Int: Result<DesktopSessionScopeViewV1, HelperExecutionError>] = [:]
	) {
		self.views = Dictionary(uniqueKeysWithValues: views.compactMap { view in view.selection.map { ($0, view) } })
		self.overrides = overrides
	}

	func replace(_ views: [DesktopSessionScopeViewV1]) {
		self.views = Dictionary(uniqueKeysWithValues: views.compactMap { view in view.selection.map { ($0, view) } })
	}

	func widgetSessionScopeView(
		_ selection: DesktopSessionScopeSelectionV1, generationID: String?, asOf: String
	) async throws -> DesktopSessionScopeViewV1 {
		let index = reads.count
		reads.append(Read(selection: selection, generationID: generationID, asOf: asOf))
		if let override = overrides[index] { return try override.get() }
		guard let view = views[selection] else { throw HelperExecutionError.malformedOutput }
		return view
	}
}

/// Answers the whole batch in one read, as the production runner does: one
/// scripted answer per attempt, the last one repeating. A single-selection
/// read is counted and fails, so a test sees that the batch form was used.
actor ScriptedWidgetBatchReader: WidgetSessionScopeReading {
	struct BatchRead: Equatable, Sendable {
		let scope: DesktopSessionScopeV1
		let asOf: String
	}

	private var answers: [Result<[DesktopSessionScopeViewV1], HelperExecutionError>]
	private let delivery: (publication: String, batch: WidgetSessionScopeDelivery)?
	private(set) var batchReads = [BatchRead]()
	private(set) var singleReads = 0
	private(set) var deliveryAsks = [String]()

	init(_ answers: [Result<[DesktopSessionScopeViewV1], HelperExecutionError>],
		delivery: (publication: String, batch: WidgetSessionScopeDelivery)? = nil) {
		self.answers = answers
		self.delivery = delivery
	}

	func widgetSessionScopeDelivered(publication: String) async -> WidgetSessionScopeDelivery? {
		deliveryAsks.append(publication)
		return delivery?.publication == publication ? delivery?.batch : nil
	}

	func widgetSessionScopeView(
		_: DesktopSessionScopeSelectionV1, generationID _: String?, asOf _: String
	) async throws -> DesktopSessionScopeViewV1 {
		singleReads += 1
		throw HelperExecutionError.malformedOutput
	}

	func widgetSessionScopeBatch(scope: DesktopSessionScopeV1, asOf: String) async throws -> [DesktopSessionScopeViewV1]? {
		batchReads.append(BatchRead(scope: scope, asOf: asOf))
		let answer = answers.count > 1 ? answers.removeFirst() : answers[0]
		return try answer.get()
	}
}

/// Re-encodes a view with JSON edits, through the production decoder.
func editedView(_ view: DesktopSessionScopeViewV1, _ edit: (inout [String: Any]) -> Void) throws -> DesktopSessionScopeViewV1 {
	var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(view)) as? [String: Any])
	edit(&object)
	let envelope: [String: Any] = ["schema_version": 1, "command": "desktop.session-scope", "generated_at": "2026-08-13T10:00:00Z",
		"data": object, "warnings": [String](), "partial": !(object["available"] as? Bool ?? false)]
	return try decodeDesktopSessionScopeEnvelopeV1(JSONSerialization.data(withJSONObject: envelope))
}

let widgetBatchNow: @Sendable () -> Date = { ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")! }

final class WidgetSessionScopeBatchTests: XCTestCase {
	/// A reader with the batch form is asked once per attempt and never for a
	/// single selection: a publication starts one helper for all selections.
	func testABatchReaderIsAskedOnceAndItsAnswerMatchesTheOracle() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let reader = ScriptedWidgetBatchReader([.success(views)])
		let collected = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collectWithViews(default: views[0].default)
		guard case let .accepted(set) = collected.outcome else { return XCTFail("\(collected.outcome)") }
		XCTAssertEqual(collected.views, views)
		XCTAssertEqual(set.items.count, 12)
		for item in set.items {
			let row = try XCTUnwrap(fixture.oracle["auxiliary"]?["\(item.client)/\(item.period)"])
			XCTAssertEqual(item.count, row.count, "\(item.client)/\(item.period)")
			XCTAssertEqual(item.publicationID, "fixture-session-scope-generation-auxiliary")
			XCTAssertEqual(item.generatedAt, fixture.asOf)
		}
		let batchReads = await reader.batchReads
		let singleReads = await reader.singleReads
		XCTAssertEqual(batchReads, [ScriptedWidgetBatchReader.BatchRead(scope: .auxiliary, asOf: fixture.asOf)])
		XCTAssertEqual(singleReads, 0)
	}

	/// A batch the publication's producer handed over is taken as it is, at
	/// its own instant, and no read is started. It is asked for only by the
	/// publication being published.
	func testADeliveredBatchIsAcceptedWithoutAnyRead() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let delivery = WidgetSessionScopeDelivery(asOf: fixture.asOf, views: views)
		let reader = ScriptedWidgetBatchReader([.failure(.timedOut)], delivery: ("publication-a", delivery))
		// The collector's own clock is elsewhere: the delivery's instant rules.
		let collector = WidgetSessionScopeBatchCollector(reader: reader, now: { Date(timeIntervalSince1970: 0) })
		let collected = await collector.collectWithViews(default: views[0].default, publication: "publication-a")
		guard case let .accepted(set) = collected.outcome else { return XCTFail("\(collected.outcome)") }
		XCTAssertEqual(collected.views, views)
		XCTAssertEqual(set.items.map(\.generatedAt), Array(repeating: fixture.asOf, count: 12))
		var batchReads = await reader.batchReads
		var singleReads = await reader.singleReads
		XCTAssertEqual(batchReads.count, 0)
		XCTAssertEqual(singleReads, 0)

		// Another publication has no delivery, and without a publication none
		// is asked for: both read the batch themselves.
		let other = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow)
			.collect(default: views[0].default, publication: "publication-b")
		XCTAssertEqual(other, .rejected(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable))
		_ = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: views[0].default)
		batchReads = await reader.batchReads
		singleReads = await reader.singleReads
		let asks = await reader.deliveryAsks
		XCTAssertEqual(batchReads.count, 2)
		XCTAssertEqual(singleReads, 0)
		XCTAssertEqual(asks, ["publication-a", "publication-b"])
	}

	/// A delivered batch passes the same checks as a read one. One that fails
	/// them — another scope, another default, a spliced generation, a short
	/// answer — is dropped and the batch is read, with its full retry budget.
	func testAnUnacceptableDeliveredBatchFallsBackToReading() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let otherScope = fixture.batches.keys.sorted().first { $0 != "auxiliary" }
		let work = try XCTUnwrap(otherScope.flatMap { fixture.batches[$0] })
		var foreign = views
		foreign[4] = try editedView(views[4]) { $0["generation_id"] = "fixture-session-scope-generation-other" }
		for bad in [work, foreign, Array(views.dropLast()), [DesktopSessionScopeViewV1]()] {
			let reader = ScriptedWidgetBatchReader([.success(foreign), .success(views)],
				delivery: ("publication-a", WidgetSessionScopeDelivery(asOf: fixture.asOf, views: bad)))
			let collected = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow)
				.collectWithViews(default: views[0].default, publication: "publication-a")
			guard case .accepted = collected.outcome else { return XCTFail("\(collected.outcome)") }
			XCTAssertEqual(collected.views, views)
			let batchReads = await reader.batchReads
			XCTAssertEqual(batchReads.count, 2, "the delivery does not spend a retry")
		}
	}

	/// The batch answer is verified view by view exactly like single reads: a
	/// missing, reordered or foreign-generation view discards the candidate,
	/// with at most two retries and never a fallback to single reads.
	func testAnInconsistentBatchAnswerIsDiscardedAndRetriedAtMostTwice() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		var reordered = views
		reordered.swapAt(1, 2)
		var foreign = views
		foreign[4] = try editedView(views[4]) { $0["generation_id"] = "fixture-session-scope-generation-other" }
		for bad in [Array(views.dropLast()), reordered, foreign, views + [views[0]]] {
			let reader = ScriptedWidgetBatchReader([.success(bad)])
			let outcome = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: views[0].default)
			XCTAssertEqual(outcome, .rejected(reason: AppGroupSessionScopeSummaryReason.batchInconsistent))
			let batchReads = await reader.batchReads
			let singleReads = await reader.singleReads
			XCTAssertEqual(batchReads.count, 3, "three attempts, never more")
			XCTAssertEqual(singleReads, 0)
		}
	}

	/// Go pins the batch itself: when the generation moves mid-batch the later
	/// views come back unavailable, and the next attempt's whole batch is taken.
	func testABatchCutByAMovedGenerationRetriesThenSucceeds() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		var cut = views
		for index in 4 ..< cut.count {
			cut[index] = try editedView(views[index]) { object in
				for key in ["counts", "origin_coverage", "publication_id", "generation_id", "generated_at"] { object[key] = NSNull() }
				object["available"] = false
				object["reason"] = "generation_unavailable"
				object["recent"] = [Any]()
			}
		}
		let reader = ScriptedWidgetBatchReader([.success(cut), .success(views)])
		let collected = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collectWithViews(default: views[0].default)
		guard case let .accepted(set) = collected.outcome else { return XCTFail("\(collected.outcome)") }
		XCTAssertEqual(set.items.count, 12)
		XCTAssertEqual(collected.views, views)
		let batchReads = await reader.batchReads
		XCTAssertEqual(batchReads.count, 2)
	}

	func testAFailedBatchReadRejectsWithoutRetryOrSingleReads() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let reader = ScriptedWidgetBatchReader([.failure(.timedOut)])
		let collected = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collectWithViews(default: views[0].default)
		XCTAssertEqual(collected.outcome, .rejected(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable))
		XCTAssertTrue(collected.views.isEmpty)
		let batchReads = await reader.batchReads
		let singleReads = await reader.singleReads
		XCTAssertEqual(batchReads.count, 1)
		XCTAssertEqual(singleReads, 0)
	}

	/// An accepted batch hands back the twelve complete views it was built from,
	/// one per client and period; a rejected one hands back none.
	func testAnAcceptedBatchKeepsItsCompleteViewsAndARejectedOneKeepsNone() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let defaults = try XCTUnwrap(views.first?.default)
		let collector = WidgetSessionScopeBatchCollector(reader: ScriptedWidgetScopeReader(views: views), now: widgetBatchNow)
		let accepted = await collector.collectWithViews(default: defaults)
		guard case .accepted = accepted.outcome else { return XCTFail("the producer's batch was rejected") }
		XCTAssertEqual(accepted.views.count, 12)
		XCTAssertEqual(Set(accepted.views.compactMap(\.selection)).count, 12)
		XCTAssertEqual(Set(accepted.views.compactMap(\.selection?.scope)), [.auxiliary])
		XCTAssertTrue(accepted.views.allSatisfy(\.available))

		let rejected = await collector.collectWithViews(default: .unconfirmed)
		guard case .rejected = rejected.outcome else { return XCTFail("an unconfirmed default started a batch") }
		XCTAssertTrue(rejected.views.isEmpty)
	}

	func testGoBatchBecomesTwelveWhitelistedSummariesThatMatchTheOracle() async throws {
		let fixture = try WidgetBatchFixture.load()
		let reader = ScriptedWidgetScopeReader(views: try XCTUnwrap(fixture.batches["auxiliary"]))
		let collector = WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow)
		let defaults = try XCTUnwrap(fixture.batches["auxiliary"]?.first?.default)

		guard case let .accepted(set) = await collector.collect(default: defaults) else {
			return XCTFail("the producer's batch was rejected")
		}
		XCTAssertFalse(set.stale)
		XCTAssertNil(set.reason)
		XCTAssertEqual(set.items.count, 12)
		for item in set.items {
			let row = try XCTUnwrap(fixture.oracle["auxiliary"]?["\(item.client)/\(item.period)"])
			XCTAssertEqual(item.scope, .auxiliary)
			XCTAssertEqual(item.count, row.count, "\(item.client)/\(item.period)")
			XCTAssertEqual(item.unknownCount, 0, "Auxiliary unknown is 0")
			XCTAssertEqual(item.publicationID, "fixture-session-scope-generation-auxiliary")
			XCTAssertEqual(item.generatedAt, fixture.asOf)
		}
		// all × today first fixes the generation; the remaining eleven pin it, and
		// every read shares one instant.
		let reads = await reader.reads
		XCTAssertEqual(reads.count, 12)
		XCTAssertEqual(reads.first?.selection, DesktopSessionScopeSelectionV1(scope: .auxiliary, client: "all", period: "today"))
		XCTAssertNil(reads.first?.generationID)
		XCTAssertEqual(Set(reads.dropFirst().map(\.generationID)), ["fixture-session-scope-generation-auxiliary"])
		XCTAssertEqual(Set(reads.map(\.asOf)), [fixture.asOf])
		XCTAssertEqual(Set(reads.map(\.selection.scope)), [.auxiliary])

		// Serialization allowlist: only aggregates and safe identity/time.
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let data = try JSONEncoder().encode(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: set))
		let root = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
		let summary = try XCTUnwrap(root["session_scope_summary"] as? [String: Any])
		XCTAssertEqual(Set(summary.keys), ["stale", "reason", "items"])
		for item in try XCTUnwrap(summary["items"] as? [[String: Any]]) {
			XCTAssertEqual(Set(item.keys), ["available", "scope", "count", "unknown_count", "client", "period", "publication_id", "generated_at"])
		}
		let encoded = String(decoding: data, as: UTF8.self)
		for forbidden in ["session_id", "claude-10", "codex-0", "\"project", "synthetic", "recent", "origin", "revision", "request_id", "read_vector", "override"] {
			XCTAssertFalse(encoded.contains(forbidden), forbidden)
		}
	}

	func testUnconfirmedDefaultStartsNoBatch() async throws {
		let fixture = try WidgetBatchFixture.load()
		let reader = ScriptedWidgetScopeReader(views: try XCTUnwrap(fixture.batches["auxiliary"]))
		let collector = WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow)
		let outcome = await collector.collect(default: .unconfirmed)
		XCTAssertEqual(outcome, .rejected(reason: AppGroupSessionScopeSummaryReason.defaultUnconfirmed))
		let reads = await reader.reads
		XCTAssertTrue(reads.isEmpty)
	}

	func testMovedGenerationDiscardsTheBatchAndRetriesAtMostTwice() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let moved = try editedView(views[4]) { $0["generation_id"] = "fixture-session-scope-generation-other" }
		let reader = ScriptedWidgetScopeReader(views: views, overrides: [4: .success(moved), 9: .success(moved), 14: .success(moved)])
		let outcome = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: views[0].default)
		XCTAssertEqual(outcome, .rejected(reason: AppGroupSessionScopeSummaryReason.batchInconsistent))
		let reads = await reader.reads
		XCTAssertEqual(reads.count, 15, "three attempts of five reads, never more")
	}

	func testGoReportingThePinnedGenerationUnavailableRetriesThenSucceeds() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let unavailable = try editedView(views[3]) { object in
			for key in ["counts", "origin_coverage", "publication_id", "generation_id", "generated_at"] { object[key] = NSNull() }
			object["available"] = false
			object["reason"] = "generation_unavailable"
			object["recent"] = [Any]()
		}
		let reader = ScriptedWidgetScopeReader(views: views, overrides: [3: .success(unavailable)])
		let outcome = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: views[0].default)
		guard case let .accepted(set) = outcome else { return XCTFail("\(outcome)") }
		XCTAssertEqual(set.items.count, 12)
		let reads = await reader.reads
		XCTAssertEqual(reads.count, 4 + 12)
		XCTAssertNil(reads[4].generationID, "a retry starts a new batch identity")
	}

	func testChangedDefaultDiscardsTheBatchAndTheRetryUsesTheNewDefault() async throws {
		let fixture = try WidgetBatchFixture.load()
		let auxiliary = try XCTUnwrap(fixture.batches["auxiliary"])
		let all = try XCTUnwrap(fixture.batches["all"])
		// The host read Auxiliary; Go reports All as saved on the third read,
		// and answers every later read from the All generation.
		var overrides: [Int: Result<DesktopSessionScopeViewV1, HelperExecutionError>] = [2: .success(all[2])]
		for (offset, view) in all.enumerated() { overrides[3 + offset] = .success(view) }
		let reader = ScriptedWidgetScopeReader(views: auxiliary, overrides: overrides)
		let outcome = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: auxiliary[0].default)
		guard case let .accepted(set) = outcome else { return XCTFail("\(outcome)") }
		XCTAssertEqual(Set(set.items.map(\.scope)), [.all], "the retry used the newly confirmed default")
		let reads = await reader.reads
		XCTAssertEqual(reads.count, 3 + 12)
		XCTAssertEqual(Set(reads.dropFirst(3).map(\.selection.scope)), [.all])
		for item in set.items {
			XCTAssertEqual(item.count, fixture.oracle["all"]?["\(item.client)/\(item.period)"]?.count)
		}
	}

	func testMismatchedSelectionTimeOrAuxiliaryUnknownRejectsTheWholeBatch() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let edits: [(String, (inout [String: Any]) -> Void)] = [
			("time", { $0["generated_at"] = "2026-08-13T10:00:01Z" }),
			("selection", { $0["selection"] = ["scope": "auxiliary", "client": "claude", "period": "30d"] }),
		]
		for (name, edit) in edits {
			let bad = try editedView(views[5], edit)
			let reader = ScriptedWidgetScopeReader(views: views, overrides: [5: .success(bad), 11: .success(bad), 17: .success(bad)])
			let outcome = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: views[0].default)
			XCTAssertEqual(outcome, .rejected(reason: AppGroupSessionScopeSummaryReason.batchInconsistent), name)
		}
		let unknown = try editedView(views[5]) { object in
			var coverage = object["origin_coverage"] as? [String: Any] ?? [:]
			coverage["unknown_count"] = 1
			object["origin_coverage"] = coverage
		}
		let reader = ScriptedWidgetScopeReader(views: views, overrides: [5: .success(unknown)])
		let outcome = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: views[0].default)
		XCTAssertEqual(outcome, .rejected(reason: AppGroupSessionScopeSummaryReason.batchInconsistent))
		let reads = await reader.reads
		XCTAssertEqual(reads.count, 6, "an inconsistent answer is not retried")
	}

	func testHelperFailureRejectsWithoutRetryAndIncompleteCoverageIsUnknown() async throws {
		let fixture = try WidgetBatchFixture.load()
		let all = try XCTUnwrap(fixture.batches["all"])
		let failing = ScriptedWidgetScopeReader(views: all, overrides: [7: .failure(.timedOut)])
		let failed = await WidgetSessionScopeBatchCollector(reader: failing, now: widgetBatchNow).collect(default: all[0].default)
		XCTAssertEqual(failed, .rejected(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable))
		let failedReads = await failing.reads
		XCTAssertEqual(failedReads.count, 8)

		let partial = try all.map { view in
			try editedView(view) { object in
				var coverage = object["origin_coverage"] as? [String: Any] ?? [:]
				coverage["complete"] = false
				coverage["reasons"] = ["origin_source_unavailable"]
				object["origin_coverage"] = coverage
			}
		}
		let reader = ScriptedWidgetScopeReader(views: partial)
		guard case let .accepted(set) = await WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow).collect(default: all[0].default) else {
			return XCTFail("partial coverage still has trusted counts")
		}
		XCTAssertTrue(set.items.allSatisfy { $0.unknownCount == nil }, "incomplete coverage is unknown, never 0")
		XCTAssertEqual(set.items.map(\.count), all.compactMap { $0.counts?.sessions })
		let encoded = String(decoding: try JSONEncoder().encode(set), as: UTF8.self)
		XCTAssertTrue(encoded.contains("\"unknown_count\":null"), "null is written, not omitted")
	}

	func testUnsafeReasonsAreWrittenAsTheGenericCode() {
		XCTAssertEqual(AppGroupSessionScopeSummarySetV1.unavailable("/Users/example/claude-mem.db").reason, "selection_unavailable")
		XCTAssertEqual(AppGroupSessionScopeSummarySetV1.unavailable("default_unconfirmed").reason, "default_unconfirmed")
	}

	func testHelperArgumentsCarryThePinAndTheInstant() {
		let selection = DesktopSessionScopeSelectionV1(scope: .auxiliary, client: "codex", period: "7d")
		XCTAssertEqual(
			EmbeddedHelperRunner.sessionScopeArguments(selection, recentLimit: 1, generationID: "g", asOf: "2026-08-13T10:00:00Z"),
			["--format", "json", "desktop", "session-scope", "--scope", "auxiliary", "--client", "codex", "--period", "7d",
			 "--recent-limit", "1", "--generation-id", "g", "--as-of", "2026-08-13T10:00:00Z"]
		)
		XCTAssertEqual(
			EmbeddedHelperRunner.sessionScopeArguments(selection, recentLimit: 5),
			["--format", "json", "desktop", "session-scope", "--scope", "auxiliary", "--client", "codex", "--period", "7d", "--recent-limit", "5"]
		)
	}

	func testSummaryChangeReloadsOnlyMagnitude() async throws {
		let fixture = try WidgetBatchFixture.load()
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let recorder = TimelineReloadRecorder()
		let publisher = WidgetSnapshotPublisher(store: AppGroupSnapshotStore(directoryURL: temporaryDirectory), reloader: WidgetTimelineReloader { recorder.record($0) })
		guard case let .accepted(set) = await WidgetSessionScopeBatchCollector(
			reader: ScriptedWidgetScopeReader(views: try XCTUnwrap(fixture.batches["auxiliary"])), now: widgetBatchNow
		).collect(default: try XCTUnwrap(fixture.batches["auxiliary"]?[0].default)) else { return XCTFail() }

		_ = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: set), generation: 1)
		let stale = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: set.retained(reason: "default_changed")), generation: 2)
		XCTAssertEqual(stale, .published(affectedKinds: [.magnitude]))
		let unchanged = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: set.retained(reason: "default_changed")), generation: 3)
		XCTAssertEqual(unchanged, .published(affectedKinds: []))
		let retained = await publisher.retainedSessionScopeSummary()
		XCTAssertEqual(retained?.items, set.items)
	}

	/// ASC-WS-R1-F2/F3: a publisher reading the App Group file before its
	/// first publication keeps nothing the Widget would reject — a missing
	/// unknown_count or an unknown reason — while an explicit null is kept and
	/// re-encoded as null.
	func testPublisherRetentionReadsTheFileWithTheWidgetRules() async throws {
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let item = AppGroupSessionScopeSummaryV1(
			scope: .work, count: 5, unknownCount: 2, client: "codex", period: "7d", publicationID: "g", generatedAt: "2026-08-13T10:00:00Z"
		)
		func publisher(_ edit: (inout [String: Any]) -> Void) throws -> WidgetSnapshotPublisher {
			let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
			addTeardownBlock { try? FileManager.default.removeItem(at: directory) }
			let store = AppGroupSnapshotStore(directoryURL: directory)
			try store.write(AppGroupDesktopSnapshotV1(
				envelope: envelope, sessionScopeSummary: AppGroupSessionScopeSummarySetV1(stale: false, reason: nil, items: [item])
			))
			let path = directory.appendingPathComponent(AppGroupSnapshotStore.fileName)
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: path)) as? [String: Any])
			var set = try XCTUnwrap(object["session_scope_summary"] as? [String: Any])
			edit(&set)
			object["session_scope_summary"] = set
			try JSONSerialization.data(withJSONObject: object).write(to: path)
			return WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { _ in })
		}
		func editItem(_ change: @escaping (inout [String: Any]) -> Void) -> (inout [String: Any]) -> Void {
			{ set in
				var items = set["items"] as? [[String: Any]] ?? []
				change(&items[0])
				set["items"] = items
			}
		}
		let rejected: [(String, (inout [String: Any]) -> Void)] = [
			("missing unknown_count", editItem { $0.removeValue(forKey: "unknown_count") }),
			("unknown above count", editItem { $0["unknown_count"] = 6 }),
			("auxiliary unknown", editItem { $0["scope"] = "auxiliary" }),
			("no publication", editItem { $0["publication_id"] = "" }),
			("bad time", editItem { $0["generated_at"] = "yesterday" }),
			("not available", editItem { $0["available"] = false }),
			("unknown reason", { $0["reason"] = "future_reason" }),
		]
		for (name, edit) in rejected {
			let candidate = try publisher(edit)
			let retained = await candidate.retainedSessionScopeSummary()
			XCTAssertNil(retained, name)
			let last = await candidate.lastSessionScopeSummary()
			XCTAssertNil(last, "\(name): the reuse path falls back to unavailable, never the malformed set")
		}

		let explicit = try publisher(editItem { $0["unknown_count"] = NSNull() })
		let keptValue = await explicit.retainedSessionScopeSummary()
		let kept = try XCTUnwrap(keptValue)
		XCTAssertEqual(kept.items.map(\.unknownCount), [nil])
		let encoded = String(decoding: try JSONEncoder().encode(kept.retained(reason: "selection_unavailable")), as: UTF8.self)
		XCTAssertTrue(encoded.contains("\"unknown_count\":null"), encoded)
		XCTAssertTrue(encoded.contains("\"stale\":true"), encoded)

		let known = try publisher { $0["reason"] = "selection_stale"; $0["stale"] = true }
		let knownRetained = await known.retainedSessionScopeSummary()
		XCTAssertEqual(knownRetained?.items, [item], "a known reason keeps a well-formed set")
	}
}
