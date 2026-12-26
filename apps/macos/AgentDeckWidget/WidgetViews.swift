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
		metric(label: coverage.label(bundle: bundle), values: [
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
	/// A notice beside the scope, for a family whose content has no room for it.
	let notice: String?
	let footerPeriod: String?

	init(entry: AgentDeckWidgetEntry, family: WidgetFamily, bundle: Bundle? = nil) {
		let compact = family == .systemSmall && entry.client != .all
		titleKey = switch entry.kind {
		case .magnitude: compact ? "Compact usage title" : "Usage"
		case .composition: compact ? "Mix" : "Breakdown"
		case .trust: compact ? "Trust" : "Attribution"
		case .rhythm: compact ? "Compact rhythm title" : "Activity"
		case .quota: "Quota"
		case .clientComparison: "Client comparison"
		}
		title = WidgetCopy.text(titleKey, bundle: bundle)
		let client = WidgetCopy.client(entry.client, bundle: bundle)
		var notice: String?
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
		case .clientComparison:
			scope = WidgetCopy.period(entry.period, bundle: bundle)
			footerPeriod = nil
		case .quota:
			// Several blocks name their own clients.
			let slots = entry.quotaSelection.clients(family: family)
			scope = slots.count == 1 ? WidgetCopy.quotaClient(slots[0], bundle: bundle) : ""
			let model = entry.surfaceModel
			if family == .systemMedium, model.presentedQuotaClients(family: family).contains(where: model.quotaNeedsAttribution) {
				notice = WidgetCopy.text("Unconfirmed", bundle: bundle)
			}
			footerPeriod = nil
		}
		self.notice = notice
	}

	var accessibility: WidgetAccessibilityDescriptor {
		WidgetAccessibility.metric(label: title, values: [scope, notice, footerPeriod])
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
			} else if model.surface == .unavailable {
				let missingClient = entry.kind != .quota && entry.client != .all && model.scope == nil
				UnavailableWidget(kind: entry.kind, missingClient: missingClient)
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

enum ClientComparisonText {
	static func reason(_ reason: WidgetClientComparison.Unavailability, bundle: Bundle? = nil) -> String {
		let key = switch reason {
		case .usageUnavailable: "Data not read"
		case .missingClient: "Snapshot has no entry for this client"
		case .ambiguousClient: "Snapshot has conflicting client entries"
		case .periodsUnavailable: "Usage periods unavailable"
		case .missingPeriod: "Selected period missing"
		case .ambiguousPeriod: "Selected period has conflicting entries"
		}
		return WidgetCopy.text(key, bundle: bundle)
	}

	static func amount(_ amount: WidgetClientComparison.Amount, bundle: Bundle? = nil) -> (text: String, status: String?) {
		switch amount {
		case let .complete(value): (WidgetFormat.cost(value, incomplete: false), nil)
		case let .partial(value): (WidgetFormat.cost(value, incomplete: true), WidgetCopy.text("Cost incomplete", bundle: bundle))
		case .noEstimate: ("—", WidgetCopy.text("No estimate", bundle: bundle))
		}
	}

	static func coverage(_ coverage: WidgetClientComparison.Coverage, bundle: Bundle? = nil) -> (share: WidgetShare, status: String) {
		switch coverage {
		case .unavailable: return (WidgetShare(percent: nil), WidgetCopy.text("Pricing unavailable", bundle: bundle))
		case .noEvents: return (WidgetShare(percent: nil), WidgetCopy.text("Nothing to price", bundle: bundle))
		case let .events(priced, unpriced):
			let share = WidgetShare(percent: Double(priced) / (Double(priced) + Double(unpriced)) * 100)
			if unpriced == 0 { return (share, WidgetCopy.text("All priced", bundle: bundle)) }
			let key = unpriced == 1 ? "%@ unpriced event" : "%@ unpriced events"
			return (share, WidgetCopy.format(key, value: unpriced.formatted(), bundle: bundle))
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
			range = "\(formatter.string(from: trend.firstDay)) · 00:00–\(hour(trend.tokens.count - 1))"
			peak = trend.peakIndex.map(hour)
		} else {
			range = "\(formatter.string(from: trend.firstDay))–\(formatter.string(from: trend.lastDay))"
			peak = trend.peakIndex.flatMap { trend.day(at: $0) }.map(formatter.string(from:))
		}
		guard let peak else {
			return (WidgetCopy.text(usage.hasNoActivity ? "No activity" : "No token peak", bundle: bundle), range)
		}
		return (WidgetCopy.format("Peak %@", value: peak, bundle: bundle), range)
	}

	private static func hour(_ index: Int) -> String { String(format: "%02d:00", index) }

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
		let provenance = WidgetCopy.text("All three from one snapshot")
		let descriptor = WidgetAccessibility.metric(label: updated, values: [stale, partial, provenance])
		Text([updated, stale, partial, provenance].compactMap { $0 }.joined(separator: " · "))
			.font(.system(size: 11))
			.foregroundStyle(.secondary)
			.fixedSize(horizontal: false, vertical: true)
			.frame(maxWidth: .infinity, alignment: .leading)
			.padding(.top, 3)
			.widgetAccessibility(descriptor)
	}

	private var updateText: String {
		guard let snapshot = model.entry.snapshot, let date = DesktopTimestamp.date(from: snapshot.generatedAt) else {
			return WidgetCopy.text("Update time unknown")
		}
		guard model.now.timeIntervalSince(date) >= 60 else { return WidgetCopy.text("Updated now") }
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

	private let margin: CGFloat = 10
	private let gap: CGFloat = 9

	var body: some View {
		let comparison = model.comparison
		GeometryReader { geometry in
			let compact = typeSize == .accessibility5 || geometry.size.width < 550
			let width = max(0, geometry.size.width - margin * 2 - gap * (compact ? 2 : 4))
			let columns = (compact ? [0.58, 0.19, 0.23] : [0.16, 0.21, 0.17, 0.21, 0.25]).map { width * $0 }
			VStack(alignment: .leading, spacing: 6) {
				if !compact { headings(columns: columns) }
				ForEach(Array(comparison.rows.enumerated()), id: \.element.id) { index, row in
					let tint = index == 0 ? WidgetPalette.usageAccent(colorScheme) : WidgetPalette.usageModel(index, colorScheme)
					rowView(row, maximumTokens: comparison.maximumTokens, columns: columns, compact: compact)
						.padding(.horizontal, margin)
						.padding(.vertical, 5)
						.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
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

	private func headings(columns: [CGFloat]) -> some View {
		let keys = ["Client", "Tokens · same scale", "Amount", "Pricing coverage", "Token trend"]
		return HStack(alignment: .top, spacing: gap) {
			ForEach(Array(keys.enumerated()), id: \.offset) { index, key in
				Text(WidgetCopy.text(key))
					.fontWeight(.semibold)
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
		switch row.readout {
		case let .unavailable(reason):
			let title = WidgetCopy.text("Usage unavailable for this client")
			let detail = ClientComparisonText.reason(reason)
			HStack(alignment: .center, spacing: gap) {
				clientTitle(client, age: nil).frame(width: compact ? columns[0] / 2 : columns[0], alignment: .leading)
				VStack(alignment: .leading, spacing: 2) {
					Text(title).font(.system(size: 13, weight: .semibold))
					Text(detail).foregroundStyle(.secondary)
				}
			}
			.comparisonAccessibility(WidgetAccessibility.metric(label: client, values: [title, detail]))
		case let .usage(usage):
			let amount = ClientComparisonText.amount(usage.amount)
			let coverage = ClientComparisonText.coverage(usage.coverage)
			let trend = ClientComparisonText.trend(usage, period: model.entry.period)
			let age = ClientComparisonText.age(model.usageAge)
			HStack(alignment: .center, spacing: gap) {
				if compact {
					VStack(alignment: .leading, spacing: 3) {
						clientTitle(client, age: age)
						HStack(alignment: .top, spacing: gap) {
							VStack(alignment: .leading, spacing: 2) {
								Text(WidgetCopy.text("Amount")).foregroundStyle(.secondary)
								amountCell(amount)
							}
							.frame(maxWidth: .infinity, alignment: .leading)
							VStack(alignment: .leading, spacing: 2) {
								Text(WidgetCopy.text("Pricing coverage")).foregroundStyle(.secondary)
								coverageCell(coverage)
							}
							.frame(maxWidth: .infinity, alignment: .leading)
						}
					}
					.frame(width: columns[0], alignment: .leading)
					VStack(alignment: .leading, spacing: 2) {
						Text(WidgetCopy.text("Tokens · same scale")).foregroundStyle(.secondary)
						tokenCell(usage, maximumTokens: maximumTokens)
					}
					.frame(width: columns[1], alignment: .leading)
					trendCell(usage.trend, summary: trend, compact: true)
						.frame(width: columns[2], alignment: .leading)
				} else {
					clientTitle(client, age: age).frame(width: columns[0], alignment: .leading)
					tokenCell(usage, maximumTokens: maximumTokens).frame(width: columns[1], alignment: .leading)
					amountCell(amount).frame(width: columns[2], alignment: .leading)
					coverageCell(coverage).frame(width: columns[3], alignment: .leading)
					trendCell(usage.trend, summary: trend, compact: false).frame(width: columns[4], alignment: .leading)
				}
			}
			.comparisonAccessibility(WidgetAccessibility.metric(label: client, values: [
				"\(usage.tokens.formatted()) \(WidgetCopy.text("Tokens"))",
				"\(WidgetCopy.text("Amount")) \(amount.text)",
				amount.status, WidgetCopy.text("Pricing coverage"),
				coverage.share.accessibilityText(unknown: coverage.status),
				coverage.share.percent == nil ? nil : coverage.status,
				trend.range.map { "\(WidgetCopy.text("Date range")) \($0)" },
				trend.summary, age,
			]))
		}
	}

	private func clientTitle(_ name: String, age: String?) -> some View {
		VStack(alignment: .leading, spacing: 2) {
			Text(name).font(.system(size: 13, weight: .semibold))
			if let age { Text(age).foregroundStyle(.secondary) }
		}
	}

	private func tokenCell(_ usage: WidgetClientComparison.Usage, maximumTokens: Int64) -> some View {
		let share = maximumTokens == 0 ? WidgetShare(percent: 0) : WidgetShare(part: usage.tokens, total: maximumTokens)
		return VStack(alignment: .leading, spacing: 3) {
			Text(WidgetFormat.tokens(usage.tokens))
				.font(.system(size: 17, weight: .semibold)).monospacedDigit().lineLimit(1)
			ShareTrack(share: share, tone: WidgetPalette.usageModel(0, colorScheme)).frame(height: 8)
		}
	}

	private func amountCell(_ amount: (text: String, status: String?)) -> some View {
		VStack(alignment: .leading, spacing: 2) {
			Text(amount.text).font(.system(size: 17, weight: .semibold)).monospacedDigit().lineLimit(1)
			if let status = amount.status {
				Text(status).foregroundStyle(amount.text == "—" ? Color.secondary : WidgetPalette.usageWarning(colorScheme))
			}
		}
	}

	private func coverageCell(_ coverage: (share: WidgetShare, status: String)) -> some View {
		VStack(alignment: .leading, spacing: 2) {
			ShareReadout(share: coverage.share).font(.system(size: 17, weight: .semibold))
			ShareTrack(share: coverage.share, tone: WidgetPalette.usageModel(2, colorScheme)).frame(height: 6)
			Text(coverage.status).foregroundStyle(.secondary)
		}
	}

	private func trendCell(
		_ trend: WidgetClientComparison.Trend?, summary: (summary: String, range: String?), compact: Bool
	) -> some View {
		VStack(alignment: .leading, spacing: 2) {
			if let trend, !compact { trendBars(trend).frame(height: 30) }
			Text(summary.summary)
			if let range = summary.range { Text(range).foregroundStyle(.secondary) }
		}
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
			.background(alignment: .bottom) { Rectangle().fill(Color.secondary).frame(height: 1) }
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
		VStack(alignment: .leading, spacing: 0) {
			WidgetHeader(
				kind: entry.kind, presentation: header,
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
				footer(period: header.footerPeriod)
			}
		}
		.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
		.coordinateSpace(name: "WidgetFailureFrame")
	}

	private func footer(period: String?) -> some View {
		WidgetFooter(
			entry: entry, qualifiers: qualifiers,
			fixedText: fixedFooterText, lineLimit: entry.kind == .quota && family == .systemSmall ? 2 : 1,
			period: period,
			failureAccessibilityNode: failureSemantics?.accessibilityNodes[2],
			failureGeometryRole: failureSemantics == nil ? nil : .footer
		)
	}
}

private struct WidgetHeader: View {
	@Environment(\.colorScheme) private var colorScheme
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
				.quotaFont(11, weight: .semibold, id: kind == .quota ? "header.title" : nil)
				.foregroundStyle(.secondary)
				.lineLimit(1)
				.layoutPriority(kind == .quota ? 0 : 1)
			Spacer(minLength: 4)
			Text(presentation.scope)
				.quotaFont(11, id: kind == .quota ? "header.scope" : nil)
				.foregroundStyle(.secondary)
				.lineLimit(1)
			if let notice = presentation.notice {
				Text(notice)
					.quotaFont(11, weight: .semibold, id: "header.notice")
					.foregroundStyle(WidgetPalette.usageWarning(colorScheme))
					.fixedSize()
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
	/// The age of the oldest reading shown, empty when none is.
	let reading: String
	/// The client's failure, where its block has no line for it.
	let failure: String?
	let warning: String?

	init(model: WidgetSurfaceModel, family: WidgetFamily, bundle: Bundle? = nil) {
		let slots = model.presentedQuotaClients(family: family)
		let shown = slots.filter { !model.quotaWindows(for: $0, family: family).isEmpty }
		reading = shown.isEmpty ? "" : WidgetCopy.quotaReadingAge(
			model.quotaFooterReadingTime(family: family), now: model.now, oldest: slots.count > 1, bundle: bundle
		)
		let blocksSayIt = family == .systemLarge || family == .systemExtraLarge
		failure = !blocksSayIt && shown.contains { $0.record?.failure != nil } ? WidgetCopy.text("Update failed", bundle: bundle) : nil
		warning = family == .systemExtraLarge && model.entry.quotaSelection.containsUnrecognizedChoice
			? WidgetCopy.text("An unrecognized saved client choice was skipped", bundle: bundle) : nil
	}

	var text: String { [reading, failure].compactMap { $0 }.joined(separator: " · ") }

	var accessibility: WidgetAccessibilityDescriptor {
		WidgetAccessibility.metric(label: text, values: [warning])
	}
}

private struct QuotaFooter: View {
	let presentation: WidgetQuotaFooterPresentation
	let family: WidgetFamily

	var body: some View {
		VStack(alignment: .leading, spacing: 1) {
			if family == .systemExtraLarge {
				// A different state in one column must not change the height
				// available to the other two. The warning is about the choice alone.
				Text(presentation.text).lineLimit(1).frame(height: QuotaWidgetFit.lineHeight(11))
				if let warning = presentation.warning {
					Text(warning).lineLimit(1).frame(height: QuotaWidgetFit.lineHeight(11))
				}
			} else {
				ViewThatFits(in: .horizontal) {
					Text(presentation.text).lineLimit(1)
					VStack(alignment: .leading, spacing: 0) {
						Text(presentation.reading)
						if let failure = presentation.failure { Text(failure) }
					}
				}
				.fixedSize(horizontal: false, vertical: true)
				.frame(minHeight: QuotaWidgetFit.lineHeight(11), alignment: .topLeading)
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
		let windows = model.quotaWindows(for: slot, family: family).map { QuotaWindowReadout($0, in: slot, model: model) }
		let login = model.quotaLogin(slot, family: family)
		// A small card whose periods all ended without a figure has none to show.
		let status = slot.status ?? (windows.isEmpty ? .missing(.notReported) : nil)
		return QuotaBlockContent(
			windows: windows,
			title: titled ? slot.displayName() : nil,
			plan: model.quotaPlan(slot, family: family),
			age: titled && !windows.isEmpty ? WidgetCopy.quotaReadingAge(model.quotaReadingTime(for: slot, family: family), now: model.now) : nil,
			unconfirmed: family != .systemMedium && model.quotaNeedsAttribution(slot) ? WidgetCopy.text("Unconfirmed") : nil,
			failure: titled && !windows.isEmpty && slot.record?.failure != nil ? WidgetCopy.text("Update failed") : nil,
			reason: status.map { WidgetCopy.text($0.titleKey) },
			detail: status?.detailKey.map { WidgetCopy.text($0) },
			login: login.map { family == .systemSmall ? $0.email : WidgetCopy.format("Signed in %@", value: $0.email) },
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
			if let title = data.title { titleLine(title, plan: data.plan, metrics: metrics, id: slot.id) }
			if !metrics.statusLines.isEmpty { statusLines(metrics.statusLines, id: slot.id) }
			if let reason = data.reason { status(reason, detail: data.detail, id: slot.id) }
			else { windowRows(data, metrics: metrics, width: width, id: slot.id) }
			if columnHeight != nil { Spacer(minLength: 0) }
			if data.login != nil { loginLine(data, inline: metrics.inlineLoginNotice, id: slot.id) }
		}
		.frame(width: width, height: columnHeight, alignment: .topLeading)
		.background(quotaGeometry("content.\(slot.id)"))
		.quotaBlockAccessibility(accessibility(slot, data: data), id: slot.id)
		.preference(key: QuotaShownWindowsPreferenceKey.self, value: [slot.id: data.windows.map(\.id)])
		.transformPreference(QuotaLayoutPreferenceKey.self) { $0.styles[slot.id] = metrics.style }
	}

	private func titleLine(_ title: String, plan: String?, metrics: QuotaBlockMetrics, id: String) -> some View {
		HStack(alignment: .firstTextBaseline, spacing: QuotaWidgetFit.titleSpacing) {
			Text(title).quotaFont(12, weight: .semibold, id: "title.\(id)").lineLimit(1).fixedSize()
				.accessibilityHidden(true)
			if let plan {
				Text(verbatim: plan).quotaFont(11, id: "plan.\(id)").foregroundStyle(.secondary)
					.lineLimit(1).truncationMode(.tail).layoutPriority(1)
					.background(quotaGeometry("plan.\(id)"))
			}
			if let text = metrics.titleNotice { notice(text, font: 11, id: "unconfirmed.\(id)") }
			Spacer(minLength: 0)
			if let age = metrics.titleAge { readingAge(age, id: "age.\(id)") }
		}
		.background(quotaGeometry("title.\(id)"))
	}

	private func statusLines(_ lines: [[QuotaStatusMark]], id: String) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			ForEach(lines, id: \.first?.id) { line in
				HStack(spacing: QuotaWidgetFit.markSpacing) {
					ForEach(line, id: \.id) { mark in
						if mark.isNotice { notice(mark.text, font: 11, id: "\(mark.id).\(id)") }
						else { readingAge(mark.text, id: "\(mark.id).\(id)") }
					}
				}
				.frame(height: QuotaWidgetFit.lineHeight(11))
			}
		}
		.background(quotaGeometry("notes.\(id)"))
	}

	private func notice(_ text: String, font: CGFloat, id: String) -> some View {
		Text(text).quotaFont(font, weight: .semibold, id: id)
			.foregroundStyle(WidgetPalette.usageWarning(colorScheme)).lineLimit(1).fixedSize()
			.background(quotaGeometry(id))
	}

	private func readingAge(_ text: String, id: String) -> some View {
		Text(text).quotaFont(11, id: id).foregroundStyle(.secondary).monospacedDigit().lineLimit(1).fixedSize()
			.background(quotaGeometry(id))
	}

	private func status(_ reason: String, detail: String?, id: String) -> some View {
		VStack(alignment: .leading, spacing: 0) {
			Text(reason).quotaFont(12, weight: .semibold, id: "reason.\(id)")
			if let detail { Text(detail).quotaFont(11, id: "detail.\(id)").foregroundStyle(.secondary) }
		}
		.fixedSize(horizontal: false, vertical: true)
		.background(quotaGeometry("status.\(id)"))
	}

	private func loginLine(_ data: QuotaBlockContent, inline: Bool, id: String) -> some View {
		let layout = inline ? AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 6))
			: AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
		return layout {
			Text(data.login ?? "").lineLimit(1).truncationMode(.middle)
			if let notice = data.loginNotice {
				Text(notice).fixedSize(horizontal: inline, vertical: true)
			}
		}
		.quotaFont(11, id: "login.\(id)").foregroundStyle(.secondary)
		.background(quotaGeometry("login.\(id)"))
		.widgetAccessibility(WidgetAccessibility.metric(label: data.spokenLogin ?? "", values: []))
	}

	private func accessibility(_ slot: PresentedQuotaClient, data: QuotaBlockContent) -> WidgetAccessibilityDescriptor {
		let windows = data.windows.map { window -> String? in
			let row = window.accessibility()
			return "\(row.label), \(row.value)"
		}
		return WidgetAccessibility.metric(label: slot.displayName(), values: [
			data.plan, data.unconfirmed, data.age, data.failure, data.reason, data.detail,
		] + windows + [data.spokenLogin])
	}

	private func windowRows(_ data: QuotaBlockContent, metrics: QuotaBlockMetrics, width: CGFloat, id: String) -> some View {
		let below = QuotaWidgetFit.sourcesBelow(data.windows, style: metrics.style, width: width)
		return VStack(alignment: .leading, spacing: metrics.style.spacing) {
			ForEach(data.windows) { window in
				if metrics.style == .headline {
					headlineRow(window, size: metrics.headline, sourceBelow: metrics.headlineSourceBelow, id: id)
				} else {
					row(window, style: metrics.style, sourceBelow: below.contains(window.id), id: id)
				}
			}
		}
	}

	private func headlineRow(_ window: QuotaWindowReadout, size: CGFloat, sourceBelow: Bool, id: String) -> some View {
		let key = "\(id).\(window.id)"
		return VStack(alignment: .leading, spacing: 4) {
			HStack(alignment: .lastTextBaseline, spacing: QuotaWidgetFit.headlineSpacing) {
				VStack(alignment: .leading, spacing: 0) {
					HStack(alignment: .firstTextBaseline, spacing: QuotaWidgetFit.headlineMarkSpacing) {
						if sourceBelow {
							windowLabel(window.spanName, font: QuotaWidgetFit.headlineNameFont, weight: .semibold, id: "name.\(key)").fixedSize()
						} else {
							fullName(window, font: QuotaWidgetFit.headlineNameFont, key: key)
						}
						mark(window, key: key)
					}
					if sourceBelow, !window.label.isEmpty {
						HStack(alignment: .firstTextBaseline, spacing: QuotaWidgetFit.headlineMarkSpacing) {
							windowLabel(window.label, font: QuotaWidgetFit.headlineDetailFont, id: "source.\(key)")
							resetLabel(window.reset, font: QuotaWidgetFit.headlineDetailFont, key: key)
						}
					} else {
						resetLabel(window.resetSentence, key: key)
					}
				}
				.frame(maxWidth: .infinity, alignment: .leading)
				readout(window, font: size, key: key)
			}
			.frame(height: QuotaWidgetFit.lineHeight(size), alignment: .bottom)
			bar(window, height: QuotaRowStyle.headline.bar, key: key)
		}
		.background(quotaGeometry("row.\(key)"))
		.quotaWindowAccessibility(window.accessibility(), id: key)
	}

	private func row(_ window: QuotaWindowReadout, style: QuotaRowStyle, sourceBelow: Bool, id: String) -> some View {
		let key = "\(id).\(window.id)"
		return VStack(alignment: .leading, spacing: style.lineSpacing) {
			HStack(spacing: QuotaWidgetFit.rowSpacing) {
				if style.showsReadingAge || window.previous != nil {
					HStack(spacing: QuotaWidgetFit.rowSpacing) { rowName(window, style: style, showsSource: !sourceBelow, key: key) }
						.frame(maxWidth: .infinity, alignment: .leading)
				} else {
					rowName(window, style: style, showsSource: true, key: key)
					rowTrack(window, style: style, key: key).frame(minWidth: 32)
					resetLabel(window.reset, font: style.font, key: key)
				}
				if let previous = window.previous {
					previousLabel(previous, font: style.percentageFont, key: key)
				} else {
					readout(window, font: style.percentageFont, key: key)
				}
			}
			.frame(height: style == .smallSingleLine ? style.rowHeight : QuotaRowStyle.nameLine)
			if style.showsReadingAge {
				HStack(spacing: QuotaWidgetFit.rowSpacing) {
					if sourceBelow, let source = window.source { windowLabel(source, font: 11, id: "source.\(key)") }
					readingAge(window.age, id: "age.\(key)")
					if window.previous == nil {
						rowTrack(window, style: style, key: key).frame(minWidth: 24)
						resetLabel(window.reset, key: key)
					}
				}
				.frame(height: QuotaRowStyle.detailLine)
			}
		}
		.background(quotaGeometry("row.\(key)"))
		.quotaWindowAccessibility(window.accessibility(), id: key)
	}

	@ViewBuilder
	private func rowName(_ window: QuotaWindowReadout, style: QuotaRowStyle, showsSource: Bool, key: String) -> some View {
		if let span = window.span {
			// The span tells a client's windows apart and is never cut.
			windowLabel(span, font: style.font, id: "name.\(key)").fixedSize()
			if showsSource, let source = window.source {
				windowLabel(source, font: style.font, id: "source.\(key)").layoutPriority(1)
			}
		} else {
			windowLabel(window.name, font: style.font, id: "name.\(key)").layoutPriority(1)
		}
		mark(window, key: key)
	}

	/// The full name of the one window a block shows. Short of room the source
	/// gives way; a known span is never cut.
	@ViewBuilder
	private func fullName(_ window: QuotaWindowReadout, font: CGFloat, key: String) -> some View {
		if window.span == nil {
			windowLabel(window.name, font: font, weight: .semibold, id: "name.\(key)")
		} else {
			ViewThatFits(in: .horizontal) {
				windowLabel(window.name, font: font, weight: .semibold, id: "name.\(key)")
				if window.label.isEmpty {
					windowLabel(window.spanName, font: font, weight: .semibold, id: "name.\(key)").fixedSize()
				} else {
					HStack(spacing: 0) {
						windowLabel(window.label, font: font, weight: .semibold, id: "source.\(key)")
						windowLabel(QuotaWindowReadout.separator + window.spanName, font: font, weight: .semibold, id: "name.\(key)").fixedSize()
					}
				}
			}
		}
	}

	private func windowLabel(_ text: String, font: CGFloat, weight: Font.Weight = .regular, id: String) -> some View {
		Text(verbatim: text).quotaFont(font, weight: weight, id: id).foregroundStyle(.primary)
			.lineLimit(1).truncationMode(.tail)
			.background(quotaGeometry(id))
	}

	@ViewBuilder
	private func mark(_ window: QuotaWindowReadout, key: String) -> some View {
		if let state = window.state { notice(WidgetCopy.text(state.titleKey), font: 10, id: "mark.\(key)") }
	}

	private func previousLabel(_ text: String, font: CGFloat, key: String) -> some View {
		Text(text).quotaFont(font, weight: .semibold, id: "previous.\(key)").foregroundStyle(.secondary)
			.monospacedDigit().lineLimit(1).fixedSize()
			.background(quotaGeometry("previous.\(key)"))
	}

	private func readout(_ window: QuotaWindowReadout, font: CGFloat, key: String) -> some View {
		ShareReadout(share: window.share, markerFontID: "marker.\(key)")
			.quotaFont(font, weight: .semibold, id: "percent.\(key)")
			.foregroundStyle(WidgetPalette.quotaDigits(window.tone, colorScheme))
			.background(quotaGeometry("percent.\(key)"))
	}

	/// The track begins where the text above it does; the mark of a share too
	/// small to draw stands in the margin before it.
	private func bar(_ window: QuotaWindowReadout, height: CGFloat, margin: CGFloat = 0, key: String) -> some View {
		ShareTrack(share: window.share, tone: window.state == .expired
			? WidgetPalette.trackOutline(colorScheme) : WidgetPalette.quotaFill(window.tone, colorScheme))
			.padding(.leading, margin - 7)
			.frame(height: height)
			.background(quotaGeometry("bar.\(key)"))
	}

	private func rowTrack(_ window: QuotaWindowReadout, style: QuotaRowStyle, key: String) -> some View {
		let tiny = window.share.percent.map { $0 > 0 && $0 < 1 } == true
		return bar(window, height: style.bar, margin: tiny ? 4 : 0, key: key)
	}

	private func resetLabel(_ text: String, font: CGFloat = 11, key: String) -> some View {
		Text(text).quotaFont(font, id: "reset.\(key)").foregroundStyle(.secondary)
			.monospacedDigit().lineLimit(1).fixedSize()
			.background(quotaGeometry("reset.\(key)"))
	}

	private func smallBlock(_ slot: PresentedQuotaClient, data: QuotaBlockContent) -> some View {
		ViewThatFits(in: .vertical) {
			smallContent(slot, data: data, condensed: false)
			smallContent(slot, data: data, condensed: true)
		}
		.frame(maxWidth: .infinity, alignment: .leading)
		.quotaBlockAccessibility(accessibility(slot, data: data), id: slot.id)
		.preference(key: QuotaShownWindowsPreferenceKey.self, value: [slot.id: data.windows.map(\.id)])
	}

	/// `condensed` puts the plan beside the window's name, for a card whose
	/// footer needs a second line.
	private func smallContent(_ slot: PresentedQuotaClient, data: QuotaBlockContent, condensed: Bool) -> some View {
		VStack(alignment: .leading, spacing: data.windows.first?.previous == nil ? 1 : 3) {
			if let reason = data.reason {
				if slot.unrecognizedChoice {
					Text(slot.displayName()).font(.system(size: 12, weight: .semibold)).accessibilityHidden(true)
				}
				status(reason, detail: data.detail, id: slot.id)
			} else if let window = data.windows.first {
				let key = "\(slot.id).\(window.id)"
				if let plan = data.plan, !condensed { smallPlan(plan, id: slot.id) }
				HStack(alignment: .firstTextBaseline, spacing: 5) {
					fullName(window, font: 11, key: key).layoutPriority(1)
					if let plan = data.plan, condensed {
						Spacer(minLength: 0)
						smallPlan(plan, id: slot.id)
					}
				}
				.frame(height: 14)
				smallReading(window, compact: data.login != nil || data.unconfirmed != nil || data.plan != nil || window.state != nil, key: key)
			}
			if let unconfirmed = data.unconfirmed {
				notice(unconfirmed, font: 11, id: "unconfirmed.\(slot.id)").frame(height: 12)
			}
			if data.login != nil { loginLine(data, inline: false, id: slot.id) }
		}
		.frame(maxWidth: .infinity, alignment: .leading)
	}

	private func smallPlan(_ plan: String, id: String) -> some View {
		Text(verbatim: plan).quotaFont(11, id: "plan.\(id)").foregroundStyle(.secondary)
			.lineLimit(1).truncationMode(.tail).frame(height: 14)
			.background(quotaGeometry("plan.\(id)"))
	}

	private func smallReading(_ window: QuotaWindowReadout, compact: Bool, key: String) -> some View {
		VStack(alignment: .leading, spacing: window.previous == nil ? 1 : 3) {
			if let previous = window.previous {
				Text(WidgetCopy.text(QuotaWindowState.pending.titleKey)).quotaFont(13, weight: .semibold, id: "mark.\(key)")
					.lineLimit(1).frame(height: 16).background(quotaGeometry("mark.\(key)"))
				previousLabel(previous, font: 12, key: key).frame(height: 15)
			} else {
				HStack(alignment: .firstTextBaseline, spacing: 4) {
					readout(window, font: compact ? 26 : 32, key: key)
					if compact, let eta = window.eta {
						Spacer(minLength: 0)
						resetLabel(eta, key: key)
					}
				}
				.frame(height: compact ? 26 : 34)
				bar(window, height: 7, key: key)
				if window.state != nil || compact && window.eta == nil {
					HStack(spacing: 5) {
						mark(window, key: key)
						if window.eta == nil { resetLabel(window.resetSentence, key: key) }
					}
					.frame(height: 13)
				}
				if !compact { resetLabel(window.resetSentence, key: key).frame(height: 14) }
			}
		}
		.quotaWindowAccessibility(window.accessibility(), id: key)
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
/// Rows mark the time left as a countdown; without a reported reset they say so.
func quotaResetLabel(_ window: AppGroupQuotaWindow, now: Date, bundle: Bundle? = nil) -> String {
	quotaTimeLeft(window, now: now).map { "↻ \($0)" } ?? WidgetCopy.text("Reset unknown", bundle: bundle)
}

func quotaResetSentence(_ window: AppGroupQuotaWindow, now: Date, bundle: Bundle? = nil) -> String {
	quotaTimeLeft(window, now: now).map { WidgetCopy.format("resets in %@", value: $0, bundle: bundle) }
		?? WidgetCopy.text("Reset unknown", bundle: bundle)
}

func quotaTimeLeft(_ window: AppGroupQuotaWindow, now: Date) -> String? {
	window.periodEnd == nil ? nil : window.resetsAt.flatMap { quotaResetETA($0, now: now) }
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
	let qualifiers: [WidgetQualifier]
	var fixedText: String? = nil
	var lineLimit = 1
	var period: String? = nil
	var failureAccessibilityNode: WidgetFailureAccessibilityNode? = nil
	var failureGeometryRole: WidgetFailureAccessibilityRole? = nil

	var body: some View {
		let presentation = WidgetFooterPresentation(
			qualifiers: qualifiers, relativeTime: relativeTime(),
			unavailableText: fixedText ?? (entry.kind == .quota ? WidgetCopy.text("Unavailable") : nil)
		)
		Group {
			if entry.kind == .quota {
				footerLine(presentation, updateText: presentation.updateText)
					.font(.system(size: 11))
					.lineLimit(lineLimit)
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
		.padding(.top, 3)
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
		let source = entry.kind == .quota ? nil : entry.snapshot?.generatedAt
		guard let generatedAt = source,
			let generated = WidgetTimelinePolicy.date(generatedAt),
			entry.presentationDate.timeIntervalSince(generated) >= 60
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
		guard case let .value(scope, count, unknownCount, retainedAt) = row else {
			return WidgetCopy.text("Session scope unavailable", bundle: bundle)
		}
		let unknown = unknownCount.map { WidgetFormat.sessionCount($0, locale: locale) } ?? "—"
		let figures = "\(scopeShort(scope, bundle: bundle)) \(WidgetFormat.sessionCount(count, locale: locale)) \(WidgetCopy.text(count == 1 ? "session" : "sessions", bundle: bundle)) · \(WidgetCopy.text("Unknown", bundle: bundle)) \(unknown)"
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
			SessionScopeLine(row: model.sessionScopeRow, period: model.entry.period, now: model.now)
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
			SessionScopeLine(row: model.sessionScopeRow, period: model.entry.period, now: model.now)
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
		let hasMappings = coverage.pricing?.mappedIdentifiers.isEmpty == false
		// A mapped label can move the track below its readout. Let the
		// spacer absorb that height before compressing surrounding text.
		return VStack(alignment: .leading, spacing: hasMappings ? 0 : 3) {
			VStack(alignment: .leading, spacing: 3) {
				if model.trustTiers.isEmpty { qualityUnavailable }
				ForEach(model.trustTiers) { tier in
					qualityRow(tier, label: quality(tier.quality), trackHeight: 4)
				}
			}
			Spacer(minLength: 0)
			VStack(alignment: .leading, spacing: 3) {
				PricingCoverage(coverage: coverage)
				if model.trustCostIncomplete {
					incompleteCost
				}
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
				if let pricing = coverage.pricing, !pricing.mappedIdentifiers.isEmpty {
					PricingBasisNote(pricing: pricing, coverage: coverage, showsCoverage: model.trustProviders.isEmpty)
					if !pricing.incomplete, model.trustCostIncomplete { incompleteCost }
				} else {
					PricingCoverage(coverage: coverage)
					if let pricing = coverage.pricing, pricing.incomplete {
						UnpricedNote(pricing: pricing, countText: coverage.unpricedText())
					} else if model.trustCostIncomplete {
						incompleteCost
					}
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
		let label = Text(coverage.label())
		let percent = ShareReadout(share: coverage.share)
			.font(.system(size: 12, weight: .semibold))
			.foregroundStyle(tone)
		let track = ShareTrack(share: coverage.share, tone: tone).frame(width: 56, height: 6)
		ViewThatFits(in: .horizontal) {
			HStack(spacing: 5) {
				label.fixedSize(horizontal: true, vertical: false)
				Spacer(minLength: 3)
				percent
				track
			}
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

private struct PricingBasisNote: View {
	@Environment(\.colorScheme) private var colorScheme
	let pricing: WidgetTrustPricing
	let coverage: WidgetTrustCoverage
	let showsCoverage: Bool

	var body: some View {
		ViewThatFits(in: .vertical) {
			note(4)
			note(3)
			note(2)
		}
	}

	private func note(_ rows: Int) -> some View {
		let basis = pricing.basis(rows: rows)
		let tone = basis.incomplete ? WidgetPalette.usageWarning(colorScheme) : WidgetPalette.usageModel(0, colorScheme)
		return VStack(alignment: .leading, spacing: 1) {
			HStack(alignment: .firstTextBaseline) {
				Text(basis.title).foregroundStyle(tone)
				Spacer(minLength: 3)
				if showsCoverage {
					ShareReadout(share: coverage.share).font(.system(size: 12, weight: .semibold)).foregroundStyle(tone)
				}
			}
			.widgetAccessibility(WidgetAccessibility.metric(label: basis.title, values: [
				showsCoverage ? coverage.share.accessibilityText(unknown: coverage.unknownReason()) : nil,
				coverage.unpricedText(),
			]))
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
	let countText: String?
	private var first: String {
		pricing.unpricedIdentifiers.first.map { pricing.unpricedLabel($0) } ?? "—"
	}
	var body: some View {
		VStack(alignment: .leading, spacing: 1) {
			HStack {
				Text(WidgetCopy.text("Unpriced identifiers")).foregroundStyle(WidgetPalette.usageWarning(colorScheme))
				Spacer(minLength: 3)
				if let countText { Text(countText).foregroundStyle(.secondary) }
			}
			Text(first).font(.system(size: 12, weight: .semibold)).lineLimit(pricing.unpricedReasons.isEmpty ? 1 : nil)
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
