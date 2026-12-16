import SwiftUI

/// The shared pieces of the panel's cards: one card heading, one row with an
/// optional bar, and the control that opens the rest of a list.
struct PanelCard<Trailing: View, Content: View>: View {
	let title: String
	@ViewBuilder let trailing: Trailing
	@ViewBuilder let content: Content

	var body: some View {
		VStack(alignment: .leading, spacing: 9) {
			HStack(alignment: .firstTextBaseline, spacing: 8) {
				Text(title)
					.font(.system(size: 11, weight: .medium))
					.foregroundStyle(DesktopVisualTheme.muted)
					.accessibilityAddTraits(.isHeader)
				Spacer(minLength: 0)
				trailing
			}
			.frame(minHeight: MenuBarGeometry.line(14))
			content
		}
		.frame(maxWidth: .infinity, alignment: .leading)
		.panelCard()
	}
}

extension PanelCard where Trailing == EmptyView {
	init(title: String, @ViewBuilder content: () -> Content) {
		self.init(title: title, trailing: { EmptyView() }, content: content)
	}
}

extension View {
	func panelCard() -> some View {
		padding(.horizontal, 13)
			.padding(.vertical, 12)
			.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
			.overlay { RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(DesktopVisualTheme.lineSoft, lineWidth: 1) }
	}
}

/// A card that only says why there is nothing in it.
struct PanelNote: View {
	let text: String

	var body: some View {
		Text(text)
			.font(.system(size: 12))
			.foregroundStyle(DesktopVisualTheme.dim)
			.multilineTextAlignment(.center)
			.fixedSize(horizontal: false, vertical: true)
			.frame(maxWidth: .infinity)
			.padding(.vertical, 22)
			.panelCard()
	}
}

/// Widths of a stacked bar whose every visible part keeps a minimum width.
enum StackedBar {
	static func widths(shares: [Double], total: CGFloat, minimum: CGFloat, spacing: CGFloat = 0) -> [CGFloat] {
		let available = max(0, total - spacing * CGFloat(max(0, shares.count - 1)))
		var widths = [CGFloat](repeating: 0, count: shares.count)
		var open = shares.indices.filter { shares[$0] > 0 }
		var remaining = available
		// Raising one part to the minimum shrinks the others, so settle in rounds.
		while !open.isEmpty {
			let sum = open.reduce(0) { $0 + shares[$1] }
			let short = open.filter { remaining * shares[$0] / sum < minimum }
			guard !short.isEmpty, CGFloat(open.count) * minimum <= remaining else {
				for index in open { widths[index] = remaining * shares[index] / sum }
				break
			}
			for index in short {
				widths[index] = minimum
				remaining -= minimum
			}
			open.removeAll(where: short.contains)
		}
		return widths
	}
}

/// The length of a row's bar: never shorter than 1.5 % when there is something.
enum RowBar {
	static func fraction(_ share: Double) -> Double {
		share > 0 ? min(1, max(share, 0.015)) : 0
	}
}

struct RowBarView: View {
	struct Segment: Equatable {
		let color: Color
		let share: Double
	}

	let share: Double
	let segments: [Segment]
	private static let spacing: CGFloat = 0
	private static let minimum: CGFloat = 2

	static func segmentWidths(share: Double, shares: [Double], track: CGFloat) -> [CGFloat] {
		let minimumLength = CGFloat(shares.count) * minimum + CGFloat(max(0, shares.count - 1)) * spacing
		let length = share > 0 ? min(track, max(track * RowBar.fraction(share), minimumLength)) : 0
		return StackedBar.widths(shares: shares, total: length, minimum: minimum, spacing: spacing)
	}

	var body: some View {
		GeometryReader { geometry in
			let positive = segments.filter { $0.share > 0 }
			let widths = Self.segmentWidths(share: share, shares: positive.map(\.share), track: geometry.size.width)
			HStack(spacing: Self.spacing) {
				ForEach(Array(positive.enumerated()), id: \.offset) { index, segment in
					Rectangle().fill(segment.color).frame(width: widths[index])
				}
			}
			.clipShape(UnevenRoundedRectangle(bottomTrailingRadius: 3, topTrailingRadius: 3))
		}
		.frame(height: 4)
		.background(DesktopVisualTheme.surfaceEmphasis)
		.clipShape(RoundedRectangle(cornerRadius: 3))
		.accessibilityHidden(true)
	}
}

/// Name, value, share, bar. Value and share columns keep their width so rows
/// of different cards line up.
enum PanelRowEmphasis { case value, share }

struct PanelRow<Label: View>: View {
	var dot: Color?
	let value: String
	var shareText: String?
	var bar: (share: Double, segments: [RowBarView.Segment])?
	var emphasis = PanelRowEmphasis.value
	@ViewBuilder let label: Label

	var body: some View {
		let narrow = MenuBarGeometry.isNarrow
		VStack(alignment: .leading, spacing: 5) {
			HStack(alignment: .firstTextBaseline, spacing: narrow ? 5 : 8) {
				HStack(alignment: .firstTextBaseline, spacing: narrow ? 4 : 6) {
					if let dot {
						Circle().fill(dot).frame(width: 7, height: 7)
							.alignmentGuide(.firstTextBaseline) { $0[.bottom] + 1 }
					}
					label
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				Text(verbatim: value)
					.fontWeight(emphasis == .value ? .semibold : .regular)
					.foregroundStyle(emphasis == .value ? DesktopVisualTheme.text : DesktopVisualTheme.muted)
					.fixedSize()
				if let shareText {
					Text(verbatim: shareText)
						.fontWeight(emphasis == .share ? .semibold : .regular)
						.foregroundStyle(emphasis == .share ? DesktopVisualTheme.text : DesktopVisualTheme.muted)
						.fixedSize()
						.frame(width: 44, alignment: .trailing)
				}
			}
			.font(.system(size: 12))
			.monospacedDigit()
			.lineLimit(1)
			if let bar {
				RowBarView(share: bar.share, segments: bar.segments)
			}
		}
		.frame(maxWidth: .infinity, alignment: .leading)
		.contentShape(Rectangle())
	}
}

/// A model with its client when both clients are listed together.
struct ModelName: View {
	let name: String
	let client: String?

