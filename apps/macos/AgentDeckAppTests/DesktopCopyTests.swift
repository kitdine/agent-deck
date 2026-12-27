import XCTest
import AgentDeckShared
@testable import AgentDeck

final class DesktopCopyTests: XCTestCase {
	func testLocaleOverrideRemainsLiveAcrossLanguageChanges() throws {
		let previous = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previous { setenv("AGENTDECK_TEST_LOCALE", previous, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for language in ["en", "zh-Hans", "en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			XCTAssertEqual(DesktopLocale.override, language)
			XCTAssertEqual(DesktopLocale.current.identifier, language)
			XCTAssertEqual(t(DesktopCopy.refreshAction),
				try bundle(language).localizedString(forKey: DesktopCopy.refreshAction, value: nil, table: nil))
		}
		for unsupported in ["", "fr", "en_US"] {
			setenv("AGENTDECK_TEST_LOCALE", unsupported, 1)
			XCTAssertNil(DesktopLocale.override)
			XCTAssertEqual(DesktopLocale.bundle.bundleURL, Bundle.main.bundleURL)
		}
		unsetenv("AGENTDECK_TEST_LOCALE")
		XCTAssertNil(DesktopLocale.override)
		XCTAssertEqual(DesktopLocale.bundle.bundleURL, Bundle.main.bundleURL)
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		XCTAssertEqual(t(DesktopCopy.refreshAction), "Manual Refresh")
	}

	func testUsageRoundCopyGroupsExactIntegersInBothDisplayLanguages() throws {
		let previous = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previous { setenv("AGENTDECK_TEST_LOCALE", previous, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		for language in ["en", "zh-Hans"] {
			setenv("AGENTDECK_TEST_LOCALE", language, 1)
			let chinese = language == "zh-Hans"
			for (count, digits): (Int64, String) in [
				(1, "1"), (3, "3"), (1_234_567_890, "1,234,567,890"), (.max, "9,223,372,036,854,775,807"),
			] {
				let complete = try XCTUnwrap(DesktopCopy.UsageRoundNotice(malformed: count, hasSourceIssues: false))
				XCTAssertEqual(complete.scope, chinese ? "本轮用量扫描 · 所有客户端合计" : "This usage scan · All clients combined")
				let english = count == 1 ? "Skipped 1 malformed record" : "Skipped \(digits) malformed records"
				XCTAssertEqual(complete.result, chinese ? "跳过了 \(digits) 条格式损坏的记录" : english)
				XCTAssertNil(complete.detail)
				let partial = try XCTUnwrap(DesktopCopy.UsageRoundNotice(malformed: count, hasSourceIssues: true))
				XCTAssertEqual(partial.scope, complete.scope)
				XCTAssertEqual(partial.result, complete.result)
				XCTAssertEqual(partial.detail, chinese ? "部分来源未能读取，仅统计本轮已返回的记录。"
					: "Some sources couldn’t be read. Only reported counts are included.")
			}
			XCTAssertNil(DesktopCopy.UsageRoundNotice(malformed: 0, hasSourceIssues: true))
			XCTAssertNil(DesktopCopy.UsageRoundNotice(malformed: -1, hasSourceIssues: false))
		}
	}

	func testAntigravityManagedCommandReasonsKeepRecoveryAndBilingualNames() throws {
		let recoveries = [
			"antigravity": "agentdeck desktop quota-statusline enable --client antigravity --format json",
			"claude,antigravity": "agentdeck desktop quota-statusline enable --format json",
			"codex,antigravity": "agentdeck usage hook setup --client codex",
			"claude,codex,antigravity": "agentdeck usage hook setup --client all",
		]
		for (reason, recovery) in recoveries {
			let raw = try JSONSerialization.data(withJSONObject: [
				"name": "managed_command_owner", "status": "warning", "code": "managed_command_owner_mismatch",
				"reason": reason, "recovery_command": recovery,
			])
			let check = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: raw)
			XCTAssertEqual(check.reason, reason)
			XCTAssertEqual(check.recoveryCommand, recovery)
			let key = try XCTUnwrap(DesktopCopy.healthManagedClientKeys[reason])
			let en = try bundle("en").localizedString(forKey: key, value: "missing", table: nil)
			let zh = try bundle("zh-Hans").localizedString(forKey: key, value: "missing", table: nil)
			XCTAssertTrue(en.contains(reason == "antigravity" ? "status-line command" : "managed commands"), en)
			XCTAssertTrue(zh.contains(reason == "antigravity" ? "状态栏命令" : "管理命令"), zh)
		}
	}

	func testCalendarDayParsingPreservesLocalDatesAndTimestampFallbacks() throws {
		let previous = NSTimeZone.default
		defer { NSTimeZone.default = previous }
		for zone in ["UTC", "America/New_York", "Asia/Kathmandu", "Pacific/Apia", "UTC"] {
			NSTimeZone.default = try XCTUnwrap(TimeZone(identifier: zone))
			let legacyDayParser = DateFormatter()
			legacyDayParser.locale = Locale(identifier: "en_US_POSIX")
			legacyDayParser.dateFormat = "yyyy-MM-dd"
			for value in ["2024-02-29", "2026-03-08", "2026-11-01", "2011-12-30", "2026-02-30", "2026-2-9", "not-a-date", "2024-02-29"] {
				XCTAssertEqual(DesktopFormat.timestamp(value), legacyDayParser.date(from: value), "\(zone): \(value)")
			}
			for value in ["2026-10-19T08:00:00Z", "2026-10-19T08:00:00.123456789123Z", "2026-10-19T08:00:00+05:45"] {
				let expected = try XCTUnwrap(DesktopTimestamp.date(from: value))
				XCTAssertEqual(DesktopFormat.timestamp(value), expected)
			}
		}
	}

	func testCalendarDayParserSupportsConcurrentReaders() {
		let legacy = DateFormatter()
		legacy.locale = Locale(identifier: "en_US_POSIX")
		legacy.dateFormat = "yyyy-MM-dd"
		let expected = ["2024-02-29", "2026-03-08", "2026-11-01", "2026-02-30", "2026-2-9"]
			.map { ($0, legacy.date(from: $0)) }
		DispatchQueue.concurrentPerform(iterations: 64) { index in
			let (input, date) = expected[index % expected.count]
			XCTAssertEqual(DesktopFormat.timestamp(input), date, input)
		}
	}

	func testSchemaCopyResolvesVersionPairsAndDroppedCount() throws {
		for language in ["en", "zh-Hans"] {
			let localized = try bundle(language)
			let cause = localized.localizedString(forKey: DesktopCopy.schemaSignalCause, value: nil, table: nil)
			let text = String(format: cause, locale: Locale(identifier: language), arguments: [Int64(99), Int64(23)])
			XCTAssertTrue(text.contains("99"))
			XCTAssertTrue(text.contains("23"))
			XCTAssertFalse(text.contains("%"))
			let recovery = localized.localizedString(forKey: DesktopCopy.schemaSignalRecovery, value: nil, table: nil)
			XCTAssertEqual(recovery, language == "en" ? "Upgrade AgentDeck to open this database" : "升级 AgentDeck 后才能打开该数据库")
		}
	}

	private func bundle(_ identifier: String) throws -> Bundle {
		let path = try XCTUnwrap(
			Bundle.main.path(forResource: identifier, ofType: "lproj"),
			"the app bundle must ship a \(identifier) localization"
		)
		return try XCTUnwrap(Bundle(path: path))
	}

	func testEveryKeyResolvesInBothShippedLanguages() throws {
		for identifier in ["en", "zh-Hans"] {
			let localized = try bundle(identifier)
			for key in DesktopCopy.allKeys {
				let value = localized.localizedString(forKey: key, value: "\u{0}missing", table: nil)
				XCTAssertNotEqual(value, "\u{0}missing", "\(identifier) is missing a translation for \(key)")
				if identifier == "zh-Hans" {
					XCTAssertFalse(value.isEmpty, "\(identifier) has an empty translation for \(key)")
				}
			}
		}
	}

	func testTheInventoryHasNoDuplicateKeys() {
		XCTAssertEqual(Set(DesktopCopy.allKeys).count, DesktopCopy.allKeys.count)
	}

	func testHealthRecoveryCopyAndPrerequisitesShipInBothLanguages() throws {
		XCTAssertEqual(DesktopCopy.healthPrerequisiteKeys.count, 7)
		XCTAssertEqual(Set(DesktopCopy.healthPrerequisiteKeys.keys), Set(DesktopCopy.healthPrerequisiteReasons.keys))
		for language in ["en", "zh-Hans"] {
			let localized = try bundle(language)
			let keys = [
				DesktopCopy.healthCopySync, DesktopCopy.healthCopyDiagnostic, DesktopCopy.healthCopySafety,
				DesktopCopy.healthCopied, DesktopCopy.healthEffectStale, DesktopCopy.healthEffectIncomplete,
				DesktopCopy.healthUnknownCheck, DesktopCopy.healthAffectedCount,
			] + Array(DesktopCopy.healthCheckNameKeys.values) + Array(DesktopCopy.healthReasonKeys.values) + Array(DesktopCopy.healthPrerequisiteKeys.values)
				+ [DesktopCopy.healthSourceLocation, DesktopCopy.healthSourceReason]
				+ Array(DesktopCopy.healthSourceLocationKeys.values) + Array(DesktopCopy.healthSourceReasonKeys.values)
			for key in keys {
				let value = localized.localizedString(forKey: key, value: "missing", table: nil)
				XCTAssertNotEqual(value, "missing", "\(language): \(key)")
				XCTAssertFalse(value.isEmpty)
			}
			for key in DesktopCopy.healthPrerequisiteKeys.values {
				let value = localized.localizedString(forKey: key, value: nil, table: nil)
				XCTAssertFalse(value.hasPrefix("rm "))
				XCTAssertFalse(value.contains(" rm -"))
			}
			XCTAssertTrue(localized.localizedString(forKey: DesktopCopy.healthEffectIncomplete, value: nil, table: nil).contains(language == "en" ? "not rolled back" : "没有回滚"))
		}
	}

	func testAutomaticUpdateCopyMatchesReviewedEventDrivenWording() throws {
		let expected: [String: [String: String]] = [
			"en": [
				DesktopCopy.settingsAutomaticUpdate: "Automatically update local data",
				DesktopCopy.settingsAutomaticUpdateNote: "Update when logs change, without an interval. Manual updates remain available when off; OTel is controlled separately.",
			],
			"zh-Hans": [
				DesktopCopy.settingsAutomaticUpdate: "自动更新本地数据",
				DesktopCopy.settingsAutomaticUpdateNote: "日志变化时更新，无需设置周期。关闭后仍可手动更新；OTel 采集单独控制。",
			],
		]
		for (language, values) in expected {
			let localized = try bundle(language)
			for (key, value) in values {
				XCTAssertEqual(localized.localizedString(forKey: key, value: nil, table: nil), value)
			}
		}
	}

	/// The scope control's explanation and its accessibility hint read this one
	/// key: what the scope filters, and that usage and cost are never filtered.
	func testSessionScopeNoteSaysWhatIsFilteredInBothLanguages() throws {
		let expected = [
			"en": "Filters sessions and work signals only. Usage and cost always include every session.",
			"zh-Hans": "只筛选会话与工作信号，用量和费用始终含全部会话",
		]
		for (language, value) in expected {
			XCTAssertEqual(try bundle(language).localizedString(forKey: DesktopCopy.sessionScopeNote, value: nil, table: nil), value, language)
		}
	}

	func testRefreshPresentationCopyMatchesReviewedEnglishAndChinese() throws {
		let expected: [String: [String: String]] = [
			"en": [
				DesktopCopy.refreshAction: "Manual Refresh",
				DesktopCopy.keyboardRefreshAction: "Refresh",
				DesktopCopy.manualRefreshHelp: "Manual Refresh. ⌘R reads Antigravity locally.",
				DesktopCopy.refreshingAction: "Refreshing…",
				DesktopCopy.updatedAction: "Updated",
				DesktopCopy.refreshFailedAction: "Refresh failed. Retry",
				DesktopCopy.refreshFailedShowingPrevious: "Refresh failed · showing previous data",
				DesktopCopy.firstRefreshFailed: "First refresh failed · no data is available yet",
				DesktopCopy.firstRefreshEmpty: "No data available yet",
				DesktopCopy.stateBusyShowingPrevious: "AgentDeck data is in use · showing previous data",
				DesktopCopy.stateBusyNoData: "AgentDeck data is in use · no data is available yet",
				DesktopCopy.stateBusyDetail: "Another AgentDeck program is upgrading or using AgentDeck data. Try again shortly.",
				DesktopCopy.widgetPublicationFailed: "Menu-bar data is current · Widgets may be out of date",
			],
			"zh-Hans": [
				DesktopCopy.refreshAction: "手动刷新",
				DesktopCopy.keyboardRefreshAction: "刷新",
				DesktopCopy.manualRefreshHelp: "手动刷新。⌘R 仅读取 Antigravity 本地状态。",
				DesktopCopy.refreshingAction: "刷新中…",
				DesktopCopy.updatedAction: "已更新",
				DesktopCopy.refreshFailedAction: "刷新失败。重试",
				DesktopCopy.refreshFailedShowingPrevious: "刷新失败 · 正在显示上次数据",
				DesktopCopy.firstRefreshFailed: "首次刷新失败 · 还没有可显示的数据",
				DesktopCopy.firstRefreshEmpty: "还没有可显示的数据",
				DesktopCopy.stateBusyShowingPrevious: "AgentDeck 数据正在使用中 · 正在显示上次数据",
				DesktopCopy.stateBusyNoData: "AgentDeck 数据正在使用中 · 还没有可显示的数据",
				DesktopCopy.stateBusyDetail: "另一个 AgentDeck 程序正在升级或使用数据，请稍后重试。",
				DesktopCopy.widgetPublicationFailed: "菜单栏数据已更新 · 小组件可能仍是旧数据",
			],
		]
		for (language, values) in expected {
			let localized = try bundle(language)
			for (key, value) in values {
				XCTAssertEqual(localized.localizedString(forKey: key, value: nil, table: nil), value)
			}
		}
	}

	func testAntigravityQuotaCopyExplainsScheduledAndManualEligibility() throws {
		let expected: [String: [String: String]] = [
			"en": [
				DesktopCopy.settingsQuotaIntervalHint: "A manual refresh reads quota with the snapshot. When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is read with the official agy usage command at this interval, skipped when a recent reading exists. Otherwise the background only checks local state and status-line readings. Manual Refresh also requires reading on, Antigravity selected, an eligible route, and a supported version and response format.",
				DesktopCopy.quotaAntigravityManualHint: "The status line can supply readings during use. When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is queried at the read interval unless a recent reading exists. Manual Refresh also requires an eligible route and a supported version and response format.",
			],
			"zh-Hans": [
				DesktopCopy.settingsQuotaIntervalHint: "手动刷新时随快照一起读取。读取开启、已选 Antigravity、路由适用，且 agy 1.5.22 及以上的响应格式已受支持时，按此间隔用官方 agy usage 读取额度，已有较新的读数时跳过。其他情况下后台只检查本地状态和状态栏读数。手动刷新同样需要读取开启、已选、路由适用，以及受支持的版本和响应格式。",
				DesktopCopy.quotaAntigravityManualHint: "状态栏可在使用时提供读数。读取开启、已选 Antigravity、路由适用，且 agy 1.5.22 及以上的响应格式已受支持时，按读取间隔查询额度，已有较新的读数时跳过。「手动刷新」同样需要路由适用，以及受支持的版本和响应格式。",
			],
		]
		for (language, values) in expected {
			let localized = try bundle(language)
			for (key, value) in values {
				XCTAssertEqual(localized.localizedString(forKey: key, value: nil, table: nil), value)
			}
		}
	}

	func testAppUpdateMenuCopyMatchesReviewedEnglishAndChinese() throws {
		let expected: [String: [String: String]] = [
			"en": [
				DesktopCopy.menuCheckForUpdates: "Check for Updates…",
				DesktopCopy.menuUpdateAvailable: "Update Available…",
				DesktopCopy.settingsAppUpdates: "App Updates",
				DesktopCopy.settingsCheckAutomatically: "Automatically check for updates",
				DesktopCopy.settingsCheckAutomaticallyNote: "Checks GitHub for a new release once a day. Requests contain no usage or account data.",
				DesktopCopy.settingsInstallAutomatically: "Automatically download and install",
				DesktopCopy.settingsInstallAutomaticallyNote: "Downloads new versions and installs them when AgentDeck quits.",
				DesktopCopy.settingsAppVersion: "Version %@",
				DesktopCopy.settingsLastChecked: "Last checked: %@",
				DesktopCopy.settingsNotChecked: "Not checked yet",
			],
			"zh-Hans": [
				DesktopCopy.menuCheckForUpdates: "检查更新…",
				DesktopCopy.menuUpdateAvailable: "有可用更新…",
				DesktopCopy.settingsAppUpdates: "应用更新",
				DesktopCopy.settingsCheckAutomatically: "自动检查更新",
				DesktopCopy.settingsCheckAutomaticallyNote: "每天向 GitHub 检查一次新的正式版。请求不含本机用量或账号数据。",
				DesktopCopy.settingsInstallAutomatically: "自动下载并安装",
				DesktopCopy.settingsInstallAutomaticallyNote: "下载新版本，在退出 AgentDeck 时安装。",
				DesktopCopy.settingsAppVersion: "当前版本 %@",
				DesktopCopy.settingsLastChecked: "上次检查：%@",
				DesktopCopy.settingsNotChecked: "尚未检查",
			],
		]
		for (language, values) in expected {
			let localized = try bundle(language)
			for (key, value) in values {
				XCTAssertEqual(localized.localizedString(forKey: key, value: nil, table: nil), value)
			}
		}
	}

	/// Only the approved T6 app-update keys may offer an update check; every
	/// other shipped string remains forbidden from advertising one.
	/// "Updated <relative>" is freshness, not an update check, which is why the
	/// assertion names phrases rather than the word.
	func testNoStringOffersAnUpdateCheck() throws {
		let allowedUpdateKeys: Set<String> = [
			DesktopCopy.menuCheckForUpdates,
			DesktopCopy.menuUpdateAvailable,
			DesktopCopy.settingsAppUpdates,
			DesktopCopy.settingsCheckAutomatically,
			DesktopCopy.settingsCheckAutomaticallyNote,
			DesktopCopy.settingsInstallAutomatically,
			DesktopCopy.settingsInstallAutomaticallyNote,
			DesktopCopy.settingsAppVersion,
			DesktopCopy.settingsLastChecked,
			DesktopCopy.settingsNotChecked,
		]
		XCTAssertTrue(allowedUpdateKeys.isSubset(of: Set(DesktopCopy.allKeys)))
		let forbidden = [
			"check for update", "checking for update", "latest version",
			"new version", "release page", "download page",
			"检查更新", "更新检查", "新版本", "最新版本", "下载页",
		]
		for identifier in ["en", "zh-Hans"] {
			let localized = try bundle(identifier)
			for key in DesktopCopy.allKeys where !allowedUpdateKeys.contains(key) {
				let value = localized.localizedString(forKey: key, value: key, table: nil).lowercased()
				for phrase in forbidden {
					XCTAssertFalse(value.contains(phrase), "\(key) offers an update check in \(identifier)")
				}
			}
		}
	}
}

extension DesktopCopyTests {
	func testPricingMappingHoverLocalizesInstantsCountsScopesAndTheGroupLimit() throws {
		let previous = ProcessInfo.processInfo.environment["AGENTDECK_TEST_LOCALE"]
		defer {
			if let previous { setenv("AGENTDECK_TEST_LOCALE", previous, 1) }
			else { unsetenv("AGENTDECK_TEST_LOCALE") }
		}
		let rows: [[String: Any]] = [
			["evidence_class": "scoped_vendor_identity", "resolved_model": "late-model", "rule_id": "later",
			 "effective_from": "2027-01-02T09:00:00Z", "scope": ["endpoint": "official", "include_channels": ["personal_subscription", "api_key"]],
			 "from_date": "2027-01-02", "until_date": "2027-01-08", "calls": 2, "priced_calls": 1, "rate_missing_calls": 1],
			["evidence_class": "response_fact", "resolved_model": "z-other",
			 "calls": 1, "priced_calls": 1, "rate_missing_calls": 0],
			["evidence_class": "response_fact", "resolved_model": "missing-rate",
			 "calls": 1, "priced_calls": 0, "rate_missing_calls": 1],
			["evidence_class": "scoped_vendor_identity", "resolved_model": "gpt-5.4", "rule_id": "earlier",
			 "effective_from": "2027-01-02T10:00:00+10:00", "scope": ["endpoint": "official", "include_channels": ["api_key"]],
			 "from_date": "2026-12-28", "until_date": "2027-01-02", "calls": 1, "priced_calls": 1, "rate_missing_calls": 0],
		]
		let groups = try JSONDecoder().decode([DesktopPricingMappingV1].self, from: JSONSerialization.data(withJSONObject: rows))
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2027-01-02T12:00:00Z"))
		setenv("AGENTDECK_TEST_LOCALE", "en", 1)
		XCTAssertEqual(PricingMappingHoverCopy.lines(groups, now: now), [
			"1 call priced as gpt-5.4",
			"Basis: vendor-confirmed model on the official API key route, Dec 28, 2026 – Jan 2, 2027",
			"2 calls confirmed as late-model: 1 priced, 1 without a catalog price",
			"Basis: vendor-confirmed model on the official API key, personal subscription routes, Jan 2 – Jan 8",
			"1 call confirmed as missing-rate, which has no catalog price",
			"Basis: the model each response reported, for those responses only",
			"1 more mapping",
		])
		setenv("AGENTDECK_TEST_LOCALE", "zh-Hans", 1)
		XCTAssertEqual(PricingMappingHoverCopy.lines(groups, now: now), [
			"1 次按 gpt-5.4 计价",
			"依据：厂商确认 2026年12月28日–2027年1月2日 官方 API key 路由的实际模型",
			"2 次确认为 late-model：1 次已计价，1 次目录中没有它的价格",
			"依据：厂商确认 1月2日–1月8日 官方 API key、个人订阅路由的实际模型",
			"1 次确认为 missing-rate，目录中没有它的价格",
			"依据：响应自身记录的实际模型，只作用于这些响应",
			"另有 1 段映射",
		])
	}
}

extension DesktopCopyTests {
	/// Singular constant, plural constant, and the raw English singular.
	private static var countCopy: [(name: String, one: String, other: String, english: String)] {
		[
			("heroCall", DesktopCopy.heroCallOne, DesktopCopy.heroCalls, "call"),
			("heroSession", DesktopCopy.heroSessionOne, DesktopCopy.heroSessions, "session"),
			("heroProject", DesktopCopy.heroProjectOne, DesktopCopy.heroProjects, "project"),
			("listHintCall", DesktopCopy.listHintCallOne, DesktopCopy.listHintCalls, "%@ call"),
			("trendCall", DesktopCopy.trendCallOne, DesktopCopy.trendCalls, "%lld call"),
			("healthPassed", DesktopCopy.healthPassedOne, DesktopCopy.healthPassed, "%lld check passed"),
			("rhythmDay", DesktopCopy.rhythmDayOne, DesktopCopy.rhythmDays, "%lld day"),
			("sessionsMoreProject", DesktopCopy.sessionsMoreProjectOne, DesktopCopy.sessionsMoreProjects, "%lld more project"),
			("moneyPartial", DesktopCopy.moneyPartialOne, DesktopCopy.moneyPartial, "%lld call is not in this amount"),
			("originOverridesSummaryCount", DesktopCopy.originOverridesSummaryCountOne, DesktopCopy.originOverridesSummaryCount,
				"%lld session classified manually"),
			("sessionScopeMissingDuration", DesktopCopy.sessionScopeMissingDurationOne, DesktopCopy.sessionScopeMissingDuration,
				"%lld session has no recorded duration and is not counted"),
			("sessionScopeUnknownIncluded", DesktopCopy.sessionScopeUnknownIncludedOne, DesktopCopy.sessionScopeUnknownIncluded,
				"%lld session with unconfirmed origin stays in Work"),
			("originCodexRecord", DesktopCopy.originCodexRecord, DesktopCopy.originCodexRecords, "%lld background session record"),
			("sessionScopeAnnouncement", DesktopCopy.sessionScopeAnnouncementOne, DesktopCopy.sessionScopeAnnouncement, "%1$@ · %2$lld session"),
			("schemaSignalHookDropped", DesktopCopy.schemaSignalHookDroppedOne, DesktopCopy.schemaSignalHookDropped,
				"%1$lld Hook delivery was dropped while this AgentDeck could not open its database"),
			("switchChooseTarget", DesktopCopy.switchChooseTargetOne, DesktopCopy.switchChooseTarget, "%lld target"),
			("sessionsToolCall", DesktopCopy.sessionsToolCall, DesktopCopy.sessionsToolCalls, "Tool call"),
			("sessionsProjectCount", DesktopCopy.sessionsProjectCountOne, DesktopCopy.sessionsProjectCount, "%lld session"),
		]
	}

	func testPickerUnavailableCopySurvivesRemovalOfProviderSummary() throws {
		for (language, expected) in [("en", "Provider unavailable"), ("zh-Hans", "服务商不可用")] {
			let localized = try bundle(language)
			XCTAssertEqual(localized.localizedString(forKey: DesktopCopy.pickerProviderUnavailable, value: nil, table: nil), expected)
			for key in ["Providers", "Unavailable · app is older", "Switch in progress"] {
				XCTAssertEqual(localized.localizedString(forKey: key, value: "missing", table: nil), "missing")
			}
		}
	}

	func testEnglishCountCopyHasASingularFormAndChineseReadsTheSame() throws {
		let english = try bundle("en")
		let chinese = try bundle("zh-Hans")
		for copy in Self.countCopy {
			XCTAssertEqual(english.localizedString(forKey: copy.one, value: nil, table: nil), copy.english, copy.name)
			XCTAssertNotEqual(english.localizedString(forKey: copy.other, value: nil, table: nil), copy.english, copy.name)
			XCTAssertEqual(chinese.localizedString(forKey: copy.one, value: nil, table: nil),
				chinese.localizedString(forKey: copy.other, value: nil, table: nil), "\(copy.name): Chinese does not change")
		}
	}

	/// Every place that shows one of these counts has to choose the singular. The
	/// sites are read from the App's own sources so that a new or changed one
	/// cannot pass with only the plural.
	func testEveryCountSiteChoosesTheSingularForOne() throws {
		let app = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.appendingPathComponent("AgentDeckApp")
		let sources = try FileManager.default.contentsOfDirectory(at: app, includingPropertiesForKeys: nil)
			.filter { $0.pathExtension == "swift" && $0.lastPathComponent != "DesktopCopy.swift" }
		let lines = try sources.flatMap { file in
			try String(contentsOf: file, encoding: .utf8).split(separator: "\n").map { (file.lastPathComponent, String($0)) }
		}
		// A column heading over a number.
		let exempt = [
			("MenuBarViewModel.swift", "label: t(DesktopCopy.heroCalls)"),
		]
		for copy in Self.countCopy {
			let plural = try NSRegularExpression(pattern: "DesktopCopy\\.\(copy.name)s?(?![A-Za-z])")
			let oneName = ["originCodexRecord", "sessionsToolCall"].contains(copy.name) ? copy.name : "\(copy.name)One"
			var sites = 0
			for (file, line) in lines {
				// The plural constant's own name: the singular carries a suffix.
				let range = NSRange(line.startIndex..., in: line)
				let names = plural.matches(in: line, range: range).compactMap { Range($0.range, in: line).map { String(line[$0]) } }
					.filter { $0 != "DesktopCopy.\(oneName)" }
				guard !names.isEmpty, !exempt.contains(where: { $0.0 == file && line.contains($0.1) }) else { continue }
				sites += 1
				XCTAssertTrue(line.contains("DesktopCopy.\(oneName) : DesktopCopy.") || line.contains("(DesktopCopy.\(oneName), DesktopCopy."),
					"\(file): \(line.trimmingCharacters(in: .whitespaces))")
			}
			XCTAssertGreaterThan(sites, 0, "\(copy.name): no site found, so this guard is not watching it")
		}
	}
}
