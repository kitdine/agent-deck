import AppKit
import SwiftUI
import Vision
import XCTest
@testable import AgentDeck
@_spi(DesktopApp) @testable import AgentDeckShared

/// Keep the production flag encoder. Only the transport is replaced, so a
/// manual/legacy mix-up cannot hide behind a Boolean mock.
actor RefreshEntryProcess: EmbeddedHelperProcess {
	private(set) var commands: [[String]] = []

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		if arguments == ["desktop", "state-location", "--format", "json"] {
			let location: [String: Any] = ["installed": false, "state_root": try XCTUnwrap(environment["HOME"]) + "/state"]
			return HelperProcessOutput(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
				"schema_version": 1, "command": "desktop.state-location", "partial": false, "data": location,
			]))
		}
		commands.append(arguments)
		return HelperProcessOutput(exitStatus: 0, stdout: Data(#"{"data":{"gate_reasons":{},"alerts":[]}}"#.utf8))
	}

	nonisolated func runner() throws -> EmbeddedHelperRunner {
		let home = try XCTUnwrap(ProcessInfo.processInfo.environment["AGENTDECK_TEST_HOME"])
		return EmbeddedHelperRunner(appBundleURL: Bundle.main.bundleURL, process: self, environment: ["HOME": home],
			ownershipSession: NativeOwnershipSession(accountHome: { URL(fileURLWithPath: home) }))
	}

	enum Request: String, Sendable {
		case periodic = ""
		case legacy = "--legacy-manual"
		case explicit = "--manual"
	}

	private static let read = ["--format", "json", "desktop", "quota-snapshot", "--request-id"]

	/// Every read asks under a request ID of its own. A missing, malformed or
	/// repeated ID stays in place, so the comparison reports it.
	private static func namingFreshRequests(_ commands: [[String]]) -> [[String]] {
		var seen: Set<UUID> = []
		return commands.map { command in
			guard Array(command.dropLast()) == read, let id = command.last.flatMap(UUID.init(uuidString:)),
				seen.insert(id).inserted
			else { return command }
			return read + ["fresh"]
		}
	}

	/// What one button press sends, as `namedCommands` shows it.
	static let buttonCommands: [[String]] = [["--format", "json", "desktop", "quota-refresh", "--manual"], RefreshEntryProcess.read + ["fresh"]]
	var namedCommands: [[String]] { Self.namingFreshRequests(commands) }

	/// The native harness supplies a separately built agentdeck_acceptance
	/// peer. Never launch the app's product helper against an account home.
	/// The hosted route of scripts/test-macos-app.sh makes a longer suffix.
	static func nativeFixtureRoot() throws -> URL {
		let root = try XCTUnwrap(ProcessInfo.processInfo.environment["AGENTDECK_NATIVE_FIXTURE_ROOT"],
			"Supply the isolated acceptance helper built by scripts/test-macos-app.sh")
		let base = URL(fileURLWithPath: root, isDirectory: true)
		guard root.wholeMatch(of: #//private/tmp/agentdeck-macos-xctest\.[A-Za-z0-9]{6,8}/#) != nil,
			try base.resourceValues(forKeys: [.isSymbolicLinkKey]).isSymbolicLink == false
		else { throw HelperExecutionError.launchFailed }
		return base
	}

	func check(_ expected: [Request], file: StaticString = #filePath, line: UInt = #line) async throws {
		let observed = commands
		let refresh = ["--format", "json", "desktop", "quota-refresh"]
		let expectedCommands = expected.flatMap { [refresh + ($0 == .periodic ? [] : [$0.rawValue]), Self.read + ["fresh"]] }
		// A UI action may have enqueued its refresh on the main actor just
		// before this check. Include commands arriving during peer replay.
		defer { XCTAssertEqual(Self.namingFreshRequests(commands), expectedCommands, file: file, line: line) }
		guard Self.namingFreshRequests(observed) == expectedCommands, !observed.isEmpty else { return }

		let base = try Self.nativeFixtureRoot()
		let helper = base.appendingPathComponent("AgentDeck.app/Contents/Helpers/agentdeck")
		let home = base.appendingPathComponent(UUID().uuidString, isDirectory: true)
		let fm = FileManager.default
		try fm.createDirectory(at: home, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
		defer { try? fm.removeItem(at: home) }
		for path in ["bin", "account", ".claude", ".gemini/antigravity-cli"] {
			try fm.createDirectory(at: home.appendingPathComponent(path), withIntermediateDirectories: true)
		}
		for path in [".claude/settings.json", ".gemini/antigravity-cli/settings.json"] {
			try Data("{}".utf8).write(to: home.appendingPathComponent(path))
		}
		let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent()
		try fm.copyItem(at: repo.appendingPathComponent("internal/quota/testdata/antigravity/usage-1.5.26.json"),
			to: home.appendingPathComponent("usage.json"))
		let scripts = [
			"claude": #"""
			#!/bin/sh
			printf '%s\n' "$*" >> "$HOME/claude.log"
			case "$*" in
			'auth status --json') echo '{"loggedIn":false}' ;;
			'-p /usage') echo 'Current session: 80% used · resets Sep 9 at 1:50am (America/Los_Angeles)' ;;
			*) exit 19 ;;
			esac
			"""#,
			"agy": #"""
			#!/bin/sh
			printf '%s\n' "$*" >> "$HOME/agy.log"
			case "$*" in
			--version) echo '1.5.26' ;;
			'usage --json') /bin/cat "$HOME/usage.json" ;;
			*) exit 19 ;;
			esac
			"""#,
		]
		for (name, script) in scripts {
			let path = home.appendingPathComponent("bin/" + name)
			try Data(script.utf8).write(to: path)
			try fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: path.path)
		}
		let environment = ["HOME": home.path, "PATH": home.appendingPathComponent("bin").path,
			"AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": home.appendingPathComponent("account").path]
		func execute(_ args: [String]) async throws {
			let output = try await FoundationEmbeddedHelperProcess().run(executableURL: helper,
				arguments: ["--state-dir", home.appendingPathComponent("state").path] + args,
				environment: environment, timeout: .seconds(15))
			XCTAssertEqual(output.exitStatus, 0, "\(args)", file: file, line: line)
		}
		try await execute(["--format", "json", "provider", "use", "official", "--client", "claude", "--no-shell-setup"])
		let settings = ["--format", "json", "desktop", "quota-settings", "--clients", "claude,antigravity", "--reading"]
		try await execute(settings + ["on"])
		for name in scripts.keys { try Data().write(to: home.appendingPathComponent(name + ".log")) }
		func checkCalls(_ claude: [String], _ agy: [String]) throws {
			for (client, wanted) in [("claude", claude), ("agy", agy)] {
				let log = home.appendingPathComponent(client + ".log")
				let calls = try String(contentsOf: log, encoding: .utf8).split(separator: "\n").map(String.init)
				print("Refresh entry client \(client) calls \(calls)")
				XCTAssertEqual(calls, wanted, client, file: file, line: line)
				try Data().write(to: log)
			}
		}
		var agyDue = true
		for (index, request) in expected.enumerated() {
			try await execute(observed[index * 2])
			try await execute(observed[index * 2 + 1])
			let claude = request != .periodic || index == 0 ? ["auth status --json", "-p /usage"] : []
			var agy: [String] = []
			if request == .explicit || (request == .periodic && agyDue) {
				if agyDue { agy.append("--version") }
				agy.append("usage --json")
				agyDue = false
			}
			try checkCalls(claude, agy)
		}
		try await execute(settings + ["off"])
		try await execute(refresh + ["--manual"])
		try checkCalls([], [])
		print("Refresh entry replay \(file):\(line) \(expected.map(\.rawValue))")
	}
}

private actor ChromeQuotaModeRecorder: DesktopQuotaRefreshing {
	private(set) var modes: [String] = []

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		modes.append(manual ? "legacy" : "periodic")
		return []
	}

	func refreshExplicitQuota() async -> [DesktopQuotaAlertV1] {
		modes.append("explicit")
		return []
	}

	func acknowledgeQuotaAlerts(ids: [String]) async {}
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? { nil }
}

private actor RefreshWidgetPublicationGate: WidgetSessionScopeReading {
	let entered: XCTestExpectation
	let release: AsyncStream<Void>
	private var didEnter = false

	init(entered: XCTestExpectation, release: AsyncStream<Void>) {
		self.entered = entered
		self.release = release
	}

	func widgetSessionScopeView(
		_ selection: DesktopSessionScopeSelectionV1, generationID: String?, asOf: String
	) async throws -> DesktopSessionScopeViewV1 {
		if !didEnter {
			didEnter = true
			entered.fulfill()
			for await _ in release { break }
		}
		throw HelperExecutionError.malformedOutput
	}
}

private final class ClientFilterBoundsCapture: @unchecked Sendable {
	private let lock = NSLock()
	private var stored: [String: CGRect] = [:]
	func update(_ frames: [String: CGRect]) { lock.withLock { stored = frames } }
	var frames: [String: CGRect] { lock.withLock { stored } }
}

@MainActor
final class MenuBarChromeTests: XCTestCase {
	private static var retainedFocusWindows = [NSWindow]()
	func testRequestPricingSpecimenRendersAt420InBothLanguages() async throws {
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let fixtures = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("desktop/fixtures/v1")
		let data = try Data(contentsOf: fixtures.appendingPathComponent("snapshot-complete.json"))
		var envelope = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
		var snapshot = try XCTUnwrap(envelope["data"] as? [String: Any])
		snapshot["pricing"] = try JSONSerialization.jsonObject(with: Data(contentsOf: fixtures.appendingPathComponent("pricing-display.json")))
		envelope["data"] = snapshot
		let update = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: envelope))
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(update)))
		await model.coordinator.refresh()
		model.selectPanel(.usage)
		let cases = [
			("all", "today", PanelMoney.Status.exact, "$3.51"), ("all", "7d", .partial, "≈$1.66"),
			("claude", "7d", .none, "—"), ("claude", "30d", .none, "—"), ("claude", "today", .exact, "$0.00"),
		]
		for locale in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", locale, 1)
			let width = 420
			for (client, period, status, amount) in cases {
				model.selectedClient = client
				model.selectedPeriod = period
				XCTAssertEqual(model.hero.amount.status, status, "\(client) \(period)")
				XCTAssertEqual(model.hero.amount.text, amount, "\(client) \(period)")
				// Only an amount that is not exact has something to explain.
				XCTAssertEqual(model.hero.hint.isEmpty, status == .exact, "\(client) \(period)")
				XCTAssertEqual(model.clientTabs.first { $0.id == client }?.value, amount)
				if period == "7d" && client == "all" {
					XCTAssertEqual(model.usagePanel.peakID, "2026-08-13")
					XCTAssertEqual(model.usagePanel.chips.first?.value.hasPrefix("≈"), true, "a peak of known amounts is not exact")
					let diagnostics = AttributionPanelView(panel: model.attributionPanel)
						.padding(MenuBarGeometry.padding).background(DesktopVisualTheme.background)
					let png = try renderedViewPNG(diagnostics, size: NSSize(width: CGFloat(width), height: 640))
					XCTAssertGreaterThan(png.count, 3_000)
					add(renderingAttachment(png, named: "Pricing diagnostics \(width) \(locale)"))
				}
				let surface = MenuBarSurfaceView(model: model, height: MenuBarGeometry.maximumHeight)
				let png = try renderedViewPNG(surface, size: NSSize(width: CGFloat(width), height: 760))
				XCTAssertGreaterThan(png.count, 3_000)
				add(renderingAttachment(png, named: "Pricing \(client) \(period) \(width) \(locale)"))
			}
		}
	}

	func testPricingIdentityHoverRetainsAmountAndExplainsGroupsAndOnlyTheirRemainder() async throws {
		let previous = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previous { setenv("AGENTDECK_TEST_LOCALE", previous, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let fixtures = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("desktop/fixtures/v1")
		let base = try Data(contentsOf: fixtures.appendingPathComponent("snapshot-complete.json"))
		let pricing = try Data(contentsOf: fixtures.appendingPathComponent("pricing-display.json"))
		var envelope = try XCTUnwrap(JSONSerialization.jsonObject(with: base) as? [String: Any])
		var snapshot = try XCTUnwrap(envelope["data"] as? [String: Any])
		var projection = try XCTUnwrap(JSONSerialization.jsonObject(with: pricing) as? [String: Any])
		var scopes = try XCTUnwrap(projection["scopes"] as? [[String: Any]])
		let all = try XCTUnwrap(scopes.firstIndex { $0["client"] as? String == "all" })
		var periods = try XCTUnwrap(scopes[all]["periods"] as? [[String: Any]])
		let index = try XCTUnwrap(periods.firstIndex { $0["period"] as? String == "7d" })
		let pricingTemplate = try XCTUnwrap(periods[index]["pricing"] as? [String: Any])
		periods[index]["models"] = [[
			"key": "split-alias", "client": "codex", "tokens": 42000, "calls": 4, "pricing": pricingTemplate,
			"unpriced_reasons": ["model_mapping_unproven", "model_unresolved"],
			"mappings": [
				["evidence_class": "scoped_vendor_identity", "resolved_model": "late-model", "rule_id": "later",
				 "effective_from": "2027-01-02T09:00:00Z", "scope": ["endpoint": "official", "include_channels": ["api_key"]],
				 "from_date": "2027-01-02", "until_date": "2027-01-08", "calls": 2, "priced_calls": 1, "rate_missing_calls": 1],
				["evidence_class": "scoped_vendor_identity", "resolved_model": "gpt-5.4", "rule_id": "earlier",
				 "effective_from": "2027-01-02T00:00:00Z", "scope": ["endpoint": "official", "include_channels": ["api_key"]],
				 "from_date": "2027-01-02", "until_date": "2027-01-02", "calls": 1, "priced_calls": 1, "rate_missing_calls": 0],
			],
			"unmapped_unpriced_calls": 1, "unmapped_reasons": ["model_mapping_unproven"],
		]]
		periods[index]["pricing"] = pricingTemplate.merging(["reasons": ["model_mapping_unproven", "model_experimental"]]) { _, new in new }
		scopes[all]["periods"] = periods
		projection["scopes"] = scopes
		snapshot["pricing"] = projection
		envelope["data"] = snapshot
		let update = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: envelope))
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(update)))
		await model.coordinator.refresh()
		model.selectedClient = "all"
		model.selectedPeriod = "7d"
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let row = try XCTUnwrap(model.attributionPanel.models.first { $0.name.contains("split-alias") })
			XCTAssertEqual(row.value, "≈$1.66")
			// PanelRowModel includes the row title before the amount and explanations.
			XCTAssertEqual(row.hint.count, 7)
			let english = language == "en"
			XCTAssertEqual(row.hint.dropFirst().first, english ? "Amount ≈$1.66 · 100%" : "金额 ≈$1.66 · 100%")
			XCTAssertEqual(row.hint.dropFirst(2).first, english ? "1 call priced as gpt-5.4" : "1 次按 gpt-5.4 计价")
			XCTAssertEqual(row.hint.dropFirst(4).first, english ? "2 calls confirmed as late-model: 1 priced, 1 without a catalog price"
				: "2 次确认为 late-model：1 次已计价，1 次目录中没有它的价格")
			XCTAssertEqual(row.hint.last, english ? "No source confirms the model for the other calls" : "其余调用的实际模型没有来源确认")
			XCTAssertTrue(model.hero.hint.contains(english ? "Model not confirmed" : "实际模型未经确认"))
			XCTAssertTrue(model.hero.hint.contains(english ? "Experimental model" : "实验模型"))
		}
	}

	func testEmptyRequestPricingPeriodShowsZeroInMenuBar() async throws {
		let fixtures = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("desktop/fixtures/v1")
		let data = try Data(contentsOf: fixtures.appendingPathComponent("snapshot-complete.json"))
		var envelope = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
		var snapshot = try XCTUnwrap(envelope["data"] as? [String: Any])
		var usage = try XCTUnwrap(snapshot["usage"] as? [String: Any])
		var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
		var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
		let all = try XCTUnwrap(scopes.firstIndex { $0["client"] as? String == "all" })
		var periods = try XCTUnwrap(scopes[all]["periods"] as? [String: Any])
		var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
		let today = try XCTUnwrap(items.firstIndex { $0["period"] as? String == "today" })
		var totals = try XCTUnwrap(items[today]["totals"] as? [String: Any])
		for key in ["events", "tokens", "sessions", "unpriced_components"] { totals[key] = 0 }
		for key in ["provider_cost", "known_provider_cost"] { totals[key] = "0.000000000" }
		totals["pricing_complete"] = true
		items[today]["totals"] = totals
		periods["items"] = items
		scopes[all]["periods"] = periods
		var hourly = try XCTUnwrap(scopes[all]["hourly"] as? [String: Any])
		let existingHours = try XCTUnwrap(hourly["items"] as? [[String: Any]])
		let emptyValue = try XCTUnwrap(existingHours.compactMap { $0["value"] as? [String: Any] }
			.first { $0["events"] as? Int == 0 && $0["tokens"] as? Int == 0 })
		XCTAssertLessThan(existingHours.count, 24)
		hourly["items"] = existingHours.map { item in
			var emptyHour = item
			emptyHour["value"] = emptyValue
			return emptyHour
		}
		scopes[all]["hourly"] = hourly
		presentation["scopes"] = scopes
		usage["presentation"] = presentation
		snapshot["usage"] = usage
		let emptyPricing: [String: Any] = [
			"version": 1, "rule_set": "empty-fixture", "reasons": [String](),
			"api_equivalent": [
				"currency": "USD", "status": "complete", "amount": "0.000000000", "known_amount": "0.000000000",
			],
		]
		let singlePeriod: [String: Any] = [
			"period": "today", "pricing": emptyPricing, "models": [String](), "tiers": [String](), "quality": [String](),
		]
		let emptyScope: [String: Any] = [
			"client": "all", "periods": [singlePeriod], "daily": [String](), "hourly": [String](),
		]
		snapshot["pricing"] = ["version": 1, "valid_until": "2026-08-14T00:00:00Z", "scopes": [emptyScope]]
		envelope["data"] = snapshot

		let update = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: envelope))
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(update)))
		await model.coordinator.refresh()
		model.selectedClient = "all"
		model.selectedPeriod = "today"
		XCTAssertEqual(model.hero.amount, .zero)
		XCTAssertEqual(model.hero.amount.text, "$0.00")
		XCTAssertTrue(model.hero.hint.isEmpty)
		XCTAssertEqual(model.usagePanel.buckets.count, 24)
		XCTAssertTrue(model.usagePanel.buckets.allSatisfy { $0.events == 0 && $0.cost == "$0.00" })
		XCTAssertNil(model.usagePanel.peakID)
	}

	func testStandaloneReloadIncludesEveryWidgetKind() {
		XCTAssertEqual(AgentDeckMain.widgetKinds, [
			"com.kitdine.agentdeck.widget.magnitude",
			"com.kitdine.agentdeck.widget.composition",
			"com.kitdine.agentdeck.widget.trust",
			"com.kitdine.agentdeck.widget.rhythm",
			"com.kitdine.agentdeck.widget.quota",
			"com.kitdine.agentdeck.widget.clientComparison",
		])
	}

	func testScanProgressRendersAt420PointsInBothLanguages() async throws {
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let width = 420
			let host = StubDesktopHost(behavior: .suspendedEnvelope(WireFixture.envelope()))
			let model = await makeModel(host: host)
			let refresh = Task { await model.coordinator.refresh() }
			while host.refreshCount == 0 || model.coordinator.scanProgress?.stage != .importing {
				await Task.yield()
			}
			XCTAssertEqual(model.scanProgressStageText, t(DesktopCopy.scanImporting))
			XCTAssertNotNil(model.scanProgressCounts)
			let view = MenuBarSurfaceView(model: model).environment(\.dynamicTypeSize, .accessibility3)
			let hosting = NSHostingView(rootView: view)
			hosting.frame = NSRect(x: 0, y: 0, width: CGFloat(width), height: 760)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			XCTAssertLessThanOrEqual(hosting.fittingSize.width, CGFloat(width) + 1)
			let png = try renderedViewPNG(hosting)
			XCTAssertGreaterThan(png.count, 4_000)
			add(renderingAttachment(png, named: "Scan progress — \(language) — \(width) — accessibility3"))
			host.resume()
			await refresh.value
		}
	}

	func testRefreshFailureAndFirstUseRenderAt420PointsInBothLanguagesAndThemes() async throws {
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for (language, scheme) in [("en", ColorScheme.light), ("zh-Hans", .dark)] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let width = 420
			let retainedHost = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
			let retained = await makeModel(host: retainedHost)
			await retained.coordinator.refresh()
			retainedHost.behavior = .failure(HelperExecutionError.timedOut)
			await retained.coordinator.refresh()
			let first = await makeModel(host: StubDesktopHost(behavior: .failure(HelperExecutionError.timedOut)))
			await first.coordinator.refresh()

			for (name, model) in [("retained", retained), ("first", first)] {
				let view = MenuBarSurfaceView(model: model).preferredColorScheme(scheme)
				let hosting = NSHostingView(rootView: view)
				hosting.frame = NSRect(x: 0, y: 0, width: CGFloat(width), height: 760)
				hosting.layoutSubtreeIfNeeded()
				hosting.displayIfNeeded()
				XCTAssertLessThanOrEqual(hosting.fittingSize.width, CGFloat(width) + 1)
				let png = try renderedViewPNG(hosting)
				XCTAssertGreaterThan(png.count, 4_000)
				add(renderingAttachment(png, named: "Refresh \(name) — \(language) — \(width)"))
			}
		}
	}

	func testRefreshControlIdentitySurvivesErrorRunningSuccessAndFailure() async throws {
		let host = StubDesktopHost(behavior: .failure(HelperExecutionError.timedOut))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		let capture = RefreshControlIdentityCapture()
		let view = RefreshControlIdentityProbe(
			content: MenuBarSurfaceView(model: model),
			capture: capture
		)
		let hosting = NSHostingView(rootView: view)
		hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 760)
		let window = NSWindow(contentRect: hosting.frame, styleMask: [.titled], backing: .buffered, defer: false)
		let container = NSView(frame: hosting.frame)
		container.addSubview(hosting)
		let otherButton = NSButton(title: "Other", target: nil, action: nil)
		otherButton.frame = NSRect(x: 0, y: 0, width: 80, height: 24)
		container.addSubview(otherButton)
		window.contentView = container
		window.makeKeyAndOrderFront(nil)
		Self.retainedFocusWindows.append(window)
		defer { window.orderOut(nil) }

		func renderState() throws -> UUID {
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			RunLoop.current.run(until: Date().addingTimeInterval(0.02))
			hosting.layoutSubtreeIfNeeded()
			return try XCTUnwrap(capture.identity)
		}

		_ = try renderState()
		let button = try XCTUnwrap(findRefreshButton(in: hosting))
		XCTAssertTrue(button.keyEquivalent.isEmpty)
		XCTAssertTrue(window.makeFirstResponder(button))
		XCTAssertTrue(window.firstResponder === button, "Retry must receive actual AppKit first-responder focus")
		let errorIdentity = try renderState()
		host.behavior = .suspendedEnvelope(WireFixture.envelope())
		let success = Task { await model.coordinator.refresh() }
		while host.refreshCount < 2 { await Task.yield() }
		XCTAssertEqual(model.refreshActionState, .running)
		let runningIdentity = try renderState()
		XCTAssertEqual(runningIdentity, errorIdentity)
		XCTAssertTrue(findRefreshButton(in: hosting) === button, "running must keep the same native control")
		host.resume()
		await success.value
		XCTAssertEqual(model.refreshActionState, .succeeded)
		let successIdentity = try renderState()
		XCTAssertEqual(successIdentity, errorIdentity)
		XCTAssertTrue(window.firstResponder === button, "focus must return when the control becomes enabled after success")
		XCTAssertTrue(window.makeFirstResponder(otherButton))
		model.selectedPanel = .usage
		_ = try renderState()
		XCTAssertTrue(window.firstResponder === otherButton, "an unrelated enabled-state update must not consume a stale restore request")
		XCTAssertTrue(window.makeFirstResponder(button))

		host.behavior = .suspendedFailure(HelperExecutionError.timedOut)
		let failure = Task { await model.coordinator.refresh() }
		while host.refreshCount < 3 { await Task.yield() }
		XCTAssertEqual(model.refreshActionState, .running)
		XCTAssertEqual(try renderState(), errorIdentity)
		host.resume()
		await failure.value
		XCTAssertEqual(model.refreshActionState, .failed)
		let failureIdentity = try renderState()
		XCTAssertEqual(failureIdentity, errorIdentity)
		XCTAssertTrue(window.firstResponder === button, "focus must remain on Retry after failure")
	}

	/// The panel tab bar is a tab list: at any moment exactly the presented tab
	/// reports AXSelected, whatever its symbol or position. Read from the
	/// accessibility elements the hosting view actually exposes, not from model
	/// state, because the defect lived in how SwiftUI bridged the button.
	func testPanelTabsReportExactlyThePresentedTabAsAccessibilitySelected() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let tabs = model.panelTabs
		XCTAssertTrue(tabs.map(\.id).contains(.attribution), "the fixture must offer the attribution tab")
		XCTAssertGreaterThanOrEqual(tabs.count, 4)
		let width = 420
		for presented in tabs.map(\.id) {
			model.selectPanel(presented)
			XCTAssertEqual(model.presentedPanel, presented)
			let hosting = NSHostingView(rootView: MenuBarSurfaceView(model: model, height: MenuBarGeometry.maximumHeight))
			hosting.frame = NSRect(x: 0, y: 0, width: CGFloat(width), height: MenuBarGeometry.maximumHeight)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			let selected = panelTabAccessibilitySelection(hosting, labels: model.panelTabs.map(\.accessibilityLabel))
			let expected = Dictionary(uniqueKeysWithValues: model.panelTabs.map { ($0.accessibilityLabel, $0.id == presented) })
			XCTAssertEqual(selected, expected, "width \(width), presented \(presented)")
			XCTAssertEqual(selected.values.filter { $0 }.count, 1, "width \(width), presented \(presented)")
		}
	}

	/// AXSelected of every button whose label is a panel tab's, keyed by label.
	/// A label that matches more than one button is reported as a failure.
	private func panelTabAccessibilitySelection(_ view: NSView, labels: [String]) -> [String: Bool] {
		TestAccessibilityTree.acquire()
		defer { TestAccessibilityTree.release() }
		var found: [String: [Bool]] = [:]
		func walk(_ element: Any, depth: Int) {
			guard depth < 40, let object = element as? NSObject else { return }
			let role = object.responds(to: #selector(NSAccessibilityProtocol.accessibilityRole))
				? object.perform(#selector(NSAccessibilityProtocol.accessibilityRole))?.takeUnretainedValue() as? String : nil
			let label = object.responds(to: #selector(NSAccessibilityProtocol.accessibilityLabel))
				? object.perform(#selector(NSAccessibilityProtocol.accessibilityLabel))?.takeUnretainedValue() as? String : nil
			if role == NSAccessibility.Role.button.rawValue, let label, labels.contains(label) {
				// SwiftUI's elements answer AXSelected through `isAccessibilitySelected`
				// alone (not `accessibilityAttributeValue`), and are not visible to
				// Swift as `NSAccessibilityProtocol`, so read the getter by key.
				// The ObjC getter selector is `isAccessibilitySelected` (the property
				// is declared `getter=isAccessibilitySelected`); KVC key
				// `accessibilitySelected` resolves to it through the `is<Key>` pattern.
				// Check the selector first so a bridge change fails this test with a
				// targeted message instead of an undefined-key exception from KVC.
				if object.responds(to: Selector(("isAccessibilitySelected"))) {
					if let value = object.value(forKey: "accessibilitySelected") as? NSNumber {
						found[label, default: []].append(value.boolValue)
					} else {
						XCTFail("the accessibility button labelled \(label) returned a non-NSNumber isAccessibilitySelected value")
					}
				} else {
					XCTFail("the accessibility button labelled \(label) does not respond to isAccessibilitySelected")
				}
			}
			if object.responds(to: #selector(NSAccessibilityProtocol.accessibilityChildren)),
				let children = object.perform(#selector(NSAccessibilityProtocol.accessibilityChildren))?.takeUnretainedValue() as? [Any] {
				for child in children { walk(child, depth: depth + 1) }
			}
		}
		walk(view, depth: 0)
		XCTAssertEqual(Set(found.keys), Set(labels), "every panel tab must be exposed as an accessibility button")
		for (label, values) in found where values.count != 1 {
			XCTFail("\(values.count) accessibility buttons are labelled \(label)")
		}
		return found.compactMapValues(\.first)
	}

	private func findRefreshButton(in view: NSView) -> NSButton? {
		if let button = view as? NSButton,
			button.identifier?.rawValue.hasPrefix("menubar.refresh.") == true
		{
			return button
		}
		for child in view.subviews {
			if let result = findRefreshButton(in: child) { return result }
		}
		return nil
	}

	func testPeriodicChecksShareCadenceAndOrdinaryRequestsCannotCreateButtonAuthority() async throws {
		let process = RefreshEntryProcess()
		let host = StubDesktopHost(behavior: .suspendedEnvelope(WireFixture.envelope()))
		let suite = "AgentDeck.RefreshEntry.\(UUID().uuidString)"
		let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
		defer { defaults.removePersistentDomain(forName: suite) }
		let preferences = DesktopPreferences(defaults: defaults, registrar: StubLoginItemRegistrar())
		preferences.quotaProbeEnabled = false
		let model = await makeModel(host: host, preferences: preferences, quotaRefresher: try process.runner())
		let coordinator = model.coordinator
		let driver = DesktopRefreshPeriodicDriver(coordinator: coordinator)
		let startup = Task { await coordinator.requestFullRefresh(trigger: .startup) }
		let deadline = ContinuousClock.now + .seconds(10)
		while host.refreshCount == 0 {
			guard ContinuousClock.now < deadline else { throw HelperExecutionError.timedOut }
			await Task.yield()
		}
		host.behavior = .envelope(WireFixture.envelope())
		// The snapshot is suspended after its quota phase. Enqueue all joiners
		// before releasing it, including repeated requests from the same source.
		let triggers: [DesktopFullRefreshTrigger] = [.wake, .sourceChange, .manual, .keyboardRefresh, .providerSwitch, .manual]
		let entered = expectation(description: "all ordinary callers entered the main-actor coordinator")
		entered.expectedFulfillmentCount = triggers.count
		let requests = triggers.map { trigger in
			Task {
				entered.fulfill()
				await coordinator.requestFullRefresh(trigger: trigger)
			}
		}
		await fulfillment(of: [entered], timeout: 10)
		host.resume()
		await startup.value
		for request in requests { await request.value }
		XCTAssertEqual(host.refreshCount, 2)
		let beforeTicks = await process.commands
		var elapsed = Duration.zero
		var checks: [Duration] = []
		await driver.runQuotaSchedule(sleep: { interval in
			guard checks.count < 2 else { throw CancellationError() }
			if checks.count == 1 {
				// Observe the disabled tick before a second tick could join its work.
				XCTAssertFalse(driver.hasActiveQuotaRequest)
				await driver.waitForQuotaIdle()
				let afterDisabled = await process.commands
				XCTAssertEqual(afterDisabled, beforeTicks)
				preferences.quotaProbeEnabled = true
			}
			elapsed += interval
		}, preferences: {
			checks.append(elapsed)
			return preferences
		})
		XCTAssertEqual(checks, [.seconds(30), .seconds(60)])
		await driver.waitForQuotaIdle()
		XCTAssertEqual(host.refreshCount, 2, "the 30-second quota check must not scan")
		// The queued round asks once for each of its two sources.
		try await process.check([.periodic, .legacy, .periodic, .periodic])
	}

	func testKeyboardAndNativeRefreshActionsKeepTheirQuotaAuthorityOnRetry() async throws {
		let process = RefreshEntryProcess()
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host, quotaRefresher: try process.runner())
		await model.coordinator.requestFullRefresh(trigger: .startup)
		let popover = try ProviderSwitchPopoverTests.Fixture(model: model)
		defer { popover.close() }
		try popover.show()
		let button = try XCTUnwrap(findRefreshButton(in: popover.hosting))
		let window = try XCTUnwrap(button.window)
		func clickPointer() throws {
			let point = button.convert(NSPoint(x: button.bounds.midX, y: button.bounds.midY), to: nil)
			func event(_ type: NSEvent.EventType) throws -> NSEvent {
				try XCTUnwrap(NSEvent.mouseEvent(with: type, location: point, modifierFlags: [],
					timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
					context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
			}
			let down = try event(.leftMouseDown)
			NSApp.postEvent(try event(.leftMouseUp), atStart: true)
			button.mouseDown(with: down)
		}
		func activate(failing: Bool, _ action: () throws -> Void) async throws {
			let before = host.refreshCount
			host.behavior = failing ? .failure(HelperExecutionError.timedOut) : .envelope(WireFixture.envelope())
			try action()
			let deadline = ContinuousClock.now + .seconds(10)
			while host.refreshCount == before || model.isRefreshing || !button.isEnabled {
				guard ContinuousClock.now < deadline else { throw HelperExecutionError.timedOut }
				await Task.yield()
			}
			popover.hosting.layoutSubtreeIfNeeded()
			XCTAssertEqual(host.refreshCount, before + 1)
			XCTAssertTrue(findRefreshButton(in: popover.hosting) === button)
			XCTAssertEqual(button.title.trimmingCharacters(in: .whitespaces), failing ? t(DesktopCopy.retry) : "")
		}

		let menu = try XCTUnwrap(NSApp.mainMenu?.items.first?.submenu)
		let shortcut = try XCTUnwrap(menu.items.first { $0.keyEquivalent == "r" })
		XCTAssertEqual(shortcut.keyEquivalentModifierMask, .command)
		let action = try XCTUnwrap(shortcut.action)
		XCTAssertEqual(action, NSSelectorFromString("keyboardRefresh"))
		XCTAssertTrue(shortcut.target is MenuBarViewModel)
		try await activate(failing: false) {
			XCTAssertTrue(NSApp.sendAction(action, to: model, from: shortcut))
		}
		try await activate(failing: true) { button.performClick(nil) }
		try await activate(failing: false) { button.performClick(nil) }
		try await activate(failing: true, clickPointer)
		try await activate(failing: false, clickPointer)
		try await process.check([.periodic, .legacy, .legacy, .legacy, .explicit, .explicit])
	}

	func testNativeRefreshButtonSeparatesGenericActionFromAccessibilityPress() async throws {
		let quota = ChromeQuotaModeRecorder()
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host, quotaRefresher: quota)
		await model.coordinator.refresh(manualQuota: false)
		let hosting = NSHostingView(rootView: MenuBarSurfaceView(model: model))
		hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 760)
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		let button = try XCTUnwrap(findRefreshButton(in: hosting))
		func waitForModes(_ count: Int) async -> [String] {
			let deadline = ContinuousClock.now.advanced(by: .seconds(5))
			while ContinuousClock.now < deadline {
				let modes = await quota.modes
				if modes.count >= count, !model.isRefreshing, button.isEnabled { return modes }
				try? await Task.sleep(for: .milliseconds(10))
			}
			return await quota.modes
		}

		button.performClick(nil)
		let afterClick = await waitForModes(2)
		XCTAssertEqual(afterClick, ["periodic", "legacy"])
		hosting.layoutSubtreeIfNeeded()
		XCTAssertTrue(button.accessibilityPerformPress())
		_ = button.accessibilityPerformPress()
		let afterPress = await waitForModes(3)
		XCTAssertEqual(afterPress, ["periodic", "legacy", "explicit"])
	}

	func testRefreshButtonDispatchesAgainWhileWidgetPublicationIsPending() async throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
		addTeardownBlock { try? FileManager.default.removeItem(at: directory) }
		let publicationEntered = expectation(description: "the first Widget publication is waiting for its session summary")
		let (release, releasePublication) = AsyncStream<Void>.makeStream()
		let reader = RefreshWidgetPublicationGate(entered: publicationEntered, release: release)
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let process = RefreshEntryProcess()
		let runner = EmbeddedHelperRunner(appBundleURL: Bundle.main.bundleURL, process: process,
			environment: ["HOME": directory.path], ownershipSession: NativeOwnershipSession(accountHome: { directory }))
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let coordinator = DesktopRefreshCoordinator(host: host, quotaRefresher: runner, snapshotStore: store,
			widgetSessionScopeCollector: WidgetSessionScopeBatchCollector(reader: reader))
		let model = MenuBarViewModel(coordinator: coordinator,
			switchController: SwitchController(transport: StubSwitchTransport(), refreshCoordinator: coordinator),
			preferences: DesktopPreferences(defaults: isolatedDefaults(), registrar: StubLoginItemRegistrar()))
		defer {
			coordinator.stopAppWork()
			releasePublication.finish()
		}
		let finished = expectation(description: "both button refreshes finished publishing")
		coordinator.setFullAttemptTerminalHandler {
			if host.refreshCount >= 2 { finished.fulfill() }
		}
		let commandsPerPress = RefreshEntryProcess.buttonCommands

		model.refreshFromButton()
		await fulfillment(of: [publicationEntered], timeout: 5)
		XCTAssertEqual(model.refreshActionState, .succeeded)
		XCTAssertFalse(model.isRefreshing)
		XCTAssertEqual(coordinator.widgetPublication, .neverPublished)
		let firstCommands = await process.namedCommands
		XCTAssertEqual(firstCommands, commandsPerPress)

		let secondDate = "2026-08-13T10:01:00Z"
		host.behavior = .envelope(WireFixture.envelope(generatedAt: secondDate))
		model.refreshFromButton()
		// The second quota request must go out while the first publication is still held.
		let manualCommand = commandsPerPress[0]
		let deadline = ContinuousClock.now + .seconds(5)
		while await process.commands.filter({ $0 == manualCommand }).count < 2, ContinuousClock.now < deadline { await Task.yield() }
		let commandsBeforeRelease = await process.commands
		XCTAssertEqual(commandsBeforeRelease.filter { $0 == manualCommand }.count, 2)
		releasePublication.finish()
		await fulfillment(of: [finished], timeout: 5)

		let commands = await process.namedCommands
		XCTAssertEqual(commands, commandsPerPress + commandsPerPress)
		XCTAssertEqual(host.refreshCount, 2)
		XCTAssertEqual(try store.read().generatedAt, secondDate)
	}

	func testRefreshButtonStillRejectsRepeatPressesBeforeStartAndWhileRunning() async {
		let quota = ChromeQuotaModeRecorder()
		let envelope = WireFixture.envelope()
		let host = StubDesktopHost(behavior: .suspendedEnvelope(envelope))
		let model = await makeModel(host: host, quotaRefresher: quota)
		defer {
			host.resume()
			model.coordinator.stopAppWork()
		}
		let finished = expectation(description: "the refresh loop drained")
		model.coordinator.setFullAttemptTerminalHandler { finished.fulfill() }

		model.refreshFromButton()
		model.refreshFromButton()
		let deadline = ContinuousClock.now + .seconds(5)
		while host.refreshCount == 0, ContinuousClock.now < deadline { await Task.yield() }
		guard host.refreshCount == 1 else { return XCTFail("the first refresh did not reach the suspended host") }
		XCTAssertTrue(model.isRefreshing)
		model.refreshFromButton()
		await Task.yield()
		XCTAssertTrue(model.isRefreshing)
		host.behavior = .envelope(envelope)
		host.resume()
		await fulfillment(of: [finished], timeout: 5)

		let modes = await quota.modes
		XCTAssertEqual(modes, ["explicit"])
		XCTAssertEqual(host.refreshCount, 1)
	}

	func testFixedHeightPopoverPinsHeaderToTheTopEdge() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let controller = NSHostingController(rootView: MenuBarSurfaceView(model: model, height: 760))
		controller.view.frame = NSRect(x: 0, y: 0, width: 420, height: 760)
		controller.view.layoutSubtreeIfNeeded()
		controller.view.displayIfNeeded()
		let button = try XCTUnwrap(findRefreshButton(in: controller.view))
		let frame = controller.view.convert(button.bounds, from: button)
		XCTAssertLessThan(frame.minY, 40, "the header was displaced away from the top edge: \(frame)")
		XCTAssertLessThanOrEqual(frame.height, MenuBarGeometry.rowMinimumHeight + 1, "the header absorbed the popover's spare height: \(frame)")
		XCTAssertLessThanOrEqual(frame.width, 96, "the refresh control expanded across the header instead of hugging its icon and title: \(frame)")
	}

	func testQuotaPanelKeepsTheSharedClientHeroAndPeriodContext() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		model.selectedPanel = .quota
		let capture = SharedUsageContextPresenceCapture()
		let view = SharedUsageContextPresenceProbe(
			content: MenuBarSurfaceView(model: model, height: 760),
			capture: capture
		)
		let controller = NSHostingController(rootView: view)
		controller.view.frame = NSRect(x: 0, y: 0, width: 420, height: 760)
		controller.view.layoutSubtreeIfNeeded()
		controller.view.displayIfNeeded()
		for _ in 0..<10 {
			await Task.yield()
			controller.view.layoutSubtreeIfNeeded()
		}
		XCTAssertTrue(capture.isPresent, "quota must retain the prototype's shared client, hero, and period context above the panel switcher")
	}

	func testMenuBarPopoverActivationClearsInitialResponderAcrossQuotaInsertion() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host)
		model.selectedPanel = .quota
		let hosting = NSHostingView(rootView: MenuBarSurfaceView(model: model, height: 760))
		hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 760)
		let container = NSView(frame: hosting.frame)
		container.addSubview(hosting)
		let sentinel = NSButton(title: "Initial responder", target: nil, action: nil)
		sentinel.frame = NSRect(x: 0, y: 0, width: 120, height: 24)
		container.addSubview(sentinel)
		let window = NSWindow(contentRect: hosting.frame, styleMask: [.titled], backing: .buffered, defer: false)
		window.contentView = container
		window.makeKeyAndOrderFront(nil)
		Self.retainedFocusWindows.append(window)

		XCTAssertTrue(window.makeFirstResponder(sentinel))
		MenuBarItemController.activatePopoverWindow(window)
		XCTAssertTrue(window.firstResponder === window)

		await model.coordinator.refresh()
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		XCTAssertTrue(window.firstResponder === window, "inserting quota rows after refresh must not claim initial focus")
		XCTAssertTrue(window.childWindows?.filter(\.isVisible).isEmpty ?? true)
	}

	func testInitialPopoverPreparationWaitsForDataAndRunsOnce() async throws {
		let host = StubDesktopHost(behavior: .suspendedEnvelope(WireFixture.envelope()))
		let model = await makeModel(host: host)
		let controller = MenuBarItemController(model: model, openSettings: {})
		XCTAssertFalse(controller.isInitialPresentationPrepared)
		let refresh = Task { await model.coordinator.refresh() }
		while host.refreshCount == 0 { await Task.yield() }
		XCTAssertEqual(model.surface, .loadingSurface)
		XCTAssertFalse(controller.isInitialPresentationPrepared)
		host.resume()
		await refresh.value
		let clock = ContinuousClock()
		let deadline = clock.now.advanced(by: .seconds(2))
		while !controller.isInitialPresentationPrepared, clock.now < deadline {
			try await Task.sleep(for: .milliseconds(10))
		}
		XCTAssertTrue(controller.isInitialPresentationPrepared)
		host.behavior = .envelope(WireFixture.envelope())
		await model.coordinator.refresh()
		await Task.yield()
		XCTAssertEqual(controller.presentationPreparationCount, 1)
		XCTAssertFalse(controller.popoverIsShown)
	}

	func testInitialPopoverPreparationDoesNotShowAWindowOrMoveFocus() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let controller = MenuBarItemController(model: model, openSettings: {})
		XCTAssertNil(controller.presentationPreparationWindow)
		let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 120, height: 40),
			styleMask: [.titled], backing: .buffered, defer: false)
		let sentinel = NSButton(title: "Keep focus", target: nil, action: nil)
		window.contentView = sentinel
		window.makeKeyAndOrderFront(nil)
		Self.retainedFocusWindows.append(window)
		XCTAssertTrue(window.makeFirstResponder(sentinel))
		let keyWindowBefore = NSApp.keyWindow
		await model.coordinator.refresh()
		let clock = ContinuousClock()
		let deadline = clock.now.advanced(by: .seconds(2))
		while !controller.isInitialPresentationPrepared, clock.now < deadline {
			try await Task.sleep(for: .milliseconds(10))
		}
		XCTAssertTrue(controller.isInitialPresentationPrepared)
		XCTAssertFalse(controller.popoverIsShown)
		XCTAssertTrue(window.firstResponder === sentinel)
		XCTAssertTrue(NSApp.keyWindow === keyWindowBefore)
		XCTAssertEqual(controller.presentationPreparationCount, 1)
		// Status-bar scenes from other controllers can connect or retire during
		// the await. Inspect this controller's actual preparation window.
		let preparationWindow = try XCTUnwrap(controller.presentationPreparationWindow)
		XCTAssertFalse(preparationWindow.isVisible)
		XCTAssertFalse(preparationWindow.isKeyWindow)
		XCTAssertFalse(preparationWindow.contentView?.subviews.isEmpty ?? true,
			"the unchanged hosting hierarchy must be attached before first presentation")
		XCTAssertEqual(model.selectedClient, "all")
		XCTAssertEqual(model.selectedPeriod, "today")
		XCTAssertEqual(model.selectedPanel, .quota)
	}

	func testWindowWarmUpRunsOnceWithoutShowingAWindowOrMovingFocus() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let controller = MenuBarItemController(model: model, openSettings: {})
		controller.warmsWindowAfterPreparation = true
		let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 120, height: 40),
			styleMask: [.titled], backing: .buffered, defer: false)
		let sentinel = NSButton(title: "Keep focus", target: nil, action: nil)
		window.contentView = sentinel
		window.makeKeyAndOrderFront(nil)
		Self.retainedFocusWindows.append(window)
		XCTAssertTrue(window.makeFirstResponder(sentinel))
		let visibleWindowNumbers = Self.visibleContentWindowNumbers()
		let keyBefore = NSApp.keyWindow
		await model.coordinator.refresh()
		let clock = ContinuousClock()
		let deadline = clock.now.advanced(by: .seconds(5))
		while !controller.isWindowWarmed, clock.now < deadline {
			try await Task.sleep(for: .milliseconds(10))
		}
		XCTAssertTrue(controller.isWindowWarmed)
		XCTAssertFalse(controller.popoverIsShown)
		XCTAssertTrue(NSApp.keyWindow === keyBefore, "the warm-up must give the key window back")
		XCTAssertTrue(window.firstResponder === sentinel)
		XCTAssertEqual(Self.visibleContentWindowNumbers(), visibleWindowNumbers)
		XCTAssertEqual(controller.presentationPreparationCount, 1)
	}

	// Window frames measured on a 1792x1120 display while a full-screen space hid
	// the menu bar: the item's window waits 32 pt above the screen, and before the
	// item is placed it is parked just below the screen.
	func testRevealedItemFrameIsTheItemsPlaceInTheMenuBar() {
		typealias Screen = MenuBarItemController.ItemScreen
		let frame = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let lower = Screen(id: 1, frame: frame, visibleFrame: frame)
		let upperFrame = NSRect(x: -200, y: 1120, width: 2560, height: 1440)
		let upper = Screen(id: 2, frame: upperFrame, visibleFrame: upperFrame)
		let sideFrame = NSRect(x: 1792, y: 75.5, width: 1280, height: 800)
		let side = Screen(id: 3, frame: sideFrame, visibleFrame: sideFrame)
		let hidden = NSRect(x: 635, y: 1152, width: 68, height: 30)
		let expected = NSRect(x: 635, y: 1090, width: 68, height: 30)
		let visible = MenuBarItemController.itemPlacement(expected, isVisible: true, screens: [lower, upper])
		XCTAssertEqual(visible?.isRevealed, true)
		XCTAssertEqual(visible?.frame, expected)
		for lastRevealed in [nil, visible] {
			let placement = MenuBarItemController.itemPlacement(hidden, isVisible: true, screenID: upper.id,
				screens: [upper, lower], lastRevealed: lastRevealed)
			XCTAssertEqual(placement?.isRevealed, false, "the hidden rectangle is inside the upper display")
			XCTAssertEqual(placement?.screen.id, lower.id)
			XCTAssertEqual(placement?.frame, expected)
		}
		let realUpper = NSRect(x: 635, y: 2536, width: 68, height: 24)
		let upperPlacement = MenuBarItemController.itemPlacement(realUpper, isVisible: true, screenID: upper.id,
			screens: [lower, upper], lastRevealed: visible)
		XCTAssertEqual(upperPlacement?.isRevealed, true)
		XCTAssertEqual(upperPlacement?.screen.id, upper.id, "the item can really move to the upper display")
		let realSide = NSRect(x: 1820.5, y: 851, width: 40, height: 24)
		let sidePlacement = MenuBarItemController.itemPlacement(realSide, isVisible: true, screens: [lower, side])
		XCTAssertEqual(sidePlacement?.isRevealed, true, "logical-point rounding across different display scales")
		XCTAssertEqual(sidePlacement?.screen.id, side.id)
		let boundary = NSRect(x: 1785.5, y: 907.5, width: 32, height: 24)
		let sideHidden = MenuBarItemController.itemPlacement(boundary, isVisible: false, screens: [lower, side])
		XCTAssertEqual(sideHidden?.frame, NSRect(x: 1792, y: 851.5, width: 32, height: 24))
		let pastRightEdge = NSRect(x: sideFrame.maxX - 5, y: lower.frame.maxY + 32, width: 32, height: 24)
		let outside = MenuBarItemController.itemPlacement(pastRightEdge, isVisible: false, screens: [lower, side])
		XCTAssertEqual(outside?.screen.id, side.id, "the nearest menu bar also accounts for horizontal distance")
		XCTAssertEqual(outside?.frame.maxX, sideFrame.maxX)
		let parked = NSRect(x: 0, y: -30, width: 27, height: 30)
		XCTAssertEqual(MenuBarItemController.itemPlacement(parked, isVisible: false, screens: [lower])?.frame,
			NSRect(x: 0, y: 1090, width: 27, height: 30))
		XCTAssertEqual(MenuBarItemController.itemPlacement(parked, isVisible: false, screens: [lower],
			lastRevealed: visible)?.frame, expected, "the parking frame preserves the last revealed placement")
	}

	/// Only replace AppKit's registration endpoints. Exercise the production
	/// masks, handlers, observer tokens and monitor removal on every open.
	@MainActor
	private final class EventRecorder {
		let center = NotificationCenter()
		let workspace = NotificationCenter()
		var current: NSEvent?
		var pressed = false
		var local: [NSObject: (NSEvent.EventTypeMask, (NSEvent) -> NSEvent?)] = [:]
		var global: [NSObject: (NSEvent.EventTypeMask, (NSEvent) -> Void)] = [:]
		var removals = 0
		var events: MenuBarItemController.PopoverEvents {
			var result = MenuBarItemController.PopoverEvents()
			result.center = center
			result.workspace = workspace
			result.local = { mask, handler in
				let token = NSObject()
				self.local[token] = (mask, handler)
				return token
			}
			result.global = { mask, handler in
				let token = NSObject()
				self.global[token] = (mask, handler)
				return token
			}
			result.remove = { value in
				guard let token = value as? NSObject else { return XCTFail("unknown monitor") }
				let local = self.local.removeValue(forKey: token)
				let global = self.global.removeValue(forKey: token)
				XCTAssertNotEqual(local == nil, global == nil, "each monitor is removed exactly once")
				self.removals += 1
			}
			result.current = { self.current }
			result.leftPressed = { self.pressed }
			return result
		}
	}

	/// Stand in for AppKit presentation only. No system item, ordered window,
	/// application event queue or real global event monitor is needed.
	private final class HiddenPopover: NSPopover {
		var open = false
		var closes = 0
		override var isShown: Bool { open }
		override var contentSize: NSSize {
			get { size }
			set { size = newValue }
		}
		private var size = NSSize(width: MenuBarGeometry.width, height: MenuBarGeometry.maximumHeight)
		override func performClose(_ sender: Any?) {
			closes += 1
			guard open else { return }
			delegate?.popoverWillClose?(Notification(name: NSPopover.willCloseNotification, object: self))
			open = false
			delegate?.popoverDidClose?(Notification(name: NSPopover.didCloseNotification, object: self))
		}
	}

	private func hiddenWindow(_ rect: NSRect = NSRect(x: 50, y: 1090, width: 80, height: 30)) -> NSWindow {
		let window = StatusItemTestWindow(contentRect: rect, styleMask: .borderless, backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.setFrame(rect, display: false)
		return window
	}

	private func mouse(_ type: NSEvent.EventType, in window: NSWindow, time: TimeInterval = 1) throws -> NSEvent {
		let event = try XCTUnwrap(NSEvent.mouseEvent(with: type, location: NSPoint(x: 8, y: 8),
			modifierFlags: [], timestamp: time, windowNumber: window.windowNumber, context: nil,
			eventNumber: 17, clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
		XCTAssertTrue(event.window === window)
		return event
	}

	/// Scoped to the synchronous call in this serial XCTest host. No system
	/// input, status item or window ordering is required to exercise the getters.
	private final class EventFixture: NSObject {
		@objc class func heldButtons() -> UInt { 1 }
		@objc class func releasedButtons() -> UInt { 0 }
		@MainActor static var queuedExpiry: (@Sendable (Timer) -> Void)?
		@objc class func recordTimer(_ interval: TimeInterval, repeats: Bool,
			block: @escaping @Sendable (Timer) -> Void) -> Timer {
			if Thread.isMainThread, interval == 0.2, !repeats {
				MainActor.assumeIsolated { EventFixture.queuedExpiry = block }
			}
			let timer = Timer(timeInterval: interval, repeats: repeats, block: block)
			RunLoop.current.add(timer, forMode: .default)
			return timer
		}
	}

	private func withClassMethod(_ type: AnyClass, _ selector: Selector, replacedBy fixture: Selector,
		perform: () throws -> Void) throws {
		let original = try XCTUnwrap(class_getClassMethod(type, selector))
		let replacement = try XCTUnwrap(class_getClassMethod(EventFixture.self, fixture))
		let previous = method_setImplementation(original, method_getImplementation(replacement))
		defer { method_setImplementation(original, previous) }
		try perform()
	}

	func testDefaultPopoverEventEndpoints() throws {
		let events = MenuBarItemController.PopoverEvents()
		let downs: NSEvent.EventTypeMask = [.leftMouseDown, .rightMouseDown, .otherMouseDown]
		weak var retained: NSObject?
		autoreleasepool {
			let marker = NSObject()
			retained = marker
			let global = events.global(downs) { _ in _ = marker }
			let local = events.local(downs) { event in _ = marker; return event }
			XCTAssertNotNil(global)
			XCTAssertNotNil(local)
			if let global { events.remove(global) }
			if let local { events.remove(local) }
		}
		XCTAssertNil(retained, "removing both registrations releases their captured objects")

		// The event belongs only to this test process and is dequeued, never sent.
		let event = try XCTUnwrap(NSEvent.otherEvent(with: .applicationDefined, location: .zero,
			modifierFlags: [], timestamp: 1, windowNumber: 0, context: nil, subtype: 0, data1: 93, data2: 0))
		NSApp.postEvent(event, atStart: true)
		let current = try XCTUnwrap(NSApp.nextEvent(matching: .applicationDefined,
			until: Date(timeIntervalSinceNow: 0.2), inMode: .default, dequeue: true))
		XCTAssertEqual(current.data1, 93)
		XCTAssertTrue(events.current() === current)
		try withClassMethod(NSEvent.self, #selector(getter: NSEvent.pressedMouseButtons),
			replacedBy: #selector(EventFixture.heldButtons)) {
			XCTAssertTrue(events.leftPressed(), "the default reader must consult AppKit's left button bit")
		}
		try withClassMethod(NSEvent.self, #selector(getter: NSEvent.pressedMouseButtons),
			replacedBy: #selector(EventFixture.releasedButtons)) {
			XCTAssertFalse(events.leftPressed(), "the default reader must report release")
		}
	}

	func testPopoverToggleAndOpenRegistration() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let events = EventRecorder(), popover = HiddenPopover()
		let frame = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let screen = MenuBarItemController.ItemScreen(id: 1, frame: frame, visibleFrame: frame)
		let controller = MenuBarItemController(model: model, openSettings: {}, popover: popover,
			events: events.events, itemScreens: { [screen] })
		let item = hiddenWindow(), other = hiddenWindow()
		defer { item.close(); other.close() }
		let sender = try XCTUnwrap(item.contentView)
		var clicks: [Bool] = []
		for event in [try mouse(.leftMouseUp, in: item), try mouse(.leftMouseUp, in: other),
			try mouse(.leftMouseDown, in: item), nil] {
			MenuBarItemController.routeToggle(sender, event: event) { view, clicked in
				XCTAssertTrue(view === sender)
				clicks.append(clicked)
			}
		}
		XCTAssertEqual(clicks, [true, false, false, false])
		controller.trackShownPopover(from: sender)
		XCTAssertTrue(events.local.isEmpty && events.global.isEmpty)
		popover.open = true
		// Seed the same anchor that showAnchoredPopover records, using a
		// different window so skipping the real registration cannot pass.
		controller.trackPopover(item: other, anchoredTo: screen)
		controller.trackShownPopover(from: sender)
		XCTAssertEqual(events.removals, 2)
		XCTAssertEqual(events.local.count, 1)
		XCTAssertEqual(events.global.count, 1)
		let down = try mouse(.leftMouseDown, in: item)
		let local = try XCTUnwrap(events.local.values.first)
		XCTAssertTrue(local.1(down) === down)
		XCTAssertTrue(popover.isShown, "registration must use the sender's window and retain the anchor")
		controller.closePopover()
		popover.open = true
		controller.trackShownPopover(from: sender)
		XCTAssertTrue(events.local.isEmpty && events.global.isEmpty, "native opening keeps transient dismissal")
		controller.closePopover()
		XCTAssertFalse(item.isVisible || other.isVisible)
	}

	func testClearedClosingTimerRejectsQueuedExpiry() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let events = EventRecorder(), popover = HiddenPopover()
		let frame = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let screen = MenuBarItemController.ItemScreen(id: 1, frame: frame, visibleFrame: frame)
		let controller = MenuBarItemController(model: model, openSettings: {}, popover: popover,
			events: events.events, itemScreens: { [screen] })
		let item = hiddenWindow()
		defer { item.close(); EventFixture.queuedExpiry = nil }
		popover.open = true
		controller.trackPopover(item: item, anchoredTo: screen)
		events.current = try mouse(.leftMouseDown, in: item)
		events.pressed = true
		try withClassMethod(Timer.self, NSSelectorFromString("scheduledTimerWithTimeInterval:repeats:block:"),
			replacedBy: #selector(EventFixture.recordTimer(_:repeats:block:))) {
			controller.closePopover()
		}
		let queued = try XCTUnwrap(EventFixture.queuedExpiry)
		XCTAssertTrue(controller.closingClickExpiryIsPending)
		XCTAssertTrue(controller.consumeClosingClick(try mouse(.leftMouseUp, in: item, time: 2)))
		XCTAssertFalse(controller.closingClickExpiryIsPending, "clear must invalidate the outstanding timer")
		// Re-deliver the captured callback after cancellation. Even if another
		// press is now down, the expired gesture cannot start a new timer.
		queued(Timer(timeInterval: 1, repeats: false) { _ in })
		XCTAssertFalse(controller.closingClickExpiryIsPending, "a stale callback must not renew")
		XCTAssertTrue(events.local.isEmpty && events.global.isEmpty)
	}

	func testPopoverTrackingLifetimeAndDismissal() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let events = EventRecorder(), popover = HiddenPopover()
		let frame = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let screen = MenuBarItemController.ItemScreen(id: 1, frame: frame, visibleFrame: frame)
		let controller = MenuBarItemController(model: model, openSettings: {}, popover: popover,
			events: events.events, itemScreens: { [screen] })
		let item = hiddenWindow(), panel = hiddenWindow(), other = hiddenWindow(), child = hiddenWindow()
		panel.addChildWindow(child, ordered: .above)
		defer { panel.removeChildWindow(child); child.close(); item.close(); panel.close(); other.close() }
		XCTAssertTrue(child.parent === panel)
		XCTAssertFalse(child.isVisible)
		panel.contentView?.addSubview(try XCTUnwrap(popover.contentViewController?.view))
		let downs: NSEvent.EventTypeMask = [.leftMouseDown, .rightMouseDown, .otherMouseDown]
		for round in 1...3 {
			popover.open = true
			controller.trackPopover(item: item, anchoredTo: screen)
			XCTAssertEqual(events.local.count, 1)
			XCTAssertEqual(events.global.count, 1)
			let local = try XCTUnwrap(events.local.values.first)
			let global = try XCTUnwrap(events.global.values.first)
			XCTAssertEqual(local.0, downs)
			XCTAssertEqual(global.0, downs)
			for inside in [item, panel, child] {
				let down = try mouse(.leftMouseDown, in: inside)
				XCTAssertTrue(local.1(down) === down)
			}
			XCTAssertTrue(popover.isShown)
			switch round {
			case 1:
				global.1(try mouse(.otherMouseDown, in: other))
			case 2:
				let down = try mouse(.rightMouseDown, in: other)
				XCTAssertTrue(local.1(down) === down, "an outside click must reach its target")
			default:
				events.center.post(name: NSApplication.didResignActiveNotification, object: nil)
			}
			XCTAssertEqual(popover.closes, round)
			XCTAssertFalse(popover.isShown)
			XCTAssertEqual(events.local.count, 0)
			XCTAssertEqual(events.global.count, 0)
			XCTAssertEqual(events.removals, round * 2)
			events.center.post(name: NSApplication.didResignActiveNotification, object: nil)
			XCTAssertEqual(popover.closes, round, "the closed presentation must release its observers")
		}
		XCTAssertFalse(item.isVisible || panel.isVisible || other.isVisible)
	}

	/// Wait for a real default-mode run-loop deadline. A common-mode 30 Hz
	/// timer would get several opportunities to run even with no input.
	private func idleRunLoop(for duration: TimeInterval) async {
		await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
			let deadline = Timer(fire: Date(timeIntervalSinceNow: duration), interval: 0, repeats: false) { _ in continuation.resume() }
			RunLoop.main.add(deadline, forMode: .default)
		}
	}

	func testNativeFollowPreservesOpeningOffsetAcrossLayouts() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let events = EventRecorder(), popover = HiddenPopover()
		let tall = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let short = NSRect(x: -1280, y: -180, width: 1280, height: 720)
		let controller = MenuBarItemController(model: model, openSettings: {}, popover: popover,
			events: events.events, itemScreens: {
				[.init(id: 1, frame: tall, visibleFrame: tall), .init(id: 2, frame: short, visibleFrame: short)]
			})
		let item = hiddenWindow(), panel = hiddenWindow()
		defer { item.close(); panel.close() }
		panel.contentView?.addSubview(try XCTUnwrap(popover.contentViewController?.view))
		let initial = NSRect(x: 660, y: 1090, width: 68, height: 30)
		for offset: CGFloat in [4, -3, 1] {
			item.setFrame(initial, display: false)
			panel.setFrame(NSRect(x: 471, y: 304 + offset, width: 446, height: 786), display: false)
			popover.open = true
			controller.trackShownPopover(from: try XCTUnwrap(item.contentView))
			func follow(_ rect: NSRect, _ name: Notification.Name) {
				item.setFrame(rect, display: false)
				events.center.post(name: name, object: item)
				XCTAssertTrue(controller.shownPopoverWindow === panel)
			}
			let wider = NSRect(x: 660, y: 1090, width: 82, height: 30)
			follow(wider, NSWindow.didResizeNotification)
			XCTAssertEqual(panel.frame.midX, 701)
			XCTAssertEqual(panel.frame.maxY, 1090 + offset, "a wider amount must only change x")
			for _ in 0..<3 {
				let shifted = wider.offsetBy(dx: -14, dy: 0)
				follow(shifted.offsetBy(dx: 0, dy: 62), NSWindow.didMoveNotification)
				XCTAssertEqual(panel.frame.maxY, 1090 + offset, "ignore the offscreen status window")
				follow(shifted, NSWindow.didMoveNotification)
				XCTAssertEqual(panel.frame.midX, 687)
				XCTAssertEqual(panel.frame.maxY, 1090 + offset, "reveal must not accumulate an offset")
			}
			follow(NSRect(x: -840, y: 510, width: 82, height: 30), NSWindow.didChangeScreenNotification)
			XCTAssertEqual(panel.frame.height, 674)
			XCTAssertEqual(panel.frame.maxY, 510 + offset)
			XCTAssertGreaterThanOrEqual(panel.frame.minY, short.minY)
			// A taller menu consumes more than the standard margin together
			// with the frame decoration. The actual top limits content height.
			follow(NSRect(x: -840, y: 480, width: 82, height: 60), NSWindow.didResizeNotification)
			XCTAssertEqual(panel.frame.maxY, 480 + offset)
			XCTAssertEqual(panel.frame.minY, short.minY)
			XCTAssertEqual(popover.contentSize.height, 634 + offset)
			follow(initial, NSWindow.didChangeScreenNotification)
			XCTAssertEqual(panel.frame.height, 786)
			XCTAssertEqual(panel.frame.maxY, 1090 + offset)
			controller.closePopover()
		}
	}

	func testNativePopoverFollowsNotificationsAndResizesWithoutPolling() async throws {
		typealias Controller = MenuBarItemController
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let events = EventRecorder(), popover = HiddenPopover()
		let tall = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let short = NSRect(x: -1280, y: -180, width: 1280, height: 720)
		@MainActor final class DisplayState {
			var reads = 0
			var verticalInset: CGFloat = 0
		}
		let displays = DisplayState()
		let controller = Controller(model: model, openSettings: {}, popover: popover, events: events.events,
			itemScreens: {
				displays.reads += 1
				let visible = short.insetBy(dx: 0, dy: displays.verticalInset)
				return [.init(id: 1, frame: tall, visibleFrame: tall), .init(id: 2, frame: short, visibleFrame: visible)]
			})
		let item = hiddenWindow(), other = hiddenWindow()
		let panel = hiddenWindow(NSRect(x: 0, y: 304, width: 446, height: 786))
		defer { item.close(); panel.close(); other.close() }
		let hosting = try XCTUnwrap(popover.contentViewController as? NSHostingController<MenuBarSurfaceView>)
		panel.contentView?.addSubview(hosting.view)
		popover.open = true
		controller.trackPopover(item: item, anchoredTo: nil)
		XCTAssertTrue(events.local.isEmpty && events.global.isEmpty, "native transient dismissal stays with AppKit")
		events.center.post(name: NSWindow.didMoveNotification, object: other)
		events.center.post(name: NSApplication.didResignActiveNotification, object: nil)
		await idleRunLoop(for: 0.16)
		XCTAssertEqual(displays.reads, 0, "no idle positioning or unrelated window updates")
		XCTAssertEqual(popover.closes, 0)

		item.setFrame(NSRect(x: -140, y: 510, width: 80, height: 30), display: false)
		events.center.post(name: NSWindow.didChangeScreenNotification, object: item)
		XCTAssertEqual(displays.reads, 1)
		XCTAssertEqual(popover.contentSize.height, 648)
		XCTAssertEqual(hosting.rootView.height, 648)
		XCTAssertEqual(panel.frame, NSRect(x: -446, y: -164, width: 446, height: 674))
		XCTAssertGreaterThanOrEqual(panel.frame.minY, short.minY)
		XCTAssertEqual(panel.frame.maxY, item.frame.minY)

		displays.verticalInset = 60
		events.center.post(name: NSApplication.didChangeScreenParametersNotification, object: nil)
		XCTAssertEqual(popover.contentSize.height, 528)
		XCTAssertEqual(panel.frame.height, 554)
		XCTAssertEqual(panel.frame.maxY, 510)
		item.setFrameOrigin(NSPoint(x: -900, y: 572))
		events.center.post(name: NSWindow.didMoveNotification, object: item)
		XCTAssertEqual(panel.frame.midX, -860)
		XCTAssertEqual(panel.frame.maxY, 510, "a hidden native item stays on its own screen")
		item.setFrame(NSRect(x: -900, y: 572, width: 120, height: 30), display: false)
		events.center.post(name: NSWindow.didResizeNotification, object: item)
		XCTAssertEqual(panel.frame.midX, -840)
		item.setFrameOrigin(NSPoint(x: 800, y: 1090))
		events.workspace.post(name: NSWorkspace.activeSpaceDidChangeNotification, object: nil)
		XCTAssertEqual(displays.reads, 5)
		XCTAssertEqual(popover.contentSize.height, 760)
		XCTAssertEqual(hosting.rootView.height, 760)
		XCTAssertEqual(panel.frame, NSRect(x: 637, y: 304, width: 446, height: 786))
		XCTAssertTrue(controller.shownPopoverWindow === panel)
		XCTAssertFalse(panel.isVisible || item.isVisible)
		controller.closePopover()
		popover.open = true
		controller.trackPopover(item: item, anchoredTo: nil)
		events.center.post(name: NSWindow.didMoveNotification, object: item)
		XCTAssertEqual(displays.reads, 6, "reopening must not accumulate observers")
		controller.closePopover()
	}

	func testClosingClickExpiresAfterTrackingAndPreservesLongPress() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		let events = EventRecorder(), popover = HiddenPopover()
		let frame = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let screen = MenuBarItemController.ItemScreen(id: 1, frame: frame, visibleFrame: frame)
		let controller = MenuBarItemController(model: model, openSettings: {}, popover: popover,
			events: events.events, itemScreens: { [screen] })
		let item = hiddenWindow(), other = hiddenWindow()
		defer { item.close(); other.close() }
		func closeOnDown() throws -> (NSEvent) -> NSEvent? {
			popover.open = true
			controller.trackPopover(item: item, anchoredTo: screen)
			let down = try mouse(.leftMouseDown, in: item)
			events.current = down
			events.pressed = true
			controller.closePopover()
			XCTAssertTrue(events.global.isEmpty)
			XCTAssertEqual(events.local.count, 1)
			let monitor = try XCTUnwrap(events.local.values.first)
			XCTAssertEqual(monitor.0, [.leftMouseDown, .leftMouseUp, .keyDown])
			XCTAssertTrue(monitor.1(down) === down)
			return monitor.1
		}

		_ = try closeOnDown()
		events.pressed = false // AppKit consumed mouse-up, no following event.
		await idleRunLoop(for: 0.35)
		XCTAssertTrue(events.local.isEmpty)
		XCTAssertFalse(controller.consumeClosingClick(try mouse(.leftMouseUp, in: item, time: 2)))

		let held = try closeOnDown()
		await idleRunLoop(for: 0.35)
		XCTAssertEqual(events.local.count, 1)
		events.pressed = false
		XCTAssertNil(held(try mouse(.leftMouseUp, in: item, time: 15)))
		XCTAssertTrue(events.local.isEmpty)
		_ = try closeOnDown()
		XCTAssertTrue(controller.consumeClosingClick(try mouse(.leftMouseUp, in: item, time: 3)),
			"button tracking may deliver the up directly to the action")
		XCTAssertTrue(events.local.isEmpty)

		let drag = try closeOnDown()
		let outside = try mouse(.leftMouseUp, in: other, time: 2)
		XCTAssertTrue(drag(outside) === outside)
		XCTAssertTrue(events.local.isEmpty)

		let cancel = try closeOnDown()
		let escape = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [],
			timestamp: 2, windowNumber: item.windowNumber, context: nil, characters: "\u{1b}",
			charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53))
		XCTAssertTrue(cancel(escape) === escape)
		XCTAssertTrue(events.local.isEmpty)

		let next = try closeOnDown()
		let newDown = try mouse(.leftMouseDown, in: item, time: 2)
		XCTAssertTrue(next(newDown) === newDown)
		XCTAssertTrue(events.local.isEmpty)
		XCTAssertFalse(controller.consumeClosingClick(try mouse(.leftMouseUp, in: item, time: 3)))
		popover.open = true
		controller.trackPopover(item: item, anchoredTo: nil)
		controller.closePopover()
		XCTAssertTrue(events.local.isEmpty && events.global.isEmpty)
	}

	func testOrderedParkingOnStackedSeamNeedsIndependentEvidence() throws {
		typealias Controller = MenuBarItemController
		let top = NSRect(x: 0, y: 0, width: 1792, height: 1120)
		let bottom = NSRect(x: 0, y: -900, width: 1440, height: 900)
		let screens: [Controller.ItemScreen] = [.init(id: 1, frame: top, visibleFrame: top),
			.init(id: 2, frame: bottom, visibleFrame: bottom)]
		let initial = NSRect(x: 1765, y: 1090, width: 27, height: 30)
		let last = try XCTUnwrap(Controller.itemPlacement(initial, isVisible: true, screens: screens))
		let parked = NSRect(x: 0, y: -30, width: 27, height: 30)
		var history = Controller.ItemHistory()
		_ = history.resolve(initial, isVisible: true, screenID: 1, screens: screens)
		let held = try XCTUnwrap(history.resolve(parked, isVisible: true, screenID: 2, screens: screens))
		XCTAssertEqual(held.screen.id, 1)
		XCTAssertEqual(held.frame, initial)
		XCTAssertFalse(held.isRevealed)
		XCTAssertEqual(history.resolve(parked, isVisible: true, screenID: 2, screens: screens)?.screen.id, 1,
			"re-reading the same ambiguous position does not confirm a move")
		var clicked = history
		XCTAssertEqual(clicked.resolve(parked, isVisible: true, screenID: 2, screens: screens, clicked: true)?.screen.id, 2)
		let hidden = NSRect(x: 0, y: 32, width: 27, height: 30)
		XCTAssertEqual(history.resolve(hidden, isVisible: false, screenID: 1, screens: screens)?.screen.id, 2)
		let confirmed = try XCTUnwrap(history.resolve(parked, isVisible: true, screenID: 2, screens: screens))
		XCTAssertTrue(confirmed.isRevealed)
		XCTAssertEqual(confirmed.screen.id, 2)
		for prior in [nil, confirmed] {
			let left = try XCTUnwrap(Controller.itemPlacement(parked, isVisible: true, screenID: 2,
				screens: screens, lastRevealed: prior))
			XCTAssertTrue(left.isRevealed)
			XCTAssertEqual(left.screen.id, 2)
		}
		let moved = try XCTUnwrap(Controller.itemPlacement(parked.offsetBy(dx: 340, dy: 0),
			isVisible: true, screenID: 2, screens: screens, lastRevealed: last))
		XCTAssertEqual(moved.screen.id, 2)
		XCTAssertTrue(moved.isRevealed)
	}

	func testPopoverParkingOverlapAndIndependentDisplays() throws {
		typealias Controller = MenuBarItemController
		func screen(_ id: CGDirectDisplayID, _ frame: NSRect) -> Controller.ItemScreen {
			.init(id: id, frame: frame, visibleFrame: frame)
		}
		let main = screen(1, NSRect(x: 0, y: 0, width: 3360, height: 1890))
		let left = screen(2, NSRect(x: -1200, y: -30, width: 1200, height: 1920))
		let lower = screen(3, NSRect(x: 0, y: -1120, width: 1792, height: 1120))
		let screens = [left, lower, main]
		let initial = NSRect(x: 3320, y: 1860, width: 40, height: 30)
		let last = try XCTUnwrap(Controller.itemPlacement(initial, isVisible: true, screens: screens))
		let panel = NSRect(x: 0, y: 0, width: 446, height: 786)
		for y in [-30, -26] {
			let parked = NSRect(x: 0, y: y, width: 27, height: 30)
			let held = try XCTUnwrap(Controller.itemPlacement(parked, isVisible: y == -26,
				screenID: lower.id, screens: screens, lastRevealed: last))
			XCTAssertFalse(held.isRevealed)
			XCTAssertEqual(held.screen.id, main.id)
			XCTAssertEqual(held.frame, initial)
			XCTAssertEqual(Controller.nativeOrigin(for: panel, at: held, anchored: false), NSPoint(x: 2914, y: 1074))
		}
		let hidden = NSRect(x: -900, y: 1922, width: 120, height: 30)
		let moved = try XCTUnwrap(Controller.itemPlacement(hidden, isVisible: false, screens: screens, lastRevealed: last))
		XCTAssertEqual(moved.screen.id, left.id)
		XCTAssertEqual(Controller.nativeOrigin(for: panel, at: moved, anchored: false), NSPoint(x: -1063, y: 1074))
		XCTAssertNil(Controller.nativeOrigin(for: panel, at: moved, anchored: true))
		let lowerHidden = NSRect(x: 600, y: 32, width: 40, height: 30)
		XCTAssertEqual(Controller.itemPlacement(lowerHidden, isVisible: false, screens: screens,
			lastRevealed: last)?.screen.id, lower.id)
	}

	/// The item's button in a borderless window AppKit does not constrain, so it
	/// can stand where a hidden menu bar keeps the item.
	private final class StatusItemTestWindow: NSWindow {
		override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }

		// The test dispatches mouse boundaries locally without starting AppKit's
		// nested button tracking loop or sending clicks to the WindowServer.
		override func sendEvent(_ event: NSEvent) {}
	}

	private func itemHost(for button: NSStatusBarButton, at frame: NSRect) -> NSWindow {
		let window = StatusItemTestWindow(contentRect: frame, styleMask: [.borderless], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = button
		window.setFrame(frame, display: false)
		window.orderFrontRegardless()
		return window
	}

	func testPopoverOpensUnderAnItemWhoseWindowIsAboveTheScreen() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let controller = MenuBarItemController(model: model, openSettings: {})
		defer { controller.closePopover() }
		let screen = try XCTUnwrap(NSScreen.screens.first?.frame)
		let button = try XCTUnwrap(controller.statusItem.button)
		let hidden = NSRect(x: screen.midX - 40, y: screen.maxY + 32, width: 80, height: 30)
		let host = itemHost(for: button, at: hidden)
		defer { host.close() }
		XCTAssertEqual(host.frame, hidden, "the fixture item must stay above the screen")
		button.performClick(nil)
		let shown = try XCTUnwrap(controller.shownPopoverWindow)
		XCTAssertEqual(shown.frame.midX, hidden.midX, accuracy: 2, "the popover is centred under the item, not at a screen corner")
		XCTAssertEqual(shown.frame.maxY, screen.maxY - hidden.height, accuracy: 2, "the popover hangs from the menu bar")
		let anchorFrame = NSRect(x: hidden.minX, y: screen.maxY - hidden.height, width: hidden.width, height: hidden.height)
		let anchor = try XCTUnwrap(NSApp.windows.first { $0 !== host && $0.isVisible && $0.frame == anchorFrame })
		XCTAssertTrue(anchor.ignoresMouseEvents, "the anchor must let clicks reach the menu bar")
		controller.closePopover()
		XCTAssertNil(controller.shownPopoverWindow)
		XCTAssertFalse(anchor.isVisible, "the anchor leaves with the popover")
	}

	func testHiddenItemKeepsItsWidthUntilThePopoverCloses() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		model.preferences.menuBarValue = .icon
		let controller = MenuBarItemController(model: model, openSettings: {})
		defer { controller.closePopover() }
		let button = try XCTUnwrap(controller.statusItem.button)
		let clock = ContinuousClock()
		var deadline = clock.now.advanced(by: .seconds(2))
		while !button.title.isEmpty, clock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
		XCTAssertEqual(button.title, "")
		let screen = try XCTUnwrap(NSScreen.screens.first?.frame)
		let visible = NSRect(x: screen.midX - 40, y: screen.maxY - 30, width: 80, height: 30)
		let host = itemHost(for: button, at: visible)
		defer { host.close() }
		XCTAssertEqual(host.frame, visible)
		XCTAssertTrue(host.isVisible)
		button.performClick(nil)
		XCTAssertNotNil(controller.shownPopoverWindow)
		// In the menu bar the item follows its data while the popover is open.
		model.preferences.menuBarValue = .tokens
		let tokens = try XCTUnwrap(model.menuBarText)
		XCTAssertNotEqual(tokens, "")
		deadline = clock.now.advanced(by: .seconds(2))
		while button.title != tokens, clock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
		XCTAssertEqual(button.title, tokens)
		// The pointer leaves the menu bar for the popover and the menu bar hides;
		// then new usage changes the item's text. Only the status bar resizes its
		// window to a new title, so a fixture cannot show the popover's jump
		// itself; what prevents it is that the title waits.
		host.setFrame(NSRect(x: visible.minX, y: screen.maxY + 32, width: visible.width, height: visible.height), display: false)
		model.preferences.menuBarValue = .cost
		let expected = try XCTUnwrap(model.menuBarText)
		XCTAssertNotEqual(expected, tokens)
		try await Task.sleep(for: .milliseconds(300))
		XCTAssertEqual(button.title, tokens, "a new width would re-anchor the popover to the item above the screen")
		controller.closePopover()
		deadline = clock.now.advanced(by: .seconds(2))
		while button.title != expected, clock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
		XCTAssertEqual(button.title, expected, "the item catches up once the popover closes")
	}

	func testAnchoredPopoverFollowsRevealedItemAndFlushesDeferredTitle() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		model.preferences.menuBarValue = .tokens
		let controller = MenuBarItemController(model: model, openSettings: {})
		defer { controller.closePopover() }
		let screen = try XCTUnwrap(NSScreen.screens.first?.frame)
		let button = try XCTUnwrap(controller.statusItem.button)
		let hidden = NSRect(x: screen.midX - 40, y: screen.maxY + 32, width: 80, height: 30)
		let host = itemHost(for: button, at: hidden)
		defer { host.close() }
		let oldTitle = button.title
		button.performClick(nil)
		let window = try XCTUnwrap(controller.shownPopoverWindow)
		XCTAssertEqual(window.frame.midX, hidden.midX, accuracy: 2)
		model.preferences.menuBarValue = .cost
		let latestTitle = try XCTUnwrap(model.menuBarText)
		XCTAssertNotEqual(oldTitle, latestTitle)
		try await Task.sleep(for: .milliseconds(100))
		XCTAssertEqual(button.title, oldTitle)

		let revealed = NSRect(x: hidden.minX - 80, y: screen.maxY - hidden.height, width: 160, height: hidden.height)
		host.setFrame(revealed, display: false)
		XCTAssertEqual(host.frame, revealed, "the test window must reach the menu bar")
		XCTAssertTrue(host.isVisible, "the simulated menu bar is ordered in")
		let deadline = ContinuousClock.now + .seconds(2)
		while (abs(window.frame.midX - revealed.midX) > 2 || button.title != latestTitle),
			ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
		XCTAssertTrue(controller.shownPopoverWindow === window, "the same popover stays open")
		XCTAssertEqual(window.frame.midX, revealed.midX, accuracy: 2, "the panel follows the 40 pt move")
		XCTAssertEqual(button.title, latestTitle, "revealing the item flushes pending data without a second model update")

		host.setFrameOrigin(NSPoint(x: revealed.minX, y: hidden.minY))
		try await Task.sleep(for: .milliseconds(100))
		XCTAssertEqual(window.frame.midX, revealed.midX, accuracy: 2)
		XCTAssertEqual(window.frame.maxY, revealed.minY, accuracy: 2, "hiding again keeps the popover below the menu bar")
	}

	func testHiddenPopoverUsesTheSelectedDisplaysVisibleHeight() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let frame = try XCTUnwrap(NSScreen.screens.first?.frame)
		let shortVisibleFrame = frame.divided(atDistance: 600, from: .maxYEdge).slice
		let selected = MenuBarItemController.ItemScreen(id: 1, frame: frame, visibleFrame: shortVisibleFrame)
		let otherFrame = frame.offsetBy(dx: 0, dy: frame.height)
		let above = MenuBarItemController.ItemScreen(id: 2, frame: otherFrame, visibleFrame: otherFrame)
		let controller = MenuBarItemController(model: model, openSettings: {}, itemScreens: { [above, selected] })
		defer { controller.closePopover() }
		let button = try XCTUnwrap(controller.statusItem.button)
		let host = itemHost(for: button, at: NSRect(x: frame.midX - 40, y: frame.maxY + 32, width: 80, height: 30))
		defer { host.close() }
		button.performClick(nil)
		let window = try XCTUnwrap(controller.shownPopoverWindow)
		XCTAssertEqual(window.frame.maxY, frame.maxY - 30, accuracy: 2)
		XCTAssertGreaterThanOrEqual(window.frame.height, 528)
		XCTAssertLessThan(window.frame.height, 560, "528 pt of content plus the native popover chrome")
	}

	/// Exercise the registered action itself. Use the real display ID for
	/// the lower half so window.screen corroborates the click at the seam.
	func testStatusButtonActionConfirmsLowerScreenAtSeam() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let display = try XCTUnwrap(NSScreen.screens.first)
		let number = try XCTUnwrap(display.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber)
		let (upper, lower) = display.frame.divided(atDistance: floor(display.frame.height / 2), from: .maxYEdge)
		let lowerID = number.uint32Value
		let controller = MenuBarItemController(model: model, openSettings: {}, itemScreens: {
			[.init(id: lowerID &+ 1, frame: upper, visibleFrame: upper),
			 .init(id: lowerID, frame: lower, visibleFrame: lower)]
		})
		let button = try XCTUnwrap(controller.statusItem.button)
		let action = try XCTUnwrap(button.action)
		let host = itemHost(for: button, at: NSRect(x: upper.maxX - 160, y: upper.maxY - 30, width: 80, height: 30))
		defer { controller.closePopover(); host.close() }
		func click() throws -> NSWindow {
			let event = try mouse(.leftMouseUp, in: host, time: ProcessInfo.processInfo.systemUptime)
			NSApp.postEvent(event, atStart: true)
			_ = try XCTUnwrap(NSApp.nextEvent(matching: .leftMouseUp,
				until: Date(timeIntervalSinceNow: 0.2), inMode: .default, dequeue: true))
			XCTAssertTrue(NSApp.currentEvent?.window === host)
			XCTAssertTrue(NSApp.sendAction(action, to: button.target, from: button))
			return try XCTUnwrap(controller.shownPopoverWindow)
		}
		let first = try click()
		XCTAssertGreaterThan(first.frame.midX, upper.midX)
		controller.closePopover()
		XCTAssertFalse(controller.popoverIsShown)
		host.setFrameOrigin(NSPoint(x: lower.minX, y: lower.maxY - 30))
		XCTAssertEqual(host.frame.maxY, lower.maxY)
		XCTAssertTrue(host.screen === display)
		let second = try click()
		XCTAssertLessThan(second.frame.midX, lower.midX,
			"handleClick must forward the button release or the old upper-right anchor wins")
	}

	func testEarlyPopoverFollowsInitialMenuBarPlacement() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let controller = MenuBarItemController(model: model, openSettings: {})
		defer { controller.closePopover() }
		let screen = try XCTUnwrap(NSScreen.screens.first?.frame)
		let button = try XCTUnwrap(controller.statusItem.button)
		let initial = NSRect(x: screen.maxX - 40, y: screen.maxY - 30, width: 40, height: 30)
		let host = itemHost(for: button, at: initial)
		defer { host.close() }
		button.performClick(nil)
		let window = try XCTUnwrap(controller.shownPopoverWindow)
		let openingOffset = window.frame.maxY - initial.minY
		XCTAssertGreaterThan(window.frame.midX, screen.midX + 40, "the panel starts at the right side")
		host.setFrameOrigin(NSPoint(x: screen.minX, y: screen.minY - initial.height))
		try await Task.sleep(for: .milliseconds(100))
		host.setFrameOrigin(NSPoint(x: screen.minX, y: screen.minY - 26))
		try await Task.sleep(for: .milliseconds(100))
		XCTAssertGreaterThan(window.frame.midX, screen.midX, "partial overlap must not flash at the left edge")
		let settled = NSRect(x: screen.midX - 40, y: screen.maxY + 32, width: 80, height: 30)
		host.setFrame(settled, display: false)
		let deadline = ContinuousClock.now + .seconds(2)
		while abs(window.frame.midX - settled.midX) > 2, ContinuousClock.now < deadline {
			try await Task.sleep(for: .milliseconds(10))
		}
		XCTAssertTrue(controller.shownPopoverWindow === window)
		XCTAssertEqual(window.frame.midX, settled.midX, accuracy: 2, "the early-open popover follows the settled item")
		XCTAssertEqual(window.frame.maxY, screen.maxY - settled.height + openingOffset, accuracy: 1)
		host.setFrame(initial, display: false)
		try await Task.sleep(for: .milliseconds(100))
		XCTAssertEqual(window.frame.maxY - initial.minY, openingOffset, accuracy: 1)
	}

	func testAnchoredCloseSuppressesOnlyItsOwnMouseUp() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		let controller = MenuBarItemController(model: model, openSettings: {})
		defer { controller.closePopover() }
		let screen = try XCTUnwrap(NSScreen.screens.first?.frame)
		let button = try XCTUnwrap(controller.statusItem.button)
		let hidden = NSRect(x: screen.midX - 40, y: screen.maxY + 32, width: 80, height: 30)
		let revealed = hidden.offsetBy(dx: 0, dy: -62)
		let host = itemHost(for: button, at: hidden)
		defer { host.close() }
		let action = try XCTUnwrap(button.action)
		var time = ProcessInfo.processInfo.systemUptime
		func current(_ type: NSEvent.EventType, number: Int = 0) throws -> NSEvent {
			time += 0.05
			let event = try XCTUnwrap(NSEvent.mouseEvent(with: type, location: NSPoint(x: 12, y: 12),
				modifierFlags: [], timestamp: time, windowNumber: host.windowNumber,
				context: nil, eventNumber: number, clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
			NSApp.postEvent(event, atStart: true)
			let mask: NSEvent.EventTypeMask = type == .leftMouseDown ? .leftMouseDown : .leftMouseUp
			let queued = try XCTUnwrap(NSApp.nextEvent(matching: mask, until: Date(timeIntervalSinceNow: 0.2),
				inMode: .default, dequeue: true))
			let active = try XCTUnwrap(NSApp.currentEvent)
			XCTAssertTrue(active.window === host)
			XCTAssertEqual(active.type, type)
			XCTAssertEqual(active.eventNumber, number)
			XCTAssertEqual(active.timestamp, event.timestamp, accuracy: 1e-9)
			return queued
		}
		func openAnchored() throws {
			host.setFrame(hidden, display: false)
			_ = try current(.leftMouseUp, number: 17)
			XCTAssertTrue(NSApp.sendAction(action, to: controller, from: button))
			XCTAssertTrue(controller.popoverIsShown)
			host.setFrame(revealed, display: false)
		}
		try openAnchored()
		let closingDown = try current(.leftMouseDown)
		controller.closePopover()
		XCTAssertFalse(controller.popoverIsShown)
		NSApp.sendEvent(closingDown) // AppKit can dispatch the current down after willClose.
		_ = try current(.leftMouseUp)
		XCTAssertTrue(NSApp.sendAction(action, to: controller, from: button))
		XCTAssertFalse(controller.popoverIsShown, "the closing press cannot reopen the popover")
		if controller.popoverIsShown { controller.closePopover() }

		try openAnchored()
		_ = try current(.leftMouseDown)
		controller.closePopover()
		_ = try current(.leftMouseUp) // AppKit consumes the up; no action or monitor callback.
		NSApp.sendEvent(try current(.leftMouseDown))
		_ = try current(.leftMouseUp)
		XCTAssertTrue(NSApp.sendAction(action, to: controller, from: button))
		XCTAssertTrue(controller.popoverIsShown, "a new press may reuse the previous press's event number")

		controller.closePopover()
		XCTAssertFalse(controller.popoverIsShown)
		// With the menu bar revealed, the next open uses the native button.
		NSApp.sendEvent(try current(.leftMouseDown))
		_ = try current(.leftMouseUp)
		XCTAssertTrue(NSApp.sendAction(action, to: controller, from: button))
		XCTAssertTrue(controller.popoverIsShown, "programmatic close leaves the next click available")
		_ = try current(.leftMouseDown)
		controller.closePopover()
		_ = try current(.leftMouseUp) // The native path handles its own release.
		NSApp.sendEvent(try current(.leftMouseDown))
		_ = try current(.leftMouseUp)
		XCTAssertTrue(NSApp.sendAction(action, to: controller, from: button))
		XCTAssertTrue(controller.popoverIsShown, "native close leaves the next click available")
	}

	// The status item adds its own bar window on each extra display once it has
	// content; only content windows tell whether the warm-up showed something.
	private static func visibleContentWindowNumbers() -> Set<Int> {
		Set(NSApp.windows.filter { $0.isVisible && String(describing: type(of: $0)) != "NSStatusBarWindow" }.map(\.windowNumber))
	}

	func testInitialPopoverPreparationUsesAlreadyReadyMemoryWithoutRefresh() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		let refreshCount = host.refreshCount
		let controller = MenuBarItemController(model: model, openSettings: {})
		XCTAssertTrue(controller.isInitialPresentationPrepared)
		XCTAssertEqual(host.refreshCount, refreshCount)
	}

	func testPreparedPopoverControllerDoesNotRetainItself() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		var controller: MenuBarItemController? = MenuBarItemController(model: model, openSettings: {})
		XCTAssertTrue(controller?.isInitialPresentationPrepared == true)
		weak var released = controller
		controller = nil
		XCTAssertNil(released, "unshown preparation must not create a controller retention cycle")
	}

	func testFirstOpenRetiresPreparationWindowWithoutRemovingPopoverContent() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let views = WireFixture.fixtureScopeViews()
		let reader = StubSessionScopeReader { selection in
			guard let view = views[selection] else { return .failure(.malformedOutput) }
			return .view(view)
		}
		let model = await makeModel(host: host, sessionScopeReader: reader)
		await model.coordinator.refresh()
		model.selectedPanel = .sessions
		@MainActor func waitForScope(_ scope: DesktopSessionScopeV1) async throws {
			let clock = ContinuousClock()
			let deadline = clock.now.advanced(by: .seconds(2))
			while (model.sessionScope.accepted?.selection?.scope != scope || model.sessionScope.request != .idle), clock.now < deadline {
				try await Task.sleep(for: .milliseconds(5))
			}
			XCTAssertEqual(model.sessionScope.accepted?.selection?.scope, scope)
			XCTAssertEqual(model.sessionScope.request, .idle)
		}
		let existingWindows = Set(NSApp.windows.map(ObjectIdentifier.init))
		let controller = MenuBarItemController(model: model, openSettings: {})
		defer { controller.closePopover() }
		let preparationWindow = try XCTUnwrap(NSApp.windows.first {
			!existingWindows.contains(ObjectIdentifier($0)) && !$0.isVisible
				&& $0.contentView?.subviews.isEmpty == false
		})
		let preparedView = try XCTUnwrap(preparationWindow.contentView?.subviews.first)
		let closed = expectation(description: "preparation window retired")
		let observer = NotificationCenter.default.addObserver(
			forName: NSWindow.willCloseNotification, object: preparationWindow, queue: .main
		) { _ in closed.fulfill() }
		defer { NotificationCenter.default.removeObserver(observer) }
		let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
		defer { NSStatusBar.system.removeStatusItem(item) }
		let button = try XCTUnwrap(item.button)
		button.title = "Fixture"
		button.target = controller
		button.action = NSSelectorFromString("handleClick:")
		let anchor = NSWindow(contentRect: NSRect(x: 100, y: 100, width: 160, height: 50),
			styleMask: [.titled], backing: .buffered, defer: false)
		anchor.isReleasedWhenClosed = false
		anchor.contentView = button
		anchor.makeKeyAndOrderFront(nil)
		defer { anchor.close() }
		XCTAssertTrue(button.window?.isVisible == true, "fixture anchor must be visible before opening")
		XCTAssertGreaterThan(button.bounds.width, 0, "fixture anchor must have completed layout")
		button.performClick(nil)
		let result = await XCTWaiter.fulfillment(of: [closed], timeout: 2)
		XCTAssertEqual(result, .completed)
		let visibleWindow = try XCTUnwrap(preparedView.window)
		XCTAssertFalse(visibleWindow === preparationWindow)
		XCTAssertTrue(visibleWindow.isVisible, "teardown must not remove the transferred hosting view")
		XCTAssertTrue(visibleWindow.firstResponder === visibleWindow)
		try await waitForScope(.work)
		model.chooseSessionScope(.all)
		try await waitForScope(.all)

		// A new confirmed default does not replace this open's temporary choice.
		var nextView = WireFixture.sessionScopeView(scope: "auxiliary",
			defaults: WireFixture.confirmedDefault("auxiliary", revision: 2), sessions: 0,
			projects: 0, knownDurationMS: 0, unknownCount: 0, recent: [])
		nextView["generated_at"] = "2026-08-13T10:01:00Z"
		nextView["publication_id"] = "native-reopen-default-2"
		host.behavior = .envelope(WireFixture.envelope(sessionScope: .custom(nextView), generatedAt: "2026-08-13T10:01:00Z"))
		await model.coordinator.refresh()
		let defaultClock = ContinuousClock()
		let defaultDeadline = defaultClock.now.advanced(by: .seconds(2))
		while model.sessionScopeField.view?.default.value != .auxiliary, defaultClock.now < defaultDeadline {
			try await Task.sleep(for: .milliseconds(5))
		}
		XCTAssertEqual(model.sessionScopeField.view?.default.value, .auxiliary)
		XCTAssertEqual(model.sessionScopeField.view?.default.revision, 2)
		try await waitForScope(.all)
		XCTAssertEqual(model.sessionScope.requestedScope, .all)

		// Exercise the actual NSPopover close/show path twice, without key events.
		for _ in 0 ..< 2 {
			controller.closePopover()
			XCTAssertFalse(controller.popoverIsShown)
			button.performClick(nil)
			XCTAssertTrue(controller.popoverIsShown)
			try await waitForScope(.auxiliary)
			XCTAssertEqual(model.sessionScope.requestedScope, .auxiliary)
			XCTAssertTrue(preparedView.window?.isVisible == true)
			XCTAssertEqual(controller.presentationPreparationCount, 1)
		}
	}

	func testQuotaTabIsHiddenWhenReadingIsOffAndFallsBackToUsage() async throws {
		let base = WireFixture.envelope()
		let readingOff = base.replacingSubscription(
			DesktopSubscriptionSnapshotV1(available: true, reading: false, clients: [])
		)
		let host = StubDesktopHost(behavior: .envelope(readingOff))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()

		XCTAssertFalse(model.panelTabs.contains { $0.id == .quota })
		XCTAssertEqual(model.presentedPanel, .usage)

		host.behavior = .envelope(base.replacingSubscription(
			DesktopSubscriptionSnapshotV1(available: true, reading: true, clients: [])
		))
		await model.coordinator.refresh()
		XCTAssertTrue(model.panelTabs.contains { $0.id == .quota })
		XCTAssertEqual(model.presentedPanel, .quota, "the remembered quota selection should return when reading is re-enabled")
	}

	func testSchemaHealthProseRendersExpandedAndCollapsed() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.schemaSignal(refusals: true))))
		await model.coordinator.refresh()
		let source = try XCTUnwrap(model.healthDetail.rows.first)
		let directory = URL(fileURLWithPath: "/private/tmp/agentdeck-schema-presentation")
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		for language in ["en", "zh-Hans"] {
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(Bundle.main.path(forResource: language, ofType: "lproj"))))
			let cause = String(format: bundle.localizedString(forKey: DesktopCopy.schemaSignalCause, value: nil, table: nil), arguments: [Int64(99), Int64(23)])
			let row = HealthCheckRow(id: source.id, name: source.name,
				status: bundle.localizedString(forKey: DesktopCopy.healthStatusFailed, value: nil, table: nil),
				severity: source.severity, recovery: source.recovery, code: source.code,
				count: source.count, supportedCount: source.supportedCount, cause: cause,
				recoveryProse: bundle.localizedString(forKey: DesktopCopy.schemaSignalRecovery, value: nil, table: nil))
			XCTAssertNil(row.recovery, "schema prose must not offer a command-copy button")
			let expanded = NSHostingView(rootView: HealthCheckRowView(row: row).frame(width: 396).padding(12))
			let collapsed = NSHostingView(rootView: HealthCheckRowView(row: row, initiallyExpanded: false).frame(width: 396).padding(12))
			XCTAssertGreaterThan(expanded.fittingSize.height, collapsed.fittingSize.height)
			for (name, expanded) in [("expanded", true), ("collapsed", false)] {
				let content = HealthCheckRowView(row: row, initiallyExpanded: expanded).padding(12)
					.foregroundStyle(Color.black).background(Color.white).environment(\.colorScheme, .light)
				let png = try renderedViewPNG(content, size: NSSize(width: 420, height: 150))
				try png.write(to: directory.appendingPathComponent("health-\(language)-\(name).png"))
				add(renderingAttachment(png, named: "Schema Health — \(language) — \(name)"))
			}
		}
	}

	func testHealthRecoveryActionFits420PointPopoverInBothLanguages() throws {
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let row = HealthCheckRow(
				id: "extension.stale", name: t(DesktopCopy.healthExtensions),
				status: t(DesktopCopy.healthStatusWarning), severity: .warning,
				recovery: nil, code: "extension_stale_inventory", count: 2, supportedCount: nil,
				cause: t(DesktopCopy.healthCauseKeys["extension_stale_inventory"]!),
				recoveryProse: t(DesktopCopy.healthNextKeys["extension_stale_inventory"]!),
				reasonLabel: t(DesktopCopy.healthReasonKeys["extension_stale_inventory"]!),
				effect: t(DesktopCopy.healthEffectStale),
				actionLabel: t(DesktopCopy.healthCopySync),
				actionContent: "agentdeck extension scan"
			)
			let width = 420
			let view = HealthCheckRowView(row: row)
				.frame(width: CGFloat(width))
				.foregroundStyle(Color.black)
				.background(Color.white)
				.environment(\.colorScheme, .light)
			let hosting = NSHostingView(rootView: view)
			hosting.frame = NSRect(x: 0, y: 0, width: CGFloat(width), height: 400)
			hosting.layoutSubtreeIfNeeded()
			XCTAssertLessThanOrEqual(hosting.fittingSize.width, CGFloat(width) + 1)
			let button = try XCTUnwrap(findHealthCopyButton(in: hosting, rowID: row.id))
			XCTAssertLessThan(button.frame.width, 200, "the command and copy target share the wide row")
			let png = try renderedViewPNG(hosting)
			XCTAssertGreaterThan(png.count, 2_000)
			add(renderingAttachment(png, named: "Health recovery — \(language) — \(width) pt"))
		}
	}

	func testHealthRecoveryCopyRetainsNativeFocusAndAccessibleFeedback() async throws {
		let health: [String: Any] = [
			"available": true, "status": "warning", "healthy": false,
			"problems": 1, "warnings": 1, "errors": 0,
			"checks": [[
				"name": "extensions", "status": "warning", "resource": "extension_inventory",
				"reason": "extension_stale_inventory", "action_kind": "synchronize_inventory",
				"recovery_command": "agentdeck extension scan",
			]],
		]
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health))))
		await model.coordinator.refresh()
		let row = try XCTUnwrap(model.healthDetail.rows.first)
		let hosting = NSHostingView(rootView: HealthCheckRowView(row: row, model: model).frame(width: 420))
		hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 300)
		let window = NSWindow(contentRect: hosting.frame, styleMask: [.titled], backing: .buffered, defer: false)
		window.contentView = hosting
		window.makeKeyAndOrderFront(nil)
		Self.retainedFocusWindows.append(window)
		hosting.layoutSubtreeIfNeeded()
		let button = try XCTUnwrap(findHealthCopyButton(in: hosting, rowID: row.id))
		XCTAssertEqual(button.accessibilityLabel(), t(DesktopCopy.healthCopySync))
		XCTAssertTrue(window.makeFirstResponder(button))
		button.performClick(nil)
		try await Task.sleep(for: .milliseconds(20))
		hosting.layoutSubtreeIfNeeded()
		XCTAssertEqual(model.copiedHealthRowID, row.id)
		XCTAssertTrue(findHealthCopyButton(in: hosting, rowID: row.id) === button)
		XCTAssertTrue(window.firstResponder === button)
		XCTAssertEqual(button.title, t(DesktopCopy.healthCopied))
		XCTAssertEqual(button.accessibilityValue() as? String, t(DesktopCopy.healthCopied))
		try await Task.sleep(for: .milliseconds(1_700))
		hosting.layoutSubtreeIfNeeded()
		XCTAssertTrue(window.firstResponder === button)
		XCTAssertEqual(button.title, t(DesktopCopy.healthCopySync))
	}

	private func findHealthCopyButton(in view: NSView, rowID: String) -> NSButton? {
		if let button = view as? NSButton,
			button.identifier?.rawValue == "health.copy.\(rowID)",
			!button.isHidden, button.frame.width > 0
		{
			return button
		}
		for child in view.subviews {
			if let button = findHealthCopyButton(in: child, rowID: rowID) { return button }
		}
		return nil
	}

	func testPopoverHeightUsesTheStatusItemScreensVisibleFrame() {
		let shorterSecondaryDisplay = MenuBarGeometry.height(visibleFrameHeight: 600)
		let tallerMainDisplay = MenuBarGeometry.height(visibleFrameHeight: 1_200)

		XCTAssertEqual(shorterSecondaryDisplay, 528)
		XCTAssertEqual(tallerMainDisplay, MenuBarGeometry.maximumHeight)
		XCTAssertLessThan(shorterSecondaryDisplay, tallerMainDisplay)
	}

	func testTrendInteractionPrioritizesPinHoverAndKeyboardFocus() {
		let ids = ["00", "01", "02"]
		var interaction = TrendChartInteraction()

		XCTAssertNil(interaction.activeID(bucketIDs: ids, focused: false))
		interaction.setHover("01", inside: true)
		XCTAssertEqual(interaction.activeID(bucketIDs: ids, focused: false), "01")

		interaction.togglePin("02")
		interaction.setHover("01", inside: false)
		XCTAssertEqual(interaction.activeID(bucketIDs: ids, focused: false), "02")

		interaction.togglePin("02")
		interaction.move(by: 1, bucketCount: ids.count)
		XCTAssertEqual(interaction.activeID(bucketIDs: ids, focused: true), "01")
		interaction.move(by: 20, bucketCount: ids.count)
		XCTAssertEqual(interaction.activeID(bucketIDs: ids, focused: true), "02")
		XCTAssertEqual(TrendChartInteraction.heightFraction(magnitude: 0.48, maximum: 0.48), 1)
		XCTAssertEqual(TrendChartInteraction.heightFraction(magnitude: 0.24, maximum: 0.48), 0.5)
	}

	func testBreakdownPanelViewShowsDistinguishableModelClientLabelsAndAccessibility() async throws {
		let longModel = "gpt-6-luna-enterprise-reasoning-preview-2026-11-17-long-name-variant"
		let allScope = WireFixture.scope(
			client: "all",
			tokensByPeriod: ["today": 1_000, "7d": 1_000, "30d": 1_000],
			modelsByPeriod: [
				"today": [
					.init(client: "codex", model: longModel, tokens: 600, share: "60.00"),
					.init(client: "claude", model: longModel, tokens: 400, share: "40.00"),
				],
			]
		)
		let codexScope = WireFixture.scope(
			client: "codex",
			tokensByPeriod: ["today": 600, "7d": 600, "30d": 600],
			modelsByPeriod: [
				"today": [.init(client: nil, model: longModel, tokens: 600, share: "100.00")],
			]
		)
		let claudeScope = WireFixture.scope(
			client: "claude",
			tokensByPeriod: ["today": 400, "7d": 400, "30d": 400],
			modelsByPeriod: [
				"today": [.init(client: nil, model: longModel, tokens: 400, share: "100.00")],
			]
		)
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(scopes: [allScope, codexScope, claudeScope])))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()

		func ocrLines(for view: some View, width: CGFloat) throws -> [String] {
			let size = NSSize(width: width, height: 340)
			let hosting = NSHostingView(rootView: view.frame(width: width).background(Color.black))
			hosting.frame = NSRect(origin: .zero, size: size)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			let scale = 2
			let bitmap = try XCTUnwrap(NSBitmapImageRep(
				bitmapDataPlanes: nil,
				pixelsWide: Int(size.width) * scale,
				pixelsHigh: Int(size.height) * scale,
				bitsPerSample: 8,
				samplesPerPixel: 4,
				hasAlpha: true,
				isPlanar: false,
				colorSpaceName: .deviceRGB,
				bytesPerRow: 0,
				bitsPerPixel: 0
			))
			bitmap.size = size
			hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
			let cgImage = try XCTUnwrap(bitmap.cgImage)
			let request = VNRecognizeTextRequest()
			request.recognitionLevel = .accurate
			request.usesLanguageCorrection = false
			let handler = VNImageRequestHandler(cgImage: cgImage, options: [:])
			try handler.perform([request])
			return (request.results ?? []).compactMap { $0.topCandidates(1).first?.string }
		}

		model.selectedClient = "all"
		model.selectedPeriod = "today"
		var allPanel = model.breakdownPanel
		allPanel.clientRows = []
		let allLines = try ocrLines(
			for: BreakdownPanelView(panel: allPanel)
				.environment(\.colorScheme, .dark)
				.environment(\.dynamicTypeSize, .accessibility3),
			width: 420
		)
		XCTAssertTrue(
			allLines.contains { $0.contains("gpt-6-") && ($0.contains("variant") || $0.contains("varlant")) && $0.contains("Codex") },
			"expected Codex-tagged model row with client suffix preserved in \(allLines)"
		)
		XCTAssertTrue(
			allLines.contains { $0.contains("gpt-6-") && ($0.contains("variant") || $0.contains("varlant")) && $0.contains("Claude") },
			"expected Claude-tagged model row with client suffix preserved in \(allLines)"
		)

		model.selectedClient = "codex"
		var codexPanel = model.breakdownPanel
		codexPanel.clientRows = []
		let codexLines = try ocrLines(
			for: BreakdownPanelView(panel: codexPanel).environment(\.colorScheme, .dark),
			width: 420
		)
		XCTAssertTrue(codexLines.contains { $0.contains("gpt-6-luna") && !$0.contains("Codex") }, "single-client should omit suffix: \(codexLines)")
	}

	func testRhythmPeakWindowRendersBothEndpoints() throws {
		let environment = ProcessInfo.processInfo.environment
		defer {
			for key in ["AGENTDECK_TEST_LOCALE"] {
				if let value = environment[key] { setenv(key, value, 1) } else { unsetenv(key) }
			}
		}
		let cases = [
			("en", 10, "10:00\u{202F}AM–11:00\u{202F}AM"),
			("en", 11, "11:00\u{202F}AM–12:00\u{202F}PM"),
			("en", 22, "10:00\u{202F}PM–11:00\u{202F}PM"),
			("zh-Hans", 11, "11:00–12:00"),
			("zh-Hans", 22, "22:00–23:00"),
		]
		// Vision may insert spaces and recognize the range dash as a hyphen.
		func normalized(_ text: String) -> String {
			text.filter { !$0.isWhitespace }.replacingOccurrences(of: "–", with: "-")
		}
		for (language, hour, expected) in cases {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let value = DesktopFormat.hourWindow(hour)
			XCTAssertEqual(value, expected)
			let figures = [
				StatChip(id: "active", label: t(DesktopCopy.rhythmActive), value: t(DesktopCopy.rhythmActiveValue, Int64(30), Int64(30)), accented: true),
				StatChip(id: "busiest", label: t(DesktopCopy.rhythmBusiest), value: DesktopFormat.weekdayName("wednesday")),
				StatChip(id: "quietest", label: t(DesktopCopy.rhythmQuietest), value: DesktopFormat.weekdayName("thursday")),
				StatChip(id: "peak-window", label: t(DesktopCopy.rhythmPeakWindow), value: value),
			]
			let width = 420
			let content = RhythmBlockView(block: RhythmBlockModel(available: true, figures: figures), expansion: { _ in .constant(false) })
				.padding(.horizontal, MenuBarGeometry.padding)
				.frame(width: CGFloat(width), height: 220, alignment: .topLeading)
				.background(DesktopVisualTheme.background)
				.environment(\.colorScheme, .dark)
			let hosting = NSHostingView(rootView: content)
			hosting.frame = NSRect(x: 0, y: 0, width: width, height: 220)
			let png = try renderedViewPNG(hosting)
			let context = "Rhythm \(language) \(width) \(hour)"
			add(renderingAttachment(png, named: context))
			let text = try renderedQuotaObservations(hosting, language: language)
				.compactMap { $0.topCandidates(1).first?.string }
			XCTAssertTrue(text.map(normalized).contains(normalized(expected)), "\(context): \(text)")
		}
	}

	func testRhythmHoverClearsOnlyTheCellThatActuallyExited() {
		var hover = RhythmHoverState()
		hover.setHour("tue.09", inside: true)
		XCTAssertEqual(hover.hourCellID, "tue.09")
		hover.setHour("mon.08", inside: false)
		XCTAssertEqual(hover.hourCellID, "tue.09")
		hover.setHour("tue.09", inside: false)
		XCTAssertNil(hover.hourCellID)

		hover.setCalendar("calendar.2026-08-20", inside: true)
		XCTAssertEqual(hover.calendarBucketID, "calendar.2026-08-20")
		hover.setCalendar("calendar.2026-08-20", inside: false)
		XCTAssertNil(hover.calendarBucketID)
	}

	func testWorkSignalNavigationKeepsOneExpandedCategoryAndReturnsToItsOpeningCard() {
		var navigation = WorkSignalNavigationState()
		navigation.open(.activity)
		XCTAssertEqual(navigation.detail, .activity)

		navigation.setActivity("coding", expanded: true)
		XCTAssertEqual(navigation.expandedActivityKind, "coding")
		navigation.setActivity("debugging", expanded: true)
		XCTAssertEqual(navigation.expandedActivityKind, "debugging")
		navigation.setActivity("debugging", expanded: false)
		XCTAssertNil(navigation.expandedActivityKind)

		XCTAssertEqual(navigation.close(), .activity)
		XCTAssertNil(navigation.detail)
	}

	func testWorkSignalFormattingKeepsMeasuredZeroDistinctFromUnavailable() {
		XCTAssertEqual(DesktopFormat.workSignalCount(nil), "—")
		XCTAssertNotEqual(DesktopFormat.workSignalCount(0), "—")
		XCTAssertEqual(DesktopFormat.workSignalDecimal(nil), "—")
		XCTAssertNotEqual(DesktopFormat.workSignalDecimal(0), "—")
		XCTAssertEqual(DesktopFormat.workSignalDuration(nil), "—")
		XCTAssertNotEqual(DesktopFormat.workSignalDuration(0), "—")
		XCTAssertEqual(DesktopFormat.workSignalPercent(nil), "—")
		XCTAssertEqual(DesktopFormat.workSignalCost(nil), "—")
	}

	func testStatusItemGlyphRendersNormalAndBadgedAcceptanceImages() throws {
		XCTAssertNotNil(MenuBarItemController.glyph(badged: false), "the built app must load its raw status-item resource")
		let source = try XCTUnwrap(NSImage(contentsOf: menuBarIconURL))
		let normal = try XCTUnwrap(MenuBarItemController.glyph(badged: false, base: source))
		let badged = try XCTUnwrap(MenuBarItemController.glyph(badged: true, base: source))
		let normalRendering = try renderAt2x(normal)
		let badgedRendering = try renderAt2x(badged)

		XCTAssertEqual(normal.size, NSSize(width: 18, height: 18))
		XCTAssertEqual(badged.size, normal.size)
		XCTAssertGreaterThanOrEqual(alphaBounds(in: normalRendering.bitmap).width, 30)
		XCTAssertGreaterThanOrEqual(
			alphaBounds(in: normalRendering.bitmap).height,
			28,
			"the approved AD template must retain its visible silhouette at 18pt"
		)
		XCTAssertNotEqual(normalRendering.png, badgedRendering.png)
		XCTAssertGreaterThanOrEqual(
			clearedAlphaPixelCount(from: normalRendering.bitmap, to: badgedRendering.bitmap),
			24,
			"the badge needs a transparent halo so its template silhouette remains visible over the base mark"
		)

		add(renderingAttachment(normalRendering.png, named: "AgentDeck status item — normal @2x"))
		add(renderingAttachment(badgedRendering.png, named: "AgentDeck status item — badged @2x"))
	}

	private var menuBarIconURL: URL {
		URL(fileURLWithPath: #filePath)
			.deletingLastPathComponent()
			.deletingLastPathComponent()
			.appendingPathComponent("AgentDeckApp/Assets.xcassets/AgentDeckMenuBarIcon.imageset/AgentDeckMenuBarIcon@2x.png")
	}

	func testStandardAboutPanelMetadataAndApplicationIconArePresent() throws {
		let info = try XCTUnwrap(Bundle.main.infoDictionary)
		XCTAssertEqual(info["CFBundleDisplayName"] as? String, "AgentDeck")
		XCTAssertEqual(info["CFBundleIdentifier"] as? String, Bundle.main.bundleIdentifier)
		XCTAssertTrue(Bundle.main.bundleIdentifier?.hasPrefix("com.kitdine.agentdeck") == true)
		XCTAssertFalse(try XCTUnwrap(info["CFBundleShortVersionString"] as? String).isEmpty)
		XCTAssertFalse(try XCTUnwrap(info["CFBundleVersion"] as? String).isEmpty)
		XCTAssertFalse(try XCTUnwrap(info["NSHumanReadableCopyright"] as? String).isEmpty)
		XCTAssertEqual(info["CFBundleIconName"] as? String, "AppIcon")
		XCTAssertNotNil(NSImage(named: NSImage.applicationIconName))

		let existingWindows = Set(NSApp.windows.map(ObjectIdentifier.init))
		let options = MenuBarItemController.aboutPanelOptions()
		XCTAssertNotNil(options[.applicationIcon] as? NSImage)
		NSApp.orderFrontStandardAboutPanel(options: options)
		let about = try XCTUnwrap(NSApp.windows.first { !existingWindows.contains(ObjectIdentifier($0)) })
		defer { about.close() }
		XCTAssertTrue(about.isVisible)
		let content = try XCTUnwrap(about.contentView)
		let aboutPNG = try renderedViewPNG(content)
		XCTAssertGreaterThan(aboutPNG.count, 5_000)
		add(renderingAttachment(aboutPNG, named: "AgentDeck About — built bundle candidate @2x"))
	}

	func testWorkSignalCapturedAndLegacyDetailRenderingsAreAttached() async throws {
		let capturedHost = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let capturedModel = await makeModel(host: capturedHost)
		await capturedModel.coordinator.refresh()
		let legacyHost = StubDesktopHost(behavior: .envelope(WireFixture.envelope(includeWorkSignals: false)))
		let legacyModel = await makeModel(host: legacyHost)
		await legacyModel.coordinator.refresh()

		let summaryDark = SessionsPanelView(panel: capturedModel.sessionsPanel)
			.environment(\.colorScheme, .dark)
			.tint(DesktopVisualTheme.accent)
			.foregroundStyle(DesktopVisualTheme.text)
			.background(DesktopVisualTheme.background)
		let activityLight = SessionsPanelView(
			panel: capturedModel.sessionsPanel,
			initialNavigation: WorkSignalNavigationState(detail: .activity, expandedActivityKind: "coding")
		)
		.environment(\.colorScheme, .light)
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
		let activityDark = SessionsPanelView(
			panel: capturedModel.sessionsPanel,
			initialNavigation: WorkSignalNavigationState(detail: .activity, expandedActivityKind: "coding")
		)
		.environment(\.colorScheme, .dark)
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
		let workflowLight = SessionsPanelView(
			panel: capturedModel.sessionsPanel,
			initialNavigation: WorkSignalNavigationState(detail: .workflow)
		)
		.environment(\.colorScheme, .light)
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
		let workflowDark = SessionsPanelView(
			panel: capturedModel.sessionsPanel,
			initialNavigation: WorkSignalNavigationState(detail: .workflow)
		)
		.environment(\.colorScheme, .dark)
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
		let toolingLight = SessionsPanelView(
			panel: capturedModel.sessionsPanel,
			initialNavigation: WorkSignalNavigationState(detail: .tooling)
		)
		.environment(\.colorScheme, .light)
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
		let toolingDark = SessionsPanelView(
			panel: capturedModel.sessionsPanel,
			initialNavigation: WorkSignalNavigationState(detail: .tooling)
		)
		.environment(\.colorScheme, .dark)
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
		let legacyLight = SessionsPanelView(
			panel: legacyModel.sessionsPanel,
			initialNavigation: WorkSignalNavigationState(detail: .activity)
		)
		.environment(\.colorScheme, .light)
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)

		let renderings: [(String, Data)] = try [
			("summary-dark", renderedViewPNG(summaryDark, size: NSSize(width: 396, height: 620))),
			("activity-light", renderedViewPNG(activityLight, size: NSSize(width: 396, height: 620))),
			("activity-dark", renderedViewPNG(activityDark, size: NSSize(width: 396, height: 620))),
			("workflow-light", renderedViewPNG(workflowLight, size: NSSize(width: 396, height: 420))),
			("workflow-dark", renderedViewPNG(workflowDark, size: NSSize(width: 396, height: 420))),
			("tooling-light", renderedViewPNG(toolingLight, size: NSSize(width: 396, height: 420))),
			("tooling-dark", renderedViewPNG(toolingDark, size: NSSize(width: 396, height: 420))),
			("legacy-light", renderedViewPNG(legacyLight, size: NSSize(width: 396, height: 220))),
		]
		for (name, png) in renderings {
			XCTAssertGreaterThan(png.count, 4_000, "\(name) should contain rendered surface content")
			add(renderingAttachment(png, named: "Work signals 420 pt — \(name) — \(DesktopLocale.current.identifier) @2x"))
		}
	}

	/// Native renderings of the final session-scope surface: every state that
	/// changes layout, at 420 pt, in both
	/// themes. Each must lay out real content, and each is attached for review.
	func testSessionScopeStatesRenderAt420InBothThemes() async throws {
		let override: [String: Any] = ["value": "work", "binding_status": "matched", "binding_limited": false, "applied": true]
		let rows = [
			WireFixture.scopeRecent(id: "task-01", project: "agent-deck", effective: "work", override: override, revision: 2),
			WireFixture.scopeRecent(id: "child-1", project: "a-project-name-long-enough-to-need-truncation", reason: "task_child_unconfirmed"),
			WireFixture.scopeRecent(id: "old-01", project: "research", first: NSNull(), last: NSNull()),
		]
		let ready = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(sessionScope: .custom(
			WireFixture.sessionScopeView(sessions: 3, projects: 2, knownDurationMS: 2_700_000, missing: 1, unknownCount: 2, recent: rows))))))
		await ready.coordinator.refresh()
		let views = WireFixture.fixtureScopeViews()
		let failingReader = StubSessionScopeReader { $0.scope == .auxiliary ? .failure(.nonZeroExit(1)) : .view(views[$0]!) }
		let failed = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())), sessionScopeReader: failingReader)
		await failed.coordinator.refresh()
		failed.beginSessionScopePresentation()
		failed.chooseSessionScope(.auxiliary)
		await failed.synchronizeSessionScope()
		let legacy = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(sessionScope: .absent))))
		await legacy.coordinator.refresh()
		let unconfirmed = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(sessionScope: .custom(
			WireFixture.unavailableSessionScopeView(reason: "default_unconfirmed", defaults: WireFixture.unconfirmedDefault, selection: nil))))))
		await unconfirmed.coordinator.refresh()
		XCTAssertEqual(ready.sessionsPanel.scope.state, .ready)
		XCTAssertEqual(failed.sessionsPanel.scope.notice?.canRetry, true)
		XCTAssertEqual(legacy.sessionsPanel.scope.state, .legacy)
		XCTAssertEqual(unconfirmed.sessionsPanel.scope.state, .defaultUnknown)

		let states: [(String, SessionsPanelModel, String?, CGFloat, Int)] = [
			("ready", ready.sessionsPanel, nil, 900, 12_000),
			("detail", ready.sessionsPanel, ready.sessionsPanel.scope.rows.first?.id, 760, 10_000),
			("failed", failed.sessionsPanel, nil, 900, 10_000),
			("legacy", legacy.sessionsPanel, nil, 200, 3_000),
			("default-unknown", unconfirmed.sessionsPanel, nil, 200, 3_000),
		]
		for (name, panel, detail, height, minimum) in states {
			let width = CGFloat(420)
			for scheme in [ColorScheme.light, .dark] {
				let view = SessionsPanelView(panel: panel, initialDetailID: detail)
					.padding(MenuBarGeometry.padding)
					.environment(\.colorScheme, scheme)
					.tint(DesktopVisualTheme.accent)
					.foregroundStyle(DesktopVisualTheme.text)
					.background(DesktopVisualTheme.background)
				let png = try renderedViewPNG(view, size: NSSize(width: width, height: height))
				XCTAssertGreaterThan(png.count, minimum, "\(name) \(Int(width)) \(scheme)")
				add(renderingAttachment(png, named: "Session scope — \(name) — \(Int(width))pt — \(scheme) @2x"))
			}
		}
	}

	/// ASC-DM-R3-F1: the scope note, now naming both data domains, stays within
	/// the native width in both shipped languages. The selection lists no
	/// session yet carries work signals — the state the note explains.
	func testClientFiltersKeepEveryTargetInsideTheAvailableWidth() async throws {
		for width: CGFloat in [220, 420] {
			let available = width - 2 * MenuBarGeometry.padding
			for language in ["en", "zh-Hans"] {
				for largeValues in [false, true] {
					for largeType in [false, true] {
						let values = largeValues ? ["≈US$12,345.67", "≈US$6,234.56", "≈US$6,111.11"]
							: language == "en" ? ["$1.44", "$1.44", "$0.10"] : ["US$1.44", "US$1.44", "US$0.10"]
						let options = [
							FilterOption(id: "all", label: language == "en" ? "All" : "全部", value: values[0]),
							FilterOption(id: "codex", label: "Codex", value: values[1]),
							FilterOption(id: "claude", label: "Claude", value: values[2]),
							FilterOption(id: "antigravity", label: "Antigravity", value: largeValues ? "≈US$345.67" : "—"),
						]
						let capture = ClientFilterBoundsCapture()
						let root = MenuBarClientFilters(options: options, selectedID: "all", select: { _ in })
							.environment(\.dynamicTypeSize, largeType ? .accessibility3 : .large)
							.frame(width: available)
							.onPreferenceChange(ClientFilterFramesPreferenceKey.self) { capture.update($0) }
						let hosting = NSHostingView(rootView: root)
						hosting.frame = NSRect(x: 0, y: 0, width: available, height: 240)
						hosting.layoutSubtreeIfNeeded()
						_ = try renderedViewPNG(hosting)
						let clock = ContinuousClock()
						let deadline = clock.now.advanced(by: .seconds(2))
						while capture.frames.count < options.count, clock.now < deadline {
							try await Task.sleep(for: .milliseconds(5))
							hosting.layoutSubtreeIfNeeded()
						}
						let label = "\(language), \(width)pt, large values \(largeValues), large type \(largeType)"
						let frames = capture.frames
						XCTAssertEqual(Set(frames.keys), Set(options.map(\.id)), label)
						if let all = frames["all"], let agy = frames["antigravity"] {
							if width == 220 { XCTAssertNotEqual(all.midY, agy.midY, label) }
							else { XCTAssertEqual(all.midY, agy.midY, accuracy: 0.5, label) }
						}
						for option in options {
							guard let frame = frames[option.id] else { continue }
							XCTAssertGreaterThanOrEqual(frame.minX, -0.5, "\(option.id): \(label)")
							XCTAssertLessThanOrEqual(frame.maxX, available + 0.5, "\(option.id): \(label)")
							XCTAssertGreaterThan(frame.width, 0, label)
							XCTAssertGreaterThanOrEqual(frame.height, MenuBarGeometry.rowMinimumHeight, label)
						}
					}
				}
			}
		}
	}

	func testSessionScopeNoteFits420PointsInBothLanguages() async throws {
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let view = WireFixture.sessionScopeView(sessions: 0, projects: 0, knownDurationMS: 0, unknownCount: 0, recent: [])
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let width = 420
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(sessionScope: .custom(view)))))
			await model.coordinator.refresh()
			model.selectedPanel = .sessions
			XCTAssertEqual(model.sessionsPanel.scope.state, .ready, language)
			XCTAssertTrue(model.sessionsPanel.scope.rows.isEmpty, language)
			XCTAssertEqual(model.sessionsPanel.workSignals.state, .captured, language)
			let hosting = NSHostingView(rootView: MenuBarSurfaceView(model: model))
			hosting.frame = NSRect(x: 0, y: 0, width: CGFloat(width), height: 900)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			XCTAssertLessThanOrEqual(hosting.fittingSize.width, CGFloat(width) + 1, "\(language) \(width)")
			let png = try renderedViewPNG(hosting)
			XCTAssertGreaterThan(png.count, 8_000, "\(language) \(width)")
			add(renderingAttachment(png, named: "Session scope note — \(language) — \(width)pt"))
		}
	}

	func testApprovedDarkPopoverAndSettingsRenderingsAreAttached() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: WireFixture.warningHealth)))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		let multiTargetHost = StubDesktopHost(
			behavior: .envelope(WireFixture.envelope(candidates: [WireFixture.multiTargetCandidate]))
		)
		let multiTargetModel = await makeModel(host: multiTargetHost)
		await multiTargetModel.coordinator.refresh()

		let popover = MenuBarSurfaceView(model: model, height: MenuBarGeometry.maximumHeight)
			.environment(\.colorScheme, .dark)
		let settings = SettingsPaneView(pane: .general, preferences: model.preferences, quotaSettings: makeQuotaSettingsController(preferences: model.preferences), telemetrySettings: makeTelemetrySettingsController(), scrolls: false)
			.environment(\.colorScheme, .dark)
		let hoveredRhythmCell = try XCTUnwrap(model.rhythmBlock.cells.max { $0.tokens < $1.tokens })
		let hoveredCalendarBucket = try XCTUnwrap(model.rhythmBlock.calendar.first)
		let rhythmHover = RhythmBlockView(
			block: model.rhythmBlock,
			initialHover: RhythmHoverState(
				hourCellID: hoveredRhythmCell.id,
				calendarBucketID: hoveredCalendarBucket.id
			)
		)
		.environment(\.colorScheme, .dark)
		let popoverPNG = try renderedViewPNG(popover, size: NSSize(width: 420, height: 760))
		let rhythmHoverPNG = try renderedViewPNG(rhythmHover, size: NSSize(width: 396, height: 520))
		model.selectedPanel = .breakdown
		let breakdownPNG = try renderedViewPNG(
			MenuBarSurfaceView(model: model, height: MenuBarGeometry.maximumHeight).environment(\.colorScheme, .dark),
			size: NSSize(width: 420, height: 760)
		)
		model.selectedPanel = .sessions
		let sessionsPNG = try renderedViewPNG(
			MenuBarSurfaceView(model: model, height: MenuBarGeometry.maximumHeight).environment(\.colorScheme, .dark),
			size: NSSize(width: 420, height: 760)
		)
		model.selectedPanel = .usage
		let settingsPNG = try renderedViewPNG(settings, size: NSSize(width: 460, height: 400))
		multiTargetModel.showProviderPicker()
		let providerSize = NSSize(width: 420, height: 760)
		let providersPNG = try renderedViewPNG(MenuBarSurfaceView(model: multiTargetModel).environment(\.colorScheme, .dark),
			size: providerSize)
		let option = try XCTUnwrap(multiTargetModel.providerPicker?.groups.first?.readyOptions.first)
		multiTargetModel.selectProviderTarget(ProviderSwitchTarget(option))
		XCTAssertEqual(multiTargetModel.providerPicker?.confirmingTarget, ProviderSwitchTarget(option))
		let providerTargetsPNG = try renderedViewPNG(MenuBarSurfaceView(model: multiTargetModel).environment(\.colorScheme, .dark),
			size: providerSize)

		XCTAssertGreaterThan(popoverPNG.count, 10_000)
		XCTAssertGreaterThan(rhythmHoverPNG.count, 8_000)
		XCTAssertGreaterThan(breakdownPNG.count, 10_000)
		XCTAssertGreaterThan(sessionsPNG.count, 10_000)
		XCTAssertGreaterThan(settingsPNG.count, 5_000)
		XCTAssertGreaterThan(providersPNG.count, 3_000)
		XCTAssertGreaterThan(providerTargetsPNG.count, 2_000)
		add(renderingAttachment(popoverPNG, named: "AgentDeck popover — approved dark candidate @2x"))
		add(renderingAttachment(rhythmHoverPNG, named: "AgentDeck rhythm — visible hover readout @2x"))
		add(renderingAttachment(breakdownPNG, named: "AgentDeck breakdown — prototype palette candidate @2x"))
		add(renderingAttachment(sessionsPNG, named: "AgentDeck sessions — producer duration candidate @2x"))
		add(renderingAttachment(settingsPNG, named: "AgentDeck settings — approved dark candidate @2x"))
		add(renderingAttachment(providersPNG, named: "AgentDeck provider picker — same popover @2x"))
		add(renderingAttachment(providerTargetsPNG, named: "AgentDeck provider picker — inline confirmation @2x"))
	}

	func testLightAttributionAndSessionsRenderingsAreAttached() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: WireFixture.warningHealth)))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()

		model.selectedPanel = .attribution
		let attributionPNG = try renderedViewPNG(
			MenuBarSurfaceView(model: model, height: MenuBarGeometry.maximumHeight).environment(\.colorScheme, .light),
			size: NSSize(width: 420, height: 760)
		)
		model.selectedPanel = .sessions
		let sessionsPNG = try renderedViewPNG(
			MenuBarSurfaceView(model: model, height: MenuBarGeometry.maximumHeight).environment(\.colorScheme, .light),
			size: NSSize(width: 420, height: 760)
		)

		XCTAssertGreaterThan(attributionPNG.count, 10_000)
		XCTAssertGreaterThan(sessionsPNG.count, 10_000)
		add(renderingAttachment(attributionPNG, named: "AgentDeck attribution — light visual-contract candidate @2x"))
		add(renderingAttachment(sessionsPNG, named: "AgentDeck sessions — light visual-contract candidate @2x"))
	}

	/// Health follows the prototype's `HealthDetail`: a warning glyph before the
	/// title, the checks inside one card, a bordered copy button and the
	/// prototype's footer sentence. Set AGENTDECK_HEALTH_RENDER_DIR to keep the
	/// pictures for comparison with `prototype/specimens/v080-menubar/health-*`.
	func testHealthDetailFollowsThePrototypeChrome() async throws {
		let directory = ProcessInfo.processInfo.environment["AGENTDECK_HEALTH_RENDER_DIR"].flatMap { $0.isEmpty ? nil : URL(fileURLWithPath: $0, isDirectory: true) }
		if let directory { try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true) }
		let previousLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer { if let previousLocale { setenv("AGENTDECK_TEST_LOCALE", previousLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") } }

		// The prototype's `priceTimeMissing` state: two passed checks and the catalog-time warning.
		let health: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": 1, "warnings": 1, "errors": 0, "checks": [
			["name": "state_permissions", "status": "ok"],
			["name": "database", "status": "ok"],
			["name": "price_freshness", "status": "warning", "code": "price_catalog_age_unknown", "reason": "price_catalog_time_missing",
			 "resource": "price_catalog", "action_kind": "update_prices", "recovery_command": "agentdeck price update",
			 "last_update_outcome": "none"],
		]]
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health))))
		await model.coordinator.refresh()
		model.showsHealthDetail = true

		// The footer is the prototype's own sentence in both languages.
		let prototype = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("prototype/src/i18n.js")
		let source = try String(contentsOf: prototype, encoding: .utf8)
		let pattern = try NSRegularExpression(pattern: #"healthNote: "([^"]*)","#)
		let notes = pattern.matches(in: source, range: NSRange(source.startIndex..., in: source)).compactMap {
			Range($0.range(at: 1), in: source).map { String(source[$0]) }
		}
		XCTAssertEqual(notes.count, 2, "the prototype keeps one Chinese and one English footer")

		for (language, width, note) in [("zh-Hans", CGFloat(420), notes.first), ("en", 420, notes.last)] {
			for palette in [HealthPalette.dark, .light] {
				setenv("AGENTDECK_TEST_LOCALE", language, 1)
				let context = "\(language) \(palette.name)"
				XCTAssertEqual(model.healthDetail.source, note, language)
				let hosting = NSHostingView(rootView: HealthDetailView(model: model)
					.frame(width: width, height: 460)
					.background(DesktopVisualTheme.background)
					.environment(\.colorScheme, palette.scheme))
				hosting.appearance = NSAppearance(named: palette.appearance)
				hosting.frame = NSRect(x: 0, y: 0, width: width, height: 460)
				let png = try renderedViewPNG(hosting)
				if let directory {
					try png.write(to: directory.appendingPathComponent("health-detail-\(language)-\(palette.name)-\(Int(width)).png"), options: .atomic)
				}
				add(renderingAttachment(png, named: "Health detail \(context) \(Int(width)) @2x"))

				let bitmap = try XCTUnwrap(NSBitmapImageRep(data: png))
				XCTAssertGreaterThan(headerPixels(of: bitmap, width: width, near: palette.warning), 10, "\(context): the title carries the warning glyph")
				// The card's surface differs from the page behind it.
				XCTAssertGreaterThan(pixels(of: bitmap, near: palette.surface, tolerance: 2), bitmap.pixelsWide * bitmap.pixelsHigh / 4 / 10,
					"\(context): the checks sit in one card")

				let button = try XCTUnwrap(healthCopyButtons(hosting).first, context)
				XCTAssertEqual(button.title, language == "en" ? "Copy update command" : "复制更新命令")
				XCTAssertEqual(button.layer?.borderWidth, 1, "\(context): the copy button has the prototype's 1 pt border")
				XCTAssertEqual(button.layer?.cornerRadius, 6, context)
				XCTAssertEqual(hex(button.layer?.backgroundColor), palette.raisedHex, "\(context): the copy button sits on the raised surface")
				XCTAssertEqual(hex(button.layer?.borderColor), palette.lineHex, "\(context): the border is the line color")
			}
		}

		// One mounted button follows the appearance it is in, both ways.
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let hosting = NSHostingView(rootView: HealthDetailView(model: model).frame(width: 420, height: 460))
		hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 460)
		hosting.appearance = NSAppearance(named: .aqua)
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		let mounted = try XCTUnwrap(healthCopyButtons(hosting).first)
		for palette in [HealthPalette.light, .dark, .light] {
			hosting.appearance = NSAppearance(named: palette.appearance)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			XCTAssertTrue(healthCopyButtons(hosting).first === mounted, "switching appearance keeps the control")
			XCTAssertEqual(hex(mounted.layer?.backgroundColor), palette.raisedHex, "switched to \(palette.name)")
			XCTAssertEqual(hex(mounted.layer?.borderColor), palette.lineHex, "switched to \(palette.name)")
		}
	}

	/// Copying the session ID turns the button's symbol into a `checkmark`,
	/// which SwiftUI marks selected; the button must not report itself selected.
	func testSessionCopyButtonNeverReportsItselfSelected() async throws {
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer { if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") } }
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		model.selectPanel(.sessions)
		let row = try XCTUnwrap(model.sessionsPanel.scope.rows.first)
		let label = t(DesktopCopy.sessionCopyID)
		for (name, copied) in [("idle", nil), ("succeeded", true), ("failed", false)] as [(String, Bool?)] {
			var preset = PanelPreset()
			preset.sessionDetail = row.id
			preset.sessionCopy = copied.map { SessionCopyResult(target: .sessionID, succeeded: $0) }
			let host = HostedWindow(rootView: AnyView(MenuBarSurfaceView(model: model, preset: preset)),
				size: NSSize(width: 420, height: MenuBarGeometry.maximumHeight), title: "CopyID-\(name)")
			defer { host.close() }
			try await host.settle()
			let button = try XCTUnwrap(host.nodes.first { $0.role == "AXButton" && $0.label == label }, name)
			XCTAssertEqual(button.selected, false, name)
		}
	}

	/// A failed refresh puts Retry in the header. The age of the data still on
	/// screen must be read in full beside it, however old it has become.
	func testHeaderKeepsTheWholeDataAgeWhenTheRefreshFails() async throws {
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		// The fixtures' `generated_at`, then two minutes, two hours and two days later.
		let generated: TimeInterval = 1_786_615_200
		for language in ["zh-Hans", "en"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			for (age, fails) in [(120.0, false), (2 * 86_400.0, false), (120.0, true), (2 * 3600.0, true), (2 * 86_400.0, true)] {
				let context = "\(language) \(Int(age)) failed=\(fails)"
				let stub = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
				let model = await makeModel(host: stub, now: { Date(timeIntervalSince1970: generated + age) })
				await model.coordinator.refresh()
				if fails {
					stub.behavior = .failure(HelperExecutionError.timedOut)
					await model.coordinator.refresh()
					XCTAssertEqual(model.refreshActionState, .failed, context)
				}
				let text = try XCTUnwrap(model.freshnessText)

				let host = HostedWindow(rootView: AnyView(MenuBarSurfaceView(model: model, height: 760)),
					size: NSSize(width: 420, height: 760), title: "HeaderAge-\(language)-\(Int(age))-\(fails)")
				defer { host.close() }
				try await host.settle()
				// The header's own value overrides each child's, so the words are the label.
				let node = try XCTUnwrap(host.nodes.first { $0.role == "AXStaticText" && $0.label == text }, "\(context): \(text)")
				let ideal = (text as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 11)]).width
				XCTAssertGreaterThanOrEqual(node.frame.width, ideal - 1, "\(context): “\(text)” is cut off")

				// The header says the name in every state, drawn or not.
				let name = t(DesktopCopy.appName)
				XCTAssertEqual(host.nodes.filter { $0.label == name }.count, 1, "\(context): one element names the app")
				// Drawn whole, or not at all: only the English age of two days
				// beside Retry leaves no room for it.
				let brand = host.nodes.first { $0.role == "AXStaticText" && $0.label == name }
				if language == "en", age == 2 * 86_400, fails {
					XCTAssertNil(brand, "\(context): the mark stands alone")
					XCTAssertEqual(host.nodes.first { $0.label == name }?.role, "AXImage", context)
				} else {
					let whole = (name as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 15, weight: .semibold)]).width
					XCTAssertGreaterThanOrEqual(brand?.frame.width ?? 0, whole - 4, "\(context): the name is shown whole")
				}
			}
		}
	}

	/// The title icon says some check did not pass; a running scan and a note of
	/// the snapshot's own are not that.
	func testHealthDetailTitleCarriesTheWarningIconOnlyWhileACheckFails() async throws {
		let ok: [String: Any] = ["name": "database", "status": "ok"]
		let failing: [String: Any] = ["name": "installation", "status": "warning", "code": "not_installed", "recovery_command": "agentdeck install"]
		let scanning: [String: Any] = ["name": "scan_lock", "status": "warning", "resource": "scan", "reason": "lock_live"]
		let cases: [(name: String, checks: [[String: Any]], warnings: [String], icon: Bool)] = [
			("a failing check", [ok, failing], [], true),
			("all checks pass", [ok], [], false),
			("all pass with a snapshot note", [ok], ["unclassified_note"], false),
			("a running scan", [ok, scanning], [], false),
		]
		for item in cases {
			let status = item.icon ? "degraded" : "healthy"
			let health: [String: Any] = ["available": true, "status": status, "healthy": !item.icon,
				"problems": item.icon ? 1 : 0, "warnings": item.icon ? 1 : 0, "errors": 0, "checks": item.checks]
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health, warnings: item.warnings))))
			await model.coordinator.refresh()
			model.showsHealthDetail = true
			if !item.warnings.isEmpty { XCTAssertFalse(model.healthDetail.notes.isEmpty, "the note reaches the page") }
			for palette in [HealthPalette.dark, .light] {
				let hosting = NSHostingView(rootView: HealthDetailView(model: model)
					.frame(width: 420, height: 460)
					.background(DesktopVisualTheme.background)
					.environment(\.colorScheme, palette.scheme))
				hosting.appearance = NSAppearance(named: palette.appearance)
				hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 460)
				let bitmap = try XCTUnwrap(NSBitmapImageRep(data: try renderedViewPNG(hosting)))
				let warm = headerPixels(of: bitmap, width: 420, near: palette.warning)
				if item.icon { XCTAssertGreaterThan(warm, 10, "\(item.name) \(palette.name)") }
				else { XCTAssertEqual(warm, 0, "\(item.name) \(palette.name): no warning glyph beside the title") }
			}
		}
	}

	private struct HealthPalette {
		let name: String
		let appearance: NSAppearance.Name
		let scheme: ColorScheme
		let surface: (Double, Double, Double)
		let warning: (Double, Double, Double)
		let raisedHex: String
		let lineHex: String

		static let light = HealthPalette(name: "light", appearance: .aqua, scheme: .light, surface: (255, 255, 255),
			warning: (116, 80, 14), raisedHex: "#F2F5F9", lineHex: "#DDE3EC")
		static let dark = HealthPalette(name: "dark", appearance: .darkAqua, scheme: .dark, surface: (20, 25, 34),
			warning: (217, 151, 26), raisedHex: "#1A202A", lineHex: "#262E3A")
	}

	private func pixels(of bitmap: NSBitmapImageRep, near target: (Double, Double, Double), tolerance: Double, below limit: Int? = nil) -> Int {
		var count = 0
		for y in stride(from: 0, to: min(limit ?? bitmap.pixelsHigh, bitmap.pixelsHigh), by: 2) {
			for x in stride(from: 0, to: bitmap.pixelsWide, by: 2) {
				guard let color = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.sRGB) else { continue }
				if abs(Double(color.redComponent) * 255 - target.0) <= tolerance,
					abs(Double(color.greenComponent) * 255 - target.1) <= tolerance,
					abs(Double(color.blueComponent) * 255 - target.2) <= tolerance { count += 1 }
			}
		}
		return count
	}

	/// One health row or list on white in the light appearance.
	private func lightBitmap<Content: View>(_ view: Content, width: CGFloat = 300, height: CGFloat) throws -> NSBitmapImageRep {
		let hosting = NSHostingView(rootView: view.frame(width: width, height: height, alignment: .top)
			.background(Color.white).environment(\.colorScheme, .light))
		hosting.appearance = NSAppearance(named: .aqua)
		hosting.frame = NSRect(x: 0, y: 0, width: width, height: height)
		return try XCTUnwrap(NSBitmapImageRep(data: try renderedViewPNG(hosting)))
	}

	/// 0–255 sRGB of every pixel between two fractions of the width.
	private func rgb(_ bitmap: NSBitmapImageRep, from: Double = 0, to: Double = 1) -> [(r: Double, g: Double, b: Double)] {
		var result = [(r: Double, g: Double, b: Double)]()
		for y in 0..<bitmap.pixelsHigh {
			for x in Int(Double(bitmap.pixelsWide) * from)..<Int(Double(bitmap.pixelsWide) * to) {
				guard let color = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.sRGB) else { continue }
				result.append((Double(color.redComponent) * 255, Double(color.greenComponent) * 255, Double(color.blueComponent) * 255))
			}
		}
		return result
	}

	private func inked(_ pixels: [(r: Double, g: Double, b: Double)]) -> Int {
		pixels.filter { min($0.r, $0.g, $0.b) < 245 }.count
	}

	private func healthRow(name: String = "", status: String = "", severity: NoticeSeverity?, cause: String? = nil) -> HealthCheckRow {
		HealthCheckRow(id: "row", name: name, status: status, severity: severity, recovery: nil, code: nil,
			count: nil, supportedCount: nil, cause: cause, recoveryProse: nil)
	}

	/// The prototype's `.list-row`: no leading icon, the status word in its tone.
	func testHealthStatusWordCarriesTheToneWithoutARowIcon() throws {
		let tones: [(NoticeSeverity?, (Double, Double, Double))] = [
			(nil, (35, 120, 67)), (.warning, (116, 80, 14)), (.error, (165, 57, 55)),
		]
		for (severity, tone) in tones {
			let bitmap = try lightBitmap(HealthCheckRowView(row: healthRow(status: "MMMM", severity: severity)), height: 32)
			XCTAssertGreaterThan(pixels(of: bitmap, near: tone, tolerance: 12), 5, "status tone for \(String(describing: severity))")
			XCTAssertEqual(inked(rgb(bitmap, to: 0.5)), 0, "nothing leads an unnamed row")
			XCTAssertGreaterThan(inked(rgb(bitmap, from: 0.5)), 0, "the status word is drawn")
		}
	}

	/// The prototype badges no row whose own prose states the number. Other rows
	/// keep the badge, the only place their count is shown.
	func testHealthRowBadgesOnlyACountItsProseDoesNotState() throws {
		for (code, badged) in [("schema_ahead", false), ("hook_deliveries_dropped", false), ("extension_stale_inventory", true)] {
			let row = HealthCheckRow(id: "row", name: "", status: "", severity: .warning, recovery: nil, code: code,
				count: 99, supportedCount: nil, cause: nil, recoveryProse: nil)
			let bitmap = try lightBitmap(HealthCheckRowView(row: row), height: 32)
			XCTAssertEqual(inked(rgb(bitmap, to: 0.5)) > 0, badged, code)
		}
	}

	/// An expandable row draws no chevron beside its status word, and its prose is dim.
	func testHealthExpandableRowHasNoChevronAndDimProse() throws {
		let row = healthRow(severity: .warning, cause: "MMMM MMMM")
		let closed = try lightBitmap(HealthCheckRowView(row: row, initiallyExpanded: false), height: 80)
		XCTAssertEqual(inked(rgb(closed)), 0, "a closed row without a name or status draws nothing")
		let open = try lightBitmap(HealthCheckRowView(row: row, initiallyExpanded: true), height: 80)
		XCTAssertGreaterThan(pixels(of: open, near: (103, 111, 123), tolerance: 10), 5, "prose is --dim")
		XCTAssertTrue(rgb(open).allSatisfy { max($0.r, $0.g, $0.b) > 90 }, "prose is not the primary text color")
	}

	/// The fold is muted text and a chevron, divided from the row above by a rule.
	func testHealthFoldIsMutedTextUnderARule() async throws {
		let passed: [[String: Any]] = [["name": "database", "status": "ok"], ["name": "state_permissions", "status": "ok"]]
		func model(_ checks: [[String: Any]]) async -> MenuBarViewModel {
			let failing = checks.filter { $0["status"] as? String != "ok" }.count
			let health: [String: Any] = ["available": true, "status": failing == 0 ? "healthy" : "warning", "healthy": failing == 0,
				"problems": failing, "warnings": failing, "errors": 0, "checks": checks]
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health))))
			await model.coordinator.refresh()
			return model
		}
		let fold = try lightBitmap(HealthCheckListView(model: await model(passed)), height: 32)
		// The darkest ink of the label itself: --muted is 93, --dim 103 and the
		// primary text color far darker. The chevron beyond it is --dim.
		let darkest = try XCTUnwrap(rgb(fold, to: 0.9).map(\.r).min())
		XCTAssertEqual(darkest, 93, accuracy: 4, "fold text is --muted")
		// A secondary-gray row icon is neutral; the muted text and dim chevron are not.
		XCTAssertEqual(rgb(fold).filter { $0.r < 170 && abs($0.b - $0.r) < 6 }.count, 0, "no icon leads the fold")
		XCTAssertGreaterThan(inked(rgb(fold, from: 0.9)), 0, "the fold keeps its chevron")
		XCTAssertEqual(pixels(of: fold, near: (232, 237, 244), tolerance: 2), 0, "a closed fold that stands alone draws no rule")

		let both = try lightBitmap(HealthCheckListView(model: await model([["name": "launchservices", "status": "warning"]] + passed)), height: 80)
		XCTAssertGreaterThan(pixels(of: both, near: (232, 237, 244), tolerance: 2), both.pixelsWide / 3, "a rule divides the fold from the check above")
	}

	/// The prototype's `.detail-head button` is the accent blue.
	func testHealthBackButtonIsTheAccentBlue() async throws {
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())))
		await model.coordinator.refresh()
		model.showsHealthDetail = true
		let bitmap = try lightBitmap(HealthDetailView(model: model), width: 420, height: 200)
		XCTAssertGreaterThan(pixels(of: bitmap, near: (47, 103, 196), tolerance: 12, below: 44 * bitmap.pixelsWide / 420), 5)
	}

	/// Pixels of the warning color in the 44 pt header band, where the title is.
	private func headerPixels(of bitmap: NSBitmapImageRep, width: CGFloat, near target: (Double, Double, Double)) -> Int {
		pixels(of: bitmap, near: target, tolerance: 30, below: Int(44 * CGFloat(bitmap.pixelsWide) / width))
	}

	private func healthCopyButtons(_ view: NSView) -> [NSButton] {
		((view as? NSButton).map { $0.identifier?.rawValue.hasPrefix("health.copy.") == true ? [$0] : [] } ?? [])
			+ view.subviews.flatMap(healthCopyButtons)
	}

	private func hex(_ color: CGColor?) -> String? {
		guard let color, let resolved = NSColor(cgColor: color)?.usingColorSpace(.sRGB) else { return nil }
		return String(format: "#%02X%02X%02X", Int((resolved.redComponent * 255).rounded()),
			Int((resolved.greenComponent * 255).rounded()), Int((resolved.blueComponent * 255).rounded()))
	}

	private func renderedViewPNG<Content: View>(_ content: Content, size: NSSize) throws -> Data {
		let hosting = NSHostingView(rootView: content)
		hosting.frame = NSRect(origin: .zero, size: size)
		return try renderedViewPNG(hosting)
	}

	private func renderedViewPNG(_ view: NSView) throws -> Data {
		view.layoutSubtreeIfNeeded()
		view.displayIfNeeded()
		let representation = try XCTUnwrap(view.bitmapImageRepForCachingDisplay(in: view.bounds))
		view.cacheDisplay(in: view.bounds, to: representation)
		return try XCTUnwrap(representation.representation(using: .png, properties: [:]))
	}

	private func renderAt2x(_ image: NSImage) throws -> (bitmap: NSBitmapImageRep, png: Data) {
		let width = Int(image.size.width * 2)
		let height = Int(image.size.height * 2)
		let bitmap = try XCTUnwrap(NSBitmapImageRep(
			bitmapDataPlanes: nil,
			pixelsWide: width,
			pixelsHigh: height,
			bitsPerSample: 8,
			samplesPerPixel: 4,
			hasAlpha: true,
			isPlanar: false,
			colorSpaceName: .deviceRGB,
			bytesPerRow: 0,
			bitsPerPixel: 0
		))
		bitmap.size = image.size
		let context = try XCTUnwrap(NSGraphicsContext(bitmapImageRep: bitmap))
		NSGraphicsContext.saveGraphicsState()
		NSGraphicsContext.current = context
		context.imageInterpolation = .high
		image.draw(in: NSRect(origin: .zero, size: image.size))
		NSGraphicsContext.restoreGraphicsState()

		let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
		return (bitmap, png)
	}

	private func alphaBounds(in bitmap: NSBitmapImageRep) -> NSRect {
		var minimumX = bitmap.pixelsWide
		var minimumY = bitmap.pixelsHigh
		var maximumX = -1
		var maximumY = -1
		for y in 0 ..< bitmap.pixelsHigh {
			for x in 0 ..< bitmap.pixelsWide {
				guard (bitmap.colorAt(x: x, y: y)?.alphaComponent ?? 0) > 0.1 else { continue }
				minimumX = min(minimumX, x)
				minimumY = min(minimumY, y)
				maximumX = max(maximumX, x)
				maximumY = max(maximumY, y)
			}
		}
		guard maximumX >= minimumX, maximumY >= minimumY else { return .zero }
		return NSRect(
			x: minimumX,
			y: minimumY,
			width: maximumX - minimumX + 1,
			height: maximumY - minimumY + 1
		)
	}

	private func clearedAlphaPixelCount(from normal: NSBitmapImageRep, to badged: NSBitmapImageRep) -> Int {
		var count = 0
		for y in 0 ..< normal.pixelsHigh {
			for x in 0 ..< normal.pixelsWide {
				let normalAlpha = normal.colorAt(x: x, y: y)?.alphaComponent ?? 0
				let badgedAlpha = badged.colorAt(x: x, y: y)?.alphaComponent ?? 0
				if normalAlpha > 0.5, badgedAlpha < 0.1 {
					count += 1
				}
			}
		}
		return count
	}

	private func renderingAttachment(_ data: Data, named name: String) -> XCTAttachment {
		let attachment = XCTAttachment(data: data, uniformTypeIdentifier: "public.png")
		attachment.name = name
		attachment.lifetime = .keepAlways
		return attachment
	}

	func testQuotaCardHeaderShowsOnlyTheNewestReadingsAge() throws {
		let panel = QuotaPanelView(clients: [])
		let now = Date()
		for (language, justNow, hourAgo) in [("en", "Just now", "1 h ago"), ("zh-Hans", "刚刚", "1 小时前")] {
			try withQuotaLocale(language) {
				for (client, source) in [("codex", "codex_app_server"), ("claude", "claude_statusline")] {
					let name = t(client == "codex" ? DesktopCopy.quotaSourceCodexAppServer : DesktopCopy.quotaSourceClaudeStatusLine)
					let fresh = try quotaClient(client, extra: ["source": source, "observed_at": quotaStamp(-10, from: now)])
					let freshCaption = panel.headerCaption(fresh, now: now)
					XCTAssertEqual(freshCaption.text, justNow)
					XCTAssertEqual(freshCaption.help, name + " · " + justNow)

					// Each row says whether it expired; the title keeps the plain age.
					let old = try quotaClient(client, extra: ["source": source, "observed_at": quotaStamp(-3800, from: now), "stale": true, "failure": "probe_failed"])
					let oldCaption = panel.headerCaption(old, now: now)
					XCTAssertEqual(oldCaption.text, hourAgo)
					XCTAssertEqual(oldCaption.help, name + " · " + hourAgo)

					let never = try quotaClient(client, extra: ["source": source, "observed_at": NSNull()])
					XCTAssertEqual(panel.headerCaption(never, now: now), .init(time: "—", source: nil), "a title has no standalone source name")
					let off = try quotaClient(client, extra: ["source": source, "observed_at": quotaStamp(-10, from: now), "stale": true, "failure": "probe_disabled"])
					XCTAssertEqual(panel.headerCaption(off, now: now), .init(time: "—", source: nil), "reading off shows no time")
					let failed = try quotaClient(client, extra: ["source": source, "observed_at": quotaStamp(-10, from: now), "failure": "probe_failed",
						"windows": [[String: Any]](), "tightest_window_key": NSNull()])
					XCTAssertEqual(panel.headerCaption(failed, now: now), .init(time: "—", source: nil), "a failed attempt is no reading")
					let unknown = try quotaClient(client, extra: ["source": "future_source", "observed_at": quotaStamp(-3800, from: now), "stale": true])
					XCTAssertEqual(panel.headerCaption(unknown, now: now).help, hourAgo)
				}
			}
		}
	}

	// Codex PR #5 second review, P2: a Codex limit's primary and secondary
	// windows share the same vendor label, so the label alone cannot tell a
	// 5-hour row from a 7-day row for the same limit.
	func testQuotaWindowLabelAppendsTheSpanRatherThanReplacingItWithTheVendorLabel() throws {
		let panel = QuotaPanelView(clients: [])
		let labeled = try JSONDecoder().decode(
			DesktopSubscriptionWindowV1.self,
			from: JSONSerialization.data(withJSONObject: [
				"key": "codex", "label": "GPT-5.3-Codex-Spark", "window_minutes": 300,
				"window_minutes_reason": NSNull(), "used_percent": 12, "resets_at": NSNull(),
			])
		)
		XCTAssertEqual(panel.windowLabel(labeled), "GPT-5.3-Codex-Spark · " + t(DesktopCopy.quotaWindowHours, Int64(5)))

		let unlabeled = try JSONDecoder().decode(
			DesktopSubscriptionWindowV1.self,
			from: JSONSerialization.data(withJSONObject: [
				"key": "five_hour", "label": NSNull(), "window_minutes": 300,
				"window_minutes_reason": NSNull(), "used_percent": 22, "resets_at": NSNull(),
			])
		)
		XCTAssertEqual(panel.windowLabel(unlabeled), t(DesktopCopy.quotaWindowHours, Int64(5)))
	}

	func testEveryWindowRowShowsItsOwnReadingTime() throws {
		let panel = QuotaPanelView(clients: [])
		let now = Date()
		func window(source: String?, observedAt: String?) throws -> DesktopSubscriptionWindowV1 {
			try JSONDecoder().decode(
				DesktopSubscriptionWindowV1.self,
				from: JSONSerialization.data(withJSONObject: [
					"key": "five_hour", "label": NSNull(), "window_minutes": 300,
					"window_minutes_reason": NSNull(), "used_percent": 22, "resets_at": NSNull(),
					"observed_at": observedAt as Any, "source": source as Any,
				])
			)
		}

		for client in ["codex", "claude"] {
			let card = try quotaClient(client, extra: ["observed_at": quotaStamp(-130, from: now)])
			let sameAge = try window(source: "claude_statusline", observedAt: quotaStamp(-131, from: now))
			XCTAssertEqual(panel.windowCaption(card, sameAge, now: now)?.text, panel.headerCaption(card, now: now).text,
				"a row repeats the title's age rather than leaving its own out")
			let older = try window(source: "claude_statusline", observedAt: quotaStamp(-190, from: now))
			let caption = try XCTUnwrap(panel.windowCaption(card, older, now: now))
			XCTAssertEqual(caption.text, t(DesktopCopy.quotaAgeMinutes, Int64(3)))
			XCTAssertEqual(caption.help, t(DesktopCopy.quotaSourceClaudeStatusLine) + " · " + caption.text)
			let unknown = try window(source: "future_source", observedAt: quotaStamp(-190, from: now))
			XCTAssertEqual(panel.windowCaption(card, unknown, now: now)?.help, caption.text)
			let noTime = try window(source: "claude_statusline", observedAt: nil)
			XCTAssertEqual(panel.windowCaption(card, noTime, now: now)?.time, t(DesktopCopy.quotaAgeMinutes, Int64(2)), "the client's own time covers it")
		}
	}

	// Codex PR #5 ninth review, P2: a flat "%.0f%%" rounded 89.6 up to a
	// displayed "90%" that had not actually crossed the 90% threshold the
	// progress bar's tint and the CLI's own threshold both still correctly
	// evaluate against the raw value.
	func testQuotaPercentTextPreservesPrecisionAtThresholds() {
		let panel = QuotaPanelView(clients: [])
		XCTAssertEqual(panel.quotaPercentText(64), "64%")
		XCTAssertEqual(panel.quotaPercentText(89.6), "89.6%")
		XCTAssertEqual(panel.quotaPercentText(74.6), "74.6%")
		XCTAssertEqual(panel.quotaPercentText(90), "90%")
	}

	// Codex PR #5 eleventh review, P2: a window with no resets_at used to
	// render nothing for it, unlike every other absent field on the card.
	func testWindowResetLabelSaysWhenTheResetIsUnknown() throws {
		let panel = QuotaPanelView(clients: [])
		func window(resetsAt: Any, reason: Any) throws -> DesktopSubscriptionWindowV1 {
			try JSONDecoder().decode(
				DesktopSubscriptionWindowV1.self,
				from: JSONSerialization.data(withJSONObject: [
					"key": "codex", "label": NSNull(), "window_minutes": 300,
					"window_minutes_reason": NSNull(), "used_percent": 40, "resets_at": resetsAt,
					"resets_at_reason": reason,
				])
			)
		}

		let missing = try window(resetsAt: NSNull(), reason: "not_reported")
		for (language, unknown) in [("en", "Reset unknown"), ("zh-Hans", "重置时间未知")] {
			try withQuotaLocale(language) { XCTAssertEqual(panel.windowResetLabel(missing), unknown) }
		}

		// The prototype's countdown: whole minutes, and whole hours past a day,
		// rounded down, beside a spoken form that names its units.
		let now = try XCTUnwrap(DesktopFormat.timestamp("2026-09-18T05:00:00Z"))
		let minute = 60.0, hour = 3600.0, day = 86400.0
		for (language, rows) in [
			("en", [(6 * day + 18 * hour, "resets in 6d18h", "resets in 6 days, 18 hours"), (6 * day + 59 * minute, "resets in 6d", "resets in 6 days"),
				(22 * hour, "resets in 22h", "resets in 22 hours"), (2 * hour + 40 * minute + 59, "resets in 2h40m", "resets in 2 hours, 40 minutes"),
				(day - 1, "resets in 23h59m", "resets in 23 hours, 59 minutes"), (59 * minute, "resets in 59m", "resets in 59 minutes"),
				(30, "resets in 0m", "resets in 0 minutes")]),
			("zh-Hans", [(6 * day + 18 * hour, "6d18h后重置", "6天18小时后重置"), (22 * hour, "22h后重置", "22小时后重置"),
				(2 * hour + 40 * minute, "2h40m后重置", "2小时40分钟后重置")]),
		] {
			try withQuotaLocale(language) {
				for passed in [0.0, -90] {
					let gone = try window(resetsAt: Self.quotaISO.string(from: now.addingTimeInterval(passed)), reason: NSNull())
					XCTAssertNil(panel.windowResetLabel(gone, now: now), "the last period has no countdown")
				}
				for (seconds, text, spoken) in rows {
					let present = try window(resetsAt: Self.quotaISO.string(from: now.addingTimeInterval(seconds)), reason: NSNull())
					XCTAssertEqual(panel.windowResetLabel(present, now: now), text, language)
					XCTAssertEqual(panel.windowResetLabel(present, now: now, spoken: true)?.filter { !$0.isWhitespace }, spoken.filter { !$0.isWhitespace }, language)
				}
			}
		}
	}

	func testQuotaCardHidesAnUnreportedPlanAndShowsTheRemainingCount() throws {
		let panel = QuotaPanelView(clients: [])
		let client = try JSONDecoder().decode(
			DesktopSubscriptionClientV1.self,
			from: JSONSerialization.data(withJSONObject: [
				"client": "codex", "applicable": true, "applicable_reason": NSNull(),
				"source": "codex_app_server", "observed_at": "2026-09-10T09:58:00Z",
				"stale": false, "attribution_confirmed": true,
				"plan": NSNull(), "plan_reason": "not_reported", "windows": [],
				"tightest_window_key": NSNull(), "reset_allowance": NSNull(),
				"reset_allowance_reason": NSNull(), "observed_reset_at": NSNull(), "failure": NSNull(),
			])
		)
		XCTAssertNil(panel.planUnavailableLabel(client), "an unreported plan has no row")

		// Codex PR #5 ninth review, P2: this used to require client ==
		// "codex", so an applicable Claude client with figures -- whose
		// planReason is always .notReported (C6: Claude never reports a
		// plan) -- silently dropped the required row.
		let claudeClient = try JSONDecoder().decode(
			DesktopSubscriptionClientV1.self,
			from: JSONSerialization.data(withJSONObject: [
				"client": "claude", "applicable": true, "applicable_reason": NSNull(),
				"source": "claude_statusline", "observed_at": "2026-09-10T09:58:00Z",
				"stale": false, "attribution_confirmed": true,
				"plan": NSNull(), "plan_reason": "not_reported", "windows": [],
				"tightest_window_key": NSNull(), "reset_allowance": NSNull(),
				"reset_allowance_reason": "not_reported", "observed_reset_at": NSNull(), "failure": NSNull(),
			])
		)
		XCTAssertNil(panel.planUnavailableLabel(claudeClient), "an unreported plan has no row")

		let allowance = try JSONDecoder().decode(
			DesktopResetAllowanceV1.self,
			from: JSONSerialization.data(withJSONObject: [
				"remaining": 3, "remaining_reason": NSNull(),
				"total": NSNull(), "total_reason": "not_reported", "credits": [],
			])
		)
		let summary = panel.allowanceSummary(try XCTUnwrap(allowance.remaining))
		XCTAssertEqual(summary, t(DesktopCopy.quotaLeft, Int64(3)))
	}

	// Codex PR #5 fifth review, P2: a successful probe that legitimately
	// returns no windows (Codex's explicit-empty `rateLimitsByLimitId: {}`)
	// has a current observed_at and no failure; the card must report that as
	// not_reported, not collapse it into never_probed as if nothing had run.
	func testQuotaCardReportsSuccessfulEmptyResponseAsNotReportedRatherThanNeverProbed() throws {
		func client(observedAt: String?) throws -> DesktopSubscriptionClientV1 {
			let json: [String: Any] = [
				"client": "codex", "applicable": true, "applicable_reason": NSNull(),
				"source": observedAt == nil ? NSNull() : "codex_app_server",
				"observed_at": observedAt as Any, "stale": false, "attribution_confirmed": true,
				"plan": NSNull(), "plan_reason": NSNull(), "windows": [],
				"tightest_window_key": NSNull(), "reset_allowance": NSNull(),
				"reset_allowance_reason": NSNull(), "observed_reset_at": NSNull(), "failure": NSNull(),
			]
			let data = try JSONSerialization.data(withJSONObject: json)
			return try JSONDecoder().decode(DesktopSubscriptionClientV1.self, from: data)
		}

		let panel = QuotaPanelView(clients: [])
		let probedEmpty = try client(observedAt: "2026-09-18T02:00:00Z")
		XCTAssertEqual(panel.primaryReason(probedEmpty), .notReported, "a successful, empty observation must not read as never probed")

		let neverProbed = try client(observedAt: nil)
		XCTAssertEqual(panel.primaryReason(neverProbed), .neverProbed, "no observed_at at all is still never probed")
	}
}

@MainActor
private final class RefreshControlIdentityCapture {
	var identity: UUID?
}

@MainActor
private final class SharedUsageContextPresenceCapture {
	var isPresent = false
}

private struct SharedUsageContextPresenceProbe<Content: View>: View {
	let content: Content
	let capture: SharedUsageContextPresenceCapture

	var body: some View {
		content
			.onPreferenceChange(SharedUsageContextPresencePreferenceKey.self) { capture.isPresent = $0 }
	}
}

private struct RefreshControlIdentityProbe<Content: View>: View {
	let content: Content
	let capture: RefreshControlIdentityCapture

	var body: some View {
		content
			.onPreferenceChange(RefreshControlIdentityPreferenceKey.self) { capture.identity = $0 }
	}
}

@MainActor
final class SchemaSignalAcceptanceTests: XCTestCase {
	private static func fixtureHome(in environment: [String: String]) throws -> String {
		guard environment["AGENTDECK_TEST_SCHEMA_ACCEPTANCE"] == "1" else {
			throw XCTSkip("Schema acceptance matrix is opt-in; skipping is not manual acceptance evidence")
		}
		guard let home = environment["AGENTDECK_TEST_HOME"],
			home.hasPrefix("/private/tmp/agentdeck-menubar-acceptance.")
		else {
			throw XCTSkip("Explicit schema acceptance requires an isolated Home configured before App startup")
		}
		return home
	}

	func testSchemaSignalMatrixEntryIsExplicitAndIsolated() throws {
		let home = "/private/tmp/agentdeck-menubar-acceptance.fixture"
		let skipped: [[String: String]] = [
			[:], ["AGENTDECK_TEST_HOME": home],
			["AGENTDECK_TEST_SCHEMA_ACCEPTANCE": "1"],
			["AGENTDECK_TEST_SCHEMA_ACCEPTANCE": "1", "AGENTDECK_TEST_HOME": "/tmp/not-an-acceptance-home"],
			["AGENTDECK_TEST_SCHEMA_ACCEPTANCE": "0", "AGENTDECK_TEST_HOME": home],
		]
		for environment in skipped {
			XCTAssertThrowsError(try Self.fixtureHome(in: environment)) { error in
				XCTAssertTrue(error is XCTSkip, "unconfigured entry must skip, not fail")
			}
		}
		XCTAssertEqual(try Self.fixtureHome(in: ["AGENTDECK_TEST_SCHEMA_ACCEPTANCE": "1", "AGENTDECK_TEST_HOME": home]), home)
	}

	func testSchemaSignalNativeMatrix() async throws {
		let home = try Self.fixtureHome(in: ProcessInfo.processInfo.environment)
		let oldLocale = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let oldLocale { setenv("AGENTDECK_TEST_LOCALE", oldLocale, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let repository = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
		let fixture = try Data(contentsOf: repository.appendingPathComponent("desktop/fixtures/v1/snapshot-schema-ahead.json"))
		let envelope = try decodeDesktopWireEnvelopeV1(fixture)
		let directory = URL(fileURLWithPath: home, isDirectory: true).appendingPathComponent("schema-acceptance")
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let width = 420
			XCTAssertEqual(MenuBarGeometry.width, CGFloat(width))
			let host = StubDesktopHost(behavior: .envelope(envelope))
			let transport = StubSwitchTransport(outcome: .failed(code: "state_busy"))
			let model = await makeModel(host: host, transport: transport)
			await model.coordinator.refresh()
			XCTAssertTrue(model.hasSchemaSignal)
			XCTAssertTrue(model.notices.contains { $0.id == "schema" && $0.opensHealthDetail })
			let popover = try ProviderSwitchPopoverTests.Fixture(model: model)
			defer { popover.close() }
			try popover.show()
			let notice = t(DesktopCopy.schemaSignalNotice)
			try await popover.waitForText(notice)
			popover.assertNoSummary()
			try popover.assertHealthEntry(attention: true)
			try await popover.press(label: notice)
			try await popover.waitForText(t(DesktopCopy.schemaSignalCause, Int64(99), Int64(41)))
			try await popover.waitForText(t(DesktopCopy.schemaSignalRecovery))
			XCTAssertTrue(model.showsHealthDetail)
			try await popover.press(label: t(DesktopCopy.healthBack))
			try await popover.waitForText(notice)
			try await popover.press(id: "provider-picker.entry")
			try await popover.waitForText(t(DesktopCopy.schemaSignalSwitchUnavailable))
			XCTAssertTrue(popover.has(id: "provider-picker.current", containing: t(DesktopCopy.pickerProviderUnavailable)))
			try await popover.press(label: t(DesktopCopy.panelUsage))
			try await popover.waitForText(notice)
			for mode in MenuBarValueMode.allCases {
				model.preferences.menuBarValue = mode
				XCTAssertTrue(model.menuBarBadged, "schema badge must survive \(mode)")
				XCTAssertEqual(model.menuBarAccessibilityLabel, t(DesktopCopy.badgedSchemaSignal))
			}
			for large in [false, true] {
				for health in [false, true] {
					model.showsHealthDetail = health
					let label = "\(language)-\(width)-\(large ? "large" : "standard")-\(health ? "health" : "surface")"
					let view = MenuBarSurfaceView(model: model)
						.environment(\.dynamicTypeSize, large ? .accessibility3 : .large)
					let hosting = NSHostingView(rootView: view)
					hosting.frame = NSRect(x: 0, y: 0, width: CGFloat(width), height: 760)
					hosting.layoutSubtreeIfNeeded()
					hosting.displayIfNeeded()
					XCTAssertLessThanOrEqual(hosting.fittingSize.width, CGFloat(width) + 1)
					let bitmap = try XCTUnwrap(hosting.bitmapImageRepForCachingDisplay(in: hosting.bounds))
					hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
					let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
					try png.write(to: directory.appendingPathComponent(label + ".png"))
					let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
					attachment.name = "Schema acceptance \(label)"
					attachment.lifetime = .keepAlways
					add(attachment)
				}
			}
			model.showsHealthDetail = false
			host.behavior = .envelope(WireFixture.envelope())
			await model.coordinator.refresh()
			XCTAssertFalse(model.hasSchemaSignal)
			XCTAssertFalse(model.menuBarBadged)
			XCTAssertFalse(model.notices.contains { $0.id == "schema" })

			// Carry a live confirmation, then a retryable failure, across a schema change.
			try await popover.press(id: "provider-picker.entry")
			try await popover.press(label: "aigocode · work · \(t(DesktopCopy.switchWrapper))")
			let confirm = t(DesktopCopy.pickerConfirm)
			try await popover.waitForText(confirm)
			XCTAssertTrue(try popover.buttonEnabled(confirm))
			let target = try XCTUnwrap(model.pendingConfirmation)
			host.behavior = .envelope(envelope)
			await model.coordinator.refresh()
			try await popover.waitForText(t(DesktopCopy.schemaSignalSwitchUnavailable))
			XCTAssertFalse(try popover.buttonEnabled(confirm))
			model.confirmSwitch()
			XCTAssertEqual(model.pendingConfirmation, target)
			let before = await transport.recordedTargets()
			XCTAssertTrue(before.isEmpty)

			host.behavior = .envelope(WireFixture.envelope())
			await model.coordinator.refresh()
			try await popover.press(label: confirm)
			let retry = t(DesktopCopy.retry)
			try await popover.waitForText(retry)
			XCTAssertTrue(try popover.buttonEnabled(retry))
			host.behavior = .envelope(envelope)
			await model.coordinator.refresh()
			try await popover.waitForText(t(DesktopCopy.schemaSignalSwitchUnavailable))
			XCTAssertFalse(try popover.buttonEnabled(retry))
			model.retrySwitch()
			XCTAssertEqual(model.providerPicker?.operation, .failed(target, code: "state_busy"))
			let after = await transport.recordedTargets()
			XCTAssertEqual(after, [target])
		}
	}
}

@MainActor
private final class QuotaPanelWidthCapture {
	var width: CGFloat = 0
}

// subscription-account-identity task 5 (`menubar-subscription-identity`):
// ux/menubar.md M1–M11 over the producer's additive wire. Pure presentation
// assertions pin selection, wording and spoken order; the hosted renderings
// pin the 420 pt layout. Real VoiceOver speech, SF font
// truncation on a live menu-bar window and Dynamic Type remain task 7's
// native acceptance (ux/menubar.md §9).
@MainActor
extension MenuBarChromeTests {
	private static let quotaISO: ISO8601DateFormatter = {
		let formatter = ISO8601DateFormatter()
		formatter.formatOptions = [.withInternetDateTime]
		return formatter
	}()

	private func quotaStamp(_ offset: TimeInterval, from now: Date) -> String {
		Self.quotaISO.string(from: now.addingTimeInterval(offset))
	}

	private func withQuotaLocale<T>(_ language: String, _ body: () throws -> T) rethrows -> T {
		let old = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		setenv("AGENTDECK_TEST_LOCALE", language, 1)
		defer { if let old { setenv("AGENTDECK_TEST_LOCALE", old, 1) } else { unsetenv("AGENTDECK_TEST_LOCALE") } }
		return try body()
	}

	private func planJSON(_ state: String, name: String? = nil, short: String? = nil, source: String, raw: [(String, String)] = [], reason: String? = nil) -> [String: Any] {
		[
			"state": state, "name": name as Any, "short_name": short as Any,
			"basis": (state == "known" ? "mapping" : state == "raw_only" ? "raw" : nil) as String? as Any,
			"source": source, "raw": raw.map { ["field": $0.0, "value": $0.1] }, "reason": reason as Any,
		]
	}

	/// One identity object as the producer emits it: every key present.
	private func identityJSON(
		state: String,
		freshness: String,
		currentUntil: String? = nil,
		observedAt: String? = nil,
		attemptedAt: String? = nil,
		unknownReason: String? = nil,
		email: String? = nil,
		orgKind: String? = nil,
		orgName: String? = nil,
		plan: [String: Any]? = nil,
		association: String? = nil,
		source: String
	) -> [String: Any] {
		[
			"state": state, "unknown_reason": unknownReason as Any, "freshness": freshness,
			"current_until": currentUntil as Any, "observed_at": observedAt as Any,
			"attempted_at": (attemptedAt ?? observedAt) as Any, "failure": unknownReason == "never_probed" ? NSNull() : unknownReason as Any,
			"failure_at": NSNull(), "source": source, "email_masked": email as Any,
			"organization_kind": orgKind as Any, "organization_name": orgName as Any,
			"plan_display": plan as Any, "quota_association": association as Any,
		]
	}

	/// A quota client; `extra` overrides or adds keys. Leaving a key out of
	/// `extra` and `omit` reproduces the current producer; `omit` removes keys
	/// to reproduce a legacy producer.
	private func quotaClient(
		_ client: String, extra: [String: Any] = [:], omit: Set<String> = [],
		resetsAt: String = "2026-11-19T14:00:00Z"
	) throws -> DesktopSubscriptionClientV1 {
		var json: [String: Any] = [
			"client": client, "applicable": true, "applicable_reason": NSNull(),
			"source": client == "codex" ? "codex_app_server" : "claude_statusline",
			"observed_at": "2026-11-19T10:00:00Z", "stale": false,
			"attribution_confirmed": client == "codex",
			"plan": client == "codex" ? "prolite" : NSNull(), "plan_reason": client == "codex" ? NSNull() : "not_reported",
			"windows": [[
				"key": client == "codex" ? "codex" : "five_hour", "label": NSNull(), "window_minutes": 300,
				"window_minutes_reason": NSNull(), "used_percent": 89, "resets_at": resetsAt,
			]],
			"tightest_window_key": client == "codex" ? "codex" : "five_hour",
			"reset_allowance": NSNull(), "reset_allowance_reason": "not_reported",
			"observed_reset_at": NSNull(), "failure": NSNull(),
			"identity": NSNull(), "quota_context": NSNull(), "failure_detail": NSNull(),
			"plan_display": client == "codex"
				? planJSON("known", name: "ChatGPT Pro 100", short: "Pro 100", source: "codex_rate_limits", raw: [("planType", "prolite")])
				: NSNull(),
		]
		for (key, value) in extra { json[key] = value }
		for key in omit { json.removeValue(forKey: key) }
		return try JSONDecoder().decode(DesktopSubscriptionClientV1.self, from: JSONSerialization.data(withJSONObject: json))
	}

	private func quotaAccessibilityLabels(_ element: Any) -> [String] {
		TestAccessibilityTree.acquire()
		defer { TestAccessibilityTree.release() }
		return collectQuotaAccessibilityLabels(element, depth: 0)
	}

	private func collectQuotaAccessibilityLabels(_ element: Any, depth: Int) -> [String] {
		guard depth < 40, let object = element as? NSObject else { return [] }
		var labels: [String] = []
		if object.responds(to: #selector(NSAccessibilityProtocol.accessibilityLabel)),
			let label = object.perform(#selector(NSAccessibilityProtocol.accessibilityLabel))?.takeUnretainedValue() as? String {
			labels.append(label)
		}
		if object.responds(to: #selector(NSAccessibilityProtocol.accessibilityChildren)),
			let children = object.perform(#selector(NSAccessibilityProtocol.accessibilityChildren))?.takeUnretainedValue() as? [Any] {
			for child in children { labels += collectQuotaAccessibilityLabels(child, depth: depth + 1) }
		}
		return labels
	}

	private func renderedQuotaObservations(_ hosting: NSView, language: String) throws -> [VNRecognizedTextObservation] {
		// Rasterize at a fixed 3x scale rather than the host screen's backing
		// scale; at 1x (as on CI) small caption and CJK glyphs lose detail and
		// cause Vision OCR misreads.
		let scale = 3
		let bitmap = try XCTUnwrap(NSBitmapImageRep(
			bitmapDataPlanes: nil,
			pixelsWide: max(1, Int(ceil(hosting.bounds.width)) * scale),
			pixelsHigh: max(1, Int(ceil(hosting.bounds.height)) * scale),
			bitsPerSample: 8,
			samplesPerPixel: 4,
			hasAlpha: true,
			isPlanar: false,
			colorSpaceName: .deviceRGB,
			bytesPerRow: 0,
			bitsPerPixel: 0
		))
		bitmap.size = hosting.bounds.size
		hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
		let request = VNRecognizeTextRequest()
		request.recognitionLevel = .accurate
		request.usesLanguageCorrection = false
		if language == "zh-Hans" { request.recognitionLanguages = ["zh-Hans", "en-US"] }
		try VNImageRequestHandler(cgImage: try XCTUnwrap(bitmap.cgImage), options: [:]).perform([request])
		return request.results ?? []
	}

	private func renderedQuotaText(_ hosting: NSView, language: String, checkGeometry: Bool = false) throws -> [String] {
		let results = try renderedQuotaObservations(hosting, language: language)
		if checkGeometry {
			// Vision can read a short progress-bar fill as "-"; only text counts.
			let texts = results.compactMap { result -> (frame: CGRect, text: String)? in
				guard let text = result.topCandidates(1).first?.string,
					text.contains(where: { $0.isLetter || $0.isNumber }) else { return nil }
				return (result.boundingBox, text)
			}
			XCTAssertFalse(texts.isEmpty)
			let inset = 10 / hosting.bounds.width
			for (index, (frame, text)) in texts.enumerated() {
				XCTAssertGreaterThanOrEqual(frame.minX, inset, text)
				XCTAssertLessThanOrEqual(frame.maxX, 1 - inset, text)
				for other in texts.dropFirst(index + 1) {
					let overlap = frame.intersection(other.frame)
					let area = overlap.isNull ? 0 : overlap.width * overlap.height
					let smaller = min(frame.width * frame.height, other.frame.width * other.frame.height)
					XCTAssertLessThanOrEqual(area, 0.05 * smaller, "\(text) | \(other.text)")
				}
			}
		}
		let lines = results.compactMap { $0.topCandidates(1).first?.string }
		guard language == "zh-Hans" else { return lines }
		// Vision can return the traditional form of a simplified glyph.
		let simplified = StringTransform("Traditional-Simplified")
		return lines.map { $0.applyingTransform(simplified, reverse: false) ?? $0 }
	}

	/// Shared expiry: an open card without figures relabels a current sign-in
	/// as the last known one at `current_until`, in visible text and in the
	/// spoken identity element, without a new snapshot.
	func testOpenQuotaCardRelabelsExpiredSignIn() async throws {
		let now = Date()
		let stamp = quotaStamp(4, from: now)
		let deadline = try XCTUnwrap(DesktopFormat.timestamp(stamp))
		let client = try quotaClient("claude", extra: ["windows": [[String: Any]](), "tightest_window_key": NSNull(), "identity": identityJSON(
			state: "identified", freshness: "current", currentUntil: stamp,
			observedAt: quotaStamp(-60, from: now), email: "c***e@expiry.example.test",
			source: "claude_auth_status"
		)])
		let language = QuotaIdentityPunctuation.isChinese ? "zh-Hans" : "en"
		let current = "Claude " + t(DesktopCopy.quotaIdentityTitle)
		let lastKnown = "Claude " + t(DesktopCopy.quotaIdentityLastKnown)
		let hosting = NSHostingView(rootView: QuotaPanelView(clients: [client])
			.frame(width: 396)
			.frame(width: 420, height: 440, alignment: .top)
			.background(Color.white)
			.environment(\.colorScheme, .light))
		let bounds = NSRect(x: 0, y: 0, width: 420, height: 440)
		let window = NSWindow(contentRect: bounds, styleMask: [.titled], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = hosting
		window.orderFront(nil)
		defer { window.close() }
		hosting.layoutSubtreeIfNeeded()
		try await Task.sleep(for: .milliseconds(100))

		XCTAssertLessThan(Date(), deadline)
		XCTAssertTrue(quotaAccessibilityLabels(hosting).contains { $0.hasPrefix(current) })
		XCTAssertTrue(try renderedQuotaText(hosting, language: language).joined(separator: " ").contains(t(DesktopCopy.quotaIdentityTitle)))

		let limit = deadline.addingTimeInterval(2)
		var labels = quotaAccessibilityLabels(hosting)
		while Date() < limit && !labels.contains(where: { $0.hasPrefix(lastKnown) }) {
			try await Task.sleep(for: .milliseconds(50))
			labels = quotaAccessibilityLabels(hosting)
		}
		XCTAssertGreaterThanOrEqual(Date(), deadline)
		XCTAssertTrue(labels.contains { $0.hasPrefix(lastKnown) }, "\(labels)")
		XCTAssertFalse(labels.contains { $0.hasPrefix(current) }, "\(labels)")
		let text = try renderedQuotaText(hosting, language: language).joined(separator: " ")
		XCTAssertTrue(text.contains(t(DesktopCopy.quotaIdentityLastKnown)), text)
		XCTAssertFalse(text.contains(t(DesktopCopy.quotaIdentityTitle)), text)
	}

	func testOpenQuotaCardWithdrawsTheExpiredNameAndKeepsTheFigures() async throws {
		let now = Date()
		let stamp = quotaStamp(4, from: now)
		let deadline = try XCTUnwrap(DesktopFormat.timestamp(stamp))
		let client = try quotaClient("codex", extra: ["identity": identityJSON(
			state: "identified", freshness: "current", currentUntil: stamp,
			observedAt: quotaStamp(-60, from: now), email: "a***e@expiry.example.test",
			association: "confirmed", source: "codex_account_read"
		)])
		let language = QuotaIdentityPunctuation.isChinese ? "zh-Hans" : "en"
		let confirmed = t(DesktopCopy.quotaIdentityAssociationConfirmed)
		let unconfirmed = t(DesktopCopy.quotaUnconfirmed)
		let hosting = NSHostingView(rootView: QuotaPanelView(clients: [client])
			.frame(width: 396)
			.frame(width: 420, height: 440, alignment: .top)
			.background(Color.white)
			.environment(\.colorScheme, .light))
		let bounds = NSRect(x: 0, y: 0, width: 420, height: 440)
		let window = NSWindow(contentRect: bounds, styleMask: [.titled], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = hosting
		window.orderFront(nil)
		defer { window.close() }
		hosting.layoutSubtreeIfNeeded()
		try await Task.sleep(for: .milliseconds(100))

		XCTAssertLessThan(Date(), deadline)
		XCTAssertTrue(quotaAccessibilityLabels(hosting).contains { $0.contains(confirmed) })
		XCTAssertFalse(try renderedQuotaText(hosting, language: language).joined(separator: " ").contains(confirmed), "the mark carries it")

		let limit = deadline.addingTimeInterval(2)
		var labels = quotaAccessibilityLabels(hosting)
		while Date() < limit && !labels.contains(unconfirmed) {
			try await Task.sleep(for: .milliseconds(50))
			labels = quotaAccessibilityLabels(hosting)
		}
		XCTAssertGreaterThanOrEqual(Date(), deadline)
		XCTAssertTrue(labels.contains(unconfirmed), "\(labels)")
		XCTAssertFalse(labels.contains { $0.contains(confirmed) || $0.contains("expiry.example.test") }, "\(labels)")
		XCTAssertEqual(client.windows.first?.usedPercent, 89)
		XCTAssertEqual(QuotaPanelView(clients: []).cardRows(client, now: Date(), expiredDeadline: deadline), [.unconfirmed, .window(0)])
	}

	func testWideRawQuotaPlanTruncatesWithoutClippingReadTimeAt420Points() throws {
		try withQuotaLocale("en") {
			let now = Date()
			let observedAt = quotaStamp(-320, from: now)
			let caption = DesktopFormat.readingAge(observedAt, now: now)
			let raw = "Enterprise " + String(repeating: "W", count: 48) + " Tail"
			let client = try quotaClient("codex", extra: [
				"observed_at": observedAt,
				"plan_display": planJSON("raw_only", name: raw, short: raw, source: "codex_rate_limits", raw: [("planType", raw)]),
			], resetsAt: quotaStamp(-6 * 3600, from: now))
			let panel = QuotaPanelView(clients: [client], clock: { now })
			XCTAssertEqual(panel.planPill(client, now: now)?.text, raw)
			let hosting = NSHostingView(rootView: panel.frame(width: 396)
				.frame(width: 420, height: 600, alignment: .top)
				.background(Color.white).environment(\.colorScheme, .light))
			hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 600)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			let lines = try renderedQuotaText(hosting, language: "en")
			let text = lines.joined(separator: " ")
			XCTAssertTrue(text.contains("Enterprise"), text)
			XCTAssertFalse(text.contains("Tail"), text)
			func words(_ value: String) -> [Substring] {
				value.lowercased().split { !$0.isLetter && !$0.isNumber }
			}
			XCTAssertTrue(lines.contains { words($0).contains(words(caption)) }, "Expected \(caption) in \(lines)")
		}
	}

	func testQuotaIdentityHidesOnlyWhenNeitherSideHasProbed() throws {
		try withQuotaLocale("en") {
			let identity = identityJSON(
				state: "unknown", freshness: "last_read", unknownReason: "never_probed", source: "codex_account_read"
			)
			let neverProbed = try quotaClient("codex", extra: [
				"identity": identity, "failure": "never_probed", "observed_at": NSNull(),
				"windows": [], "tightest_window_key": NSNull(),
			])
			XCTAssertNil(QuotaIdentityPresentation.make(neverProbed, now: Date()))
			let quotaAlreadyRead = try quotaClient("codex", extra: ["identity": identity])
			XCTAssertEqual(QuotaIdentityPresentation.make(quotaAlreadyRead, now: Date())?.meta, "Identity not read yet")
		}
	}

	func testQuotaIdentityCurrentAndLastKnownSignInInBothLanguages() throws {
		let now = Date()
		let expected: [String: (title: String, lastKnown: String, unconfirmed: String, confirmed: String, hidden: String)] = [
			"en": ("Signed in", "Last known sign-in", "Not confirmed as the quota account", "Same account as quota", "partly hidden"),
			"zh-Hans": ("当前登录", "上次识别的登录", "与额度的账号关联未确认", "与额度同一账号", "部分隐藏"),
		]
		for (language, copy) in expected {
			try withQuotaLocale(language) {
				let current = try quotaClient("codex", extra: ["identity": identityJSON(
					state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
					observedAt: quotaStamp(-60, from: now), email: "a***e@example.test",
					orgKind: "workspace", orgName: "Acme Research", association: "unconfirmed", source: "codex_account_read"
				)])
				let presented = try XCTUnwrap(QuotaIdentityPresentation.make(current, now: now))
				XCTAssertEqual(presented.lead, .email(label: copy.title, masked: "a***e@example.test", lastKnown: false), language)
				XCTAssertTrue(presented.isCurrent)
				XCTAssertNil(presented.meta)
				XCTAssertEqual(presented.association, copy.unconfirmed, language)
				XCTAssertEqual(presented.organization, t(DesktopCopy.quotaIdentityOrganization, "Acme Research"))
				XCTAssertTrue(presented.accessibilityLabel.hasPrefix("Codex " + copy.title), presented.accessibilityLabel)
				XCTAssertTrue(presented.accessibilityLabel.contains("a \(copy.hidden) e@example.test"), presented.accessibilityLabel)
				XCTAssertFalse(presented.accessibilityLabel.contains("***"), "the spoken name must not read the mask as asterisks")
				XCTAssertTrue(presented.accessibilityLabel.hasSuffix(QuotaIdentityPunctuation.comma + copy.unconfirmed), presented.accessibilityLabel)

				// A confirmed association is only stated while the identity is
				// still current at the rendering instant.
				let confirmed = try quotaClient("codex", extra: ["identity": identityJSON(
					state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
					observedAt: quotaStamp(-60, from: now), email: "a***e@example.test", association: "confirmed", source: "codex_account_read"
				)])
				XCTAssertEqual(QuotaIdentityPresentation.make(confirmed, now: now)?.association, copy.confirmed, language)
				let expiredRender = try XCTUnwrap(QuotaIdentityPresentation.make(confirmed, now: now.addingTimeInterval(601)))
				XCTAssertEqual(expiredRender.association, copy.unconfirmed, "an expired current_until must withdraw the confirmation")
				XCTAssertEqual(expiredRender.lead, .email(label: copy.lastKnown, masked: "a***e@example.test", lastKnown: true))
				XCTAssertNotNil(expiredRender.meta)
				XCTAssertFalse(expiredRender.isCurrent)

				// Keep the last known mailbox and put its read time and reason
				// after the other details.
				let lastRead = try quotaClient("codex", extra: ["identity": identityJSON(
					state: "unknown", freshness: "last_read", observedAt: quotaStamp(-3 * 3600, from: now),
					unknownReason: "probe_failed", email: "a***e@example.test", orgKind: "workspace", orgName: "Acme Research",
					source: "codex_account_read"
				)])
				let last = try XCTUnwrap(QuotaIdentityPresentation.make(lastRead, now: now))
				XCTAssertEqual(last.lead, .email(label: copy.lastKnown, masked: "a***e@example.test", lastKnown: true))
				let relative = DesktopFormat.ago(quotaStamp(-3 * 3600, from: now), now: now)
				XCTAssertEqual(last.meta, t(DesktopCopy.quotaIdentityLastRead, relative) + " · " + t(DesktopCopy.quotaIdentityReasonProbeFailed))
				XCTAssertNil(last.association)
				let spoken = last.accessibilityLabel
				let timeIndex = try XCTUnwrap(spoken.range(of: try XCTUnwrap(last.meta))?.lowerBound)
				let orgIndex = try XCTUnwrap(spoken.range(of: try XCTUnwrap(last.organization))?.lowerBound)
				XCTAssertLessThan(orgIndex, timeIndex, "the last-known read time comes last: \(spoken)")
			}
		}
		XCTAssertEqual(withQuotaLocale("zh-Hans") { t(DesktopCopy.quotaIdentityLastRead, "3小时前") }, "上次读取 · 3小时前")
		XCTAssertEqual(withQuotaLocale("en") { t(DesktopCopy.quotaIdentityLastRead, "3 hours ago") }, "last read 3 hours ago")
	}

	func testQuotaIdentityWithoutMailboxSpeaksTheStateItself() throws {
		let now = Date()
		try withQuotaLocale("en") {
			let signedOut = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "signed_out", freshness: "current", currentUntil: quotaStamp(600, from: now),
				observedAt: quotaStamp(-30, from: now), email: "stale***@example.test", source: "claude_auth_status"
			)])
			let out = try XCTUnwrap(QuotaIdentityPresentation.make(signedOut, now: now))
			XCTAssertEqual(out.lead, .status("Not signed in to a subscription"), "a signed-out state never shows a mailbox")
			XCTAssertNil(out.association, "signed out has no account association")
			XCTAssertNotNil(out.meta)
			XCTAssertNil(out.organization)
			XCTAssertTrue(out.accessibilityLabel.hasPrefix("Claude Not signed in to a subscription"), out.accessibilityLabel)
			XCTAssertFalse(out.accessibilityLabel.contains("stale"))

			let apiKey = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "non_subscription", freshness: "last_read", observedAt: quotaStamp(-7200, from: now), source: "claude_auth_status"
			)])
			let key = try XCTUnwrap(QuotaIdentityPresentation.make(apiKey, now: now))
			XCTAssertEqual(key.lead, .status("Last read · Not a subscription sign-in"))
			XCTAssertTrue(try XCTUnwrap(key.meta).hasPrefix("last read "))

			let codexSignedOut = try quotaClient("codex", extra: ["identity": identityJSON(
				state: "signed_out", freshness: "current", currentUntil: quotaStamp(600, from: now),
				observedAt: quotaStamp(-30, from: now), source: "codex_account_read"
			)])
			let codexOut = try XCTUnwrap(QuotaIdentityPresentation.make(codexSignedOut, now: now))
			XCTAssertEqual(codexOut.lead, .status("Not signed in to a subscription"))
			XCTAssertNil(codexOut.association, "no mailbox, no association row")
			XCTAssertNil(QuotaPanelView(clients: []).withdrawnLabel(codexSignedOut), "Codex sign-out never discards quota (D3)")

			let never = try quotaClient("codex", extra: ["identity": identityJSON(
				state: "unknown", freshness: "last_read", unknownReason: "never_probed", source: "codex_account_read"
			)])
			let unknown = try XCTUnwrap(QuotaIdentityPresentation.make(never, now: now))
			XCTAssertEqual(unknown.lead, .status("Current identity unknown"))
			XCTAssertEqual(unknown.meta, "Identity not read yet")
			XCTAssertEqual(unknown.accessibilityLabel, "Codex Current identity unknown, Identity not read yet")

			let incomparable = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "unknown", freshness: "last_read", unknownReason: "incomparable", source: "claude_auth_status"
			)])
			XCTAssertEqual(QuotaIdentityPresentation.make(incomparable, now: now)?.meta, "Identity fields incomplete")
		}
		try withQuotaLocale("zh-Hans") {
			let apiKey = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "non_subscription", freshness: "current", currentUntil: quotaStamp(600, from: now),
				observedAt: quotaStamp(-30, from: now), source: "claude_auth_status"
			)])
			XCTAssertEqual(QuotaIdentityPresentation.make(apiKey, now: now)?.lead, .status("当前不是订阅登录"))
		}
	}

	func testQuotaIdentityIsHiddenWhenReadingIsOffNotOfficialOrGated() throws {
		let identity = identityJSON(
			state: "identified", freshness: "current", currentUntil: "2099-01-01T00:00:00Z",
			observedAt: "2026-11-19T10:00:00Z", email: "a***e@example.test", source: "codex_account_read"
		)
		let now = Date()
		XCTAssertNil(QuotaIdentityPresentation.make(try quotaClient("codex", extra: ["identity": NSNull()]), now: now), "gate: identity null")
		XCTAssertNil(QuotaIdentityPresentation.make(try quotaClient("codex", omit: ["identity"]), now: now), "legacy producer: no identity key")
		XCTAssertNil(QuotaIdentityPresentation.make(try quotaClient("codex", extra: ["identity": identity, "failure": "probe_disabled", "windows": [], "tightest_window_key": NSNull()]), now: now), "reading off hides any retained identity")
		XCTAssertNil(QuotaIdentityPresentation.make(try quotaClient("codex", extra: ["identity": identity, "applicable": false, "applicable_reason": "not_official", "windows": [], "tightest_window_key": NSNull()]), now: now), "a non-official provider hides any retained identity")
		XCTAssertNotNil(QuotaIdentityPresentation.make(try quotaClient("codex", extra: ["identity": identity]), now: now))
	}

	func testQuotaPlanPillConflictAndLegacyFallback() throws {
		let panel = QuotaPanelView(clients: [])
		let now = Date()
		try withQuotaLocale("en") {
			// M1/Pro 100: the pill shows the compact name; help and the
			// accessibility name carry the full name and the safe raw value.
			let codex = try quotaClient("codex")
			let pill = try XCTUnwrap(panel.planPill(codex))
			XCTAssertEqual(pill.text, "Pro 100")
			XCTAssertEqual(pill.help, "ChatGPT Pro 100 (raw value prolite)")
			XCTAssertNil(panel.planUnavailableLabel(codex))

			// Legacy producer: only a missing `plan_display` key falls back.
			let legacy = try quotaClient("codex", omit: ["plan_display", "identity", "quota_context", "failure_detail"])
			XCTAssertEqual(panel.planPill(legacy)?.text, "prolite")
			let legacyMissing = try quotaClient("codex", extra: ["plan": NSNull(), "plan_reason": "not_reported"], omit: ["plan_display"])
			XCTAssertNil(panel.planPill(legacyMissing))
			XCTAssertNil(panel.planUnavailableLabel(legacyMissing))

			// Explicit null never reads the legacy `plan`.
			let claude = try quotaClient("claude", extra: ["plan": "should-not-show"])
			XCTAssertNil(panel.planPill(claude))
			XCTAssertNil(panel.planUnavailableLabel(claude))

			let unsafe = try quotaClient("codex", extra: ["plan": NSNull(), "plan_display": planJSON("missing", source: "codex_rate_limits", reason: "unsafe_value")])
			XCTAssertNil(panel.planPill(unsafe))
			XCTAssertEqual(panel.planUnavailableLabel(unsafe), "plan value cannot be safely displayed")
			let unreported = try quotaClient("codex", extra: ["plan": NSNull(), "plan_display": planJSON("missing", source: "codex_rate_limits", reason: "not_reported")])
			XCTAssertNil(panel.planUnavailableLabel(unreported))
			let quotaConflict = try quotaClient("codex", extra: ["plan": NSNull(), "plan_display": planJSON("conflict", source: "codex_rate_limits", raw: [("a", "x"), ("b", "y")])])
			XCTAssertNil(panel.planPill(quotaConflict))
			XCTAssertEqual(panel.planUnavailableLabel(quotaConflict), "Plan sources disagree")

			let rawOnly = try quotaClient("codex", extra: ["plan_display": planJSON("raw_only", name: "max", short: "max", source: "codex_rate_limits", raw: [("planType", "max")])])
			XCTAssertEqual(panel.planPill(rawOnly)?.text, "max", "an unknown safe raw value is shown as itself")

			let long = String(repeating: "W", count: 64)
			let longPill = try XCTUnwrap(panel.planPill(try quotaClient("codex", extra: ["plan_display": planJSON("known", name: long, short: long, source: "codex_rate_limits")])))
			XCTAssertEqual(longPill.text, long)

			// Claude's identity-side conflict: row b names the disagreement and
			// help lists both raw values; there is still no pill.
			let conflict = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
				observedAt: quotaStamp(-60, from: now), email: "c***e@example.test", orgKind: "organization", orgName: "Acme",
				plan: planJSON("conflict", source: "claude_auth_status", raw: [("planTier", "pro"), ("subscriptionType", "max")]),
				source: "claude_auth_status"
			)])
			let presented = try XCTUnwrap(QuotaIdentityPresentation.make(conflict, now: now))
			XCTAssertEqual(presented.plan, "Sign-in plan: Plan sources disagree")
			XCTAssertTrue(presented.planWarning)
			XCTAssertEqual(presented.planHelp, "Plan sources disagree (planTier: raw value pro · subscriptionType: raw value max)")
			XCTAssertEqual(presented.organization, "Organization: Acme")

			// The identity area does not repeat the quota-side pill.
			let same = try quotaClient("codex", extra: ["identity": identityJSON(
				state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now),
				email: "a***e@example.test",
				plan: planJSON("known", name: "ChatGPT Pro 100", short: "Pro 100", source: "codex_account_read", raw: [("planType", "prolite")]),
				association: "unconfirmed", source: "codex_account_read"
			)])
			XCTAssertNil(QuotaIdentityPresentation.make(same, now: now)?.plan)
			let claudePro = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now),
				email: "c***e@example.test", plan: planJSON("known", name: "Claude Pro", short: "Pro", source: "claude_auth_status", raw: [("planTier", "pro")]),
				source: "claude_auth_status"
			)])
			let claudeIdentity = try XCTUnwrap(QuotaIdentityPresentation.make(claudePro, now: now))
			XCTAssertEqual(claudeIdentity.plan, "Sign-in plan: Pro")
			XCTAssertTrue(claudeIdentity.accessibilityLabel.contains("Sign-in plan: Claude Pro"), claudeIdentity.accessibilityLabel)
		}
		try withQuotaLocale("zh-Hans") {
			XCTAssertEqual(panel.planPill(try quotaClient("codex"))?.help, "ChatGPT Pro 100（原值 prolite）")
			XCTAssertNil(panel.planUnavailableLabel(try quotaClient("claude")))
			XCTAssertEqual(panel.planUnavailableLabel(try quotaClient("codex", extra: ["plan": NSNull(), "plan_display": planJSON("missing", source: "codex_rate_limits", reason: "unsafe_value")])), "套餐原值不可安全显示")
		}
	}

	func testQuotaWithdrawnWordsInBothLanguages() throws {
		let panel = QuotaPanelView(clients: [])
		let emptied: [String: Any] = ["windows": [], "tightest_window_key": NSNull(), "source": NSNull(), "observed_at": NSNull()]
		let expected: [String: [String: String]] = [
			"en": [
				"context_changed": "Account changed",
				"signed_out": "Signed out",
				"non_subscription": "No subscription",
				"identity_key_reset": "Awaiting verification",
				"from_a_newer_producer": "Quota temporarily unavailable",
			],
			"zh-Hans": [
				"context_changed": "账号已切换",
				"signed_out": "已退出",
				"non_subscription": "非订阅",
				"identity_key_reset": "等待重新确认",
				"from_a_newer_producer": "额度暂不可用",
			],
		]
		for (language, reasons) in expected {
			try withQuotaLocale(language) {
				for (reason, word) in reasons {
					var extra = emptied
					extra["quota_context"] = ["invalidated_at": "2026-11-19T10:00:00Z", "reason": reason]
					let client = try quotaClient("claude", extra: extra)
					XCTAssertEqual(panel.withdrawnLabel(client), word, "\(language) \(reason)")
				}
			}
		}
		// The first new usage after invalidation clears quota_context: windows
		// return and Claude's attribution stays unconfirmed.
		let recovered = try quotaClient("claude")
		XCTAssertNil(panel.withdrawnLabel(recovered))
		XCTAssertFalse(recovered.attributionConfirmed)

		// What the unreadable answer lacked is not said: both failures look alike.
		for detail in ["missing_line", "shape_invalid", "timezone_unresolved"] {
			let unreadable = try quotaClient("claude", extra: emptied.merging(["failure": "parse_failed", "failure_detail": detail]) { $1 })
			XCTAssertEqual(panel.cardRows(unreadable), [.failure, .signIn], detail)
			XCTAssertEqual(panel.titleWord(unreadable), t(DesktopCopy.quotaNoReading), detail)
		}
	}

	/// Quota and identity carry independent times and provenance: the header
	/// keeps the quota source and age, the identity area its own read time.
	func testQuotaAndIdentityTimesStayIndependent() throws {
		let now = Date()
		try withQuotaLocale("en") {
			let quotaObserved = quotaStamp(-5 * 60, from: now)
			let identityObserved = quotaStamp(-2 * 3600, from: now)
			let identityAttempted = quotaStamp(-30, from: now)
			let client = try quotaClient("claude", extra: [
				"observed_at": quotaObserved,
				"identity": identityJSON(
					state: "identified", freshness: "last_read",
					observedAt: identityObserved, attemptedAt: identityAttempted,
					email: "c***e@example.test", source: "claude_auth_status"
				),
			])
			let caption = QuotaPanelView(clients: []).headerCaption(client, now: now)
			XCTAssertEqual(caption.text, t(DesktopCopy.quotaAgeMinutes, Int64(5)))
			let identity = try XCTUnwrap(QuotaIdentityPresentation.make(client, now: now))
			XCTAssertEqual(identity.meta, t(DesktopCopy.quotaIdentityLastRead, DesktopFormat.ago(identityObserved, now: now)))
			XCTAssertNotEqual(identity.meta, t(DesktopCopy.quotaIdentityLastRead, DesktopFormat.ago(identityAttempted, now: now)))
			XCTAssertNotEqual(identity.meta.map { caption.text.contains($0) }, true)
		}
	}

	/// Hosted rendering at 420 pt, in both languages and
	/// themes. Panel A carries the long plan, long mailbox and organization of a
	/// Codex card without figures (M3/M11) beside Claude's withdrawn quota with a
	/// plan conflict (M4/M6); panel B carries `Pro 100` with a current, confirmed
	/// Codex sign-in (M2) beside a recovered Claude card whose sign-in is not
	/// confirmed (M9) and so is not named. The laid-out panel width proves no
	/// long value widens the card, OCR proves `Pro 100` stays one token and the
	/// long values are truncated, and the AX tree proves each identity area is
	/// one element named by the presentation's spoken text.
	func testQuotaIdentityCardsRenderAt420PointsInBothLanguagesAndThemes() throws {
		let long = String(repeating: "W", count: 64)
		let longMailbox = "averyveryverylongmailboxname***e@subdomain.example.org"
		// The view and the expected AX label read the clock when they render, and the
		// whole matrix takes tens of seconds on a loaded host. Stamp each panel set
		// against its own render time so the one-minute ages stay clear of the
		// relative-time rounding boundary.
		func panels() throws -> [(name: String, cards: [DesktopSubscriptionClientV1])] {
			let now = Date()
			return [
				("long-and-discarded", [
					try quotaClient("codex", extra: [
						"windows": [], "tightest_window_key": NSNull(),
						"plan_display": planJSON("known", name: long, short: long, source: "codex_rate_limits", raw: [("planType", "w")]),
						"identity": identityJSON(
							state: "unknown", freshness: "last_read", observedAt: quotaStamp(-3 * 3600, from: now), unknownReason: "probe_failed",
							email: longMailbox, orgKind: "workspace",
							orgName: "Acme Research Workspace With A Long Display Name", association: "unconfirmed", source: "codex_account_read"
						),
					]),
					try quotaClient("claude", extra: [
						"windows": [], "tightest_window_key": NSNull(),
						"quota_context": ["invalidated_at": quotaStamp(-60, from: now), "reason": "context_changed"],
						"identity": identityJSON(
							state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now),
							email: "c***e@example.test", orgKind: "organization", orgName: "Acme",
							plan: planJSON("conflict", source: "claude_auth_status", raw: [("planTier", "pro"), ("subscriptionType", "max")]),
							source: "claude_auth_status"
						),
					]),
				]),
				("pro100-and-recovered", [
					try quotaClient("codex", extra: ["identity": identityJSON(
						state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now),
						email: "a***e@example.test", orgKind: "workspace", orgName: "Acme",
						plan: planJSON("known", name: "ChatGPT Pro 100", short: "Pro 100", source: "codex_account_read", raw: [("planType", "prolite")]),
						association: "confirmed", source: "codex_account_read"
					)]),
					try quotaClient("claude", extra: ["identity": identityJSON(
						state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now),
						email: "c***e@example.test", plan: planJSON("known", name: "Claude Pro", short: "Pro", source: "claude_auth_status", raw: [("planTier", "pro")]),
						source: "claude_auth_status"
					)]),
				]),
			]
		}

		for (language, scheme) in [("en", ColorScheme.light), ("zh-Hans", .dark), ("en", .dark), ("zh-Hans", .light)] {
			try withQuotaLocale(language) {
				for panel in try panels() {
					let width = 420
					let inner = CGFloat(width - 24)
					let measured = QuotaPanelWidthCapture()
					let view = QuotaPanelView(clients: panel.cards)
						.onGeometryChange(for: CGFloat.self, of: { $0.size.width }) { measured.width = $0 }
						.frame(width: inner)
						.padding(.horizontal, 12)
						.frame(width: CGFloat(width), height: 900, alignment: .top)
						.background(scheme == .dark ? Color.black : Color.white)
						.environment(\.colorScheme, scheme)
					let hosting = NSHostingView(rootView: view)
					hosting.frame = NSRect(x: 0, y: 0, width: width, height: 900)
					hosting.layoutSubtreeIfNeeded()
					hosting.displayIfNeeded()
					RunLoop.current.run(until: Date().addingTimeInterval(0.02))
					let label = "\(panel.name) \(language) \(width) \(scheme == .dark ? "dark" : "light")"
					XCTAssertGreaterThan(measured.width, 0, label)
					XCTAssertLessThanOrEqual(measured.width, inner + 1, "\(label): a long plan, mailbox or organization must not widen the card")

					let png = try renderedViewPNG(hosting)
					XCTAssertGreaterThan(png.count, 8_000)
					add(renderingAttachment(png, named: "Quota identity — \(label)"))

					let lines = try renderedQuotaText(hosting, language: language)
					let joined = lines.joined(separator: "\n")
					// Next to the long all-W plan, Vision can read "Codex" in lowercase.
					XCTAssertTrue(joined.localizedCaseInsensitiveContains("Codex") && joined.contains("Claude"), "\(label): \(lines)")
					if panel.name == "pro100-and-recovered" {
						XCTAssertTrue(joined.contains("example.test"), "\(label): \(lines)")
						XCTAssertTrue(lines.contains { $0.contains("Pro 100") }, "\(label): `Pro 100` must render on one line: \(lines)")
						XCTAssertFalse(joined.contains(language == "en" ? "Same account as quota" : "与额度同一账号"), "\(label): \(lines)")
					} else {
						XCTAssertTrue(lines.contains { line in
							guard let start = line.range(of: "avery", options: .caseInsensitive) else { return false }
							return line[start.upperBound...].contains(".org")
						},
							"\(label): middle truncation keeps the same mailbox's start and top-level domain: \(lines)")
						XCTAssertFalse(joined.contains(long), "\(label): the 64-character plan must be truncated")
					}

					let labels = quotaAccessibilityLabels(hosting)
					XCTAssertEqual(labels.filter { $0 == (language == "en" ? "Account changed" : "账号已切换") }.count, panel.name == "long-and-discarded" ? 1 : 0, "\(label): \(labels)")
					for card in panel.cards {
						let accountOnly = QuotaPanelView(clients: []).titleWord(card) != nil
						guard let spoken = QuotaIdentityPresentation.make(card, now: Date(), accountOnly: accountOnly)?.accessibilityLabel else { continue }
						let isShown = QuotaPanelView(clients: []).cardRows(card).contains(.signIn)
						XCTAssertEqual(isShown, !(panel.name == "pro100-and-recovered" && card.client == "claude"), label)
						XCTAssertEqual(labels.contains(spoken), isShown, "\(label): a shown identity area is one AX element named \(spoken); found \(labels)")
						XCTAssertFalse(labels.contains { $0 != spoken && $0.contains("***") }, "\(label): no AX element reads the mask as asterisks")
					}
				}
			}
		}
	}
}

// claude-local-quota task 7 (`claude-quota-native`): ux/menubar.md L1–L6 and
// architecture A3/A6/A13/A15. Presentation assertions pin the source name,
// row d and the two-raw-value plan; the hosted renderings cover L1–L6 at 420 pt in both languages and themes. Live VoiceOver speech is not run.
@MainActor
extension MenuBarChromeTests {
	private func claudeLocalPlanJSON(_ state: String, name: String?, short: String?, raw: [(String, String)]) -> [String: Any] {
		planJSON(state, name: name, short: short, source: "claude_local_config", raw: raw)
	}

	private var maxPlan: [String: Any] {
		claudeLocalPlanJSON("known", name: "Claude Max 5x", short: "Max 5x",
			raw: [("organizationType", "claude_max"), ("organizationRateLimitTier", "default_claude_max_5x")])
	}

	private var teamPlan: [String: Any] {
		claudeLocalPlanJSON("raw_only", name: "claude_team", short: "claude_team",
			raw: [("organizationType", "claude_team"), ("organizationRateLimitTier", "default_claude_team")])
	}

	private func claudeLocalWindowsJSON(now: Date, unproven: Bool, manyModels: Bool) -> [[String: Any]] {
		let cached = quotaStamp(-130, from: now)
		func window(_ key: String, _ label: String?, _ minutes: Int, _ used: Double, source: String = "claude_local_cache", observed: String? = nil) -> [String: Any] {
			["key": key, "label": label as Any, "window_minutes": minutes, "window_minutes_reason": NSNull(),
			 "used_percent": used, "resets_at": quotaStamp(minutes == 300 ? 7230 : 6 * 86400 + 18 * 3600 + 30, from: now),
			 "resets_at_reason": NSNull(),
			 "observed_at": observed ?? cached, "source": source]
		}
		var windows = [
			unproven ? window("five_hour", nil, 300, 10, source: "claude_statusline", observed: quotaStamp(-190, from: now)) : window("five_hour", nil, 300, 10),
			window("seven_day", nil, 10080, 5),
			window("seven_day_model:fable", "Fable", 10080, 0),
		]
		if manyModels { windows.append(window("seven_day_model:opus-5-5-1m-context", "Opus 5.5 (1M context)", 10080, 9)) }
		return windows
	}

	/// One Claude card in a ux/menubar.md L-state, as the producer would emit it.
	private func claudeLocalCard(_ state: String, now: Date, observedResetAt: String? = nil) throws -> DesktopSubscriptionClientV1 {
		let confirmed = ["L1", "L4", "L6"].contains(state)
		var identity = identityJSON(
			state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-120, from: now),
			email: "c***e@example.test", orgKind: "organization", orgName: "Kitdine Labs",
			plan: state == "L4" ? teamPlan : maxPlan, association: confirmed ? "confirmed" : "unconfirmed", source: "claude_local_config"
		)
		if state == "L3" { identity["email_masked"] = "n***w@example.test" }
		var extra: [String: Any] = [
			"source": "claude_local_cache", "observed_at": quotaStamp(-130, from: now), "attribution_confirmed": confirmed,
			"windows": claudeLocalWindowsJSON(now: now, unproven: state == "L2" || state == "L5", manyModels: state == "L5"),
			"tightest_window_key": "seven_day_model:fable", "identity": identity, "observed_reset_at": observedResetAt as Any,
		]
		if state == "L3" {
			extra["windows"] = []
			extra["tightest_window_key"] = NSNull()
			extra["observed_at"] = NSNull()
			extra["quota_context"] = ["invalidated_at": quotaStamp(-60, from: now), "reason": "context_changed"]
		}
		if state == "L6" { extra["failure"] = "probe_failed" }
		return try quotaClient("claude", extra: extra)
	}

	func testUnifiedQuotaSourceNamesInBothLanguages() throws {
		let now = Date()
		let panel = QuotaPanelView(clients: [])
		for (language, sources, rawList) in [
			("en", ["Codex app-server", "Claude local cache", "Claude /usage", "Claude status line"], "raw values a · b"),
			("zh-Hans", ["Codex app-server", "Claude 本地缓存", "Claude /usage", "Claude 状态栏"], "原值 a · b"),
		] {
			try withQuotaLocale(language) {
				XCTAssertEqual(t(DesktopCopy.quotaPlanDisplayRawList, "a · b"), rawList, language)
				for (source, name) in zip(["codex_app_server", "claude_local_cache", "claude_usage_prose", "claude_statusline"], sources) {
					let card = try quotaClient(source == "codex_app_server" ? "codex" : "claude",
						extra: ["source": source, "observed_at": quotaStamp(-130, from: now)])
					let caption = panel.headerCaption(card, now: now)
					XCTAssertEqual(caption.help, name + " · " + caption.text)
				}
			}
		}
	}

	/// ux/menubar.md 「套餐的位置」: the pill, its help and its accessibility name
	/// take the identity's plan only while the sign-in is confirmed and current;
	/// the identity area then drops it and keeps the organization.
	func testPlanPositionFollowsTheConfirmedCurrentIdentity() throws {
		let panel = QuotaPanelView(clients: [])
		let now = Date()
		let expectations = [("en", "Organization: Kitdine Labs", "Sign-in plan: ", "Claude Max 5x (raw value claude_max)"),
			("zh-Hans", "组织: Kitdine Labs", "登录套餐: ", "Claude Max 5x（原值 claude_max）")]
		for (language, organization, prefix, help) in expectations {
			try withQuotaLocale(language) {
				// Confirmed and current: one plan, in the pill.
				for state in ["L1", "L6"] {
					let card = try claudeLocalCard(state, now: now)
					let pill = try XCTUnwrap(panel.planPill(card, now: now), "\(language) \(state)")
					XCTAssertEqual(pill.text, "Max 5x", language)
					XCTAssertEqual(pill.help, help, language)
					let identity = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now))
					XCTAssertNil(identity.plan, "\(language) \(state)")
					XCTAssertEqual(identity.organization, organization)
					XCTAssertFalse(identity.accessibilityLabel.contains(prefix), identity.accessibilityLabel)
				}
				// Unconfirmed, expired, conflict and two raw values: no pill, the row stays.
				let unconfirmed = try claudeLocalCard("L2", now: now)
				XCTAssertNil(panel.planPill(unconfirmed, now: now))
				XCTAssertEqual(try XCTUnwrap(QuotaIdentityPresentation.make(unconfirmed, now: now)).plan, prefix + "Max 5x", language)
				let confirmed = try claudeLocalCard("L1", now: now)
				let later = now.addingTimeInterval(601)
				XCTAssertNil(panel.planPill(confirmed, now: later), "an expired sign-in gives up its pill")
				XCTAssertEqual(try XCTUnwrap(QuotaIdentityPresentation.make(confirmed, now: later)).plan, prefix + "Max 5x", language)
				let deadline = try XCTUnwrap(confirmed.identity.value?.currentUntil.value.flatMap(DesktopFormat.timestamp))
				XCTAssertNil(panel.planPill(confirmed, now: now, expiredDeadline: deadline), "a withdrawn deadline")
				let rawPair = try claudeLocalCard("L4", now: now)
				XCTAssertNil(panel.planPill(rawPair, now: now))
				XCTAssertTrue(try XCTUnwrap(QuotaIdentityPresentation.make(rawPair, now: now)).plan?.contains("claude_team · default_claude_team") == true)
				let conflict = try quotaClient("claude", extra: ["source": "claude_local_cache", "attribution_confirmed": true, "identity": identityJSON(
					state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now), email: "c***e@example.test",
					plan: planJSON("conflict", source: "claude_local_config", raw: [("organizationType", "a"), ("organizationRateLimitTier", "b")]),
					association: "confirmed", source: "claude_local_config")])
				XCTAssertNil(panel.planPill(conflict, now: now))
				XCTAssertEqual(try XCTUnwrap(QuotaIdentityPresentation.make(conflict, now: now)).planWarning, true)
				// No window, no quota to confirm: no pill, and the plan stays in the sign-in line.
				// An unknown quota-side plan state is not replaced by the login plan either.
				for client in ["claude", "codex"] {
					let source = client == "codex" ? "codex_account_read" : "claude_local_config"
					let base: [String: Any] = ["plan": NSNull(), "plan_display": planJSON("missing", source: source, reason: "not_reported"),
						"attribution_confirmed": true, "identity": identityJSON(
							state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now), email: "c***e@example.test",
							plan: planJSON("known", name: "Login plan", short: "Login", source: source), association: "confirmed", source: source)]
					XCTAssertEqual(panel.planPill(try quotaClient(client, extra: base), now: now)?.text, "Login", client)
					for (name, change) in [("no window", ["windows": [[String: Any]](), "tightest_window_key": NSNull()]),
						("unknown state", ["plan_display": planJSON("future", name: "Future", short: "Future", source: source)])] as [(String, [String: Any])] {
						let card = try quotaClient(client, extra: base.merging(change) { _, new in new })
						XCTAssertNil(panel.planPill(card, now: now), "\(client) \(name)")
						let identity = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now))
						XCTAssertEqual(identity.plan, prefix + "Login", "\(client) \(name)")
						XCTAssertEqual(identity.association, t(name == "no window" ? DesktopCopy.quotaIdentityAssociationUnconfirmed
							: DesktopCopy.quotaIdentityAssociationConfirmed), "\(client) \(name)")
					}
				}
				// The quota side's own plan is unchanged, and still first.
				let codex = try quotaClient("codex", extra: ["identity": identityJSON(
					state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now), email: "a***e@example.test",
					plan: planJSON("known", name: "ChatGPT Plus", short: "Plus", source: "codex_account_read", raw: [("planType", "plus")]),
					association: "confirmed", source: "codex_account_read")])
				XCTAssertEqual(panel.planPill(codex, now: now)?.text, "Pro 100")
				XCTAssertEqual(try XCTUnwrap(QuotaIdentityPresentation.make(codex, now: now)).plan, prefix + "Plus")
				for association in ["confirmed", "unconfirmed"] {
					let matching = try quotaClient("codex", extra: ["identity": identityJSON(
						state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
						email: "a***e@example.test",
						plan: planJSON("known", name: "ChatGPT Pro 100", short: "Pro 100", source: "codex_account_read"),
						association: association, source: "codex_account_read")])
					XCTAssertNil(QuotaIdentityPresentation.make(matching, now: now)?.plan)
				}
				// Without a quota-side plan the same rule serves Codex.
				let codexNoPlan = try quotaClient("codex", extra: ["plan": NSNull(), "plan_display": planJSON("missing", source: "codex_rate_limits", reason: "not_reported"), "identity": identityJSON(
					state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now), email: "a***e@example.test",
					plan: planJSON("known", name: "ChatGPT Plus", short: "Plus", source: "codex_account_read", raw: [("planType", "plus")]),
					association: "confirmed", source: "codex_account_read")])
				XCTAssertEqual(panel.planPill(codexNoPlan, now: now)?.text, "Plus")
			}
		}
	}

	/// The rendered card: no not-reported plan row, the pill beside the read
	/// time, no plan at all beside unconfirmed figures, and none after expiry.
	func testPlanPositionOnTheRenderedCard() async throws {
		func seen(_ card: DesktopSubscriptionClientV1, _ language: String, width: CGFloat = 420) throws -> (text: String, labels: [String]) {
			let hosting = NSHostingView(rootView: QuotaPanelView(clients: [card]).frame(width: width - 24).frame(width: width, height: 700, alignment: .top)
				.background(Color.white).environment(\.colorScheme, .light))
			hosting.frame = NSRect(x: 0, y: 0, width: width, height: 700)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			let text = try renderedQuotaText(hosting, language: language).joined(separator: " ").lowercased().filter { !$0.isWhitespace }
			return (text, quotaAccessibilityLabels(hosting))
		}
		for (language, notReported, rowPrefix, source, caption) in [
			("en", "notreported", "Sign-in plan", "localcache", "Claude local cache · 2 min ago"),
			("zh-Hans", "不提供套餐", "登录套餐", "本地缓存", "Claude 本地缓存 · 2 分钟前"),
		] {
			try withQuotaLocale(language) {
				for state in ["L1", "L2", "L3", "L4", "L5", "L6"] {
					let (text, labels) = try seen(claudeLocalCard(state, now: Date()), language)
					XCTAssertFalse(text.contains(notReported), "\(language) \(state): no unreported plan row: \(text)")
					XCTAssertFalse(text.contains("plan·") || text.contains("套餐·"), "\(language) \(state): \(text)")
					XCTAssertEqual(labels.filter { $0.contains(rowPrefix) }.count, state == "L4" ? 1 : 0, "\(language) \(state): \(labels)")
					XCTAssertEqual(labels.filter { $0.contains("Max 5x") }.count, ["L1", "L6"].contains(state) ? 1 : 0, "\(language) \(state): \(labels)")
					if state == "L1" {
						XCTAssertFalse(text.contains(source), "\(language): \(text)")
						XCTAssertEqual(labels.filter { $0 == caption }.count, 4, "\(language): the title and each of the three rows: \(labels)")
					}
				}
			}
		}
		// Crossing current_until on the open card withdraws the pill.
		let now = Date()
		let stamp = quotaStamp(4, from: now)
		let deadline = try XCTUnwrap(DesktopFormat.timestamp(stamp))
		var identity = identityJSON(state: "identified", freshness: "current", currentUntil: stamp, observedAt: quotaStamp(-60, from: now), email: "c***e@example.test",
			plan: maxPlan, association: "confirmed", source: "claude_local_config")
		identity["email_masked"] = "c***e@example.test"
		let card = try quotaClient("claude", extra: ["source": "claude_local_cache", "attribution_confirmed": true, "identity": identity])
		let hosting = NSHostingView(rootView: QuotaPanelView(clients: [card]).frame(width: 396).frame(width: 420, height: 440, alignment: .top)
			.background(Color.white).environment(\.colorScheme, .light))
		let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 420, height: 440), styleMask: [.titled], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = hosting
		window.orderFront(nil)
		defer { window.close() }
		hosting.layoutSubtreeIfNeeded()
		try await Task.sleep(for: .milliseconds(100))
		func namesPlan() -> Bool { quotaAccessibilityLabels(hosting).contains { $0.contains("Max 5x") } }
		XCTAssertLessThan(Date(), deadline)
		XCTAssertTrue(namesPlan(), "confirmed: the plan is in the pill")
		let limit = deadline.addingTimeInterval(3)
		while Date() < limit, namesPlan() { try await Task.sleep(for: .milliseconds(100)) }
		XCTAssertFalse(namesPlan(), "after current_until no plan stands beside the figures: \(quotaAccessibilityLabels(hosting))")
		XCTAssertTrue(quotaAccessibilityLabels(hosting).contains(t(DesktopCopy.quotaUnconfirmed)))
	}

	/// The row is shown only when the count could be read: no reset_allowance,
	/// or one whose remaining is null, shows no row and no replacement text.
	func testOfficialResetsRowAppearsOnlyWithAnAllowance() throws {
		func card(_ client: String, _ extra: [String: Any] = [:]) throws -> DesktopSubscriptionClientV1 {
			try quotaClient(client, extra: ["reset_allowance": NSNull(), "reset_allowance_reason": "not_reported"].merging(extra) { _, new in new })
		}
		func text(_ client: DesktopSubscriptionClientV1, _ language: String) throws -> String {
			let hosting = NSHostingView(rootView: QuotaPanelView(clients: [client]).frame(width: 396).frame(width: 420, height: 420, alignment: .top)
				.background(Color.white).environment(\.colorScheme, .light))
			hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 420)
			hosting.layoutSubtreeIfNeeded()
			hosting.displayIfNeeded()
			return try renderedQuotaText(hosting, language: language).joined(separator: " ").lowercased().filter { !$0.isWhitespace }
		}
		for (language, label, unreported) in [
			("en", "officialresets", "doesnotreport"), ("zh-Hans", "官方重置", "不提供此字段"),
		] {
			try withQuotaLocale(language) {
				// Windows are present, so the figures -- not a primary reason -- are shown.
				for client in ["claude", "codex"] {
					let without = try text(card(client), language)
					XCTAssertTrue(without.contains("89"), "\(client) \(language): the figures are shown: \(without)")
					XCTAssertFalse(without.contains(label), "\(client) \(language): no Official resets row: \(without)")
					XCTAssertFalse(without.contains(unreported), "\(client) \(language): no replacement text: \(without)")
				}
				// An allowance whose count is null reads as unreadable, with or
				// without credits to hover.
				for credits in [[[String: Any]](), [["key": "c", "title": "Credit", "status": "granted", "granted_at": NSNull(), "expires_at": NSNull()]]] {
					for client in ["claude", "codex"] {
						let unreadable = try text(card(client, ["reset_allowance": [
							"remaining": NSNull(), "remaining_reason": "not_reported", "total": NSNull(), "total_reason": "not_reported", "credits": credits,
						] as [String: Any], "reset_allowance_reason": NSNull()]), language)
						XCTAssertTrue(unreadable.contains("89"), "\(client) \(language): \(unreadable)")
						XCTAssertFalse(unreadable.contains(label), "\(client) \(language): no row for an unread count: \(unreadable)")
					}
				}
				// The locally observed reset row stays.
				let observed = try text(card("codex", ["observed_reset_at": "2026-11-15T10:00:00Z"]), language)
				XCTAssertFalse(observed.contains(label), "\(language): \(observed)")
				if language == "en" { XCTAssertTrue(observed.contains("locallyobserved"), observed) }
				let allowance = try text(card("codex", ["reset_allowance": [
					"remaining": 3, "remaining_reason": NSNull(), "total": NSNull(), "total_reason": "not_reported", "credits": [],
				] as [String: Any], "reset_allowance_reason": NSNull()]), language)
				XCTAssertTrue(allowance.contains(label), "\(language): Codex with an allowance keeps the row: \(allowance)")
			}
		}
	}

	/// The real card: an unknown source keeps its reading time and shows no
	/// source name, whichever client it is.
	func testUnknownQuotaSourceCardKeepsItsTime() throws {
		for (language, age, names) in [("en", "3 h ago", ["local cache", "status line", "app-server", "/usage", "unrecognized"]),
			("zh-Hans", "3 小时前", ["本地缓存", "状态栏", "应用服务器", "/usage", "unrecognized"])] {
			try withQuotaLocale(language) {
				let now = Date()
				let card = try quotaClient("claude", extra: [
					"source": "future_quota_source", "observed_at": quotaStamp(-3 * 3600 - 60, from: now), "stale": true, "attribution_confirmed": true,
					"windows": [["key": "five_hour", "label": NSNull(), "window_minutes": 300, "window_minutes_reason": NSNull(), "used_percent": 34, "resets_at": quotaStamp(7200, from: now), "source": "future_quota_source"]],
				])
				XCTAssertEqual(card.source, .unrecognized)
				let hosting = NSHostingView(rootView: QuotaPanelView(clients: [card]).frame(width: 396).frame(width: 420, height: 400, alignment: .top)
					.background(Color.white).environment(\.colorScheme, .light))
				hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 400)
				hosting.layoutSubtreeIfNeeded()
				hosting.displayIfNeeded()
				let seen = try renderedQuotaText(hosting, language: language).joined(separator: " ").lowercased()
				let labels = quotaAccessibilityLabels(hosting)
				XCTAssertEqual(labels.filter { $0 == age }.count, 2, "the title and the row, both without a source: \(labels)")
				for name in names { XCTAssertFalse(seen.contains(name), "\(name): \(seen)") }
			}
		}
	}

	func testBothClientsFollowQuotaAssociation() throws {
		let now = Date()
		for (language, confirmedCopy, unconfirmedCopy) in [
			("en", "Same account as quota", "Not confirmed as the quota account"),
			("zh-Hans", "与额度同一账号", "与额度的账号关联未确认"),
		] {
			try withQuotaLocale(language) {
				let l1 = try XCTUnwrap(QuotaIdentityPresentation.make(try claudeLocalCard("L1", now: now), now: now))
				XCTAssertEqual(l1.association, confirmedCopy, language)
				XCTAssertTrue(l1.accessibilityLabel.hasSuffix(QuotaIdentityPunctuation.comma + confirmedCopy), l1.accessibilityLabel)
				let l2 = try XCTUnwrap(QuotaIdentityPresentation.make(try claudeLocalCard("L2", now: now), now: now))
				XCTAssertEqual(l2.association, unconfirmedCopy, language)
				// L3: the new sign-in is identified but carries no evidenced window.
				let l3 = try XCTUnwrap(QuotaIdentityPresentation.make(try claudeLocalCard("L3", now: now), now: now))
				XCTAssertEqual(l3.association, unconfirmedCopy, language)
				// A confirmation is withdrawn once the identity stops being current.
				let expired = try XCTUnwrap(QuotaIdentityPresentation.make(try claudeLocalCard("L1", now: now), now: now.addingTimeInterval(601)))
				XCTAssertEqual(expired.association, unconfirmedCopy, language)
			}
		}
		// A Claude identity that is not identified carries a null association: no row d.
		try withQuotaLocale("en") {
			let lastKnown = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "unknown", freshness: "last_read", observedAt: quotaStamp(-3600, from: now), unknownReason: "probe_failed",
				email: "c***e@example.test", source: "claude_local_config"
			)])
			XCTAssertNil(QuotaIdentityPresentation.make(lastKnown, now: now)?.association)
			// Both clients hide the association when identity is unknown, even with a retained mailbox.
			let codex = try quotaClient("codex", extra: ["identity": identityJSON(
				state: "unknown", freshness: "last_read", observedAt: quotaStamp(-3600, from: now), unknownReason: "probe_failed",
				email: "a***e@example.test", source: "codex_account_read"
			)])
			XCTAssertNil(QuotaIdentityPresentation.make(codex, now: now)?.association)
		}
	}

	func testClaudeLocalConfigRawOnlyPlanShowsBothRawValues() throws {
		let now = Date()
		for (language, prefix, help, maxHelp) in [
			("en", "Sign-in plan: ", "claude_team (raw values claude_team · default_claude_team)", "Claude Max 5x (raw value claude_max)"),
			("zh-Hans", "登录套餐: ", "claude_team（原值 claude_team · default_claude_team）", "Claude Max 5x（原值 claude_max）"),
		] {
			try withQuotaLocale(language) {
				let l4 = try XCTUnwrap(QuotaIdentityPresentation.make(try claudeLocalCard("L4", now: now), now: now))
				XCTAssertEqual(l4.plan, prefix + "claude_team · default_claude_team", language)
				XCTAssertEqual(l4.planHelp, help, language)
				XCTAssertTrue(l4.planRawPair)
				XCTAssertTrue(l4.accessibilityLabel.contains(prefix + help), "\(language): both raw values are spoken: \(l4.accessibilityLabel)")

				let l2 = try XCTUnwrap(QuotaIdentityPresentation.make(try claudeLocalCard("L2", now: now), now: now))
				XCTAssertEqual(l2.plan, prefix + "Max 5x", language)
				XCTAssertEqual(l2.planHelp, maxHelp, language)
				XCTAssertFalse(l2.planRawPair)
				XCTAssertTrue(l2.accessibilityLabel.contains(prefix + "Claude Max 5x"), l2.accessibilityLabel)
			}
		}
		try withQuotaLocale("en") {
			// Only claude_local_config pairs its raw values; other sources keep the first-raw rule.
			let other = try XCTUnwrap(QuotaPlanPresentation.make(.value(JSONDecoder().decode(DesktopPlanDisplayV1.self, from: JSONSerialization.data(
				withJSONObject: planJSON("raw_only", name: "x", short: "x", source: "codex_rate_limits", raw: [("a", "x"), ("b", "y")])
			))), legacyPlan: nil))
			XCTAssertEqual(other.text, "x")
			XCTAssertEqual(other.help, "x (raw value x)")
			XCTAssertFalse(other.rawPair)
			// A single safe local value stays a single value.
			let single = try XCTUnwrap(QuotaPlanPresentation.make(.value(JSONDecoder().decode(DesktopPlanDisplayV1.self, from: JSONSerialization.data(
				withJSONObject: claudeLocalPlanJSON("raw_only", name: "claude_team", short: "claude_team", raw: [("organizationType", "claude_team")])
			))), legacyPlan: nil))
			XCTAssertEqual(single.text, "claude_team")
			XCTAssertEqual(single.help, "claude_team (raw value claude_team)")
			XCTAssertFalse(single.rawPair)
		}
	}

	func testUnifiedQuotaCardsShareRowOrderAndCollapseWithReadingOff() throws {
		let panel = QuotaPanelView(clients: [])
		let now = Date()
		let allowance: [String: Any] = [
			"remaining": 3, "remaining_reason": NSNull(), "total": NSNull(), "total_reason": "not_reported", "credits": [],
		]
		let shared: [String: Any] = [
			"plan_display": NSNull(), "failure": "probe_failed", "reset_allowance": allowance,
			"observed_reset_at": quotaStamp(-86400, from: now),
			"windows": claudeLocalWindowsJSON(now: now, unproven: true, manyModels: false),
			"tightest_window_key": "five_hour",
		]
		let conflict = planJSON("conflict", source: "codex_rate_limits", raw: [("a", "x"), ("b", "y")])
		let figures: [QuotaPanelView.CardRow] = [.window(0), .window(1), .window(2), .officialResets, .observedReset]
		// The wire confirms Codex here and not Claude, whose card then names no account.
		for (client, expected) in [("codex", [.failure] + figures + [.signIn]), ("claude", [.failure, .unconfirmed] + figures)] as [(String, [QuotaPanelView.CardRow])] {
			XCTAssertEqual(panel.cardRows(try quotaClient(client, extra: shared)), expected, client)
			for notice in [conflict, planJSON("missing", source: "codex_rate_limits", reason: "unsafe_value")] {
				XCTAssertEqual(panel.cardRows(try quotaClient(client, extra: shared.merging(["plan_display": notice]) { _, new in new })),
					client == "claude" ? expected : Array(expected.dropLast()) + [.planNotice, .signIn], "\(client): the plan notice follows the reset rows")
			}
			var overrides = shared
			var unreadable = allowance
			unreadable["remaining"] = NSNull()
			overrides["reset_allowance"] = unreadable
			XCTAssertEqual(panel.cardRows(try quotaClient(client, extra: overrides)), expected.filter { $0 != .officialResets }, client)
			overrides["failure"] = "probe_disabled"
			let off = try quotaClient(client, extra: overrides)
			XCTAssertEqual(panel.cardRows(off), [.empty], client)
			XCTAssertNil(panel.planPill(off))
			overrides = shared
			overrides["applicable"] = false
			XCTAssertEqual(panel.cardRows(try quotaClient(client, extra: overrides)), [], client)
		}
		var discarded = shared
		discarded["quota_context"] = ["invalidated_at": quotaStamp(-30, from: now), "reason": "context_changed"]
		let card = try quotaClient("claude", extra: discarded)
		XCTAssertEqual(panel.cardRows(card), [.signIn])
		XCTAssertEqual(panel.titleWord(card), t(DesktopCopy.quotaAccountChanged))
		XCTAssertNil(panel.planPill(card))
	}

	func testAntigravityCreditsAreNotShownBesideWithdrawnWindows() throws {
		let panel = QuotaPanelView(clients: [])
		var fields: [String: Any] = [
			"observed_at": NSNull(), "windows": [] as [[String: Any]],
			"tightest_window_key": NSNull(),
			"quota_context": ["invalidated_at": "2026-11-19T10:00:00Z", "reason": "non_subscription"],
			"credits_reported": true, "credits_source": "antigravity_credits",
		]
		XCTAssertEqual(panel.cardRows(try quotaClient("antigravity", extra: fields)), [.signIn])

		fields["credits_source"] = NSNull()
		XCTAssertEqual(panel.cardRows(try quotaClient("antigravity", extra: fields)), [.signIn])
	}

	func testAntigravityProducerWindowsKeepTheirAgeAndSourceInTheQuotaCard() throws {
		let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
			.appendingPathComponent("../../../desktop/fixtures/v1/subscription-antigravity.json").standardizedFileURL
		let snapshot = try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: Data(contentsOf: url))
		let client = try XCTUnwrap(snapshot.clients.first { $0.client == "antigravity" })
		let panel = QuotaPanelView(clients: snapshot.clients)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		XCTAssertEqual(client.windows.map(\.key), ["fixture-unknown-percent", "fixture-known-zero"])
		for (language, manual, statusLine, justNow, unknownReset, unreported) in [
			("en", "Antigravity /quota", "Antigravity status line", "Just now", "Reset unknown", "No percentage · 2 min ago"),
			("zh-Hans", "Antigravity /quota", "Antigravity 状态栏", "刚刚", "重置时间未知", "未报告百分比 · 2 分钟前"),
		] {
			try withQuotaLocale(language) {
				let header = panel.headerCaption(client, now: now)
				XCTAssertEqual(header.source, manual)
				XCTAssertEqual(header.text, justNow)
				let older = try XCTUnwrap(panel.windowCaption(client, client.windows[0], now: now))
				XCTAssertEqual(older.source, statusLine)
				XCTAssertEqual(older.text, unreported)
				XCTAssertEqual(panel.windowCaption(client, client.windows[1], now: now)?.text, justNow, "a real zero is a reading")
				XCTAssertEqual(panel.windowResetLabel(client.windows[0], now: now), unknownReset)
			}
		}
	}

	func testUnifiedSignInDetailsForBothClients() throws {
		let now = Date()
		for (language, org, plan, confirmed, unconfirmed) in [
			("en", "Organization: Acme", "Sign-in plan: Plus", "Same account as quota",
				"Not confirmed as the quota account"),
			("zh-Hans", "组织: Acme", "登录套餐: Plus", "与额度同一账号", "与额度的账号关联未确认"),
		] {
			try withQuotaLocale(language) {
				for (client, kind, source) in [("codex", "workspace", "codex_account_read"), ("claude", "organization", "claude_local_config")] {
					@MainActor func identity(_ association: Any, _ overrides: [String: Any] = [:]) throws -> DesktopSubscriptionClientV1 {
						var payload = identityJSON(state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
							observedAt: quotaStamp(-135, from: now), email: "c***e@example.test", orgKind: kind, orgName: "Acme",
							plan: planJSON("known", name: "Plus", short: "Plus", source: source), source: source)
						payload["quota_association"] = association
						payload.merge(overrides) { _, new in new }
						return try quotaClient(client, extra: ["identity": payload, "plan_display": NSNull(),
							"attribution_confirmed": (association as? String) == "confirmed"])
					}

					let current = try identity("confirmed")
					XCTAssertEqual(try XCTUnwrap(QuotaIdentityPresentation.make(current, now: now)).details.map(\.text), [org])
					let notConfirmed = try identity("unconfirmed")
					XCTAssertEqual(try XCTUnwrap(QuotaIdentityPresentation.make(notConfirmed, now: now)).details.map(\.text), [org, plan])
					XCTAssertEqual(QuotaIdentityPresentation.make(current, now: now)?.association, confirmed)
					XCTAssertEqual(QuotaIdentityPresentation.make(notConfirmed, now: now)?.association, unconfirmed)
					let associationMissing = try identity(NSNull())
					XCTAssertEqual(QuotaIdentityPresentation.make(associationMissing, now: now)?.association, unconfirmed)
					let expired = try XCTUnwrap(QuotaIdentityPresentation.make(current, now: now.addingTimeInterval(601)))
					XCTAssertEqual(expired.details.map(\.text), [org, plan, try XCTUnwrap(expired.meta)])
					XCTAssertEqual(expired.association, unconfirmed)
					XCTAssertTrue(expired.accessibilityLabel.hasSuffix(try XCTUnwrap(expired.meta)))

					for state in ["signed_out", "unknown"] {
						let noEmail = try identity(NSNull(), ["state": state, "email_masked": NSNull(), "unknown_reason": "probe_failed"])
						let presentation = try XCTUnwrap(QuotaIdentityPresentation.make(noEmail, now: now))
						XCTAssertNil(presentation.association)
						XCTAssertEqual(presentation.details.map(\.text), [try XCTUnwrap(presentation.meta)])
					}
					let noIdentity = try quotaClient(client, extra: ["identity": NSNull(), "attribution_confirmed": false])
					XCTAssertNil(QuotaIdentityPresentation.make(noIdentity, now: now))

					let unsafe = try identity("confirmed", ["plan_display": planJSON("missing", source: source, reason: "unsafe_value")])
					XCTAssertNil(QuotaPanelView(clients: []).planPill(unsafe, now: now))
					let unsafeSignIn = try XCTUnwrap(QuotaIdentityPresentation.make(unsafe, now: now))
					XCTAssertEqual(unsafeSignIn.plan, t(DesktopCopy.quotaReasonPlanUnsafe))
					XCTAssertTrue(unsafeSignIn.planWarning)
				}
			}
		}
	}

	func testQuotaSignInWrapsWholeItemsAndKeepsThemWithinTheCard() {
		let layout = QuotaIdentityDetailLayout()
		let inner: CGFloat = 420 - 48 // panel and card padding
		for (widths, indices, lastOrigin) in [
			([85, 9, 90, 9, 111], [0, 1, 2, 3, 4], CGPoint(x: 193, y: 0)),
			([140, 9, 140, 9, 130], [0, 1, 2, 4], CGPoint(x: 0, y: 15)),
		] {
			let sizes = widths.map { CGSize(width: $0, height: 13) }
			let result = layout.arrangement(width: inner, sizes: sizes)
			XCTAssertLessThanOrEqual(result.size.width, inner)
			XCTAssertEqual(result.items.map(\.index), indices)
			XCTAssertEqual(result.items.last?.frame.origin, lastOrigin)
			for (index, item) in result.items.enumerated() {
				XCTAssertEqual(item.frame.size, sizes[item.index])
				XCTAssertLessThanOrEqual(item.frame.maxX, inner)
				for other in result.items.dropFirst(index + 1) {
					XCTAssertFalse(item.frame.intersects(other.frame))
				}
			}
		}
	}

	func testQuotaWindowKeepsFittingNamesAndTruncatesOnlyLongNamesAt420() throws {
		try withQuotaLocale("en") {
			let long = "Front" + String(repeating: "W", count: 30) + "Tail"
			for client in ["codex", "claude"] {
				let card = try quotaClient(client, extra: [
					"tightest_window_key": "short",
					"windows": [
						["key": "short", "label": "Fable", "window_minutes": 10080, "used_percent": 5],
						["key": "long", "label": long, "window_minutes": 10080, "used_percent": 10],
					],
				])
				let content = QuotaPanelView(clients: [card]).frame(width: 396).padding(.horizontal, 12)
					.frame(width: 420, height: 460, alignment: .top).background(Color.white)
					.environment(\.colorScheme, .light)
				let hosting = NSHostingView(rootView: content)
				hosting.frame = NSRect(x: 0, y: 0, width: 420, height: 460)
				hosting.layoutSubtreeIfNeeded()
				hosting.displayIfNeeded()
				let text = try renderedQuotaText(hosting, language: "en").joined(separator: " ")
				XCTAssertTrue(text.contains("Fable") && text.contains("Front"), "\(client): \(text)")
				XCTAssertFalse(text.contains("Tail"), "\(client): \(text)")
				XCTAssertEqual(text.components(separatedBy: "7d window").count - 1, 2, "\(client): \(text)")
				XCTAssertTrue(text.contains("5%"), "\(client): \(text)")
				XCTAssertFalse(text.contains("5.0%"), "\(client): \(text)")
				XCTAssertTrue(quotaAccessibilityLabels(hosting).contains(long + " · 7d window"))
			}
		}
	}

	/// What is missing from a card is said quietly, in its muted and dim tones:
	/// in the title line, under it, or in one row with a rule, a label, the word
	/// for why and the reason.
	func testMissingFailureAndAttributionRowsAreQuietInBothClients() throws {
		let directory = ProcessInfo.processInfo.environment["AGENTDECK_QUOTA_RENDER_DIR"].map { URL(fileURLWithPath: $0, isDirectory: true) }
		if let directory { try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true) }
		let now = Date()
		func states(_ client: String) -> [(name: String, extra: [String: Any], parts: [String])] {
			let none: [String: Any] = ["windows": [[String: Any]](), "tightest_window_key": NSNull(), "attribution_confirmed": true]
			let title = t(DesktopCopy.quotaTitle), noReading = t(DesktopCopy.quotaNoReading), failed = t(DesktopCopy.quotaUpdateFailed)
			return [
				("withdrawn", none.merging(["observed_at": NSNull(), "quota_context": ["invalidated_at": quotaStamp(-60, from: now), "reason": "context_changed"]]) { $1 },
					[t(DesktopCopy.quotaAccountChanged)]),
				("never-probed", none.merging(["observed_at": NSNull(), "failure": "never_probed"]) { $1 }, [noReading]),
				("parse-failed", none.merging(["failure": "parse_failed", "failure_detail": "missing_line"]) { $1 },
					[failed]),
				("not-official", none.merging(["applicable": false, "applicable_reason": "not_official"]) { $1 },
					[t(DesktopCopy.quotaNoSubscription)]),
				("reading-off", none.merging(["failure": "probe_disabled"]) { $1 },
					[title, t(DesktopCopy.quotaNotRead), t(DesktopCopy.quotaReasonProbeDisabled)]),
				("plan-notice", ["plan_display": planJSON("missing", source: "codex_rate_limits", reason: "unsafe_value"), "attribution_confirmed": true],
					[t(DesktopCopy.quotaPlan), t(DesktopCopy.quotaUnavailable), t(DesktopCopy.quotaReasonPlanUnsafe)]),
				("probe-failed", ["failure": "probe_failed", "attribution_confirmed": false], [failed]),
				("signed-out", ["attribution_confirmed": false, "identity": identityJSON(state: "signed_out", freshness: "current",
					currentUntil: quotaStamp(600, from: now), observedAt: quotaStamp(-60, from: now), source: "codex_account_read")], [t(DesktopCopy.quotaUnconfirmed)]),
			]
		}
		for language in ["en", "zh-Hans"] {
			try withQuotaLocale(language) {
				for client in ["codex", "claude"] {
					for state in states(client) {
						let name = "\(client) \(state.name) \(language)"
						let window: [String: Any] = ["key": "w", "window_minutes": 1440, "used_percent": 10, "resets_at": quotaStamp(7230, from: now)]
						let card = try quotaClient(client, extra: ["windows": [window], "tightest_window_key": "w"].merging(state.extra) { $1 })
						for (width, scheme) in [(CGFloat(420), ColorScheme.light), (420, .dark)] {
							let hosting = NSHostingView(rootView: QuotaPanelView(clients: [card]).frame(width: width - 24).padding(12)
								.background(DesktopVisualTheme.background).environment(\.colorScheme, scheme))
							hosting.frame = NSRect(x: 0, y: 0, width: width, height: ceil(hosting.fittingSize.height))
							hosting.layoutSubtreeIfNeeded()
							if let directory {
								try renderedViewPNG(hosting).write(to: directory.appendingPathComponent(
									"quota-quiet-\(name.replacingOccurrences(of: " ", with: "-"))-\(scheme == .dark ? "dark" : "light")-\(Int(width)).png"), options: .atomic)
							}
							if !state.parts.isEmpty {
								let labels = quotaAccessibilityLabels(hosting)
								XCTAssertTrue(labels.contains { label in state.parts.allSatisfy(label.contains) }, "\(name): \(labels)")
								if let word = QuotaPanelView(clients: []).titleWord(card) {
									XCTAssertTrue(labels.contains(word), "\(name): \(labels)")
									XCTAssertFalse(labels.contains { $0.contains(t(DesktopCopy.quotaTitle)) }, "\(name): \(labels)")
								}
							}
						}
						// The light card: no warning tone, and no body-text ink in a card without windows.
						let panel = QuotaPanelView(clients: [card])
						let bitmap = try quotaGlyphBitmap(panel.frame(width: 396))
						var warm = 0, dark = 0
						for y in stride(from: 100, to: bitmap.pixelsHigh, by: 2) {
							for x in stride(from: 0, to: bitmap.pixelsWide, by: 2) {
								guard let color = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.sRGB) else { continue }
								if color.redComponent - color.blueComponent > 0.12 { warm += 1 }
								if max(color.redComponent, color.greenComponent, color.blueComponent) < 0.36 { dark += 1 }
							}
						}
						XCTAssertEqual(warm, 0, "\(name): nothing here is a warning")
						if panel.titleWord(card) != nil || panel.cardRows(card).contains(.empty) {
							XCTAssertEqual(dark, 0, "\(name): the row is muted and dim")
						}
					}
				}
			}
		}
		// The rule spans the row, above everything else in it.
		let row = try quotaGlyphBitmap(QuotaMissingRow(label: "Label", value: "Word", reason: "Reason").frame(width: 200))
		for x in stride(from: 8, to: row.pixelsWide - 8, by: 40) {
			let rule = try XCTUnwrap(row.colorAt(x: x, y: 2)?.usingColorSpace(.sRGB))
			XCTAssertLessThan(rule.redComponent, 0.95, "x \(x)")
			XCTAssertGreaterThan(try XCTUnwrap(row.colorAt(x: x, y: 8)?.usingColorSpace(.sRGB)).redComponent, 0.99, "x \(x)")
		}
	}

	func testWindowSpanNamesDaysAndHours() throws {
		let panel = QuotaPanelView(clients: [])
		for (language, spans) in [
			("en", [(300, "5h window"), (10080, "7d window"), (1440, "1d window"), (43200, "30d window"), (60, "1h window"), (720, "12h window"), (90, "2h window"), (2000, "33h window")]),
			("zh-Hans", [(300, "5 小时窗"), (10080, "7 天窗"), (1440, "1 天窗"), (43200, "30 天窗"), (60, "1 小时窗"), (720, "12 小时窗"), (90, "2 小时窗")]),
		] {
			try withQuotaLocale(language) {
				for (minutes, span) in spans {
					for label in [nil, "Fable"] as [String?] {
						let window = try XCTUnwrap(quotaClient("codex", extra: ["tightest_window_key": "w", "windows": [
							["key": "w", "label": label as Any, "window_minutes": minutes, "used_percent": 5]]]).windows.first)
						XCTAssertEqual(panel.windowLabel(window), label.map { $0 + " · " + span } ?? span, language)
					}
				}
			}
		}
	}

	func testNonPositiveWindowMinutesReadAsAMissingSpan() throws {
		let panel = QuotaPanelView(clients: [])
		for (language, missing) in [("en", "Unavailable"), ("zh-Hans", "不可用")] {
			try withQuotaLocale(language) {
				for minutes in [0, -1, -60, -1440, nil] as [Int?] {
					for label in [nil, "Fable"] as [String?] {
						let window = try XCTUnwrap(quotaClient("codex", extra: ["tightest_window_key": "w", "windows": [
							["key": "w", "label": label as Any, "window_minutes": minutes as Any, "used_percent": 5]]]).windows.first)
						XCTAssertEqual(panel.windowLabel(window), label.map { $0 + " · " + missing } ?? missing, "\(language) \(String(describing: minutes))")
					}
				}
			}
		}
	}

	func testResetCreditTimesUseTheCompactCountdown() throws {
		let now = try XCTUnwrap(DesktopFormat.timestamp("2026-09-18T05:00:00Z"))
		let day = 86400.0
		func credits(_ times: [(Double?, Double?)]) throws -> [DesktopResetCreditV1] {
			try XCTUnwrap(quotaClient("codex", extra: ["reset_allowance": [
				"remaining": times.count, "remaining_reason": NSNull(), "total": NSNull(), "total_reason": "not_reported",
				"credits": times.enumerated().map { index, time in
					["key": "c\(index)", "title": "Full reset", "status": "available",
					 "granted_at": time.0.map { quotaStamp($0, from: now) } as Any, "expires_at": time.1.map { quotaStamp($0, from: now) } as Any] as [String: Any]
				}] as [String: Any], "reset_allowance_reason": NSNull()]).resetAllowance?.credits)
		}
		let samples = try credits([(-18 * day, 12 * day), (-5 * day, 6 * day + 18 * 3600), (-2 * 3600, 9600), (-120, -60), (nil, 12 * day), (-40 * day, nil), (nil, nil)])
		let directory = ProcessInfo.processInfo.environment["AGENTDECK_QUOTA_RENDER_DIR"].map { URL(fileURLWithPath: $0, isDirectory: true) }
		for (language, visible, spoken) in [
			("en", ["granted 18 days ago|12d left", "granted 5 days ago|6d18h left", "granted 2 hours ago|2h40m left",
				"granted 2 minutes ago|0m left", "|12d left", "granted 40 days ago|", "|"], "Full reset, granted 18 days ago, 12 days left"),
			("zh-Hans", ["18天前获得|12d后到期", "5天前获得|6d18h后到期", "2小时前获得|2h40m后到期",
				"2分钟前获得|0m后到期", "|12d后到期", "40天前获得|", "|"], "完整重置，18天前获得，12天后到期"),
		] {
			withQuotaLocale(language) {
				func loose(_ text: String) -> String { text.filter { !$0.isWhitespace } }
				let shown = samples.map { CreditPresentation($0, now: now) }
				XCTAssertEqual(shown.map { loose("\($0.granted ?? "")|\($0.state ?? "")") }, visible.map(loose), language)
				XCTAssertEqual(loose(shown[0].spoken), loose(spoken), language)
				// Three days or less stand out.
				XCTAssertEqual(shown.map(\.expiresSoon), [false, false, true, true, false, false, false], language)
			}
		}
	}

	func testCardTimesUseMinutesHoursAndDaysOnly() throws {
		let panel = QuotaPanelView(clients: [])
		let now = Date()
		for (language, samples) in [
			("en", [(0.0, "Just now"), (30, "Just now"), (-58, "Just now"), (-120, "2 min ago"), (-119 * 60, "1 h ago"), (-3 * 3600, "3 h ago"),
				(-86400, "1 d ago"), (-14 * 86400, "14 d ago"), (-75 * 86400, "75 d ago")]),
			("zh-Hans", [(0, "刚刚"), (-58, "刚刚"), (-120, "2 分钟前"), (-119 * 60, "1 小时前"), (-3 * 3600, "3 小时前"),
				(-86400, "1 天前"), (-14 * 86400, "14 天前"), (-75 * 86400, "75 天前")]),
		] as [(String, [(Double, String)])] {
			try withQuotaLocale(language) {
				func loose(_ text: String) -> String { text.filter { !$0.isWhitespace } }
				for (offset, expected) in samples {
					let stamp = quotaStamp(offset, from: now)
					let card = try quotaClient("claude", extra: ["observed_at": stamp, "source": "claude_statusline"])
					let caption = panel.headerCaption(card, now: now)
					XCTAssertEqual(caption.text, expected, language)
					XCTAssertTrue(loose(caption.help).hasSuffix(loose(expected)), "\(language): \(caption.help)")
				}
				// Locally observed reset and the sign-in's last read share the rule.
				let card = try quotaClient("codex", extra: [
					"observed_reset_at": quotaStamp(-14 * 86400, from: now),
					"identity": identityJSON(state: "identified", freshness: "last_read", observedAt: quotaStamp(-21 * 86400, from: now),
						email: "c***e@example.test", source: "codex_account_read"),
				])
				let days = language == "en" ? "14 days ago" : "14天前"
				let meta = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now)?.meta)
				XCTAssertTrue(loose(meta).contains(loose(language == "en" ? "21 days ago" : "21天前")), meta)
				let hosting = NSHostingView(rootView: QuotaPanelView(clients: [card]).frame(width: 396).padding(12).background(Color.white))
				hosting.frame = NSRect(x: 0, y: 0, width: 420, height: ceil(hosting.fittingSize.height))
				hosting.layoutSubtreeIfNeeded()
				let text = try renderedQuotaText(hosting, language: language).joined()
				XCTAssertTrue(loose(text).contains(loose(days)), text)
			}
		}
	}

	private func flyout(_ credits: [DesktopResetCreditV1]) -> some View {
		CreditsFlyoutView(client: "codex", credits: credits, now: Date(), side: .over, width: CreditsPlacement.width, arrow: 0)
			.environment(\.colorScheme, .light)
	}

	func testCreditStatusIsLocalizedAndAnUnknownOneIsNotShown() throws {
		for (language, expected) in [("en", [nil, "Used", "Expired", nil, nil]), ("zh-Hans", [nil, "已使用", "已过期", nil, nil])] as [(String, [String?])] {
			try withQuotaLocale(language) {
				// An available credit says when it expires, not that it is available.
				XCTAssertEqual(try ["available", "used", "expired", "pending_review", ""].map { status in
					try CreditPresentation(XCTUnwrap(quotaClient("codex", extra: ["reset_allowance": [
						"remaining": 1, "remaining_reason": NSNull(), "total": NSNull(), "total_reason": "not_reported",
						"credits": [["key": "c", "title": "Full reset", "status": status, "granted_at": NSNull(), "expires_at": NSNull()] as [String: Any]],
					] as [String: Any], "reset_allowance_reason": NSNull()]).resetAllowance?.credits.first), now: Date()).state
				}, expected)
				// Title above when it was granted, the status beside both.
				let credit = try XCTUnwrap(quotaClient("codex", extra: ["reset_allowance": [
					"remaining": 1, "remaining_reason": NSNull(), "total": NSNull(), "total_reason": "not_reported",
					"credits": [["key": "c", "title": "Full reset", "status": "used", "granted_at": quotaStamp(-86400 * 18, from: Date()), "expires_at": NSNull()] as [String: Any]],
				] as [String: Any], "reset_allowance_reason": NSNull()]).resetAllowance?.credits.first)
				let hosting = NSHostingView(rootView: flyout([credit]))
				XCTAssertEqual(hosting.fittingSize.width, 256, accuracy: 0.5)
				hosting.frame = NSRect(origin: .zero, size: hosting.fittingSize)
				hosting.layoutSubtreeIfNeeded()
				let text = try renderedQuotaText(hosting, language: language).joined(separator: " ")
				for part in [t(DesktopCopy.quotaOfficialResets), "Codex", t(DesktopCopy.quotaCreditFullReset), try XCTUnwrap(expected[1])] { XCTAssertTrue(text.contains(part), "\(part): \(text)") }
				XCTAssertEqual(hosting.fittingSize.height, language == "en" ? 92 : 99, accuracy: 2, language)
				// An unknown status is neither shown nor spoken; title and times stay.
				let odd = try XCTUnwrap(quotaClient("codex", extra: ["reset_allowance": [
					"remaining": 1, "remaining_reason": NSNull(), "total": NSNull(), "total_reason": "not_reported",
					"credits": [["key": "c", "title": "Full reset", "status": "pending_review", "granted_at": quotaStamp(-86400 * 18, from: Date()), "expires_at": NSNull()] as [String: Any]],
				] as [String: Any], "reset_allowance_reason": NSNull()]).resetAllowance?.credits.first)
				let quiet = NSHostingView(rootView: flyout([odd]))
				quiet.frame = NSRect(origin: .zero, size: quiet.fittingSize)
				quiet.layoutSubtreeIfNeeded()
				let shown = try renderedQuotaText(quiet, language: language).joined(separator: " ")
				XCTAssertFalse(shown.lowercased().contains("pending"), shown)
				XCTAssertFalse(quotaAccessibilityLabels(quiet).contains { $0.contains("pending") })
				XCTAssertTrue(shown.contains(t(DesktopCopy.quotaCreditFullReset)) && shown.contains("18"), shown)
				XCTAssertEqual(quiet.fittingSize.height, hosting.fittingSize.height, accuracy: 0.5, language)
			}
		}
	}

	func testWindowOrdinalCountsOnlyNamedWindowsOfTheSameSpan() throws {
		let panel = QuotaPanelView(clients: [])
		func windows(_ samples: [(String?, Int)]) throws -> [DesktopSubscriptionWindowV1] {
			try quotaClient("codex", extra: ["tightest_window_key": "w0", "windows": samples.enumerated().map { index, sample in
				["key": "w\(index)", "label": sample.0 as Any, "window_minutes": sample.1, "used_percent": 5] as [String: Any]
			}]).windows
		}
		let mixed = try windows([(nil, 300), (nil, 10080), ("Fable", 10080), ("Short", 300), ("Opus", 10080)])
		XCTAssertEqual(mixed.indices.map { panel.windowOrdinal(mixed, at: $0) }, ["", "", " · #1", "", " · #2"])
		let single = try windows([(nil, 10080), ("Fable", 10080)])
		XCTAssertEqual(single.indices.map { panel.windowOrdinal(single, at: $0) }, ["", ""])
		let unnamed = try windows([(nil, 10080), ("", 10080)])
		XCTAssertEqual(unnamed.indices.map { panel.windowOrdinal(unnamed, at: $0) }, [" · #1", " · #2"], "identical labels stay apart")
		let rounded = try windows([(nil, 90), (nil, 60), (nil, 120), ("Opus", 100)])
		XCTAssertEqual(rounded.indices.map { panel.windowOrdinal(rounded, at: $0) }, [" · #1", "", " · #2", ""], "the shown span decides")
		try withQuotaLocale("en") {
			let card = try quotaClient("codex", extra: ["tightest_window_key": "w0", "windows": [
				["key": "w0", "window_minutes": 90, "used_percent": 5], ["key": "w1", "window_minutes": 120, "used_percent": 6]]])
			let hosting = NSHostingView(rootView: QuotaPanelView(clients: [card]).frame(width: 396))
			hosting.frame = NSRect(x: 0, y: 0, width: 396, height: 200)
			hosting.layoutSubtreeIfNeeded()
			let labels = quotaAccessibilityLabels(hosting)
			XCTAssertTrue(labels.contains("2h window · #1") && labels.contains("2h window · #2"), "\(labels)")
		}
	}

	func testQuotaLongNamesGiveWayBesideTheFiguresAndKeepTheAlignedPercentColumn() throws {
		try withQuotaLocale("en") {
			let now = Date()
			let names = ["Sample model limit for extended requests", "Opus 5.5 (1M context) extended requests"]
			let reset = quotaStamp(7200, from: now)
			let card = try quotaClient("codex", extra: [
				"tightest_window_key": "sample",
				"windows": [
					["key": "sample", "label": names[0], "window_minutes": 300, "used_percent": 5, "resets_at": reset],
					["key": "opus", "label": names[1], "window_minutes": 10080, "used_percent": 89, "resets_at": reset],
				],
			])
			let content = QuotaPanelView(clients: [card]).frame(width: 396).padding(.horizontal, 12)
				.frame(width: 420, height: 420, alignment: .top).background(Color.white)
				.environment(\.colorScheme, .light)
			let host = NSHostingView(rootView: content)
			host.frame = NSRect(x: 0, y: 0, width: 420, height: 420)
			host.layoutSubtreeIfNeeded()
			host.displayIfNeeded()
			let observations = try renderedQuotaObservations(host, language: "en")
			let texts = observations.compactMap { $0.topCandidates(1).first }
			func bounds(of text: String) throws -> CGRect {
				let candidate = try XCTUnwrap(texts.first { $0.string.contains(text) }, "\(texts.map(\.string))")
				let range = try XCTUnwrap(candidate.string.range(of: text))
				return try XCTUnwrap(candidate.boundingBox(for: range)).boundingBox
			}
			let firstPercent = try bounds(of: "5%")
			let secondPercent = try bounds(of: "89%")
			XCTAssertEqual(firstPercent.maxX, secondPercent.maxX, accuracy: 2.0 / 420)
			XCTAssertEqual(try bounds(of: "5h window").midY, firstPercent.midY, accuracy: 4.0 / 420)
			XCTAssertEqual(try bounds(of: "7d window").midY, secondPercent.midY, accuracy: 4.0 / 420)
			let seen = texts.map(\.string).joined(separator: " ")
			XCTAssertTrue(seen.contains("Sample") && seen.contains("Opus"), seen)
			for name in names { XCTAssertFalse(seen.contains(name), seen) }
			let labels = quotaAccessibilityLabels(host)
			for label in [names[0] + " · 5h window", names[1] + " · 7d window"] { XCTAssertTrue(labels.contains(label), "\(labels)") }
		}
	}

	private func quotaGlyphBitmap<Content: View>(_ content: Content) throws -> NSBitmapImageRep {
		let renderer = ImageRenderer(content: content.background(Color.white).environment(\.colorScheme, .light))
		renderer.scale = 4
		var image: CGImage?
		NSAppearance(named: .aqua)?.performAsCurrentDrawingAppearance { image = renderer.cgImage }
		return NSBitmapImageRep(cgImage: try XCTUnwrap(image))
	}

	private func quotaInkRows(_ bitmap: NSBitmapImageRep, x pixels: Range<Int>) -> [Range<Int>] {
		var bands: [Range<Int>] = []
		for y in 0..<bitmap.pixelsHigh {
			let hasInk = pixels.contains { x in
				guard let color = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.sRGB) else { return false }
				return max(color.redComponent, color.greenComponent, color.blueComponent) < 0.58
			}
			if hasInk {
				if let last = bands.last, last.upperBound == y {
					bands[bands.count - 1] = last.lowerBound..<(y + 1)
				} else {
					bands.append(y..<(y + 1))
				}
			}
		}
		return bands
	}

	func testQuotaPercentGlyphsKeepOneSizeInEveryCardAt420Points() throws {
		let now = Date()
		var heights: [Int] = []
		for language in ["en", "zh-Hans"] {
			try withQuotaLocale(language) {
				@MainActor func windows(_ values: [Int], names: [String]) -> [[String: Any]] {
					zip(values, names).enumerated().map { index, sample in
						["key": "window-\(index)", "label": sample.1, "window_minutes": 10080,
						 "used_percent": sample.0, "resets_at": Self.quotaISO.string(from: now.addingTimeInterval(7200))]
					}
				}
				let shared: [String: Any] = ["observed_at": NSNull(), "plan_display": NSNull(),
					"attribution_confirmed": true, "tightest_window_key": "window-0"]
				let codex = try quotaClient("codex", extra: shared.merging([
					"windows": windows([91, 10], names: ["", "Sample model limit"]),
				]) { _, new in new })
				let claude = try quotaClient("claude", extra: shared.merging([
					"windows": windows([5, 0, 41], names: ["", "Fable", "Opus 5.5 (1M context)"]),
				]) { _, new in new })
				let width = 420
				let image = try quotaGlyphBitmap(QuotaPanelView(clients: [codex, claude]).frame(width: CGFloat(width)))
				// Read only the shared '%' glyph beside the card's trailing padding,
				// so the heights do not depend on which digits precede it.
				let right = (width - 12) * 4
				// The title line's `—` is a thin stroke above each card's rows.
				let bands = quotaInkRows(image, x: (right - 8 * 4)..<right).filter { $0.count > 8 }
				XCTAssertEqual(bands.count, 5, "\(language) \(width): \(bands)")
				heights += bands.map(\.count)
			}
		}
		let minHeight = try XCTUnwrap(heights.min())
		let maxHeight = try XCTUnwrap(heights.max())
		XCTAssertLessThanOrEqual(maxHeight - minHeight, 2, "percent glyph heights at 4x: \(heights)")
	}

	func testQuotaResetChevronDoesNotMoveTheValueBaseline() throws {
		for chevron in [false, true] {
			// Use the same cap glyph at each edge to compare baselines, without
			// conflating ascenders, descenders, or glyph selection with alignment.
			let image = try quotaGlyphBitmap(QuotaResetRow(label: "H", value: "H", showsChevron: chevron)
				.frame(width: 160).padding(2))
			let left = try XCTUnwrap(quotaInkRows(image, x: 8..<56).first)
			let rightEdge = (162 - (chevron ? 10 : 0)) * 4
			let right = try XCTUnwrap(quotaInkRows(image, x: (rightEdge - 40)..<rightEdge).first)
			XCTAssertLessThanOrEqual(abs(left.upperBound - right.upperBound), 2, "chevron \(chevron): \(left), \(right)")
		}
	}

	func testQuotaWindowBarRendersFourPointsAndUsesQuotaTones() throws {
		for (percent, expected) in [(0.0, (232, 237, 244)), (74.9, (111, 143, 214)), (75, (176, 123, 224)),
			(89.9, (176, 123, 224)), (90, (116, 80, 14))] {
			let host = NSHostingView(rootView: QuotaWindowBar(usedPercent: percent).frame(width: 120)
				.environment(\.colorScheme, .light))
			host.appearance = NSAppearance(named: .aqua)
			XCTAssertEqual(host.fittingSize.height, 4, accuracy: 0.1)
			host.frame = NSRect(x: 0, y: 0, width: 120, height: 4)
			let png = try renderedViewPNG(host)
			let bitmap = try XCTUnwrap(NSBitmapImageRep(data: png))
			let pixel = try XCTUnwrap(bitmap.colorAt(x: bitmap.pixelsWide / 5, y: bitmap.pixelsHigh / 2)?.usingColorSpace(.sRGB))
			XCTAssertEqual(pixel.redComponent * 255, CGFloat(expected.0), accuracy: 3, "\(percent)")
			XCTAssertEqual(pixel.greenComponent * 255, CGFloat(expected.1), accuracy: 3, "\(percent)")
			XCTAssertEqual(pixel.blueComponent * 255, CGFloat(expected.2), accuracy: 3, "\(percent)")
			if percent == 0 {
				let nearStart = try XCTUnwrap(bitmap.colorAt(x: 2 * bitmap.pixelsWide / 120, y: bitmap.pixelsHigh / 2)?.usingColorSpace(.sRGB))
				XCTAssertEqual(nearStart.redComponent, pixel.redComponent, accuracy: 0.025)
				XCTAssertEqual(nearStart.blueComponent, pixel.blueComponent, accuracy: 0.025)
			}
		}
	}

	func testUnsafeQuotaPlanShowsItsNoticeAndKeepsTheIdentityPlanOutOfThePill() throws {
		let now = Date()
		let panel = QuotaPanelView(clients: [])
		for language in ["en", "zh-Hans"] {
			try withQuotaLocale(language) {
				for client in ["codex", "claude"] {
					let source = client == "codex" ? "codex_account_read" : "claude_local_config"
					let card = try quotaClient(client, extra: [
						"plan_display": planJSON("missing", source: source, reason: "unsafe_value"),
						"identity": identityJSON(state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
							email: "a***e@example.test", plan: planJSON("known", name: "Plus", short: "Plus", source: source),
							association: "confirmed", source: source),
					])
					XCTAssertNil(panel.planPill(card, now: now), client)
					XCTAssertEqual(panel.planUnavailableLabel(card), t(DesktopCopy.quotaReasonPlanUnsafe), client)
					XCTAssertEqual(QuotaIdentityPresentation.make(card, now: now)?.plan, t(DesktopCopy.quotaIdentityPlanPrefix, "Plus"), client)
				}
			}
		}
	}

	func testOnlyIdentifiedSignInShowsAnAssociationEvenWithAnOldMailbox() throws {
		let now = Date()
		for language in ["en", "zh-Hans"] {
			try withQuotaLocale(language) {
				for client in ["codex", "claude"] {
					let source = client == "codex" ? "codex_account_read" : "claude_local_config"
					for state in ["identified", "unknown", "signed_out", "non_subscription"] {
						for attributionConfirmed in [false, true] {
							let card = try quotaClient(client, extra: [
								"attribution_confirmed": attributionConfirmed,
								"identity": identityJSON(state: state, freshness: "last_read", currentUntil: quotaStamp(-30, from: now),
									observedAt: quotaStamp(-600, from: now), email: "a***e@example.test",
									association: "confirmed", source: source),
							])
							let identity = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now))
							let context = "\(language) \(client) \(state) attributionConfirmed=\(attributionConfirmed)"
							XCTAssertEqual(identity.association, state == "identified" ? t(DesktopCopy.quotaIdentityAssociationUnconfirmed) : nil, context)
						}
					}
				}
			}
		}
	}

	func testWrappedQuotaSignInPixelsHaveNoUnusedSeparatorInEitherLanguage() throws {
		for (language, first, second) in [
			("en", "Organization: Acme International Research Studio and Development Center", "Same account as quota"),
			("zh-Hans", "组织: Kitdine International Research Studio and Development Center", "与额度的账号关联未确认"),
		] {
			try withQuotaLocale(language) {
				let organization = QuotaIdentityPresentation.Detail(text: first)
				let association = QuotaIdentityPresentation.Detail(text: second)
				let full = QuotaIdentityDetails(details: [organization, association], client: "codex")
				let reference = VStack(alignment: .leading, spacing: 2) {
					QuotaIdentityDetails(details: [organization], client: "codex")
					QuotaIdentityDetails(details: [association], client: "codex")
				}
				// The margin shows anything drawn outside the line's own bounds.
				let actual = try quotaGlyphBitmap(full.frame(width: 372, alignment: .leading).padding(24))
				let expected = try quotaGlyphBitmap(reference.frame(width: 372, alignment: .leading).padding(24))
				XCTAssertEqual(actual.pixelsHigh, expected.pixelsHigh, language)
				XCTAssertEqual(actual.representation(using: .png, properties: [:]),
					expected.representation(using: .png, properties: [:]), language)
			}
		}
	}

	func testOnlyRawPairPlanCanWrapWithinThePlanItem() throws {
		let now = Date()
		for language in ["en", "zh-Hans"] {
			try withQuotaLocale(language) {
				let long = "A fresh plan with a very long name " + String(repeating: "business plan ", count: 10)
				let card = try quotaClient("claude", extra: ["identity": identityJSON(
					state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
					email: "c***e@example.test",
					plan: planJSON("known", name: long, short: long, source: "claude_auth_status"),
					association: "unconfirmed", source: "claude_auth_status")])
				let identity = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now))
				let single = try XCTUnwrap(identity.details.first)
				XCTAssertEqual(single.help, long)
				XCTAssertTrue(identity.accessibilityLabel.contains(long))

				let pair = try XCTUnwrap(QuotaIdentityPresentation.make(claudeLocalCard("L4", now: now), now: now))
				let pairDetail = try XCTUnwrap(pair.details.first { $0.help == pair.planHelp })
				let short = QuotaIdentityPresentation.Detail(text: "Plan")
				@MainActor func height(_ detail: QuotaIdentityPresentation.Detail) throws -> Int {
					try quotaGlyphBitmap(QuotaIdentityDetails(details: [detail], client: "codex").frame(width: 112)).pixelsHigh
				}
				XCTAssertEqual(try height(single), try height(short), language)
				XCTAssertGreaterThan(try height(pairDetail), try height(short), language)
			}
		}
	}

	func testWrappedQuotaSignInRendersNoDanglingSeparator() throws {
		try withQuotaLocale("en") {
			let now = Date()
			let card = try quotaClient("claude", extra: ["identity": identityJSON(
				state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
				email: "c***e@example.test", orgKind: "organization", orgName: "Acme Research Studio International Division",
				plan: maxPlan, association: "unconfirmed", source: "claude_local_config"
			)])
			let identity = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now))
			let host = NSHostingView(rootView: QuotaIdentityView(identity: identity, client: "codex")
				.frame(width: 372).padding(.horizontal, 24)
				.frame(width: 420, height: 240, alignment: .top).background(Color.white)
				.environment(\.colorScheme, .light))
			host.frame = NSRect(x: 0, y: 0, width: 420, height: 240)
			host.layoutSubtreeIfNeeded()
			host.displayIfNeeded()
			let lines = try renderedQuotaText(host, language: "en")
			let normalized = lines.map { $0.trimmingCharacters(in: .whitespaces) }
			XCTAssertTrue(normalized.contains { $0.hasPrefix("Organization: Acme Research Studio") }, "\(lines)")
			XCTAssertFalse(normalized.contains { $0.hasPrefix("Not confirmed as the quota account") }, "\(lines)")
			XCTAssertTrue(quotaAccessibilityLabels(host).contains { $0.contains("Not confirmed as the quota account") })
			XCTAssertFalse(normalized.contains { $0.hasPrefix("·") || $0.hasSuffix("·") }, "\(lines)")
		}
	}

	func testUnifiedQuotaCardsRenderConfirmedCodexAndClaude() throws {
		let directory = ProcessInfo.processInfo.environment["AGENTDECK_QUOTA_RENDER_DIR"].map { URL(fileURLWithPath: $0, isDirectory: true) }
		if let directory { try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true) }
		for (language, justNow, resets, association, sameAccount, cache, span, countdowns) in [
			("zh-Hans", "刚刚", "官方重置", "同一账号", "与额度同一账号", "Claude 本地缓存", "Fable · 7 天窗", ["22小时后重置", "6天18小时后重置"]),
			("en", "Just now", "Official resets", "Same account", "Same account as quota", "Claude local cache", "Fable · 7d window",
				["resets in 22 hours", "resets in 6 days, 18 hours"]),
		] { try withQuotaLocale(language) {
			let width = 420
			for (theme, scheme) in [("light", ColorScheme.light), ("dark", .dark)] {
				let now = Date()
				let codexTime = quotaStamp(-10, from: now)
				let codex = try quotaClient("codex", extra: [
					"observed_at": codexTime, "observed_reset_at": quotaStamp(-4 * 86400, from: now),
					"windows": [["key": "codex", "window_minutes": 10080, "used_percent": 91,
						"resets_at": quotaStamp(22 * 3600 + 30, from: now), "observed_at": codexTime, "source": "codex_app_server"]],
					"reset_allowance": ["remaining": 3, "remaining_reason": NSNull(), "total": NSNull(), "total_reason": "not_reported",
						"credits": [["key": "official-reset", "title": "Reset credit", "status": "granted"]]],
					"identity": identityJSON(state: "identified", freshness: "current", currentUntil: quotaStamp(600, from: now),
						observedAt: quotaStamp(-120, from: now), email: "k***e@example.test", orgKind: "workspace", orgName: "Acme Studio",
						association: "confirmed", source: "codex_account_read"),
				])
				let claude = try claudeLocalCard("L1", now: now, observedResetAt: quotaStamp(-7200, from: now))
				let inner = CGFloat(width - 24)
				let measured = QuotaPanelWidthCapture()
				let content = QuotaPanelView(clients: [codex, claude])
					.onGeometryChange(for: CGFloat.self, of: { $0.size.width }) { measured.width = $0 }
					.frame(width: inner).padding(12)
					.background(DesktopVisualTheme.background)
					.environment(\.colorScheme, scheme)
				let hosting = NSHostingView(rootView: content)
				hosting.frame = NSRect(x: 0, y: 0, width: CGFloat(width), height: ceil(hosting.fittingSize.height))
				hosting.layoutSubtreeIfNeeded()
				hosting.displayIfNeeded()
				RunLoop.current.run(until: Date().addingTimeInterval(0.02))
				let name = "quota-unified-\(language)-\(theme)-\(width)"
				XCTAssertGreaterThan(measured.width, 0, name)
				XCTAssertLessThanOrEqual(measured.width, inner + 1, name)
				let png = try renderedViewPNG(hosting)
				if let directory { try png.write(to: directory.appendingPathComponent(name + ".png"), options: .atomic) }
				add(renderingAttachment(png, named: name))

				let lines = try renderedQuotaText(hosting, language: language, checkGeometry: true)
				func loose(_ text: String) -> String { text.filter { !$0.isWhitespace } }
				let visible = loose(lines.joined())
				XCTAssertTrue(visible.contains("Pro100") && visible.contains("Max5x"), "\(name): \(lines)")
				XCTAssertTrue(visible.contains(loose(justNow)) && visible.contains(loose(resets)), "\(name): \(lines)")
				// The association is a mark; its text is spoken and shown on hover.
				XCTAssertFalse(visible.contains(loose(association)), "\(name): \(lines)")
				XCTAssertFalse(visible.contains("app-server") || visible.contains(loose(t(DesktopCopy.quotaSourceClaudeLocalCache))), "\(name): \(lines)")
				XCTAssertTrue(visible.contains("Fable"), "\(name): \(lines)")
				let labels = quotaAccessibilityLabels(hosting)
				for client in ["Codex", "Claude"] {
					XCTAssertTrue(labels.contains { $0.hasPrefix(client + " ") && $0.contains(sameAccount) },
						"\(name): \(labels)")
				}
				XCTAssertTrue(labels.contains("Codex app-server · " + justNow), "\(name): \(labels)")
				XCTAssertTrue(labels.contains { $0.hasPrefix(cache + " · ") }, "\(name): \(labels)")
				XCTAssertTrue(labels.contains { $0.contains(span) }, "\(name): \(labels)")
				for countdown in countdowns {
					XCTAssertTrue(labels.contains { loose($0) == loose(countdown) }, "\(name): \(countdown): \(labels)")
				}
			}
		} }
	}

	func testClaudeLocalQuotaCardsRenderL1ToL6At420Points() throws {
		let directory = ProcessInfo.processInfo.environment["AGENTDECK_QUOTA_RENDER_DIR"].map { URL(fileURLWithPath: $0, isDirectory: true) }
		if let directory { try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true) }
		let states = ["L1", "L2", "L3", "L4", "L5", "L6"]
		for (language, scheme) in [("zh-Hans", ColorScheme.light), ("en", .light), ("zh-Hans", .dark), ("en", .dark)] {
			try withQuotaLocale(language) {
				for state in states {
					let width = 420
					let now = Date()
					let card = try claudeLocalCard(state, now: now)
					let inner = CGFloat(width - 24)
					let measured = QuotaPanelWidthCapture()
					let clients = [try quotaClient("codex"), card]
					let view = QuotaPanelView(clients: clients)
						.onGeometryChange(for: CGFloat.self, of: { $0.size.width }) { measured.width = $0 }
						.frame(width: inner)
						.padding(.horizontal, 12)
						.frame(width: CGFloat(width), height: 1000, alignment: .top)
						.background(scheme == .dark ? Color.black : Color.white)
						.environment(\.colorScheme, scheme)
					let hosting = NSHostingView(rootView: view)
					hosting.frame = NSRect(x: 0, y: 0, width: width, height: 1000)
					hosting.layoutSubtreeIfNeeded()
					hosting.displayIfNeeded()
					RunLoop.current.run(until: Date().addingTimeInterval(0.02))
					let label = "claude-local-quota \(state) \(language) \(width) \(scheme == .dark ? "dark" : "light")"
					XCTAssertLessThanOrEqual(measured.width, inner + 1, "\(label): nothing widens the card")
					let png = try renderedViewPNG(hosting)
					if let directory { try png.write(to: directory.appendingPathComponent(label.replacingOccurrences(of: " ", with: "-") + ".png"), options: .atomic) }
					add(renderingAttachment(png, named: label))

					// OCR may drop spaces or read underscores as spaces; compare loosely.
					let joined = try renderedQuotaText(hosting, language: language).joined(separator: "\n")
					func loose(_ text: String) -> String { text.lowercased().filter { !$0.isWhitespace && $0 != "_" } }
					let seen = loose(joined)
					func has(_ text: String) -> Bool { seen.contains(loose(text)) }
					// Distinctive fragments that Vision reads reliably at caption size.
					let unconfirmed = t(DesktopCopy.quotaUnconfirmed)
					let confirmedRow = language == "en" ? "Same account as quota" : "同一账号"
					let unconfirmedRow = language == "en" ? "as the quota account" : "账号关联"
					let spoken = quotaAccessibilityLabels(hosting)
					XCTAssertFalse(has(t(DesktopCopy.quotaSourceClaudeLocalCache)), "\(label): provenance is hover and accessibility only: \(joined)")
					switch state {
					case "L1", "L4", "L6":
						XCTAssertFalse(spoken.contains(unconfirmed), "\(label): \(spoken)")
						XCTAssertFalse(has(confirmedRow), "\(label): \(joined)")
						XCTAssertTrue(spoken.contains { $0.contains(t(DesktopCopy.quotaIdentityAssociationConfirmed)) }, label)
					case "L2", "L5":
						XCTAssertFalse(has(unconfirmedRow), "\(label): \(joined)")
						XCTAssertTrue(spoken.contains(unconfirmed), "\(label): \(spoken)")
						XCTAssertFalse(spoken.contains { $0.contains("example.test") }, "\(label): unconfirmed figures name no account: \(spoken)")
						XCTAssertFalse(has("example.test") || has("Max 5x"), "\(label): \(joined)")
					default:
						XCTAssertEqual(spoken.filter { $0 == t(DesktopCopy.quotaAccountChanged) }.count, 1, "\(label): \(spoken)")
					}
					if state == "L4" {
						// Every row's reading time moves this line down the panel, and Vision
						// skips a line at some heights of a whole page although its pixels are
						// the same. The panel's last 80 pt are the sign-in area at a fixed place.
						let signIn = NSHostingView(rootView: QuotaPanelView(clients: clients)
							.frame(width: inner)
							.padding(.horizontal, 12)
							.fixedSize(horizontal: false, vertical: true)
							.frame(width: CGFloat(width), height: 80, alignment: .bottom)
							.clipped()
							.background(scheme == .dark ? Color.black : Color.white)
							.environment(\.colorScheme, scheme))
						signIn.frame = NSRect(x: 0, y: 0, width: width, height: 80)
						signIn.layoutSubtreeIfNeeded()
						signIn.displayIfNeeded()
						let area = loose(try renderedQuotaText(signIn, language: language).joined(separator: "\n"))
						// Vision sometimes reads "team" as "toam", or "default" as "detault".
						XCTAssertTrue(area.contains("default") || area.contains("detault"), "\(label): the second raw value is visible: \(area)")

						// The same without reading pixels. Both values are one item that may
						// wrap; every item fits the card whole, and the area takes the height
						// of the lines they need.
						let identity = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now), label)
						XCTAssertTrue(identity.planRawPair, label)
						let pair = try XCTUnwrap(identity.details.first { $0.text.hasSuffix("claude_team · default_claude_team") }, label)
						XCTAssertTrue(pair.wraps, label)
						let cardWidth = inner - 26
						@MainActor func size(_ details: [QuotaIdentityPresentation.Detail], width: CGFloat? = nil) -> CGSize {
							NSHostingView(rootView: QuotaIdentityDetails(details: details, client: "claude").frame(width: width).fixedSize()).fittingSize
						}
						var sizes: [CGSize] = []
						for detail in identity.details {
							if !sizes.isEmpty { sizes.append(CGSize(width: 12, height: 12)) }
							sizes.append(size([detail]))
						}
						let lines = QuotaIdentityDetailLayout().arrangement(width: cardWidth, sizes: sizes)
						XCTAssertEqual(lines.items.filter { $0.index.isMultiple(of: 2) }.count, identity.details.count, label)
						for item in lines.items { XCTAssertLessThanOrEqual(item.frame.maxX, cardWidth, "\(label): \(item.index)") }
						XCTAssertEqual(size(identity.details, width: cardWidth).height, lines.size.height, accuracy: 1, label)
						XCTAssertTrue(spoken.contains { $0.contains("claude_team · default_claude_team") }, label)
					}
					if state == "L6" {
						XCTAssertTrue(spoken.contains(t(DesktopCopy.quotaUpdateFailed)), "\(label): \(spoken)")
						// Vision reads the light 10 pt "failed" as "talled" or "tailed"; its tail is stable.
						XCTAssertTrue(has(language == "en" ? "Update" : "更新失") && (language != "en" || seen.contains(/update.{0,2}a[il1]+led/)), "\(label): \(joined)")
					}
				}
			}
		}
	}
}
