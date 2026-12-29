import Foundation

/// In-memory main-refresh observation. Never included in a snapshot or Widget.
@_spi(DesktopApp) public struct DesktopUsageRoundObservation: Equatable, Sendable {
	public let malformed: Int64
	public let hasSourceIssues: Bool
}

public enum DesktopWireError: Error, Equatable, Sendable, LocalizedError {
	case invalidEnvelope
	case invalidTimestamp
	case unsupportedWireVersion(Int)

    public var errorDescription: String? {
        switch self {
		case .invalidEnvelope:
			return "Invalid desktop wire envelope."
		case .invalidTimestamp:
			return "Invalid desktop wire timestamp."
		case let .unsupportedWireVersion(version):
            return "Unsupported desktop wire version \(version)."
        }
    }
}

public struct DesktopWireOutputErrorV1: Codable, Equatable, Sendable {
    public let code: String
    public let message: String
}

public struct DesktopWireEnvelopeV1: Codable, Equatable, Sendable {
    public static let schemaVersion = 1
    public static let command = "desktop.snapshot"

    public let schemaVersion: Int
    public let command: String
    public let generatedAt: String
    public let data: DesktopSnapshotV1
    public let warnings: [String]
    public let partial: Bool
    public let error: DesktopWireOutputErrorV1?

    enum CodingKeys: String, CodingKey {
        case schemaVersion = "schema_version"
        case command
        case generatedAt = "generated_at"
        case data
        case warnings
        case partial
        case error
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let schemaVersion = try container.decode(Int.self, forKey: .schemaVersion)
        let command = try container.decode(String.self, forKey: .command)
        let generatedAt = try container.decode(String.self, forKey: .generatedAt)
        let data = try container.decode(DesktopSnapshotV1.self, forKey: .data)
        let warnings = try container.decode([String].self, forKey: .warnings)
        let partial = try container.decode(Bool.self, forKey: .partial)
        let error = try container.decodeIfPresent(DesktopWireOutputErrorV1.self, forKey: .error)

        guard schemaVersion == Self.schemaVersion,
              command == Self.command,
              error == nil
        else {
            throw DesktopWireError.invalidEnvelope
        }
		guard data.wireVersion == DesktopSnapshotV1.wireVersion else {
			throw DesktopWireError.unsupportedWireVersion(data.wireVersion)
		}
		guard isRFC3339Timestamp(generatedAt),
			isRFC3339Timestamp(data.generatedAt),
			isRFC3339Timestamp(data.nextRefreshAt)
		else {
			throw DesktopWireError.invalidTimestamp
		}

        self.schemaVersion = schemaVersion
        self.command = command
        self.generatedAt = generatedAt
        self.data = data
        self.warnings = warnings
        self.partial = partial
        self.error = error
    }

    /// Codex PR #5 twelfth review, P2: see DesktopSnapshotV1.replacingSubscription.
    func replacingSubscription(_ subscription: DesktopSubscriptionSnapshotV1) -> DesktopWireEnvelopeV1 {
        DesktopWireEnvelopeV1(
            schemaVersion: schemaVersion, command: command, generatedAt: generatedAt,
            data: data.replacingSubscription(subscription), warnings: warnings, partial: partial, error: error
        )
    }

    var withholdingUnprotectedQuota: DesktopWireEnvelopeV1 {
        replacingSubscription(data.subscription.withholdingUnprotectedQuota)
    }

    /// See DesktopSubscriptionSnapshotV1.answering.
    func answering(_ requestID: String) -> DesktopWireEnvelopeV1 {
        replacingSubscription(data.subscription.answering(requestID))
    }

    init(schemaVersion: Int, command: String, generatedAt: String, data: DesktopSnapshotV1, warnings: [String], partial: Bool, error: DesktopWireOutputErrorV1?) {
        self.schemaVersion = schemaVersion
        self.command = command
        self.generatedAt = generatedAt
        self.data = data
        self.warnings = warnings
        self.partial = partial
        self.error = error
    }
}

public struct DesktopSnapshotV1: Codable, Equatable, Sendable {
    public static let wireVersion = 1

    public let wireVersion: Int
    public let generatedAt: String
    public let nextRefreshAt: String
    public let provider: DesktopProviderSnapshotV1
    public let usage: DesktopUsageSnapshotV1
    public let pricing: DesktopRequestPricingV1?
    public let sessions: DesktopSessionsSnapshotV1
    public let health: DesktopHealthSnapshotV1
    public let subscription: DesktopSubscriptionSnapshotV1
    /// The additive session-scope view. `sessions` above keeps describing
    /// every indexed session and is never read as a scoped figure.
    public let sessionScopeView: DesktopSessionScopeFieldV1

    enum CodingKeys: String, CodingKey {
        case wireVersion = "wire_version"
        case generatedAt = "generated_at"
        case nextRefreshAt = "next_refresh_at"
        case provider
        case usage
        case pricing
        case sessions
        case health
        case subscription
        case sessionScopeView = "session_scope_view"
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        wireVersion = try container.decode(Int.self, forKey: .wireVersion)
        generatedAt = try container.decode(String.self, forKey: .generatedAt)
        nextRefreshAt = try container.decode(String.self, forKey: .nextRefreshAt)
        provider = try container.decode(DesktopProviderSnapshotV1.self, forKey: .provider)
        usage = try container.decode(DesktopUsageSnapshotV1.self, forKey: .usage)
        pricing = try container.decodeIfPresent(DesktopRequestPricingV1.self, forKey: .pricing)
        sessions = try container.decode(DesktopSessionsSnapshotV1.self, forKey: .sessions)
        health = try container.decode(DesktopHealthSnapshotV1.self, forKey: .health)
        // C11's section is additive and does not raise `wire_version`: a payload
        // that predates it decodes as unavailable, which renders as not probed.
        subscription = try container.decodeIfPresent(DesktopSubscriptionSnapshotV1.self, forKey: .subscription) ?? .unavailable
        // Additive too, but its absence is legacy, not an empty Work view; and a
        // view this consumer cannot trust degrades only the session area.
        if !container.contains(.sessionScopeView) || (try? container.decodeNil(forKey: .sessionScopeView)) == true {
            sessionScopeView = .absent
        } else if let view = try? container.decode(DesktopSessionScopeViewV1.self, forKey: .sessionScopeView) {
            sessionScopeView = .present(view)
        } else {
            sessionScopeView = .invalid
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(wireVersion, forKey: .wireVersion)
        try container.encode(generatedAt, forKey: .generatedAt)
        try container.encode(nextRefreshAt, forKey: .nextRefreshAt)
        try container.encode(provider, forKey: .provider)
        try container.encode(usage, forKey: .usage)
        try container.encodeIfPresent(pricing, forKey: .pricing)
        try container.encode(sessions, forKey: .sessions)
        try container.encode(health, forKey: .health)
        try container.encode(subscription, forKey: .subscription)
        try container.encodeIfPresent(sessionScopeView.view, forKey: .sessionScopeView)
    }

    /// Codex PR #5 twelfth review, P2: lets a quota-only refresh publish a
    /// fresher subscription section into an already-retained snapshot
    /// without rerunning the expensive session/usage scan the rest of it
    /// came from.
    func replacingSubscription(_ subscription: DesktopSubscriptionSnapshotV1) -> DesktopSnapshotV1 {
        DesktopSnapshotV1(
            wireVersion: wireVersion, generatedAt: generatedAt, nextRefreshAt: nextRefreshAt,
            provider: provider, usage: usage, sessions: sessions, health: health, subscription: subscription,
            sessionScopeView: sessionScopeView, pricing: pricing
        )
    }

    init(
        wireVersion: Int, generatedAt: String, nextRefreshAt: String, provider: DesktopProviderSnapshotV1,
        usage: DesktopUsageSnapshotV1, sessions: DesktopSessionsSnapshotV1, health: DesktopHealthSnapshotV1,
        subscription: DesktopSubscriptionSnapshotV1, sessionScopeView: DesktopSessionScopeFieldV1 = .absent,
        pricing: DesktopRequestPricingV1? = nil
    ) {
        self.wireVersion = wireVersion
        self.generatedAt = generatedAt
        self.nextRefreshAt = nextRefreshAt
        self.provider = provider
        self.usage = usage
        self.pricing = pricing
        self.sessions = sessions
        self.health = health
        self.subscription = subscription
        self.sessionScopeView = sessionScopeView
    }
}

public struct DesktopRequestPricingV1: Codable, Equatable, Sendable {
	public let version: Int
	public let validUntil: String
	public let scopes: [DesktopPricingScopeV1]

	enum CodingKeys: String, CodingKey {
		case version, scopes
		case validUntil = "valid_until"
	}

	public func scope(_ client: String) -> DesktopPricingScopeV1? {
		guard version == 1 else { return nil }
		return scopes.first { $0.client == client }
	}
}

public struct DesktopPricingScopeV1: Codable, Equatable, Sendable {
	public let client: String
	public let periods: [DesktopPricingPeriodV1]
	public let daily: [DesktopPricingBucketV1]
	public let hourly: [DesktopPricingBucketV1]
	public let rhythm: [DesktopPricingBucketV1]?

	public func period(_ key: String) -> DesktopPricingPeriodV1? {
		periods.first { $0.period == key }
	}
}

public struct DesktopPricingPeriodV1: Codable, Equatable, Sendable {
	public let period: String
	public let pricing: DesktopPricingReportV1
	public let models: [DesktopPricingRowV1]
	public let tiers: [DesktopPricingRowV1]
	public let quality: [DesktopPricingRowV1]
	/// Absent from helpers older than the provider totals.
	public let providers: [DesktopPricingRowV1]?
	public let peak: DesktopPricingBucketV1?
}

public struct DesktopPricingBucketV1: Codable, Equatable, Sendable {
	public let key: String
	public let pricing: DesktopPricingReportV1
}

public struct DesktopPricingRowV1: Codable, Equatable, Sendable {
	public let key: String
	public let client: String?
	public let provider: String?
	public let tokens: Int64
	public let share: String?
	/// Absent from older helpers, as are the reasons.
	public let calls: Int64?
	public let unpricedReasons: [String]?
	public let mappings: [DesktopPricingMappingV1]?
	public let unmappedUnpricedCalls: Int64?
	public let unmappedReasons: [String]?
	public let pricing: DesktopPricingReportV1

	enum CodingKeys: String, CodingKey {
		case key, client, provider, tokens, share, calls, pricing
		case unpricedReasons = "unpriced_reasons"
		case mappings
		case unmappedUnpricedCalls = "unmapped_unpriced_calls"
		case unmappedReasons = "unmapped_reasons"
	}
}

public struct DesktopPricingMappingV1: Codable, Equatable, Sendable {
	public let evidenceClass: String
	public let resolvedModel: String
	public let ruleID: String?
	public let effectiveFrom: String?
	public let scope: DesktopPricingMappingScopeV1?
	public let calls: Int64
	public let pricedCalls: Int64
	public let rateMissingCalls: Int64
	/// Display days are supplied only on the menu-bar projection.
	public let fromDate: String?
	public let untilDate: String?

	enum CodingKeys: String, CodingKey {
		case evidenceClass = "evidence_class"
		case resolvedModel = "resolved_model"
		case ruleID = "rule_id"
		case effectiveFrom = "effective_from"
		case scope, calls
		case pricedCalls = "priced_calls"
		case rateMissingCalls = "rate_missing_calls"
		case fromDate = "from_date"
		case untilDate = "until_date"
	}

	public var isResponseFact: Bool { evidenceClass == "response_fact" }

	public var otherUnpricedCalls: Int64 {
		let total = max(0, calls)
		let unpriced = total - min(total, max(0, pricedCalls))
		return unpriced - min(unpriced, max(0, rateMissingCalls))
	}

	public static func ordered(_ groups: [Self]) -> [Self] {
		let dated = groups.map { ($0, instantKey($0.effectiveFrom)) }
		return dated.sorted { left, right in
			if left.0.isResponseFact != right.0.isResponseFact { return !left.0.isResponseFact }
			if !left.0.isResponseFact, left.1 != right.1 { return left.1 < right.1 }
			if left.0.resolvedModel != right.0.resolvedModel { return left.0.resolvedModel < right.0.resolvedModel }
			return (left.0.ruleID ?? "") < (right.0.ruleID ?? "")
		}.map { $0.0 }
	}

	private static func instantKey(_ value: String?) -> (Date, String) {
		guard let value else { return (.distantFuture, "") }
		guard let dot = value.firstIndex(of: ".") else {
			return (DesktopTimestamp.date(from: value) ?? .distantFuture, "000000000")
		}
		// Date can round two different nanosecond starts to the same value.
		// Compare whole-second instants first, then the RFC 3339 fraction.
		let digits = value[value.index(after: dot)...].prefix(while: \.isNumber)
		let whole = String(value[..<dot]) + String(value[digits.endIndex...])
		let fraction = String(digits.prefix(9)).padding(toLength: 9, withPad: "0", startingAt: 0)
		return (DesktopTimestamp.date(from: whole) ?? .distantFuture, fraction)
	}
}

public struct DesktopPricingMappingScopeV1: Codable, Equatable, Sendable {
	public let endpoint: String
	public let includeChannels: [String]

	enum CodingKeys: String, CodingKey {
		case endpoint
		case includeChannels = "include_channels"
	}

	public static let channelSeparator = "Pricing channel separator"
	private static let channelOrder = ["api_key", "personal_subscription", "enterprise_usd"]

	public func label(localized: (String) -> String, route: Bool = false) -> String {
		let channels = Set(includeChannels)
		let order = Self.channelOrder.filter { channels.contains($0) } + channels.subtracting(Self.channelOrder).sorted()
		let names = order.map { channel in
			switch channel {
			case "api_key": "API key"
			case "personal_subscription": localized("personal subscription")
			case "enterprise_usd": "Enterprise USD"
			default: channel
			}
		}
		let separator = localized(Self.channelSeparator)
		let compact = String(format: localized("official %@"), names.joined(separator: separator))
		guard route else { return compact }
		let endsInLatin = names.last?.last.map { $0.isASCII && $0.isLetter } ?? false
		let space = separator == "、" && !endsInLatin ? "" : " "
		return compact + space + localized(names.count == 1 ? "route" : "routes")
	}
}

/// Maps both surfaces' reason codes to the same short localized meaning.
public enum DesktopPricingReason: CaseIterable, Equatable, Sendable {
	case experimental, unconfirmed, unresolved, component

