import Foundation
import XCTest
@testable import AgentDeckShared

final class DesktopWireTests: XCTestCase {
	func testOpenCodeUsageAndSessionBatchScopes() async throws {
		let sessionClients = ["all", "codex", "claude", "antigravity"]
		let usageClients = sessionClients + ["opencode"]
		let periods = ["today", "7d", "30d"]
		XCTAssertEqual(DesktopUsageClientV1.clients, usageClients)
		XCTAssertEqual(WidgetClientComparison.clients, Array(usageClients.dropFirst()))
		XCTAssertEqual(DesktopSessionScopeSelectionV1.clients, sessionClients)
		XCTAssertEqual(WidgetSessionScopeBatchCollector.selections.map { "\($0.client)/\($0.period)" },
			sessionClients.flatMap { client in periods.map { "\(client)/\($0)" } })

		func snapshot(_ name: String) throws -> DesktopWireEnvelopeV1 {
			try decodeDesktopWireEnvelopeV1(desktopFixtureData(name + ".json"))
		}
		func scope(_ client: String, in envelope: DesktopWireEnvelopeV1) throws -> DesktopUsageScopeV1 {
			try XCTUnwrap(envelope.data.usage.presentation.scopes.first { $0.client == client })
		}
		func subtotals(_ client: String, in envelope: DesktopWireEnvelopeV1) -> [DesktopClientSubtotalV1] {
			envelope.data.usage.presentation.clientSubtotals.items.filter { $0.client == client }
		}
		let old = try snapshot("snapshot-complete")
		let zero = try snapshot("snapshot-opencode-zero")
		let missing = try snapshot("snapshot-opencode-missing")
		let mixed = try snapshot("snapshot-opencode-reconciliation-mixed")
		XCTAssertEqual(zero.data.usage.to, missing.data.usage.to)
		XCTAssertFalse(zero.partial)
		XCTAssertTrue(missing.partial)
		XCTAssertEqual(missing.warnings, ["source_coverage_partial"])

		let oldCodex = try scope("codex", in: old)
		XCTAssertNil(oldCodex.historyCoverage)
		XCTAssertNil(oldCodex.reconciliation)
		XCTAssertNil(oldCodex.periods.items.first?.usageProjects)
		let oldRow = try XCTUnwrap(oldCodex.periods.items.first?.models.first)
		XCTAssertNil(oldRow.openCodeIdentity)
		XCTAssertEqual(oldRow.id, [oldRow.client ?? "", oldRow.model].joined(separator: "\u{0}"))

		let zeroScope = try scope("opencode", in: zero)
		let missingScope = try scope("opencode", in: missing)
		XCTAssertEqual(zeroScope.historyCoverage?.state, "complete")
		XCTAssertEqual(missingScope.historyCoverage?.state, "unavailable")
		XCTAssertEqual(zeroScope.reconciliation?.unavailableCount, 0)
		XCTAssertEqual(zeroScope.reconciliation?.pendingCount, 0)
		XCTAssertNil(missingScope.reconciliation?.unavailableCount)
		XCTAssertNil(missingScope.reconciliation?.pendingCount)
		XCTAssertTrue(zeroScope.periods.available)
		XCTAssertEqual(zeroScope.periods.items.map(\.period), periods)
		XCTAssertEqual(zeroScope.periods.items.map(\.totals.tokens), [0, 0, 0])
		XCTAssertEqual(zeroScope.periods.items.map(\.totals.sessions), [0, 0, 0])
		XCTAssertEqual(subtotals("opencode", in: zero).map(\.period), periods)
		XCTAssertEqual(subtotals("opencode", in: zero).map(\.value.tokens), [0, 0, 0])
		XCTAssertFalse(missingScope.periods.available)
		XCTAssertTrue(missingScope.periods.items.isEmpty)
		XCTAssertTrue(subtotals("opencode", in: missing).isEmpty)
		for client in ["all", "codex"] {
			for envelope in [zero, missing] {
				let items = try scope(client, in: envelope).periods.items
				XCTAssertEqual(items.map(\.period), periods)
				XCTAssertEqual(items.map(\.totals.tokens), [28, 28, 28])
			}
		}
		XCTAssertEqual(subtotals("codex", in: missing), subtotals("codex", in: zero))
		XCTAssertEqual(subtotals("codex", in: missing).map(\.value.tokens), [28, 28, 28])

		for client in ["all", "opencode"] {
			let mixedScope = try scope(client, in: mixed)
			XCTAssertEqual(mixedScope.historyCoverage?.state, "complete")
			XCTAssertEqual(mixedScope.reconciliation?.state, "unavailable")
			XCTAssertEqual(mixedScope.reconciliation?.reason, "session_view_limit")
			XCTAssertEqual(mixedScope.reconciliation?.pendingCount, 1)
			XCTAssertEqual(mixedScope.reconciliation?.unavailableCount, 1)
		}
		let mixedAll = try scope("all", in: mixed)
		let actualPeriod = try XCTUnwrap(mixedAll.periods.items.first)
		let priced = try XCTUnwrap(mixed.data.pricing?.scope("all")?.period("today"))
		try assertOpenCodeModelIdentity(models: actualPeriod.models, priced: priced.models)
		let mixedOpenCode = try scope("opencode", in: mixed)
		XCTAssertEqual(mixedOpenCode.periods.items.first?.totals.sessions, 3)
		XCTAssertEqual(mixedOpenCode.periods.items.first?.usageProjects?.count, 1)
		XCTAssertEqual(mixedOpenCode.periods.items.first?.usageProjects?.labels, ["Project Alpha"])

		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["all"])
		let first = try XCTUnwrap(views.first)
		for (name, envelope, openCodeTokens) in [
			("old", old, nil), ("zero", zero, 0), ("missing", missing, nil), ("mixed", mixed, 230),
		] as [(String, DesktopWireEnvelopeV1, Int64?)] {
			let reader = ScriptedWidgetBatchReader([.success(views)])
			let collector = WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow)
			let result = await collector.collectWithViews(default: first.default)
			guard case let .accepted(batch) = result.outcome else {
				return XCTFail("Expected a complete legacy session batch with \(name) usage")
			}
			XCTAssertEqual(result.views, views)
			XCTAssertEqual(batch.items.count, 12)
			XCTAssertEqual(Set(batch.items.map(\.publicationID)), Set([try XCTUnwrap(first.generationID)]))
			XCTAssertEqual(Set(batch.items.map(\.generatedAt)), Set([fixture.asOf]))

