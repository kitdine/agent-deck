import CoreServices
import Darwin
import ServiceManagement
import SQLite3
import XCTest
@testable import AgentDeck
@testable import AgentDeckShared

@MainActor
final class DesktopPreferencesTests: XCTestCase {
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

	private func sourceRefreshRun(publication: String, under folder: URL = FileManager.default.temporaryDirectory) throws -> SourceRefreshRun {
		try SourceRefreshRun(publication: SourceRefreshRun.publication(publication),
			preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), under: folder)
	}

	/// Real file events through the assembly the App starts. The hosted App keeps
	/// its own automatic refresh off. OpenCode's part is a real database with a
	/// connection that stays open. The totals of refreshes and of direct quota
	/// requests must be exact after every step, from the first to the last.
	func testOpenCodeAutomaticSourceRefresh() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let transcript = run.home.appendingPathComponent(".claude/projects/project/session.jsonl")
		let otherProject = run.home.appendingPathComponent(".claude/projects/other/session.jsonl")
		let file = run.home.appendingPathComponent(".local/share/opencode/opencode.db")
		let moved = run.home.appendingPathComponent("moved"), spare = run.home.appendingPathComponent("spare.db")
		// Every client has its folder, so the home itself is not watched, and
		// OpenCode's folder has a stream of its own.
		for folder in [".codex/sessions", ".t3/userdata/providers", ".claude/projects/other"] { try run.makeFolder(folder) }
		run.marked = [".claude", ".local/share"].map { run.home.appendingPathComponent($0) }
		try run.make(transcript)
		try HeldDatabase(spare).close()
		let database = try HeldDatabase(file)
		defer { database.close() }
		try await run.start()

		try await run.change("Claude write", of: [transcript]) { try run.append(transcript) }
		try await run.change("Claude replacement", of: [transcript]) { try run.replace(transcript) }
		try await run.change("Claude move", of: [otherProject]) { try run.move(transcript, to: otherProject) }
		try await run.change("Claude return", of: [transcript]) { try run.move(otherProject, to: transcript) }

		// Commits that only the log holds, of a connection that stays open: to a
		// growing log, to one that starts again in place, and to an emptied one.
		for what in ["a commit", "the next commit"] {
			try await run.change(what, of: [database.log]) { try database.commit() }
		}
		try await run.change("a checkpoint", of: database.files) { try database.execute("PRAGMA wal_checkpoint(PASSIVE)") }
		try await run.change("a commit from the start of the log", of: [database.log]) { try database.commit(grows: false) }
		try await run.change("an emptied log", of: database.files) { try database.execute("PRAGMA wal_checkpoint(TRUNCATE)") }
		try await run.change("a commit to the emptied log", of: [database.log]) { try database.commit() }

		// The last connection removes the log and the next one makes another. The
		// database itself is replaced, and then written in place as by a copy.
		try await run.change("a new connection", of: database.files) {
			database.close()
			try database.open()
		}
		try await run.change("a commit to the new log", of: [database.log]) { try database.commit() }
		try await run.change("a replaced database", of: database.files) {
			database.close()
			try run.move(spare, to: file)
			try database.open()
		}
		try await run.change("a commit to the replaced database", of: [database.log]) { try database.commit() }
		try await run.change("a restored database", of: database.files) {
			database.close()
			try Data(contentsOf: file).write(to: file)
			try database.open()
		}
		try await run.change("a commit to the restored database", of: [database.log]) { try database.commit() }
		try await run.changeQuotaSettings()

		// Until 30 seconds after a start, all changes share one later refresh.
		let timers = run.clock.timers
		try await run.refresh("the first write") { try database.commit() }
		for _ in 0..<2 {
			try database.commit()
			try run.append(transcript)
			try await run.drain()
		}
		XCTAssertEqual(run.clock.timers, timers + 1, "later changes must not add or move a timer")
		XCTAssertEqual(run.clock.remaining, .seconds(30))
		XCTAssertNil(run.clock.advance(29))
		XCTAssertEqual(run.clock.remaining, .seconds(1))
		XCTAssertEqual(run.host.calls, run.refreshes + 1)
		await run.clock.advance(1)?.value
		run.refreshes += 2
		await run.passSpacing()
		run.assertTotals("writes within the spacing")

		// Changes during a running refresh leave one follow-up.
		let running = XCTestExpectation(description: "a refresh that stays running")
		run.host.holds = true
		run.host.onStart = { running.fulfill() }
		try database.commit()
		try await run.log.reach(running, in: "a commit")
		run.host.onStart = nil
		try database.commit()
		try run.append(transcript)
		try await run.drain()
		XCTAssertEqual(run.host.calls, run.refreshes + 1)
		XCTAssertNil(run.clock.remaining)
		try await run.refresh("the end of the running refresh") { run.host.release() }
		XCTAssertEqual(run.host.calls, run.refreshes + 1)
		XCTAssertEqual(run.clock.remaining, .seconds(30))
		run.refreshes += 2
		await run.passSpacing()
		run.assertTotals("writes during a refresh")

		// Turning updates off forgets the pending request. The same changes then
		// start nothing, although another listener sees each of them.
		try await run.refresh("the last commit before updates are off") { try database.commit() }
		run.refreshes += 1
		try database.commit()
		try await run.drain()
		XCTAssertEqual(run.clock.remaining, .seconds(30))
		run.preferences.automaticUpdateEnabled = false
		run.assertTotals("updates off")
		run.log.forget()
		let listener = DesktopSourceChangeMonitor(home: run.home) {}
		let seen = SourceEventLog(listener)
		XCTAssertTrue(listener.start())
		defer { listener.stop() }
		func assertSeen(_ what: String, of file: URL, _ edit: () throws -> Void) async throws {
			seen.forget()
			try edit()
			try await run.drain(seen)
			XCTAssertGreaterThan(seen.callbacks(naming: [file]), 0, "\(what) of \(file.lastPathComponent)")
		}
		try await assertSeen("write", of: transcript) { try run.append(transcript) }
		try await assertSeen("replacement", of: transcript) { try run.replace(transcript) }
		try await assertSeen("removal", of: transcript) { try run.move(transcript, to: moved) }
		try await assertSeen("return", of: transcript) { try run.move(moved, to: transcript) }
		try await assertSeen("commit", of: database.log) { try database.commit() }
		try await assertSeen("removal", of: file) {
			database.close()
			try run.move(file, to: moved)
		}
		try await assertSeen("return", of: file) {
			try run.move(moved, to: file)
			try database.open()
		}
		try await assertSeen("commit after the return", of: database.log) { try database.commit() }
		XCTAssertNil(run.clock.advance(60))
		XCTAssertTrue(run.log.isEmpty)
		run.assertTotals("changes while updates are off")

		// Turning them on asks for one refresh, and changes count again.
		try await run.refresh("updates on") { run.preferences.automaticUpdateEnabled = true }
		run.refreshes += 1
		await run.passSpacing()
		run.assertTotals("updates on")
		try await run.change("a commit after updates are on", of: [database.log]) { try database.commit() }

		// The empty database goes away. The published file says so, leaves out the
		// zero that is no longer confirmed, and keeps the other usage.
		func today(_ client: String, in snapshot: AppGroupDesktopSnapshotV1) -> Int64? {
			snapshot.usage.presentation.scopes.first { $0.client == client }?
				.periods.items.first { $0.period == "today" }?.totals.tokens
		}
		let before = try run.store.read()
		XCTAssertFalse(before.partial)
		XCTAssertEqual(today("opencode", in: before), 0)
		let missing = try SourceRefreshRun.publication("missing")
		try await run.change("database removal", of: database.files) {
			run.host.publication = missing
			database.close()
			try run.move(file, to: moved)
		}
		let after = try run.store.read()
		XCTAssertTrue(after.partial)
		XCTAssertNil(today("opencode", in: after))
		XCTAssertFalse(after.usage.presentation.clientSubtotals.items.contains { $0.client == "opencode" })
		for client in ["all", "codex"] {
			XCTAssertEqual(today(client, in: before), 28)
			XCTAssertEqual(today(client, in: after), 28)
		}

		// Anything that came late would show here.
		try await run.drain()
		run.assertTotals("the whole run")
	}

	/// The helper follows links to OpenCode's database, and so do the events. The
	/// other clients keep their own, also where OpenCode's folder leads to the home.
	func testOpenCodeLinkedSourceRefresh() async throws {
		let standard = "home/.local/share/opencode/opencode.db"
		let layouts: [(what: String, links: [(link: String, target: String)], database: String)] = [
			("linked folder", [("home/.local/share/opencode", "data/opencode")], "data/opencode/opencode.db"),
			("database under another name", [(standard, "data/store.sqlite")], "data/store.sqlite"),
			("parent that leads to the home", [("home/.local/share", "home")], "home/opencode/opencode.db"),
			("linked folder with a linked database", [("home/.local/share/opencode", "data/opencode"),
				("data/opencode/opencode.db", "data/disk/store.sqlite")], "data/disk/store.sqlite"),
		]
		for layout in layouts {
			let run = try sourceRefreshRun(publication: "zero")
			defer { run.stop() }
			let file = run.root.appendingPathComponent(layout.database)
			let transcript = run.home.appendingPathComponent(".claude/projects/project/session.jsonl")
			try run.make(transcript)
			try HeldDatabase(file).close()
			for (link, target) in layout.links {
				try run.link(run.root.appendingPathComponent(link), to: run.root.appendingPathComponent(target))
			}
			if layout.database.hasPrefix("data/") { run.marked.append(file.deletingLastPathComponent()) }
			// OpenCode opens the standard path. Its log is beside the database.
			let database = try HeldDatabase(file, openedAs: run.root.appendingPathComponent(standard))
			defer { database.close() }
			try await run.start()

			try await run.change("\(layout.what): a commit", of: [database.log]) { try database.commit() }
			try await run.change("\(layout.what): a new connection", of: database.files) {
				database.close()
				try database.open()
			}
			try await run.change("\(layout.what): a commit to the new log", of: [database.log]) { try database.commit() }
			try await run.change("\(layout.what): Claude write", of: [transcript]) { try run.append(transcript) }
			try await run.changeQuotaSettings()
			try await run.change("\(layout.what): database removal", of: database.files) {
				database.close()
				try run.move(file, to: run.home.appendingPathComponent("moved"))
			}
			try await run.drain()
			run.assertTotals(layout.what)
		}
	}

	/// OpenCode starts for the first time while the App watches.
	func testOpenCodeFirstStartWhileWatching() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		try await run.start()
		let file = run.home.appendingPathComponent(".local/share/opencode/opencode.db")
		var database: HeldDatabase?
		defer { database?.close() }
		try await run.change("the first start", of: HeldDatabase.files(of: file)) { database = try HeldDatabase(file) }
		let opened = try XCTUnwrap(database)
		for what in ["the first commit", "the second commit"] {
			try await run.change(what, of: [opened.log]) { try opened.commit() }
		}
	}

	/// There is no database when the App starts to watch. Then the standard place
	/// becomes a link to one elsewhere, and later to another one. Each time its
	/// further changes count, and those of a database without a link do not.
	func testOpenCodeLinkWhileWatching() async throws {
		let layouts = [
			(what: "database link", made: "home/.local/share/opencode", link: "home/.local/share/opencode/opencode.db", target: "opencode.db"),
			(what: "folder link", made: "home/.local/share", link: "home/.local/share/opencode", target: ""),
			(what: "database link in a new folder", made: "home", link: "home/.local/share/opencode/opencode.db", target: "opencode.db"),
		]
		for layout in layouts {
			let run = try sourceRefreshRun(publication: "zero")
			defer { run.stop() }
			let link = run.root.appendingPathComponent(layout.link)
			func place(_ name: String) -> URL { run.root.appendingPathComponent(name) }
			func target(_ name: String) -> URL { layout.target.isEmpty ? place(name) : place(name).appendingPathComponent(layout.target) }
			try FileManager.default.createDirectory(at: place(layout.made), withIntermediateDirectories: true)
			let first = try HeldDatabase(place("first/opencode.db")), second = try HeldDatabase(place("second/opencode.db"))
			defer {
				first.close()
				second.close()
			}
			try await run.start()

			try await run.assertNothing("\(layout.what): a commit before the link") { try first.commit() }
			try await run.change("\(layout.what): the link", of: [link]) { try run.link(link, to: target("first")) }
			run.marked = [run.home, place("first")]
			for what in ["a commit behind the link", "the next commit"] {
				try await run.change("\(layout.what): \(what)", of: [first.log]) { try first.commit() }
			}
			try await run.assertNothing("\(layout.what): a commit to the other database") { try second.commit() }

			run.marked = [run.home]
			try await run.change("\(layout.what): the link leads to the other one", of: [link]) {
				let staged = run.home.appendingPathComponent("staged")
				try run.link(staged, to: target("second"))
				try run.move(staged, to: link)
			}
			run.marked = [run.home, place("second")]
			try await run.assertNothing("\(layout.what): a commit to the first database") { try first.commit() }
			try await run.change("\(layout.what): a commit to the second database", of: [second.log]) { try second.commit() }
			try await run.change("\(layout.what): a new connection", of: second.files) {
				second.close()
				try second.open()
			}
			try await run.change("\(layout.what): a commit to its new log", of: [second.log]) { try second.commit() }
		}
	}

	/// The standard folder is a link, and in the folder behind it the database is a
	/// link as well. Both are followed, and each can lead elsewhere later.
	func testOpenCodeFolderLinkToDatabaseLinkWhileWatching() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		func place(_ name: String) -> URL { run.root.appendingPathComponent(name) }
		let folder = run.home.appendingPathComponent(".local/share/opencode"), standard = folder.appendingPathComponent("opencode.db")
		let one = place("one/opencode.db"), two = place("two/opencode.db")
		let files = ["first", "second", "third"].map { place($0 + "/store.sqlite") }
		var first = try HeldDatabase(files[0])
		let second = try HeldDatabase(files[1]), third = try HeldDatabase(files[2])
		defer { for database in [first, second, third] { database.close() } }
		try run.link(one, to: files[0])
		try run.link(two, to: files[2])
		func assertLinks(to folderTarget: URL, _ database: HeldDatabase) {
			let manager = FileManager.default
			XCTAssertEqual(try manager.destinationOfSymbolicLink(atPath: folder.path), folderTarget.deletingLastPathComponent().path)
			XCTAssertEqual(try manager.destinationOfSymbolicLink(atPath: standard.path) + "-wal", database.log.path)
			XCTAssertEqual(OpenCodeEventSource(home: run.home.path).log, database.log.path)
		}
		try await run.start()

		try await run.assertNothing("a commit before the folder link") { try first.commit() }
		try await run.change("the folder link", of: [folder]) { try run.link(folder, to: place("one")) }
		assertLinks(to: one, first)
		run.marked = [run.home, place("one")]
		for what in ["a commit behind both links", "the next commit"] {
			try await run.change(what, of: [first.log]) { try first.commit() }
		}
		try await run.change("a new connection by the standard path", of: first.files) {
			first.close()
			first = try HeldDatabase(files[0], openedAs: standard)
		}
		try await run.change("a commit to its new log", of: [first.log]) { try first.commit() }
		try await run.assertNothing("commits to the other databases") {
			try second.commit()
			try third.commit()
		}

		try await run.changeOnce("the database link leads to the second one") { try run.relink(one, to: files[1]) }
		assertLinks(to: one, second)
		try await run.assertNothing("a commit to the first database") { try first.commit() }
		try await run.change("a commit to the second database", of: [second.log]) { try second.commit() }

		run.marked = [run.home]
		try await run.changeOnce("the folder link leads to the other folder") { try run.relink(folder, to: place("two")) }
		assertLinks(to: two, third)
		run.marked = [run.home, place("two")]
		try await run.assertNothing("a commit to the second database, which is left") { try second.commit() }
		try await run.change("a commit to the third database", of: [third.log]) { try third.commit() }
		try await run.change("a new connection to it", of: third.files) {
			third.close()
			try third.open()
		}
		try await run.change("a commit to the third database's new log", of: [third.log]) { try third.commit() }
	}

	/// Every other client has its folder, and OpenCode never ran, so that ~/.local is
	/// missing. OpenCode's stream then watches the home above those folders, and the
	/// system reports each event in them to both streams. It counts once.
	func testEventsReportedToBothStreamsCountOnce() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let claude = run.home.appendingPathComponent(".claude")
		let transcript = claude.appendingPathComponent("projects/project/session.jsonl")
		for folder in [".codex/sessions", ".t3/userdata/providers"] { try run.makeFolder(folder) }
		try run.make(transcript)
		let session = try HeldTranscript(.codex, in: run.home)
		defer { session.close() }
		// The marker in the home proves that it is watched: no other stream reports it.
		run.marked = [run.home, claude]
		try await run.start()

		for _ in 0..<3 { try await run.changeQuotaSettings() }
		for what in ["Claude write", "the next Claude write"] {
			try await run.changeOnce(what) { try run.append(transcript) }
		}
		try await run.changeOnce("Claude replacement") { try run.replace(transcript) }
		try await run.changeOnce("a held Codex write") { try session.write() }
		try await run.assertNothing("closing the Codex session") { session.close() }

		// With OpenCode's first start its stream moves to its own folder.
		let file = run.home.appendingPathComponent(".local/share/opencode/opencode.db")
		var database: HeldDatabase?
		defer { database?.close() }
		run.marked = [claude, run.home.appendingPathComponent(".local/share")]
		try await run.changeOnce("OpenCode's first start") { database = try HeldDatabase(file) }
		let opened = try XCTUnwrap(database)
		try await run.change("the first commit", of: [opened.log]) { try opened.commit() }
		try await run.changeQuotaSettings()
		try await run.changeOnce("Claude write after that") { try run.append(transcript) }
		try await run.drain()
		run.assertTotals("the whole run")
	}

	/// OpenCode's stream watches the home, and a link leads from there to a database
	/// in another client's folder, which the other stream watches too. The database
	/// has no connection and no log, so that each of these changes is one event.
	func testDatabaseThatBothStreamsWatchCountsOnce() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let claude = run.home.appendingPathComponent(".claude")
		let file = claude.appendingPathComponent("opencode.db"), moved = run.home.appendingPathComponent("moved")
		for folder in [".codex/sessions", ".t3/userdata/providers", ".claude/projects"] { try run.makeFolder(folder) }
		try run.make(file)
		try run.link(run.home.appendingPathComponent(".local/share"), to: run.home)
		try run.link(run.home.appendingPathComponent("opencode/opencode.db"), to: file)
		run.marked = [run.home, claude]
		try await run.start()
		try await run.changeOnce("a write in place") { try run.append(file) }
		try await run.changeOnce("removal") { try run.move(file, to: moved) }
		try await run.changeOnce("return") { try run.move(moved, to: file) }
		try await run.changeQuotaSettings()
		try await run.drain()
		run.assertTotals("the whole run")
	}

	/// Codex keeps the file of a session open while the session lasts, and Claude
	/// may. Each write then counts as it happens and not again when the file is
	/// closed. A write that closes the file at once shows both in the file's own watch
	/// and in the events of its folder, and counts once as well.
	func testHeldTranscriptWritesCountOnce() async throws {
		for client in HeldTranscript.Client.allCases {
			let run = try sourceRefreshRun(publication: "zero")
			defer { run.stop() }
			// The session is older than the App's watching, and no event tells of it.
			let session = try HeldTranscript(client, in: run.home)
			defer { session.close() }
			try await run.start()
			await run.assertWatched([session], "\(client): at the start")
			for what in ["a held write", "the next held write"] {
				try await run.changeOnce("\(client): \(what)") { try session.write() }
			}
			try await run.assertNothing("\(client): closing the file") { session.close() }
			try await run.changeOnce("\(client): a write that closes the file") {
				try session.open()
				try session.write()
				session.close()
			}
			try session.open()
			try await run.changeOnce("\(client): a write after opening it again") { try session.write() }

			// Until 30 seconds after a start, all writes share one later refresh.
			let timers = run.clock.timers
			try await run.refresh("\(client): the first of several writes") { try session.write() }
			for _ in 0..<3 {
				try session.write()
				try await run.drain()
			}
			XCTAssertEqual(run.clock.timers, timers + 1)
			XCTAssertEqual(run.clock.remaining, .seconds(30))
			XCTAssertEqual(run.host.calls, run.refreshes + 1)
			await run.clock.advance(30)?.value
			run.refreshes += 2
			await run.passSpacing()
			run.assertTotals("\(client): writes within the spacing")

			// Turning updates off lets go of the files.
			run.preferences.automaticUpdateEnabled = false
			await run.assertWatched([], "\(client): updates off")
			try session.write()
			try await run.refresh("\(client): updates on") { run.preferences.automaticUpdateEnabled = true }
			run.refreshes += 1
			await run.passSpacing()
			run.assertTotals("\(client): updates on")
			try await run.changeOnce("\(client): a held write after updates are on") { try session.write() }
			run.automatic.stop()
			await run.assertWatched([], "\(client): the App ends")
		}
	}

	/// Sessions that start while the App watches are followed from their first
	/// event on, also in a new folder. A rollout that Codex compresses is let go, and
	/// a file that takes the place of another one is followed instead of it. For the
	/// place of the home see testClaudeRemovalInAutomaticSourceRefresh.
	func testNewAndReplacedTranscriptsAreFollowed() async throws {
		let run = try sourceRefreshRun(publication: "zero", under: URL(fileURLWithPath: "/Library/Caches"))
		defer { run.stop() }
		let old = try HeldTranscript(.codex, in: run.home)
		defer { old.close() }
		try await run.start()
		var sessions = [old]
		defer { for session in sessions { session.close() } }
		for client in HeldTranscript.Client.allCases {
			try await run.begin("\(client): a new session in a new folder") {
				try sessions.append(HeldTranscript(client, in: run.home, day: 9))
				return sessions[sessions.count - 1]
			}
			for what in ["its next write", "the one after that"] {
				try await run.changeOnce("\(client): \(what)") { try sessions[sessions.count - 1].write() }
			}
		}
		try await run.changeOnce("a write to the older session") { try old.write() }
		await run.assertWatched(sessions, "all sessions")

		try await run.assertNothing("the older session ends") { old.close() }
		try await run.compress("the older rollout is compressed", old)
		await run.assertWatched(Array(sessions.dropFirst()), "without the compressed one")

		let claude = sessions[2]
		try await run.changeOnce("another file takes the place of the session's") {
			claude.close()
			try run.replace(claude.file)
			try claude.open()
		}
		try await run.changeOnce("a held write to that file") { try claude.write() }
		await run.assertWatched(Array(sessions.dropFirst()), "each file once")
	}

	/// A session file that leaves the client's folder, alone or with its folder, or
	/// that is deleted, is let go although its writer keeps it open. What is written
	/// there then is no concern of the App, until the file returns. For the place of
	/// the home see testClaudeRemovalInAutomaticSourceRefresh.
	func testMovedAndDeletedTranscriptsAreLetGo() async throws {
		let run = try sourceRefreshRun(publication: "zero", under: URL(fileURLWithPath: "/Library/Caches"))
		defer { run.stop() }
		let session = try HeldTranscript(.claude, in: run.home)
		defer { session.close() }
		let moved = run.home.appendingPathComponent("moved")
		try await run.start()
		try await run.changeOnce("a held write") { try session.write() }
		for (what, file) in [("the file", session.file), ("its folder", session.file.deletingLastPathComponent())] {
			try await run.changeOnce("\(what) leaves") { try run.move(file, to: moved) }
			await run.assertWatched([], "\(what) left")
			try await run.assertNothing("a write after \(what) left") { try session.write() }
			try await run.changeOnce("\(what) returns") { try run.move(moved, to: file) }
			await run.assertWatched([session], "\(what) returned")
			try await run.changeOnce("a held write after \(what) returned") { try session.write() }
		}
		try await run.changeOnce("deletion") { try FileManager.default.removeItem(at: session.file) }
		await run.assertWatched([], "deletion")
		try await run.assertNothing("a write to the deleted file") { try session.write() }
	}

	/// The helper reads a client's folder of sessions also where it is a link, or lies
	/// behind one. What happens there counts as in the folder itself, and the link can
	/// lead elsewhere while the App watches.
	func testLinkedTranscriptFoldersAreFollowed() async throws {
		let layouts: [(client: HeldTranscript.Client, link: String, canChange: Bool)] = [
			(.codex, ".codex/sessions", true), (.claude, ".claude/projects", true), (.codex, ".codex", false),
		]
		for (client, name, canChange) in layouts {
			let run = try sourceRefreshRun(publication: "zero")
			defer { run.stop() }
			let what = "\(client), \(name)", link = run.home.appendingPathComponent(name)
			func place(_ home: String) -> URL { run.root.appendingPathComponent(home) }
			func target(_ home: String) -> URL { place(home).appendingPathComponent(name) }
			let first = try HeldTranscript(client, in: place("first")), second = try HeldTranscript(client, in: place("second"))
			var sessions = [first, second]
			defer { for session in sessions { session.close() } }
			try run.link(link, to: target("first"))
			run.marked.append(place("first").appendingPathComponent(client.folder))
			try await run.start()

			await run.assertWatched([first], "\(what): at the start")
			try await run.changeOnce("\(what): a held write") { try first.write() }
			try await run.begin("\(what): a new session in a new folder") {
				try sessions.append(HeldTranscript(client, in: run.home, day: 9))
				return sessions[2]
			}
			await run.assertWatched([first, sessions[2]], "\(what): the new session")
			for step in ["its next write", "the one after that"] {
				try await run.changeOnce("\(what): \(step)") { try sessions[2].write() }
			}
			try await run.assertNothing("\(what): the new session ends") { sessions[2].close() }
			try await run.assertNothing("\(what): a write where no link leads") { try second.write() }
			try await run.changeQuotaSettings()
			guard canChange else { continue }

			run.marked = [run.home]
			try await run.changeOnce("\(what): the link leads elsewhere") { try run.relink(link, to: target("second")) }
			run.marked = [run.home, target("second")]
			await run.assertWatched([second], "\(what): elsewhere")
			try await run.assertNothing("\(what): a write to what is left") { try first.write() }
			try await run.changeOnce("\(what): a held write there") { try second.write() }
			try await run.begin("\(what): a new session there") {
				try sessions.append(HeldTranscript(client, in: run.home, day: 10))
				return sessions[3]
			}
			try await run.changeOnce("\(what): its next write") { try sessions[3].write() }

			// The link can come before the folder that it leads to. The folder then appears
			// in one step, and no event names the session in it.
			try sessions.append(HeldTranscript(client, in: place("staged")))
			try FileManager.default.createDirectory(at: target("third").deletingLastPathComponent(), withIntermediateDirectories: true)
			run.marked = [run.home]
			try await run.changeOnce("\(what): the link leads nowhere") { try run.relink(link, to: target("third")) }
			await run.assertWatched([], "\(what): nowhere")
			try await run.changeOnce("\(what): the folder appears with a session") { try run.move(target("staged"), to: target("third")) }
			sessions[4].place = sessions[4].place.replacingOccurrences(of: "/staged/", with: "/third/")
			run.marked = [run.home, target("third")]
			await run.assertWatched([sessions[4]], "\(what): the folder appeared")
			try await run.changeOnce("\(what): a held write in it") { try sessions[4].write() }
		}
	}

	/// OpenCode never ran, so that its stream watches the home and with it the folder
	/// that the link leads to. Codex's archive is a link as well. Each change counts
	/// once, and an archived rollout is not watched any more.
	func testLinkedTranscriptFoldersInTheHomeCountOnce() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		for folder in [".claude/projects", ".t3/userdata/providers", "store/sessions", "store/archive"] { try run.makeFolder(folder) }
		let sessions = run.home.appendingPathComponent(".codex/sessions"), archive = run.home.appendingPathComponent(".codex/archived_sessions")
		try run.link(sessions, to: run.home.appendingPathComponent("store/sessions"))
		try run.link(archive, to: run.home.appendingPathComponent("store/archive"))
		let session = try HeldTranscript(.codex, in: run.home)
		defer { session.close() }
		run.marked = [run.home, run.home.appendingPathComponent(".codex")]
		try await run.start()
		try await run.changeOnce("a held write") { try session.write() }
		try await run.assertNothing("the session ends") { session.close() }
		try await run.changeOnce("a write that closes the file") {
			try session.open()
			try session.write()
			session.close()
		}
		let archived = archive.appendingPathComponent(session.file.lastPathComponent)
		let kept = run.home.appendingPathComponent("store/archive").appendingPathComponent(session.file.lastPathComponent)
		try await run.change("the rollout is archived", of: [URL(fileURLWithPath: session.place), kept]) {
			try run.move(session.file, to: archived)
		}
		await run.assertWatched([], "the archived rollout")
		let compressed = URL(fileURLWithPath: kept.path + ".zst")
		try await run.change("it is compressed", of: [kept, compressed]) {
			try run.make(compressed)
			try FileManager.default.removeItem(at: archived)
		}
		try await run.changeQuotaSettings()
		try await run.drain()
		run.assertTotals("the whole run")
	}

	/// Links can lead the folder of one client into that of the other, and the helper
	/// reads both. Each client keeps its own share of the watches: many new sessions of
	/// one do not push out a session of the other.
	func testNestedTranscriptFoldersKeepTheirShares() async throws {
		for (outer, inner) in [(HeldTranscript.Client.codex, HeldTranscript.Client.claude), (.claude, .codex)] {
			let run = try sourceRefreshRun(publication: "zero")
			defer { run.stop() }
			let store = run.root.appendingPathComponent("store"), place = store.appendingPathComponent("inner")
			try FileManager.default.createDirectory(at: place, withIntermediateDirectories: true)
			try run.link(run.home.appendingPathComponent(outer.folder), to: store)
			try run.link(run.home.appendingPathComponent(inner.folder), to: place)
			var around = try [HeldTranscript(outer, in: run.home)], within = try [HeldTranscript(inner, in: run.home)]
			defer { for session in around + within { session.close() } }
			run.marked = [run.home, store]
			try await run.start()
			await run.assertWatched(around + within, "\(outer) around \(inner): at the start")

			try await run.changeMany("\(outer): many new sessions around") {
				for number in 1...16 { try around.append(HeldTranscript(outer, in: run.home, number: number)) }
			}
			await run.assertWatched(Array(around.suffix(16)) + within, "\(inner): the older session within stays")
			try await run.changeOnce("\(inner): a held write to it") { try within[0].write() }

			try await run.changeMany("\(inner): many new sessions within") {
				for number in 1...16 { try within.append(HeldTranscript(inner, in: run.home, number: number)) }
			}
			await run.assertWatched(Array(around.suffix(16)) + Array(within.suffix(16)), "\(outer): the sessions around stay")
			try await run.changeOnce("\(outer): a held write to the oldest of them") { try around[1].write() }
			try await run.changeOnce("\(inner): a held write to the latest within") { try within[16].write() }
			try await run.assertNothing("\(outer) around \(inner): the end of both") {
				around[1].close()
				within[16].close()
			}

			// The same holds for the survey, which finds the files without any event.
			try await run.refresh("updates off and on") {
				run.preferences.automaticUpdateEnabled = false
				run.preferences.automaticUpdateEnabled = true
			}
			run.refreshes += 1
			await run.passSpacing()
			run.assertTotals("\(outer) around \(inner): updates off and on")
			await run.assertWatched(Array(around.suffix(16)) + Array(within.suffix(16)), "\(outer) around \(inner): found again")
		}
	}

	/// When both links lead to one folder, no path tells the clients apart, and it has
	/// the share of both.
	func testTranscriptFoldersCanBeOne() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let store = run.root.appendingPathComponent("store")
		try FileManager.default.createDirectory(at: store, withIntermediateDirectories: true)
		for client in HeldTranscript.Client.allCases { try run.link(run.home.appendingPathComponent(client.folder), to: store) }
		var sessions = [HeldTranscript]()
		defer { for session in sessions { session.close() } }
		for number in 0..<20 { try sessions.append(HeldTranscript(.codex, in: run.home, number: number, age: 1000 - number)) }
		for number in 0..<5 { try sessions.append(HeldTranscript(.claude, in: run.home, number: number, age: 2000)) }
		run.marked = [run.home, store]
		try await run.start()
		await run.assertWatched(sessions, "one folder")
		for number in [0, 24] { try await run.changeOnce("a held write in it") { try sessions[number].write() } }
	}

	/// Codex's archive lies within Claude's folder. Each client knows the files there by
	/// its own rules, and only Codex compresses them. None of them is watched.
	func testArchiveWithinAnotherFolderCounts() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let store = run.root.appendingPathComponent("store"), archive = store.appendingPathComponent("archive")
		try FileManager.default.createDirectory(at: archive, withIntermediateDirectories: true)
		try run.makeFolder(HeldTranscript.Client.codex.folder)
		try run.link(run.home.appendingPathComponent(HeldTranscript.Client.claude.folder), to: store)
		try run.link(run.home.appendingPathComponent(".codex/archived_sessions"), to: archive)
		let session = try HeldTranscript(.claude, in: run.home)
		defer { session.close() }
		run.marked = [run.home, store]
		try await run.start()
		let rollout = archive.appendingPathComponent("rollout-2026-12-08T12-00-00-archived.jsonl")
		let compressed = URL(fileURLWithPath: rollout.path + ".zst")
		try await run.change("an archived rollout", of: [rollout]) { try run.make(rollout) }
		try await run.change("a compressed one", of: [compressed]) { try run.make(compressed) }
		await run.assertWatched([session], "without the archive")
		try await run.changeOnce("a held write beside it") { try session.write() }
	}

	/// However many sessions there are, the files of only the latest are open, for
	/// each client. A session beyond that counts when its file is closed, and is
	/// then among the latest itself.
	func testWatchedTranscriptsHaveALimit() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		var codex = [HeldTranscript](), claude = [HeldTranscript]()
		defer { for session in codex + claude { session.close() } }
		for number in 0..<40 {
			try codex.append(HeldTranscript(.codex, in: run.home, number: number, age: 1000 - number))
			if number < 16 { try claude.append(HeldTranscript(.claude, in: run.home, number: number, age: 5000)) }
		}
		try await run.start()
		await run.assertWatched(Array(codex.suffix(16)) + claude, "at the start")

		try await run.changeOnce("a held write to the latest session") { try codex[39].write() }
		try await run.changeOnce("a held write to a session of the other client") { try claude[0].write() }
		try await run.assertNothing("a held write beyond the limit") { try codex[0].write() }
		try await run.changeOnce("the end of that session") { codex[0].close() }
		await run.assertWatched(Array(codex.suffix(15)) + [codex[0]] + claude, "with that session")
		try codex[0].open()
		try await run.changeOnce("its next held write") { try codex[0].write() }

		// Many sessions at once may come in several callbacks. A watch that gives way
		// closes its file only after the callback, and until then no other is opened for
		// it: both clients together never have more than these files open.
		let monitor = run.automatic.monitor, log = monitor.onEvents
		monitor.onEvents = { paths, flags in
			run.mostWatchedFiles = max(run.mostWatchedFiles, run.watchedFiles().count)
			log?(paths, flags)
		}
		try await run.changeMany("many new sessions") {
			for number in 40..<80 { try codex.append(HeldTranscript(.codex, in: run.home, number: number)) }
		}
		monitor.onEvents = log
		XCTAssertGreaterThan(run.mostWatchedFiles, 0)
		XCTAssertLessThanOrEqual(run.mostWatchedFiles, 2 * 16)
		await run.assertWatched(Array(codex.suffix(16)) + claude, "after many new sessions")
		try await run.changeOnce("a held write to the newest session") { try codex[79].write() }

		// The files of the earlier watches may still be open when updates are on again.
		try await run.refresh("updates off and on at once") {
			run.preferences.automaticUpdateEnabled = false
			run.preferences.automaticUpdateEnabled = true
		}
		run.refreshes += 1
		await run.passSpacing()
		run.assertTotals("updates off and on at once")
		await run.assertWatched(Array(codex.suffix(16)) + claude, "updates off and on at once")
		run.automatic.stop()
		await run.assertWatched([], "the App ends")
	}

	/// A session that gives way to later ones is still open in its client. Closing it
	/// is no news then, unless it was written to since its last report.
	func testTranscriptsThatGiveWayCountOnce() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let quiet = try HeldTranscript(.codex, in: run.home), busy = try HeldTranscript(.codex, in: run.home, number: 1)
		var later = [HeldTranscript]()
		defer { for session in [quiet, busy] + later { session.close() } }
		try await run.start()
		for session in [quiet, busy] { try await run.changeOnce("a held write") { try session.write() } }
		try await run.changeMany("later sessions") {
			for number in 2..<18 { try later.append(HeldTranscript(.codex, in: run.home, number: number)) }
		}
		await run.assertWatched(later, "the later sessions")

		try await run.assertNothing("the end of a session without another write") { quiet.close() }
		try await run.assertNothing("a write to a session that gave way") { try busy.write() }
		try await run.changeOnce("the end of that session") { busy.close() }
		try await run.changeOnce("a write that closes the first session") {
			try quiet.open()
			try quiet.write()
			quiet.close()
		}
	}

	/// The App remembers the last report of only so many files, here of very few. A file
	/// that was just reported is not forgotten before its watch opens it, neither after
	/// a survey nor after an event, nor while it waits for another file to be closed. A
	/// write in that time still counts.
	func testFreshReportsAreNotForgotten() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		var sessions = [HeldTranscript]()
		defer { for session in sessions { session.close() } }
		/// A session that appears in the home in one step, so that it is one event.
		func stage(_ client: HeldTranscript.Client, number: Int, age: Int = 0) throws -> (session: HeldTranscript, place: URL) {
			let staged = run.root.appendingPathComponent("staged")
			try sessions.append(HeldTranscript(client, in: staged, number: number, age: age))
			let session = sessions[sessions.count - 1]
			let place = run.home.appendingPathComponent(String(session.place.dropFirst(staged.path.count + 1)))
			session.place = place.path
			return (session, place)
		}
		for number in 0..<15 {
			for client in HeldTranscript.Client.allCases {
				try sessions.append(HeldTranscript(client, in: run.home, number: number, age: 1000 - number))
			}
		}
		run.automatic.monitor.sessionMemory = 2
		// A survey that reported one of these files again would show as a refresh here.
		try await run.start()
		await run.assertWatched(sessions, "at the start")

		for client in HeldTranscript.Client.allCases {
			let old = try stage(client, number: 20, age: 5000)
			try await run.changeOnce("\(client): an older session returns") { try run.move(old.session.file, to: old.place) }
		}
		await run.assertWatched(sessions, "with the older ones")

		// Now all watches are taken, and a later session waits for the oldest to be closed.
		let waiting = try stage(.codex, number: 21)
		try await run.changeOnce("a session that waits") { try run.move(waiting.session.file, to: waiting.place) }
		await run.assertWatched(sessions.filter { $0 !== sessions[30] }, "the session that waited")

		let monitor = run.automatic.monitor, log = monitor.onEvents, written = try stage(.claude, number: 21)
		monitor.onEvents = { paths, flags in
			log?(paths, flags)
			guard !run.hasWrittenMeanwhile, paths.contains(written.place.path) else { return }
			run.hasWrittenMeanwhile = true
			XCTAssertFalse(run.watchedFiles().contains { written.place.path.hasSuffix($0) }, "it does not wait")
			do { try written.session.write() } catch { XCTFail("the write to it: \(error)") }
		}
		try await run.refresh("a session that is written to while it waits") { try run.move(written.session.file, to: written.place) }
		monitor.onEvents = log
		XCTAssertTrue(run.hasWrittenMeanwhile)
		run.refreshes += 2
		await run.passSpacing()
		run.assertTotals("a session that is written to while it waits")
		try await run.assertNothing("the end of both") {
			waiting.session.close()
			written.session.close()
		}
	}

	/// The link of a client's folder leads elsewhere and back. A session that was
	/// reported before, and is not watched any more, still does not count when it ends.
	func testReportsStayKnownWhenLinksLeadBack() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let link = run.home.appendingPathComponent(HeldTranscript.Client.codex.folder)
		let first = run.root.appendingPathComponent("first"), second = run.root.appendingPathComponent("second")
		for folder in [first, second] { try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true) }
		try run.link(link, to: first)
		let old = try HeldTranscript(.codex, in: run.home)
		var later = [HeldTranscript]()
		defer { for session in [old] + later { session.close() } }
		run.marked = [run.home, first]
		try await run.start()
		try await run.changeOnce("a held write") { try old.write() }
		try await run.changeMany("later sessions") {
			for number in 1...16 { try later.append(HeldTranscript(.codex, in: run.home, number: number)) }
		}
		await run.assertWatched(later, "the later sessions")
		run.marked = [run.home]
		try await run.changeOnce("the link leads elsewhere") { try run.relink(link, to: second) }
		await run.assertWatched([], "elsewhere")
		try await run.changeOnce("the link leads back") { try run.relink(link, to: first) }
		run.marked = [run.home, first]
		await run.assertWatched(later, "back")
		try await run.assertNothing("the older session ends") { old.close() }
	}

	/// Once a watched session is compressed, the latest of the others takes its place,
	/// although nothing happened to its file that the system would tell of. For the
	/// place of the home see testClaudeRemovalInAutomaticSourceRefresh.
	func testFreedPlaceGoesToTheNextTranscript() async throws {
		let run = try sourceRefreshRun(publication: "zero", under: URL(fileURLWithPath: "/Library/Caches"))
		defer { run.stop() }
		var sessions = [HeldTranscript]()
		defer { for session in sessions { session.close() } }
		for number in 0..<18 { try sessions.append(HeldTranscript(.codex, in: run.home, number: number, age: 1000 - number)) }
		try await run.start()
		await run.assertWatched(Array(sessions.suffix(16)), "at the start")
		try await run.assertNothing("a held write beyond the limit") { try sessions[0].write() }

		let old = sessions[5]
		try await run.assertNothing("a session ends") { old.close() }
		try await run.compress("its rollout is compressed", old)
		await run.assertWatched(sessions.suffix(16).filter { $0 !== old } + [sessions[0]], "the next one")
		for what in ["a held write to it", "its next held write"] {
			try await run.changeOnce(what) { try sessions[0].write() }
		}
	}

	/// Stopping ends the search for open files wherever it is: nothing more is looked
	/// at, neither in the same folder nor in the next one, and nothing that was found is
	/// watched. At each look in turn the survey waits until it is stopped.
	func testStoppingEndsTheSurvey() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		for client in HeldTranscript.Client.allCases {
			for day in 8...9 { try HeldTranscript(client, in: run.home, day: day).close() }
		}
		try await run.start()
		let monitor = run.automatic.monitor, looks = SurveyLooks()
		func seen() -> [String] { looks.all.map { String($0.dropFirst(run.home.path.count)) } }
		monitor.stop()
		await run.assertWatched([], "before")
		monitor.onSurvey = { looks.add($0) }

		_ = looks.begin()
		XCTAssertTrue(monitor.start())
		await monitor.transcriptSurvey?.value
		let complete = seen()
		XCTAssertEqual(complete.filter { $0.hasSuffix(".jsonl") }.count, 4)
		XCTAssertEqual(run.watchedFiles().count, 4)
		monitor.stop()
		await run.assertWatched([], "a complete survey")

		for index in complete.indices {
			let reached = looks.begin(stoppingAt: index)
			XCTAssertTrue(monitor.start())
			let survey = try XCTUnwrap(monitor.transcriptSurvey)
			try await run.log.reach(reached, in: "a survey up to look \(index)")
			monitor.stop()
			await survey.value
			XCTAssertEqual(seen(), Array(complete.prefix(index + 1)), "stopped at look \(index)")
			XCTAssertEqual(run.watchedFiles(), [], "stopped at look \(index)")
			guard seen().count == index + 1 else { return }
		}
		run.assertTotals("the whole run")
	}

	/// A transcript that leaves the projects counts by its old path alone. Below
	/// /private the older clients do not know a path that is gone (Foundation leaves
	/// out /private only for what exists), so this home is where paths have one
	/// spelling, as in /Users. Like the temporary folder it is open to everyone.
	func testClaudeRemovalInAutomaticSourceRefresh() async throws {
		let run = try sourceRefreshRun(publication: "zero", under: URL(fileURLWithPath: "/Library/Caches"))
		defer { run.stop() }
		let transcript = run.home.appendingPathComponent(".claude/projects/project/session.jsonl")
		let moved = run.home.appendingPathComponent("moved")
		try run.make(transcript)
		try await run.start()
		XCTAssertEqual(transcript.standardizedFileURL.path, transcript.path)
		try await run.change("Claude write", of: [transcript]) { try run.append(transcript) }
		try await run.change("Claude move out of the projects", of: [transcript]) { try run.move(transcript, to: moved) }
		XCTAssertEqual(transcript.standardizedFileURL.path, transcript.path)
		try await run.change("Claude return", of: [transcript]) { try run.move(moved, to: transcript) }
		try await run.change("Claude deletion", of: [transcript]) { try FileManager.default.removeItem(at: transcript) }
		try await run.drain()
		run.assertTotals("the whole run")
	}

	/// When the system lost events, waiting for one of them ends at once and says
	/// what was lost and during what.
	func testLostSourceEventsEndTheWait() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		try await run.start()
		let lost = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs | kFSEventStreamEventFlagKernelDropped)
		let started = ContinuousClock.now
		do {
			try await run.change("a write that is not reported", of: []) {
				Task { run.automatic.monitor.deliver(paths: [run.root.path + "/elsewhere"], flags: [lost]) }
			}
			XCTFail("the step must not succeed")
		} catch let error as SourceEventsDropped {
			XCTAssertEqual(error, SourceEventsDropped(step: "a write that is not reported",
				waitingFor: "the end of a refresh", paths: [run.root.path + "/elsewhere"], flags: [lost]))
		}
		XCTAssertLessThan(ContinuousClock.now - started, .seconds(30))
	}

	/// However many files one callback names, it asks for each kind of refresh at
	/// most once, and for no kind that none of them needs. A callback of OpenCode's
	/// own stream never asks for quota, also when that stream lost events.
	func testAutomaticSourceRefreshAsksOncePerCallback() async throws {
		let run = try sourceRefreshRun(publication: "zero")
		defer { run.stop() }
		let transcript = run.home.appendingPathComponent(".claude/projects/project/session.jsonl")
		let database = run.home.appendingPathComponent(".local/share/opencode/opencode.db")
		let writeAheadLog = run.home.appendingPathComponent(".local/share/opencode/opencode.db-wal")
		let credentials = run.home.appendingPathComponent(".local/share/opencode/auth.json")
		for file in [transcript, database, writeAheadLog, credentials] { try run.make(file) }
		try await run.start()
		// One of the callbacks says that events were lost. Here that is the test.
		run.automatic.monitor.onEvents = nil

		let file = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsFile | kFSEventStreamEventFlagItemModified)
		let lost = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs)
		let steps: [(what: String, callbacks: [[URL]], flags: FSEventStreamEventFlags, openCodeOnly: Bool, refreshes: Int, quota: Int)] = [
			("the database and its WAL", [[database, writeAheadLog, database]], file, false, 1, 0),
			("a transcript and the database", [[transcript, database]], file, false, 1, 0),
			("the quota settings", [[run.quotaSettings]], file, false, 0, 1),
			("the quota settings and the database", [[run.quotaSettings, writeAheadLog, credentials]], file, false, 1, 1),
			("another file", [[credentials]], file, false, 0, 0),
			("three callbacks", [[database], [writeAheadLog], [database]], file, false, 2, 0),
			("lost events", [[run.home]], lost, false, 1, 1),
			("the database in OpenCode's stream", [[database, writeAheadLog]], file, true, 1, 0),
			("other clients in OpenCode's stream", [[run.quotaSettings, transcript]], file, true, 0, 0),
			("lost events of OpenCode's stream", [[run.home]], lost, true, 1, 0),
		]
		for step in steps {
			let finished = XCTestExpectation(description: "refresh")
			let asked = XCTestExpectation(description: "quota")
			finished.assertForOverFulfill = false
			asked.assertForOverFulfill = false
			run.coordinator.setFullAttemptTerminalHandler { finished.fulfill() }
			run.quota.onLocalCall = { asked.fulfill() }
			for paths in step.callbacks {
				run.automatic.monitor.deliver(paths: paths.map(\.path), flags: paths.map { _ in step.flags }, openCodeOnly: step.openCodeOnly)
			}
			if step.refreshes > 0 { try await run.log.reach(finished, in: step.what) }
			if step.quota > 0 { try await run.log.reach(asked, in: step.what) }
			await run.passSpacing()
			run.refreshes += step.refreshes
			run.quotaRequests += step.quota
			run.assertTotals(step.what)
		}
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

