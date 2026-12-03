import XCTest
@_spi(DesktopApp) @testable import AgentDeckShared

@MainActor
final class DesktopRefreshSchedulerTests: XCTestCase {
	func testClaudeQuotaWatcherFiresOnlyForTheConfiguredFile() async throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let target = directory.appendingPathComponent("target")
		let alias = directory.appendingPathComponent("alias")
		try FileManager.default.createDirectory(at: target, withIntermediateDirectories: true)
		try FileManager.default.createSymbolicLink(at: alias, withDestinationURL: target)
		let file = alias.appendingPathComponent(".claude.json")
		let unexpected = expectation(description: "unrelated file must not trigger refresh")
		unexpected.isInverted = true
		let fired = expectation(description: "Claude configuration changed")
		var changingTarget = false
		let watcher = ClaudeQuotaFileWatcher(fileURL: file) {
			if changingTarget { fired.fulfill() } else { unexpected.fulfill() }
		}
		XCTAssertTrue(watcher.setEnabled(true))
		defer { watcher.setEnabled(false) }
		try Data("noise".utf8).write(to: alias.appendingPathComponent(".claude.json.bak"))
		let quiet = await XCTWaiter.fulfillment(of: [unexpected], timeout: 3)
		XCTAssertEqual(quiet, .completed)

