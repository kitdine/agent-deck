import Foundation
import Observation
import os
import Sparkle

enum UpdaterObservedProperty: CaseIterable, Equatable, Sendable {
	case canCheckForUpdates
	case automaticallyChecksForUpdates
	case automaticallyDownloadsUpdates
	case allowsAutomaticUpdates
	case lastUpdateCheckDate
}

/// Cancels an active updater state observation. Idempotent and safe to release
/// from any thread so deallocating `AppUpdater` leaves no dangling observer.
final class UpdaterObservationToken: @unchecked Sendable {
	private let lock = NSLock()
	private var onCancel: (() -> Void)?

	init(onCancel: @escaping () -> Void) {
		self.onCancel = onCancel
	}

	func cancel() {
		let handler: (() -> Void)? = lock.withLock {
			let current = onCancel
			onCancel = nil
			return current
		}
		handler?()
	}

	deinit {
		cancel()
	}
}

/// Narrow seam over `SPUStandardUpdaterController` / `SPUUpdater` so tests
/// exercise updater lifecycle, availability, and change propagation without
/// instantiating Sparkle or triggering network traffic.
@MainActor
protocol UpdaterControlling: AnyObject {
	var canCheckForUpdates: Bool { get }
	var automaticallyChecksForUpdates: Bool { get set }
	var automaticallyDownloadsUpdates: Bool { get set }
	var allowsAutomaticUpdates: Bool { get }
	var lastUpdateCheckDate: Date? { get }

	func checkForUpdates()
	func observeChanges(
		_ onChange: @escaping @MainActor @Sendable (UpdaterObservedProperty) -> Void
	) -> UpdaterObservationToken
}

@MainActor
protocol UpdaterControllerFactory {
	func makeController(userDriverDelegate: AnyObject?) -> any UpdaterControlling
}

/// Bridges KVO notifications for the five observed `SPUUpdater` properties onto
/// `@MainActor` and invalidates every `NSKeyValueObservation` on cancellation.
///
/// Verified against Sparkle 2.11.0 source:
/// - `canCheckForUpdates`: synthesized KVO property (`SPUUpdater.m:52,89`)
/// - `automaticallyChecksForUpdates`, `automaticallyDownloadsUpdates`,
///   `allowsAutomaticUpdates`: dependent key paths over `updaterSettings.*`
///   (`SPUUpdater.m:1064-1119`, `SPUUpdaterSettings.m:94-157`)
/// - `lastUpdateCheckDate`: explicit `willChangeValueForKey:` /
///   `didChangeValueForKey:` in `-[SPUUpdater updateLastUpdateCheckDate]`
///   (`SPUUpdater.m:521-528`), the sole write site for `_updateLastCheckedDate`
///   and `SULastCheckTimeKey`.
enum UpdaterKVOBridge {
	@MainActor
	static func observe<Target: NSObject>(
		_ target: Target,
		canCheckForUpdates: KeyPath<Target, Bool>,
		automaticallyChecksForUpdates: KeyPath<Target, Bool>,
		automaticallyDownloadsUpdates: KeyPath<Target, Bool>,
		allowsAutomaticUpdates: KeyPath<Target, Bool>,
		lastUpdateCheckDate: KeyPath<Target, Date?>,
		onChange: @escaping @MainActor @Sendable (UpdaterObservedProperty) -> Void
	) -> UpdaterObservationToken {
		let cancelled = OSAllocatedUnfairLock(initialState: false)
		let deliver: @Sendable (UpdaterObservedProperty) -> Void = { property in
			guard !cancelled.withLock({ $0 }) else { return }
			if Thread.isMainThread {
				MainActor.assumeIsolated {
					guard !cancelled.withLock({ $0 }) else { return }
					onChange(property)
				}
			} else {
				DispatchQueue.main.async {
					MainActor.assumeIsolated {
						guard !cancelled.withLock({ $0 }) else { return }
						onChange(property)
					}
				}
			}
		}

		let observations: [NSKeyValueObservation] = [
			target.observe(canCheckForUpdates, options: []) { _, _ in
				deliver(.canCheckForUpdates)
			},
			target.observe(automaticallyChecksForUpdates, options: []) { _, _ in
				deliver(.automaticallyChecksForUpdates)
			},
			target.observe(automaticallyDownloadsUpdates, options: []) { _, _ in
				deliver(.automaticallyDownloadsUpdates)
			},
			target.observe(allowsAutomaticUpdates, options: []) { _, _ in
				deliver(.allowsAutomaticUpdates)
			},
			target.observe(lastUpdateCheckDate, options: []) { _, _ in
				deliver(.lastUpdateCheckDate)
			},
		]

		return UpdaterObservationToken {
			cancelled.withLock { $0 = true }
			for observation in observations {
				observation.invalidate()
			}
		}
	}
}

