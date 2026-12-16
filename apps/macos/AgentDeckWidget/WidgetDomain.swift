import AppKit
import Foundation
import SwiftUI
import WidgetKit

enum AgentDeckWidgetKind: String, CaseIterable, Codable, Sendable {
	case magnitude
	case composition
	case trust
	case rhythm
	case quota
	case clientComparison

	var titleKey: String {
		switch self {
		case .magnitude: "Magnitude"
		case .composition: "Composition"
		case .trust: "Trust"
		case .rhythm: "Rhythm"
		case .quota: "Quota"
		case .clientComparison: "Client comparison"
		}
	}

	var emptyKey: String {
		switch self {
		case .magnitude: "No spend in this period"
		case .composition: "No model usage in this period"
		case .trust: "No attribution data"
		case .rhythm: "No activity in the last 30 days"
		case .quota: "No quota window to show"
		case .clientComparison: "Usage data unavailable for this client"
		}
	}
}

enum WidgetSurfaceState: Equatable, Sendable {
	case placeholder
	case data
	case unavailable
}

struct WidgetLoadFailurePresentation: Equatable, Sendable {
	let titleKey: String
	let footerKey: String
}

extension WidgetLoadFailure {
	var presentation: WidgetLoadFailurePresentation {
		switch self {
		case .missing:
			WidgetLoadFailurePresentation(titleKey: "No Widget data yet", footerKey: "Open AgentDeck to refresh")
		case .containerUnavailable:
			WidgetLoadFailurePresentation(titleKey: "Widget storage unavailable", footerKey: "Open AgentDeck to retry")
		case .unreadable:
			WidgetLoadFailurePresentation(titleKey: "Widget data could not be read", footerKey: "Will retry on the next refresh")
		case .unsupportedSchemaVersion:
			WidgetLoadFailurePresentation(titleKey: "Widget data is from a newer AgentDeck", footerKey: "Upgrade AgentDeck to refresh")
		}
	}
}

enum WidgetQualifier: String, CaseIterable, Equatable, Sendable {
	case partial
	case aging
	case old
	case stale
	case incompleteCost
	case noEstimate
	case empty

	var titleKey: String {
		switch self {
		case .partial: "Some data unavailable"
		case .aging: "Updated over 15 minutes ago"
		case .old: "Updated over 6 hours ago"
		case .stale: "Stale"
		case .incompleteCost: "Cost incomplete"
		case .noEstimate: "No estimate"
		case .empty: "No activity"
		}
	}
}

struct WidgetFooterPresentation: Equatable {
	let updateText: String
	let qualifierText: String
	let isOld: Bool

	init(qualifiers: [WidgetQualifier], relativeTime: String?, unavailableText: String? = nil, bundle: Bundle? = nil) {
		isOld = qualifiers.contains(.old) || qualifiers.contains(.stale)
		if let unavailableText {
			updateText = unavailableText
		} else if let relativeTime {
			updateText = WidgetCopy.format(
				qualifiers.contains(.old) ? "Last updated %@" : "Updated %@",
				value: relativeTime,
				bundle: bundle
			)
		} else {
			updateText = WidgetCopy.text("Updated now", bundle: bundle)
		}
		qualifierText = qualifiers
			.filter { $0 != .aging && $0 != .old }
			.map { WidgetCopy.text($0.titleKey, bundle: bundle) }
			.joined(separator: " · ")
	}
}

struct QuotaWidgetSelection: Equatable {
	let primary: QuotaWidgetClient?
	let secondary: QuotaWidgetSecondaryClient?

	init(primary: QuotaWidgetClient? = .codex, secondary: QuotaWidgetSecondaryClient? = .claude) {
		self.primary = primary
		self.secondary = secondary
	}

	var primaryClient: WidgetClient? { (primary ?? .codex).widgetClient }
	var containsUnrecognizedChoice: Bool { primary == .unrecognized || secondary == .unrecognized }

	/// A nil client in S/M/L keeps an invalid choice in its original slot.
	func clients(family: WidgetFamily) -> [WidgetClient?] {
		switch family {
		case .systemSmall, .systemMedium:
			return [primaryClient]
		case .systemLarge:
			// A public nil does not identify an earlier editor or a saved default.
			guard let secondary, secondary != .none else { return [primaryClient] }
			let second = secondary.widgetClient
			return second != nil && primaryClient == second ? [primaryClient] : [primaryClient, second]
		case .systemExtraLarge:
			let ordered = [primary?.widgetClient, secondary?.widgetClient].compactMap { $0 }
			return (ordered + QuotaWidgetClient.allCases.compactMap(\.widgetClient)).reduce(into: []) { result, client in
				if !result.contains(client) { result.append(client) }
			}
		default:
			return []
		}
	}
}

struct PresentedQuotaClient: Identifiable {
	let id: String
	let client: WidgetClient?
	let access: AppGroupQuotaAccess
	var unrecognizedChoice = false

	var record: AppGroupQuotaClient? {
		guard case let .record(record) = access else { return nil }
		return record
	}

	var windows: [AppGroupQuotaWindow] { record?.readableWindows ?? [] }

	func displayName(bundle: Bundle? = nil) -> String {
		unrecognizedChoice ? WidgetCopy.text("Unknown client", bundle: bundle) : WidgetCopy.quotaClient(client, bundle: bundle)
	}

	var status: WidgetQuotaStatus? {
		if unrecognizedChoice { return .unrecognizedChoice }
		switch access {
		case .unavailable: return .unavailable
		case .notRead: return .notRead
		case .notSelected: return .notSelected
		case let .record(record):
			if let context = record.quotaContext.value { return .discarded(context.reason) }
			return windows.isEmpty ? .missing(quotaClientReason(record)) : nil
		}
	}
}

enum WidgetQuotaStatus: Equatable {
	case unrecognizedChoice
	case unavailable
	case notRead
	case notSelected
	case missing(DesktopQuotaReasonV1)
	case discarded(DesktopQuotaContextV1.Reason)

	var titleKey: String {
		switch self {
		case .unrecognizedChoice: "The saved client choice was not recognized"
		case .unavailable: "Unavailable"
		case .notRead: "Not read"
		case .notSelected: "Not selected in Settings"
		case let .missing(reason): quotaReasonTextKey(reason)
		case .discarded: "Discarded"
		}
	}

	var detailKey: String? {
		guard case let .discarded(reason) = self else { return nil }
		return switch reason {
		case .contextChanged: "Sign-in changed"
		case .identityKeyReset: "Prior quota unlinked"
		case .signedOut: "Not signed in to a subscription"
		case .nonSubscription: "Not a subscription sign-in"
		case .unrecognized: "Data unavailable"
		}
	}
}

struct WidgetQuotaReadingTime: Equatable {
	let observedAt: String?
	let hasUnknownTime: Bool

	static func oldest(_ readings: [Self]) -> Self {
		let oldest = readings.compactMap { reading in
			reading.observedAt.flatMap { stamp in WidgetTimelinePolicy.date(stamp).map { (stamp, $0) } }
		}.min { $0.1 < $1.1 }
		return Self(observedAt: oldest?.0, hasUnknownTime: readings.contains(where: \.hasUnknownTime))
	}
}