	public init(code: String) {
		switch code {
		case "model_experimental": self = .experimental
		case "model_mapping_unproven": self = .unconfirmed
		case "model_unresolved": self = .unresolved
		default: self = .component
		}
	}

	public static func ordered(_ codes: [String]) -> [Self] {
		let reasons = codes.map(Self.init(code:))
		return allCases.filter { reasons.contains($0) }
	}

	public var shortKey: String {
		switch self {
		case .experimental: "Experimental model"
		case .unconfirmed: "Model not confirmed"
		case .unresolved: "Model without a price"
		case .component: "Some calls have no price"
		}
	}
}

public struct DesktopPricingReportV1: Codable, Equatable, Sendable {
	public let version: Int
	public let ruleSet: String
	public let apiEquivalent: DesktopPricingAmountV1
	public let providerEstimate: DesktopPricingAmountV1?
	public let reference: DesktopPricingReferenceV1?
	public let reasons: [String]
	/// The observed names of models without a price; absent from older helpers.
	public let unpricedModels: [String]?
	public let referenceDetails: [DesktopPricingReferenceV1]?
	public let sources: [DesktopPricingRuleSourceV1]?

	enum CodingKeys: String, CodingKey {
		case version, reference, reasons, sources
		case unpricedModels = "unpriced_models"
		case ruleSet = "rule_set"
		case apiEquivalent = "api_equivalent"
		case providerEstimate = "provider_estimate"
		case referenceDetails = "reference_details"
	}
}

public struct DesktopPricingAmountV1: Codable, Equatable, Sendable {
	public let currency: String
	public let status: String
	public let amount: String?
	public let knownAmount: String?

	enum CodingKeys: String, CodingKey {
		case currency, status, amount
		case knownAmount = "known_amount"
	}
}

public struct DesktopPricingReferenceV1: Codable, Equatable, Sendable {
	public let basis: String
	public let currency: String
	public let amount: String?
	public let asOf: String?
	public let lower: String?
	public let upper: String?
	public let tier: String?
	public let contextUnit: String?
	public let ttlCandidates: [String]?

	enum CodingKeys: String, CodingKey {
		case basis, currency, amount, lower, upper, tier
		case asOf = "as_of"
		case contextUnit = "context_unit"
		case ttlCandidates = "ttl_candidates"
	}
}

public struct DesktopPricingRuleSourceV1: Codable, Equatable, Sendable {
	public let ruleID: String
	public let sourceURL: String
	public let effectiveFrom: DesktopPricingBoundaryV1?
	public let effectiveUntil: DesktopPricingBoundaryV1?

	enum CodingKeys: String, CodingKey {
		case ruleID = "rule_id"
		case sourceURL = "source_url"
		case effectiveFrom = "effective_from"
		case effectiveUntil = "effective_until"
	}
}

public struct DesktopPricingBoundaryV1: Codable, Equatable, Sendable {
	public let value: String
	public let precision: String
	public let timeZone: String?

	enum CodingKeys: String, CodingKey {
		case value, precision
		case timeZone = "timezone"
	}
}

public struct DesktopProviderSnapshotV1: Codable, Equatable, Sendable {
    public let available: Bool
    public let routes: [DesktopProviderRouteV1]
	public let candidates: [DesktopProviderCandidateV1]

	enum CodingKeys: String, CodingKey {
		case available
		case routes
		case candidates
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		available = try container.decode(Bool.self, forKey: .available)
		routes = try container.decode([DesktopProviderRouteV1].self, forKey: .routes)
		candidates = try container.decodeIfPresent([DesktopProviderCandidateV1].self, forKey: .candidates) ?? []
	}
}

public struct DesktopProviderRouteV1: Codable, Equatable, Sendable {
    public let client: String
    public let provider: String
    public let selectedAt: String?
    public let viaWrapper: Bool

    enum CodingKeys: String, CodingKey {
        case client
        case provider
        case selectedAt = "selected_at"
        case viaWrapper = "via_wrapper"
    }
}

public struct DesktopProviderCandidateV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { provider }
	public let provider: String
	public let builtIn: Bool
	public let clients: [String]
	public let credentials: [DesktopProviderCredentialV1]
	public let hasWrapper: Bool
	public let ready: Bool
	public let options: [DesktopProviderSwitchOptionV1]

	enum CodingKeys: String, CodingKey {
		case provider
		case builtIn = "built_in"
		case clients
		case credentials
		case hasWrapper = "has_wrapper"
		case ready
		case options
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		provider = try container.decode(String.self, forKey: .provider)
		builtIn = try container.decode(Bool.self, forKey: .builtIn)
		clients = try container.decode([String].self, forKey: .clients)
		credentials = try container.decode([DesktopProviderCredentialV1].self, forKey: .credentials)
		hasWrapper = try container.decode(Bool.self, forKey: .hasWrapper)
		ready = try container.decode(Bool.self, forKey: .ready)
		options = try container.decodeIfPresent([DesktopProviderSwitchOptionV1].self, forKey: .options) ?? []
	}
}

public struct DesktopProviderCredentialV1: Codable, Equatable, Sendable {
	public let name: String
	public let clients: [String]
	public let present: Bool
}

public struct DesktopProviderSwitchOptionV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String {
		[client, provider, credential ?? "", viaWrapper ? "via" : "direct"].joined(separator: "\u{0}")
	}
	public let client: String
	public let provider: String
	public let credential: String?
	public let viaWrapper: Bool
	public let ready: Bool
	public let reasonCode: String?

	enum CodingKeys: String, CodingKey {
		case client
		case provider
		case credential
		case viaWrapper = "via_wrapper"
		case ready
		case reasonCode = "reason_code"
	}
}

public struct DesktopUsageSnapshotV1: Codable, Equatable, Sendable {
    public let available: Bool
    public let from: String
    public let to: String
    public let tokens: [String: Int64]
    public let counts: [String: Int64]
    public let catalogBaseCost: String?
    public let providerCost: String?
    public let knownCatalogBaseCost: String?
    public let knownProviderCost: String?
    public let pricingComplete: Bool
    public let unpricedComponents: Int
    public let warnings: [String]
	public let presentation: DesktopUsagePresentationV1

    enum CodingKeys: String, CodingKey {
        case available
        case from
        case to
        case tokens
        case counts
        case catalogBaseCost = "catalog_base_cost"
        case providerCost = "provider_cost"
        case knownCatalogBaseCost = "known_catalog_base_cost"
        case knownProviderCost = "known_provider_cost"
        case pricingComplete = "pricing_complete"
        case unpricedComponents = "unpriced_components"
        case warnings
		case presentation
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
		knownCatalogBaseCost = try container.decodeIfPresent(String.self, forKey: .knownCatalogBaseCost)
		knownProviderCost = try container.decodeIfPresent(String.self, forKey: .knownProviderCost)
		pricingComplete = try container.decode(Bool.self, forKey: .pricingComplete)
		unpricedComponents = try container.decode(Int.self, forKey: .unpricedComponents)
		warnings = try container.decode([String].self, forKey: .warnings)
		presentation = try container.decodeIfPresent(DesktopUsagePresentationV1.self, forKey: .presentation) ?? .unavailable
	}
}

public struct DesktopUsagePresentationV1: Codable, Equatable, Sendable {
	public static let unavailable = DesktopUsagePresentationV1(
		available: false,
		scopes: [],
		clientSubtotals: DesktopClientSubtotalsV1(available: false, items: [])
	)

	public let available: Bool
	public let scopes: [DesktopUsageScopeV1]
	public let clientSubtotals: DesktopClientSubtotalsV1

	public init(available: Bool, scopes: [DesktopUsageScopeV1], clientSubtotals: DesktopClientSubtotalsV1) {
		self.available = available
		self.scopes = scopes
		self.clientSubtotals = clientSubtotals
	}

	enum CodingKeys: String, CodingKey {
		case available
		case scopes
		case clientSubtotals = "client_subtotals"
	}
}

public struct DesktopUsageScopeV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { client }
	public let client: String
	public let periods: DesktopUsagePeriodsV1
	public let daily: DesktopUsageDailyV1
	public let hourly: DesktopUsageHourlyV1?
	public let quality: DesktopUsageQualityV1
	public let pricing: DesktopUsagePricingV1
	public let rhythm: DesktopUsageRhythmV1

	enum CodingKeys: String, CodingKey {
		case client, periods, daily, hourly, quality, pricing, rhythm
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		client = try container.decode(String.self, forKey: .client)
		periods = try container.decode(DesktopUsagePeriodsV1.self, forKey: .periods)
		daily = try container.decode(DesktopUsageDailyV1.self, forKey: .daily)
		if container.contains(.hourly) {
			guard try !container.decodeNil(forKey: .hourly) else {
				throw DesktopWireError.invalidEnvelope
			}
			hourly = try container.decode(DesktopUsageHourlyV1.self, forKey: .hourly)
		} else {
			hourly = nil
		}
		quality = try container.decode(DesktopUsageQualityV1.self, forKey: .quality)
		pricing = try container.decode(DesktopUsagePricingV1.self, forKey: .pricing)
		rhythm = try container.decode(DesktopUsageRhythmV1.self, forKey: .rhythm)
	}
}

public struct DesktopUsagePeriodsV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let items: [DesktopUsagePeriodV1]
}

public struct DesktopUsagePeriodV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { period }
	public let period: String
	public let totals: DesktopPresentationTotalsV1
	public let averagePerDay: DesktopPresentationAverageV1
	public let peak: DesktopPresentationPeakV1
	public let cacheHitShare: String?
	public let models: [DesktopPresentationModelV1]

	enum CodingKeys: String, CodingKey {
		case period
		case totals
		case averagePerDay = "average_per_day"
		case peak
		case cacheHitShare = "cache_hit_share"
		case models
	}
}

/// Mutually exclusive token slices of one scope and period. The producer's
/// representative total counts Codex cached input and cache-write input inside
/// input (Codex total = input + output) while Claude counts all four, so the
/// four raw slices exceed the total by exactly the Codex overlap. The overlap
/// is read from the selected period's own totals, never from another scope,
/// and is bounded by input; Claude cache is independent.
/// Projection only: never encoded or persisted.
public struct DesktopTokenMix: Equatable, Sendable {
	public let input: Int64
	public let output: Int64
	public let cacheRead: Int64
	public let cacheWrite: Int64
	public var total: Int64 { input + output + cacheRead + cacheWrite }

	/// - Parameters:
	///   - scope: the selected scope that owns `period`.
	///   - period: the selected period of that same scope.
	public init(scope: DesktopUsageScopeV1, period: DesktopUsagePeriodV1) {
		let totals = period.totals
		let raw = totals.inputTokens + totals.outputTokens + totals.cachedReadTokens + totals.cacheWriteTokens
		let overlap = scope.client == "all" || scope.client == "codex" ? max(0, raw - totals.tokens) : 0
		input = totals.inputTokens - min(overlap, totals.inputTokens)
		output = totals.outputTokens
		cacheRead = totals.cachedReadTokens
		cacheWrite = totals.cacheWriteTokens
	}
}

public struct DesktopPresentationTotalsV1: Codable, Equatable, Sendable {
	public let tokens: Int64
	public let inputTokens: Int64
	public let outputTokens: Int64
	public let cachedReadTokens: Int64
	public let cacheWriteTokens: Int64
	/// The one-hour part of the cache writes; absent when there is none.
	public let cacheWrite1hTokens: Int64?
	public let events: Int64
	public let sessions: Int64
	public let catalogBaseCost: String?
	public let providerCost: String?
	public let knownCatalogBaseCost: String
	public let knownProviderCost: String
	public let pricingComplete: Bool
	public let unpricedComponents: Int

	enum CodingKeys: String, CodingKey {
		case tokens
		case inputTokens = "input_tokens"
		case outputTokens = "output_tokens"
		case cachedReadTokens = "cached_read_tokens"
		case cacheWriteTokens = "cache_write_tokens"
		case cacheWrite1hTokens = "cache_write_1h_tokens"
		case events
		case sessions
		case catalogBaseCost = "catalog_base_cost"
		case providerCost = "provider_cost"
		case knownCatalogBaseCost = "known_catalog_base_cost"
		case knownProviderCost = "known_provider_cost"
		case pricingComplete = "pricing_complete"
		case unpricedComponents = "unpriced_components"
	}

	// The host decodes the one-hour explanation from the helper. The shared
	// presentation still encodes the existing Widget snapshot fields.
	public func encode(to encoder: any Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(tokens, forKey: .tokens)
		try container.encode(inputTokens, forKey: .inputTokens)
		try container.encode(outputTokens, forKey: .outputTokens)
		try container.encode(cachedReadTokens, forKey: .cachedReadTokens)
		try container.encode(cacheWriteTokens, forKey: .cacheWriteTokens)
		try container.encode(events, forKey: .events)
		try container.encode(sessions, forKey: .sessions)
		try container.encodeIfPresent(catalogBaseCost, forKey: .catalogBaseCost)
		try container.encodeIfPresent(providerCost, forKey: .providerCost)
		try container.encode(knownCatalogBaseCost, forKey: .knownCatalogBaseCost)
		try container.encode(knownProviderCost, forKey: .knownProviderCost)
		try container.encode(pricingComplete, forKey: .pricingComplete)
		try container.encode(unpricedComponents, forKey: .unpricedComponents)
	}
}

public struct DesktopPresentationValueV1: Codable, Equatable, Sendable {
	public let tokens: Int64
	public let events: Int64
	public let providerCost: String
	public let costIncomplete: Bool

	enum CodingKeys: String, CodingKey {
		case tokens
		case events
		case providerCost = "provider_cost"
		case costIncomplete = "cost_incomplete"
	}

	init(legacy totals: DesktopPresentationTotalsV1) {
		tokens = totals.tokens
		events = totals.events
		providerCost = totals.providerCost ?? totals.knownProviderCost
		costIncomplete = totals.providerCost == nil
	}
}

public struct DesktopPresentationAverageV1: Codable, Equatable, Sendable {
	public let tokens: String
	public let providerCost: String?
	public let knownProviderCost: String

	enum CodingKeys: String, CodingKey {
		case tokens
		case providerCost = "provider_cost"
		case knownProviderCost = "known_provider_cost"
	}
}

public struct DesktopPresentationPeakV1: Codable, Equatable, Sendable {
	public let date: String
	public let totals: DesktopPresentationTotalsV1
}

public struct DesktopPresentationModelDisplay: Equatable, Sendable {
	public let model: String
	public let clientLabel: String?

	public var text: String {
		guard let clientLabel, !clientLabel.isEmpty else { return model }
		return "\(model) · \(clientLabel)"
	}
}

