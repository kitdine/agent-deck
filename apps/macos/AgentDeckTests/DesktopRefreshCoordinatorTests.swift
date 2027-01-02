import Darwin
import Foundation
import os
import Observation
import XCTest
@_spi(DesktopApp) @testable import AgentDeckShared

@MainActor
final class DesktopRefreshCoordinatorTests: XCTestCase {
	func testVersionedAntigravityWithdrawalPublishesBeforeTheScanAndStaysWithdrawn() async throws {
		typealias Object = [String: Any]
		let fixture = try desktopFixtureData("subscription-antigravity.json")
		let eligible = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: fixture)
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: fixture) as? Object)
		var key = try XCTUnwrap(object["projection"] as? Object)
		key["revision"] = (try XCTUnwrap(eligible.projection.value?.revision)) + 1
		object["projection"] = key
		var clients = try XCTUnwrap(object["clients"] as? [Object])
		clients[0]["observed_at"] = NSNull()
		clients[0]["tightest_window_key"] = NSNull()
		clients[0]["windows"] = [Object]()
		clients[0]["quota_context"] = ["reason": "signed_out", "invalidated_at": "2026-08-13T10:00:01Z"]
		object["clients"] = clients
		let withdrawn = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")).replacingSubscription(eligible)
		let next = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json")).replacingSubscription(eligible)
		let host = ProgressingSnapshotRefresher(initial: first, next: next)
		let quota = RecordingQuotaRefresher()
		let store = AppGroupSnapshotStore(directoryURL: storeDirectory())
		let c = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: store)
		await c.startInitialRefresh().value
		XCTAssertEqual(try store.read().subscription.clients[0].windows.count, 2)
		await quota.setSubscription(withdrawn)
		let refresh = Task { await c.requestFullRefresh(trigger: .manual) }
		guard await host.waitUntilSuspended(timeout: .seconds(5)) else {
			refresh.cancel()
			return XCTFail("the synthetic scan never reached its suspension point")
		}
		XCTAssertEqual(c.latestSnapshot, first.replacingSubscription(withdrawn))
		XCTAssertTrue(try store.read().subscription.clients[0].windows.isEmpty)
		host.resume()
		await refresh.value
		XCTAssertEqual(c.latestSnapshot, next.replacingSubscription(withdrawn))
		XCTAssertEqual(try store.read().subscription.clients[0].quotaContext.value?.reason, .signedOut)
	}
	func testStandaloneRejectsStrictlyOlderQuota() async throws {
		let page = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let installed = page.replacingSubscription(try newerQuota(than: page, available: true))
		let quota = RecordingQuotaRefresher()
		let c = DesktopRefreshCoordinator(host: ScriptedSnapshotRefresher(responses: [.snapshot(installed)]),
		                                  quotaRefresher: quota, snapshotStore: nil)
		await c.startInitialRefresh().value
		await quota.setSubscription(page.data.subscription)
		await c.refreshQuotaAlertsOnly(manual: true)
		XCTAssertEqual(c.latestSnapshot, installed)
		XCTAssertEqual(c.state, .ready(installed))
	}

	func testWidgetFilePublishesOnlyTheAllowedIdentityFields() async throws {
		let file = desktopFixtureURL("../../../internal/desktop/testdata/subscription-identity-v1.json").standardizedFileURL
		let sub = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: Data(contentsOf: file))
		let identified = try XCTUnwrap(sub.clients.first { $0.identity.value?.emailMasked.value != nil })
		let identity = try XCTUnwrap(identified.identity.value)
		let email = try XCTUnwrap(identity.emailMasked.value)
		let organization = try XCTUnwrap(identity.organizationName.value)
		let page = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")).replacingSubscription(sub)
		let store = AppGroupSnapshotStore(directoryURL: storeDirectory())
		let c = DesktopRefreshCoordinator(host: ScriptedSnapshotRefresher(responses: [.snapshot(page)]), snapshotStore: store)
		await c.startInitialRefresh().value
		XCTAssertEqual(c.latestSnapshot?.data.subscription, sub)
		let bytes = try Data(contentsOf: store.snapshotURL)
		let object = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? [String: Any])
		let disk = try XCTUnwrap(object["subscription"] as? [String: Any])
		XCTAssertNil(disk["projection"])
		let clients = try XCTUnwrap(disk["clients"] as? [[String: Any]])
		XCTAssertEqual(clients.count, sub.clients.count)
		for client in clients {
			let name = try XCTUnwrap(client["client"] as? String)
			let input = try XCTUnwrap(sub.clients.first { $0.client == name })
			XCTAssertNil(client["failure_detail"])
			switch input.identity {
			case .absent:
				XCTAssertNil(client["identity"])
			case .null:
				XCTAssertTrue(client["identity"] is NSNull)
			case .value:
				let storedIdentity = try XCTUnwrap(client["identity"] as? [String: Any])
				for key in ["organization_kind", "organization_name", "plan_display", "observed_at",
					"attempted_at", "failure", "failure_at", "source", "unknown_reason"] {
					XCTAssertNil(storedIdentity[key], key)
				}
			}
		}
		let inputCodex = try XCTUnwrap(sub.clients.first { $0.client == "codex" })
		let storedCodex = try XCTUnwrap(clients.first { $0["client"] as? String == "codex" })
		XCTAssertEqual(storedCodex["plan"] as? String, try XCTUnwrap(inputCodex.plan))
		let codexIdentity = try XCTUnwrap(storedCodex["identity"] as? [String: Any])
		XCTAssertEqual(codexIdentity["quota_association"] as? String, "confirmed")
		XCTAssertEqual((storedCodex["plan_display"] as? [String: Any])?["short_name"] as? String, "Pro 100")
		let storedClient = try XCTUnwrap(clients.first { $0["client"] as? String == identified.client })
		let storedIdentity = try XCTUnwrap(storedClient["identity"] as? [String: Any])
		XCTAssertEqual(storedIdentity["email_masked"] as? String, email)
		XCTAssertFalse(String(decoding: bytes, as: UTF8.self).contains(organization))
	}

	func testNonBootstrapFullInstallsNewerQuota() async throws {
		let page = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let newer = try newerQuota(than: page, available: false)
		let quota = RecordingQuotaRefresher()
		await quota.setSubscription(newer)
		let c = DesktopRefreshCoordinator(host: ScriptedSnapshotRefresher(responses: [.snapshot(page)]), quotaRefresher: quota, snapshotStore: nil)
		await c.startInitialRefresh().value
		XCTAssertEqual(c.latestSnapshot, page.replacingSubscription(newer))
	}

	func testFirstServingInstallRejectsForeignSubscription() async throws {
		let page = try servingCoordinatorFixture(id: "first", full: true)
		let foreign = DesktopSubscriptionSnapshotV1(available: true, clients: [], projection: .value(.init(coreEpoch: 99, revision: 9, boot: "fixture", mono: 10)))
		let bad = DesktopServingSnapshotV2(header: page.header, payload: page.payload.replacingSubscription(foreign))
		let host = ControlledServingRefresher(restore: nil, partial: bad, final: bad)
		let c = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: widgetBatchNow)
		let task = c.startInitialRefresh()
		await host.waitUntilSuspended()
		host.resume()
		await task.value
		XCTAssertEqual(c.servingHeader, page.header)
		XCTAssertEqual(c.latestSnapshot, page.payload.replacingSubscription(.unavailable))
	}

	func testEqualStandaloneQuotaRetriesFailedWidgetWrite() async throws {
		let page = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let dir = storeDirectory()
		let permit = dir.appendingPathComponent("permit")
		let store = AppGroupSnapshotStore(directoryURL: dir, atomicReplace: { src, dest in
			guard FileManager.default.fileExists(atPath: permit.path) else { throw CacheReplacementError.failed }
			try FileManager.default.moveItem(at: src, to: dest)
		})
		let quota = RecordingQuotaRefresher()
		let c = DesktopRefreshCoordinator(host: ScriptedSnapshotRefresher(responses: [.snapshot(page)]), quotaRefresher: quota, snapshotStore: store)
		await c.startInitialRefresh().value
		guard case .failedBeforeCommit = c.widgetPublication else { return XCTFail("fixture must fail first write") }
		try Data().write(to: permit)
		await quota.setSubscription(page.data.subscription)
		await c.refreshQuotaAlertsOnly(manual: true)
		guard case .succeeded = c.widgetPublication else { return XCTFail("equal section did not repair Widget write") }
		XCTAssertEqual(try store.read().generatedAt, page.generatedAt)
		XCTAssertEqual(c.latestSnapshot, page)
	}

	func testReleaseDuringRunningFullOnlyPublishesChangedSection() async throws {
		for disabled in [true, false] { try await checkReleaseDuringRunningFullOnlyPublishesChangedSection(disabled: disabled) }
	}

	private func checkReleaseDuringRunningFullOnlyPublishesChangedSection(disabled: Bool) async throws {
		let first = try servingCoordinatorFixture(id: "first", full: false)
		let overlay = try servingCoordinatorFixture(id: "held-quota-overlay", full: false)
		let full = try servingCoordinatorFixture(id: "final", full: true)
		let newer = try newerQuota(than: overlay.payload, available: disabled, reading: !disabled)
		let held = DesktopServingSnapshotV2(header: overlay.header, payload: overlay.payload.replacingSubscription(newer))
		let host = ControlledServingRefresher(restore: nil, partial: first, final: full)
		let reader = ScriptedWidgetBatchReader([.failure(.timedOut)])
		let store = AppGroupSnapshotStore(directoryURL: storeDirectory())
		let c = DesktopRefreshCoordinator(host: host, snapshotStore: store,
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow), wallNow: widgetBatchNow)
		let task = c.startInitialRefresh()
		await host.waitUntilSuspended()
		let deadline = ContinuousClock.now.advanced(by: .seconds(3))
		while (try? store.read().subscription.recordsWithFigures.count) != 2, ContinuousClock.now < deadline { await Task.yield() }
		XCTAssertEqual(Set(try store.read().subscription.recordsWithFigures.keys), ["codex", "claude"])
		let prior = try WidgetQuotaBaseline(store)
		c.holdPublications()
		host.publish(held)
		// The publication callback queues its installation on MainActor.
		await Task { @MainActor in }.value
		XCTAssertEqual(c.servingHeader?.publicationID, "first")
		c.releasePublications()
		let written = ContinuousClock.now.advanced(by: .seconds(3))
		func readingOffWasPublished() -> Bool {
			let legacy = store.directoryURL.appendingPathComponent(AppGroupSnapshotStore.fileName)
			guard (try? store.read().subscription.reading) == false,
				let bytes = try? Data(contentsOf: legacy),
				let slot = try? JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: bytes) else { return false }
			return !slot.subscription.reading
		}
		while c.servingHeader != held.header || (disabled && !readingOffWasPublished()) {
			if ContinuousClock.now >= written { break }
			await Task.yield()
		}
		XCTAssertEqual(c.servingHeader, held.header)
		if disabled {
			XCTAssertEqual(c.latestSnapshot?.data.subscription, newer)
		} else {
			try assertAnonymousQuotaRetention(c.latestSnapshot?.data.subscription, from: first.payload.data.subscription)
		}
		try prior.check(store, disabled: disabled)
		let asks = await reader.deliveryAsks
		XCTAssertTrue(asks.isEmpty, "held release before full success must not recollect session scope")
		host.resume()
		await task.value
	}

	func testHeldServingReleaseKeepsNewerStandaloneSubscription() async throws {
		let partial = try servingCoordinatorFixture(id: "early", full: false)
		let full = try servingCoordinatorFixture(id: "held", full: true)
		let host = ControlledServingRefresher(restore: nil, partial: partial, final: full)
		let newer = try newerQuota(than: full.payload, available: true)
		let quota = SuspendingQuotaRefresher(alerts: [], subscription: newer)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: full.header.generatedAt))
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		await quota.waitUntilSuspended()
		for _ in 0..<100 where coordinator.latestSnapshot == nil { await Task.yield() }
		// Advance the serving baseline while the independent quota request
		// is suspended. It must publish before the full job returns.
		let intervening = try servingCoordinatorFixture(id: "intervening", full: false, sessionTotal: 91)
		host.publish(intervening)
		let installedBy = ContinuousClock.now.advanced(by: .seconds(2))
		while coordinator.servingHeader?.publicationID != "intervening", ContinuousClock.now < installedBy { await Task.yield() }
		coordinator.holdPublications()
		host.publish(full)
		await quota.resume()
		let mergedBy = ContinuousClock.now.advanced(by: .seconds(2))
		while coordinator.latestSnapshot?.data.subscription != newer, ContinuousClock.now < mergedBy { await Task.yield() }
		XCTAssertEqual(coordinator.latestSnapshot, intervening.payload.replacingSubscription(newer))
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "intervening")
		coordinator.releasePublications()
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "held")
		XCTAssertEqual(coordinator.latestSnapshot, full.payload.replacingSubscription(newer))
		XCTAssertEqual(coordinator.latestSnapshot?.data.sessions.available, true)
	}

	func testProjectionOrderingThroughServingInstallation() async throws {
		func publication(_ id: String, headerEpoch: Int64 = 1, keyEpoch: Int64 = 1, revision: Int64, mono: Int64,
		                 boot: String = "boot", legacy: Bool = false, nullProjection: Bool = false, available: Bool = true) throws -> DesktopServingSnapshotV2 {
			let page = try servingCoordinatorFixture(id: id, full: true, generationChanges: ["core_epoch": headerEpoch])
			let section = DesktopSubscriptionSnapshotV1(available: available, clients: [], projection: legacy ? .absent : nullProjection ? .null :
				.value(.init(coreEpoch: keyEpoch, revision: revision, boot: boot, mono: mono)))
			return .init(header: page.header, payload: page.payload.replacingSubscription(section))
		}
		let first = try publication("base", revision: 2, mono: 20)
		let nextEpoch = try publication("next", headerEpoch: 9, keyEpoch: 9, revision: 1, mono: 1)
		let host = ControlledServingRefresher(restore: nil, partial: first, final: nextEpoch)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: first.header.generatedAt))
		let c = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let task = c.startInitialRefresh()
		await host.waitUntilSuspended()
		var expected = first.payload.data.subscription
		for (candidate, wins) in [
			(try publication("older revision", revision: 1, mono: 90), false),
			(try publication("equal", revision: 2, mono: 20, available: false), false),
			(try publication("smaller mono", revision: 2, mono: 19), false),
			(try publication("larger mono", revision: 2, mono: 21), true),
			(try publication("other boot same revision", revision: 2, mono: 90, boot: "other"), false),
			(try publication("larger revision", revision: 3, mono: 1), true),
			(try publication("legacy", revision: 0, mono: 0, legacy: true), false),
			(try publication("null", revision: 0, mono: 0, nullProjection: true), false),
			(try publication("foreign", keyEpoch: 9, revision: 99, mono: 99), false)
		] {
			host.publish(candidate)
			let deadline = ContinuousClock.now.advanced(by: .seconds(2))
			while c.servingHeader?.publicationID != candidate.header.publicationID, ContinuousClock.now < deadline { await Task.yield() }
			XCTAssertEqual(c.servingHeader?.publicationID, candidate.header.publicationID)
			if wins { expected = candidate.payload.data.subscription }
			XCTAssertEqual(c.latestSnapshot?.data.subscription, expected, candidate.header.publicationID)
		}
		host.resume()
		await task.value
		XCTAssertEqual(c.latestSnapshot, nextEpoch.payload)
	}

	func testLateBootstrapQuotaMergePublishesTheFinalWidgetSnapshot() async throws {
		for disabled in [true, false] { try await checkLateBootstrapQuotaMergePublishesTheFinalWidgetSnapshot(disabled: disabled) }
	}

	private func checkLateBootstrapQuotaMergePublishesTheFinalWidgetSnapshot(disabled: Bool) async throws {
		let partial = try servingCoordinatorFixture(id: "quota-partial", full: false)
		let final = try servingCoordinatorFixture(id: "quota-full", full: true)
		let host = ControlledServingRefresher(restore: nil, partial: partial, final: final)
		let subscription = try newerQuota(than: final.payload, available: disabled, reading: !disabled)
		let quota = SuspendingQuotaRefresher(alerts: [], subscription: subscription)
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: store, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		await quota.waitUntilSuspended()
		host.resume()
		let noSummary = AppGroupSessionScopeSummarySetV1.unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)
		let baseline = AppGroupDesktopSnapshotV1(envelope: final.payload, sessionScopeSummary: noSummary)
		let clock = ContinuousClock()
		let deadline = clock.now.advanced(by: .seconds(3))
		func fullDataWerePublished() -> Bool {
			guard let written = try? store.read() else { return false }
			return written.replacingSubscription(baseline.subscription) == baseline
				&& Set(written.subscription.recordsWithFigures.keys) == ["codex", "claude"]
		}
		while !fullDataWerePublished(), clock.now < deadline {
			try await Task.sleep(for: .milliseconds(10))
		}
		let fullPublishedBeforeQuota = fullDataWerePublished()
		let prior = try WidgetQuotaBaseline(store)
		await quota.resume()
		await initial.value
		XCTAssertTrue(fullPublishedBeforeQuota, "the fixture must finish full publication before quota")
		if disabled {
			XCTAssertEqual(coordinator.latestSnapshot, final.payload.replacingSubscription(subscription))
		} else {
			XCTAssertEqual(coordinator.latestSnapshot?.replacingSubscription(final.payload.data.subscription), final.payload)
			try assertAnonymousQuotaRetention(coordinator.latestSnapshot?.data.subscription, from: final.payload.data.subscription)
		}
		try prior.check(store, disabled: disabled)
		if case .succeeded = coordinator.widgetPublication {} else { XCTFail("merged widget publication did not succeed") }
	}

	func testServingAcceptsKnownSchemasAndRejectsUnknownFutureSchema() throws {
		let supportedSchema = DesktopServingGenerationV2.maximumSupportedCoreSchema
		XCTAssertEqual(supportedSchema, 46)
		for schema in 35 ... supportedSchema {
			let snapshot = try servingCoordinatorFixture(id: "schema-\(schema)", full: true,
				generationChanges: ["core_schema": schema])
			XCTAssertEqual(snapshot.header.generation.coreSchema, schema)
		}
		XCTAssertThrowsError(try servingCoordinatorFixture(id: "future-schema", full: true,
			generationChanges: ["core_schema": supportedSchema + 1]))
		XCTAssertThrowsError(try servingCoordinatorFixture(id: "missing-schema", full: true,
			generationChanges: ["core_schema": 0]))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 31, current: 33))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 32, current: 33))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 33, current: 34))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 31, current: 34))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 33, current: 32))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 34, current: 33))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 34, current: 35))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 31, current: 35))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 30, current: 35))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 35, current: 34))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 35, current: 36))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 36, current: 35))
		for oldSchema in 31...36 {
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 37))
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 38))
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 39))
		}
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 37, current: 37))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 37, current: 38))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 38, current: 38))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 38, current: 37))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 37, current: 39))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 38, current: 39))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 39, current: 39))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 39, current: 38))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 40))
		for oldSchema in 31...39 {
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 40))
		}
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 39))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 41, current: 40))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 41))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 41, current: 41))
		for schema in 31...39 {
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: schema, current: 41))
		}
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 42, current: 41))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 41, current: 42))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 42, current: 42))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 42))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 43, current: 42))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 43, current: 43))
		for oldSchema in 31...42 {
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 43))
		}
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 44, current: 43))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 44, current: 44))
		for oldSchema in 31...43 {
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 44))
		}
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 45, current: 44))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 45, current: 45))
		for oldSchema in 31...44 {
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 45))
		}
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 46, current: 45))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 45, current: 46))
		XCTAssertTrue(DesktopServingGenerationV2.compatibleCoreSchema(stored: 46, current: 46))
		for oldSchema in 31...44 {
			XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: oldSchema, current: 46))
		}
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 47, current: 46))
		XCTAssertFalse(DesktopServingGenerationV2.compatibleCoreSchema(stored: 47, current: 47))
	}

	func testServingSchemaUpgradeRetainsOldFullUntilSuccessfulRetry() async throws {
		for (stored, current) in [(40, 41), (45, 46)] {
			let saved = try servingCoordinatorFixture(id: "saved-\(stored)", full: true,
				generationChanges: ["core_schema": stored], time: "09:00:00")
			let narrow = try servingCoordinatorFixture(id: "partial-\(current)", full: false,
				generationChanges: ["core_schema": current], freshness: "current")
			let next = try servingCoordinatorFixture(id: "full-\(current)", full: true,
				generationChanges: ["core_schema": current], freshness: "current")
			let host = ControlledServingRefresher(restore: saved, partial: narrow, final: nil)
			let now = try XCTUnwrap(DesktopTimestamp.date(from: next.header.generatedAt))
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
			let initial = coordinator.startInitialRefresh()
			await host.waitUntilSuspended()
			await Task.yield()
			XCTAssertEqual(coordinator.state, .refreshing(previous: saved.payload))
			XCTAssertEqual(coordinator.servingHeader, saved.header)
			host.resume()
			await initial.value
			XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
			XCTAssertEqual(coordinator.servingHeader, saved.header)
			XCTAssertEqual(coordinator.servingHeader?.freshness, "stale")
			if case .failed = coordinator.fullAttempt {} else { XCTFail("missing retry after failure") }
			if case let .degraded(previous, _) = coordinator.state { XCTAssertEqual(previous, saved.payload) }
			else { XCTFail("old publication cannot complete the refresh") }

			host.final = next
			let retry = Task { await coordinator.requestExplicitManualRefresh() }
			await host.waitUntilSuspended()
			XCTAssertEqual(coordinator.state, .refreshing(previous: saved.payload))
			host.resume()
			await retry.value
			XCTAssertEqual(coordinator.servingHeader, next.header)
			XCTAssertEqual(coordinator.state, .ready(next.payload))
			if case .succeeded = coordinator.fullAttempt {} else { XCTFail("full \(current) did not complete the retry") }
		}
	}

	func testServingSchemaNarrowTerminalCannotClaimSuccessForOldFull() async throws {
		let saved = try servingCoordinatorFixture(id: "saved", full: true, generationChanges: ["core_schema": 40])
		let narrow = try servingCoordinatorFixture(id: "partial", full: false, generationChanges: ["core_schema": 41])
		let host = ControlledServingRefresher(restore: saved, partial: narrow, final: narrow)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: narrow.header.generatedAt))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader, saved.header)
		XCTAssertEqual(coordinator.state, .degraded(previous: saved.payload, issue: .unavailable))
		if case .failed = coordinator.fullAttempt {} else { XCTFail("reported retained 40 as a successful 41") }
	}

	func testServingSchemaUpgradeInvalidationAndFirstFailure() async throws {
		for change in [["core_epoch": 3], ["session_epoch": 3]] {
			var generation = change
			generation["core_schema"] = 41
			try await assertServingIdentityChange(generationChanges: generation, savedSchema: 40)
		}
		try await assertServingIdentityChange(generationChanges: ["state_identity": "other", "core_schema": 41], savedSchema: 40)
		try await assertServingIdentityChange(generationChanges: ["core_schema": 41], savedSchema: 39)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		for usable in [true, false] {
			let first = try servingCoordinatorFixture(id: "first-41", full: false, generationChanges: ["core_schema": 41],
				day: usable ? "2026-08-13" : "2026-08-12", nextDay: usable ? "2026-08-14" : "2026-08-13")
			let host = ControlledServingRefresher(restore: nil, partial: first, final: nil)
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
			let initial = coordinator.startInitialRefresh()
			await host.waitUntilSuspended()
			for _ in 0..<100 where usable && coordinator.latestSnapshot == nil { await Task.yield() }
			let expected = usable ? first.payload : nil
			XCTAssertEqual(coordinator.state, .refreshing(previous: expected))
			host.resume()
			await initial.value
			XCTAssertEqual(coordinator.servingHeader, usable ? first.header : nil)
			XCTAssertEqual(coordinator.latestSnapshot, expected)
			if case let .degraded(previous, _) = coordinator.state { XCTAssertEqual(previous, expected) }
			else { XCTFail("failed initial bootstrap claimed ready") }
		}
	}

	func testServingSchemaUpgradeBypassesHoldsAndDropsQueued40() async throws {
		let first = try servingCoordinatorFixture(id: "first-40", full: true, generationChanges: ["core_schema": 40])
		let held = try servingCoordinatorFixture(id: "held-40", full: true, generationChanges: ["core_schema": 40])
		let next = try servingCoordinatorFixture(id: "new-41", full: true,
			generationChanges: ["core_schema": 41], freshness: "current")
		let host = ControlledServingRefresher(restore: first, partial: first, final: next, publishesFinal: false)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: first.header.generatedAt))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		coordinator.holdPublications()
		host.publish(held)
		await Task.yield()
		XCTAssertEqual(coordinator.servingHeader, first.header)
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader, next.header, "cross-schema publication was held")
		coordinator.releasePublications()
		XCTAssertEqual(coordinator.servingHeader, next.header, "release rolled back to 40")
	}

	func testServingSchemaLateFullRestoreCannotDisplaceInstalled41() async throws {
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		let partial = try servingCoordinatorFixture(id: "partial-41", full: false,
			generationChanges: ["core_schema": 41], freshness: "current")
		for schema in [40, 41] {
			let saved = try servingCoordinatorFixture(id: "saved-\(schema)", full: true, generationChanges: ["core_schema": schema])
			let host = HeldRestoreRefresher(restore: saved, bootstrap: partial)
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now },
				restoreFirstFallback: .milliseconds(10))
			await coordinator.startInitialRefresh().value
			XCTAssertEqual(coordinator.servingHeader, partial.header)
			host.releaseRestore()
			for _ in 0..<100 where !host.events.contains("restored") { await Task.yield() }
			XCTAssertTrue(host.events.contains("restored"))
			let expected = schema == 40 ? partial : saved
			XCTAssertEqual(coordinator.servingHeader, expected.header)
			XCTAssertEqual(coordinator.latestSnapshot, expected.payload)
		}
	}

	func testServingPartialPublicationDoesNotWaitForQuotaOrGlobalTerminal() async throws {
		let partial = try servingCoordinatorFixture(id: "first-partial", full: false, quotaUnavailable: true)
		let final = try servingCoordinatorFixture(id: "final-full", full: true, quotaUnavailable: true)
		let host = ControlledServingRefresher(restore: nil, partial: partial, final: final)
		let quota = SuspendingQuotaRefresher(alerts: [])
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		await quota.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.latestSnapshot == nil { await Task.yield() }
		XCTAssertEqual(coordinator.latestSnapshot, partial.payload)
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "first-partial")
		XCTAssertEqual(host.legacyCalls, 0)
		if case .running = coordinator.fullAttempt {} else { XCTFail("partial publication ended the finite job") }
		host.resume()
		await quota.resume()
		await initial.value
		XCTAssertEqual(coordinator.latestSnapshot, final.payload)
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "final-full")
	}

	// Observation invalidates readers on every assignment; installing the same
	// publication again must not, or the open popover lays out again for nothing.
	func testReinstallingTheSamePublicationDoesNotInvalidateReaders() async throws {
		let published = try servingCoordinatorFixture(id: "same-full", full: true)
		let host = ControlledServingRefresher(restore: nil, partial: published, final: published)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.latestSnapshot == nil { await Task.yield() }
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "same-full")
		final class Flag: @unchecked Sendable { var changed = false }
		let flag = Flag()
		withObservationTracking {
			_ = coordinator.latestSnapshot
			_ = coordinator.servingHeader
		} onChange: { flag.changed = true }
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.latestSnapshot, published.payload)
		XCTAssertFalse(flag.changed, "an equal publication must not invalidate its readers")
	}

	// While the surface draws its first frame after opening, a publication of
	// the same identity waits and is installed on release, not dropped.
	func testHeldPublicationIsInstalledOnRelease() async throws {
		let first = try servingCoordinatorFixture(id: "first-partial", full: false)
		let final = try servingCoordinatorFixture(id: "final-full", full: true)
		let host = ControlledServingRefresher(restore: nil, partial: first, final: final)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.latestSnapshot == nil { await Task.yield() }
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "first-partial")
		coordinator.holdPublications()
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "first-partial", "a held publication is not shown yet")
		coordinator.holdPublications()
		coordinator.releasePublications()
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "first-partial", "another hold is still open")
		coordinator.releasePublications()
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "final-full")
		XCTAssertEqual(coordinator.latestSnapshot, final.payload)
		if case .ready(let shown) = coordinator.state { XCTAssertEqual(shown, final.payload) } else { XCTFail("released publication not ready") }
	}

	// An identity change is never held: the old identity must not stay visible.
	func testIdentityChangeIsNotHeld() async throws {
		let first = try servingCoordinatorFixture(id: "first-full", full: true)
		let other = try servingCoordinatorFixture(id: "other-epoch", full: true, generationChanges: ["core_epoch": 99])
		let host = ControlledServingRefresher(restore: nil, partial: first, final: other)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.latestSnapshot == nil { await Task.yield() }
		coordinator.holdPublications()
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "other-epoch")
		coordinator.releasePublications()
	}

	// SP-SOP-R1-F1: a same-identity publication held before an identity change
	// must not come back on release.
	func testHeldPublicationIsDiscardedByAnIdentityChange() async throws {
		try await assertHeldPublicationDiscarded(generationChanges: ["core_epoch": 99], expected: "replacement")
	}

	func testHeldPublicationIsDiscardedByACoreSchemaChangeUnderNestedHolds() async throws {
		try await assertHeldPublicationDiscarded(generationChanges: ["core_schema": 30], nestedHolds: 2, expected: "replacement")
	}

	func testHeldPublicationIsDiscardedByAnUnusableIdentityChange() async throws {
		try await assertHeldPublicationDiscarded(generationChanges: ["state_identity": "other-state"],
			replacementDay: ("2026-08-12", "2026-08-13"), expected: nil)
	}

	private func assertHeldPublicationDiscarded(generationChanges: [String: Any], nestedHolds: Int = 1,
		replacementDay: (String, String) = ("2026-08-13", "2026-08-14"), expected: String?) async throws {
		let first = try servingCoordinatorFixture(id: "first-full", full: true)
		let held = try servingCoordinatorFixture(id: "held-full", full: true, generationChanges: ["usage_revision": 5])
		let replacement = try servingCoordinatorFixture(id: "replacement", full: true, generationChanges: generationChanges,
			day: replacementDay.0, nextDay: replacementDay.1)
		let host = ControlledServingRefresher(restore: nil, partial: first, final: replacement, publishesFinal: false)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.latestSnapshot == nil { await Task.yield() }
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "first-full")
		for _ in 0 ..< nestedHolds { coordinator.holdPublications() }
		host.publish(held)
		for _ in 0 ..< 40 { await Task.yield() }
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "first-full", "same identity is held")
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader?.publicationID, expected)
		for _ in 0 ..< nestedHolds { coordinator.releasePublications() }
		XCTAssertEqual(coordinator.servingHeader?.publicationID, expected, "release must not restore the old identity")
		if expected == nil { XCTAssertNil(coordinator.latestSnapshot) }
		else { XCTAssertEqual(coordinator.latestSnapshot, replacement.payload) }
	}

	func testServingRestoreSurvivesNarrowPartialAndFailedUpdate() async throws {
		let saved = try servingCoordinatorFixture(id: "saved-full", full: true)
		let partial = try servingCoordinatorFixture(id: "first-partial", full: false,
			generationChanges: ["usage_revision": 5, "session_revision": 6])
		let host = ControlledServingRefresher(restore: saved, partial: partial, final: nil)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.servingHeader?.publicationID != "saved-full" { await Task.yield() }
		XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "saved-full")
		if case let .degraded(previous, _) = coordinator.state { XCTAssertEqual(previous, saved.payload) }
		else { XCTFail("failed publication claimed ready") }
	}

	func testServingCoreEpochChangeReplacesFullViewBeforeFailedUpdate() async throws {
		try await assertServingIdentityChange(generationChanges: ["core_epoch": 2])
	}

	func testServingDerivedOnlySchemaUpgradeKeepsFullViewDuringPartialUpdate() async throws {
		let saved = try servingCoordinatorFixture(id: "schema31-full", full: true)
		let partial = try servingCoordinatorFixture(id: "schema32-partial", full: false,
			generationChanges: ["core_schema": 32, "usage_revision": 5])
		let host = ControlledServingRefresher(restore: saved, partial: partial, final: nil)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.servingHeader?.publicationID != "schema31-full" { await Task.yield() }
		XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "schema31-full")
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "schema31-full")
	}

	func testServingSessionEpochChangeReplacesFullViewBeforeFailedUpdate() async throws {
		try await assertServingIdentityChange(generationChanges: ["session_epoch": 3])
	}

	func testServingStateIdentityChangeReplacesFullViewBeforeFailedUpdate() async throws {
		try await assertServingIdentityChange(generationChanges: ["state_identity": "replacement-state"])
	}

	func testServingSchemaChangeReplacesFullViewBeforeFailedUpdate() async throws {
		try await assertServingIdentityChange(generationChanges: ["core_schema": 30])
	}

	func testServingUnusableNewIdentityClearsFullViewBeforeFailedUpdate() async throws {
		try await assertServingIdentityChange(generationChanges: ["core_epoch": 2], currentDay: false)
	}

	func testServingUnusableNewIdentityNormalReturnFinishesWithoutPublicationCallback() async throws {
		try await assertUnusableServingNormalReturn(publishesFinal: false, waitsForQuota: false)
	}

	func testServingUnusableNewIdentityNormalReturnFinishesWithQuota() async throws {
		try await assertUnusableServingNormalReturn(publishesFinal: true, waitsForQuota: true)
	}

	private func assertUnusableServingNormalReturn(publishesFinal: Bool, waitsForQuota: Bool) async throws {
		let saved = try servingCoordinatorFixture(id: "saved-full", full: true)
		let replacement = try servingCoordinatorFixture(id: "next-day-partial", full: false,
			generationChanges: ["core_epoch": 2], day: "2026-08-14", nextDay: "2026-08-15")
		let host = ControlledServingRefresher(restore: nil, partial: saved, final: replacement, publishesFinal: publishesFinal)
		let quota = waitsForQuota ? SuspendingQuotaRefresher(alerts: []) : nil
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil, wallNow: { now })
		var terminalCalls = 0
		coordinator.setFullAttemptTerminalHandler { terminalCalls += 1 }
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		if let quota { await quota.waitUntilSuspended() }
		for _ in 0 ..< 100 where coordinator.servingHeader != saved.header { await Task.yield() }
		XCTAssertEqual(coordinator.servingHeader, saved.header)
		XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
		host.resume()
		if let quota {
			for _ in 0 ..< 100 {
				if case .failed = coordinator.fullAttempt { break }
				await Task.yield()
			}
			XCTAssertEqual(coordinator.state, .degraded(previous: nil, issue: .unavailable))
			XCTAssertEqual(terminalCalls, 0, "quota is still suspended")
			await quota.resume()
		}
		await initial.value
		XCTAssertNil(coordinator.servingHeader)
		XCTAssertNil(coordinator.latestSnapshot)
		XCTAssertNil(coordinator.scanProgress)
		XCTAssertEqual(coordinator.state, .degraded(previous: nil, issue: .unavailable))
		if case let .failed(_, issue, _) = coordinator.fullAttempt { XCTAssertEqual(issue, .unavailable) }
		else { XCTFail("normal bootstrap return left the finite job without a failed terminal outcome") }
		XCTAssertEqual(terminalCalls, 1)
		XCTAssertEqual(host.legacyCalls, 0)
	}

	private func assertServingIdentityChange(generationChanges: [String: Any], currentDay: Bool = true, savedSchema: Int = 31) async throws {
		let saved = try servingCoordinatorFixture(id: "saved-full", full: true, generationChanges: ["core_schema": savedSchema])
		let replacement = try servingCoordinatorFixture(id: "replacement-partial", full: false,
			generationChanges: generationChanges, day: currentDay ? "2026-08-13" : "2026-08-14",
			nextDay: currentDay ? "2026-08-14" : "2026-08-15")
		let host = ControlledServingRefresher(restore: nil, partial: saved, final: nil)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 100 where coordinator.servingHeader?.publicationID != "saved-full" { await Task.yield() }
		XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
		XCTAssertEqual(coordinator.servingHeader, saved.header)

		host.publish(replacement)
		let expectedHeader = currentDay ? replacement.header : nil
		let expectedPayload = currentDay ? replacement.payload : nil
		for _ in 0 ..< 100 where coordinator.servingHeader != expectedHeader { await Task.yield() }
		XCTAssertEqual(coordinator.servingHeader, expectedHeader)
		XCTAssertEqual(coordinator.latestSnapshot, expectedPayload)
		XCTAssertEqual(coordinator.state, .refreshing(previous: expectedPayload))
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader, expectedHeader)
		XCTAssertEqual(coordinator.latestSnapshot, expectedPayload)
		if case let .degraded(previous, _) = coordinator.state { XCTAssertEqual(previous, expectedPayload) }
		else { XCTFail("failed publication claimed ready") }
		XCTAssertEqual(host.legacyCalls, 0)
	}

	func testServingWindowUsesCalendarAcrossDSTAndRejectsTomorrow() throws {
		let original = try servingCoordinatorFixture(id: "window", full: true)
		var body = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? [String: Any])
		var header = try XCTUnwrap(body["header"] as? [String: Any])
		header["timezone"] = "America/New_York"
		header["window_start"] = "2026-11-01T04:00:00Z"
		header["window_end"] = "2026-11-02T05:00:00Z"
		header["generated_at"] = "2026-11-01T16:00:00Z"
		body["header"] = header
		var payload = try XCTUnwrap(body["payload"] as? [String: Any])
		var data = try XCTUnwrap(payload["data"] as? [String: Any])
		payload["generated_at"] = "2026-11-01T16:00:00Z"
		data["generated_at"] = "2026-11-01T16:00:00Z"
		payload["data"] = data; body["payload"] = payload
		let decoded = try decodeDesktopServingSnapshotV2(JSONSerialization.data(withJSONObject: body))
		let clock = ISO8601DateFormatter()
		XCTAssertTrue(decoded.header.matchesCurrentDay(now: clock.date(from: "2026-11-01T16:00:00Z")!))
		XCTAssertFalse(decoded.header.matchesCurrentDay(now: clock.date(from: "2026-11-02T16:00:00Z")!))
	}

	func testWaitingProgressKeepsInventoryTotalUnknown() {
		XCTAssertNil(DesktopScanProgress.waiting.usage.total)
		XCTAssertNil(DesktopScanProgress.waiting.session.total)
	}

	func testRefreshPublishesLiveProgressAndKeepsPreviousSnapshotUntilSuccess() async throws {
		let previous = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let next = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		let host = ProgressingSnapshotRefresher(initial: previous, next: next)
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		await coordinator.startInitialRefresh().value

		let refresh = Task { await coordinator.refresh() }
		await host.waitUntilSuspended()
		await Task.yield()
		XCTAssertEqual(coordinator.latestSnapshot, previous)
		XCTAssertEqual(coordinator.scanProgress?.stage, .importing)
		XCTAssertEqual(coordinator.scanProgress?.usage.committed, 3)
		if case let .refreshing(retained) = coordinator.state {
			XCTAssertEqual(retained, previous)
		} else {
			XCTFail("expected refreshing state")
		}

		host.resume()
		await refresh.value
		XCTAssertEqual(coordinator.latestSnapshot, next.replacingSubscription(previous.data.subscription))
		XCTAssertNil(coordinator.scanProgress)
	}

	func testInitialRefreshPublishesMemoryAndAppGroupProjection() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let quotaRefresher = RecordingQuotaRefresher()
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			quotaRefresher: quotaRefresher,
			snapshotStore: store
		)

		await coordinator.startInitialRefresh().value

		XCTAssertEqual(coordinator.state, .ready(complete))
		XCTAssertEqual(coordinator.latestSnapshot, complete)
		XCTAssertEqual(try store.read(), AppGroupDesktopSnapshotV1(
			envelope: complete,
			sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)
		))
		let quotaCalls = await quotaRefresher.recordedManualValues()
		XCTAssertEqual(quotaCalls, [false])
	}

	// Codex PR #5 tenth review, P1: quota alert evaluation must be runnable
	// on its own, independent of the full desktop snapshot refresh -- so a
	// caller can schedule it on a cadence that does not also force a
	// session/usage rescan. `responses: []` makes the host throw if
	// `refreshQuotaAlertsOnly` ever touches it, proving it does not.
	func testRefreshQuotaAlertsOnlyDeliversAlertsWithoutTouchingTheSnapshot() async throws {
		let posted = DesktopQuotaAlertV1(id: "qa1.posted", kind: .threshold, client: "codex", windowMinutes: 300, usedPercent: 80, threshold: 75)
		let quotaRefresher = RecordingQuotaRefresher(alerts: [posted])
		let deliverer = RecordingAlertDeliverer(accepts: ["qa1.posted"])
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: []),
			quotaRefresher: quotaRefresher,
			alertDeliverer: deliverer,
			snapshotStore: nil
		)

		await coordinator.refreshQuotaAlertsOnly(manual: false)

		let quotaCalls = await quotaRefresher.recordedManualValues()
		XCTAssertEqual(quotaCalls, [false])
		let acknowledgements = await quotaRefresher.recordedAcknowledgements()
		XCTAssertEqual(acknowledgements, [["qa1.posted"]])
		XCTAssertNil(coordinator.latestSnapshot, "must not have touched the full snapshot refresh")
		XCTAssertEqual(coordinator.state, .uninitialized)
	}

	// Codex PR #5 twelfth review, P2: when the full snapshot refresh's own
	// separate, opt-in-and-off-by-default preference never runs,
	// refreshQuotaAlertsOnly is the only recurring caller into the quota
	// probe -- so it must also publish the fresher figures that probe just
	// persisted, without rerunning the expensive session/usage scan.
	func testRefreshQuotaAlertsOnlySplicesFreshSubscriptionIntoTheRetainedSnapshot() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let quotaRefresher = RecordingQuotaRefresher()
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			quotaRefresher: quotaRefresher,
			snapshotStore: store
		)
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(coordinator.latestSnapshot, complete)

		let freshSubscription = try newerQuota(than: complete, available: true)
		await quotaRefresher.setSubscription(freshSubscription)
		await coordinator.refreshQuotaAlertsOnly(manual: false)

		XCTAssertEqual(coordinator.latestSnapshot?.data.subscription, freshSubscription)
		XCTAssertEqual(coordinator.latestSnapshot?.data.usage, complete.data.usage, "the session/usage scan must not be rerun")
		XCTAssertEqual(coordinator.state, .ready(try XCTUnwrap(coordinator.latestSnapshot)))
		XCTAssertEqual(try store.read().subscription, AppGroupSubscriptionV1(freshSubscription), "the App Group projection widgets read must also carry the fresher figures")
	}

	func testAutomaticTriggersStayPeriodicAndOnlyButtonGrantsExplicitQuota() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let triggers: [DesktopFullRefreshTrigger] = [.startup, .wake, .sourceChange, .periodic, .keyboardRefresh, .manual, .providerSwitch]
		let quota = RecordingQuotaRefresher()
		let host = ScriptedSnapshotRefresher(responses: Array(repeating: .snapshot(snapshot), count: triggers.count + 1))
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		for (index, trigger) in triggers.enumerated() {
			await clock.advance(to: index * 60)?.value
			await coordinator.requestFullRefresh(trigger: trigger)
		}
		await coordinator.requestExplicitManualRefresh()
		let calls = await quota.calls
		XCTAssertEqual(calls, [.periodic, .periodic, .periodic, .periodic, .legacy, .legacy, .legacy, .explicit])
	}

	func testHelperRepliesAndPendingResponseDoNotReplayQuotaRequests() async throws {
		let page = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		for situation in QuotaAdmissionReply.allCases {
			let directory = storeDirectory()
			let bundle = try makeEmbeddedHelperBundle(in: directory)
			let process = QuotaAdmissionReplyProcess(situation: situation)
			let home = directory.resolvingSymlinksInPath()
			let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": home.path],
				ownershipSession: NativeOwnershipSession(accountHome: { home }))
			let host = ScriptedSnapshotRefresher(responses: [.snapshot(page)])
			let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: runner, snapshotStore: nil)
			defer { coordinator.stopAppWork() }
			let action = Task {
				if situation == .periodicSkip {
					await coordinator.requestQuotaRefresh(manual: false)
				} else {
					await coordinator.requestExplicitManualRefresh()
				}
			}
			if situation == .rootWait {
				let deadline = ContinuousClock.now + .seconds(3)
				while !(await process.isWaiting), ContinuousClock.now < deadline {
					try? await Task.sleep(for: .milliseconds(5))
				}
				let waiting = await process.isWaiting
				let before = await process.calls
				XCTAssertTrue(waiting)
				XCTAssertEqual(before.map(\.command), ["quota-refresh"])
				XCTAssertEqual(host.callCount, 0)
				await process.release()
			}
			await action.value
			let calls = await process.calls
			XCTAssertEqual(calls.map(\.command), ["quota-refresh", "quota-snapshot"])
			XCTAssertEqual(calls.first?.flag, situation == .periodicSkip ? nil : "--manual")
			XCTAssertNotNil(calls.first?.action)
			XCTAssertNil(calls.last?.action)
			XCTAssertEqual(host.callCount, situation == .periodicSkip ? 0 : 1)
		}
	}

	func testUserRefreshRequestsManualQuotaBeforeReadingTheSnapshot() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let quotaRefresher = RecordingQuotaRefresher()
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			quotaRefresher: quotaRefresher,
			snapshotStore: nil
		)

		await coordinator.refresh()

		let quotaCalls = await quotaRefresher.recordedManualValues()
		XCTAssertEqual(quotaCalls, [true])
		XCTAssertEqual(coordinator.latestSnapshot, complete)
	}

	func testProviderSwitchDuringFullRefreshCreatesExactlyOneFollowUp() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let second = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		let host = ControlledSnapshotRefresher(responses: [first, second])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)

		let initial = Task { await coordinator.requestFullRefresh(trigger: .manual) }
		await host.waitForCall(1)
		let passiveJoin = Task { await coordinator.requestFullRefresh(trigger: .periodic) }
		let providerFollowUp = Task { await coordinator.requestFullRefresh(trigger: .providerSwitch) }
		for _ in 0..<20 { await Task.yield() }
		host.resumeCall(1)
		for _ in 0..<200 where host.callCount < 2 { await Task.yield() }
		XCTAssertEqual(host.callCount, 2)
		guard host.callCount == 2 else {
			coordinator.stopAppWork()
			await initial.value
			await passiveJoin.value
			await providerFollowUp.value
			return
		}
		host.resumeCall(2)
		await initial.value
		await passiveJoin.value
		await providerFollowUp.value

		XCTAssertEqual(host.callCount, 2)
		XCTAssertEqual(coordinator.latestSnapshot, second.replacingSubscription(first.data.subscription))
	}

	func testExplicitRequestsDuringAnAutomaticRoundCoalesceIntoOneImmediateFollowUp() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		for trigger in [DesktopFullRefreshTrigger.manual, .providerSwitch] {
			let host = ControlledSnapshotRefresher(responses: [snapshot], failures: [1])
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
			let clock = RefreshTestClock(coordinator)
			var finished = 0
			let initial = Task {
				await coordinator.requestFullRefresh(trigger: .startup)
				finished += 1
			}
			await host.waitForCall(1)
			coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
			let requests = (0..<3).map { _ in
				Task {
					await coordinator.requestFullRefresh(trigger: trigger)
					finished += 1
				}
			}
			for _ in 0..<20 { await Task.yield() }
			XCTAssertEqual(host.callCount, 1, "an explicit action must not run a parallel scan")
			XCTAssertEqual(finished, 0)
			host.resumeCall(1)
			for _ in 0..<200 where host.callCount < 2 { await Task.yield() }
			XCTAssertEqual(host.callCount, 2, "\(trigger) must cause an immediate follow-up after the failure")
			XCTAssertNil(clock.scheduledSecond)
			if host.callCount == 2 {
				XCTAssertEqual(finished, 0, "callers await the immediate follow-up")
				host.resumeCall(2)
				for _ in 0..<200 where finished < 4 { await Task.yield() }
				XCTAssertEqual(finished, 4)
				XCTAssertEqual(host.callCount, 2)
				XCTAssertEqual(coordinator.latestSnapshot, snapshot)
			}
			coordinator.stopAppWork()
			host.resumeCall(3)
			await initial.value
			for request in requests { await request.value }
		}
	}

	func testManualThenProviderSwitchShareOneRoundThatStartsAfterTheSwitch() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let second = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		var switchCompleted = false
		var switchCompleteAtStart: [Bool] = []
		let host = ControlledSnapshotRefresher(responses: [first, second], onStart: {
			switchCompleteAtStart.append(switchCompleted)
		})
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let transport = CompletingRefreshTestSwitch { switchCompleted = true }
		let switcher = SwitchController(transport: transport, refreshCoordinator: coordinator)
		let target = ProviderSwitchTarget(client: "codex", provider: "provider-after-switch", credential: nil, viaWrapper: false)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)

		let manual = Task { await coordinator.requestFullRefresh(trigger: .manual) }
		for _ in 0..<20 { await Task.yield() }
		XCTAssertTrue(switcher.start(target))
		for _ in 0..<1000 where switcher.state != .succeeded(target) { await Task.yield() }
		XCTAssertEqual(switcher.state, .succeeded(target))
		XCTAssertEqual(switchCompleteAtStart, [false], "no round starts while the original scan is active")
		host.resumeCall(1)
		for _ in 0..<200 where host.callCount < 2 { await Task.yield() }
		XCTAssertEqual(switchCompleteAtStart, [false, true], "the single follow-up starts after the switch transport completes")
		if host.callCount == 2 {
			XCTAssertEqual(coordinator.latestSnapshot, first)
			host.resumeCall(2)
			await initial.value
			await manual.value
			XCTAssertEqual(coordinator.latestSnapshot, second.replacingSubscription(first.data.subscription))
			XCTAssertEqual(host.callCount, 2)
		}
		coordinator.stopAppWork()
		await initial.value
		await manual.value
	}

	func testProviderSwitchBypassesBackoffAndSourceCooldown() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		for first in [ScriptedSnapshotRefresher.Response.helperFailure(.nonZeroExit(1)), .snapshot(snapshot)] {
			let host = ScriptedSnapshotRefresher(responses: [first, .snapshot(snapshot)])
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
			let clock = RefreshTestClock(coordinator)
			await coordinator.requestFullRefresh(trigger: .startup)
			coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
			XCTAssertEqual(clock.scheduledSecond, 30)

			var completed = false
			let switched = Task {
				await coordinator.requestFullRefresh(trigger: .providerSwitch)
				completed = true
			}
			for _ in 0..<100 where !completed { await Task.yield() }
			XCTAssertTrue(completed, "the switch refresh finishes without advancing the automatic clock")
			XCTAssertEqual(host.callCount, 2)
			XCTAssertNil(clock.scheduledSecond)
			XCTAssertEqual(coordinator.latestSnapshot, snapshot)
			coordinator.stopAppWork()
			await switched.value
		}
	}

	func testSourceBurstDuringScanCreatesOneFollowUpAndRetainsPublishedValue() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let second = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		let host = ControlledSnapshotRefresher(responses: [first, second])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .sourceChange) }
		await host.waitForCall(1)
		for _ in 0..<8 { coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true) }
		host.resumeCall(1)
		await initial.value
		XCTAssertEqual(host.callCount, 1)
		let followUp = try XCTUnwrap(clock.advance(to: 30))
		await host.waitForCall(2)
		XCTAssertEqual(coordinator.latestSnapshot, first)
		host.resumeCall(2)
		await followUp.value
		XCTAssertEqual(host.callCount, 2)
		XCTAssertEqual(coordinator.latestSnapshot, second.replacingSubscription(first.data.subscription))
	}

	func testWakeDuringScanLeavesOneFollowUpMergedWithSourceEvents() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let second = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		let host = ControlledSnapshotRefresher(responses: [first, second])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true)
		for _ in 0..<4 { coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true) }
		host.resumeCall(1)
		await initial.value
		XCTAssertEqual(host.callCount, 1)
		let followUp = try XCTUnwrap(clock.advance(to: 30))
		await host.waitForCall(2)
		XCTAssertEqual(host.callCount, 2, "no third update is queued behind the merged follow-up")
		host.resumeCall(2)
		await followUp.value
		XCTAssertEqual(host.callCount, 2, "the wake and the source burst share one follow-up")
		XCTAssertEqual(coordinator.latestSnapshot, second.replacingSubscription(first.data.subscription))
	}

	func testWakeAloneDuringScanStillGetsItsReconciliation() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let second = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		let host = ControlledSnapshotRefresher(responses: [first, second])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		let wake = Task { await coordinator.requestFullRefresh(trigger: .wake) }
		for _ in 0..<50 { await Task.yield() }
		host.resumeCall(1)
		// Bounded: a dropped wake leaves no second call, and must fail, not hang.
		let deadline = ContinuousClock.now + .seconds(2)
		while host.callCount < 2 && ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
		XCTAssertEqual(host.callCount, 2, "a wake during a running update is not dropped")
		guard host.callCount == 2 else { return }
		host.resumeCall(2)
		await initial.value
		await wake.value
	}

	func testWakeDuringScanQueuesOneFollowUpWhilePeriodicAndStartupOnlyJoin() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		for sendsWake in [false, true] {
			let host = ControlledSnapshotRefresher(responses: [first, first])
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
			let clock = RefreshTestClock(coordinator)
			let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
			await host.waitForCall(1)
			if sendsWake {
				for _ in 0..<4 { coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true) }
			}
			var completed = 0
			let joiners = [DesktopFullRefreshTrigger.periodic, .startup].map { trigger in
				Task {
					await coordinator.requestFullRefresh(trigger: trigger)
					completed += 1
				}
			}
			for _ in 0..<20 { await Task.yield() }
			XCTAssertEqual(completed, 0)
			XCTAssertEqual(host.callCount, 1)
			host.resumeCall(1)
			if sendsWake {
				for _ in 0..<200 where host.callCount < 2 { await Task.yield() }
				XCTAssertEqual(host.callCount, 2)
				XCTAssertEqual(completed, 0, "joiners wait through the immediate wake follow-up")
				host.resumeCall(2)
			}
			for _ in 0..<200 where completed < 2 { await Task.yield() }
			XCTAssertEqual(completed, 2)
			XCTAssertEqual(host.callCount, sendsWake ? 2 : 1)
			XCTAssertNil(clock.advance(to: 30))
			coordinator.stopAppWork()
			host.resumeCall(2)
			await initial.value
			for joiner in joiners { await joiner.value }
		}
	}

	func testWakeFollowUpRemainsPendingThroughFailureBackoff() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [first], failures: [1])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		for _ in 0..<4 { coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true) }
		host.resumeCall(1)
		await initial.value
		XCTAssertEqual(clock.scheduledSecond, 30)
		XCTAssertNil(clock.advance(to: 29))
		XCTAssertEqual(host.callCount, 1)
		let followUp = try XCTUnwrap(clock.advance(to: 30))
		await host.waitForCall(2)
		host.resumeCall(2)
		await followUp.value
		XCTAssertEqual(host.callCount, 2)
		XCTAssertEqual(coordinator.latestSnapshot, first)
	}

	func testQuotaRequestAfterTheQuotaPhaseSettlesIndependentlyOfFollowUpScan() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [first, first])
		let quota = SequencedQuotaRefresher()
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		// The legacy host reaches the scan only after the full round's quota phase.
		await host.waitForCall(1)
		var quotaReturned = false
		let manualQuota = Task {
			await coordinator.requestQuotaRefresh(manual: true)
			quotaReturned = true
		}
		coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true)
		await quota.waitForSecondOperation()
		let priorities = await quota.manualValues
		XCTAssertEqual(priorities, [false, true])
		XCTAssertFalse(quotaReturned)
		XCTAssertEqual(host.callCount, 1)
		await quota.resumeSecondOperation()
		await manualQuota.value
		XCTAssertTrue(quotaReturned)
		host.resumeCall(1)
		await host.waitForCall(2)
		host.resumeCall(2)
		await initial.value
		let finalPriorities = await quota.manualValues
		XCTAssertEqual(finalPriorities, [false, true, false])
	}

	func testStopAppWorkDropsQueuedFollowUpSoQuitStartsNoNewUpdate() async throws {
		let first = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let second = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-empty-client.json"))
		let host = ControlledSnapshotRefresher(responses: [first, second])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		let source = Task { await coordinator.requestFullRefresh(trigger: .sourceChange) }
		for _ in 0..<50 { await Task.yield() }
		coordinator.stopAppWork()
		host.resumeCall(1)
		await initial.value
		await source.value
		for _ in 0..<50 { await Task.yield() }
		XCTAssertEqual(host.callCount, 1, "quit leaves no follow-up update behind")
	}

	func testAutomaticRefreshBackoffDoublesAndCapsAtFifteenMinutes() async throws {
		let delays = [30, 60, 120, 240, 480, 900, 900]
		let host = ScriptedSnapshotRefresher(responses: Array(repeating: .helperFailure(.nonZeroExit(1)), count: delays.count + 1))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		await coordinator.requestFullRefresh(trigger: .startup)
		var time = 0
		for (index, delay) in delays.enumerated() {
			XCTAssertNil(clock.scheduledSecond, "a failure alone does not enqueue a scan")
			for _ in 0..<6 { coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true) }
			XCTAssertEqual(clock.scheduledSecond, time + delay)
			XCTAssertEqual(clock.scheduledCount, index + 1, "a trigger burst owns only one timer")
			XCTAssertNil(clock.advance(to: time + delay - 1))
			XCTAssertEqual(host.callCount, index + 1)
			time += delay
			let refresh = try XCTUnwrap(clock.advance(to: time))
			await refresh.value
			XCTAssertEqual(host.callCount, index + 2)
		}
	}

	func testSuccessfulRefreshRestartsBackoffAtThirtySeconds() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ScriptedSnapshotRefresher(responses: [
			.helperFailure(.nonZeroExit(1)), .helperFailure(.nonZeroExit(1)), .snapshot(snapshot),
			.helperFailure(.nonZeroExit(1)), .snapshot(snapshot),
		])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		await coordinator.requestFullRefresh(trigger: .startup)
		for time in [30, 90] {
			coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true)
			let refresh = try XCTUnwrap(clock.advance(to: time))
			await refresh.value
		}
		XCTAssertEqual(coordinator.latestSnapshot, snapshot)
		await coordinator.requestFullRefresh(trigger: .periodic)
		XCTAssertEqual(host.callCount, 4, "success clears the previous retry deadline")
		coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true)
		XCTAssertEqual(clock.scheduledSecond, 120, "the next failure starts a new streak")
		let refresh = try XCTUnwrap(clock.advance(to: 120))
		await refresh.value
		XCTAssertEqual(host.callCount, 5)
	}

	func testContinuousSourceWritesRefreshAtFixedIntervalsAndDeliverTheLastWrite() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ScriptedSnapshotRefresher(responses: Array(repeating: .snapshot(snapshot), count: 4))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		await coordinator.requestFullRefresh(trigger: .sourceChange)
		for start in [0, 30, 60] {
			for event in [1, 10, 29] {
				XCTAssertNil(clock.advance(to: start + event))
				coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
				XCTAssertEqual(clock.scheduledSecond, start + 30)
				XCTAssertEqual(host.callCount, start / 30 + 1)
			}
			let refresh = try XCTUnwrap(clock.advance(to: start + 30))
			await refresh.value
			XCTAssertEqual(host.callCount, start / 30 + 2)
		}
		XCTAssertEqual(clock.scheduledCount, 3)
		XCTAssertNil(clock.advance(to: 120))
		XCTAssertEqual(host.callCount, 4)
	}

	func testSourceCooldownAndFailureBackoffUseTheLaterDeadline() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [snapshot, snapshot], failures: [1])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .sourceChange) }
		await host.waitForCall(1)
		XCTAssertNil(clock.advance(to: 10))
		coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
		host.resumeCall(1)
		await initial.value

		XCTAssertEqual(clock.scheduledSecond, 40, "cooldown starts at 0, backoff starts at the failed terminal at 10")
		XCTAssertNil(clock.advance(to: 30))
		XCTAssertEqual(host.callCount, 1)
		let refresh = try XCTUnwrap(clock.advance(to: 40))
		await host.waitForCall(2)
		host.resumeCall(2)
		await refresh.value
		XCTAssertEqual(host.callCount, 2)
	}

	func testContinuousSourceWritesDoNotMoveTheFailureRetryDeadline() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ScriptedSnapshotRefresher(responses: [
			.helperFailure(.nonZeroExit(1)), .helperFailure(.nonZeroExit(1)), .snapshot(snapshot),
		])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		await coordinator.requestFullRefresh(trigger: .startup)
		for (start, next, calls) in [(0, 30, 1), (30, 90, 2)] {
			for second in (start + 1)..<next {
				XCTAssertNil(clock.advance(to: second))
				coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
				XCTAssertEqual(clock.scheduledSecond, next)
				XCTAssertEqual(host.callCount, calls)
			}
			let refresh = try XCTUnwrap(clock.advance(to: next))
			await refresh.value
			XCTAssertEqual(host.callCount, calls + 1)
		}
		XCTAssertEqual(clock.scheduledCount, 2)
		XCTAssertNil(clock.advance(to: 120))
		XCTAssertEqual(coordinator.latestSnapshot, snapshot)
	}

	func testBootstrapFailureBacksOffCancellationPreservesBackoffAndSuccessResetsIt() async throws {
		let snapshot = try servingCoordinatorFixture(id: "bootstrap-final", full: true)
		let host = ScriptedBootstrapRefresher(responses: [
			.failure(HelperExecutionError.nonZeroExit(1)), .failure(HelperExecutionError.cancelled),
			.failure(CancellationError()), .success(snapshot), .failure(HelperExecutionError.nonZeroExit(1)),
		])
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		let clock = RefreshTestClock(coordinator)
		await coordinator.requestFullRefresh(trigger: .startup)
		guard case .failed = coordinator.fullAttempt else { return XCTFail("failed bootstrap must publish failure") }
		XCTAssertNil(clock.advance(to: 10))
		await coordinator.requestFullRefresh(trigger: .manual)
		await coordinator.requestFullRefresh(trigger: .manual)
		coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true)
		XCTAssertEqual(clock.scheduledSecond, 30, "neither form of cancellation changes the existing deadline")
		XCTAssertEqual(host.bootstrapCalls, 3)
		let successful = try XCTUnwrap(clock.advance(to: 30))
		await successful.value
		guard case .succeeded = coordinator.fullAttempt else { return XCTFail("complete bootstrap must publish success") }
		XCTAssertEqual(coordinator.servingHeader, snapshot.header)

		await coordinator.requestFullRefresh(trigger: .manual)
		XCTAssertEqual(host.bootstrapCalls, 5)
		coordinator.enqueueAutomaticRefresh(trigger: .wake, fromWatcher: true)
		XCTAssertEqual(clock.scheduledSecond, 60, "the failure after success starts a fresh 30-second backoff")
		coordinator.stopAppWork()
	}

	func testManualRefreshBypassesBothDeadlines() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [snapshot, snapshot, snapshot], failures: [1])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .sourceChange) }
		await host.waitForCall(1)
		host.resumeCall(1)
		await initial.value
		coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
		XCTAssertEqual(clock.scheduledSecond, 30)

		let manual = Task { await coordinator.requestFullRefresh(trigger: .manual) }
		for _ in 0..<100 where host.callCount < 2 { await Task.yield() }
		XCTAssertEqual(host.callCount, 2, "manual scan starts before either deadline")
		guard host.callCount == 2 else {
			coordinator.stopAppWork()
			await manual.value
			return
		}
		XCTAssertNil(clock.scheduledSecond)
		host.resumeCall(2)
		await manual.value
		XCTAssertEqual(host.callCount, 2)
	}

	func testStopAppWorkCancelsTimerAndRejectsLateCallbacksAndRequests() async throws {
		let host = ScriptedSnapshotRefresher(responses: [.helperFailure(.nonZeroExit(1))])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		await coordinator.requestFullRefresh(trigger: .startup)
		coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
		let staleCallback = try XCTUnwrap(clock.pendingFire)
		coordinator.stopAppWork()

		XCTAssertEqual(clock.cancelledCount, 1)
		XCTAssertNil(clock.scheduledSecond)
		XCTAssertNil(clock.advance(to: 30))
		XCTAssertNil(staleCallback(), "a callback already dispatched before cancellation is harmless")
		coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
		await coordinator.requestFullRefresh(trigger: .manual)
		XCTAssertEqual(host.callCount, 1)
	}

	func testStoppingBackgroundWatchCancelsItsTimerAndManualRefreshStaysAvailable() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ScriptedSnapshotRefresher(responses: [.snapshot(snapshot), .snapshot(snapshot)])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		await coordinator.requestFullRefresh(trigger: .startup)
		coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
		XCTAssertEqual(clock.scheduledSecond, 30)
		coordinator.cancelBackgroundRefresh()
		XCTAssertEqual(clock.cancelledCount, 1)
		XCTAssertNil(clock.advance(to: 30))
		XCTAssertEqual(host.callCount, 1)
		await coordinator.requestFullRefresh(trigger: .manual)
		XCTAssertEqual(host.callCount, 2)
	}

	func testSettingsRefreshesBypassDeadlinesAndKeepPeriodicQuotaPriority() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		for requiresFollowUp in [false, true] {
			let host = ScriptedSnapshotRefresher(responses: [.helperFailure(.nonZeroExit(1)), .snapshot(snapshot)])
			let quota = RecordingQuotaRefresher()
			let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil)
			let clock = RefreshTestClock(coordinator)
			await coordinator.requestFullRefresh(trigger: .startup)
			coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
			XCTAssertEqual(clock.scheduledSecond, 30)

			var completed = false
			let save = Task {
				await coordinator.requestSettingsRefresh(requiresFollowUp: requiresFollowUp)
				completed = true
			}
			for _ in 0..<1000 where !completed { await Task.yield() }
			XCTAssertTrue(completed, "an explicit settings save does not wait for a timer")
			XCTAssertEqual(host.callCount, 2)
			XCTAssertNil(clock.scheduledSecond)
			let quotaCalls = await quota.recordedManualValues()
			XCTAssertEqual(quotaCalls, [false, false])
			coordinator.stopAppWork()
			await save.value
		}
	}

	func testQuotaSettingsRefreshJoinsAnActiveRoundWithoutAddingFollowUp() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [snapshot, snapshot])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		var completed = false
		let save = Task {
			await coordinator.requestSettingsRefresh(requiresFollowUp: false)
			completed = true
		}
		for _ in 0..<20 { await Task.yield() }
		XCTAssertFalse(completed)
		host.resumeCall(1)
		for _ in 0..<200 where !completed { await Task.yield() }
		XCTAssertTrue(completed)
		XCTAssertEqual(host.callCount, 1)
		coordinator.stopAppWork()
		host.resumeCall(2)
		await initial.value
		await save.value
	}

	func testSettingsSavesWaitForOneImmediateFollowUpAfterAnActiveRoundFails() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [snapshot, snapshot], failures: [1])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		let initial = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
		var completed = 0
		let saves = (0..<2).map { _ in
			Task {
				await coordinator.requestSettingsRefresh(requiresFollowUp: true)
				completed += 1
			}
		}
		for _ in 0..<20 { await Task.yield() }
		XCTAssertEqual(completed, 0)
		host.resumeCall(1)
		for _ in 0..<200 where host.callCount < 2 { await Task.yield() }
		XCTAssertEqual(host.callCount, 2, "settings reconcile immediately after the first round fails")
		XCTAssertEqual(completed, 0, "settings cannot use the first round's terminal")
		XCTAssertNil(clock.scheduledSecond)
		if host.callCount == 2 {
			host.resumeCall(2)
			await initial.value
			for save in saves { await save.value }
			XCTAssertEqual(completed, 2)
			XCTAssertEqual(coordinator.latestSnapshot, snapshot)
			XCTAssertEqual(host.callCount, 2)
		}
		coordinator.stopAppWork()
		await initial.value
		for save in saves { await save.value }
	}

	func testCancellingDeferredWaiterRestoresWatcherOnlyCancellation() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		for cancelBeforeDisabling in [true, false] {
			let host = ScriptedSnapshotRefresher(responses: [.snapshot(snapshot)])
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
			let clock = RefreshTestClock(coordinator)
			await coordinator.requestFullRefresh(trigger: .startup)
			var completed = false
			let waiter = Task {
				await coordinator.requestFullRefresh(trigger: .sourceChange)
				completed = true
			}
			for _ in 0..<100 where clock.scheduledSecond == nil { await Task.yield() }
			XCTAssertEqual(clock.scheduledSecond, 30)
			XCTAssertFalse(completed)
			coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
			if !cancelBeforeDisabling { coordinator.cancelBackgroundRefresh() }
			waiter.cancel()
			for _ in 0..<100 where !completed { await Task.yield() }
			XCTAssertTrue(completed, "cancelled callers return without advancing the clock")
			if cancelBeforeDisabling {
				XCTAssertEqual(clock.scheduledSecond, 30, "the watcher still owns pending work")
				coordinator.cancelBackgroundRefresh()
			}
			XCTAssertEqual(clock.cancelledCount, 1, "the cancelled caller no longer keeps watcher work alive")
			XCTAssertNil(clock.advance(to: 30))
			XCTAssertEqual(host.callCount, 1)
			coordinator.stopAppWork()
			await waiter.value
		}
	}

	func testCancellingLastWaiterClearsTheTimerAndDoesNotAffectIndependentNotifications() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		for independentNotification in [false, true] {
			let host = ScriptedSnapshotRefresher(responses: [.snapshot(snapshot), .snapshot(snapshot)])
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
			let clock = RefreshTestClock(coordinator)
			await coordinator.requestFullRefresh(trigger: .startup)
			var completed = false
			let waiter = Task {
				await coordinator.requestFullRefresh(trigger: .sourceChange)
				completed = true
			}
			for _ in 0..<100 where clock.scheduledSecond == nil { await Task.yield() }
			XCTAssertEqual(clock.scheduledSecond, 30)
			if independentNotification {
				coordinator.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: false)
			}
			waiter.cancel()
			for _ in 0..<100 where !completed { await Task.yield() }
			XCTAssertTrue(completed)
			coordinator.cancelBackgroundRefresh()
			XCTAssertEqual(clock.scheduledSecond, independentNotification ? 30 : nil)
			let refresh = clock.advance(to: 30)
			await refresh?.value
			XCTAssertEqual(host.callCount, independentNotification ? 2 : 1)
			coordinator.stopAppWork()
			await waiter.value
		}
	}

	func testCancellingAnActiveJoinerDoesNotCancelTheAutomaticRound() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [snapshot])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let automatic = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		var completed = false
		let periodic = Task {
			await coordinator.requestFullRefresh(trigger: .periodic)
			completed = true
		}
		for _ in 0..<20 { await Task.yield() }
		XCTAssertFalse(completed)
		periodic.cancel()
		for _ in 0..<100 where !completed { await Task.yield() }
		XCTAssertTrue(completed, "only the caller's wait is cancelled")
		XCTAssertNil(coordinator.latestSnapshot)
		host.resumeCall(1)
		await automatic.value
		await periodic.value
		XCTAssertEqual(host.callCount, 1)
		XCTAssertEqual(coordinator.latestSnapshot, snapshot)
	}

	func testManualRefreshWakesDeferredWaitersAndUsesLargestRecentLimit() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [snapshot], failures: [1])
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let clock = RefreshTestClock(coordinator)
		let startup = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await host.waitForCall(1)
		host.resumeCall(1)
		await startup.value
		var completed = Set<Int>()
		let waiters = [4, 17].map { recentLimit in
			Task {
				await coordinator.requestFullRefresh(trigger: .sourceChange, recentLimit: recentLimit)
				completed.insert(recentLimit)
			}
		}
		for _ in 0..<20 { await Task.yield() }
		XCTAssertEqual(clock.scheduledSecond, 30)
		let manual = Task { await coordinator.requestFullRefresh(trigger: .manual, recentLimit: 8) }
		for _ in 0..<100 where host.callCount < 2 { await Task.yield() }
		XCTAssertEqual(host.callCount, 2)
		guard host.callCount == 2 else {
			coordinator.stopAppWork()
			await manual.value
			for waiter in waiters { _ = await waiter.value }
			return
		}
		XCTAssertTrue(completed.isEmpty)
		XCTAssertNil(clock.scheduledSecond)
		XCTAssertEqual(host.recentLimits.last, 17)
		host.resumeCall(2)
		await manual.value
		for waiter in waiters { _ = await waiter.value }
		XCTAssertEqual(completed, [4, 17])
		XCTAssertEqual(host.callCount, 2)
	}

	func testConcurrentQuotaRequestsShareOneOwnerSideEffectSequence() async throws {
		let alert = DesktopQuotaAlertV1(id: "quota.shared", kind: .threshold, client: "codex", usedPercent: 80, threshold: 75)
		let quota = SuspendingQuotaRefresher(alerts: [alert])
		let deliverer = RecordingAlertDeliverer(accepts: [alert.id])
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: []),
			quotaRefresher: quota,
			alertDeliverer: deliverer,
			snapshotStore: nil
		)

		let periodic = Task { await coordinator.requestQuotaRefresh(manual: false) }
		await quota.waitUntilSuspended()
		let periodicJoiner = Task { await coordinator.requestQuotaRefresh(manual: false) }
		await Task.yield()
		let countWhileSuspended = await quota.refreshCount
		XCTAssertEqual(countWhileSuspended, 1)
		await quota.resume()
		await periodic.value
		await periodicJoiner.value

		let finalRefreshCount = await quota.refreshCount
		let finalFetchCount = await quota.fetchCount
		let acknowledgements = await quota.recordedAcknowledgements()
		let offers = await deliverer.recordedOffers()
		XCTAssertEqual(finalRefreshCount, 1)
		XCTAssertEqual(finalFetchCount, 1)
		XCTAssertEqual(acknowledgements, [[alert.id]])
		XCTAssertEqual(offers, [[alert]])
	}

	func testQuotaFirstFullRefreshJoinsExistingOperationBeforeSnapshot() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let quota = SuspendingQuotaRefresher(alerts: [])
		let host = ScriptedSnapshotRefresher(responses: [.snapshot(snapshot)])
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil)

		let quotaRequest = Task { await coordinator.requestQuotaRefresh(manual: false) }
		await quota.waitUntilSuspended()
		let full = Task { await coordinator.requestFullRefresh(trigger: .periodic) }
		await Task.yield()
		let countBeforeResume = await quota.refreshCount
		XCTAssertEqual(countBeforeResume, 1)
		await quota.resume()
		await quotaRequest.value
		await full.value

		let finalCount = await quota.refreshCount
		let manualValues = await quota.recordedManualValues()
		XCTAssertEqual(finalCount, 1)
		XCTAssertEqual(manualValues, [false])
		XCTAssertEqual(coordinator.latestSnapshot, snapshot)
	}

	func testFullFirstQuotaRequestJoinsFullOwnedOperation() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let quota = SuspendingQuotaRefresher(alerts: [])
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(snapshot)]),
			quotaRefresher: quota,
			snapshotStore: nil
		)

		let full = Task { await coordinator.requestFullRefresh(trigger: .periodic) }
		await quota.waitUntilSuspended()
		let quotaJoiner = Task { await coordinator.requestQuotaRefresh(manual: false) }
		await Task.yield()
		let countBeforeResume = await quota.refreshCount
		XCTAssertEqual(countBeforeResume, 1)
		await quota.resume()
		await full.value
		await quotaJoiner.value

		let finalCount = await quota.refreshCount
		let manualValues = await quota.recordedManualValues()
		XCTAssertEqual(finalCount, 1)
		XCTAssertEqual(manualValues, [false])
		XCTAssertEqual(coordinator.latestSnapshot, snapshot)
	}

	func testQuotaTickStormSharesPeriodicOperationWhileManualRunsSeparately() async throws {
		let snapshot = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let host = ControlledSnapshotRefresher(responses: [snapshot])
		let quota = SequencedQuotaRefresher()
		let coordinator = DesktopRefreshCoordinator(
			host: host,
			quotaRefresher: quota,
			snapshotStore: nil
		)

		let full = Task { await coordinator.requestFullRefresh(trigger: .periodic) }
		await host.waitForCall(1)
		let periodicJoiners = (0 ..< 10).map { _ in
			Task { await coordinator.requestQuotaRefresh(manual: false) }
		}
		await quota.waitForSecondOperation()
		await coordinator.requestQuotaRefresh(manual: true)

		let manualValuesWhilePending = await quota.manualValues
		XCTAssertEqual(manualValuesWhilePending, [false, false, true])
		await quota.resumeSecondOperation()
		host.resumeCall(1)
		await full.value
		for joiner in periodicJoiners { await joiner.value }
		let finalManualValues = await quota.manualValues
		XCTAssertEqual(finalManualValues, [false, false, true])
	}

	/// architecture.md C10: the app acknowledges only what the notification
	/// service accepted, so a refused alert stays due for the next refresh.
	func testRefreshAcknowledgesOnlyTheAlertsTheDelivererAccepted() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let posted = DesktopQuotaAlertV1(id: "qa1.posted", kind: .threshold, client: "codex", windowMinutes: 300, usedPercent: 80, threshold: 75)
		let refused = DesktopQuotaAlertV1(id: "qa1.refused", kind: .reset, client: "claude", windowMinutes: 10080, usedPercent: 3)
		let quotaRefresher = RecordingQuotaRefresher(alerts: [posted, refused])
		let deliverer = RecordingAlertDeliverer(accepts: ["qa1.posted"])
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			quotaRefresher: quotaRefresher,
			alertDeliverer: deliverer,
			snapshotStore: nil
		)

		await coordinator.refresh()

		let offers = await deliverer.recordedOffers()
		XCTAssertEqual(offers, [[posted, refused]])
		let acknowledgements = await quotaRefresher.recordedAcknowledgements()
		XCTAssertEqual(acknowledgements, [["qa1.posted"]])
		XCTAssertEqual(coordinator.latestSnapshot, complete)
	}

	func testRefreshWithNoDueAlertsNeitherDeliversNorAcknowledges() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let quotaRefresher = RecordingQuotaRefresher()
		let deliverer = RecordingAlertDeliverer(accepts: [])
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			quotaRefresher: quotaRefresher,
			alertDeliverer: deliverer,
			snapshotStore: nil
		)

		await coordinator.refresh()

		let offers = await deliverer.recordedOffers()
		XCTAssertTrue(offers.isEmpty)
		let acknowledgements = await quotaRefresher.recordedAcknowledgements()
		XCTAssertTrue(acknowledgements.isEmpty)
	}

	func testRefreshFailureRetainsLastGoodStateAndCache() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [
				.snapshot(complete),
				.helperFailure(.nonZeroExit(1)),
			]),
			snapshotStore: store
		)

		await coordinator.startInitialRefresh().value
		await coordinator.refresh()

		XCTAssertEqual(
			coordinator.state,
			.degraded(previous: complete, issue: .helper(.nonZeroExit(1)))
		)
		XCTAssertEqual(coordinator.latestSnapshot, complete)
		XCTAssertEqual(try store.read(), AppGroupDesktopSnapshotV1(
			envelope: complete,
			sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)
		))
		// The failing helper never reported real progress past the synthetic
		// `.waiting` set at refresh start, so the failure surface must not keep
		// showing a stale "waiting to scan" state.
		XCTAssertNil(coordinator.scanProgress)
	}

	func testLateQueuedNonterminalProgressIsRejectedAfterFailure() async {
		let host = LateFailureProgressRefresher(stage: .importing)
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)

		await coordinator.refresh()
		await host.releaseProgress()
		await Task.yield()

		XCTAssertNil(coordinator.scanProgress)
	}

	func testLateQueuedCompletedProgressIsRetainedAfterFailure() async {
		let host = LateFailureProgressRefresher(stage: .completed)
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)

		await coordinator.refresh()
		await host.releaseProgress()
		await Task.yield()

		XCTAssertEqual(coordinator.scanProgress?.stage, .completed)
	}

	func testMalformedTimestampFailureDoesNotReplaceLastGoodStateOrCache() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(directoryURL: temporaryDirectory)
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [
				.snapshot(complete),
				.wireFailure(.invalidTimestamp),
			]),
			snapshotStore: store
		)

		await coordinator.startInitialRefresh().value
		await coordinator.refresh()

		XCTAssertEqual(
			coordinator.state,
			.degraded(previous: complete, issue: .invalidWire(.invalidTimestamp))
		)
		XCTAssertEqual(coordinator.latestSnapshot, complete)
		XCTAssertEqual(try store.read(), AppGroupDesktopSnapshotV1(
			envelope: complete,
			sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)
		))
	}

	func testUnavailableContainerRecordsFullAndQuotaPublicationFailures() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let quota = RecordingQuotaRefresher()
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			quotaRefresher: quota,
			snapshotStore: nil
		)
		XCTAssertEqual(coordinator.widgetPublication, .neverPublished)
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(coordinator.state, .ready(complete))
		XCTAssertEqual(coordinator.widgetPublication, .failedBeforeCommit(generation: 1, issue: .storageUnavailable))
		let subscription = try newerQuota(than: complete, available: true)
		await quota.setSubscription(subscription)
		await coordinator.requestQuotaRefresh(manual: false)
		let updated = complete.replacingSubscription(subscription)
		XCTAssertEqual(coordinator.state, .ready(updated))
		XCTAssertEqual(coordinator.latestSnapshot, updated)
		XCTAssertEqual(coordinator.widgetPublication, .failedBeforeCommit(generation: 2, issue: .storageUnavailable))
		let calls = await quota.recordedManualValues()
		XCTAssertEqual(calls, [false, false])
		let presentation = DesktopPresentationState.derive(from: coordinator.state)
		XCTAssertFalse(presentation.qualifiers.contains(.stale))
		XCTAssertFalse(presentation.isBadged)
	}

	func testUsableContainerPublishesAfterCoordinatorRecreation() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let unavailable = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]), snapshotStore: nil
		)
		await unavailable.refresh()
		XCTAssertEqual(unavailable.widgetPublication, .failedBeforeCommit(generation: 1, issue: .storageUnavailable))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let recovered = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]), snapshotStore: store
		)
		await recovered.refresh()
		XCTAssertEqual(recovered.widgetPublication, .succeeded(generation: 1, affectedKinds: Set(AppGroupWidgetKind.allCases)))
		XCTAssertEqual(try store.read(), AppGroupDesktopSnapshotV1(
			envelope: complete,
			sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)
		))
		XCTAssertEqual(recovered.state, .ready(complete))
	}

	func testCacheWriteFailureKeepsFreshMenuDataAndRecordsPublicationFailure() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let store = AppGroupSnapshotStore(
			directoryURL: temporaryDirectory,
			atomicReplace: { _, _ in throw CacheReplacementError.failed }
		)
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: store
		)

		await coordinator.startInitialRefresh().value

		XCTAssertEqual(coordinator.latestSnapshot, complete)
		XCTAssertEqual(coordinator.state, .ready(complete))
		XCTAssertEqual(
			coordinator.widgetPublication,
			.failedBeforeCommit(generation: 1, issue: .storageUnavailable)
		)
		let presentation = DesktopPresentationState.derive(from: coordinator.state)
		XCTAssertEqual(presentation.surface, .dataSurface)
		XCTAssertFalse(presentation.qualifiers.contains(.failing))
	}

	func testPresentationDerivesSurfaceAndOrderedOrthogonalQualifiers() throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let partial = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-partial.json"))
		let current = try XCTUnwrap(ISO8601DateFormatter().date(from: "2026-08-13T10:10:00Z"))
		let aged = try XCTUnwrap(ISO8601DateFormatter().date(from: "2026-08-13T10:20:01Z"))

		XCTAssertEqual(
			DesktopPresentationState.derive(from: .uninitialized, now: current),
			DesktopPresentationState(surface: .loadingSurface, qualifiers: [], snapshot: nil)
		)
		XCTAssertEqual(
			DesktopPresentationState.derive(from: .refreshing(previous: complete), now: current).qualifiers,
			[.stale]
		)
		XCTAssertEqual(
			DesktopPresentationState.derive(from: .ready(complete), now: aged).qualifiers,
			[.aged]
		)
		XCTAssertEqual(
			DesktopPresentationState.derive(from: .ready(partial), now: current).qualifiers,
			[.partial]
		)
		let retainedFailure = DesktopPresentationState.derive(
			from: .degraded(previous: complete, issue: .helper(.timedOut)),
			now: current
		)
		XCTAssertEqual(retainedFailure.surface, .dataSurface)
		XCTAssertEqual(retainedFailure.qualifiers, [.stale, .failing])
		XCTAssertTrue(retainedFailure.isBadged)
		let emptyFailure = DesktopPresentationState.derive(
			from: .degraded(previous: nil, issue: .invalidWire(.invalidEnvelope)),
			now: current
		)
		XCTAssertEqual(emptyFailure.surface, .errorSurface)
		XCTAssertEqual(emptyFailure.qualifiers, [.failing])
	}

	func testPresentationAgeReevaluatesTheClockAtTheExactBoundary() throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let generated = try XCTUnwrap(DesktopTimestamp.date(from: complete.data.generatedAt))
		for offset in [900.0, 900.001, 10.0, 901.0] {
			let presentation = DesktopPresentationState.derive(from: .ready(complete), now: generated.addingTimeInterval(offset))
			XCTAssertEqual(presentation.qualifiers.contains(.aged), offset > 900)
			XCTAssertEqual(presentation.snapshot, complete)
		}
	}

	func testDesktopTimestampValueParserPreservesOffsetsAndFractionalPrecision() throws {
		let whole = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		for value in ["2026-08-13T12:00:00+02:00", "2026-08-13T05:00:00-05:00", "2026-08-13T10:00:00.000Z"] {
			XCTAssertEqual(DesktopTimestamp.date(from: value), whole)
		}
		let fractional = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00.123456Z"))
		XCTAssertEqual(fractional.timeIntervalSince(whole), 0.123456, accuracy: 0.000001)
		XCTAssertEqual(DesktopTimestamp.date(from: "2026-08-13T12:00:00.123456+02:00"), fractional)
		let legacy = ISO8601DateFormatter()
		legacy.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
		let extended = "2026-08-13T10:00:00.123456789123Z"
		XCTAssertEqual(DesktopTimestamp.date(from: extended), try XCTUnwrap(legacy.date(from: extended)))
		XCTAssertNil(DesktopTimestamp.date(from: "not-a-timestamp"))
		XCTAssertNil(DesktopTimestamp.date(from: "2026-08-13"))
		XCTAssertEqual(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"), whole)
	}
}

