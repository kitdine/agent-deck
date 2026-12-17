import AgentDeckShared
import Foundation
import Observation

/// The Popover's session-scope state for one window. It owns the temporary
/// scope, the last complete view it accepted, and the request in flight, so
/// switching tabs or filters never loses or resurrects that state; only a new
/// open starts again from the confirmed default.
///
/// A temporary scope is never saved: nothing here writes a preference, a
/// classification, or anything a Widget or the CLI reads.
@MainActor
@Observable
final class SessionScopeController {
	enum Request: Equatable, Sendable {
		case idle
		case loading(DesktopSessionScopeSelectionV1)
		case failed(DesktopSessionScopeSelectionV1)
	}

	/// The scope asked for in this open; nil until a confirmed default or an
	/// explicit choice names one. It is never filled in with Work.
	private(set) var requestedScope: DesktopSessionScopeV1?
	/// The last complete, same-publication view accepted for display. It is
	/// always shown with its own selection and time.
	private(set) var accepted: DesktopSessionScopeViewV1?
	private(set) var request: Request = .idle
	/// The safe reason of the last unavailable answer, when it gave one.
	private(set) var failureReason: String?
	/// Which publication the accepted view was checked against. A later
	/// publication makes it a candidate for replacement, not invalid.
	private(set) var acceptedPublication: String?
	private(set) var acceptedTimezone: String?

	@ObservationIgnored private var scopeInitialized = false
	/// Every request and every new open takes a new generation; an answer for
	/// an older one is discarded, so a late response never overwrites a newer
	/// selection.
	@ObservationIgnored private var generation: UInt64 = 0
	@ObservationIgnored private let reader: (any DesktopSessionScopeReading)?
	@ObservationIgnored let recentLimit: Int

	init(reader: (any DesktopSessionScopeReading)?, recentLimit: Int = EmbeddedHelperRunner.defaultRecentLimit) {
		self.reader = reader
		self.recentLimit = recentLimit
	}

	/// A new open starts from the confirmed default. An unconfirmed default
	/// names no scope; the last reliable view stays, still labelled with its
	/// own selection and time, and pending answers of the previous open are
	/// discarded.
	func beginPresentation(defaults: DesktopSessionScopeDefaultV1?) {
		generation &+= 1
		request = .idle
		failureReason = nil
		scopeInitialized = false
		requestedScope = nil
		adoptDefault(defaults)
	}

	/// Scope buttons are inert while another selection is pending and after a
	/// request failed with a previous view still shown; retry is the way
	/// forward then. Reading the shown selection again blocks nothing.
	var acceptsChoices: Bool {
		switch request {
		case .idle: true
		case let .loading(selection): selection == accepted?.selection
		case .failed: accepted == nil
		}
	}

	/// A temporary choice for this open. It writes nothing.
	func choose(_ scope: DesktopSessionScopeV1) {
		guard acceptsChoices else { return }
		requestedScope = scope
		scopeInitialized = true
		if case .failed = request {
			request = .idle
			failureReason = nil
		}
	}

	/// Brings the shown view to the selection the window now asks for. A view
	/// already accepted for this publication, or the publication's own view of
	/// exactly this selection, needs no request; anything else is read
	/// explicitly. A failed selection waits for an explicit retry.
	///
	/// Each call names the current target, so it supersedes any read still in
	/// flight — even one for this same selection. That read belongs to the
	/// previous synchronization, which SwiftUI cancels when the key changes or
	/// the area leaves; waiting on it instead could end with no request at all.
	///
	/// `preloaded` answers a selection from views the host already holds for
	/// this publication (the Widget batch), so changing client or period within
	/// the default scope starts no read.
	func synchronize(
		client: String, period: String, embedded: DesktopSessionScopeFieldV1, publication: String?,
		timezone: String? = nil,
		preloaded: (DesktopSessionScopeSelectionV1) -> DesktopSessionScopeViewV1? = { _ in nil }
	) async {
		adoptDefault(embedded.view?.default)
		guard let scope = requestedScope else { return }
		let desired = DesktopSessionScopeSelectionV1(scope: scope, client: client, period: period)
		if case let .failed(failed) = request, failed == desired { return }
		if let accepted, accepted.selection == desired, acceptedPublication == publication, hasRecentRows(accepted) {
			// Returning to the shown view ends the read that left it, so its
			// late answer cannot replace this selection.
			generation &+= 1
			request = .idle
			return
		}
		if let view = embedded.view, view.available, view.selection == desired, hasRecentRows(view) {
			accept(view, publication: publication, timezone: timezone)
			return
		}
		if let view = preloaded(desired), view.available, view.selection == desired, hasRecentRows(view) {
			accept(view, publication: publication, timezone: timezone)
			return
		}
		// The publication's own view is the previous data a first request
		// keeps showing, under its own selection label.
		if accepted == nil, let view = embedded.view, view.available {
			accepted = view
			acceptedPublication = publication
			acceptedTimezone = timezone
		}
		await load(desired, publication: publication, timezone: timezone)
	}

