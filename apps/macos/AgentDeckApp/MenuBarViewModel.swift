@_spi(DesktopApp) import AgentDeckShared
import AppKit
import Foundation
import Observation

enum MenuBarPanel: String, CaseIterable, Identifiable, Sendable {
	case quota
	case usage
	case breakdown
	case attribution
	case sessions

	var id: String { rawValue }

	var title: String {
		switch self {
		case .quota: t(DesktopCopy.panelQuota)
		case .usage: t(DesktopCopy.panelUsage)
		case .breakdown: t(DesktopCopy.panelBreakdown)
		case .attribution: t(DesktopCopy.panelAttribution)
		case .sessions: t(DesktopCopy.panelSessions)
		}
	}

	var symbol: String {
		switch self {
		case .quota: "gauge.open.with.lines.needle.33percent"
		case .usage: "chart.bar"
		case .breakdown: "chart.pie"
		case .attribution: "checkmark.shield"
		case .sessions: "chevron.left.forwardslash.chevron.right"
		}
	}

	var selectedSymbol: String {
		switch self {
		case .usage: "chart.bar.fill"
		case .breakdown: "chart.pie.fill"
		case .attribution: "checkmark.shield.fill"
		case .quota, .sessions: symbol
		}
	}
}

enum NoticeSeverity: Equatable, Sendable {
	case error
	case warning

	var symbol: String {
		switch self {
		case .error: "xmark.octagon"
		case .warning: "exclamationmark.triangle"
		}
	}
}

struct MenuBarNotice: Identifiable, Equatable, Sendable {
	let id: String
	let text: String
	let severity: NoticeSeverity
	let opensHealthDetail: Bool
}

enum MenuBarRefreshActionState: Equatable, Sendable {
	case idle
	case running
	case succeeded
	case failed
}

struct FilterOption: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let value: String?
}

struct PanelTab: Identifiable, Equatable, Sendable {
	let id: MenuBarPanel
	let title: String
	let symbol: String
	let selectedSymbol: String
	let marked: Bool
	let accessibilityLabel: String
}

struct MenuBarHero: Equatable, Sendable {
	let scopeLine: String
	let amount: PanelMoney
	/// What the amount leaves out; empty when it is complete.
	let hint: [String]
	let tokens: String
	/// Counts in reading order, or the one reason there are none.
	let counts: [String]
}

struct StatChip: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let value: String
	var hint: [String] = []
	var accented = false
}

struct TrendBucket: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let tokens: Int64
	let events: Int64
	let cost: String
	let magnitude: Double
	let inWindow: Bool
	let accessibilityValue: String
}

enum PanelTone: Equatable, Sendable {
	case series(Int)
	case good
	case info
	case warning
}

/// One row of a card; `share` is nil when there is nothing to compare.
struct PanelRowModel: Identifiable, Equatable, Sendable {
	struct Segment: Equatable, Sendable {
		let tone: PanelTone
		let share: Double
	}

	let id: String
	let name: String
	var client: String? = nil
	let tone: PanelTone
	let value: String
	let share: Double?
	var segments: [Segment]? = nil
	var hint: [String] = []

	var label: String { [name, client].compactMap { $0 }.joined(separator: " · ") }
	var shareText: String { DesktopFormat.share(share) }
}

struct UsagePanelModel: Equatable, Sendable {
	let available: Bool
	let buckets: [TrendBucket]
	let chips: [StatChip]
	let emptyCopy: String?
	var peakID: String? = nil
}

enum PanelContentState: Equatable, Sendable {
	case ready
	case empty
	case unavailable
}

struct BreakdownPanelModel: Equatable, Sendable {
	let state: PanelContentState
	var models: [PanelRowModel] = []
	var tokenMix: [PanelRowModel] = []
	var clientRows: [PanelRowModel] = []
}

struct AttributionPanelModel: Equatable, Sendable {
	let state: PanelContentState
	var tiers: [PanelRowModel] = []
	var providers: [PanelRowModel] = []
	var models: [PanelRowModel] = []
	var executionTiers: [PanelRowModel] = []
	/// nil when the period has no coverage figure.
	var coverage: Double? = nil
	var unpricedModels: [String] = []

	/// Nothing has an amount: there is no share to draw a bar or a column of.
	var modelsShared: Bool { models.contains { $0.share != nil } }
	var providersShared: Bool { providers.contains { $0.share != nil } }
}

enum WorkSignalSection: String, CaseIterable, Identifiable, Equatable, Hashable, Sendable {
	case activity
	case workflow
	case tooling

	var id: Self { self }
}

enum WorkSignalPresentationState: Equatable, Sendable {
	case captured
	case uncaptured
}

struct WorkSignalSummary: Identifiable, Equatable, Sendable {
	let id: WorkSignalSection
	let title: String
	let value: String?
}

struct WorkSignalActivitySubrow: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let shareText: String
	let costText: String
}

struct WorkSignalActivityRow: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let share: Double?
	let shareText: String
	let costText: String
	let eventsText: String
	let seriesIndex: Int
	let subrows: [WorkSignalActivitySubrow]
}

struct WorkSignalMetric: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let value: String
	let note: String?
}

struct WorkSignalToolRow: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let callsText: String
	let shareText: String
}

struct WorkSignalPanelModel: Equatable, Sendable {
	let state: WorkSignalPresentationState
	let uncapturedSections: Set<WorkSignalSection>
	let summaries: [WorkSignalSummary]
	let activityRows: [WorkSignalActivityRow]
	let workflowMetrics: [WorkSignalMetric]
	let topFileText: String
	let toolingRows: [WorkSignalToolRow]
	let topMCPText: String

	var hasData: Bool { summaries.contains { $0.value != nil && $0.value != "—" } }
}

/// The Sessions tab. Every figure in it comes from one session-scope view;
/// the legacy all-session `sessions` section never feeds it, so an absent
/// view is shown as legacy rather than as Work.
struct SessionsPanelModel: Equatable, Sendable {
	let scope: SessionScopePanelModel

	var workSignals: WorkSignalPanelModel { scope.workSignals }
}

struct RhythmCell: Identifiable, Equatable, Sendable {
	let id: String
	let weekday: Int
	let hour: Int
	/// 0 for nothing, then five steps of the busiest cell.
	let level: Int
	let tokens: Int64
	let cost: String
	let accessibilityLabel: String
	let accessibilityValue: String
}

struct RhythmBlockModel: Equatable, Sendable {
	let available: Bool
	var figures: [StatChip] = []
	var cells: [RhythmCell] = []
	var calendar: [TrendBucket] = []
	var totals: [StatChip] = []
}

struct SwitchTargetChoice: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let target: ProviderSwitchTarget
}

struct SwitchOptionRow: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let detail: String?
	let enabled: Bool
	let isCurrent: Bool
	let target: ProviderSwitchTarget?
	let choices: [SwitchTargetChoice]
}

struct SwitchClientSection: Identifiable, Equatable, Sendable {
	let id: String
	let title: String
	let rows: [SwitchOptionRow]
}

struct FooterModel: Equatable, Sendable {
	let routesText: String
	let sections: [SwitchClientSection]
	let switchingAvailable: Bool
}

enum SwitchPresentation: Equatable, Sendable {
	case none
	case confirming(target: ProviderSwitchTarget, message: String)
	case inFlight(message: String)
	case failed(message: String, detail: String)
	case indeterminate(message: String, detail: String)
	case succeeded(message: String)

	var blocksSurface: Bool {
		if case .inFlight = self { return true }
		return false
	}
}

struct HealthCheckRow: Identifiable, Equatable, Sendable {
	let id: String
	let name: String
	let status: String
	let severity: NoticeSeverity?
	let recovery: String?
	let code: String?
	let count: Int?
	let supportedCount: Int?
	let cause: String?
	let recoveryProse: String?
	var reasonLabel: String? = nil
	var effect: String? = nil
	var actionLabel: String? = nil
	var actionContent: String? = nil
	var checkName: String? = nil
	var failure: String? = nil

	var hasDisclosure: Bool { cause != nil || failure != nil || recoveryProse != nil || effect != nil || actionContent != nil || !(recovery ?? "").isEmpty }
	var opensInHealthList: Bool { severity != nil || (checkName == "price_freshness" && failure != nil) }
	func accessibilityText(expanded: Bool) -> String {
		var summary = [name]
		if let count, count > 0, reasonLabel != nil {
			summary.append(t(DesktopCopy.healthAffectedCount, Int64(count)))
		}
		summary.append(status)
		return (summary + (expanded ? [reasonLabel, cause, failure, recoveryProse, effect].compactMap { $0 } : [])).joined(separator: ", ")
	}
}

struct HealthDetailModel: Equatable, Sendable {
	/// Checks that did not pass first, then the rest; both in doctor order.
	let rows: [HealthCheckRow]
	/// Conditions of the snapshot itself that ask nothing of the user.
	let notes: [String]
	let source: String

	/// Whether any check did not pass. Snapshot notes ask nothing of the user
	/// and do not count.
	var hasProblem: Bool { rows.contains { $0.severity != nil } }

	/// The list uses these groups rather than changing a row's severity to keep
	/// related pricing checks together.
	var listSections: (visible: [HealthCheckRow], folded: [HealthCheckRow]) {
		var visible = rows.filter(\.opensInHealthList)
		var folded = rows.filter { !$0.opensInHealthList }
		guard let catalog = rows.first(where: { $0.checkName == "prices" }),
			let age = rows.first(where: { $0.checkName == "price_freshness" }) else { return (visible, folded) }
		let pair = [catalog, age]
		let ids = Set(pair.map(\.id))
		func keepTogether(_ group: inout [HealthCheckRow]) {
			guard let first = group.firstIndex(where: { ids.contains($0.id) }) else { return }
			group.removeAll { ids.contains($0.id) }
			group.insert(contentsOf: pair, at: first)
		}
		if catalog.opensInHealthList || age.opensInHealthList {
			keepTogether(&visible)
			folded.removeAll { ids.contains($0.id) }
		} else {
			keepTogether(&folded)
		}
		return (visible, folded)
	}
}

/// One hold on the coordinator's publications, released exactly once by
/// whichever signal comes first.
@MainActor
final class PublicationHold {
	private var coordinator: DesktopRefreshCoordinator?

	init(_ coordinator: DesktopRefreshCoordinator) {
		coordinator.holdPublications()
		self.coordinator = coordinator
	}

	func release() {
		coordinator?.releasePublications()
		coordinator = nil
	}
}

/// The only place coordinator state becomes presentation values. It owns no
/// refresh state machine, executes no process, decodes no wire, and never
/// touches the App Group cache; views read this and compute nothing themselves.
@MainActor
@Observable
final class MenuBarViewModel {
	let coordinator: DesktopRefreshCoordinator
	let switchController: SwitchController
	let preferences: DesktopPreferences
	/// The window's session-scope state; it outlives tab and filter changes.
	let sessionScope: SessionScopeController

	var selectedClient = "all"
	@ObservationIgnored private var explicitRefreshPending = false
	var selectedPeriod = "today"
	var selectedPanel: MenuBarPanel = .quota

	// MARK: Selection intents

	// Controls and the measurement driver change the selection only through
	// these entry points, so `select.intent` marks the same work for both.
	// Its dimension count (1 client, 2 period, 3 panel) lets P03 be judged per dimension.
	func selectClient(_ id: String) {
		PerfTrace.mark(.selectIntent, PerfCount("dimension", 1))
		markSelectionPending()
		selectedClient = id
	}

	func selectPeriod(_ id: String) {
		PerfTrace.mark(.selectIntent, PerfCount("dimension", 2))
		markSelectionPending()
		selectedPeriod = id
	}