private struct WidgetQuotaBaseline {
	let snapshot: AppGroupDesktopSnapshotV1
	let receipts: AppGroupQuotaReceipts
	let candidate: AppGroupQuotaCandidate

	init(_ store: AppGroupSnapshotStore) throws {
		snapshot = try store.read()
		receipts = try store.quotaState().receipts
		let reader = AppGroupQuotaReader(directoryURL: store.directoryURL)
		candidate = try XCTUnwrap(reader.candidate())
		let before = try XCTUnwrap(reader.seal(candidate) { $0 })
		XCTAssertEqual(Set(before.publications.keys), ["codex", "claude"])
		for client in ["codex", "claude"] {
			XCTAssertEqual(receipts.clients[client]?.allowed, true)
			XCTAssertFalse(try XCTUnwrap(before.subscription.clients.first { $0.client == client }).windows.compactMap(\.usedPercent).isEmpty)
		}
	}

	func check(_ store: AppGroupSnapshotStore, disabled: Bool) throws {
		let after = try store.read()
		let current = try store.quotaState().receipts
		let reader = AppGroupQuotaReader(directoryURL: store.directoryURL)
		let sealed = try XCTUnwrap(reader.seal(candidate) { $0 })
		let legacy = try Data(contentsOf: store.directoryURL.appendingPathComponent(AppGroupSnapshotStore.fileName))
		let slot = try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: legacy)
		XCTAssertEqual(after.replacingSubscription(snapshot.subscription), snapshot)
		if disabled {
			XCTAssertFalse(slot.subscription.reading)
			XCTAssertTrue(slot.subscription.clients.allSatisfy { $0.windows.isEmpty && $0.identity.value == nil && $0.plan == nil })
			XCTAssertFalse(current.reading)
			XCTAssertFalse(after.subscription.reading)
			XCTAssertTrue(sealed.publications.isEmpty)
			for client in ["codex", "claude"] {
				let entry = try XCTUnwrap(current.clients[client])
				XCTAssertFalse(entry.allowed)
				XCTAssertEqual(entry.reason, .probeDisabled)
				XCTAssertGreaterThan(entry.withdrawalSequence, try XCTUnwrap(receipts.clients[client]).withdrawalSequence)
				XCTAssertEqual(after.subscription.quotaAccess(for: client), .notRead)
			}
			XCTAssertTrue(sealed.subscription.clients.allSatisfy { $0.windows.isEmpty && $0.identity.value == nil })
		} else {
			XCTAssertEqual(slot.subscription.clients, [])
			XCTAssertTrue(current.reading)
			XCTAssertEqual(current.selectedClients, receipts.selectedClients)
			for client in ["codex", "claude"] {
				let old = try XCTUnwrap(receipts.clients[client])
				let latest = try XCTUnwrap(current.clients[client])
				XCTAssertTrue(latest.allowed)
				XCTAssertEqual(latest.withdrawalSequence, old.withdrawalSequence)
				let record = try XCTUnwrap(after.subscription.recordsWithFigures[client])
				XCTAssertEqual(record.windows, snapshot.subscription.recordsWithFigures[client]?.windows)
				XCTAssertNil(record.identity.value)
				XCTAssertNil(record.plan)
				if let publication = sealed.publications[client] {
					XCTAssertEqual(publication.id, latest.publicationID)
				}
			}
		}
	}
}

