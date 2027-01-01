import Darwin
import Foundation
import OSLog

public struct AppGroupDesktopSnapshotV1: Codable, Equatable, Sendable {
	public static let schemaVersion = 1

	public let schemaVersion: Int
	public let generatedAt: String
	public let nextRefreshAt: String
	public let partial: Bool
	public let issueCodes: [String]
	public let provider: AppGroupProviderSnapshotV1
	public let usage: AppGroupUsageSnapshotV1
	public let sessions: AppGroupSessionsSnapshotV1
	public let health: AppGroupHealthSnapshotV1
	public private(set) var subscription: AppGroupSubscriptionV1
	/// The Widget's session-scope summaries (architecture §7). Nil only for a
	/// file written before Task 7; a current host always writes a set, even an
	/// unavailable one, so a reader can tell legacy from unavailable.
	public let sessionScopeSummary: AppGroupSessionScopeSummarySetV1?

	public init(
		envelope: DesktopWireEnvelopeV1,
		sessionScopeSummary: AppGroupSessionScopeSummarySetV1? = nil,
		publicationTime: Date = Date()
	) {
		self.sessionScopeSummary = sessionScopeSummary
		schemaVersion = Self.schemaVersion
		generatedAt = envelope.data.generatedAt
		nextRefreshAt = envelope.data.nextRefreshAt
		partial = envelope.partial
		issueCodes = AppGroupPresentationCode.filter(envelope.warnings)
		provider = AppGroupProviderSnapshotV1(envelope.data.provider)
		usage = AppGroupUsageSnapshotV1(envelope.data.usage)
		sessions = AppGroupSessionsSnapshotV1(envelope.data.sessions)
		health = AppGroupHealthSnapshotV1(envelope.data.health)
		subscription = AppGroupSubscriptionV1(envelope.data.subscription, publicationTime: publicationTime)
	}

	func forPublication(at publicationTime: Date) -> Self {
		var copy = self
		copy.subscription.removeExpiredIdentityPlans(at: publicationTime)
		return copy
	}

	func replacingSubscription(_ subscription: AppGroupSubscriptionV1) -> Self {
		var copy = self
		copy.subscription = subscription
		return copy
	}

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case generatedAt = "generated_at"
		case nextRefreshAt = "next_refresh_at"
		case partial
		case issueCodes = "issue_codes"
		case provider
		case usage
		case sessions
		case health
		case subscription
		case sessionScopeSummary = "session_scope_summary"
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		sessionScopeSummary = try? container.decodeIfPresent(AppGroupSessionScopeSummarySetV1.self, forKey: .sessionScopeSummary)
		schemaVersion = try container.decode(Int.self, forKey: .schemaVersion)
		generatedAt = try container.decode(String.self, forKey: .generatedAt)
		nextRefreshAt = try container.decode(String.self, forKey: .nextRefreshAt)
		partial = try container.decode(Bool.self, forKey: .partial)
		issueCodes = try container.decode([String].self, forKey: .issueCodes)
		provider = try container.decode(AppGroupProviderSnapshotV1.self, forKey: .provider)
		usage = try container.decode(AppGroupUsageSnapshotV1.self, forKey: .usage)
		sessions = try container.decode(AppGroupSessionsSnapshotV1.self, forKey: .sessions)
		health = try container.decode(AppGroupHealthSnapshotV1.self, forKey: .health)
		subscription = try container.decodeIfPresent(AppGroupSubscriptionV1.self, forKey: .subscription) ?? .unavailable
	}
}

/// One client × period session count for the Widget. It carries only the
/// aggregate and the safe identity/time of the batch it was accepted in:
/// never a session ID, project, model, relationship, path, override list or
/// request receipt. `unknownCount` is nil when coverage is incomplete, and is
/// always encoded (as null), because a missing key is a malformed summary.
public struct AppGroupSessionScopeSummaryV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let scope: DesktopSessionScopeV1
	public let count: Int
	public let unknownCount: Int?
	public let client: String
	public let period: String
	public let publicationID: String
	public let generatedAt: String

	public init(
		scope: DesktopSessionScopeV1, count: Int, unknownCount: Int?, client: String, period: String,
		publicationID: String, generatedAt: String
	) {
		available = true
		self.scope = scope
		self.count = count
		self.unknownCount = unknownCount
		self.client = client
		self.period = period
		self.publicationID = publicationID
		self.generatedAt = generatedAt
	}

	enum CodingKeys: String, CodingKey {
		case available, scope, count, client, period
		case unknownCount = "unknown_count"
		case publicationID = "publication_id"
		case generatedAt = "generated_at"
	}

	/// Reads a summary item with the Widget's own rules, so the host never
	/// keeps (and re-publishes) an item the Widget would reject. In particular
	/// a missing `unknown_count` is malformed while an explicit null is unknown
	/// coverage: without this, Codable would read both as nil and a later
	/// retention would re-encode the malformed item as a valid null.
	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		guard try container.decode(Bool.self, forKey: .available) else {
			throw Self.invalid(.available, container, "an accepted summary item is available")
		}
		available = true
		scope = try container.decode(DesktopSessionScopeV1.self, forKey: .scope)
		count = try container.decode(Int.self, forKey: .count)
		guard count >= 0 else { throw Self.invalid(.count, container, "count is non-negative") }
		guard container.contains(.unknownCount) else {
			throw DecodingError.keyNotFound(CodingKeys.unknownCount, DecodingError.Context(
				codingPath: container.codingPath,
				debugDescription: "unknown_count must be present; only an explicit null means unknown coverage"
			))
		}
		if try container.decodeNil(forKey: .unknownCount) {
			unknownCount = nil
		} else {
			let value = try container.decode(Int.self, forKey: .unknownCount)
			guard value >= 0, value <= count else { throw Self.invalid(.unknownCount, container, "unknown_count is within 0...count") }
			unknownCount = value
		}
		// Auxiliary holds only confirmed auxiliary sessions.
		guard scope != .auxiliary || unknownCount == 0 else {
			throw Self.invalid(.unknownCount, container, "auxiliary unknown_count is 0")
		}
		client = try container.decode(String.self, forKey: .client)
		period = try container.decode(String.self, forKey: .period)
		publicationID = try container.decode(String.self, forKey: .publicationID)
		guard !publicationID.isEmpty else { throw Self.invalid(.publicationID, container, "publication_id is set") }
		generatedAt = try container.decode(String.self, forKey: .generatedAt)
		guard WidgetSessionScopeBatchCollector.date(generatedAt) != nil else {
			throw Self.invalid(.generatedAt, container, "generated_at is an ISO 8601 time")
		}
	}

	private static func invalid(
		_ key: CodingKeys, _ container: KeyedDecodingContainer<CodingKeys>, _ rule: String
	) -> DecodingError {
		.dataCorruptedError(forKey: key, in: container, debugDescription: rule)
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(available, forKey: .available)
		try container.encode(scope, forKey: .scope)
		try container.encode(count, forKey: .count)
		try container.encode(unknownCount, forKey: .unknownCount)
		try container.encode(client, forKey: .client)
		try container.encode(period, forKey: .period)
		try container.encode(publicationID, forKey: .publicationID)
		try container.encode(generatedAt, forKey: .generatedAt)
	}
}

