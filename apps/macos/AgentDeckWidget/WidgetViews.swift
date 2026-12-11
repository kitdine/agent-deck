import SwiftUI
import WidgetKit

private enum WidgetPalette {
	static let accent = Color(red: 0.949, green: 0.396, blue: 0.059)
	static let info = Color(red: 0.231, green: 0.510, blue: 0.965)
	static let good = Color(red: 0.133, green: 0.773, blue: 0.369)
	static let warn = Color(red: 0.961, green: 0.620, blue: 0.043)
	static let modelTones = [
		Color(red: 0.447, green: 0.624, blue: 0.949),
		Color(red: 0.753, green: 0.443, blue: 0.929),
		Color(red: 0.271, green: 0.702, blue: 0.627),
		Color(red: 0.929, green: 0.557, blue: 0.275),
	]
	static let surfaceDark = Color(red: 0.071, green: 0.082, blue: 0.110)
	static let secondarySurface = Color.primary.opacity(0.055)
	static let track = Color.primary.opacity(0.11)
	static let divider = Color.primary.opacity(0.10)

	/// The prototype's quota tones (model-a, model-b) and the existing warning.
	static func quota(_ tone: QuotaTone) -> Color {
		switch tone {
		case .neutral: Color(red: 0.435, green: 0.561, blue: 0.839)
		case .elevated: Color(red: 0.690, green: 0.482, blue: 0.878)
		case .warning: warn
		}
	}

	/// The percentage's digits: body ink, then the tone from 75%. The tones read
	/// on dark as they are; on light, digits deepen to at least 4.5:1.
	static func quotaDigits(_ tone: QuotaTone, _ scheme: ColorScheme) -> Color {
		switch tone {
		case .neutral: .primary
		case .elevated: scheme == .dark ? quota(tone) : Color(red: 0.541, green: 0.310, blue: 0.780)
		case .warning: scheme == .dark ? quota(tone) : Color(red: 0.455, green: 0.314, blue: 0.055)
		}
	}

	static func model(_ index: Int) -> Color {
		modelTones[index % modelTones.count]
	}

	static func usageAccent(_ scheme: ColorScheme) -> Color {
		scheme == .dark ? accent : Color(red: 0.713, green: 0.278, blue: 0.020)
	}

	static func usageWarning(_ scheme: ColorScheme) -> Color {
		scheme == .dark ? warn : Color(red: 0.455, green: 0.314, blue: 0.055)
	}

	static func usageModel(_ index: Int, _ scheme: ColorScheme) -> Color {
		let lightTones = [
			Color(red: 0.290, green: 0.435, blue: 0.816),
			Color(red: 0.541, green: 0.310, blue: 0.784),
			Color(red: 0.169, green: 0.522, blue: 0.443),
			Color(red: 0.690, green: 0.416, blue: 0.220),
		]
		return scheme == .dark ? model(index) : lightTones[index % lightTones.count]
	}

	static func quality(_ value: String, _ scheme: ColorScheme) -> Color {
		switch value {
		case "determinable": scheme == .dark ? good : usageModel(2, scheme)
		case "inferred": usageModel(1, scheme)
		default: scheme == .dark ? warn : usageModel(3, scheme)
		}
	}

	static func trackInterior(_ scheme: ColorScheme) -> Color {
		scheme == .dark ? Color(red: 0.110, green: 0.137, blue: 0.188) : Color(red: 0.933, green: 0.945, blue: 0.965)
	}

	static func trackOutline(_ scheme: ColorScheme) -> Color {
		scheme == .dark ? Color(red: 0.529, green: 0.573, blue: 0.639) : Color(red: 0.490, green: 0.533, blue: 0.596)
	}

	static func heat(_ level: Int) -> Color {
		let opacity = [0.08, 0.18, 0.32, 0.48, 0.66, 0.86][min(max(level, 0), 5)]
		return info.opacity(opacity)
	}
}

struct WidgetAccessibilityDescriptor: Equatable {
	let label: String
	let value: String
}

enum WidgetAccessibility {
	static func metric(label: String, values: [String?]) -> WidgetAccessibilityDescriptor {
		WidgetAccessibilityDescriptor(
			label: label,
			value: values.compactMap { value in
				guard let value, !value.isEmpty else { return nil }
				return value
			}.joined(separator: ", ")
		)
	}

	static func topModel(
		period: DesktopUsagePeriodV1,
		top: DesktopPresentationModelV1,
		display: DesktopPresentationModelDisplay,
		share: WidgetShare,
		bundle: Bundle? = nil
	) -> WidgetAccessibilityDescriptor {
		metric(
			label: "\(WidgetCopy.text("Top model", bundle: bundle)): \(display.text)",
			values: [
				share.accessibilityText(bundle: bundle),
				"\(WidgetFormat.tokens(top.value.tokens)) \(WidgetCopy.text("of", bundle: bundle)) \(WidgetFormat.tokens(period.totals.tokens)) \(WidgetCopy.text("Tokens", bundle: bundle))",
			]
		)
	}

	static func modelRow(
		item: DesktopPresentationModelV1,
		display: DesktopPresentationModelDisplay,
		share: WidgetShare,
		bundle: Bundle? = nil
	) -> WidgetAccessibilityDescriptor {
		metric(
			label: display.text,
			values: ["\(WidgetFormat.tokens(item.value.tokens)) \(WidgetCopy.text("Tokens", bundle: bundle))",
				share.accessibilityText(bundle: bundle)]
		)
	}

	static func trend(
		_ trend: WidgetMagnitudeTrend,
		bundle: Bundle? = nil,
		locale: Locale = .current
	) -> WidgetAccessibilityDescriptor {
		let label = WidgetCopy.text("Usage trend", bundle: bundle)
		guard let first = trend.items.first, let last = trend.items.last else {
			return metric(label: label, values: [WidgetCopy.text("Data unavailable", bundle: bundle)])
		}
		let unit = WidgetCopy.text(trend.unitKey, bundle: bundle)
		let peak = trend.peakIndex.map { trend.items[$0] }
		let firstDate = WidgetFormat.date(first.date, locale: locale)
		let lastDate = WidgetFormat.date(last.date, locale: locale)
		return metric(label: label, values: [
			"\(WidgetCopy.text("Date range", bundle: bundle)): \(firstDate) – \(lastDate)",
			unit,
			peak.map {
				"\(WidgetCopy.text("Peak", bundle: bundle)): \(WidgetFormat.date($0.date, locale: locale)), \(amount($0.value, tokens: trend.usesTokens, bundle: bundle))"
			} ?? WidgetCopy.text("No activity", bundle: bundle),
			"\(WidgetCopy.text("Trend", bundle: bundle)): \(trendDirection(trend.values, bundle: bundle))",
		])
	}

	static func calendar(
		_ calendar: WidgetRhythmCalendar, bundle: Bundle? = nil, locale: Locale = .current
	) -> WidgetAccessibilityDescriptor {
		let label = WidgetCopy.text("90-day context", bundle: bundle)
		guard let first = calendar.items.first, let last = calendar.items.last else {
			return metric(label: label, values: [WidgetCopy.text("Data unavailable", bundle: bundle)])
		}
		let dates = calendar.peakDates.map { WidgetFormat.date($0, locale: locale) }.joined(separator: ", ")
		let firstDate = WidgetFormat.date(first.date, locale: locale)
		let lastDate = WidgetFormat.date(last.date, locale: locale)
		return metric(label: label, values: [
			"\(WidgetCopy.text("Date range", bundle: bundle)): \(firstDate) – \(lastDate)",
			dates.isEmpty ? WidgetCopy.text("No activity", bundle: bundle)
				: "\(WidgetCopy.text("Peak", bundle: bundle)): \(dates), \(WidgetFormat.tokens(calendar.maximum)) \(WidgetCopy.text("Tokens", bundle: bundle))",
		])
	}

	static func pricingCoverage(_ coverage: WidgetTrustCoverage, bundle: Bundle? = nil) -> WidgetAccessibilityDescriptor {
		metric(label: WidgetCopy.text("Pricing coverage", bundle: bundle), values: [
			coverage.share.accessibilityText(unknown: coverage.unknownReason(bundle: bundle), bundle: bundle),
			coverage.unpricedText(bundle: bundle),
		])
	}

	static func hourGrid(_ rhythm: DesktopUsageRhythmV1) -> WidgetAccessibilityDescriptor {
		let weekdays = WidgetFormat.weekdays
		let range = "\(WidgetFormat.weekday(weekdays[0])) – \(WidgetFormat.weekday(weekdays[6])), 00–24"
		guard let maximum = rhythm.intensities.max(), maximum > 0,
			let index = rhythm.intensities.firstIndex(of: maximum), index < weekdays.count * 24
		else {
			return metric(label: WidgetCopy.text("Activity by hour"), values: [
				"\(WidgetCopy.text("Date range")): \(range)",
				WidgetCopy.text("No activity"),
			])
		}
		let day = index / 24
		let hour = index % 24
		return metric(label: WidgetCopy.text("Activity by hour"), values: [
			"\(WidgetCopy.text("Date range")): \(range)",
			"\(WidgetCopy.text("Peak")): \(WidgetFormat.weekday(weekdays[day])) \(WidgetFormat.hourRange(start: hour, end: min(hour + 1, 24)))",
		])
	}

	static func trendDirection(_ values: [Double], bundle: Bundle? = nil) -> String {
		guard let first = values.first, let last = values.last else { return WidgetCopy.text("Steady", bundle: bundle) }
		if last > first { return WidgetCopy.text("Rising", bundle: bundle) }
		if last < first { return WidgetCopy.text("Falling", bundle: bundle) }
		return WidgetCopy.text("Steady", bundle: bundle)
	}

	private static func amount(_ value: DesktopPresentationValueV1, tokens: Bool, bundle: Bundle?) -> String {
		if tokens { return "\(WidgetFormat.tokens(value.tokens)) \(WidgetCopy.text("Tokens", bundle: bundle))" }
		return WidgetFormat.cost(value.providerCost, known: value.providerCost, incomplete: false)
	}
}

enum WidgetFailureAccessibilityRole: Hashable {
	case header
	case body
	case footer
}

struct WidgetFailureGeometryPreferenceKey: PreferenceKey {
	static let defaultValue = [WidgetFailureAccessibilityRole: CGRect]()

	static func reduce(
		value: inout [WidgetFailureAccessibilityRole: CGRect],
		nextValue: () -> [WidgetFailureAccessibilityRole: CGRect]
	) {
		value.merge(nextValue(), uniquingKeysWith: { _, new in new })
	}
}

struct WidgetFailureAccessibilityNode: Equatable {
	let role: WidgetFailureAccessibilityRole
	let descriptor: WidgetAccessibilityDescriptor
}

struct WidgetFailureAccessibilityPreferenceKey: PreferenceKey {
	static let defaultValue = [WidgetFailureAccessibilityNode]()
	static func reduce(value: inout [WidgetFailureAccessibilityNode], nextValue: () -> [WidgetFailureAccessibilityNode]) {
		value.append(contentsOf: nextValue())
	}
}

struct WidgetHeaderPresentation {
	let titleKey: String
	let title: String
	let scope: String
	let footerPeriod: String?

