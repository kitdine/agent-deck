import AppKit
import XCTest
@testable import AgentDeck
@_spi(DesktopApp) @testable import AgentDeckShared

/// H1: every way out of the App joins one drain, and the shared ownership lock
/// is given up only when nothing of the App can still use the state.
@MainActor
final class ResidentAppDrainTests: XCTestCase {
	func testTheReadOnlyChildIsReapedOnItsOwnScheduleBeforeTheLockIsGivenUp() async throws {
		let site = try makeSite()
		let clock = DrainClock()
		let child = StubbornReader()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck-dev"), installed: false)
		let runner = site.runner(helper, resident: ResidentHelperSession(
			timing: ResidentHelperTiming(now: { clock.now() }, sleep: { try await clock.sleep(until: $0) }),
			launch: { _ in child }))
		let read = Task { try await runner.sessionScopeView(.init(scope: .all, client: "all", period: "today"), recentLimit: 6) }
		await wait("the child holds a read") { child.requests == 1 }
		try await site.takeLock()
		XCTAssertFalse(try site.lockIsFree())

		var exits = 0
		let drain = makeDrain(clock, runner) { exits += 1 }
		drain.begin()
		await wait("the child was told to stop") { child.stops == 1 && clock.sleeping == [.seconds(2)] }
		clock.advance(to: 1.999)
		await settle()
		XCTAssertEqual(child.signals, [], "the child has two seconds to clear its pools")
		clock.advance(to: 2)
		await wait("termination was requested") { child.signals == [SIGTERM] && clock.sleeping == [.seconds(5)] }
		clock.advance(to: 4.999)
		await settle()
		XCTAssertEqual(child.signals, [SIGTERM])
		XCTAssertFalse(child.reaped)
		XCTAssertFalse(drain.isFinished)
		XCTAssertFalse(try site.lockIsFree(), "the lock was given up while the child was alive")
		clock.advance(to: 5)
		await wait("the drain is over") { drain.isFinished }

		XCTAssertEqual(child.signals, [SIGTERM, SIGKILL])
		XCTAssertTrue(child.reaped)
		XCTAssertTrue(try site.lockIsFree())
		XCTAssertEqual(exits, 1)
		XCTAssertFalse(drain.missedBudget)
		assertCancelled(await read.result)
	}

	func testAChildThatStopsInTimeIsNeverSignalled() async throws {
		let site = try makeSite()
		let clock = DrainClock()
		let child = StubbornReader(obeysStop: true)
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck-dev"), installed: false)
		let runner = site.runner(helper, resident: ResidentHelperSession(
			timing: ResidentHelperTiming(now: { clock.now() }, sleep: { try await clock.sleep(until: $0) }),
			launch: { _ in child }))
		let read = Task { try await runner.sessionScopeView(.init(scope: .all, client: "all", period: "today"), recentLimit: 6) }
		await wait("the child holds a read") { child.requests == 1 }
		let drain = makeDrain(clock, runner)
		drain.begin()
		await wait("the drain is over") { drain.isFinished }
		XCTAssertEqual(child.stops, 1)
		XCTAssertEqual(child.signals, [])
		XCTAssertTrue(child.reaped)
		assertCancelled(await read.result)
	}

	/// Startup reads through the child, and leaving withdraws that read first. A
	/// child that has not acknowledged the connection yet is still asked to stop.
	func testAChildThatIsStillConnectingGetsItsStopFrame() async throws {
		let site = try makeSite()
		let child = StubbornReader(obeysStop: true, acknowledges: false)
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck-dev"), installed: false)
		let runner = site.runner(helper, resident: ResidentHelperSession(launch: { _ in child }))
		let read = Task { try await runner.sessionScopeView(.init(scope: .all, client: "all", period: "today"), recentLimit: 6) }
		await wait("the child was greeted") { child.greetings == 1 }
		// The order of the drain: the caller is cancelled, then the session stops.
		read.cancel()
		assertCancelled(await read.result)
		await runner.stopResidentReads()
		XCTAssertEqual(child.stops, 1, "the connection was cut without a stop frame")
		XCTAssertEqual(child.signals, [])
		XCTAssertTrue(child.reaped)
	}

