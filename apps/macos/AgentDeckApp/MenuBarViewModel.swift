import AgentDeckShared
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
		case .quota: "gauge.with.dots.needle.67percent"
		case .usage: "chart.line.uptrend.xyaxis"
		case .breakdown: "chart.pie"
		case .attribution: "checkmark.shield"
		case .sessions: "chevron.left.forwardslash.chevron.right"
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
	let marked: Bool
	let accessibilityLabel: String
}

struct MenuBarHero: Equatable, Sendable {
	let scopeLine: String
	let amount: String
	let tokens: String
	let counts: String
	let costIncomplete: String?
	var pricingLabel: String? = nil
}

struct StatChip: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let value: String
	let note: String?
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

struct ShareRow: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	var modelName: String? = nil
	var clientLabel: String? = nil
	let value: String
	let share: Double
	let shareText: String
	var estimate: String? = nil
}

struct UsagePanelModel: Equatable, Sendable {
	let available: Bool
	let windowLabel: String
	let buckets: [TrendBucket]
	let chips: [StatChip]
	let emptyCopy: String?
	var usesRequestPricing = false
	var peakID: String? = nil
}

struct BreakdownPanelModel: Equatable, Sendable {
	let available: Bool
	let models: [ShareRow]
	let modelsEmptyCopy: String?
	let tokenMix: [ShareRow]
	let clientRows: [ShareRow]
	var tierRows: [ShareRow] = []
}

struct ProviderQualityGroup: Identifiable, Equatable, Sendable {
	let id: String
	let title: String
	let tiers: [ShareRow]
}

struct AttributionPanelModel: Equatable, Sendable {
	let qualityAvailable: Bool
	let tiers: [ShareRow]
	let providerGroups: [ProviderQualityGroup]
	let pricingAvailable: Bool
	let pricingHeadline: String
	let pricingCoverage: Double
	let unpricedIdentifiers: [String]
	var diagnostics: [String] = []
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
}

/// The Sessions tab. Every figure in it comes from one session-scope view;
/// the legacy all-session `sessions` section never feeds it, so an absent
/// view is shown as legacy rather than as Work.
struct SessionsPanelModel: Equatable, Sendable {
	let available: Bool
	let scope: SessionScopePanelModel

	var workSignals: WorkSignalPanelModel { scope.workSignals }
}

struct RhythmCell: Identifiable, Equatable, Sendable {
	let id: String
	let weekday: Int
	let hour: Int
	let intensity: Int
	let tokens: Int64
	let cost: String
	let accessibilityLabel: String
	let accessibilityValue: String
}

struct RhythmBlockModel: Equatable, Sendable {
	let available: Bool
	let scopeLine: String
	let figures: [StatChip]
	let cells: [RhythmCell]
	let calendar: [TrendBucket]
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

	var hasDisclosure: Bool { cause != nil || recoveryProse != nil || effect != nil || actionContent != nil || !(recovery ?? "").isEmpty }
	func accessibilityText(expanded: Bool) -> String {
		var summary = [name]
		if let count, count > 0, reasonLabel != nil {
			summary.append(t(DesktopCopy.healthAffectedCount, Int64(count)))
		}
		summary.append(status)
		return (summary + (expanded ? [reasonLabel, cause, recoveryProse, effect].compactMap { $0 } : [])).joined(separator: ", ")
	}
}