/// The whole accepted batch: every supported client × period for one
/// confirmed default, one committed generation and one time. It is replaced
/// only as a whole. `stale` marks a previous accepted batch kept after a later
/// batch failed; `reason` is a safe code from `AppGroupSessionScopeSummaryReason`.
///
/// `unreadable` lists the selections of items the host read but could not
/// trust (only ever from a file it re-reads, never from a new batch). Each is
/// written back into `items` as `{"available": false, "client", "period"}`:
/// no figure, no identity or time, and no `unknown_count`, so a missing key is
/// never repaired into an explicit null. Keeping the selection matters: the
/// Widget shows a selection only when exactly one well-formed item answers it,
/// so a malformed duplicate must keep that selection ambiguous (unavailable)
/// on every re-publication rather than vanish and leave its twin trusted.
public struct AppGroupSessionScopeSummarySetV1: Codable, Equatable, Sendable {
	public let stale: Bool
	public let reason: String?
	public let items: [AppGroupSessionScopeSummaryV1]
	public let unreadable: [DesktopSessionScopeSummarySelectionV1]

	public init(
		stale: Bool, reason: String?, items: [AppGroupSessionScopeSummaryV1],
		unreadable: [DesktopSessionScopeSummarySelectionV1] = []
	) {
		self.stale = stale
		self.reason = reason.map(AppGroupSessionScopeSummaryReason.safe)
		self.items = items
		self.unreadable = unreadable
	}

	public static func unavailable(_ reason: String) -> Self {
		Self(stale: false, reason: reason, items: [])
	}

	/// The same items, kept visible after a later batch failed; selections
	/// the host could not trust stay untrusted.
	public func retained(reason: String) -> Self {
		Self(stale: true, reason: reason, items: items, unreadable: unreadable)
	}

	/// Reads a set with the Widget's rules. A reason outside the closed enum
	/// is a set-level fault and rejects the whole set. A malformed item is an
	/// item-level fault, exactly as the Widget treats it: its figures are
	/// discarded, never repaired, while every well-formed item keeps its own
	/// identity and time. When the malformed item still names a supported
	/// client and period, that selection is kept in `unreadable`, so it stays
	/// unavailable however often the set is re-published — including when it
	/// duplicates a well-formed item. A malformed item without a readable,
	/// supported selection matches no Widget entry and is dropped, which
	/// changes nothing the Widget shows. A non-empty list with no well-formed
	/// item at all carries nothing to keep and rejects the set.
	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		stale = try container.decode(Bool.self, forKey: .stale)
		let rawReason = try container.decodeIfPresent(String.self, forKey: .reason)
		if let rawReason, DesktopSessionScopeSummaryReasonV1(rawValue: rawReason) == nil {
			throw DecodingError.dataCorruptedError(
				forKey: .reason, in: container, debugDescription: "reason is outside the closed summary reason enum"
			)
		}
		reason = rawReason
		let read = try container.decode([ItemRead].self, forKey: .items)
		items = read.compactMap(\.item)
		unreadable = read.compactMap(\.unreadable)
		guard read.isEmpty || !items.isEmpty else {
			throw DecodingError.dataCorruptedError(
				forKey: .items, in: container, debugDescription: "no summary item is well-formed"
			)
		}
	}

	/// One element of `items`, decoded without failing the array.
	private struct ItemRead: Decodable {
		let item: AppGroupSessionScopeSummaryV1?
		let unreadable: DesktopSessionScopeSummarySelectionV1?

		init(from decoder: Decoder) throws {
			item = try? AppGroupSessionScopeSummaryV1(from: decoder)
			unreadable = item == nil ? try? DesktopSessionScopeSummarySelectionV1(from: decoder) : nil
		}
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(stale, forKey: .stale)
		try container.encode(reason, forKey: .reason)
		var list = container.nestedUnkeyedContainer(forKey: .items)
		for item in items { try list.encode(item) }
		for selection in unreadable { try list.encode(UnreadableItem(selection)) }
	}

	/// The figure-free form an untrusted selection is written in.
	private struct UnreadableItem: Encodable {
		let selection: DesktopSessionScopeSummarySelectionV1
		init(_ selection: DesktopSessionScopeSummarySelectionV1) { self.selection = selection }

		enum CodingKeys: String, CodingKey { case available, client, period }

		func encode(to encoder: Encoder) throws {
			var container = encoder.container(keyedBy: CodingKeys.self)
			try container.encode(false, forKey: .available)
			try container.encode(selection.client, forKey: .client)
			try container.encode(selection.period, forKey: .period)
		}
	}

	enum CodingKeys: String, CodingKey { case stale, reason, items }
}

/// A supported client × period, read from an item whose other fields may be
/// unreadable. Anything outside the supported values is not a selection.
public struct DesktopSessionScopeSummarySelectionV1: Decodable, Equatable, Hashable, Sendable {
	public let client: String
	public let period: String

	public init?(client: String, period: String) {
		guard DesktopSessionScopeSelectionV1.clients.contains(client), DesktopSessionScopeSelectionV1.periods.contains(period) else {
			return nil
		}
		self.client = client
		self.period = period
	}

	enum CodingKeys: String, CodingKey { case client, period }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		let client = try container.decode(String.self, forKey: .client)
		let period = try container.decode(String.self, forKey: .period)
		guard let selection = Self(client: client, period: period) else {
			throw DecodingError.dataCorruptedError(forKey: .client, in: container, debugDescription: "not a supported selection")
		}
		self = selection
	}
}

/// The closed set of reasons a summary set may carry. Any other code (a newer
/// producer's, or a source-specific one) is written as the generic
/// `selection_unavailable`, so no identifying input reaches the Widget.
public enum AppGroupSessionScopeSummaryReason {
	public static let defaultUnconfirmed = DesktopSessionScopeSummaryReasonV1.defaultUnconfirmed.rawValue
	public static let defaultChanged = DesktopSessionScopeSummaryReasonV1.defaultChanged.rawValue
	public static let generationUnavailable = DesktopSessionScopeSummaryReasonV1.generationUnavailable.rawValue
	public static let batchInconsistent = DesktopSessionScopeSummaryReasonV1.batchInconsistent.rawValue
	public static let selectionUnavailable = DesktopSessionScopeSummaryReasonV1.selectionUnavailable.rawValue
	public static let summaryUnavailable = DesktopSessionScopeSummaryReasonV1.summaryUnavailable.rawValue

