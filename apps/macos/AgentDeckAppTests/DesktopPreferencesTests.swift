import AppKit
import Darwin
import ServiceManagement
import XCTest
@testable import AgentDeck
@_spi(DesktopApp) import AgentDeckShared

@MainActor
final class DesktopPreferencesTests: XCTestCase {
	#if DEBUG && !AGENTDECK_PERF
	func testQuotaNativeFixtureKeepsFaultChannelsIndependent() {
		XCTAssertTrue(QuotaNativeFixtureHost.blocks(.denyWrite, fault: "all-writes", action: "switch"))
		XCTAssertTrue(QuotaNativeFixtureHost.blocks(.draftRemove, fault: "all-writes", action: "switch"))
		XCTAssertFalse(QuotaNativeFixtureHost.blocks(.faultWrite, fault: "all-writes", action: "switch"))
		XCTAssertTrue(QuotaNativeFixtureHost.blocks(.faultWrite, fault: "all-channels", action: "switch"))
		XCTAssertFalse(QuotaNativeFixtureHost.blocks(.denyWrite, fault: "none", action: "deny-readback"))
		XCTAssertTrue(QuotaNativeFixtureHost.blocks(.denyReadBack, fault: "none", action: "deny-readback"))
		XCTAssertFalse(QuotaNativeFixtureHost.blocks(.approvalReadBack, fault: "none", action: "deny-readback"))
	}

	func testQuotaNativeFixtureRefusesOrdinaryHostWithFixtureEnvironment() {
		XCTAssertNil(try QuotaNativeFixtureHost.open(environment: [:]))
		XCTAssertThrowsError(try QuotaNativeFixtureHost.open(environment: [
			"AGENTDECK_QUOTA_FIXTURE_RUN": "deadbeef1234",
			"HOME": "/private/tmp/agentdeck-menubar-acceptance.deadbeef1234/home",
		]))
	}
	#endif

	func testDebugXCTestHostDisablesAutomaticRefreshAndRejectsUnsafeAcceptanceHome() throws {
		XCTAssertFalse(debugAutomaticRefreshEnabled(
			environment: ["XCTestConfigurationFilePath": "/private/tmp/test.xctestconfiguration"],
			resolution: .isolated(URL(fileURLWithPath: "/private/tmp/agentdeck-macos-xctest.fixture/home"))
		))
		XCTAssertThrowsError(try debugTestHome(environment: [
			"AGENTDECK_TEST_HOME": "/unsafe/agentdeck-fixture",
		])) { error in
			XCTAssertEqual(error as? DebugTestIsolationError, .unsafeHome)
		}

		let isolated = try XCTUnwrap(debugTestHome(environment: [
			"AGENTDECK_TEST_HOME": "/private/tmp/agentdeck-menubar-acceptance.fixture/home",
		]))
		XCTAssertEqual(isolated.path, "/private/tmp/agentdeck-menubar-acceptance.fixture/home")
		let xctestHome = try XCTUnwrap(debugTestHome(environment: [
			"AGENTDECK_TEST_HOME": "/private/tmp/agentdeck-macos-xctest.fixture/home",
		]))
		XCTAssertEqual(xctestHome.path, "/private/tmp/agentdeck-macos-xctest.fixture/home")
		XCTAssertNil(try debugTestHome(environment: [:]))
	}

	/// A4-F1: automatic-refresh suppression alone does not stop
	/// `AgentDeckApplicationDelegate.init()` from building a real-HOME
	/// `EmbeddedHelperRunner` and `~/.claude/settings.json` URL that
	/// `QuotaSettingsController.load()` (Settings' `onAppear`) reads
	/// independent of that flag. `resolveDebugHome` is `init()`'s actual
	/// decision; `.real` -- the only case that keeps the real defaults --
	/// must be unreachable whenever a hosted XCTest is running, regardless
	/// of whether it also supplied an isolated home.
	func testResolveDebugHomeNeverFallsBackToRealStateUnderAHostedXCTest() {
		XCTAssertEqual(
			resolveDebugHome(environment: ["XCTestConfigurationFilePath": "/private/tmp/test.xctestconfiguration"]),
			.missingForHostedTest
		)
		XCTAssertEqual(
			resolveDebugHome(environment: [
				"XCTestConfigurationFilePath": "/private/tmp/test.xctestconfiguration",
				"AGENTDECK_TEST_HOME": "/unsafe/agentdeck-fixture",
			]),
			.unsafeHome
		)
		let isolatedHome = URL(fileURLWithPath: "/private/tmp/agentdeck-macos-xctest.fixture/home", isDirectory: true).standardizedFileURL
		XCTAssertEqual(
			resolveDebugHome(environment: [
				"XCTestConfigurationFilePath": "/private/tmp/test.xctestconfiguration",
				"AGENTDECK_TEST_HOME": isolatedHome.path,
			]),
			.isolated(isolatedHome)
		)
		// The HOME of the process stands in for neither a missing nor a given home.
		for home in ["/Users/someone", "/private/tmp/agentdeck-macos-xctest.other/home"] {
			var environment = ["XCTestConfigurationFilePath": "/private/tmp/test.xctestconfiguration",
				"HOME": home, "CFFIXED_USER_HOME": home]
			XCTAssertEqual(resolveDebugHome(environment: environment), .missingForHostedTest, home)
			environment["AGENTDECK_TEST_HOME"] = isolatedHome.path
			XCTAssertEqual(resolveDebugHome(environment: environment), .isolated(isolatedHome), home)
		}
	}