func quotaClientReason(_ client: AppGroupQuotaClient) -> DesktopQuotaReasonV1 {
	if !client.applicable { return client.applicableReason ?? .notOfficial }
	if let failure = client.failure { return failure }
	return client.observedAt != nil ? .notReported : .neverProbed
}

func quotaReasonTextKey(_ reason: DesktopQuotaReasonV1) -> String {
	switch reason {
	case .probeDisabled: "Not read"
	case .notOfficial: "Not applicable"
	case .neverProbed: "Quota not observed yet"
	case .signedOut: "Not signed in to a subscription"
	case .nonSubscription: "Not a subscription sign-in"
	case .routeConflict, .routeUnknown: "Personal subscription quota is unavailable for this route"
	default: "Unavailable"
	}
}

struct AgentDeckWidgetEntry: TimelineEntry {
	let date: Date
	let outcome: WidgetLoadOutcome
	let kind: AgentDeckWidgetKind
	let client: WidgetClient
	let period: WidgetPeriod
	let quotaSelection: QuotaWidgetSelection

	#if DEBUG
	var acceptanceInstant: Date?
	#endif

	var presentationDate: Date {
		#if DEBUG
		if let acceptanceInstant { return acceptanceInstant }
		#endif
		return date
	}

	var surfaceModel: WidgetSurfaceModel { WidgetSurfaceModel(entry: self, now: presentationDate) }

	var snapshot: WidgetDesktopSnapshotV1? {
		guard case let .loaded(snapshot) = outcome else { return nil }
		return snapshot
	}

	var isPlaceholder: Bool { outcome == .placeholder }

	init(
		date: Date, outcome: WidgetLoadOutcome, kind: AgentDeckWidgetKind, client: WidgetClient, period: WidgetPeriod,
		quotaSelection: QuotaWidgetSelection? = nil
	) {
		self.date = date
		self.outcome = outcome
		self.kind = kind
		self.client = client
		self.period = period
		self.quotaSelection = quotaSelection ?? QuotaWidgetSelection(
			primary: client == .all ? nil : QuotaWidgetClient(rawValue: client.rawValue)
		)
	}

	func at(_ date: Date) -> Self {
		let entry = Self(date: date, outcome: outcome, kind: kind, client: client, period: period, quotaSelection: quotaSelection)
		#if DEBUG
		return entry.withClock(acceptanceInstant)
		#else
		return entry
		#endif
	}

	#if DEBUG
	func withClock(_ instant: Date?) -> Self {
		var copy = self
		copy.acceptanceInstant = instant
		return copy
	}
	#endif

	init(
		date: Date,
		snapshot: WidgetDesktopSnapshotV1?,
		kind: AgentDeckWidgetKind,
		client: WidgetClient,
		period: WidgetPeriod,
		isPlaceholder: Bool,
		quotaSelection: QuotaWidgetSelection? = nil
	) {
		self.init(
			date: date,
			outcome: isPlaceholder ? .placeholder : snapshot.map(WidgetLoadOutcome.loaded) ?? .failed(.unreadable(category: .decode)),
			kind: kind,
			client: client,
			period: period,
			quotaSelection: quotaSelection
		)
	}
}

enum WidgetSessionScopeRow: Equatable, Sendable {
	case unavailable
	/// `retainedAt` is the summary's own success time when it is not this
	/// snapshot's current answer: the host kept it (stale) after a later batch
	/// failed, or it is older than the snapshot that carries it. The row then
	/// shows that age itself, because the footer's time belongs to the newer
	/// usage snapshot. nil means the summary is as current as the snapshot.
	case value(scope: DesktopSessionScopeV1, count: Int, unknownCount: Int?, retainedAt: Date?)
}

struct WidgetSurfaceModel {
	let entry: AgentDeckWidgetEntry
	let now: Date

	var surface: WidgetSurfaceState {
		switch entry.outcome {
		case .placeholder: return .placeholder
		case .failed: return .unavailable
		case .loaded: break
		}
		guard let snapshot = entry.snapshot else { return .unavailable }
		if entry.kind == .clientComparison { return .data }
		if entry.kind == .quota { return snapshot.subscription.available ? .data : .unavailable }
		guard snapshot.usage.available, snapshot.usage.presentation.available, scope != nil else { return .unavailable }
		return .data
	}

	var loadFailure: WidgetLoadFailure? {
		guard case let .failed(failure) = entry.outcome else { return nil }
		return failure
	}

	var scope: DesktopUsageScopeV1? {
		entry.snapshot?.usage.presentation.scopes.first { $0.client == entry.client.rawValue }
	}

	var period: DesktopUsagePeriodV1? {
		let requested = entry.kind == .trust ? WidgetPeriod.today : entry.kind == .rhythm ? .thirtyDays : entry.period
		guard let scope, scope.periods.available else { return nil }
		return scope.periods.items.first { $0.period == requested.rawValue }
	}

	func modelDisplay(_ item: DesktopPresentationModelV1) -> DesktopPresentationModelDisplay {
		item.display(inScope: entry.client.rawValue)
	}

	func modelShare(_ item: DesktopPresentationModelV1, period: DesktopUsagePeriodV1) -> WidgetShare {
		let reported = WidgetShare(item.share)
		let total = period.totals.tokens
		// The producer rounds the reported share to two decimals. Keep nil
		// as missing and use the original counts when the ratio is available.
		guard reported.percent != nil, total > 0, (0 ... total).contains(item.value.tokens) else { return reported }
		return WidgetShare(part: item.value.tokens, total: total)
	}

	/// The session row of this entry's actual client and period. Only an
	/// accepted summary for exactly that client and period is shown; a legacy
	/// file, an invalid or unavailable summary, a missing, duplicated or
	/// mismatched item all leave the row unavailable rather than borrowing
	/// another window's figure or the legacy all-session total.
	var sessionScopeRow: WidgetSessionScopeRow {
		guard let snapshot = entry.snapshot, case let .present(set) = snapshot.sessionScopeSummary else {
			return .unavailable
		}
		let matches = set.items.filter { $0.client == entry.client.rawValue && $0.period == entry.period.rawValue }
		guard matches.count == 1, let value = matches[0].value else { return .unavailable }
		let snapshotTime = WidgetTimelinePolicy.date(snapshot.generatedAt)
		let olderThanSnapshot = snapshotTime.map { $0.timeIntervalSince(value.generatedAt) >= Self.sessionScopeTimeTolerance } ?? true
		return .value(
			scope: value.scope, count: value.count, unknownCount: value.unknownCount,
			retainedAt: set.stale || olderThanSnapshot ? value.generatedAt : nil
		)
	}

	/// A summary older than its snapshot by less than this is that snapshot's
	/// answer (clock granularity between the two producers), not a retained
	/// age. A batch collected for a snapshot is read after it, so is newer.
	static let sessionScopeTimeTolerance: TimeInterval = 60

	var qualifiers: [WidgetQualifier] {
		qualifiers(family: .systemLarge)
	}

	var usageAge: WidgetUsageAge {
		WidgetUsageAge(generatedAt: entry.snapshot.flatMap { DesktopTimestamp.date(from: $0.generatedAt) }, now: now)
	}