public struct DesktopPresentationModelV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { [client ?? "", model].joined(separator: "\u{0}") }
	public let client: String?
	public let model: String
	public let value: DesktopPresentationValueV1
	public let share: String?

	public func display(inScope scopeClient: String) -> DesktopPresentationModelDisplay {
		let suffix: String?
		if scopeClient == "all",
			let rawClient = client?.trimmingCharacters(in: .whitespacesAndNewlines),
			!rawClient.isEmpty,
			rawClient != "all"
		{
			suffix = Self.clientDisplayLabel(rawClient)
		} else {
			suffix = nil
		}
		return DesktopPresentationModelDisplay(model: model, clientLabel: suffix)
	}

	/// The display name of a concrete client value. Known clients use their
	/// product names; any other value is shown as reported.
	public static func clientDisplayLabel(_ raw: String) -> String {
		switch raw {
		case "codex": "Codex"
		case "claude": "Claude"
		case "antigravity": "Antigravity"
		default: raw
		}
	}

	enum CodingKeys: String, CodingKey {
		case client, model, value, totals, share
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		client = try container.decodeIfPresent(String.self, forKey: .client)
		model = try container.decode(String.self, forKey: .model)
		share = try container.decodeIfPresent(String.self, forKey: .share)
		value = try container.decodeIfPresent(DesktopPresentationValueV1.self, forKey: .value)
			?? DesktopPresentationValueV1(legacy: container.decode(DesktopPresentationTotalsV1.self, forKey: .totals))
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encodeIfPresent(client, forKey: .client)
		try container.encode(model, forKey: .model)
		try container.encode(value, forKey: .value)
		try container.encodeIfPresent(share, forKey: .share)
	}
}

public struct DesktopUsageDailyV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let items: [DesktopUsageDailyItemV1]
}

public struct DesktopUsageDailyItemV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { date }
	public let date: String
	public let value: DesktopPresentationValueV1

	enum CodingKeys: String, CodingKey { case date, value, totals }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		date = try container.decode(String.self, forKey: .date)
		value = try container.decodeIfPresent(DesktopPresentationValueV1.self, forKey: .value)
			?? DesktopPresentationValueV1(legacy: container.decode(DesktopPresentationTotalsV1.self, forKey: .totals))
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(date, forKey: .date)
		try container.encode(value, forKey: .value)
	}
}

public struct DesktopUsageHourlyV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let throughHour: Int
	public let items: [DesktopUsageHourlyItemV1]

	enum CodingKeys: String, CodingKey {
		case available
		case throughHour = "through_hour"
		case items
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		let available = try container.decode(Bool.self, forKey: .available)
		let throughHour = try container.decode(Int.self, forKey: .throughHour)
		let items = try container.decode([DesktopUsageHourlyItemV1].self, forKey: .items)
		guard (0 ... 23).contains(throughHour) else {
			throw DesktopWireError.invalidEnvelope
		}
		if available {
			guard items.count == throughHour + 1,
				items.enumerated().allSatisfy({ offset, item in item.hour == offset })
			else {
				throw DesktopWireError.invalidEnvelope
			}
		} else if !items.isEmpty {
			throw DesktopWireError.invalidEnvelope
		}
		self.available = available
		self.throughHour = throughHour
		self.items = items
	}
}

public struct DesktopUsageHourlyItemV1: Codable, Equatable, Sendable, Identifiable {
	public var id: Int { hour }
	public let hour: Int
	public let value: DesktopPresentationValueV1

	enum CodingKeys: String, CodingKey { case hour, value, totals }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		hour = try container.decode(Int.self, forKey: .hour)
		value = try container.decodeIfPresent(DesktopPresentationValueV1.self, forKey: .value)
			?? DesktopPresentationValueV1(legacy: container.decode(DesktopPresentationTotalsV1.self, forKey: .totals))
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(hour, forKey: .hour)
		try container.encode(value, forKey: .value)
	}
}

public struct DesktopUsageQualityV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let items: [DesktopUsageQualityItemV1]
}

public struct DesktopUsageQualityItemV1: Codable, Equatable, Sendable, Identifiable {
	// The family carries one record set per period, so the identity has to name
	// both: a provider alone repeats across periods and would collapse them.
	public var id: String { period + "/" + (provider ?? "all") }
	public let period: String
	public let provider: String?
	public let tiers: [DesktopUsageQualityTierV1]
}

public struct DesktopUsageQualityTierV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { quality }
	public let quality: String
	public let value: DesktopPresentationValueV1
	public let share: String?

	enum CodingKeys: String, CodingKey { case quality, value, totals, share }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		quality = try container.decode(String.self, forKey: .quality)
		share = try container.decodeIfPresent(String.self, forKey: .share)
		value = try container.decodeIfPresent(DesktopPresentationValueV1.self, forKey: .value)
			?? DesktopPresentationValueV1(legacy: container.decode(DesktopPresentationTotalsV1.self, forKey: .totals))
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(quality, forKey: .quality)
		try container.encode(value, forKey: .value)
		try container.encodeIfPresent(share, forKey: .share)
	}
}

public struct DesktopUsagePricingV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let items: [DesktopUsagePricingItemV1]
}

public struct DesktopUsagePricingItemV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { period }
	public let period: String
	public let pricedEvents: Int64
	public let unpricedEvents: Int64
	public let coverage: String
	public let unpricedIdentifiers: [String]
	public let mappedIdentifiers: [DesktopMappedPricingIdentifierV1]?
	public let unpricedReasons: [String: String]?

	enum CodingKeys: String, CodingKey {
		case period
		case pricedEvents = "priced_events"
		case unpricedEvents = "unpriced_events"
		case coverage
		case unpricedIdentifiers = "unpriced_identifiers"
		case mappedIdentifiers = "mapped_identifiers"
		case unpricedReasons = "unpriced_reasons"
	}
}

public struct DesktopMappedPricingIdentifierV1: Codable, Equatable, Sendable {
	public let identifier: String
	public let unmappedUnpricedCalls: Int64
	public let unmappedReasons: [String]
	public let groups: [DesktopPricingMappingV1]

	enum CodingKeys: String, CodingKey {
		case identifier, groups
		case unmappedUnpricedCalls = "unmapped_unpriced_calls"
		case unmappedReasons = "unmapped_reasons"
	}
}

public struct DesktopUsageRhythmV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let intensities: [Int]
	public let tokens: [Int64]
	public let providerCosts: [String]
	public let costIncomplete: [Bool]
	public let activeDays: Int
	public let busiestDay: String
	public let quietestDay: String
	private let hoverAvailable: Bool

	public var cells: [DesktopUsageRhythmCellV1] {
		guard intensities.count == tokens.count,
			intensities.count == providerCosts.count,
			intensities.count == costIncomplete.count
		else {
			return []
		}
		return intensities.indices.map { index in
			DesktopUsageRhythmCellV1(
				weekday: index / 24,
				hour: index % 24,
				intensity: intensities[index],
				tokens: hoverAvailable ? tokens[index] : nil,
				providerCost: hoverAvailable ? providerCosts[index] : nil,
				costIncomplete: hoverAvailable ? costIncomplete[index] : nil
			)
		}
	}

	enum CodingKeys: String, CodingKey {
		case available
		case intensities
		case tokens
		case providerCosts = "provider_costs"
		case costIncomplete = "cost_incomplete"
		case cells
		case activeDays = "active_days"
		case busiestDay = "busiest_day"
		case quietestDay = "quietest_day"
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		available = try container.decode(Bool.self, forKey: .available)
		activeDays = try container.decode(Int.self, forKey: .activeDays)
		busiestDay = try container.decode(String.self, forKey: .busiestDay)
		quietestDay = try container.decode(String.self, forKey: .quietestDay)
		if let packedIntensities = try container.decodeIfPresent([Int].self, forKey: .intensities) {
			hoverAvailable = true
			intensities = packedIntensities
			tokens = try container.decode([Int64].self, forKey: .tokens)
			providerCosts = try container.decode([String].self, forKey: .providerCosts)
			costIncomplete = try container.decode([Bool].self, forKey: .costIncomplete)
			guard intensities.count == tokens.count,
				intensities.count == providerCosts.count,
				intensities.count == costIncomplete.count
			else {
				throw DecodingError.dataCorruptedError(
					forKey: .intensities,
					in: container,
					debugDescription: "rhythm parallel arrays have different lengths"
				)
			}
		} else {
			let legacyCells = try container.decode([DesktopUsageRhythmCellV1].self, forKey: .cells)
			hoverAvailable = legacyCells.allSatisfy {
				$0.tokens != nil && $0.providerCost != nil && $0.costIncomplete != nil
			}
			intensities = legacyCells.map(\.intensity)
			tokens = legacyCells.map { $0.tokens ?? 0 }
			providerCosts = legacyCells.map { $0.providerCost ?? "" }
			costIncomplete = legacyCells.map { $0.costIncomplete ?? true }
		}
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(available, forKey: .available)
		try container.encode(intensities, forKey: .intensities)
		try container.encode(tokens, forKey: .tokens)
		try container.encode(providerCosts, forKey: .providerCosts)
		try container.encode(costIncomplete, forKey: .costIncomplete)
		try container.encode(activeDays, forKey: .activeDays)
		try container.encode(busiestDay, forKey: .busiestDay)
		try container.encode(quietestDay, forKey: .quietestDay)
	}
}

public struct DesktopUsageRhythmCellV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { "\(weekday):\(hour)" }
	public let weekday: Int
	public let hour: Int
	public let intensity: Int
	public let tokens: Int64?
	public let providerCost: String?
	public let costIncomplete: Bool?

	enum CodingKeys: String, CodingKey {
		case weekday
		case hour
		case intensity
		case tokens
		case providerCost = "provider_cost"
		case costIncomplete = "cost_incomplete"
	}
}

public struct DesktopClientSubtotalsV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let items: [DesktopClientSubtotalV1]

	public init(available: Bool, items: [DesktopClientSubtotalV1]) {
		self.available = available
		self.items = items
	}
}

public struct DesktopClientSubtotalV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { "\(period):\(client)" }
	public let period: String
	public let client: String
	public let value: DesktopPresentationValueV1

	enum CodingKeys: String, CodingKey { case period, client, value, totals }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		period = try container.decode(String.self, forKey: .period)
		client = try container.decode(String.self, forKey: .client)
		value = try container.decodeIfPresent(DesktopPresentationValueV1.self, forKey: .value)
			?? DesktopPresentationValueV1(legacy: container.decode(DesktopPresentationTotalsV1.self, forKey: .totals))
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(period, forKey: .period)
		try container.encode(client, forKey: .client)
		try container.encode(value, forKey: .value)
	}
}

public struct DesktopSessionsSnapshotV1: Codable, Equatable, Sendable {
    public let available: Bool
    public let total: Int
    public let periods: DesktopSessionsPeriodsV1
    public let workSignals: DesktopWorkSignalsV1
    public let items: [DesktopRecentSessionV1]

    enum CodingKeys: String, CodingKey {
        case available
        case total
        case periods
        case workSignals = "work_signals"
        case items
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        available = try container.decode(Bool.self, forKey: .available)
        total = try container.decode(Int.self, forKey: .total)
        // The field is additive and does not raise `wire_version`, so a payload
        // that predates it must decode as an unavailable family rather than as
        // an error — the same rule `presentation` already follows.
        periods = try container.decodeIfPresent(DesktopSessionsPeriodsV1.self, forKey: .periods) ?? .unavailable
        workSignals = try container.decodeIfPresent(DesktopWorkSignalsV1.self, forKey: .workSignals) ?? .unavailable
        items = try container.decode([DesktopRecentSessionV1].self, forKey: .items)
    }
}

/// Per-period session statistics, producer-computed. The host selects a
/// `(Client, Period)` record and formats it; it never derives these from the
/// bounded recent list below, which stays a recent list rather than a query.
public struct DesktopSessionsPeriodsV1: Codable, Equatable, Sendable {
    public static let unavailable = DesktopSessionsPeriodsV1(available: false, items: [])

    public let available: Bool
    public let items: [DesktopSessionsPeriodItemV1]

    public init(available: Bool, items: [DesktopSessionsPeriodItemV1]) {
        self.available = available
        self.items = items
    }
}

public struct DesktopSessionsPeriodItemV1: Codable, Equatable, Sendable, Identifiable {
    public var id: String { period + "/" + client }
    public let period: String
    public let client: String
    public let sessions: Int
    public let totalDurationSeconds: Int64
    public let medianDurationSeconds: Int64
    public let distinctProjects: Int
	public let projects: [DesktopSessionsProjectV1]

    enum CodingKeys: String, CodingKey {
        case period
        case client
        case sessions
        case totalDurationSeconds = "total_duration_seconds"
        case medianDurationSeconds = "median_duration_seconds"
        case distinctProjects = "distinct_projects"
		case projects
    }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		period = try container.decode(String.self, forKey: .period)
		client = try container.decode(String.self, forKey: .client)
		sessions = try container.decode(Int.self, forKey: .sessions)
		totalDurationSeconds = try container.decode(Int64.self, forKey: .totalDurationSeconds)
		medianDurationSeconds = try container.decode(Int64.self, forKey: .medianDurationSeconds)
		distinctProjects = try container.decode(Int.self, forKey: .distinctProjects)
		projects = try container.decodeIfPresent([DesktopSessionsProjectV1].self, forKey: .projects) ?? []
	}
}

public struct DesktopSessionsProjectV1: Codable, Equatable, Sendable, Identifiable {
	public var id: String { project ?? "" }
	public let project: String?
	public let sessions: Int
	public let durationSeconds: Int64

	enum CodingKeys: String, CodingKey {
		case project
		case sessions
		case durationSeconds = "duration_seconds"
	}
}

public struct DesktopWorkSignalsV1: Codable, Equatable, Sendable {
    public static let unavailable = DesktopWorkSignalsV1(
        activity: .unavailable,
        workflow: .unavailable,
        tooling: .unavailable
    )

    public let activity: DesktopWorkSignalActivityFamilyV1
    public let workflow: DesktopWorkSignalWorkflowFamilyV1
    public let tooling: DesktopWorkSignalToolingFamilyV1
}

public struct DesktopWorkSignalActivityFamilyV1: Codable, Equatable, Sendable {
    public static let unavailable = DesktopWorkSignalActivityFamilyV1(available: false, items: [])

    public let available: Bool
    public let items: [DesktopWorkSignalActivityItemV1]
}