	/// The App that runs these tests was started by the real delegate: its
	/// sources, its helper's state and its App Group stand-in are all in the
	/// home that AGENTDECK_TEST_HOME names, whatever HOME the process has.
	func testTheRunningTestHostKeepsItsStateAndItsAppGroupInTheTestHome() throws {
		func stored<Value>(_ name: String, in owner: Any, as _: Value.Type) throws -> Value {
			let field = try XCTUnwrap(Mirror(reflecting: owner).children.first { $0.label == name }, name)
			return try XCTUnwrap(field.value as? Value, name)
		}
		let home = try XCTUnwrap(debugTestHome(environment: ProcessInfo.processInfo.environment))
		let delegate = try XCTUnwrap(NSApp.delegate as? AgentDeckApplicationDelegate)
		XCTAssertEqual(try stored("sourceHome", in: delegate, as: URL.self).path, home.path)
		let runner = try stored("helperRunner", in: delegate, as: EmbeddedHelperRunner.self)
		XCTAssertEqual(try stored("environment", in: runner, as: [String: String].self)["HOME"], home.path)
		let coordinator = try stored("refreshCoordinator", in: delegate, as: DesktopRefreshCoordinator.self)
		let publisher = try stored("snapshotPublisher", in: coordinator, as: WidgetSnapshotPublisher.self)
		let store = try stored("baseStore", in: publisher, as: AppGroupSnapshotStore.self)
		XCTAssertEqual(store.directoryURL.path, home.appendingPathComponent("app-group").path)
	}

	func testDebugRealStateRequiresExplicitOptIn() {
		XCTAssertEqual(resolveDebugHome(environment: [:]), .missingRealStateOptIn)
		XCTAssertEqual(resolveDebugHome(environment: ["AGENTDECK_ALLOW_DEBUG_REAL_STATE": "0"]), .missingRealStateOptIn)
		let optedIn = ["AGENTDECK_ALLOW_DEBUG_REAL_STATE": "1"]
		let resolution = resolveDebugHome(environment: optedIn)
		XCTAssertEqual(resolution, .real)
		XCTAssertTrue(debugAutomaticRefreshEnabled(environment: optedIn, resolution: resolution))
		var withUnsafeHome = optedIn
		withUnsafeHome["AGENTDECK_TEST_HOME"] = "/unsafe/agentdeck-fixture"
		XCTAssertEqual(resolveDebugHome(environment: withUnsafeHome), .unsafeHome)
	}

	func testHostedXCTestRejectsDebugRealStateOptIn() {
		let environment = [
			"XCTestConfigurationFilePath": "/private/tmp/test.xctestconfiguration",
			"AGENTDECK_ALLOW_DEBUG_REAL_STATE": "1",
		]
		XCTAssertEqual(resolveDebugHome(environment: environment), .missingForHostedTest)
		var withHome = environment
		withHome["AGENTDECK_TEST_HOME"] = "/private/tmp/agentdeck-macos-xctest.fixture/home"
		XCTAssertEqual(resolveDebugHome(environment: withHome), .missingForHostedTest)
	}

	func testDebugIsolatedTestHomeDisablesAutomaticRefreshWithoutXCTestMarker() {
		let path = "/private/tmp/agentdeck-macos-xctest.fixture/home"
		let environment = ["AGENTDECK_TEST_HOME": path]
		let resolution = resolveDebugHome(environment: environment)
		XCTAssertEqual(resolution, .isolated(URL(fileURLWithPath: path, isDirectory: true).standardizedFileURL))
		XCTAssertFalse(debugAutomaticRefreshEnabled(environment: environment, resolution: resolution))
	}

	func testDebugAcceptanceHomeKeepsAutomaticRefreshEnabled() throws {
		let home = try acceptanceHome()
		let environment = ["AGENTDECK_TEST_HOME": home]
		let resolution = resolveDebugHome(environment: environment, bundleIdentifier: "com.kitdine.agentdeck.acceptance.fixture")
		guard case .isolated(_, .some) = resolution else {
			return XCTFail("Acceptance copies must keep using their isolated preferences domain")
		}
		XCTAssertTrue(debugAutomaticRefreshEnabled(environment: environment, resolution: resolution))
	}

