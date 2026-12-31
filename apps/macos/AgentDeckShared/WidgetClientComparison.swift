import Foundation

enum WidgetUsageAge: Equatable, Sendable {
	case unknown, current, aging, old

	static let agingAfter: TimeInterval = 15 * 60
	static let oldAfter: TimeInterval = 6 * 60 * 60

	init(generatedAt: Date?, now: Date) {
		guard let generatedAt else {
			self = .unknown
			return
		}
		let age = now.timeIntervalSince(generatedAt)
		if age > Self.oldAfter { self = .old }
		else if age >= Self.agingAfter { self = .aging }
		else { self = .current }
	}

	static func transitions(generatedAt: Date) -> [Date] {
		let lastAgingInstant = generatedAt.addingTimeInterval(oldAfter)
		return [
			generatedAt.addingTimeInterval(agingAfter),
			Date(timeIntervalSinceReferenceDate: lastAgingInstant.timeIntervalSinceReferenceDate.nextUp),
		]
	}
}

/// Shared by the read-only Widget and the host's semantic reload projection.
/// These values are derived from an existing publication and never stored in it.
struct WidgetClientComparison: Encodable, Equatable, Sendable {
	static let clients = DesktopUsageClientV1.clients.filter { $0 != "all" }

	enum Period: String, CaseIterable, Encodable, Sendable {
		case today, sevenDays = "7d", thirtyDays = "30d"

		var dayCount: Int {
			switch self {
			case .today: 1
			case .sevenDays: 7
			case .thirtyDays: 30
			}
		}
	}

	enum Unavailability: Encodable, Equatable, Sendable {
		case usageUnavailable, missingClient, ambiguousClient, periodsUnavailable, missingPeriod, ambiguousPeriod
	}

	enum Amount: Encodable, Equatable, Sendable {
		case complete(Double), partial(Double), noEstimate

		init(_ totals: DesktopPresentationTotalsV1) {
			let value = totals.pricingComplete ? totals.providerCost : totals.knownProviderCost
			guard let value, let amount = Double(value), amount.isFinite, amount >= 0 else {
				self = .noEstimate
				return
			}
			if totals.pricingComplete { self = .complete(amount) }
			else if amount > 0 { self = .partial(amount) }
			else { self = .noEstimate }
		}
	}

	enum Coverage: Encodable, Equatable, Sendable {
		case unavailable, noEvents, events(priced: Int64, unpriced: Int64)

		init(pricing: DesktopUsagePricingV1, period: Period) {
			let matches = pricing.items.filter { $0.period == period.rawValue }
			guard pricing.available, matches.count == 1, let item = matches.first,
				item.pricedEvents >= 0, item.unpricedEvents >= 0
			else {
				self = .unavailable
				return
			}
			if item.pricedEvents == 0 && item.unpricedEvents == 0 { self = .noEvents }
			else { self = .events(priced: item.pricedEvents, unpriced: item.unpricedEvents) }
		}
	}

	struct Trend: Encodable, Equatable, Sendable {
		/// Civil labels, represented at UTC midnight to preserve the producer's
		/// local dates regardless of the device's current time zone.
		let firstDay: Date
		let lastDay: Date
		let tokens: [Int64]

		var peakIndex: Int? {
			guard let maximum = tokens.max(), maximum > 0 else { return nil }
			return tokens.firstIndex(of: maximum)
		}

		func day(at index: Int) -> Date? {
			Self.calendar.date(byAdding: .day, value: index, to: firstDay)
		}

		static let calendar: Calendar = {
			var calendar = Calendar(identifier: .gregorian)
			calendar.timeZone = TimeZone(secondsFromGMT: 0)!
			return calendar
		}()
	}

	struct Usage: Encodable, Equatable, Sendable {
		let tokens: Int64
		let hasNoActivity: Bool
		let amount: Amount
		let coverage: Coverage
		let trend: Trend?
	}

	enum Readout: Encodable, Equatable, Sendable {
		case unavailable(Unavailability), usage(Usage)
	}

	struct Row: Encodable, Equatable, Sendable, Identifiable {
		let client: String
		let readout: Readout

		var id: String { client }
		var usage: Usage? {
			guard case let .usage(usage) = readout else { return nil }
			return usage
		}
	}

	let rows: [Row]

	var maximumTokens: Int64 { rows.compactMap { $0.usage?.tokens }.max() ?? 0 }