	var comparison: WidgetClientComparison {
		let usage = entry.snapshot?.usage
		return WidgetClientComparison(
			available: usage?.available ?? false, presentation: usage?.presentation ?? .unavailable,
			from: usage?.from, to: usage?.to, period: WidgetClientComparison.Period(rawValue: entry.period.rawValue) ?? .today
		)
	}

	func qualifiers(family: WidgetFamily) -> [WidgetQualifier] {
		guard surface == .data, let snapshot = entry.snapshot else { return [] }
		var result = [WidgetQualifier]()
		let quota = entry.kind == .quota ? presentedQuotaClients(family: family) : []
		if snapshot.partial || quota.contains(where: { !$0.windows.isEmpty && $0.record?.failure != nil }) {
			result.append(.partial)
		}
		if entry.kind == .quota {
			if quota.contains(where: { !$0.windows.isEmpty && $0.record?.stale == true }) {
				result.append(.stale)
			}
		} else {
			switch usageAge {
			case .old: result.append(.old)
			case .aging: result.append(.aging)
			case .current, .unknown: break
			}
		}
		if entry.kind == .magnitude, let totals = period?.totals, let qualifier = WidgetMagnitudePrice(totals).qualifier {
			result.append(qualifier)
		}
		if entry.kind != .quota, isEmpty(family: family) {
			result.append(.empty)
		}
		return result
	}

	func isEmpty(family: WidgetFamily) -> Bool {
		if entry.kind == .quota { return presentedQuotaClients(family: family).allSatisfy(\.windows.isEmpty) }
		guard let scope else { return false }
		switch entry.kind {
		case .magnitude:
			guard let period else { return false }
			return period.totals.tokens == 0 && period.totals.sessions == 0
		case .composition:
			guard let period else { return false }
			return period.models.isEmpty || period.models.allSatisfy { $0.value.tokens == 0 }
		case .trust:
			let current = scope.quality.items.filter { $0.period == WidgetPeriod.today.rawValue && $0.provider == nil }
			return scope.quality.available && (current.isEmpty || current.flatMap(\.tiers).allSatisfy { $0.value.tokens == 0 })
		case .rhythm:
			return scope.rhythm.available && (scope.rhythm.activeDays == 0 || scope.rhythm.intensities.allSatisfy { $0 == 0 })
		case .quota, .clientComparison:
			return false
		}
	}

	func presentedQuotaClients(family: WidgetFamily) -> [PresentedQuotaClient] {
		let selection = entry.quotaSelection
		return selection.clients(family: family).enumerated().map { index, client in
			let access = client.flatMap { entry.snapshot?.subscription.quotaAccess(for: $0.rawValue) } ?? .unavailable
			let unrecognized = client == nil && (index == 0 ? selection.primary == .unrecognized : selection.secondary == .unrecognized)
			return PresentedQuotaClient(
				id: client?.rawValue ?? "unavailable.\(index)", client: client, access: access, unrecognizedChoice: unrecognized
			)
		}
	}

	func quotaFooterStatus(family: WidgetFamily) -> WidgetQuotaStatus? {
		let slots = presentedQuotaClients(family: family)
		guard slots.allSatisfy(\.windows.isEmpty) else { return nil }
		return slots.compactMap(\.status).first
	}

	/// The plan a large block names beside its client, by the menu bar's rule:
	/// the quota side's plan, else the confirmed, current sign-in's one value
	/// while there is quota for it to be confirmed against.
	/// The sign-in's stops being true at `expires`.
	func quotaPlan(_ slot: PresentedQuotaClient, family: WidgetFamily) -> (name: String, expires: Date?)? {
		guard family == .systemLarge || family == .systemExtraLarge,
			!slot.windows.isEmpty, let client = slot.record else { return nil }
		switch client.planDisplay {
		case .absent:
			if let plan = client.plan { return (plan, nil) }
		case .null:
			break
		case let .value(plan):
			if plan.state == .known || plan.state == .rawOnly, let name = plan.shortName.value { return (name, nil) }
		}
		guard let name = client.eligibleIdentityPlan?.shortName.value,
			let until = client.identity.value?.currentUntil.value.flatMap(AppGroupQuotaClient.timestamp), entry.date < until
		else { return nil }
		return (name, until)
	}

	struct Login {
		let email: String
		let expires: Date
		let associationUnconfirmed: Bool
	}

	func quotaLogin(_ slot: PresentedQuotaClient, family: WidgetFamily) -> Login? {
		guard WidgetLayoutContract.quotaFamilies.contains(family), let client = slot.record,
			let expires = client.shownLoginDeadline, entry.date < expires,
			let id = client.identity.value, let email = id.emailMasked.value
		else { return nil }
		let unconfirmed = switch slot.client {
		case .antigravity: id.quotaAssociation.value != .confirmed || !client.attributionConfirmed
		case .codex: id.quotaAssociation.value != .confirmed
		default: id.quotaAssociation.value == .unconfirmed
		}
		return Login(email: email, expires: expires,
			associationUnconfirmed: client.quotaContext.value != nil || unconfirmed)
	}

	func quotaReadingTime(for slot: PresentedQuotaClient, family: WidgetFamily) -> WidgetQuotaReadingTime {
		let fallback = slot.record?.observedAt.flatMap { WidgetTimelinePolicy.date($0) == nil ? nil : $0 }
		let readings = quotaWindows(for: slot, family: family).map { window in
			let observed = window.observedAt.flatMap { WidgetTimelinePolicy.date($0) == nil ? nil : $0 } ?? fallback
			return WidgetQuotaReadingTime(observedAt: observed, hasUnknownTime: observed == nil)
		}
		return WidgetQuotaReadingTime.oldest(readings)
	}

	func quotaFooterReadingTime(family: WidgetFamily) -> WidgetQuotaReadingTime {
		WidgetQuotaReadingTime.oldest(presentedQuotaClients(family: family).map { quotaReadingTime(for: $0, family: family) })
	}

	func quotaWindows(for slot: PresentedQuotaClient, family: WidgetFamily) -> [AppGroupQuotaWindow] {
		guard family == .systemSmall else { return slot.windows }
		guard let tightest = QuotaWidgetFit.primary(slot.windows) else { return [] }
		if slot.client != .antigravity, let key = slot.record?.tightestWindowKey,
			let selected = slot.windows.first(where: { $0.key == key && $0.usedPercent == tightest.usedPercent }) {
			return [selected]
		}
		return [tightest]
	}

	func quotaNeedsAttribution(_ slot: PresentedQuotaClient) -> Bool {
		return !slot.windows.isEmpty && slot.record?.attributionConfirmed == false
	}

	func trendItems(family: WidgetFamily) -> [DesktopUsageDailyItemV1] {
		guard let daily = scope?.daily, daily.available else { return [] }
		return Array(daily.items.suffix(WidgetLayoutContract.bucketCount(family)))
	}

	func magnitudeTrend(family: WidgetFamily) -> WidgetMagnitudeTrend {
		WidgetMagnitudeTrend(items: trendItems(family: family))
	}

