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
		XCTAssertEqual(quota.modes, [.local])
		quota.releaseFirst()
		await local.value
		for request in requests { await request.value }
		XCTAssertEqual(quota.modes, [.local, .manual])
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

	func testOpenCodeSourceEvents() {
		typealias Event = (path: String, flags: FSEventStreamEventFlags)
		typealias Decision = DesktopSourceChangeMonitor.EventDecision
		let home = "/private/tmp/fixture-home"
		let roots = DesktopSourceChangeMonitor.sourceRoots(home: home)
		let directory = home + "/.local/share/opencode"
		let database = directory + "/opencode.db"
		let transcript = home + "/.claude/projects/project/session.jsonl"
		let quotaSettings = home + "/.gemini/antigravity-cli/settings.json"
		let none = Decision(sourceChanged: false, quotaChanged: false)
		let source = Decision(sourceChanged: true, quotaChanged: false)
		let both = Decision(sourceChanged: true, quotaChanged: true)
		let file = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsFile)
		let folder = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsDir)
		let link = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsSymlink)
		let created = FSEventStreamEventFlags(kFSEventStreamEventFlagItemCreated)
		let modified = FSEventStreamEventFlags(kFSEventStreamEventFlagItemModified)
		let removed = FSEventStreamEventFlags(kFSEventStreamEventFlagItemRemoved)
		let renamed = FSEventStreamEventFlags(kFSEventStreamEventFlagItemRenamed)
		let lost = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs)
		let rootChanged = FSEventStreamEventFlags(kFSEventStreamEventFlagRootChanged)

		// Without links the watched folder is the standard one that the helper reads.
		let standard = OpenCodeEventSource(place: directory, folder: directory, database: database)
		XCTAssertEqual(OpenCodeEventSource(home: home), standard)
		func decide(_ events: Event..., from openCode: OpenCodeEventSource) -> Decision {
			DesktopSourceChangeMonitor.decide(
				paths: events.map { $0.path }, flags: events.map { $0.flags },
				roots: roots, sourceHome: home, configuration: false, openCode: openCode
			)
		}

		// The database and its companions ask for a source refresh only, as a
		// Claude transcript does. What happened to the file makes no difference.
		for change in [created, modified, removed, renamed, created | modified | renamed] {
			XCTAssertEqual(decide((transcript, file | change), from: standard), source)
			for suffix in ["", "-wal", "-shm", "-journal"] {
				XCTAssertEqual(decide((database + suffix, file | change), from: standard), source, "\(suffix) \(change)")
			}
			XCTAssertEqual(decide((home + "/.claude/projects", folder | change), from: standard), source)
			XCTAssertEqual(decide((directory, folder | change), from: standard), source, "directory \(change)")
			XCTAssertEqual(decide((directory, link | change), from: standard), source, "linked directory \(change)")
			XCTAssertEqual(decide((directory, file | change), from: standard), none, "a file in place of the directory \(change)")
			XCTAssertEqual(decide((database, folder | change), from: standard), none, "a directory in place of the database \(change)")
		}

		// A lost-events mark asks for quota only where it covers an older client.
		for mark in [lost, rootChanged] {
			for path in [directory, home + "/.local/share", home + "/.local"] {
				XCTAssertEqual(decide((path, mark), from: standard), source, "\(path) \(mark)")
				XCTAssertEqual(decide((path, mark | folder), from: standard), source, "\(path) \(mark)")
			}
			XCTAssertEqual(decide((home + "/.claude/projects", mark), from: standard), both)
			XCTAssertEqual(decide((home, mark), from: standard), both)
		}

		// Neither kind of event hides the other, whatever else the batch holds.
		let change: Event = (database + "-wal", file | modified)
		let quota: Event = (quotaSettings, file | modified)
		let ignored: Event = (directory + "/auth.json", file | modified)
		XCTAssertEqual(decide(quota, from: standard), Decision(sourceChanged: false, quotaChanged: true))
		XCTAssertEqual(decide(change, ignored, from: standard), source)
		XCTAssertEqual(decide(ignored, change, from: standard), source)
		XCTAssertEqual(decide(change, quota, ignored, from: standard), both)
		XCTAssertEqual(decide(quota, ignored, change, from: standard), both)
		XCTAssertEqual(decide((directory, lost), quota, from: standard), both)
		XCTAssertEqual(decide(quota, ignored, from: standard), Decision(sourceChanged: false, quotaChanged: true))

		let elsewhere = [
			// Another home, similar names and other places.
			"-other/.local/share/opencode/opencode.db",
			"/.local/share/opencode-next/opencode.db",
			"/.local/share/opencode.bak/opencode.db",
			"/.local/share/opencode.db",
			"/.local/share/other/opencode/opencode.db",
			"/.local/opencode/opencode.db",
			"/.local/state/opencode/opencode.db",
			"/.config/opencode/opencode.db",
			"/opencode/opencode.db",
		]
		let unrelated = [
			// Nested files of the same name.
			"/storage/opencode.db",
			"/snapshot/opencode.db-wal",
			"/opencode/opencode.db",
			// Backups, other databases, settings and logs.
			"/opencode.db.bak",
			"/opencode.db-wal.tmp",
			"/opencode.dbx",
			"/.opencode.db",
			"/opencode-backup.db",
			"/other.db",
			"/auth.json",
			"/opencode.json",
			"/session.jsonl",
			"/log/session.jsonl",
			"/storage",
		]
		let changes: [FSEventStreamEventFlags] = [file | modified, file | renamed, folder | created, lost, rootChanged]
		for path in elsewhere.map({ home + $0 }) + unrelated.map({ directory + $0 }) {
			for flags in changes {
				XCTAssertEqual(decide((path, flags), from: standard), none, "\(path) \(flags)")
			}
		}

		// Behind links the same rules hold for the folder and the database they
		// lead to, and for the link itself.
		let linked = OpenCodeEventSource(place: directory, folder: "/data/opencode", database: "/volume/store.sqlite")
		for path in ["/data/opencode/opencode.db", "/data/opencode/opencode.db-wal", "/volume/store.sqlite",
			"/volume/store.sqlite-wal", "/volume/store.sqlite-shm", "/volume/store.sqlite-journal"] {
			XCTAssertEqual(decide((path, file | modified), from: linked), source, path)
			XCTAssertEqual(decide((path, file | renamed), from: linked), source, path)
		}
		for path in [directory, "/data/opencode", "/volume"] {
			XCTAssertEqual(decide((path, folder | renamed), from: linked), source, path)
			XCTAssertEqual(decide((path, lost), from: linked), source, path)
		}
		XCTAssertEqual(decide((directory, link | created), from: linked), source)
		XCTAssertEqual(decide(("/data", lost), from: linked), source)
		for path in ["/data/opencode.db", "/data/opencode/store.sqlite", "/volume/opencode.db", "/volume/sub/store.sqlite",
			"/data/opencode/auth.json", "/volume-other/store.sqlite"] {
			XCTAssertEqual(decide((path, file | modified), from: linked), none, path)
		}
	}

	/// The App watches the database that the helper reads. For the helper's side of
	/// these layouts see TestOpenCodeSnapshotFollowsLinksToTheDatabase.
	func testOpenCodeWatchFollowsLinks() throws {
		let fileManager = FileManager.default
		let base = fileManager.temporaryDirectory.appendingPathComponent("agentdeck-opencode-links-" + UUID().uuidString)
		defer { try? fileManager.removeItem(at: base) }
		func makeFolder(_ path: String) throws {
			try fileManager.createDirectory(atPath: path, withIntermediateDirectories: true)
		}
		try makeFolder(base.path)
		let resolved = try XCTUnwrap(realpath(base.path, nil))
		defer { free(resolved) }
		let physicalBase = String(cString: resolved)
		let missing = "/agentdeck-missing-" + UUID().uuidString

		/// Paths are below the layout's own folder, unless they are on the missing disk.
		struct Layout {
			let name: String
			let folders: [String]
			var link: String?
			var target = ""
			/// A link in the folder that the first one leads to.
			var nextLink: String?
			var nextTarget = ""
			var file: String?
			let place: String
			let folder: String
			let database: String
			let watched: [String]
		}
		let share = "/home/.local/share", standard = "/home/.local/share/opencode"
		let database = "/home/.local/share/opencode/opencode.db"
		let missingFolder = missing + "/opencode", missingDatabase = missing + "/opencode/opencode.db"
		let layouts = [
			Layout(name: "standard", folders: [standard], file: database,
				place: standard, folder: standard, database: database, watched: [share]),
			Layout(name: "nothing there yet", folders: ["/home"],
				place: standard, folder: standard, database: database, watched: ["/home"]),
			Layout(name: "parent leads to the home", folders: ["/home/.local", "/home/opencode"], link: share, target: "/home",
				place: "/home/opencode", folder: "/home/opencode", database: "/home/opencode/opencode.db", watched: ["/home"]),
			Layout(name: "folder", folders: [share, "/data/opencode"], link: standard, target: "/data/opencode",
				file: "/data/opencode/opencode.db",
				place: standard, folder: "/data/opencode", database: "/data/opencode/opencode.db", watched: [share, "/data/opencode"]),
			Layout(name: "folder by a relative link", folders: [share, "/data/opencode"], link: standard, target: "../../../data/opencode",
				place: standard, folder: "/data/opencode", database: "/data/opencode/opencode.db", watched: [share, "/data/opencode"]),
			Layout(name: "database under another name", folders: [standard, "/data"], link: database, target: "/data/store.sqlite",
				file: "/data/store.sqlite",
				place: standard, folder: standard, database: "/data/store.sqlite", watched: [share, "/data"]),
			Layout(name: "folder, and the database in it", folders: [share, "/data/opencode", "/disk"], link: standard, target: "/data/opencode",
				nextLink: "/data/opencode/opencode.db", nextTarget: "/disk/store.sqlite", file: "/disk/store.sqlite",
				place: standard, folder: "/data/opencode", database: "/disk/store.sqlite", watched: [share, "/data/opencode", "/disk"]),
			Layout(name: "database not created yet", folders: [standard, "/data"], link: database, target: "/data/store.sqlite",
				place: standard, folder: standard, database: "/data/store.sqlite", watched: [share, "/data"]),
			Layout(name: "folder on a missing disk", folders: [share], link: standard, target: missingFolder,
				place: standard, folder: missingFolder, database: missingDatabase, watched: [share]),
		]
		for (number, layout) in layouts.enumerated() {
			let root = base.path + "/\(number)", physicalRoot = physicalBase + "/\(number)"
			func physical(_ path: String) -> String { path.hasPrefix(missing) ? path : physicalRoot + path }
			for folder in layout.folders { try makeFolder(root + folder) }
			if let link = layout.link {
				let target = layout.target.hasPrefix("..") || layout.target.hasPrefix(missing) ? layout.target : root + layout.target
				try fileManager.createSymbolicLink(atPath: root + link, withDestinationPath: target)
			}
			if let link = layout.nextLink {
				try fileManager.createSymbolicLink(atPath: root + link, withDestinationPath: root + layout.nextTarget)
			}
			if let file = layout.file { try Data().write(to: URL(fileURLWithPath: root + file)) }

			let source = OpenCodeEventSource(home: root + "/home")
			XCTAssertEqual(source, OpenCodeEventSource(place: physical(layout.place), folder: physical(layout.folder),
				database: physical(layout.database)), layout.name)
			XCTAssertEqual(source.watchedFolders, Set(layout.watched.map { physical($0) }), layout.name)
		}

		// Links that lead to each other end somewhere.
		let loop = base.path + "/loop/.local/share"
		try makeFolder(loop)
		try fileManager.createSymbolicLink(atPath: loop + "/opencode", withDestinationPath: "opencode")
		XCTAssertEqual(OpenCodeEventSource(home: base.path + "/loop").place, physicalBase + "/loop/.local/share/opencode")
	}

	/// The other clients answer every callback as they did before OpenCode was
	/// watched, also where OpenCode's folder leads into theirs. They do not answer
	/// what comes from OpenCode's own stream or its log.
	func testOpenCodeLeavesTheOtherClientsUnchanged() {
		typealias Before = SourceEventsBeforeOpenCode
		typealias Event = (path: String, flags: FSEventStreamEventFlags)
		let home = "/private/tmp/fixture-home"
		let roots = DesktopSourceChangeMonitor.sourceRoots(home: home)
		XCTAssertEqual(roots, Before.sourceRoots(home: home))
		let standard = home + "/.local/share/opencode"
		let commandLine = home + "/.gemini/antigravity-cli"
		let instance = home + "/.t3/userdata/providers/antigravity/fixture-01/antigravity-acp"
		let file = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsFile)
		let folder = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsDir)
		let link = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsSymlink)
		let renamed = FSEventStreamEventFlags(kFSEventStreamEventFlagItemRenamed)
		let lost = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs)
		let rootChanged = FSEventStreamEventFlags(kFSEventStreamEventFlagRootChanged)
		let kinds: [FSEventStreamEventFlags] = [file, file | renamed, folder, link, lost, lost | folder, rootChanged, 0]

		func now(_ events: [Event], _ openCode: OpenCodeEventSource, openCodeOnly: Bool = false) -> Before.EventDecision {
			let decision = DesktopSourceChangeMonitor.decide(
				paths: events.map { $0.path }, flags: events.map { $0.flags },
				roots: roots, sourceHome: home, configuration: false, openCode: openCode, openCodeOnly: openCodeOnly
			)
			return Before.EventDecision(sourceChanged: decision.sourceChanged, quotaChanged: decision.quotaChanged)
		}
		func before(_ events: [Event]) -> Before.EventDecision {
			Before.evaluateEvents(paths: events.map { $0.path }, flags: events.map { $0.flags },
				roots: roots, sourceHome: home, configuration: false)
		}

		let others = [
			"", "/.claude", "/.claude/projects", "/.claude/projects/project", "/.claude/projects/project/session.jsonl",
			"/.claude/settings.json", "/.codex", "/.codex/sessions", "/.codex/sessions/2026/rollout.jsonl",
			"/.codex/sessions/2026/rollout.jsonl.zst", "/.codex/archived_sessions/rollout.jsonl", "/.gemini",
			"/.gemini/antigravity-cli", "/.gemini/antigravity-cli/settings.json", "/.gemini/antigravity-cli/cache",
			"/.gemini/antigravity-cli/cache/onboarding.json", "/.gemini/antigravity-cli/conversation_summaries.db",
			"/.gemini/antigravity-cli/conversation_summaries.db-wal",
			"/.gemini/antigravity-cli/brain/s1/.system_generated/logs/transcript.jsonl", "/.gemini/antigravity/settings.json",
			"/.t3", "/.t3/userdata/providers", "/.t3/userdata/providers/antigravity",
			"/.t3/userdata/providers/antigravity/fixture-01",
			"/.t3/userdata/providers/antigravity/fixture-01/antigravity-acp/conversation_summaries.db",
			"/.t3/userdata/providers/antigravity/fixture-01/antigravity-acp/settings.json",
			"/.local", "/.local/share", "/notes.txt",
		].map { home + $0 }
		let homeFolder = home + "/opencode"
		func source(_ place: String, _ folder: String, database: String? = nil) -> OpenCodeEventSource {
			OpenCodeEventSource(place: place, folder: folder, database: database ?? folder + "/opencode.db")
		}
		// ~/.local/share leads to the home itself.
		let overlapping = source(homeFolder, homeFolder)
		var sources = [overlapping, source(standard, standard), source(standard, "/data/opencode", database: "/data/store.sqlite")]
		for folder in [home, commandLine] { sources.append(source(standard, standard, database: folder + "/store.sqlite")) }
		for folder in ["/.claude/projects", "/.claude/projects/project", "/.codex/sessions"] { sources.append(source(standard, home + folder)) }
		for folder in [commandLine, instance] { sources.append(source(standard, folder)) }
		var differences = [String]()
		for (number, openCode) in sources.enumerated() {
			let changes: [Event] = openCode.files.sorted().map { ($0, file) }
			for path in others + openCode.files.sorted() + openCode.folders.sorted() {
				for flags in kinds {
					let event: Event = (path, flags)
					var expected = before([event])
					if openCode.isChange(path, flags: flags) { expected.sourceChanged = true }
					if now([event], openCode) != expected { differences.append("\(number): \(path) \(flags)") }
					let alone = Before.EventDecision(sourceChanged: openCode.isChange(path, flags: flags), quotaChanged: false)
					if now([event], openCode, openCodeOnly: true) != alone { differences.append("\(number): \(path) \(flags) from OpenCode's stream") }
					// In one callback with a change of the database, in both orders.
					for batch in [[event, changes[0]], [changes[1], event]] {
						var expected = before(batch)
						expected.sourceChanged = true
						if now(batch, openCode) != expected { differences.append("\(number): \(path) \(flags) in a batch") }
					}
				}
			}
		}
		XCTAssertEqual(differences, [])

		// What the comparison rests on, where ~/.local/share leads to the home.
		XCTAssertEqual(now([(commandLine + "/settings.json", file)], overlapping), .init(sourceChanged: false, quotaChanged: true))
		XCTAssertEqual(now([(home + "/.claude/projects/project/session.jsonl", file)], overlapping), .init(sourceChanged: true, quotaChanged: false))
		XCTAssertEqual(now([(home + "/.codex/sessions/2026/rollout.jsonl.zst", file)], overlapping), .init(sourceChanged: true, quotaChanged: false))
		XCTAssertEqual(now([(home, lost)], overlapping), .init(sourceChanged: true, quotaChanged: true))
		XCTAssertEqual(now([(home + "/opencode/opencode.db-wal", file)], overlapping), .init(sourceChanged: true, quotaChanged: false))
		XCTAssertEqual(now([(commandLine + "/settings.json", file)], overlapping, openCodeOnly: true), .init(sourceChanged: false, quotaChanged: false))
		XCTAssertEqual(now([(home + "/.claude/projects/project/session.jsonl", file)], overlapping, openCodeOnly: true), .init(sourceChanged: false, quotaChanged: false))
		XCTAssertEqual(now([(home, lost)], overlapping, openCodeOnly: true), .init(sourceChanged: true, quotaChanged: false))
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