	func selectPanel(_ panel: MenuBarPanel) {
		PerfTrace.mark(.selectIntent, PerfCount("dimension", 3))
		markSelectionPending()
		selectedPanel = panel
	}

	private func markSelectionPending() {
		holdPublicationsUntilSelectionShown()
		guard PerfTrace.isEnabled else { return }
		PerfFrameProbe.shared.beginSelection()
	}

	/// A publication installed between a selection and its frame would replace
	/// that frame with a full rebuild of the surface. Hold it until the frame
	/// that shows the selection has reached the display (at most 300 ms).
	private func holdPublicationsUntilSelectionShown() {
		let hold = PublicationHold(coordinator)
		CATransaction.setCompletionBlock {
			DispatchQueue.main.async {
				MainActor.assumeIsolated {
					guard let screen = NSScreen.main else { return hold.release() }
					// The display link retains its target until it is invalidated.
					let target = FirstRefreshTarget { DispatchQueue.main.async { MainActor.assumeIsolated { hold.release() } } }
					screen.displayLink(target: target, selector: #selector(FirstRefreshTarget.tick(_:))).add(to: .main, forMode: .common)
				}
			}
		}
		DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(300)) { MainActor.assumeIsolated { hold.release() } }
	}

	/// The identity and hero totals of the data frame this selection renders.
	var perfDataFrame: PerfDataFrame? {
		guard PerfTrace.isEnabled, let snapshot, let period = activePeriod else { return nil }
		let publication = coordinator.servingHeader?.publicationID ?? snapshot.generatedAt
		var day: Int64 = 0
		if let date = DesktopFormat.timestamp(snapshot.generatedAt) {
			let parts = Calendar.current.dateComponents([.year, .month, .day], from: date)
			let year: Int = parts.year ?? 0
			let month: Int = parts.month ?? 0
			let dayOfMonth: Int = parts.day ?? 0
			day = Int64(year * 10000 + month * 100 + dayOfMonth)
		}
		return PerfDataFrame(
			key: PerfDataFrame.key(publication: publication, client: selectedClient, period: selectedPeriod, panel: presentedPanel.rawValue),
			tokens: period.totals.tokens, events: period.totals.events, sessions: period.totals.sessions,
			client: PerfDataFrame.code(client: selectedClient), period: PerfDataFrame.code(period: period.period),
			day: day, cost: PerfDataFrame.cost(period.totals), partial: qualifiers.contains(.partial) ? 1 : 0,
			committed: Int64(coordinator.servingHeader?.usageCoverage.committed ?? 0),
			sources: Int64(coordinator.servingHeader?.usageCoverage.sources ?? 0),
			coverageComplete: coordinator.servingHeader?.usageCoverage.state == "complete" ? 1 : 0)
	}
	var showsHealthDetail = false
	private(set) var copiedHealthRowID: String?
	@ObservationIgnored private var healthCopyGeneration = UUID()
	var pendingConfirmation: ProviderSwitchTarget?
	private(set) var providerPickerClient: ProviderSwitchPickerModel.Client?
	private(set) var collapsedSectionIDs = Set<String>()

	private var dateRevision: UInt64 = 0
	@ObservationIgnored private let now: () -> Date

	init(
		coordinator: DesktopRefreshCoordinator,
		switchController: SwitchController,
		preferences: DesktopPreferences,
		sessionScopeReader: (any DesktopSessionScopeReading)? = nil,
		now: @escaping () -> Date = Date.init
	) {
		self.coordinator = coordinator
		self.switchController = switchController
		self.preferences = preferences
		self.sessionScope = SessionScopeController(reader: sessionScopeReader)
		self.now = now
	}

	var currentDate: Date { now() }

	/// Date changes invalidate Observation even when no new publication arrives.
	func invalidateDate() {
		dateRevision &+= 1
	}

	var nextDateInvalidationDelay: TimeInterval {
		let instant = now()
		var calendar = Calendar(identifier: .gregorian)
		let zone = coordinator.servingHeader?.timezone ?? "Local"
		calendar.timeZone = zone == "Local" ? .current : TimeZone(identifier: zone) ?? .current
		let start = calendar.startOfDay(for: instant)
		let next = calendar.date(byAdding: .day, value: 1, to: start)!
		return max(0.001, next.timeIntervalSince(instant))
	}

	// MARK: Surface and qualifiers

	var presentation: DesktopPresentationState {
		_ = dateRevision
		return DesktopPresentationState.derive(from: coordinator.state, now: now())
	}

	var surface: DesktopPresentationSurface { presentation.surface }

	var qualifiers: [DesktopPresentationQualifier] {
		var values = presentation.qualifiers
		if coordinator.servingHeader?.freshness == "stale", !values.contains(.stale), !values.contains(.aged) {
			values.insert(.stale, at: 0)
		}
		return values
	}

	var isRefreshing: Bool {
		refreshActionState == .running
	}

	var refreshActionState: MenuBarRefreshActionState {
		switch coordinator.fullAttempt {
		case .idle: .idle
		case .running: .running
		case .succeeded: .succeeded
		case .failed: .failed
		}
	}

	var refreshActionText: String {
		switch refreshActionState {
		case .idle: t(DesktopCopy.refreshAction)
		case .running: t(DesktopCopy.refreshingAction)
		case .succeeded: t(DesktopCopy.updatedAction)
		case .failed: t(DesktopCopy.retry)
		}
	}

	var refreshActionAccessibilityLabel: String {
		refreshActionState == .failed ? t(DesktopCopy.refreshFailedAction) : refreshActionText
	}

	var refreshActionSymbol: String {
		switch refreshActionState {
		case .idle: "arrow.clockwise"
		case .running: "hourglass"
		case .succeeded: "checkmark"
		case .failed: "exclamationmark.circle.fill"
		}
	}

	var usageRoundNotice: DesktopCopy.UsageRoundNotice? {
		guard let round = coordinator.usageRoundObservation else { return nil }
		return DesktopCopy.UsageRoundNotice(malformed: round.malformed, hasSourceIssues: round.hasSourceIssues)
	}

	/// A failed refresh moves ahead of the count, out of the scrolling strip.
	var pinnedRefreshFailure: String? {
		guard refreshActionState == .failed, usageRoundNotice != nil else { return nil }
		return errorCopy
	}

	var refreshAnnouncement: String? {
		guard !showsScanProgressStatus else { return nil }
		let status: String
		switch refreshActionState {
		case .idle: return nil
		case .running: return t(DesktopCopy.refreshingAction)
		case .succeeded: status = t(DesktopCopy.updatedAction)
		case .failed: status = errorCopy
		}
		guard let notice = usageRoundNotice else { return status }
		return [status, notice.scope, notice.result, notice.detail].compactMap { $0 }.joined(separator: "\n")
	}

	var completedRefreshGeneration: Int? {
		switch coordinator.fullAttempt {
		case let .succeeded(generation, _), let .failed(generation, _, _): generation
		case .idle, .running: nil
		}
	}

	@ObservationIgnored private var popoverPresented = false
	@ObservationIgnored private var announcedRefreshGeneration: Int?

	func takeRefreshAnnouncement() -> String? {
		guard popoverPresented, let generation = completedRefreshGeneration,
			generation != announcedRefreshGeneration else { return nil }
		announcedRefreshGeneration = generation
		return providerPickerClient == nil ? refreshAnnouncement : nil
	}

	/// A refresh can publish progress while retaining readable data.
	var showsScanProgressStatus: Bool {
		guard coordinator.scanProgress != nil else { return false }
		if case .refreshing = coordinator.state { return true }
		return false
	}

	/// Nothing is drawn before the helper has reported anything.
	var showsScanLine: Bool { showsScanProgressStatus && (coordinator.scanProgress?.sequence ?? 0) > 0 }

	var scanProgressStageText: String? {
		guard let progress = coordinator.scanProgress else { return nil }
		return switch progress.stage {
		case .waiting: t(DesktopCopy.scanWaiting)
		case .checking: t(DesktopCopy.scanChecking)
		case .importing: t(DesktopCopy.scanImporting)
		case .statistics: t(DesktopCopy.scanStatistics)
		case .completed: t(DesktopCopy.scanFinished)
		}
	}

	struct ScanCount: Equatable {
		let label: String
		let value: String
	}

	private struct ScanFileProgress {
		let processed: Int
		let total: Int

		init?(_ domain: DesktopScanDomainProgress) {
			guard let total = domain.total, total >= 0 else { return nil }
			self.total = total
			// Clamp before adding so even an oversized report cannot overflow.
			let committed = min(total, max(0, domain.committed))
			processed = domain.state == "completed" ? total
				: committed + min(total - committed, max(0, domain.skipped))
		}

		var fraction: Double { total == 0 ? 1 : Double(processed) / Double(total) }
		var text: String { t(DesktopCopy.scanFileCounts, DesktopFormat.count(Int64(processed)), DesktopFormat.count(Int64(total))) }
	}

	/// Both consumers must finish. The one with the lower completion ratio
	/// determines the visible import progress, even if their inventories differ.
	private var scanImportProgress: ScanFileProgress? {
		guard let progress = coordinator.scanProgress, let usage = ScanFileProgress(progress.usage),
			let session = ScanFileProgress(progress.session) else { return nil }
		return usage.fraction <= session.fraction ? usage : session
	}

	/// Usage and session files, or nil while their number is not known yet.
	var scanProgressCounts: [ScanCount]? {
		guard let progress = coordinator.scanProgress else { return nil }
		func value(_ domain: DesktopScanDomainProgress) -> String? {
			if domain.state == "failed" { return t(DesktopCopy.failing) }
			return ScanFileProgress(domain)?.text ?? (domain.state == "completed" ? t(DesktopCopy.scanComplete) : nil)
		}
		let counts = [(DesktopCopy.panelUsage, progress.usage), (DesktopCopy.panelSessions, progress.session)].compactMap { key, domain in
			value(domain).map { ScanCount(label: t(key), value: $0) }
		}
		return counts.isEmpty ? nil : counts
	}

	var scanProgressHint: [String] {
		let counts = scanProgressCounts.map { $0.map { "\($0.label) \($0.value)" }.joined(separator: " · ") }
		return [scanProgressStageText, counts].compactMap { $0 }
	}

	/// The stages reserve space for checking sources and preparing statistics.
	var scanProgressFraction: Double {
		guard let progress = coordinator.scanProgress else { return 0 }
		switch progress.stage {
		case .waiting: return 0.06
		case .checking: return 0.14
		case .importing: return 0.14 + 0.7 * (scanImportProgress?.fraction ?? 0)
		case .statistics: return 0.92
		case .completed: return 1
		}
	}

	var snapshot: DesktopSnapshotV1? { presentation.snapshot?.data }

	/// Normally only the age of the snapshot's own `generated_at`; past six
	/// hours it spells out that this is the last one.
	var freshnessText: String? {
		guard !usageUnreadable, !isPreparingUsage, let generatedAt = presentation.snapshot?.data.generatedAt else { return nil }
		return DesktopFormat.timestamp(generatedAt).map { now().timeIntervalSince($0) > 6 * 3600 } == true
			? t(DesktopCopy.freshnessLastUpdated, DesktopFormat.ago(generatedAt, now: now()))
			: DesktopFormat.age(generatedAt, now: now())
	}

