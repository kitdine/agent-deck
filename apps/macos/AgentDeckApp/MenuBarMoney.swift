import AgentDeckShared
import Foundation

/// The panel's only way to write an amount: `$19.58` when it is complete,
/// `≈$19.58` when a part of it is unknown, `—` when there is none.
struct PanelMoney: Equatable, Sendable {
	enum Status: Equatable, Sendable { case exact, partial, none }

	let status: Status
	let value: Decimal?
	private let currency: String

	static let none = PanelMoney(nil, .none)
	static let zero = PanelMoney(0, .exact)

	init(_ value: Decimal?, _ status: Status, currency: String = "USD") {
		self.value = status == .none ? nil : value
		self.status = value == nil ? .none : status
		self.currency = currency
	}

	init(_ amount: DesktopPricingAmountV1?) {
		if amount?.status == "complete", let value = Self.decimal(amount?.amount) {
			self.init(value, .exact, currency: amount?.currency ?? "USD")
		} else {
			self.init(Self.decimal(amount?.knownAmount), .partial, currency: amount?.currency ?? "USD")
		}
	}

	init(_ totals: DesktopPresentationTotalsV1) {
		if !totals.pricingComplete {
			self.init(incomplete: totals.knownProviderCost)
		} else if let cost = totals.providerCost {
			self.init(Self.decimal(cost), .exact)
		} else {
			self.init(incomplete: totals.knownProviderCost)
		}
	}

	init(_ value: DesktopPresentationValueV1) {
		if value.costIncomplete {
			self.init(incomplete: value.providerCost)
		} else {
			self.init(Self.decimal(value.providerCost), .exact)
		}
	}

	/// Helpers without a price projection give a known cost of zero both for
	/// nothing priced and for nothing spent; only the former is incomplete.
	init(incomplete known: String?) {
		let value = Self.decimal(known)
		self.init(value == 0 ? nil : value, .partial)
	}

	var text: String { text(compact: false) }

	/// `compact` drops the cents of amounts from $100 up.
	func text(compact: Bool) -> String {
		guard let value else { return "—" }
		let digits = compact && abs(value) >= 100 ? 0 : 2
		let amount = value.formatted(.currency(code: currency).presentation(.narrow)
			.precision(.fractionLength(digits)).locale(DesktopLocale.current))
		return status == .partial ? "≈\(amount)" : amount
	}

	var number: Double? { value.map { NSDecimalNumber(decimal: $0).doubleValue } }

	func divided(by divisor: Int) -> PanelMoney {
		PanelMoney(value.map { $0 / Decimal(divisor) }, status, currency: currency)
	}

	/// A missing part makes the sum partial; nothing known makes it none.
	static func sum(_ parts: [PanelMoney]) -> PanelMoney {
		let known = parts.compactMap(\.value)
		guard !known.isEmpty, Set(parts.filter { $0.value != nil }.map(\.currency)).count == 1 else { return .none }
		return PanelMoney(known.reduce(0, +), parts.allSatisfy { $0.status == .exact } ? .exact : .partial,
			currency: parts.first { $0.value != nil }?.currency ?? "USD")
	}

	/// The part of a whole, or nil without both amounts or with nothing spent.
	static func share(_ part: PanelMoney, of whole: PanelMoney) -> Double? {
		guard part.currency == whole.currency, let part = part.number, let whole = whole.number, whole > 0 else { return nil }
		return min(1, max(0, part / whole))
	}

	private static func decimal(_ raw: String?) -> Decimal? {
		raw.flatMap { Decimal(string: $0, locale: Locale(identifier: "en_US_POSIX")) }
	}
}

extension DesktopFormat {
	/// One written form in every language: `16.4M`, `391M`, `13.3B`.
	static func tokens(_ value: Int64) -> String {
		let number = Double(value)
		func fixed(_ value: Double, _ digits: Int, _ unit: String) -> String {
			String(format: "%.\(digits)f", locale: Locale(identifier: "en_US_POSIX"), value) + unit
		}
		switch value {
		case 999_950_000...: return fixed(number / 1e9, 1, "B")
		case 99_950_000...: return fixed(number / 1e6, 0, "M")
		case 999_500...: return fixed(number / 1e6, 1, "M")
		case 1_000...: return fixed(number / 1e3, 0, "K")
		default: return String(value)
		}
	}

	/// At most one decimal; a share that would read 0 % is `<0.1%`.
	static func share(_ value: Double?) -> String {
		guard let value else { return "—" }
		if value > 0, value < 0.0005 { return "<0.1%" }
		return value.formatted(.percent.precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current))
	}

	/// Only a full coverage reads 100 %.
	static func coverage(percent: Double) -> String {
		share((percent * 10 + 1e-6).rounded(.down) / 1000)
	}

	/// `3h16m`, `12m`: the one written form of a span in the panel.
	static func span(seconds: Int64) -> String {
		quotaCountdown(seconds: TimeInterval(seconds))
	}

	/// `15–16 时` / `15–16h` for narrow cells.
	static func shortHourWindow(_ hour: Int) -> String {
		t(DesktopCopy.hourRangeShort, Int64(hour), Int64((hour + 1) % 24))
	}

	/// `15:00–16:00`, the same in every language.
	static func hourRange(_ hour: Int) -> String {
		String(format: "%02d:00–%02d:00", hour, (hour + 1) % 24)
	}

	static func veryShortWeekday(mondayBased index: Int) -> String {
		var calendar = Calendar(identifier: .gregorian)
		calendar.locale = DesktopLocale.current
		return calendar.veryShortWeekdaySymbols[(index + 1) % 7]
	}

	/// The age of the snapshot: the plain span, or "just now" within a minute.
	static func age(_ value: String, now: Date) -> String {
		guard let date = timestamp(value) else { return value }
		return now.timeIntervalSince(date) < 60 ? t(DesktopCopy.freshnessJustNow) : ago(value, now: now)
	}
}
