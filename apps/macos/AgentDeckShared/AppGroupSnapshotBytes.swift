import Darwin
import Foundation

// Shared by the writer and the read-only extension. These types deliberately
// have no storage for installation stamps, organization, or identity diagnostics.
public struct AppGroupSubscriptionV1: Codable, Equatable, Sendable {
	let available, reading: Bool
	let selectedClients: [String]?
	private(set) var clients: [AppGroupQuotaClient]
	let origin: AppGroupQuotaOrigin

	static let unavailable = Self(DesktopSubscriptionSnapshotV1.unavailable)

	init(_ source: DesktopSubscriptionSnapshotV1, publicationTime: Date = Date()) {
		let origin = AppGroupQuotaOrigin(source)
		self.origin = origin
		available = source.available
		reading = source.reading
		selectedClients = source.selectedClients.map(Self.allowedSelection)
		clients = source.clients.map {
			AppGroupQuotaClient($0, publicationTime: publicationTime, delivered: origin.facts != nil)
		}
		removeUnreadIdentityPlans()
	}

	/// What the authorized publication says, read back from its own files.
	init(authorized clients: [AppGroupQuotaClient], reading: Bool, selectedClients: [String]?) {
		self.init(available: true, reading: reading, selectedClients: selectedClients.map(Self.allowedSelection),
			clients: clients, origin: AppGroupQuotaOrigin(kind: .authorized))
	}

	private mutating func removeUnreadIdentityPlans() {
		for index in clients.indices {
			if case .record = quotaAccess(for: clients[index].client) { continue }
			clients[index].removeIdentityPlan()
		}
	}

	mutating func removeExpiredIdentityPlans(at publicationTime: Date) {
		for index in clients.indices {
			switch origin.kind {
			case .legacy: clients[index].removeExpiredIdentityPlan(at: publicationTime)
			case .delivered: clients[index].removeUnprovenSignIn(at: publicationTime)
			case .authorized: break
			}
		}
	}
	/// Old snapshots establish access only through an actual same-client record.
	func quotaAccess(for client: String) -> AppGroupQuotaAccess {
		guard available else { return .unavailable }
		guard reading else { return .notRead }
		if let selectedClients, !selectedClients.contains(client) { return .notSelected }
		guard let record = clients.first(where: { $0.client == client }) else { return .unavailable }
		if record.failure == .probeDisabled || record.applicableReason == .probeDisabled { return .notRead }
		return .record(record)
	}

	fileprivate static func allowedSelection(_ clients: [String]) -> [String] {
		DesktopSubscriptionClientV1.supportedClients.filter(clients.contains)
	}

	enum CodingKeys: String, CodingKey { case available, reading, clients, selectedClients = "selected_clients" }
	public init(from decoder: Decoder) throws {
		let c = try decoder.container(keyedBy: CodingKeys.self)
		available = try c.decode(Bool.self, forKey: .available)
		reading = try c.decodeIfPresent(Bool.self, forKey: .reading) ?? true
		selectedClients = try c.decodeIfPresent([String].self, forKey: .selectedClients).map(Self.allowedSelection)
		clients = try c.decode([AppGroupQuotaClient].self, forKey: .clients)
		origin = AppGroupQuotaOrigin(kind: .legacy)
		removeUnreadIdentityPlans()
	}

	/// What `desktop-snapshot-v1.json` may hold. An extension that reads only
	/// that file cannot see a withdrawal, so figures that can be withdrawn are
	/// never written into it. Reading off discloses nothing and stays readable.
	var v1Slot: Self {
		if case .legacy = origin.kind { return self }
		let unread = reading ? [] : clients.map { AppGroupQuotaClient(withheld: $0.client, reason: .probeDisabled) }
		return Self(available: !reading, reading: reading, selectedClients: selectedClients, clients: unread, origin: origin)
	}

	/// The quota section of an earlier App as the new App writes it back. The
	/// file around it gets a new time, so what that App left to a comparison
	/// with the old one is settled here.
	func writtenBack(from written: Date?) -> Self {
		var copy = self
		for index in copy.clients.indices { copy.clients[index].settleSignIn(writtenAt: written) }
		return copy
	}

	/// What an earlier App left for the clients nothing was decided about yet.
	/// Each client's part ends with its own first figures or refusal and with
	/// nobody else's. Nil when no client is left.
	func leftOver(by decided: Set<String>) -> Self? {
		if decided.isEmpty { return self }
		let left = clients.filter { !decided.contains($0.client) && DesktopSubscriptionClientV1.supportedClients.contains($0.client) }
		return left.isEmpty ? nil : Self(available: available, reading: reading, selectedClients: selectedClients, clients: left, origin: origin)
	}

	/// The same section after what the new App has learnt about these clients.
	func revised(_ revisions: [String: AppGroupQuotaRevision]) -> Self {
		var copy = self
		for index in copy.clients.indices {
			if let revision = revisions[copy.clients[index].client] { copy.clients[index].revise(revision) }
		}
		return copy
	}

	/// The clients whose figures this section shows.
	var recordsWithFigures: [String: AppGroupQuotaClient] {
		Dictionary(clients.compactMap { client in
			if case let .record(record) = quotaAccess(for: client.client), !record.readableWindows.isEmpty { (client.client, record) } else { nil }
		}, uniquingKeysWith: { first, _ in first })
	}

	private init(available: Bool, reading: Bool, selectedClients: [String]?, clients: [AppGroupQuotaClient], origin: AppGroupQuotaOrigin) {
		(self.available, self.reading, self.selectedClients, self.clients, self.origin) = (available, reading, selectedClients, clients, origin)
	}
}

/// Where a quota section came from, which decides how it may be stored. It is
/// not part of what the section says, so it takes no part in equality.
struct AppGroupQuotaOrigin: Equatable, Sendable {
	enum Kind: Sendable {
		/// Figures without delivery facts, from before they could be
		/// withdrawn. The App takes none of these from a helper.
		case legacy
		/// Read back from the authorized publication.
		case authorized
		case delivered(AppGroupQuotaFacts)
	}

	let kind: Kind
	var facts: AppGroupQuotaFacts? { if case let .delivered(facts) = kind { facts } else { nil } }

	init(kind: Kind) { self.kind = kind }

	init(_ source: DesktopSubscriptionSnapshotV1) {
		// A failure and reading off mean the same whichever producer says so.
		kind = source.delivery == nil && source.available && source.reading ? .legacy : .delivered(AppGroupQuotaFacts(source))
	}

	static func == (_: Self, _: Self) -> Bool { true }
}

struct AppGroupQuotaSettings: Equatable, Sendable {
	let reading: Bool
	let selectedClients: [String]?
}

/// What the publisher decides by. Held by the App only and never encoded.
struct AppGroupQuotaFacts: Sendable {
	enum Return: Equatable, Sendable {
		case snapshot(generation: Int64, sequence: Int64, rejectedThrough: Int64?)
		case withdrawal(DesktopQuotaWithdrawalV1)
		/// Not evidence of anything: the published figures stay.
		case failure
	}

