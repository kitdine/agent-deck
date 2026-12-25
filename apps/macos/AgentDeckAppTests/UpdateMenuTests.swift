import AppKit
import Foundation
import Observation
import os
import XCTest
@testable import AgentDeck

@MainActor
private final class MenuStubUpdaterController: UpdaterControlling {
	private let observers = OSAllocatedUnfairLock<[UUID: @MainActor @Sendable (UpdaterObservedProperty) -> Void]>(
		initialState: [:]
	)

	var canCheckForUpdates = true {
		didSet { notify(.canCheckForUpdates) }
	}
	var automaticallyChecksForUpdates = false {
		didSet {
			automaticallyChecksForUpdatesWriteCount += 1
			notify(.automaticallyChecksForUpdates)
		}
	}
	var automaticallyDownloadsUpdates = false {
		didSet {
			automaticallyDownloadsUpdatesWriteCount += 1
			notify(.automaticallyDownloadsUpdates)
		}
	}
	var allowsAutomaticUpdates = true {
		didSet { notify(.allowsAutomaticUpdates) }
	}
	var lastUpdateCheckDate: Date? {
		didSet { notify(.lastUpdateCheckDate) }
	}

	var onCheckForUpdates: (() -> Void)?
	private(set) var checkForUpdatesCallCount = 0
	private(set) var automaticallyChecksForUpdatesWriteCount = 0
	private(set) var automaticallyDownloadsUpdatesWriteCount = 0

	func seedPreferences(automaticallyChecks: Bool, automaticallyDownloads: Bool) {
		automaticallyChecksForUpdates = automaticallyChecks
		automaticallyDownloadsUpdates = automaticallyDownloads
		automaticallyChecksForUpdatesWriteCount = 0
		automaticallyDownloadsUpdatesWriteCount = 0
	}

	func checkForUpdates() {
		checkForUpdatesCallCount += 1
		onCheckForUpdates?()
	}

	func observeChanges(
		_ onChange: @escaping @MainActor @Sendable (UpdaterObservedProperty) -> Void
	) -> UpdaterObservationToken {
		let id = UUID()
		observers.withLock { $0[id] = onChange }
		let observers = self.observers
		return UpdaterObservationToken {
			_ = observers.withLock { $0.removeValue(forKey: id) }
		}
	}

	private func notify(_ property: UpdaterObservedProperty) {
		let snapshot = observers.withLock { Array($0.values) }
		for observer in snapshot {
			observer(property)
		}
	}
}

@MainActor
private final class MenuSpyUpdaterControllerFactory: UpdaterControllerFactory {
	private(set) var creationCount = 0
	private(set) var lastCreated: MenuStubUpdaterController?
	weak var lastUserDriverDelegate: AnyObject?

	func makeController(userDriverDelegate: AnyObject?) -> any UpdaterControlling {
		creationCount += 1
		lastUserDriverDelegate = userDriverDelegate
		let controller = MenuStubUpdaterController()
		lastCreated = controller
		return controller
	}
}

/// Offline `NSCoder` fixture for decoding Sparkle's `SPUUserUpdateState`
/// without creating a real `SPUUpdater` or touching the network.
private final class UpdateStateFixtureCoder: NSCoder {
	private let stageValue: Int
	private let userInitiatedValue: Bool

	init(stage: Int = 0, userInitiated: Bool) {
		stageValue = stage
		userInitiatedValue = userInitiated
		super.init()
	}

	override var allowsKeyedCoding: Bool { true }

	override func decodeInteger(forKey key: String) -> Int {
		stageValue
	}

	override func decodeBool(forKey key: String) -> Bool {
		userInitiatedValue
	}
}

/// Invokes the actual `SPUStandardUserDriverDelegate` Objective-C protocol
/// methods on the delegate instance captured by `UpdaterControllerFactory`,
/// ensuring tests exercise the real delegate bridge rather than bypassing it.
@MainActor
private struct SparkleUserDriverDelegateInvoker {
	let target: NSObject

	func supportsGentleScheduledUpdateReminders() throws -> Bool {
		let selector = NSSelectorFromString("supportsGentleScheduledUpdateReminders")
		XCTAssertTrue(target.responds(to: selector))
		let imp = try XCTUnwrap(target.method(for: selector))
		typealias Fn = @convention(c) (AnyObject, Selector) -> ObjCBool
		return unsafeBitCast(imp, to: Fn.self)(target, selector).boolValue
	}