	static let allowed = Set(DesktopSessionScopeSummaryReasonV1.allCases.map(\.rawValue))

	public static func safe(_ value: String) -> String {
		allowed.contains(value) ? value : selectionUnavailable
	}
}

public struct AppGroupProviderSnapshotV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let routes: [AppGroupProviderRouteV1]

	init(_ snapshot: DesktopProviderSnapshotV1) {
		available = snapshot.available
		routes = snapshot.routes.map(AppGroupProviderRouteV1.init)
	}
}

public struct AppGroupProviderRouteV1: Codable, Equatable, Sendable {
	public let client: String
	public let provider: String
	public let selectedAt: String?
	public let viaWrapper: Bool

	init(_ route: DesktopProviderRouteV1) {
		client = route.client
		provider = route.provider
		selectedAt = route.selectedAt
		viaWrapper = route.viaWrapper
	}

	enum CodingKeys: String, CodingKey {
		case client
		case provider
		case selectedAt = "selected_at"
		case viaWrapper = "via_wrapper"
	}
}

public struct AppGroupUsageSnapshotV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let from: String
	public let to: String
	public let tokens: [String: Int64]
	public let counts: [String: Int64]
	public let catalogBaseCost: String?
	public let providerCost: String?
	public let pricingComplete: Bool
	public let unpricedComponents: Int
	public let issueCodes: [String]
	public let presentation: DesktopUsagePresentationV1

	init(_ snapshot: DesktopUsageSnapshotV1) {
		available = snapshot.available
		from = snapshot.from
		to = snapshot.to
		tokens = snapshot.tokens
		counts = snapshot.counts
		catalogBaseCost = snapshot.catalogBaseCost
		providerCost = snapshot.providerCost
		pricingComplete = snapshot.pricingComplete
		unpricedComponents = snapshot.unpricedComponents
		issueCodes = AppGroupPresentationCode.filter(snapshot.warnings)
		presentation = snapshot.presentation
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		available = try container.decode(Bool.self, forKey: .available)
		from = try container.decode(String.self, forKey: .from)
		to = try container.decode(String.self, forKey: .to)
		tokens = try container.decode([String: Int64].self, forKey: .tokens)
		counts = try container.decode([String: Int64].self, forKey: .counts)
		catalogBaseCost = try container.decodeIfPresent(String.self, forKey: .catalogBaseCost)
		providerCost = try container.decodeIfPresent(String.self, forKey: .providerCost)
		pricingComplete = try container.decode(Bool.self, forKey: .pricingComplete)
		unpricedComponents = try container.decode(Int.self, forKey: .unpricedComponents)
		issueCodes = try container.decode([String].self, forKey: .issueCodes)
		presentation = try container.decodeIfPresent(DesktopUsagePresentationV1.self, forKey: .presentation) ?? .unavailable
	}

	enum CodingKeys: String, CodingKey {
		case available
		case from
		case to
		case tokens
		case counts
		case catalogBaseCost = "catalog_base_cost"
		case providerCost = "provider_cost"
		case pricingComplete = "pricing_complete"
		case unpricedComponents = "unpriced_components"
		case issueCodes = "issue_codes"
		case presentation
	}
}

// Widgets receive count-only session information. Session IDs, project names,
// models, and timestamps remain in the host process and never enter App Group
// storage.
public struct AppGroupSessionsSnapshotV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let total: Int

	init(_ snapshot: DesktopSessionsSnapshotV1) {
		available = snapshot.available
		total = snapshot.total
	}
}

public struct AppGroupHealthSnapshotV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let healthy: Bool
	public let problems: Int
	public let warnings: Int
	public let errors: Int
	public let issueCodes: [String]

	init(_ snapshot: DesktopHealthSnapshotV1) {
		available = snapshot.available
		healthy = snapshot.healthy
		problems = snapshot.problems
		warnings = snapshot.warnings
		errors = snapshot.errors
		issueCodes = AppGroupPresentationCode.filter(snapshot.checks.compactMap(\.code))
	}

	enum CodingKeys: String, CodingKey {
		case available
		case healthy
		case problems
		case warnings
		case errors
		case issueCodes = "issue_codes"
	}
}

public enum AppGroupSnapshotBaselineUnknownReason: Equatable, Sendable {
	case missing
	case unsafeFile
	case oversized
	case unreadable
	case unsupportedVersion
}

public enum AppGroupSnapshotExisting: Equatable, Sendable {
	case known(AppGroupDesktopSnapshotV1)
	case unknown(AppGroupSnapshotBaselineUnknownReason)
}

public struct AppGroupSnapshotPreparedWrite: Sendable {
	fileprivate let temporaryURL: URL
}

public enum AppGroupSnapshotCommitError: Error, Equatable, Sendable {
	case failedBeforeCommit
	case indeterminateAfterCommit
}

public struct AppGroupSnapshotStore: Sendable {
	typealias AtomicReplace = @Sendable (_ temporaryURL: URL, _ destinationURL: URL) throws -> Void
	typealias DurabilitySync = @Sendable (_ directoryURL: URL, _ snapshotURL: URL) throws -> Void
	typealias BeforeQuotaOperation = @Sendable (AppGroupQuotaOperation) throws -> Void

	public static var appGroupIdentifier: String {
		guard let identifier = Bundle.main.object(
			forInfoDictionaryKey: "AgentDeckAppGroupIdentifier"
		) as? String else {
			return ""
		}
		return identifier
	}
	public static let fileName = "desktop-snapshot-v1.json"
	static let abandonedTemporaryFilePrefix = ".\(fileName)."
	static let abandonedTemporaryFileSuffix = ".tmp"
	static let abandonedTemporaryFileCleanupLimit = 16
	static let abandonedTemporaryFileMinimumAge: TimeInterval = 60 * 60

	public let directoryURL: URL
	let usesSystemContainer: Bool
	private let atomicReplace: AtomicReplace
	private let durabilitySync: DurabilitySync
	/// Called before each quota file operation. An isolated run throws from it
	/// to fail that operation, or stops in it to end the process there.
	private let beforeQuotaOperation: BeforeQuotaOperation
	private var writer: WriterLease?

	/// Separate from the reader lock. Never unlink this file. The kernel drops
	/// ownership on close or process exit, including a crash during staging.
	private final class WriterLease: Sendable {
		let fd: Int32
		init(_ directory: AppGroupQuotaDirectory) throws {
			let file = openat(directory.descriptor, "quota-writer-v1.lock", O_CREAT | O_RDWR | O_NONBLOCK | O_NOFOLLOW | O_CLOEXEC, mode_t(0o600))
			guard file >= 0 else { throw AppGroupSnapshotStoreError.insecureFile }
			var status = stat()
			guard fstat(file, &status) == 0, AppGroupQuotaDirectory.isPrivate(status, S_IFREG), status.st_nlink == 1 else {
				close(file)
				throw AppGroupSnapshotStoreError.insecureFile
			}
			guard flock(file, LOCK_EX | LOCK_NB) == 0 else {
				close(file)
				throw AppGroupSnapshotByteReadError.unreadable
			}
			fd = file
		}
		deinit { close(fd) }
	}

