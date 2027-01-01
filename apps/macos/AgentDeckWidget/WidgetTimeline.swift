import AppIntents
#if DEBUG && !AGENTDECK_PERF
import Darwin
#endif
import Foundation
import WidgetKit

enum WidgetTimelinePolicy {
	static let minimumRefresh: TimeInterval = 3 * 60
	static let defaultRefresh: TimeInterval = 4 * 60
	static let maximumRefresh: TimeInterval = 5 * 60
	/// Steps for the age of a quota reading while no reload arrives, which may
	/// be hours after the App was quit. The gaps grow with the shown unit.
	static let readingAgeMinutes: [TimeInterval] = [1, 2, 3, 4, 5, 10, 15, 20, 25, 30, 45, 60, 75, 90, 105, 120]
		+ (3 ... 12).map { TimeInterval($0 * 60) }

	static func refreshDate(suggestedAt: String?, now: Date) -> Date {
		let minimum = now.addingTimeInterval(minimumRefresh)
		let maximum = now.addingTimeInterval(maximumRefresh)
		guard let suggestedAt, let suggested = date(suggestedAt) else {
			return now.addingTimeInterval(defaultRefresh)
		}
		return min(max(suggested, minimum), maximum)
	}

	static func date(_ value: String) -> Date? {
		let fractional = ISO8601DateFormatter()
		fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
		if let result = fractional.date(from: value) {
			return result
		}
		return ISO8601DateFormatter().date(from: value)
	}
}

#if DEBUG
private struct WidgetAcceptanceClock: Decodable {
	private static let originalZone = NSTimeZone.default
	let schemaVersion: Int
	let now: String
	let timeZone: String?

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case now
		case timeZone = "time_zone"
	}

	static func read(in directory: URL) throws -> Date? {
		let data: Data
		do {
			data = try AppGroupSnapshotBytes.readBounded(at: directory.appendingPathComponent("acceptance-clock.json"))
		} catch AppGroupSnapshotByteReadError.missing {
			NSTimeZone.default = originalZone
			return nil
		}
		guard data.count <= 4096 else { throw WidgetLoadFailure.unreadable(category: .oversized) }
		let clock = try JSONDecoder().decode(Self.self, from: data)
		guard clock.schemaVersion == 1, let instant = WidgetTimelinePolicy.date(clock.now) else {
			throw WidgetLoadFailure.unreadable(category: .decode)
		}
		var zone = originalZone
		if let identifier = clock.timeZone {
			guard identifier != "Local", let requested = TimeZone(identifier: identifier) else {
				throw WidgetLoadFailure.unreadable(category: .decode)
			}
			zone = requested
		}
		NSTimeZone.default = zone
		return instant
	}
}
#endif

/// The authorized quota, checked once more under the shared lock.
struct WidgetQuotaLoader: Sendable {
	static let attempts = 3

	let reader: AppGroupQuotaReader
	/// The figures an App from before the authorized publication last wrote.
	var oldQuota: @Sendable () -> AppGroupSubscriptionV1? = { nil }
	/// Called between the last read of the figures and that check. An isolated
	/// run stops here to let the App withdraw or replace what was read.
	var beforeFinalCheck: @Sendable () -> Void = {}
	#if DEBUG && !AGENTDECK_PERF
	var afterFinalCheck: @Sendable (QuotaNativeWidgetSampler.Authorization?) -> Void = { _ in }
	#endif

	/// Calls `build` with the current publication and returns what it built
	/// before the lock is released, so `build` must not wait. A candidate that
	/// was overtaken is dropped and read again; nil means nothing may be shown.
	///
	/// After an upgrade the old figures of each client stand until the new App
	/// has published or refused that client; `build` is told whose they are.
	func sealed<T>(_ build: (AppGroupSubscriptionV1?, _ carriedOver: Set<String>) -> T) -> T {
		var overtaken: T?
		#if DEBUG && !AGENTDECK_PERF
		var overtakenSample: QuotaNativeWidgetSampler.Authorization?
		#endif
		for _ in 0 ..< Self.attempts {
			#if DEBUG && !AGENTDECK_PERF
			overtakenSample = nil
			#endif
			overtaken = nil
			let candidate = reader.candidate()
			let old = candidate?.decidesAll == true ? nil : oldQuota()
			beforeFinalCheck()
			guard let candidate else {
				let (decided, hasReceipts) = reader.decided()
				guard !hasReceipts else { continue }
				let left = old?.leftOver(by: decided)
				return build(left, Set(left?.clients.map(\.client) ?? []))
			}
			#if DEBUG && !AGENTDECK_PERF
			guard let (built, isCurrent, sample) = reader.seal(candidate, { authorized in
				let (subscription, carriedOver) = authorized.carrying(old)
				let built = build(subscription, carriedOver)
				return (built, authorized.isCurrent, QuotaNativeWidgetSampler.Authorization(
					publications: authorized.publications, wall: Date().timeIntervalSince1970,
					uptime: clock_gettime_nsec_np(CLOCK_UPTIME_RAW)
				))
			}) else { continue }
			if isCurrent { afterFinalCheck(sample) }
			overtakenSample = sample
			#else
			guard let (built, isCurrent) = reader.seal(candidate, { authorized in
				let (subscription, carriedOver) = authorized.carrying(old)
				return (build(subscription, carriedOver), authorized.isCurrent)
			}) else { continue }
			#endif
			if isCurrent { return built }
			overtaken = built
		}
		#if DEBUG && !AGENTDECK_PERF
		afterFinalCheck(overtakenSample)
		#endif
		return overtaken ?? build(nil, [])
	}
}

