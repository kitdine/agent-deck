import Foundation
import XCTest
import WidgetKit

final class WidgetTimelineTests: XCTestCase {
	func testLargeCodexPlanFallbackAndScopedAssociation() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		let plans: [(Any?, String?)] = [
			(nil, "prolite"), (NSNull(), nil), (["state": "known", "short_name": "Pro 100"], "Pro 100"),
			(["state": "raw_only", "short_name": "future plan"], "future plan"), (["state": "known"], nil),
			(["state": "known", "short_name": NSNull()], nil), (["state": "future", "short_name": "hidden"], nil),
		]
		for (plan, expected) in plans {
			let snapshot = try identityWidgetFixture { clients in
				for i in clients.indices { clients[i]["plan_display"] = plan }
			}
			let entry = AgentDeckWidgetEntry(date: now, outcome: .loaded(snapshot), kind: .quota, client: .codex, period: .today)
			let model = WidgetSurfaceModel(entry: entry, now: now)
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				for client in model.presentedQuotaClients(family: family) {
					XCTAssertEqual(model.quotaPlan(client, family: family)?.name, family == .systemLarge && (client.client == .codex || plan is [String: Any]) ? expected : nil)
				}
			}
		}

		let associations: [Any?] = [nil, NSNull(), "unconfirmed", "future", "confirmed"]
		for value in associations {
			let snapshot = try identityWidgetFixture { clients in
				for i in clients.indices {
					var id = clients[i]["identity"] as! [String: Any]
					id["quota_association"] = value
					clients[i]["identity"] = id
				}
			}
			let entry = AgentDeckWidgetEntry(date: now, outcome: .loaded(snapshot), kind: .quota, client: .codex, period: .today)
			let model = WidgetSurfaceModel(entry: entry, now: now)
			for client in model.presentedQuotaClients(family: .systemLarge) {
				let login = try XCTUnwrap(model.quotaLogin(client, family: .systemLarge))
				// claude-local-quota A13: Claude follows its own tri-state value;
				// an absent, null or unknown (stored as null) value adds no suffix.
				let unconfirmed = client.client == .codex
					? value as? String != "confirmed"
					: value as? String == "unconfirmed"
				XCTAssertEqual(login.associationUnconfirmed, unconfirmed)
			}
		}
	}

	func testSpokenMailboxNormalizesWhitespaceInBothLanguages() throws {
		// Deliberately vary whitespace at the formatting boundary so trimming
		// just the ends would leave the repeated interior spaces audible.
		for (language, prefix, hidden, hint) in [
			("en", "Signed in ", "partly hidden", "quota unconfirmed"),
			("zh-Hans", "当前登录 ", "部分隐藏", "与额度关联未确认")
		] {
			let path = try XCTUnwrap(Bundle(for: Self.self).path(forResource: language, ofType: "lproj"))
			let bundle = try XCTUnwrap(Bundle(path: path))
			XCTAssertEqual(WidgetCopy.text("quota unconfirmed", bundle: bundle), hint)
			for unconfirmed in [false, true] {
				let login = WidgetSurfaceModel.Login(email: "  a \t***  e@example.test\n", expires: .distantFuture,
					associationUnconfirmed: unconfirmed)
				let label = prefix + "a " + hidden + " e@example.test"
				XCTAssertEqual(WidgetCopy.spokenLogin(login, bundle: bundle), label + (unconfirmed ? ", " + hint : ""))
			}
		}
	}

	func testLoginExpiresFromTheSameSnapshotAtEachVisibleLargeDeadline() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		for seconds in [-1, 0, 30, 60, 180, 181] {
			let snapshot = try identityWidgetFixture { clients in
				var identity = clients[1]["identity"] as! [String: String]
				identity["current_until"] = ISO8601DateFormatter().string(from: now.addingTimeInterval(Double(seconds)))
				clients[1]["identity"] = identity
			}
			let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let entries = provider.timeline(configuration: quotaIntent(.claude, .codex), family: family).entries
				var expected: Set<Int> = [0]
				if family == .systemLarge {
					expected.insert(30)
					if seconds > 0 { expected.insert(seconds) }
				}
				XCTAssertEqual(entries.map { Int($0.date.timeIntervalSince(now)) }, expected.sorted())
				for entry in entries {
					let model = WidgetSurfaceModel(entry: entry, now: now)
					for client in model.presentedQuotaClients(family: family) {
						let deadline = now.addingTimeInterval(Double(client.client == .claude ? seconds : 30))
						XCTAssertEqual(model.quotaLogin(client, family: family) != nil, family == .systemLarge && entry.date < deadline)
					}
				}
			}
		}
	}

	func testInvalidOrHistoricalLoginKeepsQuotaWithoutAnExpiryEntry() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		let invalid: [[String: String]?] = [nil, [:], ["state": "future"], ["freshness": "future"],
			["freshness": "last_read"], ["state": "signed_out"], ["state": "non_subscription"],
			["email_masked": "full-address@example.test"], ["current_until": "2026-08-13"],
			["current_until": "not-a-date"]]
		for change in invalid {
			let snapshot = try identityWidgetFixture { clients in
				for i in clients.indices {
					if let change, !change.isEmpty, var identity = clients[i]["identity"] as? [String: String] {
						identity.merge(change) { _, new in new }
						clients[i]["identity"] = identity
					} else if change == nil {
						clients[i].removeValue(forKey: "identity")
					} else { clients[i]["identity"] = NSNull() }
				}
			}
			let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
			let timeline = provider.timeline(family: .systemLarge)
			XCTAssertEqual(timeline.entries.count, 1)
			let model = WidgetSurfaceModel(entry: try XCTUnwrap(timeline.entries.first), now: now)
			let clients = model.presentedQuotaClients(family: .systemLarge)
			XCTAssertEqual(clients.count, 2)
			for client in clients {
				XCTAssertFalse(model.quotaWindows(for: client, family: .systemLarge).isEmpty)
				XCTAssertNil(model.quotaLogin(client, family: .systemLarge))
			}
		}
	}

	func testContextInvalidationKeepsSelectionAndHealthyPeerAndClearsOnRecovery() throws {
		let bundles = try quotaCopyBundles()
		let cases: [(wire: String, reason: DesktopQuotaContextV1.Reason, en: String, zh: String)] = [
			("context_changed", .contextChanged, "Sign-in changed", "登录已变化"),
			("identity_key_reset", .identityKeyReset, "Prior quota unlinked", "旧额度无法关联"),
			("signed_out", .signedOut, "Not signed in to a subscription", "未登录订阅账号"),
			("non_subscription", .nonSubscription, "Not a subscription sign-in", "非订阅登录"),
			("future_invalidation", .unrecognized, "Data unavailable", "数据不可用"),
		]
		for sample in cases {
			let copy = [(bundles.en, "Discarded", sample.en), (bundles.zh, "已失效", sample.zh)]
			for invalid in [["codex"], ["claude"], ["codex", "claude"], []] {
				let snapshot = try identityWidgetFixture { clients in
					for i in clients.indices where invalid.contains(clients[i]["client"] as! String) {
						// A mismatched invalidation record must not expose its old windows or login.
						clients[i]["quota_context"] = ["reason": sample.wire]
					}
				}
				let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
				let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
				for (primary, secondary) in [(QuotaWidgetClient.claude, QuotaWidgetSecondaryClient.codex), (.codex, .claude)] {
					let entry = provider.entry(configuration: quotaIntent(primary, secondary))
					let model = WidgetSurfaceModel(entry: entry, now: entry.date)
					for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
						let context = "\(sample.wire), primary \(primary.rawValue), \(family), invalid \(invalid)"
						let wanted = family == .systemLarge ? [primary.rawValue, secondary.rawValue] : [primary.rawValue]
						let slots = model.presentedQuotaClients(family: family)
						XCTAssertEqual(slots.map(\.id), wanted, context)
						for slot in slots {
							if invalid.contains(slot.id) {
								let status = try XCTUnwrap(slot.status, context)
								XCTAssertEqual(status, .discarded(sample.reason), context)
								let detail = try XCTUnwrap(status.detailKey, context)
								for (bundle, title, reason) in copy {
									XCTAssertEqual(WidgetCopy.text(status.titleKey, bundle: bundle), title, context)
									XCTAssertEqual(WidgetCopy.text(detail, bundle: bundle), reason, context)
								}
								XCTAssertTrue(slot.windows.isEmpty, context)
								XCTAssertNil(model.quotaLogin(slot, family: family), context)
							} else {
								XCTAssertNil(slot.status, context)
								XCTAssertFalse(slot.windows.isEmpty, context)
							}
						}
						let hasHealthySlot = wanted.contains { !invalid.contains($0) }
						XCTAssertEqual(model.quotaFooterObservedAt(family: family) != nil, hasHealthySlot, context)
						if hasHealthySlot {
							XCTAssertNil(model.quotaFooterStatus(family: family), context)
						} else {
							let footer = try XCTUnwrap(model.quotaFooterStatus(family: family), context)
							for (bundle, _, reason) in copy {
								let fixedText = WidgetCopy.text(footer.detailKey ?? footer.titleKey, bundle: bundle)
								let presentation = WidgetFooterPresentation(
									qualifiers: model.qualifiers(family: family), relativeTime: nil,
									unavailableText: fixedText, bundle: bundle
								)
								XCTAssertEqual(presentation.updateText, reason, context)
							}
						}
					}
				}
			}
		}
	}

	private func quotaCopyBundles() throws -> (en: Bundle, zh: Bundle) {
		let resources = WidgetCopy.resourceBundle
		let en = try XCTUnwrap(resources.path(forResource: "en", ofType: "lproj"))
		let zh = try XCTUnwrap(resources.path(forResource: "zh-Hans", ofType: "lproj"))
		return (try XCTUnwrap(Bundle(path: en)), try XCTUnwrap(Bundle(path: zh)))
	}

	func testPlaceholderContainsNoSnapshotOrRealValue() {
		let loader = WidgetSnapshotLoader(readSnapshot: { fatalError("placeholder must not read") })
		let entry = loader.entry(kind: .magnitude, client: .all, period: .today, now: Date(), placeholder: true)

		XCTAssertNil(entry.snapshot)
		XCTAssertEqual(entry.outcome, .placeholder)
		XCTAssertEqual(WidgetSurfaceModel(entry: entry, now: entry.date).surface, .placeholder)
	}

	func testRefreshAfterClampsToThreeAndFiveMinutesWithFourMinuteDefault() {
		let now = Date(timeIntervalSince1970: 10_000)
		let below = ISO8601DateFormatter().string(from: now.addingTimeInterval(60))
		let above = ISO8601DateFormatter().string(from: now.addingTimeInterval(2 * 60 * 60))
		let past = ISO8601DateFormatter().string(from: now.addingTimeInterval(-60))

		XCTAssertEqual(WidgetTimelinePolicy.refreshDate(suggestedAt: below, now: now), now.addingTimeInterval(3 * 60))
		XCTAssertEqual(WidgetTimelinePolicy.refreshDate(suggestedAt: past, now: now), now.addingTimeInterval(3 * 60))
		XCTAssertEqual(WidgetTimelinePolicy.refreshDate(suggestedAt: above, now: now), now.addingTimeInterval(5 * 60))
		XCTAssertEqual(WidgetTimelinePolicy.refreshDate(suggestedAt: nil, now: now), now.addingTimeInterval(4 * 60))
		XCTAssertEqual(WidgetTimelinePolicy.refreshDate(suggestedAt: "malformed", now: now), now.addingTimeInterval(4 * 60))
	}

	func testUnsupportedOrMalformedReadRendersUnavailable() {
		let loader = WidgetSnapshotLoader(readSnapshot: {
			throw WidgetLoadFailure.unsupportedSchemaVersion(found: 2)
		})
		let entry = loader.entry(kind: .trust, client: .all, period: .today, now: Date())

		XCTAssertEqual(entry.outcome, .failed(.unsupportedSchemaVersion(found: 2)))
		XCTAssertEqual(WidgetSurfaceModel(entry: entry, now: entry.date).surface, .unavailable)
	}

	func testTypedReaderOutcomesCoverContainerMissingUnsafeOversizedDecodeAndVersion() throws {
		let container = WidgetSnapshotLoader(reader: nil).entry(
			kind: .magnitude, client: .all, period: .today, now: Date()
		)
		XCTAssertEqual(container.outcome, .failed(.containerUnavailable))

		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		let reader = WidgetSnapshotReader(directoryURL: directory)
		XCTAssertThrowsError(try reader.read()) { XCTAssertEqual($0 as? WidgetLoadFailure, .missing) }

		let snapshotURL = directory.appendingPathComponent(WidgetSnapshotReader.fileName)
		try Data("not-json".utf8).write(to: snapshotURL)
		XCTAssertThrowsError(try reader.read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unreadable(category: .decode))
		}

		let unsupportedHeader = Data("{\"schema_version\":2}".utf8)
		try unsupportedHeader.write(to: snapshotURL)
		XCTAssertThrowsError(try reader.read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unsupportedSchemaVersion(found: 2))
		}

		var exactLimit = unsupportedHeader
		exactLimit.append(Data(repeating: UInt8(ascii: " "), count: AppGroupSnapshotBytes.maximumBytes - exactLimit.count))
		try exactLimit.write(to: snapshotURL)
		XCTAssertThrowsError(try reader.read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unsupportedSchemaVersion(found: 2), "exactly N bytes must reach schema decoding")
		}

		try Data(repeating: 0, count: AppGroupSnapshotBytes.maximumBytes + 1).write(to: snapshotURL)
		XCTAssertThrowsError(try reader.read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unreadable(category: .oversized))
		}

		try FileManager.default.removeItem(at: snapshotURL)
		let target = directory.appendingPathComponent("target")
		try Data("safe".utf8).write(to: target)
		try FileManager.default.createSymbolicLink(at: snapshotURL, withDestinationURL: target)
		XCTAssertThrowsError(try reader.read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unreadable(category: .unsafeFile))
		}
	}

	func testAllProviderFamiliesUseInjectedInvocationTime() {
		let invocation = Date(timeIntervalSince1970: 42_000)
		let loader = WidgetSnapshotLoader(loadOutcome: { .failed(.missing) })
		let clientPeriod = ClientPeriodTimelineProvider(kind: .magnitude, loader: loader, now: { invocation })
		let client = ClientTimelineProvider(kind: .trust, loader: loader, now: { invocation })
		let quota = QuotaTimelineProvider(loader: loader, now: { invocation })

		XCTAssertEqual(clientPeriod.entry(client: .all, period: .sevenDays).date, invocation)
		XCTAssertEqual(client.entry(client: .claude).date, invocation)
		XCTAssertEqual(quota.entry().date, invocation)
	}

	func testFailurePresentationUsesReviewedCopyKeys() {
		XCTAssertEqual(WidgetLoadFailure.missing.presentation, .init(titleKey: "No Widget data yet", footerKey: "Open AgentDeck to refresh"))
		XCTAssertEqual(WidgetLoadFailure.containerUnavailable.presentation, .init(titleKey: "Widget storage unavailable", footerKey: "Open AgentDeck to retry"))
		XCTAssertEqual(WidgetLoadFailure.unreadable(category: .io).presentation, .init(titleKey: "Widget data could not be read", footerKey: "Will retry on the next refresh"))
		XCTAssertEqual(WidgetLoadFailure.unsupportedSchemaVersion(found: 2).presentation, .init(titleKey: "Widget data is from a newer AgentDeck", footerKey: "Upgrade AgentDeck to refresh"))
	}

	func testGenericAgeEdgesAndSleepJumpUseGeneratedAtAgainstActualEntryTime() throws {
		let snapshot = try widgetFixture("snapshot-complete")
		let generated = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		func qualifiers(after seconds: TimeInterval) -> [WidgetQualifier] {
			let entry = AgentDeckWidgetEntry(
				date: generated.addingTimeInterval(seconds), outcome: .loaded(snapshot),
				kind: .magnitude, client: .all, period: .today
			)
			return WidgetSurfaceModel(entry: entry, now: entry.date).qualifiers
		}

		XCTAssertFalse(qualifiers(after: 14 * 60 + 59).contains(.aging))
		XCTAssertTrue(qualifiers(after: 15 * 60).contains(.aging))
		XCTAssertTrue(qualifiers(after: 6 * 60 * 60).contains(.aging))
		XCTAssertFalse(qualifiers(after: 6 * 60 * 60).contains(.old))
		XCTAssertTrue(qualifiers(after: 6 * 60 * 60 + 1).contains(.old))
		XCTAssertTrue(qualifiers(after: 24 * 60 * 60).contains(.old), "sleep may jump directly to old")
	}

	func testConfiguredMissingClientRendersUnavailableWithoutChangingConfiguration() throws {
		let snapshot = try snapshotWithoutClient(widgetFixture("snapshot-complete"), client: "claude")
		let entry = AgentDeckWidgetEntry(
			date: Date(), snapshot: snapshot, kind: .composition,
			client: .claude, period: .sevenDays, isPlaceholder: false
		)

		XCTAssertEqual(WidgetSurfaceModel(entry: entry, now: entry.date).surface, .unavailable)
		XCTAssertEqual(entry.client, .claude)
		XCTAssertEqual(entry.period, .sevenDays)
	}

	// Codex PR #5 eleventh review, P2: quota clients already carry a
	// window-aware `stale` flag distinct from the generic snapshot-wide
	// six-hour/fifteen-minute cutoffs. .old must follow that flag, not the
	// generic ladder, in both directions.
	func testQuotaQualifierFollowsThePresentedClientsStaleFlagNotTheGenericAgeLadder() throws {
		let generated = try XCTUnwrap(WidgetTimelinePolicy.date(try widgetFixture("snapshot-complete").generatedAt))

		let staleSnapshot = try snapshotWithQuotaStale(widgetFixture("snapshot-complete"), client: "codex", stale: true)
		let staleEntry = AgentDeckWidgetEntry(date: generated, snapshot: staleSnapshot, kind: .quota, client: .codex, period: .today, isPlaceholder: false)
		XCTAssertTrue(
			WidgetSurfaceModel(entry: staleEntry, now: generated).qualifiers.contains(.stale),
			"a client marked stale must qualify as .stale even at zero snapshot age"
		)

		let freshSnapshot = try snapshotWithQuotaStale(widgetFixture("snapshot-complete"), client: "codex", stale: false)
		let freshEntry = AgentDeckWidgetEntry(date: generated, snapshot: freshSnapshot, kind: .quota, client: .codex, period: .today, isPlaceholder: false)
		let farFuture = generated.addingTimeInterval(7 * 60 * 60)
		XCTAssertFalse(
			WidgetSurfaceModel(entry: freshEntry, now: farFuture).qualifiers.contains(.stale),
			"a client the producer marked not stale must not qualify as .stale from the generic snapshot-age ladder"
		)
	}

	func testAgingOldAndPartialQualifiersUseFixedOrder() throws {
		let partial = try snapshotWithPartial(widgetFixture("snapshot-complete"))
		let generated = try XCTUnwrap(WidgetTimelinePolicy.date(partial.generatedAt))
		let entry = AgentDeckWidgetEntry(
			date: generated.addingTimeInterval(7 * 60 * 60), snapshot: partial,
			kind: .magnitude, client: .all, period: .today, isPlaceholder: false
		)

		XCTAssertEqual(WidgetSurfaceModel(entry: entry, now: entry.date).qualifiers.prefix(2), [.partial, .old])
	}

	// Codex PR #5 P2 / ux/widget-quota.md "The countdown lives on the label
	// line": quota rows rendered only the label and percentage, dropping
	// resets_at entirely. quotaResetETA is the compact (never-translated)
	// span that belongs on that line.
	func testQuotaResetETAUsesCompactVendorUnits() {
		let now = Date(timeIntervalSince1970: 10_000)
		func at(_ seconds: TimeInterval) -> String { ISO8601DateFormatter().string(from: now.addingTimeInterval(seconds)) }

		XCTAssertEqual(quotaResetETA(at(30), now: now), "<1m", "Int truncation must not round a sub-minute reset down to 0m")
		XCTAssertNil(quotaResetETA(at(-30), now: now), "Int truncation toward zero must not round a reset up to 59 seconds in the past to 0 and let it slip past the guard")
		XCTAssertEqual(quotaResetETA(at(45 * 60), now: now), "45m")
		XCTAssertEqual(quotaResetETA(at(59 * 60 + 59), now: now), "59m")
		XCTAssertEqual(quotaResetETA(at(2 * 3600), now: now), "2h")
		XCTAssertEqual(quotaResetETA(at(23 * 3600 + 59 * 60), now: now), "23h")
		XCTAssertEqual(quotaResetETA(at(3 * 86400), now: now), "3d")
		XCTAssertEqual(quotaResetETA(at(3 * 86400 + 5 * 3600), now: now), "3d5h")
		XCTAssertNil(quotaResetETA(at(-60), now: now), "a reset already in the past must not show a countdown")
		XCTAssertNil(quotaResetETA("not a timestamp", now: now))
	}

	// Codex PR #5 ninth review, P2: a flat "%.0f%%" rounded 89.6 up to a
	// displayed "90%" that had not actually crossed the 90% threshold the
	// progress bar's tint still correctly evaluates against the raw value.
	func testQuotaPercentTextPreservesPrecisionAtThresholds() {
		XCTAssertEqual(quotaPercentText(64), "64%")
		XCTAssertEqual(quotaPercentText(89.6), "89.6%")
		XCTAssertEqual(quotaPercentText(74.6), "74.6%")
		XCTAssertEqual(quotaPercentText(90), "90%")
	}

	// Codex PR #5 second review, P2: a Codex limit's primary and secondary
	// windows share the same vendor label, so the label alone cannot tell a
	// 5-hour row from a 7-day row for the same limit.
	func testQuotaWindowNameAppendsTheSpanRatherThanReplacingItWithTheVendorLabel() throws {
		func window(label: String?, minutes: Int?) throws -> AppGroupQuotaWindow {
			try JSONDecoder().decode(
				AppGroupQuotaWindow.self,
				from: JSONSerialization.data(withJSONObject: [
					"key": "codex", "label": label as Any, "window_minutes": minutes as Any,
					"window_minutes_reason": NSNull(), "used_percent": 12, "resets_at": NSNull(),
				])
			)
		}
		XCTAssertEqual(
			quotaWindowName(try window(label: "GPT-5.3-Codex-Spark", minutes: 300), among: []),
			"GPT-5.3-Codex-Spark · " + String(format: WidgetCopy.text(QuotaWindowSpan.hoursKey), Int64(5))
		)
		for (language, spans) in [
			("en", [(300, "5h window"), (10080, "7d window"), (1440, "1d window"), (43200, "30d window"), (720, "12h window"), (90, "2h window")]),
			("zh-Hans", [(300, "5 小时窗"), (10080, "7 天窗"), (1440, "1 天窗"), (43200, "30 天窗"), (720, "12 小时窗"), (90, "2 小时窗")]),
		] {
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))))
			for (minutes, span) in spans {
				XCTAssertEqual(quotaWindowName(try window(label: nil, minutes: minutes), among: [], bundle: bundle), span)
			}
		}
	}

	func testNonPositiveWindowMinutesReadAsAMissingSpan() throws {
		let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: "en", ofType: "lproj"))))
		for minutes in [0, -1, -60, -1440, nil] as [Int?] {
			for (label, name) in [(nil, "Quota window"), ("Fable", "Fable · Quota window")] as [(String?, String)] {
				let window = try JSONDecoder().decode(AppGroupQuotaWindow.self, from: JSONSerialization.data(withJSONObject: [
					"key": "w", "label": label as Any, "window_minutes": minutes as Any, "used_percent": 5] as [String: Any]))
				XCTAssertEqual(quotaWindowName(window, among: [window], bundle: bundle), name, "\(String(describing: minutes))")
			}
		}
	}

	// The pool AgentDeck names itself follows the language; a vendor's name does not.
	func testOwnQuotaWindowLabelIsTranslatedAndVendorLabelsAreNot() throws {
		for (language, own) in [("en", "Claude and GPT · 5h window"), ("zh-Hans", "Claude 与 GPT · 5 小时窗")] {
			let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))))
			let windows = try ["Claude and GPT", "Gemini"].enumerated().map { index, label in
				try JSONDecoder().decode(AppGroupQuotaWindow.self, from: JSONSerialization.data(withJSONObject: [
					"key": "w\(index)", "label": label, "window_minutes": 300, "used_percent": 5] as [String: Any]))
			}
			let names = windows.map { quotaWindowName($0, among: windows, bundle: bundle) }
			XCTAssertEqual(names[0], own, language)
			XCTAssertTrue(names[1].hasPrefix("Gemini · "), language)
		}
	}

	// Go sends "" in a client's scope and "client/" in the all-clients scope
	// for usage without a model name.
	func testUnpricedIdentifierWithoutAModelIsShownInWords() {
		XCTAssertEqual(UnpricedIdentifierName.shown("", notRecorded: "none"), "none")
		XCTAssertEqual(UnpricedIdentifierName.shown("antigravity/", notRecorded: "none"), "antigravity/none")
		XCTAssertEqual(UnpricedIdentifierName.shown("antigravity/gemini", notRecorded: "none"), "antigravity/gemini")
		XCTAssertEqual(UnpricedIdentifierName.shown("gemini", notRecorded: "none"), "gemini")
	}

	func testQuotaWindowNamesThatRoundAlikeStayApart() throws {
		let bundle = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: "en", ofType: "lproj"))))
		let windows = try [(nil, 90), (nil, 60), (nil, 120), ("Opus", 90), ("Fable", 120)].enumerated().map { index, sample in
			try JSONDecoder().decode(AppGroupQuotaWindow.self, from: JSONSerialization.data(withJSONObject: [
				"key": "w\(index)", "label": sample.0 as String? as Any, "window_minutes": sample.1, "used_percent": 5] as [String: Any]))
		}
		XCTAssertEqual(windows.map { quotaWindowName($0, among: windows, bundle: bundle) },
			["2h window · #1", "1h window", "2h window · #2", "Opus · 2h window", "Fable · 2h window"])
	}

	// Codex PR #5 fifth review, P2: the large widget's per-client rows
	// rendered the same "No quota window to show" text regardless of why a
	// client had no windows, so two unavailable clients with different
	// reasons (not applicable vs. never probed vs. a successful-but-empty
	// response) were indistinguishable. quotaClientReason must resolve each
	// client's own reason, including the notReported/neverProbed split on
	// whether a successful observation ever landed.
	func testQuotaClientReasonDistinguishesEachUnavailableReason() throws {
		func client(applicable: Bool, applicableReason: String?, observedAt: String?, failure: String?) throws -> AppGroupQuotaClient {
			try JSONDecoder().decode(
				AppGroupQuotaClient.self,
				from: JSONSerialization.data(withJSONObject: [
					"client": "codex", "applicable": applicable, "applicable_reason": applicableReason as Any,
					"source": observedAt == nil ? NSNull() : "codex_app_server",
					"observed_at": observedAt as Any, "stale": false, "attribution_confirmed": true,
					"plan": NSNull(), "plan_reason": NSNull(), "windows": [],
					"tightest_window_key": NSNull(), "reset_allowance": NSNull(),
					"reset_allowance_reason": NSNull(), "observed_reset_at": NSNull(), "failure": failure as Any,
				])
			)
		}

		let notOfficial = try client(applicable: false, applicableReason: "not_official", observedAt: nil, failure: nil)
		XCTAssertEqual(quotaClientReason(notOfficial), .notOfficial)

		let probeDisabled = try client(applicable: true, applicableReason: nil, observedAt: nil, failure: "probe_disabled")
		XCTAssertEqual(quotaClientReason(probeDisabled), .probeDisabled)

		let successfulButEmpty = try client(applicable: true, applicableReason: nil, observedAt: "2026-09-18T02:00:00Z", failure: nil)
		XCTAssertEqual(quotaClientReason(successfulButEmpty), .notReported, "a successful, empty observation must not read as never probed")

		let neverProbed = try client(applicable: true, applicableReason: nil, observedAt: nil, failure: nil)
		XCTAssertEqual(quotaClientReason(neverProbed), .neverProbed)

		XCTAssertEqual(quotaReasonTextKey(.notOfficial), "Not applicable")
		XCTAssertEqual(quotaReasonTextKey(.probeDisabled), "Not read")
		XCTAssertEqual(quotaReasonTextKey(.notReported), "Unavailable")
		XCTAssertEqual(quotaReasonTextKey(.neverProbed), "Quota not observed yet")
	}

	func testAntigravityInapplicableRoutesUseReviewedQuotaCopy() throws {
		let bundles = try quotaCopyBundles()
		let cases: [(reason: DesktopQuotaReasonV1, en: String, zh: String)] = [
			(.nonSubscription, "Not a subscription sign-in", "非订阅登录"),
			(.routeConflict, "Personal subscription quota is unavailable for this route", "当前路由不适用个人订阅额度"),
			(.routeUnknown, "Personal subscription quota is unavailable for this route", "当前路由不适用个人订阅额度"),
			(.signedOut, "Not signed in to a subscription", "未登录订阅账号"),
		]
		for sample in cases {
			let snapshot = try antigravityWidgetFixture { clients in
				let agy = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "antigravity" })
				clients[agy]["applicable"] = false
				clients[agy]["applicable_reason"] = sample.reason.rawValue
				clients[agy]["windows"] = []
				clients[agy]["tightest_window_key"] = NSNull()
				clients[agy]["quota_context"] = NSNull()
				clients[agy]["failure"] = NSNull()
			}
			let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
			let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
			let entry = provider.entry(configuration: quotaIntent(.antigravity, .some(.none)))
			let model = WidgetSurfaceModel(entry: entry, now: entry.date)
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let context = "\(sample.reason.rawValue), \(family)"
				let slot = try XCTUnwrap(model.presentedQuotaClients(family: family).first, context)
				XCTAssertEqual(slot.client, .antigravity, context)
				let status = try XCTUnwrap(slot.status, context)
				XCTAssertEqual(status, .missing(sample.reason), context)
				XCTAssertNil(status.detailKey, context)
				XCTAssertEqual(WidgetCopy.text(status.titleKey, bundle: bundles.en), sample.en, context)
				XCTAssertEqual(WidgetCopy.text(status.titleKey, bundle: bundles.zh), sample.zh, context)
			}
		}
	}

	// Codex PR #5 P2: the large family's presentedQuotaClients filtered out
	// every client whose windows were empty, including the legitimate
	// reading-off case (failure == .probe_disabled), leaving the frame with
	// no clients to show instead of QuotaWidgetView's own "Not read" branch.
	func testPresentedQuotaClientsKeepsReadingOffClientsVisibleOnLarge() throws {
		let snapshot = try snapshotWithQuotaReadingOff(widgetFixture("snapshot-complete"))
		let entry = AgentDeckWidgetEntry(
			date: Date(), snapshot: snapshot, kind: .quota,
			client: .all, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)

		let shown = model.presentedQuotaClients(family: .systemLarge)
		XCTAssertEqual(Set(shown.map(\.id)), ["codex", "claude"])
		XCTAssertTrue(shown.allSatisfy { $0.status == .notRead && $0.windows.isEmpty })
	}

	// Codex PR #5 eleventh review, P2: a window with no resets_at used to
	// render nothing here, unlike every other absent field on this row.
	func testQuotaResetCopyDistinguishesMissingCountdownAndResetDue() throws {
		let now = Date(timeIntervalSince1970: 10_000)
		func window(resetsAt: Any, reason: Any) throws -> AppGroupQuotaWindow {
			try JSONDecoder().decode(
				AppGroupQuotaWindow.self,
				from: JSONSerialization.data(withJSONObject: [
					"key": "codex", "label": NSNull(), "window_minutes": 300,
					"window_minutes_reason": NSNull(), "used_percent": 40, "resets_at": resetsAt,
					"resets_at_reason": reason,
				])
			)
		}

		let missing = try window(resetsAt: NSNull(), reason: "not_reported")
		XCTAssertEqual(quotaResetLabel(missing, now: now), "—")
		XCTAssertEqual(quotaResetSentence(missing, now: now), WidgetCopy.text("Reset not reported"))

		let present = try window(resetsAt: ISO8601DateFormatter().string(from: now.addingTimeInterval(3600)), reason: NSNull())
		XCTAssertEqual(quotaResetLabel(present, now: now), "1h")
		XCTAssertEqual(quotaResetSentence(present, now: now), WidgetCopy.format("resets in %@", value: "1h"))
		for elapsed in [3600.0, 3601.0] {
			XCTAssertEqual(quotaResetLabel(present, now: now.addingTimeInterval(elapsed)), WidgetCopy.text("resetting now"))
		}
	}

	// Codex PR #5 eleventh review, P2: the Codex adapter deliberately supports
	// an arbitrary window count (the documented Codex Plus presentation
	// alone already has four), but medium's row list unconditionally kept
	// only the first three -- silently dropping the fourth bucket even in
	// that base case. Medium must render every reported window.
	// Codex PR #5 twelfth review, P2: the large family's own contract calls
	// for every window from each client too, not just medium's.
	func testMediumAndLargeQuotaWidgetsRenderEveryReportedWindowWithoutATruncationCap() throws {
		func window(_ index: Int) throws -> AppGroupQuotaWindow {
			try JSONDecoder().decode(
				AppGroupQuotaWindow.self,
				from: JSONSerialization.data(withJSONObject: [
					"key": "w\(index)", "label": NSNull(), "window_minutes": 300,
					"window_minutes_reason": NSNull(), "used_percent": Double(index), "resets_at": NSNull(),
				])
			)
		}
		let client = try JSONDecoder().decode(
			AppGroupQuotaClient.self,
			from: JSONSerialization.data(withJSONObject: [
				"client": "codex", "applicable": true, "applicable_reason": NSNull(),
				"source": "codex_app_server", "observed_at": "2026-09-18T02:00:00Z", "stale": false,
				"attribution_confirmed": true, "plan": NSNull(), "plan_reason": NSNull(),
				"windows": try (0 ..< 5).map { try JSONSerialization.jsonObject(with: JSONEncoder().encode(window($0))) },
				"tightest_window_key": NSNull(), "reset_allowance": NSNull(),
				"reset_allowance_reason": NSNull(), "observed_reset_at": NSNull(), "failure": NSNull(),
			])
		)
		let entry = AgentDeckWidgetEntry(
			date: Date(), snapshot: try widgetFixture("snapshot-complete"),
			kind: .quota, client: .codex, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)

		let slot = PresentedQuotaClient(id: "codex", client: .codex, access: .record(client))
		XCTAssertEqual(model.quotaWindows(for: slot, family: .systemMedium).count, 5)
		XCTAssertEqual(model.quotaWindows(for: slot, family: .systemLarge).count, 5)
	}

	func testQuotaSlotsUseLegacyDefaultsAndPreserveEveryExplicitChoice() throws {
		let snapshot = try antigravityWidgetFixture()
		let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }))
		let english = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: "en", ofType: "lproj"))))
		for first in [nil, .codex, .claude, .antigravity, QuotaWidgetClient(rawValue: "future")] {
			for second in [nil, .some(.none), .codex, .claude, .antigravity, QuotaWidgetSecondaryClient(rawValue: "future")] {
				let intent = quotaIntent(first, second)
				let entry = provider.entry(configuration: intent)
				let placeholder = provider.entry(configuration: intent, placeholder: true)
				XCTAssertNil(placeholder.snapshot)
				XCTAssertEqual(placeholder.quotaSelection, entry.quotaSelection)
				for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
					let primary = (first ?? .codex).rawValue
					let secondary = (second ?? .claude).rawValue
					let hasSecond = family == .systemLarge && secondary != "none" && (primary != secondary || primary == "unrecognized")
					let expected = hasSecond ? [primary, secondary] : [primary]
					let model = WidgetSurfaceModel(entry: entry, now: entry.date)
					XCTAssertEqual(model.presentedQuotaClients(family: family).map { $0.client?.rawValue ?? "unrecognized" }, expected)
					let header = WidgetHeaderPresentation(entry: entry, family: family, bundle: english)
					let name = first?.widgetClient.map { WidgetCopy.client($0, bundle: english) }
						?? (first == nil ? "Codex" : "Unavailable")
					XCTAssertEqual(header.scope, hasSecond ? "Selected clients" : name)
				}
			}
		}
		XCTAssertEqual(QuotaWidgetClient.allCases.map(\.rawValue), ["codex", "claude", "antigravity"])
		XCTAssertEqual(QuotaWidgetSecondaryClient.allCases.map(\.rawValue), ["none", "codex", "claude", "antigravity"])
	}

	func testAntigravityQuotaDistinguishesSelectionAndLegacyWire() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		let samples: [([String]?, Bool, Bool, WidgetQuotaStatus?)] = [
			(["antigravity"], true, true, nil),
			(["claude"], true, true, .notSelected),
			([], true, true, .notSelected),
			([], false, true, .notRead),
			(nil, true, true, nil),
			(nil, true, false, .unavailable),
			(["antigravity"], true, false, .unavailable),
		]
		for (selected, reading, withRecord, expected) in samples {
			let snapshot = try antigravityWidgetFixture(selected: selected, reading: reading) { clients in
				if !withRecord { clients.removeAll { $0["client"] as? String == "antigravity" } }
			}
			let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
			let intent = quotaIntent(.antigravity, .claude)
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let entry = try XCTUnwrap(provider.timeline(configuration: intent, family: family).entries.first)
				let model = WidgetSurfaceModel(entry: entry, now: entry.date)
				let slots = model.presentedQuotaClients(family: family)
				XCTAssertEqual(slots.map(\.id), family == .systemLarge ? ["antigravity", "claude"] : ["antigravity"])
				XCTAssertEqual(slots[0].status, expected)
				XCTAssertEqual(slots[0].windows.isEmpty, expected != nil)
				if expected == nil {
					let windows = model.quotaWindows(for: slots[0], family: family)
					let small = family == .systemSmall
					XCTAssertEqual(windows.map(\.key), small ? ["fixture-known-zero"] : ["fixture-unknown-percent", "fixture-known-zero"])
					XCTAssertEqual(windows.map(\.usedPercent), small ? [0] : [nil, 0])
					XCTAssertEqual(
						model.quotaFooterObservedAt(family: family, shown: ["antigravity": windows.map(\.key)]),
						small ? "2026-08-13T10:00:00Z" : "2026-08-13T09:58:00Z"
					)
				}
			}
		}
	}

	func testDiscardedAntigravitySlotCanShowOnlyCurrentNewLoginAndExpiresInPlace() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		let expires = now.addingTimeInterval(30)
		let samples = [
			("context_changed", "identified"), ("identity_key_reset", "identified"),
			("signed_out", "identified"), ("non_subscription", "identified"),
			("signed_out", "signed_out"), ("non_subscription", "non_subscription"),
			("future", "identified"),
		]
		for (reason, state) in samples {
			let snapshot = try antigravityWidgetFixture { clients in
				let agy = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "antigravity" })
				clients[agy]["quota_context"] = ["reason": reason]
				clients[agy]["windows"] = []
				clients[agy]["tightest_window_key"] = NSNull()
				clients[agy]["plan_display"] = ["state": "known", "short_name": "Discarded plan"]
				clients[agy]["identity"] = [
					"state": state, "freshness": "current", "current_until": "2026-08-13T10:00:30Z",
					"email_masked": "n***w@example.test", "quota_association": "confirmed",
				]
			}
			let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let entries = provider.timeline(configuration: quotaIntent(.antigravity, .codex), family: family).entries
				let acceptsNew = family == .systemLarge && state == "identified" && reason != "future"
				XCTAssertEqual(entries.map(\.date), acceptsNew ? [now, expires] : [now])
				for entry in entries {
					let model = WidgetSurfaceModel(entry: entry, now: entry.date)
					let slots = model.presentedQuotaClients(family: family)
					XCTAssertEqual(slots.map(\.id), family == .systemLarge ? ["antigravity", "codex"] : ["antigravity"])
					let slot = slots[0]
					XCTAssertNotNil(slot.status?.detailKey)
					XCTAssertTrue(slot.windows.isEmpty)
					XCTAssertNil(model.quotaPlan(slot, family: family))
					let login = model.quotaLogin(slot, family: family)
					XCTAssertEqual(login?.email, acceptsNew && entry.date < expires ? "n***w@example.test" : nil)
					if let login { XCTAssertTrue(login.associationUnconfirmed) }
				}
			}
		}
	}
}