public struct DesktopWorkSignalActivityItemV1: Codable, Equatable, Sendable, Identifiable {
    public var id: String { period + "/" + client }
    public let period: String
    public let client: String
    public let costBasis: String
    public let kinds: [DesktopWorkSignalActivityKindV1]

    enum CodingKeys: String, CodingKey {
        case period
        case client
        case costBasis = "cost_basis"
        case kinds
    }
}

public struct DesktopWorkSignalActivityKindV1: Codable, Equatable, Sendable, Identifiable {
    public var id: String { kind }
    public let kind: String
    public let share: Double
    public let cost: Double
    public let events: Int64
    public let sub: [DesktopWorkSignalActivitySubV1]
}

public struct DesktopWorkSignalActivitySubV1: Codable, Equatable, Sendable, Identifiable {
    public var id: String { kind }
    public let kind: String
    public let share: Double
    public let cost: Double
    public let events: Int64
}

public struct DesktopWorkSignalWorkflowFamilyV1: Codable, Equatable, Sendable {
    public static let unavailable = DesktopWorkSignalWorkflowFamilyV1(available: false, items: [])

    public let available: Bool
    public let items: [DesktopWorkSignalWorkflowItemV1]
}

public struct DesktopWorkSignalWorkflowItemV1: Codable, Equatable, Sendable, Identifiable {
    public var id: String { period + "/" + client }
    public let period: String
    public let client: String
    public let firstEditSeconds: Int?
    public let filesTouched: Int?
    public let retries: Int?
    public let editsPerSession: Double?
    public let topFile: String?
    public let topFileEdits: Int?

    enum CodingKeys: String, CodingKey {
        case period
        case client
        case firstEditSeconds = "first_edit_seconds"
        case filesTouched = "files_touched"
        case retries
        case editsPerSession = "edits_per_session"
        case topFile = "top_file"
        case topFileEdits = "top_file_edits"
    }
}

public struct DesktopWorkSignalToolingFamilyV1: Codable, Equatable, Sendable {
    public static let unavailable = DesktopWorkSignalToolingFamilyV1(available: false, items: [])

    public let available: Bool
    public let items: [DesktopWorkSignalToolingItemV1]
}

public struct DesktopWorkSignalToolingItemV1: Codable, Equatable, Sendable, Identifiable {
    public var id: String { period + "/" + client }
    public let period: String
    public let client: String
    public let calls: Int64
    public let groups: Int
    public let rows: [DesktopWorkSignalToolRowV1]
    public let topMCPServer: String?
    public let topMCPCalls: Int64?

    enum CodingKeys: String, CodingKey {
        case period
        case client
        case calls
        case groups
        case rows
        case topMCPServer = "top_mcp_server"
        case topMCPCalls = "top_mcp_calls"
    }
}

public struct DesktopWorkSignalToolRowV1: Codable, Equatable, Sendable, Identifiable {
    public var id: String { kind }
    public let kind: String
    public let calls: Int64
    public let share: Double
}

public struct DesktopRecentSessionV1: Codable, Equatable, Sendable {
    public let client: String
    public let sessionID: String
    public let project: String?
    public let model: String?
    public let firstAt: String?
    public let lastAt: String?

    enum CodingKeys: String, CodingKey {
        case client
        case sessionID = "session_id"
        case project
        case model
        case firstAt = "first_at"
        case lastAt = "last_at"
    }
}

// MARK: Session scope view

/// The three session scopes. A value outside this set is never a default:
/// the view or default carrying it is rejected rather than read as Work.
public enum DesktopSessionScopeV1: String, Codable, CaseIterable, Equatable, Hashable, Sendable {
	case work
	case auxiliary
	case all
}

/// The closed set of safe reasons the Widget's session-scope summary set may
/// carry (ux/widget.md: reason is a safe enum or null). The host writes only
/// these; the Widget treats any other value as an untrusted summary and shows
/// the session row as unavailable, never the figures beside it.
public enum DesktopSessionScopeSummaryReasonV1: String, CaseIterable, Equatable, Sendable {
	case defaultUnconfirmed = "default_unconfirmed"
	case defaultChanged = "default_changed"
	case generationUnavailable = "generation_unavailable"
	case batchInconsistent = "batch_inconsistent"
	case selectionUnavailable = "selection_unavailable"
	case summaryUnavailable = "summary_unavailable"
	case sessionsUnavailable = "sessions_unavailable"
	case classificationUnavailable = "classification_unavailable"
	case selectionStale = "selection_stale"
}

/// One explicit selection: scope × client × period. Every field is required;
/// there is no implied default.
public struct DesktopSessionScopeSelectionV1: Codable, Equatable, Hashable, Sendable {
	public static let clients = ["all", "codex", "claude", "antigravity"]
	public static let periods = ["today", "7d", "30d"]

	public let scope: DesktopSessionScopeV1
	public let client: String
	public let period: String

	public init(scope: DesktopSessionScopeV1, client: String, period: String) {
		self.scope = scope
		self.client = client
		self.period = period
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		scope = try container.decode(DesktopSessionScopeV1.self, forKey: .scope)
		client = try container.decode(String.self, forKey: .client)
		period = try container.decode(String.self, forKey: .period)
		guard Self.clients.contains(client), Self.periods.contains(period) else {
			throw DesktopWireError.invalidEnvelope
		}
	}

	enum CodingKeys: String, CodingKey { case scope, client, period }
}

/// The saved default. Only `confirmed` with a known value names a scope; an
/// unreadable default, or a confirmed one whose value is not a known scope, is
/// unconfirmed and must never fall back to Work.
public struct DesktopSessionScopeDefaultV1: Codable, Equatable, Sendable {
	public static let unconfirmed = DesktopSessionScopeDefaultV1(confirmed: false, value: nil, revision: nil, reason: nil)

	public let confirmed: Bool
	public let value: DesktopSessionScopeV1?
	public let revision: Int64?
	public let reason: String?

	public init(confirmed: Bool, value: DesktopSessionScopeV1?, revision: Int64?, reason: String?) {
		self.confirmed = confirmed && value != nil
		self.value = self.confirmed ? value : nil
		self.revision = revision
		self.reason = reason
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		let confirmed = try container.decode(Bool.self, forKey: .confirmed)
		let raw = try container.decodeIfPresent(String.self, forKey: .value)
		self.init(
			confirmed: confirmed,
			value: raw.flatMap(DesktopSessionScopeV1.init(rawValue:)),
			revision: try container.decodeIfPresent(Int64.self, forKey: .revision),
			reason: try container.decodeIfPresent(String.self, forKey: .reason)
		)
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(confirmed, forKey: .confirmed)
		try container.encode(value, forKey: .value)
		try container.encode(revision, forKey: .revision)
		try container.encode(reason, forKey: .reason)
	}

	enum CodingKeys: String, CodingKey { case confirmed, value, revision, reason }
}

public struct DesktopSessionOriginOverrideV1: Codable, Equatable, Sendable {
	public let value: String
	public let bindingStatus: String
	public let bindingLimited: Bool
	public let applied: Bool

	enum CodingKeys: String, CodingKey {
		case value, applied
		case bindingStatus = "binding_status"
		case bindingLimited = "binding_limited"
	}
}

/// A session's classification as every consumer shows it. The strings stay as
/// the producer wrote them: a consumer maps known values and shows a generic
/// fallback for an unknown one, never inferring a class from it.
public struct DesktopSessionOriginV1: Codable, Equatable, Sendable {
	public let automatic: String
	public let effective: String
	public let reasonCode: String
	public let ruleVersion: String?
	public let override: DesktopSessionOriginOverrideV1?
	public let revision: Int64

	public init(automatic: String, effective: String, reasonCode: String, ruleVersion: String?, override: DesktopSessionOriginOverrideV1?, revision: Int64) {
		self.automatic = automatic
		self.effective = effective
		self.reasonCode = reasonCode
		self.ruleVersion = ruleVersion
		self.override = override
		self.revision = revision
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		automatic = try container.decode(String.self, forKey: .automatic)
		effective = try container.decode(String.self, forKey: .effective)
		reasonCode = try container.decode(String.self, forKey: .reasonCode)
		let rule = try container.decodeIfPresent(String.self, forKey: .ruleVersion)
		ruleVersion = rule?.isEmpty == true ? nil : rule
		override = try container.decodeIfPresent(DesktopSessionOriginOverrideV1.self, forKey: .override)
		revision = try container.decode(Int64.self, forKey: .revision)
	}

	enum CodingKeys: String, CodingKey {
		case automatic, effective, override, revision
		case reasonCode = "reason_code"
		case ruleVersion = "rule_version"
	}
}

public struct DesktopSessionScopeRecentV1: Codable, Equatable, Sendable {
	public let client: String
	public let sessionID: String
	public let project: String?
	public let model: String?
	public let firstAt: String?
	public let lastAt: String?
	/// The session's title, on this machine's panel only. Widget storage never carries it.
	public let title: String?
	public let origin: DesktopSessionOriginV1

	enum CodingKeys: String, CodingKey {
		case client, project, model, title, origin
		case sessionID = "session_id"
		case firstAt = "first_at"
		case lastAt = "last_at"
	}
}

/// One project's share of the selection. `knownDurationMS` is nil when none of
/// its sessions has a measurable span.
public struct DesktopSessionScopeProjectV1: Codable, Equatable, Sendable {
	public let label: String
	public let sessions: Int
	public let knownDurationMS: Int64?
	public let missingDurationCount: Int

	enum CodingKeys: String, CodingKey {
		case label, sessions
		case knownDurationMS = "known_duration_ms"
		case missingDurationCount = "missing_duration_count"
	}
}

/// The projects and sessions the bounded project list leaves out.
public struct DesktopSessionScopeProjectsMoreV1: Codable, Equatable, Sendable {
	public let projects: Int
	public let sessions: Int
}

/// Recomputed from the selected set. `knownDurationMS` is nil when every
/// selected session lacks a measurable span; an empty selection is a trusted 0.
public struct DesktopSessionScopeCountsV1: Codable, Equatable, Sendable {
	public let sessions: Int
	public let projects: Int
	public let knownDurationMS: Int64?
	public let missingDurationCount: Int

	enum CodingKeys: String, CodingKey {
		case sessions, projects
		case knownDurationMS = "known_duration_ms"
		case missingDurationCount = "missing_duration_count"
	}
}

public struct DesktopSessionOriginCoverageV1: Codable, Equatable, Sendable {
	public let complete: Bool
	public let unknownCount: Int?
	public let reasons: [String]

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		complete = try container.decode(Bool.self, forKey: .complete)
		unknownCount = try container.decodeIfPresent(Int.self, forKey: .unknownCount)
		reasons = try container.decodeIfPresent([String].self, forKey: .reasons) ?? []
	}

	enum CodingKeys: String, CodingKey {
		case complete, reasons
		case unknownCount = "unknown_count"
	}
}

/// The additive `session_scope_view`. An available view carries one complete,
/// same-publication answer for its selection: counts, recent rows and signals
/// all describe exactly that selection. An unavailable view carries no figures
/// at all, so nothing can be shown as a measured zero.
public struct DesktopSessionScopeViewV1: Codable, Equatable, Sendable {
	public let available: Bool
	public let reason: String?
	public let `default`: DesktopSessionScopeDefaultV1
	public let selection: DesktopSessionScopeSelectionV1?
	public let publicationID: String?
	/// The committed generation the view was verified at, shared by every
	/// selection read at that generation. Producers before Task 7 omit it; a
	/// consumer that combines selections must then treat them as unpinnable.
	public let generationID: String?
	public let generatedAt: String?
	public let originCoverage: DesktopSessionOriginCoverageV1?
	public let counts: DesktopSessionScopeCountsV1?
	/// Longest known duration first. With `projectsMore` it adds up to
	/// `counts.sessions`; producers before the list omit both.
	public let projects: [DesktopSessionScopeProjectV1]
	public let projectsMore: DesktopSessionScopeProjectsMoreV1?
	public let recent: [DesktopSessionScopeRecentV1]
	public let workSignals: DesktopWorkSignalsV1

	enum CodingKeys: String, CodingKey {
		case available, reason, selection, counts, projects, recent
		case projectsMore = "projects_more"
		case `default`
		case publicationID = "publication_id"
		case generationID = "generation_id"
		case generatedAt = "generated_at"
		case originCoverage = "origin_coverage"
		case workSignals = "work_signals"
	}

	public init(
		available: Bool, reason: String?, default defaults: DesktopSessionScopeDefaultV1, selection: DesktopSessionScopeSelectionV1?,
		publicationID: String?, generatedAt: String?, originCoverage: DesktopSessionOriginCoverageV1?,
		counts: DesktopSessionScopeCountsV1?, recent: [DesktopSessionScopeRecentV1], workSignals: DesktopWorkSignalsV1,
		generationID: String? = nil, projects: [DesktopSessionScopeProjectV1] = [], projectsMore: DesktopSessionScopeProjectsMoreV1? = nil
	) {
		self.generationID = generationID
		self.projects = projects
		self.projectsMore = projectsMore
		self.available = available
		self.reason = reason
		self.default = defaults
		self.selection = selection
		self.publicationID = publicationID
		self.generatedAt = generatedAt
		self.originCoverage = originCoverage
		self.counts = counts
		self.recent = recent
		self.workSignals = workSignals
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		available = try container.decode(Bool.self, forKey: .available)
		reason = try container.decodeIfPresent(String.self, forKey: .reason)
		self.default = try container.decode(DesktopSessionScopeDefaultV1.self, forKey: .default)
		selection = try container.decodeIfPresent(DesktopSessionScopeSelectionV1.self, forKey: .selection)
		publicationID = try container.decodeIfPresent(String.self, forKey: .publicationID)
		generationID = try container.decodeIfPresent(String.self, forKey: .generationID)
		generatedAt = try container.decodeIfPresent(String.self, forKey: .generatedAt)
		originCoverage = try container.decodeIfPresent(DesktopSessionOriginCoverageV1.self, forKey: .originCoverage)
		counts = try container.decodeIfPresent(DesktopSessionScopeCountsV1.self, forKey: .counts)
		projects = try container.decodeIfPresent([DesktopSessionScopeProjectV1].self, forKey: .projects) ?? []
		projectsMore = try container.decodeIfPresent(DesktopSessionScopeProjectsMoreV1.self, forKey: .projectsMore)
		recent = try container.decodeIfPresent([DesktopSessionScopeRecentV1].self, forKey: .recent) ?? []
		workSignals = try container.decodeIfPresent(DesktopWorkSignalsV1.self, forKey: .workSignals) ?? .unavailable
		try validate()
	}