private func assertAnonymousQuotaRetention(
	_ installed: DesktopSubscriptionSnapshotV1?, from previous: DesktopSubscriptionSnapshotV1,
	file: StaticString = #filePath, line: UInt = #line
) throws {
	let current = try XCTUnwrap(installed, file: file, line: line)
	XCTAssertTrue(current.available, file: file, line: line)
	XCTAssertTrue(current.reading, file: file, line: line)
	XCTAssertEqual(current.selectedClients, previous.selectedClients, file: file, line: line)
	XCTAssertEqual(current.projection, previous.projection, file: file, line: line)
	for prior in previous.clients {
		let record = try XCTUnwrap(current.clients.first { $0.client == prior.client }, file: file, line: line)
		XCTAssertEqual(record.windows, prior.windows, file: file, line: line)
		XCTAssertEqual(record.observedAt, prior.observedAt, file: file, line: line)
		XCTAssertNil(record.identity.value, file: file, line: line)
		XCTAssertNil(record.displayPlanShortName, file: file, line: line)
	}
}

private func newerQuota(than envelope: DesktopWireEnvelopeV1, available: Bool, reading: Bool = true) throws -> DesktopSubscriptionSnapshotV1 {
	let current = envelope.data.subscription
	let p = try XCTUnwrap(current.projection.value)
	let projection = DesktopQuotaProjectionV1(coreEpoch: p.coreEpoch, revision: p.revision, boot: p.boot, mono: p.mono + 1)
	// These explicit legacy-coordinator tests exercise the old input path.
	guard let delivery = current.delivery else {
		return .init(available: available, reading: reading, clients: [], projection: .value(projection))
	}
	// Explicitly disabling reading writes a setting and advances the
	// projection revision. A second read of the same state only advances mono.
	let revision = reading ? p.revision : p.revision + 1
	let transaction = DesktopQuotaTransactionV1(coreEpoch: p.coreEpoch, revision: revision, boot: p.boot, mono: p.mono + 1)
	let answer = DesktopQuotaDeliveryV1(root: delivery.root, requestID: nil, transaction: transaction)
	if !available {
		// A verified root whose settings could not be read keeps the transaction
		// position, but has neither projection nor client records.
		return .init(available: false, clients: [], projection: .null, delivery: answer)
	}
	if !reading {
		let bytes = try producerFixtureData("quota-presentation.json")
		let sections = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self, from: bytes)
		let off = try XCTUnwrap(sections["reading off"])
		let clients = off.clients.filter { record in current.selectedClients?.contains(record.client) ?? true }
		let disabled = DesktopQuotaProjectionV1(coreEpoch: p.coreEpoch, revision: revision, boot: p.boot, mono: p.mono + 1)
		return .init(available: true, reading: false, clients: clients, projection: .value(disabled),
			selectedClients: current.selectedClients, delivery: answer)
	}
	return .init(available: true, clients: current.clients, projection: .value(projection),
		selectedClients: current.selectedClients, delivery: answer)
}

