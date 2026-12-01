import AppKit
import SwiftUI

/// The panel's one hover explanation: shown after a pointer or the keyboard
/// rests on its anchor for a second, gone as soon as it leaves, scrolls or
/// clicks. It is drawn over the panel and takes no pointer, so showing it moves
/// nothing and never takes focus from the popover.
@MainActor
@Observable
final class HintController {
	struct Hint: Equatable {
		let id: String
		let lines: [String]
		/// The first line is a title.
		let titled: Bool
		let anchor: CGRect
		var prefersAbove = false
	}

	static let delay: Duration = .seconds(1)

	private(set) var shown: Hint?
	/// Opens one hint at once, for renderings.
	@ObservationIgnored let pinnedID: String?
	@ObservationIgnored let pinnedFocus: Bool
	@ObservationIgnored private let delay: Duration
	@ObservationIgnored private var pending: Hint?
	@ObservationIgnored private var timer: Task<Void, Never>?

	init(delay: Duration = HintController.delay, pinnedID: String? = nil, pinnedFocus: Bool = false) {
		self.delay = delay
		self.pinnedID = pinnedID
		self.pinnedFocus = pinnedFocus
	}

	func begin(_ hint: Hint) {
		hide()
		pending = hint
		timer = Task { [weak self, delay] in
			try? await Task.sleep(for: delay)
			guard !Task.isCancelled, let self, let pending else { return }
			show(pending)
		}
	}

	func update(_ hint: Hint) {
		if pinnedID == hint.id {
			show(hint)
		} else if pending?.id == hint.id {
			if pending?.anchor == hint.anchor { pending = hint } else { end(id: hint.id) }
		} else if shown?.id == hint.id {
			if shown?.anchor == hint.anchor { shown = hint } else { end(id: hint.id) }
		}
	}

	func show(_ hint: Hint) {
		cancel()
		shown = hint
	}

	func end(id: String) {
		if pending?.id == id { cancel() }
		if shown?.id == id { shown = nil }
	}

	@discardableResult
	func hide() -> Bool {
		let wasVisible = shown != nil
		cancel()
		shown = nil
		return wasVisible
	}

	private func cancel() {
		timer?.cancel()
		timer = nil
		pending = nil
	}
}

extension EnvironmentValues {
	@Entry var hintController: HintController?
	@Entry var panelSize = CGSize.zero
}

enum HintSurface {
	/// The panel's own coordinates.
	static let space = "menubar.panel"
}

extension View {
	/// `isControl` marks a view that already takes keyboard focus.
	func hint(_ id: String, _ lines: [String], titled: Bool = false, isControl: Bool = false, prefersAbove: Bool = false,
		controlFocused: Bool? = nil) -> some View {
		modifier(HintModifier(id: id, lines: lines, titled: titled, isControl: isControl,
			prefersAbove: prefersAbove, controlFocused: controlFocused))
	}

	func hintSurface(_ controller: HintController, keyboardFocusChanged: @escaping (Bool) -> Void = { _ in }) -> some View {
		environment(\.hintController, controller)
			.background { HintEventMonitor(controller: controller, keyboardFocusChanged: keyboardFocusChanged) }
			.overlay { HintLayer(controller: controller) }
			.onDisappear {
				controller.hide()
				keyboardFocusChanged(false)
			}
			.coordinateSpace(name: HintSurface.space)
	}
}

private final class HintAnchor {
	var frame = CGRect.zero
}

private struct HintModifier: ViewModifier {
	let id: String
	let lines: [String]
	let titled: Bool
	let isControl: Bool
	let prefersAbove: Bool
	let controlFocused: Bool?
	@Environment(\.hintController) private var controller
	@FocusState private var focused: Bool
	@State private var anchor = HintAnchor()

	func body(content: Content) -> some View {
		content
			.background {
				GeometryReader { proxy in
					let payload = HintController.Hint(id: id, lines: lines, titled: titled, anchor: proxy.frame(in: .named(HintSurface.space)), prefersAbove: prefersAbove)
					Color.clear.onChange(of: payload, initial: true) { previous, current in
						anchor.frame = current.anchor
						if !current.lines.isEmpty {
							controller?.update(current)
						} else if !previous.lines.isEmpty {
							controller?.end(id: id)
						}
					}
				}
			}
			.onHover { inside in
				guard !lines.isEmpty else { return }
				if inside { begin() } else { controller?.end(id: id) }
			}
			.modifier(HintFocus(isControl: isControl, focus: controlFocused == nil ? $focused : nil, enabled: !lines.isEmpty))
			.overlay {
				if !isControl, !lines.isEmpty, focused || (controller?.pinnedFocus == true && controller?.pinnedID == id) { FocusOutline() }
			}
			.onChange(of: controlFocused ?? focused) { _, focused in
				guard !lines.isEmpty else { return }
				if focused { begin() } else { controller?.end(id: id) }
			}
			.onDisappear { if !lines.isEmpty { controller?.end(id: id) } }
			.accessibilityHint(Text(verbatim: spoken))
	}

	private var hint: HintController.Hint {
		.init(id: id, lines: lines, titled: titled, anchor: anchor.frame, prefersAbove: prefersAbove)
	}

