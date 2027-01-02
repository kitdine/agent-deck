import Darwin
import XCTest
@testable import AgentDeck
@_spi(DesktopApp) @testable import AgentDeckShared

/// What an update of the App meets (architecture.md, H2 and H4 to H7). The
/// order of the drain itself is in ResidentAppDrainTests, and what the CLI
/// does meanwhile is in `scripts/test-resident.sh handoff`.
@MainActor
final class ResidentHandoffTests: XCTestCase {
	/// H2: that a child is gone is no sign that the state is. An installer that
	/// waits gets the lock once the last change is complete, and keeps it.
	func testAnInstallerWaitsForTheWholeAppAndNotForItsChild() async throws {
		let site = try makeSite()
		let child = StubbornReader(obeysStop: true)
		let helper = DrainHelper(stateRoot: isolatedRoot(site), installed: false, holding: ["quota-statusline"])
		let runner = site.runner(helper, resident: ResidentHelperSession(launch: { _ in child }))
		let read = Task { try await readSessions(runner) }
		await wait("the child holds a read") { child.requests == 1 }
		let write = Task { await runner.setQuotaStatusLine(enabled: false) }
		await wait("the write is running") { helper.started("quota-statusline") == 1 }
		try await site.takeLock()
		let installer = try Installer(site)

		let drain = makeDrain(runner)
		drain.begin()
		await wait("the child is gone") { child.reaped }
		await assertFails(.cancelled) { _ = try await read.value }
		await settle()
		XCTAssertFalse(installer.hasLock, "the end of the child let the installer in")
		XCTAssertFalse(drain.isFinished)
		helper.release("quota-statusline")
		await wait("the installer has the lock") { installer.hasLock }
		XCTAssertTrue(drain.isFinished)
		_ = await write.value

		// What is left of the App asks for nothing and takes nothing back.
		let queries = helper.started("state-location"), calls = helper.startedCount
		await assertFails(.cancelled) { _ = try await runner.resolveStateRoot() }
		await assertFails(.cancelled) { _ = try await self.readSessions(runner) }
		_ = await runner.setQuotaStatusLine(enabled: true)
		XCTAssertEqual(helper.started("state-location"), queries)
		XCTAssertEqual(helper.startedCount, calls)
		installer.leave()
		XCTAssertTrue(try site.lockIsFree())
	}

	/// H6: the lock ends with the App, whatever it started is still running.
	/// The child is made without any of the flags that close descriptors, so
	/// only the descriptor's own flag keeps the lock out of it.
	func testAProcessTheAppStartedKeepsNoPartOfTheLock() async throws {
		let site = try makeSite()
		try await site.takeLock()
		var child = pid_t()
		let name = strdup("sleep"), seconds = strdup("60")
		defer { free(name); free(seconds) }
		guard posix_spawn(&child, "/bin/sleep", nil, nil, [name, seconds, nil], [nil]) == 0 else {
			return XCTFail("no child was started")
		}
		defer {
			kill(child, SIGKILL)
			waitpid(child, nil, 0)
		}
		XCTAssertFalse(try site.lockIsFree())
		site.ownership.close()
		XCTAssertEqual(waitpid(child, nil, WNOHANG), 0, "the child is over, so this proves nothing")
		XCTAssertTrue(try site.lockIsFree(), "the child inherited the lock")
	}

	/// H5 and H7: the next App proves its helper again and talks to a child of
	/// its own. The child of the App before gets nothing more.
	func testTheNextStartPairsAgainAndLeavesTheOldChildAlone() async throws {
		let site = try makeSite()
		let old = StubbornReader(obeysStop: true), new = StubbornReader(obeysStop: true)
		let oldHelper = DrainHelper(stateRoot: isolatedRoot(site), installed: false)
		let newHelper = DrainHelper(stateRoot: isolatedRoot(site), installed: false)
		let before = site.runner(oldHelper, resident: ResidentHelperSession(launch: { _ in old }))
		let firstRead = Task { try await readSessions(before) }
		await wait("the first child holds a read") { old.requests == 1 }
		let drain = makeDrain(before)
		drain.begin()
		await wait("the first App is done") { drain.isFinished }
		await assertFails(.cancelled) { _ = try await firstRead.value }
		XCTAssertTrue(old.reaped)

		let following = try makeBundle(site, "Following.app")
		try exchange(site.bundle, following)
		let after = site.nextRunner(newHelper, resident: ResidentHelperSession(launch: { _ in new }))
		let secondRead = Task { try await readSessions(after) }
		await wait("the second child holds a read") { new.requests == 1 }
		XCTAssertEqual(newHelper.started("version"), 1, "the new helper was not proven")
		XCTAssertEqual(new.greetings, 1)
		await assertFails(.cancelled) { _ = try await self.readSessions(before) }
		XCTAssertEqual([old.greetings, old.requests, old.stops], [1, 1, 1], "the old child was spoken to again")
		XCTAssertEqual(new.requests, 1)

		let end = makeDrain(after)
		end.begin()
		await wait("the second App is done") { end.isFinished }
		await assertFails(.cancelled) { _ = try await secondRead.value }
		XCTAssertTrue(new.reaped)
	}

