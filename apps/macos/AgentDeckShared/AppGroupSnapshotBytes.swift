import Darwin
import Foundation

// Shared by the writer and the read-only extension. These types deliberately
// have no storage for installation stamps, organization, or identity diagnostics.
public struct AppGroupSubscriptionV1: Codable, Equatable, Sendable {
	let available, reading: Bool
	let selectedClients: [String]?
	private(set) var clients: [AppGroupQuotaClient]

	static let unavailable = Self(DesktopSubscriptionSnapshotV1.unavailable)

	init(_ source: DesktopSubscriptionSnapshotV1, publicationTime: Date = Date()) {
		available = source.available
		reading = source.reading
		selectedClients = source.selectedClients.map(Self.allowedSelection)
		clients = source.clients.map { AppGroupQuotaClient($0, publicationTime: publicationTime) }
		removeUnreadIdentityPlans()
	}

	private mutating func removeUnreadIdentityPlans() {
		for index in clients.indices {
			if case .record = quotaAccess(for: clients[index].client) { continue }
			clients[index].removeIdentityPlan()
		}
	}

	mutating func removeExpiredIdentityPlans(at publicationTime: Date) {
		for index in clients.indices {
			clients[index].removeExpiredIdentityPlan(at: publicationTime)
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

	private static func allowedSelection(_ clients: [String]) -> [String] {
		DesktopSubscriptionClientV1.supportedClients.filter(clients.contains)
	}

	enum CodingKeys: String, CodingKey { case available, reading, clients, selectedClients = "selected_clients" }
	public init(from decoder: Decoder) throws {
		let c = try decoder.container(keyedBy: CodingKeys.self)
		available = try c.decode(Bool.self, forKey: .available)
		reading = try c.decodeIfPresent(Bool.self, forKey: .reading) ?? true
		selectedClients = try c.decodeIfPresent([String].self, forKey: .selectedClients).map(Self.allowedSelection)
		clients = try c.decode([AppGroupQuotaClient].self, forKey: .clients)
		removeUnreadIdentityPlans()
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
	}

	func isShared(for client: String) -> Bool {
		shared ?? DesktopSubscriptionWindowV1.legacyShared(key: key, client: client)
	}

	enum CodingKeys: String, CodingKey {
		case key, label, source, shared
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
	}
}

struct AppGroupQuotaClient: Codable, Equatable, Sendable {
	let client: String
	let applicable: Bool
	let applicableReason: DesktopQuotaReasonV1?
	let source: DesktopQuotaSourceV1?
	let observedAt: String?
	let stale, attributionConfirmed: Bool
	let plan: String?
	let planReason: DesktopQuotaReasonV1?
	let windows: [AppGroupQuotaWindow]
	let tightestWindowKey: String?
	let observedResetAt: String?
	let failure: DesktopQuotaReasonV1?
	let planDisplay: WireField<Plan>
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
		let currentUntil, emailMasked: WireField<String>
		let quotaAssociation: WireField<DesktopQuotaIdentityV1.Association>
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

	init(_ source: DesktopSubscriptionClientV1, publicationTime: Date) {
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
		removeExpiredIdentityPlan(at: publicationTime)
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

	var shownLoginDeadline: Date? {
		guard applicable, failure != .probeDisabled,
			let identity = identity.value, identity.state == .identified, identity.freshness == .current,
			identity.emailMasked.value != nil else { return nil }
		if let context = quotaContext.value {
			// The producer projects only the current generation's identity,
			// even when a prior generation's invalidation is still reported.
			guard windows.isEmpty, context.reason != .unrecognized else { return nil }
		} else if readableWindows.isEmpty {
			return nil
		}
		return identity.currentUntil.value.flatMap(Self.timestamp)
	}

	/// The deadline a Widget withdraws the shown sign-in or its plan at.
	var shownSignInDeadline: Date? {
		shownLoginDeadline ?? (eligibleIdentityPlan == nil ? nil : identity.value?.currentUntil.value.flatMap(Self.timestamp))
	}

	private mutating func removeIneligibleIdentityPlan() {
		if eligibleIdentityPlan == nil { removeIdentityPlan() }
	}

	mutating func removeIdentityPlan() {
		guard var value = identity.value, value.plan != .absent else { return }
		value.plan = .absent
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