	func testDebugAcceptancePreferencesFollowTheCopyAcrossRelaunches() throws {
		let firstHome = try acceptanceHome()
		let secondHome = try acceptanceHome()
		let suffix = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
		let firstID = "com.kitdine.agentdeck.acceptance.\(suffix)a"
		let secondID = "com.kitdine.agentdeck.acceptance.\(suffix)b"
		let first = try domain(firstID, firstHome)
		let second = try domain(secondID, secondHome)
		XCTAssertEqual(Set([first, second, try domain(firstID, secondHome), try domain(secondID, firstHome)]).count, 4)
		XCTAssertEqual(try domain(firstID, String(firstHome.dropFirst("/private".count))), first)

		// Only open the new domains of our own fresh mktemp roots. A regression
		// to the fixed suite or the application's domain must fail before I/O.
		defer {
			for name in [first, second] {
				UserDefaults(suiteName: name)?.removePersistentDomain(forName: name)
			}
		}
		func launch(_ name: String) throws -> DesktopPreferences {
			let defaults = try XCTUnwrap(
				debugIsolatedDefaults(acceptanceDomain: name) { requested in
					guard requested == first || requested == second else { return nil }
					return UserDefaults(suiteName: requested)
				})
			return DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())
		}
		let original = try launch(first)
		original.menuBarValue = .tokens
		original.automaticUpdateEnabled = false
		let other = try launch(second)
		XCTAssertEqual(other.menuBarValue, .cost)
		XCTAssertTrue(other.automaticUpdateEnabled)
		other.menuBarValue = .icon

