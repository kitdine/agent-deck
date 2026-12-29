import AppKit
import ApplicationServices
import SwiftUI
import XCTest
@testable import AgentDeck
@testable import AgentDeckShared

/// The health page's two disclosures — the folded "N checks passed" row and a
/// check row with a recovery — must be operable through accessibility, not just
/// with a pointer. A button wrapped in `.accessibilityRepresentation` of a
/// `DisclosureGroup` produced an anonymous group plus an `AXDisclosureTriangle`
/// that had no `AXPress`, so VoiceOver could neither expand nor collapse them.
/// These tests read the real accessibility tree of the hosted views (the same
/// objects VoiceOver reads) and drive it only through accessibility actions.
@MainActor
final class HealthDisclosureAccessibilityTests: XCTestCase {
	private var savedLocale: String?

	override func setUp() async throws {
		savedLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
	}

	override func tearDown() async throws {
		if let savedLocale { setenv("AGENTDECK_TEST_LOCALE", savedLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
	}

	private static let languages = ["en", "zh-Hans"]
	private static let triangle = "AXDisclosureTriangle"

	/// One warning with a copyable recovery command, one price warning with an
	/// action button, and three passed checks (so the fold has a count to speak).
	private func makeHealthModel() async -> MenuBarViewModel {
		let checks: [[String: Any]] = [
			["name": "installation", "status": "warning", "code": "not_installed", "recovery_command": "agentdeck install"],
			["name": "price_freshness", "status": "warning", "code": "price_catalog_age_unknown", "reason": "price_catalog_time_missing",
			 "resource": "price_catalog", "action_kind": "update_prices", "recovery_command": "agentdeck price update",
			 "last_update_outcome": "none"],
			["name": "state_permissions", "status": "ok"],
			["name": "database", "status": "ok"],
			["name": "usage_sources", "status": "ok"],
		]
		let health: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": 2, "warnings": 2, "errors": 0, "checks": checks]
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health))))
		await model.coordinator.refresh()
		model.showsHealthDetail = true
		return model
	}

	private func openHealth(_ model: MenuBarViewModel, title: String) async throws -> HostedWindow {
		let host = HostedWindow(rootView: AnyView(HealthDetailView(model: model).frame(width: 420, height: 640)),
			size: NSSize(width: 420, height: 640), title: title)
		do {
			try await host.settle()
			return host
		} catch {
			host.close()
			throw error
		}
	}

	private func row(_ model: MenuBarViewModel, _ check: String) throws -> HealthCheckRow {
		try XCTUnwrap(model.healthDetail.rows.first { $0.checkName == check }, check)
	}

	func testSnapshotNotesPresentLocalizedGuidanceWithoutWireCodes() async throws {
		let notes: [(code: String, en: String, zh: String)] = [
			("work_signals_unavailable", "Some activity, workflow, and tool usage details could not be loaded. Refresh to try again.",
			 "部分活动、工作流程和工具用量详情无法加载。请刷新后重试。"),
			("subscription_unavailable", "Subscription and quota details could not be loaded. Refresh to try again.",
			 "订阅和额度详情无法加载。请刷新后重试。"),
			("state_close_failed", "AgentDeck state did not close cleanly. The data already loaded is still shown. If this persists, check AgentDeck diagnostics.",
			 "AgentDeck 状态未能正常关闭。已加载的数据仍会显示。若反复出现，请查看 AgentDeck 诊断。"),
			("sessions_close_failed", "The session index did not close cleanly. The sessions already loaded are still shown. If this persists, check AgentDeck diagnostics.",
			 "会话索引未能正常关闭。已加载的会话仍会显示。若反复出现，请查看 AgentDeck 诊断。"),
			("source_coverage_partial", "Usage shows the data collected so far. No action is needed while collection continues.",
			 "用量显示目前已收集的数据。收集期间无需操作。"),
			("source_coverage_unknown", "Usage shows stored data because source coverage could not be confirmed. Check AgentDeck diagnostics if you expected more data.",
			 "由于无法确认来源覆盖范围，用量显示已存储的数据。若预期有更多数据，请查看 AgentDeck 诊断。"),
			("source_update_pending", "Usage shows stored data while source updates are pending. No action is needed while the updates finish.",
			 "来源更新尚未完成，用量显示已存储的数据。等待更新完成即可。"),
			("future_private_warning", "Some snapshot details may be unavailable. If this persists after refreshing, check AgentDeck diagnostics.",
			 "部分快照详情可能暂不可用。若刷新后仍有此提示，请查看 AgentDeck 诊断。"),
		]
		let codes = notes.map(\.code) + ["another_future_warning", "sessions_unavailable"]
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(warnings: codes, partial: true))))
			await model.coordinator.refresh()
			let expected = notes.map { language == "en" ? $0.en : $0.zh }
			XCTAssertEqual(model.healthDetail.notes, expected, language)
			XCTAssertEqual(model.notices.map(\.id).filter { $0.hasPrefix("warning.") }, ["warning.sessions_unavailable"], language)
			let size = NSSize(width: 420, height: 900)
			let host = HostedWindow(rootView: AnyView(HealthDetailView(model: model).frame(width: size.width, height: size.height)),
				size: size, title: "HealthAX-notes", orderFront: false)
			defer { host.close() }
			try await host.settle()
			for text in expected { XCTAssertTrue(host.shows(text), "\(language): \(text)") }
			for code in codes { XCTAssertFalse(host.shows(code), "\(language): \(code)") }
		}
	}

	func testAdjacentExpandedRowsLeaveSpaceOnBothSidesOfSecondTitleAt420Points() throws {
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let lock = HealthCheckRow(id: "lock", name: t(DesktopCopy.healthCheckNameKeys["state_lock"]!),
				status: t(DesktopCopy.healthStatusWarning), severity: .warning, recovery: nil, code: "lock_live",
				count: nil, supportedCount: nil, cause: t(DesktopCopy.healthCauseStateLive), recoveryProse: nil,
				reasonLabel: t(DesktopCopy.healthReasonKeys["lock_live"]!))
			let extensionRow = HealthCheckRow(id: "extension", name: t(DesktopCopy.healthExtensions),
				status: t(DesktopCopy.healthStatusWarning), severity: .warning, recovery: nil, code: "extension_stale_inventory",
				count: 1, supportedCount: nil, cause: t(DesktopCopy.healthCauseKeys["extension_stale_inventory"]!), recoveryProse: nil,
				reasonLabel: t(DesktopCopy.healthReasonKeys["extension_stale_inventory"]!))
			let content = VStack(alignment: .leading, spacing: 0) {
				HealthCheckRowView(row: lock).healthRowSeparator()
				HealthCheckRowView(row: extensionRow)
			}
			.frame(width: 420)
			.foregroundStyle(.black)
			.background(.white)
			.environment(\.colorScheme, .light)
			let renderer = ImageRenderer(content: content)
			let bitmap = NSBitmapImageRep(cgImage: try XCTUnwrap(renderer.cgImage))
			func white(_ x: Int, _ y: Int) -> CGFloat {
				bitmap.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB)?.redComponent ?? 1
			}
			let separator = try XCTUnwrap((0..<bitmap.pixelsHigh).first { white(0, $0) < 0.99 && white(279, $0) < 0.99 }, language)
			func hasText(_ y: Int) -> Bool { (0..<128).contains { white($0, y) < 0.75 } }
			let title = try XCTUnwrap(((separator + 1)..<bitmap.pixelsHigh).first(where: hasText), language)
			let titleEnd = try XCTUnwrap((title..<bitmap.pixelsHigh).first { !hasText($0) }, language)
			let detail = try XCTUnwrap((titleEnd..<bitmap.pixelsHigh).first(where: hasText), language)
			XCTAssertGreaterThanOrEqual(title - separator - 1, 6, "\(language): divider to second title")
			XCTAssertGreaterThanOrEqual(detail - titleEnd, 6, "\(language): second title to reason")
			XCTAssertLessThanOrEqual(abs((title - separator - 1) - (detail - titleEnd)), 5, "\(language): balanced title spacing")
		}
	}

	// MARK: The folded "N checks passed" row

	func testFoldedPassedChecksTriangleIsPressableAndMirrorsItsRows() async throws {
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let model = await makeHealthModel()
			let passed = model.healthDetail.listSections.folded
			XCTAssertEqual(passed.count, 3, language)
			let label = t(DesktopCopy.healthPassed, Int64(passed.count))
			let host = try await openHealth(model, title: "HealthAX-passed-\(language)")
			defer { host.close() }

			let closed = try XCTUnwrap(host.node(role: Self.triangle, label: label), "\(language): the fold is a disclosure triangle labelled \(label)")
			XCTAssertEqual(closed.value, "0", language)
			// The whole row is the target; checked here too, as the system-API test may be skipped.
			XCTAssertGreaterThan(closed.frame.width, 300, "\(language): the fold's hit target spans the row")
			XCTAssertTrue(passed.allSatisfy { !host.shows($0.name) }, "\(language): a folded row stays out of the tree")

			XCTAssertEqual(AXProbe.press(closed.object), true, "\(language): accessibilityPerformPress() on the fold")
			try await host.settle()
			let opened = try XCTUnwrap(host.node(role: Self.triangle, label: label), language)
			XCTAssertEqual(opened.value, "1", "\(language): AXValue follows the press")
			XCTAssertTrue(passed.allSatisfy { host.shows($0.name) }, "\(language): every passed row appears")

			XCTAssertEqual(AXProbe.press(opened.object), true, "\(language): the same triangle collapses it again")
			try await host.settle()
			XCTAssertEqual(host.node(role: Self.triangle, label: label)?.value, "0", language)
			XCTAssertTrue(passed.allSatisfy { !host.shows($0.name) }, "\(language): the rows disappear again")
		}
	}

	// MARK: A check row with a copyable recovery command

	func testRecoveryRowTriangleKeepsItsLabelAndTogglesItsContent() async throws {
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let model = await makeHealthModel()
			let installation = try row(model, "installation")
			let command = try XCTUnwrap(installation.recovery)
			let copyLabel = t(DesktopCopy.healthCopyRecovery)
			let host = try await openHealth(model, title: "HealthAX-row-\(language)")
			defer { host.close() }

			// A failing row opens by default; its label is the spoken summary, unchanged.
			let openLabel = installation.accessibilityText(expanded: true)
			let opened = try XCTUnwrap(host.node(role: Self.triangle, label: openLabel), "\(language): row label \(openLabel)")
			XCTAssertEqual(opened.value, "1", language)
			XCTAssertGreaterThan(opened.frame.width, 300, "\(language): the row's hit target spans the row")
			// The system style's row is as wide but only one line of text tall.
			XCTAssertGreaterThanOrEqual(opened.frame.height, MenuBarGeometry.rowMinimumHeight, "\(language): the row keeps its target height")
			XCTAssertTrue(host.shows(command), "\(language): the recovery command is visible while open")

			// The copy button is its own native control, not folded into the triangle.
			// Its cell is the accessibility element; the system API test reads its label.
			let copyID = "recovery.\(installation.id)"
			let native = try XCTUnwrap(Self.copyButton(in: host.hosting, rowID: copyID), "\(language): copy button")
			XCTAssertEqual(native.accessibilityLabel(), copyLabel, language)
			XCTAssertTrue(native.isEnabled, language)
			let copy = try XCTUnwrap(host.nodes.first { $0.object === native.cell }, "\(language): the button is in the tree")
			XCTAssertEqual(copy.role, "AXButton", language)
			XCTAssertFalse(copy.path.hasPrefix(opened.path + "/"), "\(language): the copy button is not inside the triangle's node")
			XCTAssertNotEqual(copy.path, opened.path, language)

			XCTAssertEqual(AXProbe.press(opened.object), true, "\(language): accessibilityPerformPress() collapses the row")
			try await host.settle()
			let closedLabel = installation.accessibilityText(expanded: false)
			let closed = try XCTUnwrap(host.node(role: Self.triangle, label: closedLabel), "\(language): collapsed label \(closedLabel)")
			XCTAssertEqual(closed.value, "0", language)
			XCTAssertFalse(host.shows(command), "\(language): the recovery command leaves the tree")
			XCTAssertNil(Self.copyButton(in: host.hosting, rowID: copyID), "\(language): so does its copy button")

			XCTAssertEqual(AXProbe.press(closed.object), true, "\(language): and it opens again")
			try await host.settle()
			XCTAssertEqual(host.node(role: Self.triangle, label: openLabel)?.value, "1", language)
			XCTAssertTrue(host.shows(command), language)
			XCTAssertNotNil(Self.copyButton(in: host.hosting, rowID: copyID), language)
		}
	}

	/// The native `NSButton` behind an action row keeps its own identity, label
	/// and press action beside the disclosure it sits under. (Neither copy button
	/// is pressed in these tests: pressing writes the real pasteboard.)
	func testActionRowCopyButtonStaysASeparatePressableElement() async throws {
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let model = await makeHealthModel()
			let price = try row(model, "price_freshness")
			let actionLabel = try XCTUnwrap(price.actionLabel)
			let host = try await openHealth(model, title: "HealthAX-action-\(language)")
			defer { host.close() }

			let opened = try XCTUnwrap(host.node(role: Self.triangle, label: price.accessibilityText(expanded: true)), language)
			XCTAssertEqual(opened.value, "1", language)
			let button = try XCTUnwrap(Self.copyButton(in: host.hosting, rowID: price.id), "\(language): action copy button")
			XCTAssertEqual(button.accessibilityLabel(), actionLabel, language)
			XCTAssertTrue(button.isEnabled, language)

			XCTAssertEqual(AXProbe.press(opened.object), true, language)
			try await host.settle()
			let closed = try XCTUnwrap(host.node(role: Self.triangle, label: price.accessibilityText(expanded: false)), language)
			XCTAssertEqual(closed.value, "0", language)
			XCTAssertNil(Self.copyButton(in: host.hosting, rowID: price.id), "\(language): the button leaves with its content")
		}
	}

	private static func copyButton(in view: NSView, rowID: String) -> NSButton? {
		if let button = view as? NSButton, button.identifier?.rawValue == "health.copy.\(rowID)", !button.isHidden, button.frame.width > 0 { return button }
		for child in view.subviews { if let found = copyButton(in: child, rowID: rowID) { return found } }
		return nil
	}

	// MARK: A check without a command

	/// Where the producer names no command the row says what to do in words,
	/// with no monospaced command and no copy button.
	func testChecksWithoutACommandShowWordsAndNoCopyButton() async throws {
		let guidance: [(name: String, code: String, en: String, zh: String)] = [
			("project_attribution_gate", "project_attribution_gate_missing",
			 "Run agentdeck provider use in a terminal for the provider you intend to use.", "在终端对要使用的服务商运行 agentdeck provider use。"),
			("project_attribution_gate", "project_attribution_gate_stale",
			 "Run agentdeck provider use in a terminal for the provider you intend to use.", "在终端对要使用的服务商运行 agentdeck provider use。"),
			("project_attribution_gate", "project_attribution_gate_unreadable",
			 "Check the permissions of AgentDeck's state directory, then switch to the provider you intend to use again.", "检查 AgentDeck 状态目录的权限，然后重新切换到要使用的服务商。"),
			("provider_credentials", "credential_missing",
			 "Add a credential for each provider that lacks one, giving its endpoint and clients.", "为缺少凭据的服务商添加凭据，并给出它的端点和客户端。"),
			("provider_configuration", "provider_config_drift",
			 "Check the client configuration file, then switch to the provider you intend to use again.", "检查客户端配置文件，然后重新切换到要使用的服务商。"),
		]
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			for item in guidance {
				let words = language == "en" ? item.en : item.zh
				let command = "agentdeck provider use relay --client codex"
				for given in [nil, command] {
					var check: [String: Any] = ["name": item.name, "status": "warning", "code": item.code]
					if let given { check["recovery_command"] = given }
					let health: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": 1, "warnings": 1, "errors": 0, "checks": [check]]
					let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health))))
					await model.coordinator.refresh()
					model.showsHealthDetail = true
					let row = try row(model, item.name)
					let host = try await openHealth(model, title: "HealthAX-words-\(language)-\(item.code)-\(given == nil)")
					defer { host.close() }
					let button = Self.copyButton(in: host.hosting, rowID: "recovery.\(row.id)")
					let context = "\(language) \(item.code) command=\(given ?? "none")"
					if let given {
						XCTAssertNotNil(button, context)
						XCTAssertTrue(host.shows(given), context)
						XCTAssertFalse(host.shows(words), "\(context): the command needs no words")
					} else {
						XCTAssertNil(row.recovery, context)
						XCTAssertNil(button, "\(context): nothing to copy")
						XCTAssertNil(Self.anyCopyButton(in: host.hosting), "\(context): no copy button at all")
						XCTAssertTrue(host.shows(words), "\(context): the row says what to do")
					}
				}
			}
		}
	}

	private static func anyCopyButton(in view: NSView) -> NSButton? {
		if let button = view as? NSButton, button.identifier?.rawValue.hasPrefix("health.copy.") == true, !button.isHidden, button.frame.width > 0 { return button }
		for child in view.subviews { if let found = anyCopyButton(in: child) { return found } }
		return nil
	}

	// MARK: The command and its button

	/// Side by side at 420 pt, a command and its copy button share a centre line,
	/// for a classified action and for a bare recovery command alike; both
	/// buttons carry the prototype's border.
	func testCommandsShareACentreLineWithTheirBorderedButtons() async throws {
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let model = await makeHealthModel()
			let installation = try row(model, "installation")
			let price = try row(model, "price_freshness")
			let host = try await openHealth(model, title: "HealthAX-layout-\(language)")
			defer { host.close() }

			for (command, identifier) in [(try XCTUnwrap(installation.recovery), "recovery.\(installation.id)"), (try XCTUnwrap(price.actionContent), price.id)] {
				let text = try XCTUnwrap(host.nodes.first { $0.role == "AXStaticText" && $0.value == command }, "\(language): \(command)")
				let button = try XCTUnwrap(Self.copyButton(in: host.hosting, rowID: identifier), "\(language): button of \(command)")
				let frame = host.window.convertToScreen(button.convert(button.bounds, to: nil))
				XCTAssertEqual(text.frame.midY, frame.midY, accuracy: 1, "\(language): \(command) and its button share a centre line")
				XCTAssertLessThan(text.frame.maxX, frame.minX, "\(language): side by side, not stacked")
				XCTAssertEqual(button.layer?.borderWidth, 1, "\(language): \(command): bordered button")
				XCTAssertEqual(button.layer?.cornerRadius, 6, language)
			}
			// A row with only a recovery command says that is what it copies.
			let recoveryOnly = try XCTUnwrap(Self.copyButton(in: host.hosting, rowID: "recovery.\(installation.id)"), language)
			XCTAssertEqual(recoveryOnly.title, language == "en" ? "Copy recovery command" : "复制修复命令")
			XCTAssertEqual(recoveryOnly.accessibilityLabel(), recoveryOnly.title, language)
		}
	}

	// MARK: Nothing on the page is "selected"

	/// SwiftUI gives a `checkmark…` symbol the selected trait, and a combined row
	/// or a disclosure merges it: a passed check, a passed row with a failure to
	/// disclose and the folded row all reported themselves selected.
	func testNoHealthElementReportsItselfSelected() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let checks: [[String: Any]] = [
			["name": "state_permissions", "status": "ok"], ["name": "database", "status": "ok"],
			// Passed, yet with a failed update to disclose.
			["name": "price_freshness", "status": "ok", "reason": "price_update_failed", "count": 18,
			 "age_basis": "online_confirmation", "last_update_outcome": "failed", "last_update_at": "2026-08-12T11:30:00Z",
			 "resource": "price_catalog", "action_kind": "update_prices", "recovery_command": "agentdeck price update"],
		]
		let health: [String: Any] = ["available": true, "status": "healthy", "healthy": true, "problems": 0, "warnings": 0, "errors": 0, "checks": checks]
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health))))
		await model.coordinator.refresh()
		model.showsHealthDetail = true
		let passed = model.healthDetail.listSections.folded
		XCTAssertEqual(passed.count, 2)
		let fold = t(DesktopCopy.healthPassed, Int64(passed.count))
		let host = try await openHealth(model, title: "HealthAX-selected")
		defer { host.close() }

		XCTAssertEqual(host.nodes.filter { $0.role == Self.triangle }.map(\.selected), [false, false],
			"the passed row with a failure, and the fold")
		let triangle = try XCTUnwrap(host.node(role: Self.triangle, label: fold))
		XCTAssertEqual(AXProbe.press(triangle.object), true)
		try await host.settle()
		for row in passed {
			let nodes = host.nodes.filter { $0.label.contains(row.name) || $0.value.contains(row.name) }
			XCTAssertFalse(nodes.isEmpty, "\(row.name) is on the page")
			XCTAssertTrue(nodes.allSatisfy { $0.selected == false }, "\(row.name): \(nodes.map(\.selected))")
		}
		XCTAssertEqual(host.nodes.filter { $0.selected == true }.map { $0.label + $0.value }, [], "nothing here is a selection")
	}

	// MARK: The system accessibility API (what VoiceOver and other clients call)

	func testHostedWindowsHoldTheProcessAccessibilitySettingUntilTheLastClose() {
		let original = TestAccessibilityTree.isEnhanced
		defer { TestAccessibilityTree.setEnhanced(original) }
		let size = NSSize(width: 120, height: 40)
		for initiallyEnhanced in [false, true] {
			TestAccessibilityTree.setEnhanced(initiallyEnhanced)
			let first = HostedWindow(rootView: AnyView(Text("First")), size: size, title: "HealthAX-first", orderFront: false)
			let second = HostedWindow(rootView: AnyView(Text("Second")), size: size, title: "HealthAX-second", orderFront: false)
			XCTAssertTrue(TestAccessibilityTree.isEnhanced)
			first.close()
			first.close()
			XCTAssertTrue(TestAccessibilityTree.isEnhanced, "Closing the first window must leave the second enhanced")
			second.close()
			XCTAssertEqual(TestAccessibilityTree.isEnhanced, initiallyEnhanced)
		}
	}

	/// The row draws no icon, so its spoken element has to carry the state in words.
	func testRowWithoutDisclosureSpeaksItsStatusWord() async throws {
		for language in Self.languages {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let row = HealthCheckRow(id: "row", name: t(DesktopCopy.healthExtensions), status: t(DesktopCopy.healthStatusWarning),
				severity: .warning, recovery: nil, code: nil, count: nil, supportedCount: nil, cause: nil, recoveryProse: nil)
			XCTAssertFalse(row.hasDisclosure)
			let host = HostedWindow(rootView: AnyView(HealthCheckRowView(row: row).frame(width: 396)),
				size: NSSize(width: 420, height: 80), title: "HealthAX-status-\(language)")
			defer { host.close() }
			try await host.settle()
			XCTAssertTrue(host.nodes.contains { node in
				let spoken = node.label + " " + node.value
				return spoken.contains(row.name) && spoken.contains(row.status)
			}, "\(language): \(host.nodes.map { "\($0.role) \($0.label) \($0.value)" })")
		}
	}

	func testSystemAccessibilityAPISeesAXPressOnBothDisclosures() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let model = await makeHealthModel()
		let passed = model.healthDetail.listSections.folded
		let fold = t(DesktopCopy.healthPassed, Int64(passed.count))
		let installation = try row(model, "installation")
		let price = try row(model, "price_freshness")
		let host = try await openHealth(model, title: "HealthAX-system")
		defer { host.close() }

		let (status, nodes) = AXProbe.systemNodes(windowTitle: host.title)
		try XCTSkipUnless(status == .success, "the system accessibility API is unavailable in this session (\(status.rawValue))")
		for label in [fold, installation.accessibilityText(expanded: true)] {
			let triangles = nodes.filter { $0.role == Self.triangle && $0.label == label }
			XCTAssertEqual(triangles.count, 1, "exactly one triangle labelled \(label)")
			let triangle = try XCTUnwrap(triangles.first)
			XCTAssertTrue(triangle.actions.contains("AXPress"), "\(label): AXActionNames=\(triangle.actions)")
			// The whole row is the target (the style's plain button), not just a small native triangle.
			XCTAssertGreaterThan(triangle.size.width, 300, "\(label): hit target width in a 420 pt window")
		}

		// Both copy buttons are their own AXButtons with AXPress, next to the triangles.
		for label in [t(DesktopCopy.healthCopyRecovery), try XCTUnwrap(price.actionLabel)] {
			let buttons = nodes.filter { $0.role == "AXButton" && $0.label == label }
			XCTAssertEqual(buttons.count, 1, "exactly one button labelled \(label)")
			XCTAssertTrue(buttons.first?.actions.contains("AXPress") == true, "\(label): AXActionNames=\(buttons.first?.actions ?? [])")
		}
		XCTAssertEqual(nodes.filter { $0.role == Self.triangle }.count, 3, "one triangle per disclosure, no wrapper nodes")

		// A client's AXPress through the system API toggles the fold.
		let foldTriangle = try XCTUnwrap(nodes.first { $0.role == Self.triangle && $0.label == fold })
		XCTAssertEqual(AXUIElementPerformAction(foldTriangle.element, kAXPressAction as CFString), .success)
		try await host.settle()
		XCTAssertTrue(passed.allSatisfy { host.shows($0.name) })
		let reopened = AXProbe.systemNodes(windowTitle: host.title).nodes
		XCTAssertEqual(reopened.first { $0.role == Self.triangle && $0.label == fold }?.value, "1")
		let foldAgain = try XCTUnwrap(reopened.first { $0.role == Self.triangle && $0.label == fold })
		XCTAssertEqual(AXUIElementPerformAction(foldAgain.element, kAXPressAction as CFString), .success)
		try await host.settle()
		XCTAssertTrue(passed.allSatisfy { !host.shows($0.name) })

		// ... and so does AXPress on a recovery row: its command and copy button go away.
		let rowTriangle = try XCTUnwrap(reopened.first { $0.role == Self.triangle && $0.label == installation.accessibilityText(expanded: true) })
		XCTAssertEqual(AXUIElementPerformAction(rowTriangle.element, kAXPressAction as CFString), .success)
		try await host.settle()
		XCTAssertEqual(host.node(role: Self.triangle, label: installation.accessibilityText(expanded: false))?.value, "0")
		XCTAssertFalse(host.shows(try XCTUnwrap(installation.recovery)))
	}
}

