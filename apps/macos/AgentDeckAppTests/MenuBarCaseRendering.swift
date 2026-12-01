import AppKit
import SwiftUI
@testable import AgentDeck
@testable import AgentDeckShared

/// Draws one condition of the panel offscreen, from the wire data the
/// prototype's tool exports for the same condition.
@MainActor
struct MenuBarCase {
	private struct Selected: Decodable {
		var q: [String: String]
		let id: String
		let frame: String
		let aux: String
		let now: Double
		let act: [[Action]]
		let sessionViews: [String: DesktopSessionScopeViewV1?]
	}

	private enum Action: Decodable {
		case text(String), index(Int)

		init(from decoder: Decoder) throws {
			let container = try decoder.singleValueContainer()
			self = try (try? container.decode(Int.self)).map(Action.index) ?? .text(container.decode(String.self))
		}

		var text: String? { if case let .text(value) = self { value } else { nil } }
		var index: Int? { if case let .index(value) = self { value } else { nil } }
	}

	let id: String
	let frame: String
	let width: CGFloat
	private let item: Selected
	private let envelope: DesktopWireEnvelopeV1
	private let pending: DesktopWireEnvelopeV1

	/// `q` replaces single conditions of the case, `edit` its wire data.
	init(_ url: URL, _ q: [String: String] = [:], edit: (inout [String: Any]) -> Void = { _ in }) throws {
		let data = try Data(contentsOf: url)
		var item = try JSONDecoder().decode(Selected.self, from: data)
		item.q.merge(q) { $1 }
		item.q = item.q.filter { !$0.value.isEmpty }
		self.item = item
		id = item.id
		frame = item.frame
		width = item.q["width"] == "280" ? 280 : 420
		let root = try JSONSerialization.jsonObject(with: data) as! [String: Any]
		var wire = root["envelope"] as! [String: Any]
		// A whole-panel picture leaves the rhythm out, as the prototype's does.
		if item.frame != "window", var body = wire["data"] as? [String: Any], var usage = body["usage"] as? [String: Any],
			var presentation = usage["presentation"] as? [String: Any], let scopes = presentation["scopes"] as? [[String: Any]] {
			presentation["scopes"] = scopes.map { scope in
				var scope = scope
				if var rhythm = scope["rhythm"] as? [String: Any] {
					rhythm["available"] = false
					scope["rhythm"] = rhythm
				}
				return scope
			}
			usage["presentation"] = presentation
			body["usage"] = usage
			wire["data"] = body
		}
		if item.aux == "stale", var body = wire["data"] as? [String: Any] {
			wire["generated_at"] = Self.stamp(item.now - 300)
			body["generated_at"] = Self.stamp(item.now - 300)
			wire["data"] = body
		}
		edit(&wire)
		envelope = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: wire))
		var next = wire
		var body = wire["data"] as! [String: Any]
		body["generated_at"] = Self.stamp(item.now)
		next["generated_at"] = Self.stamp(item.now)
		// The next publication carries another selection, so this one is read again.
		if let other = (root["sessionViews"] as? [String: Any])?["all|all|today"] as? [String: Any] {
			body["session_scope_view"] = other
		}
		next["data"] = body
		pending = try decodeDesktopWireEnvelopeV1(JSONSerialization.data(withJSONObject: next))
	}

	private static func stamp(_ seconds: Double) -> String { Date(timeIntervalSince1970: seconds).formatted(.iso8601) }

	func applyEnvironment() {
		setenv("AGENTDECK_TEST_WIDTH", String(Int(width)), 1)
		setenv("AGENTDECK_TEST_LOCALE", item.q["lang"] == "en" ? "en" : "zh-Hans", 1)
		setenv("AGENTDECK_TEST_APPEARANCE", item.q["theme"] == "light" ? "light" : "dark", 1)
	}

	func model() async -> (MenuBarViewModel, StubDesktopHost) {
		let now = Date(timeIntervalSince1970: item.now)
		let host = StubDesktopHost(behavior: .envelope(envelope))
		// A refresh that reports nothing draws no line.
		host.importingProgress = item.q["scan"] == nil ? .waiting : DesktopScanProgress(
			sequence: 1, stage: .importing,
			usage: DesktopScanDomainProgress(state: "processing", committed: 640, total: 1_720, skipped: 240),
			session: DesktopScanDomainProgress(state: "processing", committed: 512, total: 1_720, skipped: 0)
		)
		let views = item.sessionViews
		let aux = item.aux
		let reader = StubSessionScopeReader { selection in
			let key = "\(selection.scope.rawValue)|\(selection.client)|\(selection.period)"
			guard aux != "failed", let view = views[key] ?? nil else { return .failure(.nonZeroExit(1)) }
			return .view(view)
		}
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		let store = item.q["refresh"] == "storageFailed"
			? AppGroupSnapshotStore(directoryURL: directory, atomicReplace: { _, _ in throw CocoaError(.fileWriteUnknown) })
			: AppGroupSnapshotStore(directoryURL: directory)
		let model = await makeModel(host: host, snapshotStore: store, sessionScopeReader: reader, now: { now })
		model.selectedClient = item.q["client"] ?? "all"
		model.selectedPeriod = item.q["period"] ?? "today"
		if let tab = item.q["tab"].flatMap(MenuBarPanel.init(rawValue:)) { model.selectPanel(tab) }
		if item.q["prior"] != "0" {
			await model.coordinator.refresh()
			// The refresh button shows success for a moment.
			while model.refreshActionState == .succeeded { try? await Task.sleep(for: .milliseconds(100)) }
		}
		if item.q["refresh"] == "refreshing" || item.q["scan"] != nil {
			host.behavior = .suspendedEnvelope(envelope)
			Task { await model.coordinator.refresh() }
			while item.q["scan"] != nil && model.coordinator.scanProgress?.stage != .importing { await Task.yield() }
			for _ in 0 ..< 50 { await Task.yield() }
		} else if item.q["refresh"] == "failed" {
			host.behavior = .failure(HelperExecutionError.timedOut)
			await model.coordinator.refresh()
		} else if item.q["refresh"] == "recovered" {
			host.behavior = .failure(HelperExecutionError.timedOut)
			await model.coordinator.refresh()
			host.behavior = .envelope(envelope)
			await model.coordinator.refresh()
		}
		model.beginSessionScopePresentation()
		switch aux {
		case "loading":
			await reader.hold(true)
			model.chooseSessionScope(.auxiliary)
			Task { await model.synchronizeSessionScope() }
			for _ in 0 ..< 200 { await Task.yield() }
		case "failed":
			model.chooseSessionScope(.auxiliary)
			await model.synchronizeSessionScope()
		case "stale":
			model.chooseSessionScope(.work)
			await model.synchronizeSessionScope()
			await reader.hold(true)
			host.behavior = .envelope(pending)
			await model.coordinator.refresh()
			while model.refreshActionState == .succeeded { try? await Task.sleep(for: .milliseconds(100)) }
			Task { await model.synchronizeSessionScope() }
			for _ in 0 ..< 200 { await Task.yield() }
		default:
			await model.synchronizeSessionScope()
		}
		for action in item.act where action.first?.text == "click" && action[1].text == ".rhythm-toggle" {
			model.setSection(action[2].index == 0 ? "rhythm.hour-of-week" : "rhythm.calendar", expanded: false)
		}
		return (model, host)
	}

	func preset(_ model: MenuBarViewModel) -> PanelPreset {
		var preset = PanelPreset()
		preset.hint = ["bd-client-codex": "bd-client-0", "bd-client-claude": "bd-client-1"][item.q["hint"] ?? ""] ?? item.q["hint"]
		preset.listsAll = item.q["bdExpanded"] == "1" || item.q["projects"] == "1"
		for action in item.act {
			switch (action.first?.text, action.count > 1 ? action[1].text : nil) {
			case ("click", ".asc-row") where !scrollsToRecentRow:
				let rows = model.sessionsPanel.scope.rows
				let index = action[2].index ?? 0
				preset.sessionDetail = index < rows.count ? rows[index].id : nil
			case ("click", "[data-pricing-card] .bd-more"): preset.listsUnpriced = true
			case ("click", "[data-asc-copy=\"id\"]"): preset.sessionCopy = SessionCopyResult(target: .sessionID, succeeded: true)
			case ("click", "[data-asc-copy=\"command\"]"): preset.sessionCopy = SessionCopyResult(target: .command, succeeded: true)
			case ("focus", ".asc-row"): preset.sessionFocus = model.sessionsPanel.scope.rows.first?.id
			case let ("focus", selector?) where selector.hasPrefix("[data-hint"):
				preset.hint = selector.components(separatedBy: "\"").dropFirst().first
				preset.focused = true
			case let ("hover", selector?):
				preset.hint = selector.components(separatedBy: "\"").dropFirst().first
			default: break
			}
		}
		return preset
	}

	private var scrollsToRecentRow: Bool {
		item.act.contains { $0.first?.text == "scroll" && $0[1].text == ".asc-row" }
	}

	private var scrollsToEnd: Bool { item.act.contains { $0.first?.text == "scroll" && $0[1].text == "end" } }

	/// The panel in a window of its own, never on screen.
	@MainActor
	final class Rendered {
		let model: MenuBarViewModel
		let view: NSView
		let window: NSWindow
		private let host: StubDesktopHost
		private var originalActivationPolicy: NSApplication.ActivationPolicy?

		fileprivate init(model: MenuBarViewModel, host: StubDesktopHost, view: NSView, appearance: NSAppearance) {
			self.model = model
			self.host = host
			self.view = view
			window = RetinaWindow(view, appearance: appearance)
		}

		var scroll: NSScrollView? { Self.scroll(view) }

		func close() {
			window.close()
			if let originalActivationPolicy { NSApp.setActivationPolicy(originalActivationPolicy) }
			host.resume()
		}

		func settle() async throws { try await Self.settle(view) }

		func refresh(with item: MenuBarCase) async throws {
			host.behavior = .envelope(item.envelope)
			await model.coordinator.refresh()
			try await settle()
		}

		fileprivate static func settle(_ view: NSView) async throws {
			for _ in 0 ..< 6 {
				view.layoutSubtreeIfNeeded()
				view.displayIfNeeded()
				try await Task.sleep(for: .milliseconds(30))
			}
		}

		var scrollOffset: CGFloat { scroll?.contentView.bounds.minY ?? 0 }

		var viewport: CGRect? {
			guard let clip = scroll?.contentView else { return nil }
			let rect = clip.convert(clip.bounds, to: nil)
			return CGRect(x: rect.minX, y: view.bounds.height - rect.maxY, width: rect.width, height: rect.height)
		}

		func scrollTo(_ offset: CGFloat) {
			guard let scroll, let document = scroll.documentView else { return }
			let clip = scroll.contentView
			let limit = max(0, document.frame.height - clip.bounds.height)
			clip.scroll(to: CGPoint(x: 0, y: max(0, min(offset, limit))))
			scroll.reflectScrolledClipView(clip)
		}

		func scrollTo(_ element: Element, inset: CGFloat = 20) {
			guard let viewport else { return }
			scrollTo(scrollOffset + element.frame.maxY - viewport.maxY + inset)
		}

		func recentRow(_ index: Int) -> Element? {
			let rows = model.sessionsPanel.scope.rows
			guard rows.indices.contains(index) else { return nil }
			let row = rows[index]
			return elements.first { $0.text.hasPrefix(row.title + ", ") && $0.text.contains(row.detail + ", " + row.age) }
		}

		func press(_ element: Element) -> Bool {
			let selector = #selector(NSAccessibilityProtocol.accessibilityPerformPress)
			guard element.node.responds(to: selector), let method = element.node.method(for: selector) else { return false }
			// SwiftUI's accessibility proxy exposes the selector through Objective-C.
			return accessibilityBool(element.node, selector: selector, method: method)
		}

		func isFocused(_ element: Element) -> Bool {
			let selector = Selector(("isAccessibilityFocused"))
			guard element.node.responds(to: selector), let method = element.node.method(for: selector) else { return false }
			return accessibilityBool(element.node, selector: selector, method: method)
		}

		private func accessibilityBool(_ node: NSObject, selector: Selector, method: IMP) -> Bool {
			typealias Getter = @convention(c) (NSObject, Selector) -> ObjCBool
			return unsafeBitCast(method, to: Getter.self)(node, selector).boolValue
		}

		func mouse(_ type: NSEvent.EventType, at point: CGPoint) -> NSEvent? {
			NSEvent.mouseEvent(with: type, location: CGPoint(x: point.x, y: view.bounds.height - point.y), modifierFlags: [],
				timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
				context: nil, eventNumber: 0, clickCount: 1, pressure: 0)
		}

		func post(_ event: NSEvent) async throws {
			NSApp.postEvent(event, atStart: false)
			try await settle()
		}

		func makeKeyboardWindow() {
			originalActivationPolicy = NSApp.activationPolicy()
			NSApp.setActivationPolicy(.regular)
			window.styleMask.insert(.titled)
			window.title = "AgentDeck XCTest"
			NSApp.activate(ignoringOtherApps: true)
			window.makeKeyAndOrderFront(nil)
		}

		func key(_ character: String, code: UInt16) -> NSEvent? {
			NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: window.windowNumber,
				context: nil, characters: character, charactersIgnoringModifiers: character, isARepeat: false, keyCode: code)
		}

		private static func scroll(_ view: NSView) -> NSScrollView? {
			(view as? NSScrollView) ?? view.subviews.lazy.compactMap { scroll($0) }.first
		}

		/// What assistive technology reads, with its place in the panel.
		struct Element: Equatable {
			let text: String
			let hint: String
			let frame: CGRect
			fileprivate let node: NSObject

			static func == (lhs: Element, rhs: Element) -> Bool {
				lhs.text == rhs.text && lhs.hint == rhs.hint && lhs.frame == rhs.frame
			}
		}

		var elements: [Element] {
			let setter = Selector(("accessibilitySetEnhancedUserInterfaceAttribute:"))
			NSApplication.shared.perform(setter, with: NSNumber(value: true))
			defer { NSApplication.shared.perform(setter, with: NSNumber(value: false)) }
			return elements(of: view, depth: 0)
		}

		private func elements(of element: Any, depth: Int) -> [Element] {
			guard depth < 40, let object = element as? NSObject else { return [] }
			func value(_ selector: Selector) -> Any? { object.responds(to: selector) ? object.perform(selector)?.takeUnretainedValue() : nil }
			func string(_ selector: Selector) -> String {
				let raw = value(selector)
				return raw as? String ?? (raw as? NSAttributedString)?.string ?? ""
			}
			let label = string(#selector(NSAccessibilityProtocol.accessibilityLabel))
			// SwiftUI puts the value of a plain element in its description.
			let content = [#selector(NSAccessibilityProtocol.accessibilityValue), #selector(NSAccessibilityProtocol.accessibilityValueDescription)]
				.map(string).first { !$0.isEmpty } ?? ""
			let text = [label, content].filter { !$0.isEmpty }.joined(separator: " ")
			var result = [Element]()
			if !text.isEmpty {
				let frame = (object.value(forKey: "accessibilityFrame") as? NSValue)?.rectValue ?? .zero
				let local = window.convertFromScreen(frame)
				result.append(Element(text: text, hint: string(#selector(NSAccessibilityProtocol.accessibilityHelp)),
					frame: CGRect(x: local.minX, y: view.bounds.height - local.maxY, width: local.width, height: local.height), node: object))
			}
			for child in value(#selector(NSAccessibilityProtocol.accessibilityChildren)) as? [Any] ?? [] {
				result += elements(of: child, depth: depth + 1)
			}
			return result
		}
	}

	private var scheme: ColorScheme { item.q["theme"] == "light" ? .light : .dark }
	private var appearance: NSAppearance { NSAppearance(named: scheme == .light ? .aqua : .darkAqua)! }

	func rendered(height: CGFloat, hintController: HintController? = nil,
		adjust: (inout PanelPreset, MenuBarViewModel) -> Void = { _, _ in }) async throws -> Rendered {
		applyEnvironment()
		let (model, host) = await model()
		var preset = preset(model)
		adjust(&preset, model)
		let hosting = NSHostingView(rootView: MenuBarSurfaceView(model: model, height: height, preset: preset, hintController: hintController)
			.environment(\.colorScheme, scheme).environment(\.locale, DesktopLocale.current))
		hosting.frame = NSRect(x: 0, y: 0, width: width, height: height)
		let rendered = Rendered(model: model, host: host, view: hosting, appearance: appearance)
		try await rendered.settle()
		return rendered
	}

	private enum RenderError: Error { case caseTarget(String) }

	/// `height` is the panel's own; the reset details are drawn beside it.
	func image(height: CGFloat, scroll: CGFloat? = nil) async throws -> NSImage {
		let rendered = try await rendered(height: height)
		defer { rendered.close() }
		let (model, hosting) = (rendered.model, rendered.view)
		if let action = item.act.first(where: { $0.first?.text == "scroll" }),
			let selector = action[1].text, selector.hasPrefix("[data-bd-card=") {
			let title = selector.contains("clients") ? t(DesktopCopy.perClientTitle) : t(DesktopCopy.pricingTitle)
			let heading = rendered.elements.first { $0.text.contains(title) }
			let target: Rendered.Element?
			if selector.contains("clients"), let row = model.breakdownPanel.clientRows.last {
				target = rendered.elements.first { $0.text.hasPrefix(row.label + " ") && $0.text.contains(row.value) }
			} else {
				target = heading
			}
			guard let target else { throw RenderError.caseTarget(selector) }
			rendered.scrollTo(target, inset: selector.contains("clients") ? 20 : 48)
			try await rendered.settle()
			guard let viewport = rendered.viewport, let visible = rendered.elements.first(where: { $0.text == target.text }),
				visible.frame.maxY <= viewport.maxY && visible.frame.minY >= viewport.minY
			else { throw RenderError.caseTarget(selector) }
		} else if scrollsToRecentRow {
			let index = item.act.first { $0.first?.text == "scroll" }?[2].index ?? 0
			guard let row = rendered.recentRow(index) else { throw RenderError.caseTarget(".asc-row") }
			rendered.scrollTo(row)
			try await rendered.settle()
			if item.act.contains(where: { $0.first?.text == "click" && $0[1].text == ".asc-row" }) {
				guard let visible = rendered.recentRow(index) else { throw RenderError.caseTarget(".asc-row") }
				guard rendered.press(visible) else { throw RenderError.caseTarget("session row press") }
				try await rendered.settle()
				let id = model.sessionsPanel.scope.rows[index].session.sessionID
				guard rendered.elements.contains(where: { $0.text.contains(id) }) else { throw RenderError.caseTarget("session detail") }
			}
		} else if let target = scrollsToEnd ? .greatestFiniteMagnitude : scroll {
			rendered.scrollTo(target)
			try await rendered.settle()
		}
		let panel = framed(try bitmap(hosting), dark: scheme == .dark)
		guard item.q["flyout"] != nil, let client = model.quotaClients.first(where: { $0.client == item.q["flyout"] }),
			let credits = client.resetAllowance?.credits, let anchor = anchor(in: hosting) else {
			return frame == "menubar" ? menuBarItem(model, over: panel, dark: scheme == .dark) : panel
		}
		let trigger = anchor.convert(anchor.bounds, to: hosting)
		let side: CreditsPlacement.Side = item.q["anchor"] == "right" ? .left : item.q["anchor"] == "left" ? .right : width == 280 ? .over : .right
		func view(_ arrow: CGFloat) -> some View {
			CreditsFlyoutView(client: client.client, credits: credits, now: model.currentDate, side: side,
				width: CreditsPlacement.width(side, panel: width), arrow: arrow).environment(\.colorScheme, scheme)
		}
		let flyoutHeight = NSHostingView(rootView: view(0)).fittingSize.height
		let placement = CreditsPlacement.make(side: side, trigger: trigger, panel: CGSize(width: width, height: height), height: flyoutHeight, screen: 0 ... 2_000)
		let flyout = NSHostingView(rootView: view(placement.arrow))
		var frame = placement.frame
		if side != .over { frame.size.width += CreditsPlacement.arrowLength }
		if side == .right { frame.origin.x -= CreditsPlacement.arrowLength }
		flyout.frame = NSRect(origin: .zero, size: frame.size)
		let flyoutWindow = RetinaWindow(flyout, appearance: appearance)
		defer { flyoutWindow.close() }
		try await Rendered.settle(flyout)
		let overlay = try bitmap(flyout)
		let bounds = CGRect(x: 0, y: 0, width: width, height: height).union(frame)
		return NSImage(size: bounds.size, flipped: true) { _ in
			panel.draw(in: CGRect(x: -bounds.minX, y: -bounds.minY, width: width, height: height), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
			overlay.draw(in: frame.offsetBy(dx: -bounds.minX, dy: -bounds.minY), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
			return true
		}
	}

	/// The rounded outline the popover window gives the panel.
	private func framed(_ panel: NSImage, dark: Bool) -> NSImage {
		NSImage(size: panel.size, flipped: false) { bounds in
			NSGraphicsContext.current?.saveGraphicsState()
			NSBezierPath(roundedRect: bounds, xRadius: 14, yRadius: 14).addClip()
			panel.draw(in: bounds)
			NSGraphicsContext.current?.restoreGraphicsState()
			NSColor(white: dark ? 1 : 0, alpha: dark ? 0.16 : 0.1).setStroke()
			NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: 13.5, yRadius: 13.5).stroke()
			return true
		}
	}

	/// The status item above the panel, in the 36 points the prototype leaves.
	private func menuBarItem(_ model: MenuBarViewModel, over panel: NSImage, dark: Bool) -> NSImage {
		guard let glyph = MenuBarItemController.glyph(badged: model.menuBarBadged) else { return panel }
		let color: NSColor = dark ? .white : .black
		let text = NSAttributedString(string: model.menuBarText.map { " \($0)" } ?? "", attributes: [
			.font: NSFont.menuBarFont(ofSize: 13), .foregroundColor: color,
		])
		return NSImage(size: NSSize(width: width, height: panel.size.height + 36), flipped: true) { bounds in
			panel.draw(in: NSRect(x: 0, y: 36, width: width, height: panel.size.height), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
			let left = (bounds.width - glyph.size.width - text.size().width) / 2
			let tinted = NSImage(size: glyph.size, flipped: false) { rect in
				glyph.draw(in: rect)
				color.set()
				rect.fill(using: .sourceAtop)
				return true
			}
			tinted.draw(in: NSRect(x: left, y: 15 - glyph.size.height / 2, width: glyph.size.width, height: glyph.size.height), from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: nil)
			text.draw(at: NSPoint(x: left + glyph.size.width, y: 15 - text.size().height / 2))
			return true
		}
	}

	private func anchor(in view: NSView) -> NSView? {
		view is CreditsAnchorNSView ? view : view.subviews.lazy.compactMap { anchor(in: $0) }.first
	}

	/// `cacheDisplay` draws layer shadows upside down; the screen does not.
	private func flipShadows(_ layer: CALayer) {
		if layer.shadowOpacity > 0 { layer.shadowOffset.height.negate() }
		layer.sublayers?.forEach(flipShadows)
	}

	private func bitmap(_ view: NSView) throws -> NSImage {
		view.layoutSubtreeIfNeeded()
		let size = view.bounds.size
		guard let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size.width * 2), pixelsHigh: Int(size.height * 2),
			bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)
		else { throw CocoaError(.coderInvalidValue) }
		bitmap.size = size
		view.layer.map(flipShadows)
		view.cacheDisplay(in: view.bounds, to: bitmap)
		let image = NSImage(size: size)
		image.addRepresentation(bitmap)
		return image
	}

	static func png(_ image: NSImage) -> Data? {
		let size = image.size
		let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size.width * 2), pixelsHigh: Int(size.height * 2),
			bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)
		bitmap?.size = size
		guard let bitmap, let context = NSGraphicsContext(bitmapImageRep: bitmap) else { return nil }
		NSGraphicsContext.saveGraphicsState()
		NSGraphicsContext.current = context
		image.draw(in: NSRect(origin: .zero, size: size))
		NSGraphicsContext.restoreGraphicsState()
		return bitmap.representation(using: .png, properties: [:])
	}
}

/// Draws at two pixels a point whatever display the tests run on.
private final class RetinaWindow: NSWindow {
	override var backingScaleFactor: CGFloat { 2 }

	init(_ view: NSView, appearance: NSAppearance) {
		super.init(contentRect: view.frame, styleMask: .borderless, backing: .buffered, defer: false)
		isReleasedWhenClosed = false
		self.appearance = appearance
		contentView = view
	}
}