	/// The scope this open shows before `synchronize` has run: an explicit
	/// choice, else the confirmed default of the installed publication. Never
	/// Work by assumption.
	func effectiveScope(defaults: DesktopSessionScopeDefaultV1?) -> DesktopSessionScopeV1? {
		if let requestedScope { return requestedScope }
		guard !scopeInitialized, let defaults, defaults.confirmed else { return nil }
		return defaults.value
	}

	/// What the area shows now. Before the first synchronization this is the
	/// publication's own view when it answers exactly the effective selection —
	/// the view `synchronize` would accept without a request — so an open never
	/// flashes an unconfirmed or empty state while that answer is already here.
	func displayedView(embedded: DesktopSessionScopeFieldV1, client: String, period: String) -> DesktopSessionScopeViewV1? {
		if let accepted { return accepted }
		guard let view = embedded.view, view.available, let scope = effectiveScope(defaults: view.default),
			view.selection == DesktopSessionScopeSelectionV1(scope: scope, client: client, period: period)
		else { return nil }
		return view
	}

	/// Retries exactly the failed selection.
	func retry(publication: String?, timezone: String? = nil) async {
		guard case let .failed(selection) = request else { return }
		await load(selection, publication: publication, timezone: timezone)
	}

	private func hasRecentRows(_ view: DesktopSessionScopeViewV1) -> Bool {
		// Previously published snapshots can still carry the old five-row cap.
		view.recent.count != 5 || min(recentLimit, view.counts?.sessions ?? 0) <= 5
	}

	private func adoptDefault(_ defaults: DesktopSessionScopeDefaultV1?) {
		guard !scopeInitialized, let defaults, defaults.confirmed, let value = defaults.value else { return }
		requestedScope = value
		scopeInitialized = true
	}

	private func accept(_ view: DesktopSessionScopeViewV1, publication: String?, timezone: String?) {
		generation &+= 1
		accepted = view
		acceptedPublication = publication
		acceptedTimezone = timezone
		request = .idle
		failureReason = nil
	}

	private func load(_ selection: DesktopSessionScopeSelectionV1, publication: String?, timezone: String?) async {
		generation &+= 1
		let id = generation
		request = .loading(selection)
		failureReason = nil
		guard let reader else {
			request = .failed(selection)
			return
		}
		do {
			let view = try await reader.sessionScopeView(selection, recentLimit: recentLimit)
			guard isCurrent(id, selection) else { return }
			guard view.available, view.selection == selection else {
				request = .failed(selection)
				failureReason = view.reason
				return
			}
			accept(view, publication: publication, timezone: timezone)
		} catch {
			guard isCurrent(id, selection) else { return }
			// A cancelled wait (the window closed or the panel left) is not a
			// failure of the request; the next appearance asks again.
			request = Task.isCancelled || error is CancellationError || (error as? HelperExecutionError) == .cancelled
				? .idle : .failed(selection)
		}
	}

	/// An answer is accepted only while it is still the current request for
	/// the same selection.
	private func isCurrent(_ id: UInt64, _ selection: DesktopSessionScopeSelectionV1) -> Bool {
		id == generation && request == .loading(selection)
	}
}