	func testLeavingDuringTheStartupReadStopsTheChildOnce() async throws {
		let site = try makeSite()
		let child = StubbornReader(obeysStop: true, acknowledges: false)
		let root = site.home.appendingPathComponent(".agentdeck-dev")
		for name in ["agentdeck.sqlite3", "sessions.sqlite3"] {
			XCTAssertTrue(FileManager.default.createFile(atPath: root.appendingPathComponent(name).path, contents: nil))
		}
		let runner = site.runner(DrainHelper(stateRoot: root, installed: false),
			resident: ResidentHelperSession(launch: { _ in child }))
		let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner), snapshotStore: nil)
		coordinator.startInitialRefresh()
		await wait("the startup read greeted the child") { child.greetings == 1 }
		let drain = makeDrain(DrainClock(), runner, coordinator)
		drain.begin()
		await wait("the drain is over") { drain.isFinished }
		XCTAssertEqual(child.stops, 1)
		XCTAssertEqual(child.signals, [])
		XCTAssertTrue(child.reaped)
	}

	/// The change the user made runs to its end, everything that only serves the
	/// App is withdrawn, and the lock stays held until the last helper is gone.
	func testAWriteCompletesWhileReadsAreWithdrawnAndTheLockStaysHeld() async throws {
		let site = try makeSite()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck"), installed: true,
			holding: ["quota-statusline", "session-scope"])
		let runner = site.runner(helper)
		_ = try await runner.resolveStateRoot()
		XCTAssertFalse(try site.lockIsFree())
		let write = Task { await runner.setQuotaStatusLine(enabled: false) }
		await wait("the write is running") { helper.started("quota-statusline") == 1 }
		let read = Task { try await runner.sessionScopeView(.init(scope: .all, client: "all", period: "today"), recentLimit: 6) }
		await wait("the read is running") { helper.started("session-scope") == 1 }
		// A third call is still asking where the state is.
		helper.hold("state-location")
		let resolving = Task { try await runner.resolveStateRoot() }
		await wait("a location query is running") { helper.waiting("state-location") }

		var exits = 0
		let drain = makeDrain(DrainClock(), runner) { exits += 1 }
		drain.begin()
		await wait("the reads were withdrawn") { helper.cancelled == ["session-scope", "state-location"] }
		helper.release("state-location")
		assertCancelled(await resolving.result)
		XCTAssertFalse(try site.lockIsFree(), "a withdrawn resolution gave the lock up")
		await settle()
		XCTAssertFalse(drain.isFinished, "the read's helper is not reaped yet")
		helper.release("session-scope")
		assertCancelled(await read.result)
		await settle()
		XCTAssertFalse(drain.isFinished, "the write is not over yet")
		XCTAssertFalse(try site.lockIsFree())

		// Nothing else starts.
		let before = helper.startedCount
		_ = await runner.setQuotaStatusLine(enabled: false)
		_ = await runner.switchProvider(ProviderSwitchTarget(client: "codex", provider: "openai", credential: nil, viaWrapper: false))
		_ = try? await runner.readServingSnapshot()
		XCTAssertEqual(helper.startedCount, before)

		helper.release("quota-statusline")
		guard case let .decoded(result) = await write.value else { return XCTFail("the accepted write lost its result") }
		XCTAssertEqual(result.result.outcome, .absent)
		await wait("the drain is over") { drain.isFinished }
		XCTAssertFalse(helper.cancelled.contains("quota-statusline"), "the write was withdrawn")
		XCTAssertTrue(try site.lockIsFree())
		XCTAssertEqual(exits, 1)
	}

	/// An alert already on screen is recorded, or the next launch repeats it.
	func testAnAlertOnScreenIsAcknowledgedBeforeTheLockIsGivenUp() async throws {
		let site = try makeSite()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck"), installed: true, holding: ["quota-alerts"])
		let runner = site.runner(helper)
		let notifications = HeldDeliverer()
		let coordinator = DesktopRefreshCoordinator(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())),
			quotaRefresher: runner, alertDeliverer: notifications, snapshotStore: nil)
		let refresh = Task { await coordinator.requestQuotaRefresh(manual: true) }
		await wait("the alert is being shown") { notifications.offered == [DrainHelper.alertID] }

		let drain = makeDrain(DrainClock(), runner, coordinator)
		drain.begin()
		await settle()
		XCTAssertFalse(drain.isFinished, "the notification callback is still out")
		notifications.release()
		await wait("the alert is being acknowledged") { helper.started("quota-alerts") == 1 }
		await settle()
		XCTAssertFalse(drain.isFinished)
		XCTAssertFalse(try site.lockIsFree())
		helper.release("quota-alerts")
		await wait("the drain is over") { drain.isFinished }
		await refresh.value

		XCTAssertEqual(helper.arguments("quota-alerts"),
			["--format", "json", "desktop", "quota-alerts", "ack", "--id", DrainHelper.alertID])
		XCTAssertEqual(helper.started("quota-snapshot"), 0, "the withdrawn action read on")
		XCTAssertTrue(try site.lockIsFree())
	}

	func testTheBudgetIsCountedFromTheFirstRequestAndMissingItReleasesNothing() async throws {
		let site = try makeSite()
		let clock = DrainClock()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck"), installed: true, holding: ["quota-statusline"])
		let runner = site.runner(helper)
		let write = Task { await runner.setQuotaStatusLine(enabled: false) }
		await wait("the write is running") { helper.started("quota-statusline") == 1 }
		var exits = 0
		let drain = makeDrain(clock, runner) { exits += 1 }
		drain.begin()
		XCTAssertEqual(clock.timers, [.seconds(25)])
		clock.advance(to: 20)
		drain.begin()
		XCTAssertEqual(clock.timers, [.seconds(25)], "another request extended the budget")
		clock.advance(to: 24.999)
		XCTAssertFalse(drain.missedBudget)
		clock.advance(to: 25)
		XCTAssertTrue(drain.missedBudget)
		await settle()
		XCTAssertFalse(drain.isFinished)
		XCTAssertEqual(exits, 0, "the App left with a writer still running")
		XCTAssertFalse(try site.lockIsFree(), "the lock was given up with a writer still running")
		XCTAssertEqual(helper.cancelled, [], "a shared writer was made to end")

		helper.release("quota-statusline")
		_ = await write.value
		await wait("the drain is over") { drain.isFinished }
		XCTAssertEqual(exits, 1)
		XCTAssertTrue(drain.missedBudget)
		XCTAssertTrue(try site.lockIsFree())
	}

	func testTimeAsleepCountsAgainstTheBudget() async throws {
		let site = try makeSite()
		let clock = DrainClock()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck"), installed: true, holding: ["quota-statusline"])
		let runner = site.runner(helper)
		let write = Task { await runner.setQuotaStatusLine(enabled: false) }
		await wait("the write is running") { helper.started("quota-statusline") == 1 }
		let drain = makeDrain(clock, runner)
		drain.begin()
		clock.advance(to: 3_600, timersFire: false)
		helper.release("quota-statusline")
		_ = await write.value
		await wait("the drain is over") { drain.isFinished }
		XCTAssertTrue(drain.missedBudget, "the drain ended an hour later and counted as on time")
	}

	func testTheAppsOwnChildrenAreReapedBeforeTheLockIsGivenUp() async throws {
		let site = try makeSite()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck"), installed: true)
		let runner = site.runner(helper)
		_ = try await runner.resolveStateRoot()
		let (gate, open) = AsyncStream<Void>.makeStream()
		var order: [String] = []
		let coordinator = DesktopRefreshCoordinator(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())), snapshotStore: nil)
		let drain = DesktopAppDrain(clock: DrainClock().refreshClock, runner: runner, coordinator: coordinator,
			seal: { order.append("sealed") },
			settle: {
				order.append("reaping")
				for await _ in gate {}
				order.append("reaped")
			},
			finished: { order.append("finished") })
		drain.begin()
		XCTAssertEqual(order, ["sealed"], "sealing waits for nothing")
		await wait("the App's children are being reaped") { order == ["sealed", "reaping"] }
		await settle()
		XCTAssertFalse(try site.lockIsFree())
		open.finish()
		await wait("the drain is over") { drain.isFinished }
		XCTAssertEqual(order, ["sealed", "reaping", "reaped", "finished"])
		XCTAssertTrue(try site.lockIsFree())
	}

	/// A stopped listener is no longer the supervisor's current process, but it
	/// is still this App's child until it has closed its store.
	func testAStoppedListenerIsWaitedFor() async throws {
		let site = try makeSite()
		let ready = site.home.appendingPathComponent("listening"), release = site.home.appendingPathComponent("release")
		let script = """
			trap '' TERM
			: > "$1"
			n=0
			while [ ! -e "$2" ] && [ "$n" -lt 400 ]; do n=$((n + 1)); /bin/sleep 0.05; done
			"""
		let supervisor = TelemetryListenerSupervisor(command: {
			(executableURL: URL(fileURLWithPath: "/bin/sh"), arguments: ["-c", script, "listener", ready.path, release.path], environment: [:])
		})
		let controller = makeTelemetrySettingsController(supervisor: supervisor)
		supervisor.start()
		await wait("the listener runs") { FileManager.default.fileExists(atPath: ready.path) }
		controller.stop()
		XCTAssertFalse(supervisor.isRunning)
		var reaped = false
		let exit = Task { await controller.waitForListenerExit(); reaped = true }
		await settle()
		XCTAssertFalse(reaped, "the listener is still closing its store")
		XCTAssertTrue(FileManager.default.createFile(atPath: release.path, contents: nil))
		await exit.value
		XCTAssertTrue(reaped)
	}

	func testAWidgetWriteThatBeganIsCompletedAndNoOtherStarts() async throws {
		let store = AppGroupSnapshotStore(directoryURL: try makeSite().home.appendingPathComponent("app-group", isDirectory: true))
		let (gate, open) = AsyncStream<Void>.makeStream()
		let (entered, enter) = AsyncStream<Void>.makeStream()
		let publisher = WidgetSnapshotPublisher(store: store, beforeCommit: {
			enter.finish()
			for await _ in gate {}
		})
		let first = WireFixture.envelope()
		let snapshot = AppGroupDesktopSnapshotV1(envelope: first, sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable))
		let writing = Task { await publisher.publish(snapshot, generation: 1) }
		for await _ in entered {}
		var finished = false
		let drained = Task { await publisher.finishWriting(); finished = true }
		await settle()
		XCTAssertFalse(finished, "the write had not reached the App Group yet")
		let late = await publisher.publish(snapshot, generation: 2)
		XCTAssertEqual(late, .superseded)
		open.finish()
		await drained.value
		let verified = await publisher.lastVerifiedGeneration
		XCTAssertEqual(verified, 1)
		guard case .published = await writing.value else { return XCTFail("the write that had begun was dropped") }
		let after = await publisher.publish(snapshot, generation: 3)
		XCTAssertEqual(after, .superseded)
	}

	/// The App begins to leave while a second publication waits behind the first
	/// for its turn. It has no permission to write yet and gets none.
	func testAPublicationStillQueuedWhenTheAppLeavesIsNotWritten() async throws {
		let store = AppGroupSnapshotStore(directoryURL: try makeSite().home.appendingPathComponent("app-group", isDirectory: true))
		let turn = HeldTurn()
		// The first write holds the publisher without suspending, the way
		// storage does, so the second one cannot enter it.
		let publisher = WidgetSnapshotPublisher(store: store, now: { turn.hold(); return Date() })
		let snapshot = AppGroupDesktopSnapshotV1(envelope: WireFixture.envelope(),
			sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable))
		let first = Task { await publisher.publish(snapshot, generation: 1) }
		await wait("the first write has begun") { turn.isHeld }
		let second = Task { await publisher.publish(snapshot, generation: 2) }
		await settle()
		publisher.stopWriting()
		turn.release()
		guard case .published = await first.value else { return XCTFail("the write that had begun was dropped") }
		let queued = await second.value
		XCTAssertEqual(queued, .superseded, "a queued publication was written after the App began to leave")
		await publisher.finishWriting()
		let verified = await publisher.lastVerifiedGeneration
		XCTAssertEqual(verified, 1)
	}

	/// Publishing ends with the first step of leaving, not when the drain gets
	/// to the publisher.
	func testStoppingTheAppsWorkClosesThePublisherAtOnce() async throws {
		let directory = try makeSite().home.appendingPathComponent("app-group", isDirectory: true)
		let coordinator = DesktopRefreshCoordinator(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())),
			snapshotStore: AppGroupSnapshotStore(directoryURL: directory))
		let publisher = try storedPublisher(of: coordinator)
		coordinator.stopAppWork()
		let late = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: WireFixture.envelope(),
			sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)), generation: 99)
		XCTAssertEqual(late, .superseded)
	}

	func testAFinishedCoordinatorPublishesNothingMore() async throws {
		let directory = try makeSite().home.appendingPathComponent("app-group", isDirectory: true)
		let host = StubDesktopHost(behavior: .suspendedEnvelope(WireFixture.envelope()))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: AppGroupSnapshotStore(directoryURL: directory))
		let round = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		await wait("the round is running") { host.refreshCount == 1 }
		coordinator.stopAppWork()
		var finished = false
		let drained = Task { await coordinator.finishAppWork(); finished = true }
		await settle()
		XCTAssertFalse(finished, "the round has not unwound yet")
		host.resume()
		await drained.value
		await round.value
		XCTAssertNil(coordinator.latestSnapshot, "a round the App had given up was installed")
		XCTAssertEqual(coordinator.widgetPublication, .neverPublished)

		// The publisher itself is closed too, whoever still holds it.
		let publisher = try storedPublisher(of: coordinator)
		let late = await publisher.publish(AppGroupDesktopSnapshotV1(envelope: WireFixture.envelope(),
			sessionScopeSummary: .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)), generation: 99)
		XCTAssertEqual(late, .superseded)
	}

	/// The menu's quit and `NSRunningApplication.terminate()` both reach
	/// `applicationShouldTerminate`. AppKit is answered once, after the drain.
	func testRepeatedRequestsToQuitShareOneDrainAndOneAnswer() async throws {
		let delegate = AgentDeckApplicationDelegate()
		var answers = 0, requests = 0
		delegate.replyToTerminate = { answers += 1 }
		delegate.terminate = { requests += 1 }
		XCTAssertEqual(delegate.applicationShouldTerminate(NSApp), .terminateLater)
		XCTAssertTrue(delegate.drain.hasBegun)
		XCTAssertEqual(delegate.applicationShouldTerminate(NSApp), .terminateLater)
		delegate.drain.begin()
		XCTAssertEqual(answers, 0, "AppKit was answered before the drain was over")
		await wait("AppKit was answered") { answers > 0 }
		await settle()
		XCTAssertTrue(delegate.drain.isFinished)
		XCTAssertEqual(answers, 1)
		XCTAssertEqual(requests, 0)
		XCTAssertEqual(delegate.applicationShouldTerminate(NSApp), .terminateNow)
		delegate.applicationWillTerminate(Notification(name: NSApplication.willTerminateNotification))
		await settle()
		XCTAssertEqual(answers, 1)
	}

	/// A signal has no AppKit request to answer: the drain ends by making one,
	/// and that one passes at once.
	func testASignalDrainsFirstAndThenQuits() async throws {
		let delegate = AgentDeckApplicationDelegate()
		var answers = 0
		var passes: [NSApplication.TerminateReply] = []
		delegate.replyToTerminate = { answers += 1 }
		delegate.terminate = { [unowned delegate] in passes.append(delegate.applicationShouldTerminate(NSApp)) }
		// The relay's own signal is SIGTERM; another one leaves the test host alone.
		let relay = ExitSignalRelay(signal: SIGUSR2) { delegate.drain.begin() }
		XCTAssertEqual(kill(getpid(), SIGUSR2), 0)
		await wait("the drain is over") { !passes.isEmpty }
		XCTAssertEqual(passes, [.terminateNow])
		XCTAssertEqual(answers, 0)
		withExtendedLifetime(relay) {}
	}

	/// The running App catches SIGTERM. It must not ignore it: a helper started
	/// by the App would inherit that and could no longer be asked to end.
	func testTheRunningAppCatchesSIGTERM() throws {
		XCTAssertTrue(NSApp.delegate is AgentDeckApplicationDelegate)
		var action = sigaction()
		XCTAssertEqual(sigaction(SIGTERM, nil, &action), 0)
		let handler = unsafeBitCast(action.__sigaction_u.__sa_handler, to: Int.self)
		XCTAssertNotEqual(handler, 0, "SIGTERM still ends the App at once")
		XCTAssertNotEqual(handler, 1, "SIGTERM is ignored")
	}

	// MARK: Support

	private func makeDrain(_ clock: DrainClock, _ runner: EmbeddedHelperRunner, _ coordinator: DesktopRefreshCoordinator? = nil,
		finished: @escaping @MainActor () -> Void = {}) -> DesktopAppDrain {
		DesktopAppDrain(clock: clock.refreshClock, runner: runner,
			coordinator: coordinator ?? DesktopRefreshCoordinator(
				host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())), snapshotStore: nil),
			seal: {}, settle: {}, finished: finished)
	}

	private func storedPublisher(of coordinator: DesktopRefreshCoordinator) throws -> WidgetSnapshotPublisher {
		let field = try XCTUnwrap(Mirror(reflecting: coordinator).children.first { $0.label == "snapshotPublisher" })
		return try XCTUnwrap(field.value as? WidgetSnapshotPublisher)
	}

	private func makeSite() throws -> DrainSite {
		let home = try XCTUnwrap(try debugTestHome(environment: ProcessInfo.processInfo.environment))
		let site = try DrainSite(parent: home.deletingLastPathComponent())
		addTeardownBlock { try? FileManager.default.removeItem(at: site.directory) }
		return site
	}

	private func wait(_ what: String, file: StaticString = #filePath, line: UInt = #line, until condition: () -> Bool) async {
		let deadline = ContinuousClock.now + .seconds(15)
		while !condition() {
			guard ContinuousClock.now < deadline else { return XCTFail("timed out before: \(what)", file: file, line: line) }
			try? await Task.sleep(for: .milliseconds(5))
		}
	}

	/// Room for something that must not happen to happen.
	private func settle() async {
		for _ in 0 ..< 20 { await Task.yield() }
		try? await Task.sleep(for: .milliseconds(100))
	}

	private func assertCancelled<Value>(_ result: Result<Value, any Error>, file: StaticString = #filePath, line: UInt = #line) {
		guard case let .failure(error) = result else { return XCTFail("a withdrawn call succeeded", file: file, line: line) }
		XCTAssertEqual(error as? HelperExecutionError, .cancelled, file: file, line: line)
	}
}

