import AppKit
import SwiftUI
import XCTest
@testable import AgentDeck
import AgentDeckShared

@MainActor
final class ProviderSwitchPopoverTests: XCTestCase {
	private let codexTarget = ProviderSwitchTarget(client: "codex", provider: "relay-codex", credential: "staff", viaWrapper: true)
	private let claudeTarget = ProviderSwitchTarget(client: "claude", provider: "relay-claude", credential: "team", viaWrapper: true)

	private func snapshot(readback: ProviderSwitchTarget? = nil) -> DesktopWireEnvelopeV1 {
		let candidates = [
			ProviderPickerFixture.candidate("trusted-claude", [
				ProviderPickerFixture.option("trusted-claude", client: "claude", credential: "protected-alt", via: true),
			]),
		] + [codexTarget, claudeTarget].map { target in
			ProviderPickerFixture.candidate(target.provider, [
				ProviderPickerFixture.option(target.provider, client: target.client, credential: target.credential, via: target.viaWrapper),
			])
		}
		let routes = ["codex", "claude"].map { client in
			if let readback, readback.client == client {
				return ProviderPickerFixture.route(readback.provider, client: client, via: readback.viaWrapper)
			}
			return ProviderPickerFixture.route("trusted-\(client)", client: client)
		}
		return WireFixture.envelope(candidates: candidates, routes: routes,
			generatedAt: readback == nil ? "2026-08-13T10:00:00Z" : "2026-08-13T10:01:00Z")
	}

	func testPendingReopenAndAcceptedReadbackKeepExactClaudeTarget() async throws {
		let host = StubDesktopHost(behavior: .envelope(snapshot()))
		let transport = SuspendingSwitchTransport()
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()
		model.selectedClient = "codex"
		model.selectedPanel = .breakdown
		model.selectedPeriod = "7d"
		model.showsHealthDetail = true
		let popover = try Fixture(model: model)
		defer {
			popover.close()
			host.resume()
			Task { await transport.release(.failed(code: "test_cleanup")) }
		}

		try popover.show()
		try await popover.press(id: "provider-picker.entry")
		XCTAssertEqual(model.providerPickerClient, .codex)
		try await popover.press(label: "Claude")
		try await wait { popover.has(id: "provider-picker.current", containing: "trusted-claude") }
		XCTAssertFalse(popover.labels.contains { $0.contains("protected-alt") })
		XCTAssertEqual(model.providerPicker?.groups.map(\.provider), [claudeTarget.provider])
		try await select(claudeTarget, in: popover)
		let beforeConfirm = await transport.recordedTargets()
		XCTAssertTrue(beforeConfirm.isEmpty)
		try await popover.press(label: t(DesktopCopy.pickerConfirm))
		try await wait { await transport.recordedTargets() == [self.claudeTarget] }
		XCTAssertEqual(model.providerPicker?.operation, .inFlight(claudeTarget))
		XCTAssertFalse(model.canToggleProviderPicker)

		popover.controller.closePopover()
		XCTAssertFalse(popover.controller.popoverIsShown)
		try popover.show()
		try await wait { popover.has(id: "provider-picker.operation") }
		XCTAssertEqual(model.providerPickerClient, .claude)
		XCTAssertTrue(popover.has(id: "provider-picker.current", containing: "trusted-claude"))
		XCTAssertTrue(popover.labels.contains(t(DesktopCopy.pickerSwitchingTo, "Claude", claudeTarget.provider)))

		host.behavior = .suspendedEnvelope(snapshot(readback: claudeTarget))
		await transport.release()
		try await wait { host.refreshCount == 2 && model.isRefreshing }
		try await wait { popover.labels.contains(t(DesktopCopy.switchSucceeded, "Claude", self.claudeTarget.provider)) }
		XCTAssertTrue(popover.has(id: "provider-picker.current", containing: "trusted-claude"))
		host.resume()
		try await wait { popover.has(id: "provider-picker.current", containing: self.claudeTarget.provider) }
		// The readback reaches the picker one step before the switch controller
		// settles, so the idle state is awaited, not read at the same instant.
		try await wait { model.providerPicker?.operation == .idle }
		XCTAssertNil(model.providerPicker?.confirmingTarget)
		try await popover.press(label: t(DesktopCopy.panelUsage))
		try await wait { popover.has(id: "provider-picker.summary", containing: self.claudeTarget.provider) }
		XCTAssertEqual(model.selectedClient, "codex")
		XCTAssertEqual(model.selectedPanel, .breakdown)
		XCTAssertEqual(model.selectedPeriod, "7d")
		XCTAssertTrue(model.showsHealthDetail)
		let written = await transport.recordedTargets()
		XCTAssertEqual(written, [claudeTarget])
		XCTAssertEqual(host.refreshCount, 2)
	}