	func acquiringWriter() throws -> Self {
		if writer != nil { return self }
		if (try? Self.fileMode(at: directoryURL, fileManager: .default)) != 0o700 {
			try Self.ensurePrivateDirectory(directoryURL, fileManager: .default)
		}
		var result = self
		result.writer = try WriterLease(AppGroupQuotaDirectory(directoryURL))
		return result
	}

	public init(directoryURL: URL) {
		self.init(
			directoryURL: directoryURL,
			atomicReplace: Self.replaceAtomically,
			durabilitySync: Self.synchronizeDurably
		)
	}

	init(
		directoryURL: URL,
		atomicReplace: @escaping AtomicReplace,
		durabilitySync: @escaping DurabilitySync = Self.synchronizeDurably,
		usesSystemContainer: Bool = false,
		beforeQuotaOperation: @escaping BeforeQuotaOperation = { _ in }
	) {
		self.directoryURL = directoryURL
		self.atomicReplace = atomicReplace
		self.durabilitySync = durabilitySync
		self.usesSystemContainer = usesSystemContainer
		self.beforeQuotaOperation = beforeQuotaOperation
	}

	public init?(appGroupIdentifier: String = Self.appGroupIdentifier) {
		guard !appGroupIdentifier.isEmpty,
			let directoryURL = FileManager.default.containerURL(
			forSecurityApplicationGroupIdentifier: appGroupIdentifier
		) else {
			return nil
		}
		self.init(directoryURL: directoryURL, atomicReplace: Self.replaceAtomically, usesSystemContainer: true)
	}

	public var snapshotURL: URL {
		directoryURL.appendingPathComponent(Self.fileName, isDirectory: false)
	}

	public func write(_ snapshot: AppGroupDesktopSnapshotV1, publicationTime: Date = Date()) throws {
		try write(snapshot, publicationTime: publicationTime, oldQuota: nil)
	}

	func write(_ snapshot: AppGroupDesktopSnapshotV1, publicationTime: Date, oldQuota: AppGroupSubscriptionV1?) throws {
		let prepared = try prepareWrite(snapshot, publicationTime: publicationTime, oldQuota: oldQuota)
		do {
			try commit(prepared)
		} catch {
			discard(prepared)
			throw error
		}
	}

	/// The snapshot with the quota authorized beside it, as the Widget reads
	/// both. The v1 quota slot counts only for clients never decided about.
	public func readExisting() -> AppGroupSnapshotExisting {
		do {
			let snapshot = try JSONDecoder().decode(
				AppGroupDesktopSnapshotV1.self,
				from: AppGroupSnapshotBytes.readBounded(at: snapshotURL)
			)
			guard snapshot.schemaVersion == AppGroupDesktopSnapshotV1.schemaVersion else {
				return .unknown(.unsupportedVersion)
			}
			// Without a usable publication a refusal may still be pending.
			let quota = authorizedQuota()?.carrying(oldQuota()).subscription
				?? snapshot.subscription.leftOver(by: AppGroupQuotaReader(directoryURL: directoryURL).decided().clients)
			return .known(snapshot.replacingSubscription(quota ?? .unavailable))
		} catch let error as AppGroupSnapshotByteReadError {
			switch error {
			case .missing: return .unknown(.missing)
			case .unsafeFile: return .unknown(.unsafeFile)
			case .oversized: return .unknown(.oversized)
			case .unreadable: return .unknown(.unreadable)
			}
		} catch {
			return .unknown(.unreadable)
		}
	}