// MARK: Presentation

/// The session area's state, in the final menu-bar surface's vocabulary.
enum SessionScopeSurfaceState: Equatable, Sendable {
	/// The publication predates the session-scope view.
	case legacy
	/// The default could not be confirmed and no reliable view exists.
	case defaultUnknown
	/// No complete view exists: nothing is counted.
	case unavailable
	/// The selected historical window is still being prepared.
	case preparingDate
	/// A complete view is shown, possibly while a newer request is pending
	/// or after one failed.
	case ready
}

struct SessionScopeChoice: Identifiable, Equatable, Sendable {
	let id: DesktopSessionScopeV1
	let label: String
	let pressed: Bool
}

/// What the detail of one session shows. It carries only the architecture's
/// safe fields: no path, text, prompt, or credential.
struct SessionDetailModel: Equatable, Sendable {
	let title: String
	let subtitle: String
	let category: String
	let corrected: Bool
	/// How the category came about, shown on the category row only.
	let origin: [String]
	let duration: String
	let lastActivity: String
	let sessionID: String
	let command: String
}

struct SessionScopeRow: Identifiable, Equatable, Sendable {
	let id: String
	let client: String
	let clientLabel: String
	let title: String
	/// Only where auxiliary sessions are listed among others.
	let tag: String?
	let detail: String
	let duration: String
	let age: String
	let session: SessionDetailModel
}

struct SessionProjectRow: Identifiable, Equatable, Sendable {
	let id: String
	let label: String
	let sessions: String
	let duration: String
	let note: String?
}

/// One line saying that what is shown is not the current data of the chosen
/// scope. Everything else about the scope is behind its icon.
struct SessionScopeNotice: Equatable, Sendable {
	let text: String
	var isLoading = false
	var canRetry = false
}

struct SessionScopePanelModel: Equatable, Sendable {
	let state: SessionScopeSurfaceState
	var choices: [SessionScopeChoice] = []
	var choicesEnabled = false
	/// Identity of the selection the shown figures answer; a change closes an
	/// open detail, whose identity would no longer match.
	var selectionKey = ""
	var scopeHint: [String] = []
	var notice: SessionScopeNotice?
	/// Why there is no list at all.
	var message: String?
	var stats: [StatChip] = []
	var projects: [SessionProjectRow] = []
	var moreProjects = 0
	var rows: [SessionScopeRow] = []
	var emptyCopy: String?
	var workSignals: WorkSignalPanelModel
	/// The one result or failure summary the live region speaks.
	var announcement: String?
}

/// Classification copy. The reason enum is closed, but a code this App does
/// not know shows the generic copy; it never changes the class shown or
/// implies auxiliary.
enum SessionOriginCopy {
	static let reasonKeys: [String: String] = [
		"default_work": DesktopCopy.sessionReasonDefaultWork,
 "maintenance_origin": DesktopCopy.sessionReasonMaintenance,
		"origin_metadata_missing": DesktopCopy.sessionReasonMetadataMissing,
		"task_child_unconfirmed": DesktopCopy.sessionReasonTaskChild,
		"conflicting_origin": DesktopCopy.sessionReasonConflicting,
		"origin_source_unavailable": DesktopCopy.sessionReasonSourceUnavailable,
		"origin_rule_unsupported": DesktopCopy.sessionReasonRuleUnsupported,
		"origin_input_mismatch": DesktopCopy.sessionReasonInputMismatch,
	]

    static func ruleRationale(_ rule: String?) -> String {
        switch rule {
        case "codex-otel-tui-background-v1": return " · " + t(DesktopCopy.originTUIInference)
        case "codex-otel-exec-work-v1": return " · " + t(DesktopCopy.originExecDefault)
        case "claude-mem-observer-path-v1": return " · " + t(DesktopCopy.originObserverPath)
        case "claude-local-command-v2": return " · " + t(DesktopCopy.originLocalCommand)
        case "codex-guardian-review-v1": return " · " + t(DesktopCopy.originGuardianReview)
        default: return ""
        }
    }
	static func reason(_ code: String) -> String {
		t(reasonKeys[code] ?? DesktopCopy.sessionReasonUnknown)
	}

