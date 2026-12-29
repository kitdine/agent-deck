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
		case .unavailable: "Quota unavailable"
		case .notRead: "Not read"
		case .notSelected: "Not selected in Settings"
		case let .missing(reason): quotaReasonTextKey(reason)
		case .discarded: "Invalidated"
		}
	}

	var detailKey: String? {
		switch self {
		case .discarded(.contextChanged): "Sign-in changed"
		case .discarded(.identityKeyReset): "Prior quota unlinked"
		case .discarded(.signedOut): "Not signed in to a subscription"
		case .discarded(.nonSubscription): "Not a subscription sign-in"
		case .discarded(.unrecognized): "Data unavailable"
		case .missing(.probeFailed), .missing(.parseFailed): "Update failed"
		default: nil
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
	case .neverProbed, .notReported, .probeFailed, .parseFailed: "No reading yet"
	case .signedOut: "Not signed in to a subscription"
	case .nonSubscription: "Not a subscription sign-in"
	case .routeConflict, .routeUnknown: "Personal subscription quota is unavailable for this route"
	default: "Quota unavailable"
	}
}

/// What sets one window apart from an ordinary current reading, in the order
/// the row names it. A failure of the whole client is said once, on its block.
enum QuotaWindowState: Equatable {
	/// The period the reading belongs to has ended; it is last period's figure.
	case pending
	/// Not refreshed yet while the same client partly recovered from a failure.
	case last
	/// A whole planned round was missed after the expected update.
	case expired
	/// The source gave no percentage.
	case unreported

	var titleKey: String {
		switch self {
		case .pending: "Pending"
		case .last: "Last"
		case .expired: "Expired"
		case .unreported: "No %"
		}
	}
}

extension AppGroupQuotaWindow {
	var periodEnd: Date? {
		resetsAtReason == .notReported ? nil : resetsAt.flatMap(WidgetTimelinePolicy.date)
	}

	/// When a whole round will have passed since the planned update. Nil
	/// without a plan: the window then only says when it was read.
	var missedRoundAt: Date? {
		guard let display, let interval = display.effectiveIntervalSeconds, interval > 0 else { return nil }
		return display.expectedUpdateAt.flatMap(WidgetTimelinePolicy.date)?.addingTimeInterval(TimeInterval(interval))
	}
}

extension AppGroupQuotaClient {
	/// The block already says the update failed, so its rows do not also expire.
	/// Once part of the client recovered, the rest are marked one by one.
	var wholeUpdateFailed: Bool {
		failure != nil && !windows.contains { $0.display?.lastReading == true }
	}

	func state(of window: AppGroupQuotaWindow, now: Date) -> QuotaWindowState? {
		if window.display?.previousPeriod == true || window.periodEnd.map({ $0 <= now }) == true { return .pending }
		if window.display?.lastReading == true { return .last }
		if window.display?.expired == true || !wholeUpdateFailed && window.missedRoundAt.map({ $0 <= now }) == true { return .expired }
		return WidgetShare(percent: window.usedPercent).percent == nil ? .unreported : nil
	}

	/// The moments after `now` at which `state(of:now:)` changes by itself.
	func stateChanges(of window: AppGroupQuotaWindow, after now: Date) -> [Date] {
		let current = state(of: window, now: now)
		guard current != .pending else { return [] }
		let missed = current == .last || current == .expired || wholeUpdateFailed ? nil : window.missedRoundAt
		return [missed.flatMap { missed in window.periodEnd.map { missed < $0 } == false ? nil : missed }, window.periodEnd].compactMap { $0 }
	}
}