	/// The same words the user reads, in the fixed qualifier order, so an
	/// assistive reader is told what a sighted reader is told.
	var qualifierSummary: String? {
		var parts = [String]()
		if qualifiers.contains(.stale) || qualifiers.contains(.aged), let freshnessText {
			parts.append(freshnessText)
		}
		if qualifiers.contains(.offline) { parts.append(t(DesktopCopy.offline)) }
		if qualifiers.contains(.failing) { parts.append(t(DesktopCopy.failing)) }
		if isPreparingUsage {
			parts.append(t(DesktopCopy.heroPreparing))
		} else if qualifiers.contains(.partial) {
			parts.append(t(DesktopCopy.partial))
		}
		if qualifiers.contains(.empty) { parts.append(emptyCopy) }
		guard !parts.isEmpty else { return nil }
		return t(DesktopCopy.qualifierList, parts.joined(separator: " · "))
	}

	/// `empty` describes the day only on a current, issue-free surface; with any
	/// freshness or reachability qualifier it describes the snapshot instead.
	var emptyCopy: String {
		let qualified = qualifiers.contains(.stale) || qualifiers.contains(.aged)
			|| qualifiers.contains(.offline) || qualifiers.contains(.failing)
		return qualified ? t(DesktopCopy.emptySnapshot) : t(DesktopCopy.emptyToday)
	}

	/// The last refresh ended because another AgentDeck program kept the state.
	private var stateWasBusy: Bool {
		guard case .degraded(_, .helper(.stateBusy)) = coordinator.state else { return false }
		return true
	}

	var errorCopy: String {
		guard presentation.snapshot != nil else { return t(stateWasBusy ? DesktopCopy.stateBusyNoData : DesktopCopy.firstRefreshFailed) }
		return t(stateWasBusy ? DesktopCopy.stateBusyShowingPrevious : DesktopCopy.refreshFailedShowingPrevious)
	}

	var errorBodyCopy: String? {
		presentation.snapshot == nil ? t(stateWasBusy ? DesktopCopy.stateBusyDetail : DesktopCopy.firstRefreshEmpty) : nil
	}

	var hasSchemaSignal: Bool { snapshot?.health.checks.contains { $0.code == "schema_ahead" } ?? false }
	/// A missing usage projection can also be a zero withheld during collection.
	var usageUnreadable: Bool { !hasSchemaSignal && snapshot?.usage.presentation.available == false && !isPreparingUsage }
	var sectionUnavailableText: String { t(hasSchemaSignal ? DesktopCopy.schemaSignalSectionUnavailable : DesktopCopy.sectionUnavailable) }
	var switchingUnavailableText: String { t(hasSchemaSignal ? DesktopCopy.schemaSignalSwitchUnavailable : DesktopCopy.switchingUnavailable) }

	// MARK: Notice strip

	/// Only what needs the user: a condition that failed, or one that has a
	/// recovery. The rest is behind the health button, which carries a dot.
	var notices: [MenuBarNotice] {
		guard let envelope = presentation.snapshot else {
			guard surface == .errorSurface, pinnedRefreshFailure == nil else { return [] }
			return [MenuBarNotice(id: "refresh.first", text: errorCopy, severity: .error, opensHealthDetail: false)]
		}
		var result = [MenuBarNotice]()
		if case .failed = coordinator.fullAttempt {
			if pinnedRefreshFailure == nil {
				result.append(MenuBarNotice(id: "refresh.failed", text: errorCopy, severity: .error, opensHealthDetail: false))
			}
		} else {
			switch coordinator.widgetPublication {
			case .failedBeforeCommit, .indeterminateAfterCommit:
				result.append(MenuBarNotice(id: "widget.publication", text: t(DesktopCopy.widgetPublicationFailed),
					severity: .warning, opensHealthDetail: false))
			default:
				break
			}
		}
		if hasSchemaSignal {
			result.append(MenuBarNotice(id: "schema", text: t(DesktopCopy.schemaSignalNotice), severity: .error, opensHealthDetail: true))
		}
		if usageUnreadable {
			result.append(MenuBarNotice(id: "usage", text: t(DesktopCopy.failing), severity: .error, opensHealthDetail: false))
		}
		let health = envelope.data.health
		if health.available {
			let failing = health.checks.filter { $0.name != "price_freshness" && healthSeverity($0) != nil }
			for (index, check) in failing.filter({ healthReasonCopy($0.reason) != nil && $0.reason != "lock_live" }).enumerated() {
				result.append(MenuBarNotice(id: "health.recovery.\(index)", text: healthNoticeCopy(check),
					severity: healthSeverity(check) ?? .warning, opensHealthDetail: true))
			}
			if hasSchemaSignal {
				if failing.count > 1 {
					// The number of rows Health shows as not passed, so the two agree.
					result.append(MenuBarNotice(id: "health", text: t(DesktopCopy.healthNotice, Int64(failing.count)),
						severity: .error, opensHealthDetail: true))
				}
			} else {
				let failed = failing.filter { healthSeverity($0) == .error && healthReasonCopy($0.reason) == nil }
				if let first = failed.first {
					let name = healthName(first)
					let text = failed.count == 1 ? t(DesktopCopy.healthFailedOne, name)
						: t(DesktopCopy.healthFailedMany, name, Int64(failed.count), Int64(failed.count - 1))
					result.append(MenuBarNotice(id: "health", text: text, severity: .error, opensHealthDetail: true))
				}
			}
		}
		for code in envelope.warnings where Self.readFailures.contains(code) {
			if hasSchemaSignal, ["provider_unavailable", "usage_unavailable"].contains(code) { continue }
			if usageUnreadable, code == "usage_unavailable" { continue }
			result.append(MenuBarNotice(id: "warning.\(code)", text: warningCopy(code), severity: .warning, opensHealthDetail: false))
		}
		return result
	}

	private static let readFailures: Set = [
		"provider_unavailable", "provider_candidates_unavailable", "usage_unavailable", "sessions_unavailable", "health_unavailable",
	]

	private var healthNotes: [String] {
		var seen = Set<String>()
		return (presentation.snapshot?.warnings ?? [])
			.filter { !Self.readFailures.contains($0) }
			.map(warningCopy)
			.filter { seen.insert($0).inserted }
	}

	/// The dot on the health button.
	var healthAttention: NoticeSeverity? {
		let severities = (snapshot?.health.checks ?? []).compactMap(healthSeverity)
		if severities.contains(.error) { return .error }
		return severities.isEmpty && healthNotes.isEmpty ? nil : .warning
	}

	func warningCopy(_ code: String) -> String {
		switch code {
		case "source_coverage_partial": t(DesktopCopy.sourceCoveragePartial)
		case "source_coverage_unknown": t(DesktopCopy.sourceCoverageUnknown)
		case "source_update_pending": t(DesktopCopy.sourceUpdatePending)
		case "provider_unavailable": t(DesktopCopy.warningProviderUnavailable)
		case "provider_candidates_unavailable": t(DesktopCopy.warningProviderCandidatesUnavailable)
		case "usage_unavailable": t(DesktopCopy.warningUsageUnavailable)
		case "sessions_unavailable": t(DesktopCopy.warningSessionsUnavailable)
		case "health_unavailable": t(DesktopCopy.warningHealthUnavailable)
		case "state_close_failed": t(DesktopCopy.warningStateCloseFailed)
		case "sessions_close_failed": t(DesktopCopy.warningSessionsCloseFailed)
		case "work_signals_unavailable": t(DesktopCopy.warningWorkSignalsUnavailable)
		case "subscription_unavailable": t(DesktopCopy.warningSubscriptionUnavailable)
		default: t(DesktopCopy.warningUnknown)
		}
	}

	// MARK: Filters

	var clientTabs: [FilterOption] {
		DesktopSessionScopeSelectionV1.clients.map { client in
			FilterOption(id: client, label: clientLabel(client), value: money(client: client, period: selectedPeriod).text(compact: true))
		}
	}

	var periodOptions: [FilterOption] {
		let periods = activeScope?.periods.items.map(\.period) ?? []
		return (coordinator.servingHeader != nil || periods.isEmpty ? ["today", "7d", "30d"] : periods)
			.map { FilterOption(id: $0, label: periodLabel($0), value: nil) }
	}

	var panelTabs: [PanelTab] {
		MenuBarPanel.allCases.filter { panel in
			panel != .quota || snapshot?.subscription.reading == true
		}.map { panel in
			let marked = panelHasUnavailableData(panel)
			return PanelTab(
				id: panel,
				title: panel.title,
				symbol: panel.symbol,
				selectedSymbol: panel.selectedSymbol,
				marked: marked,
				accessibilityLabel: marked ? t(DesktopCopy.panelUnavailableMark, panel.title) : panel.title
			)
		}
	}

	var presentedPanel: MenuBarPanel {
		panelTabs.contains { $0.id == selectedPanel } ? selectedPanel : .usage
	}

	private func panelHasUnavailableData(_ panel: MenuBarPanel) -> Bool {
		guard let snapshot else { return false }
		if hasSchemaSignal { return true }
		if panel == .quota { return !snapshot.subscription.available }
		if panelIsPreparingHistory(panel) { return false }
		if panel == .sessions { return !sessionScopePanelIsReady }
		if usageUnreadable { return false }
		guard let (scope, _) = selectedUsage else { return true }
		switch panel {
		case .quota: return !snapshot.subscription.available
		case .usage:
			return !scope.periods.available || !scope.daily.available
		case .breakdown:
			return !scope.periods.available || !snapshot.usage.presentation.clientSubtotals.available
		case .attribution:
			return !scope.quality.available
		case .sessions:
			return !sessionScopePanelIsReady
		}
	}

	var quotaClients: [DesktopSubscriptionClientV1] {
		guard let subscription = snapshot?.subscription else { return [] }
		return DesktopSubscriptionClientV1.supportedClients.compactMap { client in
			guard subscription.selectedClients?.contains(client) != false else { return nil }
			return subscription.clients.first { $0.client == client }
		}
	}

	var activeScope: DesktopUsageScopeV1? {
		guard let snapshot else { return nil }
		return snapshot.usage.presentation.scopes.first { $0.client == selectedClient }
	}

	func isPeriodAvailable(_ period: String) -> Bool {
		_ = dateRevision
		// Historical periods keep their recorded window; today must still name
		// the installed publication's actual calendar day on every surface.
		guard period == "today", let header = coordinator.servingHeader else { return true }
		return header.matchesCurrentDay(now: now())
	}

	private func usage(client: String, period: String) -> (DesktopUsageScopeV1, DesktopUsagePeriodV1)? {
		guard isPeriodAvailable(period), let presentation = snapshot?.usage.presentation, presentation.available,
			let scope = presentation.scopes.first(where: { $0.client == client }), scope.periods.available,
			let selected = scope.periods.items.first(where: { $0.period == period })
		else { return nil }
		return (scope, selected)
	}

	private var selectedUsage: (DesktopUsageScopeV1, DesktopUsagePeriodV1)? {
		usage(client: selectedClient, period: selectedPeriod)
	}

	var activePeriod: DesktopUsagePeriodV1? { selectedUsage?.1 }

	private var scanIsInProgress: Bool {
		guard showsScanProgressStatus,
			let progress = coordinator.scanProgress, progress.stage != .completed,
			progress.usage.state != "failed", progress.session.state != "failed" else { return false }
		return true
	}

	private var isPreparingUsage: Bool {
		guard scanIsInProgress, !hasSchemaSignal, let publication = presentation.snapshot,
			!publication.data.usage.presentation.available,
			let coverage = coordinator.servingHeader?.usageCoverage, coverage.state != "complete"
		else { return false }
		// Build may leave usage unavailable after a Core open failure. That
		// failure is explicit even if the subsequent coverage read succeeds.
		return !publication.warnings.contains("usage_unavailable")
	}

	private var preparingHistoryPeriods: [String] {
		guard surface == .dataSurface, !hasSchemaSignal, scanIsInProgress,
			snapshot?.usage.presentation.available == true || isPreparingUsage else { return [] }
		// The publication supplies All windows even when the inventory is
		// empty. Individual clients may remain unavailable after publication.
		return ["7d", "30d"].filter { usage(client: "all", period: $0) == nil }
	}

