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

	func testSmallUsageHeadersPreserveKindClientAndPeriodInBothLanguages() throws {
		let cases: [(AgentDeckWidgetKind, String, String, String, String)] = [
			(.magnitude, "Usage", "量级", "7 days", "7 天"),
			(.composition, "Mix", "构成", "7 days", "7 天"),
			(.trust, "Trust", "可信度", "Today", "今天"),
			(.rhythm, "Rhythm", "节律", "30 days", "30 天"),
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