	static func scope(_ scope: DesktopSessionScopeV1) -> String {
		switch scope {
		case .work: t(DesktopCopy.sessionScopeWork)
		case .auxiliary: t(DesktopCopy.sessionScopeAuxiliary)
		case .all: t(DesktopCopy.clientAll)
		}
	}

	/// The three classes; any other value reads as Unknown rather than as a
	/// guessed class.
	static func classLabel(_ value: String) -> String {
		switch value {
		case "work": t(DesktopCopy.sessionScopeWork)
		case "auxiliary": t(DesktopCopy.sessionScopeAuxiliary)
		default: t(DesktopCopy.sessionClassUnknown)
		}
	}

	/// The read-only inspect command. Every argument is single-quoted for a
	/// POSIX shell and `--id` always names the session, so an ID that equals a
	/// classify subcommand is never reinterpreted. The visible and copied text
	/// come from this one function.
	static func inspectCommand(client: String, sessionID: String) -> String {
		"agentdeck session classify --id \(shellQuoted(sessionID)) --client \(shellQuoted(client))"
	}

	static func shellQuoted(_ value: String) -> String {
		"'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
	}

	/// `8月18日 14:30`, in the reader's own zone and always in 24 hours.
	static func time(_ value: String?) -> String? {
		guard let value, let date = DesktopFormat.timestamp(value) else { return nil }
		let formatter = DateFormatter()
		formatter.locale = DesktopLocale.current
		formatter.timeZone = .current
		formatter.setLocalizedDateFormatFromTemplate("MMMdHHmm")
		return formatter.string(from: date)
	}

	/// nil is unmeasured and shows a dash; 0 is a trusted empty selection.
	/// `missing` sessions make the sum a part.
	static func duration(milliseconds: Int64?, missing: Int = 0) -> String {
		guard let milliseconds else { return "—" }
		return (missing > 0 ? "≈" : "") + DesktopFormat.span(seconds: max(0, milliseconds / 1000))
	}

	static func missingDuration(_ count: Int) -> String? {
		count > 0 ? t(count == 1 ? DesktopCopy.sessionScopeMissingDurationOne : DesktopCopy.sessionScopeMissingDuration, Int64(count)) : nil
	}
}

extension MenuBarViewModel {
	/// The identity a session-scope answer is checked against: the installed
	/// publication, or the snapshot time of an unpublished snapshot.
	var sessionScopePublicationKey: String? {
		coordinator.servingHeader?.publicationID ?? snapshot?.generatedAt
	}

	var sessionScopeField: DesktopSessionScopeFieldV1 {
		snapshot?.sessionScopeView ?? .absent
	}

	/// Called when the Popover opens: the temporary scope starts again from
	/// the confirmed default.
	func beginSessionScopePresentation() {
		sessionScope.beginPresentation(defaults: sessionScopeField.view?.default)
	}

	func chooseSessionScope(_ scope: DesktopSessionScopeV1) {
		sessionScope.choose(scope)
	}

	/// Brings the session area to the current client, period and scope. It
	/// reads committed state only and never starts a scan.
	func synchronizeSessionScope() async {
		guard case .present = sessionScopeField else { return }
		await sessionScope.synchronize(
			client: selectedClient, period: selectedPeriod,
			embedded: sessionScopeField, publication: sessionScopePublicationKey,
			timezone: coordinator.servingHeader?.timezone ?? "Local",
			preloaded: { [coordinator, key = sessionScopePublicationKey] in coordinator.sessionScopeBatchView($0, publication: key) }
		)
	}

	func retrySessionScope() async {
		await sessionScope.retry(publication: sessionScopePublicationKey, timezone: coordinator.servingHeader?.timezone ?? "Local")
	}

