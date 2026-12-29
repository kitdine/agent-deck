import AppKit
import Foundation
import Observation
import os
import XCTest
@testable import AgentDeck

@MainActor
private final class StubUpdaterController: UpdaterControlling {
	private let observers = OSAllocatedUnfairLock<[UUID: @MainActor @Sendable (UpdaterObservedProperty) -> Void]>(
		initialState: [:]
	)

	var canCheckForUpdates = true {
		didSet { notify(.canCheckForUpdates) }
	}
	var automaticallyChecksForUpdates = false {
		didSet { notify(.automaticallyChecksForUpdates) }
	}
	var automaticallyDownloadsUpdates = false {
		didSet { notify(.automaticallyDownloadsUpdates) }
	}
	var allowsAutomaticUpdates = true {
		didSet { notify(.allowsAutomaticUpdates) }
	}
	var lastUpdateCheckDate: Date? {
		didSet { notify(.lastUpdateCheckDate) }
	}
	private(set) var checkForUpdatesCallCount = 0

	var activeObserverCount: Int {
		observers.withLock { $0.count }
	}

	func checkForUpdates() {
		checkForUpdatesCallCount += 1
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

private final class KVOUpdaterFixture: NSObject, @unchecked Sendable {
	@objc dynamic var canCheckForUpdates = true
	@objc dynamic var automaticallyChecksForUpdates = false
	@objc dynamic var automaticallyDownloadsUpdates = false
	@objc dynamic var allowsAutomaticUpdates = true
	@objc dynamic var lastUpdateCheckDate: Date?
}

@MainActor
private final class SpyUpdaterControllerFactory: UpdaterControllerFactory {
	private(set) var creationCount = 0
	private(set) var lastCreated: StubUpdaterController?

	func makeController(userDriverDelegate: AnyObject?) -> any UpdaterControlling {
		creationCount += 1
		let controller = StubUpdaterController()
		lastCreated = controller
		return controller
	}
}

@MainActor
final class AppUpdaterTests: XCTestCase {
	private var temporaryDirectories: [URL] = []

	override func tearDown() {
		for directory in temporaryDirectories {
			try? FileManager.default.removeItem(at: directory)
		}
		temporaryDirectories.removeAll()
		super.tearDown()
	}

	private func makeTestBundle(info: [String: Any]) throws -> Bundle {
		let root = FileManager.default.temporaryDirectory
			.appendingPathComponent("agentdeck-appupdater-bundle-\(UUID().uuidString)", isDirectory: true)
		let contents = root.appendingPathComponent("Fixture.bundle/Contents", isDirectory: true)
		try FileManager.default.createDirectory(at: contents, withIntermediateDirectories: true)
		temporaryDirectories.append(root)

		var plist: [String: Any] = [
			"CFBundleIdentifier": "com.kitdine.agentdeck.test.\(UUID().uuidString.lowercased())",
			"CFBundleName": "Fixture",
			"CFBundleInfoDictionaryVersion": "6.0",
			"CFBundlePackageType": "BNDL",
			"CFBundleShortVersionString": "0.11.0",
			"CFBundleVersion": "110099",
		]
		for (key, value) in info {
			plist[key] = value
		}
		let data = try PropertyListSerialization.data(fromPropertyList: plist, format: .xml, options: 0)
		try data.write(to: contents.appendingPathComponent("Info.plist"))
		return try XCTUnwrap(Bundle(url: root.appendingPathComponent("Fixture.bundle", isDirectory: true)))
	}

	private func withUpdateDefaults(_ perform: (UserDefaults, String) throws -> Void) throws {
		let domain = "test.sparkle.\(UUID().uuidString)"
		let inherited = "test.global.\(UUID().uuidString)"
		let defaults = try XCTUnwrap(UserDefaults(suiteName: domain))
		// A second, lower-priority suite stands in for the global domain.
		defaults.setPersistentDomain([
			"SUEnableAutomaticChecks": true, "SUAutomaticallyUpdate": true,
			"SUHasLaunchedBefore": true, "SUSendProfileInfo": true,
			"SUFeedURL": "https://untrusted.invalid/appcast.xml",
		], forName: inherited)
		defaults.addSuite(named: inherited)
		defer {
			defaults.removeSuite(named: inherited)
			defaults.removePersistentDomain(forName: inherited)
			defaults.removePersistentDomain(forName: domain)
		}
		XCTAssertTrue(defaults.bool(forKey: "SUEnableAutomaticChecks"))
		XCTAssertTrue(defaults.bool(forKey: "SUAutomaticallyUpdate"))
		XCTAssertNil(defaults.persistentDomain(forName: domain)?["SUEnableAutomaticChecks"])
		try perform(defaults, domain)
	}

	func testInheritedConsentCannotScheduleOrPreselectDownloadsAndManualCheckDoesNotAnswer() throws {
		try withUpdateDefaults { defaults, domain in
			let policy = SparkleUpdatePolicy(defaults: defaults, domain: domain, feed: "http://localhost:8000/appcast.xml")
			XCTAssertEqual(policy.prepare(), .manualOnly)
			XCTAssertFalse(policy.allowsCheck(manual: false, downloading: false))
			XCTAssertFalse(defaults.bool(forKey: "SUAutomaticallyUpdate"))
			XCTAssertTrue(policy.allowsCheck(manual: true, downloading: false))
			XCTAssertNil(defaults.persistentDomain(forName: domain)?["SUEnableAutomaticChecks"])
			XCTAssertEqual(policy.prepare(), .prompt)
			XCTAssertFalse(policy.allowsCheck(manual: false, downloading: true))
			XCTAssertTrue(defaults.bool(forKey: "SUSendProfileInfo"))
			XCTAssertEqual(policy.profileKeys, [])
			XCTAssertEqual(policy.feed, "http://localhost:8000/appcast.xml")
			for selector in ["updater:mayPerformUpdateCheck:error:", "allowedSystemProfileKeysForUpdater:", "feedURLStringForUpdater:"] {
				XCTAssertTrue(policy.responds(to: NSSelectorFromString(selector)), selector)
			}
		}
	}

	func testOnlyAppAnswersEnableChecksAndDownloadsAndSurviveRelaunch() throws {
		try withUpdateDefaults { defaults, domain in
			for checks in [true, false] {
				for downloads in [true, false] {
					defaults.set(checks, forKey: "SUEnableAutomaticChecks")
					defaults.set(downloads, forKey: "SUAutomaticallyUpdate")
					let policy = SparkleUpdatePolicy(defaults: defaults, domain: domain, feed: "https://example.invalid")
					XCTAssertEqual(policy.prepare(), .standard)
					XCTAssertEqual(policy.allowsCheck(manual: false, downloading: false), checks)
					XCTAssertEqual(policy.allowsCheck(manual: false, downloading: true), checks && downloads)
					XCTAssertTrue(policy.allowsCheck(manual: true, downloading: false))
					let saved = defaults.persistentDomain(forName: domain)
					XCTAssertEqual(saved?["SUEnableAutomaticChecks"] as? Bool, checks)
					XCTAssertEqual(saved?["SUAutomaticallyUpdate"] as? Bool, downloads)
				}
			}
			defaults.set(true, forKey: "SUEnableAutomaticChecks")
			defaults.removeObject(forKey: "SUAutomaticallyUpdate")
			let policy = SparkleUpdatePolicy(defaults: defaults, domain: domain, feed: "https://example.invalid")
			XCTAssertEqual(policy.prepare(), .standard)
			XCTAssertTrue(policy.allowsCheck(manual: false, downloading: false))
			XCTAssertFalse(policy.allowsCheck(manual: false, downloading: true))
			XCTAssertFalse(defaults.bool(forKey: "SUAutomaticallyUpdate"))
		}
	}

	func testManagedUpdateSettingsDoNotGrantPermissionOrChangeSavedAnswers() throws {
		try withUpdateDefaults { defaults, domain in
			defaults.set(true, forKey: "SUEnableAutomaticChecks")
			for key in ["SUEnableAutomaticChecks", "SUAutomaticallyUpdate"] {
				let policy = SparkleUpdatePolicy(defaults: defaults, domain: domain, feed: "https://example.invalid", forced: { $0 == key })
				XCTAssertEqual(policy.prepare(), .blocked)
				XCTAssertFalse(policy.allowsCheck(manual: false, downloading: false))
				XCTAssertFalse(policy.allowsCheck(manual: true, downloading: false))
				XCTAssertEqual(defaults.persistentDomain(forName: domain)?["SUEnableAutomaticChecks"] as? Bool, true)
				XCTAssertNil(defaults.persistentDomain(forName: domain)?["SUAutomaticallyUpdate"])
			}
		}
	}

	func testSettingsCommitWhilePromptIsVisibleClosesItAndIgnoresStaleReply() throws {
		try withUpdateDefaults { defaults, domain in
			let policy = SparkleUpdatePolicy(defaults: defaults, domain: domain, feed: "https://example.invalid")
			defaults.set(true, forKey: "SUHasLaunchedBefore")
			var events: [String] = []
			var session: SparkleUpdateSession!
			session = SparkleUpdateSession(
				startup: policy.prepare(),
				save: { checks, downloads in
					defaults.set(checks, forKey: "SUEnableAutomaticChecks")
					if let downloads { defaults.set(downloads, forKey: "SUAutomaticallyUpdate") }
					events.append("saved")
				},
				dismiss: {
					XCTAssertTrue(policy.allowsCheck(manual: false, downloading: false))
					events.append("dismissed")
					// Closing a window can deliver a reply synchronously.
					session.reply(checks: false, downloads: true)
				},
				start: { events.append("started") }
			)
			defer { session = nil }
			XCTAssertEqual(session.startup, .prompt)
			XCTAssertFalse(policy.allowsCheck(manual: false, downloading: false))
			session.checkForUpdates(focus: { events.append("focused") }, check: { XCTFail("unexpected request") })
			XCTAssertEqual(events, ["focused"])
			session.setChecks(true)
			XCTAssertEqual(defaults.persistentDomain(forName: domain)?["SUEnableAutomaticChecks"] as? Bool, true)
			XCTAssertEqual(events, ["focused", "saved", "dismissed", "started"])
			session.reply(checks: false, downloads: true)
			XCTAssertEqual(events, ["focused", "saved", "dismissed", "started"])
			XCTAssertTrue(policy.allowsCheck(manual: false, downloading: false))
			XCTAssertFalse(policy.allowsCheck(manual: false, downloading: true))
			XCTAssertEqual(session.startup, .standard)
			session.setChecks(false)
			XCTAssertEqual(defaults.persistentDomain(forName: domain)?["SUEnableAutomaticChecks"] as? Bool, false)
			XCTAssertEqual(events, ["focused", "saved", "dismissed", "started", "saved"])
		}
	}

	func testPermissionReplyCommitsOnceAndSettingsCanStillChangeIt() throws {
		try withUpdateDefaults { defaults, domain in
			defaults.set(true, forKey: "SUHasLaunchedBefore")
			let policy = SparkleUpdatePolicy(defaults: defaults, domain: domain, feed: "https://example.invalid")
			var starts = 0
			let session = SparkleUpdateSession(
				startup: policy.prepare(),
				save: { checks, downloads in
					defaults.set(checks, forKey: "SUEnableAutomaticChecks")
					if let downloads { defaults.set(downloads, forKey: "SUAutomaticallyUpdate") }
				},
				dismiss: { XCTFail("Sparkle closes its own answered prompt") },
				start: { starts += 1 }
			)
			session.reply(checks: true, downloads: true)
			session.reply(checks: false, downloads: false)
			XCTAssertTrue(policy.allowsCheck(manual: false, downloading: true))
			session.setChecks(false)
			XCTAssertFalse(policy.allowsCheck(manual: false, downloading: false))
			XCTAssertEqual(defaults.persistentDomain(forName: domain)?["SUAutomaticallyUpdate"] as? Bool, true)
			XCTAssertEqual(starts, 1)
		}
	}

	func testManualCheckStartsOnceWithoutAnsweringAndBlockedSessionStaysIdle() {
		for startup in [SparkleUpdatePolicy.Startup.manualOnly, .blocked] {
			var events: [String] = []
			let session = SparkleUpdateSession(
				startup: startup,
				save: { _, _ in XCTFail("no permission answer") },
				dismiss: { XCTFail("no prompt") },
				start: { events.append("started") }
			)
			for _ in 0..<2 {
				session.checkForUpdates(focus: { XCTFail("no prompt") }, check: { events.append("checked") })
			}
			if startup == .blocked { session.setChecks(true) }
			XCTAssertEqual(events, startup == .blocked ? [] : ["started", "checked", "checked"])
		}
	}

	func testDebugBuildAndHostedTestEnvironmentNeverCreateController() throws {
		let delegate = try XCTUnwrap(NSApp.delegate as? AgentDeckApplicationDelegate)
		let liveUpdater = try XCTUnwrap(delegate.appUpdater)
		XCTAssertFalse(liveUpdater.isAvailable)

		let defaultFactory = SpyUpdaterControllerFactory()
		let mainUpdater = AppUpdater(bundle: .main, factory: defaultFactory)
		XCTAssertFalse(mainUpdater.isAvailable)
		XCTAssertEqual(defaultFactory.creationCount, 0)

		// Even with both Sparkle keys present and no XCTest environment marker,
		// the production default BuildKind.current in a Debug build must reject
		// controller creation.
		let configuredBundle = try makeTestBundle(info: [
			AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml",
			AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		])

		let debugFactory = SpyUpdaterControllerFactory()
		let debugUpdater = AppUpdater(
			bundle: configuredBundle,
			environment: [:],
			factory: debugFactory
		)
		XCTAssertFalse(debugUpdater.isAvailable)
		XCTAssertEqual(debugFactory.creationCount, 0)

		let perfFactory = SpyUpdaterControllerFactory()
		let perfUpdater = AppUpdater(
			bundle: configuredBundle,
			buildKind: .perf,
			environment: [:],
			factory: perfFactory
		)
		XCTAssertFalse(perfUpdater.isAvailable)
		XCTAssertEqual(perfFactory.creationCount, 0)

		let hostedTestFactory = SpyUpdaterControllerFactory()
		let hostedTestUpdater = AppUpdater(
			bundle: configuredBundle,
			buildKind: .release,
			environment: ["XCTestConfigurationFilePath": "/private/tmp/fixture.xctestconfiguration"],
			factory: hostedTestFactory
		)
		XCTAssertFalse(hostedTestUpdater.isAvailable)
		XCTAssertEqual(hostedTestFactory.creationCount, 0)
	}

	func testLocalReleaseWithoutInjectedKeysNeverCreatesController() throws {
		let mainInfo = try XCTUnwrap(Bundle.main.infoDictionary)
		let mainFactory = SpyUpdaterControllerFactory()
		let localReleaseFromMain = AppUpdater(
			infoDictionary: mainInfo,
			buildKind: .release,
			environment: [:],
			factory: mainFactory
		)
		XCTAssertFalse(localReleaseFromMain.isAvailable)
		XCTAssertEqual(mainFactory.creationCount, 0)

		let bundleWithoutKeys = try makeTestBundle(info: [:])
		let bundleFactory = SpyUpdaterControllerFactory()
		let localReleaseFromBundle = AppUpdater(
			bundle: bundleWithoutKeys,
			buildKind: .release,
			environment: [:],
			factory: bundleFactory
		)
		XCTAssertFalse(localReleaseFromBundle.isAvailable)
		XCTAssertEqual(bundleFactory.creationCount, 0)
	}

	func testMissingOrBlankEitherSparkleKeyNeverCreatesController() throws {
		let incompleteConfigs: [[String: Any]] = [
			[AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml"],
			[AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="],
			[
				AppUpdater.feedURLInfoKey: "   ",
				AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			],
			[
				AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml",
				AppUpdater.publicEDKeyInfoKey: "\n\t ",
			],
		]

		for config in incompleteConfigs {
			let bundle = try makeTestBundle(info: config)
			let factory = SpyUpdaterControllerFactory()
			let updater = AppUpdater(
				bundle: bundle,
				buildKind: .release,
				environment: [:],
				factory: factory
			)
			XCTAssertFalse(updater.isAvailable, "expected unavailable for \(config)")
			XCTAssertEqual(factory.creationCount, 0, "expected zero controllers for \(config)")
			XCTAssertFalse(updater.canCheckForUpdates)
			XCTAssertNil(updater.lastUpdateCheckDate)
			updater.checkForUpdates()
		}
	}

	func testConfiguredReleaseTestBundleCreatesControllerOnlyThroughStubFactory() throws {
		let bundle = try makeTestBundle(info: [
			AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml",
			AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		])
		let factory = SpyUpdaterControllerFactory()
		let updater = AppUpdater(
			bundle: bundle,
			buildKind: .release,
			environment: [:],
			factory: factory
		)

		XCTAssertTrue(updater.isAvailable)
		XCTAssertEqual(factory.creationCount, 1)
		let stub = try XCTUnwrap(factory.lastCreated)

		let checkedAt = Date(timeIntervalSince1970: 1_700_000_000)
		stub.lastUpdateCheckDate = checkedAt
		XCTAssertEqual(updater.lastUpdateCheckDate, checkedAt)
		XCTAssertTrue(updater.canCheckForUpdates)
		XCTAssertTrue(updater.allowsAutomaticUpdates)

		updater.automaticallyChecksForUpdates = true
		updater.automaticallyDownloadsUpdates = true
		XCTAssertTrue(stub.automaticallyChecksForUpdates)
		XCTAssertTrue(stub.automaticallyDownloadsUpdates)

		updater.checkForUpdates()
		XCTAssertEqual(stub.checkForUpdatesCallCount, 1)
	}

	func testObservationTrackingNotifiesForEveryBridgedPropertyAndReadsUpdatedValue() throws {
		let bundle = try makeTestBundle(info: [
			AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml",
			AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		])
		let factory = SpyUpdaterControllerFactory()
		let updater = AppUpdater(
			bundle: bundle,
			buildKind: .release,
			environment: [:],
			factory: factory
		)
		let stub = try XCTUnwrap(factory.lastCreated)
		XCTAssertEqual(stub.activeObserverCount, 1)

		func assertObservation<Value: Equatable>(
			label: String,
			read: () -> Value,
			expectedBefore: Value,
			expectedAfter: Value,
			mutate: () -> Void
		) {
			let changed = OSAllocatedUnfairLock(initialState: false)
			let before = withObservationTracking {
				read()
			} onChange: {
				changed.withLock { $0 = true }
			}
			XCTAssertEqual(before, expectedBefore, "\(label) initial value")
			XCTAssertFalse(changed.withLock { $0 }, "\(label) must not fire before mutation")
			mutate()
			XCTAssertTrue(changed.withLock { $0 }, "\(label) must notify withObservationTracking")
			XCTAssertEqual(read(), expectedAfter, "\(label) updated value")
		}

		// External controller mutations (e.g. Sparkle permission prompt or check cycle).
		assertObservation(
			label: "canCheckForUpdates",
			read: { updater.canCheckForUpdates },
			expectedBefore: true,
			expectedAfter: false,
			mutate: { stub.canCheckForUpdates = false }
		)
		assertObservation(
			label: "automaticallyChecksForUpdates (external)",
			read: { updater.automaticallyChecksForUpdates },
			expectedBefore: false,
			expectedAfter: true,
			mutate: { stub.automaticallyChecksForUpdates = true }
		)
		assertObservation(
			label: "automaticallyDownloadsUpdates (external)",
			read: { updater.automaticallyDownloadsUpdates },
			expectedBefore: false,
			expectedAfter: true,
			mutate: { stub.automaticallyDownloadsUpdates = true }
		)
		assertObservation(
			label: "allowsAutomaticUpdates",
			read: { updater.allowsAutomaticUpdates },
			expectedBefore: true,
			expectedAfter: false,
			mutate: { stub.allowsAutomaticUpdates = false }
		)
		let checkedAt = Date(timeIntervalSince1970: 1_766_200_000)
		assertObservation(
			label: "lastUpdateCheckDate",
			read: { updater.lastUpdateCheckDate },
			expectedBefore: nil,
			expectedAfter: checkedAt,
			mutate: { stub.lastUpdateCheckDate = checkedAt }
		)

		// Writes through AppUpdater go straight to the controller and notify observers.
		assertObservation(
			label: "automaticallyChecksForUpdates (setter)",
			read: { updater.automaticallyChecksForUpdates },
			expectedBefore: true,
			expectedAfter: false,
			mutate: { updater.automaticallyChecksForUpdates = false }
		)
		XCTAssertFalse(stub.automaticallyChecksForUpdates)

		assertObservation(
			label: "automaticallyDownloadsUpdates (setter)",
			read: { updater.automaticallyDownloadsUpdates },
			expectedBefore: true,
			expectedAfter: false,
			mutate: { updater.automaticallyDownloadsUpdates = false }
		)
		XCTAssertFalse(stub.automaticallyDownloadsUpdates)
	}

	func testUnavailableUpdaterDoesNotSubscribeAndDeallocationCancelsObservation() throws {
		// Unavailable updater: no controller, no subscription, reads safe defaults.
		let unavailableBundle = try makeTestBundle(info: [:])
		let unavailableFactory = SpyUpdaterControllerFactory()
		let unavailable = AppUpdater(
			bundle: unavailableBundle,
			buildKind: .release,
			environment: [:],
			factory: unavailableFactory
		)
		let unavailableChanged = OSAllocatedUnfairLock(initialState: false)
		withObservationTracking {
			_ = unavailable.canCheckForUpdates
			_ = unavailable.automaticallyChecksForUpdates
			_ = unavailable.automaticallyDownloadsUpdates
			_ = unavailable.allowsAutomaticUpdates
			_ = unavailable.lastUpdateCheckDate
		} onChange: {
			unavailableChanged.withLock { $0 = true }
		}
		unavailable.automaticallyChecksForUpdates = true
		unavailable.automaticallyDownloadsUpdates = true
		unavailable.checkForUpdates()
		XCTAssertEqual(unavailableFactory.creationCount, 0)
		XCTAssertFalse(unavailableChanged.withLock { $0 })

		// Available updater: releasing AppUpdater cancels its controller observation.
		let configuredBundle = try makeTestBundle(info: [
			AppUpdater.feedURLInfoKey: "https://example.invalid/appcast.xml",
			AppUpdater.publicEDKeyInfoKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		])
		let factory = SpyUpdaterControllerFactory()
		var updater: AppUpdater? = AppUpdater(
			bundle: configuredBundle,
			buildKind: .release,
			environment: [:],
			factory: factory
		)
		let stub = try XCTUnwrap(factory.lastCreated)
		XCTAssertEqual(stub.activeObserverCount, 1)

		updater = nil
		XCTAssertNil(updater)
		XCTAssertEqual(stub.activeObserverCount, 0)

		// Subsequent controller mutations must not crash or deliver to released updater.
		stub.canCheckForUpdates = false
		stub.automaticallyChecksForUpdates = true
		stub.automaticallyDownloadsUpdates = true
		stub.allowsAutomaticUpdates = false
		stub.lastUpdateCheckDate = Date(timeIntervalSince1970: 1_766_200_123)
	}

	func testKVOBridgeForwardsAllPropertiesOntoMainThreadAndStopsAfterCancellation() {
		let fixture = KVOUpdaterFixture()
		var received: [(property: UpdaterObservedProperty, isMainThread: Bool)] = []
		let backgroundExpectation = expectation(description: "background KVO delivery lands on main thread")

		var token: UpdaterObservationToken? = UpdaterKVOBridge.observe(
			fixture,
			canCheckForUpdates: \.canCheckForUpdates,
			automaticallyChecksForUpdates: \.automaticallyChecksForUpdates,
			automaticallyDownloadsUpdates: \.automaticallyDownloadsUpdates,
			allowsAutomaticUpdates: \.allowsAutomaticUpdates,
			lastUpdateCheckDate: \.lastUpdateCheckDate
		) { property in
			received.append((property, Thread.isMainThread))
			if received.count == 6 {
				backgroundExpectation.fulfill()
			}
		}

		fixture.canCheckForUpdates = false
		fixture.automaticallyChecksForUpdates = true
		fixture.automaticallyDownloadsUpdates = true
		fixture.allowsAutomaticUpdates = false
		fixture.lastUpdateCheckDate = Date(timeIntervalSince1970: 1_766_200_500)

		XCTAssertEqual(
			received.map(\.property),
			[
				.canCheckForUpdates,
				.automaticallyChecksForUpdates,
				.automaticallyDownloadsUpdates,
				.allowsAutomaticUpdates,
				.lastUpdateCheckDate,
			]
		)
		XCTAssertTrue(received.allSatisfy(\.isMainThread))

		DispatchQueue.global(qos: .userInitiated).async {
			fixture.canCheckForUpdates = true
		}
		wait(for: [backgroundExpectation], timeout: 5)
		XCTAssertEqual(received.last?.property, .canCheckForUpdates)
		XCTAssertEqual(received.last?.isMainThread, true)

		// Releasing the token must invalidate every KVO observation.
		token = nil
		XCTAssertNil(token)
		let countAfterRelease = received.count

		fixture.canCheckForUpdates = false
		fixture.automaticallyChecksForUpdates = false
		fixture.automaticallyDownloadsUpdates = false
		fixture.allowsAutomaticUpdates = true
		fixture.lastUpdateCheckDate = Date(timeIntervalSince1970: 1_766_200_999)
		XCTAssertEqual(received.count, countAfterRelease)
	}

	func testMainBundleInfoPlistDisablesSystemProfilingAndLeavesAutomaticKeysUnset() throws {
		let info = try XCTUnwrap(Bundle.main.infoDictionary)

		// SUEnableSystemProfiling must be explicitly present as false (NO),
		// not merely omitted.
		XCTAssertEqual(info[AppUpdater.systemProfilingInfoKey] as? Bool, false)

		for key in AppUpdater.unconfiguredAutomaticUpdateKeys {
			XCTAssertNil(info[key], "\(key) must not be preconfigured in Info.plist")
		}

		// Packaging injects SUFeedURL and SUPublicEDKey only for release builds.
		XCTAssertNil(info[AppUpdater.feedURLInfoKey])
		XCTAssertNil(info[AppUpdater.publicEDKeyInfoKey])
	}

	func testMainBundleIncludesSparkleThirdPartyNoticeResource() throws {
		let url = try XCTUnwrap(Bundle.main.url(forResource: "ThirdPartyNotices", withExtension: "txt"))
		let notice = try String(contentsOf: url, encoding: .utf8)
		XCTAssertTrue(notice.contains("Sparkle 2.11.0"))
		XCTAssertTrue(notice.contains("Permission is hereby granted, free of charge"))
	}
}