	private var isPreparingSelectedHistoryPeriod: Bool {
		selectedPeriod != "today" && preparingHistoryPeriods.contains(selectedPeriod)
	}

	func panelIsPreparingHistory(_ panel: MenuBarPanel) -> Bool {
		guard panel != .quota, selectedUsage == nil else { return false }
		if isPreparingUsage { return panel != .sessions || sessionsArePreparingHistory }
		guard isPreparingSelectedHistoryPeriod,
			let presentation = snapshot?.usage.presentation, presentation.available,
			let allScope = presentation.scopes.first(where: { $0.client == "all" }), allScope.periods.available,
			let scope = activeScope else { return false }
		// An empty client in a today-only publication has no current-day
		// events. The shared projection can still be preparing its history.
		guard scope.periods.available || (scope.periods.items.isEmpty && allScope.periods.items.map(\.period) == ["today"])
		else { return false }
		let availabilityScope = scope.periods.available ? scope : allScope
		switch panel {
		case .usage: return allScope.daily.available && availabilityScope.daily.available
		case .breakdown: return presentation.clientSubtotals.available
		case .attribution: return allScope.quality.available && availabilityScope.quality.available
		case .sessions: return sessionsArePreparingHistory
		case .quota: return false
		}
	}

	private var sessionsArePreparingHistory: Bool {
		// Only the narrow publication's expected session gap is provisional.
		// Keep already readable views and independent selection failures.
		let unavailable = DesktopSessionScopeSummaryReasonV1.sessionsUnavailable.rawValue
		guard coordinator.servingHeader?.sessionPrepared == false, sessionScopeField.view?.reason == unavailable,
			!sessionScopePanelIsReady else { return false }
		if case let .failed(selection) = sessionScope.request,
			selection.client == selectedClient, selection.period == selectedPeriod {
			return sessionScope.failureReason == unavailable
		}
		return true
	}

	var historyPreparationText: String? {
		guard !preparingHistoryPeriods.isEmpty else { return nil }
		if let count = scanImportProgress {
			return t(DesktopCopy.historyPreparingCount, count.text.replacingOccurrences(of: " ", with: "\u{00A0}"))
		}
		return t(DesktopCopy.historyPreparing)
	}

	private var requestPricingScope: DesktopPricingScopeV1? {
		guard selectedUsage != nil, let projection = snapshot?.pricing, projection.version == 1 else { return nil }
		return projection.scope(selectedClient)
	}

	private var requestPricingPeriod: DesktopPricingPeriodV1? { requestPricingScope?.period(selectedPeriod) }

	// MARK: Hero

	/// The one amount of a client and period everywhere in the panel.
	private func money(client: String, period: String) -> PanelMoney {
		guard let snapshot, !hasSchemaSignal, let (_, window) = usage(client: client, period: period) else { return .none }
		let totals = window.totals
		if let projection = snapshot.pricing, projection.version == 1 {
			return PanelMoney(projection.scope(client)?.period(period)?.pricing.apiEquivalent)
		}
		if !totals.pricingComplete { return PanelMoney(totals) }
		if totals.tokens == 0, totals.events == 0 { return .zero }
		let subtotals = snapshot.usage.presentation.clientSubtotals
		if subtotals.available, let value = subtotals.items.first(where: { $0.period == period && $0.client == client })?.value {
			return PanelMoney(value)
		}
		return PanelMoney(totals)
	}

	private var periodMoney: PanelMoney { money(client: selectedClient, period: selectedPeriod) }

	private func reasonCopies(
		_ reasons: [String], unresolved: String,
		unconfirmed: String = DesktopCopy.moneyModelNotConfirmed, experimental: String = DesktopCopy.moneyExperimentalModel
	) -> [String] {
		DesktopPricingReason.ordered(reasons).map { reason in
			switch reason {
			case .experimental: t(experimental)
			case .unconfirmed: t(unconfirmed)
			case .unresolved: t(unresolved)
			case .component: t(DesktopCopy.moneyPartlyUnpriced)
			}
		}
	}

	var hero: MenuBarHero {
		guard !hasSchemaSignal, let (scope, period) = selectedUsage else {
			let reason = hasSchemaSignal ? t(DesktopCopy.schemaSignalSectionUnavailable)
				: !isPeriodAvailable(selectedPeriod) || isPreparingSelectedHistoryPeriod || isPreparingUsage
					? t(DesktopCopy.heroPreparing) : t(DesktopCopy.heroUnavailable)
			return MenuBarHero(scopeLine: heroScopeLine, amount: .none, hint: [], tokens: "—", counts: [reason])
		}
		let amount = periodMoney
		var hint = [String]()
		if amount.status != .exact {
			let unpriced = scope.pricing.available ? scope.pricing.items.first { $0.period == selectedPeriod }?.unpricedEvents ?? 0 : 0
			let reasons = reasonCopies(requestPricingPeriod?.pricing.reasons ?? [], unresolved: DesktopCopy.moneyModelWithoutPrice)
			if amount.status == .none {
				hint = [t(DesktopCopy.moneyNone)] + reasons
			} else {
				hint = (unpriced > 0 ? [t(unpriced == 1 ? DesktopCopy.moneyPartialOne : DesktopCopy.moneyPartial, unpriced)] : []) + reasons
				if hint.isEmpty { hint = [t(DesktopCopy.moneyPartlyUnpriced)] }
			}
		}
		return MenuBarHero(
			scopeLine: heroScopeLine,
			amount: amount,
			hint: hint,
			tokens: DesktopFormat.tokens(period.totals.tokens),
			counts: [
				(DesktopCopy.heroCallOne, DesktopCopy.heroCalls, period.totals.events as Int64?),
				(DesktopCopy.heroSessionOne, DesktopCopy.heroSessions, period.totals.sessions),
				(DesktopCopy.heroProjectOne, DesktopCopy.heroProjects, sessionStatistics.map { Int64($0.distinctProjects) }),
			].map { one, other, count in "\(count.map(DesktopFormat.count) ?? "—") \(t(count == 1 ? one : other))" }
		)
	}

	private var heroScopeLine: String {
		let label = switch selectedPeriod {
		case "7d": t(DesktopCopy.heroPeriod7d)
		case "30d": t(DesktopCopy.heroPeriod30d)
		default: periodLabel(selectedPeriod)
		}
		guard !isPreparingSelectedHistoryPeriod, let generatedAt = snapshot?.generatedAt else { return label }
		guard selectedPeriod != "today", let scope = activeScope, let first = periodWindow(scope: scope).min() else {
			return "\(label) · \(DesktopFormat.day(generatedAt))"
		}
		return "\(label) · \(DesktopFormat.compactDay(first)) – \(DesktopFormat.compactDay(generatedAt))"
	}

	// MARK: Usage panel

	var usagePanel: UsagePanelModel {
		guard let (scope, period) = selectedUsage else {
			return UsagePanelModel(available: false, buckets: [], chips: [], emptyCopy: nil)
		}
		let money = periodMoney
		let window = periodWindow(scope: scope)
		let hourly = selectedPeriod == "today" && scope.hourly?.available == true ? scope.hourly?.items : nil
		let projected = requestPricingPeriod != nil
		let priced = Dictionary((hourly != nil ? requestPricingScope?.hourly : requestPricingScope?.daily)?.map { ($0.key, PanelMoney($0.pricing.apiEquivalent)) } ?? [],
			uniquingKeysWith: { first, _ in first })
		func cost(_ key: String, _ value: DesktopPresentationValueV1?) -> PanelMoney {
			if money.status == .none { return .none }
			guard let value, value.events > 0 || value.tokens > 0 else { return .zero }
			return projected ? priced[key] ?? .none : PanelMoney(value)
		}
		// Without any amount the bars show tokens instead of a row of zeros.
		let byTokens = money.status == .none
		let buckets: [TrendBucket]
		if let hourly {
			let byHour = Dictionary(hourly.map { ($0.hour, $0.value) }, uniquingKeysWith: { first, _ in first })
			buckets = (0 ..< 24).map { hour in
				trendBucket(id: "hour.\(hour)", label: DesktopFormat.hourRange(hour), value: byHour[hour],
					cost: cost(String(hour), byHour[hour]), byTokens: byTokens)
			}
		} else {
			buckets = scope.daily.items.suffix(90).filter { window.contains($0.date) }.map { item in
				trendBucket(id: item.date, label: DesktopFormat.compactDay(item.date), value: item.value,
					cost: cost(item.date, item.value), byTokens: byTokens)
			}
		}
		let isEmpty = period.totals.tokens == 0 && period.totals.events == 0
		let peak = buckets.filter { $0.magnitude > 0 && $0.events > 0 }.reduce(nil as TrendBucket?) { best, next in
			best.map { $0.magnitude >= next.magnitude } == true ? best : next
		}
		return UsagePanelModel(
			available: scope.daily.available,
			buckets: buckets,
			chips: usageChips(period, peak: isEmpty ? nil : peak, money: money, hourly: hourly != nil, isEmpty: isEmpty),
			emptyCopy: isEmpty ? emptyCopy : nil,
			peakID: isEmpty ? nil : peak?.id
		)
	}

	/// A single day has no average and no peak day, so `today` names its most
	/// expensive hour and its calls instead.
	private func usageChips(_ period: DesktopUsagePeriodV1, peak: TrendBucket?, money: PanelMoney, hourly: Bool, isEmpty: Bool) -> [StatChip] {
		let hit = StatChip(id: "cache-hit", label: t(DesktopCopy.chipCacheHit), value: isEmpty ? "—" : DesktopFormat.percent(period.cacheHitShare))
		var peakLabel = t(DesktopCopy.chipPeak)
		if let peak {
			let when = hourly ? Int(peak.id.dropFirst("hour.".count)).map(DesktopFormat.shortHourWindow) ?? peak.label : peak.label
			peakLabel += " \(when)"
		}
		let peakChip = StatChip(id: "peak", label: peakLabel, value: peak?.cost ?? "—")
		if period.period == "today" {
			let calls = StatChip(id: "events", label: t(DesktopCopy.heroCalls), value: DesktopFormat.count(period.totals.events))
			return isEmpty || hourly ? [peakChip, calls, hit] : [StatChip(id: "peak", label: t(DesktopCopy.chipPeak), value: "—"), calls, hit]
		}
		let days = period.period == "7d" ? 7 : 30
		return [StatChip(id: "average", label: t(DesktopCopy.chipAveragePerDay), value: isEmpty ? "—" : money.divided(by: days).text), peakChip, hit]
	}

	// MARK: Breakdown panel

	private struct ModelUsage {
		let id: String
		let model: String
		let client: String?
		let tokens: Int64
		let calls: Int64?
		let money: PanelMoney
		let reasons: [String]
		let mappings: [DesktopPricingMappingV1]
		let unmappedReasons: [String]
	}

	private func modelPricingHints(_ item: ModelUsage) -> [String] {
		guard !item.mappings.isEmpty else {
			return item.money.status == .exact ? [] : reasonCopies(item.reasons, unresolved: DesktopCopy.moneyModelNoPrice,
				unconfirmed: PricingMappingHoverCopy.unconfirmed, experimental: PricingMappingHoverCopy.experimental)
		}
		return PricingMappingHoverCopy.lines(item.mappings, now: now()) + reasonCopies(item.unmappedReasons,
			unresolved: DesktopCopy.moneyModelNoPrice, unconfirmed: PricingMappingHoverCopy.unconfirmedRemainder,
			experimental: PricingMappingHoverCopy.experimental)
	}