struct WidgetSnapshotLoader: Sendable {
	private let loadOutcome: @Sendable () -> WidgetLoadOutcome
	/// Nil only for an injected snapshot, whose own quota section is then shown.
	private let quota: WidgetQuotaLoader?
	#if DEBUG
	private var clockDirectory: URL?
	#endif

	init(reader: WidgetSnapshotReader? = WidgetSnapshotReader(), beforeFinalQuotaCheck: @escaping @Sendable () -> Void = {}) {
		#if DEBUG
		clockDirectory = reader?.directoryURL
		#endif
		quota = reader.map { reader in
			WidgetQuotaLoader(reader: .init(directoryURL: reader.directoryURL), oldQuota: { try? reader.readWithOldQuota().subscription },
				beforeFinalCheck: beforeFinalQuotaCheck)
		}
		loadOutcome = {
			guard let reader else { return .failed(.containerUnavailable) }
			do {
				return .loaded(try reader.read())
			} catch let failure as WidgetLoadFailure {
				return .failed(failure)
			} catch {
				return .failed(.unreadable(category: .io))
			}
		}
	}

	#if DEBUG && !AGENTDECK_PERF
	init(reader: WidgetSnapshotReader, beforeFinalQuotaCheck: @escaping @Sendable () -> Void,
		 afterFinalQuotaCheck: @escaping @Sendable (QuotaNativeWidgetSampler.Authorization?) -> Void) {
		clockDirectory = reader.directoryURL
		quota = WidgetQuotaLoader(reader: .init(directoryURL: reader.directoryURL),
			oldQuota: { try? reader.readWithOldQuota().subscription },
			beforeFinalCheck: beforeFinalQuotaCheck, afterFinalCheck: afterFinalQuotaCheck)
		loadOutcome = {
			do { return .loaded(try reader.read()) }
			catch let failure as WidgetLoadFailure { return .failed(failure) }
			catch { return .failed(.unreadable(category: .io)) }
		}
	}
	#endif

	init(readSnapshot: @escaping @Sendable () throws -> WidgetDesktopSnapshotV1) {
		quota = nil
		loadOutcome = {
			do {
				return .loaded(try readSnapshot())
			} catch let failure as WidgetLoadFailure {
				return .failed(failure)
			} catch {
				return .failed(.unreadable(category: .io))
			}
		}
	}

	init(loadOutcome: @escaping @Sendable () -> WidgetLoadOutcome) {
		quota = nil
		self.loadOutcome = loadOutcome
	}

	/// Builds a quota result from one entry. The other domains are read first;
	/// their failure does not hide quota that is still authorized.
	func quota<T>(_ selection: QuotaWidgetSelection, now: Date, placeholder: Bool, _ build: (AgentDeckWidgetEntry) -> T) -> T {
		let entry = entry(
			kind: .quota, client: selection.primaryClient ?? .all, period: .today, now: now,
			placeholder: placeholder, quotaSelection: selection
		)
		guard !placeholder, let quota else { return build(entry) }
		return quota.sealed { build(entry.withQuota($0, carriedOver: $1)) }
	}

	func entry(
		kind: AgentDeckWidgetKind,
		client: WidgetClient,
		period: WidgetPeriod,
		now: Date,
		placeholder: Bool = false,
		quotaSelection: QuotaWidgetSelection? = nil
	) -> AgentDeckWidgetEntry {
		// Read once per entry so views never consult the container during rendering.
		// WidgetKit must still receive the actual wall time for scheduling.
		#if DEBUG
		var instant: Date?
		do {
			if !placeholder, let clockDirectory {
				instant = try WidgetAcceptanceClock.read(in: clockDirectory)
			}
		} catch {
			return AgentDeckWidgetEntry(
				date: now, outcome: .failed(.unreadable(category: .decode)), kind: kind, client: client,
				period: period, quotaSelection: quotaSelection
			)
		}
		#endif
		let entry = AgentDeckWidgetEntry(
			date: now,
			outcome: placeholder ? .placeholder : loadOutcome(),
			kind: kind,
			client: client,
			period: period,
			quotaSelection: quotaSelection
		)
		#if DEBUG
		return entry.withClock(instant)
		#else
		return entry
		#endif
	}
}