/// The classification of file events as it was before OpenCode was watched, word
/// for word except for comments. It is the measure for the other clients.
private enum SourceEventsBeforeOpenCode {
	static let antigravityACPContainerRelativePath = ".t3/userdata/providers/antigravity"

	static func sourceRoots(home: String) -> [String] {
		let homeURL = URL(fileURLWithPath: home, isDirectory: true)
		return [
			".codex/sessions", ".codex/archived_sessions", ".claude/projects",
			".gemini/antigravity-cli", ".gemini/antigravity", ".gemini/antigravity-ide",
			antigravityACPContainerRelativePath,
		].map { homeURL.appendingPathComponent($0).path }
	}

	static func watchesTranscript(_ path: String, under root: String) -> Bool {
		if path.hasSuffix(".jsonl") { return true }
		let codexRoot = root.hasSuffix("/.codex/sessions") || root.hasSuffix("/.codex/archived_sessions")
		return codexRoot && path.hasSuffix(".jsonl.zst")
	}

	enum AntigravityChange: Equatable {
		case source, quota, directory
	}

	enum AntigravityACPChange: Equatable {
		case source, directory
	}

	struct EventDecision: Equatable {
		var sourceChanged: Bool
		var quotaChanged: Bool
	}

	static func isAntigravityACPInstanceName(_ name: Substring) -> Bool {
		let bytes = name.utf8
		guard !bytes.isEmpty, bytes.count <= 128, bytes.first != UInt8(ascii: ".") else { return false }
		return bytes.allSatisfy { b in
			(b >= UInt8(ascii: "A") && b <= UInt8(ascii: "Z")) ||
			(b >= UInt8(ascii: "a") && b <= UInt8(ascii: "z")) ||
			(b >= UInt8(ascii: "0") && b <= UInt8(ascii: "9")) ||
			b == UInt8(ascii: ".") || b == UInt8(ascii: "_") || b == UInt8(ascii: "-")
		}
	}