	func shouldHandleShowingScheduledUpdate(_ update: AnyObject, inImmediateFocus immediateFocus: Bool) throws -> Bool {
		let selector = NSSelectorFromString("standardUserDriverShouldHandleShowingScheduledUpdate:andInImmediateFocus:")
		XCTAssertTrue(target.responds(to: selector))
		let imp = try XCTUnwrap(target.method(for: selector))
		typealias Fn = @convention(c) (AnyObject, Selector, AnyObject, ObjCBool) -> ObjCBool
		return unsafeBitCast(imp, to: Fn.self)(target, selector, update, ObjCBool(immediateFocus)).boolValue
	}

	func willHandleShowingUpdate(_ handleShowingUpdate: Bool, forUpdate update: AnyObject, state: AnyObject) throws {
		let selector = NSSelectorFromString("standardUserDriverWillHandleShowingUpdate:forUpdate:state:")
		XCTAssertTrue(target.responds(to: selector))
		let imp = try XCTUnwrap(target.method(for: selector))
		typealias Fn = @convention(c) (AnyObject, Selector, ObjCBool, AnyObject, AnyObject) -> Void
		unsafeBitCast(imp, to: Fn.self)(target, selector, ObjCBool(handleShowingUpdate), update, state)
	}

	func didReceiveUserAttention(forUpdate update: AnyObject) throws {
		let selector = NSSelectorFromString("standardUserDriverDidReceiveUserAttentionForUpdate:")
		XCTAssertTrue(target.responds(to: selector))
		let imp = try XCTUnwrap(target.method(for: selector))
		typealias Fn = @convention(c) (AnyObject, Selector, AnyObject) -> Void
		unsafeBitCast(imp, to: Fn.self)(target, selector, update)
	}

	func willFinishUpdateSession() throws {
		let selector = NSSelectorFromString("standardUserDriverWillFinishUpdateSession")
		XCTAssertTrue(target.responds(to: selector))
		let imp = try XCTUnwrap(target.method(for: selector))
		typealias Fn = @convention(c) (AnyObject, Selector) -> Void
		unsafeBitCast(imp, to: Fn.self)(target, selector)
	}
}

@MainActor
final class UpdateMenuTests: XCTestCase {
	nonisolated(unsafe) private var previousLocale: String?

	override func setUp() {
		super.setUp()
		previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
	}

