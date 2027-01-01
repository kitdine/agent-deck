@_spi(DesktopApp) import AgentDeckShared
import AppKit
import Observation
import SwiftUI
import WidgetKit
#if DEBUG
import Darwin
#endif

#if DEBUG && !AGENTDECK_PERF
import CryptoKit
#endif

#if DEBUG || AGENTDECK_PERF
enum DebugTestIsolationError: Error, Equatable {
	case unsafeHome
}

private let acceptanceHomePrefixes = [
	"/tmp/agentdeck-menubar-acceptance.",
	"/private/tmp/agentdeck-menubar-acceptance.",
]

/// Requires a non-empty suffix that does not start with `/`, matching Go's
/// `openAcceptanceHome` and `scripts/run-macos-acceptance-app.sh` (rejecting
/// both bare `<prefix>` and `<prefix>/...`).
private func hasValidScopedPrefix(_ path: String, prefix: String) -> Bool {
	guard path.hasPrefix(prefix) else { return false }
	let suffix = path.dropFirst(prefix.count)
	guard let first = suffix.first, first != "/" else { return false }
	return true
}

/// `standardizedFileURL` rewrites an *existing* `/private/tmp/...` path to
/// `/tmp/...` (a missing leaf keeps `/private/tmp`, which is why fixtures that
/// never touch disk cannot reveal it). A menu-bar acceptance HOME is validated
/// and handed to the helper by its physical spelling: the acceptance clock
/// reader here and the Go helper both require `/private/tmp/agentdeck-menubar-acceptance.*`
/// to equal its own realpath. Restore only that spelling. Nothing is trusted
/// from it -- `debugAcceptanceClock` still demands `realpath == path`, so a
/// symlink behind either spelling fails there.
private func physicalAcceptanceSpelling(_ url: URL) -> URL {
	guard hasValidScopedPrefix(url.path, prefix: "/tmp/agentdeck-menubar-acceptance.") else { return url }
	return URL(fileURLWithPath: "/private" + url.path, isDirectory: true)
}

func debugTestHome(environment: [String: String]) throws -> URL? {
	if let rawTestHome = environment["AGENTDECK_TEST_HOME"] {
		let testHome = physicalAcceptanceSpelling(
			URL(fileURLWithPath: rawTestHome, isDirectory: true).standardizedFileURL
		)
		let otherPrefixes = [
			"/tmp/agentdeck-macos-xctest.",
			"/private/tmp/agentdeck-macos-xctest.",
			"/tmp/agentdeck-perf.",
			"/private/tmp/agentdeck-perf.",
		]
		guard (acceptanceHomePrefixes + otherPrefixes).contains(where: { hasValidScopedPrefix(testHome.path, prefix: $0) }) else {
			throw DebugTestIsolationError.unsafeHome
		}
		return testHome
	}
	return nil
}

func debugAutomaticRefreshEnabled(environment: [String: String], resolution: DebugHomeResolution) -> Bool {
	guard environment["XCTestConfigurationFilePath"] == nil else { return false }
	#if DEBUG && !AGENTDECK_PERF
	switch resolution {
	case .real:
		return true
	case .isolated(_, let acceptanceDomain):
		return acceptanceDomain != nil
	default:
		return false
	}
	#else
	return true
	#endif
}

/// What `AgentDeckApplicationDelegate.init()` builds its real-HOME-touching
/// objects (the embedded helper runner and its snapshot store/defaults) from,
/// resolved before constructing them. Neither a hosted test nor an acceptance
/// copy may fall through to `.real` when its home is missing, independently
/// of automatic refresh (docs/archive/fixes/xctest-state-isolation.md).
enum DebugHomeResolution: Equatable {
	case real
	case isolated(URL, acceptanceDomain: String? = nil)
	case unsafeHome
	case missingForHostedTest
	#if DEBUG && !AGENTDECK_PERF
	case missingRealStateOptIn
	#endif
}

