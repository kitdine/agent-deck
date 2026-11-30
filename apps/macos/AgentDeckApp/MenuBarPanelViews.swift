import AgentDeckShared
import AppKit
import SwiftUI

/// A panel whose own data is absent shows this in place of its values rather
/// than an empty header, and never lets the whole surface claim emptiness.
private struct SchemaSignalEnvironmentKey: EnvironmentKey {
	static let defaultValue = false
}

extension EnvironmentValues {
	var schemaSignal: Bool {
		get { self[SchemaSignalEnvironmentKey.self] }
		set { self[SchemaSignalEnvironmentKey.self] = newValue }
	}
}

struct UnavailableRow: View {
	@Environment(\.schemaSignal) private var schemaSignal
	var body: some View {
		Label(t(schemaSignal ? DesktopCopy.schemaSignalSectionUnavailable : DesktopCopy.sectionUnavailable), systemImage: "minus.circle")
			.font(.caption)
			.foregroundStyle(DesktopVisualTheme.muted)
			.frame(minHeight: MenuBarGeometry.rowMinimumHeight)
			.fixedSize(horizontal: false, vertical: true)
	}
}

struct SectionHeader: View {
	let title: String
	var trailing: String?

	var body: some View {
		HStack(alignment: .firstTextBaseline) {
			Text(title)
				.font(.subheadline.weight(.semibold))
				.foregroundStyle(DesktopVisualTheme.muted)
			Spacer()
			if let trailing {
				Text(trailing)
					.font(.caption)
					.foregroundStyle(DesktopVisualTheme.dim)
					.monospacedDigit()
					.lineLimit(1)
					.minimumScaleFactor(0.75)
			}
		}
		.accessibilityElement(children: .combine)
	}
}

struct CollapsibleSection<Content: View>: View {
	let title: String
	var trailing: String?
	private let content: Content
	@Binding private var isExpanded: Bool

	init(
		title: String,
		trailing: String? = nil,
		isExpanded: Binding<Bool>,
		@ViewBuilder content: () -> Content
	) {
		self.title = title
		self.trailing = trailing
		self.content = content()
		_isExpanded = isExpanded
	}

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			Button {
				isExpanded.toggle()
			} label: {
				HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
					SectionHeader(title: title, trailing: trailing)
					Image(systemName: isExpanded ? "chevron.down" : "chevron.right")
						.font(.caption.weight(.semibold))
						.foregroundStyle(DesktopVisualTheme.dim)
						.accessibilityHidden(true)
				}
				.frame(maxWidth: .infinity, minHeight: MenuBarGeometry.rowMinimumHeight, alignment: .leading)
				.contentShape(Rectangle())
			}
			.buttonStyle(.plain)
			.accessibilityLabel(title)
			.accessibilityAddTraits(.isButton)
			if isExpanded {
				content.padding(.top, MenuBarGeometry.betweenRows)
			}
		}
		.desktopCard()
		.transaction { $0.animation = nil }
	}
}

typealias SectionExpansion = (String) -> Binding<Bool>

private struct EqualHeightRow: Layout {
	let spacing: CGFloat

	func sizeThatFits(
		proposal: ProposedViewSize,
		subviews: Subviews,
		cache _: inout ()
	) -> CGSize {
		guard !subviews.isEmpty else { return .zero }
		let totalSpacing = spacing * CGFloat(max(0, subviews.count - 1))
		if let width = proposal.width {
			let cellWidth = max(0, (width - totalSpacing) / CGFloat(subviews.count))
			let height = subviews.map {
				$0.sizeThatFits(ProposedViewSize(width: cellWidth, height: nil)).height
			}.max() ?? 0
			return CGSize(width: width, height: height)
		}
		let sizes = subviews.map { $0.sizeThatFits(.unspecified) }
		return CGSize(
			width: sizes.map(\.width).reduce(0, +) + totalSpacing,
			height: sizes.map(\.height).max() ?? 0
		)
	}

	func placeSubviews(
		in bounds: CGRect,
		proposal _: ProposedViewSize,
		subviews: Subviews,
		cache _: inout ()
	) {
		guard !subviews.isEmpty else { return }
		let totalSpacing = spacing * CGFloat(max(0, subviews.count - 1))
		let cellWidth = max(0, (bounds.width - totalSpacing) / CGFloat(subviews.count))
		for (index, subview) in subviews.enumerated() {
			let x = bounds.minX + CGFloat(index) * (cellWidth + spacing)
			subview.place(
				at: CGPoint(x: x, y: bounds.minY),
				anchor: .topLeading,
				proposal: ProposedViewSize(width: cellWidth, height: bounds.height)
			)
		}
	}
}

struct StatChipRow: View {
	let chips: [StatChip]

	var body: some View {
		EqualHeightRow(spacing: MenuBarGeometry.betweenRows) {
			ForEach(chips) { chip in
				VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
					Text(chip.label)
						.font(.caption)
						.foregroundStyle(.secondary)
						.lineLimit(1)
						.minimumScaleFactor(0.72)
					Text(chip.value)
						.font(.body)
						.monospacedDigit()
						.lineLimit(1)
						.minimumScaleFactor(0.7)
					if let note = chip.note {
						Text(note)
							.font(.caption)
							.foregroundStyle(.secondary)
							.lineLimit(1)
							.minimumScaleFactor(0.72)
					}
				}
				.padding(MenuBarGeometry.betweenRows)
				.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
				.background(DesktopVisualTheme.surfaceEmphasis, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
				.accessibilityElement(children: .combine)
			}
		}
	}
}

struct ShareRowsView: View {
	let rows: [ShareRow]

	var body: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
				VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
					HStack {
						Text(row.label).font(.body).lineLimit(1).truncationMode(.middle)
						Spacer()
						Text(row.value).font(.body).monospacedDigit().foregroundStyle(.secondary)
						Text(row.shareText)
							.font(.body)
							.monospacedDigit()
							.foregroundStyle(.secondary)
							.frame(minWidth: 52, alignment: .trailing)
							.lineLimit(1)
							.minimumScaleFactor(0.7)
					}
					.frame(minHeight: MenuBarGeometry.rowMinimumHeight)
					if let estimate = row.estimate {
						Text(estimate).font(.caption).foregroundStyle(.secondary)
							.fixedSize(horizontal: false, vertical: true)
					}
					GeometryReader { geometry in
						Capsule()
							.fill(DesktopVisualTheme.series[index % DesktopVisualTheme.series.count].opacity(0.68))
							.frame(width: max(0, geometry.size.width * row.share), height: 5)
					}
					.frame(height: 5)
					.background(DesktopVisualTheme.line, in: Capsule())
					.accessibilityHidden(true)
				}
				.accessibilityElement(children: .combine)
			}
		}
	}
}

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

	static func hourlyAxis(bucketIDs: [String]) -> TrendChartAxis? {
		let hours = bucketIDs.compactMap { id -> Int? in
			guard id.hasPrefix("hour.") else { return nil }
			return Int(id.dropFirst("hour.".count))
		}
		guard hours == Array(0 ..< 24),
			hours.count == bucketIDs.count
		else {
			return nil
		}
		return TrendChartAxis(ticks: ["00", "06", "12", "18", "24"])
	}
}

struct TrendChartAxis: Equatable, Sendable {
	let ticks: [String]
}

struct TrendChart: View {
	let buckets: [TrendBucket]
	var height: CGFloat = 132
	var usesRequestPricing = false
	var peakID: String? = nil
	@State private var interaction = TrendChartInteraction()
	@FocusState private var chartFocused: Bool