	/// Nil when the section itself could not be read.
	let settings: AppGroupQuotaSettings?
	let root: String?
	let transaction: DesktopQuotaTransactionV1?
	let returns: [String: Return]
	/// What the clients' own snapshots say apart from their figures.
	let reports: [String: AppGroupQuotaReport]

	init(_ source: DesktopSubscriptionSnapshotV1) {
		settings = source.available ? .init(reading: source.reading,
			selectedClients: source.selectedClients.map(AppGroupSubscriptionV1.allowedSelection)) : nil
		root = source.delivery?.root
		transaction = source.delivery?.transaction ?? source.projection.value.map {
			.init(coreEpoch: $0.coreEpoch, revision: $0.revision, boot: $0.boot, mono: $0.mono)
		}
		reports = Dictionary(source.clients.compactMap { client in
			guard case let .snapshot(record) = source.quotaReturn(for: client.client) else { return nil }
			return (client.client, AppGroupQuotaReport(record))
		}, uniquingKeysWith: { first, _ in first })
		returns = Dictionary(uniqueKeysWithValues: DesktopSubscriptionClientV1.supportedClients.map { client in
			switch source.quotaReturn(for: client) {
			case let .snapshot(record):
				(client, .snapshot(generation: record.delivery?.generation ?? 0, sequence: record.delivery?.sequence ?? 0,
					rejectedThrough: record.delivery?.rejectedThrough))
			case let .withdrawal(withdrawal):
				(client, .withdrawal(withdrawal))
			case .transportFailure: (client, .failure)
			}
		})
	}
}

/// What becomes of a client's old record when the new App learns something about
/// it without a reading that could replace the figures. Those stay.
struct AppGroupQuotaRevision: Sendable {
	enum Loss: Int, Sendable {
		/// The account has another plan now.
		case plan
		/// Whose figures they are can no longer be confirmed.
		case account
	}
	/// What was lost stays lost.
	var loss: Loss?
	/// How the last update went: null when it worked, absent when none ran.
	var failure = WireField<DesktopQuotaReasonV1>.absent

	mutating func follow(_ next: Self) {
		if let lost = next.loss, lost.rawValue > loss?.rawValue ?? -1 { loss = lost }
		if next.failure != .absent { failure = next.failure }
	}
}

/// What one snapshot says about the account, the plan and the last update. Held
/// by the App only.
struct AppGroupQuotaReport: Sendable {
	/// The current sign-in, as masked by the producer.
	let current: String?
	/// The last one read, where it is no longer current.
	private let last: String?
	/// The account was asked for and could not be confirmed. Not having asked
	/// yet says nothing.
	private let unconfirmed: Bool
	/// The quota side's own plan. Empty when its sources disagree, nil when
	/// none is reported.
	private let plan, rawPlan: String?
	/// The plan of a current sign-in, when it was read and until when it counts.
	private let signInPlan: (name: String, readAt: Date, until: Date)?
	private let failure: WireField<DesktopQuotaReasonV1>

	init(_ source: DesktopSubscriptionClientV1) {
		// Projected for storage first, which keeps nothing but a masked address
		// of a current sign-in.
		current = AppGroupQuotaClient(source, publicationTime: .distantPast).identity.value?.emailMasked.value
		let identity = source.identity.value, identified = identity?.state == .identified
		last = identified && identity?.freshness != .current ? identity?.emailMasked.value : nil
		let neverAsked = identity?.state == .unknown && [nil, .neverProbed].contains(identity?.unknownReason.value) && identity?.failure.value == nil
		unconfirmed = if source.applicableReason == .routeUnknown || !source.windows.isEmpty && !source.attributionConfirmed {
			true
		} else if neverAsked {
			false
		} else if let identity {
			!identified || identity.freshness == .current && current == nil || ![nil, .same].contains(source.delivery?.comparison)
		} else {
			// Codex and Claude always say how their sign-in stands, unless the
			// producer withheld it. Antigravity may never have named one.
			source.client != "antigravity"
		}
		func name(_ plan: DesktopPlanDisplayV1?) -> String? {
			switch plan?.state {
			case nil, .missing: nil
			case .known, .rawOnly: plan?.shortName.value
			case .conflict, .unrecognized: ""
			}
		}
		plan = name(source.planDisplay.value)
		signInPlan = if identified, let identity, identity.freshness == .current, let name = name(identity.planDisplay.value),
			let readAt = identity.observedAt.value.flatMap(AppGroupQuotaClient.timestamp),
			let until = identity.currentUntil.value.flatMap(AppGroupQuotaClient.timestamp) { (name, readAt, until) } else { nil }
		rawPlan = source.plan
		// While the route cannot be read, saying nothing is not a success.
		failure = switch source.failure {
		case .neverProbed, .probeDisabled: .absent
		case nil: source.applicableReason == .routeUnknown ? .absent : .null
		case let reason?: .value(reason)
		}
	}

	func revision(of old: AppGroupQuotaClient, at time: Date) -> AppGroupQuotaRevision {
		.init(loss: loss(of: old, at: time), failure: failure)
	}

	private func loss(of old: AppGroupQuotaClient, at time: Date) -> AppGroupQuotaRevision.Loss? {
		let account = old.identity.value?.emailMasked.value
		if unconfirmed || current != nil && current != account || last != nil && account != nil && last != account { return .account }
		// An old file without the displayed plan holds the vendor's raw one.
		let (shown, now) = old.planDisplay == .absent && old.plan != nil ? (old.plan, rawPlan) : (old.planName, plan ?? currentSignInPlan(after: old, at: time))
		return shown != nil && now != nil && shown != now ? .plan : nil
	}

	/// The quota side's plan comes first, as the Widget shows it. A sign-in's
	/// tells of a change only while it is current, and not when the quota side
	/// named its own later than the sign-in was read.
	private func currentSignInPlan(after old: AppGroupQuotaClient, at time: Date) -> String? {
		guard let signInPlan, time < signInPlan.until else { return nil }
		if old.eligibleIdentityPlan == nil, let read = old.observedAt.flatMap(AppGroupQuotaClient.timestamp), signInPlan.readAt <= read { return nil }
		return signInPlan.name
	}
}

enum AppGroupQuotaAccess: Equatable, Sendable {
	case unavailable
	case notRead
	case notSelected
	case record(AppGroupQuotaClient)
}

struct AppGroupQuotaWindow: Codable, Equatable, Sendable {
	let key: String
	let label: String?
	let windowMinutes: Int?
	let windowMinutesReason: DesktopQuotaReasonV1?
	let usedPercent: Double?
	let resetsAt: String?
	let resetsAtReason: DesktopQuotaReasonV1?
	let observedAt: String?
	let source: DesktopQuotaSourceV1?
	let shared: Bool?
	/// The producer's own marks and plan for this window. Nil in a legacy file.
	let display: DesktopQuotaWindowDisplayV1?

	init(_ window: DesktopSubscriptionWindowV1, client: String) {
		key = window.key
		label = window.label
		windowMinutes = window.windowMinutes
		windowMinutesReason = window.windowMinutesReason
		usedPercent = window.usedPercent
		resetsAt = window.resetsAt
		resetsAtReason = window.resetsAtReason
		observedAt = window.observedAt
		source = window.source
		shared = window.shared ?? DesktopSubscriptionWindowV1.legacyShared(key: key, client: client)
		display = window.display
	}