/// A private account home with its own ownership lock, and an App bundle whose
/// helper file exists but is never run.
struct DrainSite {
	let directory: URL
	let home: URL
	let bundle: URL
	let ownership: NativeOwnershipSession

	init(parent: URL) throws {
		let physical = URL(fileURLWithPath: try NativeOwnershipSession.physicalPath(parent), isDirectory: true)
		directory = physical.appendingPathComponent("drain-\(UUID().uuidString.prefix(8))", isDirectory: true)
		home = directory.appendingPathComponent("home", isDirectory: true)
		bundle = directory.appendingPathComponent("DrainFixture.app", isDirectory: true)
		try Self.makeFolder(home.appendingPathComponent(".agentdeck-dev"))
		try Self.makeHelper(in: bundle)
		let account = home
		ownership = NativeOwnershipSession(accountHome: { account })
	}

	private static func makeFolder(_ path: URL) throws {
		try FileManager.default.createDirectory(at: path, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
	}

	static func makeHelper(in bundle: URL) throws {
		let helpers = bundle.appendingPathComponent("Contents/Helpers", isDirectory: true)
		try makeFolder(helpers)
		let fd = Darwin.open(helpers.appendingPathComponent("agentdeck").path, O_CREAT | O_EXCL | O_WRONLY | O_CLOEXEC, 0o700)
		guard fd >= 0, Darwin.close(fd) == 0 else { throw HelperExecutionError.launchFailed }
	}

	@MainActor func runner(_ helper: DrainHelper, resident: ResidentHelperSession? = nil) -> EmbeddedHelperRunner {
		runner(helper, resident: resident, ownership: ownership)
	}

	/// The runner of an App that was started after the first one had ended.
	@MainActor func nextRunner(_ helper: DrainHelper, resident: ResidentHelperSession) -> EmbeddedHelperRunner {
		let account = home
		return runner(helper, resident: resident, ownership: NativeOwnershipSession(accountHome: { account }))
	}

	@MainActor private func runner(_ helper: DrainHelper, resident: ResidentHelperSession?, ownership: NativeOwnershipSession) -> EmbeddedHelperRunner {
		EmbeddedHelperRunner(appBundleURL: bundle, process: helper, environment: ["HOME": home.path], ownershipSession: ownership,
			pairedUsageHelper: resident != nil,
			residentReadEnvironment: resident == nil ? [:] : ["AGENTDECK_RESIDENT_READS": "1", "AGENTDECK_TEST_HOME": home.path],
			residentSession: resident)
	}

	/// An isolated App holds no lock. Take it on the runner's own session, so
	/// that the order of the child's end and the release can be seen.
	func takeLock() async throws {
		let root = home.appendingPathComponent(".agentdeck").path
		_ = try await ownership.resolve(query: { NativeStateLocation(installed: true, stateRoot: root) })
	}

	/// What an installer sees that asks for the lock on its own.
	func lockIsFree() throws -> Bool {
		let folder = home.appendingPathComponent("Library/Application Support/AgentDeck", isDirectory: true)
		try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
		let fd = Darwin.open(folder.appendingPathComponent("ownership.lock").path, O_CREAT | O_RDWR | O_CLOEXEC, 0o600)
		guard fd >= 0 else { throw HelperExecutionError.launchFailed }
		defer { Darwin.close(fd) }
		return flock(fd, LOCK_EX | LOCK_NB) == 0
	}
}

/// One continuous timeline for the budget and for the child's own limits.
private final class DrainClock: @unchecked Sendable {
	private typealias Wake = CheckedContinuation<Void, any Error>
	private let epoch = ContinuousClock.now
	private let lock = NSLock()
	private var elapsed = Duration.zero
	private var sleepers: [UUID: (deadline: ContinuousClock.Instant, wake: Wake)] = [:]
	private var scheduled: [UUID: (deadline: ContinuousClock.Instant, fire: DesktopRefreshClock.Fire)] = [:]