	private var spoken: String {
		(titled ? Array(lines.dropFirst()) : lines).joined(separator: ". ")
	}

	private func begin() {
		guard !lines.isEmpty else { return }
		controller?.begin(hint)
	}
}

/// Text takes keyboard focus only for its explanation; a control already does.
private struct HintFocus: ViewModifier {
	let isControl: Bool
	let focus: FocusState<Bool>.Binding?
	let enabled: Bool

	@ViewBuilder
	func body(content: Content) -> some View {
		if let focus {
			if isControl { content.focused(focus) }
			else { content.focusable(enabled, interactions: .activate).focusEffectDisabled().focused(focus) }
		} else {
			content
		}
	}
}

struct FocusOutline: View {
	var body: some View {
		RoundedRectangle(cornerRadius: 6, style: .continuous)
			.strokeBorder(DesktopVisualTheme.info, lineWidth: 2)
			.padding(-3)
			.allowsHitTesting(false)
	}
}

/// Observes input for the panel's own window, including during the hover delay.
private struct HintEventMonitor: NSViewRepresentable {
	let controller: HintController
	let keyboardFocusChanged: (Bool) -> Void

	func makeNSView(context: Context) -> MonitorView { MonitorView() }

	func updateNSView(_ view: MonitorView, context: Context) {
		view.controller = controller
		view.keyboardFocusChanged = keyboardFocusChanged
	}

	static func dismantleNSView(_ view: MonitorView, coordinator: ()) { view.stopMonitoring() }

	final class MonitorView: NSView {
		weak var controller: HintController?
		var keyboardFocusChanged: ((Bool) -> Void)?
		private var monitor: Any?
		// Return, Tab, Space, Escape, keypad Enter and the four arrows.
		private static let focusKeys: Set<UInt16> = [36, 48, 49, 53, 76, 123, 124, 125, 126]

		override func viewDidMoveToWindow() {
			super.viewDidMoveToWindow()
			stopMonitoring()
			guard window != nil else {
				controller?.hide()
				return
			}
			monitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown, .otherMouseDown, .keyDown]) { [weak self] event in
				guard let self, let window, event.window === window else { return event }
				if event.type == .keyDown {
					if Self.focusKeys.contains(event.keyCode) { keyboardFocusChanged?(true) }
					return event.keyCode == 53 && controller?.hide() == true ? nil : event
				}
				keyboardFocusChanged?(false)
				controller?.hide()
				return event
			}
		}

		func stopMonitoring() {
			if let monitor { NSEvent.removeMonitor(monitor) }
			monitor = nil
		}
	}
}

private struct HintLayer: View {
	let controller: HintController

	var body: some View {
		if let hint = controller.shown {
			HintPlacement(anchor: hint.anchor, prefersAbove: hint.prefersAbove) {
				VStack(alignment: .leading, spacing: 3) {
					ForEach(Array(hint.lines.enumerated()), id: \.offset) { index, line in
						let title = hint.titled && hint.lines.count > 1
						Text(verbatim: line)
							.fontWeight(title && index == 0 ? .semibold : .regular)
							.foregroundStyle(title && index > 0 ? DesktopVisualTheme.muted : DesktopVisualTheme.text)
							.fixedSize(horizontal: false, vertical: true)
					}
				}
				.font(.system(size: 11))
				.lineSpacing(2)
				.padding(.horizontal, 10)
				.padding(.vertical, 8)
				.background(DesktopVisualTheme.surfaceEmphasis, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
				.overlay { RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(DesktopVisualTheme.line, lineWidth: 1) }
				.shadow(color: .black.opacity(0.32), radius: 11, y: 8)
			}
			.allowsHitTesting(false)
			.accessibilityHidden(true)
		}
	}
}

/// Below the anchor, above it when the panel ends first, and always inside the
/// panel.
struct HintPlacement: Layout {
	static let gap: CGFloat = 6
	let anchor: CGRect
	var prefersAbove = false

	static func maximumWidth(panel: CGFloat) -> CGFloat { min(250, panel - 24) }

	static func origin(anchor: CGRect, size: CGSize, panel: CGSize, prefersAbove: Bool = false) -> CGPoint {
		let left = max(12, min(anchor.midX - size.width / 2, panel.width - size.width - 14))
		let below = anchor.maxY + gap
		let above = anchor.minY - gap - size.height
		let top = (prefersAbove && above >= 8) || below + size.height > panel.height - 8 ? above : below
		return CGPoint(x: left, y: max(8, top))
	}

	func sizeThatFits(proposal: ProposedViewSize, subviews _: Subviews, cache _: inout ()) -> CGSize {
		proposal.replacingUnspecifiedDimensions()
	}

	func placeSubviews(in bounds: CGRect, proposal _: ProposedViewSize, subviews: Subviews, cache _: inout ()) {
		guard let bubble = subviews.first else { return }
		let size = bubble.sizeThatFits(ProposedViewSize(width: Self.maximumWidth(panel: bounds.width), height: nil))
		let origin = Self.origin(anchor: anchor, size: size, panel: bounds.size, prefersAbove: prefersAbove)
		bubble.place(at: CGPoint(x: bounds.minX + origin.x, y: bounds.minY + origin.y), proposal: ProposedViewSize(size))
	}
}