	public func read() throws -> AppGroupDesktopSnapshotV1 {
		switch readExisting() {
		case let .known(snapshot):
			return snapshot
		case .unknown(.unsupportedVersion):
			let data = try AppGroupSnapshotBytes.readBounded(at: snapshotURL)
			let snapshot = try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: data)
			throw AppGroupSnapshotStoreError.unsupportedSchemaVersion(snapshot.schemaVersion)
		case .unknown(.missing), .unknown(.unreadable):
			throw AppGroupSnapshotStoreError.unreadableSnapshot
		case .unknown(.unsafeFile):
			throw AppGroupSnapshotStoreError.insecureFile
		case .unknown(.oversized):
			throw AppGroupSnapshotStoreError.oversizedSnapshot
		}
	}

	/// The quota section an App from before the authorized publication left in
	/// the shared file, for the clients neither published nor refused since and
	/// not in `refused`. The file is written back with no more than this, so a
	/// client that was decided cannot return even if the publication is lost.
	func oldQuota(except refused: Set<String> = []) -> AppGroupSubscriptionV1? {
		let decided = AppGroupQuotaReader(directoryURL: directoryURL).decided().clients.union(refused)
		guard !decided.isSuperset(of: DesktopSubscriptionClientV1.supportedClients), let bytes = try? AppGroupSnapshotBytes.readBounded(at: snapshotURL),
			let snapshot = try? JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: bytes),
			snapshot.schemaVersion == AppGroupDesktopSnapshotV1.schemaVersion, snapshot.subscription.available else { return nil }
		return snapshot.subscription.writtenBack(from: AppGroupQuotaClient.timestamp(snapshot.generatedAt))
			.leftOver(by: decided)
	}

	public func prepareWrite(_ snapshot: AppGroupDesktopSnapshotV1, publicationTime: Date = Date()) throws -> AppGroupSnapshotPreparedWrite {
		try prepareWrite(snapshot, publicationTime: publicationTime, oldQuota: nil)
	}

	/// `oldQuota` is written back into the v1 slot as it is.
	func prepareWrite(
		_ snapshot: AppGroupDesktopSnapshotV1, publicationTime: Date, oldQuota: AppGroupSubscriptionV1?
	) throws -> AppGroupSnapshotPreparedWrite {
		let fileManager = FileManager.default
		try Self.ensurePrivateDirectory(directoryURL, fileManager: fileManager)
		Self.cleanupAbandonedTemporaryFiles(in: directoryURL, fileManager: fileManager)

		let encoder = JSONEncoder()
		encoder.outputFormatting = [.sortedKeys]
		let published = snapshot.forPublication(at: publicationTime)
		let data = try encoder.encode(published.replacingSubscription(oldQuota ?? published.subscription.v1Slot))
		guard data.count <= AppGroupSnapshotBytes.maximumBytes else {
			throw AppGroupSnapshotStoreError.oversizedSnapshot
		}
		let temporaryURL = directoryURL.appendingPathComponent(
			"\(Self.abandonedTemporaryFilePrefix)\(UUID().uuidString)\(Self.abandonedTemporaryFileSuffix)",
			isDirectory: false
		)
		do {
			try Self.writePrivateFile(data, to: temporaryURL)
			try Self.verifyPrivateRegularFile(temporaryURL, fileManager: fileManager)
			return AppGroupSnapshotPreparedWrite(temporaryURL: temporaryURL)
		} catch {
			try? fileManager.removeItem(at: temporaryURL)
			throw error
		}
	}

	public func commit(_ prepared: AppGroupSnapshotPreparedWrite) throws {
		do {
			try atomicReplace(prepared.temporaryURL, snapshotURL)
		} catch {
			throw AppGroupSnapshotCommitError.failedBeforeCommit
		}
		do {
			try Self.verifyPrivateRegularFile(snapshotURL, fileManager: .default)
			try durabilitySync(directoryURL, snapshotURL)
		} catch {
			throw AppGroupSnapshotCommitError.indeterminateAfterCommit
		}
	}

	public func discard(_ prepared: AppGroupSnapshotPreparedWrite) {
		try? FileManager.default.removeItem(at: prepared.temporaryURL)
	}

	private static func cleanupAbandonedTemporaryFiles(in directoryURL: URL, fileManager: FileManager) {
		let resourceKeys: [URLResourceKey] = [
			.isRegularFileKey,
			.isSymbolicLinkKey,
			.contentModificationDateKey,
		]
		guard let entries = try? fileManager.contentsOfDirectory(
			at: directoryURL,
			includingPropertiesForKeys: resourceKeys,
			options: []
		) else {
			return
		}

		let cutoff = Date().addingTimeInterval(-abandonedTemporaryFileMinimumAge)
		let stale = entries.compactMap { url -> (url: URL, modifiedAt: Date)? in
			let name = url.lastPathComponent
			guard name.hasPrefix(abandonedTemporaryFilePrefix),
				name.hasSuffix(abandonedTemporaryFileSuffix)
			else {
				return nil
			}
			let identifier = String(
				name.dropFirst(abandonedTemporaryFilePrefix.count)
					.dropLast(abandonedTemporaryFileSuffix.count)
			)
			guard UUID(uuidString: identifier) != nil,
				let values = try? url.resourceValues(forKeys: Set(resourceKeys)),
				values.isRegularFile == true,
				values.isSymbolicLink != true,
				let modifiedAt = values.contentModificationDate,
				modifiedAt <= cutoff
			else {
				return nil
			}
			return (url, modifiedAt)
		}
		.sorted { $0.modifiedAt < $1.modifiedAt }

		for candidate in stale.prefix(abandonedTemporaryFileCleanupLimit) {
			try? fileManager.removeItem(at: candidate.url)
		}
	}

	private static func ensurePrivateDirectory(_ directoryURL: URL, fileManager: FileManager) throws {
		if fileManager.fileExists(atPath: directoryURL.path) {
			let values = try directoryURL.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey])
			guard values.isDirectory == true, values.isSymbolicLink != true else {
				throw AppGroupSnapshotStoreError.insecureDirectory
			}
		}

		try fileManager.createDirectory(
			at: directoryURL,
			withIntermediateDirectories: true,
			attributes: [.posixPermissions: 0o700]
		)
		try fileManager.setAttributes([.posixPermissions: 0o700], ofItemAtPath: directoryURL.path)

		let values = try directoryURL.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey])
		guard values.isDirectory == true,
			values.isSymbolicLink != true,
			try fileMode(at: directoryURL, fileManager: fileManager) == 0o700
		else {
			throw AppGroupSnapshotStoreError.insecureDirectory
		}
	}

	private static func writePrivateFile(_ data: Data, to url: URL) throws {
		let descriptor = open(url.path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, mode_t(S_IRUSR | S_IWUSR))
		guard descriptor >= 0 else {
			throw currentPOSIXError()
		}

		let handle = FileHandle(fileDescriptor: descriptor, closeOnDealloc: true)
		do {
			try handle.write(contentsOf: data)
			try handle.synchronize()
			try handle.close()
		} catch {
			try? handle.close()
			throw error
		}
	}

	private static func replaceAtomically(_ temporaryURL: URL, _ destinationURL: URL) throws {
		guard rename(temporaryURL.path, destinationURL.path) == 0 else {
			throw currentPOSIXError()
		}
	}

	private static func verifyPrivateRegularFile(_ url: URL, fileManager: FileManager) throws {
		let values = try url.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey])
		guard values.isRegularFile == true,
			values.isSymbolicLink != true,
			try fileMode(at: url, fileManager: fileManager) == 0o600
		else {
			throw AppGroupSnapshotStoreError.insecureFile
		}
	}

	private static func fileMode(at url: URL, fileManager: FileManager) throws -> Int {
		let attributes = try fileManager.attributesOfItem(atPath: url.path)
		guard let permissions = attributes[.posixPermissions] as? NSNumber else {
			throw AppGroupSnapshotStoreError.insecureFile
		}
		return permissions.intValue & 0o777
	}

	private static func currentPOSIXError() -> POSIXError {
		POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
	}

	private static func synchronizeDurably(directoryURL: URL, snapshotURL: URL) throws {
		try synchronize(path: snapshotURL.path, flags: O_RDONLY | O_NOFOLLOW)
		try synchronize(path: directoryURL.path, flags: O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
	}

	private static func synchronize(path: String, flags: Int32) throws {
		let descriptor = open(path, flags)
		guard descriptor >= 0 else { throw currentPOSIXError() }
		defer { close(descriptor) }
		guard fsync(descriptor) == 0 else { throw currentPOSIXError() }
	}
}

enum AppGroupQuotaOperation: Equatable, Sendable {
	enum Change: Equatable, Sendable { case withdrawal, approval }
	case writeDraft(client: String)
	case removeDraft(client: String)
	case writeReceipts(Change)
	/// The receipts are already replaced; only the App's own check follows.
	case readBackReceipts(Change)
	case writeFaultSlot(client: String)
}

struct AppGroupQuotaWithdrawalOrder: Codable, Equatable, Sendable {
	let reason: DesktopQuotaWithdrawalV1.Reason
	var position = AppGroupQuotaReceipts.Position()
	var generation, sequence, rejectedThrough: Int64?
	var permanent = false
	var expected: AppGroupQuotaReceipts.Entry?

	/// Made to let newer figures in, not because the client was withdrawn:
	/// nothing is left of it once they are shown.
	var onlyReplaces: Bool { position.root != nil && reason == .contextChanged && !permanent && sequence == nil }
}

/// The writer's half of the authorized quota publication. Only
/// `WidgetSnapshotPublisher` calls it; see `AppGroupQuotaFile` for the files.
extension AppGroupSnapshotStore {
	enum QuotaWithdrawalOutcome: Equatable, Sendable {
		/// The refusal is written and was read back.
		case refused
		/// It could not be written, but the draft it was about is gone.
		case unmatched
		/// No decision was made. Re-read and try the same evidence again.
		case retry
		/// A newer business position already replaced this operation.
		case superseded
		/// The draft may still be readable.
		case failed
	}