/// The rhythm cards' disclosures, under the same contract as the health page's.
/// A button wrapped in an accessibility representation gave a triangle without
/// `AXPress`; these read the real tree of the hosted block and drive it only
/// through accessibility actions.
@MainActor
final class RhythmDisclosureAccessibilityTests: XCTestCase {
	private var savedLocale: String?

	override func setUp() async throws {
		savedLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
	}

	override func tearDown() async throws {
		if let savedLocale { setenv("AGENTDECK_TEST_LOCALE", savedLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
	}

	private static let triangle = "AXDisclosureTriangle"

	private struct Card {
		let id: String
		let title: String
		/// A cell of the card's chart, spoken only while the card is open.
		let cell: String
	}

	private func makeBlockModel() async throws -> (model: MenuBarViewModel, cards: [Card]) {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let cards = [
			Card(id: "rhythm.hour-of-week", title: t(DesktopCopy.rhythmHourOfWeek), cell: try XCTUnwrap(model.rhythmBlock.cells.first).accessibilityLabel),
			Card(id: "rhythm.calendar", title: t(DesktopCopy.calendarTitle), cell: try XCTUnwrap(model.rhythmBlock.calendar.first).label),
		]
		return (model, cards)
	}

	private func open(_ model: MenuBarViewModel, title: String) async throws -> HostedWindow {
		let view = RhythmBlockView(block: model.rhythmBlock, expansion: { id in
			Binding(get: { model.sectionIsExpanded(id) }, set: { model.setSection(id, expanded: $0) })
		}).frame(width: 420, height: 640, alignment: .top)
		let host = HostedWindow(rootView: AnyView(view), size: NSSize(width: 420, height: 640), title: title)
		do {
			try await host.settle()
			return host
		} catch {
			host.close()
			throw error
		}
	}

	func testEachCardTriangleIsPressableAndMirrorsItsChart() async throws {
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let (model, cards) = try await makeBlockModel()
			let host = try await open(model, title: "RhythmAX-\(language)")
			defer { host.close() }

			for card in cards {
				let other = try XCTUnwrap(cards.first { $0.id != card.id })
				let opened = try XCTUnwrap(host.node(role: Self.triangle, label: card.title), "\(language): \(card.title) is a disclosure triangle")
				XCTAssertEqual(opened.value, "1", "\(language) \(card.id)")
				XCTAssertGreaterThan(opened.frame.width, 300, "\(language) \(card.id): the whole row is the target")
				XCTAssertGreaterThanOrEqual(opened.frame.height, 24, "\(language) \(card.id): the row keeps its target height")
				XCTAssertTrue(host.shows(card.cell), "\(language) \(card.id): the chart is in the tree while open")

				XCTAssertEqual(AXProbe.press(opened.object), true, "\(language) \(card.id): accessibilityPerformPress()")
				try await host.settle()
				let closed = try XCTUnwrap(host.node(role: Self.triangle, label: card.title), "\(language) \(card.id)")
				XCTAssertEqual(closed.value, "0", "\(language) \(card.id): AXValue follows the press")
				XCTAssertFalse(model.sectionIsExpanded(card.id), "\(language) \(card.id): the press reaches the section state")
				XCTAssertFalse(host.shows(card.cell), "\(language) \(card.id): the chart leaves the tree")
				XCTAssertTrue(host.shows(other.cell), "\(language) \(card.id): the other card is untouched")

				XCTAssertEqual(AXProbe.press(closed.object), true, "\(language) \(card.id): and it opens again")
				try await host.settle()
				XCTAssertEqual(host.node(role: Self.triangle, label: card.title)?.value, "1", "\(language) \(card.id)")
				XCTAssertTrue(host.shows(card.cell), "\(language) \(card.id)")
			}
		}
	}

	/// The system API VoiceOver uses; skipped where it is unavailable, the
	/// in-process press above does not depend on it.
	func testSystemAccessibilityAPISeesAXPressOnTheRhythmDisclosures() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let (model, cards) = try await makeBlockModel()
		let host = try await open(model, title: "RhythmAX-system")
		defer { host.close() }

		let (status, nodes) = AXProbe.systemNodes(windowTitle: host.title)
		try XCTSkipUnless(status == .success, "the system accessibility API is unavailable in this session (\(status.rawValue))")
		XCTAssertEqual(nodes.filter { $0.role == Self.triangle }.count, cards.count, "one triangle per card, no wrapper nodes")
		for card in cards {
			let triangles = nodes.filter { $0.role == Self.triangle && $0.label == card.title }
			XCTAssertEqual(triangles.count, 1, "exactly one triangle labelled \(card.title)")
			let triangle = try XCTUnwrap(triangles.first)
			XCTAssertTrue(triangle.actions.contains("AXPress"), "\(card.title): AXActionNames=\(triangle.actions)")
		}

		let first = try XCTUnwrap(nodes.first { $0.role == Self.triangle && $0.label == cards[0].title })
		XCTAssertEqual(AXUIElementPerformAction(first.element, kAXPressAction as CFString), .success)
		try await host.settle()
		XCTAssertFalse(host.shows(cards[0].cell))
		XCTAssertFalse(model.sectionIsExpanded(cards[0].id))
	}
}