	override func tearDown() {
		if let previousLocale {
			setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1)
		} else {
			unsetenv("AGENTDECK_TEST_LOCALE")
		}
		super.tearDown()
	}

	private func makeAvailableUpdater() throws -> (
		AppUpdater,
		MenuStubUpdaterController,
		MenuSpyUpdaterControllerFactory,
		SparkleUserDriverDelegateInvoker
	) {
		let factory = MenuSpyUpdaterControllerFactory()
		let updater = AppUpdater(
			infoDictionary: [
				AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml",
				AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			],
			buildKind: .release,
			environment: [:],
			factory: factory
		)
		let stub = try XCTUnwrap(factory.lastCreated)
		let delegate = try XCTUnwrap(factory.lastUserDriverDelegate as? NSObject)
		return (updater, stub, factory, SparkleUserDriverDelegateInvoker(target: delegate))
	}

	private func makeEmptyAppcastItem() throws -> AnyObject {
		let itemClass: AnyClass = try XCTUnwrap(NSClassFromString("SUAppcastItem"))
		let selector = NSSelectorFromString("emptyAppcastItem")
		let unmanaged = try XCTUnwrap((itemClass as AnyObject).perform(selector))
		return unmanaged.takeUnretainedValue()
	}

	private func makeUpdateState(userInitiated: Bool) throws -> AnyObject {
		let stateClass = try XCTUnwrap(NSClassFromString("SPUUserUpdateState") as? (NSObject & NSCoding).Type)
		let coder = UpdateStateFixtureCoder(userInitiated: userInitiated)
		return try XCTUnwrap(stateClass.init(coder: coder))
	}

	private func makeMenuController(
		updaterProvider: @escaping @MainActor () -> AppUpdater?,
		activateApp: @escaping @MainActor () -> Void = {}
	) async -> MenuBarItemController {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		return MenuBarItemController(
			model: model,
			openSettings: {},
			appUpdater: updaterProvider,
			activateApp: activateApp,
			itemScreens: { [] }
		)
	}

	private func updateItem(in menu: NSMenu) -> NSMenuItem? {
		menu.items.first { item in
			item.title == t(DesktopCopy.menuCheckForUpdates) || item.title == t(DesktopCopy.menuUpdateAvailable)
		}
	}

	private func invoke(_ item: NSMenuItem) throws {
		let action = try XCTUnwrap(item.action)
		_ = (item.target as AnyObject?)?.perform(action, with: item)
	}

	func testMenuItemOmittedWhenUpdaterIsUnavailableOrAbsent() async {
		// 1. Explicit nil updater.
		let nilController = await makeMenuController(updaterProvider: { nil })
		let nilMenu = nilController.buildMenu()
		XCTAssertNil(updateItem(in: nilMenu))
		XCTAssertEqual(
			nilMenu.items.map { $0.isSeparatorItem ? "---" : $0.title },
			[
				t(DesktopCopy.menuShows),
				"---",
				t(DesktopCopy.menuSettings),
				t(DesktopCopy.menuAbout),
				"---",
				t(DesktopCopy.menuQuit),
			]
		)

		// 2. Unavailable updater (missing Sparkle keys).
		let factory = MenuSpyUpdaterControllerFactory()
		let unavailable = AppUpdater(infoDictionary: [:], buildKind: .release, environment: [:], factory: factory)
		XCTAssertFalse(unavailable.isAvailable)
		XCTAssertEqual(factory.creationCount, 0)
		let unavailableController = await makeMenuController(updaterProvider: { unavailable })
		XCTAssertNil(updateItem(in: unavailableController.buildMenu()))

		// 3. Default provider reading the hosted Debug test AppDelegate's AppUpdater.
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let defaultController = MenuBarItemController(
			model: model,
			openSettings: {},
			itemScreens: { [] }
		)
		XCTAssertNil(updateItem(in: defaultController.buildMenu()))
	}

	func testMenuItemAppearsBetweenSettingsAndAboutWithExpectedBilingualTitles() async throws {
		let (updater, _, _, bridge) = try makeAvailableUpdater()
		let item = try makeEmptyAppcastItem()
		let scheduledState = try makeUpdateState(userInitiated: false)
		let controller = await makeMenuController(updaterProvider: { updater })

		// English normal state.
		let enMenu = controller.buildMenu()
		XCTAssertEqual(
			enMenu.items.map { $0.isSeparatorItem ? "---" : $0.title },
			[
				t(DesktopCopy.menuShows),
				"---",
				t(DesktopCopy.menuSettings),
				"Check for Updates…",
				t(DesktopCopy.menuAbout),
				"---",
				t(DesktopCopy.menuQuit),
			]
		)
		let enItem = try XCTUnwrap(updateItem(in: enMenu))
		XCTAssertEqual(enItem.keyEquivalent, "")
		XCTAssertTrue(enItem.isEnabled)
		enMenu.update()
		XCTAssertTrue(enItem.isEnabled)

		// Simplified Chinese normal & pending-update states via real Sparkle delegate bridge.
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		XCTAssertEqual(try XCTUnwrap(updateItem(in: controller.buildMenu())).title, "检查更新…")

		try bridge.willHandleShowingUpdate(false, forUpdate: item, state: scheduledState)
		XCTAssertEqual(try XCTUnwrap(updateItem(in: controller.buildMenu())).title, "有可用更新…")
	}

	func testMenuItemDisabledWhenCanCheckForUpdatesIsFalseAndClicksNeverWriteAutomaticPreferences() async throws {
		let (updater, stub, _, bridge) = try makeAvailableUpdater()
		let appcastItem = try makeEmptyAppcastItem()
		let scheduledState = try makeUpdateState(userInitiated: false)
		var events: [String] = []
		stub.onCheckForUpdates = { events.append("checkForUpdates") }
		let controller = await makeMenuController(
			updaterProvider: { updater },
			activateApp: { events.append("activate") }
		)

		// Disabled while canCheckForUpdates == false (both direct build & NSMenu validation).
		stub.seedPreferences(automaticallyChecks: false, automaticallyDownloads: false)
		stub.canCheckForUpdates = false
		let disabledMenu = controller.buildMenu()
		let disabledItem = try XCTUnwrap(updateItem(in: disabledMenu))
		XCTAssertFalse(disabledItem.isEnabled)
		disabledMenu.update()
		XCTAssertFalse(disabledItem.isEnabled)
		XCTAssertFalse(controller.validateMenuItem(disabledItem))

		// Invoking the action while disabled must remain a no-op with zero preference writes.
		try invoke(disabledItem)
		XCTAssertEqual(stub.checkForUpdatesCallCount, 0)
		XCTAssertTrue(events.isEmpty)
		XCTAssertEqual(stub.automaticallyChecksForUpdatesWriteCount, 0)
		XCTAssertEqual(stub.automaticallyDownloadsUpdatesWriteCount, 0)

		// Clicking normal "Check for Updates…" when automatic checks are off/unanswered
		// must activate then check once without writing either automatic preference.
		stub.canCheckForUpdates = true
		let normalOffMenu = controller.buildMenu()
		let normalOffItem = try XCTUnwrap(updateItem(in: normalOffMenu))
		XCTAssertEqual(normalOffItem.title, "Check for Updates…")
		XCTAssertTrue(normalOffItem.isEnabled)
		normalOffMenu.update()
		XCTAssertTrue(normalOffItem.isEnabled)

		try invoke(normalOffItem)
		XCTAssertEqual(stub.checkForUpdatesCallCount, 1)
		XCTAssertEqual(events, ["activate", "checkForUpdates"])
		XCTAssertEqual(stub.automaticallyChecksForUpdatesWriteCount, 0)
		XCTAssertEqual(stub.automaticallyDownloadsUpdatesWriteCount, 0)
		XCTAssertFalse(stub.automaticallyChecksForUpdates)
		XCTAssertFalse(stub.automaticallyDownloadsUpdates)

		// Clicking normal "Check for Updates…" when automatic checks/downloads are already on
		// must likewise leave both preferences untouched with zero setter writes.
		events.removeAll()
		stub.seedPreferences(automaticallyChecks: true, automaticallyDownloads: true)
		let normalOnItem = try XCTUnwrap(updateItem(in: controller.buildMenu()))
		XCTAssertEqual(normalOnItem.title, "Check for Updates…")
		try invoke(normalOnItem)
		XCTAssertEqual(stub.checkForUpdatesCallCount, 2)
		XCTAssertEqual(events, ["activate", "checkForUpdates"])
		XCTAssertEqual(stub.automaticallyChecksForUpdatesWriteCount, 0)
		XCTAssertEqual(stub.automaticallyDownloadsUpdatesWriteCount, 0)
		XCTAssertTrue(stub.automaticallyChecksForUpdates)
		XCTAssertTrue(stub.automaticallyDownloadsUpdates)

		// Clicking "Update Available…" (gentle reminder state) under both off and on
		// initial states must activate then check once with zero preference writes.
		try bridge.willHandleShowingUpdate(false, forUpdate: appcastItem, state: scheduledState)
		for initialEnabled in [false, true] {
			events.removeAll()
			stub.seedPreferences(automaticallyChecks: initialEnabled, automaticallyDownloads: initialEnabled)
			let availableMenu = controller.buildMenu()
			let availableItem = try XCTUnwrap(updateItem(in: availableMenu))
			XCTAssertEqual(availableItem.title, "Update Available…")
			XCTAssertTrue(availableItem.isEnabled)
			availableMenu.update()
			XCTAssertTrue(availableItem.isEnabled)
			XCTAssertTrue(controller.validateMenuItem(availableItem))

			let beforeCalls = stub.checkForUpdatesCallCount
			try invoke(availableItem)
			XCTAssertEqual(stub.checkForUpdatesCallCount, beforeCalls + 1)
			XCTAssertEqual(events, ["activate", "checkForUpdates"])
			XCTAssertEqual(stub.automaticallyChecksForUpdatesWriteCount, 0)
			XCTAssertEqual(stub.automaticallyDownloadsUpdatesWriteCount, 0)
			XCTAssertEqual(stub.automaticallyChecksForUpdates, initialEnabled)
			XCTAssertEqual(stub.automaticallyDownloadsUpdates, initialEnabled)
		}
	}

	func testGentleRemindersThroughSparkleDelegateBridgeCoverAllFiveCallbacksAndObservation() async throws {
		let (updater, _, _, bridge) = try makeAvailableUpdater()
		let appcastItem = try makeEmptyAppcastItem()
		let scheduledState = try makeUpdateState(userInitiated: false)
		let userInitiatedState = try makeUpdateState(userInitiated: true)
		let controller = await makeMenuController(updaterProvider: { updater })

		// 1. supportsGentleScheduledUpdateReminders through the real delegate bridge.
		XCTAssertTrue(try bridge.supportsGentleScheduledUpdateReminders())
		XCTAssertFalse(updater.hasPendingUpdate)

		// 2. immediateFocus == true: delegate returns true; willHandleShowingUpdate(true)
		// leaves hasPendingUpdate == false and menu title "Check for Updates…".
		XCTAssertTrue(try bridge.shouldHandleShowingScheduledUpdate(appcastItem, inImmediateFocus: true))
		try bridge.willHandleShowingUpdate(true, forUpdate: appcastItem, state: scheduledState)
		XCTAssertFalse(updater.hasPendingUpdate)
		XCTAssertEqual(try XCTUnwrap(updateItem(in: controller.buildMenu())).title, "Check for Updates…")

		// User-initiated update presentation (handleShowingUpdate == true) also keeps hasPendingUpdate == false.
		try bridge.willHandleShowingUpdate(true, forUpdate: appcastItem, state: userInitiatedState)
		XCTAssertFalse(updater.hasPendingUpdate)

		// 3. immediateFocus == false: delegate returns false; willHandleShowingUpdate(false)
		// sets hasPendingUpdate = true, notifies Observation, and switches menu title.
		XCTAssertFalse(try bridge.shouldHandleShowingScheduledUpdate(appcastItem, inImmediateFocus: false))
		let becamePending = OSAllocatedUnfairLock(initialState: false)
		let initialPending = withObservationTracking {
			updater.hasPendingUpdate
		} onChange: {
			becamePending.withLock { $0 = true }
		}
		XCTAssertFalse(initialPending)
		try bridge.willHandleShowingUpdate(false, forUpdate: appcastItem, state: scheduledState)
		XCTAssertTrue(becamePending.withLock { $0 })
		XCTAssertTrue(updater.hasPendingUpdate)
		XCTAssertEqual(try XCTUnwrap(updateItem(in: controller.buildMenu())).title, "Update Available…")

		// 4. standardUserDriverDidReceiveUserAttention(forUpdate:) through the real delegate
		// resets hasPendingUpdate = false, notifies Observation, and reverts menu title.
		let clearedByAttention = OSAllocatedUnfairLock(initialState: false)
		let beforeAttention = withObservationTracking {
			updater.hasPendingUpdate
		} onChange: {
			clearedByAttention.withLock { $0 = true }
		}
		XCTAssertTrue(beforeAttention)
		try bridge.didReceiveUserAttention(forUpdate: appcastItem)
		XCTAssertTrue(clearedByAttention.withLock { $0 })
		XCTAssertFalse(updater.hasPendingUpdate)
		XCTAssertEqual(try XCTUnwrap(updateItem(in: controller.buildMenu())).title, "Check for Updates…")

		// 5. standardUserDriverWillFinishUpdateSession() through the real delegate
		// resets hasPendingUpdate = false, notifies Observation, and reverts menu title.
		try bridge.willHandleShowingUpdate(false, forUpdate: appcastItem, state: scheduledState)
		XCTAssertTrue(updater.hasPendingUpdate)

		let clearedBySessionFinish = OSAllocatedUnfairLock(initialState: false)
		_ = withObservationTracking {
			updater.hasPendingUpdate
		} onChange: {
			clearedBySessionFinish.withLock { $0 = true }
		}
		try bridge.willFinishUpdateSession()
		XCTAssertTrue(clearedBySessionFinish.withLock { $0 })
		XCTAssertFalse(updater.hasPendingUpdate)
		XCTAssertEqual(try XCTUnwrap(updateItem(in: controller.buildMenu())).title, "Check for Updates…")
	}

	func testUserDriverDelegateOwnedStronglyByUpdaterAndReleasedWithoutRetainCycle() throws {
		let factory = MenuSpyUpdaterControllerFactory()
		var updater: AppUpdater? = AppUpdater(
			infoDictionary: [
				AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml",
				AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			],
			buildKind: .release,
			environment: [:],
			factory: factory
		)
		XCTAssertNotNil(factory.lastUserDriverDelegate)

		updater = nil
		XCTAssertNil(updater)
		XCTAssertNil(factory.lastUserDriverDelegate)
	}
}
