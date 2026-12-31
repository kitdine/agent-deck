import AppKit
import XCTest
import SwiftUI
import Observation
import Vision
@testable import AgentDeck
@_spi(DesktopApp) @testable import AgentDeckShared

private final class DateSurfacePixelView: NSView {
	var value = ""
	override func draw(_ dirtyRect: NSRect) {
		NSColor.white.setFill()
		NSBezierPath(rect: bounds).fill()
		NSAttributedString(string: value, attributes: [.font: NSFont.systemFont(ofSize: 40), .foregroundColor: NSColor.black])
			.draw(at: NSPoint(x: 20, y: 20))
	}
	override func accessibilityChildren() -> [Any]? { [] }
}

// Each image owns a completed immutable bitmap; recognition does not access
// AppKit objects or mutable view state off the main actor.
private struct DateSurfaceFrame: @unchecked Sendable { let image: CGImage }

/// Drive the hosted App through its actual coordinator and paired bootstrap decoder.
private struct MenuBarRoundProcess: EmbeddedHelperProcess {
	let replies: AsyncStream<HelperProcessLinesOutput>

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		guard arguments == ["desktop", "state-location", "--format", "json"], let home = environment["HOME"]
		else { throw HelperExecutionError.launchFailed }
		let location: [String: Any] = ["installed": false, "state_root": home + "/.agentdeck-dev"]
		return HelperProcessOutput(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
			"schema_version": 1, "command": "desktop.state-location", "partial": false, "data": location, "warnings": [],
		]))
	}

	func runLines(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
		maximumLineBytes: Int, maximumLines: Int) async throws -> HelperProcessLinesOutput {
		guard arguments == ["--format", "ndjson", "desktop", "bootstrap"] else { throw HelperExecutionError.launchFailed }
		for await reply in replies { return reply }
		throw HelperExecutionError.launchFailed
	}
}

private enum DateSurfaceCaptureError: Error { case captureUnavailable, imageUnavailable }

private actor DateSurfaceTextRecognizer {
	private lazy var request: VNRecognizeTextRequest = {
		let request = VNRecognizeTextRequest()
		request.recognitionLevel = .accurate
		request.usesLanguageCorrection = false
		request.recognitionLanguages = ["en-US"]
		request.minimumTextHeight = 0.005
		request.usesCPUOnly = true
		return request
	}()
	func text(_ frame: DateSurfaceFrame) throws -> [String] {
		try VNImageRequestHandler(cgImage: frame.image, options: [:]).perform([request])
		return (request.results ?? []).compactMap { $0.topCandidates(1).first?.string }
	}
}

@MainActor
final class MenuBarViewModelTests: XCTestCase {
	private let dateTextRecognizer = DateSurfaceTextRecognizer()
	private var lastDateSurfaceText: [String] = []
	private func healthySnapshotStore() -> AppGroupSnapshotStore {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		addTeardownBlock { try? FileManager.default.removeItem(at: directory) }
		return AppGroupSnapshotStore(directoryURL: directory)
	}

	private func readyModel(
		envelope: DesktopWireEnvelopeV1 = WireFixture.envelope(),
		preferences: DesktopPreferences? = nil
	) async -> MenuBarViewModel {
		let host = StubDesktopHost(behavior: .envelope(envelope))
		// Any selection other than the publication's own is read through the
		// explicit-selection reader, answered from the same synthetic sessions.
		let views = WireFixture.fixtureScopeViews()
		let reader = StubSessionScopeReader { .view(views[$0]!) }
		let model = await makeModel(host: host, preferences: preferences, snapshotStore: healthySnapshotStore(), sessionScopeReader: reader)
		await model.coordinator.refresh()
		return model
	}

