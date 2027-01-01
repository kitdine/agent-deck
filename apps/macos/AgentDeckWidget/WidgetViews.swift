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

	static func quotaFill(_ tone: QuotaTone, _ scheme: ColorScheme) -> Color {
		guard scheme == .light else { return quota(tone) }
		return switch tone {
		case .neutral: usageModel(0, scheme)
		case .elevated: usageModel(1, scheme)
		case .warning: Color(red: 0.620, green: 0.389, blue: 0.040)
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
		reconciliation: String? = nil,
		bundle: Bundle? = nil
	) -> WidgetAccessibilityDescriptor {
		metric(
			label: "\(WidgetCopy.text("Top model", bundle: bundle)): \(display.text)",
			values: [
				share.accessibilityText(bundle: bundle),
				"\(modelVolume(top, of: period, bundle: bundle)) \(WidgetCopy.text("Tokens", bundle: bundle))",
				reconciliation,
			]
		)
	}

	/// Tokens are total usage: the session scope never filters them. A card draws
	/// the number without its unit.
	static func volume(_ totals: DesktopPresentationTotalsV1, bundle: Bundle? = nil) -> String {
		"\(WidgetFormat.tokens(totals.tokens)) \(WidgetCopy.text("Tokens", bundle: bundle)) · \(WidgetCopy.text("All usage", bundle: bundle))"
	}

	/// The model's tokens out of the period's.
	static func modelVolume(
		_ item: DesktopPresentationModelV1, of period: DesktopUsagePeriodV1, bundle: Bundle? = nil
	) -> String {
		WidgetCopy.format(
			"%@ of %@", [WidgetFormat.tokens(item.value.tokens), WidgetFormat.tokens(period.totals.tokens)], bundle: bundle
		)
	}

	static func modelRow(
		item: DesktopPresentationModelV1,
		display: DesktopPresentationModelDisplay,
		share: WidgetShare,
		reconciliation: String? = nil,
		bundle: Bundle? = nil
	) -> WidgetAccessibilityDescriptor {
		metric(
			label: display.text,
			values: ["\(WidgetFormat.tokens(item.value.tokens)) \(WidgetCopy.text("Tokens", bundle: bundle))",
				share.accessibilityText(bundle: bundle), reconciliation]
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
		// A drawn trend has tokens. Without a peak, they all cost $0.00.
		let peak = trend.peakIndex.map { trend.items[$0] }
		let firstDate = WidgetFormat.date(first.date, locale: locale)
		let lastDate = WidgetFormat.date(last.date, locale: locale)
		return metric(label: label, values: [
			"\(WidgetCopy.text("Date range", bundle: bundle)): \(firstDate) – \(lastDate)",
			unit,
			peak.map {
				"\(WidgetCopy.text("Peak", bundle: bundle)): \(WidgetFormat.date($0.date, locale: locale)), \(amount($0.value, tokens: trend.usesTokens, bundle: bundle))"
			} ?? WidgetFormat.cost(0, incomplete: false),
			"\(WidgetCopy.text("Trend", bundle: bundle)): \(trendDirection(trend.values, bundle: bundle))",
		])
	}

	static func calendar(
		_ calendar: WidgetRhythmCalendar, bundle: Bundle? = nil, locale: Locale = .current
	) -> WidgetAccessibilityDescriptor {
		let label = WidgetCopy.text("90-day activity", bundle: bundle)
		guard let first = calendar.items.first, let last = calendar.items.last else {
			return metric(label: label, values: [WidgetCopy.text("Data unavailable", bundle: bundle)])
		}
		let dates = calendar.peakDates.map { WidgetFormat.date($0, locale: locale) }.joined(separator: ", ")
		let firstDate = WidgetFormat.date(first.date, locale: locale)
		let lastDate = WidgetFormat.date(last.date, locale: locale)
		return metric(label: label, values: [
			"\(WidgetCopy.text("Date range", bundle: bundle)): \(firstDate) – \(lastDate)",
			dates.isEmpty ? WidgetCopy.text(calendar.items.idleQualifier.titleKey, bundle: bundle)
				: "\(WidgetCopy.text("Peak", bundle: bundle)): \(dates), \(WidgetFormat.tokens(calendar.maximum)) \(WidgetCopy.text("Tokens", bundle: bundle))",
		])
	}

	/// `costIncomplete` is for a card that does not draw that line itself.
	static func pricingCoverage(
		_ coverage: WidgetTrustCoverage, costIncomplete: Bool = false, bundle: Bundle? = nil
	) -> WidgetAccessibilityDescriptor {
		metric(label: coverage.label(bundle: bundle), values: [
			coverage.share.accessibilityText(unknown: coverage.unknownReason(bundle: bundle), bundle: bundle),
			coverage.unpricedText(bundle: bundle),
			costIncomplete ? WidgetCopy.text("Cost incomplete", bundle: bundle) : nil,
		])
	}

	/// `period` and `observation` are for a card that does not draw them in full.
	static func footer(
		_ presentation: WidgetFooterPresentation, period: String? = nil, observation: String? = nil
	) -> WidgetAccessibilityDescriptor {
		metric(label: [period, presentation.updateText].compactMap { $0 }.joined(separator: ", "), values: [
			presentation.qualifierText.isEmpty ? nil : presentation.qualifierText,
			observation,
		])
	}

	static func hourGrid(_ rhythm: DesktopUsageRhythmV1, idle: String) -> WidgetAccessibilityDescriptor {
		let weekdays = WidgetFormat.weekdays
		let range = "\(WidgetFormat.weekday(weekdays[0])) – \(WidgetFormat.weekday(weekdays[6])), 00–24"
		guard let maximum = rhythm.intensities.max(), maximum > 0,
			let index = rhythm.intensities.firstIndex(of: maximum), index < weekdays.count * 24
		else {
			return metric(label: WidgetCopy.text("Activity by hour"), values: [
				"\(WidgetCopy.text("Date range")): \(range)",
				idle,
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
		case .clientComparison: "Comparison title"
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
				// The fixed-period cards name a client only when one is chosen.
				let hasFixedPeriod = entry.kind == .trust || entry.kind == .rhythm
				scope = hasFixedPeriod && entry.client == .all ? period : "\(client) · \(period)"
				footerPeriod = nil
			}
		case .clientComparison:
			scope = WidgetCopy.period(entry.period, bundle: bundle)
			footerPeriod = nil
		case .quota:
			let slots = entry.quotaSelection.clients(family: family)
			if family == .systemExtraLarge {
				scope = WidgetCopy.text("All clients", bundle: bundle)
			} else if slots.count == 2 {
				scope = WidgetCopy.text("Selected clients", bundle: bundle)
			} else {
				let model = entry.surfaceModel
				let client = WidgetCopy.quotaClient(slots.first ?? nil, bundle: bundle)
				if family == .systemMedium, let slot = model.presentedQuotaClients(family: family).first,
					model.quotaNeedsAttribution(slot) {
					scope = "\(client) · \(WidgetCopy.text("Quota owner unclear", bundle: bundle))"
				} else {
					scope = client
				}
			}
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
			.preference(key: WidgetDescriptorsPreferenceKey.self, value: [descriptor])
	}

	/// The same, for a reading whose description ends with the reconciliation
	/// sentence when there is one.
	func widgetAccessibility(_ descriptor: WidgetAccessibilityDescriptor, reconciliation: String?) -> some View {
		widgetAccessibility(descriptor)
			.preference(key: WidgetReconciliationPreferenceKey.self, value: reconciliation == nil ? [] : [.accessibility(descriptor)])
	}

	/// The same, for a reading that says more than the card draws.
	func widgetAccessibility(_ descriptor: WidgetAccessibilityDescriptor, role: WidgetSpokenRole) -> some View {
		widgetAccessibility(descriptor)
			.preference(key: WidgetSpokenPreferenceKey.self, value: [role: descriptor])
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
			kind: entry.kind,
			dynamicTypeSize: dynamicTypeSize
		)
	}

	private var supportsComparison: Bool {
		WidgetLayoutContract.supportedFamilies(.clientComparison).contains(family)
	}

	var body: some View {
		let model = entry.surfaceModel
		Group {
			switch model.surface {
			case .placeholder:
				widgetContent(model).redacted(reason: .placeholder)
			case .unavailable:
				if let failure = model.loadFailure, entry.kind != .clientComparison || supportsComparison {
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
		let supportedQuota = entry.kind == .quota && WidgetLayoutContract.quotaFamilies.contains(family)
		WidgetFrame(
			entry: entry, qualifiers: model.qualifiers(family: family), family: family,
			quotaFooter: supportedQuota ? WidgetQuotaFooterPresentation(model: model, family: family) : nil
		) {
			if entry.kind == .quota {
				if supportedQuota {
					QuotaWidgetView(model: model, family: family)
				} else {
					Text(WidgetCopy.text("Choose a supported widget size")).font(.system(size: 11))
				}
			} else if entry.kind == .clientComparison {
				if supportsComparison {
					ClientComparisonWidgetView(model: model)
				} else {
					Text(WidgetCopy.text("Choose the extra large widget size")).font(.system(size: 11))
				}
			} else if let reason = model.usageUnavailability(family: family) {
				UnavailableUsage(client: entry.client, reason: reason, reconciliation: model.spokenReconciliation(family: family))
			} else {
				switch entry.kind {
				case .magnitude: MagnitudeWidgetView(model: model, family: family)
				case .composition: CompositionWidgetView(model: model, family: family)
				case .trust: TrustWidgetView(model: model, family: family)
				case .rhythm: RhythmWidgetView(model: model, family: family)
				case .quota, .clientComparison: EmptyView()
				}
			}
		}
	}
}

enum WidgetReconciliationCopy {
	static func compact(_ counts: WidgetReconciliationCounts?, bundle: Bundle? = nil) -> String? {
		guard let counts else { return nil }
		if counts.unavailable > 0, counts.pending > 0 {
			return WidgetCopy.format("opencode.reconciliation.compact_counts", [counts.unavailable, counts.pending], bundle: bundle)
		}
		if counts.unavailable > 0 {
			return WidgetCopy.format("opencode.reconciliation.compact_unavailable", [counts.unavailable], bundle: bundle)
		}
		return WidgetCopy.format("opencode.reconciliation.compact_pending", [counts.pending], bundle: bundle)
	}

	static func accessibility(_ reconciliation: DesktopUsageReconciliationV1?, bundle: Bundle? = nil) -> String? {
		guard let counts = WidgetReconciliationCounts(reconciliation) else { return nil }
		let limited = reconciliation?.isOverReadBudget == true
		let singleLimit = limited && counts.unavailable == 1
		let sentence: String
		if counts.unavailable > 0, counts.pending > 0 {
			let key = singleLimit ? "opencode.reconciliation.accessibility_limit" : "opencode.reconciliation.accessibility_mixed"
			sentence = WidgetCopy.format(key, [counts.unavailable, counts.pending], bundle: bundle)
		} else if counts.unavailable > 0 {
			let key = singleLimit ? "opencode.reconciliation.accessibility_unavailable_limit" : "opencode.reconciliation.accessibility_unavailable"
			sentence = WidgetCopy.format(key, [counts.unavailable], bundle: bundle)
		} else {
			sentence = WidgetCopy.format("opencode.reconciliation.accessibility_pending", [counts.pending], bundle: bundle)
		}
		if limited && counts.unavailable > 1 {
			return "\(sentence) \(WidgetCopy.text("opencode.reconciliation.accessibility_some_over_budget", bundle: bundle))"
		}
		return sentence
	}
}

private extension WidgetSurfaceModel {
	/// Large draws the count below its footer. The other sizes only speak it.
	func spokenReconciliation(family: WidgetFamily) -> String? {
		family == .systemLarge ? nil : WidgetReconciliationCopy.accessibility(usageReconciliation)
	}

	/// What a card says when the period it shows has no tokens.
	var idleText: String {
		WidgetCopy.text((period?.totals.idleQualifier ?? .empty).titleKey)
	}
}

enum WidgetReconciliationPresentation: Equatable {
	case footnote(String)
	case accessibility(WidgetAccessibilityDescriptor)
}

struct WidgetReconciliationPreferenceKey: PreferenceKey {
	static let defaultValue: [WidgetReconciliationPresentation] = []
	static func reduce(value: inout [WidgetReconciliationPresentation], nextValue: () -> [WidgetReconciliationPresentation]) {
		value += nextValue()
	}
}

enum WidgetSpokenRole: Hashable {
	case footer
	case sessions
	case magnitude
	case topModel
	case busiest
	case trustSummary
	case pricingCoverage
	case moreProviders
	/// A cell at the bottom of a large card, by its full label.
	case stat(String)
	case unavailableUsage
	case period(WidgetPeriod)
}

struct WidgetSpokenPreferenceKey: PreferenceKey {
	static let defaultValue: [WidgetSpokenRole: WidgetAccessibilityDescriptor] = [:]

	static func reduce(
		value: inout [WidgetSpokenRole: WidgetAccessibilityDescriptor],
		nextValue: () -> [WidgetSpokenRole: WidgetAccessibilityDescriptor]
	) {
		value.merge(nextValue(), uniquingKeysWith: { _, new in new })
	}
}

/// Every description of a card, in order.
struct WidgetDescriptorsPreferenceKey: PreferenceKey {
	static let defaultValue: [WidgetAccessibilityDescriptor] = []

	static func reduce(value: inout [WidgetAccessibilityDescriptor], nextValue: () -> [WidgetAccessibilityDescriptor]) {
		value += nextValue()
	}
}

enum WidgetUsageGeometryRole: Hashable {
	case comparisonRow(String)
	case comparisonCoverage(String)
	case comparisonCount
	case comparisonTrend(String)
	case comparisonTrendChart(String)
	case comparisonFooter
	case compositionModel(String)
	case compositionReadout(String)
	case compositionTrack(String)
	case compositionFill(String)
	case usageFooter
	case usageTrendChart
	case largeAmount
	case periodAmount(WidgetPeriod)
	case reconciliationFootnote
	case sourceObservation
	case headerScope
	case heatLegend
	case hourAxis
	case hourGrid
	case trustProvider(String)
	case trustMoreProviders
	case smallText(WidgetSmallText)
}

/// The one-line texts of a small card.
enum WidgetSmallText: Hashable {
	case footerUpdate
	case footerPartial
	case amount
	case amountStatus
	case volume
	case sessions
	case topModelLabel
	case topModelProvider
	case topModel
	case trustLabel
	case trustReading
	case trustTiers
	case trustTier(String)
	case busiest
}

struct WidgetUsageGeometryMeasurement: Equatable {
	let frame: CGRect
	let text: String?
}

struct WidgetUsageGeometryPreferenceKey: PreferenceKey {
	static let defaultValue: [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement] = [:]

	static func reduce(
		value: inout [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement],
		nextValue: () -> [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement]
	) {
		value.merge(nextValue(), uniquingKeysWith: { _, new in new })
	}
}

private extension View {
	@ViewBuilder
	func widgetUsageGeometry(_ role: WidgetUsageGeometryRole?, text: String? = nil) -> some View {
		if let role {
			background {
				GeometryReader { proxy in
					Color.clear.preference(key: WidgetUsageGeometryPreferenceKey.self, value: [
						role: WidgetUsageGeometryMeasurement(frame: proxy.frame(in: .global), text: text),
					])
				}
			}
		} else {
			self
		}
	}
}

enum WidgetSourceObservationText {
	static func retained(_ stamp: String?, now: Date, bundle: Bundle? = nil) -> String? {
		guard let stamp, let observed = DesktopTimestamp.date(from: stamp) else { return nil }
		let formatter = RelativeDateTimeFormatter()
		formatter.unitsStyle = .abbreviated
		let relative = formatter.localizedString(for: min(observed, now), relativeTo: now)
		return WidgetCopy.format("Source observed %@", value: relative, bundle: bundle)
	}
}

enum ClientComparisonText {
	static func reason(_ reason: WidgetClientComparison.Unavailability, bundle: Bundle? = nil) -> String {
		let key = switch reason {
		case .usageUnavailable: "Data not read"
		case .missingClient: "Snapshot has no entry for this client"
		case .ambiguousClient: "Snapshot has conflicting client entries"
		case .periodsUnavailable: "Usage periods unavailable"
		case .missingPeriod: "No entry for this period"
		case .ambiguousPeriod: "Selected period has conflicting entries"
		}
		return WidgetCopy.text(key, bundle: bundle)
	}

	static func amount(_ amount: WidgetClientComparison.Amount, bundle: Bundle? = nil) -> (text: String, status: String?) {
		switch amount {
		case let .complete(value): (WidgetFormat.cost(value, incomplete: false), nil)
		case let .partial(value): (WidgetFormat.cost(value, incomplete: true), WidgetCopy.text("Comparison cost incomplete", bundle: bundle))
		case .noEstimate: ("—", WidgetCopy.text("Comparison no estimate", bundle: bundle))
		}
	}

	static func coverage(_ coverage: WidgetClientComparison.Coverage, bundle: Bundle? = nil) -> (share: WidgetShare, status: String) {
		switch coverage {
		case .unavailable: return (WidgetShare(percent: nil), WidgetCopy.text("Comparison pricing unavailable", bundle: bundle))
		case .noEvents: return (WidgetShare(percent: nil), WidgetCopy.text("Nothing to price", bundle: bundle))
		case let .events(priced, unpriced):
			let share = WidgetShare(priced: priced, unpriced: unpriced)
			if unpriced == 0 { return (share, WidgetCopy.text("All priced", bundle: bundle)) }
			return (share, WidgetCopy.format("Comparison unpriced calls", value: unpriced.formatted(), bundle: bundle))
		}
	}

	static func trend(
		_ usage: WidgetClientComparison.Usage, period: WidgetPeriod, bundle: Bundle? = nil, locale: Locale = .current
	) -> (summary: String, range: String?) {
		guard let trend = usage.trend else { return (WidgetCopy.text("No trend data", bundle: bundle), nil) }
		let formatter = DateFormatter()
		formatter.locale = locale
		formatter.calendar = WidgetClientComparison.Trend.calendar
		formatter.timeZone = formatter.calendar.timeZone
		formatter.setLocalizedDateFormatFromTemplate("MMM d")
		let range: String
		let peak: String?
		if period == .today {
			range = "\(formatter.string(from: trend.firstDay)) · 00:00–\(String(format: "%02d:00", trend.tokens.count - 1))"
			peak = trend.peakIndex.map { WidgetCopy.format("Peak hour", [Int64($0)], bundle: bundle) }
		} else {
			range = "\(formatter.string(from: trend.firstDay))–\(formatter.string(from: trend.lastDay))"
			peak = trend.peakIndex.flatMap { trend.day(at: $0) }.map(formatter.string(from:))
		}
		guard let peak else {
			return (WidgetCopy.text(usage.hasNoActivity ? "No activity" : "Calls, no tokens", bundle: bundle), range)
		}
		return (WidgetCopy.format("Peak %@", value: peak, bundle: bundle), range)
	}

	static func age(_ age: WidgetUsageAge, bundle: Bundle? = nil) -> String? {
		switch age {
		case .unknown: WidgetCopy.text("Update time unknown", bundle: bundle)
		case .current: nil
		case .aging: WidgetCopy.text("Updated over 15 minutes ago", bundle: bundle)
		case .old: WidgetCopy.text("Stale", bundle: bundle)
		}
	}
}

private struct ClientComparisonFooter: View {
	let model: WidgetSurfaceModel

	var body: some View {
		let updated = updateText
		let stale = model.usageAge == .old ? ClientComparisonText.age(.old) : nil
		let partial = model.entry.snapshot?.partial == true ? WidgetCopy.text("Some data unavailable") : nil
		let provenance = WidgetCopy.text("From the same snapshot")
		let descriptor = WidgetAccessibility.metric(label: updated, values: [stale, partial, provenance])
		Text([updated, stale, partial, provenance].compactMap { $0 }.joined(separator: " · "))
			.font(.system(size: 11))
			.foregroundStyle(.secondary)
			.fixedSize(horizontal: false, vertical: true)
			.frame(maxWidth: .infinity, alignment: .leading)
			.padding(.top, 3)
			.widgetAccessibility(descriptor)
			.widgetUsageGeometry(.comparisonFooter)
	}

	private var updateText: String {
		guard let snapshot = model.entry.snapshot, let date = DesktopTimestamp.date(from: snapshot.generatedAt) else {
			return WidgetCopy.text("Update time unknown")
		}
		guard model.now.timeIntervalSince(date) >= WidgetUsageAge.timedAfter else { return WidgetCopy.text("Updated now") }
		let formatter = RelativeDateTimeFormatter()
		formatter.unitsStyle = .abbreviated
		let relative = formatter.localizedString(for: date, relativeTo: model.now)
		return WidgetCopy.format(model.usageAge == .old ? "Last updated %@" : "Updated %@", value: relative)
	}
}

struct ClientComparisonRenderedRow: Equatable {
	let accessibility: WidgetAccessibilityDescriptor
	let frame: CGRect
}

struct ClientComparisonRowPreferenceKey: PreferenceKey {
	static let defaultValue = [ClientComparisonRenderedRow]()
	static func reduce(value: inout [ClientComparisonRenderedRow], nextValue: () -> [ClientComparisonRenderedRow]) {
		value += nextValue()
	}
}

private struct ClientComparisonWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	@Environment(\.dynamicTypeSize) private var typeSize
	let model: WidgetSurfaceModel

	// The four-row measurements of the design. A comparison always has the same
	// four rows, so the height budget does not depend on what a row discloses.
	private let margin: CGFloat = 10
	private let columnGap: CGFloat = 12
	private let rowGap: CGFloat = 6
	private let rowPadding: CGFloat = 6
	private let headingHeight: CGFloat = 16
	private let cellGap: CGFloat = 2
	private let trendHeight: CGFloat = 14
	// Reserve a single line for the 11pt mixed-state disclosure in both
	// layouts. The trend column yields space before the usage or cost cells.
	private let reconciliationWidth: CGFloat = 196

	var body: some View {
		let comparison = model.comparison
		let hasCounts = comparison.rows.contains { $0.reconciliation != nil }
		GeometryReader { geometry in
			let compact = typeSize == .accessibility5 || geometry.size.width < 550
			let width = max(0, geometry.size.width - margin * 2 - columnGap * (compact ? 2 : 4))
			let columns = widths(width, compact: compact, hasCounts: hasCounts)
			VStack(alignment: .leading, spacing: rowGap) {
				if !compact { headings(columns: columns).frame(height: headingHeight) }
				ForEach(Array(comparison.rows.enumerated()), id: \.element.id) { index, row in
					let tint = index == 0 ? WidgetPalette.usageAccent(colorScheme) : WidgetPalette.usageModel(index, colorScheme)
					// A row with a disclosure line is taller than an even share.
					// It keeps its own height and the others divide the rest.
					rowView(row, maximumTokens: comparison.maximumTokens, columns: columns, compact: compact)
						.padding(.horizontal, margin)
						.padding(.vertical, rowPadding)
						.frame(maxWidth: .infinity, maxHeight: row.reconciliation == nil ? .infinity : nil, alignment: .leading)
						.widgetUsageGeometry(.comparisonRow(row.client))
						.background {
							HStack(spacing: 0) {
								tint.frame(width: 3)
								tint.opacity(0.08)
							}
							.clipShape(RoundedRectangle(cornerRadius: 7))
						}
				}
			}
			.font(.system(size: 11))
		}
	}

	private func widths(_ width: CGFloat, compact: Bool, hasCounts: Bool) -> [CGFloat] {
		if compact {
			let left = max(width * 0.58, min(width, reconciliationWidth + columnGap + 78))
			let remaining = width - left
			return [left, remaining * 19 / 42, remaining * 23 / 42]
		}
		let baseline = [0.16, 0.21, 0.17, 0.21, 0.25].map { width * $0 }
		guard hasCounts, baseline[3] < reconciliationWidth else { return baseline }
		let transfer = min(reconciliationWidth - baseline[3], baseline[4])
		return [baseline[0], baseline[1], baseline[2], baseline[3] + transfer, baseline[4] - transfer]
	}

	private func headings(columns: [CGFloat]) -> some View {
		let keys = ["Client", "Tokens", "Amount", "Pricing coverage", "Trend and peak"]
		return HStack(alignment: .top, spacing: columnGap) {
			ForEach(Array(keys.enumerated()), id: \.offset) { index, key in
				HStack(alignment: .firstTextBaseline, spacing: 6) {
					Text(WidgetCopy.text(key)).fontWeight(.semibold)
					if key == "Tokens" { Text(WidgetCopy.text("Same scale")).fontWeight(.medium) }
				}
				.lineLimit(1)
				.frame(width: columns[index], alignment: .leading)
			}
		}
		.foregroundStyle(.secondary)
		.padding(.horizontal, margin)
		.accessibilityHidden(true)
	}

	@ViewBuilder
	private func rowView(
		_ row: WidgetClientComparison.Row, maximumTokens: Int64, columns: [CGFloat], compact: Bool
	) -> some View {
		let client = DesktopPresentationModelV1.clientDisplayLabel(row.client)
		let reconciliation = WidgetReconciliationCopy.compact(row.reconciliation)
		let observed = WidgetSourceObservationText.retained(row.retainedObservation, now: model.now)
		switch row.readout {
		case let .unavailable(reason):
			let title = WidgetCopy.text("Usage unavailable for this client")
			let detail = ClientComparisonText.reason(reason)
			HStack(alignment: .center, spacing: columnGap) {
				clientTitle(client, observed: observed).frame(width: compact ? columns[0] / 2 : columns[0], alignment: .leading)
				VStack(alignment: .leading, spacing: cellGap) {
					Text(title).font(.system(size: 13, weight: .semibold))
					Text(detail).foregroundStyle(.secondary)
					if let reconciliation { countLine(reconciliation) }
				}
			}
			.comparisonAccessibility(WidgetAccessibility.metric(label: client, values: [title, detail, reconciliation, observed]))
		case let .usage(usage):
			let amount = ClientComparisonText.amount(usage.amount)
			let coverage = ClientComparisonText.coverage(usage.coverage)
			let trend = ClientComparisonText.trend(usage, period: model.entry.period)
			HStack(alignment: .center, spacing: columnGap) {
				if compact {
					compactClientCells(client, id: row.client, observed: observed, amount: amount, coverage: coverage,
						reconciliation: reconciliation, width: columns[0])
						.frame(width: columns[0], alignment: .leading)
					VStack(alignment: .leading, spacing: 2) {
						Text(WidgetCopy.text("Tokens · same scale")).foregroundStyle(.secondary)
						tokenCell(usage, maximumTokens: maximumTokens)
					}
					.frame(width: columns[1], alignment: .leading)
					trendCell(usage.trend, summary: trend.summary, client: row.client, compact: true)
						.frame(width: columns[2], alignment: .leading)
				} else {
					clientTitle(client, observed: observed).frame(width: columns[0], alignment: .leading)
					tokenCell(usage, maximumTokens: maximumTokens).frame(width: columns[1], alignment: .leading)
					amountCell(amount).frame(width: columns[2], alignment: .leading)
					coverageCell(coverage, reconciliation: reconciliation)
						.frame(width: columns[3], alignment: .leading)
						.widgetUsageGeometry(.comparisonCoverage(row.client))
					trendCell(usage.trend, summary: trend.summary, client: row.client, compact: false)
						.frame(width: columns[4], alignment: .leading)
				}
			}
			.comparisonAccessibility(WidgetAccessibility.metric(label: client, values: [
				"\(usage.tokens.formatted()) \(WidgetCopy.text("Tokens"))",
				"\(WidgetCopy.text("Amount")) \(amount.text)",
				amount.status, WidgetCopy.text("Pricing coverage"),
				coverage.share.accessibilityText(unknown: coverage.status),
				coverage.share.percent == nil ? nil : coverage.status, reconciliation,
				trend.range.map { "\(WidgetCopy.text("Date range")) \($0)" },
				trend.summary, observed, ClientComparisonText.age(model.usageAge),
			]))
		}
	}

	/// The largest text size puts the amount, the coverage and its disclosure
	/// below the client name. The lines carry their own leading. The observation
	/// stays below the name here too, and beside it the count takes no height.
	private func compactClientCells(
		_ client: String, id: String, observed: String?,
		amount: (text: String, status: String?), coverage: (share: WidgetShare, status: String),
		reconciliation: String?, width: CGFloat
	) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			clientTitle(client)
			HStack(alignment: .top, spacing: columnGap) {
				VStack(alignment: .leading, spacing: 0) {
					if let observed { observationLine(observed).lineLimit(2) }
					compactAmountCell(amount)
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				compactCoverageCell(coverage, reconciliation: reconciliation)
					.frame(width: min(reconciliationWidth, width), alignment: .leading)
					.widgetUsageGeometry(.comparisonCoverage(id))
			}
		}
	}

	/// The snapshot's own age is in the footer, for every row at once.
	private func clientTitle(_ name: String, observed: String? = nil) -> some View {
		VStack(alignment: .leading, spacing: 2) {
			Text(name).font(.system(size: 13, weight: .semibold))
			if let observed { observationLine(observed).lineLimit(2) }
		}
	}

	private func observationLine(_ text: String) -> some View {
		Text(text).foregroundStyle(.secondary).widgetUsageGeometry(.sourceObservation, text: text)
	}

	private func countLine(_ text: String) -> some View {
		ViewThatFits(in: .horizontal) {
			Text(text).lineLimit(1).fixedSize(horizontal: true, vertical: true)
				.widgetUsageGeometry(.comparisonCount, text: text)
			Text(text).lineLimit(1).minimumScaleFactor(0.8)
				.widgetUsageGeometry(.comparisonCount, text: text)
		}
		.font(.system(size: 11))
		.foregroundStyle(.secondary)
	}

	private func tokenCell(_ usage: WidgetClientComparison.Usage, maximumTokens: Int64) -> some View {
		let share = maximumTokens == 0 ? WidgetShare(percent: 0) : WidgetShare(part: usage.tokens, total: maximumTokens)
		return VStack(alignment: .leading, spacing: cellGap) {
			Text(WidgetFormat.tokens(usage.tokens))
				.font(.system(size: 17, weight: .semibold)).monospacedDigit().lineLimit(1)
			ShareTrack(share: share, tone: WidgetPalette.usageModel(0, colorScheme)).frame(height: 8)
		}
	}

	private func amountCell(_ amount: (text: String, status: String?)) -> some View {
		VStack(alignment: .leading, spacing: cellGap) {
			amountValue(amount.text)
			if let status = amount.status { amountStatus(status, amount: amount.text) }
		}
	}

	private func compactAmountCell(_ amount: (text: String, status: String?)) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			HStack(alignment: .firstTextBaseline, spacing: 3) {
				Text(WidgetCopy.text("Amount")).foregroundStyle(.secondary).lineLimit(1)
				amountValue(amount.text)
			}
			if let status = amount.status { amountStatus(status, amount: amount.text) }
		}
	}

	private func amountValue(_ text: String) -> some View {
		Text(text).font(.system(size: 17, weight: .semibold)).monospacedDigit().lineLimit(1)
	}

	private func amountStatus(_ status: String, amount: String) -> some View {
		cellStatus(status)
			.fontWeight(amount == "—" ? .regular : .semibold)
			.foregroundStyle(amount == "—" ? Color.secondary : WidgetPalette.usageWarning(colorScheme))
	}

	/// One line in every column. A wrapped note would add a line to its row,
	/// and four rows have no height for it.
	private func cellStatus(_ text: String) -> some View {
		Text(text).lineLimit(1).minimumScaleFactor(0.8)
	}

	private func coverageCell(
		_ coverage: (share: WidgetShare, status: String), reconciliation: String?
	) -> some View {
		VStack(alignment: .leading, spacing: cellGap) {
			ShareReadout(share: coverage.share).font(.system(size: 17, weight: .semibold))
			ShareTrack(share: coverage.share, tone: WidgetPalette.usageModel(2, colorScheme)).frame(height: 6)
			// The disclosure is a second line of the coverage note.
			VStack(alignment: .leading, spacing: 0) {
				cellStatus(coverage.status).foregroundStyle(.secondary)
				if let reconciliation { countLine(reconciliation) }
			}
		}
	}

	private func compactCoverageCell(_ coverage: (share: WidgetShare, status: String), reconciliation: String?) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			HStack(alignment: .firstTextBaseline, spacing: 3) {
				Text(WidgetCopy.text("Pricing coverage")).foregroundStyle(.secondary).lineLimit(1)
				ShareReadout(share: coverage.share).font(.system(size: 17, weight: .semibold))
			}
			HStack(spacing: 4) {
				cellStatus(coverage.status).foregroundStyle(.secondary)
				ShareTrack(share: coverage.share, tone: WidgetPalette.usageModel(2, colorScheme)).frame(width: 40, height: 6)
			}
			if let reconciliation { countLine(reconciliation) }
		}
	}

	/// The date range stays in the row's spoken description.
	private func trendCell(
		_ trend: WidgetClientComparison.Trend?, summary: String, client: String, compact: Bool
	) -> some View {
		VStack(alignment: .leading, spacing: cellGap) {
			if let trend, !compact {
				trendBars(trend).frame(height: trendHeight)
					.widgetUsageGeometry(.comparisonTrendChart(client))
			}
			cellStatus(summary).foregroundStyle(.secondary)
		}
		.widgetUsageGeometry(.comparisonTrend(client), text: summary)
	}

	private func trendBars(_ trend: WidgetClientComparison.Trend) -> some View {
		let peak = trend.peakIndex
		let maximum = Double(peak.map { trend.tokens[$0] } ?? 1)
		let tone = WidgetPalette.usageModel(0, colorScheme)
		return GeometryReader { frame in
			HStack(alignment: .bottom, spacing: 1) {
				ForEach(Array(trend.tokens.enumerated()), id: \.offset) { index, value in
					RoundedRectangle(cornerRadius: 1)
						.fill(index == peak ? Color.primary : tone.opacity(0.7))
						.frame(maxWidth: .infinity)
						.frame(height: value > 0 ? max(1, frame.size.height * Double(value) / maximum) : 0)
				}
			}
			.frame(maxHeight: .infinity, alignment: .bottom)
			.background(alignment: .bottom) { Rectangle().fill(WidgetPalette.trackOutline(colorScheme)).frame(height: 1) }
		}
		.accessibilityHidden(true)
	}
}