	var body: some View {
		HStack(alignment: .firstTextBaseline, spacing: 4) {
			Text(verbatim: name).lineLimit(1).truncationMode(.middle)
			if let client { Text(verbatim: "· \(client)").fixedSize() }
		}
	}
}

struct MoreRowsButton: View {
	let rest: Int
	@Binding var isExpanded: Bool

	var body: some View {
		if rest > 0 {
			Button {
				isExpanded.toggle()
			} label: {
				HStack(spacing: 4) {
					Text(isExpanded ? t(DesktopCopy.listLess) : t(DesktopCopy.noticeMore, Int64(rest)))
					Image(systemName: isExpanded ? "chevron.up" : "chevron.down")
						.font(.system(size: 8, weight: .medium))
						.accessibilityHidden(true)
				}
				.font(.system(size: 11))
				.foregroundStyle(DesktopVisualTheme.dim)
				.frame(minHeight: 24)
				.contentShape(Rectangle())
			}
			.buttonStyle(.plain)
			.padding(.top, -4)
			.padding(.bottom, -5)
			.accessibilityAddTraits(.isButton)
		}
	}
}

/// A small icon whose only content is its explanation.
struct HintIcon: View {
	let id: String
	let label: String
	let lines: [String]
	var symbol = "info.circle"

	var body: some View {
		Image(systemName: symbol)
			.font(.system(size: 12))
			.foregroundStyle(DesktopVisualTheme.dim)
			.frame(width: 24, height: 24)
			.contentShape(Rectangle())
			.accessibilityElement(children: .ignore)
			.accessibilityLabel(label)
			.hint(id, lines)
	}
}

struct HintIconButton: View {
	let id: String
	let label: String
	let lines: [String]
	var titled = false
	let action: () -> Void

	var body: some View {
		Button(action: action) {
			Image(systemName: "info.circle")
				.font(.system(size: 12))
				.foregroundStyle(DesktopVisualTheme.dim)
				.frame(width: 24, height: 24)
				.contentShape(Rectangle())
		}
		.buttonStyle(.plain)
		.accessibilityLabel(label)
		.hint(id, lines, titled: titled, isControl: true)
	}
}

/// A domain that could not be read, while the rest of the panel stands.
struct DomainMissingCard: View {
	let title: String
	let label: String

	var body: some View {
		VStack(spacing: 6) {
			Image(systemName: "exclamationmark.circle").font(.system(size: 17)).accessibilityHidden(true)
			Text(title).font(.system(size: 12, weight: .semibold)).multilineTextAlignment(.center)
			Text(label).font(.system(size: 11)).foregroundStyle(DesktopVisualTheme.dim)
		}
		.foregroundStyle(DesktopVisualTheme.warning)
		.fixedSize(horizontal: false, vertical: true)
		.frame(maxWidth: .infinity)
		.padding(.vertical, 28)
		.panelCard()
		.accessibilityElement(children: .combine)
	}
}

struct PanelMessage: View {
	let text: String
	var symbol: String?

	var body: some View {
		VStack(spacing: 10) {
			if let symbol { Image(systemName: symbol).font(.system(size: 22)).accessibilityHidden(true) }
			Text(text).font(.system(size: 12)).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
		}
		.foregroundStyle(DesktopVisualTheme.dim)
		.frame(maxWidth: .infinity)
		.containerRelativeFrame(.vertical) { height, _ in max(60, height - 70) }
		.accessibilityElement(children: .combine)
	}
}

/// Tiles of one label over one value, two in a row when four do not fit.
struct StatGrid: View {
	let chips: [StatChip]
	var fixedWidthChip: StatChip.ID? = nil

	var body: some View {
		let dense = chips.count > 3 && MenuBarGeometry.isNarrow
		let rows = dense ? stride(from: 0, to: chips.count, by: 2).map { Array(chips[$0 ..< min($0 + 2, chips.count)]) } : [chips]
		VStack(spacing: 6) {
			ForEach(rows, id: \.first?.id) { row in
				HStack(spacing: 6) {
					ForEach(row) { chip in
						tile(chip).fixedSize(horizontal: chip.id == fixedWidthChip, vertical: false)
					}
				}
			}
		}
	}

	private func tile(_ chip: StatChip) -> some View {
		VStack(alignment: .leading, spacing: 3) {
			Text(verbatim: chip.label)
				.font(.system(size: 10))
				.foregroundStyle(DesktopVisualTheme.dim)
				.minimumScaleFactor(0.72)
				.frame(minHeight: MenuBarGeometry.line(12))
			Text(verbatim: chip.value)
				.font(.system(size: 12, weight: .semibold))
				.monospacedDigit()
				.foregroundStyle(chip.accented ? DesktopVisualTheme.accent : DesktopVisualTheme.text)
				.minimumScaleFactor(0.7)
				.frame(minHeight: 15)
		}
		.lineLimit(1)
		.frame(maxWidth: .infinity, alignment: .leading)
		.padding(.horizontal, 8)
		.padding(.vertical, 7)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
		.accessibilityElement(children: .ignore)
		.accessibilityLabel(chip.label)
		.accessibilityValue(chip.value)
		.hint(chip.id, chip.hint)
	}
}