	/// H4 as the App sees it: without its bundle nothing of it is started, and
	/// the state is given up instead of held by an App that cannot prove
	/// itself. Once the path is whole again it goes on.
	func testAnAppWithoutItsBundleGivesTheStateUpAndCanTakeItAgain() async throws {
		let site = try makeSite()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck"), installed: true)
		let runner = site.runner(helper)
		_ = try await runner.resolveStateRoot()
		XCTAssertFalse(try site.lockIsFree())

		let previous = site.directory.appendingPathComponent("Previous.app", isDirectory: true)
		try FileManager.default.moveItem(at: site.bundle, to: previous)
		let queries = helper.started("state-location")
		await assertFails(.missingEmbeddedHelper) { _ = try await self.readSessions(runner) }
		XCTAssertTrue(try site.lockIsFree(), "an App without its helper held the state")
		_ = await runner.setQuotaStatusLine(enabled: false)
		XCTAssertEqual(helper.started("state-location"), queries)
		XCTAssertEqual(helper.startedCount, 0)

		_ = try makeBundle(site, site.bundle.lastPathComponent)
		let root = try await runner.resolveStateRoot()
		XCTAssertEqual(root.lastPathComponent, ".agentdeck")
		XCTAssertFalse(try site.lockIsFree())
		runner.closeOwnershipSession()
		XCTAssertTrue(try site.lockIsFree())
	}

	/// H4: two bundles that change places leave the path whole. The App goes on
	/// with the lock it has, and never lets it go in between: an installer that
	/// waits all the time would have it at once.
	func testAnExchangedBundleNeverOpensTheLock() async throws {
		let site = try makeSite()
		let helper = DrainHelper(stateRoot: site.home.appendingPathComponent(".agentdeck"), installed: true)
		let runner = site.runner(helper)
		_ = try await runner.resolveStateRoot()
		let installer = try Installer(site)
		try exchange(site.bundle, makeBundle(site, "Following.app"))
		for _ in 0 ..< 3 {
			let root = try await runner.resolveStateRoot()
			XCTAssertEqual(root.lastPathComponent, ".agentdeck")
		}
		await settle()
		XCTAssertFalse(installer.hasLock, "the lock was open for a moment")
		runner.closeOwnershipSession()
		await wait("the installer, which did wait, has the lock") { installer.hasLock }
		installer.leave()
	}

	// MARK: Support

	private func readSessions(_ runner: EmbeddedHelperRunner) async throws -> DesktopSessionScopeViewV1 {
		try await runner.sessionScopeView(.init(scope: .all, client: "all", period: "today"), recentLimit: 6)
	}

	private func isolatedRoot(_ site: DrainSite) -> URL { site.home.appendingPathComponent(".agentdeck-dev") }

	private func makeDrain(_ runner: EmbeddedHelperRunner) -> DesktopAppDrain {
		DesktopAppDrain(runner: runner, coordinator: DesktopRefreshCoordinator(
			host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())), snapshotStore: nil),
			seal: {}, settle: {}, finished: {})
	}

	private func makeSite() throws -> DrainSite {
		let home = try XCTUnwrap(try debugTestHome(environment: ProcessInfo.processInfo.environment))
		let site = try DrainSite(parent: home.deletingLastPathComponent())
		addTeardownBlock { try? FileManager.default.removeItem(at: site.directory) }
		return site
	}

	private func makeBundle(_ site: DrainSite, _ name: String) throws -> URL {
		let bundle = site.directory.appendingPathComponent(name, isDirectory: true)
		try DrainSite.makeHelper(in: bundle)
		return bundle
	}

	/// As Sparkle does where the volume can: neither path is ever missing.
	private func exchange(_ one: URL, _ other: URL) throws {
		func inode() throws -> UInt64 {
			try XCTUnwrap(FileManager.default.attributesOfItem(atPath: one.path)[.systemFileNumber] as? UInt64)
		}
		let old = try inode()
		XCTAssertEqual(renamex_np(one.path, other.path, UInt32(RENAME_SWAP)), 0)
		XCTAssertNotEqual(try inode(), old)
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

	private func assertFails(_ expected: HelperExecutionError, file: StaticString = #filePath, line: UInt = #line,
		_ body: () async throws -> Void) async {
		do {
			try await body()
			XCTFail("it succeeded", file: file, line: line)
		} catch {
			XCTAssertEqual(error as? HelperExecutionError, expected, file: file, line: line)
		}
	}
}

/// Another program that asks for the whole lock once and waits until the kernel
/// gives it. Whoever holds it cannot open it for a moment without losing it.
private final class Installer: @unchecked Sendable {
	private let descriptor: Int32
	private let lock = NSLock()
	private var granted = false
	var hasLock: Bool { lock.withLock { granted } }

	init(_ site: DrainSite) throws {
		// Also creates the file.
		guard try !site.lockIsFree() else { throw HelperExecutionError.launchFailed }
		let path = site.home.appendingPathComponent("Library/Application Support/AgentDeck/ownership.lock").path
		descriptor = Darwin.open(path, O_RDWR | O_CLOEXEC)
		guard descriptor >= 0 else { throw HelperExecutionError.launchFailed }
		Thread.detachNewThread {
			while flock(self.descriptor, LOCK_EX) != 0 {
				guard errno == EINTR else { return }
			}
			self.lock.withLock { self.granted = true }
		}
	}

	/// Only once it has the lock: nothing else ends the wait.
	func leave() { Darwin.close(descriptor) }
}