	init(entry: AgentDeckWidgetEntry, family: WidgetFamily, bundle: Bundle? = nil) {
		let compact = family == .systemSmall && entry.client != .all
		titleKey = switch entry.kind {
		case .magnitude: compact ? "Compact usage title" : "Usage"
		case .composition: compact ? "Mix" : "Breakdown"
		case .trust: compact ? "Trust" : "Attribution"
		case .rhythm: compact ? "Compact rhythm title" : "Activity"
		case .quota: "Quota"
		}
		title = WidgetCopy.text(titleKey, bundle: bundle)
		let client = WidgetCopy.client(entry.client, bundle: bundle)
		switch entry.kind {
		case .magnitude, .composition, .trust, .rhythm:
			let period = WidgetCopy.period(
				entry.kind == .trust ? .today : entry.kind == .rhythm ? .thirtyDays : entry.period, bundle: bundle
			)
			if family == .systemSmall {
				scope = compact ? client : period
				footerPeriod = compact ? period : nil
			} else {
				scope = "\(client) · \(period)"
				footerPeriod = nil
			}
		case .quota:
			let slots = entry.quotaSelection.clients(family: family)
			scope = slots.count == 2
				? WidgetCopy.text("Selected clients", bundle: bundle)
				: WidgetCopy.quotaClient(slots[0], bundle: bundle)
			footerPeriod = nil
		}
	}

	var accessibility: WidgetAccessibilityDescriptor {
		WidgetAccessibility.metric(label: title, values: [scope, footerPeriod])
	}
}

struct WidgetFailureSurfaceSemantics {
	let title: String
	let footer: String
	let accessibilityNodes: [WidgetFailureAccessibilityNode]
	let usesMotion = false

	init(entry: AgentDeckWidgetEntry, family: WidgetFamily, failure: WidgetLoadFailure, bundle: Bundle? = nil) {
		let header = WidgetHeaderPresentation(entry: entry, family: family, bundle: bundle)
		let presentation = failure.presentation
		title = WidgetCopy.text(presentation.titleKey, bundle: bundle)
		footer = WidgetCopy.text(presentation.footerKey, bundle: bundle)
		accessibilityNodes = [
			WidgetFailureAccessibilityNode(
				role: .header,
				descriptor: header.accessibility
			),
			WidgetFailureAccessibilityNode(
				role: .body,
				descriptor: WidgetAccessibility.metric(label: title, values: [])
			),
			WidgetFailureAccessibilityNode(
				role: .footer,
				descriptor: WidgetAccessibility.metric(label: footer, values: [])
			),
		]
	}
}

private extension View {
	func widgetAccessibility(_ descriptor: WidgetAccessibilityDescriptor) -> some View {
		accessibilityElement(children: .ignore)
			.accessibilityLabel(Text(descriptor.label))
			.accessibilityValue(Text(descriptor.value))
	}

	@ViewBuilder
	func widgetFailureGeometry(_ role: WidgetFailureAccessibilityRole?) -> some View {
		if let role {
			background {
				GeometryReader { proxy in
					Color.clear.preference(
						key: WidgetFailureGeometryPreferenceKey.self,
						value: [role: proxy.frame(in: .named("WidgetFailureFrame"))]
					)
				}
			}
		} else {
			self
		}
	}
}

struct AgentDeckWidgetView: View {
	@Environment(\.widgetFamily) private var environmentFamily
	@Environment(\.colorScheme) private var colorScheme
	@Environment(\.dynamicTypeSize) private var dynamicTypeSize
	@Environment(\.accessibilityReduceMotion) private var accessibilityReduceMotion
	let entry: AgentDeckWidgetEntry
	let familyOverride: WidgetFamily?
	let reduceMotionOverride: Bool?

	init(entry: AgentDeckWidgetEntry, familyOverride: WidgetFamily? = nil, reduceMotionOverride: Bool? = nil) {
		self.entry = entry
		self.familyOverride = familyOverride
		self.reduceMotionOverride = reduceMotionOverride
	}

	private var family: WidgetFamily {
		WidgetLayoutContract.presentationFamily(
			familyOverride ?? environmentFamily,
			dynamicTypeSize: dynamicTypeSize
		)
	}

	var body: some View {
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)
		Group {
			switch model.surface {
			case .placeholder:
				widgetContent(model).redacted(reason: .placeholder)
			case .unavailable:
				if let failure = model.loadFailure {
					TypedUnavailableWidget(entry: entry, family: family, failure: failure)
				} else {
					widgetContent(model)
				}
			case .data:
				widgetContent(model)
			}
		}
		.containerBackground(colorScheme == .dark ? WidgetPalette.surfaceDark : Color.white, for: .widget)
		.accessibilityElement(children: .contain)
		.transaction { transaction in
			if reduceMotionOverride ?? accessibilityReduceMotion {
				transaction.animation = nil
			}
		}
	}

	@ViewBuilder private func widgetContent(_ model: WidgetSurfaceModel) -> some View {
		WidgetFrame(
			entry: entry, qualifiers: model.qualifiers(family: family), family: family,
			quotaObservedAt: entry.kind == .quota && model.surface == .data
				? { model.quotaFooterObservedAt(family: family, shown: $0) } : nil,
			fixedFooterText: entry.kind == .quota ? model.quotaFooterStatus(family: family).map {
				WidgetCopy.text($0.detailKey ?? $0.titleKey)
			} : nil
		) {
			if model.surface == .unavailable {
				let missingClient = entry.kind != .quota && entry.client != .all && model.scope == nil
				UnavailableWidget(kind: entry.kind, missingClient: missingClient)
			} else {
				switch entry.kind {
				case .magnitude: MagnitudeWidgetView(model: model, family: family)
				case .composition: CompositionWidgetView(model: model, family: family)
				case .trust: TrustWidgetView(model: model, family: family)
				case .rhythm: RhythmWidgetView(model: model, family: family)
				case .quota: QuotaWidgetView(model: model, family: family)
				}
			}
		}
	}
}

private struct WidgetFrame<Content: View>: View {
	let entry: AgentDeckWidgetEntry
	let qualifiers: [WidgetQualifier]
	let family: WidgetFamily
	/// The footer time for the windows the content drew.
	let quotaObservedAt: (([String: [String]]) -> String?)?
	let fixedFooterText: String?
	let failureSemantics: WidgetFailureSurfaceSemantics?
	let content: Content

	init(
		entry: AgentDeckWidgetEntry,
		qualifiers: [WidgetQualifier],
		family: WidgetFamily,
		quotaObservedAt: (([String: [String]]) -> String?)? = nil,
		fixedFooterText: String? = nil,
		failureSemantics: WidgetFailureSurfaceSemantics? = nil,
		@ViewBuilder content: () -> Content
	) {
		self.entry = entry
		self.qualifiers = qualifiers
		self.family = family
		self.quotaObservedAt = quotaObservedAt
		self.fixedFooterText = fixedFooterText
		self.failureSemantics = failureSemantics
		self.content = content()
	}

	var body: some View {
		let header = WidgetHeaderPresentation(entry: entry, family: family)
		VStack(alignment: .leading, spacing: 0) {
			WidgetHeader(
				kind: entry.kind, presentation: header,
				failureAccessibilityNode: failureSemantics?.accessibilityNodes[0],
				failureGeometryRole: failureSemantics == nil ? nil : .header
			)
			content.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
				.widgetFailureGeometry(failureSemantics == nil ? nil : .body)
			if quotaObservedAt == nil { footer(nil, period: header.footerPeriod) } else { footer(nil).hidden() }
		}
		.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
		// Only the drawn content knows which windows fit, so the quota footer is
		// resolved from what it reports, over the line reserved above.
		.overlayPreferenceValue(QuotaShownWindowsPreferenceKey.self, alignment: .bottom) { shown in
			if let quotaObservedAt { footer(quotaObservedAt(shown)) }
		}
		.coordinateSpace(name: "WidgetFailureFrame")
	}

	private func footer(_ observedAt: String?, period: String? = nil) -> some View {
		WidgetFooter(
			entry: entry, qualifiers: qualifiers, quotaObservedAt: observedAt,
			fixedText: fixedFooterText, lineLimit: entry.kind == .quota && family == .systemSmall ? 2 : 1,
			period: period,
			failureAccessibilityNode: failureSemantics?.accessibilityNodes[2],
			failureGeometryRole: failureSemantics == nil ? nil : .footer
		)
	}
}

private struct WidgetHeader: View {
	let kind: AgentDeckWidgetKind
	let presentation: WidgetHeaderPresentation
	var failureAccessibilityNode: WidgetFailureAccessibilityNode? = nil
	var failureGeometryRole: WidgetFailureAccessibilityRole? = nil

	var body: some View {
		HStack(spacing: 5) {
			Image(systemName: icon)
				.font(.system(size: 11, weight: .semibold))
				.foregroundStyle(WidgetPalette.accent)
				.accessibilityHidden(true)
			Text(presentation.title)
				.font(.system(size: kind == .quota ? 10.5 : 11, weight: .semibold))
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.layoutPriority(kind == .quota ? 0 : 1)
			Spacer(minLength: 4)
			Text(presentation.scope)
				.font(.system(size: kind == .quota ? 9 : 11))
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.minimumScaleFactor(kind == .quota ? 0.82 : 1)
		}
		.padding(.bottom, kind == .quota ? 6 : 3)
		.widgetAccessibility(failureAccessibilityNode?.descriptor ?? presentation.accessibility)
		.preference(
			key: WidgetFailureAccessibilityPreferenceKey.self,
			value: failureAccessibilityNode.map { [$0] } ?? []
		)
		.widgetFailureGeometry(failureGeometryRole)
	}

	private var icon: String {
		switch kind {
		case .magnitude: "chart.bar.fill"
		case .composition: "chart.pie.fill"
		case .trust: "checkmark.shield.fill"
		case .rhythm: "clock.arrow.circlepath"
		case .quota: "gauge.with.dots.needle.67percent"
		}
	}
}

/// ux/widget-quota.md's countdown, in the vendor's own compact units (never
/// translated — the widget's row has no room for a full "resets in" clause,
/// only the bare span between the window label and its percentage). Returns
/// nil for an unparseable timestamp or one already in the past, matching the
/// design's "no negative countdown" expectation.
/// Codex PR #5 ninth review, P2: a structured Claude observation can carry a
/// fractional usedPercent, and a flat "%.0f%%" rounds a value like 89.6 up
/// to the displayed "90%" even though the tint below and the CLI's own
/// threshold both still correctly treat it as below 90 -- the displayed
/// figure must not claim a boundary the value has not actually crossed.
/// Mirrors WidgetFormat.share's own near-integer rule.
func quotaPercentText(_ value: Double?) -> String {
	guard let value else { return "—" }
	if abs(value.rounded() - value) < 0.05 { return String(format: "%.0f%%", value) }
	return String(format: "%.1f%%", value)
}

func quotaResetETA(_ resetsAt: String, now: Date) -> String? {
	guard let target = WidgetTimelinePolicy.date(resetsAt) else { return nil }
	let interval = target.timeIntervalSince(now)
	// Codex PR #5 eighth review, P2: checked on the raw interval, before
	// truncating to minutes -- Int(Double) truncates toward zero, so a
	// reset up to 59 seconds in the past rounded to 0 and slipped past a
	// `minutes >= 0` guard, and a reset under 60 seconds away rounded down
	// to "0m" instead of this function's own documented "<1m".
	guard interval >= 0 else { return nil }
	if interval < 60 { return "<1m" }
	let minutes = Int(interval / 60)
	if minutes < 60 { return "\(minutes)m" }
	let hours = minutes / 60
	if hours < 24 { return "\(hours)h" }
	let days = hours / 24
	let remainingHours = hours % 24
	return remainingHours == 0 ? "\(days)d" : "\(days)d\(remainingHours)h"
}