	func testMissingSelectedClientNeverUsesAnotherClientsScope() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		preferences.menuBarScope = .followPanel
		preferences.menuBarValue = .cost
		let model = await makeModel(host: host, preferences: preferences, snapshotStore: healthySnapshotStore())
		await model.coordinator.refresh()
		model.selectClient("codex")
		XCTAssertNotEqual(model.hero.amount, .none)
		host.behavior = .envelope(WireFixture.envelope(scopes: [
			WireFixture.scope(client: "all"), WireFixture.scope(client: "claude"),
		]))
		await model.coordinator.refresh()
		XCTAssertEqual(model.selectedClient, "codex")
		XCTAssertEqual(model.hero.amount, .none)
		XCTAssertEqual(model.hero.tokens, "—")
		XCTAssertEqual(model.menuBarText, "—")
		preferences.menuBarValue = .tokens
		XCTAssertEqual(model.menuBarText, "—")
		XCTAssertFalse(model.usagePanel.available)
		XCTAssertEqual(model.breakdownPanel.state, .unavailable)
		XCTAssertEqual(model.attributionPanel.state, .unavailable)
		XCTAssertEqual(model.sessionsPanel.scope.state, .unavailable)
		XCTAssertTrue(model.panelTabs.filter { $0.id != .quota }.allSatisfy(\.marked))
	}

	func testServingDateExpiryInvalidatesEveryTodaySurfaceWithoutNewPublication() async throws {
		let envelope = WireFixture.envelope()
		let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(envelope))
		let coverage: [String: Any] = ["state": "complete", "inventory_id": "fixture", "observed_at": "2026-08-13T10:00:00Z", "sources": 2, "committed": 2]
		let body: [String: Any] = ["payload": payload, "header": [
			"format_version": 1, "wire_version": 2, "publication_id": "unchanged-full", "projection_version": 1,
			"usage_parser_version": 1, "session_prepared": true, "timezone": "UTC",
			"window_start": "2026-08-13T00:00:00Z", "window_end": "2026-08-14T00:00:00Z",
			"generated_at": "2026-08-13T10:00:00Z", "active_generation": "1:3/2:4", "pricing_revision": 3,
			"data_observed_through": "2026-08-13T10:00:00Z", "freshness": "current",
			"usage_coverage": coverage, "session_coverage": coverage,
			"generation": ["state_identity": "fixture-state", "core_epoch": 1, "session_epoch": 2,
				"core_schema": 31, "session_schema": 2, "usage_revision": 3, "session_revision": 4],
		]]
		let publication = try decodeDesktopServingSnapshotV2(JSONSerialization.data(withJSONObject: body))
		let host = DateWindowServingHost(publication)
		let clock = DateWindowClock(try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T23:59:59Z")))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { clock.value })
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		let reader = StubSessionScopeReader { _ in .failure(.timedOut) }
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: preferences, sessionScopeReader: reader, now: { clock.value })
		await coordinator.startInitialRefresh().value
		XCTAssertEqual(coordinator.servingHeader?.publicationID, "unchanged-full")
		model.selectedPeriod = "today"
		XCTAssertNotEqual(model.hero.amount, PanelMoney.none)
		XCTAssertTrue(model.clientTabs.contains { $0.value != "—" })
		XCTAssertGreaterThan(try XCTUnwrap(model.sessionStatistics).sessions, 0)
		XCTAssertTrue(model.isPeriodAvailable(model.selectedPeriod))
		XCTAssertFalse(model.sessionsPanel.scope.rows.isEmpty)
		model.beginSessionScopePresentation()
		await model.synchronizeSessionScope()
		XCTAssertEqual(model.sessionScope.accepted?.selection?.period, "today")
		preferences.menuBarValue = .cost
		XCTAssertNotNil(model.menuBarText)
		preferences.menuBarValue = .tokens
		XCTAssertNotNil(model.menuBarText)
		model.selectedPeriod = "7d"
		let historicalHero = model.hero
		let historicalTabs = model.clientTabs.map(\.value)
		let historicalStatistics = model.sessionStatistics
		XCTAssertNotEqual(historicalHero.amount, PanelMoney.none)

		// No refresh or publication: only the clock crosses the exclusive end.
		clock.value = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-14T00:00:00Z"))
		model.selectedPeriod = "today"
		for client in model.clientTabs.map(\.id) {
			model.selectedClient = client
			XCTAssertEqual(model.hero.amount, PanelMoney.none)
			XCTAssertTrue(model.clientTabs.allSatisfy { $0.value == "—" })
			XCTAssertFalse(model.usagePanel.available)
			XCTAssertEqual(model.breakdownPanel.state, .unavailable)
			XCTAssertEqual(model.attributionPanel.state, .unavailable)
			XCTAssertNil(model.sessionStatistics)
			XCTAssertFalse(model.isPeriodAvailable(model.selectedPeriod))
			XCTAssertTrue(model.sessionsPanel.scope.stats.isEmpty)
			XCTAssertTrue(model.sessionsPanel.scope.rows.isEmpty)
			XCTAssertTrue(model.sessionsPanel.workSignals.activityRows.isEmpty)
			XCTAssertTrue(model.panelTabs.filter { $0.id != .quota }.allSatisfy(\.marked))
			for followsPanel in [false, true] {
				preferences.menuBarScope = followsPanel ? .followPanel : .allClients
				for value in [MenuBarValueMode.cost, .tokens] {
					preferences.menuBarValue = value
					XCTAssertNil(model.menuBarText)
				}
			}
		}
		model.selectedClient = "all"
		model.selectedPeriod = "7d"
		XCTAssertEqual(model.hero.amount, historicalHero.amount)
		XCTAssertEqual(model.clientTabs.map(\.value), historicalTabs)
		XCTAssertEqual(model.sessionStatistics, historicalStatistics)
		XCTAssertTrue(model.isPeriodAvailable(model.selectedPeriod))
		func assertExpiredViewHidden(file: StaticString = #filePath, line: UInt = #line) {
			XCTAssertEqual(model.sessionsPanel.scope.state, .unavailable, file: file, line: line)
			XCTAssertTrue(model.sessionsPanel.scope.rows.isEmpty, file: file, line: line)
			XCTAssertTrue(model.sessionsPanel.scope.stats.isEmpty, file: file, line: line)
			XCTAssertFalse(model.sessionScopePanelIsReady, file: file, line: line)
			XCTAssertEqual(model.panelTabs.first { $0.id == .sessions }?.marked, true, file: file, line: line)
		}
		assertExpiredViewHidden()
		await reader.hold(true)
		let pending = Task { await model.synchronizeSessionScope() }
		for _ in 0 ..< 100 where await reader.heldCount() == 0 {
			try await Task.sleep(for: .milliseconds(5))
		}
		XCTAssertEqual(model.sessionScope.request, .loading(.init(scope: .work, client: "all", period: "7d")))
		assertExpiredViewHidden()
		await reader.hold(false)
		await reader.release(0)
		await pending.value
		XCTAssertEqual(model.sessionScope.request, .failed(.init(scope: .work, client: "all", period: "7d")))
		XCTAssertEqual(model.sessionsPanel.scope.notice?.canRetry, true)
		assertExpiredViewHidden()

		XCTAssertNil(model.menuBarText, "Menu bar remains today even when the panel is historical")
		XCTAssertEqual(coordinator.servingHeader, publication.header)
	}

	func testDateEventsInvalidateRenderedSurfacesWithoutRefreshOrFilterChanges() async throws {
		let envelope = WireFixture.envelope()
		let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(envelope))
		let coverage: [String: Any] = ["state": "complete", "inventory_id": "fixture", "observed_at": "2026-08-13T10:00:00Z", "sources": 2, "committed": 2]
		let body: [String: Any] = ["payload": payload, "header": [
			"format_version": 1, "wire_version": 2, "publication_id": "unchanged-full", "projection_version": 1,
			"usage_parser_version": 1, "session_prepared": true, "timezone": "UTC",
			"window_start": "2026-08-13T00:00:00Z", "window_end": "2026-08-14T00:00:00Z",
			"generated_at": "2026-08-13T10:00:00Z", "active_generation": "1:3/2:4", "pricing_revision": 3,
			"data_observed_through": "2026-08-13T10:00:00Z", "freshness": "current",
			"usage_coverage": coverage, "session_coverage": coverage,
			"generation": ["state_identity": "fixture-state", "core_epoch": 1, "session_epoch": 2,
				"core_schema": 31, "session_schema": 2, "usage_revision": 3, "session_revision": 4],
		]]
		let publication = try decodeDesktopServingSnapshotV2(JSONSerialization.data(withJSONObject: body))
		let host = DateWindowServingHost(publication)
		let clock = DateWindowClock(try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T23:59:00Z")))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { clock.value })
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: preferences, now: { clock.value })
		await coordinator.startInitialRefresh().value
		preferences.automaticUpdateEnabled = false
		preferences.quotaProbeEnabled = false
		preferences.menuBarValue = .cost
		model.selectedPanel = .usage
		let dates = NotificationCenter()
		let wakes = NotificationCenter()
		let controller = MenuBarItemController(model: model, openSettings: {},
			dateNotificationCenter: dates, wakeNotificationCenter: wakes)
		let button = try XCTUnwrap(controller.statusItem.button)
		let hosting = NSHostingView(rootView: MenuBarSurfaceView(model: model))
		hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 760)
		let window = NSWindow(contentRect: hosting.frame, styleMask: [.titled], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = hosting
		let previousApplication = NSWorkspace.shared.frontmostApplication
		defer {
			window.close()
			if NSApp.isActive, let previousApplication,
				previousApplication.processIdentifier != ProcessInfo.processInfo.processIdentifier,
				!previousApplication.isTerminated {
				previousApplication.activate(options: [.activateIgnoringOtherApps])
			}
		}
		let activationRequested = NSRunningApplication.current.activate(options: [.activateIgnoringOtherApps])
		window.makeKeyAndOrderFront(nil)
		let foregroundClock = ContinuousClock()
		let foregroundDeadline = foregroundClock.now.advanced(by: .seconds(2))
		while !(NSApp.isActive && window.isKeyWindow && window.isVisible && window.occlusionState.contains(.visible)),
			foregroundClock.now < foregroundDeadline {
			try await Task.sleep(for: .milliseconds(20))
		}
		guard NSApp.isActive && window.isKeyWindow && window.isVisible && window.occlusionState.contains(.visible) else {
			XCTFail("Date surface requires active host and visible key window: activationRequested=\(activationRequested), policy=\(NSApp.activationPolicy().rawValue), frontmost=\(NSWorkspace.shared.frontmostApplication?.bundleIdentifier ?? "unknown"), active=\(NSApp.isActive), key=\(window.isKeyWindow), visible=\(window.isVisible), unoccluded=\(window.occlusionState.contains(.visible))")
			return
		}
		let amount = model.hero.amount.text
		// Load the on-device recognizer before timing date-change updates.
		_ = try await dateSurfaceText(hosting)
		let before = clock.value
		let after = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-14T00:00:00Z"))
		let events: [Notification.Name?] = [nil, .NSCalendarDayChanged, .NSSystemClockDidChange, .NSSystemTimeZoneDidChange, NSWorkspace.didWakeNotification]
		for event in events {
			// Re-arm the same publication by a clock event; no filter/preference/refresh change.
			clock.value = before
			dates.post(name: .NSSystemClockDidChange, object: nil)
			try await waitForDateSurface(diagnostics: {
				"rearm event=\(event?.rawValue ?? "timer") activationRequested=\(activationRequested) policy=\(NSApp.activationPolicy().rawValue) frontmost=\(NSWorkspace.shared.frontmostApplication?.bundleIdentifier ?? "unknown") expected=\(amount.debugDescription) button=\(button.title.debugDescription) hero=\(String(describing: model.hero.amount)) active=\(NSApp.isActive) key=\(window.isKeyWindow) visible=\(window.isVisible) unoccluded=\(window.occlusionState.contains(.visible)) rendered=\(self.lastDateSurfaceText)"
			}) {
				let rendered = try await self.dateSurfaceText(hosting)
				return button.title == amount && rendered.contains { $0.contains(amount) }
			}
			XCTAssertEqual(model.nextDateInvalidationDelay, 60)
			XCTAssertTrue(try XCTUnwrap(controller.dateInvalidationTimer).isValid)
			XCTAssertGreaterThan(try XCTUnwrap(controller.dateInvalidationTimer).fireDate.timeIntervalSinceNow, 0)
			let changed = expectation(description: "date invalidates mounted consumers")
			withObservationTracking {
				_ = model.hero
				_ = model.sessionsPanel
			} onChange: { changed.fulfill() }
			clock.value = after
			if let event {
				(event == NSWorkspace.didWakeNotification ? wakes : dates).post(name: event, object: nil)
			} else {
				// Exercise the scheduled production timer callback at its exact boundary.
				try XCTUnwrap(controller.dateInvalidationTimer).fire()
			}
			await fulfillment(of: [changed], timeout: 2)
			try await waitForDateSurface {
				let rendered = try await self.dateSurfaceText(hosting)
				let hasSurface = rendered.contains { $0.replacingOccurrences(of: " ", with: "").lowercased().contains("agentdeck") }
				return button.title.isEmpty && hasSurface && !rendered.contains { $0.contains(amount) }
			}
			XCTAssertEqual(model.hero.amount, PanelMoney.none)
			XCTAssertFalse(model.isPeriodAvailable(model.selectedPeriod))
			XCTAssertEqual(model.selectedPeriod, "today")
			XCTAssertEqual(model.selectedClient, "all")
			XCTAssertEqual(coordinator.servingHeader, publication.header)
			XCTAssertEqual(model.nextDateInvalidationDelay, 86400)
			XCTAssertGreaterThan(try XCTUnwrap(controller.dateInvalidationTimer).fireDate.timeIntervalSinceNow, 86000)
		}
		model.selectedPeriod = "7d"
		XCTAssertNotEqual(model.hero.amount, PanelMoney.none)
		XCTAssertTrue(model.isPeriodAvailable(model.selectedPeriod))
		XCTAssertTrue(button.title.isEmpty)
	}

	private func waitForDateSurface(file: StaticString = #filePath, line: UInt = #line, diagnostics: () -> String = { "" }, _ condition: () async throws -> Bool) async throws {
		let clock = ContinuousClock()
		let deadline = clock.now.advanced(by: .seconds(2))
		while clock.now < deadline {
			if try await condition() { return }
			try await Task.sleep(for: .milliseconds(20))
		}
		XCTFail(diagnostics(), file: file, line: line)
	}

	private func dateSurfaceText(_ hosting: NSView) async throws -> [String] {
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		guard let bitmap = hosting.bitmapImageRepForCachingDisplay(in: hosting.bounds) else {
			throw DateSurfaceCaptureError.captureUnavailable
		}
		hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
		guard let image = bitmap.cgImage else {
			throw DateSurfaceCaptureError.imageUnavailable
		}
		let rendered = try await dateTextRecognizer.text(DateSurfaceFrame(image: image))
		lastDateSurfaceText = rendered
		return rendered
	}

	func testDateSurfaceReadsRenderedPixelsWithoutAccessibilityNodes() async throws {
		let view = DateSurfacePixelView(frame: NSRect(x: 0, y: 0, width: 320, height: 100))
		let window = NSWindow(contentRect: view.frame, styleMask: [.titled], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = view
		defer { window.close() }
		view.value = "$1.44"
		view.needsDisplay = true
		XCTAssertEqual(view.accessibilityChildren()?.count, 0)
		let present = try await dateSurfaceText(view)
		XCTAssertTrue(present.contains { $0.contains("$1.44") })
		view.value = ""
		view.needsDisplay = true
		let removed = try await dateSurfaceText(view)
		XCTAssertFalse(removed.contains { $0.contains("$1.44") })
	}

	func testSchemaSignalNoticeVariantsAndHealthProse() async throws {
		for refusals in [false, true] {
			for unavailable in [false, true] {
				let model = await readyModel(envelope: WireFixture.schemaSignal(refusals: refusals, sessionsUnavailable: unavailable))
				XCTAssertEqual(model.notices.map(\.id), ["schema"] + (refusals ? ["health"] : []) + (unavailable ? ["warning.sessions_unavailable"] : []))
				XCTAssertEqual(model.notices.first?.severity, .error)
				XCTAssertTrue(model.notices.first?.opensHealthDetail ?? false)
				XCTAssertTrue(model.menuBarBadged)
				XCTAssertFalse(model.presentation.isBadged)
				XCTAssertEqual(model.menuBarAccessibilityLabel, t(DesktopCopy.badgedSchemaSignal))
				XCTAssertEqual(model.notices.first?.text, t(DesktopCopy.schemaSignalNotice))
				model.showProviderPicker()
				let picker = try XCTUnwrap(model.providerPicker)
				XCTAssertTrue(picker.hasSchemaSignal)
				XCTAssertFalse(picker.allowsChoosing)
				XCTAssertNil(picker.currentRoute)
				XCTAssertEqual(model.sectionUnavailableText, t(DesktopCopy.schemaSignalSectionUnavailable))
				XCTAssertEqual(model.switchingUnavailableText, t(DesktopCopy.schemaSignalSwitchUnavailable))
				let row = try XCTUnwrap(model.healthDetail.rows.first)
				XCTAssertEqual(row.code, "schema_ahead")
				XCTAssertEqual(row.count, 99)
				XCTAssertEqual(row.supportedCount, 23)
				XCTAssertEqual(row.cause, t(DesktopCopy.schemaSignalCause, Int64(99), Int64(23)))
				XCTAssertEqual(row.recoveryProse, t(DesktopCopy.schemaSignalRecovery))
				XCTAssertNil(row.recovery)
				XCTAssertTrue(row.hasDisclosure)
				XCTAssertEqual(row.accessibilityText(expanded: true), [row.name, row.status, row.cause!, row.recoveryProse!].joined(separator: ", "))
				XCTAssertEqual(row.accessibilityText(expanded: false), [row.name, row.status].joined(separator: ", "))
				if refusals {
					let hook = try XCTUnwrap(model.healthDetail.rows.last)
					XCTAssertEqual(hook.cause, t(DesktopCopy.schemaSignalHookDropped, Int64(2)))
					XCTAssertNil(hook.recoveryProse)
					XCTAssertNil(hook.recovery)
				}
			}
		}
	}

	func testSchemaSignalPreservesIndependentWarningsAndMissingNumbers() async {
		let model = await readyModel(envelope: WireFixture.schemaSignal(numbers: false, extraWarnings: ["state_close_failed", "sessions_close_failed", "provider_candidates_unavailable", "unknown"]))
		XCTAssertEqual(model.notices.map(\.id), ["schema", "warning.provider_candidates_unavailable"])
		XCTAssertEqual(model.healthAttention, .error)
		XCTAssertNil(model.healthDetail.rows.first?.count)
		XCTAssertNil(model.healthDetail.rows.first?.supportedCount)
		XCTAssertNil(model.healthDetail.rows.first?.cause)
		XCTAssertNotNil(model.healthDetail.rows.first?.recoveryProse)
	}

	func testSchemaSignalFailurePrecedenceAndHealthyReset() async {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.schemaSignal()))
		let model = await makeModel(host: host, snapshotStore: healthySnapshotStore())
		await model.coordinator.refresh()
		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()
		XCTAssertEqual(Array(model.notices.prefix(2).map(\.id)), ["refresh.failed", "schema"])
		XCTAssertEqual(model.menuBarAccessibilityLabel, t(DesktopCopy.badgedFailing))
		host.behavior = .envelope(WireFixture.envelope())
		await model.coordinator.refresh()
		XCTAssertFalse(model.hasSchemaSignal)
		XCTAssertFalse(model.menuBarBadged)
		XCTAssertTrue(model.notices.isEmpty)
		XCTAssertEqual(model.sectionUnavailableText, t(DesktopCopy.sectionUnavailable))
		XCTAssertTrue(model.healthDetail.rows.allSatisfy { $0.cause == nil && $0.recoveryProse == nil })
	}

	func testSchemaSignalOfflineAndAgedPrecedence() async {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.schemaSignal()))
		let model = await makeModel(host: host, snapshotStore: healthySnapshotStore(), now: { Date(timeIntervalSince1970: 1_786_701_600) })
		await model.coordinator.refresh()
		XCTAssertTrue(model.qualifiers.contains(.aged))
		XCTAssertEqual(model.notices.first?.id, "schema")
		XCTAssertNotNil(model.freshnessText)
		host.behavior = .failure(HelperExecutionError.missingEmbeddedHelper)
		await model.coordinator.refresh()
		XCTAssertEqual(Array(model.notices.prefix(2).map(\.id)), ["refresh.failed", "schema"])
		XCTAssertEqual(model.menuBarAccessibilityLabel, t(DesktopCopy.badgedOffline))
	}

	func testSchemaOutdatedRetainsItsCopyableCommand() async {
		let health: [String: Any] = ["available": true, "status": "warning", "healthy": false, "problems": 1, "warnings": 1, "errors": 0, "checks": [["name": "schema", "status": "warning", "code": "schema_outdated", "count": 22, "supported_count": 23, "recovery_command": "agentdeck state migrate"]]]
		let model = await readyModel(envelope: WireFixture.envelope(health: health))
		XCTAssertFalse(model.hasSchemaSignal)
		XCTAssertEqual(model.healthDetail.rows.first?.recovery, "agentdeck state migrate")
		XCTAssertNil(model.healthDetail.rows.first?.cause)
		XCTAssertNil(model.healthDetail.rows.first?.recoveryProse)
	}

	// MARK: Surface

	func testRefreshingStateIsVisibleUntilTheHelperCompletes() async {
		let host = StubDesktopHost(behavior: .suspendedEnvelope(WireFixture.envelope()))
		let model = await makeModel(host: host)
		let refresh = Task { await model.coordinator.refresh() }
		while host.refreshCount == 0 || model.coordinator.scanProgress?.stage != .importing {
			await Task.yield()
		}

		XCTAssertTrue(model.isRefreshing)
		await Task.yield()
		XCTAssertEqual(model.scanProgressStageText, t(DesktopCopy.scanImporting))
		XCTAssertEqual(
			model.scanProgressCounts?.map { "\($0.label) \($0.value)" },
			[(DesktopCopy.panelUsage, 3), (DesktopCopy.panelSessions, 3)].map { key, done in
				"\(t(key)) \(t(DesktopCopy.scanFileCounts, DesktopFormat.count(Int64(done)), DesktopFormat.count(8)))"
			}
		)
		XCTAssertEqual(model.scanProgressFraction, 0.14 + 0.7 * 3 / 8, accuracy: 1e-9)
		host.resume()
		await refresh.value
		XCTAssertFalse(model.isRefreshing)
	}

	private func historyFixture(periods: Set<String> = ["today"], unavailablePanel: MenuBarPanel? = nil,
		codexHasUsage: Bool = true, presentationAvailable: Bool = true
	) -> DesktopWireEnvelopeV1 {
		let complete = periods.count == 3
		let totals: [String: Int64] = codexHasUsage ? ["today": 1_440, "7d": 5_000, "30d": 12_000] : [:]
		let scopes = DesktopSessionScopeSelectionV1.clients.map { client in
			let available = client == "all" || (client == "codex" && codexHasUsage)
			var scope = WireFixture.scope(client: client, tokensByPeriod: totals,
				qualityAvailable: available && (client != "all" || unavailablePanel != .attribution),
				pricingAvailable: available, rhythmAvailable: complete && available,
				dailyAvailable: available && (client != "all" || unavailablePanel != .usage),
				hourlyAvailable: available, periodsAvailable: available)
			for family in ["periods", "quality", "pricing", "daily"] {
				var section = scope[family] as! [String: Any]
				section["items"] = (section["items"] as! [[String: Any]]).filter { item in
					guard section["available"] as? Bool == true else { return false }
					if family == "daily" { return complete || item["date"] as? String == "2026-08-13" }
					return periods.contains(item["period"] as! String)
				}
				scope[family] = section
			}
			return scope
		}
		let sessionScope: WireFixture.SessionScopeFixture = unavailablePanel == .sessions
			? .custom(WireFixture.unavailableSessionScopeView(reason: "classification_unavailable")) : .derived
		return WireFixture.envelope(sessionScope: sessionScope, scopes: presentationAvailable ? scopes : [],
			clientSubtotalsAvailable: presentationAvailable && unavailablePanel != .breakdown, presentationAvailable: presentationAvailable,
			sessionsAvailable: complete, sessionsPeriodsAvailable: complete, partial: !complete)
	}

	private func historyPublication(complete: Bool, unavailablePanel: MenuBarPanel? = nil,
		codexHasUsage: Bool = true, presentationAvailable: Bool = true,
		withheldUsageCoverage: String? = nil, schemaAhead: Bool = false
	) throws -> DesktopServingSnapshotV2 {
		let id = if schemaAhead {
			"history-schema"
		} else if let withheldUsageCoverage {
			"history-withheld-\(withheldUsageCoverage)-\(unavailablePanel?.rawValue ?? "usage")"
		} else if !presentationAvailable {
			"history-unavailable"
		} else {
			unavailablePanel.map { "history-issue-\($0.rawValue)" } ?? (complete ? "history-complete" : "history-today")
		}
		let envelope = schemaAhead ? WireFixture.schemaSignal() : historyFixture(periods: complete ? ["today", "7d", "30d"] : ["today"],
			unavailablePanel: unavailablePanel, codexHasUsage: codexHasUsage, presentationAvailable: presentationAvailable && withheldUsageCoverage == nil)
		var payload = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(envelope)) as? [String: Any])
		if let withheldUsageCoverage {
			var data = try XCTUnwrap(payload["data"] as? [String: Any])
			var usage = try XCTUnwrap(data["usage"] as? [String: Any])
			usage["available"] = false
			usage["presentation"] = [
				"available": false, "scopes": [[String: Any]](),
				"client_subtotals": ["available": false, "items": [[String: Any]]()] as [String: Any],
			] as [String: Any]
			data["usage"] = usage
			payload["data"] = data
			let warning: String? = switch withheldUsageCoverage {
			case "partial": "source_coverage_partial"
			case "update_pending": "source_update_pending"
			default: nil
			}
			payload["warnings"] = warning.map { [$0] } ?? []
		} else if !presentationAvailable {
			payload["warnings"] = ["usage_unavailable"]
		}
		let coverage: [String: Any] = [
			"state": complete ? "complete" : "partial", "inventory_id": "history", "observed_at": envelope.generatedAt,
			"sources": codexHasUsage ? 7_547 : 0, "committed": codexHasUsage ? (complete ? 7_547 : 5_210) : 0,
		]
		var usageCoverage = coverage
		if let withheldUsageCoverage {
			usageCoverage["state"] = withheldUsageCoverage
			if withheldUsageCoverage == "complete" { usageCoverage["committed"] = usageCoverage["sources"] }
			if withheldUsageCoverage == "update_pending" { usageCoverage["committed"] = 0 }
		}
		let header: [String: Any] = [
			"format_version": 1, "wire_version": 2, "publication_id": id,
			"projection_version": 1, "usage_parser_version": 1, "session_prepared": complete, "timezone": "UTC",
			"window_start": "2026-08-13T00:00:00Z", "window_end": "2026-08-14T00:00:00Z",
			"generated_at": envelope.generatedAt, "active_generation": "1:3/2:4", "pricing_revision": 3,
			"data_observed_through": envelope.generatedAt, "freshness": "current",
			"usage_coverage": usageCoverage, "session_coverage": coverage,
			"generation": ["state_identity": "fixture-state", "core_epoch": 1, "session_epoch": 2,
				"core_schema": 31, "session_schema": 2, "usage_revision": 3, "session_revision": 4],
		]
		return try decodeDesktopServingSnapshotV2(JSONSerialization.data(withJSONObject: ["header": header, "payload": payload]))
	}

	private func historyProgress(_ sequence: UInt64, _ stage: DesktopScanStage = .importing,
		usage: Int = 2_509, session: Int = 172, skipped: Int = 5_038, state: String = "processing"
	) -> DesktopScanProgress {
		let total = stage == .checking ? nil : 7_547
		return DesktopScanProgress(sequence: sequence, stage: stage,
			usage: DesktopScanDomainProgress(state: state, committed: usage, total: total, skipped: skipped),
			session: DesktopScanDomainProgress(state: state, committed: session, total: total, skipped: skipped))
	}

	func testRefreshOfCompleteHistoryPreservesClientsWithAndWithoutUsage() async throws {
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		for codexHasUsage in [true, false] {
			let complete = try historyPublication(complete: true, codexHasUsage: codexHasUsage)
			let stream = AsyncThrowingStream<DesktopServingSnapshotV2, Error>.makeStream()
			let host = HistoryServingHost(initialProgress: historyProgress(1, .checking, usage: 0, session: 0, skipped: 0),
				publications: stream.stream, restored: complete)
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { now })
			let model = MenuBarViewModel(coordinator: coordinator,
				switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
				preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), now: { now })
			let refresh = coordinator.startInitialRefresh()
			defer { stream.continuation.finish() }
			try await waitForDateSurface {
				coordinator.servingHeader?.publicationID == complete.header.publicationID && coordinator.scanProgress?.sequence == 1
			}
			XCTAssertTrue(model.showsScanProgressStatus)
			for client in DesktopSessionScopeSelectionV1.clients {
				model.selectedClient = client
				for period in DesktopSessionScopeSelectionV1.periods {
					model.selectedPeriod = period
					let present = client == "all" || (client == "codex" && codexHasUsage)
					let selection = "\(codexHasUsage)/\(client)/\(period)"
					XCTAssertNil(model.historyPreparationText, selection)
					XCTAssertEqual(model.activePeriod != nil, present, selection)
					if !present {
						XCTAssertEqual(model.hero.counts, [t(DesktopCopy.heroUnavailable)], selection)
					} else if period != "today" {
						XCTAssertTrue(model.hero.scopeLine.contains(" · ") && model.hero.scopeLine.contains(" – "), selection)
					}
					for panel in [MenuBarPanel.usage, .breakdown, .attribution] {
						XCTAssertFalse(model.panelIsPreparingHistory(panel), selection)
						XCTAssertEqual(model.panelTabs.first { $0.id == panel }?.marked, !present, selection)
					}
					XCTAssertFalse(model.panelIsPreparingHistory(.sessions), selection)
				}
			}
			stream.continuation.yield(complete)
			stream.continuation.finish()
			await refresh.value
		}
	}

	func testTodayOnlyPublicationKeepsHistoryPreparationAcrossClientsAndOmitsUnpublishedDateRanges() async throws {
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		let today = try historyPublication(complete: false)
		let stream = AsyncThrowingStream<DesktopServingSnapshotV2, Error>.makeStream()
		let host = HistoryServingHost(initialProgress: historyProgress(1), publications: stream.stream)
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { now })
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), now: { now })
		let refresh = Task { await coordinator.refresh() }
		defer { stream.continuation.finish() }
		stream.continuation.yield(today)
		try await waitForDateSurface {
			coordinator.servingHeader?.publicationID == today.header.publicationID && coordinator.scanProgress?.sequence == 1
		}
		let affectedPanels: [MenuBarPanel] = [.usage, .breakdown, .attribution, .sessions]
		for client in DesktopSessionScopeSelectionV1.clients {
			model.selectedClient = client
			model.selectedPeriod = "today"
			XCTAssertNotNil(model.historyPreparationText, client)
			XCTAssertTrue(model.hero.scopeLine.contains(" · "), client)
			for panel in affectedPanels {
				XCTAssertFalse(model.panelIsPreparingHistory(panel), "\(client)/today/\(panel)")
				let marked = panel == .sessions || client == "claude" || client == "antigravity"
				XCTAssertEqual(model.panelTabs.first { $0.id == panel }?.marked, marked, "\(client)/today/\(panel)")
			}
			for (period, label) in [("7d", DesktopCopy.heroPeriod7d), ("30d", DesktopCopy.heroPeriod30d)] {
				model.selectedPeriod = period
				XCTAssertNotNil(model.historyPreparationText, "\(client)/\(period)")
				XCTAssertEqual(model.hero.scopeLine, t(label), "\(client)/\(period)")
				XCTAssertEqual(model.hero.counts, [t(DesktopCopy.heroPreparing)], "\(client)/\(period)")
				for panel in affectedPanels {
					XCTAssertTrue(model.panelIsPreparingHistory(panel), "\(client)/\(period)/\(panel)")
					XCTAssertEqual(model.panelTabs.first { $0.id == panel }?.marked, false, "\(client)/\(period)/\(panel)")
				}
				XCTAssertEqual(model.sessionsPanel.scope.state, .preparingDate, "\(client)/\(period)")
			}
		}
		stream.continuation.finish()
		await refresh.value
	}

	func testHistoryPreparationSharesProcessedCountsAndStaysVisibleAcrossPeriods() async throws {
		let today = historyFixture(periods: ["today", "7d"])
		let host = StubDesktopHost(behavior: .envelope(today))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		model.selectedPeriod = "30d"
		XCTAssertNil(model.historyPreparationText)
		XCTAssertEqual(model.hero.counts, [t(DesktopCopy.heroUnavailable)])

		host.behavior = .suspendedEnvelope(WireFixture.envelope())
		host.importingProgress = historyProgress(1, .checking, usage: 0, session: 0, skipped: 0)
		let refresh = Task { await model.coordinator.refresh() }
		try await waitForDateSurface { model.coordinator.scanProgress?.stage == .checking }
		XCTAssertEqual(model.historyPreparationText, t(DesktopCopy.historyPreparing))
		XCTAssertNil(model.scanProgressCounts)
		XCTAssertEqual(model.hero.counts, [t(DesktopCopy.heroPreparing)])
		let checkingFraction = model.scanProgressFraction

		host.reportProgress?(historyProgress(2))
		try await waitForDateSurface { model.coordinator.scanProgress?.sequence == 2 }
		XCTAssertEqual(model.scanProgressCounts?.map(\.value), ["7,547 / 7,547", "5,210 / 7,547"])
		XCTAssertEqual(model.scanProgressHint.last, "\(t(DesktopCopy.panelUsage)) 7,547 / 7,547 · \(t(DesktopCopy.panelSessions)) 5,210 / 7,547")
		XCTAssertEqual(model.scanProgressFraction, 0.14 + 0.7 * (5_210.0 / 7_547), accuracy: 1e-9)
		XCTAssertGreaterThan(model.scanProgressFraction, checkingFraction)
		let importingFraction = model.scanProgressFraction
		for period in ["today", "7d", "30d"] {
			model.selectedPeriod = period
			XCTAssertEqual(model.historyPreparationText, t(DesktopCopy.historyPreparingCount, "5,210\u{00A0}/\u{00A0}7,547"))
		}
		host.reportProgress?(historyProgress(3, usage: Int.max, session: 2_509))
		try await waitForDateSurface { model.coordinator.scanProgress?.sequence == 3 }
		XCTAssertEqual(model.scanProgressCounts?.map(\.value), ["7,547 / 7,547", "7,547 / 7,547"])
		XCTAssertGreaterThan(model.scanProgressFraction, importingFraction)
		XCTAssertEqual(model.scanProgressFraction, 0.84, accuracy: 1e-9)

		host.reportProgress?(historyProgress(4, .statistics, session: 2_508, state: "completed"))
		try await waitForDateSurface { model.coordinator.scanProgress?.sequence == 4 }
		XCTAssertEqual(model.scanProgressCounts?.map(\.value), ["7,547 / 7,547", "7,547 / 7,547"])
		XCTAssertEqual(model.scanProgressFraction, 0.92)
		host.reportProgress?(historyProgress(5, .completed, session: 2_509, state: "completed"))
		try await waitForDateSurface { model.coordinator.scanProgress?.sequence == 5 }
		XCTAssertEqual(model.scanProgressFraction, 1)
		XCTAssertNil(model.historyPreparationText)
		host.resume()
		await refresh.value

		host.behavior = .suspendedEnvelope(WireFixture.envelope())
		let incremental = Task { await model.coordinator.refresh() }
		try await waitForDateSurface { model.coordinator.scanProgress?.stage == .checking }
		XCTAssertNil(model.historyPreparationText)
		XCTAssertNotEqual(model.hero.counts, [t(DesktopCopy.heroPreparing)])
		host.resume()
		await incremental.value
	}

	func testHistoryPreparationStopsAfterAnImportFailureAndStartsOnlyWithData() async throws {
		let host = StubDesktopHost(behavior: .suspendedEnvelope(historyFixture()))
		host.importingProgress = historyProgress(1)
		let model = await makeModel(host: host)
		let first = Task { await model.coordinator.refresh() }
		try await waitForDateSurface { model.coordinator.scanProgress?.sequence == 1 }
		XCTAssertEqual(model.surface, .loadingSurface)
		XCTAssertNil(model.historyPreparationText)
		host.resume()
		await first.value

		host.behavior = .suspendedFailure(HelperExecutionError.timedOut)
		let failed = Task { await model.coordinator.refresh() }
		try await waitForDateSurface { model.coordinator.scanProgress?.sequence == 1 }
		XCTAssertNotNil(model.historyPreparationText)
		host.reportProgress?(historyProgress(2, state: "failed"))
		try await waitForDateSurface { model.coordinator.scanProgress?.sequence == 2 }
		XCTAssertNil(model.historyPreparationText)
		host.resume()
		await failed.value
		XCTAssertNil(model.historyPreparationText)
		XCTAssertTrue(model.notices.contains { $0.id == "refresh.failed" })
	}

	func testHistoricalPanelsDistinguishPreparationFromIndependentUnavailableData() async throws {
		let today = try historyPublication(complete: false)
		let publications = AsyncThrowingStream<DesktopServingSnapshotV2, Error>.makeStream()
		let host = HistoryServingHost(initialProgress: historyProgress(1), publications: publications.stream)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { now })
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), now: { now })
		let refresh = Task { await coordinator.refresh() }
		defer { publications.continuation.finish() }
		publications.continuation.yield(today)
		try await waitForDateSurface {
			coordinator.scanProgress?.sequence == 1 && coordinator.servingHeader?.publicationID == today.header.publicationID
		}
		let historicalPanels: [MenuBarPanel] = [.usage, .breakdown, .attribution, .sessions]
		let quota = try XCTUnwrap(model.panelTabs.first { $0.id == .quota })
		XCTAssertTrue(quota.marked)
		XCTAssertFalse(model.panelIsPreparingHistory(.quota))
		for period in ["7d", "30d"] {
			model.selectedPeriod = period
			for panel in historicalPanels {
				model.selectPanel(panel)
				XCTAssertTrue(model.panelIsPreparingHistory(model.presentedPanel), "\(period)/\(panel)")
				let tab = try XCTUnwrap(model.panelTabs.first { $0.id == panel })
				XCTAssertFalse(tab.marked, "\(period)/\(panel)")
				XCTAssertEqual(tab.accessibilityLabel, tab.title)
			}
			XCTAssertEqual(model.sessionsPanel.scope.state, .preparingDate)
			XCTAssertFalse(model.sessionsPanel.scope.choices.isEmpty)
			XCTAssertNil(model.sessionsPanel.scope.notice)
			XCTAssertEqual(model.panelTabs.first { $0.id == .quota }, quota)
		}
		model.selectedPeriod = "today"
		XCTAssertFalse(model.panelIsPreparingHistory(.usage))
		XCTAssertTrue(model.panelTabs.first { $0.id == .sessions }?.marked == true)
		model.selectedPeriod = "30d"

		for unavailable in historicalPanels {
			let damaged = try historyPublication(complete: false, unavailablePanel: unavailable)
			publications.continuation.yield(damaged)
			try await waitForDateSurface { coordinator.servingHeader?.publicationID == damaged.header.publicationID }
			XCTAssertNotNil(model.historyPreparationText)
			for client in ["all", "codex", "claude"] {
				model.selectedClient = client
				for panel in historicalPanels {
					XCTAssertEqual(model.panelIsPreparingHistory(panel), panel != unavailable, "\(client)/\(unavailable) is independently missing")
					XCTAssertEqual(model.panelTabs.first { $0.id == panel }?.marked, panel == unavailable, "\(client)/\(panel)")
				}
			}
		}

		let unreadable = try historyPublication(complete: false, presentationAvailable: false)
		publications.continuation.yield(unreadable)
		try await waitForDateSurface { coordinator.servingHeader?.publicationID == unreadable.header.publicationID }
		XCTAssertTrue(model.notices.contains { $0.id == "usage" && $0.severity == .error })
		for panel in historicalPanels {
			XCTAssertFalse(model.panelIsPreparingHistory(panel), "\(panel) with an unavailable publication")
		}

		publications.continuation.yield(today)
		try await waitForDateSurface { coordinator.servingHeader?.publicationID == today.header.publicationID }
		XCTAssertFalse(model.panelTabs.filter { historicalPanels.contains($0.id) }.contains(where: \.marked))
		publications.continuation.finish(throwing: HelperExecutionError.timedOut)
		await refresh.value
		XCTAssertNil(model.historyPreparationText)
		XCTAssertEqual(model.hero.counts, [t(DesktopCopy.heroUnavailable)])
		XCTAssertTrue(model.notices.contains { $0.id == "refresh.failed" })
		XCTAssertEqual(model.sessionsPanel.scope.state, .unavailable)
		XCTAssertNotNil(model.sessionsPanel.scope.notice)
		for panel in historicalPanels {
			XCTAssertFalse(model.panelIsPreparingHistory(panel))
			XCTAssertTrue(model.panelTabs.first { $0.id == panel }?.marked == true, "\(panel) must regain its warning")
		}
	}

	private func assertUsageIsUnavailable(_ model: MenuBarViewModel, schemaAhead: Bool = false) {
		for client in DesktopSessionScopeSelectionV1.clients {
			model.selectedClient = client
			for period in DesktopSessionScopeSelectionV1.periods {
				model.selectedPeriod = period
				let selection = "\(client)/\(period)"
				XCTAssertNil(model.historyPreparationText, selection)
				XCTAssertEqual(model.hero.counts, [t(schemaAhead ? DesktopCopy.schemaSignalSectionUnavailable : DesktopCopy.heroUnavailable)], selection)
				XCTAssertEqual(model.hero.amount, .none, selection)
				for panel in [MenuBarPanel.usage, .breakdown, .attribution, .sessions] {
					XCTAssertFalse(model.panelIsPreparingHistory(panel), "\(selection)/\(panel)")
				}
			}
		}
		let notice = schemaAhead ? "schema" : "usage"
		XCTAssertTrue(model.notices.contains { $0.id == notice && $0.severity == .error })
	}

	func testEmptyServingUsageIsPreparingUntilTheFullPublicationArrives() async throws {
		let stream = AsyncThrowingStream<DesktopServingSnapshotV2, Error>.makeStream()
		let host = HistoryServingHost(initialProgress: historyProgress(1), publications: stream.stream)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { now })
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: preferences, now: { now })
		let refresh = Task { await coordinator.refresh() }
		defer { stream.continuation.finish() }
		for coverage in ["partial", "update_pending"] {
			let snapshot = try historyPublication(complete: false, withheldUsageCoverage: coverage)
			stream.continuation.yield(snapshot)
			try await waitForDateSurface {
				coordinator.servingHeader?.publicationID == snapshot.header.publicationID && coordinator.scanProgress?.sequence == 1
			}
			let quota = try XCTUnwrap(model.panelTabs.first { $0.id == .quota })
			XCTAssertTrue(quota.marked)
			XCTAssertFalse(model.panelIsPreparingHistory(.quota))
			for client in DesktopSessionScopeSelectionV1.clients {
				model.selectedClient = client
				for period in DesktopSessionScopeSelectionV1.periods {
					model.selectedPeriod = period
					let selection = "\(coverage)/\(client)/\(period)"
					XCTAssertNotNil(model.historyPreparationText, selection)
					XCTAssertEqual(model.hero.counts, [t(DesktopCopy.heroPreparing)], selection)
					XCTAssertEqual(model.hero.amount, .none, selection)
					XCTAssertEqual(model.hero.tokens, "—", selection)
					if period == "today" {
						XCTAssertTrue(model.hero.scopeLine.contains(" · "), selection)
					} else {
						XCTAssertEqual(model.hero.scopeLine, t(period == "7d" ? DesktopCopy.heroPeriod7d : DesktopCopy.heroPeriod30d), selection)
					}
					for panel in [MenuBarPanel.usage, .breakdown, .attribution, .sessions] {
						XCTAssertTrue(model.panelIsPreparingHistory(panel), "\(selection)/\(panel)")
						XCTAssertEqual(model.panelTabs.first { $0.id == panel }?.marked, false, "\(selection)/\(panel)")
					}
					XCTAssertEqual(model.sessionsPanel.scope.state, .preparingDate, selection)
					XCTAssertTrue(model.clientTabs.allSatisfy { $0.value == "—" }, selection)
				}
			}
			for value in [MenuBarValueMode.cost, .tokens] {
				preferences.menuBarValue = value
				XCTAssertEqual(model.menuBarText, "—")
			}
			XCTAssertEqual(model.menuBarAccessibilityLabel, t(DesktopCopy.appName))
			XCTAssertFalse(model.menuBarBadged)
			XCTAssertTrue(model.qualifierSummary?.contains(t(DesktopCopy.heroPreparing)) == true)
			XCTAssertNil(model.refreshAnnouncement)
			XCTAssertFalse(model.usageUnreadable)
			XCTAssertFalse(model.notices.contains { ["usage", "warning.usage_unavailable", "refresh.failed"].contains($0.id) })
		}

		if let output = ProcessInfo.processInfo.environment["AGENTDECK_WITHHELD_USAGE_RENDER_DIR"] {
			let environment = ProcessInfo.processInfo.environment
			let overrides = ["AGENTDECK_TEST_LOCALE": "zh-Hans", "AGENTDECK_TEST_APPEARANCE": "light"]
			for (key, value) in overrides { setenv(key, value, 1) }
			defer {
				for key in overrides.keys {
					if let old = environment[key] { setenv(key, old, 1) } else { unsetenv(key) }
				}
			}
			model.selectedClient = "all"
			model.selectPanel(.usage)
			for period in ["today", "30d"] {
				model.selectedPeriod = period
				let bitmap = try historyPanelBitmap(model, width: 420, theme: "light")
				try XCTUnwrap(bitmap.representation(using: .png, properties: [:])).write(to:
					URL(fileURLWithPath: output).appendingPathComponent("native-history-no-events-420-zh-light-\(period).png"))
			}
		}

		let failedSessions = try historyPublication(complete: false, unavailablePanel: .sessions, withheldUsageCoverage: "partial")
		stream.continuation.yield(failedSessions)
		try await waitForDateSurface { coordinator.servingHeader?.publicationID == failedSessions.header.publicationID }
		XCTAssertTrue(model.panelIsPreparingHistory(.usage))
		XCTAssertFalse(model.panelIsPreparingHistory(.sessions))
		XCTAssertEqual(model.panelTabs.first { $0.id == .sessions }?.marked, true)
		XCTAssertEqual(model.sessionsPanel.scope.state, .unavailable)
		XCTAssertNotNil(model.sessionsPanel.scope.notice)

		let full = try historyPublication(complete: true, codexHasUsage: false)
		stream.continuation.yield(full)
		try await waitForDateSurface { coordinator.servingHeader?.publicationID == full.header.publicationID }
		XCTAssertTrue(model.showsScanProgressStatus)
		model.selectedClient = "all"
		for period in DesktopSessionScopeSelectionV1.periods {
			model.selectedPeriod = period
			XCTAssertNil(model.historyPreparationText)
			XCTAssertFalse(model.panelIsPreparingHistory(.usage))
			XCTAssertEqual(model.hero.amount, .zero)
			XCTAssertEqual(model.activePeriod?.totals.events, 0)
		}
		stream.continuation.finish()
		await refresh.value
	}

	func testOnlyWithheldServingUsageIsPreparation() async throws {
		let stream = AsyncThrowingStream<DesktopServingSnapshotV2, Error>.makeStream()
		let host = HistoryServingHost(initialProgress: historyProgress(1), publications: stream.stream)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { now })
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), now: { now })
		let refresh = Task { await coordinator.refresh() }
		defer { stream.continuation.finish() }
		let covered = try historyPublication(complete: false, withheldUsageCoverage: "complete")
		let schema = try historyPublication(complete: false, withheldUsageCoverage: "partial", schemaAhead: true)
		let readFailure = try historyPublication(complete: false, presentationAvailable: false)
		for snapshot in [covered, schema, readFailure] {
			stream.continuation.yield(snapshot)
			try await waitForDateSurface {
				coordinator.servingHeader?.publicationID == snapshot.header.publicationID && coordinator.scanProgress?.sequence == 1
			}
			XCTAssertTrue(model.showsScanProgressStatus)
			assertUsageIsUnavailable(model, schemaAhead: snapshot == schema)
		}
		stream.continuation.finish()
		await refresh.value

		let legacy = historyFixture(presentationAvailable: false)
		let legacyHost = StubDesktopHost(behavior: .envelope(legacy))
		let legacyModel = await makeModel(host: legacyHost)
		await legacyModel.coordinator.refresh()
		legacyHost.behavior = .suspendedEnvelope(legacy)
		legacyHost.importingProgress = historyProgress(1)
		let legacyRefresh = Task { await legacyModel.coordinator.refresh() }
		try await waitForDateSurface { legacyModel.coordinator.scanProgress?.sequence == 1 }
		XCTAssertNil(legacyModel.coordinator.servingHeader)
		XCTAssertTrue(legacyModel.showsScanProgressStatus)
		assertUsageIsUnavailable(legacyModel)
		legacyHost.resume()
		await legacyRefresh.value
	}

	func testWithheldUsageRegainsItsWarningWhenTheScanStops() async throws {
		let pending = try historyPublication(complete: false, withheldUsageCoverage: "update_pending")
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		for failed in [false, true] {
			let stream = AsyncThrowingStream<DesktopServingSnapshotV2, Error>.makeStream()
			let host = HistoryServingHost(initialProgress: historyProgress(1), publications: stream.stream)
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { now })
			let model = MenuBarViewModel(coordinator: coordinator,
				switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
				preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), now: { now })
			let refresh = Task { await coordinator.refresh() }
			defer { stream.continuation.finish() }
			stream.continuation.yield(pending)
			try await waitForDateSurface {
				coordinator.servingHeader?.publicationID == pending.header.publicationID && model.showsScanProgressStatus
			}
			XCTAssertEqual(model.hero.counts, [t(DesktopCopy.heroPreparing)])
			stream.continuation.finish(throwing: failed ? HelperExecutionError.timedOut : nil)
			await refresh.value
			XCTAssertFalse(model.showsScanProgressStatus)
			assertUsageIsUnavailable(model)
			XCTAssertEqual(model.notices.contains { $0.id == "refresh.failed" }, failed)
		}
	}

	private func historyPanelBitmap(_ model: MenuBarViewModel, width: Int, theme: String) throws -> NSBitmapImageRep {
		let hosting = NSHostingView(rootView: MenuBarSurfaceView(model: model, height: 640)
			.environment(\.colorScheme, theme == "light" ? .light : .dark))
		hosting.frame = NSRect(x: 0, y: 0, width: width, height: 640)
		hosting.appearance = NSAppearance(named: theme == "light" ? .aqua : .darkAqua)
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		let bitmap = try XCTUnwrap(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: width * 2, pixelsHigh: 1280,
			bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
			colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
		bitmap.size = hosting.bounds.size
		hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
		return bitmap
	}

	func testHistoryPreparationRendersWholeCountInBothLanguages() async throws {
		let environmentNames = ["AGENTDECK_TEST_LOCALE", "AGENTDECK_TEST_APPEARANCE"]
		let oldEnvironment = ProcessInfo.processInfo.environment
		defer {
			for name in environmentNames {
				if let old = oldEnvironment[name] { setenv(name, old, 1) } else { unsetenv(name) }
			}
		}
		let today = try historyPublication(complete: false)
		let full = try historyPublication(complete: true)
		let publications = AsyncThrowingStream<DesktopServingSnapshotV2, Error>.makeStream()
		let host = HistoryServingHost(initialProgress: historyProgress(1), publications: publications.stream)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:01:00Z"))
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: healthySnapshotStore(), wallNow: { now })
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), now: { now })
		let refresh = Task { await coordinator.refresh() }
		publications.continuation.yield(today)
		do {
			try await waitForDateSurface {
				coordinator.scanProgress?.sequence == 1 && coordinator.servingHeader?.publicationID == today.header.publicationID
			}
			model.selectPanel(.usage)
			let width = 420
			let cases = ["zh-Hans", "en"].flatMap { language in
				["light", "dark"].map { (language, $0, "today") }
			} + [("zh-Hans", "light", "30d"), ("en", "dark", "30d")]
			for (language, theme, period) in cases {
				setenv("AGENTDECK_TEST_LOCALE", language, 1)
				setenv("AGENTDECK_TEST_APPEARANCE", theme, 1)
				model.selectedPeriod = period
				let expected = language == "zh-Hans" ? "正在后台整理历史记录 · 5,210\u{00A0}/\u{00A0}7,547，可以继续使用"
					: "Organizing history in the background · 5,210\u{00A0}/\u{00A0}7,547. You can keep using AgentDeck."
				XCTAssertEqual(model.historyPreparationText, expected)
				let specimen = (language == "zh-Hans" && theme == "light")
					|| (language == "en" && theme == "dark")
				for picker in specimen ? [false, true] : [false] {
					if picker { model.showProviderPicker() } else { model.hideProviderPicker() }
					XCTAssertEqual(model.providerPicker != nil, picker)
					let bitmap = try historyPanelBitmap(model, width: width, theme: theme)
					let image = try XCTUnwrap(bitmap.cgImage)
					let strip = try XCTUnwrap(image.cropping(to: CGRect(x: 0, y: 90, width: width * 2, height: 88)))
					let request = VNRecognizeTextRequest()
					request.usesLanguageCorrection = false
					request.recognitionLanguages = language == "zh-Hans" ? [language, "en-US"] : ["en-US"]
					try VNImageRequestHandler(cgImage: strip).perform([request])
					let lines = request.results?.compactMap { $0.topCandidates(1).first?.string } ?? []
					XCTAssertTrue(lines.contains { $0.filter(\.isNumber).contains("52107547") },
						"history count must fit on one line at \(width), picker \(picker): \(lines)")
					if specimen, !picker, let directory = oldEnvironment["AGENTDECK_HISTORY_RENDER_DIR"] {
						let suffix = period == "30d" ? "-30d" : ""
						let name = "native-history-\(width)-\(language)-\(theme)\(suffix).png"
						try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
							.write(to: URL(fileURLWithPath: directory).appendingPathComponent(name))
					}
				}
			}
			publications.continuation.yield(full)
			try await waitForDateSurface { coordinator.servingHeader?.publicationID == full.header.publicationID }
			XCTAssertTrue(model.showsScanProgressStatus)
			XCTAssertNil(model.historyPreparationText, "the complete historical windows arrived before the terminal")
			XCTAssertNotEqual(model.hero.counts, [t(DesktopCopy.heroPreparing)])
		} catch {
			publications.continuation.finish()
			await refresh.value
			throw error
		}
		publications.continuation.finish()
		await refresh.value
	}

	func testSectionExpansionSurvivesPanelSwitches() async {
		let model = await readyModel()
		XCTAssertTrue(model.sectionIsExpanded("breakdown.models"))

		model.setSection("breakdown.models", expanded: false)
		model.selectedPanel = .sessions
		model.selectedPanel = .breakdown

		XCTAssertFalse(model.sectionIsExpanded("breakdown.models"))
		XCTAssertTrue(model.sectionIsExpanded("breakdown.token-mix"))
	}

	func testRetainedSnapshotIsShownWhenRefreshTimesOut() async {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()

		XCTAssertEqual(model.surface, .dataSurface)
		XCTAssertTrue(model.qualifiers.contains(.failing))
		XCTAssertEqual(model.errorCopy, t(DesktopCopy.refreshFailedShowingPrevious))
		XCTAssertNotEqual(model.hero.amount, PanelMoney.none)
	}

	func testErrorSurfaceWithoutAnyRetainedSnapshot() async {
		let host = StubDesktopHost(behavior: .failure(HelperExecutionError.timedOut))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		await Task.yield()

		XCTAssertEqual(model.surface, .errorSurface)
		XCTAssertEqual(model.errorCopy, t(DesktopCopy.firstRefreshFailed))
		XCTAssertEqual(model.notices.map(\.id), ["refresh.first"])
		XCTAssertFalse(model.showsScanProgressStatus)
		XCTAssertEqual(model.scanProgressStageText, t(DesktopCopy.scanFinished))
		XCTAssertTrue(model.scanProgressCounts?.contains { $0.value == t(DesktopCopy.failing) } == true)
	}

	// Only a state another program holds is described as in use.
	func testBusyStateNamesItsCauseAndOtherFailuresDoNot() async {
		for (error, busy) in [(HelperExecutionError.stateBusy, true), (.timedOut, false), (.nonZeroExit(1), false)] {
			let first = await makeModel(host: StubDesktopHost(behavior: .failure(error)))
			await first.coordinator.refresh()
			XCTAssertEqual(first.surface, .errorSurface)
			XCTAssertEqual(first.notices.map(\.text), [t(busy ? DesktopCopy.stateBusyNoData : DesktopCopy.firstRefreshFailed)], "\(error)")
			XCTAssertEqual(first.errorBodyCopy, t(busy ? DesktopCopy.stateBusyDetail : DesktopCopy.firstRefreshEmpty), "\(error)")

			let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
			let retained = await makeModel(host: host)
			await retained.coordinator.refresh()
			host.behavior = .failure(error)
			await retained.coordinator.refresh()
			XCTAssertEqual(retained.surface, .dataSurface)
			XCTAssertEqual(retained.refreshActionText, t(DesktopCopy.retry))
			XCTAssertEqual(retained.notices.first?.text, t(busy ? DesktopCopy.stateBusyShowingPrevious : DesktopCopy.refreshFailedShowingPrevious), "\(error)")
			XCTAssertNil(retained.errorBodyCopy)
		}
	}

	func testDegradedDataSurfaceShowsRetainedTerminalDomainOutcome() async {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()
		await Task.yield()

		XCTAssertEqual(model.surface, .dataSurface)
		XCTAssertFalse(model.showsScanProgressStatus)
		XCTAssertEqual(model.scanProgressStageText, t(DesktopCopy.scanFinished))
		XCTAssertTrue(model.scanProgressCounts?.contains { $0.value == t(DesktopCopy.failing) } == true)
	}

	func testRefreshPresentationMatrixKeepsAgeAttemptAndPublicationIndependent() async throws {
		let envelope = WireFixture.envelope()
		let host = StubDesktopHost(behavior: .envelope(envelope))
		let model = await makeModel(host: host)

		await model.coordinator.refresh()
		XCTAssertEqual(model.refreshActionState, .succeeded)
		XCTAssertEqual(model.refreshActionText, t(DesktopCopy.updatedAction))
		XCTAssertEqual(model.refreshAnnouncement, t(DesktopCopy.updatedAction))
		XCTAssertNotNil(model.freshnessText)

		host.behavior = .suspendedEnvelope(envelope)
		let running = Task { await model.coordinator.refresh() }
		while host.refreshCount < 2 { await Task.yield() }
		XCTAssertEqual(model.refreshActionState, .running)
		XCTAssertEqual(model.refreshActionText, t(DesktopCopy.refreshingAction))
		XCTAssertNotNil(model.freshnessText, "running must preserve successful-data age")
		XCTAssertNil(model.refreshAnnouncement, "scan progress remains the one detailed live region")
		host.resume()
		await running.value

		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()
		XCTAssertEqual(model.refreshActionState, .failed)
		XCTAssertEqual(model.refreshActionText, t(DesktopCopy.retry))
		XCTAssertEqual(model.refreshActionAccessibilityLabel, t(DesktopCopy.refreshFailedAction))
		XCTAssertEqual(model.notices.first?.id, "refresh.failed")
		XCTAssertEqual(model.notices.first?.text, t(DesktopCopy.refreshFailedShowingPrevious))
		XCTAssertNotNil(model.freshnessText, "failure must preserve successful-data age")

		let firstFailure = await makeModel(host: StubDesktopHost(behavior: .failure(HelperExecutionError.timedOut)))
		await firstFailure.coordinator.refresh()
		XCTAssertEqual(firstFailure.surface, .errorSurface)
		XCTAssertNil(firstFailure.freshnessText)
		XCTAssertEqual(firstFailure.refreshActionState, .failed)
		XCTAssertEqual(firstFailure.errorCopy, t(DesktopCopy.firstRefreshFailed))
		XCTAssertEqual(firstFailure.errorBodyCopy, t(DesktopCopy.firstRefreshEmpty))
	}

	private func roundModel(snapshotStore: AppGroupSnapshotStore? = nil) throws -> (MenuBarViewModel, AsyncStream<HelperProcessLinesOutput>.Continuation) {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
		addTeardownBlock { try? FileManager.default.removeItem(at: home) }
		let (replies, sender) = AsyncStream<HelperProcessLinesOutput>.makeStream()
		let runner = EmbeddedHelperRunner(appBundleURL: Bundle.main.bundleURL, process: MenuBarRoundProcess(replies: replies),
			environment: ["HOME": home.path], ownershipSession: NativeOwnershipSession(accountHome: { home }),
			pairedUsageHelper: true)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:05:00Z"))
		let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner), snapshotStore: snapshotStore, wallNow: { now })
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()), now: { now })
		return (model, sender)
	}

	private func roundReply(_ id: String, count: Int64 = 3, partial: Bool = false, sessionFailed: Bool = false,
		generatedAt: String? = nil, envelope: DesktopWireEnvelopeV1? = nil, sessionSchema: Int = 2) throws -> HelperProcessLinesOutput {
		func event(_ type: String, _ data: [String: Any]) throws -> Data {
			try JSONSerialization.data(withJSONObject: ["schema_version": 2, "command": "desktop.bootstrap",
				"type": type, "data": data])
		}
		var lines = [Data]()
		if let generatedAt {
			let snapshot = envelope ?? WireFixture.envelope(generatedAt: generatedAt)
			let payload = try JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot))
			let coverage: [String: Any] = ["state": "complete", "inventory_id": "fixture", "observed_at": generatedAt,
				"sources": 2, "committed": 2]
			let header: [String: Any] = [
				"format_version": 1, "wire_version": 2, "publication_id": id, "projection_version": 1,
				"usage_parser_version": 1, "session_prepared": true, "timezone": "UTC",
				"window_start": "2026-08-13T00:00:00Z", "window_end": "2026-08-14T00:00:00Z",
				"generated_at": generatedAt, "active_generation": "1:3/2:4", "pricing_revision": 3,
				"data_observed_through": generatedAt, "freshness": "current",
				"usage_coverage": coverage, "session_coverage": coverage,
				"generation": ["state_identity": "fixture-state", "core_epoch": 1, "session_epoch": 2,
					"core_schema": 45, "session_schema": sessionSchema, "usage_revision": 3, "session_revision": 4],
			]
			lines.append(try event("publication", ["payload": payload, "header": header]))
		}
		var usage: [String: Any] = ["state": "completed", "changes": ["malformed": count]]
		if partial {
			usage["source_issues"] = [["path": "synthetic-source", "category": "transcript", "reason": "unreadable"]]
		}
		let session = sessionFailed ? ["state": "failed", "error_code": "scan_failed"] : ["state": "completed"]
		lines.append(try event("terminal", ["round_id": id, "usage": usage, "session": session]))
		let error = Data(#"{"schema_version":1,"command":"desktop.bootstrap","error":{"code":"runtime_error"}}"#.utf8)
		return HelperProcessLinesOutput(exitStatus: sessionFailed ? 1 : 0, stdoutLines: lines,
			stdoutBytes: lines.reduce(0) { $0 + $1.count + 1 }, stderr: sessionFailed ? error : Data())
	}

	// While only one state database is upgraded, no answer of the helper may
	// replace the public batch that the Widget reads.
	func testMixedServingStorageKeepsLastValidWidgetBatch() async throws {
		let store = healthySnapshotStore()
		let (model, sender) = try roundModel(snapshotStore: store)
		defer { sender.finish() }
		sender.yield(try roundReply("valid", generatedAt: "2026-08-13T10:00:00Z"))
		await model.coordinator.requestExplicitManualRefresh()
		let batch = try store.read()
		let shown = model.coordinator.latestSnapshot
		XCTAssertEqual(batch.generatedAt, "2026-08-13T10:00:00Z")
		XCTAssertEqual(model.coordinator.servingHeader?.publicationID, "valid")

		for (id, reply) in [
			("sessions-behind", try roundReply("sessions-behind", generatedAt: "2026-08-13T10:01:00Z", sessionSchema: 1)),
			("sessions-ahead", try roundReply("sessions-ahead", generatedAt: "2026-08-13T10:02:00Z", sessionSchema: 3)),
			// The helper itself refuses a half upgraded pair.
			("half-upgraded", HelperProcessLinesOutput(exitStatus: 1, stdoutLines: [], stdoutBytes: 0,
				stderr: Data(#"{"schema_version":1,"command":"desktop.bootstrap","error":{"code":"state_busy"}}"#.utf8))),
		] {
			sender.yield(reply)
			await model.coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(try store.read(), batch, id)
			XCTAssertEqual(model.coordinator.latestSnapshot, shown, id)
			XCTAssertEqual(model.coordinator.servingHeader?.publicationID, "valid", id)
			if case .degraded = model.coordinator.state {} else { XCTFail("\(id) counted as a successful refresh") }
		}

		sender.yield(try roundReply("upgraded", generatedAt: "2026-08-13T10:03:00Z"))
		await model.coordinator.requestExplicitManualRefresh()
		XCTAssertEqual(try store.read().generatedAt, "2026-08-13T10:03:00Z")
		XCTAssertEqual(model.coordinator.servingHeader?.publicationID, "upgraded")
	}

	func testUsageRoundSurvivesFiltersAndReopenAndAnnouncesOncePerCompletion() async throws {
		let (model, sender) = try roundModel()
		defer { sender.finish() }
		let date = "2026-08-13T10:00:00Z"
		model.beginProviderPickerPresentation()
		XCTAssertNil(model.usageRoundNotice)
		for id in ["first", "reread"] {
			sender.yield(try roundReply(id, generatedAt: date))
			await model.coordinator.requestExplicitManualRefresh()
			let notice = try XCTUnwrap(model.usageRoundNotice)
			XCTAssertEqual(notice, DesktopCopy.UsageRoundNotice(malformed: 3, hasSourceIssues: false))
			XCTAssertNil(model.pinnedRefreshFailure)
			XCTAssertEqual(model.takeRefreshAnnouncement(), [t(DesktopCopy.updatedAction), notice.scope, notice.result].joined(separator: "\n"))
			model.selectClient("codex")
			model.selectPeriod("7d")
			model.selectPanel(.sessions)
			model.invalidateDate()
			XCTAssertNil(model.takeRefreshAnnouncement())
			model.endProviderPickerPresentation()
			model.beginProviderPickerPresentation()
			XCTAssertEqual(model.usageRoundNotice, notice)
			XCTAssertNil(model.takeRefreshAnnouncement())
		}
		model.endProviderPickerPresentation()
		sender.yield(try roundReply("closed", count: 1, generatedAt: date))
		await model.coordinator.requestExplicitManualRefresh()
		model.beginProviderPickerPresentation()
		XCTAssertEqual(model.usageRoundNotice, DesktopCopy.UsageRoundNotice(malformed: 1, hasSourceIssues: false))
		XCTAssertNil(model.takeRefreshAnnouncement())

		sender.yield(try roundReply("zero", count: 0, partial: true, generatedAt: date))
		await model.coordinator.requestExplicitManualRefresh()
		XCTAssertNil(model.usageRoundNotice)
		XCTAssertEqual(model.takeRefreshAnnouncement(), t(DesktopCopy.updatedAction))
	}

	func testUsageRoundTallFailureNoticeLeavesLastSessionReachableByScrolling() async throws {
		let lastTitle = "Bottom Session"
		let lastProject = "bottom-project"
		let date = "2026-08-13T10:00:00Z"
		let recent = (1...6).map { index -> [String: Any] in
			var session = WireFixture.scopeRecent(id: "scroll-session-\(index)",
				project: index == 6 ? lastProject : "agent-deck")
			session["title"] = index == 6 ? lastTitle : "Scroll session \(index)"
			return session
		}
		let scope = WireFixture.sessionScopeView(sessions: recent.count, recent: recent, publicationID: "failed")
		let envelope = WireFixture.envelope(sessionScope: .custom(scope),
			scopes: ["all", "codex", "claude"].map { WireFixture.scope(client: $0, rhythmAvailable: false) },
			generatedAt: date)
		for locale in ["en", "zh-Hans"] {
			let width = 420
			try await withUsageRoundWindow(width: width, locale: locale) { model, sender, host, window in
				let name = "\(locale) \(width)pt"
				model.selectPanel(.sessions)
				sender.yield(try roundReply("failed", count: .max, partial: true, sessionFailed: true,
					generatedAt: date, envelope: envelope))
				await model.coordinator.requestExplicitManualRefresh()

				XCTAssertEqual(model.sessionsPanel.scope.rows.last?.title, lastTitle, name)
				let subtitle = try XCTUnwrap(model.sessionsPanel.scope.rows.last?.session.subtitle, name)
				XCTAssertEqual(host.bounds.width, CGFloat(width), name)
				let notice = try XCTUnwrap(model.usageRoundNotice, name)
				XCTAssertEqual(notice, DesktopCopy.UsageRoundNotice(malformed: .max, hasSourceIssues: true), name)
				let detail = try XCTUnwrap(notice.detail, name)
				let failure = try XCTUnwrap(model.pinnedRefreshFailure, name)
				let expectedStatus = [notice.scope, notice.result, detail, failure]
				var rendered: [UsageRoundTextLine] = []
				let diagnostics: () -> String = {
					rendered.map { "\($0.text) @ \($0.frame)" }.joined(separator: " | ")
				}
				let frameEvidence = { "\(name)\nRendered: \(diagnostics())" }
				let scroll: NSScrollView = try await waitForUsageRoundLayout(host, "failure and scroll viewport render at \(name)", diagnostics: diagnostics) {
					rendered = try usageRoundRenderedText(in: host, locale: locale)
					guard let scroll = hostedSubview(in: host, matching: { $0 is NSScrollView }) as? NSScrollView,
						scroll.documentView != nil,
						usageRoundRefreshButton(in: host)?.accessibilityLabel() == t(DesktopCopy.refreshFailedAction)
					else { return nil }
					guard expectedStatus.allSatisfy({ usageRoundFrame(of: $0, in: rendered) != nil }) else { return nil }
					return scroll
				}
				let clip = scroll.contentView
				let document = try XCTUnwrap(scroll.documentView, name)
				let documentSize = document.frame.size
				let bottom = document.frame.maxY - clip.bounds.height
				let origin = clip.bounds.origin
				let viewport = clip.convert(clip.bounds, to: nil)
				// One point allows small OCR edge shifts in the 3x bitmap.
				let tolerance: CGFloat = 1
				let paddedViewport = viewport.insetBy(dx: -tolerance, dy: -tolerance)
				XCTAssertGreaterThan(bottom, origin.y + 20, frameEvidence())
				let status = try expectedStatus.map { text in
					try XCTUnwrap(usageRoundFrame(of: text, in: rendered), frameEvidence())
				}
				for frame in status {
					XCTAssertGreaterThanOrEqual(frame.minY, viewport.maxY - tolerance,
						"the failure notice stays above the viewport at \(frameEvidence())")
				}

				clip.scroll(to: CGPoint(x: origin.x, y: bottom))
				scroll.reflectScrolledClipView(clip)
				let scrolled: (row: CGRect, project: CGRect, status: [CGRect]) = try await waitForUsageRoundLayout(
					host, "the last session and the failure notice render together after scrolling at \(name)", diagnostics: diagnostics
				) {
					rendered = try usageRoundRenderedText(in: host, locale: locale)
					let pinned = expectedStatus.compactMap { usageRoundFrame(of: $0, in: rendered) }
					guard let row = usageRoundFrame(of: lastTitle, in: rendered),
						let project = usageRoundFrame(of: lastProject, in: rendered),
						pinned.count == expectedStatus.count
					else { return nil }
					return (row, project, pinned)
				}
				let scrolledOrigin = clip.bounds.origin
				XCTAssertGreaterThan(scrolledOrigin.y, origin.y, frameEvidence())
				XCTAssertEqual(scrolledOrigin.y, bottom, accuracy: tolerance, frameEvidence())
				XCTAssertEqual(scrolledOrigin.x, origin.x, accuracy: tolerance, frameEvidence())
				XCTAssertIdentical(scroll.documentView, document, frameEvidence())
				XCTAssertEqual(document.frame.size, documentSize, frameEvidence())
				XCTAssertEqual(clip.convert(clip.bounds, to: nil), viewport, frameEvidence())
				XCTAssertFalse(scrolled.row.isEmpty, frameEvidence())
				XCTAssertFalse(scrolled.project.isEmpty, frameEvidence())
				XCTAssertLessThan(scrolled.project.midY, scrolled.row.midY, frameEvidence())
				let rowText = scrolled.row.union(scrolled.project)
				XCTAssertTrue(paddedViewport.contains(rowText), frameEvidence())

				// Convert the observed offset back to window coordinates, including the clip view's orientation.
				let shift = clip.convert(scrolledOrigin, to: nil).y - clip.convert(origin, to: nil).y
				let initialRowText = rowText.offsetBy(dx: 0, dy: shift)
				XCTAssertLessThanOrEqual(initialRowText.maxY, viewport.minY - tolerance,
					"the last session's text starts below the viewport at \(frameEvidence())")
				for (before, after) in zip(status, scrolled.status) {
					XCTAssertTrue(before.insetBy(dx: -tolerance, dy: -tolerance).contains(after)
						&& after.insetBy(dx: -tolerance, dy: -tolerance).contains(before),
						"the failure notice stays in place at \(frameEvidence())\n\(before) -> \(after)")
				}
				XCTAssertNil(usageRoundFrame(of: subtitle, in: rendered),
					"the detail subtitle is absent before clicking at \(frameEvidence())")

				// Order the test window offscreen for local mouse event delivery.
				window.setFrameOrigin(CGPoint(x: -10_000, y: -10_000))
				window.orderFrontRegardless()
				XCTAssertFalse(window.isKeyWindow, name)
				let center = CGPoint(x: scrolled.row.midX, y: scrolled.row.midY)
				for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
					let event = try XCTUnwrap(NSEvent.mouseEvent(with: type, location: center, modifierFlags: [],
						timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
						context: nil, eventNumber: 1, clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
					NSApp.sendEvent(try XCTUnwrap(event.window === window ? event : nil, name))
				}
				let _: CGRect = try await waitForUsageRoundLayout(host, "clicking the last session opens its detail at \(name)", diagnostics: diagnostics) {
					rendered = try usageRoundRenderedText(in: host, locale: locale)
					guard let heading = usageRoundFrame(of: lastTitle, in: rendered),
						let detail = usageRoundFrame(of: subtitle, in: rendered),
						paddedViewport.contains(heading.union(detail))
					else { return nil }
					return detail
				}
			}
		}
	}

	private func withUsageRoundWindow(width: Int, locale: String,
		test: (MenuBarViewModel, AsyncStream<HelperProcessLinesOutput>.Continuation, NSView, NSWindow) async throws -> Void
	) async throws {
		let env = ["AGENTDECK_TEST_LOCALE": locale]
		let original = ProcessInfo.processInfo.environment
		for (key, value) in env { setenv(key, value, 1) }
		defer {
			for key in env.keys {
				if let value = original[key] { setenv(key, value, 1) } else { unsetenv(key) }
			}
		}
		let (model, sender) = try roundModel()
		defer { sender.finish(); model.coordinator.stopAppWork() }
		let height: CGFloat = 560
		let host = NSHostingView(rootView: MenuBarSurfaceView(model: model, height: height)
			.environment(\.locale, DesktopLocale.current))
		let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: CGFloat(width), height: height),
			styleMask: [.borderless], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = host
		window.appearance = NSAppearance(named: .aqua)
		defer { window.close() }
		try await test(model, sender, host, window)
	}

	private func waitForUsageRoundLayout<Value>(_ host: NSView, _ description: String,
		diagnostics: () -> String, file: StaticString = #filePath, line: UInt = #line, _ probe: () throws -> Value?
	) async throws -> Value {
		let deadline = ContinuousClock.now + .seconds(5)
		var attempts = 0
		while true {
			host.layoutSubtreeIfNeeded()
			host.displayIfNeeded()
			if let value = try probe() { return value }
			attempts += 1
			// Allow three complete probes even if Vision consumes the retry budget.
			if attempts >= 3, ContinuousClock.now >= deadline { break }
			try await Task.sleep(for: .milliseconds(20))
		}
		return try XCTUnwrap(nil as Value?, "\(description)\nRendered: \(diagnostics())", file: file, line: line)
	}

	private func hostedSubview(in view: NSView, matching matches: (NSView) -> Bool) -> NSView? {
		if matches(view) { return view }
		for child in view.subviews {
			if let match = hostedSubview(in: child, matching: matches) { return match }
		}
		return nil
	}

	private func usageRoundRefreshButton(in host: NSView) -> NSButton? {
		hostedSubview(in: host) { $0.identifier?.rawValue.hasPrefix("menubar.refresh.") == true } as? NSButton
	}

	private struct UsageRoundTextLine {
		let text: String
		let frame: CGRect
	}

	/// Capture the test host's view in a bitmap with three pixels per point.
	private func usageRoundRenderedText(in host: NSView, locale: String) throws -> [UsageRoundTextLine] {
		let size = host.bounds.size
		let scale = 3
		let bitmap = try XCTUnwrap(NSBitmapImageRep(bitmapDataPlanes: nil,
			pixelsWide: Int(size.width) * scale, pixelsHigh: Int(size.height) * scale,
			bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
			colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
		bitmap.size = size
		host.cacheDisplay(in: host.bounds, to: bitmap)
		let image = try XCTUnwrap(bitmap.cgImage)
		let request = VNRecognizeTextRequest()
		request.recognitionLevel = .accurate
		request.recognitionLanguages = locale == "en" ? ["en-US"] : ["zh-Hans", "en-US"]
		request.usesLanguageCorrection = false
		try VNImageRequestHandler(cgImage: image, options: [:]).perform([request])
		let bounds = host.convert(host.bounds, to: nil)
		return (request.results ?? []).compactMap { observation in
			guard let text = observation.topCandidates(1).first?.string else { return nil }
			let rect = observation.boundingBox
			return UsageRoundTextLine(text: text, frame: CGRect(
				x: bounds.minX + rect.minX * bounds.width, y: bounds.minY + rect.minY * bounds.height,
				width: rect.width * bounds.width, height: rect.height * bounds.height))
		}
	}

	private func usageRoundFrame(of text: String, in lines: [UsageRoundTextLine]) -> CGRect? {
		func normalize(_ string: String) -> String {
			string.lowercased().filter { $0.isLetter || $0.isNumber }
		}
		let expected = normalize(text)
		for (index, first) in lines.enumerated() {
			var recognized = normalize(first.text)
			if recognized.contains(expected) { return first.frame }
			guard !recognized.isEmpty, expected.hasPrefix(recognized) else { continue }
			var frame = first.frame
			var previous = first.frame
			for line in lines.dropFirst(index + 1).prefix(3) {
				let next = line.frame
				let gap = previous.minY - next.maxY
				// Wrapped lines in this panel share a leading edge and have at most a line of vertical space between them.
				guard abs(next.minX - first.frame.minX) <= 4,
					next.midY < previous.midY,
					gap >= -2, gap <= max(previous.height, next.height)
				else { break }
				recognized += normalize(line.text)
				frame = frame.union(next)
				if recognized == expected { return frame }
				if !expected.hasPrefix(recognized) { break }
				previous = next
			}
		}
		return nil
	}

	func testUsageRoundSessionFailureKeepsIndependentDatesRetryAndOneQualifiedAnnouncement() async throws {
		let old = "2026-08-13T09:00:00Z", fresh = "2026-08-13T10:00:00Z"
		for expectedDate in [nil, old, fresh] {
			let (model, sender) = try roundModel()
			defer { sender.finish() }
			model.beginProviderPickerPresentation()
			if expectedDate == old {
				sender.yield(try roundReply("saved", count: 0, generatedAt: old))
				await model.coordinator.requestExplicitManualRefresh()
				XCTAssertNil(model.usageRoundNotice)
			}
			sender.yield(try roundReply("failed", count: .max, partial: true, sessionFailed: true,
				generatedAt: expectedDate == fresh ? fresh : nil))
			await model.coordinator.requestExplicitManualRefresh()
			let deadline = ContinuousClock.now + .seconds(3)
			while model.snapshot?.generatedAt != expectedDate, ContinuousClock.now < deadline { await Task.yield() }
			XCTAssertEqual(model.snapshot?.generatedAt, expectedDate)
			XCTAssertEqual(model.freshnessText, expectedDate.map { DesktopFormat.age($0, now: model.currentDate) })
			XCTAssertEqual(model.surface, expectedDate == nil ? .errorSurface : .dataSurface)
			XCTAssertEqual(model.coordinator.servingHeader?.usageCoverage.state, expectedDate == nil ? nil : "complete")
			XCTAssertEqual(model.refreshActionState, .failed)
			XCTAssertEqual(model.refreshActionText, t(DesktopCopy.retry))
			XCTAssertEqual(model.refreshActionAccessibilityLabel, t(DesktopCopy.refreshFailedAction))
			let failure = t(expectedDate == nil ? DesktopCopy.firstRefreshFailed : DesktopCopy.refreshFailedShowingPrevious)
			XCTAssertEqual(model.pinnedRefreshFailure, failure)
			XCTAssertFalse(model.notices.contains { $0.id.hasPrefix("refresh.") })
			let notice = try XCTUnwrap(model.usageRoundNotice)
			XCTAssertEqual(notice, DesktopCopy.UsageRoundNotice(malformed: .max, hasSourceIssues: true))
			let announcement = try XCTUnwrap(model.takeRefreshAnnouncement())
			XCTAssertEqual(announcement, [failure, notice.scope, notice.result, try XCTUnwrap(notice.detail)].joined(separator: "\n"))
			XCTAssertFalse(announcement.contains(t(DesktopCopy.retry)))
			XCTAssertNil(model.takeRefreshAnnouncement())

			model.refreshFromButton()
			let retryDeadline = ContinuousClock.now + .seconds(3)
			while !model.isRefreshing, ContinuousClock.now < retryDeadline { await Task.yield() }
			XCTAssertTrue(model.isRefreshing)
			XCTAssertNil(model.usageRoundNotice)
			XCTAssertNil(model.pinnedRefreshFailure)
			XCTAssertNil(model.takeRefreshAnnouncement())
			sender.yield(try roundReply("retry", count: 1, generatedAt: fresh))
			while model.isRefreshing, ContinuousClock.now < retryDeadline { await Task.yield() }
			XCTAssertEqual(model.refreshActionState, .succeeded)
			XCTAssertEqual(model.usageRoundNotice, DesktopCopy.UsageRoundNotice(malformed: 1, hasSourceIssues: false))
		}
	}

	func testUnavailableContainerUsesExistingWidgetNoticeForFreshMenuData() async {
		let envelope = WireFixture.envelope()
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(envelope)), snapshotStore: nil)
		await model.coordinator.refresh()
		XCTAssertEqual(model.presentation.surface, .dataSurface)
		XCTAssertFalse(model.presentation.qualifiers.contains(.stale))
		XCTAssertFalse(model.presentation.isBadged)
		let notices = model.notices.filter { $0.id == "widget.publication" }
		XCTAssertEqual(notices.count, 1)
		XCTAssertEqual(notices.first?.text, t(DesktopCopy.widgetPublicationFailed))
	}

	func testWidgetPublicationFailureKeepsFreshMenuDataUnbadgedAndUsesOneNotice() async throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(
			directoryURL: directory,
			atomicReplace: { _, _ in throw MenuBarPublicationError.failed }
		)
		let model = await makeModel(
			host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())),
			snapshotStore: store
		)

		await model.coordinator.refresh()

		XCTAssertEqual(model.surface, .dataSurface)
		XCTAssertFalse(model.qualifiers.contains(.stale))
		XCTAssertFalse(model.qualifiers.contains(.failing))
		XCTAssertFalse(model.menuBarBadged)
		XCTAssertEqual(model.refreshActionState, .succeeded)
		XCTAssertEqual(model.notices.filter { $0.id == "widget.publication" }.count, 1)
		XCTAssertEqual(model.notices.first?.text, t(DesktopCopy.widgetPublicationFailed))
	}

	// MARK: Filter propagation

	func testEveryFilteredPanelReReadsAtTheSelectedClientAndPeriod() async {
		let model = await readyModel()

		model.selectedClient = "all"
		model.selectedPeriod = "today"
		let todayHero = model.hero
		let todayModels = model.breakdownPanel.models.first?.value
		let todayTiers = model.attributionPanel.tiers.first?.value
		let todayPricing = model.attributionPanel.models.first?.value

		model.selectedPeriod = "30d"
		XCTAssertNotEqual(model.hero.tokens, todayHero.tokens)
		XCTAssertNotEqual(model.breakdownPanel.models.first?.value, todayModels)
		XCTAssertNotEqual(model.attributionPanel.tiers.first?.value, todayTiers)
		XCTAssertNotEqual(model.attributionPanel.models.first?.value, todayPricing)
		XCTAssertNotEqual(todayHero.amount, PanelMoney.none)

		model.selectedPeriod = "today"
		model.selectedClient = "claude"
		XCTAssertEqual(model.sessionStatistics?.client, "claude")
		await model.synchronizeSessionScope()
		XCTAssertTrue(model.sessionsPanel.scope.selectionKey.contains("claude"))
		XCTAssertTrue(model.sessionsPanel.scope.stats.isEmpty, "no session leaves nothing to count")
	}

	// The rhythm block is reused across selections but follows a new publication.
	func testRhythmBlockFollowsANewPublication() async {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host, preferences: nil, snapshotStore: healthySnapshotStore())
		await model.coordinator.refresh()
		XCTAssertTrue(model.rhythmBlock.available)
		host.behavior = .envelope(WireFixture.envelope(
			scopes: [WireFixture.scope(client: "all", rhythmAvailable: false), WireFixture.scope(client: "codex"), WireFixture.scope(client: "claude")],
			generatedAt: "2026-08-13T10:05:00Z"))
		await model.coordinator.refresh()
		XCTAssertFalse(model.rhythmBlock.available, "a new publication must not show the previous rhythm")
	}

	func testRhythmBlockIgnoresBothFilters() async {
		let model = await readyModel()
		model.selectedClient = "all"
		model.selectedPeriod = "today"
		let baseline = model.rhythmBlock

		model.selectedClient = "codex"
		model.selectedPeriod = "30d"

		XCTAssertEqual(model.rhythmBlock, baseline)
		XCTAssertTrue(model.rhythmBlock.figures.allSatisfy { !$0.hint.isEmpty }, "all four Rhythm cards explain what their value means")
		let rhythmCell = try? XCTUnwrap(model.rhythmBlock.cells.first)
		XCTAssertFalse(rhythmCell?.accessibilityValue.contains("%") ?? true)
		XCTAssertTrue(rhythmCell?.accessibilityValue.contains(t(DesktopCopy.settingsMenuBarValueTokens)) ?? false)
		XCTAssertTrue(rhythmCell?.accessibilityValue.contains("$") ?? false)
	}

	// MARK: Notice strip

	func testNoticeStripIsAbsentWhenNothingIsWrong() async {
		let model = await readyModel()
		XCTAssertTrue(model.notices.isEmpty)
	}

	func testNoticeStripOrdersUnreadableThenPartialThenHealth() async {
		let envelope = WireFixture.envelope(
			sessionsAvailable: false,
			health: WireFixture.failingHealth,
			warnings: ["sessions_unavailable"],
			partial: true
		)
		let host = StubDesktopHost(behavior: .envelope(envelope))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()

		XCTAssertEqual(
			model.notices.map(\.id),
			["refresh.failed", "health", "warning.sessions_unavailable"]
		)
		XCTAssertTrue(model.notices.contains { $0.opensHealthDetail })
	}

	func testNoticeStripShowsUnreadableDomainsAndLeavesTheRestToHealth() async {
		let codes = ["usage_unavailable", "sessions_unavailable", "health_unavailable", "state_close_failed"]
		let model = await readyModel(envelope: WireFixture.envelope(warnings: codes, partial: true))

		let warningNotices = model.notices.filter { $0.id.hasPrefix("warning.") }
		XCTAssertEqual(warningNotices.map(\.id), ["warning.usage_unavailable", "warning.sessions_unavailable", "warning.health_unavailable"])
		XCTAssertEqual(model.healthAttention, .warning)
	}

	func testClassifiedWarningKeepsUnclassifiedErrorVisible() async {
		let health: [String: Any] = [
			"available": true, "status": "error", "healthy": false,
			"problems": 2, "warnings": 1, "errors": 1,
			"checks": [
				["name": "extensions", "status": "warning", "resource": "extension_inventory",
				 "reason": "extension_stale_inventory", "action_kind": "synchronize_inventory",
				 "recovery_command": "agentdeck extension scan"],
				["name": "provider_configuration", "status": "error"],
			],
		]
		let model = await readyModel(envelope: WireFixture.envelope(health: health))
		XCTAssertEqual(model.notices.map(\.id), ["health.recovery.0", "health"])
		XCTAssertEqual(model.notices.map(\.severity), [.warning, .error])
		XCTAssertEqual(model.notices.last?.text, t(DesktopCopy.healthFailedOne, t(DesktopCopy.healthCheckNameKeys["provider_configuration"]!)))
	}

	func testClassifiedErrorLeavesAnUnclassifiedWarningToHealth() async {
		let health: [String: Any] = [
			"available": true, "status": "unhealthy", "healthy": false,
			"problems": 2, "warnings": 1, "errors": 1,
			"checks": [
				["name": "extensions", "status": "error", "resource": "extension_inventory",
				 "reason": "extension_inventory_unreadable", "action_kind": "manual_prerequisite",
				 "manual_prerequisite": "prereq_extension_inventory_unreadable"],
				["name": "provider_configuration", "status": "warning"],
			],
		]
		let model = await readyModel(envelope: WireFixture.envelope(health: health))
		XCTAssertEqual(model.notices.map(\.id), ["health.recovery.0"])
		XCTAssertEqual(model.notices.map(\.severity), [.error])
		XCTAssertEqual(model.healthDetail.rows.filter { $0.severity == .warning }.count, 1)
	}

	func testSchemaErrorCountsTheOtherRowsNotPassed() async {
		let model = await readyModel(envelope: WireFixture.schemaSignal(refusals: true))
		XCTAssertEqual(model.notices.map(\.id), ["schema", "health"])
		XCTAssertEqual(model.notices.map(\.severity), [.error, .error])
		XCTAssertEqual(model.notices.last?.text, t(DesktopCopy.healthNotice, Int64(2)))
	}

	func testOpenCodeReconciliationNoteDoesNotRaiseHealthAttention() async throws {
		let repository = URL(fileURLWithPath: #filePath)
			.deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent()
		let fixture = try Data(contentsOf: repository.appendingPathComponent(
			"desktop/fixtures/v1/snapshot-opencode-reconciliation-mixed.json"))
		typealias Object = [String: Any]
		let original = try XCTUnwrap(JSONSerialization.jsonObject(with: fixture) as? Object)
		let historyWarning = "source_coverage_partial"

		func publication(warnings: [String] = [], reconciliation: Bool = true, failing: Bool = false,
			pricing: Bool = true
		) throws -> DesktopWireEnvelopeV1 {
			var root = original
			var data = try XCTUnwrap(root["data"] as? Object)
			// The supplied payload has an installation warning independent of OpenCode.
			data["health"] = [
				"available": true, "status": failing ? "error" : "healthy", "healthy": !failing,
				"problems": failing ? 1 : 0, "warnings": 0, "errors": failing ? 1 : 0,
				"checks": [["name": "state_permissions", "status": failing ? "error" : "ok"]],
			] as Object
			if !pricing { data.removeValue(forKey: "pricing") }
			if !reconciliation {
				var usage = try XCTUnwrap(data["usage"] as? Object)
				var presentation = try XCTUnwrap(usage["presentation"] as? Object)
				let scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
				presentation["scopes"] = scopes.map { $0.filter { $0.key != "reconciliation" } }
				usage["presentation"] = presentation
				data["usage"] = usage
			}
			root["data"] = data
			root["warnings"] = warnings
			root["partial"] = !warnings.isEmpty
			return try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: root))
		}

		let quiet = await readyModel(envelope: try publication())
		let unpriced = await readyModel(envelope: try publication(pricing: false))
		let prior = await readyModel(envelope: try publication(warnings: [historyWarning], reconciliation: false))
		let both = await readyModel(envelope: try publication(warnings: [historyWarning]))
		let error = await readyModel(envelope: try publication(warnings: [historyWarning], failing: true))
		XCTAssertEqual(quiet.usageClientTabs.map(\.id), ["all", "codex", "claude", "antigravity", "opencode"])
		XCTAssertEqual(quiet.usageClientTabs.last?.label, "OpenCode")
		XCTAssertEqual(quiet.activePeriod?.totals.tokens, 230)
		XCTAssertEqual(quiet.presentation.snapshot?.warnings, [])
		XCTAssertEqual(both.presentation.snapshot?.warnings, [historyWarning])

		let priorLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let priorLocale { setenv("AGENTDECK_TEST_LOCALE", priorLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let cases = [
			("en", "OpenCode: 1 session cannot be reconciled · 1 session awaiting reconciliation. A session exceeds the current reconciliation read budget.",
				"OpenCode: 2 sessions cannot be reconciled · 1 session awaiting reconciliation."),
			("zh-Hans", "OpenCode：1 个会话无法对账 · 1 个会话待对账。有会话超出当前对账读取预算。",
				"OpenCode：2 个会话无法对账 · 1 个会话待对账。"),
		]
		for (language, mixedNote, pluralNote) in cases {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			for client in ["all", "opencode"] {
				quiet.selectedClient = client
				XCTAssertEqual(quiet.healthDetail.notes, [mixedNote], language)
				XCTAssertNil(quiet.healthAttention)
				XCTAssertFalse(quiet.healthDetail.hasProblem)
				XCTAssertEqual(quiet.activePeriod?.totals.tokens, 230)
			}
			for client in ["codex", "claude", "antigravity"] {
				quiet.selectedClient = client
				XCTAssertTrue(quiet.healthDetail.notes.isEmpty)
			}
			let priorNote = t(DesktopCopy.sourceCoveragePartial)
			XCTAssertEqual(prior.healthDetail.notes, [priorNote], language)
			XCTAssertEqual(prior.healthAttention, .warning)
			XCTAssertFalse(prior.healthDetail.hasProblem)
			XCTAssertEqual(both.healthDetail.notes, [priorNote, mixedNote], language)
			XCTAssertEqual(both.healthAttention, .warning)
			XCTAssertFalse(both.healthDetail.hasProblem)
			XCTAssertEqual(error.healthDetail.notes, [priorNote, mixedNote], language)
			XCTAssertEqual(error.healthAttention, .error)
			XCTAssertTrue(error.healthDetail.hasProblem)

			func note(_ counts: Object) throws -> String? {
				let object = counts.merging(["state": "unavailable"]) { first, _ in first }
				let data = try JSONSerialization.data(withJSONObject: object)
				return DesktopCopy.openCodeReconciliationNote(try JSONDecoder().decode(DesktopUsageReconciliationV1.self, from: data))
			}
			XCTAssertEqual(try note(["unavailable_count": 2, "pending_count": 1]), pluralNote)
			XCTAssertEqual(try note(["pending_count": 1]),
				language == "en" ? "OpenCode: 1 session awaiting reconciliation." : "OpenCode：1 个会话待对账。")
			XCTAssertEqual(try note(["unavailable_count": 1]),
				language == "en" ? "OpenCode: 1 session cannot be reconciled." : "OpenCode：1 个会话无法对账。")
			XCTAssertEqual(try note(["unavailable_count": 1, "reason": "session_view_limit"]),
				language == "en"
					? "OpenCode: 1 session cannot be reconciled. A session exceeds the current reconciliation read budget."
					: "OpenCode：1 个会话无法对账。有会话超出当前对账读取预算。")
			XCTAssertNil(try note(["unavailable_count": 0, "pending_count": 0]))
			XCTAssertNil(try note(["unavailable_count": NSNull(), "pending_count": NSNull()]))
		}

		quiet.selectedClient = "opencode"
		unpriced.selectedClient = "opencode"
		let pricedRows = quiet.breakdownPanel.models.filter { $0.name == "model-x" }
		let usageRows = unpriced.breakdownPanel.models.filter { $0.name == "model-x" }
		XCTAssertEqual(Set(pricedRows.compactMap(\.client)), ["provider-a", "provider-b"])
		XCTAssertEqual(Set(usageRows.map(\.id)), Set(pricedRows.map(\.id)))
		XCTAssertEqual(quiet.activePeriod?.usageProjects?.labels, ["Project Alpha"])
	}

	func testUnrecognizedWarningShowsLocalizedGuidanceWithoutTheWireCode() async {
		let code = "something_nobody_mapped"
		let model = await readyModel(envelope: WireFixture.envelope(warnings: [code]))
		let notes = model.healthDetail.notes
		XCTAssertEqual(notes, [t(DesktopCopy.warningUnknown)])
		XCTAssertFalse(notes.contains { $0.contains(code) })
	}

	// MARK: Panels

	func testUnavailableDomainsMarkTheirPanelAndRenderUnavailable() async {
		let scopes = [
			WireFixture.scope(client: "all", qualityAvailable: false, pricingAvailable: false),
			WireFixture.scope(client: "codex"),
		]
		let model = await readyModel(envelope: WireFixture.envelope(
			sessionScope: .custom(WireFixture.unavailableSessionScopeView(reason: "sessions_unavailable")),
			scopes: scopes, sessionsPeriodsAvailable: false))

		let tabs = Dictionary(uniqueKeysWithValues: model.panelTabs.map { ($0.id, $0) })
		XCTAssertTrue(tabs[.attribution]?.marked ?? false)
		XCTAssertTrue(tabs[.sessions]?.marked ?? false)
		XCTAssertFalse(tabs[.usage]?.marked ?? true)
		XCTAssertEqual(tabs[.attribution]?.accessibilityLabel, t(DesktopCopy.panelUnavailableMark, MenuBarPanel.attribution.title))
		XCTAssertEqual(model.attributionPanel.state, .unavailable)

		// The Sessions tab follows its scope view; the legacy all-session
		// period family no longer feeds it, so its absence alone marks nothing.
		let legacyPeriodsOnly = await readyModel(envelope: WireFixture.envelope(sessionsPeriodsAvailable: false))
		XCTAssertEqual(legacyPeriodsOnly.sessionsPanel.scope.state, .ready)
		XCTAssertFalse(legacyPeriodsOnly.panelTabs.first { $0.id == .sessions }?.marked ?? true)
	}

	func testIncompleteCostIsNeverLabeledComplete() async {
		var scope = WireFixture.scope(client: "all")
		scope["periods"] = [
			"available": true,
			"items": [
				WireFixture.period("today", tokens: 1440, pricingComplete: false, unpricedComponents: 14),
				WireFixture.period("7d", tokens: 5000),
				WireFixture.period("30d", tokens: 12000),
			],
		]
		let model = await readyModel(envelope: WireFixture.envelope(scopes: [scope]))

		XCTAssertEqual(model.hero.amount.status, .partial)
		XCTAssertTrue(model.hero.amount.text.hasPrefix("≈$"))
		XCTAssertFalse(model.hero.hint.isEmpty)

		model.selectedPeriod = "7d"
		XCTAssertEqual(model.hero.amount.status, .exact)
		XCTAssertTrue(model.hero.amount.text.hasPrefix("$"))
		XCTAssertTrue(model.hero.hint.isEmpty)

		var attributionScope = WireFixture.scope(client: "all")
		attributionScope["periods"] = [
			"available": true,
			"items": [WireFixture.period("today", tokens: 1440, pricingComplete: false, unpricedComponents: 0)],
		]
		let attributionModel = await readyModel(envelope: WireFixture.envelope(scopes: [attributionScope]))
		XCTAssertEqual(attributionModel.hero.amount.status, .partial)
		XCTAssertTrue(attributionModel.hero.amount.text.hasPrefix("≈$"))
	}

	func testEmptyPeriodStatesTheDayOnlyOnACurrentIssueFreeSurface() async {
		let scope = WireFixture.scope(client: "all", tokensByPeriod: ["today": 0, "7d": 0, "30d": 0])
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(scopes: [scope])))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		XCTAssertEqual(model.usagePanel.emptyCopy, t(DesktopCopy.emptyToday))

		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()
		XCTAssertEqual(model.usagePanel.emptyCopy, t(DesktopCopy.emptySnapshot))
	}

	func testTodayUsesRealHourlyTrendAndPriciestHourWhenTheProducerSuppliesThem() async {
		let model = await readyModel()

		model.selectedPeriod = "today"
		let today = model.usagePanel.chips
		XCTAssertEqual(today.map(\.id), ["peak", "events", "cache-hit"])
		XCTAssertEqual(today.first?.label, "\(t(DesktopCopy.chipPeak)) \(DesktopFormat.shortHourWindow(15))")
		XCTAssertEqual(today.first?.value, "$0.48")
		XCTAssertEqual(model.usagePanel.peakID, "hour.15")
		XCTAssertEqual(model.usagePanel.buckets.count, 24)
		XCTAssertEqual(model.usagePanel.buckets[15].events, 4)

		model.selectedPeriod = "30d"
		XCTAssertEqual(model.usagePanel.chips.map(\.id), ["average", "peak", "cache-hit"])
	}

	func testTodayHourlyModelAlwaysRestoresTheFullZeroThroughTwentyThreeHourCanvas() async {
		for throughHour in [0, 8, 12, 23] {
			let scope = WireFixture.scope(client: "all", throughHour: throughHour)
			let model = await readyModel(envelope: WireFixture.envelope(scopes: [scope]))
			model.selectedPeriod = "today"
			XCTAssertEqual(model.usagePanel.buckets.count, 24)
			XCTAssertEqual(model.usagePanel.buckets.map(\.id), (0 ..< 24).map { "hour.\($0)" })
			XCTAssertTrue(model.usagePanel.buckets.prefix(throughHour + 1).allSatisfy(\.inWindow))
			XCTAssertTrue(model.usagePanel.buckets.dropFirst(throughHour + 1).allSatisfy { bucket in
				!bucket.inWindow && bucket.tokens == 0 && bucket.events == 0 && bucket.magnitude == 0
			})
			XCTAssertEqual(TrendChartInteraction.axis(buckets: model.usagePanel.buckets), ["00:00", "12:00", "24:00"])
		}
	}

	func testPriciestHourIgnoresEmptyBucketsAndBreaksCostTiesTowardTheEarlierHour() async throws {
		var scope = WireFixture.scope(client: "all", throughHour: 2)
		var hourly = try XCTUnwrap(scope["hourly"] as? [String: Any])
		var items = try XCTUnwrap(hourly["items"] as? [[String: Any]])
		items[0]["value"] = WireFixture.displayValue(tokens: 9_000, events: 0)
		items[1]["value"] = WireFixture.displayValue(tokens: 5_000, events: 1)
		items[2]["value"] = WireFixture.displayValue(tokens: 5_000, events: 1)
		hourly["items"] = items
		scope["hourly"] = hourly
		let model = await readyModel(envelope: WireFixture.envelope(scopes: [scope]))

		model.selectedPeriod = "today"
		XCTAssertEqual(model.usagePanel.chips.first?.label, "\(t(DesktopCopy.chipPeak)) \(DesktopFormat.shortHourWindow(1))")
		XCTAssertEqual(model.usagePanel.chips.first?.value, "$5.00")
	}

	func testLegacySnapshotWithoutHourlyDataKeepsTheDailyFallbackAndDoesNotInventAnHour() async {
		var legacyScope = WireFixture.scope(client: "all")
		legacyScope.removeValue(forKey: "hourly")
		let model = await readyModel(envelope: WireFixture.envelope(scopes: [legacyScope]))

		model.selectedPeriod = "today"
		XCTAssertEqual(model.usagePanel.buckets.count, 1)
		XCTAssertEqual(model.usagePanel.chips.first?.value, "—")
		XCTAssertEqual(model.usagePanel.chips.first?.label, t(DesktopCopy.chipPeak))
	}

	func testUnavailableHourlyFamilyUsesTheSameDailyFallbackForChartAndChip() async {
		let scope = WireFixture.scope(client: "all", hourlyAvailable: false)
		let model = await readyModel(envelope: WireFixture.envelope(scopes: [scope]))

		model.selectedPeriod = "today"
		XCTAssertEqual(model.usagePanel.buckets.count, 1)
		XCTAssertEqual(model.usagePanel.chips.first?.value, "—")
		XCTAssertEqual(model.usagePanel.chips.first?.label, t(DesktopCopy.chipPeak))
	}

	func testSessionStatisticsComeFromTheScopeViewRatherThanItsRecentRows() async {
		let view = WireFixture.sessionScopeView(sessions: 7, projects: 3, knownDurationMS: 5_400_000, missing: 2, unknownCount: 4,
			recent: [WireFixture.scopeRecent()])
		let model = await readyModel(envelope: WireFixture.envelope(sessionScope: .custom(view)))
		model.selectedClient = "all"
		model.selectedPeriod = "today"

		let scope = model.sessionsPanel.scope
		XCTAssertEqual(scope.state, .ready)
		XCTAssertEqual(scope.stats.map(\.id), ["sessions-count", "projects", "duration"])
		XCTAssertEqual(scope.stats.map(\.value), [DesktopFormat.count(7), DesktopFormat.count(3), "≈" + DesktopFormat.span(seconds: 5_400)])
		XCTAssertEqual(scope.stats.last?.hint, [t(DesktopCopy.sessionScopeMissingDuration, Int64(2))])
		XCTAssertTrue(scope.scopeHint.contains(t(DesktopCopy.sessionScopeUnknownIncluded, Int64(4))))
		XCTAssertEqual(scope.rows.count, 1, "recent rows stay a bounded list, never the count")
		XCTAssertEqual(scope.rows[0].duration, DesktopFormat.span(seconds: 18 * 60))
		// The legacy all-session figures never reach the session area.
		XCTAssertFalse(scope.stats.contains { $0.value.hasSuffix(DesktopFormat.span(seconds: 3_600)) })
	}

	func testKnownDurationIsADashOnlyWhenEveryDurationIsMissing() async {
		let allMissing = WireFixture.sessionScopeView(sessions: 2, knownDurationMS: NSNull(), missing: 2, recent: [])
		let missing = await readyModel(envelope: WireFixture.envelope(sessionScope: .custom(allMissing)))
		XCTAssertEqual(missing.sessionsPanel.scope.stats.last?.value, "—")
		let empty = WireFixture.sessionScopeView(sessions: 0, projects: 0, knownDurationMS: 0, unknownCount: 0, recent: [])
		let trustedZero = await readyModel(envelope: WireFixture.envelope(sessionScope: .custom(empty)))
		XCTAssertTrue(trustedZero.sessionsPanel.scope.stats.isEmpty)
		XCTAssertNil(trustedZero.sessionsPanel.scope.notice)
		XCTAssertEqual(trustedZero.sessionsPanel.scope.emptyCopy, t(DesktopCopy.sessionScopeEmptyWork))
	}

	func testCapturedWorkSignalsUseTheSelectedScopeAndFixedOrders() async {
		let model = await readyModel()
		model.selectedClient = "all"
		model.selectedPeriod = "today"

		let today = model.sessionsPanel.workSignals
		XCTAssertEqual(today.state, .captured)
		XCTAssertEqual(today.summaries.map(\.id), [.activity, .workflow, .tooling])
		XCTAssertEqual(
			today.summaries[0].value,
			"\(t(DesktopCopy.sessionsActivityCoding)) \(DesktopFormat.workSignalPercent(52))"
		)
		XCTAssertEqual(
			today.summaries[1].value,
			"\(t(DesktopCopy.sessionsFirstEdit)) \(DesktopFormat.workSignalDuration(120))"
		)
		XCTAssertEqual(
			today.summaries[2].value,
			"\(DesktopFormat.count(181)) \(t(DesktopCopy.sessionsToolCalls))"
		)
		XCTAssertEqual(today.activityRows.map(\.id), ["coding", "debugging", "conversation", "delegation"])
		XCTAssertEqual(today.activityRows[0].subrows.map(\.id), ["feature", "refactoring", "testing", "maintenance"])
		XCTAssertEqual(today.workflowMetrics.map(\.id), ["first-edit", "files-touched", "retries", "edits-per-session"])
		XCTAssertEqual(today.workflowMetrics[2].note, t(DesktopCopy.sessionsRetriesNote))
		XCTAssertEqual(today.topFileText, "tasks.md ×4")
		XCTAssertEqual(today.toolingRows.map(\.id), ["bash", "read", "edit", "mcp", "other"])
		XCTAssertEqual(today.topMCPText, "codegraph · 7")

		model.selectedClient = "codex"
		model.selectedPeriod = "30d"
		await model.synchronizeSessionScope()
		let thirtyDays = model.sessionsPanel.workSignals
		XCTAssertEqual(thirtyDays.state, .captured)
		XCTAssertEqual(thirtyDays.workflowMetrics[0].value, DesktopFormat.workSignalDuration(180))
		XCTAssertEqual(thirtyDays.topFileText, "tasks.md ×6")
	}

	func testAnEmptySessionSelectionKeepsItsSignalFamiliesAndALegacyPayloadStaysUncaptured() async {
		// Claude lists no session and its families report no item: the signal
		// area does not follow the session list into an empty state, it shows
		// each available family honestly as unmeasured.
		let captured = await readyModel()
		captured.selectedClient = "claude"
		captured.selectedPeriod = "today"
		await captured.synchronizeSessionScope()
		XCTAssertEqual(captured.sessionsPanel.scope.emptyCopy, t(DesktopCopy.sessionScopeEmptyWork))
		XCTAssertEqual(captured.sessionsPanel.workSignals.state, .captured)
		XCTAssertTrue(captured.sessionsPanel.workSignals.uncapturedSections.isEmpty)
		XCTAssertEqual(captured.sessionsPanel.workSignals.summaries.map(\.value), ["—", "—", "—"])

		let legacy = await readyModel(envelope: WireFixture.envelope(includeWorkSignals: false))
		XCTAssertEqual(legacy.sessionsPanel.workSignals.state, .uncaptured)
		XCTAssertEqual(legacy.sessionsPanel.workSignals.summaries.map(\.id), [.activity, .workflow, .tooling])
		XCTAssertTrue(legacy.sessionsPanel.workSignals.summaries.allSatisfy { $0.value == nil })

		let unavailable = await readyModel(envelope: WireFixture.envelope(workSignalsAvailable: false))
		XCTAssertEqual(unavailable.sessionsPanel.workSignals.state, .uncaptured)
	}

	func testCapturedWorkSignalScopeKeepsEachMissingFamilyHonest() async {
		let noToolCalls = await readyModel(
			envelope: WireFixture.envelope(
				workSignalsPayload: WireFixture.workSignals(omitToolingForTodayAll: true)
			)
		)
		let noToolingItem = noToolCalls.sessionsPanel.workSignals
		XCTAssertEqual(noToolingItem.state, .captured)
		XCTAssertTrue(noToolingItem.uncapturedSections.isEmpty)
		XCTAssertNotEqual(noToolingItem.summaries[0].value, "—")
		XCTAssertNotEqual(noToolingItem.summaries[1].value, "—")
		XCTAssertEqual(noToolingItem.summaries[2].value, "—")
		XCTAssertTrue(noToolingItem.toolingRows.isEmpty)
		XCTAssertEqual(noToolingItem.topMCPText, "—")

		let pendingTurns = await readyModel(
			envelope: WireFixture.envelope(
				workSignalsPayload: WireFixture.workSignals(omitAllForTodayAll: true)
			)
		)
		let noFamilyItems = pendingTurns.sessionsPanel.workSignals
		XCTAssertEqual(noFamilyItems.state, .captured)
		XCTAssertTrue(noFamilyItems.uncapturedSections.isEmpty)
		XCTAssertEqual(noFamilyItems.summaries.map(\.value), ["—", "—", "—"])
		XCTAssertEqual(noFamilyItems.activityRows.count, 4)
		XCTAssertTrue(noFamilyItems.workflowMetrics.allSatisfy { $0.value == "—" })

		let toolingUnavailable = await readyModel(
			envelope: WireFixture.envelope(
				workSignalsPayload: WireFixture.workSignals(toolingFamilyAvailable: false)
			)
		)
		let oneUncapturedFamily = toolingUnavailable.sessionsPanel.workSignals
		XCTAssertEqual(oneUncapturedFamily.state, .captured)
		XCTAssertEqual(oneUncapturedFamily.uncapturedSections, [.tooling])
		XCTAssertNil(oneUncapturedFamily.summaries[2].value)
		XCTAssertNotNil(oneUncapturedFamily.summaries[0].value)
	}

	func testWorkSignalUnavailableFiguresAndPartialCostFollowTheStateTable() async {
		let noCost = await readyModel(
			envelope: WireFixture.envelope(workSignalsPayload: WireFixture.workSignals(costBasis: "none"))
		)
		let noCostSignals = noCost.sessionsPanel.workSignals
		XCTAssertEqual(noCostSignals.state, .captured)
		XCTAssertEqual(noCostSignals.summaries[0].value, "—")
		XCTAssertTrue(noCostSignals.activityRows.allSatisfy { $0.shareText == "—" && $0.costText == "—" })
		XCTAssertEqual(noCostSignals.activityRows[0].eventsText, DesktopFormat.count(21))

		let partial = await readyModel(
			envelope: WireFixture.envelope(workSignalsPayload: WireFixture.workSignals(costBasis: "partial"))
		)
		XCTAssertNotEqual(partial.sessionsPanel.workSignals.summaries[0].value, "—")

		let missingMetrics = await readyModel(
			envelope: WireFixture.envelope(
				workSignalsPayload: WireFixture.workSignals(missingWorkflowMetrics: true, emptyMaintenance: true)
			)
		)
		let workflow = missingMetrics.sessionsPanel.workSignals
		XCTAssertTrue(workflow.workflowMetrics.allSatisfy { $0.value == "—" })
		XCTAssertEqual(workflow.topFileText, "—")
		XCTAssertEqual(workflow.activityRows[0].subrows.map(\.id), ["feature", "refactoring", "testing"])
	}

	func testTrendUsesOnlyTheSelectedDailyWindowAndCarriesRealDetail() async {
		let model = await readyModel()

		model.selectedPeriod = "today"
		XCTAssertEqual(model.usagePanel.buckets.count, 24)
		XCTAssertFalse(model.usagePanel.buckets[0].cost.isEmpty)
		XCTAssertTrue(model.usagePanel.buckets[0].accessibilityValue.contains(model.usagePanel.buckets[0].cost))
		XCTAssertTrue(model.usagePanel.buckets[15].accessibilityValue.contains(DesktopFormat.count(4)))

		model.selectedPeriod = "7d"
		XCTAssertEqual(model.usagePanel.buckets.count, 3, "the fixture supplies only three bounded daily records")

		model.selectedPeriod = "30d"
		XCTAssertEqual(model.usagePanel.buckets.count, 3, "the host never invents absent daily buckets")
	}

	func testProviderSelectorIsGroupedAndCarriesOneStatusPerRow() async throws {
		let model = await readyModel()
		let clients = ProviderSwitchPickerModel.Client.allCases
		XCTAssertEqual(clients.map(\.rawValue), ["codex", "claude"])
		XCTAssertEqual(clients.map(\.label), ["Codex", "Claude"])
		model.showProviderPicker()
		let picker = try XCTUnwrap(model.providerPicker)
		XCTAssertEqual(picker.currentRoute?.provider, "official")
		XCTAssertEqual(picker.groups.map(\.provider), ["aigocode"])
		let group = try XCTUnwrap(picker.groups.first)
		XCTAssertEqual(group.directOption?.provider, "aigocode")
		XCTAssertEqual(group.disclosedOptions.map(\.reasonCode), ["wrapper_not_configured"])
		XCTAssertFalse(group.disclosedOptions.contains(where: \.ready))
		XCTAssertTrue(picker.allowsChoosing)
		model.selectProviderPickerClient(.claude)
		let claude = try XCTUnwrap(model.providerPicker)
		XCTAssertEqual(claude.client, .claude)
		XCTAssertNil(claude.currentRoute)
		XCTAssertTrue(claude.groups.isEmpty)
	}

	func testProviderWithMultipleReadyTargetsUsesOneRowAndASecondLevel() async throws {
		let model = await readyModel(envelope: WireFixture.envelope(candidates: [WireFixture.multiTargetCandidate]))
		model.showProviderPicker()
		let picker = try XCTUnwrap(model.providerPicker)
		XCTAssertEqual(picker.groups.map(\.provider), ["aigocode"])
		let group = try XCTUnwrap(picker.groups.first)
		XCTAssertNil(group.directOption)
		XCTAssertEqual(group.readyOptions.count, 2)
		XCTAssertEqual(group.disclosedOptions.map(ProviderSwitchTarget.init), [true, false].map {
			ProviderSwitchTarget(client: "codex", provider: "aigocode", credential: "work", viaWrapper: $0)
		})
	}

	// MARK: Accessibility and privacy

	func testActiveQualifiersAppearInTheAccessibleValue() async {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(sessionsAvailable: false, partial: true)))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		host.behavior = .failure(DesktopWireError.invalidEnvelope)
		await model.coordinator.refresh()

		let summary = model.qualifierSummary ?? ""
		XCTAssertTrue(summary.contains(t(DesktopCopy.partial)))
		XCTAssertTrue(summary.contains(t(DesktopCopy.failing)))
		let failingIndex = summary.range(of: t(DesktopCopy.failing))?.lowerBound
		let partialIndex = summary.range(of: t(DesktopCopy.partial))?.lowerBound
		XCTAssertNotNil(failingIndex)
		XCTAssertNotNil(partialIndex)
		XCTAssertLessThan(failingIndex!, partialIndex!, "reachability precedes completeness")
	}

	/// The legacy all-session recent list never feeds the session area: only
	/// the scope view's own rows do, and their detail carries only safe fields.
	func testLegacyRecentSessionsNeverReachTheSessionArea() async {
		let view = WireFixture.sessionScopeView(recent: [WireFixture.scopeRecent(id: "scoped-1", project: "notes")])
		let model = await readyModel(envelope: WireFixture.envelope(sessionScope: .custom(view), sessionItems: [WireFixture.defaultSessionItem]))

		let rows = model.sessionsPanel.scope.rows
		XCTAssertEqual(rows.map(\.session.sessionID), ["scoped-1"])
		let presented = rows.flatMap { row in
			[row.title, row.detail, row.duration, row.age, row.session.title, row.session.subtitle, row.session.category,
			 row.session.duration, row.session.lastActivity, row.session.command] + row.session.origin
		}
		for value in presented {
			XCTAssertFalse(value.contains("session-secret-1"), value)
			XCTAssertFalse(value.contains("/"), "no path reaches the detail: \(value)")
		}
	}

	func testHealthDetailCarriesEveryCheckAndItsRecoveryCommand() async {
		let model = await readyModel(envelope: WireFixture.envelope(health: WireFixture.failingHealth))

		XCTAssertEqual(model.healthDetail.rows.count, 3)
		XCTAssertEqual(model.healthDetail.rows[0].status, t(DesktopCopy.healthStatusWarning))
		XCTAssertEqual(model.healthDetail.rows[1].status, t(DesktopCopy.healthStatusFailed))
		XCTAssertEqual(model.healthDetail.rows[1].recovery, "agentdeck usage price update")
		XCTAssertEqual(model.healthDetail.rows[2].status, t(DesktopCopy.healthStatusOK))
	}

	func testHealthRecoveryActionsAreClassifiedAndCopyDoesNotChangeHealth() async throws {
		let checks: [[String: Any]] = [
			["name": "state_lock", "status": "warning", "resource": "state", "reason": "lock_live", "action_kind": "retry"],
			["name": "extensions", "status": "warning", "resource": "extension_inventory", "reason": "extension_stale_inventory", "action_kind": "synchronize_inventory", "recovery_command": "agentdeck extension scan", "count": 2],
			["name": "extensions", "status": "failed", "resource": "extension_inventory", "reason": "extension_fingerprint_update_failed", "action_kind": "diagnose", "diagnostic_command": "agentdeck extension doctor"],
			["name": "state_lock", "status": "warning", "resource": "state", "reason": "lock_legacy", "action_kind": "manual_prerequisite", "manual_prerequisite": "prereq_legacy_lock_removal"],
		]
		let health: [String: Any] = ["available": true, "status": "error", "healthy": false, "problems": 4, "warnings": 3, "errors": 1, "checks": checks]
		let model = await readyModel(envelope: WireFixture.envelope(health: health))
		let rows = model.healthDetail.rows
		XCTAssertNil(rows[0].actionLabel)
		XCTAssertEqual(rows[1].actionLabel, t(DesktopCopy.healthCopySync))
		XCTAssertEqual(rows[1].actionContent, "agentdeck extension scan")
		XCTAssertTrue(rows[1].accessibilityText(expanded: false).contains(t(DesktopCopy.healthAffectedCount, 2)))
		XCTAssertEqual(rows[1].effect, t(DesktopCopy.healthEffectStale))
		XCTAssertEqual(rows[2].actionLabel, t(DesktopCopy.healthCopyDiagnostic))
		XCTAssertEqual(rows[2].actionContent, "agentdeck extension doctor")
		XCTAssertEqual(rows[2].effect, t(DesktopCopy.healthEffectIncomplete))
		XCTAssertEqual(rows[3].actionLabel, t(DesktopCopy.healthCopySafety))
		let safety = try XCTUnwrap(rows[3].actionContent)
		let expectedSafety = try XCTUnwrap(DesktopCopy.healthPrerequisiteKeys["prereq_legacy_lock_removal"])
		XCTAssertEqual(safety, t(expectedSafety))
		XCTAssertNil(rows[3].recovery)
		XCTAssertEqual(model.notices.filter(\.opensHealthDetail).count, 3)
		let original = model.healthDetail
		let pasteboard = NSPasteboard.withUniqueName()
		defer { pasteboard.releaseGlobally() }
		model.copyHealthAction(rows[1], to: pasteboard)
		XCTAssertEqual(pasteboard.string(forType: .string), "agentdeck extension scan")
		XCTAssertEqual(model.copiedHealthRowID, rows[1].id)
		XCTAssertEqual(model.healthDetail, original)
		// The copied state clears 1.6s after the copy. Poll with a bounded
		// deadline rather than sleeping a fixed 100ms past it, which a loaded
		// runner can miss before the reset task is scheduled.
		let deadline = ContinuousClock.now + .seconds(5)
		while model.copiedHealthRowID != nil, ContinuousClock.now < deadline {
			try await Task.sleep(for: .milliseconds(50))
		}
		XCTAssertNil(model.copiedHealthRowID)
		XCTAssertEqual(model.healthDetail, original)
	}

	func testHealthCheckNamesAndAffectedCountsAreLocalized() async {
		let names = ["state_permissions", "database", "hook_deliveries", "future_check"]
		let checks: [[String: Any]] = names.map { ["name": $0, "status": "warning", "count": 2] } + [[
			"name": "extensions", "status": "warning", "resource": "extension_inventory",
			"reason": "extension_stale_inventory", "action_kind": "synchronize_inventory",
			"recovery_command": "agentdeck extension scan", "count": 2,
		]]
		let health: [String: Any] = [
			"available": true, "status": "warning", "healthy": false,
			"problems": checks.count, "warnings": checks.count, "errors": 0, "checks": checks,
		]
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let rows = await readyModel(envelope: WireFixture.envelope(health: health)).healthDetail.rows
			let expected = names.map { t(DesktopCopy.healthCheckNameKeys[$0] ?? DesktopCopy.healthUnknownCheck) } + [t(DesktopCopy.healthExtensions)]
			XCTAssertEqual(rows.map(\.name), expected)
			XCTAssertTrue(rows.dropLast().allSatisfy { !$0.accessibilityText(expanded: false).contains(t(DesktopCopy.healthAffectedCount, 2)) })
			XCTAssertTrue(rows.last?.accessibilityText(expanded: false).contains(t(DesktopCopy.healthAffectedCount, 2)) == true)
		}
	}

	func testInstallationHealthDescriptionsUseWireCodesInBothLanguages() async throws {
		// These are doctor/desktop fixture shapes: reason is intentionally not
		// equal to code. Testing dictionary membership alone misses the regression.
		let checks: [[String: Any]] = [
			["name": "installation", "status": "warning", "code": "not_installed", "reason": "receipt_missing"],
			["name": "managed_command_owner", "status": "warning", "code": "managed_command_owner_mismatch", "reason": "claude,codex"],
			["name": "state_lock", "status": "warning", "resource": "state", "reason": "lock_live"],
			["name": "future_check", "status": "warning", "code": "future_code", "reason": "not_installed"],
		]
		let health: [String: Any] = [
			"available": true, "status": "warning", "healthy": false,
			"problems": checks.count, "warnings": checks.count, "errors": 0, "checks": checks,
		]
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let model = await readyModel(envelope: WireFixture.envelope(health: health))
			let rows = model.healthDetail.rows
			XCTAssertEqual(rows.count, 4)
			let expected = language == "en" ? [
				"This copy is not installed; isolated state is in use.",
				"The Hook command belongs to another AgentDeck installation.",
			] : ["此副本未安装，正在使用隔离状态。", "Hook 命令属于另一个 AgentDeck 安装。"]
			XCTAssertEqual(Array(rows.prefix(2).map(\.name)), language == "en" ? ["Installation", "Hook command owner"] : ["安装", "Hook 命令归属"])
			for index in 0..<2 {
				XCTAssertEqual(rows[index].cause, expected[index])
				XCTAssertTrue(rows[index].hasDisclosure, "the description must reach the visible detail row")
				XCTAssertTrue(rows[index].accessibilityText(expanded: true).contains(expected[index]))
				XCTAssertNil(rows[index].reasonLabel, "do not also interpret the wire code as a reason label")
				XCTAssertNil(rows[index].actionContent, "copy routing must not invent an executable action")
			}
			XCTAssertEqual(rows[2].cause, t(DesktopCopy.healthCauseStateLive))
			XCTAssertEqual(rows[2].reasonLabel, t("Active lock"))
			XCTAssertNil(rows[3].cause)
			XCTAssertNil(rows[3].reasonLabel)
			XCTAssertFalse(rows[3].hasDisclosure)
		}
	}

	func testUnreadableSessionFilesShowLocationAndReasonInBothLanguages() async throws {
		let checks: [[String: Any]] = [
			["name": "source", "status": "warning", "code": "source_unreadable", "resource": "codex_archive", "reason": "rollout_truncated_or_empty", "count": 3],
			["name": "source", "status": "warning", "code": "source_unreadable", "resource": "claude_project", "reason": "source_permission_denied", "count": 1],
			["name": "source", "status": "warning", "code": "source_unreadable", "resource": "transcript", "reason": "source_proof_unverifiable", "count": 1],
			["name": "source", "status": "warning", "code": "source_unreadable", "resource": "opencode_db", "reason": "opencode_unsupported_schema", "count": 1],
			["name": "source", "status": "warning", "code": "source_unreadable", "resource": "future_location", "reason": "future_reason", "count": 1],
		]
		let health: [String: Any] = [
			"available": true, "status": "warning", "healthy": false,
			"problems": checks.count, "warnings": checks.count, "errors": 0, "checks": checks,
		]
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for (language, name, expected) in [
			("en", "Unreadable session files", [
				("Codex archived sessions folder", "The file is incomplete or empty."),
				("Claude projects folder", "AgentDeck has no permission to read it."),
				("Other session folder", "AgentDeck couldn’t verify the database connection. Antigravity sources were skipped this scan and will be retried automatically."),
				("OpenCode database", "OpenCode database format is not supported."),
				("Other session folder", "The file could not be read."),
			]),
			("zh-Hans", "无法读取的会话文件", [
				("Codex 归档会话目录", "文件不完整或为空。"),
				("Claude 项目目录", "AgentDeck 没有读取权限。"),
				("其他会话目录", "AgentDeck 无法核验数据库连接。本轮未导入这些 Antigravity 来源，后续将自动重试。"),
				("OpenCode 数据库", "不支持此 OpenCode 数据库的格式。"),
				("其他会话目录", "文件无法读取。"),
			]),
		] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let rows = await readyModel(envelope: WireFixture.envelope(health: health)).healthDetail.rows
			XCTAssertEqual(rows.count, expected.count)
			for (row, (location, cause)) in zip(rows, expected) {
				XCTAssertEqual(row.name, name)
				XCTAssertEqual(row.reasonLabel, location)
				XCTAssertEqual(row.cause, cause)
				XCTAssertTrue(row.hasDisclosure)
				XCTAssertTrue(row.accessibilityText(expanded: false).contains(t(DesktopCopy.healthAffectedCount, Int64(row.count ?? 0))))
				XCTAssertTrue(row.accessibilityText(expanded: true).contains("\(location), \(cause)"))
				XCTAssertNil(row.actionContent)
			}
		}
	}

	private func sourceWarning(resource: String, reason: String = "source_format_unrecognized", count: Int) -> [String: Any] {
		["name": "source", "status": "warning", "code": "source_unreadable",
		 "resource": resource, "reason": reason, "count": count]
	}

	private func sourceHealthEnvelope(_ warnings: [[String: Any]]) -> DesktopWireEnvelopeV1 {
		let passed = ["state_permissions", "database"].map { ["name": $0, "status": "ok"] }
		return WireFixture.envelope(health: [
			"available": true, "status": warnings.isEmpty ? "healthy" : "warning", "healthy": warnings.isEmpty,
			"problems": warnings.count, "warnings": warnings.count, "errors": 0, "checks": passed + warnings,
		])
	}

	func testUnrecognizedSourceHealthSpecimensAt420Points() async throws {
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		typealias Group = (check: [String: Any], count: Int, location: (en: String, zh: String), cause: (en: String, zh: String))
		let unrecognized = ("AgentDeck doesn’t recognize this file’s format yet. Usage already counted is kept.",
			"AgentDeck 还不认识这个文件的格式。已计入的用量保留不变。")
		let archive = ("Codex archived sessions folder", "Codex 归档会话目录")
		let specimens: [(String, [Group])] = [
			("sourceFormat", [
				(sourceWarning(resource: "codex_active", count: 3), 3, ("Codex sessions folder", "Codex 会话目录"), unrecognized),
			]),
			("sourceMixed", [
				(sourceWarning(resource: "codex_archive", count: 2), 2, archive, unrecognized),
				(sourceWarning(resource: "codex_archive", reason: "rollout_invalid", count: 1), 1, archive, ("The file is damaged.", "文件已损坏。")),
			]),
			("sourceFallback", [
				(sourceWarning(resource: "transcript", count: 1), 1, ("Other session folder", "其他会话目录"), unrecognized),
				(sourceWarning(resource: "claude_project", reason: "source_unreadable", count: 2), 2,
				 ("Claude projects folder", "Claude 项目目录"), ("The file could not be read.", "文件无法读取。")),
			]),
		]
		for (language, english) in [("en", true), ("zh-Hans", false)] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			for (specimen, groups) in specimens {
				let model = await readyModel(envelope: sourceHealthEnvelope(groups.map(\.check)))
				let (visible, folded) = model.healthDetail.listSections
				XCTAssertEqual(visible.count, groups.count, specimen)
				XCTAssertEqual(Set(visible.map(\.id)).count, groups.count, specimen)
				XCTAssertEqual(folded.map(\.checkName), ["state_permissions", "database"], specimen)
				for (row, group) in zip(visible, groups) {
					XCTAssertEqual(row.name, english ? "Unreadable session files" : "无法读取的会话文件")
					XCTAssertEqual(row.status, english ? "Warning" : "警告")
					XCTAssertEqual(row.count, group.count)
					XCTAssertEqual(row.reasonLabel, english ? group.location.en : group.location.zh)
					XCTAssertEqual(row.cause, english ? group.cause.en : group.cause.zh)
					XCTAssertNil(row.actionContent)
					XCTAssertNil(row.actionLabel)
					XCTAssertNil(row.recovery)
					XCTAssertNil(row.recoveryProse)
				}
				XCTAssertEqual(model.healthAttention, .warning, specimen)
				XCTAssertTrue(model.notices.isEmpty, "\(specimen): warning dot only")
				for scheme in [ColorScheme.light, .dark] {
					let label = "\(specimen)-\(english ? "en" : "zh")-\(scheme == .light ? "light" : "dark")"
					try await verifySourceHealthSurface(model, scheme: scheme, label: label)
				}
			}
		}
	}

	private func verifySourceHealthSurface(_ model: MenuBarViewModel, scheme: ColorScheme, label: String) async throws {
		let size = NSSize(width: 420, height: MenuBarGeometry.maximumHeight)
		let host = HostedWindow(rootView: AnyView(MenuBarSurfaceView(model: model)
			.environment(\.colorScheme, scheme)), size: size, title: label, orderFront: false)
		defer { host.close() }
		host.window.appearance = NSAppearance(named: scheme == .light ? .aqua : .darkAqua)

		func press(_ role: String, _ title: String) async throws {
			let node = try XCTUnwrap(host.node(role: role, label: title), "\(label): \(title)")
			XCTAssertEqual(AXProbe.press(node.object), true, "\(label): \(title)")
			try await host.settle()
		}

		try await host.settle()
		try await press("AXButton", "\(t(DesktopCopy.healthTitle)) · \(t(DesktopCopy.healthAttention))")
		XCTAssertTrue(model.showsHealthDetail, label)
		let sections = model.healthDetail.listSections
		for row in sections.visible {
			XCTAssertEqual(host.node(role: "AXDisclosureTriangle", label: row.accessibilityText(expanded: true))?.value, "1", label)
		}
		let fold = t(DesktopCopy.healthPassed, Int64(sections.folded.count))
		XCTAssertEqual(host.node(role: "AXDisclosureTriangle", label: fold)?.value, "0", label)
		XCTAssertFalse(host.nodes.contains { $0.role == "AXButton" && $0.label == t(DesktopCopy.healthCopyRecovery) }, label)

		let view = host.hosting
		XCTAssertEqual(view.bounds.width, 420, label)
		let bitmap = try XCTUnwrap(view.bitmapImageRepForCachingDisplay(in: view.bounds), label)
		view.cacheDisplay(in: view.bounds, to: bitmap)
		let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]), label)
		let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
		attachment.name = label
		attachment.lifetime = .keepAlways
		add(attachment)

		let row = try XCTUnwrap(sections.visible.first, label)
		try await press("AXDisclosureTriangle", row.accessibilityText(expanded: true))
		XCTAssertEqual(host.node(role: "AXDisclosureTriangle", label: row.accessibilityText(expanded: false))?.value, "0", label)
		try await press("AXDisclosureTriangle", row.accessibilityText(expanded: false))
		XCTAssertEqual(host.node(role: "AXDisclosureTriangle", label: row.accessibilityText(expanded: true))?.value, "1", label)
		try await press("AXDisclosureTriangle", fold)
		XCTAssertEqual(host.node(role: "AXDisclosureTriangle", label: fold)?.value, "1", label)
		XCTAssertTrue(sections.folded.allSatisfy { host.shows($0.name) }, label)
		try await press("AXDisclosureTriangle", fold)
		XCTAssertEqual(host.node(role: "AXDisclosureTriangle", label: fold)?.value, "0", label)
		try await press("AXButton", t(DesktopCopy.healthBack))
		XCTAssertFalse(model.showsHealthDetail, label)
	}

	func testUnrecognizedSourceRecoveryRemovesOnlyTheRecoveredGroup() async {
		let format = sourceWarning(resource: "codex_archive", count: 2)
		let damaged = sourceWarning(resource: "codex_archive", reason: "rollout_invalid", count: 1)
		let host = StubDesktopHost(behavior: .envelope(sourceHealthEnvelope([format, damaged])))
		let model = await makeModel(host: host, snapshotStore: healthySnapshotStore())
		await model.coordinator.refresh()
		model.showsHealthDetail = true
		XCTAssertEqual(model.healthDetail.listSections.visible.map(\.count), [2, 1])
		XCTAssertEqual(model.healthAttention, .warning)

		host.behavior = .envelope(sourceHealthEnvelope([damaged]))
		await model.coordinator.refresh()
		XCTAssertEqual(model.healthDetail.listSections.visible.map(\.count), [1])
		XCTAssertEqual(model.healthDetail.listSections.visible.first?.cause, t("The file is damaged."))
		XCTAssertEqual(model.healthAttention, .warning)

		host.behavior = .envelope(sourceHealthEnvelope([]))
		await model.coordinator.refresh()
		XCTAssertTrue(model.showsHealthDetail)
		XCTAssertTrue(model.healthDetail.listSections.visible.isEmpty)
		XCTAssertEqual(model.healthDetail.listSections.folded.map(\.checkName), ["state_permissions", "database"])
		XCTAssertNil(model.healthAttention)
		XCTAssertTrue(model.notices.isEmpty)
	}

	func testUnknownAndMismatchedHealthActionsFailClosed() async {
		let checks: [[String: Any]] = [
			["name": "extensions", "status": "warning", "resource": "extension_inventory", "reason": "extension_stale_inventory", "action_kind": "synchronize_inventory", "recovery_command": "dangerous command"],
			["name": "extensions", "status": "warning", "resource": "extension_inventory", "reason": "extension_discovery_failed", "action_kind": "manual_prerequisite", "manual_prerequisite": "unknown_key"],
			["name": "extensions", "status": "warning", "resource": "extension_inventory", "reason": "future_reason", "action_kind": "diagnose", "diagnostic_command": "agentdeck doctor"],
			["name": "extensions", "status": "warning", "resource": "extension_inventory", "reason": "lock_legacy", "action_kind": "manual_prerequisite", "manual_prerequisite": "prereq_legacy_lock_removal"],
			["name": "state_lock", "status": "warning", "resource": "extension_inventory", "reason": "extension_stale_inventory", "action_kind": "synchronize_inventory", "recovery_command": "agentdeck extension scan"],
		]
		let health: [String: Any] = ["available": true, "status": "warning", "healthy": false, "problems": checks.count, "warnings": checks.count, "errors": 0, "checks": checks]
		let model = await readyModel(envelope: WireFixture.envelope(health: health))
		XCTAssertTrue(model.healthDetail.rows.allSatisfy { $0.actionContent == nil && $0.actionLabel == nil })
	}

	func testLaunchServicesStaysInHealthDetailWithANameAndDisablesActions() async {
		for state in ["consistent", "not_applicable", "conflict", "stale", "unknown"] {
			let warning = !["consistent", "not_applicable"].contains(state)
			let health: [String: Any] = ["available": true, "status": warning ? "degraded" : "healthy", "healthy": !warning, "problems": warning ? 1 : 0, "warnings": warning ? 1 : 0, "errors": 0, "checks": [["name": "launchservices", "status": warning ? "warning" : "ok", "code": "launchservices_\(state)", "resource": "launchservices_registration", "reason": "launchservices_\(state)"]]]
			let model = await readyModel(envelope: WireFixture.envelope(health: health))
			XCTAssertFalse(model.notices.contains { $0.id.hasPrefix("health") }, state)
			XCTAssertEqual(model.healthDetail.rows.count, 1)
			XCTAssertEqual(model.healthDetail.rows.first?.name, t("App registration"))
			XCTAssertEqual(model.healthDetail.rows.first?.cause, warning ? t(DesktopCopy.healthCodeCauseKeys["launchservices_\(state)"] ?? "") : nil)
			XCTAssertNil(model.healthDetail.rows.first?.severity, state)
			XCTAssertEqual(model.healthDetail.rows.first?.status, t(DesktopCopy.healthStatusOK), state)
			XCTAssertNil(model.healthDetail.rows.first?.actionContent)
			XCTAssertNil(model.healthDetail.rows.first?.actionLabel)
		}
	}

	func testARunningScanIsNotANoticeAndDoesNotHideOtherProblems() async {
		let scan: [String: Any] = ["name": "scan_lock", "status": "warning", "code": "lock_live", "resource": "scan", "reason": "lock_live", "action_kind": "retry"]
		let conflict: [String: Any] = ["name": "launchservices", "status": "warning", "code": "launchservices_conflict", "reason": "launchservices_conflict"]
		let database: [String: Any] = ["name": "database", "status": "warning"]
		func health(_ checks: [[String: Any]]) -> [String: Any] {
			["available": true, "status": "degraded", "healthy": false, "problems": checks.count, "warnings": checks.count, "errors": 0, "checks": checks]
		}
		let quiet = await readyModel(envelope: WireFixture.envelope(health: health([scan, conflict])))
		XCTAssertFalse(quiet.notices.contains { $0.id.hasPrefix("health") })
		XCTAssertEqual(quiet.healthDetail.rows.count, 2)

		let mixed = await readyModel(envelope: WireFixture.envelope(health: health([scan, conflict, database])))
		XCTAssertFalse(mixed.notices.contains { $0.id.hasPrefix("health") }, "a warning without a recovery stays in Health")
		XCTAssertEqual(mixed.healthAttention, .warning)

		XCTAssertEqual(mixed.healthDetail.rows.filter { $0.severity != nil }.map(\.name), [t(DesktopCopy.healthCheckNameKeys["database"] ?? "")])

		// A running state operation ends by itself; an unclear scan lock shows.
		let state: [String: Any] = ["name": "state_lock", "status": "warning", "code": "lock_live", "resource": "state", "reason": "lock_live"]
		let legacy: [String: Any] = ["name": "scan_lock", "status": "warning", "code": "lock_legacy", "resource": "scan", "reason": "lock_legacy"]
		let shown = await readyModel(envelope: WireFixture.envelope(health: health([state, legacy])))
		XCTAssertEqual(shown.notices.filter { $0.id.hasPrefix("health.recovery") }.map(\.text), [t(DesktopCopy.healthNoticeLegacyScan)])
	}

	func testTheHealthNoticeNamesTheFailedChecks() async {
		let checks: [[String: Any]] = [
			["name": "installation", "status": "ok"],
			["name": "database", "status": "warning"],
			["name": "launchservices", "status": "warning", "code": "launchservices_unknown", "reason": "launchservices_unknown"],
			["name": "extensions", "status": "warning", "resource": "extension_inventory", "reason": "extension_stale_inventory"],
			["name": "prices", "status": "error"],
		]
		// The doctor totals may include rows the snapshot does not carry.
		let health: [String: Any] = ["available": true, "status": "error", "healthy": false, "problems": 9, "warnings": 7, "errors": 2, "checks": checks]
		let model = await readyModel(envelope: WireFixture.envelope(health: health))
		let rows = model.healthDetail.rows
		XCTAssertEqual(rows.map { $0.severity != nil }, [true, true, true, false, false])
		XCTAssertEqual(rows.map(\.name), ["database", "extensions", "prices", "installation", "launchservices"].map { t(DesktopCopy.healthCheckNameKeys[$0] ?? DesktopCopy.healthExtensions) })
		XCTAssertEqual(model.notices.last { $0.id == "health" }?.text, t(DesktopCopy.healthFailedOne, t(DesktopCopy.healthCheckNameKeys["prices"]!)))
		let more: [String: Any] = ["available": true, "status": "error", "healthy": false, "problems": 2, "warnings": 0, "errors": 2,
			"checks": [["name": "prices", "status": "error"], ["name": "database", "status": "error"]]]
		let two = await readyModel(envelope: WireFixture.envelope(health: more))
		XCTAssertEqual(two.notices.last { $0.id == "health" }?.text,
			t(DesktopCopy.healthFailedMany, t(DesktopCopy.healthCheckNameKeys["prices"]!), Int64(2), Int64(1)))

		let passed = checks.filter { $0["status"] as? String == "ok" }
		let mismatched: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": 1, "warnings": 1, "errors": 0, "checks": passed]
		let none = await readyModel(envelope: WireFixture.envelope(health: mismatched))
		XCTAssertFalse(none.notices.contains { $0.id == "health" })
	}

	func testAnInstalledCopyIsNotAProblem() async {
		for channel in ["homebrew_cask", "homebrew_formula", "make", "local_app", "future_channel"] {
			let health: [String: Any] = ["available": true, "status": "healthy", "healthy": true, "problems": 0, "warnings": 0, "errors": 0, "checks": [["name": "installation", "status": "ok", "reason": channel]]]
			let model = await readyModel(envelope: WireFixture.envelope(health: health))
			XCTAssertTrue(model.notices.isEmpty, channel)
			XCTAssertEqual(model.healthDetail.rows.map(\.status), [t(DesktopCopy.healthStatusOK)], channel)
		}
	}

	func testEveryHealthCheckGoEmitsHasANameInBothLanguages() throws {
		let repository = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
		let data = try Data(contentsOf: repository.appendingPathComponent("desktop/fixtures/v1/health-vocabulary.json"))
		let names = try XCTUnwrap((JSONSerialization.jsonObject(with: data) as? [String: [String]])?["names"])
		XCTAssertFalse(names.isEmpty)
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let missingTranslation = "<missing health check translation>"
		for name in names {
			let key = try XCTUnwrap(DesktopCopy.healthCheckNameKeys[name], name)
			setenv("AGENTDECK_TEST_LOCALE", "en", 1)
			XCTAssertEqual(DesktopLocale.bundle.localizedString(forKey: key, value: missingTranslation, table: nil), key, name)
			setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
			let chinese = DesktopLocale.bundle.localizedString(forKey: key, value: missingTranslation, table: nil)
			XCTAssertNotEqual(chinese, missingTranslation, name)
			XCTAssertNotEqual(chinese, key, name)
			if name == "provider_credential_key" {
				XCTAssertEqual(chinese, "服务商凭据密钥")
			}
			if name == "provider_credential_authentication" {
				XCTAssertEqual(chinese, "服务商凭据解密")
			}
		}
	}

	func testPriceFreshnessHealthListKeepsPricingTogetherWithoutChangingSeverity() async throws {
		let prices = ["name": "prices", "status": "ok"]
		let fresh = ["name": "price_freshness", "status": "ok"]
		let prior = ["name": "state", "status": "warning"]
		let later = ["name": "sessions", "status": "error"]
		let passed = ["name": "installation", "status": "ok"]
		let warning: [String: Any] = [
			"name": "price_freshness", "status": "warning", "code": "price_catalog_stale",
			"reason": "price_catalog_stale", "count": 37, "age_basis": "online_confirmation",
		]
		let failure: [String: Any] = [
			"name": "price_freshness", "status": "ok", "reason": "price_update_failed", "count": 18,
			"age_basis": "online_confirmation", "last_update_outcome": "failed", "resource": "price_catalog",
			"action_kind": "update_prices", "recovery_command": "agentdeck price update",
		]
		func model(_ checks: [[String: Any]]) async -> MenuBarViewModel {
			let health: [String: Any] = ["available": true, "status": "healthy", "healthy": true,
				"problems": 0, "warnings": 0, "errors": 0, "checks": checks]
			return await readyModel(envelope: WireFixture.envelope(health: health))
		}

		let stale = await model([prior, prices, warning, later, passed])
		let displayed = stale.healthDetail.listSections
		XCTAssertEqual(displayed.visible.map(\.checkName), ["state", "prices", "price_freshness", "sessions"])
		XCTAssertEqual(displayed.visible.map(\.severity), [.warning, nil, .warning, .error])
		XCTAssertEqual(displayed.folded.map(\.checkName), ["installation"])
		let staleAge = try XCTUnwrap(displayed.visible.first { $0.checkName == "price_freshness" })
		XCTAssertNil(staleAge.count)
		XCTAssertTrue(staleAge.cause?.contains("37") == true)
		let staleOnly = await model([prices, warning])
		XCTAssertEqual(staleOnly.healthAttention, .warning)
		XCTAssertFalse(staleOnly.notices.contains { $0.id.hasPrefix("health") })

		let failed = await model([prices, failure, passed])
		let shown = failed.healthDetail.listSections.visible
		XCTAssertEqual(shown.map(\.checkName), ["prices", "price_freshness"])
		let row = try XCTUnwrap(shown.last)
		XCTAssertTrue(row.opensInHealthList)
		XCTAssertNil(row.severity)
		XCTAssertNil(row.count)
		XCTAssertTrue(row.cause?.contains("18") == true)
		XCTAssertEqual(row.failure, t(DesktopCopy.priceHealthFailureNoTime))
		XCTAssertEqual(row.actionLabel, t(DesktopCopy.priceHealthCopyUpdate))
		XCTAssertEqual(row.actionContent, "agentdeck price update")
		XCTAssertNil(failed.healthAttention)
		XCTAssertFalse(failed.notices.contains { $0.id.hasPrefix("health") })

		func fittedHeight<Content: View>(_ view: Content) -> CGFloat {
			let hosting = NSHostingView(rootView: view.frame(width: 420))
			hosting.layoutSubtreeIfNeeded()
			return hosting.fittingSize.height
		}
		let foldedOnly = await model([passed])
		let expandedPairAndFold = VStack(alignment: .leading, spacing: 0) {
			ForEach(shown) { HealthCheckRowView(row: $0, model: failed, initiallyExpanded: true).healthRowSeparator() }
			HealthCheckListView(model: foldedOnly)
		}
		var ageWithoutFailure = row
		ageWithoutFailure.failure = nil
		XCTAssertGreaterThan(
			fittedHeight(HealthCheckRowView(row: row, model: failed)),
			fittedHeight(HealthCheckRowView(row: ageWithoutFailure, model: failed))
		)
		XCTAssertEqual(
			fittedHeight(HealthCheckListView(model: failed)),
			fittedHeight(expandedPairAndFold),
			accuracy: 1,
			"The pricing rows and expanded failure details should be visible above the folded normal checks."
		)

		let normal = await model([prior, passed, prices, fresh, later])
		XCTAssertEqual(normal.healthDetail.listSections.visible.map(\.checkName), ["state", "sessions"])
		XCTAssertEqual(normal.healthDetail.listSections.folded.map(\.checkName), ["installation", "prices", "price_freshness"])
		XCTAssertFalse(try XCTUnwrap(normal.healthDetail.listSections.folded.last).hasDisclosure)
		let noPrices = await model([prior, warning, passed])
		XCTAssertEqual(noPrices.healthDetail.listSections.visible.map(\.checkName), ["state", "price_freshness"])
		let failedWithoutPrices = await model([failure, passed])
		XCTAssertEqual(failedWithoutPrices.healthDetail.listSections.visible.map(\.checkName), ["price_freshness"])
		XCTAssertNil(failedWithoutPrices.healthAttention)
		let noAge = await model([prior, prices, passed])
		XCTAssertEqual(noAge.healthDetail.listSections.folded.map(\.checkName), ["prices", "installation"])
	}

	func testPriceFreshnessHealthCopyUsesBilingualAgeAndLocalFailureTime() throws {
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2027-01-07T12:00:00Z"))
		let utc = try XCTUnwrap(TimeZone(identifier: "UTC"))
		let oneDay = DesktopHealthCheckV1(name: "price_freshness", status: "ok", count: 1,
			reason: "price_update_failed", ageBasis: "online_confirmation", lastUpdateOutcome: "failed")
		let unknown = DesktopHealthCheckV1(name: "price_freshness", status: "warning", code: "price_catalog_age_unknown",
			reason: "price_catalog_time_missing", lastUpdateOutcome: "failed", lastUpdateAt: "2026-12-31T23:30:00Z")

		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let oneEN = try XCTUnwrap(PriceFreshnessHealthCopy(check: oneDay, now: now, timeZone: utc))
		XCTAssertEqual(oneEN.cause, "The price catalog was last confirmed online 1 day ago, still within 30 days.")
		XCTAssertEqual(oneEN.next, "Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this failure note goes away after it succeeds.")
		let unknownEN = try XCTUnwrap(PriceFreshnessHealthCopy(check: unknown, now: now, timeZone: utc))
		XCTAssertEqual(unknownEN.next, "Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds.")
		XCTAssertEqual(unknownEN.failure, "The last update failed on Dec 31, 2026, 23:30 UTC; the current catalog is unchanged.")

		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let oneZH = try XCTUnwrap(PriceFreshnessHealthCopy(check: oneDay, now: now, timeZone: utc))
		XCTAssertEqual(oneZH.cause, "价目表最近一次在线确认是 1 天前，仍在 30 天内。")
		XCTAssertEqual(oneZH.next, "在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后不再显示这条失败说明。")
		XCTAssertEqual(oneZH.failure, "最近一次更新失败，记录里没有失败时刻；现有价目表没有改动。")
		let offset = try XCTUnwrap(TimeZone(secondsFromGMT: 8 * 3600))
		let unknownZH = try XCTUnwrap(PriceFreshnessHealthCopy(check: unknown, now: now, timeZone: offset))
		XCTAssertEqual(unknownZH.cause, "价目表缺少可用的时刻记录，无法计算时效。")
		XCTAssertEqual(unknownZH.next, "在终端运行 agentdeck price update，下载并确认 models.dev 的当前目录；成功后此项恢复正常。")
		XCTAssertEqual(unknownZH.failure, "最近一次更新于 1月1日 07:30 GMT+8 失败，现有价目表没有改动。")
	}

	/// An acceptance clock sets the process time zone (`NSTimeZone.default`),
	/// which `TimeZone.current` does not follow; the Health failure moment is
	/// written in the process zone.
	func testHealthPriceFailureTimeFollowsTheProcessTimeZone() async throws {
		let environment = ProcessInfo.processInfo.environment
		let previousLocale = environment["AGENTDECK_TEST_LOCALE"]
		let previousTZ = environment["TZ"]
		let previousDefault = NSTimeZone.default
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
			restoreProcessTimeZone(tz: previousTZ, default: previousDefault)
		}
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		// The system zone is not UTC, whatever zone the test runner has.
		setenv("TZ", "America/Los_Angeles", 1)
		NSTimeZone.resetSystemTimeZone()
		XCTAssertEqual(TimeZone.current.identifier, "America/Los_Angeles")

		let failed: [String: Any] = [
			"name": "price_freshness", "status": "ok", "reason": "price_update_failed", "count": 18,
			"age_basis": "online_confirmation", "last_update_outcome": "failed", "last_update_at": "2026-08-12T11:30:00Z",
			"resource": "price_catalog", "action_kind": "update_prices", "recovery_command": "agentdeck price update",
		]
		let health: [String: Any] = ["available": true, "status": "healthy", "healthy": true,
			"problems": 0, "warnings": 0, "errors": 0, "checks": [failed]]
		func failure(processZone: TimeZone) async throws -> String? {
			NSTimeZone.default = processZone
			let model = await readyModel(envelope: WireFixture.envelope(health: health))
			let row = try XCTUnwrap(model.healthDetail.listSections.visible.first { $0.checkName == "price_freshness" })
			return row.failure
		}

		let utc = try XCTUnwrap(TimeZone(identifier: "UTC"))
		let utcFailure = try await failure(processZone: utc)
		XCTAssertEqual(utcFailure, "最近一次更新于 8月12日 11:30 UTC 失败，现有价目表没有改动。")
		XCTAssertFalse(utcFailure?.contains("PDT") == true, "the system zone must not leak into the failure moment")

		let tokyo = try XCTUnwrap(TimeZone(identifier: "Asia/Tokyo"))
		let tokyoFailure = try await failure(processZone: tokyo)
		XCTAssertEqual(tokyoFailure, "最近一次更新于 8月12日 20:30 GMT+9 失败，现有价目表没有改动。")
	}

	/// Puts back `TZ`, the system zone and the process default. Assigning
	/// `NSTimeZone.default` pins it for the rest of the process, so it is
	/// unpinned first and pinned again only if it differed from the system zone.
	private func restoreProcessTimeZone(tz: String?, default previous: TimeZone) {
		if let tz { setenv("TZ", tz, 1) } else { unsetenv("TZ") }
		NSTimeZone.resetSystemTimeZone()
		CFTimeZoneSetDefault(nil)
		if NSTimeZone.default.identifier != previous.identifier { NSTimeZone.default = previous }
	}

	/// A wire hour is a wall-clock hour: the rhythm card's peak window and cell
	/// labels read it back unchanged when the process default zone is not the
	/// system's, as under an acceptance clock.
	func testRhythmHoursIgnoreADefaultZoneThatDiffersFromTheSystem() throws {
		let previousTZ = ProcessInfo.processInfo.environment["TZ"]
		let previousDefault = NSTimeZone.default
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			restoreProcessTimeZone(tz: previousTZ, default: previousDefault)
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		setenv("TZ", "America/Los_Angeles", 1)
		NSTimeZone.resetSystemTimeZone()
		NSTimeZone.default = try XCTUnwrap(TimeZone(identifier: "Asia/Shanghai"))
		XCTAssertEqual(TimeZone.current.identifier, "America/Los_Angeles")

		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		XCTAssertEqual(DesktopFormat.hourWindow(15), "3:00\u{202F}PM–4:00\u{202F}PM")
		XCTAssertEqual(DesktopFormat.hour(15), "3\u{202F}PM")
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		XCTAssertEqual(DesktopFormat.hourWindow(15), "15:00–16:00")
		XCTAssertEqual(DesktopFormat.hour(15), "15时")
	}

	func testRestoringTheProcessTimeZoneLeavesItFollowingTheSystem() throws {
		let previousTZ = ProcessInfo.processInfo.environment["TZ"]
		let previousDefault = NSTimeZone.default
		defer { restoreProcessTimeZone(tz: previousTZ, default: previousDefault) }

		NSTimeZone.default = try XCTUnwrap(TimeZone(identifier: "UTC"))
		restoreProcessTimeZone(tz: previousTZ, default: previousDefault)
		// A zone no runner is likely to be in.
		setenv("TZ", "Pacific/Chatham", 1)
		NSTimeZone.resetSystemTimeZone()
		XCTAssertEqual(NSTimeZone.default.identifier, "Pacific/Chatham", "the default must follow the system again")
	}

	func testARecoveryCommandWithoutAClassifiedActionIsShown() async {
		let health: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": 2, "warnings": 2, "errors": 0, "checks": [
			["name": "telemetry", "status": "warning", "code": "codex_memories_usage_not_counted", "reason": "codex_memories_usage_not_counted", "recovery_command": "agentdeck telemetry enable --write-codex-config"],
			["name": "extensions", "status": "warning", "resource": "extension_inventory", "reason": "extension_stale_inventory", "action_kind": "synchronize_inventory", "recovery_command": "agentdeck extension scan"],
		]]
		let rows = await readyModel(envelope: WireFixture.envelope(health: health)).healthDetail.rows
		XCTAssertEqual(rows.map(\.recovery), ["agentdeck telemetry enable --write-codex-config", nil])
	}

	func testProjectLabelsWithoutADirectoryAreLocalized() {
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		XCTAssertEqual(DesktopCopy.sessionProjectLabels.map { DesktopCopy.projectLabel($0) }, ["Codex 后台", "Claude 后台", "临时目录", "主目录", "Codex 对话", "Claude 对话"])
		XCTAssertEqual(DesktopCopy.projectLabel("agent-deck"), "agent-deck")
		XCTAssertEqual(DesktopCopy.projectLabel("ChatGPT Work"), "ChatGPT Work")
	}

	func testHealthDetailFoldsThePassedChecks() async throws {
		let failing: [String: Any] = ["name": "database", "status": "warning"]
		let passed: [[String: Any]] = ["installation", "prices", "usage_sources", "state_permissions"].map { ["name": $0, "status": "ok"] }
		func height(_ checks: [[String: Any]]) async -> CGFloat {
			let health: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": 1, "warnings": 1, "errors": 0, "checks": checks]
			let model = await readyModel(envelope: WireFixture.envelope(health: health))
			let hosting = NSHostingView(rootView: HealthCheckListView(model: model).frame(width: 420))
			hosting.layoutSubtreeIfNeeded()
			return hosting.fittingSize.height
		}
		let one = await height([failing, passed[0]])
		let four = await height([failing] + passed)
		XCTAssertEqual(one, four)
		let alone = await height([failing])
		XCTAssertGreaterThan(one, alone)
	}

	// MARK: Menu-bar item

	func testMenuBarValueModesChangeWhatTheItemRenders() async {
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		let model = await readyModel(preferences: preferences)

		XCTAssertEqual(preferences.menuBarValue, .cost)
		let cost = model.menuBarText
		XCTAssertNotNil(cost)

		preferences.menuBarValue = .tokens
		XCTAssertNotEqual(model.menuBarText, cost)

		preferences.menuBarValue = .icon
		XCTAssertNil(model.menuBarText, "icon-only renders no text at all")
	}

	func testMenuBarScopeFollowsThePanelFilterOnlyWhenAsked() async {
		let preferences = DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar())
		let model = await readyModel(preferences: preferences)

		model.selectedClient = "claude"
		let allClients = model.menuBarText
		preferences.menuBarScope = .followPanel
		XCTAssertNotEqual(model.menuBarText, allClients)

		preferences.menuBarScope = .allClients
		XCTAssertEqual(model.menuBarText, allClients)
	}

	func testGlyphBadgesOnlyForOfflineAndFailing() async {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(sessionsAvailable: false, partial: true)))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()

		XCTAssertTrue(model.qualifiers.contains(.partial))
		XCTAssertFalse(model.menuBarBadged, "a partial snapshot is still usable")
		XCTAssertEqual(model.menuBarAccessibilityLabel, t(DesktopCopy.appName))

		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()
		XCTAssertTrue(model.menuBarBadged)
		XCTAssertEqual(model.menuBarAccessibilityLabel, t(DesktopCopy.badgedFailing))
	}

	func testAllScopeAnnotatesSameNamedModelsAcrossClientsAndPreservesSingleClientSemantics() async {
		let allScope = WireFixture.scope(
			client: "all",
			tokensByPeriod: ["today": 1_000, "7d": 1_200, "30d": 1_200],
			modelsByPeriod: [
				"today": [
					.init(client: "codex", model: "gpt-6-luna", tokens: 600, share: "60.00"),
					.init(client: "claude", model: "gpt-6-luna", tokens: 400, share: "40.00"),
				],
				"7d": [
					.init(client: "claude", model: "gpt-6-luna", tokens: 900, share: "75.00"),
					.init(client: "codex", model: "gpt-6-luna", tokens: 300, share: "25.00"),
				],
				"30d": [
					.init(client: "claude", model: "gpt-6-luna", tokens: 900, share: "75.00"),
					.init(client: "codex", model: "gpt-6-luna", tokens: 300, share: "25.00"),
				],
			]
		)
		let codexScope = WireFixture.scope(
			client: "codex",
			tokensByPeriod: ["today": 600, "7d": 300, "30d": 300],
			modelsByPeriod: [
				"today": [.init(client: nil, model: "gpt-6-luna", tokens: 600, share: "100.00")],
				"7d": [.init(client: nil, model: "gpt-6-luna", tokens: 300, share: "100.00")],
				"30d": [.init(client: nil, model: "gpt-6-luna", tokens: 300, share: "100.00")],
			]
		)
		let claudeScope = WireFixture.scope(
			client: "claude",
			tokensByPeriod: ["today": 400, "7d": 900, "30d": 900],
			modelsByPeriod: [
				"today": [.init(client: nil, model: "gpt-6-luna", tokens: 400, share: "100.00")],
				"7d": [.init(client: nil, model: "gpt-6-luna", tokens: 900, share: "100.00")],
				"30d": [.init(client: nil, model: "gpt-6-luna", tokens: 900, share: "100.00")],
			]
		)
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(scopes: [allScope, codexScope, claudeScope])))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()

		model.selectedClient = "all"
		model.selectedPeriod = "today"
		let todayAll = model.breakdownPanel.models
		XCTAssertEqual(todayAll.map(\.label), ["gpt-6-luna · Codex", "gpt-6-luna · Claude"])
		XCTAssertEqual(todayAll.map(\.name), ["gpt-6-luna", "gpt-6-luna"])
		XCTAssertEqual(todayAll.map(\.client), ["Codex", "Claude"])
		XCTAssertEqual(todayAll.map(\.value), [DesktopFormat.tokens(600), DesktopFormat.tokens(400)])
		XCTAssertEqual(todayAll.map(\.shareText), [DesktopFormat.percent("60.00"), DesktopFormat.percent("40.00")])
		XCTAssertEqual(Set(todayAll.map(\.id)).count, 2)

		model.selectedPeriod = "7d"
		let weekAll = model.breakdownPanel.models
		XCTAssertEqual(weekAll.map(\.label), ["gpt-6-luna · Claude", "gpt-6-luna · Codex"])
		XCTAssertEqual(weekAll.map(\.value), [DesktopFormat.tokens(900), DesktopFormat.tokens(300)])
		XCTAssertEqual(weekAll.map(\.shareText), [DesktopFormat.percent("75.00"), DesktopFormat.percent("25.00")])
		XCTAssertEqual(todayAll[0].id, weekAll[1].id, "Codex model row keeps stable identity across rank changes")
		XCTAssertEqual(todayAll[1].id, weekAll[0].id, "Claude model row keeps stable identity across rank changes")

		model.selectedPeriod = "today"
		model.selectedClient = "codex"
		let todayCodex = model.breakdownPanel.models
		XCTAssertEqual(todayCodex.map(\.label), ["gpt-6-luna"])
		XCTAssertEqual(todayCodex.map(\.client), [nil])
		XCTAssertEqual(todayCodex.map(\.value), [DesktopFormat.tokens(600)])
		XCTAssertEqual(todayCodex.map(\.shareText), [DesktopFormat.percent("100.00")])

		model.selectedClient = "claude"
		let todayClaude = model.breakdownPanel.models
		XCTAssertEqual(todayClaude.map(\.label), ["gpt-6-luna"])
		XCTAssertEqual(todayClaude.map(\.value), [DesktopFormat.tokens(400)])
		XCTAssertEqual(todayClaude.map(\.shareText), [DesktopFormat.percent("100.00")])

		model.selectedPeriod = "30d"
		XCTAssertEqual(model.breakdownPanel.models.map(\.label), ["gpt-6-luna"])
		XCTAssertEqual(model.breakdownPanel.models.map(\.value), [DesktopFormat.tokens(900)])
	}

	// MARK: Token mix exclusivity

	private struct MixParts {
		var input: Int64, output: Int64, cacheRead: Int64, cacheWrite: Int64
		/// Producer `eventTokenTotal`: Codex counts input + output only (cached
		/// input and cache write are input subsets); Claude counts all four.
		func tokens(codex: Bool) -> Int64 {
			codex ? input + output : input + output + cacheRead + cacheWrite
		}
	}

	private func mixScope(
		_ client: String, _ parts: MixParts, tokens: Int64,
		periods: [String] = ["today", "7d", "30d"], available: Bool = true
	) -> [String: Any] {
		var scope = WireFixture.scope(client: client, periodsAvailable: available)
		var periodPayload = scope["periods"] as! [String: Any]
		let items = (periodPayload["items"] as! [[String: Any]]).map { item -> [String: Any] in
			guard periods.contains(item["period"] as! String) else { return item }
			var item = item
			var totals = item["totals"] as! [String: Any]
			totals["tokens"] = tokens
			totals["input_tokens"] = parts.input
			totals["output_tokens"] = parts.output
			totals["cached_read_tokens"] = parts.cacheRead
			totals["cache_write_tokens"] = parts.cacheWrite
			item["totals"] = totals
			return item
		}
		periodPayload["items"] = items
		scope["periods"] = periodPayload
		return scope
	}

	// Synthetic client split of the bug sample: the `all` raw totals
	// (input 181,601,130 / output 1,964,562 / read 432,089,550 / write 2,102,338)
	// and representative total 440,850,572 are the sample's; the split is not.
	private let codexMix = MixParts(input: 180_000_000, output: 1_000_000, cacheRead: 175_907_008, cacheWrite: 1_000_000)
	private let claudeMix = MixParts(input: 1_601_130, output: 964_562, cacheRead: 256_182_542, cacheWrite: 1_102_338)

	private func allMix(_ codex: MixParts, _ claude: MixParts) -> MixParts {
		MixParts(input: codex.input + claude.input, output: codex.output + claude.output,
			cacheRead: codex.cacheRead + claude.cacheRead, cacheWrite: codex.cacheWrite + claude.cacheWrite)
	}

	private func allTokens(_ codex: MixParts, _ claude: MixParts) -> Int64 {
		codex.tokens(codex: true) + claude.tokens(codex: false)
	}

	private func mixModel(_ scopes: [[String: Any]], client: String) async -> MenuBarViewModel {
		let model = await readyModel(envelope: WireFixture.envelope(scopes: scopes))
		model.selectedClient = client
		model.selectedPeriod = "30d"
		return model
	}

	private func assertMix(_ model: MenuBarViewModel, _ expected: [Int64], total: Int64, file: StaticString = #filePath, line: UInt = #line) {
		let mix = model.breakdownPanel.tokenMix
		XCTAssertEqual(mix.map(\.id), ["input", "output", "cache-read", "cache-write"], file: file, line: line)
		XCTAssertEqual(mix.map(\.value), expected.map { DesktopFormat.tokens($0) }, file: file, line: line)
		XCTAssertEqual(expected.reduce(0, +), total, file: file, line: line)
		XCTAssertEqual(mix.compactMap(\.share).reduce(0, +), 1, accuracy: 1e-9, file: file, line: line)
		for (row, value) in zip(mix, expected) {
			XCTAssertEqual(row.share ?? -1, Double(value) / Double(max(1, total)), accuracy: 1e-9, file: file, line: line)
		}
	}

	func testMixedTokenMixSubtractsOnlyTheCodexCachedInputOverlap() async {
		let all = allMix(codexMix, claudeMix)
		XCTAssertEqual([all.input, all.output, all.cacheRead, all.cacheWrite], [181_601_130, 1_964_562, 432_089_550, 2_102_338])
		let scopes = [
			mixScope("all", all, tokens: allTokens(codexMix, claudeMix)),
			mixScope("codex", codexMix, tokens: codexMix.tokens(codex: true)),
			mixScope("claude", claudeMix, tokens: claudeMix.tokens(codex: false)),
		]
		let model = await mixModel(scopes, client: "all")
		XCTAssertEqual(model.activePeriod?.totals.tokens, 440_850_572)
		assertMix(model, [4_694_122, 1_964_562, 432_089_550, 2_102_338], total: 440_850_572)
	}

	func testCodexOnlyTokenMixExcludesItsCachedInputFromInput() async {
		let scopes = [
			mixScope("all", codexMix, tokens: codexMix.tokens(codex: true)),
			mixScope("codex", codexMix, tokens: codexMix.tokens(codex: true)),
		]
		for client in ["all", "codex"] {
			let model = await mixModel(scopes, client: client)
			assertMix(model, [3_092_992, 1_000_000, 175_907_008, 1_000_000], total: 181_000_000)
		}
	}

	func testClaudeOnlyTokenMixKeepsIndependentCacheUntouched() async {
		let scopes = [
			mixScope("all", claudeMix, tokens: claudeMix.tokens(codex: false)),
			mixScope("claude", claudeMix, tokens: claudeMix.tokens(codex: false)),
		]
		for client in ["all", "claude"] {
			let model = await mixModel(scopes, client: client)
			assertMix(model, [1_601_130, 964_562, 256_182_542, 1_102_338], total: 259_850_572)
		}
	}

	func testSelectedClaudeScopeInAMixedSnapshotIgnoresCodexOverlap() async {
		let all = allMix(codexMix, claudeMix)
		let scopes = [
			mixScope("all", all, tokens: allTokens(codexMix, claudeMix)),
			mixScope("codex", codexMix, tokens: codexMix.tokens(codex: true)),
			mixScope("claude", claudeMix, tokens: claudeMix.tokens(codex: false)),
		]
		let model = await mixModel(scopes, client: "claude")
		assertMix(model, [1_601_130, 964_562, 256_182_542, 1_102_338], total: 259_850_572)
	}

	func testCodexCacheWriteConservesProducerTotalAcrossScopeAvailability() async {
		// Codex(11: in 10, out 1, read 4, write 2); Claude(17: 3, 2, 5, 7); all(28: 13, 3, 9, 9).
		let codex = MixParts(input: 10, output: 1, cacheRead: 4, cacheWrite: 2)
		let claude = MixParts(input: 3, output: 2, cacheRead: 5, cacheWrite: 7)
		let all = allMix(codex, claude)
		XCTAssertEqual([codex.tokens(codex: true), claude.tokens(codex: false), allTokens(codex, claude)], [11, 17, 28])
		let allScope = mixScope("all", all, tokens: 28)
		let claudeScope = mixScope("claude", claude, tokens: 17)
		let snapshots: [(String, [[String: Any]])] = [
			("codex available", [allScope, mixScope("codex", codex, tokens: 11), claudeScope]),
			("codex missing", [allScope, claudeScope]),
			("codex unavailable", [allScope, mixScope("codex", codex, tokens: 11, available: false), claudeScope]),
		]
		for (name, scopes) in snapshots {
			let model = await mixModel(scopes, client: "all")
			XCTAssertEqual(model.activePeriod?.totals.tokens, 28, name)
			assertMix(model, [7, 3, 9, 9], total: 28)
		}
		let codexModel = await mixModel([mixScope("all", codex, tokens: 11), mixScope("codex", codex, tokens: 11)], client: "codex")
		assertMix(codexModel, [4, 1, 4, 2], total: 11)
		let codexOnlyAll = await mixModel([mixScope("all", codex, tokens: 11)], client: "all")
		assertMix(codexOnlyAll, [4, 1, 4, 2], total: 11)
		let claudeModel = await mixModel(snapshots[0].1, client: "claude")
		assertMix(claudeModel, [3, 2, 5, 7], total: 17)
	}

	func testMixedCodexAnomalyTokenMixIsIndependentOfCodexScopeAvailability() async {
		// Codex read + write (12) exceeds its input (10); the producer accepts it.
		let codex = MixParts(input: 10, output: 1, cacheRead: 8, cacheWrite: 4)
		let claude = MixParts(input: 3, output: 2, cacheRead: 5, cacheWrite: 7)
		let allScope = mixScope("all", allMix(codex, claude), tokens: 28)
		let claudeScope = mixScope("claude", claude, tokens: 17)
		let snapshots: [(String, [[String: Any]])] = [
			("codex available", [allScope, mixScope("codex", codex, tokens: 11), claudeScope]),
			("codex missing", [allScope, claudeScope]),
			("codex unavailable", [allScope, mixScope("codex", codex, tokens: 11, available: false), claudeScope]),
		]
		for (name, scopes) in snapshots {
			let model = await mixModel(scopes, client: "all")
			XCTAssertEqual(model.breakdownPanel.tokenMix.map(\.value), [1, 3, 13, 11].map { DesktopFormat.tokens($0) }, name)
			assertMix(model, [1, 3, 13, 11], total: 28)
		}
		assertMix(await mixModel(snapshots[0].1, client: "codex"), [0, 1, 8, 4], total: 13)
		assertMix(await mixModel(snapshots[0].1, client: "claude"), [3, 2, 5, 7], total: 17)
	}

	func testZeroTokenMixStaysZeroWithoutDivisionArtifacts() async {
		let zero = MixParts(input: 0, output: 0, cacheRead: 0, cacheWrite: 0)
		let model = await mixModel([mixScope("all", zero, tokens: 0), mixScope("codex", zero, tokens: 0)], client: "all")
		let mix = model.breakdownPanel.tokenMix
		XCTAssertEqual(mix.map(\.value), Array(repeating: DesktopFormat.tokens(0), count: 4))
		XCTAssertEqual(mix.map(\.share), [0, 0, 0, 0])
	}

	func testCacheHeavyCodexTokenMixNeverGoesNegativeOrOverCounts() async {
		// Everything Codex read was cached: exclusive input is zero, not negative.
		let heavy = MixParts(input: 9_000, output: 100, cacheRead: 9_000, cacheWrite: 0)
		let scopes = [mixScope("all", heavy, tokens: 9_100), mixScope("codex", heavy, tokens: 9_100)]
		assertMix(await mixModel(scopes, client: "all"), [0, 100, 9_000, 0], total: 9_100)
		// A cache read larger than input is clamped to the input it can overlap.
		let odd = MixParts(input: 50, output: 10, cacheRead: 80, cacheWrite: 0)
		let oddModel = await mixModel([mixScope("all", odd, tokens: 60), mixScope("codex", odd, tokens: 60)], client: "all")
		XCTAssertTrue(oddModel.breakdownPanel.tokenMix.allSatisfy { ($0.share ?? -1) >= 0 })
		XCTAssertEqual(oddModel.breakdownPanel.tokenMix.first?.value, DesktopFormat.tokens(0))
		// Anomalous read + write above input: input floors at zero on both paths
		// and the slices are shown as published rather than forced onto the total.
		let over = MixParts(input: 10, output: 1, cacheRead: 8, cacheWrite: 4)
		for scopes in [[mixScope("all", over, tokens: 11), mixScope("codex", over, tokens: 11)], [mixScope("all", over, tokens: 11)]] {
			let model = await mixModel(scopes, client: "all")
			XCTAssertEqual(model.breakdownPanel.tokenMix.map(\.value), [0, 1, 8, 4].map { DesktopFormat.tokens($0) })
		}
	}

	func testTokenMixWithoutACodexScopeDerivesTheOverlapFromThePublishedTotal() async {
		let all = allMix(codexMix, claudeMix)
		let model = await mixModel([mixScope("all", all, tokens: allTokens(codexMix, claudeMix))], client: "all")
		assertMix(model, [4_694_122, 1_964_562, 432_089_550, 2_102_338], total: 440_850_572)
	}

	func testTokenMixFollowsTheSelectedPeriodAndClientScope() async {
		// Codex carries overlap only in 7d; in 30d it has no cached input.
		let plain = MixParts(input: 10, output: 0, cacheRead: 0, cacheWrite: 0)
		let all = allMix(codexMix, claudeMix)
		let allTotal = allTokens(codexMix, claudeMix)
		func override(_ base: [String: Any], _ period: String, _ from: [String: Any]) -> [String: Any] {
			var scope = base
			var periods = scope["periods"] as! [String: Any]
			let source = ((from["periods"] as! [String: Any])["items"] as! [[String: Any]]).first { ($0["period"] as! String) == period }!
			periods["items"] = (periods["items"] as! [[String: Any]]).map { ($0["period"] as! String) == period ? source : $0 }
			scope["periods"] = periods
			return scope
		}
		let codexScope = override(mixScope("codex", plain, tokens: 10), "7d", mixScope("codex", codexMix, tokens: codexMix.tokens(codex: true)))
		let allScope = override(mixScope("all", plain, tokens: 10), "7d", mixScope("all", all, tokens: allTotal))
		let model = await readyModel(envelope: WireFixture.envelope(scopes: [allScope, codexScope]))
		model.selectedClient = "all"
		model.selectedPeriod = "7d"
		let sevenDay = model.breakdownPanel.tokenMix.map(\.value)
		XCTAssertEqual(sevenDay.first, DesktopFormat.tokens(4_694_122))
		model.selectedPeriod = "30d"
		XCTAssertEqual(model.breakdownPanel.tokenMix.first?.value, DesktopFormat.tokens(10))
		model.selectedPeriod = "7d"
		XCTAssertEqual(model.breakdownPanel.tokenMix.map(\.value), sevenDay)
	}


	/// The headline counts and the health fold, as a count of one reads them.
	func testACountOfOneReadsInTheSingular() async throws {
		let previous = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previous { setenv("AGENTDECK_TEST_LOCALE", previous, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let health: [String: Any] = ["available": true, "status": "warning", "healthy": false, "problems": 1, "warnings": 1, "errors": 0,
			"checks": [["name": "launchservices", "status": "warning"], ["name": "database", "status": "ok"]]]
		// The fixture's periods carry three calls; this case is about one.
		var scope = WireFixture.scope(client: "all")
		var periods = try XCTUnwrap(scope["periods"] as? [String: Any])
		var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
		var totals = try XCTUnwrap(items[0]["totals"] as? [String: Any])
		totals["events"] = 1
		items[0]["totals"] = totals
		periods["items"] = items
		scope["periods"] = periods
		let scopes = [scope, WireFixture.scope(client: "codex"), WireFixture.scope(client: "claude")]
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(scopes: scopes, health: health))))
		await model.coordinator.refresh()
		XCTAssertEqual(Array(model.hero.counts.prefix(2)), ["1 call", "1 session"])
		model.showsHealthDetail = true
		let host = HostedWindow(rootView: AnyView(HealthCheckListView(model: model).frame(width: 396)),
			size: NSSize(width: 420, height: 160), title: "HealthOne")
		defer { host.close() }
		try await host.settle()
		XCTAssertNotNil(host.node(role: "AXDisclosureTriangle", label: "1 check passed"),
			"\(host.nodes.map { "\($0.role) \($0.label)" })")
	}
}

