import WidgetKit
import XCTest

final class WidgetCopyTests: XCTestCase {
	func testEveryKeyResolvesInBothShippedLanguages() throws {
		let bundle = Bundle(for: WidgetCopyTests.self)
		for identifier in ["en", "zh-Hans"] {
			let path = try XCTUnwrap(bundle.path(forResource: identifier, ofType: "lproj"))
			let localized = try XCTUnwrap(Bundle(path: path))
			for key in WidgetCopy.allKeys {
				let missing = "\u{0}missing"
				let value = localized.localizedString(forKey: key, value: missing, table: nil)
				XCTAssertNotEqual(value, missing, "\(identifier) is missing \(key)")
				XCTAssertFalse(value.isEmpty, "\(identifier) has an empty value for \(key)")
			}
		}
	}

	func testReviewedFailureCopyIsExactInBothShippedLanguages() throws {
		let expected: [String: [String: String]] = [
			"en": [
				"No Widget data yet": "No Widget data yet",
				"Open AgentDeck to refresh": "Open AgentDeck to refresh",
				"Widget storage unavailable": "Widget storage unavailable",
				"Open AgentDeck to retry": "Open AgentDeck to retry",
				"Widget data could not be read": "Widget data could not be read",
				"Will retry on the next refresh": "Will retry on the next refresh",
				"Widget data is from a newer AgentDeck": "Widget data is from a newer AgentDeck",
				"Upgrade AgentDeck to refresh": "Upgrade AgentDeck to refresh",
			],
			"zh-Hans": [
				"No Widget data yet": "还没有小组件数据",
				"Open AgentDeck to refresh": "打开 AgentDeck 以刷新",
				"Widget storage unavailable": "小组件存储不可用",
				"Open AgentDeck to retry": "打开 AgentDeck 以重试",
				"Widget data could not be read": "无法读取小组件数据",
				"Will retry on the next refresh": "等待下次刷新重试",
				"Widget data is from a newer AgentDeck": "小组件数据来自较新版本的 AgentDeck",
				"Upgrade AgentDeck to refresh": "升级 AgentDeck 后刷新",
			],
		]
		let bundle = Bundle(for: WidgetCopyTests.self)
		for (identifier, values) in expected {
			let path = try XCTUnwrap(bundle.path(forResource: identifier, ofType: "lproj"))
			let localized = try XCTUnwrap(Bundle(path: path))
			for (key, value) in values {
				XCTAssertEqual(WidgetCopy.text(key, bundle: localized), value, "\(identifier): \(key)")
			}
		}
	}

	func testInventoryContainsNoDuplicateKeys() {
		XCTAssertEqual(Set(WidgetCopy.allKeys).count, WidgetCopy.allKeys.count)
	}

	func testDefaultLookupUsesTheWidgetResourceBundle() {
		XCTAssertEqual(
			WidgetCopy.text("Usage"),
			WidgetCopy.text("Usage", bundle: WidgetCopy.resourceBundle)
		)
	}

	func testFooterUsesOneLocalizedFreshnessValue() throws {
		let bundle = Bundle(for: WidgetCopyTests.self)
		let cases = [
			("en", "6 hours ago", "Last updated 6 hours ago", "20 minutes ago", "Updated 20 minutes ago"),
			("zh-Hans", "6 小时前", "上次更新于6 小时前", "20 分钟前", "20 分钟前更新"),
		]

		for (identifier, oldRelative, oldExpected, agingRelative, agingExpected) in cases {
			let path = try XCTUnwrap(bundle.path(forResource: identifier, ofType: "lproj"))
			let localized = try XCTUnwrap(Bundle(path: path))
			let old = WidgetFooterPresentation(
				qualifiers: [.partial, .old],
				relativeTime: oldRelative,
				bundle: localized
			)
			let aging = WidgetFooterPresentation(
				qualifiers: [.aging],
				relativeTime: agingRelative,
				bundle: localized
			)

			XCTAssertEqual(old.updateText, oldExpected)
			XCTAssertEqual(old.qualifierText, WidgetCopy.text("Some data unavailable", bundle: localized))
			XCTAssertTrue(old.isOld)
			XCTAssertEqual(aging.updateText, agingExpected)
			XCTAssertEqual(aging.qualifierText, "")
			XCTAssertFalse(aging.isOld)
		}
	}