	private func modelUsage(scope: DesktopUsageScopeV1, period: DesktopUsagePeriodV1) -> [ModelUsage] {
		if let pricing = requestPricingPeriod {
			return pricing.models.map { row in
				ModelUsage(id: "\(row.client ?? "")/\(row.key)", model: row.key, client: row.client ?? scope.client, tokens: row.tokens,
					calls: row.calls, money: PanelMoney(row.pricing.apiEquivalent), reasons: row.unpricedReasons ?? row.pricing.reasons,
					mappings: row.mappings ?? [], unmappedReasons: row.unmappedReasons ?? [])
			}
		}
		var seen = [String: Int]()
		return period.models.map { model in
			let display = model.display(inScope: scope.client)
			let occurrence = seen[model.id, default: 0]
			seen[model.id] = occurrence + 1
			return ModelUsage(id: occurrence == 0 ? model.id : "\(model.id)#\(occurrence)", model: display.model, client: model.client ?? scope.client,
				tokens: model.value.tokens, calls: model.value.events, money: PanelMoney(model.value), reasons: [],
				mappings: [], unmappedReasons: [])
		}
	}

	private func modelRow(_ item: ModelUsage, index: Int, scope: String, value: String, share: Double?, hint: [String]) -> PanelRowModel {
		let name = item.model.isEmpty || item.model == "unknown" ? t(DesktopCopy.modelUnknown) : item.model
		let client = item.client.flatMap { $0 == "all" ? nil : clientLabel($0) }
		return PanelRowModel(id: item.id, name: name, client: scope == "all" ? client : nil, tone: .series(index), value: value, share: share,
			hint: [[name, client].compactMap { $0 }.joined(separator: " · ")] + hint)
	}

	private func tokenHint(_ tokens: Int64, share: Double?) -> String {
		t(DesktopCopy.listHintTokens, DesktopFormat.tokens(tokens), DesktopFormat.share(share))
	}

	private static func fraction(_ part: Int64, of whole: Int64) -> Double? {
		whole > 0 ? min(1, Double(part) / Double(whole)) : nil
	}

	/// Where the tokens went. Amounts belong to the attribution panel.
	var breakdownPanel: BreakdownPanelModel {
		guard let snapshot, let (scope, period) = selectedUsage else {
			return BreakdownPanelModel(state: .unavailable)
		}
		let usage = modelUsage(scope: scope, period: period).sorted { $0.tokens == $1.tokens ? $0.id < $1.id : $0.tokens > $1.tokens }
		guard !usage.isEmpty else { return BreakdownPanelModel(state: .empty) }
		let total = period.totals.tokens
		// Shared projection keeps the four slices exclusive (see DesktopTokenMix).
		let mix = DesktopTokenMix(scope: scope, period: period)
		let parts: [(String, String, Int64, PanelTone)] = [
			("input", DesktopCopy.tokenInput, mix.input, .series(0)),
			("output", DesktopCopy.tokenOutput, mix.output, .series(1)),
			("cache-read", DesktopCopy.tokenCacheRead, mix.cacheRead, .series(2)),
			("cache-write", DesktopCopy.tokenCacheWrite, mix.cacheWrite, .warning),
		]
		let long = period.totals.cacheWrite1hTokens ?? 0
		let subtotals = snapshot.usage.presentation.clientSubtotals
		return BreakdownPanelModel(
			state: .ready,
			models: usage.enumerated().map { index, item in
				let share = Self.fraction(item.tokens, of: total)
				return modelRow(item, index: index, scope: scope.client, value: DesktopFormat.tokens(item.tokens), share: share ?? 0,
					hint: [tokenHint(item.tokens, share: share ?? 0)] + (item.calls.map { [t($0 == 1 ? DesktopCopy.listHintCallOne : DesktopCopy.listHintCalls, DesktopFormat.count($0))] } ?? []))
			},
			tokenMix: parts.map { id, label, tokens, tone in
				PanelRowModel(id: id, name: t(label), tone: tone, value: DesktopFormat.tokens(tokens), share: Self.fraction(tokens, of: mix.total) ?? 0,
					hint: id == "cache-write" && long > 0
						? [t(DesktopCopy.listHintCacheWrite, DesktopFormat.tokens(long))] : [])
			},
			clientRows: scope.client == "all" && subtotals.available
				? subtotals.items.filter { $0.period == selectedPeriod && $0.client != "all" }.map { item in
					let share = Self.fraction(item.value.tokens, of: total) ?? 0
					let label = clientLabel(item.client)
					return PanelRowModel(id: "client.\(item.client)", name: label, tone: item.client == "claude" ? .series(3) : .series(0),
						value: DesktopFormat.tokens(item.value.tokens), share: share, hint: [label, tokenHint(item.value.tokens, share: share)])
				}
				: []
		)
	}

	// MARK: Attribution panel

	private struct QualityAmount {
		let provider: String?
		let key: String
		let money: PanelMoney
	}

	private static let qualities: [(key: String, tone: PanelTone)] = [("determinable", .good), ("inferred", .series(1)), ("unattributed", .warning)]

	/// Where the money went, and how much of it can be told.
	var attributionPanel: AttributionPanelModel {
		guard let (scope, period) = selectedUsage, scope.quality.available else {
			return AttributionPanelModel(state: .unavailable)
		}
		let usage = modelUsage(scope: scope, period: period)
		guard !usage.isEmpty else { return AttributionPanelModel(state: .empty) }
		let whole = periodMoney
		let pricing = requestPricingPeriod
		// A part nothing fell into is a known zero, unless nothing is known.
		func part(_ money: PanelMoney, isEmpty: Bool) -> PanelMoney {
			whole.status == .none ? .none : isEmpty ? .zero : money
		}
		func share(_ money: PanelMoney) -> Double? { PanelMoney.share(money, of: whole) }
		let amounts: [QualityAmount] = pricing?.quality.map { row in
			QualityAmount(provider: row.provider.flatMap { $0.isEmpty ? nil : $0 }, key: row.key,
				money: part(PanelMoney(row.pricing.apiEquivalent), isEmpty: row.tokens == 0 && (row.calls ?? 0) == 0))
		} ?? scope.quality.items.filter { $0.period == selectedPeriod }.flatMap { item in
			item.tiers.map { QualityAmount(provider: item.provider, key: $0.quality,
				money: part(PanelMoney($0.value), isEmpty: $0.value.tokens == 0 && $0.value.events == 0)) }
		}
		func tier(_ key: String, provider: String?) -> PanelMoney {
			amounts.first { $0.key == key && $0.provider == provider }?.money ?? part(.zero, isEmpty: true)
		}
		let tiers = Self.qualities.map { quality in
			let money = tier(quality.key, provider: nil)
			return PanelRowModel(id: "tier.\(quality.key)", name: qualityLabel(quality.key), tone: quality.tone, value: money.text, share: share(money))
		}
		// Older helpers have no provider rows; their quality rows add up to them.
		let providers: [(key: String, money: PanelMoney)] = pricing?.providers?.map { ($0.key, PanelMoney($0.pricing.apiEquivalent)) }
			?? Dictionary(grouping: amounts.filter { $0.provider != nil }, by: { $0.provider! }).map { key, rows in
				(key, PanelMoney.sum(rows.map(\.money)))
			}
		let providerRows = providers.sorted { lhs, rhs in
			if (lhs.key == "unknown") != (rhs.key == "unknown") { return rhs.key == "unknown" }
			let (left, right) = (lhs.money.number ?? -1, rhs.money.number ?? -1)
			return left == right ? lhs.key < rhs.key : left > right
		}.map { provider in
			let name = provider.key == "unknown" ? t(DesktopCopy.providerUnknown) : provider.key
			let split = Self.qualities.map { ($0, tier($0.key, provider: provider.key)) }.filter { ($0.1.number ?? 0) > 0 }
			return PanelRowModel(id: "provider.\(provider.key)", name: name, tone: .good, value: provider.money.text, share: share(provider.money),
				segments: split.map { .init(tone: $0.0.tone, share: PanelMoney.share($0.1, of: provider.money) ?? 0) },
				hint: split.isEmpty ? [] : [name] + split.map { quality, money in
					"\(qualityLabel(quality.key)) \(money.text) · \(DesktopFormat.share(PanelMoney.share(money, of: provider.money)))"
				})
		}
		let models = usage.sorted { lhs, rhs in
			let (left, right) = (lhs.money.number ?? -1, rhs.money.number ?? -1)
			return left != right ? left > right : lhs.tokens != rhs.tokens ? lhs.tokens > rhs.tokens : lhs.id < rhs.id
		}.enumerated().map { index, item in
			let amount = item.money
			let fraction = share(amount)
			return modelRow(item, index: index, scope: scope.client, value: amount.text, share: fraction, hint: [
				fraction.map { t(DesktopCopy.listHintAmountShare, amount.text, DesktopFormat.share($0)) } ?? t(DesktopCopy.listHintAmount, amount.text),
			] + modelPricingHints(item))
		}
		let executed = pricing?.tiers ?? []
		let coverage = scope.pricing.available ? scope.pricing.items.first { $0.period == selectedPeriod } : nil
		return AttributionPanelModel(
			state: .ready,
			tiers: tiers,
			providers: providerRows,
			models: models,
			executionTiers: Set(executed.map(\.key)).count < 2 ? [] : executed.enumerated().map { index, row in
				let money = PanelMoney(row.pricing.apiEquivalent)
				return PanelRowModel(id: "tier.\(row.key)", name: executionTierLabel(row.key),
					tone: ["", "unknown"].contains(row.key) ? .warning : .series(index), value: money.text, share: share(money))
			},
			coverage: coverage.map { min($0.unpricedEvents > 0 ? 99.9 : 100, max(0, Double($0.coverage) ?? 0)) },
			unpricedModels: pricing?.pricing.unpricedModels ?? coverage?.unpricedIdentifiers ?? []
		)
	}

	// MARK: Sessions panel

	var sessionStatistics: DesktopSessionsPeriodItemV1? {
		guard isPeriodAvailable(selectedPeriod), let snapshot, snapshot.sessions.periods.available else { return nil }
		return snapshot.sessions.periods.items.first(where: { $0.period == selectedPeriod && $0.client == selectedClient })
	}

	/// The Sessions tab reads only the session-scope view.
	var sessionsPanel: SessionsPanelModel {
		SessionsPanelModel(scope: sessionScopePanel)
	}