	var rhythmCalendar: WidgetRhythmCalendar {
		WidgetRhythmCalendar(items: trendItems(family: .systemLarge))
	}
}

/// One client block of a medium or large quota widget, as the layout sees it.
struct QuotaWindowReadout: Identifiable {
	let window: AppGroupQuotaWindow
	let name: String
	let span: String
	let reset: String
	let resetSentence: String

	var id: String { window.key }
	var share: WidgetShare { WidgetShare(percent: window.usedPercent) }

	func accessibility(bundle: Bundle? = nil) -> WidgetAccessibilityDescriptor {
		let percent = share.accessibilityText(unknown: WidgetCopy.text("Usage percentage unavailable", bundle: bundle), bundle: bundle)
		return WidgetAccessibility.metric(label: name, values: [percent, resetSentence])
	}
}

struct QuotaWindowGroup: Identifiable {
	let pool: String?
	let windows: [QuotaWindowReadout]

	var id: String { windows[0].id }

	static func groups(_ windows: [QuotaWindowReadout], client: WidgetClient?, bundle: Bundle? = nil) -> [Self] {
		guard client == .antigravity, windows.count >= 4 else {
			return windows.map { Self(pool: nil, windows: [$0]) }
		}
		func pool(_ readout: QuotaWindowReadout) -> String? {
			let window = readout.window
			guard window.source == .antigravityStatusLine || window.source == .antigravityQuota,
				window.windowMinutesReason == nil,
				window.windowMinutes == 300 || window.windowMinutes == 10080,
				let label = window.label, label == "Gemini" || label == "Claude and GPT"
			else { return nil }
			return label
		}
		let poolNames = windows.map(pool)
		// Even an ambiguous third row with the same label rules out pairing.
		let labelCounts = Dictionary(grouping: windows.compactMap(\.window.label), by: { $0 }).mapValues(\.count)
		var result: [Self] = []
		var index = 0
		while index < windows.count {
			let next = index + 1
			let current = windows[index]
			if let name = poolNames[index], labelCounts[name] == 2,
				next < windows.count, poolNames[next] == name,
				current.window.source == windows[next].window.source,
				current.window.windowMinutes != windows[next].window.windowMinutes
			{
				result.append(Self(pool: WidgetCopy.text(name, bundle: bundle), windows: [current, windows[next]]))
				index += 2
			} else {
				result.append(Self(pool: nil, windows: [current]))
				index += 1
			}
		}
		return result
	}
}

struct QuotaBlockContent {
	let windows: [QuotaWindowReadout]
	let groups: [QuotaWindowGroup]
	let title: String?
	let plan: String?
	let notes: String?
	let reason: String?
	let detail: String?
	let login: String?
	let loginNotice: String?
	let spokenLogin: String?

	var hasPairs: Bool { groups.contains { $0.pool != nil } }
}

enum QuotaRowStyle: Int {
	case headline, row, comfortable, vertical, paired, compact, groupedCompact, singleLine, smallSingleLine

	var groupsWindows: Bool { self == .paired || self == .vertical || self == .groupedCompact }
	var singleLine: Bool { self == .singleLine || self == .smallSingleLine }
	var font: CGFloat {
		switch self {
		case .headline, .row, .comfortable, .vertical: 12
		case .smallSingleLine: 10
		default: 11
		}
	}
	var percentageFont: CGFloat {
		switch self {
		case .row, .vertical: 15
		case .comfortable: 14
		case .singleLine, .smallSingleLine: 11
		default: 13
		}
	}
	var bar: CGFloat {
		switch self {
		case .headline: 8
		case .row, .vertical: 7
		case .comfortable: 6
		default: 5
		}
	}
	var rowHeight: CGFloat {
		switch self {
		case .row: 29
		case .comfortable: 25
		case .vertical: 40
		case .paired: 20
		case .compact: 21
		case .singleLine, .smallSingleLine: 15
		default: 22
		}
	}
	var poolTitleHeight: CGFloat { self == .paired ? 13 : QuotaWidgetFit.lineHeight(11) }
	var spacing: CGFloat {
		switch self {
		case .row: 7
		case .comfortable: 6
		case .vertical, .compact: 4
		case .smallSingleLine: 2
		default: 3
		}
	}
}

struct QuotaBlockMetrics {
	let style: QuotaRowStyle
	let height: CGFloat
	let headline: CGFloat
	let inlinePlan: Bool
	let inlineLoginNotice: Bool
}

enum QuotaWidgetFit {
	struct Plan {
		let blocks: [QuotaBlockMetrics]
		let fits: [Bool]
		let width: CGFloat
	}

	static let ruleWidth: CGFloat = 3
	static let blockInsets = EdgeInsets(top: 5, leading: 8, bottom: 5, trailing: 6)
	static let blockSpacing: CGFloat = 8
	static let sectionSpacing: CGFloat = 3

	static func contentWidth(_ width: CGFloat, family: WidgetFamily) -> CGFloat {
		guard family == .systemLarge || family == .systemExtraLarge else { return width }
		return max(0, width - ruleWidth - blockInsets.leading - blockInsets.trailing)
	}

	static func plan(_ blocks: [QuotaBlockContent], size: CGSize, family: WidgetFamily) -> Plan {
		let isXL = family == .systemExtraLarge
		let gaps = CGFloat(max(0, blocks.count - 1)) * blockSpacing
		let columnWidth = isXL ? max(0, size.width - gaps) / CGFloat(max(1, blocks.count)) : size.width
		let width = contentWidth(columnWidth, family: family)
		let height = max(0, size.height - (isXL ? 0 : gaps))
		let choices = blocks.map { block -> [QuotaBlockMetrics] in
			var styles: [QuotaRowStyle] = []
			if isXL {
				styles += [.vertical, block.hasPairs ? .groupedCompact : .compact]
			} else {
				styles += [.row, .comfortable]
				styles += block.hasPairs ? [.paired, .compact] : [.compact]
			}
			styles += [.singleLine, .smallSingleLine]
			let headlineSizes: [CGFloat] = isXL ? [40, 36, 32] : blocks.count == 1 ? [52, 48, 44, 40, 36] : [36, 32]
			let headlines = block.windows.count == 1 ? headlineSizes.map {
				metrics(block, style: .headline, width: width, family: family, headline: $0)
			} : []
			return headlines + styles.map { metrics(block, style: $0, width: width, family: family) }
		}
		let tightest = choices.compactMap(\.last)
		if isXL {
			let selected = zip(choices, tightest).map { options, fallback in options.first { $0.height <= height } ?? fallback }
			return Plan(blocks: selected, fits: selected.map { $0.height <= height }, width: columnWidth)
		}

		let combinations = choices.reduce([[]] as [[QuotaBlockMetrics]]) { partial, options in
			partial.flatMap { prefix in options.map { prefix + [$0] } }
		}
		if let selected = combinations.filter({ $0.reduce(0) { $0 + $1.height } <= height })
			.min(by: { score($0) < score($1) })
		{
			return Plan(blocks: selected, fits: selected.map { _ in true }, width: columnWidth)
		}
		// Preserve the input and expose a capacity conflict if the tightest
		// plan cannot fit the reported windows.
		return Plan(blocks: tightest, fits: tightest.map { _ in false }, width: columnWidth)
	}