	func now() -> ContinuousClock.Instant { lock.withLock { epoch.advanced(by: elapsed) } }
	var sleeping: [Duration] { lock.withLock { sleepers.values.map { epoch.duration(to: $0.deadline) } } }
	var timers: [Duration] { lock.withLock { scheduled.values.map { epoch.duration(to: $0.deadline) } } }

	func sleep(until deadline: ContinuousClock.Instant) async throws {
		let id = UUID()
		try await withTaskCancellationHandler {
			try await withCheckedThrowingContinuation { (wake: Wake) in
				lock.withLock {
					if Task.isCancelled {
						wake.resume(throwing: CancellationError())
					} else if deadline <= epoch.advanced(by: elapsed) {
						wake.resume()
					} else {
						sleepers[id] = (deadline: deadline, wake: wake)
					}
				}
			}
		} onCancel: {
			let sleeper = lock.withLock { sleepers.removeValue(forKey: id) }
			sleeper?.wake.resume(throwing: CancellationError())
		}
	}

	@MainActor var refreshClock: DesktopRefreshClock {
		DesktopRefreshClock(now: { self.now() }, schedule: { deadline, fire in
			let id = UUID()
			self.lock.withLock { self.scheduled[id] = (deadline: deadline, fire: fire) }
			return { self.lock.withLock { self.scheduled[id] = nil } }
		})
	}