func servingCoordinatorFixture(id: String, full: Bool, generationChanges: [String: Any] = [:],
	day: String = "2026-08-13", nextDay: String = "2026-08-14", sessionTotal: Int? = nil,
	time: String = "10:00:00", freshness: String = "stale", quotaUnavailable: Bool = false) throws -> DesktopServingSnapshotV2 {
	var payload = try XCTUnwrap(JSONSerialization.jsonObject(with: producerFixtureData("snapshot-complete.json")) as? [String: Any])
	let generatedAt = "\(day)T\(time)Z"
	payload["generated_at"] = generatedAt
	var payloadData = try XCTUnwrap(payload["data"] as? [String: Any])
	payloadData["generated_at"] = generatedAt
	payload["data"] = payloadData
	if !full {
		payload["partial"] = true
		var data = try XCTUnwrap(payload["data"] as? [String: Any])
		var sessions = try XCTUnwrap(data["sessions"] as? [String: Any])
		sessions["available"] = false
		if let sessionTotal { sessions["total"] = sessionTotal }
		data["sessions"] = sessions
		payload["data"] = data
	}
	let coverage: [String: Any] = ["state": full ? "complete" : "partial", "inventory_id": "fixture", "observed_at": generatedAt, "sources": 2, "committed": full ? 2 : 1]
	var generation: [String: Any] = ["state_identity": "fixture-state", "core_epoch": 1, "session_epoch": 2, "core_schema": 31, "session_schema": 2, "usage_revision": 3, "session_revision": 4]
	generation.merge(generationChanges) { _, new in new }
	// A valid serving fixture carries the generation of its actual header.
	if var data = payload["data"] as? [String: Any] {
		if quotaUnavailable {
			// Usage-round and retry fixtures exercise the other domains when
			// the helper could not provide a protected quota section.
			data.removeValue(forKey: "subscription")
		} else if var sub = data["subscription"] as? [String: Any],
			var presentation = sub["presentation"] as? [String: Any] {
			for key in ["projection", "transaction"] {
				if var position = presentation[key] as? [String: Any] {
					position["core_epoch"] = generation["core_epoch"]
					presentation[key] = position
				}
			}
			sub["presentation"] = presentation
			data["subscription"] = sub
		}
		payload["data"] = data
	}
	let body: [String: Any] = ["payload": payload, "header": [
		"format_version": 1, "wire_version": 2, "publication_id": id, "projection_version": 1,
		"usage_parser_version": 1, "session_prepared": full, "timezone": "UTC",
		"window_start": "\(day)T00:00:00Z", "window_end": "\(nextDay)T00:00:00Z", "generated_at": generatedAt,
		"active_generation": "1:3/2:4", "pricing_revision": 3, "data_observed_through": generatedAt, "freshness": freshness,
		"usage_coverage": coverage, "session_coverage": coverage,
		"generation": generation,
	]]
	return try decodeDesktopServingSnapshotV2(JSONSerialization.data(withJSONObject: body))
}

@MainActor
private final class ControlledServingRefresher: DesktopSnapshotRefreshing, DesktopSnapshotBootstrapping {
	private let restore: DesktopServingSnapshotV2?
	private let partial: DesktopServingSnapshotV2
	var final: DesktopServingSnapshotV2?
	private let publishesFinal: Bool
	private var publication: (@Sendable (DesktopServingSnapshotV2) -> Void)?
	private var continuation: CheckedContinuation<Void, Never>?
	private(set) var legacyCalls = 0
	init(restore: DesktopServingSnapshotV2?, partial: DesktopServingSnapshotV2, final: DesktopServingSnapshotV2?, publishesFinal: Bool = true) {
		self.restore = restore; self.partial = partial; self.final = final
		self.publishesFinal = publishesFinal
	}
	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		legacyCalls += 1
		throw HelperExecutionError.malformedOutput
	}
	func readServingSnapshot() async throws -> DesktopServingSnapshotV2 {
		guard let restore else { throw HelperExecutionError.malformedOutput }
		return restore
	}
	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? {
		self.publication = publication
		publication(partial)
		await withCheckedContinuation { continuation = $0 }
		guard let final else { throw HelperExecutionError.nonZeroExit(1) }
		if publishesFinal { publication(final) }
		return final
	}
	func waitUntilSuspended() async { while continuation == nil { await Task.yield() } }
	func publish(_ snapshot: DesktopServingSnapshotV2) { publication?(snapshot) }
	func resume() { continuation?.resume(); continuation = nil }
}

private enum CacheReplacementError: Error {
	case failed
}

private actor RecordingQuotaRefresher: DesktopQuotaRefreshing {
	enum Request { case periodic, legacy, explicit }
	private(set) var calls: [Request] = []

	func refreshExplicitQuota() async -> [DesktopQuotaAlertV1] {
		calls.append(.explicit)
		return alerts
	}

	private var manualValues = [Bool]()
	private var acknowledgements = [[String]]()
	private let alerts: [DesktopQuotaAlertV1]

	init(alerts: [DesktopQuotaAlertV1] = []) {
		self.alerts = alerts
	}

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		calls.append(manual ? .legacy : .periodic)
		manualValues.append(manual)
		return alerts
	}

	func acknowledgeQuotaAlerts(ids: [String]) async { acknowledgements.append(ids) }
	func recordedManualValues() -> [Bool] { manualValues }
	func recordedAcknowledgements() -> [[String]] { acknowledgements }
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? { subscription }

	private var subscription: DesktopSubscriptionSnapshotV1?
	func setSubscription(_ value: DesktopSubscriptionSnapshotV1?) { subscription = value }
}

private actor RecordingAlertDeliverer: QuotaAlertDelivering {
	private var offered = [[DesktopQuotaAlertV1]]()
	private let accepts: Set<String>

	init(accepts: Set<String>) {
		self.accepts = accepts
	}

	func deliver(_ alerts: [DesktopQuotaAlertV1]) async -> [String] {
		offered.append(alerts)
		return alerts.map(\.id).filter { accepts.contains($0) }
	}

	func recordedOffers() -> [[DesktopQuotaAlertV1]] { offered }
}

private actor SuspendingQuotaRefresher: DesktopQuotaRefreshing {
	private(set) var refreshCount = 0
	private(set) var fetchCount = 0
	private var acknowledgements = [[String]]()
	private var manualValues = [Bool]()
	private var continuation: CheckedContinuation<Void, Never>?
	private let alerts: [DesktopQuotaAlertV1]
	private let subscription: DesktopSubscriptionSnapshotV1?

	init(alerts: [DesktopQuotaAlertV1], subscription: DesktopSubscriptionSnapshotV1? = nil) {
		self.alerts = alerts
		self.subscription = subscription
	}

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		refreshCount += 1
		manualValues.append(manual)
		await withCheckedContinuation { continuation = $0 }
		return alerts
	}

	func acknowledgeQuotaAlerts(ids: [String]) async { acknowledgements.append(ids) }
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? {
		fetchCount += 1
		return subscription
	}
	func recordedAcknowledgements() -> [[String]] { acknowledgements }
	func recordedManualValues() -> [Bool] { manualValues }

	func waitUntilSuspended() async {
		while continuation == nil { await Task.yield() }
	}

	func resume() {
		continuation?.resume()
		continuation = nil
	}
}

private actor SequencedQuotaRefresher: DesktopQuotaRefreshing {
	private(set) var manualValues = [Bool]()
	private var secondContinuation: CheckedContinuation<Void, Never>?

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		manualValues.append(manual)
		if manualValues.count == 2 {
			await withCheckedContinuation { secondContinuation = $0 }
		}
		return []
	}

	func acknowledgeQuotaAlerts(ids: [String]) async {}
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? { nil }

	func waitForSecondOperation() async {
		while manualValues.count < 2 || secondContinuation == nil { await Task.yield() }
	}

	func resumeSecondOperation() {
		secondContinuation?.resume()
		secondContinuation = nil
	}
}

@MainActor
private final class RefreshTestClock {
	private let epoch = ContinuousClock.now
	private var second = 0
	private var pending: (deadline: ContinuousClock.Instant, fire: DesktopRefreshClock.Fire)?
	private(set) var scheduledCount = 0
	private(set) var cancelledCount = 0

	var pendingFire: DesktopRefreshClock.Fire? { pending?.fire }

	var scheduledSecond: Int? {
		pending.map { Int(epoch.duration(to: $0.deadline).components.seconds) }
	}

	init(_ coordinator: DesktopRefreshCoordinator) {
		coordinator.refreshClock = DesktopRefreshClock(
			now: { [self] in epoch.advanced(by: .seconds(second)) },
			schedule: { [self] deadline, fire in
				XCTAssertNil(pending, "only one timer may be pending")
				scheduledCount += 1
				pending = (deadline, fire)
				return {
					self.cancelledCount += 1
					self.pending = nil
				}
			}
		)
	}

	func advance(to second: Int) -> Task<Void, Never>? {
		XCTAssertGreaterThanOrEqual(second, self.second)
		self.second = second
		guard let pending, pending.deadline <= epoch.advanced(by: .seconds(second)) else { return nil }
		self.pending = nil
		return pending.fire()
	}
}

@MainActor
private final class ControlledSnapshotRefresher: DesktopSnapshotRefreshing {
	private var responses: [DesktopWireEnvelopeV1]
	private let failures: Set<Int>
	private let onStart: @MainActor () -> Void
	private var continuations = [Int: CheckedContinuation<Void, Never>]()
	private(set) var callCount = 0
	private(set) var recentLimits: [Int] = []

	init(responses: [DesktopWireEnvelopeV1], failures: Set<Int> = [], onStart: @escaping @MainActor () -> Void = {}) {
		self.responses = responses
		self.failures = failures
		self.onStart = onStart
	}

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		try await refresh(recentLimit: recentLimit, progress: { _ in })
	}

	func refresh(
		recentLimit: Int,
		progress: @escaping @Sendable (DesktopScanProgress) -> Void
	) async throws -> DesktopWireEnvelopeV1 {
		callCount += 1
		onStart()
		recentLimits.append(recentLimit)
		let call = callCount
		await withCheckedContinuation { continuations[call] = $0 }
		if failures.contains(call) { throw HelperExecutionError.nonZeroExit(1) }
		return responses.removeFirst()
	}

	func waitForCall(_ expected: Int) async {
		while callCount < expected || continuations[expected] == nil { await Task.yield() }
	}

	func resumeCall(_ call: Int) {
		continuations.removeValue(forKey: call)?.resume()
	}
}

private struct CompletingRefreshTestSwitch: ProviderSwitching {
	let complete: @MainActor @Sendable () -> Void

	func switchProvider(_ target: ProviderSwitchTarget) async -> ProviderSwitchTransportOutcome {
		await complete()
		return .succeeded
	}
}

@MainActor
private final class ScriptedBootstrapRefresher: DesktopSnapshotRefreshing, DesktopSnapshotBootstrapping {
	private var responses: [Result<DesktopServingSnapshotV2, any Error>]
	private(set) var bootstrapCalls = 0

	init(responses: [Result<DesktopServingSnapshotV2, any Error>]) {
		self.responses = responses
	}

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		XCTFail("expected bootstrap instead of the legacy helper")
		throw HelperExecutionError.malformedOutput
	}

	func readServingSnapshot() async throws -> DesktopServingSnapshotV2 {
		throw HelperExecutionError.malformedOutput
	}

	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? {
		bootstrapCalls += 1
		return try responses.removeFirst().get()
	}
}

@MainActor
private final class LateFailureProgressRefresher: DesktopSnapshotRefreshing {
	private let stage: DesktopScanStage
	private var queuedProgress: (@Sendable (DesktopScanProgress) -> Void)?

	init(stage: DesktopScanStage) {
		self.stage = stage
	}

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		throw HelperExecutionError.nonZeroExit(1)
	}

	func refresh(recentLimit: Int, progress: @escaping @Sendable (DesktopScanProgress) -> Void) async throws -> DesktopWireEnvelopeV1 {
		queuedProgress = progress
		throw HelperExecutionError.nonZeroExit(1)
	}

	func releaseProgress() async {
		queuedProgress?(DesktopScanProgress(
			sequence: 1,
			stage: stage,
			usage: DesktopScanDomainProgress(state: stage == .completed ? "failed" : "processing", committed: 0, total: 1, skipped: 0),
			session: DesktopScanDomainProgress(state: stage == .completed ? "completed" : "processing", committed: 1, total: 1, skipped: 0)
		))
	}
}

@MainActor
private final class ProgressingSnapshotRefresher: DesktopSnapshotRefreshing {
	private let initial: DesktopWireEnvelopeV1
	private let next: DesktopWireEnvelopeV1
	private var calls = 0
	private var continuation: CheckedContinuation<Void, Never>?

	init(initial: DesktopWireEnvelopeV1, next: DesktopWireEnvelopeV1) {
		self.initial = initial
		self.next = next
	}

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		calls += 1
		return calls == 1 ? initial : next
	}

	func refresh(recentLimit: Int, progress: @escaping @Sendable (DesktopScanProgress) -> Void) async throws -> DesktopWireEnvelopeV1 {
		calls += 1
		if calls == 1 {
			return initial
		}
		progress(.waiting)
		progress(DesktopScanProgress(
			sequence: 1,
			stage: .importing,
			usage: DesktopScanDomainProgress(state: "processing", committed: 3, total: 5, skipped: 0),
			session: DesktopScanDomainProgress(state: "processing", committed: 2, total: 5, skipped: 1)
		))
		await withCheckedContinuation { continuation = $0 }
		progress(DesktopScanProgress(
			sequence: 2,
			stage: .statistics,
			usage: DesktopScanDomainProgress(state: "completed", committed: 5, total: 5, skipped: 0),
			session: DesktopScanDomainProgress(state: "completed", committed: 5, total: 5, skipped: 1)
		))
		return next
	}

	func waitUntilSuspended() async {
		while continuation == nil {
			await Task.yield()
		}
	}

	func waitUntilSuspended(timeout: Duration) async -> Bool {
		let deadline = ContinuousClock.now.advanced(by: timeout)
		while continuation == nil, ContinuousClock.now < deadline {
			try? await Task.sleep(for: .milliseconds(5))
		}
		return continuation != nil
	}

	func resume() {
		continuation?.resume()
		continuation = nil
	}
}

@MainActor
private final class ScriptedSnapshotRefresher: DesktopSnapshotRefreshing {
	fileprivate enum Response {
		case snapshot(DesktopWireEnvelopeV1)
		case helperFailure(HelperExecutionError)
		case wireFailure(DesktopWireError)
	}

	private var responses: [Response]
	private(set) var callCount = 0

	fileprivate init(responses: [Response]) {
		self.responses = responses
	}

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		callCount += 1
		guard !responses.isEmpty else {
			throw HelperExecutionError.launchFailed
		}

		switch responses.removeFirst() {
		case let .snapshot(envelope):
			return envelope
		case let .helperFailure(error):
			throw error
		case let .wireFailure(error):
			throw error
		}
	}
}

// Startup order (architecture): the startup refresh, and with it bootstrap and
// quota, waits for the restore, but never longer than the fallback.
extension DesktopRefreshCoordinatorTests {
	func testServingSchemaLateRestorePreservesFailureUntilRetry() async throws {
		let saved = try servingCoordinatorFixture(id: "late-40", full: true,
			generationChanges: ["core_schema": 40], time: "09:00:00")
		let next = try servingCoordinatorFixture(id: "retry-42", full: true,
			generationChanges: ["core_schema": DesktopServingGenerationV2.maximumSupportedCoreSchema], freshness: "current")
		let host = HeldRestoreRefresher(restore: saved)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: next.header.generatedAt))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now },
			restoreFirstFallback: .milliseconds(10))
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilRestoreHeld()
		await initial.value
		let failure = coordinator.fullAttempt
		guard case let .failed(_, issue, _) = failure else {
			host.releaseRestore()
			return XCTFail("expected bootstrap failure before restore")
		}
		XCTAssertEqual(issue, .helper(.nonZeroExit(1)))
		XCTAssertEqual(coordinator.state, .degraded(previous: nil, issue: issue))
		XCTAssertNil(coordinator.latestSnapshot)
		XCTAssertEqual(host.events, ["restore", "bootstrap"])

		host.releaseRestore()
		let deadline = ContinuousClock.now.advanced(by: .seconds(5))
		while coordinator.servingHeader == nil && ContinuousClock.now < deadline { await Task.yield() }
		XCTAssertEqual(host.events, ["restore", "bootstrap", "restored"])
		XCTAssertEqual(coordinator.servingHeader, saved.header)
		XCTAssertEqual(coordinator.latestSnapshot, saved.payload)
		XCTAssertEqual(coordinator.fullAttempt, failure)
		XCTAssertEqual(coordinator.state, .degraded(previous: saved.payload, issue: issue))

		host.bootstrap = next
		host.onBootstrap = { [weak coordinator] in
			XCTAssertEqual(coordinator?.state, .refreshing(previous: saved.payload))
		}
		await coordinator.requestExplicitManualRefresh()
		XCTAssertEqual(host.events, ["restore", "bootstrap", "restored", "bootstrap"])
		XCTAssertEqual(coordinator.servingHeader, next.header)
		XCTAssertEqual(coordinator.state, .ready(next.payload))
		guard case .succeeded = coordinator.fullAttempt else { return XCTFail("retry did not clear the failure") }
	}

	func testStartupRefreshWaitsForTheRestore() async throws {
		let saved = try servingCoordinatorFixture(id: "saved-full", full: true)
		let host = HeldRestoreRefresher(restore: saved)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now },
			restoreFirstFallback: .seconds(60))
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilRestoreHeld()
		for _ in 0 ..< 100 { await Task.yield() }
		XCTAssertEqual(host.events, ["restore"], "the startup refresh started before the restore finished")
		host.releaseRestore()
		await initial.value
		XCTAssertEqual(host.events, ["restore", "restored", "bootstrap"])
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "saved-full")
	}

	func testStartupRefreshStartsAfterTheFallbackWhenTheRestoreHangs() async throws {
		let saved = try servingCoordinatorFixture(id: "saved-full", full: true)
		let host = HeldRestoreRefresher(restore: saved)
		let now = ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")!
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now },
			restoreFirstFallback: .milliseconds(50))
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(host.events, ["restore", "bootstrap"], "a hung restore must not postpone the refresh indefinitely")
		host.releaseRestore()
	}
}

@MainActor
private final class HeldRestoreRefresher: DesktopSnapshotRefreshing, DesktopSnapshotBootstrapping {
	private let restore: DesktopServingSnapshotV2
	var bootstrap: DesktopServingSnapshotV2?
	var onBootstrap: (@MainActor () -> Void)?
	private var held: CheckedContinuation<Void, Never>?
	private var released = false
	private(set) var events = [String]()
	init(restore: DesktopServingSnapshotV2, bootstrap: DesktopServingSnapshotV2? = nil) {
		self.restore = restore
		self.bootstrap = bootstrap
	}
	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 { throw HelperExecutionError.malformedOutput }
	func readServingSnapshot() async throws -> DesktopServingSnapshotV2 {
		events.append("restore")
		if !released { await withCheckedContinuation { held = $0 } }
		events.append("restored")
		return restore
	}
	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? {
		events.append("bootstrap")
		onBootstrap?()
		if let bootstrap { return bootstrap }
		throw HelperExecutionError.nonZeroExit(1)
	}
	func waitUntilRestoreHeld() async { while held == nil { await Task.yield() } }
	func releaseRestore() { released = true; held?.resume(); held = nil }
}

// MARK: Task 7 — the coordinator publishes the Widget session-scope batch

/// Fails every read: a helper that cannot answer.
private struct FailingWidgetScopeReader: WidgetSessionScopeReading {
	func widgetSessionScopeView(_ selection: DesktopSessionScopeSelectionV1, generationID: String?, asOf: String) async throws -> DesktopSessionScopeViewV1 {
		throw HelperExecutionError.timedOut
	}
}

private extension XCTestCase {
	@MainActor func storeDirectory() -> URL {
		let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		addTeardownBlock { try? FileManager.default.removeItem(at: url) }
		return url
	}
}

@MainActor
final class DesktopRefreshCoordinatorWidgetSummaryTests: XCTestCase {
	/// The Widget batch is asked of the bootstrap's last publication even while
	/// that publication is held behind an opening surface, and again once it is
	/// released: neither publish has to start a read for another publication.
	func testAHeldFinalPublicationStillAsksForItsDeliveredBatch() async throws {
		let first = try servingCoordinatorFixture(id: "first-partial", full: false)
		let final = try servingCoordinatorFixture(id: "final-full", full: true)
		let host = ControlledServingRefresher(restore: nil, partial: first, final: final)
		let reader = ScriptedWidgetBatchReader([.failure(.timedOut)])
		let coordinator = DesktopRefreshCoordinator(
			host: host, snapshotStore: AppGroupSnapshotStore(directoryURL: storeDirectory()),
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow),
			wallNow: widgetBatchNow
		)
		let initial = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		for _ in 0 ..< 40 where coordinator.latestSnapshot == nil { await Task.yield() }
		coordinator.holdPublications()
		host.resume()
		await initial.value
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "first-partial")
		var asks = await reader.deliveryAsks
		XCTAssertEqual(asks, ["final-full"])
		coordinator.releasePublications()
		for _ in 0 ..< 200 {
			asks = await reader.deliveryAsks
			if asks.count == 2 { break }
			try await Task.sleep(for: .milliseconds(10))
		}
		XCTAssertEqual(asks, ["final-full", "final-full"])
	}

	func testSuccessfulRefreshPublishesTheConfirmedDefaultsBatch() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let fixture = try WidgetBatchFixture.load()
		let store = AppGroupSnapshotStore(directoryURL: storeDirectory())
		// The publication reports a confirmed Work default; Go answers the
		// Work read with the saved Auxiliary default, so the batch is redone
		// for Auxiliary rather than published under a stale scope.
		let reader = ScriptedWidgetScopeReader(views: try XCTUnwrap(fixture.batches["auxiliary"]) + [fixture.popover])
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: store,
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchNow)
		)
		await coordinator.refresh()

		let summary = try XCTUnwrap(try store.read().sessionScopeSummary)
		XCTAssertFalse(summary.stale)
		XCTAssertEqual(summary.items.count, 12)
		XCTAssertEqual(Set(summary.items.map(\.scope)), [.auxiliary])
		let reads = await reader.reads
		XCTAssertEqual(reads.first?.selection.scope, .work, "the first attempt uses the publication's confirmed default")
		XCTAssertEqual(Set(reads.dropFirst().map(\.selection.scope)), [.auxiliary])
	}

	func testFailedBatchKeepsThePreviousAcceptedNumbersWholeAndStale() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let fixture = try WidgetBatchFixture.load()
		let directory = storeDirectory()
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let first = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: store,
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(
				reader: ScriptedWidgetScopeReader(views: try XCTUnwrap(fixture.batches["auxiliary"]) + [fixture.popover]), now: widgetBatchNow
			)
		)
		await first.refresh()
		let accepted = try XCTUnwrap(try store.read().sessionScopeSummary)

		// A later App process (or refresh) whose batch fails: the accepted
		// numbers, scope and time stay together and are marked stale.
		let second = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: AppGroupSnapshotStore(directoryURL: directory),
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: FailingWidgetScopeReader(), now: widgetBatchNow)
		)
		await second.refresh()
		let retained = try XCTUnwrap(try store.read().sessionScopeSummary)
		XCTAssertTrue(retained.stale)
		XCTAssertEqual(retained.reason, AppGroupSessionScopeSummaryReason.selectionUnavailable)
		XCTAssertEqual(retained.items, accepted.items, "no relabelled or partially replaced figures")
	}

	func testWithoutAnAcceptedBatchTheSummaryIsUnavailableNotZero() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let store = AppGroupSnapshotStore(directoryURL: storeDirectory())
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: store,
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: FailingWidgetScopeReader(), now: widgetBatchNow)
		)
		await coordinator.refresh()
		XCTAssertEqual(try store.read().sessionScopeSummary, .unavailable(AppGroupSessionScopeSummaryReason.selectionUnavailable))
	}
}

// MARK: ASC-WS-R2-F1 — one malformed item never clears another selection

extension DesktopRefreshCoordinatorWidgetSummaryTests {
	/// Writes the producer's accepted Auxiliary set, then removes
	/// `unknown_count` from the items `malformed` selects, in the file itself.
	private func writeAcceptedBatch(
		_ directory: URL, envelope: DesktopWireEnvelopeV1, malformed: (String, String) -> Bool
	) async throws -> AppGroupSessionScopeSummarySetV1 {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		guard case let .accepted(accepted) = await WidgetSessionScopeBatchCollector(
			reader: ScriptedWidgetScopeReader(views: views), now: widgetBatchNow
		).collect(default: views[0].default) else {
			XCTFail("the producer's batch was rejected")
			throw CocoaError(.fileReadCorruptFile)
		}
		let expectedSelections = ["all", "codex", "claude", "antigravity"].flatMap { client in
			["today", "7d", "30d"].map { period in "\(client)/\(period)" }
		}
		XCTAssertEqual(accepted.items.map { "\($0.client)/\($0.period)" }, expectedSelections)
		XCTAssertEqual(Set(accepted.items.map(\.scope)), [.auxiliary])
		try AppGroupSnapshotStore(directoryURL: directory).write(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: accepted))
		let path = directory.appendingPathComponent(AppGroupSnapshotStore.fileName)
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: path)) as? [String: Any])
		var set = try XCTUnwrap(object["session_scope_summary"] as? [String: Any])
		var items = try XCTUnwrap(set["items"] as? [[String: Any]])
		for index in items.indices where malformed(items[index]["client"] as? String ?? "", items[index]["period"] as? String ?? "") {
			items[index].removeValue(forKey: "unknown_count")
		}
		set["items"] = items
		object["session_scope_summary"] = set
		try JSONSerialization.data(withJSONObject: object).write(to: path)
		return accepted
	}

	private func fileItems(_ directory: URL) throws -> [[String: Any]] {
		let data = try Data(contentsOf: directory.appendingPathComponent(AppGroupSnapshotStore.fileName))
		let object = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
		let set = try XCTUnwrap(object["session_scope_summary"] as? [String: Any])
		return try XCTUnwrap(set["items"] as? [[String: Any]])
	}

	func testColdHostRetentionAndRepublicationKeepTheEightWellFormedSummaries() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let directory = storeDirectory()
		let isCodexWeek: (String, String) -> Bool = { $0 == "codex" && $1 == "7d" }
		let accepted = try await writeAcceptedBatch(directory, envelope: complete, malformed: isCodexWeek)
		let wellFormed = accepted.items.filter { !isCodexWeek($0.client, $0.period) }

		// A cold host (new process) reads the file before its first publication.
		let publisher = WidgetSnapshotPublisher(store: AppGroupSnapshotStore(directoryURL: directory), reloader: WidgetTimelineReloader { _ in })
		let retainedValue = await publisher.retainedSessionScopeSummary()
		let lastValue = await publisher.lastSessionScopeSummary()
		XCTAssertEqual(try XCTUnwrap(retainedValue).items, wellFormed, "the retention path keeps every other item with its own identity and time")
		XCTAssertEqual(try XCTUnwrap(lastValue).items, wellFormed, "the reuse path keeps them too")
		let codexWeek = try XCTUnwrap(DesktopSessionScopeSummarySelectionV1(client: "codex", period: "7d"))
		XCTAssertEqual(try XCTUnwrap(retainedValue).unreadable, [codexWeek], "the malformed item's selection stays untrusted")

		// A cold host whose batch fails re-publishes the well-formed items unchanged and stale.
		let failing = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: AppGroupSnapshotStore(directoryURL: directory),
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: FailingWidgetScopeReader(), now: widgetBatchNow)
		)
		await failing.refresh()
		let republished = try XCTUnwrap(try AppGroupSnapshotStore(directoryURL: directory).read().sessionScopeSummary)
		XCTAssertTrue(republished.stale)
		XCTAssertEqual(republished.reason, AppGroupSessionScopeSummaryReason.selectionUnavailable)
		XCTAssertEqual(republished.items, wellFormed)
		XCTAssertEqual(Set(republished.items.map(\.publicationID)), Set(accepted.items.map(\.publicationID)))
		XCTAssertEqual(Set(republished.items.map(\.generatedAt)), Set(accepted.items.map(\.generatedAt)))
		// The malformed item keeps only its selection, never repaired into an
		// explicit null or given figures, identity or time.
		let written = try fileItems(directory)
		XCTAssertEqual(written.count, accepted.items.count)
		let marker = try XCTUnwrap(written.first { isCodexWeek($0["client"] as? String ?? "", $0["period"] as? String ?? "") })
		XCTAssertEqual(Set(marker.keys), ["available", "client", "period"])
		XCTAssertEqual(marker["available"] as? Bool, false)
		XCTAssertTrue(written.filter { $0["available"] as? Bool == true }.allSatisfy { ($0["unknown_count"] as? Int) == 0 },
			"every kept Auxiliary item keeps its explicit 0")

		// A second cold host keeps exactly the same set, including the marker.
		let again = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: AppGroupSnapshotStore(directoryURL: directory),
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: FailingWidgetScopeReader(), now: widgetBatchNow)
		)
		await again.refresh()
		XCTAssertEqual(try AppGroupSnapshotStore(directoryURL: directory).read().sessionScopeSummary, republished)
	}

	func testColdHostKeepsNothingWhenEveryItemIsMalformed() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let directory = storeDirectory()
		_ = try await writeAcceptedBatch(directory, envelope: complete) { _, _ in true }
		let publisher = WidgetSnapshotPublisher(store: AppGroupSnapshotStore(directoryURL: directory), reloader: WidgetTimelineReloader { _ in })
		let retained = await publisher.retainedSessionScopeSummary()
		XCTAssertNil(retained)
		let last = await publisher.lastSessionScopeSummary()
		XCTAssertNil(last)
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(complete)]),
			snapshotStore: AppGroupSnapshotStore(directoryURL: directory),
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: FailingWidgetScopeReader(), now: widgetBatchNow)
		)
		await coordinator.refresh()
		XCTAssertEqual(
			try AppGroupSnapshotStore(directoryURL: directory).read().sessionScopeSummary,
			.unavailable(AppGroupSessionScopeSummaryReason.selectionUnavailable)
		)
	}
}