	private static func score(_ blocks: [QuotaBlockMetrics]) -> (Int, Int, Int, Int) {
		let styles = blocks.map(\.style)
		let ranks = styles.map(\.rawValue)
		return (styles.count { $0 == .smallSingleLine }, styles.count(where: \.singleLine), ranks.max() ?? 0, ranks.reduce(0, +))
	}

	private static func metrics(
		_ block: QuotaBlockContent, style: QuotaRowStyle, width: CGFloat, family: WidgetFamily, headline: CGFloat = 0
	) -> QuotaBlockMetrics {
		let titled = block.title != nil
		let planWidth = measureWidth(block.title, font: 12, weight: .semibold) + measureWidth(block.plan, font: 11) + 4
		let inlinePlan = family != .systemExtraLarge || planWidth <= width
		let inlineLogin = measureWidth(block.login, font: 11) + measureWidth(block.loginNotice, font: 11) + 6 <= width
		var components: [CGFloat] = []
		if let title = block.title {
			let line = measureLines(title, width: width, font: 12, weight: .semibold)
			let plan = inlinePlan || block.plan == nil ? 0 : lineHeight(11)
			components.append(line + plan)
		}
		if let notes = block.notes { components.append(measureLines(notes, width: width, font: 11)) }
		if let reason = block.reason {
			components.append(measureLines(reason, width: width, font: 12, weight: .semibold)
				+ measureLines(block.detail, width: width, font: 11))
		} else if !block.windows.isEmpty {
			let rowHeight = style == .headline ? lineHeight(headline) + style.bar + 4 : style.rowHeight
			if style.groupsWindows {
				let heights = block.groups.map { group in
					let rows = style == .paired ? 1 : group.windows.count
					let barRows = CGFloat(rows) * rowHeight + CGFloat(rows - 1) * 2
					return barRows + (group.pool == nil ? 0 : style.poolTitleHeight + 1)
				}
				components.append(heights.reduce(0, +) + CGFloat(max(0, heights.count - 1)) * style.spacing)
			} else {
				components.append(CGFloat(block.windows.count) * rowHeight + CGFloat(block.windows.count - 1) * style.spacing)
			}
		}
		if block.login != nil {
			let notice = inlineLogin ? 0 : measureLines(block.loginNotice, width: width, font: 11)
			components.append(lineHeight(11) + notice + 1)
		}
		// SwiftUI rounds the title, notes and login text independently.
		let inset = titled ? blockInsets.top + blockInsets.bottom + 3 : 0
		let height = components.reduce(inset, +) + CGFloat(max(0, components.count - 1)) * sectionSpacing
		return QuotaBlockMetrics(style: style, height: height, headline: headline, inlinePlan: inlinePlan, inlineLoginNotice: inlineLogin)
	}

	static func lineHeight(_ size: CGFloat) -> CGFloat {
		let font = NSFont.systemFont(ofSize: size)
		return ceil(font.ascender - font.descender + font.leading)
	}

	static func measureWidth(_ value: String?, font: CGFloat, weight: NSFont.Weight = .regular) -> CGFloat {
		guard let value else { return 0 }
		let attributes = [NSAttributedString.Key.font: NSFont.systemFont(ofSize: font, weight: weight)]
		return ceil((value as NSString).size(withAttributes: attributes).width) + 1
	}

	private static func measureLines(_ value: String?, width: CGFloat, font: CGFloat, weight: NSFont.Weight = .regular) -> CGFloat {
		guard let value else { return 0 }
		let bounds = (value as NSString).boundingRect(
			with: CGSize(width: max(1, width), height: .greatestFiniteMagnitude),
			options: [.usesLineFragmentOrigin, .usesFontLeading],
			attributes: [.font: NSFont.systemFont(ofSize: font, weight: weight)]
		)
		return ceil(bounds.height)
	}

	static func primary(_ windows: [AppGroupQuotaWindow]) -> AppGroupQuotaWindow? {
		windows.max { ($0.usedPercent ?? -1) < ($1.usedPercent ?? -1) }
	}
}

enum WidgetLayoutContract {
	static let quotaFamilies: [WidgetFamily] = [.systemSmall, .systemMedium, .systemLarge, .systemExtraLarge]

	static func supportedFamilies(_ kind: AgentDeckWidgetKind) -> [WidgetFamily] {
		switch kind {
		case .quota: quotaFamilies
		case .clientComparison: [.systemExtraLarge]
		case .magnitude, .composition, .trust, .rhythm: [.systemSmall, .systemMedium, .systemLarge]
		}
	}

	static func presentationFamily(_ family: WidgetFamily, kind: AgentDeckWidgetKind, dynamicTypeSize: DynamicTypeSize) -> WidgetFamily {
		kind == .quota || kind == .clientComparison ? family : presentationFamily(family, dynamicTypeSize: dynamicTypeSize)
	}

	static func presentationFamily(_ family: WidgetFamily, dynamicTypeSize: DynamicTypeSize) -> WidgetFamily {
		guard dynamicTypeSize == .accessibility5 else { return family }
		switch family {
		case .systemLarge: return .systemMedium
		case .systemMedium: return .systemSmall
		default: return family
		}
	}

	static func canvas(_ family: WidgetFamily) -> CGSize {
		switch family {
		case .systemMedium: CGSize(width: 338, height: 155)
		case .systemLarge: CGSize(width: 338, height: 354)
		// Synthetic canvas used only by the native view tests.
		case .systemExtraLarge: CGSize(width: 720, height: 354)
		default: CGSize(width: 155, height: 155)
		}
	}

	/// The prototype defines each family as its own composition. Medium is not a
	/// stretched small Widget, and large is not a vertically padded medium one.
	static func sections(_ kind: AgentDeckWidgetKind, family: WidgetFamily) -> [String] {
		switch (kind, family) {
		case (.magnitude, .systemMedium): ["periods", "mini-bars", "date-axis"]
		case (.magnitude, .systemLarge): ["headline", "volume", "periods", "area", "date-axis", "statistics"]
		case (.magnitude, _): ["headline", "volume", "mini-bars"]
		case (.composition, .systemMedium): ["models", "share-tracks"]
		case (.composition, .systemLarge): ["models", "share-tracks", "token-mix", "clients"]
		case (.composition, _): ["eyebrow", "top-model", "headline-share", "share-track", "volume"]
		case (.trust, .systemMedium): ["quality", "share-tracks", "coverage"]
		case (.trust, .systemLarge): ["eyebrow", "headline", "quality", "providers", "pricing-summary"]
		case (.trust, _): ["eyebrow", "headline", "share-track", "support"]
		case (.rhythm, .systemMedium): ["hour-axis", "legend", "hour-grid"]
		case (.rhythm, .systemLarge): ["legend", "hour-axis", "hour-grid", "daily-grid", "day-statistics"]
		case (.rhythm, _): ["eyebrow", "active-days", "busiest"]
		case (.quota, .systemMedium): ["client", "windows", "attribution"]
		case (.quota, .systemLarge): ["clients", "windows", "attribution", "login"]
		case (.quota, .systemExtraLarge): ["clients", "windows", "attribution", "login"]
		case (.quota, _): ["client", "tightest-window", "attribution"]
		case (.clientComparison, .systemExtraLarge): ["clients", "tokens", "cost", "coverage", "trend"]
		case (.clientComparison, _): []
		}
	}