// MARK: - Hosting and accessibility helpers

struct AXNode {
	let path: String
	let object: NSObject
	let role: String
	let label: String
	let value: String
	/// In screen coordinates.
	let frame: NSRect
	/// `isAccessibilitySelected`, or nil for an object that does not answer it.
	let selected: Bool?
}

struct SystemAXNode {
	let element: AXUIElement
	let size: CGSize
	let role: String
	let label: String
	let value: String
	let actions: [String]
}

/// SwiftUI can leave a hosting view's tree empty until an AX query triggers it.
@MainActor
enum TestAccessibilityTree {
	private static let getter = Selector(("accessibilityEnhancedUserInterfaceAttribute"))
	private static let setter = Selector(("accessibilitySetEnhancedUserInterfaceAttribute:"))
	private static var users = 0
	private static var originalValue = false

	static var isEnhanced: Bool {
		let app = NSApplication.shared
		guard app.responds(to: getter) else {
			XCTFail("NSApp does not expose AXEnhancedUserInterface")
			return false
		}
		return (app.perform(getter)?.takeUnretainedValue() as? NSNumber)?.boolValue == true
	}

	static func setEnhanced(_ value: Bool) {
		let app = NSApplication.shared
		guard app.responds(to: setter) else {
			XCTFail("NSApp does not accept AXEnhancedUserInterface")
			return
		}
		app.perform(setter, with: NSNumber(value: value))
	}