			let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
			defer { try? FileManager.default.removeItem(at: directory) }
			let store = AppGroupSnapshotStore(directoryURL: directory)
			try store.write(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: batch))
			let saved = try store.read()
			XCTAssertEqual(saved.sessionScopeSummary, batch)
			XCTAssertEqual(saved.usage.presentation.clientSubtotals, envelope.data.usage.presentation.clientSubtotals)
			let usage = saved.usage
			let comparison = WidgetClientComparison(available: usage.available, presentation: usage.presentation,
				from: usage.from, to: usage.to, period: .today, includingOpenCode: true)
			XCTAssertEqual(comparison.rows.map(\.client), Array(usageClients.dropFirst()))
			let readout = try XCTUnwrap(comparison.rows.last)
			XCTAssertEqual(readout.usage?.tokens, openCodeTokens, name)
			if name == "old" {
				XCTAssertEqual(readout.readout, .unavailable(.missingClient))
				XCTAssertEqual(comparison.rows.first?.usage?.tokens, oldCodex.periods.items.first?.totals.tokens)
				XCTAssertNotNil(comparison.rows.first { $0.client == "claude" }?.usage)
			} else if name == "zero" {
				XCTAssertEqual(readout.usage?.hasNoActivity, true)
			} else if name == "missing" {
				XCTAssertEqual(comparison.rows.first?.usage?.tokens, 28)
			} else {
				let storedScope = try XCTUnwrap(usage.presentation.scopes.first { $0.client == "opencode" })
				XCTAssertEqual(storedScope.reconciliation, mixedOpenCode.reconciliation)
				XCTAssertEqual(storedScope.historyCoverage, mixedOpenCode.historyCoverage)
				XCTAssertEqual(storedScope.periods.items.first?.models, mixedOpenCode.periods.items.first?.models)
				XCTAssertTrue(storedScope.periods.items.allSatisfy { $0.usageProjects == nil })
				XCTAssertFalse(String(decoding: try Data(contentsOf: store.snapshotURL), as: UTF8.self).contains("Project Alpha"))
			}
		}

		var wrongGeneration = views
		wrongGeneration[5] = try editedView(views[5]) { $0["generation_id"] = "other-generation" }
		var wrongTime = views
		wrongTime[5] = try editedView(views[5]) { $0["generated_at"] = "2026-08-13T10:00:01Z" }
		for invalid in [Array(views.dropLast()), views + Array(views.prefix(3)), wrongGeneration, wrongTime] {
			let collector = WidgetSessionScopeBatchCollector(reader: ScriptedWidgetBatchReader([.success(invalid)]), now: widgetBatchNow)
			let result = await collector.collect(default: first.default)
			XCTAssertEqual(result, .rejected(reason: AppGroupSessionScopeSummaryReason.batchInconsistent))
		}
	}

	private func assertOpenCodeModelIdentity(models: [DesktopPresentationModelV1], priced: [DesktopPricingRowV1]) throws {
		let sameName = models.filter { $0.modelID == "model-x" }
		let sameNamePrices = priced.filter { $0.modelID == "model-x" }
		XCTAssertEqual(sameName.count, 2)
		XCTAssertEqual(sameNamePrices.count, 2)
		XCTAssertEqual(Set(sameName.compactMap(\.providerID)), ["provider-a", "provider-b"])
		let ids = Set(sameName.map(\.id))
		XCTAssertEqual(ids.count, 2)
		XCTAssertEqual(Set(sameNamePrices.compactMap { $0.openCodeIdentity?.id }), ids)
		XCTAssertEqual(sameName.reduce(0) { $0 + $1.value.tokens }, 230)

		let original = try XCTUnwrap(sameName.first)
		let raw = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? [String: Any])
		let changes: [[String: String?]] = [["provider_id": nil], ["model_id": nil], ["provider_id": "different"]]
		for change in changes {
			var fallback = raw
			for (key, value) in change {
				if let value { fallback[key] = value }
				else { fallback.removeValue(forKey: key) }
			}
			let row = try JSONDecoder().decode(DesktopPresentationModelV1.self, from: JSONSerialization.data(withJSONObject: fallback))
			XCTAssertNil(row.openCodeIdentity)
			XCTAssertEqual(row.model, original.model)
			XCTAssertEqual(row.id, "opencode\u{0}\(original.model)")
		}
		let price = try XCTUnwrap(sameNamePrices.first)
		var fallbackPrice = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(price)) as? [String: Any])
		fallbackPrice["model"] = "different"
		let priceRow = try JSONDecoder().decode(DesktopPricingRowV1.self, from: JSONSerialization.data(withJSONObject: fallbackPrice))
		XCTAssertNil(priceRow.openCodeIdentity)
		XCTAssertEqual(priceRow.key, price.key)

		let composed = DesktopOpenCodeModelIdentity(client: "opencode", provider: "a/b", model: "é%", legacyKey: "a%2Fb/%C3%A9%25")
		let decomposed = DesktopOpenCodeModelIdentity(client: "opencode", provider: "a/b", model: "e\u{301}%", legacyKey: "a%2Fb/e%CC%81%25")
		XCTAssertNotNil(composed)
		XCTAssertNotNil(decomposed)
		XCTAssertNotEqual(composed?.id, decomposed?.id)
	}

	func testServingSchemaCompatibilityMatrix() {
		// The same stored/current cells as TestServingCoreSchemaCompatibility.
		let predecessors: [Int: Set<Int>] = [
			32: [31], 33: [31, 32], 34: [31, 32, 33], 35: [31, 32, 33, 34],
			36: [31, 32, 33, 34, 35], 38: [37], 39: [37, 38], 41: [40],
		]
		for current in 0...46 {
			for stored in 0...46 {
				let expected = (stored == current && (1...45).contains(current))
					|| predecessors[current]?.contains(stored) == true
				XCTAssertEqual(DesktopServingGenerationV2.compatibleCoreSchema(stored: stored, current: current),
					expected, "stored \(stored), current \(current)")
			}
		}
	}

	func testServingSchemaRequiresValidatedHelperEnvelope() throws {
		typealias Object = [String: Any]
		let encoder = JSONEncoder()
		for schema in [40, 41, 42, 43, 44, 45] {
			let valid = try servingCoordinatorFixture(id: "full-\(schema)", full: true,
				generationChanges: ["core_schema": schema])
			let encoded = try encoder.encode(valid)
			XCTAssertEqual(try decodeDesktopServingSnapshotV2(encoded), valid)
			let body = try XCTUnwrap(JSONSerialization.jsonObject(with: encoded) as? Object)
			let header = try XCTUnwrap(body["header"] as? Object)
			var payload = try XCTUnwrap(body["payload"] as? Object)
			let generation = try XCTUnwrap(header["generation"] as? Object)
			let coverage = try XCTUnwrap(header["usage_coverage"] as? Object)
			let invalid: Object = [
				"format_version": 2, "wire_version": 1, "projection_version": 2,
				"publication_id": "", "active_generation": "", "freshness": "unknown",
				"window_end": header["window_start"] as? String ?? "",
				"usage_coverage": coverage.merging(["committed": 3]) { _, new in new },
				"session_coverage": coverage.merging(["state": "future"]) { _, new in new },
			]
			for (key, value) in invalid {
				var changed = body
				changed["header"] = header.merging([key: value]) { _, new in new }
				let bytes = try JSONSerialization.data(withJSONObject: changed)
				XCTAssertThrowsError(try decodeDesktopServingSnapshotV2(bytes), key)
			}
			for (key, value) in ["state_identity": "", "core_epoch": 0, "session_epoch": 0,
				"core_schema": 46, "session_schema": 3, "usage_revision": -1, "session_revision": -1] as Object {
				var changed = header
				changed["generation"] = generation.merging([key: value]) { _, new in new }
				let bytes = try JSONSerialization.data(withJSONObject: ["header": changed, "payload": payload])
				XCTAssertThrowsError(try decodeDesktopServingSnapshotV2(bytes), key)
			}
			payload["generated_at"] = "2026-08-13T09:00:00Z"
			let mismatched = try JSONSerialization.data(withJSONObject: ["header": header, "payload": payload])
			XCTAssertThrowsError(try decodeDesktopServingSnapshotV2(mismatched))
		}
		// Only the session schema differs: the coverage storage of both databases
		// must be the current one, whatever the core schema is.
		for schema in [31, 42, 43, 44, 45] {
			for session in [0, 1, 2, 3] {
				let build = { try servingCoordinatorFixture(id: "storage-\(session)", full: true,
					generationChanges: ["core_schema": schema, "session_schema": session]) }
				if session == DesktopServingGenerationV2.supportedSessionSchema {
					XCTAssertEqual(try build().header.generation.sessionSchema, session)
				} else {
					XCTAssertThrowsError(try build(), "core \(schema), session \(session)")
				}
			}
		}
		let exported = try desktopFixtureData("snapshot-legacy.json")
		let envelope = try decodeDesktopWireEnvelopeV1(exported)
		let widget = try encoder.encode(AppGroupDesktopSnapshotV1(envelope: envelope))
		_ = try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: widget)
		XCTAssertThrowsError(try decodeDesktopServingSnapshotV2(exported))
		XCTAssertThrowsError(try decodeDesktopServingSnapshotV2(widget))
	}

	func testAntigravitySubscriptionDecodesProducerWindowsAndLocalizesUnknownTokens() throws {
		typealias Object = [String: Any]
		let fixture = try desktopFixtureData("subscription-antigravity.json")
		let decoder = JSONDecoder()
		let producer = try decoder.decode(DesktopSubscriptionSnapshotV1.self, from: fixture)
		let client = try XCTUnwrap(producer.clients.first)
		XCTAssertEqual(producer.selectedClients, ["antigravity"])
		XCTAssertEqual(client.client, "antigravity")
		XCTAssertEqual(client.windows.map(\.usedPercent), [nil, 0])
		XCTAssertEqual(client.windows.map(\.remainingAmount), [120, nil])
		XCTAssertEqual(client.windows.map(\.source), [.antigravityStatusLine, .antigravityQuota])
		XCTAssertEqual(client.windows.map(\.observedAt), ["2026-08-13T09:58:00Z", "2026-08-13T10:00:00Z"])
		XCTAssertEqual(client.observedAt, "2026-08-13T10:00:00Z")
		XCTAssertEqual(client.windows[0].resetsAtReason, .notReported)
		XCTAssertEqual(client.windows.map(\.shared), [false, false])
		XCTAssertEqual(client.tightestWindowKey, client.windows.last?.key)

		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: fixture) as? Object)
		var clients = try XCTUnwrap(object["clients"] as? [Object])
		var windows = try XCTUnwrap(clients[0]["windows"] as? [Object])
		windows[0]["used_percent"] = -1
		windows[0]["source"] = "future-sensitive-source"
		windows[0]["resets_at_reason"] = "future-sensitive-reason"
		windows[1]["used_percent"] = 101
		clients[0]["windows"] = windows
		clients[0]["failure"] = "future-failure"
		object["clients"] = clients
		let decoded = try decoder.decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		XCTAssertEqual(decoded.clients[0].windows.map(\.usedPercent), [nil, nil])
		XCTAssertEqual(decoded.clients[0].windows[0].source, .unrecognized)
		XCTAssertEqual(decoded.clients[0].windows[0].resetsAtReason, .unrecognized)
		XCTAssertEqual(decoded.clients[0].failure, .unrecognized)
		XCTAssertEqual(decoded.clients[0].windows[0].remainingAmount, 120)
	}
	func testOptionalRequestPricingReplaysIdenticalWidgetProjection() throws {
		let base = try desktopFixtureData("snapshot-complete.json")
		let legacy = try decodeDesktopWireEnvelopeV1(base)
		var envelope = try XCTUnwrap(JSONSerialization.jsonObject(with: base) as? [String: Any])
		var data = try XCTUnwrap(envelope["data"] as? [String: Any])
		data["pricing"] = try JSONSerialization.jsonObject(with: desktopFixtureData("pricing-display.json"))
		envelope["data"] = data
		let updated = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: envelope))
		XCTAssertNil(legacy.data.pricing)
		XCTAssertEqual(updated.data.wireVersion, 1)
		let all = try XCTUnwrap(updated.data.pricing?.scope("all"))
		let legacyRows = all.periods.flatMap(\.models)
		XCTAssertFalse(legacyRows.isEmpty)
		XCTAssertTrue(legacyRows.allSatisfy { $0.mappings == nil && $0.unmappedUnpricedCalls == nil && $0.unmappedReasons == nil })
		XCTAssertEqual(all.period("today")?.pricing.apiEquivalent.amount, "3.512016")
		XCTAssertEqual(all.period("7d")?.pricing.apiEquivalent.knownAmount, "1.656")
		XCTAssertEqual(all.period("7d")?.pricing.reference?.lower, "1.856")
		XCTAssertEqual(all.period("7d")?.pricing.reasons.filter { $0 == "activity_coverage_unavailable" }.count, 1)
		let claude = try XCTUnwrap(updated.data.pricing?.scope("claude"))
		XCTAssertEqual(claude.period("today")?.pricing.apiEquivalent.amount, "0")
		XCTAssertNil(claude.period("today")?.pricing.providerEstimate)
		XCTAssertEqual(claude.period("7d")?.pricing.reference?.amount, "0.84")
		XCTAssertEqual(claude.period("30d")?.pricing.apiEquivalent.status, "unavailable")

		let widgetBefore = AppGroupDesktopSnapshotV1(envelope: legacy)
		let widgetAfter = AppGroupDesktopSnapshotV1(envelope: updated)
		// This equality includes every period, subtotal, attribution row,
		// daily/weekly trend, average, and peak handed to WidgetKit.
		XCTAssertEqual(widgetAfter, widgetBefore)
		XCTAssertEqual(try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: JSONEncoder().encode(widgetAfter)), widgetBefore)
		XCTAssertEqual(try decodeDesktopWireEnvelopeV1(JSONEncoder().encode(updated)).data.pricing, updated.data.pricing)
	}

	func testSubscriptionGoFixtureAndNullableWireContract() throws {
		let url = desktopFixtureURL("../../../internal/desktop/testdata/subscription-identity-v1.json").standardizedFileURL
		let bytes = try Data(contentsOf: url)
		let decoder = JSONDecoder()
		let original = try decoder.decode(DesktopSubscriptionSnapshotV1.self, from: bytes)
		XCTAssertEqual(original.projection.value?.coreEpoch, 11)
		let codex = original.clients[0]
		XCTAssertEqual(codex.plan, "prolite")
		XCTAssertEqual(codex.displayPlanShortName, "Pro 100")
		XCTAssertEqual(codex.identity.value?.quotaAssociation, .value(.confirmed))
		XCTAssertEqual(codex.identity.value?.currentUntil, .value("2026-11-18T12:10:00Z"))
		XCTAssertEqual(original.clients[1].planDisplay, .null)
		XCTAssertEqual(original.clients[1].identity.value?.state, .identified)
		XCTAssertEqual(try decoder.decode(DesktopSubscriptionSnapshotV1.self, from: JSONEncoder().encode(original)), original)

		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? [String: Any])
		var clients = try XCTUnwrap(object["clients"] as? [[String: Any]])
		var identity = try XCTUnwrap(clients[1]["identity"] as? [String: Any])
		identity["freshness"] = "last_read"
		identity["quota_association"] = "future_association"
		identity["state"] = "future_identity"
		identity["current_until"] = NSNull()
		identity.removeValue(forKey: "organization_name")
		clients[0]["identity"] = identity
		clients[0]["plan_display"] = NSNull()
		clients[1]["failure_detail"] = "future_detail"
		clients[1]["quota_context"] = ["invalidated_at": "2026-11-18T12:01:00Z", "reason": "context_changed"]
		func read() throws -> DesktopSubscriptionSnapshotV1 {
			object["clients"] = clients
			return try decoder.decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		}
		let changed = try read()
		XCTAssertNil(changed.clients[0].displayPlanShortName)
		let decoded = try XCTUnwrap(changed.clients[0].identity.value)
		XCTAssertEqual(decoded.state, .unrecognized)
		XCTAssertEqual(decoded.freshness, .lastRead)
		XCTAssertEqual(decoded.currentUntil, .null)
		XCTAssertEqual(decoded.emailMasked.value, "a***e@example.test")
		XCTAssertEqual(decoded.organizationName, .absent)
		XCTAssertEqual(decoded.quotaAssociation, .value(.unrecognized))
		XCTAssertEqual(changed.clients[1].failureDetail, .value(.unrecognized))
		XCTAssertEqual(changed.clients[1].quotaContext.value?.reason, .contextChanged)
		clients[0].removeValue(forKey: "plan_display")
		object.removeValue(forKey: "projection")
		let legacy = try read()
		XCTAssertEqual(legacy.clients[0].displayPlanShortName, "prolite")
		XCTAssertEqual(legacy.projection, .absent)
		XCTAssertEqual(try decoder.decode(DesktopSubscriptionSnapshotV1.self, from: JSONEncoder().encode(legacy)), legacy)
	}

	func testCodexIdentityUnknownAssociation() throws {
		let url = desktopFixtureURL("../../../internal/desktop/testdata/subscription-identity-v1.json").standardizedFileURL
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
		var clients = try XCTUnwrap(object["clients"] as? [[String: Any]])
		var identity = try XCTUnwrap(clients[0]["identity"] as? [String: Any])
		identity["quota_association"] = "future_association"
		clients[0]["identity"] = identity
		object["clients"] = clients
		let data = try JSONSerialization.data(withJSONObject: object)
		let changed = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: data)
		XCTAssertEqual(changed.clients[0].identity.value?.quotaAssociation, .value(.unrecognized))
	}

	// MARK: session_scope_view

	/// The producer's canonical fixtures carry the view: a confirmed Work
	/// default with an available same-selection answer, and an unreadable state
	/// whose default is unconfirmed and names no selection.
	func testCanonicalFixturesCarryTheSessionScopeView() throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let view = try XCTUnwrap(complete.data.sessionScopeView.view)
		XCTAssertTrue(view.available)
		XCTAssertEqual(view.default, DesktopSessionScopeDefaultV1(confirmed: true, value: .work, revision: 0, reason: nil))
		XCTAssertEqual(view.selection, DesktopSessionScopeSelectionV1(scope: .work, client: "all", period: "today"))
		let counts = try XCTUnwrap(view.counts)
		XCTAssertEqual(counts.sessions, view.recent.count)
		XCTAssertEqual(view.originCoverage?.unknownCount, counts.sessions, "with no classification evidence every session is unknown and in Work")
		XCTAssertTrue(view.recent.allSatisfy { $0.origin.effective == "unknown" && $0.origin.reasonCode == "origin_metadata_missing" })
		XCTAssertTrue(view.workSignals.activity.items.allSatisfy { $0.period == "today" && $0.client == "all" })
		// The legacy section keeps its own meaning beside the view.
		XCTAssertGreaterThanOrEqual(complete.data.sessions.total, counts.sessions)

		for name in ["snapshot-partial.json", "snapshot-schema-ahead.json"] {
			let unreadable = try XCTUnwrap(decodeDesktopWireEnvelopeV1(desktopFixtureData(name)).data.sessionScopeView.view, name)
			XCTAssertFalse(unreadable.available)
			XCTAssertFalse(unreadable.default.confirmed)
			XCTAssertNil(unreadable.default.value, "an unconfirmed default never names Work")
			XCTAssertNil(unreadable.selection)
			XCTAssertNil(unreadable.counts)
			XCTAssertEqual(unreadable.reason, "default_unconfirmed")
		}
		let legacy = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-legacy.json"))
		XCTAssertEqual(legacy.data.sessionScopeView, .absent)
		XCTAssertEqual(view.projects.reduce(view.projectsMore?.sessions ?? -1) { $0 + $1.sessions }, counts.sessions)
		XCTAssertEqual(view.projects.count, counts.projects)
	}

	/// Titles and the project list are optional: a producer without them still
	/// decodes, and Widget storage keeps neither title nor project.
	func testSessionTitlesAndProjectsAreOptionalAndStayOutOfWidgetStorage() async throws {
		let base = try XCTUnwrap(decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")).data.sessionScopeView.view)
		let older = try editedView(base) {
			$0["projects"] = nil
			$0["projects_more"] = nil
		}
		XCTAssertEqual(older.projects, [])
		XCTAssertNil(older.projectsMore)
		XCTAssertTrue(older.recent.allSatisfy { $0.title == nil })

		let views = try XCTUnwrap(WidgetBatchFixture.load().batches["all"]).map { view in
			try editedView(view) { object in
				object["recent"] = (object["recent"] as? [[String: Any]])?.map { $0.merging(["title": "private title"]) { $1 } }
				object["projects"] = (object["projects"] as? [[String: Any]])?.map { $0.merging(["label": "private project"]) { $1 } }
			}
		}
		XCTAssertEqual(views.first?.recent.first?.title, "private title")
		let collected = await WidgetSessionScopeBatchCollector(reader: ScriptedWidgetBatchReader([.success(views)]), now: widgetBatchNow).collectWithViews(default: views[0].default)
		guard case let .accepted(set) = collected.outcome else { return XCTFail("\(collected.outcome)") }
		let stored = String(decoding: try JSONEncoder().encode(set), as: UTF8.self)
		XCTAssertFalse(stored.contains("private"), stored)
	}

	/// A view this consumer cannot trust degrades only the session area: the
	/// rest of the snapshot still decodes, and nothing defaults to Work.
	func testUntrustedSessionScopeViewsDegradeOnlyTheirOwnField() throws {
		let base = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")) as? [String: Any])
		func decoded(_ mutate: (inout [String: Any]) -> Void) throws -> DesktopSnapshotV1 {
			var fixture = base
			var data = try XCTUnwrap(fixture["data"] as? [String: Any])
			var view = try XCTUnwrap(data["session_scope_view"] as? [String: Any])
			mutate(&view)
			data["session_scope_view"] = view
			fixture["data"] = data
			return try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: fixture)).data
		}
		let invalid: [(String, (inout [String: Any]) -> Void)] = [
			("unknown scope", { $0["selection"] = ["scope": "maintenance", "client": "all", "period": "today"] }),
			("unknown client", { $0["selection"] = ["scope": "work", "client": "gemini", "period": "today"] }),
			("missing counts", { $0["counts"] = NSNull() }),
			("missing publication", { $0["publication_id"] = NSNull() }),
			("bad time", { $0["generated_at"] = "yesterday" }),
			("unknown count above sessions", { $0["origin_coverage"] = ["complete": true, "unknown_count": 999, "reasons": [String]()] }),
			("zero duration claimed for unmeasured sessions", { view in
				var counts = view["counts"] as? [String: Any] ?? [:]
				counts["known_duration_ms"] = NSNull()
				view["counts"] = counts
			}),
			("foreign signal item", { view in
				var signals = view["work_signals"] as? [String: Any] ?? [:]
				var activity = signals["activity"] as? [String: Any] ?? [:]
				var items = activity["items"] as? [[String: Any]] ?? []
				if var first = items.first { first["period"] = "30d"; items[0] = first }
				activity["items"] = items
				signals["activity"] = activity
				view["work_signals"] = signals
			}),
		]
		for (name, mutate) in invalid {
			let snapshot = try decoded(mutate)
			XCTAssertEqual(snapshot.sessionScopeView, .invalid, name)
			XCTAssertTrue(snapshot.usage.available, "\(name) must not fail the snapshot")
		}
		// A confirmed default whose value is not a known scope is unconfirmed.
		let unknownDefault = try decoded { $0["default"] = ["confirmed": true, "value": "maintenance", "revision": 4, "reason": NSNull()] }
		let defaults = try XCTUnwrap(unknownDefault.sessionScopeView.view?.default)
		XCTAssertFalse(defaults.confirmed)
		XCTAssertNil(defaults.value)
		// An explicit null is the same as an absent view: legacy.
		var fixture = base
		var data = try XCTUnwrap(fixture["data"] as? [String: Any])
		data["session_scope_view"] = NSNull()
		fixture["data"] = data
		XCTAssertEqual(try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: fixture)).data.sessionScopeView, .absent)
	}

	func testSessionScopeViewSurvivesEncodingAndTheExplicitEnvelopeIsChecked() throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let reencoded = try JSONDecoder().decode(DesktopWireEnvelopeV1.self, from: JSONEncoder().encode(complete))
		XCTAssertEqual(reencoded.data.sessionScopeView, complete.data.sessionScopeView)

		let view = try XCTUnwrap(complete.data.sessionScopeView.view)
		let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(view))
		let envelope: [String: Any] = ["schema_version": 1, "command": "desktop.session-scope", "generated_at": "2026-08-13T10:00:00Z",
			"data": payload, "warnings": [String](), "partial": false]
		XCTAssertEqual(try decodeDesktopSessionScopeEnvelopeV1(JSONSerialization.data(withJSONObject: envelope)), view)
		var wrongCommand = envelope
		wrongCommand["command"] = "desktop.snapshot"
		XCTAssertThrowsError(try decodeDesktopSessionScopeEnvelopeV1(JSONSerialization.data(withJSONObject: wrongCommand)))
	}

	/// The explicit-selection read names exactly its selection and refuses an
	/// answer for any other one.
	func testExplicitSelectionReadPassesTheSelectionAndRejectsAnotherAnswer() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let view = try XCTUnwrap(complete.data.sessionScopeView.view)
		let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(view))
		let stdout = try JSONSerialization.data(withJSONObject: ["schema_version": 1, "command": "desktop.session-scope",
			"generated_at": "2026-08-13T10:00:00Z", "data": payload, "warnings": [String](), "partial": false] as [String: Any])
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let bundle = try makeEmbeddedHelperBundle(in: directory)
		let process = RecordingHelperProcess(behavior: .output(HelperProcessOutput(exitStatus: 0, stdout: stdout, stderr: Data())))
		let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": directory.path], timeout: .seconds(5))

		let answered = try await runner.sessionScopeView(DesktopSessionScopeSelectionV1(scope: .work, client: "all", period: "today"), recentLimit: 7)
		XCTAssertEqual(answered, view)
		let invocations = await process.recordedInvocations()
		let arguments = try XCTUnwrap(invocations.first?.arguments)
		XCTAssertEqual(Array(arguments.suffix(12)), ["--format", "json", "desktop", "session-scope", "--scope", "work",
			"--client", "all", "--period", "today", "--recent-limit", "7"])
		XCTAssertFalse(arguments.contains("scan"), "an explicit read never scans")
		do {
			_ = try await runner.sessionScopeView(DesktopSessionScopeSelectionV1(scope: .auxiliary, client: "all", period: "today"), recentLimit: 7)
			XCTFail("an answer for another selection must be rejected")
		} catch let error as HelperExecutionError {
			XCTAssertEqual(error, .malformedOutput)
		}
	}

	/// The Widget batch is one helper process: `session-scope --batch` for the
	/// scope, answered as twelve views; anything else is malformed.
	func testBatchReadStartsOneHelperAndDecodesItsTwelveViews() async throws {
		let views = try WidgetBatchFixture.load().batches["auxiliary"] ?? []
		XCTAssertEqual(views.count, 12)
		let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(views))
		func stdout(command: String) throws -> Data {
			try JSONSerialization.data(withJSONObject: ["schema_version": 1, "command": command,
				"generated_at": "2026-08-13T10:00:00Z", "data": ["views": payload], "warnings": [String](), "partial": false] as [String: Any])
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let bundle = try makeEmbeddedHelperBundle(in: directory)
		let process = RecordingHelperProcess(behavior: .output(HelperProcessOutput(
			exitStatus: 0, stdout: try stdout(command: "desktop.session-scope-batch"), stderr: Data()
		)))
		let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": directory.path], timeout: .seconds(5))

		let answered = try await runner.widgetSessionScopeBatch(scope: .auxiliary, asOf: "2026-08-13T10:00:00Z")
		XCTAssertEqual(answered, views)
		let invocations = await process.recordedInvocations()
		XCTAssertEqual(invocations.count, 1)
		let arguments = try XCTUnwrap(invocations.first?.arguments)
		XCTAssertEqual(Array(arguments.suffix(11)), ["--format", "json", "desktop", "session-scope", "--scope", "auxiliary", "--batch",
			"--recent-limit", String(EmbeddedHelperRunner.defaultRecentLimit), "--as-of", "2026-08-13T10:00:00Z"])
		XCTAssertFalse(arguments.contains("scan"), "a batch read never scans")

		let single = RecordingHelperProcess(behavior: .output(HelperProcessOutput(
			exitStatus: 0, stdout: try stdout(command: "desktop.session-scope"), stderr: Data()
		)))
		let mismatched = EmbeddedHelperRunner(appBundleURL: bundle, process: single, environment: ["HOME": directory.path], timeout: .seconds(5))
		do {
			_ = try await mismatched.widgetSessionScopeBatch(scope: .auxiliary, asOf: "2026-08-13T10:00:00Z")
			XCTFail("a single-selection envelope must not be taken for a batch")
		} catch let error as HelperExecutionError {
			XCTAssertEqual(error, .malformedOutput)
		}
	}

    func testLaunchServicesStatusesSurviveFullSnapshotDecoding() throws {
        for state in ["consistent", "not_applicable", "conflict", "stale", "unknown"] {
            let warning = !["consistent", "not_applicable"].contains(state)
            var fixture = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")) as? [String: Any])
            var data = try XCTUnwrap(fixture["data"] as? [String: Any])
            data["health"] = ["available": true, "status": warning ? "degraded" : "healthy", "healthy": !warning, "problems": warning ? 1 : 0, "warnings": warning ? 1 : 0, "errors": 0, "checks": [["name": "launchservices", "status": warning ? "warning" : "ok", "code": "launchservices_\(state)", "resource": "launchservices_registration", "reason": "launchservices_\(state)"]]]
            fixture["data"] = data
            let envelope = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: fixture))
            let health = envelope.data.health
            XCTAssertTrue(health.available)
            XCTAssertEqual(health.warnings, warning ? 1 : 0)
            XCTAssertEqual(health.checks.first?.status, warning ? "warning" : "ok")
            XCTAssertNil(health.checks.first?.actionKind)
            XCTAssertNil(health.checks.first?.recoveryCommand)
            XCTAssertNil(health.checks.first?.diagnosticCommand)
        }
    }
    func testSchemaAheadFixtureDecodesVersionsAndHookRefusals() throws {
        let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-schema-ahead.json"))
        XCTAssertEqual(envelope.data.wireVersion, 1)
        XCTAssertTrue(envelope.partial)
        XCTAssertFalse(envelope.data.provider.available)
        XCTAssertFalse(envelope.data.usage.available)
        XCTAssertFalse(envelope.data.sessions.available)
        XCTAssertTrue(envelope.data.health.available)
        XCTAssertTrue(envelope.warnings.contains("sessions_unavailable"))
        let schema = try XCTUnwrap(envelope.data.health.checks.first { $0.code == "schema_ahead" })
        XCTAssertEqual(schema.count, 99)
        XCTAssertEqual(schema.supportedCount, 45)
        XCTAssertNil(schema.recoveryCommand)
        let hook = try XCTUnwrap(envelope.data.health.checks.first { $0.code == "hook_deliveries_dropped" })
        XCTAssertEqual(hook.count, 2)
        XCTAssertNil(hook.supportedCount)
        XCTAssertNil(hook.recoveryCommand)
        let legacy = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-legacy.json"))
        XCTAssertTrue(legacy.data.health.checks.isEmpty)
        let oldCheck = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: Data(#"{"name":"database","status":"ok","count":23}"#.utf8))
        XCTAssertNil(oldCheck.supportedCount)
        XCTAssertNil(oldCheck.resource)
        XCTAssertNil(oldCheck.reason)
        XCTAssertNil(oldCheck.actionKind)
        XCTAssertNil(oldCheck.diagnosticCommand)
        XCTAssertNil(oldCheck.manualPrerequisite)
        XCTAssertTrue(legacy.data.health.checks.allSatisfy { $0.supportedCount == nil })
    }

    func testCanonicalCompleteAndPartialFixturesDecode() throws {
        let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
        let partial = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-partial.json"))

        XCTAssertFalse(complete.partial)
        XCTAssertTrue(complete.warnings.isEmpty)
        XCTAssertTrue(complete.data.provider.available)
        XCTAssertTrue(complete.data.sessions.available)
		let legacyLock = try XCTUnwrap(complete.data.health.checks.first { $0.reason == "lock_legacy" })
		XCTAssertEqual(legacyLock.name, "state_lock")
		XCTAssertEqual(legacyLock.status, "warning")
		XCTAssertEqual(legacyLock.resource, "state")
		XCTAssertEqual(legacyLock.actionKind, .manualPrerequisite)
		XCTAssertEqual(legacyLock.manualPrerequisite, "prereq_legacy_lock_removal")
		XCTAssertNil(legacyLock.recoveryCommand)
		XCTAssertEqual(complete.data.provider.candidates.count, 1)
		// One option per client per route. The fixture seeds a current route for
		// both clients, so the built-in candidate offers codex and claude, each
		// direct and through a wrapper. A bare count hid which of those changed
		// when the fixture was regenerated, so the identities are asserted.
		XCTAssertEqual(
			complete.data.provider.candidates[0].options.map { "\($0.client)/\($0.viaWrapper ? "via" : "direct")" },
			["codex/direct", "codex/via", "claude/direct", "claude/via"]
		)
		XCTAssertTrue(complete.data.usage.presentation.available)
		XCTAssertEqual(complete.data.usage.presentation.scopes.first?.client, "all")

        XCTAssertTrue(partial.partial)
        XCTAssertFalse(partial.warnings.isEmpty)
        XCTAssertFalse(partial.data.provider.available)
        XCTAssertTrue(partial.data.health.available)
		XCTAssertTrue(partial.data.provider.candidates.isEmpty)
		XCTAssertFalse(partial.data.usage.presentation.available)
    }

    func testPeriodScopedAttributionAndSessionsDecodeForEveryPeriod() throws {
        let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
        let scope = try XCTUnwrap(complete.data.usage.presentation.scopes.first)

        // quality and pricing are the Client x Period product. A decoder that
        // still read them as current-period only would render one period's
        // figures under every filter position, which is the half-governed
        // filter this change exists to remove.
        XCTAssertEqual(Set(scope.quality.items.map(\.period)), ["today", "7d", "30d"])
        XCTAssertEqual(scope.quality.items.first?.period, "today")
        XCTAssertEqual(scope.pricing.items.map(\.period), ["today", "7d", "30d"])
        XCTAssertEqual(Set(scope.quality.items.map(\.id)).count, scope.quality.items.count)

        let periods = complete.data.sessions.periods
        XCTAssertTrue(periods.available)
        XCTAssertEqual(periods.items.count, 12)
        XCTAssertEqual(Set(periods.items.map(\.client)), ["all", "codex", "claude", "antigravity"])
		let todayAll = try XCTUnwrap(periods.items.first { $0.period == "today" && $0.client == "all" })
		XCTAssertGreaterThanOrEqual(todayAll.sessions, 0)
		XCTAssertGreaterThanOrEqual(todayAll.medianDurationSeconds, 0)

		let workSignals = complete.data.sessions.workSignals
		XCTAssertTrue(workSignals.activity.available)
		XCTAssertTrue(workSignals.workflow.available)
		XCTAssertTrue(workSignals.tooling.available)
		let signalKeys = [
			"today/all", "today/codex", "today/claude",
			"7d/all", "7d/codex", "7d/claude",
			"30d/all", "30d/codex", "30d/claude",
		]
		// This snapshot's Antigravity scope has no native records. The joint
		// serving batch fixture exercises nonempty Antigravity Work Signals.
		XCTAssertEqual(workSignals.activity.items.map { $0.period + "/" + $0.client }, signalKeys)
		XCTAssertEqual(workSignals.workflow.items.map { $0.period + "/" + $0.client }, signalKeys)
		XCTAssertEqual(workSignals.tooling.items.map { $0.period + "/" + $0.client }, signalKeys)
		XCTAssertTrue(workSignals.activity.items.allSatisfy { $0.kinds.count == 4 })
		XCTAssertTrue(workSignals.tooling.items.allSatisfy { $0.groups == $0.rows.count && $0.rows.count <= 5 })

		let todayCodexWorkflow = try XCTUnwrap(workSignals.workflow.items.first {
			$0.period == "today" && $0.client == "codex"
		})
		XCTAssertEqual(todayCodexWorkflow.firstEditSeconds, 0)
		XCTAssertEqual(todayCodexWorkflow.filesTouched, 1)
		XCTAssertEqual(todayCodexWorkflow.retries, 0)
		XCTAssertEqual(todayCodexWorkflow.editsPerSession, 1.0)
		XCTAssertEqual(todayCodexWorkflow.topFile, "main.go")
		XCTAssertEqual(todayCodexWorkflow.topFileEdits, 1)

		let todayClaudeTooling = try XCTUnwrap(workSignals.tooling.items.first {
			$0.period == "today" && $0.client == "claude"
		})
		XCTAssertEqual(todayClaudeTooling.topMCPServer, "codegraph")
		XCTAssertEqual(todayClaudeTooling.topMCPCalls, 1)
    }

	func testLegacyFixtureDefaultsMissingAdditiveFields() throws {
		let legacy = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-legacy.json"))
		XCTAssertTrue(legacy.data.provider.candidates.isEmpty)
			XCTAssertEqual(legacy.data.usage.presentation, .unavailable)
		// A payload that predates the additive session periods decodes as an
		// unavailable family, not as an error: the change raises no wire version.
			XCTAssertEqual(legacy.data.sessions.periods, .unavailable)
			XCTAssertEqual(legacy.data.sessions.workSignals, .unavailable)
			XCTAssertTrue(legacy.data.sessions.available)
	}

	func testMissingAdditiveHourlyRhythmHoverAndSessionProjectFamiliesDefaultWithoutRaisingTheWireVersion() throws {
		let complete = try desktopFixtureData("snapshot-complete.json")
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: complete) as? [String: Any])
		var data = try XCTUnwrap(object["data"] as? [String: Any])
		var usage = try XCTUnwrap(data["usage"] as? [String: Any])
		var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
		var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
		for index in scopes.indices {
			scopes[index].removeValue(forKey: "hourly")
			var rhythm = try XCTUnwrap(scopes[index]["rhythm"] as? [String: Any])
			let intensities = try XCTUnwrap(rhythm.removeValue(forKey: "intensities") as? [Int])
			rhythm.removeValue(forKey: "tokens")
			rhythm.removeValue(forKey: "provider_costs")
			rhythm.removeValue(forKey: "cost_incomplete")
			rhythm["cells"] = intensities.enumerated().map { index, intensity in
				["weekday": index / 24, "hour": index % 24, "intensity": intensity]
			}
			scopes[index]["rhythm"] = rhythm
		}
		presentation["scopes"] = scopes
		usage["presentation"] = presentation
		data["usage"] = usage
		var sessions = try XCTUnwrap(data["sessions"] as? [String: Any])
		var periods = try XCTUnwrap(sessions["periods"] as? [String: Any])
		var periodItems = try XCTUnwrap(periods["items"] as? [[String: Any]])
		for index in periodItems.indices {
			periodItems[index].removeValue(forKey: "projects")
		}
		periods["items"] = periodItems
		sessions["periods"] = periods
		data["sessions"] = sessions
		object["data"] = data

		let decoded = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: object))
		XCTAssertTrue(decoded.data.usage.presentation.scopes.allSatisfy { $0.hourly == nil })
		XCTAssertTrue(decoded.data.usage.presentation.scopes.flatMap(\.rhythm.cells).allSatisfy {
			$0.tokens == nil && $0.providerCost == nil && $0.costIncomplete == nil
		})
		XCTAssertTrue(decoded.data.sessions.periods.items.allSatisfy { $0.projects.isEmpty })
	}

	func testPresentMalformedAdditiveFieldsAreRejected() throws {
		let complete = try desktopFixtureData("snapshot-complete.json")
			for mutation in ["candidates", "options", "presentation", "hourly", "rhythm-cost", "work-signals"] {
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: complete) as? [String: Any])
			var data = try XCTUnwrap(object["data"] as? [String: Any])
			switch mutation {
			case "candidates":
				var provider = try XCTUnwrap(data["provider"] as? [String: Any])
				provider["candidates"] = "not-an-array"
				data["provider"] = provider
			case "options":
				var provider = try XCTUnwrap(data["provider"] as? [String: Any])
				var candidates = try XCTUnwrap(provider["candidates"] as? [[String: Any]])
				candidates[0]["options"] = "not-an-array"
				provider["candidates"] = candidates
				data["provider"] = provider
			case "presentation":
				var usage = try XCTUnwrap(data["usage"] as? [String: Any])
				usage["presentation"] = "not-an-object"
				data["usage"] = usage
			case "hourly":
				var usage = try XCTUnwrap(data["usage"] as? [String: Any])
				var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
				var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
				scopes[0]["hourly"] = "not-an-object"
				presentation["scopes"] = scopes
				usage["presentation"] = presentation
				data["usage"] = usage
				case "rhythm-cost":
					var usage = try XCTUnwrap(data["usage"] as? [String: Any])
				var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
				var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
				var rhythm = try XCTUnwrap(scopes[0]["rhythm"] as? [String: Any])
				rhythm["provider_costs"] = ["not": "an-array"]
				scopes[0]["rhythm"] = rhythm
				presentation["scopes"] = scopes
					usage["presentation"] = presentation
					data["usage"] = usage
				default:
					var sessions = try XCTUnwrap(data["sessions"] as? [String: Any])
					sessions["work_signals"] = "not-an-object"
					data["sessions"] = sessions
				}
			object["data"] = data
			let malformed = try JSONSerialization.data(withJSONObject: object)
			XCTAssertThrowsError(try decodeDesktopWireEnvelopeV1(malformed), mutation)
		}
	}

	func testHourlyFamilyRejectsNullPartialOutOfRangeDuplicateDescendingAndPostBoundaryShapes() throws {
		let complete = try desktopFixtureData("snapshot-complete.json")
		for mutation in ["null", "missing-boundary", "partial", "out-of-range", "duplicate", "descending", "post-boundary", "unavailable-with-items"] {
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: complete) as? [String: Any])
			var data = try XCTUnwrap(object["data"] as? [String: Any])
			var usage = try XCTUnwrap(data["usage"] as? [String: Any])
			var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
			var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
			if mutation == "null" {
				scopes[0]["hourly"] = NSNull()
			} else {
				var hourly = try XCTUnwrap(scopes[0]["hourly"] as? [String: Any])
				var items = try XCTUnwrap(hourly["items"] as? [[String: Any]])
				switch mutation {
				case "missing-boundary": hourly.removeValue(forKey: "through_hour")
				case "partial": items.removeLast()
				case "out-of-range": items[0]["hour"] = 24
				case "duplicate": items[1]["hour"] = 0
				case "descending": items.swapAt(1, 2)
				case "post-boundary": hourly["through_hour"] = 9
				default: hourly["available"] = false
				}
				hourly["items"] = items
				scopes[0]["hourly"] = hourly
			}
			presentation["scopes"] = scopes
			usage["presentation"] = presentation
			data["usage"] = usage
			object["data"] = data
			XCTAssertThrowsError(
				try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: object)),
				mutation
			)
		}
	}

	// The canonical fixtures are producer output. These assertions pin the fixed
	// collection bounds the contract states, so a payload the producer cannot
	// emit cannot satisfy this decoder gate.
	func testCompleteFixtureCarriesTheContractCollectionBounds() throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let presentation = complete.data.usage.presentation
		XCTAssertTrue(presentation.available)
		XCTAssertEqual(presentation.scopes.map(\.client), ["all", "codex", "claude", "antigravity"])
		XCTAssertTrue(presentation.clientSubtotals.available)
		XCTAssertEqual(presentation.clientSubtotals.items.count, 9)
		for scope in presentation.scopes where scope.periods.available {
			XCTAssertEqual(scope.periods.items.map(\.period), ["today", "7d", "30d"], scope.client)
			XCTAssertEqual(scope.daily.items.count, 90, scope.client)
			let hourly = try XCTUnwrap(scope.hourly, scope.client)
			XCTAssertTrue(hourly.available, scope.client)
			XCTAssertEqual(hourly.throughHour, 10, scope.client)
			XCTAssertEqual(hourly.items.map(\.hour), Array(0 ... 10), scope.client)
			XCTAssertEqual(scope.rhythm.cells.count, 168, scope.client)
			XCTAssertEqual(scope.rhythm.intensities.count, 168, scope.client)
			XCTAssertEqual(scope.rhythm.tokens.count, 168, scope.client)
			XCTAssertEqual(scope.rhythm.providerCosts.count, 168, scope.client)
			XCTAssertEqual(scope.rhythm.costIncomplete.count, 168, scope.client)
			XCTAssertEqual(scope.pricing.items.map(\.period), ["today", "7d", "30d"], scope.client)
			XCTAssertEqual(Set(scope.quality.items.map(\.period)), ["today", "7d", "30d"], scope.client)
			// Copying today's figures into the wider periods must be visible.
			let totals = scope.periods.items.map(\.totals.tokens)
			XCTAssertNotEqual(totals[0], totals[1], scope.client)
			XCTAssertNotEqual(totals[1], totals[2], scope.client)
		}
		let hourEight = try XCTUnwrap(presentation.scopes[0].hourly?.items.first { $0.hour == 8 })
		XCTAssertEqual(hourEight.value.tokens, 1_440)
		XCTAssertEqual(hourEight.value.events, 1)
		XCTAssertFalse(hourEight.value.providerCost.isEmpty)
		let rhythmHourEight = try XCTUnwrap(
			presentation.scopes[0].rhythm.cells.first { $0.weekday == 3 && $0.hour == 8 }
		)
		XCTAssertEqual(rhythmHourEight.tokens, 1_440)
		XCTAssertNotNil(rhythmHourEight.providerCost)
		XCTAssertNotNil(rhythmHourEight.costIncomplete)
		XCTAssertLessThan(
			try JSONEncoder().encode(complete).count,
			128 * 1024,
			"the compact complete bounded snapshot must preserve the 128 KiB contract budget"
		)
		let todayProjects = try XCTUnwrap(
			complete.data.sessions.periods.items.first { $0.period == "today" && $0.client == "all" }?.projects
		)
		XCTAssertFalse(todayProjects.isEmpty)
		XCTAssertGreaterThan(todayProjects[0].durationSeconds, 0)

		// The exact twelve session records, so a dropped or duplicated key fails.
		XCTAssertEqual(
			complete.data.sessions.periods.items.map { $0.period + "/" + $0.client },
			[
				"today/all", "today/codex", "today/claude", "today/antigravity",
				"7d/all", "7d/codex", "7d/claude", "7d/antigravity",
				"30d/all", "30d/codex", "30d/claude", "30d/antigravity",
			]
		)
	}

	// An unavailable session index reports the family as unavailable with an
	// empty collection. A null collection is a decoding failure, not an
	// unavailable state, which is what blocked the real partial snapshot.
	func testPartialFixtureReportsAnUnavailableSessionPeriodFamily() throws {
		let partial = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-partial.json"))
		XCTAssertFalse(partial.data.sessions.available)
		XCTAssertFalse(partial.data.sessions.periods.available)
		XCTAssertTrue(partial.data.sessions.periods.items.isEmpty)

		var object = try XCTUnwrap(
			JSONSerialization.jsonObject(with: try desktopFixtureData("snapshot-partial.json")) as? [String: Any]
		)
		var data = try XCTUnwrap(object["data"] as? [String: Any])
		var sessions = try XCTUnwrap(data["sessions"] as? [String: Any])
		var periods = try XCTUnwrap(sessions["periods"] as? [String: Any])
		periods["items"] = NSNull()
		sessions["periods"] = periods
		data["sessions"] = sessions
		object["data"] = data
		let nulled = try JSONSerialization.data(withJSONObject: object)
		XCTAssertThrowsError(try decodeDesktopWireEnvelopeV1(nulled))
	}

	// A concrete client with no data keeps its record and reports that no family
	// was supplied, rather than presenting synthetic zeros as a measurement.
	func testEmptyClientFixtureReportsUnavailableFamiliesRatherThanZeros() throws {
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		let scopes = envelope.data.usage.presentation.scopes
		XCTAssertEqual(scopes.map(\.client), ["all", "codex", "claude", "antigravity"])
		let empty = try XCTUnwrap(scopes.first { $0.client == "claude" })
		XCTAssertFalse(empty.periods.available)
		XCTAssertTrue(empty.periods.items.isEmpty)
		XCTAssertFalse(empty.daily.available)
		XCTAssertTrue(empty.daily.items.isEmpty)
		XCTAssertFalse(empty.quality.available)
		XCTAssertTrue(empty.quality.items.isEmpty)
		XCTAssertFalse(empty.pricing.available)
		XCTAssertTrue(empty.pricing.items.isEmpty)
		XCTAssertFalse(empty.rhythm.available)
		XCTAssertTrue(empty.rhythm.cells.isEmpty)

		let populated = try XCTUnwrap(scopes.first { $0.client == "codex" })
		XCTAssertTrue(populated.periods.available)
		XCTAssertEqual(populated.daily.items.count, 90)
	}

	func testSubscriptionSectionDecodesInVendorOrderWithTheProducerTightestWindow() throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let subscription = complete.data.subscription
		XCTAssertTrue(subscription.available)
		XCTAssertEqual(subscription.clients.map(\.client), ["codex", "claude"])

		let codex = try XCTUnwrap(subscription.clients.first { $0.client == "codex" })
		XCTAssertEqual(codex.source, .codexAppServer)
		// Vendor order, not sorted by used share (C11); the tightest window is
		// the producer's answer, read rather than recomputed.
		XCTAssertEqual(codex.windows.map(\.key), ["codex", "codex_bengalfox"])
		XCTAssertEqual(codex.tightestWindowKey, "codex")
		XCTAssertEqual(codex.windows[1].label, "GPT-5.3-Codex-Spark")
		XCTAssertEqual(codex.plan, "prolite")
		XCTAssertTrue(codex.attributionConfirmed)
		XCTAssertEqual(codex.resetAllowance?.remaining, 3)
		XCTAssertNil(codex.resetAllowance?.total)
		XCTAssertEqual(codex.resetAllowance?.totalReason, .notReported)

		let claude = try XCTUnwrap(subscription.clients.first { $0.client == "claude" })
		XCTAssertEqual(claude.source, .claudeStatusLine)
		XCTAssertFalse(claude.attributionConfirmed)
		XCTAssertNil(claude.resetAllowance)
		XCTAssertEqual(claude.resetAllowanceReason, .notReported)
		XCTAssertEqual(claude.tightestWindowKey, "five_hour")
	}

	func testMissingSubscriptionSectionDecodesAsUnavailable() throws {
		// The section is additive at wire_version 1: a payload that predates it
		// decodes, and reads as not probed.
		let legacy = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-legacy.json"))
		XCTAssertEqual(legacy.data.subscription, .unavailable)
	}

	func testPresentMalformedSubscriptionFieldsAreRejected() throws {
		let complete = try desktopFixtureData("snapshot-complete.json")
		let mutations: [(String, (inout [String: Any]) -> Void)] = [
			("non-string reason", { $0["failure"] = 42 }),
			("tightest window not among the windows", { $0["tightest_window_key"] = "missing" }),
			("malformed timestamp", { $0["observed_at"] = "2026-08-13 09:58:00" }),
			("unknown client", { $0["client"] = "gemini" }),
		]
		for (name, mutate) in mutations {
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: complete) as? [String: Any])
			var data = try XCTUnwrap(object["data"] as? [String: Any])
			var subscription = try XCTUnwrap(data["subscription"] as? [String: Any])
			var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
			mutate(&clients[0])
			subscription["clients"] = clients
			data["subscription"] = subscription
			object["data"] = data
			let encoded = try JSONSerialization.data(withJSONObject: object)
			XCTAssertThrowsError(try decodeDesktopWireEnvelopeV1(encoded), name)
		}
	}

	func testUnsupportedWireVersionIsRejected() throws {
        let complete = try desktopFixtureData("snapshot-complete.json")
        var object = try XCTUnwrap(JSONSerialization.jsonObject(with: complete) as? [String: Any])
        var data = try XCTUnwrap(object["data"] as? [String: Any])
        data["wire_version"] = 2
        object["data"] = data
        let unsupported = try JSONSerialization.data(withJSONObject: object)

        XCTAssertThrowsError(try decodeDesktopWireEnvelopeV1(unsupported)) { error in
            XCTAssertEqual(error as? DesktopWireError, .unsupportedWireVersion(2))
		}
	}

	func testRFC3339TimestampsAllowOffsetsAndFractionsAndRejectMalformedValues() throws {
		let fixture = try desktopFixtureData("snapshot-complete.json")
		let offset = "2026-08-13T18:00:00+08:00"
		let offsetData = try replacingTimestamps(
			in: fixture,
			generatedAt: offset,
			dataGeneratedAt: offset,
			nextRefreshAt: "2026-08-13T18:05:00+08:00"
		)
		XCTAssertEqual(try decodeDesktopWireEnvelopeV1(offsetData).generatedAt, offset)

		let fractional = "2026-08-13T10:00:00.123Z"
		let fractionalData = try replacingTimestamps(
			in: fixture,
			generatedAt: fractional,
			dataGeneratedAt: fractional,
			nextRefreshAt: "2026-08-13T10:05:00.123Z"
		)
		XCTAssertEqual(try decodeDesktopWireEnvelopeV1(fractionalData).data.generatedAt, fractional)

		for invalidData in [
			try replacingTimestamps(in: fixture, generatedAt: "not-a-timestamp"),
			try replacingTimestamps(in: fixture, dataGeneratedAt: "2026-08-13 10:00:00Z"),
		] {
			XCTAssertThrowsError(try decodeDesktopWireEnvelopeV1(invalidData)) { error in
				XCTAssertEqual(error as? DesktopWireError, .invalidTimestamp)
			}
		}
	}

	private func replacingTimestamps(
		in fixture: Data,
		generatedAt: String? = nil,
		dataGeneratedAt: String? = nil,
		nextRefreshAt: String? = nil
	) throws -> Data {
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: fixture) as? [String: Any])
		var data = try XCTUnwrap(object["data"] as? [String: Any])
		if let generatedAt {
			object["generated_at"] = generatedAt
		}
		if let dataGeneratedAt {
			data["generated_at"] = dataGeneratedAt
		}
		if let nextRefreshAt {
			data["next_refresh_at"] = nextRefreshAt
		}
		object["data"] = data
		return try JSONSerialization.data(withJSONObject: object)
	}

    func testDecodingLockChecks() throws {
        // 1. lock_live
        let liveData = Data(#"""
        {
            "name": "state_lock",
            "status": "warning",
            "code": "lock_live",
            "resource": "state",
            "reason": "lock_live",
            "action_kind": "retry"
        }
        """#.utf8)
        let liveCheck = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: liveData)
        XCTAssertEqual(liveCheck.status, "warning")
        XCTAssertEqual(liveCheck.resource, "state")
        XCTAssertEqual(liveCheck.reason, "lock_live")
        XCTAssertEqual(liveCheck.actionKind, .retry)
        XCTAssertNil(liveCheck.manualPrerequisite)
        XCTAssertNil(liveCheck.recoveryCommand)

        // 2. lock_legacy
        let legacyData = Data(#"""
        {
            "name": "state_lock",
            "status": "warning",
            "code": "lock_legacy",
            "resource": "state",
            "reason": "lock_legacy",
            "action_kind": "manual_prerequisite",
            "manual_prerequisite": "prereq_legacy_lock_removal"
        }
        """#.utf8)
        let legacyCheck = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: legacyData)
        XCTAssertEqual(legacyCheck.status, "warning")
        XCTAssertEqual(legacyCheck.resource, "state")
        XCTAssertEqual(legacyCheck.reason, "lock_legacy")
        XCTAssertEqual(legacyCheck.actionKind, .manualPrerequisite)
        XCTAssertEqual(legacyCheck.manualPrerequisite, "prereq_legacy_lock_removal")
        XCTAssertNil(legacyCheck.recoveryCommand)

        // 3. lock_owner_unknown
        let unknownData = Data(#"""
        {
            "name": "state_lock",
            "status": "warning",
            "code": "lock_owner_unknown",
            "resource": "state",
            "reason": "lock_owner_unknown"
        }
        """#.utf8)
        let unknownCheck = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: unknownData)
        XCTAssertEqual(unknownCheck.status, "warning")
        XCTAssertEqual(unknownCheck.resource, "state")
        XCTAssertEqual(unknownCheck.reason, "lock_owner_unknown")
        XCTAssertNil(unknownCheck.actionKind)
        XCTAssertNil(unknownCheck.manualPrerequisite)
        XCTAssertNil(unknownCheck.recoveryCommand)

        // 4. lock_reclaimable
        let reclaimData = Data(#"""
        {
            "name": "scan_lock",
            "status": "ok",
            "code": "lock_reclaimable",
            "resource": "scan",
            "reason": "lock_reclaimable"
        }
        """#.utf8)
        let reclaimCheck = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: reclaimData)
        XCTAssertEqual(reclaimCheck.status, "ok")
        XCTAssertEqual(reclaimCheck.resource, "scan")
        XCTAssertEqual(reclaimCheck.reason, "lock_reclaimable")
        XCTAssertNil(reclaimCheck.actionKind)
        XCTAssertNil(reclaimCheck.manualPrerequisite)
        XCTAssertNil(reclaimCheck.recoveryCommand)
    }

    func testDecodingExtensionChecksAllNineReasons() throws {
        let reasonsAndPrereqs: [(String, HealthActionKind, String?, String?, String?)] = [
            // (reason, expectedActionKind, expectedRecovery, expectedDiag, expectedPrereq)
            ("extension_state_missing", .synchronizeInventory, "agentdeck extension scan", nil, nil),
            ("extension_discovery_failed", .manualPrerequisite, nil, "agentdeck extension doctor", "prereq_extension_discovery_failed"),
            ("extension_stale_inventory", .synchronizeInventory, "agentdeck extension scan", nil, nil),
            ("extension_duplicate_id", .manualPrerequisite, nil, "agentdeck extension doctor", "prereq_extension_duplicate_id"),
            ("extension_managed_drift", .manualPrerequisite, nil, "agentdeck extension doctor", "prereq_extension_managed_drift"),
            ("extension_management_anomaly", .manualPrerequisite, nil, "agentdeck extension doctor", "prereq_extension_management_anomaly"),
            ("extension_native_unavailable", .manualPrerequisite, nil, "agentdeck extension doctor", "prereq_extension_native_unavailable"),
            ("extension_inventory_unreadable", .manualPrerequisite, nil, nil, "prereq_extension_inventory_unreadable"),
            ("extension_fingerprint_update_failed", .diagnose, nil, "agentdeck extension doctor", nil),
        ]

        for (reason, actionKind, recovery, diag, prereq) in reasonsAndPrereqs {
            var jsonDict: [String: Any] = [
                "name": "extensions",
                "status": reason == "extension_inventory_unreadable" ? "error" : "warning",
                "code": reason,
                "resource": "extension_inventory",
                "reason": reason,
                "action_kind": actionKind.rawValue
            ]
            if let recovery {
                jsonDict["recovery_command"] = recovery
            }
            if let diag {
                jsonDict["diagnostic_command"] = diag
            }
            if let prereq {
                jsonDict["manual_prerequisite"] = prereq
            }

            let data = try JSONSerialization.data(withJSONObject: jsonDict)
            let check = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: data)

            XCTAssertEqual(check.resource, "extension_inventory", "reason: \(reason)")
            XCTAssertEqual(check.reason, reason, "reason: \(reason)")
            XCTAssertEqual(check.actionKind, actionKind, "reason: \(reason)")
            XCTAssertEqual(check.recoveryCommand, recovery, "reason: \(reason)")
            XCTAssertEqual(check.diagnosticCommand, diag, "reason: \(reason)")
            XCTAssertEqual(check.manualPrerequisite, prereq, "reason: \(reason)")
        }
    }

    func testUnknownTokensDisableTheActionAndKeepTheStatus() throws {
        // Unknown resource token -> status is kept, actionKind = nil, recoveryCommand = nil
        let unknownResourceJSON = Data(#"""
        {
            "name": "state_lock",
            "status": "ok",
            "code": "lock_live",
            "resource": "alien_resource",
            "reason": "lock_live",
            "action_kind": "retry",
            "recovery_command": "agentdeck retry"
        }
        """#.utf8)
        let check1 = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: unknownResourceJSON)
        XCTAssertEqual(check1.status, "ok")
        XCTAssertNil(check1.actionKind)
        XCTAssertNil(check1.recoveryCommand)

        // Unknown reason token -> status is kept, actionKind = nil, recoveryCommand = nil
        let unknownReasonJSON = Data(#"""
        {
            "name": "state_lock",
            "status": "ok",
            "code": "future_code",
            "resource": "state",
            "reason": "future_reason_code",
            "action_kind": "retry",
            "recovery_command": "agentdeck retry"
        }
        """#.utf8)
        let check2 = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: unknownReasonJSON)
        XCTAssertEqual(check2.status, "ok")
        XCTAssertNil(check2.actionKind)
        XCTAssertNil(check2.recoveryCommand)

        // Unknown action_kind token -> status is kept, actionKind = nil, recoveryCommand = nil
        let unknownActionJSON = Data(#"""
        {
            "name": "state_lock",
            "status": "ok",
            "code": "lock_live",
            "resource": "state",
            "reason": "lock_live",
            "action_kind": "auto_execute_unsupported",
            "recovery_command": "agentdeck run"
        }
        """#.utf8)
        let check3 = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: unknownActionJSON)
        XCTAssertEqual(check3.status, "ok")
        XCTAssertNil(check3.actionKind)
        XCTAssertNil(check3.recoveryCommand)

        // Unknown manual_prerequisite key -> unrecognized key is not emitted (manualPrerequisite = nil)
        let unknownPrereqJSON = Data(#"""
        {
            "name": "state_lock",
            "status": "warning",
            "code": "lock_legacy",
            "resource": "state",
            "reason": "lock_legacy",
            "action_kind": "manual_prerequisite",
            "manual_prerequisite": "prereq_unknown_future_instruction"
        }
        """#.utf8)
        let check4 = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: unknownPrereqJSON)
        XCTAssertNil(check4.manualPrerequisite)
        XCTAssertEqual(check4.actionKind, .manualPrerequisite)
    }

    func testEveryHealthValueGoEmitsDecodesUnchanged() throws {
        let vocabulary = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("health-vocabulary.json")) as? [String: [String]])
        func decode(_ field: String, _ value: String, status: String) throws -> DesktopHealthCheckV1 {
            let check = ["name": "installation", "status": status, field: value, "recovery_command": "agentdeck install claim"]
            return try JSONDecoder().decode(DesktopHealthCheckV1.self, from: JSONSerialization.data(withJSONObject: check))
        }
        for (key, field) in [("reasons", "reason"), ("resources", "resource"), ("action_kinds", "action_kind"), ("manual_prerequisites", "manual_prerequisite")] {
            let values = try XCTUnwrap(vocabulary[key])
            XCTAssertFalse(values.isEmpty, key)
            for value in values {
                for status in ["ok", "warning", "error"] {
                    let check = try decode(field, value, status: status)
                    XCTAssertEqual(check.status, status, value)
                    XCTAssertEqual(check.recoveryCommand, "agentdeck install claim", value)
                    let kept = ["reason": check.reason, "resource": check.resource, "action_kind": check.actionKind?.rawValue, "manual_prerequisite": check.manualPrerequisite][field] ?? nil
                    XCTAssertEqual(kept, value)
                }
            }
        }
    }

    func testHealthCheckPrivacyAssertions() throws {
        let fixture = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
        let check = try XCTUnwrap(fixture.data.health.checks.first { $0.reason == "lock_legacy" })
        let encoded = try JSONEncoder().encode(check)
        let jsonStr = String(decoding: encoded, as: UTF8.self)

        for sensitive in ["token", "nonce", "Users", ".lock", "pid", "flock"] {
            XCTAssertFalse(jsonStr.contains(sensitive), "Health check wire payload contains sensitive string '\(sensitive)'")
        }
    }

    func testPriceFreshnessInputsRoundTripAndFutureActionDisablesOnlyRecovery() throws {
        let raw = Data(#"""
        {"name":"price_freshness","status":"warning","code":"price_catalog_age_unknown",
         "resource":"price_catalog","reason":"price_catalog_time_in_future","action_kind":"update_prices",
         "recovery_command":"agentdeck price update","basis_at":"2027-02-01T00:00:00Z",
         "age_basis":"content_lower_bound","last_update_outcome":"failed","last_update_at":"2027-01-07T11:30:05Z"}
        """#.utf8)
        let decoder = JSONDecoder()
        let check = try decoder.decode(DesktopHealthCheckV1.self, from: raw)
        XCTAssertEqual(check.actionKind, .updatePrices)
        XCTAssertEqual(check.basisAt, "2027-02-01T00:00:00Z")
        XCTAssertEqual(check.ageBasis, "content_lower_bound")
        XCTAssertEqual(check.lastUpdateOutcome, "failed")
        XCTAssertEqual(check.lastUpdateAt, "2027-01-07T11:30:05Z")
        XCTAssertEqual(try decoder.decode(DesktopHealthCheckV1.self, from: JSONEncoder().encode(check)), check)

        let future = Data(String(decoding: raw, as: UTF8.self).replacingOccurrences(of: "update_prices", with: "future_action").utf8)
        let unknown = try decoder.decode(DesktopHealthCheckV1.self, from: future)
        XCTAssertNil(unknown.actionKind)
        XCTAssertNil(unknown.recoveryCommand)
        XCTAssertEqual(unknown.status, check.status)
        XCTAssertEqual(unknown.reason, check.reason)
        XCTAssertEqual(unknown.lastUpdateAt, check.lastUpdateAt)
    }

	func testPresentationModelDisplayAnnotatesClientOnlyInAllScope() throws {
		let json = Data(#"""
		[
			{"client":"codex","model":"gpt-6-luna","value":{"tokens":600,"events":1,"provider_cost":"0.600000","cost_incomplete":false},"share":"60.00"},
			{"client":"claude","model":"gpt-6-luna","value":{"tokens":400,"events":1,"provider_cost":"0.400000","cost_incomplete":false},"share":"40.00"},
			{"model":"gpt-5","value":{"tokens":100,"events":1,"provider_cost":"0.100000","cost_incomplete":false},"share":"100.00"}
		]
		"""#.utf8)
		let models = try JSONDecoder().decode([DesktopPresentationModelV1].self, from: json)
		XCTAssertEqual(Set(models.map(\.id)).count, 3)

		XCTAssertEqual(models[0].display(inScope: "all"), DesktopPresentationModelDisplay(model: "gpt-6-luna", clientLabel: "Codex"))
		XCTAssertEqual(models[0].display(inScope: "all").text, "gpt-6-luna · Codex")
		XCTAssertEqual(models[1].display(inScope: "all"), DesktopPresentationModelDisplay(model: "gpt-6-luna", clientLabel: "Claude"))
		XCTAssertEqual(models[1].display(inScope: "all").text, "gpt-6-luna · Claude")
		XCTAssertEqual(models[2].display(inScope: "all"), DesktopPresentationModelDisplay(model: "gpt-5", clientLabel: nil))
		XCTAssertEqual(models[2].display(inScope: "all").text, "gpt-5")

		XCTAssertEqual(models[0].display(inScope: "codex"), DesktopPresentationModelDisplay(model: "gpt-6-luna", clientLabel: nil))
		XCTAssertEqual(models[0].display(inScope: "codex").text, "gpt-6-luna")
		XCTAssertEqual(models[1].display(inScope: "claude"), DesktopPresentationModelDisplay(model: "gpt-6-luna", clientLabel: nil))
		XCTAssertEqual(models[1].display(inScope: "claude").text, "gpt-6-luna")
	}

	func testPresentationModelDisplayShowsUnknownClientsAsReported() throws {
		let json = Data(#"""
		[
			{"client":"opencode","model":"x","value":{"tokens":1,"events":1,"provider_cost":"0.000001","cost_incomplete":false},"share":"50.00"},
			{"client":"gemini-cli","model":"x","value":{"tokens":1,"events":1,"provider_cost":"0.000001","cost_incomplete":false},"share":"50.00"}
		]
		"""#.utf8)
		let models = try JSONDecoder().decode([DesktopPresentationModelV1].self, from: json)
		XCTAssertEqual(models.map { $0.display(inScope: "all").text }, ["x · OpenCode", "x · gemini-cli"])
		XCTAssertEqual(DesktopPresentationModelV1.clientDisplayLabel("codex"), "Codex")
		XCTAssertEqual(DesktopPresentationModelV1.clientDisplayLabel("claude"), "Claude")
		XCTAssertEqual(DesktopPresentationModelV1.clientDisplayLabel("opencode"), "OpenCode")
		XCTAssertEqual(DesktopPresentationModelV1.clientDisplayLabel("gemini-cli"), "gemini-cli")
	}

    // MARK: DesktopTokenMix

    private func tokenMixScopes(
        _ parts: [String: (tokens: Int64, input: Int64, output: Int64, read: Int64, write: Int64)],
        dropping: Set<String> = [],
        unavailable: Set<String> = []
    ) throws -> [DesktopUsageScopeV1] {
        var fixture = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")) as? [String: Any])
        var data = try XCTUnwrap(fixture["data"] as? [String: Any])
        var usage = try XCTUnwrap(data["usage"] as? [String: Any])
        var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
        var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
        scopes = scopes.filter { !dropping.contains($0["client"] as? String ?? "") }
        for index in scopes.indices where unavailable.contains(scopes[index]["client"] as? String ?? "") {
            var periods = try XCTUnwrap(scopes[index]["periods"] as? [String: Any])
            periods["available"] = false
            scopes[index]["periods"] = periods
        }
        for index in scopes.indices {
            guard let part = parts[scopes[index]["client"] as? String ?? ""] else { continue }
            var periods = try XCTUnwrap(scopes[index]["periods"] as? [String: Any])
            var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
            for at in items.indices {
                var totals = try XCTUnwrap(items[at]["totals"] as? [String: Any])
                totals["tokens"] = part.tokens
                totals["input_tokens"] = part.input
                totals["output_tokens"] = part.output
                totals["cached_read_tokens"] = part.read
                totals["cache_write_tokens"] = part.write
                items[at]["totals"] = totals
            }
            periods["items"] = items
            scopes[index]["periods"] = periods
        }
        presentation["scopes"] = scopes
        usage["presentation"] = presentation
        data["usage"] = usage
        fixture["data"] = data
        return try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: fixture)).data.usage.presentation.scopes
    }

    private func mix(_ scopes: [DesktopUsageScopeV1], _ client: String) throws -> DesktopTokenMix {
        let scope = try XCTUnwrap(scopes.first { $0.client == client })
        let period = try XCTUnwrap(scope.periods.items.first)
        return DesktopTokenMix(scope: scope, period: period)
    }

    func testTokenMixRemovesOnlyTheCodexCachedInputOverlap() throws {
        let scopes = try tokenMixScopes([
            "all": (440_850_572, 181_601_130, 1_964_562, 432_089_550, 2_102_338),
            "codex": (181_000_000, 180_000_000, 1_000_000, 175_907_008, 1_000_000),
            "claude": (259_850_572, 1_601_130, 964_562, 256_182_542, 1_102_338),
        ])
        let all = try mix(scopes, "all")
        XCTAssertEqual([all.input, all.output, all.cacheRead, all.cacheWrite], [4_694_122, 1_964_562, 432_089_550, 2_102_338])
        XCTAssertEqual(all.total, 440_850_572)
        let codex = try mix(scopes, "codex")
        XCTAssertEqual([codex.input, codex.cacheRead], [3_092_992, 175_907_008])
        XCTAssertEqual(codex.total, 181_000_000)
        let claude = try mix(scopes, "claude")
        XCTAssertEqual([claude.input, claude.cacheRead], [1_601_130, 256_182_542])
        XCTAssertEqual(claude.total, 259_850_572)
    }

    func testTokenMixClampsAndFallsBackWithoutACodexScope() throws {
        let heavy = try tokenMixScopes([
            "all": (9_100, 9_000, 100, 9_000, 0), "codex": (9_100, 9_000, 100, 9_000, 0),
        ])
        XCTAssertEqual(try mix(heavy, "all").input, 0)
        let zero = try tokenMixScopes(["all": (0, 0, 0, 0, 0), "codex": (0, 0, 0, 0, 0)])
        XCTAssertEqual(try mix(zero, "all").total, 0)
        let derived = try tokenMixScopes(
            ["all": (440_850_572, 181_601_130, 1_964_562, 432_089_550, 2_102_338)], dropping: ["codex"]
        )
        XCTAssertEqual(try mix(derived, "all").input, 4_694_122)
    }

    func testTokenMixCodexCacheWriteConservesProducerTotalAcrossScopeAvailability() throws {
        // Producer eventTokenTotal: Codex = input + output; Claude = all four.
        let parts: [String: (tokens: Int64, input: Int64, output: Int64, read: Int64, write: Int64)] = [
            "all": (28, 13, 3, 9, 9), "codex": (11, 10, 1, 4, 2), "claude": (17, 3, 2, 5, 7),
        ]
        let variants = [
            ("codex available", try tokenMixScopes(parts)),
            ("codex missing", try tokenMixScopes(parts, dropping: ["codex"])),
            ("codex unavailable", try tokenMixScopes(parts, unavailable: ["codex"])),
        ]
        for (name, scopes) in variants {
            let all = try mix(scopes, "all")
            XCTAssertEqual([all.input, all.output, all.cacheRead, all.cacheWrite], [7, 3, 9, 9], name)
            XCTAssertEqual(all.total, 28, name)
        }
        let codex = try mix(variants[0].1, "codex")
        XCTAssertEqual([codex.input, codex.output, codex.cacheRead, codex.cacheWrite], [4, 1, 4, 2])
        XCTAssertEqual(codex.total, 11)
        let claude = try mix(variants[0].1, "claude")
        XCTAssertEqual([claude.input, claude.output, claude.cacheRead, claude.cacheWrite], [3, 2, 5, 7])
        XCTAssertEqual(claude.total, 17)
    }

    func testTokenMixMixedCodexAnomalyIsIndependentOfCodexScopeAvailability() throws {
        // validTokenFields allows Codex read + write above input; the same `all`
        // totals must still give the same slices whether or not Codex is usable.
        let parts: [String: (tokens: Int64, input: Int64, output: Int64, read: Int64, write: Int64)] = [
            "all": (28, 13, 3, 13, 11), "codex": (11, 10, 1, 8, 4), "claude": (17, 3, 2, 5, 7),
        ]
        let variants = [
            ("codex available", try tokenMixScopes(parts)),
            ("codex missing", try tokenMixScopes(parts, dropping: ["codex"])),
            ("codex unavailable", try tokenMixScopes(parts, unavailable: ["codex"])),
        ]
        for (name, scopes) in variants {
            let all = try mix(scopes, "all")
            XCTAssertEqual([all.input, all.output, all.cacheRead, all.cacheWrite], [1, 3, 13, 11], name)
            XCTAssertEqual(all.total, 28, name)
        }
        // Codex alone cannot fit read + write inside its total: input floors at zero.
        let codex = try mix(variants[0].1, "codex")
        XCTAssertEqual([codex.input, codex.output, codex.cacheRead, codex.cacheWrite], [0, 1, 8, 4])
        let claude = try mix(variants[0].1, "claude")
        XCTAssertEqual([claude.input, claude.output, claude.cacheRead, claude.cacheWrite], [3, 2, 5, 7])
    }
}

// claude-local-quota task 7 (`claude-quota-native`), architecture A13: the
// quota source is tolerant on both publication paths, the new values decode,
// and a snapshot written before them still reads.
final class ClaudeLocalQuotaWireTests: XCTestCase {
	private typealias Object = [String: Any]

	private func completeEnvelope(reading: Bool = true, _ edit: (inout [Object]) throws -> Void) throws -> DesktopWireEnvelopeV1 {
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")) as? Object)
		var data = try XCTUnwrap(root["data"] as? Object)
		var subscription = try XCTUnwrap(data["subscription"] as? Object)
		var clients = try XCTUnwrap(subscription["clients"] as? [Object])
		try edit(&clients)
		subscription["clients"] = clients
		subscription["reading"] = reading
		data["subscription"] = subscription
		root["data"] = data
		return try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: root))
	}

	private func setSource(_ value: String, client index: Int, in clients: inout [Object]) throws {
		clients[index]["source"] = value
		var windows = try XCTUnwrap(clients[index]["windows"] as? [Object])
		windows[0]["source"] = value
		clients[index]["windows"] = windows
	}

	func testUnknownQuotaSourceDecodesAsUnrecognizedOnTheServingPath() throws {
		let envelope = try completeEnvelope { try setSource("future_quota_source", client: 1, in: &$0) }
		let claude = try XCTUnwrap(envelope.data.subscription.clients.first { $0.client == "claude" })
		XCTAssertEqual(claude.source, .unrecognized)
		XCTAssertEqual(claude.windows[0].source, .unrecognized)
		XCTAssertEqual(claude.windows[1].source, .claudeStatusLine, "only the unknown value degrades")
		XCTAssertEqual(claude.windows.map(\.key), ["five_hour", "seven_day"], "the rest of the client still decodes")
		let codex = try XCTUnwrap(envelope.data.subscription.clients.first { $0.client == "codex" })
		XCTAssertEqual(codex.source, .codexAppServer)
		// A non-string value is still a contract violation, not an unknown token.
		XCTAssertThrowsError(try completeEnvelope { $0[1]["source"] = 7 })
	}

	func testClaudeLocalCacheAndLocalConfigDecodeAndRoundTrip() throws {
		let envelope = try completeEnvelope { clients in
			try setSource("claude_local_cache", client: 1, in: &clients)
			var identity = try XCTUnwrap(clients[1]["identity"] as? Object)
			identity["source"] = "claude_local_config"
			identity["state"] = "identified"
			identity["freshness"] = "current"
			identity["quota_association"] = "confirmed"
			identity["plan_display"] = [
				"state": "raw_only", "name": "claude_team", "short_name": "claude_team", "basis": "raw",
				"source": "claude_local_config", "reason": NSNull(),
				"raw": [["field": "organizationType", "value": "claude_team"],
					["field": "organizationRateLimitTier", "value": "default_claude_team"]],
			]
			clients[1]["identity"] = identity
		}
		let claude = try XCTUnwrap(envelope.data.subscription.clients.first { $0.client == "claude" })
		XCTAssertEqual(claude.source, .claudeLocalCache)
		XCTAssertEqual(claude.windows[0].source, .claudeLocalCache)
		let identity = try XCTUnwrap(claude.identity.value)
		XCTAssertEqual(identity.source, .claudeLocalConfig)
		XCTAssertEqual(identity.planDisplay.value?.source, .claudeLocalConfig)
		XCTAssertEqual(identity.quotaAssociation, .value(.confirmed))
		let encoded = try JSONEncoder().encode(envelope.data.subscription)
		let text = String(decoding: encoded, as: UTF8.self)
		XCTAssertTrue(text.contains("\"claude_local_cache\""), text)
		XCTAssertTrue(text.contains("\"claude_local_config\""), text)
		XCTAssertEqual(try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: encoded), envelope.data.subscription)
	}

	func testAppGroupReadToleratesAnUnknownSourceAndCarriesClaudeAssociation() throws {
		let envelope = try completeEnvelope { clients in
			try setSource("claude_local_cache", client: 1, in: &clients)
			var identity = try XCTUnwrap(clients[1]["identity"] as? Object)
			identity["state"] = "identified"
			identity["freshness"] = "current"
			identity["current_until"] = "2026-08-13T10:02:00Z"
			identity["email_masked"] = "c***e@example.test"
			identity["quota_association"] = "unconfirmed"
			clients[1]["identity"] = identity
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		try store.write(AppGroupDesktopSnapshotV1(envelope: envelope))
		let stored = try store.read().subscription.clients
		let claude = try XCTUnwrap(stored.first { $0.client == "claude" })
		XCTAssertEqual(claude.source, .claudeLocalCache)
		XCTAssertEqual(claude.identity.value?.quotaAssociation, .value(.unconfirmed), "Claude's association reaches the App Group")

		// A later producer's unknown source must not make the whole file unreadable.
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: store.snapshotURL)) as? Object)
		var subscription = try XCTUnwrap(root["subscription"] as? Object)
		var clients = try XCTUnwrap(subscription["clients"] as? [Object])
		try setSource("future_quota_source", client: 1, in: &clients)
		subscription["clients"] = clients
		root["subscription"] = subscription
		try JSONSerialization.data(withJSONObject: root).write(to: store.snapshotURL)
		let future = try store.read().subscription.clients
		XCTAssertEqual(future.first { $0.client == "claude" }?.source, .unrecognized)
		XCTAssertEqual(future.first { $0.client == "claude" }?.windows.first?.source, .unrecognized)
		XCTAssertEqual(future.first { $0.client == "codex" }?.source, .codexAppServer)
	}

	/// The sign-in's plan reaches the App Group only where a Widget may show it.
	func testAppGroupStoresTheIdentityPlanOnlyForAConfirmedCurrentSingleValue() throws {
		func stored(quotaState: String? = nil, quotaReason: String? = nil, at stamp: String = "2026-08-13T10:01:00Z", windows: Bool = true, context: Bool = false, reading: Bool = true, client change: (inout Object) -> Void = { _ in }, _ edit: (inout Object) -> Void) throws -> [String: Any]? {
			let envelope = try completeEnvelope(reading: reading) { clients in
				var identity = try XCTUnwrap(clients[1]["identity"] as? Object)
				identity["state"] = "identified"; identity["freshness"] = "current"; identity["current_until"] = "2026-08-13T10:02:00Z"
				identity["email_masked"] = "c***e@example.test"; identity["quota_association"] = "confirmed"
				identity["plan_display"] = ["state": "known", "name": "Claude Max 5x", "short_name": "Max 5x", "basis": "mapping", "source": "claude_local_config",
					"reason": NSNull(), "raw": [["field": "organizationType", "value": "claude_max"], ["field": "organizationRateLimitTier", "value": "default_claude_max_5x"]]]
				edit(&identity)
				clients[1]["identity"] = identity
				if !windows { clients[1]["windows"] = [Object](); clients[1]["tightest_window_key"] = NSNull() }
				if context { clients[1]["quota_context"] = ["invalidated_at": "2026-08-13T10:00:00Z", "reason": "context_changed"] }
				if let quotaState {
					clients[1]["plan_display"] = ["state": quotaState, "name": "Quota plan", "short_name": "Quota plan",
						"basis": "mapping", "source": "codex_rate_limits", "raw": [], "reason": quotaReason as Any]
				}
				change(&clients[1])
			}
			let root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(AppGroupSubscriptionV1(envelope.data.subscription, publicationTime: try XCTUnwrap(DesktopTimestamp.date(from: stamp))))) as? Object)
			let clients = try XCTUnwrap(root["clients"] as? [Object])
			return (clients.first { $0["client"] as? String == "claude" }?["identity"] as? Object)?["plan_display"] as? [String: Any]
		}
		XCTAssertEqual(try stored { _ in }?["short_name"] as? String, "Max 5x")
		XCTAssertEqual(try stored(quotaState: "missing") { _ in }?["short_name"] as? String, "Max 5x")
		XCTAssertNil(try stored(windows: false) { _ in }, "no quota to be confirmed against")
		XCTAssertNil(try stored(quotaState: "missing", windows: false) { _ in })
		XCTAssertNil(try stored(quotaState: "future") { _ in })
		XCTAssertNil(try stored(at: "2026-08-13T10:02:00Z") { _ in })
		XCTAssertNil(try stored(at: "2026-08-13T10:03:00Z") { _ in })
		XCTAssertNil(try stored { $0["current_until"] = NSNull() })
		XCTAssertNil(try stored(quotaState: "missing", quotaReason: "unsafe_value") { _ in })
		XCTAssertNil(try stored(quotaState: "known") { _ in })
		XCTAssertNil(try stored(quotaState: "conflict") { _ in })
		XCTAssertNil(try stored(context: true) { _ in }, "discarded quota has nothing to be confirmed against")
		XCTAssertNil(try stored(client: { $0["applicable"] = false; $0["applicable_reason"] = "not_official" }) { _ in })
		XCTAssertNil(try stored(client: { $0["failure"] = "probe_disabled" }) { _ in })
		XCTAssertEqual(try stored(client: { $0["failure"] = "probe_failed" }) { _ in }?["short_name"] as? String, "Max 5x")
		XCTAssertNil(try stored(reading: false) { _ in })
		XCTAssertNil(try stored { $0["quota_association"] = "unconfirmed" })
		XCTAssertNil(try stored { $0["freshness"] = "last_read" })
		XCTAssertNil(try stored { $0["plan_display"] = NSNull() })
		XCTAssertNil(try stored { $0["plan_display"] = ["state": "conflict", "name": NSNull(), "short_name": NSNull(), "basis": NSNull(), "source": "claude_auth_status", "reason": NSNull(), "raw": [["field": "a", "value": "b"]]] })
		XCTAssertNil(try stored { $0["plan_display"] = ["state": "raw_only", "name": "claude_team", "short_name": "claude_team", "basis": "raw", "source": "claude_local_config", "reason": NSNull(),
			"raw": [["field": "organizationType", "value": "claude_team"], ["field": "organizationRateLimitTier", "value": "default_claude_team"]]] })
	}

	/// The stored file is checked by the same rule as the one that wrote it.
	func testStoredIdentityPlanIsIneligibleOutsideTheSharedRule() throws {
		func read(reading: Bool = true, _ edit: (inout Object, inout Object) -> Void) throws -> String? {
			let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
			defer { try? FileManager.default.removeItem(at: directory) }
			let store = AppGroupSnapshotStore(directoryURL: directory)
			try store.write(AppGroupDesktopSnapshotV1(envelope: decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))))
			var root = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: store.snapshotURL)) as? Object)
			var subscription = try XCTUnwrap(root["subscription"] as? Object)
			var clients = try XCTUnwrap(subscription["clients"] as? [Object])
			let index = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "claude" })
			var client = clients[index]
			client["plan"] = NSNull(); client["plan_display"] = NSNull(); client["quota_context"] = NSNull()
			var identity: Object = ["state": "identified", "freshness": "current", "current_until": "2099-01-01T00:00:00Z", "email_masked": "c***e@example.test",
				"quota_association": "confirmed", "plan_display": ["state": "known", "short_name": "Max 5x"]]
			edit(&client, &identity)
			client["identity"] = identity
			clients[index] = client
			subscription["clients"] = clients
			subscription["reading"] = reading
			root["subscription"] = subscription
			try JSONSerialization.data(withJSONObject: root).write(to: store.snapshotURL)
			return try store.read().subscription.clients[index].identity.value?.plan.value?.shortName.value
		}
		XCTAssertEqual(try read { _, _ in }, "Max 5x")
		XCTAssertEqual(try read { $1["plan_display"] = ["state": "raw_only", "short_name": "max"] }, "max")
		XCTAssertEqual(try read { client, _ in client["plan_display"] = ["state": "missing"] }, "Max 5x")
		for state in ["conflict", "missing", "future"] {
			XCTAssertNil(try read { $1["plan_display"] = ["state": state, "short_name": "Max 5x"] }, state)
		}
		for name in ["" as Any, NSNull()] { XCTAssertNil(try read { $1["plan_display"] = ["state": "known", "short_name": name] }) }
		XCTAssertNil(try read { $1["quota_association"] = "unconfirmed" })
		XCTAssertNil(try read { $1["freshness"] = "last_read" })
		XCTAssertNil(try read { $1["state"] = "signed_out" })
		XCTAssertNil(try read { client, _ in client["applicable"] = false; client["applicable_reason"] = "not_official" })
		XCTAssertNil(try read { client, _ in client["failure"] = "probe_disabled" })
		XCTAssertEqual(try read { client, _ in client["failure"] = "probe_failed" }, "Max 5x")
		XCTAssertNil(try read(reading: false) { _, _ in })
		XCTAssertNil(try read { client, _ in client["windows"] = [Object](); client["tightest_window_key"] = NSNull() })
		XCTAssertNil(try read { client, _ in client["quota_context"] = ["reason": "context_changed"] })
		for state in ["known", "raw_only", "conflict", "future"] {
			XCTAssertNil(try read { client, _ in client["plan_display"] = ["state": state, "short_name": "Quota plan"] }, state)
		}
		XCTAssertNil(try read { client, _ in client.removeValue(forKey: "plan_display"); client["plan"] = "max" })
	}

	func testAppGroupSnapshotWrittenBeforeTheNewValuesStillReads() throws {
		// The pre-topic file: no claude_local_cache, and no Claude quota_association key.
		let envelope = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		try store.write(AppGroupDesktopSnapshotV1(envelope: envelope))
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: store.snapshotURL)) as? Object)
		var subscription = try XCTUnwrap(root["subscription"] as? Object)
		var clients = try XCTUnwrap(subscription["clients"] as? [Object])
		for index in clients.indices {
			if var identity = clients[index]["identity"] as? Object {
				identity.removeValue(forKey: "quota_association")
				clients[index]["identity"] = identity
			}
		}
		subscription["clients"] = clients
		root["subscription"] = subscription
		try JSONSerialization.data(withJSONObject: root).write(to: store.snapshotURL)
		let stored = try store.read().subscription.clients
		XCTAssertEqual(stored.map(\.client), ["codex", "claude"])
		let claude = try XCTUnwrap(stored.first { $0.client == "claude" })
		XCTAssertEqual(claude.source, .claudeStatusLine)
		XCTAssertEqual(claude.identity.value?.quotaAssociation, .absent)
		XCTAssertFalse(claude.attributionConfirmed)
	}
}