		let restarted = try launch(domain(firstID, firstHome))
		XCTAssertEqual(restarted.menuBarValue, .tokens)
		XCTAssertFalse(restarted.automaticUpdateEnabled)
		XCTAssertEqual(try launch(domain(secondID, secondHome)).menuBarValue, .icon)
	}

	func testDebugAcceptanceFailsClosedBeforeOpeningPreferences() throws {
		let home = try acceptanceHome()
		let identifier = "com.kitdine.agentdeck.acceptance.quotaalerts.r7"
		let suite = try domain(identifier, home)
		var attempts: [String] = []
		XCTAssertNil(
			debugIsolatedDefaults(acceptanceDomain: suite) { name in
				attempts.append(name)
				return nil
			})
		XCTAssertEqual(attempts, [suite])
		XCTAssertEqual(resolveDebugHome(environment: [:], bundleIdentifier: identifier), .unsafeHome)
		XCTAssertEqual(resolveDebugHome(environment: ["AGENTDECK_TEST_WINDOW": "1"]), .unsafeHome)
		for path in [
			"", "/tmp", "/private/tmp/agentdeck-macos-xctest.fixture/home",
			"/private/tmp/agentdeck-perf.fixture/home", home + "/missing",
		] {
			XCTAssertEqual(resolveDebugHome(environment: ["AGENTDECK_TEST_HOME": path], bundleIdentifier: identifier), .unsafeHome)
		}
		for invalid in [
			nil, "com.kitdine.agentdeck", "com.kitdine.agentdeck.acceptance",
			"com.kitdine.agentdeck.acceptance.", "com.kitdine.agentdeck.acceptance.a/b",
		] {
			XCTAssertEqual(resolveDebugHome(environment: ["AGENTDECK_TEST_HOME": home], bundleIdentifier: invalid), .unsafeHome)
		}
		let alias = home + "/redirect"
		try FileManager.default.createSymbolicLink(atPath: alias, withDestinationPath: acceptanceHome())
		// Standardizing a path containing ".." can resolve the link before validation.
		for path in [alias, home + "/../home/redirect"] {
			XCTAssertEqual(resolveDebugHome(environment: ["AGENTDECK_TEST_HOME": path], bundleIdentifier: identifier), .unsafeHome)
		}
		XCTAssertNotEqual(try domain("com.kitdine.agentdeck.debug", home), suite)
	}

	private func acceptanceHome() throws -> String {
		var template = Array("/private/tmp/agentdeck-menubar-acceptance.XXXXXX".utf8CString)
		let root = try template.withUnsafeMutableBufferPointer { bytes in
			try String(cString: XCTUnwrap(mkdtemp(XCTUnwrap(bytes.baseAddress))))
		}
		addTeardownBlock { try FileManager.default.removeItem(atPath: root) }
		let home = root + "/home"
		try FileManager.default.createDirectory(atPath: home, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
		return home
	}

	private func domain(_ identifier: String, _ home: String) throws -> String {
		let launch = resolveDebugHome(environment: ["AGENTDECK_TEST_HOME": home], bundleIdentifier: identifier)
		guard case .isolated(_, let name?) = launch, name.hasPrefix("com.kitdine.agentdeck.acceptance-prefs.") else {
			throw DebugTestIsolationError.unsafeHome
		}
		return name
	}

	// MARK: Acceptance clock home (pricing #8 freshness)
	//
	// `standardizedFileURL` rewrites an *existing* `/private/tmp/...` to
	// `/tmp/...`, so these tests use real directories: the fixture-path tests
	// above never exist on disk and cannot see that rewrite. Every directory is
	// created fresh under /private/tmp with an acceptance/xctest prefix, never
	// near the real home, and removed on teardown.

	private static let acceptancePrefix = "/private/tmp/agentdeck-menubar-acceptance."

	private func makeHome(prefix: String = acceptancePrefix, mode: Int = 0o700) throws -> URL {
		let home = URL(fileURLWithPath: prefix + "xct-" + UUID().uuidString, isDirectory: true)
		try FileManager.default.createDirectory(at: home, withIntermediateDirectories: false)
		try FileManager.default.setAttributes([.posixPermissions: mode], ofItemAtPath: home.path)
		addTeardownBlock { try? FileManager.default.removeItem(at: home) }
		return home
	}

	private func writeClock(
		_ json: String = #"{"schema_version":1,"now":"2027-01-07T12:00:00Z","time_zone":"America/New_York"}"#,
		in home: URL
	) throws -> URL {
		let directory = home.appendingPathComponent(".agentdeck-acceptance", isDirectory: true)
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
		let file = directory.appendingPathComponent("clock.json")
		try Data(json.utf8).write(to: file)
		try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: file.path)
		return file
	}

	private func assertRejected(_ home: URL, file: StaticString = #filePath, line: UInt = #line) {
		XCTAssertThrowsError(try debugAcceptanceClock(home: home), "\(home.path)", file: file, line: line)
	}

	/// The defect: a real acceptance HOME, in either accepted spelling, must
	/// resolve to its physical `/private/tmp` path (the spelling the Go helper
	/// and the clock reader require) and then yield its clock.
	func testAcceptanceHomeResolvesToItsPhysicalSpellingAndReadsItsClock() throws {
		let home = try makeHome()
		_ = try writeClock(in: home)
		let aliased = "/tmp/" + home.path.dropFirst("/private/tmp/".count)
		for raw in [home.path, aliased] {
			let resolved = try XCTUnwrap(debugTestHome(environment: ["AGENTDECK_TEST_HOME": raw]), raw)
			XCTAssertEqual(resolved.path, home.path, "the helper's HOME must keep the physical spelling for \(raw)")
			guard case .isolated(let launchHome, let domain?) = resolveDebugHome(
				environment: ["AGENTDECK_TEST_HOME": raw], bundleIdentifier: "com.kitdine.agentdeck.debug"
			) else { return XCTFail("expected an isolated preferences domain") }
			XCTAssertEqual(launchHome, resolved)
			XCTAssertTrue(domain.hasPrefix("com.kitdine.agentdeck.acceptance-prefs."))
			let clock = try XCTUnwrap(debugAcceptanceClock(home: resolved), raw)
			XCTAssertEqual(clock.instant, Date(timeIntervalSince1970: 1_799_323_200))
			XCTAssertEqual(clock.timeZone?.identifier, "America/New_York")
		}
	}

	func testAcceptanceClockAcceptsFractionalInstantWithoutTimeZone() throws {
		let home = try makeHome()
		_ = try writeClock(#"{"schema_version":1,"now":"2027-01-07T12:00:00.250Z"}"#, in: home)
		let clock = try XCTUnwrap(debugAcceptanceClock(home: home))
		XCTAssertEqual(clock.instant.timeIntervalSince1970, 1_799_323_200.25, accuracy: 0.001)
		XCTAssertNil(clock.timeZone)
	}

	func testAcceptanceClockAcceptsWholeSecondInstantWithoutTimeZone() throws {
		let home = try makeHome()
		_ = try writeClock(#"{"schema_version":1,"now":"2027-01-07T12:00:00Z"}"#, in: home)
		let clock = try XCTUnwrap(debugAcceptanceClock(home: home))
		XCTAssertEqual(clock.instant, Date(timeIntervalSince1970: 1_799_323_200))
		XCTAssertNil(clock.timeZone)
	}

	func testAcceptanceHomeWithoutAClockUsesTheWallClock() throws {
		let home = try makeHome()
		XCTAssertNil(try debugAcceptanceClock(home: home))
		try FileManager.default.createDirectory(
			at: home.appendingPathComponent(".agentdeck-acceptance", isDirectory: true),
			withIntermediateDirectories: false
		)
		XCTAssertNil(try debugAcceptanceClock(home: home))
	}

	func testAcceptanceClockRejectsEveryHomeThatIsNotThePhysicalAcceptanceDirectory() throws {
		// A symlink standing in for an acceptance HOME: the target is a valid
		// clock-bearing home, but the path the App was given is not physical.
		let real = try makeHome()
		_ = try writeClock(in: real)
		let link = URL(fileURLWithPath: Self.acceptancePrefix + "xct-link-" + UUID().uuidString)
		try FileManager.default.createSymbolicLink(at: link, withDestinationURL: real)
		addTeardownBlock { try? FileManager.default.removeItem(at: link) }
		assertRejected(link)
		XCTAssertEqual(resolveDebugHome(
			environment: ["AGENTDECK_TEST_HOME": link.path], bundleIdentifier: "com.kitdine.agentdeck.debug"
		), .unsafeHome)

		// A symlinked *ancestor*: the final directory is a genuine owner-private
		// 0700 directory carrying a valid clock, and the prefix matches, so only
		// the physical-path comparison can refuse it.
		let container = try makeHome()
		let nested = container.appendingPathComponent("home", isDirectory: true)
		try FileManager.default.createDirectory(at: nested, withIntermediateDirectories: false)
		try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: nested.path)
		_ = try writeClock(in: nested)
		let ancestorLink = URL(fileURLWithPath: Self.acceptancePrefix + "xct-ancestor-" + UUID().uuidString)
		try FileManager.default.createSymbolicLink(at: ancestorLink, withDestinationURL: container)
		addTeardownBlock { try? FileManager.default.removeItem(at: ancestorLink) }
		XCTAssertNoThrow(try debugAcceptanceClock(home: nested), "the physical nested home itself is valid")
		assertRejected(ancestorLink.appendingPathComponent("home", isDirectory: true))

		// `/tmp` spelling handed straight to the clock reader is never normalized there.
		assertRejected(URL(fileURLWithPath: "/tmp/" + real.path.dropFirst("/private/tmp/".count), isDirectory: true))

		// Another accepted-for-testing prefix with a clock is not an acceptance HOME.
		let xctest = try makeHome(prefix: "/private/tmp/agentdeck-macos-xctest.")
		_ = try writeClock(in: xctest)
		assertRejected(xctest)
		let perf = try makeHome(prefix: "/private/tmp/agentdeck-perf.")
		_ = try writeClock(in: perf)
		assertRejected(perf)
		XCTAssertEqual(
			resolveDebugHome(environment: ["AGENTDECK_TEST_HOME": xctest.path]),
			.isolated(URL(fileURLWithPath: xctest.path, isDirectory: true).standardizedFileURL)
		)
	}

	private enum SharedParentDirectoryError: Error, Equatable {
		case mkdirFailed(Int32)
		case unsafeExistingParent
		case childCreateFailed(Int32)
	}

	/// Ensures `parent` is a real (non-symlink), owner-private (`0o700`) directory
	/// and creates a unique `0o700` child directory inside it via `open(..., O_NOFOLLOW)`
	/// + `fstat` + `mkdirat`.
	///
	/// Teardown registration is scheduled before the first filesystem mutation and
	/// captures the final ownership identity on exit, including after a failure.
	/// Only a `parent` this call created itself (`mkdir` succeeded) is ever `rmdir`ed;
	/// any pre-existing `parent`, safe or not, is left untouched.
	/// Ownership is pinned to the `(st_dev, st_ino)` the creating attempt observed, and
	/// teardown re-checks it with `lstat`: if a concurrent runner removed our empty
	/// `parent` and recreated its own at the same path (mid-setup, or after a failed
	/// child creation left it empty), the identity no longer matches and teardown leaves
	/// that runner's directory alone. A peer can recreate the path in the tiny window
	/// between our `mkdir` and `fstat`; then we would pin the peer's directory, and only
	/// `rmdir`'s refusal to remove a non-empty directory (plus the peer's `ENOENT` retry)
	/// keeps that harmless.
	/// If a concurrent test runner's teardown `rmdir`s an empty `parent` between
	/// validation and `mkdirat` (`ENOENT`), the loop retries cleanly.
	private func makeScopedChildInSharedParent(
		parent: URL,
		childName: String,
		maxAttempts: Int = 4,
		beforeChildCreate: (() -> Void)? = nil
	) throws -> URL {
		let child = parent.appendingPathComponent(childName, isDirectory: true)
		var ownedParent: (dev: dev_t, ino: ino_t)?
		defer {
			addTeardownBlock { [ownedParent] in
				// Path-based removal: `child` carries a directory hint, and a caller (or an
				// occupying regular file) may make the entry a plain file.
				try? FileManager.default.removeItem(atPath: child.path)
				if let owned = ownedParent {
					var current = stat()
					if lstat(parent.path, &current) == 0,
					   (current.st_mode & S_IFMT) == S_IFDIR,
					   current.st_dev == owned.dev,
					   current.st_ino == owned.ino {
						_ = rmdir(parent.path)
					}
				}
			}
		}

		for _ in 0..<maxAttempts {
			let createdParent = mkdir(parent.path, mode_t(0o700)) == 0
			if !createdParent {
				let err = errno
				guard err == EEXIST else {
					throw SharedParentDirectoryError.mkdirFailed(err)
				}
			}

			let parentFD = open(parent.path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
			if parentFD < 0 {
				let err = errno
				if err == ENOENT {
					continue
				}
				if err == ELOOP || err == ENOTDIR {
					throw SharedParentDirectoryError.unsafeExistingParent
				}
				throw SharedParentDirectoryError.mkdirFailed(err)
			}

			var st = stat()
			let statResult = fstat(parentFD, &st)
			let statErr = errno
			if statResult != 0 {
				// `fstat` failed after our own `mkdir` succeeded. Recover the identity by path
				// so teardown can still remove the empty parent this call created; if even
				// `lstat` fails or the entry is not a directory, ownership cannot be shown
				// and nothing is removed.
				if createdParent {
					var byPath = stat()
					if lstat(parent.path, &byPath) == 0, (byPath.st_mode & S_IFMT) == S_IFDIR {
						ownedParent = (dev: byPath.st_dev, ino: byPath.st_ino)
					}
				}
				close(parentFD)
				throw SharedParentDirectoryError.mkdirFailed(statErr)
			}
			if createdParent {
				ownedParent = (dev: st.st_dev, ino: st.st_ino)
			}
			guard (st.st_mode & S_IFMT) == S_IFDIR,
			      st.st_uid == geteuid(),
			      (st.st_mode & 0o7777) == 0o700 else {
				close(parentFD)
				throw SharedParentDirectoryError.unsafeExistingParent
			}

			beforeChildCreate?()

			let childResult = mkdirat(parentFD, childName, mode_t(0o700))
			let childErr = errno
			close(parentFD)
			if childResult == 0 {
				return child
			}
			if childErr == ENOENT {
				continue
			}
			throw SharedParentDirectoryError.childCreateFailed(childErr)
		}

		throw SharedParentDirectoryError.childCreateFailed(ENOENT)
	}

	/// Matches Go's `openAcceptanceHome` and `scripts/run-macos-acceptance-app.sh`:
	/// a slash immediately after the dot (`/private/tmp/agentdeck-menubar-acceptance./...`)
	/// has an empty acceptance-root suffix and must be rejected even when the
	/// subdirectory is a physical 0700 directory carrying a valid clock.
	///
	/// Because `debugAcceptanceClock(home:)` checks for `.agentdeck-acceptance/clock.json`
	/// on disk before checking its hardcoded `/private/tmp/agentdeck-menubar-acceptance.`
	/// prefix (and `standardizedFileURL` only rewrites existing `/private/tmp/...` paths),
	/// exercising the real rejection path without adding test-only hooks to production code
	/// requires a real directory under that literal parent. Real acceptance roots always
	/// have a non-empty suffix after the dot and cannot collide; `makeScopedChildInSharedParent`
	/// isolates each run in a UUID child, enforces owner-private `0o700` permissions,
	/// schedules teardown registration before creation and captures final ownership
	/// on exit. It retries if a concurrent runner removes the empty parent mid-setup.
	func testAcceptanceClockRejectsSlashImmediatelyAfterPrefixDot() throws {
		let dotParent = URL(fileURLWithPath: "/private/tmp/agentdeck-menubar-acceptance.", isDirectory: true)
		let slashHome = try makeScopedChildInSharedParent(
			parent: dotParent,
			childName: "xct-" + UUID().uuidString
		)
		_ = try writeClock(in: slashHome)
		assertRejected(slashHome)
		XCTAssertEqual(resolveDebugHome(environment: ["AGENTDECK_TEST_HOME": slashHome.path]), .unsafeHome)
	}

	func testSharedParentHelperEnforcesOwnerPrivateModeAndRetriesConcurrentParentRemoval() throws {
		let sandbox = try makeHome()

		// Existing parent with loose (0755) permissions must be rejected without
		// deleting the pre-existing directory on teardown.
		let looseParent = sandbox.appendingPathComponent("loose-parent", isDirectory: true)
		try FileManager.default.createDirectory(at: looseParent, withIntermediateDirectories: false)
		try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: looseParent.path)
		XCTAssertThrowsError(try makeScopedChildInSharedParent(parent: looseParent, childName: "child")) { error in
			XCTAssertEqual(error as? SharedParentDirectoryError, .unsafeExistingParent)
		}
		XCTAssertTrue(FileManager.default.fileExists(atPath: looseParent.path))

		// Existing parent that is a symlink to a valid 0700 directory must be rejected.
		let realTarget = sandbox.appendingPathComponent("real-target", isDirectory: true)
		try FileManager.default.createDirectory(at: realTarget, withIntermediateDirectories: false)
		try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: realTarget.path)
		let symlinkParent = sandbox.appendingPathComponent("symlink-parent", isDirectory: true)
		try FileManager.default.createSymbolicLink(at: symlinkParent, withDestinationURL: realTarget)
		XCTAssertThrowsError(try makeScopedChildInSharedParent(parent: symlinkParent, childName: "child")) { error in
			XCTAssertEqual(error as? SharedParentDirectoryError, .unsafeExistingParent)
		}

		// Simulated concurrent teardown rmdir between parent validation and child creation
		// must retry cleanly and recreate both parent and child as 0700.
		let racedParent = sandbox.appendingPathComponent("raced-parent", isDirectory: true)
		XCTAssertEqual(mkdir(racedParent.path, mode_t(0o700)), 0)
		// The first attempt meets EEXIST (the test created it, the helper did not); only the
		// retry's successful `mkdir` makes the helper the owner. So teardown must remove the
		// parent even though ownership was taken in a later round. Registered before the helper
		// call so, in LIFO order, it runs after the helper's own teardown block.
		addTeardownBlock {
			XCTAssertFalse(
				FileManager.default.fileExists(atPath: racedParent.path),
				"teardown must remove a parent created on a retry round"
			)
		}
		var removedOnce = false
		let racedChild = try makeScopedChildInSharedParent(
			parent: racedParent,
			childName: "xct-raced",
			beforeChildCreate: {
				if !removedOnce {
					removedOnce = true
					XCTAssertEqual(rmdir(racedParent.path), 0)
				}
			}
		)
		XCTAssertTrue(removedOnce)
		let childAttrs = try FileManager.default.attributesOfItem(atPath: racedChild.path)
		XCTAssertEqual(childAttrs[.type] as? FileAttributeType, .typeDirectory)
		XCTAssertEqual((childAttrs[.posixPermissions] as? NSNumber)?.intValue, 0o700)

		// A safe pre-existing 0700 parent is not owned by this call, so teardown removes
		// only the child and leaves the (now empty) parent in place. Registered before the
		// helper call so, in LIFO order, it runs after the helper's own teardown block.
		let existingParent = sandbox.appendingPathComponent("existing-safe-parent", isDirectory: true)
		XCTAssertEqual(mkdir(existingParent.path, mode_t(0o700)), 0)
		addTeardownBlock {
			XCTAssertTrue(
				FileManager.default.fileExists(atPath: existingParent.path),
				"teardown must not remove a parent directory it did not create"
			)
		}
		_ = try makeScopedChildInSharedParent(parent: existingParent, childName: "xct-existing")

		// A parent this call created is replaced mid-setup by a concurrent runner (removed
		// while still empty, then recreated at the same path). The retry lands the child in
		// the runner's directory, which teardown must not remove: its identity differs from
		// the one this call created. Registered first, so LIFO runs it after the helper.
		let replacedParent = sandbox.appendingPathComponent("replaced-parent", isDirectory: true)
		addTeardownBlock {
			XCTAssertTrue(
				FileManager.default.fileExists(atPath: replacedParent.path),
				"teardown must not remove a parent another runner recreated at the same path"
			)
		}
		var replacedOnce = false
		_ = try makeScopedChildInSharedParent(
			parent: replacedParent,
			childName: "xct-replaced",
			beforeChildCreate: {
				if !replacedOnce {
					replacedOnce = true
					XCTAssertEqual(rmdir(replacedParent.path), 0)
					XCTAssertEqual(mkdir(replacedParent.path, mode_t(0o700)), 0)
				}
			}
		)
		XCTAssertTrue(replacedOnce)

		// Teardown registered before creation must clean up a freshly created parent
		// even when child creation fails mid-way (LIFO: outer block checks after inner cleanup).
		// The failure comes from a regular file occupying the child's name inside the parent
		// (EEXIST), so neither the failure nor the child cleanup ever names the parent itself;
		// only the ownership-gated rmdir can remove it.
		let failingParent = sandbox.appendingPathComponent("failing-parent", isDirectory: true)
		addTeardownBlock {
			XCTAssertFalse(
				FileManager.default.fileExists(atPath: failingParent.path),
				"teardown must remove parent created before child creation failed"
			)
		}
		XCTAssertThrowsError(try makeScopedChildInSharedParent(
			parent: failingParent,
			childName: "occupied",
			beforeChildCreate: {
				XCTAssertTrue(FileManager.default.createFile(
					atPath: failingParent.appendingPathComponent("occupied").path,
					contents: Data()
				))
			}
		)) { error in
			XCTAssertEqual(error as? SharedParentDirectoryError, .childCreateFailed(EEXIST))
		}
	}

	func testAcceptanceClockRejectsUnsafeHomeAndFileAttributes() throws {
		let loose = try makeHome(mode: 0o755)
		_ = try writeClock(in: loose)
		assertRejected(loose)

		let linkedFile = try makeHome()
		let file = try writeClock(in: linkedFile)
		let extra = linkedFile.appendingPathComponent("second-name")
		try FileManager.default.linkItem(at: file, to: extra)
		assertRejected(linkedFile)

		let symlinkedFile = try makeHome()
		let directory = symlinkedFile.appendingPathComponent(".agentdeck-acceptance", isDirectory: true)
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
		let target = symlinkedFile.appendingPathComponent("elsewhere.json")
		try Data(#"{"schema_version":1,"now":"2027-01-07T12:00:00Z"}"#.utf8).write(to: target)
		try FileManager.default.createSymbolicLink(
			at: directory.appendingPathComponent("clock.json"), withDestinationURL: target
		)
		assertRejected(symlinkedFile)

		let symlinkedDirectory = try makeHome()
		let realDirectory = symlinkedDirectory.appendingPathComponent("real-dir", isDirectory: true)
		try FileManager.default.createDirectory(at: realDirectory, withIntermediateDirectories: false)
		try Data(#"{"schema_version":1,"now":"2027-01-07T12:00:00Z"}"#.utf8)
			.write(to: realDirectory.appendingPathComponent("clock.json"))
		try FileManager.default.createSymbolicLink(
			at: symlinkedDirectory.appendingPathComponent(".agentdeck-acceptance"), withDestinationURL: realDirectory
		)
		assertRejected(symlinkedDirectory)

		let oversize = try makeHome()
		_ = try writeClock(#"{"schema_version":1,"now":"2027-01-07T12:00:00Z","pad":""# + String(repeating: "x", count: 5000) + #""}"#, in: oversize)
		assertRejected(oversize)
	}

	func testAcceptanceClockRejectsMalformedPayloads() throws {
		for json in [
			#"{"schema_version":2,"now":"2027-01-07T12:00:00Z"}"#,
			#"{"schema_version":1,"now":"not-an-instant"}"#,
			#"{"schema_version":1,"now":"2027-01-07T12:00:00Z","time_zone":"Local"}"#,
			#"{"schema_version":1,"now":"2027-01-07T12:00:00Z","time_zone":"Not/AZone"}"#,
			"{",
		] {
			let home = try makeHome()
			_ = try writeClock(json, in: home)
			assertRejected(home)
		}
	}

	func testRealHomeAndForeignPrefixesNeverReachAnAcceptanceClock() {
		for raw in [
			NSHomeDirectory(),
			"/tmp/agentdeck-menubar-acceptance",
			"/private/tmp/agentdeck-menubar-acceptanceX",
			"/private/tmp/agentdeck-menubar-acceptance.",
			"/private/tmp/agentdeck-menubar-acceptance./sub",
			"/tmp/agentdeck-menubar-acceptance.",
			"/tmp/agentdeck-menubar-acceptance./sub",
			"/private/tmp/agentdeck-macos-xctest.",
			"/private/tmp/agentdeck-macos-xctest./sub",
			"/private/tmp/agentdeck-perf.",
			"/private/tmp/agentdeck-perf./sub",
			"/private/tmp/../Users/agentdeck-menubar-acceptance.x",
			"/var/tmp/agentdeck-menubar-acceptance.x",
		] {
			XCTAssertEqual(resolveDebugHome(environment: ["AGENTDECK_TEST_HOME": raw]), .unsafeHome, raw)
		}
	}

	func testDefaultsOnACleanDomainAreTheQuietChoice() {
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())

		XCTAssertTrue(preferences.automaticUpdateEnabled, "absent value keeps the file watching earlier builds ran")
		XCTAssertEqual(preferences.menuBarValue, .cost)
		XCTAssertEqual(preferences.menuBarScope, .allClients)
		XCTAssertEqual(preferences.loginItem, .disabled)
		XCTAssertFalse(preferences.quotaProbeEnabled, "requirements.md clause 1: reading is off by default")
		XCTAssertEqual(preferences.quotaProbeInterval, .fiveMinutes)
	}

	func testPreferencesPersistAcrossARelaunch() {
		let defaults = isolatedDefaults()
		let first = DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())
		first.automaticUpdateEnabled = false
		first.menuBarValue = .tokens
		first.menuBarScope = .followPanel
		first.quotaProbeEnabled = true
		first.quotaProbeInterval = .thirtyMinutes

		let second = DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())
		XCTAssertFalse(second.automaticUpdateEnabled)
		XCTAssertEqual(second.menuBarValue, .tokens)
		XCTAssertEqual(second.menuBarScope, .followPanel)
		XCTAssertTrue(second.quotaProbeEnabled)
		XCTAssertEqual(second.quotaProbeInterval, .thirtyMinutes)
	}

	func testAutomaticUpdatePreferenceNotifiesInBothDirections() {
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		var observed = [Bool]()
		preferences.automaticUpdateDidChange = { observed.append($0) }

		preferences.automaticUpdateEnabled = false
		preferences.automaticUpdateEnabled = true

		XCTAssertEqual(observed, [false, true])
	}

	func testStoredPeriodicRefreshValueCarriesOverIncludingExplicitOff() {
		for stored in [false, true] {
			let defaults = isolatedDefaults()
			defaults.set(stored, forKey: "desktop.periodicRefresh")
			let preferences = DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())
			XCTAssertEqual(preferences.automaticUpdateEnabled, stored)
		}
	}

	func testQuotaProbeIntervalFallsBackToFiveMinutesForAnUnrecognizedStoredValue() {
		let defaults = isolatedDefaults()
		defaults.set(7, forKey: "quota.probeIntervalMinutes")

		let preferences = DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())

		XCTAssertEqual(preferences.quotaProbeInterval, .fiveMinutes)
	}

	func testLoginItemEnableAndDisableAreIdempotent() {
		let registrar = StubLoginItemRegistrar()
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: registrar)

		preferences.setLoginItem(enabled: true)
		preferences.setLoginItem(enabled: true)
		XCTAssertEqual(preferences.loginItem, .enabled)
		XCTAssertEqual(registrar.registerCount, 2)

		preferences.setLoginItem(enabled: false)
		preferences.setLoginItem(enabled: false)
		XCTAssertEqual(preferences.loginItem, .disabled)
		XCTAssertEqual(registrar.unregisterCount, 2)
	}

	func testARefusedLoginItemReportsTheRealStatusRatherThanTheRequestedOne() {
		let registrar = StubLoginItemRegistrar()
		registrar.registerError = CocoaError(.fileWriteNoPermission)
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: registrar)

		preferences.setLoginItem(enabled: true)

		XCTAssertEqual(preferences.loginItem, .refused)
		XCTAssertFalse(preferences.loginItem.isOn, "a refused registration stays visibly off")
	}

	func testAwaitingApprovalIsNotWordedAsAFailure() {
		let registrar = StubLoginItemRegistrar()
		registrar.status = .requiresApproval
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: registrar)

		XCTAssertEqual(preferences.loginItem, .requiresApproval)
		XCTAssertTrue(preferences.loginItem.isOn)
	}
}
