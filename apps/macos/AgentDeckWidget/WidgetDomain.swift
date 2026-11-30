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
	case empty

	var titleKey: String {
		switch self {
		case .partial: "Some data unavailable"
		case .aging: "Updated over 15 minutes ago"
		case .old: "Updated over 6 hours ago"
		case .empty: "No activity"
		}
	}
}

struct WidgetFooterPresentation: Equatable {
	let updateText: String
	let qualifierText: String
	let isOld: Bool

	init(qualifiers: [WidgetQualifier], relativeTime: String?, unavailableText: String? = nil, bundle: Bundle? = nil) {
		isOld = qualifiers.contains(.old)
		if let unavailableText {
			updateText = unavailableText
		} else if let relativeTime {
			updateText = WidgetCopy.format(
				isOld ? "Last updated %@" : "Updated %@",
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

struct AgentDeckWidgetEntry: TimelineEntry {
	let date: Date
	let outcome: WidgetLoadOutcome
	let kind: AgentDeckWidgetKind
	let client: WidgetClient
	let period: WidgetPeriod

	var snapshot: WidgetDesktopSnapshotV1? {
		guard case let .loaded(snapshot) = outcome else { return nil }
		return snapshot
	}

	var isPlaceholder: Bool { outcome == .placeholder }

	init(date: Date, outcome: WidgetLoadOutcome, kind: AgentDeckWidgetKind, client: WidgetClient, period: WidgetPeriod) {
		self.date = date
		self.outcome = outcome
		self.kind = kind
		self.client = client
		self.period = period
	}

	init(
		date: Date,
		snapshot: WidgetDesktopSnapshotV1?,
		kind: AgentDeckWidgetKind,
		client: WidgetClient,
		period: WidgetPeriod,
		isPlaceholder: Bool
	) {
		self.init(
			date: date,
			outcome: isPlaceholder ? .placeholder : snapshot.map(WidgetLoadOutcome.loaded) ?? .failed(.unreadable(category: .decode)),
			kind: kind,
			client: client,
			period: period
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
		guard snapshot.usage.presentation.available, scope != nil else { return .unavailable }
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
		return scope?.periods.items.first { $0.period == requested.rawValue }
	}

	func modelDisplay(_ item: DesktopPresentationModelV1) -> DesktopPresentationModelDisplay {
		item.display(inScope: entry.client.rawValue)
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
		// Codex PR #5 sixth review, P1: a shown client's latest probe can fail
		// while its prior windows are retained and displayed (C9); quotaFooterReason
		// alone stays silent whenever there is still a freshness instant to show,
		// so the failure needs its own visible qualifier rather than being
		// suppressed by the retained figures. .partial's existing "Some data
		// unavailable" wording already fits this: the *current* reading, not the
		// displayed figures themselves, is what is missing.
		let quotaHasFailure = entry.kind == .quota && presentedQuotaClients(family: family).contains { $0.failure != nil }
		if snapshot.partial || quotaHasFailure {
			result.append(.partial)
		}
		if entry.kind == .quota {
			// Codex PR #5 eleventh review, P2: quota clients already carry a
			// window-aware `stale` flag (a five-hour window at the default
			// interval is stale after 30 minutes, per architecture.md C9),
			// distinct from the generic snapshot-wide six-hour/fifteen-minute
			// cutoffs below. Deriving quota's freshness qualifier from that
			// generic ladder instead disagreed with the same client's own
			// `stale` reading on the CLI and menu bar.
			if presentedQuotaClients(family: family).contains(where: \.stale) {
				result.append(.old)
			}
		} else if let generated = WidgetTimelinePolicy.date(snapshot.generatedAt) {
			let age = now.timeIntervalSince(generated)
			if age > 6 * 60 * 60 {
				result.append(.old)
			} else if age >= 15 * 60 {
				result.append(.aging)
			}
		}
		if isEmpty(family: family), entry.kind != .quota || quotaContextFooter(family: family) == nil {
			result.append(.empty)
		}
		return result
	}

	// Codex PR #5 eighth review, P2: the quota branch must derive emptiness
	// from the clients actually presented for family, not from
	// quotaClients, which stays narrowed to the configured single client
	// even on the large family, where presentedQuotaClients shows both. A
	// configured client with no windows alongside a client that does have
	// them was rendering real figures while also appending the "No
	// activity" qualifier for the other, unpresented client's emptiness.
	func isEmpty(family: WidgetFamily) -> Bool {
		guard let scope else { return false }
		switch entry.kind {
		case .magnitude:
			guard let period else { return true }
			return period.totals.tokens == 0 && period.totals.sessions == 0
		case .composition:
			guard let period else { return true }
			return period.models.isEmpty || period.models.allSatisfy { $0.value.tokens == 0 }
		case .trust:
			let current = scope.quality.items.filter { $0.period == WidgetPeriod.today.rawValue }
			return current.isEmpty || current.flatMap(\.tiers).allSatisfy { $0.value.tokens == 0 }
		case .rhythm:
			return !scope.rhythm.available || scope.rhythm.activeDays == 0 || scope.rhythm.intensities.allSatisfy { $0 == 0 }
		case .quota:
			return presentedQuotaClients(family: family).allSatisfy { $0.windows.isEmpty }
		}
	}

	var quotaClients: [AppGroupQuotaClient] {
		guard let subscription = entry.snapshot?.subscription else { return [] }
		if entry.client == .all { return subscription.clients }
		return subscription.clients.filter { $0.client == entry.client.rawValue }
	}

	func presentedQuotaClients(family: WidgetFamily) -> [AppGroupQuotaClient] {
		guard let all = entry.snapshot?.subscription.clients else { return [] }
		if family == .systemLarge {
			// The wire reports one explicit state per client. A client with no
			// windows is still meaningful (not official, never probed, parse
			// failed, reading off, and so on), so preserve it for the large
			// widget's per-client reason instead of silently dropping the card.
			if all.contains(where: { $0.quotaContext.value != nil }) {
				return all.filter { $0.quotaContext.value == nil && !$0.windows.isEmpty }
			}
			return Array(all.prefix(2))
		}
		return quotaClients.prefix(1).filter { $0.quotaContext.value == nil }
	}

	func quotaContextFooter(family: WidgetFamily) -> String? {
		guard presentedQuotaClients(family: family).isEmpty else { return nil }
		let candidates = family == .systemLarge ? entry.snapshot?.subscription.clients ?? [] : Array(quotaClients.prefix(1))
		let reasons = candidates.compactMap { $0.quotaContext.value?.reason }
		switch reasons.first(where: { $0 != .unrecognized }) ?? reasons.first {
		case .contextChanged, .signedOut, .nonSubscription: return "Sign-in changed"
		case .identityKeyReset: return "Prior quota unlinked"
		case .unrecognized: return "Data unavailable"
		case nil: return nil
		}
	}

	/// The plan a large block names beside its client, by the menu bar's rule:
	/// the quota side's plan, else the confirmed, current sign-in's one value
	/// while there is quota for it to be confirmed against.
	/// The sign-in's stops being true at `expires`.
	func quotaPlan(_ client: AppGroupQuotaClient, family: WidgetFamily) -> (name: String, expires: Date?)? {
		guard family == .systemLarge, entry.snapshot?.subscription.reading == true, client.applicable,
			client.failure != .probeDisabled, client.quotaContext.value == nil else { return nil }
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

	func quotaLogin(_ client: AppGroupQuotaClient, family: WidgetFamily) -> Login? {
		guard family == .systemLarge, surface == .data, entry.snapshot?.subscription.reading == true,
			client.applicable, client.failure != .probeDisabled, client.quotaContext.value == nil, !client.windows.isEmpty,
			let id = client.identity.value, id.state == .identified, id.freshness == .current,
			let email = id.emailMasked.value, let raw = id.currentUntil.value,
			let expires = AppGroupQuotaClient.timestamp(raw), entry.date < expires
		else { return nil }
		return Login(email: email, expires: expires,
			associationUnconfirmed: (client.client == "codex" || id.quotaAssociation.value != nil)
				&& id.quotaAssociation.value != .confirmed)
	}

	/// The header's scope label for a quota widget. Small and medium narrow
	/// an `.all`-configured widget down to one client (presentedQuotaClients'
	/// own selection), so the header must name that client rather than
	/// keep claiming "All clients" while showing only one of them. Large
	/// labels the clients actually present in the snapshot, independently of intent.
	func quotaScopeClient(family: WidgetFamily) -> WidgetClient {
		if family == .systemLarge {
			let shown = presentedQuotaClients(family: family)
			if shown.count == 1, let client = shown.first,
				let resolved = WidgetClient(rawValue: client.client) {
				return resolved
			}
			return .all
		}
		guard entry.client == .all,
			let shown = presentedQuotaClients(family: family).first ?? quotaClients.first,
			let resolved = WidgetClient(rawValue: shown.client)
		else {
			return entry.client
		}
		return resolved
	}

	/// The oldest observation among the windows actually displayed -- not
	/// the client-level observed_at, which BuildSubscription derives from
	/// the newest window or envelope and can therefore be fresher than a
	/// displayed window after a partial update leaves the client's windows
	/// at different ages. `shown` names, per client, the windows the view drew;
	/// without it every window the family may show counts. A window from a
	/// snapshot without per-window times has its client's time.
	func quotaFooterObservedAt(family: WidgetFamily, shown: [String: [String]]? = nil) -> String? {
		presentedQuotaClients(family: family)
			.flatMap { client in
				quotaWindows(for: client, family: family)
					.filter { shown == nil || shown?[client.client]?.contains($0.key) == true }
					.compactMap { $0.observedAt ?? client.observedAt }
			}
			.compactMap { value in WidgetTimelinePolicy.date(value).map { (value, $0) } }
			.min { $0.1 < $1.1 }?.0
	}

	func quotaFooterReason(family: WidgetFamily) -> DesktopQuotaReasonV1? {
		let shown = presentedQuotaClients(family: family)
		guard quotaFooterObservedAt(family: family) == nil else { return nil }
		return shown.compactMap { !$0.applicable ? ($0.applicableReason ?? .notOfficial) : $0.failure }.first ?? .neverProbed
	}

	func quotaWindows(for client: AppGroupQuotaClient, family: WidgetFamily) -> [DesktopSubscriptionWindowV1] {
		if family == .systemSmall {
			// The wire resolves the tightest window once, from vendor order
			// (C11); recomputing a tie-break here by key could disagree with
			// that producer-selected choice whenever two windows share the
			// highest percentage and their key order differs from vendor
			// order. Honor tightestWindowKey when it names one of this
			// client's windows; fall back to the local tie-break only when
			// it does not (defensive, not expected in practice).
			if let key = client.tightestWindowKey, let tightest = client.windows.first(where: { $0.key == key }) {
				return [tightest]
			}
			return Array(client.windows.sorted { lhs, rhs in
				lhs.usedPercent == rhs.usedPercent ? lhs.key < rhs.key : lhs.usedPercent > rhs.usedPercent
			}.prefix(1))
		}
		// Codex PR #5 eleventh/twelfth review, P2: the Codex adapter
		// deliberately supports an arbitrary window count, and the large
		// widget's own contract calls for every window from each client -- a
		// fixed row cap here silently dropped a bucket beyond it, which can
		// be the one that actually limits the user. Render every reported
		// window on both medium and large instead of truncating either.
		return client.windows
	}

	/// The title-line `Account attribution unconfirmed` notice: Claude only,
	/// and only while the client-level attribution is unconfirmed (A13; the
	/// menu bar applies the same condition).
	func quotaNeedsAttribution(_ client: AppGroupQuotaClient) -> Bool {
		client.client == "claude" && !client.attributionConfirmed && client.failure != .probeDisabled
	}

	var chartValues: [Double] {
		guard let scope else { return [] }
		if entry.kind == .rhythm {
			return scope.rhythm.intensities.map(Double.init)
		}
		return scope.daily.items.map { WidgetFormat.chartValue($0.value) }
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
				+ (content.reason ? note : 0) + (content.notice ? note : 0) + (content.login ? note + QuotaBlockMetrics.loginRule : 0)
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

	/// The account-wide windows, by their stable wire keys. The display name
	/// decides nothing: the vendor may name the main limit or leave another
	/// one unnamed.
	static func isShared(_ key: String, client: String) -> Bool {
		(client == "claude" ? ["five_hour", "seven_day"] : ["codex", "codex_secondary"]).contains(key)
	}

	/// Vendor order while everything is shown; otherwise the shared windows
	/// first, then the others by used percent.
	static func visible(_ windows: [DesktopSubscriptionWindowV1], client: String, rows: Int) -> [DesktopSubscriptionWindowV1] {
		guard windows.count > rows else { return windows }
		let others = windows.filter { !isShared($0.key, client: client) }.enumerated()
			.sorted { $0.element.usedPercent == $1.element.usedPercent ? $0.offset < $1.offset : $0.element.usedPercent > $1.element.usedPercent }
			.map(\.element)
		return Array((windows.filter { isShared($0.key, client: client) } + others).prefix(rows))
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
		case (.quota, .systemLarge): ["codex", "claude", "windows", "attribution"]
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
		let value = decimal(current ?? known)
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
		guard let value else { return "—" }
		let parsed = decimal(value)
		if abs(parsed.rounded() - parsed) < 0.05 {
			return String(format: "%.0f%%", parsed)
		}
		return String(format: "%.1f%%", parsed)
	}

	static func percentage(_ value: Int64, total: Int64) -> String? {
		guard total > 0 else { return nil }
		return String(format: "%.2f", Double(value) * 100 / Double(total))
	}

	static func chartValue(_ value: DesktopPresentationValueV1) -> Double {
		value.costIncomplete ? Double(value.tokens) : decimal(value.providerCost)
	}

	static func date(_ value: String) -> String {
		let parser = DateFormatter()
		parser.locale = Locale(identifier: "en_US_POSIX")
		parser.calendar = Calendar(identifier: .gregorian)
		parser.dateFormat = "yyyy-MM-dd"
		guard let date = parser.date(from: value) else { return value }
		let formatter = DateFormatter()
		formatter.locale = .current
		formatter.setLocalizedDateFormatFromTemplate("MMM d")
		return formatter.string(from: date)
	}

	static func weekday(_ canonical: String, short: Bool = false) -> String {
		let weekdays = ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"]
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

	init(tier: DesktopUsageQualityTierV1) {
		quality = tier.quality
		share = tier.share
		costIncomplete = tier.value.costIncomplete
		// An incomplete cost is unknown, not zero, so the projected token amount
		// is the only figure this tier can honestly state.
		amount = tier.value.costIncomplete
			? .tokens(WidgetFormat.tokens(tier.value.tokens))
			: .cost(WidgetFormat.cost(tier.value.providerCost, known: tier.value.providerCost, incomplete: false))
	}
}

struct WidgetTrustProviderRow: Identifiable, Equatable, Sendable {
	var id: String { provider }
	let provider: String
	let tier: WidgetTrustTier
}

struct WidgetTrustPricing: Equatable, Sendable {
	let coverage: String
	let incomplete: Bool
	let unpricedIdentifiers: [String]

	init(item: DesktopUsagePricingItemV1) {
		coverage = item.coverage
		incomplete = item.unpricedEvents > 0
		unpricedIdentifiers = item.unpricedIdentifiers
	}
}

extension WidgetSurfaceModel {
	var trustTiers: [WidgetTrustTier] {
		let aggregate = scope?.quality.items.first {
			$0.period == WidgetPeriod.today.rawValue && $0.provider == nil
		}
		return (aggregate?.tiers ?? []).map(WidgetTrustTier.init(tier:))
	}

	var trustHeadline: WidgetTrustTier? {
		trustTiers.first { $0.quality == "determinable" }
	}

	var trustProviders: [WidgetTrustProviderRow] {
		let items = scope?.quality.items.filter {
			$0.period == WidgetPeriod.today.rawValue && $0.provider != nil
		} ?? []
		return items.compactMap { item in
			guard let provider = item.provider else { return nil }
			let tiers = item.tiers.map(WidgetTrustTier.init(tier:))
			guard let tier = tiers.first(where: { $0.quality == "determinable" }) ?? tiers.first else {
				return nil
			}
			return WidgetTrustProviderRow(provider: provider, tier: tier)
		}
	}

	var trustPricing: WidgetTrustPricing? {
		scope?.pricing.items
			.first { $0.period == WidgetPeriod.today.rawValue }
			.map(WidgetTrustPricing.init(item:))
	}

	/// True when today's attribution or pricing leaves a monetary figure unknown.
	var trustCostIncomplete: Bool {
		trustTiers.contains { $0.costIncomplete } || trustPricing?.incomplete == true
	}
}