private struct QuotaWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	let model: WidgetSurfaceModel
	let family: WidgetFamily

	var body: some View {
		let slots = model.presentedQuotaClients(family: family)
		GeometryReader { area in
			if family == .systemSmall, let slot = slots.first {
				ViewThatFits(in: .vertical) {
					smallBlock(slot, headline: 24)
						.fixedSize(horizontal: false, vertical: true)
					smallBlock(slot, headline: 18)
				}
				.background(quotaGeometry("content.\(slot.id)"))
				.frame(width: area.size.width, height: area.size.height,
					alignment: slot.windows.isEmpty ? .topLeading : .center)
				.background(quotaGeometry("slot.\(slot.id)"))
			} else {
				let contents = slots.map { content($0, singleBlock: slots.count == 1) }
				let plan = QuotaWidgetFit.plan(contents, size: area.size, family: family)
				VStack(alignment: .leading, spacing: QuotaWidgetFit.blockSpacing) {
					ForEach(Array(slots.enumerated()), id: \.element.id) { index, slot in
						Group {
							if family == .systemLarge {
								tinted(slot, plan.blocks[index], width: area.size.width, height: slots.count > 1 ? plan.slots[index] : nil)
							} else {
								block(slot, plan.blocks[index], width: area.size.width)
							}
						}
						.frame(width: area.size.width, height: plan.slots[index], alignment: .center)
						.background(quotaGeometry("slot.\(slot.id)"))
						.accessibilitySortPriority(Double(slots.count - index))
					}
				}
				.accessibilityElement(children: .contain)
			}
		}
		.coordinateSpace(name: "quota-large-body")
	}

	private func content(_ slot: PresentedQuotaClient, singleBlock: Bool) -> QuotaBlockContent {
		let windows = slot.windows
		let headline = windows.count == 1 && singleBlock
		return QuotaBlockContent(
			names: windows.map { quotaWindowName($0, among: windows) },
			resets: windows.map { headline ? quotaResetSentence($0, now: model.now) : quotaResetLabel($0, now: model.now) },
			percents: windows.map { quotaPercentText($0.usedPercent) },
			title: family == .systemLarge,
			reason: windows.isEmpty,
			detail: family == .systemLarge && slot.status?.detailKey != nil,
			notice: family != .systemLarge && model.quotaNeedsAttribution(slot),
			login: model.quotaLogin(slot, family: family) != nil,
			headline: headline
		)
	}

	private func tinted(_ slot: PresentedQuotaClient, _ metrics: QuotaBlockMetrics, width: CGFloat, height: CGFloat?) -> some View {
		let tone = switch slot.client {
		case .codex: WidgetPalette.accent
		case .claude: WidgetPalette.model(1)
		case .antigravity: WidgetPalette.model(2)
		default: Color.secondary
		}
		return block(slot, metrics, width: QuotaWidgetFit.contentWidth(width, family: family))
			.padding(.leading, QuotaWidgetFit.ruleWidth + QuotaWidgetFit.blockInsets.leading)
			.padding(.trailing, QuotaWidgetFit.blockInsets.trailing)
			.padding(.vertical, height == nil ? metrics.padding : 0)
			.frame(height: height, alignment: .center)
			.background {
				HStack(spacing: 0) {
					tone.frame(width: QuotaWidgetFit.ruleWidth)
					tone.opacity(0.08)
				}
				.clipShape(RoundedRectangle(cornerRadius: 6))
			}
			.background(quotaGeometry("block.\(slot.id)"))
	}

	private func block(_ slot: PresentedQuotaClient, _ metrics: QuotaBlockMetrics, width: CGFloat) -> some View {
		let windows = slot.windows
		let shown = QuotaWidgetFit.visible(windows, client: slot.id, rows: metrics.rows)
		let omitted = family == .systemLarge ? windows.count - shown.count : 0
		let plan = model.quotaPlan(slot, family: family)?.name
		let login = model.quotaLogin(slot, family: family)
		return VStack(alignment: .leading, spacing: metrics.gap) {
			if family == .systemLarge {
				HStack(alignment: .firstTextBaseline, spacing: QuotaBlockMetrics.columnSpacing) {
					Text(WidgetCopy.quotaClient(slot.client)).font(.system(size: metrics.titleFont, weight: .semibold))
						.lineLimit(1).fixedSize()
					if let plan {
						Text(verbatim: plan).font(.system(size: metrics.noteFont)).foregroundStyle(.secondary)
							.lineLimit(1).truncationMode(.tail).layoutPriority(-1)
							.background(quotaGeometry("plan.\(slot.id)"))
					}
					Spacer(minLength: 0)
					if model.quotaNeedsAttribution(slot) {
						quotaAttribution(slot, font: metrics.noteFont).fixedSize()
					}
					if omitted > 0 {
						Text("+\(omitted)").font(.system(size: metrics.noteFont, weight: .medium))
							.foregroundStyle(.secondary).fixedSize()
							.background(quotaGeometry("omitted.\(slot.id)"))
					}
				}
				.frame(height: metrics.titleHeight)
				.background(quotaGeometry("title.\(slot.id)"))
			}
			if let status = slot.status {
				VStack(alignment: .leading, spacing: 0) {
					Text(WidgetCopy.text(status.titleKey)).fontWeight(.medium)
					if family == .systemLarge, let detail = status.detailKey {
						Text(WidgetCopy.text(detail))
					}
				}
				.font(.system(size: metrics.noteFont)).foregroundStyle(.secondary)
				.lineLimit(1).minimumScaleFactor(0.82)
				.frame(height: metrics.noteHeight * (family == .systemLarge && status.detailKey != nil ? 2 : 1))
				.background(quotaGeometry("status.\(slot.id)"))
			}
			ForEach(shown, id: \.key) { window in
				row(slot, window, metrics)
					.frame(height: metrics.rowHeight)
					.background(quotaGeometry("row.\(slot.id).\(window.key)"))
			}
			if family != .systemLarge, model.quotaNeedsAttribution(slot) {
				quotaAttribution(slot, font: metrics.noteFont).frame(height: metrics.noteHeight)
			}
			if let login {
				VStack(alignment: .leading, spacing: 0) {
					Divider().frame(height: QuotaBlockMetrics.loginRule, alignment: .top)
					HStack(spacing: 3) {
						Text(WidgetCopy.format("Signed in %@", value: login.email)).truncationMode(.middle)
						if login.associationUnconfirmed {
							Text(verbatim: "· " + WidgetCopy.text("quota unconfirmed")).fixedSize(horizontal: true, vertical: false)
						}
					}
					.font(.system(size: metrics.noteFont)).foregroundStyle(.secondary).lineLimit(1)
					.frame(height: metrics.noteHeight)
					.background(quotaGeometry("login.\(slot.id)"))
				}
				.background(quotaGeometry("loginGroup.\(slot.id)"))
			}
		}
		.frame(width: width, alignment: .leading)
		.background(quotaGeometry("content.\(slot.id)"))
		.quotaBlockAccessibility(accessibility(slot, shown: shown, omitted: omitted, plan: plan, login: login), id: slot.id)
		.preference(key: QuotaShownWindowsPreferenceKey.self, value: [slot.id: shown.map(\.key)])
	}

	private func accessibility(
		_ slot: PresentedQuotaClient, shown: [AppGroupQuotaWindow], omitted: Int = 0,
		plan: String? = nil, login: WidgetSurfaceModel.Login? = nil
	) -> WidgetAccessibilityDescriptor {
		let rows: [String?] = shown.map {
			let name = quotaWindowName($0, among: slot.windows)
			let percent = $0.usedPercent.map(quotaPercentText) ?? WidgetCopy.text("Usage percentage unavailable")
			return "\(name), \(percent), \(quotaResetSentence($0, now: model.now))"
		}
		return WidgetAccessibility.metric(label: WidgetCopy.quotaClient(slot.client), values: rows + [
			slot.status.map { WidgetCopy.text($0.titleKey) },
			slot.status?.detailKey.map { WidgetCopy.text($0) },
			omitted > 0 ? WidgetCopy.moreQuotaWindows(omitted) : nil,
			model.quotaNeedsAttribution(slot) ? WidgetCopy.quotaAttribution(slot.client) : nil,
			plan,
			login.map { WidgetCopy.spokenLogin($0) },
		])
	}

	@ViewBuilder
	private func row(_ slot: PresentedQuotaClient, _ window: AppGroupQuotaWindow, _ metrics: QuotaBlockMetrics) -> some View {
		let id = "\(slot.id).\(window.key)"
		let label = quotaWindowName(window, among: slot.windows)
		let name = Text(verbatim: label).truncationMode(.tail).foregroundStyle(Color.primary.opacity(0.72))
			.quotaRowName(label, id: id).background(quotaGeometry("name.\(id)"))
		let sentence = metrics.headline == nil ? quotaResetLabel(window, now: model.now) : quotaResetSentence(window, now: model.now)
		let tone = QuotaTone(usedPercent: window.usedPercent)
		let reset = Text(sentence).font(.system(size: metrics.resetFont)).foregroundStyle(.secondary)
			.monospacedDigit().fixedSize(horizontal: true, vertical: false).background(quotaGeometry("reset.\(id)"))
		let percent = Text(quotaPercentText(window.usedPercent)).font(.system(size: metrics.percentFont, weight: .semibold)).monospacedDigit()
			.foregroundStyle(WidgetPalette.quotaDigits(tone, colorScheme))
			.fixedSize(horizontal: true, vertical: false).background(quotaGeometry("percent.\(id)"))
		let bar = QuotaBar(usedPercent: window.usedPercent, height: metrics.bar).background(quotaGeometry("bar.\(id)"))
		Group {
			if let headline = metrics.headline {
				VStack(alignment: .leading, spacing: metrics.inner) {
					HStack(alignment: .lastTextBaseline, spacing: QuotaBlockMetrics.headlineSplit) {
						VStack(alignment: .leading, spacing: 0) {
							name.frame(height: QuotaBlockMetrics.line(metrics.font))
							reset.frame(height: QuotaBlockMetrics.line(metrics.resetFont))
						}
						Spacer(minLength: 0)
						percent.tracking(-0.02 * headline)
					}
					.frame(height: metrics.rowHeight - metrics.inner - metrics.bar, alignment: .bottom)
					bar
				}
			} else if metrics.singleLine {
				HStack(spacing: QuotaBlockMetrics.columnSpacing) {
					name.frame(width: metrics.nameWidth, alignment: .leading)
					reset.frame(width: metrics.resetWidth, alignment: .leading)
					bar
					percent.frame(width: metrics.percentWidth, alignment: .trailing)
				}
			} else {
				VStack(alignment: .leading, spacing: metrics.inner) {
					HStack(alignment: .firstTextBaseline, spacing: QuotaBlockMetrics.columnSpacing) {
						name
						Spacer(minLength: 0)
						reset
						percent.frame(width: metrics.percentWidth, alignment: .trailing)
					}
					.frame(height: metrics.textLine)
					bar
				}
			}
		}
		.font(.system(size: metrics.font)).lineLimit(1)
	}

	private func quotaGeometry(_ id: String) -> some View {
		GeometryReader { proxy in
			Color.clear.preference(
				key: QuotaWidgetGeometryPreferenceKey.self,
				value: [
					id: proxy.frame(in: .named("quota-large-body")),
					"\(id).absolute": proxy.frame(in: .global),
				]
			)
		}
	}

	private func smallBlock(_ slot: PresentedQuotaClient, headline: CGFloat) -> some View {
		let selected = model.quotaWindows(for: slot, family: family)
		return VStack(alignment: .leading, spacing: 3) {
			if let status = slot.status {
				Text(WidgetCopy.text(status.titleKey)).font(.caption).foregroundStyle(.secondary)
					.lineLimit(2).background(quotaGeometry("status.\(slot.id)"))
			} else if let window = selected.first {
				let id = "\(slot.id).\(window.key)"
				let label = quotaWindowName(window, among: slot.windows)
				Text(verbatim: label).font(.system(size: 9.5)).lineLimit(1)
					.quotaRowName(label, id: id)
				Text(quotaPercentText(window.usedPercent)).font(.system(size: headline, weight: .semibold)).monospacedDigit()
					.foregroundStyle(WidgetPalette.quotaDigits(QuotaTone(usedPercent: window.usedPercent), colorScheme))
					.background(quotaGeometry("percent.\(id)"))
				QuotaBar(usedPercent: window.usedPercent, height: 4).background(quotaGeometry("bar.\(id)"))
				Text(quotaResetSentence(window, now: model.now)).font(.system(size: 9.5))
					.foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.82)
					.background(quotaGeometry("reset.\(id)"))
			}
			if model.quotaNeedsAttribution(slot) { quotaAttribution(slot) }
		}
		.frame(maxWidth: .infinity, alignment: .leading)
		.quotaBlockAccessibility(accessibility(slot, shown: selected), id: slot.id)
		.preference(key: QuotaShownWindowsPreferenceKey.self, value: [slot.id: selected.map(\.key)])
	}

	private func quotaAttribution(_ slot: PresentedQuotaClient, font: CGFloat = 8.5) -> some View {
		Text(WidgetCopy.quotaAttribution(slot.client))
			.font(.system(size: font)).foregroundStyle(.secondary)
			.lineLimit(family == .systemSmall ? 2 : 1)
			.background(quotaGeometry("attribution.\(slot.id)"))
	}

}