	/// An available view must name its selection, publication and time, carry
	/// its figures, and hold only signal items of its own selection. Anything
	/// else is not a partial answer to trust; it is invalid.
	public func validate() throws {
		guard available else {
			guard counts == nil, originCoverage == nil, recent.isEmpty else { throw DesktopWireError.invalidEnvelope }
			return
		}
		guard let selection, let publicationID, !publicationID.isEmpty, generationID?.isEmpty != true, let counts, let originCoverage,
			counts.sessions >= 0, counts.projects >= 0, counts.missingDurationCount >= 0,
			counts.missingDurationCount <= counts.sessions, recent.count <= counts.sessions,
			(counts.knownDurationMS ?? 0) >= 0, (originCoverage.unknownCount ?? 0) >= 0,
			(originCoverage.unknownCount ?? 0) <= counts.sessions,
			counts.knownDurationMS != nil || (counts.sessions > 0 && counts.missingDurationCount == counts.sessions)
		else { throw DesktopWireError.invalidEnvelope }
		guard let generatedAt, isRFC3339Timestamp(generatedAt) else { throw DesktopWireError.invalidTimestamp }
		let foreign = workSignals.activity.items.contains { $0.period != selection.period || $0.client != selection.client }
			|| workSignals.workflow.items.contains { $0.period != selection.period || $0.client != selection.client }
			|| workSignals.tooling.items.contains { $0.period != selection.period || $0.client != selection.client }
		guard !foreign else { throw DesktopWireError.invalidEnvelope }
	}
}

/// How a snapshot carries the session-scope view. `absent` is a publication
/// from before the view existed (legacy); `invalid` is one this consumer cannot
/// trust. Neither may be read as Work or as the legacy all-session totals.
public enum DesktopSessionScopeFieldV1: Equatable, Sendable {
	case absent
	case invalid
	case present(DesktopSessionScopeViewV1)

	public var view: DesktopSessionScopeViewV1? {
		if case let .present(view) = self { return view }
		return nil
	}
}

/// desktop.session-scope: one explicit selection read from committed state.
public struct DesktopSessionScopeEnvelopeV1: Decodable, Equatable, Sendable {
	public static let command = "desktop.session-scope"

	public let data: DesktopSessionScopeViewV1

	enum CodingKeys: String, CodingKey { case schemaVersion = "schema_version", command, data }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		guard try container.decode(Int.self, forKey: .schemaVersion) == 1,
			try container.decode(String.self, forKey: .command) == Self.command
		else { throw DesktopWireError.invalidEnvelope }
		data = try container.decode(DesktopSessionScopeViewV1.self, forKey: .data)
	}
}

public func decodeDesktopSessionScopeEnvelopeV1(_ data: Data) throws -> DesktopSessionScopeViewV1 {
	try JSONDecoder().decode(DesktopSessionScopeEnvelopeV1.self, from: data).data
}

/// desktop.session-scope-batch: one scope read for every client and period in
/// one helper process, at one committed generation and one instant.
public struct DesktopSessionScopeBatchEnvelopeV1: Decodable, Equatable, Sendable {
	public static let command = "desktop.session-scope-batch"

	public let views: [DesktopSessionScopeViewV1]

	enum CodingKeys: String, CodingKey { case schemaVersion = "schema_version", command, data }
	enum DataKeys: String, CodingKey { case views }

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		guard try container.decode(Int.self, forKey: .schemaVersion) == 1,
			try container.decode(String.self, forKey: .command) == Self.command
		else { throw DesktopWireError.invalidEnvelope }
		views = try container.nestedContainer(keyedBy: DataKeys.self, forKey: .data)
			.decode([DesktopSessionScopeViewV1].self, forKey: .views)
	}
}

public func decodeDesktopSessionScopeBatchEnvelopeV1(_ data: Data) throws -> [DesktopSessionScopeViewV1] {
	try JSONDecoder().decode(DesktopSessionScopeBatchEnvelopeV1.self, from: data).views
}

public struct DesktopHealthSnapshotV1: Codable, Equatable, Sendable {
    public let available: Bool
    public let status: String?
    public let healthy: Bool
    public let problems: Int
    public let warnings: Int
    public let errors: Int
    public let checks: [DesktopHealthCheckV1]
}

public enum HealthActionKind: String, Codable, Equatable, Sendable {
    case diagnose
    case retry
    case synchronizeInventory = "synchronize_inventory"
    case manualPrerequisite = "manual_prerequisite"
    case updatePrices = "update_prices"
}

public struct DesktopHealthCheckV1: Codable, Equatable, Sendable {
    public let name: String
    public let status: String
    public let code: String?
    public let count: Int?
    public let supportedCount: Int?
    public let recoveryCommand: String?
    public let resource: String?
    public let reason: String?
    public let actionKind: HealthActionKind?
    public let diagnosticCommand: String?
    public let manualPrerequisite: String?
    public let basisAt: String?
    public let ageBasis: String?
    public let lastUpdateOutcome: String?
    public let lastUpdateAt: String?

    /// Values doctor and the desktop projection emit; desktop/fixtures/v1/health-vocabulary.json is
    /// exported from Go and checked against these sets. An unknown value only disables actions.
    public static let validResources: Set<String> = [
        "claude_project", "codex_active", "codex_archive", "extension_inventory",
        "launchservices_registration", "price_catalog", "scan", "state", "transcript", "unknown"
    ]

    public static let validReasons: Set<String> = [
        "antigravity", "claude", "claude,antigravity", "claude,codex", "claude,codex,antigravity",
        "codex", "codex,antigravity", "codex_memories_usage_not_counted", "executable_unresolved",
        "extension_discovery_failed", "extension_duplicate_id", "extension_fingerprint_update_failed",
        "extension_inventory_unreadable", "extension_managed_drift", "extension_management_anomaly",
        "extension_native_unavailable", "extension_stale_inventory", "extension_state_missing",
        "homebrew_cask", "homebrew_formula", "launchservices_conflict", "launchservices_consistent",
        "launchservices_not_applicable", "launchservices_stale", "launchservices_unknown", "local_app",
        "lock_legacy", "lock_live", "lock_owner_unknown", "lock_reclaimable", "make", "ownership_busy", "ownership_lock_unavailable",
        "path_resolved", "price_catalog_stale", "price_catalog_unconfirmed", "price_catalog_time_missing",
        "price_catalog_time_in_future", "price_update_failed", "real_root_unresolved", "receipt_invalid", "receipt_missing",
        "receipt_other_executable", "rollout_invalid", "rollout_limit_exceeded", "rollout_truncated_or_empty",
        "source_changed", "source_disappeared", "source_format_unrecognized", "source_permission_denied", "source_proof_unverifiable", "source_unreadable",
        "state_path_unresolved"
    ]

    public static let validManualPrerequisites: Set<String> = [
        "prereq_legacy_lock_removal",
        "prereq_extension_discovery_failed",
        "prereq_extension_inventory_unreadable",
        "prereq_extension_duplicate_id",
        "prereq_extension_managed_drift",
        "prereq_extension_management_anomaly",
        "prereq_extension_native_unavailable"
    ]

    enum CodingKeys: String, CodingKey {
        case name
        case status
        case code
        case count
        case supportedCount = "supported_count"
        case recoveryCommand = "recovery_command"
        case resource
        case reason
        case actionKind = "action_kind"
        case diagnosticCommand = "diagnostic_command"
        case manualPrerequisite = "manual_prerequisite"
        case basisAt = "basis_at"
        case ageBasis = "age_basis"
        case lastUpdateOutcome = "last_update_outcome"
        case lastUpdateAt = "last_update_at"
    }

    public init(
        name: String,
        status: String,
        code: String? = nil,
        count: Int? = nil,
        supportedCount: Int? = nil,
        recoveryCommand: String? = nil,
        resource: String? = nil,
        reason: String? = nil,
        actionKind: HealthActionKind? = nil,
        diagnosticCommand: String? = nil,
        manualPrerequisite: String? = nil,
        basisAt: String? = nil,
        ageBasis: String? = nil,
        lastUpdateOutcome: String? = nil,
        lastUpdateAt: String? = nil
    ) {
        self.name = name
        self.status = status
        self.code = code
        self.count = count
        self.supportedCount = supportedCount
        self.recoveryCommand = recoveryCommand
        self.resource = resource
        self.reason = reason
        self.actionKind = actionKind
        self.diagnosticCommand = diagnosticCommand
        self.manualPrerequisite = manualPrerequisite
        self.basisAt = basisAt
        self.ageBasis = ageBasis
        self.lastUpdateOutcome = lastUpdateOutcome
        self.lastUpdateAt = lastUpdateAt
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.name = try container.decode(String.self, forKey: .name)
        let decodedStatus = try container.decode(String.self, forKey: .status)
        self.code = try container.decodeIfPresent(String.self, forKey: .code)
        self.count = try container.decodeIfPresent(Int.self, forKey: .count)
        self.supportedCount = try container.decodeIfPresent(Int.self, forKey: .supportedCount)
        let decodedRecovery = try container.decodeIfPresent(String.self, forKey: .recoveryCommand)
        let decodedResource = try container.decodeIfPresent(String.self, forKey: .resource)
        let decodedReason = try container.decodeIfPresent(String.self, forKey: .reason)
        let decodedActionKindRaw = try container.decodeIfPresent(String.self, forKey: .actionKind)
        self.diagnosticCommand = try container.decodeIfPresent(String.self, forKey: .diagnosticCommand)
        let decodedManualPrereq = try container.decodeIfPresent(String.self, forKey: .manualPrerequisite)
        self.basisAt = try container.decodeIfPresent(String.self, forKey: .basisAt)
        self.ageBasis = try container.decodeIfPresent(String.self, forKey: .ageBasis)
        self.lastUpdateOutcome = try container.decodeIfPresent(String.self, forKey: .lastUpdateOutcome)
        self.lastUpdateAt = try container.decodeIfPresent(String.self, forKey: .lastUpdateAt)

        if let prereq = decodedManualPrereq, Self.validManualPrerequisites.contains(prereq) {
            self.manualPrerequisite = prereq
        } else {
            self.manualPrerequisite = nil
        }

        var failClosed = false
        if let res = decodedResource {
            if !Self.validResources.contains(res) {
                failClosed = true
            }
        }
        if let reas = decodedReason {
            if !Self.validReasons.contains(reas) {
                failClosed = true
            }
        }
        var parsedActionKind: HealthActionKind? = nil
        if let actRaw = decodedActionKindRaw {
            if let parsed = HealthActionKind(rawValue: actRaw) {
                parsedActionKind = parsed
            } else {
                failClosed = true
            }
        }

        // The producer decides the status. An unknown value only makes the action unavailable.
        self.status = decodedStatus
        self.actionKind = failClosed ? nil : parsedActionKind
        self.recoveryCommand = failClosed ? nil : decodedRecovery
        self.resource = decodedResource
        self.reason = decodedReason
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(name, forKey: .name)
        try container.encode(status, forKey: .status)
        try container.encodeIfPresent(code, forKey: .code)
        try container.encodeIfPresent(count, forKey: .count)
        try container.encodeIfPresent(supportedCount, forKey: .supportedCount)
        try container.encodeIfPresent(recoveryCommand, forKey: .recoveryCommand)
        try container.encodeIfPresent(resource, forKey: .resource)
        try container.encodeIfPresent(reason, forKey: .reason)
        try container.encodeIfPresent(actionKind?.rawValue, forKey: .actionKind)
        try container.encodeIfPresent(diagnosticCommand, forKey: .diagnosticCommand)
        try container.encodeIfPresent(manualPrerequisite, forKey: .manualPrerequisite)
        try container.encodeIfPresent(basisAt, forKey: .basisAt)
        try container.encodeIfPresent(ageBasis, forKey: .ageBasis)
        try container.encodeIfPresent(lastUpdateOutcome, forKey: .lastUpdateOutcome)
        try container.encodeIfPresent(lastUpdateAt, forKey: .lastUpdateAt)
    }
}

public func decodeDesktopWireEnvelopeV1(_ data: Data) throws -> DesktopWireEnvelopeV1 {
	try JSONDecoder().decode(DesktopWireEnvelopeV1.self, from: data)
}

public struct DesktopSourceCoverageV2: Codable, Equatable, Sendable {
	public let state: String
	public let inventoryID: String?
	public let observedAt: String?
	public let sources: Int
	public let committed: Int
	enum CodingKeys: String, CodingKey {
		case state, sources, committed
		case inventoryID = "inventory_id"
		case observedAt = "observed_at"
	}
}

public struct DesktopServingGenerationV2: Codable, Equatable, Sendable {
	public static let maximumSupportedCoreSchema = 46
	/// Both state databases must use this coverage storage. Snapshots of an
	/// older pair are rebuilt after the upgrade, never reused.
	public static let supportedSessionSchema = 2

	// Schema 32 adds derived caches; 33 adds telemetry observations; 34 adds
	// session-origin storage; 35 adds a source thread identity column and
	// rebuilds the derived classification table. None changes the canonical
	// facts in a retained schema-31/32/33/34 publication.
	// Schema 36 replaces quota storage; Go reprojects subscriptions on read.
	// Schema 37 adds pricing rules and request facts and requires a rebuild.
	// Schema 38 adds local quota samples and can retain a schema-37 publication.
	// Schema 39 adds local quota attribution and scheduling and can retain schemas 37 and 38.
	// Schema 40 adds a client scope and needs a same-version publication of both domains.
	// Schema 41 only adds checkpoint proof, absent from the projection.
	// Schema 42 changes usage ownership and needs a same-version publication.
	// Schema 43 moves both databases to coverage storage 2; nothing older is retained.
	// Schema 44 adds the Claude request index and needs a same-version publication.
	// Schema 45 adds OpenCode history state and needs a same-version publication.
	// Schema 46 adds quota retention state; Go reprojects quota on read, so
	// a schema-45 usage and session publication can still serve.
	// Keep these exceptions aligned with Go.
	public static func compatibleCoreSchema(stored: Int, current: Int) -> Bool {
		guard stored > 0, current <= maximumSupportedCoreSchema else { return false }
		return stored == current || (stored == 31 && current == 32)
			|| ((stored == 31 || stored == 32) && current == 33)
			|| ((stored == 31 || stored == 32 || stored == 33) && current == 34)
			|| ((31...34).contains(stored) && current == 35)
			|| ((31...35).contains(stored) && current == 36)
			|| (stored == 37 && current == 38)
			|| ((37...38).contains(stored) && current == 39)
			|| (stored == 40 && current == 41)
			|| (stored == 45 && current == 46)
	}
	public let stateIdentity: String
	public let coreEpoch: Int64
	public let sessionEpoch: Int64
	public let coreSchema: Int
	public let sessionSchema: Int
	public let usageRevision: Int64
	public let sessionRevision: Int64
	enum CodingKeys: String, CodingKey {
		case stateIdentity = "state_identity", coreEpoch = "core_epoch", sessionEpoch = "session_epoch"
		case coreSchema = "core_schema", sessionSchema = "session_schema"
		case usageRevision = "usage_revision", sessionRevision = "session_revision"
	}
}

