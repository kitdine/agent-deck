import AppKit
import SwiftUI
import Vision
import XCTest
@testable import AgentDeck
@testable import AgentDeckShared

@MainActor
final class MenuBarPanelTests: XCTestCase {
	private let environment = ["AGENTDECK_TEST_LOCALE", "AGENTDECK_TEST_APPEARANCE"]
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
		let width = CGFloat(420)
		let panel = CGSize(width: width, height: 500)
		let below = HintPlacement.origin(anchor: CGRect(x: width / 2 - 10, y: 100, width: 20, height: 20), size: size, panel: panel)
		XCTAssertEqual(below, CGPoint(x: width / 2 - 100, y: 126))
		let above = HintPlacement.origin(anchor: CGRect(x: 0, y: 460, width: 20, height: 20), size: size, panel: panel)
		XCTAssertEqual(above, CGPoint(x: 12, y: 414))
		let right = HintPlacement.origin(anchor: CGRect(x: width - 20, y: 0, width: 20, height: 20), size: size, panel: panel)
		XCTAssertEqual(right.x, width - 214)
		XCTAssertEqual(HintPlacement.origin(anchor: CGRect(x: 0, y: 40, width: 1, height: 455), size: CGSize(width: 200, height: 100), panel: panel).y, 8)
		XCTAssertEqual(HintPlacement.maximumWidth(panel: width), 250)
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
			for language in ["zh", "en"] {
				do {
					let label = "\(name) \(hint) \(language) 420"
					let q = ["lang": language, "theme": "dark"]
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
	func testTabNamesKeepTheirDistanceInEveryLanguageAt420Points() async throws {
		for language in ["zh", "en"] {
			for tab in ["quota", "usage", "breakdown", "attribution", "sessions"] {
				let label = "\(language) 420 \(tab)"
				let rendered = try await render("usage-all-today", ["lang": language, "theme": "dark", "tab": tab], hint: nil)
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

	func testEveryPageShowsItsTextUnclippedInEveryLanguageAppearanceAt420Points() async throws {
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
							let label = "\(name) \(language) \(theme) 420"
					let rendered = try await render(name, ["lang": language, "theme": theme], hint: nil)
					defer { rendered.close() }
					let model = rendered.model
					let spoken = rendered.elements.map(\.text).joined(separator: "\n")
					let shared = [model.hero.amount.text, model.hero.tokens] + model.clientTabs.map(\.label) + model.periodOptions.map(\.label)
					for text in shared + expected(model) where text != "—" {
						XCTAssertTrue(spoken.contains(text), "\(label): \(text) not in \(spoken)")
					}
					let document = try XCTUnwrap(rendered.scroll?.documentView, label)
					XCTAssertEqual(document.frame.width, 420, accuracy: 0.5, label)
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

	func testAProviderKeepsThreeVisiblePartsAt420Points() {
		let track = CGFloat(376)
		let widths = RowBarView.segmentWidths(share: 0.001, shares: [0.98, 0.01, 0.01], track: track)
		XCTAssertEqual(widths, [2, 2, 2])
		let longer = RowBarView.segmentWidths(share: 0.04, shares: [0.98, 0.01, 0.01], track: track)
		XCTAssertEqual(longer.reduce(0, +), track * 0.04, accuracy: 0.001)
		XCTAssertEqual(Array(longer.suffix(2)), [2, 2])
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
		let panel = try await openSessionInputWindow()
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

	func testSessionKeyboardFocusDrawsOutlinesAfterMouseInput() async throws {
		let panel = try await openSessionInputWindow()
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
		let panel = try await openSessionInputWindow()
		defer { panel.close() }
		for key in keys {
			try await mouseFocusAuxiliaryScope(in: panel)
			try await panel.post(try XCTUnwrap(panel.key(key.character, code: key.code)))
			let context = "\(key.name) at width 420"
			guard let focused = panel.elements.first(where: { panel.isFocused($0) }) else {
				XCTFail("\(context) must leave a focused control")
				continue
			}
			XCTAssertTrue(try hasBlueOutline(in: panel.view, around: focused.frame),
				"\(context) must draw the outline around \(focused.text)")
		}
	}

	func testForeignWindowReturnDoesNotShowTheSessionFocusOutline() async throws {
		let panel = try await openSessionInputWindow()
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
		XCTAssertTrue(sawReturnInOtherWindow, "Return must reach the other window at width 420")

		panel.window.makeKeyAndOrderFront(nil)
		try await waitForKeyWindow(panel.window)
		try await panel.settle()
		try assertSessionFocus(in: panel, outline: false) { $0.text == t(DesktopCopy.sessionScopeAuxiliary) }
	}

	func testClosingPopoverResetsTheSessionFocusOutline() async throws {
		let panel = try await openSessionInputWindow()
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

	private func mouseFocusAuxiliaryScope(in panel: MenuBarCase.Rendered) async throws {
		try await waitForKeyWindow(panel.window)
		panel.scrollTo(0)
		try await panel.settle()
		let auxiliary = t(DesktopCopy.sessionScopeAuxiliary)
		try await click(try XCTUnwrap(panel.elements.first { $0.text == auxiliary }), in: panel)
		try assertSessionFocus(in: panel, outline: false) { $0.text == auxiliary }
	}

	private func openSessionInputWindow() async throws -> MenuBarCase.Rendered {
		let panel = try await sessionCase().rendered(height: 700)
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
		let item = try sessionCase() { rows in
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
		XCTAssertTrue(showsOpenedRow(), "the real row opens its own detail at width 420")
		XCTAssertNotEqual(opened.scrollOffset, originalOffset, "the new detail changes how much of the card fits")
		let viewport = try XCTUnwrap(opened.viewport)
		let copy = try XCTUnwrap(opened.elements.first { $0.text.contains(t(DesktopCopy.sessionOriginCopyCommand)) })
		XCTAssertLessThanOrEqual(copy.frame.maxY, viewport.maxY, "the detail fits at width 420")
		XCTAssertTrue(opened.elements.contains { $0.text.contains(t(DesktopCopy.sessionsProjectRows)) })
		let escape = try XCTUnwrap(opened.key("\u{1b}", code: 53))

		if keyboard {
			for (character, code) in [("\r", UInt16(36)), (" ", UInt16(49))] {
				let back = try XCTUnwrap(opened.elements.first { $0.text == backLabel })
				XCTAssertTrue(opened.isFocused(back), "opening the detail puts keyboard focus on Back")
				let key = try XCTUnwrap(opened.key(character, code: code))
				opened.window.sendEvent(key)
				try await opened.settle()
				XCTAssertFalse(showsAnyDetail(), "the focused Back control accepts key \(code) at width 420")
				XCTAssertEqual(opened.scrollOffset, originalOffset, accuracy: 1)
				opened.window.sendEvent(key)
				try await opened.settle()
				XCTAssertTrue(showsOpenedRow(), "the returned row accepts key \(code) at width 420")
			}
		}
		XCTAssertTrue(opened.view.performKeyEquivalent(with: escape))
		try await opened.settle()
		XCTAssertFalse(showsAnyDetail())
		XCTAssertEqual(opened.scrollOffset, originalOffset, accuracy: 1)
		XCTAssertFalse(opened.view.performKeyEquivalent(with: escape), "the next Escape is handled by the popover")
	}

	private func sessionCase(stamp: String? = nil,
		editRows: (inout [[String: Any]]) -> Void = { _ in }) throws -> MenuBarCase {
		try MenuBarCase(url("sessions-all-tags"), ["lang": "zh"]) { wire in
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

// MARK: Quota readings

/// Counts the quota authority behind each refresh and answers with one section.
private actor PanelQuotaSource: DesktopQuotaRefreshing {
	private let section: DesktopSubscriptionSnapshotV1
	private(set) var modes: [String] = []

	init(_ section: DesktopSubscriptionSnapshotV1) { self.section = section }

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		modes.append(manual ? "legacy" : "periodic")
		return []
	}

	func refreshExplicitQuota() async -> [DesktopQuotaAlertV1] {
		modes.append("explicit")
		return []
	}

	func acknowledgeQuotaAlerts(ids: [String]) async {}
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? { section }
}

/// quota-stability ux/menubar.md. Every section is one the Go producer wrote
/// to desktop/fixtures/v1. A state without a fixture changes values of the
/// fields such a section carries and never adds or removes one.
extension MenuBarPanelTests {
	private typealias Object = [String: Any]

	/// A clock the test moves.
	private final class MovableClock {
		var now: Date
		init(_ now: Date) { self.now = now }
	}

	private static let readings = "quota-presentation.json"
	private static let accounts = "quota-key-reset.json"

	private func instant(_ time: String) throws -> Date { try XCTUnwrap(DesktopFormat.timestamp("2026-10-12T\(time)Z")) }

	private func section(_ state: String, in file: String, _ edit: (inout Object) throws -> Void = { _ in }) throws -> DesktopSubscriptionSnapshotV1 {
		let fixtures = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().appendingPathComponent("desktop/fixtures/v1")
		let states = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: fixtures.appendingPathComponent(file))) as? [String: Object])
		var section = try XCTUnwrap(states[state], state)
		var presentation = try XCTUnwrap(section["presentation"] as? Object)
		let before = Set(presentation.keys)
		try edit(&presentation)
		XCTAssertEqual(Set(presentation.keys), before, "\(state): the producer's own fields")
		section["presentation"] = presentation
		return try JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: JSONSerialization.data(withJSONObject: section))
	}

	/// Changes one client's record. Credits are the only fields the producer
	/// leaves out when it has nothing to report.
	private func change(_ name: String, in presentation: inout Object, _ edit: (inout Object) throws -> Void) throws {
		var clients = try XCTUnwrap(presentation["clients"] as? [Object])
		let index = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == name })
		let before = Set(clients[index].keys)
		try edit(&clients[index])
		XCTAssertEqual(Set(clients[index].keys).subtracting(["credits_reported", "credits_source"]), before, "\(name): the producer's own fields")
		presentation["clients"] = clients
	}

	private func changeWindow(_ index: Int, of record: inout Object, _ values: Object = [:], display: Object = [:]) throws {
		var windows = try XCTUnwrap(record["windows"] as? [Object])
		var facts = try XCTUnwrap(windows[index]["display"] as? Object)
		XCTAssertTrue(Set(values.keys).isSubset(of: windows[index].keys) && Set(display.keys).isSubset(of: facts.keys))
		facts.merge(display) { $1 }
		windows[index].merge(values) { $1 }
		windows[index]["display"] = facts
		record["windows"] = windows
	}

	private func changeDelivery(of record: inout Object, _ values: Object) throws {
		var delivery = try XCTUnwrap(record["delivery"] as? Object)
		XCTAssertTrue(Set(values.keys).isSubset(of: delivery.keys))
		delivery.merge(values) { $1 }
		record["delivery"] = delivery
	}

	private func client(_ name: String, _ section: DesktopSubscriptionSnapshotV1) throws -> DesktopSubscriptionClientV1 {
		try XCTUnwrap(section.clients.first { $0.client == name }, name)
	}

	private func inBothLanguages(_ body: (_ isEnglish: Bool) throws -> Void) rethrows {
		for (language, isEnglish) in [("en", true), ("zh-Hans", false)] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			try body(isEnglish)
		}
	}

	private func captions(_ client: DesktopSubscriptionClientV1, _ now: Date) -> [String] {
		client.windows.map { QuotaPanelView(clients: []).windowCaption(client, $0, now: now)?.text ?? "" }
	}

	private func labels(of element: Any) -> [String] { elements(of: element).map(\.text) }

	/// What each element says and where it is drawn, in screen coordinates.
	private func elements(of element: Any, depth: Int = 0) -> [(text: String, frame: CGRect)] {
		guard depth < 40, let object = element as? NSObject else { return [] }
		func value(_ selector: Selector) -> Any? { object.responds(to: selector) ? object.perform(selector)?.takeUnretainedValue() : nil }
		func string(_ selector: Selector) -> String {
			let raw = value(selector)
			return raw as? String ?? (raw as? NSAttributedString)?.string ?? ""
		}
		// SwiftUI puts plain text in an element's value or its description.
		var own = [String]()
		for selector in [#selector(NSAccessibilityProtocol.accessibilityLabel), #selector(NSAccessibilityProtocol.accessibilityValue),
			#selector(NSAccessibilityProtocol.accessibilityValueDescription)] {
			let text = string(selector)
			if !text.isEmpty, !own.contains(text) { own.append(text) }
		}
		let frame: CGRect = own.isEmpty ? .zero : (object.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue ?? .zero
		let children = value(#selector(NSAccessibilityProtocol.accessibilityChildren)) as? [Any] ?? []
		return own.map { (text: $0, frame: frame) } + children.flatMap { elements(of: $0, depth: depth + 1) }
	}

	private func frame(_ text: String, in window: HostedWindow) throws -> CGRect {
		let found = elements(of: window.hosting)
		return try XCTUnwrap(found.first { $0.text == text }?.frame, "\(text): \(found.map(\.text))")
	}

	private func hosted(_ view: some View, height: CGFloat = 760) async throws -> HostedWindow {
		let window = HostedWindow(rootView: AnyView(view.environment(\.colorScheme, .light)), size: NSSize(width: 420, height: height), title: "quota readings")
		try await window.settle()
		return window
	}

	/// The cards alone, as the panel shows them at 420 pt.
	private func cards(_ clients: [DesktopSubscriptionClientV1], now: Date) async throws -> HostedWindow {
		try await hosted(QuotaPanelView(clients: clients, clock: { now }).padding(.horizontal, 12)
			.frame(width: 420, height: 760, alignment: .top).background(Color.white))
	}

	private func model(_ host: StubDesktopHost, _ clock: MovableClock, quota: (any DesktopQuotaRefreshing)? = nil) async -> MenuBarViewModel {
		let model = await makeModel(host: host, quotaRefresher: quota, now: { clock.now })
		model.selectPanel(.quota)
		return model
	}

	private func envelope(_ section: DesktopSubscriptionSnapshotV1) -> DesktopWireEnvelopeV1 {
		WireFixture.envelope(generatedAt: "2026-10-12T11:50:00Z").replacingSubscription(section)
	}

	private func deliver(_ section: DesktopSubscriptionSnapshotV1, _ host: StubDesktopHost, _ model: MenuBarViewModel) async {
		host.behavior = .envelope(envelope(section))
		await model.coordinator.refresh()
	}

	// MARK: Reading times

	func testReadingAgesUseOneShortWholeUnit() throws {
		let now = try instant("12:00:00")
		let seconds: [TimeInterval] = [-30, 0, 59, 60, 3_599, 3_600, 86_399, 86_400, 75 * 86_400]
		inBothLanguages { isEnglish in
			XCTAssertEqual(seconds.map { DesktopFormat.readingAge(now.addingTimeInterval(-$0).formatted(.iso8601), now: now) }, isEnglish
				? ["Just now", "Just now", "Just now", "1 min ago", "59 min ago", "1 h ago", "23 h ago", "1 d ago", "75 d ago"]
				: ["刚刚", "刚刚", "刚刚", "1 分钟前", "59 分钟前", "1 小时前", "23 小时前", "1 天前", "75 天前"])
		}
	}

	func testAllThreeClientsShowTheShortAgeOfEveryReading() async throws {
		let shown = try section("carry successor", in: Self.accounts)
		let now = try instant("12:00:00")
		let panel = QuotaPanelView(clients: [])
		try inBothLanguages { isEnglish in
			let age = isEnglish ? "4 min ago" : "4 分钟前"
			for name in ["codex", "claude", "antigravity"] {
				let client = try self.client(name, shown)
				XCTAssertEqual(panel.headerCaption(client, now: now).text, age, name)
				XCTAssertEqual(captions(client, now).last, age, name)
			}
		}
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let window = try await cards(shown.clients, now: now)
		defer { window.close() }
		let spoken = labels(of: window.hosting)
		XCTAssertEqual(spoken.filter { $0.hasSuffix("4 min ago") }.count, 6, "three titles and three rows: \(spoken)")
		XCTAssertEqual(spoken.filter { $0.hasSuffix("8 min ago") }.count, 1, "\(spoken)")
	}

	// MARK: One row at a time

	func testAHealthyPartialUpdateOnlySetsTheReadingTimesApart() throws {
		let claude = try client("claude", section("carry successor", in: Self.accounts))
		XCTAssertEqual(claude.delivery?.partial, false)
		XCTAssertNotEqual(claude.windows[0].observedAt, claude.windows[1].observedAt)
		let now = try instant("12:00:00")
		XCTAssertEqual(claude.windows.map { claude.readingState(of: $0, now: now) }, [nil, nil])
		XCTAssertFalse(QuotaPanelView(clients: []).cardRows(claude, now: now).contains(.failure))
		inBothLanguages { isEnglish in
			XCTAssertEqual(captions(claude, now), isEnglish ? ["8 min ago", "4 min ago"] : ["8 分钟前", "4 分钟前"])
		}
	}

	func testAPartialRecoveryMarksOnlyTheRowThatDidNotRecover() async throws {
		let claude = try client("claude", section("carry successor", in: Self.accounts) { presentation in
			try change("claude", in: &presentation) { record in
				record["failure"] = "probe_failed"
				try changeDelivery(of: &record, ["partial": true, "failure_at": "2026-10-12T11:54:00Z"])
				try changeWindow(0, of: &record, display: ["last_reading": true])
			}
		})
		let now = try instant("12:00:00")
		XCTAssertEqual(claude.windows.map { claude.readingState(of: $0, now: now) }, [.last, nil])
		XCTAssertEqual(QuotaPanelView(clients: []).cardRows(claude, now: now), [.failure, .unconfirmed, .window(0), .window(1)])
		// The recovered row has a plan of its own again; the other stays as marked.
		XCTAssertEqual(claude.windows.map { claude.readingState(of: $0, now: now.addingTimeInterval(3_600)) }, [.last, .expired])
		inBothLanguages { isEnglish in
			XCTAssertEqual(captions(claude, now), isEnglish ? ["Last reading · 8 min ago", "4 min ago"] : ["上次读数 · 8 分钟前", "4 分钟前"])
		}
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let window = try await cards([claude], now: now)
		defer { window.close() }
		let spoken = labels(of: window.hosting)
		XCTAssertEqual(spoken.filter { $0.contains("更新失败") }.count, 1, "\(spoken)")
		XCTAssertEqual(spoken.filter { $0.contains("上次读数") }.count, 1, "\(spoken)")
		XCTAssertTrue(spoken.contains("46%") && spoken.contains("27%"), "\(spoken)")
	}

	/// The row that did not recover passes its reset and is no longer a last
	/// reading; the producer still calls the recovery partial, and the other row
	/// expires on its own plan.
	func testARecoveredRowStillExpiresOnceTheOtherPassedItsReset() throws {
		let claude = try client("claude", section("carry successor", in: Self.accounts) { presentation in
			try change("claude", in: &presentation) { record in
				record["failure"] = "probe_failed"
				record["tightest_window_key"] = "seven_day"
				try changeDelivery(of: &record, ["partial": true, "failure_at": "2026-10-12T11:54:01Z"])
				try changeWindow(0, of: &record, ["resets_at": "2026-10-12T11:59:00Z", "resets_at_reason": NSNull()], display: ["previous_period": true])
			}
		})
		XCTAssertFalse(claude.windows.contains { $0.displayFacts.lastReading })
		for (time, recovered) in [("12:00:00", nil), ("12:05:59", nil), ("12:06:00", .expired)] as [(String, QuotaReadingState?)] {
			let now = try instant(time)
			XCTAssertEqual(claude.windows.map { claude.readingState(of: $0, now: now) }, [.pending, recovered], time)
		}
		XCTAssertEqual(claude.nextReadingStateChange(after: try instant("12:00:00")), try instant("12:06:00"))
	}

	func testAWholeFailureIsSaidOnceAndKeepsEveryFigure() async throws {
		for reason in ["probe_failed", "parse_failed"] {
			let claude = try client("claude", section("carry successor", in: Self.accounts) { presentation in
				try change("claude", in: &presentation) { record in
					record["failure"] = reason
					if reason == "parse_failed" { record["failure_detail"] = "missing_line" }
					try changeDelivery(of: &record, ["failure_at": "2026-10-12T11:58:00Z"])
				}
			})
			// A round has passed for both rows; the card's own line already covers it.
			let now = try instant("12:30:00")
			XCTAssertEqual(claude.windows.map { claude.readingState(of: $0, now: now) }, [nil, nil])
			XCTAssertNil(claude.nextReadingStateChange(after: now))
			setenv("AGENTDECK_TEST_LOCALE", "en", 1)
			let window = try await cards([claude], now: now)
			defer { window.close() }
			let spoken = labels(of: window.hosting)
			XCTAssertEqual(spoken.filter { $0.contains("Update failed") }.count, 1, "\(spoken)")
			XCTAssertFalse(spoken.contains { $0.contains("expired") || $0.contains("Last reading") }, "\(spoken)")
			XCTAssertTrue(spoken.contains("46%") && spoken.contains("27%"), "\(spoken)")
			XCTAssertEqual(captions(claude, now), ["38 min ago", "34 min ago"])
			let name = try frame("Claude", in: window), row = try frame("5h window", in: window)
			let between = elements(of: window.hosting).filter { $0.frame.height > 0 && $0.frame.midY < name.minY && $0.frame.midY > row.maxY }
			XCTAssertEqual(between.sorted { $0.frame.midY > $1.frame.midY }.map(\.text), ["Update failed", "Account unconfirmed"],
				"\(reason): no cause under the failure")
		}
	}

	func testAnOverdueReadingKeepsItsFigureWithoutALiveAlert() throws {
		let claude = try client("claude", section("readings", in: Self.readings))
		let now = try instant("12:00:00")
		XCTAssertEqual(claude.windows[0].usedPercent, 32)
		XCTAssertEqual(claude.readingState(of: claude.windows[0], now: now), .expired)
		inBothLanguages { isEnglish in
			XCTAssertEqual(captions(claude, now)[0], isEnglish ? "Reading expired · 1 h ago" : "读数已过期 · 1 小时前")
		}
		// Only a whole missed round counts: the planned moment itself does not.
		let codex = try client("codex", section("readings", in: Self.readings))
		for (time, state) in [("12:05:00", nil), ("12:09:59", nil), ("12:10:00", .expired)] as [(String, QuotaReadingState?)] {
			XCTAssertEqual(codex.readingState(of: codex.windows[0], now: try instant(time)), state, time)
		}
		XCTAssertEqual(codex.nextReadingStateChange(after: now), try instant("12:10:00"))
		XCTAssertNil(codex.readingState(of: codex.windows[1], now: now.addingTimeInterval(30 * 86_400)), "without a plan only the age shows")

		func ink(_ bar: QuotaWindowBar) throws -> NSColor {
			let hosting = NSHostingView(rootView: bar.frame(width: 120).background(Color.white).environment(\.colorScheme, .light))
			hosting.frame = NSRect(x: 0, y: 0, width: 120, height: 4)
			return try XCTUnwrap(bitmap(hosting).colorAt(x: 40, y: 4)?.usingColorSpace(.deviceRGB))
		}
		let live = try ink(QuotaWindowBar(usedPercent: 95)), expired = try ink(QuotaWindowBar(usedPercent: 95, isExpired: true))
		XCTAssertGreaterThan(live.redComponent, live.blueComponent, "a live 95 % warns")
		XCTAssertGreaterThan(expired.blueComponent, expired.redComponent, "an expired one does not")
	}

	func testAPassedResetMovesTheFigureToTheLastPeriod() async throws {
		let shown = try section("readings", in: Self.readings)
		let claude = try client("claude", shown)
		let now = try instant("12:00:00")
		let panel = QuotaPanelView(clients: [])
		XCTAssertEqual(claude.readingState(of: claude.windows[1], now: now), .pending)
		XCTAssertNil(panel.windowResetLabel(claude.windows[1], now: now), "no countdown of the last period")
		// The clock alone moves the other row on at its own reset, past its expiry.
		XCTAssertEqual(claude.readingState(of: claude.windows[0], now: try instant("12:59:59")), .expired)
		XCTAssertEqual(claude.readingState(of: claude.windows[0], now: try instant("13:00:00")), .pending)
		XCTAssertEqual(claude.nextReadingStateChange(after: now), try instant("13:00:00"))
		inBothLanguages { isEnglish in
			XCTAssertEqual(captions(claude, now)[1], isEnglish ? "Pending · 1 h ago" : "本期待更新 · 1 小时前")
		}

		for (language, previous, pending) in [("en", "Last period 64%", "Pending · 1 h ago"), ("zh-Hans", "上期 64%", "本期待更新 · 1 小时前")] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let window = try await cards([claude], now: now)
			defer { window.close() }
			let spoken = labels(of: window.hosting)
			XCTAssertTrue(spoken.contains(previous), "\(spoken)")
			XCTAssertFalse(spoken.contains("64%"), "the last period's figure is never shown as this one's: \(spoken)")
			XCTAssertEqual(spoken.filter { $0.hasPrefix(pending.components(separatedBy: " · ")[0]) && $0.hasSuffix(pending.components(separatedBy: " · ")[1]) }.count, 1, "\(spoken)")
			// Two lines: the figure above at the right, its state and reading time below at the left.
			let name = try frame("Claude", in: window), figure = try frame(previous, in: window)
			let state = try XCTUnwrap(elements(of: window.hosting).first { $0.text.hasPrefix(pending.components(separatedBy: " · ")[0]) }).frame
			XCTAssertGreaterThanOrEqual(figure.minY, state.maxY - 1, "\(figure) \(state)")
			XCTAssertEqual(state.minX, name.minX, accuracy: 1)
			XCTAssertGreaterThan(figure.minX, state.maxX)
		}

		let unknown = try client("antigravity", section("readings", in: Self.readings) { presentation in
			try change("antigravity", in: &presentation) {
				try changeWindow(0, of: &$0, ["resets_at": "2026-10-12T11:59:00Z", "resets_at_reason": NSNull()], display: ["previous_period": true])
			}
		})
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let window = try await cards([unknown], now: now)
		defer { window.close() }
		XCTAssertTrue(labels(of: window.hosting).contains("上期 —"))
	}

	/// An open panel moves on at the reset by itself, without a new snapshot.
	/// The panel's clock stands still until the test moves it past the reset.
	func testAnOpenPanelMovesToTheLastPeriodAtTheReset() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let clock = MovableClock(try instant("12:59:59"))
		let claude = try client("claude", section("readings", in: Self.readings) { presentation in
			try change("claude", in: &presentation) { record in
				try changeWindow(1, of: &record, ["resets_at": "2026-10-13T12:00:00Z"], display: ["previous_period": false])
			}
		})
		let window = try await hosted(QuotaPanelView(clients: [claude], clock: { clock.now }).frame(width: 396))
		defer { window.close() }
		XCTAssertTrue(labels(of: window.hosting).contains("32%"))
		clock.now = try instant("13:00:00")
		let end = ContinuousClock.now + .seconds(30)
		while !labels(of: window.hosting).contains("Last period 32%"), ContinuousClock.now < end { try await Task.sleep(for: .milliseconds(50)) }
		let spoken = labels(of: window.hosting)
		XCTAssertTrue(spoken.contains("Last period 32%") && spoken.contains("64%"), "\(spoken)")
	}

	/// Claude alone, as read at 12:00: due again by 12:10, its first window reset at 13:00.
	private func freshSection() throws -> DesktopSubscriptionSnapshotV1 {
		try section("carry warm", in: Self.accounts) { presentation in
			try change("claude", in: &presentation) { record in
				record["observed_at"] = "2026-10-12T12:00:00Z"
				try changeWindow(0, of: &record, ["used_percent": 32, "observed_at": "2026-10-12T12:00:00Z", "resets_at": "2026-10-12T13:00:00Z", "resets_at_reason": NSNull()],
					display: ["expected_update_at": "2026-10-12T12:05:00Z"])
				try changeWindow(1, of: &record, ["observed_at": "2026-10-12T12:00:00Z", "resets_at": "2026-10-13T12:00:00Z", "resets_at_reason": NSNull()],
					display: ["expected_update_at": NSNull(), "effective_interval_seconds": NSNull()])
			}
			presentation["clients"] = try XCTUnwrap(presentation["clients"] as? [Object]).filter { $0["client"] as? String == "claude" }
			presentation["selected_clients"] = ["claude"]
		}
	}

	private func freshClaude() throws -> DesktopSubscriptionClientV1 { try client("claude", freshSection()) }

	/// What the view says once `text` is in it, or after 10 s without it.
	private func spoken(with text: String, in view: NSView) async throws -> [String] {
		let end = ContinuousClock.now + .seconds(10)
		while !labels(of: view).contains(where: { $0.contains(text) }), ContinuousClock.now < end { try await Task.sleep(for: .milliseconds(50)) }
		return labels(of: view)
	}

	/// The menu-bar item's own popover keeps one hosting view. What passed while
	/// it was closed is shown when it opens again, without a new snapshot. After
	/// each opening the next minute is 60 s away, past the wait below.
	func testAReopenedPopoverShowsWhatPassedWhileItWasClosed() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let clock = MovableClock(try instant("12:01:00"))
		let host = StubDesktopHost(behavior: .envelope(envelope(try freshSection())))
		let model = await self.model(host, clock)
		await model.coordinator.refresh()
		XCTAssertEqual(model.quotaClients.map { $0.windows.map(\.usedPercent) }, [[32, 27]])
		let popover = try ProviderSwitchPopoverTests.Fixture(model: model)
		defer { popover.close() }
		TestAccessibilityTree.acquire()
		defer { TestAccessibilityTree.release() }
		for (time, word, age) in [("12:01:00", "32%", "1 min ago"), ("12:30:00", "Reading expired", "30 min ago"), ("13:00:00", "Last period 32%", "1 h ago")] {
			clock.now = try instant(time)
			try popover.show()
			let spoken = try await self.spoken(with: word, in: popover.hosting)
			XCTAssertTrue(spoken.contains { $0.contains(word) }, "\(time): \(spoken)")
			XCTAssertEqual(spoken.filter { $0.hasSuffix(age) }.count, 3, "\(time): the title and both rows: \(spoken)")
			popover.controller.closePopover()
			XCTAssertFalse(popover.controller.popoverIsShown, time)
			try await Task.sleep(for: .milliseconds(100))
		}
		XCTAssertEqual(host.refreshCount, 1, "no new snapshot arrived")
	}

	/// The opening alone redraws the panel: here nothing else around it changes,
	/// and the next minute is out of reach. Closed, it stops following the clock.
	func testThePanelFollowsTheClockOnlyWhileThePopoverIsOpen() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let claude = try freshClaude(), clock = MovableClock(try instant("12:00:59"))
		let model = await self.model(StubDesktopHost(behavior: .envelope(envelope(try freshSection()))), clock)
		model.beginProviderPickerPresentation()
		var reads = 0
		let window = try await hosted(QuotaPanelView(clients: [claude], isOpen: { model.popoverPresented }, clock: {
			reads += 1
			return clock.now
		}).frame(width: 396))
		defer { window.close() }
		XCTAssertEqual(labels(of: window.hosting).filter { $0.hasSuffix("Just now") }.count, 3)

		// At this instant an open panel reads the clock every second.
		model.endProviderPickerPresentation()
		let quiet = Duration.seconds(3), end = ContinuousClock.now + .seconds(20)
		var last = reads, since = ContinuousClock.now
		while ContinuousClock.now - since < quiet, ContinuousClock.now < end {
			try await Task.sleep(for: .milliseconds(100))
			if reads != last { last = reads; since = ContinuousClock.now }
		}
		XCTAssertGreaterThanOrEqual(ContinuousClock.now - since, quiet, "a closed panel does not follow the clock")

		clock.now = try instant("12:30:00")
		XCTAssertEqual(labels(of: window.hosting).filter { $0.hasSuffix("Just now") }.count, 3, "moving the clock draws nothing by itself")
		model.beginProviderPickerPresentation()
		let spoken = try await self.spoken(with: "Reading expired", in: window.hosting)
		XCTAssertTrue(spoken.contains { $0.contains("Reading expired") }, "\(spoken)")
		XCTAssertEqual(spoken.filter { $0.hasSuffix("30 min ago") }.count, 3, "\(spoken)")
	}

	/// While the panel stays open its ages follow the clock, minute by minute.
	func testAnOpenPanelKeepsItsAgesCurrent() async throws {
		let claude = try freshClaude()
		for (now, next) in [("12:00:00", "12:01:00"), ("12:00:59", "12:01:00"), ("12:01:00", "12:02:00"), ("12:09:30", "12:10:00"), ("12:59:30", "13:00:00")] {
			XCTAssertEqual(claude.nextChange(after: try instant(now)), try instant(next), now)
		}
		// Codex here has no reset and no plan for its second window; its age still moves.
		XCTAssertEqual(try client("codex", section("readings", in: Self.readings)).nextChange(after: try instant("15:20:10")), try instant("15:21:00"))

		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let clock = MovableClock(try instant("12:00:59"))
		let window = try await hosted(QuotaPanelView(clients: [claude], clock: { clock.now }).frame(width: 396))
		defer { window.close() }
		XCTAssertEqual(labels(of: window.hosting).filter { $0.hasSuffix("Just now") }.count, 3)
		clock.now = try instant("12:01:00")
		let spoken = try await self.spoken(with: "1 min ago", in: window.hosting)
		XCTAssertEqual(spoken.filter { $0.hasSuffix("1 min ago") }.count, 3, "\(spoken)")
		XCTAssertFalse(spoken.contains { $0.hasSuffix("Just now") }, "\(spoken)")
	}

	func testARealZeroIsNotAMissingPercentage() async throws {
		let shown = try section("readings", in: Self.readings)
		let codex = try client("codex", shown), antigravity = try client("antigravity", shown)
		let now = try instant("12:00:00")
		let panel = QuotaPanelView(clients: [])
		XCTAssertEqual(panel.quotaPercentText(codex.windows[0].usedPercent), "0%")
		XCTAssertNil(codex.readingState(of: codex.windows[0], now: now))
		XCTAssertEqual(panel.quotaPercentText(antigravity.windows[0].usedPercent), "—")
		XCTAssertEqual(antigravity.readingState(of: antigravity.windows[0], now: now), .unreported)
		inBothLanguages { isEnglish in
			XCTAssertEqual(captions(codex, now)[0], isEnglish ? "Just now" : "刚刚")
			XCTAssertEqual(captions(antigravity, now), [isEnglish ? "No percentage · Just now" : "未报告百分比 · 刚刚"])
			XCTAssertEqual(panel.windowResetLabel(antigravity.windows[0], now: now), isEnglish ? "Reset unknown" : "重置时间未知")
		}
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let window = try await cards(shown.clients, now: now)
		defer { window.close() }
		let spoken = labels(of: window.hosting)
		XCTAssertTrue(spoken.contains("0%") && spoken.contains("—"), "\(spoken)")
		XCTAssertEqual(spoken.filter { $0 == "Reset unknown" }.count, 3, "\(spoken)")
	}

	// MARK: Whose figures

	func testUnconfirmedFiguresStandWithoutNamePlanOrCredits() async throws {
		let now = try instant("11:54:00")
		let named = try client("antigravity", section("carry warm", in: Self.accounts) { presentation in
			try change("antigravity", in: &presentation) {
				$0["credits_reported"] = true
				$0["credits_source"] = "antigravity_credits"
			}
		})
		let panel = QuotaPanelView(clients: [])
		XCTAssertEqual(panel.cardRows(named, now: now), [.window(0), .credits, .signIn])
		XCTAssertEqual(panel.planPill(named, now: now)?.text, "Google AI Ultra")

		// The sign-in's own deadline passes: everything tied to the account goes, the figure stays.
		let late = try instant("12:01:00")
		XCTAssertEqual(panel.cardRows(named, now: late), [.unconfirmed, .window(0)])
		XCTAssertNil(panel.planPill(named, now: late))
		// What the producer sends once the account cannot be compared.
		let unnamed = try client("antigravity", section("carry resumed", in: Self.accounts))
		XCTAssertEqual(panel.cardRows(unnamed, now: now), [.unconfirmed, .window(0)])

		for (client, time, isNamed) in [(named, now, true), (named, late, false), (unnamed, now, false)] {
			for (language, mark) in [("en", "Account unconfirmed"), ("zh-Hans", "账号未确认")] {
				setenv("AGENTDECK_TEST_LOCALE", language, 1)
				let window = try await cards([client], now: time)
				defer { window.close() }
				let spoken = labels(of: window.hosting)
				XCTAssertTrue(spoken.contains("Antigravity") && spoken.contains("38%"), "\(spoken)")
				XCTAssertEqual(spoken.contains(mark), !isNamed, "\(spoken)")
				XCTAssertEqual(spoken.contains { $0.contains("example.test") }, isNamed, "\(spoken)")
				XCTAssertEqual(spoken.contains { $0.contains("Google AI Ultra") }, isNamed, "\(spoken)")
				XCTAssertEqual(spoken.contains { $0.contains(t(DesktopCopy.quotaCreditsReported)) }, isNamed, "\(spoken)")
			}
		}
	}

	func testCodexNamesTheAccountOfOneRoundAndNotOfAOneSidedUpdate() throws {
		func codex(newer: String?) throws -> DesktopSubscriptionClientV1 {
			let login = try client("antigravity", section("carry warm", in: Self.accounts))
			var identity = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(XCTUnwrap(login.identity.value))) as? Object)
			identity["source"] = "codex_account_read"
			identity["observed_at"] = "2026-10-12T12:00:00Z"
			identity["current_until"] = "2026-10-12T12:10:00Z"
			return try client("codex", section("readings", in: Self.readings) { presentation in
				try change("codex", in: &presentation) { record in
					if let newer {
						// The quota side alone moved on: another round than the sign-in's.
						try changeWindow(0, of: &record, ["observed_at": newer])
						record["observed_at"] = newer
					} else {
						record["identity"] = identity
						record["attribution_confirmed"] = true
						for index in 0 ... 1 { try changeWindow(index, of: &record, display: ["attributed": true]) }
					}
				}
			})
		}
		let now = try instant("12:04:00")
		let panel = QuotaPanelView(clients: [])
		let sameRound = try codex(newer: nil), oneSided = try codex(newer: "2026-10-12T12:03:00Z")
		XCTAssertEqual(panel.cardRows(sameRound, now: now), [.window(0), .window(1), .signIn])
		XCTAssertEqual(QuotaIdentityPresentation.make(sameRound, now: now)?.associationConfirmed, true)
		XCTAssertEqual(panel.cardRows(oneSided, now: now), [.unconfirmed, .window(0), .window(1)])
		XCTAssertNil(QuotaIdentityPresentation.make(oneSided, now: now))
		XCTAssertEqual(oneSided.windows.map(\.usedPercent), sameRound.windows.map(\.usedPercent))
		inBothLanguages { isEnglish in
			XCTAssertEqual(captions(sameRound, now), isEnglish ? ["4 min ago", "4 min ago"] : ["4 分钟前", "4 分钟前"])
			XCTAssertEqual(captions(oneSided, now), isEnglish ? ["1 min ago", "4 min ago"] : ["1 分钟前", "4 分钟前"])
		}
	}

