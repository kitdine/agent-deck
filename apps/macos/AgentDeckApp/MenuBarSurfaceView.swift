import AgentDeckShared
import AppKit
import SwiftUI

enum DesktopVisualTheme {
	static let accent = adaptive(light: 0xB24A0B, dark: 0xF2650F)
	static let accentStrong = adaptive(light: 0xB24A0B, dark: 0xC4520C)
	static let info = adaptive(light: 0x2F67C4, dark: 0x3B82F6)
	static let good = adaptive(light: 0x237843, dark: 0x2FA15A)
	static let warning = adaptive(light: 0x74500E, dark: 0xD9971A)
	static let error = adaptive(light: 0xA53937, dark: 0xEF5350)
	static let series = [
		adaptive(light: 0x6F8FD6, dark: 0x6F8FD6),
		adaptive(light: 0xB07BE0, dark: 0xB07BE0),
		adaptive(light: 0x3FA08A, dark: 0x3FA08A),
		adaptive(light: 0xCF8B5C, dark: 0xCF8B5C),
	]
	/// From nothing to the busiest step of the rhythm charts.
	static let levels = [
		adaptive(light: 0xE9EEF5, dark: 0x182029),
		adaptive(light: 0xCFE0F7, dark: 0x16324F),
		adaptive(light: 0xA5C8F0, dark: 0x1B4C7D),
		adaptive(light: 0x6EA6E6, dark: 0x2268AD),
		adaptive(light: 0x3D84D8, dark: 0x3184D6),
		adaptive(light: 0x1C63BB, dark: 0x57A3F0),
	]
	static let background = adaptive(light: 0xF7F9FC, dark: 0x0B0E13)
	static let surface = adaptive(light: 0xFFFFFF, dark: 0x141922)
	static let surfaceRaised = adaptive(light: 0xF2F5F9, dark: 0x1A202A)
	static let surfaceEmphasis = adaptive(light: 0xE8EDF4, dark: 0x212936)
	static let line = adaptive(light: 0xDDE3EC, dark: 0x262E3A)
	static let lineSoft = adaptive(light: 0xE8EDF4, dark: 0x1E2530)
	static let text = adaptive(light: 0x10161F, dark: 0xE9EEF5)
	static let muted = adaptive(light: 0x5D6A7A, dark: 0x98A3B2)
	static let dim = adaptive(light: 0x676F7B, dark: 0x7F8995)

	private static func adaptive(light: UInt32, dark: UInt32) -> Color {
		Color(nsColor: NSColor(name: nil) { appearance in
			appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
				? color(dark)
				: color(light)
		})
	}

	private static func color(_ value: UInt32) -> NSColor {
		let red = CGFloat((value >> 16) & 0xFF) / 255
		let green = CGFloat((value >> 8) & 0xFF) / 255
		let blue = CGFloat(value & 0xFF) / 255
		return NSColor(
			srgbRed: red,
			green: green,
			blue: blue,
			alpha: 1
		)
	}
}

private struct DesktopCardStyle: ViewModifier {
	let padding: CGFloat

	func body(content: Content) -> some View {
		content
			.padding(padding)
			.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
			.overlay {
				RoundedRectangle(cornerRadius: 10, style: .continuous)
					.stroke(DesktopVisualTheme.lineSoft, lineWidth: 1)
			}
	}
}

private struct DesktopSelectedSegmentStyle: ViewModifier {
	let selected: Bool

	func body(content: Content) -> some View {
		content.background {
			if selected {
				RoundedRectangle(cornerRadius: 6, style: .continuous)
					.fill(DesktopVisualTheme.surface)
					.shadow(color: .black.opacity(0.28), radius: 1, y: 1)
			}
		}
	}
}

extension View {
	func desktopCard(padding: CGFloat = MenuBarGeometry.padding) -> some View {
		modifier(DesktopCardStyle(padding: padding))
	}

	func desktopSelectedSegment(_ selected: Bool) -> some View {
		modifier(DesktopSelectedSegmentStyle(selected: selected))
	}
}

/// Equal columns, except that a name wider than its share keeps its width and
/// the others divide what is left.
struct PanelTabLayout: Layout {
	var spacing: CGFloat = 0

	static func widths(minimums: [CGFloat], available: CGFloat) -> [CGFloat] {
		var fixed = Set<Int>()
		while fixed.count < minimums.count {
			let rest = available - fixed.reduce(0) { $0 + minimums[$1] }
			let share = rest / CGFloat(minimums.count - fixed.count)
			let over = minimums.indices.filter { !fixed.contains($0) && minimums[$0] > share }
			if over.isEmpty { return minimums.indices.map { fixed.contains($0) ? minimums[$0] : share } }
			fixed.formUnion(over)
		}
		let total = max(1, minimums.reduce(0, +))
		return minimums.map { $0 * available / total }
	}

	private func widths(_ subviews: Subviews, in total: CGFloat) -> [CGFloat] {
		Self.widths(minimums: subviews.map { $0.dimensions(in: .zero).width },
			available: total - spacing * CGFloat(max(0, subviews.count - 1)))
	}

	func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
		let total = proposal.replacingUnspecifiedDimensions().width
		let heights = zip(subviews, widths(subviews, in: total)).map { $0.sizeThatFits(ProposedViewSize(width: $1, height: nil)).height }
		return CGSize(width: total, height: heights.max() ?? 0)
	}

	func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
		var x = bounds.minX
		for (subview, width) in zip(subviews, widths(subviews, in: bounds.width)) {
			subview.place(at: CGPoint(x: x, y: bounds.minY), proposal: ProposedViewSize(width: width, height: bounds.height))
			x += width + spacing
		}
	}
}

enum MenuBarGeometry {
	static let defaultWidth: CGFloat = 420
	static let narrowWidth: CGFloat = 280
	static let maximumHeight: CGFloat = 760
	static let screenMargin: CGFloat = 72
	static let footerHeight: CGFloat = 38
	static let rowMinimumHeight: CGFloat = 28
	static let padding: CGFloat = 12
	static let withinRow: CGFloat = 4
	static let betweenRows: CGFloat = 8
	static let betweenSections: CGFloat = 16

	static var width: CGFloat {
		#if DEBUG
		if ProcessInfo.processInfo.environment["AGENTDECK_TEST_WIDTH"] == "280" {
			return narrowWidth
		}
		#endif
		return defaultWidth
	}

	/// Chinese glyphs stand taller than the Latin line around them.
	static func line(_ latin: CGFloat) -> CGFloat { QuotaIdentityPunctuation.isChinese ? latin + 2 : latin }

	static var isNarrow: Bool { width <= narrowWidth }

	static func height(visibleFrameHeight: CGFloat) -> CGFloat {
		max(0, min(maximumHeight, visibleFrameHeight - screenMargin))
	}

}

extension PanelTone {
	var color: Color {
		switch self {
		case let .series(index): DesktopVisualTheme.series[index % DesktopVisualTheme.series.count]
		case .good: DesktopVisualTheme.good
		case .info: DesktopVisualTheme.info
		case .warning: DesktopVisualTheme.warning
		}
	}
}

extension NoticeSeverity {
	var tint: Color {
		switch self {
		case .error: DesktopVisualTheme.error
		case .warning: DesktopVisualTheme.warning
		}
	}
}

