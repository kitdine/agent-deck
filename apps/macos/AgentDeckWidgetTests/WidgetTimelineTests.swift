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
					XCTAssertEqual(model.quotaPlan(client, family: family), family != .systemMedium && (client.client == .codex || plan is [String: Any]) ? expected : nil)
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
				// The App already decided whether these figures may carry the
				// sign-in; a sign-in shown beside them needs no further note.
				let login = try XCTUnwrap(model.quotaLogin(client, family: .systemLarge))
				XCTAssertFalse(login.associationUnconfirmed)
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
				let login = WidgetSurfaceModel.Login(email: "  a \t***  e@example.test\n", associationUnconfirmed: unconfirmed)
				let label = prefix + "a " + hidden + " e@example.test"
				XCTAssertEqual(WidgetCopy.spokenLogin(login, bundle: bundle), label + (unconfirmed ? ", " + hint : ""))
			}
		}
	}

	func testNoPreparedEntryWithdrawsTheSignInAtItsDeadline() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		for seconds in [-1, 0, 30, 60, 180, 181] {
			let deadlines = ["claude": seconds, "codex": 30, "antigravity": 90]
			let snapshot = try antigravityWidgetFixture { clients in
				for index in clients.indices {
					let client = try XCTUnwrap(clients[index]["client"] as? String)
					let deadline = try XCTUnwrap(deadlines[client])
					clients[index]["plan_display"] = NSNull()
					clients[index]["attribution_confirmed"] = true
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
				XCTAssertGreaterThan(try XCTUnwrap(entries.last).date, now.addingTimeInterval(600))
				for entry in entries {
					let model = entry.surfaceModel
					let clients = model.presentedQuotaClients(family: family)
					XCTAssertEqual(clients.map(\.id), expectedClients)
					for client in clients {
						XCTAssertEqual(model.quotaLogin(client, family: family)?.email, "p***r@example.test")
						XCTAssertFalse(client.windows.isEmpty)
						if client.client == .antigravity {
							XCTAssertEqual(model.quotaPlan(client, family: family), family == .systemMedium ? nil : "Fixture plan")
						}
					}
				}
			}
		}
	}

	func testInvalidOrHistoricalLoginKeepsQuotaWithoutTheLogin() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		let invalid: [[String: String]?] = [nil, [:], ["state": "future"], ["freshness": "future"],
			["freshness": "last_read"], ["state": "signed_out"], ["state": "non_subscription"],
			["email_masked": "full-address@example.test"]]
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
			for entry in timeline.entries {
				let model = entry.surfaceModel
				let clients = model.presentedQuotaClients(family: .systemLarge)
				XCTAssertEqual(clients.count, 2)
				for client in clients {
					XCTAssertFalse(model.quotaWindows(for: client, family: .systemLarge).isEmpty)
					XCTAssertNil(model.quotaLogin(client, family: .systemLarge))
				}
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
			let copy = [(bundles.en, "Invalidated", sample.en), (bundles.zh, "已失效", sample.zh)]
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
						let footer = WidgetQuotaFooterPresentation(model: model, family: family)
						XCTAssertEqual(footer.text.isEmpty, !hasHealthySlot, context)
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

		let quota = QuotaTimelineProvider(loader: loader, now: { published })
			.entry(configuration: quotaIntent(.codex, .some(.none))).surfaceModel
		for kind in [AgentDeckWidgetKind.magnitude, .composition, .trust, .rhythm, .quota, .clientComparison] {
			let surface = kind == .quota ? quota : model(kind, .codex, .today)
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

		let slot = try XCTUnwrap(quota.presentedQuotaClients(family: .systemLarge).first)
		XCTAssertEqual(slot.windows.map(\.key), ["codex", "codex_bengalfox"])
		XCTAssertEqual(slot.windows.map(\.usedPercent), [79, 12])
		// The old file's plan decodes. Its last-read sign-in leaves the
		// carried-over figures unattributed in the current Widget.
		XCTAssertEqual(slot.record?.planName, "Pro 100")
		XCTAssertNil(quota.quotaPlan(slot, family: .systemLarge))
		XCTAssertTrue(quota.quotaNeedsAttribution(slot))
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
			let (stored, quota) = (try store.read(), batch.subscription)
			XCTAssertEqual(stored, batch.replacingSubscription(stored.subscription), "\(name): every other domain")
			XCTAssertEqual(stored.subscription.reading, quota.reading, "\(name): the reading setting is kept")
			XCTAssertEqual(stored.subscription.selectedClients, quota.selectedClients, "\(name): the selection is kept")
			if name == "snapshot-complete" {
				XCTAssertTrue(quota.available)
				XCTAssertEqual(quota.selectedClients, ["codex", "claude"])
				XCTAssertEqual(quota.clients.map(\.client), ["codex", "claude"], "the batch has quota to keep out")
				XCTAssertFalse(stored.subscription.available, "\(name): the shared file offers no quota")
				XCTAssertEqual(stored.subscription.clients, [], "\(name): quota that can be withdrawn stays out of the shared file")
			} else {
				XCTAssertEqual(stored.subscription, quota, "\(name): without quota there is nothing to clear")
			}
			let shown = try reader.read()
			XCTAssertEqual(shown.schemaVersion, 1, name)
			XCTAssertEqual(shown.generatedAt, batch.generatedAt, name)
			XCTAssertEqual(shown.subscription, .unavailable, name)
			XCTAssertEqual(shown, try widgetFixture(name).withoutQuota(), name)
			let raw = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
			XCTAssertNil(raw["header"], "the private serving generation leaked into the public batch")
			let slot = try XCTUnwrap(raw["subscription"] as? [String: Any])
			XCTAssertEqual(Set(slot.keys), Set(["available", "reading", "clients"] + (quota.selectedClients == nil ? [] : ["selected_clients"])), name)
		}

		var future = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
		future["schema_version"] = 2
		try JSONSerialization.data(withJSONObject: future).write(to: url)
		XCTAssertThrowsError(try reader.read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unsupportedSchemaVersion(found: 2))
		}
		// A private serving publication is no public batch, whatever its pair.
		for session in [1, DesktopServingGenerationV2.supportedSessionSchema] {
			let generation = ["core_schema": DesktopServingGenerationV2.maximumSupportedCoreSchema, "session_schema": session]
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
			XCTAssertEqual(header.title, WidgetCopy.text("Client comparison"))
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
		for reason in [DesktopQuotaReasonV1.notReported, .neverProbed, .probeFailed, .parseFailed] {
			XCTAssertEqual(quotaReasonTextKey(reason), "No reading yet")
			XCTAssertEqual(WidgetQuotaStatus.missing(reason).detailKey, reason == .probeFailed || reason == .parseFailed ? "Update failed" : nil)
		}
		XCTAssertEqual(quotaReasonTextKey(.unrecognized), "Quota unavailable")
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
	func testQuotaResetCopyDistinguishesMissingAndCountdown() throws {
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
		XCTAssertEqual(quotaResetLabel(missing, now: now), WidgetCopy.text("Reset unknown"))
		XCTAssertEqual(quotaResetSentence(missing, now: now), WidgetCopy.text("Reset unknown"))

		let present = try window(resetsAt: ISO8601DateFormatter().string(from: now.addingTimeInterval(3600)), reason: NSNull())
		XCTAssertEqual(quotaResetLabel(present, now: now), "↻ 1h")
		XCTAssertEqual(quotaResetSentence(present, now: now), WidgetCopy.format("resets in %@", value: "1h"))
		let explicitlyMissing = try window(resetsAt: ISO8601DateFormatter().string(from: now.addingTimeInterval(3600)), reason: "not_reported")
		XCTAssertEqual(quotaResetLabel(explicitlyMissing, now: now), WidgetCopy.text("Reset unknown"))
		XCTAssertNil(quotaTimeLeft(explicitlyMissing, now: now))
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

	func testDiscardedAntigravitySlotCanShowOnlyCurrentNewLogin() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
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
				XCTAssertEqual(entries[0].date, now)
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
					XCTAssertEqual(login?.email, acceptsNew ? "n***w@example.test" : nil)
					if let login { XCTAssertTrue(login.associationUnconfirmed) }
				}
			}
		}
	}
}

// MARK: quota-stability — authorized publication, stopped App and prepared entries

extension WidgetTimelineTests {
	/// What one entry shows of a client, apart from what the clock alone changes.
	private struct Shown: Equatable {
		var email: String?
		var plan: String?
		var percents: [Double?]
		var confirmed: Bool?
		var reason: DesktopQuotaContextV1.Reason?

		static func withdrawn(_ reason: DesktopQuotaContextV1.Reason) -> Self { .init(percents: [], confirmed: false, reason: reason) }
	}

	private func shown(_ entry: AgentDeckWidgetEntry, _ client: QuotaWidgetClient = .codex, family: WidgetFamily = .systemLarge) throws -> Shown {
		let model = entry.surfaceModel
		let slot = try XCTUnwrap(model.presentedQuotaClients(family: family).first { $0.id == client.rawValue })
		return Shown(
			email: model.quotaLogin(slot, family: family)?.email, plan: model.quotaPlan(slot, family: family),
			percents: slot.windows.map(\.usedPercent), confirmed: slot.record?.attributionConfirmed,
			reason: slot.record?.quotaContext.value?.reason
		)
	}

	private func states(_ entry: AgentDeckWidgetEntry, _ client: QuotaWidgetClient = .codex) throws -> [QuotaWindowState?] {
		let model = entry.surfaceModel
		let slot = try XCTUnwrap(model.presentedQuotaClients(family: .systemLarge).first { $0.id == client.rawValue })
		return slot.windows.map { slot.record?.state(of: $0, now: model.now) }
	}