struct ClientPeriodTimelineProvider: AppIntentTimelineProvider {
	let kind: AgentDeckWidgetKind
	private let loader: WidgetSnapshotLoader
	private let now: @Sendable () -> Date

	init(
		kind: AgentDeckWidgetKind,
		loader: WidgetSnapshotLoader = WidgetSnapshotLoader(),
		now: @escaping @Sendable () -> Date = Date.init
	) {
		self.kind = kind
		self.loader = loader
		self.now = now
	}

	func entry(client: WidgetClient, period: WidgetPeriod, placeholder: Bool = false) -> AgentDeckWidgetEntry {
		loader.entry(kind: kind, client: client, period: period, now: now(), placeholder: placeholder)
	}

	func placeholder(in context: Context) -> AgentDeckWidgetEntry {
		entry(client: .all, period: .today, placeholder: true)
	}

	func snapshot(for configuration: ClientPeriodWidgetIntent, in context: Context) async -> AgentDeckWidgetEntry {
		entry(client: configuration.client ?? .all, period: configuration.period ?? .today)
	}

	func timeline(for configuration: ClientPeriodWidgetIntent, in context: Context) async -> Timeline<AgentDeckWidgetEntry> {
		let entry = entry(client: configuration.client ?? .all, period: configuration.period ?? .today)
		let refresh = WidgetTimelinePolicy.refreshDate(suggestedAt: entry.snapshot?.nextRefreshAt, now: entry.date)
		return Timeline(entries: [entry], policy: .after(refresh))
	}
}

struct ClientTimelineProvider: AppIntentTimelineProvider {
	let kind: AgentDeckWidgetKind
	private let loader: WidgetSnapshotLoader
	private let now: @Sendable () -> Date

	init(
		kind: AgentDeckWidgetKind,
		loader: WidgetSnapshotLoader = WidgetSnapshotLoader(),
		now: @escaping @Sendable () -> Date = Date.init
	) {
		self.kind = kind
		self.loader = loader
		self.now = now
	}

	func entry(client: WidgetClient, placeholder: Bool = false) -> AgentDeckWidgetEntry {
		loader.entry(kind: kind, client: client, period: fixedPeriod, now: now(), placeholder: placeholder)
	}

	func placeholder(in context: Context) -> AgentDeckWidgetEntry {
		entry(client: .all, placeholder: true)
	}

	func snapshot(for configuration: ClientWidgetIntent, in context: Context) async -> AgentDeckWidgetEntry {
		entry(client: configuration.client ?? .all)
	}

	func timeline(for configuration: ClientWidgetIntent, in context: Context) async -> Timeline<AgentDeckWidgetEntry> {
		let entry = entry(client: configuration.client ?? .all)
		let refresh = WidgetTimelinePolicy.refreshDate(suggestedAt: entry.snapshot?.nextRefreshAt, now: entry.date)
		return Timeline(entries: [entry], policy: .after(refresh))
	}

	private var fixedPeriod: WidgetPeriod {
		kind == .rhythm ? .thirtyDays : .today
	}
}

struct ClientComparisonTimelineProvider: AppIntentTimelineProvider {
	private let loader: WidgetSnapshotLoader
	private let now: @Sendable () -> Date

	init(loader: WidgetSnapshotLoader = WidgetSnapshotLoader(), now: @escaping @Sendable () -> Date = Date.init) {
		self.loader = loader
		self.now = now
	}

	func entry(period: WidgetPeriod = .today, placeholder: Bool = false) -> AgentDeckWidgetEntry {
		loader.entry(kind: .clientComparison, client: .all, period: period, now: now(), placeholder: placeholder)
	}

	func placeholder(in context: Context) -> AgentDeckWidgetEntry {
		entry(placeholder: true)
	}

	func snapshot(for configuration: ClientComparisonWidgetIntent, in context: Context) async -> AgentDeckWidgetEntry {
		entry(period: configuration.period)
	}

	func timeline(for configuration: ClientComparisonWidgetIntent, in context: Context) async -> Timeline<AgentDeckWidgetEntry> {
		timeline(period: configuration.period)
	}

	func timeline(period: WidgetPeriod) -> Timeline<AgentDeckWidgetEntry> {
		let entry = entry(period: period)
		let refresh = WidgetTimelinePolicy.refreshDate(suggestedAt: entry.snapshot?.nextRefreshAt, now: entry.date)
		let transitions = entry.snapshot.flatMap { DesktopTimestamp.date(from: $0.generatedAt) }
			.map { WidgetUsageAge.transitions(generatedAt: $0).filter { $0 > entry.date } } ?? []
		return Timeline(entries: [entry] + transitions.map(entry.at), policy: .after(refresh))
	}
}