	var body: some View {
		let maximum = max(0.000_001, buckets.map(\.magnitude).max() ?? 0)
		let peak = usesRequestPricing ? buckets.first { $0.id == peakID } : buckets.max(by: { $0.magnitude < $1.magnitude })
		let active = activeBucket
		let hourlyAxis = TrendChartInteraction.hourlyAxis(bucketIDs: buckets.map(\.id))
		VStack(alignment: .leading, spacing: 0) {
			HStack(alignment: .bottom, spacing: 2) {
				ForEach(buckets) { bucket in
					Button {
						interaction.togglePin(bucket.id)
					} label: {
						VStack(spacing: 0) {
							Spacer(minLength: 0)
							RoundedRectangle(cornerRadius: 2)
								.fill(
									bucket.id == peak?.id
										? DesktopVisualTheme.accent
										: DesktopVisualTheme.info.opacity(active?.id == bucket.id ? 1 : 0.78)
								)
								.frame(
									height: max(
										3,
										height * CGFloat(TrendChartInteraction.heightFraction(
											magnitude: bucket.magnitude,
											maximum: maximum
										))
									)
								)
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
			.frame(height: height)
			.overlay(alignment: .bottom) {
				Rectangle().fill(DesktopVisualTheme.line).frame(height: 1)
			}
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

			if let hourlyAxis {
				HStack {
					ForEach(hourlyAxis.ticks.indices, id: \.self) { index in
						Text(hourlyAxis.ticks[index])
						if index < hourlyAxis.ticks.count - 1 {
						Spacer()
						}
					}
				}
				.font(.caption2)
				.monospacedDigit()
				.foregroundStyle(DesktopVisualTheme.dim)
				.padding(.top, MenuBarGeometry.withinRow)
			} else if let first = buckets.first, let last = buckets.last {
				HStack {
					Text(first.label)
					Spacer()
					Text(last.label)
				}
				.font(.caption2)
				.foregroundStyle(DesktopVisualTheme.dim)
				.padding(.top, MenuBarGeometry.withinRow)
			}

			HStack(spacing: MenuBarGeometry.betweenRows) {
				if let active {
					Text(active.label).font(.caption.weight(.semibold))
					Text(active.cost).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
					Text(DesktopFormat.tokens(active.tokens)).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
					Text(t(DesktopCopy.trendEvents, active.events)).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
					if interaction.pinnedBucketID != nil {
						Circle().fill(DesktopVisualTheme.accent).frame(width: 6, height: 6)
							.accessibilityHidden(true)
					}
				} else if let peak {
					Text("\(t(DesktopCopy.chipPeak)) \(peak.label) · \(peak.cost)")
						.font(.caption)
						.foregroundStyle(DesktopVisualTheme.dim)
				}
			}
			.frame(maxWidth: .infinity, minHeight: 26, maxHeight: 26, alignment: .leading)
			.padding(.horizontal, MenuBarGeometry.betweenRows)
			.background(DesktopVisualTheme.surfaceEmphasis, in: RoundedRectangle(cornerRadius: 7))
			.accessibilityElement(children: .combine)
		}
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
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			if panel.available {
				VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
					TrendChart(buckets: panel.buckets, usesRequestPricing: panel.usesRequestPricing, peakID: panel.peakID)
					if let emptyCopy = panel.emptyCopy {
						Text(emptyCopy)
							.font(.caption)
							.foregroundStyle(DesktopVisualTheme.muted)
							.frame(maxWidth: .infinity, alignment: .center)
							.fixedSize(horizontal: false, vertical: true)
					}
					StatChipRow(chips: panel.chips)
				}
				.desktopCard()
			} else {
				UnavailableRow()
			}
		}
	}
}

struct BreakdownPanelView: View {
	let panel: BreakdownPanelModel

	var body: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			if !panel.available {
				UnavailableRow().desktopCard()
			} else if let emptyCopy = panel.modelsEmptyCopy {
				Text(emptyCopy)
					.font(.caption)
					.foregroundStyle(DesktopVisualTheme.muted)
					.fixedSize(horizontal: false, vertical: true)
					.desktopCard()
			} else {
				BreakdownModelsCard(rows: panel.models)
				if !panel.tierRows.isEmpty {
					VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
						BreakdownCardHeader(title: t(DesktopCopy.pricingExecutionTiers))
						ShareRowsView(rows: panel.tierRows)
					}
					.desktopCard()
				}
				BreakdownTokenMixCard(rows: panel.tokenMix)
				if !panel.clientRows.isEmpty {
					BreakdownClientSubtotalsRow(rows: panel.clientRows)
				}
			}
		}
	}
}

enum BreakdownTone: Equatable {
	case series(Int)
	case warning

	var color: Color {
		switch self {
		case let .series(index): DesktopVisualTheme.series[index % DesktopVisualTheme.series.count]
		case .warning: DesktopVisualTheme.warning
		}
	}
}

enum BreakdownPalette {
	static func modelTone(label: String, fallbackIndex: Int) -> BreakdownTone {
		switch label {
		case "gpt-5.6-sol": .series(0)
		case "claude-opus-5": .series(1)
		case "codex-auto-review": .series(2)
		case "gpt-5.5": .series(3)
		default: .series(fallbackIndex)
		}
	}

	static func tokenTone(id: String) -> BreakdownTone {
		switch id {
		case "input": .series(0)
		case "output": .series(1)
		case "cache-read": .series(2)
		case "cache-write": .warning
		default: .series(0)
		}
	}
}

private struct BreakdownCardHeader: View {
	let title: String
	var trailing: String?

	var body: some View {
		HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
			Text(title)
				.font(.caption.weight(.semibold))
				.foregroundStyle(DesktopVisualTheme.muted)
			Spacer()
			if let trailing {
				Text(trailing)
					.font(.caption2)
					.foregroundStyle(DesktopVisualTheme.warning)
			}
		}
		.padding(.bottom, 9)
	}
}

private struct BreakdownModelsCard: View {
	let rows: [ShareRow]

	var body: some View {
		let shown = Array(rows.prefix(4))
		VStack(alignment: .leading, spacing: 0) {
			BreakdownCardHeader(title: t(DesktopCopy.modelsTitle))
			VStack(alignment: .leading, spacing: 9) {
				ForEach(Array(shown.enumerated()), id: \.element.id) { index, row in
					BreakdownModelRow(
						row: row,
						tone: BreakdownPalette.modelTone(label: row.modelName ?? row.label, fallbackIndex: index)
					)
				}
			}
			if rows.count > shown.count {
				Text(t(DesktopCopy.noticeMore, Int64(rows.count - shown.count)))
					.font(.caption2)
					.foregroundStyle(DesktopVisualTheme.dim)
					.padding(.top, 9)
			}
		}
		.desktopCard()
	}
}

private struct BreakdownModelRow: View {
	let row: ShareRow
	let tone: BreakdownTone

	var body: some View {
		VStack(alignment: .leading, spacing: 5) {
			HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
				HStack(spacing: 6) {
					Circle().fill(tone.color).frame(width: 7, height: 7)
					if let modelName = row.modelName, let clientLabel = row.clientLabel, !clientLabel.isEmpty {
						HStack(spacing: 0) {
							Text(modelName)
								.lineLimit(1)
								.truncationMode(.middle)
							Text(" · \(clientLabel)")
								.lineLimit(1)
								.layoutPriority(1)
						}
						.accessibilityElement(children: .ignore)
						.accessibilityLabel(row.label)
					} else {
						Text(row.label).lineLimit(1).truncationMode(.middle)
					}
				}
				Spacer(minLength: MenuBarGeometry.betweenRows)
				Text(row.value)
					.foregroundStyle(DesktopVisualTheme.muted)
					.fontWeight(.medium)
					.monospacedDigit()
					.lineLimit(1)
					.minimumScaleFactor(0.7)
					.layoutPriority(1)
				Text(row.shareText)
					.fontWeight(.semibold)
					.monospacedDigit()
					.frame(width: 52, alignment: .trailing)
					.layoutPriority(1)
			}
			.font(.caption)
			GeometryReader { geometry in
				Capsule()
					.fill(tone.color)
					.frame(width: geometry.size.width * CGFloat(max(row.share, row.share > 0 ? 0.015 : 0)), height: 4)
			}
			.frame(height: 4)
			.background(DesktopVisualTheme.surfaceEmphasis, in: Capsule())
		}
		.accessibilityElement(children: .combine)
	}
}

private struct BreakdownTokenMixCard: View {
	let rows: [ShareRow]

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			BreakdownCardHeader(title: t(DesktopCopy.tokenMixTitle), trailing: t(DesktopCopy.tokenMixNote))
			BreakdownTokenStack(rows: rows)
				.padding(.bottom, 4)
			VStack(alignment: .leading, spacing: 0) {
				ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
					BreakdownTokenRow(row: row, tone: BreakdownPalette.tokenTone(id: row.id))
					if index < rows.count - 1 {
						Divider().overlay(DesktopVisualTheme.lineSoft)
					}
				}
			}
		}
		.desktopCard()
	}
}