private struct SourceRefreshTimeout: Error {
	let step: String
	let waitingFor: String
}

/// The system reported that it lost events, so nothing can be counted.
private struct SourceEventsDropped: Error, Equatable {
	let step: String
	let waitingFor: String
	let paths: [String]
	let flags: [FSEventStreamEventFlags]
}

private struct HeldDatabaseError: Error {
	let message: String
}

/// A real database with a connection that stays open, set up as OpenCode's. A
/// commit writes to the log through the open connection, and the system tells of
/// that only who watches the log itself.
@MainActor
private final class HeldDatabase {
	let log: URL
	/// All that opening, closing or replacing the database can touch.
	let files: [URL]
	private let file: URL
	private let openedAs: URL
	private var connection: OpaquePointer?

	init(_ file: URL, openedAs: URL? = nil) throws {
		self.file = file
		files = Self.files(of: file)
		log = files[1]
		self.openedAs = openedAs ?? file
		try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
		try open()
	}

	static func files(of file: URL) -> [URL] {
		["", "-wal", "-shm", "-journal"].map { URL(fileURLWithPath: file.path + $0) }
	}

	func open() throws {
		guard sqlite3_open(openedAs.path, &connection) == SQLITE_OK else { throw failure() }
		for statement in ["PRAGMA journal_mode = WAL", "PRAGMA synchronous = NORMAL", "PRAGMA busy_timeout = 5000",
			"CREATE TABLE IF NOT EXISTS entry (text TEXT)"] { try execute(statement) }
		// The system's SQLite keeps an emptied log for the next connection. Others
		// remove it, and then the next one is another file.
		var keepsLog: Int32 = 0
		guard sqlite3_file_control(connection, "main", SQLITE_FCNTL_PERSIST_WAL, &keepsLog) == SQLITE_OK else { throw failure() }
	}