public struct DesktopServingHeaderV2: Codable, Equatable, Sendable {
	public let formatVersion: Int
	public let wireVersion: Int
	public let generation: DesktopServingGenerationV2
	public let publicationID: String
	public let projectionVersion: Int
	public let usageParserVersion: Int
	public let activeGeneration: String
	public let pricingRevision: Int64
	public let dataObservedThrough: String
	public let freshness: String
	public let sessionPrepared: Bool
	public let timezone: String
	public let windowStart: String
	public let windowEnd: String
	public let generatedAt: String
	public let usageCoverage: DesktopSourceCoverageV2
	public let sessionCoverage: DesktopSourceCoverageV2
	enum CodingKeys: String, CodingKey {
		case generation, timezone
		case formatVersion = "format_version", wireVersion = "wire_version", publicationID = "publication_id"
		case projectionVersion = "projection_version", usageParserVersion = "usage_parser_version", sessionPrepared = "session_prepared"
		case activeGeneration = "active_generation", pricingRevision = "pricing_revision", dataObservedThrough = "data_observed_through", freshness
		case windowStart = "window_start", windowEnd = "window_end", generatedAt = "generated_at"
		case usageCoverage = "usage_coverage", sessionCoverage = "session_coverage"
	}

	public func matchesCurrentDay(now: Date = Date()) -> Bool {
		guard let zone = timezone == "Local" ? TimeZone.current : TimeZone(identifier: timezone),
			let start = DesktopTimestamp.date(from: windowStart), let end = DesktopTimestamp.date(from: windowEnd)
		else { return false }
		var calendar = Calendar(identifier: .gregorian)
		calendar.timeZone = zone
		let today = calendar.startOfDay(for: now)
		return start == today && calendar.date(byAdding: .day, value: 1, to: today) == end
	}
}

public struct DesktopServingSnapshotV2: Codable, Equatable, Sendable {
	public let header: DesktopServingHeaderV2
	public let payload: DesktopWireEnvelopeV1

	var withholdingUnprotectedQuota: Self {
		Self(header: header, payload: payload.withholdingUnprotectedQuota)
	}

	/// See DesktopSubscriptionSnapshotV1.answering.
	func answering(_ requestID: String) -> Self {
		Self(header: header, payload: payload.answering(requestID))
	}

	public func validate() throws {
		let generation = header.generation
		guard header.formatVersion == 1, header.wireVersion == 2, header.projectionVersion == 1,
			!header.publicationID.isEmpty, !generation.stateIdentity.isEmpty,
			generation.coreEpoch > 0, generation.sessionEpoch > 0,
			(1...DesktopServingGenerationV2.maximumSupportedCoreSchema).contains(generation.coreSchema), generation.sessionSchema == DesktopServingGenerationV2.supportedSessionSchema,
			generation.usageRevision >= 0, generation.sessionRevision >= 0,
			!header.activeGeneration.isEmpty, header.pricingRevision >= 0, ["current", "stale"].contains(header.freshness),
			header.generatedAt == payload.generatedAt, header.generatedAt == payload.data.generatedAt,
			isRFC3339Timestamp(header.generatedAt), isRFC3339Timestamp(header.windowStart), isRFC3339Timestamp(header.windowEnd)
		else { throw DesktopWireError.invalidEnvelope }
		guard let start = DesktopTimestamp.date(from: header.windowStart), let end = DesktopTimestamp.date(from: header.windowEnd),
			let generated = DesktopTimestamp.date(from: header.generatedAt), start <= generated, generated < end
		else { throw DesktopWireError.invalidTimestamp }
		for coverage in [header.usageCoverage, header.sessionCoverage] {
			guard ["complete", "partial", "unknown", "unavailable", "update_pending"].contains(coverage.state),
				coverage.sources >= 0, coverage.committed >= 0, coverage.committed <= coverage.sources,
				coverage.state != "complete" || coverage.sources == coverage.committed
			else { throw DesktopWireError.invalidEnvelope }
		}
	}
}

public func decodeDesktopServingSnapshotV2(_ data: Data) throws -> DesktopServingSnapshotV2 {
	let value = try JSONDecoder().decode(DesktopServingSnapshotV2.self, from: data)
	try value.validate()
	return value
}

public enum DesktopTimestamp {
	/// Value-style parsing avoids constructing ICU formatters on every view read.
	/// It keeps no mutable cache, so timestamps, clocks and time zones stay independent.
	public static func date(from value: String) -> Date? {
		if let date = (try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(value))
			?? (try? Date.ISO8601FormatStyle().parse(value)) { return date }
		// The existing wire accepts arbitrary fractional widths; Foundation's
		// value parser stops at nanoseconds. Preserve the old rare-input fallback.
		let fractional = ISO8601DateFormatter()
		fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
		return fractional.date(from: value) ?? ISO8601DateFormatter().date(from: value)
	}
}

public struct ProviderUseEnvelopeV1: Decodable, Equatable, Sendable {
	public static let schemaVersion = 1
	public static let command = "provider.use"

	public let schemaVersion: Int
	public let command: String
	public let generatedAt: String
	public let warnings: [String]
	public let partial: Bool
	public let errorCode: String?

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case command
		case generatedAt = "generated_at"
		case data
		case warnings
		case partial
		case error
	}

	private struct EncodedError: Decodable {
		let code: String
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		let schemaVersion = try container.decode(Int.self, forKey: .schemaVersion)
		let command = try container.decode(String.self, forKey: .command)
		let generatedAt = try container.decode(String.self, forKey: .generatedAt)
		let dataIsNull = try (!container.contains(.data) || container.decodeNil(forKey: .data))
		guard schemaVersion == Self.schemaVersion,
			command == Self.command,
			isRFC3339Timestamp(generatedAt),
			dataIsNull
		else {
			throw DesktopWireError.invalidEnvelope
		}
		self.schemaVersion = schemaVersion
		self.command = command
		self.generatedAt = generatedAt
		warnings = try container.decode([String].self, forKey: .warnings)
		partial = try container.decode(Bool.self, forKey: .partial)
		errorCode = try container.decodeIfPresent(EncodedError.self, forKey: .error)?.code
	}
}

public func decodeProviderUseEnvelopeV1(_ data: Data) throws -> ProviderUseEnvelopeV1 {
	try JSONDecoder().decode(ProviderUseEnvelopeV1.self, from: data)
}

/// Optional wire members distinguish an older producer from a current
/// producer that explicitly withheld a value.
public enum WireField<T: Codable & Equatable & Sendable>: Codable, Equatable, Sendable {
	case absent, null, value(T)

	public var value: T? { if case let .value(value) = self { value } else { nil } }

	public init(from decoder: Decoder) throws {
		let c = try decoder.singleValueContainer()
		self = c.decodeNil() ? .null : .value(try c.decode(T.self))
	}
	public func encode(to encoder: Encoder) throws {
		var c = encoder.singleValueContainer()
		if case let .value(v) = self { try c.encode(v) } else { try c.encodeNil() }
	}
}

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
		case let .value(v): try encode(v, forKey: key)
		}
	}
}

public protocol QuotaWireToken: RawRepresentable, Codable, Equatable, Sendable where RawValue == String {
	static var unrecognized: Self { get }
}
public extension QuotaWireToken {
	init(from decoder: Decoder) throws {
		self = Self(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unrecognized
	}
	func encode(to encoder: Encoder) throws {
		var c = encoder.singleValueContainer()
		try c.encode(rawValue)
	}
}

public struct DesktopQuotaProjectionV1: Codable, Equatable, Sendable {
	public let coreEpoch, revision: Int64
	public let boot: String
	public let mono: Int64
	enum CodingKeys: String, CodingKey { case coreEpoch = "core_epoch", revision, boot, mono }
}
public struct DesktopPlanDisplayV1: Codable, Equatable, Sendable {
	public enum State: String, QuotaWireToken { case known, rawOnly = "raw_only", conflict, missing, unrecognized }
	public enum Basis: String, QuotaWireToken { case mapping, raw, vendorDisplayName = "vendor_display_name", unrecognized }
	public enum Reason: String, QuotaWireToken { case notReported = "not_reported", unsafeValue = "unsafe_value", unrecognized }
	public enum Source: String, QuotaWireToken {
		case codexRateLimits = "codex_rate_limits", codexAccountRead = "codex_account_read"
		case claudeAuthStatus = "claude_auth_status", claudeLocalConfig = "claude_local_config"
		case antigravityStatusLine = "antigravity_statusline", antigravityQuota = "antigravity_quota", unrecognized
	}
	public struct Raw: Codable, Equatable, Sendable { public let field, value: String }
	public let state: State
	public let name, shortName: WireField<String>
	public let basis: WireField<Basis>
	public let source: Source
	public let raw: [Raw]
	public let reason: WireField<Reason>
	enum CodingKeys: String, CodingKey { case state, name, shortName = "short_name", basis, source, raw, reason }
}
public enum DesktopQuotaFailureDetailV1: String, QuotaWireToken {
	case missingLine = "missing_line", shapeInvalid = "shape_invalid", timezoneUnresolved = "timezone_unresolved", unrecognized
}
public struct DesktopQuotaContextV1: Codable, Equatable, Sendable {
	public enum Reason: String, QuotaWireToken { case contextChanged = "context_changed", signedOut = "signed_out", nonSubscription = "non_subscription", identityKeyReset = "identity_key_reset", unrecognized }
	public let invalidatedAt: String
	public let reason: Reason
	enum CodingKeys: String, CodingKey { case invalidatedAt = "invalidated_at", reason }
}
public struct DesktopQuotaIdentityV1: Codable, Equatable, Sendable {
	public enum State: String, QuotaWireToken { case identified, signedOut = "signed_out", nonSubscription = "non_subscription", unknown, unrecognized }
	public enum Freshness: String, QuotaWireToken { case current, lastRead = "last_read", unrecognized }
	public enum Failure: String, QuotaWireToken { case neverProbed = "never_probed", probeFailed = "probe_failed", parseFailed = "parse_failed", incomparable, unrecognized }
	public enum Organization: String, QuotaWireToken { case organization, workspace, personal, unknown, unrecognized }
	public enum Association: String, QuotaWireToken { case confirmed, unconfirmed, unrecognized }
	public let state: State
	public let freshness: Freshness
	public let unknownReason, failure: WireField<Failure>
	public let currentUntil, observedAt, attemptedAt, failureAt, emailMasked, organizationName: WireField<String>
	public let organizationKind: WireField<Organization>
	public let source: DesktopPlanDisplayV1.Source
	public let planDisplay: WireField<DesktopPlanDisplayV1>
	public let quotaAssociation: WireField<Association>
	enum CodingKeys: String, CodingKey {
		case state, freshness, failure, source, unknownReason = "unknown_reason", currentUntil = "current_until",
		     observedAt = "observed_at", attemptedAt = "attempted_at", failureAt = "failure_at",
		     emailMasked = "email_masked", organizationName = "organization_name", organizationKind = "organization_kind",
		     planDisplay = "plan_display", quotaAssociation = "quota_association"
	}
}

/// C11's additive subscription section. `available` is false only when the
/// producer could not build it; every per-client state, including the gate and
/// reading off, is a client record.
public struct DesktopSubscriptionSnapshotV1: Codable, Equatable, Sendable {
	/// A legacy/missing additive section preserves the pre-field presentation:
	/// quota remains visible but unavailable. Only an explicit reading=false
	/// from the current producer hides the tab.
	public static let unavailable = DesktopSubscriptionSnapshotV1(available: false, reading: true, clients: [])

	public let available: Bool
	public let reading: Bool
	public let clients: [DesktopSubscriptionClientV1]
	public let selectedClients: [String]?
	public let projection: WireField<DesktopQuotaProjectionV1>
	/// Set only by a producer that sends the presentation extension. The
	/// fields above then come from it, never from the v1 slots beside it.
	public let delivery: DesktopQuotaDeliveryV1?

	// Until the Widget's allowlisted identity model is installed, publish
	// only its existing quota fields. Never persist the helper's full identity.
	var legacyWidgetSubscription: Self {
		Self(available: available, reading: reading, clients: clients.map {
			var legacy = $0
			legacy.identity = .absent
			legacy.planDisplay = .absent
			legacy.quotaContext = .absent
			legacy.failureDetail = .absent
			return legacy
		}, selectedClients: selectedClients)
	}

	private enum CodingKeys: String, CodingKey {
		case available, reading, clients, projection, selectedClients = "selected_clients", presentation
	}

	public init(available: Bool, reading: Bool = true, clients: [DesktopSubscriptionClientV1],
	            projection: WireField<DesktopQuotaProjectionV1> = .absent, selectedClients: [String]? = nil,
	            delivery: DesktopQuotaDeliveryV1? = nil) {
		self.projection = projection
		self.delivery = delivery
		self.available = available
		self.reading = reading
		self.clients = clients
		self.selectedClients = selectedClients
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		if container.contains(.presentation), try !container.decodeNil(forKey: .presentation) {
			// A presentation this reader cannot use withholds quota and nothing
			// else; the rest of the snapshot stays readable.
			let section = (try? container.decode(DesktopQuotaPresentationV1.self, forKey: .presentation))?.section
			self = section ?? .unavailable
			return
		}
		delivery = nil
		available = try container.decode(Bool.self, forKey: .available)
		reading = try container.decodeIfPresent(Bool.self, forKey: .reading) ?? true
		clients = try container.decode([DesktopSubscriptionClientV1].self, forKey: .clients)
		selectedClients = try container.decodeIfPresent([String].self, forKey: .selectedClients)
		projection = try container.decode(WireField<DesktopQuotaProjectionV1>.self, forKey: .projection)
	}