// MARK: ASC-WS-R3-F1 — a malformed duplicate keeps its selection ambiguous

extension DesktopRefreshCoordinatorWidgetSummaryTests {
	/// Appends raw items to the file and returns the original accepted batch.
	private func writeBatchWithExtras(
		_ directory: URL, envelope: DesktopWireEnvelopeV1, extras: ([[String: Any]]) throws -> [[String: Any]]
	) async throws -> AppGroupSessionScopeSummarySetV1 {
		let accepted = try await writeAcceptedBatch(directory, envelope: envelope) { _, _ in false }
		let path = directory.appendingPathComponent(AppGroupSnapshotStore.fileName)
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: path)) as? [String: Any])
		var set = try XCTUnwrap(object["session_scope_summary"] as? [String: Any])
		let items = try XCTUnwrap(set["items"] as? [[String: Any]])
		set["items"] = items + (try extras(items))
		object["session_scope_summary"] = set
		try JSONSerialization.data(withJSONObject: object).write(to: path)
		return accepted
	}

	private func refreshColdHost(_ directory: URL, envelope: DesktopWireEnvelopeV1) async throws -> AppGroupSessionScopeSummarySetV1 {
		let coordinator = DesktopRefreshCoordinator(
			host: ScriptedSnapshotRefresher(responses: [.snapshot(envelope)]),
			snapshotStore: AppGroupSnapshotStore(directoryURL: directory),
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: FailingWidgetScopeReader(), now: widgetBatchNow)
		)
		await coordinator.refresh()
		return try XCTUnwrap(try AppGroupSnapshotStore(directoryURL: directory).read().sessionScopeSummary)
	}

	func testMalformedDuplicateKeepsItsSelectionUntrustedAcrossColdHostRepublications() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let codexWeek = try XCTUnwrap(DesktopSessionScopeSummarySelectionV1(client: "codex", period: "7d"))
		func twin(_ items: [[String: Any]]) throws -> [String: Any] {
			var copy = try XCTUnwrap(items.first { $0["client"] as? String == "codex" && $0["period"] as? String == "7d" })
			copy.removeValue(forKey: "unknown_count")
			copy["count"] = 105
			return copy
		}
		let cases: [(String, ([[String: Any]]) throws -> [[String: Any]], [DesktopSessionScopeSummarySelectionV1])] = [
			("readable malformed twin", { [try twin($0)] }, [codexWeek]),
			("two malformed twins", { [try twin($0), try twin($0)] }, [codexWeek, codexWeek]),
			("unreadable twin", { items in var value = try twin(items); value.removeValue(forKey: "client"); return [value] }, []),
			("unsupported client", { items in var value = try twin(items); value["client"] = "gemini"; return [value] }, []),
		]
		for (name, extras, untrusted) in cases {
			let directory = storeDirectory()
			var extraItems = [[String: Any]]()
			let accepted = try await writeBatchWithExtras(directory, envelope: complete) { items in
				extraItems = (try? extras(items)) ?? []
				return extraItems
			}
			XCTAssertEqual(extraItems.count, max(untrusted.count, 1), name)
			var previous: AppGroupSessionScopeSummarySetV1?
			for round in 1 ... 2 {
				let republished = try await refreshColdHost(directory, envelope: complete)
				XCTAssertTrue(republished.stale, "\(name) round \(round)")
				XCTAssertEqual(republished.items, accepted.items, "\(name) round \(round): the accepted items keep their identity and time")
				XCTAssertEqual(republished.unreadable, untrusted, "\(name) round \(round)")
				if let previous { XCTAssertEqual(republished, previous, "\(name): re-publication is stable") }
				previous = republished
				let bytes = String(decoding: try Data(contentsOf: directory.appendingPathComponent(AppGroupSnapshotStore.fileName)), as: UTF8.self)
				XCTAssertFalse(bytes.contains("\"unknown_count\":null"), "\(name): no missing key became null")
				XCTAssertFalse(bytes.contains("105"), "\(name): the malformed figure is never re-published")
			}
		}
	}

	func testWellFormedDuplicateIsKeptSoItsSelectionStaysAmbiguous() async throws {
		let complete = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		let directory = storeDirectory()
		let duplicateCount = 105
		let accepted = try await writeBatchWithExtras(directory, envelope: complete) { items in
			var copy = try XCTUnwrap(items.first { $0["client"] as? String == "codex" && $0["period"] as? String == "7d" })
			copy["count"] = duplicateCount
			return [copy]
		}
		let original = try XCTUnwrap(accepted.items.first { $0.client == "codex" && $0.period == "7d" })
		XCTAssertNotEqual(original.count, duplicateCount)
		let twin = AppGroupSessionScopeSummaryV1(
			scope: original.scope, count: duplicateCount, unknownCount: original.unknownCount,
			client: original.client, period: original.period, publicationID: original.publicationID, generatedAt: original.generatedAt
		)
		let expectedItems = accepted.items + [twin]
		for round in 1 ... 2 {
			let republished = try await refreshColdHost(directory, envelope: complete)
			XCTAssertTrue(republished.stale, "round \(round)")
			XCTAssertEqual(republished.reason, AppGroupSessionScopeSummaryReason.selectionUnavailable, "round \(round)")
			XCTAssertTrue(republished.unreadable.isEmpty, "round \(round): the duplicate is well-formed")
			XCTAssertEqual(republished.items, expectedItems, "round \(round): both Codex week answers remain, so the Widget cannot choose one")
		}
	}
}

/// Streams scripted lines, then holds the helper open until released: the
/// stretch after the terminal line in which the batch is still being answered.
private final class HeldBootstrapProcess: EmbeddedHelperProcess, @unchecked Sendable {
	private let head: [Data]
	private let tail: [Data]
	private let exitStatus: Int32
	private let lock = NSLock()
	private var gate: CheckedContinuation<Void, Never>?
	private var released = false
	private(set) var starts = 0

	init(head: [Data], tail: [Data], exitStatus: Int32 = 0) {
		self.head = head
		self.tail = tail
		self.exitStatus = exitStatus
	}

	private func countStart() {
		lock.lock()
		starts += 1
		lock.unlock()
	}

	func release() {
		lock.lock()
		released = true
		let waiting = gate
		gate = nil
		lock.unlock()
		waiting?.resume()
	}

	func run(executableURL _: URL, arguments: [String], environment: [String: String], timeout _: Duration) async throws -> HelperProcessOutput {
		if arguments == ["desktop", "state-location", "--format", "json"] {
			return try fixtureStateLocation(root: (environment["HOME"] ?? "/tmp/isolated-home") + "/.agentdeck-dev")
		}
		countStart()
		throw HelperExecutionError.launchFailed
	}

	func runLines(
		executableURL _: URL, arguments: [String], environment _: [String: String], timeout _: Duration,
		maximumLineBytes _: Int, maximumLines _: Int, onLine: @escaping @Sendable (Data) -> Void
	) async throws -> HelperProcessLinesOutput {
		countStart()
		// Like the real helper, it answers the call's `--request-id`.
		let onLine: @Sendable (Data) -> Void = { line in onLine(answeringRequest(HelperProcessOutput(exitStatus: 0, stdout: line), arguments).stdout) }
		head.forEach(onLine)
		await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
			lock.lock()
			if released {
				lock.unlock()
				continuation.resume()
			} else {
				gate = continuation
				lock.unlock()
			}
		}
		tail.forEach(onLine)
		return HelperProcessLinesOutput(exitStatus: exitStatus, stdoutLines: [], stdoutBytes: 0)
	}
}

final class BootstrapSessionScopeDeliveryTests: XCTestCase {
	private func line(_ type: String, _ data: Any) throws -> Data {
		try JSONSerialization.data(withJSONObject: ["schema_version": 2, "command": "desktop.bootstrap", "type": type, "data": data])
	}

	private func terminal(_ state: String, session: String? = nil) throws -> Data {
		try line("terminal", ["usage": ["state": state], "session": ["state": session ?? state]])
	}

	private func batch(publication: String, views: [DesktopSessionScopeViewV1], asOf: String) throws -> Data {
		try line("session_scope_batch", ["publication_id": publication, "as_of": asOf,
			"views": JSONSerialization.jsonObject(with: JSONEncoder().encode(views))])
	}

	private func runner(_ process: HeldBootstrapProcess, in directory: URL) throws -> EmbeddedHelperRunner {
		EmbeddedHelperRunner(appBundleURL: try makeEmbeddedHelperBundle(in: directory), process: process,
			environment: ["HOME": directory.path], timeout: .seconds(5))
	}

	/// The bootstrap answers at its completed terminal line while the helper is
	/// still running; the batch that helper then hands over reaches the Widget
	/// reader for that publication, and no second helper is started.
	func testACompletedBootstrapReturnsAtItsTerminalLineAndHandsOverTheBatch() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let snapshot = try servingCoordinatorFixture(id: "publication-final", full: true)
		let publication = try line("publication", JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let process = HeldBootstrapProcess(head: [publication, try terminal("completed")],
			tail: [try batch(publication: "publication-final", views: views, asOf: fixture.asOf)])
		let runner = try runner(process, in: directory)

		let returned = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
		XCTAssertEqual(returned?.header.publicationID, "publication-final", "returned while the helper is still held open")

		let foreign = await runner.widgetSessionScopeDelivered(publication: "publication-other")
		XCTAssertNil(foreign)
		async let waiting = runner.widgetSessionScopeDelivered(publication: "publication-final")
		try await Task.sleep(for: .milliseconds(50))
		process.release()
		let delivered = await waiting
		XCTAssertEqual(delivered, WidgetSessionScopeDelivery(asOf: fixture.asOf, views: views))
		// It stays available to every publish of that publication.
		let again = await runner.widgetSessionScopeDelivered(publication: "publication-final")
		XCTAssertEqual(again, delivered)
		XCTAssertEqual(process.starts, 1, "the batch came from the bootstrap helper itself")

		// A new stream discards the previous delivery.
		let next = HeldBootstrapProcess(head: [publication, try terminal("completed")], tail: [])
		next.release()
		_ = try await EmbeddedHelperRunner(appBundleURL: try makeEmbeddedHelperBundle(in: directory), process: next,
			environment: ["HOME": directory.path], timeout: .seconds(5))
			.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
	}

	/// A helper that exits without the batch, or with one for another
	/// publication or one that cannot be read, delivers nothing: the reader
	/// answers nil and the collector reads the batch itself.
	func testAHelperThatEndsWithoutAUsableBatchDeliversNone() async throws {
		let fixture = try WidgetBatchFixture.load()
		let views = try XCTUnwrap(fixture.batches["auxiliary"])
		let snapshot = try servingCoordinatorFixture(id: "publication-final", full: true)
		let publication = try line("publication", JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)))
		for tail in [[], [try batch(publication: "publication-stale", views: views, asOf: fixture.asOf)],
			[try line("session_scope_batch", ["publication_id": "publication-final"])]] {
			let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
			defer { try? FileManager.default.removeItem(at: directory) }
			let process = HeldBootstrapProcess(head: [publication, try terminal("completed")], tail: tail)
			let runner = try runner(process, in: directory)
			_ = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
			async let waiting = runner.widgetSessionScopeDelivered(publication: "publication-final")
			try await Task.sleep(for: .milliseconds(50))
			process.release()
			let delivered = await waiting
			XCTAssertNil(delivered)
		}
	}

	/// A round that did not complete is not answered at its terminal line: the
	/// helper's exit decides, as before, and nothing is promised to the Widget.
	func testAnIncompleteRoundStillWaitsForTheHelperAndFails() async throws {
		let snapshot = try servingCoordinatorFixture(id: "publication-final", full: true)
		let publication = try line("publication", JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let process = HeldBootstrapProcess(head: [publication, try terminal("failed")], tail: [], exitStatus: 1)
		let runner = try runner(process, in: directory)
		let call = Task { try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in }) }
		try await Task.sleep(for: .milliseconds(100))
		let early = await runner.widgetSessionScopeDelivered(publication: "publication-final")
		XCTAssertNil(early, "no batch is promised for a round that did not complete")
		process.release()
		do {
			_ = try await call.value
			XCTFail("an incomplete round must fail")
		} catch let error as HelperExecutionError {
			XCTAssertEqual(error, .nonZeroExit(1))
		}
	}

	func testPartialTerminalWithZeroExitCannotCountAsASuccessfulRound() async throws {
		let snapshot = try servingCoordinatorFixture(id: "publication-partial", full: false)
		let publication = try line("publication", JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let process = HeldBootstrapProcess(head: [publication, try terminal("completed", session: "failed")], tail: [])
		process.release()
		let runner = try runner(process, in: directory)
		do {
			_ = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
			XCTFail("both domains must complete before bootstrap can report success")
		} catch let error as HelperExecutionError {
			XCTAssertEqual(error, .malformedOutput)
		}
	}
}

// Only the state-location probe and the selected in-memory responses are
// available. No executable is launched by the round tests.
actor UsageRoundProcess: EmbeddedHelperProcess {
	var outputs: [TestHelperBehavior]
	var calls = [[String]]()
	private var callsBeforePause: Int?
	private var gate: CheckedContinuation<Void, Never>?

	/// Like the real helper, it answers each call's `--request-id`.
	private let echoes: Bool

	init(_ outputs: [TestHelperBehavior], echoes: Bool = true) {
		self.outputs = outputs
		self.echoes = echoes
	}

	func holdNext(after calls: Int = 0) { callsBeforePause = calls }
	func waitForHold() async {
		let deadline = ContinuousClock.now.advanced(by: .seconds(5))
		while gate == nil && ContinuousClock.now < deadline { await Task.yield() }
		XCTAssertNotNil(gate)
	}
	func release() {
		callsBeforePause = nil
		gate?.resume()
		gate = nil
	}

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		if arguments == ["desktop", "state-location", "--format", "json"] {
			return try fixtureStateLocation(root: try XCTUnwrap(environment["HOME"]) + "/.agentdeck-dev")
		}
		calls.append(arguments)
		if let remaining = callsBeforePause {
			callsBeforePause = remaining == 0 ? nil : remaining - 1
			if remaining == 0 {
				await withCheckedContinuation { gate = $0 }
			}
		}
		guard !outputs.isEmpty else { throw HelperExecutionError.launchFailed }
		switch outputs.removeFirst() {
		case let .output(value): return echoes ? answeringRequest(value, arguments) : value
		case let .helperError(error): throw error
		case .cancellation: throw CancellationError()
		}
	}

	func runLines(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
		maximumLineBytes: Int, maximumLines: Int, onLine: @escaping @Sendable (Data) -> Void) async throws -> HelperProcessLinesOutput {
		let output = try await run(executableURL: executableURL, arguments: arguments, environment: environment, timeout: timeout)
		let lines = output.stdout.split(separator: 10).map { Data($0) }
		lines.forEach(onLine)
		return HelperProcessLinesOutput(exitStatus: output.exitStatus, stdoutLines: maximumLines == 0 ? [] : lines,
			stdoutBytes: output.stdout.count, stderr: output.stderr, stdoutLineTruncated: output.stdoutTruncated,
			stderrTruncated: output.stderrTruncated)
	}
}

@MainActor
final class UsageRoundScanHost: DesktopSnapshotRefreshing {
	let runner: EmbeddedHelperRunner
	init(_ runner: EmbeddedHelperRunner) { self.runner = runner }
	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 { try await runner.snapshot(recentLimit: recentLimit) }
}

extension XCTestCase {
	@MainActor func usageRoundRunner(_ process: any EmbeddedHelperProcess, paired: Bool = true) throws -> EmbeddedHelperRunner {
		let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		addTeardownBlock { try? FileManager.default.removeItem(at: dir) }
		return EmbeddedHelperRunner(appBundleURL: try makeEmbeddedHelperBundle(in: dir), process: process,
			environment: ["HOME": dir.path], ownershipSession: NativeOwnershipSession(accountHome: { dir }),
			pairedUsageHelper: paired)
	}
}