	/// With `timersFire` off the Mac is asleep: time passes and nothing runs.
	@MainActor func advance(to seconds: Double, timersFire: Bool = true) {
		lock.lock()
		elapsed = .seconds(seconds)
		let now = epoch.advanced(by: elapsed)
		let dueSleepers = timersFire ? sleepers.filter { $0.value.deadline <= now } : [:]
		let dueTimers = timersFire ? scheduled.filter { $0.value.deadline <= now } : [:]
		for id in dueSleepers.keys { sleepers[id] = nil }
		for id in dueTimers.keys { scheduled[id] = nil }
		lock.unlock()
		for sleeper in dueSleepers.values { sleeper.wake.resume() }
		for timer in dueTimers.values { _ = timer.fire() }
	}
}

/// The embedded helper's finite commands. A held command behaves like the real
/// process: cancellation asks it to end, and the call returns once it has.
final class DrainHelper: EmbeddedHelperProcess, @unchecked Sendable {
	private static let commands = ["state-location", "version", "quota-statusline", "quota-alerts", "quota-refresh", "quota-snapshot",
		"session-scope", "provider", "snapshot"]
	/// Names the notice the way `internal/quota` does.
	static let alertID = "qa2.eyJjIjoiY29kZXgiLCJ3IjoiY29kZXh8MzAwIiwiayI6InRocmVzaG9sZCIsInQiOjgwLCJpIjoxNzk4NzkwNDAwLCJnIjowfQ"
	/// As `cmd/agentdeck` prints them. `quota-refresh` has one due alert put in.
	private static let answers = [
		"version": #"{"schema_version":1,"command":"version","generated_at":"2027-01-01T02:38:08.246269Z","data":{"version":"dev","commit":"unknown","branch":"unknown","build_time":"unknown","go_version":"go1.27.5"},"warnings":[],"partial":false}"#,
		"quota-statusline": #"{"schema_version":1,"command":"desktop.quota-statusline.disable","generated_at":"2027-01-01T02:38:08.176146Z","data":{"consent":false,"result":{"client":"claude","path":"/private/tmp/home/.claude/settings.json","outcome":"absent","configuration_state":"absent","trust_state":"not_applicable"}},"warnings":[],"partial":false}"#,
		"quota-refresh": #"{"schema_version":1,"command":"desktop.quota-refresh","generated_at":"2027-01-01T02:38:08.47963Z","data":{"gate_reasons":{"antigravity":"probe_disabled","claude":"probe_disabled","codex":null},"alerts":[{"generation":0,"id":"\#(alertID)","kind":"threshold","client":"codex","label":"5h","window_minutes":300,"used_percent":81.5,"threshold":80}]},"warnings":[],"partial":false}"#,
		"quota-alerts": #"{"schema_version":1,"command":"desktop.quota-alerts.ack","generated_at":"2027-01-01T02:38:15.758866Z","data":{"acknowledged":1},"warnings":[],"partial":false}"#,
	]

