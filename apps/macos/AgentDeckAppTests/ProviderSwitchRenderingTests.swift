import AppKit
import SwiftUI
import XCTest
@testable import AgentDeck
import AgentDeckShared

@MainActor
final class ProviderSwitchRenderingTests: XCTestCase {
	func testConfirmationRendersFullRouteAndTargetAt420InBothLanguages() throws {
		let provider = String(repeating: "alpha-target-", count: 7) + "provider-detail"
		let credential = String(repeating: "TeamCredential", count: 7) + "Suffix"
		let target = ProviderSwitchTarget(client: "codex", provider: provider, credential: credential, viaWrapper: true)
		let snapshot = ProviderPickerFixture.snapshot(candidates: [ProviderPickerFixture.candidate(provider, [
			ProviderPickerFixture.option(provider, credential: credential, via: true),
		])])
		let model = ProviderSwitchPickerModel(client: .codex, provider: snapshot, pendingConfirmation: target)
		for (width, language, scheme) in [(420.0, "en", ColorScheme.dark), (420.0, "zh-Hans", .light)] {
			let text = try render(model, width: width, language: language, scheme: scheme).text
			XCTAssertTrue(text.contains { $0.contains("trusted-before") && $0.contains(language == "en" ? "Current provider" : "当前使用") })
			XCTAssertTrue(text.contains { $0.contains(provider) && $0.contains(language == "en" ? "Switch to" : "切换到") })
			XCTAssertTrue(text.contains { $0.contains(credential) && $0.contains("Codex") && $0.contains(language == "en" ? "wrapper" : "包装器") })
			XCTAssertTrue(text.contains(language == "en" ? "Confirm switch" : "确认切换"))
		}
	}

	func testConfirmationWrapsProviderAndCredentialIndependentlyAt420InBothLanguages() throws {
		let shortProvider = "relay-hk"
		let shortCredential = "staff"
		let longProvider = String(repeating: "DestinationProvider", count: 9)
		let longCredential = String(repeating: "WorkspaceCredential", count: 10)
		// Keep the Current/Switch to layout vertical for all three renders so a
		// change from horizontal to vertical cannot satisfy the Provider assertion.
		let current = String(repeating: "TrustedRoute", count: 10)
		let snapshot = ProviderPickerFixture.snapshot(candidates: [ProviderPickerFixture.candidate(shortProvider, [
			ProviderPickerFixture.option(shortProvider, credential: shortCredential, via: true),
		])], routes: [ProviderPickerFixture.route(current)])

		for (width, language, scheme) in [(420.0, "zh-Hans", ColorScheme.light), (420.0, "en", .dark)] {
			func height(provider: String, credential: String, name: String) throws -> CGFloat {
				let target = ProviderSwitchTarget(client: "codex", provider: provider, credential: credential, viaWrapper: true)
				let model = ProviderSwitchPickerModel(client: .codex, provider: snapshot, pendingConfirmation: target)
				return try render(model, width: width, language: language, scheme: scheme, name: name).height
			}
			let baseline = try height(provider: shortProvider, credential: shortCredential, name: "Short fields")
			let provider = try height(provider: longProvider, credential: shortCredential, name: "Long Provider only")
			let credential = try height(provider: shortProvider, credential: longCredential, name: "Long credential only")
			print("Confirmation layout \(Int(width)) pt: baseline \(baseline), long Provider \(provider), long credential \(credential)")
			XCTAssertGreaterThanOrEqual(provider - baseline, 12, "Provider text must add visible lines at \(Int(width)) pt")
			XCTAssertGreaterThanOrEqual(credential - baseline, 10, "Credential text must add visible lines at \(Int(width)) pt")
		}
	}

	func testIndeterminateReadbackKeepsCurrentAndAttemptSeparate() throws {
		let target = ProviderSwitchTarget(client: "codex", provider: "destination", credential: "spare-team", viaWrapper: true)
		for current in ["trusted-before", target.provider] {
			let snapshot = ProviderPickerFixture.snapshot(candidates: [], routes: [ProviderPickerFixture.route(current, via: current == target.provider)])
			let model = ProviderSwitchPickerModel(client: .codex, provider: snapshot, operation: .indeterminate(target), refreshFailure: "Replacement refresh failed")
			let text = try render(model, width: 420, language: "en", scheme: .dark).text
			let route = try XCTUnwrap(text.first { $0.contains("Last read") })
			XCTAssertTrue(route.contains(current))
			XCTAssertFalse(route.contains("spare-team"))
			XCTAssertTrue(text.contains { $0.contains("Requested target") && $0.contains(target.provider) })
			XCTAssertTrue(text.contains { $0.contains("spare-team") && $0.contains("wrapper") })
			XCTAssertTrue(text.contains("The switch result could not be confirmed"))
			XCTAssertTrue(text.contains("The helper did not return a confirmed result."))
			XCTAssertTrue(text.contains("Replacement refresh failed"))
			XCTAssertTrue(text.contains("Retry"))
			XCTAssertFalse(text.contains("Confirm switch"))
		}
	}

