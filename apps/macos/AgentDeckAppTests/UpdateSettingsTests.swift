import SwiftUI
import XCTest
@testable import AgentDeck

@MainActor
private final class SettingsUpdaterStub: UpdaterControlling, UpdaterControllerFactory {
	private var notify: (@MainActor @Sendable (UpdaterObservedProperty) -> Void)?
	var checkWrites = 0
	var canCheckForUpdates = true { didSet { notify?(.canCheckForUpdates) } }
	var automaticallyChecksForUpdates = false {
		didSet {
			checkWrites += 1
			notify?(.automaticallyChecksForUpdates)
			notify?(.automaticallyDownloadsUpdates)
		}
	}
	var allowsAutomaticUpdates = true { didSet { notify?(.allowsAutomaticUpdates) } }
	var storedDownload = false { didSet { notify?(.automaticallyDownloadsUpdates) } }
	var automaticallyDownloadsUpdates: Bool {
		get { automaticallyChecksForUpdates && storedDownload }
		set { storedDownload = newValue }
	}
	var lastUpdateCheckDate: Date? { didSet { notify?(.lastUpdateCheckDate) } }
	var requests = 0

	func checkForUpdates() { requests += 1 }

	func observeChanges(
		_ onChange: @escaping @MainActor @Sendable (UpdaterObservedProperty) -> Void
	) -> UpdaterObservationToken {
		notify = onChange
		return UpdaterObservationToken {}
	}

	func makeController(userDriverDelegate: AnyObject?) -> any UpdaterControlling { self }

	func settings() throws -> UpdateSettings {
		try XCTUnwrap(UpdateSettings(makeUpdater()))
	}

	func makeUpdater() -> AppUpdater {
		AppUpdater(
			infoDictionary: [AppUpdater.feedURLInfoKey: "https://example.invalid", AppUpdater.publicEDKeyInfoKey: "fixture"],
			buildKind: .release, environment: [:], factory: self
		)
	}
}

@MainActor
final class UpdateSettingsTests: XCTestCase {
	func testBindingsReflectControllerAndWriteBothPreferences() throws {
		let stub = SettingsUpdaterStub()
		let settings = try stub.settings()
		let checks = settings.checks
		let downloads = settings.downloads
		XCTAssertFalse(checks.wrappedValue)
		XCTAssertFalse(downloads.wrappedValue)
		checks.wrappedValue = true
		XCTAssertTrue(stub.automaticallyChecksForUpdates)
		downloads.wrappedValue = true
		XCTAssertTrue(stub.storedDownload)
		stub.storedDownload = false
		XCTAssertFalse(downloads.wrappedValue)
		stub.storedDownload = true
		XCTAssertTrue(downloads.wrappedValue)
		stub.automaticallyChecksForUpdates = false
		XCTAssertFalse(checks.wrappedValue)
		XCTAssertEqual(stub.requests, 0)
	}

	func testBindingsDoNotCreateAppPreferences() throws {
		let settings = try SettingsUpdaterStub().settings()
		let before = UserDefaults.standard.dictionaryRepresentation() as NSDictionary
		settings.checks.wrappedValue = true
		settings.downloads.wrappedValue = true
		settings.checks.wrappedValue = false
		XCTAssertTrue(before.isEqual(to: UserDefaults.standard.dictionaryRepresentation()))
	}

	func testDisablingChecksPreservesDownloadAndRestoresEffectiveValue() throws {
		let stub = SettingsUpdaterStub()
		let settings = try stub.settings()
		settings.checks.wrappedValue = true
		settings.downloads.wrappedValue = true
		settings.checks.wrappedValue = false
		XCTAssertFalse(settings.downloadsEnabled)
		XCTAssertFalse(settings.downloads.wrappedValue)
		settings.downloads.wrappedValue = false
		XCTAssertTrue(stub.storedDownload)
		settings.checks.wrappedValue = true
		XCTAssertTrue(settings.downloadsEnabled)
		XCTAssertTrue(settings.downloads.wrappedValue)
		stub.allowsAutomaticUpdates = false
		XCTAssertFalse(settings.downloadsEnabled)
		XCTAssertFalse(settings.downloads.wrappedValue)
	}

