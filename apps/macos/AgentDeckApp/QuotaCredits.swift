import AgentDeckShared
import AppKit
import SwiftUI

/// Where a client's reset details go: beside the panel on the side with room,
/// otherwise over the panel itself. Panel coordinates, origin at the top left.
struct CreditsPlacement: Equatable {
	enum Side { case right, left, over }

	static let width: CGFloat = 256
	static let gap: CGFloat = 10
	static let arrowLength: CGFloat = 7

	let side: Side
	let frame: CGRect
	/// The arrow's tip below the top of `frame`.
	let arrow: CGFloat

	static func side(panel: CGRect, screen: CGRect) -> Side {
		if panel.maxX + width + gap <= screen.maxX { return .right }
		return panel.minX - width - gap >= screen.minX ? .left : .over
	}

	static func width(_ side: Side, panel: CGFloat) -> CGFloat { side == .over ? panel - 24 : width }

	/// `screen` is the part of the screen the details may cover, from top to
	/// bottom.
	static func make(side: Side, trigger: CGRect, panel: CGSize, height: CGFloat, screen: ClosedRange<CGFloat>) -> Self {
		let width = width(side, panel: panel.width)
		guard side != .over else {
			let below = trigger.maxY + 6
			let above = trigger.minY - 6 - height
			let top = below + height > panel.height - MenuBarGeometry.footerHeight - 6 && above >= 8 ? above : below
			return Self(side: side, frame: CGRect(x: 12, y: top, width: width, height: height), arrow: 0)
		}
		let top = max(screen.lowerBound + 8, min(max(8, trigger.midY - 30), screen.upperBound - 8 - height))
		let left = side == .right ? panel.width + gap : -gap - width
		return Self(side: side, frame: CGRect(x: left, y: top, width: width, height: height), arrow: trigger.midY - top)
	}

	/// The pointer is reading: over the row, the details, or the way between.
	static func keepsOpen(_ point: CGPoint, trigger: CGRect, details: CGRect) -> Bool {
		if trigger.contains(point) || details.contains(point) { return true }
		let way: ClosedRange<CGFloat>
		if details.minX >= trigger.maxX {
			way = trigger.maxX ... details.minX
		} else if details.maxX <= trigger.minX {
			way = details.maxX ... trigger.minX
		} else {
			return false
		}
		return way.contains(point.x) && point.y >= min(trigger.minY, details.minY) && point.y <= max(trigger.maxY, details.maxY)
	}
}

/// The details are a child window that never becomes key, so opening them
/// neither takes focus from the panel nor closes it.
@MainActor
@Observable
final class CreditsFlyoutController {
	final class Anchor {
		weak var view: NSView?
		/// In the panel's coordinates.
		var frame = CGRect.zero
	}

	static let grace: Duration = .milliseconds(160)

	private(set) var openClient: String?
	/// Keyboard focus rests on the row.
	@ObservationIgnored var holds = false
	@ObservationIgnored private(set) var window: NSPanel?
	@ObservationIgnored private let pointer: @MainActor () -> CGPoint
	@ObservationIgnored private var tracking: Task<Void, Never>?
	@ObservationIgnored private var monitor: Any?

	init(pointer: @escaping @MainActor () -> CGPoint = { NSEvent.mouseLocation }) {
		self.pointer = pointer
	}