private struct BreakdownTokenStack: View {
	let rows: [ShareRow]

	var body: some View {
		GeometryReader { geometry in
			let gap = CGFloat(max(0, rows.count - 1))
			let contentWidth = max(0, geometry.size.width - gap)
			HStack(spacing: 1) {
				ForEach(rows) { row in
					Rectangle()
						.fill(BreakdownPalette.tokenTone(id: row.id).color)
						.frame(width: contentWidth * CGFloat(row.share))
				}
			}
		}
		.frame(height: 7)
		.clipShape(RoundedRectangle(cornerRadius: 4, style: .continuous))
	}
}

private struct BreakdownTokenRow: View {
	let row: ShareRow
	let tone: BreakdownTone

	var body: some View {
		HStack(spacing: MenuBarGeometry.betweenRows) {
			HStack(spacing: 7) {
				Circle().fill(tone.color).frame(width: 7, height: 7)
				Text(row.label)
			}
			Spacer(minLength: MenuBarGeometry.betweenRows)
			Text(row.value)
				.foregroundStyle(DesktopVisualTheme.muted)
				.fontWeight(.medium)
				.monospacedDigit()
			Text(row.shareText)
				.foregroundStyle(DesktopVisualTheme.dim)
				.monospacedDigit()
				.frame(width: 52, alignment: .trailing)
		}
		.font(.caption)
		.frame(minHeight: 30)
		.accessibilityElement(children: .combine)
	}
}

private struct BreakdownClientSubtotalsRow: View {
	let rows: [ShareRow]

	var body: some View {
		HStack(spacing: 10) {
			Text(t(DesktopCopy.perClientTitle))
				.foregroundStyle(DesktopVisualTheme.dim)
			Spacer(minLength: 0)
			ForEach(rows) { row in
				Text("\(row.label) \(row.value)")
					.foregroundStyle(DesktopVisualTheme.text)
					.fontWeight(.semibold)
					.monospacedDigit()
			}
		}
		.font(.caption2)
		.padding(.horizontal, MenuBarGeometry.padding)
		.padding(.vertical, 9)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
		.accessibilityElement(children: .combine)
	}
}

struct AttributionPanelView: View {
	let panel: AttributionPanelModel
	let expansion: SectionExpansion

	init(panel: AttributionPanelModel, expansion: @escaping SectionExpansion = { _ in .constant(true) }) {
		self.panel = panel
		self.expansion = expansion
	}

	var body: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenSections) {
			CollapsibleSection(title: t(DesktopCopy.qualityTitle), trailing: t(DesktopCopy.qualityAllProviders), isExpanded: expansion("attribution.quality")) {
				if panel.qualityAvailable {
					ShareRowsView(rows: panel.tiers)
				} else {
					UnavailableRow()
				}
			}
			if !panel.providerGroups.isEmpty {
				CollapsibleSection(title: t(DesktopCopy.qualityByProvider), isExpanded: expansion("attribution.providers")) {
					ForEach(panel.providerGroups) { group in
						VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
							Text(group.title).font(.body).lineLimit(1)
							ShareRowsView(rows: group.tiers)
						}
					}
				}
			}
			CollapsibleSection(title: t(DesktopCopy.pricingTitle), trailing: panel.pricingAvailable ? panel.pricingHeadline : nil, isExpanded: expansion("attribution.pricing")) {
				if panel.pricingAvailable {
					GeometryReader { geometry in
						Capsule()
							.fill(.tint)
							.frame(width: max(0, geometry.size.width * panel.pricingCoverage), height: 5)
					}
					.frame(height: 5)
					.background(.quaternary, in: Capsule())
					.accessibilityLabel(t(DesktopCopy.pricingTitle))
					.accessibilityValue(panel.pricingHeadline)
					if !panel.unpricedIdentifiers.isEmpty {
						Text(t(DesktopCopy.pricingUnpriced, panel.unpricedIdentifiers.joined(separator: " · ")))
							.font(.caption)
							.foregroundStyle(.secondary)
							.textSelection(.enabled)
							.fixedSize(horizontal: false, vertical: true)
					}
				} else {
					UnavailableRow()
				}
				ForEach(Array(panel.diagnostics.enumerated()), id: \.offset) { _, text in
					Text(text).font(.caption)
						.foregroundStyle(.secondary)
						.textSelection(.enabled)
						.fixedSize(horizontal: false, vertical: true)
				}
			}
		}
	}
}

/// What the Sessions tab asks of its window-level session-scope state. The
/// view owns no request state: closing a detail or switching tabs loses nothing.
struct SessionScopeActions {
	var synchronizationKey: String
	var synchronize: () async -> Void
	var choose: (DesktopSessionScopeV1) -> Void
	var retry: () async -> Void

	@MainActor static var inert: SessionScopeActions {
		SessionScopeActions(synchronizationKey: "", synchronize: {}, choose: { _ in }, retry: {})
	}
}

private enum SessionScopeFocus: Hashable {
	case scope(DesktopSessionScopeV1)
	case row(String)
	case back
}

private enum SessionCommandCopy: Equatable {
	case copied
	case failed
}

struct SessionsPanelView: View {
	let panel: SessionsPanelModel
	let expansion: SectionExpansion
	let actions: SessionScopeActions
	@State private var signalNavigation = WorkSignalNavigationState()
	@State private var originDetail: SessionScopeRow?
	@State private var commandCopy: SessionCommandCopy?
	@FocusState private var focusedSignal: WorkSignalSection?
	@FocusState private var scopeFocus: SessionScopeFocus?
	@AccessibilityFocusState private var accessibilityFocus: WorkSignalAccessibilityTarget?

	init(
		panel: SessionsPanelModel,
		initialNavigation: WorkSignalNavigationState = WorkSignalNavigationState(),
		initialOriginDetail: SessionScopeRow? = nil,
		expansion: @escaping SectionExpansion = { _ in .constant(true) },
		actions: SessionScopeActions = .inert
	) {
		self.panel = panel
		self.expansion = expansion
		self.actions = actions
		_signalNavigation = State(initialValue: initialNavigation)
		_originDetail = State(initialValue: initialOriginDetail)
	}