private enum MenuBarPublicationError: Error {
	case failed
}

@MainActor
private final class HistoryServingHost: DesktopSnapshotRefreshing, DesktopSnapshotBootstrapping {
	let initialProgress: DesktopScanProgress
	let publications: AsyncThrowingStream<DesktopServingSnapshotV2, Error>
	let restored: DesktopServingSnapshotV2?

	init(initialProgress: DesktopScanProgress, publications: AsyncThrowingStream<DesktopServingSnapshotV2, Error>,
		restored: DesktopServingSnapshotV2? = nil
	) {
		self.initialProgress = initialProgress
		self.publications = publications
		self.restored = restored
	}

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 { throw MenuBarPublicationError.failed }
	func readServingSnapshot() async throws -> DesktopServingSnapshotV2 {
		guard let restored else { throw MenuBarPublicationError.failed }
		return restored
	}

	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? {
		progress(initialProgress)
		var latest: DesktopServingSnapshotV2?
		for try await value in publications {
			latest = value
			publication(value)
		}
		return latest
	}
}

@MainActor
private final class DateWindowClock {
	var value: Date
	init(_ value: Date) { self.value = value }
}

@MainActor
private final class DateWindowServingHost: DesktopSnapshotRefreshing, DesktopSnapshotBootstrapping {
	let publication: DesktopServingSnapshotV2
	init(_ publication: DesktopServingSnapshotV2) { self.publication = publication }
	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 { publication.payload }
	func readServingSnapshot() async throws -> DesktopServingSnapshotV2 { publication }
	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? {
		self.publication
	}
}