	private let stateRoot: URL
	private let installed: Bool
	private let lock = NSLock()
	private var held: Set<String>
	private var gates: [String: [CheckedContinuation<Void, Never>]] = [:]
	private var calls: [(command: String, arguments: [String])] = []
	private var withdrawn: Set<String> = []

	init(stateRoot: URL, installed: Bool, holding held: Set<String> = []) {
		self.stateRoot = stateRoot
		self.installed = installed
		self.held = held
	}

	/// Location queries are left out: every command starts with some.
	var startedCount: Int { lock.withLock { calls.filter { $0.command != "state-location" }.count } }
	var cancelled: [String] { lock.withLock { withdrawn.sorted() } }
	func started(_ command: String) -> Int { lock.withLock { calls.filter { $0.command == command }.count } }
	func arguments(_ command: String) -> [String]? { lock.withLock { calls.last { $0.command == command }?.arguments } }
	func waiting(_ command: String) -> Bool { lock.withLock { gates[command] != nil } }
	func hold(_ command: String) { lock.withLock { _ = held.insert(command) } }

	func release(_ command: String) {
		let waiting: [CheckedContinuation<Void, Never>] = lock.withLock {
			held.remove(command)
			return gates.removeValue(forKey: command) ?? []
		}
		for gate in waiting { gate.resume() }
	}

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		guard let command = Self.commands.first(where: { arguments.contains($0) }) else { throw HelperExecutionError.launchFailed }
		lock.withLock { calls.append((command: command, arguments: arguments)) }
		await withTaskCancellationHandler {
			await withCheckedContinuation { (gate: CheckedContinuation<Void, Never>) in
				let waits = lock.withLock {
					if held.contains(command) { gates[command, default: []].append(gate) }
					return held.contains(command)
				}
				if !waits { gate.resume() }
			}
		} onCancel: {
			lock.withLock { _ = withdrawn.insert(command) }
		}
		if Task.isCancelled { throw HelperExecutionError.cancelled }
		if command == "state-location" {
			return HelperProcessOutput(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
				"schema_version": 1, "command": "desktop.state-location", "partial": false,
				"data": ["installed": installed, "state_root": stateRoot.path] as [String: Any], "warnings": [String](),
			] as [String: Any]))
		}
		guard let answer = Self.answers[command] else { return HelperProcessOutput(exitStatus: 1, stdout: Data()) }
		return HelperProcessOutput(exitStatus: 0, stdout: Data(answer.utf8))
	}
}

