import os
import XCTest
@_spi(DesktopApp) @testable import AgentDeckShared

@MainActor
final class ResidentRefreshIntentTests: XCTestCase {
	func testEveryOrderingKeepsItsOwnAuthority() async throws {
		let periodic = DesktopQuotaRefreshIntent.Source.periodic
		let legacy = DesktopQuotaRefreshIntent.Source.legacyManual
		let explicit = DesktopQuotaRefreshIntent.Source.explicitManual
		for order in [[periodic, legacy, explicit], [periodic, explicit, legacy], [legacy, periodic, explicit],
			[legacy, explicit, periodic], [explicit, periodic, legacy], [explicit, legacy, periodic]] {
			let quota = IntentQuotaRecorder()
			let coordinator = DesktopRefreshCoordinator(host: IntentRefreshHost(), quotaRefresher: quota, snapshotStore: nil)
			var tasks: [Task<Void, Never>] = []
			defer {
				coordinator.stopAppWork()
				quota.release()
			}
			for (index, source) in order.enumerated() {
				tasks.append(start(source, on: coordinator))
				try await waitUntil { quota.intents.count == index + 1 }
			}
			XCTAssertEqual(quota.intents.map(\.source), order)
			XCTAssertEqual(Set(quota.intents.map(\.actionID)).count, order.count)
			quota.release()
			for task in tasks { await task.value }
			XCTAssertEqual(quota.intents.count, order.count, "a completed conflict replayed an action")
		}
	}