private extension View {
	func comparisonAccessibility(_ descriptor: WidgetAccessibilityDescriptor) -> some View {
		widgetAccessibility(descriptor).background {
			GeometryReader { proxy in
				Color.clear.preference(key: ClientComparisonRowPreferenceKey.self, value: [
					ClientComparisonRenderedRow(accessibility: descriptor, frame: proxy.frame(in: .global)),
				])
			}
		}
	}
}

private struct WidgetFrame<Content: View>: View {
	let entry: AgentDeckWidgetEntry
	let qualifiers: [WidgetQualifier]
	let family: WidgetFamily
	let quotaFooter: WidgetQuotaFooterPresentation?
	let fixedFooterText: String?
	let failureSemantics: WidgetFailureSurfaceSemantics?
	let content: Content

	init(
		entry: AgentDeckWidgetEntry,
		qualifiers: [WidgetQualifier],
		family: WidgetFamily,
		quotaFooter: WidgetQuotaFooterPresentation? = nil,
		fixedFooterText: String? = nil,
		failureSemantics: WidgetFailureSurfaceSemantics? = nil,
		@ViewBuilder content: () -> Content
	) {
		self.entry = entry
		self.qualifiers = qualifiers
		self.family = family
		self.quotaFooter = quotaFooter
		self.fixedFooterText = fixedFooterText
		self.failureSemantics = failureSemantics
		self.content = content()
	}

