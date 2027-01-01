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

// MARK: quota-stability — authorized quota publication

final class AppGroupSnapshotStoreTestsQuotaAuthorization: XCTestCase {
	private typealias Object = [String: Any]

	/// One isolated App Group with a manual clock, a recorder and switches
	/// that fail chosen file operations.
	private final class Harness: @unchecked Sendable {
		let directory: URL
		let reloads = TimelineReloadRecorder()
		private let lock = NSLock()
		private var time: TimeInterval = 1000
		private var steps = [AppGroupQuotaOperation]()
		private var hook: @Sendable (AppGroupQuotaOperation) throws -> Void = { _ in }
		private var replaceable = true

		init(_ directory: URL) { self.directory = directory }

		var uptime: TimeInterval {
			get { lock.withLock { time } }
			set { lock.withLock { time = newValue } }
		}
		var operations: [AppGroupQuotaOperation] { lock.withLock { steps } }
		func clearOperations() { lock.withLock { steps = [] } }
		func onOperation(_ body: @escaping @Sendable (AppGroupQuotaOperation) throws -> Void) { lock.withLock { hook = body } }
		func fail(_ failing: @escaping @Sendable (AppGroupQuotaOperation) -> Bool) {
			onOperation { if failing($0) { throw ReplacementError.failed } }
		}
		func recover() { onOperation { _ in } }
		/// Whether the shared file can be replaced.
		var replacesFile: Bool {
			get { lock.withLock { replaceable } }
			set { lock.withLock { replaceable = newValue } }
		}