	func authorizedQuota() -> AppGroupAuthorizedQuota? { AppGroupQuotaReader(directoryURL: directoryURL).read() }

	/// The receipts and fault slots as they are on disk. Missing or unusable
	/// receipts allow nothing and are rebuilt by the next change.
	func quotaState() throws -> (receipts: AppGroupQuotaReceipts, faults: AppGroupQuotaFaults) {
		try quotaState(in: AppGroupQuotaDirectory(directoryURL))
	}

	private func quotaReceipts(in directory: AppGroupQuotaDirectory) throws -> AppGroupQuotaReceipts {
		do { return AppGroupQuotaReceipts.decode(try directory.read(AppGroupQuotaFile.receipts)) ?? .init() }
		catch AppGroupSnapshotByteReadError.missing { return .init() }
	}

	private func quotaState(in directory: AppGroupQuotaDirectory) throws -> (receipts: AppGroupQuotaReceipts, faults: AppGroupQuotaFaults) {
		let faults = (try? directory.read(AppGroupQuotaFile.faults)).flatMap(AppGroupQuotaFaults.init)
		return (try quotaReceipts(in: directory), faults ?? .init())
	}

	/// The writer lease covers allocation, staging, receipt switch and cleanup.
	/// Readers need only the shorter authorization lock at the switch.
	func publishQuota(
		_ drafts: [(client: AppGroupQuotaClient, entry: AppGroupQuotaReceipts.Entry)], settings: AppGroupQuotaSettings?,
		expected: AppGroupQuotaReceipts? = nil
	) throws -> Set<String> {
		if writer == nil { return try acquiringWriter().publishQuota(drafts, settings: settings, expected: expected) }
		let directory = try AppGroupQuotaDirectory(directoryURL)
		let (receipts, faults) = try quotaState(in: directory)
		let names = try FileManager.default.contentsOfDirectory(atPath: directoryURL.path)
		let used = receipts.clients.values.map(\.publicationID) + faults.slots.values.map(\.publicationID)
		let publicationID = try Self.increment((used + names.compactMap(AppGroupQuotaFile.publicationID)).max() ?? 0)
		let baseline = expected ?? receipts
		defer {
			// On either side of rename, only the current receipt can decide.
			try? directory.locked(exclusive: true) {
				removeUnusedQuotaDrafts(try quotaReceipts(in: directory), in: directory)
			}
		}
		var written = [String: AppGroupQuotaReceipts.Entry]()
		var bytes = [String: Data]()
		for (client, entry) in drafts {
			var entry = entry
			(entry.publicationID, entry.allowed, entry.reason) = (publicationID, true, nil)
			let draft = AppGroupQuotaDraft(publicationID: publicationID, withdrawalSequence: entry.withdrawalSequence, client: client)
			if let data = try? writeQuotaDraft(draft) {
				written[client.client] = entry
				bytes[client.client] = data
			}
		}
		return try approveQuota(written, settings: settings, expected: baseline, bytes: bytes)
	}

	private static func increment(_ number: UInt64) throws -> UInt64 {
		guard number < .max else { throw AppGroupSnapshotStoreError.oversizedSnapshot }
		return number + 1
	}

	private func writeQuotaDraft(_ draft: AppGroupQuotaDraft) throws -> Data {
		let client = draft.client.client
		try beforeQuotaOperation(.writeDraft(client: client))
		let encoder = JSONEncoder()
		encoder.outputFormatting = [.sortedKeys]
		let bytes = try encoder.encode(draft)
		let name = AppGroupQuotaFile.draft(client, draft.publicationID)
		try Self.writePrivateFile(bytes, to: directoryURL.appendingPathComponent(name, isDirectory: false))
		guard try AppGroupQuotaDirectory(directoryURL).read(name) == bytes else { throw AppGroupSnapshotStoreError.unreadableSnapshot }
		return bytes
	}

	/// A draft prepared before a withdrawal, or numbered at or below what was
	/// already decided for its client, is refused.
	func approveQuota(
		_ entries: [String: AppGroupQuotaReceipts.Entry], settings: AppGroupQuotaSettings?,
		expected: AppGroupQuotaReceipts, bytes: [String: Data]
	) throws -> Set<String> {
		if writer == nil { return try acquiringWriter().approveQuota(entries, settings: settings, expected: expected, bytes: bytes) }
		var approved = Set<String>()
		try changeQuotaReceipts(.approval) { receipts, directory in
			guard let faults = AppGroupQuotaFaults(try directory.read(AppGroupQuotaFile.faults)) else {
				throw AppGroupSnapshotStoreError.unreadableSnapshot
			}
			if let settings, expected == receipts {
				(receipts.reading, receipts.selectedClients) = (settings.reading, settings.selectedClients)
			}
			for (client, entry) in entries {
				let current = receipts.clients[client] ?? .init()
				let currentFloor = current.sequenceFloor(for: client) ?? -1
				guard !faults.marks(.expired, client, current), !faults.marks(.withdrawalFailing, client, current),
					try pendingOrder(client, in: directory) == nil,
					entry.publicationID > current.publicationID, entry.withdrawalSequence == current.withdrawalSequence,
					expected.clients[client] == receipts.clients[client], current.accepts(entry.position),
					!entry.position.changesContext(from: current.position),
					entry.retiredRoots == current.retiredRoots,
					entry.generation >= current.generation,
					entry.generation > current.generation || (entry.rejectedThrough ?? -1) >= currentFloor,
					entry.generation > current.generation || entry.sequence >= current.sequence,
					entry.generation > current.generation || entry.sequence > currentFloor,
					entry.sequence > (entry.rejectedThrough ?? -1),
					let data = bytes[client], (try? directory.read(AppGroupQuotaFile.draft(client, entry.publicationID))) == data,
					AppGroupQuotaDraft.decode(data, client: client, entry: entry) != nil else { continue }
				receipts.clients[client] = entry
				approved.insert(client)
			}
		}
		return approved
	}

	/// A deletion stops today's display but must not erase the evidence needed
	/// to reject a replay tomorrow. Only the writer consumes this journal.
	private func pendingName(_ client: String) -> String { AppGroupQuotaFile.pendingPrefix + client }

	private func pendingOrder(_ client: String, in directory: AppGroupQuotaDirectory) throws -> AppGroupQuotaWithdrawalOrder? {
		do { return try JSONDecoder().decode(AppGroupQuotaWithdrawalOrder.self, from: directory.read(pendingName(client))) }
		catch AppGroupSnapshotByteReadError.missing { return nil }
	}