	static func acquire() {
		if users == 0 {
			originalValue = isEnhanced
			if !originalValue { setEnhanced(true) }
		}
		users += 1
	}

	static func release() {
		users -= 1
		if users == 0, isEnhanced != originalValue { setEnhanced(originalValue) }
	}
}

@MainActor
final class HostedWindow {
	let window: NSWindow
	let hosting: NSHostingView<AnyView>
	let title: String
	private var isClosed = false

	init(rootView: AnyView, size: NSSize, title: String, orderFront: Bool = true) {
		TestAccessibilityTree.acquire()
		self.title = title
		hosting = NSHostingView(rootView: rootView)
		hosting.frame = NSRect(origin: .zero, size: size)
		window = NSWindow(contentRect: NSRect(origin: .zero, size: size), styleMask: [.titled, .closable], backing: .buffered, defer: false)
		window.title = title
		window.isReleasedWhenClosed = false
		window.contentView = hosting
		if orderFront { window.orderFrontRegardless() }
	}

	func settle() async throws {
		for _ in 0..<5 {
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			await Task.yield()
			try await Task.sleep(for: .milliseconds(30))
		}
	}

	func close() {
		guard !isClosed else { return }
		isClosed = true
		window.orderOut(nil)
		window.close()
		TestAccessibilityTree.release()
	}