	var body: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenSections) {
			if panel.available {
				if let detail = signalNavigation.detail {
					signalDetail(detail)
				} else if let originDetail {
					originDetailView(originDetail)
				} else {
					overview
				}
			} else {
				UnavailableRow()
			}
		}
		// A detail belongs to the selection it was opened from; any new
		// selection returns to the list rather than mixing identities.
		.onChange(of: panel.scope.selectionKey) { _, _ in
			originDetail = nil
			commandCopy = nil
			_ = signalNavigation.close()
		}
		.onChange(of: panel.scope.announcement) { _, announcement in
			guard let announcement else { return }
			NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested,
				userInfo: [.announcement: announcement, .priority: NSAccessibilityPriorityLevel.medium.rawValue])
		}
		.task(id: actions.synchronizationKey) {
			await actions.synchronize()
		}
	}

	private var overview: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenSections) {
			scopeHeader
			if panel.scope.state == .ready {
				StatChipRow(chips: panel.scope.stats)
				if let missing = panel.scope.missingDurationNote {
					note(missing)
				}
				sessionRows
			}
			// The signals are their own data domain: a selection with no listed
			// session still shows them, each family with its own availability.
			if panel.scope.state == .ready {
				VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
					HStack(alignment: .firstTextBaseline) {
						Text(t(DesktopCopy.sessionsSignals))
							.font(.caption.weight(.semibold))
							.foregroundStyle(DesktopVisualTheme.muted)
						Spacer()
						if !panel.workSignals.uncapturedSections.isEmpty {
							Text(t(DesktopCopy.notCapturedYet))
								.font(.caption2.weight(.medium))
								.foregroundStyle(DesktopVisualTheme.warning)
								.padding(.horizontal, 6)
								.padding(.vertical, 2)
								.background(DesktopVisualTheme.warning.opacity(0.14), in: Capsule())
						}
					}
					HStack(alignment: .top, spacing: MenuBarGeometry.betweenRows) {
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
			}
		}
	}

	private func note(_ text: String) -> some View {
		Text(text)
			.font(.caption)
			.foregroundStyle(DesktopVisualTheme.muted)
			.fixedSize(horizontal: false, vertical: true)
	}

	/// Scope control, its effect, the shown selection and the area's state.
	/// Selection is shown by text weight and a border, never by color alone.
	@ViewBuilder
	private var scopeHeader: some View {
		let scope = panel.scope
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			if !scope.choices.isEmpty {
				HStack(spacing: 2) {
					ForEach(scope.choices) { choice in
						Button {
							actions.choose(choice.id)
						} label: {
							Text(choice.label)
								.font(choice.pressed ? .body.weight(.semibold) : .body)
								.lineLimit(1)
								.fixedSize()
								.frame(maxWidth: .infinity, minHeight: 26)
								.contentShape(Rectangle())
						}
						.buttonStyle(.plain)
						.foregroundStyle(choice.pressed ? DesktopVisualTheme.text : DesktopVisualTheme.muted)
						.desktopSelectedSegment(choice.pressed)
						.overlay {
							if choice.pressed {
								RoundedRectangle(cornerRadius: 6, style: .continuous).strokeBorder(DesktopVisualTheme.line, lineWidth: 1)
							}
						}
						.focused($scopeFocus, equals: .scope(choice.id))
						.accessibilityLabel(choice.label)
						.accessibilityAddTraits(choice.pressed ? [.isSelected, .isButton] : .isButton)
					}
				}
				.padding(2)
				.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
				.disabled(!scope.choicesEnabled)
				.accessibilityElement(children: .contain)
				.accessibilityLabel(t(DesktopCopy.sessionScopeTitle))
				.accessibilityHint(t(DesktopCopy.sessionScopeNote))
				note(t(DesktopCopy.sessionScopeNote))
			}
			if let selection = scope.selectionLine {
				Text(selection)
					.font(.caption.weight(.semibold))
					.foregroundStyle(DesktopVisualTheme.text)
					.fixedSize(horizontal: false, vertical: true)
			}
			if let notice = scope.notice {
				Label {
					Text(notice).fixedSize(horizontal: false, vertical: true)
				} icon: {
					Image(systemName: scope.state == .ready && scope.retryLabel == nil ? "info.circle" : "exclamationmark.triangle.fill")
						.foregroundStyle(scope.state == .ready && scope.retryLabel == nil ? DesktopVisualTheme.info : DesktopVisualTheme.warning)
				}
				.font(.caption)
				.foregroundStyle(DesktopVisualTheme.text)
			}
			if let unknown = scope.unknownLine {
				note(unknown)
			}
			if let snapshotTime = scope.snapshotTime {
				note(snapshotTime)
			}
			if let hint = scope.hint {
				note(hint)
			}
			if let retry = scope.retryLabel {
				Button(retry) {
					Task { await actions.retry() }
				}
				.buttonStyle(.borderless)
			}
		}
	}

	@ViewBuilder
	private var sessionRows: some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			if let empty = panel.scope.emptyCopy {
				note(empty)
			} else {
				VStack(alignment: .leading, spacing: 0) {
					ForEach(Array(panel.scope.rows.enumerated()), id: \.element.id) { index, row in
						Button {
							openOrigin(row)
						} label: {
							HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
								VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
									Text(row.title).font(.body).lineLimit(1).truncationMode(.middle)
									Text(row.detail).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
										.lineLimit(1).truncationMode(.middle)
								}
								Spacer(minLength: MenuBarGeometry.withinRow)
								VStack(alignment: .trailing, spacing: MenuBarGeometry.withinRow) {
									Text(row.classLabel).font(.caption.weight(.semibold))
										.multilineTextAlignment(.trailing)
										.fixedSize(horizontal: false, vertical: true)
									Text(row.when).font(.caption).foregroundStyle(DesktopVisualTheme.muted).monospacedDigit()
								}
							}
							.frame(maxWidth: .infinity, minHeight: MenuBarGeometry.rowMinimumHeight, alignment: .leading)
							.contentShape(Rectangle())
						}
						.buttonStyle(.plain)
						.focused($scopeFocus, equals: .row(row.id))
						.accessibilityElement(children: .combine)
						.accessibilityAddTraits(.isButton)
						if index < panel.scope.rows.count - 1 {
							Divider().overlay(DesktopVisualTheme.lineSoft)
						}
					}
				}
				.desktopCard()
			}
			note(t(DesktopCopy.sessionScopeProjectsNote))
		}
	}

	private func openOrigin(_ row: SessionScopeRow) {
		commandCopy = nil
		originDetail = row
		Task { @MainActor in
			await Task.yield()
			scopeFocus = .back
		}
	}

	/// Returns to the row that opened the detail, or to the scope control when
	/// that row is no longer in the list.
	private func closeOrigin() {
		let origin = originDetail?.id
		originDetail = nil
		commandCopy = nil
		Task { @MainActor in
			await Task.yield()
			if let origin, panel.scope.rows.contains(where: { $0.id == origin }) {
				scopeFocus = .row(origin)
			} else if let pressed = panel.scope.choices.first(where: \.pressed) {
				scopeFocus = .scope(pressed.id)
			}
		}
	}

	private func originDetailView(_ row: SessionScopeRow) -> some View {
		let detail = row.origin
		return VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			Button {
				closeOrigin()
			} label: {
				Label(t(DesktopCopy.sessionOriginBack), systemImage: "chevron.left")
			}
			.buttonStyle(.borderless)
			.keyboardShortcut(.cancelAction)
			.focused($scopeFocus, equals: .back)
			VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
				Text(detail.sessionID)
					.font(.headline)
					.textSelection(.enabled)
					.fixedSize(horizontal: false, vertical: true)
					.accessibilityAddTraits(.isHeader)
				note(detail.subtitle)
				ForEach([
					(t(DesktopCopy.sessionOriginEffective), detail.effective),
					(t(DesktopCopy.sessionOriginAutomatic), detail.automatic),
					(t(DesktopCopy.sessionOriginReason), detail.reason),
					(t(DesktopCopy.sessionOriginRuleVersion), detail.ruleVersion),
					(t(DesktopCopy.sessionOriginOverride), detail.override),
					(t(DesktopCopy.sessionOriginOverrideRevision), detail.overrideRevision),
				], id: \.0) { label, value in
					VStack(alignment: .leading, spacing: 2) {
						Text(label).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
						Text(value).font(.body).fixedSize(horizontal: false, vertical: true)
					}
					.accessibilityElement(children: .combine)
				}
				note(t(DesktopCopy.sessionOriginReadOnly))
				Text(detail.command)
					.font(.caption.monospaced())
					.textSelection(.enabled)
					.fixedSize(horizontal: false, vertical: true)
					.padding(MenuBarGeometry.withinRow)
					.frame(maxWidth: .infinity, alignment: .leading)
					.background(DesktopVisualTheme.surfaceEmphasis, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
				Button(t(DesktopCopy.sessionOriginCopyCommand)) {
					copyCommand(detail.command)
				}
				.buttonStyle(.borderless)
				if let commandCopy {
					Text(commandCopy == .copied ? t(DesktopCopy.sessionOriginCopied) : t(DesktopCopy.sessionOriginCopyFailed))
						.font(.caption)
						.foregroundStyle(commandCopy == .copied ? DesktopVisualTheme.muted : DesktopVisualTheme.warning)
						.fixedSize(horizontal: false, vertical: true)
				}
			}
			.desktopCard()
		}
	}

	/// The copied text is exactly the visible command. A failed copy stays
	/// stated until the next action, so the command can be copied by hand.
	private func copyCommand(_ command: String) {
		NSPasteboard.general.clearContents()
		let copied = NSPasteboard.general.setString(command, forType: .string)
		commandCopy = copied ? .copied : .failed
		NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested, userInfo: [
			.announcement: copied ? t(DesktopCopy.sessionOriginCopied) : t(DesktopCopy.sessionOriginCopyFailed),
			.priority: NSAccessibilityPriorityLevel.medium.rawValue,
		])
	}

	@ViewBuilder
	private func signalDetail(_ section: WorkSignalSection) -> some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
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
					.font(.headline)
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
			ViewThatFits(in: .horizontal) {
				HStack(spacing: MenuBarGeometry.withinRow) {
					Image(systemName: summary.id.symbol)
						.foregroundStyle(summary.id.tint)
					Text(summary.title)
						.font(.caption.weight(.semibold))
						.fixedSize(horizontal: true, vertical: false)
					Spacer(minLength: 0)
					Image(systemName: "chevron.right")
						.font(.caption2)
						.foregroundStyle(DesktopVisualTheme.dim)
				}
				HStack(spacing: MenuBarGeometry.withinRow) {
					Image(systemName: summary.id.symbol)
						.foregroundStyle(summary.id.tint)
					Text(summary.title)
						.font(.caption.weight(.semibold))
						.lineLimit(1)
						.minimumScaleFactor(0.7)
						.layoutPriority(1)
				}
			}
			if let value = summary.value {
				Text(value)
					.font(.caption.weight(.semibold))
					.lineLimit(1)
					.minimumScaleFactor(0.72)
					.truncationMode(.tail)
			}
		}
		.padding(9)
		.frame(maxWidth: .infinity, minHeight: summary.value == nil ? 44 : 58, alignment: .leading)
		.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
		.overlay {
			RoundedRectangle(cornerRadius: 7, style: .continuous)
				.stroke(DesktopVisualTheme.lineSoft, lineWidth: 1)
		}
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