	func open(client: String, credits: [DesktopResetCreditV1], anchor: Anchor, panel: CGSize, now: Date) {
		guard openClient != client, !credits.isEmpty, let view = anchor.view, let parent = view.window,
			let screen = parent.screen?.visibleFrame else { return }
		close()
		let trigger = parent.convertToScreen(view.convert(view.bounds, to: nil))
		let origin = CGPoint(x: trigger.minX - anchor.frame.minX, y: trigger.maxY + anchor.frame.minY)
		let side = CreditsPlacement.side(panel: CGRect(x: origin.x, y: origin.y - panel.height, width: panel.width, height: panel.height), screen: screen)
		func content(_ arrow: CGFloat) -> CreditsFlyoutView {
			CreditsFlyoutView(client: client, credits: credits, now: now, side: side,
				width: CreditsPlacement.width(side, panel: panel.width), arrow: arrow)
		}
		let hosting = NSHostingView(rootView: content(0))
		let placement = CreditsPlacement.make(side: side, trigger: anchor.frame, panel: panel, height: hosting.fittingSize.height,
			screen: (origin.y - screen.maxY) ... (origin.y - screen.minY))
		// Use the default sizing options for measurement, then size the view with the window.
		hosting.sizingOptions = []
		hosting.rootView = content(placement.arrow)
		var frame = CGRect(x: origin.x + placement.frame.minX, y: origin.y - placement.frame.maxY,
			width: placement.frame.width, height: placement.frame.height)
		let details = frame
		if side != .over { frame.size.width += CreditsPlacement.arrowLength }
		if side == .right { frame.origin.x -= CreditsPlacement.arrowLength }
		let window = CreditsPanel(contentRect: frame, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
		window.isReleasedWhenClosed = false
		window.isOpaque = false
		window.backgroundColor = .clear
		window.hasShadow = true
		window.animationBehavior = .none
		window.appearance = parent.effectiveAppearance
		window.level = parent.level
		window.contentView = hosting
		parent.addChildWindow(window, ordered: .above)
		self.window = window
		openClient = client
		track(anchor, trigger: trigger, details: details)
		monitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .leftMouseDown, .rightMouseDown]) { [weak self] event in
			MainActor.assumeIsolated { self?.handle(event, anchor: anchor) == true } ? nil : event
		}
	}

	func close() {
		tracking?.cancel()
		tracking = nil
		monitor.map(NSEvent.removeMonitor)
		monitor = nil
		window.map { $0.parent?.removeChildWindow($0) }
		window?.orderOut(nil)
		window = nil
		openClient = nil
	}

	private func handle(_ event: NSEvent, anchor: Anchor) -> Bool {
		if event.type == .keyDown {
			guard event.keyCode == 53 else { return false }
			close()
			return true
		}
		guard event.window !== window else { return true }
		if event.type == .leftMouseDown, let parent = window?.parent, event.window === parent,
			let view = anchor.view, view.window === parent,
			view.convert(view.bounds, to: nil).contains(event.locationInWindow) {
			return false
		}
		close()
		return false
	}

	private func track(_ anchor: Anchor, trigger: CGRect, details: CGRect) {
		tracking = Task { [weak self] in
			var left: ContinuousClock.Instant?
			while !Task.isCancelled {
				try? await Task.sleep(for: .milliseconds(40))
				guard !Task.isCancelled, let self else { return }
				guard anchor.view?.window?.isVisible == true else { return close() }
				if holds || CreditsPlacement.keepsOpen(pointer(), trigger: trigger, details: details) {
					left = nil
				} else if let since = left {
					if .now - since >= Self.grace { return close() }
				} else {
					left = .now
				}
			}
		}
	}
}

private final class CreditsPanel: NSPanel {
	override var canBecomeKey: Bool { false }
	override var canBecomeMain: Bool { false }
}

struct CreditsAnchorView: NSViewRepresentable {
	let anchor: CreditsFlyoutController.Anchor

	func makeNSView(context _: Context) -> CreditsAnchorNSView {
		let view = CreditsAnchorNSView()
		anchor.view = view
		return view
	}

	func updateNSView(_ view: CreditsAnchorNSView, context _: Context) { anchor.view = view }
}

final class CreditsAnchorNSView: NSView {}

/// What one reset credit shows: a known title, when it was granted, and when it
/// expires or why it no longer counts.
struct CreditPresentation: Equatable {
	static let soon: TimeInterval = 3 * 86_400

	let title: String
	let granted: String?
	let state: String?
	let available: Bool
	let expiresSoon: Bool
	let spoken: String

	init(_ credit: DesktopResetCreditV1, now: Date) {
		title = credit.title == "Full reset" ? t(DesktopCopy.quotaCreditFullReset) : credit.title
		granted = credit.grantedAt.map { t(DesktopCopy.quotaCreditGranted, DesktopFormat.ago($0, now: now)) }
		available = credit.status == "available"
		let left = credit.expiresAt.flatMap(DesktopFormat.timestamp).map { $0.timeIntervalSince(now) }
		// A status this client does not know is not shown.
		let status: String? = switch credit.status {
		case "used": t(DesktopCopy.quotaCreditUsed)
		case "expired": t(DesktopCopy.quotaCreditExpired)
		default: nil
		}
		func expires(spoken: Bool) -> String? {
			left.map { t(DesktopCopy.quotaCreditExpires, DesktopFormat.quotaCountdown(seconds: $0, spoken: spoken)) }
		}
		state = status ?? expires(spoken: false)
		expiresSoon = available && left.map { $0 <= Self.soon } == true
		spoken = [title, granted, status ?? expires(spoken: true)].compactMap { $0 }.joined(separator: QuotaIdentityPunctuation.comma)
	}
}

