import CoreServices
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

	func testQuotaLocalOnlyAndManualKeepTheirOwnAuthorityInBothDirections() async {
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
			await waitForQuotaModes(quota, count: 2)
			XCTAssertEqual(quota.modes, localFirst ? [.local, .manual] : [.manual, .local])
			quota.releaseFirst()
			await first.value
			await second.value
			XCTAssertEqual(quota.modes, localFirst ? [.local, .manual] : [.manual, .local])
		}
	}

	func testPeriodicQuotaAndManualDoNotMergeWhileLocalRefreshIsRunning() async {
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
		await waitForQuotaModes(quota, count: 3)
		XCTAssertEqual(quota.modes, [.local, .periodic, .manual])
		quota.releaseFirst()
		await local.value
		await periodic.value
		await manual.value
		XCTAssertEqual(quota.modes, [.local, .periodic, .manual])
	}

	func testQueuedOrdinaryQuotaBurstCannotAcquireExplicitPermission() async {
		let first = expectation(description: "local-only operation owns transport")
		let quota = ModeRecordingQuotaRefresher(firstRequest: first)
		let coordinator = DesktopRefreshCoordinator(host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil)
		let local = Task { await coordinator.requestLocalQuotaRefresh() }
		await waitForQuotaRequest(first)
		var requests: [Task<Void, Never>] = []
		for manual in [false, true, false, true] {
			let joined = expectation(description: "ordinary request queued")
			requests.append(Task {
				joined.fulfill()
				await coordinator.requestQuotaRefresh(manual: manual)
			})
			await waitForQuotaRequest(joined)
		}
		quota.releaseFirst()
		await local.value
		for request in requests { await request.value }
		XCTAssertEqual(quota.modes.filter { $0 == .manual }, [.manual, .manual])
		XCTAssertTrue(quota.modes.contains(.periodic))
		XCTAssertFalse(quota.modes.contains(.explicit))
	}

	func testButtonReachesAdmissionWhileOrdinaryQuotaIsRunning() async {
		let first = expectation(description: "periodic transport entered")
		let quota = ModeRecordingQuotaRefresher(firstRequest: first)
		let coordinator = DesktopRefreshCoordinator(host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil)
		let periodic = Task { await coordinator.requestQuotaRefresh(manual: false) }
		await waitForQuotaRequest(first)
		let button = Task { await coordinator.requestExplicitManualRefresh() }
		let keyboard = Task { await coordinator.requestQuotaRefresh(manual: true) }
		let local = Task { await coordinator.requestLocalQuotaRefresh() }
		await waitForQuotaModes(quota, count: 4)
		XCTAssertEqual(quota.modes.filter { $0 == .explicit }, [.explicit])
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

	func testQuotaEntryActionsKeepTheirIntentWhileFirstActionIsInFlight() async {
		let forward: [QuotaScheduleEntry] = [.periodic, .keyboard, .provider, .button, .local]
		for entries in [forward, Array(forward.reversed())] {
			let entered = expectation(description: "first quota action entered transport")
			let quota = ModeRecordingQuotaRefresher(firstRequest: entered)
			let coordinator = DesktopRefreshCoordinator(
				host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil
			)
			defer {
				quota.releaseFirst()
				coordinator.stopAppWork()
			}
			var requests: [Task<Void, Never>] = []
			for (index, entry) in entries.enumerated() {
				requests.append(Task { await entry.request(on: coordinator) })
				if index == 0 { await waitForQuotaRequest(entered) }
				await waitForQuotaModes(quota, count: index + 1)
			}
			let expected = entries.map(\.source)
			let inFlight = quota.intents.map(\.actionID)
			XCTAssertEqual(quota.intents.map(\.source), expected)
			XCTAssertEqual(Set(inFlight).count, entries.count)
			XCTAssertTrue(quota.isFirstSuspended)
			quota.releaseFirst()
			for request in requests { await request.value }
			XCTAssertEqual(quota.intents.map(\.source), expected)
			XCTAssertEqual(quota.intents.map(\.actionID), inFlight, "completion must not replay or replace an action")
		}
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

	func testAntigravityACPRoutingMatchesGoPathShapes() {
		let home = "/private/tmp/fixture-home"
		let container = home + "/.t3/userdata/providers/antigravity"
		let inst = container + "/fixture-inst_01.a"
		let root = inst + "/antigravity-acp"

		for dirPath in [
			container,
			inst,
			root,
			root + "/brain",
			root + "/brain/session-1",
			root + "/brain/session-1/.system_generated",
			root + "/brain/session-1/.system_generated/logs",
			container + "/" + String(repeating: "a", count: 128),
		] {
			XCTAssertEqual(
				DesktopSourceChangeMonitor.antigravityACPChange(dirPath, home: home),
				.directory,
				"expected .directory for \(dirPath)"
			)
		}

		for filePath in [
			root + "/conversation_summaries.db",
			root + "/conversation_summaries.db-wal",
			root + "/conversation_summaries.db-shm",
			root + "/brain/session-1/.system_generated/logs/transcript.jsonl",
			root + "/brain/session-1/.system_generated/logs/transcript_full.jsonl",
		] {
			XCTAssertEqual(
				DesktopSourceChangeMonitor.antigravityACPChange(filePath, home: home),
				.source,
				"expected .source for \(filePath)"
			)
		}

		let tooLong = String(repeating: "a", count: 129)
		for rejected in [
			home + "/.t3",
			home + "/.t3/userdata",
			home + "/.t3/userdata/providers",
			root + "/settings.json",
			root + "/cache",
			root + "/cache/onboarding.json",
			root + "/conversations/session-1.db",
			root + "/log/agent.log",
			root + "/trace.jsonl",
			root + "/conversation_summaries.db-journal",
			root + "/brain/session-1/transcript.jsonl",
			root + "/brain/a\\b/.system_generated/logs/transcript.jsonl",
			inst + "/t3-runtime-modes.json",
			inst + "/other-root/conversation_summaries.db",
			container + "/.hidden/antigravity-acp/conversation_summaries.db",
			container + "/.agentdeck-acp/antigravity-acp",
			container + "/bad name/antigravity-acp/conversation_summaries.db",
			container + "/fixture@inst/antigravity-acp/conversation_summaries.db",
			container + "/fixture[inst/antigravity-acp/conversation_summaries.db",
			container + "/fixture:inst/antigravity-acp/conversation_summaries.db",
			container + "/fixture`inst/antigravity-acp/conversation_summaries.db",
			container + "/fixture{inst/antigravity-acp/conversation_summaries.db",
			container + "/fixture,inst/antigravity-acp/conversation_summaries.db",
			container + "/fixtureéinst/antigravity-acp/conversation_summaries.db",
			container + "/fixture/inst/antigravity-acp/conversation_summaries.db",
			container + "/" + tooLong + "/antigravity-acp/conversation_summaries.db",
			home + "-other/.t3/userdata/providers/antigravity/fixture-inst/antigravity-acp/conversation_summaries.db",
		] {
			XCTAssertNil(
				DesktopSourceChangeMonitor.antigravityACPChange(rejected, home: home),
				"expected nil for \(rejected)"
			)
		}

		// Direct instance-name boundary checks paired with Go platform.AntigravityACPInstanceName
		// (including 0x2F '/' directly as a name, which cannot appear inside a single path component).
		XCTAssertTrue(DesktopSourceChangeMonitor.isAntigravityACPInstanceName(Substring(String(repeating: "a", count: 128))))
		for badName in [
			"",
			".hidden",
			"bad name",
			"fixture@inst",
			"fixture[inst",
			"fixture:inst",
			"fixture`inst",
			"fixture{inst",
			"fixture,inst",
			"fixture/inst",
			"/",
			"fixtureéinst",
			tooLong,
		] {
			XCTAssertFalse(
				DesktopSourceChangeMonitor.isAntigravityACPInstanceName(Substring(badName)),
				"expected false for instance name \(badName)"
			)
		}
	}

	func testAntigravityACPBatchEvaluationPreservesSourceChangeAcrossTrailingIgnoredEvents() {
		let home = "/private/tmp/fixture-home"
		let roots = DesktopSourceChangeMonitor.sourceRoots(home: home)
		let root = home + "/.t3/userdata/providers/antigravity/fixture-inst-01/antigravity-acp"
		let logPath = root + "/brain/s1/.system_generated/logs/transcript.jsonl"
		let settingsPath = root + "/settings.json"
		let nativeQuotaPath = home + "/.gemini/antigravity-cli/settings.json"
		let fileFlag = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsFile)

		// Log write followed by ignored ACP settings.json rewrite must preserve sourceChanged == true.
		let forward = DesktopSourceChangeMonitor.evaluateEvents(
			paths: [logPath, settingsPath],
			flags: [fileFlag, fileFlag],
			roots: roots,
			sourceHome: home,
			configuration: false
		)
		XCTAssertEqual(forward, .init(sourceChanged: true, quotaChanged: false))

		// Reverse order: ignored settings.json followed by log write.
		let reverse = DesktopSourceChangeMonitor.evaluateEvents(
			paths: [settingsPath, logPath],
			flags: [fileFlag, fileFlag],
			roots: roots,
			sourceHome: home,
			configuration: false
		)
		XCTAssertEqual(reverse, .init(sourceChanged: true, quotaChanged: false))

		// Native quota event followed by ACP log write must preserve both flags.
		let mixed = DesktopSourceChangeMonitor.evaluateEvents(
			paths: [nativeQuotaPath, logPath],
			flags: [fileFlag, fileFlag],
			roots: roots,
			sourceHome: home,
			configuration: false
		)
		XCTAssertEqual(mixed, .init(sourceChanged: true, quotaChanged: true))
	}

	func testAntigravityACPEventDecisionIsolatesSourceAndNeverRequestsQuota() {
		let home = "/private/tmp/fixture-home"
		let roots = DesktopSourceChangeMonitor.sourceRoots(home: home)
		let container = home + "/.t3/userdata/providers/antigravity"
		let inst = container + "/fixture-inst-01"
		let root = inst + "/antigravity-acp"
		let fileFlag = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsFile)
		let dirFlag = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsDir)
		let linkFlag = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsSymlink)
		let lostFlag = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs)
		let rootChangedFlag = FSEventStreamEventFlags(kFSEventStreamEventFlagRootChanged)

		func decide(_ path: String, _ flags: FSEventStreamEventFlags) -> DesktopSourceChangeMonitor.EventDecision {
			DesktopSourceChangeMonitor.evaluateEvent(
				path: path,
				flags: flags,
				roots: roots,
				sourceHome: home,
				configuration: false
			)
		}

		// ACP source files request source only.
		for file in [
			root + "/conversation_summaries.db",
			root + "/conversation_summaries.db-wal",
			root + "/conversation_summaries.db-shm",
			root + "/brain/s1/.system_generated/logs/transcript.jsonl",
			root + "/brain/s1/.system_generated/logs/transcript_full.jsonl",
		] {
			XCTAssertEqual(decide(file, fileFlag), .init(sourceChanged: true, quotaChanged: false), file)
			XCTAssertEqual(decide(file, dirFlag), .init(sourceChanged: false, quotaChanged: false), file)
		}

		// ACP directory events and lost events on ACP directory layers request source only.
		for dir in [
			container,
			inst,
			root,
			root + "/brain",
			root + "/brain/s1",
			root + "/brain/s1/.system_generated",
			root + "/brain/s1/.system_generated/logs",
		] {
			XCTAssertEqual(decide(dir, dirFlag), .init(sourceChanged: true, quotaChanged: false), "dir \(dir)")
			XCTAssertEqual(decide(dir, lostFlag), .init(sourceChanged: true, quotaChanged: false), "lost \(dir)")
			XCTAssertEqual(decide(dir, rootChangedFlag), .init(sourceChanged: true, quotaChanged: false), "rootChanged \(dir)")
		}

		// Lost events covering only the ACP container (or its ancestors under ~/.t3) request source only.
		for ancestor in [
			container,
			home + "/.t3/userdata/providers",
			home + "/.t3/userdata",
			home + "/.t3",
		] {
			XCTAssertEqual(decide(ancestor, lostFlag), .init(sourceChanged: true, quotaChanged: false), "lost ancestor \(ancestor)")
			XCTAssertEqual(decide(ancestor, rootChangedFlag), .init(sourceChanged: true, quotaChanged: false), "rootChanged ancestor \(ancestor)")
		}

		// ACP symlink events are ignored.
		for symlinkPath in [
			inst,
			root,
			root + "/brain",
			root + "/conversation_summaries.db",
			root + "/brain/s1/.system_generated/logs/transcript.jsonl",
		] {
			XCTAssertEqual(decide(symlinkPath, linkFlag), .init(sourceChanged: false, quotaChanged: false), "link \(symlinkPath)")
			XCTAssertEqual(decide(symlinkPath, linkFlag | dirFlag), .init(sourceChanged: false, quotaChanged: false), "link+dir \(symlinkPath)")
			XCTAssertEqual(decide(symlinkPath, linkFlag | fileFlag), .init(sourceChanged: false, quotaChanged: false), "link+file \(symlinkPath)")
		}

		// Unlisted ACP paths and lost events on them request neither source nor quota.
		for unlisted in [
			root + "/settings.json",
			root + "/cache",
			root + "/cache/onboarding.json",
			root + "/conversations/s1.db",
			root + "/log",
			root + "/log/agent.log",
			root + "/trace.jsonl",
			inst + "/t3-runtime-modes.json",
			container + "/.hidden/antigravity-acp/conversation_summaries.db",
		] {
			XCTAssertEqual(decide(unlisted, fileFlag), .init(sourceChanged: false, quotaChanged: false), "unlisted file \(unlisted)")
			XCTAssertEqual(decide(unlisted, dirFlag), .init(sourceChanged: false, quotaChanged: false), "unlisted dir \(unlisted)")
			XCTAssertEqual(decide(unlisted, lostFlag), .init(sourceChanged: false, quotaChanged: false), "unlisted lost \(unlisted)")
		}

		// Lost event covering home still requests both source and quota.
		XCTAssertEqual(decide(home, lostFlag), .init(sourceChanged: true, quotaChanged: true))

		// Native .gemini behavior remains unchanged.
		XCTAssertEqual(decide(home + "/.gemini/antigravity-cli", dirFlag), .init(sourceChanged: true, quotaChanged: true))
		XCTAssertEqual(decide(home + "/.gemini/antigravity-cli/settings.json", fileFlag), .init(sourceChanged: false, quotaChanged: true))
		XCTAssertEqual(decide(home + "/.gemini/antigravity-cli/conversation_summaries.db", fileFlag), .init(sourceChanged: true, quotaChanged: false))
	}

	func testAntigravityACPRealFSEventsObserveWritesAndIgnoreSettings() async throws {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent("agentdeck-acp-fs-" + UUID().uuidString)
		let acpRoot = home.appendingPathComponent(".t3/userdata/providers/antigravity/fixture-real-inst/antigravity-acp")
		let logsDir = acpRoot.appendingPathComponent("brain/acp-real-01/.system_generated/logs")
		try FileManager.default.createDirectory(at: logsDir, withIntermediateDirectories: true)
		defer { try? FileManager.default.removeItem(at: home) }

		let primaryLog = logsDir.appendingPathComponent("transcript.jsonl")
		try Data("{\"step\":0}\n".utf8).write(to: primaryLog)

		var requestCount = 0
		var quotaCount = 0
		let monitor = DesktopSourceChangeMonitor(
			home: home,
			quotaRequest: { quotaCount += 1 },
			request: { requestCount += 1 }
		)
		XCTAssertTrue(monitor.start())
		defer { monitor.stop() }

		func waitForQuiet(quietDuration: Duration = .milliseconds(250), timeout: Duration = .seconds(3)) async {
			let deadline = ContinuousClock.now + timeout
			var lastCount = requestCount
			var quietSince = ContinuousClock.now
			while ContinuousClock.now < deadline {
				try? await Task.sleep(for: .milliseconds(20))
				if requestCount != lastCount {
					lastCount = requestCount
					quietSince = ContinuousClock.now
				} else if ContinuousClock.now - quietSince >= quietDuration {
					return
				}
			}
		}

		// Allow FSEvents stream to settle before recording writes.
		await waitForQuiet()
		let baselineRequests = requestCount

		// Append multiple times to the same ACP log.
		let handle = try FileHandle(forWritingTo: primaryLog)
		try handle.seekToEnd()
		for step in 1...5 {
			try handle.write(contentsOf: Data("{\"step\":\(step)}\n".utf8))
			try await Task.sleep(for: .milliseconds(40))
		}
		try handle.close()

		let appendDeadline = ContinuousClock.now + .seconds(3)
		while requestCount == baselineRequests && ContinuousClock.now < appendDeadline {
			try await Task.sleep(for: .milliseconds(20))
		}
		XCTAssertGreaterThan(requestCount, baselineRequests, "log appends must invoke request")

		// Wait for coalesced log events to go quiet, then create a new ACP session directory.
		await waitForQuiet()
		let beforeNewSession = requestCount
		let newSessionLogs = acpRoot.appendingPathComponent("brain/acp-real-02/.system_generated/logs")
		try FileManager.default.createDirectory(at: newSessionLogs, withIntermediateDirectories: true)

		let dirDeadline = ContinuousClock.now + .seconds(3)
		while requestCount == beforeNewSession && ContinuousClock.now < dirDeadline {
			try await Task.sleep(for: .milliseconds(20))
		}
		XCTAssertGreaterThan(requestCount, beforeNewSession, "new session directory must invoke request")

		// Wait for trailing directory events to go quiet before testing settings.json exclusion.
		await waitForQuiet()
		let beforeSettings = requestCount
		let settingsFile = acpRoot.appendingPathComponent("settings.json")
		try Data("{\"auth\":\"ignored\"}\n".utf8).write(to: settingsFile, options: .atomic)
		try await Task.sleep(for: .milliseconds(450))
		XCTAssertEqual(requestCount, beforeSettings, "rewriting ACP settings.json must not invoke request")
		XCTAssertEqual(quotaCount, 0, "ACP events must never invoke quotaRequest")
		print("ACP_REAL_FSEVENT_REQUEST_COUNT=\(requestCount - baselineRequests) total=\(requestCount) quota=\(quotaCount)")
	}

	func testStopAppWorkRejectsNewQuotaIntents() async {
		let firstRequest = expectation(description: "local quota transport entered")
		let quota = ModeRecordingQuotaRefresher(firstRequest: firstRequest)
		let coordinator = DesktopRefreshCoordinator(
			host: UnusedQuotaScheduleHost(), quotaRefresher: quota, snapshotStore: nil
		)
		let local = Task { await coordinator.requestLocalQuotaRefresh() }
		await waitForQuotaRequest(firstRequest)
		XCTAssertEqual(quota.modes, [.local])
		coordinator.stopAppWork()
		await coordinator.requestQuotaRefresh(manual: true)
		quota.releaseFirst()
		await local.value
		XCTAssertEqual(quota.modes, [.local])
	}

	private func waitForQuotaRequest(_ expectation: XCTestExpectation) async {
		let result = await XCTWaiter.fulfillment(of: [expectation], timeout: 3)
		XCTAssertEqual(result, .completed)
	}

	private func waitForQuotaModes(_ quota: ModeRecordingQuotaRefresher, count: Int) async {
		let deadline = ContinuousClock.now + .seconds(3)
		while quota.modes.count < count, ContinuousClock.now < deadline {
			try? await Task.sleep(for: .milliseconds(5))
		}
		XCTAssertEqual(quota.modes.count, count)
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

private enum QuotaScheduleEntry {
	case periodic, keyboard, provider, button, local

	var source: DesktopQuotaRefreshIntent.Source {
		switch self {
		case .periodic: .periodic
		case .keyboard, .provider: .legacyManual
		case .button: .explicitManual
		case .local: .localOnly
		}
	}

	@MainActor
	func request(on coordinator: DesktopRefreshCoordinator) async {
		switch self {
		case .periodic: await coordinator.requestQuotaRefresh(manual: false)
		case .keyboard: await coordinator.requestFullRefresh(trigger: .keyboardRefresh)
		case .provider: await coordinator.requestFullRefresh(trigger: .providerSwitch)
		case .button: await coordinator.requestExplicitManualRefresh()
		case .local: await coordinator.requestLocalQuotaRefresh()
		}
	}
}

@MainActor
private final class ModeRecordingQuotaRefresher: DesktopQuotaRefreshing {
	enum Mode { case local, periodic, manual, explicit }

	private(set) var modes = [Mode]()
	private(set) var intents: [DesktopQuotaRefreshIntent] = []
	var isFirstSuspended: Bool { firstContinuation != nil }
	private let firstRequest: XCTestExpectation
	private var firstContinuation: CheckedContinuation<Void, Never>?

	init(firstRequest: XCTestExpectation) {
		self.firstRequest = firstRequest
	}

	func refreshQuota(intent: DesktopQuotaRefreshIntent) async -> [DesktopQuotaAlertV1] {
		intents.append(intent)
		return switch intent.source {
		case .periodic: await refreshQuota(manual: false)
		case .legacyManual: await refreshQuota(manual: true)
		case .explicitManual: await refreshExplicitQuota()
		case .localOnly: await refreshLocalQuota()
		}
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