	var nodes: [AXNode] {
		XCTAssertTrue(TestAccessibilityTree.isEnhanced, "Enable AXEnhancedUserInterface before traversing the hosting view")
		return AXProbe.collect(from: hosting)
	}

	func node(role: String, label: String) -> AXNode? {
		nodes.first { $0.role == role && $0.label == label }
	}

	/// Whether any element of the tree speaks `text` as its label or value.
	func shows(_ text: String) -> Bool {
		nodes.contains { $0.label.contains(text) || $0.value.contains(text) }
	}
}

@MainActor
enum AXProbe {
	private static func object(_ obj: NSObject, _ selector: String) -> AnyObject? {
		let sel = Selector((selector))
		guard obj.responds(to: sel), let imp = obj.method(for: sel) else { return nil }
		typealias Fn = @convention(c) (NSObject, Selector) -> AnyObject?
		return unsafeBitCast(imp, to: Fn.self)(obj, sel)
	}

	private static func text(_ value: AnyObject?) -> String {
		switch value {
		case let string as String: string
		case let attributed as NSAttributedString: attributed.string
		case let number as NSNumber: number.stringValue
		case nil: ""
		default: String(describing: value!)
		}
	}

	/// `accessibilityPerformPress()`: true only when the element really handles AXPress.
	static func press(_ obj: NSObject) -> Bool? {
		let sel = #selector(NSAccessibilityProtocol.accessibilityPerformPress)
		guard obj.responds(to: sel), let imp = obj.method(for: sel) else { return nil }
		typealias Fn = @convention(c) (NSObject, Selector) -> ObjCBool
		return unsafeBitCast(imp, to: Fn.self)(obj, sel).boolValue
	}

