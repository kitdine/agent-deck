import AgentDeckShared
import AppKit
import SwiftUI

typealias SectionExpansion = (String) -> Binding<Bool>

struct TrendChartInteraction: Equatable {
	var hoveredBucketID: String?
	var pinnedBucketID: String?
	var selectedIndex = 0

	mutating func setHover(_ id: String, inside: Bool) {
		hoveredBucketID = inside ? id : hoveredBucketID == id ? nil : hoveredBucketID
	}

	mutating func togglePin(_ id: String) {
		pinnedBucketID = pinnedBucketID == id ? nil : id
	}

	mutating func move(by delta: Int, bucketCount: Int) {
		guard bucketCount > 0 else { return }
		selectedIndex = min(bucketCount - 1, max(0, selectedIndex + delta))
	}

	func activeID(bucketIDs: [String], focused: Bool) -> String? {
		let focusedID = focused && bucketIDs.indices.contains(selectedIndex) ? bucketIDs[selectedIndex] : nil
		return pinnedBucketID ?? hoveredBucketID ?? focusedID
	}

	static func heightFraction(magnitude: Double, maximum: Double) -> Double {
		guard maximum > 0 else { return 0 }
		return min(1, max(0, magnitude / maximum))
	}

	/// A day always has its 24 hours, so its axis names the day's ends.
	static func axis(buckets: [TrendBucket]) -> [String] {
		guard let first = buckets.first, let last = buckets.last else { return [] }
		return first.id.hasPrefix("hour.") ? ["00:00", "12:00", "24:00"] : [first.label, last.label]
	}
}

struct TrendChart: View {
	let buckets: [TrendBucket]
	var height: CGFloat = 132
	var peakID: String? = nil
	var emptyCopy: String? = nil
	@State private var interaction = TrendChartInteraction()
	@FocusState private var chartFocused: Bool

	init(buckets: [TrendBucket], height: CGFloat = 132, peakID: String? = nil, emptyCopy: String? = nil,
		initialInteraction: TrendChartInteraction = TrendChartInteraction()) {
		self.buckets = buckets
		self.height = height
		self.peakID = peakID
		self.emptyCopy = emptyCopy
		_interaction = State(initialValue: initialInteraction)
	}

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			if let emptyCopy {
				HStack(alignment: .bottom, spacing: 2) {
					ForEach(buckets) { _ in
						RoundedRectangle(cornerRadius: 2).fill(DesktopVisualTheme.surfaceEmphasis).frame(height: 3).frame(maxWidth: .infinity)
					}
				}
				.frame(height: height, alignment: .bottom)
				.overlay(alignment: .bottom) { baseline }
				.accessibilityHidden(true)
				Text(emptyCopy)
					.font(.system(size: 12))
					.foregroundStyle(DesktopVisualTheme.dim)
					.multilineTextAlignment(.center)
					.frame(maxWidth: .infinity)
					.padding(.vertical, 22)
			} else {
				plot
				foot
			}
		}
	}

	private var baseline: some View {
		Rectangle().fill(DesktopVisualTheme.line).frame(height: 1)
	}

	private var plot: some View {
		let maximum = max(0.000_001, buckets.map(\.magnitude).max() ?? 0)
		let active = activeBucket
		return HStack(alignment: .bottom, spacing: 2) {
			ForEach(buckets) { bucket in
				let isPeak = bucket.id == peakID
				Button {
					interaction.togglePin(bucket.id)
				} label: {
					VStack(spacing: 0) {
						Spacer(minLength: 0)
						UnevenRoundedRectangle(topLeadingRadius: 2, topTrailingRadius: 2)
							.fill(isPeak ? DesktopVisualTheme.accent : DesktopVisualTheme.info)
							.opacity(active?.id == bucket.id ? 1 : isPeak ? 0.92 : 0.78)
							.frame(height: (height - 1) * max(0.02, TrendChartInteraction.heightFraction(magnitude: bucket.magnitude, maximum: maximum)))
					}
					.frame(maxWidth: .infinity, maxHeight: .infinity)
					.contentShape(Rectangle())
				}
				.buttonStyle(.plain)
				.focusable(false)
				.onHover { inside in
					interaction.setHover(bucket.id, inside: inside)
				}
				.accessibilityLabel(bucket.label)
				.accessibilityValue(bucket.accessibilityValue)
			}
		}
		.padding(.bottom, 1)
		.frame(height: height)
		.overlay(alignment: .bottom) { baseline }
		.focusable()
		.focused($chartFocused)
		.focusEffectDisabled()
		.onKeyPress(.leftArrow) {
			moveSelection(by: -1)
			return .handled
		}
		.onKeyPress(.rightArrow) {
			moveSelection(by: 1)
			return .handled
		}
		.accessibilityElement(children: .contain)
		.accessibilityLabel(t(DesktopCopy.trendTitle))
	}

	/// The readout takes the axis' place, so reading a bar moves nothing.
	private var foot: some View {
		let ticks = TrendChartInteraction.axis(buckets: buckets)
		return ZStack {
			if let active = activeBucket {
				HStack(spacing: 8) {
					Text(active.label).font(.system(size: 12, weight: .semibold))
					Group {
						Text(active.cost)
						Text(DesktopFormat.tokens(active.tokens))
						Text(t(active.events == 1 ? DesktopCopy.trendCallOne : DesktopCopy.trendCalls, active.events))
					}
					.foregroundStyle(DesktopVisualTheme.muted)
					Spacer(minLength: 0)
					if interaction.pinnedBucketID != nil {
						Circle().fill(DesktopVisualTheme.accent).frame(width: 6, height: 6).accessibilityHidden(true)
					}
				}
				.font(.system(size: 11))
				.monospacedDigit()
				.lineLimit(1)
				.minimumScaleFactor(0.7)
				.padding(.horizontal, 8)
				.frame(maxWidth: .infinity, minHeight: 24)
				.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 7))
				.padding(.top, 2)
				.accessibilityElement(children: .combine)
			} else {
				HStack(spacing: 0) {
					ForEach(Array(ticks.enumerated()), id: \.offset) { index, tick in
						if index > 0 { Spacer(minLength: 0) }
						Text(verbatim: tick)
					}
				}
				.font(.system(size: 10))
				.foregroundStyle(DesktopVisualTheme.dim)
				.accessibilityHidden(true)
			}
		}
		.frame(height: 26)
	}

	private var activeBucket: TrendBucket? {
		let id = interaction.activeID(bucketIDs: buckets.map(\.id), focused: chartFocused)
		return buckets.first(where: { $0.id == id })
	}

	private func moveSelection(by delta: Int) {
		interaction.move(by: delta, bucketCount: buckets.count)
	}
}

struct UsagePanelView: View {
	let panel: UsagePanelModel

	var body: some View {
		if panel.available {
			VStack(alignment: .leading, spacing: 10) {
				TrendChart(buckets: panel.buckets, peakID: panel.peakID, emptyCopy: panel.emptyCopy)
				StatGrid(chips: panel.chips)
			}
			.panelCard()
		} else {
			DomainMissingCard(title: t(DesktopCopy.partial), label: t(DesktopCopy.panelUsage))
		}
	}
}

struct BreakdownPanelView: View {
	let panel: BreakdownPanelModel
	@State private var showsAllModels: Bool

	init(panel: BreakdownPanelModel, showsAllModels: Bool = false) {
		self.panel = panel
		_showsAllModels = State(initialValue: showsAllModels)
	}

	var body: some View {
		switch panel.state {
		case .unavailable: PanelNote(text: t(DesktopCopy.breakdownUnavailable))
		case .empty: PanelNote(text: t(DesktopCopy.modelsEmpty))
		case .ready:
			VStack(alignment: .leading, spacing: 8) {
				PanelCard(title: t(DesktopCopy.modelsTitle)) {
					PanelRows(rows: panel.models, limit: 4, hintPrefix: "bd", showsShare: true, isExpanded: $showsAllModels)
				}
				PanelCard(title: t(DesktopCopy.tokenMixTitle)) { tokenMix }
				if !panel.clientRows.isEmpty {
					PanelCard(title: t(DesktopCopy.perClientTitle)) {
						PanelRows(rows: panel.clientRows, hintPrefix: "bd-client", showsShare: true, prefersHintAbove: true)
					}
				}
			}
		}
	}

	private var tokenMix: some View {
		let used = panel.tokenMix.filter { ($0.share ?? 0) > 0 }
		return VStack(alignment: .leading, spacing: 4) {
			GeometryReader { geometry in
				let widths = StackedBar.widths(shares: used.map { $0.share ?? 0 }, total: geometry.size.width, minimum: 5, spacing: 1)
				HStack(spacing: 1) {
					ForEach(Array(used.enumerated()), id: \.element.id) { index, row in
						Rectangle().fill(row.tone.color).frame(width: widths[index])
					}
				}
			}
			.frame(height: 7)
			.clipShape(RoundedRectangle(cornerRadius: 4, style: .continuous))
			.accessibilityHidden(true)
			VStack(alignment: .leading, spacing: 0) {
				ForEach(Array(panel.tokenMix.enumerated()), id: \.element.id) { index, row in
					HStack(spacing: 8) {
						HStack(spacing: 7) {
							Circle().fill(row.tone.color).frame(width: 7, height: 7)
							Text(row.name)
						}
						.frame(maxWidth: .infinity, alignment: .leading)
						.hint(row.id == "cache-write" ? "bd-mix-write" : "bd-mix-\(row.id)", row.hint)
						Text(verbatim: row.value).fontWeight(.medium).foregroundStyle(DesktopVisualTheme.muted)
						Text(verbatim: row.shareText).font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim).fixedSize().frame(width: 44, alignment: .trailing)
					}
					.font(.system(size: 12))
					.monospacedDigit()
					.lineLimit(1)
					.frame(minHeight: 30)
					.overlay(alignment: .bottom) {
						if index < panel.tokenMix.count - 1 { Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1) }
					}
					.accessibilityElement(children: .combine)
				}
			}
		}
	}
}

/// The rows of one card, the first few of a long list.
struct PanelRows: View {
	let rows: [PanelRowModel]
	var limit = Int.max
	let hintPrefix: String
	var dots = true
	let showsShare: Bool
	var emphasis = PanelRowEmphasis.value
	@Binding var isExpanded: Bool

	init(rows: [PanelRowModel], limit: Int = .max, hintPrefix: String, dots: Bool = true, showsShare: Bool,
		emphasis: PanelRowEmphasis = .value, showsBars: Bool = true, prefersHintAbove: Bool = false,
		isExpanded: Binding<Bool> = .constant(false)) {
		self.rows = rows
		self.limit = limit
		self.hintPrefix = hintPrefix
		self.dots = dots
		self.showsShare = showsShare
		self.emphasis = emphasis
		self.showsBars = showsBars
		self.prefersHintAbove = prefersHintAbove
		_isExpanded = isExpanded
	}

	private let showsBars: Bool
	private let prefersHintAbove: Bool

	var body: some View {
		VStack(alignment: .leading, spacing: 9) {
			ForEach(Array(rows.prefix(isExpanded ? rows.count : limit).enumerated()), id: \.element.id) { index, row in
				PanelRow(
					dot: dots ? row.tone.color : nil,
					value: row.value,
					shareText: showsShare ? row.shareText : nil,
					bar: showsBars ? (row.share ?? 0, (row.segments ?? [.init(tone: row.tone, share: 1)]).map { .init(color: $0.tone.color, share: $0.share) }) : nil,
					emphasis: emphasis
				) {
					ModelName(name: row.name, client: row.client)
				}
				.accessibilityElement(children: .ignore)
				.accessibilityLabel(row.label)
				.accessibilityValue([row.value, row.share.map { DesktopFormat.share($0) }].compactMap { $0 }.joined(separator: ", "))
				.hint("\(hintPrefix)-\(index)", row.hint, titled: true, prefersAbove: prefersHintAbove)
			}
			MoreRowsButton(rest: rows.count - limit, isExpanded: $isExpanded)
		}
	}
}

struct AttributionPanelView: View {
	let panel: AttributionPanelModel
	@State private var showsAllModels: Bool
	@State private var showsAllUnpriced: Bool
	private static let unpricedLimit = 6

	init(panel: AttributionPanelModel, showsAllModels: Bool = false, showsAllUnpriced: Bool = false) {
		self.panel = panel
		_showsAllModels = State(initialValue: showsAllModels)
		_showsAllUnpriced = State(initialValue: showsAllUnpriced)
	}

	var body: some View {
		switch panel.state {
		case .unavailable: DomainMissingCard(title: t(DesktopCopy.partial), label: t(DesktopCopy.qualityTitle))
		case .empty: PanelNote(text: t(DesktopCopy.attributionEmpty))
		case .ready:
			VStack(alignment: .leading, spacing: 8) {
				PanelCard(title: t(DesktopCopy.qualityTitle)) {
					let shared = panel.tiers.contains { $0.share != nil }
					PanelRows(rows: panel.tiers, hintPrefix: "at-quality", dots: false, showsShare: shared, emphasis: .share, showsBars: shared)
				}
				if !panel.providers.isEmpty {
					PanelCard(title: t(DesktopCopy.qualityByProvider)) {
						PanelRows(rows: panel.providers, hintPrefix: "at-provider", dots: false, showsShare: panel.providersShared)
					}
				}
				PanelCard(title: t(DesktopCopy.qualityByModel)) {
					PanelRows(rows: panel.models, limit: 4, hintPrefix: "at", showsShare: panel.modelsShared, showsBars: panel.modelsShared,
						isExpanded: $showsAllModels)
				}
				if !panel.executionTiers.isEmpty {
					PanelCard(title: t(DesktopCopy.pricingExecutionTiers)) {
						let shared = panel.executionTiers.contains { $0.share != nil }
						PanelRows(rows: panel.executionTiers, hintPrefix: "at-tier", showsShare: shared, showsBars: shared)
					}
				}
				if let coverage = panel.coverage { coverageCard(coverage) }
			}
		}
	}

