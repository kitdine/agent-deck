import AppKit
import SwiftUI
import Vision
import XCTest
@testable import AgentDeck
@testable import AgentDeckShared

@MainActor
final class MenuBarPanelTests: XCTestCase {
	private let environment = ["AGENTDECK_TEST_WIDTH", "AGENTDECK_TEST_LOCALE", "AGENTDECK_TEST_APPEARANCE"]
	private var saved = [String: String]()

	override func setUp() async throws {
		saved = ProcessInfo.processInfo.environment.filter { environment.contains($0.key) }
		environment.forEach { unsetenv($0) }
	}

	override func tearDown() async throws {
		for name in environment { if let value = saved[name] { setenv(name, value, 1) } else { unsetenv(name) } }
	}

	// MARK: Amounts, tokens and shares

	func testAnAmountIsExactPartialOrAbsentAndNeverGuessed() {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		XCTAssertEqual(PanelMoney(Decimal(string: "19.576"), .exact).text, "$19.58")
		XCTAssertEqual(PanelMoney(Decimal(string: "19.576"), .partial).text, "≈$19.58")
		XCTAssertEqual(PanelMoney(nil, .partial).text, "—")
		XCTAssertEqual(PanelMoney(5, .none).text, "—")
		XCTAssertEqual(PanelMoney(Decimal(string: "1234.5"), .partial).text(compact: true), "≈$1,234")
		XCTAssertEqual(PanelMoney(Decimal(string: "99.99"), .exact).text(compact: true), "$99.99")
		XCTAssertEqual(PanelMoney(incomplete: "0"), .none, "an unknown cost of zero is not $0.00")
		XCTAssertEqual(PanelMoney(incomplete: "2").text, "≈$2.00")
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		XCTAssertEqual(PanelMoney(Decimal(string: "19.576"), .exact).text, "$19.58")
	}

	func testASumIsPartialWhenAPartIsUnknownAndAbsentWhenNothingIsKnown() {
		let exact = PanelMoney(3, .exact)
		XCTAssertEqual(PanelMoney.sum([exact, exact]), PanelMoney(6, .exact))
		XCTAssertEqual(PanelMoney.sum([exact, .none]), PanelMoney(3, .partial))
		XCTAssertEqual(PanelMoney.sum([exact, PanelMoney(1, .partial)]), PanelMoney(4, .partial))
		XCTAssertEqual(PanelMoney.sum([.none, .none]), .none)
		XCTAssertEqual(PanelMoney.sum([exact, PanelMoney(1, .exact, currency: "EUR")]), .none)
		XCTAssertNil(PanelMoney.share(exact, of: .zero))
		XCTAssertNil(PanelMoney.share(.none, of: exact))
		XCTAssertEqual(PanelMoney.share(exact, of: PanelMoney(12, .exact)), 0.25)
	}

	func testTokensSharesAndCoverageUseOneWrittenForm() {
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		XCTAssertEqual([999, 1_000, 156_400, 999_500, 16_400_000, 99_950_000, 391_000_000, 999_950_000, 13_300_000_000].map(DesktopFormat.tokens),
			["999", "1K", "156K", "1.0M", "16.4M", "100M", "391M", "1.0B", "13.3B"])
		XCTAssertEqual([nil, 0, 0.0004, 0.0006, 0.113, 1].map { DesktopFormat.share($0) }, ["—", "0%", "<0.1%", "0.1%", "11.3%", "100%"])
		XCTAssertEqual([100, 99.96, 98.9, 0].map { DesktopFormat.coverage(percent: $0) }, ["100%", "99.9%", "98.9%", "0%"])
	}

	// MARK: Bars

	func testEveryUsedPartOfAStackedBarKeepsItsMinimumWidth() {
		let widths = StackedBar.widths(shares: [0.0004, 0.0046, 0.986, 0.009, 0], total: 370, minimum: 5, spacing: 1)
		XCTAssertEqual(widths.prefix(2).map(\.self), [5, 5])
		XCTAssertEqual(widths[3], 5)
		XCTAssertEqual(widths[4], 0)
		XCTAssertEqual(widths.reduce(0, +), 366, accuracy: 0.001)
		let even = StackedBar.widths(shares: [1, 1, 2], total: 100, minimum: 5)
		XCTAssertEqual(even, [25, 25, 50])
		XCTAssertEqual(StackedBar.widths(shares: [], total: 100, minimum: 5), [])
		XCTAssertEqual(StackedBar.widths(shares: [1, 1, 1], total: 9, minimum: 5), [3, 3, 3], "no room for the minimum")
	}

	func testARowBarIsNeverShorterThanOneAndAHalfPercent() {
		XCTAssertEqual([0, 0.0001, 0.015, 0.4, 2].map { RowBar.fraction($0) }, [0, 0.015, 0.015, 0.4, 1])
	}

	func testRenderedBarsHaveTheirLengths() throws {
		func columns(_ view: some View, _ colors: [NSColor]) throws -> [Int] {
			let hosting = NSHostingView(rootView: view.frame(width: 200, height: 8).background(Color.black))
			hosting.frame = NSRect(x: 0, y: 0, width: 200, height: 8)
			let image = try bitmap(hosting)
			return colors.map { color in
				(0 ..< image.pixelsWide).filter { x in
					guard let pixel = image.colorAt(x: x, y: image.pixelsHigh / 2)?.usingColorSpace(.deviceRGB) else { return false }
					return abs(pixel.redComponent - color.redComponent) + abs(pixel.greenComponent - color.greenComponent)
						+ abs(pixel.blueComponent - color.blueComponent) < 0.25
				}.count
			}
		}
		let red = NSColor(deviceRed: 1, green: 0, blue: 0, alpha: 1)
		let blue = NSColor(deviceRed: 0, green: 0, blue: 1, alpha: 1)
		func close(_ value: Int, _ points: CGFloat, _ message: String) {
			XCTAssertEqual(CGFloat(value) / 2, points, accuracy: 1, message)
		}
		let small = try columns(RowBarView(share: 0.001, segments: [.init(color: Color(nsColor: red), share: 1)]), [red])
		close(small[0], 3, "1.5 % of 200")
		let split = try columns(RowBarView(share: 0.5, segments: [.init(color: Color(nsColor: red), share: 0.999), .init(color: Color(nsColor: blue), share: 0.001)]), [red, blue])
		close(split[0], 98, "half the bar less the second part")
		close(split[1], 2, "a provider's smallest part")
	}

	func testTheTokenMixBarKeepsFivePointsForItsSmallestParts() async throws {
		let rendered = try await render("breakdown-hover-write", ["theme": "dark"], hint: nil)
		defer { rendered.close() }
		var panel = rendered.model.breakdownPanel
		panel.clientRows = []
		panel.models = Array(panel.models.prefix(1))
		panel.tokenMix = panel.tokenMix.enumerated().map { index, row in
			PanelRowModel(id: row.id, name: row.name, tone: row.tone, value: row.value, share: [0.0001, 0.0001, 0.9997, 0.0001][index])
		}
		let hosting = NSHostingView(rootView: BreakdownPanelView(panel: panel).frame(width: 396).background(Color.black).environment(\.colorScheme, .dark))
		hosting.appearance = NSAppearance(named: .darkAqua)
		hosting.frame = NSRect(origin: .zero, size: hosting.fittingSize)
		let image = try bitmap(hosting)
		let runs = colorRuns(image, saturation: 0.3).filter { $0.count == 4 && $0.reduce(0, +) > 700 }
		// The first and last lines are rounded off.
		let bar = try XCTUnwrap(runs.dropFirst(runs.count / 2).first, "four parts in one line")
		for (part, width) in bar.enumerated() where part != 2 {
			XCTAssertEqual(CGFloat(width) / 2, 5, accuracy: 1, "part \(part) of \(bar)")
		}
	}

	// MARK: Hover

	func testAHintWaitsASecondAndLeavesWithThePointer() async throws {
		XCTAssertEqual(HintController.delay, .seconds(1))
		let controller = HintController(delay: .milliseconds(120))
		let hint = HintController.Hint(id: "a", lines: ["x"], titled: false, anchor: .zero)
		controller.begin(hint)
		XCTAssertNil(controller.shown)
		controller.end(id: "a")
		try await Task.sleep(for: .milliseconds(250))
		XCTAssertNil(controller.shown, "left before the delay")
		controller.begin(hint)
		controller.end(id: "b")
		for _ in 0 ..< 100 where controller.shown == nil { try await Task.sleep(for: .milliseconds(20)) }
		XCTAssertEqual(controller.shown, hint)
		controller.end(id: "b")
		XCTAssertEqual(controller.shown, hint, "another anchor's leaving does not matter")
		controller.end(id: "a")
		XCTAssertNil(controller.shown)
		controller.show(hint)
		XCTAssertTrue(controller.hide())
		XCTAssertFalse(controller.hide(), "the next Escape is the panel's")
		// Only the last anchor opens.
		controller.begin(hint)
		controller.begin(.init(id: "b", lines: ["y"], titled: false, anchor: .zero))
		for _ in 0 ..< 100 where controller.shown == nil { try await Task.sleep(for: .milliseconds(20)) }
		XCTAssertEqual(controller.shown?.id, "b")
	}

	func testAnAnchorRefreshesPendingAndVisibleHintsAndDismissesThem() async throws {
		let controller = HintController(delay: .milliseconds(100))
		let first = HintController.Hint(id: "money", lines: ["first"], titled: false, anchor: .zero)
		let updated = HintController.Hint(id: "money", lines: ["latest"], titled: true, anchor: .zero)
		controller.begin(first)
		controller.update(updated)
		for _ in 0 ..< 100 where controller.shown == nil { try await Task.sleep(for: .milliseconds(10)) }
		XCTAssertEqual(controller.shown, updated)
		controller.update(first)
		XCTAssertEqual(controller.shown, first)
		controller.update(.init(id: "money", lines: first.lines, titled: false, anchor: CGRect(x: 1, y: 0, width: 1, height: 1)))
		XCTAssertNil(controller.shown)
		controller.begin(first)
		XCTAssertFalse(controller.hide(), "a pending hint leaves Escape to the panel")
		try await Task.sleep(for: .milliseconds(180))
		XCTAssertNil(controller.shown)
	}

	func testThePanelDismissesItsHintOnScrollTabChangeAndClose() async throws {
		let controller = HintController()
		let item = try MenuBarCase(url("breakdown-hover-write"), ["hint": ""])
		let rendered = try await item.rendered(height: 480, hintController: controller)
		defer { rendered.close() }
		let hint = HintController.Hint(id: "money", lines: ["header"], titled: false,
			anchor: CGRect(x: 100, y: 100, width: 16, height: 16))

		controller.show(hint)
		rendered.scrollTo(120)
		try await rendered.settle()
		XCTAssertGreaterThan(rendered.scrollOffset, 0)
		XCTAssertNil(controller.shown, "scroll must dismiss even a fixed header anchor")

		controller.show(hint)
		rendered.model.selectPanel(.attribution)
		try await rendered.settle()
		XCTAssertNil(controller.shown, "a tab change must dismiss even a fixed header anchor")

		controller.show(hint)
		NotificationCenter.default.post(name: NSPopover.didCloseNotification, object: nil)
		XCTAssertNil(controller.shown)
	}