	func isShared(for client: String) -> Bool {
		shared ?? DesktopSubscriptionWindowV1.legacyShared(key: key, client: client)
	}

	enum CodingKeys: String, CodingKey {
		case key, label, source, shared, display
		case windowMinutes = "window_minutes", windowMinutesReason = "window_minutes_reason"
		case usedPercent = "used_percent", resetsAt = "resets_at", resetsAtReason = "resets_at_reason", observedAt = "observed_at"
	}

	init(from decoder: Decoder) throws {
		let c = try decoder.container(keyedBy: CodingKeys.self)
		key = try c.decode(String.self, forKey: .key)
		label = try c.decodeIfPresent(String.self, forKey: .label)
		windowMinutes = try c.decodeIfPresent(Int.self, forKey: .windowMinutes)
		windowMinutesReason = try c.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .windowMinutesReason)
		usedPercent = decodeQuotaPercent(c, .usedPercent)
		resetsAt = try decodeQuotaTimestamp(c, .resetsAt)
		resetsAtReason = try c.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .resetsAtReason)
		observedAt = try decodeQuotaTimestamp(c, .observedAt)
		source = try c.decodeIfPresent(DesktopQuotaSourceV1.self, forKey: .source)
		shared = try c.decodeIfPresent(Bool.self, forKey: .shared)
		display = try c.decodeIfPresent(DesktopQuotaWindowDisplayV1.self, forKey: .display)
	}

	func encode(to encoder: Encoder) throws {
		var c = encoder.container(keyedBy: CodingKeys.self)
		try c.encode(key, forKey: .key)
		try c.encodeIfPresent(label, forKey: .label)
		try c.encodeIfPresent(windowMinutes, forKey: .windowMinutes)
		try c.encodeIfPresent(windowMinutesReason, forKey: .windowMinutesReason)
		try c.encode(usedPercent, forKey: .usedPercent)
		try c.encodeIfPresent(resetsAt, forKey: .resetsAt)
		try c.encodeIfPresent(resetsAtReason, forKey: .resetsAtReason)
		try c.encodeIfPresent(observedAt, forKey: .observedAt)
		try c.encodeIfPresent(source, forKey: .source)
		try c.encodeIfPresent(shared, forKey: .shared)
		try c.encodeIfPresent(display, forKey: .display)
	}
}

struct AppGroupQuotaClient: Codable, Equatable, Sendable {
	let client: String
	let applicable: Bool
	let applicableReason: DesktopQuotaReasonV1?
	let source: DesktopQuotaSourceV1?
	let observedAt: String?
	let stale: Bool
	private(set) var attributionConfirmed: Bool
	private(set) var plan: String?
	let planReason: DesktopQuotaReasonV1?
	let windows: [AppGroupQuotaWindow]
	let tightestWindowKey: String?
	let observedResetAt: String?
	private(set) var failure: DesktopQuotaReasonV1?
	private(set) var planDisplay: WireField<Plan>
	let quotaContext: WireField<Context>
	private(set) var identity: WireField<Identity>

	struct Plan: Codable, Equatable, Sendable {
		let state: DesktopPlanDisplayV1.State
		let shortName: WireField<String>
		enum CodingKeys: String, CodingKey { case state, shortName = "short_name" }
	}
	struct Context: Codable, Equatable, Sendable {
		let reason: DesktopQuotaContextV1.Reason
	}
	struct Identity: Codable, Equatable, Sendable {
		let state: DesktopQuotaIdentityV1.State
		let freshness: DesktopQuotaIdentityV1.Freshness
		fileprivate(set) var currentUntil, emailMasked: WireField<String>
		fileprivate(set) var quotaAssociation: WireField<DesktopQuotaIdentityV1.Association>
		/// The signed-in plan, kept only where a Widget may show it: a single
		/// displayable value of a confirmed, current sign-in whose quota has a window.
		/// Older Widgets ignore it.
		var plan: WireField<Plan> = .absent
		enum CodingKeys: String, CodingKey {
			case state, freshness, currentUntil = "current_until", emailMasked = "email_masked"
			case quotaAssociation = "quota_association", plan = "plan_display"
		}

		func safeForStorage() -> Self {
			var email = emailMasked
			if let value = email.value {
				// Reject a full address mistakenly supplied in email_masked. Never
				// attempt to construct a mask or restore historical identity.
				let parts = value.split(separator: "@", omittingEmptySubsequences: false)
				let local = parts.first ?? ""
				let valid = value.rangeOfCharacter(from: .whitespacesAndNewlines.union(.controlCharacters)) == nil &&
					parts.count == 2 && parts[1].contains(".") && !parts[1].hasPrefix(".") && !parts[1].hasSuffix(".") &&
					(local == "***" || local.dropFirst() == "***" || local.dropFirst().dropLast() == "***")
				if state != .identified || freshness != .current || !valid { email = .null }
			}
			// claude-local-quota A13: Claude's quota_association is tri-state
			// like Codex's, so it is stored and read for both clients.
			let association: WireField<DesktopQuotaIdentityV1.Association> =
				quotaAssociation.value == .unrecognized ? .null : quotaAssociation
			return Self(state: state, freshness: freshness, currentUntil: currentUntil,
				emailMasked: email, quotaAssociation: association, plan: plan)
		}
	}

	init(_ source: DesktopSubscriptionClientV1, publicationTime: Date, delivered: Bool = false) {
		client = source.client
		applicable = source.applicable
		applicableReason = source.applicableReason
		self.source = source.source
		observedAt = source.observedAt
		stale = source.stale
		attributionConfirmed = source.attributionConfirmed
		plan = source.plan
		planReason = source.planReason
		windows = source.windows.map { AppGroupQuotaWindow($0, client: source.client) }
		tightestWindowKey = source.tightestWindowKey
		observedResetAt = source.observedResetAt
		failure = source.failure
		planDisplay = source.planDisplay.project { Plan(state: $0.state, shortName: $0.shortName) }
		quotaContext = source.quotaContext.project { Context(reason: $0.reason) }
		// Neither an unsafe quota plan nor two raw values survive into the stored form.
		let unsafe = source.planDisplay.value?.reason.value == .unsafeValue
		identity = source.identity.project {
			Identity(state: $0.state, freshness: $0.freshness, currentUntil: $0.currentUntil,
				emailMasked: $0.emailMasked, quotaAssociation: $0.quotaAssociation, plan: unsafe ? .absent : Self.singlePlan($0.planDisplay))
				.safeForStorage()
		}
		removeIneligibleIdentityPlan()
		if delivered { removeUnprovenSignIn(at: publicationTime) } else { removeExpiredIdentityPlan(at: publicationTime) }
	}