	private func coverageCard(_ coverage: Double) -> some View {
		let names = panel.unpricedModels
		return PanelCard(title: t(DesktopCopy.pricingTitle)) {
			Text(verbatim: DesktopFormat.coverage(percent: coverage))
				.font(.system(size: 12, weight: .bold))
				.monospacedDigit()
				.foregroundStyle(DesktopVisualTheme.info)
		} content: {
			GeometryReader { geometry in
				RoundedRectangle(cornerRadius: 3).fill(DesktopVisualTheme.info).frame(width: geometry.size.width * coverage / 100)
			}
			.frame(height: 4)
			.background(DesktopVisualTheme.surfaceEmphasis, in: RoundedRectangle(cornerRadius: 3))
			.padding(.top, 1)
			.accessibilityHidden(true)
			if !names.isEmpty {
				ChipFlow(spacing: 5) {
					ForEach(names.prefix(showsAllUnpriced ? names.count : Self.unpricedLimit), id: \.self) { name in
						Text(verbatim: UnpricedIdentifierName.shown(name, notRecorded: t(DesktopCopy.unpricedModelNotRecorded)))
							.font(.system(size: 11))
							.lineLimit(1)
							.truncationMode(.middle)
							.foregroundStyle(DesktopVisualTheme.warning)
							.padding(.horizontal, 7)
							.frame(height: 22)
							.background(DesktopVisualTheme.warning.opacity(0.16), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
					}
				}
				.padding(.top, 1)
				.textSelection(.enabled)
			}
			MoreRowsButton(rest: names.count - Self.unpricedLimit, isExpanded: $showsAllUnpriced)
		}
	}
}

/// Chips in lines, each as wide as its text and never wider than the line.
private struct ChipFlow: Layout {
	let spacing: CGFloat

	private func frames(width: CGFloat, subviews: Subviews) -> [CGRect] {
		var x: CGFloat = 0
		var y: CGFloat = 0
		return subviews.map { subview in
			var size = subview.sizeThatFits(.unspecified)
			size.width = min(size.width, width)
			if x > 0, x + size.width > width {
				x = 0
				y += size.height + spacing
			}
			defer { x += size.width + spacing }
			return CGRect(origin: CGPoint(x: x, y: y), size: size)
		}
	}

	func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache _: inout ()) -> CGSize {
		let width = proposal.width ?? .infinity
		let frames = frames(width: width, subviews: subviews)
		return CGSize(width: proposal.width ?? frames.map(\.maxX).max() ?? 0, height: frames.map(\.maxY).max() ?? 0)
	}

	func placeSubviews(in bounds: CGRect, proposal _: ProposedViewSize, subviews: Subviews, cache _: inout ()) {
		for (subview, frame) in zip(subviews, frames(width: bounds.width, subviews: subviews)) {
			subview.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY), proposal: ProposedViewSize(frame.size))
		}
	}
}

/// What the Sessions tab asks of its window-level session-scope state. The
/// view owns no request state: closing a detail or switching tabs loses nothing.
struct SessionScopeActions {
	var synchronizationKey: String
	var requestedSelectionKey = ""
	var synchronize: () async -> Void
	var choose: (DesktopSessionScopeV1) -> Void
	var retry: () async -> Void

	@MainActor static var inert: SessionScopeActions {
		SessionScopeActions(synchronizationKey: "", synchronize: {}, choose: { _ in }, retry: {})
	}
}

private enum SessionFocus: Hashable {
	case scope(DesktopSessionScopeV1)
	case row(String)
	case back
}

enum SessionCopyTarget: Equatable {
	case sessionID
	case command
}

struct SessionCopyResult: Equatable {
	let target: SessionCopyTarget
	let succeeded: Bool
}

/// The panel's scroll area, for the one card that replaces its content in place.
@MainActor
@Observable
final class PanelScroll {
	nonisolated static let space = "menubar.panel.content"
	static let edge: CGFloat = 10

	var position = ScrollPosition()
	@ObservationIgnored var offset: CGFloat = 0
	@ObservationIgnored var viewport: CGFloat = 0

	func restore(_ offset: CGFloat) { position.scrollTo(y: offset) }

	/// Scrolls only as far as the card needs to be seen whole.
	func reveal(_ card: CGRect) {
		let target = Self.offset(current: offset, viewport: viewport, card: card)
		if target != offset { restore(target) }
	}

	static func offset(current: CGFloat, viewport: CGFloat, card: CGRect) -> CGFloat {
		if card.minY < current + edge { return card.minY - edge }
		if card.maxY > current + viewport - edge {
			return current + min(card.maxY - current - viewport + edge, card.minY - current - edge)
		}
		return current
	}
}

extension EnvironmentValues {
	@Entry var panelScroll: PanelScroll?
}

struct SessionsPanelView: View {
	let panel: SessionsPanelModel
	let actions: SessionScopeActions
	@State private var signalNavigation = WorkSignalNavigationState()
	@State private var openedRow: SessionScopeRow?
	@State private var copied: SessionCopyResult?
	@State private var showsAllProjects: Bool
	@State private var revealsDetail = false
	@State private var returnOffset: CGFloat?
	@State private var returnRowID: String?
	private let outlinedID: String?
	private let showsKeyboardFocus: Bool
	@Environment(\.panelScroll) private var scroll
	@FocusState private var focusedSignal: WorkSignalSection?
	@FocusState private var focus: SessionFocus?
	@AccessibilityFocusState private var accessibilityFocus: WorkSignalAccessibilityTarget?
	private static let listed = 6

	init(
		panel: SessionsPanelModel,
		initialNavigation: WorkSignalNavigationState = WorkSignalNavigationState(),
		initialDetailID: String? = nil,
		initialCopy: SessionCopyResult? = nil,
		outlinedID: String? = nil,
		showsKeyboardFocus: Bool = false,
		showsAllProjects: Bool = false,
		actions: SessionScopeActions = .inert
	) {
		self.panel = panel
		self.outlinedID = outlinedID
		self.showsKeyboardFocus = showsKeyboardFocus
		self.actions = actions
		_signalNavigation = State(initialValue: initialNavigation)
		_openedRow = State(initialValue: panel.scope.rows.first { $0.id == initialDetailID })
		_copied = State(initialValue: initialCopy)
		_showsAllProjects = State(initialValue: showsAllProjects)
	}

	var body: some View {
		VStack(alignment: .leading, spacing: 8) {
			if let detail = signalNavigation.detail {
				signalDetail(detail)
			} else {
				overview
			}
		}
		// A detail belongs to the selection it was opened from; any new
		// selection returns to the list rather than mixing identities.
		.onChange(of: [panel.scope.selectionKey, actions.requestedSelectionKey]) { _, _ in
			openedRow = nil
			copied = nil
			revealsDetail = false
			returnOffset = nil
			returnRowID = nil
			showsAllProjects = false
			_ = signalNavigation.close()
		}
		.onChange(of: panel.scope.announcement) { _, announcement in
			guard let announcement else { return }
			announce(announcement)
		}
		.task(id: actions.synchronizationKey) {
			await actions.synchronize()
		}
	}

	private func announce(_ text: String) {
		NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested,
			userInfo: [.announcement: text, .priority: NSAccessibilityPriorityLevel.medium.rawValue])
	}

	@ViewBuilder
	private var overview: some View {
		let scope = panel.scope
		if !scope.choices.isEmpty { scopeBar }
		if scope.state == .preparingDate { PanelMessage(text: t(DesktopCopy.panelPreparing)) }
		if let notice = scope.notice { noticeLine(notice) }
		if let message = scope.message {
			emptyCard(message, symbol: scope.state == .legacy ? "exclamationmark.triangle" : "exclamationmark.circle")
		}
		if scope.state == .ready {
			if let empty = scope.emptyCopy {
				emptyCard(empty, symbol: "ellipsis.bubble")
				// The signals are their own data domain: usage without a listed
				// session still has them.
				if scope.workSignals.hasData { signalCards }
				if openedRow != nil { recentCard }
			} else {
				StatGrid(chips: scope.stats)
				signalCards
				if !scope.projects.isEmpty { projectsCard }
				recentCard
			}
		}
	}

	/// Selection is shown by text weight and a raised segment, never by color alone.
	private var scopeBar: some View {
		let scope = panel.scope
		return HStack(spacing: 6) {
			HStack(spacing: 2) {
				ForEach(scope.choices) { choice in
					Button {
						actions.choose(choice.id)
					} label: {
						Text(choice.label)
							.font(.system(size: 12, weight: choice.pressed ? .semibold : .regular))
							.lineLimit(1)
							.minimumScaleFactor(0.8)
							.padding(.horizontal, 4)
							.frame(maxWidth: .infinity, minHeight: 26)
							.contentShape(Rectangle())
					}
					.buttonStyle(.plain)
					.foregroundStyle(choice.pressed ? DesktopVisualTheme.text : DesktopVisualTheme.muted)
					.desktopSelectedSegment(choice.pressed)
					.focusable()
					.focusEffectDisabled()
					.focused($focus, equals: .scope(choice.id))
					.onKeyPress(keys: [.return, .space]) { _ in
						actions.choose(choice.id)
						return .handled
					}
					.overlay { if showsKeyboardFocus && focus == .scope(choice.id) { FocusOutline() } }
					.accessibilityAddTraits(choice.pressed ? [.isSelected, .isButton] : .isButton)
				}
			}
			.padding(2)
			.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
			.disabled(!scope.choicesEnabled)
			.opacity(scope.choicesEnabled ? 1 : 0.6)
			.accessibilityElement(children: .contain)
			.accessibilityLabel(t(DesktopCopy.sessionScopeTitle))
			HintIcon(id: "sessions", label: t(DesktopCopy.sessionScopeAbout), lines: scope.scopeHint)
		}
	}

	private func noticeLine(_ notice: SessionScopeNotice) -> some View {
		HStack(spacing: 7) {
			if notice.isLoading {
				ProgressView().controlSize(.mini).frame(width: 13, height: 13)
			} else {
				Image(systemName: "exclamationmark.triangle.fill").font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.warning)
					.accessibilityHidden(true)
			}
			Text(verbatim: notice.text)
				.fixedSize(horizontal: false, vertical: true)
				.frame(maxWidth: .infinity, alignment: .leading)
			if notice.canRetry {
				LinkButton(title: t(DesktopCopy.retry)) { Task { await actions.retry() } }
			}
		}
		.font(.system(size: 11))
		.foregroundStyle(DesktopVisualTheme.muted)
		.padding(.horizontal, 10)
		.padding(.vertical, 7)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
	}

	private func emptyCard(_ text: String, symbol: String) -> some View {
		VStack(spacing: 8) {
			Image(systemName: symbol).font(.system(size: 18)).accessibilityHidden(true)
			Text(text).font(.system(size: 12)).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
		}
		.foregroundStyle(DesktopVisualTheme.dim)
		.frame(maxWidth: .infinity)
		.panelCard()
		.accessibilityElement(children: .combine)
	}

	private var signalCards: some View {
		HStack(spacing: 6) {
			ForEach(panel.workSignals.summaries) { summary in
				Button {
					signalNavigation.open(summary.id)
					Task { @MainActor in
						await Task.yield()
						accessibilityFocus = .detailHeading
					}
				} label: {
					WorkSignalSummaryCard(summary: summary)
				}
				.buttonStyle(.plain)
				.focused($focusedSignal, equals: summary.id)
				.accessibilityFocused($accessibilityFocus, equals: .summary(summary.id))
				.accessibilityLabel(summary.title)
				.accessibilityValue(summary.value ?? t(DesktopCopy.notCapturedYet))
			}
		}
	}

	private var projectsCard: some View {
		let scope = panel.scope
		let shown = showsAllProjects ? scope.projects : Array(scope.projects.prefix(Self.listed))
		return VStack(alignment: .leading, spacing: 0) {
			SessionCardTitle(text: t(DesktopCopy.sessionsProjectRows))
			ForEach(Array(shown.enumerated()), id: \.element.id) { index, project in
				SessionProjectLine(project: project, hintID: "project-\(index)")
					.overlay(alignment: .top) { if index > 0 { SessionDivider() } }
			}
			if showsAllProjects, scope.moreProjects > 0 {
				SessionDivider()
				Text(t(scope.moreProjects == 1 ? DesktopCopy.sessionsMoreProjectOne : DesktopCopy.sessionsMoreProjects, Int64(scope.moreProjects)))
					.font(.system(size: 11))
					.foregroundStyle(DesktopVisualTheme.dim)
					.padding(.top, 7)
					.padding(.bottom, 2)
			}
			if scope.projects.count > Self.listed {
				MoreRowsButton(rest: scope.projects.count - Self.listed + scope.moreProjects, isExpanded: $showsAllProjects)
					.padding(.top, 4)
					.padding(.bottom, 5)
			}
		}
		.sessionCard(bottom: 4)
	}

	private var detailRow: SessionScopeRow? {
		guard let openedRow else { return nil }
		return panel.scope.rows.first { $0.id == openedRow.id } ?? openedRow
	}

	/// Opening a session replaces only this card.
	private var recentCard: some View {
		VStack(alignment: .leading, spacing: 0) {
			if let row = detailRow {
				Button {
					closeDetail()
				} label: {
					HStack(spacing: 3) {
						Image(systemName: "chevron.left").font(.system(size: 8, weight: .medium)).accessibilityHidden(true)
						Text(t(DesktopCopy.sessionsRecent))
					}
					.font(.system(size: 11, weight: .medium))
					.foregroundStyle(DesktopVisualTheme.muted)
					.frame(minHeight: MenuBarGeometry.line(14))
					.padding(.horizontal, 6)
					.padding(.vertical, 3)
					.contentShape(Rectangle())
				}
				.buttonStyle(.plain)
				.padding(.horizontal, -6)
				.padding(.vertical, -3)
				.keyboardShortcut(.cancelAction)
				.focusable()
				.focusEffectDisabled()
				.focused($focus, equals: .back)
				.onKeyPress(keys: [.return, .space]) { _ in
					closeDetail()
					return .handled
				}
				.overlay { if showsKeyboardFocus && focus == .back { FocusOutline() } }
				.accessibilityLabel(t(DesktopCopy.sessionOriginBack))
				SessionDetailView(session: row.session, copied: copied, copy: copy)
			} else {
				SessionCardTitle(text: t(DesktopCopy.sessionsRecent))
				ForEach(Array(panel.scope.rows.prefix(Self.listed).enumerated()), id: \.element.id) { index, row in
					if index > 0 { SessionDivider() }
					Button {
						openDetail(row)
					} label: {
						SessionLine(row: row)
					}
					.buttonStyle(.plain)
					.focusable()
					.focusEffectDisabled()
					.focused($focus, equals: .row(row.id))
					.onKeyPress(keys: [.return, .space]) { _ in
						openDetail(row)
						return .handled
					}
					.overlay {
						if (showsKeyboardFocus && focus == .row(row.id)) || outlinedID == row.id { FocusOutline() }
					}
					.contextMenu {
						Button(t(DesktopCopy.sessionCopyID)) { copyText(row.session.sessionID) }
					}
					.accessibilityLabel([row.title, row.tag, row.duration, row.clientLabel, row.detail, row.age].compactMap { $0 }.joined(separator: ", "))
					.modifier(ClippedHint(id: "session-\(index)", text: row.title, size: 12, extra: [], reserved: SessionLine.reserved(row),
						controlFocused: focus == .row(row.id)))
				}
			}
		}
		.sessionCard(bottom: 2)
		.onGeometryChange(for: RecentLayout.self) { [detailID = openedRow?.id] proxy in
			RecentLayout(detail: detailID, frame: proxy.frame(in: .named(PanelScroll.space)))
		} action: { layout in
			guard layout.detail == openedRow?.id else { return }
			if layout.detail != nil, revealsDetail {
				revealsDetail = false
				scroll?.reveal(layout.frame)
				focus = .back
			}
			if layout.detail == nil { restoreRecentPosition() }
		}
	}

	private struct RecentLayout: Equatable, Sendable {
		let detail: String?
		let frame: CGRect
	}

	private func openDetail(_ row: SessionScopeRow) {
		copied = nil
		returnOffset = scroll?.offset
		revealsDetail = true
		openedRow = row
	}

	/// Returns to the row that opened the detail, or to the scope control when
	/// that row is no longer in the list.
	private func closeDetail() {
		returnRowID = openedRow?.id
		revealsDetail = false
		openedRow = nil
		copied = nil
		// An empty scope has no recent list to report its new layout. Its
		// scope controls are already present.
		if panel.scope.emptyCopy != nil { restoreRecentPosition() }
	}

	private func restoreRecentPosition() {
		guard let returnRowID else { return }
		if let returnOffset { scroll?.restore(returnOffset) }
		self.returnOffset = nil
		self.returnRowID = nil
		if panel.scope.rows.prefix(Self.listed).contains(where: { $0.id == returnRowID }) {
			focus = .row(returnRowID)
		} else if let pressed = panel.scope.choices.first(where: \.pressed) {
			focus = .scope(pressed.id)
		}
	}

	@discardableResult
	private func copyText(_ text: String) -> Bool {
		NSPasteboard.general.clearContents()
		return NSPasteboard.general.setString(text, forType: .string)
	}

	private func copy(_ target: SessionCopyTarget, _ text: String) {
		let result = SessionCopyResult(target: target, succeeded: copyText(text))
		copied = result
		announce(t(result.succeeded ? DesktopCopy.healthCopied : DesktopCopy.sessionCopyFailed))
	}

	@ViewBuilder
	private func signalDetail(_ section: WorkSignalSection) -> some View {
		VStack(alignment: .leading, spacing: 8) {
			HStack {
				Button {
					let origin = signalNavigation.close()
					Task { @MainActor in
						await Task.yield()
						focusedSignal = origin
						if let origin {
							accessibilityFocus = .summary(origin)
						}
					}
				} label: {
					Label(t(DesktopCopy.healthBack), systemImage: "chevron.left")
				}
				.buttonStyle(.borderless)
				.keyboardShortcut(.cancelAction)
				Spacer()
				Label(workSignalTitle(section), systemImage: section.symbol)
					.font(.system(size: 13, weight: .semibold))
					.foregroundStyle(section.tint)
					.accessibilityAddTraits(.isHeader)
					.accessibilityFocused($accessibilityFocus, equals: .detailHeading)
			}
			.frame(minHeight: MenuBarGeometry.rowMinimumHeight)

			if panel.workSignals.uncapturedSections.contains(section) {
				Label(t(DesktopCopy.sessionsPendingHint), systemImage: "exclamationmark.triangle.fill")
					.font(.caption)
					.foregroundStyle(DesktopVisualTheme.warning)
					.padding(MenuBarGeometry.betweenRows)
					.frame(maxWidth: .infinity, alignment: .leading)
					.background(DesktopVisualTheme.warning.opacity(0.14), in: RoundedRectangle(cornerRadius: 8))
			} else {
				switch section {
				case .activity:
					WorkSignalActivityDetail(rows: panel.workSignals.activityRows, navigation: $signalNavigation)
				case .workflow:
					WorkSignalWorkflowDetail(
						metrics: panel.workSignals.workflowMetrics,
						topFileText: panel.workSignals.topFileText
					)
				case .tooling:
					WorkSignalToolingDetail(
						rows: panel.workSignals.toolingRows,
						topMCPText: panel.workSignals.topMCPText
					)
				}
			}
		}
	}

	private func workSignalTitle(_ section: WorkSignalSection) -> String {
		panel.workSignals.summaries.first(where: { $0.id == section })?.title ?? section.rawValue
	}
}