	func testAHintStaysInsideThePanel() {
		let size = CGSize(width: 200, height: 40)
		for width in [CGFloat(280), 420] {
			let panel = CGSize(width: width, height: 500)
			let below = HintPlacement.origin(anchor: CGRect(x: width / 2 - 10, y: 100, width: 20, height: 20), size: size, panel: panel)
			XCTAssertEqual(below, CGPoint(x: width / 2 - 100, y: 126))
			let above = HintPlacement.origin(anchor: CGRect(x: 0, y: 460, width: 20, height: 20), size: size, panel: panel)
			XCTAssertEqual(above, CGPoint(x: 12, y: 414))
			let right = HintPlacement.origin(anchor: CGRect(x: width - 20, y: 0, width: 20, height: 20), size: size, panel: panel)
			XCTAssertEqual(right.x, width - 214)
			XCTAssertEqual(HintPlacement.origin(anchor: CGRect(x: 0, y: 40, width: 1, height: 455), size: CGSize(width: 200, height: 100), panel: panel).y, 8)
			XCTAssertEqual(HintPlacement.maximumWidth(panel: width), width == 280 ? 250 : 250)
		}
		XCTAssertEqual(HintPlacement.maximumWidth(panel: 200), 176)
	}

	func testAHintIsDrawnOverThePanelAndMovesNothing() async throws {
		let hints: [(String, String, (MenuBarViewModel) -> [String]?)] = [
			("breakdown-hover-write", "bd-mix-write", { $0.breakdownPanel.tokenMix.last?.hint }),
			("breakdown-hover-write", "bd-0", { $0.breakdownPanel.models.first?.hint }),
			("attribution-models-statuses", "at-provider-0", { $0.attributionPanel.providers.first?.hint }),
			("attribution-models-statuses", "at-1", { $0.attributionPanel.models.dropFirst().first?.hint }),
			("attribution-models-statuses", "money", { $0.hero.hint }),
			("sessions-all-tags", "sessions", { $0.sessionsPanel.scope.scopeHint }),
			("sessions-all-tags", "duration", { $0.sessionsPanel.scope.stats.last?.hint }),
		]
		for (name, hint, expected) in hints {
			for (language, width) in [("zh", "280"), ("en", "420")] {
				do {
					let label = "\(name) \(hint) \(language) \(width)"
					let q = ["lang": language, "width": width, "theme": "dark"]
					let plain = try await render(name, q, hint: nil)
					let before = plain.elements
					let plainSeen = compact(try text(plain.view, language).map(\.string).joined())
					plain.close()
					let hovered = try await render(name, q, hint: hint)
					defer { hovered.close() }
					XCTAssertEqual(hovered.elements, before, label)
					let lines = try XCTUnwrap(expected(hovered.model), label)
					XCTAssertFalse(lines.isEmpty, label)
					let seen = compact(try text(hovered.view, language).map(\.string).joined())
					XCTAssertNotEqual(seen, plainSeen, label)
					for number in lines.flatMap(numbers) where !plainSeen.contains(number) {
						XCTAssertTrue(seen.contains(number), "\(label): \(number) of \(lines) not in \(seen)")
					}
					XCTAssertTrue(before.contains { element in lines.contains { element.hint.contains($0) } }, "\(label): read by assistive technology")
				}
			}
		}
	}

	// MARK: Reset details

	func testResetDetailsGoWhereThereIsRoom() {
		let screen = CGRect(x: 0, y: 0, width: 1_440, height: 900)
		func side(_ x: CGFloat, _ width: CGFloat = 420, screen: CGRect) -> CreditsPlacement.Side {
			CreditsPlacement.side(panel: CGRect(x: x, y: 100, width: width, height: 700), screen: screen)
		}
		XCTAssertEqual(side(700, screen: screen), .right)
		XCTAssertEqual(side(1_000, screen: screen), .left)
		XCTAssertEqual(side(100, screen: CGRect(x: 0, y: 0, width: 600, height: 900)), .over)
		let trigger = CGRect(x: 25, y: 300, width: 370, height: 24)
		let panel = CGSize(width: 420, height: 700)
		let right = CreditsPlacement.make(side: .right, trigger: trigger, panel: panel, height: 180, screen: 0 ... 900)
		XCTAssertEqual(right.frame, CGRect(x: 430, y: 282, width: 256, height: 180))
		XCTAssertEqual(right.arrow, 30, "the arrow points at the row")
		XCTAssertEqual(CreditsPlacement.make(side: .left, trigger: trigger, panel: panel, height: 180, screen: 0 ... 900).frame.maxX, -10)
		let low = CreditsPlacement.make(side: .right, trigger: trigger.offsetBy(dx: 0, dy: 500), panel: panel, height: 180, screen: 0 ... 900)
		XCTAssertEqual(low.frame.maxY, 892)
		XCTAssertEqual(low.arrow, trigger.midY + 500 - low.frame.minY)
		let over = CreditsPlacement.make(side: .over, trigger: trigger, panel: panel, height: 180, screen: 0 ... 900)
		XCTAssertEqual(over.frame, CGRect(x: 12, y: 330, width: 396, height: 180))
		let overLow = CreditsPlacement.make(side: .over, trigger: trigger.offsetBy(dx: 0, dy: 320), panel: panel, height: 180, screen: 0 ... 900)
		XCTAssertEqual(overLow.frame.maxY, trigger.minY + 320 - 6)
		let details = CGRect(x: 430, y: 282, width: 256, height: 180)
		XCTAssertTrue(CreditsPlacement.keepsOpen(CGPoint(x: 100, y: 310), trigger: trigger, details: details))
		XCTAssertTrue(CreditsPlacement.keepsOpen(CGPoint(x: 500, y: 400), trigger: trigger, details: details))
		XCTAssertTrue(CreditsPlacement.keepsOpen(CGPoint(x: 410, y: 400), trigger: trigger, details: details), "on the way")
		XCTAssertFalse(CreditsPlacement.keepsOpen(CGPoint(x: 100, y: 400), trigger: trigger, details: details))
	}

	func testResetDetailsNeverTakeFocusFromThePanel() async throws {
		let rendered = try await render("reset-right", [:], hint: nil)
		defer { rendered.close() }
		let window = rendered.window
		guard let screen = NSScreen.main else { throw XCTSkip("no screen") }
		window.setFrameOrigin(NSPoint(x: screen.visibleFrame.midX - 200, y: screen.visibleFrame.minY))
		let controller = CreditsFlyoutController(pointer: { .zero })
		let anchor = CreditsFlyoutController.Anchor()
		anchor.view = rendered.view
		anchor.frame = CGRect(x: 25, y: 300, width: 370, height: 24)
		let credits = try XCTUnwrap(rendered.model.quotaClients.lazy.compactMap { $0.resetAllowance?.credits }.first)
		controller.open(client: "codex", credits: [], anchor: anchor, panel: CGSize(width: 420, height: 700), now: .now)
		XCTAssertNil(controller.openClient, "nothing to show")
		controller.open(client: "codex", credits: credits, anchor: anchor, panel: CGSize(width: 420, height: 700), now: .now)
		guard window.screen != nil else { throw XCTSkip("no screen") }
		let details = try XCTUnwrap(controller.window)
		XCTAssertEqual(controller.openClient, "codex")
		XCTAssertFalse(details.canBecomeKey)
		XCTAssertFalse(details.canBecomeMain)
		XCTAssertTrue(details.styleMask.contains(.nonactivatingPanel))
		XCTAssertTrue(details.parent === window)
		controller.close()
		XCTAssertNil(controller.openClient)
		XCTAssertNil(details.parent)
	}

	func testResetDetailsFitTheirContentsAndFollowHover() async throws {
		let rendered = try await MenuBarCase(url("reset-right")).rendered(height: 500)
		defer { rendered.close() }
		let parent = rendered.window
		let panel = rendered.view.bounds.size
		guard let screen = NSScreen.main?.visibleFrame, screen.width >= panel.width + CreditsPlacement.width + 30 else {
			throw XCTSkip("a screen with room for a side flyout is required")
		}
		parent.setFrameOrigin(CGPoint(x: screen.minX + 12, y: screen.midY - panel.height / 2))
		parent.orderFront(nil)
		let row = NSView(frame: CGRect(x: 25, y: panel.height - 140, width: panel.width - 50, height: 24))
		rendered.view.addSubview(row)
		let rowFrame = row.convert(row.bounds, to: nil)
		let anchor = CreditsFlyoutController.Anchor()
		anchor.view = row
		anchor.frame = CGRect(x: rowFrame.minX, y: panel.height - rowFrame.maxY, width: rowFrame.width, height: rowFrame.height)
		let trigger = parent.convertToScreen(rowFrame)
		let pointer = ResetDetailsPointer()
		let controller = CreditsFlyoutController(pointer: pointer.read)
		defer { controller.close() }
		let credits = try XCTUnwrap(rendered.model.quotaClients.first { $0.client == "codex" }?.resetAllowance?.credits)
		let now = rendered.model.currentDate
		pointer.move(to: CGPoint(x: trigger.midX, y: trigger.midY))
		controller.open(client: "codex", credits: credits, anchor: anchor, panel: panel, now: now)
		let details = try XCTUnwrap(controller.window)
		let content = try XCTUnwrap(details.contentView)
		let expected = NSHostingView(rootView: CreditsFlyoutView(client: "codex", credits: credits, now: now,
			side: .right, width: CreditsPlacement.width, arrow: 0)).fittingSize.height
		XCTAssertGreaterThan(expected, 0)
		XCTAssertEqual(details.frame.height, expected, accuracy: 1, "the child window fits its SwiftUI content")
		XCTAssertEqual(content.bounds.height, expected, accuracy: 1, "the hosted content has room to draw")
		XCTAssertGreaterThan(details.frame.minX, trigger.maxX)

		func assertKeptOpen(at point: CGPoint, _ location: String) async throws {
			pointer.move(to: point)
			let deadline = ContinuousClock.now + .seconds(2)
			while controller.window === details, pointer.sampleSpan < CreditsFlyoutController.grace, ContinuousClock.now < deadline {
				try await Task.sleep(for: .milliseconds(20))
			}
			XCTAssertTrue(controller.window === details, "hovering over \(location) must keep the same flyout open")
			XCTAssertGreaterThanOrEqual(pointer.sampleSpan, CreditsFlyoutController.grace, "sampled \(location) for the dismissal interval")
		}

		try await assertKeptOpen(at: CGPoint(x: trigger.midX, y: trigger.midY), "the trigger")
		try await assertKeptOpen(at: CGPoint(x: (trigger.maxX + details.frame.minX) / 2, y: trigger.midY), "the corridor")
		try await assertKeptOpen(at: CGPoint(x: details.frame.midX, y: details.frame.midY), "the details")
		pointer.move(to: CGPoint(x: trigger.midX, y: min(trigger.minY, details.frame.minY) - 20))
		let deadline = ContinuousClock.now + .seconds(2)
		while controller.window != nil, ContinuousClock.now < deadline {
			try await Task.sleep(for: .milliseconds(20))
		}
		XCTAssertNil(controller.window, "leaving the flyout and trigger dismisses")
		XCTAssertGreaterThanOrEqual(pointer.sampleSpan, CreditsFlyoutController.grace)
	}