	/// A client whose figures were withdrawn: the reason and nothing else.
	init(withheld client: String, reason: DesktopQuotaWithdrawalV1.Reason) {
		self.client = client
		let discarded: DesktopQuotaContextV1.Reason?
		(applicable, applicableReason, discarded, failure) = switch reason {
		case .contextChanged: (true, nil, .contextChanged, nil)
		case .signedOut: (true, nil, .signedOut, nil)
		case .identityKeyReset: (true, nil, .identityKeyReset, nil)
		case .unrecognized: (true, nil, .unrecognized, nil)
		case .nonSubscription: (false, .nonSubscription, nil, nil)
		case .notOfficial: (false, .notOfficial, nil, nil)
		case .routeConflict: (false, .routeConflict, nil, nil)
		case .routeUnknown: (false, .routeUnknown, nil, nil)
		case .probeDisabled, .notSelected: (true, nil, nil, .probeDisabled)
		}
		quotaContext = discarded.map { .value(Context(reason: $0)) } ?? .null
		(source, observedAt, plan, planReason, tightestWindowKey, observedResetAt) = (nil, nil, nil, nil, nil, nil)
		(stale, attributionConfirmed, windows) = (false, false, [])
		(planDisplay, identity) = (.null, .null)
	}

	/// The sign-in's plan where it may stand in for the quota side's, for the
	/// writer, the reader and the Widget alike: one displayable value of a
	/// confirmed, current sign-in, beside undiscarded quota windows that are read
	/// and have no plan of their own. Its deadline is checked apart, against each clock.
	var eligibleIdentityPlan: Plan? {
		guard applicable, failure != .probeDisabled, quotaContext.value == nil, !windows.isEmpty, Self.allowsIdentityPlan(planDisplay, legacy: plan),
			let identity = identity.value, identity.state == .identified, identity.freshness == .current,
			identity.quotaAssociation.value == .confirmed, let plan = identity.plan.value,
			plan.state == .known || plan.state == .rawOnly, plan.shortName.value?.isEmpty == false
		else { return nil }
		return plan
	}

	/// Quota and its attribution belong to the current record together.
	var readableWindows: [AppGroupQuotaWindow] {
		guard applicable, failure != .probeDisabled, quotaContext.value == nil else { return [] }
		return windows
	}

	/// Whether this is still the record something was learnt about. What was
	/// learnt changes neither the windows nor the address beside them.
	func holdsSameFigures(as other: Self) -> Bool {
		windows == other.windows && identity.value?.emailMasked.value == other.identity.value?.emailMasked.value
	}

	var shownLoginDeadline: Date? {
		showsDatedLogin ? identity.value?.currentUntil.value.flatMap(Self.timestamp) : nil
	}

	/// Whether an earlier App's sign-in is shown while it is current.
	var showsDatedLogin: Bool {
		guard applicable, failure != .probeDisabled,
			let identity = identity.value, identity.state == .identified, identity.freshness == .current,
			identity.emailMasked.value != nil else { return false }
		// The producer projects only the current generation's identity,
		// even when a prior generation's invalidation is still reported.
		if let context = quotaContext.value { return windows.isEmpty && context.reason != .unrecognized }
		return !readableWindows.isEmpty
	}

	/// The deadline a Widget withdraws the shown sign-in or its plan at.
	var shownSignInDeadline: Date? {
		shownLoginDeadline ?? (eligibleIdentityPlan == nil ? nil : identity.value?.currentUntil.value.flatMap(Self.timestamp))
	}

	/// The plan beside the windows: the quota side's, else the sign-in's.
	var planName: String? {
		if planDisplay == .absent, let plan { return plan }
		if let plan = planDisplay.value, plan.state == .known || plan.state == .rawOnly, let name = plan.shortName.value { return name }
		return eligibleIdentityPlan?.shortName.value
	}

	private mutating func removeIneligibleIdentityPlan() {
		if eligibleIdentityPlan == nil { removeIdentityPlan() }
	}

	mutating func removeIdentityPlan() {
		guard var value = identity.value, value.plan != .absent else { return }
		value.plan = .absent
		identity = .value(value)
	}

	/// A card is signed as a whole. Unless the sign-in is current now and every
	/// window was read under it, the login, the plans and the confirmation all
	/// go and the figures stay. A current sign-in without windows may stand alone.
	mutating func removeUnprovenSignIn(at publicationTime: Date) {
		if let value = identity.value, value.state == .identified, value.freshness == .current,
			let until = value.currentUntil.value.flatMap(Self.timestamp), publicationTime < until,
			windows.allSatisfy({ $0.display?.attributed == true }) { return }
		removeAttribution()
		guard var value = identity.value else { return }
		value.emailMasked = .null
		identity = .value(value)
	}

	private mutating func removePlan() {
		plan = nil
		if planDisplay.value != nil { planDisplay = .null }
		removeIdentityPlan()
	}

	private mutating func removeAttribution() {
		removePlan()
		attributionConfirmed = false
		guard var value = identity.value, value.quotaAssociation.value == .confirmed else { return }
		value.quotaAssociation = .value(.unconfirmed)
		identity = .value(value)
	}

	/// Changes the record of an earlier App. Unconfirmed figures are shown
	/// without the masked address; it stays in the file only to recognize that
	/// another account signed in later, which ends them.
	fileprivate mutating func revise(_ revision: AppGroupQuotaRevision) {
		if revision.failure != .absent { failure = revision.failure.value }
		guard let loss = revision.loss else { return }
		guard loss == .account else { return removePlan() }
		removeAttribution()
		guard windows.isEmpty, var value = identity.value else { return }
		value.emailMasked = .null
		identity = .value(value)
	}

	/// As the Widget may keep it. The Widget shows what was published for as
	/// long as it stands, so it is given no deadline to withdraw the login at.
	var published: Self {
		guard var value = identity.value else { return self }
		value.currentUntil = .absent
		var copy = self
		copy.identity = .value(value)
		return copy
	}

	/// An earlier App always wrote `current_until`, if only as null. Without
	/// it, the sign-in is known to have been current when that App wrote it.
	mutating func settleSignIn(writtenAt written: Date?) {
		guard var value = identity.value, let written,
			let until = value.currentUntil.value.flatMap(Self.timestamp), written < until else { return }
		value.currentUntil = .absent
		identity = .value(value)
	}

	mutating func removeExpiredIdentityPlan(at publicationTime: Date) {
		guard var value = identity.value, value.plan.value != nil else { return }
		if let until = value.currentUntil.value.flatMap(Self.timestamp), publicationTime < until { return }
		value.plan = .absent
		identity = .value(value)
	}

	enum CodingKeys: String, CodingKey {
		case client, applicable, source, stale, plan, windows, failure, identity
		case applicableReason = "applicable_reason", observedAt = "observed_at", attributionConfirmed = "attribution_confirmed"
		case planReason = "plan_reason", tightestWindowKey = "tightest_window_key", observedResetAt = "observed_reset_at"
		case planDisplay = "plan_display", quotaContext = "quota_context"
	}

	// A conflict still belongs to the quota side and prevents fallback.
	private static func allowsIdentityPlan(_ quotaPlan: WireField<Plan>, legacy: String?) -> Bool {
		switch quotaPlan {
		case .absent: legacy == nil
		case .null: true
		case let .value(plan): plan.state == .missing
		}
	}