/// Bridges Sparkle's `SPUStandardUserDriverDelegate` gentle-reminder callbacks
/// into `AppUpdater` without creating a retain cycle (`SPUStandardUpdaterController`
/// holds `userDriverDelegate` weakly, while `AppUpdater` retains this bridge).
private final class AppUpdaterUserDriverDelegate: NSObject, SPUStandardUserDriverDelegate, @unchecked Sendable {
	@MainActor weak var owner: AppUpdater?

	var supportsGentleScheduledUpdateReminders: Bool {
		MainActor.assumeIsolated {
			owner?.supportsGentleScheduledUpdateReminders ?? true
		}
	}

	func standardUserDriverShouldHandleShowingScheduledUpdate(
		_ update: SUAppcastItem,
		andInImmediateFocus immediateFocus: Bool
	) -> Bool {
		MainActor.assumeIsolated {
			owner?.shouldHandleShowingScheduledUpdate(inImmediateFocus: immediateFocus) ?? immediateFocus
		}
	}

	func standardUserDriverWillHandleShowingUpdate(
		_ handleShowingUpdate: Bool,
		forUpdate update: SUAppcastItem,
		state: SPUUserUpdateState
	) {
		if Thread.isMainThread {
			MainActor.assumeIsolated {
				owner?.willHandleShowingUpdate(handleShowingUpdate: handleShowingUpdate)
			}
		} else {
			DispatchQueue.main.async {
				MainActor.assumeIsolated {
					self.owner?.willHandleShowingUpdate(handleShowingUpdate: handleShowingUpdate)
				}
			}
		}
	}

	func standardUserDriverDidReceiveUserAttention(forUpdate update: SUAppcastItem) {
		if Thread.isMainThread {
			MainActor.assumeIsolated {
				owner?.didReceiveUserAttentionForUpdate()
			}
		} else {
			DispatchQueue.main.async {
				MainActor.assumeIsolated {
					self.owner?.didReceiveUserAttentionForUpdate()
				}
			}
		}
	}

	func standardUserDriverWillFinishUpdateSession() {
		if Thread.isMainThread {
			MainActor.assumeIsolated {
				owner?.willFinishUpdateSession()
			}
		} else {
			DispatchQueue.main.async {
				MainActor.assumeIsolated {
					self.owner?.willFinishUpdateSession()
				}
			}
		}
	}
}

/// Sparkle reads the merged defaults search list. Only the host application's
/// persistent domain can answer on behalf of this installation.
@MainActor
final class SparkleUpdatePolicy: NSObject, SPUUpdaterDelegate {
	enum Startup { case standard, manualOnly, prompt, blocked }

	private let defaults: UserDefaults
	private let domain: String
	private let forced: (String) -> Bool
	let feed: String
	let profileKeys: [String] = []

	init(defaults: UserDefaults, domain: String, feed: String, forced: ((String) -> Bool)? = nil) {
		self.defaults = defaults
		self.domain = domain
		self.feed = feed
		self.forced = forced ?? { defaults.objectIsForced(forKey: $0) }
	}

	private var managed: Bool {
		forced("SUEnableAutomaticChecks") || forced("SUAutomaticallyUpdate")
	}

	private func answer(_ key: String) -> Bool? {
		let value = defaults.persistentDomain(forName: domain)?[key]
		return (value as? NSNumber)?.boolValue ?? (value as? NSString)?.boolValue
	}