	func testButtonAdmitsBeforeLocalReleaseAndDoesNotFoldDuplicates() async throws {
		let quota = IntentQuotaRecorder()
		let host = IntentRefreshHost()
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil)
		defer {
			coordinator.stopAppWork()
			quota.release()
		}
		let local = start(.localOnly, on: coordinator)
		try await waitUntil { quota.intents.count == 1 }
		XCTAssertEqual(host.count, 0)
		let first = start(.explicitManual, on: coordinator)
		try await waitUntil { quota.intents.count == 2 }
		let second = start(.explicitManual, on: coordinator)
		try await waitUntil { quota.intents.count == 3 }
		XCTAssertEqual(quota.intents.map(\.source), [.localOnly, .explicitManual, .explicitManual])
		XCTAssertNotEqual(quota.intents[1].actionID, quota.intents[2].actionID)
		XCTAssertLessThanOrEqual(ContinuousClock.now.duration(to: quota.intents[1].deadline), .seconds(50))
		quota.release()
		await local.value
		await first.value
		await second.value
		XCTAssertEqual(quota.intents.count, 3)
	}

	func testQueuedOrdinaryRequestsAskOncePerSourceWithTheRoundsOwnBudget() async throws {
		let quota = IntentQuotaRecorder()
		let host = IntentRefreshHost()
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil)
		let start = ContinuousClock.now
		var elapsed = Duration.zero
		coordinator.refreshClock = DesktopRefreshClock(now: { start.advanced(by: elapsed) }, schedule: { _, _ in {} })
		defer {
			coordinator.stopAppWork()
			quota.release()
		}
		let first = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		try await waitUntil { quota.intents.count == 1 }
		let triggers: [DesktopFullRefreshTrigger] = [.sourceChange, .manual, .wake, .keyboardRefresh, .providerSwitch]
		let queued = triggers.map { trigger in Task { await coordinator.requestFullRefresh(trigger: trigger) } }
		for _ in 0..<50 { await Task.yield() }
		XCTAssertEqual(quota.intents.count, 1, "a queued data round has not asked for quota yet")

		// The round in front takes longer than one whole quota budget.
		elapsed = .seconds(90)
		quota.release()
		try await waitUntil { quota.intents.count == 2 }
		for _ in 0..<50 { await Task.yield() }
		XCTAssertEqual(quota.intents.map(\.source), [.periodic, .legacyManual], "the two sources of a round never overlap")
		XCTAssertEqual(quota.intents[1].deadline, start.advanced(by: .seconds(140)))
		elapsed = .seconds(100)
		quota.release()
		try await waitUntil { quota.intents.count == 3 }
		XCTAssertEqual(quota.intents[2].source, .periodic)
		XCTAssertEqual(quota.intents[2].deadline, start.advanced(by: .seconds(140)), "both sources share the round's budget")
		quota.release()
		await first.value
		for request in queued { await request.value }
		XCTAssertEqual(quota.intents.count, 3)
		XCTAssertEqual(host.count, 2)
	}

	func testSecondSourceOfARoundDoesNotStartAfterTheBudget() async throws {
		let quota = IntentQuotaRecorder()
		let coordinator = DesktopRefreshCoordinator(host: IntentRefreshHost(), quotaRefresher: quota, snapshotStore: nil)
		let start = ContinuousClock.now
		var elapsed = Duration.zero
		coordinator.refreshClock = DesktopRefreshClock(now: { start.advanced(by: elapsed) }, schedule: { _, _ in {} })
		defer {
			coordinator.stopAppWork()
			quota.release()
		}
		let first = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		try await waitUntil { quota.intents.count == 1 }
		let queued = [DesktopFullRefreshTrigger.wake, .manual].map { trigger in Task { await coordinator.requestFullRefresh(trigger: trigger) } }
		for _ in 0..<50 { await Task.yield() }
		quota.release()
		try await waitUntil { quota.intents.count == 2 }
		elapsed = .seconds(50)
		quota.release()
		await first.value
		for request in queued { await request.value }
		XCTAssertEqual(quota.intents.map(\.source), [.periodic, .legacyManual])
	}

	func testResultCommittedInTimeIsShownAfterTheDeadline() async throws {
		let baseline = try decodeDesktopWireEnvelopeV1(desktopFixtureData("snapshot-complete.json")).replacingSubscription(.unavailable)
		let quota = IntentQuotaRecorder()
		let host = IntentRefreshHost()
		host.snapshot = baseline
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil)
		let start = ContinuousClock.now
		var elapsed = Duration.zero
		coordinator.refreshClock = DesktopRefreshClock(now: { start.advanced(by: elapsed) }, schedule: { _, _ in {} })
		defer {
			coordinator.stopAppWork()
			quota.release()
		}
		let startup = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		try await waitUntil { quota.intents.count == 1 }
		quota.release()
		await startup.value
		let committed = DesktopSubscriptionSnapshotV1(available: true, clients: [],
			projection: .value(.init(coreEpoch: 7, revision: 12, boot: "fixture", mono: 10)))
		quota.subscription = committed
		let request = self.start(.legacyManual, on: coordinator)
		try await waitUntil { quota.intents.count == 2 }
		elapsed = .seconds(51)
		quota.release()
		await request.value
		XCTAssertEqual(coordinator.latestSnapshot?.data.subscription, committed)
	}

	func testShownAlertIsAcknowledgedAfterItsActionWasCancelled() async throws {
		let quota = IntentQuotaRecorder()
		quota.alerts = [Self.alert("a")]
		let alerts = IntentAlertDeliverer()
		let coordinator = DesktopRefreshCoordinator(host: IntentRefreshHost(), quotaRefresher: quota, alertDeliverer: alerts, snapshotStore: nil)
		defer {
			coordinator.stopAppWork()
			quota.release()
			alerts.release()
		}
		let button = start(.explicitManual, on: coordinator)
		try await waitUntil { quota.intents.count == 1 }
		quota.release()
		try await waitUntil { alerts.offered.count == 1 }
		button.cancel()
		await button.value
		alerts.release()
		try await waitUntil { quota.acknowledged.count == 1 }
		XCTAssertEqual(quota.acknowledged, [["a"]])
		XCTAssertFalse(quota.acknowledgedWhileCancelled, "a cancelled call never reaches the helper")
		XCTAssertEqual(quota.fetches, 0)
	}

	func testOverlappingActionsOfferADueAlertOnceUntilItIsRefused() async throws {
		for accepted in [true, false] {
			let quota = IntentQuotaRecorder()
			quota.alerts = [Self.alert("a")]
			let alerts = IntentAlertDeliverer()
			alerts.accepts = accepted
			let coordinator = DesktopRefreshCoordinator(host: IntentRefreshHost(), quotaRefresher: quota, alertDeliverer: alerts, snapshotStore: nil)
			defer {
				coordinator.stopAppWork()
				quota.release()
				alerts.release()
			}
			let periodic = start(.periodic, on: coordinator)
			try await waitUntil { quota.intents.count == 1 }
			let legacy = start(.legacyManual, on: coordinator)
			try await waitUntil { quota.intents.count == 2 }
			let local = start(.localOnly, on: coordinator)
			try await waitUntil { quota.intents.count == 3 }
			// The first two answers carry the same alert before anyone could
			// acknowledge it; the third was read before that as well.
			quota.release(1)
			try await waitUntil { alerts.offered.count == 1 }
			// Its own request ends without waiting for the first delivery.
			quota.release(1)
			try await waitUntil { quota.fetches == 1 }
			await legacy.value
			XCTAssertEqual(alerts.offered, [["a"]])
			alerts.release()
			await periodic.value
			quota.release()
			if !accepted { try await waitUntil { alerts.offered.count == 2 } }
			alerts.release()
			await local.value
			XCTAssertEqual(alerts.offered, accepted ? [["a"]] : [["a"], ["a"]])

			// With nothing running, a still due alert is a new offer.
			let next = start(.periodic, on: coordinator)
			try await waitUntil { quota.intents.count == 4 }
			quota.release()
			try await waitUntil { alerts.offered.count == (accepted ? 2 : 3) }
			alerts.release()
			await next.value
		}
	}

	func testCancelAndStopRejectLateCompletions() async throws {
		let quota = IntentQuotaRecorder()
		let coordinator = DesktopRefreshCoordinator(host: IntentRefreshHost(), quotaRefresher: quota, snapshotStore: nil)
		defer { quota.release() }
		let first = start(.explicitManual, on: coordinator)
		try await waitUntil { quota.intents.count == 1 }
		first.cancel()
		quota.release()
		await first.value
		XCTAssertEqual(quota.fetches, 0)

		let second = start(.legacyManual, on: coordinator)
		try await waitUntil { quota.intents.count == 2 }
		coordinator.stopAppWork()
		quota.release()
		await second.value
		XCTAssertEqual(quota.fetches, 0)
		await coordinator.requestExplicitManualRefresh()
		XCTAssertEqual(quota.intents.count, 2)
	}

	func testOldIdentityCannotFetchOrPublishAfterRootChanges() async throws {
		let old = try servingCoordinatorFixture(id: "old-root", full: true)
		let new = try servingCoordinatorFixture(id: "new-root", full: true,
			generationChanges: ["state_identity": "fixture-replacement", "core_epoch": 88])
		let host = IntentServingHost(old)
		let quota = IntentQuotaRecorder()
		let now = try XCTUnwrap(DesktopTimestamp.date(from: old.header.generatedAt))
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: nil, wallNow: { now })
		defer { quota.release() }
		let startup = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		try await waitUntil { quota.intents.count == 1 }
		quota.release()
		await startup.value
		XCTAssertEqual(coordinator.servingHeader, old.header)
		XCTAssertEqual(quota.fetches, 1)
		host.snapshot = new
		let button = start(.explicitManual, on: coordinator)
		try await waitUntil { quota.intents.count == 2 && coordinator.servingHeader == new.header }
		XCTAssertEqual(quota.intents[1].stateIdentity, old.header.generation.stateIdentity)
		quota.release()
		await button.value
		XCTAssertEqual(quota.fetches, 1)
		XCTAssertEqual(coordinator.servingHeader, new.header)
	}

	func testEveryEntryReachesTheHelperWithItsOwnFlag() async throws {
		let process = IntentTransportProcess()
		let coordinator = DesktopRefreshCoordinator(host: IntentRefreshHost(), quotaRefresher: try runner(process), snapshotStore: nil)
		defer { coordinator.stopAppWork() }
		for source in [DesktopQuotaRefreshIntent.Source.localOnly, .periodic, .legacyManual, .explicitManual] {
			await start(source, on: coordinator).value
		}
		let sent = await process.calls.map(\.arguments).filter { $0.contains("quota-refresh") }
		XCTAssertEqual(sent, [
			["--format", "json", "desktop", "quota-refresh", "--local-only"],
			["--format", "json", "desktop", "quota-refresh"],
			["--format", "json", "desktop", "quota-refresh", "--legacy-manual"],
			["--format", "json", "desktop", "quota-refresh", "--manual"],
		])
	}

	// Another caller upgrades the state, which may take minutes. An action that
	// arrives meanwhile still ends by its own deadline or cancellation, and the
	// upgrade and a caller that can wait are not affected.
	func testQueuedActionEndsOnItsOwnWhileAnUpgradeGoesOn() async throws {
		let root = try temporaryDirectory()
		let gate = IntentUpgradeGate(root: root)
		let session = NativeOwnershipSession(accountHome: { root })
		defer { Task { await gate.finish() } }
		let resolve = { @Sendable (deadline: ContinuousClock.Instant?) in
			try await session.resolve(endingAt: deadline, query: { try await gate.location() }, migrate: { try await gate.upgrade() })
		}
		let upgrading = Task { try await resolve(nil) }
		try await waitUntil { await gate.upgrades == 1 }
		let patient = Task { try await resolve(nil) }
		let expiring = Task { try await resolve(ContinuousClock.now + .milliseconds(80)) }
		let cancelled = Task { try await resolve(ContinuousClock.now + .seconds(50)) }
		let ended = [expectation(description: "expired"), expectation(description: "cancelled")]
		var failures: [any Error] = []
		for (task, end) in zip([expiring, cancelled], ended) {
			Task {
				do { _ = try await task.value } catch { failures.append(error) }
				end.fulfill()
			}
		}
		await fulfillment(of: [ended[0]], timeout: 3)
		XCTAssertEqual(failures.first as? HelperExecutionError, .timedOut)
		cancelled.cancel()
		await fulfillment(of: [ended[1]], timeout: 3)
		XCTAssertTrue(failures.last is CancellationError, "\(failures)")
		let running = await gate.isUpgrading
		XCTAssertTrue(running, "the upgrade was cut short")
		await gate.finish()
		let upgraded = try await upgrading.value
		let waited = try await patient.value
		XCTAssertEqual(upgraded.path, root.path)
		XCTAssertEqual(waited.path, root.path)
		let next = try await resolve(ContinuousClock.now + .seconds(5))
		XCTAssertEqual(next.path, root.path)
		let upgrades = await gate.upgrades
		XCTAssertEqual(upgrades, 1)
	}

	// The shared ownership lock has a wait of its own, 5 seconds. An action
	// with less than that left does not outstay its deadline there.
	func testActionLeavesTheOwnershipLockAtItsDeadline() async throws {
		let account = try temporaryDirectory()
		let directory = account.appendingPathComponent("Library/Application Support/AgentDeck")
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		let lock = Darwin.open(directory.appendingPathComponent("ownership.lock").path, O_CREAT | O_RDWR | O_CLOEXEC, 0o600)
		XCTAssertGreaterThanOrEqual(lock, 0)
		defer { Darwin.close(lock) }
		XCTAssertEqual(flock(lock, LOCK_EX | LOCK_NB), 0)
		let location = try installedLocation(account)
		let session = NativeOwnershipSession(accountHome: { account }, lockWait: .seconds(5))
		let started = ContinuousClock.now
		do {
			_ = try await session.resolve(endingAt: started + .milliseconds(100), query: { location })
			XCTFail("the lock was held by another program")
		} catch {
			XCTAssertEqual(error as? HelperExecutionError, .timedOut)
		}
		XCTAssertLessThan(ContinuousClock.now - started, .seconds(3))
		XCTAssertEqual(flock(lock, LOCK_UN), 0)
		let root = try await session.resolve(endingAt: ContinuousClock.now + .seconds(5), query: { location })
		XCTAssertEqual(root.lastPathComponent, ".agentdeck")
		session.close()
	}

	// The first look at the state can use up the action. A free lock is no
	// reason to go on, and nothing of the attempt stays behind.
	func testActionThatEndedBeforeTheOwnershipLockDoesNotTakeIt() async throws {
		let account = try temporaryDirectory()
		let location = try installedLocation(account)
		let reads = OSAllocatedUnfairLock(initialState: 0)
		let session = NativeOwnershipSession(accountHome: { account })
		let deadline = ContinuousClock.now + .milliseconds(50)
		do {
			_ = try await session.resolve(endingAt: deadline, query: {
				reads.withLock { $0 += 1 }
				try await Task.sleep(until: deadline + .milliseconds(5), clock: .continuous)
				return location
			})
			XCTFail("an action went on after its deadline")
		} catch {
			XCTAssertEqual(error as? HelperExecutionError, .timedOut)
		}
		XCTAssertEqual(reads.withLock { $0 }, 1)
		XCTAssertFalse(FileManager.default.fileExists(atPath: account.appendingPathComponent("Library").path))
		let root = try await session.resolve(endingAt: ContinuousClock.now + .seconds(5), query: { location })
		XCTAssertEqual(root.lastPathComponent, ".agentdeck")
		session.close()
	}

	// The lock can also come free once the action is over, between two tries.
	func testActionThatEndedWhileWaitingGivesTheOwnershipLockBack() async throws {
		let account = try temporaryDirectory()
		let directory = account.appendingPathComponent("Library/Application Support/AgentDeck")
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		let lock = Darwin.open(directory.appendingPathComponent("ownership.lock").path, O_CREAT | O_RDWR | O_CLOEXEC, 0o600)
		XCTAssertGreaterThanOrEqual(lock, 0)
		defer { Darwin.close(lock) }
		let location = try installedLocation(account)
		// A try can also fail after the deadline and never see the free lock.
		for _ in 1...4 {
			XCTAssertEqual(flock(lock, LOCK_EX | LOCK_NB), 0)
			let reads = OSAllocatedUnfairLock(initialState: 0)
			let session = NativeOwnershipSession(accountHome: { account }, lockWait: .seconds(5))
			let deadline = ContinuousClock.now + .milliseconds(60)
			let holder = Task.detached {
				try await Task.sleep(until: deadline, clock: .continuous)
				return flock(lock, LOCK_UN)
			}
			do {
				_ = try await session.resolve(endingAt: deadline, query: {
					reads.withLock { $0 += 1 }
					return location
				})
				XCTFail("an action went on after its deadline")
			} catch {
				XCTAssertEqual(error as? HelperExecutionError, .timedOut)
			}
			XCTAssertEqual(reads.withLock { $0 }, 1)
			let released = try await holder.value
			XCTAssertEqual(released, 0)
			XCTAssertEqual(flock(lock, LOCK_EX | LOCK_NB), 0, "the action kept the lock")
			XCTAssertEqual(flock(lock, LOCK_UN), 0)
			session.close()
		}
	}

	func testCommandCarriesOnlyTheRemainingBudgetAndOriginalAction() async throws {
		let process = IntentTransportProcess()
		let runner = try runner(process)
		let intent = DesktopQuotaRefreshIntent(actionID: .init(rawValue: 42), source: .explicitManual,
			deadline: ContinuousClock.now + .seconds(4), stateIdentity: nil, coreEpoch: nil)
		_ = await runner.refreshQuota(intent: intent)
		let calls = await process.calls
		let call = try XCTUnwrap(calls.first)
		// The helper ends at its budget; only then does the transport's own
		// limit begin to run out.
		let grace = call.timeout - .milliseconds(try XCTUnwrap(call.milliseconds))
		XCTAssertGreaterThanOrEqual(grace, .seconds(5))
		XCTAssertLessThan(grace, .seconds(5) + .milliseconds(2))
		XCTAssertEqual(calls.count, 1)
		XCTAssertEqual(call.arguments, ["--format", "json", "desktop", "quota-refresh", "--manual"])
		XCTAssertEqual(call.actionID, "42")
		XCTAssertLessThan(try XCTUnwrap(call.milliseconds), 4_000)
		XCTAssertGreaterThan(try XCTUnwrap(call.milliseconds), 0)
		let expired = DesktopQuotaRefreshIntent(actionID: .init(rawValue: 43), source: .explicitManual,
			deadline: ContinuousClock.now - .seconds(1), stateIdentity: nil, coreEpoch: nil)
		_ = await runner.refreshQuota(intent: expired)
		let finalCount = await process.calls.count
		XCTAssertEqual(finalCount, 1)
	}

	func testSpentBudgetStartsNoQueryButNeverCutsAnUpgrade() async throws {
		let process = IntentTransportProcess(needsUpgrade: true)
		let runner = try runner(process)
		let intent = DesktopQuotaRefreshIntent(actionID: .init(rawValue: 44), source: .legacyManual,
			deadline: ContinuousClock.now + .milliseconds(100), stateIdentity: nil, coreEpoch: nil)
		_ = await runner.refreshQuota(intent: intent)
		let upgrades = await process.upgrades
		let calls = await process.calls
		XCTAssertEqual(upgrades, [EmbeddedHelperRunner.stateMigrationTimeout])
		XCTAssertEqual(calls.count, 0)
		let next = DesktopQuotaRefreshIntent(actionID: .init(rawValue: 45), source: .legacyManual,
			deadline: ContinuousClock.now + .seconds(50), stateIdentity: nil, coreEpoch: nil)
		_ = await runner.refreshQuota(intent: next)
		let after = await process.calls
		XCTAssertEqual(after.map(\.arguments), [["--format", "json", "desktop", "quota-refresh", "--legacy-manual"]])
	}

	private func installedLocation(_ account: URL) throws -> NativeStateLocation {
		try NativeStateLocation.decode(JSONSerialization.data(withJSONObject: [
			"schema_version": 1, "command": "desktop.state-location", "partial": false,
			"data": ["installed": true, "state_root": account.appendingPathComponent(".agentdeck").path],
		]))
	}

	private func temporaryDirectory() throws -> URL {
		let dir = FileManager.default.temporaryDirectory.resolvingSymlinksInPath().appendingPathComponent(UUID().uuidString)
		try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
		addTeardownBlock { try? FileManager.default.removeItem(at: dir) }
		return dir
	}

	private func runner(_ process: IntentTransportProcess) throws -> EmbeddedHelperRunner {
		let dir = try temporaryDirectory()
		let helpers = dir.appendingPathComponent("Contents/Helpers")
		try FileManager.default.createDirectory(at: helpers, withIntermediateDirectories: true)
		let executable = helpers.appendingPathComponent("agentdeck")
		try Data().write(to: executable)
		try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: executable.path)
		return EmbeddedHelperRunner(appBundleURL: dir, process: process, environment: ["HOME": dir.path],
			ownershipSession: NativeOwnershipSession(accountHome: { dir }))
	}

	private static func alert(_ id: String) -> DesktopQuotaAlertV1 {
		DesktopQuotaAlertV1(id: id, kind: .threshold, client: "codex", usedPercent: 91, threshold: 90)
	}

	private func start(_ source: DesktopQuotaRefreshIntent.Source, on coordinator: DesktopRefreshCoordinator) -> Task<Void, Never> {
		Task {
			switch source {
			case .periodic: await coordinator.requestQuotaRefresh(manual: false)
			case .legacyManual: await coordinator.requestQuotaRefresh(manual: true)
			case .explicitManual: await coordinator.requestExplicitManualRefresh()
			case .localOnly: await coordinator.requestLocalQuotaRefresh()
			}
		}
	}

	private func waitUntil(_ condition: () async -> Bool) async throws {
		let deadline = ContinuousClock.now + .seconds(3)
		while !(await condition()) {
			guard ContinuousClock.now < deadline else { throw HelperExecutionError.timedOut }
			try await Task.sleep(for: .milliseconds(5))
		}
	}
}