	/// A plan shown as one value: not missing, not a disagreement, not two raw
	/// values that must be read together.
	private static func singlePlan(_ field: WireField<DesktopPlanDisplayV1>) -> WireField<Plan> {
		guard let plan = field.value, plan.state == .known || plan.state == .rawOnly,
			let short = plan.shortName.value, !short.isEmpty,
			!(plan.source == .claudeLocalConfig && plan.state == .rawOnly && plan.raw.count > 1)
		else { return .absent }
		return .value(Plan(state: plan.state, shortName: plan.shortName))
	}

	static func timestamp(_ raw: String) -> Date? {
		guard raw.range(of: #"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})\z"#,
			options: .regularExpression) != nil else { return nil }
		return DesktopTimestamp.date(from: raw)
	}

	init(from decoder: Decoder) throws {
		let c = try decoder.container(keyedBy: CodingKeys.self)
		let name = try c.decode(String.self, forKey: .client)
		guard DesktopSubscriptionClientV1.supportedClients.contains(name) else {
			throw DecodingError.dataCorruptedError(forKey: .client, in: c, debugDescription: "Unknown quota client")
		}
		client = name
		applicable = try c.decode(Bool.self, forKey: .applicable)
		applicableReason = try c.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .applicableReason)
		source = try c.decodeIfPresent(DesktopQuotaSourceV1.self, forKey: .source)
		func observation(_ key: CodingKeys) throws -> String? {
			guard let raw = try c.decodeIfPresent(String.self, forKey: key) else { return nil }
			guard Self.timestamp(raw) != nil else {
				throw DecodingError.dataCorruptedError(forKey: key, in: c, debugDescription: "Invalid quota timestamp")
			}
			return raw
		}
		observedAt = try observation(.observedAt)
		stale = try c.decode(Bool.self, forKey: .stale)
		attributionConfirmed = try c.decode(Bool.self, forKey: .attributionConfirmed)
		plan = try c.decodeIfPresent(String.self, forKey: .plan)
		planReason = try c.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .planReason)
		windows = try c.decode([AppGroupQuotaWindow].self, forKey: .windows)
		tightestWindowKey = try c.decodeIfPresent(String.self, forKey: .tightestWindowKey)
		if let key = tightestWindowKey, !windows.contains(where: { $0.key == key }) {
			throw DecodingError.dataCorruptedError(forKey: .tightestWindowKey, in: c, debugDescription: "Unknown window")
		}
		observedResetAt = try observation(.observedResetAt)
		failure = try c.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .failure)
		planDisplay = try c.decode(WireField<Plan>.self, forKey: .planDisplay)
		quotaContext = try c.decode(WireField<Context>.self, forKey: .quotaContext)
		identity = try c.decode(WireField<Identity>.self, forKey: .identity).project { $0.safeForStorage() }
		removeIneligibleIdentityPlan()
	}
}

private extension WireField {
	func project<U>(_ transform: (T) -> U) -> WireField<U> {
		switch self {
		case .absent: .absent
		case .null: .null
		case let .value(v): .value(transform(v))
		}
	}
}

// Codable synthesis uses these overloads even for optional members inside
// the compact plan and identity objects: a missing key is not JSON null.
private extension KeyedDecodingContainer {
	func decode<T>(_ type: WireField<T>.Type, forKey key: Key) throws -> WireField<T> {
		guard contains(key) else { return .absent }
		return try decodeNil(forKey: key) ? .null : .value(decode(T.self, forKey: key))
	}
}
private extension KeyedEncodingContainer {
	mutating func encode<T>(_ field: WireField<T>, forKey key: Key) throws {
		switch field {
		case .absent: break
		case .null: try encodeNil(forKey: key)
		case let .value(value): try encode(value, forKey: key)
		}
	}
}

public enum AppGroupSnapshotByteReadError: Error, Equatable, Sendable {
	case missing
	case unsafeFile
	case oversized
	case unreadable
}

public enum AppGroupSnapshotBytes {
	public static let maximumBytes = 8 * 1024 * 1024
	private static let readChunkBytes = 64 * 1024

	public static func readBounded(at url: URL) throws -> Data {
		try readBounded(at: url, afterLstat: {})
	}

	static func readBounded(
		at url: URL,
		afterLstat: () throws -> Void
	) throws -> Data {
		var pathStatus = stat()
		guard lstat(url.path, &pathStatus) == 0 else {
			throw errno == ENOENT ? AppGroupSnapshotByteReadError.missing : .unreadable
		}
		guard isRegular(pathStatus), pathStatus.st_size <= off_t(maximumBytes) else {
			throw isRegular(pathStatus) ? AppGroupSnapshotByteReadError.oversized : .unsafeFile
		}
		try afterLstat()

		let descriptor = open(url.path, O_RDONLY | O_NOFOLLOW)
		guard descriptor >= 0 else {
			throw errno == ENOENT ? AppGroupSnapshotByteReadError.missing : .unreadable
		}
		defer { close(descriptor) }

		var openedStatus = stat()
		guard fstat(descriptor, &openedStatus) == 0 else {
			throw AppGroupSnapshotByteReadError.unreadable
		}
		guard isRegular(openedStatus), openedStatus.st_size <= off_t(maximumBytes) else {
			throw isRegular(openedStatus) ? AppGroupSnapshotByteReadError.oversized : .unsafeFile
		}
		guard pathStatus.st_dev == openedStatus.st_dev,
			pathStatus.st_ino == openedStatus.st_ino
		else {
			throw AppGroupSnapshotByteReadError.unsafeFile
		}

		var bytes = Data()
		bytes.reserveCapacity(min(Int(openedStatus.st_size), maximumBytes))
		var buffer = [UInt8](repeating: 0, count: readChunkBytes)
		while bytes.count <= maximumBytes {
			let remaining = maximumBytes + 1 - bytes.count
			let count = buffer.withUnsafeMutableBytes { rawBuffer in
				Darwin.read(descriptor, rawBuffer.baseAddress, min(rawBuffer.count, remaining))
			}
			guard count >= 0 else {
				throw AppGroupSnapshotByteReadError.unreadable
			}
			guard count > 0 else { break }
			bytes.append(buffer, count: count)
			if bytes.count > maximumBytes {
				throw AppGroupSnapshotByteReadError.oversized
			}
		}

		var finalStatus = stat()
		guard fstat(descriptor, &finalStatus) == 0 else {
			throw AppGroupSnapshotByteReadError.unreadable
		}
		guard isRegular(finalStatus) else {
			throw AppGroupSnapshotByteReadError.unsafeFile
		}
		guard finalStatus.st_size <= off_t(maximumBytes) else {
			throw AppGroupSnapshotByteReadError.oversized
		}
		guard finalStatus.st_size == openedStatus.st_size,
			finalStatus.st_size == off_t(bytes.count)
		else {
			throw AppGroupSnapshotByteReadError.unreadable
		}
		return bytes
	}

	private static func isRegular(_ status: stat) -> Bool {
		(status.st_mode & S_IFMT) == S_IFREG
	}
}

// MARK: Authorized quota publication