	func execute(_ statement: String) throws {
		guard sqlite3_exec(connection, statement, nil, nil, nil) == SQLITE_OK else { throw failure() }
	}

	/// A small transaction. The connection stays open, and only the log changes.
	func commit(grows: Bool = true) throws {
		let before = try (version(of: file), version(of: log))
		try execute("INSERT INTO entry VALUES ('message')")
		let after = try (version(of: file), version(of: log))
		XCTAssertEqual(before.0, after.0, "the commit wrote to the database itself")
		XCTAssertNotEqual(before.1, after.1)
		if grows { XCTAssertGreaterThan(after.1.size, before.1.size) } else { XCTAssertEqual(after.1.size, before.1.size) }
	}

	func close() {
		guard connection != nil else { return }
		XCTAssertEqual(sqlite3_close(connection), SQLITE_OK)
		connection = nil
		XCTAssertFalse(FileManager.default.fileExists(atPath: log.path), "the last connection left its log")
	}

	private func failure() -> HeldDatabaseError {
		HeldDatabaseError(message: String(cString: sqlite3_errmsg(connection)))
	}

	private struct Version: Equatable {
		let inode: ino_t, size: off_t, seconds: Int, nanoseconds: Int
	}

	private func version(of file: URL) throws -> Version {
		var info = stat()
		guard stat(file.path, &info) == 0 else { throw CocoaError(.fileReadUnknown) }
		return Version(inode: info.st_ino, size: info.st_size, seconds: info.st_mtimespec.tv_sec, nanoseconds: info.st_mtimespec.tv_nsec)
	}
}