	func pendingWithdrawals() -> [String: AppGroupQuotaWithdrawalOrder] {
		guard let directory = try? AppGroupQuotaDirectory(directoryURL) else { return [:] }
		var result = [String: AppGroupQuotaWithdrawalOrder]()
		for client in DesktopSubscriptionClientV1.supportedClients {
			result[client] = try? pendingOrder(client, in: directory)
			// If allocation of a journal failed, a missing authorized draft
			// still fences that observation. Never infer deletion from EACCES.
			if result[client] == nil, let entry = try? quotaReceipts(in: directory).clients[client], entry.allowed {
				do { _ = try directory.read(AppGroupQuotaFile.draft(client, entry.publicationID)) }
				catch AppGroupSnapshotByteReadError.missing {
					result[client] = .init(reason: .unrecognized, permanent: true, expected: entry)
				} catch {}
			}
		}
		return result
	}

	private func journal(_ order: AppGroupQuotaWithdrawalOrder, for client: String, in directory: AppGroupQuotaDirectory) throws {
		if try pendingOrder(client, in: directory) == order { return }
		let name = pendingName(client)
		let temp = name + ".tmp"
		unlinkat(directory.descriptor, temp, 0)
		let bytes = try JSONEncoder().encode(order)
		try Self.writePrivateFile(bytes, to: directoryURL.appendingPathComponent(temp))
		guard renameat(directory.descriptor, temp, directory.descriptor, name) == 0,
			fsync(directory.descriptor) == 0, try directory.read(name) == bytes else { throw AppGroupSnapshotStoreError.unreadableSnapshot }
	}

	/// Refuses what these clients show. If the refusal cannot be written the
	/// draft itself is removed, which leaves the old receipt matching nothing.
	func withdrawQuota(
		_ orders: [String: AppGroupQuotaWithdrawalOrder], settings: AppGroupQuotaSettings?
	) -> [String: QuotaWithdrawalOutcome] {
		if writer == nil {
			guard let owner = try? acquiringWriter() else { return orders.mapValues { _ in .retry } }
			return owner.withdrawQuota(orders, settings: settings)
		}
		var outcomes = orders.mapValues { _ in QuotaWithdrawalOutcome.retry }
		var targets = [String: AppGroupQuotaReceipts.Entry]()
		do {
			try changeQuotaReceipts(.withdrawal) { receipts, _ in
				for (client, order) in orders {
					var entry = receipts.clients[client] ?? .init()
					guard entry.accepts(order.position) else { outcomes[client] = .superseded; continue }
					// An order with a position is judged by it alone, whoever wrote
					// last. One without can only mean the account it was made for.
					if let expected = order.expected, expected != entry, order.position.root == nil {
						if !entry.allowed && entry.reason == order.reason && entry.withdrawalSequence > expected.withdrawalSequence {
							outcomes[client] = .refused
						} else if !entry.continues(expected) {
							outcomes[client] = .superseded
						}
						continue
					}
					// Another writer already moved to what this order asked for.
					if order.onlyReplaces, !order.position.changesContext(from: entry.position),
						(order.generation ?? 0) <= entry.generation, (order.rejectedThrough ?? -1) < entry.sequence {
						outcomes[client] = entry.allowed ? .superseded : .refused
						continue
					}
					targets[client] = entry
					entry.advance(to: order.position)
					let generation = order.generation ?? entry.generation
					guard generation >= entry.generation else { outcomes[client] = .superseded; continue }
					if generation > entry.generation {
						entry.generation = generation
						entry.sequence = 0
						entry.rejectedThrough = nil
						entry.permanent = false
					}
					if let sequence = order.sequence, sequence < entry.sequence, sequence != 0,
						(order.rejectedThrough ?? -1) < entry.sequence { outcomes[client] = .superseded; continue }
					if entry.allowed { entry.withdrawalSequence = try Self.increment(entry.withdrawalSequence) }
					(entry.allowed, entry.reason) = (false, order.reason)
					entry.sequence = max(entry.sequence, order.sequence ?? 0)
					entry.reject(through: order.rejectedThrough)
					if order.permanent {
						entry.permanent = true
						// The order refuses the old draft immediately. For
						// Antigravity its generation is the acceptance floor:
						// a qualified successor can reuse sequence zero.
						if client == "antigravity", entry.sequence == 0 {
							entry.rejectedThrough = entry.sequenceFloor(for: client)
						} else {
							entry.reject(through: entry.sequence)
						}
					}
					receipts.clients[client] = entry
					outcomes[client] = .refused
				}
				if outcomes.values.allSatisfy({ $0 == .refused }), let settings {
					(receipts.reading, receipts.selectedClients) = (settings.reading, settings.selectedClients)
				}
			}
			if let directory = try? AppGroupQuotaDirectory(directoryURL) {
				for (client, result) in outcomes where result == .refused || result == .superseded {
					unlinkat(directory.descriptor, pendingName(client), 0)
				}
			}
		} catch {
			for (client, order) in orders where outcomes[client] != .superseded {
				guard let target = targets[client] else { outcomes[client] = .failed; continue }
				outcomes[client] = removeShownQuotaDraft(client, expected: target, order: order)
			}
		}
		return outcomes
	}

	private func removeShownQuotaDraft(_ client: String, expected: AppGroupQuotaReceipts.Entry,
		order: AppGroupQuotaWithdrawalOrder) -> QuotaWithdrawalOutcome {
		do {
			let directory = try AppGroupQuotaDirectory(directoryURL)
			return try directory.locked(exclusive: true) {
				let entry = try quotaReceipts(in: directory).clients[client] ?? .init()
				guard entry == expected else { return .retry }
				try? journal(order, for: client, in: directory)
				guard entry.allowed else { return .unmatched }
				try beforeQuotaOperation(.removeDraft(client: client))
				let name = AppGroupQuotaFile.draft(client, entry.publicationID)
				guard unlinkat(directory.descriptor, name, 0) == 0 || errno == ENOENT else { return .failed }
				do { _ = try directory.read(name) } catch AppGroupSnapshotByteReadError.missing { return .unmatched }
				return .failed
			}
		} catch { return .failed }
	}