	func testLastCheckAndBundleVersion() throws {
		let stub = SettingsUpdaterStub()
		let settings = try stub.settings()
		XCTAssertEqual(settings.lastChecked, t(DesktopCopy.settingsNotChecked))
		let date = Date(timeIntervalSince1970: 1_600_000_000)
		stub.lastUpdateCheckDate = date
		let formatter = DateFormatter()
		formatter.locale = DesktopLocale.current
		formatter.dateStyle = .medium
		formatter.timeStyle = .short
		XCTAssertEqual(settings.lastChecked, t(DesktopCopy.settingsLastChecked, formatter.string(from: date)))
		let version = try XCTUnwrap(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String)
		XCTAssertEqual(settings.version, t(DesktopCopy.settingsAppVersion, version))
	}

	func testBusyDisablesCheckAndManualCheckDoesNotOptIn() throws {
		let stub = SettingsUpdaterStub()
		let settings = try stub.settings()
		stub.canCheckForUpdates = false
		XCTAssertFalse(settings.canCheck)
		settings.checkNow()
		XCTAssertEqual(stub.requests, 0)
		stub.canCheckForUpdates = true
		XCTAssertTrue(settings.canCheck)
		settings.checkNow()
		XCTAssertEqual(stub.requests, 1)
		XCTAssertFalse(stub.automaticallyChecksForUpdates)
		XCTAssertFalse(stub.storedDownload)
	}

	func testUnavailableUpdaterOmitsGroup() {
		XCTAssertNil(UpdateSettings(nil))
		XCTAssertNil(UpdateSettings(AppUpdater(infoDictionary: nil, buildKind: .debug)))
	}