private struct SessionCardTitle: View {
	let text: String

	var body: some View {
		Text(text)
			.font(.system(size: 11, weight: .medium))
			.foregroundStyle(DesktopVisualTheme.muted)
			.frame(minHeight: MenuBarGeometry.line(14))
			.accessibilityAddTraits(.isHeader)
	}
}

private struct SessionDivider: View {
	var body: some View { Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1) }
}

private extension View {
	func sessionCard(bottom: CGFloat) -> some View {
		padding(.horizontal, 13)
			.padding(.top, 11)
			.padding(.bottom, bottom + 1)
			.frame(maxWidth: .infinity, alignment: .leading)
			.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
			.overlay { RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(DesktopVisualTheme.lineSoft, lineWidth: 1) }
	}
}

/// Adds the whole text to the explanation when the row is too narrow for it.
private struct ClippedHint: ViewModifier {
	let id: String
	let text: String
	let size: CGFloat
	let extra: [String]
	/// The width the row keeps for everything but the text.
	let reserved: CGFloat
	var controlFocused: Bool?
	@State private var clipped = false

	private var textWidth: CGFloat {
		let font = NSFont.systemFont(ofSize: size, weight: .medium)
		return (text as NSString).size(withAttributes: [.font: font]).width
	}

	func body(content: Content) -> some View {
		content
			.background {
				GeometryReader { proxy in
					Color.clear.onChange(of: textWidth > proxy.size.width - reserved + 1, initial: true) { _, needsHint in
						clipped = needsHint
					}
				}
			}
			.hint(id, (clipped ? [text] : []) + extra, isControl: controlFocused != nil, controlFocused: controlFocused)
	}
}

private enum TextWidth {
	static func of(_ text: String, size: CGFloat, weight: NSFont.Weight = .regular) -> CGFloat {
		(text as NSString).size(withAttributes: [.font: NSFont.monospacedDigitSystemFont(ofSize: size, weight: weight)]).width.rounded(.up)
	}
}

private struct SessionProjectLine: View {
	let project: SessionProjectRow
	let hintID: String

	var body: some View {
		let spacing: CGFloat = 12
		let duration: CGFloat = 60
		HStack(spacing: spacing) {
			Text(verbatim: project.label)
				.font(.system(size: 12, weight: .medium))
				.truncationMode(.tail)
				.frame(maxWidth: .infinity, alignment: .leading)
			Text(verbatim: project.sessions)
				.font(.system(size: 11))
				.foregroundStyle(DesktopVisualTheme.dim)
				.fixedSize()
			Text(verbatim: project.duration)
				.font(.system(size: 12, weight: project.duration == "—" ? .medium : .semibold))
				.monospacedDigit()
				.foregroundStyle(project.duration == "—" ? DesktopVisualTheme.dim : DesktopVisualTheme.text)
				.fixedSize()
				.frame(width: duration, alignment: .trailing)
		}
		.lineLimit(1)
		.frame(minHeight: 30)
		.contentShape(Rectangle())
		.accessibilityElement(children: .combine)
		.modifier(ClippedHint(id: hintID, text: project.label, size: 12, extra: project.note.map { [$0] } ?? [],
			reserved: spacing * 2 + duration + TextWidth.of(project.sessions, size: 11)))
	}
}

/// A shape per client, so the list tells them apart without color.
struct ClientGlyph: View {
	let client: String

	var body: some View {
		Image(systemName: client == "claude" ? "asterisk" : "terminal")
			.font(.system(size: 10, weight: .bold))
			.foregroundStyle(DesktopVisualTheme.series[client == "claude" ? 3 : 0])
			.frame(width: 13, height: 13)
			.accessibilityHidden(true)
	}
}

private struct SessionLine: View {
	let row: SessionScopeRow
	@State private var hovered = false

	static func reserved(_ row: SessionScopeRow) -> CGFloat {
		10 + TextWidth.of(row.duration, size: 12, weight: .semibold) + (row.tag.map { 6 + 14 + TextWidth.of($0, size: 10) } ?? 0)
	}

	var body: some View {
		VStack(alignment: .leading, spacing: 3) {
			HStack(alignment: .center, spacing: 10) {
				HStack(spacing: 6) {
					Text(verbatim: row.title)
						.font(.system(size: 12, weight: .medium))
						.foregroundStyle(hovered ? DesktopVisualTheme.accent : DesktopVisualTheme.text)
						.truncationMode(.tail)
					if let tag = row.tag {
						Text(tag)
							.font(.system(size: 10))
							.foregroundStyle(DesktopVisualTheme.muted)
							.padding(.horizontal, 6)
							.padding(.vertical, 1)
							.overlay { Capsule().strokeBorder(DesktopVisualTheme.line, lineWidth: 1) }
							.fixedSize()
							.padding(.vertical, -2)
					}
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				Text(verbatim: row.duration)
					.font(.system(size: 12, weight: row.duration == "—" ? .medium : .semibold))
					.monospacedDigit()
					.foregroundStyle(row.duration == "—" ? DesktopVisualTheme.dim : DesktopVisualTheme.text)
					.fixedSize()
			}
			.frame(minHeight: MenuBarGeometry.line(15))
			HStack(spacing: 10) {
				HStack(spacing: 5) {
					ClientGlyph(client: row.client)
					Text(verbatim: row.detail).truncationMode(.tail)
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				Text(verbatim: row.age).fixedSize()
			}
			.font(.system(size: 11))
			.foregroundStyle(DesktopVisualTheme.dim)
			.frame(minHeight: MenuBarGeometry.line(14))
		}
		.lineLimit(1)
		.padding(.vertical, 9)
		.frame(maxWidth: .infinity, alignment: .leading)
		.contentShape(Rectangle())
		.onHover { hovered = $0 }
	}
}

struct LinkButton: View {
	let title: String
	let action: () -> Void
	@State private var hovered = false

	var body: some View {
		Button(action: action) {
			Text(title)
				.font(.system(size: 11))
				.underline(hovered)
				.foregroundStyle(DesktopVisualTheme.info)
				.padding(.horizontal, 2)
				.contentShape(Rectangle())
		}
		.buttonStyle(.plain)
		.onHover { hovered = $0 }
		.fixedSize()
	}
}

/// What one session is. How its category came about is behind that row only.
private struct SessionDetailView: View {
	let session: SessionDetailModel
	let copied: SessionCopyResult?
	let copy: (SessionCopyTarget, String) -> Void

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			Text(verbatim: session.title)
				.font(.system(size: 13, weight: .semibold))
				.fixedSize(horizontal: false, vertical: true)
				.frame(minHeight: MenuBarGeometry.line(16))
				.padding(.bottom, 2)
				.accessibilityAddTraits(.isHeader)
			Text(verbatim: session.subtitle)
				.font(.system(size: 11))
				.foregroundStyle(DesktopVisualTheme.dim)
				.fixedSize(horizontal: false, vertical: true)
				.frame(minHeight: 16)
			VStack(alignment: .leading, spacing: 0) {
				fact(t(DesktopCopy.sessionOriginEffective)) {
					Text(verbatim: session.category)
					if session.corrected {
						Text(t(DesktopCopy.sessionOriginCorrected)).font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.dim)
					}
				}
				.accessibilityElement(children: .combine)
				.hint("origin", session.origin)
				fact(t(DesktopCopy.sessionsDuration)) {
					Text(verbatim: session.duration).foregroundStyle(session.duration == "—" ? DesktopVisualTheme.dim : DesktopVisualTheme.text)
				}
				.accessibilityElement(children: .combine)
				fact(t(DesktopCopy.sessionLastActivity)) { Text(verbatim: session.lastActivity) }
					.accessibilityElement(children: .combine)
				fact(t(DesktopCopy.sessionID)) {
					Text(verbatim: session.sessionID).truncationMode(.middle).textSelection(.enabled)
					Button {
						copy(.sessionID, session.sessionID)
					} label: {
						copyIcon
							.font(.system(size: 11))
							.frame(width: 20, height: 20)
							.contentShape(Rectangle())
					}
					.buttonStyle(.plain)
					.padding(.trailing, -4)
					.accessibilityLabel(t(DesktopCopy.sessionCopyID))
				}
			}
			.padding(.top, 8)
			HStack(spacing: 6) {
				Text(t(DesktopCopy.sessionOriginWrong)).font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.dim)
				LinkButton(title: commandTitle) { copy(.command, session.command) }
			}
			.padding(.top, 8)
		}
		.padding(.top, 8)
		.padding(.bottom, 10)
	}

	private func fact(_ label: String, @ViewBuilder value: () -> some View) -> some View {
		HStack(spacing: 12) {
			Text(label).foregroundStyle(DesktopVisualTheme.muted).fixedSize()
			HStack(spacing: 6) { value() }
				.fontWeight(.medium)
				.monospacedDigit()
				.frame(maxWidth: .infinity, alignment: .trailing)
		}
		.font(.system(size: 12))
		.lineLimit(1)
		.frame(minHeight: 30)
		.overlay(alignment: .bottom) { SessionDivider() }
		.contentShape(Rectangle())
	}

	@ViewBuilder
	private var copyIcon: some View {
		if let copied, copied.target == .sessionID {
			Image(systemName: copied.succeeded ? "checkmark" : "exclamationmark.triangle")
				.foregroundStyle(copied.succeeded ? DesktopVisualTheme.good : DesktopVisualTheme.warning)
				// SwiftUI gives a `checkmark…` symbol the selected trait, and
				// the button would report itself selected.
				.accessibilityRemoveTraits(.isSelected)
		} else {
			Image(systemName: "doc.on.doc").foregroundStyle(DesktopVisualTheme.muted)
		}
	}

	private var commandTitle: String {
		guard let copied, copied.target == .command else { return t(DesktopCopy.sessionOriginCopyCommand) }
		return t(copied.succeeded ? DesktopCopy.healthCopied : DesktopCopy.sessionCopyFailed)
	}
}