/// A session file as its client writes it, one record after the other through a
/// descriptor that stays open. Places and records are those the readers know, as in
/// cmd/agentdeck/rollout_test.go; the numbers are made up.
@MainActor
private final class HeldTranscript {
	enum Client: CaseIterable {
		case codex, claude

		/// Where the client keeps its sessions, from the home on.
		var folder: String {
			switch self {
			case .codex: ".codex/sessions"
			case .claude: ".claude/projects"
			}
		}
	}

	/// The descriptors of all these writers, which are not the App's.
	private(set) static var descriptors = Set<Int32>()

	let file: URL
	/// Where the file is, behind all links. To be set when a test moves it.
	var place = ""
	/// That place and the folders that were made for it, up to the client's own. Each
	/// of them counts by itself when it is new.
	private(set) var made = [URL]()
	private let client: Client
	private var handle: FileHandle?

	/// A session of the given day, last written to the given number of seconds ago.
	init(_ client: Client, in home: URL, day: Int = 8, number: Int = 0, age: Int = 0) throws {
		self.client = client
		let date = String(format: "2026-12-%02d", day)
		let id = String(format: "00000000-0000-7000-8000-%012d", day * 1000 + number)
		switch client {
		case .codex:
			file = home.appendingPathComponent(".codex/sessions/\(date.replacingOccurrences(of: "-", with: "/"))/rollout-\(date)T12-00-00-\(id).jsonl")
		case .claude:
			file = home.appendingPathComponent(".claude/projects/-project-\(day)/\(id).jsonl")
		}
		try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
		try open()
		place = OpenCodeEventSource.physicalPath(file.path)
		let root = OpenCodeEventSource.physicalPath(home.appendingPathComponent(client.folder).path)
		var path = place
		while path.count >= root.count {
			made.append(URL(fileURLWithPath: path))
			path = (path as NSString).deletingLastPathComponent
		}
		if client == .codex {
			try append(#"{"type":"session_meta","payload":{"id":"\#(id)"}}"#)
			try append(#"{"type":"turn_context","payload":{"turn_id":"turn","model":"gpt-5"}}"#)
		}
		try write()
		if age > 0 {
			try FileManager.default.setAttributes([.modificationDate: Date(timeIntervalSinceNow: -Double(age))], ofItemAtPath: file.path)
		}
	}

	/// As the clients do: for appending only, and made if it is missing.
	func open() throws {
		let descriptor = Darwin.open(file.path, O_WRONLY | O_APPEND | O_CREAT, 0o600)
		guard descriptor >= 0 else { throw CocoaError(.fileWriteUnknown) }
		Self.descriptors.insert(descriptor)
		handle = FileHandle(fileDescriptor: descriptor, closeOnDealloc: false)
	}

	/// The next record with its usage.
	func write() throws {
		switch client {
		case .codex:
			try append(#"{"type":"event_msg","timestamp":"2026-12-08T12:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":17,"output_tokens":1}}}}"#)
		case .claude:
			try append(#"{"type":"assistant","timestamp":"2026-12-08T12:00:00.000Z","sessionId":"own","requestId":"r1","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":17,"output_tokens":1}}}"#)
		}
	}

	func close() {
		guard let handle else { return }
		Self.descriptors.remove(handle.fileDescriptor)
		XCTAssertNoThrow(try handle.close())
		self.handle = nil
	}

	private func append(_ record: String) throws {
		try XCTUnwrap(handle).write(contentsOf: Data((record + "\n").utf8))
	}
}

/// The assembly the App starts, over a temporary home, with the test's helper,
/// quota reader and clock. Nothing here reads the files: only their events matter.
@MainActor
private final class SourceRefreshRun {
	let root: URL
	let home: URL
	let quotaSettings: URL
	let store: AppGroupSnapshotStore
	let host: SourceRefreshHost
	let quota = SourceRefreshQuota()
	let clock = SourceRefreshClock()
	let preferences: DesktopPreferences
	let coordinator: DesktopRefreshCoordinator
	let automatic: AutomaticSourceRefresh
	/// What the App's own monitor was told.
	let log: SourceEventLog
	/// The totals that the steps so far account for. They only ever grow.
	var refreshes = 1
	var quotaRequests = 0
	var mostWatchedFiles = 0
	var hasWrittenMeanwhile = false
	private let probe: WriteProbe
	/// A folder that each of the monitor's streams watches, for the markers. The
	/// home itself is watched while a client's own folder, as .codex, is missing.
	var marked: [URL]
	private var markers = 0
	private var step = "start"

	/// What the helper published for OpenCode in the named situation.
	static func publication(_ name: String) throws -> DesktopServingSnapshotV2 {
		let repository = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
		return try decodeDesktopServingSnapshotV2(
			Data(contentsOf: repository.appendingPathComponent("desktop/fixtures/v1/serving-opencode-\(name).json")))
	}

	init(publication: DesktopServingSnapshotV2, preferences: DesktopPreferences, under folder: URL) throws {
		// The physical spelling, in which the system reports events.
		let physical = try XCTUnwrap(realpath(folder.path, nil))
		defer { free(physical) }
		root = URL(fileURLWithPath: String(cString: physical))
			.appendingPathComponent("agentdeck-source-refresh-" + UUID().uuidString)
		home = root.appendingPathComponent("home")
		marked = [home]
		quotaSettings = home.appendingPathComponent(".gemini/antigravity-cli/settings.json")
		store = AppGroupSnapshotStore(directoryURL: root.appendingPathComponent("app-group"))
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-12-08T12:00:00Z"))
		host = SourceRefreshHost(publication: publication)
		coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: quota, snapshotStore: store, wallNow: { now })
		coordinator.refreshClock = clock.refreshClock
		self.preferences = preferences
		// As for the App, the home exists before the monitor takes its spelling from
		// it: Foundation leaves out /private only for what exists. A home that
		// appears later would never match the events of the older clients' files.
		try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
		probe = try WriteProbe(root.appendingPathComponent("probe"))
		automatic = AutomaticSourceRefresh(home: home, preferences: preferences, coordinator: coordinator)
		log = SourceEventLog(automatic.monitor)
		try make(quotaSettings)
	}

	/// The App's order: restore and first refresh, then watching. The events of
	/// the files made until now pass before that.
	func start() async throws {
		let earlier = DesktopSourceChangeMonitor(home: home) {}
		let passed = SourceEventLog(earlier)
		XCTAssertTrue(earlier.start())
		defer { earlier.stop() }
		try await drain(passed)
		await coordinator.startInitialRefresh().value
		await coordinator.waitForStartupSettled()
		automatic.start()
		try await drain()
		await passSpacing()
		assertTotals("start")
	}

	func stop() {
		automatic.stop()
		coordinator.stopAppWork()
		host.release()
		probe.cancel()
		try? FileManager.default.removeItem(at: root)
	}

	func makeFolder(_ path: String) throws {
		try FileManager.default.createDirectory(at: home.appendingPathComponent(path), withIntermediateDirectories: true)
	}

	func link(_ link: URL, to target: URL) throws {
		try FileManager.default.createDirectory(at: link.deletingLastPathComponent(), withIntermediateDirectories: true)
		try FileManager.default.createSymbolicLink(atPath: link.path, withDestinationPath: target.path)
	}

	/// Lets a link lead elsewhere, in one step.
	func relink(_ link: URL, to target: URL) throws {
		let staged = link.deletingLastPathComponent().appendingPathComponent("staged")
		try self.link(staged, to: target)
		try move(staged, to: link)
	}

	/// The files that the App holds open, by the system's own account and named from
	/// the test's folder on. The published file and the probe are not among them.
	func watchedFiles() -> [String] {
		var paths = [String](), buffer = [CChar](repeating: 0, count: Int(MAXPATHLEN))
		for descriptor in 0..<getdtablesize() where !HeldTranscript.descriptors.contains(descriptor) {
			guard fcntl(descriptor, F_GETPATH, &buffer) == 0 else { continue }
			let path = buffer.withUnsafeBufferPointer { String(cString: $0.baseAddress!) }
			guard path.hasPrefix(root.path + "/"), !path.hasPrefix(root.path + "/app-group/"), path != root.path + "/probe" else { continue }
			paths.append(String(path.dropFirst(root.path.count + 1)))
		}
		return paths.sorted()
	}

	/// The App holds these files open and no others. A watch that was cancelled closes
	/// its file a moment later, and nothing tells when.
	func assertWatched(_ sessions: [HeldTranscript], _ what: String) async {
		let expected = sessions.map { String($0.place.dropFirst(root.path.count + 1)) }.sorted()
		let deadline = ContinuousClock.now + .seconds(10)
		while watchedFiles() != expected, ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(10)) }
		XCTAssertEqual(watchedFiles(), expected, what)
	}

	func make(_ file: URL) throws {
		try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
		try Data("{}\n".utf8).write(to: file)
	}

	func append(_ file: URL) throws {
		let handle = try FileHandle(forWritingTo: file)
		defer { try? handle.close() }
		try handle.seekToEnd()
		try handle.write(contentsOf: Data("{}\n".utf8))
	}

	func move(_ file: URL, to target: URL) throws {
		guard rename(file.path, target.path) == 0 else { throw CocoaError(.fileWriteUnknown) }
	}

	/// As Codex does with an old rollout: first the new file is complete, then the
	/// other one goes. The system can tell of both in one callback or in two.
	func compress(_ what: String, _ session: HeldTranscript) async throws {
		let staged = URL(fileURLWithPath: session.place + ".zst.tmp"), compressed = URL(fileURLWithPath: session.place + ".zst")
		try await change(what, of: [URL(fileURLWithPath: session.place), compressed]) {
			try make(staged)
			try move(staged, to: compressed)
			try FileManager.default.removeItem(at: session.file)
		}
	}

	func replace(_ file: URL) throws {
		let staged = home.appendingPathComponent("staged")
		try Data("{}\n".utf8).write(to: staged)
		try move(staged, to: file)
	}

	/// Waits until everything that happened before now was reported. One stream
	/// reports in order, so each of them gets a marker, which is no client's file. The
	/// session files' own watches are waited for by what is reported of them. OpenCode's
	/// log has no such state: there the probe's write normally follows the earlier ones,
	/// but the system does not promise it.
	func drain(_ other: SourceEventLog? = nil) async throws {
		let log = other ?? log
		markers += 1
		let files = marked.map { $0.appendingPathComponent("marker-\(markers)") }
		let reported = log.expect(files)
		for file in files { try Data().write(to: file) }
		try await log.reach(reported, in: step)
		try await log.reach(probe.write(), in: step)
		try await log.finishReports(in: step)
	}

	/// Runs a refresh that is still pending, and lets the spacing after the last
	/// start pass.
	func passSpacing() async {
		await clock.advance(30)?.value
		XCTAssertNil(clock.advance(30), "a second refresh was pending")
	}

	/// Waits for a refresh to end after the action, and for all events until then.
	func refresh(_ what: String, after action: () throws -> Void) async throws {
		step = what
		let finished = XCTestExpectation(description: "the end of a refresh")
		finished.assertForOverFulfill = false
		coordinator.setFullAttemptTerminalHandler { finished.fulfill() }
		try action()
		try await log.reach(finished, in: step)
		try await drain()
	}

	/// One change, and all that follows from it: a refresh for the first callback
	/// that names one of the files, and one for any later callbacks. The system
	/// normally reports such a change in a single callback.
	func change(_ what: String, of files: [URL], _ edit: () throws -> Void) async throws {
		log.forget()
		try await refresh(what, after: edit)
		await passSpacing()
		refreshes += min(log.callbacks(naming: files), 2)
		assertTotals(what)
	}

	/// One change that counts as one, in however many streams the system reports it.
	func changeOnce(_ what: String, _ edit: () throws -> Void) async throws {
		try await refresh(what, after: edit)
		await passSpacing()
		refreshes += 1
		assertTotals(what)
	}

	/// A session that starts. Making its folders and its file takes several calls, and
	/// the system can tell of them in more than one callback. See change.
	func begin(_ what: String, _ make: () throws -> HeldTranscript) async throws {
		log.forget()
		var session: HeldTranscript?
		try await refresh(what) { session = try make() }
		await passSpacing()
		let begun = try XCTUnwrap(session)
		refreshes += min(log.callbacks(naming: begun.made), 2)
		assertTotals(what)
	}

	/// So many changes that they may come in any number of callbacks.
	func changeMany(_ what: String, _ edit: () throws -> Void) async throws {
		try await refresh(what, after: edit)
		await clock.advance(30)?.value
		refreshes = host.calls
		await passSpacing()
		assertTotals(what)
	}

	/// A change that is no concern of the App.
	func assertNothing(_ what: String, _ edit: () throws -> Void) async throws {
		step = what
		try edit()
		try await drain()
		await passSpacing()
		assertTotals(what)
	}

	/// Changes the settings that decide whether quota may be read. One write is one
	/// event: it asks for quota directly, once in however many streams the system
	/// reports it, and never for a refresh.
	func changeQuotaSettings() async throws {
		step = "quota settings"
		let asked = XCTestExpectation(description: "a direct quota request")
		asked.assertForOverFulfill = false
		quota.onLocalCall = { asked.fulfill() }
		try append(quotaSettings)
		try await log.reach(asked, in: step)
		try await drain()
		quotaRequests += 1
		await passSpacing()
		assertTotals(step)
	}

	func assertTotals(_ what: String) {
		XCTAssertNil(clock.remaining, "\(what): a refresh is still pending")
		XCTAssertEqual(host.calls, refreshes, "\(what): refreshes")
		XCTAssertEqual(quota.localCalls, quotaRequests, "\(what): direct quota requests")
	}
}

/// What the system reported to one monitor, callback by callback.
@MainActor
private final class SourceEventLog {
	private let monitor: DesktopSourceChangeMonitor
	private var reported = [Set<String>]()
	private var markers = Set<String>()
	private var marked: XCTestExpectation?
	private var waiting: XCTestExpectation?
	private var lost: (paths: [String], flags: [FSEventStreamEventFlags])?
	/// The session files as they were when they were last reported.
	private var sessions = [String: FileState]()