	func prepare() -> Startup {
		guard !managed else { return .blocked }
		// The standard prompt also reads this value to preselect its checkbox.
		if answer("SUAutomaticallyUpdate") == nil && defaults.bool(forKey: "SUAutomaticallyUpdate") {
			defaults.set(false, forKey: "SUAutomaticallyUpdate")
		}
		guard answer("SUEnableAutomaticChecks") == nil else { return .standard }
		let launched = answer("SUHasLaunchedBefore") == true
		if defaults.object(forKey: "SUEnableAutomaticChecks") != nil {
			// SPUUpdater checks for a non-nil answer *before* asking the delegate
			// whether to prompt. Use the same standard user driver in this case.
			if !launched { defaults.set(true, forKey: "SUHasLaunchedBefore") }
			return launched ? .prompt : .manualOnly
		}
		if !launched && defaults.bool(forKey: "SUHasLaunchedBefore") {
			defaults.set(false, forKey: "SUHasLaunchedBefore")
		}
		return .standard
	}

	func allowsCheck(manual: Bool, downloading: Bool) -> Bool {
		guard !managed else { return false }
		if manual { return true }
		return answer("SUEnableAutomaticChecks") == true && (!downloading || answer("SUAutomaticallyUpdate") == true)
	}

	func updater(_ updater: SPUUpdater, mayPerform updateCheck: SPUUpdateCheck) throws {
		guard allowsCheck(manual: updateCheck == .updates, downloading: updater.automaticallyDownloadsUpdates) else {
			throw CocoaError(.userCancelled)
		}
	}

	func feedURLString(for updater: SPUUpdater) -> String? { feed }
	func allowedSystemProfileKeys(for updater: SPUUpdater) -> [String]? { profileKeys }
}

/// Settings and Sparkle's nonmodal permission window can answer the same question.
@MainActor
final class SparkleUpdateSession {
	private(set) var startup: SparkleUpdatePolicy.Startup
	private let save: (Bool, Bool?) -> Void
	private let dismiss: () -> Void
	private let start: () -> Void

	init(
		startup: SparkleUpdatePolicy.Startup,
		save: @escaping (Bool, Bool?) -> Void,
		dismiss: @escaping () -> Void,
		start: @escaping () -> Void
	) {
		self.startup = startup
		self.save = save
		self.dismiss = dismiss
		self.start = start
	}

	func setChecks(_ enabled: Bool) {
		guard startup != .blocked else { return }
		commit(checks: enabled, downloads: nil, closePrompt: startup == .prompt)
	}

	func reply(checks: Bool, downloads: Bool?) {
		guard startup == .prompt else { return }
		commit(checks: checks, downloads: downloads, closePrompt: false)
	}

	private func commit(checks: Bool, downloads: Bool?, closePrompt: Bool) {
		let needsStart = startup != .standard
		// Retire the pending reply before KVO or window teardown can reenter.
		startup = .standard
		save(checks, downloads)
		if closePrompt { dismiss() }
		if needsStart { start() }
	}

	func checkForUpdates(focus: () -> Void, check: () -> Void) {
		switch startup {
		case .blocked: return
		case .prompt: focus()
		case .manualOnly:
			startup = .standard
			start()
			check()
		case .standard: check()
		}
	}
}

@MainActor
private final class SparkleUpdaterController: UpdaterControlling {
	private let controller: SPUStandardUpdaterController
	private let policy: SparkleUpdatePolicy
	private let session: SparkleUpdateSession

	init(userDriverDelegate: (any SPUStandardUserDriverDelegate)?) {
		let bundle = Bundle.main
		let policy = SparkleUpdatePolicy(
			defaults: .standard, domain: bundle.bundleIdentifier ?? "",
			feed: bundle.infoDictionary?[AppUpdater.feedURLInfoKey] as? String ?? ""
		)
		self.policy = policy
		let startup = policy.prepare()
		let controller = SPUStandardUpdaterController(
			startingUpdater: startup == .standard,
			updaterDelegate: policy,
			userDriverDelegate: userDriverDelegate
		)
		self.controller = controller
		session = SparkleUpdateSession(
			startup: startup,
			save: { checks, downloads in
				controller.updater.automaticallyChecksForUpdates = checks
				if let downloads {
					controller.updater.automaticallyDownloadsUpdates = downloads
				}
			},
			dismiss: { controller.userDriver.dismissUpdateInstallation() },
			start: { controller.startUpdater() }
		)
		if startup == .prompt {
			controller.userDriver.show(SPUUpdatePermissionRequest(systemProfile: [])) { [weak session] response in
				session?.reply(checks: response.automaticUpdateChecks, downloads: response.automaticUpdateDownloading?.boolValue)
			}
		}
	}

