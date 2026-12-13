import ServiceManagement
import XCTest
@testable import AgentDeck

@MainActor
final class DesktopPreferencesTests: XCTestCase {
	func testDebugXCTestHostDisablesAutomaticRefreshAndRejectsUnsafeAcceptanceHome() throws {
		XCTAssertFalse(debugAutomaticRefreshEnabled(environment: [
			"XCTestConfigurationFilePath": "/private/tmp/test.xctestconfiguration",
		]))
		XCTAssertTrue(debugAutomaticRefreshEnabled(environment: [:]))
		XCTAssertThrowsError(try debugTestHome(environment: [
			"AGENTDECK_TEST_HOME": NSHomeDirectory(),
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
				"AGENTDECK_TEST_HOME": NSHomeDirectory(),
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
		XCTAssertEqual(resolveDebugHome(environment: [:]), .real)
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