	func testOperationNoticesUseReportedTargetWithoutChangingCurrent() throws {
		let target = ProviderSwitchTarget(client: "claude", provider: "attempted", credential: "named-credential", viaWrapper: false)
		let snapshot = ProviderPickerFixture.snapshot(candidates: [], routes: [ProviderPickerFixture.route("accepted", client: "claude", via: true)])
		let client = DesktopPresentationModelV1.clientDisplayLabel(target.client)
		let cases: [(SwitchControllerState, String, Bool)] = [
			(.inFlight(target), "Switching \(client) to attempted…", false),
			(.succeeded(target), "Switched \(client) to attempted", false),
			(.failed(target, code: "permission_denied"), "Switch failed · permission_denied", true),
		]
		for (operation, title, canRetry) in cases {
			let model = ProviderSwitchPickerModel(client: .claude, provider: snapshot, operation: operation)
			let text = try render(model, width: 420, language: "en", scheme: .light).text
			XCTAssertTrue(text.contains { $0.contains("Current provider") && $0.contains("accepted") && $0.contains("wrapper") })
			XCTAssertTrue(text.contains { $0.contains("Requested target") && $0.contains("attempted") })
			XCTAssertTrue(text.contains { $0.contains("Claude") && $0.contains("named-credential") && $0.contains("direct") })
			XCTAssertFalse(text.contains("Confirm switch"))
			XCTAssertEqual(text.contains("Retry"), canRetry)
			XCTAssertTrue(text.contains(title))
		}
	}

	private func render(_ model: ProviderSwitchPickerModel, width: CGFloat, language: String, scheme: ColorScheme,
		name: String? = nil) throws -> (text: [String], height: CGFloat) {
		let previousLanguage = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		setenv("AGENTDECK_TEST_LOCALE", language, 1)
		defer {
			if let previousLanguage { setenv("AGENTDECK_TEST_LOCALE", previousLanguage, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let picker = ProviderSwitchPickerView(
			model: model, width: width, reasonCopy: { $0 },
			onChangeClient: { _ in XCTFail("Rendering changed client") }, onBack: { XCTFail("Rendering returned to Usage") },
			onSelect: { _ in XCTFail("Rendering selected an option") }, onConfirm: { _ in XCTFail("Rendering confirmed a switch") },
			onCancel: { XCTFail("Rendering cancelled a selection") }, onRetry: { _ in XCTFail("Rendering retried a switch") },
			onDismiss: { XCTFail("Rendering dismissed a result") }
		)
		let hosting = NSHostingView(rootView: picker.environment(\.colorScheme, scheme)
			.frame(width: width).fixedSize(horizontal: false, vertical: true))
		hosting.appearance = NSAppearance(named: scheme == .dark ? .darkAqua : .aqua)
		let size = hosting.fittingSize
		XCTAssertEqual(size.width, width, accuracy: 0.5)
		hosting.frame = NSRect(origin: .zero, size: size)
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		let bitmap = try XCTUnwrap(hosting.bitmapImageRepForCachingDisplay(in: hosting.bounds))
		hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
		let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
		XCTAssertGreaterThan(png.count, 3_000)
		let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
		let label = "Provider picker \(language) \(Int(width))pt \(scheme)"
		attachment.name = name.map { "\(label) — \($0)" } ?? label
		attachment.lifetime = .keepAlways
		add(attachment)
		return (accessibilityText(of: hosting), hosting.bounds.height)
	}

	private func accessibilityText(of view: NSView) -> [String] {
		// AppKit builds SwiftUI's accessibility nodes lazily for offscreen hosts.
		let app = NSApplication.shared
		let getter = Selector(("accessibilityEnhancedUserInterfaceAttribute"))
		let setter = Selector(("accessibilitySetEnhancedUserInterfaceAttribute:"))
		let enhanced = app.responds(to: getter)
			&& (app.perform(getter)?.takeUnretainedValue() as? NSNumber)?.boolValue == true
		if !enhanced, app.responds(to: setter) { app.perform(setter, with: NSNumber(value: true)) }
		defer { if !enhanced, app.responds(to: setter) { app.perform(setter, with: NSNumber(value: false)) } }
		return text(in: view, depth: 0)
	}

	private func text(in element: Any, depth: Int) -> [String] {
		guard depth < 40, let object = element as? NSObject else { return [] }
		let attributes = [#selector(NSAccessibilityProtocol.accessibilityLabel), #selector(NSAccessibilityProtocol.accessibilityValue)]
		let values = attributes.compactMap { selector -> String? in
			guard object.responds(to: selector) else { return nil }
			return object.perform(selector)?.takeUnretainedValue() as? String
		}
		let selector = #selector(NSAccessibilityProtocol.accessibilityChildren)
		guard object.responds(to: selector), let children = object.perform(selector)?.takeUnretainedValue() as? [Any] else { return values }
		return values + children.flatMap { text(in: $0, depth: depth + 1) }
	}
}