/// What a rendering opens in advance; the App opens nothing.
struct PanelPreset {
	var hint: String?
	var listsAll = false
	var listsUnpriced = false
	/// Draws the hint's anchor as the keyboard would.
	var focused = false
	var sessionDetail: String?
	var sessionCopy: SessionCopyResult?
	var sessionFocus: String?
}

struct MenuBarSurfaceView: View {
	@Bindable var model: MenuBarViewModel
	var height: CGFloat = MenuBarGeometry.maximumHeight
	@Environment(\.accessibilityReduceMotion) private var reduceMotion
	@State private var hints: HintController
	@State private var scroll = PanelScroll()
	@State private var showsKeyboardFocus = false
	@FocusState private var providerEntryFocused: Bool
	private let preset: PanelPreset

	init(model: MenuBarViewModel, height: CGFloat = MenuBarGeometry.maximumHeight, preset: PanelPreset = PanelPreset(),
		hintController: HintController? = nil) {
		self.model = model
		self.height = height
		self.preset = preset
		_hints = State(initialValue: hintController ?? HintController(pinnedID: preset.hint, pinnedFocus: preset.focused))
	}

	var body: some View {
		let picker = model.providerPicker
		VStack(spacing: 0) {
			header
			if let history = model.historyPreparationText {
				Text(verbatim: history)
					.font(.system(size: 11))
					.monospacedDigit()
					.foregroundStyle(DesktopVisualTheme.muted)
					.lineSpacing(3)
					.fixedSize(horizontal: false, vertical: true)
					.frame(maxWidth: .infinity, alignment: .leading)
					.padding(.horizontal, MenuBarGeometry.padding)
					.padding(.top, 8)
					.accessibilityAddTraits(.updatesFrequently)
					.transition(.identity)
			}
			ZStack(alignment: .topLeading) {
				Group {
					if model.surface == .loadingSurface { loadingSurface }
					else { dataSurface }
				}
				.opacity(picker == nil ? 1 : 0)
				.allowsHitTesting(picker == nil)
				.accessibilityHidden(picker != nil)
				.disabled(picker != nil || model.switchPresentation.blocksSurface)

				if let picker {
					ProviderSwitchPickerView(model: picker, reasonCopy: model.reasonCopy,
						onChangeClient: model.selectProviderPickerClient, onBack: returnFromProviderPicker,
						onSelect: model.selectProviderTarget,
						onConfirm: { target in
							if model.pendingConfirmation == target { model.confirmSwitch() }
						}, onCancel: model.cancelConfirmation,
						onRetry: { target in
							if model.providerPicker?.operation.target == target { model.retrySwitch() }
						}, onDismiss: model.dismissSwitch)
						.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
						.background(DesktopVisualTheme.background)
				}
			}
		}
		.frame(width: MenuBarGeometry.width)
		.frame(height: height, alignment: .top)
		.environment(\.panelSize, CGSize(width: MenuBarGeometry.width, height: height))
		.hintSurface(hints) { fromKeyboard in
			if showsKeyboardFocus != fromKeyboard { showsKeyboardFocus = fromKeyboard }
		}
		.onChange(of: model.presentedPanel) { hints.hide() }
		.onChange(of: model.showsHealthDetail) { hints.hide() }
		.onChange(of: model.providerPickerClient) { hints.hide() }
		.onChange(of: picker?.operation) { _, operation in
			let announcement: String
			switch operation {
			case let .inFlight(target):
				announcement = t(DesktopCopy.pickerSwitchingTo, model.clientLabel(target.client), target.provider)
			case let .succeeded(target):
				announcement = t(DesktopCopy.switchSucceeded, model.clientLabel(target.client), target.provider)
			case let .failed(_, code): announcement = t(DesktopCopy.switchFailed, code)
			case .indeterminate: announcement = t(DesktopCopy.switchIndeterminate)
			case .idle, nil: return
			}
			NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested,
				userInfo: [.announcement: announcement, .priority: NSAccessibilityPriorityLevel.medium.rawValue])
		}
		.onReceive(NotificationCenter.default.publisher(for: NSPopover.didCloseNotification)) { _ in
			hints.hide()
			showsKeyboardFocus = false
		}
		.modifier(AcceptanceAppearance())
		.tint(DesktopVisualTheme.accent)
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
	}

	private var loadingSurface: some View {
		VStack(alignment: .leading, spacing: 0) {
			HStack(alignment: .firstTextBaseline, spacing: 8) {
				if reduceMotion {
					Image(systemName: "hourglass").accessibilityHidden(true)
				} else {
					ProgressView().controlSize(.small).frame(width: 17, height: 12)
				}
				Text(model.scanProgressStageText ?? t(DesktopCopy.loading))
					.fontWeight(.semibold)
					.accessibilityAddTraits(.updatesFrequently)
			}
			.font(.system(size: 12))
			.frame(minHeight: 18)
			if let counts = model.scanProgressCounts {
				VStack(alignment: .leading, spacing: 5) {
					ForEach(counts, id: \.label) { count in
						HStack(spacing: 8) {
							Text(count.label).foregroundStyle(DesktopVisualTheme.muted)
							Spacer(minLength: 0)
							Text(verbatim: count.value).fontWeight(.medium).monospacedDigit()
						}
						.frame(minHeight: MenuBarGeometry.line(13))
						.accessibilityElement(children: .combine)
					}
				}
				.padding(.top, 9)
			} else {
				Text(t(DesktopCopy.scanCountUnknown)).foregroundStyle(DesktopVisualTheme.muted).padding(.top, 6)
			}
			Text(t(DesktopCopy.scanInitial)).foregroundStyle(DesktopVisualTheme.muted).frame(minHeight: 16).padding(.top, 6)
		}
		.font(.system(size: 11))
		.lineSpacing(3)
		.fixedSize(horizontal: false, vertical: true)
		.padding(12)
		.frame(maxWidth: .infinity, alignment: .leading)
		.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
		.overlay { RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(DesktopVisualTheme.line, lineWidth: 1) }
		.padding(16)
		.frame(maxWidth: .infinity, maxHeight: .infinity)
		.accessibilityElement(children: .contain)
	}

	private var dataSurface: some View {
		VStack(spacing: 0) {
			if let notice = model.usageRoundNotice {
				usageRoundStatus(notice)
					.transition(.identity)
			}
			Group {
				clientTabs.padding(.top, 8)
				hero
				periodSwitcher.padding(.top, 6)
			}
			.padding(.horizontal, MenuBarGeometry.padding)
			.preference(key: SharedUsageContextPresencePreferenceKey.self, value: true)
			panelSwitcher
				.padding(.horizontal, MenuBarGeometry.padding)
				.padding(.top, 10)

			if model.showsHealthDetail {
				HealthDetailView(model: model)
			} else {
				content
			}

			FooterView(model: model)
		}
		.background(DesktopVisualTheme.background)
		.perfDataFrame(model.perfDataFrame)
	}

	private func usageRoundStatus(_ notice: DesktopCopy.UsageRoundNotice) -> some View {
		VStack(alignment: .leading, spacing: 8) {
			if MenuBarGeometry.isNarrow, let freshness = model.freshnessText {
				Text(verbatim: freshness)
					.font(.system(size: 11))
					.foregroundStyle(DesktopVisualTheme.dim)
			}
			if let failure = model.pinnedRefreshFailure {
				NoticeRow(text: failure, severity: .error)
			}
			HStack(alignment: .top, spacing: 7) {
				Image(systemName: "info.circle")
					.font(.system(size: 16, weight: .semibold))
					.frame(width: 16, height: 16)
					.padding(.top, 1)
					.accessibilityHidden(true)
				VStack(alignment: .leading, spacing: 0) {
					Text(verbatim: notice.scope)
					Text(verbatim: notice.result)
						.font(.system(size: 12, weight: .semibold))
						.monospacedDigit()
						.foregroundStyle(DesktopVisualTheme.text)
						.padding(.top, 2)
					if let detail = notice.detail {
						Text(verbatim: detail).padding(.top, 3)
					}
				}
				.frame(maxWidth: .infinity, alignment: .leading)
			}
			.font(.system(size: 11))
			.foregroundStyle(DesktopVisualTheme.muted)
			.lineSpacing(3)
			.padding(.horizontal, 10)
			.padding(.vertical, 8)
			.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
			.accessibilityElement(children: .combine)
		}
		.fixedSize(horizontal: false, vertical: true)
		.padding(.horizontal, MenuBarGeometry.padding)
		.padding(.top, 8)
	}

	private var header: some View {
		let narrow = MenuBarGeometry.isNarrow
		return HStack(spacing: narrow ? 4 : 8) {
			// The name goes whole or not at all, never as an ellipsis.
			ViewThatFits(in: .horizontal) {
				HStack(spacing: narrow ? 4 : 8) {
					brandIcon
					Text(t(DesktopCopy.appName))
						.font(.system(size: narrow ? 13 : 15, weight: .semibold))
						.tracking(-0.15)
						.lineLimit(1)
				}
				// The name is not drawn, but the header still says it.
				brandIcon
					.accessibilityElement(children: .ignore)
					.accessibilityLabel(t(DesktopCopy.appName))
					.accessibilityAddTraits(.isImage)
			}
			Spacer(minLength: 0)
			// The trailing group takes its width first: an even split cut the
			// data's age short beside Retry while space stood empty, and the age
			// of what is still on screen matters more than the name.
			HStack(spacing: narrow ? 4 : 8) {
				if !narrow, let freshnessText = model.freshnessText {
					Text(freshnessText)
						.font(.system(size: 11))
						.foregroundStyle(DesktopVisualTheme.dim)
						.lineLimit(1)
				}
				providerEntry
				// Kept while the first read runs: Retry returns to the same control.
				StableRefreshControl(model: model, reduceMotion: reduceMotion)
					.opacity(model.surface == .loadingSurface ? 0 : 1)
					.accessibilityHidden(model.surface == .loadingSurface)
			}
			.layoutPriority(1)
		}
		.padding(.horizontal, narrow ? 9 : 12)
		.frame(height: 46)
		.accessibilityValue(model.qualifierSummary ?? "")
		.onChange(of: model.completedRefreshGeneration) {
			guard let announcement = model.takeRefreshAnnouncement() else { return }
			NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested,
				userInfo: [.announcement: announcement, .priority: NSAccessibilityPriorityLevel.low.rawValue])
		}
		.overlay(alignment: .bottom) {
			if model.surface == .dataSurface, model.showsScanLine {
				scanLine
			} else {
				Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1)
			}
		}
		.zIndex(1)
	}

	private var providerEntry: some View {
		let open = model.providerPickerClient != nil
		let enabled = model.canToggleProviderPicker
		return Button(action: toggleProviderPicker) {
			Label(t(DesktopCopy.pickerEntry), systemImage: "arrow.left.arrow.right")
				.font(.system(size: 11, weight: .semibold))
				.padding(.horizontal, 7)
				.frame(minHeight: MenuBarGeometry.rowMinimumHeight)
				.contentShape(Rectangle())
		}
		.buttonStyle(.plain)
		.fixedSize()
		.background(open ? DesktopVisualTheme.surfaceEmphasis : DesktopVisualTheme.surfaceRaised,
			in: RoundedRectangle(cornerRadius: 6))
		.focusable(enabled)
		.focusEffectDisabled()
		.focused($providerEntryFocused)
		.onKeyPress(keys: [.return, .space]) { _ in
			guard enabled else { return .ignored }
			toggleProviderPicker()
			return .handled
		}
		.overlay { if providerEntryFocused { FocusOutline() } }
		.disabled(!enabled)
		.accessibilityIdentifier("provider-picker.entry")
		.accessibilityLabel(t(DesktopCopy.switchMenuTitle))
		.accessibilityValue(open ? t(DesktopCopy.pickerExpanded) : t(DesktopCopy.pickerCollapsed))
		.help(model.snapshot == nil ? model.switchingUnavailableText : t(DesktopCopy.switchMenuTitle))
	}

	private func toggleProviderPicker() {
		if model.providerPickerClient == nil { model.showProviderPicker() }
		else { returnFromProviderPicker() }
	}

	private func returnFromProviderPicker() {
		model.hideProviderPicker()
		if model.providerPickerClient == nil { providerEntryFocused = true }
	}

	/// The pointer area is taller than the line it explains.
	private var scanLine: some View {
		ZStack(alignment: .leading) {
			Rectangle().fill(DesktopVisualTheme.lineSoft)
			GeometryReader { geometry in
				UnevenRoundedRectangle(bottomTrailingRadius: 2, topTrailingRadius: 2)
					.fill(DesktopVisualTheme.info)
					.frame(width: geometry.size.width * model.scanProgressFraction)
			}
		}
		.frame(height: 2)
		.padding(.vertical, 3)
		.contentShape(Rectangle())
		.accessibilityElement(children: .ignore)
		.accessibilityLabel(t(DesktopCopy.scanRefreshProgress))
		.accessibilityAddTraits(.updatesFrequently)
		.hint("scan", model.scanProgressHint)
		.padding(.bottom, -3)
	}

	/// Loaded once: a new NSImage on every evaluation made each frame read and
	/// decode the PNG again.
	private static let brandImage: NSImage? = Bundle.main.url(forResource: "AgentDeckMark", withExtension: "png")
		.flatMap { NSImage(contentsOf: $0) }

	@ViewBuilder
	private var brandIcon: some View {
		if let image = Self.brandImage {
			Image(nsImage: image)
				.resizable()
				.interpolation(.high)
				.frame(width: 22, height: 22)
				.accessibilityHidden(true)
		} else {
			Image(systemName: "app.dashed")
				.frame(width: 22, height: 22)
				.accessibilityHidden(true)
		}
	}

	private var clientTabs: some View {
		MenuBarClientFilters(options: model.clientTabs, selectedID: model.selectedClient, select: model.selectClient)
		.disabled(model.switchPresentation.blocksSurface)
	}

	private var hero: some View {
		let hero = model.hero
		let narrow = MenuBarGeometry.isNarrow
		return HStack(alignment: .bottom, spacing: narrow ? 6 : 10) {
			VStack(alignment: .leading, spacing: 4) {
				Text(verbatim: hero.scopeLine)
					.font(.system(size: 11))
					.foregroundStyle(DesktopVisualTheme.dim)
					.lineLimit(1)
				HStack(spacing: 4) {
					Text(verbatim: hero.amount.text)
						.font(.system(size: narrow ? 25 : 30, weight: .semibold))
						.tracking(narrow ? -0.5 : -0.6)
						.monospacedDigit()
						.foregroundStyle(DesktopVisualTheme.accent)
						.lineLimit(1)
						.minimumScaleFactor(0.6)
						.fixedSize(horizontal: false, vertical: true)
						.frame(height: narrow ? 25 : 30)
					if !hero.hint.isEmpty {
						HintIconButton(id: "money", label: t(DesktopCopy.moneyAbout), lines: hero.hint, titled: true) {
							model.showsHealthDetail = false
							model.selectPanel(.attribution)
						}
						// The target reaches into the gap beside the counts.
						.padding(.trailing, -6)
					}
				}
				.frame(minHeight: narrow ? 25 : 30)
			}
			.layoutPriority(1)
			Spacer(minLength: 0)
			VStack(alignment: .trailing, spacing: 4) {
				HStack(alignment: .firstTextBaseline, spacing: 4) {
					Text(verbatim: hero.tokens).font(.system(size: 15, weight: .medium)).monospacedDigit()
					Text(t(DesktopCopy.heroToken)).font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.dim)
				}
				.fixedSize()
				Text(verbatim: Self.unbroken(hero.counts))
					.font(.system(size: 11))
					.foregroundStyle(DesktopVisualTheme.dim)
					.multilineTextAlignment(.trailing)
					.fixedSize(horizontal: false, vertical: true)
			}
			.accessibilityElement(children: .combine)
		}
		.padding(.horizontal, 2)
		.padding(.top, 11)
		.padding(.bottom, 9)
		.frame(maxWidth: .infinity, alignment: .leading)
	}

	/// Lines break between the counts, never inside one.
	private static func unbroken(_ counts: [String]) -> String {
		guard counts.count > 1 else { return counts.first ?? "" }
		return counts.enumerated().map { index, count in
			let words = count.replacingOccurrences(of: " ", with: "\u{00A0}").map(String.init).joined(separator: "\u{2060}")
			return index < counts.count - 1 ? words + "\u{00A0}·" : words
		}.joined(separator: " ")
	}

	private var periodSwitcher: some View {
		HStack(spacing: 2) {
			ForEach(model.periodOptions) { option in
				let selected = model.selectedPeriod == option.id
				Button {
					model.selectPeriod(option.id)
				} label: {
					Text(option.label)
						.font(.system(size: 12))
						.frame(maxWidth: .infinity, minHeight: 26)
						.contentShape(Rectangle())
				}
				.buttonStyle(.plain)
				.foregroundStyle(selected ? DesktopVisualTheme.text : DesktopVisualTheme.muted)
				.desktopSelectedSegment(selected)
				.accessibilityAddTraits(selected ? [.isSelected, .isButton] : .isButton)
			}
		}
		.padding(2)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
		.disabled(model.switchPresentation.blocksSurface)
		.accessibilityElement(children: .contain)
		.accessibilityLabel(t(DesktopCopy.periodFilter))
	}

	/// An icon and a name per panel, only the icon when narrow, and no value:
	/// the headline number already sits directly above it.
	private var panelSwitcher: some View {
		PanelTabLayout(spacing: 2) {
			ForEach(model.panelTabs) { tab in
				let selected = model.presentedPanel == tab.id
				Button {
					model.selectPanel(tab.id)
				} label: {
					HStack(spacing: 4) {
						Image(systemName: selected ? tab.selectedSymbol : tab.symbol)
							.resizable()
							.scaledToFit()
							.frame(width: 14, height: 12)
							.foregroundStyle(selected ? DesktopVisualTheme.accent : DesktopVisualTheme.muted)
							// SwiftUI gives a `checkmark…` symbol the selected trait, and
							// the button merges it: only `selected` below may set it.
							.accessibilityRemoveTraits(.isSelected)
						if !MenuBarGeometry.isNarrow {
							Text(tab.title)
								.font(.system(size: 11))
								.lineLimit(1)
								.fixedSize()
								.foregroundStyle(selected ? DesktopVisualTheme.text : DesktopVisualTheme.muted)
						}
						if tab.marked {
							Circle().fill(DesktopVisualTheme.warning).frame(width: 5, height: 5)
						}
					}
					.padding(.horizontal, 6)
					.frame(maxWidth: .infinity, minHeight: 30)
					.contentShape(Rectangle())
				}
				.buttonStyle(.plain)
				.desktopSelectedSegment(selected)
				.accessibilityLabel(tab.accessibilityLabel)
				.accessibilityAddTraits(selected ? [.isSelected, .isButton] : .isButton)
			}
		}
		.padding(2)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
		.disabled(model.switchPresentation.blocksSurface)
	}

	private var content: some View {
		ScrollView(.vertical) {
			VStack(alignment: .leading, spacing: 0) {
				NoticeStripView(model: model)
				if model.surface == .errorSurface {
					PanelMessage(text: model.errorBodyCopy ?? t(DesktopCopy.heroUnavailable), symbol: "exclamationmark.circle")
				} else if model.hasSchemaSignal {
					DomainMissingCard(title: t(DesktopCopy.schemaSignalSectionUnavailable), label: model.presentedPanel.title)
				} else if model.usageUnreadable, ![.quota, .sessions].contains(model.presentedPanel) {
					PanelMessage(text: t(DesktopCopy.heroUnavailable), symbol: "exclamationmark.circle")
				} else if (model.presentedPanel != .sessions && model.panelIsPreparingHistory(model.presentedPanel))
					|| (model.presentedPanel != .quota && !model.isPeriodAvailable(model.selectedPeriod)) {
					PanelMessage(text: t(DesktopCopy.panelPreparing))
				} else {
					panel
				}
				if model.surface == .dataSurface, !model.hasSchemaSignal, model.rhythmBlock.available {
					RhythmBlockView(block: model.rhythmBlock, expansion: sectionExpansion)
						.padding(.top, 14)
				}
			}
			.padding(.horizontal, MenuBarGeometry.padding)
			.padding(.top, 10)
			.padding(.bottom, 14)
			.frame(maxWidth: .infinity, alignment: .leading)
			.coordinateSpace(name: PanelScroll.space)
		}
		.scrollPosition($scroll.position)
		.onScrollGeometryChange(for: CGRect.self) { $0.visibleRect } action: { previous, visible in
			if previous.origin != visible.origin, hints.pinnedID == nil { hints.hide() }
			scroll.offset = visible.minY
			scroll.viewport = visible.height
		}
		.environment(\.panelScroll, scroll)
		.frame(maxHeight: .infinity)
		.scrollIndicators(.hidden)
	}

	@ViewBuilder
	private var panel: some View {
		switch model.presentedPanel {
		case .quota:
			QuotaPanelView(clients: model.quotaClients, clock: { model.currentDate })
		case .usage:
			UsagePanelView(panel: model.usagePanel)
		case .breakdown:
			BreakdownPanelView(panel: model.breakdownPanel, showsAllModels: preset.listsAll)
		case .attribution:
			AttributionPanelView(panel: model.attributionPanel, showsAllModels: preset.listsAll, showsAllUnpriced: preset.listsUnpriced)
		case .sessions:
			SessionsPanelView(panel: model.sessionsPanel, initialDetailID: preset.sessionDetail, initialCopy: preset.sessionCopy,
				outlinedID: preset.sessionFocus,
				showsKeyboardFocus: showsKeyboardFocus,
				showsAllProjects: preset.listsAll, actions: SessionScopeActions(
				synchronizationKey: model.sessionScopeSynchronizationKey,
				requestedSelectionKey: model.sessionScopeRequestedSelectionKey,
				synchronize: { await model.synchronizeSessionScope() },
				choose: { model.chooseSessionScope($0) },
				retry: { await model.retrySessionScope() }
			))
		}
	}

	private func sectionExpansion(_ id: String) -> Binding<Bool> {
		Binding(
			get: { model.sectionIsExpanded(id) },
			set: { model.setSection(id, expanded: $0) }
		)
	}
}