@MainActor private final class IntentQuotaRecorder: DesktopQuotaRefreshing {
	private(set) var intents: [DesktopQuotaRefreshIntent] = []
	private(set) var fetches = 0
	private(set) var acknowledged: [[String]] = []
	private(set) var acknowledgedWhileCancelled = false
	var alerts: [DesktopQuotaAlertV1] = []
	var subscription: DesktopSubscriptionSnapshotV1?
	private var held: [CheckedContinuation<Void, Never>] = []

	func refreshQuota(intent: DesktopQuotaRefreshIntent) async -> [DesktopQuotaAlertV1] {
		intents.append(intent)
		await withCheckedContinuation { held.append($0) }
		return alerts
	}

	/// Answers the oldest `count` requests, or all of them.
	func release(_ count: Int = .max) {
		let waiters = held.prefix(count)
		held.removeFirst(waiters.count)
		for waiter in waiters { waiter.resume() }
	}

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] { [] }
	func acknowledgeQuotaAlerts(ids: [String]) async {
		acknowledged.append(ids)
		acknowledgedWhileCancelled = acknowledgedWhileCancelled || Task.isCancelled
	}
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? {
		fetches += 1
		return subscription
	}
}

@MainActor private final class IntentAlertDeliverer: QuotaAlertDelivering {
	private(set) var offered: [[String]] = []
	var accepts = true
	private var held: [CheckedContinuation<Void, Never>] = []