	/// Work signals of one selection. `period` and `client` name the selection
	/// the signals answer, which is the shown view's own selection; nil signals
	/// mean no view at all.
	///
	/// Each family speaks for itself through its own availability and item.
	/// The selection's session count never decides it: the session list comes
	/// from the text index, the signals from usage, and usage with no indexed
	/// session still belongs to Work. A selection with no listed session can
	/// therefore still carry real signals.
	func workSignalPanel(
		_ signals: DesktopWorkSignalsV1?,
		period selectedPeriod: String,
		client selectedClient: String
	) -> WorkSignalPanelModel {
		let unavailableSummaries = WorkSignalSection.allCases.map {
			WorkSignalSummary(id: $0, title: workSignalTitle($0), value: nil)
		}
		guard let signals else {
			return WorkSignalPanelModel(
				state: .uncaptured,
				uncapturedSections: Set(WorkSignalSection.allCases),
				summaries: unavailableSummaries,
				activityRows: [],
				workflowMetrics: [],
				topFileText: "—",
				toolingRows: [],
				topMCPText: "—"
			)
		}

		var uncapturedSections = Set<WorkSignalSection>()
		if !signals.activity.available { uncapturedSections.insert(.activity) }
		if !signals.workflow.available { uncapturedSections.insert(.workflow) }
		if !signals.tooling.available { uncapturedSections.insert(.tooling) }
		let activity = signals.activity.available
			? signals.activity.items.first { $0.period == selectedPeriod && $0.client == selectedClient }
			: nil
		let workflow = signals.workflow.available
			? signals.workflow.items.first { $0.period == selectedPeriod && $0.client == selectedClient }
			: nil
		let tooling = signals.tooling.available
			? signals.tooling.items.first { $0.period == selectedPeriod && $0.client == selectedClient }
			: nil

		let categoryOrder = ["coding", "debugging", "conversation", "delegation"]
		let activityRows: [WorkSignalActivityRow]
		let activitySummary: String
		if let activity {
			let costAvailable = activity.costBasis != "none"
			activityRows = categoryOrder.enumerated().compactMap { index, kind -> WorkSignalActivityRow? in
				guard let row = activity.kinds.first(where: { $0.kind == kind }) else { return nil }
				let subrows = row.sub.compactMap { child -> WorkSignalActivitySubrow? in
					guard child.share != 0 || child.cost != 0 || child.events != 0 else { return nil }
					return WorkSignalActivitySubrow(
						id: child.kind,
						label: workSignalSubcategoryLabel(child.kind),
						shareText: DesktopFormat.workSignalPercent(costAvailable ? child.share : nil),
						costText: DesktopFormat.workSignalCost(costAvailable ? child.cost : nil)
					)
				}
				return WorkSignalActivityRow(
					id: row.kind,
					label: workSignalActivityLabel(row.kind),
					share: costAvailable ? min(1, max(0, row.share / 100)) : nil,
					shareText: DesktopFormat.workSignalPercent(costAvailable ? row.share : nil),
					costText: DesktopFormat.workSignalCost(costAvailable ? row.cost : nil),
					eventsText: DesktopFormat.count(row.events),
					seriesIndex: index,
					subrows: subrows
				)
			}
			let leading = activityRows.max { ($0.share ?? -1) < ($1.share ?? -1) }
			activitySummary = costAvailable
				? [leading?.label, leading?.shareText].compactMap(\.self).joined(separator: " ")
				: "—"
		} else {
			activityRows = categoryOrder.enumerated().map { index, kind in
				WorkSignalActivityRow(
					id: kind,
					label: workSignalActivityLabel(kind),
					share: nil,
					shareText: "—",
					costText: "—",
					eventsText: "—",
					seriesIndex: index,
					subrows: []
				)
			}
			activitySummary = "—"
		}

		let workflowMetrics = [
			WorkSignalMetric(
				id: "first-edit",
				label: t(DesktopCopy.sessionsFirstEdit),
				value: DesktopFormat.workSignalDuration(workflow?.firstEditSeconds),
				note: t(DesktopCopy.sessionsMetricMedian)
			),
			WorkSignalMetric(
				id: "files-touched",
				label: t(DesktopCopy.sessionsFilesTouched),
				value: DesktopFormat.workSignalCount(workflow?.filesTouched),
				note: nil
			),
			WorkSignalMetric(
				id: "retries",
				label: t(DesktopCopy.sessionsRetries),
				value: DesktopFormat.workSignalCount(workflow?.retries),
				note: t(DesktopCopy.sessionsRetriesNote)
			),
			WorkSignalMetric(
				id: "edits-per-session",
				label: t(DesktopCopy.sessionsEditsPerSession),
				value: DesktopFormat.workSignalDecimal(workflow?.editsPerSession),
				note: nil
			),
		]
		let topFileText: String
		if let workflow, let topFile = workflow.topFile, let topFileEdits = workflow.topFileEdits {
			topFileText = "\(topFile) ×\(DesktopFormat.count(Int64(topFileEdits)))"
		} else {
			topFileText = "—"
		}

		let toolingRows = (tooling?.rows ?? []).sorted { lhs, rhs in
			if lhs.kind == "other" { return false }
			if rhs.kind == "other" { return true }
			if lhs.calls != rhs.calls { return lhs.calls > rhs.calls }
			return lhs.kind < rhs.kind
		}.map { row in
			WorkSignalToolRow(
				id: row.kind,
				label: workSignalToolLabel(row.kind),
				callsText: "\(DesktopFormat.count(row.calls)) \(t(row.calls == 1 ? DesktopCopy.sessionsToolCall : DesktopCopy.sessionsToolCalls))",
				shareText: DesktopFormat.workSignalPercent(row.share)
			)
		}
		let topMCPText: String
		if let tooling, let server = tooling.topMCPServer, let calls = tooling.topMCPCalls {
			topMCPText = "\(server) · \(DesktopFormat.count(calls))"
		} else {
			topMCPText = "—"
		}

		return WorkSignalPanelModel(
			state: uncapturedSections.count == WorkSignalSection.allCases.count ? .uncaptured : .captured,
			uncapturedSections: uncapturedSections,
			summaries: [
				WorkSignalSummary(
					id: .activity,
					title: workSignalTitle(.activity),
					value: uncapturedSections.contains(.activity) ? nil : activitySummary
				),
				WorkSignalSummary(
					id: .workflow,
					title: workSignalTitle(.workflow),
					value: uncapturedSections.contains(.workflow)
						? nil
						: workflow.map {
							"\(t(DesktopCopy.sessionsFirstEdit)) \(DesktopFormat.workSignalDuration($0.firstEditSeconds))"
						} ?? "—"
				),
				WorkSignalSummary(
					id: .tooling,
					title: workSignalTitle(.tooling),
					value: uncapturedSections.contains(.tooling)
						? nil
						: tooling.map { "\(DesktopFormat.count($0.calls)) \(t($0.calls == 1 ? DesktopCopy.sessionsToolCall : DesktopCopy.sessionsToolCalls))" } ?? "—"
				),
			],
			activityRows: activityRows,
			workflowMetrics: workflowMetrics,
			topFileText: topFileText,
			toolingRows: toolingRows,
			topMCPText: topMCPText
		)
	}

	private func workSignalTitle(_ section: WorkSignalSection) -> String {
		switch section {
		case .activity: t(DesktopCopy.sessionsActivity)
		case .workflow: t(DesktopCopy.sessionsWorkflow)
		case .tooling: t(DesktopCopy.sessionsTooling)
		}
	}

	private func workSignalActivityLabel(_ kind: String) -> String {
		switch kind {
		case "coding": t(DesktopCopy.sessionsActivityCoding)
		case "debugging": t(DesktopCopy.sessionsActivityDebugging)
		case "conversation": t(DesktopCopy.sessionsActivityConversation)
		case "delegation": t(DesktopCopy.sessionsActivityDelegation)
		default: kind
		}
	}

	private func workSignalSubcategoryLabel(_ kind: String) -> String {
		switch kind {
		case "feature": t(DesktopCopy.sessionsSubFeature)
		case "refactoring": t(DesktopCopy.sessionsSubRefactoring)
		case "testing": t(DesktopCopy.sessionsSubTesting)
		case "maintenance": t(DesktopCopy.sessionsSubMaintenance)
		case "investigation": t(DesktopCopy.sessionsSubInvestigation)
		case "repair": t(DesktopCopy.sessionsSubRepair)
		case "exploration": t(DesktopCopy.sessionsSubExploration)
		case "brainstorming": t(DesktopCopy.sessionsSubBrainstorming)
		case "planning": t(DesktopCopy.sessionsSubPlanning)
		case "subagent": t(DesktopCopy.sessionsSubagent)
		case "workflow": t(DesktopCopy.sessionsSubWorkflow)
		default: kind
		}
	}

	private func workSignalToolLabel(_ kind: String) -> String {
		switch kind {
		case "bash": t(DesktopCopy.sessionsToolBash)
		case "read": t(DesktopCopy.sessionsToolRead)
		case "edit": t(DesktopCopy.sessionsToolEdit)
		case "mcp": t(DesktopCopy.sessionsToolMCP)
		case "other": t(DesktopCopy.sessionsToolOther)
		default: kind
		}
	}

	private func periodWindow(scope: DesktopUsageScopeV1) -> Set<String> {
		let dates = scope.daily.items.map(\.date).sorted()
		let count: Int
		switch selectedPeriod {
		case "today": count = 1
		case "7d": count = 7
		default: count = 30
		}
		return Set(dates.suffix(count))
	}

	// MARK: Rhythm block

	/// Neither filter reaches this block, so it always reads the all-client
	/// scope and says so in its own heading.
	/// The rhythm block depends only on the publication and the language, not
	/// on the selection; every switch re-evaluates the surface, so it is built
	/// once per publication and language and then reused.
	@ObservationIgnored private var rhythmCache: (key: String, value: RhythmBlockModel)?

	var rhythmBlock: RhythmBlockModel {
		let key = [coordinator.servingHeader?.publicationID ?? "", snapshot?.generatedAt ?? "",
			DesktopLocale.current.identifier].joined(separator: "\u{0}")
		if let rhythmCache, rhythmCache.key == key { return rhythmCache.value }
		let value = buildRhythmBlock()
		rhythmCache = (key, value)
		return value
	}

	private func buildRhythmBlock() -> RhythmBlockModel {
		guard let snapshot, let scope = snapshot.usage.presentation.scopes.first(where: { $0.client == "all" }), scope.rhythm.available else {
			return RhythmBlockModel(available: false)
		}
		let pricing = snapshot.pricing?.scope("all")
		func bucket(_ rows: [DesktopPricingBucketV1]?) -> [String: PanelMoney] {
			Dictionary(rows?.map { ($0.key, PanelMoney($0.pricing.apiEquivalent)) } ?? [], uniquingKeysWith: { first, _ in first })
		}
		let hourlyPricing = bucket(pricing?.rhythm)
		let dailyPricing = bucket(pricing?.daily)
		let rhythm = scope.rhythm
		let peak = rhythm.cells.max { $0.intensity < $1.intensity }
		let figures = [
			StatChip(id: "active", label: t(DesktopCopy.rhythmActive), value: t(DesktopCopy.rhythmActiveValue, Int64(rhythm.activeDays), Int64(30)),
				hint: [t(DesktopCopy.rhythmActiveHint, Int64(rhythm.activeDays))], accented: true),
			StatChip(id: "busiest", label: t(DesktopCopy.rhythmBusiest), value: DesktopFormat.weekdayName(rhythm.busiestDay),
				hint: [t(DesktopCopy.rhythmMostTokens, DesktopFormat.weekdayName(rhythm.busiestDay))]),
			StatChip(id: "quietest", label: t(DesktopCopy.rhythmQuietest), value: DesktopFormat.weekdayName(rhythm.quietestDay),
				hint: [t(DesktopCopy.rhythmLeastTokens, DesktopFormat.weekdayName(rhythm.quietestDay))]),
			StatChip(id: "peak-window", label: t(DesktopCopy.rhythmPeakWindow), value: peak.map { DesktopFormat.hourWindow($0.hour) } ?? "—",
				hint: peak.map { [t(DesktopCopy.rhythmMostTokens, "\(DesktopFormat.weekday(mondayBased: $0.weekday)) \(DesktopFormat.hourWindow($0.hour))")] } ?? []),
		]
		let cells = rhythm.cells.map { cell in
			let tokens = cell.tokens ?? 0
			let cost: PanelMoney = if pricing != nil {
				tokens == 0 ? .zero : hourlyPricing[String(cell.weekday * 24 + cell.hour)] ?? .none
			} else if let raw = cell.providerCost {
				cell.costIncomplete == true ? PanelMoney(incomplete: raw) : PanelMoney(Decimal(string: raw, locale: Locale(identifier: "en_US_POSIX")), .exact)
			} else {
				.none
			}
			return RhythmCell(
				id: cell.id,
				weekday: cell.weekday,
				hour: cell.hour,
				level: cell.intensity > 0 ? min(5, (cell.intensity + 19) / 20) : tokens > 0 ? 1 : 0,
				tokens: tokens,
				cost: cost.text,
				accessibilityLabel: t(DesktopCopy.rhythmCell, DesktopFormat.weekday(mondayBased: cell.weekday), DesktopFormat.hour(cell.hour)),
				accessibilityValue: "\(DesktopFormat.tokens(tokens)) \(t(DesktopCopy.settingsMenuBarValueTokens)), \(cost.text)"
			)
		}
		let days = scope.daily.items.suffix(90)
		let calendar = days.map { item in
			trendBucket(id: "calendar.\(item.date)", label: DesktopFormat.compactDay(item.date), value: item.value,
				cost: item.value.events == 0 && item.value.tokens == 0 ? .zero : pricing != nil ? dailyPricing[item.date] ?? .none : PanelMoney(item.value),
				byTokens: true)
		}
		return RhythmBlockModel(available: true, figures: figures, cells: cells, calendar: calendar, totals: rhythmTotals(rhythm, days: days.map(\.value.tokens)))
	}