/// Native segmented pickers impose their label width on the entire header.
/// Keep each client above its subtotal in equal columns.
struct MenuBarClientFilters: View {
	let options: [FilterOption]
	let selectedID: String
	let select: (String) -> Void
	@Environment(\.isEnabled) private var isEnabled
	@FocusState private var focusedID: String?

	var body: some View {
		ViewThatFits(in: .horizontal) {
			row(options)
			VStack(spacing: 2) {
				row(Array(options.prefix(2)))
				row(Array(options.dropFirst(2)))
			}
		}
		.fixedSize(horizontal: false, vertical: true)
		.padding(2)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
		.coordinateSpace(name: "menubar.clientFilters")
		.accessibilityElement(children: .contain)
		.accessibilityLabel(t(DesktopCopy.clientFilter))
		.onMoveCommand { direction in
			guard isEnabled, let focusedID, let index = options.firstIndex(where: { $0.id == focusedID }) else { return }
			let offset: Int
			switch direction {
			case .left: offset = -1
			case .right: offset = 1
			default: return
			}
			let next = min(options.count - 1, max(0, index + offset))
			self.focusedID = options[next].id
			select(options[next].id)
		}
		.onKeyPress(.return) {
			guard isEnabled, let focusedID else { return .ignored }
			select(focusedID)
			return .handled
		}
	}