/// Blocks the first caller, and with it the actor it runs on.
private final class HeldTurn: @unchecked Sendable {
	private let lock = NSLock()
	private let gate = DispatchSemaphore(value: 0)
	private var entered = false
	var isHeld: Bool { lock.withLock { entered } }

	func hold() {
		let first = lock.withLock {
			defer { entered = true }
			return !entered
		}
		// Bounded, so that a failing test ends.
		if first { _ = gate.wait(timeout: .now() + 10) }
	}

	func release() { gate.signal() }
}

/// The system's notification callback, held open. Like the real one it does
/// not end because the action that asked for it was cancelled.
private final class HeldDeliverer: QuotaAlertDelivering, @unchecked Sendable {
	private let lock = NSLock()
	private var released = false
	private var gate: CheckedContinuation<Void, Never>?
	private var ids: [String] = []
	var offered: [String] { lock.withLock { ids } }

	func deliver(_ alerts: [DesktopQuotaAlertV1]) async -> [String] {
		await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
			let open = lock.withLock {
				ids += alerts.map(\.id)
				if !released { gate = continuation }
				return released
			}
			if open { continuation.resume() }
		}
		return alerts.map(\.id)
	}

	func release() {
		let waiting: CheckedContinuation<Void, Never>? = lock.withLock {
			released = true
			defer { gate = nil }
			return gate
		}
		waiting?.resume()
	}
}