	var body: some View {
		let header = WidgetHeaderPresentation(entry: entry, family: family)
		let observed = WidgetSourceObservationText.retained(entry.surfaceModel.retainedUsageObservation, now: entry.presentationDate)
		let drawsObservation = WidgetLayoutContract.drawsSourceObservation(entry.kind, family: family)
		// Medium rhythm has no line to spare for the legend in its body.
		let showsHeatLegend = entry.kind == .rhythm && family == .systemMedium
			&& entry.surfaceModel.scope?.rhythm.available == true
		VStack(alignment: .leading, spacing: 0) {
			WidgetHeader(
				kind: entry.kind, presentation: header, showsHeatLegend: showsHeatLegend,
				failureAccessibilityNode: failureSemantics?.accessibilityNodes[0],
				failureGeometryRole: failureSemantics == nil ? nil : .header
			)
			content.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
				.widgetFailureGeometry(failureSemantics == nil ? nil : .body)
			if let quotaFooter {
				QuotaFooter(presentation: quotaFooter, family: family)
			} else if entry.kind == .clientComparison, family == .systemExtraLarge, failureSemantics == nil {
				ClientComparisonFooter(model: entry.surfaceModel)
			} else {
				footer(period: header.footerPeriod, observation: drawsObservation ? nil : observed)
					.widgetUsageGeometry(.usageFooter)
				if drawsObservation, let observed {
					Text(observed)
						.font(.system(size: 11))
						.foregroundStyle(.secondary)
						.lineLimit(1)
						.widgetUsageGeometry(.sourceObservation, text: observed)
				}
				// Small and medium have no line to spare for the count. Their
				// readings speak it instead.
				if family == .systemLarge,
					let note = WidgetReconciliationCopy.compact(WidgetReconciliationCounts(entry.surfaceModel.usageReconciliation)) {
					Text(note)
						.font(.system(size: 11))
						.foregroundStyle(.secondary)
						.fixedSize(horizontal: false, vertical: true)
						.frame(maxWidth: .infinity, alignment: .leading)
						.preference(key: WidgetReconciliationPreferenceKey.self, value: [.footnote(note)])
						.widgetUsageGeometry(.reconciliationFootnote, text: note)
				}
			}
		}
		.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
		.coordinateSpace(name: "WidgetFailureFrame")
	}

	private func footer(period: String?, observation: String?) -> some View {
		// The body of an idle card says so. Magnitude states the price qualifier
		// beside its amounts: small and large next to the headline, medium in the
		// axis row.
		let drawn = qualifiers.filter { !$0.isIdle && !(entry.kind == .magnitude && $0.isPricing) }
		let isSmallUsage = family == .systemSmall && entry.kind != .quota && entry.kind != .clientComparison
		return WidgetFooter(
			entry: entry, qualifiers: qualifiers, drawnQualifiers: drawn, observation: observation,
			fixedText: fixedFooterText, lineLimit: entry.kind == .quota && family == .systemSmall ? 2 : 1,
			period: period, isSmallUsage: isSmallUsage,
			failureAccessibilityNode: failureSemantics?.accessibilityNodes[2],
			failureGeometryRole: failureSemantics == nil ? nil : .footer
		)
	}
}

private struct WidgetHeader: View {
	let kind: AgentDeckWidgetKind
	let presentation: WidgetHeaderPresentation
	var showsHeatLegend = false
	var failureAccessibilityNode: WidgetFailureAccessibilityNode? = nil
	var failureGeometryRole: WidgetFailureAccessibilityRole? = nil

	var body: some View {
		Group {
			if showsHeatLegend {
				// Without room for its two words the legend keeps the swatches.
				ViewThatFits(in: .horizontal) {
					row(legend: HeatLegend(style: .header))
					row(legend: HeatLegend(style: .swatches))
				}
			} else {
				row(legend: nil)
			}
		}
		.padding(.bottom, 3)
		.widgetAccessibility(failureAccessibilityNode?.descriptor ?? presentation.accessibility)
		.preference(
			key: WidgetFailureAccessibilityPreferenceKey.self,
			value: failureAccessibilityNode.map { [$0] } ?? []
		)
		.widgetFailureGeometry(failureGeometryRole)
	}

	private func row(legend: HeatLegend?) -> some View {
		// A small card names its client here. The longest name fits only with
		// the prototype's gaps of 4 and icon box of 12.
		let namesClient = presentation.footerPeriod != nil
		return HStack(spacing: namesClient ? 0 : 5) {
			Image(systemName: icon)
				.font(.system(size: 11, weight: .semibold))
				.foregroundStyle(WidgetPalette.accent)
				.frame(width: namesClient ? 12 : nil)
				.padding(.trailing, namesClient ? 4 : 0)
				.accessibilityHidden(true)
			Text(presentation.title)
				.quotaFont(11, weight: .semibold, id: kind == .quota ? "header.title" : nil)
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.layoutPriority(kind == .quota ? 0 : 1)
			if let legend { legend.padding(.leading, 3) }
			Spacer(minLength: 4)
			Text(presentation.scope)
				.quotaFont(11, weight: namesClient ? .semibold : .regular, id: kind == .quota ? "header.scope" : nil)
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.widgetUsageGeometry(.headerScope, text: presentation.scope)
		}
	}