	/// One receipt replacement under the exclusive lock, read back before the
	/// lock is released. Bytes that would not change are not written.
	private func changeQuotaReceipts(
		_ change: AppGroupQuotaOperation.Change,
		_ edit: (inout AppGroupQuotaReceipts, AppGroupQuotaDirectory) throws -> Void
	) throws {
		let directory = try AppGroupQuotaDirectory(directoryURL)
		try directory.locked(exclusive: true) {
			if change == .approval { try ensureQuotaFaultFile(in: directory) }
			let before = try quotaReceipts(in: directory)
			var receipts = before
			try edit(&receipts, directory)
			if receipts != before {
				try beforeQuotaOperation(.writeReceipts(change))
				try replaceQuotaReceipts(receipts, in: directory)
				try beforeQuotaOperation(.readBackReceipts(change))
				guard try AppGroupQuotaReceipts.decode(directory.read(AppGroupQuotaFile.receipts)) == receipts else {
					throw AppGroupSnapshotStoreError.unreadableSnapshot
				}
			}
			// A mark is cleared only once the receipts no longer show its draft.
			if change == .withdrawal {
				do { try ensureQuotaFaultFile(in: directory) }
				catch { Self.faultLog.error("quota_fault_slot_unavailable") }
			}
			let faults = (try? directory.read(AppGroupQuotaFile.faults)).flatMap(AppGroupQuotaFaults.init)
			for (client, slot) in faults?.slots ?? [:] where change == .withdrawal && slot.state != .normal {
				guard let entry = receipts.clients[client], !entry.allowed, entry.withdrawalSequence >= slot.withdrawalSequence else { continue }
				try? writeQuotaFaultSlot(.init(publicationID: entry.publicationID, withdrawalSequence: entry.withdrawalSequence), for: client, in: directory)
			}
			if change == .withdrawal { removeUnusedQuotaDrafts(receipts, in: directory) }
		}
	}

	private func replaceQuotaReceipts(_ receipts: AppGroupQuotaReceipts, in directory: AppGroupQuotaDirectory) throws {
		let encoder = JSONEncoder()
		encoder.outputFormatting = [.sortedKeys]
		let temporary = ".\(AppGroupQuotaFile.receipts).tmp"
		unlinkat(directory.descriptor, temporary, 0)
		try Self.writePrivateFile(encoder.encode(receipts), to: directoryURL.appendingPathComponent(temporary, isDirectory: false))
		guard renameat(directory.descriptor, temporary, directory.descriptor, AppGroupQuotaFile.receipts) == 0,
			fsync(directory.descriptor) == 0 else { throw Self.currentPOSIXError() }
	}

	private func removeUnusedQuotaDrafts(_ receipts: AppGroupQuotaReceipts, in directory: AppGroupQuotaDirectory) {
		let used = Set(receipts.clients.filter(\.value.allowed).map { AppGroupQuotaFile.draft($0.key, $0.value.publicationID) })
		let names = (try? FileManager.default.contentsOfDirectory(atPath: directoryURL.path)) ?? []
		for name in names where !used.contains(name) && AppGroupQuotaFile.publicationID(ofDraft: name) != nil {
			unlinkat(directory.descriptor, name, 0)
		}
	}

	private static let faultLog = Logger(subsystem: "com.kitdine.agentdeck", category: "quota-storage")

	/// Exists before anything is allowed, so that signalling a failed
	/// withdrawal never needs a new file.
	private func ensureQuotaFaultFile(in directory: AppGroupQuotaDirectory) throws {
		do {
			if AppGroupQuotaFaults(try directory.read(AppGroupQuotaFile.faults)) != nil { return }
		} catch AppGroupSnapshotByteReadError.unsafeFile {
			Self.faultLog.error("quota_fault_slot_unsafe")
			// Repair permissions only on our own singly-linked regular file.
			let file = openat(directory.descriptor, AppGroupQuotaFile.faults, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
			guard file >= 0 else { throw AppGroupSnapshotStoreError.insecureFile }
			defer { close(file) }
			var status = stat()
			guard fstat(file, &status) == 0, status.st_uid == geteuid(), status.st_nlink == 1,
				status.st_mode & S_IFMT == S_IFREG, fchmod(file, 0o600) == 0 else { throw AppGroupSnapshotStoreError.insecureFile }
			if AppGroupQuotaFaults(try AppGroupQuotaDirectory.contents(of: file)) != nil { return }
		} catch AppGroupSnapshotByteReadError.missing {}
		unlinkat(directory.descriptor, AppGroupQuotaFile.faults, 0)
		try Self.writePrivateFile(AppGroupQuotaFaults.empty, to: directoryURL.appendingPathComponent(AppGroupQuotaFile.faults, isDirectory: false))
	}

	/// Marks the draft `client` still shows and reads the mark back. False when
	/// nothing was marked: the client shows no draft, or not the expected one.
	func markQuotaFault(_ state: AppGroupQuotaFaults.State, for client: String, expected: AppGroupQuotaReceipts.Entry? = nil) throws -> Bool {
		if writer == nil { return try acquiringWriter().markQuotaFault(state, for: client, expected: expected) }
		let directory = try AppGroupQuotaDirectory(directoryURL)
		return try directory.locked(exclusive: true) {
			guard let entry = try quotaReceipts(in: directory).clients[client], entry.allowed else { return false }
			guard expected == nil || expected == entry else { return false }
			if let faults = AppGroupQuotaFaults(try directory.read(AppGroupQuotaFile.faults)),
				faults.marks(.expired, client, entry) { return true }
			try writeQuotaFaultSlot(.init(state: state, publicationID: entry.publicationID, withdrawalSequence: try Self.increment(entry.withdrawalSequence)), for: client, in: directory)
			return true
		}
	}

	/// Overwrites one fixed slot in place. The caller holds the exclusive lock.
	private func writeQuotaFaultSlot(_ slot: AppGroupQuotaFaults.Slot, for client: String, in directory: AppGroupQuotaDirectory) throws {
		guard let offset = AppGroupQuotaFaults.offset(of: client) else { return }
		try beforeQuotaOperation(.writeFaultSlot(client: client))
		let file = openat(directory.descriptor, AppGroupQuotaFile.faults, O_RDWR | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
		guard file >= 0 else { throw Self.currentPOSIXError() }
		defer { close(file) }
		guard AppGroupQuotaFaults(try AppGroupQuotaDirectory.contents(of: file)) != nil else { throw AppGroupSnapshotStoreError.insecureFile }
		let line = AppGroupQuotaFaults.line(client, slot)
		let written = line.withUnsafeBytes { pwrite(file, $0.baseAddress, $0.count, off_t(offset)) }
		guard written == line.count, fsync(file) == 0 else { throw Self.currentPOSIXError() }
		guard AppGroupQuotaFaults(try AppGroupQuotaDirectory.contents(of: file))?.slots[client] == slot else {
			throw AppGroupSnapshotStoreError.unreadableSnapshot
		}
	}
}

private enum AppGroupPresentationCode {
	private static let allowed = Set([
		"database_missing",
		"health_unavailable",
		"pricing_incomplete",
		"provider_unavailable",
		"sessions_unavailable",
		"usage_unavailable",
	])

	static func filter(_ values: [String]) -> [String] {
		Array(Set(values.filter(allowed.contains))).sorted()
	}
}

public enum AppGroupSnapshotStoreError: Error, Equatable, Sendable {
	case insecureDirectory
	case insecureFile
	case oversizedSnapshot
	case unreadableSnapshot
	case unsupportedSchemaVersion(Int)
}