	private func rhythmTotals(_ rhythm: DesktopUsageRhythmV1, days: [Int64]) -> [StatChip] {
		var longest = 0
		var run = 0
		for tokens in days {
			run = tokens > 0 ? run + 1 : 0
			longest = max(longest, run)
		}
		let cells = rhythm.cells
		let total = cells.reduce(Int64(0)) { $0 + ($1.tokens ?? 0) }
		func share(_ include: (DesktopUsageRhythmCellV1) -> Bool) -> String {
			DesktopFormat.share(Self.fraction(cells.filter(include).reduce(0) { $0 + ($1.tokens ?? 0) }, of: total))
		}
		return [
			StatChip(id: "streak", label: t(DesktopCopy.rhythmStreak), value: t(longest == 1 ? DesktopCopy.rhythmDayOne : DesktopCopy.rhythmDays, Int64(longest))),
			StatChip(id: "late-night", label: t(DesktopCopy.rhythmLateNight), value: share { $0.hour >= 22 || $0.hour <= 5 }),
			StatChip(id: "weekend", label: t(DesktopCopy.rhythmWeekend), value: share { $0.weekday >= 5 }),
		]
	}

	// MARK: Footer and switching

	var providerRoutesText: String {
		let routes = snapshot?.provider.routes ?? []
		return hasSchemaSignal ? t(DesktopCopy.schemaSignalFooter) : routes.isEmpty
			? t(DesktopCopy.footerProviderUnavailable)
			: routes.map { "\(clientLabel($0.client)) \($0.provider)" }.joined(separator: " · ")
	}

	private func providerPicker(for client: ProviderSwitchPickerModel.Client) -> ProviderSwitchPickerModel {
		let failedReadback: String?
		if case .failed = coordinator.fullAttempt { failedReadback = errorCopy }
		else { failedReadback = nil }
		let operation = switchController.state
		let lastRead = failedReadback != nil || (isRefreshing && operation.target != nil)
		return ProviderSwitchPickerModel(client: client, provider: snapshot?.provider, operation: operation,
			pendingConfirmation: pendingConfirmation, hasSchemaSignal: hasSchemaSignal, isLastRead: lastRead,
			refreshFailure: failedReadback)
	}

	var providerPicker: ProviderSwitchPickerModel? {
		providerPickerClient.map { providerPicker(for: $0) }
	}

	var canToggleProviderPicker: Bool { providerPicker?.allowsBrowsing ?? (snapshot != nil && !switchController.state.isInFlight) }

	var footer: FooterModel {
		guard let provider = snapshot?.provider else {
			return FooterModel(routesText: providerRoutesText, sections: [], switchingAvailable: false)
		}
		let blocked = switchController.state.isInFlight
		let sections = ProviderSwitchPickerModel.Client.allCases.map { client -> SwitchClientSection in
			let picker = providerPicker(for: client)
			var rows: [SwitchOptionRow] = []
			if let current = picker.currentRoute {
				rows.append(SwitchOptionRow(id: "\(client.rawValue):\(current.provider)", label: current.provider,
					detail: t(blocked ? DesktopCopy.switchOptionBlocked : DesktopCopy.reasonAlreadySelected),
					enabled: false, isCurrent: true, target: nil, choices: []))
			}
			rows += picker.groups.map { group -> SwitchOptionRow in
				let ready = blocked ? [] : group.readyOptions
				let choices = ready.map { option in
					SwitchTargetChoice(
						id: option.id,
						label: targetChoiceLabel(option),
						target: ProviderSwitchTarget(option)
					)
				}
				let detail: String?
				if blocked {
					detail = t(DesktopCopy.switchOptionBlocked)
				} else if choices.count > 1 {
					detail = t(DesktopCopy.switchChooseTarget, Int64(choices.count))
				} else if choices.count == 1 {
					detail = t(DesktopCopy.switchReady)
				} else {
					detail = group.options.compactMap { reasonCopy($0.reasonCode) }.first
						?? t(DesktopCopy.switchingUnavailable)
				}
				return SwitchOptionRow(
					id: "\(client.rawValue):\(group.provider)",
					label: group.provider,
					detail: detail,
					enabled: !choices.isEmpty,
					isCurrent: false,
					target: choices.count == 1 ? choices[0].target : nil,
					choices: choices.count > 1 ? choices : []
				)
			}
			return SwitchClientSection(
				id: client.rawValue,
				title: client.label,
				rows: rows
			)
		}
		return FooterModel(
			routesText: providerRoutesText,
			sections: sections,
			switchingAvailable: !provider.routes.isEmpty || !provider.candidates.isEmpty
		)
	}

	var switchPresentation: SwitchPresentation {
		switch switchController.state {
		case .idle:
			guard let pendingConfirmation else { return .none }
			return .confirming(target: pendingConfirmation, message: confirmationCopy(pendingConfirmation))
		case .inFlight:
			return .inFlight(message: t(DesktopCopy.switchInFlight))
		case let .failed(_, code):
			return .failed(message: t(DesktopCopy.switchFailed, code), detail: t(DesktopCopy.switchFailedDetail))
		case .indeterminate:
			return .indeterminate(message: t(DesktopCopy.switchIndeterminate), detail: t(DesktopCopy.switchIndeterminateDetail))
		case let .succeeded(target):
			return .succeeded(message: t(DesktopCopy.switchSucceeded, clientLabel(target.client), target.provider))
		}
	}

	func confirmationCopy(_ target: ProviderSwitchTarget) -> String {
		let client = clientLabel(target.client)
		if let credential = target.credential {
			return target.viaWrapper
				? t(DesktopCopy.switchConfirmCredentialWrapper, client, target.provider, credential)
				: t(DesktopCopy.switchConfirmCredentialDirect, client, target.provider, credential)
		}
		return target.viaWrapper
			? t(DesktopCopy.switchConfirmWrapper, client, target.provider)
			: t(DesktopCopy.switchConfirmDirect, client, target.provider)
	}

	func reasonCopy(_ code: String?) -> String? {
		guard let code else { return nil }
		switch code {
		case "credential_missing": return t(DesktopCopy.reasonCredentialMissing)
		case "credential_client_mismatch": return t(DesktopCopy.reasonCredentialClientMismatch)
		case "wrapper_not_configured": return t(DesktopCopy.reasonWrapperNotConfigured)
		case "already_selected": return t(DesktopCopy.reasonAlreadySelected)
		default: return t(DesktopCopy.reasonUnknown, code)
		}
	}

	private func targetChoiceLabel(_ option: DesktopProviderSwitchOptionV1) -> String {
		var parts = [String]()
		if let credential = option.credential {
			parts.append(credential)
		}
		parts.append(option.viaWrapper ? t(DesktopCopy.switchWrapper) : t(DesktopCopy.switchDirect))
		return parts.joined(separator: " · ")
	}

	// MARK: Health detail

	var healthDetail: HealthDetailModel {
		_ = dateRevision
		let checks = snapshot?.health.checks ?? []
		let now = now()
		// The process time zone, which an acceptance clock sets; the system
		// zone (`TimeZone.current`) does not follow it.
		let timeZone = NSTimeZone.default
		let rows = checks.enumerated().map { index, check in
			let action = healthAction(check)
			let ageCopy = PriceFreshnessHealthCopy(check: check, now: now, timeZone: timeZone)
			let isPriceAge = check.name == "price_freshness"
			return HealthCheckRow(
				id: "check.\(index).\(check.name)",
				name: healthName(check),
				status: healthStatusLabel(isNotAProblem(check) ? "ok" : check.status),
				severity: healthSeverity(check),
				// A classified reason offers its own action instead.
				recovery: !isPriceAge && healthReasonCopy(check.reason) == nil ? check.recoveryCommand : nil,
				code: check.code, count: isPriceAge ? nil : check.count, supportedCount: check.supportedCount,
				cause: ageCopy?.cause ?? healthCause(check),
				recoveryProse: ageCopy?.next ?? (check.code == "schema_ahead" ? t(DesktopCopy.schemaSignalRecovery) : healthNextCopy(check.reason) ?? healthCommandlessNext(check)),
				reasonLabel: healthSourceLocation(check) ?? healthReasonCopy(check.reason)
					?? check.reason.flatMap { DesktopCopy.healthManagedClientKeys[$0].map { t($0) } },
				effect: ageCopy?.effect ?? healthEffectCopy(check.reason),
				actionLabel: action?.label,
				actionContent: action?.content,
				checkName: check.name,
				failure: ageCopy?.failure
			)
		}
		return HealthDetailModel(rows: rows.filter { $0.severity != nil } + rows.filter { $0.severity == nil }, notes: healthNotes, source: t(DesktopCopy.healthSource))
	}

	private func healthSourceLocation(_ check: DesktopHealthCheckV1) -> String? {
		guard check.code == "source_unreadable" else { return nil }
		return t(check.resource.flatMap { DesktopCopy.healthSourceLocationKeys[$0] } ?? DesktopCopy.healthSourceLocation)
	}

	private func healthCause(_ check: DesktopHealthCheckV1) -> String? {
		if check.code == "source_unreadable" {
			return t(check.reason.flatMap { DesktopCopy.healthSourceReasonKeys[$0] } ?? DesktopCopy.healthSourceReason)
		}
		if let reason = check.reason, let copy = healthCauseCopy(reason, resource: check.resource) { return copy }
		if check.name == "managed_command_owner", check.code == "managed_command_owner_mismatch",
			let reason = check.reason, DesktopCopy.healthManagedClientKeys[reason] != nil {
			return t(reason == "antigravity" ? DesktopCopy.healthAntigravityOwnerCause : DesktopCopy.healthMixedOwnerCause)
		}
		if let code = check.code, let key = DesktopCopy.healthCodeCauseKeys[code] { return t(key) }
		if check.code == "schema_ahead", let stored = check.count, let supported = check.supportedCount {
			return t(DesktopCopy.schemaSignalCause, Int64(stored), Int64(supported))
		}
		if check.code == "hook_deliveries_dropped", let count = check.count {
			return t(count == 1 ? DesktopCopy.schemaSignalHookDroppedOne : DesktopCopy.schemaSignalHookDropped, Int64(count))
		}
		return nil
	}

	private func healthName(_ check: DesktopHealthCheckV1) -> String {
		t(DesktopCopy.healthCheckNameKeys[check.name] ?? DesktopCopy.healthUnknownCheck)
	}

	/// A running scan is normal, another registered copy is a development or
	/// backup build, and an unreadable registration proves nothing.
	private func isNotAProblem(_ check: DesktopHealthCheckV1) -> Bool {
		switch check.name {
		case "scan_lock": check.status == "warning" && check.reason == "lock_live"
		case "launchservices": check.status == "warning" && ["launchservices_conflict", "launchservices_stale", "launchservices_unknown"].contains(check.code)
		default: false
		}
	}

