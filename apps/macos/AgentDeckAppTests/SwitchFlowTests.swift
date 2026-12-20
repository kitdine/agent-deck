import XCTest
@testable import AgentDeck
@testable import AgentDeckShared

@MainActor
final class SwitchFlowTests: XCTestCase {
	private func makeReadyModel(outcome: ProviderSwitchTransportOutcome) async -> (MenuBarViewModel, StubSwitchTransport, StubDesktopHost) {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let transport = StubSwitchTransport(outcome: outcome)
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()
		return (model, transport, host)
	}

	private func selectReadyTarget(_ model: MenuBarViewModel) throws {
		model.showProviderPicker()
		let picker = try XCTUnwrap(model.providerPicker)
		XCTAssertEqual(picker.client, .codex)
		XCTAssertEqual(picker.currentRoute?.provider, "official")
		let option = try XCTUnwrap(picker.groups.compactMap(\.directOption).first)
		let target = ProviderSwitchTarget(option)
		model.selectProviderTarget(target)
		XCTAssertEqual(model.providerPicker?.confirmingTarget, target)
	}

	func testSelectingAnOptionOnlyOpensConfirmation() async throws {
		let (model, transport, _) = await makeReadyModel(outcome: .succeeded)
		try selectReadyTarget(model)
		guard case let .confirming(target, message) = model.switchPresentation else {
			return XCTFail("selecting an option must open a confirmation")
		}
		XCTAssertEqual(target.provider, "aigocode")
		XCTAssertTrue(message.contains("work"), "the confirmation names the credential")
		let recorded = await transport.recordedTargets()
		XCTAssertTrue(recorded.isEmpty, "no switch runs before confirmation")
	}

	func testConfirmationUsesExactlyTheResolvedOption() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let transport = StubSwitchTransport(outcome: .succeeded)
		let process = RefreshEntryProcess()
		let model = await makeModel(host: host, transport: transport, quotaRefresher: try process.runner())
		await model.coordinator.refresh(manualQuota: false)
		try selectReadyTarget(model)
		host.behavior = .envelope(WireFixture.envelope(routes: [ProviderPickerFixture.route("aigocode", client: "codex", via: true)]))
		let refreshesBefore = host.refreshCount
		model.confirmSwitch()
		let deadline = ContinuousClock.now + .seconds(10)
		while model.switchController.state != .idle {
			guard ContinuousClock.now < deadline else { throw HelperExecutionError.timedOut }
			await Task.yield()
		}
		try await process.check([.periodic, .legacy])

		let recorded = await transport.recordedTargets()
		XCTAssertEqual(recorded.count, 1)
		XCTAssertEqual(recorded.first?.client, "codex")
		XCTAssertEqual(recorded.first?.provider, "aigocode")
		XCTAssertEqual(recorded.first?.credential, "work")
		XCTAssertEqual(recorded.first?.viaWrapper, true)
		XCTAssertEqual(model.providerPicker?.currentRoute?.provider, "aigocode")
		XCTAssertEqual(host.refreshCount, refreshesBefore + 1, "a successful switch triggers one replacement refresh")
	}

	func testTypedFailureLeavesPresentedStateUnchangedAndShowsTheCodeOnly() async throws {
		let (model, _, _) = await makeReadyModel(outcome: .failed(code: "state_busy"))
		try selectReadyTarget(model)
		model.confirmSwitch()
		try? await Task.sleep(for: .milliseconds(200))

		guard case let .failed(message, _) = model.switchPresentation else {
			return XCTFail("a typed failure must be presented as a failure")
		}
		XCTAssertEqual(message, t(DesktopCopy.switchFailed, "state_busy"))
		XCTAssertEqual(model.providerPicker?.currentRoute?.provider, "official", "the previous provider is still current")
	}

	func testIndeterminateOutcomeClaimsNeitherSuccessNorFailure() async throws {
		let (model, _, _) = await makeReadyModel(outcome: .indeterminate)
		try selectReadyTarget(model)
		model.confirmSwitch()
		try? await Task.sleep(for: .milliseconds(200))

		guard case let .indeterminate(message, _) = model.switchPresentation else {
			return XCTFail("an unclassifiable result must read as unconfirmed")
		}
		XCTAssertEqual(message, t(DesktopCopy.switchIndeterminate))
	}

	func testEveryOtherOptionIsBlockedWhileASwitchIsInFlight() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let transport = SuspendingSwitchTransport()
		let model = await makeModel(host: host, transport: transport)
		await model.coordinator.refresh()

		try selectReadyTarget(model)
		model.confirmSwitch()
		try? await Task.sleep(for: .milliseconds(100))

		XCTAssertTrue(model.switchPresentation.blocksSurface)
		let picker = try XCTUnwrap(model.providerPicker)
		XCTAssertFalse(picker.allowsChoosing)
		XCTAssertFalse(picker.allowsBrowsing)
		XCTAssertEqual(model.switchPresentation, .inFlight(message: t(DesktopCopy.switchInFlight)))
		model.selectProviderPickerClient(.claude)
		XCTAssertEqual(model.providerPickerClient, .codex)
		for option in picker.groups.flatMap(\.readyOptions) {
			model.selectProviderTarget(ProviderSwitchTarget(option))
			XCTAssertNil(model.pendingConfirmation)
		}
		await transport.release()
	}

	func testOptionReasonsAreLocalizedAndAnUnknownCodeIsShownVerbatim() async {
		let (model, _, _) = await makeReadyModel(outcome: .succeeded)
		XCTAssertEqual(model.reasonCopy("wrapper_not_configured"), t(DesktopCopy.reasonWrapperNotConfigured))
		XCTAssertEqual(model.reasonCopy("already_selected"), t(DesktopCopy.reasonAlreadySelected))
		XCTAssertTrue(model.reasonCopy("brand_new_code")?.contains("brand_new_code") ?? false)
		XCTAssertNil(model.reasonCopy(nil))
	}

	func testCurrentRoutesRemainVisibleWhenNoCandidatesAreOffered() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(candidates: [])))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()

		XCTAssertTrue(model.canToggleProviderPicker)
		model.showProviderPicker()
		let picker = try XCTUnwrap(model.providerPicker)
		XCTAssertEqual(picker.currentRoute?.provider, "official")
		XCTAssertTrue(picker.groups.isEmpty)
	}
}

/// Holds the switch in flight until the test releases it.
actor SuspendingSwitchTransport: ProviderSwitching {
	private var continuation: CheckedContinuation<ProviderSwitchTransportOutcome, Never>?
	private var targets = [ProviderSwitchTarget]()

	func switchProvider(_ target: ProviderSwitchTarget) async -> ProviderSwitchTransportOutcome {
		targets.append(target)
		return await withCheckedContinuation { continuation = $0 }
	}

	func recordedTargets() -> [ProviderSwitchTarget] { targets }

	func release(_ outcome: ProviderSwitchTransportOutcome = .succeeded) {
		continuation?.resume(returning: outcome)
		continuation = nil
	}
}