/// The files beside `desktop-snapshot-v1.json` that carry quota. The App alone
/// writes them, under the exclusive lock; the lock file is never replaced.
///
/// - One draft per client and publication. A draft shows nothing by itself.
/// - The receipts name, per client, the one draft that may be shown. Replacing
///   them is the single step that shows a new draft or withdraws an old one.
/// - The fault slots are written in place, so a withdrawal can still be
///   signalled when no file in the directory can be replaced.
enum AppGroupQuotaFile {
	static let receipts = "quota-visibility-v1.json"
	static let faults = "quota-delivery-fault-v1"
	static let lock = "quota-authorization-v1.lock"
	static let draftPrefix = "quota-snapshot-v1."
	/// Refusals that could not be written to the receipts yet.
	static let pendingPrefix = "quota-pending-v1."
	static let maximumBytes = 1024 * 1024
	static let lockWait: TimeInterval = 0.5

	static func draft(_ client: String, _ publicationID: UInt64) -> String { "\(draftPrefix)\(client).\(publicationID).json" }

	static func publicationID(ofDraft name: String) -> UInt64? {
		let parts = name.split(separator: ".", omittingEmptySubsequences: false)
		guard name.hasPrefix(draftPrefix), parts.count == 4, parts[3] == "json" else { return nil }
		return UInt64(parts[2])
	}
}

struct AppGroupQuotaReceipts: Codable, Equatable, Sendable {
	/// Only digests of the producer's root and boot identifiers leave the App.
	struct Position: Codable, Equatable, Sendable {
		var root: String?
		var epoch, revision: Int64?
		var boot: String?
		var mono: Int64?

		func changesContext(from old: Self) -> Bool {
			if let root, let previous = old.root, root != previous { return true }
			return epoch != nil && old.epoch != nil && epoch != old.epoch
		}

		/// A remembered context can become current again after a new, verified
		/// read. Its revision cannot roll back, and mono is comparable only
		/// within a boot. With no comparable stamps, require a newer revision
		/// or evidence of a different boot.
		func followsRetirement(_ old: Self) -> Bool {
			guard let revision, let previous = old.revision, revision >= previous else { return false }
			if let boot, let prior = old.boot {
				if boot != prior { return true }
				if let mono, let last = old.mono { return mono > last }
			}
			return revision > previous
		}

		/// A different device number after a reboot can change the root
		/// digest without replacing the database. A filesystem restore can
		/// also preserve the epoch, but its older revision is a new scope.
		func continuesAcrossDeviceChange(from old: Self) -> Bool {
			guard let epoch, let revision, let prior = old.revision,
				let boot, let oldBoot = old.boot else { return false }
			return epoch == old.epoch && boot != oldBoot && revision >= prior
		}

		func predates(_ current: Self, allowEqual: Bool) -> Bool {
			guard let boot, boot == current.boot, let mono, let last = current.mono else { return false }
			return allowEqual ? mono < last : mono <= last
		}
	}

	struct Entry: Codable, Equatable, Sendable {
		var publicationID: UInt64 = 0
		/// Grows with every withdrawal and never goes back.
		var withdrawalSequence: UInt64 = 0
		var allowed = false
		/// Why the client shows nothing. Nil while a draft is allowed.
		var reason: DesktopQuotaWithdrawalV1.Reason?
		var position = Position()
		struct PreviousRoot: Codable, Equatable, Sendable {
			let position: Position
			let generation, sequence: Int64
			let rejectedThrough: Int64?
		}
		var retiredRoots: [String: PreviousRoot] = [:]
		var permanent = false
		var generation: Int64 = 0
		var sequence: Int64 = 0
		var rejectedThrough: Int64?

		private static func contextKey(_ position: Position) -> String? {
			guard let root = position.root, let epoch = position.epoch else { return nil }
			return "\(root):\(epoch)"
		}

		private func retiredContext(_ next: Position) -> PreviousRoot? {
			if let key = Self.contextKey(next), let previous = retiredRoots[key] { return previous }
			if let root = next.root, let previous = retiredRoots[root], previous.position.epoch == next.epoch {
				return previous
			}
			return nil
		}

		func accepts(_ next: Position) -> Bool {
			if next.changesContext(from: position) {
				let previous = retiredContext(next)
				guard !next.predates(position, allowEqual: previous == nil) else { return false }
				return previous.map { next.followsRetirement($0.position) } ?? true
			}
			if let revision = next.revision, let old = position.revision, revision != old { return revision > old }
			if next.boot == position.boot, let mono = next.mono, let old = position.mono { return mono >= old }
			return true
		}

		/// Older publishers accidentally fenced sequence zero after a
		/// committed Antigravity withdrawal. This client has no sequence
		/// fence at zero. The receipt still denies its original draft.
		func sequenceFloor(for client: String) -> Int64? {
			if client == "antigravity", rejectedThrough == 0 { return nil }
			return rejectedThrough
		}

		mutating func advance(to next: Position) {
			if next.changesContext(from: position) {
				let previous = retiredContext(next)
				if let key = Self.contextKey(next) { retiredRoots.removeValue(forKey: key) }
				if let root = next.root, retiredRoots[root]?.position.epoch == next.epoch {
					retiredRoots.removeValue(forKey: root)
				}
				let old = PreviousRoot(position: position, generation: generation, sequence: sequence, rejectedThrough: rejectedThrough)
				if let key = Self.contextKey(position) { retiredRoots[key] = old }
				if let root = position.root, root != next.root { retiredRoots[root] = old }
				position = next
				generation = 0
				sequence = 0
				rejectedThrough = nil
				permanent = false
				if let previous, previous.position.epoch == next.epoch {
					generation = previous.generation
					sequence = previous.sequence
					rejectedThrough = previous.rejectedThrough
				}
				if next.continuesAcrossDeviceChange(from: old.position) {
					if old.generation > generation {
						(generation, sequence, rejectedThrough) = (old.generation, old.sequence, old.rejectedThrough)
					} else if old.generation == generation {
						sequence = max(sequence, old.sequence)
						reject(through: old.rejectedThrough)
					}
				}
			} else {
				position.root = next.root ?? position.root
				position.epoch = next.epoch ?? position.epoch
				position.revision = next.revision ?? position.revision
				if let boot = next.boot {
					position.boot = boot
					position.mono = next.mono
				}
			}
		}

		mutating func reject(through value: Int64?) {
			if let value { rejectedThrough = max(rejectedThrough ?? value, value) }
		}

		/// Whether what is shown is still what `old` showed: ordinary updates
		/// or refusals since, but no figures approved after a refusal.
		func continues(_ old: Self) -> Bool {
			!position.changesContext(from: old.position) && generation == old.generation
				&& (!allowed || old.allowed && withdrawalSequence == old.withdrawalSequence)
		}

		enum CodingKeys: String, CodingKey {
			case allowed, reason, position, retiredRoots, permanent, generation, sequence
			case publicationID = "publication_id", withdrawalSequence = "withdrawal_sequence", rejectedThrough = "rejected_through"
		}
	}

	static let currentVersion = 1
	var formatVersion = Self.currentVersion
	var reading = true
	var selectedClients: [String]?
	var clients: [String: Entry] = [:]