	private static func frame(_ obj: NSObject) -> NSRect {
		let sel = Selector(("accessibilityFrame"))
		guard obj.responds(to: sel), let imp = obj.method(for: sel) else { return .zero }
		typealias Fn = @convention(c) (NSObject, Selector) -> NSRect
		return unsafeBitCast(imp, to: Fn.self)(obj, sel)
	}

	/// SwiftUI's elements answer AXSelected through this getter alone.
	private static func selected(_ obj: NSObject) -> Bool? {
		guard obj.responds(to: Selector(("isAccessibilitySelected"))) else { return nil }
		return (obj.value(forKey: "accessibilitySelected") as? NSNumber)?.boolValue
	}

	static func collect(from root: NSObject, path: String = "0", depth: Int = 0) -> [AXNode] {
		guard depth < 24 else { return [] }
		let node = AXNode(
			path: path, object: root,
			role: text(object(root, "accessibilityRole")),
			label: text(object(root, "accessibilityLabel")),
			value: text(object(root, "accessibilityValue")),
			frame: frame(root),
			selected: selected(root)
		)
		let children = (object(root, "accessibilityChildren") as? [Any]) ?? []
		return [node] + children.enumerated().flatMap { index, child in
			(child as? NSObject).map { collect(from: $0, path: "\(path)/\(index)", depth: depth + 1) } ?? []
		}
	}