struct WorkSignalNavigationState: Equatable {
	private(set) var detail: WorkSignalSection?
	private(set) var expandedActivityKind: String?

	init(detail: WorkSignalSection? = nil, expandedActivityKind: String? = nil) {
		self.detail = detail
		self.expandedActivityKind = expandedActivityKind
	}

	mutating func open(_ section: WorkSignalSection) {
		detail = section
		expandedActivityKind = nil
	}

	@discardableResult
	mutating func close() -> WorkSignalSection? {
		let origin = detail
		detail = nil
		expandedActivityKind = nil
		return origin
	}

	mutating func setActivity(_ kind: String, expanded: Bool) {
		expandedActivityKind = expanded ? kind : expandedActivityKind == kind ? nil : expandedActivityKind
	}
}

private enum WorkSignalAccessibilityTarget: Hashable {
	case summary(WorkSignalSection)
	case detailHeading
}

private extension WorkSignalSection {
	var symbol: String {
		switch self {
		case .activity: "chevron.left.forwardslash.chevron.right"
		case .workflow: "doc.text"
		case .tooling: "wrench.and.screwdriver"
		}
	}

	var tint: Color {
		switch self {
		case .activity: DesktopVisualTheme.info
		case .workflow: DesktopVisualTheme.series[1]
		case .tooling: DesktopVisualTheme.accent
		}
	}
}

private struct WorkSignalSummaryCard: View {
	let summary: WorkSignalSummary

	var body: some View {
		VStack(alignment: .leading, spacing: 5) {
			HStack(spacing: 5) {
				Image(systemName: summary.id.symbol)
					.font(.system(size: 11, weight: .semibold))
					.foregroundStyle(summary.id.tint)
					.frame(width: 14)
				Text(summary.title).foregroundStyle(DesktopVisualTheme.muted)
				Spacer(minLength: 0)
				Image(systemName: "chevron.right").font(.system(size: 9)).foregroundStyle(DesktopVisualTheme.dim)
			}
			.font(.system(size: 11))
			.frame(minHeight: MenuBarGeometry.line(14))
			Text(verbatim: summary.value ?? t(DesktopCopy.notCapturedYet))
				.font(.system(size: 12, weight: summary.value == nil ? .medium : .semibold))
				.foregroundStyle(summary.value == nil ? DesktopVisualTheme.dim : DesktopVisualTheme.text)
				.minimumScaleFactor(0.7)
				.frame(minHeight: MenuBarGeometry.line(15))
		}
		.lineLimit(1)
		.padding(.horizontal, 10)
		.padding(.vertical, 10)
		.frame(maxWidth: .infinity, alignment: .leading)
		.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
		.overlay { RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(DesktopVisualTheme.lineSoft, lineWidth: 1) }
		.contentShape(Rectangle())
	}
}

private struct WorkSignalActivityDetail: View {
	let rows: [WorkSignalActivityRow]
	@Binding var navigation: WorkSignalNavigationState

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
				DisclosureGroup(
					isExpanded: Binding(
						get: { navigation.expandedActivityKind == row.id },
						set: { navigation.setActivity(row.id, expanded: $0) }
					)
				) {
					if !row.subrows.isEmpty {
						VStack(alignment: .leading, spacing: 0) {
							ForEach(row.subrows) { subrow in
								HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
									Text(subrow.label)
										.font(.caption)
										.lineLimit(1)
									Spacer()
									Text(subrow.shareText)
										.font(.caption2)
										.foregroundStyle(DesktopVisualTheme.dim)
									Text(subrow.costText)
										.font(.caption.weight(.semibold))
										.monospacedDigit()
								}
								.frame(minHeight: 26)
								.accessibilityElement(children: .combine)
							}
						}
						.padding(.leading, 10)
						.overlay(alignment: .leading) {
							Rectangle().fill(DesktopVisualTheme.line).frame(width: 1)
						}
						.padding(.leading, 8)
					}
				} label: {
					WorkSignalActivityParent(row: row)
				}
				.tint(DesktopVisualTheme.series[row.seriesIndex % DesktopVisualTheme.series.count])
				.accessibilityLabel(row.label)
				.accessibilityValue("\(row.shareText), \(row.costText), \(row.eventsText)")
				.padding(.horizontal, MenuBarGeometry.betweenRows)
				if index < rows.count - 1 {
					Divider().overlay(DesktopVisualTheme.lineSoft)
				}
			}
		}
		.desktopCard(padding: 0)
	}
}

private struct WorkSignalActivityParent: View {
	let row: WorkSignalActivityRow

	var body: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
			HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
				Text(row.label).font(.body).lineLimit(1)
				Spacer()
				Text("\(row.costText) · \(row.eventsText)")
					.font(.caption)
					.foregroundStyle(DesktopVisualTheme.dim)
					.lineLimit(1)
				Text(row.shareText)
					.font(.body.weight(.semibold))
					.monospacedDigit()
					.frame(minWidth: 42, alignment: .trailing)
			}
			GeometryReader { geometry in
				Capsule().fill(DesktopVisualTheme.lineSoft)
				if let share = row.share {
					Capsule()
						.fill(DesktopVisualTheme.series[row.seriesIndex % DesktopVisualTheme.series.count])
						.frame(width: max(0, geometry.size.width * share))
				}
			}
			.frame(height: 5)
			.accessibilityHidden(true)
		}
		.padding(.vertical, MenuBarGeometry.betweenRows)
	}
}

private struct WorkSignalWorkflowDetail: View {
	let metrics: [WorkSignalMetric]
	let topFileText: String
	private let columns = [GridItem(.flexible(), spacing: 6), GridItem(.flexible(), spacing: 6)]

	var body: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			LazyVGrid(columns: columns, alignment: .leading, spacing: 6) {
				ForEach(metrics) { metric in
					VStack(alignment: .leading, spacing: 2) {
						Text(metric.label)
							.font(.caption2)
							.foregroundStyle(DesktopVisualTheme.dim)
						Text(metric.value)
							.font(.title2.weight(.semibold))
							.monospacedDigit()
						if let note = metric.note {
							Text(note)
								.font(.caption2)
								.foregroundStyle(DesktopVisualTheme.dim)
								.fixedSize(horizontal: false, vertical: true)
						}
					}
					.padding(10)
					.frame(maxWidth: .infinity, minHeight: 74, alignment: .topLeading)
					.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 7))
					.accessibilityElement(children: .combine)
				}
			}
			WorkSignalInlineRow(label: t(DesktopCopy.sessionsTopFile), value: topFileText)
		}
	}
}

private struct WorkSignalToolingDetail: View {
	let rows: [WorkSignalToolRow]
	let topMCPText: String

	var body: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			if !rows.isEmpty {
				VStack(alignment: .leading, spacing: 0) {
					ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
						HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
							Text(row.label).font(.body).lineLimit(1)
							Spacer()
							Text(row.callsText)
								.font(.caption)
								.foregroundStyle(DesktopVisualTheme.dim)
								.lineLimit(1)
							Text(row.shareText)
								.font(.body.weight(.semibold))
								.monospacedDigit()
								.frame(minWidth: 50, alignment: .trailing)
						}
						.padding(.horizontal, MenuBarGeometry.betweenRows)
						.frame(minHeight: 32)
						.accessibilityElement(children: .combine)
						if index < rows.count - 1 {
							Divider().overlay(DesktopVisualTheme.lineSoft)
						}
					}
				}
				.desktopCard(padding: 0)
			}
			WorkSignalInlineRow(label: t(DesktopCopy.sessionsTopMCPServer), value: topMCPText)
		}
	}
}

private struct WorkSignalInlineRow: View {
	let label: String
	let value: String

	var body: some View {
		HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
			Text(label)
				.font(.caption)
				.foregroundStyle(DesktopVisualTheme.dim)
			Spacer()
			Text(value)
				.font(.body.weight(.semibold))
				.monospacedDigit()
				.lineLimit(1)
				.truncationMode(.middle)
		}
		.padding(MenuBarGeometry.betweenRows)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 7))
		.accessibilityElement(children: .combine)
	}
}

struct RhythmHoverState: Equatable {
	var hourCellID: String?
	var calendarBucketID: String?

	mutating func setHour(_ id: String, inside: Bool) {
		hourCellID = inside ? id : hourCellID == id ? nil : hourCellID
	}

	mutating func setCalendar(_ id: String, inside: Bool) {
		calendarBucketID = inside ? id : calendarBucketID == id ? nil : calendarBucketID
	}
}

/// A rhythm card's folded row: the whole row is a plain button with a trailing
/// chevron, the chart follows below. A style of the system `DisclosureGroup`
/// (not a button wrapped in an accessibility representation) so VoiceOver gets
/// one `AXDisclosureTriangle` that carries `AXPress`.
private struct RhythmDisclosureStyle: DisclosureGroupStyle {
	func makeBody(configuration: Configuration) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			Button {
				configuration.isExpanded.toggle()
			} label: {
				HStack(spacing: 8) {
					configuration.label
					Image(systemName: configuration.isExpanded ? "chevron.down" : "chevron.right")
						.font(.system(size: 9, weight: .medium))
						.foregroundStyle(DesktopVisualTheme.muted)
						.accessibilityHidden(true)
				}
				.font(.system(size: 11))
				.frame(maxWidth: .infinity, minHeight: 24)
				.contentShape(Rectangle())
			}
			.buttonStyle(.plain)
			if configuration.isExpanded { configuration.content }
		}
	}
}

/// Below the filtered panels, with its own fixed window that neither filter
/// changes.
struct RhythmBlockView: View {
	let block: RhythmBlockModel
	let expansion: SectionExpansion
	@State private var hover = RhythmHoverState()

	init(
		block: RhythmBlockModel,
		initialHover: RhythmHoverState = RhythmHoverState(),
		expansion: @escaping SectionExpansion = { _ in .constant(true) }
	) {
		self.block = block
		self.expansion = expansion
		_hover = State(initialValue: initialHover)
	}

	var body: some View {
		VStack(alignment: .leading, spacing: 10) {
			HStack(alignment: .firstTextBaseline, spacing: 10) {
				HStack(alignment: .firstTextBaseline, spacing: 6) {
					Image(systemName: "clock.arrow.circlepath")
						.font(.system(size: 12, weight: .semibold))
						.foregroundStyle(DesktopVisualTheme.accent)
						.accessibilityHidden(true)
					Text(t(DesktopCopy.rhythmTitle))
						.font(.system(size: 13, weight: .semibold))
						.accessibilityAddTraits(.isHeader)
				}
				Spacer(minLength: 0)
				Text(t(DesktopCopy.rhythmWindow))
					.font(.system(size: 11))
					.foregroundStyle(DesktopVisualTheme.dim)
					.hint("rhythm", [t(DesktopCopy.rhythmScope)])
			}
			.padding(.bottom, 4)
			// The wide row shares its remaining width after the English time range fits.
			let fitPeak = !QuotaIdentityPunctuation.isChinese
			StatGrid(chips: block.figures, fixedWidthChip: fitPeak ? "peak-window" : nil)
			card("rhythm.hour-of-week", title: t(DesktopCopy.rhythmHourOfWeek), note: hoveredHourReadout) {
				hourAxis
				grid
			}
			card("rhythm.calendar", title: t(DesktopCopy.calendarTitle), note: hoveredCalendarReadout) {
				calendarGrid
			}
			StatGrid(chips: block.totals)
		}
		.padding(.top, 14)
		.overlay(alignment: .top) { Rectangle().fill(DesktopVisualTheme.line).frame(height: 1) }
	}

	private func card<Chart: View>(_ id: String, title: String, note: String?, @ViewBuilder chart: @escaping () -> Chart) -> some View {
		// A native disclosure, not a button standing in for one: the system
		// then exposes a single `AXDisclosureTriangle` that takes `AXPress`.
		DisclosureGroup(isExpanded: expansion(id)) {
			VStack(alignment: .leading, spacing: 0) {
				chart()
				legend
			}
		} label: {
			HStack(spacing: 8) {
				Text(title).foregroundStyle(DesktopVisualTheme.muted)
				Text(note ?? "")
					.font(.system(size: 10))
					.monospacedDigit()
					.foregroundStyle(DesktopVisualTheme.dim)
					.lineLimit(1)
					.minimumScaleFactor(0.75)
					.frame(maxWidth: .infinity, alignment: .trailing)
			}
			.accessibilityElement(children: .combine)
			.accessibilityLabel(title)
		}
		.disclosureGroupStyle(RhythmDisclosureStyle())
		.panelCard()
		.transaction { $0.animation = nil }
	}