	func testTodayUsesRelativeDateInBothLanguages() throws {
		let previous = getenv("AGENTDECK_TEST_LOCALE").map { String(cString: $0) }
		defer {
			if let previous { setenv("AGENTDECK_TEST_LOCALE", previous, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let stub = SettingsUpdaterStub()
		let settings = try stub.settings()
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let date = Date()
			stub.lastUpdateCheckDate = date
			let formatter = DateFormatter()
			formatter.locale = Locale(identifier: language)
			formatter.dateStyle = .medium
			formatter.timeStyle = .short
			let absolute = t(DesktopCopy.settingsLastChecked, formatter.string(from: date))
			formatter.doesRelativeDateFormatting = true
			// If midnight falls during the read, either relative day is valid.
			let before = t(DesktopCopy.settingsLastChecked, formatter.string(from: date))
			let actual = settings.lastChecked
			let after = t(DesktopCopy.settingsLastChecked, formatter.string(from: date))
			XCTAssertNotEqual(actual, absolute, language)
			XCTAssertTrue([before, after].contains(actual), "\(language): \(actual), expected \(before) or \(after)")
		}
	}

	private func generalPane(_ updater: AppUpdater?) -> HostedWindow {
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		let pane = SettingsPaneView(
			pane: .general, preferences: preferences, quotaSettings: makeQuotaSettingsController(preferences: preferences),
			telemetrySettings: makeTelemetrySettingsController(), appUpdater: updater, scrolls: false
		)
		return HostedWindow(rootView: AnyView(pane), size: NSSize(width: 460, height: 850),
			title: "Update settings", orderFront: false)
	}

	private func control(_ host: HostedWindow, _ key: String, role: String = "AXCheckBox") throws -> AXNode {
		try XCTUnwrap(host.node(role: role, label: t(key)), "\(key): \(host.nodes.map { [$0.role, $0.label, $0.value] })")
	}

	private func enabled(_ node: AXNode) throws -> Bool {
		let object = node.object
		XCTAssertTrue(object.responds(to: Selector(("isAccessibilityEnabled"))))
		return try XCTUnwrap(object.value(forKey: "accessibilityEnabled") as? NSNumber).boolValue
	}

	func testGeneralPanePairsEachSwitchWithItsOwnHelpInBothLanguages() async throws {
		let previous = getenv("AGENTDECK_TEST_LOCALE").map { String(cString: $0) }
		defer {
			if let previous { setenv("AGENTDECK_TEST_LOCALE", previous, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let host = generalPane(SettingsUpdaterStub().makeUpdater())
			defer { host.close() }
			try await host.settle()
			for (label, note) in [
				(DesktopCopy.settingsCheckAutomatically, DesktopCopy.settingsCheckAutomaticallyNote),
				(DesktopCopy.settingsInstallAutomatically, DesktopCopy.settingsInstallAutomaticallyNote),
			] {
				let toggle = try control(host, label)
				let help = toggle.object.value(forKey: "accessibilityHelp") as? String
				XCTAssertEqual(help, t(note), "\(language): \(t(label))")
			}
		}
	}

	func testGeneralPaneShowsApprovedCopyAndObservesLastCheck() async throws {
		let stub = SettingsUpdaterStub()
		let host = generalPane(stub.makeUpdater())
		defer { host.close() }
		try await host.settle()
		for key in [DesktopCopy.settingsAppUpdates, DesktopCopy.settingsCheckAutomaticallyNote,
			DesktopCopy.settingsInstallAutomaticallyNote, DesktopCopy.settingsNotChecked] {
			XCTAssertTrue(host.shows(t(key)), key)
		}
		let version = try XCTUnwrap(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String)
		XCTAssertTrue(host.shows(t(DesktopCopy.settingsAppVersion, version)))
		let date = Date(timeIntervalSince1970: 1_600_000_000)
		stub.lastUpdateCheckDate = date
		try await host.settle()
		let formatter = DateFormatter()
		formatter.locale = DesktopLocale.current
		formatter.dateStyle = .medium
		formatter.timeStyle = .short
		XCTAssertTrue(host.shows(t(DesktopCopy.settingsLastChecked, formatter.string(from: date))))
		XCTAssertFalse(host.shows(t(DesktopCopy.settingsNotChecked)))
	}

	func testGeneralPaneOmitsWholeGroupWithoutUpdater() async throws {
		for updater in [nil, AppUpdater(infoDictionary: nil, buildKind: .debug)] {
			let host = generalPane(updater)
			defer { host.close() }
			try await host.settle()
			XCTAssertTrue(host.shows(t(DesktopCopy.settingsGroupMenuBar)))
			for key in [DesktopCopy.settingsAppUpdates, DesktopCopy.settingsCheckAutomatically,
				DesktopCopy.settingsInstallAutomatically, DesktopCopy.settingsNotChecked, DesktopCopy.menuCheckForUpdates] {
				XCTAssertFalse(host.shows(t(key)), key)
			}
		}
	}

	func testGeneralPaneSwitchesWriteAndReflectUpdaterChanges() async throws {
		let stub = SettingsUpdaterStub()
		let host = generalPane(stub.makeUpdater())
		defer { host.close() }
		try await host.settle()
		func checks() throws -> AXNode { try control(host, DesktopCopy.settingsCheckAutomatically) }
		func downloads() throws -> AXNode { try control(host, DesktopCopy.settingsInstallAutomatically) }
		XCTAssertEqual(try checks().value, "0")
		XCTAssertFalse(try enabled(downloads()))
		XCTAssertEqual(try downloads().value, "0")
		XCTAssertEqual(try AXProbe.press(checks().object), true)
		try await host.settle()
		XCTAssertTrue(stub.automaticallyChecksForUpdates)
		XCTAssertFalse(stub.storedDownload)
		XCTAssertEqual(try checks().value, "1")
		XCTAssertEqual(try downloads().value, "0")
		XCTAssertTrue(try enabled(downloads()))
		XCTAssertEqual(try AXProbe.press(downloads().object), true)
		try await host.settle()
		XCTAssertTrue(stub.storedDownload)
		XCTAssertEqual(stub.checkWrites, 1)
		XCTAssertEqual(try downloads().value, "1")
		stub.automaticallyChecksForUpdates = false
		try await host.settle()
		XCTAssertEqual(try checks().value, "0")
		XCTAssertEqual(try downloads().value, "0")
		XCTAssertFalse(try enabled(downloads()))
		XCTAssertTrue(stub.storedDownload)
		stub.automaticallyChecksForUpdates = true
		try await host.settle()
		XCTAssertEqual(try downloads().value, "1")
		XCTAssertTrue(try enabled(downloads()))
		stub.storedDownload = false
		try await host.settle()
		XCTAssertEqual(try downloads().value, "0")
		XCTAssertEqual(stub.requests, 0)
	}

	func testGeneralPaneCheckButtonTracksAvailabilityAndChecksOnce() async throws {
		let stub = SettingsUpdaterStub()
		stub.canCheckForUpdates = false
		let host = generalPane(stub.makeUpdater())
		defer { host.close() }
		try await host.settle()
		func button() throws -> AXNode { try control(host, DesktopCopy.menuCheckForUpdates, role: "AXButton") }
		XCTAssertFalse(try enabled(button()))
		XCTAssertEqual(stub.requests, 0)
		stub.canCheckForUpdates = true
		try await host.settle()
		XCTAssertTrue(try enabled(button()))
		XCTAssertEqual(try AXProbe.press(button().object), true)
		try await host.settle()
		XCTAssertEqual(stub.requests, 1)
		XCTAssertEqual(stub.checkWrites, 0)
		XCTAssertFalse(stub.automaticallyChecksForUpdates)
	}
}