	private var icon: String {
		switch kind {
		case .magnitude: "chart.bar.fill"
		case .composition: "chart.pie.fill"
		case .trust: "checkmark.shield.fill"
		case .rhythm: "clock.arrow.circlepath"
		case .quota: "gauge.with.dots.needle.67percent"
		case .clientComparison: "scalemass"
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
	WidgetShare(percent: value).text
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

struct WidgetQuotaFooterPresentation {
	let reading: String
	let notes: String
	let warning: String?
	let isContext: Bool

	init(model: WidgetSurfaceModel, family: WidgetFamily, bundle: Bundle? = nil, locale: Locale = .current) {
		let slots = model.presentedQuotaClients(family: family)
		let time = model.quotaFooterReadingTime(family: family)
		let oldest = slots.count > 1
		let description = time.observedAt.flatMap {
			WidgetCopy.quotaReadTime($0, now: model.now, oldest: oldest, bundle: bundle, locale: locale)
		}
		let context = model.quotaFooterStatus(family: family)
		isContext = context != nil && !oldest
		let fallback = isContext ? context?.detailKey ?? context?.titleKey : nil
		let key = time.hasUnknownTime ? "Read time unknown" : fallback ?? "No quota data"
		reading = description ?? WidgetCopy.text(key, bundle: bundle)
		var notes = [String]()
		if time.hasUnknownTime && description != nil { notes.append(WidgetCopy.text("Read time unknown", bundle: bundle)) }
		if family == .systemSmall || family == .systemMedium {
			if slots.contains(where: { !$0.windows.isEmpty && $0.record?.stale == true }) {
				notes.append(WidgetCopy.text("Stale", bundle: bundle))
			}
			if slots.contains(where: { !$0.windows.isEmpty && $0.record?.failure != nil }) {
				notes.append(WidgetCopy.text("Partial data", bundle: bundle))
			}
		}
		self.notes = notes.joined(separator: " · ")
		warning = family == .systemExtraLarge && model.entry.quotaSelection.containsUnrecognizedChoice
			? WidgetCopy.text("An unrecognized saved client choice was skipped", bundle: bundle) : nil
	}

	var accessibility: WidgetAccessibilityDescriptor {
		WidgetAccessibility.metric(label: reading, values: [notes, warning])
	}
}

private struct QuotaFooter: View {
	let presentation: WidgetQuotaFooterPresentation
	let family: WidgetFamily

	var body: some View {
		Group {
			if family == .systemExtraLarge {
				// A different state in one column must not change the height
				// available to the other two.
				VStack(alignment: .leading, spacing: 1) {
					line.frame(height: QuotaWidgetFit.lineHeight(11))
					Text(presentation.warning ?? "").frame(height: QuotaWidgetFit.lineHeight(11))
				}
				.lineLimit(1)
			} else {
				ViewThatFits(in: .horizontal) {
					line
					VStack(alignment: .leading, spacing: 1) {
						reading
						if !presentation.notes.isEmpty { Text(presentation.notes) }
					}
					.fixedSize(horizontal: false, vertical: true)
				}
			}
		}
		.quotaFont(11, id: "footer")
		.foregroundStyle(.secondary)
		.frame(maxWidth: .infinity, alignment: .leading)
		.padding(.top, 3)
		.background {
			GeometryReader { proxy in
				Color.clear.preference(key: QuotaWidgetGeometryPreferenceKey.self, value: ["footer": proxy.frame(in: .global)])
			}
		}
		.widgetAccessibility(presentation.accessibility)
	}

	private var line: some View {
		HStack(spacing: 4) {
			reading.fixedSize(horizontal: true, vertical: false)
			Spacer(minLength: 0)
			if !presentation.notes.isEmpty {
				Text(presentation.notes).fixedSize(horizontal: true, vertical: false)
			}
		}
	}

	private var reading: some View {
		Text(presentation.reading)
			.background {
				if presentation.isContext {
					GeometryReader { proxy in
						Color.clear.preference(key: QuotaWidgetGeometryPreferenceKey.self, value: ["contextFooter": proxy.frame(in: .global)])
					}
				}
			}
	}
}

private struct QuotaWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	let model: WidgetSurfaceModel
	let family: WidgetFamily

	var body: some View {
		let slots = model.presentedQuotaClients(family: family)
		let contents = slots.map(content)
		GeometryReader { area in
			switch family {
			case .systemSmall:
				if let slot = slots.first, let data = contents.first {
					smallBlock(slot, data: data)
						.background(quotaGeometry("content.\(slot.id)"))
						.frame(width: area.size.width, height: area.size.height, alignment: .center)
						.background(quotaGeometry("slot.\(slot.id)"))
				}
			case .systemExtraLarge:
				let plan = QuotaWidgetFit.plan(contents, size: area.size, family: family)
				HStack(alignment: .top, spacing: QuotaWidgetFit.blockSpacing) {
					ForEach(Array(slots.enumerated()), id: \.element.id) { index, slot in
						tinted(slot, data: contents[index], metrics: plan.blocks[index],
							width: plan.width, height: area.size.height, fits: plan.fits[index])
							.background(quotaGeometry("slot.\(slot.id)"))
							.accessibilitySortPriority(Double(slots.count - index))
					}
				}
			default:
				let plan = QuotaWidgetFit.plan(contents, size: area.size, family: family)
				VStack(alignment: .leading, spacing: QuotaWidgetFit.blockSpacing) {
					ForEach(Array(slots.enumerated()), id: \.element.id) { index, slot in
						let fits = plan.fits[index]
						let limit = max(0, area.size.height - QuotaWidgetFit.blockSpacing * CGFloat(slots.count - 1)) / CGFloat(slots.count)
						Group {
							if family == .systemLarge {
								tinted(slot, data: contents[index], metrics: plan.blocks[index],
									width: plan.width, height: fits ? nil : limit, fits: fits)
							} else {
								block(slot, data: contents[index], metrics: plan.blocks[index], width: plan.width, columnHeight: nil)
									.quotaCapacity(visible: !fits, height: limit)
							}
						}
						.background(quotaGeometry("slot.\(slot.id)"))
						.accessibilitySortPriority(Double(slots.count - index))
					}
				}
				.frame(width: area.size.width, height: area.size.height, alignment: .center)
			}
		}
		.accessibilityElement(children: .contain)
		.background(quotaGeometry("body"))
		.coordinateSpace(name: "quota-large-body")
	}

	private func content(_ slot: PresentedQuotaClient) -> QuotaBlockContent {
		let titled = family == .systemLarge || family == .systemExtraLarge
		let windows = model.quotaWindows(for: slot, family: family).map { window in
			let span = switch window.windowMinutes {
			case 300: WidgetCopy.text("5-hour")
			case 10080: WidgetCopy.text("7-day")
			default: quotaWindowSpan(window)
			}
			return QuotaWindowReadout(
				window: window, name: quotaWindowName(window, among: slot.windows), span: span,
				reset: quotaResetLabel(window, now: model.now), resetSentence: quotaResetSentence(window, now: model.now)
			)
		}
		var notes = [String]()
		if titled && !windows.isEmpty {
			let time = model.quotaReadingTime(for: slot, family: family)
			if let stamp = time.observedAt, let read = WidgetCopy.quotaReadTime(stamp, now: model.now) { notes.append(read) }
			if time.hasUnknownTime { notes.append(WidgetCopy.text("Read time unknown")) }
			if slot.record?.stale == true { notes.append(WidgetCopy.text("Stale")) }
			if slot.record?.failure != nil { notes.append(WidgetCopy.text("Partial data")) }
		}
		if family != .systemMedium && model.quotaNeedsAttribution(slot) {
			notes.append(WidgetCopy.text("Quota owner unclear"))
		}
		let login = model.quotaLogin(slot, family: family)
		return QuotaBlockContent(
			windows: windows, groups: QuotaWindowGroup.groups(windows, client: slot.client),
			title: titled ? slot.displayName() : nil, plan: model.quotaPlan(slot, family: family)?.name,
			notes: notes.isEmpty ? nil : notes.joined(separator: " · "),
			reason: slot.status.map { WidgetCopy.text($0.titleKey) },
			detail: slot.status?.detailKey.map { WidgetCopy.text($0) },
			login: login.map { WidgetCopy.format("Signed in %@", value: $0.email) },
			loginNotice: login?.associationUnconfirmed == true ? WidgetCopy.text("Sign-in link unverified") : nil,
			spokenLogin: login.map { WidgetCopy.spokenLogin($0) }
		)
	}

	private func tinted(
		_ slot: PresentedQuotaClient, data: QuotaBlockContent, metrics: QuotaBlockMetrics,
		width: CGFloat, height: CGFloat?, fits: Bool
	) -> some View {
		let tone = switch slot.client {
		case .codex: WidgetPalette.accent
		case .claude: WidgetPalette.usageModel(1, colorScheme)
		case .antigravity: WidgetPalette.usageModel(2, colorScheme)
		default: Color.secondary
		}
		let columnHeight = height.map { max(0, $0 - QuotaWidgetFit.blockInsets.top - QuotaWidgetFit.blockInsets.bottom) }
		return block(slot, data: data, metrics: metrics, width: QuotaWidgetFit.contentWidth(width, family: family),
			columnHeight: family == .systemExtraLarge ? columnHeight : nil)
			.quotaCapacity(visible: !fits, height: columnHeight ?? 0)
			.padding(.leading, QuotaWidgetFit.ruleWidth + QuotaWidgetFit.blockInsets.leading)
			.padding(.trailing, QuotaWidgetFit.blockInsets.trailing)
			.padding(.top, QuotaWidgetFit.blockInsets.top)
			.padding(.bottom, QuotaWidgetFit.blockInsets.bottom)
			.frame(width: width, height: height, alignment: .topLeading)
			.background {
				HStack(spacing: 0) {
					tone.frame(width: QuotaWidgetFit.ruleWidth)
					tone.opacity(0.07)
				}
				.clipShape(RoundedRectangle(cornerRadius: 6))
			}
			.background(quotaGeometry("block.\(slot.id)"))
	}

	private func block(
		_ slot: PresentedQuotaClient, data: QuotaBlockContent, metrics: QuotaBlockMetrics,
		width: CGFloat, columnHeight: CGFloat?
	) -> some View {
		VStack(alignment: .leading, spacing: QuotaWidgetFit.sectionSpacing) {
			if let title = data.title {
				titleLine(title, plan: data.plan, inline: metrics.inlinePlan, id: slot.id)
			}
			if let notes = data.notes {
				Text(notes).quotaFont(11, id: "notes.\(slot.id)").foregroundStyle(.secondary)
					.fixedSize(horizontal: false, vertical: true)
					.background(quotaGeometry("notes.\(slot.id)"))
			}
			if let reason = data.reason { status(reason, detail: data.detail, id: slot.id) }
			else { windowRows(data, metrics: metrics, id: slot.id, width: width) }
			if columnHeight != nil { Spacer(minLength: 0) }
			if let login = data.login {
				loginLine(login, notice: data.loginNotice, inline: metrics.inlineLoginNotice, id: slot.id)
					.widgetAccessibility(WidgetAccessibility.metric(label: data.spokenLogin ?? login, values: []))
			}
		}
		.frame(width: width, height: columnHeight, alignment: .topLeading)
		.background(quotaGeometry("content.\(slot.id)"))
		.quotaBlockAccessibility(accessibility(slot, data: data), id: slot.id)
		.preference(key: QuotaShownWindowsPreferenceKey.self, value: [slot.id: data.windows.map(\.id)])
		.transformPreference(QuotaLayoutPreferenceKey.self) { $0.styles[slot.id] = metrics.style }
	}

	private func titleLine(_ title: String, plan: String?, inline: Bool, id: String) -> some View {
		let layout = inline ? AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 4))
			: AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
		return layout {
			Text(title).quotaFont(12, weight: .semibold, id: "title.\(id)").fixedSize(horizontal: false, vertical: true)
				.accessibilityHidden(true)
			if let plan {
				Text(verbatim: plan).quotaFont(11, id: "plan.\(id)").foregroundStyle(.secondary)
					.lineLimit(1).truncationMode(.tail).layoutPriority(-1)
					.background(quotaGeometry("plan.\(id)"))
			}
		}
		.background(quotaGeometry("title.\(id)"))
	}