	func testSmallUsageCardsUseTheirShortCopyInBothShippedLanguages() throws {
		let expected = [
			("Short 30 days", "30d", "30 天"),
			("Short updated now", "now", "刚刚"),
			("Short some data unavailable", "Partial", "缺数据"),
			("Sessions unavailable", "Sessions unavailable", "会话范围不可用"),
			("Short top model", "Top", "最大模型"),
			("Determinable tokens", "Determinable·Tokens", "可确定·Token"),
		]
		let now = Date(timeIntervalSince1970: 1_000_000)
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))))
			let locale = Locale(identifier: english ? "en_US" : "zh-Hans_CN")
			for (key, en, zh) in expected { XCTAssertEqual(WidgetCopy.text(key, bundle: bundle), english ? en : zh) }

			func short(_ scope: DesktopSessionScopeV1, _ count: Int, _ unknown: Int?, hoursOld: Double? = nil) -> [String] {
				WidgetSessionScopeText.short(
					.value(scope: scope, count: count, unknownCount: unknown, retainedAt: hoursOld.map { now.addingTimeInterval(-$0 * 3_600) }),
					now: now, locale: locale, bundle: bundle
				)
			}
			XCTAssertEqual(short(.work, 12, 0), english
				? ["Work 12 · Unknown 0", "Work 12·Unknown 0", "Work 12"]
				: ["工作 12 会话 · 未知 0", "工作 12 会话·未知 0", "工作 12 会话"])
			XCTAssertEqual(WidgetFormat.shortBusiest("wednesday", hours: 14 ... 17, locale: locale, bundle: bundle),
				english ? "Busiest at Wed 14–17h" : "周三 14–17 时 最忙")
			XCTAssertEqual(WidgetFormat.shortBusiest("sunday", hours: 21 ... 24, locale: locale, bundle: bundle),
				english ? "Busiest at Sun 21–0h" : "周日 21–0 时 最忙", "midnight ends a range as 0")
			XCTAssertEqual(short(.auxiliary, 1, nil).first, english ? "Aux 1 · Unknown —" : "辅助 1 会话 · 未知 —")
			let age = relativeAge(minutes: 3 * 60, locale: locale)
			XCTAssertEqual(short(.all, 12, 4, hoursOld: 3), english
				? ["All 12 · \(age)", "All 12·\(age)"]
				: ["全部 12 会话 · \(age)", "全部 12 会话·\(age)", "全部 12 · \(age)", "全部 12·\(age)"])
			// The forms do not depend on the count: only the width picks one.
			XCTAssertEqual(short(.work, 1_234, 0, hoursOld: 3), english
				? ["Work 1,234 · \(age)", "Work 1,234·\(age)"]
				: ["工作 1,234 会话 · \(age)", "工作 1,234 会话·\(age)", "工作 1,234 · \(age)", "工作 1,234·\(age)"])
			XCTAssertEqual(short(.work, 88_888, 0, hoursOld: 3).last, english ? "Work 88.9K·\(age)" : "工作 8.9万·\(age)")
			XCTAssertEqual(WidgetSessionScopeText.short(.unavailable, bundle: bundle), [english ? "Sessions unavailable" : "会话范围不可用"])
			XCTAssertEqual(WidgetSessionScopeText.short(.usageCount(3), locale: locale, bundle: bundle), [english ? "Sessions · 3" : "会话 · 3"])
			XCTAssertFalse(WidgetSessionScopeText.isOld(now.addingTimeInterval(-6 * 3_600), now: now))
			XCTAssertTrue(WidgetSessionScopeText.isOld(now.addingTimeInterval(-6 * 3_600 - 1), now: now))
		}
	}

	/// The widest footers and session rows of each language, in its own locale:
	/// a rendered card follows the locale of the test process.
	@MainActor
	func testSmallFooterAndSessionRowFitOneLineInTheirOwnLocale() throws {
		let width = WidgetLayoutContract.canvas(.systemSmall).width - 32
		let now = Date(timeIntervalSince1970: 1_000_000)
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))))
			let locale = Locale(identifier: english ? "en_US" : "zh-Hans_CN")
			for period in [WidgetPeriod.today, .sevenDays, .thirtyDays, nil] {
				for minutes in [0, 5, 59, 23 * 60, 6 * 24 * 60] {
					for isPartial in [false, true] {
						let isOld = minutes > 6 * 60
						var qualifiers = [WidgetQualifier.incompleteCost]
						if isPartial { qualifiers.append(.partial) }
						if isOld { qualifiers.append(.old) }
						let footer = WidgetSmallFooterPresentation(
							qualifiers: qualifiers, period: period,
							relativeTime: minutes == 0 ? nil : relativeAge(minutes: minutes, locale: locale), bundle: bundle
						)
						let line = footer.updateText + (footer.partialText ?? "")
						XCTAssertEqual(footer.isOld, isOld, line)
						XCTAssertEqual(footer.partialText, isPartial ? (english ? "·Partial" : "·缺数据") : nil)
						XCTAssertEqual(line.contains(" · "), !isPartial && period != nil, "missing data closes the separators: \(line)")
						// The two halves are laid out side by side, each on whole pixels.
						let needed = widgetTextWidth(line, role: .footerUpdate)
						XCTAssertLessThanOrEqual(needed, width - 1, line)
					}
				}
			}
			for day in WidgetFormat.weekdays {
				let busiest = WidgetFormat.shortBusiest(day, hours: 20 ... 23, locale: locale, bundle: bundle)
				let needed = widgetTextWidth(busiest, role: .busiest)
				XCTAssertLessThanOrEqual(needed, width, busiest)
			}
			// The first two forms are whole. The later ones leave out the unknown
			// count, or the Chinese noun of a retained count. Where `omits` is nil
			// the font decides.
			let minutes59 = 59.0 / 60
			let rows: [(count: Int, unknown: Int, hoursOld: Double?, omits: Bool?)] = [
				(12, 0, nil, false), (128, 12, nil, false), (1_234, 567, nil, true),
				(12, 0, 3, false), (12, 0, 23, false), (128, 0, 23, false), (888, 0, minutes59, nil),
				(1_234, 0, minutes59, !english), (8_888, 0, 23, !english), (88_888, 0, minutes59, !english),
			]
			for row in rows {
				let retainedAt = row.hoursOld.map { now.addingTimeInterval(-$0 * 3_600) }
				let forms = WidgetSessionScopeText.short(
					.value(scope: .work, count: row.count, unknownCount: row.unknown, retainedAt: retainedAt),
					now: now, locale: locale, bundle: bundle
				)
				let fitting = forms.first { widgetTextWidth($0, role: .sessions) <= width }
				let shown = try XCTUnwrap(fitting, "\(language): \(forms)")
				if let omits = row.omits {
					XCTAssertEqual(!forms.prefix(2).contains(shown), omits, "\(language): \(shown)")
				}
			}
		}
	}

	/// The cards' wording is the prototype's. The widget editor and the gallery
	/// name the same periods and the comparison with entries of their own.
	func testCardCopyIsThePrototypesAndLeavesTheEditorAndGalleryAlone() throws {
		let expected = [
			("Card 7 days", "7 Days", "7 天"),
			("Card 30 days", "30 Days", "30 天"),
			("Column today", "Today", "今日"),
			("Tokens", "Tokens", "Token"),
			("Token mix", "Token mix", "Token 构成"),
			("Cache read", "Cache read", "读缓存"),
			("Cache write", "Cache write", "写缓存"),
			("cache write is billed", "cache write is billed", "写缓存计费"),
			("Top model", "Top model", "最大模型"),
			("Measurement quality", "Measurement quality", "归因质量"),
			("determinate cost", "determinate cost", "可确定成本"),
			("By provider", "By provider", "按服务商"),
			("Pricing coverage", "Pricing coverage", "计价覆盖"),
			("Unpriced identifiers", "Unpriced identifiers", "未计价标识"),
			("Cost remains visibly incomplete", "Cost remains visibly incomplete", "成本仍然可见地不完整"),
			("Hour of week", "Hour of week", "一周作息"),
			("90-day activity", "90-day activity", "90 天活动"),
			("No activity", "No activity", "无活动"),
			("Calls, no tokens", "Calls, no tokens", "有调用，无 Token"),
			("%lld more provider", "%lld more provider", "另 %lld 个服务商"),
			("%lld more providers", "%lld more providers", "另 %lld 个服务商"),
			("Avg / day", "Avg / day", "日均"),
			("Active", "Active", "活跃"),
			("Comparison title", "Client comparison", "客户端对比"),
			("Trend and peak", "Trend and peak", "走势与高峰"),
			("Same scale", "Same scale", "共用刻度"),
			("Tokens · same scale", "Tokens · same scale", "Token · 共用刻度"),
			("Comparison cost incomplete", "incomplete", "不完整"),
			("Comparison no estimate", "no estimate", "无估价"),
			("Comparison pricing unavailable", "no pricing data", "计价不可用"),
			("No entry for this period", "No entry for this period", "所选时段没有数据项"),
			// Not on a card.
			("Today", "Today", "今天"),
			("7 days", "7 days", "7 天"),
			("30 days", "30 days", "30 天"),
			("Client comparison", "Client comparison", "客户端用量对比"),
		]
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))))
			for (key, en, zh) in expected { XCTAssertEqual(WidgetCopy.text(key, bundle: bundle), english ? en : zh, key) }
			XCTAssertEqual(WidgetCopy.period(.today, bundle: bundle), english ? "Today" : "今天")
			XCTAssertEqual(WidgetCopy.period(.sevenDays, bundle: bundle), english ? "7 Days" : "7 天")
			XCTAssertEqual(WidgetCopy.period(.thirtyDays, bundle: bundle), english ? "30 Days" : "30 天")
			// Chinese names the whole before the part.
			XCTAssertEqual(WidgetCopy.format("%@ of %@", ["12K", "1.2M"], bundle: bundle), english ? "12K of 1.2M" : "1.2M 中的 12K")
			XCTAssertEqual(WidgetCopy.format("Peak %@", value: WidgetCopy.format("Peak hour", [Int64(9)], bundle: bundle), bundle: bundle),
				english ? "Peak 09:00" : "高峰 9时")
			XCTAssertEqual(WidgetCopy.format("Comparison unpriced calls", value: "2,499", bundle: bundle),
				english ? "2,499 unpriced" : "2,499 次未计价")
		}
	}

	private func relativeAge(minutes: Int, locale: Locale) -> String {
		let formatter = RelativeDateTimeFormatter()
		formatter.unitsStyle = .abbreviated
		formatter.locale = locale
		let now = Date(timeIntervalSince1970: 1_000_000)
		return formatter.localizedString(for: now.addingTimeInterval(TimeInterval(-minutes * 60)), relativeTo: now)
	}

	func testSmallUsageHeadersPreserveKindClientAndPeriodInBothLanguages() throws {
		let cases: [(AgentDeckWidgetKind, String, String, String, String)] = [
			(.magnitude, "Usage", "量级", "7 Days", "7 天"),
			(.composition, "Mix", "构成", "7 Days", "7 天"),
			(.trust, "Trust", "可信度", "Today", "今天"),
			(.rhythm, "Rhythm", "节律", "30 Days", "30 天"),
		]
		for language in ["en", "zh-Hans"] {
			let path = try XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))
			let bundle = try XCTUnwrap(Bundle(path: path))
			for (kind, enTitle, zhTitle, enPeriod, zhPeriod) in cases {
				let entry = AgentDeckWidgetEntry(
					date: Date(timeIntervalSince1970: 42_000), outcome: .failed(.missing),
					kind: kind, client: .antigravity, period: .sevenDays
				)
				let header = WidgetHeaderPresentation(entry: entry, family: .systemSmall, bundle: bundle)
				let expectedTitle = language == "en" ? enTitle : zhTitle
				let expectedPeriod = language == "en" ? enPeriod : zhPeriod
				XCTAssertEqual(header.title, expectedTitle)
				XCTAssertEqual(header.scope, "Antigravity")
				XCTAssertEqual(header.footerPeriod, expectedPeriod)
				XCTAssertEqual(header.accessibility, WidgetAccessibilityDescriptor(
					label: expectedTitle, value: "Antigravity, \(expectedPeriod)"
				))
				let failure = WidgetFailureSurfaceSemantics(entry: entry, family: .systemSmall, failure: .missing, bundle: bundle)
				XCTAssertEqual(failure.accessibilityNodes.first?.descriptor, header.accessibility)
				if kind == .rhythm {
					let regular = WidgetHeaderPresentation(entry: entry, family: .systemMedium, bundle: bundle)
					XCTAssertEqual(regular.title, language == "en" ? "Activity" : "活动")
				}
			}
		}
	}

	/// Trust and rhythm have a fixed period and name a client only when one is
	/// chosen. The other cards name their period and their client.
	func testLargerUsageHeadersNameAllClientsOnlyBesideAChosenPeriod() throws {
		let cases: [(AgentDeckWidgetKind, WidgetClient, String, String)] = [
			(.magnitude, .all, "All clients · 7 Days", "全部客户端 · 7 天"),
			(.composition, .all, "All clients · 7 Days", "全部客户端 · 7 天"),
			(.trust, .all, "Today", "今天"),
			(.rhythm, .all, "30 Days", "30 天"),
			(.trust, .codex, "Codex · Today", "Codex · 今天"),
			(.rhythm, .codex, "Codex · 30 Days", "Codex · 30 天"),
		]
		for language in ["en", "zh-Hans"] {
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))))
			for (kind, client, english, chinese) in cases {
				let entry = AgentDeckWidgetEntry(
					date: Date(timeIntervalSince1970: 42_000), outcome: .failed(.missing), kind: kind, client: client, period: .sevenDays
				)
				for family in [WidgetFamily.systemMedium, .systemLarge] {
					let header = WidgetHeaderPresentation(entry: entry, family: family, bundle: bundle)
					XCTAssertEqual(header.scope, language == "en" ? english : chinese, "\(kind) \(family)")
					XCTAssertNil(header.footerPeriod)
				}
			}
		}
	}

	func testReviewedAntigravityQuotaAndUsageCopy() throws {
		let expected = [
			("Selected clients", "已选客户端"),
			("Second client", "第二客户端"),
			("Quota owner unclear", "额度归属未确认"),
			("Sign-in link unverified", "登录关联未确认"),
			("Read time unknown", "读取时间未知"),
			("Partial data", "部分缺失"),
			("5-hour", "5 小时"),
			("7-day", "7 天"),
			("Oldest reading %@", "最旧读数 %@"),
			("Unknown client", "未知客户端"),
			("The saved client choice was not recognized", "已保存的客户端选择无法识别"),
			("An unrecognized saved client choice was skipped", "已保存的客户端选择无法识别，未采用"),
			("Not selected in Settings", "未在设置中选中"),
			("Not read", "未读取"),
			("Quota not observed yet", "尚未读到额度"),
			("Unavailable", "不可用"),
			("Discarded", "已失效"),
			("Not a subscription sign-in", "非订阅登录"),
			("Stale", "已过期"),
			("resetting now", "即将重置"),
			("now", "即将"),
			("Reset not reported", "重置时间未报告"),
			("Usage data unavailable for this client", "所选客户端的用量数据不可用"),
		]
		for language in ["en", "zh-Hans"] {
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))))
			for (english, chinese) in expected {
				XCTAssertEqual(WidgetCopy.text(english, bundle: bundle), language == "en" ? english : chinese)
			}
			let names = ["Codex", "Claude", "Antigravity"]
			XCTAssertEqual(QuotaWidgetClient.allCases.map { WidgetCopy.quotaClient($0.widgetClient, bundle: bundle) }, names)
			XCTAssertEqual(QuotaWidgetSecondaryClient.allCases.map { WidgetCopy.quotaClient($0.widgetClient, bundle: bundle) }, names)
		}
	}

}