	private struct FileState: Equatable {
		let inode: ino_t, size: off_t, modified: [Int], changed: [Int]

		init?(_ path: String) {
			var info = stat()
			guard lstat(path, &info) == 0, info.st_mode & S_IFMT == S_IFREG else { return nil }
			inode = info.st_ino
			size = info.st_size
			modified = [info.st_mtimespec.tv_sec, info.st_mtimespec.tv_nsec]
			changed = [info.st_ctimespec.tv_sec, info.st_ctimespec.tv_nsec]
		}
	}

	init(_ monitor: DesktopSourceChangeMonitor) {
		self.monitor = monitor
		monitor.onEvents = { [weak self] paths, flags in self?.add(paths, flags) }
	}

	private func add(_ paths: [String], _ flags: [FSEventStreamEventFlags]) {
		reported.append(Set(paths))
		// However many callbacks a change takes, each has to tell of something new. For an
		// archived file the system alone decides how often.
		for path in Set(paths) where path.hasSuffix(".jsonl") && !path.contains("/archive") {
			let state = FileState(path)
			if let state, state == sessions[path] { XCTFail("a session file was reported again without a change") }
			sessions[path] = state
		}
		markers.subtract(paths)
		if markers.isEmpty {
			marked?.fulfill()
			marked = nil
		}
		if lost == nil, flags.contains(where: { $0 & FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs) != 0 }) {
			lost = (paths, flags)
			waiting?.fulfill()
		}
	}