	enum CodingKeys: String, CodingKey {
		case reading, clients, formatVersion = "format_version", selectedClients = "selected_clients"
	}

	/// Nil for bytes that are not a version this reader knows.
	static func decode(_ bytes: Data) -> Self? {
		guard let value = try? JSONDecoder().decode(Self.self, from: bytes), value.formatVersion == currentVersion else { return nil }
		return value
	}
}

struct AppGroupQuotaDraft: Codable, Equatable, Sendable {
	static let currentVersion = 1
	var formatVersion = Self.currentVersion
	let publicationID, withdrawalSequence: UInt64
	let client: AppGroupQuotaClient

	enum CodingKeys: String, CodingKey {
		case client, formatVersion = "format_version", publicationID = "publication_id", withdrawalSequence = "withdrawal_sequence"
	}

	/// Nil unless the bytes are the very draft `entry` names.
	static func decode(_ bytes: Data, client: String, entry: AppGroupQuotaReceipts.Entry) -> Self? {
		guard let value = try? JSONDecoder().decode(Self.self, from: bytes), value.formatVersion == currentVersion,
			value.client.client == client, value.publicationID == entry.publicationID,
			value.withdrawalSequence == entry.withdrawalSequence else { return nil }
		return value
	}
}

/// One fixed-width line per client, in `supportedClients` order:
/// client, state, publication ID, withdrawal sequence.
struct AppGroupQuotaFaults: Equatable, Sendable {
	enum State: Int, Sendable { case normal, withdrawalFailing, expired }
	struct Slot: Equatable, Sendable {
		var state = State.normal
		var publicationID: UInt64 = 0
		var withdrawalSequence: UInt64 = 0
	}

	static let slotBytes = 57
	static var fileBytes: Int { slotBytes * DesktopSubscriptionClientV1.supportedClients.count }
	private(set) var slots: [String: Slot] = [:]

	init() {}

	/// Nil for a file of another size. A line that cannot be read carries no
	/// signal: only an explicit mark withholds a publication.
	init?(_ bytes: Data) {
		guard bytes.count == Self.fileBytes else { return nil }
		for (index, client) in DesktopSubscriptionClientV1.supportedClients.enumerated() {
			let start = bytes.startIndex + index * Self.slotBytes
			let fields = String(decoding: bytes[start ..< start + Self.slotBytes], as: UTF8.self)
				.split(whereSeparator: \.isWhitespace)
			guard fields.count == 4, fields[0] == client, let state = Int(fields[1]).flatMap(State.init(rawValue:)),
				let publicationID = UInt64(fields[2]), let sequence = UInt64(fields[3]) else { continue }
			slots[client] = Slot(state: state, publicationID: publicationID, withdrawalSequence: sequence)
		}
	}

	static func offset(of client: String) -> Int? {
		DesktopSubscriptionClientV1.supportedClients.firstIndex(of: client).map { $0 * slotBytes }
	}

	static func line(_ client: String, _ slot: Slot) -> Data {
		func number(_ value: UInt64) -> String {
			let digits = String(value)
			return String(repeating: "0", count: 20 - digits.count) + digits
		}
		let name = client.padding(toLength: 12, withPad: " ", startingAt: 0)
		return Data("\(name) \(slot.state.rawValue) \(number(slot.publicationID)) \(number(slot.withdrawalSequence))\n".utf8)
	}

	static var empty: Data { DesktopSubscriptionClientV1.supportedClients.reduce(Data()) { $0 + line($1, Slot()) } }

	func marks(_ state: State, _ client: String, _ entry: AppGroupQuotaReceipts.Entry) -> Bool {
		let (next, overflow) = entry.withdrawalSequence.addingReportingOverflow(1)
		return !overflow && slots[client].map {
			$0.state == state && $0.publicationID == entry.publicationID && $0.withdrawalSequence == next
		} == true
	}
}

/// A verified private directory. Files are opened relative to it and checked
/// on the opened descriptor, so a concurrent replacement yields one complete
/// version instead of an error.
final class AppGroupQuotaDirectory {
	let descriptor: Int32