#if DEBUG && !AGENTDECK_PERF
private func acceptanceDomain(bundleIdentifier: String, home: URL, rawHome: String) -> String? {
	// Direct Debug window acceptance and signed copies (including older
	// multi-part suffixes) share the menu-bar harness, never a Perf/XCTest root.
	guard
		bundleIdentifier == "com.kitdine.agentdeck.debug"
			|| bundleIdentifier.wholeMatch(of: /com\.kitdine\.agentdeck\.acceptance(?:\.[a-z0-9]+)+/) != nil,
		acceptanceHomePrefixes.contains(where: home.path.hasPrefix),
		let physical = realpath(home.path, nil)
	else { return nil }
	defer { free(physical) }
	let path = String(cString: physical)
	// Standardization can follow symlinks when collapsing "..". Check the
	// launcher's original path, allowing only the system /tmp alias.
	let requested = rawHome.hasSuffix("/") ? String(rawHome.dropLast()) : rawHome
	guard path.wholeMatch(of: #//private/tmp/agentdeck-menubar-acceptance\.[^/]+(?:/.*)?/#) != nil,
		path == requested || path == "/private" + requested,
		(try? home.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true
	else { return nil }

	// The launcher can reuse a bundle ID with a fresh home. Never use the
	// bundle ID itself as a suite: it already names the app's standard domain.
	let identity = Data("\(bundleIdentifier)\n\(path)".utf8)
	let digest = SHA256.hash(data: identity).map { String(format: "%02x", $0) }.joined()
	return "com.kitdine.agentdeck.acceptance-prefs.\(digest)"
}
#endif

func resolveDebugHome(
	environment: [String: String], bundleIdentifier: String? = Bundle.main.bundleIdentifier
) -> DebugHomeResolution {
	let isHostedTest = environment["XCTestConfigurationFilePath"] != nil
	#if DEBUG && !AGENTDECK_PERF
	let allowsRealState = environment["AGENTDECK_ALLOW_DEBUG_REAL_STATE"] == "1"
	if isHostedTest && allowsRealState { return .missingForHostedTest }
	#endif
	do {
		let testHome = try debugTestHome(environment: environment)
		#if DEBUG && !AGENTDECK_PERF
		let rawHome = environment["AGENTDECK_TEST_HOME"] ?? ""
		let menuHome = acceptanceHomePrefixes.contains { rawHome.hasPrefix($0) || testHome?.path.hasPrefix($0) == true }
		if bundleIdentifier?.hasPrefix("com.kitdine.agentdeck.acceptance") == true
			|| menuHome || environment["AGENTDECK_TEST_WINDOW"] == "1"
		{
			guard let testHome, let bundleIdentifier,
				let domain = acceptanceDomain(bundleIdentifier: bundleIdentifier, home: testHome, rawHome: rawHome)
			else {
				return .unsafeHome
			}
			return .isolated(testHome, acceptanceDomain: domain)
		}
		#endif
		if let testHome { return .isolated(testHome) }
	} catch {
		return .unsafeHome
	}
	if isHostedTest { return .missingForHostedTest }
	#if DEBUG && !AGENTDECK_PERF
	return allowsRealState ? .real : .missingRealStateOptIn
	#else
	return .real
	#endif
}

func debugIsolatedDefaults(
	acceptanceDomain: String?, openSuite: (String) -> UserDefaults? = { UserDefaults(suiteName: $0) }
) -> UserDefaults? {
	if let acceptanceDomain { return openSuite(acceptanceDomain) }
	// Perf (including P06) and the ordinary XCTest host retain their shared suite.
	let shared = "com.kitdine.agentdeck.acceptance"
	let defaults = openSuite(shared) ?? .standard
	defaults.setVolatileDomain([:], forName: shared)
	return defaults
}
#endif

#if DEBUG
private struct AcceptanceClockPayload: Decodable {
	let schemaVersion: Int
	let now: String
	let timeZone: String?

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case now
		case timeZone = "time_zone"
	}
}

private enum AcceptanceClockError: Error {
	case invalidFile
	case invalidInstantOrTimeZone
}

private func acceptanceAttributes(_ url: URL) throws -> [FileAttributeKey: Any]? {
	do {
		return try FileManager.default.attributesOfItem(atPath: url.path)
	} catch let error as CocoaError where error.code == .fileReadNoSuchFile || error.code == .fileNoSuchFile {
		return nil
	}
}

/// Internal (DEBUG only) so the acceptance-home contract is directly testable.
/// Returns nil (wall clock) when `home` has no `.agentdeck-acceptance/clock.json`;
/// otherwise `home` must be the physical, owner-private
/// `/private/tmp/agentdeck-menubar-acceptance.*` directory -- any other spelling
/// (including `/tmp/...`) or symlink on the way is rejected, never normalized here.
func debugAcceptanceClock(home: URL) throws -> (instant: Date, timeZone: TimeZone?)? {
	let directory = home.appendingPathComponent(".agentdeck-acceptance", isDirectory: true)
	guard let directoryAttributes = try acceptanceAttributes(directory) else { return nil }
	guard directoryAttributes[.type] as? FileAttributeType == .typeDirectory else {
		throw AcceptanceClockError.invalidFile
	}
	let file = directory.appendingPathComponent("clock.json")
	guard let attributes = try acceptanceAttributes(file) else { return nil }
	let prefix = "/private/tmp/agentdeck-menubar-acceptance."
	guard hasValidScopedPrefix(home.path, prefix: prefix),
	      let physicalHome = home.path.withCString({ realpath($0, nil) }) else {
		throw AcceptanceClockError.invalidFile
	}
	defer { free(physicalHome) }
	let homeAttributes = try acceptanceAttributes(home)
	guard String(cString: physicalHome) == home.path,
	      (homeAttributes?[.ownerAccountID] as? NSNumber)?.uint32Value == geteuid(),
	      (homeAttributes?[.posixPermissions] as? NSNumber)?.intValue == 0o700,
	      attributes[.type] as? FileAttributeType == .typeRegular,
	      (attributes[.ownerAccountID] as? NSNumber)?.uint32Value == geteuid(),
	      (attributes[.referenceCount] as? NSNumber)?.intValue == 1,
	      let size = (attributes[.size] as? NSNumber)?.intValue, size <= 4096 else {
		throw AcceptanceClockError.invalidFile
	}
	let payload = try JSONDecoder().decode(AcceptanceClockPayload.self, from: Data(contentsOf: file))
	let formatter = ISO8601DateFormatter()
	formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
	let fractional = formatter.date(from: payload.now)
	formatter.formatOptions = [.withInternetDateTime]
	guard payload.schemaVersion == 1, let instant = fractional ?? formatter.date(from: payload.now) else {
		throw AcceptanceClockError.invalidInstantOrTimeZone
	}
	var timeZone: TimeZone?
	if let identifier = payload.timeZone {
		guard identifier != "Local", let zone = TimeZone(identifier: identifier) else {
			throw AcceptanceClockError.invalidInstantOrTimeZone
		}
		timeZone = zone
	}
	return (instant, timeZone)
}
#endif

@main
enum AgentDeckMain {
	static let widgetReloadArgument = "--reload-widget-timelines"
	static let widgetKinds = [
		"com.kitdine.agentdeck.widget.magnitude",
		"com.kitdine.agentdeck.widget.composition",
		"com.kitdine.agentdeck.widget.trust",
		"com.kitdine.agentdeck.widget.rhythm",
		"com.kitdine.agentdeck.widget.quota",
		"com.kitdine.agentdeck.widget.clientComparison",
	]

	static func main() {
		if Array(CommandLine.arguments.dropFirst()) == [widgetReloadArgument] {
			for kind in widgetKinds {
				WidgetCenter.shared.reloadTimelines(ofKind: kind)
			}
			RunLoop.current.run(until: Date().addingTimeInterval(1))
			return
		}
		let application = NSApplication.shared
		let delegate = AgentDeckApplicationDelegate()
		application.delegate = delegate
		application.setActivationPolicy(.accessory)
		application.run()
	}
}

extension DesktopRefreshPeriodicDriver {
	convenience init(coordinator: DesktopRefreshCoordinator) {
		self.init { [weak coordinator] in
			await coordinator?.requestQuotaRefresh(manual: false)
		}
	}

	func runQuotaSchedule(sleep: (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
		preferences: () -> DesktopPreferences?) async {
		while !Task.isCancelled {
			do { try await sleep(Self.evaluatorInterval) }
			catch { return }
			guard let preferences = preferences() else { return }
			let enabled = preferences.quotaProbeEnabled
			await tick(quotaEnabled: enabled)
		}
	}
}

extension MenuBarViewModel {
	@objc func keyboardRefresh() {
		refreshFromKeyboard()
	}
}

@MainActor
final class AgentDeckApplicationDelegate: NSObject, NSApplicationDelegate {
	private let preferences: DesktopPreferences
	private let refreshCoordinator: DesktopRefreshCoordinator
	private let switchController: SwitchController
	private let model: MenuBarViewModel
	private let quotaSettings: QuotaSettingsController
	private let telemetrySettings: TelemetrySettingsController
	/// Internal rather than private so the two-phase restart acceptance can
	/// observe the controllers this delegate's real startup built.
	let sessionOrigin: SessionOriginSettingsController
	let settingsController: SettingsWindowController
	/// Internal read-only so tests can inspect the host's updater state without
	/// constructing a second controller.
	private(set) var appUpdater: AppUpdater?
	private let periodicDriver: DesktopRefreshPeriodicDriver
	private let automaticRefreshEnabled: Bool
	private var itemController: MenuBarItemController?
	private var quotaSchedule: Task<Void, Never>?
	private var wakeObserver: NSObjectProtocol?
	private var acceptanceWindow: NSWindow?
	private let sourceHome: URL
	private let helperRunner: EmbeddedHelperRunner
	private var sourceMonitor: DesktopSourceChangeMonitor?
	private var claudeQuotaWatcher: ClaudeQuotaFileWatcher?
	private var automaticUpdates: DesktopAutomaticUpdates?
	#if AGENTDECK_PERF
	private var perfDriver: PerfDriver?
	#endif
	/// The running `pluginkit`, a child of this App like any other.
	private var widgetRegistration: Task<Void, Never>?
	private var exitSignal: ExitSignalRelay?
	private(set) lazy var drain = DesktopAppDrain(
		runner: helperRunner, coordinator: refreshCoordinator,
		seal: { [weak self] in self?.sealAppWork() },
		settle: { [weak self] in await self?.reapAppChildren() },
		finished: { [weak self] in self?.leave() }
	)
	/// AppKit waits for an answer to `terminate:`.
	private var owesTerminateReply = false
	/// Tests replace both; a real answer would end the test host.
	var replyToTerminate: @MainActor () -> Void = { NSApp.reply(toApplicationShouldTerminate: true) }
	var terminate: @MainActor () -> Void = { NSApp.terminate(nil) }

	override init() {
		let runner: EmbeddedHelperRunner
		let snapshotStore: AppGroupSnapshotStore?
		let defaults: UserDefaults
		var automaticRefreshEnabled = true
		let sourceHome: URL
		var acceptanceInstant: Date?
		#if DEBUG || AGENTDECK_PERF
		// AgentDeckAppTests is a hosted XCTest target: starting the test bundle
		// starts this application delegate, including its initial helper refresh.
		// resolveDebugHome is the single fail-closed decision for every
		// real-HOME-touching object built below (docs/archive/fixes/xctest-state-isolation.md
		// covers automatic refresh; QuotaSettingsController.load(), reachable
		// from Settings' onAppear independent of automatic refresh, needed the
		// same guard). A hosted test that never resolves an isolated home --
		// a command that forgot to pass TEST_RUNNER_AGENTDECK_TEST_HOME (Xcode
		// strips TEST_RUNNER_ for the launched test host), or supplied an
		// unsafe prefix -- must fail before the delegate can read or reason
		// about real state.
		let environment = ProcessInfo.processInfo.environment
		let resolution = resolveDebugHome(environment: environment)
		automaticRefreshEnabled = debugAutomaticRefreshEnabled(environment: environment, resolution: resolution)
		switch resolution {
		case .real:
			#if AGENTDECK_PERF
			// A measurement build never reads or writes real AgentDeck state.
			preconditionFailure("Perf builds require an isolated AGENTDECK_TEST_HOME")
			#else
			runner = EmbeddedHelperRunner()
			sourceHome = FileManager.default.homeDirectoryForCurrentUser
			defaults = .standard
			snapshotStore = AppGroupSnapshotStore()
			#endif
		case .isolated(let testHome, let domain):
			guard let isolated = debugIsolatedDefaults(acceptanceDomain: domain) else {
				preconditionFailure("AgentDeck acceptance requires isolated preferences")
			}
			defaults = isolated
			sourceHome = testHome
			#if DEBUG
			do {
				if let clock = try debugAcceptanceClock(home: testHome) {
					acceptanceInstant = clock.instant
					if let timeZone = clock.timeZone {
						NSTimeZone.default = timeZone
					}
				}
			} catch {
				preconditionFailure("Invalid AgentDeck acceptance clock: \(error)")
			}
			#endif
			var isolatedEnvironment = [
				"HOME": testHome.path, "LANG": "en_US_POSIX", "LC_ALL": "en_US_POSIX", "PATH": "/usr/bin:/bin",
			]
			if PerfTrace.isEnabled {
				// App and helpers run in the batch's timezone (anchor date).
				isolatedEnvironment["TZ"] = ProcessInfo.processInfo.environment["TZ"] ?? "America/New_York"
				isolatedEnvironment["TMPDIR"] = ProcessInfo.processInfo.environment["TMPDIR"] ?? NSTemporaryDirectory()
			}
			runner = EmbeddedHelperRunner(
				appBundleURL: Bundle.main.bundleURL,
				environment: isolatedEnvironment
			)
			snapshotStore = AppGroupSnapshotStore(
				directoryURL: testHome.appendingPathComponent("app-group", isDirectory: true)
			)
		#if DEBUG && !AGENTDECK_PERF
		case .missingRealStateOptIn:
			FileHandle.standardError.write(Data("AgentDeck Debug requires an isolated AGENTDECK_TEST_HOME or AGENTDECK_ALLOW_DEBUG_REAL_STATE=1.\n".utf8))
			exit(EXIT_FAILURE)
		#endif
		case .missingForHostedTest:
			#if DEBUG && !AGENTDECK_PERF
			preconditionFailure("Hosted AgentDeck tests require an isolated AGENTDECK_TEST_HOME with AGENTDECK_ALLOW_DEBUG_REAL_STATE unset")
			#else
			preconditionFailure("Hosted AgentDeck tests require an isolated AGENTDECK_TEST_HOME")
			#endif
		case .unsafeHome:
			preconditionFailure("AgentDeck test harness requires a safe temporary home")
		}
		#else
		runner = EmbeddedHelperRunner()
		sourceHome = FileManager.default.homeDirectoryForCurrentUser
		defaults = .standard
		snapshotStore = AppGroupSnapshotStore()
		#endif
		let preferences = DesktopPreferences(defaults: defaults)
		let notifications = SystemUserNotifications()
		let now: @Sendable () -> Date = { [acceptanceInstant] in acceptanceInstant ?? Date() }
		let coordinator = DesktopRefreshCoordinator(
			host: DesktopHost(runner: runner),
			quotaRefresher: runner,
			alertDeliverer: QuotaAlertNotifier(permission: notifications, poster: notifications,
			                                  stateRoot: { [runner] in try await runner.resolveStateRoot() }),
			snapshotStore: snapshotStore,
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: runner),
			wallNow: now
		)
		let switchController = SwitchController(transport: runner, refreshCoordinator: coordinator)
		let quotaSettings = QuotaSettingsController(
			preferences: preferences,
			transport: runner,
			notifications: notifications,
			refreshQuotaSnapshot: { [weak coordinator] in
				await coordinator?.requestSettingsRefresh(requiresFollowUp: true)
			}
		)
		self.preferences = preferences
		self.periodicDriver = DesktopRefreshPeriodicDriver(coordinator: coordinator)
		self.automaticRefreshEnabled = automaticRefreshEnabled
		self.sourceHome = sourceHome
		self.helperRunner = runner
		refreshCoordinator = coordinator
		self.switchController = switchController
		self.quotaSettings = quotaSettings
		let telemetrySettings = TelemetrySettingsController(
			transport: runner,
			supervisor: TelemetryListenerSupervisor(
				command: { [runner] in try runner.telemetryListenerCommand() },
				// Counted background usage changed: a finite round settles and
				// publishes it like any other source change.
				publicationNeeded: { [weak coordinator] in
					coordinator?.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: false)
				}
			),
			// With no listener running, nothing else notices `telemetry enable`.
			configurationURLs: [sourceHome.appendingPathComponent(".codex/config.toml")],
			stateRoot: { [runner] in try await runner.resolveStateRoot() }
		)
		self.telemetrySettings = telemetrySettings
		model = MenuBarViewModel(
			coordinator: coordinator,
			switchController: switchController,
			preferences: preferences,
			sessionScopeReader: runner,
			now: now
		)
		let sessionOrigin = SessionOriginSettingsController(
			transport: runner,
			// A committed default or override changes the next publication, not
			// the views already shown. Only a refresh that starts after the write
			// can carry it.
			publish: { [weak coordinator] in
				guard let coordinator else { return .failed }
				await coordinator.requestSettingsRefresh(requiresFollowUp: true)
				guard !Task.isCancelled, case .succeeded = coordinator.fullAttempt else { return .failed }
				return .published(coordinator.latestSnapshot?.data.sessionScopeView.view?.default)
			}
		)
		self.sessionOrigin = sessionOrigin
		settingsController = SettingsWindowController(
			preferences: preferences, quotaSettings: quotaSettings, telemetrySettings: telemetrySettings, sessionOrigin: sessionOrigin
		)
		super.init()
	}

	func applicationDidFinishLaunching(_ notification: Notification) {
		exitSignal = ExitSignalRelay { [weak self] in self?.drain.begin() }
		if PerfTrace.isEnabled {
			PerfTrace.mark(.processStart, at: PerfTrace.processStartUptime())
			PerfTrace.mark(.appReady)
		}
		#if !DEBUG && !AGENTDECK_PERF
		// Homebrew's install-step sandbox cannot contact PlugInKit. Register only
		// this signed host's own nested extension, after normal App launch.
		let extensionURL = Bundle.main.bundleURL.appendingPathComponent("Contents/PlugIns/AgentDeckWidget.appex")
		if FileManager.default.fileExists(atPath: extensionURL.path) {
			widgetRegistration = Task.detached(priority: .utility) {
				let process = Process()
				process.executableURL = URL(fileURLWithPath: "/usr/bin/pluginkit")
				process.arguments = ["-a", extensionURL.path]
				do {
					try process.run()
					DispatchQueue.global().asyncAfter(deadline: .now() + 5) {
						if process.isRunning { process.terminate() }
					}
					process.waitUntilExit()
					guard process.terminationStatus == 0 else {
						NSLog("AgentDeck Widget registration failed: status %d", process.terminationStatus)
						return
					}
					WidgetTimelineReloader.live.reload(kinds: Set(AppGroupWidgetKind.allCases))
				} catch {
					NSLog("AgentDeck Widget registration failed: %@", String(describing: error))
				}
			}
		}
		#endif
		appUpdater = AppUpdater()
		installMainMenu()
		itemController = MenuBarItemController(model: model) { [weak self] in
			self?.settingsController.show()
		}
		itemController?.warmsWindowAfterPreparation = true
		if automaticRefreshEnabled {
			let monitor = DesktopSourceChangeMonitor(home: sourceHome, quotaRequest: { [weak refreshCoordinator] in
				Task { await refreshCoordinator?.requestLocalQuotaRefresh() }
			}) { [weak refreshCoordinator] in
				refreshCoordinator?.enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)
			}
			let updates = DesktopAutomaticUpdates(
				enabled: preferences.automaticUpdateEnabled,
				startWatching: { [weak monitor] in monitor?.start() ?? false },
				stopWatching: { [weak monitor] in monitor?.stop() },
				request: { [weak refreshCoordinator] trigger in
					refreshCoordinator?.enqueueAutomaticRefresh(trigger: trigger, fromWatcher: true)
				}
			)
			sourceMonitor = monitor
			automaticUpdates = updates
			preferences.automaticUpdateDidChange = { [weak updates, weak refreshCoordinator] enabled in
				updates?.setEnabled(enabled)
				if !enabled { refreshCoordinator?.cancelBackgroundRefresh() }
			}
			refreshCoordinator.startInitialRefresh()
			// Restore first: watching and quota work start after it, like the
			// startup refresh (architecture, startup order).
			Task { @MainActor [weak self] in
				await self?.refreshCoordinator.waitForStartupSettled()
				guard let self, !self.drain.hasBegun else { return }
				self.automaticUpdates?.start()
				self.startBackgroundSchedules()
				// An enabled receiver listens while the App runs; restore
				// never waits for it (ux/settings.md).
				await self.telemetrySettings.load()
			}
		}
		#if DEBUG
		presentAcceptanceWindowIfRequested()
		#endif
		#if AGENTDECK_PERF
		if let itemController {
			perfDriver = PerfDriver(model: model, itemController: itemController)
			perfDriver?.start()
		}
		#endif
	}

	/// The menu's quit, another App's `terminate()` and an updater all arrive
	/// here. The main thread stays free; AppKit gets its answer once the drain
	/// is over.
	func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
		guard !drain.isFinished else { return .terminateNow }
		owesTerminateReply = true
		drain.begin()
		return .terminateLater
	}

	/// The drain has done all of this by now; repeating it changes nothing.
	/// The lock is not given up here: if this exit was never asked for, the
	/// kernel releases it with the process.
	func applicationWillTerminate(_ notification: Notification) {
		sealAppWork()
		refreshCoordinator.stopAppWork()
		helperRunner.beginDraining()
		PerfTrace.flush()
	}

	private func sealAppWork() {
		preferences.automaticUpdateDidChange = nil
		automaticUpdates?.stop()
		telemetrySettings.stop()
		quotaSchedule?.cancel()
		periodicDriver.cancel()
		claudeQuotaWatcher?.setEnabled(false)
		claudeQuotaWatcher = nil
		if let wakeObserver {
			NSWorkspace.shared.notificationCenter.removeObserver(wakeObserver)
		}
		wakeObserver = nil
	}

	private func reapAppChildren() async {
		await telemetrySettings.waitForListenerExit()
		await widgetRegistration?.value
	}

	/// The drain is over. AppKit is answered when it asked; a signal alone asks
	/// AppKit now, and `applicationShouldTerminate` lets that pass at once.
	private func leave() {
		let end = owesTerminateReply ? replyToTerminate : terminate
		owesTerminateReply = false
		// Not from inside the drain's own job: ending the App runs AppKit code
		// that expects to be called by the run loop.
		DispatchQueue.main.async { MainActor.assumeIsolated(end) }
	}

	/// An accessory application still needs a main menu for `⌘,` and `⌘Q` to
	/// reach anything while the popover is key.
	private func installMainMenu() {
		let mainMenu = NSMenu()
		let appItem = NSMenuItem()
		let appMenu = NSMenu()
		appMenu.addItem(withTitle: t(DesktopCopy.menuAbout), action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
		appMenu.addItem(.separator())
		let settings = NSMenuItem(title: t(DesktopCopy.menuSettings), action: #selector(openSettings), keyEquivalent: ",")
		settings.target = self
		appMenu.addItem(settings)
		let refresh = NSMenuItem(title: t(DesktopCopy.keyboardRefreshAction), action: #selector(MenuBarViewModel.keyboardRefresh), keyEquivalent: "r")
		refresh.target = model
		appMenu.addItem(refresh)
		appMenu.addItem(.separator())
		appMenu.addItem(withTitle: t(DesktopCopy.menuQuit), action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
		appItem.submenu = appMenu
		mainMenu.addItem(appItem)
		NSApp.mainMenu = mainMenu
	}

	@objc private func openSettings() {
		settingsController.show()
	}

	/// Wake asks automatic updates for one finite reconciliation (a no-op
	/// while they are off); data never refreshes on a period.
	///
	/// Codex PR #5 tenth review, P1: quota alert evaluation must not depend
	/// on the local-data update preference -- a user can turn on quota reading
	/// and alerts while leaving automatic updates off, and still expects
	/// threshold/reset notifications. The quota tick runs on its own schedule,
	/// gated on the mirrored reading preference so it does not wait on
	/// `QuotaSettingsController.load()`'s async round trip either.
	private func startBackgroundSchedules() {
		wakeObserver = NSWorkspace.shared.notificationCenter.addObserver(
			forName: NSWorkspace.didWakeNotification,
			object: nil,
			queue: .main
		) { [weak self] _ in
			Task { @MainActor in self?.automaticUpdates?.didWake() }
		}
		let watcher = ClaudeQuotaFileWatcher(fileURL: sourceHome.appendingPathComponent(".claude.json")) { [weak self] in
			guard let self, self.preferences.quotaProbeEnabled else { return }
			await self.refreshCoordinator.requestLocalQuotaRefresh()
		}
		claudeQuotaWatcher = watcher
		updateClaudeQuotaWatcher()
		quotaSchedule = Task { [weak self, periodicDriver] in
			// Reading alone gates the probe, even when alert delivery is disabled.
			await periodicDriver.runQuotaSchedule { self?.preferences }
		}
	}

	private func updateClaudeQuotaWatcher() {
		guard let claudeQuotaWatcher else { return }
		let enabled = withObservationTracking {
			preferences.quotaProbeEnabled
		} onChange: { [weak self] in
			// Observe again after the change has been committed to preferences.
			Task { @MainActor in self?.updateClaudeQuotaWatcher() }
		}
		claudeQuotaWatcher.setEnabled(enabled)
	}

	#if DEBUG
	private func presentAcceptanceWindowIfRequested() {
		guard ProcessInfo.processInfo.environment["AGENTDECK_TEST_WINDOW"] == "1" else { return }
		let hosting = NSHostingController(rootView: MenuBarSurfaceView(model: model))
		let window = NSWindow(contentViewController: hosting)
		window.title = t(DesktopCopy.appName)
		window.styleMask = [.titled, .closable]
		window.setContentSize(hosting.view.fittingSize)
		window.center()
		acceptanceWindow = window
		NSApp.setActivationPolicy(.regular)
		NSApp.activate(ignoringOtherApps: true)
		window.makeKeyAndOrderFront(nil)
		if ProcessInfo.processInfo.environment["AGENTDECK_TEST_SETTINGS_WINDOW"] == "1" {
			settingsController.show()
		}
	}
	#endif
}

/// A file-level function, so that no actor check runs inside a signal handler.
private func exitSignalCaught(_: Int32) {}

/// Turns SIGTERM into an ordinary request to leave, on the main actor.
///
/// The signal is caught rather than ignored: a child started by this App gets
/// the default action back for a caught signal, but would inherit an ignored
/// one, and could then no longer be asked to end.
@MainActor
final class ExitSignalRelay {
	private let source: any DispatchSourceSignal

	init(signal number: Int32 = SIGTERM, received: @escaping @MainActor () -> Void) {
		_ = signal(number, exitSignalCaught)
		source = DispatchSource.makeSignalSource(signal: number, queue: .main)
		source.setEventHandler { MainActor.assumeIsolated(received) }
		source.resume()
	}

	isolated deinit { source.cancel() }
}