struct AgentDeckWidgetEntry: TimelineEntry {
	private(set) var date: Date
	let outcome: WidgetLoadOutcome
	let kind: AgentDeckWidgetKind
	let client: WidgetClient
	let period: WidgetPeriod
	let quotaSelection: QuotaWidgetSelection
	/// The authorized quota. It stands apart from `outcome`: quota stays
	/// readable when the file with the other domains is not.
	private(set) var quota: AppGroupSubscriptionV1?
	/// The clients whose record an App from before the authorized publication left.
	private(set) var quotaCarriedOver = Set<String>()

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
		var copy = self
		copy.date = date
		return copy
	}

	func withQuota(_ quota: AppGroupSubscriptionV1?, carriedOver: Set<String> = []) -> Self {
		var copy = self
		(copy.quota, copy.quotaCarriedOver) = (quota, carriedOver)
		return copy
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
		if entry.isPlaceholder { return .placeholder }
		if entry.kind == .quota { return subscription?.available == true ? .data : .unavailable }
		guard let snapshot = entry.snapshot else { return .unavailable }
		if entry.kind == .clientComparison { return .data }
		guard snapshot.usage.available, snapshot.usage.presentation.available, scope != nil else { return .unavailable }
		return .data
	}

	var loadFailure: WidgetLoadFailure? {
		guard entry.quota == nil, case let .failed(failure) = entry.outcome else { return nil }
		return failure
	}

	var subscription: AppGroupSubscriptionV1? { entry.quota ?? entry.snapshot?.subscription }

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
			let access = client.flatMap { subscription?.quotaAccess(for: $0.rawValue) } ?? .unavailable
			let unrecognized = client == nil && (index == 0 ? selection.primary == .unrecognized : selection.secondary == .unrecognized)
			return PresentedQuotaClient(
				id: client?.rawValue ?? "unavailable.\(index)", client: client, access: access, unrecognizedChoice: unrecognized
			)
		}
	}

	/// The plan named beside the client: the quota side's, else the one value of
	/// the sign-in its windows were read under. It stands as published.
	func quotaPlan(_ slot: PresentedQuotaClient, family: WidgetFamily) -> String? {
		guard family != .systemMedium, WidgetLayoutContract.quotaFamilies.contains(family),
			!slot.windows.isEmpty, !quotaNeedsAttribution(slot) else { return nil }
		return slot.record?.planName
	}

	/// An earlier App wrote a sign-in with a deadline and left the comparison to
	/// its Widget. What held when it last wrote stands; time does not end it.
	/// The new App keeps that file up to date until it has figures of its own, and
	/// drops the deadline of a sign-in that was current when it took the file over.
	private func wasCurrentWhenWritten(_ client: AppGroupQuotaClient) -> Bool {
		guard let identity = client.identity.value else { return false }
		if identity.currentUntil == .absent { return true }
		guard let deadline = identity.currentUntil.value.flatMap(AppGroupQuotaClient.timestamp), let written = entry.snapshot.flatMap({ WidgetTimelinePolicy.date($0.generatedAt) }) else { return false }
		return written < deadline
	}

	/// Whether an earlier App had linked its figures to the sign-in beside them.
	/// One without any sign-in facts answers through the confirmation alone.
	private func wasSignedWhenWritten(_ client: AppGroupQuotaClient) -> Bool {
		guard let identity = client.identity.value else { return true }
		return identity.state == .identified && identity.freshness == .current && identity.quotaAssociation.value == .confirmed
			&& wasCurrentWhenWritten(client)
	}

	private func isCarriedOver(_ slot: PresentedQuotaClient) -> Bool { entry.quotaCarriedOver.contains(slot.id) }

	struct Login {
		let email: String
		/// A new sign-in shown before any reading was taken under it.
		let associationUnconfirmed: Bool
	}

	/// The published sign-in. The Widget never withdraws it on its own: only a
	/// publication or a refusal by the App changes whose quota this is.
	func quotaLogin(_ slot: PresentedQuotaClient, family: WidgetFamily) -> Login? {
		guard WidgetLayoutContract.quotaFamilies.contains(family), !quotaNeedsAttribution(slot),
			let client = slot.record, client.applicable, client.failure != .probeDisabled,
			client.quotaContext.value == nil || client.windows.isEmpty && client.quotaContext.value?.reason != .unrecognized,
			let identity = client.identity.value, identity.state == .identified, identity.freshness == .current,
			let email = identity.emailMasked.value,
			!isCarriedOver(slot) || client.showsDatedLogin && wasCurrentWhenWritten(client)
		else { return nil }
		return Login(email: email, associationUnconfirmed: slot.windows.isEmpty)
	}

	func quotaReadingTime(of window: AppGroupQuotaWindow, in slot: PresentedQuotaClient) -> WidgetQuotaReadingTime {
		// Only a file without the window's own facts borrows the client's time.
		let client = window.display == nil ? slot.record?.observedAt : nil
		let observed = [window.observedAt, client].lazy.compactMap { $0 }.first { WidgetTimelinePolicy.date($0) != nil }
		return WidgetQuotaReadingTime(observedAt: observed, hasUnknownTime: observed == nil)
	}

	func quotaReadingTime(for slot: PresentedQuotaClient, family: WidgetFamily) -> WidgetQuotaReadingTime {
		WidgetQuotaReadingTime.oldest(quotaWindows(for: slot, family: family).map { quotaReadingTime(of: $0, in: slot) })
	}

	func quotaFooterReadingTime(family: WidgetFamily) -> WidgetQuotaReadingTime {
		WidgetQuotaReadingTime.oldest(presentedQuotaClients(family: family).map { quotaReadingTime(for: $0, family: family) })
	}

	/// Small shows one window: the tightest of this period, else the latest
	/// figure of a period that ended, else a window without a percentage.
	func quotaWindows(for slot: PresentedQuotaClient, family: WidgetFamily) -> [AppGroupQuotaWindow] {
		guard family == .systemSmall, let client = slot.record else { return slot.windows }
		let current = slot.windows.filter { client.state(of: $0, now: now) != .pending }
		func percent(_ window: AppGroupQuotaWindow) -> Double? { WidgetShare(percent: window.usedPercent).percent }
		if let highest = current.compactMap(percent).max() {
			let tightest = current.filter { percent($0) == highest }
			let named = slot.client == .antigravity ? nil : tightest.first { $0.key == client.tightestWindowKey }
			return [named ?? tightest[0]]
		}
		let ended = slot.windows.filter { client.state(of: $0, now: now) == .pending && percent($0) != nil }
		func readAt(_ window: AppGroupQuotaWindow) -> Date {
			quotaReadingTime(of: window, in: slot).observedAt.flatMap(WidgetTimelinePolicy.date) ?? .distantPast
		}
		// max(by:) keeps the first of equals, so the client's order breaks a tie.
		return (ended.max { readAt($0) < readAt($1) } ?? current.first).map { [$0] } ?? []
	}

	/// Entries to prepare after this one: every change of a window's own state,
	/// however far off, and steps that keep the reading age moving meanwhile.
	func quotaChanges(family: WidgetFamily) -> [Date] {
		let shown = presentedQuotaClients(family: family).filter { !$0.windows.isEmpty }
		guard !shown.isEmpty else { return [] }
		let changes = shown.flatMap { slot in
			slot.windows.flatMap { slot.record?.stateChanges(of: $0, after: now) ?? [] }
		}
		// The clock of an isolated run may differ from the entry's own date.
		let offset = entry.date.timeIntervalSince(now)
		let steps = WidgetTimelinePolicy.readingAgeMinutes.map { entry.date.addingTimeInterval($0 * 60) }
		return Set(changes.map { offset == 0 ? $0 : $0.addingTimeInterval(offset) } + steps).sorted()
	}

	/// The figures cannot be said to belong to an account: they stand, without
	/// the name and the plan. An earlier App wrote its doubt beside the sign-in.
	func quotaNeedsAttribution(_ slot: PresentedQuotaClient) -> Bool {
		guard !slot.windows.isEmpty, let client = slot.record else { return false }
		return !client.attributionConfirmed || isCarriedOver(slot) && !wasSignedWhenWritten(client)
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

/// One window as a quota widget shows it.
struct QuotaWindowReadout: Identifiable {
	let window: AppGroupQuotaWindow
	let state: QuotaWindowState?
	/// The full name; `span` and `source` are its two halves in a row, where
	/// only the source may be shortened. Without a known span the name stands.
	let name: String
	let span: String?
	let source: String?
	/// The two halves of the full name where it stands alone: the vendor's
	/// label, and the rest after its separator.
	let label, spanName: String
	let age: String
	let eta: String?
	let reset: String
	let resetSentence: String
	/// Last period's figure, in place of the percentage, track and reset.
	let previous: String?

	/// What `QuotaWindowName` puts between a label and its span.
	static let separator = " · "

	var id: String { window.key }
	var share: WidgetShare { WidgetShare(percent: window.usedPercent) }
	var tone: QuotaTone { state == .expired ? .neutral : QuotaTone(usedPercent: window.usedPercent) }
	var showsHeadline: Bool { state != .pending }

	init(_ window: AppGroupQuotaWindow, in slot: PresentedQuotaClient, model: WidgetSurfaceModel, bundle: Bundle? = nil) {
		self.window = window
		state = slot.record?.state(of: window, now: model.now)
		name = quotaWindowName(window, among: slot.windows, bundle: bundle)
		span = QuotaWindowSpan(minutes: window.windowMinutes).map {
			WidgetCopy.format($0.key == QuotaWindowSpan.daysKey ? "%lld-day" : "%lld-hour", [$0.count], bundle: bundle)
		}
		// What the full name adds to tell apart windows named alike.
		let ordinal = name.dropFirst(quotaWindowName(window, among: [window], bundle: bundle).count)
		let label = window.label.map { QuotaWindowName.ownLabels.contains($0) ? WidgetCopy.text($0, bundle: bundle) : $0 } ?? ""
		let source = label + (label.isEmpty ? ordinal.drop { !$0.isNumber && $0 != "#" } : ordinal)
		self.source = source.isEmpty ? nil : source
		self.label = label
		spanName = label.isEmpty ? name : String(name.dropFirst(label.count + QuotaWindowReadout.separator.count))
		age = WidgetCopy.quotaReadingAge(model.quotaReadingTime(of: window, in: slot), now: model.now, bundle: bundle)
		eta = quotaTimeLeft(window, now: model.now)
		reset = quotaResetLabel(window, now: model.now, bundle: bundle)
		resetSentence = quotaResetSentence(window, now: model.now, bundle: bundle)
		previous = state == .pending
			? WidgetCopy.format("Last period %@", value: WidgetShare(percent: window.usedPercent).text, bundle: bundle) : nil
	}

	func accessibility(bundle: Bundle? = nil) -> WidgetAccessibilityDescriptor {
		let mark = state.map { WidgetCopy.text($0.titleKey, bundle: bundle) }
		if let previous { return WidgetAccessibility.metric(label: name, values: [mark, previous]) }
		let percent = share.accessibilityText(unknown: WidgetCopy.text("Usage percentage unavailable", bundle: bundle), bundle: bundle)
		return WidgetAccessibility.metric(label: name, values: [percent, state == .unreported ? nil : mark, resetSentence])
	}
}

/// One client block of a quota widget, as the layout sees it.
struct QuotaBlockContent {
	var windows: [QuotaWindowReadout] = []
	var title: String?
	var plan: String?
	/// How old the block's oldest shown reading is.
	var age: String?
	var unconfirmed: String?
	var failure: String?
	var reason: String?
	var detail: String?
	var login: String?
	var loginNotice: String?
	var spokenLogin: String?
}

enum QuotaRowStyle: Int {
	/// One window: a large percentage over its bar.
	case headline
	/// Two lines: name and percentage, then reading age, bar and reset.
	case column, detailed, tight
	/// One line, without the window's own reading age.
	case singleLine, tightSingleLine, smallSingleLine

	var showsReadingAge: Bool { self == .column || self == .detailed || self == .tight }
	var font: CGFloat { self == .smallSingleLine ? 10 : 11 }
	var percentageFont: CGFloat { self == .smallSingleLine ? 10 : 12 }
	var bar: CGFloat { self == .headline ? 8 : 5 }
	/// Between the two lines of a row.
	var lineSpacing: CGFloat { self == .column ? 4 : 0 }
	var rowHeight: CGFloat {
		if self == .smallSingleLine { return 13 }
		return Self.nameLine + (showsReadingAge ? lineSpacing + Self.detailLine : 0)
	}
	var spacing: CGFloat {
		switch self {
		case .column: 12
		case .detailed, .singleLine: 4
		case .tight: 1
		default: 2
		}
	}

	static let nameLine: CGFloat = 15
	static let detailLine: CGFloat = 13
}

struct QuotaStatusMark: Equatable {
	let id: String
	let text: String
	/// The reading age is plain; every other mark asks for attention.
	var isNotice = true
}

struct QuotaBlockMetrics {
	let style: QuotaRowStyle
	let height: CGFloat
	let headline: CGFloat
	/// The headline's source stands beside its reset instead of its span.
	let headlineSourceBelow: Bool
	/// The title line takes the ownership notice when there is room, and the
	/// reading age when nothing else needs a line of its own.
	let titleNotice: String?
	let titleAge: String?
	let statusLines: [[QuotaStatusMark]]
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
	static let titleSpacing: CGFloat = 6
	static let markSpacing: CGFloat = 8
	static let rowSpacing: CGFloat = 5
	static let headlineNameFont: CGFloat = 12
	static let headlineDetailFont: CGFloat = 11
	static let headlineSpacing: CGFloat = 6
	/// The least of a source that still names something: three letters, or as
	/// much as three wide ones take.
	static let readableLetters = 3
	static func leastSource(_ source: String, font: CGFloat, weight: NSFont.Weight = .regular) -> CGFloat {
		min(measureWidth(source, font: font, weight: weight),
			max(CGFloat(readableLetters) * font, measureWidth(source.prefix(readableLetters) + "…", font: font, weight: weight)))
	}
	static let headlineMarkSpacing: CGFloat = 5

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
		let styles: [QuotaRowStyle] = (isXL ? [.column] : []) + (family == .systemMedium ? [] : [.detailed, .tight])
			+ [.singleLine, .tightSingleLine, .smallSingleLine]
		let headlineSizes: [CGFloat] = isXL ? [40, 36, 32] : blocks.count == 1 ? [52, 48, 44, 40, 36] : [36, 32]
		let choices = blocks.map { block -> [QuotaBlockMetrics] in
			var headlines: [QuotaBlockMetrics] = []
			if block.windows.count == 1, let window = block.windows.first, window.showsHeadline {
				// A smaller percentage before a source on the second line; never a missing one.
				headlines = [false, true].lazy.map { below in
					headlineSizes.filter { headlineWidth(window, size: $0, sourceBelow: below) <= width }
						.map { metrics(block, style: .headline, width: width, headline: $0, headlineSourceBelow: below) }
				}.first { !$0.isEmpty } ?? []
			}
			return headlines + styles.map { metrics(block, style: $0, width: width) }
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

	/// The least a headline needs for its span, mark, reset and percentage in
	/// full, and for a readable part of its source.
	private static func headlineWidth(_ window: QuotaWindowReadout, size: CGFloat, sourceBelow: Bool) -> CGFloat {
		let named = window.span != nil && !window.label.isEmpty
		let first = (window.span == nil ? 0 : measureWidth(window.spanName, font: headlineNameFont, weight: .semibold))
			+ (!named || sourceBelow ? 0 : measureWidth(QuotaWindowReadout.separator, font: headlineNameFont, weight: .semibold)
				+ leastSource(window.label, font: headlineNameFont, weight: .semibold))
			+ (window.state.map { headlineMarkSpacing + measureWidth(WidgetCopy.text($0.titleKey), font: 10, weight: .semibold) } ?? 0)
		let second = named && sourceBelow ? leastSource(window.label, font: headlineDetailFont) + headlineMarkSpacing + measureWidth(window.reset, font: headlineDetailFont, digits: true) : 0
		return max(first, second) + headlineSpacing + measureWidth(window.share.text, font: size, weight: .semibold, digits: true)
	}

	private static func score(_ blocks: [QuotaBlockMetrics]) -> (Int, Int, Int, Int) {
		let styles = blocks.map(\.style)
		let ranks = styles.map(\.rawValue)
		return (styles.count { $0 == .smallSingleLine }, styles.count { $0 != .headline && !$0.showsReadingAge }, ranks.max() ?? 0, ranks.reduce(0, +))
	}

	private static func metrics(_ block: QuotaBlockContent, style: QuotaRowStyle, width: CGFloat, headline: CGFloat = 0, headlineSourceBelow: Bool = false) -> QuotaBlockMetrics {
		let inlineLogin = measureWidth(block.login, font: 11) + measureWidth(block.loginNotice, font: 11) + 6 <= width
		var components: [CGFloat] = []
		var titleNotice: String?
		var titleAge: String?
		var lines: [[QuotaStatusMark]] = []
		if let title = block.title {
			components.append(measureLines(title, width: width, font: 12, weight: .semibold))
			let named = measureWidth(title, font: 12, weight: .semibold) + (block.plan == nil ? 0 : titleSpacing + measureWidth(block.plan, font: 11))
			let notice = block.unconfirmed == nil ? 0 : titleSpacing + measureWidth(block.unconfirmed, font: 11, weight: .semibold)
			let age = block.failure == nil && block.age != nil ? titleSpacing + measureWidth(block.age, font: 11) : 0
			if named + notice + age <= width { titleNotice = block.unconfirmed }
			let marks = [
				titleNotice == nil ? block.unconfirmed.map { QuotaStatusMark(id: "unconfirmed", text: $0) } : nil,
				block.failure.map { QuotaStatusMark(id: "failure", text: $0) },
			].compactMap { $0 }
			if marks.isEmpty {
				titleAge = block.age
			} else {
				lines = wrapped((block.age.map { [QuotaStatusMark(id: "age", text: $0, isNotice: false)] } ?? []) + marks, width: width)
				components.append(CGFloat(lines.count) * lineHeight(11))
			}
		}
		if let reason = block.reason {
			components.append(measureLines(reason, width: width, font: 12, weight: .semibold)
				+ measureLines(block.detail, width: width, font: 11))
		} else if !block.windows.isEmpty {
			let rowHeight = style == .headline ? lineHeight(headline) + style.bar + 4 : style.rowHeight
			components.append(CGFloat(block.windows.count) * rowHeight + CGFloat(block.windows.count - 1) * style.spacing)
		}
		if block.login != nil {
			components.append(lineHeight(11) + (inlineLogin ? 0 : measureLines(block.loginNotice, width: width, font: 11)))
		}
		// SwiftUI rounds the title, status and login text independently.
		let inset = block.title == nil ? 0 : blockInsets.top + blockInsets.bottom + 3
		let height = components.reduce(inset, +) + CGFloat(max(0, components.count - 1)) * sectionSpacing
		return QuotaBlockMetrics(style: style, height: height, headline: headline, headlineSourceBelow: headlineSourceBelow, titleNotice: titleNotice,
			titleAge: titleAge, statusLines: lines, inlineLoginNotice: inlineLogin)
	}

	/// The windows, by key, whose source goes to the line of the reading age:
	/// beside its span, mark and figure too little of it is left to read, or
	/// not enough to tell it from another ended window of the same span.
	static func sourcesBelow(_ windows: [QuotaWindowReadout], style: QuotaRowStyle, width: CGFloat) -> Set<String> {
		guard style.showsReadingAge else { return [] }
		func shown(_ window: QuotaWindowReadout) -> (text: String, readable: Bool) {
			guard let source = window.source else { return ("", true) }
			let mark = window.state.map { rowSpacing + measureWidth(WidgetCopy.text($0.titleKey), font: 10, weight: .semibold) } ?? 0
			let room = width - measureWidth(window.span, font: style.font) - mark
				- measureWidth(window.previous ?? window.share.text, font: style.percentageFont, weight: .semibold, digits: true) - 2 * rowSpacing
			if measureWidth(source, font: style.font) <= room { return (source, true) }
			let letters = source.indices.last { measureWidth(source[..<$0] + "…", font: style.font) <= room }.map { source[..<$0] } ?? ""
			return (String(letters), letters.count >= readableLetters)
		}
		let named = windows.filter { $0.span != nil }
		var below = Set(named.filter { !shown($0).readable }.map(\.id))
		for (_, group) in Dictionary(grouping: named.filter { $0.previous != nil }, by: \.span) where group.count > 1 {
			if group.contains(where: { below.contains($0.id) }) || Set(group.map { shown($0).text }).count < group.count { below.formUnion(group.map(\.id)) }
		}
		return below
	}

	/// The marks in as few lines as they need, none of them split.
	private static func wrapped(_ marks: [QuotaStatusMark], width: CGFloat) -> [[QuotaStatusMark]] {
		var lines: [[QuotaStatusMark]] = []
		var used: CGFloat = 0
		for mark in marks {
			let next = measureWidth(mark.text, font: 11, weight: mark.isNotice ? .semibold : .regular)
			if lines.isEmpty || used + markSpacing + next > width {
				lines.append([mark])
				used = next
			} else {
				lines[lines.count - 1].append(mark)
				used += markSpacing + next
			}
		}
		return lines
	}

	static func lineHeight(_ size: CGFloat) -> CGFloat {
		let font = NSFont.systemFont(ofSize: size)
		return ceil(font.ascender - font.descender + font.leading)
	}

	/// `digits` for figures, whose digits are all drawn equally wide.
	static func measureWidth(_ value: String?, font: CGFloat, weight: NSFont.Weight = .regular, digits: Bool = false) -> CGFloat {
		guard let value else { return 0 }
		let attributes = [NSAttributedString.Key.font: digits ? NSFont.monospacedDigitSystemFont(ofSize: font, weight: weight) : .systemFont(ofSize: font, weight: weight)]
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
		// Used only by the native view tests. macOS gives it a window of
		// 720 x 360 points, twice the width of a Medium one.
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