	static func antigravityACPChange(_ path: String, home: String) -> AntigravityACPChange? {
		let prefix = home + "/" + antigravityACPContainerRelativePath
		guard path == prefix || path.hasPrefix(prefix + "/") else { return nil }
		if path == prefix { return .directory }
		let parts = path.dropFirst(prefix.count + 1).split(separator: "/", omittingEmptySubsequences: false)
		guard let instance = parts.first, isAntigravityACPInstanceName(instance) else { return nil }
		if parts.count == 1 { return .directory }
		guard parts[1] == "antigravity-acp" else { return nil }
		if parts.count == 2 { return .directory }
		switch parts[2] {
		case "conversation_summaries.db", "conversation_summaries.db-wal", "conversation_summaries.db-shm":
			return parts.count == 3 ? .source : nil
		case "brain":
			if parts.count >= 4 {
				let id = parts[3]
				guard !id.isEmpty, id != ".", id != "..", id.utf8.count <= 255,
					!id.contains("\\"), id.unicodeScalars.allSatisfy({ $0.value >= 32 && $0.value != 127 }) else { return nil }
			}
			if parts.count >= 5 && parts[4] != ".system_generated" { return nil }
			if parts.count >= 6 && parts[5] != "logs" { return nil }
			if parts.count <= 6 { return .directory }
			return parts.count == 7 && ["transcript.jsonl", "transcript_full.jsonl"].contains(parts[6]) ? .source : nil
		default: return nil
		}
	}