/// Below the filtered panels, stating its own fixed window. Neither filter
/// changes it, and the scope line is what keeps that honest where the user is
/// looking.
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
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			HStack(alignment: .firstTextBaseline, spacing: MenuBarGeometry.betweenRows) {
				HStack(spacing: MenuBarGeometry.withinRow) {
					Image(systemName: "clock.arrow.circlepath")
						.foregroundStyle(DesktopVisualTheme.accent)
						.accessibilityHidden(true)
					Text(t(DesktopCopy.rhythmTitle))
						.font(.subheadline.weight(.semibold))
				}
				Spacer()
				Text(block.scopeLine)
					.font(.caption2)
					.foregroundStyle(DesktopVisualTheme.dim)
					.lineLimit(1)
					.minimumScaleFactor(0.8)
			}
				if block.available {
					StatChipRow(chips: block.figures)
					CollapsibleSection(title: t(DesktopCopy.rhythmHourOfWeek), trailing: hoveredHourReadout, isExpanded: expansion("rhythm.hour-of-week")) {
						VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
						hourAxis
						grid
						}
					}
					.desktopCard(padding: MenuBarGeometry.betweenRows)
					CollapsibleSection(title: t(DesktopCopy.calendarTitle), trailing: hoveredCalendarReadout, isExpanded: expansion("rhythm.calendar")) {
						calendarGrid
				}
				.desktopCard(padding: MenuBarGeometry.betweenRows)
			} else {
				UnavailableRow()
			}
		}
		}

	private var hourAxis: some View {
		HStack(spacing: 2) {
			Color.clear.frame(width: 32, height: 1)
			HStack {
				Text("00")
				Spacer()
				Text("06")
				Spacer()
				Text("12")
				Spacer()
				Text("18")
				Spacer()
				Text("24")
			}
			.font(.caption2)
			.monospacedDigit()
			.foregroundStyle(DesktopVisualTheme.dim)
		}
	}

	private var hoveredHourReadout: String? {
		guard let id = hover.hourCellID,
			let cell = block.cells.first(where: { $0.id == id })
		else {
			return nil
		}
		return "\(DesktopFormat.weekday(mondayBased: cell.weekday)) \(DesktopFormat.hourWindow(cell.hour)) · \(DesktopFormat.tokens(cell.tokens)) \(t(DesktopCopy.settingsMenuBarValueTokens)) · \(cell.cost)"
	}

	private var hoveredCalendarReadout: String? {
		guard let id = hover.calendarBucketID,
			let bucket = block.calendar.first(where: { $0.id == id })
		else {
			return nil
		}
		return "\(bucket.label) · \(DesktopFormat.tokens(bucket.tokens)) \(t(DesktopCopy.settingsMenuBarValueTokens)) · \(bucket.cost)"
	}

	private var grid: some View {
		VStack(alignment: .leading, spacing: 2) {
			ForEach(0 ..< 7, id: \.self) { weekday in
				HStack(spacing: 2) {
					Text(DesktopFormat.weekday(mondayBased: weekday))
						.font(.caption)
						.foregroundStyle(DesktopVisualTheme.dim)
						.frame(width: 32, alignment: .leading)
					ForEach(block.cells.filter { $0.weekday == weekday }) { cell in
						RoundedRectangle(cornerRadius: 1)
							.fill(DesktopVisualTheme.info.opacity(max(0.12, Double(cell.intensity) / 100)))
							.overlay {
								if hover.hourCellID == cell.id {
									RoundedRectangle(cornerRadius: 1).stroke(DesktopVisualTheme.text, lineWidth: 1)
								}
							}
							.frame(maxWidth: .infinity)
							.frame(height: 9)
							.contentShape(Rectangle())
							.onHover { inside in hover.setHour(cell.id, inside: inside) }
							.help("\(cell.accessibilityLabel) · \(cell.accessibilityValue)")
							.accessibilityLabel(cell.accessibilityLabel)
							.accessibilityValue(cell.accessibilityValue)
					}
				}
			}
		}
	}

	private var calendarGrid: some View {
		let maximum = max(Int64(1), block.calendar.map(\.tokens).max() ?? 1)
		return LazyVGrid(
			columns: Array(repeating: GridItem(.flexible(), spacing: 3), count: 18),
			spacing: 3
		) {
			ForEach(block.calendar) { bucket in
				RoundedRectangle(cornerRadius: 2)
					.fill(DesktopVisualTheme.info.opacity(max(0.12, Double(bucket.tokens) / Double(maximum))))
					.overlay {
						if hover.calendarBucketID == bucket.id {
							RoundedRectangle(cornerRadius: 2).stroke(DesktopVisualTheme.text, lineWidth: 1)
						}
					}
					.aspectRatio(1, contentMode: .fit)
					.contentShape(Rectangle())
					.onHover { inside in hover.setCalendar(bucket.id, inside: inside) }
							.help("\(bucket.label) · \(DesktopFormat.tokens(bucket.tokens)) \(t(DesktopCopy.settingsMenuBarValueTokens)) · \(bucket.cost)")
					.accessibilityLabel(bucket.label)
					.accessibilityValue(bucket.accessibilityValue)
			}
		}
	}
}

struct QuotaPanelView: View {
	let clients: [DesktopSubscriptionClientV1]
	@State private var hoveredAllowance: String?
	@FocusState private var focusedAllowance: String?
	/// The sign-in deadline each open card has already passed, by client. The
	/// pill and the identity area withdraw together.
	@State private var expiredDeadlines: [String: Date] = [:]

	var body: some View {
		VStack(alignment: .leading, spacing: 8) {
			Text(t(DesktopCopy.quotaTitle)).font(.headline)
			if clients.isEmpty {
				Text(t(DesktopCopy.quotaNoWindows)).foregroundStyle(DesktopVisualTheme.dim)
			} else {
				ForEach(clients, id: \.client) { client in clientCard(client) }
			}
		}
	}

	enum CardRow: Hashable {
		case discarded, empty, failure, window(Int), officialResets, observedReset, planNotice, signIn
	}

	func cardRows(_ client: DesktopSubscriptionClientV1) -> [CardRow] {
		guard client.applicable, client.failure != .probeDisabled else { return [.empty] }
		if quotaDiscardedLabel(client) != nil { return [.discarded, .signIn] }
		var rows: [CardRow] = []
		if primaryReason(client) != nil {
			rows.append(.empty)
		} else {
			if client.failure != nil { rows.append(.failure) }
			rows.append(contentsOf: client.windows.indices.map(CardRow.window))
		}
		if client.resetAllowance?.remaining != nil { rows.append(.officialResets) }
		if client.observedResetAt != nil { rows.append(.observedReset) }
		if primaryReason(client) == nil, planUnavailableLabel(client) != nil { rows.append(.planNotice) }
		rows.append(.signIn)
		return rows
	}

