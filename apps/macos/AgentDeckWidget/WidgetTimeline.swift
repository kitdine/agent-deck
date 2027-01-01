import AppIntents
import Foundation
import WidgetKit

enum WidgetTimelinePolicy {
	static let minimumRefresh: TimeInterval = 3 * 60
	static let defaultRefresh: TimeInterval = 4 * 60
	static let maximumRefresh: TimeInterval = 5 * 60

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

struct WidgetSnapshotLoader: Sendable {
	private let loadOutcome: @Sendable () -> WidgetLoadOutcome
	#if DEBUG
	private var clockDirectory: URL?
	#endif

	init(reader: WidgetSnapshotReader? = WidgetSnapshotReader()) {
		#if DEBUG
		clockDirectory = reader?.directoryURL
		#endif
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

	init(readSnapshot: @escaping @Sendable () throws -> WidgetDesktopSnapshotV1) {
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
		self.loadOutcome = loadOutcome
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

extension AgentDeckWidgetEntry {
	/// This entry, and the same snapshot again at each later instant that gives
	/// its card another state. Nobody publishes at those instants, and the system
	/// may hold back the next read. A running time ("5 minutes ago") follows the
	/// reads.
	func timeline(changingAt instants: [Date]) -> Timeline<AgentDeckWidgetEntry> {
		let refresh = WidgetTimelinePolicy.refreshDate(suggestedAt: snapshot?.nextRefreshAt, now: date)
		let later = Set(instants).filter { $0 > date }.sorted()
		return Timeline(entries: [self] + later.map { at($0) }, policy: .after(refresh))
	}

	/// The ages a usage card states: that of its snapshot, and that of a session
	/// count kept from before it.
	var usageAgeTransitions: [Date] {
		var result = snapshot.flatMap { DesktopTimestamp.date(from: $0.generatedAt) }.map(WidgetUsageAge.transitions) ?? []
		if kind == .magnitude, case let .value(_, _, _, retainedAt?) = surfaceModel.sessionScopeRow {
			result.append(WidgetUsageAge.becomesOld(retainedAt))
		}
		return result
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
		timeline(client: configuration.client ?? .all, period: configuration.period ?? .today)
	}

	func timeline(client: WidgetClient, period: WidgetPeriod) -> Timeline<AgentDeckWidgetEntry> {
		let entry = entry(client: client, period: period)
		return entry.timeline(changingAt: entry.usageAgeTransitions)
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
		timeline(client: configuration.client ?? .all)
	}

	func timeline(client: WidgetClient) -> Timeline<AgentDeckWidgetEntry> {
		let entry = entry(client: client)
		return entry.timeline(changingAt: entry.usageAgeTransitions)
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
		return entry.timeline(changingAt: entry.usageAgeTransitions)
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
		let selection = QuotaWidgetSelection(primary: primary, secondary: secondary)
		return loader.entry(
			kind: .quota, client: selection.primaryClient ?? .all, period: .today, now: now(),
			placeholder: placeholder, quotaSelection: selection
		)
	}

	func placeholder(in context: Context) -> AgentDeckWidgetEntry {
		entry(placeholder: true)
	}

	func snapshot(for configuration: QuotaWidgetIntent, in context: Context) async -> AgentDeckWidgetEntry {
		entry(configuration: configuration)
	}

	func timeline(for configuration: QuotaWidgetIntent, in context: Context) async -> Timeline<AgentDeckWidgetEntry> {
		timeline(configuration: configuration, family: context.family)
	}

	func timeline(configuration: QuotaWidgetIntent = QuotaWidgetIntent(), family: WidgetFamily) -> Timeline<AgentDeckWidgetEntry> {
		let entry = entry(configuration: configuration)
		let model = entry.surfaceModel
		let instants = model.presentedQuotaClients(family: family).flatMap { slot -> [Date?] in
			[model.quotaLogin(slot, family: family)?.expires, model.quotaPlan(slot, family: family)?.expires]
				+ model.quotaWindows(for: slot, family: family).map(quotaResetDate)
		}
		return entry.timeline(changingAt: instants.compactMap { $0 })
	}
}