	func testResetDetailsKeepTheSameWindowThroughATriggerClick() async throws {
		let rendered = try await MenuBarCase(url("reset-right")).rendered(height: 500)
		defer { rendered.close() }
		let parent = rendered.window
		let panel = rendered.view.bounds.size
		let client = try XCTUnwrap(rendered.model.quotaClients.first { $0.client == "codex" })
		let credits = try XCTUnwrap(client.resetAllowance?.credits)
		let now = rendered.model.currentDate
		let pointer = ResetDetailsPointer()
		let controller = CreditsFlyoutController(pointer: pointer.read)
		defer { controller.close() }
		let hosting = NSHostingView(rootView: QuotaPanelView(clients: [client], clock: { now }, credits: controller)
			.frame(width: panel.width, alignment: .topLeading)
			.environment(\.panelSize, panel)
			.coordinateSpace(name: HintSurface.space))
		hosting.frame = rendered.view.frame
		parent.contentView = hosting
		rendered.makeKeyboardWindow()
		try await waitForKeyWindow(parent)
		parent.makeFirstResponder(nil)
		hosting.layoutSubtreeIfNeeded()
		try await rendered.settle()
		let row = try XCTUnwrap(resetDetailsAnchor(in: hosting))
		let trigger = row.convert(row.bounds, to: nil)
		let point = CGPoint(x: trigger.midX, y: trigger.midY)
		XCTAssertTrue(hosting.bounds.contains(hosting.convert(point, from: nil)))
		pointer.move(to: parent.convertPoint(toScreen: point))
		let anchor = CreditsFlyoutController.Anchor()
		anchor.view = row
		anchor.frame = CGRect(x: trigger.minX, y: panel.height - trigger.maxY, width: trigger.width, height: trigger.height)

		func open() throws -> NSPanel {
			controller.open(client: client.client, credits: credits, anchor: anchor, panel: panel, now: now)
			return try XCTUnwrap(controller.window)
		}

		func send(_ type: NSEvent.EventType, to target: NSWindow, at point: CGPoint) throws {
			let event = try XCTUnwrap(NSEvent.mouseEvent(with: type, location: point, modifierFlags: [],
				timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: target.windowNumber, context: nil,
				eventNumber: 1, clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
			XCTAssertTrue(event.window === target)
			NSApp.sendEvent(event)
		}

		// Initial keyboard focus may open details before the hosting view reaches its final size.
		// Seed a fresh child at the settled trigger before clicking the row.
		controller.close()
		XCTAssertNil(controller.window, "discard any details window opened during layout")
		let first = try open()
		XCTAssertFalse(controller.holds)
		XCTAssertTrue(NSApp.keyWindow === parent)
		try send(.leftMouseDown, to: parent, at: point)
		XCTAssertTrue(controller.window === first, "mouse-down on the trigger must keep the open child")
		try send(.leftMouseUp, to: parent, at: point)
		try await rendered.settle()
		XCTAssertTrue(controller.window === first, "focus must keep the original child")
		XCTAssertTrue(controller.holds, "the trigger received the click and gained focus")
		XCTAssertTrue(NSApp.keyWindow === parent)

		let child = try XCTUnwrap(controller.window)
		try send(.leftMouseDown, to: child, at: CGPoint(x: child.frame.width / 2, y: child.frame.height / 2))
		XCTAssertTrue(controller.window === child)
		XCTAssertTrue(NSApp.keyWindow === parent)
		let outside = CGPoint(x: hosting.bounds.midX, y: 2)
		XCTAssertFalse(trigger.contains(outside))
		try send(.leftMouseDown, to: parent, at: outside)
		try send(.leftMouseUp, to: parent, at: outside)
		XCTAssertNil(controller.window, "clicking outside the trigger and child dismisses")

		let other = NSWindow(contentRect: parent.frame, styleMask: [.titled], backing: .buffered, defer: false)
		other.isReleasedWhenClosed = false
		defer { other.close() }
		other.orderFront(nil)
		_ = try open()
		try send(.leftMouseDown, to: other, at: point)
		XCTAssertNil(controller.window, "the same local coordinates in a different window still dismiss")
		other.orderOut(nil)
		try await waitForKeyWindow(parent)
		_ = try open()
		NSApp.sendEvent(try XCTUnwrap(rendered.key("\u{1b}", code: 53)))
		XCTAssertNil(controller.window, "Escape dismisses the flyout")
		XCTAssertTrue(NSApp.keyWindow === parent)
	}

	private func resetDetailsAnchor(in view: NSView) -> CreditsAnchorNSView? {
		(view as? CreditsAnchorNSView) ?? view.subviews.lazy.compactMap { self.resetDetailsAnchor(in: $0) }.first
	}

	@MainActor
	private final class ResetDetailsPointer {
		private var location = CGPoint.zero
		private var firstSample: ContinuousClock.Instant?
		private(set) var sampleSpan = Duration.zero

		func move(to point: CGPoint) {
			location = point
			firstSample = nil
			sampleSpan = .zero
		}

		func read() -> CGPoint {
			let now = ContinuousClock.now
			let first = firstSample ?? now
			firstSample = first
			sampleSpan = now - first
			return location
		}
	}

	func testResetDetailsCloseIfTheOpenClientsSnapshotChanges() async throws {
		let item = try MenuBarCase(url("reset-right"))
		func snapshot(changed client: String) async throws -> [DesktopSubscriptionClientV1] {
			let replacement = try MenuBarCase(url("reset-right")) { wire in
				Self.edit(&wire, ["data", "subscription"]) { subscription in
					var clients = subscription["clients"] as! [[String: Any]]
					let index = clients.firstIndex { $0["client"] as? String == client }!
					if client == "claude" {
						clients[index]["plan"] = "max"
					} else {
						Self.edit(&clients[index], ["reset_allowance"]) { allowance in
							var credits = allowance["credits"] as! [[String: Any]]
							credits[0]["status"] = "used"
							allowance["remaining"] = 2
							allowance["credits"] = credits
						}
					}
					subscription["clients"] = clients
				}
			}
			return await replacement.model().0.quotaClients
		}

		let rendered = try await item.rendered(height: 700)
		defer { rendered.close() }
		let base = rendered.model.quotaClients
		let otherClient = try await snapshot(changed: "claude")
		let openClient = try await snapshot(changed: "codex")
		XCTAssertNotEqual(base, otherClient)
		XCTAssertEqual(base.first { $0.client == "codex" }, otherClient.first { $0.client == "codex" })
		XCTAssertNotEqual(base.first { $0.client == "codex" }, openClient.first { $0.client == "codex" })

		let controller = CreditsFlyoutController()
		controller.holds = true
		let hosting = NSHostingView(rootView: QuotaPanelView(clients: base, credits: controller))
		hosting.frame = rendered.view.frame
		rendered.window.contentView = hosting
		rendered.window.orderFront(nil)
		defer { controller.close() }
		func settle() async throws {
			for _ in 0 ..< 8 {
				hosting.layoutSubtreeIfNeeded()
				try await Task.sleep(for: .milliseconds(30))
			}
		}
		func update(_ clients: [DesktopSubscriptionClientV1]) async throws {
			hosting.rootView = QuotaPanelView(clients: clients, credits: controller)
			try await settle()
		}
		let anchor = CreditsFlyoutController.Anchor()
		anchor.view = hosting
		anchor.frame = CGRect(x: 25, y: 300, width: 370, height: 24)
		func open(_ clients: [DesktopSubscriptionClientV1]) async throws -> NSPanel {
			let credits = try XCTUnwrap(clients.first { $0.client == "codex" }?.resetAllowance?.credits)
			controller.open(client: "codex", credits: credits, anchor: anchor,
				panel: CGSize(width: 420, height: 700), now: rendered.model.currentDate)
			try await settle()
			return try XCTUnwrap(controller.window, "the flyout survives the initial layout")
		}

		try await settle()
		let window = try await open(base)
		try await update(base)
		XCTAssertTrue(controller.window === window, "the same snapshot keeps its flyout")
		try await update(otherClient)
		XCTAssertTrue(controller.window === window, "a change to the other client keeps its flyout")
		try await update(openClient)
		XCTAssertNil(controller.openClient, "a change to the open client closes its flyout")
		XCTAssertNil(window.parent, "the stale reset credits must be withdrawn after refresh")

		let reopened = try await open(openClient)
		try await update(openClient.filter { $0.client != "codex" })
		XCTAssertNil(controller.openClient, "removing the open client closes its flyout")
		XCTAssertNil(reopened.parent)
	}

	func testEachResetCreditStatesWhatItIsWorth() throws {
		let now = Date(timeIntervalSince1970: 1_786_615_200)
		func credit(_ status: String, left: TimeInterval?) throws -> CreditPresentation {
			var json: [String: Any] = ["key": "k", "title": "Full reset", "status": status]
			json["expires_at"] = left.map { now.addingTimeInterval($0).formatted(.iso8601) } ?? NSNull()
			return CreditPresentation(try JSONDecoder().decode(DesktopResetCreditV1.self, from: JSONSerialization.data(withJSONObject: json)), now: now)
		}
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let soon = try credit("available", left: 2 * 86_400)
		XCTAssertEqual(soon.title, t(DesktopCopy.quotaCreditFullReset))
		XCTAssertTrue(soon.expiresSoon)
		XCTAssertFalse(try credit("available", left: 4 * 86_400).expiresSoon)
		let used = try credit("used", left: 2 * 86_400)
		XCTAssertEqual(used.state, t(DesktopCopy.quotaCreditUsed))
		XCTAssertFalse(used.available || used.expiresSoon)
		XCTAssertEqual(try credit("expired", left: -60).state, t(DesktopCopy.quotaCreditExpired))
		XCTAssertNil(try credit("invented", left: nil).state, "an unknown status is not shown")
	}

	// MARK: Scrolling and tabs

	func testOpeningADetailScrollsOnlyAsFarAsItsCardNeeds() {
		func offset(_ current: CGFloat, _ card: CGRect) -> CGFloat { PanelScroll.offset(current: current, viewport: 400, card: card) }
		XCTAssertEqual(offset(100, CGRect(x: 0, y: 120, width: 1, height: 200)), 100, "already whole")
		XCTAssertEqual(offset(100, CGRect(x: 0, y: 60, width: 1, height: 200)), 50)
		XCTAssertEqual(offset(100, CGRect(x: 0, y: 400, width: 1, height: 200)), 210)
		XCTAssertEqual(offset(100, CGRect(x: 0, y: 400, width: 1, height: 900)), 390, "its top stays visible")
	}

	func testTabsShareTheRowAndKeepWhatTheirNamesNeed() {
		XCTAssertEqual(PanelTabLayout.widths(minimums: [10, 20, 30], available: 120), [40, 40, 40])
		XCTAssertEqual(PanelTabLayout.widths(minimums: [10, 60, 30], available: 120), [30, 60, 30])
		let tight = PanelTabLayout.widths(minimums: [60, 90], available: 100)
		XCTAssertEqual(tight[0], 40, accuracy: 0.001)
		XCTAssertEqual(tight[1], 60, accuracy: 0.001)
	}

	/// Neighbouring names stay apart, and the outer ones off the row's edges.
	func testTabNamesKeepTheirDistanceInEveryLanguageAndWidth() async throws {
		for language in ["zh", "en"] {
			for width in ["280", "420"] {
				for tab in ["quota", "usage", "breakdown", "attribution", "sessions"] {
					let label = "\(language) \(width) \(tab)"
					let rendered = try await render("usage-all-today", ["lang": language, "width": width, "theme": "dark", "tab": tab], hint: nil)
					defer { rendered.close() }
					let titles = rendered.model.panelTabs.map(\.title)
					let frames = titles.compactMap { title in rendered.elements.first { $0.text.hasPrefix(title) }?.frame }
					XCTAssertEqual(frames.count, 5, label)
					let row = frames.dropFirst().reduce(frames[0]) { $0.union($1) }
					let image = try bitmap(rendered.view)
					let ink = inkColumns(image, in: row)
					var runs = [(Int, Int)]()
					for column in ink {
						if let last = runs.last, column - last.1 <= 18 { runs[runs.count - 1].1 = column } else { runs.append((column, column)) }
					}
					XCTAssertEqual(runs.count, 5, "\(label): \(runs)")
					XCTAssertGreaterThanOrEqual(CGFloat(runs[0].0) / 2 - row.minX, 5, label)
					XCTAssertGreaterThanOrEqual(row.maxX - CGFloat(runs[runs.count - 1].1) / 2, 5, label)
				}
			}
		}
	}

	// MARK: Pages

	func testLegacyMenuBarCasesDecodeWithoutPricingIdentityFields() throws {
		for name in ["usage-all-today", "breakdown-hover-write", "attribution-models-statuses", "sessions-all-tags", "reset-right"] {
			let fixture = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url(name))) as? [String: Any])
			let envelope = try XCTUnwrap(fixture["envelope"] as? [String: Any])
			let decoded = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: envelope))
			XCTAssertEqual(decoded.data.wireVersion, 1, name)
			let models = decoded.data.pricing?.scopes.flatMap { $0.periods.flatMap(\.models) } ?? []
			XCTAssertTrue(models.allSatisfy { $0.mappings == nil && $0.unmappedReasons == nil }, name)
		}
	}

	func testEveryPageShowsItsTextUnclippedInEveryLanguageAppearanceAndWidth() async throws {
		let pages: [(String, (MenuBarViewModel) -> [String])] = [
			("usage-all-today", { $0.usagePanel.chips.flatMap { [$0.label, $0.value] } }),
			("breakdown-hover-write", { model in
				let panel = model.breakdownPanel
				return (panel.models.prefix(4) + panel.tokenMix + panel.clientRows).flatMap { [$0.name, $0.value] }
					+ [t(DesktopCopy.modelsTitle), t(DesktopCopy.tokenMixTitle), t(DesktopCopy.perClientTitle)]
			}),
			("attribution-models-statuses", { model in
				let panel = model.attributionPanel
				return (panel.tiers + panel.providers + panel.models.prefix(4)).flatMap { [$0.name, $0.value] }
					+ [t(DesktopCopy.qualityByModel), t(DesktopCopy.pricingTitle)] + panel.unpricedModels
			}),
			("sessions-all-tags", { model in
				let scope = model.sessionsPanel.scope
				return scope.stats.flatMap { [$0.label, $0.value] } + scope.projects.prefix(6).flatMap { [$0.label, $0.duration] }
					+ scope.rows.prefix(6).flatMap { [$0.title, $0.detail, $0.duration, $0.age] + [$0.tag].compactMap { $0 } }
			}),
			("reset-right", { _ in ["Codex", "Claude", t(DesktopCopy.quotaOfficialResets)] }),
		]
		for (name, expected) in pages {
			for language in ["zh", "en"] {
				for theme in ["dark", "light"] {
					for width in ["280", "420"] {
						let label = "\(name) \(language) \(theme) \(width)"
						let rendered = try await render(name, ["lang": language, "theme": theme, "width": width], hint: nil)
						defer { rendered.close() }
						let model = rendered.model
						let spoken = rendered.elements.map(\.text).joined(separator: "\n")
						let shared = [model.hero.amount.text, model.hero.tokens] + model.clientTabs.map(\.label) + model.periodOptions.map(\.label)
						for text in shared + expected(model) where text != "—" {
							XCTAssertTrue(spoken.contains(text), "\(label): \(text) not in \(spoken)")
						}
						let document = try XCTUnwrap(rendered.scroll?.documentView, label)
						XCTAssertEqual(document.frame.width, CGFloat(Int(width)!), accuracy: 0.5, label)
						XCTAssertLessThanOrEqual(document.frame.height, rendered.scroll!.contentView.bounds.height + 0.5, "\(label): the rendering holds the whole page")
						let seen = try text(rendered.view, language)
						try checkGeometry(seen, in: rendered.view, language, label)
						let joined = compact(seen.map(\.string).joined())
						let wanted = ([model.hero.amount.text] + expected(model)).flatMap(numbers)
						let missing = try wanted.filter { try !joined.contains($0) && !readsInPlace($0, rendered, language) }
						XCTAssertLessThanOrEqual(Double(missing.count), 0.1 * Double(wanted.count), "\(label): \(missing) not in \(joined)")
					}
				}
			}
		}
	}

	// MARK: Panel states

	func testOnlyADataSetOlderThanSixHoursSaysItIsTheLastOne() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		for (hours, aged) in [(5.9, false), (6.1, true)] {
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope())),
				now: { Date(timeIntervalSince1970: 1_786_615_200 + hours * 3_600) })
			await model.coordinator.refresh()
			let generated = try XCTUnwrap(model.snapshot?.generatedAt)
			let age = DesktopFormat.ago(generated, now: model.currentDate)
			XCTAssertEqual(model.freshnessText, aged ? t(DesktopCopy.freshnessLastUpdated, age) : age)
		}
	}

	func testTheScanLineWaitsForTheHelpersFirstReport() async throws {
		let host = StubDesktopHost(behavior: .envelope(WireFixture.envelope()))
		let model = await makeModel(host: host)
		await model.coordinator.refresh()
		XCTAssertFalse(model.showsScanLine)
		host.importingProgress = .waiting
		host.behavior = .suspendedEnvelope(WireFixture.envelope())
		Task { await model.coordinator.refresh() }
		for _ in 0 ..< 200 where !model.showsScanProgressStatus { await Task.yield() }
		XCTAssertFalse(model.showsScanLine)
		host.resume()
	}

	func testUnreadableUsageShowsOneErrorAndNoAge() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let item = try MenuBarCase(url("usage-all-today"), ["lang": "zh"]) { wire in
			wire["warnings"] = ["usage_unavailable"]
			wire["status"] = "partial"
			Self.edit(&wire, ["data", "usage", "presentation"]) {
				$0["available"] = false
				$0["scopes"] = [] as [Any]
			}
			Self.edit(&wire, ["data", "health"]) { $0["checks"] = [] }
		}
		let (model, _) = await item.model()
		XCTAssertTrue(model.usageUnreadable)
		XCTAssertNil(model.freshnessText)
		XCTAssertEqual(model.notices.map(\.text), [t(DesktopCopy.failing)])
		XCTAssertEqual(model.notices.first?.severity, .error)
		XCTAssertEqual(model.hero.amount, .none)
	}

	func testCoverageWithAnUnpricedCallNeverReads100() async throws {
		let rows = try MenuBarCase(url("attribution-models-statuses")) { wire in
			Self.edit(&wire, ["data", "usage", "presentation"]) { presentation in
				presentation["scopes"] = (presentation["scopes"] as! [[String: Any]]).map { scope in
					var scope = scope
					Self.edit(&scope, ["pricing"]) { pricing in
						pricing["items"] = (pricing["items"] as! [[String: Any]]).map {
							$0.merging(["coverage": "100.00", "unpriced_events": 1]) { $1 }
						}
					}
					return scope
				}
			}
		}
		let (model, _) = await rows.model()
		XCTAssertEqual(model.attributionPanel.coverage, 99.9)
	}

	/// Rows without the fields this version added are still shown, and no
	/// amount, duration or split is made up for them.
	func testOneHourCacheWriteIsAnExplanationOnlyForTheHost() async throws {
		for (language, copy) in [("en", "Includes 1 h 30"), ("zh", "其中 1 小时 30")] {
			let item = try MenuBarCase(url("breakdown-hover-write"), ["lang": language]) { wire in
				Self.edit(&wire, ["data", "usage", "presentation"]) { presentation in
					var scopes = presentation["scopes"] as! [[String: Any]]
					let all = scopes.firstIndex { $0["client"] as? String == "all" }!
					Self.edit(&scopes[all], ["periods"]) { periods in
						var items = periods["items"] as! [[String: Any]]
						let today = items.firstIndex { $0["period"] as? String == "today" }!
						Self.edit(&items[today], ["totals"]) { totals in
							totals["cache_write_tokens"] = 61
							totals["cache_write_1h_tokens"] = 30
						}
						periods["items"] = items
					}
					presentation["scopes"] = scopes
				}
			}
			item.applyEnvironment()
			let (model, _) = await item.model()
			XCTAssertEqual(model.activePeriod?.totals.cacheWrite1hTokens, 30)
			let writes = try XCTUnwrap(model.breakdownPanel.tokenMix.last)
			XCTAssertEqual(writes.value, "61")
			XCTAssertEqual(writes.hint, [copy])

			let snapshot = try XCTUnwrap(model.snapshot?.usage)
			let encoded = try JSONEncoder().encode(AppGroupUsageSnapshotV1(snapshot))
			let payload = try XCTUnwrap(JSONSerialization.jsonObject(with: encoded) as? [String: Any])
			let presentation = try JSONSerialization.data(withJSONObject: XCTUnwrap(payload["presentation"]))
			XCTAssertFalse(String(decoding: presentation, as: UTF8.self).contains("cache_write_1h_tokens"))
			let decoded = try JSONDecoder().decode(AppGroupUsageSnapshotV1.self, from: encoded)
			XCTAssertEqual(decoded.tokens, snapshot.tokens, "preserve the legacy aggregate token dictionary")
			let totals = decoded.presentation.scopes.first { $0.client == "all" }?.periods.items.first { $0.period == "today" }?.totals
			XCTAssertEqual(totals?.cacheWriteTokens, 61)
		}
	}

	func testLegacyIncompleteTotalsCannotOverrideThePriceProjection() async throws {
		for (known, projection, expected) in [("4.00", false, "≈$4.00"), ("0", false, "—"), ("4.00", true, "$77.00")] {
			let item = try MenuBarCase(url("breakdown-hover-write"), ["lang": "en"]) { wire in
				Self.edit(&wire, ["data", "usage", "presentation"]) { presentation in
					presentation["scopes"] = (presentation["scopes"] as! [[String: Any]]).map { scope in
						var scope = scope
						Self.edit(&scope, ["periods"]) { periods in
							periods["items"] = (periods["items"] as! [[String: Any]]).map { item in
								var item = item
								Self.edit(&item, ["totals"]) { totals in
									totals["pricing_complete"] = false
									totals["unpriced_components"] = 1
									totals["provider_cost"] = "4.00"
									totals["known_provider_cost"] = known
								}
								return item
							}
						}
						return scope
					}
				}
				if projection {
					Self.edit(&wire, ["data", "pricing"]) { pricing in
						pricing["scopes"] = (pricing["scopes"] as! [[String: Any]]).map { scope in
							var scope = scope
							scope["periods"] = (scope["periods"] as! [[String: Any]]).map { period in
								var period = period
								Self.edit(&period, ["pricing", "api_equivalent"]) {
									$0["status"] = "complete"
									$0["amount"] = "77.00"
									$0["known_amount"] = "77.00"
								}
								return period
							}
							return scope
						}
					}
				} else {
					Self.edit(&wire, ["data"]) { $0["pricing"] = nil }
				}
			}
			item.applyEnvironment()
			let (model, _) = await item.model()
			model.preferences.menuBarValue = .cost
			XCTAssertEqual(model.hero.amount.text, expected)
			XCTAssertEqual(model.menuBarText, expected)
			XCTAssertEqual(model.clientTabs.map(\.id), ["all", "codex", "claude", "antigravity"])
			XCTAssertEqual(model.clientTabs.map(\.value), [expected, expected, expected, "—"])
		}
	}

	func testAProviderKeepsThreeVisiblePartsAtBothPanelWidths() {
		for track in [CGFloat(236), 376] {
			let widths = RowBarView.segmentWidths(share: 0.001, shares: [0.98, 0.01, 0.01], track: track)
			XCTAssertEqual(widths, [2, 2, 2])
			let longer = RowBarView.segmentWidths(share: 0.04, shares: [0.98, 0.01, 0.01], track: track)
			XCTAssertEqual(longer.reduce(0, +), track * 0.04, accuracy: 0.001)
			XCTAssertEqual(Array(longer.suffix(2)), [2, 2])
		}
	}

	func testOnlyMultipleExecutionTiersMakeACard() async throws {
		for keys in [["fast"], ["ultrafast"], ["unknown"], ["standard", "fast"]] {
			let item = try MenuBarCase(url("breakdown-hover-write")) { wire in
				Self.edit(&wire, ["data", "pricing"]) { pricing in
					pricing["scopes"] = (pricing["scopes"] as! [[String: Any]]).map { scope in
						var scope = scope
						scope["periods"] = (scope["periods"] as! [[String: Any]]).map { period in
							var period = period
							let template = (period["tiers"] as! [[String: Any]])[0]
							period["tiers"] = keys.map { template.merging(["key": $0]) { $1 } }
							return period
						}
						return scope
					}
				}
			}
			let (model, _) = await item.model()
			XCTAssertEqual(model.attributionPanel.state, .ready)
			XCTAssertEqual(model.attributionPanel.executionTiers.map(\.id), keys.count == 1 ? [] : keys.map { "tier.\($0)" })
		}
	}

	func testAnOlderHelpersWireIsShownWithoutInventedValues() async throws {
		let old = try MenuBarCase(url("breakdown-hover-write"), ["hint": ""]) { wire in
			Self.edit(&wire, ["data"]) { $0["pricing"] = nil }
			Self.edit(&wire, ["data", "usage", "presentation"]) { presentation in
				presentation["scopes"] = (presentation["scopes"] as! [[String: Any]]).map { scope in
					var scope = scope
					Self.edit(&scope, ["periods"]) { periods in
						periods["items"] = (periods["items"] as! [[String: Any]]).map { item in
							var item = item
							Self.edit(&item, ["totals"]) { $0["cache_write_1h_tokens"] = nil }
							return item
						}
					}
					return scope
				}
			}
		}
		let (model, _) = await old.model()
		let mix = try XCTUnwrap(model.breakdownPanel.tokenMix.first { $0.id == "cache-write" })
		XCTAssertNotEqual(mix.value, "0")
		XCTAssertEqual(mix.hint, [], "no split of cache writes that was not reported")
		XCTAssertEqual(model.breakdownPanel.state, .ready)
		model.selectPanel(.attribution)
		let panel = model.attributionPanel
		XCTAssertEqual(panel.state, .ready)
		XCTAssertFalse(panel.providers.isEmpty)
		XCTAssertEqual(panel.executionTiers, [])
		for row in panel.models where row.value == "—" { XCTAssertNil(row.share, row.name) }
	}

	func testRowsOfOneListTakeTheirSeriesInOrderAndClaudeItsOwnColour() async throws {
		let (model, _) = await (try MenuBarCase(url("breakdown-hover-write"))).model()
		let panel = model.breakdownPanel
		XCTAssertEqual(panel.models.prefix(4).map(\.tone), (0 ..< 4).map { .series($0) })
		XCTAssertEqual(panel.tokenMix.map(\.tone), [.series(0), .series(1), .series(2), .warning])
		XCTAssertEqual(panel.clientRows.map(\.tone), [.series(0), .series(3)])
		let long = try XCTUnwrap(panel.tokenMix.last)
		XCTAssertEqual(long.hint.count, 1)
		XCTAssertEqual(model.attributionPanel.tiers.map(\.tone), [.good, .series(1), .warning])
	}

	/// Only what needs the user takes a line; the rest is a dot on Health.
	func testTheStripCarriesOnlyWhatNeedsTheUserAndNamesTheLockItMeans() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		func model(_ checks: [[String: Any]], warnings: [String] = []) async -> MenuBarViewModel {
			let health: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": checks.count,
				"warnings": checks.count, "errors": 0, "checks": checks]
			let store = AppGroupSnapshotStore(directoryURL: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString))
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health, warnings: warnings))), snapshotStore: store)
			await model.coordinator.refresh()
			return model
		}
		func lock(_ name: String, _ reason: String) -> [String: Any] {
			["name": "\(name)_lock", "status": "warning", "code": reason, "resource": name, "reason": reason]
		}
		for (check, text) in [
			(lock("scan", "lock_legacy"), DesktopCopy.healthNoticeLegacyScan), (lock("state", "lock_legacy"), DesktopCopy.healthNoticeLegacy),
			(lock("scan", "lock_owner_unknown"), DesktopCopy.healthNoticeOwnerUnknownScan), (lock("state", "lock_owner_unknown"), DesktopCopy.healthNoticeOwnerUnknown),
		] {
			let shown = await model([check])
			XCTAssertEqual(shown.notices.map(\.text), [t(text)])
			XCTAssertEqual(shown.notices.first?.opensHealthDetail, true)
		}
		let quiet = await model([lock("scan", "lock_live"), lock("state", "lock_live"), ["name": "database", "status": "warning"]])
		XCTAssertEqual(quiet.notices, [])
		XCTAssertEqual(quiet.healthAttention, .warning)
		let clear = await model([["name": "database", "status": "ok"]])
		XCTAssertNil(clear.healthAttention)
		let failed = await model([["name": "database", "status": "error"], ["name": "prices", "status": "error"]])
		XCTAssertEqual(failed.notices.count, 1)
		XCTAssertEqual(failed.notices.first?.severity, .error)
		XCTAssertEqual(failed.healthAttention, .error)
		let unread = await model([], warnings: ["sessions_unavailable", "source_coverage_partial"])
		XCTAssertEqual(unread.notices.map(\.text), [t(DesktopCopy.warningSessionsUnavailable)])
	}

	func testNormalScanAndExemptRegistrationChecksPassWithoutDots() async throws {
		let registration = ["launchservices_conflict", "launchservices_stale", "launchservices_unknown"].map {
			["name": "launchservices", "status": "warning", "code": $0]
		}
		let scan = ["name": "scan_lock", "status": "warning", "code": "lock_live", "reason": "lock_live", "resource": "scan"]
		let health: [String: Any] = ["available": true, "status": "degraded", "healthy": false, "problems": 4,
			"warnings": 4, "errors": 0, "checks": [scan] + registration]
		let store = AppGroupSnapshotStore(directoryURL: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString))
		let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(health: health))), snapshotStore: store)
		await model.coordinator.refresh()
		XCTAssertEqual(model.notices, [])
		XCTAssertNil(model.healthAttention)
		XCTAssertEqual(model.healthDetail.rows.map(\.status), Array(repeating: t(DesktopCopy.healthStatusOK), count: 4))
		XCTAssertTrue(model.healthDetail.rows.allSatisfy { $0.severity == nil })
	}

	func testAConversationWithoutAProjectIsNamedOnce() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		func row(_ project: String, title: String?) async -> SessionScopeRow? {
			var recent = WireFixture.scopeRecent(project: project, model: "gpt-5")
			recent["title"] = title
			let view = WireFixture.sessionScopeView(recent: [recent])
			let model = await makeModel(host: StubDesktopHost(behavior: .envelope(WireFixture.envelope(sessionScope: .custom(view)))))
			await model.coordinator.refresh()
			model.beginSessionScopePresentation()
			await model.synchronizeSessionScope()
			return model.sessionsPanel.scope.rows.first
		}
		let untitled = await row("Codex chats", title: nil)
		XCTAssertEqual(untitled?.title, t("Codex chats"))
		XCTAssertEqual(untitled?.detail, "gpt-5")
		let titled = await row("Codex chats", title: "整理购物清单")
		XCTAssertEqual(titled?.title, "整理购物清单")
		XCTAssertEqual(titled?.detail, "gpt-5", "no group label on the second line")
		let project = await row("agent-deck", title: "整理购物清单")
		XCTAssertEqual(project?.detail, "agent-deck · gpt-5")
		let plain = await row("agent-deck", title: nil)
		XCTAssertEqual(plain?.detail, "gpt-5")
	}

	// MARK: Session detail

	/// A detail takes the place of the recent list only; Escape returns to it.
	func testADetailReplacesOnlyTheRecentCardAndEscapeClosesItFirst() async throws {
		let item = try MenuBarCase(url("sessions-all-tags"), ["lang": "zh"])
		let opened = try await item.rendered(height: 1_200) { preset, model in
			preset.sessionDetail = model.sessionsPanel.scope.rows.first?.id
		}
		defer { opened.close() }
		let scope = opened.model.sessionsPanel.scope
		let row = try XCTUnwrap(scope.rows.first)
		func spoken() -> String { opened.elements.map(\.text).joined(separator: "\n") }
		XCTAssertTrue(spoken().contains(row.session.sessionID), spoken())
		XCTAssertTrue(spoken().contains(t(DesktopCopy.sessionsProjectRows)))
		XCTAssertTrue(spoken().contains(scope.stats[0].value))
		let other = try XCTUnwrap(scope.rows.last)
		XCTAssertFalse(spoken().contains(other.detail + ", " + other.age), "the list is gone")
		let escape = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: opened.window.windowNumber,
			context: nil, characters: "\u{1b}", charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53))
		XCTAssertTrue(opened.view.performKeyEquivalent(with: escape))
		try await opened.settle()
		XCTAssertFalse(spoken().contains(row.session.sessionID))
		XCTAssertTrue(spoken().contains(other.detail + ", " + other.age))
		XCTAssertFalse(opened.view.performKeyEquivalent(with: escape), "the next Escape is the panel's")
	}

	func testSessionMouseFocusDoesNotDrawOutlines() async throws {
		for width in ["280", "420"] {
			let panel = try await openSessionInputWindow(width: width)
			defer { panel.close() }
			let auxiliary = t(DesktopCopy.sessionScopeAuxiliary)
			try await click(try XCTUnwrap(panel.elements.first { $0.text == auxiliary }), in: panel)
			XCTAssertTrue(panel.model.sessionsPanel.scope.choices.contains { $0.id == .auxiliary && $0.pressed })
			try assertSessionFocus(in: panel, outline: false) { $0.text == auxiliary }

			panel.scrollTo(try XCTUnwrap(panel.recentRow(0)), inset: 24)
			try await panel.settle()
			try await click(try XCTUnwrap(panel.recentRow(0)), in: panel)
			try assertSessionFocus(in: panel, outline: false) { $0.text == t(DesktopCopy.sessionOriginBack) }

			let back = try XCTUnwrap(panel.elements.first { $0.text == t(DesktopCopy.sessionOriginBack) })
			try await click(back, in: panel)
			let restored = try XCTUnwrap(panel.recentRow(0))
			try assertSessionFocus(in: panel, outline: false) { $0.text == restored.text }
		}
	}

	func testSessionKeyboardFocusDrawsOutlinesAfterMouseInput() async throws {
		for width in ["280", "420"] {
			let panel = try await openSessionInputWindow(width: width)
			defer { panel.close() }
			let backLabel = t(DesktopCopy.sessionOriginBack)
			panel.scrollTo(try XCTUnwrap(panel.recentRow(1)), inset: 24)
			try await panel.settle()
			try await click(try XCTUnwrap(panel.recentRow(1)), in: panel)
			try assertSessionFocus(in: panel, outline: false) { $0.text == backLabel }

			try await panel.post(try XCTUnwrap(panel.key("\r", code: 36)))
			let row = try XCTUnwrap(panel.recentRow(1))
			try assertSessionFocus(in: panel, outline: true) { $0.text == row.text }
			try await panel.post(try XCTUnwrap(panel.key(" ", code: 49)))
			try assertSessionFocus(in: panel, outline: true) { $0.text == backLabel }

			try await click(try XCTUnwrap(panel.elements.first { $0.text == backLabel }), in: panel)
			try assertSessionFocus(in: panel, outline: false) { $0.text == row.text }
			try await panel.post(try XCTUnwrap(panel.key("\r", code: 36)))
			try assertSessionFocus(in: panel, outline: true) { $0.text == backLabel }
			try await panel.post(try XCTUnwrap(panel.key("\u{1b}", code: 53)))
			try assertSessionFocus(in: panel, outline: true) { $0.text == row.text }
		}
	}

	func testEachSessionFocusKeyShowsTheOutlineAfterMouseInput() async throws {
		let keys: [(name: String, character: String, code: UInt16)] = [
			("Tab", "\t", 48),
			("Return", "\r", 36),
			("Space", " ", 49),
			("Escape", "\u{1b}", 53),
			("keypad Enter", "\u{3}", 76),
			("Left", "\u{F702}", 123),
			("Right", "\u{F703}", 124),
			("Down", "\u{F701}", 125),
			("Up", "\u{F700}", 126),
		]
		for width in ["280", "420"] {
			let panel = try await openSessionInputWindow(width: width)
			defer { panel.close() }
			for key in keys {
				try await mouseFocusAuxiliaryScope(in: panel)
				try await panel.post(try XCTUnwrap(panel.key(key.character, code: key.code)))
				let context = "\(key.name) at width \(width)"
				guard let focused = panel.elements.first(where: { panel.isFocused($0) }) else {
					XCTFail("\(context) must leave a focused control")
					continue
				}
				XCTAssertTrue(try hasBlueOutline(in: panel.view, around: focused.frame),
					"\(context) must draw the outline around \(focused.text)")
			}
		}
	}

	func testForeignWindowReturnDoesNotShowTheSessionFocusOutline() async throws {
		for width in ["280", "420"] {
			let panel = try await openSessionInputWindow(width: width)
			defer { panel.close() }
			try await mouseFocusAuxiliaryScope(in: panel)

			let other = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 100, height: 100),
				styleMask: [.titled], backing: .buffered, defer: false)
			other.isReleasedWhenClosed = false
			defer { other.close() }
			other.makeKeyAndOrderFront(nil)
			try await waitForKeyWindow(other)
			XCTAssertFalse(panel.window.isKeyWindow)

			var sawReturnInOtherWindow = false
			let monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
				if event.window === other && event.keyCode == 36 { sawReturnInOtherWindow = true }
				return event
			}
			defer { monitor.map(NSEvent.removeMonitor) }
			// Return stays in the focus-key set of the combined mutation.
			let key = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [],
				timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: other.windowNumber, context: nil,
				characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36))
			try await panel.post(key)
			XCTAssertTrue(sawReturnInOtherWindow, "Return must reach the other window at width \(width)")

			panel.window.makeKeyAndOrderFront(nil)
			try await waitForKeyWindow(panel.window)
			try await panel.settle()
			try assertSessionFocus(in: panel, outline: false) { $0.text == t(DesktopCopy.sessionScopeAuxiliary) }
		}
	}

	func testClosingPopoverResetsTheSessionFocusOutline() async throws {
		for width in ["280", "420"] {
			let panel = try await openSessionInputWindow(width: width)
			defer { panel.close() }
			try await mouseFocusAuxiliaryScope(in: panel)
			let auxiliary = t(DesktopCopy.sessionScopeAuxiliary)

			// Seed the outline with a key the other mutations still recognize.
			try await panel.post(try XCTUnwrap(panel.key("\r", code: 36)))
			try assertSessionFocus(in: panel, outline: true) { $0.text == auxiliary }
			NotificationCenter.default.post(name: NSPopover.didCloseNotification, object: nil)
			try await panel.settle()
			try assertSessionFocus(in: panel, outline: false) { $0.text == auxiliary }
		}
	}

	private func mouseFocusAuxiliaryScope(in panel: MenuBarCase.Rendered) async throws {
		try await waitForKeyWindow(panel.window)
		panel.scrollTo(0)
		try await panel.settle()
		let auxiliary = t(DesktopCopy.sessionScopeAuxiliary)
		try await click(try XCTUnwrap(panel.elements.first { $0.text == auxiliary }), in: panel)
		try assertSessionFocus(in: panel, outline: false) { $0.text == auxiliary }
	}

	private func openSessionInputWindow(width: String) async throws -> MenuBarCase.Rendered {
		let panel = try await sessionCase(width: width).rendered(height: 700)
		panel.makeKeyboardWindow()
		do {
			try await waitForKeyWindow(panel.window)
			panel.window.makeFirstResponder(nil)
			try await panel.settle()
			try await waitForKeyWindow(panel.window)
			return panel
		} catch {
			panel.close()
			throw error
		}
	}

	private func waitForKeyWindow(_ window: NSWindow) async throws {
		func isKey() -> Bool { window.isKeyWindow && NSApp.keyWindow === window }
		if !isKey() {
			NSApp.activate(ignoringOtherApps: true)
			window.makeKeyAndOrderFront(nil)
		}
		let clock = ContinuousClock()
		let deadline = clock.now.advanced(by: .seconds(2))
		while !isKey() && clock.now < deadline {
			try await clock.sleep(for: .milliseconds(20))
		}
		_ = try XCTUnwrap(isKey() ? window : nil, "the target XCTest window must become key")
	}

	private func click(_ element: MenuBarCase.Rendered.Element, in panel: MenuBarCase.Rendered) async throws {
		let point = CGPoint(x: element.frame.midX, y: element.frame.midY)
		XCTAssertTrue(try XCTUnwrap(panel.viewport).contains(point),
			"mouse target \(element.text) must be in the scroll viewport at width \(panel.view.bounds.width)")
		var delivered: [NSEvent.EventType] = []
		let monitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .leftMouseUp]) { event in
			if event.window === panel.window { delivered.append(event.type) }
			return event
		}
		defer { monitor.map(NSEvent.removeMonitor) }
		for type in [NSEvent.EventType.mouseMoved, .leftMouseDown, .leftMouseUp] {
			let event = try XCTUnwrap(NSEvent.mouseEvent(with: type,
				location: CGPoint(x: point.x, y: panel.view.bounds.height - point.y), modifierFlags: [],
				timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: panel.window.windowNumber,
				context: nil, eventNumber: 1, clickCount: type == .mouseMoved ? 0 : 1,
				pressure: type == .leftMouseDown ? 1 : 0))
			NSApp.sendEvent(event)
		}
		try await panel.settle()
		XCTAssertEqual(delivered, [.leftMouseDown, .leftMouseUp])
	}

	private func assertSessionFocus(in panel: MenuBarCase.Rendered, outline: Bool,
		file: StaticString = #filePath, line: UInt = #line,
		matching: (MenuBarCase.Rendered.Element) -> Bool) throws {
		let focused = try XCTUnwrap(panel.elements.first { matching($0) && panel.isFocused($0) },
			"the expected control must still own focus at width \(panel.view.bounds.width)", file: file, line: line)
		XCTAssertEqual(try hasBlueOutline(in: panel.view, around: focused.frame), outline,
			"outline at width \(Int(panel.view.bounds.width)) for \(focused.text)", file: file, line: line)
	}

	private func hasBlueOutline(in view: NSView, around frame: CGRect) throws -> Bool {
		let image = try bitmap(view)
		let bounds = frame.insetBy(dx: -6, dy: -6).intersection(view.bounds)
		guard !bounds.isEmpty else { return false }
		let interior = frame.insetBy(dx: 3, dy: 3)
		var blue = 0
		for y in Int(bounds.minY * 2) ..< Int(bounds.maxY * 2) {
			for x in Int(bounds.minX * 2) ..< Int(bounds.maxX * 2) {
				let point = CGPoint(x: CGFloat(x) / 2, y: CGFloat(y) / 2)
				guard !interior.contains(point), let color = image.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB),
					color.blueComponent > 0.80, (0.32 ... 0.70).contains(color.greenComponent), color.redComponent < 0.40
				else { continue }
				blue += 1
				if blue > 24 { return true }
			}
		}
		return false
	}

	func testRecentRowPressScrollsAfterLayoutAndEscapeRestoresPosition() async throws {
		try await exerciseRecentRow(keyboard: false)
	}

	func testRecentRowAndBackHandleReturnAndSpaceAfterFocusMoves() async throws {
		for title in ["短标题", String(repeating: "足够长的会话标题需要被截断", count: 6)] {
			try await exerciseRecentRow(keyboard: true, title: title)
		}
	}

	private func exerciseRecentRow(keyboard: Bool, title: String? = nil) async throws {
		for width in ["280", "420"] {
			let item = try sessionCase(width: width) { rows in
				if let title { rows[1]["title"] = title }
			}
			let opened = try await item.rendered(height: keyboard ? 620 : 520)
			defer { opened.close() }
			if keyboard {
				opened.makeKeyboardWindow()
				try await opened.settle()
				XCTAssertTrue(opened.window.isKeyWindow)
			}
			let rowIndex = 1
			let row = try XCTUnwrap(opened.model.sessionsPanel.scope.rows.dropFirst().first)
			opened.scrollTo(try XCTUnwrap(opened.recentRow(rowIndex)), inset: 10)
			try await opened.settle()
			let originalOffset = opened.scrollOffset
			XCTAssertGreaterThan(originalOffset, 0)
			XCTAssertTrue(opened.press(try XCTUnwrap(opened.recentRow(rowIndex))))
			try await opened.settle()

			let backLabel = t(DesktopCopy.sessionOriginBack)
			func showsAnyDetail() -> Bool { opened.elements.contains { $0.text == backLabel } }
			func showsOpenedRow() -> Bool {
				let elements = opened.elements
				return elements.contains { $0.text == backLabel } && elements.contains { $0.text == row.session.title }
			}
			XCTAssertTrue(showsOpenedRow(), "the real row opens its own detail at width \(width)")
			XCTAssertNotEqual(opened.scrollOffset, originalOffset, "the new detail changes how much of the card fits")
			let viewport = try XCTUnwrap(opened.viewport)
			let copy = try XCTUnwrap(opened.elements.first { $0.text.contains(t(DesktopCopy.sessionOriginCopyCommand)) })
			XCTAssertLessThanOrEqual(copy.frame.maxY, viewport.maxY, "the detail fits at width \(width)")
			XCTAssertTrue(opened.elements.contains { $0.text.contains(t(DesktopCopy.sessionsProjectRows)) })
			let escape = try XCTUnwrap(opened.key("\u{1b}", code: 53))

			if keyboard {
				for (character, code) in [("\r", UInt16(36)), (" ", UInt16(49))] {
					let back = try XCTUnwrap(opened.elements.first { $0.text == backLabel })
					XCTAssertTrue(opened.isFocused(back), "opening the detail puts keyboard focus on Back")
					let key = try XCTUnwrap(opened.key(character, code: code))
					opened.window.sendEvent(key)
					try await opened.settle()
					XCTAssertFalse(showsAnyDetail(), "the focused Back control accepts key \(code) at width \(width)")
					XCTAssertEqual(opened.scrollOffset, originalOffset, accuracy: 1)
					opened.window.sendEvent(key)
					try await opened.settle()
					XCTAssertTrue(showsOpenedRow(), "the returned row accepts key \(code) at width \(width)")
				}
			}
			XCTAssertTrue(opened.view.performKeyEquivalent(with: escape))
			try await opened.settle()
			XCTAssertFalse(showsAnyDetail())
			XCTAssertEqual(opened.scrollOffset, originalOffset, accuracy: 1)
			XCTAssertFalse(opened.view.performKeyEquivalent(with: escape), "the next Escape is handled by the popover")
		}
	}

	private func sessionCase(width: String = "420", stamp: String? = nil,
		editRows: (inout [[String: Any]]) -> Void = { _ in }) throws -> MenuBarCase {
		try MenuBarCase(url("sessions-all-tags"), ["lang": "zh", "width": width]) { wire in
			Self.edit(&wire, ["data", "session_scope_view"]) { view in
				var rows = view["recent"] as! [[String: Any]]
				editRows(&rows)
				view["recent"] = rows
				if let stamp { view["generated_at"] = stamp }
			}
			if let stamp {
				wire["generated_at"] = stamp
				Self.edit(&wire, ["data"]) { $0["generated_at"] = stamp }
			}
		}
	}

	private func showsDetail(_ rendered: MenuBarCase.Rendered, id: String) -> Bool {
		rendered.elements.contains { $0.text.contains(id) }
	}

	func testOpenDetailUsesRefreshedRowAndOutlivesItsPlaceInRecent() async throws {
		let fresh = try sessionCase(stamp: "2026-08-18T14:30:05Z") { $0[5]["title"] = "后台刷新后的标题" }
		let gone = try sessionCase(stamp: "2026-08-18T14:30:10Z") { rows in
			var new = rows[0]
			new["session_id"] = "case-new"
			rows = [new] + rows.dropLast()
		}
		let back = try sessionCase(stamp: "2026-08-18T14:30:20Z") { rows in
			rows = [rows.removeLast()] + rows
		}
		let opened = try await sessionCase().rendered(height: 620)
		defer { opened.close() }
		opened.makeKeyboardWindow()
		try await opened.settle()
		XCTAssertTrue(opened.window.isKeyWindow)
		let row = try XCTUnwrap(opened.model.sessionsPanel.scope.rows.dropFirst(5).first)
		opened.scrollTo(try XCTUnwrap(opened.recentRow(5)), inset: 10)
		try await opened.settle()
		let offset = opened.scrollOffset
		XCTAssertTrue(opened.press(try XCTUnwrap(opened.recentRow(5))))
		try await opened.settle()
		XCTAssertTrue(showsDetail(opened, id: row.session.sessionID))

		try await opened.refresh(with: fresh)
		XCTAssertTrue(opened.elements.contains { $0.text == "后台刷新后的标题" })
		try await opened.refresh(with: gone)
		XCTAssertFalse(opened.model.sessionsPanel.scope.rows.contains { $0.id == row.id })
		XCTAssertTrue(showsDetail(opened, id: row.session.sessionID), "refresh must keep an open detail when its row leaves Recent")

		let escape = try XCTUnwrap(opened.key("\u{1b}", code: 53))
		XCTAssertTrue(opened.view.performKeyEquivalent(with: escape), "the detail still owns Escape")
		try await opened.settle()
		XCTAssertFalse(showsDetail(opened, id: row.session.sessionID))
		XCTAssertEqual(opened.scrollOffset, offset, accuracy: 1)
		let selected = try XCTUnwrap(opened.model.sessionsPanel.scope.choices.first(where: \.pressed))
		XCTAssertTrue(opened.elements.contains { $0.text == selected.label && opened.isFocused($0) },
			"the selected scope receives focus when the source row is gone")
		try await opened.refresh(with: back)
		XCTAssertTrue(opened.model.sessionsPanel.scope.rows.contains { $0.id == row.id })
		XCTAssertFalse(showsDetail(opened, id: row.session.sessionID), "a returning row must not reopen its old detail")
	}

	func testSessionFilterChangesCloseAnOpenDetail() async throws {
		let changes: [(MenuBarViewModel) -> Void] = [
			{ $0.chooseSessionScope(.work) },
			{ $0.selectPeriod("7d") },
			{ $0.selectClient("codex") },
		]
		for change in changes {
			let opened = try await sessionCase().rendered(height: 700)
			defer { opened.close() }
			let row = try XCTUnwrap(opened.model.sessionsPanel.scope.rows.dropFirst().first)
			XCTAssertTrue(opened.press(try XCTUnwrap(opened.recentRow(1))))
			try await opened.settle()
			XCTAssertTrue(showsDetail(opened, id: row.session.sessionID))
			change(opened.model)
			try await opened.settle()
			XCTAssertFalse(showsDetail(opened, id: row.session.sessionID))
		}
	}

	func testClippedTitleUpdatesOnRefreshAtTheSameWidth() async throws {
		let title = String(repeating: "后台更新后溢出行宽的标题", count: 6)
		let first = try sessionCase { $0[1]["title"] = "短标题" }
		let updated = try sessionCase(stamp: "2026-08-18T14:30:05Z") { $0[1]["title"] = title }
		let opened = try await first.rendered(height: 900)
		defer { opened.close() }
		XCTAssertEqual(try XCTUnwrap(opened.recentRow(1)).hint, "")
		try await opened.refresh(with: updated)
		XCTAssertTrue(try XCTUnwrap(opened.recentRow(1)).hint.contains(title))
	}

	func testEmptyScopeKeepsTheOpenDetailUntilEscape() async throws {
		let stamp = "2026-08-18T14:30:05Z"
		let empty = try MenuBarCase(url("sessions-all-tags")) { wire in
			Self.edit(&wire, ["data", "session_scope_view"]) { view in
				view["recent"] = []
				view["projects"] = []
				view["generated_at"] = stamp
				Self.edit(&view, ["counts"]) { counts in
					counts["sessions"] = 0
					counts["projects"] = 0
					counts["known_duration_ms"] = 0
					counts["missing_duration_count"] = 0
				}
			}
			wire["generated_at"] = stamp
			Self.edit(&wire, ["data"]) { $0["generated_at"] = stamp }
		}
		let opened = try await sessionCase().rendered(height: 700)
		defer { opened.close() }
		opened.scrollTo(try XCTUnwrap(opened.recentRow(5)), inset: 10)
		try await opened.settle()
		let expected = try XCTUnwrap(opened.model.sessionsPanel.scope.rows.dropFirst(5).first)
		XCTAssertTrue(opened.press(try XCTUnwrap(opened.recentRow(5))))
		try await opened.settle()
		try await opened.refresh(with: empty)
		XCTAssertNotNil(opened.model.sessionsPanel.scope.emptyCopy)
		XCTAssertTrue(showsDetail(opened, id: expected.session.sessionID))
		let escape = try XCTUnwrap(opened.key("\u{1b}", code: 53))
		XCTAssertTrue(opened.view.performKeyEquivalent(with: escape))
		try await opened.settle()
		XCTAssertFalse(showsDetail(opened, id: expected.session.sessionID))
		XCTAssertFalse(opened.view.performKeyEquivalent(with: escape))
	}

	func testWithdrawingHintTextCancelsShownAndWaitingHints() async throws {
		final class Fixture: ObservableObject { @Published var lines = ["First"] }
		struct Content: View {
			@ObservedObject var fixture: Fixture
			let controller: HintController

			var body: some View {
				VStack {
					Text("Changing").hint("changing", fixture.lines)
					Text("Empty sibling").hint("sibling", [])
				}
				.frame(width: 240, height: 160)
				.hintSurface(controller)
			}
		}

		let fixture = Fixture()
		let controller = HintController(delay: .milliseconds(180))
		let hosting = NSHostingView(rootView: Content(fixture: fixture, controller: controller))
		hosting.frame = CGRect(x: 0, y: 0, width: 240, height: 160)
		let window = NSWindow(contentRect: hosting.frame, styleMask: [.titled], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.contentView = hosting
		defer { window.close() }
		func settle() async throws {
			for _ in 0 ..< 5 {
				hosting.layoutSubtreeIfNeeded()
				try await Task.sleep(for: .milliseconds(25))
			}
		}
		try await settle()
		controller.show(.init(id: "sibling", lines: ["Unrelated"], titled: false, anchor: .zero))
		fixture.lines = []
		try await settle()
		XCTAssertEqual(controller.shown?.id, "sibling")

		for waiting in [false, true] {
			fixture.lines = ["Available"]
			try await settle()
			let hint = HintController.Hint(id: "changing", lines: fixture.lines, titled: false, anchor: .zero)
			if waiting { controller.begin(hint) } else { controller.show(hint) }
			fixture.lines = []
			try await settle()
			if waiting { try await Task.sleep(for: .milliseconds(250)) }
			XCTAssertNil(controller.shown, "withdrawn text dismisses the \(waiting ? "waiting" : "shown") hint")
		}
	}

	func testUnpublishedYesterdayScopeIsUnavailableInLocalTime() async throws {
		let old = try MenuBarCase(url("sessions-all-tags")) { wire in
			Self.edit(&wire, ["data", "session_scope_view"]) { $0["generated_at"] = "2026-08-16T14:30:00Z" }
		}
		let (model, _) = await old.model()
		XCTAssertNil(model.coordinator.servingHeader)
		XCTAssertFalse(model.sessionScopePanelIsReady)
		XCTAssertTrue(model.sessionsPanel.scope.rows.isEmpty)
	}

	func testWindowMonitorDismissesHintsOnMouseDownAndEscape() async throws {
		let controller = HintController(delay: .milliseconds(400))
		let item = try MenuBarCase(url("breakdown-hover-write"), ["hint": ""])
		let opened = try await item.rendered(height: 520, hintController: controller)
		defer { opened.close() }
		opened.makeKeyboardWindow()
		try await opened.settle()
		XCTAssertTrue(opened.window.isKeyWindow)
		let hint = HintController.Hint(id: "fixture", lines: ["Fixture"], titled: false, anchor: .zero)
		let corner = CGPoint(x: 5, y: 515)
		for (down, up) in [(NSEvent.EventType.leftMouseDown, NSEvent.EventType.leftMouseUp), (.rightMouseDown, .rightMouseUp), (.otherMouseDown, .otherMouseUp)] {
			let downEvent = try XCTUnwrap(opened.mouse(down, at: corner))
			let upEvent = try XCTUnwrap(opened.mouse(up, at: corner))
			controller.show(hint)
			try await opened.post(downEvent)
			XCTAssertNil(controller.shown, "\(down) dismisses a shown hint")
			try await opened.post(upEvent)
			controller.begin(hint)
			try await opened.post(downEvent)
			try await opened.post(upEvent)
			try await Task.sleep(for: .milliseconds(450))
			XCTAssertNil(controller.shown, "\(down) also cancels the delayed hint")
		}
		let escape = try XCTUnwrap(opened.key("\u{1b}", code: 53))
		controller.show(hint)
		try await opened.post(try XCTUnwrap(opened.key("a", code: 0)))
		XCTAssertEqual(controller.shown, hint, "an unrelated key keeps the hint")
		try await opened.post(escape)
		XCTAssertNil(controller.shown)
		controller.begin(hint)
		try await opened.post(escape)
		try await Task.sleep(for: .milliseconds(450))
		XCTAssertNil(controller.shown, "Escape cancels a delayed hint")
	}

	func testEscapeDismissesTheHintBeforeClosingTheSessionDetail() async throws {
		let controller = HintController()
		let opened = try await sessionCase().rendered(height: 700, hintController: controller)
		defer { opened.close() }
		opened.makeKeyboardWindow()
		try await opened.settle()
		XCTAssertTrue(opened.window.isKeyWindow)
		let row = try XCTUnwrap(opened.model.sessionsPanel.scope.rows.dropFirst().first)
		opened.scrollTo(try XCTUnwrap(opened.recentRow(1)), inset: 10)
		try await opened.settle()
		XCTAssertTrue(opened.press(try XCTUnwrap(opened.recentRow(1))))
		try await opened.settle()
		controller.show(.init(id: "fixture", lines: ["Fixture"], titled: false, anchor: .zero))
		let escape = try XCTUnwrap(opened.key("\u{1b}", code: 53))
		try await opened.post(escape)
		XCTAssertNil(controller.shown)
		XCTAssertTrue(showsDetail(opened, id: row.session.sessionID), "the first Escape dismisses only the hint")
		try await opened.post(escape)
		XCTAssertFalse(showsDetail(opened, id: row.session.sessionID), "the second Escape closes the detail")
	}

	// MARK: Renderings

	/// Writes every exported condition of the prototype as the panel draws it.
	/// The heights file holds each one's panel height and scroll offset.
	func testPrototypeCaseRenderings() async throws {
		let environment = ProcessInfo.processInfo.environment
		guard let cases = environment["AGENTDECK_MENUBAR_CASES"], let output = environment["AGENTDECK_MENUBAR_OUTPUT"],
			let heights = environment["AGENTDECK_MENUBAR_HEIGHTS"] else {
			throw XCTSkip("set AGENTDECK_MENUBAR_CASES, AGENTDECK_MENUBAR_HEIGHTS and AGENTDECK_MENUBAR_OUTPUT")
		}
		let sizes = try JSONDecoder().decode([String: [CGFloat]].self, from: Data(contentsOf: URL(fileURLWithPath: heights)))
		let files = try FileManager.default.contentsOfDirectory(at: URL(fileURLWithPath: cases), includingPropertiesForKeys: nil)
			.filter { $0.pathExtension == "json" }.sorted { $0.path < $1.path }
		for file in files {
			do {
				let item = try MenuBarCase(file)
				let size = try XCTUnwrap(sizes[item.id], item.id)
				let image = try await item.image(height: size[0], scroll: size[1] >= 0 ? size[1] : nil)
				try XCTUnwrap(MenuBarCase.png(image), item.id).write(to: URL(fileURLWithPath: output).appendingPathComponent("\(item.id).png"))
			} catch {
				XCTFail("\(file.lastPathComponent): \(error)")
			}
		}
	}

	// MARK: Helpers

	private func url(_ name: String) -> URL {
		URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("MenuBarCases/\(name).json")
	}

	private func render(_ name: String, _ q: [String: String], hint: String?) async throws -> MenuBarCase.Rendered {
		try await MenuBarCase(url(name), q.merging(["hint": hint ?? "", "flyout": ""]) { $1 }).rendered(height: 1_500)
	}

	private static func edit(_ object: inout [String: Any], _ path: [String], _ body: (inout [String: Any]) -> Void) {
		guard let key = path.first else { return body(&object) }
		var child = object[key] as? [String: Any] ?? [:]
		edit(&child, Array(path.dropFirst()), body)
		object[key] = child
	}

	private func bitmap(_ view: NSView) throws -> NSBitmapImageRep {
		view.layoutSubtreeIfNeeded()
		view.displayIfNeeded()
		let size = view.bounds.size
		let bitmap = try XCTUnwrap(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size.width * 2), pixelsHigh: Int(size.height * 2),
			bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
		bitmap.size = size
		view.cacheDisplay(in: view.bounds, to: bitmap)
		return bitmap
	}

	/// The lengths of the coloured runs of each pixel line.
	private func colorRuns(_ image: NSBitmapImageRep, saturation: CGFloat) -> [[Int]] {
		(0 ..< image.pixelsHigh).map { y in
			var runs = [(color: NSColor, count: Int)]()
			var open = false
			for x in 0 ..< image.pixelsWide {
				guard let color = image.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB), color.saturationComponent > saturation,
					color.brightnessComponent > 0.4 else {
					open = false
					continue
				}
				if open, let last = runs.last, abs(last.color.hueComponent - color.hueComponent) < 0.03 {
					runs[runs.count - 1].count += 1
				} else {
					runs.append((color, 1))
				}
				open = true
			}
			return runs.filter { $0.count > 3 }.map(\.count)
		}
	}

	/// Pixel columns of a dark row that hold text or an icon.
	private func inkColumns(_ image: NSBitmapImageRep, in frame: CGRect) -> [Int] {
		(Int(frame.minX * 2) ..< Int(frame.maxX * 2)).filter { x in
			stride(from: Int(frame.minY * 2) + 8, to: Int(frame.maxY * 2) - 8, by: 1).contains { y in
				(image.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB)?.brightnessComponent ?? 0) > 0.4
			}
		}
	}

	private struct Seen {
		let string: String
		let frame: CGRect
	}

	/// `region`, in the view's top-left points, limits recognition to those pixels.
	private func text(_ view: NSView, _ language: String, in region: CGRect? = nil) throws -> [Seen] {
		let size = view.bounds.size
		let bitmap = try XCTUnwrap(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size.width * 3), pixelsHigh: Int(size.height * 3),
			bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
		bitmap.size = size
		view.cacheDisplay(in: view.bounds, to: bitmap)
		var image = try XCTUnwrap(bitmap.cgImage)
		if let region {
			let pixels = CGRect(x: region.minX * 3, y: region.minY * 3, width: region.width * 3, height: region.height * 3).integral
			image = try XCTUnwrap(image.cropping(to: pixels))
		}
		let request = VNRecognizeTextRequest()
		request.recognitionLevel = .accurate
		request.usesLanguageCorrection = false
		request.recognitionLanguages = language == "zh" ? ["zh-Hans", "en-US"] : ["en-US"]
		try VNImageRequestHandler(cgImage: image, options: [:]).perform([request])
		return (request.results ?? []).compactMap { result in
			result.topCandidates(1).first.map { Seen(string: $0.string, frame: result.boundingBox) }
		}
	}

	/// Whether a value the whole-page read missed is drawn where assistive
	/// technology places it. A change elsewhere on the page can make Vision skip
	/// lines whose pixels are unchanged; a value that is clipped, covered or
	/// moved off its element is still not read from that element's own pixels.
	private func readsInPlace(_ value: String, _ rendered: MenuBarCase.Rendered, _ language: String) throws -> Bool {
		let bounds = rendered.view.bounds
		for element in rendered.elements where element.text.contains(value) {
			let region = element.frame.insetBy(dx: -4, dy: -4).intersection(bounds)
			guard !region.isNull, region.width > 8, region.height > 8 else { continue }
			if try compact(text(rendered.view, language, in: region).map(\.string).joined()).contains(value) { return true }
		}
		return false
	}

	/// Vision pads its boxes by a few points that differ between machines: the
	/// 14 pt gutter has been read at 8.7 pt, and two lines 3 pt apart as 34 %
	/// overlapped. The limits leave that much room and no more.
	///
	/// A whole-page read can also give one line a box several lines tall: on
	/// macos-26 a session's 11 pt `1 hour ago` came back 38 pt high, over the
	/// duration drawn 7 pt above it. A pair over the limit is read again from
	/// the pixels of its two boxes alone, and passes only when both texts are
	/// found there in separate boxes within the same limit. Text that is really drawn
	/// over other text still overlaps, or is not read, in that second pass.
	private func checkGeometry(_ seen: [Seen], in view: NSView, _ language: String, _ label: String) throws {
		let texts = seen.filter(isText)
		XCTAssertGreaterThan(texts.count, 10, label)
		let inset = 8 / view.bounds.width
		for (index, item) in texts.enumerated() {
			XCTAssertGreaterThanOrEqual(item.frame.minX, inset, "\(label): \(item)")
			XCTAssertLessThanOrEqual(item.frame.maxX, 1 - inset, "\(label): \(item)")
			for other in texts.dropFirst(index + 1) where crowds(item, other) {
				let again = try readsApart(item, other, view, language)
				XCTAssertTrue(again.apart, "\(label): \(item) | \(other); read again from their pixels: \(again.seen)")
			}
		}
	}

	private func isText(_ seen: Seen) -> Bool { seen.string.filter { $0.isLetter || $0.isNumber }.count > 1 }

	/// Whether two boxes overlap by more than 40 % of the smaller one. OCR
	/// sometimes reads the end of a line a second time.
	private func crowds(_ item: Seen, _ other: Seen) -> Bool {
		guard !item.string.hasSuffix(other.string), !other.string.hasSuffix(item.string) else { return false }
		let overlap = item.frame.intersection(other.frame)
		let area = overlap.isNull ? 0 : overlap.width * overlap.height
		return area > 0.4 * min(item.frame.width * item.frame.height, other.frame.width * other.frame.height)
	}

	/// Reads the region the two boxes cover, plus 4 pt, on its own.
	private func readsApart(_ item: Seen, _ other: Seen, _ view: NSView, _ language: String) throws -> (apart: Bool, seen: [Seen]) {
		let size = view.bounds.size
		// Vision's boxes are normalized with their origin at the bottom left.
		let union = item.frame.union(other.frame)
		let region = CGRect(x: union.minX * size.width, y: (1 - union.maxY) * size.height,
			width: union.width * size.width, height: union.height * size.height).insetBy(dx: -4, dy: -4).intersection(view.bounds)
		guard !region.isNull, region.width > 8, region.height > 8 else { return (false, []) }
		let again = try text(view, language, in: region).filter(isText)
		let first = compact(item.string)
		let second = compact(other.string)
		let recognized = again.map { compact($0.string) }
		// Vision can also repeat a line at the same left edge with its last glyph omitted.
		let truncatedDuplicate = min(first.count, second.count) >= 6
			&& (first.dropLast() == second || second.dropLast() == first)
			&& abs(item.frame.minX - other.frame.minX) * size.width < 1
		let found = recognized.indices.contains { index in
			recognized[index].contains(first) && recognized.indices.contains {
				($0 != index || truncatedDuplicate) && recognized[$0].contains(second)
			}
		}
		let clear = again.indices.allSatisfy { index in again.dropFirst(index + 1).allSatisfy { !crowds(again[index], $0) } }
		return (found && clear, again)
	}

	/// Digits with their unit: what Vision reads reliably in every language.
	private func numbers(_ value: String) -> [String] {
		value.matches(of: /[0-9][0-9.,]*[0-9]?/).map { String($0.output) }.filter { $0.count > 2 }
	}

	private func compact(_ value: String) -> String { value.filter { !$0.isWhitespace } }
}