/// A quota bar of any thickness; it speaks like a ProgressView.
private struct QuotaBar: View {
	let usedPercent: Double?
	let height: CGFloat

	var body: some View {
		GeometryReader { track in
			ZStack(alignment: .leading) {
				WidgetPalette.track
				// Clipped by the track, so a thick bar never overstates a small share.
				if let usedPercent {
					Capsule().fill(WidgetPalette.quota(QuotaTone(usedPercent: usedPercent))).frame(width: track.size.width * usedPercent / 100)
				}
			}
		}
		.frame(height: height)
		.clipShape(Capsule())
		.accessibilityRepresentation {
			if let usedPercent { ProgressView(value: usedPercent, total: 100) }
			else { Text("—") }
		}
	}
}

// A Codex limit's primary and secondary windows share the same vendor label:
// the span is always appended, never replaced by the label, or a limit's two
// rows would render identically named. Top-level (not a QuotaWidgetView
// method) so AgentDeckWidgetTests can assert its composition directly,
// matching quotaResetETA's pattern above.
// Codex PR #5 eleventh review, P2: a window with no resets_at used to render
// nothing here, unlike every other absent field on this row.
func quotaResetLabel(_ window: AppGroupQuotaWindow, now: Date, bundle: Bundle? = nil) -> String {
	quotaResetText(window, now: now, compact: true, bundle: bundle)
}

func quotaResetSentence(_ window: AppGroupQuotaWindow, now: Date, bundle: Bundle? = nil) -> String {
	quotaResetText(window, now: now, compact: false, bundle: bundle)
}

private func quotaResetText(_ window: AppGroupQuotaWindow, now: Date, compact: Bool, bundle: Bundle?) -> String {
	guard let resetsAt = window.resetsAt, let reset = WidgetTimelinePolicy.date(resetsAt) else {
		return compact ? "—" : WidgetCopy.text("Reset not reported", bundle: bundle)
	}
	if reset <= now { return WidgetCopy.text("resetting now", bundle: bundle) }
	guard let eta = quotaResetETA(resetsAt, now: now) else { return "—" }
	return compact ? eta : WidgetCopy.format("resets in %@", value: eta, bundle: bundle)
}

/// The menu-bar card's name for this window, told apart from the client's
/// other windows in the same order the card lists them.
func quotaWindowName(_ window: AppGroupQuotaWindow, among windows: [AppGroupQuotaWindow], bundle: Bundle? = nil) -> String {
	func span(_ window: AppGroupQuotaWindow) -> String {
		guard let span = QuotaWindowSpan(minutes: window.windowMinutes) else { return WidgetCopy.text("Quota window", bundle: bundle) }
		return String(format: WidgetCopy.text(span.key, bundle: bundle), span.count)
	}
	guard let index = windows.firstIndex(where: { $0.key == window.key }) else {
		return QuotaWindowName.make(label: window.label, span: span(window), translate: { WidgetCopy.text($0, bundle: bundle) })
	}
	return QuotaWindowName.distinct(windows, at: index, label: \.label, span: span, translate: { WidgetCopy.text($0, bundle: bundle) })
}

/// The windows each client's block drew, by key.
struct QuotaShownWindowsPreferenceKey: PreferenceKey {
	static let defaultValue = [String: [String]]()
	static func reduce(value: inout [String: [String]], nextValue: () -> [String: [String]]) {
		value.merge(nextValue(), uniquingKeysWith: { _, new in new })
	}
}

/// The spoken name of each drawn row, whole even when the text is truncated.
struct QuotaRowNamePreferenceKey: PreferenceKey {
	static let defaultValue = [String: String]()
	static func reduce(value: inout [String: String], nextValue: () -> [String: String]) {
		value.merge(nextValue(), uniquingKeysWith: { _, new in new })
	}
}

struct QuotaBlockAccessibilityNode: Equatable {
	let id: String
	let descriptor: WidgetAccessibilityDescriptor
}

struct QuotaBlockAccessibilityPreferenceKey: PreferenceKey {
	static let defaultValue = [QuotaBlockAccessibilityNode]()
	static func reduce(value: inout [QuotaBlockAccessibilityNode], nextValue: () -> [QuotaBlockAccessibilityNode]) {
		value.append(contentsOf: nextValue())
	}
}

private extension View {
	func quotaBlockAccessibility(_ descriptor: WidgetAccessibilityDescriptor, id: String) -> some View {
		widgetAccessibility(descriptor)
			.preference(key: QuotaBlockAccessibilityPreferenceKey.self, value: [.init(id: id, descriptor: descriptor)])
	}

	func quotaRowName(_ name: String, id: String) -> some View {
		accessibilityLabel(Text(verbatim: name)).preference(key: QuotaRowNamePreferenceKey.self, value: [id: name])
	}
}

struct QuotaWidgetGeometryPreferenceKey: PreferenceKey {
	static let defaultValue = [String: CGRect]()
	static func reduce(value: inout [String: CGRect], nextValue: () -> [String: CGRect]) {
		value.merge(nextValue(), uniquingKeysWith: { _, new in new })
	}
}

private struct WidgetFooter: View {
	@Environment(\.colorScheme) private var colorScheme
	let entry: AgentDeckWidgetEntry
	let qualifiers: [WidgetQualifier]
	let quotaObservedAt: String?
	var fixedText: String? = nil
	var lineLimit = 1
	var period: String? = nil
	var failureAccessibilityNode: WidgetFailureAccessibilityNode? = nil
	var failureGeometryRole: WidgetFailureAccessibilityRole? = nil

	var body: some View {
		let presentation = WidgetFooterPresentation(
			qualifiers: qualifiers, relativeTime: relativeTime(),
			unavailableText: fixedText ?? (entry.kind == .quota && quotaObservedAt == nil ? WidgetCopy.text("Unavailable") : nil)
		)
		Group {
			if entry.kind == .quota {
				footerLine(presentation, updateText: presentation.updateText)
					.font(.system(size: 9))
					.lineLimit(lineLimit)
					.minimumScaleFactor(0.75)
			} else {
				let compact = WidgetFooterPresentation(
					qualifiers: qualifiers, relativeTime: relativeTime(style: .abbreviated), unavailableText: fixedText
				)
				let fullText = withPeriod(presentation.updateText)
				let compactText = withPeriod(compact.updateText)
				ViewThatFits(in: .horizontal) {
					footerLine(presentation, updateText: fullText).lineLimit(1)
					footerLine(compact, updateText: compactText).lineLimit(1)
					VStack(alignment: .leading, spacing: 1) {
						Text(compactText).foregroundStyle(updateColor(compact))
						if !compact.qualifierText.isEmpty {
							Text(compact.qualifierText).foregroundStyle(.secondary)
						}
					}
					.fixedSize(horizontal: false, vertical: true)
				}
				.font(.system(size: 11))
				.frame(maxWidth: .infinity, alignment: .leading)
			}
		}
		.padding(.top, entry.kind == .quota ? 6 : 3)
		.background {
			if entry.kind == .quota {
				GeometryReader { proxy in
					Color.clear.preference(key: QuotaWidgetGeometryPreferenceKey.self, value: ["footer": proxy.frame(in: .global)])
				}
			}
		}
		.widgetAccessibility(
			failureAccessibilityNode?.descriptor ?? WidgetAccessibility.metric(
				label: presentation.updateText,
				values: [presentation.qualifierText.isEmpty ? nil : presentation.qualifierText]
			)
		)
		.preference(
			key: WidgetFailureAccessibilityPreferenceKey.self,
			value: failureAccessibilityNode.map { [$0] } ?? []
		)
		.widgetFailureGeometry(failureGeometryRole)
	}

	private func footerLine(_ presentation: WidgetFooterPresentation, updateText: String) -> some View {
		HStack(spacing: 5) {
			Text(updateText)
				.foregroundStyle(updateColor(presentation))
				.background {
					if entry.kind == .quota, fixedText != nil {
						GeometryReader { proxy in
							Color.clear.preference(key: QuotaWidgetGeometryPreferenceKey.self,
								value: ["contextFooter": proxy.frame(in: .global)])
						}
					}
				}
			Spacer(minLength: 3)
			if !presentation.qualifierText.isEmpty {
				Text(presentation.qualifierText).foregroundStyle(.secondary)
			}
		}
	}

	private func withPeriod(_ text: String) -> String {
		period.map { "\($0) · \(text)" } ?? text
	}

	private func updateColor(_ presentation: WidgetFooterPresentation) -> Color {
		guard presentation.isOld else { return .secondary }
		return entry.kind == .quota ? WidgetPalette.warn : WidgetPalette.usageWarning(colorScheme)
	}

	private func relativeTime(style: RelativeDateTimeFormatter.UnitsStyle = .full) -> String? {
		let source = entry.kind == .quota ? quotaObservedAt : entry.snapshot?.generatedAt
		guard let generatedAt = source,
			let generated = WidgetTimelinePolicy.date(generatedAt),
			entry.date.timeIntervalSince(generated) >= 60
		else {
			return nil
		}
		let formatter = RelativeDateTimeFormatter()
		formatter.unitsStyle = style
		return formatter.localizedString(for: generated, relativeTo: entry.date)
	}
}

private struct TypedUnavailableWidget: View {
	let entry: AgentDeckWidgetEntry
	let family: WidgetFamily
	let failure: WidgetLoadFailure

	var body: some View {
		let semantics = WidgetFailureSurfaceSemantics(entry: entry, family: family, failure: failure)
		WidgetFrame(
			entry: entry,
			qualifiers: [],
			family: family,
			fixedFooterText: semantics.footer,
			failureSemantics: semantics
		) {
			VStack(spacing: 8) {
				Image(systemName: "exclamationmark.triangle")
					.font(.system(size: 18, weight: .semibold))
					.foregroundStyle(WidgetPalette.warn)
					.accessibilityHidden(true)
				Text(semantics.title)
					.font(.system(size: 12, weight: .semibold))
					.multilineTextAlignment(.center)
					.lineLimit(2)
			}
			.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .center)
			.widgetAccessibility(semantics.accessibilityNodes[1].descriptor)
			.preference(
				key: WidgetFailureAccessibilityPreferenceKey.self,
				value: [semantics.accessibilityNodes[1]]
			)
		}
	}
}

/// The scoped session count line: scope, count and unknown are one unit and
/// never shown apart. Unavailable is text, not a zero.
enum WidgetSessionScopeText {
	static func scopeShort(_ scope: DesktopSessionScopeV1, bundle: Bundle? = nil) -> String {
		switch scope {
		case .work: WidgetCopy.text("Work", bundle: bundle)
		case .auxiliary: WidgetCopy.text("Aux", bundle: bundle)
		case .all: WidgetCopy.text("All", bundle: bundle)
		}
	}