struct CreditsFlyoutView: View {
	let client: String
	let credits: [DesktopResetCreditV1]
	let now: Date
	let side: CreditsPlacement.Side
	let width: CGFloat
	let arrow: CGFloat

	var body: some View {
		let shape = CreditsBubble(side: side, arrow: arrow)
		VStack(alignment: .leading, spacing: 9) {
			Text(verbatim: "\(t(DesktopCopy.quotaOfficialResets)) · \(DesktopPresentationModelV1.clientDisplayLabel(client))")
				.font(.system(size: 12, weight: .semibold))
				.foregroundStyle(DesktopVisualTheme.muted)
				.frame(minHeight: MenuBarGeometry.line(15))
				.padding(.horizontal, 1)
			VStack(spacing: 6) {
				ForEach(credits, id: \.key) { row(CreditPresentation($0, now: now)) }
			}
		}
		.padding(EdgeInsets(top: 11, leading: 12, bottom: 12, trailing: 12))
		.frame(width: width, alignment: .leading)
		.padding(.leading, side == .right ? CreditsPlacement.arrowLength : 0)
		.padding(.trailing, side == .left ? CreditsPlacement.arrowLength : 0)
		.background(shape.fill(DesktopVisualTheme.background))
		.overlay(shape.inset(by: 0.5).stroke(DesktopVisualTheme.line, lineWidth: 1))
		.modifier(AcceptanceAppearance())
		.foregroundStyle(DesktopVisualTheme.text)
	}

	private func row(_ credit: CreditPresentation) -> some View {
		HStack(spacing: 10) {
			VStack(alignment: .leading, spacing: 2) {
				Text(verbatim: credit.title)
					.font(.system(size: 12, weight: credit.available ? .semibold : .medium))
					.foregroundStyle(credit.available ? DesktopVisualTheme.text : DesktopVisualTheme.dim)
					.frame(minHeight: MenuBarGeometry.line(15))
				if let granted = credit.granted {
					Text(verbatim: granted).font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim)
						.frame(minHeight: MenuBarGeometry.line(13))
				}
			}
			.lineLimit(1)
			.frame(maxWidth: .infinity, alignment: .leading)
			if let state = credit.state {
				Text(verbatim: state)
					.font(.system(size: 12, weight: credit.available ? .semibold : .medium))
					.monospacedDigit()
					.foregroundStyle(credit.expiresSoon ? DesktopVisualTheme.warning : credit.available ? DesktopVisualTheme.text : DesktopVisualTheme.dim)
					.fixedSize()
			}
		}
		.padding(.horizontal, 11)
		.padding(.vertical, 8)
		.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
		.overlay { RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(DesktopVisualTheme.lineSoft, lineWidth: 1) }
		.accessibilityElement(children: .ignore)
		.accessibilityLabel(credit.spoken)
	}
}

/// A rounded card with an arrow towards the panel.
private struct CreditsBubble: InsettableShape {
	let side: CreditsPlacement.Side
	let arrow: CGFloat
	var inset: CGFloat = 0

	func inset(by amount: CGFloat) -> Self {
		var copy = self
		copy.inset += amount
		return copy
	}

	func path(in rect: CGRect) -> Path {
		let length = CreditsPlacement.arrowLength
		var body = rect
		if side != .over { body.size.width -= length }
		if side == .right { body.origin.x += length }
		body = body.insetBy(dx: inset, dy: inset)
		let path = Path(roundedRect: body, cornerRadius: 14 - inset, style: .continuous)
		guard side != .over else { return path }
		let edge = side == .right ? body.minX : body.maxX
		let tip = edge + (side == .right ? -length : length)
		let inside = edge + (side == .right ? 1 : -1)
		var triangle = Path()
		triangle.move(to: CGPoint(x: inside, y: rect.minY + arrow - length - 1))
		triangle.addLine(to: CGPoint(x: edge, y: rect.minY + arrow - length))
		triangle.addLine(to: CGPoint(x: tip, y: rect.minY + arrow))
		triangle.addLine(to: CGPoint(x: edge, y: rect.minY + arrow + length))
		triangle.addLine(to: CGPoint(x: inside, y: rect.minY + arrow + length + 1))
		triangle.closeSubpath()
		return path.union(triangle)
	}
}