	static func sections(_ kind: AgentDeckWidgetKind) -> [String] {
		sections(kind, family: .systemLarge)
	}

	static func depth(_ kind: AgentDeckWidgetKind, family: WidgetFamily) -> Int {
		sections(kind, family: family).count
	}

	static func bucketCount(_ family: WidgetFamily) -> Int {
		switch family {
		case .systemMedium: 20
		case .systemLarge: 90
		default: 7
		}
	}
}

enum WidgetFormat {
	static func decimal(_ value: String?) -> Double {
		guard let value, let parsed = Double(value), parsed.isFinite else { return 0 }
		return parsed
	}

	static func cost(_ current: String?, known: String, incomplete: Bool) -> String {
		guard let value = Double(current ?? known), value.isFinite,
			!incomplete || value > 0 else { return "—" }
		return cost(value, incomplete: incomplete)
	}

	static func cost(_ value: Double, incomplete: Bool) -> String {
		let prefix = incomplete ? "≈" : ""
		if value >= 1_000 {
			return String(format: "%@$%.1fk", prefix, value / 1_000)
		}
		return String(format: "%@$%.2f", prefix, value)
	}

	/// A session count as shown: a localized integer below 10,000, compact
	/// above. The compact form never rounds down to a smaller-looking whole
	/// number's digits alone; `fullCount` is what VoiceOver reads.
	static func sessionCount(_ value: Int, locale: Locale = .current) -> String {
		value < 10_000
			? value.formatted(.number.locale(locale))
			: value.formatted(.number.notation(.compactName).precision(.fractionLength(0 ... 1)).locale(locale))
	}

	static func fullCount(_ value: Int, locale: Locale = .current) -> String {
		value.formatted(.number.locale(locale))
	}

	static func tokens(_ value: Int64) -> String {
		switch abs(value) {
		case 1_000_000...: String(format: "%.1fM", Double(value) / 1_000_000)
		case 1_000...: String(format: "%.1fk", Double(value) / 1_000)
		default: String(value)
		}
	}

	static func share(_ value: String?) -> String {
		WidgetShare(value).text
	}

	static func share(percent: Double) -> String {
		if abs(percent.rounded() - percent) < 0.05 {
			return String(format: "%.0f%%", percent)
		}
		return String(format: "%.1f%%", percent)
	}

	static func date(_ value: String, locale: Locale = .current) -> String {
		let parser = DateFormatter()
		parser.locale = Locale(identifier: "en_US_POSIX")
		parser.calendar = Calendar(identifier: .gregorian)
		parser.dateFormat = "yyyy-MM-dd"
		guard let date = parser.date(from: value) else { return value }
		let formatter = DateFormatter()
		formatter.locale = locale
		formatter.setLocalizedDateFormatFromTemplate("MMM d")
		return formatter.string(from: date)
	}

	static let weekdays = ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"]

	static func weekday(_ canonical: String, short: Bool = false) -> String {
		guard let index = weekdays.firstIndex(of: canonical.lowercased()) else { return canonical.capitalized }
		let formatter = DateFormatter()
		formatter.locale = .current
		guard let symbols = short ? formatter.veryShortStandaloneWeekdaySymbols : formatter.standaloneWeekdaySymbols,
			symbols.count == 7
		else {
			return canonical.capitalized
		}
		return symbols[(index + 1) % 7]
	}

	static func hourRange(start: Int, end: Int) -> String {
		let suffix = Locale.current.language.languageCode?.identifier == "zh" ? "时" : "h"
		return "\(start)–\(end)\(suffix)"
	}
}

/// A formatted share, with a separate unrounded value for layout.
struct WidgetShare: Equatable, Sendable {
	let percent: Double?

	init(_ wire: String?) {
		self.init(percent: wire.flatMap(Double.init))
	}

	init(percent: Double?) {
		self.percent = percent.flatMap { (0 ... 100).contains($0) ? $0 : nil }
	}

	init(part: Int64, total: Int64) {
		self.init(percent: total > 0 ? Double(part) / Double(total) * 100 : nil)
	}

	var text: String { percent.map(WidgetFormat.share(percent:)) ?? "—" }
	var fraction: Double? { percent.map { $0 / 100 } }
	var roundsToZero: Bool { (percent ?? 0) > 0 && text == "0%" }
	var outlineDash: [CGFloat] { percent == nil ? [2, 2] : [] }

	func fillWidth(in width: CGFloat) -> CGFloat {
		width * (fraction ?? 0)
	}

	func isSubpixel(width: CGFloat, scale: CGFloat) -> Bool {
		(percent ?? 0) > 0 && fillWidth(in: width) * scale < 1
	}

	func accessibilityText(unknown: String? = nil, bundle: Bundle? = nil) -> String {
		if percent == nil { return unknown ?? WidgetCopy.text("Share unavailable", bundle: bundle) }
		return roundsToZero ? WidgetCopy.format("Above zero, displayed as %@", value: text, bundle: bundle) : text
	}
}

/// Positions the nonempty token segments in the track's interior.
struct WidgetTokenStackLayout {
	struct Segment {
		let offset: CGFloat
		let width: CGFloat
	}

	let segments: [Segment]

	init(shares: [WidgetShare], width: CGFloat) {
		let gap: CGFloat = 1
		let positiveCount = shares.count { ($0.percent ?? 0) > 0 }
		let fillableWidth = max(0, width - CGFloat(max(0, positiveCount - 1)) * gap)
		var offset: CGFloat = 0
		segments = shares.map { share in
			let width = share.fillWidth(in: fillableWidth)
			let segment = Segment(offset: offset, width: width)
			if width > 0 { offset += width + gap }
			return segment
		}
	}

	func isSubpixel(at index: Int, scale: CGFloat) -> Bool {
		let width = segments[index].width
		return width > 0 && width * scale < 1
	}
}

struct WidgetMagnitudePrice {
	let amount: String
	let qualifier: WidgetQualifier?
	let unpricedComponents: Int

	init(_ totals: DesktopPresentationTotalsV1) {
		amount = WidgetFormat.cost(
			totals.providerCost, known: totals.knownProviderCost, incomplete: !totals.pricingComplete
		)
		if totals.pricingComplete {
			qualifier = nil
		} else {
			qualifier = amount == "—" ? .noEstimate : .incompleteCost
		}
		unpricedComponents = totals.unpricedComponents
	}
}

struct WidgetMagnitudeTrend {
	let items: [DesktopUsageDailyItemV1]
	let usesTokens: Bool
	let values: [Double]
	let peakIndex: Int?

	init(items: [DesktopUsageDailyItemV1]) {
		self.items = items
		let usesTokens = items.contains(where: \.value.costIncomplete)
		self.usesTokens = usesTokens
		let values = items.map { item in
			usesTokens ? Double(item.value.tokens) : WidgetFormat.decimal(item.value.providerCost)
		}
		self.values = values
		peakIndex = values.max().flatMap { $0 > 0 ? values.firstIndex(of: $0) : nil }
	}