	private var legend: some View {
		HStack(spacing: 6) {
			Text(t(DesktopCopy.rhythmLow))
			HStack(spacing: 2) {
				ForEach(DesktopVisualTheme.levels.indices, id: \.self) { level in
					RoundedRectangle(cornerRadius: 2).fill(DesktopVisualTheme.levels[level]).frame(width: 10, height: 10)
				}
			}
			Text(t(DesktopCopy.rhythmHigh))
		}
		.font(.system(size: 10))
		.foregroundStyle(DesktopVisualTheme.dim)
		.frame(maxWidth: .infinity, alignment: .trailing)
		.padding(.top, 6)
		.accessibilityHidden(true)
	}

	private var hourAxis: some View {
		HStack(spacing: 0) {
			ForEach(Array(["00", "06", "12", "18", "24"].enumerated()), id: \.offset) { index, mark in
				if index > 0 { Spacer(minLength: 0) }
				Text(verbatim: mark)
			}
		}
		.font(.system(size: 10))
		.foregroundStyle(DesktopVisualTheme.dim)
		.padding(.leading, 26)
		.padding(.bottom, 3)
		.accessibilityHidden(true)
	}

	private var hoveredHourReadout: String? {
		guard let id = hover.hourCellID,
			let cell = block.cells.first(where: { $0.id == id })
		else {
			return nil
		}
		return "\(DesktopFormat.weekday(mondayBased: cell.weekday)) \(DesktopFormat.hourRange(cell.hour)) · \(DesktopFormat.tokens(cell.tokens)) · \(cell.cost)"
	}

	private var hoveredCalendarReadout: String? {
		guard let id = hover.calendarBucketID,
			let bucket = block.calendar.first(where: { $0.id == id })
		else {
			return nil
		}
		return "\(bucket.label) · \(DesktopFormat.tokens(bucket.tokens)) · \(bucket.cost)"
	}

	private var grid: some View {
		VStack(alignment: .leading, spacing: 3) {
			ForEach(0 ..< 7, id: \.self) { weekday in
				HStack(spacing: 4) {
					Text(DesktopFormat.veryShortWeekday(mondayBased: weekday))
						.font(.system(size: 10))
						.foregroundStyle(DesktopVisualTheme.dim)
						.frame(width: 22, height: MenuBarGeometry.line(12), alignment: .leading)
					HStack(spacing: 2) {
						ForEach(block.cells.filter { $0.weekday == weekday }) { cell in
							step(level: cell.level, outlined: hover.hourCellID == cell.id)
								.onHover { inside in hover.setHour(cell.id, inside: inside) }
								.accessibilityLabel(cell.accessibilityLabel)
								.accessibilityValue(cell.accessibilityValue)
						}
					}
				}
			}
		}
	}

	private func step(level: Int, outlined: Bool) -> some View {
		RoundedRectangle(cornerRadius: 2)
			.fill(DesktopVisualTheme.levels[level])
			.overlay {
				if outlined { RoundedRectangle(cornerRadius: 2).stroke(DesktopVisualTheme.text, lineWidth: 1) }
			}
			.aspectRatio(1, contentMode: .fit)
			.frame(maxWidth: .infinity)
			.contentShape(Rectangle())
	}

	private var calendarGrid: some View {
		let maximum = max(1, block.calendar.map(\.tokens).max() ?? 1)
		return LazyVGrid(
			columns: Array(repeating: GridItem(.flexible(minimum: 1), spacing: 3), count: 18),
			spacing: 3
		) {
			ForEach(block.calendar) { bucket in
				step(level: Self.level(bucket.tokens, of: maximum), outlined: hover.calendarBucketID == bucket.id)
					.onHover { inside in hover.setCalendar(bucket.id, inside: inside) }
					.accessibilityLabel(bucket.label)
					.accessibilityValue(bucket.accessibilityValue)
			}
		}
	}

	static func level(_ tokens: Int64, of maximum: Int64) -> Int {
		tokens <= 0 ? 0 : min(5, max(1, Int((Double(tokens) / Double(maximum) * 5).rounded(.up))))
	}
}

/// What a window's row says about its reading, in the order the row prefers
/// (quota-stability ux/menubar.md).
enum QuotaReadingState: Equatable {
	/// Its reset has passed: the figure belongs to the last period.
	case pending
	/// The rest of the client recovered from a failure, this window did not.
	case last
	case expired
	case unreported

	var text: String {
		switch self {
		case .pending: t(DesktopCopy.quotaPending)
		case .last: t(DesktopCopy.quotaLastReading)
		case .expired: t(DesktopCopy.quotaReadingExpired)
		case .unreported: t(DesktopCopy.quotaNoPercentage)
		}
	}
}

extension DesktopSubscriptionWindowV1 {
	fileprivate var resetDate: Date? { resetsAt.flatMap(DesktopFormat.timestamp) }

	/// The planned update plus the whole round allowed for it.
	fileprivate var missedRoundAt: Date? {
		let display = displayFacts
		guard let interval = display.effectiveIntervalSeconds, interval > 0 else { return nil }
		return display.expectedUpdateAt.flatMap(DesktopFormat.timestamp)?.addingTimeInterval(TimeInterval(interval))
	}
}

extension DesktopSubscriptionClientV1 {
	/// The card already says the update failed, so its rows do not also expire.
	/// Once part of the client recovered, each row is marked by itself. The
	/// producer says so even when the row that did not recover has passed its
	/// reset and is no longer a last reading.
	private var wholeUpdateFailed: Bool { failure != nil && delivery?.partial != true }

	func readingState(of window: DesktopSubscriptionWindowV1, now: Date) -> QuotaReadingState? {
		if window.displayFacts.previousPeriod || window.resetDate.map({ $0 <= now }) == true { return .pending }
		if window.displayFacts.lastReading { return .last }
		if window.displayFacts.expired || !wholeUpdateFailed && window.missedRoundAt.map({ $0 <= now }) == true { return .expired }
		return window.usedPercent == nil ? .unreported : nil
	}

	/// The first moment after `now` at which a row's state changes by itself. A
	/// missed round changes nothing in a row that already has a stronger state.
	func nextReadingStateChange(after now: Date) -> Date? {
		windows.flatMap { window -> [Date] in
			let state = readingState(of: window, now: now)
			return [window.resetDate, window.missedRoundAt].compactMap { $0 }
				.filter { $0 > now && readingState(of: window, now: $0) != state }
		}.min()
	}

	/// The first moment after `now` at which anything on the card reads
	/// differently. An age and a countdown turn over a whole number of minutes
	/// from the time they are measured against.
	func nextChange(after now: Date) -> Date? {
		let times = [observedAt] + windows.flatMap { [$0.observedAt, $0.resetsAt] }
		let minutes = times.compactMap { $0.flatMap(DesktopFormat.timestamp) }.map { time in
			time.addingTimeInterval(((now.timeIntervalSince(time) / 60).rounded(.down) + 1) * 60)
		}
		return (minutes + [nextReadingStateChange(after: now)].compactMap { $0 }).min()
	}

	/// The figures stand under the client's name alone. The sign-in counts as
	/// theirs only while it is confirmed and still current.
	func quotaIsUnconfirmed(now: Date, expiredDeadline: Date? = nil) -> Bool {
		guard !windows.isEmpty else { return false }
		return !attributionConfirmed
			|| identity.value != nil && !quotaAssociationConfirmed(now: now, expiredDeadline: expiredDeadline)
	}
}

struct QuotaPanelView: View {
	let clients: [DesktopSubscriptionClientV1]
	/// Selected clients whose record could not be verified.
	let withheldClients: [String]
	/// Nothing in the section could be verified, so no card is shown.
	let isUnavailable: Bool
	/// Whether the popover around the panel is open. Read while drawing, so an
	/// opening draws the panel again at the current time.
	var isOpen: () -> Bool = { true }
	var clock: () -> Date = { Date() }
	@State private var credits: CreditsFlyoutController
	/// The sign-in deadline each open card has already passed, by client. The
	/// pill and the identity area withdraw together.
	@State private var expiredDeadlines: [String: Date] = [:]
	/// Counts the redraws for the clock alone, which tells nobody that it moved.
	@State private var clockRedraws = 0

	init(clients: [DesktopSubscriptionClientV1], withheldClients: [String] = [], isUnavailable: Bool = false,
	     isOpen: @escaping () -> Bool = { true }, clock: @escaping () -> Date = { Date() }, credits: CreditsFlyoutController? = nil) {
		self.clients = clients
		self.withheldClients = withheldClients
		self.isUnavailable = isUnavailable
		self.isOpen = isOpen
		self.clock = clock
		_credits = State(initialValue: credits ?? CreditsFlyoutController())
	}

	private struct ClockKey: Equatable {
		let clients: [DesktopSubscriptionClientV1]
		let isOpen: Bool
	}

	private var drawnTime: Date {
		_ = clockRedraws
		return clock()
	}

	var body: some View {
		let now = drawnTime
		let isOpen = self.isOpen()
		VStack(alignment: .leading, spacing: 8) {
			if isUnavailable {
				PanelNote(text: t(DesktopCopy.quotaTemporarilyUnavailable))
			} else if clients.isEmpty, withheldClients.isEmpty {
				PanelNote(text: t(DesktopCopy.quotaNoWindows))
			} else {
				ForEach(cardOrder, id: \.self) { name in
					if let client = clients.first(where: { $0.client == name }) { clientCard(client, now: now) } else { withheldCard(name) }
				}
			}
		}
		.onChange(of: clients) { previous, current in
			guard let client = credits.openClient,
				previous.first(where: { $0.client == client }) != current.first(where: { $0.client == client })
			else { return }
			credits.close()
		}
		// An open panel follows the clock: ages, countdowns, and a row's words
		// and colours at its reset or missed round. Nothing is queried for it.
		// The popover keeps this view while it is closed and SwiftUI need not
		// report that as disappearing, so the popover's own state stops it.
		.task(id: ClockKey(clients: clients, isOpen: isOpen)) {
			guard isOpen else { return }
			while true {
				let now = clock()
				guard let next = clients.compactMap({ $0.nextChange(after: now) }).min() else { return }
				do { try await Task.sleep(for: .seconds(max(1, next.timeIntervalSince(now)))) } catch { return }
				clockRedraws += 1
			}
		}
		.onDisappear(perform: credits.close)
	}

	private var cardOrder: [String] {
		let names = clients.map(\.client)
		guard !withheldClients.isEmpty else { return names }
		return DesktopSubscriptionClientV1.supportedClients.filter { names.contains($0) || withheldClients.contains($0) }
	}

	enum CardRow: Hashable {
		case empty, failure, manualHint, unconfirmed, window(Int), officialResets, observedReset, credits, planNotice, signIn
	}

	func cardRows(_ client: DesktopSubscriptionClientV1, now: Date = Date(), expiredDeadline: Date? = nil) -> [CardRow] {
		guard !readingIsOff(client) else { return [.empty] }
		let showsCredits = client.client == "antigravity" && client.creditsReported == true && client.creditsSource == "antigravity_credits"
		// The title line already says why there are no figures. What belongs to
		// figures or to their account is not shown beside that.
		if titleWord(client) != nil {
			guard client.applicable else { return [] }
			guard withdrawnLabel(client) == nil else { return [.signIn] }
			guard primaryReason(client) == .neverProbed else { return client.failure == nil ? [.signIn] : [.failure, .signIn] }
			return client.client == "antigravity" ? [.manualHint, .signIn] : [.signIn]
		}
		// The name, the plan and Credits belong to an account; unconfirmed
		// figures are not shown beside them.
		let unconfirmed = client.quotaIsUnconfirmed(now: now, expiredDeadline: expiredDeadline)
		var rows: [CardRow] = []
		if primaryReason(client) != nil {
			rows.append(.empty)
		} else {
			if client.failure != nil { rows.append(.failure) }
			if unconfirmed { rows.append(.unconfirmed) }
			rows.append(contentsOf: client.windows.indices.map(CardRow.window))
		}
		if client.resetAllowance?.remaining != nil { rows.append(.officialResets) }
		if client.observedResetAt != nil { rows.append(.observedReset) }
		guard !unconfirmed else { return rows }
		if showsCredits { rows.append(.credits) }
		if primaryReason(client) == nil, planUnavailableLabel(client) != nil { rows.append(.planNotice) }
		rows.append(.signIn)
		return rows
	}

	/// A selected client without a verifiable record keeps its card and says so
	/// there; the other cards are not affected.
	private func withheldCard(_ name: String) -> some View {
		VStack(alignment: .leading, spacing: 9) {
			HStack(alignment: .center, spacing: 8) {
				clientName(name)
				Spacer(minLength: 4)
				titleState(t(DesktopCopy.quotaTemporarilyUnavailable))
			}
			.frame(minHeight: MenuBarGeometry.line(16))
		}
		.panelCard()
	}

	/// Stands in the title line where a card with figures shows their age.
	private func titleState(_ word: String) -> some View {
		Text(word).font(.system(size: 12, weight: .medium)).foregroundStyle(DesktopVisualTheme.muted)
			.lineLimit(1).fixedSize()
			.accessibilityElement(children: .ignore)
			.accessibilityLabel(word)
	}

	private func clientName(_ name: String) -> some View {
		Text(DesktopPresentationModelV1.clientDisplayLabel(name))
			.font(.system(size: 12, weight: .bold)).foregroundStyle(DesktopVisualTheme.muted)
			.lineLimit(1).fixedSize().layoutPriority(3)
	}