extension DesktopRefreshCoordinatorTests {
	func testUsageRoundStartupRestoresDataWithoutReplayingThePreviousCount() async throws {
		let saved = try servingCoordinatorFixture(id: "saved-40", full: true,
			generationChanges: ["core_schema": 40], time: "09:00:00", quotaUnavailable: true)
		let current = try servingCoordinatorFixture(id: "current-42", full: true,
			generationChanges: ["core_schema": DesktopServingGenerationV2.maximumSupportedCoreSchema], quotaUnavailable: true)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: current.header.generatedAt))
		let publication = try usageRoundPublication(current)
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: home) }
		let bundle = try makeEmbeddedHelperBundle(in: home)

		func launch(restoring restored: DesktopServingSnapshotV2, id: String, count: String,
			expected: Int64?) async throws {
			let response = try JSONSerialization.data(withJSONObject: [
				"schema_version": 1, "command": "desktop.serving", "partial": false,
				"data": JSONSerialization.jsonObject(with: JSONEncoder().encode(restored)),
			])
			let process = UsageRoundProcess([
				.output(.init(exitStatus: 0, stdout: response)),
				.output(.init(exitStatus: 0, stdout: publication + usageRoundStream(scan: false, count: count, round: id))),
			])
			let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process,
				environment: ["HOME": home.path], ownershipSession: NativeOwnershipSession(accountHome: { home }),
				pairedUsageHelper: true)
			let state = try await runner.resolveStateRoot()
			try FileManager.default.createDirectory(at: state, withIntermediateDirectories: true)
			let database = state.appendingPathComponent("agentdeck.sqlite3")
			if !FileManager.default.fileExists(atPath: database.path) {
				try Data().write(to: database, options: .withoutOverwriting)
			}
			let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner),
				snapshotStore: nil, wallNow: { now }, restoreFirstFallback: .seconds(10))
			defer { coordinator.stopAppWork() }
			// A restore must not publish even transiently before bootstrap clears the notice.
			@MainActor final class RestoreProbe { var changed = false }
			let probe = RestoreProbe()
			withObservationTracking { _ = coordinator.usageRoundObservation } onChange: {
				MainActor.assumeIsolated { probe.changed = true }
			}
			await process.holdNext(after: 1)
			let startup = coordinator.startInitialRefresh()
			await process.waitForHold()
			XCTAssertFalse(probe.changed, "\(id) published a count before the new bootstrap returned")
			XCTAssertEqual(coordinator.servingHeader, restored.header, id)
			XCTAssertEqual(coordinator.latestSnapshot, restored.payload, id)
			XCTAssertNil(coordinator.usageRoundObservation, id)
			let calls = await process.calls
			XCTAssertEqual(calls.count, 2, id)
			XCTAssertTrue(calls.first?.contains("snapshot") == true, id)
			XCTAssertTrue(calls.last?.contains("bootstrap") == true, id)
			await process.release()
			await startup.value
			XCTAssertEqual(coordinator.state, .ready(current.payload), id)
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, expected, id)
		}

		try await launch(restoring: saved, id: "schema-40-startup", count: "3", expected: 3)
		try await launch(restoring: current, id: "restart-after-3", count: "0", expected: nil)
	}

	func testUsageRoundFailureDoesNotCreateOrRedateSnapshots() async throws {
		let saved = try servingCoordinatorFixture(id: "restored", full: true,
			generationChanges: ["core_schema": 40], time: "09:00:00", quotaUnavailable: true)
		let fresh = try servingCoordinatorFixture(id: "fresh", full: true, generationChanges: ["core_schema": DesktopServingGenerationV2.maximumSupportedCoreSchema],
			freshness: "current", quotaUnavailable: true)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: fresh.header.generatedAt))
		for scenario in ["empty", "old", "new"] {
			let failure = usageRoundStream(scan: false, session: "failed", round: "failure")
			let lines = try (scenario == "new" ? usageRoundPublication(fresh) : Data()) + failure
			var outputs: [TestHelperBehavior] = []
			if scenario == "old" {
				outputs.append(.output(.init(exitStatus: 0, stdout: try usageRoundPublication(saved) + usageRoundStream(scan: false))))
			}
			outputs.append(.output(.init(exitStatus: 1, stdout: lines, stderr: usageRoundFailure(scan: false))))
			let runner = try usageRoundRunner(UsageRoundProcess(outputs))
			let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner), snapshotStore: nil, wallNow: { now })
			if scenario == "old" { await coordinator.requestExplicitManualRefresh() }
			await coordinator.requestExplicitManualRefresh()
			let expected = scenario == "empty" ? nil : (scenario == "old" ? saved : fresh)
			for _ in 0..<100 where coordinator.servingHeader != expected?.header { await Task.yield() }
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
			XCTAssertEqual(coordinator.latestSnapshot, expected?.payload)
			XCTAssertEqual(coordinator.servingHeader, expected?.header)
			XCTAssertEqual(coordinator.state, .degraded(previous: expected?.payload, issue: .helper(.nonZeroExit(1))))
		}
	}

	func testUsageRoundSupersededBootstrapCannotReplay() async throws {
		let a = try servingCoordinatorFixture(id: "first", full: true, time: "09:00:00", quotaUnavailable: true)
		let b = try servingCoordinatorFixture(id: "second", full: true, quotaUnavailable: true)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: b.header.generatedAt))
		let first = try usageRoundPublication(a) + usageRoundStream(scan: false, round: "A")
		let second = try usageRoundPublication(b) + usageRoundStream(scan: false, count: "1", round: "B")
		func terminal(_ id: String) throws -> Data {
			let stream = usageRoundStream(scan: false, round: id)
			return try Data(XCTUnwrap(stream.split(separator: 10).last)) + Data([10])
		}
		// Inject delayed delivery independently of the Go request receipt.
		// A normal App invocation allocates a fresh request ID.
		for (name, replay, expected) in [
			("full A", first, nil as Int64?),
			("terminal A", try terminal("A"), nil),
			("terminal C", try terminal("C"), 3),
		] {
			let process = UsageRoundProcess([first, second, replay].map { .output(.init(exitStatus: 0, stdout: $0)) })
			let runner = try usageRoundRunner(process)
			let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner), snapshotStore: nil, wallNow: { now })
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 1)
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, expected, name)
			if replay == first {
				XCTAssertEqual(coordinator.servingHeader, a.header)
				XCTAssertEqual(coordinator.state, .ready(a.payload))
			} else {
				XCTAssertEqual(coordinator.servingHeader, b.header)
				XCTAssertEqual(coordinator.state, .degraded(previous: b.payload, issue: .helper(.malformedOutput)))
			}
			coordinator.stopAppWork()
			XCTAssertNil(coordinator.usageRoundObservation)
		}
	}

	func testUsageRoundInterveningScansDoNotForgetBootstrapIdentity() async throws {
		// Exercise both private adapters on the same coordinator. A given App
		// normally uses one host mode throughout its lifetime.
		@MainActor final class MixedHost: DesktopSnapshotRefreshing {
			let runner: EmbeddedHelperRunner
			var useScan = false
			init(_ runner: EmbeddedHelperRunner) { self.runner = runner }
			func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
				if useScan { return try await runner.snapshot(recentLimit: recentLimit) }
				let full = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
				guard let full else { throw HelperExecutionError.malformedOutput }
				return full.payload
			}
		}
		let snapshot = try servingCoordinatorFixture(id: "retained", full: true)
		let prefix = try usageRoundPublication(snapshot)
		func bootstrap(_ id: String, _ count: String?) -> TestHelperBehavior {
			.output(.init(exitStatus: 0, stdout: prefix + usageRoundStream(scan: false, count: count, round: id)))
		}
		let a = bootstrap("opaque-z", "3")
		let scan = TestHelperBehavior.output(.init(exitStatus: 0, stdout: usageRoundStream(scan: true, count: "2")))
		let response = TestHelperBehavior.output(.init(exitStatus: 0, stdout: try JSONEncoder().encode(snapshot.payload)))
		let process = UsageRoundProcess([a, scan, response, scan, response, bootstrap("zero", "0"),
			bootstrap("absent", nil), .helperError(.timedOut), a, bootstrap("opaque-a", "3")])
		let host = try MixedHost(usageRoundRunner(process))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		let expected: [Int64?] = [3, 2, 2, nil, nil, nil, nil, 3]
		for (index, count) in expected.enumerated() {
			host.useScan = index == 1 || index == 2
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, count, "call \(index)")
		}
	}

	func testUsageRoundClearsAtActualStartAndNeverReplays() async throws {
		let snapshot = try servingCoordinatorFixture(id: "current", full: true,
			generationChanges: ["core_schema": DesktopServingGenerationV2.maximumSupportedCoreSchema], quotaUnavailable: true)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: snapshot.header.generatedAt))
		let prefix = try usageRoundPublication(snapshot)
		func success(_ count: String, _ round: String) -> TestHelperBehavior {
			.output(.init(exitStatus: 0, stdout: prefix + usageRoundStream(scan: false, count: count, round: round)))
		}
		let process = UsageRoundProcess([success("3", "one"), success("1", "two"), success("4", "two"),
			success("3", "three"), success("0", "four"), success("1", "five")])
		let runner = try usageRoundRunner(process)
		let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner), snapshotStore: nil, wallNow: { now })
		await coordinator.requestFullRefresh(trigger: .startup)
		XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
		await coordinator.requestLocalQuotaRefresh()
		XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
		await process.holdNext()
		let refresh = Task { await coordinator.requestExplicitManualRefresh() }
		await process.waitForHold()
		XCTAssertNil(coordinator.usageRoundObservation)
		XCTAssertEqual(coordinator.latestSnapshot, snapshot.payload)
		await process.release()
		await refresh.value
		XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 1)
		await coordinator.requestExplicitManualRefresh()
		XCTAssertNil(coordinator.usageRoundObservation, "replayed round ID")
		await coordinator.requestSettingsRefresh(requiresFollowUp: false)
		XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
		await coordinator.requestExplicitManualRefresh()
		XCTAssertNil(coordinator.usageRoundObservation)
		await process.holdNext()
		let stopped = Task { await coordinator.requestExplicitManualRefresh() }
		await process.waitForHold()
		coordinator.stopAppWork()
		await process.release()
		await stopped.value
		XCTAssertNil(coordinator.usageRoundObservation)
	}

	func testUsageRoundEarlyDeliveryIgnoresLateTerminalAndBatch() async throws {
		let snapshot = try servingCoordinatorFixture(id: "settled", full: true, quotaUnavailable: true)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: snapshot.header.generatedAt))
		let head = try usageRoundPublication(snapshot) + usageRoundStream(scan: false)
		let batch = Data(#"{"schema_version":2,"command":"desktop.bootstrap","type":"session_scope_batch","data":{}}"#.utf8)
		let process = HeldBootstrapProcess(head: head.split(separator: 10).map { Data($0) },
			tail: usageRoundStream(scan: false, count: "9", round: "late").split(separator: 10).map { Data($0) } + [batch])
		let runner = try usageRoundRunner(process)
		let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner), snapshotStore: nil, wallNow: { now })
		await coordinator.requestExplicitManualRefresh()
		XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
		process.release()
		let batchResult = await runner.widgetSessionScopeDelivered(publication: snapshot.header.publicationID)
		XCTAssertNil(batchResult)
		XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
		XCTAssertEqual(coordinator.state, .ready(snapshot.payload))
	}

	func testUsageRoundPairedGoStreams() async throws {
		// The paired run replays byte-for-byte output from TestUsageRoundStreams.
		// Standalone XCTest also covers both adapters without a Go toolchain.
		let directory = ProcessInfo.processInfo.environment["AGENTDECK_USAGE_ROUND_TEST_DIR"]
		for scan in [false, true] {
			let name = scan ? "scan" : "desktop.bootstrap"
			let data: Data
			if let directory {
				data = try Data(contentsOf: URL(fileURLWithPath: directory).appendingPathComponent(name + ".ndjson"))
			} else if scan {
				data = Data(#"""
				{"schema_version":1,"command":"scan","generated_at":"2026-08-13T10:00:00Z","type":"progress","scope":"both","data":{"sequence":2,"stage":"completed","usage":{"state":"completed","committed":2,"skipped":0},"session":{"state":"completed","committed":2,"skipped":0}},"partial":false}
				{"schema_version":1,"command":"scan","generated_at":"2026-08-13T10:00:00Z","type":"result","scope":"both","data":{"scope":"both","usage":{"state":"completed","changes":{"malformed":3}},"session":{"state":"completed"}},"partial":false}
				"""#.utf8)
			} else {
				var bytes = try JSONSerialization.data(withJSONObject: ["schema_version": 2, "command": name, "type": "publication",
					"data": JSONSerialization.jsonObject(with: JSONEncoder().encode(servingCoordinatorFixture(id: "full", full: true)))])
				bytes.append(10)
				bytes.append(Data(#"{"schema_version":2,"command":"desktop.bootstrap","type":"terminal","data":{"round_id":"a","usage":{"state":"completed","changes":{"malformed":3}},"session":{"state":"completed"}}}"#.utf8))
				data = bytes
			}
			let snapshot = try JSONSerialization.data(withJSONObject: JSONSerialization.jsonObject(with: desktopFixtureData("snapshot-complete.json")))
			let process = UsageRoundProcess([.output(.init(exitStatus: 0, stdout: data)), .output(.init(exitStatus: 0, stdout: snapshot))])
			let runner = try usageRoundRunner(process)
			let host: any DesktopSnapshotRefreshing = scan ? UsageRoundScanHost(runner) : DesktopHost(runner: runner)
			let now = directory == nil ? try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z")) : Date()
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
			await coordinator.requestFullRefresh(trigger: .manual)
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3, name)
			XCTAssertEqual(coordinator.usageRoundObservation?.hasSourceIssues, false, name)
			if case .ready = coordinator.state {} else { XCTFail("unchanged success path: " + name) }
			let calls = await process.calls
			XCTAssertEqual(calls.count, scan ? 2 : 1)
			XCTAssertEqual(calls.first.map { Array($0.prefix { $0 != "--request-id" }) }, ["--format", "ndjson"] + name.components(separatedBy: "."))
		}
	}
}

// MARK: Quota publication order

extension DesktopRefreshCoordinatorTests {
	func testQuotaKeyResetWithdrawsWarmState() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let warm = try rig.keyResetFrame("warm", from: frames)
		let reset = try rig.keyResetFrame("reset", from: frames)
		let missing = try rig.keyResetFrame("missing", from: frames)
		let same = try rig.keyResetFrame("reverified", from: frames)
		let successor = try rig.keyResetFrame("successor", from: frames)
		let coordinator = rig.coordinator(initial: warm)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), 38)
		XCTAssertEqual(try rig.widgetValue("antigravity"), 38)
		XCTAssertNotNil(rig.record(coordinator, client: "antigravity")?.identity.value)
		let codex = try XCTUnwrap(rig.record(coordinator, client: "codex"))
		let claude = try XCTUnwrap(rig.record(coordinator))

		await rig.deliver(try rig.keyResetFrame("unknown", from: frames), to: coordinator)
		XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), 38)
		XCTAssertNil(rig.record(coordinator, client: "antigravity")?.identity.value)
		let foreign = try QuotaPublicationRig(directory: storeDirectory())
		await rig.deliver(try rig.keyResetFrame("reset", from: frames, root: foreign.rootID), to: coordinator)
		await rig.deliver(try rig.keyResetFrame("reset", from: frames, answer: false), to: coordinator)
		XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), 38)
		XCTAssertEqual(try rig.widgetValue("antigravity"), 38)
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))

		XCTAssertNil(reset.projection.value)
		XCTAssertEqual(reset.delivery?.transaction?.revision, warm.delivery?.transaction?.revision)
		await rig.deliver(reset, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
		XCTAssertNil(rig.record(coordinator, client: "antigravity")?.identity.value)
		XCTAssertEqual(rig.record(coordinator, client: "antigravity")?.quotaContext.value?.reason, .identityKeyReset)
		XCTAssertNil(try rig.widgetValue("antigravity"))
		XCTAssertEqual(rig.record(coordinator, client: "codex"), codex)
		XCTAssertEqual(rig.record(coordinator), claude)
		XCTAssertEqual(try rig.widgetValue("codex"), 26)
		XCTAssertEqual(try rig.widgetValue("claude"), 46)
		let receipt = try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"])
		XCTAssertFalse(receipt.allowed)
		XCTAssertNil(receipt.rejectedThrough)
		let savedVeto = try Data(contentsOf: rig.vetoFile)

		await rig.deliver(warm, to: coordinator)
		await rig.deliver(missing, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
		XCTAssertNil(try rig.widgetValue("antigravity"))
		coordinator.stopAppWork()

		// Start with a fresh Widget store so only the private file carries the
		// prior denial. The producer still reports the same database revision.
		let restartedStore = AppGroupSnapshotStore(directoryURL: storeDirectory())
		await rig.source.set(nil)
		let restarted = rig.coordinator(initial: missing, replacementStore: restartedStore)
		defer { restarted.stopAppWork() }
		await restarted.startInitialRefresh().value
		XCTAssertNil(rig.visible(restarted, client: "antigravity"))
		let originalContext = try XCTUnwrap(reset.clients.first { $0.client == "antigravity" }?.quotaContext.value)
		XCTAssertEqual(rig.record(restarted, client: "antigravity")?.quotaContext.value, originalContext)
		XCTAssertEqual(try Data(contentsOf: rig.vetoFile), savedVeto)
		XCTAssertEqual(rig.visible(restarted, client: "codex"), 26)
		XCTAssertEqual(rig.visible(restarted), 46)
		XCTAssertFalse(try XCTUnwrap(restartedStore.quotaState().receipts.clients["antigravity"]).allowed)

		await rig.deliver(same, to: restarted)
		XCTAssertNil(rig.visible(restarted, client: "antigravity"))
		XCTAssertEqual(try Data(contentsOf: rig.vetoFile), savedVeto)
		await rig.deliver(try rig.keyResetFrame("committed", from: frames), to: restarted)
		XCTAssertNil(rig.visible(restarted, client: "antigravity"))
		await rig.deliver(successor, to: restarted)
		XCTAssertEqual(rig.visible(restarted, client: "antigravity"), 73)
		await rig.deliver(reset, to: restarted)
		XCTAssertEqual(rig.visible(restarted, client: "antigravity"), 73)
		XCTAssertEqual(try restartedStore.read().subscription.clients.first { $0.client == "antigravity" }?.windows.first?.usedPercent, 73)
		restarted.stopAppWork()

		// Even without the Widget receipt, the observed committed reset has
		// left a higher generation in the same root's private file.
		await rig.source.set(nil)
		let cold = rig.coordinator(initial: reset, replacementStore: AppGroupSnapshotStore(directoryURL: storeDirectory()))
		defer { cold.stopAppWork() }
		await cold.startInitialRefresh().value
		XCTAssertNil(rig.record(cold, client: "antigravity"))
		XCTAssertEqual(rig.visible(cold, client: "codex"), 26)
	}

	func testQuotaKeyResetOnFirstReadBackFromPausedRoute() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let warm = try rig.keyResetFrame("before pause", from: frames)
		let paused = try rig.keyResetFrame("paused", from: frames)
		let reset = try rig.keyResetFrame("reset on return", from: frames)
		let coordinator = rig.coordinator(initial: warm, following: reset)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), 38)
		await rig.deliver(paused, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))

		await rig.source.set(nil)
		await coordinator.requestFullRefresh(trigger: .manual)
		XCTAssertEqual(rig.record(coordinator, client: "antigravity")?.quotaContext.value?.reason, .identityKeyReset)
		XCTAssertNil(try rig.widgetValue("antigravity"))
		XCTAssertEqual(try rig.widgetValue("claude"), 46)
		XCTAssertEqual(try rig.widgetValue("codex"), 26)
		XCTAssertTrue(FileManager.default.fileExists(atPath: rig.vetoFile.path))
		await rig.deliver(warm, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
	}

	func testQuotaKeyResetKeepsCarriedAntigravityWindowWithdrawnAfterPause() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let warm = try rig.keyResetFrame("carry warm", from: frames)
		let reset = try rig.keyResetFrame("carry reset", from: frames)
		let paused = try rig.keyResetFrame("carry pause", from: frames)
		let resumed = try rig.keyResetFrame("carry resumed", from: frames)
		let committed = try rig.keyResetFrame("carry committed", from: frames)
		let successor = try rig.keyResetFrame("carry successor", from: frames)
		let successorMissing = try rig.keyResetFrame("carry successor missing", from: frames)
		let resetContext = try XCTUnwrap(reset.clients.first { $0.client == "antigravity" }?.quotaContext.value)
		let resumedRecord = try XCTUnwrap(resumed.clients.first { $0.client == "antigravity" })
		XCTAssertEqual(resumedRecord.delivery?.comparison, .incomparable)
		XCTAssertEqual(resumedRecord.windows.first?.usedPercent, 38)

		let coordinator = rig.coordinator(initial: warm)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(try rig.widgetValue("antigravity"), 38)
		await rig.deliver(reset, to: coordinator)
		let savedVeto = try Data(contentsOf: rig.vetoFile)
		await rig.deliver(paused, to: coordinator)
		await rig.deliver(resumed, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
		XCTAssertNil(try rig.widgetValue("antigravity"))
		XCTAssertEqual(rig.record(coordinator, client: "antigravity")?.quotaContext.value, resetContext)
		XCTAssertEqual(try Data(contentsOf: rig.vetoFile), savedVeto,
			"route recovery with a missing key is not a new permanent generation fence")
		XCTAssertEqual(try rig.widgetValue("codex"), 26)
		XCTAssertEqual(try rig.widgetValue("claude"), 46)
		coordinator.stopAppWork()

		// Cold installation must enforce the veto without a Widget receipt.
		await rig.source.set(nil)
		let group = AppGroupSnapshotStore(directoryURL: storeDirectory())
		let restarted = rig.coordinator(initial: resumed, replacementStore: group)
		defer { restarted.stopAppWork() }
		await restarted.startInitialRefresh().value
		XCTAssertNil(rig.visible(restarted, client: "antigravity"))
		XCTAssertEqual(rig.record(restarted, client: "antigravity")?.quotaContext.value, resetContext)
		XCTAssertFalse(try XCTUnwrap(group.quotaState().receipts.clients["antigravity"]).allowed)
		await rig.deliver(committed, to: restarted)
		await rig.deliver(successor, to: restarted)
		XCTAssertEqual(rig.visible(restarted, client: "antigravity"), 73)
		XCTAssertTrue(try XCTUnwrap(group.quotaState().receipts.clients["antigravity"]).allowed)
		await rig.deliver(successorMissing, to: restarted)
		XCTAssertEqual(rig.visible(restarted, client: "antigravity"), 73)
		XCTAssertNil(rig.record(restarted, client: "antigravity")?.identity.value)
		restarted.stopAppWork()

		// A cold launch cannot inherit the previous process's admission.
		await rig.source.set(nil)
		let nextGroup = AppGroupSnapshotStore(directoryURL: storeDirectory())
		let recovered = rig.coordinator(initial: successorMissing, replacementStore: nextGroup)
		defer { recovered.stopAppWork() }
		await recovered.startInitialRefresh().value
		XCTAssertNil(rig.visible(recovered, client: "antigravity"))
		XCTAssertNil(rig.record(recovered, client: "antigravity")?.identity.value)
		XCTAssertFalse(try XCTUnwrap(nextGroup.quotaState().receipts.clients["antigravity"]).allowed)

		let withoutVeto = try QuotaPublicationRig(directory: storeDirectory())
		let ordinary = withoutVeto.coordinator(initial: try withoutVeto.keyResetFrame("carry resumed", from: frames))
		defer { ordinary.stopAppWork() }
		await ordinary.startInitialRefresh().value
		XCTAssertEqual(withoutVeto.visible(ordinary, client: "antigravity"), 38)
		XCTAssertNil(withoutVeto.record(ordinary, client: "antigravity")?.identity.value)
	}

	func testAntigravityKeepsAdmittedSameGenerationReadingOnlyWhileWarm() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let warm = try rig.keyResetFrame("warm", from: frames)
		let committed = try rig.keyResetFrame("committed", from: frames)
		let successor = try rig.keyResetFrame("successor", from: frames)
		let missing = try rig.keyResetFrame("successor missing", from: frames)
		let malformed = try rig.keyResetFrame("successor invalid", from: frames)
		let recovered = try rig.keyResetFrame("successor recovered", from: frames)
		let coordinator = rig.coordinator(initial: warm)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		await rig.deliver(try rig.keyResetFrame("reset", from: frames), to: coordinator)
		await rig.deliver(committed, to: coordinator)
		await rig.deliver(successor, to: coordinator)
		let admitted = try XCTUnwrap(rig.record(coordinator, client: "antigravity"))
		let observedAt = try XCTUnwrap(admitted.windows.first?.observedAt)
		XCTAssertEqual(admitted.delivery?.generation, committed.clients.first { $0.client == "antigravity" }?.delivery?.generation)
		XCTAssertTrue(admitted.attributionConfirmed)
		XCTAssertEqual(try rig.widgetValue("antigravity"), 73)
		for candidate in [missing, malformed] {
			await rig.deliver(candidate, to: coordinator)
			let kept = try XCTUnwrap(rig.record(coordinator, client: "antigravity"))
			let widget = try XCTUnwrap(rig.store.read().subscription.clients.first { $0.client == "antigravity" })
			XCTAssertEqual(kept.windows.first?.usedPercent, 73)
			XCTAssertEqual(kept.windows.first?.observedAt, observedAt)
			XCTAssertNil(kept.identity.value)
			XCTAssertNil(kept.planDisplay.value)
			XCTAssertFalse(kept.attributionConfirmed)
			XCTAssertEqual(widget.windows.first?.usedPercent, 73)
			XCTAssertEqual(widget.windows.first?.observedAt, observedAt)
			XCTAssertNil(widget.identity.value)
			XCTAssertNil(widget.planDisplay.value)
			XCTAssertFalse(widget.attributionConfirmed)
			XCTAssertTrue(try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"]).allowed)
		}
		let veto = try Data(contentsOf: rig.vetoFile)
		coordinator.stopAppWork()

		await rig.source.set(nil)
		let restarted = rig.coordinator(initial: malformed)
		defer { restarted.stopAppWork() }
		await restarted.startInitialRefresh().value
		XCTAssertNil(rig.visible(restarted, client: "antigravity"))
		XCTAssertNil(try rig.widgetValue("antigravity"))
		let cold = try XCTUnwrap(rig.record(restarted, client: "antigravity"))
		XCTAssertEqual(cold.quotaContext.value?.reason, .identityKeyReset)
		XCTAssertEqual(try rig.store.read().subscription.clients.first { $0.client == "antigravity" }?.quotaContext.value?.reason,
			.identityKeyReset)
		XCTAssertEqual(try Data(contentsOf: rig.vetoFile), veto)
		XCTAssertEqual(try rig.widgetValue("codex"), 26)
		XCTAssertEqual(try rig.widgetValue("claude"), 46)

		await rig.deliver(recovered, to: restarted)
		let next = try XCTUnwrap(rig.record(restarted, client: "antigravity"))
		XCTAssertEqual(next.windows.first?.usedPercent, 81)
		XCTAssertNotEqual(next.windows.first?.observedAt, observedAt)
		XCTAssertTrue(next.attributionConfirmed)
		XCTAssertNotNil(next.identity.value)
		XCTAssertEqual(try rig.widgetValue("antigravity"), 81)
		await rig.deliver(try rig.keyResetFrame("successor second reset", from: frames), to: restarted)
		await rig.deliver(try rig.keyResetFrame("successor second return", from: frames), to: restarted)
		XCTAssertNil(rig.visible(restarted, client: "antigravity"))
		XCTAssertNil(try rig.widgetValue("antigravity"))
	}

	func testAntigravityMissingKeyKeepsOnlyAdmittedMatchingWindows() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let warm = try rig.keyResetFrame("partial key loss warm", from: frames)
		let coordinator = rig.coordinator(initial: warm)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		for name in ["read time", "committed", "successor"] {
			await rig.deliver(try rig.keyResetFrame("partial key loss " + name, from: frames), to: coordinator)
		}
		let before = try XCTUnwrap(rig.record(coordinator, client: "antigravity"))
		let reading = try XCTUnwrap(before.windows.first)
		let observedAt = try XCTUnwrap(reading.observedAt)
		XCTAssertEqual(reading.usedPercent, 73)
		XCTAssertEqual(try rig.widgetValue("antigravity"), 73)
		let veto = try Data(contentsOf: rig.vetoFile)
		for (phase, sibling) in [("new sibling", 21.0), ("changed sibling", 91.0)] {
			if phase == "changed sibling" {
				let both = try rig.keyResetFrame("partial key loss admitted sibling", from: frames)
				await rig.deliver(both, to: coordinator)
				XCTAssertEqual(rig.record(coordinator, client: "antigravity")?.windows.compactMap(\.usedPercent), [73, 21])
			}
			let frame = try rig.keyResetFrame("partial key loss " + phase, from: frames)
			let incoming = try XCTUnwrap(frame.clients.first { $0.client == "antigravity" })
			XCTAssertEqual(incoming.delivery?.comparison, .incomparable)
			XCTAssertEqual(incoming.windows.compactMap(\.usedPercent), [73, sibling])
			XCTAssertNotEqual(incoming.observedAt, observedAt)
			await rig.deliver(frame, to: coordinator)

			let menu = try XCTUnwrap(rig.record(coordinator, client: "antigravity"))
			let widget = try XCTUnwrap(rig.store.read().subscription.clients.first { $0.client == "antigravity" })
			XCTAssertEqual(menu.windows.map(\.key), [reading.key])
			XCTAssertEqual(widget.windows.map(\.key), [reading.key])
			XCTAssertEqual(menu.windows.first?.usedPercent, 73)
			XCTAssertEqual(widget.windows.first?.usedPercent, 73)
			XCTAssertEqual(menu.windows.first?.observedAt, observedAt)
			XCTAssertEqual(widget.windows.first?.observedAt, observedAt)
			XCTAssertEqual(menu.observedAt, observedAt)
			XCTAssertEqual(widget.observedAt, observedAt)
			XCTAssertEqual(menu.tightestWindowKey, reading.key)
			XCTAssertEqual(widget.tightestWindowKey, reading.key)
			XCTAssertNil(menu.identity.value)
			XCTAssertNil(widget.identity.value)
			XCTAssertFalse(menu.attributionConfirmed)
			XCTAssertFalse(widget.attributionConfirmed)
			XCTAssertTrue(try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"]).allowed)
			XCTAssertEqual(try Data(contentsOf: rig.vetoFile), veto)
		}
	}

	func testAntigravityObservesCommittedResetWhileRouteIsUnknown() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let active = try rig.keyResetFrame("unknown route reset warm", from: frames)
		let reset = try rig.keyResetFrame("unknown route reset read time", from: frames)
		let committed = try rig.keyResetFrame("unknown route reset committed", from: frames)
		let unstamped = try rig.keyResetFrame("unknown route reset unstamped", from: frames)
		let successor = try rig.keyResetFrame("unknown route reset successor", from: frames)
		let coordinator = rig.coordinator(initial: active)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), 38)
		await rig.deliver(reset, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
		XCTAssertNil(reset.projection.value)
		XCTAssertNotNil(committed.projection.value)
		await rig.deliver(committed, to: coordinator)
		XCTAssertNil(try rig.widgetValue("antigravity"))
		let veto = try Data(contentsOf: rig.vetoFile)
		XCTAssertNil(unstamped.projection.value)
		await rig.deliver(unstamped, to: coordinator)
		XCTAssertEqual(try Data(contentsOf: rig.vetoFile), veto)
		let unreadablePeer = try rig.keyResetFrame("unknown route reset unknown peer", from: frames)
		XCTAssertNotNil(unreadablePeer.projection.value)
		await rig.deliver(unreadablePeer, to: coordinator)
		XCTAssertNil(try rig.widgetValue("antigravity"))
		XCTAssertEqual(try rig.widgetValue("claude"), 46)
		XCTAssertNil(rig.record(coordinator)?.identity.value)

		await rig.deliver(successor, to: coordinator)
		let activeSuccessor = try XCTUnwrap(rig.record(coordinator, client: "antigravity"))
		XCTAssertEqual(activeSuccessor.delivery?.generation, 1)
		XCTAssertEqual(activeSuccessor.windows.first?.usedPercent, 73)
		XCTAssertTrue(activeSuccessor.attributionConfirmed)
		XCTAssertNotNil(activeSuccessor.identity.value)
		XCTAssertEqual(try rig.widgetValue("antigravity"), 73)
		XCTAssertEqual(try rig.widgetValue("claude"), 46)
		XCTAssertEqual(try rig.widgetValue("codex"), 26)
	}

	func testAntigravityIdenticalWireRequiresObservedWriterCoverage() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		for (history, sawCoverage) in [("collision carried", false), ("collision fresh", false), ("collision fresh", true)] {
			let rig = try QuotaPublicationRig(directory: storeDirectory())
			let warm = try rig.keyResetFrame(history + " warm", from: frames)
			let reset = try rig.keyResetFrame(history + " reset", from: frames)
			let comparable = try rig.keyResetFrame(history + " comparable", from: frames)
			let missing = try rig.keyResetFrame(history + " missing", from: frames)
			let coordinator = rig.coordinator(initial: warm)
			defer { coordinator.stopAppWork() }
			await coordinator.startInitialRefresh().value
			XCTAssertEqual(try rig.widgetValue("antigravity"), 38)
			await rig.deliver(reset, to: coordinator)
			if sawCoverage {
				await rig.deliver(try rig.keyResetFrame(history + " committed", from: frames), to: coordinator)
			}
			let veto = try Data(contentsOf: rig.vetoFile)
			for frame in [comparable, missing] {
				await rig.deliver(frame, to: coordinator)
				let expected: Double? = sawCoverage ? 38 : nil
				XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), expected)
				XCTAssertEqual(try rig.widgetValue("antigravity"), expected)
				XCTAssertNil(rig.record(coordinator, client: "antigravity")?.identity.value)
				XCTAssertEqual(try Data(contentsOf: rig.vetoFile), veto)
			}
			coordinator.stopAppWork()
			await rig.source.set(nil)
			let restarted = rig.coordinator(initial: missing)
			defer { restarted.stopAppWork() }
			await restarted.startInitialRefresh().value
			XCTAssertNil(rig.visible(restarted, client: "antigravity"))
			XCTAssertNil(try rig.widgetValue("antigravity"))
			XCTAssertFalse(try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"]).allowed)
		}
	}

	func testCodexFirstDatabaseFenceWithdrawsWidgetBeforeFirstSnapshot() async throws {
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let warm = try rig.keyResetFrame("codex before fence", from: frames)
		let fenced = try rig.keyResetFrame("codex first fence", from: frames)
		let original = rig.coordinator(initial: warm)
		await original.startInitialRefresh().value
		let before = try XCTUnwrap(rig.store.quotaState().receipts.clients["codex"])
		XCTAssertTrue(before.allowed)
		XCTAssertNil(before.rejectedThrough)
		XCTAssertEqual(try rig.widgetValue("codex"), 26)
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
		original.stopAppWork()

		let host = ControlledSnapshotRefresher(responses: [rig.page.replacingSubscription(fenced)])
		let coordinator = rig.coordinator(initial: warm, hostOverride: host)
		defer {
			host.resumeCall(1)
			coordinator.stopAppWork()
		}
		await rig.source.set(fenced)
		let run = coordinator.startInitialRefresh()
		await host.waitForCall(1)
		XCTAssertNil(coordinator.latestSnapshot)
		let refused = try XCTUnwrap(rig.store.quotaState().receipts.clients["codex"])
		XCTAssertFalse(refused.allowed)
		XCTAssertEqual(refused.reason, .contextChanged)
		XCTAssertEqual(refused.rejectedThrough, before.sequence)
		XCTAssertNil(try rig.widgetValue("codex"))
		XCTAssertEqual(try rig.widgetValue("claude"), 46)
		host.resumeCall(1)
		await run.value
	}

	func testQuotaPublicationRejectsGAfterCoordinatorObservesSuccessor() async throws {
		for withdrawal in [false, true] {
			let rig = try QuotaPublicationRig(directory: storeDirectory())
			let old = try rig.frame(.reading(37), revision: 20, generation: 0)
			let next = try rig.frame(.reading(74), revision: 27, generation: 1, sequence: 2)
			let late = try rig.frame(withdrawal ? .different : .reading(37), revision: 21, generation: 0)
			let coordinator = rig.coordinator(initial: old)
			await coordinator.startInitialRefresh().value
			let original = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
			rig.failWithdrawals.withLock { $0 = true }
			rig.failApprovals.withLock { $0 = true }
			await rig.deliver(next, to: coordinator)
			XCTAssertEqual(rig.visible(coordinator), 74)
			XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"], original,
				"the external receipt has not observed the successor")
			let deliveries = rig.widgetReloads
			await rig.deliver(late, to: coordinator)
			XCTAssertEqual(rig.visible(coordinator), 74)
			XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"], original)
			XCTAssertEqual(rig.widgetReloads, deliveries)
			XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
			let reads = await rig.source.readCount
			XCTAssertEqual(reads, 3)
			coordinator.stopAppWork()
		}
	}

	func testQuotaPublicationRejectsGAfterIndependentWidgetReceiptObservesSuccessor() async throws {
		for withdrawal in [false, true] {
			let rig = try QuotaPublicationRig(directory: storeDirectory())
			let old = try rig.frame(withdrawal ? .different : .reading(37), revision: 20, generation: 0)
			let successor = try rig.frame(.reading(75), revision: 27, generation: 1, sequence: 2)
			let independent = WidgetSnapshotPublisher(store: rig.store, now: { QuotaPublicationRig.instant })
			let seeded = await independent.publish(
				AppGroupDesktopSnapshotV1(envelope: rig.page.replacingSubscription(successor)), generation: 1
			)
			guard case .published = seeded else { return XCTFail("independent writer did not publish") }
			let receipt = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
			let coordinator = rig.coordinator(initial: old)
			await coordinator.startInitialRefresh().value
			XCTAssertNil(rig.visible(coordinator), "a cold App must withhold G against the receipt for G+1")
			XCTAssertEqual(try rig.widgetValue(), 75)
			XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"], receipt)
			XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
			await rig.deliver(successor, to: coordinator)
			XCTAssertEqual(rig.visible(coordinator), 75)
			coordinator.stopAppWork()
		}
	}

	func testQuotaPublicationAcceptedBoundaryBeforeSuccessorIsObserved() async throws {
		for withdrawal in [false, true] {
			let rig = try QuotaPublicationRig(directory: storeDirectory())
			let initial = try rig.frame(.reading(31), revision: 20, generation: 0)
			let unseenSuccessor = try rig.frame(.reading(75), revision: 27, generation: 1, sequence: 2)
			let g = try rig.frame(withdrawal ? .different : .reading(37), revision: 21, generation: 0)
			let coordinator = rig.coordinator(initial: initial)
			await coordinator.startInitialRefresh().value
			await rig.deliver(g, to: coordinator)
			// Accepted boundary: a producer may already have committed G+1.
			// Without the reply or an authorization receipt, the App judges G.
			XCTAssertEqual(rig.visible(coordinator), withdrawal ? nil : 37)
			XCTAssertEqual(try rig.widgetValue(), withdrawal ? nil : 37)
			let before = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
			XCTAssertEqual(before.generation, 0)
			XCTAssertEqual(before.allowed, !withdrawal)
			await rig.deliver(unseenSuccessor, to: coordinator)
			XCTAssertEqual(rig.visible(coordinator), 75)
			XCTAssertEqual(try rig.widgetValue(), 75)
			let after = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
			XCTAssertEqual(after.generation, 1)
			XCTAssertTrue(after.allowed)
			coordinator.stopAppWork()
		}
	}

	func testQuotaVetoSurvivesUnreadableComparisonAndRestart() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let old = try rig.frame(.reading(41), revision: 20, generation: 0)
		let refused = try rig.frame(.different, revision: 21, generation: 0, projection: false)
		let retryOfG = try rig.frame(.reading(59), revision: 22, generation: 0)
		let sameRootUnreadable = try rig.frame(.unreadable, revision: 23, generation: 0)
		var coordinator = rig.coordinator(initial: old)
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(rig.visible(coordinator), 41)
		await rig.deliver(refused, to: coordinator)
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertNil(try rig.widgetValue())
		let mode = try FileManager.default.attributesOfItem(atPath: rig.vetoFile.path)[.posixPermissions] as? NSNumber
		XCTAssertEqual(mode?.intValue, 0o600)
		let receipt = try Data(contentsOf: rig.vetoFile)
		await rig.deliver(sameRootUnreadable, to: coordinator)
		await rig.deliver(retryOfG, to: coordinator)
		XCTAssertNil(rig.visible(coordinator))
		coordinator.stopAppWork()
		// Separate Widget storage isolates the private veto from the existing
		// App Group denial. The new coordinator has to load the file itself.
		let restartedStore = AppGroupSnapshotStore(directoryURL: storeDirectory())
		coordinator = rig.coordinator(initial: retryOfG, replacementStore: restartedStore)
		await coordinator.startInitialRefresh().value
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertFalse(try XCTUnwrap(restartedStore.quotaState().receipts.clients["claude"]).allowed)
		XCTAssertEqual(try Data(contentsOf: rig.vetoFile), receipt)
		await rig.deliver(try rig.frame(.reading(82), revision: 24, generation: 1), to: coordinator)
		XCTAssertEqual(rig.visible(coordinator), 82)
		coordinator.stopAppWork()
	}

	func testQuotaWarmUnreadableRootAndSameRootSettingsFailureUseDifferentFallbacks() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let source = try rig.frame(.reading(43), revision: 21, generation: 0)
		let cold = try rig.frame(.unreadable, revision: 20, generation: 0)
		let warm = try rig.frame(.unreadable, revision: 22, generation: 0)
		let unverified = try rig.frame(.unverified, revision: 23, generation: 0)
		let coordinator = rig.coordinator(initial: cold)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(coordinator.latestSnapshot?.data.subscription.available, false)
		await rig.deliver(source, to: coordinator)
		let verified = try XCTUnwrap(rig.record(coordinator))
		XCTAssertEqual(rig.visible(coordinator), 43)
		XCTAssertNotNil(verified.identity.value)
		await rig.deliver(warm, to: coordinator)
		let anonymous = try XCTUnwrap(rig.record(coordinator))
		XCTAssertEqual(anonymous.windows.first?.usedPercent, 43)
		XCTAssertEqual(anonymous.windows.first?.observedAt, verified.windows.first?.observedAt)
		XCTAssertNil(anonymous.identity.value)
		XCTAssertNil(anonymous.displayPlanShortName)
		XCTAssertFalse(anonymous.attributionConfirmed)
		XCTAssertEqual(try rig.widgetValue(), 43)
		await rig.deliver(unverified, to: coordinator)
		XCTAssertEqual(coordinator.latestSnapshot?.data.subscription.available, false)
		XCTAssertNil(try rig.widgetValue())
		await rig.deliver(try rig.frame(.reading(43), revision: 24, generation: 0), to: coordinator)
		XCTAssertEqual(rig.visible(coordinator), 43)
		XCTAssertEqual(try rig.widgetValue(), 43)
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
	}

	func testQuotaRoutePauseCanRecoverWithoutAnAccountVeto() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(44), revision: 20, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let readAt = rig.record(coordinator)?.windows.first?.observedAt
		await rig.deliver(try rig.frame(.routePause, revision: 21, generation: 0), to: coordinator)
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertNil(try rig.widgetValue())
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
		await rig.deliver(try rig.frame(.reading(44), revision: 22, generation: 0), to: coordinator)
		XCTAssertEqual(rig.visible(coordinator), 44)
		XCTAssertEqual(rig.record(coordinator)?.windows.first?.observedAt, readAt)
		XCTAssertEqual(try rig.widgetValue(), 44)
	}

	func testQuotaPauseUnverifiedRootAndClockOnlyReadsDoNotProbeAgain() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let initial = try rig.frame(.reading(45), revision: 20, generation: 0)
		let coordinator = rig.coordinator(initial: initial)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let before = await rig.source.refreshCount

		await rig.deliver(try rig.frame(.routePause, revision: 21, generation: 0), to: coordinator)
		let afterPause = await rig.source.refreshCount
		XCTAssertEqual(afterPause, before + 1)
		XCTAssertNil(try rig.widgetValue())
		await rig.deliver(try rig.frame(.unverified, revision: 22, generation: 0), to: coordinator)
		let afterUnverified = await rig.source.refreshCount
		XCTAssertEqual(afterUnverified, afterPause + 1)
		XCTAssertNil(try rig.widgetValue())

		let timely = try rig.frame(.reading(45), revision: 23, generation: 0, clockFlags: (false, false))
		await rig.deliver(timely, to: coordinator)
		XCTAssertEqual(try rig.widgetValue(), 45)
		let window = try XCTUnwrap(rig.record(coordinator)?.windows.first)
		let display = try XCTUnwrap(window.display)
		let expected = try XCTUnwrap(display.expectedUpdateAt.flatMap(DesktopTimestamp.date))
		let interval = try XCTUnwrap(display.effectiveIntervalSeconds)
		let expires = expected.addingTimeInterval(TimeInterval(interval))
		let reset = try XCTUnwrap(window.resetsAt.flatMap(DesktopTimestamp.date))
		XCTAssertFalse(display.expired)
		XCTAssertFalse(display.previousPeriod)
		XCTAssertLessThan(rig.clock.wallNow, expires)
		XCTAssertLessThan(expires, reset)

		let beforeClock = await rig.source.refreshCount
		let publication = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"]?.publicationID)
		rig.clock.advanceWall(by: 11 * 60)
		XCTAssertGreaterThan(rig.clock.wallNow, expires)
		XCTAssertLessThan(rig.clock.wallNow, reset)
		XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"]?.publicationID, publication)

		// Recovery actively fetches the read-only projection. The fake
		// helper returns the time state that the Go producer projects.
		for (index, previous) in [false, true].enumerated() {
			if previous {
				rig.clock.advanceWall(by: 50 * 60)
				XCTAssertGreaterThan(rig.clock.wallNow, reset)
			}
			let frame = try rig.frame(.reading(45), revision: 24 + Int64(index), generation: 0,
				mono: 53_000 + Int64(index), clockFlags: (!previous, previous))
			await rig.source.set(frame)
			let beforeRead = await rig.source.readCount
			await coordinator.pauseQuotaDelivery()
			await coordinator.resumeQuotaDelivery()
			let afterRead = await rig.source.readCount
			let afterRefresh = await rig.source.refreshCount
			XCTAssertEqual(afterRead, beforeRead + 1)
			XCTAssertEqual(afterRefresh, beforeClock)
			let applied = try XCTUnwrap(rig.record(coordinator)?.windows.first?.display)
			XCTAssertEqual(applied.expired, !previous)
			XCTAssertEqual(applied.previousPeriod, previous)
			XCTAssertEqual(rig.visible(coordinator), 45)
		}
	}

	func testQuotaRecoveryReloadsSameValueOnceWithoutDispatchingAnotherProbe() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(45), revision: 20, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let before = rig.widgetReloads
		await rig.deliver(a, to: coordinator)
		XCTAssertEqual(rig.widgetReloads, before)
		await coordinator.pauseQuotaDelivery()
		await rig.clock.advance(1_200)
		XCTAssertEqual(rig.widgetReloads, before)
		XCTAssertEqual(try rig.widgetValue(), 45)
		let dispatches = await rig.source.refreshCount
		await coordinator.resumeQuotaDelivery()
		XCTAssertEqual(rig.widgetReloads, before + 1)
		let after = await rig.source.refreshCount
		XCTAssertEqual(after, dispatches)
		await rig.deliver(a, to: coordinator)
		XCTAssertEqual(rig.widgetReloads, before + 1)
	}

	func testQuotaWithdrawalRetriesUseRunningTimeAndStopAtConfirmedRefusal() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(52), revision: 20, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let oldEntry = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
		rig.failWithdrawals.withLock { $0 = true }
		await rig.deliver(try rig.frame(.different, revision: 21, generation: 0), to: coordinator)
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertTrue(try rig.store.quotaState().faults.marks(.withdrawalFailing, "claude", oldEntry))
		for _ in 0 ..< 10 { await rig.clock.advance(30) }
		await coordinator.pauseQuotaDelivery()
		await rig.clock.advance(1_200)
		XCTAssertFalse(try rig.store.quotaState().faults.marks(.expired, "claude", oldEntry))
		await coordinator.resumeQuotaDelivery()
		for _ in 0 ..< 9 { await rig.clock.advance(30) }
		XCTAssertTrue(try rig.store.quotaState().faults.marks(.withdrawalFailing, "claude", oldEntry))
		await rig.clock.advance(30)
		XCTAssertTrue(try rig.store.quotaState().faults.marks(.expired, "claude", oldEntry))
		XCTAssertNil(try rig.widgetValue())
		rig.failWithdrawals.withLock { $0 = false }
		await rig.clock.advance(30)
		XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"]?.allowed, false)
		let attempts = rig.withdrawalWrites.withLock { $0 }
		await rig.clock.advance(30)
		XCTAssertEqual(rig.withdrawalWrites.withLock { $0 }, attempts)
	}

	func testQuotaCorruptPrivateReceiptDoesNotManufactureAWithdrawal() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let old = try rig.frame(.reading(41), revision: 20, generation: 0)
		let corrupt = Data("incomplete".utf8)
		try corrupt.write(to: rig.vetoFile)
		try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: rig.vetoFile.path)
		let coordinator = rig.coordinator(initial: old)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(coordinator.latestSnapshot?.data.subscription.available, false)
		XCTAssertNil(try rig.store.quotaState().receipts.clients["claude"])
		XCTAssertEqual(try Data(contentsOf: rig.vetoFile), corrupt)
		// A separate verified read, rather than a cached reply, can
		// reconstruct the document from the current producer facts.
		await rig.deliver(try rig.frame(.reading(65), revision: 27, generation: 1, sequence: 2), to: coordinator)
		XCTAssertEqual(rig.visible(coordinator), 65)
		XCTAssertEqual(try rig.widgetValue(), 65)
		XCTAssertNotEqual(try Data(contentsOf: rig.vetoFile), corrupt)
		let dispatches = await rig.source.refreshCount
		XCTAssertEqual(dispatches, 2, "one startup and one requested refresh, without a compensating probe")
	}
}

@MainActor
private final class QuotaPublicationRig {
	typealias Object = [String: Any]

	enum Frame {
		case reading(Int)
		case claudeUsageWithoutLocalProof(Int)
		case different
		case committedClaudeSwitch
		case routePause
		case antigravityUnknown
		case codexContradiction
		case codexSignOut
		case antigravityReading(Int)
		case antigravityWithdrawal(DesktopQuotaWithdrawalV1.Reason)
		case unreadable
		case unverified
	}

	nonisolated static var instant: Date { Date(timeIntervalSince1970: 1_791_806_400) }
	let page: DesktopWireEnvelopeV1
	let store: AppGroupSnapshotStore
	let source = QuotaPublicationTestSource()
	let clock = QuotaPublicationTestClock()
	let root: URL
	let rootID: String
	let vetoFile: URL
	let failWithdrawals = OSAllocatedUnfairLock(initialState: false)
	let failApprovals = OSAllocatedUnfairLock(initialState: false)
	let withdrawalWrites = OSAllocatedUnfairLock(initialState: 0)
	private let reloads = OSAllocatedUnfairLock(initialState: 0)
	var widgetReloads: Int { reloads.withLock { $0 } }
	private let fixture: [String: Object]

	init(directory: URL) throws {
		let state = directory.appendingPathComponent("state")
		root = state
		vetoFile = state.appendingPathComponent("quota-withdrawals-v1.json")
		try FileManager.default.createDirectory(at: state, withIntermediateDirectories: true,
			attributes: [.posixPermissions: 0o700])
		var info = stat()
		guard lstat(state.path, &info) == 0 else { throw CocoaError(.fileNoSuchFile) }
		rootID = "\(UInt64(bitPattern: Int64(info.st_dev))):\(info.st_ino)"
		page = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json"))
		fixture = try XCTUnwrap(try JSONSerialization.jsonObject(with: desktopFixtureData("quota-presentation.json")) as? [String: Object])
		let fail = failWithdrawals
		let writes = withdrawalWrites
		let approvals = failApprovals
		store = AppGroupSnapshotStore(directoryURL: directory.appendingPathComponent("widget"),
			atomicReplace: { source, target in
				guard Darwin.rename(source.path, target.path) == 0 else { throw CocoaError(.fileWriteUnknown) }
			}, beforeQuotaOperation: { operation in
				switch operation {
				case .writeReceipts(.withdrawal):
					writes.withLock { $0 += 1 }
					if fail.withLock({ $0 }) { throw CocoaError(.fileWriteUnknown) }
				case .removeDraft:
					if fail.withLock({ $0 }) { throw CocoaError(.fileWriteUnknown) }
				case .writeReceipts(.approval):
					if approvals.withLock({ $0 }) { throw CocoaError(.fileWriteUnknown) }
				default: break
				}
			})
	}

	// Field combinations come from TestTask5RepairProductionQuotaShapes.
	// Revision counts database writes; Claude/Codex sequence counts quota
	// cycles; Antigravity writes all published windows with sequence zero.
	// These epoch labels represent distinct randomly generated database IDs.
	nonisolated static let firstEpoch: Int64 = 6_218_305_927_014_183_531
	nonisolated static let restoredEpoch: Int64 = 973_615_417_201_403_069

	func keyResetFrame(_ name: String, from frames: [String: DesktopSubscriptionSnapshotV1],
	                   root: String? = nil, answer: Bool = true) throws -> DesktopSubscriptionSnapshotV1 {
		let frame = try XCTUnwrap(frames[name])
		let delivery = try XCTUnwrap(frame.delivery)
		let request = try XCTUnwrap(delivery.requestID)
		// The receiving test directory has its own device and inode. Leave
		// the producer's epoch, revision, time, and per-client evidence intact.
		let bound = DesktopSubscriptionSnapshotV1(available: frame.available, reading: frame.reading, clients: frame.clients,
			projection: frame.projection, selectedClients: frame.selectedClients,
			delivery: .init(root: root ?? rootID, requestID: request, transaction: delivery.transaction))
		return answer ? bound.answering(request) : bound
	}

	func frame(_ type: Frame, revision: Int64, generation: Int64, projection: Bool = true,
	           sequence: Int64 = 1, epoch: Int64 = QuotaPublicationRig.firstEpoch, boot: String? = "test-boot",
	           mono: Int64 = 52_000, wireRoot: String? = nil,
	           clockFlags: (expired: Bool, previous: Bool)? = nil) throws -> DesktopSubscriptionSnapshotV1 {
		let key: String
		switch type {
		case .unreadable: key = "unreadable settings"
		case .unverified: key = "unverified root"
		case .different, .committedClaudeSwitch, .routePause: key = "rejections"
		case .reading, .claudeUsageWithoutLocalProof, .antigravityUnknown, .codexContradiction, .codexSignOut,
		     .antigravityReading, .antigravityWithdrawal: key = "readings"
		}
		var frame = try XCTUnwrap(fixture[key])
		var wire = try XCTUnwrap(frame["presentation"] as? Object)
		if key != "unverified root" {
			wire["root"] = wireRoot ?? rootID
			var stamp: Object = ["core_epoch": epoch, "revision": revision]
			if let boot {
				stamp["boot"] = boot
				stamp["mono"] = mono
			}
			wire["transaction"] = stamp
			wire["projection"] = projection && boot != nil ? stamp as Any : NSNull()
		}
		wire["request_id"] = NSNull()
		var clients = try XCTUnwrap(wire["clients"] as? [Object])
		if let index = clients.firstIndex(where: { $0["client"] as? String == "claude" }) {
			var record = clients[index]
			var delivery = try XCTUnwrap(record["delivery"] as? Object)
			switch type {
			case .antigravityReading, .antigravityWithdrawal, .codexContradiction, .codexSignOut:
				delivery["generation"] = 0
				delivery["sequence"] = 1
			default:
				delivery["generation"] = generation
				delivery["sequence"] = sequence
			}
			delivery["rejected_through"] = NSNull()
			if key == "readings" {
				let percent: Int
				switch type {
				case let .reading(value), let .claudeUsageWithoutLocalProof(value): percent = value
				default: percent = 46
				}
				var windows = try XCTUnwrap(record["windows"] as? [Object])
				windows[0]["used_percent"] = percent
				if let clockFlags {
					var display = try XCTUnwrap(windows[0]["display"] as? Object)
					display["expected_update_at"] = "2026-10-12T12:05:00Z"
					display["effective_interval_seconds"] = 300
					display["expired"] = clockFlags.expired
					display["previous_period"] = clockFlags.previous
					windows[0]["display"] = display
					windows[0]["observed_at"] = "2026-10-12T12:00:00Z"
					record["observed_at"] = windows[0]["observed_at"]
				}
				if case .claudeUsageWithoutLocalProof = type {
					delivery["comparison"] = "incomparable"
					record["source"] = "claude_usage_prose"
					for index in windows.indices { windows[index]["source"] = "claude_usage_prose" }
					record["attribution_confirmed"] = false
					record["plan"] = NSNull()
					record["identity"] = NSNull()
				} else {
					record["attribution_confirmed"] = true
					record["plan"] = "Max"
					record["identity"] = [
						"state": "identified", "freshness": "current", "source": "claude_local_config",
						"email_masked": "a***@example.test", "observed_at": "2026-10-12T11:00:00Z",
						"current_until": "2026-10-20T00:00:00Z", "quota_association": "confirmed",
					] as Object
				}
				record["windows"] = windows
			} else if case .different = type {
				delivery["reason"] = "context_changed"
				delivery["comparison"] = "different"
				record["quota_context"] = ["reason": "context_changed", "invalidated_at": "2026-10-12T12:00:00Z"]
			} else if case .committedClaudeSwitch = type {
				delivery["reason"] = "context_changed"
				delivery["comparison"] = NSNull()
				record["quota_context"] = ["reason": "context_changed", "invalidated_at": "2026-10-12T12:00:00Z"]
			} else {
				delivery["reason"] = "not_official"
				delivery["permanent"] = false
				delivery["comparison"] = NSNull()
				record["applicable"] = false
				record["applicable_reason"] = "not_official"
				record["quota_context"] = NSNull()
			}
			record["delivery"] = delivery
			clients[index] = record
		}
		// Keep peer dispositions independent of the targeted Claude withdrawal.
		if key == "rejections", let reading = fixture["readings"]?["presentation"] as? Object,
			let peers = reading["clients"] as? [Object] {
			clients = clients.filter { $0["client"] as? String == "claude" } +
				peers.filter { $0["client"] as? String != "claude" }
		}
		if case .antigravityUnknown = type, let index = clients.firstIndex(where: { $0["client"] as? String == "antigravity" }) {
			clients[index]["identity"] = NSNull()
			clients[index]["plan"] = NSNull()
			clients[index]["plan_display"] = NSNull()
			clients[index]["applicable_reason"] = "route_unknown"
			clients[index]["attribution_confirmed"] = false
			var windows = try XCTUnwrap(clients[index]["windows"] as? [Object])
			for i in windows.indices {
				var display = try XCTUnwrap(windows[i]["display"] as? Object)
				display["attributed"] = false
				windows[i]["display"] = display
			}
			clients[index]["windows"] = windows
			wire["projection"] = NSNull()
		}
		for index in clients.indices where clients[index]["client"] as? String == "codex" {
			var facts = try XCTUnwrap(clients[index]["delivery"] as? Object)
			facts["sequence"] = 1
			clients[index]["delivery"] = facts
		}
		if case .codexContradiction = type, let index = clients.firstIndex(where: { $0["client"] as? String == "codex" }) {
			var windows = try XCTUnwrap(clients[index]["windows"] as? [Object])
			windows[0]["used_percent"] = 69
			clients[index]["windows"] = windows
			clients[index]["identity"] = NSNull()
			clients[index]["plan"] = NSNull()
			clients[index]["plan_display"] = NSNull()
			clients[index]["attribution_confirmed"] = false
			var facts = try XCTUnwrap(clients[index]["delivery"] as? Object)
			facts["sequence"] = 2
			facts["rejected_through"] = 1
			clients[index]["delivery"] = facts
		}
		if case .codexSignOut = type, let i = clients.firstIndex(where: { $0["client"] as? String == "codex" }) {
			clients[i] = permanentWithdrawal(clients[i], reason: .signedOut, generation: 0, sequence: 3, rejected: 2)
		}
		if let i = clients.firstIndex(where: { $0["client"] as? String == "antigravity" }) {
			switch type {
			case let .antigravityWithdrawal(reason):
				clients[i] = permanentWithdrawal(clients[i], reason: reason, generation: generation, sequence: 0, rejected: nil)
			case let .antigravityReading(percent):
				var facts = try XCTUnwrap(clients[i]["delivery"] as? Object)
				facts["generation"] = generation
				facts["sequence"] = 0
				clients[i]["delivery"] = facts
				var windows = try XCTUnwrap(clients[i]["windows"] as? [Object])
				windows[0]["used_percent"] = percent
				clients[i]["windows"] = windows
			default: break
			}
		}
		wire["clients"] = clients
		frame["presentation"] = wire
		return try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self,
			from: JSONSerialization.data(withJSONObject: frame))
	}

	private func permanentWithdrawal(
		_ card: Object, reason: DesktopQuotaWithdrawalV1.Reason, generation: Int64, sequence: Int64, rejected: Int64?
	) -> Object {
		var record = card
		for key in ["identity", "plan", "plan_display", "observed_at", "source", "tightest_window_key",
		            "observed_reset_at", "failure", "failure_detail", "credits_reported"] {
			record.removeValue(forKey: key)
		}
		record["windows"] = [Object]()
		record["attribution_confirmed"] = false
		record["stale"] = false
		record["quota_context"] = ["reason": reason.rawValue, "invalidated_at": "2026-10-12T12:00:00Z"]
		record["delivery"] = [
			"kind": "withdrawal", "reason": reason.rawValue, "permanent": true,
			"generation": generation, "sequence": sequence,
			"rejected_through": rejected.map { $0 as Any } ?? NSNull(), "partial": false,
		] as Object
		return record
	}

	func coordinator(initial: DesktopSubscriptionSnapshotV1, following: DesktopSubscriptionSnapshotV1? = nil,
	                 hostOverride: (any DesktopSnapshotRefreshing)? = nil, replacementStore: AppGroupSnapshotStore? = nil,
	                 beforeCommit: @escaping @Sendable () async throws -> Void = {},
	                 didReloadQuota: @escaping @Sendable () -> Void = {}) -> DesktopRefreshCoordinator {
		let store = replacementStore ?? self.store
		let reloads = reloads
		let uptime = clock.uptime
		let wall = clock.wall
		let publisher = WidgetSnapshotPublisher(store: store, reloader: WidgetTimelineReloader { kinds in
			if kinds.contains(.quota) {
				reloads.withLock { $0 += 1 }
				didReloadQuota()
			}
		}, now: { wall.withLock { $0 } }, uptime: { uptime.withLock { $0 } }, beforeCommit: beforeCommit)
		var responses: [ScriptedSnapshotRefresher.Response] = [.snapshot(page.replacingSubscription(initial))]
		if let following { responses.append(.snapshot(page.replacingSubscription(following))) }
		let host = hostOverride ?? ScriptedSnapshotRefresher(responses: responses)
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: source, snapshotStore: store,
			wallNow: { wall.withLock { $0 } }, widgetPublisher: publisher)
		coordinator.quotaDirectoryOverride = { [root, rootID] id in id == rootID ? root : nil }
		coordinator.refreshClock = clock.value
		return coordinator
	}

	func deliver(_ frame: DesktopSubscriptionSnapshotV1, to coordinator: DesktopRefreshCoordinator) async {
		await source.set(frame)
		await coordinator.requestQuotaRefresh(manual: true)
	}

	func record(_ coordinator: DesktopRefreshCoordinator, client: String = "claude") -> DesktopSubscriptionClientV1? {
		coordinator.latestSnapshot?.data.subscription.clients.first { $0.client == client }
	}

	func visible(_ coordinator: DesktopRefreshCoordinator, client: String = "claude") -> Double? {
		record(coordinator, client: client)?.windows.first?.usedPercent
	}

	func widgetValue(_ client: String = "claude") throws -> Double? {
		try store.read().subscription.clients.first { $0.client == client }?.windows.first?.usedPercent
	}
}

private enum QuotaAdmissionReply: CaseIterable, Sendable {
	case periodicSkip, manualBusy, rootWait
}

/// Replays Go reply data and can hold one response. App behavior here is
/// about dispatch and readback; TestQuotaActualCallAdmission proves the
/// per-client marker and root-lock decisions.
private actor QuotaAdmissionReplyProcess: EmbeddedHelperProcess {
	struct Call: Sendable {
		let command: String
		let flag: String?
		let action: String?
	}

	let situation: QuotaAdmissionReply
	private(set) var calls: [Call] = []
	private var resumeReply: CheckedContinuation<Void, Never>?
	private var released = false
	var isWaiting: Bool { resumeReply != nil }

	init(situation: QuotaAdmissionReply) {
		self.situation = situation
	}

	func release() {
		released = true
		resumeReply?.resume()
		resumeReply = nil
	}

	func run(executableURL _: URL, arguments: [String], environment: [String: String], timeout _: Duration) async throws -> HelperProcessOutput {
		if arguments == ["desktop", "state-location", "--format", "json"] {
			return try fixtureStateLocation(root: try XCTUnwrap(environment["HOME"]) + "/state")
		}
		let command = arguments.dropFirst(3).first ?? "unexpected"
		calls.append(.init(command: command, flag: arguments.dropFirst(4).first, action: environment["AGENTDECK_QUOTA_ACTION_ID"]))
		switch command {
		case "quota-refresh":
			if situation == .rootWait && !released {
				await withCheckedContinuation { resumeReply = $0 }
			}
			// Captured from TestDesktopQuotaActualCallCounts/swift-admission-replies.
			let payload: String = switch situation {
			case .periodicSkip: #"{"gate_reasons":{"antigravity":"probe_disabled","claude":"probe_disabled","codex":"probe_disabled"},"alerts":[]}"#
			case .manualBusy: #"{"gate_reasons":{"antigravity":"probe_disabled","claude":"probe_disabled","codex":"busy"},"alerts":[]}"#
			case .rootWait: #"{"gate_reasons":{"antigravity":"probe_disabled","claude":"probe_disabled","codex":null},"alerts":[]}"#
			}
			return .init(exitStatus: 0, stdout: Data("{\"data\":\(payload)}".utf8))
		case "quota-snapshot":
			// An unreadable section must not prompt another active request.
			return .init(exitStatus: 0, stdout: Data())
		default:
			throw HelperExecutionError.launchFailed
		}
	}
}

private actor QuotaPublicationTestSource: DesktopQuotaRefreshing {
	private var next: DesktopSubscriptionSnapshotV1?
	private(set) var readCount = 0
	private(set) var refreshCount = 0
	var gate: QuotaPublicationTestGate?

	func holdNextRead(at gate: QuotaPublicationTestGate) { self.gate = gate }

	func set(_ value: DesktopSubscriptionSnapshotV1?) { next = value }
	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		refreshCount += 1
		return []
	}
	func acknowledgeQuotaAlerts(ids: [String]) async {}
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? {
		readCount += 1
		let reply = next
		let current = gate
		gate = nil
		await current?.arrive()
		return reply
	}
}

@MainActor
private final class QuotaPublicationTestClock {
	let wall = OSAllocatedUnfairLock(initialState: QuotaPublicationRig.instant)
	var wallNow: Date { wall.withLock { $0 } }

	func advanceWall(by seconds: TimeInterval) {
		wall.withLock { $0 = $0.addingTimeInterval(seconds) }
	}

	let uptime = OSAllocatedUnfairLock(initialState: TimeInterval(1))
	private let start = ContinuousClock.now
	private var seconds = 0
	private var timer: (id: UUID, deadline: ContinuousClock.Instant, fire: DesktopRefreshClock.Fire)?

	var value: DesktopRefreshClock {
		DesktopRefreshClock(now: { self.start.advanced(by: .seconds(self.seconds)) }, schedule: { deadline, fire in
			let id = UUID()
			self.timer = (id, deadline, fire)
			return { [weak self] in
				if self?.timer?.id == id { self?.timer = nil }
			}
		})
	}

	func advance(_ interval: Int) async {
		seconds += interval
		uptime.withLock { $0 += TimeInterval(interval) }
		guard let timer, timer.deadline <= start.advanced(by: .seconds(seconds)) else { return }
		self.timer = nil
		_ = await timer.fire()?.value
	}
}

extension DesktopRefreshCoordinatorTests {
	func testQuotaFullRefreshUsesSamePermanentVetoWhenProjectionKeyIsMissing() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(43), revision: 20, generation: 0)
		let b = try rig.frame(.different, revision: 22, generation: 0, projection: false)
		let coordinator = rig.coordinator(initial: a, following: b)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(try rig.widgetValue(), 43)
		await coordinator.requestFullRefresh(trigger: .manual)
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertNil(try rig.widgetValue())
		XCTAssertTrue(FileManager.default.fileExists(atPath: rig.vetoFile.path))
		let reads = await rig.source.readCount
		XCTAssertEqual(reads, 2)
	}

	func testQuotaInterruptionAndTimeoutDoNotDispatchACompensatingRefreshOrVeto() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(45), revision: 20, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let gate = QuotaPublicationTestGate()
		await rig.source.set(try rig.frame(.different, revision: 21, generation: 0))
		await rig.source.holdNextRead(at: gate)
		let interrupted = Task { await coordinator.requestQuotaRefresh(manual: true) }
		await gate.waitForArrival()
		interrupted.cancel()
		await gate.release()
		await interrupted.value
		XCTAssertEqual(rig.visible(coordinator), 45)
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
		await rig.source.set(nil)
		await coordinator.requestQuotaRefresh(manual: true)
		XCTAssertEqual(rig.visible(coordinator), 45)
		XCTAssertNil(rig.record(coordinator)?.identity.value)
		await rig.deliver(try rig.frame(.reading(45), revision: 22, generation: 0), to: coordinator)
		XCTAssertEqual(rig.record(coordinator)?.delivery?.generation, 0)
		let dispatches = await rig.source.refreshCount
		let reads = await rig.source.readCount
		XCTAssertEqual(dispatches, 4)
		XCTAssertEqual(reads, 4)
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
	}

	func testQuotaContradictoryCodexNumbersAndUnknownAntigravityRouteKeepFiguresUnattributed() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(47), revision: 20, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let old = try XCTUnwrap(coordinator.latestSnapshot?.data.subscription.clients.first { $0.client == "antigravity" })
		await rig.deliver(try rig.frame(.codexContradiction, revision: 21, generation: 0), to: coordinator)
		let codex = try XCTUnwrap(coordinator.latestSnapshot?.data.subscription.clients.first { $0.client == "codex" })
		XCTAssertEqual(codex.windows.first?.usedPercent, 69)
		XCTAssertNil(codex.identity.value)
		XCTAssertNil(codex.displayPlanShortName)
		await rig.deliver(try rig.frame(.antigravityUnknown, revision: 22, generation: 0), to: coordinator)
		let ag = try XCTUnwrap(coordinator.latestSnapshot?.data.subscription.clients.first { $0.client == "antigravity" })
		XCTAssertEqual(ag.windows.first?.usedPercent, old.windows.first?.usedPercent)
		XCTAssertEqual(ag.windows.first?.observedAt, old.windows.first?.observedAt)
		XCTAssertNil(ag.identity.value)
		XCTAssertFalse(ag.attributionConfirmed)
		XCTAssertTrue(try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"]).allowed)
	}

	func testQuotaOrdinaryInterruptedDraftKeepsPreviousAuthorization() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(49), revision: 20, generation: 0)
		let b = try rig.frame(.reading(83), revision: 21, generation: 0)
		let failDraft = OSAllocatedUnfairLock(initialState: false)
		let gate = QuotaPublicationTestGate()
		let coordinator = rig.coordinator(initial: a, beforeCommit: {
			if failDraft.withLock({ $0 }) {
				await gate.arrive()
				throw CocoaError(.fileWriteUnknown)
			}
		})
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let before = try rig.store.quotaState().receipts.clients["claude"]
		failDraft.withLock { $0 = true }
		let pending = Task { await rig.deliver(b, to: coordinator) }
		await gate.waitForArrival()
		XCTAssertEqual(try rig.widgetValue(), 49)
		XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"], before)
		await gate.release()
		await pending.value
		XCTAssertEqual(try rig.widgetValue(), 49)
		failDraft.withLock { $0 = false }
		await rig.deliver(b, to: coordinator)
		XCTAssertEqual(try rig.widgetValue(), 83)
		XCTAssertNotEqual(try rig.store.quotaState().receipts.clients["claude"]?.publicationID, before?.publicationID)
	}
}

private actor QuotaPublicationTestGate {
	private var arrived = false
	private var released = false
	private var waitForEntry: CheckedContinuation<Void, Never>?
	private var waitForRelease: CheckedContinuation<Void, Never>?

	func arrive() async {
		arrived = true
		waitForEntry?.resume()
		waitForEntry = nil
		if !released { await withCheckedContinuation { waitForRelease = $0 } }
	}

	func waitForArrival() async {
		if !arrived { await withCheckedContinuation { waitForEntry = $0 } }
	}

	func release() {
		released = true
		waitForRelease?.resume()
		waitForRelease = nil
	}
}

extension DesktopRefreshCoordinatorTests {
	func testStoppedQuotaWorkDoesNotDispatchOrManufactureAFailure() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(51), revision: 20, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		await coordinator.startInitialRefresh().value
		let old = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
		let dispatched = await rig.source.refreshCount
		let reads = await rig.source.readCount
		coordinator.stopAppWork()
		await rig.source.set(try rig.frame(.different, revision: 21, generation: 0))
		await coordinator.requestQuotaRefresh(manual: true)
		await rig.clock.advance(1_200)
		let afterDispatch = await rig.source.refreshCount
		let afterRead = await rig.source.readCount
		XCTAssertEqual(afterDispatch, dispatched)
		XCTAssertEqual(afterRead, reads)
		XCTAssertEqual(try rig.widgetValue(), 51)
		XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"], old)
		XCTAssertFalse(try rig.store.quotaState().faults.marks(.withdrawalFailing, "claude", old))
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
	}

	func testQuotaWithdrawalFailureRestartsItsTimerButKeepsAnAlreadyDeliveredLimit() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(52), revision: 20, generation: 0)
		let b = try rig.frame(.different, revision: 21, generation: 0)
		var coordinator = rig.coordinator(initial: a)
		await coordinator.startInitialRefresh().value
		let old = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
		rig.failWithdrawals.withLock { $0 = true }
		await rig.deliver(b, to: coordinator)
		for _ in 0 ..< 19 { await rig.clock.advance(30) }
		XCTAssertTrue(try rig.store.quotaState().faults.marks(.withdrawalFailing, "claude", old))
		coordinator.stopAppWork()
		await rig.clock.advance(3_600)
		await rig.source.set(nil)
		coordinator = rig.coordinator(initial: b)
		await coordinator.startInitialRefresh().value
		await rig.clock.advance(30)
		XCTAssertFalse(try rig.store.quotaState().faults.marks(.expired, "claude", old))
		for _ in 0 ..< 19 { await rig.clock.advance(30) }
		XCTAssertTrue(try rig.store.quotaState().faults.marks(.expired, "claude", old))
		coordinator.stopAppWork()
		coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertNil(try rig.widgetValue())
		XCTAssertTrue(try rig.store.quotaState().faults.marks(.expired, "claude", old))
	}
}

extension DesktopRefreshCoordinatorTests {
	func testAntigravityPermanentWithdrawalAdmitsQualifiedSameGenerationZeroSequence() async throws {
		let reasons: [DesktopQuotaWithdrawalV1.Reason] = [.signedOut, .contextChanged, .identityKeyReset]
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		for reason in reasons {
			let rig = try QuotaPublicationRig(directory: storeDirectory())
			let keyReset = reason == .identityKeyReset
			let active = try (keyReset ? rig.keyResetFrame("warm", from: frames)
				: rig.frame(.antigravityReading(35), revision: 21, generation: 0))
			let veto = try (keyReset ? rig.keyResetFrame("committed", from: frames)
				: rig.frame(.antigravityWithdrawal(reason), revision: 28, generation: 1))
			let successor = try (keyReset ? rig.keyResetFrame("successor", from: frames)
				: rig.frame(.antigravityReading(78), revision: 34, generation: 1))
			let expected: Double = keyReset ? 73 : 78
			let coordinator = rig.coordinator(initial: active)
			defer { coordinator.stopAppWork() }
			await coordinator.startInitialRefresh().value
			await rig.deliver(veto, to: coordinator)
			XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
			XCTAssertNil(try rig.widgetValue("antigravity"))
			let refused = try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"])
			XCTAssertEqual(refused.generation, 1)
			XCTAssertNil(refused.rejectedThrough)
			await rig.deliver(successor, to: coordinator)
			XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), expected)
			XCTAssertEqual(try rig.widgetValue("antigravity"), expected)
			XCTAssertEqual(try rig.store.quotaState().receipts.clients["antigravity"]?.sequence, 0)
			XCTAssertNotEqual(try rig.store.quotaState().receipts.clients["antigravity"]?.publicationID, refused.publicationID)
			await rig.deliver(active, to: coordinator)
			XCTAssertEqual(rig.visible(coordinator, client: "antigravity"), expected)
		}
	}

	func testAntigravityOldZeroFenceHealsOnlyWithNewQualifiedDraftAfterRestart() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let active = try rig.keyResetFrame("warm", from: frames)
		let veto = try rig.keyResetFrame("committed", from: frames)
		let successor = try rig.keyResetFrame("successor", from: frames)
		let original = rig.coordinator(initial: active)
		await original.startInitialRefresh().value
		await rig.deliver(veto, to: original)
		original.stopAppWork()

		// Reproduce the exact old receipt and private fence, without using
		// the fixed publisher to generate the known-bad status.
		var receipts = try rig.store.quotaState().receipts
		var legacy = try XCTUnwrap(receipts.clients["antigravity"])
		legacy.rejectedThrough = 0
		receipts.clients["antigravity"] = legacy
		let receiptURL = rig.store.directoryURL.appendingPathComponent(AppGroupQuotaFile.receipts)
		try rig.writePrivate(JSONEncoder().encode(receipts), to: receiptURL)
		var privateReceipt = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: rig.vetoFile)) as? [String: Any])
		var clients = try XCTUnwrap(privateReceipt["clients"] as? [String: [String: Any]])
		var legacyBoundary = try XCTUnwrap(clients["antigravity"])
		for field in ["keyResetAt", "keyResetRevision", "keyResetWriteCovered"] {
			legacyBoundary.removeValue(forKey: field)
		}
		legacyBoundary["sequence"] = 0
		clients["antigravity"] = legacyBoundary
		privateReceipt["clients"] = clients
		try rig.writePrivate(JSONSerialization.data(withJSONObject: privateReceipt), to: rig.vetoFile)
		XCTAssertNil(try rig.widgetValue("antigravity"))

		await rig.source.set(nil)
		let restored = rig.coordinator(initial: successor)
		defer { restored.stopAppWork() }
		await restored.startInitialRefresh().value
		XCTAssertEqual(rig.visible(restored, client: "antigravity"), 73)
		XCTAssertEqual(try rig.widgetValue("antigravity"), 73)
		let approved = try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"])
		XCTAssertNil(approved.rejectedThrough)
		XCTAssertTrue(approved.allowed)
		XCTAssertGreaterThan(approved.publicationID, legacy.publicationID)
	}

	func testQuotaReplacementCoreAcceptsLowerOpaqueEpochAndRejectsRetiredEpoch() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let old = try rig.frame(.reading(31), revision: 44, generation: 3, sequence: 4, mono: 81_000)
		let next = try rig.frame(.reading(72), revision: 15, generation: 0, epoch: QuotaPublicationRig.restoredEpoch, mono: 92_000)
		let coordinator = rig.coordinator(initial: old)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		await rig.deliver(next, to: coordinator)
		XCTAssertEqual(rig.visible(coordinator), 72)
		XCTAssertEqual(try rig.widgetValue(), 72)
		let authorization = try rig.store.quotaState().receipts.clients["claude"]
		XCTAssertEqual(authorization?.position.epoch, QuotaPublicationRig.restoredEpoch)
		await rig.deliver(old, to: coordinator)
		XCTAssertEqual(try rig.store.quotaState().receipts.clients["claude"], authorization)
		XCTAssertEqual(rig.visible(coordinator), 72)
	}

	func testQuotaReceiptFromAnotherInodeDoesNotHideCurrentObservations() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		// Simulated copied sidecar from another directory, paired with a
		// verified current temporary directory and a valid producer frame.
		let bytes = try JSONSerialization.data(withJSONObject: [
			"version": 1, "rootInode": 1, "epoch": QuotaPublicationRig.firstEpoch,
			"clients": ["claude": ["generation": 9, "entireGeneration": true, "operation": 1]]
		])
		try rig.writePrivate(bytes, to: rig.vetoFile)
		let fresh = try rig.frame(.reading(66), revision: 27, generation: 1, sequence: 2)
		let coordinator = rig.coordinator(initial: fresh)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(rig.visible(coordinator), 66)
		XCTAssertEqual(try rig.widgetValue(), 66)
	}

	func testCodexDeviceNumberRoundTripAcceptsSameGenerationAndRevision() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let inode = try XCTUnwrap(rig.rootID.split(separator: ":").last)
		let normal = try rig.frame(.reading(51), revision: 13, generation: 0, boot: "boot-x", wireRoot: rig.rootID)
		let remapped = try rig.frame(.reading(51), revision: 13, generation: 0, boot: "boot-y", wireRoot: "0:\(inode)")
		let returned = try rig.frame(.reading(51), revision: 13, generation: 0, boot: "boot-z", wireRoot: rig.rootID)
		// Only the helper's verified wire identity is simulated. The
		// publisher still uses real storage and real authorization checks.
		for reply in [normal, remapped, returned] {
			let coordinator = rig.coordinator(initial: reply)
			await coordinator.startInitialRefresh().value
			XCTAssertNotNil(rig.visible(coordinator, client: "codex"))
			XCTAssertNotNil(try rig.widgetValue("codex"))
			let receipt = try XCTUnwrap(rig.store.quotaState().receipts.clients["codex"])
			XCTAssertEqual(receipt.generation, 0)
			XCTAssertTrue(receipt.allowed)
			coordinator.stopAppWork()
		}
	}

	func testCodexSignOutPersistsGreaterOfProducerRejectionAndDeliveredSequence() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.codexContradiction, revision: 21, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertNotNil(rig.visible(coordinator, client: "codex"))
		rig.failWithdrawals.withLock { $0 = true }
		await rig.deliver(try rig.frame(.codexSignOut, revision: 25, generation: 0), to: coordinator)
		XCTAssertEqual(try rig.storedSequence("codex"), 3)
		XCTAssertNil(rig.visible(coordinator, client: "codex"))
		XCTAssertTrue(try XCTUnwrap(rig.store.quotaState().receipts.clients["codex"]).allowed)
	}

	func testQuotaMergesDatabaseRejectionWithoutAPreexistingPrivateReceipt() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(62), revision: 13, generation: 0)
		let contradiction = try rig.frame(.codexContradiction, revision: 21, generation: 0)
		let coordinator = rig.coordinator(initial: a)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertFalse(FileManager.default.fileExists(atPath: rig.vetoFile.path))
		await rig.deliver(contradiction, to: coordinator)
		XCTAssertEqual(try rig.storedSequence("codex"), 1)
		XCTAssertEqual(rig.visible(coordinator, client: "codex"), 69)
		XCTAssertEqual(try rig.widgetValue("codex"), 69)
	}
}

private extension QuotaPublicationRig {
	func writePrivate(_ contents: Data, to url: URL) throws {
		try contents.write(to: url, options: .atomic)
		try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
	}

	func storedSequence(_ name: String) throws -> Int64? {
		let file = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: vetoFile)) as? Object)
		let clients = try XCTUnwrap(file["clients"] as? [String: Object])
		return (clients[name]?["sequence"] as? NSNumber)?.int64Value
	}
}

extension DesktopRefreshCoordinatorTests {
	func testBootstrapQuotaPrefersNewerTransactionToLaterIssuedStandaloneRead() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let initial = try rig.frame(.reading(43), revision: 15, generation: 0, mono: 51_000)
		let readEarlier = try rig.frame(.reading(45), revision: 15, generation: 0, mono: 52_000)
		let readLater = try rig.frame(.different, revision: 15, generation: 0, projection: false, mono: 53_000)
		let restore = try rig.serving("restore", initial)
		let final = try rig.serving("final", readLater)
		let host = ControlledServingRefresher(restore: restore, partial: restore, final: final, publishesFinal: false)
		let coordinator = rig.coordinator(initial: initial, hostOverride: host)
		defer { coordinator.stopAppWork() }
		let run = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		await rig.deliver(readEarlier, to: coordinator)
		XCTAssertEqual(rig.visible(coordinator), 45)
		host.resume()
		await run.value
		XCTAssertEqual(host.legacyCalls, 0)
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "final")
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertNil(try rig.widgetValue())
		XCTAssertTrue(FileManager.default.fileExists(atPath: rig.vetoFile.path))
	}

	func testBootstrapQuotaRestoreEnforcesPrivateVetoBeforeFirstPublication() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(43), revision: 15, generation: 0, mono: 51_000)
		let b = try rig.frame(.different, revision: 15, generation: 0, mono: 52_000)
		let original = rig.coordinator(initial: a)
		await original.startInitialRefresh().value
		await rig.deliver(b, to: original)
		original.stopAppWork()
		await rig.source.set(nil)
		let saved = try rig.serving("restore-with-denied-version", a)
		let host = ControlledServingRefresher(restore: saved, partial: saved, final: saved, publishesFinal: false)
		let group = AppGroupSnapshotStore(directoryURL: storeDirectory())
		let restored = rig.coordinator(initial: a, hostOverride: host, replacementStore: group)
		defer { restored.stopAppWork() }
		let run = restored.startInitialRefresh()
		await host.waitUntilSuspended()
		XCTAssertEqual(restored.servingHeader?.publicationID, "restore-with-denied-version")
		XCTAssertNil(rig.visible(restored))
		host.resume()
		await run.value
		XCTAssertFalse(try XCTUnwrap(group.quotaState().receipts.clients["claude"]).allowed)
	}

	func testBootstrapQuotaWithdrawalPublishesWhileScreenHoldsDataFrame() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.frame(.reading(45), revision: 15, generation: 0, mono: 51_000)
		let b = try rig.frame(.different, revision: 15, generation: 0, projection: false, mono: 52_000)
		// Establish the exact pre-switch draft before starting the
		// bootstrap. Joining a coalesced quota call does not mean that
		// call's particular Widget candidate won the publication race.
		let original = rig.coordinator(initial: a)
		await original.startInitialRefresh().value
		XCTAssertEqual(try rig.widgetValue(), 45)
		original.stopAppWork()
		let restore = try rig.serving("visible-in-hold", a)
		let mid = try rig.serving("mid-with-refusal", b)
		let host = ControlledServingRefresher(restore: restore, partial: restore, final: mid, publishesFinal: false)
		let event = AsyncStream<Void>.makeStream()
		let armed = OSAllocatedUnfairLock(initialState: false)
		let store = rig.store
		let coordinator = rig.coordinator(initial: a, hostOverride: host, didReloadQuota: {
			if armed.withLock({ $0 }),
				(try? store.quotaState().receipts.clients["claude"]?.allowed) == false {
				event.continuation.yield(())
			}
		})
		defer {
			event.continuation.finish()
			coordinator.stopAppWork()
		}
		let run = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		XCTAssertEqual(try rig.widgetValue(), 45)
		coordinator.holdPublications()
		armed.withLock { $0 = true }
		host.publish(mid)
		let withdrawn = await quotaTestReceivedEvent(event.stream)
		XCTAssertTrue(withdrawn, "the retained draft was revoked during the hold")
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "visible-in-hold")
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertNil(try rig.widgetValue())
		coordinator.releasePublications()
		host.resume()
		await run.value
	}

	func testQuotaRecoveryConcurrentFullAndStandaloneReloadOnlyOnce() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let same = try rig.frame(.reading(50), revision: 15, generation: 0)
		let arm = OSAllocatedUnfairLock(initialState: false)
		let gate = QuotaPublicationTestGate()
		let coordinator = rig.coordinator(initial: same, following: same, beforeCommit: {
			let takesGate = arm.withLock { armed in
				defer { armed = false }
				return armed
			}
			if takesGate { await gate.arrive() }
		})
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let before = rig.widgetReloads
		await coordinator.pauseQuotaDelivery()
		await rig.source.set(same)
		arm.withLock { $0 = true }
		let wake = Task { await coordinator.resumeQuotaDelivery() }
		await gate.waitForArrival()
		await coordinator.requestFullRefresh(trigger: .manual)
		await gate.release()
		await wake.value
		XCTAssertEqual(rig.widgetReloads, before + 1)
		XCTAssertEqual(try rig.widgetValue(), 50)
	}

	func testQuotaUnnotifiedLongGapDoesNotCountAsWithdrawalFailureTime() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let initial = try rig.frame(.reading(51), revision: 15, generation: 0, mono: 51_000)
		let coordinator = rig.coordinator(initial: initial)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		let old = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
		rig.failWithdrawals.withLock { $0 = true }
		await rig.deliver(try rig.frame(.different, revision: 15, generation: 0, mono: 52_000), to: coordinator)
		for _ in 0 ..< 5 { await rig.clock.advance(30) }
		let readCount = await rig.source.readCount
		let refreshCount = await rig.source.refreshCount
		await rig.clock.advance(1_200)
		let afterReads = await rig.source.readCount
		let afterRefresh = await rig.source.refreshCount
		XCTAssertEqual(afterReads, readCount + 1)
		XCTAssertEqual(afterRefresh, refreshCount)
		XCTAssertTrue(try rig.store.quotaState().faults.marks(.withdrawalFailing, "claude", old))
		XCTAssertFalse(try rig.store.quotaState().faults.marks(.expired, "claude", old))
	}
}

private extension QuotaPublicationRig {
	func serving(_ id: String, _ subscription: DesktopSubscriptionSnapshotV1) throws -> DesktopServingSnapshotV2 {
		let prepared = try servingCoordinatorFixture(id: id, full: true,
			generationChanges: ["core_epoch": Self.firstEpoch], day: "2026-10-12", nextDay: "2026-10-13")
		return DesktopServingSnapshotV2(header: prepared.header, payload: prepared.payload.replacingSubscription(subscription))
	}
}

extension DesktopRefreshCoordinatorTests {
	func testAntigravityOriginalKeyReturnDoesNotUndoReadTimeKeyReset() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let frames = try JSONDecoder().decode([String: DesktopSubscriptionSnapshotV1].self,
			from: producerFixtureData("quota-key-reset.json"))
		let warm = try rig.keyResetFrame("warm", from: frames)
		let same = try rig.keyResetFrame("reverified", from: frames)
		let veto = try rig.keyResetFrame("reset", from: frames)
		let coordinator = rig.coordinator(initial: warm)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		await rig.deliver(veto, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
		XCTAssertNil(try rig.widgetValue("antigravity"))
		let withdrawn = try XCTUnwrap(rig.store.quotaState().receipts.clients["antigravity"])
		// Returning the same key re-exposes the old window in Go. The
		// coordinator retains the denial until a writer actually covers it.
		await rig.deliver(same, to: coordinator)
		XCTAssertNil(rig.visible(coordinator, client: "antigravity"))
		XCTAssertNil(try rig.widgetValue("antigravity"))
		XCTAssertEqual(try rig.store.quotaState().receipts.clients["antigravity"]?.publicationID, withdrawn.publicationID)
	}
}

// MARK: Root re-entry and ordered delivery during recovery

extension DesktopRefreshCoordinatorTests {
	func testVerifiedQuotaRootCanReturnWithSameOrDifferentEpochAfterRestart() async throws {
		for otherEpoch in [QuotaPublicationRig.firstEpoch, QuotaPublicationRig.restoredEpoch] {
			let a = try QuotaPublicationRig(directory: storeDirectory())
			let b = try QuotaPublicationRig(directory: storeDirectory())
			let first = try a.frame(.reading(40), revision: 15, generation: 0, mono: 51_000)
			let away = try b.frame(.reading(65), revision: 27, generation: 1,
				sequence: 2, epoch: otherEpoch, mono: 52_000)
			let returning = try a.frame(.reading(40), revision: 15, generation: 0, mono: 53_000)
			let awayAgain = try b.frame(.reading(65), revision: 27, generation: 1,
				sequence: 2, epoch: otherEpoch, mono: 54_000)
			let afterRestart = try a.frame(.reading(40), revision: 15, generation: 0, mono: 55_000)
			let directories = [a.rootID: a.root, b.rootID: b.root]

			let live = a.coordinator(initial: first)
			live.quotaDirectoryOverride = { directories[$0] }
			await live.startInitialRefresh().value
			await a.deliver(away, to: live)
			await a.deliver(first, to: live)
			XCTAssertEqual(a.visible(live), 65, "a delayed reply must not reselect A")
			XCTAssertEqual(try a.widgetValue(), 65)
			await a.deliver(returning, to: live)
			XCTAssertEqual(a.visible(live), 40, "new verification, same root and revision")
			XCTAssertEqual(try a.widgetValue(), 40)
			await a.deliver(awayAgain, to: live)
			XCTAssertEqual(a.visible(live), 65)
			live.stopAppWork()

			await a.source.set(nil)
			let restarted = a.coordinator(initial: afterRestart)
			defer { restarted.stopAppWork() }
			restarted.quotaDirectoryOverride = { directories[$0] }
			await restarted.startInitialRefresh().value
			XCTAssertEqual(a.visible(restarted), 40)
			XCTAssertEqual(try a.widgetValue(), 40, "an earlier authorization of A is not a permanent blacklist")
			await a.deliver(awayAgain, to: restarted)
			let delayedWriter = WidgetSnapshotPublisher(store: a.store, now: { QuotaPublicationRig.instant })
			_ = await delayedWriter.publish(AppGroupDesktopSnapshotV1(envelope: a.page.replacingSubscription(awayAgain)), generation: 1)
			XCTAssertEqual(a.visible(restarted), 40)
			XCTAssertEqual(try a.widgetValue(), 40, "the delayed B position loses even at the Widget writer")
		}
	}

	func testNewDirectoryAfterFilesystemRollbackDoesNotInheritPriorBootWatermark() async throws {
		let active = try QuotaPublicationRig(directory: storeDirectory())
		let restored = try QuotaPublicationRig(directory: storeDirectory())
		// The filesystem-restore Go probe retained the database epoch,
		// changed the verified directory inode, and read revision 15 at
		// G=0/seq=1 after revision 27 at G=1/seq=2. A boot change leaves
		// both revisions and the copied epoch intact.
		let newer = try active.frame(.reading(65), revision: 27, generation: 1,
			sequence: 2, boot: "before-restore", mono: 52_000)
		let copy = try restored.frame(.reading(40), revision: 15, generation: 0,
			boot: "after-restore", mono: 25)
		let original = active.coordinator(initial: newer)
		await original.startInitialRefresh().value
		XCTAssertEqual(try active.widgetValue(), 65)
		original.stopAppWork()

		let afterBoot = restored.coordinator(initial: copy, replacementStore: active.store)
		defer { afterBoot.stopAppWork() }
		await afterBoot.startInitialRefresh().value
		XCTAssertEqual(restored.visible(afterBoot), 40)
		XCTAssertEqual(try active.widgetValue(), 40)
		let receipt = try XCTUnwrap(active.store.quotaState().receipts.clients["claude"])
		XCTAssertEqual(receipt.generation, 0)
		XCTAssertEqual(receipt.sequence, 1)
		XCTAssertEqual(receipt.position.revision, 15)
	}

	func testBootstrapQuotaDoesNotReplayEarlierFailedReadAfterVerifiedSignIn() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let a = try rig.withVerifiedClaudeWindows(rig.frame(.reading(40), revision: 15, generation: 0, mono: 51_000))
		let verified = try rig.withVerifiedClaudeWindows(rig.frame(.reading(42), revision: 27, generation: 0, sequence: 2, mono: 53_000))
		let original = rig.coordinator(initial: a)
		await original.startInitialRefresh().value
		XCTAssertNotNil(try rig.widgetClaude().identity.value?.emailMasked.value)
		original.stopAppWork()

		let restore = try rig.serving("restore-before-failed-read", a)
		let final = try rig.serving("verified-terminal", verified)
		let host = ControlledServingRefresher(restore: restore, partial: restore, final: final, publishesFinal: false)
		let observedFailure = AsyncStream<Void>.makeStream()
		let store = rig.store
		let coordinator = rig.coordinator(initial: a, hostOverride: host, didReloadQuota: {
			if let client = (try? store.read())?.subscription.clients.first(where: { $0.client == "claude" }),
				client.windows.first?.usedPercent == 40, client.identity.value?.emailMasked.value == nil {
				observedFailure.continuation.yield(())
			}
		})
		defer {
			observedFailure.continuation.finish()
			coordinator.stopAppWork()
		}
		await rig.source.set(nil)
		let run = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		let publishedFailure = await quotaTestReceivedEvent(observedFailure.stream)
		XCTAssertTrue(publishedFailure, "the standalone read really published its failure before terminal release")
		XCTAssertNil(rig.record(coordinator)?.identity.value)
		host.resume()
		await run.value

		XCTAssertEqual(rig.visible(coordinator), 42)
		XCTAssertEqual(rig.record(coordinator)?.identity.value?.emailMasked.value, "a***@example.test")
		XCTAssertEqual(rig.record(coordinator)?.plan, "Max")
		XCTAssertEqual(try rig.widgetClaude().identity.value?.emailMasked.value, "a***@example.test")
		XCTAssertEqual(try rig.widgetClaude().plan, "Max")
	}

	func testBootstrapQuotaReleaseUsesAlreadyAcceptedHeldReadingWithoutReadOrderReplay() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		// The unselected peers make the hold inspect the protected quota
		// section. Repeating that existing denial does not itself publish.
		let a = try rig.claudeOnly(rig.frame(.reading(40), revision: 15, generation: 0, mono: 51_000))
		let independent = try rig.claudeOnly(rig.frame(.reading(41), revision: 27, generation: 0, sequence: 2, mono: 52_000))
		let held = try rig.claudeOnly(rig.frame(.reading(43), revision: 34, generation: 0, sequence: 3, mono: 53_000))
		let restore = try rig.serving("hold-base", a)
		let final = try rig.serving("hold-terminal", held)
		let host = ControlledServingRefresher(restore: restore, partial: restore, final: final, publishesFinal: false)
		let publishedOnRelease = AsyncStream<Void>.makeStream()
		let store = rig.store
		let coordinator = rig.coordinator(initial: a, hostOverride: host, didReloadQuota: {
			if (try? store.read())?.subscription.clients.first(where: { $0.client == "claude" })?.windows.first?.usedPercent == 43 {
				publishedOnRelease.continuation.yield(())
			}
		})
		defer {
			publishedOnRelease.continuation.finish()
			coordinator.stopAppWork()
		}
		let run = coordinator.startInitialRefresh()
		await host.waitUntilSuspended()
		await rig.deliver(independent, to: coordinator)
		coordinator.holdPublications()
		host.resume()
		await run.value
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "hold-base")
		XCTAssertEqual(rig.visible(coordinator), 41)
		XCTAssertEqual(try rig.widgetValue(), 41)
		coordinator.releasePublications()
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "hold-terminal")
		XCTAssertEqual(rig.visible(coordinator), 43)
		let reloaded = await quotaTestReceivedEvent(publishedOnRelease.stream)
		XCTAssertTrue(reloaded, "the accepted reading must not be lost to its earlier request ordinal")
		XCTAssertEqual(try rig.widgetValue(), 43)
	}

	func testQuotaRecoveryRevokesFirstDifferentAccountBeforeWidgetPreparesReplacement() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		let old = try rig.frame(.reading(40), revision: 15, generation: 0, mono: 51_000)
		let different = try rig.frame(.different, revision: 15, generation: 0, mono: 52_000)
		let allowCheck = OSAllocatedUnfairLock(initialState: false)
		let deniedBeforePrepare = OSAllocatedUnfairLock(initialState: false)
		let store = rig.store
		let coordinator = rig.coordinator(initial: old, beforeCommit: {
			if allowCheck.withLock({ $0 }),
				try store.quotaState().receipts.clients["claude"]?.allowed == false {
				deniedBeforePrepare.withLock { $0 = true }
			}
		})
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(try rig.widgetValue(), 40)
		await coordinator.pauseQuotaDelivery()
		await rig.source.set(different)
		let dispatches = await rig.source.refreshCount
		let reads = await rig.source.readCount
		allowCheck.withLock { $0 = true }
		await coordinator.resumeQuotaDelivery()
		XCTAssertTrue(deniedBeforePrepare.withLock { $0 })
		XCTAssertNil(rig.visible(coordinator))
		XCTAssertNil(try rig.widgetValue())
		XCTAssertFalse(try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"]).allowed)
		XCTAssertNotNil(try rig.storedSequence("claude"))
		let afterDispatches = await rig.source.refreshCount
		let afterReads = await rig.source.readCount
		XCTAssertEqual(afterDispatches, dispatches)
		XCTAssertEqual(afterReads, reads + 1)
	}
}

private extension QuotaPublicationRig {
	/// The standalone confirmed Claude reply attributes every returned window.
	/// The generic fixture intentionally also supports anonymous cards.
	func withVerifiedClaudeWindows(_ frame: DesktopSubscriptionSnapshotV1) throws -> DesktopSubscriptionSnapshotV1 {
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(frame)) as? Object)
		var presentation = try XCTUnwrap(object["presentation"] as? Object)
		var clients = try XCTUnwrap(presentation["clients"] as? [Object])
		let index = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "claude" })
		var windows = try XCTUnwrap(clients[index]["windows"] as? [Object])
		for i in windows.indices {
			var display = try XCTUnwrap(windows[i]["display"] as? Object)
			display["attributed"] = true
			windows[i]["display"] = display
		}
		clients[index]["windows"] = windows
		presentation["clients"] = clients
		object["presentation"] = presentation
		return try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
	}

	func widgetClaude() throws -> AppGroupQuotaClient {
		try XCTUnwrap(store.read().subscription.clients.first { $0.client == "claude" })
	}

	func claudeOnly(_ frame: DesktopSubscriptionSnapshotV1) -> DesktopSubscriptionSnapshotV1 {
		.init(available: frame.available, reading: frame.reading,
			clients: frame.clients.filter { $0.client == "claude" }, projection: frame.projection,
			selectedClients: ["claude"], delivery: frame.delivery)
	}
}

private func quotaTestReceivedEvent(_ stream: AsyncStream<Void>) async -> Bool {
	await withTaskGroup(of: Bool.self) { group in
		group.addTask {
			var iterator = stream.makeAsyncIterator()
			return await iterator.next() != nil
		}
		group.addTask {
			// Liveness limit only. Ordering comes from the actual storage event.
			try? await Task.sleep(for: .seconds(5))
			return false
		}
		let received = await group.next() ?? false
		group.cancelAll()
		return received
	}
}

extension DesktopRefreshCoordinatorTests {
	func testQuotaUnavailableFullSnapshotRetainsCommittedClaudeWithdrawalReason() async throws {
		let rig = try QuotaPublicationRig(directory: storeDirectory())
		// The Go hosted switch probe commits the successor generation even
		// when that account's usage read fails. The zero-window record carries
		// the committed context, not a read-time "different" comparison.
		let initial = try rig.frame(.claudeUsageWithoutLocalProof(80), revision: 29, generation: 0, mono: 51_000)
		let switched = try rig.frame(.committedClaudeSwitch, revision: 36, generation: 1,
			sequence: 2, mono: 52_000)
		let coordinator = rig.coordinator(initial: initial, following: .unavailable)
		defer { coordinator.stopAppWork() }
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(try rig.widgetValue(), 80)

		await rig.source.set(switched)
		await coordinator.requestFullRefresh(trigger: .keyboardRefresh)

		let record = try XCTUnwrap(rig.record(coordinator))
		XCTAssertEqual(record.quotaContext.value?.reason, .contextChanged)
		XCTAssertTrue(record.windows.isEmpty)
		XCTAssertEqual(try rig.widgetClaude().quotaContext.value?.reason, .contextChanged)
		XCTAssertNil(try rig.widgetValue())
		let receipt = try XCTUnwrap(rig.store.quotaState().receipts.clients["claude"])
		XCTAssertFalse(receipt.allowed)
		XCTAssertEqual(receipt.generation, 1)
		XCTAssertEqual(receipt.rejectedThrough, 2)

		let firstSuccess = try rig.frame(.claudeUsageWithoutLocalProof(20), revision: 57,
			generation: 1, sequence: 3, mono: 53_000)
		await rig.deliver(firstSuccess, to: coordinator)
		XCTAssertEqual(rig.visible(coordinator), 20)
		XCTAssertEqual(try rig.widgetValue(), 20)
	}
}
