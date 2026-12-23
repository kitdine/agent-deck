import AppKit
import SwiftUI
import XCTest
@testable import AgentDeck
@testable import AgentDeckShared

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
		try await wait { popover.has(id: "health.entry") && model.providerPicker == nil }
		XCTAssertTrue(popover.labels.contains(t(DesktopCopy.healthBack)))
		popover.assertNoSummary()
		try await popover.press(id: "provider-picker.entry")
		try await popover.press(label: "Claude")
		try await wait { popover.has(id: "provider-picker.current", containing: self.claudeTarget.provider) }
		try await popover.press(label: t(DesktopCopy.panelUsage))
		try await wait { model.providerPicker == nil }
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
		try await popover.press(label: t(DesktopCopy.panelUsage))
		try await wait { popover.has(id: "health.entry") }
		popover.assertNoSummary()
		XCTAssertTrue(popover.has(id: "provider-picker.entry"))
		XCTAssertFalse(popover.labels.contains { $0.contains("trusted-codex") })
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
			let popover = try Fixture(model: model, measuresContentSize: true)
			defer { popover.close() }
			for opening in ["first open", "reopen"] {
				try popover.show()
				let window = try XCTUnwrap(popover.hosting.window)
				let name = "A9 \(legacy ? "legacy 280" : "no override") \(opening)"
				try await wait { popover.has(id: "provider-picker.entry") }
				let main = try popover.pageScroll()
				try popover.recordCell("\(name) main", in: window, page: main)
				model.showsHealthDetail = true
				try await popover.waitForText(t(DesktopCopy.healthBack))
				try popover.recordCell("\(name) Health", in: window, page: popover.pageScroll())
				try await popover.press(label: t(DesktopCopy.healthBack))
				try await wait { !model.showsHealthDetail }
				let restoredMain = try popover.pageScroll()
				try await popover.press(id: "provider-picker.entry")
				try await wait { popover.has(id: "provider-picker.current") }
				try popover.recordCell("\(name) Provider", in: window, page: popover.pageScroll(excluding: restoredMain))
				model.hideProviderPicker()
				try await wait { popover.has(id: "provider-picker.entry") }
				try popover.recordCell("\(name) returned", in: window, page: popover.pageScroll())
				XCTAssertEqual(defaults.persistentDomain(forName: suite) as NSDictionary?, values as NSDictionary)
				popover.controller.closePopover()
			}
		}
	}

	func testProductionLayoutAndRouteLabelsAt420AcrossLanguagesAndAppearances() async throws {
		for language in ["en", "zh-Hans"] {
			for appearance in ["light", "dark"] {
				try await withLayoutEnvironment(language: language, appearance: appearance) {
					let host = StubDesktopHost(behavior: .envelope(snapshot()))
					let model = await makeModel(host: host)
					await model.coordinator.refresh()
					let popover = try Fixture(model: model, measuresContentSize: true)
					defer { popover.close() }
					try popover.show()
					try await wait { popover.has(id: "provider-picker.entry") }
					let main = try popover.pageScroll()
					popover.assertNoSummary()
					XCTAssertFalse(popover.labels.contains { $0.contains("trusted-codex") })
					XCTAssertNil(model.healthAttention)
					try popover.assertHealthEntry(attention: false)
					let window = try XCTUnwrap(popover.hosting.window)
					try popover.recordCell("A9 \(language) \(appearance) normal main", in: window, page: main)
					try await popover.press(id: "health.entry")
					try await wait { popover.labels.contains(t(DesktopCopy.healthBack)) }
					XCTAssertTrue(popover.hosting.window === window)
					try popover.assertHealthEntry(attention: false)
					try popover.recordCell("A9 \(language) \(appearance) normal Health", in: window, page: popover.pageScroll())
					try await popover.press(label: t(DesktopCopy.healthBack))
					try await wait { !model.showsHealthDetail }
					let restoredMain = try popover.pageScroll()
					try await popover.press(id: "provider-picker.entry")
					try await select(codexTarget, in: popover)
					XCTAssertTrue(popover.has(id: "provider-picker.current", containing: "trusted-codex"))
					XCTAssertTrue(popover.labels.contains { $0.contains("staff") && $0.contains(t(DesktopCopy.switchWrapper)) })
					popover.assertNoSummary()
					XCTAssertFalse(popover.has(id: "health.entry"))
					try popover.recordCell("A9 \(language) \(appearance) normal confirmation", in: window,
						page: popover.pageScroll(excluding: restoredMain))
				}
			}
		}
	}

	func testLongProviderAndCredentialRemainReadableWithoutFooterSummary() async throws {
		let provider = String(repeating: "alpha-target-", count: 7) + "provider-detail"
		let credential = String(repeating: "TeamCredential", count: 7) + "Suffix"
		let target = ProviderSwitchTarget(client: "codex", provider: provider, credential: credential, viaWrapper: true)
		let candidate = ProviderPickerFixture.candidate(provider, [
			ProviderPickerFixture.option(provider, credential: credential, via: true),
		])
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(candidates: [candidate])))
		let model = await makeModel(host: host, transport: StubSwitchTransport(outcome: .failed(code: "state_busy")))
		await model.coordinator.refresh()
		let popover = try Fixture(model: model)
		defer { popover.close() }
		try popover.show()
		try await popover.press(id: "provider-picker.entry")
		try await select(target, in: popover)
		XCTAssertTrue(popover.labels.contains { $0.contains(provider) && $0.contains(t(DesktopCopy.pickerSwitchTo)) })
		XCTAssertTrue(popover.labels.contains { $0.contains(credential) && $0.contains("Codex") })
		try popover.assertWrappedTarget(target, heading: t(DesktopCopy.pickerSwitchTo), action: t(DesktopCopy.pickerConfirm))
		try await popover.press(label: t(DesktopCopy.pickerConfirm))
		try await popover.waitForText(t(DesktopCopy.switchFailed, "state_busy"))
		try popover.assertWrappedTarget(target, heading: t(DesktopCopy.pickerRequested), action: t(DesktopCopy.retry))
		try await popover.press(label: t(DesktopCopy.pickerClose))
		try await popover.press(label: t(DesktopCopy.panelUsage))
		try await wait { popover.has(id: "health.entry") }
		popover.assertNoSummary()
		XCTAssertNil(model.pendingConfirmation)
	}

	func testEmptyPreferencesFirstOpenMeasuresMainProviderAndHealth() async throws {
		let suite = "AgentDeck.EmptyPopover.\(UUID().uuidString)"
		let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
		defer { defaults.removePersistentDomain(forName: suite) }
		XCTAssertTrue(defaults.persistentDomain(forName: suite)?.isEmpty ?? true)
		let preferences = DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(snapshot())), preferences: preferences)
		await model.coordinator.refresh()
		let popover = try Fixture(model: model, measuresContentSize: true)
		defer { popover.close() }
		try popover.show()
		let window = try XCTUnwrap(popover.hosting.window)
		let main = try popover.pageScroll()
		try popover.recordCell("A9 empty preferences first open main", in: window, page: main)
		try await popover.press(id: "provider-picker.entry")
		try await popover.waitForText("trusted-codex")
		try popover.recordCell("A9 empty preferences first open Provider", in: window, page: try popover.pageScroll(excluding: main))
		try await popover.press(label: t(DesktopCopy.panelUsage))
		try await popover.press(id: "health.entry")
		try await popover.waitForText(t(DesktopCopy.healthBack))
		try popover.recordCell("A9 empty preferences first open Health", in: window, page: try popover.pageScroll())
		XCTAssertTrue(defaults.persistentDomain(forName: suite)?.isEmpty ?? true)
	}

	func testFailureQuotaHealthAndLongNamesAcrossLanguagesAndAppearances() async throws {
		let languages = ["en", "zh-Hans"]
		let appearances = ["light", "dark"]
		let cells = ["long confirmation", "long failure", "first failure", "retained failure", "missing quota", "Health alert", "Health details"]
		var recorded: [String] = []
		for language in languages {
			for appearance in appearances {
				try await withLayoutEnvironment(language: language, appearance: appearance) {
					@MainActor func capture(_ cell: String, _ popover: Fixture, _ window: NSWindow, page: NSScrollView) throws {
						let name = "\(language) \(appearance) \(cell)"
						try popover.recordCell("A9 \(name)", in: window, page: page)
						recorded.append(name)
					}

					let provider = String(repeating: "alpha-target-", count: 7) + "provider-detail"
					let credential = String(repeating: "TeamCredential", count: 7) + "Suffix"
					let target = ProviderSwitchTarget(client: "codex", provider: provider, credential: credential, viaWrapper: true)
					let candidate = ProviderPickerFixture.candidate(provider, [
						ProviderPickerFixture.option(provider, credential: credential, via: true),
					])
					let longHost = StubDesktopHost(behavior: .envelope(WireFixture.envelope(candidates: [candidate])))
					let longModel = await makeModel(host: longHost, transport: StubSwitchTransport(outcome: .failed(code: "state_busy")))
					await longModel.coordinator.refresh()
					do {
						let popup = try Fixture(model: longModel, measuresContentSize: true)
						defer { popup.close() }
						try popup.show()
						let window = try XCTUnwrap(popup.hosting.window)
						let main = try popup.pageScroll()
						try await popup.press(id: "provider-picker.entry")
						try await select(target, in: popup)
						try popup.assertWrappedTarget(target, heading: t(DesktopCopy.pickerSwitchTo), action: t(DesktopCopy.pickerConfirm))
						try capture("long confirmation", popup, window, page: popup.pageScroll(excluding: main))
						try await popup.press(label: t(DesktopCopy.pickerConfirm))
						try await popup.waitForText(t(DesktopCopy.switchFailed, "state_busy"))
						try popup.assertWrappedTarget(target, heading: t(DesktopCopy.pickerRequested), action: t(DesktopCopy.retry))
						try capture("long failure", popup, window, page: popup.pageScroll(excluding: main))
					}

					for retained in [false, true] {
						let host = StubDesktopHost(behavior: .envelope(snapshot()))
						let model = await makeModel(host: host)
						if retained { await model.coordinator.refresh() }
						let lastGood = model.snapshot
						let age = model.freshnessText
						let counts = model.hero.counts
						host.behavior = .failure(HelperExecutionError.timedOut)
						await model.coordinator.refresh()
						XCTAssertEqual(model.snapshot, lastGood)
						let popup = try Fixture(model: model, measuresContentSize: true)
						defer { popup.close() }
						try popup.show()
						let window = try XCTUnwrap(popup.hosting.window)
						try await popup.waitForText(t(retained ? DesktopCopy.refreshFailedShowingPrevious : DesktopCopy.firstRefreshFailed))
						try popup.assertRetryVisible()
						try popup.assertHealthEntry(attention: false)
						if retained {
							try popup.assertWholeAge(try XCTUnwrap(age))
							XCTAssertEqual(model.hero.counts, counts)
							try await popup.waitForText(model.hero.tokens)
						} else {
							XCTAssertNil(model.freshnessText)
							try await popup.waitForText(t(DesktopCopy.firstRefreshEmpty))
						}
						let publishedRoutes = snapshot().data.provider.routes.map(\.provider)
						popup.assertNoSummary(forbiddenNames: publishedRoutes + [try XCTUnwrap(codexTarget.credential), try XCTUnwrap(claudeTarget.credential)])
						try capture(retained ? "retained failure" : "first failure", popup, window, page: popup.pageScroll())
					}

					let missing = try JSONDecoder().decode(DesktopSubscriptionClientV1.self, from:
						Data(#"{"client":"codex","applicable":true,"stale":false,"attribution_confirmed":false,"windows":[],"failure":"never_probed"}"#.utf8))
					let degraded = WireFixture.envelope(health: WireFixture.warningHealth).replacingSubscription(
						DesktopSubscriptionSnapshotV1(available: true, reading: true, clients: [missing]))
					let model = await makeModel(host: StubDesktopHost(behavior: .envelope(degraded)))
					await model.coordinator.refresh()
					model.selectPanel(.quota)
					let popup = try Fixture(model: model, measuresContentSize: true)
					defer { popup.close() }
					try popup.show()
					let window = try XCTUnwrap(popup.hosting.window)
					try await popup.waitForText(t(DesktopCopy.quotaNoWindows))
					try await popup.waitForText(t(DesktopCopy.quotaReasonNeverProbed))
					try popup.assertWholeAge(try XCTUnwrap(model.freshnessText))
					try capture("missing quota", popup, window, page: popup.pageScroll())
					try popup.assertHealthEntry(attention: true)
					try capture("Health alert", popup, window, page: popup.pageScroll())
					try await popup.press(id: "health.entry")
					try await popup.waitForText(t(DesktopCopy.healthBack))
					try popup.assertHealthEntry(attention: true)
					try capture("Health details", popup, window, page: popup.pageScroll())
					try await popup.press(label: t(DesktopCopy.healthBack))
					try await wait { !model.showsHealthDetail && model.presentedPanel == .quota }
				}
			}
		}
		XCTAssertEqual(recorded, ["en light", "en dark", "zh-Hans light", "zh-Hans dark"].flatMap { cell in
			cells.map { "\(cell) \($0)" }
		})
	}

	func testPointerCancelReturnRestoresFiltersAndScrollThenOpensHealthAndRetries() async throws {
		let host = StubDesktopHost(behavior: .envelope(snapshot()))
		let transport = StubSwitchTransport()
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()
		model.selectedClient = "codex"
		model.selectedPeriod = "7d"
		model.selectPanel(.usage)
		let popover = try Fixture(model: model, keylessAnchor: true, measuresContentSize: true)
		defer { popover.close() }
		try popover.show()
		let window = try XCTUnwrap(popover.hosting.window)
		let scroll = try popover.pageScroll()
		let clip = scroll.contentView
		let initial = clip.bounds.origin
		clip.scroll(to: CGPoint(x: initial.x, y: initial.y + 120))
		scroll.reflectScrolledClipView(clip)
		let scrolled = clip.bounds.origin
		XCTAssertGreaterThan(scrolled.y, initial.y + 20, "The fixture must actually scroll")
		try popover.recordCell("A9 pointer before Provider", in: window, page: scroll)
		try await popover.click(id: "provider-picker.entry")
		try await popover.click(label: "\(codexTarget.provider) · staff · \(t(DesktopCopy.switchWrapper))")
		try await popover.waitForText(t(DesktopCopy.pickerConfirm))
		try popover.recordCell("A9 pointer confirmation", in: window, page: popover.pageScroll(excluding: scroll))
		try await popover.click(label: t(DesktopCopy.switchCancel))
		try await wait { model.pendingConfirmation == nil && !popover.has(id: "provider-picker.confirmation") }
		try await popover.click(label: t(DesktopCopy.panelUsage))
		try await wait { model.providerPicker == nil && popover.has(id: "health.entry") }
		XCTAssertEqual(model.presentedPanel, .usage)
		XCTAssertEqual(model.selectedClient, "codex")
		XCTAssertEqual(model.selectedPeriod, "7d")
		let restored = try popover.pageScroll()
		XCTAssertEqual(restored.contentView.bounds.origin.y, scrolled.y, accuracy: 1)
		XCTAssertEqual(restored.contentView.bounds.origin.x, scrolled.x, accuracy: 1)
		print("A9 pointer scroll: \(initial.y) -> \(scrolled.y) -> \(restored.contentView.bounds.origin.y)")
		try popover.recordCell("A9 pointer after Provider", in: window, page: restored)
		try await popover.click(id: "health.entry")
		try await popover.waitForText(t(DesktopCopy.healthBack))
		try popover.recordCell("A9 pointer Health", in: window, page: popover.pageScroll())
		try await popover.click(id: "health.entry")
		try await wait { !model.showsHealthDetail }
		host.behavior = .failure(HelperExecutionError.timedOut)
		await model.coordinator.refresh()
		try await wait { popover.retryReady }
		try popover.assertRetryVisible()
		try popover.recordCell("A9 pointer Retry", in: window, page: popover.pageScroll())
		host.behavior = .envelope(snapshot())
		try popover.clickRefreshButton()
		try await wait { host.refreshCount == 3 && model.refreshActionState == .succeeded }
		let writes = await transport.recordedTargets()
		XCTAssertTrue(writes.isEmpty)
		XCTAssertEqual(host.refreshCount, 3)
	}

	func testOpenBrowseAndReturnDoNotRequestDataOrQuota() async throws {
		let host = StubDesktopHost(behavior: .envelope(snapshot()))
		let process = RefreshEntryProcess()
		let model = await makeModel(host: host, quotaRefresher: try process.runner())
		await model.coordinator.refresh(manualQuota: false)
		let popover = try Fixture(model: model)
		defer { popover.close() }
		try popover.show()
		try await popover.press(id: "health.entry")
		try await popover.waitForText(t(DesktopCopy.healthBack))
		try await popover.press(id: "provider-picker.entry")
		try await popover.press(label: "Claude")
		try await popover.waitForText("trusted-claude")
		try await popover.press(label: t(DesktopCopy.panelUsage))
		try await popover.waitForText(t(DesktopCopy.healthBack))
		try await popover.press(label: t(DesktopCopy.healthBack))
		try await wait { !model.showsHealthDetail && popover.has(id: "provider-picker.entry") }
		popover.controller.closePopover()
		try popover.show()
		try await wait { popover.has(id: "health.entry") }
		try await process.check([.periodic])
		XCTAssertEqual(host.refreshCount, 1)
	}

	func testWarningHealthAndMultipleTargetsSurvivePickerReturn() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(
			health: WireFixture.warningHealth, candidates: [WireFixture.multiTargetCandidate])))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		let popover = try Fixture(model: model)
		defer { popover.close() }
		try popover.show()
		try await wait { popover.has(id: "health.entry") }
		try popover.assertHealthEntry(attention: true)
		popover.assertNoSummary()
		try await popover.press(id: "health.entry")
		try await wait { popover.labels.contains(t(DesktopCopy.healthBack)) }
		try await popover.press(id: "provider-picker.entry")
		try await popover.press(label: "aigocode · \(t(DesktopCopy.switchChooseTarget, Int64(2)))")
		for mode in [DesktopCopy.switchWrapper, DesktopCopy.switchDirect] {
			try await wait { popover.labels.contains("aigocode · work · \(t(mode))") }
		}
		try await popover.press(label: t(DesktopCopy.panelUsage))
		try await wait { popover.labels.contains(t(DesktopCopy.healthBack)) }
		try popover.assertHealthEntry(attention: true)
		popover.assertNoSummary()
		try await popover.press(id: "health.entry")
		try await wait { !model.showsHealthDetail }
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
	final class Fixture {
		let model: MenuBarViewModel
		let controller: MenuBarItemController
		let hosting: NSView
		private let measuredPopover: NSPopover?
		private let anchorItem: NSStatusItem
		private let anchor: NSWindow

		init(model: MenuBarViewModel, keylessAnchor: Bool = false, measuresContentSize: Bool = false) throws {
			self.model = model
			if measuresContentSize {
				let popover = NSPopover()
				measuredPopover = popover
				controller = MenuBarItemController(model: model, openSettings: {}, popover: popover,
					events: MenuBarItemController.PopoverEvents(), itemScreens: { [] })
				hosting = try XCTUnwrap(popover.contentViewController).view
			} else {
				measuredPopover = nil
				controller = MenuBarItemController(model: model, openSettings: {})
				hosting = try XCTUnwrap(controller.presentationPreparationWindow?.contentView?.subviews.first)
			}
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
			let role: String
			let text: String
			let scrollViewport: CGRect?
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

		private func descendants(_ node: Any, depth: Int = 0, scrollViewport: CGRect? = nil) -> [Element] {
			guard depth < 40, let object = node as? NSObject else { return [] }
			func get(_ selector: Selector) -> Any? {
				object.responds(to: selector) ? object.perform(selector)?.takeUnretainedValue() : nil
			}
			func string(_ key: Selector) -> String {
				let value = get(key)
				return value as? String ?? (value as? NSAttributedString)?.string ?? ""
			}
			let label = string(#selector(NSAccessibilityProtocol.accessibilityLabel))
			let role = string(#selector(NSAccessibilityProtocol.accessibilityRole))
			let value = [#selector(NSAccessibilityProtocol.accessibilityValue), #selector(NSAccessibilityProtocol.accessibilityValueDescription)]
				.map(string).first { !$0.isEmpty } ?? ""
			let id = string(#selector(NSAccessibilityProtocol.accessibilityIdentifier))
			let text = [label, value].filter { !$0.isEmpty }.joined(separator: " ")
			let children = get(#selector(NSAccessibilityProtocol.accessibilityChildren)) as? [Any] ?? []
			let viewport: CGRect?
			if role == "AXScrollArea", let view = object as? NSScrollView, let window = view.window {
				let clip = view.contentView
				let frame = window.convertToScreen(clip.convert(clip.bounds, to: nil))
				viewport = scrollViewport?.intersection(frame) ?? frame
			} else if role == "AXScrollArea",
				object.responds(to: NSSelectorFromString("accessibilityFrame")),
				let frame = (object.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue
			{
				viewport = scrollViewport?.intersection(frame) ?? frame
			} else {
				viewport = scrollViewport
			}
			return [Element(object: object, id: id, label: label, role: role, text: text, scrollViewport: scrollViewport)] +
				children.flatMap { descendants($0, depth: depth + 1, scrollViewport: viewport) }
		}

		var labels: [String] { elements.map(\.text).filter { !$0.isEmpty } }

		func has(id: String, containing text: String = "") -> Bool {
			elements.contains { $0.id == id && (text.isEmpty || $0.text.contains(text)) }
		}

		func assertNoSummary(forbiddenNames: [String] = [], file: StaticString = #filePath, line: UInt = #line) {
			let nodes = elements
			let obsolete = ["Unavailable · app is older", "不可用 · 应用版本过旧", "Providers:", "Providers ·", "服务商：", "服务商:"]
			let summary = nodes.filter { node in
				node.id == "provider-picker.summary" ||
					(obsolete + forbiddenNames).contains { node.text.localizedCaseInsensitiveContains($0) }
			}
			XCTAssertTrue(summary.isEmpty, "Unexpected Provider summary: \(summary.map(\.text))", file: file, line: line)
			// The picker covers the data surface, including its footer.
			guard model.providerPicker == nil else { return }
			guard let window = hosting.window else {
				return XCTFail("Expected the popover footer in a live window", file: file, line: line)
			}
			let panel = window.convertToScreen(hosting.convert(hosting.bounds, to: nil))
			let footer = CGRect(x: panel.minX, y: panel.minY, width: panel.width, height: MenuBarGeometry.footerHeight)
			let controls = Set(["AXButton", "AXCheckBox", "AXRadioButton", "AXSwitch", "AXLink", "AXMenuButton",
				"AXPopUpButton", "AXTextField", "AXSlider", "AXDisclosureTriangle"])
			let entries = nodes.filter { node in
				guard node.id == "health.entry" || !node.text.isEmpty || controls.contains(node.role),
					node.object.responds(to: NSSelectorFromString("accessibilityFrame")),
					let frame = try? screenFrame(node.object), !frame.isEmpty
				else { return false }
				let visible = node.scrollViewport?.intersection(frame) ?? frame
				return !visible.isEmpty && footer.contains(CGPoint(x: visible.midX, y: visible.midY))
			}
			XCTAssertEqual(entries.map(\.id), ["health.entry"],
				"Footer entries: \(entries.map(\.text))", file: file, line: line)
		}

		func assertHealthEntry(attention: Bool) throws {
			let entry = try XCTUnwrap(elements.first { $0.id == "health.entry" })
			let title = t(DesktopCopy.healthTitle)
			XCTAssertEqual(entry.label, attention ? "\(title) · \(t(DesktopCopy.healthAttention))" : title)
			let frame = try screenFrame(entry.object)
			let window = try XCTUnwrap(hosting.window)
			let panel = window.convertToScreen(hosting.convert(hosting.bounds, to: nil))
			XCTAssertEqual(frame.width, 33, accuracy: 1)
			XCTAssertEqual(frame.height, MenuBarGeometry.footerHeight, accuracy: 1)
			XCTAssertEqual(frame.maxX, panel.maxX, accuracy: 1)
			XCTAssertEqual(frame.minY, panel.minY, accuracy: 1)

			// Sample the 6 pt dot inside the button, away from the heart and its selected background.
			let dot = CGRect(x: frame.maxX - 14, y: frame.maxY - 14, width: 6, height: 6)
			let bitmap = try renderedRegion(dot)
			var colored = 0
			for y in 0 ..< bitmap.pixelsHigh {
				for x in 0 ..< bitmap.pixelsWide {
					let color = try XCTUnwrap(bitmap.colorAt(x: x, y: y)?.usingColorSpace(.sRGB))
					if color.redComponent - color.blueComponent > 0.2 && color.redComponent > color.greenComponent {
						colored += 1
					}
				}
			}
			let coverage = Double(colored) / Double(bitmap.pixelsWide * bitmap.pixelsHigh)
			if attention { XCTAssertGreaterThan(coverage, 0.4, "Missing Health attention dot") }
			else { XCTAssertEqual(coverage, 0, "Unexpected Health attention dot") }
		}

		private func renderedRegion(_ screen: CGRect) throws -> NSBitmapImageRep {
			let window = try XCTUnwrap(hosting.window)
			let rect = hosting.convert(window.convertFromScreen(screen), from: nil).integral
			XCTAssertTrue(hosting.bounds.insetBy(dx: -1, dy: -1).contains(rect), "Offscreen content \(rect)")
			let bitmap = try XCTUnwrap(hosting.bitmapImageRepForCachingDisplay(in: rect))
			hosting.cacheDisplay(in: rect, to: bitmap)
			return bitmap
		}

		func assertWrappedTarget(_ target: ProviderSwitchTarget, heading: String, action: String) throws {
			let credential = try XCTUnwrap(target.credential)
			let nodes = elements
			// The catalog may elide a row. Measure only the confirmation or failure details.
			let provider = try XCTUnwrap(nodes.first { $0.text.contains(heading) && $0.text.contains(target.provider) })
			let details = try XCTUnwrap(nodes.first { $0.text.contains("Codex") && $0.text.contains(credential) })
			for (node, minimum, field) in [(provider, 3, "heading and provider"), (details, 2, "credential")] {
				let frame = try screenFrame(node.object)
				let image = try renderedRegion(frame)
				// A label can still expose its entire value when SwiftUI draws a single line.
				// Count separate horizontal bands of text ink in the actual rendered bounds.
				var bands = 0
				var inText = false
				for y in 0 ..< image.pixelsHigh {
					var low: CGFloat = 1
					var high: CGFloat = 0
					for x in 0 ..< image.pixelsWide {
						let pixel = try XCTUnwrap(image.colorAt(x: x, y: y)?.usingColorSpace(.sRGB))
						low = min(low, pixel.greenComponent)
						high = max(high, pixel.greenComponent)
						if high - low > 0.15 { break }
					}
					let ink = high - low > 0.15
					if ink && !inText { bands += 1 }
					inText = ink
				}
				XCTAssertGreaterThanOrEqual(bands, minimum, "\(field) does not wrap in \(frame)")
			}
			let button = try XCTUnwrap(nodes.first { $0.label == action })
			let bounds = try screenFrame(button.object)
			XCTAssertFalse(bounds.isEmpty)
			_ = try renderedRegion(bounds)
			XCTAssertTrue(try buttonEnabled(action))
		}

		private func screenFrame(_ object: NSObject) throws -> CGRect {
			try XCTUnwrap(object.value(forKey: "accessibilityFrame") as? NSValue).rectValue
		}

		func buttonEnabled(_ label: String) throws -> Bool {
			let button = try XCTUnwrap(elements.first { $0.label == label && $0.object.responds(to: #selector(NSAccessibilityProtocol.accessibilityPerformPress)) })
			return try XCTUnwrap(button.object.value(forKey: "accessibilityEnabled") as? NSNumber).boolValue
		}

		func waitForText(_ text: String, file: StaticString = #filePath, line: UInt = #line) async throws {
			let deadline = ContinuousClock.now + .seconds(3)
			repeat {
				if let window = hosting.window {
					let panel = window.convertToScreen(hosting.convert(hosting.bounds, to: nil))
					for element in elements where element.text.contains(text) {
						let frame = try screenFrame(element.object)
						if !frame.isEmpty && panel.intersects(frame) { return }
					}
				}
				try await Task.sleep(for: .milliseconds(20))
			} while ContinuousClock.now < deadline
			_ = try XCTUnwrap(nil as Bool?, "Missing \(text) in \(labels)", file: file, line: line)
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

		private func descendants<T: NSView>(of type: T.Type, in view: NSView) -> [T] {
			((view as? T).map { [$0] } ?? []) + view.subviews.flatMap { descendants(of: type, in: $0) }
		}

		func pageScroll(excluding previous: NSScrollView? = nil) throws -> NSScrollView {
			hosting.layoutSubtreeIfNeeded()
			return try XCTUnwrap(descendants(of: NSScrollView.self, in: hosting)
				.filter { $0 !== previous && !$0.isHiddenOrHasHiddenAncestor }
				.max { $0.bounds.width < $1.bounds.width })
		}

		func recordCell(_ name: String, in window: NSWindow, page: NSScrollView,
			file: StaticString = #filePath, line: UInt = #line) throws {
			hosting.layoutSubtreeIfNeeded()
			let popover = try XCTUnwrap(measuredPopover, file: file, line: line)
			let controller = try XCTUnwrap(popover.contentViewController as? NSHostingController<MenuBarSurfaceView>)
			XCTAssertTrue(popover.isShown && hosting.window === window && page.window === window, name, file: file, line: line)
			let root = controller.sizeThatFits(in: CGSize(width: 600, height: hosting.bounds.height)).width
			let viewport = page.bounds.width
			XCTAssertEqual(popover.contentSize.width, 420, accuracy: 0.01, name, file: file, line: line)
			XCTAssertEqual(hosting.bounds.width, 420, accuracy: 0.5, name, file: file, line: line)
			XCTAssertEqual(root, 420, accuracy: 0.5, name, file: file, line: line)
			XCTAssertEqual(viewport, 420, accuracy: 0.5, name, file: file, line: line)
			assertNoSummary(file: file, line: line)
			print("A9 width | \(name) | content=\(popover.contentSize.width) root=\(root) page=\(viewport) host=\(hosting.bounds.width)")
			try attach(name)
		}

		func assertWholeAge(_ text: String) throws {
			let node = try XCTUnwrap(elements.first { $0.label == text })
			let frame = try screenFrame(node.object)
			let required = (text as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 11)]).width
			XCTAssertGreaterThanOrEqual(frame.width, required - 1, "Truncated data age \(text)")
			_ = try renderedRegion(frame)
		}

		private func refreshButton() throws -> NSButton {
			try XCTUnwrap(descendants(of: NSButton.self, in: hosting)
				.first { $0.identifier?.rawValue.hasPrefix("menubar.refresh.") == true })
		}

		var retryReady: Bool {
			hosting.layoutSubtreeIfNeeded()
			guard let button = try? refreshButton() else { return false }
			return button.isEnabled && button.title.trimmingCharacters(in: .whitespaces) == t(DesktopCopy.retry)
		}

		func assertRetryVisible() throws {
			let retry = try refreshButton()
			XCTAssertEqual(retry.title.trimmingCharacters(in: .whitespaces), t(DesktopCopy.retry))
			XCTAssertTrue(retry.isEnabled && !retry.isHiddenOrHasHiddenAncestor && !retry.bounds.isEmpty)
			let window = try XCTUnwrap(hosting.window)
			_ = try renderedRegion(window.convertToScreen(retry.convert(retry.bounds, to: nil)))
		}

		func click(id: String? = nil, label: String? = nil) async throws {
			let deadline = ContinuousClock.now + .seconds(10)
			repeat {
				if let node = elements.first(where: {
					(id == nil || $0.id == id) && (label == nil || $0.label == label)
				}), let frame = try? screenFrame(node.object), !frame.isEmpty {
					try click(screen: frame, trackingButton: nil)
					return
				}
				try await Task.sleep(for: .milliseconds(20))
			} while ContinuousClock.now < deadline
			_ = try XCTUnwrap(nil as Bool?, "Missing pointer target \(id ?? label ?? "") in \(labels)")
		}

		func clickRefreshButton() throws {
			let retry = try refreshButton()
			let window = try XCTUnwrap(hosting.window)
			try click(screen: window.convertToScreen(retry.convert(retry.bounds, to: nil)), trackingButton: retry)
		}

		private func click(screen: CGRect, trackingButton: NSButton?) throws {
			let window = try XCTUnwrap(controller.shownPopoverWindow)
			XCTAssertTrue(window === hosting.window)
			let point = window.convertPoint(fromScreen: CGPoint(x: screen.midX, y: screen.midY))
			XCTAssertTrue(hosting.bounds.contains(hosting.convert(point, from: nil)))
			func makeEvent(_ type: NSEvent.EventType) throws -> NSEvent {
				let event = try XCTUnwrap(NSEvent.mouseEvent(with: type, location: point, modifierFlags: [],
					timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
					context: nil, eventNumber: 1, clickCount: type == .mouseMoved ? 0 : 1, pressure: type == .leftMouseDown ? 1 : 0))
				return try XCTUnwrap(event.window === window ? event : nil)
			}
			// Native buttons may consume mouse-up inside their own tracking loop.
			let isFrontmost = NSWorkspace.shared.frontmostApplication?.processIdentifier == ProcessInfo.processInfo.processIdentifier
			print("A9 pointer delivery: active=\(NSApp.isActive) frontmost=\(isFrontmost) key=\(window.isKeyWindow)")
			if ProcessInfo.processInfo.environment["AGENTDECK_TEST_REQUIRE_BACKGROUND_POINTER"] == "1" {
				XCTAssertFalse(NSApp.isActive || isFrontmost, "Pointer evidence must run in the background")
			}
			window.sendEvent(try makeEvent(.mouseMoved))
			let down = try makeEvent(.leftMouseDown)
			let up = try makeEvent(.leftMouseUp)
			if let button = trackingButton {
				// NSWindow can withhold a first click from a native control in
				// an inactive app. Deliver it to the control hit in this window.
				let hit = hosting.hitTest(hosting.superview?.convert(point, from: nil) ?? point)
				_ = try XCTUnwrap(button.window === window && (hit === button || hit?.isDescendant(of: button) == true) ? hit : nil,
					"The retry point must hit the native button in the test window")
				NSApp.postEvent(up, atStart: true)
				button.mouseDown(with: down)
			} else {
				window.sendEvent(down)
				window.sendEvent(up)
			}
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