	var isEmpty: Bool { reported.isEmpty }

	/// How many callbacks named at least one of the files.
	func callbacks(naming files: [URL]) -> Int {
		let paths = Set(files.map(\.path))
		return reported.filter { !$0.isDisjoint(with: paths) }.count
	}

	func forget() { reported = [] }

	func expect(_ files: [URL]) -> XCTestExpectation {
		let expectation = XCTestExpectation(description: "the markers")
		markers = Set(files.map(\.path))
		marked = expectation
		return expectation
	}

	/// Waits at most a minute, but no longer once the system lost events: what the
	/// wait is for may be among them.
	func reach(_ expectation: XCTestExpectation, in step: String) async throws {
		expectation.assertForOverFulfill = false
		waiting = expectation
		if lost != nil { expectation.fulfill() }
		let result = await XCTWaiter.fulfillment(of: [expectation], timeout: 60)
		waiting = nil
		let description = expectation.expectationDescription
		if let lost { throw SourceEventsDropped(step: step, waitingFor: description, paths: lost.paths, flags: lost.flags) }
		guard result == .completed else { throw SourceRefreshTimeout(step: step, waitingFor: description) }
	}

	/// Waits for the reports of the files' own watches. Nothing that comes later about
	/// the session files as they are now can count. The minute only ends a hang.
	func finishReports(in step: String) async throws {
		let deadline = ContinuousClock.now + .seconds(60)
		repeat {
			await monitor.transcriptSurvey?.value
			await monitor.transcriptReport?.value
			await monitor.openCodeLogReport?.value
			if monitor.isSettled { return }
			try await Task.sleep(for: .milliseconds(5))
		} while ContinuousClock.now < deadline
		throw SourceRefreshTimeout(step: step, waitingFor: "the reports of the session files")
	}
}