	private func row(_ filters: [FilterOption]) -> some View {
		HStack(spacing: 2) {
			ForEach(filters) { option in
				Button {
					select(option.id)
				} label: {
					let selected = option.id == selectedID
					VStack(spacing: 1) {
						Text(verbatim: option.label)
							.font(.system(size: 11))
							.foregroundStyle(selected ? Color.white : DesktopVisualTheme.dim)
							.fixedSize(horizontal: true, vertical: false)
						if let value = option.value {
							Text(verbatim: value)
								.font(.system(size: 12, weight: .semibold))
								.monospacedDigit()
								.foregroundStyle(selected ? Color.white : DesktopVisualTheme.text)
								.minimumScaleFactor(0.7)
						}
					}
					.lineLimit(1)
					.padding(.horizontal, 2)
					.frame(minWidth: 58, idealWidth: 58, maxWidth: .infinity, minHeight: 38)
					.contentShape(Rectangle())
				}
				.buttonStyle(.plain)
				.background(option.id == selectedID ? DesktopVisualTheme.accentStrong : .clear,
					in: RoundedRectangle(cornerRadius: 6, style: .continuous))
				.focused($focusedID, equals: option.id)
				.overlay {
					if focusedID == option.id {
						RoundedRectangle(cornerRadius: 6, style: .continuous)
							.strokeBorder(DesktopVisualTheme.info, lineWidth: 2)
					}
				}
				.accessibilityLabel(option.label)
				.accessibilityValue(option.value ?? "")
				.accessibilityAddTraits(option.id == selectedID ? [.isSelected] : [])
				.modifier(ClientFilterFrameProbe(id: option.id))
			}
		}
	}
}