	var unitKey: String { usesTokens ? "Tokens" : "Cost (USD)" }
}

struct WidgetRhythmCalendar {
	let items: [DesktopUsageDailyItemV1]
	let maximum: Int64

	init(items: [DesktopUsageDailyItemV1]) {
		self.items = items
		maximum = items.map(\.value.tokens).max() ?? 0
	}

	func isPeak(_ item: DesktopUsageDailyItemV1) -> Bool {
		maximum > 0 && item.value.tokens == maximum
	}

	func level(_ item: DesktopUsageDailyItemV1) -> Int {
		guard item.value.tokens > 0 else { return 0 }
		return Int(ceil(Double(item.value.tokens) / Double(maximum) * 5))
	}

	var peakDates: [String] { items.filter(isPeak).map(\.date).sorted() }

	func peakText(bundle: Bundle? = nil, locale: Locale = .current) -> String? {
		let dates = peakDates
		guard let last = dates.last else { return nil }
		if dates.count <= 2 {
			return dates.map { WidgetFormat.date($0, locale: locale) }.joined(separator: ", ")
		}
		let latest = WidgetFormat.date(last, locale: locale)
		let count = WidgetCopy.format("%@ peak days", value: dates.count.formatted(.number.locale(locale)), bundle: bundle)
		return "\(latest) · \(count)"
	}
}

/// A tier amount that never presents an unpriced zero as a known zero.
enum WidgetTrustAmount: Equatable, Sendable {
	case cost(String)
	case tokens(String)
}

struct WidgetTrustTier: Identifiable, Equatable, Sendable {
	var id: String { quality }
	let quality: String
	let amount: WidgetTrustAmount
	let share: String?
	let costIncomplete: Bool

	init(tier: DesktopUsageQualityTierV1, showsUnpricedTokens: Bool = true) {
		quality = tier.quality
		share = tier.share
		costIncomplete = tier.value.costIncomplete
		let cost = WidgetFormat.cost(tier.value.providerCost, known: tier.value.providerCost, incomplete: costIncomplete)
		amount = cost == "—" && showsUnpricedTokens ? .tokens(WidgetFormat.tokens(tier.value.tokens)) : .cost(cost)
	}
}

struct WidgetTrustProviderRow: Identifiable, Equatable, Sendable {
	var id: String { provider }
	let provider: String
	let tier: WidgetTrustTier
}

struct WidgetTrustPricing: Equatable, Sendable {
	let pricedEvents: Int64
	let unpricedEvents: Int64
	let unpricedIdentifiers: [String]
	let mappedIdentifiers: [DesktopMappedPricingIdentifierV1]
	let unpricedReasons: [String: String]

	init(item: DesktopUsagePricingItemV1) {
		pricedEvents = item.pricedEvents
		unpricedEvents = item.unpricedEvents
		unpricedIdentifiers = item.unpricedIdentifiers
		mappedIdentifiers = (item.mappedIdentifiers ?? []).filter { !$0.groups.isEmpty }.sorted { $0.identifier < $1.identifier }
		unpricedReasons = item.unpricedReasons ?? [:]
	}

	var incomplete: Bool { unpricedEvents > 0 }

	private var allUnpricedIdentifiers: Set<String> {
		Set(unpricedIdentifiers).union(mappedIdentifiers.filter { item in
			item.unmappedUnpricedCalls > 0 || item.groups.contains { $0.calls > $0.pricedCalls }
		}.map(\.identifier))
	}

	func coverageLabel(bundle: Bundle? = nil) -> String {
		let mappedCount = Int64(Set(mappedIdentifiers.map(\.identifier)).count)
		guard mappedCount > 0 else { return WidgetCopy.text("Pricing coverage", bundle: bundle) }
		let unpricedCount = Int64(allUnpricedIdentifiers.count)
		return unpricedCount == 0
			? WidgetCopy.format("Pricing coverage · %lld mapped", [mappedCount], bundle: bundle)
			: WidgetCopy.format("Pricing coverage · %lld mapped · %lld unpriced", [mappedCount, unpricedCount], bundle: bundle)
	}

	func unpricedLabel(_ identifier: String, bundle: Bundle? = nil) -> String {
		let name = UnpricedIdentifierName.shown(identifier, notRecorded: WidgetCopy.text("Usage without a model name", bundle: bundle))
		guard !identifier.isEmpty, !identifier.hasSuffix("/"), let code = unpricedReasons[identifier] else { return name }
		return name + " · " + WidgetCopy.text(DesktopPricingReason(code: code).shortKey, bundle: bundle)
	}

	func basis(rows: Int, bundle: Bundle? = nil) -> WidgetPricingBasis {
		let mappedNames = Set(mappedIdentifiers.map(\.identifier))
		let unmapped = Set(unpricedIdentifiers).subtracting(mappedNames).sorted()
		var groups = mappedIdentifiers.map { mappingLines($0, bundle: bundle) }
		if let first = unmapped.first {
			let text = unpricedLabel(first, bundle: bundle)
			groups.append([WidgetPricingBasisLine(id: .unpriced(first), identifier: first, text: text, full: text,
				continuation: false, explainsUnpriced: true)])
		}

		let note = incomplete ? WidgetCopy.text("Cost remains visibly incomplete", bundle: bundle) : nil
		let room = rows - (note == nil ? 0 : 1)
		let total = groups.reduce(0) { $0 + $1.count }
		// Further unmapped identifiers always need the summary line. Otherwise,
		// reserve its space only if the visible groups would exceed the budget.
		let budget = unmapped.count <= 1 && total <= room ? room : room - 1
		var lines: [WidgetPricingBasisLine] = []
		for group in groups {
			if lines.count + group.count <= budget {
				lines.append(contentsOf: group)
				continue
			}
			if lines.isEmpty, budget > 0 {
				// A first group too big for the budget keeps its head and, if
				// there is room, the explanation for the remaining calls.
				let rest = budget >= 2 ? group.filter { $0.id.isRemainder } : []
				lines.append(contentsOf: group.filter { !$0.id.isRemainder }.prefix(budget - rest.count))
				lines.append(contentsOf: rest)
			}
			break
		}

		let shown = Set(lines.map(\.id))
		let hiddenMappings = groups.joined().filter { $0.id.isMapping && !shown.contains($0.id) }.count
		let explained = Set(lines.filter(\.explainsUnpriced).map(\.identifier))
		let hiddenUnpriced = allUnpricedIdentifiers.subtracting(explained).count
		let more = [
			hiddenMappings > 0 ? WidgetCopy.format(hiddenMappings == 1 ? "%lld more mapping" : "%lld more mappings",
				[Int64(hiddenMappings)], bundle: bundle) : nil,
			hiddenUnpriced > 0 ? WidgetCopy.format(hiddenMappings == 0 ? "Other %lld unpriced identifiers" : "%lld more unpriced",
				[Int64(hiddenUnpriced)], bundle: bundle) : nil,
		].compactMap { $0 }
		let dated = mappedIdentifiers.contains { $0.groups.contains { !$0.isResponseFact } }
		let title = mappedIdentifiers.isEmpty ? "Unpriced identifiers" : dated ? "Pricing basis · dated mappings" : "Pricing basis"
		let separator = WidgetCopy.text(DesktopPricingMappingScopeV1.channelSeparator, bundle: bundle) == "、" ? "、" : " · "
		return WidgetPricingBasis(title: WidgetCopy.text(title, bundle: bundle), incomplete: incomplete,
			lines: lines, more: more.isEmpty ? nil : more.joined(separator: separator), note: note)
	}