	/// Writes what the producer writes: while reading is on, the v1 slots
	/// beside a presentation disclose nothing.
	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		if let delivery {
			try container.encode(DesktopQuotaPresentationV1(self, delivery), forKey: .presentation)
			if reading {
				try container.encode(false, forKey: .available)
				try container.encode(true, forKey: .reading)
				try container.encode([DesktopSubscriptionClientV1](), forKey: .clients)
				try container.encodeNil(forKey: .projection)
				return
			}
		}
		try container.encode(available, forKey: .available)
		try container.encode(reading, forKey: .reading)
		try container.encode(clients, forKey: .clients)
		try container.encodeIfPresent(selectedClients, forKey: .selectedClients)
		try container.encode(projection, forKey: .projection)
	}

	/// Figures without a delivery cannot be withdrawn, so the App does not
	/// take them from a helper. Other domains of that helper stay usable.
	public var withholdingUnprotectedQuota: Self {
		delivery != nil || !reading ? self : .unavailable
	}

	/// The section of a delivery the App asked for with `requestID`. A
	/// section that answers another request, or none, is withheld as a
	/// transport failure; the other domains of the same reply stay usable.
	/// Whether the request is still the current one is the caller's decision.
	///
	/// A matching answer drops the id: it names the call, not the state, so
	/// two answers about one state stay equal and republish nothing.
	public func answering(_ requestID: String) -> Self {
		let protected = withholdingUnprotectedQuota
		guard let delivery = protected.delivery else { return protected }
		guard delivery.requestID == requestID else { return .unavailable }
		return Self(available: protected.available, reading: protected.reading, clients: protected.clients,
			projection: protected.projection, selectedClients: protected.selectedClients,
			delivery: DesktopQuotaDeliveryV1(root: delivery.root, requestID: nil, transaction: delivery.transaction))
	}

	/// What this section says about one client. A failure withdraws nothing.
	public func quotaReturn(for client: String) -> DesktopQuotaReturnV1 {
		if available, !reading { return .withdrawal(.init(reason: .probeDisabled)) }
		guard available, delivery != nil else { return .transportFailure(root: delivery?.root) }
		if selectedClients?.contains(client) == false { return .withdrawal(.init(reason: .notSelected)) }
		guard let record = clients.first(where: { $0.client == client }), let state = record.delivery else {
			return .transportFailure(root: delivery?.root)
		}
		switch state.kind {
		case .snapshot: return .snapshot(record)
		case .withdrawal:
			return .withdrawal(.init(reason: state.reason ?? .unrecognized, permanent: state.permanent,
				generation: state.generation, sequence: state.sequence, rejectedThrough: state.rejectedThrough))
		case .unrecognized: return .transportFailure(root: delivery?.root)
		}
	}
}

/// One client's part of a quota reply.
public enum DesktopQuotaReturnV1: Equatable, Sendable {
	case snapshot(DesktopSubscriptionClientV1)
	case withdrawal(DesktopQuotaWithdrawalV1)
	/// `root` is the verified state root of a section that could not be read,
	/// and nil when the root itself was not verified.
	case transportFailure(root: String?)
}

/// A proven reason to stop showing a client's earlier figures. Only a
/// permanent one invalidates the generation or sequence it names.
public struct DesktopQuotaWithdrawalV1: Equatable, Sendable {
	public enum Reason: String, QuotaWireToken {
		case contextChanged = "context_changed", signedOut = "signed_out", identityKeyReset = "identity_key_reset"
		case nonSubscription = "non_subscription", notOfficial = "not_official"
		case routeConflict = "route_conflict", routeUnknown = "route_unknown", probeDisabled = "probe_disabled"
		/// Never sent: the client is missing from `selected_clients`.
		case notSelected = "not_selected"
		case unrecognized
	}
	public let reason: Reason
	public let permanent: Bool
	public let generation, sequence, rejectedThrough: Int64?

	init(reason: Reason, permanent: Bool = false, generation: Int64? = nil, sequence: Int64? = nil, rejectedThrough: Int64? = nil) {
		self.reason = reason
		self.permanent = permanent
		self.generation = generation
		self.sequence = sequence
		self.rejectedThrough = rejectedThrough
	}
}

public struct DesktopQuotaTransactionV1: Codable, Equatable, Sendable {
	public let coreEpoch, revision: Int64
	public let boot: String?
	public let mono: Int64?
	enum CodingKeys: String, CodingKey { case coreEpoch = "core_epoch", revision, boot, mono }
}

/// Facts about the read itself. `transaction` is present even when the
/// ordering projection was withheld.
public struct DesktopQuotaDeliveryV1: Equatable, Sendable {
	public let root, requestID: String?
	public let transaction: DesktopQuotaTransactionV1?
}

public struct DesktopQuotaClientDeliveryV1: Codable, Equatable, Sendable {
	public enum Kind: String, QuotaWireToken { case snapshot, withdrawal, unrecognized }
	public enum Comparison: String, QuotaWireToken { case same, different, incomparable, unrecognized }
	public let kind: Kind
	public let reason: DesktopQuotaWithdrawalV1.Reason?
	public let permanent: Bool
	public let generation, sequence: Int64
	public let rejectedThrough: Int64?
	public let comparison: Comparison?
	public let failureAt: String?
	public let partial: Bool
	enum CodingKeys: String, CodingKey {
		case kind, reason, permanent, generation, sequence, comparison, partial
		case rejectedThrough = "rejected_through", failureAt = "failure_at"
	}
}

public struct DesktopQuotaWindowDisplayV1: Codable, Equatable, Sendable {
	/// A window from a producer without these facts: no account, no plan.
	public static let unproven = Self(attributed: false, lastReading: false, expired: false, previousPeriod: false,
		expectedUpdateAt: nil, effectiveIntervalSeconds: nil)
	public let attributed, lastReading, expired, previousPeriod: Bool
	public let expectedUpdateAt: String?
	public let effectiveIntervalSeconds: Int64?
	enum CodingKeys: String, CodingKey {
		case attributed, expired, lastReading = "last_reading", previousPeriod = "previous_period"
		case expectedUpdateAt = "expected_update_at", effectiveIntervalSeconds = "effective_interval_seconds"
	}
}

private struct DesktopQuotaPresentationV1: Codable {
	static let formatVersion = 1
	let formatVersion: Int
	let root, requestID: String?
	let transaction: DesktopQuotaTransactionV1?
	let projection: DesktopQuotaProjectionV1?
	let available, reading: Bool
	let selectedClients: [String]?
	let clients: [DesktopSubscriptionClientV1]

	enum CodingKeys: String, CodingKey {
		case formatVersion = "format_version", root, requestID = "request_id", transaction, projection
		case available, reading, selectedClients = "selected_clients", clients
	}

	init(_ section: DesktopSubscriptionSnapshotV1, _ delivery: DesktopQuotaDeliveryV1) {
		formatVersion = Self.formatVersion
		(root, requestID, transaction) = (delivery.root, delivery.requestID, delivery.transaction)
		projection = section.projection.value
		(available, reading, selectedClients, clients) = (section.available, section.reading, section.selectedClients, section.clients)
	}

	/// Nil when a figure lacks the facts it must be shown or withdrawn with.
	var section: DesktopSubscriptionSnapshotV1? {
		guard formatVersion == Self.formatVersion, !available || root != nil else { return nil }
		let complete = clients.allSatisfy { client in
			switch client.delivery?.kind {
			case .snapshot: client.windows.allSatisfy { window in
				guard let display = window.display else { return false }
				return !display.expired || display.expectedUpdateAt != nil && display.effectiveIntervalSeconds != nil
			}
			case .withdrawal: client.windows.isEmpty
			case .unrecognized, nil: false
			}
		}
		guard complete else { return nil }
		return .init(available: available, reading: reading, clients: clients,
			projection: projection.map { .value($0) } ?? .null, selectedClients: selectedClients,
			delivery: .init(root: root, requestID: requestID, transaction: transaction))
	}
}

public enum DesktopQuotaReasonV1: String, QuotaWireToken {
	case notReported = "not_reported"
	case notOfficial = "not_official"
	case neverProbed = "never_probed"
	case probeFailed = "probe_failed"
	case parseFailed = "parse_failed"
	case notConsented = "not_consented"
	case probeDisabled = "probe_disabled"
	case nonSubscription = "non_subscription"
	case routeConflict = "route_conflict"
	case routeUnknown = "route_unknown"
	case signedOut = "signed_out"
	case unrecognized
}

// claude-local-quota A13: tolerant like DesktopPlanDisplayV1.Source. A strict
// enum let one future source value fail the whole snapshot (every Widget then
// read `.unreadable(category: .decode)`); an unknown value now decodes to
// `.unrecognized` and is presented as if no source were reported.
public enum DesktopQuotaSourceV1: String, QuotaWireToken {
	case codexAppServer = "codex_app_server"
	case claudeStatusLine = "claude_statusline"
	case claudeUsageProse = "claude_usage_prose"
	case claudeLocalCache = "claude_local_cache"
	case antigravityStatusLine = "antigravity_statusline"
	case antigravityQuota = "antigravity_quota"
	case unrecognized
}

/// Thresholds shared by the menu bar and every quota Widget size.
public enum QuotaTone: Equatable, Sendable {
	case neutral, elevated, warning

	public init(usedPercent: Double?) {
		guard let usedPercent else { self = .neutral; return }
		self = usedPercent >= 90 ? .warning : usedPercent >= 75 ? .elevated : .neutral
	}
}

public struct DesktopSubscriptionClientV1: Codable, Equatable, Sendable {
	public static let supportedClients = ["codex", "claude", "antigravity"]
	public fileprivate(set) var identity: WireField<DesktopQuotaIdentityV1>
	public fileprivate(set) var planDisplay: WireField<DesktopPlanDisplayV1>
	public fileprivate(set) var quotaContext: WireField<DesktopQuotaContextV1>
	public fileprivate(set) var failureDetail: WireField<DesktopQuotaFailureDetailV1>
	/// Present only on a record from the presentation extension.
	public let delivery: DesktopQuotaClientDeliveryV1?

	public var displayPlanShortName: String? {
		switch planDisplay {
		case .absent: return plan
		case .null: return nil
		case let .value(p): return p.state == .known || p.state == .rawOnly ? p.shortName.value : nil
		}
	}
	public let client: String
	public let applicable: Bool
	public let applicableReason: DesktopQuotaReasonV1?
	public let source: DesktopQuotaSourceV1?
	public let observedAt: String?
	public let stale: Bool
	public let attributionConfirmed: Bool
	public let plan: String?
	public let planReason: DesktopQuotaReasonV1?
	public let windows: [DesktopSubscriptionWindowV1]
	/// Resolved once by the producer (C11); a surface reads it and never
	/// recomputes it, so the popover and the widget cannot disagree.
	public let tightestWindowKey: String?
	public let resetAllowance: DesktopResetAllowanceV1?
	public let resetAllowanceReason: DesktopQuotaReasonV1?
	public let observedResetAt: String?
	public let failure: DesktopQuotaReasonV1?
	public let creditsReported: Bool?
	public let creditsSource: String?

	enum CodingKeys: String, CodingKey {
		case identity, planDisplay = "plan_display", quotaContext = "quota_context", failureDetail = "failure_detail"
		case client
		case applicable
		case applicableReason = "applicable_reason"
		case source
		case observedAt = "observed_at"
		case stale
		case attributionConfirmed = "attribution_confirmed"
		case plan
		case planReason = "plan_reason"
		case windows
		case tightestWindowKey = "tightest_window_key"
		case resetAllowance = "reset_allowance"
		case resetAllowanceReason = "reset_allowance_reason"
		case observedResetAt = "observed_reset_at"
		case failure
		case creditsReported = "credits_reported", creditsSource = "credits_source"
		case delivery
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		client = try container.decode(String.self, forKey: .client)
		identity = try container.decode(WireField<DesktopQuotaIdentityV1>.self, forKey: .identity)
		planDisplay = try container.decode(WireField<DesktopPlanDisplayV1>.self, forKey: .planDisplay)
		quotaContext = try container.decode(WireField<DesktopQuotaContextV1>.self, forKey: .quotaContext)
		failureDetail = try container.decode(WireField<DesktopQuotaFailureDetailV1>.self, forKey: .failureDetail)
		guard Self.supportedClients.contains(client) else {
			throw DecodingError.dataCorruptedError(forKey: .client, in: container, debugDescription: "unknown quota client")
		}
		applicable = try container.decode(Bool.self, forKey: .applicable)
		applicableReason = try container.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .applicableReason)
		source = try container.decodeIfPresent(DesktopQuotaSourceV1.self, forKey: .source)
		observedAt = try decodeQuotaTimestamp(container, .observedAt)
		stale = try container.decode(Bool.self, forKey: .stale)
		attributionConfirmed = try container.decode(Bool.self, forKey: .attributionConfirmed)
		plan = try container.decodeIfPresent(String.self, forKey: .plan)
		planReason = try container.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .planReason)
		windows = try container.decode([DesktopSubscriptionWindowV1].self, forKey: .windows)
		tightestWindowKey = try container.decodeIfPresent(String.self, forKey: .tightestWindowKey)
		if let key = tightestWindowKey, !windows.contains(where: { $0.key == key }) {
			throw DecodingError.dataCorruptedError(forKey: .tightestWindowKey, in: container, debugDescription: "tightest window is not one of the windows")
		}
		resetAllowance = try container.decodeIfPresent(DesktopResetAllowanceV1.self, forKey: .resetAllowance)
		resetAllowanceReason = try container.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .resetAllowanceReason)
		observedResetAt = try decodeQuotaTimestamp(container, .observedResetAt)
		failure = try container.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .failure)
		creditsReported = try container.decodeIfPresent(Bool.self, forKey: .creditsReported)
		creditsSource = try container.decodeIfPresent(String.self, forKey: .creditsSource)
		delivery = try container.decodeIfPresent(DesktopQuotaClientDeliveryV1.self, forKey: .delivery)
	}
}

public struct DesktopSubscriptionWindowV1: Codable, Equatable, Sendable {
	public let key: String
	public let label: String?
	public let windowMinutes: Int?
	public let windowMinutesReason: DesktopQuotaReasonV1?
	public let usedPercent: Double?
	public let remainingAmount: Int64?
	public let poolKey: String?
	public let precisionPP: Double?
	/// Nil in old snapshots. Only the two older clients have key-based evidence.
	public let shared: Bool?
	public let resetsAt: String?
	/// Set only when resetsAt is absent -- mirrors windowMinutesReason,
	/// except this field has exactly one possible cause (the vendor did not
	/// report a reset time), unlike window_minutes' several distinct ones.
	public let resetsAtReason: DesktopQuotaReasonV1?
	/// This window's own observation instant, distinct from the client's
	/// aggregate observed_at (the newest across windows/envelope): a surface
	/// dating the windows it actually displays needs each window's own age.
	public let observedAt: String?
	/// This window's own provenance, additive for the same reason as
	/// observedAt: a status-line refresh that updates only one Claude window
	/// leaves the other stored window from the prose route (C5), and the
	/// client-level source alone would mislabel it (Codex PR #5 sixth
	/// review, P2).
	public let source: DesktopQuotaSourceV1?
	let display: DesktopQuotaWindowDisplayV1?
	/// Never expired without a plan, never attributed without proof.
	public var displayFacts: DesktopQuotaWindowDisplayV1 { display ?? .unproven }