	func deliver(_ alerts: [DesktopQuotaAlertV1]) async -> [String] {
		offered.append(alerts.map(\.id))
		await withCheckedContinuation { held.append($0) }
		return accepts ? alerts.map(\.id) : []
	}

	func release() {
		let waiters = held
		held.removeAll()
		for waiter in waiters { waiter.resume() }
	}
}

@MainActor private final class IntentRefreshHost: DesktopSnapshotRefreshing {
	private(set) var count = 0
	var snapshot: DesktopWireEnvelopeV1?
	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		count += 1
		guard let snapshot else { throw CancellationError() }
		return snapshot
	}
}

@MainActor private final class IntentServingHost: DesktopSnapshotRefreshing, DesktopSnapshotBootstrapping {
	var snapshot: DesktopServingSnapshotV2
	init(_ snapshot: DesktopServingSnapshotV2) { self.snapshot = snapshot }

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 { snapshot.payload }
	func readServingSnapshot() async throws -> DesktopServingSnapshotV2 { snapshot }
	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? { snapshot }
}

/// A state upgrade that takes until it is finished by hand, or 10 seconds.
private actor IntentUpgradeGate {
	private let root: URL
	private(set) var upgrades = 0
	private(set) var isUpgrading = false
	private var finished = false

	init(root: URL) { self.root = root }

	func finish() { finished = true }

	func location() throws -> NativeStateLocation {
		try NativeStateLocation.decode(JSONSerialization.data(withJSONObject: [
			"schema_version": 1, "command": "desktop.state-location", "partial": false,
			"data": ["installed": false, "state_root": root.path, "migration_required": !finished],
		]))
	}

	func upgrade() async throws {
		upgrades += 1
		isUpgrading = true
		defer { isUpgrading = false }
		let limit = ContinuousClock.now + .seconds(10)
		while !finished {
			guard ContinuousClock.now < limit else { throw HelperExecutionError.timedOut }
			try await Task.sleep(for: .milliseconds(5))
		}
	}
}