	var sessionScopeRequestedSelectionKey: String {
		[sessionScope.effectiveScope(defaults: sessionScopeField.view?.default)?.rawValue ?? "-", selectedClient, selectedPeriod]
			.joined(separator: "|")
	}

	/// The key that changes whenever the session area may need another view.
	var sessionScopeSynchronizationKey: String {
		[sessionScopeRequestedSelectionKey, sessionScopePublicationKey ?? "-", sessionScopeField.view == nil ? "no-view" : "view"]
			.joined(separator: "|")
	}

	/// Whether `sessionScopePanel` is ready, decided without building it. The
	/// tab strip asks this for every tab on every layout; building the whole
	/// panel model there cost each open and each tab switch several frames.
	var sessionScopePanelIsReady: Bool {
		guard let view = displayedSessionScope else { return false }
		return view.selection != nil && view.counts != nil
	}

	private var sessionScopeSelectionAvailable: Bool {
		isPeriodAvailable(selectedPeriod) &&
			(snapshot?.usage.presentation.available != true || activeScope != nil)
	}

	private var displayedSessionScope: DesktopSessionScopeViewV1? {
		guard sessionScopeSelectionAvailable, case .present = sessionScopeField,
			let view = sessionScope.displayedView(embedded: sessionScopeField, client: selectedClient, period: selectedPeriod),
			let selection = view.selection
		else { return nil }
		guard selection.period == "today" else { return view }
		let zone = sessionScope.acceptedTimezone ?? coordinator.servingHeader?.timezone ?? "Local"
		guard let timestamp = view.generatedAt.flatMap(DesktopTimestamp.date(from:)),
			let timeZone = zone == "Local" ? TimeZone.current : TimeZone(identifier: zone)
		else { return nil }
		var calendar = Calendar(identifier: .gregorian)
		calendar.timeZone = timeZone
		return calendar.isDate(timestamp, inSameDayAs: currentDate) ? view : nil
	}

	var sessionScopePanel: SessionScopePanelModel {
		let controller = sessionScope
		let noSignals = workSignalPanel(nil, period: selectedPeriod, client: selectedClient)
		guard sessionScopeSelectionAvailable else {
			return SessionScopePanelModel(state: .unavailable, workSignals: noSignals)
		}
		switch sessionScopeField {
		case .absent:
			return SessionScopePanelModel(state: .legacy, message: t(DesktopCopy.sessionScopeLegacy), workSignals: noSignals)
		case .invalid:
			return SessionScopePanelModel(state: .unavailable, notice: .init(text: t(DesktopCopy.sessionScopeUnavailable)), workSignals: noSignals)
		case .present:
			break
		}
		let requested = controller.effectiveScope(defaults: sessionScopeField.view?.default)
		guard let view = displayedSessionScope, let selection = view.selection, let counts = view.counts else {
			guard let requested else {
				return SessionScopePanelModel(state: .defaultUnknown, message: t(DesktopCopy.sessionScopeDefaultUnknown), workSignals: noSignals)
			}
			return unavailableScopePanel(controller, requested: requested, signals: noSignals)
		}
		let scope = SessionOriginCopy.scope(selection.scope)
		let time = SessionOriginCopy.time(view.generatedAt)
		let stale = SessionScopeNotice(text: [t(DesktopCopy.sessionScopeStale), time].compactMap { $0 }.joined(separator: " · "))
		let notice: SessionScopeNotice? = switch controller.request {
		case let .loading(pending):
			pending == selection ? stale : .init(text: t(DesktopCopy.sessionScopeLoading, SessionOriginCopy.scope(pending.scope)), isLoading: true)
		case let .failed(failed):
			.init(text: t(DesktopCopy.sessionScopeFailed, SessionOriginCopy.scope(failed.scope), scope), canRetry: true)
		case .idle:
			qualifiers.contains(.stale) ? stale : nil
		}
		let announcement: String? = switch controller.request {
		case .loading: nil
		case .failed: notice?.text
		case .idle: t(counts.sessions == 1 ? DesktopCopy.sessionScopeAnnouncementOne : DesktopCopy.sessionScopeAnnouncement, scope, Int64(counts.sessions))
		}
		return SessionScopePanelModel(
			state: .ready,
			choices: scopeChoices(selected: selection.scope),
			choicesEnabled: controller.acceptsChoices,
			selectionKey: "\(selection.scope.rawValue)|\(selection.client)|\(selection.period)",
			scopeHint: scopeHint(view, scope: selection.scope),
			notice: notice,
			stats: counts.sessions == 0 ? [] : [
				StatChip(id: "sessions-count", label: t(DesktopCopy.sessionsCount), value: DesktopFormat.count(Int64(counts.sessions))),
				StatChip(id: "projects", label: t(DesktopCopy.sessionsProjects), value: DesktopFormat.count(Int64(counts.projects))),
				StatChip(id: "duration", label: t(DesktopCopy.sessionsDuration),
					value: SessionOriginCopy.duration(milliseconds: counts.knownDurationMS, missing: counts.missingDurationCount),
					hint: SessionOriginCopy.missingDuration(counts.missingDurationCount).map { [$0] } ?? []),
			],
			projects: zip(sessionProjectIDs(view.projects.map(\.label)), view.projects).map { id, project in
				SessionProjectRow(
					id: id,
					label: DesktopCopy.projectLabel(project.label),
					sessions: t(project.sessions == 1 ? DesktopCopy.sessionsProjectCountOne : DesktopCopy.sessionsProjectCount, Int64(project.sessions)),
					duration: SessionOriginCopy.duration(milliseconds: project.knownDurationMS, missing: project.missingDurationCount),
					note: SessionOriginCopy.missingDuration(project.missingDurationCount)
				)
			},
			moreProjects: view.projectsMore?.projects ?? 0,
			rows: view.recent.map { sessionScopeRow($0, scope: selection.scope) },
			emptyCopy: counts.sessions == 0 ? emptyScopeCopy(selection.scope) : nil,
			workSignals: workSignalPanel(view.workSignals, period: selection.period, client: selection.client),
			announcement: announcement
		)
	}