		var store: AppGroupSnapshotStore {
			AppGroupSnapshotStore(directoryURL: directory, atomicReplace: { [self] source, destination in
				guard replacesFile, rename(source.path, destination.path) == 0 else { throw ReplacementError.failed }
			}, beforeQuotaOperation: { [self] operation in
				let current = lock.withLock { steps.append(operation); return hook }
				try current(operation)
			})
		}
		/// A new process: nothing but the files is carried over.
		func publisher(now: Date = Date(timeIntervalSince1970: 1_791_806_400), beforeCommit: @escaping @Sendable () async throws -> Void = {}) -> WidgetSnapshotPublisher {
			WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { [reloads] in reloads.record($0) },
				now: { now }, uptime: { [self] in uptime }, beforeCommit: beforeCommit)
		}
		var quotaReloads: Int { reloads.calls.filter { $0.contains(.quota) }.count }
		var reader: AppGroupQuotaReader { AppGroupQuotaReader(directoryURL: directory) }
		func percents(_ client: String) -> [Double?]? {
			reader.read()?.subscription.clients.first { $0.client == client }?.windows.map(\.usedPercent)
		}
		func reason(_ client: String) -> DesktopQuotaContextV1.Reason? {
			reader.read()?.subscription.clients.first { $0.client == client }?.quotaContext.value?.reason
		}
		func receipts() throws -> AppGroupQuotaReceipts { try store.quotaState().receipts }
		func slot(_ client: String) throws -> AppGroupQuotaFaults.Slot { try XCTUnwrap(store.quotaState().faults.slots[client]) }
		/// The quota section of the shared file.
		func oldSlot() throws -> AppGroupSubscriptionV1 {
			try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: Data(contentsOf: store.snapshotURL)).subscription
		}
		func oldPercents(_ client: String = "claude") throws -> [Double?]? {
			try oldSlot().clients.first { $0.client == client }?.windows.map(\.usedPercent)
		}
		/// What the Widget reads for a client: published figures, or old ones.
		func shownPercents(_ client: String) -> [Double?]? {
			guard case let .known(snapshot) = store.readExisting() else { return nil }
			return snapshot.subscription.recordsWithFigures[client]?.windows.map(\.usedPercent)
		}
		var decided: Set<String> { reader.decided().clients }
		func files() throws -> [String: Data] {
			try Dictionary(uniqueKeysWithValues: FileManager.default.contentsOfDirectory(atPath: directory.path).map {
				try ($0, Data(contentsOf: directory.appendingPathComponent($0)))
			})
		}
		/// Copies the App Group as a process ending right now would leave it.
		func image(named name: String) throws -> Harness {
			let copy = directory.deletingLastPathComponent().appendingPathComponent(name)
			try FileManager.default.copyItem(at: directory, to: copy)
			return Harness(copy)
		}
	}

	private struct Reading {
		var percent: Double = 40
		var kind = "snapshot"
		var reason: String?
		var generation = 1
		var sequence = 5
		var rejectedThrough: Int?
		/// A current sign-in every window was read under.
		var email: String?
		var until = "2026-10-12T12:10:00Z"
		var attributed = true
		var windows = true
	}

	private func harness() throws -> Harness {
		let parent = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		try FileManager.default.createDirectory(at: parent, withIntermediateDirectories: true)
		addTeardownBlock { try? FileManager.default.removeItem(at: parent) }
		return Harness(parent.appendingPathComponent("group"))
	}

	private func producerSection(_ name: String) throws -> Object {
		try XCTUnwrap((JSONSerialization.jsonObject(with: producerFixtureData("quota-presentation.json")) as? [String: Object])?[name])
	}

	private func section(_ readings: [String: Reading], root: String = "1:1", epoch: Int = 1, edit: (inout Object) -> Void = { _ in }) throws -> DesktopSubscriptionSnapshotV1 {
		var object = try producerSection("readings")
		var presentation = try XCTUnwrap(object["presentation"] as? Object)
		presentation["root"] = root
		var transaction = try XCTUnwrap(presentation["transaction"] as? Object)
		transaction["core_epoch"] = epoch
		presentation["transaction"] = transaction
		let clients = try XCTUnwrap(presentation["clients"] as? [Object])
		presentation["clients"] = try clients.map { source in
			var client = source
			let reading = try XCTUnwrap(readings[XCTUnwrap(client["client"] as? String)] ?? Reading())
			var delivery = try XCTUnwrap(client["delivery"] as? Object)
			(delivery["kind"], delivery["reason"], delivery["generation"], delivery["sequence"]) = (reading.kind, reading.reason as Any, reading.generation, reading.sequence)
			delivery["rejected_through"] = reading.rejectedThrough as Any
			delivery["permanent"] = reading.kind == "withdrawal"
			client["delivery"] = delivery
			(client["failure"], client["applicable_reason"], client["tightest_window_key"]) = (NSNull(), NSNull(), NSNull())
			let signed = reading.email != nil && reading.attributed
			client["windows"] = reading.kind == "withdrawal" || !reading.windows ? [] : try XCTUnwrap(client["windows"] as? [Object]).enumerated().map { index, window in
				var window = window
				var display = try XCTUnwrap(window["display"] as? Object)
				display["attributed"] = signed || reading.email != nil && index == 0
				(window["used_percent"], window["display"]) = (reading.percent + Double(index), display)
				return window
			}
			if let email = reading.email {
				client["attribution_confirmed"] = true
				client["plan_display"] = ["state": "known", "name": "Plus", "short_name": "Plus", "basis": "mapping", "source": "codex_rate_limits", "raw": [], "reason": NSNull()]
				client["identity"] = ["state": "identified", "freshness": "current", "current_until": reading.until, "email_masked": email,
					"quota_association": "confirmed", "organization_name": "private-organization-sentinel", "source": "codex_rate_limits"]
				if client["client"] as? String == "claude" { delivery["comparison"] = "same" }
			} else if reading.kind == "snapshot", !reading.windows, client["client"] as? String != "antigravity" {
				// The producer always says that it has not asked yet.
				client["identity"] = ["state": "unknown", "unknown_reason": "never_probed", "freshness": "last_read", "source": "codex_account_read"]
				delivery["comparison"] = NSNull()
			}
			client["delivery"] = delivery
			return client
		}
		edit(&presentation)
		object["presentation"] = presentation
		let section = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		XCTAssertNotNil(section.delivery, "a section the decoder withheld proves nothing")
		return section
	}

	private let page = Result { try decodeDesktopWireEnvelopeV1(producerFixtureData("snapshot-complete.json")) }
	private let at = Date(timeIntervalSince1970: 1_791_806_400) // 2026-10-12T12:00:00Z

	private func snapshot(_ section: DesktopSubscriptionSnapshotV1) throws -> AppGroupDesktopSnapshotV1 {
		try AppGroupDesktopSnapshotV1(envelope: page.get().replacingSubscription(section), publicationTime: at)
	}

	private func snapshot(_ readings: [String: Reading] = [:], root: String = "1:1", epoch: Int = 1, edit: (inout Object) -> Void = { _ in }) throws -> AppGroupDesktopSnapshotV1 {
		try snapshot(section(readings, root: root, epoch: epoch, edit: edit))
	}

	func testR2CurrentRootCanBeVerifiedAgainWithANewReading() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10)], root: "1:1"), generation: 1)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 50)], root: "2:2"), generation: 2)
		XCTAssertEqual(h.percents("claude"), [50, 51])
		let live = try snapshot(["claude": Reading(percent: 80, sequence: 8)], root: "1:1") {
			var transaction = $0["transaction"] as! Object
			transaction["revision"] = 90
			transaction["mono"] = 101
			$0["transaction"] = transaction
		}
		_ = await h.publisher(now: at).publish(live, generation: 1)
		XCTAssertEqual(h.percents("claude"), [80, 81], "a newly verified active root must accept a new qualifying observation")
		_ = await h.publisher(now: at).publish(try snapshot(root: "2:2"), generation: 1)
		XCTAssertEqual(h.percents("claude"), [80, 81], "late B cannot switch back")
		let next = try snapshot(["claude": Reading(percent: 90, sequence: 9)], root: "2:2") {
			var tx = $0["transaction"] as! Object
			tx["revision"] = 40
			tx["mono"] = 102
			$0["transaction"] = tx
		}
		_ = await h.publisher(now: at).publish(next, generation: 1)
		XCTAssertEqual(h.percents("claude"), [90, 91])
	}

	func testR2NewVerificationStampAloneDoesNotRewriteWidgetDrafts() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		func input(_ mono: Int) throws -> AppGroupDesktopSnapshotV1 {
			try snapshot { payload in
				var transaction = payload["transaction"] as! Object
				transaction["mono"] = mono
				payload["transaction"] = transaction
			}
		}
		_ = await publisher.publish(try input(100), generation: 1)
		let before = try h.receipts()
		let original = try h.receipts().clients["claude"]?.publicationID
		h.clearOperations()
		_ = await publisher.publish(try input(101), generation: 2)
		XCTAssertFalse(h.operations.contains(.writeDraft(client: "claude")))
		XCTAssertEqual(h.operations, [])
		XCTAssertEqual(try h.receipts(), before)
		XCTAssertEqual(try h.receipts().clients["claude"]?.publicationID, original)
		XCTAssertEqual(h.percents("claude"), [40, 41])
	}

	func testR2UnselectedClientNeedsNoVerificationHeartbeat() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		for stamp in [100, 101] {
			let input = try snapshot { payload in
				var tx = payload["transaction"] as! Object
				tx["mono"] = stamp
				payload["transaction"] = tx
				payload["selected_clients"] = ["codex", "claude"]
			}
			h.clearOperations()
			_ = await publisher.publish(input, generation: UInt64(stamp))
			XCTAssertEqual(try h.receipts().clients["antigravity"]?.reason, .notSelected)
			if stamp == 101 { XCTAssertEqual(h.operations, []) }
		}
	}

	func testR2NewerWithdrawalBeatsAnInterveningSameAccountApproval() async throws {
		let h = try harness()
		let first = h.publisher(now: at)
		_ = await first.publish(try snapshot(), generation: 1)
		let expected = try XCTUnwrap(h.receipts().clients["claude"])
		var denialPosition = expected.position
		denialPosition.revision = (expected.position.revision ?? 0) + 2
		denialPosition.mono = (expected.position.mono ?? 0) + 2
		let withdrawal = AppGroupQuotaWithdrawalOrder(reason: .signedOut, position: denialPosition,
			generation: expected.generation + 1, sequence: 0, permanent: true, expected: expected)
		let intervening = try snapshot(["claude": Reading(percent: 70, sequence: 6)]) {
			var transaction = $0["transaction"] as! Object
			transaction["revision"] = (expected.position.revision ?? 0) + 1
			transaction["mono"] = (expected.position.mono ?? 0) + 1
			$0["transaction"] = transaction
		}
		_ = await h.publisher(now: at).publish(intervening, generation: 1)
		XCTAssertEqual(h.percents("claude"), [70, 71])
		XCTAssertEqual(h.store.withdrawQuota(["claude": withdrawal], settings: nil), ["claude": .refused])
		XCTAssertEqual(h.percents("claude"), [], "the authorized observation is older than the proven withdrawal, even if it won the first file transaction")
	}

	func testR2DeletionFallbackDoesNotReadmitTheWithdrawnObservationAfterRestart() async throws {
		let h = try harness()
		let first = h.publisher(now: at)
		let old = try snapshot(["claude": Reading(percent: 10)])
		_ = await first.publish(old, generation: 1)
		XCTAssertEqual(h.percents("claude"), [10, 11])
		h.fail { $0 == .writeReceipts(.withdrawal) }
		await first.withdrawQuota(requiredBy: try section(["claude": Reading(kind: "withdrawal", reason: "signed_out", generation: 2)]) {
			var tx = $0["transaction"] as! Object
			tx["revision"] = (tx["revision"] as! Int) + 1
			tx["mono"] = (tx["mono"] as! Int) + 1
			$0["transaction"] = tx
		})
		XCTAssertNil(h.percents("claude"), "deletion reaches the reader even when writing the receipt fails")
		let pending = await first.undeliveredQuotaClients
		XCTAssertEqual(pending, ["claude"])
		XCTAssertEqual(h.store.pendingWithdrawals()["claude"]?.generation, 2)
		h.recover()
		_ = await h.publisher(now: at).publish(old, generation: 1)
		XCTAssertTrue(h.store.pendingWithdrawals().isEmpty)
		XCTAssertEqual(try h.receipts().clients["claude"]?.generation, 2)
		XCTAssertEqual(try h.receipts().clients["claude"]?.permanent, true)
		XCTAssertFalse(h.percents("claude")?.contains(10) ?? false, "old observations must stay invalidated after the deletion fallback")
	}

	func testR2DeliveredExpiryFencesAnAlreadyStagedOrdinaryApproval() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10)]), generation: 1)
		let expected = try XCTUnwrap(h.receipts().clients["claude"])
		let input = try snapshot(["claude": Reading(percent: 30)])
		let client = try XCTUnwrap(input.subscription.clients.first { $0.client == "claude" })
		let owner = try h.store.acquiringWriter()
		h.onOperation { operation in
			guard operation == .writeDraft(client: "claude") else { return }
			XCTAssertTrue(try owner.markQuotaFault(.expired, for: "claude", expected: expected))
			XCTAssertEqual(h.percents("claude"), [], "the independently delivered expiry is already effective")
		}
		XCTAssertEqual(try owner.publishQuota([(client, expected)], settings: nil), [], "an in-flight ordinary approval must not clear a delivered expiry")
		XCTAssertEqual(h.percents("claude"), [])
		XCTAssertTrue(try owner.markQuotaFault(.withdrawalFailing, for: "claude", expected: expected), "expiry already covers it")
		XCTAssertEqual(try h.slot("claude").state, .expired)
		XCTAssertEqual(h.percents("codex"), [40, 41])
		h.recover()
	}

	func testR2WriterLeaseExcludesAnEntireSuspendedPublicationButNotReaders() async throws {
		let h = try harness()
		_ = await h.publisher(now: at).publish(try snapshot(), generation: 1)
		let barrier = PublicationBarrier()
		let first = h.publisher(now: at, beforeCommit: { await barrier.waitOnce() })
		let next = try snapshot(["claude": Reading(percent: 66)])
		let task = Task { await first.publish(next, generation: 1) }
		await barrier.waitUntilBlocked()
		let before = try h.files()
		let second = h.publisher(now: at)
		let ignored = await second.publish(try snapshot(["claude": Reading(percent: 88)]), generation: 1)
		let refused = await second.withdrawQuota(requiredBy: try section(["claude": Reading(kind: "withdrawal", reason: "signed_out", generation: 2)]))
		let owed = await second.undeliveredQuotaClients
		let busy = h.store.withdrawQuota(["claude": .init(reason: .signedOut)], settings: nil)
		let during = try h.files()
		let shown = h.percents("claude")
		await barrier.resume()
		_ = await task.value
		XCTAssertEqual(ignored, .superseded)
		XCTAssertFalse(refused)
		XCTAssertEqual(owed, ["claude"])
		XCTAssertEqual(busy, ["claude": .retry])
		XCTAssertEqual(during, before)
		XCTAssertEqual(shown, [40, 41])
		XCTAssertEqual(h.percents("claude"), [66, 67])
		await second.retryQuotaWithdrawals()
		XCTAssertEqual(h.percents("claude"), [])
		_ = await second.publish(try snapshot(["claude": Reading(percent: 88, generation: 2, sequence: 6)]), generation: 2)
		XCTAssertEqual(h.percents("claude"), [88, 89])
	}

	func testR2AmbiguousConflictIsNotReportedAsDelivered() async throws {
		let h = try harness()
		let pub = h.publisher(now: at)
		_ = await pub.publish(try snapshot(), generation: 1)
		let old = try XCTUnwrap(h.receipts().clients["claude"])
		_ = await pub.publish(try snapshot(["claude": Reading(percent: 20)]), generation: 2)
		let result = h.store.withdrawQuota(["claude": .init(reason: .signedOut, expected: old)], settings: nil)
		XCTAssertEqual(result, ["claude": .retry])
		XCTAssertEqual(h.percents("claude"), [20, 21])
	}

	/// Moves a section's transaction forward by `steps` commits.
	private func later(_ steps: Int) -> (inout Object) -> Void {
		{ payload in
			var transaction = payload["transaction"] as! Object
			transaction["revision"] = (transaction["revision"] as! Int) + steps
			transaction["mono"] = (transaction["mono"] as! Int) + steps
			payload["transaction"] = transaction
		}
	}

	/// A second App's publisher that did `act` while the first one held the
	/// writer lease, and the first one's `update` committed after that.
	private func contended(_ h: Harness, update: AppGroupDesktopSnapshotV1? = nil,
		_ act: (WidgetSnapshotPublisher) async throws -> Void) async throws -> WidgetSnapshotPublisher {
		_ = await h.publisher(now: at).publish(try snapshot(), generation: 1)
		let ordinary = try update ?? snapshot(["claude": Reading(percent: 66, sequence: 6)], edit: later(1))
		let barrier = PublicationBarrier()
		let first = h.publisher(now: at, beforeCommit: { await barrier.waitOnce() })
		let task = Task { await first.publish(ordinary, generation: 1) }
		await barrier.waitUntilBlocked()
		let second = h.publisher(now: at)
		do { try await act(second) } catch { await barrier.resume(); _ = await task.value; throw error }
		await barrier.resume()
		_ = await task.value
		return second
	}

	/// The same, but `act` came before the other writer did anything at all,
	/// so what it queued was made against the old figures.
	private func queued(_ h: Harness, before update: AppGroupDesktopSnapshotV1,
		_ act: (WidgetSnapshotPublisher) async -> Void) async throws -> WidgetSnapshotPublisher {
		_ = await h.publisher(now: at).publish(try snapshot(), generation: 1)
		let second = h.publisher(now: at)
		var lease: AppGroupSnapshotStore? = try h.store.acquiringWriter()
		XCTAssertNotNil(lease)
		await act(second)
		lease = nil
		let owed = await second.undeliveredQuotaClients
		XCTAssertTrue(owed.contains("claude"))
		_ = await h.publisher(now: at).publish(update, generation: 1)
		return second
	}

	func testR3VerifiedNewRootIsDeliveredAfterAnotherWritersUpdate() async throws {
		let h = try harness()
		let moved = try snapshot(["claude": Reading(percent: 80)], root: "2:2") {
			// This read happens after the other writer sampled its mono=2,
			// even though the other writer is still holding the lease.
			var transaction = $0["transaction"] as! Object
			transaction["mono"] = 3
			$0["transaction"] = transaction
			$0["projection"] = transaction
		}
		let second = try await contended(h) { second in
			let busy = await second.publish(moved, generation: 1)
			XCTAssertEqual(busy, .superseded)
		}
		XCTAssertEqual(h.percents("claude"), [66, 67])
		await second.retryQuotaWithdrawals()
		let owed = await second.undeliveredQuotaClients
		XCTAssertEqual(owed, [])
		XCTAssertEqual(h.percents("claude"), [], "the old root's figures go before the new ones are read")
		let result = await second.publish(moved, generation: 2)
		guard case .published = result else { return XCTFail("\(result)") }
		XCTAssertEqual(h.percents("claude"), [80, 81])
	}

	func testR3VerifiedNewRootWithUnreadableSettingsIsDeliveredAfterAnotherWritersUpdate() async throws {
		let h = try harness()
		var failed = try producerSection("unreadable settings")
		var presentation = try XCTUnwrap(failed["presentation"] as? Object)
		(presentation["root"], presentation["transaction"]) = ("2:2", NSNull())
		failed["presentation"] = presentation
		let moved = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: failed))
		let second = try await contended(h) { second in
			let refused = await second.withdrawQuota(requiredBy: moved)
			XCTAssertFalse(refused)
		}
		XCTAssertEqual(h.percents("claude"), [66, 67])
		await second.retryQuotaWithdrawals()
		let owed = await second.undeliveredQuotaClients
		XCTAssertEqual(owed, [])
		XCTAssertEqual(h.percents("claude"), [])
	}

	func testR3RebuiltEpochIsDeliveredAfterAnotherWritersUpdate() async throws {
		let h = try harness()
		let rebuilt = try snapshot(["claude": Reading(percent: 88, sequence: 1)], epoch: 2) {
			var transaction = $0["transaction"] as! Object
			transaction["revision"] = 1
			transaction["mono"] = 3 // same host boot, sampled after the queued mono=2 read
			$0["transaction"] = transaction
			$0["projection"] = transaction
		}
		let second = try await contended(h) { second in _ = await second.publish(rebuilt, generation: 1) }
		XCTAssertEqual(h.percents("claude"), [66, 67])
		await second.retryQuotaWithdrawals()
		let owed = await second.undeliveredQuotaClients
		XCTAssertEqual(owed, [])
		_ = await second.publish(rebuilt, generation: 2)
		XCTAssertEqual(h.percents("claude"), [88, 89])
	}

	func testR3UnsequencedWithdrawalIsDeliveredAfterAnotherWritersUpdate() async throws {
		let h = try harness()
		let second = try await contended(h) { second in
			let delivered = await second.withdrawQuota(["claude": .signedOut])
			XCTAssertFalse(delivered)
		}
		XCTAssertEqual(h.percents("claude"), [66, 67])
		await second.retryQuotaWithdrawals()
		let owed = await second.undeliveredQuotaClients
		XCTAssertEqual(owed, [])
		XCTAssertEqual(h.percents("claude"), [])
		XCTAssertEqual(try h.receipts().clients["claude"]?.permanent, true)
		XCTAssertEqual(h.percents("codex"), [40, 41])
	}

	/// The command meant the account shown when it was given.
	func testR3UnsequencedWithdrawalSparesTheAccountAnotherWriterMovedTo() async throws {
		for (name, update) in [
			("another account", try snapshot(["claude": Reading(percent: 70, generation: 2, sequence: 1)], edit: later(1))),
			("another root", try snapshot(["claude": Reading(percent: 70)], root: "2:2")),
		] {
			for early in [true, false] {
				let h = try harness()
				let command: (WidgetSnapshotPublisher) async -> Void = { _ = await $0.withdrawQuota(["claude": .signedOut]) }
				let second = early ? try await queued(h, before: update, command) : try await contended(h, update: update, command)
				XCTAssertEqual(h.percents("claude"), [70, 71], name)
				await second.retryQuotaWithdrawals()
				let owed = await second.undeliveredQuotaClients
				XCTAssertEqual(owed, [], "\(name), early \(early): the command is settled, not owed forever")
				XCTAssertEqual(h.percents("claude"), [70, 71], "\(name), early \(early)")
			}
		}
	}

	func testR3ReplacementAnotherWriterAlreadyMadeHidesNothing() async throws {
		let h = try harness()
		let moved = try snapshot(["claude": Reading(percent: 80)], root: "2:2")
		let second = try await queued(h, before: moved) { second in _ = await second.publish(moved, generation: 1) }
		XCTAssertEqual(h.percents("claude"), [80, 81])
		await second.retryQuotaWithdrawals()
		let owed = await second.undeliveredQuotaClients
		XCTAssertEqual(owed, [])
		XCTAssertEqual(h.percents("claude"), [80, 81])
		XCTAssertEqual(h.percents("codex"), [40, 41])
	}

	func testR3FaultMarkReachesThePublicationShownAfterAnotherWritersUpdate() async throws {
		let h = try harness()
		let signedOut = try section(["claude": Reading(kind: "withdrawal", reason: "signed_out", generation: 2)], edit: later(2))
		let second = try await contended(h) { second in
			let delivered = await second.withdrawQuota(requiredBy: signedOut)
			XCTAssertFalse(delivered)
		}
		XCTAssertEqual(h.percents("claude"), [66, 67])
		h.fail { Self.isWithdrawal($0) || Self.isRemoval($0) }
		await second.retryQuotaWithdrawals()
		let shown = try XCTUnwrap(h.receipts().clients["claude"])
		XCTAssertEqual(try h.slot("claude"), .init(state: .withdrawalFailing, publicationID: shown.publicationID, withdrawalSequence: 1))
		await run(second, h, seconds: 600)
		XCTAssertEqual(try h.slot("claude").state, .expired)
		XCTAssertEqual(h.percents("claude"), [])
	}

	/// A mark that names nothing shown is reported, and the publisher owes it
	/// again instead of counting it as delivered.
	func testR3AMarkThatWasNotWrittenIsOwedAgain() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		_ = await publisher.publish(try snapshot(), generation: 1)
		let shown = try XCTUnwrap(h.receipts().clients["claude"])
		var other = shown
		other.publicationID += 1
		XCTAssertFalse(try h.store.markQuotaFault(.withdrawalFailing, for: "claude", expected: other))
		XCTAssertEqual(try h.slot("claude").state, .normal)

		// The receipts name something else at the instant of the mark only.
		let url = h.directory.appendingPathComponent(AppGroupQuotaFile.receipts)
		let original = try Data(contentsOf: url)
		var changed = try h.receipts()
		changed.clients["claude"] = other
		let replaced = try JSONEncoder().encode(changed)
		let removals = LockedCounter()
		h.onOperation { operation in
			if Self.isWithdrawal(operation) { throw ReplacementError.failed }
			guard Self.isRemoval(operation) else { return }
			if removals.next() == 2 { try Self.overwrite(url, replaced) }
			throw ReplacementError.failed
		}
		await publisher.withdrawQuota(["claude": .signedOut])
		XCTAssertEqual(try h.slot("claude").state, .normal)
		try Self.overwrite(url, original)
		h.fail { Self.isWithdrawal($0) || Self.isRemoval($0) }
		await publisher.retryQuotaWithdrawals()
		XCTAssertEqual(try h.slot("claude").state, .withdrawalFailing)
	}

	private static func overwrite(_ url: URL, _ bytes: Data) throws {
		let file = try FileHandle(forWritingTo: url)
		defer { try? file.close() }
		try file.truncate(atOffset: 0)
		try file.write(contentsOf: bytes)
	}

	private final class LockedCounter: @unchecked Sendable {
		private let lock = NSLock()
		private var count = 0
		func next() -> Int { lock.withLock { count += 1; return count } }
	}

	/// A delivered mark names one publication. Once another writer resolved it
	/// and showed the next one, that one needs its own.
	func testR3AMarkForAnEarlierPublicationDoesNotCoverTheNextOne() async throws {
		let h = try harness()
		_ = await h.publisher(now: at).publish(try snapshot(), generation: 1)
		let journal = h.directory.appendingPathComponent("quota-pending-v1.claude.tmp")
		try FileManager.default.createDirectory(at: journal, withIntermediateDirectories: false)
		h.fail { Self.isWithdrawal($0) || Self.isRemoval($0) }
		let second = h.publisher(now: at)
		await second.withdrawQuota(requiredBy: try section(["claude": Reading(kind: "withdrawal", reason: "signed_out", generation: 2)], edit: later(2)))
		XCTAssertEqual(try h.slot("claude").state, .withdrawalFailing)
		h.recover()
		_ = await h.publisher(now: at).publish(try snapshot(["claude": Reading(percent: 66, sequence: 6)], edit: later(1)), generation: 1)
		XCTAssertEqual(h.percents("claude"), [66, 67])
		XCTAssertEqual(try h.slot("claude").state, .normal)
		h.fail { Self.isWithdrawal($0) || Self.isRemoval($0) }
		await second.retryQuotaWithdrawals()
		XCTAssertEqual(try h.slot("claude").state, .withdrawalFailing)
		await run(second, h, seconds: 600)
		XCTAssertEqual(h.percents("claude"), [])
	}

	func testReviewWithdrawalCanUseReceiptsWhenFaultFileIsUnsafe() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		let first = try snapshot(["claude": Reading(percent: 10)])
		_ = await publisher.publish(first, generation: 1)
		XCTAssertEqual(harness.percents("claude"), [10, 11])
		let faultURL = harness.directory.appendingPathComponent(AppGroupQuotaFile.faults)
		try FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: faultURL.path)
		await publisher.withdrawQuota(["claude": .signedOut])
		XCTAssertEqual(harness.percents("claude"), [], "the independent receipt channel is healthy")
		let mode = try FileManager.default.attributesOfItem(atPath: faultURL.path)[.posixPermissions] as? NSNumber
		XCTAssertEqual(mode?.intValue, 0o600)
		let receiptURL = harness.directory.appendingPathComponent(AppGroupQuotaFile.receipts)
		let receipts = try XCTUnwrap(AppGroupQuotaReceipts.decode(try Data(contentsOf: receiptURL)))
		XCTAssertEqual(receipts.clients["claude"]?.allowed, false)
		XCTAssertEqual(harness.percents("codex"), [40, 41])
	}

	func testReviewRejectedCodexSequenceStaysRejectedAcrossPublishers() async throws {
		let harness = try harness()
		let first = harness.publisher(now: at)
		let old = try snapshot(["codex": Reading(percent: 10, generation: 0, sequence: 6)])
		let fresh = try snapshot(["codex": Reading(percent: 55, generation: 0, sequence: 7, rejectedThrough: 6)])
		_ = await first.publish(old, generation: 1)
		_ = await first.publish(fresh, generation: 2)
		XCTAssertEqual(harness.percents("codex"), [55, 56])
		_ = await harness.publisher(now: at).publish(old, generation: 1)
		XCTAssertEqual(harness.percents("codex"), [55, 56], "the persisted high-water mark must also constrain producers whose local counter restarted")
	}

	func testReviewConcurrentApprovalCannotCollectAnotherWritersStagedDraft() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(), generation: 1)
		let receipts = try harness.receipts()
		let next = try snapshot(["codex": Reading(percent: 16), "claude": Reading(percent: 26), "antigravity": Reading(percent: 36)])
		let codex = try XCTUnwrap(next.subscription.clients.first { $0.client == "codex" })
		let claude = try XCTUnwrap(next.subscription.clients.first { $0.client == "claude" })
		let antigravity = try XCTUnwrap(next.subscription.clients.first { $0.client == "antigravity" })
		let a = try XCTUnwrap(receipts.clients["codex"])
		let b = try XCTUnwrap(receipts.clients["claude"])
		let c = try XCTUnwrap(receipts.clients["antigravity"])
		let other = AppGroupSnapshotStore(directoryURL: harness.directory)
		harness.onOperation { operation in
			guard operation == .writeDraft(client: "claude") else { return }
			XCTAssertThrowsError(try other.publishQuota([(antigravity, c)], settings: nil))
			XCTAssertEqual(harness.percents("antigravity"), [40])
		}
		XCTAssertEqual(try harness.store.publishQuota([(codex, a), (claude, b)], settings: nil), ["codex", "claude"])
		XCTAssertEqual(try other.publishQuota([(antigravity, c)], settings: nil), ["antigravity"])
		XCTAssertEqual(harness.percents("antigravity"), [36])
		XCTAssertEqual(harness.percents("claude"), [26, 27])
		XCTAssertEqual(harness.percents("codex"), [16, 17], "successful approval must name a complete draft")
	}

	func testReviewVerifiedNewRootWithdrawsOldRootEvenWhenSettingsAreUnreadable() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10)], root: "1:1"), generation: 1)
		XCTAssertEqual(harness.percents("claude"), [10, 11])
		var failed = try producerSection("unreadable settings")
		var presentation = try XCTUnwrap(failed["presentation"] as? Object)
		presentation["root"] = "1:2"
		failed["presentation"] = presentation
		let section = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: failed))
		XCTAssertEqual(section.delivery?.root, "1:2")
		XCTAssertFalse(section.available)
		_ = await publisher.publish(try snapshot(section), generation: 2)
		XCTAssertEqual(harness.percents("claude"), [], "an unavailable section can still prove the physical root changed")
	}

	func testLateRootEpochAndRevisionCannotReplaceCurrentQuota() async throws {
		let h = try harness()
		func send(_ value: AppGroupDesktopSnapshotV1) async {
			_ = await h.publisher(now: at).publish(value, generation: 1)
		}
		let a = try snapshot()
		await send(a)
		let b = try snapshot(["claude": Reading(percent: 50)], root: "2:2")
		await send(b)
		await send(a)
		XCTAssertEqual(h.percents("claude"), [50, 51])
		let c = try snapshot(["claude": Reading(percent: 60)], root: "2:2", epoch: 2)
		await send(c)
		await send(b)
		XCTAssertEqual(h.percents("claude"), [60, 61])
		for (revision, mono, percent) in [(22, 4, 70.0), (21, 5, 80.0), (22, 3, 90.0)] {
			await send(try snapshot(["claude": Reading(percent: percent)], root: "2:2", epoch: 2) {
				var tx = $0["transaction"] as! Object
				tx["revision"] = revision
				tx["mono"] = mono
				$0["transaction"] = tx
			})
			XCTAssertEqual(h.percents("claude"), [70, 71])
		}
	}

	func testVerifiedRootWithoutTransactionAlsoRefusesOldQuota() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		_ = await publisher.publish(try snapshot(), generation: 1)
		var failed = try producerSection("unreadable settings")
		var presentation = try XCTUnwrap(failed["presentation"] as? Object)
		presentation["root"] = "1:2"
		presentation["transaction"] = NSNull()
		failed["presentation"] = presentation
		let input = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: failed))
		XCTAssertNil(input.delivery?.transaction)
		await publisher.withdrawQuota(requiredBy: input)
		XCTAssertEqual(h.reader.read()?.publications, [:])
		_ = await publisher.publish(try snapshot(), generation: 2)
		XCTAssertEqual(h.reader.read()?.publications, [:])
		_ = await publisher.publish(try snapshot(root: "1:2"), generation: 3)
		XCTAssertEqual(h.percents("codex"), [40, 41])
	}

	func testSameReasonAdvancesDenialAndPauseCanResume() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		_ = await publisher.publish(try snapshot(), generation: 1)
		await publisher.withdrawQuota(["claude": .routeConflict])
		XCTAssertEqual(h.percents("claude"), [])
		_ = await publisher.publish(try snapshot(), generation: 2)
		XCTAssertEqual(h.percents("claude"), [40, 41])
		for n in [6, 8] {
			await publisher.withdrawQuota(requiredBy: try section(["codex": Reading(kind: "withdrawal",
				reason: "signed_out", sequence: n, rejectedThrough: n + 1)]))
			let denied = try XCTUnwrap(h.receipts().clients["codex"])
			XCTAssertTrue(denied.permanent)
			XCTAssertEqual(denied.sequence, Int64(n))
			XCTAssertEqual(denied.rejectedThrough, Int64(n + 1))
		}
		for n in [9, 10, 8] {
			_ = await h.publisher(now: at).publish(try snapshot(["codex": Reading(percent: Double(n), sequence: n)]), generation: 1)
			XCTAssertEqual(h.percents("codex"), n == 9 ? [] : [10, 11])
			XCTAssertEqual(try h.receipts().clients["codex"]?.rejectedThrough, 9)
		}
	}

	func testBadSlotCannotBlockDeletionWhenReceiptWriteFails() async throws {
		let h = try harness()
		let publisher = h.publisher(now: at)
		_ = await publisher.publish(try snapshot(), generation: 1)
		let fault = h.directory.appendingPathComponent(AppGroupQuotaFile.faults)
		try FileManager.default.removeItem(at: fault)
		try FileManager.default.createDirectory(at: fault, withIntermediateDirectories: false)
		h.fail { $0 == .writeReceipts(.withdrawal) }
		await publisher.withdrawQuota(["claude": .signedOut])
		XCTAssertFalse(try FileManager.default.contentsOfDirectory(atPath: h.directory.path).contains(AppGroupQuotaFile.draft("claude", 1)))
		XCTAssertNil(h.reader.read()?.publications["claude"])
		XCTAssertEqual(h.percents("codex"), [40, 41])
	}

	func testApprovalRechecksDraftBytesAndCleansFailedWrites() async throws {
		let h = try harness()
		_ = await h.publisher(now: at).publish(try snapshot(), generation: 1)
		let old = try h.receipts()
		let next = try snapshot(["codex": Reading(percent: 77)])
		let drafts = try next.subscription.clients.prefix(2).map { ($0, try XCTUnwrap(old.clients[$0.client])) }
		h.onOperation { operation in
			if operation == .writeDraft(client: "claude") {
				let url = h.directory.appendingPathComponent(AppGroupQuotaFile.draft("codex", 2))
				let bytes = try Data(contentsOf: url)
				try Data(String(decoding: bytes, as: UTF8.self).replacingOccurrences(of: "77", with: "66").utf8).write(to: url)
			}
		}
		XCTAssertEqual(try h.store.publishQuota(drafts, settings: nil), ["claude"])
		XCTAssertEqual(h.percents("codex"), [40, 41])
		h.fail { $0 == .writeReceipts(.approval) }
		XCTAssertThrowsError(try h.store.publishQuota(drafts, settings: nil))
		XCTAssertEqual(try h.files().keys.filter { $0.hasPrefix(AppGroupQuotaFile.draftPrefix) }.count, 3)
		XCTAssertEqual(h.percents("codex"), [40, 41])
	}

	// MARK: What each file says

	/// An extension that knows only the v1 slot cannot see a withdrawal.
	func testTheV1SlotNeverHoldsWithdrawableQuota() async throws {
		let harness = try harness()
		let published = try snapshot(["claude": Reading(email: "c***e@example.test")])
		XCTAssertEqual(published.subscription.clients.map(\.client), ["codex", "claude", "antigravity"])
		_ = await harness.publisher(now: at).publish(published, generation: 1)
		XCTAssertEqual(harness.percents("claude"), [40, 41], "the figures were published")
		func slot(_ directory: URL) throws -> (AppGroupDesktopSnapshotV1, Object, String) {
			let bytes = try Data(contentsOf: directory.appendingPathComponent(AppGroupSnapshotStore.fileName))
			let root = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? Object)
			return (try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: bytes), try XCTUnwrap(root["subscription"] as? Object), String(decoding: bytes, as: UTF8.self))
		}
		let (old, stored, text) = try slot(harness.directory)
		XCTAssertEqual(Set(stored.keys), ["available", "reading", "clients", "selected_clients"])
		XCTAssertEqual((stored["clients"] as? [Any])?.count, 0)
		XCTAssertEqual(old.subscription.quotaAccess(for: "claude"), .unavailable)
		for value in ["used_percent", "c***e@example.test", "Plus", "five_hour"] { XCTAssertFalse(text.contains(value), value) }
		XCTAssertTrue(old.usage == published.usage && old.sessions == published.sessions && old.health == published.health && old.provider == published.provider)

		// Every way the snapshot can be written goes through the same slot.
		let direct = try self.harness()
		try direct.store.write(published)
		XCTAssertEqual(try slot(direct.directory).0.subscription.clients, [])
		XCTAssertNil(direct.reader.read(), "a plain write authorizes nothing")

		// Off is not a figure: an older extension still says so.
		let off = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: producerSection("reading off")))
		_ = await harness.publisher(now: at).publish(try snapshot(off), generation: 1)
		XCTAssertEqual(try slot(harness.directory).0.subscription.quotaAccess(for: "codex"), .notRead)
		XCTAssertEqual(harness.reader.read()?.subscription.quotaAccess(for: "codex"), .notRead)
		XCTAssertEqual(harness.percents("claude"), [])
	}

	func testDraftsCarryTheWindowFactsAndNoPrivateValue() async throws {
		let harness = try harness()
		let source = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: producerSection("readings")))
		_ = await harness.publisher(now: at).publish(try snapshot(source), generation: 1)
		let quota = try XCTUnwrap(harness.reader.read())
		XCTAssertEqual(quota.publications.mapValues(\.id), ["codex": 1, "claude": 1, "antigravity": 1])
		for client in source.clients {
			let record = try XCTUnwrap(quota.subscription.clients.first { $0.client == client.client })
			XCTAssertEqual(record.windows.map(\.display), client.windows.map(\.displayFacts), client.client)
			XCTAssertEqual(record.windows.map(\.observedAt), client.windows.map(\.observedAt), client.client)
			XCTAssertEqual(record.windows.map(\.usedPercent), client.windows.map(\.usedPercent), client.client)
		}
		XCTAssertEqual(harness.percents("codex"), [0, 79], "zero is a reading")
		XCTAssertEqual(harness.percents("antigravity"), [nil], "not reported is not zero")

		_ = await harness.publisher(now: at).publish(try snapshot(["codex": Reading(email: "c***x@example.test")]), generation: 1)
		let files = try harness.files()
		XCTAssertEqual(files.keys.filter { $0.hasPrefix(AppGroupQuotaFile.draftPrefix) }.count, 3, "replaced drafts are gone")
		for (name, bytes) in files {
			let text = String(decoding: bytes, as: UTF8.self)
			for value in ["\"1:1\"", "fixture-boot", "private-organization-sentinel", "credits", "pool_key", "remaining_amount", "request_id", "current_until"] {
				XCTAssertFalse(text.contains(value), "\(name) \(value)")
			}
			let mode = try FileManager.default.attributesOfItem(atPath: harness.directory.appendingPathComponent(name).path)[.posixPermissions] as? NSNumber
			XCTAssertEqual(mode?.intValue, 0o600, name)
		}
		let receipts = String(decoding: try XCTUnwrap(files[AppGroupQuotaFile.receipts]), as: UTF8.self)
		XCTAssertFalse(receipts.contains("@") || receipts.contains("/"), "no account and no path")
	}

	/// The Widget has no deadline to act on, so the App decides at publication.
	func testASignInIsPublishedWholeOrNotAtAll() async throws {
		for (name, reading, signed, plan) in [
			("every window proven", Reading(email: "c***e@example.test"), true, true),
			("one window unproven", Reading(email: "c***e@example.test", attributed: false), false, false),
			("expired by publication", Reading(email: "c***e@example.test", until: "2026-10-12T12:00:00Z"), false, false),
			("no sign-in", Reading(), false, false),
			("a new sign-in without readings", Reading(email: "c***e@example.test", windows: false), true, true),
		] {
			let harness = try harness()
			// Expiry is judged again when the bytes are written.
			_ = await harness.publisher(now: at).publish(try AppGroupDesktopSnapshotV1(
				envelope: page.get().replacingSubscription(section(["claude": reading])), publicationTime: at.addingTimeInterval(-60)), generation: 1)
			let record = try XCTUnwrap(harness.reader.read()?.subscription.clients.first { $0.client == "claude" })
			XCTAssertEqual(record.identity.value?.emailMasked.value, signed ? reading.email : nil, name)
			XCTAssertEqual(record.planDisplay.value?.shortName.value, plan ? "Plus" : nil, name)
			XCTAssertEqual(record.attributionConfirmed, signed, name)
			XCTAssertEqual(record.windows.map(\.usedPercent), reading.windows ? [40, 41] : [], "\(name): figures stay")
			XCTAssertNotEqual(record.identity.value?.quotaAssociation.value == .confirmed, !signed, name)
		}
	}

	// MARK: Ordinary updates

	func testAnInterruptedUpdateKeepsTheWholeOldDraft() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10, email: "c***e@example.test")]), generation: 1)
		let first = try XCTUnwrap(harness.reader.read())

		// The process ends after B is written and read back, before the switch.
		harness.onOperation { [harness] operation in
			if operation == .writeReceipts(.approval) { _ = try harness.image(named: "interrupted") }
		}
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 20), "codex": Reading(percent: 30)]), generation: 2)
		XCTAssertEqual(harness.percents("claude"), [20, 21], "B alone after the switch")
		XCTAssertEqual(harness.percents("codex"), [30, 31])
		XCTAssertEqual(harness.reader.read()?.publications["claude"]?.id, 2)

		let interrupted = Harness(harness.directory.deletingLastPathComponent().appendingPathComponent("interrupted"))
		let left = try interrupted.files().keys
		XCTAssertTrue(left.contains(AppGroupQuotaFile.draft("claude", 2)), "B was already on disk")
		XCTAssertEqual(interrupted.reader.read(), first, "neither the newest file nor a mixture")
		XCTAssertEqual(interrupted.reader.read()?.subscription.clients.first { $0.client == "claude" }?.identity.value?.emailMasked.value, "c***e@example.test")

		// The next process publishes above the leftover and drops both.
		_ = await interrupted.publisher(now: at).publish(try snapshot(["claude": Reading(percent: 25)]), generation: 1)
		XCTAssertEqual(interrupted.percents("claude"), [25, 26])
		XCTAssertEqual(interrupted.reader.read()?.publications["claude"]?.id, 3)
		XCTAssertFalse(try interrupted.files().keys.contains { $0.hasSuffix("claude.1.json") || $0.hasSuffix("claude.2.json") })
	}

	func testUnchangedQuotaWritesNothingAndReloadsOnlyAfterAResume() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["codex": Reading(email: "c***x@example.test")]), generation: 1)
		XCTAssertEqual(harness.quotaReloads, 1)
		harness.clearOperations()
		// The renewed deadline and a new commit number change nothing shown.
		let renewed = try snapshot(["codex": Reading(sequence: 6, email: "c***x@example.test", until: "2026-10-12T12:20:00Z")])
		let same = await publisher.publish(renewed, generation: 2)
		XCTAssertEqual(same, .published(affectedKinds: []))
		XCTAssertEqual(harness.operations, [])

		await publisher.pauseQuotaDelivery()
		await publisher.resumeQuotaDelivery()
		// A failed or empty answer does not use up the reload that is owed.
		_ = await publisher.publish(try snapshot(.unavailable), generation: 3)
		XCTAssertEqual(harness.quotaReloads, 1)
		let resumed = await publisher.publish(renewed, generation: 4)
		XCTAssertEqual(resumed, .published(affectedKinds: [.quota]))
		_ = await publisher.publish(renewed, generation: 5)
		XCTAssertEqual(harness.quotaReloads, 2, "once per resume")
		// So does the first publication of a new process.
		let restarted = await harness.publisher(now: at).publish(renewed, generation: 1)
		XCTAssertEqual(restarted, .published(affectedKinds: [.quota]))
		XCTAssertEqual(harness.operations, [])
	}

	/// A stopped App leaves its last words standing, whatever the clocks say.
	func testAStoppedAppRaisesNoFaultAndWithdrawsNothing() async throws {
		let harness = try harness()
		_ = await harness.publisher(now: at).publish(try snapshot(["claude": Reading(email: "c***e@example.test")]), generation: 1)
		let before = try harness.files(), shown = harness.reader.read()
		harness.uptime += 24 * 60 * 60
		XCTAssertEqual(harness.reader.read(), shown)
		let restarted = harness.publisher(now: at.addingTimeInterval(24 * 60 * 60))
		await restarted.retryQuotaWithdrawals()
		let undelivered = await restarted.undeliveredQuotaClients
		XCTAssertEqual(undelivered, [])
		XCTAssertEqual(try harness.files(), before)
		XCTAssertEqual(try harness.slot("claude").state, .normal)
	}

	func testAFailedReadWithdrawsNothing() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(email: "c***e@example.test")]), generation: 1)
		let shown = harness.reader.read()
		harness.clearOperations()
		for (index, name) in ["unreadable settings", "unverified root", "none"].enumerated() {
			let failed = name == "none" ? .unavailable
				: try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: producerSection(name)))
			let result = await publisher.publish(try snapshot(failed), generation: UInt64(index + 2))
			XCTAssertEqual(result, .published(affectedKinds: []), name)
			XCTAssertEqual(harness.reader.read(), shown, name)
			XCTAssertEqual(try harness.store.read().subscription, shown?.subscription, name)
		}
		XCTAssertEqual(harness.operations, [])
	}

	// MARK: The figures an earlier App left

	/// An App from before the authorized publication last wrote these figures.
	private func upgraded(_ readings: [String: Reading] = ["claude": Reading(percent: 10, email: "c***e@example.test")],
		only: [String]? = nil) throws -> Harness {
		let harness = try harness()
		let source = try snapshot(readings)
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(source.subscription)) as? Object)
		if let only { object["clients"] = (object["clients"] as? [Object])?.filter { only.contains($0["client"] as? String ?? "") } }
		let old = try JSONDecoder().decode(AppGroupSubscriptionV1.self, from: JSONSerialization.data(withJSONObject: object))
		try harness.store.write(source.replacingSubscription(old), publicationTime: at)
		XCTAssertEqual(try harness.files().keys.sorted(), [AppGroupSnapshotStore.fileName])
		return harness
	}

	/// None of these sections could be read, whole or for the client in question.
	private func unread() throws -> [(String, AppGroupDesktopSnapshotV1)] {
		try ["unreadable settings", "unverified root"].map { name in
			(name, try snapshot(JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: producerSection(name)))))
		} + [("none", snapshot(.unavailable)),
			// Settings were read, but no figure yet; the same sign-in is current.
			("same sign-in", snapshot(["codex": Reading(windows: false), "claude": Reading(email: "c***e@example.test", windows: false), "antigravity": Reading(windows: false)])),
			// One without old figures is published without any, or refused.
			("figures not read", snapshot(["codex": Reading(windows: false), "claude": Reading(windows: false),
				"antigravity": Reading(kind: "withdrawal", reason: "signed_out")])),
			("another not selected", snapshot(["codex": Reading(windows: false), "claude": Reading(windows: false)]) { $0["selected_clients"] = ["codex", "claude"] })]
	}

	func testOldFiguresAreWrittenBackUntilTheFirstPublicationReplacesThem() async throws {
		let harness = try upgraded(only: ["claude", "codex"])
		let old = try harness.oldSlot()
		XCTAssertEqual(Set(old.recordsWithFigures.keys), ["claude", "codex"])
		var publisher = harness.publisher(now: at)
		var generation: UInt64 = 0
		for (name, section) in try unread() + unread() {
			generation += 1
			if generation == 13 { publisher = harness.publisher(now: at.addingTimeInterval(3600)) } // restarted
			_ = await publisher.publish(section, generation: generation)
			XCTAssertEqual(try harness.oldPercents(), [10, 11], name)
			XCTAssertEqual(try harness.oldPercents("codex"), [40, 41], name)
			XCTAssertEqual(harness.shownPercents("claude"), [10, 11], name)
			XCTAssertEqual(harness.shownPercents("codex"), [40, 41], name)
			XCTAssertTrue(harness.decided.isSubset(of: ["antigravity"]), name)
			let (reloads, operations) = (harness.quotaReloads, harness.operations)
			generation += 1
			_ = await publisher.publish(section, generation: generation)
			XCTAssertEqual(harness.quotaReloads, reloads, "\(name): the same figures are not announced again")
			XCTAssertEqual(harness.operations, operations, name)
		}
		XCTAssertEqual(harness.decided, ["antigravity"])
		XCTAssertFalse(harness.operations.contains { [.writeDraft(client: "claude"), .writeDraft(client: "codex")].contains($0) })
		XCTAssertEqual(try harness.oldSlot(), old.writtenBack(from: at.addingTimeInterval(-3600)), "only the sign-in's deadline is settled")
		XCTAssertNotEqual(try harness.oldSlot(), old)

		// The old figures stay in the file until the new ones are approved.
		let seen = TimelineReloadRecorder()
		harness.onOperation { [harness] operation in
			guard operation == .writeReceipts(.approval) else { return }
			XCTAssertEqual(try harness.oldPercents(), [10, 11])
			seen.record([])
		}
		let reloads = harness.quotaReloads
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10)]), generation: generation + 1)
		XCTAssertEqual(seen.calls.count, 1)
		harness.recover()
		XCTAssertEqual(harness.percents("claude"), [10, 11])
		XCTAssertFalse(try harness.oldSlot().available)
		XCTAssertEqual(try harness.oldSlot().clients, [])
		XCTAssertEqual(harness.quotaReloads, reloads + 1, "the first publication is announced even with equal figures")

		// Losing every file of the publication does not bring them back.
		for name in try harness.files().keys where name.hasPrefix("quota-") {
			try FileManager.default.removeItem(at: harness.directory.appendingPathComponent(name))
		}
		XCTAssertEqual(harness.decided, [])
		for (name, section) in try unread() {
			_ = await harness.publisher(now: at).publish(section, generation: 1)
			XCTAssertEqual(try harness.oldSlot().recordsWithFigures, [:], name)
		}
	}

	/// The section changed while the write waited, so the file is prepared again.
	func testOldFiguresSurviveASecondPreparation() async throws {
		let harness = try upgraded()
		let clock = PublicationTestClock(at)
		let publisher = WidgetSnapshotPublisher(store: harness.store, reloader: WidgetTimelineReloader { _ in }, now: { clock.date },
			beforeCommit: { clock.date = clock.date.addingTimeInterval(20 * 60) })
		let section = try snapshot(["codex": Reading(windows: false), "claude": Reading(email: "c***e@example.test", windows: false), "antigravity": Reading(windows: false)])
		XCTAssertNotEqual(section.forPublication(at: at), section.forPublication(at: at.addingTimeInterval(20 * 60)), "the sign-in expires in between")
		_ = await publisher.publish(section, generation: 1)
		XCTAssertEqual(try harness.oldPercents(), [10, 11])
	}

	func testAFirstRefusalEndsTheOldFigures() async throws {
		func oldClients(_ harness: Harness) throws -> Set<String> { try Set(harness.oldSlot().recordsWithFigures.keys) }
		let others: Set = ["codex", "antigravity"]
		// Together with the section that says so.
		for (reason, kind) in [("signed_out", DesktopQuotaContextV1.Reason.signedOut), ("identity_key_reset", .identityKeyReset)] {
			let harness = try upgraded()
			_ = await harness.publisher(now: at).publish(try snapshot(["codex": Reading(windows: false), "antigravity": Reading(windows: false),
				"claude": Reading(kind: "withdrawal", reason: reason)]), generation: 1)
			XCTAssertEqual(harness.reason("claude"), kind)
			XCTAssertEqual(try oldClients(harness), others, reason)
		}
		// Another account is signed in and has no reading of its own yet.
		let other = try upgraded()
		_ = await other.publisher(now: at).publish(try snapshot(["codex": Reading(windows: false), "claude": Reading(email: "d***d@example.test", windows: false),
			"antigravity": Reading(windows: false)]), generation: 1)
		XCTAssertEqual(other.percents("claude"), [])
		XCTAssertEqual(try oldClients(other), others)
		// Ahead of a publication that has no quota.
		let harness = try upgraded()
		let publisher = harness.publisher(now: at)
		await publisher.withdrawQuota(["claude": .signedOut])
		XCTAssertEqual(harness.decided, ["claude"])
		XCTAssertEqual(harness.quotaReloads, 1, "the Widget still shows them")
		_ = await publisher.publish(try snapshot(.unavailable), generation: 1)
		XCTAssertEqual(try oldClients(harness), others)

		// While a publication without quota waits for its commit.
		let late = try upgraded()
		let barrier = PublicationBarrier()
		let waiting = late.publisher(now: at, beforeCommit: { await barrier.waitOnce() })
		let section = try snapshot(.unavailable)
		let publication = Task { await waiting.publish(section, generation: 1) }
		await barrier.waitUntilBlocked()
		await waiting.withdrawQuota(["claude": .signedOut])
		await barrier.resume()
		_ = await publication.value
		XCTAssertEqual(try oldClients(late), others)

		// The refusal cannot be written, not even as pending.
		let failing = try upgraded()
		failing.fail { $0 == .writeReceipts(.withdrawal) }
		let obstacle = failing.directory.appendingPathComponent(AppGroupQuotaFile.pendingPrefix + "claude.tmp")
		try FileManager.default.createDirectory(at: obstacle, withIntermediateDirectories: false)
		let blocked = failing.publisher(now: at)
		await blocked.withdrawQuota(["claude": .signedOut])
		XCTAssertEqual(failing.decided, [])
		let undelivered = await blocked.undeliveredQuotaClients
		XCTAssertEqual(undelivered, ["claude"])
		_ = await blocked.publish(try snapshot(.unavailable), generation: 1)
		XCTAssertEqual(try oldClients(failing), others)
	}

	/// The sign-in beside the old figures is not the current one any more. They
	/// go with the first call that can tell, before the shared file is prepared.
	func testAnotherSignInRefusesOldFiguresAheadOfThePublication() async throws {
		for windows in [false, true] {
			let moved = ["codex": Reading(windows: false), "claude": Reading(percent: 70, email: "d***d@example.test", windows: windows), "antigravity": Reading(windows: false)]
			let harness = try upgraded()
			let before = try harness.files()[AppGroupSnapshotStore.fileName]
			let publisher = harness.publisher(now: at)
			let delivered = await publisher.withdrawQuota(requiredBy: try section(moved))
			XCTAssertTrue(delivered)
			XCTAssertEqual(try harness.files()[AppGroupSnapshotStore.fileName], before)
			XCTAssertEqual(harness.reason("claude"), .contextChanged)
			XCTAssertNil(harness.shownPercents("claude"))
			XCTAssertEqual(harness.shownPercents("codex"), [40, 41])
			XCTAssertEqual(harness.quotaReloads, 1)
			await publisher.withdrawQuota(requiredBy: try section(moved))
			XCTAssertEqual(harness.quotaReloads, 1, "refused once")
			_ = await publisher.publish(try snapshot(moved), generation: 1)
			XCTAssertEqual(harness.percents("claude"), windows ? [70, 71] : [])
			XCTAssertEqual(harness.reader.read()?.subscription.clients.first { $0.client == "claude" }?.identity.value?.emailMasked.value, "d***d@example.test")

			// It holds when the refusal cannot be written, and after a restart.
			let failing = try upgraded()
			failing.fail { $0 == .writeReceipts(.withdrawal) }
			let refused = await failing.publisher(now: at).withdrawQuota(requiredBy: try section(moved))
			XCTAssertFalse(refused)
			XCTAssertEqual(failing.decided, ["claude"])
			_ = await failing.publisher(now: at).publish(try snapshot(.unavailable), generation: 1)
			XCTAssertNil(try failing.oldPercents())
			XCTAssertEqual(try failing.oldPercents("codex"), [40, 41])
			failing.recover()
			_ = await failing.publisher(now: at).publish(try snapshot(moved), generation: 1)
			XCTAssertEqual(failing.percents("claude"), windows ? [70, 71] : [])
		}
	}

	/// Two accounts can share a mask. The producer then says that what it read
	/// so far was rejected, which is a refusal of the old figures too.
	func testRejectedReadingsEndTheOldFiguresOfTheSameMask() async throws {
		let harness = try upgraded(["codex": Reading(percent: 20, email: "c***e@example.test")])
		_ = await harness.publisher(now: at).publish(try snapshot(["codex": Reading(rejectedThrough: 5, email: "c***e@example.test", windows: false),
			"claude": Reading(windows: false), "antigravity": Reading(windows: false)]), generation: 1)
		XCTAssertNil(harness.shownPercents("codex"))
		XCTAssertNil(try harness.oldPercents("codex"))
		XCTAssertEqual(try harness.oldPercents("claude"), [40, 41])
	}

	/// What was learnt about an account is not lost with the write that would
	/// have kept it, nor with a publication another one overtook.
	func testAFailedAccountCheckOutlivesTheWriteThatShouldHaveKeptIt() async throws {
		func confirmed(_ harness: Harness) throws -> Bool? { try harness.oldSlot().clients.first { $0.client == "claude" }?.attributionConfirmed }
		let failed = try snapshot(["codex": Reading(windows: false), "claude": Reading(windows: false), "antigravity": Reading(windows: false)]) { presentation in
			presentation["clients"] = (presentation["clients"] as? [Object])?.map { source in
				guard source["client"] as? String == "claude", var identity = source["identity"] as? Object else { return source }
				(identity["unknown_reason"], identity["failure"]) = ("probe_failed", "probe_failed")
				return source.merging(["identity": identity]) { $1 }
			}
		}
		let nothing = try snapshot(.unavailable)

		let harness = try upgraded()
		let publisher = harness.publisher(now: at)
		harness.replacesFile = false
		_ = await publisher.publish(failed, generation: 1)
		XCTAssertEqual(try confirmed(harness), true, "nothing could be written")
		// Nor by a lesser finding: the account answers with another plan.
		_ = await publisher.publish(try snapshot(["codex": Reading(windows: false), "claude": Reading(email: "c***e@example.test", windows: false),
			"antigravity": Reading(windows: false)]) { presentation in
			presentation["clients"] = (presentation["clients"] as? [Object])?.map { source in
				guard source["client"] as? String == "claude", let plan = source["plan_display"] as? Object else { return source }
				return source.merging(["plan_display": plan.merging(["short_name": "Pro"]) { $1 }]) { $1 }
			}
		}, generation: 2)
		harness.replacesFile = true
		let reloads = harness.quotaReloads
		_ = await publisher.publish(nothing, generation: 3)
		XCTAssertEqual(try confirmed(harness), false)
		XCTAssertEqual(harness.quotaReloads, reloads + 1)
		XCTAssertEqual(harness.shownPercents("claude"), [10, 11])
		_ = await publisher.publish(nothing, generation: 4)
		XCTAssertEqual(harness.quotaReloads, reloads + 1, "told once")

		let overtaken = try upgraded()
		let barrier = PublicationBarrier()
		let waiting = overtaken.publisher(now: at, beforeCommit: { await barrier.waitOnce() })
		let first = Task { await waiting.publish(failed, generation: 1) }
		await barrier.waitUntilBlocked()
		_ = await waiting.publish(nothing, generation: 2)
		await barrier.resume()
		let result = await first.value
		XCTAssertEqual(result, .superseded)
		XCTAssertEqual(try confirmed(overtaken), false)
		XCTAssertEqual(try overtaken.oldSlot().clients.first { $0.client == "codex" }, try upgraded().oldSlot().clients.first { $0.client == "codex" })
	}

	/// How the last update went is kept until it is written, too, and the newest
	/// report counts.
	func testAFailedUpdateOutlivesTheWriteThatShouldHaveKeptIt() async throws {
		func update(_ failure: Any) throws -> AppGroupDesktopSnapshotV1 {
			try snapshot(["codex": Reading(windows: false), "claude": Reading(email: "c***e@example.test", windows: false), "antigravity": Reading(windows: false)]) { presentation in
				presentation["clients"] = (presentation["clients"] as? [Object])?.map { source in
					source.merging(["failure": source["client"] as? String == "claude" ? failure : "never_probed"]) { $1 }
				}
			}
		}
		for (reports, expected) in [(["probe_failed"], DesktopQuotaReasonV1.probeFailed), (["probe_failed", "never_probed"], .probeFailed), (["probe_failed", NSNull()], nil), ([NSNull(), "parse_failed"], .parseFailed)] as [([Any], DesktopQuotaReasonV1?)] {
			let harness = try upgraded()
			let publisher = harness.publisher(now: at)
			harness.replacesFile = false
			var generation: UInt64 = 0
			for report in reports {
				generation += 1
				_ = await publisher.publish(try update(report), generation: generation)
			}
			XCTAssertEqual(try harness.oldSlot().clients.compactMap(\.failure), [], "nothing could be written")
			harness.replacesFile = true
			_ = await publisher.publish(try snapshot(.unavailable), generation: generation + 1)
			XCTAssertEqual(try harness.oldSlot().clients.first { $0.client == "claude" }?.failure, expected)
			XCTAssertEqual(try harness.oldSlot().clients.first { $0.client == "claude" }?.attributionConfirmed, true)
			XCTAssertEqual(try harness.oldSlot().clients.filter { $0.client != "claude" }.compactMap(\.failure), [])
		}
	}

	/// What was learnt while another writer was busy speaks of the record of
	/// then, and of nothing published before it arrived or since.
	func testWhatIsHeldForABusyWriterReachesNoLaterFigures() async throws {
		let idle = Reading(windows: false)
		func move(_ presentation: inout Object, to revision: Int) {
			var transaction = presentation["transaction"] as! Object
			transaction["revision"] = revision
			presentation["transaction"] = transaction
		}
		func failed(revision: Int) throws -> AppGroupDesktopSnapshotV1 {
			try snapshot(["codex": idle, "claude": idle, "antigravity": idle]) { presentation in
				move(&presentation, to: revision)
				presentation["clients"] = (presentation["clients"] as? [Object])?.map { source in
					guard source["client"] as? String == "claude", var identity = source["identity"] as? Object else { return source }
					(identity["unknown_reason"], identity["failure"]) = ("probe_failed", "probe_failed")
					return source.merging(["identity": identity, "failure": "probe_failed"]) { $1 }
				}
			}
		}
		func hold(_ publisher: WidgetSnapshotPublisher, _ harness: Harness, _ value: AppGroupDesktopSnapshotV1) async throws {
			let other = try harness.store.acquiringWriter()
			let result = await publisher.publish(value, generation: 1)
			XCTAssertEqual(result, .superseded)
			withExtendedLifetime(other) {}
		}
		func claude(_ harness: Harness) throws -> AppGroupQuotaClient? { try harness.oldSlot().clients.first { $0.client == "claude" } }

		// The other writer publishes this client's first figures meanwhile.
		let published = try upgraded(), barrier = PublicationBarrier()
		let owner = published.publisher(now: at, beforeCommit: { await barrier.waitOnce() })
		let first = try snapshot(["codex": idle, "claude": Reading(percent: 60, email: "c***e@example.test"), "antigravity": idle])
		let writing = Task { await owner.publish(first, generation: 1) }
		await barrier.waitUntilBlocked()
		let late = published.publisher(now: at)
		let busy = await late.publish(try failed(revision: 90), generation: 1)
		XCTAssertEqual(busy, .superseded)
		await barrier.resume()
		_ = await writing.value
		_ = await late.publish(try snapshot(.unavailable), generation: 2)
		XCTAssertEqual(published.shownPercents("claude"), [60, 61])
		let shown = published.reader.read()?.subscription.clients.first { $0.client == "claude" }
		XCTAssertEqual(shown?.attributionConfirmed, true)
		XCTAssertEqual(shown?.identity.value?.emailMasked.value, "c***e@example.test")
		XCTAssertNil(shown?.failure)

		// Other old figures, or another account's, stand there meanwhile.
		for (reading, holds) in [(Reading(percent: 10, email: "c***e@example.test"), true), (Reading(percent: 20, email: "c***e@example.test"), false),
			(Reading(percent: 10, email: "d***e@example.test"), false)] {
			let harness = try upgraded(), publisher = harness.publisher(now: at)
			try await hold(publisher, harness, failed(revision: 90))
			try harness.store.write(harness.store.read().replacingSubscription(upgraded(["claude": reading]).oldSlot()), publicationTime: at)
			_ = await publisher.publish(try snapshot(.unavailable), generation: 2)
			XCTAssertEqual(try claude(harness)?.attributionConfirmed, !holds)
			XCTAssertEqual(try claude(harness)?.failure, holds ? .probeFailed : nil)
		}

		// Once written it is not held any longer: another writer's later success
		// stands.
		let shared = try upgraded(), one = shared.publisher(now: at)
		_ = await one.publish(try failed(revision: 90), generation: 1)
		XCTAssertEqual(try claude(shared)?.failure, .probeFailed)
		_ = await shared.publisher(now: at).publish(try snapshot(["codex": idle, "claude": Reading(email: "c***e@example.test", windows: false), "antigravity": idle]), generation: 1)
		XCTAssertNil(try claude(shared)?.failure)
		_ = await one.publish(try snapshot(.unavailable), generation: 2)
		XCTAssertNil(try claude(shared)?.failure)
		XCTAssertEqual(try claude(shared)?.attributionConfirmed, false)

		// Something newer had been published when it arrived.
		for (revision, holds) in [(79, false), (81, true)] {
			let harness = try upgraded()
			func codex(revision: Int) throws -> AppGroupDesktopSnapshotV1 {
				try snapshot(["codex": Reading(percent: 70), "claude": Reading(email: "c***e@example.test", windows: false), "antigravity": idle]) { move(&$0, to: revision) }
			}
			_ = await harness.publisher(now: at).publish(try codex(revision: 80), generation: 1)
			XCTAssertEqual(harness.decided, ["codex"])
			let publisher = harness.publisher(now: at)
			try await hold(publisher, harness, failed(revision: revision))
			_ = await publisher.publish(try codex(revision: 90), generation: 2)
			XCTAssertEqual(try claude(harness)?.attributionConfirmed, !holds, "\(revision)")
			XCTAssertEqual(harness.shownPercents("claude"), [10, 11])
			XCTAssertEqual(harness.shownPercents("codex"), [70, 71])
		}
	}

	/// Receipts that cannot be read may have refused anyone, for the App too.
	func testTheAppReadsNoOldFiguresBesideUnreadableReceipts() async throws {
		let harness = try upgraded()
		XCTAssertEqual(try harness.store.read().subscription, try harness.oldSlot(), "nothing was decided")
		let url = harness.directory.appendingPathComponent(AppGroupQuotaFile.receipts)
		try Data("{".utf8).write(to: url)
		try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
		XCTAssertEqual(try harness.store.read().subscription, .unavailable)
	}

	/// The first figures equal the old ones: they are announced once, and the
	/// file is written again without the old ones even if its first write failed.
	func testAClientsOwnFirstFiguresReplaceOnlyItsOldOnes() async throws {
		let harness = try upgraded()
		let publisher = harness.publisher(now: at)
		let waiting = try snapshot(["codex": Reading(windows: false), "claude": Reading(windows: false), "antigravity": Reading(windows: false)])
		_ = await publisher.publish(waiting, generation: 1)
		XCTAssertEqual(harness.decided, [])
		let reloads = harness.quotaReloads
		let first = try snapshot(["codex": Reading(windows: false), "claude": Reading(percent: 10, email: "c***e@example.test"), "antigravity": Reading(windows: false)])
		harness.replacesFile = false
		_ = await publisher.publish(first, generation: 2)
		XCTAssertEqual(harness.decided, [], "nothing is published beside a file that was not written")
		XCTAssertEqual(harness.shownPercents("claude"), [10, 11])
		harness.replacesFile = true
		_ = await publisher.publish(first, generation: 3)
		XCTAssertEqual(harness.decided, ["claude"])
		XCTAssertEqual(harness.quotaReloads, reloads + 1)
		XCTAssertNil(try harness.oldPercents())
		for (client, percents) in [("codex", [40, 41]), ("antigravity", [40])] as [(String, [Double?])] {
			XCTAssertEqual(try harness.oldPercents(client), percents)
			XCTAssertEqual(harness.shownPercents(client), percents)
		}
		XCTAssertEqual(harness.shownPercents("claude"), [10, 11])
	}

	/// A publication that names no selection keeps the old one for what is left
	/// of the old figures, and hides nothing it publishes itself.
	func testTheOldSelectionHidesNothingPublishedSince() async throws {
		let harness = try upgraded(only: ["claude", "codex"])
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: harness.store.snapshotURL)) as? Object)
		var old = try XCTUnwrap(object["subscription"] as? Object)
		old["selected_clients"] = ["claude"]
		object["subscription"] = old
		try JSONSerialization.data(withJSONObject: object).write(to: harness.store.snapshotURL)
		_ = await harness.publisher(now: at).publish(try snapshot(["claude": Reading(windows: false), "codex": Reading(percent: 70)]) {
			$0["selected_clients"] = NSNull()
		}, generation: 1)
		XCTAssertNil(try harness.receipts().selectedClients)
		XCTAssertEqual(harness.shownPercents("codex"), [70, 71])
		XCTAssertEqual(harness.shownPercents("claude"), [10, 11])

		// Nothing but a refusal: the others are still not selected.
		let refused = try upgraded(only: ["claude"])
		try JSONSerialization.data(withJSONObject: object).write(to: refused.store.snapshotURL)
		await refused.publisher(now: at).withdrawQuota(["claude": .signedOut])
		guard case let .known(snapshot) = refused.store.readExisting() else { return XCTFail("unreadable") }
		XCTAssertEqual(snapshot.subscription.selectedClients, ["claude"])
		XCTAssertEqual(snapshot.subscription.quotaAccess(for: "codex"), .notSelected)
	}

	/// The receipts decide; the shared file follows.
	func testOldFiguresLeftBesideAPublicationAreRemovedByTheNextWrite() async throws {
		for ends in [false, true] {
			var harness = try upgraded()
			var publisher = harness.publisher(now: at)
			let image = TimelineReloadRecorder()
			harness.onOperation { [harness] operation in
				guard operation == .readBackReceipts(.approval) else { return }
				if ends { _ = try harness.image(named: "ended") } else { harness.replacesFile = false }
				image.record([])
			}
			let result = await publisher.publish(try snapshot(["claude": Reading(percent: 70)]), generation: 1)
			XCTAssertEqual(image.calls.count, 1)
			if ends {
				harness = Harness(harness.directory.deletingLastPathComponent().appendingPathComponent("ended"))
				publisher = harness.publisher(now: at)
			} else {
				guard case .published = result else { return XCTFail("\(result)") }
			}
			harness.recover()
			harness.replacesFile = true
			XCTAssertEqual(harness.percents("claude"), [70, 71])
			XCTAssertEqual(try harness.oldPercents(), [10, 11], "ends \(ends)")
			_ = await publisher.publish(try snapshot(.unavailable), generation: 2)
			XCTAssertEqual(harness.percents("claude"), [70, 71])
			XCTAssertEqual(try harness.oldSlot().recordsWithFigures, [:], "ends \(ends)")
		}
	}

	/// A state without figures has nothing to protect: any section replaces it.
	func testAnOldSectionWithoutFiguresGivesWayToAnythingRead() async throws {
		let harness = try upgraded(only: [])
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["codex": Reading(windows: false), "claude": Reading(windows: false),
			"antigravity": Reading(kind: "withdrawal", reason: "signed_out")]), generation: 1)
		XCTAssertEqual(harness.reason("antigravity"), .signedOut)
		XCTAssertFalse(try harness.oldSlot().available)
	}

	// MARK: Withdrawals

	/// The refusal is on disk before the replacement is even prepared.
	func testAnotherAccountIsRefusedBeforeItsReplacementIsWritten() async throws {
		for (name, next, root, epoch) in [
			("next generation", Reading(percent: 70, generation: 2), "1:1", 1),
			("another root", Reading(percent: 70), "1:2", 1),
			("rebuilt core", Reading(percent: 70), "1:1", 2),
		] {
			let harness = try harness()
			let publisher = harness.publisher(now: at)
			_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10, email: "a***a@example.test")]), generation: 1)
			let between = TimelineReloadRecorder()
			harness.onOperation { [harness] operation in
				guard operation == .writeDraft(client: "claude") else { return }
				XCTAssertEqual(harness.reason("claude"), .contextChanged, name)
				XCTAssertEqual(harness.percents("claude"), [], name)
				if name == "next generation" { XCTAssertEqual(harness.percents("codex"), [40, 41], "the other clients stand") }
				between.record([.quota])
			}
			harness.clearOperations()
			_ = await publisher.publish(try snapshot(["claude": next], root: root, epoch: epoch), generation: 2)
			XCTAssertEqual(between.calls.count, 1, name)
			XCTAssertEqual(harness.operations.first, .writeReceipts(.withdrawal), name)
			XCTAssertEqual(harness.percents("claude"), [70, 71], name)
			XCTAssertEqual(try harness.receipts().clients["claude"]?.withdrawalSequence, 1, name)
			XCTAssertEqual(try harness.receipts().clients["codex"]?.withdrawalSequence, name == "next generation" ? 0 : 1, name)
			XCTAssertFalse(try harness.files().values.contains { String(decoding: $0, as: UTF8.self).contains("a***a@example.test") }, name)
		}
	}

	func testAWithdrawalAndItsReasonReplaceTheFigures() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		let all = try snapshot(["claude": Reading(percent: 10, email: "a***a@example.test")])
		_ = await publisher.publish(all, generation: 1)
		var generation: UInt64 = 1
		func publish(_ next: AppGroupDesktopSnapshotV1) async -> WidgetSnapshotPublicationResult {
			generation += 1
			return await publisher.publish(next, generation: generation)
		}
		let reasons: [(String, DesktopQuotaContextV1.Reason?, DesktopQuotaReasonV1?)] = [
			("signed_out", .signedOut, nil),
			("identity_key_reset", .identityKeyReset, nil),
			("non_subscription", nil, .nonSubscription),
			("not_official", nil, .notOfficial),
			("route_conflict", nil, .routeConflict),
		]
		for (index, item) in reasons.enumerated() {
			let (reason, discarded, inapplicable) = item
			let sequence = try XCTUnwrap(harness.receipts().clients["claude"]).withdrawalSequence
			let withdrawn = try snapshot(["claude": Reading(kind: "withdrawal", reason: reason, sequence: 5 + index)])
			_ = await publish(withdrawn)
			guard case let .record(record)? = harness.reader.read()?.subscription.quotaAccess(for: "claude") else { return XCTFail(reason) }
			XCTAssertEqual(record.quotaContext.value?.reason, discarded, reason)
			XCTAssertEqual(record.applicableReason, inapplicable, reason)
			XCTAssertEqual(record.applicable, inapplicable == nil, reason)
			XCTAssertTrue(record.windows.isEmpty && record.identity.value == nil && record.plan == nil && record.planDisplay.value == nil, reason)
			XCTAssertEqual(harness.percents("codex"), [40, 41], "\(reason): the other clients stand")
			XCTAssertEqual(try harness.receipts().clients["claude"]?.withdrawalSequence, sequence + 1, reason)
			// The same reason on every later beat is not a new withdrawal.
			harness.clearOperations()
			let repeated = await publish(withdrawn)
			XCTAssertEqual(repeated, .published(affectedKinds: []), reason)
			XCTAssertEqual(harness.operations, [], reason)
			// Permanent withdrawal requires a later reading.
			let old = try XCTUnwrap(harness.receipts().clients["claude"]).publicationID
			_ = await publish(try snapshot(["claude": Reading(sequence: 5 + index)]))
			XCTAssertEqual(harness.percents("claude"), [], reason)
			_ = await publish(try snapshot(["claude": Reading(percent: 10, sequence: 6 + index)]))
			XCTAssertEqual(harness.percents("claude"), [10, 11], reason)
			XCTAssertGreaterThan(try XCTUnwrap(harness.receipts().clients["claude"]).publicationID, old, reason)
		}
		_ = await publish(try snapshot { $0["selected_clients"] = ["codex", "antigravity"] })
		XCTAssertEqual(harness.reader.read()?.subscription.quotaAccess(for: "claude"), .notSelected)
		XCTAssertEqual(harness.reader.read()?.subscription.clients.map(\.client), ["codex", "antigravity"])
	}

	/// A rejected Codex reading goes; what the same round read stays, and the
	/// standing rejection is not a new one on every beat.
	func testARejectedCodexReadingIsWithdrawnOnce() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["codex": Reading(percent: 10, generation: 0, sequence: 6)]), generation: 1)
		harness.clearOperations()
		let conflict = try snapshot(["codex": Reading(percent: 55, generation: 0, sequence: 7, rejectedThrough: 6)])
		_ = await publisher.publish(conflict, generation: 2)
		XCTAssertEqual(harness.operations.first, .writeReceipts(.withdrawal))
		XCTAssertEqual(harness.percents("codex"), [55, 56])
		// Nothing newer than the rejection: no figures, and no churn either.
		let empty = try snapshot(["codex": Reading(generation: 0, sequence: 9, rejectedThrough: 9, windows: false)])
		_ = await publisher.publish(empty, generation: 3)
		XCTAssertEqual(harness.percents("codex"), [])
		harness.clearOperations()
		let repeated = await publisher.publish(empty, generation: 4)
		XCTAssertEqual(repeated, .published(affectedKinds: []))
		XCTAssertEqual(harness.operations, [])
	}

	func testALateAnswerCannotReplaceANewerPublication() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 70, generation: 2)]), generation: 2)
		let replayed = await publisher.publish(try snapshot(["claude": Reading(percent: 10, generation: 1)]), generation: 1)
		XCTAssertEqual(replayed, .superseded)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10, generation: 1)]), generation: 3)
		XCTAssertEqual(harness.percents("claude"), [70, 71], "an earlier generation, in a later operation")
		// Also after the newer generation was itself withdrawn.
		_ = await publisher.publish(try snapshot(["claude": Reading(kind: "withdrawal", reason: "context_changed", generation: 3)]), generation: 4)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 70, generation: 2)]), generation: 5)
		XCTAssertEqual(harness.percents("claude"), [])
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 80, generation: 3, sequence: 6)]), generation: 6)
		XCTAssertEqual(harness.percents("claude"), [80, 81], "the new generation's first reading")
	}

	func testReceiptsRefuseOldNumbers() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		for (index, percent) in [10.0, 20].enumerated() {
			_ = await publisher.publish(try snapshot(["claude": Reading(percent: percent)]), generation: UInt64(index + 1))
		}
		let store = harness.store
		let current = try XCTUnwrap(harness.receipts().clients["claude"])
		XCTAssertEqual(current.publicationID, 2)
		let client = try XCTUnwrap(harness.reader.read()?.subscription.clients.first { $0.client == "claude" })
		func approve(_ publicationID: UInt64, _ sequence: UInt64, write: Bool = true) throws -> Set<String> {
			var entry = current
			(entry.publicationID, entry.withdrawalSequence) = (publicationID, sequence)
			let draft = AppGroupQuotaDraft(publicationID: publicationID, withdrawalSequence: sequence, client: client)
			let bytes = try JSONEncoder().encode(draft)
			let url = harness.directory.appendingPathComponent(AppGroupQuotaFile.draft("claude", publicationID))
			if write {
				try bytes.write(to: url)
				try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
			}
			return try store.approveQuota(["claude": entry], settings: nil, expected: harness.receipts(), bytes: ["claude": bytes])
		}
		XCTAssertEqual(try approve(1, 0), [], "an older publication")
		XCTAssertEqual(try approve(2, 0), [], "the same one again")
		XCTAssertEqual(try harness.receipts().clients["claude"], current)
		XCTAssertEqual(store.withdrawQuota(["claude": .init(reason: .signedOut)], settings: nil), ["claude": .refused])
		XCTAssertEqual(try approve(2, 0), [], "the withdrawn one")
		XCTAssertEqual(try approve(3, 0), [], "a newer one prepared before the withdrawal")
		XCTAssertEqual(try harness.receipts().clients["claude"]?.allowed, false)
		XCTAssertEqual(try approve(3, 1, write: false), [], "wrong withdrawal sequence in the file")
		XCTAssertEqual(try approve(4, 1, write: false), [], "missing file")
		XCTAssertEqual(try approve(3, 1), ["claude"])
	}

	func testAWithdrawalDuringPreparationWins() async throws {
		let harness = try harness()
		let barrier = PublicationBarrier()
		_ = await harness.publisher(now: at).publish(try snapshot(["claude": Reading(percent: 10)]), generation: 1)
		let publisher = harness.publisher(now: at, beforeCommit: { await barrier.waitOnce() })
		let next = try snapshot(["claude": Reading(percent: 20), "codex": Reading(percent: 30)])
		let update = Task { await publisher.publish(next, generation: 1) }
		await barrier.waitUntilBlocked()
		await publisher.withdrawQuota(["claude": .notOfficial])
		XCTAssertEqual(harness.percents("claude"), [], "refused at once, not with the update")
		XCTAssertEqual(harness.percents("codex"), [40, 41])
		await barrier.resume()
		_ = await update.value
		XCTAssertEqual(harness.percents("claude"), [], "neither A nor the B prepared before")
		XCTAssertEqual(harness.percents("codex"), [30, 31])
	}

	/// The coordinator can refuse first and collect the rest afterwards.
	func testASectionCanBeRefusedAheadOfItsPublication() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10)]), generation: 1)
		await publisher.withdrawQuota(requiredBy: try section(["claude": Reading(percent: 70, generation: 2)]))
		XCTAssertEqual(harness.reason("claude"), .contextChanged)
		XCTAssertEqual(harness.percents("codex"), [40, 41])
		XCTAssertEqual(harness.quotaReloads, 2, "requested with the refusal")
	}

	// MARK: Reading

	func testACandidateIsCheckedAgainUnderTheLock() async throws {
		let harness = try harness()
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10)]), generation: 1)
		let candidate = try XCTUnwrap(harness.reader.candidate())
		let sealed = try XCTUnwrap(harness.reader.seal(candidate) { $0 })
		XCTAssertTrue(sealed.isCurrent)
		func percents(_ quota: AppGroupAuthorizedQuota?, _ client: String) -> [Double?]? {
			quota?.subscription.clients.first { $0.client == client }?.windows.map(\.usedPercent)
		}
		// An ordinary update: the old candidate is left out, never relabelled.
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 20)]), generation: 2)
		let stale = try XCTUnwrap(harness.reader.seal(candidate) { $0 })
		XCTAssertFalse(stale.isCurrent)
		XCTAssertNil(percents(stale, "claude"))
		XCTAssertEqual(percents(stale, "codex"), [40, 41])
		XCTAssertEqual(harness.percents("claude"), [20, 21])
		// A withdrawal between the last read and the lock.
		let late = try XCTUnwrap(harness.reader.candidate())
		await publisher.withdrawQuota(["claude": .signedOut])
		let refused = try XCTUnwrap(harness.reader.seal(late) { $0 })
		XCTAssertEqual(percents(refused, "claude"), [])
		XCTAssertNil(refused.publications["claude"])
		XCTAssertEqual(percents(refused, "codex"), [40, 41])
	}

	func testTheReaderWaitsForNoOneAndShowsNothingWithoutTheLock() async throws {
		let harness = try harness()
		_ = await harness.publisher(now: at).publish(try snapshot(), generation: 1)
		let candidate = try XCTUnwrap(harness.reader.candidate())
		let directory = try AppGroupQuotaDirectory(harness.directory)
		try directory.locked(exclusive: true) {
			XCTAssertNil(harness.reader.seal(candidate) { $0 })
		}
		XCTAssertNotNil(harness.reader.seal(candidate) { $0 })
		XCTAssertNil(AppGroupQuotaReader(directoryURL: harness.directory.appendingPathComponent("absent")).read())
	}

	func testAuthorizationFilesAreJudgedOnTheOpenedDescriptor() async throws {
		let harness = try harness()
		_ = await harness.publisher(now: at).publish(try snapshot(), generation: 1)
		let directory = try AppGroupQuotaDirectory(harness.directory)
		let receipts = harness.directory.appendingPathComponent(AppGroupQuotaFile.receipts)
		let first = try directory.read(AppGroupQuotaFile.receipts)
		let opened = open(receipts.path, O_RDONLY)
		defer { close(opened) }
		XCTAssertEqual(harness.store.withdrawQuota(["claude": .init(reason: .signedOut)], settings: nil), ["claude": .refused])
		XCTAssertEqual(try AppGroupQuotaDirectory.contents(of: opened), first, "a replaced file is one complete old version")
		XCTAssertNotEqual(try directory.read(AppGroupQuotaFile.receipts), first)

		func rejected(_ name: String, _ expected: AppGroupSnapshotByteReadError, _ make: (URL) throws -> Void) throws {
			let url = harness.directory.appendingPathComponent("probe")
			defer { try? FileManager.default.removeItem(at: url) }
			try make(url)
			XCTAssertThrowsError(try directory.read("probe"), name) { XCTAssertEqual($0 as? AppGroupSnapshotByteReadError, expected, name) }
		}
		func file(_ url: URL, bytes: Int = 4, mode: Int = 0o600) throws {
			try Data(repeating: 0, count: bytes).write(to: url)
			try FileManager.default.setAttributes([.posixPermissions: mode], ofItemAtPath: url.path)
		}
		try rejected("symbolic link", .unsafeFile) { try FileManager.default.createSymbolicLink(at: $0, withDestinationURL: receipts) }
		try rejected("hard link", .unsafeFile) { try FileManager.default.linkItem(at: receipts, to: $0) }
		try rejected("readable by others", .unsafeFile) { try file($0, mode: 0o644) }
		try rejected("directory", .unsafeFile) { try FileManager.default.createDirectory(at: $0, withIntermediateDirectories: false) }
		try rejected("named pipe", .unsafeFile) { XCTAssertEqual(mkfifo($0.path, 0o600), 0) }
		try rejected("oversized", .oversized) { try file($0, bytes: AppGroupQuotaFile.maximumBytes + 1) }
		try rejected("absent", .missing) { _ in }
		try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: harness.directory.path)
		XCTAssertThrowsError(try AppGroupQuotaDirectory(harness.directory))
		XCTAssertNil(harness.reader.read())
	}

	func testUnusableReceiptsShowNothingUntilTheNextPublication() async throws {
		let harness = try harness()
		_ = await harness.publisher(now: at).publish(try snapshot(["claude": Reading(percent: 10)]), generation: 1)
		for (index, bytes) in [Data("not-json".utf8), Data(#"{"format_version":2,"reading":true,"clients":{}}"#.utf8)].enumerated() {
			let receipts = harness.directory.appendingPathComponent(AppGroupQuotaFile.receipts)
			try bytes.write(to: receipts)
			try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: receipts.path)
			XCTAssertNil(harness.reader.read(), "the newest draft is no substitute")
			_ = await harness.publisher(now: at).publish(try snapshot(["claude": Reading(percent: 20)]), generation: 1)
			XCTAssertEqual(harness.percents("claude"), [20, 21])
			XCTAssertEqual(harness.reader.read()?.publications["claude"]?.id, UInt64(index + 2), "numbers never repeat")
		}
	}

	// MARK: Failed withdrawals

	private static func isWithdrawal(_ operation: AppGroupQuotaOperation) -> Bool {
		operation == .writeReceipts(.withdrawal) || operation == .readBackReceipts(.withdrawal)
	}
	private static func isRemoval(_ operation: AppGroupQuotaOperation) -> Bool {
		if case .removeDraft = operation { true } else { false }
	}
	private static func isSlot(_ operation: AppGroupQuotaOperation) -> Bool {
		if case .writeFaultSlot = operation { true } else { false }
	}
	private static func isDraft(_ operation: AppGroupQuotaOperation) -> Bool {
		if case .writeDraft = operation { true } else { false }
	}

	/// One failing step is never enough to keep the old figures readable.
	func testASingleFailedStepStillStopsTheOldFigures() async throws {
		let next = ["claude": Reading(percent: 70, generation: 2)]
		let cases: [(String, @Sendable (AppGroupQuotaOperation) -> Bool)] = [
			("replacement not written", Self.isDraft),
			("refusal not written", { $0 == .writeReceipts(.withdrawal) }),
			("refusal written, not confirmed", { $0 == .readBackReceipts(.withdrawal) }),
			("replacement not allowed", { $0 == .writeReceipts(.approval) }),
		]
		for (name, failing) in cases {
			let harness = try harness()
			let publisher = harness.publisher(now: at)
			_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10)]), generation: 1)
			harness.fail(failing)
			let result = await publisher.publish(try snapshot(next), generation: 2)
			XCTAssertFalse(harness.percents("claude")?.contains(10) ?? false, name)
			XCTAssertEqual(harness.percents("codex"), [40, 41], "\(name): the other clients stand")
			let undelivered = await publisher.undeliveredQuotaClients
			if name == "refusal not written" {
				XCTAssertEqual(undelivered, ["claude"])
				XCTAssertNil(harness.percents("claude"))
				harness.recover()
				_ = await publisher.publish(try snapshot(next), generation: 3)
				let recovered = await publisher.undeliveredQuotaClients
				XCTAssertEqual(recovered, [])
			} else {
				XCTAssertEqual(undelivered, [], "\(name): nothing is left to signal")
			}
			XCTAssertEqual(try harness.slot("claude").state, .normal, name)
			if name.hasPrefix("replacement") {
				XCTAssertEqual(result, .indeterminateAfterCommit(attemptedGeneration: 2, issue: .storageUnavailable), name)
				XCTAssertEqual(harness.percents("claude"), [], name)
				let reloads = harness.quotaReloads
				harness.recover()
				_ = await publisher.publish(try snapshot(next), generation: 3)
				XCTAssertEqual(harness.quotaReloads, reloads + 1, name)
			}
			XCTAssertEqual(harness.percents("claude"), [70, 71], name)
			XCTAssertEqual(try harness.files().keys.filter { $0.hasPrefix(AppGroupQuotaFile.draftPrefix) }.count, 3, name)
		}
	}

	private func failedWithdrawal(_ harness: Harness, slots: Bool = true) async throws -> WidgetSnapshotPublisher {
		let publisher = harness.publisher(now: at)
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 10, email: "a***a@example.test")]), generation: 1)
		harness.fail { Self.isWithdrawal($0) || Self.isRemoval($0) || Self.isDraft($0) || !slots && Self.isSlot($0) }
		let result = await publisher.publish(try snapshot(["claude": Reading(percent: 70, generation: 2)]), generation: 2)
		XCTAssertEqual(result, .indeterminateAfterCommit(attemptedGeneration: 2, issue: .storageUnavailable))
		let undelivered = await publisher.undeliveredQuotaClients
		XCTAssertEqual(undelivered, ["claude"])
		return publisher
	}

	private func run(_ publisher: WidgetSnapshotPublisher, _ harness: Harness, seconds: Int, step: Int = 30) async {
		for _ in 0 ..< seconds / step {
			harness.uptime += TimeInterval(step)
			await publisher.retryQuotaWithdrawals()
		}
	}

	func testAFailingWithdrawalExpiresAfterTenMinutesOfRunning() async throws {
		let harness = try harness()
		let publisher = try await failedWithdrawal(harness)
		XCTAssertEqual(try harness.slot("claude"), .init(state: .withdrawalFailing, publicationID: 1, withdrawalSequence: 1))
		XCTAssertEqual(harness.percents("claude"), [10, 11], "not a signal to hide yet")
		await run(publisher, harness, seconds: 300)
		// Asleep, or stopped without notice: neither counts.
		await publisher.pauseQuotaDelivery()
		harness.uptime += 60
		await publisher.retryQuotaWithdrawals()
		await publisher.resumeQuotaDelivery()
		harness.uptime += 3600
		await publisher.retryQuotaWithdrawals()
		await run(publisher, harness, seconds: 299, step: 23)
		XCTAssertEqual(try harness.slot("claude").state, .withdrawalFailing, "9 min 59 s")
		XCTAssertEqual(harness.percents("claude"), [10, 11])
		let candidate = try XCTUnwrap(harness.reader.candidate())
		let reloads = harness.quotaReloads
		await run(publisher, harness, seconds: 1, step: 1)
		XCTAssertEqual(try harness.slot("claude"), .init(state: .expired, publicationID: 1, withdrawalSequence: 1))
		XCTAssertEqual(harness.percents("claude"), [])
		XCTAssertEqual(harness.reader.seal(candidate) { $0.subscription.clients.first { $0.client == "claude" }?.windows.count }, 0)
		XCTAssertEqual(harness.percents("codex"), [40, 41], "only the client it was written for")
		XCTAssertEqual(try harness.slot("codex").state, .normal)
		XCTAssertEqual(harness.quotaReloads, reloads + 1)
		await run(publisher, harness, seconds: 60)
		XCTAssertEqual(harness.quotaReloads, reloads + 1, "signalled once")

		// Another client can be updated meanwhile. Its receipt change must not
		// clear a mark whose draft the receipts still allow.
		harness.fail { Self.isWithdrawal($0) || Self.isRemoval($0) }
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 70, generation: 2), "codex": Reading(percent: 30)]), generation: 3)
		XCTAssertEqual(harness.percents("codex"), [30, 31])
		XCTAssertEqual(try harness.slot("claude").state, .expired)
		XCTAssertEqual(harness.percents("claude"), [])

		// Recovery refuses first, then only the new account appears.
		harness.recover()
		harness.clearOperations()
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 70, generation: 2)]), generation: 4)
		XCTAssertEqual(harness.operations.first, .writeReceipts(.withdrawal))
		XCTAssertEqual(harness.percents("claude"), [70, 71])
		XCTAssertEqual(try harness.slot("claude").state, .normal)
		let undelivered = await publisher.undeliveredQuotaClients
		XCTAssertEqual(undelivered, [])
	}

	func testEachClientsFailureRunsOnItsOwnClock() async throws {
		let harness = try harness()
		let publisher = try await failedWithdrawal(harness)
		await run(publisher, harness, seconds: 300)
		await publisher.withdrawQuota(["codex": .signedOut])
		XCTAssertEqual(try harness.slot("codex").state, .withdrawalFailing)
		// Another client's trouble and repeated publications restart nothing.
		_ = await publisher.publish(try snapshot(["claude": Reading(percent: 70, generation: 2)]), generation: 3)
		await run(publisher, harness, seconds: 300)
		XCTAssertEqual(try harness.slot("claude").state, .expired)
		XCTAssertEqual(try harness.slot("codex").state, .withdrawalFailing)
		XCTAssertEqual(try harness.slot("antigravity").state, .normal)
		XCTAssertEqual(harness.percents("codex"), [40, 41])
		XCTAssertEqual(harness.percents("antigravity"), [40])
		await run(publisher, harness, seconds: 300)
		XCTAssertEqual(try harness.slot("codex").state, .expired)
		XCTAssertEqual(harness.percents("codex"), [])
	}

	func testARestartCountsFromZeroButKeepsWhatWasDelivered() async throws {
		let harness = try harness()
		await run(try await failedWithdrawal(harness), harness, seconds: 570)
		// The next process still owes the withdrawal, even before it has read
		// anything, and even if the old account's figures come back first.
		let second = harness.publisher(now: at)
		_ = await second.publish(try snapshot(["claude": Reading(percent: 11)]), generation: 1)
		let owed = await second.undeliveredQuotaClients
		XCTAssertEqual(owed, ["claude"])
		await run(second, harness, seconds: 570)
		XCTAssertEqual(try harness.slot("claude").state, .withdrawalFailing, "19 minutes in all, but not in one process")
		XCTAssertEqual(harness.percents("claude"), [10, 11])
		await run(second, harness, seconds: 30)
		XCTAssertEqual(harness.percents("claude"), [])

		let third = harness.publisher(now: at)
		await run(third, harness, seconds: 60)
		XCTAssertEqual(try harness.slot("claude").state, .expired, "a restart takes no delivered mark back")
		XCTAssertEqual(harness.percents("claude"), [])
		harness.recover()
		await third.retryQuotaWithdrawals()
		XCTAssertEqual(try harness.receipts().clients["claude"]?.allowed, false)
		XCTAssertEqual(try harness.slot("claude").state, .normal)
		XCTAssertEqual(harness.percents("claude"), [], "clearing the mark does not bring the draft back")
	}

	/// With every channel gone the Widget cannot tell the App from a stopped
	/// one. That limit is recorded here, not hidden.
	func testWithEveryChannelGoneTheLastPublicationRemainsReadable() async throws {
		let harness = try harness()
		let publisher = try await failedWithdrawal(harness, slots: false)
		await run(publisher, harness, seconds: 900)
		XCTAssertEqual(try harness.slot("claude").state, .normal)
		XCTAssertEqual(harness.percents("claude"), [10, 11])
		// The slot alone comes back: the running time already counted holds.
		harness.fail { Self.isWithdrawal($0) || Self.isRemoval($0) }
		await publisher.retryQuotaWithdrawals()
		XCTAssertEqual(harness.percents("claude"), [])
		harness.recover()
		let reloads = harness.quotaReloads
		await publisher.retryQuotaWithdrawals()
		XCTAssertEqual(try harness.receipts().clients["claude"]?.allowed, false)
		// The first publication after the recovery reloads though nothing differs.
		let withdrawn = try snapshot(["claude": Reading(kind: "withdrawal", reason: "context_changed", generation: 2)])
		_ = await publisher.publish(withdrawn, generation: 3)
		XCTAssertGreaterThan(harness.quotaReloads, reloads)
	}

	func testFaultSlotsAreFixedAndOnlyExplicitMarksWithhold() throws {
		let empty = AppGroupQuotaFaults.empty
		XCTAssertEqual(empty.count, AppGroupQuotaFaults.fileBytes)
		let entry = AppGroupQuotaReceipts.Entry(publicationID: .max, withdrawalSequence: .max - 1, allowed: true)
		var bytes = empty
		let offset = try XCTUnwrap(AppGroupQuotaFaults.offset(of: "claude"))
		bytes.replaceSubrange(offset ..< offset + AppGroupQuotaFaults.slotBytes,
			with: AppGroupQuotaFaults.line("claude", .init(state: .expired, publicationID: .max, withdrawalSequence: .max)))
		XCTAssertEqual(bytes.count, empty.count)
		let faults = try XCTUnwrap(AppGroupQuotaFaults(bytes))
		XCTAssertTrue(faults.marks(.expired, "claude", entry))
		XCTAssertFalse(faults.marks(.expired, "claude", .init(publicationID: .max, allowed: true)))
		XCTAssertFalse(faults.marks(.expired, "claude", .init(publicationID: .max, withdrawalSequence: .max, allowed: true)))
		XCTAssertFalse(faults.marks(.expired, "claude", .init(publicationID: 7, allowed: true)), "bound to one publication")
		XCTAssertFalse(faults.marks(.expired, "codex", entry))
		bytes[offset + 13] = UInt8(ascii: "9")
		XCTAssertNil(try XCTUnwrap(AppGroupQuotaFaults(bytes)).slots["claude"])
		XCTAssertNil(AppGroupQuotaFaults(empty.dropLast()))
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