	static func scopeFull(_ scope: DesktopSessionScopeV1, bundle: Bundle? = nil) -> String {
		scope == .auxiliary ? WidgetCopy.text("Auxiliary", bundle: bundle) : scopeShort(scope, bundle: bundle)
	}

	/// `now` is the entry date the footer's age is measured from; a retained
	/// summary's age is measured from the same instant.
	static func visible(
		_ row: WidgetSessionScopeRow, now: Date = Date(), locale: Locale = .current, bundle: Bundle? = nil
	) -> String {
		guard case let .value(scope, count, unknownCount, retainedAt) = row else {
			return WidgetCopy.text("Session scope unavailable", bundle: bundle)
		}
		let unknown = unknownCount.map { WidgetFormat.sessionCount($0, locale: locale) } ?? "—"
		let figures = "\(scopeShort(scope, bundle: bundle)) \(WidgetFormat.sessionCount(count, locale: locale)) \(WidgetCopy.text("sessions", bundle: bundle)) · \(WidgetCopy.text("Unknown", bundle: bundle)) \(unknown)"
		guard let age = retainedAge(retainedAt, now: now, locale: locale, bundle: bundle) else { return figures }
		return "\(figures) · \(age)"
	}

	static func accessibility(
		_ row: WidgetSessionScopeRow, period: WidgetPeriod, now: Date = Date(), locale: Locale = .current, bundle: Bundle? = nil
	) -> WidgetAccessibilityDescriptor {
		let label = WidgetCopy.text("Session scope", bundle: bundle)
		guard case let .value(scope, count, unknownCount, retainedAt) = row else {
			return WidgetAccessibility.metric(label: label, values: [WidgetCopy.text("Session scope unavailable", bundle: bundle)])
		}
		let unknown = unknownCount.map { WidgetFormat.fullCount($0, locale: locale) } ?? WidgetCopy.text("Data unavailable", bundle: bundle)
		return WidgetAccessibility.metric(label: label, values: [
			scopeFull(scope, bundle: bundle),
			"\(WidgetFormat.fullCount(count, locale: locale)) \(WidgetCopy.text("sessions", bundle: bundle))",
			"\(WidgetCopy.text("Unknown", bundle: bundle)) \(unknown)",
			WidgetCopy.period(period, bundle: bundle),
			retainedAge(retainedAt, now: now, locale: locale, bundle: bundle),
		])
	}

	/// The retained summary's own success age, with the footer's existing
	/// wording and old (> 6 h) tier; nil when the summary is current. It never
	/// reads "Updated now" for kept numbers: under a minute it is the
	/// relative time the formatter gives, still that summary's own instant.
	static func retainedAge(_ retainedAt: Date?, now: Date, locale: Locale = .current, bundle: Bundle? = nil) -> String? {
		guard let retainedAt else { return nil }
		let formatter = RelativeDateTimeFormatter()
		formatter.unitsStyle = .full
		formatter.locale = locale
		let relative = formatter.localizedString(for: min(retainedAt, now), relativeTo: now)
		let isOld = now.timeIntervalSince(retainedAt) > 6 * 60 * 60
		return WidgetCopy.format(isOld ? "Last updated %@" : "Updated %@", value: relative, bundle: bundle)
	}
}

private struct SessionScopeLine: View {
	let row: WidgetSessionScopeRow
	let period: WidgetPeriod
	let now: Date

	var body: some View {
		Text(WidgetSessionScopeText.visible(row, now: now))
			.font(.system(size: 11))
			.foregroundStyle(.secondary)
			.lineLimit(3)
			.fixedSize(horizontal: false, vertical: true)
			.frame(maxWidth: .infinity, alignment: .leading)
			.widgetAccessibility(WidgetSessionScopeText.accessibility(row, period: period, now: now))
	}
}

private struct MagnitudeWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	let model: WidgetSurfaceModel
	let family: WidgetFamily

	@ViewBuilder var body: some View {
		if let scope = model.scope, let selected = model.period {
			switch family {
			case .systemMedium:
				medium(scope: scope)
			case .systemLarge:
				large(scope: scope, selected: selected)
			default:
				small(selected: selected)
			}
		} else {
			UnavailableWidget(kind: .magnitude)
		}
	}

	private func small(selected: DesktopUsagePeriodV1) -> some View {
		let trend = model.magnitudeTrend(family: .systemSmall)
		return VStack(alignment: .leading, spacing: 0) {
			VStack(alignment: .leading, spacing: 0) {
				Text(cost(selected))
					.font(.system(size: 28, weight: .semibold, design: .rounded))
					.foregroundStyle(WidgetPalette.usageAccent(colorScheme))
					.lineLimit(1)
				Text(volume(selected))
					.font(.system(size: 11))
					.foregroundStyle(.secondary)
					.lineLimit(2)
			}
			.widgetAccessibility(WidgetAccessibility.metric(
				label: WidgetCopy.period(WidgetPeriod(rawValue: selected.period) ?? .today),
				values: [cost(selected), volume(selected)]
			))
			SessionScopeLine(row: model.sessionScopeRow, period: model.entry.period, now: model.entry.date)
				.padding(.top, 2)
			HStack(alignment: .bottom, spacing: 5) {
				Text(trend.items.isEmpty ? "—" : WidgetCopy.text(trend.unitKey))
					.font(.system(size: 11))
					.foregroundStyle(.secondary)
				MiniBarChart(trend: trend)
			}
			.frame(minHeight: 14)
			.padding(.top, 4)
			.widgetAccessibility(WidgetAccessibility.trend(trend))
		}
	}

	private func medium(scope: DesktopUsageScopeV1) -> some View {
		let trend = model.magnitudeTrend(family: .systemMedium)
		return VStack(alignment: .leading, spacing: 0) {
			PeriodColumns(items: Array(scope.periods.items.prefix(3)), showsTokens: true)
			MiniBarChart(trend: trend)
				.padding(.top, 5)
				.widgetAccessibility(WidgetAccessibility.trend(trend))
			DateAxis(trend: trend)
				.accessibilityHidden(true)
		}
	}

	private func large(scope: DesktopUsageScopeV1, selected: DesktopUsagePeriodV1) -> some View {
		let trend = model.magnitudeTrend(family: .systemLarge)
		let referencePeriods = scope.periods.items.filter {
			$0.period == WidgetPeriod.today.rawValue || $0.period == WidgetPeriod.sevenDays.rawValue
		}
		return VStack(alignment: .leading, spacing: 0) {
			WidgetMagnitudeLargeHeadline(
				price: WidgetMagnitudePrice(selected.totals),
				period: WidgetPeriod(rawValue: selected.period) ?? .thirtyDays,
				volume: volume(selected)
			)
			SessionScopeLine(row: model.sessionScopeRow, period: model.entry.period, now: model.entry.date)
				.padding(.top, 2)
			PeriodColumns(items: referencePeriods, showsTokens: false)
				.frame(maxWidth: 168, alignment: .leading)
				.padding(.top, 7)
			AreaSeriesChart(trend: trend)
				.frame(height: 96)
				.padding(.top, 8)
				.widgetAccessibility(WidgetAccessibility.trend(trend))
			DateAxis(trend: trend)
				.accessibilityHidden(true)
			Spacer(minLength: 5)
			StatChipRow(items: [
				StatItem(label: WidgetCopy.text("Average per day"), value: averageCost(selected)),
				StatItem(
					label: "\(WidgetCopy.text("Peak")) · \(WidgetFormat.date(selected.peak.date))",
					value: cost(selected.peak.totals)
				),
				StatItem(label: WidgetCopy.text("Cache hit"), value: WidgetFormat.share(selected.cacheHitShare)),
			])
		}
	}

	/// Tokens are total usage: the session scope never filters them. The
	/// legacy all-session total is no longer shown here — the session row is.
	private func volume(_ item: DesktopUsagePeriodV1) -> String {
		"\(WidgetFormat.tokens(item.totals.tokens)) \(WidgetCopy.text("Tokens")) · \(WidgetCopy.text("All usage"))"
	}

	private func averageCost(_ item: DesktopUsagePeriodV1) -> String {
		WidgetFormat.cost(
			item.averagePerDay.providerCost,
			known: item.averagePerDay.knownProviderCost,
			incomplete: item.averagePerDay.providerCost == nil
		)
	}

	private func cost(_ item: DesktopUsagePeriodV1) -> String {
		cost(item.totals)
	}

	private func cost(_ totals: DesktopPresentationTotalsV1) -> String {
		WidgetFormat.cost(totals.providerCost, known: totals.knownProviderCost, incomplete: !totals.pricingComplete)
	}
}

struct WidgetMagnitudeLargeHeadline: View {
	@Environment(\.colorScheme) private var colorScheme
	let price: WidgetMagnitudePrice
	let period: WidgetPeriod
	let volume: String
	var bundle: Bundle? = nil

	private var statusText: String? {
		price.qualifier.map { WidgetCopy.text($0.titleKey, bundle: bundle) }
	}

	var badgeText: String? {
		guard let statusText else { return nil }
		guard price.unpricedComponents > 0 else { return statusText }
		return "\(statusText) · \(price.unpricedComponents) \(WidgetCopy.text("unpriced", bundle: bundle))"
	}

	var accessibility: WidgetAccessibilityDescriptor {
		WidgetAccessibility.metric(
			label: WidgetCopy.period(period, bundle: bundle), values: [price.amount, volume, statusText]
		)
	}

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			amountWithBadge
			Text(volume)
				.font(.system(size: 11))
				.foregroundStyle(.secondary)
				.padding(.top, 3)
		}
		.widgetAccessibility(accessibility)
	}

	@ViewBuilder private var amountWithBadge: some View {
		let amount = Text(price.amount)
			.font(.system(size: 26, weight: .semibold, design: .rounded))
			.foregroundStyle(WidgetPalette.usageAccent(colorScheme))
			.lineLimit(1)
		if let badgeText {
			ViewThatFits(in: .horizontal) {
				HStack(alignment: .firstTextBaseline, spacing: 8) {
					amount
					Spacer(minLength: 4)
					PricingFlag(text: badgeText)
				}
				VStack(alignment: .leading, spacing: 2) {
					amount
					PricingFlag(text: badgeText)
				}
			}
		} else {
			amount
		}
	}
}