	var canCheckForUpdates: Bool {
		session.startup == .manualOnly || session.startup == .prompt || controller.updater.canCheckForUpdates
	}

	var automaticallyChecksForUpdates: Bool {
		get { policy.allowsCheck(manual: false, downloading: false) && controller.updater.automaticallyChecksForUpdates }
		set { session.setChecks(newValue) }
	}

	var automaticallyDownloadsUpdates: Bool {
		get { policy.allowsCheck(manual: false, downloading: true) && controller.updater.automaticallyDownloadsUpdates }
		set { if allowsAutomaticUpdates { controller.updater.automaticallyDownloadsUpdates = newValue } }
	}

	var allowsAutomaticUpdates: Bool {
		automaticallyChecksForUpdates && controller.updater.allowsAutomaticUpdates
	}

	var lastUpdateCheckDate: Date? {
		controller.updater.lastUpdateCheckDate
	}

	func checkForUpdates() {
		guard policy.allowsCheck(manual: true, downloading: false) else { return }
		session.checkForUpdates(
			focus: { controller.userDriver.showUpdateInFocus() },
			check: { controller.checkForUpdates(nil) }
		)
	}

	func observeChanges(
		_ onChange: @escaping @MainActor @Sendable (UpdaterObservedProperty) -> Void
	) -> UpdaterObservationToken {
		UpdaterKVOBridge.observe(
			controller.updater,
			canCheckForUpdates: \.canCheckForUpdates,
			automaticallyChecksForUpdates: \.automaticallyChecksForUpdates,
			automaticallyDownloadsUpdates: \.automaticallyDownloadsUpdates,
			allowsAutomaticUpdates: \.allowsAutomaticUpdates,
			lastUpdateCheckDate: \.lastUpdateCheckDate,
			onChange: onChange
		)
	}
}

@MainActor
struct SparkleUpdaterControllerFactory: UpdaterControllerFactory {
	func makeController(userDriverDelegate: AnyObject?) -> any UpdaterControlling {
		let typedDelegate = userDriverDelegate as? any SPUStandardUserDriverDelegate
		precondition(
			userDriverDelegate == nil || typedDelegate != nil,
			"SparkleUpdaterControllerFactory requires an SPUStandardUserDriverDelegate"
		)
		return SparkleUpdaterController(userDriverDelegate: typedDelegate)
	}
}

/// Owns the optional Sparkle updater for official packaged Release builds.
/// Debug, Perf, local Release builds without injected Sparkle keys, and
/// ordinary XCTest hosts never create a Sparkle controller.
///
/// Sparkle remains the sole source of truth for update preferences and state:
/// getters read directly from the controller and register Observation access,
/// while controller change notifications invalidate matching Observation
/// key paths without caching duplicate state.
@MainActor
@Observable
final class AppUpdater {
	enum BuildKind: Equatable {
		case debug
		case perf
		case release

		static var current: BuildKind {
			#if AGENTDECK_PERF
			.perf
			#elseif DEBUG
			.debug
			#else
			.release
			#endif
		}
	}

	static let feedURLInfoKey = "SUFeedURL"
	static let publicEDKeyInfoKey = "SUPublicEDKey"
	static let systemProfilingInfoKey = "SUEnableSystemProfiling"
	static let unconfiguredAutomaticUpdateKeys = [
		"SUEnableAutomaticChecks",
		"SUAutomaticallyUpdate",
		"SUScheduledCheckInterval",
		"SUAllowsAutomaticUpdates",
	]

	@ObservationIgnored private let controller: (any UpdaterControlling)?
	@ObservationIgnored private var observationToken: UpdaterObservationToken?
	@ObservationIgnored private var userDriverDelegate: AppUpdaterUserDriverDelegate?

	/// True when a scheduled background check found an update that Sparkle did
	/// not immediately focus (gentle reminder). Reset once the user sees the
	/// update window or the update session finishes.
	private(set) var hasPendingUpdate = false

	var isAvailable: Bool {
		controller != nil
	}

	var canCheckForUpdates: Bool {
		access(keyPath: \.canCheckForUpdates)
		return controller?.canCheckForUpdates ?? false
	}