// Quota's own provider, distinct from ClientTimelineProvider because it takes
// QuotaWidgetIntent (no .all case -- see that type's doc).
struct QuotaTimelineProvider: AppIntentTimelineProvider {
	private let loader: WidgetSnapshotLoader
	private let now: @Sendable () -> Date

	init(
		loader: WidgetSnapshotLoader = WidgetSnapshotLoader(),
		now: @escaping @Sendable () -> Date = Date.init
	) {
		self.loader = loader
		self.now = now
	}

	func entry(configuration: QuotaWidgetIntent = QuotaWidgetIntent(), placeholder: Bool = false) -> AgentDeckWidgetEntry {
		// The wrapped getter can supply a default for an unset parameter. Use
		// the public storage state and honor real values the host already set.
		entry(
			primaryState: configuration.$client.valueState,
			secondaryState: configuration.$secondClient.valueState,
			placeholder: placeholder
		)
	}

	func entry(
		primaryState: IntentParameter<QuotaWidgetClient?>.ValueState,
		secondaryState: IntentParameter<QuotaWidgetSecondaryClient?>.ValueState,
		placeholder: Bool = false
	) -> AgentDeckWidgetEntry {
		loader.quota(selection(primaryState, secondaryState), now: now(), placeholder: placeholder) { $0 }
	}

	private func selection(
		_ primaryState: IntentParameter<QuotaWidgetClient?>.ValueState,
		_ secondaryState: IntentParameter<QuotaWidgetSecondaryClient?>.ValueState
	) -> QuotaWidgetSelection {
		let primary: QuotaWidgetClient? = switch primaryState {
		case .unset: nil
		case let .set(value): value
		@unknown default: .unrecognized
		}
		let secondary: QuotaWidgetSecondaryClient? = switch secondaryState {
		case .unset: nil
		case let .set(value): value
		@unknown default: .unrecognized
		}
		return QuotaWidgetSelection(primary: primary, secondary: secondary)
	}

	func placeholder(in context: Context) -> AgentDeckWidgetEntry {
		entry(placeholder: true)
	}

	func snapshot(for configuration: QuotaWidgetIntent, in context: Context) async -> AgentDeckWidgetEntry {
		#if DEBUG && !AGENTDECK_PERF
		if QuotaNativeWidgetSampler.isDedicatedIdentity {
			guard let sampler = QuotaNativeWidgetSampler() else {
				return QuotaTimelineProvider(loader: .init(reader: nil)).entry(configuration: configuration)
			}
			return sampler.sample("snapshot", family: context.family) { loader in
				QuotaTimelineProvider(loader: loader).entry(configuration: configuration)
			} entries: { [$0] }
		}
		#endif
		return entry(configuration: configuration)
	}

	func timeline(for configuration: QuotaWidgetIntent, in context: Context) async -> Timeline<AgentDeckWidgetEntry> {
		#if DEBUG && !AGENTDECK_PERF
		if QuotaNativeWidgetSampler.isDedicatedIdentity {
			guard let sampler = QuotaNativeWidgetSampler() else {
				return QuotaTimelineProvider(loader: .init(reader: nil)).timeline(configuration: configuration, family: context.family)
			}
			return sampler.sample("timeline", family: context.family) { loader in
				QuotaTimelineProvider(loader: loader).timeline(configuration: configuration, family: context.family)
			} entries: { $0.entries }
		}
		#endif
		return timeline(configuration: configuration, family: context.family)
	}

	/// All entries come from one publication and are built under its final check.
	/// Later ones change what time alone changes: how long ago a reading was
	/// taken, a planned update that was missed and a period that ended.
	func timeline(configuration: QuotaWidgetIntent = QuotaWidgetIntent(), family: WidgetFamily) -> Timeline<AgentDeckWidgetEntry> {
		let selection = selection(configuration.$client.valueState, configuration.$secondClient.valueState)
		return loader.quota(selection, now: now(), placeholder: false) { entry in
			let refresh = WidgetTimelinePolicy.refreshDate(suggestedAt: entry.snapshot?.nextRefreshAt, now: entry.date)
			let transitions = entry.surfaceModel.quotaChanges(family: family).map { next in
				let item = entry.at(next)
				#if DEBUG && !AGENTDECK_PERF
				if QuotaNativeWidgetSampler.isDedicatedIdentity, let fixtureNow = entry.acceptanceInstant {
					return item.withClock(fixtureNow.addingTimeInterval(next.timeIntervalSince(entry.date)))
				}
				#endif
				return item
			}
			return Timeline(entries: [entry] + transitions, policy: .after(refresh))
		}
	}
}