private struct CompositionWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	let model: WidgetSurfaceModel
	let family: WidgetFamily

	@ViewBuilder var body: some View {
		if let period = model.period, !model.isEmpty(family: family), let top = period.models.first {
			switch family {
			case .systemMedium:
				modelList(period)
			case .systemLarge:
				large(period)
			default:
				small(period: period, top: top)
			}
		} else {
			UnavailableWidget(kind: .composition, availableEmpty: model.isEmpty(family: family))
		}
	}

	private func small(period: DesktopUsagePeriodV1, top: DesktopPresentationModelV1) -> some View {
		let topDisplay = model.modelDisplay(top)
		let share = model.modelShare(top, period: period)
		let modelLabel = [WidgetCopy.text("Top model"), topDisplay.clientLabel].compactMap { $0 }.joined(separator: " · ")
		let tone = WidgetPalette.usageModel(1, colorScheme)
		return VStack(alignment: .leading, spacing: 0) {
			Eyebrow(modelLabel)
			Text(topDisplay.model)
				.font(.system(size: 13, weight: .semibold))
				.lineLimit(1)
				.truncationMode(.middle)
				.padding(.top, 2)
			ShareReadout(share: share)
				.font(.system(size: 28, weight: .semibold, design: .rounded))
				.foregroundStyle(tone)
			ShareTrack(share: share, tone: tone)
				.frame(height: 6)
				.padding(.top, 2)
			Text("\(WidgetFormat.tokens(top.value.tokens)) \(WidgetCopy.text("of")) \(WidgetFormat.tokens(period.totals.tokens))")
				.font(.system(size: 11))
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.padding(.top, 3)
		}
		.widgetAccessibility(WidgetAccessibility.topModel(period: period, top: top, display: topDisplay, share: share))
	}

	private func modelList(_ period: DesktopUsagePeriodV1) -> some View {
		VStack(alignment: .leading, spacing: 3) {
			ForEach(Array(period.models.prefix(4).enumerated()), id: \.element.id) { index, item in
				ShareMetricRow(
					model: item, display: model.modelDisplay(item), share: model.modelShare(item, period: period),
					tone: WidgetPalette.usageModel(index, colorScheme), trackHeight: family == .systemLarge ? 5 : 4
				)
			}
		}
	}

	private func large(_ period: DesktopUsagePeriodV1) -> some View {
		let components = TokenComponent.items(for: model) ?? []
		return VStack(alignment: .leading, spacing: 0) {
			Eyebrow(WidgetCopy.text("Models"))
			modelList(period).padding(.top, 2)
			SectionDivider(
				title: WidgetCopy.text("Token mix"),
				trailing: components.contains { $0.id == "cache-write" && $0.value > 0 } ? WidgetCopy.text("Cache write is billed") : nil,
				trailingColor: WidgetPalette.usageWarning(colorScheme)
			)
			TokenMix(items: components).padding(.top, 4)
			// The summary is the large surface's bottom anchor. Flexible space
			// belongs above it and collapses before any content is compressed.
			Spacer(minLength: 0)
			if model.entry.client == .all {
				ClientSubtotals(period: period.period, model: model).padding(.top, 5)
			}
		}
	}
}

private struct TrustWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	let model: WidgetSurfaceModel
	let family: WidgetFamily

	@ViewBuilder var body: some View {
		if let coverage = model.trustCoverage(family: family) {
			if family == .systemMedium {
				medium(coverage)
			} else {
				large(coverage)
			}
		} else if let headline = model.trustHeadline {
			small(headline)
		} else {
			UnavailableWidget(kind: .trust, availableEmpty: model.isEmpty(family: family))
		}
	}

	private var headlineTone: Color { WidgetPalette.quality("determinable", colorScheme) }

	private func small(_ headline: WidgetTrustTier) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			Eyebrow(WidgetCopy.text("Determinable"))
			headlineReadout(headline, size: 28)
			ShareTrack(share: WidgetShare(headline.share), tone: headlineTone)
				.frame(height: 7)
				.padding(.top, 2)
			ViewThatFits(in: .horizontal) {
				Text(secondaryLine).fixedSize(horizontal: true, vertical: false)
				VStack(alignment: .leading, spacing: 1) {
					ForEach(model.trustTiers.filter { $0.quality != "determinable" }) { tier in
						Text("\(quality(tier.quality)) \(amountText(tier))").lineLimit(1)
					}
				}
			}
			.font(.system(size: 11))
			.foregroundStyle(.secondary)
			.padding(.top, 3)
			if model.trustCostIncomplete {
				incompleteCost.padding(.top, 2)
			}
		}
		.widgetAccessibility(WidgetAccessibility.metric(
			label: WidgetCopy.text("Measurement quality"),
			values: model.trustTiers.map { tier in
				"\(quality(tier.quality)): \(amountText(tier)), \(WidgetShare(tier.share).accessibilityText())"
			} + (model.trustCostIncomplete ? [WidgetCopy.text("Cost incomplete")] : [])
		))
	}

	private func medium(_ coverage: WidgetTrustCoverage) -> some View {
		VStack(alignment: .leading, spacing: 3) {
			if model.trustTiers.isEmpty { qualityUnavailable }
			ForEach(model.trustTiers) { tier in
				qualityRow(tier, label: quality(tier.quality), trackHeight: 4)
			}
			Spacer(minLength: 0)
			PricingCoverage(coverage: coverage)
			if model.trustCostIncomplete {
				incompleteCost
			}
		}
	}

	private func large(_ coverage: WidgetTrustCoverage) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			Eyebrow(WidgetCopy.text("Measurement quality"))
			if let headline = model.trustHeadline {
				headlineReadout(headline, size: 32)
					.widgetAccessibility(WidgetAccessibility.metric(
						label: quality(headline.quality),
						values: [amountText(headline), WidgetShare(headline.share).accessibilityText()]
					))
				Text(WidgetCopy.text("Determinate cost"))
					.font(.system(size: 11))
					.foregroundStyle(.secondary)
					.accessibilityHidden(true)
			} else if model.trustTiers.isEmpty {
				qualityUnavailable
			}
			VStack(spacing: 3) {
				ForEach(model.trustTiers.filter { $0.quality != "determinable" }) { tier in
					qualityRow(tier, label: quality(tier.quality), trackHeight: 5)
				}
			}
			.padding(.top, 4)
			if !model.trustProviders.isEmpty {
				SectionDivider(
					title: WidgetCopy.text("By provider"), trailing: nil,
					trailingShare: coverage.share,
					trailingAccessibility: coverage.share.accessibilityText(unknown: coverage.unknownReason())
				)
				VStack(spacing: 3) {
					ForEach(model.trustProviders) { row in
						qualityRow(row.tier, label: row.provider.capitalized, trackHeight: 5)
					}
				}
				.padding(.top, 3)
			}
			Spacer(minLength: 0)
			VStack(alignment: .leading, spacing: 3) {
				PricingCoverage(coverage: coverage)
				if let pricing = coverage.pricing, pricing.incomplete {
					UnpricedNote(identifiers: pricing.unpricedIdentifiers, countText: coverage.unpricedText())
				} else if model.trustCostIncomplete {
					incompleteCost
				}
			}
			.padding(.top, 5)
		}
	}

	private var qualityUnavailable: some View {
		Text(WidgetCopy.text("No attribution data")).font(.system(size: 11)).foregroundStyle(.secondary)
	}

	private var incompleteCost: some View {
		Text(WidgetCopy.text("Cost incomplete"))
			.font(.system(size: 11))
			.foregroundStyle(WidgetPalette.usageWarning(colorScheme))
	}

	private func qualityRow(_ tier: WidgetTrustTier, label: String, trackHeight: CGFloat) -> some View {
		ShareMetricRow(
			label: label, value: amountText(tier), share: WidgetShare(tier.share),
			tone: WidgetPalette.quality(tier.quality, colorScheme), trackHeight: trackHeight
		)
	}

	private var secondaryLine: String {
		model.trustTiers
			.filter { $0.quality != "determinable" }
			.map { "\(quality($0.quality)) \(amountText($0))" }
			.joined(separator: " · ")
	}

	private func headlineReadout(_ tier: WidgetTrustTier, size: CGFloat) -> some View {
		let share = WidgetShare(tier.share)
		return HStack(alignment: .firstTextBaseline, spacing: 5) {
			if share.percent == nil {
				Text(amountText(tier)).lineLimit(1)
				ShareReadout(share: share).font(.system(size: 11))
			} else {
				ShareReadout(share: share)
			}
		}
		.font(.system(size: size, weight: .semibold, design: .rounded))
		.foregroundStyle(headlineTone)
	}

	private func amountText(_ tier: WidgetTrustTier) -> String {
		switch tier.amount {
		case let .cost(text): text
		case let .tokens(text): "\(text) \(WidgetCopy.text("Tokens"))"
		}
	}

	private func quality(_ value: String) -> String {
		switch value {
		case "determinable": WidgetCopy.text("Determinable")
		case "inferred": WidgetCopy.text("Inferred")
		default: WidgetCopy.text("Unattributed")
		}
	}
}

private struct RhythmWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	let model: WidgetSurfaceModel
	let family: WidgetFamily

	@ViewBuilder var body: some View {
		if let scope = model.scope, scope.rhythm.available {
			switch family {
			case .systemMedium:
				medium(scope)
			case .systemLarge:
				large(scope)
			default:
				small(scope)
			}
		} else {
			UnavailableWidget(kind: .rhythm)
		}
	}

	private func small(_ scope: DesktopUsageScopeV1) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			Eyebrow(WidgetCopy.text("Active days"))
			HStack(alignment: .firstTextBaseline, spacing: 3) {
				Text("\(scope.rhythm.activeDays)")
					.font(.system(size: 28, weight: .semibold, design: .rounded))
					.foregroundStyle(WidgetPalette.usageAccent(colorScheme))
				Text("/ 30")
					.font(.system(size: 13, weight: .semibold))
					.foregroundStyle(.secondary)
			}
			.padding(.top, 3)
			.widgetAccessibility(WidgetAccessibility.metric(
				label: WidgetCopy.text("Active days"),
				values: ["\(scope.rhythm.activeDays) / 30"]
			))
			let busiest = busiestDescription(scope.rhythm)
			Text(busiest)
				.font(.system(size: 11))
				.foregroundStyle(.secondary)
				.lineLimit(2)
				.padding(.top, 5)
				.widgetAccessibility(WidgetAccessibility.metric(
					label: WidgetCopy.text("Busiest"),
					values: [busiest]
				))
		}
	}

	private func medium(_ scope: DesktopUsageScopeV1) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			HourAxis()
			WeeklyHeatGrid(values: scope.rhythm.intensities, compact: true)
				.padding(.top, 2)
				.widgetAccessibility(WidgetAccessibility.hourGrid(scope.rhythm))
			HeatLegend()
				.frame(maxWidth: .infinity, alignment: .trailing)
				.padding(.top, 2)
		}
	}

	private func large(_ scope: DesktopUsageScopeV1) -> some View {
		let calendar = model.rhythmCalendar
		return VStack(alignment: .leading, spacing: 0) {
			HStack(alignment: .center, spacing: 8) {
				Eyebrow(WidgetCopy.text("Hour of week"))
				Spacer(minLength: 3)
				HeatLegend()
			}
			.accessibilityHidden(true)
			HourAxis().padding(.top, 4)
				.accessibilityHidden(true)
			WeeklyHeatGrid(values: scope.rhythm.intensities, compact: false)
				.padding(.top, 3)
				.widgetAccessibility(WidgetAccessibility.hourGrid(scope.rhythm))
			SectionDivider(
				title: WidgetCopy.text("90-day context"),
				trailing: dateRange(calendar.items)
			)
			VStack(alignment: .leading, spacing: 3) {
				if calendar.items.isEmpty {
					Text(WidgetCopy.text("Data unavailable"))
						.font(.system(size: 11))
						.foregroundStyle(.secondary)
				} else {
					CalendarGrid(calendar: calendar)
				}
				if let peak = calendar.peakText() {
					HStack(spacing: 5) {
						Text(WidgetCopy.text("Peak")).foregroundStyle(.secondary)
						Text(peak).fontWeight(.semibold)
					}
					.font(.system(size: 11))
				}
			}
			.padding(.top, 4)
			.widgetAccessibility(WidgetAccessibility.calendar(calendar))
			Spacer(minLength: 5)
			StatChipRow(items: [
				StatItem(label: WidgetCopy.text("Active days"), value: "\(scope.rhythm.activeDays) / 30"),
				StatItem(label: WidgetCopy.text("Busiest"), value: weekdayStat(scope.rhythm.busiestDay, in: scope.rhythm)),
				StatItem(label: WidgetCopy.text("Quietest"), value: weekdayStat(scope.rhythm.quietestDay, in: scope.rhythm)),
			])
		}
	}

	private func busiestDescription(_ rhythm: DesktopUsageRhythmV1) -> String {
		let weekday = weekdayStat(rhythm.busiestDay, in: rhythm)
		guard let range = peakHourRange(rhythm) else {
			return "\(WidgetCopy.text("Busiest")) · \(weekday)"
		}
		return "\(WidgetCopy.text("Busiest at")) \(weekday) \(WidgetFormat.hourRange(start: range.lowerBound, end: range.upperBound))"
	}

	private func weekdayStat(_ day: String, in rhythm: DesktopUsageRhythmV1) -> String {
		rhythm.activeDays > 0 && !day.isEmpty ? WidgetFormat.weekday(day) : "—"
	}

	private func peakHourRange(_ rhythm: DesktopUsageRhythmV1) -> ClosedRange<Int>? {
		guard rhythm.activeDays > 0,
			let day = WidgetFormat.weekdays.firstIndex(of: rhythm.busiestDay.lowercased())
		else { return nil }
		let startIndex = day * 24
		guard rhythm.intensities.count >= startIndex + 24 else { return nil }
		let row = Array(rhythm.intensities[startIndex ..< startIndex + 24])
		guard let maximum = row.max(), maximum > 0, let start = row.firstIndex(of: maximum) else { return nil }
		var end = start + 1
		while end < row.count, row[end] == maximum {
			end += 1
		}
		return start ... end
	}

	private func dateRange(_ items: [DesktopUsageDailyItemV1]) -> String? {
		guard let first = items.first?.date, let last = items.last?.date else { return nil }
		return "\(WidgetFormat.date(first)) – \(WidgetFormat.date(last))"
	}
}