struct ClientFilterFramesPreferenceKey: PreferenceKey {
	static let defaultValue: [String: CGRect] = [:]
	static func reduce(value: inout [String: CGRect], nextValue: () -> [String: CGRect]) {
		value.merge(nextValue(), uniquingKeysWith: { _, newer in newer })
	}
}

private struct ClientFilterFrameProbe: ViewModifier {
	let id: String
	func body(content: Content) -> some View {
		#if DEBUG
		content.background {
			GeometryReader { proxy in
				Color.clear.preference(key: ClientFilterFramesPreferenceKey.self,
					value: [id: proxy.frame(in: .named("menubar.clientFilters"))])
			}
		}
		#else
		content
		#endif
	}
}

struct RefreshControlIdentityPreferenceKey: PreferenceKey {
	static let defaultValue: UUID? = nil
	static func reduce(value: inout UUID?, nextValue: () -> UUID?) {
		value = value ?? nextValue()
	}
}

struct SharedUsageContextPresencePreferenceKey: PreferenceKey {
	static let defaultValue = false
	static func reduce(value: inout Bool, nextValue: () -> Bool) {
		value = value || nextValue()
	}
}

private struct StableRefreshControl: View {
	@Bindable var model: MenuBarViewModel
	let reduceMotion: Bool
	@State private var identity = UUID()

	var body: some View {
		StableRefreshButtonRepresentable(
			model: model,
			reduceMotion: reduceMotion,
			identity: identity
		)
		.frame(minWidth: MenuBarGeometry.rowMinimumHeight, minHeight: MenuBarGeometry.rowMinimumHeight)
		.fixedSize(horizontal: true, vertical: true)
		.padding(.horizontal, model.refreshActionState == .failed && !MenuBarGeometry.isNarrow ? 6 : 0)
		.preference(key: RefreshControlIdentityPreferenceKey.self, value: identity)
	}
}

private struct StableRefreshButtonRepresentable: NSViewRepresentable {
	@Bindable var model: MenuBarViewModel
	let reduceMotion: Bool
	let identity: UUID

	func makeCoordinator() -> Coordinator { Coordinator(model: model) }

	func makeNSView(context: Context) -> StableRefreshNSButton {
		let button = StableRefreshNSButton(title: "", target: context.coordinator, action: #selector(Coordinator.activate))
		button.identifier = NSUserInterfaceItemIdentifier("menubar.refresh.\(identity.uuidString)")
		button.bezelStyle = .inline
		button.isBordered = false
		button.focusRingType = .default
		button.explicitActivation = { [weak coordinator = context.coordinator] in
			coordinator?.model.refreshFromButton()
		}
		return button
	}

	func updateNSView(_ button: StableRefreshNSButton, context: Context) {
		context.coordinator.model = model
		button.toolTip = t(DesktopCopy.manualRefreshHelp)
		let enabled = !model.switchPresentation.blocksSurface && !model.isRefreshing
		context.coordinator.updateEnabled(enabled, on: button)
		button.update(
			title: model.refreshActionState == .failed && !MenuBarGeometry.isNarrow ? t(DesktopCopy.retry) : "",
			symbol: model.refreshActionSymbol,
			failed: model.refreshActionState == .failed,
			running: model.isRefreshing,
			reduceMotion: reduceMotion,
			accessibilityLabel: model.refreshActionAccessibilityLabel,
			accessibilityValue: model.isRefreshing ? model.scanProgressStageText ?? t(DesktopCopy.loading) : ""
		)
	}

	@MainActor
	final class Coordinator: NSObject {
		var model: MenuBarViewModel
		private var wantsEnabled = true
		private var restoreFocusWhenEnabled = false
		init(model: MenuBarViewModel) { self.model = model }

		func updateEnabled(_ enabled: Bool, on button: StableRefreshNSButton) {
			wantsEnabled = enabled
			guard button.isEnabled != enabled else { return }
			// Disabling a focused AppKit control recomputes the key-view loop.
			// Do it after SwiftUI finishes updating the view graph it consults.
			DispatchQueue.main.async { [weak self, weak button] in
				guard let self, let button, self.wantsEnabled == enabled, button.isEnabled != enabled else { return }
				if !enabled {
					self.restoreFocusWhenEnabled = button.window?.firstResponder === button
				}
				button.isEnabled = enabled
				if enabled, self.restoreFocusWhenEnabled {
					self.restoreFocusWhenEnabled = false
					button.window?.makeFirstResponder(button)
				}
			}
		}

		@objc func activate(_ sender: StableRefreshNSButton) {
			let pointer = sender.consumePointerActivation()
			guard !model.switchPresentation.blocksSurface, !model.isRefreshing else { return }
			if pointer { model.refreshFromButton() }
			else { model.refresh() }
		}
	}
}

private final class StableRefreshNSButton: NSButton {
	private let spinner = NSProgressIndicator()
	private var pointerActivation = false
	var explicitActivation: (() -> Void)?