	/// The system API, against this process only: what VoiceOver sees.
	static func systemNodes(windowTitle: String) -> (status: AXError, nodes: [SystemAXNode]) {
		func string(_ element: AXUIElement, _ attribute: String) -> String {
			var value: CFTypeRef?
			guard AXUIElementCopyAttributeValue(element, attribute as CFString, &value) == .success, let value else { return "" }
			return (value as? String) ?? (value as? NSNumber)?.stringValue ?? ""
		}
		let app = AXUIElementCreateApplication(getpid())
		var windows: CFTypeRef?
		let status = AXUIElementCopyAttributeValue(app, kAXWindowsAttribute as CFString, &windows)
		guard status == .success, let windows = windows as? [AXUIElement] else { return (status, []) }
		guard let window = windows.first(where: { string($0, kAXTitleAttribute) == windowTitle }) else { return (.noValue, []) }
		var out = [SystemAXNode]()
		func walk(_ element: AXUIElement, depth: Int) {
			guard depth < 24 else { return }
			var names: CFArray?
			let actions = (AXUIElementCopyActionNames(element, &names) == .success ? names as? [String] : nil) ?? []
			var size = CGSize.zero
			var sizeValue: CFTypeRef?
			if AXUIElementCopyAttributeValue(element, kAXSizeAttribute as CFString, &sizeValue) == .success, let sizeValue {
				AXValueGetValue(sizeValue as! AXValue, .cgSize, &size)
			}
			out.append(SystemAXNode(element: element, size: size, role: string(element, kAXRoleAttribute), label: string(element, kAXDescriptionAttribute),
				value: string(element, kAXValueAttribute), actions: actions))
			var children: CFTypeRef?
			if AXUIElementCopyAttributeValue(element, kAXChildrenAttribute as CFString, &children) == .success, let children = children as? [AXUIElement] {
				for child in children { walk(child, depth: depth + 1) }
			}
		}
		walk(window, depth: 0)
		return (.success, out)
	}
}