struct HealthDetailModel: Equatable, Sendable {
	/// Checks that did not pass first, then the rest; both in doctor order.
	let rows: [HealthCheckRow]
	let source: String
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
		case .failed: "exclamationmark.triangle"
		}
	}

	var refreshAnnouncement: String? {
		guard !showsScanProgressStatus else { return nil }
		return switch refreshActionState {
		case .idle: nil
		case .running: t(DesktopCopy.refreshingAction)
		case .succeeded: t(DesktopCopy.updatedAction)
		case .failed: presentation.snapshot == nil
			? t(DesktopCopy.firstRefreshFailed)
			: t(DesktopCopy.refreshFailedShowingPrevious)
		}
	}

	var showsScanProgressStatus: Bool {
		guard coordinator.scanProgress != nil else { return false }
		switch coordinator.state {
		case .refreshing, .degraded:
			return true
		default:
			return false
		}
	}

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

	var scanProgressCountsText: String? {
		guard let progress = coordinator.scanProgress else { return nil }
		var parts = [String]()
		if (progress.usage.total ?? 0) > 0 || progress.usage.state == "failed" {
			var value = t(DesktopCopy.scanUsageProgress, Int64(progress.usage.committed), Int64(progress.usage.total ?? 0))
			if progress.usage.state == "failed" {
				value += " · " + t(DesktopCopy.failing)
			}
			parts.append(value)
		}
		if (progress.session.total ?? 0) > 0 || progress.session.state == "failed" {
			var value = t(DesktopCopy.scanSessionProgress, Int64(progress.session.committed), Int64(progress.session.total ?? 0))
			if progress.session.state == "failed" {
				value += " · " + t(DesktopCopy.failing)
			}
			parts.append(value)
		}
		if progress.session.skipped > 0 {
			parts.append(t(DesktopCopy.scanSkipped, Int64(progress.session.skipped)))
		}
		return parts.isEmpty ? nil : parts.joined(separator: " · ")
	}

	var snapshot: DesktopSnapshotV1? { presentation.snapshot?.data }

	/// `aged` replaces `stale`'s wording rather than adding a second freshness
	/// statement, and the relative time is the snapshot's own `generated_at`.
	var freshnessText: String? {
		guard let generatedAt = presentation.snapshot?.data.generatedAt else { return nil }
		let relative = DesktopFormat.relative(generatedAt, now: now())
		return qualifiers.contains(.aged)
			? t(DesktopCopy.freshnessLastUpdated, relative)
			: t(DesktopCopy.freshnessUpdated, relative)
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
		if qualifiers.contains(.partial) { parts.append(t(DesktopCopy.partial)) }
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

	var errorCopy: String {
		guard presentation.snapshot != nil else { return t(DesktopCopy.firstRefreshFailed) }
		return t(DesktopCopy.refreshFailedShowingPrevious)
	}

	var errorBodyCopy: String? {
		presentation.snapshot == nil ? t(DesktopCopy.firstRefreshEmpty) : nil
	}

	var hasSchemaSignal: Bool { snapshot?.health.checks.contains { $0.code == "schema_ahead" } ?? false }
	var sectionUnavailableText: String { t(hasSchemaSignal ? DesktopCopy.schemaSignalSectionUnavailable : DesktopCopy.sectionUnavailable) }
	var switchingUnavailableText: String { t(hasSchemaSignal ? DesktopCopy.schemaSignalSwitchUnavailable : DesktopCopy.switchingUnavailable) }

	// MARK: Notice strip

	var notices: [MenuBarNotice] {
		guard let envelope = presentation.snapshot else { return [] }
		var result = [MenuBarNotice]()
		if hasSchemaSignal {
			result.append(MenuBarNotice(id: "schema", text: t(DesktopCopy.schemaSignalNotice), severity: .error, opensHealthDetail: true))
		}
		if case .failed = coordinator.fullAttempt {
			result.append(MenuBarNotice(
				id: "refresh.failed",
				text: t(DesktopCopy.refreshFailedShowingPrevious),
				severity: .error,
				opensHealthDetail: false
			))
		} else {
			switch coordinator.widgetPublication {
			case .failedBeforeCommit, .indeterminateAfterCommit:
				result.append(MenuBarNotice(
					id: "widget.publication",
					text: t(DesktopCopy.widgetPublicationFailed),
					severity: .warning,
					opensHealthDetail: false
				))
			default:
				break
			}
		}
		let health = envelope.data.health
		let failingChecks = health.checks.filter { healthSeverity($0) != nil }
		let recoveryChecks = failingChecks.filter { healthReasonCopy($0.reason) != nil }
		let remainingChecks = failingChecks.filter { healthReasonCopy($0.reason) == nil && $0.code != "schema_ahead" }
		if health.available {
			for (index, check) in recoveryChecks.enumerated() {
				result.append(MenuBarNotice(id: "health.recovery.\(index)", text: healthNoticeCopy(check), severity: healthSeverity(check) ?? .warning, opensHealthDetail: true))
			}
		}
		if health.available, !remainingChecks.isEmpty {
			result.append(
				MenuBarNotice(
					id: "health",
					// The number of rows Health shows as not passed, so the two agree.
					text: t(DesktopCopy.healthNotice, Int64(failingChecks.count)),
					severity: remainingChecks.contains { healthSeverity($0) == .error } ? .error : .warning,
					opensHealthDetail: true
				)
			)
		}
		let warnings = envelope.warnings.filter { !hasSchemaSignal || !["provider_unavailable", "usage_unavailable"].contains($0) }
		for code in warnings.prefix(3) {
			result.append(MenuBarNotice(id: "warning.\(code)", text: warningCopy(code), severity: .warning, opensHealthDetail: false))
		}
		if warnings.count > 3 {
			result.append(
				MenuBarNotice(
					id: "warning.more",
					text: t(DesktopCopy.noticeMore, Int64(warnings.count - 3)),
					severity: .warning,
					opensHealthDetail: true
				)
			)
		}
		if qualifiers.contains(.partial), !hasSchemaSignal {
			result.append(MenuBarNotice(id: "partial", text: t(DesktopCopy.partial), severity: .warning, opensHealthDetail: false))
		}
		return result
	}

	/// An unrecognized code is shown verbatim rather than dropped.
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
		default: t(DesktopCopy.warningUnknown, code)
		}
	}

	// MARK: Filters

	var clientTabs: [FilterOption] {
		guard let snapshot else { return [] }
		let subtotals = snapshot.usage.presentation.clientSubtotals
		return snapshot.usage.presentation.scopes.map { scope in
			let subtotal = isPeriodAvailable(selectedPeriod) && subtotals.available
				? subtotals.items.first(where: { $0.period == selectedPeriod && $0.client == scope.client })?.value
				: nil
			let totals = isPeriodAvailable(selectedPeriod)
				? scope.periods.items.first(where: { $0.period == selectedPeriod })?.totals : nil
			let value: String
			if let projection = snapshot.pricing, projection.version == 1, isPeriodAvailable(selectedPeriod) {
				value = pricingText(projection.scope(scope.client)?.period(selectedPeriod)?.pricing)
			} else {
				value = subtotal.map(costText) ?? totals.map(costText) ?? "—"
			}
			return FilterOption(
				id: scope.client,
				label: clientLabel(scope.client),
				value: value
			)
		}
	}

	var periodOptions: [FilterOption] {
		if coordinator.servingHeader != nil {
			return ["today", "7d", "30d"].map { FilterOption(id: $0, label: periodLabel($0), value: nil) }
		}
		guard let scope = activeScope else { return [] }
		return scope.periods.items.map { FilterOption(id: $0.period, label: periodLabel($0.period), value: nil) }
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
		if panel == .quota { return !snapshot.subscription.available }
		guard isPeriodAvailable(selectedPeriod), let scope = activeScope else { return true }
		switch panel {
		case .quota: return !snapshot.subscription.available
		case .usage:
			return !scope.periods.available || !scope.daily.available
		case .breakdown:
			return !scope.periods.available || !snapshot.usage.presentation.clientSubtotals.available
		case .attribution:
			return !scope.quality.available || !scope.pricing.available
		case .sessions:
			return !sessionScopePanelIsReady
		}
	}

	var quotaClients: [DesktopSubscriptionClientV1] {
		snapshot?.subscription.clients ?? []
	}

	var activeScope: DesktopUsageScopeV1? {
		guard let snapshot else { return nil }
		let scopes = snapshot.usage.presentation.scopes
		return scopes.first(where: { $0.client == selectedClient })
			?? scopes.first(where: { $0.client == "all" })
			?? scopes.first
	}

	func isPeriodAvailable(_ period: String) -> Bool {
		_ = dateRevision
		// Historical periods keep their recorded window; today must still name
		// the installed publication's actual calendar day on every surface.
		guard period == "today", let header = coordinator.servingHeader else { return true }
		return header.matchesCurrentDay(now: now())
	}

	var activePeriod: DesktopUsagePeriodV1? {
		guard isPeriodAvailable(selectedPeriod) else { return nil }
		return activeScope?.periods.items.first(where: { $0.period == selectedPeriod })
	}

	private var requestPricingScope: DesktopPricingScopeV1? {
		snapshot?.pricing?.scope(selectedClient)
	}

	private var requestPricingPeriod: DesktopPricingPeriodV1? {
		guard isPeriodAvailable(selectedPeriod) else { return nil }
		return requestPricingScope?.period(selectedPeriod)
	}

	// MARK: Hero

	var hero: MenuBarHero? {
		guard let snapshot, let period = activePeriod else { return nil }
		let projects = sessionStatistics?.distinctProjects
		let pricing = requestPricingPeriod?.pricing
		let display = pricing.map(pricingDisplay)
		let legacyIncomplete = period.totals.pricingComplete
			? nil
			: period.totals.unpricedComponents > 0
				? t(DesktopCopy.costIncomplete, Int64(period.totals.unpricedComponents))
				: t(DesktopCopy.costIncompleteAttribution)
		return MenuBarHero(
			scopeLine: "\(periodLabel(period.period)) · \(DesktopFormat.day(snapshot.generatedAt))",
			amount: display?.amount ?? (pricing != nil ? t(DesktopCopy.pricingUnavailable) : costText(period.totals)),
			tokens: DesktopFormat.tokens(period.totals.tokens),
			counts: projects.map { t(DesktopCopy.heroCounts, period.totals.events, period.totals.sessions, Int64($0)) }
				?? t(DesktopCopy.heroCountsUnknownProjects, period.totals.events, period.totals.sessions),
			costIncomplete: pricing.map { $0.apiEquivalent.status == "complete" ? nil : t(DesktopCopy.pricingSeeDiagnostics) } ?? legacyIncomplete,
			pricingLabel: display?.amount == nil ? nil : display?.label
		)
	}

	// MARK: Usage panel

	var usagePanel: UsagePanelModel {
		guard let scope = activeScope, let period = activePeriod, scope.periods.available else {
			return UsagePanelModel(available: false, windowLabel: "", buckets: [], chips: [], emptyCopy: nil)
		}
		let daily = Array(scope.daily.items.suffix(90))
		let window = periodWindow(scope: scope)
		let usesHourly = selectedPeriod == "today" && scope.hourly?.available == true
		let hourly = usesHourly ? scope.hourly?.items ?? [] : []
		let hourlyByHour = Dictionary(uniqueKeysWithValues: hourly.map { ($0.hour, $0) })
		let pricingPeriod = requestPricingPeriod
		let costComparable = pricingPeriod?.peak != nil
		let pricingBuckets = usesHourly ? requestPricingScope?.hourly : requestPricingScope?.daily
		let byKey = Dictionary(pricingBuckets?.map { ($0.key, $0.pricing) } ?? [], uniquingKeysWith: { first, _ in first })
		let buckets = usesHourly
			? (0 ..< 24).map { hour in
				if let item = hourlyByHour[hour] {
					trendBucket(
						id: "hour.\(item.hour)",
						label: DesktopFormat.hourWindow(item.hour),
						value: item.value,
						inWindow: true,
						pricing: byKey[String(item.hour)],
						useNewPricing: pricingPeriod != nil,
						costComparable: costComparable
					)
				} else {
					emptyHourlyTrendBucket(hour: hour, useNewPricing: pricingPeriod != nil)
				}
			}
			: daily.filter { window.contains($0.date) }.map { item in
				trendBucket(
					id: item.date,
					label: DesktopFormat.compactDay(item.date),
					value: item.value,
					inWindow: true,
					pricing: byKey[item.date],
					useNewPricing: pricingPeriod != nil,
					costComparable: costComparable
				)
			}
		let isEmpty = period.totals.tokens == 0 && period.totals.events == 0
		return UsagePanelModel(
			available: scope.daily.available,
			windowLabel: usesHourly ? t(DesktopCopy.trendHours) : t(DesktopCopy.trendWindow, Int64(buckets.count)),
			buckets: buckets,
			chips: usageChips(period, hourly: hourly),
			emptyCopy: isEmpty ? emptyCopy : nil,
			usesRequestPricing: pricingPeriod != nil,
			peakID: pricingPeriod?.peak.map { usesHourly ? "hour.\($0.key)" : $0.key }
		)
	}

	/// Two of the three chips are degenerate over a single day, so `today` shows
	/// a different set. The chart and chip receive the same decoder-validated
	/// hourly family; an unavailable legacy family cannot feed either one.
	private func usageChips(_ period: DesktopUsagePeriodV1, hourly: [DesktopUsageHourlyItemV1]) -> [StatChip] {
		if period.period == "today" {
			let peak = hourly.reduce(nil as DesktopUsageHourlyItemV1?) { selected, candidate in
				guard candidate.value.events > 0,
					let candidateCost = Double(candidate.value.providerCost)
				else {
					return selected
				}
				guard let selected,
					let selectedCost = Double(selected.value.providerCost)
				else {
					return candidate
				}
				if candidateCost != selectedCost {
					return candidateCost > selectedCost ? candidate : selected
				}
				return candidate.hour < selected.hour ? candidate : selected
			}
			let pricePeak = requestPricingPeriod?.peak
			let peakHour = requestPricingPeriod != nil ? pricePeak.flatMap { Int($0.key) } : peak?.hour
			let peakNote = requestPricingPeriod != nil
				? pricePeak.map { pricingText($0.pricing) }
				: peak.map { costText($0.value) }
			return [
				StatChip(
					id: "priciest-hour",
					label: t(DesktopCopy.chipPriciestHour),
					value: peakHour.map(DesktopFormat.hourWindow) ?? "—",
					note: peakNote ?? t(DesktopCopy.notCapturedYet)
				),
				StatChip(id: "events", label: t(DesktopCopy.chipEvents), value: DesktopFormat.count(period.totals.events), note: nil),
				StatChip(
					id: "cache-hit",
					label: t(DesktopCopy.chipCacheHit),
					value: DesktopFormat.percent(period.cacheHitShare),
					note: nil
				),
			]
		}
		let pricePeriod = requestPricingPeriod
		let pricePeak = pricePeriod?.peak
		return [
			StatChip(
				id: "average",
				label: t(DesktopCopy.chipAveragePerDay),
				value: DesktopFormat.decimalCompact(period.averagePerDay.tokens),
				note: nil
			),
			StatChip(
				id: "peak",
				label: t(DesktopCopy.chipPeak),
				value: pricePeriod != nil ? pricePeak.map { pricingText($0.pricing) } ?? "—" : DesktopFormat.tokens(period.peak.totals.tokens),
				note: pricePeriod != nil ? pricePeak.map { DesktopFormat.compactDay($0.key) }
					: (period.peak.date.isEmpty ? nil : DesktopFormat.compactDay(period.peak.date))
			),
			StatChip(
				id: "cache-hit",
				label: t(DesktopCopy.chipCacheHit),
				value: DesktopFormat.percent(period.cacheHitShare),
				note: nil
			),
		]
	}

	// MARK: Breakdown panel

	var breakdownPanel: BreakdownPanelModel {
		guard let snapshot, let scope = activeScope, let period = activePeriod, scope.periods.available else {
			return BreakdownPanelModel(available: false, models: [], modelsEmptyCopy: nil, tokenMix: [], clientRows: [])
		}
		var seenModelIDs = [String: Int]()
		let legacyModels = period.models.prefix(12).map { model -> ShareRow in
			let occurrence = seenModelIDs[model.id, default: 0]
			seenModelIDs[model.id] = occurrence + 1
			let rowID = occurrence == 0 ? "model.\(model.id)" : "model.\(model.id)#\(occurrence)"
			let display = model.display(inScope: scope.client)
			return ShareRow(
				id: rowID,
				label: display.text,
				modelName: display.model,
				clientLabel: display.clientLabel,
				value: DesktopFormat.tokens(model.value.tokens),
				share: shareFraction(model.share),
				shareText: DesktopFormat.percent(model.share)
			)
		}
		let pricing = requestPricingPeriod
		let models = pricing?.models.map { row in
			let model = row.key
			let client = scope.client == "all" ? row.client.map(clientLabel) : nil
			return pricingRow(row, id: "model.\(row.client ?? "")/\(model)",
				label: [model, client].compactMap { $0 }.joined(separator: " · "), modelName: model, client: client)
		} ?? legacyModels
		// Shared projection keeps the four slices exclusive (see DesktopTokenMix).
		let exclusive = DesktopTokenMix(scope: scope, period: period)
		let mixTotal = max(1, exclusive.total)
		let components: [(String, String, Int64)] = [
			("input", t(DesktopCopy.tokenInput), exclusive.input),
			("output", t(DesktopCopy.tokenOutput), exclusive.output),
			("cache-read", t(DesktopCopy.tokenCacheRead), exclusive.cacheRead),
			("cache-write", t(DesktopCopy.tokenCacheWrite), exclusive.cacheWrite),
		]
		let mix = components.map { identifier, label, value in
			let fraction = Double(value) / Double(mixTotal)
			return ShareRow(
				id: identifier,
				label: label,
				value: DesktopFormat.tokens(value),
				share: fraction,
				shareText: (fraction).formatted(.percent.precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current))
			)
		}
		let subtotals = snapshot.usage.presentation.clientSubtotals
		let clientItems = subtotals.available
			? subtotals.items.filter { $0.period == selectedPeriod && $0.client != "all" }
			: []
		let clientTotal = max(Int64(1), clientItems.reduce(Int64(0)) { $0 + $1.value.tokens })
		let clientRows = clientItems.map { item in
			if pricing != nil {
				let p = snapshot.pricing?.scope(item.client)?.period(selectedPeriod)?.pricing
				let total = snapshot.pricing?.scope("all")?.period(selectedPeriod)?.pricing.apiEquivalent
				let api = p?.apiEquivalent
				let share: Double?
				if let total, let api, total.status == "complete", api.status == "complete",
					total.currency == api.currency, let sum = Double(total.amount ?? ""), sum > 0,
					let amount = Double(api.amount ?? "")
				{
					share = amount / sum
				} else {
					share = nil
				}
				return ShareRow(id: "client.\(item.client)", label: clientLabel(item.client), value: pricingText(p),
					share: share ?? 0, shareText: share.map { $0.formatted(.percent.precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current)) } ?? "—")
			}
			let fraction = Double(item.value.tokens) / Double(clientTotal)
			return ShareRow(
				id: "client.\(item.client)",
				label: clientLabel(item.client),
				value: costText(item.value),
				share: fraction,
				shareText: fraction.formatted(.percent.precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current))
			)
		}
		return BreakdownPanelModel(
			available: true,
			models: Array(models),
			modelsEmptyCopy: models.isEmpty ? t(DesktopCopy.modelsEmpty) : nil,
			tokenMix: mix,
			clientRows: clientRows,
			tierRows: pricing?.tiers.map { pricingRow($0, id: "tier.\($0.key)", label: executionTierLabel($0.key)) } ?? []
		)
	}

	// MARK: Attribution panel

	var attributionPanel: AttributionPanelModel {
		guard isPeriodAvailable(selectedPeriod), let scope = activeScope else {
			return AttributionPanelModel(
				qualityAvailable: false, tiers: [], providerGroups: [],
				pricingAvailable: false, pricingHeadline: "", pricingCoverage: 0, unpricedIdentifiers: []
			)
		}
		let periodItems = scope.quality.items.filter { $0.period == selectedPeriod }
		let aggregate = periodItems.first(where: { $0.provider == nil })
		let requestPricing = requestPricingPeriod
		let tiers = requestPricing?.quality.filter { $0.provider == nil }.map {
			pricingRow($0, id: "tier.\($0.key)", label: qualityLabel($0.key), showEstimate: true)
		} ?? (aggregate?.tiers ?? []).map { tier in
			ShareRow(
				id: "tier.\(tier.quality)",
				label: qualityLabel(tier.quality),
				value: costText(tier.value),
				share: shareFraction(tier.share),
				shareText: DesktopFormat.percent(tier.share)
			)
		}
		let groups = periodItems.compactMap { item -> ProviderQualityGroup? in
			guard let provider = item.provider else { return nil }
			return ProviderQualityGroup(
				id: "provider.\(provider)",
				title: provider,
				tiers: requestPricing?.quality.filter { $0.provider == provider }.map {
					pricingRow($0, id: "provider.\(provider).\($0.key)", label: qualityLabel($0.key), showEstimate: true)
				} ?? item.tiers.map { tier in
					ShareRow(
						id: "provider.\(provider).\(tier.quality)",
						label: qualityLabel(tier.quality),
						value: costText(tier.value),
						share: shareFraction(tier.share),
						shareText: DesktopFormat.percent(tier.share)
					)
				}
			)
		}
		let pricing = scope.pricing.items.first(where: { $0.period == selectedPeriod })
		let priced = pricing?.pricedEvents ?? 0
		let total = priced + (pricing?.unpricedEvents ?? 0)
		return AttributionPanelModel(
			qualityAvailable: scope.quality.available && aggregate != nil,
			tiers: tiers,
			providerGroups: groups,
			pricingAvailable: scope.pricing.available && pricing != nil,
			pricingHeadline: t(DesktopCopy.pricingPriced, priced, total),
			pricingCoverage: min(1, max(0, (Double(pricing?.coverage ?? "0") ?? 0) / 100)),
			unpricedIdentifiers: Array((pricing?.unpricedIdentifiers ?? []).prefix(12)),
			diagnostics: requestPricing.map { pricingDiagnostics($0.pricing) } ?? []
		)
	}

	// MARK: Sessions panel

	var sessionStatistics: DesktopSessionsPeriodItemV1? {
		guard isPeriodAvailable(selectedPeriod), let snapshot, snapshot.sessions.periods.available else { return nil }
		return snapshot.sessions.periods.items.first(where: { $0.period == selectedPeriod && $0.client == selectedClient })
	}

	/// The Sessions tab reads only the session-scope view. A today that no
	/// longer names the installed publication's day is unavailable, as on
	/// every other surface.
	var sessionsPanel: SessionsPanelModel {
		guard isPeriodAvailable(selectedPeriod), snapshot != nil else {
			return SessionsPanelModel(
				available: false,
				scope: .message(.unavailable, notice: t(DesktopCopy.sessionScopeUnavailable),
					hint: t(DesktopCopy.sessionScopeUnavailableHint),
					signals: workSignalPanel(nil, period: selectedPeriod, client: selectedClient))
			)
		}
		return SessionsPanelModel(available: true, scope: sessionScopePanel)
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
				callsText: "\(DesktopFormat.count(row.calls)) \(t(DesktopCopy.sessionsToolCalls))",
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
						: tooling.map { "\(DesktopFormat.count($0.calls)) \(t(DesktopCopy.sessionsToolCalls))" } ?? "—"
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
		guard let snapshot,
			let scope = snapshot.usage.presentation.scopes.first(where: { $0.client == "all" })
		else {
			return RhythmBlockModel(available: false, scopeLine: t(DesktopCopy.rhythmScope), figures: [], cells: [], calendar: [])
		}
		let requestPricing = snapshot.pricing?.scope("all")
		let hourlyPricing = Dictionary(requestPricing?.rhythm?.map { ($0.key, $0.pricing) } ?? [], uniquingKeysWith: { first, _ in first })
		let dailyPricing = Dictionary(requestPricing?.daily.map { ($0.key, $0.pricing) } ?? [], uniquingKeysWith: { first, _ in first })
		let rhythm = scope.rhythm
		let peak = rhythm.cells.max(by: { $0.intensity < $1.intensity })
		let figures: [StatChip] = [
			StatChip(
				id: "active",
				label: t(DesktopCopy.rhythmActive),
				value: t(DesktopCopy.rhythmActiveValue, Int64(rhythm.activeDays), Int64(30)),
				note: t(DesktopCopy.rhythmActiveNote)
			),
			StatChip(
				id: "busiest",
				label: t(DesktopCopy.rhythmBusiest),
				value: DesktopFormat.weekdayName(rhythm.busiestDay),
				note: t(DesktopCopy.rhythmBusiestNote)
			),
			StatChip(
				id: "quietest",
				label: t(DesktopCopy.rhythmQuietest),
				value: DesktopFormat.weekdayName(rhythm.quietestDay),
				note: t(DesktopCopy.rhythmQuietestNote)
			),
			StatChip(
				id: "peak-window",
				label: t(DesktopCopy.rhythmPeakWindow),
				value: peak.map { DesktopFormat.hourWindow($0.hour) } ?? "—",
				note: peak.map {
					t(DesktopCopy.rhythmPeakNote, DesktopFormat.weekday(mondayBased: $0.weekday))
				} ?? t(DesktopCopy.rhythmBusiestNote)
			),
		]
		let cells = rhythm.cells.map { cell in
			let tokens = cell.tokens ?? 0
			let cost: String
			if requestPricing != nil {
				cost = pricingText(hourlyPricing[String(cell.weekday * 24 + cell.hour)], empty: tokens == 0)
			} else {
				cost = cell.providerCost.map {
					DesktopFormat.cost($0, known: $0, approximate: cell.costIncomplete == true)
				} ?? "—"
			}
			return RhythmCell(
				id: cell.id,
				weekday: cell.weekday,
				hour: cell.hour,
				intensity: cell.intensity,
				tokens: tokens,
				cost: cost,
				accessibilityLabel: t(
					DesktopCopy.rhythmCell,
					DesktopFormat.weekday(mondayBased: cell.weekday),
					DesktopFormat.hour(cell.hour)
				),
				accessibilityValue: "\(DesktopFormat.tokens(tokens)) \(t(DesktopCopy.settingsMenuBarValueTokens)), \(cost)"
			)
		}
		let calendar = scope.daily.items.suffix(90).map { item in
			trendBucket(
				id: "calendar.\(item.date)",
				label: DesktopFormat.compactDay(item.date),
				value: item.value,
				inWindow: true,
				pricing: dailyPricing[item.date],
				useNewPricing: requestPricing != nil
			)
		}
		return RhythmBlockModel(
			available: rhythm.available,
			scopeLine: t(DesktopCopy.rhythmScope),
			figures: figures,
			cells: cells,
			calendar: Array(calendar)
		)
	}

	// MARK: Footer and switching

	var footer: FooterModel {
		guard let snapshot else {
			return FooterModel(routesText: t(DesktopCopy.footerProviderUnavailable), sections: [], switchingAvailable: false)
		}
		let routes = snapshot.provider.routes
		let routesText = hasSchemaSignal ? t(DesktopCopy.schemaSignalFooter) : routes.isEmpty
			? t(DesktopCopy.footerProviderUnavailable)
			: routes.map { "\(clientLabel($0.client)) \($0.provider)" }.joined(separator: " · ")
		let candidates = snapshot.provider.candidates
		let blocked = switchController.state.isInFlight
		let sections = ["codex", "claude"].map { client -> SwitchClientSection in
			let current = routes.first(where: { $0.client == client })?.provider
			let options = candidates.flatMap(\.options).filter { $0.client == client }
			var providers = current.map { [$0] } ?? []
			for option in options where !providers.contains(option.provider) {
				providers.append(option.provider)
			}
			let rows = providers.map { provider -> SwitchOptionRow in
				let providerOptions = options.filter { $0.provider == provider }
				let isCurrent = provider == current
				let ready = blocked || isCurrent ? [] : providerOptions.filter(\.ready)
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
				} else if isCurrent {
					detail = t(DesktopCopy.reasonAlreadySelected)
				} else if choices.count > 1 {
					detail = t(DesktopCopy.switchChooseTarget, Int64(choices.count))
				} else if choices.count == 1 {
					detail = t(DesktopCopy.switchReady)
				} else {
					detail = providerOptions.compactMap { reasonCopy($0.reasonCode) }.first
						?? t(DesktopCopy.switchingUnavailable)
				}
				return SwitchOptionRow(
					id: "\(client):\(provider)",
					label: provider,
					detail: detail,
					enabled: !isCurrent && !blocked && !choices.isEmpty,
					isCurrent: isCurrent,
					target: choices.count == 1 ? choices[0].target : nil,
					choices: choices.count > 1 ? choices : []
				)
			}
			return SwitchClientSection(
				id: client,
				title: clientLabel(client),
				rows: rows
			)
		}
		return FooterModel(
			routesText: routesText,
			sections: sections,
			switchingAvailable: !routes.isEmpty || !candidates.isEmpty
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
		let checks = snapshot?.health.checks ?? []
		let rows = checks.enumerated().map { index, check in
			let action = healthAction(check)
			return HealthCheckRow(
				id: "check.\(index).\(check.name)",
				name: healthName(check),
				status: healthStatusLabel(isNotAProblem(check) ? "ok" : check.status),
				severity: healthSeverity(check),
				// A classified reason offers its own action instead.
				recovery: healthReasonCopy(check.reason) == nil ? check.recoveryCommand : nil,
				code: check.code, count: check.count, supportedCount: check.supportedCount,
				cause: healthCause(check),
				recoveryProse: check.code == "schema_ahead" ? t(DesktopCopy.schemaSignalRecovery) : healthNextCopy(check.reason),
				reasonLabel: healthSourceLocation(check) ?? healthReasonCopy(check.reason),
				effect: healthEffectCopy(check.reason),
				actionLabel: action?.label,
				actionContent: action?.content
			)
		}
		return HealthDetailModel(rows: rows.filter { $0.severity != nil } + rows.filter { $0.severity == nil }, source: t(DesktopCopy.healthSource))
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
		if let code = check.code, let key = DesktopCopy.healthCodeCauseKeys[code] { return t(key) }
		if check.code == "schema_ahead", let stored = check.count, let supported = check.supportedCount {
			return t(DesktopCopy.schemaSignalCause, Int64(stored), Int64(supported))
		}
		if check.code == "hook_deliveries_dropped", let count = check.count {
			return t(DesktopCopy.schemaSignalHookDropped, Int64(count))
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
		case ("lock_live", "scan"): return t(DesktopCopy.healthNoticeScanLive)
		case ("lock_live", _): return t(DesktopCopy.healthNoticeStateLive)
		case ("lock_legacy", _): return t(DesktopCopy.healthNoticeLegacy)
		case ("lock_owner_unknown", _): return t(DesktopCopy.healthNoticeOwnerUnknown)
		case ("extension_stale_inventory", _): return t(DesktopCopy.healthNoticeStale)
		case ("extension_fingerprint_update_failed", _): return t(DesktopCopy.healthNoticeIncomplete)
		default: return check.reason.flatMap { healthCauseCopy($0, resource: check.resource) }
			?? healthReasonCopy(check.reason) ?? t(DesktopCopy.healthStatusWarning)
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

	private func healthEffectCopy(_ reason: String?) -> String? {
		switch reason {
		case "extension_stale_inventory": t(DesktopCopy.healthEffectStale)
		case "extension_fingerprint_update_failed": t(DesktopCopy.healthEffectIncomplete)
		default: nil
		}
	}

	private func healthAction(_ check: DesktopHealthCheckV1) -> (label: String, content: String)? {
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
		case .retry, .none: return nil
		}
	}

	func copyHealthAction(_ row: HealthCheckRow) {
		guard let content = row.actionContent, row.actionLabel != nil else { return }
		NSPasteboard.general.clearContents()
		guard NSPasteboard.general.setString(content, forType: .string) else { return }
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
		guard preferences.menuBarValue != .icon, isPeriodAvailable("today") else { return nil }
		let client = preferences.menuBarScope == .followPanel ? selectedClient : "all"
		guard let snapshot else { return nil }
		if preferences.menuBarValue == .cost, let pricing = snapshot.pricing, pricing.version == 1 {
			return pricingText(pricing.scope(client)?.period("today")?.pricing)
		}
		let subtotals = snapshot.usage.presentation.clientSubtotals
		if subtotals.available,
			let value = subtotals.items.first(where: { $0.period == "today" && $0.client == client })?.value
		{
			return preferences.menuBarValue == .cost ? costText(value) : DesktopFormat.tokens(value.tokens)
		}
		guard let totals = snapshot.usage.presentation.scopes
			.first(where: { $0.client == client })?.periods.items
			.first(where: { $0.period == "today" })?.totals
		else {
			return nil
		}
		return preferences.menuBarValue == .cost ? costText(totals) : DesktopFormat.tokens(totals.tokens)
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
		Task { await coordinator.requestFullRefresh(trigger: .manual) }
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

	func confirmSwitch() {
		guard let target = pendingConfirmation else { return }
		pendingConfirmation = nil
		switchController.start(target)
	}

	func cancelConfirmation() {
		pendingConfirmation = nil
	}

	func retrySwitch() {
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

	private func pricingDisplay(_ p: DesktopPricingReportV1) -> (label: String, amount: String?) {
		let api = p.apiEquivalent
		if api.status == "complete", let amount = api.amount {
			return (t(DesktopCopy.pricingAPI), pricedMoney(amount, currency: api.currency))
		}
		if let amount = api.knownAmount {
			return (t(DesktopCopy.pricingKnown), pricedMoney(amount, currency: api.currency))
		}
		if let reference = p.reference, let amount = reference.amount,
			["standard", "as_of_date", "legacy_catalog", "assumed_5m"].contains(reference.basis)
		{
			return (t(DesktopCopy.pricingReference), pricedMoney(amount, currency: reference.currency))
		}
		return (t(DesktopCopy.pricingUnavailable), nil)
	}

	private func pricingText(_ p: DesktopPricingReportV1?, empty: Bool = false) -> String {
		guard let p else {
			return empty ? "\(t(DesktopCopy.pricingAPI)) \(pricedMoney("0", currency: "USD"))" : t(DesktopCopy.pricingUnavailable)
		}
		let display = pricingDisplay(p)
		return display.amount.map { "\(display.label) \($0)" } ?? display.label
	}

	private func pricingRow(_ row: DesktopPricingRowV1, id: String, label: String, modelName: String? = nil,
		client: String? = nil, showEstimate: Bool = false) -> ShareRow {
		let estimate = showEstimate && row.key != "unattributed" && row.pricing.providerEstimate != nil
			? pricingEstimate(row.pricing.providerEstimate)
			: nil
		return ShareRow(id: id, label: label, modelName: modelName, clientLabel: client, value: pricingText(row.pricing),
			share: shareFraction(row.share), shareText: DesktopFormat.percent(row.share), estimate: estimate)
	}

	private func pricedMoney(_ value: String, currency: String) -> String {
		Decimal(string: value, locale: Locale(identifier: "en_US_POSIX"))?
			.formatted(.currency(code: currency).locale(DesktopLocale.current)) ?? value
	}

	private func executionTierLabel(_ tier: String) -> String {
		if tier.isEmpty || tier == "unknown" { return t(DesktopCopy.pricingUnknownTier) }
		return tier.replacingOccurrences(of: "_", with: " ").capitalized
	}

	private func pricingEstimate(_ estimate: DesktopPricingAmountV1?) -> String {
		let label = estimate?.status == "partial" ? DesktopCopy.pricingKnownEstimate : DesktopCopy.pricingProviderEstimate
		let amount = (estimate?.amount ?? estimate?.knownAmount).map {
			pricedMoney($0, currency: estimate?.currency ?? "USD")
		}
		return "\(t(label)) · \(amount ?? t(DesktopCopy.pricingUnavailable))"
	}

	private func pricingDiagnostics(_ pricing: DesktopPricingReportV1) -> [String] {
		var values = [pricingEstimate(pricing.providerEstimate)]
		let reasons = [
			"activity_coverage_unavailable": DesktopCopy.pricingGuardianCoverage,
			"model_unresolved": DesktopCopy.pricingReasonModel,
			"historical_rule_missing": DesktopCopy.pricingReasonHistorical,
			"effective_boundary_unverified": DesktopCopy.pricingReasonBoundary,
			"service_tier_unverified": DesktopCopy.pricingReasonTier,
			"context_policy_unverified": DesktopCopy.pricingReasonContext,
			"invocation_boundary_unverified": DesktopCopy.pricingReasonInvocation,
			"cache_write_ttl_unverified": DesktopCopy.pricingReasonTTL,
			"component_unmetered": DesktopCopy.pricingReasonUnmetered,
			"conflicting_counts": DesktopCopy.pricingReasonCounts,
			"provider_route_unverified": DesktopCopy.pricingReasonRoute,
			"activity_unverified": DesktopCopy.pricingReasonActivity,
			"pricing_rule_conflict": DesktopCopy.pricingReasonConflict,
			"pricing_selector_unverified": DesktopCopy.pricingReasonSelector,
		]
		values += pricing.reasons.map { reasons[$0].map { t($0) } ?? $0 }
		if let reference = pricing.reference, let text = pricingDiagnosticReference(reference) {
			values.append(text)
		}
		for reference in pricing.referenceDetails ?? [] {
			if let text = pricingDiagnosticReference(reference) {
				values.append(t(DesktopCopy.pricingReferenceSubset) + "\n" + text)
			}
		}
		for source in pricing.sources ?? [] {
			var detail = [source.ruleID]
			if let from = source.effectiveFrom { detail.append(t(DesktopCopy.pricingEffectiveFrom, pricingBoundary(from))) }
			if let until = source.effectiveUntil { detail.append(t(DesktopCopy.pricingEffectiveUntil, pricingBoundary(until))) }
			values.append(detail.joined(separator: " · ") + "\n" + source.sourceURL)
		}
		return values
	}

	private func pricingBoundary(_ boundary: DesktopPricingBoundaryV1) -> String {
		[boundary.value, boundary.timeZone].compactMap { $0 }.joined(separator: " · ")
	}

	private func pricingDiagnosticReference(_ ref: DesktopPricingReferenceV1) -> String? {
		let amount: String
		if let lower = ref.lower, let upper = ref.upper {
			amount = pricedMoney(lower, currency: ref.currency) + "\u{2060}–\u{2060}" + pricedMoney(upper, currency: ref.currency)
		} else if let raw = ref.amount {
			amount = pricedMoney(raw, currency: ref.currency)
		} else {
			return nil
		}
		let tier = executionTierLabel(ref.tier ?? "")
		let basis: String
		switch ref.basis {
		case "as_of_date": basis = t(DesktopCopy.pricingAsOf, ref.asOf ?? "—")
		case "legacy_catalog": basis = t(DesktopCopy.pricingLegacyCatalog)
		case "requested_tier": basis = t(DesktopCopy.pricingRequestedTier, tier)
		case "standard": basis = t(DesktopCopy.pricingTierAssumed, tier)
		case "per_request_context": basis = t(DesktopCopy.pricingContextAssumed)
		case "assumed_5m": basis = t(DesktopCopy.pricingTTLAssumed, "5m")
		case "cache_write_ttl_range":
			basis = t(DesktopCopy.pricingTTLAssumed, (ref.ttlCandidates ?? []).joined(separator: "/")) + " · " + tier
		default: basis = ref.basis
		}
		return "\(t(DesktopCopy.pricingReference)) \(amount)\n\(basis)"
	}

	func costText(_ totals: DesktopPresentationTotalsV1) -> String {
		DesktopFormat.cost(totals.providerCost, known: totals.knownProviderCost, approximate: totals.providerCost == nil)
	}

	func costText(_ value: DesktopPresentationValueV1) -> String {
		DesktopFormat.cost(value.providerCost, known: value.providerCost, approximate: value.costIncomplete)
	}

	private func trendBucket(
		id: String,
		label: String,
		value: DesktopPresentationValueV1,
		inWindow: Bool,
		pricing: DesktopPricingReportV1? = nil,
		useNewPricing: Bool = false,
		costComparable: Bool = false
	) -> TrendBucket {
		let cost = useNewPricing ? pricingText(pricing, empty: value.events == 0) : costText(value)
		let amount = costComparable ? Double(pricing?.apiEquivalent.amount ?? "") ?? 0 : Double(value.tokens)
		return TrendBucket(
			id: id,
			label: label,
			tokens: value.tokens,
			events: value.events,
			cost: cost,
			magnitude: useNewPricing ? amount : costMagnitude(value),
			inWindow: inWindow,
			accessibilityValue: "\(cost), \(DesktopFormat.tokens(value.tokens)), \(t(DesktopCopy.trendEvents, value.events))"
		)
	}

	private func emptyHourlyTrendBucket(hour: Int, useNewPricing: Bool = false) -> TrendBucket {
		let cost = useNewPricing ? pricingText(nil, empty: true) : DesktopFormat.cost("0", known: "0", approximate: false)
		return TrendBucket(
			id: "hour.\(hour)",
			label: DesktopFormat.hourWindow(hour),
			tokens: 0,
			events: 0,
			cost: cost,
			magnitude: 0,
			inWindow: false,
			accessibilityValue: "\(cost), \(DesktopFormat.tokens(0)), \(t(DesktopCopy.trendEvents, Int64(0)))"
		)
	}

	private func costMagnitude(_ value: DesktopPresentationValueV1) -> Double {
		let cost = Double(value.providerCost) ?? 0
		return cost > 0 ? cost : Double(value.tokens)
	}

	private func shareFraction(_ raw: String?) -> Double {
		min(1, max(0, (Double(raw ?? "0") ?? 0) / 100))
	}
}