	override func mouseDown(with event: NSEvent) {
		pointerActivation = isEnabled && event.type == .leftMouseDown
		defer { pointerActivation = false }
		super.mouseDown(with: event)
	}

	func consumePointerActivation() -> Bool {
		let activation = pointerActivation
		pointerActivation = false
		return activation
	}

	override func accessibilityPerformPress() -> Bool {
		guard isEnabled, let explicitActivation else { return false }
		explicitActivation()
		return true
	}

	/// A symbol-only title otherwise makes the frame taller than its layout.
	override var alignmentRectInsets: NSEdgeInsets { NSEdgeInsetsZero }

	override init(frame frameRect: NSRect) {
		super.init(frame: frameRect)
		configureSpinner()
	}

	required init?(coder: NSCoder) {
		super.init(coder: coder)
		configureSpinner()
	}

	private func configureSpinner() {
		spinner.style = .spinning
		spinner.controlSize = .small
		spinner.isDisplayedWhenStopped = false
		addSubview(spinner)
	}

	override func layout() {
		super.layout()
		spinner.frame = NSRect(x: (bounds.width - 14) / 2, y: (bounds.height - 14) / 2, width: 14, height: 14)
	}

	func update(
		title: String,
		symbol: String,
		failed: Bool,
		running: Bool,
		reduceMotion: Bool,
		accessibilityLabel: String,
		accessibilityValue: String
	) {
		let tint = NSColor(failed ? DesktopVisualTheme.error : DesktopVisualTheme.muted)
		contentTintColor = tint
		attributedTitle = NSAttributedString(string: title.isEmpty ? "" : " " + title,
			attributes: [.font: NSFont.systemFont(ofSize: 12), .foregroundColor: tint])
		setAccessibilityLabel(accessibilityLabel)
		setAccessibilityValue(accessibilityValue)
		if running, !reduceMotion {
			image = nil
			spinner.startAnimation(nil)
		} else {
			spinner.stopAnimation(nil)
			image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)?
				.withSymbolConfiguration(.init(pointSize: 12, weight: .regular))
		}
		imagePosition = title.isEmpty ? .imageOnly : .imageLeading
		invalidateIntrinsicContentSize()
	}
}

/// The acceptance harness pins the appearance so the manual contrast and
/// appearance checks address one state at a time. It is inert in release.
struct AcceptanceAppearance: ViewModifier {
	@ViewBuilder
	func body(content: Content) -> some View {
		#if DEBUG
		let appearance = ProcessInfo.processInfo.environment["AGENTDECK_TEST_APPEARANCE"]
		let scheme: ColorScheme? = appearance == "light" ? .light : appearance == "dark" ? .dark : nil
		content.preferredColorScheme(scheme)
		#else
		content
		#endif
	}
}

struct NoticeStripView: View {
	@Bindable var model: MenuBarViewModel

	var body: some View {
		let notices = model.notices
		if !notices.isEmpty {
			VStack(alignment: .leading, spacing: 6) {
				ForEach(notices) { notice in
					if notice.opensHealthDetail {
						Button {
							model.showsHealthDetail = true
						} label: {
							NoticeRow(text: notice.text, severity: notice.severity, opens: true)
						}
						.buttonStyle(.plain)
						.accessibilityHint(t(DesktopCopy.healthTitle))
					} else {
						NoticeRow(text: notice.text, severity: notice.severity)
					}
				}
			}
			.padding(.bottom, 8)
			.frame(maxWidth: .infinity, alignment: .leading)
		}
	}
}

struct NoticeRow<Action: View>: View {
	let text: String
	let severity: NoticeSeverity
	var opens = false
	@ViewBuilder let action: Action

	var body: some View {
		HStack(spacing: 7) {
			Image(systemName: opens ? "exclamationmark.triangle.fill" : "exclamationmark.circle.fill")
				.font(.system(size: 11))
				.accessibilityHidden(true)
			Text(verbatim: text)
				.fixedSize(horizontal: false, vertical: true)
				.frame(maxWidth: .infinity, alignment: .leading)
			action
			if opens {
				Image(systemName: "chevron.right").font(.system(size: 9, weight: .medium)).accessibilityHidden(true)
			}
		}
		.font(.system(size: 11))
		.foregroundStyle(severity.tint)
		.padding(.horizontal, 10)
		.padding(.vertical, 4)
		.frame(maxWidth: .infinity, minHeight: 32, alignment: .leading)
		.background(severity.tint.opacity(0.12), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
		.overlay { RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(severity.tint.opacity(0.32), lineWidth: 1) }
		.contentShape(Rectangle())
		.accessibilityElement(children: .contain)
	}
}

extension NoticeRow where Action == EmptyView {
	init(text: String, severity: NoticeSeverity, opens: Bool = false) {
		self.init(text: text, severity: severity, opens: opens) { EmptyView() }
	}
}

struct HealthDetailView: View {
	@Bindable var model: MenuBarViewModel

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			HStack {
				Button {
					model.showsHealthDetail = false
				} label: {
					Label(t(DesktopCopy.healthBack), systemImage: "chevron.left")
						.font(.system(size: 12))
						.foregroundStyle(DesktopVisualTheme.info)
				}
				.buttonStyle(.borderless)
				.keyboardShortcut(.cancelAction)
				Spacer()
				// The prototype's `HealthDetail` title: the warning icon only while
				// some check does not pass.
				HStack(spacing: 6) {
					if model.healthDetail.hasProblem {
						Image(systemName: "exclamationmark.triangle.fill")
							.foregroundStyle(DesktopVisualTheme.warning)
							.accessibilityHidden(true)
					}
					Text(t(DesktopCopy.healthTitle)).font(.system(size: 13, weight: .semibold))
				}
			}
			.padding(.horizontal, MenuBarGeometry.padding)
			.padding(.vertical, MenuBarGeometry.betweenRows)
			.frame(minHeight: MenuBarGeometry.rowMinimumHeight)

				ScrollView(.vertical) {
					VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
						HealthCheckListView(model: model)
							.frame(maxWidth: .infinity, alignment: .leading)
							.desktopCard()
						ForEach(model.healthDetail.notes, id: \.self) { note in
							Label(note, systemImage: NoticeSeverity.warning.symbol)
								.font(.caption)
								.foregroundStyle(DesktopVisualTheme.warning)
								.fixedSize(horizontal: false, vertical: true)
						}
					Text(model.healthDetail.source)
						.font(.system(size: 11))
						.lineSpacing(HealthRowMetrics.proseLineSpacing)
						.foregroundStyle(DesktopVisualTheme.dim)
						.fixedSize(horizontal: false, vertical: true)
						.padding(.horizontal, 2)
				}
				.padding(MenuBarGeometry.padding)
				.frame(maxWidth: .infinity, alignment: .leading)
				}
				.frame(maxHeight: .infinity)
				.scrollIndicators(.hidden)
			}
		.frame(maxHeight: .infinity)
	}
}