	enum CodingKeys: String, CodingKey {
		case key
		case label
		case windowMinutes = "window_minutes"
		case windowMinutesReason = "window_minutes_reason"
		case usedPercent = "used_percent"
		case remainingAmount = "remaining_amount", poolKey = "pool_key", precisionPP = "precision_pp", shared
		case resetsAt = "resets_at"
		case resetsAtReason = "resets_at_reason"
		case observedAt = "observed_at"
		case source, display
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		key = try container.decode(String.self, forKey: .key)
		label = try container.decodeIfPresent(String.self, forKey: .label)
		windowMinutes = try container.decodeIfPresent(Int.self, forKey: .windowMinutes)
		windowMinutesReason = try container.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .windowMinutesReason)
		usedPercent = decodeQuotaPercent(container, .usedPercent)
		remainingAmount = (try? container.decode(Int64.self, forKey: .remainingAmount)).flatMap { $0 >= 0 ? $0 : nil }
		poolKey = try container.decodeIfPresent(String.self, forKey: .poolKey)
		precisionPP = try container.decodeIfPresent(Double.self, forKey: .precisionPP)
		shared = try container.decodeIfPresent(Bool.self, forKey: .shared)
		resetsAt = try decodeQuotaTimestamp(container, .resetsAt)
		resetsAtReason = try container.decodeIfPresent(DesktopQuotaReasonV1.self, forKey: .resetsAtReason)
		observedAt = try decodeQuotaTimestamp(container, .observedAt)
		source = try container.decodeIfPresent(DesktopQuotaSourceV1.self, forKey: .source)
		display = try container.decodeIfPresent(DesktopQuotaWindowDisplayV1.self, forKey: .display)
	}

	public func encode(to encoder: Encoder) throws {
		var container = encoder.container(keyedBy: CodingKeys.self)
		try container.encode(key, forKey: .key)
		try container.encodeIfPresent(label, forKey: .label)
		try container.encodeIfPresent(windowMinutes, forKey: .windowMinutes)
		try container.encodeIfPresent(windowMinutesReason, forKey: .windowMinutesReason)
		try container.encode(usedPercent, forKey: .usedPercent)
		try container.encodeIfPresent(remainingAmount, forKey: .remainingAmount)
		try container.encodeIfPresent(poolKey, forKey: .poolKey)
		try container.encodeIfPresent(precisionPP, forKey: .precisionPP)
		try container.encodeIfPresent(shared, forKey: .shared)
		try container.encodeIfPresent(resetsAt, forKey: .resetsAt)
		try container.encodeIfPresent(resetsAtReason, forKey: .resetsAtReason)
		try container.encodeIfPresent(observedAt, forKey: .observedAt)
		try container.encodeIfPresent(source, forKey: .source)
		try container.encodeIfPresent(display, forKey: .display)
	}

	static func legacyShared(key: String, client: String) -> Bool {
		switch client {
		case "codex": ["codex", "codex_secondary"].contains(key)
		case "claude": ["five_hour", "seven_day"].contains(key)
		default: false
		}
	}
}

func decodeQuotaPercent<K>(_ container: KeyedDecodingContainer<K>, _ key: K) -> Double? {
	guard let value = try? container.decode(Double.self, forKey: key), (0...100).contains(value) else { return nil }
	return value
}

/// The one rule every surface names a window's span by: whole days, otherwise
/// the nearest hour. No length, or one that is not positive, is a missing span. Each surface formats `count` through its own catalog.
public struct QuotaWindowSpan: Equatable, Sendable {
	public static let daysKey = "%lldd window"
	public static let hoursKey = "%lldh window"

	public let key: String
	public let count: Int64

	public init?(minutes: Int?) {
		guard let minutes, minutes > 0 else { return nil }
		let days = minutes % 1440 == 0
		key = days ? Self.daysKey : Self.hoursKey
		count = days ? Int64(minutes / 1440) : Int64((Double(minutes) / 60).rounded())
	}
}

public enum UnpricedIdentifierName {
	/// An identifier with no model part stands for usage a client wrote
	/// without naming a model; it is shown in words, not as an empty name.
	public static func shown(_ identifier: String, notRecorded: String) -> String {
		if identifier.isEmpty { return notRecorded }
		return identifier.hasSuffix("/") ? identifier + notRecorded : identifier
	}
}

public enum QuotaWindowName {
	/// A limit's two windows share its vendor label, so the span is always
	/// appended, never replaced by the label.
	public static func make(label: String?, span: String, translate: (String) -> String = { $0 }) -> String {
		guard let label, !label.isEmpty else { return span }
		return "\(ownLabels.contains(label) ? translate(label) : label) · \(span)"
	}

	/// Labels AgentDeck writes itself and therefore translates. Every other
	/// label is a vendor's name and is shown as sent.
	public static let ownLabels: Set<String> = ["Claude and GPT"]

	/// A window's place among the named windows showing its span; an unnamed
	/// one counts only unnamed windows, whose names are all the same span.
	public static func ordinal(_ windows: [DesktopSubscriptionWindowV1], at index: Int, span: (DesktopSubscriptionWindowV1) -> String) -> String {
		ordinal(windows, at: index, label: \.label, span: span)
	}

	private static func ordinal<Window>(_ windows: [Window], at index: Int,
	                                    label: (Window) -> String?, span: (Window) -> String) -> String {
		func named(_ window: Window) -> Bool { label(window)?.isEmpty == false }
		let peers = windows.indices.filter {
			named(windows[$0]) == named(windows[index]) && span(windows[$0]) == span(windows[index])
		}
		return peers.count > 1 ? " · #\((peers.firstIndex(of: index) ?? 0) + 1)" : ""
	}

	/// The name shown, with the ordinal only when another window has the same one.
	public static func distinct(_ windows: [DesktopSubscriptionWindowV1], at index: Int, span: (DesktopSubscriptionWindowV1) -> String,
	                            translate: (String) -> String = { $0 }) -> String {
		distinct(windows, at: index, label: \.label, span: span, translate: translate)
	}

	static func distinct<Window>(_ windows: [Window], at index: Int,
	                             label: (Window) -> String?, span: (Window) -> String,
	                             translate: (String) -> String = { $0 }) -> String {
		func name(_ window: Window) -> String { make(label: label(window), span: span(window), translate: translate) }
		let own = name(windows[index])
		let duplicated = windows.indices.contains { $0 != index && name(windows[$0]) == own }
		return duplicated ? own + ordinal(windows, at: index, label: label, span: span) : own
	}
}

public struct DesktopResetAllowanceV1: Codable, Equatable, Sendable {
	public let remaining: Int?
	public let remainingReason: DesktopQuotaReasonV1?
	public let total: Int?
	public let totalReason: DesktopQuotaReasonV1?
	public let credits: [DesktopResetCreditV1]

	enum CodingKeys: String, CodingKey {
		case remaining
		case remainingReason = "remaining_reason"
		case total
		case totalReason = "total_reason"
		case credits
	}
}

public struct DesktopResetCreditV1: Codable, Equatable, Sendable {
	public let key: String
	public let title: String
	public let status: String
	public let grantedAt: String?
	public let expiresAt: String?

	enum CodingKeys: String, CodingKey {
		case key
		case title
		case status
		case grantedAt = "granted_at"
		case expiresAt = "expires_at"
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		key = try container.decode(String.self, forKey: .key)
		title = try container.decode(String.self, forKey: .title)
		status = try container.decode(String.self, forKey: .status)
		grantedAt = try decodeQuotaTimestamp(container, .grantedAt)
		expiresAt = try decodeQuotaTimestamp(container, .expiresAt)
	}
}

func decodeQuotaTimestamp<Key: CodingKey>(_ container: KeyedDecodingContainer<Key>, _ key: Key) throws -> String? {
	guard let value = try container.decodeIfPresent(String.self, forKey: key) else {
		return nil
	}
	guard isRFC3339Timestamp(value) else {
		throw DecodingError.dataCorruptedError(forKey: key, in: container, debugDescription: "not an RFC 3339 timestamp")
	}
	return value
}

private func isRFC3339Timestamp(_ value: String) -> Bool {
	let pattern = #"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$"#
	guard value.range(of: pattern, options: .regularExpression) != nil else {
		return false
	}

	let basic = ISO8601DateFormatter()
	basic.formatOptions = [.withInternetDateTime]
	if basic.date(from: value) != nil {
		return true
	}

	let fractional = ISO8601DateFormatter()
	fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
	return fractional.date(from: value) != nil
}

// Kept only by the managed invocation until the original snapshot path settles.
struct DesktopUsageRoundTerminal: Sendable {
	let roundID: String?
	let observation: DesktopUsageRoundObservation
	let sessionFailure: SessionFailure?

	// Only independent session failures from scanruntime.failureCode.
	// Ownership, cancellation, deadlines and unrecognized failures stay hidden.
	enum SessionFailure: String, Sendable {
		case scanFailed = "scan_failed"
		case sourceIdentityPending = "source_identity_pending"
		case unknownSchema = "unknown_schema"
		case stateBusy = "state_busy"
		case schemaAhead = "schema_ahead"

		func commandError(bootstrap: Bool) -> String {
			// desktop.bootstrap reports a generic incomplete round. Only scan
			// passes a DomainError to the CLI's errorCode mapping.
			switch self {
			case .stateBusy, .schemaAhead: return bootstrap ? "runtime_error" : rawValue
			case .scanFailed, .sourceIdentityPending, .unknownSchema: return "runtime_error"
			}
		}
	}

	func matchesExit(_ status: Int32, stderr: Data) -> Bool {
		guard let failure = sessionFailure else { return status == 0 && stderr.isEmpty }
		guard status == 1 else { return false }
		let expected = failure.commandError(bootstrap: roundID != nil)
		guard let object = try? JSONSerialization.jsonObject(with: stderr) as? Object,
			Self.unambiguous(stderr),
			object["command"] as? String == (roundID == nil ? "scan" : "desktop.bootstrap"),
			Self.integer(object["schema_version"]) == 1, let error = object["error"] as? Object,
			error["code"] as? String == expected
		else { return false }
		return true
	}

	private typealias Object = [String: Any]

	private static func integer(_ value: Any?) -> Int64? {
		guard let number = value as? NSNumber, CFGetTypeID(number) != CFBooleanGetTypeID() else { return nil }
		return Int64(number.stringValue)
	}

	private static func issues(_ domain: Object) -> Bool? {
		guard let field = domain["source_issues"] else { return false } // paired omitempty
		guard let entries = field as? [Object], entries.allSatisfy({
			$0["path"] is String && $0["reason"] is String && $0["category"] is String
		}) else { return nil }
		return !entries.isEmpty
	}

	// Foundation accepts integral floats as Int64 and collapses duplicate
	// object keys. The Go terminal producer emits only integer numbers and
	// literal field names. Check those lexical constraints before decoding.
	private static func unambiguous(_ line: Data) -> Bool {
		let bytes = Array(line)
		var keys = [Set<ArraySlice<UInt8>>]()
		var i = 0
		while i < bytes.count {
			switch bytes[i] {
			case 123: keys.append([])
			case 125:
				guard keys.popLast() != nil else { return false }
			case 34:
				i += 1
				let start = i
				var escaped = false
				while i < bytes.count && bytes[i] != 34 {
					if bytes[i] == 92 { escaped = true; i += 1 }
					i += 1
				}
				guard i < bytes.count else { return false }
				let key = bytes[start..<i]
				i += 1
				while i < bytes.count && (bytes[i] == 32 || bytes[i] == 9 || bytes[i] == 13) { i += 1 }
				if i < bytes.count && bytes[i] == 58 {
					guard !escaped, !keys.isEmpty, keys[keys.count - 1].insert(key).inserted else { return false }
				}
				continue
			case 46, 69, 101:
				if i > 0 && (48...57).contains(bytes[i - 1]) { return false }
			default: break
			}
			i += 1
		}
		return keys.isEmpty
	}

	static func decode(_ line: Data, bootstrap: Bool) -> Self? {
		guard let envelope = try? JSONSerialization.jsonObject(with: line) as? Object,
			unambiguous(line), integer(envelope["schema_version"]) == (bootstrap ? 2 : 1),
			envelope["command"] as? String == (bootstrap ? "desktop.bootstrap" : "scan"),
			envelope["type"] as? String == (bootstrap ? "terminal" : "result"),
			envelope["error"] == nil, let data = envelope["data"] as? Object,
			let usage = data["usage"] as? Object, let session = data["session"] as? Object,
			usage["state"] as? String == "completed", usage["error_code"] == nil,
			usage["ownership_refusal"] == nil, session["ownership_refusal"] == nil,
			let changes = usage["changes"] as? Object, let count = integer(changes["malformed"]), count > 0,
			let usageIssues = issues(usage), let sessionIssues = issues(session)
		else { return nil }
		let failure: SessionFailure?
		switch session["state"] as? String {
		case "completed" where session["error_code"] == nil: failure = nil
		case "failed":
			guard let code = session["error_code"] as? String, let recognized = SessionFailure(rawValue: code)
			else { return nil }
			failure = recognized
		default: return nil
		}
		let id: String?
		if bootstrap {
			guard let round = data["round_id"] as? String, !round.isEmpty, round.utf8.count <= 128,
				round.utf8.allSatisfy({ (33...126).contains($0) }), envelope["partial"] == nil,
				envelope["scope"] == nil, data["scope"] == nil
			else { return nil }
			id = round
		} else {
			guard envelope["scope"] as? String == "both", data["scope"] as? String == "both",
				let generatedAt = envelope["generated_at"] as? String, isRFC3339Timestamp(generatedAt),
				let partial = envelope["partial"] as? NSNumber, CFGetTypeID(partial) == CFBooleanGetTypeID(),
				partial.boolValue == (usageIssues || sessionIssues || failure != nil)
			else { return nil }
			id = nil
		}
		return Self(roundID: id, observation: .init(malformed: count, hasSourceIssues: usageIssues), sessionFailure: failure)
	}
}