private actor IntentTransportProcess: EmbeddedHelperProcess {
	struct Call: Sendable {
		let arguments: [String]
		let actionID: String?
		let milliseconds: Int?
		let timeout: Duration
	}
	private(set) var calls: [Call] = []
	private(set) var upgrades: [Duration] = []
	private var needsUpgrade: Bool

	init(needsUpgrade: Bool = false) { self.needsUpgrade = needsUpgrade }

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		if arguments == ["desktop", "state-location", "--format", "json"] {
			try await Task.sleep(for: .milliseconds(30))
			var location: [String: Any] = ["installed": false, "state_root": try XCTUnwrap(environment["HOME"]) + "/state"]
			if needsUpgrade { location["migration_required"] = true }
			let envelope: [String: Any] = ["schema_version": 1, "command": "desktop.state-location", "partial": false, "data": location]
			return .init(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: envelope))
		}
		if arguments == ["--format", "json", "state", "migrate"] {
			upgrades.append(timeout)
			// Longer than the action that asked for it had left.
			try await Task.sleep(for: .milliseconds(150))
			needsUpgrade = false
			return .init(exitStatus: 0, stdout: Data())
		}
		calls.append(.init(arguments: arguments, actionID: environment["AGENTDECK_QUOTA_ACTION_ID"],
			milliseconds: environment["AGENTDECK_QUOTA_BUDGET_MS"].flatMap(Int.init), timeout: timeout))
		return .init(exitStatus: 0, stdout: Data(#"{"data":{"gate_reasons":{},"alerts":[]}}"#.utf8))
	}
}