		changingTarget = true
		try Data("{}".utf8).write(to: file, options: .atomic)
		let result = await XCTWaiter.fulfillment(of: [fired], timeout: 5)
		XCTAssertEqual(result, .completed)
	}

	func testClaudeQuotaWatcherStaysStoppedWhileReadingIsOff() throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let watcher = ClaudeQuotaFileWatcher(fileURL: directory.appendingPathComponent(".claude.json")) {}
		defer { watcher.setEnabled(false) }
		XCTAssertFalse(watcher.setEnabled(false), "reading off must not start a stream")
		XCTAssertFalse(watcher.isWatching)
		XCTAssertTrue(watcher.setEnabled(true))
		XCTAssertTrue(watcher.isWatching)
		XCTAssertFalse(watcher.setEnabled(false))
		XCTAssertFalse(watcher.isWatching, "turning reading off must stop the stream")
	}

	func testClaudeQuotaWatcherDebounceUsesOneSecondOfQuietAndCancelsOnDisable() async {
		let time = ClaudeWatcherTestClock()
		var requests = 0
		let watcher = ClaudeQuotaFileWatcher(
			fileURL: FileManager.default.temporaryDirectory.appendingPathComponent(".claude.json"), clock: time.clock
		) { requests += 1 }
		watcher.fileChanged()
		await time.advance(by: .milliseconds(750))
		watcher.fileChanged()
		await time.advance(by: .milliseconds(999))
		XCTAssertEqual(requests, 0)
		await time.advance(by: .milliseconds(1))
		XCTAssertEqual(requests, 1)

		watcher.fileChanged()
		watcher.setEnabled(false)
		await time.advance(by: .seconds(1))
		XCTAssertEqual(requests, 1, "disabling clears a pending debounce")
	}

	func testQuotaLocalOnlyAndFullReuseInBothDirections() async {
		XCTAssertEqual(EmbeddedHelperRunner.quotaRefreshTimeout, .seconds(55))
		for localFirst in [true, false] {
			let firstRequest = expectation(description: "first quota transport entered")
			let quota = ModeRecordingQuotaRefresher(firstRequest: firstRequest)
			let coordinator = DesktopRefreshCoordinator(
				host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil
			)
			let first = Task {
				if localFirst {
					await coordinator.requestLocalQuotaRefresh()
				} else {
					await coordinator.requestQuotaRefresh(manual: true)
				}
			}
			let result = await XCTWaiter.fulfillment(of: [firstRequest], timeout: 3)
			XCTAssertEqual(result, .completed)
			let secondRequest = expectation(description: "second request joined the coordinator")
			let second = Task {
				secondRequest.fulfill()
				if localFirst {
					await coordinator.requestQuotaRefresh(manual: true)
				} else {
					await coordinator.requestLocalQuotaRefresh()
				}
			}
			let joined = await XCTWaiter.fulfillment(of: [secondRequest], timeout: 3)
			XCTAssertEqual(joined, .completed)
			XCTAssertEqual(quota.modes, [localFirst ? .local : .manual])
			quota.releaseFirst()
			await first.value
			await second.value
			XCTAssertEqual(quota.modes, localFirst ? [.local, .manual] : [.manual])
		}
	}

	func testQueuedPeriodicQuotaRefreshUpgradesToManual() async {
		let firstRequest = expectation(description: "local quota transport entered")
		let queued = expectation(description: "periodic refresh reached the coordinator")
		let upgrade = expectation(description: "manual refresh reached the coordinator")
		let quota = ModeRecordingQuotaRefresher(firstRequest: firstRequest)
		let coordinator = DesktopRefreshCoordinator(
			host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil
		)
		let local = Task { await coordinator.requestLocalQuotaRefresh() }
		await waitForQuotaRequest(firstRequest)
		let periodic = Task {
			queued.fulfill()
			await coordinator.requestQuotaRefresh(manual: false)
		}
		await waitForQuotaRequest(queued)
		let manual = Task {
			upgrade.fulfill()
			await coordinator.requestQuotaRefresh(manual: true)
		}
		await waitForQuotaRequest(upgrade)
		XCTAssertEqual(quota.modes, [.local])
		quota.releaseFirst()
		await local.value
		await periodic.value
		await manual.value
		XCTAssertEqual(quota.modes, [.local, .manual], "run one upgraded follow-up")
	}

	func testButtonWaitsForOrdinaryQuotaAndConsumesOneExplicitCycle() async {
		let first = expectation(description: "periodic transport entered")
		let quota = ModeRecordingQuotaRefresher(firstRequest: first)
		let coordinator = DesktopRefreshCoordinator(host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil)
		let periodic = Task { await coordinator.requestQuotaRefresh(manual: false) }
		await waitForQuotaRequest(first)
		let button = Task { await coordinator.requestExplicitManualRefresh() }
		let keyboard = Task { await coordinator.requestQuotaRefresh(manual: true) }
		let local = Task { await coordinator.requestLocalQuotaRefresh() }
		await Task.yield()
		XCTAssertEqual(quota.modes, [.periodic])
		quota.releaseFirst()
		await periodic.value
		await keyboard.value
		await local.value
		await button.value
		XCTAssertEqual(quota.modes.filter { $0 == .explicit }, [.explicit])
		XCTAssertEqual(quota.modes.first, .periodic)
		await coordinator.requestFullRefresh(trigger: .keyboardRefresh)
		await coordinator.requestFullRefresh(trigger: .providerSwitch)
		await coordinator.requestFullRefresh(trigger: .manual)
		XCTAssertEqual(quota.modes.suffix(3), [.manual, .manual, .manual])
	}

	func testAntigravityEventsAdmitOnlyNativeSourcesAndStaticQuotaPaths() {
		let home = "/private/tmp/fixture-home"
		for root in ["antigravity-cli", "antigravity", "antigravity-ide"] {
			let base = home + "/.gemini/" + root
			for file in ["conversation_summaries.db", "conversation_summaries.db-wal", "conversation_summaries.db-shm",
			             "brain/session/.system_generated/logs/transcript.jsonl", "brain/session/.system_generated/logs/transcript_full.jsonl"] {
				XCTAssertEqual(DesktopSourceChangeMonitor.antigravityChange(base + "/" + file, home: home), .source)
			}
			for file in ["conversations/session.db", "brain/session/transcript.jsonl", "brain/a\\b/.system_generated/logs/transcript.jsonl",
			             "cache/secrets.json", "trace.jsonl", "conversation_summaries.db-journal"] {
				XCTAssertNil(DesktopSourceChangeMonitor.antigravityChange(base + "/" + file, home: home))
			}
			for path in ["settings.json", "cache/onboarding.json"] {
				XCTAssertEqual(DesktopSourceChangeMonitor.antigravityChange(base + "/" + path, home: home),
					root == "antigravity-cli" ? .quota : nil)
			}
		}
		XCTAssertNil(DesktopSourceChangeMonitor.antigravityChange(home + "-other/.gemini/antigravity-cli/settings.json", home: home))
	}

	func testStopAppWorkCancelsQueuedQuotaRefresh() async {
		let firstRequest = expectation(description: "local quota transport entered")
		let queued = expectation(description: "manual refresh reached the coordinator")
		let quota = ModeRecordingQuotaRefresher(firstRequest: firstRequest)
		let coordinator = DesktopRefreshCoordinator(
			host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil
		)
		let local = Task { await coordinator.requestLocalQuotaRefresh() }
		await waitForQuotaRequest(firstRequest)
		let manual = Task {
			queued.fulfill()
			await coordinator.requestQuotaRefresh(manual: true)
		}
		await waitForQuotaRequest(queued)
		XCTAssertEqual(quota.modes, [.local])
		coordinator.stopAppWork()
		quota.releaseFirst()
		await local.value
		await manual.value
		XCTAssertEqual(quota.modes, [.local], "stopping must cancel the queued transport call")
	}

	private func waitForQuotaRequest(_ expectation: XCTestExpectation) async {
		let result = await XCTWaiter.fulfillment(of: [expectation], timeout: 3)
		XCTAssertEqual(result, .completed)
	}

	func testContinuousClockFiresOnDeadlineAndCancelsScheduledWork() async {
		let clock = DesktopRefreshClock.continuous
		let fired = expectation(description: "scheduled callback")
		let cancelled = expectation(description: "cancelled callback")
		cancelled.isInverted = true
		let deadline = clock.now() + .milliseconds(25)
		let cancel = clock.schedule(deadline) {
			cancelled.fulfill()
			return nil
		}
		cancel()
		let cleanup = clock.schedule(deadline) {
			XCTAssertGreaterThanOrEqual(clock.now(), deadline)
			fired.fulfill()
			return nil
		}
		defer { cleanup() }
		let result = await XCTWaiter.fulfillment(of: [fired, cancelled], timeout: 1)
		XCTAssertEqual(result, .completed)
	}

	func testTranscriptEventsRecognizeCompressedCodexOnly() {
		for codex in ["/synthetic/.codex/sessions", "/synthetic/.codex/archived_sessions"] {
			XCTAssertTrue(DesktopSourceChangeMonitor.watchesTranscript(codex + "/rollout.jsonl", under: codex))
			XCTAssertTrue(DesktopSourceChangeMonitor.watchesTranscript(codex + "/rollout.jsonl.zst", under: codex))
			XCTAssertFalse(DesktopSourceChangeMonitor.watchesTranscript(codex + "/rollout.jsonl.zst.tmp", under: codex))
		}
		let claude = "/synthetic/.claude/projects"
		XCTAssertTrue(DesktopSourceChangeMonitor.watchesTranscript(claude + "/session.jsonl", under: claude))
		XCTAssertFalse(DesktopSourceChangeMonitor.watchesTranscript(claude + "/session.jsonl.zst", under: claude))
	}

	func testSourceMonitorObservesRealWritesAndStopsWithOwner() async throws {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		let root = home.appendingPathComponent(".codex/sessions")
		try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
		defer { try? FileManager.default.removeItem(at: home) }
		let recorder = SchedulerRequestRecorder()
		let monitor = DesktopSourceChangeMonitor(home: home) { recorder.triggers.append(.sourceChange) }
		XCTAssertTrue(monitor.start())
		defer { monitor.stop() }
		let source = root.appendingPathComponent("synthetic.jsonl.zst")
		try Data("{}\n".utf8).write(to: source)
		let deadline = ContinuousClock.now + .seconds(3)
		while recorder.triggers.isEmpty && ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
		XCTAssertFalse(recorder.triggers.isEmpty)
		monitor.stop()
		let count = recorder.triggers.count
		try Data("{}\n{}\n".utf8).write(to: source)
		try await Task.sleep(for: .milliseconds(300))
		XCTAssertEqual(recorder.triggers.count, count)
	}

	func testAutomaticUpdatesWatchOnlyWhileEnabledAndNeverSchedulePeriodically() {
		let probe = AutomaticUpdateProbe()
		let updates = probe.make(enabled: true)
		XCTAssertFalse(updates.isWatching, "nothing watches before the startup restore settles")

		updates.start()
		XCTAssertTrue(updates.isWatching)
		XCTAssertEqual(probe.starts, 1)
		XCTAssertTrue(probe.triggers.isEmpty, "the startup update is the launch reconciliation")

		updates.setEnabled(false)
		XCTAssertFalse(updates.isWatching)
		XCTAssertEqual(probe.stops, 1)
		updates.didWake()
		XCTAssertTrue(probe.triggers.isEmpty, "off means no watching and no wake reconciliation")

		updates.setEnabled(true)
		XCTAssertTrue(updates.isWatching)
		XCTAssertEqual(probe.triggers, [.wake], "re-enabling reconciles changes made while off")

		updates.stop()
		XCTAssertFalse(updates.isWatching)
		updates.didWake()
		XCTAssertEqual(probe.triggers, [.wake])
		XCTAssertEqual(probe.starts, 2)
		XCTAssertEqual(probe.stops, 2)
	}

	func testWakeRequestsOneReconciliationEachWhileEnabled() {
		let probe = AutomaticUpdateProbe()
		let updates = probe.make(enabled: true)
		updates.didWake()
		XCTAssertTrue(probe.triggers.isEmpty, "a wake before start is covered by the startup update")
		updates.start()
		updates.didWake()
		updates.didWake()
		XCTAssertEqual(probe.triggers, [.wake, .wake])
	}

	func testDisabledAtLaunchStartsNothingUntilEnabled() {
		let probe = AutomaticUpdateProbe()
		let updates = probe.make(enabled: false)
		updates.start()
		XCTAssertFalse(updates.isWatching)
		XCTAssertEqual(probe.starts, 0)
		updates.setEnabled(true)
		XCTAssertTrue(updates.isWatching)
		XCTAssertEqual(probe.triggers, [.wake])
	}

	func testToggleBeforeStartOnlyRecordsThePreference() {
		let probe = AutomaticUpdateProbe()
		let updates = probe.make(enabled: true)
		updates.setEnabled(false)
		updates.setEnabled(true)
		XCTAssertEqual(probe.starts, 0)
		XCTAssertTrue(probe.triggers.isEmpty)
		updates.start()
		XCTAssertTrue(updates.isWatching)
		XCTAssertTrue(probe.triggers.isEmpty)
	}

	func testFailedWatchStartIsNotReportedAsWatching() {
		let probe = AutomaticUpdateProbe()
		probe.startSucceeds = false
		let updates = probe.make(enabled: true)
		updates.start()
		XCTAssertFalse(updates.isWatching)
		updates.setEnabled(false)
		XCTAssertEqual(probe.stops, 0, "a watch that never started is not stopped")
	}

	func testQuotaTickNeverRequestsDataAndQuotaRemainsOwnedUntilStopped() async {
		let quota = SuspendedPeriodicQuota()
		let driver = DesktopRefreshPeriodicDriver {
			await quota.run()
		}

		let tick = Task { await driver.tick(quotaEnabled: true) }
		await quota.waitUntilSuspended()
		await driver.tick(quotaEnabled: true)

		let quotaRuns = await quota.runCount
		XCTAssertEqual(quotaRuns, 1)
		await tick.value
		XCTAssertTrue(driver.hasActiveQuotaRequest)
		driver.cancel()
		XCTAssertTrue(driver.hasActiveQuotaRequest, "cancelled quota work remains owned until its operation exits")
		await quota.resume()
		await driver.waitForQuotaIdle()
		XCTAssertFalse(driver.hasActiveQuotaRequest)
		await driver.tick(quotaEnabled: false)
		XCTAssertFalse(driver.hasActiveQuotaRequest)
	}
}