	func testTypedFailureRetryAndFailedReadbackKeepTrustedRoute() async throws {
		let host = StubDesktopHost(behavior: .envelope(snapshot()))
		let transport = SuspendingSwitchTransport()
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()
		let popover = try Fixture(model: model)
		defer {
			popover.close()
			host.resume()
			Task { await transport.release(.failed(code: "test_cleanup")) }
		}

		try popover.show()
		try await popover.press(id: "provider-picker.entry")
		try await select(codexTarget, in: popover)
		try await popover.press(label: t(DesktopCopy.pickerConfirm))
		try await wait { await transport.recordedTargets() == [self.codexTarget] }
		await transport.release(.failed(code: "state_busy"))
		try await wait { popover.labels.contains(t(DesktopCopy.switchFailed, "state_busy")) }
		XCTAssertTrue(popover.labels.contains(t(DesktopCopy.switchFailedDetail)))
		XCTAssertTrue(popover.has(id: "provider-picker.current", containing: "trusted-codex"))
		XCTAssertFalse(model.canToggleProviderPicker)
		XCTAssertEqual(host.refreshCount, 1)

		try await popover.press(label: t(DesktopCopy.retry))
		try await wait { await transport.recordedTargets() == [self.codexTarget, self.codexTarget] }
		host.behavior = .suspendedFailure(HelperExecutionError.timedOut)
		await transport.release()
		try await wait { host.refreshCount == 2 && model.isRefreshing }
		XCTAssertEqual(model.providerPicker?.operation, .succeeded(codexTarget))
		host.resume()
		try await wait { popover.labels.contains(t(DesktopCopy.refreshFailedShowingPrevious)) }
		XCTAssertTrue(popover.has(id: "provider-picker.current", containing: "trusted-codex"))
		XCTAssertTrue(popover.has(id: "provider-picker.current", containing: t(DesktopCopy.pickerLastRead)))
		XCTAssertEqual(model.providerPicker?.currentRoute?.provider, "trusted-codex")
		XCTAssertEqual(model.providerPicker?.operation, .idle)
	}

	func testIndeterminateResultSurvivesMatchingReadbackAndReopen() async throws {
		let host = StubDesktopHost(behavior: .envelope(snapshot()))
		let transport = StubSwitchTransport(outcome: .indeterminate)
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()
		let popover = try Fixture(model: model)
		defer { popover.close(); host.resume() }

		try popover.show()
		try await popover.press(id: "provider-picker.entry")
		try await select(codexTarget, in: popover)
		host.behavior = .suspendedEnvelope(snapshot(readback: codexTarget))
		try await popover.press(label: t(DesktopCopy.pickerConfirm))
		try await wait { popover.labels.contains(t(DesktopCopy.switchIndeterminate)) && host.refreshCount == 2 }
		XCTAssertTrue(popover.has(id: "provider-picker.current", containing: "trusted-codex"))
		host.resume()
		try await wait { popover.has(id: "provider-picker.current", containing: self.codexTarget.provider) }
		popover.controller.closePopover()
		try popover.show()
		try await wait { popover.labels.contains(t(DesktopCopy.switchIndeterminate)) }
		XCTAssertTrue(popover.has(id: "provider-picker.current", containing: t(DesktopCopy.pickerLastRead)))
		XCTAssertTrue(popover.labels.contains { $0.contains(t(DesktopCopy.pickerRequested)) && $0.contains(codexTarget.provider) })
		XCTAssertTrue(popover.labels.contains { $0.contains("staff") && $0.contains(t(DesktopCopy.switchWrapper)) })
		XCTAssertFalse(popover.labels.contains(t(DesktopCopy.switchSucceeded, "Codex", codexTarget.provider)))
		XCTAssertEqual(model.providerPicker?.operation, .indeterminate(codexTarget))
		try await popover.press(label: t(DesktopCopy.pickerClose))
		try await wait { model.providerPicker?.operation == .idle }
		XCTAssertTrue(model.canToggleProviderPicker)
	}