	private func minutes(_ entries: [AgentDeckWidgetEntry], from start: Date) -> [Double] {
		entries.map { $0.date.timeIntervalSince(start) / 60 }
	}

	private var signedA: Shown { Shown(email: "a***e@example.test", plan: "Plus", percents: [82, 57], confirmed: true) }

	/// Quit, or asleep with the lid closed: nothing but the clock moves, and the
	/// sign-in's own ten-minute deadline has long passed.
	func testAStoppedAppKeepsTheAccountPlanFiguresAndMarks() async throws {
		let group = try QuotaWidgetGroup(self)
		let failing = QuotaClientSpecimen(windows: [
			.init(key: "five_hour", used: 24, readAt: -1, resets: 5000, attributed: false),
			.init(key: "seven_day", minutes: 10080, used: 65, readAt: -5, resets: 5000, attributed: false, last: true),
		], failure: "parse_failed")
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed, "claude": failing]), generation: 1)
		await app.pauseQuotaDelivery()
		let files = try group.files()
		let configuration = quotaIntent(.codex, .claude)
		let unsigned = Shown(percents: [24, 65], confirmed: false)
		var passed = 0.0
		for (minute, codex) in [
			(0.0, [nil, nil]), (10.5, [nil, nil]), (11, [.pending, nil]), (61, [.pending, nil]),
			(111, [.pending, .expired]), (1500, [.pending, .expired]), (2880, [.pending, .pending]),
		] as [(Double, [QuotaWindowState?])] {
			group.pass(minutes: minute - passed)
			passed = minute
			// `snapshot(for:in:)` and `timeline(for:in:)` add nothing to these.
			let timeline = group.provider().timeline(configuration: configuration, family: .systemLarge)
			for entry in [group.provider().entry(configuration: configuration), try XCTUnwrap(timeline.entries.first)] {
				XCTAssertEqual(entry.date, group.now)
				XCTAssertEqual(try shown(entry), signedA, "minute \(minute)")
				XCTAssertEqual(try states(entry), codex, "minute \(minute)")
				XCTAssertEqual(try shown(entry, .claude), unsigned, "minute \(minute)")
				XCTAssertEqual(try states(entry, .claude), [nil, .last], "minute \(minute)")
				XCTAssertEqual(entry.surfaceModel.quotaFooterReadingTime(family: .systemLarge).observedAt, quotaStamp(-9))
			}
			for entry in timeline.entries {
				XCTAssertEqual(try shown(entry), signedA)
				XCTAssertEqual(try shown(entry, .claude), unsigned)
			}
		}
		XCTAssertEqual(try group.files(), files, "a reader changes nothing")
	}

	func testPreparedEntriesReachPastTenMinutesAndChangeOnlyTimeFacts() async throws {
		let group = try QuotaWidgetGroup(self)
		_ = await group.app().publish(try group.snapshot(["codex": .signed]), generation: 1)
		let provider = group.provider()
		for family in WidgetLayoutContract.quotaFamilies {
			let entries = provider.timeline(configuration: quotaIntent(.codex, .some(.none)), family: family).entries
			let first = try XCTUnwrap(entries.first)
			let steps = WidgetTimelinePolicy.readingAgeMinutes
			XCTAssertEqual(minutes(entries, from: group.now), Set([0, 11, 111, 2880] + steps).sorted(), "\(family)")
			for entry in entries {
				// Not one figure, name or mark of the publication differs.
				XCTAssertEqual(entry.quota, first.quota)
				XCTAssertEqual(entry.outcome, first.outcome)
				let minute = entry.date.timeIntervalSince(first.date) / 60
				let expected: [QuotaWindowState?] = [minute < 11 ? nil : .pending, minute < 111 ? nil : minute < 2880 ? .expired : .pending]
				XCTAssertEqual(try states(entry), expected, "\(family) minute \(minute)")
			}
			let ages = entries.prefix(7).map {
				WidgetCopy.quotaReadingAge($0.surfaceModel.quotaFooterReadingTime(family: .systemLarge), now: $0.surfaceModel.now)
			}
			XCTAssertEqual(ages, [9, 10, 11, 12, 13, 14, 19].map { WidgetCopy.format("%lld min ago", [Int64($0)]) })
		}
	}

	/// The mark needs a plan that existed before the App stopped, and the
	/// client's own failure says it for every row.
	func testOnlyAPlannedRoundExpiresAndAFailedClientDoesNotExpireRowByRow() async throws {
		let group = try QuotaWidgetGroup(self)
		let plain = QuotaClientSpecimen(windows: [
			.init(key: "codex", used: 20, resets: nil), .init(key: "codex_secondary", minutes: 10080, used: 30, resets: nil, expectedAt: 5, interval: 5),
		])
		var failed = plain
		failed.failure = "probe_failed"
		_ = await group.app().publish(try group.snapshot(["codex": plain, "claude": failed]), generation: 1)
		let entries = group.provider().timeline(configuration: quotaIntent(.codex, .claude), family: .systemLarge).entries
		XCTAssertGreaterThan(try XCTUnwrap(entries.last).date, group.now.addingTimeInterval(3600))
		for entry in entries {
			let due = entry.date >= group.now.addingTimeInterval(600)
			XCTAssertEqual(try states(entry), [nil, due ? .expired : nil])
			XCTAssertEqual(try states(entry, .claude), [nil, nil])
		}
	}

	func testAnActualUnconfirmedPublicationRemovesTheNameAndKeepsTheFigures() async throws {
		let group = try QuotaWidgetGroup(self)
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
		XCTAssertEqual(try shown(group.provider().entry()), signedA)
		group.run(seconds: 60)
		var unproven = QuotaClientSpecimen.signed
		unproven.windows[1].attributed = false
		_ = await app.publish(try group.snapshot(["codex": unproven]), generation: 2)
		let entry = group.provider().entry()
		XCTAssertEqual(try shown(entry), Shown(percents: [82, 57], confirmed: false))
		XCTAssertTrue(entry.surfaceModel.quotaNeedsAttribution(entry.surfaceModel.presentedQuotaClients(family: .systemLarge)[0]))
		XCTAssertEqual(entry.surfaceModel.quotaFooterReadingTime(family: .systemLarge).observedAt, quotaStamp(-9), "the reading keeps its own time")
	}

	/// The App withdraws after the Widget read everything and before its last
	/// check: no result, prepared entries included, may hold the old windows.
	func testAWithdrawalBeforeTheFinalCheckLeavesNoOldWindow() async throws {
		for reason in [DesktopQuotaWithdrawalV1.Reason.contextChanged, .signedOut, .identityKeyReset] {
			let group = try QuotaWidgetGroup(self)
			_ = await group.app().publish(try group.snapshot(["codex": .signed, "claude": .init(windows: [.init(key: "five_hour", used: 24)])]), generation: 1)
			let store = group.store
			let provider = group.provider(beforeFinalCheck: {
				_ = store.withdrawQuota(["codex": .init(reason: reason)], settings: nil)
			})
			let expected = Shown.withdrawn(try XCTUnwrap(.init(rawValue: reason.rawValue)))
			XCTAssertEqual(try shown(provider.entry()), expected)
			let again = try QuotaWidgetGroup(self)
			_ = await again.app().publish(try again.snapshot(["codex": .signed, "claude": .init(windows: [.init(key: "five_hour", used: 24)])]), generation: 1)
			let second = again.store
			let timeline = again.provider(beforeFinalCheck: {
				_ = second.withdrawQuota(["codex": .init(reason: reason)], settings: nil)
			}).timeline(configuration: quotaIntent(.codex, .claude), family: .systemLarge)
			for entry in timeline.entries {
				XCTAssertEqual(try shown(entry), expected)
				XCTAssertEqual(try shown(entry, .claude).percents, [24], "the other client stands")
			}
		}
	}

	/// A result sealed before the withdrawal may still be handed over or redrawn
	/// by the system. That is the delivery lag: it cannot be recalled, and every
	/// request made after the withdrawal is empty.
	func testAResultSealedBeforeAWithdrawalIsReplacedByTheNextRequest() async throws {
		let group = try QuotaWidgetGroup(self)
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
		let sealed = group.provider().timeline(family: .systemLarge)
		let reloads = group.quotaReloads
		await app.withdrawQuota(["codex": .contextChanged])
		XCTAssertEqual(group.quotaReloads, reloads + 1, "a replacement is requested at once")
		XCTAssertEqual(try shown(XCTUnwrap(sealed.entries.last)), signedA, "late delivery and redraws repeat the sealed copy")
		let next = group.provider().timeline(family: .systemLarge)
		for entry in [group.provider().entry()] + next.entries { XCTAssertEqual(try shown(entry), .withdrawn(.contextChanged)) }
	}

	func testAnInterruptedSameAccountUpdateReadsTheWholeOldPublicationUntilItIsRefused() async throws {
		let group = try QuotaWidgetGroup(self)
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
		let first = group.provider().entry()
		var newer = QuotaClientSpecimen.signed
		(newer.windows[0].used, newer.windows[1].used, newer.sequence) = (91, 60, 6)
		// The new draft is written; the process ends before the switch.
		group.fail { $0 == .writeReceipts(.approval) }
		_ = await app.publish(try group.snapshot(["codex": newer]), generation: 2)
		XCTAssertEqual(group.provider().entry().quota, first.quota)
		for entry in group.provider().timeline(family: .systemLarge).entries { XCTAssertEqual(try shown(entry), signedA) }
		group.fail { _ in false }
		await app.withdrawQuota(["codex": .identityKeyReset])
		for entry in [group.provider().entry()] + group.provider().timeline(family: .systemLarge).entries {
			XCTAssertEqual(try shown(entry), .withdrawn(.identityKeyReset), "neither the old nor the unfinished draft returns")
		}
	}

	func testPausedReadingShowsNoOldFigure() async throws {
		let group = try QuotaWidgetGroup(self)
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
		_ = await app.publish(try group.snapshot(["codex": .init(withdrawn: "probe_disabled")]), generation: 2)
		let slot = group.provider().entry().surfaceModel.presentedQuotaClients(family: .systemLarge)[0]
		XCTAssertEqual(slot.status, .notRead)
		XCTAssertEqual(slot.windows, [])
	}

	/// Only a withdrawal that was started and could not be written runs a clock,
	/// and only an explicit mark hides the figures.
	func testAnExplicitTenMinuteMarkRefusesBothRequests() async throws {
		let group = try QuotaWidgetGroup(self)
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
		group.fail {
			switch $0 {
			case .writeReceipts(.withdrawal), .removeDraft: true
			default: false
			}
		}
		await app.withdrawQuota(["codex": .contextChanged])
		func read() throws -> [Shown] {
			try ([group.provider().entry()] + group.provider().timeline(family: .systemLarge).entries).map { try shown($0) }
		}
		XCTAssertEqual(Set(try read().map(\.percents)), [[82, 57]], "failing alone is no signal")
		for _ in 0 ..< 19 {
			group.run(seconds: 30)
			await app.retryQuotaWithdrawals()
		}
		XCTAssertEqual(Set(try read().map(\.percents)), [[82, 57]], "9 min 30 s")
		group.run(seconds: 30)
		await app.retryQuotaWithdrawals()
		XCTAssertEqual(Set(try read().map(\.percents)), [[]])
		XCTAssertNil(try read()[0].email)
		// Silence for as long as it likes is not that mark.
		let quiet = try QuotaWidgetGroup(self)
		_ = await quiet.app().publish(try quiet.snapshot(["codex": .signed]), generation: 1)
		quiet.run(seconds: 86400)
		XCTAssertEqual(try shown(quiet.provider().entry()), signedA)
	}

	func testWakingWorksWhoeverRunsFirst() async throws {
		var other = QuotaClientSpecimen(windows: [.init(key: "codex", used: 12, readAt: 90, resets: 300)], email: "b***b@example.test", plan: "Pro 100")
		other.generation = 2
		for widgetFirst in [true, false] {
			for sameAccount in [true, false] {
				let group = try QuotaWidgetGroup(self)
				let app = group.app()
				_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
				await app.pauseQuotaDelivery()
				group.pass(minutes: 90)
				if widgetFirst { XCTAssertEqual(try shown(group.provider().entry()), signedA, "the last valid publication still stands") }
				let reloads = group.quotaReloads
				await app.resumeQuotaDelivery()
				let next = try group.snapshot(["codex": sameAccount ? .signed : other], signedUntil: 100)
				_ = await app.publish(next, generation: 2)
				if sameAccount {
					XCTAssertEqual(group.quotaReloads, reloads + 1, "the first figures after waking are fetched once, though equal")
					_ = await app.publish(next, generation: 3)
					XCTAssertEqual(group.quotaReloads, reloads + 1)
				} else {
					XCTAssertGreaterThan(group.quotaReloads, reloads)
				}
				let expected = sameAccount ? signedA : Shown(email: "b***b@example.test", plan: "Pro 100", percents: [12], confirmed: true)
				for entry in [group.provider().entry()] + group.provider().timeline(family: .systemLarge).entries {
					XCTAssertEqual(try shown(entry), expected)
				}
			}
		}
	}

	/// Between the refusal of the old account and the new account's figures the
	/// Widget has neither.
	func testAnotherAccountShowsNothingOfTheOldOneInBetween() async throws {
		let group = try QuotaWidgetGroup(self)
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
		let between = Mutex([AgentDeckWidgetEntry]())
		group.fail { operation in
			if operation == .writeDraft(client: "codex") { between.withLock { $0.append(group.provider().entry()) } }
			return false
		}
		var other = QuotaClientSpecimen(windows: [.init(key: "codex", used: 12)], email: "b***b@example.test")
		other.generation = 2
		_ = await app.publish(try group.snapshot(["codex": other]), generation: 2)
		let seen = between.withLock { $0 }
		XCTAssertEqual(seen.count, 1)
		for entry in seen { XCTAssertEqual(try shown(entry), .withdrawn(.contextChanged)) }
		XCTAssertEqual(try shown(group.provider().entry()).percents, [12])
	}

	func testDamagedOrMissingFilesNeverBringBackFigures() async throws {
		func unavailable(_ group: QuotaWidgetGroup, _ context: String) throws {
			for entry in [group.provider().entry()] + group.provider().timeline(family: .systemLarge).entries {
				let slot = try XCTUnwrap(entry.surfaceModel.presentedQuotaClients(family: .systemLarge).first)
				XCTAssertEqual(slot.windows, [], context)
				XCTAssertNil(entry.surfaceModel.quotaLogin(slot, family: .systemLarge), context)
				XCTAssertEqual(slot.status, .unavailable, context)
			}
		}
		let missing = try QuotaWidgetGroup(self)
		XCTAssertEqual(missing.provider().entry().outcome, .failed(.missing))
		try unavailable(missing, "no App Group")

		for (name, damage) in [
			(AppGroupQuotaFile.receipts, Data("{".utf8)), (AppGroupQuotaFile.receipts, nil),
			(AppGroupQuotaFile.receipts, Data(#"{"format_version":2,"reading":true,"clients":{}}"#.utf8)),
			("draft", Data("{".utf8)), ("draft", nil), (AppGroupQuotaFile.lock, nil),
		] as [(String, Data?)] {
			let group = try QuotaWidgetGroup(self)
			_ = await group.app().publish(try group.snapshot(["codex": .signed]), generation: 1)
			let draft = try XCTUnwrap(group.files().keys.first { $0.hasPrefix(AppGroupQuotaFile.draftPrefix + "codex") })
			let url = group.directory.appendingPathComponent(name == "draft" ? draft : name)
			if let damage {
				let handle = try FileHandle(forWritingTo: url)
				try handle.truncate(atOffset: 0)
				try handle.write(contentsOf: damage)
				try handle.close()
			} else {
				try FileManager.default.removeItem(at: url)
			}
			try unavailable(group, "\(name) \(damage == nil ? "removed" : "damaged")")
		}
	}

	/// The file with the other domains also has a quota slot for older
	/// extensions. Beside a publication, usable or not, it is never read.
	func testTheOldQuotaSlotIsNotShownBesideAPublicationAndTheOldFileCannotHideAuthorizedQuota() async throws {
		let group = try QuotaWidgetGroup(self)
		_ = await group.app().publish(try group.snapshot(["codex": .signed]), generation: 1)
		let url = group.directory.appendingPathComponent(WidgetSnapshotReader.fileName)
		var old = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
		let legacy = try identityWidgetFixture()
		XCTAssertFalse(legacy.subscription.clients.allSatisfy(\.windows.isEmpty))
		old["subscription"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(legacy.subscription))
		try JSONSerialization.data(withJSONObject: old).write(to: url)
		let entry = group.provider().entry()
		XCTAssertEqual(try shown(entry), signedA)
		XCTAssertEqual(entry.snapshot?.subscription, .unavailable)
		XCTAssertEqual(try XCTUnwrap(entry.surfaceModel.presentedQuotaClients(family: .systemLarge).dropFirst().first).status, .notSelected)

		// Any other Widget fails with an unreadable file; quota stands apart.
		try Data("{".utf8).write(to: url)
		for entry in [group.provider().entry()] + group.provider().timeline(family: .systemLarge).entries {
			XCTAssertEqual(entry.outcome, .failed(.unreadable(category: .decode)))
			XCTAssertEqual(try shown(entry), signedA)
			XCTAssertNil(entry.surfaceModel.loadFailure)
			XCTAssertEqual(entry.surfaceModel.surface, .data)
		}

		try JSONSerialization.data(withJSONObject: old).write(to: url)
		try group.write(Data("{".utf8), to: AppGroupQuotaFile.receipts)
		let slots = group.provider().entry().surfaceModel.presentedQuotaClients(family: .systemLarge)
		XCTAssertEqual(slots.map(\.status), [.unavailable, .unavailable])
		XCTAssertEqual(slots.flatMap(\.windows), [])
	}

	/// Upgraded, and the new App not started yet: the figures the old one left
	/// stand at every size, and only time moves them.
	func testTheFiguresOfTheOldAppStandUntilTheFirstPublication() async throws {
		let group = try QuotaWidgetGroup(self)
		try group.writeOldSnapshot(["codex": .signed])
		let before = try group.files()
		XCTAssertEqual(Set(before.keys), [WidgetSnapshotReader.fileName])
		var passed = 0.0
		// The sign-in's deadline is minute 10. Without a plan nothing expires.
		for (minute, expected) in [(0.0, [nil, nil]), (10.5, [nil, nil]), (11, [.pending, nil]), (1500, [.pending, nil]), (2880, [.pending, .pending])] as [(Double, [QuotaWindowState?])] {
			group.pass(minutes: minute - passed)
			passed = minute
			for family in WidgetLayoutContract.quotaFamilies {
				let timeline = group.provider().timeline(configuration: quotaIntent(.codex, .some(.none)), family: family)
				for entry in [group.provider().entry(configuration: quotaIntent(.codex, .some(.none))), try XCTUnwrap(timeline.entries.first)] {
					XCTAssertEqual(try states(entry), expected, "\(family) minute \(minute)")
				}
				for entry in [group.provider().entry()] + timeline.entries {
					let seen = try shown(entry, family: family)
					XCTAssertEqual(seen.percents, [82, 57], "\(family) minute \(minute)")
					XCTAssertEqual(seen.email, "a***e@example.test", "\(family) minute \(minute)")
					XCTAssertEqual(seen.plan, family == .systemMedium ? nil : "Plus", "\(family) minute \(minute)")
					XCTAssertEqual(entry.snapshot?.subscription, .unavailable, "no other Widget sees them")
				}
			}
		}
		XCTAssertEqual(try group.files(), before, "a reader changes nothing")

		// A started App that has said nothing yet leaves only its writer lock.
		var app = group.app()
		await app.retryQuotaWithdrawals()
		XCTAssertEqual(try group.files().count, 2)
		XCTAssertEqual(try shown(group.provider().entry()).percents, [82, 57])

		// It keeps the other domains up to date before it has any quota, and
		// after a restart too. The file is then newer than the sign-in's deadline.
		let unread = try group.snapshot([:]).replacingSubscription(.unavailable)
		let standing = try WidgetLayoutContract.quotaFamilies.map { try shown(group.provider().entry(), family: $0) }
		for generation in 1 ... 4 {
			if generation == 3 { app = group.app() }
			_ = await app.publish(try unread.dated(group.now), generation: UInt64(generation))
			let file = try XCTUnwrap(group.files()[WidgetSnapshotReader.fileName])
			XCTAssertNotEqual(file, before[WidgetSnapshotReader.fileName])
			XCTAssertEqual(try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: file).generatedAt, ISO8601DateFormatter().string(from: group.now))
			for (family, before) in zip(WidgetLayoutContract.quotaFamilies, standing) {
				for entry in [group.provider().entry()] + group.provider().timeline(family: family).entries {
					XCTAssertEqual(try shown(entry, family: family), before, "\(family) write \(generation)")
					XCTAssertEqual(before.email, "a***e@example.test")
				}
			}
			group.pass(minutes: 5)
		}

		var first = QuotaClientSpecimen.signed
		(first.windows[0].used, first.windows[1].used) = (91, 60)
		let reloads = group.quotaReloads
		_ = await app.publish(try group.snapshot(["codex": first], signedUntil: 4000), generation: 5)
		XCTAssertEqual(try shown(group.provider().entry()).percents, [91, 60])
		XCTAssertEqual(group.quotaReloads, reloads + 1)

		// That publication emptied the old slot, so losing every new file
		// does not bring the old figures back either.
		for name in try group.files().keys where name != WidgetSnapshotReader.fileName {
			try FileManager.default.removeItem(at: group.directory.appendingPathComponent(name))
		}
		XCTAssertEqual(try shown(group.provider().entry()), Shown(percents: []))
		_ = await group.app().publish(try unread.dated(group.now), generation: 1)
		XCTAssertEqual(try shown(group.provider().entry()), Shown(percents: []))
	}

	/// The App's first attempt to publish fails at any step.
	func testAFailedFirstPublicationLeavesTheOldFiguresStanding() async throws {
		for step in ["draft", "receipts"] {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot(["codex": .signed])
			group.fail {
				switch $0 {
				case .writeDraft: step == "draft"
				case .writeReceipts(.approval): step == "receipts"
				default: false
				}
			}
			var first = QuotaClientSpecimen.signed
			(first.windows[0].used, first.windows[1].used) = (91, 60)
			let next = try group.snapshot(["codex": first, "claude": .init(), "antigravity": .init()])
			let app = group.app()
			for generation in 1 ... 2 {
				_ = await app.publish(next, generation: UInt64(generation))
				XCTAssertFalse(group.store.authorizedQuota()?.decided.contains("codex") == true, step)
				XCTAssertEqual(try shown(group.provider().entry()).percents, [82, 57], "\(step) \(generation)")
			}
			group.fail { _ in false }
			_ = await app.publish(next, generation: 3)
			XCTAssertEqual(try shown(group.provider().entry()).percents, [91, 60], step)
		}
	}

	/// Whatever the new App decided, and whether or not it can still be read.
	/// What a first publication leaves when it fails is not a decision.
	func testOldFiguresNeverReturnOnceTheNewAppPublishedOrRefusedAnything() async throws {
		func nothingOld(_ group: QuotaWidgetGroup, _ context: String) throws {
			for family in WidgetLayoutContract.quotaFamilies {
				for entry in [group.provider().entry()] + group.provider().timeline(family: family).entries {
					let seen = try shown(entry, family: family)
					XCTAssertEqual(seen.percents, [], "\(context) \(family)")
					XCTAssertNil(seen.email, "\(context) \(family)")
				}
			}
		}
		// Each file of a publication, on its own beside an untouched old one:
		// only the receipts say that anything was decided.
		let published = try QuotaWidgetGroup(self)
		_ = await published.app().publish(try published.snapshot(["codex": .signed]), generation: 1)
		let files = try published.files().filter { $0.key.hasPrefix("quota-") && $0.key != "quota-writer-v1.lock" }
		XCTAssertEqual(files.count, 4, "\(files.keys.sorted())")
		for (name, bytes) in files {
			for damaged in [false, true] {
				let group = try QuotaWidgetGroup(self)
				try group.writeOldSnapshot(["codex": .signed])
				try group.write(damaged ? Data("{".utf8) : bytes, to: name)
				if name == AppGroupQuotaFile.receipts { try nothingOld(group, "receipts damaged \(damaged)") }
				else { XCTAssertEqual(try shown(group.provider().entry()).percents, [82, 57], "\(name) damaged \(damaged)") }
			}
		}

		// Published, and its draft lost before the old file was replaced. The
		// client that was not read yet keeps its figures.
		let source = try QuotaWidgetGroup(self)
		try source.writeOldSnapshot(["codex": .signed, "claude": .signed])
		_ = await source.app().publish(try source.snapshot(["codex": Self.fresh, "claude": Self.unread, "antigravity": .init()]), generation: 1)
		let lost = try QuotaWidgetGroup(self)
		try lost.writeOldSnapshot(["codex": .signed, "claude": .signed])
		for (name, bytes) in try source.files() where name.hasPrefix("quota-") && AppGroupQuotaFile.publicationID(ofDraft: name) == nil {
			try lost.write(bytes, to: name)
		}
		try nothingOld(lost, "draft lost")
		XCTAssertEqual(try figures(lost)["claude"], [82, 57])

		// Refused before anything was published.
		let refused = try QuotaWidgetGroup(self)
		try refused.writeOldSnapshot(["codex": .signed])
		_ = await refused.app().withdrawQuota(["codex": .signedOut])
		XCTAssertEqual(try shown(refused.provider().entry()), .withdrawn(.signedOut))
		try nothingOld(refused, "refused")

		// A refusal that could not be written, before and after another client
		// was published.
		for published in [false, true] {
			let failing = try QuotaWidgetGroup(self)
			try failing.writeOldSnapshot(["codex": .signed, "claude": .signed])
			if published {
				_ = await failing.app().publish(try failing.snapshot(["codex": Self.unread, "claude": Self.fresh, "antigravity": .init()]), generation: 1)
				XCTAssertEqual(try shown(failing.provider().entry()).percents, [82, 57])
			}
			failing.fail { if case .writeReceipts = $0 { true } else { false } }
			_ = await failing.app().withdrawQuota(["codex": .signedOut])
			XCTAssertEqual(try failing.files().keys.contains(AppGroupQuotaFile.receipts), published)
			try nothingOld(failing, "refusal not written, another published \(published)")
		}
	}

	func testAnOldFileThatCannotBeReadShowsNoFigures() throws {
		let source = try QuotaWidgetGroup(self)
		try source.writeOldSnapshot(["codex": .signed])
		let bytes = try XCTUnwrap(source.files()[WidgetSnapshotReader.fileName])
		var next = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? [String: Any])
		next["schema_version"] = 2
		var without = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? [String: Any])
		without["subscription"] = nil
		for (context, file) in try [("damaged", bytes.dropLast(40)), ("another version", JSONSerialization.data(withJSONObject: next)),
			("no quota section", JSONSerialization.data(withJSONObject: without))] {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldFile(file)
			for entry in [group.provider().entry()] + group.provider().timeline(family: .systemLarge).entries {
				XCTAssertEqual(try shown(entry), Shown(percents: []), context)
				XCTAssertEqual(entry.surfaceModel.surface == .data, false, context)
			}
		}
	}

	/// The App starts while the old figures are being read.
	func testTheFirstDecisionOvertakesOldFiguresAlreadyRead() async throws {
		for refuses in [true, false] {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot(["codex": .signed])
			let app = group.app()
			var first = QuotaClientSpecimen.signed
			(first.windows[0].used, first.windows[1].used) = (91, 60)
			let next = try group.snapshot(["codex": first])
			let checks = Mutex(0)
			let provider = group.provider(beforeFinalCheck: {
				guard checks.withLock({ $0 += 1; return $0 }) == 1 else { return }
				let done = DispatchSemaphore(value: 0)
				Task.detached {
					if refuses { _ = await app.withdrawQuota(["codex": .signedOut]) } else { _ = await app.publish(next, generation: 1) }
					done.signal()
				}
				done.wait()
			})
			XCTAssertEqual(try shown(provider.entry()).percents, refuses ? [] : [91, 60])
			XCTAssertEqual(checks.withLock { $0 }, 2)
		}
	}

	/// The old App left the judgement of a sign-in to its Widget. A confirmed one
	/// that held when it last wrote is shown and no longer ends with time.
	func testTheOldSignInStandsWithoutADeadlineOrNotAtAll() async throws {
		func signed(_ client: QuotaWidgetClient, signedUntil: Double = 10, percents: [Double] = [82, 57], edit: (inout [String: Any]) -> Void = { _ in }) async throws
			-> (email: String?, plan: String?, unconfirmed: Bool) {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot([client.rawValue: .signed], signedUntil: 10) { clients in
				var identity = clients[0]["identity"] as? [String: Any] ?? [:]
				identity["current_until"] = quotaStamp(signedUntil)
				clients[0]["identity"] = identity
				edit(&clients[0])
			}
			group.pass(minutes: 300)
			func read() throws -> (email: String?, plan: String?, unconfirmed: Bool) {
				let model = group.provider().entry(configuration: quotaIntent(client, .some(.none))).surfaceModel
				let slot = try XCTUnwrap(model.presentedQuotaClients(family: .systemLarge).first)
				XCTAssertEqual(slot.windows.map(\.usedPercent), percents)
				let login = model.quotaLogin(slot, family: .systemLarge)
				if let login { XCTAssertEqual(login.associationUnconfirmed, percents.isEmpty) }
				return (login?.email, model.quotaPlan(slot, family: .systemLarge), model.quotaNeedsAttribution(slot))
			}
			// The new App writing the other domains changes nothing about it.
			let before = try read()
			_ = await group.app().publish(try group.snapshot([:]).replacingSubscription(.unavailable).dated(group.now), generation: 1)
			let after = try read()
			XCTAssertTrue(before == after, "\(client): \(before) became \(after)")
			return after
		}
		func identity(_ key: String, _ value: Any) -> (inout [String: Any]) -> Void {
			{ client in
				var identity = client["identity"] as? [String: Any] ?? [:]
				identity[key] = value
				client["identity"] = identity
			}
		}
		// The sign-in's own plan stands in for a missing one.
		let borrowed: (inout [String: Any]) -> Void = { client in
			client["plan_display"] = NSNull()
			identity("plan_display", ["state": "known", "short_name": "Pro"])(&client)
		}
		let email = "a***e@example.test"
		for client in QuotaWidgetClient.allCases where client != .unrecognized {
			let confirmed = try await signed(client)
			XCTAssertTrue(confirmed == (email, "Plus", false), "\(client): \(confirmed)")
			let own = try await signed(client, edit: borrowed)
			XCTAssertTrue(own == (email, "Pro", false), "\(client): \(own)")

			// The account is not confirmed: neither its name nor a plan, and the
			// figures say so.
			let unproven: [(String, Double, (inout [String: Any]) -> Void)] = [
				("not linked", 10, identity("quota_association", "unconfirmed")),
				("link unknown", 10, identity("quota_association", NSNull())),
				("not attributed", 10, { $0["attribution_confirmed"] = false }),
				("no longer current when written", 0, { _ in }),
				("no longer current, with its own plan", 0, borrowed),
				("undated", 10, identity("current_until", NSNull())),
				("not current", 10, identity("freshness", "last_read")),
				("not identified", 10, identity("state", "unknown")),
			]
			for (context, until, edit) in unproven {
				let seen = try await signed(client, signedUntil: until, edit: edit)
				XCTAssertTrue(seen == (nil, nil, true), "\(client) \(context): \(seen)")
			}
			// Before sign-ins were read, the confirmation was all there was.
			let unnamed = try await signed(client) { $0["identity"] = NSNull() }
			XCTAssertTrue(unnamed == (nil, "Plus", false), "\(client): \(unnamed)")

			// A new sign-in the old App showed instead of discarded figures.
			let discarded: (inout [String: Any]) -> Void = { client in
				(client["windows"], client["quota_context"]) = ([Any](), ["reason": "context_changed"])
			}
			let new = try await signed(client, percents: [], edit: discarded)
			XCTAssertTrue(new == (email, nil, false), "\(client): \(new)")
			let late = try await signed(client, signedUntil: 0, percents: [], edit: discarded)
			XCTAssertNil(late.email, "\(client)")
			let bare = try await signed(client, percents: []) { $0["windows"] = [Any]() }
			XCTAssertNil(bare.email, "\(client): the old App showed no sign-in without figures or a reason")
		}
	}

	// MARK: Whose old figures stand, and until when

	private static let trio = [QuotaWidgetClient.codex, .claude, .antigravity]
	/// The same sign-in as `signed`, with one new figure.
	private static let fresh: QuotaClientSpecimen = {
		var value = QuotaClientSpecimen.signed
		value.windows[0].used = 91
		return value
	}()
	/// The same sign-in, and no reading yet.
	private static let unread = QuotaClientSpecimen(email: "a***e@example.test", plan: "Plus")

	/// Both requests show the same figures of each client.
	private func figures(_ group: QuotaWidgetGroup) throws -> [String: [Double?]] {
		let entry = group.provider().entry(configuration: quotaIntent(.codex, .claude))
		for next in group.provider().timeline(configuration: quotaIntent(.codex, .claude), family: .systemLarge).entries {
			XCTAssertEqual(next.quota, entry.quota)
			XCTAssertEqual(next.quotaCarriedOver, entry.quotaCarriedOver)
		}
		for client in [QuotaWidgetClient.codex, .claude] {
			XCTAssertEqual(try shown(entry, client).percents, entry.quota?.recordsWithFigures[client.rawValue]?.windows.map(\.usedPercent) ?? [])
		}
		return Dictionary(uniqueKeysWithValues: Self.trio.map { client in
			(client.rawValue, entry.quota?.recordsWithFigures[client.rawValue]?.windows.map(\.usedPercent) ?? [])
		})
	}

	func testCodexKeepsItsOldFiguresUntilItIsDecidedItself() async throws { try await checkOldFigures(of: .codex) }
	func testClaudeKeepsItsOldFiguresUntilItIsDecidedItself() async throws { try await checkOldFigures(of: .claude) }
	func testAntigravityKeepsItsOldFiguresUntilItIsDecidedItself() async throws { try await checkOldFigures(of: .antigravity) }

	/// The table: one client against everything that can happen to it or to the
	/// other two. It keeps its old figures until its own first figures or its own
	/// refusal, whatever happens to its peers.
	private func checkOldFigures(of client: QuotaWidgetClient) async throws {
		let old: [Double?] = [82, 57], new: [Double?] = [91, 57], none: [Double?] = []
		var other = Self.fresh
		other.email = "z***z@example.test"
		let otherUnread = QuotaClientSpecimen(email: other.email, plan: "Plus")
		let refused = QuotaClientSpecimen(withdrawn: "signed_out")
		let nothing: @Sendable (AppGroupQuotaOperation) -> Bool = { _ in false }
		let drafts: @Sendable (AppGroupQuotaOperation) -> Bool = { if case .writeDraft = $0 { true } else { false } }
		let approval: @Sendable (AppGroupQuotaOperation) -> Bool = { $0 == .writeReceipts(.approval) }
		let refusal: @Sendable (AppGroupQuotaOperation) -> Bool = { $0 == .writeReceipts(.withdrawal) }
		// A client without a specimen is not selected.
		let table: [(event: String, own: QuotaClientSpecimen?, peers: QuotaClientSpecimen?, fails: @Sendable (AppGroupQuotaOperation) -> Bool, ownShown: [Double?], peersShown: [Double?])] = [
			("its first figures", Self.fresh, Self.unread, nothing, new, old),
			("its first return without figures", Self.unread, Self.unread, nothing, old, old),
			("its refusal", refused, Self.unread, nothing, none, old),
			("the others' first figures", Self.unread, Self.fresh, nothing, old, new),
			("the others' refusal", Self.unread, refused, nothing, old, none),
			("another account, with figures", other, Self.unread, nothing, new, old),
			("another account, without figures", otherUnread, Self.unread, nothing, none, old),
			("another account of the others", Self.unread, otherUnread, nothing, old, none),
			("no draft can be written", Self.fresh, Self.unread, drafts, old, old),
			("no approval can be written", Self.fresh, Self.unread, approval, old, old),
			("no draft can be written, the others are refused", Self.fresh, refused, drafts, old, none),
			("no draft can be written, another account", other, Self.unread, drafts, none, old),
			("no refusal can be written", refused, Self.unread, refusal, none, old),
			("no refusal can be written, another account", otherUnread, Self.unread, refusal, none, old),
			("only it is selected", Self.fresh, nil, nothing, new, none),
			("only it is selected and not read", Self.unread, nil, nothing, old, none),
			("only it is selected and no draft can be written", Self.fresh, nil, drafts, old, none),
			("only the others are selected", nil, Self.unread, nothing, none, old),
		]
		for row in table {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot(Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, .signed) }))
			group.fail(row.fails)
			var section = [String: QuotaClientSpecimen]()
			for peer in Self.trio { section[peer.rawValue] = peer == client ? row.own : row.peers }
			let next = try group.snapshot(section)
			let expected = Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, $0 == client ? row.ownShown : row.peersShown) })
			// Again after a restart, and when quota cannot be read.
			for time in 1 ... 2 {
				_ = await group.app().publish(next, generation: 1)
				XCTAssertEqual(try figures(group), expected, "\(client) \(row.event), time \(time)")
			}
			_ = await group.app().publish(try group.snapshot([:]).replacingSubscription(.unavailable), generation: 1)
			XCTAssertEqual(try figures(group), expected, "\(client) \(row.event), not readable later")
			// The shared file keeps exactly what still stands.
			let file = try XCTUnwrap(group.files()[WidgetSnapshotReader.fileName])
			let left = try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: file).subscription.recordsWithFigures
			XCTAssertEqual(Set(left.keys), Set(expected.filter { $0.value == old }.keys), "\(client) \(row.event)")

			guard row.own?.windows.isEmpty == false else { continue }
			group.fail(nothing)
			_ = await group.app().publish(next, generation: 1)
			XCTAssertEqual(try figures(group)[client.rawValue], new, "\(client) \(row.event), then written")
		}
	}

	/// Codex is read first; Claude is still signed in and not read yet.
	func testTheFirstFiguresOfOneClientLeaveTheOldOnesOfAnother() async throws {
		let group = try QuotaWidgetGroup(self)
		try group.writeOldSnapshot(["codex": .signed, "claude": .signed])
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": Self.fresh, "claude": Self.unread, "antigravity": .init()]), generation: 1)
		func check(_ claude: [Double?], _ context: String) throws {
			for family in WidgetLayoutContract.quotaFamilies {
				let first = group.provider().entry(configuration: quotaIntent(.codex, .some(.none)))
				XCTAssertEqual(try shown(first, family: family).percents, [91, 57], context)
				let seen = try shown(group.provider().entry(configuration: quotaIntent(.claude, .some(.none))), .claude, family: family)
				XCTAssertEqual(seen.percents, claude, context)
				XCTAssertEqual(seen.email, "a***e@example.test", context)
			}
		}
		try check([82, 57], "one published")
		var claude = Self.fresh
		claude.windows[1].used = 60
		_ = await app.publish(try group.snapshot(["codex": Self.fresh, "claude": claude, "antigravity": .init()]), generation: 2)
		try check([91, 60], "both published")
	}

	/// Only Codex is selected, which refuses the other two at once.
	func testRefusingTheOthersDoesNotEndOldFiguresWhoseFirstDraftFails() async throws {
		for others in [nil, QuotaClientSpecimen()] {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot(["codex": .signed])
			group.fail { if case .writeDraft = $0 { true } else { false } }
			let app = group.app()
			var section = ["codex": Self.fresh]
			(section["claude"], section["antigravity"]) = (others, others)
			let next = try group.snapshot(section)
			_ = await app.publish(next, generation: 1)
			XCTAssertEqual(try figures(group), ["codex": [82, 57], "claude": [], "antigravity": []])
			group.fail { _ in false }
			_ = await app.publish(next, generation: 2)
			XCTAssertEqual(try figures(group), ["codex": [91, 57], "claude": [], "antigravity": []])
		}
	}

	/// The figures of the account signed in before are gone before the shared
	/// file is replaced, and so before anything names the new one.
	func testAnotherSignInEndsTheOldFiguresBeforeTheSharedFileIsWritten() async throws {
		for client in Self.trio {
			for windows in [[], Self.fresh.windows] {
				let group = try QuotaWidgetGroup(self)
				try group.writeOldSnapshot(Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, .signed) }))
				let before = Mutex([AgentDeckWidgetEntry]())
				let app = group.app(beforeCommit: {
					let configuration = quotaIntent(client, .some(.none)), provider = group.provider()
					let entries = [provider.entry(configuration: configuration)] + provider.timeline(configuration: configuration, family: .systemLarge).entries
					before.withLock { $0 = entries }
				})
				var section = Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, Self.unread) })
				// Codex readings have no generation; the others start at one.
				section[client.rawValue] = .init(windows: windows, email: "z***z@example.test", plan: "Plus", generation: client == .codex ? 0 : 1)
				_ = await app.publish(try group.snapshot(section), generation: 1)
				let entries = before.withLock { $0 }
				XCTAssertEqual(entries.count, 2, "both requests, and no later state without figures")
				for entry in entries { XCTAssertEqual(try shown(entry, client), .withdrawn(.contextChanged), "\(client)") }
				let after = try shown(group.provider().entry(configuration: quotaIntent(client, .some(.none))), client)
				XCTAssertEqual(after.email, "z***z@example.test", "\(client)")
				XCTAssertEqual(after.percents, windows.map(\.used), "\(client)")
			}
		}
	}

	/// The other direction of the same moment: an unchanged sign-in, or one that
	/// is not confirmed to be current, ends nothing.
	func testOldFiguresStandBesideTheSameOrAnUnconfirmedSignIn() async throws {
		let edits: [(String, (inout [String: Any]) -> Void)] = [
			("same", { $0["email_masked"] = "a***e@example.test" }),
			("read before", { $0["freshness"] = "last_read" }),
			("unknown", { $0["state"] = "unknown" }),
			("not masked", { $0["email_masked"] = "someone@example.test" }),
		]
		for (context, edit) in edits {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot(["codex": .signed])
			let section = try quotaSection(["codex": .init(email: "z***z@example.test"), "claude": .init(), "antigravity": .init()], identity: edit)
			_ = await group.app().publish(try AppGroupDesktopSnapshotV1(
				envelope: widgetEnvelopeFixture("snapshot-complete").replacingSubscription(section), publicationTime: group.now), generation: 1)
			XCTAssertEqual(try figures(group)["codex"], [82, 57], context)
		}
	}

	// MARK: What the new App learns before a client's first figures

	private typealias Edit = (inout [String: Any]) -> Void

	/// Changes the sign-in a client's record carries.
	private static func identity(_ values: [String: Any]) -> Edit {
		{ client in
			client["identity"] = (client["identity"] as? [String: Any] ?? [:]).merging(values) { $1 }
			if values["state"] != nil { client["attribution_confirmed"] = false }
		}
	}

	/// The account could not be checked, as the producer says it.
	private static func unchecked(_ failure: String, state: String = "unknown") -> Edit {
		identity(["state": state, "freshness": "last_read", "current_until": NSNull(), "quota_association": NSNull(),
			"unknown_reason": failure, "failure": failure, "failure_at": quotaStamp(5), "attempted_at": quotaStamp(5)])
	}

	/// All three clients keep old figures and stay unread; one record is changed.
	private func learnt(_ group: QuotaWidgetGroup, _ client: QuotaWidgetClient, own: QuotaClientSpecimen? = nil, _ edit: Edit) throws -> AppGroupDesktopSnapshotV1 {
		var specimens = Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, Self.unread) })
		specimens[client.rawValue] = own ?? Self.unread
		return try AppGroupDesktopSnapshotV1(envelope: widgetEnvelopeFixture("snapshot-complete").replacingSubscription(
			quotaSection(specimens, signedUntil: 30, client: { if $0 == client.rawValue { edit(&$1) } })), publicationTime: group.now)
	}

	private func oldTrio() throws -> QuotaWidgetGroup {
		let group = try QuotaWidgetGroup(self)
		try group.writeOldSnapshot(Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, .signed) }))
		return group
	}

	/// The figures and their times stand at every size and in both requests;
	/// only the account and the plan depend on what was learnt.
	private func check(_ group: QuotaWidgetGroup, _ client: QuotaWidgetClient, email: String?, plan: String?, _ context: String) throws {
		let configuration = quotaIntent(.codex, .claude)
		for entry in [group.provider().entry(configuration: configuration)] + group.provider().timeline(configuration: configuration, family: .systemExtraLarge).entries.prefix(1) {
			let model = entry.surfaceModel
			for peer in Self.trio {
				let slot = try XCTUnwrap(model.presentedQuotaClients(family: .systemExtraLarge).first { $0.id == peer.rawValue })
				XCTAssertEqual(slot.windows.map(\.usedPercent), [82, 57], "\(context): \(peer)")
				XCTAssertEqual(slot.windows.map(\.observedAt), [quotaStamp(-5), quotaStamp(-9)], "\(context): \(peer)")
				XCTAssertEqual(model.quotaNeedsAttribution(slot), peer == client && email == nil, "\(context): \(peer)")
				for family in WidgetLayoutContract.quotaFamilies {
					let label = "\(context): \(peer) \(family)"
					XCTAssertEqual(model.quotaLogin(slot, family: family)?.email, peer == client ? email : "a***e@example.test", label)
					XCTAssertEqual(model.quotaPlan(slot, family: family), family == .systemMedium ? nil : peer == client ? plan : "Plus", label)
				}
			}
		}
	}

	/// The new App asked who is signed in and could not confirm it, without any
	/// reading to show instead. That client's old figures lose the name for good.
	func testOldFiguresLoseTheNameWhenTheirAccountCannotBeConfirmed() async throws {
		let every = Self.trio
		var withheld = Self.fresh
		withheld.email = nil
		let cases: [(String, [QuotaWidgetClient], QuotaClientSpecimen?, Edit)] = [
			("check failed", every, nil, Self.unchecked("probe_failed")),
			("answer not understood", every, nil, Self.unchecked("parse_failed")),
			("not comparable", every, nil, Self.unchecked("incomparable")),
			("no account", every, nil, Self.identity(["state": "signed_out", "freshness": "last_read", "email_masked": NSNull()])),
			("another account read last", every, nil, Self.identity(["freshness": "last_read", "current_until": NSNull(), "email_masked": "z***z@example.test"])),
			("current without a usable mask", every, nil, Self.identity(["email_masked": "someone@example.test"])),
			("compared without a result", [.claude], nil, { client in
				client["delivery"] = (client["delivery"] as? [String: Any] ?? [:]).merging(["comparison": "incomparable"]) { $1 }
			}),
			("sign-in withheld", [.codex, .claude], nil, { $0["identity"] = NSNull() }),
			("route not readable", every, .init(), { $0["applicable_reason"] = "route_unknown" }),
			("its unattributed first draft fails", every, withheld, { _ in }),
		]
		for (context, clients, own, edit) in cases {
			for client in clients {
				let group = try oldTrio()
				group.fail { if case .writeDraft = $0 { true } else { false } }
				let app = group.app()
				_ = await app.publish(try group.snapshot([:]).replacingSubscription(.unavailable), generation: 1)
				try check(group, client, email: "a***e@example.test", plan: "Plus", "\(client) \(context), not readable before")
				let reloads = group.quotaReloads
				group.pass(minutes: 5)
				_ = await app.publish(try learnt(group, client, own: own, edit), generation: 2)
				try check(group, client, email: nil, plan: nil, "\(client) \(context)")
				XCTAssertGreaterThan(group.quotaReloads, reloads, "\(client) \(context): the Widget is told")
				// The file keeps it: after a restart, and when nothing can be read.
				_ = await group.app().publish(try group.snapshot([:]).replacingSubscription(.unavailable), generation: 1)
				group.pass(minutes: 300)
				try check(group, client, email: nil, plan: nil, "\(client) \(context), restarted")
			}
		}
	}

	/// The controls: nothing was asked, nothing could be read, or the same
	/// account answered. What was confirmed before stands.
	func testOldFiguresKeepTheNameWhileNothingSpeaksAgainstIt() async throws {
		let cases: [(String, QuotaClientSpecimen?, Edit)] = [
			("never asked", .init(), { _ in }),
			("never asked, nothing to compare", .init(), { client in
				client["delivery"] = (client["delivery"] as? [String: Any] ?? [:]).merging(["comparison": "incomparable"]) { $1 }
			}),
			("same account", nil, { _ in }),
			("same account, not renewed", nil, Self.identity(["freshness": "last_read", "current_until": NSNull()])),
			("quota update failed", .init(email: Self.unread.email, plan: "Plus", failure: "probe_failed"), { _ in }),
			("no plan reported", .init(email: Self.unread.email), { _ in }),
		]
		for client in Self.trio {
			for (context, own, edit) in cases {
				let group = try oldTrio()
				_ = await group.app().publish(try learnt(group, client, own: own, edit), generation: 1)
				try check(group, client, email: "a***e@example.test", plan: "Plus", "\(client) \(context)")
			}
			// Never opened, or quit since.
			let stopped = try oldTrio()
			stopped.pass(minutes: 300)
			try check(stopped, client, email: "a***e@example.test", plan: "Plus", "\(client) stopped")
		}
	}

	/// After the name is gone: the same account does not bring it back without a
	/// reading, its first figures do, and another account still ends them.
	func testUnnamedOldFiguresEndWithTheFirstOnesOrAnotherAccount() async throws {
		for client in Self.trio {
			for (email, own) in [("a***e@example.test", true), ("z***z@example.test", false)] {
				let group = try oldTrio()
				_ = await group.app().publish(try learnt(group, client, Self.unchecked("probe_failed")), generation: 1)
				let app = group.app()
				var specimen = Self.unread
				(specimen.email, specimen.generation) = (email, client == .codex ? 0 : 1)
				_ = await app.publish(try learnt(group, client, own: specimen) { _ in }, generation: 1)
				if own {
					try check(group, client, email: nil, plan: nil, "\(client) confirmed again")
				} else {
					let seen = try shown(group.provider().entry(configuration: quotaIntent(client, .some(.none))), client)
					XCTAssertEqual(seen, Shown(email: email, percents: [], confirmed: true), "\(client)")
				}
				specimen.windows = Self.fresh.windows
				specimen.sequence += 1
				_ = await app.publish(try learnt(group, client, own: specimen) { _ in }, generation: 2)
				XCTAssertEqual(try shown(group.provider().entry(configuration: quotaIntent(client, .some(.none))), client),
					Shown(email: email, plan: "Plus", percents: [91, 57], confirmed: true), "\(client)")
			}
		}
	}

	/// Another writer holds the App Group while the account cannot be confirmed
	/// or the update fails. The next write says so, whatever was read since.
	func testWhatIsLearntWhileAnotherWriterIsBusyIsKeptForTheNextWrite() async throws {
		let email = "a***e@example.test"
		let cases: [(String, Edit, keeps: Bool, DesktopQuotaReasonV1?)] = [
			("check failed", Self.unchecked("probe_failed"), false, nil),
			("same account", { _ in }, true, nil),
			("not asked", { $0["failure"] = "never_probed" }, true, nil),
			("update failed", { $0["failure"] = "probe_failed" }, true, .probeFailed),
		]
		for client in Self.trio {
			for (name, edit, keeps, failure) in cases {
				let context = "\(client) \(name)", group = try oldTrio(), app = group.app()
				let busy = try learnt(group, client, own: .init(email: email, plan: "Plus", failure: "never_probed"), edit)
				do {
					let other = try group.store.acquiringWriter()
					let result = await app.publish(busy, generation: 1)
					XCTAssertEqual(result, .superseded, context)
					withExtendedLifetime(other) {}
				}
				try check(group, client, email: email, plan: "Plus", "\(context), not written")
				// The same account is confirmed again, still without a reading.
				let reloads = group.quotaReloads
				_ = await app.publish(try learnt(group, client, own: .init(email: email, plan: "Plus", failure: "never_probed")) { _ in }, generation: 2)
				_ = await group.app().publish(try group.snapshot([:]).replacingSubscription(.unavailable), generation: 1)
				try check(group, client, email: keeps ? email : nil, plan: keeps ? "Plus" : nil, context)
				XCTAssertGreaterThan(group.quotaReloads, reloads, context)
				let seen = group.provider().entry(configuration: quotaIntent(.codex, .claude)).quota?.recordsWithFigures.compactMapValues(\.failure)
				XCTAssertEqual(seen, failure.map { [client.rawValue: $0] } ?? [:], context)
			}
		}
	}

	/// The same account has another plan now. The old plan goes, nothing else.
	func testOldFiguresLoseAPlanTheAccountNoLongerHas() async throws {
		func plan(_ state: String, _ name: String?) -> [String: Any] {
			["state": state, "name": name as Any, "short_name": name as Any, "basis": NSNull(), "source": "claude_auth_status", "raw": [String](), "reason": NSNull()]
		}
		// On the quota side, or as the sign-in's own plan. The old figures were
		// read five minutes ago; the sign-in now, unless it says otherwise.
		let lastRead: [String: Any] = ["freshness": "last_read", "current_until": NSNull()]
		let cases: [(String, Any, Any, [String: Any], keeps: Bool)] = [
			("another", plan("known", "Pro"), NSNull(), [:], false),
			("another beside a sign-in read before", plan("known", "Pro"), NSNull(), lastRead, false),
			("another of the sign-in", plan("missing", nil), plan("known", "Pro"), [:], false),
			("another of the sign-in, none beside", NSNull(), plan("known", "Pro"), [:], false),
			("another of a sign-in read before", NSNull(), plan("known", "Pro"), lastRead.merging(["observed_at": quotaStamp(-30)]) { $1 }, true),
			("another of a sign-in no longer current", NSNull(), plan("known", "Pro"), lastRead, true),
			("another of a sign-in that has ended", NSNull(), plan("known", "Pro"), ["current_until": quotaStamp(0)], true),
			("another of a sign-in older than the figures", NSNull(), plan("known", "Pro"), ["observed_at": quotaStamp(-6)], true),
			("sources disagree", plan("conflict", nil), plan("known", "Plus"), [:], false),
			("same", plan("known", "Plus"), plan("known", "Pro"), [:], true),
			("same of the sign-in", NSNull(), plan("raw_only", "Plus"), [:], true),
			("not reported", plan("missing", nil), plan("missing", nil), [:], true),
		]
		for client in Self.trio {
			for (context, quotaSide, signIn, identity, keeps) in cases {
				let group = try oldTrio()
				let reloads = group.quotaReloads
				_ = await group.app().publish(try learnt(group, client) {
					$0["plan_display"] = quotaSide
					Self.identity(["plan_display": signIn, "observed_at": quotaStamp(0)].merging(identity) { $1 })(&$0)
				}, generation: 1)
				XCTAssertGreaterThan(group.quotaReloads, reloads)
				_ = await group.app().publish(try group.snapshot([:]).replacingSubscription(.unavailable), generation: 1)
				try check(group, client, email: "a***e@example.test", plan: keeps ? "Plus" : nil, "\(client) \(context)")
			}
		}
		// The old plan was the sign-in's own: a current one replaces it even if
		// it was read before the figures were.
		let group = try QuotaWidgetGroup(self)
		try group.writeOldSnapshot(["codex": .signed]) { clients in
			clients[0]["plan_display"] = NSNull()
			Self.identity(["plan_display": ["state": "known", "short_name": "Plus"]])(&clients[0])
		}
		func codex() throws -> Shown { try shown(group.provider().entry(configuration: quotaIntent(.codex, .some(.none)))) }
		XCTAssertEqual(try codex(), Shown(email: "a***e@example.test", plan: "Plus", percents: [82, 57], confirmed: true))
		_ = await group.app().publish(try learnt(group, .codex) {
			$0["plan_display"] = NSNull()
			Self.identity(["plan_display": plan("known", "Pro"), "observed_at": quotaStamp(-6)])(&$0)
		}, generation: 1)
		XCTAssertEqual(try codex(), Shown(email: "a***e@example.test", plan: nil, percents: [82, 57], confirmed: true))
		// The plan an older file holds is the vendor's raw one.
		for (now, keeps) in [("plus", true), ("pro", false), (nil, true)] as [(String?, Bool)] {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot(["codex": .signed]) { clients in
				clients[0]["plan_display"] = nil
				clients[0]["plan"] = "plus"
			}
			_ = await group.app().publish(try learnt(group, .codex) { $0["plan"] = now as Any }, generation: 1)
			let seen = try shown(group.provider().entry(configuration: quotaIntent(.codex, .some(.none))))
			XCTAssertEqual(seen, Shown(email: "a***e@example.test", plan: keeps ? "plus" : nil, percents: [82, 57], confirmed: true))
		}
	}

	/// The new App cannot update a client that still shows old figures. They say
	/// so as new ones do, until an update works. Nobody else's do.
	func testAFailedUpdateIsSaidBesideTheOldFiguresUntilOneWorks() async throws {
		func marks(_ group: QuotaWidgetGroup) throws -> [String: DesktopQuotaReasonV1] {
			let entry = group.provider().entry(configuration: quotaIntent(.codex, .claude))
			for next in group.provider().timeline(configuration: quotaIntent(.codex, .claude), family: .systemExtraLarge).entries { XCTAssertEqual(next.quota, entry.quota) }
			return entry.quota?.recordsWithFigures.compactMapValues(\.failure) ?? [:]
		}
		func update(_ failure: String?) -> QuotaClientSpecimen { .init(email: Self.unread.email, plan: "Plus", failure: failure) }
		for client in Self.trio {
			for (failure, reason) in [("probe_failed", DesktopQuotaReasonV1.probeFailed), ("parse_failed", .parseFailed)] {
				let group = try oldTrio(), name = client.rawValue, email = "a***e@example.test"
				let app = group.app()
				let nothing = try group.snapshot([:]).replacingSubscription(.unavailable)
				// The controls: not opened, nothing readable, nothing asked yet.
				XCTAssertEqual(try marks(group), [:], "\(client) stopped")
				_ = await app.publish(nothing, generation: 1)
				XCTAssertEqual(try marks(group), [:], "\(client) not readable")
				_ = await app.publish(try learnt(group, client, own: update("never_probed")) { _ in }, generation: 2)
				XCTAssertEqual(try marks(group), [:], "\(client) not asked")
				_ = await app.publish(try learnt(group, client, own: update("probe_disabled")) { _ in }, generation: 3)
				try check(group, client, email: email, plan: "Plus", "\(client) not asked for")
				XCTAssertEqual(try marks(group), [:], "\(client) not asked for")

				var reloads = group.quotaReloads
				_ = await app.publish(try learnt(group, client, own: update(failure)) { _ in }, generation: 4)
				XCTAssertEqual(try marks(group), [name: reason], "\(client)")
				try check(group, client, email: email, plan: "Plus", "\(client) \(failure)")
				XCTAssertEqual(group.quotaReloads, reloads + 1, "\(client): the Widget is told")
				// It stands while nothing newer is known, also after a restart.
				let next = group.app()
				_ = await next.publish(nothing, generation: 1)
				_ = await next.publish(try learnt(group, client, own: update("never_probed")) { _ in }, generation: 2)
				_ = await next.publish(try learnt(group, client, own: update(nil)) { $0["applicable_reason"] = "route_unknown" }, generation: 3)
				group.pass(minutes: 300)
				XCTAssertEqual(try marks(group), [name: reason], "\(client), restarted")
				// The account could not be confirmed either: both are said.
				try check(group, client, email: nil, plan: nil, "\(client) and the route")

				// An update that worked without a window ends the mark alone.
				reloads = group.quotaReloads
				_ = await next.publish(try learnt(group, client, own: update(nil)) { _ in }, generation: 4)
				XCTAssertEqual(try marks(group), [:], "\(client) worked")
				try check(group, client, email: nil, plan: nil, "\(client) worked")
				XCTAssertEqual(group.quotaReloads, reloads + 1)

				// The first figures end it together with the old ones.
				_ = await next.publish(try learnt(group, client, own: update(failure)) { _ in }, generation: 5)
				XCTAssertEqual(try marks(group), [name: reason])
				_ = await next.publish(try learnt(group, client, own: Self.fresh) { _ in }, generation: 6)
				XCTAssertEqual(try marks(group), [:])
				XCTAssertEqual(try figures(group), Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, $0 == client ? [91, 57] : [82, 57]) }))
			}
			// One the old App had already said stands, and ends in the same way.
			let group = try QuotaWidgetGroup(self)
			var failed = QuotaClientSpecimen.signed
			failed.failure = "probe_failed"
			try group.writeOldSnapshot(Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, failed) }))
			var section = Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, update("never_probed")) })
			section[client.rawValue] = update(nil)
			_ = await group.app().publish(try group.snapshot(section), generation: 1)
			XCTAssertEqual(try marks(group), Dictionary(uniqueKeysWithValues: Self.trio.filter { $0 != client }.map { ($0.rawValue, .probeFailed) }))
		}
	}

	/// A sign-in the old App showed without figures has nothing to keep when the
	/// account cannot be confirmed, even if its replacement cannot be written.
	func testALoneOldSignInGoesWhenTheAccountCannotBeConfirmed() async throws {
		for client in Self.trio {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot([client.rawValue: Self.unread]) { $0[0]["quota_context"] = ["reason": "context_changed"] }
			func email() throws -> String? { try shown(group.provider().entry(configuration: quotaIntent(client, .some(.none))), client).email }
			XCTAssertEqual(try email(), "a***e@example.test")
			group.fail { if case .writeDraft = $0 { true } else { false } }
			_ = await group.app().publish(try learnt(group, client, Self.unchecked("probe_failed")), generation: 1)
			XCTAssertNil(try email(), "\(client)")
		}
	}

	/// A route that does not apply ends one client's old figures, and turning
	/// reading off ends all that are left. Both say why.
	func testARouteEndsOneClientsOldFiguresAndReadingOffEndsTheRest() async throws {
		let routes: [(String, DesktopQuotaReasonV1)] = [("non_subscription", .nonSubscription), ("not_official", .notOfficial), ("route_conflict", .routeConflict)]
		for (client, (reason, status)) in zip(Self.trio, routes) {
			let group = try oldTrio()
			func seen(_ client: QuotaWidgetClient) throws -> WidgetQuotaStatus {
				let model = group.provider().entry(configuration: quotaIntent(client, .some(.none))).surfaceModel
				return try XCTUnwrap(XCTUnwrap(model.presentedQuotaClients(family: .systemLarge).first).status)
			}
			let app = group.app()
			_ = await app.publish(try learnt(group, client, own: .init(withdrawn: reason)) {
				$0["delivery"] = ($0["delivery"] as? [String: Any] ?? [:]).merging(["permanent": false]) { $1 }
			}, generation: 1)
			XCTAssertEqual(try figures(group), Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, $0 == client ? [] : [82, 57]) }), reason)
			XCTAssertEqual(try seen(client), .missing(status))

			let off = try quotaSection(Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, .init()) }), reading: false)
			_ = await app.publish(try AppGroupDesktopSnapshotV1(
				envelope: widgetEnvelopeFixture("snapshot-complete").replacingSubscription(off), publicationTime: group.now), generation: 2)
			for peer in Self.trio {
				XCTAssertEqual(try figures(group)[peer.rawValue], [], "\(peer)")
				XCTAssertEqual(try seen(peer), .notRead, "\(peer)")
			}
		}
	}

	/// Only the pending refusal could be written. The App, a snapshot and a
	/// timeline all miss that client and nothing else.
	func testAPendingRefusalHidesOneClientFromTheAppAndBothRequests() async throws {
		for client in Self.trio {
			let group = try oldTrio()
			let before = try group.store.read()
			group.fail { $0 == .writeReceipts(.withdrawal) }
			_ = await group.app().withdrawQuota([client.rawValue: .signedOut])
			let names = try Set(group.files().keys)
			XCTAssertFalse(names.contains(AppGroupQuotaFile.receipts))
			XCTAssertTrue(names.contains(AppGroupQuotaFile.pendingPrefix + client.rawValue))

			let expected = Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, $0 == client ? [] : [82, 57] as [Double?]) })
			XCTAssertEqual(try figures(group), expected, "\(client): both requests")
			let read = try group.store.read()
			XCTAssertEqual(read.subscription.recordsWithFigures.mapValues { $0.windows.map(\.usedPercent) }, expected.filter { !$0.value.isEmpty }, "\(client): the App")
			for peer in Self.trio where peer != client {
				XCTAssertEqual(read.subscription.recordsWithFigures[peer.rawValue], before.subscription.recordsWithFigures[peer.rawValue])
			}
			XCTAssertEqual(read.replacingSubscription(.unavailable), before.replacingSubscription(.unavailable), "the other domains")
			_ = await group.app().withdrawQuota(Dictionary(uniqueKeysWithValues: Self.trio.map { ($0.rawValue, .signedOut) }))
			XCTAssertEqual(try group.store.read().subscription, .unavailable, "every client is pending")
		}
	}

	/// A candidate overtaken by an ordinary update is read again.
	func testAnUpdateBeforeTheFinalCheckIsReadAgain() async throws {
		let group = try QuotaWidgetGroup(self)
		let app = group.app()
		_ = await app.publish(try group.snapshot(["codex": .signed]), generation: 1)
		var newer = QuotaClientSpecimen.signed
		(newer.windows[0].used, newer.windows[1].used, newer.sequence) = (91, 60, 6)
		let next = try group.snapshot(["codex": newer])
		let checks = Mutex(0)
		let provider = group.provider(beforeFinalCheck: {
			guard checks.withLock({ $0 += 1; return $0 }) == 1 else { return }
			let done = DispatchSemaphore(value: 0)
			Task.detached {
				_ = await app.publish(next, generation: 2)
				done.signal()
			}
			done.wait()
		})
		XCTAssertEqual(try shown(provider.entry()).percents, [91, 60])
		XCTAssertEqual(checks.withLock { $0 }, 2)
	}
}

private final class ComparisonReadCounter: Sendable {
	private let value = Mutex(0)

	var count: Int { value.withLock { $0 } }

	func record() {
		value.withLock { $0 += 1 }
	}
}