private struct Eyebrow: View {
	let text: String
	init(_ text: String) { self.text = text }
	var body: some View {
		Text(text)
			.font(.system(size: 11, weight: .semibold))
			.foregroundStyle(.secondary)
			.accessibilityLabel(Text(text))
			.accessibilityAddTraits(.isHeader)
	}
}

private struct PricingFlag: View {
	@Environment(\.colorScheme) private var colorScheme
	let text: String

	var body: some View {
		Text(text)
			.font(.system(size: 11))
			.foregroundStyle(WidgetPalette.usageWarning(colorScheme))
			.padding(.horizontal, 6)
			.padding(.vertical, 3)
			.background(WidgetPalette.warn.opacity(0.16), in: RoundedRectangle(cornerRadius: 5))
			.lineLimit(1)
			.accessibilityLabel(Text(text))
	}
}

private struct PeriodColumns: View {
	let items: [DesktopUsagePeriodV1]
	let showsTokens: Bool

	var body: some View {
		HStack(alignment: .top, spacing: 8) {
			ForEach(items) { item in
				VStack(alignment: .leading, spacing: 1) {
					Text(WidgetCopy.period(WidgetPeriod(rawValue: item.period) ?? .today))
						.font(.system(size: 11, weight: .semibold))
						.foregroundStyle(.secondary)
					Text(WidgetFormat.cost(item.totals.providerCost, known: item.totals.knownProviderCost, incomplete: !item.totals.pricingComplete))
						.font(.system(size: 15, weight: .semibold))
						.lineLimit(1)
					if showsTokens {
						Text(WidgetFormat.tokens(item.totals.tokens))
							.font(.system(size: 11))
							.foregroundStyle(.secondary)
					}
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				.widgetAccessibility(WidgetAccessibility.metric(
					label: WidgetCopy.period(WidgetPeriod(rawValue: item.period) ?? .today),
					values: [
						WidgetFormat.cost(item.totals.providerCost, known: item.totals.knownProviderCost, incomplete: !item.totals.pricingComplete),
						showsTokens ? "\(WidgetFormat.tokens(item.totals.tokens)) \(WidgetCopy.text("Tokens"))" : nil,
					]
				))
			}
		}
	}
}

private struct MiniBarChart: View {
	@Environment(\.colorScheme) private var colorScheme
	let trend: WidgetMagnitudeTrend

	var body: some View {
		GeometryReader { proxy in
			if !trend.items.isEmpty {
				let tone = WidgetPalette.usageModel(0, colorScheme)
				let maximum = trend.peakIndex.map { trend.values[$0] } ?? 1
				HStack(alignment: .bottom, spacing: 2) {
					ForEach(Array(trend.values.enumerated()), id: \.offset) { index, value in
						let height = value > 0 ? max(1, proxy.size.height * value / maximum) : 0
						RoundedRectangle(cornerRadius: 1.5)
							.fill(tone)
							.overlay {
								if index == trend.peakIndex {
									RoundedRectangle(cornerRadius: 1.5).strokeBorder(Color.primary, lineWidth: 1)
								}
							}
							.frame(maxWidth: .infinity)
							.frame(height: height)
					}
				}
				.frame(height: proxy.size.height, alignment: .bottom)
				.background(alignment: .bottom) { Rectangle().fill(.secondary).frame(height: 1) }
			}
		}
	}
}

private struct AreaSeriesChart: View {
	@Environment(\.colorScheme) private var colorScheme
	let trend: WidgetMagnitudeTrend
	private let peakDiameter: CGFloat = 5

	var body: some View {
		GeometryReader { geometry in
			if !trend.items.isEmpty {
				let size = geometry.size
				ZStack(alignment: .bottom) {
					if let peak = trend.peakIndex {
						let tone = WidgetPalette.usageModel(0, colorScheme)
						let points = chartPoints(size: size, maximum: trend.values[peak])
						Path { path in
							guard let first = points.first, let last = points.last else { return }
							path.move(to: CGPoint(x: first.x, y: size.height))
							for point in points { path.addLine(to: point) }
							path.addLine(to: CGPoint(x: last.x, y: size.height))
							path.closeSubpath()
						}
						.fill(tone.opacity(0.18))
						Path { $0.addLines(points) }
							.stroke(tone, style: StrokeStyle(lineWidth: 1.5, lineJoin: .round))
						Circle().fill(Color.primary)
							.frame(width: peakDiameter, height: peakDiameter)
							.position(points[peak])
					}
					Rectangle().fill(.secondary).frame(height: 1)
				}
				.frame(width: size.width, height: size.height, alignment: .bottom)
			}
		}
	}

	private func chartPoints(size: CGSize, maximum: Double) -> [CGPoint] {
		let divisor = Double(max(trend.values.count - 1, 1))
		let radius = peakDiameter / 2
		let width = max(0, size.width - peakDiameter)
		let height = max(0, size.height - radius)
		return trend.values.enumerated().map { index, value in
			CGPoint(
				x: radius + width * Double(index) / divisor,
				y: size.height - height * (max(0, value) / maximum)
			)
		}
	}
}

private struct DateAxis: View {
	let trend: WidgetMagnitudeTrend

	var body: some View {
		HStack {
			Text(trend.items.first.map { WidgetFormat.date($0.date) } ?? "—")
			Spacer()
			if !trend.items.isEmpty { Text(WidgetCopy.text(trend.unitKey)) }
			Spacer()
			Text(trend.items.last.map { WidgetFormat.date($0.date) } ?? "—")
		}
		.font(.system(size: 11))
		.foregroundStyle(.secondary)
		.padding(.top, 3)
	}
}

private struct ShareMetricRow: View {
	let label: String
	var truncatablePrefix: String? = nil
	var preservedSuffix: String? = nil
	let value: String
	let share: WidgetShare
	let tone: Color
	let trackHeight: CGFloat
	var accessibility: WidgetAccessibilityDescriptor? = nil

	var body: some View {
		VStack(spacing: 1) {
			HStack(alignment: .firstTextBaseline, spacing: 5) {
				Group {
					if let truncatablePrefix, let preservedSuffix {
						HStack(spacing: 0) {
							Text(truncatablePrefix)
								.lineLimit(1)
								.truncationMode(.middle)
							Text(preservedSuffix)
								.lineLimit(1)
								.layoutPriority(1)
						}
					} else {
						Text(label).lineLimit(1).truncationMode(.middle)
					}
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				Text(value).foregroundStyle(.secondary).lineLimit(1).layoutPriority(1)
				ShareReadout(share: share)
					.font(.system(size: 12, weight: .semibold))
					.frame(minWidth: 44, alignment: .trailing)
					.layoutPriority(1)
			}
			.font(.system(size: 11))
			ShareTrack(share: share, tone: tone).frame(height: trackHeight)
		}
		.widgetAccessibility(accessibility ?? WidgetAccessibility.metric(
			label: label,
			values: [value, share.accessibilityText()]
		))
	}
}

extension ShareMetricRow {
	/// A composition model row. Its visible label, the client suffix kept
	/// clear of truncation and its accessibility description all derive from
	/// the same display, so the client distinction cannot drift between them.
	init(
		model item: DesktopPresentationModelV1, display: DesktopPresentationModelDisplay, share: WidgetShare,
		tone: Color, trackHeight: CGFloat
	) {
		self.init(
			label: display.text,
			truncatablePrefix: display.clientLabel == nil ? nil : display.model,
			preservedSuffix: display.clientLabel.map { " · \($0)" },
			value: WidgetFormat.tokens(item.value.tokens),
			share: share,
			tone: tone,
			trackHeight: trackHeight,
			accessibility: WidgetAccessibility.modelRow(item: item, display: display, share: share)
		)
	}
}

private struct ShareReadout: View {
	let share: WidgetShare

	var body: some View {
		HStack(spacing: 4) {
			Text(share.text).monospacedDigit().lineLimit(1)
			if share.roundsToZero {
				Text(">0")
					.font(.system(size: 11, weight: .semibold))
					.foregroundStyle(.primary)
					.padding(.horizontal, 3)
					.overlay { RoundedRectangle(cornerRadius: 3).strokeBorder(Color.primary, lineWidth: 1) }
			}
		}
		.fixedSize(horizontal: true, vertical: false)
	}
}

private struct ShareTrack: View {
	@Environment(\.displayScale) private var displayScale
	let share: WidgetShare
	let tone: Color

	var body: some View {
		GeometryReader { proxy in
			let width = max(0, proxy.size.width - 7)
			let interior = max(0, width - 2)
			HStack(spacing: 3) {
				Circle().fill(tone).frame(width: 4, height: 4)
					.opacity(share.isSubpixel(width: interior, scale: displayScale) ? 1 : 0)
				OutlinedShareTrack(dash: share.outlineDash) {
					Rectangle().fill(tone)
						.frame(width: share.fillWidth(in: interior))
						.frame(maxWidth: .infinity, alignment: .leading)
				}
				.frame(width: width)
			}
			.frame(height: proxy.size.height)
		}
		.accessibilityHidden(true)
	}
}

private struct OutlinedShareTrack<Content: View>: View {
	@Environment(\.colorScheme) private var colorScheme
	let dash: [CGFloat]
	@ViewBuilder let content: Content

	var body: some View {
		Capsule().fill(WidgetPalette.trackInterior(colorScheme))
			.overlay { content.clipShape(Capsule()).padding(1) }
			.overlay {
				Capsule().strokeBorder(WidgetPalette.trackOutline(colorScheme), style: StrokeStyle(lineWidth: 1, dash: dash))
			}
	}
}

private struct PricingCoverage: View {
	@Environment(\.colorScheme) private var colorScheme
	let coverage: WidgetTrustCoverage

	var body: some View {
		let tone = WidgetPalette.usageModel(0, colorScheme)
		HStack(spacing: 5) {
			Text(WidgetCopy.text("Pricing coverage"))
			Spacer(minLength: 3)
			ShareReadout(share: coverage.share)
				.font(.system(size: 12, weight: .semibold))
				.foregroundStyle(tone)
			ShareTrack(share: coverage.share, tone: tone).frame(width: 56, height: 6)
		}
		.font(.system(size: 11))
		.widgetAccessibility(WidgetAccessibility.pricingCoverage(coverage))
	}
}

private struct SectionDivider: View {
	let title: String
	let trailing: String?
	var trailingColor: Color = .secondary
	var trailingShare: WidgetShare? = nil
	var trailingAccessibility: String? = nil