	var automaticallyChecksForUpdates: Bool {
		get {
			access(keyPath: \.automaticallyChecksForUpdates)
			return controller?.automaticallyChecksForUpdates ?? false
		}
		set {
			controller?.automaticallyChecksForUpdates = newValue
		}
	}

	var automaticallyDownloadsUpdates: Bool {
		get {
			access(keyPath: \.automaticallyDownloadsUpdates)
			return controller?.automaticallyDownloadsUpdates ?? false
		}
		set {
			controller?.automaticallyDownloadsUpdates = newValue
		}
	}

	var allowsAutomaticUpdates: Bool {
		access(keyPath: \.allowsAutomaticUpdates)
		return controller?.allowsAutomaticUpdates ?? false
	}

	var lastUpdateCheckDate: Date? {
		access(keyPath: \.lastUpdateCheckDate)
		return controller?.lastUpdateCheckDate
	}

	convenience init(
		bundle: Bundle = .main,
		buildKind: BuildKind = .current,
		environment: [String: String] = ProcessInfo.processInfo.environment,
		factory: any UpdaterControllerFactory = SparkleUpdaterControllerFactory()
	) {
		self.init(
			infoDictionary: bundle.infoDictionary,
			buildKind: buildKind,
			environment: environment,
			factory: factory
		)
	}

	init(
		infoDictionary: [String: Any]?,
		buildKind: BuildKind = .current,
		environment: [String: String] = ProcessInfo.processInfo.environment,
		factory: any UpdaterControllerFactory = SparkleUpdaterControllerFactory()
	) {
		guard Self.shouldCreateController(
			infoDictionary: infoDictionary,
			buildKind: buildKind,
			environment: environment
		) else {
			controller = nil
			observationToken = nil
			userDriverDelegate = nil
			return
		}
		let driverDelegate = AppUpdaterUserDriverDelegate()
		let created = factory.makeController(userDriverDelegate: driverDelegate)
		controller = created
		userDriverDelegate = driverDelegate
		driverDelegate.owner = self
		observationToken = created.observeChanges { [weak self] property in
			self?.notifyChange(for: property)
		}
	}

	func checkForUpdates() {
		controller?.checkForUpdates()
	}

	var supportsGentleScheduledUpdateReminders: Bool {
		true
	}

	func shouldHandleShowingScheduledUpdate(inImmediateFocus immediateFocus: Bool) -> Bool {
		immediateFocus
	}

	func willHandleShowingUpdate(handleShowingUpdate: Bool) {
		if !handleShowingUpdate {
			hasPendingUpdate = true
		}
	}

	func didReceiveUserAttentionForUpdate() {
		hasPendingUpdate = false
	}

	func willFinishUpdateSession() {
		hasPendingUpdate = false
	}

	private func notifyChange(for property: UpdaterObservedProperty) {
		switch property {
		case .canCheckForUpdates:
			withMutation(keyPath: \.canCheckForUpdates) {}
		case .automaticallyChecksForUpdates:
			withMutation(keyPath: \.automaticallyChecksForUpdates) {}
		case .automaticallyDownloadsUpdates:
			withMutation(keyPath: \.automaticallyDownloadsUpdates) {}
		case .allowsAutomaticUpdates:
			withMutation(keyPath: \.allowsAutomaticUpdates) {}
		case .lastUpdateCheckDate:
			withMutation(keyPath: \.lastUpdateCheckDate) {}
		}
	}

	static func shouldCreateController(
		infoDictionary: [String: Any]?,
		buildKind: BuildKind = .current,
		environment: [String: String] = ProcessInfo.processInfo.environment
	) -> Bool {
		guard buildKind == .release else { return false }
		guard environment["XCTestConfigurationFilePath"] == nil else { return false }
		return hasRequiredKeys(in: infoDictionary)
	}

	static func hasRequiredKeys(in infoDictionary: [String: Any]?) -> Bool {
		guard let infoDictionary else { return false }
		return nonEmptyInfoString(forKey: feedURLInfoKey, in: infoDictionary) != nil
			&& nonEmptyInfoString(forKey: publicEDKeyInfoKey, in: infoDictionary) != nil
	}

	private static func nonEmptyInfoString(forKey key: String, in infoDictionary: [String: Any]) -> String? {
		guard let raw = infoDictionary[key] as? String else { return nil }
		let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
		return trimmed.isEmpty ? nil : trimmed
	}
}
