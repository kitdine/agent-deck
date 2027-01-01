import AppIntents
import Foundation
import Synchronization
import XCTest
import WidgetKit

final class WidgetTimelineTests: XCTestCase {
	#if DEBUG
	func testAcceptanceClockOnlyMovesPresentation() throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
		let original = NSTimeZone.default
		defer {
			NSTimeZone.default = original
			try? FileManager.default.removeItem(at: directory)
		}
		let loader = WidgetSnapshotLoader(reader: WidgetSnapshotReader(directoryURL: directory))
		let wall = Date(timeIntervalSince1970: 1_700_000_000)
		func load() -> AgentDeckWidgetEntry {
			loader.entry(kind: .trust, client: .all, period: .today, now: wall)
		}
		XCTAssertEqual(load().surfaceModel.now, wall)
		let path = directory.appendingPathComponent("acceptance-clock.json")
		let payload = #"{"schema_version":1,"now":"2027-01-02T12:00:00Z","time_zone":"UTC"}"#
		try Data(payload.utf8).write(to: path)
		let entry = load()
		let fixed = try XCTUnwrap(WidgetTimelinePolicy.date("2027-01-02T12:00:00Z"))
		XCTAssertEqual(entry.date, wall)
		XCTAssertEqual(entry.surfaceModel.now, fixed)
		XCTAssertEqual(entry.at(wall.addingTimeInterval(60)).surfaceModel.now, fixed)
		XCTAssertEqual(NSTimeZone.default.secondsFromGMT(for: fixed), 0)
		try Data("{}".utf8).write(to: path)
		XCTAssertEqual(load().outcome, .failed(.unreadable(category: .decode)))
		try FileManager.default.removeItem(at: path)
		XCTAssertEqual(load().surfaceModel.now, wall)
	}
	#endif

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
			("en", "Signed in ", "partly hidden", "Sign-in link unverified"),
			("zh-Hans", "当前登录 ", "部分隐藏", "登录关联未确认")
		] {
			let path = try XCTUnwrap(Bundle(for: Self.self).path(forResource: language, ofType: "lproj"))
			let bundle = try XCTUnwrap(Bundle(path: path))
			XCTAssertEqual(WidgetCopy.text("Sign-in link unverified", bundle: bundle), hint)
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
			let deadlines = ["claude": seconds, "codex": 30, "antigravity": 90]
			let snapshot = try antigravityWidgetFixture { clients in
				for index in clients.indices {
					let client = try XCTUnwrap(clients[index]["client"] as? String)
					let deadline = try XCTUnwrap(deadlines[client])
					clients[index]["plan_display"] = NSNull()
					clients[index]["identity"] = [
						"state": "identified", "freshness": "current", "email_masked": "p***r@example.test",
						"quota_association": "confirmed", "plan_display": ["state": "known", "short_name": "Fixture plan"],
						"current_until": ISO8601DateFormatter().string(from: now.addingTimeInterval(Double(deadline))),
					]
				}
			}
			let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
			for family in WidgetLayoutContract.quotaFamilies {
				let entries = provider.timeline(configuration: quotaIntent(.claude, .codex), family: family).entries
				let expectedClients: [String] = switch family {
				case .systemExtraLarge: ["claude", "codex", "antigravity"]
				case .systemLarge: ["claude", "codex"]
				default: ["claude"]
				}
				let expected = Set([0] + expectedClients.compactMap { deadlines[$0] }.filter { $0 > 0 })
				// The windows' countdowns end an hour later and after.
				XCTAssertEqual(entries.map { Int($0.date.timeIntervalSince(now)) }.filter { $0 < 3_600 }, expected.sorted())
				for entry in entries {
					let model = WidgetSurfaceModel(entry: entry, now: now)
					let clients = model.presentedQuotaClients(family: family)
					XCTAssertEqual(clients.map(\.id), expectedClients)
					for client in clients {
						let deadline = now.addingTimeInterval(Double(try XCTUnwrap(deadlines[client.id])))
						XCTAssertEqual(model.quotaLogin(client, family: family) != nil, entry.date < deadline)
						XCTAssertFalse(client.windows.isEmpty)
						if client.client == .antigravity {
							XCTAssertEqual(model.quotaPlan(client, family: family)?.name, entry.date < deadline ? "Fixture plan" : nil)
						}
					}
				}
			}
		}
	}

	/// A countdown ends at its own instant, not at the next read.
	func testQuotaTimelineEndsTheCountdownOfEachShownWindow() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		let snapshot = try antigravityWidgetFixture()
		let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
		let claude = [12_000, 536_400], codex = [9_600, 442_800], antigravity = [3_600]
		for (family, resets) in [
			(.systemSmall, [12_000]), (.systemMedium, claude), (.systemLarge, claude + codex),
			(.systemExtraLarge, claude + codex + antigravity),
		] as [(WidgetFamily, [Int])] {
			let entries = provider.timeline(configuration: quotaIntent(.claude, .codex), family: family).entries
			XCTAssertEqual(entries.map { Int($0.date.timeIntervalSince(now)) }, [0] + resets.sorted(), "\(family)")
			for entry in entries {
				let model = entry.surfaceModel
				for window in model.presentedQuotaClients(family: family).flatMap({ model.quotaWindows(for: $0, family: family) }) {
					guard let reset = window.resetsAt.flatMap(WidgetTimelinePolicy.date) else { continue }
					XCTAssertEqual(quotaResetLabel(window, now: entry.date) == WidgetCopy.text("now"), entry.date >= reset, "\(family) \(window.key)")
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
			XCTAssertEqual(timeline.entries.filter { $0.date < now.addingTimeInterval(3_600) }.count, 1)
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
						XCTAssertEqual(model.quotaFooterReadingTime(family: family).observedAt != nil, hasHealthySlot, context)
						if hasHealthySlot {
							XCTAssertNil(model.quotaFooterStatus(family: family), context)
						} else {
							for (bundle, _, reason) in copy {
								let presentation = WidgetQuotaFooterPresentation(model: model, family: family, bundle: bundle)
								let expected = family == .systemLarge ? WidgetCopy.text("No quota data", bundle: bundle) : reason
								XCTAssertEqual(presentation.reading, expected, context)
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

	/// After an update installs on quit, the new extension reads what the old
	/// version last published until the App is opened again.
	func testReadsTheSnapshotPublishedByV0100WithItsValuesAndState() throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
		try v0100PublishedSnapshotFile().write(to: directory.appendingPathComponent(WidgetSnapshotReader.fileName))
		let loader = WidgetSnapshotLoader(reader: WidgetSnapshotReader(directoryURL: directory))
		let published = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:05Z"))
		func model(
			_ kind: AgentDeckWidgetKind, _ client: WidgetClient, _ period: WidgetPeriod, after seconds: TimeInterval = 0
		) -> WidgetSurfaceModel {
			loader.entry(kind: kind, client: client, period: period, now: published.addingTimeInterval(seconds)).surfaceModel
		}

		for kind in [AgentDeckWidgetKind.magnitude, .composition, .trust, .rhythm, .quota, .clientComparison] {
			let surface = model(kind, .codex, .today)
			XCTAssertNil(surface.loadFailure, "\(kind)")
			XCTAssertEqual(surface.surface, .data, "\(kind)")
		}

		let today = try XCTUnwrap(model(.magnitude, .codex, .today).period?.totals)
		XCTAssertEqual([today.tokens, today.inputTokens, today.outputTokens, today.sessions], [1440, 1200, 240, 1])
		XCTAssertEqual(WidgetMagnitudePrice(today).qualifier, .noEstimate)
		let week = try XCTUnwrap(model(.composition, .all, .sevenDays).period)
		XCTAssertEqual(week.totals.tokens, 2940)
		XCTAssertEqual(week.models.first?.model, "gpt-5")
		XCTAssertEqual(week.models.first?.share, "81.63")
		XCTAssertEqual(model(.rhythm, .codex, .thirtyDays).scope?.rhythm.activeDays, 3)

		XCTAssertEqual(
			model(.magnitude, .all, .today).sessionScopeRow,
			.value(scope: .work, count: 4, unknownCount: 1, retainedAt: nil)
		)
		XCTAssertEqual(
			model(.magnitude, .codex, .sevenDays).sessionScopeRow,
			.value(scope: .work, count: 3, unknownCount: nil, retainedAt: nil)
		)
		XCTAssertEqual(model(.magnitude, .claude, .today).sessionScopeRow, .unavailable)

		let quota = model(.quota, .codex, .today)
		let slot = try XCTUnwrap(quota.presentedQuotaClients(family: .systemLarge).first)
		XCTAssertEqual(slot.windows.map(\.key), ["codex", "codex_bengalfox"])
		XCTAssertEqual(slot.windows.map(\.usedPercent), [79, 12])
		XCTAssertEqual(quota.quotaPlan(slot, family: .systemLarge)?.name, "Pro 100")
		XCTAssertFalse(quota.quotaNeedsAttribution(slot))
		XCTAssertEqual(quota.qualifiers(family: .systemLarge), [])

		// The old data keeps ageing by its own publication time.
		XCTAssertFalse(model(.magnitude, .codex, .today).qualifiers.contains { $0 == .aging || $0 == .old })
		XCTAssertTrue(model(.magnitude, .codex, .today, after: 60 * 60).qualifiers.contains(.aging))
		XCTAssertTrue(model(.magnitude, .codex, .today, after: 24 * 60 * 60).qualifiers.contains(.old))
	}

	// The public batch stays at version 1 whatever storage its host reads from.
	// "snapshot-partial" is unchanged since hosts read storage version 1.
	func testPublicV1BatchesFromBothServingStorageVersions() throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let reader = WidgetSnapshotReader(directoryURL: directory)
		let url = directory.appendingPathComponent(WidgetSnapshotReader.fileName)
		XCTAssertThrowsError(try reader.read()) { XCTAssertEqual($0 as? WidgetLoadFailure, .missing) }

		// Both orders: an upgrade, and an older host after a restored backup.
		for name in ["snapshot-partial", "snapshot-complete", "snapshot-partial"] {
			let batch = AppGroupDesktopSnapshotV1(envelope: try widgetEnvelopeFixture(name))
			try store.write(batch)
			XCTAssertEqual(try store.read(), batch, name)
			let shown = try reader.read()
			XCTAssertEqual(shown.schemaVersion, 1, name)
			XCTAssertEqual(shown.generatedAt, batch.generatedAt, name)
			XCTAssertEqual(shown, try widgetFixture(name), name)
			let raw = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
			XCTAssertNil(raw["header"], "the private serving generation leaked into the public batch")
		}

		var future = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
		future["schema_version"] = 2
		try JSONSerialization.data(withJSONObject: future).write(to: url)
		XCTAssertThrowsError(try reader.read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unsupportedSchemaVersion(found: 2))
		}
		// A private serving publication is no public batch, whatever its pair.
		for session in [1, 2] {
			let generation = ["core_schema": 45, "session_schema": session]
			try JSONSerialization.data(withJSONObject: ["header": ["format_version": 1, "generation": generation], "payload": ["schema_version": 1]]).write(to: url)
			XCTAssertThrowsError(try reader.read()) {
				XCTAssertEqual($0 as? WidgetLoadFailure, .unreadable(category: .decode))
			}
		}
	}

	func testAllProviderFamiliesUseInjectedInvocationTime() {
		let invocation = Date(timeIntervalSince1970: 42_000)
		let loader = WidgetSnapshotLoader(loadOutcome: { .failed(.missing) })
		let clientPeriod = ClientPeriodTimelineProvider(kind: .magnitude, loader: loader, now: { invocation })
		let client = ClientTimelineProvider(kind: .trust, loader: loader, now: { invocation })
		let quota = QuotaTimelineProvider(loader: loader, now: { invocation })
		let comparison = ClientComparisonTimelineProvider(loader: loader, now: { invocation })

		XCTAssertEqual(clientPeriod.entry(client: .all, period: .sevenDays).date, invocation)
		XCTAssertEqual(client.entry(client: .claude).date, invocation)
		XCTAssertEqual(quota.entry().date, invocation)
		XCTAssertEqual(comparison.entry(period: .sevenDays).date, invocation)
	}

	func testClientComparisonTimelineReadsOnceAndAdvancesPublicationAgeWithoutMovingItsDay() async throws {
		let publication = AppGroupDesktopSnapshotV1(envelope: try widgetEnvelopeFixture("snapshot-complete"))
		let generated = try XCTUnwrap(DesktopTimestamp.date(from: publication.generatedAt))
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		let publisher = WidgetSnapshotPublisher(store: AppGroupSnapshotStore(directoryURL: directory), now: { generated })
		let result = await publisher.publish(publication, generation: 1)
		XCTAssertEqual(result, .published(affectedKinds: [.magnitude, .composition, .trust, .rhythm, .quota, .clientComparison]))
		let reader = WidgetSnapshotReader(directoryURL: directory)

		let counter = ComparisonReadCounter()
		let invocation = generated.addingTimeInterval(12 * 60)
		let provider = ClientComparisonTimelineProvider(loader: .init(readSnapshot: {
			counter.record()
			return try reader.read()
		}), now: { invocation })
		XCTAssertEqual(ClientComparisonWidgetIntent().period, .today)
		XCTAssertEqual(provider.entry(placeholder: true).outcome, .placeholder)
		XCTAssertEqual(counter.count, 0)
		let timeline = provider.timeline(period: .thirtyDays)
		XCTAssertEqual(counter.count, 1)
		XCTAssertEqual(timeline.entries.map(\.kind), Array(repeating: .clientComparison, count: 3))
		XCTAssertEqual(timeline.entries.map(\.period), Array(repeating: .thirtyDays, count: 3))
		let snapshot = try XCTUnwrap(timeline.entries.first?.snapshot)
		XCTAssertEqual(snapshot.generatedAt, publication.generatedAt)
		XCTAssertEqual(timeline.entries.map(\.snapshot), Array(repeating: snapshot, count: 3))
		let models = timeline.entries.map { WidgetSurfaceModel(entry: $0, now: $0.date) }
		XCTAssertEqual(models.map(\.usageAge), [.current, .aging, .old])
		XCTAssertEqual(timeline.entries[1].date.timeIntervalSince(generated), 15 * 60)
		XCTAssertGreaterThan(timeline.entries[2].date.timeIntervalSince(generated), 6 * 60 * 60)
		let day = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T00:00:00Z"))
		XCTAssertTrue(models.allSatisfy { $0.comparison.rows.first?.usage?.trend?.lastDay == day })
		XCTAssertEqual(
			models.first?.comparison.rows.map(\.readout),
			models.last?.comparison.rows.map(\.readout),
			"The scheduled transition must keep all three clients from the one file read."
		)
		XCTAssertEqual(WidgetUsageAge(generatedAt: generated, now: generated.addingTimeInterval(6 * 60 * 60)), .aging)
		XCTAssertEqual(WidgetUsageAge(generatedAt: generated, now: generated.addingTimeInterval(24 * 60 * 60)), .old)
		let refresh = WidgetTimelinePolicy.refreshDate(suggestedAt: snapshot.nextRefreshAt, now: invocation)
		XCTAssertEqual(timeline.policy, .after(refresh))
	}

	func testClientComparisonReadFailureKeepsKindAndSelectedPeriod() {
		let now = Date(timeIntervalSince1970: 42_000)
		for failure in [WidgetLoadFailure.missing, .containerUnavailable, .unreadable(category: .decode), .unsupportedSchemaVersion(found: 2)] {
			let provider = ClientComparisonTimelineProvider(loader: .init(loadOutcome: { .failed(failure) }), now: { now })
			let timeline = provider.timeline(period: .sevenDays)
			XCTAssertEqual(timeline.entries.count, 1)
			guard let entry = timeline.entries.first else { continue }
			XCTAssertEqual(entry.kind, .clientComparison)
			XCTAssertEqual(entry.period, .sevenDays)
			XCTAssertEqual(entry.outcome, .failed(failure))
			let header = WidgetHeaderPresentation(entry: entry, family: .systemExtraLarge)
			XCTAssertEqual(header.title, WidgetCopy.text("Comparison title"))
			XCTAssertEqual(header.scope, WidgetCopy.period(.sevenDays))
		}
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
			XCTAssertEqual(quotaResetLabel(present, now: now.addingTimeInterval(elapsed)), WidgetCopy.text("now"))
			XCTAssertEqual(quotaResetSentence(present, now: now.addingTimeInterval(elapsed)), WidgetCopy.text("resetting now"))
		}
		let explicitlyMissing = try window(resetsAt: ISO8601DateFormatter().string(from: now), reason: "not_reported")
		XCTAssertEqual(quotaResetLabel(explicitlyMissing, now: now), "—")
		XCTAssertEqual(quotaResetSentence(explicitlyMissing, now: now), WidgetCopy.text("Reset not reported"))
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
		let defaults = provider.entry()
		XCTAssertEqual(defaults.quotaSelection, QuotaWidgetSelection(primary: .codex, secondary: .claude))
		XCTAssertEqual(defaults.quotaSelection.clients(family: .systemLarge), [.codex, .claude])
		let materialized = provider.entry(configuration: quotaIntent(.antigravity, .claude))
		XCTAssertEqual(materialized.quotaSelection.clients(family: .systemLarge), [.antigravity, .claude])
		XCTAssertEqual(materialized.quotaSelection.clients(family: .systemExtraLarge), [.antigravity, .claude, .codex])

		let specimens: [(QuotaWidgetClient?, QuotaWidgetSecondaryClient?, [WidgetClient?], [WidgetClient?], Bool)] = [
			(.codex, .antigravity, [.codex, .antigravity], [.codex, .antigravity, .claude], false),
			(.antigravity, .claude, [.antigravity, .claude], [.antigravity, .claude, .codex], false),
			(.antigravity, .antigravity, [.antigravity], [.antigravity, .codex, .claude], false),
			(.antigravity, .some(.none), [.antigravity], [.antigravity, .codex, .claude], false),
			(.some(.none), .antigravity, [nil, .antigravity], [.antigravity, .codex, .claude], false),
			(.unrecognized, .claude, [nil, .claude], [.claude, .codex, .antigravity], true),
			(.unrecognized, .some(.none), [nil], [.codex, .claude, .antigravity], true),
			(.codex, .unrecognized, [.codex, nil], [.codex, .claude, .antigravity], true),
		]
		for (primary, secondary, large, extraLarge, warns) in specimens {
			let intent = quotaIntent(primary, secondary)
			let entry = provider.entry(configuration: intent)
			let placeholder = provider.entry(configuration: intent, placeholder: true)
			XCTAssertNil(placeholder.snapshot)
			XCTAssertEqual(placeholder.quotaSelection, entry.quotaSelection)
			XCTAssertEqual(entry.quotaSelection.primary, primary)
			XCTAssertEqual(entry.quotaSelection.secondary, secondary)
			for family in WidgetLayoutContract.quotaFamilies {
				let expected = family == .systemExtraLarge ? extraLarge : family == .systemLarge ? large : Array(large.prefix(1))
				let replayed = try XCTUnwrap(provider.timeline(configuration: intent, family: family).entries.first)
				let model = WidgetSurfaceModel(entry: replayed, now: replayed.date)
				let slots = model.presentedQuotaClients(family: family)
				XCTAssertEqual(slots.map(\.client), expected)
				XCTAssertEqual(replayed.quotaSelection, entry.quotaSelection)
				let footer = WidgetQuotaFooterPresentation(model: model, family: family)
				XCTAssertEqual(footer.warning != nil, family == .systemExtraLarge && warns)
				let unknown = slots.filter { $0.status == .unrecognizedChoice }
				let expectedUnknown = (primary == .unrecognized ? 1 : 0)
					+ (secondary == .unrecognized && family == .systemLarge ? 1 : 0)
				XCTAssertEqual(unknown.count, family == .systemExtraLarge ? 0 : expectedUnknown)
			}
		}
		XCTAssertEqual(try JSONDecoder().decode(QuotaWidgetClient.self, from: Data("\"none\"".utf8)), .none)
		XCTAssertEqual(try JSONDecoder().decode(QuotaWidgetSecondaryClient.self, from: Data("\"none\"".utf8)), .none)
		XCTAssertEqual(try JSONDecoder().decode(QuotaWidgetClient.self, from: Data("\"future\"".utf8)), .unrecognized)
		XCTAssertEqual(try JSONDecoder().decode(QuotaWidgetSecondaryClient.self, from: Data("\"future\"".utf8)), .unrecognized)
		XCTAssertEqual(QuotaWidgetClient.allCases.map(\.rawValue), ["codex", "claude", "antigravity"])
		XCTAssertEqual(QuotaWidgetSecondaryClient.allCases.map(\.rawValue), ["codex", "claude", "antigravity"])
		XCTAssertEqual(Set(QuotaWidgetClient.caseDisplayRepresentations.keys), Set(QuotaWidgetClient.allCases))
		XCTAssertEqual(Set(QuotaWidgetSecondaryClient.caseDisplayRepresentations.keys), Set(QuotaWidgetSecondaryClient.allCases))
		XCTAssertEqual(WidgetLayoutContract.quotaFamilies, [.systemSmall, .systemMedium, .systemLarge, .systemExtraLarge])
	}

	func testQuotaStoredMissingSlotsKeepLargeColumnsAndExtraLargeOrder() throws {
		let snapshot = try antigravityWidgetFixture()
		let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }))
		let bundle = try quotaCopyBundles().en
		typealias PrimaryState = IntentParameter<QuotaWidgetClient?>.ValueState
		typealias SecondaryState = IntentParameter<QuotaWidgetSecondaryClient?>.ValueState
		let secondaryCases: [(String, SecondaryState, QuotaWidgetSecondaryClient?)] = [
			("unset secondary", .unset, nil),
			("explicit nil secondary", .set(nil), nil),
			("legacy none secondary", .set(.some(.none)), .some(.none)),
		]
		for (context, state, expected) in secondaryCases {
			let entry = provider.entry(primaryState: .set(.antigravity), secondaryState: state)
			let model = WidgetSurfaceModel(entry: entry, now: entry.date)
			let large = model.presentedQuotaClients(family: .systemLarge)
			XCTAssertEqual(large.map { $0.displayName(bundle: bundle) }, ["Antigravity"], "\(context): Large has only the primary column")
			let extraLarge = model.presentedQuotaClients(family: .systemExtraLarge)
			XCTAssertEqual(extraLarge.map(\.id), ["antigravity", "codex", "claude"], "\(context): XL fills slots in canonical order")
			XCTAssertEqual(entry.quotaSelection.secondary, expected, context)
			XCTAssertFalse(entry.quotaSelection.containsUnrecognizedChoice, context)
		}

		let primaryCases: [(String, PrimaryState, QuotaWidgetClient?, String)] = [
			("unset primary", .unset, nil, "Codex"),
			("explicit nil primary", .set(nil), nil, "Codex"),
			("legacy none primary", .set(.some(.none)), .some(.none), "Unavailable"),
		]
		for (context, state, expected, primaryName) in primaryCases {
			let entry = provider.entry(primaryState: state, secondaryState: .set(.antigravity))
			let model = WidgetSurfaceModel(entry: entry, now: entry.date)
			let large = model.presentedQuotaClients(family: .systemLarge)
			XCTAssertEqual(large.map { $0.displayName(bundle: bundle) }, [primaryName, "Antigravity"], context)
			let extraLarge = model.presentedQuotaClients(family: .systemExtraLarge)
			XCTAssertEqual(extraLarge.map(\.id), ["antigravity", "codex", "claude"], "\(context): XL starts with the saved secondary")
			XCTAssertEqual(entry.quotaSelection.primary, expected, context)
			XCTAssertFalse(entry.quotaSelection.containsUnrecognizedChoice, context)
		}

		let unknown = provider.entry(primaryState: .set(.unrecognized), secondaryState: .set(.unrecognized))
		let unknownModel = WidgetSurfaceModel(entry: unknown, now: unknown.date)
		XCTAssertEqual(
			unknownModel.presentedQuotaClients(family: .systemLarge).map { $0.displayName(bundle: bundle) },
			["Unknown client", "Unknown client"]
		)
		let saved = provider.entry(primaryState: .set(.antigravity), secondaryState: .set(.claude))
		XCTAssertEqual(saved.quotaSelection.clients(family: .systemLarge), [.antigravity, .claude])
		XCTAssertEqual(saved.quotaSelection.clients(family: .systemExtraLarge), [.antigravity, .claude, .codex])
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
						model.quotaReadingTime(for: slots[0], family: family).observedAt,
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
			for family in WidgetLayoutContract.quotaFamilies {
				let entries = provider.timeline(configuration: quotaIntent(.antigravity, .codex), family: family).entries
				let acceptsNew = state == "identified" && reason != "future"
				XCTAssertEqual(entries.map(\.date).filter { $0 < now.addingTimeInterval(3_600) }, acceptsNew ? [now, expires] : [now])
				for entry in entries {
					let model = WidgetSurfaceModel(entry: entry, now: entry.date)
					let slots = model.presentedQuotaClients(family: family)
					let expected: [String] = switch family {
					case .systemExtraLarge: ["antigravity", "codex", "claude"]
					case .systemLarge: ["antigravity", "codex"]
					default: ["antigravity"]
					}
					XCTAssertEqual(slots.map(\.id), expected)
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

private final class ComparisonReadCounter: Sendable {
	private let value = Mutex(0)

	var count: Int { value.withLock { $0 } }

	func record() {
		value.withLock { $0 += 1 }
	}
}