	func testFixedWidthOnOpenAndReopenPreservesPreferencesWithAndWithoutLegacy280() async throws {
		let key = "AGENTDECK_TEST_WIDTH"
		let previous = ProcessInfo.processInfo.environment[key]
		defer {
			if let previous { setenv(key, previous, 1) } else { unsetenv(key) }
		}
		for legacy in [false, true] {
			if legacy { setenv(key, "280", 1) } else { unsetenv(key) }
			let suite = "AgentDeck.FixedWidth.\(UUID().uuidString)"
			let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
			defer { defaults.removePersistentDomain(forName: suite) }
			let values: [String: Any] = [
				"desktop.menuBarValue": "tokens", "desktop.menuBarScope": "followPanel",
				"desktop.periodicRefresh": false, "quota.probeEnabled": true,
				"quota.probeIntervalMinutes": 15, "quota.alertsEnabled": true,
			]
			defaults.setPersistentDomain(values, forName: suite)
			let preferences = DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(snapshot())), preferences: preferences)
			await model.coordinator.refresh()
			let popover = try Fixture(model: model)
			defer { popover.close() }
			for _ in 0 ..< 2 {
				try popover.show()
				let window = try XCTUnwrap(popover.hosting.window)
				let hosting = try XCTUnwrap(popover.hosting.nextResponder as? NSHostingController<MenuBarSurfaceView>)
				func checkWidth() {
					popover.hosting.layoutSubtreeIfNeeded()
					XCTAssertTrue(popover.hosting.window === window)
					XCTAssertEqual(popover.hosting.bounds.width, 420, accuracy: 0.5)
					XCTAssertEqual(hosting.sizeThatFits(in: CGSize(width: 600, height: popover.hosting.bounds.height)).width, 420, accuracy: 0.5)
					XCTAssertEqual(defaults.persistentDomain(forName: suite) as NSDictionary?, values as NSDictionary)
				}
				try await wait { popover.has(id: "provider-picker.entry") }
				checkWidth()
				model.showsHealthDetail = true
				try await wait { popover.labels.contains(t(DesktopCopy.healthBack)) }
				checkWidth()
				try await popover.press(label: t(DesktopCopy.healthBack))
				try await wait { !model.showsHealthDetail }
				try await popover.press(id: "provider-picker.entry")
				try await wait { popover.has(id: "provider-picker.current") }
				checkWidth()
				model.hideProviderPicker()
				try await wait { popover.has(id: "provider-picker.entry") }
				checkWidth()
				popover.controller.closePopover()
			}
		}
	}

	func testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances() async throws {
		let width = 420
		for language in ["en", "zh-Hans"] {
			for appearance in ["light", "dark"] {
				try await withLayoutEnvironment(language: language, appearance: appearance) {
					let host = StubDesktopHost(behavior: .envelope(snapshot()))
					let model = await makeModel(host: host)
					await model.coordinator.refresh()
					let popover = try Fixture(model: model)
					defer { popover.close() }
					try popover.show()
					try await wait { popover.has(id: "provider-picker.entry") }
					XCTAssertEqual(popover.hosting.bounds.width, CGFloat(width), accuracy: 1)
					XCTAssertTrue(popover.has(id: "provider-picker.summary", containing: "trusted-codex"))
					try popover.attach("Provider toolbar — \(width)pt \(language) \(appearance)")
					try await popover.press(id: "provider-picker.entry")
					try await select(codexTarget, in: popover)
					XCTAssertTrue(popover.has(id: "provider-picker.current", containing: "trusted-codex"))
					XCTAssertTrue(popover.labels.contains { $0.contains("staff") && $0.contains(t(DesktopCopy.switchWrapper)) })
					XCTAssertFalse(popover.has(id: "provider-picker.summary"))
					try popover.attach("Provider confirmation — \(width)pt \(language) \(appearance)")
					print("Provider layout: width=\(popover.hosting.bounds.width), lang=\(language), appearance=\(appearance)")
				}
			}
		}
	}

	func testSchemaSignalDisablesConfirmationForAnAlreadySelectedTarget() async throws {
		let host = StubDesktopHost(behavior: .envelope(snapshot()))
		let transport = StubSwitchTransport()
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()
		let popover = try Fixture(model: model)
		defer { popover.close() }

		try popover.show()
		try await popover.press(id: "provider-picker.entry")
		try await select(codexTarget, in: popover)
		host.behavior = .envelope(WireFixture.schemaSignal())
		await model.coordinator.refresh()
		try await wait { popover.labels.contains(t(DesktopCopy.schemaSignalSwitchUnavailable)) }
		XCTAssertEqual(model.providerPicker?.confirmingTarget, codexTarget)
		XCTAssertFalse(model.providerPicker?.allowsChoosing ?? true)
		model.confirmSwitch()
		let writes = await transport.recordedTargets()
		XCTAssertTrue(writes.isEmpty)
	}

	func testKeyboardInActiveProductionPopover() async throws {
		let host = StubDesktopHost(behavior: .envelope(snapshot()))
		let transport = StubSwitchTransport()
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()
		let popover = try Fixture(model: model, keylessAnchor: true)
		let policy = NSApp.activationPolicy()
		defer { popover.close(); NSApp.setActivationPolicy(policy) }
		NSApp.setActivationPolicy(.regular)
		NSApp.activate(ignoringOtherApps: true)
		let appActive = await eventually { NSApp.isActive }
		try XCTSkipUnless(appActive, "The isolated test App never became active before opening the production popover")
		try popover.show()
		let window = try XCTUnwrap(popover.hosting.window)
		window.makeKeyAndOrderFront(nil)
		let active = await eventually {
			NSApp.isActive && window.isKeyWindow && NSApp.keyWindow === window
		}
		let status = "appActive=\(NSApp.isActive), isKey=\(window.isKeyWindow), popupWindow=\(window.windowNumber), appKey=\(NSApp.keyWindow?.windowNumber ?? -1), shown=\(popover.controller.popoverIsShown)"
		print("Provider picker key prerequisite: \(status)")
		try XCTSkipUnless(active, "Production popover could not hold a key window in the isolated test host (\(status))")

		try await popover.press(id: "provider-picker.entry")
		try await wait { popover.has(id: "provider-picker.search") }
		let searchFocused = await eventually { window.firstResponder is NSTextView }
		print("Provider picker search focus: appActive=\(NSApp.isActive), isKey=\(window.isKeyWindow), keyMatches=\(NSApp.keyWindow === window), responder=\(window.firstResponder?.className ?? "none")")
		XCTAssertTrue(NSApp.isActive && window.isKeyWindow && NSApp.keyWindow === window)
		XCTAssertTrue(searchFocused, "Opening the picker must focus its search editor in the key popover")
		try popover.attach("Provider picker after opening")
		let searchEditor = try XCTUnwrap(window.firstResponder as? NSTextView)
		// What is typed reaches the search field: a responder alone does not show it.
		for (key, code) in [("r", 15), ("e", 14), ("l", 37), ("a", 0), ("y", 16)] as [(String, UInt16)] {
			try popover.post(key, code: code)
		}
		try await wait { popover.has(id: "provider-picker.search", containing: "relay") }
		XCTAssertTrue(window.firstResponder === searchEditor)
		let row = "\(codexTarget.provider) · \(codexTarget.credential ?? "") · \(t(DesktopCopy.switchWrapper))"
		XCTAssertTrue(popover.labels.contains(row), "The typed query keeps the matching row")
		try popover.post(String(NSEvent.SpecialKey.downArrow.unicodeScalar), code: 125, modifiers: [.function, .numericPad])
		try await wait { window.firstResponder !== searchEditor }
		XCTAssertNil(model.pendingConfirmation)
		try popover.attach("Provider picker first actionable row focused")
		try popover.post("\r", code: 36)
		try await wait { model.pendingConfirmation == self.codexTarget }
		try popover.post("\u{1b}", code: 53)
		try await wait { model.pendingConfirmation == nil && window.firstResponder is NSTextView }
		try popover.post("\u{1b}", code: 53)
		try await wait { model.providerPicker == nil && popover.controller.popoverIsShown }
		try popover.post("\r", code: 36)
		try await wait { model.providerPicker != nil && window.firstResponder is NSTextView }

		let composing = try XCTUnwrap(window.firstResponder as? NSTextView)
		composing.setMarkedText("staff", selectedRange: NSRange(location: 5, length: 0),
			replacementRange: NSRange(location: NSNotFound, length: 0))
		XCTAssertTrue(composing.hasMarkedText())
		try popover.post("\r", code: 36)
		try await wait { !composing.hasMarkedText() }
		XCTAssertNil(model.pendingConfirmation)
		let writes = await transport.recordedTargets()
		XCTAssertTrue(writes.isEmpty)
	}

	private func withLayoutEnvironment(language: String, appearance: String,
		_ body: () async throws -> Void) async rethrows {
		let values = ["AGENTDECK_TEST_LOCALE": language, "AGENTDECK_TEST_APPEARANCE": appearance]
		let previous = ProcessInfo.processInfo.environment
		for (key, value) in values { setenv(key, value, 1) }
		defer {
			for key in values.keys {
				if let value = previous[key] { setenv(key, value, 1) }
				else { unsetenv(key) }
			}
		}
		try await body()
	}

	private func select(_ target: ProviderSwitchTarget, in popover: Fixture) async throws {
		try await popover.press(label: "\(target.provider) · \(target.credential ?? "") · \(t(DesktopCopy.switchWrapper))")
		try await wait { popover.labels.contains(t(DesktopCopy.pickerConfirm)) }
		XCTAssertEqual(popover.model.pendingConfirmation, target)
	}

	private func wait(file: StaticString = #filePath, line: UInt = #line, _ condition: () async -> Bool) async throws {
		let ready = await eventually(condition)
		_ = try XCTUnwrap(ready ? true : nil, "Expected popover state was not reached", file: file, line: line)
	}

	private func eventually(_ condition: () async -> Bool) async -> Bool {
		let deadline = ContinuousClock.now + .seconds(3)
		while ContinuousClock.now < deadline {
			if await condition() { return true }
			try? await Task.sleep(for: .milliseconds(15))
		}
		return false
	}

	@MainActor
	private final class Fixture {
		let model: MenuBarViewModel
		let controller: MenuBarItemController
		let hosting: NSView
		private let anchorItem: NSStatusItem
		private let anchor: NSWindow

		init(model: MenuBarViewModel, keylessAnchor: Bool = false) throws {
			self.model = model
			let controller = MenuBarItemController(model: model, openSettings: {})
			self.controller = controller
			hosting = try XCTUnwrap(controller.presentationPreparationWindow?.contentView?.subviews.first)
			anchorItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
			let button = try XCTUnwrap(anchorItem.button)
			button.title = "Provider picker XCTest"
			button.target = controller
			button.action = NSSelectorFromString("handleClick:")
			anchor = NSWindow(contentRect: NSRect(x: 120, y: 180, width: 180, height: 50),
				styleMask: keylessAnchor ? [.borderless] : [.titled], backing: .buffered, defer: false)
			anchor.isReleasedWhenClosed = false
			anchor.contentView = button
			if keylessAnchor { anchor.orderFrontRegardless() }
			else { anchor.makeKeyAndOrderFront(nil) }
		}

		func show() throws {
			let button = try XCTUnwrap(anchorItem.button)
			XCTAssertTrue(button.window?.isVisible == true)
			XCTAssertGreaterThan(button.bounds.width, 0)
			button.performClick(nil)
			XCTAssertTrue(controller.popoverIsShown)
			XCTAssertTrue(hosting.window?.isVisible == true)
		}

		func close() {
			controller.closePopover()
			anchor.close()
			NSStatusBar.system.removeStatusItem(anchorItem)
			NSStatusBar.system.removeStatusItem(controller.statusItem)
		}

		private struct Element {
			let object: NSObject
			let id: String
			let label: String
			let text: String
		}

		private var elements: [Element] {
			hosting.layoutSubtreeIfNeeded()
			let app = NSApplication.shared
			let getter = Selector(("accessibilityEnhancedUserInterfaceAttribute"))
			let setter = Selector(("accessibilitySetEnhancedUserInterfaceAttribute:"))
			let previous = app.perform(getter)?.takeUnretainedValue() as? NSNumber ?? NSNumber(value: false)
			app.perform(setter, with: NSNumber(value: true))
			defer { app.perform(setter, with: previous) }
			return descendants(hosting)
		}

		private func descendants(_ node: Any, depth: Int = 0) -> [Element] {
			guard depth < 40, let object = node as? NSObject else { return [] }
			func get(_ selector: Selector) -> Any? {
				object.responds(to: selector) ? object.perform(selector)?.takeUnretainedValue() : nil
			}
			func string(_ key: Selector) -> String {
				let value = get(key)
				return value as? String ?? (value as? NSAttributedString)?.string ?? ""
			}
			let label = string(#selector(NSAccessibilityProtocol.accessibilityLabel))
			let value = [#selector(NSAccessibilityProtocol.accessibilityValue), #selector(NSAccessibilityProtocol.accessibilityValueDescription)]
				.map(string).first { !$0.isEmpty } ?? ""
			let id = string(#selector(NSAccessibilityProtocol.accessibilityIdentifier))
			let text = [label, value].filter { !$0.isEmpty }.joined(separator: " ")
			let children = get(#selector(NSAccessibilityProtocol.accessibilityChildren)) as? [Any] ?? []
			return [Element(object: object, id: id, label: label, text: text)] + children.flatMap { descendants($0, depth: depth + 1) }
		}

		var labels: [String] { elements.map(\.text).filter { !$0.isEmpty } }

		func has(id: String, containing text: String = "") -> Bool {
			elements.contains { $0.id == id && (text.isEmpty || $0.text.contains(text)) }
		}

		func press(id: String? = nil, label: String? = nil) async throws {
			let deadline = ContinuousClock.now + .seconds(2)
			let selector = #selector(NSAccessibilityProtocol.accessibilityPerformPress)
			repeat {
				if let row = elements.first(where: { row in
					(id == nil || row.id == id) && (label == nil || row.label == label)
						&& row.object.responds(to: selector)
				}), let method = row.object.method(for: selector) {
					typealias Press = @convention(c) (NSObject, Selector) -> ObjCBool
					XCTAssertTrue(unsafeBitCast(method, to: Press.self)(row.object, selector).boolValue)
					return
				}
				try await Task.sleep(for: .milliseconds(15))
			} while ContinuousClock.now < deadline
			_ = try XCTUnwrap(nil as NSObject?, "Missing control \(id ?? label ?? "") in \(labels)")
		}

		func post(_ key: String, code: UInt16, modifiers: NSEvent.ModifierFlags = []) throws {
			let window = try XCTUnwrap(hosting.window)
			try XCTSkipUnless(window.isKeyWindow && NSApp.keyWindow === window && NSApp.isActive,
				"The test App lost its active key popover before sending key \(code)")
			let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: modifiers,
				timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber, context: nil,
				characters: key, charactersIgnoringModifiers: key, isARepeat: false, keyCode: code))
			NSApp.postEvent(event, atStart: false)
		}

		func attach(_ name: String) throws {
			let bitmap = try XCTUnwrap(hosting.bitmapImageRepForCachingDisplay(in: hosting.bounds))
			hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
			let data = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
			XCTAssertGreaterThan(data.count, 5_000)
			let attachment = XCTAttachment(data: data, uniformTypeIdentifier: "public.png")
			attachment.name = name
			attachment.lifetime = .keepAlways
			XCTContext.runActivity(named: name) { $0.add(attachment) }
		}
	}
}
