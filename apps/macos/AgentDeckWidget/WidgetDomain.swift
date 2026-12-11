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

	var titleKey: String {
		switch self {
		case .magnitude: "Magnitude"
		case .composition: "Composition"
		case .trust: "Trust"
		case .rhythm: "Rhythm"
		case .quota: "Quota"
		}
	}

	var emptyKey: String {
		switch self {
		case .magnitude: "No spend in this period"
		case .composition: "No model usage in this period"
		case .trust: "No attribution data"
		case .rhythm: "No activity in the last 30 days"
		case .quota: "No quota window to show"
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
	let primary: QuotaWidgetClient
	let secondary: QuotaWidgetSecondaryClient

	init(primary: QuotaWidgetClient? = nil, secondary: QuotaWidgetSecondaryClient? = nil) {
		self.primary = primary ?? .codex
		self.secondary = secondary ?? .claude
	}

	/// A nil client here is an unknown configuration, in its original slot.
	func clients(family: WidgetFamily) -> [WidgetClient?] {
		let first = primary.widgetClient
		guard family == .systemLarge, secondary != .none else { return [first] }
		let second = WidgetClient(rawValue: secondary.rawValue)
		return second != nil && first == second ? [first] : [first, second]
	}
}

struct PresentedQuotaClient: Identifiable {
	let id: String
	let client: WidgetClient?
	let access: AppGroupQuotaAccess

	var record: AppGroupQuotaClient? {
		guard case let .record(record) = access else { return nil }
		return record
	}

	var windows: [AppGroupQuotaWindow] { record?.readableWindows ?? [] }

	var status: WidgetQuotaStatus? {
		switch access {
		case .unavailable: .unavailable
		case .notRead: .notRead
		case .notSelected: .notSelected
		case let .record(record):
			if let context = record.quotaContext.value { .discarded(context.reason) }
			else { windows.isEmpty ? .missing(quotaClientReason(record)) : nil }
		}
	}
}

enum WidgetQuotaStatus: Equatable {
	case unavailable
	case notRead
	case notSelected
	case missing(DesktopQuotaReasonV1)
	case discarded(DesktopQuotaContextV1.Reason)

	var titleKey: String {
		switch self {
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
		Self(date: date, outcome: outcome, kind: kind, client: client, period: period, quotaSelection: quotaSelection)
	}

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
		} else if let generated = WidgetTimelinePolicy.date(snapshot.generatedAt) {
			let age = now.timeIntervalSince(generated)
			if age > 6 * 60 * 60 {
				result.append(.old)
			} else if age >= 15 * 60 {
				result.append(.aging)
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
		case .quota:
			return false
		}
	}

	func presentedQuotaClients(family: WidgetFamily) -> [PresentedQuotaClient] {
		entry.quotaSelection.clients(family: family).enumerated().map { index, client in
			let access = client.flatMap { entry.snapshot?.subscription.quotaAccess(for: $0.rawValue) } ?? .unavailable
			return PresentedQuotaClient(id: client?.rawValue ?? "unavailable.\(index)", client: client, access: access)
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
		guard family == .systemLarge, !slot.windows.isEmpty, let client = slot.record else { return nil }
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
		guard family == .systemLarge, let client = slot.record,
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

	/// Each displayed window's own observation, with the older wire's
	/// client-level timestamp as fallback.
	func quotaFooterObservedAt(family: WidgetFamily, shown: [String: [String]]? = nil) -> String? {
		presentedQuotaClients(family: family)
			.flatMap { slot in
				quotaWindows(for: slot, family: family)
					.filter { shown == nil || shown?[slot.id]?.contains($0.key) == true }
					.compactMap { $0.observedAt ?? slot.record?.observedAt }
			}
			.compactMap { value in WidgetTimelinePolicy.date(value).map { (value, $0) } }
			.min { $0.1 < $1.1 }?.0
	}

	func quotaWindows(for slot: PresentedQuotaClient, family: WidgetFamily) -> [AppGroupQuotaWindow] {
		guard family == .systemSmall else { return slot.windows }
		if slot.client != .antigravity, let key = slot.record?.tightestWindowKey,
			let selected = slot.windows.first(where: { $0.key == key }) {
			return [selected]
		}
		return QuotaWidgetFit.primary(slot.windows).map { [$0] } ?? []
	}

	func quotaNeedsAttribution(_ slot: PresentedQuotaClient) -> Bool {
		guard slot.client == .claude || slot.client == .antigravity else { return false }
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
struct QuotaBlockContent: Equatable {
	let names: [String]
	let resets: [String?]
	let percents: [String]
	/// Large names its client in the block; medium names it in the frame header.
	var title = false
	/// One line in place of the rows when the client has no window.
	var reason = false
	var detail = false
	/// The attribution line below the rows (medium; large has it in the title).
	var notice = false
	var login = false
	/// The only window of a medium widget, or of large's only block: a large
	/// percentage beside the window's name and its whole reset sentence.
	var headline = false

	var rows: Int { names.count }
}

/// The sizes one block is drawn with. claude-local-quota ux/widget.md §3: they
/// vary continuously with the height the block gets, so its content fills the
/// body, is centered, and every gap inside it is equal.
struct QuotaBlockMetrics: Equatable {
	let singleLine: Bool
	/// How many windows the canvas can hold; all of them unless even the
	/// tightest single-line rows do not fit.
	let rows: Int
	let font: CGFloat
	let percentFont: CGFloat
	let noteFont: CGFloat
	let titleFont: CGFloat
	let bar: CGFloat
	let inner: CGFloat
	var gap: CGFloat
	/// The size of a headline percentage; nil for window rows.
	var headline: CGFloat?
	/// Blank between the content and the edge of its tinted block.
	var padding: CGFloat
	let nameWidth: CGFloat
	let resetWidth: CGFloat
	let percentWidth: CGFloat

	var resetFont: CGFloat { Self.resetFont(font) }
	var rowHeight: CGFloat {
		if let headline { return max(Self.lineBox(headline), Self.line(font) + Self.line(resetFont)) + inner + bar }
		return singleLine ? textLine : textLine + inner + bar
	}
	/// The line a row's name, countdown and percentage share.
	var textLine: CGFloat { Self.line(percentFont) }
	var titleHeight: CGFloat { Self.line(titleFont) }
	var noteHeight: CGFloat { Self.line(noteFont) }

	static let minimumFont: CGFloat = 8.5
	static let maximumFont: CGFloat = 12
	static let columnSpacing: CGFloat = 6
	static let minimumBarWidth: CGFloat = 40
	static let loginRule: CGFloat = 5

	static func line(_ font: CGFloat) -> CGFloat { half(font * 1.25) }
	/// The whole line a headline percentage occupies, ascent to descent.
	static func lineBox(_ size: CGFloat) -> CGFloat {
		let font = NSFont.systemFont(ofSize: size, weight: .semibold)
		return ceil(font.ascender - font.descender + font.leading)
	}
	/// Half points land on whole Retina pixels, so equal bars are drawn equal.
	static func half(_ value: CGFloat) -> CGFloat { (value * 2).rounded(.down) / 2 }
	static let headlineSizes: ClosedRange<CGFloat> = 30 ... 52
	static let headlineSplit: CGFloat = 10
	static func resetFont(_ font: CGFloat) -> CGFloat { max(minimumFont, font - 1) }
}

enum QuotaWidgetFit {
	struct Plan: Equatable {
		let slots: [CGFloat]
		let blocks: [QuotaBlockMetrics]
	}

	/// Large's block frame: a 3 pt rule, then the tint's own insets.
	static let ruleWidth: CGFloat = 3
	static let blockInsets = EdgeInsets(top: 5, leading: 8, bottom: 5, trailing: 6)
	static let blockSpacing: CGFloat = 8

	static func contentWidth(_ width: CGFloat, family: WidgetFamily) -> CGFloat {
		family == .systemLarge ? width - ruleWidth - blockInsets.leading - blockInsets.trailing : width
	}

	/// Lays `blocks` out in `size`, the body the view was really given between
	/// the header and the footer.
	static func plan(_ blocks: [QuotaBlockContent], size: CGSize, family: WidgetFamily) -> Plan {
		let large = family == .systemLarge
		let width = contentWidth(size.width, family: family)
		let height = max(0, size.height - blockSpacing * CGFloat(max(0, blocks.count - 1)))
		func shape(_ content: QuotaBlockContent, singleLine: Bool) -> Shape {
			Shape(content: content, rows: content.rows, singleLine: singleLine, padding: large ? blockInsets.top : 0,
				marginShare: large ? 0.11 : 0.06, percentExtra: large ? 2 : 0, width: width, maximumFont: maximumFont(content, width: width, singleLine: singleLine, percentExtra: large ? 2 : 0))
		}
		// Large splits into equal halves whatever the window counts; only a block
		// that cannot hold its tightest rows in its half borrows from the other.
		let tightest = blocks.map { shape($0, singleLine: true).total(0) }
		var slots = blocks.map { _ in height / CGFloat(max(1, blocks.count)) }
		if blocks.count == 2, let index = [0, 1].first(where: { tightest[$0] > slots[$0] }) {
			slots[index] = max(slots[index], min(tightest[index], height - tightest[1 - index]))
			slots[1 - index] = height - slots[index]
		}
		if blocks.count == 1, let headline = headlineMetrics(blocks[0], size: CGSize(width: width, height: slots[0]), padding: large ? blockInsets.top : 0) {
			return Plan(slots: slots, blocks: [headline])
		}
		// Two lines a row while they fit, then one; then fewer rows.
		var shapes = zip(blocks, slots).map { content, slot in
			let twoLine = shape(content, singleLine: false)
			if twoLine.total(0) <= slot { return twoLine }
			var dense = shape(content, singleLine: true)
			while dense.total(0) > slot, dense.rows > 1 { dense.rows -= 1 }
			return dense
		}
		// Both blocks of a large widget are drawn with one set of sizes; each
		// only solves its own gaps. Bars thicken when no block exceeds two rows.
		let font = shapes.map(\.maximumFont).min() ?? QuotaBlockMetrics.maximumFont
		let few = shapes.allSatisfy { $0.rows <= 2 }
		for index in shapes.indices { shapes[index].maximumFont = font; shapes[index].few = few }
		let scale = zip(shapes, slots).map { $0.scale(height: $1) }.min() ?? 1
		return Plan(slots: slots, blocks: zip(shapes, slots).map { $0.metrics(height: $1, scale: scale) })
	}

	/// The largest headline that fits; nil falls back to the window row.
	private static func headlineMetrics(_ content: QuotaBlockContent, size: CGSize, padding: CGFloat) -> QuotaBlockMetrics? {
		guard content.headline else { return nil }
		let sizes = QuotaBlockMetrics.headlineSizes
		let font = QuotaBlockMetrics.maximumFont
		let gaps = CGFloat([content.title, content.notice, content.login].filter { $0 }.count)
		return stride(from: sizes.upperBound, through: sizes.lowerBound, by: -0.5).lazy.map { headline in
			var metrics = QuotaBlockMetrics(
				singleLine: false, rows: 1, font: font, percentFont: headline, noteFont: 10, titleFont: 11.5,
				bar: QuotaBlockMetrics.half(min(max(headline * 0.17, 5), 8)), inner: QuotaBlockMetrics.half(min(max(headline * 0.13, 3), 7)),
				gap: 0, headline: headline, padding: padding,
				nameWidth: width(content.names, font: font),
				resetWidth: width(content.resets.compactMap { $0 }, font: QuotaBlockMetrics.resetFont(font)),
				percentWidth: width(content.percents, font: headline, bold: true)
			)
			let elements = (content.title ? metrics.titleHeight : 0) + metrics.rowHeight
				+ (content.notice ? metrics.noteHeight : 0) + (content.login ? metrics.noteHeight + QuotaBlockMetrics.loginRule : 0)
			let free = size.height - elements
			metrics.gap = gaps > 0 ? QuotaBlockMetrics.half(min(free / (gaps + 2), 28)) : 0
			metrics.padding = min(max(padding, metrics.gap), 16, max(padding, (free - gaps * metrics.gap) / 2))
			return (metrics, free - gaps * max(metrics.gap, 6) >= 2 * padding)
		}.first { metrics, fits in
			fits && max(metrics.nameWidth, metrics.resetWidth) + QuotaBlockMetrics.headlineSplit + metrics.percentWidth <= size.width
		}?.0
	}

	private struct Shape {
		let content: QuotaBlockContent
		var rows: Int
		let singleLine: Bool
		/// The least blank above and below the content.
		let padding: CGFloat
		/// The most blank above and below it, as a share of the height.
		let marginShare: CGFloat
		/// How much larger than the name large draws its percentage.
		let percentExtra: CGFloat
		let width: CGFloat
		var maximumFont: CGFloat
		/// No block exceeds two rows: bars and spacing open up.
		var few = false

		private func lerp(_ low: CGFloat, _ high: CGFloat, _ scale: CGFloat) -> CGFloat { low + (high - low) * scale }
		private func font(_ scale: CGFloat) -> CGFloat { lerp(QuotaBlockMetrics.minimumFont, maximumFont, scale) }
		private func percentFont(_ scale: CGFloat) -> CGFloat { font(scale) + percentExtra * scale }
		private func titleFont(_ scale: CGFloat) -> CGFloat { lerp(10, 11.5, scale) }
		private func noteFont(_ scale: CGFloat) -> CGFloat { lerp(QuotaBlockMetrics.minimumFont, 10, scale) }
		private func bar(_ scale: CGFloat) -> CGFloat { QuotaBlockMetrics.half(lerp(2.5, few ? (percentExtra > 0 ? 7.5 : 7) : 5, scale)) }
		private func inner(_ scale: CGFloat) -> CGFloat { singleLine ? 0 : QuotaBlockMetrics.half(lerp(1, few ? 7 : 5, scale)) }
		private func gap(_ scale: CGFloat) -> CGFloat { singleLine ? lerp(1.5, 14, scale) : lerp(3, 22, scale) }

		private var gaps: CGFloat {
			CGFloat(max(0, rows + [content.title, content.reason, content.notice, content.login].filter { $0 }.count - 1))
		}

		private func elements(_ scale: CGFloat) -> CGFloat {
			let row = QuotaBlockMetrics.line(percentFont(scale)) + (singleLine ? 0 : inner(scale) + bar(scale))
			let note = QuotaBlockMetrics.line(noteFont(scale))
			return (content.title ? QuotaBlockMetrics.line(titleFont(scale)) : 0) + CGFloat(rows) * row
				+ (content.reason ? note : 0) + (content.detail ? note : 0) + (content.notice ? note : 0) + (content.login ? note + QuotaBlockMetrics.loginRule : 0)
		}

		private func group(_ scale: CGFloat) -> CGFloat { elements(scale) + gaps * gap(scale) }

		/// The block with the least blank it needs above and below.
		func total(_ scale: CGFloat) -> CGFloat { group(scale) + 2 * max(padding, gap(scale)) }

		private func limit(_ height: CGFloat) -> CGFloat { max(padding, height * marginShare) }

		/// The largest scale in 0...1 whose content and blank fit `height`.
		func scale(height: CGFloat) -> CGFloat {
			func needed(_ scale: CGFloat) -> CGFloat { group(scale) + 2 * min(max(padding, gap(scale)), limit(height)) }
			if needed(1) <= height { return 1 }
			var low: CGFloat = 0, high: CGFloat = 1
			for _ in 0 ..< 40 {
				let middle = (low + high) / 2
				if needed(middle) <= height { low = middle } else { high = middle }
			}
			return low
		}

		func metrics(height: CGFloat, scale: CGFloat) -> QuotaBlockMetrics {
			// What the sizes leave is blank, shared evenly by the gaps and the two
			// margins. One or two rows stay together rather than drift apart.
			let free = max(0, height - elements(scale))
			var spacing = gaps > 0 ? (free - 2 * min(max(padding, free / (gaps + 2)), limit(height))) / gaps : 0
			spacing = QuotaBlockMetrics.half(max(0, rows <= 2 ? min(spacing, singleLine ? 14 : 28) : spacing))
			let margin = (free - gaps * spacing) / 2
			let size = font(scale), percent = percentFont(scale)
			let resetWidth = QuotaWidgetFit.width(content.resets.compactMap { $0 }, font: QuotaBlockMetrics.resetFont(size))
			let percentWidth = QuotaWidgetFit.width(content.percents, font: percent, bold: true)
			// A name may be too long at any size: it gives way, never the
			// countdown, the percentage or the bar.
			let nameLimit = max(0, width - resetWidth - percentWidth - 3 * QuotaBlockMetrics.columnSpacing - QuotaBlockMetrics.minimumBarWidth)
			return QuotaBlockMetrics(
				singleLine: singleLine, rows: rows, font: size, percentFont: percent, noteFont: noteFont(scale), titleFont: titleFont(scale),
				bar: bar(scale), inner: inner(scale), gap: spacing,
				padding: min(max(padding, spacing), 16, max(padding, margin)),
				nameWidth: min(QuotaWidgetFit.width(content.names, font: size), nameLimit),
				resetWidth: resetWidth, percentWidth: percentWidth
			)
		}
	}

	/// The largest name font at which the widest row keeps its whole name,
	/// countdown and percentage (and a bar, on a single line). A row too wide
	/// even at the smallest font truncates its name and does not shrink the rest.
	private static func maximumFont(_ content: QuotaBlockContent, width: CGFloat, singleLine: Bool, percentExtra: CGFloat) -> CGFloat {
		func fits(_ row: Int, _ font: CGFloat) -> Bool {
			let percent = self.width(content.percents, font: font + percentExtra, bold: true)
			let resets = content.resets.map { self.width([$0].compactMap { $0 }, font: QuotaBlockMetrics.resetFont(font)) }
			return self.width([content.names[row]], font: font) + (singleLine ? resets.max() ?? 0 : resets[row]) + percent
				+ (singleLine ? 3 : 2) * QuotaBlockMetrics.columnSpacing + (singleLine ? QuotaBlockMetrics.minimumBarWidth : 0) <= width
		}
		let sized = content.names.indices.filter { fits($0, QuotaBlockMetrics.minimumFont) }
		return stride(from: QuotaBlockMetrics.maximumFont, to: QuotaBlockMetrics.minimumFont, by: -0.25)
			.first { font in sized.allSatisfy { fits($0, font) } } ?? QuotaBlockMetrics.minimumFont
	}

	static func width(_ texts: [String], font: CGFloat, bold: Bool = false) -> CGFloat {
		let face = bold ? NSFont.monospacedDigitSystemFont(ofSize: font, weight: .semibold) : NSFont.systemFont(ofSize: font)
		return texts.map { ceil(($0 as NSString).size(withAttributes: [.font: face]).width) + 1 }.max() ?? 0
	}

	static func primary(_ windows: [AppGroupQuotaWindow]) -> AppGroupQuotaWindow? {
		// max(by:) keeps the first element when the percentages tie.
		windows.max { ($0.usedPercent ?? -1) < ($1.usedPercent ?? -1) }
	}

	/// Complete sets retain the vendor order. Antigravity keeps its primary
	/// window through cropping, then shares the other clients' stable priorities.
	static func visible(_ windows: [AppGroupQuotaWindow], client: String, rows: Int) -> [AppGroupQuotaWindow] {
		guard windows.count > rows else { return windows }
		guard rows > 0 else { return [] }
		let first = client == "antigravity" ? primary(windows) : nil
		let rest = windows.filter { $0.key != first?.key }
		let shared = rest.filter { $0.isShared(for: client) }
		let others = rest.enumerated().filter { !$0.element.isShared(for: client) }.sorted {
			let left = $0.element.usedPercent ?? -1
			let right = $1.element.usedPercent ?? -1
			return left == right ? $0.offset < $1.offset : left > right
		}.map(\.element)
		return Array(((first.map { [$0] } ?? []) + shared + others).prefix(rows))
	}
}

enum WidgetLayoutContract {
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
		case (.quota, _): ["client", "tightest-window", "attribution"]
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

	init(item: DesktopUsagePricingItemV1) {
		pricedEvents = item.pricedEvents
		unpricedEvents = item.unpricedEvents
		unpricedIdentifiers = item.unpricedIdentifiers
	}

	var incomplete: Bool { unpricedEvents > 0 }
}

struct WidgetTrustCoverage {
	let pricing: WidgetTrustPricing?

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