	private func noteLine(_ text: String) -> some View {
		Text(text).font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim)
			.accessibilityElement(children: .ignore)
			.accessibilityLabel(text)
	}

	private func clientCard(_ client: DesktopSubscriptionClientV1, now: Date) -> some View {
		let header = headerCaption(client, now: now)
		let expiredDeadline = expiredDeadlines[client.client]
		let rows = cardRows(client, now: now, expiredDeadline: expiredDeadline)
		return VStack(alignment: .leading, spacing: 9) {
			HStack(alignment: .center, spacing: 8) {
				clientName(client.client)
				if let pill = planPill(client, now: now, expiredDeadline: expiredDeadline) {
					Text(verbatim: pill.text ?? "")
						.font(.system(size: 10, weight: .medium)).foregroundStyle(DesktopVisualTheme.muted)
						.lineLimit(1).truncationMode(.tail)
						.padding(.horizontal, 6).padding(.vertical, 1)
						.overlay { Capsule().strokeBorder(DesktopVisualTheme.lineSoft, lineWidth: 1) }
						.accessibilityElement(children: .ignore)
						.accessibilityLabel(pill.help)
						.hint("plan-\(client.client)", pill.help == pill.text ? [] : [pill.help])
				}
				Spacer(minLength: 4).layoutPriority(-1)
				if let word = titleWord(client) {
					titleState(word)
				} else {
					readingCaption(header, hintID: "read-\(client.client)").font(.system(size: 10, weight: .semibold))
						.multilineTextAlignment(.trailing).layoutPriority(2)
				}
			}
			.frame(minHeight: MenuBarGeometry.line(16))
			ForEach(rows, id: \.self) { row in
				switch row {
				case .empty:
					if primaryReason(client) == .probeDisabled {
						QuotaMissingRow(label: t(DesktopCopy.quotaTitle), value: t(DesktopCopy.quotaNotRead),
							reason: t(DesktopCopy.quotaReasonProbeDisabled))
					} else {
						QuotaMissingRow(label: t(DesktopCopy.quotaNoWindows), value: t(DesktopCopy.quotaUnavailable),
							reason: t(DesktopCopy.quotaReasonNotReported))
					}
				case .failure:
					noteLine(t(DesktopCopy.quotaUpdateFailed))
				case .manualHint:
					PanelNote(text: t(DesktopCopy.quotaAntigravityManualHint))
				case .unconfirmed:
					noteLine(t(DesktopCopy.quotaUnconfirmed))
				case .planNotice:
					if let notice = planUnavailableLabel(client) {
						QuotaMissingRow(label: t(DesktopCopy.quotaPlan), value: t(DesktopCopy.quotaUnavailable), reason: notice)
					}
				case let .window(index):
					windowRow(client, at: index, now: now)
				case .officialResets:
					if let allowance = client.resetAllowance, let remaining = allowance.remaining {
						QuotaSeparatedSection {
							AllowanceRow(client: client.client, credits: allowance.credits, value: allowanceSummary(remaining),
								now: now, flyout: credits)
						}
					}
				case .observedReset:
					if let observed = client.observedResetAt {
						QuotaSeparatedSection {
							QuotaResetRow(label: t(DesktopCopy.quotaLocallyObservedReset), value: DesktopFormat.ago(observed, now: now))
						}
					}
				case .credits:
					let label = t(DesktopCopy.quotaCredits)
					let value = t(DesktopCopy.quotaCreditsReported)
					let source = t(DesktopCopy.quotaSourceAntigravityCredits)
					QuotaSeparatedSection {
						QuotaResetRow(label: label, value: value)
							.accessibilityElement(children: .ignore)
							.accessibilityLabel([label, value, source].joined(separator: " · "))
							.hint("credits-\(client.client)", [source])
					}
				case .signIn:
					QuotaIdentitySection(client: client, accountOnly: titleWord(client) != nil, now: now, clock: clock, expiredDeadline: Binding(
						get: { expiredDeadlines[client.client] }, set: { expiredDeadlines[client.client] = $0 }
					))
				}
			}
		}
		.panelCard()
	}

	/// The countdown, or the word for a reset the source did not report. Past
	/// its reset a window has none: its row shows the last period instead.
	func windowResetLabel(_ window: DesktopSubscriptionWindowV1, now: Date = Date(), spoken: Bool = false) -> String? {
		guard let reset = window.resetDate else { return t(DesktopCopy.quotaResetUnknown) }
		let remaining = reset.timeIntervalSince(now)
		guard remaining > 0 else { return nil }
		return t(DesktopCopy.quotaResetsIn, DesktopFormat.quotaCountdown(seconds: remaining, spoken: spoken))
	}

	private func windowRow(_ client: DesktopSubscriptionClientV1, at index: Int, now: Date) -> some View {
		let windows = client.windows
		let window = windows[index]
		// Equal spans can have model names that truncate to the same prefix.
		// Show the position only when the full label is already duplicated or
		// the model must be truncated beside the span.
		let ordinal = windowOrdinal(windows, at: index)
		let fullLabel = QuotaWindowName.distinct(windows, at: index, span: windowSpan, translate: { t($0) })
		let state = client.readingState(of: window, now: now)
		let value = quotaPercentText(window.usedPercent)
		return VStack(alignment: .leading, spacing: 3) {
			VStack(alignment: .leading, spacing: 5) {
				// A long name gives way first; the figures keep their line.
				ViewThatFits(in: .horizontal) {
					HStack(alignment: .firstTextBaseline, spacing: 0) {
						fullWindowLabel(fullLabel).fixedSize(horizontal: true, vertical: false)
						Spacer(minLength: 8)
						windowValues(window, state: state, percent: value, now: now).fixedSize(horizontal: true, vertical: false)
					}
					HStack(alignment: .firstTextBaseline, spacing: 8) {
						truncatedWindowLabel(window, fullLabel: fullLabel, suffix: ordinal, hintID: "window-\(client.client)-\(index)")
							.frame(maxWidth: .infinity, alignment: .leading)
						windowValues(window, state: state, percent: value, now: now).fixedSize(horizontal: true, vertical: false)
					}
				}
				.font(.system(size: 12))
				.frame(minHeight: MenuBarGeometry.line(15))
				if state != .pending {
					QuotaWindowBar(usedPercent: window.usedPercent, isExpired: state == .expired)
						.accessibilityLabel(fullLabel)
						.accessibilityValue(value)
				}
			}
			if let caption = windowCaption(client, window, now: now) {
				readingCaption(caption, hintID: "window-read-\(client.client)-\(index)").font(.system(size: 10))
			}
		}
	}

	func windowOrdinal(_ windows: [DesktopSubscriptionWindowV1], at index: Int) -> String {
		QuotaWindowName.ordinal(windows, at: index, span: windowSpan)
	}

	private func fullWindowLabel(_ label: String) -> some View {
		Text(verbatim: label).foregroundStyle(DesktopVisualTheme.text)
			.lineLimit(1).accessibilityLabel(label)
	}

	private func truncatedWindowLabel(_ window: DesktopSubscriptionWindowV1, fullLabel: String, suffix: String, hintID: String) -> some View {
		HStack(spacing: 0) {
			if let name = window.label, !name.isEmpty {
				Text(verbatim: QuotaWindowName.ownLabels.contains(name) ? t(name) : name).lineLimit(1).truncationMode(.tail)
				Text(verbatim: " · " + windowSpan(window) + suffix).fixedSize()
			} else {
				Text(verbatim: fullLabel).lineLimit(1)
			}
		}
		.foregroundStyle(DesktopVisualTheme.text)
		.accessibilityElement(children: .ignore)
		.accessibilityLabel(fullLabel)
		.hint(hintID, [fullLabel])
	}

	@ViewBuilder
	private func windowValues(_ window: DesktopSubscriptionWindowV1, state: QuotaReadingState?, percent: String, now: Date) -> some View {
		if state == .pending {
			Text(verbatim: t(DesktopCopy.quotaLastPeriod, percent))
				.font(.system(size: 12, weight: .semibold, design: .default).monospacedDigit())
				.foregroundStyle(DesktopVisualTheme.muted)
				.lineLimit(1)
		} else {
			HStack(alignment: .firstTextBaseline, spacing: 8) {
				if let countdown = windowResetLabel(window, now: now) {
					Text(countdown).fontWeight(.medium).foregroundStyle(DesktopVisualTheme.muted)
						.monospacedDigit().lineLimit(1)
						.accessibilityElement(children: .ignore)
						.accessibilityLabel(windowResetLabel(window, now: now, spoken: true) ?? countdown)
				}
				Text(verbatim: percent)
					.font(.system(size: 12, weight: .semibold, design: .default).monospacedDigit())
					.foregroundStyle(DesktopVisualTheme.text)
					.lineLimit(1)
					.truncationMode(.head)
					.frame(width: 52, alignment: .trailing)
			}
		}
	}

	/// Under every row: its state, when it has one, and its own reading time. A
	/// producer without times for each window gave them all the client's.
	func windowCaption(_ client: DesktopSubscriptionClientV1, _ window: DesktopSubscriptionWindowV1, now: Date = Date()) -> ReadingCaption? {
		let state = client.readingState(of: window, now: now)?.text
		guard let observedAt = window.observedAt ?? client.observedAt else {
			return state.map { ReadingCaption(time: $0, source: nil) }
		}
		let source = window.observedAt == nil ? window.source ?? client.source : window.source
		return ReadingCaption(time: DesktopFormat.readingAge(observedAt, now: now), source: source.flatMap(sourceLabel), state: state)
	}

	func allowanceSummary(_ remaining: Int) -> String {
		t(DesktopCopy.quotaLeft, Int64(remaining))
	}

	// An explicit plan_display controls its notice. Only legacy snapshots
	// without that key use plan_reason.
	func planUnavailableLabel(_ client: DesktopSubscriptionClientV1) -> String? {
		switch client.planDisplay {
		case .absent:
			guard client.plan == nil, let reason = client.planReason, reason != .notReported else { return nil }
			return reasonLabel(reason)
		case .null:
			return nil
		case .value:
			let plan = QuotaPlanPresentation.make(client.planDisplay, legacyPlan: nil)
			if let plan, plan.conflict { return t(DesktopCopy.quotaPlanDisplayConflict) }
			return plan?.missingReason == .unsafeValue ? t(DesktopCopy.quotaReasonPlanUnsafe) : nil
		}
	}

	/// The header pill (ux/menubar.md 「套餐的位置」): the quota side's compact
	/// plan name, else the signed-in account's while it is known to be the
	/// account behind this quota. Unconfirmed figures have none.
	func planPill(_ client: DesktopSubscriptionClientV1, now: Date = Date(), expiredDeadline: Date? = nil) -> QuotaPlanPresentation? {
		guard titleWord(client) == nil, !client.quotaIsUnconfirmed(now: now, expiredDeadline: expiredDeadline) else { return nil }
		return QuotaPlanPresentation.pill(client, now: now, expiredDeadline: expiredDeadline)
	}

	private func readingIsOff(_ client: DesktopSubscriptionClientV1) -> Bool {
		client.failure == .probeDisabled || withdrawalReason(client) == .probeDisabled
	}

	private func withdrawalReason(_ client: DesktopSubscriptionClientV1) -> DesktopQuotaWithdrawalV1.Reason? {
		client.delivery?.kind == .withdrawal ? client.delivery?.reason : nil
	}

	/// Why the client's figures were taken away. Nil when none were: reading is
	/// off, the route cannot be read, or nothing has been read yet.
	func withdrawnLabel(_ client: DesktopSubscriptionClientV1) -> String? {
		guard !readingIsOff(client) else { return nil }
		switch withdrawalReason(client) {
		case .contextChanged: return t(DesktopCopy.quotaAccountChanged)
		case .signedOut: return t(DesktopCopy.quotaSignedOut)
		case .identityKeyReset: return t(DesktopCopy.quotaAwaitingVerification)
		case .nonSubscription, .notOfficial, .routeConflict: return t(DesktopCopy.quotaNoSubscription)
		case .routeUnknown, .probeDisabled, .notSelected, .unrecognized, nil: break
		}
		if let context = client.quotaContext.value {
			switch context.reason {
			case .contextChanged: return t(DesktopCopy.quotaAccountChanged)
			case .signedOut: return t(DesktopCopy.quotaSignedOut)
			case .identityKeyReset: return t(DesktopCopy.quotaAwaitingVerification)
			case .nonSubscription: return t(DesktopCopy.quotaNoSubscription)
			case .unrecognized: return t(DesktopCopy.quotaTemporarilyUnavailable)
			}
		}
		if client.applicable {
			return client.windows.isEmpty && client.failure == .signedOut ? t(DesktopCopy.quotaSignedOut) : nil
		}
		switch client.applicableReason {
		case .routeUnknown: return nil
		case .signedOut: return t(DesktopCopy.quotaSignedOut)
		default: return t(DesktopCopy.quotaNoSubscription)
		}
	}

	/// What a card without figures says in its title line: why they were taken
	/// away, or that there are none yet. Nil with figures, and for the two cards
	/// that keep a row of their own instead: reading is off, and a successful
	/// answer without windows.
	func titleWord(_ client: DesktopSubscriptionClientV1) -> String? {
		if let withdrawn = withdrawnLabel(client) { return withdrawn }
		switch primaryReason(client) {
		case nil, .probeDisabled, .notReported: return nil
		default: return t(withdrawalReason(client) == nil ? DesktopCopy.quotaNoReading : DesktopCopy.quotaTemporarilyUnavailable)
		}
	}

	// Codex PR #5 fifth review, P2: a successful probe that legitimately
	// returns no windows (e.g. Codex's explicit-empty `rateLimitsByLimitId:
	// {}`) has a current `observedAt` and no `failure`; defaulting it to
	// `.neverProbed` would contradict that successful observation and hide
	// the intended `.notReported` state. `observedAt` distinguishes the two.
	func primaryReason(_ client: DesktopSubscriptionClientV1) -> DesktopQuotaReasonV1? {
		if readingIsOff(client) { return .probeDisabled }
		if !client.applicable { return client.applicableReason ?? .notOfficial }
		if client.windows.isEmpty {
			if client.failure == nil, client.applicableReason == .routeUnknown || withdrawalReason(client) == .routeUnknown { return .routeUnknown }
			return client.failure ?? (client.observedAt != nil ? .notReported : .neverProbed)
		}
		return nil
	}
	/// Why a plan is missing. Nil where the card's own word already says it.
	private func reasonLabel(_ reason: DesktopQuotaReasonV1) -> String? {
		switch reason {
		case .notReported: t(DesktopCopy.quotaReasonNotReported)
		case .notOfficial, .neverProbed, .nonSubscription, .routeConflict, .routeUnknown: nil
		case .probeFailed, .parseFailed: t(DesktopCopy.quotaUpdateFailed)
		case .notConsented: t(DesktopCopy.quotaReasonNotConsented)
		case .probeDisabled: t(DesktopCopy.quotaReasonProbeDisabled)
		case .signedOut: t(DesktopCopy.quotaIdentitySignedOut)
		case .unrecognized: t(DesktopCopy.quotaUnavailable)
		}
	}
	func windowLabel(_ window: DesktopSubscriptionWindowV1) -> String {
		QuotaWindowName.make(label: window.label, span: windowSpan(window), translate: { t($0) })
	}

	private func windowSpan(_ window: DesktopSubscriptionWindowV1) -> String {
		quotaWindowSpanText(window.windowMinutes) ?? t(DesktopCopy.quotaUnavailable)
	}

	// Codex PR #5 ninth review, P2: a structured Claude observation can
	// carry a fractional usedPercent, and a flat "%.0f%%" rounds a value
	// like 89.6 up to the displayed "90%" even though the progress bar's
	// tint just above and the CLI's own threshold both still correctly
	// treat it as below 90 -- the displayed figure must not claim a
	// boundary the value has not actually crossed.
	func quotaPercentText(_ value: Double?) -> String {
		guard let value else { return "—" }
		if abs(value.rounded() - value) < 0.05 { return String(format: "%.0f%%", value) }
		return String(format: "%.1f%%", value)
	}
	private func sourceLabel(_ source: DesktopQuotaSourceV1) -> String? {
		switch source {
		case .codexAppServer: t(DesktopCopy.quotaSourceCodexAppServer)
		case .claudeStatusLine: t(DesktopCopy.quotaSourceClaudeStatusLine)
		case .claudeUsageProse: t(DesktopCopy.quotaSourceClaudeUsageProse)
		case .claudeLocalCache: t(DesktopCopy.quotaSourceClaudeLocalCache)
		case .antigravityStatusLine: t(DesktopCopy.quotaSourceAntigravityStatusline)
		case .antigravityQuota: t(DesktopCopy.quotaSourceAntigravityQuota)
		case .unrecognized: nil
		}
	}
	struct ReadingCaption: Equatable {
		let time: String
		let source: String?
		var state: String?

		var text: String { [state, time].compactMap { $0 }.joined(separator: " · ") }
		var help: String { [state, source, time].compactMap { $0 }.joined(separator: " · ") }
	}

	/// The title line's right side: the newest reading's age, or `—` without
	/// one. A failed attempt's own time is not a reading time.
	func headerCaption(_ client: DesktopSubscriptionClientV1, now: Date = Date()) -> ReadingCaption {
		guard client.applicable, !readingIsOff(client), withdrawnLabel(client) == nil, let observedAt = client.observedAt,
			!client.windows.isEmpty || client.client != "antigravity" && client.failure == nil else {
			return ReadingCaption(time: "—", source: nil)
		}
		return ReadingCaption(time: DesktopFormat.readingAge(observedAt, now: now), source: client.source.flatMap(sourceLabel))
	}

	private func readingCaption(_ caption: ReadingCaption, hintID: String) -> some View {
		Text(verbatim: caption.text).foregroundStyle(caption.state == nil ? DesktopVisualTheme.dim : DesktopVisualTheme.muted)
			.accessibilityElement(children: .ignore)
			.accessibilityLabel(caption.help)
			.hint(hintID, caption.help == caption.text ? [] : [caption.help])
	}
}