	/// Two repositories can share a label; repeats are numbered so every row
	/// keeps its own identity.
	private func sessionProjectIDs(_ labels: [String]) -> [String] {
		var seen: [String: Int] = [:]
		return labels.map { label in
			seen[label, default: 0] += 1
			return "\(seen[label] ?? 1)|\(label)"
		}
	}

	private func scopeChoices(selected: DesktopSessionScopeV1) -> [SessionScopeChoice] {
		DesktopSessionScopeV1.allCases.map { SessionScopeChoice(id: $0, label: SessionOriginCopy.scope($0), pressed: $0 == selected) }
	}

	private func emptyScopeCopy(_ scope: DesktopSessionScopeV1) -> String {
		switch scope {
		case .work: t(DesktopCopy.sessionScopeEmptyWork)
		case .auxiliary: t(DesktopCopy.sessionScopeEmptyAuxiliary)
		case .all: t(DesktopCopy.sessionScopeEmptyAll)
		}
	}

	/// What the scope filters, and where its sessions stay when their origin
	/// is not certain.
	private func scopeHint(_ view: DesktopSessionScopeViewV1, scope: DesktopSessionScopeV1) -> [String] {
		let reasons = Set(view.originCoverage?.reasons ?? [])
		let unknown = view.originCoverage?.unknownCount
		let origin: String? = if reasons.contains("origin_source_unavailable") {
			t(DesktopCopy.sessionScopeSourceUnavailable)
		} else if reasons.contains("origin_input_mismatch") {
			t(DesktopCopy.sessionScopeInputMismatch)
		} else if view.originCoverage?.complete == false || unknown == nil {
			t(DesktopCopy.sessionScopePartial)
		} else if view.recent.contains(where: { $0.origin.override?.applied == true }) {
			t(DesktopCopy.sessionScopeOverride)
		} else if let unknown, unknown > 0, scope != .auxiliary {
			t(unknown == 1 ? DesktopCopy.sessionScopeUnknownIncludedOne : DesktopCopy.sessionScopeUnknownIncluded, Int64(unknown))
		} else {
			nil
		}
		return [t(DesktopCopy.sessionScopeNote), t(DesktopCopy.sessionScopeProjectsNote), origin].compactMap { $0 }
	}