/// A file that the system tells of as it does of the files with a watch of their own,
/// and by the same queue.
@MainActor
private final class WriteProbe {
	private let descriptor: Int32
	private let source: any DispatchSourceFileSystemObject
	private var isReady = false
	private var told: XCTestExpectation?

	init(_ file: URL) throws {
		let descriptor = Darwin.open(file.path, O_WRONLY | O_APPEND | O_CREAT | O_CLOEXEC, 0o600)
		guard descriptor >= 0 else { throw CocoaError(.fileWriteUnknown) }
		self.descriptor = descriptor
		source = DispatchSource.makeFileSystemObjectSource(fileDescriptor: descriptor, eventMask: .write, queue: .main)
		source.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.tell() } }
		source.setRegistrationHandler { [weak self] in MainActor.assumeIsolated { self?.begin() } }
		source.setCancelHandler { Darwin.close(descriptor) }
		source.activate()
	}

	/// Fulfilled when the system has told of this write.
	func write() -> XCTestExpectation {
		let expectation = XCTestExpectation(description: "the probe")
		told = expectation
		if isReady { append() }
		return expectation
	}

	func cancel() { source.cancel() }

	private func begin() {
		isReady = true
		if told != nil { append() }
	}

	private func append() {
		var byte: UInt8 = 0
		XCTAssertEqual(Darwin.write(descriptor, &byte, 1), 1)
	}

	private func tell() {
		told?.fulfill()
		told = nil
	}
}