/// The remaining resets; the pointer or the keyboard opens the details of each.
private struct AllowanceRow: View {
	let client: String
	let credits: [DesktopResetCreditV1]
	let value: String
	let now: Date
	let flyout: CreditsFlyoutController
	@Environment(\.panelSize) private var panelSize
	@FocusState private var focused: Bool
	@State private var anchor = CreditsFlyoutController.Anchor()

	var body: some View {
		let row = QuotaResetRow(label: t(DesktopCopy.quotaOfficialResets), value: value, showsChevron: !credits.isEmpty)
			.accessibilityElement(children: .ignore)
			.accessibilityLabel(t(DesktopCopy.quotaOfficialResets))
			.accessibilityValue(([value] + credits.map { CreditPresentation($0, now: now).spoken }).joined(separator: ". "))
		if credits.isEmpty {
			row
		} else {
			row
				.contentShape(Rectangle())
				.background(flyout.openClient == client ? DesktopVisualTheme.surfaceRaised : .clear)
				.background(CreditsAnchorView(anchor: anchor))
				.onGeometryChange(for: CGRect.self) { $0.frame(in: .named(HintSurface.space)) } action: { frame in
					anchor.frame = frame
					if flyout.openClient == client { flyout.close() }
				}
				.onHover { if $0 { open() } }
				.focusable()
				.focusEffectDisabled()
				.focused($focused)
				.onChange(of: focused) { _, focused in
					flyout.holds = focused
					if focused { open() }
				}
		}
	}

	private func open() {
		flyout.open(client: client, credits: credits, anchor: anchor, panel: panelSize, now: now)
	}
}

/// The thin quota meter, with a genuinely empty track at zero.
struct QuotaWindowBar: View {
	let usedPercent: Double?
	/// An expired figure keeps its length but raises no live alert.
	var isExpired = false

	var body: some View {
		GeometryReader { track in
			ZStack(alignment: .leading) {
				Capsule().fill(DesktopVisualTheme.surfaceEmphasis)
				if let usedPercent, usedPercent > 0 {
					Capsule().fill(fillColor).frame(width: track.size.width * usedPercent / 100)
				}
			}
		}
		.frame(height: 4)
		.clipShape(Capsule())
		.opacity(isExpired ? 0.65 : 1)
		.accessibilityRepresentation {
			if let usedPercent { ProgressView(value: usedPercent, total: 100) }
			else { Text("—") }
		}
	}

	private var fillColor: Color {
		switch isExpired ? QuotaTone.neutral : QuotaTone(usedPercent: usedPercent) {
		case .neutral: DesktopVisualTheme.series[0]
		case .elevated: DesktopVisualTheme.series[1]
		case .warning: DesktopVisualTheme.warning
		}
	}
}

struct QuotaResetRow: View {
	let label: String
	let value: String
	var showsChevron = false

	var body: some View {
		HStack(alignment: .firstTextBaseline, spacing: 8) {
			Text(label).foregroundStyle(DesktopVisualTheme.muted)
			Spacer(minLength: 0)
			Text(value).fontWeight(.semibold).foregroundStyle(DesktopVisualTheme.text)
				.monospacedDigit().lineLimit(1)
				.padding(.trailing, showsChevron ? 10 : 0)
				// The disclosure sits beside the value without contributing a baseline.
				.overlay(alignment: .trailing) {
					if showsChevron {
						Image(systemName: "chevron.right").font(.system(size: 8, weight: .semibold))
							.foregroundStyle(DesktopVisualTheme.dim).accessibilityHidden(true)
					}
				}
		}
		.font(.system(size: 12))
		.frame(minHeight: MenuBarGeometry.line(15))
	}
}

private struct QuotaSeparatedSection<Content: View>: View {
	@ViewBuilder let content: Content

	var body: some View {
		VStack(alignment: .leading, spacing: 9) {
			Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1)
			content
		}
	}
}

/// The span as the app's catalog writes it, for the card and notifications.
func quotaWindowSpanText(_ minutes: Int?) -> String? {
	QuotaWindowSpan(minutes: minutes).map { t($0.key, $0.count) }
}

/// Anything missing from the card: what, the word for why, and the reason.
struct QuotaMissingRow: View {
	let label: String
	let value: String
	let reason: String

	var body: some View {
		QuotaSeparatedSection {
			VStack(alignment: .leading, spacing: 2) {
				HStack(alignment: .firstTextBaseline, spacing: 8) {
					Text(label).foregroundStyle(DesktopVisualTheme.muted)
					Spacer(minLength: 0)
					Text(value).fontWeight(.medium).foregroundStyle(DesktopVisualTheme.dim)
				}
				.font(.system(size: 12))
				.frame(minHeight: MenuBarGeometry.line(15))
				Text(reason)
					.font(.system(size: 10))
					.foregroundStyle(DesktopVisualTheme.dim)
					.fixedSize(horizontal: false, vertical: true)
			}
			.accessibilityElement(children: .ignore)
			.accessibilityLabel([label, value, reason].joined(separator: QuotaIdentityPunctuation.comma))
		}
	}
}

/// One plan projection as the quota card presents it (subscription-account-identity
/// A4 consumer table). `.absent` is the only key state that falls back to the
/// legacy raw `plan`; an explicit null shows nothing.
struct QuotaPlanPresentation: Equatable {
	let text: String?
	let fullName: String?
	let help: String
	let conflict: Bool
	let missing: Bool
	let missingReason: DesktopPlanDisplayV1.Reason?
	/// claude-local-quota A3: an unmapped claude_local_config plan shows both
	/// safe raw values joined by " · "; its spoken name is the full help text
	/// so both values are announced, and only this line may wrap.
	var rawPair = false
	var speech: String? { rawPair ? help : fullName }

	static func make(_ field: WireField<DesktopPlanDisplayV1>, legacyPlan: String?) -> Self? {
		switch field {
		case .absent:
			guard let legacyPlan, !legacyPlan.isEmpty else { return nil }
			return Self(text: legacyPlan, fullName: legacyPlan, help: legacyPlan, conflict: false, missing: false, missingReason: nil)
		case .null:
			return nil
		case let .value(plan):
			if plan.state == .conflict {
				let raws = plan.raw.map { "\($0.field): \(t(DesktopCopy.quotaPlanDisplayRaw, $0.value))" }.joined(separator: " · ")
				let conflict = t(DesktopCopy.quotaPlanDisplayConflict)
				return Self(text: conflict, fullName: conflict, help: raws.isEmpty ? conflict : QuotaIdentityPunctuation.parenthesized(conflict, raws), conflict: true, missing: false, missingReason: nil)
			}
			guard plan.state == .known || plan.state == .rawOnly, let short = plan.shortName.value, !short.isEmpty else {
				return Self(text: nil, fullName: nil, help: "", conflict: false, missing: true, missingReason: plan.reason.value)
			}
			let full = plan.name.value.flatMap { $0.isEmpty ? nil : $0 } ?? short
			let rawValues = plan.raw.map(\.value)
			if plan.source == .claudeLocalConfig, plan.state == .rawOnly, rawValues.count > 1 {
				let joined = rawValues.joined(separator: " · ")
				let help = QuotaIdentityPunctuation.parenthesized(full, t(DesktopCopy.quotaPlanDisplayRawList, joined))
				return Self(text: joined, fullName: full, help: help, conflict: false, missing: false, missingReason: nil, rawPair: true)
			}
			let help = plan.raw.first.map { QuotaIdentityPunctuation.parenthesized(full, t(DesktopCopy.quotaPlanDisplayRaw, $0.value)) } ?? full
			return Self(text: short, fullName: full, help: help, conflict: false, missing: false, missingReason: nil)
		}
	}

	func sameName(as other: Self) -> Bool { text != nil && text == other.text }

	/// The one plan a card's title line shows. The quota side's plan wins. The
	/// identity side's stands in only when the quota side has none and the
	/// sign-in is confirmed, still current, to be the account behind this quota;
	/// two raw values or a disagreement cannot be shown in a pill.
	static func pill(_ client: DesktopSubscriptionClientV1, now: Date, expiredDeadline: Date?) -> Self? {
		guard client.applicable, client.failure != .probeDisabled, client.quotaContext.value == nil else { return nil }
		let quota = make(client.planDisplay, legacyPlan: client.plan)
		if let quota, !quota.missing { return quota.conflict || quota.rawPair || quota.text == nil ? nil : quota }
		// A state this client does not know may be a plan: nothing stands in for it.
		guard client.planDisplay.value?.state != .unrecognized, quota?.missingReason != .unsafeValue,
			client.quotaAssociationConfirmed(now: now, expiredDeadline: expiredDeadline),
			let plan = client.identity.value.flatMap({ make($0.planDisplay, legacyPlan: nil) }),
			!plan.missing, !plan.conflict, !plan.rawPair, plan.text != nil
		else { return nil }
		return plan
	}
}

private extension DesktopQuotaIdentityV1 {
	func isCurrent(now: Date, expiredDeadline: Date?) -> Bool {
		freshness == .current && currentUntil.value.flatMap(DesktopFormat.timestamp).map { now < $0 && $0 != expiredDeadline } == true
	}
}

private extension DesktopSubscriptionClientV1 {
	/// The one condition behind `Same account as quota` and the identity-side
	/// pill. Without a window there is no quota to be confirmed against.
	func quotaAssociationConfirmed(now: Date, expiredDeadline: Date?) -> Bool {
		guard !windows.isEmpty, quotaContext.value == nil, let identity = identity.value else { return false }
		return identity.state == .identified && identity.isCurrent(now: now, expiredDeadline: expiredDeadline)
			&& identity.quotaAssociation.value == .confirmed
	}
}

/// zh-Hans uses full-width separators; every other shipped language uses ASCII.
enum QuotaIdentityPunctuation {
	static var isChinese: Bool {
		if let override = DesktopLocale.override { return override == "zh-Hans" }
		return Bundle.main.preferredLocalizations.first?.hasPrefix("zh") == true
	}
	static var comma: String { isChinese ? "，" : ", " }
	static func parenthesized(_ head: String, _ detail: String) -> String {
		isChinese ? "\(head)（\(detail)）" : "\(head) (\(detail))"
	}
}