	private func mappingLines(_ item: DesktopMappedPricingIdentifierV1, bundle: Bundle?) -> [WidgetPricingBasisLine] {
		var result = DesktopPricingMappingV1.ordered(item.groups).enumerated().map { index, group in
			let id: WidgetPricingBasisLine.Key = group.ruleID.map { .interval(item.identifier, $0) }
				?? .response(item.identifier, group.resolvedModel)
			let scope = group.isResponseFact ? WidgetCopy.text("response record", bundle: bundle)
				: group.scope?.label(localized: { WidgetCopy.text($0, bundle: bundle) })
			let arrow = "→ " + group.resolvedModel
			let suffix = [scope, mappingCount(group, bundle: bundle)].compactMap { $0 }.joined(separator: " · ")
			let continuationText = arrow + " · " + suffix
			let full = item.identifier + " " + continuationText
			return WidgetPricingBasisLine(id: id, identifier: item.identifier, text: index == 0 ? full : continuationText,
				full: full, continuation: index > 0, explainsUnpriced: group.calls > group.pricedCalls)
		}
		if item.unmappedUnpricedCalls > 0 {
			let reason = DesktopPricingReason.ordered(item.unmappedReasons).first ?? .component
			let count = callCount(item.unmappedUnpricedCalls, bundle: bundle)
			let text = WidgetCopy.format("Other %@", [count], bundle: bundle) + " · " + WidgetCopy.text(reason.shortKey, bundle: bundle)
			let full = WidgetCopy.format("%@, %@", [item.identifier, text], bundle: bundle)
			result.append(WidgetPricingBasisLine(id: .remainder(item.identifier), identifier: item.identifier, text: text, full: full,
				continuation: true, explainsUnpriced: true))
		}
		return result
	}

	private func mappingCount(_ group: DesktopPricingMappingV1, bundle: Bundle?) -> String {
		let count = callCount(group.calls, bundle: bundle)
		if group.pricedCalls == group.calls { return count }
		if group.rateMissingCalls == group.calls {
			return WidgetCopy.format("%@ confirmed, target has no price", [count], bundle: bundle)
		}
		let missing = [(group.rateMissingCalls, "%lld without a target price"), (group.otherUnpricedCalls, "%lld missing other prices")]
			.compactMap { number, key in number > 0 ? WidgetCopy.format(key, [number], bundle: bundle) : nil }
		return ([count] + missing).joined(separator: WidgetCopy.text(", ", bundle: bundle))
	}

	private func callCount(_ count: Int64, bundle: Bundle?) -> String {
		WidgetCopy.format(count == 1 ? "%lld call" : "%lld calls", [count], bundle: bundle)
	}
}

struct WidgetPricingBasis: Equatable {
	let title: String
	let incomplete: Bool
	let lines: [WidgetPricingBasisLine]
	let more: String?
	let note: String?
}

struct WidgetPricingBasisLine: Equatable, Identifiable {
	enum Key: Hashable {
		case interval(String, String)
		case response(String, String)
		case remainder(String)
		case unpriced(String)

		var isMapping: Bool {
			switch self {
			case .interval, .response: true
			case .remainder, .unpriced: false
			}
		}

		var isRemainder: Bool {
			if case .remainder = self { return true }
			return false
		}
	}

	let id: Key
	let identifier: String
	let text: String
	let full: String
	let continuation: Bool
	let explainsUnpriced: Bool
}

struct WidgetTrustCoverage {
	let pricing: WidgetTrustPricing?

	func label(bundle: Bundle? = nil) -> String {
		pricing?.coverageLabel(bundle: bundle) ?? WidgetCopy.text("Pricing coverage", bundle: bundle)
	}

	var share: WidgetShare {
		guard let pricing, pricing.pricedEvents > 0 || pricing.unpricedEvents > 0 else {
			return WidgetShare(percent: nil)
		}
		let priced = Double(pricing.pricedEvents)
		return WidgetShare(percent: priced / (priced + Double(pricing.unpricedEvents)) * 100)
	}

	func unknownReason(bundle: Bundle? = nil) -> String? {
		guard let pricing else { return WidgetCopy.text("Pricing unavailable", bundle: bundle) }
		return pricing.pricedEvents == 0 && pricing.unpricedEvents == 0
			? WidgetCopy.text("Nothing to price", bundle: bundle) : nil
	}

	func unpricedText(bundle: Bundle? = nil) -> String? {
		guard let pricing, pricing.unpricedEvents > 0 else { return nil }
		let key = pricing.unpricedEvents == 1 ? "%@ unpriced event" : "%@ unpriced events"
		return WidgetCopy.format(key, value: pricing.unpricedEvents.formatted(), bundle: bundle)
	}
}

extension WidgetSurfaceModel {
	var trustTiers: [WidgetTrustTier] {
		guard let scope, scope.quality.available else { return [] }
		let aggregate = scope.quality.items.first {
			$0.period == WidgetPeriod.today.rawValue && $0.provider == nil
		}
		return (aggregate?.tiers ?? []).map { WidgetTrustTier(tier: $0, showsUnpricedTokens: entry.client != .antigravity) }
	}

	var trustHeadline: WidgetTrustTier? {
		trustTiers.first { $0.quality == "determinable" }
	}

	var trustProviders: [WidgetTrustProviderRow] {
		guard entry.client != .antigravity, let scope, scope.quality.available else { return [] }
		let items = scope.quality.items.filter {
			$0.period == WidgetPeriod.today.rawValue && $0.provider != nil
		}
		return items.compactMap { item in
			guard let provider = item.provider else { return nil }
			let tiers = item.tiers.map { WidgetTrustTier(tier: $0) }
			guard let tier = tiers.first(where: { $0.quality == "determinable" }) ?? tiers.first else {
				return nil
			}
			return WidgetTrustProviderRow(provider: provider, tier: tier)
		}
	}

	var trustPricing: WidgetTrustPricing? {
		guard let scope, scope.pricing.available else { return nil }
		let today = scope.pricing.items.filter { $0.period == WidgetPeriod.today.rawValue }
		guard today.count == 1, let item = today.first, item.pricedEvents >= 0, item.unpricedEvents >= 0 else { return nil }
		return WidgetTrustPricing(item: item)
	}

	func trustCoverage(family: WidgetFamily) -> WidgetTrustCoverage? {
		guard family == .systemMedium || family == .systemLarge else { return nil }
		return WidgetTrustCoverage(pricing: trustPricing)
	}

	/// True when today's attribution or pricing leaves a monetary figure unknown.
	var trustCostIncomplete: Bool {
		trustTiers.contains { $0.costIncomplete } || trustPricing?.incomplete == true
	}
}