/// The prototype's health `.list-row` geometry.
private enum HealthRowMetrics {
	static let minimumHeight: CGFloat = 32
	/// The centered 32 pt header sets the space below the preceding rule.
	/// The first detail line starts directly after the header's bottom inset.
	static let disclosureContentSpacing: CGFloat = 0
	static let detailIndent: CGFloat = 12
	static let detailSpacing: CGFloat = 4
	static let detailBottom: CGFloat = 6
	/// `.health-copy-action { margin-top: 7px }`, less the detail spacing.
	static let actionTop: CGFloat = 3
	static let proseLineSpacing: CGFloat = 2
}

extension View {
	/// The 1 pt `--line-soft` rule between health rows.
	func healthRowSeparator(_ shown: Bool = true, edge: VerticalEdge = .bottom) -> some View {
		padding(edge == .top ? .top : .bottom, shown ? 1 : 0)
			.overlay(alignment: edge == .top ? .top : .bottom) {
				if shown {
					Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1).accessibilityHidden(true)
				}
			}
	}
}

/// The health page's disclosures: the whole row is a plain button, the content
/// follows below. Only the folded-checks row draws a chevron. Built as a style of the system
/// `DisclosureGroup` (not a button wrapped in an accessibility representation)
/// so VoiceOver gets one `AXDisclosureTriangle` that carries `AXPress`.
private struct HealthDisclosureStyle: DisclosureGroupStyle {
	let contentSpacing: CGFloat
	let showsChevron: Bool

	func makeBody(configuration: Configuration) -> some View {
		VStack(alignment: .leading, spacing: contentSpacing) {
			Button {
				configuration.isExpanded.toggle()
			} label: {
				HStack(spacing: MenuBarGeometry.betweenRows) {
					configuration.label
					if showsChevron {
						Image(systemName: configuration.isExpanded ? "chevron.down" : "chevron.right")
							.font(.system(size: 9))
							.foregroundStyle(DesktopVisualTheme.dim)
							.accessibilityHidden(true)
					}
				}
				.frame(maxWidth: .infinity, minHeight: HealthRowMetrics.minimumHeight)
				.contentShape(Rectangle())
			}
			.buttonStyle(.plain)
			if configuration.isExpanded { configuration.content }
		}
	}
}

/// Checks needing attention or explanation, then the rest behind one folded row.
struct HealthCheckListView: View {
	let model: MenuBarViewModel
	@State private var showsPassed = false

	var body: some View {
		let (visible, passed) = model.healthDetail.listSections
		VStack(alignment: .leading, spacing: 0) {
			ForEach(visible) { row in
				HealthCheckRowView(row: row, model: model, initiallyExpanded: row.opensInHealthList)
					.healthRowSeparator(row.id != visible.last?.id || !passed.isEmpty)
			}
			if !passed.isEmpty {
				// A native disclosure, not a button standing in for one: the system
				// then exposes a single `AXDisclosureTriangle` that takes `AXPress`.
				DisclosureGroup(isExpanded: $showsPassed) {
					VStack(alignment: .leading, spacing: 0) {
						ForEach(passed) { row in
							HealthCheckRowView(row: row, model: model, initiallyExpanded: false)
								.healthRowSeparator(row.id != passed.last?.id)
						}
					}
					.healthRowSeparator(edge: .top)
				} label: {
					HStack(spacing: MenuBarGeometry.betweenRows) {
						Text(t(passed.count == 1 ? DesktopCopy.healthPassedOne : DesktopCopy.healthPassed, Int64(passed.count)))
							.font(.system(size: 12))
							.foregroundStyle(DesktopVisualTheme.muted)
						Spacer()
					}
				}
				.disclosureGroupStyle(HealthDisclosureStyle(contentSpacing: 0, showsChevron: true))
			}
		}
		.transaction { $0.animation = nil }
	}
}

struct HealthCheckRowView: View {
	let row: HealthCheckRow
	var model: MenuBarViewModel? = nil
	@State private var isExpanded: Bool

	init(row: HealthCheckRow, model: MenuBarViewModel? = nil, initiallyExpanded: Bool = true) {
		self.row = row
		self.model = model
		_isExpanded = State(initialValue: initiallyExpanded)
	}

	var body: some View {
		if row.hasDisclosure {
			DisclosureGroup(isExpanded: $isExpanded) {
				VStack(alignment: .leading, spacing: HealthRowMetrics.detailSpacing) {
					if let reason = row.reasonLabel { proseRow(reason) }
					if let cause = row.cause { proseRow(cause) }
					if let failure = row.failure { proseRow(failure) }
					if let recovery = row.recoveryProse { proseRow(recovery) }
					if let effect = row.effect { proseRow(effect) }
					if let content = row.actionContent, let label = row.actionLabel {
						actionRow(content: content, label: label).padding(.top, HealthRowMetrics.actionTop)
					}
					if let command = row.recovery, !command.isEmpty {
						recoveryRow(command).padding(.top, HealthRowMetrics.actionTop)
					}
				}
				.padding(.leading, HealthRowMetrics.detailIndent)
				.padding(.bottom, HealthRowMetrics.detailBottom)
			} label: {
				statusRow.accessibilityLabel(row.accessibilityText(expanded: isExpanded))
			}
			.disclosureGroupStyle(HealthDisclosureStyle(contentSpacing: HealthRowMetrics.disclosureContentSpacing, showsChevron: false))
			.transaction { $0.animation = nil }
		} else {
			statusRow
		}
	}

	/// The status word carries the state: its text for every reader, its tone
	/// (the prototype's `tone-text-*`) for sight.
	private var statusRow: some View {
		HStack {
			Text(row.name).font(.system(size: 12, weight: .medium))
			// A number the row's own prose states is not repeated as a badge.
			if let count = row.count, count > 0, row.code != "schema_ahead", row.code != "hook_deliveries_dropped" {
				Text(String(count)).font(.caption.weight(.semibold))
					.padding(.horizontal, 5).background(DesktopVisualTheme.surfaceRaised, in: Capsule())
			}
			Spacer()
			Text(row.status).font(.system(size: 12, weight: .semibold))
				.foregroundStyle(row.severity?.tint ?? DesktopVisualTheme.good)
		}
		.frame(minHeight: HealthRowMetrics.minimumHeight)
		.accessibilityElement(children: .combine)
	}

	private func proseRow(_ text: String) -> some View {
		Text(text)
			.font(.system(size: 11))
			.lineSpacing(HealthRowMetrics.proseLineSpacing)
			.foregroundStyle(DesktopVisualTheme.dim)
			.fixedSize(horizontal: false, vertical: true)
			.accessibilityHidden(true) // The operable disclosure label speaks it once.
	}

	/// A command with no classified action: the same bordered button and layout.
	private func recoveryRow(_ recovery: String) -> some View {
		HealthActionLayout {
			Text(recovery)
				.font(.caption)
				.monospaced()
				.textSelection(.enabled)
				.fixedSize(horizontal: false, vertical: true)
			HealthCopyButton(rowID: "recovery.\(row.id)", label: t(DesktopCopy.healthCopyRecovery), copied: false) {
				NSPasteboard.general.clearContents()
				NSPasteboard.general.setString(recovery, forType: .string)
			}
		}
	}