	private func clientCard(_ client: DesktopSubscriptionClientV1) -> some View {
		let now = Date()
		let header = headerCaption(client, now: now)
		let rows = cardRows(client)
		return VStack(alignment: .leading, spacing: 9) {
			HStack(alignment: .center, spacing: 8) {
				Text(DesktopPresentationModelV1.clientDisplayLabel(client.client))
					.font(.system(size: 12, weight: .bold)).foregroundStyle(DesktopVisualTheme.muted)
					.lineLimit(1).fixedSize().layoutPriority(3)
				if let pill = planPill(client, now: now, expiredDeadline: expiredDeadlines[client.client]) {
					Text(verbatim: pill.text ?? "")
						.font(.system(size: 10, weight: .medium)).foregroundStyle(DesktopVisualTheme.muted)
						.lineLimit(1).truncationMode(.tail)
						.padding(.horizontal, 6).padding(.vertical, 1)
						.overlay { Capsule().strokeBorder(DesktopVisualTheme.lineSoft, lineWidth: 1) }
						.help(pill.help)
						.accessibilityElement(children: .ignore)
						.accessibilityLabel(pill.help)
				}
				Spacer(minLength: 4).layoutPriority(-1)
				readingCaption(header).font(.system(size: 10, weight: .semibold))
					.multilineTextAlignment(.trailing).layoutPriority(2)
			}
			ForEach(rows, id: \.self) { row in
				switch row {
				case .discarded:
					if let discarded = quotaDiscardedLabel(client) {
						QuotaMissingRow(label: t(DesktopCopy.quotaTitle), value: t(DesktopCopy.quotaDiscarded), reason: discarded)
					}
				case .empty:
					if let reason = primaryReason(client) {
						QuotaMissingRow(label: t(reason == .probeDisabled ? DesktopCopy.quotaTitle : DesktopCopy.quotaNoWindows),
							value: missingWord(reason), reason: reasonLabel(reason), detail: parseDetailLabel(client))
					}
				case .failure:
					if let failure = client.failure {
						Text(reasonLabel(failure)).font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim)
							.accessibilityElement(children: .ignore)
							.accessibilityLabel(reasonLabel(failure))
						if let detail = parseDetailLabel(client) {
							Text(detail).font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim)
						}
					}
				case .planNotice:
					if let notice = planUnavailableLabel(client) {
						QuotaMissingRow(label: t(DesktopCopy.quotaPlan), value: t(DesktopCopy.quotaUnavailable), reason: notice)
					}
				case let .window(index):
					windowRow(client.windows, at: index, header: header, now: now)
				case .officialResets:
					if let allowance = client.resetAllowance, let remaining = allowance.remaining {
						QuotaSeparatedSection {
							allowanceRow(client: client.client, allowance: allowance, remaining: remaining)
						}
					}
				case .observedReset:
					if let observed = client.observedResetAt {
						QuotaSeparatedSection {
							QuotaResetRow(label: t(DesktopCopy.quotaLocallyObservedReset), value: DesktopFormat.ago(observed, now: now))
						}
					}
				case .signIn:
					QuotaIdentitySection(client: client, expiredDeadline: Binding(
						get: { expiredDeadlines[client.client] }, set: { expiredDeadlines[client.client] = $0 }
					))
				}
			}
		}
		.padding(.horizontal, 12)
		.padding(.vertical, 11)
		.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
		.overlay { RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(DesktopVisualTheme.lineSoft, lineWidth: 1) }
	}

	// Codex PR #5 eleventh review, P2: a missing reset time was silently
	// omitted from windowRow instead of rendering unavailable with a reason,
	// unlike every other absent field on this card. Extracted so the
	// resetsAtReason branch is directly testable without rendering.
	func windowResetLabel(_ window: DesktopSubscriptionWindowV1, now: Date = Date(), spoken: Bool = false) -> String? {
		if let resets = window.resetsAt {
			guard let remaining = DesktopFormat.timestamp(resets)?.timeIntervalSince(now) else { return t(DesktopCopy.quotaUnavailable) }
			if remaining <= 0 { return t(DesktopCopy.quotaResetsNow) }
			return t(DesktopCopy.quotaResetsIn, DesktopFormat.quotaCountdown(seconds: remaining, spoken: spoken))
		}
		if let reason = window.resetsAtReason {
			return reasonLabel(reason)
		}
		return nil
	}

	private func windowRow(_ windows: [DesktopSubscriptionWindowV1], at index: Int, header: ReadingCaption, now: Date) -> some View {
		let window = windows[index]
		// Equal spans can have model names that truncate to the same prefix.
		// Show the position only when the full label is already duplicated or
		// the model must be truncated beside the span.
		let ordinal = windowOrdinal(windows, at: index)
		let fullLabel = QuotaWindowName.distinct(windows, at: index, span: windowSpan)
		let countdown = windowResetLabel(window, now: now)
		let spoken = windowResetLabel(window, now: now, spoken: true)
		let value = quotaPercentText(window.usedPercent)
		return VStack(alignment: .leading, spacing: 3) {
			VStack(alignment: .leading, spacing: 5) {
				ViewThatFits(in: .horizontal) {
					HStack(alignment: .firstTextBaseline, spacing: 0) {
						fullWindowLabel(fullLabel).fixedSize(horizontal: true, vertical: false)
						Spacer(minLength: 8)
						windowValues(countdown: countdown, spoken: spoken, percent: value).fixedSize(horizontal: true, vertical: false)
					}
					VStack(alignment: .leading, spacing: 2) {
						ViewThatFits(in: .horizontal) {
							fullWindowLabel(fullLabel).fixedSize(horizontal: true, vertical: false)
							truncatedWindowLabel(window, fullLabel: fullLabel, suffix: ordinal)
						}
						windowValues(countdown: countdown, spoken: spoken, percent: value)
							.frame(maxWidth: .infinity, alignment: .trailing)
					}
				}
				.font(.system(size: 12))
				QuotaWindowBar(usedPercent: window.usedPercent)
					.accessibilityLabel(fullLabel)
					.accessibilityValue(value)
			}
			if let caption = windowProvenanceCaption(window, header: header, now: now) {
				readingCaption(caption).font(.system(size: 10))
			}
		}
	}

	func windowOrdinal(_ windows: [DesktopSubscriptionWindowV1], at index: Int) -> String {
		QuotaWindowName.ordinal(windows, at: index, span: windowSpan)
	}

	private func fullWindowLabel(_ label: String) -> some View {
		Text(verbatim: label).foregroundStyle(DesktopVisualTheme.text)
			.lineLimit(1).help(label).accessibilityLabel(label)
	}

	private func truncatedWindowLabel(_ window: DesktopSubscriptionWindowV1, fullLabel: String, suffix: String) -> some View {
		HStack(spacing: 0) {
			if let name = window.label, !name.isEmpty {
				Text(verbatim: name).lineLimit(1).truncationMode(.tail)
				Text(verbatim: " · " + windowSpan(window) + suffix).fixedSize()
			} else {
				Text(verbatim: fullLabel).lineLimit(1)
			}
		}
		.foregroundStyle(DesktopVisualTheme.text)
		.help(fullLabel)
		.accessibilityElement(children: .ignore)
		.accessibilityLabel(fullLabel)
	}

	private func windowValues(countdown: String?, spoken: String?, percent: String) -> some View {
		HStack(alignment: .firstTextBaseline, spacing: 8) {
			if let countdown {
				Text(countdown).fontWeight(.medium).foregroundStyle(DesktopVisualTheme.muted)
					.monospacedDigit().lineLimit(1)
					.accessibilityElement(children: .ignore)
					.accessibilityLabel(spoken ?? countdown)
			}
			Text(verbatim: percent)
				.font(.system(size: 12, weight: .semibold, design: .default).monospacedDigit())
				.foregroundStyle(DesktopVisualTheme.text)
				.lineLimit(1)
				.truncationMode(.head)
				.frame(width: 52, alignment: .trailing)
		}
	}

	func windowProvenanceCaption(_ window: DesktopSubscriptionWindowV1, header: ReadingCaption, now: Date = Date()) -> ReadingCaption? {
		guard let observedAt = window.observedAt else { return nil }
		let time = readingTime(observedAt, now: now)
		guard time != header.time else { return nil }
		return ReadingCaption(time: time, source: window.source.flatMap(sourceLabel))
	}


	private func allowanceRow(client: String, allowance: DesktopResetAllowanceV1, remaining: Int) -> some View {
		let key = "\(client).allowance"
		return QuotaResetRow(label: t(DesktopCopy.quotaOfficialResets), value: allowanceSummary(remaining), showsChevron: !allowance.credits.isEmpty)
			.contentShape(Rectangle())
			.onHover { hoveredAllowance = $0 && !allowance.credits.isEmpty ? key : nil }
			.focusable(!allowance.credits.isEmpty)
			.focused($focusedAllowance, equals: key)
			.help(allowance.credits.isEmpty ? "" : t(DesktopCopy.quotaShowCreditDetails))
			.accessibilityLabel(t(DesktopCopy.quotaOfficialResets))
			.accessibilityValue(allowanceSummary(remaining))
			.accessibilityAction {
				guard !allowance.credits.isEmpty else { return }
				focusedAllowance = focusedAllowance == key ? nil : key
			}
			.onExitCommand {
				hoveredAllowance = nil
				focusedAllowance = nil
			}
			.popover(isPresented: Binding(
				get: { !allowance.credits.isEmpty && (hoveredAllowance == key || focusedAllowance == key) },
				set: {
					if !$0 {
						hoveredAllowance = nil
						focusedAllowance = nil
					}
				}
			), arrowEdge: .trailing) {
				creditList(client: client, credits: allowance.credits)
			}
	}

	func creditList(client: String, credits: [DesktopResetCreditV1]) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			HStack(alignment: .firstTextBaseline, spacing: 8) {
				Text(t(DesktopCopy.quotaOfficialResets)).font(.system(size: 12, weight: .semibold)).foregroundStyle(DesktopVisualTheme.text)
				Spacer(minLength: 0)
				Text(DesktopPresentationModelV1.clientDisplayLabel(client)).font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.dim)
			}
			.padding(.bottom, 6)
			Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1).padding(.bottom, 6)
			ForEach(Array(credits.enumerated()), id: \.element.key) { index, credit in
				if index > 0 { Rectangle().fill(DesktopVisualTheme.lineSoft).frame(height: 1) }
				creditRow(credit).padding(.vertical, 5)
			}
		}
		.padding(EdgeInsets(top: 10, leading: 12, bottom: 8, trailing: 12))
		.frame(width: 232)
	}

	private func creditRow(_ credit: DesktopResetCreditV1) -> some View {
		let now = Date()
		let times = creditTimes(credit, now: now)
		return VStack(alignment: .leading, spacing: 1) {
			HStack(alignment: .firstTextBaseline, spacing: 8) {
				Text(verbatim: credit.title).foregroundStyle(DesktopVisualTheme.muted).fixedSize(horizontal: false, vertical: true)
				Spacer(minLength: 0)
				if let status = creditStatus(credit.status) {
					Text(verbatim: status).fontWeight(.medium).foregroundStyle(DesktopVisualTheme.text)
				}
			}
			.font(.system(size: 11))
			if !times.isEmpty {
				Text(verbatim: times).font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim)
					.fixedSize(horizontal: false, vertical: true)
					.accessibilityElement(children: .ignore)
					.accessibilityLabel(creditTimes(credit, now: now, spoken: true))
			}
		}
	}

	/// A status this client does not know is not shown.
	func creditStatus(_ status: String) -> String? {
		switch status {
		case "available": t(DesktopCopy.quotaCreditAvailable)
		case "used": t(DesktopCopy.quotaCreditUsed)
		case "expired": t(DesktopCopy.quotaCreditExpired)
		default: nil
		}
	}

	/// `granted 18 days ago · expires in 12d`. A passed expiry counts as no
	/// time left; the credit's own status says that it expired.
	func creditTimes(_ credit: DesktopResetCreditV1, now: Date, spoken: Bool = false) -> String {
		let granted = credit.grantedAt.map { t(DesktopCopy.quotaCreditGranted, DesktopFormat.ago($0, now: now)) }
		let expires = credit.expiresAt.flatMap(DesktopFormat.timestamp).map {
			t(DesktopCopy.quotaCreditExpires, DesktopFormat.quotaCountdown(seconds: $0.timeIntervalSince(now), spoken: spoken))
		}
		return [granted, expires].compactMap { $0 }.joined(separator: " · ")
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
	/// account behind this quota.
	func planPill(_ client: DesktopSubscriptionClientV1, now: Date = Date(), expiredDeadline: Date? = nil) -> QuotaPlanPresentation? {
		QuotaPlanPresentation.pill(client, now: now, expiredDeadline: expiredDeadline)
	}

	/// ux/menubar.md §4: the discarded row's sentence, chosen by
	/// `quota_context.reason`. Reading off and a non-applicable client keep
	/// their own collapsed rows.
	func quotaDiscardedLabel(_ client: DesktopSubscriptionClientV1) -> String? {
		guard client.applicable, client.failure != .probeDisabled, let context = client.quotaContext.value else { return nil }
		switch context.reason {
		case .signedOut: return t(DesktopCopy.quotaContextSignedOut)
		case .nonSubscription: return t(DesktopCopy.quotaContextNonSubscription)
		case .identityKeyReset: return t(DesktopCopy.quotaContextKeyReset)
		case .contextChanged, .unrecognized: return t(DesktopCopy.quotaContextChanged)
		}
	}

	/// ux/menubar.md §5: the second, smaller line under `Output shape not
	/// recognized`. A legacy producer without `failure_detail` shows only the
	/// original wording.
	func parseDetailLabel(_ client: DesktopSubscriptionClientV1) -> String? {
		guard client.failure == .parseFailed, client.quotaContext.value == nil else { return nil }
		switch client.failureDetail.value {
		case .missingLine: return t(DesktopCopy.quotaParseDetailMissingLine)
		case .shapeInvalid: return t(DesktopCopy.quotaParseDetailShapeInvalid)
		case .timezoneUnresolved: return t(DesktopCopy.quotaParseDetailTimezoneUnresolved)
		case .unrecognized, nil: return nil
		}
	}

	// Codex PR #5 fifth review, P2: a successful probe that legitimately
	// returns no windows (e.g. Codex's explicit-empty `rateLimitsByLimitId:
	// {}`) has a current `observedAt` and no `failure`; defaulting it to
	// `.neverProbed` would contradict that successful observation and hide
	// the intended `.notReported` state. `observedAt` distinguishes the two.
	func primaryReason(_ client: DesktopSubscriptionClientV1) -> DesktopQuotaReasonV1? {
		if !client.applicable { return client.applicableReason ?? .notOfficial }
		if client.failure == .probeDisabled { return .probeDisabled }
		if client.windows.isEmpty {
			return client.failure ?? (client.observedAt != nil ? .notReported : .neverProbed)
		}
		return nil
	}
	private func missingWord(_ reason: DesktopQuotaReasonV1) -> String { reason == .notOfficial ? t(DesktopCopy.quotaNotApplicable) : reason == .probeDisabled ? t(DesktopCopy.quotaNotRead) : t(DesktopCopy.quotaUnavailable) }
	private func reasonLabel(_ reason: DesktopQuotaReasonV1) -> String {
		switch reason { case .notReported: t(DesktopCopy.quotaReasonNotReported); case .notOfficial: t(DesktopCopy.quotaReasonNotOfficial); case .neverProbed: t(DesktopCopy.quotaReasonNeverProbed); case .probeFailed: t(DesktopCopy.quotaReasonProbeFailed); case .parseFailed: t(DesktopCopy.quotaReasonParseFailed); case .notConsented: t(DesktopCopy.quotaReasonNotConsented); case .probeDisabled: t(DesktopCopy.quotaReasonProbeDisabled) }
	}
	func windowLabel(_ window: DesktopSubscriptionWindowV1) -> String {
		QuotaWindowName.make(label: window.label, span: windowSpan(window))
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
	func quotaPercentText(_ value: Double) -> String {
		if abs(value.rounded() - value) < 0.05 { return String(format: "%.0f%%", value) }
		return String(format: "%.1f%%", value)
	}
	private func sourceLabel(_ source: DesktopQuotaSourceV1) -> String? {
		switch source {
		case .codexAppServer: t(DesktopCopy.quotaSourceCodexAppServer)
		case .claudeStatusLine: t(DesktopCopy.quotaSourceClaudeStatusLine)
		case .claudeUsageProse: t(DesktopCopy.quotaSourceClaudeUsageProse)
		case .claudeLocalCache: t(DesktopCopy.quotaSourceClaudeLocalCache)
		case .unrecognized: nil
		}
	}
	struct ReadingCaption: Equatable {
		let time: String
		let source: String?
		var stale = false

		var text: String { stale ? time + " · " + t(DesktopCopy.quotaStale) : time }
		var help: String { [source, text].compactMap { $0 }.joined(separator: " · ") }
	}

	/// The title line's right side: `—` when discarded, reading is off, or
	/// nothing has been read yet.
	func headerCaption(_ client: DesktopSubscriptionClientV1, now: Date = Date()) -> ReadingCaption {
		guard quotaDiscardedLabel(client) == nil, client.failure != .probeDisabled, let observedAt = client.observedAt else {
			return ReadingCaption(time: "—", source: nil)
		}
		return ReadingCaption(time: readingTime(observedAt, now: now),
			source: client.source.flatMap(sourceLabel), stale: client.stale)
	}

	private func readingTime(_ observedAt: String, now: Date) -> String {
		if let observed = DesktopFormat.timestamp(observedAt), now.timeIntervalSince(observed) < 60 {
			return t(DesktopCopy.quotaJustRead)
		}
		return t(DesktopCopy.quotaObservedAt, DesktopFormat.ago(observedAt, now: now))
	}

	private func readingCaption(_ caption: ReadingCaption) -> some View {
		Text(verbatim: caption.text).foregroundStyle(DesktopVisualTheme.dim)
			.help(caption.help)
			.accessibilityElement(children: .ignore)
			.accessibilityLabel(caption.help)
	}

}

/// The thin quota meter, with a genuinely empty track at zero.
struct QuotaWindowBar: View {
	let usedPercent: Double

	var body: some View {
		let value = min(max(usedPercent, 0), 100)
		GeometryReader { track in
			ZStack(alignment: .leading) {
				Capsule().fill(DesktopVisualTheme.surfaceEmphasis)
				if value > 0 {
					Capsule().fill(fillColor).frame(width: track.size.width * value / 100)
				}
			}
		}
		.frame(height: 4)
		.clipShape(Capsule())
		.accessibilityRepresentation { ProgressView(value: value, total: 100) }
	}

	private var fillColor: Color {
		switch QuotaTone(usedPercent: usedPercent) {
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
	var detail: String?

	var body: some View {
		QuotaSeparatedSection {
			VStack(alignment: .leading, spacing: 2) {
				HStack(alignment: .firstTextBaseline, spacing: 8) {
					Text(label).foregroundStyle(DesktopVisualTheme.muted)
					Spacer(minLength: 0)
					Text(value).fontWeight(.medium).foregroundStyle(DesktopVisualTheme.dim)
				}
				.font(.system(size: 12))
				Group {
					Text(reason)
					if let detail { Text(detail) }
				}
				.font(.system(size: 10))
				.foregroundStyle(DesktopVisualTheme.dim)
				.fixedSize(horizontal: false, vertical: true)
			}
			.accessibilityElement(children: .ignore)
			.accessibilityLabel([label, value, reason, detail].compactMap { $0 }.joined(separator: QuotaIdentityPunctuation.comma))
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
	let association: String?
	let attribution: String?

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
			(association ?? attribution).map { Detail(text: $0, dim: attribution != nil) },
			meta.map { Detail(text: $0, dim: true) },
		].compactMap { $0 }
	}

	static func attributionFallback(_ client: DesktopSubscriptionClientV1) -> String? {
		guard client.applicable, client.failure != .probeDisabled, !client.attributionConfirmed else { return nil }
		return t(DesktopCopy.quotaAttributionUnconfirmed)
	}
	/// Deadline for the current presentation, if applicable.
	let currentUntil: Date?
	var isCurrent: Bool { currentUntil != nil }
	let accessibilityLabel: String

	static func make(_ client: DesktopSubscriptionClientV1, now: Date, expiredDeadline: Date? = nil) -> Self? {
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

		let organization = hasEmail ? identity.organizationName.value.flatMap { name in
			name.isEmpty ? nil : t(DesktopCopy.quotaIdentityOrganization, name)
		} : nil
		let identifiedCurrent = state == .identified && isCurrent
		let association: String? = if state == .identified && hasEmail {
			t(client.quotaAssociationConfirmed(now: now, expiredDeadline: expiredDeadline)
				? DesktopCopy.quotaIdentityAssociationConfirmed : DesktopCopy.quotaIdentityAssociationUnconfirmed)
		} else { nil }
		let attribution = association == nil ? attributionFallback(client) : nil

		let pill = QuotaPlanPresentation.pill(client, now: now, expiredDeadline: expiredDeadline)
		let identityPlan = hasEmail ? QuotaPlanPresentation.make(identity.planDisplay, legacyPlan: nil) : nil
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
			t(DesktopCopy.quotaIdentityLastRead, DesktopFormat.ago($0, now: now))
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
		let meta = [time, reason].compactMap { $0 }.joined(separator: " · ")

		let lead: Lead = if hasEmail, let masked { .email(label: rowALabel, masked: masked, lastKnown: lastKnown) } else { .status(statusLabel) }
		let spokenName: String = if case let .email(label, value, _) = lead { label + " " + spokenMaskedEmail(value) } else { statusLabel }
		let head = DesktopPresentationModelV1.clientDisplayLabel(client.client) + " " + spokenName
		let timeSummary = meta.isEmpty ? nil : meta
		let spoken = ([head] + [organization, planSpeech, association ?? attribution, timeSummary].compactMap { $0 })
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
			attribution: attribution,
			currentUntil: isCurrent ? currentUntil : nil,
			accessibilityLabel: spoken
		)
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
	@Binding var expiredDeadline: Date?

	var body: some View {
		if let identity = QuotaIdentityPresentation.make(client, now: Date(), expiredDeadline: expiredDeadline) {
			QuotaIdentityView(identity: identity)
				.task(id: identity.currentUntil) {
					guard let deadline = identity.currentUntil else { return }
					do {
						try await Task.sleep(for: .seconds(max(0, deadline.timeIntervalSinceNow)))
						try Task.checkCancellation()
					} catch { return }
					expiredDeadline = deadline
				}
		} else if let attribution = QuotaIdentityPresentation.attributionFallback(client) {
			QuotaSeparatedSection {
				Text(attribution).font(.system(size: 10)).foregroundStyle(DesktopVisualTheme.dim)
					.fixedSize(horizontal: false, vertical: true)
			}
		}
	}
}

/// ux/menubar.md §2 row 5 and §6: a separated, non-interactive area at the
/// bottom of the card, read by VoiceOver as one element.
struct QuotaIdentityView: View {
	let identity: QuotaIdentityPresentation

	var body: some View {
		QuotaSeparatedSection {
			VStack(alignment: .leading, spacing: 3) {
				switch identity.lead {
				case let .email(label, masked, lastKnown):
					HStack(alignment: .firstTextBaseline, spacing: 8) {
						Text(label).foregroundStyle(DesktopVisualTheme.muted)
							.lineLimit(1).fixedSize().layoutPriority(2)
						Spacer(minLength: 0)
						// Middle truncation keeps both the mailbox start and the
						// top-level domain visible at 280 pt.
						Text(verbatim: masked)
							.fontWeight(lastKnown ? .regular : .semibold)
							.foregroundStyle(lastKnown ? DesktopVisualTheme.muted : DesktopVisualTheme.text)
							.lineLimit(1).truncationMode(.middle)
							.help(masked)
					}
					.font(.system(size: 11))
				case let .status(status):
					Text(status).font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.muted)
						.fixedSize(horizontal: false, vertical: true)
				}
				if !identity.details.isEmpty { QuotaIdentityDetails(details: identity.details) }
			}
		}
		.accessibilityElement(children: .ignore)
		.accessibilityLabel(identity.accessibilityLabel)
	}
}

struct QuotaIdentityDetails: View {
	let details: [QuotaIdentityPresentation.Detail]

	var body: some View {
		QuotaIdentityDetailLayout {
			ForEach(Array(details.enumerated()), id: \.offset) { index, detail in
				if index > 0 { QuotaIdentitySeparator() }
				let text = Text(verbatim: detail.text)
					.foregroundStyle(detail.warning ? DesktopVisualTheme.warning : detail.dim ? DesktopVisualTheme.dim : DesktopVisualTheme.muted)
					.lineLimit(detail.wraps ? nil : 1)
					.truncationMode(.tail)
					.fixedSize(horizontal: false, vertical: true)
				if let help = detail.help { text.help(help) } else { text }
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
