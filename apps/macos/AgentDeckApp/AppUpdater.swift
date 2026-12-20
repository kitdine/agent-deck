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

@MainActor
private final class SparkleUpdaterController: UpdaterControlling {
	private let controller: SPUStandardUpdaterController

	init(userDriverDelegate: (any SPUStandardUserDriverDelegate)?) {
		controller = SPUStandardUpdaterController(
			startingUpdater: true,
			updaterDelegate: nil,
			userDriverDelegate: userDriverDelegate
		)
	}

	var canCheckForUpdates: Bool {
		controller.updater.canCheckForUpdates
	}

	var automaticallyChecksForUpdates: Bool {
		get { controller.updater.automaticallyChecksForUpdates }
		set { controller.updater.automaticallyChecksForUpdates = newValue }
	}

	var automaticallyDownloadsUpdates: Bool {
		get { controller.updater.automaticallyDownloadsUpdates }
		set { controller.updater.automaticallyDownloadsUpdates = newValue }
	}

	var allowsAutomaticUpdates: Bool {
		controller.updater.allowsAutomaticUpdates
	}

	var lastUpdateCheckDate: Date? {
		controller.updater.lastUpdateCheckDate
	}

	func checkForUpdates() {
		controller.checkForUpdates(nil)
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