	var body: some View {
		HStack(alignment: .firstTextBaseline, spacing: 8) {
			Eyebrow(title)
			Spacer(minLength: 3)
			if let trailingShare {
				ShareReadout(share: trailingShare).font(.system(size: 11)).foregroundStyle(trailingColor)
			} else if let trailing {
				Text(trailing).font(.system(size: 11)).foregroundStyle(trailingColor).lineLimit(1)
			}
		}
		.padding(.top, 4)
		.overlay(alignment: .top) { Rectangle().fill(WidgetPalette.divider).frame(height: 1) }
		.padding(.top, 5)
		.widgetAccessibility(WidgetAccessibility.metric(label: title, values: [trailingAccessibility ?? trailing]))
	}
}

struct TokenComponent: Identifiable {
	let id: String
	let label: String
	let value: Int64
	let share: WidgetShare

	/// Exclusive components of this surface's own client scope and period;
	/// no other entry's or scope's figures are borrowed.
	static func items(for model: WidgetSurfaceModel) -> [TokenComponent]? {
		guard let scope = model.scope, let period = model.period else { return nil }
		return items(DesktopTokenMix(scope: scope, period: period))
	}

	static func items(_ mix: DesktopTokenMix) -> [TokenComponent] {
		let values: [(String, String, Int64)] = [
			("input", "Input", mix.input),
			("output", "Output", mix.output),
			("cache-read", "Cache read", mix.cacheRead),
			("cache-write", "Cache write", mix.cacheWrite),
		]
		let total = mix.total
		return values.map { item in
			TokenComponent(
				id: item.0,
				label: WidgetCopy.text(item.1),
				value: item.2,
				share: WidgetShare(part: item.2, total: total)
			)
		}
	}
}

private struct TokenMix: View {
	@Environment(\.colorScheme) private var colorScheme
	@Environment(\.displayScale) private var displayScale
	let items: [TokenComponent]

	var body: some View {
		GeometryReader { proxy in
			let shares = items.map(\.share)
			let layout = WidgetTokenStackLayout(shares: shares, width: max(0, proxy.size.width - 2))
			VStack(spacing: 2) {
				OutlinedShareTrack(dash: shares.first?.outlineDash ?? [2, 2]) {
					ZStack(alignment: .leading) {
						Color.clear
						ForEach(Array(layout.segments.enumerated()), id: \.offset) { index, segment in
							Rectangle().fill(WidgetPalette.usageModel(index, colorScheme))
								.frame(width: segment.width)
								.offset(x: segment.offset)
						}
					}
				}
				.frame(height: 8)
				.accessibilityHidden(true)
				ForEach(Array(items.enumerated()), id: \.element.id) { index, item in
					TokenMixRow(
						item: item, tone: WidgetPalette.usageModel(index, colorScheme),
						tiny: layout.isSubpixel(at: index, scale: displayScale)
					)
					.frame(height: 16)
				}
			}
		}
		.frame(height: 8 + 18 * CGFloat(items.count))
	}
}

private struct TokenMixRow: View {
	let item: TokenComponent
	let tone: Color
	let tiny: Bool

	var body: some View {
		HStack(spacing: 7) {
			HStack(spacing: 5) {
				Circle().fill(tone).frame(width: 6, height: 6)
				Text(item.label)
				if tiny {
					Text(WidgetCopy.text("Tiny share")).foregroundStyle(.secondary)
				}
			}
			.frame(maxWidth: .infinity, alignment: .leading)
			Text(WidgetFormat.tokens(item.value)).foregroundStyle(.secondary)
			ShareReadout(share: item.share)
				.foregroundStyle(.secondary)
				.frame(minWidth: 44, alignment: .trailing)
		}
		.font(.system(size: 11))
		.lineLimit(1)
		.widgetAccessibility(WidgetAccessibility.metric(
			label: item.label,
			values: [
				"\(WidgetFormat.tokens(item.value)) \(WidgetCopy.text("Tokens"))",
				item.share.accessibilityText(),
				tiny ? WidgetCopy.text("Tiny share") : nil,
			]
		))
	}
}

private struct ClientSubtotals: View {
	let period: String
	let model: WidgetSurfaceModel
	var body: some View {
		VStack(alignment: .leading, spacing: 2) {
			Text(WidgetCopy.text("Client subtotals")).foregroundStyle(.secondary)
			HStack(spacing: 8) {
				ForEach(items) { item in
					VStack(alignment: .leading, spacing: 1) {
						Text(DesktopPresentationModelV1.clientDisplayLabel(item.client)).foregroundStyle(.secondary)
						Text(cost(item)).font(.system(size: 12, weight: .semibold))
					}
					.frame(maxWidth: .infinity, alignment: .leading)
				}
			}
		}
		.font(.system(size: 11))
		.lineLimit(1)
		.padding(.horizontal, 8)
		.padding(.vertical, 5)
		.background(WidgetPalette.secondarySurface, in: RoundedRectangle(cornerRadius: 7))
		.widgetAccessibility(WidgetAccessibility.metric(
			label: WidgetCopy.text("Client subtotals"),
			values: items.map { item in
				"\(DesktopPresentationModelV1.clientDisplayLabel(item.client)): \(cost(item))"
			}
		))
	}

	private func cost(_ item: DesktopClientSubtotalV1) -> String {
		WidgetFormat.cost(item.value.providerCost, known: item.value.providerCost, incomplete: item.value.costIncomplete)
	}

	private var items: [DesktopClientSubtotalV1] {
		model.entry.snapshot?.usage.presentation.clientSubtotals.items.filter { $0.period == period } ?? []
	}
}

private struct UnpricedNote: View {
	@Environment(\.colorScheme) private var colorScheme
	let identifiers: [String]
	let countText: String?
	private var first: String {
		identifiers.first.map { UnpricedIdentifierName.shown($0, notRecorded: WidgetCopy.text("Usage without a model name")) } ?? "—"
	}
	var body: some View {
		VStack(alignment: .leading, spacing: 1) {
			HStack {
				Text(WidgetCopy.text("Unpriced identifiers")).foregroundStyle(WidgetPalette.usageWarning(colorScheme))
				Spacer(minLength: 3)
				if let countText { Text(countText).foregroundStyle(.secondary) }
			}
			Text(first).font(.system(size: 12, weight: .semibold)).lineLimit(1)
			Text(WidgetCopy.text("Cost remains visibly incomplete")).foregroundStyle(.secondary)
		}
		.font(.system(size: 11))
		.padding(.horizontal, 7)
		.padding(.vertical, 4)
		.frame(maxWidth: .infinity, alignment: .leading)
		.background(WidgetPalette.warn.opacity(0.13), in: RoundedRectangle(cornerRadius: 8))
		.widgetAccessibility(WidgetAccessibility.metric(
			label: WidgetCopy.text("Unpriced identifiers"),
			values: [first, WidgetCopy.text("Cost remains visibly incomplete")]
		))
	}
}

private struct HourAxis: View {
	var body: some View {
		HStack {
			ForEach(["00", "06", "12", "18", "24"], id: \.self) { mark in
				Text(mark)
				if mark != "24" { Spacer() }
			}
		}
		.font(.system(size: 11))
		.foregroundStyle(.secondary)
		.padding(.leading, 15)
		.accessibilityHidden(true)
	}
}

private struct HeatLegend: View {
	var body: some View {
		HStack(spacing: 3) {
			Text(WidgetCopy.text("Low"))
			ForEach(0 ..< 6, id: \.self) { level in
				RoundedRectangle(cornerRadius: 1).fill(WidgetPalette.heat(level)).frame(width: 6, height: 6)
			}
			Text(WidgetCopy.text("High"))
		}
		.font(.system(size: 11))
		.foregroundStyle(.secondary)
		.accessibilityHidden(true)
	}
}

private struct WeeklyHeatGrid: View {
	let values: [Int]
	let compact: Bool

	var body: some View {
		VStack(spacing: 2) {
			ForEach(WidgetFormat.weekdays.indices, id: \.self) { day in
				HStack(spacing: 4) {
					Text(WidgetFormat.weekday(WidgetFormat.weekdays[day], short: true))
						.font(.system(size: 11))
						.foregroundStyle(.secondary)
						.fixedSize()
						.frame(width: 11, height: compact ? 8 : 10, alignment: .leading)
						.opacity(compact && !day.isMultiple(of: 2) ? 0 : 1)
					HStack(spacing: 2) {
						ForEach(0 ..< 24, id: \.self) { hour in
							RoundedRectangle(cornerRadius: 1.5)
								.fill(WidgetPalette.heat(level(value(day: day, hour: hour))))
								.frame(maxWidth: .infinity)
								.frame(height: compact ? 8 : 10)
						}
					}
				}
			}
		}
	}

	private func value(day: Int, hour: Int) -> Int {
		let index = day * 24 + hour
		return values.indices.contains(index) ? values[index] : 0
	}

	private func level(_ value: Int) -> Int {
		guard value > 0 else { return 0 }
		return min(5, max(1, Int(ceil(Double(value) / 20))))
	}

}

private struct CalendarGrid: View {
	let calendar: WidgetRhythmCalendar
	private let columns = Array(repeating: GridItem(.flexible(), spacing: 2), count: 18)

	var body: some View {
		LazyVGrid(columns: columns, spacing: 2) {
			ForEach(Array(calendar.items.enumerated()), id: \.offset) { _, item in
				RoundedRectangle(cornerRadius: 1.5)
					.fill(WidgetPalette.heat(calendar.level(item)))
					.overlay {
						if calendar.isPeak(item) {
							RoundedRectangle(cornerRadius: 1.5).strokeBorder(Color.primary, lineWidth: 1)
						}
					}
					.frame(height: 8)
			}
		}
	}
}

private struct StatItem: Identifiable {
	var id: String { label }
	let label: String
	let value: String
}

private struct StatChipRow: View {
	let items: [StatItem]
	var body: some View {
		HStack(spacing: 5) {
			ForEach(items) { item in StatChip(item: item) }
		}
	}
}

private struct StatChip: View {
	let item: StatItem
	var body: some View {
		VStack(alignment: .leading, spacing: 1) {
			Text(item.label).font(.system(size: 11)).foregroundStyle(.secondary).lineLimit(1)
			Text(item.value).font(.system(size: 12, weight: .semibold)).lineLimit(1).minimumScaleFactor(0.92)
		}
		.padding(.horizontal, 6)
		.padding(.vertical, 5)
		.frame(maxWidth: .infinity, alignment: .leading)
		.background(WidgetPalette.secondarySurface, in: RoundedRectangle(cornerRadius: 7))
		.widgetAccessibility(WidgetAccessibility.metric(label: item.label, values: [item.value]))
	}
}

private struct UnavailableWidget: View {
	let kind: AgentDeckWidgetKind
	var missingClient = false
	var availableEmpty = false

	var body: some View {
		let title = WidgetCopy.text(availableEmpty ? kind.emptyKey : missingClient ? "Usage data unavailable for this client" : "Data unavailable")
		VStack(alignment: .leading, spacing: 8) {
			Image(systemName: "exclamationmark.triangle").accessibilityHidden(true)
			Text(title).font(.headline).lineLimit(3)
			if !missingClient, !availableEmpty {
				Text(WidgetCopy.text(kind.emptyKey)).font(kind == .quota ? .caption : .system(size: 11)).foregroundStyle(.secondary)
			}
		}
		.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
		.widgetAccessibility(WidgetAccessibility.metric(
			label: title,
			values: [missingClient || availableEmpty ? nil : WidgetCopy.text(kind.emptyKey)]
		))
	}
}