	static func evaluateEvent(
		path rawPath: String,
		flags: FSEventStreamEventFlags,
		roots: [String],
		sourceHome: String?,
		configuration: Bool
	) -> EventDecision {
		let path = URL(fileURLWithPath: rawPath).standardizedFileURL.path
		let recovery = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs | kFSEventStreamEventFlagRootChanged)
		let isDirectory = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsDir)
		let isLink = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsSymlink)
		let lostEvents = flags & recovery != 0
		let acpContainer = sourceHome.map { $0 + "/" + antigravityACPContainerRelativePath }

		if lostEvents {
			let coveredRoots = roots.filter { $0 == path || $0.hasPrefix(path + "/") }
			if !coveredRoots.isEmpty {
				let coversNonACP = coveredRoots.contains { $0 != acpContainer }
				return EventDecision(sourceChanged: true, quotaChanged: sourceHome != nil && coversNonACP)
			}
		}

		if let sourceHome, let acpContainer, path == acpContainer || path.hasPrefix(acpContainer + "/") {
			guard flags & isLink == 0 else { return EventDecision(sourceChanged: false, quotaChanged: false) }
			switch antigravityACPChange(path, home: sourceHome) {
			case .source:
				return EventDecision(sourceChanged: flags & isDirectory == 0, quotaChanged: false)
			case .directory:
				return EventDecision(sourceChanged: lostEvents || flags & isDirectory != 0, quotaChanged: false)
			case nil:
				return EventDecision(sourceChanged: false, quotaChanged: false)
			}
		}

		if let sourceHome, path == sourceHome + "/.gemini" || path.hasPrefix(sourceHome + "/.gemini/") {
			guard flags & isLink == 0 else { return EventDecision(sourceChanged: false, quotaChanged: false) }
			switch antigravityChange(path, home: sourceHome) {
			case .source:
				return EventDecision(sourceChanged: flags & isDirectory == 0, quotaChanged: false)
			case .quota:
				return EventDecision(sourceChanged: false, quotaChanged: flags & isDirectory == 0)
			case .directory:
				if lostEvents || flags & isDirectory != 0 {
					return EventDecision(sourceChanged: true, quotaChanged: true)
				}
				return EventDecision(sourceChanged: false, quotaChanged: false)
			case nil:
				return EventDecision(sourceChanged: false, quotaChanged: false)
			}
		}

		let matched = roots.contains(where: { root in
			(path == root || path.hasPrefix(root + "/")) &&
				(lostEvents || configuration || watchesTranscript(path, under: root) || flags & isDirectory != 0)
		})
		return EventDecision(sourceChanged: matched, quotaChanged: false)
	}

	static func evaluateEvents(
		paths: [String],
		flags: [FSEventStreamEventFlags],
		roots: [String],
		sourceHome: String?,
		configuration: Bool
	) -> EventDecision {
		let count = min(paths.count, flags.count)
		var sourceChanged = false, quotaChanged = false
		for index in 0..<count {
			let decision = evaluateEvent(
				path: paths[index],
				flags: flags[index],
				roots: roots,
				sourceHome: sourceHome,
				configuration: configuration
			)
			sourceChanged = sourceChanged || decision.sourceChanged
			quotaChanged = quotaChanged || decision.quotaChanged
		}
		return EventDecision(sourceChanged: sourceChanged, quotaChanged: quotaChanged)
	}

	static func antigravityChange(_ path: String, home: String) -> AntigravityChange? {
		let prefix = home + "/.gemini"
		guard path == prefix || path.hasPrefix(prefix + "/") else { return nil }
		if path == prefix { return .directory }
		let parts = path.dropFirst(prefix.count + 1).split(separator: "/", omittingEmptySubsequences: false)
		guard let root = parts.first, ["antigravity-cli", "antigravity", "antigravity-ide"].contains(root) else { return nil }
		if parts.count == 1 { return .directory }
		switch parts[1] {
		case "conversation_summaries.db", "conversation_summaries.db-wal", "conversation_summaries.db-shm":
			return parts.count == 2 ? .source : nil
		case "settings.json":
			return root == "antigravity-cli" && parts.count == 2 ? .quota : nil
		case "cache":
			guard root == "antigravity-cli" else { return nil }
			if parts.count == 2 { return .directory }
			return parts.count == 3 && parts[2] == "onboarding.json" ? .quota : nil
		case "brain":
			if parts.count >= 3 {
				let id = parts[2]
				guard !id.isEmpty, id != ".", id != "..", id.utf8.count <= 255,
					!id.contains("\\"), id.unicodeScalars.allSatisfy({ $0.value >= 32 && $0.value != 127 }) else { return nil }
			}
			if parts.count >= 4 && parts[3] != ".system_generated" { return nil }
			if parts.count >= 5 && parts[4] != "logs" { return nil }
			if parts.count <= 5 { return .directory }
			return parts.count == 6 && ["transcript.jsonl", "transcript_full.jsonl"].contains(parts[5]) ? .source : nil
		default: return nil
		}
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