	// MARK: Withdrawn and unavailable

	func testAWithdrawalTakesTheFiguresAwayAndSaysWhy() async throws {
		let panel = QuotaPanelView(clients: [])
		let now = try instant("12:00:00")
		let rejected = try section("rejections", in: Self.readings)
		for (reason, english, chinese) in [("identity_key_reset", "Awaiting verification", "等待重新确认"),
			("context_changed", "Account changed", "账号已切换"), ("signed_out", "Signed out", "已退出")] {
			let claude = try client("claude", section("rejections", in: Self.readings) { presentation in
				try change("claude", in: &presentation) { record in
					try changeDelivery(of: &record, ["reason": reason])
					var context = try XCTUnwrap(record["quota_context"] as? Object)
					context["reason"] = reason
					record["quota_context"] = context
				}
			})
			XCTAssertEqual(panel.cardRows(claude, now: now), [.signIn], reason)
			inBothLanguages { XCTAssertEqual(panel.titleWord(claude), $0 ? english : chinese, reason) }
		}
		let paused = try client("antigravity", rejected)
		XCTAssertEqual(panel.cardRows(paused, now: now), [])
		inBothLanguages { XCTAssertEqual(panel.titleWord(paused), $0 ? "No subscription" : "非订阅") }

		// A refusal this App decided itself carries its reason in the delivery alone.
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let host = StubDesktopHost(behavior: .envelope(envelope(try section("codex before fence", in: Self.accounts))))
		let model = await self.model(host, MovableClock(now))
		await model.coordinator.refresh()
		XCTAssertEqual(model.quotaClients.first { $0.client == "codex" }?.windows.first?.usedPercent, 26)
		await deliver(try section("codex first fence", in: Self.accounts), host, model)
		let codex = try XCTUnwrap(model.quotaClients.first { $0.client == "codex" })
		XCTAssertTrue(codex.windows.isEmpty)
		XCTAssertNil(codex.quotaContext.value)
		let window = try await cards(model.quotaClients, now: now)
		defer { window.close() }
		let spoken = labels(of: window.hosting)
		XCTAssertEqual(spoken.filter { $0.contains("账号已切换") }.count, 1, "\(spoken)")
		XCTAssertFalse(spoken.contains("26%"), "\(spoken)")
		XCTAssertTrue(spoken.contains("46%"), "the other clients keep theirs: \(spoken)")
	}