@MainActor
private final class ClaudeWatcherTestClock {
	private var now = ContinuousClock.now
	private var pending: (deadline: ContinuousClock.Instant, fire: DesktopRefreshClock.Fire)?

	var clock: DesktopRefreshClock {
		DesktopRefreshClock(now: { self.now }, schedule: { deadline, fire in
			XCTAssertNil(self.pending)
			self.pending = (deadline, fire)
			return { self.pending = nil }
		})
	}

	func advance(by duration: Duration) async {
		now += duration
		guard let pending, pending.deadline <= now else { return }
		self.pending = nil
		await pending.fire()?.value
	}
}

@MainActor
private final class ModeRecordingQuotaRefresher: DesktopQuotaRefreshing {
	enum Mode { case local, periodic, manual, explicit }

	private(set) var modes = [Mode]()
	private let firstRequest: XCTestExpectation
	private var firstContinuation: CheckedContinuation<Void, Never>?

	init(firstRequest: XCTestExpectation) {
		self.firstRequest = firstRequest
	}

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		await record(manual ? .manual : .periodic)
	}

	func refreshLocalQuota() async -> [DesktopQuotaAlertV1] {
		await record(.local)
	}

	func refreshExplicitQuota() async -> [DesktopQuotaAlertV1] {
		await record(.explicit)
	}

	private func record(_ mode: Mode) async -> [DesktopQuotaAlertV1] {
		modes.append(mode)
		if modes.count == 1 {
			await withCheckedContinuation {
				firstContinuation = $0
				firstRequest.fulfill()
			}
		}
		return []
	}

	func releaseFirst() {
		firstContinuation?.resume()
		firstContinuation = nil
	}

	func acknowledgeQuotaAlerts(ids: [String]) async {}
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? { nil }
}

private final class UnusedQuotaScheduleHost: DesktopSnapshotRefreshing {
	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		throw CancellationError()
	}
}

@MainActor
private final class AutomaticUpdateProbe {
	var starts = 0
	var stops = 0
	var startSucceeds = true
	var triggers = [DesktopFullRefreshTrigger]()

	func make(enabled: Bool) -> DesktopAutomaticUpdates {
		DesktopAutomaticUpdates(
			enabled: enabled,
			startWatching: { [unowned self] in
				starts += 1
				return startSucceeds
			},
			stopWatching: { [unowned self] in stops += 1 },
			request: { [unowned self] in triggers.append($0) }
		)
	}
}

@MainActor
private final class SchedulerRequestRecorder {
	var triggers = [DesktopFullRefreshTrigger]()
}

private actor SuspendedPeriodicQuota {
	private(set) var runCount = 0
	private var continuation: CheckedContinuation<Void, Never>?

	func run() async {
		runCount += 1
		await withCheckedContinuation { continuation = $0 }
	}

	func waitUntilSuspended() async {
		while continuation == nil { await Task.yield() }
	}

	func resume() {
		continuation?.resume()
		continuation = nil
	}
}