/// A read-only child that completes the handshake, unless told not to, and then
/// never answers a read. Unless it obeys `stop`, only SIGKILL ends it.
final class StubbornReader: ResidentHelperTransport, @unchecked Sendable {
	private let obeysStop: Bool
	private let acknowledges: Bool
	private let lock = NSLock()
	private let diagnostics = AsyncStream<Void>.makeStream()
	private let exit = AsyncStream<Void>.makeStream()
	private var buffer = Data()
	private var waiter: (count: Int, continuation: CheckedContinuation<Data, Never>)?
	private var closed = false
	private var received: [String: Int] = [:]
	private var sent: [Int32] = []
	private var didReap = false

	var greetings: Int { lock.withLock { received["hello"] ?? 0 } }
	var requests: Int { lock.withLock { received["request"] ?? 0 } }
	var stops: Int { lock.withLock { received["stop"] ?? 0 } }
	var signals: [Int32] { lock.withLock { sent } }
	var reaped: Bool { lock.withLock { didReap } }

	init(obeysStop: Bool = false, acknowledges: Bool = true) {
		self.obeysStop = obeysStop
		self.acknowledges = acknowledges
	}

	func write(_ bytes: Data, completion: @escaping @Sendable (Bool) -> Void) {
		guard var frame = (try? JSONSerialization.jsonObject(with: Data(bytes.dropFirst(4)))) as? [String: Any],
			let type = frame["type"] as? String
		else {
			XCTFail("the App sent a frame that is no JSON object")
			return completion(false)
		}
		if type == "hello", acknowledges {
			frame["type"] = "ack"
			reply(frame)
		}
		lock.withLock { received[type, default: 0] += 1 }
		if type == "stop", obeysStop { end() }
		completion(true)
	}

	private func reply(_ frame: [String: Any]) {
		guard let body = try? JSONSerialization.data(withJSONObject: frame) else { return XCTFail("could not encode the ack") }
		var length = UInt32(body.count).bigEndian
		let message = withUnsafeBytes(of: &length) { Data($0) } + body
		deliver { buffer.append(message) }
	}

	private func deliver(_ change: () -> Void) {
		lock.lock()
		change()
		guard let waiting = waiter, closed || buffer.count >= waiting.count else { return lock.unlock() }
		waiter = nil
		let data = take(waiting.count)
		lock.unlock()
		waiting.continuation.resume(returning: data)
	}

	private func take(_ count: Int) -> Data {
		let data = Data(buffer.prefix(count))
		buffer = Data(buffer.dropFirst(count))
		return data
	}

	func read(_ count: Int) async throws -> Data {
		await withCheckedContinuation { (continuation: CheckedContinuation<Data, Never>) in
			let data: Data? = lock.withLock {
				guard closed || buffer.count >= count else {
					waiter = (count: count, continuation: continuation)
					return nil
				}
				return take(count)
			}
			if let data { continuation.resume(returning: data) }
		}
	}

	func drainDiagnostics() async throws { for await _ in diagnostics.stream {} }
	func finishInput() {}

	func closePipes() {
		deliver { closed = true }
		diagnostics.continuation.finish()
	}

	func signal(_ signal: Int32) {
		lock.withLock { sent.append(signal) }
		if signal == SIGKILL { end() }
	}

	private func end() {
		closePipes()
		exit.continuation.finish()
	}

	func waitForExit() async {
		for await _ in exit.stream {}
		lock.withLock { didReap = true }
	}
}