	func testAClientWithoutHistorySaysSoAfterAFailure() throws {
		let panel = QuotaPanelView(clients: [])
		let now = try instant("12:00:00")
		let failed = try client("claude", section("readings", in: Self.readings) { presentation in
			try change("claude", in: &presentation) { record in
				record["windows"] = [Object]()
				record["tightest_window_key"] = NSNull()
				record["failure"] = "probe_failed"
			}
		})
		XCTAssertEqual(panel.cardRows(failed, now: now), [.failure, .signIn])
		inBothLanguages { XCTAssertEqual(panel.titleWord(failed), $0 ? "No reading yet" : "尚无读数") }
	}

	/// The word stands at the right of the title line, where a card with
	/// figures shows their age, and nothing repeats or explains it below.
	func testCardsWithoutFiguresSayWhyInTheTitleLine() async throws {
		struct Case {
			let name: String
			/// Nil for a selected client whose record could not be verified.
			let client: DesktopSubscriptionClientV1?
			let english: String
			let chinese: String
			var failed = false
			var signedIn = false
			var hint = false
		}
		let now = try instant("11:54:00")
		let login = try client("antigravity", section("carry warm", in: Self.accounts))
		var identity = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(XCTUnwrap(login.identity.value))) as? Object)
		identity["source"] = "claude_local_config"
		identity["quota_association"] = "unconfirmed"
		identity["organization_kind"] = "organization"
		identity["organization_name"] = "Kitdine Labs"
		XCTAssertFalse(identity["plan_display"] is NSNull, "the sign-in has a plan that the card must not name")
		func withdrawn(_ edit: (inout Object) throws -> Void) throws -> DesktopSubscriptionClientV1 {
			try client("claude", section("rejections", in: Self.readings) { try change("claude", in: &$0, edit) })
		}
		func failed(_ failure: String, detail: String? = nil, client name: String = "claude") throws -> DesktopSubscriptionClientV1 {
			try client(name, section("readings", in: Self.readings) { presentation in
				try change(name, in: &presentation) { record in
					record["windows"] = [Object]()
					record["tightest_window_key"] = NSNull()
					record["applicable_reason"] = NSNull()
					record["failure"] = failure
					if let detail { record["failure_detail"] = detail }
					if failure == "never_probed" { record["observed_at"] = NSNull() }
				}
			})
		}
		let cases = [
			Case(name: "key reset", client: try withdrawn { _ in }, english: "Awaiting verification", chinese: "等待重新确认"),
			Case(name: "account changed, signed in", client: try withdrawn { record in
				try changeDelivery(of: &record, ["reason": "context_changed"])
				record["quota_context"] = ["invalidated_at": "2026-10-12T11:50:00Z", "reason": "context_changed"]
				record["identity"] = identity
			}, english: "Account changed", chinese: "账号已切换", signedIn: true),
			Case(name: "new sign-in", client: try withdrawn { record in
				try changeDelivery(of: &record, ["kind": "snapshot", "reason": NSNull(), "permanent": false])
				record["quota_context"] = NSNull()
				record["identity"] = identity
			}, english: "No reading yet", chinese: "尚无读数", signedIn: true),
			Case(name: "failed", client: try failed("probe_failed"), english: "No reading yet", chinese: "尚无读数", failed: true),
			Case(name: "unreadable answer", client: try failed("parse_failed", detail: "missing_line"), english: "No reading yet", chinese: "尚无读数", failed: true),
			Case(name: "never probed", client: try failed("never_probed"), english: "No reading yet", chinese: "尚无读数"),
			Case(name: "never probed, manual", client: try failed("never_probed", client: "antigravity"), english: "No reading yet", chinese: "尚无读数", hint: true),
			Case(name: "no record", client: nil, english: "Quota temporarily unavailable", chinese: "额度暂不可用"),
			Case(name: "API key", client: try client("antigravity", section("rejections", in: Self.readings)), english: "No subscription", chinese: "非订阅"),
			Case(name: "other provider", client: try withdrawn { record in
				try changeDelivery(of: &record, ["reason": "not_official"])
				record["quota_context"] = NSNull()
				record["applicable"] = false
				record["applicable_reason"] = "not_official"
			}, english: "No subscription", chinese: "非订阅"),
		]
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let note = t(DesktopCopy.quotaUpdateFailed)
			// Where a card with figures says that its update failed.
			let figures = try await cards([try client("claude", section("readings", in: Self.readings) { presentation in
				try change("claude", in: &presentation) { $0["failure"] = "probe_failed" }
			})], now: now)
			defer { figures.close() }
			let referenceName = try frame("Claude", in: figures), referenceNote = try frame(note, in: figures)
			for item in cases {
				let label = "\(item.name) \(language)"
				let word = language == "en" ? item.english : item.chinese
				let window = try await hosted(QuotaPanelView(clients: [item.client].compactMap { $0 }, withheldClients: item.client == nil ? ["claude"] : [], clock: { now })
					.padding(.horizontal, 12).frame(width: 420, height: 760, alignment: .top).background(Color.white))
				defer { window.close() }
				let spoken = labels(of: window.hosting)
				XCTAssertEqual(spoken.filter { $0 == word }.count, 1, "\(label): \(spoken)")
				XCTAssertFalse(spoken.contains { $0.contains(t(DesktopCopy.quotaTitle)) || $0 == "—" || $0.contains("%") }, "\(label): \(spoken)")
				XCTAssertEqual(spoken.filter { $0.contains(note) }, item.failed ? [note] : [], "\(label): nothing explains the failure: \(spoken)")
				XCTAssertEqual(spoken.contains(t(DesktopCopy.quotaAntigravityManualHint)), item.hint, "\(label): \(spoken)")
				XCTAssertEqual(spoken.contains { $0.contains("example.test") }, item.signedIn, "\(label): \(spoken)")
				XCTAssertEqual(spoken.contains { $0.contains(t(DesktopCopy.quotaIdentityAssociationUnconfirmed)) }, item.signedIn, "\(label): \(spoken)")
				XCTAssertFalse(spoken.contains { $0.contains(t(DesktopCopy.quotaIdentityAssociationConfirmed)) }, "\(label): \(spoken)")
				XCTAssertFalse(spoken.contains { $0.contains("Google AI Ultra") || $0.contains("Kitdine") }, "\(label): the account alone: \(spoken)")

				let name = try frame(item.client?.client == "antigravity" ? "Antigravity" : "Claude", in: window), state = try frame(word, in: window)
				let bounds = window.window.convertToScreen(window.hosting.convert(window.hosting.bounds, to: nil))
				XCTAssertEqual(state.midY, name.midY, accuracy: 2, label)
				XCTAssertEqual(bounds.maxX - state.maxX, name.minX - bounds.minX, accuracy: 2, "\(label): flush with the card's other side")
				if item.failed {
					let failure = try frame(note, in: window)
					XCTAssertEqual(name.minY - failure.maxY, referenceName.minY - referenceNote.maxY, accuracy: 1, label)
					XCTAssertEqual(failure.minX, referenceNote.minX - referenceName.minX + name.minX, accuracy: 1, label)
				}
				let below = elements(of: window.hosting).filter { $0.frame.height > 0 && $0.frame.maxY < name.midY }.map(\.text)
				XCTAssertEqual(below.isEmpty, !item.failed && !item.signedIn && !item.hint, "\(label): nothing else under the title: \(below)")
				if item.failed { XCTAssertEqual(below, [note], "\(label): no cause under the failure") }
			}
		}
	}

	/// Such a card shows and speaks the account's one line and nothing of its
	/// plan, organization or time. A card with figures is unchanged.
	func testTheSignInOfACardWithoutFiguresIsTheAccountAlone() throws {
		let login = try client("antigravity", section("carry warm", in: Self.accounts))
		var identity = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(XCTUnwrap(login.identity.value))) as? Object)
		identity["source"] = "claude_local_config"
		identity["quota_association"] = "unconfirmed"
		identity["organization_kind"] = "organization"
		identity["organization_name"] = "Kitdine Labs"
		let now = try instant("11:54:00")
		for isCurrent in [true, false] {
			if !isCurrent {
				identity["freshness"] = "last_read"
				identity["current_until"] = NSNull()
			}
			let card = try client("claude", section("rejections", in: Self.readings) { presentation in
				try change("claude", in: &presentation) { $0["identity"] = identity }
			})
			try inBothLanguages { _ in
				let plan = t(DesktopCopy.quotaIdentityPlanPrefix, "Google AI Ultra")
				let organization = t(DesktopCopy.quotaIdentityOrganization, "Kitdine Labs")
				let whole = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now))
				XCTAssertEqual([whole.organization, whole.plan], [organization, plan], "what a card with figures shows")
				XCTAssertEqual(whole.meta == nil, isCurrent)
				let shown = try XCTUnwrap(QuotaIdentityPresentation.make(card, now: now, accountOnly: true))
				XCTAssertTrue(shown.details.isEmpty, "\(shown.details)")
				XCTAssertEqual(shown.lead, whole.lead)
				XCTAssertEqual(shown.lead, .email(label: t(isCurrent ? DesktopCopy.quotaIdentityTitle : DesktopCopy.quotaIdentityLastKnown),
					masked: "f***y@example.test", lastKnown: !isCurrent))
				XCTAssertEqual(shown.association, t(DesktopCopy.quotaIdentityAssociationUnconfirmed))
				for text in [plan, organization, whole.meta].compactMap({ $0 }) {
					XCTAssertFalse(shown.accessibilityLabel.contains(text), shown.accessibilityLabel)
				}
			}
		}
	}

	/// Two cards without figures are no such state and keep their own row.
	func testReadingOffAndAnEmptyAnswerKeepTheirRow() async throws {
		let off = try client("claude", section("reading off", in: Self.readings))
		let empty = try client("claude", section("readings", in: Self.readings) { presentation in
			try change("claude", in: &presentation) { record in
				record["windows"] = [Object]()
				record["tightest_window_key"] = NSNull()
			}
		})
		let now = try instant("12:00:00")
		let panel = QuotaPanelView(clients: [])
		for (name, client, texts) in [
			("off", off, [DesktopCopy.quotaTitle, DesktopCopy.quotaNotRead, DesktopCopy.quotaReasonProbeDisabled]),
			("empty answer", empty, [DesktopCopy.quotaNoWindows, DesktopCopy.quotaUnavailable, DesktopCopy.quotaReasonNotReported]),
		] {
			XCTAssertNil(panel.titleWord(client), name)
			XCTAssertEqual(panel.cardRows(client, now: now).first, .empty, name)
			for language in ["en", "zh-Hans"] {
				setenv("AGENTDECK_TEST_LOCALE", language, 1)
				let window = try await cards([client], now: now)
				defer { window.close() }
				let spoken = labels(of: window.hosting)
				XCTAssertTrue(spoken.contains { row in texts.allSatisfy { row.contains(t($0)) } }, "\(name) \(language): \(spoken)")
				XCTAssertFalse(spoken.contains(t(DesktopCopy.quotaNoReading)), "\(name) \(language): \(spoken)")
			}
		}
	}

	func testARouteReturnRestoresTheFigureAndItsOwnTime() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let clock = MovableClock(try instant("11:52:00"))
		let host = StubDesktopHost(behavior: .envelope(envelope(try section("carry warm", in: Self.accounts))))
		let model = await self.model(host, clock)
		func antigravity() throws -> DesktopSubscriptionClientV1 { try XCTUnwrap(model.quotaClients.first { $0.client == "antigravity" }) }
		func spoken() async throws -> [String] {
			let window = try await cards([try antigravity()], now: clock.now)
			defer { window.close() }
			return labels(of: window.hosting)
		}
		await model.coordinator.refresh()
		let before = try antigravity()
		XCTAssertEqual(QuotaPanelView(clients: []).cardRows(before, now: clock.now), [.window(0), .signIn])

		clock.now = try instant("11:53:00")
		await deliver(try section("carry pause", in: Self.accounts), host, model)
		let paused = try await spoken()
		XCTAssertTrue(paused.contains { $0.contains("非订阅") }, "\(paused)")
		XCTAssertFalse(paused.contains("38%") || paused.contains { $0.contains("example.test") }, "\(paused)")

		clock.now = try instant("11:55:00")
		await deliver(try section("carry resumed", in: Self.accounts), host, model)
		let after = try antigravity()
		XCTAssertEqual(after.windows.map(\.usedPercent), before.windows.map(\.usedPercent))
		XCTAssertEqual(after.windows.map(\.observedAt), before.windows.map(\.observedAt))
		let resumed = try await spoken()
		XCTAssertTrue(resumed.contains("38%") && resumed.contains("账号未确认"), "\(resumed)")
		XCTAssertTrue(resumed.contains { $0.hasSuffix("4 分钟前") }, "the reading's own time, not the return's: \(resumed)")
		XCTAssertFalse(resumed.contains { $0.contains("example.test") || $0.contains("非订阅") }, "\(resumed)")
	}

	/// A section that cannot be read keeps an open session's figures without
	/// their account. Started cold, the same answer leaves one note.
	func testAnUnreadableSectionKeepsWarmFiguresAndLeavesOneNoteWhenCold() async throws {
		func unreadable(revision: Int) throws -> DesktopSubscriptionSnapshotV1 {
			var source: Object = [:]
			_ = try section("carry warm", in: Self.accounts) { source = $0 }
			var transaction = try XCTUnwrap(source["transaction"] as? Object)
			transaction["revision"] = revision
			return try section("unreadable settings", in: Self.readings) {
				$0["root"] = source["root"]
				$0["transaction"] = transaction
			}
		}
		let clock = MovableClock(try instant("11:52:00"))
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		let host = StubDesktopHost(behavior: .envelope(envelope(try section("carry warm", in: Self.accounts))))
		let warm = await model(host, clock)
		await warm.coordinator.refresh()
		let before = warm.quotaClients
		XCTAssertEqual(before.map(\.client), ["codex", "claude", "antigravity"])
		await deliver(try unreadable(revision: 30), host, warm)
		XCTAssertFalse(warm.quotaIsUnavailable)
		XCTAssertEqual(warm.quotaClients.map { $0.windows.map(\.usedPercent) }, before.map { $0.windows.map(\.usedPercent) })
		XCTAssertEqual(warm.quotaClients.map { $0.windows.map(\.observedAt) }, before.map { $0.windows.map(\.observedAt) })
		let kept = try await cards(warm.quotaClients, now: clock.now)
		defer { kept.close() }
		let spoken = labels(of: kept.hosting)
		XCTAssertTrue(spoken.contains("38%"), "\(spoken)")
		XCTAssertEqual(spoken.filter { $0 == "账号未确认" }.count, 3, "\(spoken)")
		XCTAssertFalse(spoken.contains { $0.contains("example.test") || $0.contains("Google AI Ultra") }, "\(spoken)")

		// The root can no longer be verified, then is the same one again.
		await deliver(try section("unverified root", in: Self.readings), host, warm)
		XCTAssertTrue(warm.quotaIsUnavailable)
		XCTAssertTrue(warm.quotaClients.isEmpty && warm.withheldQuotaClients.isEmpty)
		await deliver(try section("carry warm", in: Self.accounts) { presentation in
			var transaction = try XCTUnwrap(presentation["transaction"] as? Object)
			transaction["revision"] = 31
			presentation["transaction"] = transaction
		}, host, warm)
		XCTAssertEqual(warm.quotaClients, before)

		for (language, note) in [("en", "Quota temporarily unavailable"), ("zh-Hans", "额度暂不可用")] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			for answer in try [unreadable(revision: 30), section("unverified root", in: Self.readings)] {
				let cold = await model(StubDesktopHost(behavior: .envelope(envelope(answer))), clock)
				await cold.coordinator.refresh()
				XCTAssertTrue(cold.quotaIsUnavailable)
				XCTAssertEqual(cold.presentedPanel, .quota)
				let window = try await hosted(MenuBarSurfaceView(model: cold))
				defer { window.close() }
				let whole = labels(of: window.hosting)
				XCTAssertEqual(whole.filter { $0 == note }.count, 1, "\(whole)")
				for other in [DesktopCopy.quotaNoWindows, DesktopCopy.quotaNoReading, DesktopCopy.quotaUnconfirmed, DesktopCopy.quotaTitle] {
					XCTAssertFalse(whole.contains { $0.contains(t(other)) }, "\(t(other)): \(whole)")
				}
			}
		}
	}

	func testAClientWithoutAVerifiedRecordSaysSoInItsOwnCard() async throws {
		let clock = MovableClock(try instant("11:52:00"))
		let partial = try section("carry warm", in: Self.accounts) { presentation in
			presentation["clients"] = try XCTUnwrap(presentation["clients"] as? [Object]).filter { $0["client"] as? String != "claude" }
		}
		let model = await self.model(StubDesktopHost(behavior: .envelope(envelope(partial))), clock)
		await model.coordinator.refresh()
		XCTAssertFalse(model.quotaIsUnavailable)
		XCTAssertEqual(model.quotaClients.map(\.client), ["codex", "antigravity"])
		XCTAssertEqual(model.withheldQuotaClients, ["claude"])
		for (language, note) in [("en", "Quota temporarily unavailable"), ("zh-Hans", "额度暂不可用")] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let window = try await hosted(QuotaPanelView(clients: model.quotaClients, withheldClients: model.withheldQuotaClients, clock: { clock.now })
				.frame(width: 396))
			defer { window.close() }
			let spoken = labels(of: window.hosting)
			XCTAssertEqual(spoken.filter { $0.contains(note) }.count, 1, "\(spoken)")
			let order = ["Codex", "Claude", "Antigravity"].compactMap { spoken.firstIndex(of: $0) }
			XCTAssertEqual(order.count, 3, "\(spoken)")
			XCTAssertEqual(order, order.sorted(), "\(spoken)")
			XCTAssertTrue(spoken.contains("26%") && spoken.contains("38%"), "\(spoken)")
		}
	}

	// MARK: Refreshing

	/// A synthesized click is the button's own authority; the shortcut keeps
	/// the older one. Neither empties the figures while it runs.
	func testAClickAndTheShortcutKeepTheirQuotaAuthorityAndTheFigures() async throws {
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		let shown = try section("carry warm", in: Self.accounts)
		let quota = PanelQuotaSource(shown)
		let host = StubDesktopHost(behavior: .envelope(envelope(shown)))
		let model = await self.model(host, MovableClock(try instant("11:52:00")), quota: quota)
		await model.coordinator.refresh(manualQuota: false)
		let figures = model.quotaClients
		XCTAssertEqual(figures.count, 3)
		let popover = try ProviderSwitchPopoverTests.Fixture(model: model)
		defer { popover.close() }
		try popover.show()
		func refreshButton(in view: NSView) -> NSButton? {
			if let button = view as? NSButton, button.identifier?.rawValue.hasPrefix("menubar.refresh.") == true { return button }
			return view.subviews.lazy.compactMap { refreshButton(in: $0) }.first
		}
		popover.hosting.layoutSubtreeIfNeeded()
		let button = try XCTUnwrap(refreshButton(in: popover.hosting))
		func wait(_ what: String, _ condition: () -> Bool) async throws {
			let end = ContinuousClock.now + .seconds(10)
			while !condition() {
				guard ContinuousClock.now < end else { return XCTFail("timed out waiting for \(what)") }
				try await Task.sleep(for: .milliseconds(10))
			}
		}
		func click() throws {
			let window = try XCTUnwrap(button.window)
			let point = button.convert(NSPoint(x: button.bounds.midX, y: button.bounds.midY), to: nil)
			func event(_ type: NSEvent.EventType) throws -> NSEvent {
				try XCTUnwrap(NSEvent.mouseEvent(with: type, location: point, modifierFlags: [],
					timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
					context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
			}
			NSApp.postEvent(try event(.leftMouseUp), atStart: true)
			button.mouseDown(with: try event(.leftMouseDown))
		}
		func shortcut() throws { XCTAssertTrue(NSApp.sendAction(NSSelectorFromString("keyboardRefresh"), to: model, from: nil)) }
		for (name, act) in [("click", click), ("shortcut", shortcut)] as [(String, @MainActor () throws -> Void)] {
			let before = host.refreshCount
			host.behavior = .suspendedEnvelope(envelope(shown))
			try act()
			try await wait("\(name) to start") { host.refreshCount > before }
			XCTAssertTrue(model.isRefreshing, name)
			XCTAssertEqual(model.quotaClients, figures, "\(name): the figures stay while it runs")
			host.resume()
			try await wait("\(name) to end") { !model.isRefreshing && button.isEnabled }
			XCTAssertEqual(model.quotaClients, figures, name)
		}
		let modes = await quota.modes
		XCTAssertEqual(modes, ["periodic", "explicit", "legacy"])
	}
}