	init(_ url: URL) throws {
		descriptor = open(url.path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
		guard descriptor >= 0 else { throw errno == ENOENT ? AppGroupSnapshotByteReadError.missing : .unreadable }
		var status = stat()
		guard fstat(descriptor, &status) == 0 else { throw AppGroupSnapshotByteReadError.unreadable }
		guard Self.isPrivate(status, S_IFDIR) else { throw AppGroupSnapshotByteReadError.unsafeFile }
	}

	deinit { if descriptor >= 0 { close(descriptor) } }

	func read(_ name: String) throws -> Data {
		let file = openat(descriptor, name, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
		guard file >= 0 else {
			switch errno {
			case ENOENT: throw AppGroupSnapshotByteReadError.missing
			case ELOOP: throw AppGroupSnapshotByteReadError.unsafeFile
			default: throw AppGroupSnapshotByteReadError.unreadable
			}
		}
		defer { close(file) }
		return try Self.contents(of: file)
	}

	static func contents(of file: Int32) throws -> Data {
		var status = stat()
		guard fstat(file, &status) == 0 else { throw AppGroupSnapshotByteReadError.unreadable }
		// A file replaced after it was opened has no link left.
		guard isPrivate(status, S_IFREG), status.st_nlink <= 1 else { throw AppGroupSnapshotByteReadError.unsafeFile }
		guard status.st_size <= off_t(AppGroupQuotaFile.maximumBytes) else { throw AppGroupSnapshotByteReadError.oversized }
		var bytes = Data(count: Int(status.st_size))
		var filled = 0
		while filled < bytes.count {
			let count = bytes.withUnsafeMutableBytes {
				pread(file, $0.baseAddress!.advanced(by: filled), $0.count - filled, off_t(filled))
			}
			guard count > 0 else { throw AppGroupSnapshotByteReadError.unreadable }
			filled += count
		}
		return bytes
	}

	static func isPrivate(_ status: stat, _ type: mode_t) -> Bool {
		(status.st_mode & S_IFMT) == type && status.st_uid == geteuid() && status.st_mode & 0o077 == 0
	}

	/// Runs `body` under the authorization lock, or throws when it stays taken.
	/// Only the App creates the lock file; without one nothing was authorized.
	func locked<T>(exclusive: Bool, _ body: () throws -> T) throws -> T {
		let flags = O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC | (exclusive ? O_RDWR | O_CREAT : O_RDONLY)
		let file = openat(descriptor, AppGroupQuotaFile.lock, flags, mode_t(0o600))
		guard file >= 0 else { throw errno == ENOENT ? AppGroupSnapshotByteReadError.missing : .unreadable }
		defer { close(file) }
		var status = stat()
		guard fstat(file, &status) == 0, Self.isPrivate(status, S_IFREG) else { throw AppGroupSnapshotByteReadError.unsafeFile }
		let deadline = DispatchTime.now().advanced(by: .milliseconds(Int(AppGroupQuotaFile.lockWait * 1000)))
		while flock(file, (exclusive ? LOCK_EX : LOCK_SH) | LOCK_NB) != 0 {
			guard [EWOULDBLOCK, EINTR].contains(errno), DispatchTime.now() < deadline else {
				throw AppGroupSnapshotByteReadError.unreadable
			}
			usleep(2000)
		}
		return try body()
	}
}

/// Quota read before the final check. It may not be shown until it is sealed.
struct AppGroupQuotaCandidate: Sendable {
	fileprivate struct Draft: Sendable {
		let entry: AppGroupQuotaReceipts.Entry
		let bytes: Data
		let client: AppGroupQuotaClient
	}
	fileprivate let drafts: [String: Draft]
	/// Every client was decided about, so nothing of an earlier App is left.
	let decidesAll: Bool
}

struct AppGroupAuthorizedQuota: Equatable, Sendable {
	struct Publication: Equatable, Sendable { let id, withdrawalSequence: UInt64 }
	/// Shown clients carry their draft; withdrawn ones carry only the reason.
	let subscription: AppGroupSubscriptionV1
	/// The draft each shown client came from.
	let publications: [String: Publication]
	/// False when a client moved on after the candidate was read. It is left
	/// out here; a new candidate reads what replaced it.
	let isCurrent: Bool
	/// The clients that were published or refused at least once.
	let decided: Set<String>

	/// This publication together with what `old`, the section of an earlier App,
	/// still says about the clients nothing was decided about.
	func carrying(_ old: AppGroupSubscriptionV1?) -> (subscription: AppGroupSubscriptionV1, carriedOver: Set<String>) {
		guard let old = old?.leftOver(by: decided) else { return (subscription, []) }
		let left = old.clients.filter { !decided.contains($0.client) }
		let clients = subscription.clients + left
		// Without a selection of its own this publication keeps the old one,
		// which must not hide what was published since.
		let selected = subscription.selectedClients ?? old.selectedClients.map { $0 + subscription.clients.map(\.client) }
		return (AppGroupSubscriptionV1(authorized: DesktopSubscriptionClientV1.supportedClients.compactMap { name in clients.first { $0.client == name } },
			reading: subscription.reading, selectedClients: selected), Set(left.map(\.client)))
	}
}

/// The only way quota reaches the Widget. It never consults the v1 slot.
struct AppGroupQuotaReader: Sendable {
	let directoryURL: URL

	/// The clients the App has published or refused at least once, and whether
	/// there are receipts. The locks, the fault slots and an unapproved draft
	/// are also left by a first publication that failed, so they decide nothing.
	/// Receipts that cannot be read may have refused anyone. Only the holder of
	/// the writer lease may rely on receipts read here, outside their lock.
	func decided() -> (clients: Set<String>, hasReceipts: Bool) {
		// A pending refusal is removed only after the receipts carry it, so
		// this order cannot miss one that moves meanwhile.
		let pending = pendingClients()
		guard isThere(AppGroupQuotaFile.receipts) else { return (pending, false) }
		guard let directory = try? AppGroupQuotaDirectory(directoryURL),
			let receipts = (try? directory.read(AppGroupQuotaFile.receipts)).flatMap(AppGroupQuotaReceipts.decode)
		else { return (Set(DesktopSubscriptionClientV1.supportedClients), true) }
		return (pending.union(receipts.clients.keys), true)
	}

	private func pendingClients() -> Set<String> {
		Set(DesktopSubscriptionClientV1.supportedClients.filter { isThere(AppGroupQuotaFile.pendingPrefix + $0) })
	}

	/// What cannot be checked counts as being there.
	private func isThere(_ name: String) -> Bool {
		var status = stat()
		return lstat(directoryURL.appendingPathComponent(name).path, &status) == 0 || errno != ENOENT
	}

	/// Reads the allowed drafts without the lock. Nil when nothing usable was
	/// ever authorized.
	func candidate() -> AppGroupQuotaCandidate? {
		guard let directory = try? AppGroupQuotaDirectory(directoryURL),
			let receipts = (try? directory.read(AppGroupQuotaFile.receipts)).flatMap(AppGroupQuotaReceipts.decode) else { return nil }
		var drafts = [String: AppGroupQuotaCandidate.Draft]()
		for client in DesktopSubscriptionClientV1.supportedClients {
			guard let entry = receipts.clients[client], entry.allowed,
				let bytes = try? directory.read(AppGroupQuotaFile.draft(client, entry.publicationID)),
				let draft = AppGroupQuotaDraft.decode(bytes, client: client, entry: entry) else { continue }
			drafts[client] = .init(entry: entry, bytes: bytes, client: draft.client)
		}
		return AppGroupQuotaCandidate(drafts: drafts,
			decidesAll: DesktopSubscriptionClientV1.supportedClients.allSatisfy { receipts.clients[$0] != nil })
	}

	/// Checks the candidate against the receipts, the drafts and the fault
	/// slots under the shared lock, and builds the result before releasing it.
	/// `body` must not wait. Nil when the lock or the receipts cannot be had.
	func seal<T>(_ candidate: AppGroupQuotaCandidate, _ body: (AppGroupAuthorizedQuota) -> T) -> T? {
		guard let directory = try? AppGroupQuotaDirectory(directoryURL) else { return nil }
		return try? directory.locked(exclusive: false) {
			guard let receipts = AppGroupQuotaReceipts.decode(try directory.read(AppGroupQuotaFile.receipts)) else {
				throw AppGroupSnapshotByteReadError.unreadable
			}
			let faults = (try? directory.read(AppGroupQuotaFile.faults)).flatMap(AppGroupQuotaFaults.init)
			var clients = [AppGroupQuotaClient](), publications = [String: AppGroupAuthorizedQuota.Publication](), isCurrent = true
			for client in DesktopSubscriptionClientV1.supportedClients {
				guard let entry = receipts.clients[client] else { continue }
				guard entry.allowed, faults?.marks(.expired, client, entry) != true else {
					// The selection says it for a client that is not selected.
					if entry.allowed || entry.reason != .notSelected {
						clients.append(AppGroupQuotaClient(withheld: client, reason: entry.reason ?? .unrecognized))
					}
					continue
				}
				let name = AppGroupQuotaFile.draft(client, entry.publicationID)
				if let draft = candidate.drafts[client], draft.entry == entry, draft.bytes == (try? directory.read(name)) {
					clients.append(draft.client)
					publications[client] = .init(id: entry.publicationID, withdrawalSequence: entry.withdrawalSequence)
				} else if (try? directory.read(name)) != nil {
					isCurrent = false
				}
			}
			return body(AppGroupAuthorizedQuota(
				subscription: AppGroupSubscriptionV1(authorized: clients, reading: receipts.reading, selectedClients: receipts.selectedClients),
				publications: publications, isCurrent: isCurrent, decided: pendingClients().union(receipts.clients.keys)
			))
		}
	}

	/// The current authorized quota, re-read while the App is publishing.
	func read() -> AppGroupAuthorizedQuota? {
		var latest: AppGroupAuthorizedQuota?
		for _ in 0 ..< 3 {
			guard let candidate = candidate() else { return nil }
			latest = seal(candidate) { $0 }
			if latest?.isCurrent != false { break }
		}
		return latest
	}
}