	private func actionRow(content: String, label: String) -> some View {
		let copied = model?.copiedHealthRowID == row.id
		return HealthActionLayout {
			actionContent(content)
			HealthCopyButton(rowID: row.id, label: label, copied: copied) {
				model?.copyHealthAction(row)
			}
		}
	}

		@ViewBuilder
		private func actionContent(_ content: String) -> some View {
			Text(content)
				.font(row.actionLabel == t(DesktopCopy.healthCopySafety) ? .caption : .system(.caption, design: .monospaced))
				.fixedSize(horizontal: false, vertical: true)
				.textSelection(.enabled)
		}

}

private struct HealthActionLayout: Layout {
	private let spacing: CGFloat = 8

	private func stacked(width: CGFloat, subviews: Subviews) -> Bool {
		let contentWidth = subviews[0].sizeThatFits(.unspecified).width
		let buttonWidth = subviews[1].sizeThatFits(.unspecified).width
		return width < 320 || contentWidth + buttonWidth + spacing > width
	}

	func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
		let idealWidth = subviews[0].sizeThatFits(.unspecified).width
			+ subviews[1].sizeThatFits(.unspecified).width + spacing
		let width = proposal.width ?? idealWidth
		if stacked(width: width, subviews: subviews) {
			let content = subviews[0].sizeThatFits(ProposedViewSize(width: width, height: nil))
			let button = subviews[1].sizeThatFits(ProposedViewSize(width: width, height: nil))
			return CGSize(width: width, height: content.height + spacing + button.height)
		}
		let button = subviews[1].sizeThatFits(.unspecified)
		let content = subviews[0].sizeThatFits(ProposedViewSize(width: width - button.width - spacing, height: nil))
		return CGSize(width: width, height: max(content.height, button.height))
	}

	func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
		if stacked(width: bounds.width, subviews: subviews) {
			let content = subviews[0].sizeThatFits(ProposedViewSize(width: bounds.width, height: nil))
			subviews[0].place(at: bounds.origin, proposal: ProposedViewSize(width: bounds.width, height: content.height))
			subviews[1].place(
				at: CGPoint(x: bounds.minX, y: bounds.minY + content.height + spacing),
				proposal: ProposedViewSize(width: bounds.width, height: 28)
			)
		} else {
			// Side by side, the command and the button share a centre line, as
			// the prototype's `align-items: center` does.
			let button = subviews[1].sizeThatFits(.unspecified)
			let contentWidth = bounds.width - button.width - spacing
			subviews[0].place(at: CGPoint(x: bounds.minX, y: bounds.midY), anchor: .leading,
				proposal: ProposedViewSize(width: contentWidth, height: bounds.height))
			subviews[1].place(
				at: CGPoint(x: bounds.maxX, y: bounds.midY), anchor: .trailing,
				proposal: ProposedViewSize(width: button.width, height: 28)
			)
		}
	}
}

/// AppKit keeps one focusable control while SwiftUI updates its feedback text.
private struct HealthCopyButton: NSViewRepresentable {
	/// `.health-copy-action button { font-size: 10px }`.
	private static let fontSize: CGFloat = 10
	let rowID: String
	let label: String
	let copied: Bool
	let action: () -> Void

	final class Coordinator: NSObject {
		var action: () -> Void
		init(action: @escaping () -> Void) { self.action = action }
		@objc func performCopy(_ sender: NSButton) { action() }
	}

	func makeCoordinator() -> Coordinator { Coordinator(action: action) }

	func makeNSView(context: Context) -> NSButton {
		let button = BorderedCopyButton(title: label, target: context.coordinator, action: #selector(Coordinator.performCopy(_:)))
		button.identifier = NSUserInterfaceItemIdentifier("health.copy.\(rowID)")
		button.isBordered = false
		button.focusRingType = .default
		button.font = .systemFont(ofSize: HealthCopyButton.fontSize)
		button.applyChrome()
		return button
	}

	/// The prototype's copy button: a 1 pt line border on the raised surface,
	/// redrawn in the colors of each appearance.
	final class BorderedCopyButton: NSButton {
		override func viewDidChangeEffectiveAppearance() {
			super.viewDidChangeEffectiveAppearance()
			applyChrome()
		}

		func applyChrome() {
			wantsLayer = true
			guard let layer else { return }
			layer.cornerRadius = 6
			layer.borderWidth = 1
			effectiveAppearance.performAsCurrentDrawingAppearance {
				layer.borderColor = NSColor(DesktopVisualTheme.line).cgColor
				layer.backgroundColor = NSColor(DesktopVisualTheme.surfaceRaised).cgColor
			}
		}
	}

	func updateNSView(_ button: NSButton, context: Context) {
		context.coordinator.action = action
		button.title = copied ? t(DesktopCopy.healthCopied) : label
		button.setAccessibilityLabel(label)
		button.setAccessibilityValue(copied ? t(DesktopCopy.healthCopied) : "")
	}

	func sizeThatFits(_ proposal: ProposedViewSize, nsView: NSButton, context: Context) -> CGSize? {
		let font = NSFont.systemFont(ofSize: Self.fontSize)
		let labelWidth = (label as NSString).size(withAttributes: [.font: font]).width + 20
		return CGSize(width: proposal.width ?? labelWidth, height: 28)
	}
}

struct FooterView: View {
	@Bindable var model: MenuBarViewModel

	var body: some View {
		let routesText = model.providerRoutesText
		HStack(spacing: 0) {
			HStack(spacing: 8) {
				if !MenuBarGeometry.isNarrow {
					Text(t(DesktopCopy.footerProviders))
						.font(.system(size: 11))
						.foregroundStyle(DesktopVisualTheme.dim)
				}
				Text(routesText)
					.font(.system(size: 11, weight: .medium))
					.lineLimit(1)
					.frame(maxWidth: .infinity, alignment: .leading)
			}
			.padding(.horizontal, 12)
			.frame(maxWidth: .infinity, minHeight: MenuBarGeometry.footerHeight)
			.accessibilityElement(children: .ignore)
			.accessibilityLabel(t(DesktopCopy.footerProviders))
			.accessibilityValue(routesText)
			.accessibilityIdentifier("provider-picker.summary")
			.help(routesText)
			Rectangle().fill(DesktopVisualTheme.lineSoft).frame(width: 1)
			healthButton
		}
		.fixedSize(horizontal: false, vertical: true)
		.background(DesktopVisualTheme.surface)
		.overlay(alignment: .top) { Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1) }
	}

	private var healthButton: some View {
		let attention = model.healthAttention
		return Button {
			model.showsHealthDetail.toggle()
		} label: {
			ZStack {
				Image(systemName: "heart").font(.system(size: 13))
				Image(systemName: "waveform.path.ecg").font(.system(size: 7, weight: .semibold))
			}
				.foregroundStyle(model.showsHealthDetail ? DesktopVisualTheme.text : DesktopVisualTheme.dim)
				.frame(width: 33)
				.frame(maxHeight: .infinity)
				.background(model.showsHealthDetail ? DesktopVisualTheme.surfaceRaised : .clear)
				.overlay(alignment: .topTrailing) {
					if let attention {
						Circle().fill(attention.tint).frame(width: 6, height: 6).padding(8)
					}
				}
				.contentShape(Rectangle())
		}
		.buttonStyle(.plain)
		.accessibilityLabel(attention == nil ? t(DesktopCopy.healthTitle) : "\(t(DesktopCopy.healthTitle)) · \(t(DesktopCopy.healthAttention))")
	}
}