/// What a survey looks at, told from the survey's own task. At a chosen look it lets
/// the test know and goes on only once it is cancelled, so that there is no doubt
/// where it was by then.
private final class SurveyLooks: @unchecked Sendable {
	private let lock = NSLock()
	private var looks = [String]()
	private var stop: (index: Int, reached: XCTestExpectation)?

	var all: [String] { lock.withLock { looks } }

	func begin(stoppingAt index: Int? = nil) -> XCTestExpectation {
		let reached = XCTestExpectation(description: "the survey's look")
		lock.withLock {
			looks = []
			stop = index.map { ($0, reached) }
		}
		return reached
	}

	func add(_ path: String) {
		let reached = lock.withLock { () -> XCTestExpectation? in
			looks.append(path)
			return stop?.index == looks.count - 1 ? stop?.reached : nil
		}
		guard let reached else { return }
		reached.fulfill()
		// Only a survey that never learns of the cancellation waits until the end.
		let deadline = ContinuousClock.now + .seconds(10)
		while !Task.isCancelled, ContinuousClock.now < deadline { usleep(1000) }
	}
}

/// Answers each refresh with the publication set by the test.
@MainActor
private final class SourceRefreshHost: DesktopSnapshotRefreshing, DesktopSnapshotBootstrapping {
	var publication: DesktopServingSnapshotV2
	var holds = false
	var onStart: (@MainActor () -> Void)?
	private(set) var calls = 0
	private var held: CheckedContinuation<Void, Never>?

	init(publication: DesktopServingSnapshotV2) { self.publication = publication }

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 { throw HelperExecutionError.malformedOutput }

	func readServingSnapshot() async throws -> DesktopServingSnapshotV2 { publication }

	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? {
		calls += 1
		if holds {
			await withCheckedContinuation {
				held = $0
				onStart?()
			}
		} else {
			onStart?()
		}
		return self.publication
	}

	func release() {
		holds = false
		held?.resume()
		held = nil
	}
}

/// Counts the quota requests that a file event makes directly.
@MainActor
private final class SourceRefreshQuota: DesktopQuotaRefreshing {
	private(set) var localCalls = 0
	var onLocalCall: (@MainActor () -> Void)?

	func refreshLocalQuota() async -> [DesktopQuotaAlertV1] {
		localCalls += 1
		onLocalCall?()
		return []
	}

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] { [] }
	func acknowledgeQuotaAlerts(ids: [String]) async {}
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? { nil }
}

/// The coordinator's clock; time passes only when the test says so.
@MainActor
private final class SourceRefreshClock {
	private let start = ContinuousClock.now
	private var elapsed = Duration.zero
	private var pending: (due: Duration, fire: DesktopRefreshClock.Fire)?
	private(set) var timers = 0

	/// How long until the pending refresh starts; nil without one.
	var remaining: Duration? { pending.map { $0.due - elapsed } }

	var refreshClock: DesktopRefreshClock {
		DesktopRefreshClock(
			now: { [self] in start.advanced(by: elapsed) },
			schedule: { [self] deadline, fire in
				timers += 1
				pending = (start.duration(to: deadline), fire)
				return { self.pending = nil }
			}
		)
	}

	@discardableResult
	func advance(_ seconds: Int) -> Task<Void, Never>? {
		elapsed += .seconds(seconds)
		guard let pending, pending.due <= elapsed else { return nil }
		self.pending = nil
		return pending.fire()
	}
}