	private func unavailableScopePanel(_ controller: SessionScopeController, requested: DesktopSessionScopeV1, signals: WorkSignalPanelModel) -> SessionScopePanelModel {
		let preparing = panelIsPreparingHistory(.sessions)
		let unavailable = t(DesktopCopy.sessionScopeUnavailable)
		let notice: SessionScopeNotice = switch controller.request {
		case let .loading(pending): .init(text: t(DesktopCopy.sessionScopeLoading, SessionOriginCopy.scope(pending.scope)), isLoading: true)
		case .failed: .init(text: unavailable, canRetry: true)
		case .idle: .init(text: unavailable)
		}
		return SessionScopePanelModel(
			state: preparing ? .preparingDate : .unavailable, choices: scopeChoices(selected: requested), choicesEnabled: controller.acceptsChoices,
			selectionKey: "unavailable", scopeHint: [t(DesktopCopy.sessionScopeNote), t(DesktopCopy.sessionScopeProjectsNote)],
			notice: preparing ? nil : notice, workSignals: signals, announcement: preparing || notice.isLoading ? nil : notice.text
		)
	}

	private func sessionScopeRow(_ item: DesktopSessionScopeRecentV1, scope: DesktopSessionScopeV1) -> SessionScopeRow {
		let origin = item.origin
		let project = DesktopCopy.projectLabel(item.project)
		let title = item.title.flatMap { $0.isEmpty ? nil : $0 }
		let client = clientLabel(item.client)
		var duration = "—"
		if let firstAt = item.firstAt, let lastAt = item.lastAt,
			let first = DesktopFormat.timestamp(firstAt), let last = DesktopFormat.timestamp(lastAt), last >= first {
			duration = DesktopFormat.span(seconds: Int64(last.timeIntervalSince(first)))
		}
		var lines = [
			(DesktopCopy.sessionOriginAutomatic, SessionOriginCopy.classLabel(origin.automatic)),
			(DesktopCopy.sessionOriginReason, SessionOriginCopy.reason(origin.reasonCode) + SessionOriginCopy.ruleRationale(origin.ruleVersion)),
			(DesktopCopy.sessionOriginRuleVersion, origin.ruleVersion ?? t(DesktopCopy.sessionOriginUnavailable)),
			(DesktopCopy.sessionOriginOverrideRevision, DesktopFormat.count(origin.revision)),
		]
		if let override = origin.override, !override.applied {
			lines.append((DesktopCopy.sessionOriginOverride, t(DesktopCopy.sessionOriginOverrideUnmatched, SessionOriginCopy.classLabel(override.value))))
		}
		let second = [title == nil || item.project.map(DesktopCopy.chatProjects.contains) != false ? nil : project, item.model].compactMap { $0 }.joined(separator: " · ")
		return SessionScopeRow(
			id: "\(item.client)/\(item.sessionID)",
			client: item.client,
			clientLabel: client,
			title: title ?? project,
			tag: scope == .all && origin.effective == "auxiliary" ? t(DesktopCopy.sessionScopeAuxiliary) : nil,
			detail: second.isEmpty ? "—" : second,
			duration: duration,
			age: item.lastAt.map { DesktopFormat.ago($0, now: currentDate) } ?? "—",
			session: SessionDetailModel(
				title: title ?? project,
				subtitle: [client, title == nil ? nil : project, item.model].compactMap { $0 }.joined(separator: " · "),
				category: SessionOriginCopy.classLabel(origin.effective),
				corrected: origin.override?.applied == true,
				origin: lines.map { t(DesktopCopy.sessionOriginLine, t($0.0), $0.1) },
				duration: duration,
				lastActivity: SessionOriginCopy.time(item.lastAt) ?? "—",
				sessionID: item.sessionID,
				command: SessionOriginCopy.inspectCommand(client: item.client, sessionID: item.sessionID)
			)
		)
	}
}