/// The two lines of sign-in information and their accessibility summary.
struct QuotaIdentityPresentation: Equatable {
	enum Lead: Equatable {
		/// Row a with a masked mailbox. `lastKnown` dims it and relabels it.
		case email(label: String, masked: String, lastKnown: Bool)
		/// No mailbox: the visible text and the spoken name are the state itself.
		case status(String)
	}

	let lead: Lead
	let organization: String?
	let plan: String?
	let planHelp: String?
	let planWarning: Bool
	var planRawPair = false
	let meta: String?
	/// Shown as a mark beside the mailbox; the words are its explanation.
	let association: String?
	let associationConfirmed: Bool

	struct Detail: Equatable {
		let text: String
		var help: String? = nil
		var warning = false
		var dim = false
		var wraps = true
	}

	var details: [Detail] {
		[
			organization.map { Detail(text: $0, help: $0) },
			plan.map { Detail(text: $0, help: planHelp, warning: planWarning, wraps: planRawPair) },
			meta.map { Detail(text: $0, dim: true) },
		].compactMap { $0 }
	}

	/// Deadline for the current presentation, if applicable.
	let currentUntil: Date?
	var isCurrent: Bool { currentUntil != nil }
	let accessibilityLabel: String

	/// `accountOnly` is for a card whose title line says why it has no figures:
	/// its sign-in is the account's one line, without organization, plan or time.
	static func make(_ client: DesktopSubscriptionClientV1, now: Date, expiredDeadline: Date? = nil, accountOnly: Bool = false) -> Self? {
		// Reading off, a non-official provider and the gate keep the area away
		// entirely, including any retained identity (ux/menubar.md §3).
		guard client.applicable, client.failure != .probeDisabled, let identity = client.identity.value else { return nil }
		let state: DesktopQuotaIdentityV1.State = identity.state == .unrecognized ? .unknown : identity.state
		let unknownReason = identity.unknownReason.value ?? identity.failure.value
		let quotaNeverProbed = client.observedAt == nil && client.windows.isEmpty && client.quotaContext.value == nil
			&& (client.failure == nil || client.failure == .neverProbed)
		if quotaNeverProbed, state == .unknown, unknownReason == .neverProbed { return nil }
		let masked = identity.emailMasked.value.flatMap { $0.isEmpty ? nil : $0 }
		let hasEmail = masked != nil && (state == .identified || state == .unknown)
		let currentUntil = identity.currentUntil.value.flatMap(DesktopFormat.timestamp)
		let isCurrent = state != .unknown && identity.isCurrent(now: now, expiredDeadline: expiredDeadline)
		let pastStatus = !isCurrent && (state == .signedOut || state == .nonSubscription)
		let lastKnown = hasEmail && !isCurrent

		let rowALabel = t(lastKnown ? DesktopCopy.quotaIdentityLastKnown : DesktopCopy.quotaIdentityTitle)
		let statusWord = switch state {
		case .signedOut: t(DesktopCopy.quotaIdentitySignedOut)
		case .nonSubscription: t(DesktopCopy.quotaIdentityNonSubscription)
		default: t(DesktopCopy.quotaIdentityUnknown)
		}
		let statusLabel = pastStatus ? t(DesktopCopy.quotaIdentityPastStatus, statusWord) : statusWord

		let organization = hasEmail && !accountOnly ? identity.organizationName.value.flatMap { name in
			name.isEmpty ? nil : t(DesktopCopy.quotaIdentityOrganization, name)
		} : nil
		let identifiedCurrent = state == .identified && isCurrent
		let associationConfirmed = client.quotaAssociationConfirmed(now: now, expiredDeadline: expiredDeadline)
		let association: String? = state == .identified && hasEmail
			? t(associationConfirmed ? DesktopCopy.quotaIdentityAssociationConfirmed : DesktopCopy.quotaIdentityAssociationUnconfirmed)
			: nil

		let pill = QuotaPlanPresentation.pill(client, now: now, expiredDeadline: expiredDeadline)
		let identityPlan = hasEmail && !accountOnly ? QuotaPlanPresentation.make(identity.planDisplay, legacyPlan: nil) : nil
		let plan = identityPlan.flatMap { plan -> QuotaPlanPresentation? in
			let duplicatesPill = !plan.conflict && (pill.map { plan.sameName(as: $0) } ?? false)
			guard !plan.missing, !duplicatesPill else { return nil }
			return plan
		}
		let unsafePlan = identityPlan?.missingReason == .unsafeValue
		let planText = plan?.text.map { t(DesktopCopy.quotaIdentityPlanPrefix, $0) }
			?? (unsafePlan ? t(DesktopCopy.quotaReasonPlanUnsafe) : nil)
		let planSpeech = plan?.speech.map { t(DesktopCopy.quotaIdentityPlanPrefix, $0) } ?? planText

		let time = identifiedCurrent ? nil : identity.observedAt.value.map {
			lastKnown || pastStatus
				? t(DesktopCopy.quotaIdentityLastRead, DesktopFormat.ago($0, now: now))
				: readingTime($0, now: now)
		}
		var reason: String?
		if state == .unknown {
			switch unknownReason {
			case .neverProbed: reason = t(DesktopCopy.quotaIdentityReasonNeverProbed)
			case .probeFailed: reason = t(DesktopCopy.quotaIdentityReasonProbeFailed)
			case .parseFailed: reason = t(DesktopCopy.quotaIdentityReasonParseFailed)
			case .incomparable: reason = t(DesktopCopy.quotaIdentityReasonIncomparable)
			case .unrecognized, nil: reason = nil
			}
		}
		let meta = accountOnly ? "" : [time, reason].compactMap { $0 }.joined(separator: " · ")

		let lead: Lead = if hasEmail, let masked { .email(label: rowALabel, masked: masked, lastKnown: lastKnown) } else { .status(statusLabel) }
		let spokenName: String = if case let .email(label, value, _) = lead { label + " " + spokenMaskedEmail(value) } else { statusLabel }
		let head = DesktopPresentationModelV1.clientDisplayLabel(client.client) + " " + spokenName
		let timeSummary = meta.isEmpty ? nil : meta
		let spoken = ([head] + [organization, planSpeech, association, timeSummary].compactMap { $0 })
			.joined(separator: QuotaIdentityPunctuation.comma)

		return Self(
			lead: lead,
			organization: organization,
			plan: planText,
			planHelp: plan.map { $0.help },
			planWarning: plan?.conflict == true || unsafePlan,
			planRawPair: plan?.rawPair ?? false,
			meta: timeSummary,
			association: association,
			associationConfirmed: associationConfirmed,
			currentUntil: isCurrent ? currentUntil : nil,
			accessibilityLabel: spoken
		)
	}

	private static func readingTime(_ observedAt: String, now: Date) -> String {
		if let observed = DesktopFormat.timestamp(observedAt), now.timeIntervalSince(observed) < 60 {
			return t(DesktopCopy.quotaJustRead)
		}
		return t(DesktopCopy.quotaObservedAt, DesktopFormat.ago(observedAt, now: now))
	}

	/// `***` is read as the reviewed "partly hidden" phrase rather than as
	/// three asterisks; the rest of the masked mailbox is read as shown.
	static func spokenMaskedEmail(_ masked: String) -> String {
		masked.replacingOccurrences(of: "***", with: " \(t(DesktopCopy.quotaIdentityMaskedSpoken)) ")
			.split(whereSeparator: \.isWhitespace).joined(separator: " ")
	}
}

private struct QuotaIdentitySection: View {
	let client: DesktopSubscriptionClientV1
	let accountOnly: Bool
	let now: Date
	let clock: () -> Date
	@Binding var expiredDeadline: Date?

	var body: some View {
		if let identity = QuotaIdentityPresentation.make(client, now: now, expiredDeadline: expiredDeadline, accountOnly: accountOnly) {
			QuotaIdentityView(identity: identity, client: client.client)
				.task(id: identity.currentUntil) {
					guard let deadline = identity.currentUntil else { return }
					do {
						try await Task.sleep(for: .seconds(max(0, deadline.timeIntervalSince(clock()))))
						try Task.checkCancellation()
					} catch { return }
					expiredDeadline = deadline
				}
		}
	}
}

/// ux/menubar.md §2 row 5 and §6: a separated, non-interactive area at the
/// bottom of the card, read by VoiceOver as one element.
struct QuotaIdentityView: View {
	let identity: QuotaIdentityPresentation
	let client: String

	var body: some View {
		QuotaSeparatedSection {
			VStack(alignment: .leading, spacing: 3) {
				switch identity.lead {
				case let .email(label, masked, lastKnown):
					HStack(alignment: .center, spacing: 5) {
						Text(label).foregroundStyle(DesktopVisualTheme.muted)
							.lineLimit(1).fixedSize().layoutPriority(2)
						Spacer(minLength: 3)
						// Middle truncation keeps both the mailbox start and the
						// top-level domain visible when space is limited.
						Text(verbatim: masked)
							.fontWeight(lastKnown ? .regular : .semibold)
							.foregroundStyle(lastKnown ? DesktopVisualTheme.muted : DesktopVisualTheme.text)
							.lineLimit(1).truncationMode(.middle)
							.modifier(ClippedHint(id: "email-\(client)", text: masked, size: 11, extra: [], reserved: 0))
						if let association = identity.association {
							AssociationMark(confirmed: identity.associationConfirmed)
								.hint("assoc-\(client)", [association])
						}
					}
					.font(.system(size: 11))
					.frame(minHeight: MenuBarGeometry.line(14))
				case let .status(status):
					Text(status).font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.muted)
						.fixedSize(horizontal: false, vertical: true)
				}
				if !identity.details.isEmpty { QuotaIdentityDetails(details: identity.details, client: client) }
			}
		}
		.accessibilityElement(children: .ignore)
		.accessibilityLabel(identity.accessibilityLabel)
	}
}

private struct AssociationMark: View {
	let confirmed: Bool

	var body: some View {
		Image(systemName: confirmed ? "checkmark.seal.fill" : "seal")
			.font(.system(size: confirmed ? 11 : 12))
			.overlay {
				if !confirmed { Text(verbatim: "?").font(.system(size: 7.5, weight: .semibold)) }
			}
			.foregroundStyle(confirmed ? DesktopVisualTheme.good : DesktopVisualTheme.dim)
			.frame(width: 13, height: 13)
			.contentShape(Rectangle())
	}
}

struct QuotaIdentityDetails: View {
	let details: [QuotaIdentityPresentation.Detail]
	let client: String

	var body: some View {
		QuotaIdentityDetailLayout {
			ForEach(Array(details.enumerated()), id: \.offset) { index, detail in
				if index > 0 { QuotaIdentitySeparator() }
				Text(verbatim: detail.text)
					.foregroundStyle(detail.warning ? DesktopVisualTheme.warning : detail.dim ? DesktopVisualTheme.dim : DesktopVisualTheme.muted)
					.lineLimit(detail.wraps ? nil : 1)
					.truncationMode(.tail)
					.fixedSize(horizontal: false, vertical: true)
					.modifier(ClippedHint(id: "identity-\(client)-\(index)", text: detail.text, size: 10,
						extra: detail.help.map { $0 == detail.text ? [] : [$0] } ?? [], reserved: 0))
			}
		}
		.font(.system(size: 10))
	}
}

private struct QuotaIdentitySeparator: View {
	var body: some View {
		Canvas { context, size in
			guard size.width > 0, size.height > 0 else { return }
			context.draw(Text(verbatim: "·").font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim),
				at: CGPoint(x: size.width / 2, y: size.height / 2))
		}
		.frame(idealWidth: 12, idealHeight: 12)
		.accessibilityHidden(true)
	}
}

/// Fit complete items first. A separator is only visible between items on the
/// same line. A single item wider than the card can wrap within its own width.
struct QuotaIdentityDetailLayout: Layout {
	struct Item {
		let index: Int
		let frame: CGRect
	}

	func arrangement(width: CGFloat, sizes: [CGSize]) -> (size: CGSize, items: [Item]) {
		var items: [Item] = []
		var x: CGFloat = 0
		var y: CGFloat = 0
		var lineHeight: CGFloat = 0
		var widest: CGFloat = 0
		for index in stride(from: 0, to: sizes.count, by: 2) {
			let size = sizes[index]
			if index > 0 {
				let separator = sizes[index - 1]
				if x + separator.width + size.width > width {
					y += lineHeight + 2
					x = 0
					lineHeight = 0
				} else {
					items.append(Item(index: index - 1, frame: CGRect(origin: CGPoint(x: x, y: y), size: separator)))
					x += separator.width
				}
			}
			items.append(Item(index: index, frame: CGRect(origin: CGPoint(x: x, y: y), size: size)))
			x += size.width
			widest = max(widest, x)
			lineHeight = max(lineHeight, size.height)
		}
		return (CGSize(width: widest, height: y + lineHeight), items)
	}

	func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
		arrangement(width: proposal.width ?? .infinity, sizes: sizes(proposal.width, subviews)).size
	}

	func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
		let layout = arrangement(width: bounds.width, sizes: sizes(bounds.width, subviews))
		let placed = Set(layout.items.map(\.index))
		for index in subviews.indices where !placed.contains(index) {
			// Suppress the discarded separator's canvas. Keep its empty bounds
			// away from the first item, even when the layout is drawn unclipped.
			subviews[index].place(at: CGPoint(x: bounds.maxX, y: bounds.maxY), anchor: .topLeading, proposal: .zero)
		}
		for item in layout.items {
			subviews[item.index].place(at: CGPoint(x: bounds.minX + item.frame.minX, y: bounds.minY + item.frame.minY),
				anchor: .topLeading, proposal: ProposedViewSize(item.frame.size))
		}
	}

	private func sizes(_ width: CGFloat?, _ subviews: Subviews) -> [CGSize] {
		subviews.map { view in
			let ideal = view.sizeThatFits(.unspecified)
			if let width, ideal.width > width {
				return view.sizeThatFits(ProposedViewSize(width: width, height: nil))
			}
			return ideal
		}
	}
}