	private func healthNoticeCopy(_ check: DesktopHealthCheckV1) -> String {
		switch (check.reason, check.resource) {
		case ("lock_legacy", "scan"): return t(DesktopCopy.healthNoticeLegacyScan)
		case ("lock_legacy", _): return t(DesktopCopy.healthNoticeLegacy)
		case ("lock_owner_unknown", "scan"): return t(DesktopCopy.healthNoticeOwnerUnknownScan)
		case ("lock_owner_unknown", _): return t(DesktopCopy.healthNoticeOwnerUnknown)
		case ("extension_stale_inventory", _): return t(DesktopCopy.healthNoticeStale)
		case ("extension_fingerprint_update_failed", _): return t(DesktopCopy.healthNoticeIncomplete)
		default: return healthReasonCopy(check.reason) ?? t(DesktopCopy.healthStatusWarning)
		}
	}

	private func healthReasonCopy(_ reason: String?) -> String? {
		guard let reason else { return nil }
		guard let key = DesktopCopy.healthReasonKeys[reason] else { return nil }
		return t(key)
	}

	private func healthCauseCopy(_ reason: String, resource: String?) -> String? {
		if reason == "lock_live" { return t(resource == "scan" ? DesktopCopy.healthCauseScanLive : DesktopCopy.healthCauseStateLive) }
		guard let key = DesktopCopy.healthCauseKeys[reason] else { return nil }
		return t(key)
	}

	private func healthNextCopy(_ reason: String?) -> String? {
		guard let reason, let key = DesktopCopy.healthNextKeys[reason] else { return nil }
		return t(key)
	}

	/// What to do when the producer named no command for this code.
	private func healthCommandlessNext(_ check: DesktopHealthCheckV1) -> String? {
		guard check.recoveryCommand == nil, let code = check.code, let key = DesktopCopy.healthCodeNextKeys[code] else { return nil }
		return t(key)
	}

	private func healthEffectCopy(_ reason: String?) -> String? {
		switch reason {
		case "extension_stale_inventory": t(DesktopCopy.healthEffectStale)
		case "extension_fingerprint_update_failed": t(DesktopCopy.healthEffectIncomplete)
		default: nil
		}
	}

	private func healthAction(_ check: DesktopHealthCheckV1) -> (label: String, content: String)? {
		if check.actionKind == .updatePrices {
			guard check.name == "price_freshness", check.resource == "price_catalog",
				let command = check.recoveryCommand, command == "agentdeck price update",
				let reason = check.reason, DesktopHealthCheckV1.validReasons.contains(reason),
				reason.hasPrefix("price_") else { return nil }
			return (t(DesktopCopy.priceHealthCopyUpdate), command)
		}
		guard check.status != "ok", let reason = check.reason, DesktopCopy.healthReasonKeys[reason] != nil else { return nil }
		if reason.hasPrefix("lock_") {
			guard (check.name == "state_lock" && check.resource == "state")
				|| (check.name == "scan_lock" && check.resource == "scan") else { return nil }
		} else {
			guard check.name == "extensions", check.resource == "extension_inventory" else { return nil }
		}
		switch check.actionKind {
		case .synchronizeInventory:
			guard ["extension_stale_inventory", "extension_state_missing"].contains(reason),
				check.resource == "extension_inventory" else { return nil }
			guard check.recoveryCommand == "agentdeck extension scan" else { return nil }
			return (t(DesktopCopy.healthCopySync), check.recoveryCommand!)
		case .diagnose:
			guard reason == "extension_fingerprint_update_failed", check.resource == "extension_inventory" else { return nil }
			guard let command = check.diagnosticCommand,
				command == "agentdeck extension doctor" else { return nil }
			return (t(DesktopCopy.healthCopyDiagnostic), command)
		case .manualPrerequisite:
			guard let prerequisite = check.manualPrerequisite,
				DesktopCopy.healthPrerequisiteReasons[prerequisite]?.contains(reason) == true,
				let key = DesktopCopy.healthPrerequisiteKeys[prerequisite] else { return nil }
			return (t(DesktopCopy.healthCopySafety), t(key))
		case .retry, .updatePrices, .none: return nil
		}
	}

	func copyHealthAction(_ row: HealthCheckRow, to pasteboard: NSPasteboard = .general) {
		guard let content = row.actionContent, row.actionLabel != nil else { return }
		pasteboard.clearContents()
		guard pasteboard.setString(content, forType: .string) else { return }
		let generation = UUID()
		healthCopyGeneration = generation
		copiedHealthRowID = row.id
		NSAccessibility.post(
			element: NSApp,
			notification: .announcementRequested,
			userInfo: [.announcement: t(DesktopCopy.healthCopied), .priority: NSAccessibilityPriorityLevel.medium.rawValue]
		)
		Task { @MainActor [weak self] in
			try? await Task.sleep(for: .milliseconds(1_600))
			guard let self, self.healthCopyGeneration == generation else { return }
			self.copiedHealthRowID = nil
		}
	}

	func healthStatusLabel(_ status: String) -> String {
		switch status {
		case "ok": t(DesktopCopy.healthStatusOK)
		case "warning": t(DesktopCopy.healthStatusWarning)
		default: t(DesktopCopy.healthStatusFailed)
		}
	}

	func healthSeverity(_ check: DesktopHealthCheckV1) -> NoticeSeverity? {
		if isNotAProblem(check) { return nil }
		switch check.status {
		case "ok": return nil
		case "warning": return .warning
		default: return .error
		}
	}

	// MARK: Menu-bar item

	/// The item follows the panel filter only when the preference says so, so a
	/// filter the user set and then dismissed never silently narrows it.
	var menuBarText: String? {
		guard preferences.menuBarValue != .icon, isPeriodAvailable("today"), snapshot != nil else { return nil }
		let client = preferences.menuBarScope == .followPanel ? selectedClient : "all"
		if preferences.menuBarValue == .cost { return money(client: client, period: "today").text }
		guard !hasSchemaSignal, let (_, period) = usage(client: client, period: "today") else { return "—" }
		return DesktopFormat.tokens(period.totals.tokens)
	}

	var menuBarBadged: Bool { presentation.isBadged || hasSchemaSignal }

	var menuBarAccessibilityLabel: String {
		if qualifiers.contains(.offline) { return t(DesktopCopy.badgedOffline) }
		if qualifiers.contains(.failing) { return t(DesktopCopy.badgedFailing) }
		if hasSchemaSignal { return t(DesktopCopy.badgedSchemaSignal) }
		return t(DesktopCopy.appName)
	}

	// MARK: Actions

	func refresh() {
		guard !switchController.state.isInFlight else { return }
		Task { await coordinator.requestFullRefresh(trigger: .manual) }
	}

	func refreshFromKeyboard() {
		guard !switchPresentation.blocksSurface, !isRefreshing else { return }
		Task { await coordinator.requestFullRefresh(trigger: .keyboardRefresh) }
	}

	func refreshFromButton() {
		guard !switchPresentation.blocksSurface, !isRefreshing, !explicitRefreshPending else { return }
		explicitRefreshPending = true
		Task {
			defer { explicitRefreshPending = false }
			await coordinator.requestExplicitManualRefresh()
		}
	}

	func sectionIsExpanded(_ id: String) -> Bool {
		!collapsedSectionIDs.contains(id)
	}

	func setSection(_ id: String, expanded: Bool) {
		if expanded {
			collapsedSectionIDs.remove(id)
		} else {
			collapsedSectionIDs.insert(id)
		}
	}

	func beginProviderPickerPresentation() {
		// The controller reuses its hosting view, including after offscreen preparation.
		// Only completions after this user open should be announced.
		popoverPresented = true
		announcedRefreshGeneration = completedRefreshGeneration
		pendingConfirmation = nil
		providerPickerClient = switchController.state.target.flatMap { ProviderSwitchPickerModel.Client(rawValue: $0.client) }
	}

	func endProviderPickerPresentation() {
		popoverPresented = false
		resetProviderPicker()
	}

	private func resetProviderPicker() {
		pendingConfirmation = nil
		providerPickerClient = nil
	}

	func showProviderPicker() {
		guard providerPickerClient == nil, canToggleProviderPicker else { return }
		providerPickerClient = switchController.state.target.flatMap { ProviderSwitchPickerModel.Client(rawValue: $0.client) }
			?? ProviderSwitchPickerModel.Client(rawValue: selectedClient) ?? .codex
	}

	func hideProviderPicker() {
		guard providerPicker?.allowsBrowsing == true else { return }
		resetProviderPicker()
	}

	func selectProviderPickerClient(_ client: ProviderSwitchPickerModel.Client) {
		guard let picker = providerPicker, picker.allowsBrowsing, picker.client != client else { return }
		pendingConfirmation = nil
		providerPickerClient = client
	}

	func selectProviderTarget(_ target: ProviderSwitchTarget) {
		guard let picker = providerPicker, picker.allowsChoosing,
			let group = picker.groups.first(where: { $0.provider == target.provider }),
			group.readyOptions.contains(where: { ProviderSwitchTarget($0) == target }) else { return }
		pendingConfirmation = target
	}

	func confirmSwitch() {
		guard !hasSchemaSignal, let target = pendingConfirmation,
			switchController.start(target) else { return }
		pendingConfirmation = nil
	}

	func cancelConfirmation() {
		pendingConfirmation = nil
	}

	func retrySwitch() {
		guard !hasSchemaSignal else { return }
		switchController.retry()
	}

	func dismissSwitch() {
		switchController.dismiss()
		pendingConfirmation = nil
	}

	// MARK: Labels

	func clientLabel(_ value: String) -> String {
		switch value {
		case "all": t(DesktopCopy.clientAll)
		case "antigravity": "Antigravity"
		default: DesktopPresentationModelV1.clientDisplayLabel(value)
		}
	}

	func periodLabel(_ value: String) -> String {
		switch value {
		case "today": t(DesktopCopy.periodToday)
		case "7d": t(DesktopCopy.period7d)
		case "30d": t(DesktopCopy.period30d)
		default: value
		}
	}

	func qualityLabel(_ value: String) -> String {
		switch value {
		case "determinable": t(DesktopCopy.qualityDeterminable)
		case "inferred": t(DesktopCopy.qualityInferred)
		case "unattributed": t(DesktopCopy.qualityUnattributed)
		default: value
		}
	}

	private func executionTierLabel(_ tier: String) -> String {
		switch tier {
		case "", "unknown": t(DesktopCopy.pricingUnknownTier)
		case "standard": t(DesktopCopy.tierStandard)
		case "fast": t(DesktopCopy.tierFast)
		case "ultrafast": t(DesktopCopy.tierUltrafast)
		case "batch": t(DesktopCopy.tierBatch)
		case "flex": t(DesktopCopy.tierFlex)
		default: tier.replacingOccurrences(of: "_", with: " ").capitalized
		}
	}

	private func trendBucket(id: String, label: String, value: DesktopPresentationValueV1?, cost: PanelMoney, byTokens: Bool) -> TrendBucket {
		let tokens = value?.tokens ?? 0
		let events = value?.events ?? 0
		return TrendBucket(
			id: id,
			label: label,
			tokens: tokens,
			events: events,
			cost: cost.text,
			magnitude: byTokens ? Double(tokens) : cost.number ?? 0,
			inWindow: value != nil,
			accessibilityValue: "\(cost.text), \(DesktopFormat.tokens(tokens)), \(t(events == 1 ? DesktopCopy.trendCallOne : DesktopCopy.trendCalls, events))"
		)
	}
}