	init(available: Bool, presentation: DesktopUsagePresentationV1, from: String?, to: String?, period: Period,
		includingOpenCode: Bool = false
	) {
		// The current Widget and its reload comparison adopt the fourth row together.
		let clients = includingOpenCode ? Self.clients : Self.clients.filter { $0 != "opencode" }
		rows = clients.map { client in
			guard available, presentation.available else { return Row(client: client, readout: .unavailable(.usageUnavailable)) }
			let matches = presentation.scopes.filter { $0.client == client }
			guard let scope = matches.first else { return Row(client: client, readout: .unavailable(.missingClient)) }
			guard matches.count == 1 else { return Row(client: client, readout: .unavailable(.ambiguousClient)) }
			guard scope.periods.available else { return Row(client: client, readout: .unavailable(.periodsUnavailable)) }
			let periods = scope.periods.items.filter { $0.period == period.rawValue }
			guard let selected = periods.first else { return Row(client: client, readout: .unavailable(.missingPeriod)) }
			guard periods.count == 1 else { return Row(client: client, readout: .unavailable(.ambiguousPeriod)) }
			let totals = selected.totals
			guard totals.tokens >= 0 else { return Row(client: client, readout: .unavailable(.periodsUnavailable)) }
			return Row(client: client, readout: .usage(Usage(
				tokens: totals.tokens, hasNoActivity: totals.tokens == 0 && totals.events == 0,
				amount: Amount(totals), coverage: Coverage(pricing: scope.pricing, period: period),
				trend: Self.trend(scope: scope, period: period, from: from, to: to)
			)))
		}
	}

	private static func trend(scope: DesktopUsageScopeV1, period: Period, from: String?, to: String?) -> Trend? {
		guard let end = publicationDay(from: from, to: to, daily: scope.daily) else { return nil }
		if period == .today {
			// The wire decoder already requires 0...throughHour with no holes.
			guard let hourly = scope.hourly, hourly.available else { return nil }
			let tokens = hourly.items.map(\.value.tokens)
			guard tokens.allSatisfy({ $0 >= 0 }) else { return nil }
			return Trend(firstDay: end, lastDay: end, tokens: tokens)
		}
		guard let tokens = dailyTokens(scope.daily, endingAt: end, count: period.dayCount),
			let start = Trend.calendar.date(byAdding: .day, value: 1 - period.dayCount, to: end)
		else { return nil }
		return Trend(firstDay: start, lastDay: end, tokens: tokens)
	}

	private static func publicationDay(from: String?, to: String?, daily: DesktopUsageDailyV1) -> Date? {
		let start = from.flatMap(midnight)
		let next = to.flatMap(midnight)
		if let start, let next {
			return Trend.calendar.date(byAdding: .day, value: 1, to: start) == next ? start : nil
		}
		// An older file can establish its day using its own complete 90-day
		// series. A present but malformed or contradictory bound is not legacy.
		guard from == nil || start != nil, to == nil || next != nil,
			daily.items.count == 90, let final = daily.items.map(\.date).max(),
			let lastDay = DesktopTimestamp.date(from: final + "T00:00:00Z"),
			dailyTokens(daily, endingAt: lastDay, count: 90) != nil,
			start == nil || start == lastDay,
			next == nil || Trend.calendar.date(byAdding: .day, value: 1, to: lastDay) == next
		else { return nil }
		return lastDay
	}

	private static func midnight(_ stamp: String) -> Date? {
		guard stamp.range(of: #"^\d{4}-\d{2}-\d{2}T00:00:00(?:\.0+)?(?:Z|[+-]\d{2}:\d{2})$"#, options: .regularExpression) != nil,
			DesktopTimestamp.date(from: stamp) != nil else { return nil }
		let label = String(stamp.prefix(10))
		guard let date = DesktopTimestamp.date(from: label + "T00:00:00Z"), dayLabel(date) == label else { return nil }
		return date
	}

	private static func dailyTokens(_ daily: DesktopUsageDailyV1, endingAt end: Date, count: Int) -> [Int64]? {
		guard daily.available else { return nil }
		let byDay = Dictionary(grouping: daily.items, by: \.date)
		let tokens = (1 - count ... 0).compactMap { offset -> Int64? in
			guard let day = Trend.calendar.date(byAdding: .day, value: offset, to: end),
				let matches = byDay[dayLabel(day)], matches.count == 1,
				let value = matches.first?.value.tokens, value >= 0
			else { return nil }
			return value
		}
		return tokens.count == count ? tokens : nil
	}

	private static func dayLabel(_ date: Date) -> String {
		let parts = Trend.calendar.dateComponents([.year, .month, .day], from: date)
		return String(format: "%04d-%02d-%02d", parts.year ?? 0, parts.month ?? 0, parts.day ?? 0)
	}
}