	private func status(_ reason: String, detail: String?, id: String) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			Text(reason).quotaFont(12, weight: .semibold, id: "reason.\(id)")
			if let detail { Text(detail).quotaFont(11, id: "detail.\(id)") }
		}
		.foregroundStyle(.secondary)
		.fixedSize(horizontal: false, vertical: true)
		.background(quotaGeometry("status.\(id)"))
	}

	private func loginLine(_ login: String, notice: String?, inline: Bool, id: String) -> some View {
		let layout = inline ? AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 6))
			: AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
		return VStack(alignment: .leading, spacing: 0) {
			Divider()
			layout {
				Text(login).lineLimit(1).truncationMode(.middle)
				if let notice {
					Text(notice).fixedSize(horizontal: inline, vertical: true)
				}
			}
			.quotaFont(11, id: "login.\(id)").foregroundStyle(.secondary)
			.background(quotaGeometry("login.\(id)"))
		}
		.background(quotaGeometry("loginGroup.\(id)"))
	}

	private func accessibility(_ slot: PresentedQuotaClient, data: QuotaBlockContent) -> WidgetAccessibilityDescriptor {
		let windows = data.windows.map { window -> String? in
			let row = window.accessibility()
			return "\(row.label), \(row.value)"
		}
		return WidgetAccessibility.metric(label: slot.displayName(), values: [
			data.plan, data.reason, data.detail,
		] + windows + [
			data.notes, data.spokenLogin,
		])
	}

	@ViewBuilder
	private func windowRows(_ data: QuotaBlockContent, metrics: QuotaBlockMetrics, id: String, width: CGFloat) -> some View {
		let style = metrics.style
		if style.groupsWindows {
			VStack(alignment: .leading, spacing: style.spacing) {
				ForEach(data.groups) { group in
					VStack(alignment: .leading, spacing: 1) {
						if let pool = group.pool {
							Text(pool).quotaFont(11, weight: .semibold, id: "pool.\(id).\(group.id)")
								.frame(height: style.poolTitleHeight, alignment: .leading)
									.accessibilityHidden(true)
								.background(quotaGeometry("pool.\(id).\(group.id)"))
						}
						if style == .paired && group.pool != nil {
							HStack(spacing: 6) {
								ForEach(group.windows) { window in
									row(window, style: .paired, grouped: true, id: id, width: (width - 6) / 2)
										.frame(maxWidth: .infinity)
								}
							}
						} else {
							VStack(alignment: .leading, spacing: 2) {
								ForEach(group.windows) { window in
									row(window, style: style, grouped: group.pool != nil, id: id, width: width)
								}
							}
						}
					}
				}
			}
		} else {
			VStack(alignment: .leading, spacing: style.spacing) {
				ForEach(data.windows) { window in
					if style == .headline {
						headlineRow(window, size: metrics.headline, id: id)
					} else {
						row(window, style: style, grouped: false, id: id, width: width)
					}
				}
			}
		}
	}

	private func headlineRow(_ window: QuotaWindowReadout, size: CGFloat, id: String) -> some View {
		let key = "\(id).\(window.id)"
		return VStack(alignment: .leading, spacing: 4) {
			HStack(alignment: .lastTextBaseline, spacing: 6) {
				VStack(alignment: .leading, spacing: 0) {
					windowLabel(window.name, font: 12, key: key)
					resetLabel(window.resetSentence, key: key)
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				readout(window, font: size, key: key)
			}
			.frame(height: QuotaWidgetFit.lineHeight(size), alignment: .bottom)
			bar(window, height: 8, key: key)
		}
		.background(quotaGeometry("row.\(key)"))
		.quotaWindowAccessibility(window.accessibility(), id: key)
	}

	@ViewBuilder
	private func row(_ window: QuotaWindowReadout, style: QuotaRowStyle, grouped: Bool, id: String, width: CGFloat) -> some View {
		let key = "\(id).\(window.id)"
		let title = grouped ? window.span : window.name
		let name = windowLabel(title, font: style.font, key: key)
		let percent = readout(window, font: style.percentageFont, key: key)
		let track = bar(window, height: style.bar, key: key)
		let fullSentence = style == .row || style == .comfortable
		let neededForSentence = QuotaWidgetFit.measureWidth(title, font: style.font)
			+ QuotaWidgetFit.measureWidth(window.resetSentence, font: 11)
			+ QuotaWidgetFit.measureWidth(window.share.text, font: style.percentageFont, weight: .semibold)
			+ (window.share.roundsToZero ? 36 : 0) + 12
		let reset = resetLabel(fullSentence && neededForSentence <= width ? window.resetSentence : window.reset, key: key)
		Group {
			if style.singleLine {
				HStack(spacing: 4) {
					name.frame(width: max(0, min(width * 0.43, QuotaWidgetFit.measureWidth(title, font: style.font))), alignment: .leading)
					track
					reset
					percent
				}
			} else {
				VStack(alignment: .leading, spacing: style == .paired || style == .compact ? 0 : 1) {
					HStack(alignment: .firstTextBaseline, spacing: 4) {
						name.frame(maxWidth: .infinity, alignment: .leading)
						if style != .vertical { reset }
						percent
					}
					track
					if style == .vertical { reset }
				}
			}
		}
		.frame(height: style.rowHeight)
		.background(quotaGeometry("row.\(key)"))
		.quotaWindowAccessibility(window.accessibility(), id: key)
	}

	private func windowLabel(_ text: String, font: CGFloat, key: String) -> some View {
		Text(verbatim: text).quotaFont(font, id: "name.\(key)").foregroundStyle(.primary)
			.lineLimit(1).truncationMode(.tail)
			.background(quotaGeometry("name.\(key)"))
	}

	private func readout(_ window: QuotaWindowReadout, font: CGFloat, key: String) -> some View {
		ShareReadout(share: window.share, markerFontID: "marker.\(key)")
			.quotaFont(font, weight: .semibold, id: "percent.\(key)")
			.foregroundStyle(WidgetPalette.quotaDigits(QuotaTone(usedPercent: window.window.usedPercent), colorScheme))
			.background(quotaGeometry("percent.\(key)"))
	}

	private func bar(_ window: QuotaWindowReadout, height: CGFloat, key: String) -> some View {
		ShareTrack(
			share: window.share, tone: WidgetPalette.quotaFill(QuotaTone(usedPercent: window.window.usedPercent), colorScheme), markInset: 7
		)
			.frame(height: height)
			.background(quotaGeometry("bar.\(key)"))
	}

	private func resetLabel(_ text: String, key: String) -> some View {
		Text(text).quotaFont(11, id: "reset.\(key)").foregroundStyle(.secondary)
			.monospacedDigit().lineLimit(1).fixedSize(horizontal: true, vertical: false)
			.background(quotaGeometry("reset.\(key)"))
	}

	private func smallBlock(_ slot: PresentedQuotaClient, data: QuotaBlockContent) -> some View {
		VStack(alignment: .leading, spacing: 2) {
			if let reason = data.reason {
				if slot.unrecognizedChoice {
					Text(slot.displayName()).font(.system(size: 12, weight: .semibold)).accessibilityHidden(true)
				}
				status(reason, detail: data.detail, id: slot.id)
			} else if let window = data.windows.first {
				let key = "\(slot.id).\(window.id)"
				let compact = data.login != nil || data.notes != nil
				VStack(alignment: .leading, spacing: 2) {
					windowLabel(window.name, font: 11, key: key)
					HStack(alignment: .firstTextBaseline, spacing: 4) {
						readout(window, font: compact ? 26 : 32, key: key)
						if compact {
							Spacer(minLength: 0)
							resetLabel(window.reset, key: key)
						}
					}
					bar(window, height: 7, key: key)
					if !compact { resetLabel(window.resetSentence, key: key) }
				}
				.quotaWindowAccessibility(window.accessibility(), id: key)
			}
			if let notes = data.notes {
				Text(notes).font(.system(size: 11)).foregroundStyle(.secondary)
					.fixedSize(horizontal: false, vertical: true)
					.background(quotaGeometry("attribution.\(slot.id)"))
			}
			if let login = data.login {
				loginLine(login, notice: data.loginNotice, inline: false, id: slot.id)
					.widgetAccessibility(WidgetAccessibility.metric(label: data.spokenLogin ?? login, values: []))
			}
		}
		.frame(maxWidth: .infinity, alignment: .leading)
		.quotaBlockAccessibility(accessibility(slot, data: data), id: slot.id)
		.preference(key: QuotaShownWindowsPreferenceKey.self, value: [slot.id: data.windows.map(\.id)])
	}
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

private extension View {
	@ViewBuilder func quotaCapacity(visible: Bool, height: CGFloat) -> some View {
		if visible {
			let warning = WidgetCopy.text("Quota windows exceed available space")
			self.frame(height: height, alignment: .topLeading).clipped()
				.overlay(alignment: .bottom) {
					Text(warning).font(.system(size: 11)).fixedSize(horizontal: false, vertical: true)
						.padding(2).frame(maxWidth: .infinity).background(.regularMaterial)
						.background(quotaGeometry("capacity"))
				}
				.accessibilityHint(Text(warning))
		} else {
			self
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

/// When a window's countdown ends and its row says that it resets now.
func quotaResetDate(_ window: AppGroupQuotaWindow) -> Date? {
	guard window.resetsAtReason != .notReported else { return nil }
	return window.resetsAt.flatMap(WidgetTimelinePolicy.date)
}

private func quotaResetText(_ window: AppGroupQuotaWindow, now: Date, compact: Bool, bundle: Bundle?) -> String {
	guard let resetsAt = window.resetsAt, let reset = quotaResetDate(window) else {
		return compact ? "—" : WidgetCopy.text("Reset not reported", bundle: bundle)
	}
	if reset <= now { return WidgetCopy.text(compact ? "now" : "resetting now", bundle: bundle) }
	guard let eta = quotaResetETA(resetsAt, now: now) else { return "—" }
	return compact ? eta : WidgetCopy.format("resets in %@", value: eta, bundle: bundle)
}

/// The menu-bar card's name for this window, told apart from the client's
/// other windows in the same order the card lists them.
private func quotaWindowSpan(_ window: AppGroupQuotaWindow, bundle: Bundle? = nil) -> String {
	guard let span = QuotaWindowSpan(minutes: window.windowMinutes) else { return WidgetCopy.text("Quota window", bundle: bundle) }
	return String(format: WidgetCopy.text(span.key, bundle: bundle), span.count)
}

func quotaWindowName(_ window: AppGroupQuotaWindow, among windows: [AppGroupQuotaWindow], bundle: Bundle? = nil) -> String {
	let span: (AppGroupQuotaWindow) -> String = { quotaWindowSpan($0, bundle: bundle) }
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

/// A complete name, percentage and reset for each separately accessible row.
struct QuotaWindowAccessibilityPreferenceKey: PreferenceKey {
	static let defaultValue = [String: WidgetAccessibilityDescriptor]()
	static func reduce(value: inout [String: WidgetAccessibilityDescriptor], nextValue: () -> [String: WidgetAccessibilityDescriptor]) {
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
		accessibilityElement(children: .contain)
			.accessibilityLabel(Text(verbatim: descriptor.label))
			.preference(key: QuotaBlockAccessibilityPreferenceKey.self, value: [.init(id: id, descriptor: descriptor)])
	}

	func quotaWindowAccessibility(_ descriptor: WidgetAccessibilityDescriptor, id: String) -> some View {
		widgetAccessibility(descriptor).preference(key: QuotaWindowAccessibilityPreferenceKey.self, value: [id: descriptor])
	}
}

struct QuotaWidgetGeometryPreferenceKey: PreferenceKey {
	static let defaultValue = [String: CGRect]()
	static func reduce(value: inout [String: CGRect], nextValue: () -> [String: CGRect]) {
		value.merge(nextValue(), uniquingKeysWith: { _, new in new })
	}
}

struct QuotaLayoutMeasurements: Equatable {
	var styles = [String: QuotaRowStyle]()
	var pointSizes = [String: CGFloat]()
}

struct QuotaLayoutPreferenceKey: PreferenceKey {
	static let defaultValue = QuotaLayoutMeasurements()

	static func reduce(value: inout QuotaLayoutMeasurements, nextValue: () -> QuotaLayoutMeasurements) {
		let next = nextValue()
		value.styles.merge(next.styles, uniquingKeysWith: { _, new in new })
		value.pointSizes.merge(next.pointSizes, uniquingKeysWith: { _, new in new })
	}
}

private extension View {
	func quotaFont(_ size: CGFloat, weight: Font.Weight = .regular, id: String?) -> some View {
		font(.system(size: size, weight: weight))
			.transformPreference(QuotaLayoutPreferenceKey.self) { measurements in
				if let id { measurements.pointSizes[id] = size }
			}
	}
}

private struct WidgetFooter: View {
	@Environment(\.colorScheme) private var colorScheme
	let entry: AgentDeckWidgetEntry
	/// Everything the footer speaks. `drawnQualifiers` leaves out what another
	/// row of the card already shows.
	let qualifiers: [WidgetQualifier]
	let drawnQualifiers: [WidgetQualifier]
	var observation: String? = nil
	var fixedText: String? = nil
	var lineLimit = 1
	var period: String? = nil
	/// The four small usage cards have one line and a short form for it.
	var isSmallUsage = false
	var failureAccessibilityNode: WidgetFailureAccessibilityNode? = nil
	var failureGeometryRole: WidgetFailureAccessibilityRole? = nil

	var body: some View {
		let presentation = footerText(drawnQualifiers)
		Group {
			if entry.kind == .quota {
				footerLine(presentation, updateText: presentation.updateText)
					.font(.system(size: 11))
					.lineLimit(lineLimit)
			} else if isSmallUsage, fixedText == nil {
				smallLine
			} else {
				let compact = footerText(drawnQualifiers, style: .abbreviated)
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
		.padding(.top, 3)
		.background {
			if entry.kind == .quota {
				GeometryReader { proxy in
					Color.clear.preference(key: QuotaWidgetGeometryPreferenceKey.self, value: ["footer": proxy.frame(in: .global)])
				}
			}
		}
		.widgetAccessibility(
			failureAccessibilityNode?.descriptor
				?? WidgetAccessibility.footer(footerText(qualifiers), period: period, observation: observation),
			role: .footer
		)
		.preference(
			key: WidgetFailureAccessibilityPreferenceKey.self,
			value: failureAccessibilityNode.map { [$0] } ?? []
		)
		.widgetFailureGeometry(failureGeometryRole)
	}

	private var smallLine: some View {
		let small = WidgetSmallFooterPresentation(
			qualifiers: qualifiers, period: period == nil ? nil : entry.surfaceModel.shownPeriod,
			relativeTime: relativeTime(style: .abbreviated)
		)
		return HStack(spacing: 0) {
			Text(small.updateText)
				.foregroundStyle(small.isOld ? WidgetPalette.usageWarning(colorScheme) : .secondary)
				.widgetUsageGeometry(.smallText(.footerUpdate), text: small.updateText)
			if let partialText = small.partialText {
				Text(partialText)
					.foregroundStyle(.secondary)
					.layoutPriority(1)
					.widgetUsageGeometry(.smallText(.footerPartial), text: partialText)
			}
		}
		.font(.system(size: 11))
		.lineLimit(1)
		.frame(maxWidth: .infinity, alignment: .leading)
	}

	private func footerText(
		_ qualifiers: [WidgetQualifier], style: RelativeDateTimeFormatter.UnitsStyle = .full
	) -> WidgetFooterPresentation {
		WidgetFooterPresentation(
			qualifiers: qualifiers, relativeTime: relativeTime(style: style),
			unavailableText: fixedText ?? (entry.kind == .quota ? WidgetCopy.text("Unavailable") : nil)
		)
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
		let source = entry.kind == .quota ? nil : entry.snapshot?.generatedAt
		guard let generatedAt = source,
			let generated = WidgetTimelinePolicy.date(generatedAt),
			entry.presentationDate.timeIntervalSince(generated) >= WidgetUsageAge.timedAfter
		else {
			return nil
		}
		let formatter = RelativeDateTimeFormatter()
		formatter.unitsStyle = style
		return formatter.localizedString(for: generated, relativeTo: entry.presentationDate)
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
		if case let .usageCount(count) = row {
			return "\(WidgetCopy.text("Sessions", bundle: bundle)) · \(WidgetFormat.sessionCount(count, locale: locale))"
		}
		guard case let .value(scope, count, unknownCount, retainedAt) = row else {
			return WidgetCopy.text("Session scope unavailable", bundle: bundle)
		}
		let unknown = unknownCount.map { WidgetFormat.sessionCount($0, locale: locale) } ?? "—"
		let figures = "\(scopeShort(scope, bundle: bundle)) \(WidgetFormat.sessionCount(count, locale: locale)) \(WidgetCopy.text(count == 1 ? "session" : "sessions", bundle: bundle)) · \(WidgetCopy.text("Unknown", bundle: bundle)) \(unknown)"
		guard let age = retainedAge(retainedAt, now: now, locale: locale, bundle: bundle) else { return figures }
		return "\(figures) · \(age)"
	}

	/// The forms a small card has one line for, longest first. The count is never
	/// cut: the unknown count goes first, and only the description says it. A
	/// retained count shows its own age instead, and in Chinese drops its noun
	/// last. English has no noun here.
	static func short(
		_ row: WidgetSessionScopeRow, now: Date = Date(), locale: Locale = .current, bundle: Bundle? = nil
	) -> [String] {
		switch row {
		case .unavailable:
			return [WidgetCopy.text("Sessions unavailable", bundle: bundle)]
		case .usageCount:
			return [visible(row, now: now, locale: locale, bundle: bundle)]
		case let .value(scope, count, unknownCount, retainedAt):
			let name = scopeShort(scope, bundle: bundle)
			let number = WidgetFormat.sessionCount(count, locale: locale)
			let lead = WidgetCopy.format("Short session count", [name, number], bundle: bundle)
			if let retainedAt {
				let age = relativeAge(retainedAt, now: now, style: .abbreviated, locale: locale)
				let figures = "\(name) \(number)"
				let heads = lead == figures ? [lead] : [lead, figures]
				return heads.flatMap { ["\($0) · \(age)", "\($0)·\(age)"] }
			}
			let unknown = "\(WidgetCopy.text("Unknown", bundle: bundle)) \(unknownCount.map { WidgetFormat.sessionCount($0, locale: locale) } ?? "—")"
			return ["\(lead) · \(unknown)", "\(lead)·\(unknown)", lead]
		}
	}

	static func accessibility(
		_ row: WidgetSessionScopeRow, period: WidgetPeriod, now: Date = Date(), locale: Locale = .current, bundle: Bundle? = nil
	) -> WidgetAccessibilityDescriptor {
		if case let .usageCount(count) = row {
			return WidgetAccessibility.metric(label: WidgetCopy.text("Sessions", bundle: bundle), values: [
				WidgetFormat.fullCount(count, locale: locale), WidgetCopy.period(period, bundle: bundle),
			])
		}
		let label = WidgetCopy.text("Session scope", bundle: bundle)
		guard case let .value(scope, count, unknownCount, retainedAt) = row else {
			return WidgetAccessibility.metric(label: label, values: [WidgetCopy.text("Session scope unavailable", bundle: bundle)])
		}
		let unknown = unknownCount.map { WidgetFormat.fullCount($0, locale: locale) } ?? WidgetCopy.text("Data unavailable", bundle: bundle)
		return WidgetAccessibility.metric(label: label, values: [
			scopeFull(scope, bundle: bundle),
			"\(WidgetFormat.fullCount(count, locale: locale)) \(WidgetCopy.text(count == 1 ? "session" : "sessions", bundle: bundle))",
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
		let relative = relativeAge(retainedAt, now: now, style: .full, locale: locale)
		return WidgetCopy.format(isOld(retainedAt, now: now) ? "Last updated %@" : "Updated %@", value: relative, bundle: bundle)
	}

	static func isOld(_ retainedAt: Date?, now: Date) -> Bool {
		WidgetUsageAge(generatedAt: retainedAt, now: now) == .old
	}

	private static func relativeAge(
		_ retainedAt: Date, now: Date, style: RelativeDateTimeFormatter.UnitsStyle, locale: Locale
	) -> String {
		let formatter = RelativeDateTimeFormatter()
		formatter.unitsStyle = style
		formatter.locale = locale
		return formatter.localizedString(for: min(retainedAt, now), relativeTo: now)
	}
}

private struct SessionScopeLine: View {
	@Environment(\.colorScheme) private var colorScheme
	let row: WidgetSessionScopeRow
	let period: WidgetPeriod
	let now: Date
	var isSmall = false

	var body: some View {
		Group {
			if isSmall {
				// One child for each of the at most four forms.
				let texts = WidgetSessionScopeText.short(row, now: now)
				ViewThatFits(in: .horizontal) {
					smallText(texts, 0)
					smallText(texts, 1)
					smallText(texts, 2)
					smallText(texts, 3)
				}
			} else {
				Text(WidgetSessionScopeText.visible(row, now: now))
					.foregroundStyle(.secondary)
					.lineLimit(3)
					.fixedSize(horizontal: false, vertical: true)
			}
		}
		.font(.system(size: 11))
		.frame(maxWidth: .infinity, alignment: .leading)
		.widgetAccessibility(WidgetSessionScopeText.accessibility(row, period: period, now: now), role: .sessions)
	}

	private func smallText(_ texts: [String], _ index: Int) -> some View {
		let text = texts[min(index, texts.count - 1)]
		return Text(text)
			.foregroundStyle(isOld ? WidgetPalette.usageWarning(colorScheme) : .secondary)
			.lineLimit(1)
			.widgetUsageGeometry(.smallText(.sessions), text: text)
	}

	private var isOld: Bool {
		guard case let .value(_, _, _, retainedAt) = row else { return false }
		return WidgetSessionScopeText.isOld(retainedAt, now: now)
	}
}

private struct MagnitudeWidgetView: View {
	@Environment(\.colorScheme) private var colorScheme
	let model: WidgetSurfaceModel
	let family: WidgetFamily

	@ViewBuilder var body: some View {
		if model.surface == .placeholder {
			PlaceholderUsage(kind: .magnitude)
		} else if family == .systemMedium {
			medium
		} else if let selected = model.period {
			if family == .systemLarge {
				large(selected: selected)
			} else {
				small(selected: selected)
			}
		}
	}

	private var spokenReconciliation: String? { model.spokenReconciliation(family: family) }

	private func small(selected: DesktopUsagePeriodV1) -> some View {
		let trend = model.magnitudeTrend(family: .systemSmall)
		let reconciliation = spokenReconciliation
		let amount = WidgetMagnitudePrice(selected.totals, compact: true).amount
		let status = WidgetMagnitudePrice(selected.totals).qualifier.map { WidgetCopy.text($0.titleKey) }
		let hasEstimate = amount != "—"
		let usage = selected.totals.isIdle ? WidgetCopy.text(selected.totals.idleQualifier.titleKey)
			: "\(WidgetFormat.tokens(selected.totals.tokens)) · \(WidgetCopy.text("All usage"))"
		let accessibility = WidgetAccessibility.metric(
			label: WidgetCopy.period(WidgetPeriod(rawValue: selected.period) ?? .today),
			values: [cost(selected), status, WidgetAccessibility.volume(selected.totals), reconciliation]
		)
		return VStack(alignment: .leading, spacing: 0) {
			VStack(alignment: .leading, spacing: 0) {
				HStack(alignment: .firstTextBaseline, spacing: 6) {
					Text(amount)
						.font(.system(size: 28, weight: .semibold, design: .rounded))
						.foregroundStyle(WidgetPalette.usageAccent(colorScheme))
						.widgetUsageGeometry(.smallText(.amount), text: amount)
					if !hasEstimate, let status {
						Text(status)
							.font(.system(size: 11))
							.foregroundStyle(.secondary)
							.widgetUsageGeometry(.smallText(.amountStatus), text: status)
					}
				}
				.lineLimit(1)
				.frame(height: WidgetLayoutContract.smallHeadlineHeight)
				Text(usage)
					.font(.system(size: 11))
					.foregroundStyle(.secondary)
					.lineLimit(1)
					.widgetUsageGeometry(.smallText(.volume), text: usage)
					.padding(.top, 2)
			}
			.widgetAccessibility(accessibility, reconciliation: reconciliation)
			.preference(key: WidgetSpokenPreferenceKey.self, value: [.magnitude: accessibility])
			SessionScopeLine(row: model.sessionScopeRow, period: model.entry.period, now: model.now, isSmall: true)
			if trend.isDrawn {
				MiniBarChart(trend: trend)
					.frame(minHeight: 14)
					.widgetUsageGeometry(.usageTrendChart)
					.padding(.top, 4)
					.widgetAccessibility(WidgetAccessibility.trend(trend))
			}
		}
	}

	private var medium: some View {
		let trend = model.magnitudeTrend(family: .systemMedium)
		// The trend covers the longest column, and the status speaks of it.
		let month = model.statusTotals(family: .systemMedium)
		return VStack(alignment: .leading, spacing: 0) {
			PeriodColumns(periods: WidgetPeriod.allCases, style: .compared, model: model, reconciliation: spokenReconciliation)
			if trend.isDrawn {
				MiniBarChart(trend: trend)
					.widgetUsageGeometry(.usageTrendChart)
					.padding(.top, 5)
					.widgetAccessibility(WidgetAccessibility.trend(trend))
				// The footer speaks the status this hidden row shows.
				DateAxis(trend: trend, note: month?.statusKey.map { WidgetCopy.text($0) })
					.accessibilityHidden(true)
			} else if let key = month?.statusKey {
				Text(WidgetCopy.text(key))
					.font(.system(size: 11))
					.foregroundStyle(.secondary)
					.padding(.top, 6)
			}
		}
	}

	private func large(selected: DesktopUsagePeriodV1) -> some View {
		let trend = model.magnitudeTrend(family: .systemLarge)
		// Go names a peak day and a cache share of 0% for a period without tokens.
		let isEmpty = selected.totals.tokens == 0
		return VStack(alignment: .leading, spacing: 0) {
			WidgetMagnitudeLargeHeadline(
				totals: selected.totals, period: WidgetPeriod(rawValue: selected.period) ?? .thirtyDays
			)
			SessionScopeLine(row: model.sessionScopeRow, period: model.entry.period, now: model.now)
			PeriodColumns(periods: [.today, .sevenDays], style: .reference, model: model)
				.padding(.top, 8)
			if trend.isDrawn {
				AreaSeriesChart(trend: trend)
					.frame(
						minHeight: WidgetLayoutContract.areaChartHeight.lowerBound,
						idealHeight: WidgetLayoutContract.areaChartHeight.upperBound,
						maxHeight: WidgetLayoutContract.areaChartHeight.upperBound
					)
					.widgetUsageGeometry(.usageTrendChart)
					.padding(.top, 8)
					.widgetAccessibility(WidgetAccessibility.trend(trend))
				DateAxis(trend: trend)
					.accessibilityHidden(true)
			}
			// The chart takes its full height before any space is left over.
			Spacer(minLength: 7).layoutPriority(-1)
			StatChipRow(items: [
				StatItem(label: WidgetCopy.text("Avg / day"), spokenLabel: WidgetCopy.text("Average per day"), value: averageCost(selected)),
				StatItem(
					label: WidgetCopy.text("Peak"),
					note: isEmpty || selected.peak.date.isEmpty ? nil : WidgetFormat.date(selected.peak.date),
					value: cost(isEmpty ? selected.totals : selected.peak.totals)
				),
				StatItem(label: WidgetCopy.text("Cache hit"), value: isEmpty ? "—" : WidgetFormat.share(selected.cacheHitShare)),
			])
		}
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
	let totals: DesktopPresentationTotalsV1
	let period: WidgetPeriod
	var bundle: Bundle? = nil

	private var price: WidgetMagnitudePrice { WidgetMagnitudePrice(totals) }

	private var statusText: String? {
		totals.statusKey.map { WidgetCopy.text($0, bundle: bundle) }
	}

	var badgeText: String? {
		guard let statusText else { return nil }
		guard price.qualifier == .incompleteCost, price.unpricedComponents > 0 else { return statusText }
		return "\(statusText) · \(WidgetCopy.format("Badge unpriced items", [Int64(price.unpricedComponents)], bundle: bundle))"
	}

	var volume: String {
		"\(WidgetFormat.tokens(totals.tokens)) · \(WidgetCopy.text("All usage", bundle: bundle))"
	}

	var accessibility: WidgetAccessibilityDescriptor {
		WidgetAccessibility.metric(
			label: WidgetCopy.period(period, bundle: bundle),
			values: [price.amount, WidgetAccessibility.volume(totals, bundle: bundle), statusText]
		)
	}

	var body: some View {
		VStack(alignment: .leading, spacing: 0) {
			amountWithBadge
			Text(volume)
				.font(.system(size: 11))
				.foregroundStyle(.secondary)
				.padding(.top, 2)
		}
		.widgetAccessibility(accessibility)
	}

	/// 16 points: the chart below is this card's largest element.
	@ViewBuilder private var amountWithBadge: some View {
		let amount = Text(price.amount)
			.font(.system(size: 16, weight: .bold, design: .rounded))
			.foregroundStyle(WidgetPalette.usageAccent(colorScheme))
			.lineLimit(1)
			.frame(height: 18)
			.widgetUsageGeometry(.largeAmount, text: price.amount)
		if let badgeText {
			ViewThatFits(in: .horizontal) {
				HStack(alignment: .top, spacing: 8) {
					amount
					Spacer(minLength: 0)
					PricingFlag(text: badgeText)
				}
				VStack(alignment: .leading, spacing: 3) {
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
				// The observation line under the footer takes one line from the
				// list, and four models then close their gaps.
				ViewThatFits(in: .vertical) {
					modelList(period, metrics: .medium)
					modelList(period, spacing: 0, metrics: .tight)
				}
			case .systemLarge:
				large(period)
			default:
				small(period: period, top: top)
			}
		} else if model.isEmpty(family: family) {
			IdleUsage(title: model.idleText, reconciliation: spokenReconciliation)
		} else {
			PlaceholderUsage(kind: .composition)
		}
	}

	private var spokenReconciliation: String? { model.spokenReconciliation(family: family) }

	private func small(period: DesktopUsagePeriodV1, top: DesktopPresentationModelV1) -> some View {
		let topDisplay = model.modelDisplay(top)
		let share = model.modelShare(top, period: period)
		let label = model.topModelLabel(top)
		let support = WidgetAccessibility.modelVolume(top, of: period)
		let tone = WidgetPalette.usageModel(1, colorScheme)
		let reconciliation = spokenReconciliation
		let accessibility = WidgetAccessibility.topModel(period: period, top: top, display: topDisplay, share: share, reconciliation: reconciliation)
		return VStack(alignment: .leading, spacing: 0) {
			HStack(spacing: 0) {
				Text(label.lead)
					.layoutPriority(1)
					.widgetUsageGeometry(.smallText(.topModelLabel), text: label.lead)
				if let provider = label.provider {
					Text(provider)
						.truncationMode(.tail)
						.widgetUsageGeometry(.smallText(.topModelProvider), text: provider)
				}
			}
			.font(.system(size: 11, weight: .semibold))
			.foregroundStyle(.secondary)
			.lineLimit(1)
			Text(topDisplay.model)
				.font(.system(size: 13, weight: .semibold))
				.lineLimit(1)
				.truncationMode(.tail)
				.widgetUsageGeometry(.smallText(.topModel), text: topDisplay.model)
				.frame(height: 16)
				.padding(.top, 1)
			ShareReadout(share: share)
				.font(.system(size: 28, weight: .semibold, design: .rounded))
				.foregroundStyle(tone)
				.frame(height: WidgetLayoutContract.smallHeadlineHeight)
			ShareTrack(share: share, tone: tone)
				.frame(height: 6)
				.padding(.top, 3)
			Text(support)
				.font(.system(size: 11))
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.widgetUsageGeometry(.smallText(.volume), text: support)
				.padding(.top, 2)
		}
		.widgetAccessibility(accessibility, reconciliation: reconciliation)
		.preference(key: WidgetSpokenPreferenceKey.self, value: [.topModel: accessibility])
	}

	private func modelList(
		_ period: DesktopUsagePeriodV1, spacing: CGFloat = 3, metrics: ShareRowMetrics
	) -> some View {
		let models = Array(period.models.prefix(4))
		return VStack(alignment: .leading, spacing: spacing) {
			ForEach(Array(models.enumerated()), id: \.element.id) { index, item in
				ShareMetricRow(
					model: item, display: model.modelDisplay(item), share: model.modelShare(item, period: period),
					tone: WidgetPalette.usageModel(index, colorScheme), metrics: metrics,
					reconciliation: index == models.count - 1 ? spokenReconciliation : nil
				)
				.widgetUsageGeometry(.compositionModel(item.id))
			}
		}
	}

	private func large(_ period: DesktopUsagePeriodV1) -> some View {
		let components = TokenComponent.items(for: model) ?? []
		return VStack(alignment: .leading, spacing: 0) {
			Eyebrow(WidgetCopy.text("Models"))
			modelList(period, metrics: .large).padding(.top, 3)
			SectionDivider(
				title: WidgetCopy.text("Token mix"),
				trailing: components.contains { $0.id == "cache-write" && $0.value > 0 } ? WidgetCopy.text("cache write is billed") : nil,
				trailingColor: WidgetPalette.usageWarning(colorScheme)
			)
			TokenMix(items: components).padding(.top, 5)
			// The summary is the large surface's bottom anchor. Flexible space
			// belongs above it and collapses before any content is compressed.
			Spacer(minLength: 0)
			if model.entry.client == .all {
				ClientSubtotals(period: period.period, model: model)
			}
		}
	}
}

private struct TrustTierText: Identifiable {
	let id: String
	let text: String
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
		} else if model.surface == .placeholder {
			PlaceholderUsage(kind: .trust)
		} else if let notice {
			IdleUsage(title: notice)
		} else if let headline = model.trustHeadline {
			small(headline)
		}
	}

	private var headlineTone: Color { WidgetPalette.quality("determinable", colorScheme) }

	private var notice: String? { model.trustNoticeKey.map { WidgetCopy.text($0) } }

	/// When every tier reads its tokens the label row carries the unit, and the
	/// numbers below go without. The description keeps the unit on each.
	private func small(_ headline: WidgetTrustTier) -> some View {
		let readsTokens = headline.tokens != nil
		let label = WidgetCopy.text(readsTokens ? "Determinable tokens" : "Determinable")
		let tiers = model.trustTiers.filter { $0.quality != "determinable" }
			.map { TrustTierText(id: $0.quality, text: "\(quality($0.quality)) \($0.tokens ?? amountText($0))") }
		let line = tiers.map(\.text).joined(separator: " · ")
		return VStack(alignment: .leading, spacing: 0) {
			Eyebrow(label)
				.lineLimit(1)
				.widgetUsageGeometry(.smallText(.trustLabel), text: label)
			Group {
				if let tokens = headline.tokens {
					Text(tokens)
						.font(.system(size: 28, weight: .semibold, design: .rounded))
						.foregroundStyle(headlineTone)
						.lineLimit(1)
						.widgetUsageGeometry(.smallText(.trustReading), text: tokens)
				} else {
					headlineShare(headline, size: 28)
				}
			}
			.frame(height: WidgetLayoutContract.smallHeadlineHeight)
			ShareTrack(share: WidgetShare(headline.share), tone: headlineTone)
				.frame(height: 7)
				.padding(.top, 3)
			ViewThatFits(in: .horizontal) {
				Text(line)
					.lineLimit(1)
					.widgetUsageGeometry(.smallText(.trustTiers), text: line)
				VStack(alignment: .leading, spacing: 0) {
					ForEach(tiers) { tier in
						Text(tier.text)
							.lineLimit(1)
							.widgetUsageGeometry(.smallText(.trustTier(tier.id)), text: tier.text)
					}
				}
			}
			.font(.system(size: 11))
			.foregroundStyle(.secondary)
			.padding(.top, 2)
		}
		.widgetAccessibility(WidgetAccessibility.metric(
			label: WidgetCopy.text("Measurement quality"),
			values: model.trustTiers.map { tier in
				"\(quality(tier.quality)): \(amountText(tier)), \(WidgetShare(tier.share).accessibilityText())"
			} + (model.trustCostIncomplete ? [WidgetCopy.text("Cost incomplete")] : [])
		), role: .trustSummary)
	}

	private func medium(_ coverage: WidgetTrustCoverage) -> some View {
		let hasMappings = coverage.pricing?.mappedIdentifiers.isEmpty == false
		// A mapped label can move the track below its readout. The gap above
		// gives that height back before the text is compressed.
		return VStack(alignment: .leading, spacing: 0) {
			if let notice {
				IdleUsage(title: notice)
			} else {
				VStack(alignment: .leading, spacing: 3) {
					ForEach(model.trustTiers) { tier in
						qualityRow(tier, label: quality(tier.quality), metrics: .medium)
					}
				}
				Spacer(minLength: hasMappings ? 0 : 3)
			}
			PricingCoverage(coverage: coverage, costIncomplete: model.trustCostIncomplete)
		}
	}

	/// The basis gives up rows first, then the providers do. Without a note at
	/// most six providers fit, so six steps reach the last one.
	private func large(_ coverage: WidgetTrustCoverage) -> some View {
		let most = min(model.trustProviders.count, 6)
		return ViewThatFits(in: .vertical) {
			large(coverage, basisRows: 4, providers: most)
			large(coverage, basisRows: 3, providers: most)
			large(coverage, basisRows: 2, providers: most)
			large(coverage, basisRows: 2, providers: max(1, most - 1))
			large(coverage, basisRows: 2, providers: max(1, most - 2))
			large(coverage, basisRows: 2, providers: max(1, most - 3))
			large(coverage, basisRows: 2, providers: max(1, most - 4))
			large(coverage, basisRows: 2, providers: 1)
		}
	}

	private func large(_ coverage: WidgetTrustCoverage, basisRows: Int, providers: Int) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			Eyebrow(WidgetCopy.text("Measurement quality"))
			if notice == nil, let headline = model.trustHeadline {
				headlineShare(headline, size: 32)
					.frame(height: 34)
					.widgetAccessibility(WidgetAccessibility.metric(
						label: quality(headline.quality),
						values: [amountText(headline), WidgetShare(headline.share).accessibilityText()]
					))
				Text(WidgetCopy.text("determinate cost"))
					.font(.system(size: 11))
					.foregroundStyle(.secondary)
					.padding(.top, 2)
					.accessibilityHidden(true)
			}
			if let notice {
				Text(notice)
					.font(.system(size: 12, weight: .semibold))
					.padding(.top, 2)
			} else {
				VStack(spacing: 3) {
					ForEach(model.trustTiers.filter { $0.quality != "determinable" }) { tier in
						qualityRow(tier, label: quality(tier.quality), metrics: .large)
					}
				}
				.padding(.top, 3)
			}
			coverageDivider(coverage)
			if !model.trustProviders.isEmpty {
				VStack(alignment: .leading, spacing: 3) {
					ForEach(model.trustProviders.prefix(providers)) { row in
						qualityRow(row.tier, label: row.provider.capitalized, metrics: .large)
							.widgetUsageGeometry(.trustProvider(row.provider))
					}
					moreProviders(Array(model.trustProviders.dropFirst(providers)))
				}
				.padding(.top, 3)
			}
			Spacer(minLength: 0)
			VStack(alignment: .leading, spacing: 3) {
				if let pricing = coverage.pricing, !pricing.mappedIdentifiers.isEmpty {
					PricingBasisNote(pricing: pricing, coverage: coverage, rows: basisRows)
					if !pricing.incomplete, model.trustCostIncomplete { incompleteCost }
				} else if let pricing = coverage.pricing, pricing.incomplete {
					UnpricedNote(pricing: pricing)
				} else if model.trustCostIncomplete {
					incompleteCost
				}
			}
		}
	}

	/// Counts the providers without a row. Their amounts are spoken.
	@ViewBuilder private func moreProviders(_ hidden: [WidgetTrustProviderRow]) -> some View {
		if !hidden.isEmpty {
			let text = WidgetCopy.format(
				hidden.count == 1 ? "%lld more provider" : "%lld more providers", [Int64(hidden.count)]
			)
			Text(text)
				.font(.system(size: 11))
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.widgetUsageGeometry(.trustMoreProviders, text: text)
				.widgetAccessibility(WidgetAccessibility.metric(
					label: text, values: hidden.map { "\($0.provider.capitalized) \(amountText($0.tier))" }
				), role: .moreProviders)
		}
	}

	/// The coverage share heads the providers when there are any.
	private func coverageDivider(_ coverage: WidgetTrustCoverage) -> some View {
		let spoken = WidgetAccessibility.pricingCoverage(coverage)
		let byProvider = WidgetCopy.text("By provider")
		return SectionDivider(
			title: model.trustProviders.isEmpty ? WidgetCopy.text("Pricing coverage") : byProvider,
			trailing: nil, trailingShare: coverage.share,
			accessibility: model.trustProviders.isEmpty ? spoken
				: WidgetAccessibility.metric(label: byProvider, values: ["\(spoken.label) \(spoken.value)"])
		)
	}

	private var incompleteCost: some View {
		Text(WidgetCopy.text("Cost incomplete"))
			.font(.system(size: 11))
			.foregroundStyle(WidgetPalette.usageWarning(colorScheme))
	}

	private func qualityRow(_ tier: WidgetTrustTier, label: String, metrics: ShareRowMetrics) -> some View {
		ShareMetricRow(
			label: label, value: amountText(tier), share: WidgetShare(tier.share),
			tone: WidgetPalette.quality(tier.quality, colorScheme), metrics: metrics
		)
	}

	private func headlineShare(_ tier: WidgetTrustTier, size: CGFloat) -> some View {
		ShareReadout(share: WidgetShare(tier.share))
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
			PlaceholderUsage(kind: .rhythm)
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
			.frame(height: WidgetLayoutContract.smallHeadlineHeight)
			.widgetAccessibility(WidgetAccessibility.metric(
				label: WidgetCopy.text("Active days"),
				values: ["\(scope.rhythm.activeDays) / 30"]
			))
			let isIdle = scope.rhythm.activeDays == 0
			let busiest = isIdle ? model.idleText : busiestDescription(scope.rhythm)
			let shown = peakHourRange(scope.rhythm).map { WidgetFormat.shortBusiest(scope.rhythm.busiestDay, hours: $0) } ?? busiest
			Text(shown)
				.font(.system(size: 11))
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.widgetUsageGeometry(.smallText(.busiest), text: shown)
				.padding(.top, 2)
				.widgetAccessibility(WidgetAccessibility.metric(
					label: WidgetCopy.text("Busiest"),
					values: [busiest]
				), role: .busiest)
		}
	}

	private func medium(_ scope: DesktopUsageScopeV1) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			HourAxis()
				.widgetUsageGeometry(.hourAxis)
			if scope.rhythm.activeDays == 0 {
				IdleUsage(title: model.idleText)
			} else {
				WeeklyHeatGrid(values: scope.rhythm.intensities, compact: true)
					.widgetUsageGeometry(.hourGrid)
					.padding(.top, 2)
					.widgetAccessibility(WidgetAccessibility.hourGrid(scope.rhythm, idle: model.idleText))
			}
		}
	}

	private func large(_ scope: DesktopUsageScopeV1) -> some View {
		let calendar = model.rhythmCalendar
		// The gaps around the hour axis give way first to a line below the footer.
		let isCrowded = model.retainedUsageObservation != nil
		return VStack(alignment: .leading, spacing: 0) {
			HStack(alignment: .center, spacing: 8) {
				Eyebrow(WidgetCopy.text("Hour of week"))
				Spacer(minLength: 3)
				HeatLegend()
			}
			.accessibilityHidden(true)
			HourAxis().padding(.top, isCrowded ? 0 : 5)
				.accessibilityHidden(true)
			Group {
				if scope.rhythm.activeDays == 0 {
					Text(model.idleText)
						.font(.system(size: 11))
						.foregroundStyle(.secondary)
						.padding(.top, 2)
				} else {
					WeeklyHeatGrid(values: scope.rhythm.intensities, compact: false)
						.widgetUsageGeometry(.hourGrid)
				}
			}
			.padding(.top, isCrowded ? 2 : 3)
			.widgetAccessibility(WidgetAccessibility.hourGrid(scope.rhythm, idle: model.idleText))
			SectionDivider(
				title: WidgetCopy.text("90-day activity"),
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
				let peaks = calendar.shownPeaks()
				if !peaks.dates.isEmpty {
					HStack(spacing: 4) {
						Text(WidgetCopy.text("Peak")).foregroundStyle(.secondary)
						ForEach(peaks.dates, id: \.self) { Text($0).fontWeight(.semibold) }
						if let tied = peaks.tied { Text(verbatim: "· \(tied)").foregroundStyle(.secondary) }
					}
					.font(.system(size: 11))
				}
			}
			.padding(.top, 6)
			.widgetAccessibility(WidgetAccessibility.calendar(calendar))
			Spacer(minLength: 7)
			StatChipRow(items: [
				StatItem(
					label: WidgetCopy.text("Active"), spokenLabel: WidgetCopy.text("Active days"), value: "\(scope.rhythm.activeDays) / 30"
				),
				StatItem(label: WidgetCopy.text("Busiest"), value: weekdayStat(scope.rhythm.busiestDay, in: scope.rhythm, width: .short)),
				StatItem(label: WidgetCopy.text("Quietest"), value: weekdayStat(scope.rhythm.quietestDay, in: scope.rhythm, width: .short)),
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

	private func weekdayStat(
		_ day: String, in rhythm: DesktopUsageRhythmV1, width: WidgetFormat.WeekdayWidth = .full
	) -> String {
		rhythm.activeDays > 0 && !day.isEmpty ? WidgetFormat.weekday(day, width: width) : "—"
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
			.padding(.vertical, 2)
			.background(WidgetPalette.warn.opacity(0.16), in: RoundedRectangle(cornerRadius: 5))
			.lineLimit(1)
			.accessibilityLabel(Text(text))
	}
}

private struct PeriodColumns: View {
	enum Style {
		/// Medium: three even columns with their tokens.
		case compared
		/// Large: the two shorter periods, as wide as their amounts.
		case reference
	}

	let periods: [WidgetPeriod]
	let style: Style
	let model: WidgetSurfaceModel
	/// Ends the description of the last column.
	var reconciliation: String? = nil

	var body: some View {
		HStack(alignment: .top, spacing: style == .compared ? 8 : 16) {
			ForEach(periods, id: \.self) { column($0) }
		}
	}

	/// A period without an item keeps its column and reads a dash.
	private func column(_ period: WidgetPeriod) -> some View {
		let totals = model.periodItem(period)?.totals
		let title = period == .today ? WidgetCopy.text("Column today") : WidgetCopy.period(period)
		var amount = "—"
		var tokens = "—"
		var spoken: [String?] = [WidgetCopy.text("Data unavailable")]
		if let totals {
			amount = WidgetMagnitudePrice(totals, compact: true).amount
			tokens = WidgetFormat.tokens(totals.tokens)
			spoken = [WidgetMagnitudePrice(totals).amount]
			if style == .compared { spoken.append("\(tokens) \(WidgetCopy.text("Tokens"))") }
		}
		let ending = period == periods.last ? reconciliation : nil
		let descriptor = WidgetAccessibility.metric(label: title, values: spoken + [ending])
		return VStack(alignment: .leading, spacing: 0) {
			Text(title)
				.font(.system(size: 11, weight: .semibold))
				.foregroundStyle(.secondary)
			Text(amount)
				.font(.system(size: 15, weight: .semibold))
				.lineLimit(1)
				.frame(height: 18)
				.widgetUsageGeometry(.periodAmount(period), text: amount)
			if style == .compared {
				Text(tokens)
					.font(.system(size: 11))
					.foregroundStyle(.secondary)
			}
		}
		.frame(maxWidth: style == .compared ? .infinity : nil, alignment: .leading)
		.widgetAccessibility(descriptor, reconciliation: ending)
		.preference(key: WidgetSpokenPreferenceKey.self, value: [.period(period): descriptor])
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
					ForEach(Array(trend.values.enumerated()), id: \.offset) { _, value in
						let height = value > 0 ? max(1, proxy.size.height * value / maximum) : 0
						UnevenRoundedRectangle(topLeadingRadius: 2, topTrailingRadius: 2)
							.fill(tone)
							.frame(maxWidth: .infinity)
							.frame(height: height)
					}
				}
				.frame(height: proxy.size.height, alignment: .bottom)
				.background(alignment: .bottom) { Rectangle().fill(WidgetPalette.trackOutline(colorScheme)).frame(height: 1) }
			}
		}
	}
}

private struct AreaSeriesChart: View {
	@Environment(\.colorScheme) private var colorScheme
	let trend: WidgetMagnitudeTrend

	var body: some View {
		GeometryReader { geometry in
			let tone = WidgetPalette.usageModel(0, colorScheme)
			let points = chartPoints(size: geometry.size)
			Path { path in
				guard let last = points.last else { return }
				path.move(to: CGPoint(x: 0, y: geometry.size.height))
				for point in points { path.addLine(to: point) }
				path.addLine(to: CGPoint(x: last.x, y: geometry.size.height))
				path.closeSubpath()
			}
			.fill(tone.opacity(0.22))
			Path { $0.addLines(points) }
				.stroke(tone, style: StrokeStyle(lineWidth: 1.5, lineJoin: .round))
		}
	}

	private func chartPoints(size: CGSize) -> [CGPoint] {
		let divisor = Double(max(trend.values.count - 1, 1))
		let maximum = trend.peakIndex.map { trend.values[$0] } ?? 1
		return trend.values.enumerated().map { index, value in
			CGPoint(x: size.width * Double(index) / divisor, y: size.height * (1 - max(0, value) / maximum))
		}
	}
}

private struct DateAxis: View {
	let trend: WidgetMagnitudeTrend
	var note: String? = nil

	var body: some View {
		HStack {
			Text(trend.items.first.map { WidgetFormat.date($0.date) } ?? "—")
			Spacer()
			if let note { Text(note) }
			Spacer()
			Text(trend.items.last.map { WidgetFormat.date($0.date) } ?? "—")
		}
		.font(.system(size: 11))
		.foregroundStyle(.secondary)
		.frame(height: 13)
		.padding(.top, 2)
	}
}

struct ShareRowMetrics {
	let trackHeight: CGFloat
	let trackSpacing: CGFloat

	static let medium = Self(trackHeight: 4, trackSpacing: 1)
	static let tight = Self(trackHeight: 4, trackSpacing: 0)
	static let large = Self(trackHeight: 5, trackSpacing: 2)
}

private struct ShareMetricRow: View {
	let label: String
	var truncatablePrefix: String? = nil
	var preservedSuffix: String? = nil
	let value: String
	let share: WidgetShare
	let tone: Color
	let metrics: ShareRowMetrics
	var compositionModelID: String? = nil
	var accessibility: WidgetAccessibilityDescriptor? = nil
	var reconciliation: String? = nil

	var body: some View {
		VStack(spacing: metrics.trackSpacing) {
			HStack(alignment: .firstTextBaseline, spacing: 5) {
				Group {
					if let truncatablePrefix, let preservedSuffix {
						HStack(spacing: 0) {
							Text(truncatablePrefix)
								.lineLimit(1)
								.truncationMode(.tail)
							Text(preservedSuffix)
								.lineLimit(1)
								.layoutPriority(1)
						}
					} else {
						Text(label).lineLimit(1).truncationMode(.tail)
					}
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				Text(value).fontWeight(.medium).foregroundStyle(.secondary).lineLimit(1).layoutPriority(1)
				ShareReadout(share: share)
					.font(.system(size: 12, weight: .semibold))
					.layoutPriority(1)
			}
			.font(.system(size: 11))
			.frame(height: WidgetLayoutContract.shareRowHeight)
			.widgetUsageGeometry(compositionModelID.map { .compositionReadout($0) })
			ShareTrack(share: share, tone: tone, compositionModelID: compositionModelID).frame(height: metrics.trackHeight)
				.widgetUsageGeometry(compositionModelID.map { .compositionTrack($0) })
		}
		.widgetAccessibility(accessibility ?? WidgetAccessibility.metric(
			label: label,
			values: [value, share.accessibilityText()]
		), reconciliation: reconciliation)
	}
}

extension ShareMetricRow {
	/// A composition model row. Its visible label, the client suffix kept
	/// clear of truncation and its accessibility description all derive from
	/// the same display, so the client distinction cannot drift between them.
	init(
		model item: DesktopPresentationModelV1, display: DesktopPresentationModelDisplay, share: WidgetShare,
		tone: Color, metrics: ShareRowMetrics, reconciliation: String? = nil
	) {
		self.init(
			label: display.text,
			truncatablePrefix: display.clientLabel == nil ? nil : display.model,
			preservedSuffix: display.clientLabel.map { " · \($0)" },
			value: WidgetFormat.tokens(item.value.tokens),
			share: share,
			tone: tone,
			metrics: metrics, compositionModelID: item.id,
			accessibility: WidgetAccessibility.modelRow(item: item, display: display, share: share, reconciliation: reconciliation),
			reconciliation: reconciliation
		)
	}
}

private struct ShareReadout: View {
	let share: WidgetShare
	var markerFontID: String? = nil

	var body: some View {
		HStack(spacing: 4) {
			Text(share.text).monospacedDigit().lineLimit(1)
			if share.roundsToZero {
				Text(">0")
					.quotaFont(11, weight: .semibold, id: markerFontID)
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
	/// Room for the subpixel mark inside the frame. A usage card has none: its
	/// track starts with the text above, and the mark hangs in the margin.
	var markInset: CGFloat = 0
	var compositionModelID: String? = nil

	var body: some View {
		GeometryReader { proxy in
			let interior = max(0, proxy.size.width - markInset - 2)
			OutlinedShareTrack(dash: share.outlineDash) {
				Rectangle().fill(tone)
					.frame(width: share.fillWidth(in: interior))
					.widgetUsageGeometry(compositionModelID.map { .compositionFill($0) })
					.frame(maxWidth: .infinity, alignment: .leading)
			}
			.overlay(alignment: .leading) {
				if share.isSubpixel(width: interior, scale: displayScale) {
					Circle().fill(tone).frame(width: 4, height: 4)
						.offset(x: markInset == 0 ? -6 : -markInset)
				}
			}
			.padding(.leading, markInset)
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
	let costIncomplete: Bool

	var body: some View {
		let tone = WidgetPalette.usageModel(0, colorScheme)
		let label = Text(coverage.label())
		let percent = ShareReadout(share: coverage.share)
			.font(.system(size: 12, weight: .semibold))
			.foregroundStyle(tone)
		let track = ShareTrack(share: coverage.share, tone: tone).frame(width: 46, height: 6)
		ViewThatFits(in: .horizontal) {
			HStack(spacing: 8) {
				label.fixedSize(horizontal: true, vertical: false)
				Spacer(minLength: 0)
				percent
				track
			}
			.frame(height: WidgetLayoutContract.shareRowHeight)
			HStack(alignment: .firstTextBaseline, spacing: 5) {
				label.fixedSize(horizontal: false, vertical: true)
				Spacer(minLength: 3)
				VStack(alignment: .trailing, spacing: 0) {
					percent
					track
				}
			}
		}
		.font(.system(size: 11))
		.widgetAccessibility(
			WidgetAccessibility.pricingCoverage(coverage, costIncomplete: costIncomplete), role: .pricingCoverage
		)
	}
}

private struct SectionDivider: View {
	let title: String
	let trailing: String?
	var trailingColor: Color = .secondary
	var trailingShare: WidgetShare? = nil
	/// For a share: its description says more than the number.
	var accessibility: WidgetAccessibilityDescriptor? = nil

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
		.padding(.top, 7)
		.overlay(alignment: .top) { Rectangle().fill(WidgetPalette.divider).frame(height: 1) }
		.padding(.top, 7)
		.widgetAccessibility(accessibility ?? WidgetAccessibility.metric(label: title, values: [trailing]))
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
			VStack(spacing: 0) {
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
				.padding(.bottom, 3)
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
		.frame(height: 11 + 16 * CGFloat(items.count))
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
					Text(WidgetCopy.text("Tiny share"))
						.padding(.horizontal, 3)
						.overlay { RoundedRectangle(cornerRadius: 4).strokeBorder(Color.primary, lineWidth: 1) }
				}
			}
			.frame(maxWidth: .infinity, alignment: .leading)
			Text(WidgetFormat.tokens(item.value)).fontWeight(.medium).foregroundStyle(.secondary)
			ShareReadout(share: item.share)
				.foregroundStyle(.secondary)
				.frame(minWidth: 38, alignment: .trailing)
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
		VStack(alignment: .leading, spacing: 0) {
			Text(WidgetCopy.text("Client subtotals")).foregroundStyle(.secondary).frame(height: 15)
			HStack(spacing: 8) {
				ForEach(items) { item in
					VStack(alignment: .leading, spacing: 0) {
						Text(DesktopPresentationModelV1.clientDisplayLabel(item.client)).foregroundStyle(.secondary).frame(height: 15)
						Text(cost(item, compact: true)).font(.system(size: 12, weight: .semibold)).frame(height: 15)
					}
					.frame(maxWidth: .infinity, alignment: .leading)
				}
			}
		}
		.font(.system(size: 11))
		.lineLimit(1)
		.padding(.horizontal, 8)
		.padding(.vertical, 4)
		.background(WidgetPalette.secondarySurface, in: RoundedRectangle(cornerRadius: 7))
		.widgetAccessibility(WidgetAccessibility.metric(
			label: WidgetCopy.text("Client subtotals"),
			values: items.map { item in
				"\(DesktopPresentationModelV1.clientDisplayLabel(item.client)): \(cost(item))"
			}
		))
	}

	private func cost(_ item: DesktopClientSubtotalV1, compact: Bool = false) -> String {
		WidgetFormat.cost(
			item.value.providerCost, known: item.value.providerCost, incomplete: item.value.costIncomplete, compact: compact
		)
	}

	private var items: [DesktopClientSubtotalV1] {
		model.entry.snapshot?.usage.presentation.clientSubtotals.items.filter { $0.period == period } ?? []
	}
}

private struct PricingBasisNote: View {
	@Environment(\.colorScheme) private var colorScheme
	let pricing: WidgetTrustPricing
	let coverage: WidgetTrustCoverage
	let rows: Int

	var body: some View {
		let basis = pricing.basis(rows: rows)
		let tone = basis.incomplete ? WidgetPalette.usageWarning(colorScheme) : WidgetPalette.usageModel(0, colorScheme)
		return VStack(alignment: .leading, spacing: 1) {
			Text(basis.title).foregroundStyle(tone)
				.widgetAccessibility(WidgetAccessibility.metric(label: basis.title, values: [coverage.unpricedText()]))
			ForEach(basis.lines) { line in
				Text(line.text).padding(.leading, line.continuation ? 8 : 0)
					.accessibilityLabel(Text(line.full))
			}
			if let more = basis.more { Text(more).foregroundStyle(.secondary) }
			if let closing = basis.note { Text(closing).foregroundStyle(.secondary) }
		}
		.font(.system(size: 11))
		.padding(.horizontal, 7)
		.padding(.vertical, 4)
		.frame(maxWidth: .infinity, alignment: .leading)
		.fixedSize(horizontal: false, vertical: true)
		.background(tone.opacity(0.13), in: RoundedRectangle(cornerRadius: 8))
	}
}

private struct UnpricedNote: View {
	@Environment(\.colorScheme) private var colorScheme
	let pricing: WidgetTrustPricing
	private var first: String {
		pricing.unpricedIdentifiers.first.map { pricing.unpricedLabel($0) } ?? "—"
	}
	var body: some View {
		VStack(alignment: .leading, spacing: 2) {
			Text(WidgetCopy.text("Unpriced identifiers")).foregroundStyle(WidgetPalette.usageWarning(colorScheme))
			Text(first).font(.system(size: 12, weight: .semibold)).lineLimit(pricing.unpricedReasons.isEmpty ? 1 : nil)
			Text(WidgetCopy.text("Cost remains visibly incomplete")).foregroundStyle(.secondary)
		}
		.font(.system(size: 11))
		.padding(.horizontal, 9)
		.padding(.vertical, 7)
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
		.frame(height: 12)
		.padding(.leading, 17)
		.accessibilityHidden(true)
	}
}

private struct HeatLegend: View {
	enum Style { case body, header, swatches }

	var style = Style.body

	var body: some View {
		let side: CGFloat = 7
		HStack(spacing: style == .body ? 5 : 4) {
			if style != .swatches { Text(WidgetCopy.text("Low")) }
			HStack(spacing: style == .body ? 2 : 1) {
				ForEach(0 ..< 6, id: \.self) { level in
					RoundedRectangle(cornerRadius: 1).fill(WidgetPalette.heat(level)).frame(width: side, height: side)
				}
			}
			if style != .swatches { Text(WidgetCopy.text("High")) }
		}
		.lineLimit(1)
		.widgetUsageGeometry(.heatLegend, text: style == .swatches ? nil : WidgetCopy.text("Low"))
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
					Text(WidgetFormat.weekday(WidgetFormat.weekdays[day], width: .narrow))
						.font(.system(size: 11))
						.foregroundStyle(.secondary)
						.fixedSize()
						.frame(width: 13, height: compact ? 8 : 10, alignment: .leading)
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
	/// Belongs to the label, such as the date of a peak.
	var note: String? = nil
	/// The full words of a shortened label.
	var spokenLabel: String? = nil
	let value: String
}

private struct StatChipRow: View {
	let items: [StatItem]
	var body: some View {
		HStack(spacing: 4) {
			ForEach(items) { item in StatChip(item: item) }
		}
	}
}

private struct StatChip: View {
	let item: StatItem
	var body: some View {
		let label = item.spokenLabel ?? item.label
		return VStack(alignment: .leading, spacing: 1) {
			HStack(spacing: 3) {
				Text(item.label)
				if let note = item.note { Text(verbatim: "· \(note)").fontWeight(.medium) }
			}
			.font(.system(size: 11))
			.foregroundStyle(.secondary)
			.lineLimit(1)
			Text(item.value).font(.system(size: 13, weight: .semibold)).lineLimit(1).minimumScaleFactor(0.92)
		}
		.padding(EdgeInsets(top: 5, leading: 6, bottom: 5, trailing: 4))
		.frame(maxWidth: .infinity, alignment: .leading)
		.background(WidgetPalette.secondarySurface, in: RoundedRectangle(cornerRadius: 7))
		.widgetAccessibility(WidgetAccessibility.metric(label: label, values: [item.note, item.value]), role: .stat(label))
	}
}

/// A period without tokens, in place of the readings it has none of.
private struct IdleUsage: View {
	let title: String
	var reconciliation: String? = nil

	var body: some View {
		Text(title)
			.font(.system(size: 12, weight: .semibold))
			.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
			.widgetAccessibility(WidgetAccessibility.metric(label: title, values: [reconciliation]), reconciliation: reconciliation)
	}
}

/// A card without usage of its client: two lines, as on that client's row of the
/// comparison. All clients together have no row, so their title names none.
private struct UnavailableUsage: View {
	let client: WidgetClient
	let reason: WidgetClientComparison.Unavailability
	let reconciliation: String?

	var body: some View {
		let title = WidgetCopy.text(client == .all ? "Data unavailable" : "Usage unavailable for this client")
		let detail = ClientComparisonText.reason(reason)
		let descriptor = WidgetAccessibility.metric(label: title, values: [detail, reconciliation])
		VStack(alignment: .leading, spacing: 2) {
			Text(title).font(.system(size: 12, weight: .semibold))
			Text(detail).font(.system(size: 11)).foregroundStyle(.secondary)
		}
		.fixedSize(horizontal: false, vertical: true)
		.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
		.widgetAccessibility(descriptor, reconciliation: reconciliation)
		.preference(key: WidgetSpokenPreferenceKey.self, value: [.unavailableUsage: descriptor])
	}
}

/// The redacted stand-in before a snapshot is there.
private struct PlaceholderUsage: View {
	let kind: AgentDeckWidgetKind

	var body: some View {
		let title = WidgetCopy.text("Data unavailable")
		let detail = WidgetCopy.text(kind.emptyKey)
		VStack(alignment: .leading, spacing: 8) {
			Image(systemName: "exclamationmark.triangle").accessibilityHidden(true)
			Text(title).font(.headline).lineLimit(3)
			Text(detail).font(.system(size: 11)).foregroundStyle(.secondary)
		}
		.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
		.widgetAccessibility(WidgetAccessibility.metric(label: title, values: [detail]))
	}
}
