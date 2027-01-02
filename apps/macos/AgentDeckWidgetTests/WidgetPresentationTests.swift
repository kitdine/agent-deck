import AppKit
import SwiftUI
import Vision
import WidgetKit
import XCTest

final class WidgetPresentationTests: XCTestCase {
	func testSixKindsRegisterSeventeenSupportedSizeConfigurations() throws {
		let snapshot = try widgetFixture("snapshot-complete")
		let regular: [WidgetFamily] = [.systemSmall, .systemMedium, .systemLarge]
		XCTAssertEqual(AgentDeckWidgetKind.allCases, [.magnitude, .composition, .trust, .rhythm, .quota, .clientComparison])
		var configurations = 0

		for kind in AgentDeckWidgetKind.allCases {
			let families = WidgetLayoutContract.supportedFamilies(kind)
			let expected = kind == .clientComparison ? [.systemExtraLarge] : kind == .quota ? regular + [.systemExtraLarge] : regular
			XCTAssertEqual(families, expected)
			for family in families {
				XCTAssertEqual(
					WidgetLayoutContract.sections(kind, family: family),
					expectedSections(kind, family: family),
					"\(kind) \(family) must follow the matching Widgets.jsx size branch"
				)
				let entry = AgentDeckWidgetEntry(
					date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
					kind: kind, client: .all, period: .today, isPlaceholder: false
				)
				XCTAssertEqual(WidgetSurfaceModel(entry: entry, now: entry.date).surface, .data)
				configurations += 1
			}
		}

		XCTAssertEqual(configurations, 17)
		XCTAssertEqual(WidgetLayoutContract.sections(.clientComparison, family: .systemLarge), [])
		XCTAssertEqual(
			[.systemSmall, .systemMedium, .systemLarge].map(WidgetLayoutContract.bucketCount),
			[7, 20, 90]
		)
		XCTAssertEqual(WidgetLayoutContract.canvas(.systemLarge).width, WidgetLayoutContract.canvas(.systemMedium).width)
		XCTAssertGreaterThan(WidgetLayoutContract.canvas(.systemLarge).height, WidgetLayoutContract.canvas(.systemMedium).height * 2)
	}

	@MainActor
	func testALoginWithoutAReadingShowsAndSpeaksTheHint() throws {
		try assertCodexLoginHint(hasWindows: false)
	}

	@MainActor
	func testALoginBesideItsOwnFiguresNeedsNoHint() throws {
		try assertCodexLoginHint(hasWindows: true)
	}

	@MainActor
	private func assertCodexLoginHint(hasWindows: Bool,
		file: StaticString = #filePath, line: UInt = #line) throws {
		let snapshot = try identityWidgetFixture { clients in
			clients.removeAll { $0["client"] as? String != "codex" }
			var identity = clients[0]["identity"] as! [String: Any]
			identity["email_masked"] = "a***e@example.test"
			identity["quota_association"] = "confirmed"
			clients[0]["identity"] = identity
			if !hasWindows { (clients[0]["windows"], clients[0]["tightest_window_key"]) = ([Any](), NSNull()) }
		}
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let entry = AgentDeckWidgetEntry(date: now, outcome: .loaded(snapshot), kind: .quota, client: .codex, period: .today,
			quotaSelection: .init(primary: .codex, secondary: .some(.none)))
		let chinese = WidgetCopy.resourceBundle.preferredLocalizations.first?.hasPrefix("zh") == true
		let hint = chinese ? "登录关联未确认" : "sign-in link unverified"
		let spoken = chinese ? "当前登录 a 部分隐藏 e@example.test" : "Signed in a partly hidden e@example.test"
		let labels = try ocrLines(entry: entry, family: .systemLarge, recognitionLanguages: [chinese ? "zh-Hans" : "en-US"])
		let visible = labels.joined(separator: " ").lowercased().filter { !$0.isWhitespace }
		XCTAssertTrue(visible.contains(chinese ? "当前登录" : "signedin"), "\(labels)", file: file, line: line)
		XCTAssertEqual(visible.contains(hint.filter { !$0.isWhitespace }), !hasWindows, "\(labels)", file: file, line: line)

		let model = WidgetSurfaceModel(entry: entry, now: now)
		let client = try XCTUnwrap(model.presentedQuotaClients(family: .systemLarge).first)
		let login = try XCTUnwrap(model.quotaLogin(client, family: .systemLarge))
		XCTAssertEqual(WidgetCopy.spokenLogin(login), spoken + (hasWindows ? "" : ", " + WidgetCopy.text("Sign-in link unverified")), file: file, line: line)
	}


	@MainActor
	private func ocrLines(
		entry: AgentDeckWidgetEntry, family: WidgetFamily, recognitionLanguages: [String]? = nil, size override: CGSize? = nil
	) throws -> [String] {
		let size = override ?? WidgetLayoutContract.canvas(family)
		let content = AgentDeckWidgetView(entry: entry, familyOverride: family, reduceMotionOverride: true)
			.environment(\.colorScheme, .dark)
			.frame(width: size.width, height: size.height)
			.background(Color(red: 0.071, green: 0.082, blue: 0.110))
		if let recognitionLanguages {
			let renderer = ImageRenderer(content: content)
			renderer.scale = 5
			let cgImage = try XCTUnwrap(renderer.cgImage)
			return try recognizedLines(cgImage, languages: recognitionLanguages)
		}
		let hosting = NSHostingView(rootView: content)
		hosting.frame = NSRect(origin: .zero, size: size)
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		let scale = 2
		let bitmap = try XCTUnwrap(NSBitmapImageRep(
			bitmapDataPlanes: nil,
			pixelsWide: Int(size.width) * scale,
			pixelsHigh: Int(size.height) * scale,
			bitsPerSample: 8,
			samplesPerPixel: 4,
			hasAlpha: true,
			isPlanar: false,
			colorSpaceName: .deviceRGB,
			bytesPerRow: 0,
			bitsPerPixel: 0
		))
		bitmap.size = size
		hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
		let cgImage = try XCTUnwrap(bitmap.cgImage)
		return try recognizedLines(cgImage, languages: nil)
	}

	private func recognizedLines(_ image: CGImage, languages: [String]?) throws -> [String] {
		let request = VNRecognizeTextRequest()
		request.recognitionLevel = .accurate
		request.usesLanguageCorrection = false
		if let languages { request.recognitionLanguages = languages }
		try VNImageRequestHandler(cgImage: image, options: [:]).perform([request])
		return (request.results ?? []).compactMap { $0.topCandidates(1).first?.string }
	}

	@MainActor
	func testQuotaLoginAndWindowsStayWithinEachNativeSize() throws {
		let snapshot = try identityWidgetFixture { clients in
			clients[0]["plan_display"] = ["state": "raw_only", "short_name": String(repeating: "W", count: 64)]
		}
		let date = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		for family in WidgetLayoutContract.quotaFamilies {
			for selection in [WidgetClient.codex, .claude] {
				let entry = AgentDeckWidgetEntry(date: date, outcome: .loaded(snapshot), kind: .quota, client: selection, period: .today,
					quotaSelection: .init(primary: QuotaWidgetClient(rawValue: selection.rawValue), secondary: selection == .claude ? .codex : .claude))
				let result = try renderQuota(entry, family: family)
				let model = WidgetSurfaceModel(entry: entry, now: date)
				try assertDisplayedWindows(result, model: model, family: family)
				let body = try XCTUnwrap(result.frame("body")).insetBy(dx: -1, dy: -1)
				for slot in model.presentedQuotaClients(family: family) {
					let login = result.frame("login.\(slot.id)")
					XCTAssertEqual(login != nil, model.quotaLogin(slot, family: family) != nil)
					if let login { XCTAssertTrue(body.contains(login), "\(family) \(slot.id) login \(login) / \(body)") }
					let plan = result.frame("plan.\(slot.id)")
					XCTAssertEqual(plan != nil, model.quotaPlan(slot, family: family) != nil)
					if let plan { XCTAssertTrue(body.contains(plan)) }
				}
			}
		}
	}

	@MainActor
	func testInvalidatedQuotaNamesTheReasonInItsBlockAndLeavesTheFooterEmpty() throws {
		let snapshot = try identityWidgetFixture { clients in
			clients[0]["quota_context"] = ["reason": "new-reason"]
			clients[1]["quota_context"] = ["reason": "identity_key_reset"]
		}
		let date = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
			let entry = AgentDeckWidgetEntry(date: date, outcome: .loaded(snapshot), kind: .quota, client: .claude, period: .today)
			let model = WidgetSurfaceModel(entry: entry, now: date)
			XCTAssertEqual(WidgetQuotaFooterPresentation(model: model, family: family).text, "")
			XCTAssertFalse(model.qualifiers(family: family).contains(.empty))
			let result = try renderQuota(entry, family: family, inset: 16)
			let body = try XCTUnwrap(result.frame("body")).insetBy(dx: -1, dy: -1)
			XCTAssertTrue(body.contains(try XCTUnwrap(result.frame("status.claude"))))
			XCTAssertTrue(try XCTUnwrap(result.readingOrder.first { $0.id == "claude" }).descriptor.value
				.contains("\(WidgetCopy.text("Invalidated")), \(WidgetCopy.text("Prior quota unlinked"))"))
			XCTAssertEqual(result.shown.values.flatMap { $0 }, [])
		}
	}

	func testPrototypeNumberFormattingDropsFalsePrecision() {
		XCTAssertEqual(WidgetFormat.share("100.00"), "100%")
		XCTAssertEqual(WidgetFormat.share("59.24"), "59.2%")
		XCTAssertEqual(WidgetFormat.share(nil), "—")
		XCTAssertEqual(WidgetShare(part: 59, total: 100).text, "59%")
		let symbols = DateFormatter().standaloneWeekdaySymbols!
		XCTAssertEqual(WidgetFormat.weekday("monday"), symbols[1])
		XCTAssertEqual(WidgetFormat.weekday("sunday"), symbols[0])
	}

	func testSmallQuotaWidgetSelectsTheConfiguredClientsHighestUsedWindow() throws {
		let snapshot = try widgetFixture("snapshot-complete")
		let entry = AgentDeckWidgetEntry(
			date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .quota, client: .codex, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)
		XCTAssertEqual(model.presentedQuotaClients(family: .systemSmall).count, 1)
		let client = model.presentedQuotaClients(family: .systemSmall)[0]
		let selectedWindows = model.quotaWindows(for: client, family: .systemSmall)
		XCTAssertEqual(selectedWindows.count, 1)
		let selected = selectedWindows[0]

		XCTAssertEqual(try XCTUnwrap(selected.usedPercent), client.windows.compactMap(\.usedPercent).max())
	}

	@MainActor
	func testLargeQuotaUsesContentHeightsAndKeepsLegacyMissingSecondarySingle() throws {
		let family = WidgetFamily.systemLarge
		let result = try renderLayout(LayoutCase(family: family, claude: 3, codex: 1))
		let codex = try XCTUnwrap(result.frame("slot.codex"))
		let claude = try XCTUnwrap(result.frame("slot.claude"))
		let body = try XCTUnwrap(result.frame("body"))
		XCTAssertLessThan(codex.maxY, claude.minY)
		XCTAssertGreaterThan(abs(codex.height - claude.height), 1)
		XCTAssertEqual(codex.union(claude).midY, body.midY, accuracy: 1)
		XCTAssertEqual(result.shown["codex"], ["codex"])
		XCTAssertEqual(result.shown["claude"], ["five_hour", "seven_day", "seven_day_model:fable"])

		let both = try claudeLocalSnapshot(windows: claudeWindows(count: 3), confirmed: true, codexWindows: codexWindows(count: 1))
		let date = try XCTUnwrap(WidgetTimelinePolicy.date(both.generatedAt))
		let entry = AgentDeckWidgetEntry(date: date, outcome: .loaded(both), kind: .quota, client: .codex, period: .today,
			quotaSelection: .init(primary: .codex, secondary: nil))
		let legacy = try renderQuota(entry, family: family)
		XCTAssertEqual(legacy.shown, ["codex": ["codex"]])
		XCTAssertNil(legacy.frame("slot.claude"))
	}

	@MainActor
	func testSingleClientQuotaWidgetsCenterContentWithinTheirWholeBody() throws {
		let original = try widgetFixture("snapshot-complete")
		for configured in [WidgetClient.codex, .claude] {
			for windowCount in [1, 2] {
				var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? [String: Any])
				var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
				let clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
				var client = try XCTUnwrap(clients.first { $0["client"] as? String == configured.rawValue })
				let windows = try XCTUnwrap(client["windows"] as? [[String: Any]])
				XCTAssertGreaterThanOrEqual(windows.count, windowCount)
				client["windows"] = Array(windows.prefix(windowCount))
				client["tightest_window_key"] = windows[0]["key"]
				subscription["clients"] = [client]
				object["subscription"] = subscription
				let snapshot = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
				let entry = AgentDeckWidgetEntry(
					date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
					kind: .quota, client: configured, period: .today, isPlaceholder: false,
					quotaSelection: .init(primary: QuotaWidgetClient(rawValue: configured.rawValue), secondary: .some(.none))
				)
				for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
					let context = "\(configured.rawValue) \(familyName(family)) \(windowCount) windows"
					let model = WidgetSurfaceModel(entry: entry, now: entry.date)
					XCTAssertEqual(model.presentedQuotaClients(family: family).map(\.id), [configured.rawValue], context)
					let capture = QuotaGeometryCapture()
					let size = WidgetLayoutContract.canvas(family)
					let view = QuotaGeometryProbe(
						content: AgentDeckWidgetView(entry: entry, familyOverride: family)
							.frame(width: size.width, height: size.height), capture: capture
					)
					let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
					let slot = try XCTUnwrap(capture.frames["slot.\(configured.rawValue).absolute"], context)
					let content = try XCTUnwrap(capture.frames["content.\(configured.rawValue).absolute"], context)
					XCTAssertEqual(
						capture.frames.keys.filter {
							($0.hasPrefix("slot.") || $0.hasPrefix("content.")) && !$0.hasSuffix(".absolute")
						}.count, 2,
						"single client must have exactly one slot and content: \(context)"
					)
					XCTAssertEqual(content.midY, try XCTUnwrap(capture.frames["body.absolute"]).midY, accuracy: 1, context)
					XCTAssertLessThan(content.height, try XCTUnwrap(capture.frames["body.absolute"]).height, context)
					XCTAssertEqual(content.midY, slot.midY, accuracy: 1, context)
					let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
					attachment.name = "Centered quota — \(context)"
					attachment.lifetime = .keepAlways
					add(attachment)
				}
			}
		}
	}

	@MainActor
	func testClaudeMediumShowsFableAndNamesUnconfirmedOwnerInHeader() throws {
		let windows = claudeWindows(count: 3)
		let snapshot = try claudeLocalSnapshot(windows: windows, confirmed: false, only: .claude)
		let entry = try quotaEntry(snapshot, client: .claude)
		let family = WidgetFamily.systemMedium
		let result = try renderQuota(entry, family: family, inset: 16)
		try assertDisplayedWindows(result, model: WidgetSurfaceModel(entry: entry, now: entry.date), family: family)
		XCTAssertEqual(result.shown["claude"], ["five_hour", "seven_day", "seven_day_model:fable"])
		let header = WidgetHeaderPresentation(entry: entry, family: family)
		XCTAssertEqual(header.scope, "Claude")
		XCTAssertEqual(header.notice, WidgetCopy.text("Unconfirmed"))
	}

	func testLargeQuotaWidgetRetainsEveryUnavailableClientReason() throws {
		let original = try widgetFixture("snapshot-complete")
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? [String: Any])
		var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
		var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
		for index in clients.indices {
			clients[index]["windows"] = []
			clients[index]["tightest_window_key"] = NSNull()
			if clients[index]["client"] as? String == "codex" {
				clients[index]["applicable"] = false
				clients[index]["applicable_reason"] = "not_official"
				clients[index]["failure"] = NSNull()
			} else {
				clients[index]["applicable"] = true
				clients[index]["applicable_reason"] = NSNull()
				clients[index]["failure"] = "parse_failed"
			}
		}
		subscription["clients"] = clients
		object["subscription"] = subscription
		let snapshot = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		let entry = AgentDeckWidgetEntry(
			date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .quota, client: .all, period: .today, isPlaceholder: false
		)
		let shown = WidgetSurfaceModel(entry: entry, now: entry.date).presentedQuotaClients(family: .systemLarge)

		XCTAssertEqual(shown.map(\.id), ["codex", "claude"])
		XCTAssertEqual(shown[0].status, .missing(.notOfficial))
		XCTAssertEqual(shown[1].status, .missing(.parseFailed))
	}

	// Codex PR #5 eighth review, P2: isEmpty's quota branch used
	// quotaClients, narrowed to the configured single client, even on the
	// large family, where presentedQuotaClients shows both. With the
	// configured client empty but the other client still carrying real
	// windows, the large widget rendered those figures while also claiming
	// "No activity."
	func testQuotaEmptyQualifierReflectsThePresentedFamilyNotTheConfiguredClient() throws {
		let original = try widgetFixture("snapshot-complete")
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? [String: Any])
		var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
		var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
		for index in clients.indices where clients[index]["client"] as? String == "codex" {
			clients[index]["windows"] = []
			clients[index]["tightest_window_key"] = NSNull()
		}
		subscription["clients"] = clients
		object["subscription"] = subscription
		let snapshot = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		let entry = AgentDeckWidgetEntry(
			date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .quota, client: .codex, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)

		XCTAssertTrue(model.isEmpty(family: .systemSmall))
		XCTAssertNotNil(model.presentedQuotaClients(family: .systemSmall).first?.status)
		XCTAssertFalse(model.isEmpty(family: .systemLarge))
		XCTAssertFalse(model.qualifiers(family: .systemLarge).contains(.empty))
	}

	func testQuotaFooterUsesOldestDisplayedObservationRatherThanFreshSnapshotTime() throws {
		let snapshot = try antigravityWidgetFixture { clients in
			for index in clients.indices {
				let client = try XCTUnwrap(clients[index]["client"] as? String)
				switch client {
				case "codex":
					var windows = codexWindows(count: 3)
					windows[0]["observed_at"] = "2026-08-13T09:55:00Z"
					windows[1]["observed_at"] = "2026-08-13T08:00:00Z"
					windows[2].removeValue(forKey: "observed_at")
					clients[index]["observed_at"] = "2026-08-13T08:00:00Z"
					clients[index]["windows"] = windows
				case "antigravity":
					var windows = try XCTUnwrap(clients[index]["windows"] as? [Object])
					windows[0]["observed_at"] = "2026-08-13T07:30:00Z"
					windows[1].removeValue(forKey: "observed_at")
					clients[index].removeValue(forKey: "observed_at")
					clients[index]["windows"] = windows
				default:
					break
				}
			}
		}
		let entry = AgentDeckWidgetEntry(
			date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .quota, client: .all, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)

		let expected: [(WidgetFamily, String, Bool)] = [
			(.systemSmall, "2026-08-13T09:55:00Z", false),
			(.systemMedium, "2026-08-13T08:00:00Z", false),
			(.systemLarge, "2026-08-13T08:00:00Z", false),
			(.systemExtraLarge, "2026-08-13T07:30:00Z", true),
		]
		for (family, stamp, unknown) in expected {
			let time = model.quotaFooterReadingTime(family: family)
			XCTAssertEqual(time, WidgetQuotaReadingTime(observedAt: stamp, hasUnknownTime: unknown), "\(family)")
			XCTAssertNotEqual(time.observedAt, snapshot.generatedAt)
			let footer = WidgetQuotaFooterPresentation(model: model, family: family)
			XCTAssertEqual(footer.text == WidgetCopy.text("Read time unknown"), unknown)
		}
	}

	// Codex PR #5 second review, P1: after a partial update leaves one
	// client's windows at different ages, the footer must date the window
	// actually displayed on small (the tightest one), not whichever window
	// happens to be newest -- even when that newer window is not shown.
	func testQuotaFooterDatesTheDisplayedWindowNotAnUndisplayedNewerOne() throws {
		let original = try widgetFixture("snapshot-complete")
		// codex's tightest window (used 79%, small's only displayed window)
		// becomes the oldest; the other codex window -- never shown on
		// small -- becomes the newest. The footer must still report the
		// tightest window's own (older) instant.
		let snapshot = try snapshotWithWindowObservedAt(
			snapshotWithWindowObservedAt(original, client: "codex", windowKey: "codex", value: "2026-08-13T08:00:00Z"),
			client: "codex", windowKey: "codex_bengalfox", value: "2026-08-13T11:00:00Z"
		)
		let entry = AgentDeckWidgetEntry(
			date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .quota, client: .codex, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)

		XCTAssertEqual(model.quotaWindows(for: model.presentedQuotaClients(family: .systemSmall)[0], family: .systemSmall).first?.key, "codex")
		XCTAssertEqual(model.quotaFooterReadingTime(family: .systemSmall).observedAt, "2026-08-13T08:00:00Z")
	}

	// Codex PR #5 second review, P2: the wire resolves the tightest window
	// once, from vendor order; the small widget must use that selection
	// rather than recomputing its own tie-break by key, which can disagree
	// when two windows share the highest percentage.
	func testSmallQuotaWidgetHonorsTheWiresTightestWindowOnATie() throws {
		let original = try widgetFixture("snapshot-complete")
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? [String: Any])
		var subscription = try XCTUnwrap(object["subscription"] as? [String: Any])
		var clients = try XCTUnwrap(subscription["clients"] as? [[String: Any]])
		let codexIndex = try XCTUnwrap(clients.firstIndex { ($0["client"] as? String) == "codex" })
		var windows = try XCTUnwrap(clients[codexIndex]["windows"] as? [[String: Any]])
		// Tie both windows at the same used_percent: "codex" sorts before
		// "codex_bengalfox" by key, so a local by-key tie-break would pick
		// "codex" even though tightest_window_key (vendor order) names
		// "codex_bengalfox" here.
		for index in windows.indices { windows[index]["used_percent"] = 50 }
		clients[codexIndex]["windows"] = windows
		clients[codexIndex]["tightest_window_key"] = "codex_bengalfox"
		subscription["clients"] = clients
		object["subscription"] = subscription
		let snapshot = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		let entry = AgentDeckWidgetEntry(
			date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .quota, client: .codex, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)

		XCTAssertEqual(model.quotaWindows(for: model.presentedQuotaClients(family: .systemSmall)[0], family: .systemSmall).first?.key, "codex_bengalfox")
	}

	func testLargestDynamicTypeDegradesToTheNextFamily() {
		XCTAssertEqual(
			WidgetLayoutContract.presentationFamily(.systemLarge, dynamicTypeSize: .accessibility5),
			.systemMedium
		)
		XCTAssertEqual(
			WidgetLayoutContract.presentationFamily(.systemMedium, dynamicTypeSize: .accessibility5),
			.systemSmall
		)
		XCTAssertEqual(
			WidgetLayoutContract.presentationFamily(.systemSmall, dynamicTypeSize: .accessibility5),
			.systemSmall
		)
		XCTAssertEqual(
			WidgetLayoutContract.presentationFamily(.systemLarge, dynamicTypeSize: .xxLarge),
			.systemLarge
		)
	}

	@MainActor
	func testPrototypeAlignedDarkRenderingsAreAttached() throws {
		let snapshot = try snapshotWithPricedToday(widgetFixture("snapshot-complete"), client: "all")
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		for kind in AgentDeckWidgetKind.allCases {
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let entry = AgentDeckWidgetEntry(
					date: now,
					snapshot: snapshot,
					kind: kind,
					client: .all,
					period: prototypePeriod(kind: kind, family: family),
					isPlaceholder: false
				)
				let size = WidgetLayoutContract.canvas(family)
				let view = AgentDeckWidgetView(entry: entry, familyOverride: family)
					.environment(\.colorScheme, .dark)
					.frame(width: size.width, height: size.height)
					.background(Color(red: 0.071, green: 0.082, blue: 0.110))
				let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
				XCTAssertGreaterThan(png.count, 1_000)
				let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
				attachment.name = "Widget prototype alignment — \(kind.rawValue) \(familyName(family))"
				attachment.lifetime = XCTAttachment.Lifetime.keepAlways
				add(attachment)
			}
		}
	}

	@MainActor
	func testLargeBottomAnchorsAreAttached() throws {
		let snapshot = try widgetFixture("snapshot-complete")
		let incomplete = try snapshotWithUnpricedToday(snapshot, client: "all")
		let priced = try snapshotWithPricedToday(snapshot, client: "all")
		let size = WidgetLayoutContract.canvas(.systemLarge)

		for (kind, snapshot) in [(AgentDeckWidgetKind.composition, priced), (.trust, incomplete)] {
			let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
			let entry = AgentDeckWidgetEntry(
				date: now,
				snapshot: snapshot,
				kind: kind,
				client: .all,
				period: prototypePeriod(kind: kind, family: .systemLarge),
				isPlaceholder: false
			)
			let view = AgentDeckWidgetView(entry: entry, familyOverride: .systemLarge)
				.environment(\.colorScheme, .dark)
				.frame(width: size.width, height: size.height)
				.background(Color(red: 0.071, green: 0.082, blue: 0.110))
			let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
			XCTAssertGreaterThan(png.count, 1_000)
			let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
			attachment.name = "Widget bottom anchor — \(kind.rawValue) large"
			attachment.lifetime = XCTAttachment.Lifetime.keepAlways
			add(attachment)
		}
	}

	@MainActor
	func testLargestDynamicTypeRenderingsAreAttached() throws {
		let snapshot = try snapshotWithPricedToday(widgetFixture("snapshot-complete"), client: "all")
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		for kind in AgentDeckWidgetKind.allCases {
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let entry = AgentDeckWidgetEntry(
					date: now,
					snapshot: snapshot,
					kind: kind,
					client: .all,
					period: prototypePeriod(kind: kind, family: family),
					isPlaceholder: false
				)
				let size = WidgetLayoutContract.canvas(family)
				let view = AgentDeckWidgetView(entry: entry, familyOverride: family)
					.environment(\.dynamicTypeSize, .accessibility5)
					.environment(\.colorScheme, .light)
					.frame(width: size.width, height: size.height)
					.background(Color.white)
				let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
				XCTAssertGreaterThan(png.count, 1_000)
				let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
				attachment.name = "Widget largest Dynamic Type — \(kind.rawValue) \(familyName(family))"
				attachment.lifetime = XCTAttachment.Lifetime.keepAlways
				add(attachment)
			}
		}
	}

	@MainActor
	func testGalleryPlaceholderRenderingsContainNoSnapshotValues() throws {
		for kind in AgentDeckWidgetKind.allCases {
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let entry = AgentDeckWidgetEntry(
					date: Date(timeIntervalSince1970: 0),
					snapshot: nil,
					kind: kind,
					client: .all,
					period: .today,
					isPlaceholder: true
				)
				XCTAssertNil(entry.snapshot)
				let size = WidgetLayoutContract.canvas(family)
				let view = AgentDeckWidgetView(entry: entry, familyOverride: family)
					.environment(\.colorScheme, .light)
					.frame(width: size.width, height: size.height)
					.background(Color.white)
				let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
				XCTAssertGreaterThan(png.count, 1_000)
				let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
				attachment.name = "Widget gallery placeholder — \(kind.rawValue) \(familyName(family))"
				attachment.lifetime = XCTAttachment.Lifetime.keepAlways
				add(attachment)
			}
		}
	}

	@MainActor
	func testTypedFailureRenderingsCoverEveryKindFamilyAndTheme() throws {
		let failures: [WidgetLoadFailure] = [
			.missing,
			.containerUnavailable,
			.unreadable(category: .decode),
			.unsupportedSchemaVersion(found: 2),
		]
		for failure in failures {
			for kind in AgentDeckWidgetKind.allCases {
				let families = WidgetLayoutContract.supportedFamilies(kind)
				for family in families {
					for (scheme, dynamicType) in [
						(ColorScheme.light, DynamicTypeSize.large),
						(.dark, .accessibility5),
					] {
						let entry = AgentDeckWidgetEntry(
							date: Date(timeIntervalSince1970: 42_000),
							outcome: .failed(failure),
							kind: kind,
							client: .all,
							period: prototypePeriod(kind: kind, family: family)
						)
						XCTAssertEqual(WidgetSurfaceModel(entry: entry, now: entry.date).surface, .unavailable)
						let size = WidgetLayoutContract.canvas(family)
						let capture = WidgetFailureRenderCapture()
						let content = AgentDeckWidgetView(
								entry: entry,
								familyOverride: family,
								reduceMotionOverride: true
							)
							.environment(\.colorScheme, scheme)
							.environment(\.dynamicTypeSize, dynamicType)
							.frame(width: size.width, height: size.height)
							.background(scheme == .dark ? Color.black : Color.white)
						let view = WidgetFailureRenderProbe(content: content, capture: capture)
						let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
						let image = try XCTUnwrap(NSBitmapImageRep(data: png))
						XCTAssertEqual(image.size.width, size.width)
						XCTAssertEqual(image.size.height, size.height)

						let expectedSemantics = WidgetFailureSurfaceSemantics(
							entry: entry, family: WidgetLayoutContract.presentationFamily(family, kind: kind, dynamicTypeSize: dynamicType), failure: failure
						)
						XCTAssertEqual(capture.accessibilityNodes, expectedSemantics.accessibilityNodes)
						XCTAssertEqual(Set(capture.frames.keys), Set([.header, .body, .footer]))
						let header = try XCTUnwrap(capture.frames[.header])
						let body = try XCTUnwrap(capture.frames[.body])
						let footer = try XCTUnwrap(capture.frames[.footer])
						let canvas = CGRect(origin: .zero, size: size)
						for frame in [header, body, footer] {
							XCTAssertGreaterThan(frame.width, 0)
							XCTAssertGreaterThan(frame.height, 0)
							XCTAssertTrue(canvas.insetBy(dx: -1, dy: -1).contains(frame), "failure element must remain inside the canvas")
						}
						XCTAssertLessThanOrEqual(header.maxY, body.minY + 1)
						XCTAssertLessThanOrEqual(body.maxY, footer.minY + 1)
						XCTAssertFalse(header.intersects(footer))
					}
				}
			}
		}
	}

	func testTypedFailureSemanticMatrixUsesExactLocalizedAXOrderAndNoMotion() throws {
		let failures: [WidgetLoadFailure] = [
			.missing,
			.containerUnavailable,
			.unreadable(category: .decode),
			.unsupportedSchemaVersion(found: 2),
		]
		let bundle = Bundle(for: WidgetPresentationTests.self)
		for identifier in ["en", "zh-Hans"] {
			let path = try XCTUnwrap(bundle.path(forResource: identifier, ofType: "lproj"))
			let localized = try XCTUnwrap(Bundle(path: path))
			for failure in failures {
				for kind in AgentDeckWidgetKind.allCases {
					for family in WidgetLayoutContract.supportedFamilies(kind) {
						let entry = AgentDeckWidgetEntry(
							date: Date(timeIntervalSince1970: 42_000),
							outcome: .failed(failure),
							kind: kind,
							client: .all,
							period: prototypePeriod(kind: kind, family: family)
						)
						let semantics = WidgetFailureSurfaceSemantics(
							entry: entry, family: family, failure: failure, bundle: localized
						)
						XCTAssertEqual(semantics.accessibilityNodes.map(\.role), [.header, .body, .footer])
						XCTAssertEqual(semantics.accessibilityNodes[1].descriptor.label, semantics.title)
						XCTAssertEqual(semantics.accessibilityNodes[1].descriptor.value, "")
						XCTAssertEqual(semantics.accessibilityNodes[2].descriptor.label, semantics.footer)
						XCTAssertEqual(semantics.accessibilityNodes[2].descriptor.value, "")
						XCTAssertFalse(semantics.accessibilityNodes[0].descriptor.label.isEmpty)
						// Quota blocks name their own clients at the larger sizes.
						XCTAssertEqual(semantics.accessibilityNodes[0].descriptor.value.isEmpty,
							kind == .quota && entry.quotaSelection.clients(family: family).count > 1)
						XCTAssertFalse(semantics.usesMotion)
					}
				}
			}
		}
	}

	func testChartsAndDerivedFactsReadTheProjectionSeries() throws {
		let fixture = try widgetFixture("snapshot-complete")
		let original = try readabilityModel(fixture, kind: .magnitude, period: .thirtyDays)
		let dates = try XCTUnwrap(original.scope).daily.items.map(\.date)
		XCTAssertEqual(dates.count, 90)
		for incompleteIndex in [nil, 3, 72, 87] as [Int?] {
			let snapshot = try snapshotEditingReadabilityScope(fixture) { scope in
				let days = dates.enumerated().map { index, date in
					readabilityDay(date, tokens: (index + 1) * 100, cost: String(90 - index), incomplete: index == incompleteIndex)
				}
				scope["daily"] = ["available": true, "items": days]
			}
			let model = try readabilityModel(snapshot, kind: .magnitude, period: .thirtyDays)
			XCTAssertEqual(model.period?.period, "30d")
			for (family, first) in [(WidgetFamily.systemSmall, 83), (.systemMedium, 70), (.systemLarge, 0)] {
				let trend = model.magnitudeTrend(family: family)
				let usesTokens = incompleteIndex.map { $0 >= first } ?? false
				XCTAssertEqual(trend.items.map(\.date), Array(dates[first...]))
				XCTAssertEqual(trend.unitKey, usesTokens ? "Tokens" : "Cost (USD)")
				let expected: [Double] = (first ..< 90).map { index in
					let value = usesTokens ? (index + 1) * 100 : 90 - index
					return Double(value)
				}
				XCTAssertEqual(trend.values, expected)
				XCTAssertEqual(trend.peakIndex, usesTokens ? 89 - first : 0)
			}
		}
	}

	func testAccessibilityDescriptorsNameMetricsAndSummarizeCharts() throws {
		let snapshot = try widgetFixture("snapshot-complete")
		let generated = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let entry = AgentDeckWidgetEntry(
			date: generated, snapshot: snapshot, kind: .magnitude,
			client: .all, period: .thirtyDays, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: generated)
		let scope = try XCTUnwrap(model.scope)
		let series = model.magnitudeTrend(family: .systemSmall)
		let trend = WidgetAccessibility.trend(series)

		XCTAssertEqual(trend.label, WidgetCopy.text("Usage trend"))
		let first = try XCTUnwrap(series.items.first)
		let last = try XCTUnwrap(series.items.last)
		let peak = series.items[try XCTUnwrap(series.peakIndex)]
		XCTAssertTrue(trend.value.contains("\(WidgetFormat.date(first.date)) – \(WidgetFormat.date(last.date))"))
		XCTAssertTrue(trend.value.contains(WidgetCopy.text(series.unitKey)))
		XCTAssertTrue(trend.value.contains("\(WidgetCopy.text("Peak")): \(WidgetFormat.date(peak.date))"))
		let empty = WidgetAccessibility.trend(WidgetMagnitudeTrend(items: []))
		XCTAssertEqual(empty.value, WidgetCopy.text("Data unavailable"))

		let hourGrid = WidgetAccessibility.hourGrid(scope.rhythm)
		XCTAssertEqual(hourGrid.label, WidgetCopy.text("Activity by hour"))
		XCTAssertTrue(hourGrid.value.contains(WidgetCopy.text("Date range")))
		XCTAssertTrue(hourGrid.value.contains(WidgetCopy.text("Peak")))

		let provider = WidgetAccessibility.metric(label: "Official", values: ["$1.25", "88.3%"])
		XCTAssertEqual(provider.label, "Official", "the provider name must be announced before its values")
		XCTAssertEqual(provider.value, "$1.25, 88.3%")
	}

	func testAccessibilityTrendDirectionUsesTheRenderedSeriesEndpoints() {
		XCTAssertEqual(WidgetAccessibility.trendDirection([1, 2]), WidgetCopy.text("Rising"))
		XCTAssertEqual(WidgetAccessibility.trendDirection([2, 1]), WidgetCopy.text("Falling"))
		XCTAssertEqual(WidgetAccessibility.trendDirection([2, 2]), WidgetCopy.text("Steady"))
	}

	@MainActor
	func testMagnitudeLargePricingAgreesAcrossReadoutBadgeFooterAndAccessibility() throws {
		let fixture = try widgetFixture("snapshot-complete")
		let cases: [(knownCost: String, amount: String, qualifier: WidgetQualifier, en: String, zh: String)] = [
			("0.00", "—", .noEstimate, "No estimate", "无估价"),
			("3.25", "≈$3.25", .incompleteCost, "Cost incomplete", "成本不完整"),
		]
		for expected in cases {
			let snapshot = try snapshotEditingReadabilityScope(fixture) { scope in
				var periods = try XCTUnwrap(scope["periods"] as? [String: Any])
				var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
				let index = try XCTUnwrap(items.firstIndex { $0["period"] as? String == "30d" })
				var totals = try XCTUnwrap(items[index]["totals"] as? [String: Any])
				totals["provider_cost"] = nil
				totals["known_provider_cost"] = expected.knownCost
				totals["pricing_complete"] = false
				totals["unpriced_components"] = 3
				items[index]["totals"] = totals
				periods["items"] = items
				scope["periods"] = periods
			}
			let model = try readabilityModel(snapshot, kind: .magnitude, period: .thirtyDays)
			let period = try XCTUnwrap(model.period)
			let price = WidgetMagnitudePrice(period.totals)
			let qualifiers = model.qualifiers(family: .systemLarge)
			XCTAssertEqual(price.amount, expected.amount)
			XCTAssertEqual(qualifiers, [expected.qualifier])

			for language in ["en", "zh-Hans"] {
				let bundle = try readabilityBundle(language)
				let isChinese = language == "zh-Hans"
				let status = isChinese ? expected.zh : expected.en
				let unpriced = isChinese ? "3 未定价" : "3 unpriced"
				let volume = "\(WidgetFormat.tokens(period.totals.tokens)) \(WidgetCopy.text("Tokens", bundle: bundle))"
				let headline = WidgetMagnitudeLargeHeadline(price: price, period: .thirtyDays, volume: volume, bundle: bundle)
				let footer = WidgetFooterPresentation(qualifiers: qualifiers, relativeTime: nil, bundle: bundle)
				XCTAssertEqual(headline.badgeText, "\(status) · \(unpriced)", language)
				XCTAssertEqual(footer.qualifierText, status, language)
				XCTAssertEqual(headline.accessibility, WidgetAccessibilityDescriptor(
					label: isChinese ? "30 天" : "30 days", value: "\(expected.amount), \(volume), \(status)"
				), language)

				let content = headline
					.environment(\.colorScheme, .dark)
					.frame(width: WidgetLayoutContract.canvas(.systemLarge).width)
					.padding(8)
					.background(Color(red: 0.071, green: 0.082, blue: 0.110))
				let renderer = ImageRenderer(content: content)
				renderer.scale = 5
				let image = try XCTUnwrap(renderer.cgImage)
				let lines = try recognizedLines(image, languages: [isChinese ? "zh-Hans" : "en-US"])
				let rendered = lines.joined().filter { !$0.isWhitespace }
				let other = try XCTUnwrap(cases.first { $0.qualifier != expected.qualifier })
				let otherStatus = isChinese ? other.zh : other.en
				XCTAssertTrue(rendered.contains(status.filter { !$0.isWhitespace }), "\(language): \(lines)")
				XCTAssertFalse(rendered.contains(otherStatus.filter { !$0.isWhitespace }), "\(language): \(lines)")
				if expected.qualifier == .incompleteCost {
					XCTAssertTrue(rendered.contains("3.25"), "\(language): \(lines)")
				}
			}
		}
	}

	func testRhythmCalendarMarksExactTokenPeaksAndReadsEveryTiedDate() throws {
		let fixture = try widgetFixture("snapshot-complete")
		let dates = ["2026-08-10", "2026-08-11", "2026-08-12", "2026-08-13"]
		let locale = Locale(identifier: "en_US")
		let english = try readabilityBundle("en")
		let chinese = try readabilityBundle("zh-Hans")
		for (tokens, peaks, visible) in [
			([0, 0, 0, 0], [], nil),
			([0, 0, 0, 100], [3], "Aug 13"),
			([100, 99, 0, 100], [0, 3], "Aug 10, Aug 13"),
			([100, 100, 100, 99], [0, 1, 2], "Aug 12 · 3 peak days"),
		] as [([Int], [Int], String?)] {
			let snapshot = try snapshotEditingReadabilityScope(fixture) { scope in
				let costs = ["7.00", "7.00", "1.00", "3.00"]
				let days = dates.indices.map { readabilityDay(dates[$0], tokens: tokens[$0], cost: costs[$0]) }
				scope["daily"] = ["available": true, "items": days]
			}
			let calendar = try readabilityModel(snapshot, kind: .rhythm).rhythmCalendar
			XCTAssertEqual(calendar.peakDates, peaks.map { dates[$0] })
			XCTAssertEqual(calendar.items.indices.filter { calendar.isPeak(calendar.items[$0]) }, peaks)
			XCTAssertEqual(calendar.items.map(calendar.level), tokens.map { $0 == 0 ? 0 : 5 })
			XCTAssertEqual(calendar.peakText(bundle: english, locale: locale), visible)
			let englishValue = WidgetAccessibility.calendar(calendar, bundle: english, locale: locale).value
			let chineseValue = WidgetAccessibility.calendar(calendar, bundle: chinese, locale: locale).value
			if peaks.isEmpty {
				XCTAssertTrue(englishValue.hasSuffix("No activity"))
				XCTAssertTrue(chineseValue.hasSuffix("暂无活动"))
			} else {
				let peakDates = peaks.map { WidgetFormat.date(dates[$0], locale: locale) }.joined(separator: ", ")
				XCTAssertTrue(englishValue.hasSuffix("Peak: \(peakDates), 100 Tokens"))
				XCTAssertTrue(chineseValue.contains("峰值: \(peakDates), 100"))
			}
		}
	}

	func testTrustCoverageUsesScopedTodayCountsInMediumAndLarge() throws {
		let fixture = try widgetFixture("snapshot-complete")
		let english = try readabilityBundle("en")
		let chinese = try readabilityBundle("zh-Hans")
		let cases: [(Int?, Int, Bool, Double?, String, String, String)] = [
			(1, 2, false, nil, "—", "Pricing unavailable", "计价不可用"),
			(nil, 0, true, nil, "—", "Pricing unavailable", "计价不可用"),
			(0, 0, true, nil, "—", "Nothing to price", "无需计价的调用"),
			(0, 3, true, 0, "0%", "0%, 3 unpriced events", "0%, 3 次未计价调用"),
			(1, 2499, true, 0.0004, "0%", "Above zero, displayed as 0%", "大于零，显示为 0%"),
			(1, 499, true, 0.002, "0.2%", "0.2%", "0.2%"),
			(1, 2, true, 1.0 / 3, "33.3%", "33.3%, 2 unpriced events", "33.3%, 2 次未计价调用"),
		]
		for (priced, unpriced, available, fraction, text, expectedEN, expectedZH) in cases {
			for hasProviders in [true, false] {
				let snapshot = try trustReadabilityFixture(
					fixture, priced: priced, unpriced: unpriced, available: available, hasProviders: hasProviders
				)
				let model = try readabilityModel(snapshot, kind: .trust, client: .codex, period: .sevenDays)
				XCTAssertNotNil(model.trustHeadline)
				XCTAssertEqual(!model.trustProviders.isEmpty, hasProviders)
				XCTAssertNil(model.trustCoverage(family: .systemSmall))
				for family in [WidgetFamily.systemMedium, .systemLarge] {
					let coverage = try XCTUnwrap(model.trustCoverage(family: family))
					let share = coverage.share
					XCTAssertEqual(share.text, text)
					XCTAssertEqual(share.outlineDash.isEmpty, fraction != nil)
					XCTAssertEqual(share.roundsToZero, unpriced == 2499)
					XCTAssertEqual(share.fillWidth(in: 247), 247 * (fraction ?? 0), accuracy: 0.000001)
					XCTAssertEqual(share.isSubpixel(width: 247, scale: 1), unpriced == 2499 || unpriced == 499)
					let expectedSuffixEN = unpriced > 3 ? ", \(unpriced.formatted()) unpriced events" : ""
					let expectedSuffixZH = unpriced > 3 ? ", \(unpriced.formatted()) 次未计价调用" : ""
					XCTAssertEqual(WidgetAccessibility.pricingCoverage(coverage, bundle: english),
						WidgetAccessibilityDescriptor(label: "Pricing coverage", value: expectedEN + expectedSuffixEN))
					XCTAssertEqual(WidgetAccessibility.pricingCoverage(coverage, bundle: chinese),
						WidgetAccessibilityDescriptor(label: "定价覆盖", value: expectedZH + expectedSuffixZH))
				}
			}
		}
	}

	@MainActor
	func testTrustLargeRendersZeroCoverageAndUnpricedSummaryWithoutProviders() throws {
		let snapshot = try trustReadabilityFixture(
			widgetFixture("snapshot-complete"), priced: 0, unpriced: 3, available: true, hasProviders: false
		)
		let model = try readabilityModel(snapshot, kind: .trust, client: .codex)
		let lines = try ocrLines(entry: model.entry, family: .systemLarge)
		XCTAssertTrue(lines.contains { $0.contains("Pricing coverage") }, "\(lines)")
		XCTAssertTrue(lines.contains("0%"), "\(lines)")
		XCTAssertTrue(lines.contains { $0.contains("3 unpriced events") }, "\(lines)")
		XCTAssertTrue(lines.contains { $0.contains("usage-readability-model") }, "\(lines)")
		XCTAssertFalse(lines.contains { $0.contains("By provider") }, "\(lines)")
	}

	func testCompositionStackProportionsExcludeGapsAndKeepTinySegments() throws {
		let fixture = try widgetFixture("snapshot-complete")
		let snapshot = try snapshotWithTokenParts(fixture, [
			"claude": ["today": (10_000, 4, 20, 9976, 0)],
		])
		let items = try mixItems(snapshot, client: .claude, period: .today)
		let shares = items.map(\.share)
		XCTAssertEqual(shares.map(\.text), ["0%", "0.2%", "99.8%", "0%"])
		XCTAssertEqual(shares.map(\.roundsToZero), [true, false, false, false])
		let layout = WidgetTokenStackLayout(shares: shares, width: 247)
		for (index, fraction) in [0.0004, 0.002, 0.9976, 0].enumerated() {
			XCTAssertEqual(layout.segments[index].width, 245 * fraction, accuracy: 0.000001)
		}
		XCTAssertEqual(layout.segments[1].offset - layout.segments[0].width, 1, accuracy: 0.000001)
		XCTAssertEqual(layout.segments[2].offset + layout.segments[2].width, 247, accuracy: 0.000001)
		XCTAssertEqual(items.indices.filter { layout.isSubpixel(at: $0, scale: 1) }, [0, 1])
		let single = WidgetTokenStackLayout(shares: [WidgetShare(nil), WidgetShare("100.00"), WidgetShare("0.00")], width: 247)
		XCTAssertEqual(single.segments.map(\.width), [0, 247, 0])
		XCTAssertEqual(single.segments[1].offset, 0)
	}

	func testCompositionSingleModelKeepsTinyAndMissingSharesDistinct() throws {
		let english = try readabilityBundle("en")
		let chinese = try readabilityBundle("zh-Hans")
		let fixture = try widgetFixture("snapshot-complete")
		let name = "gemini-4-neon-xhigh-with-a-long-model-suffix"
		for reported in ["0.00", nil] as [String?] {
			let snapshot = try snapshotEditingReadabilityScope(fixture) { scope in
				var periods = try XCTUnwrap(scope["periods"] as? [String: Any])
				var items = try XCTUnwrap(periods["items"] as? [[String: Any]])
				let today = try XCTUnwrap(items.firstIndex { $0["period"] as? String == "today" })
				var totals = try XCTUnwrap(items[today]["totals"] as? [String: Any])
				totals["tokens"] = 1_000_000
				items[today]["totals"] = totals
				var row: [String: Any] = [
					"client": "antigravity", "model": name,
					"value": ["tokens": 5, "events": 1, "provider_cost": "0", "cost_incomplete": false],
				]
				row["share"] = reported
				items[today]["models"] = [row]
				periods["items"] = items
				scope["periods"] = periods
			}
			let model = try readabilityModel(snapshot, kind: .composition)
			let period = try XCTUnwrap(model.period)
			XCTAssertEqual(period.models.count, 1)
			let item = try XCTUnwrap(period.models.first)
			let share = model.modelShare(item, period: period)
			let display = model.modelDisplay(item)
			let englishAX = WidgetAccessibility.topModel(period: period, top: item, display: display, share: share, bundle: english)
			let chineseAX = WidgetAccessibility.topModel(period: period, top: item, display: display, share: share, bundle: chinese)
			XCTAssertTrue(englishAX.label.hasSuffix("\(name) · Antigravity"))
			XCTAssertTrue(chineseAX.label.hasSuffix("\(name) · Antigravity"))
			if reported != nil {
				XCTAssertEqual(share.fraction ?? -1, 0.000005, accuracy: 0.00000001)
				XCTAssertEqual(share.text, "0%")
				XCTAssertTrue(share.roundsToZero)
				XCTAssertTrue(englishAX.value.hasPrefix("Above zero, displayed as 0%"))
				XCTAssertTrue(chineseAX.value.hasPrefix("大于零，显示为 0%"))
			} else {
				XCTAssertNil(share.fraction)
				XCTAssertEqual(share.text, "—")
				XCTAssertFalse(share.roundsToZero)
				XCTAssertTrue(englishAX.value.hasPrefix("Share unavailable"))
				XCTAssertTrue(chineseAX.value.hasPrefix("占比不可用"))
			}
		}
	}

	private func readabilityModel(
		_ snapshot: WidgetDesktopSnapshotV1, kind: AgentDeckWidgetKind, client: WidgetClient = .all,
		period: WidgetPeriod = .today
	) throws -> WidgetSurfaceModel {
		let generated = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		return WidgetSurfaceModel(entry: AgentDeckWidgetEntry(
			date: generated, outcome: .loaded(snapshot), kind: kind, client: client, period: period
		), now: generated)
	}

	private func readabilityBundle(_ language: String) throws -> Bundle {
		let path = try XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: language, ofType: "lproj"))
		return try XCTUnwrap(Bundle(path: path))
	}

	private func snapshotEditingReadabilityScope(
		_ snapshot: WidgetDesktopSnapshotV1, client: String = "all", edit: (inout [String: Any]) throws -> Void
	) throws -> WidgetDesktopSnapshotV1 {
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? [String: Any])
		var usage = try XCTUnwrap(root["usage"] as? [String: Any])
		var presentation = try XCTUnwrap(usage["presentation"] as? [String: Any])
		var scopes = try XCTUnwrap(presentation["scopes"] as? [[String: Any]])
		let index = try XCTUnwrap(scopes.firstIndex { $0["client"] as? String == client })
		try edit(&scopes[index])
		presentation["scopes"] = scopes
		usage["presentation"] = presentation
		root["usage"] = usage
		return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: root))
	}

	private func readabilityDay(_ date: String, tokens: Int, cost: String, incomplete: Bool = false) -> [String: Any] {
		["date": date, "value": ["tokens": tokens, "events": tokens > 0 ? 1 : 0, "provider_cost": cost, "cost_incomplete": incomplete]]
	}

	private func trustReadabilityFixture(
		_ fixture: WidgetDesktopSnapshotV1, priced: Int?, unpriced: Int, available: Bool, hasProviders: Bool
	) throws -> WidgetDesktopSnapshotV1 {
		try snapshotEditingReadabilityScope(fixture, client: "codex") { scope in
			var prices: [[String: Any]] = [
				["period": "7d", "priced_events": 10, "unpriced_events": 0, "coverage": "100.00", "unpriced_identifiers": []],
			]
			if let priced {
				prices.append([
					"period": "today", "priced_events": priced, "unpriced_events": unpriced,
					"coverage": "0.00", "unpriced_identifiers": unpriced == 0 ? [] : ["codex/usage-readability-model"],
				])
			}
			scope["pricing"] = ["available": available, "items": prices]
			if !hasProviders {
				var quality = try XCTUnwrap(scope["quality"] as? [String: Any])
				let items = try XCTUnwrap(quality["items"] as? [[String: Any]])
				quality["items"] = items.filter { $0["provider"] == nil }
				scope["quality"] = quality
			}
		}
	}

	func testEmptyIsPerWidgetRatherThanProjectionWide() throws {
		let snapshot = try snapshotWithEmptyToday(widgetFixture("snapshot-complete"), client: "all")
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let magnitude = AgentDeckWidgetEntry(
			date: now, snapshot: snapshot, kind: .magnitude,
			client: .all, period: .today, isPlaceholder: false
		)
		let rhythm = AgentDeckWidgetEntry(
			date: now, snapshot: snapshot, kind: .rhythm,
			client: .all, period: .thirtyDays, isPlaceholder: false
		)

		XCTAssertTrue(WidgetSurfaceModel(entry: magnitude, now: now).qualifiers.contains(.empty))
		XCTAssertFalse(WidgetSurfaceModel(entry: rhythm, now: now).qualifiers.contains(.empty))
	}

	func testTrustKeepsTheUnattributedAmountWhenPricingIsIncomplete() throws {
		let snapshot = try snapshotWithUnpricedToday(widgetFixture("snapshot-complete"), client: "all")
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let entry = AgentDeckWidgetEntry(
			date: now, snapshot: snapshot, kind: .trust,
			client: .all, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: now)

		XCTAssertEqual(model.trustTiers.map(\.quality), ["determinable", "inferred", "unattributed"])
		let unattributed = try XCTUnwrap(model.trustTiers.first { $0.quality == "unattributed" })
		XCTAssertEqual(unattributed.amount, .tokens("1.8k"))
		XCTAssertTrue(unattributed.costIncomplete)
		XCTAssertNil(unattributed.share)
		XCTAssertEqual(model.trustTiers.first { $0.quality == "inferred" }?.amount, .cost("$0.00"))

		let headline = try XCTUnwrap(model.trustHeadline)
		XCTAssertEqual(headline.quality, "determinable")
		XCTAssertNil(headline.share, "an unavailable share must not become the small headline")

		let pricing = try XCTUnwrap(model.trustPricing)
		XCTAssertTrue(pricing.incomplete)
		XCTAssertEqual(pricing.pricedEvents, 0)
		XCTAssertEqual(model.trustCoverage(family: .systemMedium)?.share.text, "0%")
		XCTAssertEqual(pricing.unpricedIdentifiers, ["claude/claude-sonnet-5", "codex/gpt-5"])
		XCTAssertTrue(model.trustCostIncomplete, "every size must state that cost is incomplete")
		XCTAssertFalse(model.qualifiers.contains(.empty), "1800 unattributed tokens are not an empty period")
	}

	func testTrustUsesTheDeterminableShareOnlyWhileItIsMeaningful() throws {
		let snapshot = try snapshotWithPricedToday(widgetFixture("snapshot-complete"), client: "all")
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let entry = AgentDeckWidgetEntry(
			date: now, snapshot: snapshot, kind: .trust,
			client: .all, period: .today, isPlaceholder: false
		)
		let model = WidgetSurfaceModel(entry: entry, now: now)
		let headline = try XCTUnwrap(model.trustHeadline)

		XCTAssertEqual(headline.share, "62.50")
		XCTAssertEqual(headline.amount, .cost("$1.25"))
		XCTAssertFalse(headline.costIncomplete)
		XCTAssertEqual(model.trustTiers.first { $0.quality == "unattributed" }?.amount, .cost("$0.25"))
		XCTAssertFalse(model.trustCostIncomplete)
		XCTAssertEqual(model.trustCoverage(family: .systemLarge)?.share.text, "100%")

		let unpriced = WidgetSurfaceModel(entry: AgentDeckWidgetEntry(
			date: now, snapshot: try snapshotWithUnpricedToday(snapshot, client: "all"), kind: .trust,
			client: .all, period: .today, isPlaceholder: false
		), now: now)
		XCTAssertFalse(unpriced.trustTiers.contains { $0.costIncomplete })
		XCTAssertTrue(unpriced.trustCostIncomplete, "missing prices alone leave the cost incomplete")
	}

	private func expectedSections(_ kind: AgentDeckWidgetKind, family: WidgetFamily) -> [String] {
		switch (kind, family) {
		case (.magnitude, .systemSmall): ["headline", "volume", "mini-bars"]
		case (.magnitude, .systemMedium): ["periods", "mini-bars", "date-axis"]
		case (.magnitude, .systemLarge): ["headline", "volume", "periods", "area", "date-axis", "statistics"]
		case (.composition, .systemSmall): ["eyebrow", "top-model", "headline-share", "share-track", "volume"]
		case (.composition, .systemMedium): ["models", "share-tracks"]
		case (.composition, .systemLarge): ["models", "share-tracks", "token-mix", "clients"]
		case (.trust, .systemSmall): ["eyebrow", "headline", "share-track", "support"]
		case (.trust, .systemMedium): ["quality", "share-tracks", "coverage"]
		case (.trust, .systemLarge): ["eyebrow", "headline", "quality", "providers", "pricing-summary"]
		case (.rhythm, .systemSmall): ["eyebrow", "active-days", "busiest"]
		case (.rhythm, .systemMedium): ["hour-axis", "legend", "hour-grid"]
		case (.rhythm, .systemLarge): ["legend", "hour-axis", "hour-grid", "daily-grid", "day-statistics"]
		case (.quota, .systemSmall): ["client", "tightest-window", "attribution"]
		case (.quota, .systemMedium): ["client", "windows", "attribution"]
		case (.quota, .systemLarge): ["clients", "windows", "attribution", "login"]
		case (.quota, .systemExtraLarge): ["clients", "windows", "attribution", "login"]
		case (.clientComparison, .systemExtraLarge): ["clients", "tokens", "cost", "coverage", "trend"]
		default: []
		}
	}

	private func prototypePeriod(kind: AgentDeckWidgetKind, family: WidgetFamily) -> WidgetPeriod {
		guard kind == .magnitude || kind == .composition else {
			return kind == .rhythm ? .thirtyDays : .today
		}
		return family == .systemLarge ? .thirtyDays : .today
	}

	private func familyName(_ family: WidgetFamily) -> String {
		switch family {
		case .systemSmall: "small"
		case .systemMedium: "medium"
		case .systemLarge: "large"
		default: "other"
		}
	}

	@MainActor
	func testConfiguredQuotaIntentRenderingsAtNativeSizesAreAttached() throws {
		let snapshot = try antigravityWidgetFixture()
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { snapshot }), now: { now })
		for configured in QuotaWidgetClient.allCases {
			let entry = provider.entry(configuration: quotaIntent(configured))
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				for scheme in [ColorScheme.light, .dark] {
					let size = WidgetLayoutContract.canvas(family)
					let view = AgentDeckWidgetView(entry: entry, familyOverride: family)
						.environment(\.colorScheme, scheme)
						.frame(width: size.width, height: size.height)
						.background(scheme == .dark ? Color.black : Color.white)
					let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
					let image = try XCTUnwrap(NSBitmapImageRep(data: png))
					XCTAssertEqual(image.size, NSSize(width: size.width, height: size.height))
					let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
					attachment.name = "Configured quota — \(configured.rawValue) \(familyName(family)) \(scheme)"
					attachment.lifetime = .keepAlways
					add(attachment)
				}
			}
		}
	}

	@MainActor
	private func renderedViewPNG<Content: View>(_ content: Content, size: NSSize) throws -> Data {
		let hosting = NSHostingView(rootView: content)
		hosting.frame = NSRect(origin: .zero, size: size)
		hosting.layoutSubtreeIfNeeded()
		hosting.displayIfNeeded()
		let representation = try XCTUnwrap(hosting.bitmapImageRepForCachingDisplay(in: hosting.bounds))
		hosting.cacheDisplay(in: hosting.bounds, to: representation)
		return try XCTUnwrap(representation.representation(using: .png, properties: [:]))
	}
}

@MainActor
private final class QuotaGeometryCapture {
	var frames = [String: CGRect]()
	var readingOrder = [QuotaBlockAccessibilityNode]()
	var shown = [String: [String]]()
	var windows = [String: WidgetAccessibilityDescriptor]()
	var layout = QuotaLayoutMeasurements()
}

@MainActor
private final class WidgetFailureRenderCapture {
	var frames = [WidgetFailureAccessibilityRole: CGRect]()
	var accessibilityNodes = [WidgetFailureAccessibilityNode]()
}

private struct WidgetFailureRenderProbe<Content: View>: View {
	let content: Content
	let capture: WidgetFailureRenderCapture

	var body: some View {
		content
			.onPreferenceChange(WidgetFailureGeometryPreferenceKey.self) { capture.frames = $0 }
			.onPreferenceChange(WidgetFailureAccessibilityPreferenceKey.self) { capture.accessibilityNodes = $0 }
	}
}

private struct QuotaGeometryProbe<Content: View>: View {
	let content: Content
	let capture: QuotaGeometryCapture

	var body: some View {
		content.onPreferenceChange(QuotaWidgetGeometryPreferenceKey.self) { capture.frames = $0 }
			.onPreferenceChange(QuotaBlockAccessibilityPreferenceKey.self) { capture.readingOrder = $0 }
			.onPreferenceChange(QuotaShownWindowsPreferenceKey.self) { capture.shown = $0 }
			.onPreferenceChange(QuotaWindowAccessibilityPreferenceKey.self) { capture.windows = $0 }
			.onPreferenceChange(QuotaLayoutPreferenceKey.self) { capture.layout = $0 }
	}
}

// MARK: Task 7 — session scope summary, Go → DesktopWire → host → App Group → Widget

private final class WidgetBatchBundleMarker {}

/// The Go producer's `desktop session-scope` envelopes, decoded through the
/// production DesktopWire decoder.
private struct WidgetBatchResource {
	let asOf: String
	let batches: [String: [DesktopSessionScopeViewV1]]
	let popover: DesktopSessionScopeViewV1
	let oracle: [String: [String: (count: Int, unknown: Int)]]

	static func load() throws -> WidgetBatchResource {
		let url = try XCTUnwrap(Bundle(for: WidgetBatchBundleMarker.self).url(forResource: "session-scope-batch", withExtension: "json"))
		let root = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
		func view(_ object: Any) throws -> DesktopSessionScopeViewV1 {
			try decodeDesktopSessionScopeEnvelopeV1(JSONSerialization.data(withJSONObject: object))
		}
		let rawBatches = try XCTUnwrap(root["batches"] as? [String: [Any]])
		let rawOracle = try XCTUnwrap(root["oracle"] as? [String: [String: [String: Int]]])
		return WidgetBatchResource(
			asOf: try XCTUnwrap(root["as_of"] as? String),
			batches: try rawBatches.mapValues { try $0.map(view) },
			popover: try view(XCTUnwrap(root["popover"])),
			oracle: rawOracle.mapValues { rows in rows.mapValues { (count: $0["count"] ?? -1, unknown: $0["unknown"] ?? -1) } }
		)
	}
}

private struct WidgetBatchReaderError: Error {}

/// Go's answers by selection; records which scopes the host asked for.
private actor WidgetBatchReader: WidgetSessionScopeReading {
	private var views: [DesktopSessionScopeSelectionV1: DesktopSessionScopeViewV1]
	private(set) var scopes = [DesktopSessionScopeV1]()
	var failing = false

	init(_ views: [DesktopSessionScopeViewV1]) {
		self.views = Dictionary(uniqueKeysWithValues: views.compactMap { view in view.selection.map { ($0, view) } })
	}

	func fail() { failing = true }

	func widgetSessionScopeView(_ selection: DesktopSessionScopeSelectionV1, generationID: String?, asOf: String) async throws -> DesktopSessionScopeViewV1 {
		scopes.append(selection.scope)
		guard !failing, let view = views[selection] else { throw WidgetBatchReaderError() }
		return view
	}
}

private let widgetBatchClock: @Sendable () -> Date = { ISO8601DateFormatter().date(from: "2026-08-13T10:00:00Z")! }

extension WidgetPresentationTests {
	private func appGroupWrite(_ summary: AppGroupSessionScopeSummarySetV1?, to directory: URL) throws -> WidgetDesktopSnapshotV1 {
		let url = try XCTUnwrap(Bundle(for: WidgetBatchBundleMarker.self).url(forResource: "snapshot-complete", withExtension: "json"))
		let envelope = try decodeDesktopWireEnvelopeV1(Data(contentsOf: url))
		try AppGroupSnapshotStore(directoryURL: directory).write(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: summary))
		return try WidgetSnapshotReader(directoryURL: directory).read()
	}

	private func row(_ snapshot: WidgetDesktopSnapshotV1, _ client: WidgetClient, _ period: WidgetPeriod) -> WidgetSessionScopeRow {
		let entry = AgentDeckWidgetEntry(date: widgetBatchClock(), outcome: .loaded(snapshot), kind: .magnitude, client: client, period: period)
		return WidgetSurfaceModel(entry: entry, now: entry.date).sessionScopeRow
	}

	private func temporaryAppGroup() -> URL {
		let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		addTeardownBlock { try? FileManager.default.removeItem(at: url) }
		return url
	}

	/// The L3 joint fixture: Go's twelve Auxiliary answers (each client's
	/// today/7d/30d deliberately distinct) reach every actual Widget client ×
	/// period as the same-publication oracle's figure, while the Popover's
	/// temporary Work choice never enters. Confirming All replaces the whole
	/// batch; a failed batch keeps every old figure, marked stale.
	func testJointFixtureCarriesGoFiguresToEveryActualClientAndPeriod() async throws {
		let resource = try WidgetBatchResource.load()
		let auxiliary = try XCTUnwrap(resource.batches["auxiliary"])
		let directory = temporaryAppGroup()
		// The Popover's Work view exists alongside, as it would in the App.
		let reader = WidgetBatchReader(auxiliary + [resource.popover])
		let collector = WidgetSessionScopeBatchCollector(reader: reader, now: widgetBatchClock)
		guard case let .accepted(first) = await collector.collect(default: auxiliary[0].default) else { return XCTFail("rejected") }
		let snapshot = try appGroupWrite(first, to: directory)
		var figures = Set<Int>()
		for client in WidgetClient.allCases {
			for period in WidgetPeriod.allCases {
				let oracle = try XCTUnwrap(resource.oracle["auxiliary"]?["\(client.rawValue)/\(period.rawValue)"])
				XCTAssertEqual(row(snapshot, client, period), .value(scope: .auxiliary, count: oracle.count, unknownCount: 0, retainedAt: nil), "\(client)/\(period)")
				figures.insert(oracle.count)
			}
		}
		XCTAssertEqual(figures.count, 12, "every combination's figure is distinct, so none can be borrowed")
		let scopes = await reader.scopes
		XCTAssertEqual(Set(scopes), [.auxiliary], "the Popover's Work selection is never read")

		// Switching only the Popover changes nothing the host publishes.
		let bytes = try Data(contentsOf: directory.appendingPathComponent(WidgetSnapshotReader.fileName))
		guard case let .accepted(again) = await collector.collect(default: auxiliary[0].default) else { return XCTFail("rejected") }
		XCTAssertEqual(again, first)
		_ = try appGroupWrite(again, to: directory)
		XCTAssertEqual(try Data(contentsOf: directory.appendingPathComponent(WidgetSnapshotReader.fileName)), bytes)

		// Confirmed All: only a complete new batch replaces the figures, whole.
		let all = try XCTUnwrap(resource.batches["all"])
		// The host has read the newly confirmed All default from its publication.
		guard case let .accepted(replaced) = await WidgetSessionScopeBatchCollector(reader: WidgetBatchReader(all), now: widgetBatchClock)
			.collect(default: all[0].default)
		else { return XCTFail("rejected") }
		let allSnapshot = try appGroupWrite(replaced, to: directory)
		for client in WidgetClient.allCases {
			for period in WidgetPeriod.allCases {
				let oracle = try XCTUnwrap(resource.oracle["all"]?["\(client.rawValue)/\(period.rawValue)"])
				XCTAssertEqual(row(allSnapshot, client, period), .value(scope: .all, count: oracle.count, unknownCount: oracle.unknown, retainedAt: nil))
			}
		}

		// A failed batch publishes the previous accepted set whole, stale.
		let failing = WidgetBatchReader(all)
		await failing.fail()
		let outcome = await WidgetSessionScopeBatchCollector(reader: failing, now: widgetBatchClock).collect(default: all[0].default)
		XCTAssertEqual(outcome, .rejected(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable))
		let staleSnapshot = try appGroupWrite(replaced.retained(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable), to: directory)
		XCTAssertEqual(row(staleSnapshot, .codex, .sevenDays), .value(
			scope: .all, count: try XCTUnwrap(resource.oracle["all"]?["codex/7d"]).count,
			unknownCount: try XCTUnwrap(resource.oracle["all"]?["codex/7d"]).unknown, retainedAt: widgetBatchClock()
		), "a kept batch carries its own success time, not the snapshot's")
	}

	/// Codec rules: each malformed form degrades only the session row; the
	/// card and its usage stay readable.
	func testSummaryCodecDegradesOnlyTheSessionRow() throws {
		let item: [String: Any] = [
			"available": true, "scope": "work", "count": 5, "unknown_count": 2, "client": "codex", "period": "7d",
			"publication_id": "g", "generated_at": "2026-08-13T10:00:00Z",
		]
		func snapshot(_ summary: Any?) throws -> WidgetDesktopSnapshotV1 {
			let base = try widgetFixture("snapshot-complete")
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(base)) as? [String: Any])
			object["session_scope_summary"] = summary
			return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		}
		func set(_ items: [[String: Any]], stale: Bool = false) -> [String: Any] {
			["stale": stale, "reason": NSNull(), "items": items]
		}
		func edited(_ change: (inout [String: Any]) -> Void) -> [String: Any] {
			var copy = item
			change(&copy)
			return copy
		}
		XCTAssertEqual(row(try snapshot(set([item])), .codex, .sevenDays), .value(scope: .work, count: 5, unknownCount: 2, retainedAt: nil))
		XCTAssertEqual(row(try snapshot(set([edited { $0["unknown_count"] = NSNull() }])), .codex, .sevenDays),
			.value(scope: .work, count: 5, unknownCount: nil, retainedAt: nil), "null is unknown coverage")
		let unavailable: [(String, Any?)] = [
			("legacy file", nil),
			("not an object", "invalid"),
			("missing unknown_count", set([edited { $0.removeValue(forKey: "unknown_count") }])),
			("negative count", set([edited { $0["count"] = -1 }])),
			("unknown above count", set([edited { $0["unknown_count"] = 6 }])),
			("unknown scope", set([edited { $0["scope"] = "maintenance" }])),
			("not available", set([edited { $0["available"] = false }])),
			("auxiliary with unknown", set([edited { $0["scope"] = "auxiliary"; $0["unknown_count"] = 1 }])),
			("auxiliary with null unknown", set([edited { $0["scope"] = "auxiliary"; $0["unknown_count"] = NSNull() }])),
			("no publication", set([edited { $0["publication_id"] = "" }])),
			("bad time", set([edited { $0["generated_at"] = "yesterday" }])),
			("another client", set([edited { $0["client"] = "claude" }])),
			("another period", set([edited { $0["period"] = "30d" }])),
			("duplicate", set([item, item])),
			("empty unavailable set", set([])),
			// ASC-WS-R1-F3: reason is a closed safe enum; an unknown code is
			// never read as a trustworthy summary, stale or not.
			("unknown reason", ["stale": false, "reason": "future_reason", "items": [item]]),
			("unknown reason on a kept set", ["stale": true, "reason": "future_reason", "items": [item]]),
			("non-string reason", ["stale": false, "reason": 7, "items": [item]]),
		]
		for (name, summary) in unavailable {
			let value = try snapshot(summary)
			XCTAssertEqual(row(value, .codex, .sevenDays), .unavailable, name)
			let entry = AgentDeckWidgetEntry(date: widgetBatchClock(), outcome: .loaded(value), kind: .magnitude, client: .codex, period: .sevenDays)
			XCTAssertEqual(WidgetSurfaceModel(entry: entry, now: entry.date).surface, .data, "\(name): usage stays readable")
		}
		// Every known reason keeps a well-formed kept set readable.
		for reason in DesktopSessionScopeSummaryReasonV1.allCases {
			XCTAssertEqual(
				row(try snapshot(["stale": true, "reason": reason.rawValue, "items": [item]]), .codex, .sevenDays),
				.value(scope: .work, count: 5, unknownCount: 2, retainedAt: widgetBatchClock()), reason.rawValue
			)
		}
		// The legacy all-session total is never renamed into the row.
		let legacy = try snapshot(nil)
		XCTAssertEqual(legacy.sessionScopeSummary, .legacy)
		XCTAssertEqual(WidgetSessionScopeText.visible(row(legacy, .all, .today), locale: Locale(identifier: "en_US")), "Session scope unavailable")
	}

	func testSessionRowTextKeepsScopeCountAndUnknownTogether() {
		let english = Locale(identifier: "en_US")
		XCTAssertEqual(WidgetSessionScopeText.visible(.value(scope: .work, count: 3, unknownCount: 1, retainedAt: nil), locale: english), "Work 3 sessions · Unknown 1")
		XCTAssertEqual(WidgetSessionScopeText.visible(.value(scope: .work, count: 1, unknownCount: 0, retainedAt: nil), locale: english), "Work 1 session · Unknown 0")
		let one = WidgetSessionScopeText.accessibility(.value(scope: .work, count: 1, unknownCount: 0, retainedAt: nil), period: .today, locale: english)
		XCTAssertTrue(one.value.contains("1 session,"), one.value)
		XCTAssertEqual(WidgetSessionScopeText.visible(.value(scope: .auxiliary, count: 0, unknownCount: 0, retainedAt: nil), locale: english), "Aux 0 sessions · Unknown 0")
		XCTAssertEqual(WidgetSessionScopeText.visible(.value(scope: .all, count: 4, unknownCount: nil, retainedAt: nil), locale: english), "All 4 sessions · Unknown —")
		// Large counts compact visibly but are read in full.
		let large = WidgetSessionScopeRow.value(scope: .all, count: 1_234_567, unknownCount: 12_345, retainedAt: nil)
		XCTAssertEqual(WidgetSessionScopeText.visible(large, locale: english), "All 1.2M sessions · Unknown 12.3K")
		let spoken = WidgetSessionScopeText.accessibility(large, period: .thirtyDays, locale: english)
		XCTAssertTrue(spoken.value.contains("1,234,567"), spoken.value)
		XCTAssertTrue(spoken.value.contains("12,345"), spoken.value)
		XCTAssertTrue(spoken.value.contains(WidgetCopy.period(.thirtyDays)), spoken.value)
		XCTAssertEqual(WidgetFormat.sessionCount(9_999, locale: english), "9,999")
		let aux = WidgetSessionScopeText.accessibility(.value(scope: .auxiliary, count: 2, unknownCount: 0, retainedAt: nil), period: .today, locale: english)
		XCTAssertTrue(aux.value.hasPrefix(WidgetCopy.text("Auxiliary")), "VoiceOver expands Aux: \(aux.value)")
	}

	/// ASC-WS-R1-F1: a newer usage snapshot carrying a summary kept from two
	/// days earlier must not read as freshly updated. The row shows the
	/// summary's own success age; only a current summary omits it.
	func testRetainedSummaryShowsItsOwnSuccessTimeUnderANewerSnapshot() throws {
		let english = Locale(identifier: "en_US")
		let summaryTime = "2026-08-13T10:00:00Z"
		let item: [String: Any] = [
			"available": true, "scope": "work", "count": 5, "unknown_count": 2, "client": "codex", "period": "7d",
			"publication_id": "g", "generated_at": summaryTime,
		]
		func snapshot(outer: String, stale: Bool) throws -> WidgetDesktopSnapshotV1 {
			let base = try widgetFixture("snapshot-complete")
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(base)) as? [String: Any])
			object["generated_at"] = outer
			object["session_scope_summary"] = ["stale": stale, "reason": stale ? "selection_unavailable" : NSNull(), "items": [item]]
			return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
		}
		let newer = "2026-08-15T10:00:00Z"
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(newer))
		let summaryDate = try XCTUnwrap(WidgetTimelinePolicy.date(summaryTime))
		func surface(_ value: WidgetDesktopSnapshotV1) -> (WidgetSessionScopeRow, String) {
			let entry = AgentDeckWidgetEntry(date: now, outcome: .loaded(value), kind: .magnitude, client: .codex, period: .sevenDays)
			let model = WidgetSurfaceModel(entry: entry, now: now)
			return (model.sessionScopeRow, WidgetSessionScopeText.visible(model.sessionScopeRow, now: now, locale: english))
		}
		let fresh = "Work 5 sessions · Unknown 2"
		let expectedAge = WidgetSessionScopeText.retainedAge(summaryDate, now: now, locale: english)
		XCTAssertEqual(expectedAge, WidgetCopy.format("Last updated %@", value: {
			let formatter = RelativeDateTimeFormatter()
			formatter.unitsStyle = .full
			formatter.locale = english
			return formatter.localizedString(for: summaryDate, relativeTo: now)
		}()), "two days is the existing old tier")
		// Kept after a failed batch (stale), under a newer usage snapshot.
		let (staleRow, staleText) = surface(try snapshot(outer: newer, stale: true))
		XCTAssertEqual(staleRow, .value(scope: .work, count: 5, unknownCount: 2, retainedAt: summaryDate))
		XCTAssertEqual(staleText, "\(fresh) · \(try XCTUnwrap(expectedAge))")
		XCTAssertNotEqual(staleText, fresh, "stale numbers never read as current")
		XCTAssertFalse(staleText.contains(WidgetCopy.text("Updated now")))
		// Not marked stale but older than the snapshot carrying it (a
		// publication that reused the last summary): still its own age.
		let (olderRow, olderText) = surface(try snapshot(outer: newer, stale: false))
		XCTAssertEqual(olderRow, .value(scope: .work, count: 5, unknownCount: 2, retainedAt: summaryDate))
		XCTAssertEqual(olderText, staleText)
		let spoken = WidgetSessionScopeText.accessibility(olderRow, period: .sevenDays, now: now, locale: english)
		XCTAssertTrue(spoken.value.hasSuffix(try XCTUnwrap(expectedAge)), spoken.value)
		// A summary answered with its own snapshot shows no separate age.
		let (currentRow, currentText) = surface(try snapshot(outer: summaryTime, stale: false))
		XCTAssertEqual(currentRow, .value(scope: .work, count: 5, unknownCount: 2, retainedAt: nil))
		XCTAssertEqual(currentText, fresh)
		// Within the batch-duration tolerance it is still the same answer.
		let (nearRow, _) = surface(try snapshot(outer: "2026-08-13T10:00:59Z", stale: false))
		XCTAssertEqual(nearRow, .value(scope: .work, count: 5, unknownCount: 2, retainedAt: nil))
		// A recent kept summary uses the non-old wording.
		let recent = try XCTUnwrap(WidgetSessionScopeText.retainedAge(now.addingTimeInterval(-20 * 60), now: now, locale: english))
		XCTAssertTrue(recent.hasPrefix(WidgetCopy.format("Updated %@", value: "")), recent)
	}

	/// ASC-WS-R1-F2: the host's retention path reads the App Group file with
	/// the same rules as the Widget, so a missing unknown_count is never
	/// re-published as a valid explicit null, while an explicit null survives
	/// retention and re-publication as unknown coverage.
	func testHostRetentionRejectsMissingUnknownCountAndKeepsExplicitNull() throws {
		let url = try XCTUnwrap(Bundle(for: WidgetBatchBundleMarker.self).url(forResource: "snapshot-complete", withExtension: "json"))
		let envelope = try decodeDesktopWireEnvelopeV1(Data(contentsOf: url))
		let valid = AppGroupSessionScopeSummaryV1(
			scope: .work, count: 5, unknownCount: 2, client: "codex", period: "7d", publicationID: "g", generatedAt: "2026-08-13T10:00:00Z"
		)
		func file(_ edit: (inout [String: Any]) -> Void, setEdit: (inout [String: Any]) -> Void = { _ in }) throws -> URL {
			let directory = temporaryAppGroup()
			let store = AppGroupSnapshotStore(directoryURL: directory)
			try store.write(AppGroupDesktopSnapshotV1(
				envelope: envelope, sessionScopeSummary: AppGroupSessionScopeSummarySetV1(stale: false, reason: nil, items: [valid])
			))
			let path = directory.appendingPathComponent(AppGroupSnapshotStore.fileName)
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: path)) as? [String: Any])
			var set = try XCTUnwrap(object["session_scope_summary"] as? [String: Any])
			var items = try XCTUnwrap(set["items"] as? [[String: Any]])
			edit(&items[0])
			set["items"] = items
			setEdit(&set)
			object["session_scope_summary"] = set
			try JSONSerialization.data(withJSONObject: object).write(to: path)
			return directory
		}
		/// The host's rejected-batch path (EmbeddedHelperRunner): keep the
		/// last accepted set as stale, or publish the reason as unavailable.
		func republish(_ directory: URL) throws -> (AppGroupSessionScopeSummarySetV1?, WidgetDesktopSnapshotV1) {
			let store = AppGroupSnapshotStore(directoryURL: directory)
			guard case let .known(existing) = store.readExisting() else {
				XCTFail("the outer snapshot stays readable")
				throw CocoaError(.fileReadCorruptFile)
			}
			let kept = existing.sessionScopeSummary.flatMap { $0.items.isEmpty ? nil : $0 }
			let reason = AppGroupSessionScopeSummaryReason.selectionUnavailable
			try store.write(AppGroupDesktopSnapshotV1(envelope: envelope, sessionScopeSummary: kept?.retained(reason: reason) ?? .unavailable(reason)))
			return (kept, try WidgetSnapshotReader(directoryURL: directory).read())
		}

		// Missing key: the Widget rejects it directly, and the host keeps nothing.
		let missing = try file { $0.removeValue(forKey: "unknown_count") }
		XCTAssertEqual(row(try WidgetSnapshotReader(directoryURL: missing).read(), .codex, .sevenDays), .unavailable)
		let (keptMissing, afterMissing) = try republish(missing)
		XCTAssertNil(keptMissing, "a malformed item is never retained")
		XCTAssertEqual(row(afterMissing, .codex, .sevenDays), .unavailable, "not Work 5 · Unknown —")
		let bytes = String(decoding: try Data(contentsOf: missing.appendingPathComponent(AppGroupSnapshotStore.fileName)), as: UTF8.self)
		XCTAssertFalse(bytes.contains("\"unknown_count\":null"), "the malformed item is not re-encoded as a valid null")

		// Unknown reason and other Widget-rejected forms are not kept either.
		for (name, edit, setEdit) in [
			("unknown reason", { (_: inout [String: Any]) in }, { (set: inout [String: Any]) in set["reason"] = "future_reason" }),
			("unknown above count", { (item: inout [String: Any]) in item["unknown_count"] = 9 }, { (_: inout [String: Any]) in }),
			("bad time", { (item: inout [String: Any]) in item["generated_at"] = "yesterday" }, { (_: inout [String: Any]) in }),
		] as [(String, (inout [String: Any]) -> Void, (inout [String: Any]) -> Void)] {
			let (kept, after) = try republish(try file(edit, setEdit: setEdit))
			XCTAssertNil(kept, name)
			XCTAssertEqual(row(after, .codex, .sevenDays), .unavailable, name)
		}

		// Explicit null: unknown coverage, kept and re-published as null.
		let explicit = try file { $0["unknown_count"] = NSNull() }
		let (keptNull, afterNull) = try republish(explicit)
		XCTAssertEqual(keptNull?.items.first?.unknownCount, .some(nil))
		let summaryDate = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		XCTAssertEqual(row(afterNull, .codex, .sevenDays), .value(scope: .work, count: 5, unknownCount: nil, retainedAt: summaryDate))
		let nullBytes = String(decoding: try Data(contentsOf: explicit.appendingPathComponent(AppGroupSnapshotStore.fileName)), as: UTF8.self)
		XCTAssertTrue(nullBytes.contains("\"unknown_count\":null"), "explicit null is written, not omitted")
	}

	@MainActor
	func testSessionRowRenderingsAreAttached() throws {
		let directory = temporaryAppGroup()
		let item = AppGroupSessionScopeSummaryV1(scope: .work, count: 1_234_567, unknownCount: nil, client: "all", period: "today", publicationID: "g", generatedAt: "2026-08-13T10:00:00Z")
		let thirty = AppGroupSessionScopeSummaryV1(scope: .auxiliary, count: 42, unknownCount: 0, client: "all", period: "30d", publicationID: "g", generatedAt: "2026-08-13T10:00:00Z")
		let snapshot = try appGroupWrite(AppGroupSessionScopeSummarySetV1(stale: false, reason: nil, items: [item, thirty]), to: directory)
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		for (family, period) in [(WidgetFamily.systemSmall, WidgetPeriod.today), (.systemLarge, .thirtyDays), (.systemMedium, .today)] {
			for dynamicType in [DynamicTypeSize.large, .accessibility5] {
				let entry = AgentDeckWidgetEntry(date: now, snapshot: snapshot, kind: .magnitude, client: .all, period: period, isPlaceholder: false)
				let size = WidgetLayoutContract.canvas(family)
				let view = AgentDeckWidgetView(entry: entry, familyOverride: family)
					.environment(\.dynamicTypeSize, dynamicType)
					.environment(\.colorScheme, .light)
					.frame(width: size.width, height: size.height)
					.background(Color.white)
				let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
				XCTAssertGreaterThan(png.count, 1_000)
				let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
				attachment.name = "Widget session row — magnitude \(familyName(family)) \(period.rawValue) \(dynamicType)"
				attachment.lifetime = .keepAlways
				add(attachment)
			}
		}
		// A kept summary two days older than the card's usage: the row carries
		// its own age (ASC-WS-R1-F1).
		let kept = try appGroupWrite(
			AppGroupSessionScopeSummarySetV1(stale: false, reason: nil, items: [item, thirty]).retained(reason: "selection_unavailable"),
			to: directory
		)
		let later = now.addingTimeInterval(2 * 24 * 60 * 60)
		for (family, period) in [(WidgetFamily.systemSmall, WidgetPeriod.today), (.systemLarge, .thirtyDays)] {
			let entry = AgentDeckWidgetEntry(date: later, snapshot: kept, kind: .magnitude, client: .all, period: period, isPlaceholder: false)
			let size = WidgetLayoutContract.canvas(family)
			let view = AgentDeckWidgetView(entry: entry, familyOverride: family)
				.environment(\.colorScheme, .light)
				.frame(width: size.width, height: size.height)
				.background(Color.white)
			let png = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
			XCTAssertGreaterThan(png.count, 1_000)
			let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
			attachment.name = "Widget session row — retained \(familyName(family)) \(period.rawValue)"
			attachment.lifetime = .keepAlways
			add(attachment)
		}
	}
}

// MARK: ASC-WS-R2-F1 — the Widget sees the same eight rows before and after a cold host

extension WidgetPresentationTests {
	func testOneMalformedItemDegradesOnlyItsRowAcrossColdHostRepublication() async throws {
		let resource = try WidgetBatchResource.load()
		let auxiliary = try XCTUnwrap(resource.batches["auxiliary"])
		let expectedPeers = try XCTUnwrap(resource.oracle["auxiliary"]).count - 1
		guard case let .accepted(accepted) = await WidgetSessionScopeBatchCollector(
			reader: WidgetBatchReader(auxiliary), now: widgetBatchClock
		).collect(default: auxiliary[0].default) else { return XCTFail("rejected") }
		let directory = temporaryAppGroup()
		_ = try appGroupWrite(accepted, to: directory)
		let path = directory.appendingPathComponent(AppGroupSnapshotStore.fileName)
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: path)) as? [String: Any])
		var set = try XCTUnwrap(object["session_scope_summary"] as? [String: Any])
		var items = try XCTUnwrap(set["items"] as? [[String: Any]])
		let target = try XCTUnwrap(items.firstIndex { $0["client"] as? String == "codex" && $0["period"] as? String == "7d" })
		items[target].removeValue(forKey: "unknown_count")
		set["items"] = items
		object["session_scope_summary"] = set
		try JSONSerialization.data(withJSONObject: object).write(to: path)
		let summaryTime = try XCTUnwrap(WidgetTimelinePolicy.date(resource.asOf))

		func rows(_ snapshot: WidgetDesktopSnapshotV1, retained: Bool) throws -> (valid: Int, unavailable: [String]) {
			var valid = 0
			var unavailable = [String]()
			for client in WidgetClient.allCases {
				for period in WidgetPeriod.allCases {
					let value = row(snapshot, client, period)
					guard value != .unavailable else { unavailable.append("\(client.rawValue)/\(period.rawValue)"); continue }
					let oracle = try XCTUnwrap(resource.oracle["auxiliary"]?["\(client.rawValue)/\(period.rawValue)"])
					XCTAssertEqual(value, .value(scope: .auxiliary, count: oracle.count, unknownCount: 0, retainedAt: retained ? summaryTime : nil),
						"\(client)/\(period) keeps its own figure and success time")
					valid += 1
				}
			}
			return (valid, unavailable)
		}

		// Every other row in the versioned client-period matrix stays readable.
		let direct = try rows(try WidgetSnapshotReader(directoryURL: directory).read(), retained: false)
		XCTAssertEqual(direct.valid, expectedPeers)
		XCTAssertEqual(direct.unavailable, ["codex/7d"])

		// Cold host: reads the file with the host's rules, keeps the set stale
		// and re-publishes it (the rejected-batch path), twice.
		for round in 1 ... 2 {
			let store = AppGroupSnapshotStore(directoryURL: directory)
			guard case let .known(existing) = store.readExisting(), let kept = existing.sessionScopeSummary, !kept.items.isEmpty else {
				return XCTFail("round \(round): the host kept nothing of the eight well-formed items")
			}
			let url = try XCTUnwrap(Bundle(for: WidgetBatchBundleMarker.self).url(forResource: "snapshot-complete", withExtension: "json"))
			try store.write(AppGroupDesktopSnapshotV1(
				envelope: try decodeDesktopWireEnvelopeV1(Data(contentsOf: url)),
				sessionScopeSummary: kept.retained(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable)
			))
			let after = try rows(try WidgetSnapshotReader(directoryURL: directory).read(), retained: true)
			XCTAssertEqual(after.valid, expectedPeers, "round \(round)")
			XCTAssertEqual(after.unavailable, ["codex/7d"], "round \(round)")
			let bytes = String(decoding: try Data(contentsOf: path), as: UTF8.self)
			XCTAssertFalse(bytes.contains("\"unknown_count\":null"), "round \(round): the missing key never becomes an explicit null")
		}
	}
}

// MARK: ASC-WS-R3-F1 — duplicates stay ambiguous through cold-host re-publication

extension WidgetPresentationTests {
	func testDuplicateSelectionsShowTheSameRowsBeforeAndAfterColdHostRepublication() async throws {
		let resource = try WidgetBatchResource.load()
		let auxiliary = try XCTUnwrap(resource.batches["auxiliary"])
		guard case let .accepted(accepted) = await WidgetSessionScopeBatchCollector(
			reader: WidgetBatchReader(auxiliary), now: widgetBatchClock
		).collect(default: auxiliary[0].default) else { return XCTFail("rejected") }
		let url = try XCTUnwrap(Bundle(for: WidgetBatchBundleMarker.self).url(forResource: "snapshot-complete", withExtension: "json"))
		let envelope = try decodeDesktopWireEnvelopeV1(Data(contentsOf: url))
		let summaryTime = try XCTUnwrap(WidgetTimelinePolicy.date(resource.asOf))

		func codexWeek(_ items: [[String: Any]]) -> [String: Any] {
			items.first { $0["client"] as? String == "codex" && $0["period"] as? String == "7d" } ?? [:]
		}
		func malformedTwin(_ items: [[String: Any]]) -> [String: Any] {
			var copy = codexWeek(items)
			copy.removeValue(forKey: "unknown_count")
			copy["count"] = 105
			return copy
		}
		// name, extra items, whether codex/7d is ambiguous (unavailable)
		let cases: [(String, ([[String: Any]]) -> [[String: Any]], Bool)] = [
			("readable malformed twin", { [malformedTwin($0)] }, true),
			("two malformed twins", { [malformedTwin($0), malformedTwin($0)] }, true),
			("malformed twin plus valid twin", { items in
				var valid = codexWeek(items)
				valid["count"] = 106
				return [malformedTwin(items), valid]
			}, true),
			("well-formed twin", { items in
				var valid = codexWeek(items)
				valid["count"] = 105
				return [valid]
			}, true),
			// An item without a readable, supported selection answers no entry,
			// for the Widget directly as after re-publication.
			("twin without a client", { items in
				var copy = malformedTwin(items)
				copy.removeValue(forKey: "client")
				return [copy]
			}, false),
			("twin with an unsupported period", { items in
				var copy = malformedTwin(items)
				copy["period"] = "90d"
				return [copy]
			}, false),
		]
		for (name, extras, ambiguous) in cases {
			let directory = temporaryAppGroup()
			_ = try appGroupWrite(accepted, to: directory)
			let path = directory.appendingPathComponent(AppGroupSnapshotStore.fileName)
			var object = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: path)) as? [String: Any])
			var set = try XCTUnwrap(object["session_scope_summary"] as? [String: Any])
			let items = try XCTUnwrap(set["items"] as? [[String: Any]])
			set["items"] = items + extras(items)
			object["session_scope_summary"] = set
			try JSONSerialization.data(withJSONObject: object).write(to: path)

			func check(_ snapshot: WidgetDesktopSnapshotV1, retained: Bool, _ label: String) throws {
				for client in WidgetClient.allCases {
					for period in WidgetPeriod.allCases {
						let key = "\(client.rawValue)/\(period.rawValue)"
						let value = row(snapshot, client, period)
						if key == "codex/7d", ambiguous {
							XCTAssertEqual(value, .unavailable, "\(name) \(label): an ambiguous selection is never trusted")
							continue
						}
						let oracle = try XCTUnwrap(resource.oracle["auxiliary"]?[key])
						XCTAssertEqual(value, .value(scope: .auxiliary, count: oracle.count, unknownCount: 0, retainedAt: retained ? summaryTime : nil),
							"\(name) \(label): \(key) keeps its own figure and time")
					}
				}
			}
			try check(try WidgetSnapshotReader(directoryURL: directory).read(), retained: false, "direct")
			for round in 1 ... 2 {
				// The host's rejected-batch path from a cold start.
				let store = AppGroupSnapshotStore(directoryURL: directory)
				guard case let .known(existing) = store.readExisting(), let kept = existing.sessionScopeSummary, !kept.items.isEmpty else {
					return XCTFail("\(name) round \(round): the host kept nothing")
				}
				try store.write(AppGroupDesktopSnapshotV1(
					envelope: envelope, sessionScopeSummary: kept.retained(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable)
				))
				let snapshot = try WidgetSnapshotReader(directoryURL: directory).read()
				try check(snapshot, retained: true, "round \(round)")
				XCTAssertEqual(snapshot.usage.available, true, "\(name): usage stays readable")
				let bytes = String(decoding: try Data(contentsOf: path), as: UTF8.self)
				XCTAssertFalse(bytes.contains("\"unknown_count\":null"), "\(name) round \(round)")
			}
		}
	}

	@MainActor
	func testCompositionWidgetDistinguishesSameNamedModelsAcrossClientsAndFamilies() throws {
		let base = try widgetFixture("snapshot-complete")
		let longModel = "gpt-6-luna-enterprise-reasoning-preview-2026-11-17-long"
		let snapshot = try snapshotWithModels(base, modelsByScopeAndPeriod: [
			"all": [
				"today": [
					(client: "codex", model: longModel, tokens: 600, share: "60.00"),
					(client: "claude", model: longModel, tokens: 400, share: "40.00"),
				],
				"30d": [
					(client: "claude", model: "gpt-6-luna", tokens: 900, share: "75.00"),
					(client: "codex", model: "gpt-6-luna", tokens: 300, share: "25.00"),
				],
			],
			"codex": [
				"today": [(client: nil, model: longModel, tokens: 600, share: "100.00")],
				"30d": [(client: nil, model: "gpt-6-luna", tokens: 300, share: "100.00")],
			],
			"claude": [
				"today": [(client: nil, model: longModel, tokens: 400, share: "100.00")],
				"30d": [(client: nil, model: "gpt-6-luna", tokens: 900, share: "100.00")],
			],
		])
		let generated = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))


		func matchesModelPrefix(_ line: String) -> Bool {
			line.contains("gpt-6-luna") || line.contains("gpt-b-luna") || line.contains("gpt-6") || line.contains("gpt-b")
		}

		let smallAll = AgentDeckWidgetEntry(date: generated, snapshot: snapshot, kind: .composition, client: .all, period: .today, isPlaceholder: false)
		let smallAllModel = WidgetSurfaceModel(entry: smallAll, now: generated)
		let smallPeriod = try XCTUnwrap(smallAllModel.period)
		let smallTop = try XCTUnwrap(smallPeriod.models.first)
		let smallTopAX = WidgetAccessibility.topModel(
			period: smallPeriod,
			top: smallTop,
			display: smallAllModel.modelDisplay(smallTop),
			share: smallAllModel.modelShare(smallTop, period: smallPeriod)
		)
		XCTAssertEqual(smallTopAX.label, "\(WidgetCopy.text("Top model")): \(longModel) · Codex")
		let smallAllLines = try ocrLines(entry: smallAll, family: .systemSmall)
		XCTAssertTrue(smallAllLines.contains { $0.contains("Top model") && $0.contains("Codex") }, "small all renders client in the top-model label: \(smallAllLines)")
		XCTAssertTrue(smallAllLines.contains { matchesModelPrefix($0) && !$0.contains("Codex") }, "the small model name has its own line: \(smallAllLines)")

		let mediumAll = AgentDeckWidgetEntry(date: generated, snapshot: snapshot, kind: .composition, client: .all, period: .today, isPlaceholder: false)
		let mediumAllModel = WidgetSurfaceModel(entry: mediumAll, now: generated)
		let mediumPeriod = try XCTUnwrap(mediumAllModel.period)
		let mediumRows = mediumPeriod.models
		XCTAssertEqual(
			mediumRows.map { WidgetAccessibility.modelRow(
				item: $0, display: mediumAllModel.modelDisplay($0), share: mediumAllModel.modelShare($0, period: mediumPeriod)
			).label },
			["\(longModel) · Codex", "\(longModel) · Claude"]
		)
		let mediumAllLines = try ocrLines(entry: mediumAll, family: .systemMedium)
		XCTAssertTrue(mediumAllLines.contains { matchesModelPrefix($0) && $0.contains("Codex") }, "medium all must render Codex row: \(mediumAllLines)")
		XCTAssertTrue(mediumAllLines.contains { matchesModelPrefix($0) && $0.contains("Claude") }, "medium all must render Claude row: \(mediumAllLines)")

		let largeAll = AgentDeckWidgetEntry(date: generated, snapshot: snapshot, kind: .composition, client: .all, period: .thirtyDays, isPlaceholder: false)
		let largeAllModel = WidgetSurfaceModel(entry: largeAll, now: generated)
		let largePeriod = try XCTUnwrap(largeAllModel.period)
		let largeRows = largePeriod.models
		XCTAssertEqual(
			largeRows.map { WidgetAccessibility.modelRow(
				item: $0, display: largeAllModel.modelDisplay($0), share: largeAllModel.modelShare($0, period: largePeriod)
			).label },
			["gpt-6-luna · Claude", "gpt-6-luna · Codex"]
		)
		let largeAllLines = try ocrLines(entry: largeAll, family: .systemLarge)
		XCTAssertTrue(largeAllLines.contains { matchesModelPrefix($0) && $0.contains("Claude") }, "large all must distinguish Claude row: \(largeAllLines)")
		XCTAssertTrue(largeAllLines.contains { matchesModelPrefix($0) && $0.contains("Codex") }, "large all must distinguish Codex row: \(largeAllLines)")

		let smallCodex = AgentDeckWidgetEntry(date: generated, snapshot: snapshot, kind: .composition, client: .codex, period: .today, isPlaceholder: false)
		let smallCodexModel = WidgetSurfaceModel(entry: smallCodex, now: generated)
		let codexPeriod = try XCTUnwrap(smallCodexModel.period)
		let smallCodexTop = try XCTUnwrap(codexPeriod.models.first)
		XCTAssertEqual(
			WidgetAccessibility.topModel(
				period: codexPeriod,
				top: smallCodexTop,
				display: smallCodexModel.modelDisplay(smallCodexTop),
				share: smallCodexModel.modelShare(smallCodexTop, period: codexPeriod)
			).label,
			"\(WidgetCopy.text("Top model")): \(longModel)"
		)
		let smallCodexLines = try ocrLines(entry: smallCodex, family: .systemSmall)
		XCTAssertTrue(smallCodexLines.contains { matchesModelPrefix($0) && !$0.contains("Codex") }, "small single client omits suffix: \(smallCodexLines)")

		let mediumClaude = AgentDeckWidgetEntry(date: generated, snapshot: snapshot, kind: .composition, client: .claude, period: .today, isPlaceholder: false)
		let mediumClaudeModel = WidgetSurfaceModel(entry: mediumClaude, now: generated)
		let claudePeriod = try XCTUnwrap(mediumClaudeModel.period)
		let mediumClaudeTop = try XCTUnwrap(claudePeriod.models.first)
		XCTAssertEqual(
			WidgetAccessibility.modelRow(
				item: mediumClaudeTop, display: mediumClaudeModel.modelDisplay(mediumClaudeTop),
				share: mediumClaudeModel.modelShare(mediumClaudeTop, period: claudePeriod)
			).label,
			longModel
		)
		let mediumClaudeLines = try ocrLines(entry: mediumClaude, family: .systemMedium)
		XCTAssertTrue(mediumClaudeLines.contains { matchesModelPrefix($0) && !$0.contains("Claude") }, "medium single client omits suffix: \(mediumClaudeLines)")

		let largeCodex = AgentDeckWidgetEntry(date: generated, snapshot: snapshot, kind: .composition, client: .codex, period: .thirtyDays, isPlaceholder: false)
		let largeCodexLines = try ocrLines(entry: largeCodex, family: .systemLarge)
		XCTAssertTrue(largeCodexLines.contains { matchesModelPrefix($0) && !$0.contains("Codex") }, "large single client omits suffix: \(largeCodexLines)")
	}

	// MARK: Token mix exclusivity (widget-composition)

	// Synthetic client split of the bug sample, consistent with the producer's
	// eventTokenTotal (Codex = input + output); only `all` raw totals are the sample's.
	private var codexParts: WidgetTokenParts { (181_000_000, 180_000_000, 1_000_000, 175_907_008, 1_000_000) }
	private var claudeParts: WidgetTokenParts { (259_850_572, 1_601_130, 964_562, 256_182_542, 1_102_338) }
	private var allParts: WidgetTokenParts { (440_850_572, 181_601_130, 1_964_562, 432_089_550, 2_102_338) }

	private func mixItems(
		_ snapshot: WidgetDesktopSnapshotV1, client: WidgetClient, period: WidgetPeriod
	) throws -> [TokenComponent] {
		let entry = AgentDeckWidgetEntry(
			date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .composition, client: client, period: period, isPlaceholder: false
		)
		return try XCTUnwrap(TokenComponent.items(for: WidgetSurfaceModel(entry: entry, now: entry.date)))
	}

	private func assertWidgetMix(_ items: [TokenComponent], _ expected: [Int64], file: StaticString = #filePath, line: UInt = #line) {
		XCTAssertEqual(items.map(\.id), ["input", "output", "cache-read", "cache-write"], file: file, line: line)
		XCTAssertEqual(items.map(\.value), expected, file: file, line: line)
		let total = expected.reduce(0, +)
		if total > 0 {
			for (item, value) in zip(items, expected) {
				XCTAssertEqual(item.share.fraction ?? -1, Double(value) / Double(total), accuracy: 0.000001, file: file, line: line)
			}
		}
	}

	func testWidgetTokenMixIsExclusiveForMixedCodexOnlyAndClaudeScopes() throws {
		let base = try widgetFixture("snapshot-complete")
		let snapshot = try snapshotWithTokenParts(base, [
			"all": ["30d": allParts], "codex": ["30d": codexParts], "claude": ["30d": claudeParts],
		])
		assertWidgetMix(try mixItems(snapshot, client: .all, period: .thirtyDays), [4_694_122, 1_964_562, 432_089_550, 2_102_338])
		assertWidgetMix(try mixItems(snapshot, client: .codex, period: .thirtyDays), [3_092_992, 1_000_000, 175_907_008, 1_000_000])
		assertWidgetMix(try mixItems(snapshot, client: .claude, period: .thirtyDays), [1_601_130, 964_562, 256_182_542, 1_102_338])
		XCTAssertEqual(try mixItems(snapshot, client: .all, period: .thirtyDays).map(\.value).reduce(0, +), 440_850_572)
	}

	func testWidgetTokenMixHandlesZeroAndCacheHeavyCodexWithoutNegativeSlices() throws {
		let base = try widgetFixture("snapshot-complete")
		let zero: WidgetTokenParts = (0, 0, 0, 0, 0)
		let heavy: WidgetTokenParts = (9_100, 9_000, 100, 9_000, 0)
		let snapshot = try snapshotWithTokenParts(base, [
			"all": ["today": zero, "7d": heavy], "codex": ["today": zero, "7d": heavy],
		])
		let zeroItems = try mixItems(snapshot, client: .all, period: .today)
		XCTAssertEqual(zeroItems.map(\.value), [0, 0, 0, 0])
		XCTAssertEqual(zeroItems.map(\.share.percent), [nil, nil, nil, nil])
		assertWidgetMix(try mixItems(snapshot, client: .all, period: .sevenDays), [0, 100, 9_000, 0])
	}

	func testWidgetTokenMixFollowsThePeriodAndNeverBorrowsAnotherPeriodOverlap() throws {
		let base = try widgetFixture("snapshot-complete")
		let plain: WidgetTokenParts = (10, 10, 0, 0, 0)
		let snapshot = try snapshotWithTokenParts(base, [
			"all": ["7d": allParts, "30d": plain], "codex": ["7d": codexParts, "30d": plain],
		])
		assertWidgetMix(try mixItems(snapshot, client: .all, period: .sevenDays), [4_694_122, 1_964_562, 432_089_550, 2_102_338])
		assertWidgetMix(try mixItems(snapshot, client: .all, period: .thirtyDays), [10, 0, 0, 0])
	}

	func testWidgetTokenMixWithoutAUsableCodexScopeDerivesOverlapFromTheTotal() throws {
		let base = try widgetFixture("snapshot-complete")
		let snapshot = try snapshotWithoutClient(snapshotWithTokenParts(base, ["all": ["30d": allParts]]), client: "codex")
		assertWidgetMix(try mixItems(snapshot, client: .all, period: .thirtyDays), [4_694_122, 1_964_562, 432_089_550, 2_102_338])
	}

	func testWidgetCodexCacheWriteConservesProducerTotalAcrossScopeAvailability() throws {
		let base = try widgetFixture("snapshot-complete")
		let codex: WidgetTokenParts = (11, 10, 1, 4, 2)
		let claude: WidgetTokenParts = (17, 3, 2, 5, 7)
		let all: WidgetTokenParts = (28, 13, 3, 9, 9)
		let snapshot = try snapshotWithTokenParts(base, ["all": ["30d": all], "codex": ["30d": codex], "claude": ["30d": claude]])
		let variants = [
			("codex available", snapshot),
			("codex missing", try snapshotWithoutClient(snapshot, client: "codex")),
			("codex unavailable", try snapshotWithUnavailablePeriods(snapshot, client: "codex")),
		]
		for (name, variant) in variants {
			let items = try mixItems(variant, client: .all, period: .thirtyDays)
			XCTAssertEqual(items.map(\.value), [7, 3, 9, 9], name)
			assertWidgetMix(items, [7, 3, 9, 9])
		}
		assertWidgetMix(try mixItems(snapshot, client: .codex, period: .thirtyDays), [4, 1, 4, 2])
		assertWidgetMix(try mixItems(snapshot, client: .claude, period: .thirtyDays), [3, 2, 5, 7])
	}

	func testWidgetMixedCodexAnomalyIsIndependentOfCodexScopeAvailability() throws {
		let base = try widgetFixture("snapshot-complete")
		let snapshot = try snapshotWithTokenParts(base, [
			"all": ["30d": (28, 13, 3, 13, 11)], "codex": ["30d": (11, 10, 1, 8, 4)], "claude": ["30d": (17, 3, 2, 5, 7)],
		])
		let variants = [
			("codex available", snapshot),
			("codex missing", try snapshotWithoutClient(snapshot, client: "codex")),
			("codex unavailable", try snapshotWithUnavailablePeriods(snapshot, client: "codex")),
		]
		for (name, variant) in variants {
			let items = try mixItems(variant, client: .all, period: .thirtyDays)
			XCTAssertEqual(items.map(\.value), [1, 3, 13, 11], name)
			assertWidgetMix(items, [1, 3, 13, 11])
		}
		assertWidgetMix(try mixItems(snapshot, client: .codex, period: .thirtyDays), [0, 1, 8, 4])
		assertWidgetMix(try mixItems(snapshot, client: .claude, period: .thirtyDays), [3, 2, 5, 7])
	}
}

// claude-local-quota task 7 (`claude-quota-native`): ux/widget.md W1–W4.
// The continuous quota layout, the attribution notice following
// attribution_confirmed, and in-process renderings at the native canvas sizes.
// Real desktop WidgetKit acceptance stays with the controller.
extension WidgetPresentationTests {
	private typealias Object = [String: Any]

	private func claudeWindow(_ key: String, label: String?, minutes: Int, used: Double, observedAt: String = "2026-08-13T09:58:00Z",
		source: String = "claude_local_cache") -> Object {
		[
			"key": key, "label": label as Any, "window_minutes": minutes, "window_minutes_reason": NSNull(),
			"used_percent": used, "resets_at": minutes == 300 ? "2026-08-13T13:20:00Z" : "2026-08-19T15:00:00Z", "resets_at_reason": NSNull(),
			"observed_at": observedAt, "source": source,
		]
	}

	/// W1/W2/W4 windows: the prototype's shared pair, Fable as the tightest, and
	/// optionally the long-named Opus window that W4 adds.
	private func claudeLocalWindows(manyModels: Bool) -> [Object] {
		var windows = [
			claudeWindow("five_hour", label: nil, minutes: 300, used: 34),
			claudeWindow("seven_day", label: nil, minutes: 10080, used: 18),
			claudeWindow("seven_day_model:fable", label: "Fable", minutes: 10080, used: 41),
		]
		if manyModels {
			windows.append(claudeWindow("seven_day_model:opus-5-5-1m-context", label: "Opus 5.5 (1M context)", minutes: 10080, used: 9))
		}
		return windows
	}

	private func claudeLocalSnapshot(
		windows: [Object], confirmed: Bool, association: String? = nil, only: WidgetClient? = nil,
		codexWindows: [Object]? = nil, failure: String? = nil, plan: String? = nil, planState: String = "known",
		planUntil: String = "2026-08-13T10:30:00Z", codexPlan: Any? = nil, showsLogin: Bool = true
	) throws -> WidgetDesktopSnapshotV1 {
		let original = try widgetFixture("snapshot-complete")
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? Object)
		var subscription = try XCTUnwrap(root["subscription"] as? Object)
		var clients = try XCTUnwrap(subscription["clients"] as? [Object])
		let claudeIndex = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "claude" })
		let codexIndex = try XCTUnwrap(clients.firstIndex { $0["client"] as? String == "codex" })
		var claude = clients[claudeIndex]
		claude["source"] = "claude_local_cache"
		claude["windows"] = windows
		let tightest = windows.max { ($0["used_percent"] as? Double ?? 0) < ($1["used_percent"] as? Double ?? 0) }
		claude["tightest_window_key"] = tightest?["key"] ?? NSNull()
		claude["attribution_confirmed"] = confirmed
		claude["failure"] = failure.map { $0 as Any } ?? NSNull()
		claude["identity"] = [
			"state": "identified", "freshness": "current", "current_until": "2026-08-13T10:30:00Z",
			"email_masked": showsLogin ? "c***e@example.test" as Any : NSNull(),
			"quota_association": association ?? (confirmed ? "confirmed" : "unconfirmed"),
			"plan_display": plan.map { ["state": planState, "short_name": $0] as Any } ?? NSNull(),
		]
		if plan != nil { claude["identity"] = (claude["identity"] as! Object).merging(["current_until": planUntil]) { _, new in new } }
		clients[claudeIndex] = claude
		clients[codexIndex]["identity"] = [
			"state": "identified", "freshness": "current", "current_until": "2026-08-13T10:30:00Z",
			"email_masked": showsLogin ? "a***e@example.test" as Any : NSNull(), "quota_association": "confirmed",
		]
		clients[codexIndex]["attribution_confirmed"] = true
		let codexWindows = codexWindows ?? self.codexWindows(count: 2)
		clients[codexIndex]["windows"] = codexWindows
		let codexTightest = codexWindows.max { ($0["used_percent"] as? Double ?? 0) < ($1["used_percent"] as? Double ?? 0) }
		clients[codexIndex]["tightest_window_key"] = codexTightest?["key"] ?? NSNull()
		clients[codexIndex]["plan_display"] = codexPlan ?? ["state": "known", "short_name": codexWindows.count == 2 ? "Plus" : "Pro 100"]
		subscription["clients"] = clients.filter { only == nil || $0["client"] as? String == only?.rawValue }
		root["subscription"] = subscription
		return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: root))
	}

	private func quotaEntry(_ snapshot: WidgetDesktopSnapshotV1, client: WidgetClient) throws -> AgentDeckWidgetEntry {
		let clients = snapshot.subscription.clients.map(\.client)
		let primary = client == .all ? clients.first ?? "codex" : client.rawValue
		let secondary = clients.first { $0 != primary }.flatMap(QuotaWidgetSecondaryClient.init(rawValue:)) ?? .none
		return AgentDeckWidgetEntry(date: try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt)), snapshot: snapshot,
			kind: .quota, client: client, period: .today, isPlaceholder: false,
			quotaSelection: .init(primary: QuotaWidgetClient(rawValue: primary), secondary: secondary))
	}

	private func presented(_ model: WidgetSurfaceModel, _ client: String, _ family: WidgetFamily) throws -> PresentedQuotaClient {
		try XCTUnwrap(model.presentedQuotaClients(family: family).first { $0.id == client }, "\(client) \(familyName(family))")
	}

	func testClaudeQuotaKeepsEveryWindowInTheModel() throws {
		let windows = claudeLocalWindows(manyModels: true)
		let snapshot = try claudeLocalSnapshot(windows: windows, confirmed: false)
		let model = try quotaEntry(snapshot, client: .claude).surfaceModel
		for family in [WidgetFamily.systemMedium, .systemLarge] {
			XCTAssertEqual(model.quotaWindows(for: try presented(model, "claude", family), family: family).map(\.key),
				windows.map { $0["key"] as! String })
		}
		XCTAssertEqual(model.quotaWindows(for: try presented(model, "claude", .systemSmall), family: .systemSmall).map(\.key),
			["seven_day_model:fable"], "small is unaffected")
	}

	func testClaudeAttributionNoticeFollowsAttributionConfirmed() throws {
		for confirmed in [true, false] {
			let snapshot = try claudeLocalSnapshot(windows: claudeLocalWindows(manyModels: false), confirmed: confirmed)
			let model = WidgetSurfaceModel(entry: try quotaEntry(snapshot, client: .claude), now: Date())
			for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
				let claude = try presented(model, "claude", family)
				XCTAssertEqual(model.quotaNeedsAttribution(claude), !confirmed, "\(familyName(family)) confirmed=\(confirmed)")
			}
			let codex = try presented(model, "codex", .systemLarge)
			XCTAssertFalse(model.quotaNeedsAttribution(codex), "confirmed Codex has no notice")
			// Figures without a confirmed account are shown without a name.
			let login = model.quotaLogin(try presented(model, "claude", .systemLarge), family: .systemLarge)
			XCTAssertEqual(login?.email, confirmed ? "c***e@example.test" : nil)
		}
		// Reading off keeps the notice away regardless.
		let gated = try claudeLocalSnapshot(windows: claudeLocalWindows(manyModels: false), confirmed: false, failure: "probe_disabled")
		let model = WidgetSurfaceModel(entry: try quotaEntry(gated, client: .claude), now: Date())
		let claude = try presented(model, "claude", .systemLarge)
		XCTAssertFalse(model.quotaNeedsAttribution(claude))
	}

	/// Shared pair and the observed Fable weekly window.
	private func claudeWindows(count: Int) -> [Object] {
		Array(claudeLocalWindows(manyModels: false).prefix(count))
	}

	/// Codex's standalone weekly window, the shared pair, and the observed
	/// primary week with the named limit's two windows.
	private func codexWindows(count: Int) -> [Object] {
		func window(_ key: String, _ label: String?, _ minutes: Int, _ used: Double) -> Object {
			claudeWindow(key, label: label, minutes: minutes, used: used, source: "codex_app_server")
		}
		if count == 1 { return [window("codex", nil, 10080, 79)] }
		if count == 2 { return [window("codex", nil, 300, 12), window("codex_secondary", nil, 10080, 79)] }
		return [window("codex", nil, 10080, 79), window("codex_bengalfox", "Bengalfox", 300, 12),
			window("codex_bengalfox_secondary", "Bengalfox", 10080, 54)]
	}

	private struct LayoutResult {
		let frames: [String: CGRect]
		let png: Data
		let windows: [String: WidgetAccessibilityDescriptor]
		let shown: [String: [String]]
		let readingOrder: [QuotaBlockAccessibilityNode]
		let layout: QuotaLayoutMeasurements

		func frame(_ id: String) -> CGRect? { frames["\(id).absolute"] }
	}

	private struct LayoutCase {
		let family: WidgetFamily
		var claude: Int?
		var codex: Int?
		var confirmed = true
		var name: String { "\(family) Claude \(claude ?? 0) Codex \(codex ?? 0)" }
	}

	@MainActor
	private func renderQuota(
		_ entry: AgentDeckWidgetEntry, family: WidgetFamily, scheme: ColorScheme = .light,
		inset: CGFloat = 0, dynamicType: DynamicTypeSize = .large, width: CGFloat? = nil
	) throws -> LayoutResult {
		var canvas = WidgetLayoutContract.canvas(family)
		canvas.width = width ?? canvas.width
		let size = CGSize(width: canvas.width - 2 * inset, height: canvas.height - 2 * inset)
		let capture = QuotaGeometryCapture()
		let png = try autoreleasepool {
			try renderedViewPNG(QuotaGeometryProbe(
				content: AgentDeckWidgetView(entry: entry, familyOverride: family)
					.environment(\.colorScheme, scheme)
					.environment(\.dynamicTypeSize, dynamicType)
					.frame(width: size.width, height: size.height)
					.background(scheme == .dark ? Color(red: 0.071, green: 0.082, blue: 0.110) : Color.white),
				capture: capture
			), size: NSSize(width: size.width, height: size.height))
		}
		return LayoutResult(frames: capture.frames, png: png, windows: capture.windows, shown: capture.shown,
			readingOrder: capture.readingOrder, layout: capture.layout)
	}

	@MainActor
	private func renderLayout(_ item: LayoutCase, scheme: ColorScheme = .light, inset: CGFloat = 0, plan: String? = nil) throws -> LayoutResult {
		let only: WidgetClient? = item.codex == nil ? .claude : item.claude == nil ? .codex : nil
		let snapshot = try claudeLocalSnapshot(
			windows: claudeWindows(count: item.claude ?? 2), confirmed: item.confirmed, only: only,
			codexWindows: codexWindows(count: item.codex ?? 2), plan: plan)
		return try renderQuota(quotaEntry(snapshot, client: only ?? .all), family: item.family, scheme: scheme, inset: inset)
	}

	private func assertDisplayedWindows(
		_ result: LayoutResult, model: WidgetSurfaceModel, family: WidgetFamily, file: StaticString = #filePath, line: UInt = #line
	) throws {
		let slots = model.presentedQuotaClients(family: family)
		let body = try XCTUnwrap(result.frame("body"), file: file, line: line).insetBy(dx: -1, dy: -1)
		XCTAssertEqual(result.readingOrder.map(\.id), slots.map(\.id), file: file, line: line)
		XCTAssertNil(result.frame("capacity"), "\(family): supported input exceeded capacity", file: file, line: line)
		for slot in slots {
			let windows = model.quotaWindows(for: slot, family: family)
			XCTAssertEqual(result.shown[slot.id], windows.map(\.key), file: file, line: line)
			let bounds = try XCTUnwrap(result.frame("slot.\(slot.id)"), file: file, line: line)
			XCTAssertTrue(body.contains(bounds), "\(family) \(slot.id) \(bounds) outside \(body)", file: file, line: line)
			var rows = [CGRect]()
			for window in windows {
				let id = "\(slot.id).\(window.key)"
				let ended = slot.record?.state(of: window, now: model.now) == .pending
				if ended {
					for role in ["bar", "reset", "percent"] { XCTAssertNil(result.frame("\(role).\(id)"), "\(id) \(role) of a period that ended", file: file, line: line) }
				}
				let measured = try (ended ? ["previous", "mark"] : ["bar", "reset", "percent"]).map { try XCTUnwrap(result.frame("\($0).\(id)"), file: file, line: line) }
				if !ended {
					XCTAssertGreaterThanOrEqual(measured[0].height, 5, "\(id) bar", file: file, line: line)
					XCTAssertGreaterThan(measured[0].width, 16, "\(id) bar", file: file, line: line)
				}
				if family != .systemSmall {
					let row = try XCTUnwrap(result.frame("row.\(id)"), file: file, line: line)
					XCTAssertTrue(body.contains(row), "\(id): \(row) outside \(body)", file: file, line: line)
					let rowBounds = row.insetBy(dx: -1, dy: -2)
					for frame in measured { XCTAssertTrue(rowBounds.contains(frame), "\(id): \(frame) outside \(row)", file: file, line: line) }
					for other in rows {
						XCTAssertFalse(row.insetBy(dx: 1, dy: 0.5).intersects(other), "\(id) overlaps an earlier row", file: file, line: line)
					}
					rows.append(row)
				} else {
					for frame in measured { XCTAssertTrue(body.contains(frame), "\(id) outside the widget body", file: file, line: line) }
				}
				let readout = try XCTUnwrap(result.windows[id], file: file, line: line)
				XCTAssertEqual(readout.label, quotaWindowName(window, among: slot.windows), file: file, line: line)
				XCTAssertEqual(readout.value.contains(quotaResetSentence(window, now: model.now)), !ended, file: file, line: line)
			}
		}
	}

	private func assertQuotaTypography(
		_ result: LayoutResult, styles: [String: Set<QuotaRowStyle>], context: String,
		file: StaticString = #filePath, line: UInt = #line
	) throws {
		let layout = result.layout
		XCTAssertEqual(Set(layout.styles.keys), Set(styles.keys), context, file: file, line: line)
		for (id, allowed) in styles {
			let selected = try XCTUnwrap(layout.styles[id], context, file: file, line: line)
			XCTAssertTrue(allowed.contains(selected), "\(context): \(id) selected \(selected), expected \(allowed)", file: file, line: line)
		}
		var required = ["header.title", "header.scope", "footer"]
		for (id, windows) in result.shown {
			for window in windows {
				required += (result.frame("previous.\(id).\(window)") == nil ? ["name", "percent", "reset"] : ["name", "previous", "mark"]).map { "\($0).\(id).\(window)" }
			}
			for role in ["title", "plan", "login"] where result.frame("\(role).\(id)") != nil {
				required.append("\(role).\(id)")
			}
		}
		for id in required {
			XCTAssertNotNil(layout.pointSizes[id], "\(context): missing rendered text role \(id)", file: file, line: line)
		}
		for (id, pointSize) in layout.pointSizes {
			// The approved specimens set the marks of a row one point smaller.
			XCTAssertGreaterThanOrEqual(pointSize, id.hasPrefix("mark.") ? 10 : 11, "\(context): \(id) rendered at \(pointSize) pt", file: file, line: line)
		}
		let selectedStyles = layout.styles.sorted { $0.key < $1.key }.map { "\($0.key)=\($0.value)" }
		let measuredSizes = layout.pointSizes.sorted { $0.key < $1.key }.map { "\($0.key)=\($0.value) pt" }
		let receipt = XCTAttachment(string: (selectedStyles + measuredSizes).joined(separator: "\n"))
		receipt.name = "Quota typography · \(context)"
		receipt.lifetime = .keepAlways
		add(receipt)
	}

	/// Widget copy follows the process language, which one test process cannot
	/// switch, so the strings of `language` are injected into its bundle.
	private func withWidgetLanguage<T>(_ language: String, _ body: () throws -> T) throws -> T {
		let bundle = WidgetCopy.resourceBundle
		let original: AnyClass = try XCTUnwrap(object_getClass(bundle))
		let path = try XCTUnwrap(bundle.path(forResource: language, ofType: "lproj"))
		WidgetLanguageBundle.target = try XCTUnwrap(Bundle(path: path))
		object_setClass(bundle, WidgetLanguageBundle.self)
		defer { object_setClass(bundle, original); WidgetLanguageBundle.target = nil }
		XCTAssertEqual(String(format: WidgetCopy.text(QuotaWindowSpan.daysKey), Int64(7)), language == "en" ? "7d window" : "7 天窗")
		return try body()
	}

	@MainActor
	func testObservedCodexAndClaudeShapesRenderWholeInMediumAndLarge() throws {
		let cases: [(LayoutCase, Bool, [String: Set<QuotaRowStyle>])] = [
			(LayoutCase(family: .systemMedium, codex: 1), false, ["codex": [.headline]]),
			(LayoutCase(family: .systemMedium, claude: 2), true, ["claude": [.singleLine]]),
			(LayoutCase(family: .systemMedium, codex: 3), false, ["codex": [.singleLine]]),
			(LayoutCase(family: .systemMedium, claude: 3, confirmed: false), true, ["claude": [.singleLine, .tightSingleLine]]),
			(LayoutCase(family: .systemLarge, claude: 3, codex: 1), false, ["codex": [.headline], "claude": [.detailed]]),
			(LayoutCase(family: .systemLarge, claude: 3, codex: 3), true,
				["codex": [.detailed, .tight], "claude": [.detailed, .tight]]),
		]
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for (item, showsLogin, styles) in cases {
					let only: WidgetClient? = item.codex == nil ? .claude : item.claude == nil ? .codex : nil
					let snapshot = try claudeLocalSnapshot(windows: claudeWindows(count: item.claude ?? 3),
						confirmed: item.confirmed, only: only, codexWindows: codexWindows(count: item.codex ?? 1), showsLogin: showsLogin)
					let entry = try quotaEntry(snapshot, client: only ?? .all)
					let model = WidgetSurfaceModel(entry: entry, now: entry.date)
					for scheme in [ColorScheme.light, .dark] {
						let result = try renderQuota(entry, family: item.family, scheme: scheme, inset: 16)
						try assertDisplayedWindows(result, model: model, family: item.family)
						try assertQuotaTypography(result, styles: styles, context: "\(item.name) \(language) \(scheme)")
						if item.codex == 1 {
							XCTAssertEqual(result.layout.pointSizes["percent.codex.codex"], item.family == .systemMedium ? 52 : 36)
						}
					}
				}
			}
		}
	}

	/// The four bucket identities come from the captured StatusLine schema.
	/// Amounts, reset states, login and failure are synthetic.
	private func observedQuotaShapes(antigravitySource: String?, antigravityAvailable: Bool = true) throws -> WidgetDesktopSnapshotV1 {
		let specimen = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
			.appendingPathComponent("../../../internal/quota/testdata/antigravity/statusline-1.5.26.json").standardizedFileURL
		let root = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: specimen)) as? Object)
		let reported = try XCTUnwrap(root["quota"] as? Object)
		var antigravity = [
			claudeWindow("gemini-5h", label: "Gemini", minutes: 300, used: 0.04),
			claudeWindow("gemini-weekly", label: "Gemini", minutes: 10080, used: 0),
			claudeWindow("3p-5h", label: "Claude and GPT", minutes: 300, used: 0),
			claudeWindow("3p-weekly", label: "Claude and GPT", minutes: 10080, used: 96),
		]
		XCTAssertEqual(Set(antigravity.compactMap { $0["key"] as? String }), Set(reported.keys))
		antigravity[1]["used_percent"] = NSNull()
		antigravity[1]["resets_at"] = NSNull()
		antigravity[1]["resets_at_reason"] = "not_reported"
		for index in antigravity.indices { antigravity[index]["source"] = antigravitySource }
		return try antigravityWidgetFixture { clients in
			for index in clients.indices {
				let client = try XCTUnwrap(clients[index]["client"] as? String)
				switch client {
				case "codex":
					clients[index]["windows"] = codexWindows(count: 3)
				case "claude":
					clients[index]["windows"] = claudeWindows(count: 3)
				case "antigravity":
					clients[index]["windows"] = antigravityAvailable ? antigravity : []
					clients[index]["tightest_window_key"] = antigravityAvailable ? "3p-weekly" : nil
					clients[index]["stale"] = true
					clients[index]["attribution_confirmed"] = false
					clients[index]["failure"] = "parse_failed"
					clients[index]["identity"] = [
						"state": "identified", "freshness": "current", "current_until": "2026-08-13T10:20:00Z",
						"email_masked": "a***y@example.test", "quota_association": "unconfirmed",
					]
				default:
					break
				}
			}
		}
	}

	@MainActor
	func testAntigravityMediumKeepsFourReportsAndConcurrentStatesFromEverySource() throws {
		let family = WidgetFamily.systemMedium
		for source in ["antigravity_statusline", "antigravity_quota", "codex_app_server", nil] as [String?] {
			let snapshot = try observedQuotaShapes(antigravitySource: source)
			let entry = try quotaEntry(snapshot, client: .antigravity)
			let model = WidgetSurfaceModel(entry: entry, now: entry.date)
			for language in ["en", "zh-Hans"] {
				try withWidgetLanguage(language) {
					let typeSize: DynamicTypeSize = source == "antigravity_quota" ? .accessibility5 : .large
					let result = try renderQuota(entry, family: family, inset: 16, dynamicType: typeSize)
					try assertDisplayedWindows(result, model: model, family: family)
					if typeSize == .large {
						try assertQuotaTypography(result, styles: ["antigravity": [.singleLine, .tightSingleLine]],
							context: "Medium four windows \(source ?? "missing source") \(language)")
						XCTAssertEqual(result.layout.pointSizes["marker.antigravity.gemini-5h"], 11)
					}
					XCTAssertEqual(result.shown["antigravity"], ["gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly"])
					let header = WidgetHeaderPresentation(entry: entry, family: family)
					XCTAssertEqual(header.notice, WidgetCopy.text("Unconfirmed"))
					let footer = WidgetQuotaFooterPresentation(model: model, family: family)
					XCTAssertEqual(footer.text, "\(WidgetCopy.format("%lld min ago", [2])) · \(WidgetCopy.text("Update failed"))")
					let spoken = try XCTUnwrap(result.readingOrder.first?.descriptor.value)
					XCTAssertFalse(spoken.contains("example.test"), "figures of an unknown account carry no name")
					XCTAssertTrue(spoken.contains(WidgetCopy.text("Reset unknown")))
					XCTAssertTrue(spoken.contains(WidgetCopy.text("Usage percentage unavailable")))
					XCTAssertTrue(spoken.contains(WidgetCopy.format("Above zero, displayed as %@", value: "0%")))
					if source == "antigravity_statusline" && language == "en" {
						let attachment = XCTAttachment(data: result.png, uniformTypeIdentifier: "public.png")
						attachment.name = "Quota Medium · Antigravity four reported windows · \(source ?? "missing source")"
						attachment.lifetime = .keepAlways
						add(attachment)
					}
				}
			}
		}
	}

	@MainActor
	func testQuotaExtraLargeKeepsThreeIndependentColumnsAndOrderAtLargestSize() throws {
		let family = WidgetFamily.systemExtraLarge
		let full = try observedQuotaShapes(antigravitySource: "antigravity_statusline")
		let partial = try observedQuotaShapes(antigravitySource: "antigravity_statusline", antigravityAvailable: false)
		let date = try XCTUnwrap(WidgetTimelinePolicy.date(full.generatedAt))
		let selection = QuotaWidgetSelection(primary: .unrecognized, secondary: .claude)
		func model(_ snapshot: WidgetDesktopSnapshotV1) -> WidgetSurfaceModel {
			let entry = AgentDeckWidgetEntry(date: date, outcome: .loaded(snapshot), kind: .quota,
				client: .all, period: .today, quotaSelection: selection)
			return WidgetSurfaceModel(entry: entry, now: date)
		}
		let ready = model(full)
		let missing = model(partial)
		for typeSize in [DynamicTypeSize.large, .accessibility5] {
			let all = try renderQuota(ready.entry, family: family, inset: 16, dynamicType: typeSize)
			let oneMissing = try renderQuota(missing.entry, family: family, inset: 16, dynamicType: typeSize)
			try assertDisplayedWindows(all, model: ready, family: family)
			try assertDisplayedWindows(oneMissing, model: missing, family: family)
			if typeSize == .large {
				try assertQuotaTypography(all, styles: ["claude": [.column], "codex": [.column], "antigravity": [.column]], context: "Extra Large three columns")
				XCTAssertEqual(all.layout.pointSizes["marker.antigravity.gemini-5h"], 11)
			}
			XCTAssertEqual(all.readingOrder.map(\.id), ["claude", "codex", "antigravity"])
			let left = try XCTUnwrap(all.frame("slot.claude"))
			let middle = try XCTUnwrap(all.frame("slot.codex"))
			let right = try XCTUnwrap(all.frame("slot.antigravity"))
			XCTAssertEqual(left.width, middle.width, accuracy: 0.5)
			XCTAssertEqual(middle.width, right.width, accuracy: 0.5)
			XCTAssertLessThan(left.maxX, middle.minX)
			XCTAssertLessThan(middle.maxX, right.minX)
			XCTAssertEqual(oneMissing.frame("slot.antigravity"), right)
			XCTAssertNotNil(oneMissing.frame("status.antigravity"))
			for client in ["claude", "codex"] {
				XCTAssertEqual(oneMissing.frame("slot.\(client)"), all.frame("slot.\(client)"))
				for key in try XCTUnwrap(all.shown[client]) {
					XCTAssertEqual(oneMissing.frame("row.\(client).\(key)"), all.frame("row.\(client).\(key)"))
				}
			}
			XCTAssertEqual(WidgetQuotaFooterPresentation(model: ready, family: family).warning,
				WidgetCopy.text("An unrecognized saved client choice was skipped"))
			let attachment = XCTAttachment(data: all.png, uniformTypeIdentifier: "public.png")
			attachment.name = "Quota Extra Large · three independent columns · \(typeSize)"
			attachment.lifetime = .keepAlways
			add(attachment)
		}
	}

	@MainActor
	func testOneQuotaWindowUsesTheHeadline() throws {
		let result = try renderLayout(LayoutCase(family: .systemMedium, codex: 1), inset: 16)
		let percent = try XCTUnwrap(result.frame("percent.codex.codex"))
		let bar = try XCTUnwrap(result.frame("bar.codex.codex"))
		XCTAssertGreaterThan(percent.height, 45)
		XCTAssertEqual(bar.height, 8, accuracy: 0.5)
		XCTAssertEqual(result.shown["codex"], ["codex"])
	}

	func testQuotaTonesChangeAtSeventyFiveAndNinety() {
		for (percent, tone) in [(0.0, QuotaTone.neutral), (74.9, .neutral), (75, .elevated), (89.9, .elevated), (90, .warning), (100, .warning)] {
			XCTAssertEqual(QuotaTone(usedPercent: percent), tone, "\(percent)")
		}
	}

	/// The drawn bars carry the prototype's tones in both appearances and at
	/// every size; nothing in the widget's rows is the former accent.
	@MainActor
	func testQuotaBarsAreDrawnInThePrototypesTones() throws {
		let expected: [(used: Double, light: (CGFloat, CGFloat, CGFloat), dark: (CGFloat, CGFloat, CGFloat))] = [
			(60, (0.290, 0.435, 0.816), (0.435, 0.561, 0.839)),
			(80, (0.541, 0.310, 0.784), (0.690, 0.482, 0.878)),
			(95, (0.620, 0.389, 0.040), (0.961, 0.620, 0.043)),
		]
		for (used, light, dark) in expected {
			for scheme in [ColorScheme.light, .dark] {
				let rgb = scheme == .light ? light : dark
				let windows = [claudeWindow("codex", label: nil, minutes: 300, used: used, source: "codex_app_server"),
					claudeWindow("codex_secondary", label: nil, minutes: 10080, used: used, source: "codex_app_server")]
				let snapshot = try claudeLocalSnapshot(windows: claudeWindows(count: 2), confirmed: true, only: .codex, codexWindows: windows)
				for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
					let size = WidgetLayoutContract.canvas(family)
					let capture = QuotaGeometryCapture()
					let png = try renderedViewPNG(QuotaGeometryProbe(
						content: AgentDeckWidgetView(entry: try quotaEntry(snapshot, client: .codex), familyOverride: family)
							.environment(\.colorScheme, scheme).frame(width: size.width, height: size.height)
							.background(scheme == .dark ? Color(red: 0.071, green: 0.082, blue: 0.110) : Color.white), capture: capture
					), size: NSSize(width: size.width, height: size.height))
					let image = try XCTUnwrap(NSBitmapImageRep(data: png))
					let scale = CGFloat(image.pixelsHigh) / size.height
					func near(_ x: CGFloat, _ y: CGFloat) -> Bool {
						guard let color = image.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB) else { return false }
						return abs(color.redComponent - rgb.0) < 0.06 && abs(color.greenComponent - rgb.1) < 0.06 && abs(color.blueComponent - rgb.2) < 0.06
					}
					let context = "\(used)% \(familyName(family)) \(scheme)"
					// The digits: ink below 75%, then the purple or warning hue.
					for (id, frame) in capture.frames where id.hasPrefix("percent.codex.") && id.hasSuffix(".absolute") {
						var strongest: (saturation: CGFloat, red: CGFloat, green: CGFloat, blue: CGFloat) = (0, 0, 0, 0)
						for x in stride(from: frame.minX, to: frame.maxX, by: 0.5) {
							for y in stride(from: frame.minY, to: frame.maxY, by: 0.5) {
								guard let color = image.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB) else { continue }
								let high = max(color.redComponent, color.greenComponent, color.blueComponent), low = min(color.redComponent, color.greenComponent, color.blueComponent)
								if high - low > strongest.saturation { strongest = (high - low, color.redComponent, color.greenComponent, color.blueComponent) }
							}
						}
						let digits = "\(context) digits \(id) \(strongest)"
						if used < 75 {
							XCTAssertLessThan(strongest.saturation, 0.16, digits)
						} else if used < 90 {
							XCTAssertGreaterThan(strongest.saturation, 0.25, digits)
							XCTAssertGreaterThan(strongest.blue, strongest.green + 0.2, digits)
							if scheme == .light { XCTAssertLessThan(strongest.green, 0.45, "\(digits): deepened on light") }
						} else {
							XCTAssertGreaterThan(strongest.red, strongest.blue + 0.25, digits)
							if scheme == .light { XCTAssertLessThan(strongest.red, 0.6, "\(digits): deepened on light") }
						}
					}
					let keys = family == .systemSmall ? ["codex"] : ["codex", "codex_secondary"]
					for key in keys {
						let bar = try XCTUnwrap(capture.frames["bar.codex.\(key).absolute"], context)
						XCTAssertTrue(near(bar.minX + bar.width * 0.3, bar.midY), "\(context) \(key)")
					}
				}
			}
		}
	}

	@MainActor
	func testOverlongQuotaNameKeepsTheFullSpokenNameAndVisibleReading() throws {
		let label = String(repeating: "Codex long model name ", count: 8).trimmingCharacters(in: .whitespaces)
		let windows = [claudeWindow("codex", label: label, minutes: 10080, used: 79, source: "codex_app_server")]
		let snapshot = try claudeLocalSnapshot(windows: claudeWindows(count: 2), confirmed: true, only: .codex, codexWindows: windows)
		let entry = try quotaEntry(snapshot, client: .codex)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)
		for family in WidgetLayoutContract.quotaFamilies {
			let result = try renderQuota(entry, family: family, inset: 16)
			try assertDisplayedWindows(result, model: model, family: family)
			let announced = try XCTUnwrap(result.readingOrder.first)
			XCTAssertTrue(announced.descriptor.value.contains(label))
			XCTAssertTrue(announced.descriptor.value.contains("79%"))
		}
	}

	@MainActor
	func testQuotaFooterFallsBackToTheClientTimeForOldSnapshots() throws {
		var windows = claudeWindows(count: 3)
		for index in windows.indices { windows[index].removeValue(forKey: "observed_at") }
		let snapshot = try claudeLocalSnapshot(windows: windows, confirmed: true, only: .claude)
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? Object)
		var subscription = try XCTUnwrap(root["subscription"] as? Object)
		var clients = try XCTUnwrap(subscription["clients"] as? [Object])
		clients[0]["observed_at"] = "2026-08-13T09:40:00Z"
		subscription["clients"] = clients
		root["subscription"] = subscription
		let old = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: root))
		let entry = try quotaEntry(old, client: .claude)
		let model = WidgetSurfaceModel(entry: entry, now: entry.date)
		for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
			XCTAssertEqual(model.quotaFooterReadingTime(family: family).observedAt, "2026-08-13T09:40:00Z", familyName(family))
			let text = try ocrLines(entry: entry, family: family, recognitionLanguages: ["en-US"]).joined(separator: " ").lowercased()
			XCTAssertTrue(text.range(of: #"20\s*m"#, options: .regularExpression) != nil, "\(familyName(family)): \(text)")
		}
	}

	/// ux/menubar.md 「套餐的位置」 on the Widget: large names Claude's confirmed,
	/// current sign-in's plan where Codex's is; nowhere else, never at a price.
	@MainActor
	func testClaudePlanSitsWhereCodexsDoesAndStaysAsPublished() throws {
		let windows = claudeWindows(count: 3)
		func model(_ snapshot: WidgetDesktopSnapshotV1, date: String = "2026-08-13T10:00:00Z") throws -> WidgetSurfaceModel {
			let date = try XCTUnwrap(WidgetTimelinePolicy.date(date))
			let entry = try quotaEntry(snapshot, client: .all).at(date)
			return WidgetSurfaceModel(entry: entry, now: date)
		}
		func claudePlan(_ snapshot: WidgetDesktopSnapshotV1, _ family: WidgetFamily, date: String = "2026-08-13T10:00:00Z") throws -> String? {
			let model = try quotaEntry(snapshot, client: .claude).at(XCTUnwrap(WidgetTimelinePolicy.date(date))).surfaceModel
			return model.quotaPlan(try presented(model, "claude", family), family: family)
		}
		let confirmed = try claudeLocalSnapshot(windows: windows, confirmed: true, plan: "Max 5x")
		XCTAssertEqual(try claudePlan(confirmed, .systemLarge), "Max 5x")
		XCTAssertEqual(try claudePlan(confirmed, .systemSmall), "Max 5x")
		XCTAssertNil(try claudePlan(confirmed, .systemMedium))
		XCTAssertNil(try claudePlan(claudeLocalSnapshot(windows: windows, confirmed: true, association: "unconfirmed", plan: "Max 5x"), .systemLarge))
		XCTAssertNil(try claudePlan(claudeLocalSnapshot(windows: windows, confirmed: true, plan: nil), .systemLarge))
		// A stored plan the rule does not allow is not shown, whatever its name.
		for (state, shown) in [("raw_only", "Max 5x"), ("conflict", nil), ("missing", nil), ("future", nil)] as [(String, String?)] {
			let stored = try claudeLocalSnapshot(windows: windows, confirmed: true, plan: "Max 5x", planState: state)
			XCTAssertEqual(try claudePlan(stored, .systemLarge), shown, state)
		}
		// The clock alone withdraws nothing.
		let published = try claudeLocalSnapshot(windows: windows, confirmed: true, plan: "Max 5x", planUntil: "2026-08-13T10:01:00Z")
		XCTAssertEqual(try claudePlan(published, .systemLarge, date: "2026-08-13T12:00:00Z"), "Max 5x")
		// Codex: the quota side first; without one, the same identity rule.
		let codexClient = try presented(model(confirmed), "codex", .systemLarge)
		XCTAssertEqual(try model(confirmed).quotaPlan(codexClient, family: .systemLarge), "Plus")
		let conflicted = try claudeLocalSnapshot(windows: windows, confirmed: true, codexPlan: ["state": "conflict"])
		XCTAssertNil(try model(conflicted).quotaPlan(presented(model(conflicted), "codex", .systemLarge), family: .systemLarge))

		for item in [LayoutCase(family: .systemLarge, claude: 3), LayoutCase(family: .systemLarge, claude: 3, codex: 2),
			LayoutCase(family: .systemMedium, claude: 3)] {
			let without = try renderLayout(item)
			for plan in ["Max 5x", String(repeating: "Max ", count: 20)] {
				let with = try renderLayout(item, plan: plan)
				XCTAssertEqual(with.shown, without.shown, item.name)
				if let shown = with.frame("plan.claude") {
					XCTAssertEqual(item.family, .systemLarge)
					let inside = try XCTUnwrap(with.frame("title.claude")).insetBy(dx: -1, dy: -1)
					XCTAssertTrue(inside.contains(shown), item.name)
				} else {
					XCTAssertEqual(item.family, .systemMedium)
				}
			}
		}
	}

	/// subscription-quota ux/widget-quota.md "Client distinction".
	@MainActor
	func testLargeQuotaBlocksCarryTheirClientsRuleAndTint() throws {
		for scheme in [ColorScheme.light, .dark] {
			let item = LayoutCase(family: .systemLarge, claude: 3, codex: 2)
			let result = try renderLayout(item, scheme: scheme)
			let image = try XCTUnwrap(NSBitmapImageRep(data: result.png))
			let scale = CGFloat(image.pixelsHigh) / WidgetLayoutContract.canvas(.systemLarge).height
			func color(_ x: CGFloat, _ y: CGFloat) throws -> (red: CGFloat, green: CGFloat, blue: CGFloat) {
				let color = try XCTUnwrap(image.colorAt(x: Int(x * scale), y: Int(y * scale))?.usingColorSpace(.sRGB))
				return (color.redComponent, color.greenComponent, color.blueComponent)
			}
			for client in ["codex", "claude"] {
				let block = try XCTUnwrap(result.frame("block.\(client)"))
				let rule = try color(block.minX + 1.5, block.midY)
				let tint = try color(block.maxX - 2, block.midY)
				let outside = try color(block.midX, block.maxY + (client == "codex" ? 4 : 1))
				if client == "codex" {
					XCTAssertTrue(rule.red > rule.green + 0.3 && rule.green > rule.blue, "Codex rule is orange: \(rule) \(scheme)")
					XCTAssertGreaterThan(tint.red - tint.blue, outside.red - outside.blue + 0.02, "Codex tint: \(tint) over \(outside)")
				} else {
					XCTAssertTrue(rule.blue > rule.green + 0.3 && rule.red > rule.green + 0.2, "Claude rule is purple: \(rule) \(scheme)")
					XCTAssertLessThan(tint.green - tint.blue, outside.green - outside.blue - 0.01, "Claude tint: \(tint) over \(outside)")
				}
			}
		}
	}

}

// MARK: quota-stability — every state at every size

extension WidgetPresentationTests {
	/// The approved specimens' readings (ux/prototype): a failed client that
	/// partly recovered, an unconfirmed one with four states, and one whose only
	/// period ended.
	private static let mixed: [String: QuotaClientSpecimen] = [
		"codex": .init(windows: [.init(key: "codex", used: 82, readAt: -12, resets: -2, attributed: false, previous: true)]),
		"claude": .init(windows: [
			.init(key: "five_hour", used: 24, readAt: -1, attributed: false),
			.init(key: "seven_day", minutes: 10080, used: 65, readAt: -5, resets: 2880, attributed: false, last: true),
		], failure: "parse_failed"),
		"antigravity": .init(windows: [
			.init(key: "gemini-5h", label: "Gemini", used: 0, readAt: -1, attributed: false),
			.init(key: "gemini-weekly", label: "Gemini", minutes: 10080, used: 57, readAt: -6, resets: 2880, attributed: false),
			.init(key: "3p-5h", label: "Claude and GPT", used: 96, readAt: -42, attributed: false, expired: true, expectedAt: -37, interval: 5),
			.init(key: "3p-weekly", label: "Claude and GPT", minutes: 10080, used: nil, readAt: -1, resets: 2880, attributed: false),
		]),
	]

	@MainActor
	private func published(_ clients: [String: QuotaClientSpecimen], minutesLater: Double = 0,
		_ primary: QuotaWidgetClient, _ secondary: QuotaWidgetSecondaryClient = .none) async throws -> AgentDeckWidgetEntry {
		let group = try QuotaWidgetGroup(self)
		_ = await group.app().publish(try group.snapshot(clients), generation: 1)
		group.pass(minutes: minutesLater)
		return group.provider().entry(configuration: quotaIntent(primary, secondary))
	}

	private func readouts(_ entry: AgentDeckWidgetEntry, _ client: String, _ family: WidgetFamily) throws -> [QuotaWindowReadout] {
		let model = entry.surfaceModel
		let slot = try presented(model, client, family)
		return model.quotaWindows(for: slot, family: family).map { QuotaWindowReadout($0, in: slot, model: model) }
	}

	@MainActor
	func testEveryWindowKeepsItsOwnTimeAndMarkInAMixedCycleAtEverySize() async throws {
		let entry = try await published(Self.mixed, .antigravity, .claude)
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			try withWidgetLanguage(language) {
				let antigravity = try readouts(entry, "antigravity", .systemLarge)
				XCTAssertEqual(antigravity.map(\.span), english ? ["5-hour", "7-day", "5-hour", "7-day"] : ["5 小时", "7 天", "5 小时", "7 天"])
				XCTAssertEqual(antigravity.map(\.state), [nil, nil, .expired, .unreported])
				XCTAssertEqual(antigravity.map(\.share.text), ["0%", "57%", "96%", "—"], "a real zero is not a missing value")
				XCTAssertEqual(antigravity.map(\.age), english ? ["1 min ago", "6 min ago", "42 min ago", "1 min ago"] : ["1 分钟前", "6 分钟前", "42 分钟前", "1 分钟前"])
				XCTAssertEqual(antigravity.map(\.reset), ["↻ 1h", "↻ 2d", "↻ 1h", "↻ 2d"])
				XCTAssertEqual(antigravity[2].tone, .neutral, "an expired reading no longer warns")
				XCTAssertEqual(try readouts(entry, "claude", .systemLarge).map(\.state), [nil, .last])
				let codex = try XCTUnwrap(readouts(entry, "codex", .systemExtraLarge).first)
				XCTAssertEqual(codex.state, .pending)
				XCTAssertEqual(codex.previous, english ? "Last period 82%" : "上期 82%")

				let footers: [(WidgetFamily, String, String)] = [
					// Small shows the highest current percentage, expired or not.
					(.systemSmall, "42 min ago", "42 分钟前"), (.systemMedium, "42 min ago", "42 分钟前"),
					(.systemLarge, "Oldest 42 min ago", "最早 42 分钟前"), (.systemExtraLarge, "Oldest 42 min ago", "最早 42 分钟前"),
				]
				for (family, en, zh) in footers {
					let footer = WidgetQuotaFooterPresentation(model: entry.surfaceModel, family: family)
					XCTAssertEqual(footer.text, english ? en : zh, "\(family)")
					let result = try renderQuota(entry, family: family, inset: 16)
					try assertDisplayedWindows(result, model: entry.surfaceModel, family: family)
					let detailed = family == .systemLarge || family == .systemExtraLarge
					for (client, windows) in result.shown {
						for window in windows {
							XCTAssertEqual(result.frame("age.\(client).\(window)") != nil, detailed, "\(family) \(client).\(window)")
						}
					}
					if detailed { XCTAssertNotNil(result.frame("failure.claude"), "\(family)") }
					if family == .systemMedium {
						XCTAssertEqual(WidgetHeaderPresentation(entry: entry, family: family).notice, english ? "Unconfirmed" : "账号未确认")
					} else {
						XCTAssertNotNil(result.frame("unconfirmed.antigravity"), "\(family)")
					}
				}
			}
		}
	}

	@MainActor
	func testSmallChoosesTheTightestCurrentWindowThenTheLatestEndedOne() async throws {
		func ended(_ key: String, _ used: Double?, _ readAt: Double) -> QuotaWindowSpecimen {
			.init(key: key, used: used, readAt: readAt, resets: -1, attributed: false, previous: true)
		}
		func current(_ key: String, _ used: Double?) -> QuotaWindowSpecimen { .init(key: key, used: used, readAt: -6, attributed: false) }
		let cases: [([QuotaWindowSpecimen], String?, String)] = [
			([ended("a", 82, -1), current("b", 57)], "b", "an ended period never beats a current one"),
			([current("a", 12), current("b", 57), current("c", 57)], "b", "the first of equals"),
			([ended("a", 94, -20), ended("b", 82, -12)], "b", "the latest reading, not the highest"),
			([ended("a", 10, -12), ended("b", 82, -12)], "a", "the client's order breaks a tie"),
			([current("a", nil), ended("b", 82, -12)], "b", "a figure before none"),
			([ended("a", nil, -1), current("b", nil)], "b", "a current window without a percentage"),
			([ended("a", nil, -1)], nil, "nothing to show"),
		]
		for (windows, expected, context) in cases {
			let entry = try await published(["antigravity": .init(windows: windows)], .antigravity)
			XCTAssertEqual(try readouts(entry, "antigravity", .systemSmall).map(\.id), [expected].compactMap { $0 }, context)
			XCTAssertEqual(WidgetQuotaFooterPresentation(model: entry.surfaceModel, family: .systemSmall).text.isEmpty, expected == nil, context)
		}
	}

	@MainActor
	func testSmallReselectsAfterResetFromOnePublicationWithoutReload() async throws {
		let group = try QuotaWidgetGroup(self)
		let clients: [String: QuotaClientSpecimen] = ["codex": .init(windows: [
			.init(key: "short", used: 95, readAt: -1, resets: 6, attributed: false, expectedAt: 1, interval: 2),
			.init(key: "weekly", minutes: 10080, used: 48, readAt: -1, resets: 60, attributed: false),
		])]
		_ = await group.app().publish(try group.snapshot(clients), generation: 1)
		let provider = group.provider()
		let configuration = quotaIntent(.codex, .none)
		let first = provider.entry(configuration: configuration)
		let bytes = try group.files()
		let reloads = group.quotaReloads
		XCTAssertEqual(try readouts(first, "codex", .systemSmall).map(\.id), ["short"])

		group.pass(minutes: 4)
		let expired = provider.entry(configuration: configuration)
		XCTAssertEqual(try readouts(expired, "codex", .systemSmall).map(\.id), ["short"])
		let expiredModel = expired.surfaceModel
		let expiredSlot = try presented(expiredModel, "codex", .systemSmall)
		let short = try XCTUnwrap(expiredSlot.windows.first { $0.key == "short" })
		XCTAssertEqual(expiredSlot.record?.state(of: short, now: expiredModel.now), .expired)

		group.pass(minutes: 3)
		let reset = provider.entry(configuration: configuration)
		let resetModel = reset.surfaceModel
		let resetSlot = try presented(resetModel, "codex", .systemSmall)
		XCTAssertEqual(resetSlot.record?.state(of: short, now: resetModel.now), .pending)
		XCTAssertEqual(try readouts(reset, "codex", .systemSmall).map(\.id), ["weekly"])
		XCTAssertTrue(try group.files() == bytes, "provider reads must leave the stored publication untouched")
		XCTAssertEqual(group.quotaReloads, reloads)
	}

	/// The stopped App's sign-in and plan stay on a Small card whose periods
	/// have all ended since.
	@MainActor
	func testSmallKeepsTheLoginAndPlanWhenOnlyEndedPeriodsRemain() async throws {
		var stopped = QuotaClientSpecimen.signed
		stopped.windows[1].resets = 12
		let entry = try await published(["codex": stopped], minutesLater: 13, .codex)
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				let result = try renderQuota(entry, family: .systemSmall, inset: 16)
				try assertDisplayedWindows(result, model: entry.surfaceModel, family: .systemSmall)
				let body = try XCTUnwrap(result.frame("body")).insetBy(dx: -1, dy: -1)
				for id in ["plan.codex", "login.codex", "previous.codex.codex"] {
					XCTAssertTrue(body.contains(try XCTUnwrap(result.frame(id), id)), id)
				}
				XCTAssertNil(result.frame("unconfirmed.codex"))
				let spoken = try XCTUnwrap(result.readingOrder.first).descriptor.value
				XCTAssertTrue(spoken.contains("Plus") && spoken.contains("example.test"), spoken)
				XCTAssertTrue(spoken.contains(language == "en" ? "Pending, Last period 82%" : "本期待更新, 上期 82%"), spoken)
				XCTAssertEqual(WidgetQuotaFooterPresentation(model: entry.surfaceModel, family: .systemSmall).text,
					language == "en" ? "18 min ago" : "18 分钟前")
			}
		}
	}

	@MainActor
	func testKnownSpansAreNeverCutHoweverLongTheSource() async throws {
		let long = "Claude Research With an Extended Context Model Name for Readability"
		func windows(_ prefix: String) -> [QuotaWindowSpecimen] {
			[.init(key: prefix + "a", label: long, used: 38, readAt: -48, resets: nil, attributed: false, last: true),
				.init(key: prefix + "b", label: long, minutes: 10080, used: 100, readAt: -59, attributed: false, expired: true, expectedAt: -50, interval: 5),
				.init(key: prefix + "c", label: long, minutes: 10080, used: 82, readAt: -59, resets: -1, attributed: false, previous: true)]
		}
		let entry = try await published(["codex": .init(windows: windows("x")), "claude": .init(windows: windows("y"), failure: "probe_failed")], .codex, .claude)
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for family in [WidgetFamily.systemMedium, .systemLarge, .systemExtraLarge] {
					let result = try renderQuota(entry, family: family, inset: 16)
					for client in family == .systemMedium ? ["codex"] : ["codex", "claude"] {
						for window in try readouts(entry, client, family) {
							let key = "\(client).\(window.id)"
							let row = try XCTUnwrap(result.frame("row.\(key)"), key).insetBy(dx: -1, dy: -1)
							let font = try XCTUnwrap(result.layout.pointSizes["name.\(key)"])
							let marked = window.state.map { [("mark", WidgetCopy.text($0.titleKey), result.layout.pointSizes["mark.\(key)"] ?? 0, NSFont.Weight.semibold)] } ?? []
							for (role, text, size, weight) in [("name", try XCTUnwrap(window.span), font, .regular)] + marked {
								let frame = try XCTUnwrap(result.frame("\(role).\(key)"), "\(role) \(key)")
								XCTAssertGreaterThanOrEqual(frame.width + 1.5, QuotaWidgetFit.measureWidth(text, font: size, weight: weight), "\(language) \(family) \(role).\(key)")
								XCTAssertTrue(row.contains(frame), "\(language) \(family) \(role).\(key): \(frame) outside \(row)")
							}
							let value = try XCTUnwrap(result.frame(window.previous == nil ? "percent.\(key)" : "previous.\(key)"))
							XCTAssertTrue(row.contains(value), "\(language) \(family) \(key) value")
							let source = try XCTUnwrap(result.frame("source.\(key)"))
							XCTAssertTrue(row.contains(source), "\(language) \(family) \(key) source")
							if source.midY < value.maxY { XCTAssertLessThanOrEqual(source.maxX, value.minX + 1) }
						}
					}
				}
			}
		}
	}

	/// Old figures whose account was not confirmed say so instead of naming one,
	/// at every size, with one period ended and the last update failed. It makes
	/// no difference whether the old App said so or the new one learnt it.
	@MainActor
	func testOldFiguresWithoutAConfirmedAccountNameNoneAtAnySize() async throws {
		let clients = ["codex": "a***e@example.test", "claude": "c***e@example.test", "antigravity": "g***e@example.test"]
		var entries = [(Bool, QuotaTimelineProvider)]()
		for (confirmed, learnt) in [(true, false), (false, false), (false, true)] {
			let group = try QuotaWidgetGroup(self)
			try group.writeOldSnapshot(clients.mapValues { email in
				var old = QuotaClientSpecimen.signed
				(old.email, old.failure) = (email, "probe_failed")
				return old
			}) { records in
				guard !confirmed, !learnt else { return }
				for index in records.indices {
					var identity = records[index]["identity"] as? [String: Any] ?? [:]
					identity["quota_association"] = "unconfirmed"
					records[index]["identity"] = identity
				}
			}
			if learnt {
				let section = try quotaSection(clients.mapValues { .init(email: $0, plan: "Plus", failure: "probe_failed") }) {
					$0.merge(["state": "unknown", "freshness": "last_read", "unknown_reason": "probe_failed", "failure": "probe_failed"]) { $1 }
				}
				_ = await group.app().publish(try AppGroupDesktopSnapshotV1(
					envelope: widgetEnvelopeFixture("snapshot-complete").replacingSubscription(section), publicationTime: group.now), generation: 1)
			}
			group.pass(minutes: 13)
			entries.append((confirmed, group.provider()))
		}
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for (confirmed, provider) in entries {
					for (family, client) in WidgetLayoutContract.quotaFamilies.flatMap({ family in clients.keys.sorted().map { (family, $0) } }) {
						let label = "\(language) \(family) \(client) confirmed \(confirmed)"
						let entry = provider.entry(configuration: quotaIntent(try XCTUnwrap(QuotaWidgetClient(rawValue: client)), .some(.none)))
						let result = try renderQuota(entry, family: family, inset: 16)
						XCTAssertNil(result.frame("capacity"), label)
						let slot = try XCTUnwrap(result.frame("slot.\(client)"), label).insetBy(dx: -1, dy: -1)
						XCTAssertTrue(slot.contains(try XCTUnwrap(result.frame("content.\(client)"), label)), "\(label): \(String(describing: result.frame("content.\(client)"))) outside \(slot)")
						XCTAssertEqual(result.frame("login.\(client)") != nil, confirmed, label)
						XCTAssertEqual(result.frame("plan.\(client)") != nil, confirmed && family != .systemMedium, label)
						let header = WidgetHeaderPresentation(entry: entry, family: family)
						XCTAssertEqual(family == .systemMedium ? header.notice != nil : result.frame("unconfirmed.\(client)") != nil, !confirmed, label)
					}
				}
			}
		}
	}

	/// A failed update beside figures an earlier App left looks exactly as it
	/// does beside published ones, with and without a confirmed account.
	@MainActor
	func testAFailedUpdateLooksTheSameBesideOldAndPublishedFigures() async throws {
		let clients = ["codex", "claude", "antigravity"]
		func all(_ specimen: QuotaClientSpecimen) -> [String: QuotaClientSpecimen] { Dictionary(uniqueKeysWithValues: clients.map { ($0, specimen) }) }
		var cases = [(String, confirmed: Bool, old: QuotaTimelineProvider, published: QuotaTimelineProvider)]()
		for (name, reset, confirmed) in [("signed", 45.0, true), ("unconfirmed", 45, false), ("unconfirmed, one ended", 11, false), ("signed, one ended", 11, true)] {
			var signed = QuotaClientSpecimen.signed
			signed.windows[0].resets = reset
			var failed = signed
			(failed.failure, failed.sequence) = ("probe_failed", 6)
			if !confirmed { failed.email = nil }

			let old = try QuotaWidgetGroup(self)
			try old.writeOldSnapshot(all(signed))
			let section = try quotaSection(all(.init(email: signed.email, plan: signed.plan, failure: "probe_failed"))) { identity in
				guard !confirmed else { return }
				identity.merge(["state": "unknown", "freshness": "last_read", "unknown_reason": "probe_failed", "failure": "probe_failed"]) { $1 }
			}
			_ = await old.app().publish(try AppGroupDesktopSnapshotV1(
				envelope: widgetEnvelopeFixture("snapshot-complete").replacingSubscription(section), publicationTime: old.now), generation: 1)

			let published = try QuotaWidgetGroup(self)
			let app = published.app()
			_ = await app.publish(try published.snapshot(all(signed)), generation: 1)
			_ = await app.publish(try published.snapshot(all(failed)), generation: 2)
			for group in [old, published] { group.pass(minutes: 13) }
			cases.append((name, confirmed, old.provider(), published.provider()))
		}
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for (name, confirmed, old, published) in cases {
					for (family, client) in WidgetLayoutContract.quotaFamilies.flatMap({ family in clients.map { (family, $0) } }) {
						let label = "\(language) \(name) \(family) \(client)"
						let configuration = quotaIntent(try XCTUnwrap(QuotaWidgetClient(rawValue: client)), .some(.none))
						let (carried, own) = (old.entry(configuration: configuration), published.entry(configuration: configuration))
						XCTAssertEqual(carried.quotaCarriedOver, Set(clients), label)
						XCTAssertEqual(own.quotaCarriedOver, [], label)
						let result = try renderQuota(carried, family: family, inset: 16)
						XCTAssertEqual(result.png, try renderQuota(own, family: family, inset: 16).png, label)
						let slot = try XCTUnwrap(carried.surfaceModel.presentedQuotaClients(family: family).first)
						XCTAssertEqual(slot.windows.count, 2, label)
						XCTAssertEqual(carried.surfaceModel.quotaNeedsAttribution(slot), !confirmed, label)
						// Small and Medium say it in the footer, the others on the block.
						let footer = WidgetQuotaFooterPresentation(model: carried.surfaceModel, family: family).failure
						XCTAssertEqual(footer != nil, family == .systemSmall || family == .systemMedium, label)
						XCTAssertEqual(result.frame("failure.\(client)") != nil, footer == nil, label)
					}
				}
			}
		}
	}

	/// Two periods of the same span ended, as Antigravity's two pools do.
	@MainActor
	func testEndedWindowsOfOneSpanCanBeToldApartByTheirSources() async throws {
		func ended(_ label: String?, _ used: Double, minutes: Int = 300) -> QuotaWindowSpecimen {
			.init(key: "ended.\(minutes).\(label ?? "")", label: label, minutes: minutes, used: used, readAt: -20, resets: -5, attributed: false, previous: true)
		}
		func live(_ label: String) -> QuotaWindowSpecimen { .init(key: "live.\(label)", label: label, minutes: 10080, used: 57, readAt: -6, resets: 2880, attributed: false) }
		let pools = [ended("Gemini", 82), ended("Claude and GPT", 94)]
		let opus = [ended("Claude Opus 5.5 (1M context)", 82), ended("Claude Opus 5.5 Fast", 94)]
		let cases: [(String, WidgetFamily, [QuotaWindowSpecimen], en: Bool, zh: Bool)] = [
			("two pools", .systemExtraLarge, pools, true, false),
			("four windows", .systemExtraLarge, pools + [live("Gemini"), live("Claude and GPT")], true, false),
			("cut to the same letters", .systemExtraLarge, opus, true, true),
			("room for both", .systemLarge, pools, false, false),
			("one ended window", .systemExtraLarge, [ended("Claude Opus 5.5 (1M context)", 82), live("Gemini")], true, false),
			("another span", .systemExtraLarge, [ended("Gemini", 82), ended("Claude and GPT", 94, minutes: 10080)], true, false),
			("one source, two spans", .systemExtraLarge, [ended("Gemini", 82), ended("Gemini", 94, minutes: 10080)], true, false),
		]
		var entries = [AgentDeckWidgetEntry]()
		for item in cases { entries.append(try await published(["antigravity": .init(windows: item.2)], .antigravity)) }
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for (entry, (name, family, _, en, zh)) in zip(entries, cases) {
					let result = try renderQuota(entry, family: family, inset: 16)
					let style = try XCTUnwrap(result.layout.styles["antigravity"])
					for window in try readouts(entry, "antigravity", family) {
						let key = "antigravity.\(window.id)", label = "\(language) \(name) \(window.id)"
						let row = try XCTUnwrap(result.frame("row.\(key)"), label)
						XCTAssertEqual(row.height, style.rowHeight, accuracy: 1, "\(label): the row keeps its height")
						let (span, source, age) = (try XCTUnwrap(result.frame("name.\(key)"), label), try XCTUnwrap(result.frame("source.\(key)"), label), try XCTUnwrap(result.frame("age.\(key)"), label))
						XCTAssertTrue(row.insetBy(dx: -1, dy: -1).contains(source), label)
						let below = window.previous != nil && (language == "en" ? en : zh)
						XCTAssertEqual(source.midY > span.maxY, below, label)
						guard window.previous != nil else { continue }
						for role in ["bar", "reset", "percent"] { XCTAssertNil(result.frame("\(role).\(key)"), "\(label) \(role)") }
						XCTAssertLessThan(try XCTUnwrap(result.frame("mark.\(key)")).maxX, try XCTUnwrap(result.frame("previous.\(key)")).minX, label)
						guard below else { continue }
						XCTAssertEqual(source.midY, age.midY, accuracy: 1, label)
						XCTAssertLessThan(source.maxX, age.minX, label)
						// Whole, or cut only after what tells the two apart.
						let needed = min(QuotaWidgetFit.measureWidth(window.source, font: 11), QuotaWidgetFit.measureWidth("Claude Opus 5.5 (1M", font: 11))
						XCTAssertGreaterThanOrEqual(source.width + 1.5, needed, label)
					}
				}
			}
		}
	}

	/// Names a client really sends, where one window stands alone: the tightest
	/// one on Small, and the headline of a block with a single window.
	@MainActor
	func testALoneWindowShortensItsSourceBeforeItsSpan() async throws {
		enum Name { case whole, shortened, below }
		let opus = "Opus 5.5 (1M context)", pool = "Claude and GPT"
		func week(_ label: String?, used: Double = 89, expired: Bool = false) -> QuotaWindowSpecimen {
			.init(key: "week.\(label ?? "")", label: label, minutes: 10080, used: used, readAt: -8, resets: 4500, attributed: false,
				expired: expired, expectedAt: expired ? -7 : nil, interval: expired ? 5 : nil)
		}
		func five(_ label: String?) -> QuotaWindowSpecimen { .init(key: "five.\(label ?? "")", label: label, used: 24, readAt: -8, attributed: false) }
		let late = ["claude": QuotaClientSpecimen(windows: [week(opus, used: 100, expired: true)]),
			"codex": .init(windows: [week(nil, used: 100, expired: true)]), "antigravity": .init(windows: [week(pool, used: 100, expired: true)])]
		let cases: [(WidgetFamily, [String: QuotaClientSpecimen], QuotaWidgetClient, String, en: Name, zh: Name)] = [
			(.systemSmall, ["claude": .init(windows: [five(nil), week(nil, used: 57), week(opus)])], .claude, "claude", .shortened, .shortened),
			(.systemSmall, ["claude": .init(windows: [week(opus, expired: true)], failure: "probe_failed")], .claude, "claude", .shortened, .shortened),
			(.systemSmall, ["antigravity": .init(windows: [five("Gemini"), week("Gemini", used: 57), five(pool), week(pool)])], .antigravity, "antigravity", .shortened, .whole),
			(.systemSmall, ["antigravity": .init(windows: [week("Gemini")])], .antigravity, "antigravity", .whole, .whole),
			(.systemMedium, ["claude": .init(windows: [week(opus)])], .claude, "claude", .shortened, .whole),
			(.systemMedium, ["antigravity": .init(windows: [week("Gemini")])], .antigravity, "antigravity", .whole, .whole),
			(.systemMedium, ["claude": .init(windows: [week(opus, used: 100, expired: true)])], .claude, "claude", .shortened, .shortened),
			(.systemLarge, ["claude": .init(windows: [week(opus, used: 100, expired: true)])], .claude, "claude", .shortened, .shortened),
			(.systemExtraLarge, late, .claude, "claude", .below, .below),
			(.systemExtraLarge, late, .claude, "antigravity", .below, .below),
			(.systemExtraLarge, late, .claude, "codex", .whole, .whole),
		]
		var entries = [AgentDeckWidgetEntry]()
		for item in cases { entries.append(try await published(item.1, item.2)) }
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for (entry, (family, _, _, client, en, zh)) in zip(entries, cases) {
					let label = "\(language) \(family) \(client)"
					let result = try renderQuota(entry, family: family, inset: 16)
					let window = try XCTUnwrap(readouts(entry, client, family).first, label)
					let key = "\(client).\(window.id)"
					let (name, source) = (try XCTUnwrap(result.frame("name.\(key)"), label), result.frame("source.\(key)"))
					let font = try XCTUnwrap(result.layout.pointSizes["name.\(key)"])
					func width(_ text: String) -> CGFloat { QuotaWidgetFit.measureWidth(text, font: font, weight: .semibold) }
					let expected = language == "en" ? en : zh
					let shown = switch expected {
					case .whole: window.name
					case .shortened: QuotaWindowReadout.separator + window.spanName
					case .below: window.spanName
					}
					XCTAssertEqual(name.width, width(shown), accuracy: 2, "\(label): the span is drawn whole, without a stray separator")
					XCTAssertEqual(source == nil, expected == .whole, label)
					if let source, expected == .below {
						// On the reset's line, which was there before.
						let reset = try XCTUnwrap(result.frame("reset.\(key)"), label)
						XCTAssertEqual(source.midY, reset.midY, accuracy: 1, label)
						XCTAssertGreaterThan(source.minY, name.maxY - 2, label)
						XCTAssertEqual(source.minX, name.minX, accuracy: 1, label)
						XCTAssertLessThan(source.maxX, reset.minX, label)
						XCTAssertLessThanOrEqual(reset.maxX, try XCTUnwrap(result.frame("percent.\(key)")).minX + 1, label)
						let size = try XCTUnwrap(result.layout.pointSizes["percent.\(key)"])
						XCTAssertEqual(try XCTUnwrap(result.frame("row.\(key)")).height, QuotaWidgetFit.lineHeight(size) + QuotaRowStyle.headline.bar + 4, accuracy: 1, "\(label): the row keeps its height")
					} else if let source {
						XCTAssertEqual(source.maxX, name.minX, accuracy: 1, label)
						XCTAssertGreaterThan(source.width, font * 2, label)
						XCTAssertLessThan(source.width, width(window.label), label)
					}
					let canvas = WidgetLayoutContract.canvas(family)
					let body = CGRect(x: 0, y: 0, width: canvas.width - 32, height: canvas.height - 32)
					XCTAssertTrue(body.insetBy(dx: -1, dy: -1).contains(name), label)
					guard family != .systemSmall else { continue }
					XCTAssertEqual(result.layout.styles[client], .headline, label)
					let mark = result.frame("mark.\(key)")
					XCTAssertEqual(mark == nil, window.state == nil, label)
					XCTAssertLessThanOrEqual(name.maxX, (mark?.minX ?? .infinity) + 1, label)
					XCTAssertLessThanOrEqual(max(name.maxX, mark?.maxX ?? 0), try XCTUnwrap(result.frame("percent.\(key)")).minX + 1, label)
				}
			}
		}
	}

	/// The names clients really send, beside every mark and the widest figure.
	@MainActor
	func testNoSourceIsLeftOutAtAnySize() async throws {
		typealias Mark = (name: String, set: (inout QuotaWindowSpecimen) -> Void)
		let marks: [Mark] = [
			("none", { _ in }), ("last", { $0.last = true }),
			("expired", { ($0.expired, $0.expectedAt, $0.interval) = (true, -37, 5) }),
			("unreported", { $0.used = nil }), ("pending", { ($0.previous, $0.resets) = (true, -5) }),
		]
		func five(_ label: String?) -> QuotaWindowSpecimen { .init(key: "five.\(label ?? "")", label: label, used: 100, readAt: -42, resets: 83, attributed: false) }
		func week(_ label: String?) -> QuotaWindowSpecimen { .init(key: "week.\(label ?? "")", label: label, minutes: 10080, used: 100, readAt: -42, resets: 4500, attributed: false) }
		let opus = "Opus 5.5 (1M context)", pool = "Claude and GPT"
		let sets: [(String, QuotaWidgetClient, [QuotaWindowSpecimen])] = [
			("one", .claude, [week(opus)]), ("no reset", .claude, [{ var window = week(opus); window.resets = nil; return window }()]), ("one", .antigravity, [week(pool)]), ("one", .antigravity, [five("Gemini")]),
			("three", .claude, [five(nil), week(nil), week(opus)]),
			("four", .antigravity, [five("Gemini"), week("Gemini"), five(pool), week(pool)]),
		]
		for (name, client, windows) in sets {
			for mark in marks {
				let marked = windows.map { window in var copy = window; mark.set(&copy); return copy }
				let entry = try await published([client.rawValue: .init(windows: marked)], client)
				for language in ["en", "zh-Hans"] {
					try withWidgetLanguage(language) {
						for family in WidgetLayoutContract.quotaFamilies {
							let result = try renderQuota(entry, family: family, inset: 16)
							for window in try readouts(entry, client.rawValue, family) where !window.label.isEmpty {
								let key = "\(client.rawValue).\(window.id)", label = "\(language) \(family) \(name) \(mark.name) \(window.id)"
								let whole = try XCTUnwrap(result.frame("name.\(key)"), label)
								guard let source = result.frame("source.\(key)") else {
									// The full name in one piece.
									let font = try XCTUnwrap(result.layout.pointSizes["name.\(key)"], label)
									XCTAssertGreaterThanOrEqual(whole.width + 2, QuotaWidgetFit.measureWidth(window.name, font: font, weight: .semibold), label)
									continue
								}
								let font = try XCTUnwrap(result.layout.pointSizes["source.\(key)"], label)
								let least = min(QuotaWidgetFit.measureWidth(window.label, font: font), QuotaWidgetFit.measureWidth(window.label.prefix(3) + "…", font: font))
								XCTAssertGreaterThanOrEqual(source.width + 1, least, label)
							}
						}
					}
				}
			}
		}
	}

	/// macOS gives this size a window of 720 points. Should its margins take 30
	/// more, the widest line, an ended window in English, still fits its column.
	@MainActor
	func testTheWidestRowFitsAnExtraLargeColumn() async throws {
		func ended(_ label: String?, _ minutes: Int) -> QuotaWindowSpecimen {
			.init(key: "\(minutes).\(label ?? "")", label: label, minutes: minutes, used: 100, readAt: -42, resets: -5, attributed: false, previous: true)
		}
		let clients: [String: QuotaClientSpecimen] = ["codex": .init(windows: [ended(nil, 300), ended(nil, 43200)]),
			"claude": .init(windows: [ended(nil, 300), ended(nil, 10080), ended("Opus 5.5 (1M context)", 10080)]),
			"antigravity": .init(windows: [ended("Gemini", 300), ended("Claude and GPT", 300)])]
		let entry = try await published(clients, .codex, .claude)
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for width in [720.0, 704, 690] {
					let result = try renderQuota(entry, family: .systemExtraLarge, inset: 16, width: width)
					for client in clients.keys {
						for window in try readouts(entry, client, .systemExtraLarge) {
							let key = "\(client).\(window.id)", label = "\(language) \(width) \(key)"
							let row = try XCTUnwrap(result.frame("row.\(key)"), label)
							XCTAssertLessThanOrEqual(row.width, QuotaWidgetFit.contentWidth((width - 32 - 16) / 3, family: .systemExtraLarge) + 1, label)
							XCTAssertLessThanOrEqual(try XCTUnwrap(result.frame("previous.\(key)")).maxX, row.maxX + 1, label)
						}
					}
				}
			}
		}
	}

	@MainActor
	func testAWindowWithoutItsOwnTimeDoesNotBorrowAnothers() async throws {
		let entry = try await published(["codex": .init(windows: [
			.init(key: "a", used: 82, readAt: -5, attributed: false), .init(key: "b", minutes: 10080, used: 57, readAt: nil, attributed: false),
		])], .codex)
		let unknown = WidgetCopy.text("Read time unknown")
		XCTAssertEqual(try readouts(entry, "codex", .systemLarge).map(\.age), [WidgetCopy.format("%lld min ago", [5]), unknown])
		XCTAssertEqual(WidgetQuotaFooterPresentation(model: entry.surfaceModel, family: .systemMedium).text, unknown)
		XCTAssertEqual(WidgetQuotaFooterPresentation(model: entry.surfaceModel, family: .systemSmall).text, WidgetCopy.format("%lld min ago", [5]))
	}

	/// Gray where the reading expired, the usual tone where it did not.
	@MainActor
	func testAnExpiredWindowsTrackIsGrayAndAnEndedOneHasNone() async throws {
		let clients: [String: QuotaClientSpecimen] = ["codex": .init(windows: [
			.init(key: "live", used: 95, attributed: false),
			.init(key: "late", minutes: 10080, used: 95, readAt: -42, attributed: false, expired: true, expectedAt: -37, interval: 5),
			.init(key: "ended", minutes: 1440, used: 95, readAt: -42, resets: -1, attributed: false, previous: true),
		])]
		let entry = try await published(clients, .codex)
		for scheme in [ColorScheme.light, .dark] {
			for family in [WidgetFamily.systemMedium, .systemLarge, .systemExtraLarge] {
				let result = try renderQuota(entry, family: family, scheme: scheme, inset: 16)
				let image = try XCTUnwrap(NSBitmapImageRep(data: result.png))
				let scale = CGFloat(image.pixelsHigh) / (WidgetLayoutContract.canvas(family).height - 32)
				func saturation(_ key: String) throws -> CGFloat {
					let bar = try XCTUnwrap(result.frame("bar.codex.\(key)"))
					let color = try XCTUnwrap(image.colorAt(x: Int((bar.minX + bar.width * 0.4) * scale), y: Int(bar.midY * scale))?.usingColorSpace(.sRGB))
					return max(color.redComponent, color.greenComponent, color.blueComponent) - min(color.redComponent, color.greenComponent, color.blueComponent)
				}
				XCTAssertGreaterThan(try saturation("live"), 0.4, "\(family) \(scheme)")
				XCTAssertLessThan(try saturation("late"), 0.12, "\(family) \(scheme)")
				for role in ["bar", "reset", "percent"] { XCTAssertNil(result.frame("\(role).codex.ended")) }
			}
		}
	}

	@MainActor
	func testAFailedUpdateIsSaidOnceAndAnUnconfirmedAccountHasNoName() async throws {
		var failed = QuotaClientSpecimen.signed
		(failed.failure, failed.windows[0].attributed) = ("probe_failed", false)
		let entry = try await published(["codex": failed], minutesLater: 5, .codex)
		for family in WidgetLayoutContract.quotaFamilies {
			try withWidgetLanguage("en") {
				let result = try renderQuota(entry, family: family, inset: 16)
				try assertDisplayedWindows(result, model: entry.surfaceModel, family: family)
				let footer = WidgetQuotaFooterPresentation(model: entry.surfaceModel, family: family).text
				let compact = family == .systemSmall || family == .systemMedium
				XCTAssertEqual(footer, compact ? "\(family == .systemSmall ? 10 : 14) min ago · Update failed" : family == .systemLarge ? "14 min ago" : "Oldest 14 min ago")
				XCTAssertEqual(result.frame("failure.codex") != nil, !compact)
				XCTAssertEqual(try readouts(entry, "codex", family).compactMap(\.state), [], "the rows do not repeat it")
				for id in ["login.codex", "plan.codex"] { XCTAssertNil(result.frame(id), "\(family) \(id)") }
				if family == .systemMedium { XCTAssertEqual(WidgetHeaderPresentation(entry: entry, family: family).notice, "Unconfirmed") }
				else { XCTAssertNotNil(result.frame("unconfirmed.codex"), "\(family)") }
			}
		}
	}
}

private final class WidgetLanguageBundle: Bundle, @unchecked Sendable {
	nonisolated(unsafe) static var target: Bundle?
	override func localizedString(forKey key: String, value: String?, table tableName: String?) -> String {
		Self.target?.localizedString(forKey: key, value: value, table: tableName) ?? super.localizedString(forKey: key, value: value, table: tableName)
	}
}


extension WidgetPresentationTests {
	func testAntigravityUsageUsesTheSelectedScopeAndKeepsLegacyAndEmptyDistinct() throws {
		let legacy = try snapshotWithoutClient(widgetFixture("snapshot-complete"), client: "antigravity")
		let original = try widgetFixture("snapshot-complete")
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(original)) as? Object)
		var usage = try XCTUnwrap(root["usage"] as? Object)
		var presentation = try XCTUnwrap(usage["presentation"] as? Object)
		var scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
		let codex = try XCTUnwrap(scopes.first { $0["client"] as? String == "codex" })
		var agy = codex
		agy["client"] = "antigravity"
		var periods = try XCTUnwrap(agy["periods"] as? Object)
		var items = try XCTUnwrap(periods["items"] as? [Object])
		for index in items.indices {
			var totals = try XCTUnwrap(items[index]["totals"] as? Object)
			totals["provider_cost"] = NSNull()
			totals["known_provider_cost"] = index == 0 ? "0" : "0.75"
			totals["pricing_complete"] = false
			totals["cache_write_tokens"] = 0
			items[index]["totals"] = totals
			var models = try XCTUnwrap(items[index]["models"] as? [Object])
			models[0]["model"] = "gemini-synthetic"
			models[0]["client"] = "antigravity"
			items[index]["models"] = models
		}
		periods["items"] = items
		agy["periods"] = periods
		scopes.removeAll { $0["client"] as? String == "antigravity" }
		scopes.append(agy)
		presentation["scopes"] = scopes
		usage["presentation"] = presentation
		root["usage"] = usage
		let snapshot = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: root))
		let now = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let english = try XCTUnwrap(Bundle(path: XCTUnwrap(WidgetCopy.resourceBundle.path(forResource: "en", ofType: "lproj"))))
		for kind in [AgentDeckWidgetKind.magnitude, .composition, .trust, .rhythm] {
			func model(_ snapshot: WidgetDesktopSnapshotV1, _ client: WidgetClient) -> WidgetSurfaceModel {
				let entry = AgentDeckWidgetEntry(date: now, outcome: .loaded(snapshot), kind: kind, client: client, period: .sevenDays)
				return WidgetSurfaceModel(entry: entry, now: now)
			}
			let current = model(snapshot, .antigravity)
			XCTAssertEqual(current.surface, .data)
			XCTAssertEqual(current.scope?.client, "antigravity")
			XCTAssertEqual(model(legacy, .antigravity).surface, .unavailable)
			XCTAssertEqual(model(legacy, .all).surface, .data)
			XCTAssertEqual(model(original, .antigravity).surface, .data, "the published empty scope remains locally readable")
			let header = WidgetHeaderPresentation(entry: current.entry, family: .systemLarge, bundle: english)
			let scope = switch kind {
			case .trust: "Antigravity · Today"
			case .rhythm: "Antigravity · 30 days"
			default: "Antigravity · 7 days"
			}
			XCTAssertEqual(header.scope, scope)
			if kind == .composition {
				XCTAssertEqual(current.period?.models.first.map { current.modelDisplay($0).text }, "gemini-synthetic")
				XCTAssertEqual(TokenComponent.items(for: current)?.first { $0.id == "cache-write" }?.value, 0)
			}
			if kind == .trust { XCTAssertTrue(current.trustProviders.isEmpty) }
			if kind == .rhythm { XCTAssertEqual(current.scope?.rhythm.activeDays, model(snapshot, .codex).scope?.rhythm.activeDays) }
			if kind == .magnitude {
				for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
					let items = current.trendItems(family: family)
					XCTAssertEqual(items.count, min(WidgetLayoutContract.bucketCount(family), current.scope?.daily.items.count ?? 0))
				}
			}
		}
		XCTAssertEqual(WidgetFormat.cost(nil, known: "0.00", incomplete: true), "—")
		XCTAssertEqual(WidgetFormat.cost(nil, known: "0.75", incomplete: true), "≈$0.75")
		XCTAssertEqual(WidgetFormat.cost("0", known: "0", incomplete: false), "$0.00")
	}

}

extension WidgetPresentationTests {
	func testClientComparisonReadsOneV1PublicationFromWriterThroughReader() throws {
		struct LegacyUsage: Decodable {
			let available: Bool
			let presentation: DesktopUsagePresentationV1
		}
		struct LegacyWidget: Decodable {
			let schema_version: Int
			let usage: LegacyUsage
		}

		let envelope = try widgetEnvelopeFixture("snapshot-complete")
		let published = AppGroupDesktopSnapshotV1(envelope: envelope)
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: directory) }
		try AppGroupSnapshotStore(directoryURL: directory).write(published)
		let reader = WidgetSnapshotReader(directoryURL: directory)
		let decoded = try reader.read()
		let bytes = try Data(contentsOf: directory.appendingPathComponent(WidgetSnapshotReader.fileName))
		let legacyReader = try JSONDecoder().decode(LegacyWidget.self, from: bytes)
		XCTAssertEqual(legacyReader.schema_version, 1)
		XCTAssertEqual(legacyReader.usage.available, decoded.usage.available)
		XCTAssertEqual(legacyReader.usage.presentation, decoded.usage.presentation)
		XCTAssertEqual(decoded.generatedAt, published.generatedAt)
		XCTAssertEqual(decoded.usage.from, published.usage.from)
		XCTAssertEqual(decoded.usage.to, published.usage.to)

		let comparison = try readabilityModel(decoded, kind: .clientComparison).comparison
		XCTAssertEqual(comparison.rows.map(\.client), ["codex", "claude", "antigravity"])
		let codex = try XCTUnwrap(comparison.rows[0].usage)
		XCTAssertEqual(codex.tokens, 1_440)
		XCTAssertEqual(codex.amount, .noEstimate)
		XCTAssertEqual(codex.coverage, .events(priced: 1, unpriced: 0))
		XCTAssertEqual(comparison.rows[1].usage?.tokens, 360)
		XCTAssertEqual(comparison.rows[2].readout, .unavailable(.periodsUnavailable))

		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: bytes) as? Object)
		var usage = try XCTUnwrap(object["usage"] as? Object)
		var presentation = try XCTUnwrap(usage["presentation"] as? Object)
		var scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
		scopes.removeAll { $0["client"] as? String == "antigravity" }
		for index in scopes.indices { scopes[index].removeValue(forKey: "hourly") }
		presentation["scopes"] = scopes
		usage["presentation"] = presentation
		usage.removeValue(forKey: "from")
		usage.removeValue(forKey: "to")
		object["usage"] = usage
		let snapshotURL = directory.appendingPathComponent(WidgetSnapshotReader.fileName)
		try JSONSerialization.data(withJSONObject: object)
			.write(to: snapshotURL, options: .atomic)
		try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: snapshotURL.path)

		let legacy = try reader.read()
		XCTAssertNil(legacy.usage.from)
		let today = try readabilityModel(legacy, kind: .clientComparison).comparison
		XCTAssertEqual(today.rows[0].usage?.tokens, 1_440)
		XCTAssertNil(today.rows[0].usage?.trend)
		XCTAssertEqual(today.rows[2].readout, .unavailable(.missingClient))
		let week = try readabilityModel(legacy, kind: .clientComparison, period: .sevenDays).comparison
		XCTAssertEqual(week.rows[0].usage?.trend?.tokens.count, 7)
		XCTAssertEqual(week.rows[0].usage?.trend?.lastDay, DesktopTimestamp.date(from: "2026-08-13T00:00:00Z"))
	}

	func testClientComparisonSeparatesAvailabilityAmountCoverageAndTrend() throws {
		let snapshot = try mixedComparisonFixture()
		let model = try readabilityModel(snapshot, kind: .clientComparison)
		let comparison = model.comparison
		XCTAssertEqual(comparison.maximumTokens, 2_800_000)
		let codex = try XCTUnwrap(comparison.rows[0].usage)
		let claude = try XCTUnwrap(comparison.rows[1].usage)
		let antigravity = try XCTUnwrap(comparison.rows[2].usage)
		XCTAssertEqual(codex.amount, .noEstimate)
		XCTAssertEqual(codex.coverage, .events(priced: 1, unpriced: 2_499))
		XCTAssertEqual(ClientComparisonText.coverage(codex.coverage).share.percent ?? -1, 0.04, accuracy: 0.000001)
		XCTAssertTrue(ClientComparisonText.coverage(codex.coverage).share.roundsToZero)
		XCTAssertEqual(claude.amount, .partial(3.25))
		XCTAssertEqual(claude.coverage, .events(priced: 0, unpriced: 3))
		XCTAssertEqual(ClientComparisonText.coverage(claude.coverage).share.percent, 0)
		XCTAssertNil(claude.trend)
		XCTAssertTrue(antigravity.hasNoActivity)
		XCTAssertEqual(antigravity.amount, .complete(0))
		XCTAssertEqual(antigravity.coverage, .noEvents)
		XCTAssertEqual(antigravity.trend?.tokens, Array(repeating: 0, count: 11))
		XCTAssertNil(antigravity.trend?.peakIndex)
		XCTAssertNil(ClientComparisonText.coverage(antigravity.coverage).share.percent)

		let noPricing = try snapshotEditingReadabilityScope(snapshot, client: "claude") { scope in
			var pricing = try XCTUnwrap(scope["pricing"] as? Object)
			pricing["available"] = false
			scope["pricing"] = pricing
		}
		let independent = try XCTUnwrap(readabilityModel(noPricing, kind: .clientComparison).comparison.rows[1].usage)
		XCTAssertEqual(independent.amount, .partial(3.25))
		XCTAssertEqual(independent.tokens, 2_800_000)
		XCTAssertEqual(independent.coverage, .unavailable)

		let noEvents = try snapshotEditingReadabilityScope(snapshot, client: "antigravity") {
			try editComparisonTodayTotals(&$0) { $0["events"] = 1 }
		}
		let zeroWithCalls = try XCTUnwrap(readabilityModel(noEvents, kind: .clientComparison).comparison.rows[2].usage)
		XCTAssertFalse(zeroWithCalls.hasNoActivity)
		XCTAssertEqual(ClientComparisonText.trend(zeroWithCalls, period: .today).summary, WidgetCopy.text("No token peak"))
	}

	func testClientComparisonRetainsSlotsForMissingAndNonuniqueInputs() throws {
		let snapshot = try mixedComparisonFixture()
		let duplicatePeriod = try snapshotEditingReadabilityScope(snapshot, client: "claude") { scope in
			var periods = try XCTUnwrap(scope["periods"] as? Object)
			var items = try XCTUnwrap(periods["items"] as? [Object])
			items.append(try XCTUnwrap(items.first { $0["period"] as? String == "today" }))
			periods["items"] = items
			scope["periods"] = periods
		}
		let changed = try editComparisonUsage(duplicatePeriod) { usage in
			var presentation = try XCTUnwrap(usage["presentation"] as? Object)
			var scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
			scopes.append(try XCTUnwrap(scopes.first { $0["client"] as? String == "codex" }))
			scopes.removeAll { $0["client"] as? String == "antigravity" }
			presentation["scopes"] = Array(scopes.reversed())
			usage["presentation"] = presentation
		}
		let comparison = try readabilityModel(changed, kind: .clientComparison).comparison
		XCTAssertEqual(comparison.rows.map(\.client), ["codex", "claude", "antigravity"])
		XCTAssertEqual(comparison.rows.map(\.readout), [
			.unavailable(.ambiguousClient), .unavailable(.ambiguousPeriod), .unavailable(.missingClient),
		])
		let todayOnly = try snapshotEditingReadabilityScope(snapshot, client: "codex") { scope in
			var periods = try XCTUnwrap(scope["periods"] as? Object)
			let items = try XCTUnwrap(periods["items"] as? [Object])
			periods["items"] = items.filter { $0["period"] as? String == "today" }
			scope["periods"] = periods
		}
		XCTAssertEqual(try readabilityModel(todayOnly, kind: .clientComparison, period: .sevenDays).comparison.rows[0].readout,
			.unavailable(.missingPeriod))
		let unavailable = try editComparisonUsage(snapshot) { $0["available"] = false }
		let unavailableModel = try readabilityModel(unavailable, kind: .clientComparison)
		XCTAssertEqual(unavailableModel.surface, .data)
		XCTAssertEqual(unavailableModel.comparison.rows.map(\.readout), Array(repeating: .unavailable(.usageUnavailable), count: 3))
	}

	func testClientComparisonTrendsUsePublishedCivilDatesAcrossDSTAndMidnight() throws {
		let original = try widgetFixture("snapshot-complete")
		for (from, to, day) in [
			("2026-03-08T00:00:00-08:00", "2026-03-09T00:00:00-07:00", "2026-03-08"),
			("2026-11-01T00:00:00-07:00", "2026-11-02T00:00:00-08:00", "2026-11-01"),
		] {
			let end = try XCTUnwrap(DesktopTimestamp.date(from: day + "T00:00:00Z"))
			let template = try snapshotEditingReadabilityScope(original, client: "codex") { scope in
				var daily = try XCTUnwrap(scope["daily"] as? Object)
				var items = try XCTUnwrap(daily["items"] as? [Object])
				let formatter = ISO8601DateFormatter()
				formatter.formatOptions = [.withFullDate]
				formatter.timeZone = TimeZone(secondsFromGMT: 0)
				for index in items.indices {
					let date = try XCTUnwrap(WidgetClientComparison.Trend.calendar.date(byAdding: .day, value: index - 89, to: end))
					items[index] = readabilityDay(formatter.string(from: date),
						tokens: index == 82 ? 999 : [85, 87].contains(index) ? 88 : 0, cost: index == 89 ? "100.00" : "0.00")
				}
				daily["items"] = items
				scope["daily"] = daily
				let hours: [Object] = (0 ..< 24).map { index in
					["hour": index, "value": ["tokens": [4, 6].contains(index) ? 91 : 0,
						"events": 0, "provider_cost": index == 23 ? "10.00" : "0.00", "cost_incomplete": false]]
				}
				scope["hourly"] = ["available": true, "through_hour": 23, "items": hours]
			}
			let snapshot = try editComparisonUsage(template) {
				$0["from"] = from
				$0["to"] = to
			}
			let late = try XCTUnwrap(DesktopTimestamp.date(from: to)).addingTimeInterval(60)
			let periods: [(WidgetPeriod, Int, Int, Int)] = [(.today, 24, 4, 0), (.sevenDays, 7, 2, -6), (.thirtyDays, 30, 22, -29)]
			for (period, count, peak, offset) in periods {
				let entry = AgentDeckWidgetEntry(date: late, outcome: .loaded(snapshot), kind: .clientComparison, client: .all, period: period)
				let model = WidgetSurfaceModel(entry: entry, now: late)
				let usage = try XCTUnwrap(model.comparison.rows[0].usage)
				let trend = try XCTUnwrap(usage.trend)
				XCTAssertEqual(trend.tokens.count, count)
				XCTAssertEqual(trend.peakIndex, peak)
				XCTAssertEqual(trend.lastDay, end)
				XCTAssertEqual(trend.firstDay, WidgetClientComparison.Trend.calendar.date(byAdding: .day, value: offset, to: end))
			}
		}
	}

	func testClientComparisonDoesNotFillBrokenOrUnanchoredSequences() throws {
		let original = try widgetFixture("snapshot-complete")
		let gaps = try snapshotEditingReadabilityScope(original, client: "codex") { scope in
			var daily = try XCTUnwrap(scope["daily"] as? Object)
			var items = try XCTUnwrap(daily["items"] as? [Object])
			items[items.count - 2] = try XCTUnwrap(items.last)
			daily["items"] = items
			scope["daily"] = daily
		}
		XCTAssertNil(try readabilityModel(gaps, kind: .clientComparison, period: .sevenDays).comparison.rows[0].usage?.trend)
		XCTAssertNotNil(try readabilityModel(gaps, kind: .clientComparison).comparison.rows[0].usage?.trend)

		let unanchored = try editComparisonUsage(gaps) {
			$0.removeValue(forKey: "from")
			$0.removeValue(forKey: "to")
		}
		let row = try XCTUnwrap(readabilityModel(unanchored, kind: .clientComparison).comparison.rows[0].usage)
		XCTAssertNil(row.trend)
		XCTAssertEqual(row.tokens, 1_440)
		let invalidBound = try editComparisonUsage(original) { $0["from"] = "2026-08-13T08:00:00Z" }
		XCTAssertNil(try readabilityModel(invalidBound, kind: .clientComparison).comparison.rows[0].usage?.trend)
		XCTAssertThrowsError(try snapshotEditingReadabilityScope(original, client: "codex") { scope in
			var hourly = try XCTUnwrap(scope["hourly"] as? Object)
			var items = try XCTUnwrap(hourly["items"] as? [Object])
			items.removeLast()
			hourly["items"] = items
			scope["hourly"] = hourly
		})
	}

	@MainActor
	func testClientComparisonXLShowsThreeRowsAtDefaultAndLargestTypeAndRejectsOtherFamilies() throws {
		let snapshot = try snapshotWithoutClient(mixedComparisonFixture(), client: "antigravity")
		let now = try XCTUnwrap(DesktopTimestamp.date(from: snapshot.generatedAt)).addingTimeInterval(6 * 60 * 60 + 1)
		let entry = AgentDeckWidgetEntry(date: now, outcome: .loaded(snapshot), kind: .clientComparison, client: .all, period: .today)
		let canvas = WidgetLayoutContract.canvas(.systemExtraLarge)
		let size = CGSize(width: canvas.width - 32, height: canvas.height - 32)
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for (theme, type) in [(ColorScheme.light, DynamicTypeSize.large), (.dark, .accessibility5)] {
					let capture = ClientComparisonRenderCapture()
					let view = AgentDeckWidgetView(entry: entry, familyOverride: .systemExtraLarge)
						.environment(\.dynamicTypeSize, type)
						.environment(\.colorScheme, theme)
						.frame(width: size.width, height: size.height)
						.background(theme == .dark ? Color.black : Color.white)
						.onPreferenceChange(ClientComparisonRowPreferenceKey.self) { capture.rows = $0 }
					let png = try renderedViewPNG(view, size: size)
					XCTAssertEqual(capture.rows.map(\.accessibility.label), ["Codex", "Claude", "Antigravity"])
					let canvas = CGRect(origin: .zero, size: size).insetBy(dx: -1, dy: -1)
					for row in capture.rows { XCTAssertTrue(canvas.contains(row.frame), "\(language) \(type): \(row.frame)") }
					for (upper, lower) in zip(capture.rows, capture.rows.dropFirst()) { XCTAssertLessThan(upper.frame.maxY, lower.frame.minY) }
					let descriptors = capture.rows.map(\.accessibility.value)
					XCTAssertTrue(descriptors[0].contains(WidgetCopy.text("No estimate")))
					XCTAssertTrue(descriptors[0].contains(WidgetCopy.format("Above zero, displayed as %@", value: "0%")))
					XCTAssertTrue(descriptors[0].contains(WidgetCopy.text("Stale")))
					XCTAssertTrue(descriptors[1].contains("≈$3.25"))
					XCTAssertTrue(descriptors[1].contains(WidgetCopy.text("No trend data")))
					XCTAssertTrue(descriptors[2].contains(WidgetCopy.text("Snapshot has no entry for this client")))
					let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
					attachment.name = "Client comparison · \(language) · \(type)"
					attachment.lifetime = .keepAlways
					add(attachment)
				}
			}
		}
		let unsupported = try ocrLines(entry: entry, family: .systemLarge, recognitionLanguages: ["en-US"])
		XCTAssertTrue(unsupported.contains { $0.contains(WidgetCopy.text("Choose the extra large widget size")) }, "\(unsupported)")
		XCTAssertFalse(unsupported.contains { $0.contains("≈$3.25") })
		let failed = AgentDeckWidgetEntry(
			date: now, outcome: .failed(.unreadable(category: .decode)),
			kind: .clientComparison, client: .all, period: .sevenDays
		)
		let unsupportedFailure = try ocrLines(entry: failed, family: .systemLarge, recognitionLanguages: ["en-US"])
		XCTAssertTrue(unsupportedFailure.contains { $0.contains(WidgetCopy.text("Choose the extra large widget size")) }, "\(unsupportedFailure)")
		XCTAssertFalse(unsupportedFailure.contains { $0.contains(WidgetCopy.text("Widget data could not be read")) })
	}

	@MainActor
	func testClientComparisonXLExplainsUnreadUsageInBothLanguages() throws {
		let snapshot = try editComparisonUsage(widgetFixture("snapshot-complete")) { $0["available"] = false }
		let date = try XCTUnwrap(DesktopTimestamp.date(from: snapshot.generatedAt))
		let entry = AgentDeckWidgetEntry(
			date: date, outcome: .loaded(snapshot), kind: .clientComparison, client: .all, period: .today
		)
		let canvas = WidgetLayoutContract.canvas(.systemExtraLarge)
		let size = CGSize(width: canvas.width - 32, height: canvas.height - 32)
		let expected = [
			(language: "en", title: "Usage unavailable for this client", reason: "Data not read"),
			(language: "zh-Hans", title: "该端用量数据不可用", reason: "数据未读到"),
		]

		for (language, title, reason) in expected {
			try withWidgetLanguage(language) {
				let capture = ClientComparisonRenderCapture()
				let view = AgentDeckWidgetView(entry: entry, familyOverride: .systemExtraLarge)
					.frame(width: size.width, height: size.height)
					.onPreferenceChange(ClientComparisonRowPreferenceKey.self) { capture.rows = $0 }
				_ = try renderedViewPNG(view, size: size)
				XCTAssertEqual(capture.rows.map(\.accessibility.label), ["Codex", "Claude", "Antigravity"], language)
				for row in capture.rows {
					let message = "\(language): \(row.accessibility.label) \(row.accessibility.value)"
					XCTAssertTrue(row.accessibility.value.contains(title), message)
					XCTAssertTrue(row.accessibility.value.contains(reason), message)
				}
			}
		}
	}

	private func editComparisonUsage(_ snapshot: WidgetDesktopSnapshotV1, edit: (inout Object) throws -> Void) throws -> WidgetDesktopSnapshotV1 {
		var object = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? Object)
		var usage = try XCTUnwrap(object["usage"] as? Object)
		try edit(&usage)
		object["usage"] = usage
		return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: object))
	}

	private func editComparisonTodayTotals(_ scope: inout Object, edit: (inout Object) -> Void) throws {
		var periods = try XCTUnwrap(scope["periods"] as? Object)
		var items = try XCTUnwrap(periods["items"] as? [Object])
		let index = try XCTUnwrap(items.firstIndex { $0["period"] as? String == "today" })
		var totals = try XCTUnwrap(items[index]["totals"] as? Object)
		edit(&totals)
		items[index]["totals"] = totals
		periods["items"] = items
		scope["periods"] = periods
	}

	private func editComparisonTodayPricing(_ scope: inout Object, priced: Int, unpriced: Int) throws {
		var pricing = try XCTUnwrap(scope["pricing"] as? Object)
		var items = try XCTUnwrap(pricing["items"] as? [Object])
		let index = try XCTUnwrap(items.firstIndex { $0["period"] as? String == "today" })
		items[index]["priced_events"] = priced
		items[index]["unpriced_events"] = unpriced
		pricing["items"] = items
		scope["pricing"] = pricing
	}

	private func mixedComparisonFixture() throws -> WidgetDesktopSnapshotV1 {
		let original = try widgetFixture("snapshot-complete")
		let expanded = try editComparisonUsage(original) { usage in
			var presentation = try XCTUnwrap(usage["presentation"] as? Object)
			var scopes = try XCTUnwrap(presentation["scopes"] as? [Object])
			var antigravity = try XCTUnwrap(scopes.first { $0["client"] as? String == "claude" })
			antigravity["client"] = "antigravity"
			let index = try XCTUnwrap(scopes.firstIndex { $0["client"] as? String == "antigravity" })
			scopes[index] = antigravity
			presentation["scopes"] = scopes
			usage["presentation"] = presentation
		}
		let codex = try snapshotEditingReadabilityScope(expanded, client: "codex") {
			try editComparisonTodayPricing(&$0, priced: 1, unpriced: 2_499)
		}
		let claude = try snapshotEditingReadabilityScope(codex, client: "claude") { scope in
			try editComparisonTodayTotals(&scope) {
				$0["tokens"] = 2_800_000
				$0["provider_cost"] = nil
				$0["pricing_complete"] = false
				$0["known_provider_cost"] = "3.25"
			}
			try editComparisonTodayPricing(&scope, priced: 0, unpriced: 3)
			scope.removeValue(forKey: "hourly")
		}
		return try snapshotEditingReadabilityScope(claude, client: "antigravity") { scope in
			try editComparisonTodayTotals(&scope) {
				$0["tokens"] = 0
				$0["events"] = 0
				$0["provider_cost"] = "0.00"
				$0["pricing_complete"] = true
			}
			try editComparisonTodayPricing(&scope, priced: 0, unpriced: 0)
			var hourly = try XCTUnwrap(scope["hourly"] as? Object)
			var items = try XCTUnwrap(hourly["items"] as? [Object])
			for index in items.indices {
				var value = try XCTUnwrap(items[index]["value"] as? Object)
				value["tokens"] = 0
				items[index]["value"] = value
			}
			hourly["items"] = items
			scope["hourly"] = hourly
		}
	}
}

@MainActor
private final class ClientComparisonRenderCapture {
	var rows: [ClientComparisonRenderedRow] = []
}

extension WidgetPresentationTests {
	func testTrustPricingBasisUsesScopedCountsAndBilingualResponseCopy() throws {
		let english = try readabilityBundle("en")
		let chinese = try readabilityBundle("zh-Hans")
		let alias = "acme-route-alias"
		let fixture = try identityPricing(
			priced: 3, unpriced: 2, identifiers: [alias, "codex-auto-review"],
			mapped: [identityGroups(alias, [identityGroup("gpt-5.4", rule: "acme", calls: 2, priced: 2)],
				rest: 1, reasons: ["model_mapping_unproven"])],
			reasons: ["codex-auto-review": "model_mapping_unproven"]
		)
		XCTAssertEqual(fixture.coverageLabel(bundle: english), "Pricing coverage · 1 mapped · 2 unpriced")
		XCTAssertEqual(fixture.coverageLabel(bundle: chinese), "定价覆盖 · 映射 1 · 未计价 2")
		let en = fixture.basis(rows: 4, bundle: english)
		let zh = fixture.basis(rows: 4, bundle: chinese)
		XCTAssertEqual(en.title, "Pricing basis · dated mappings")
		XCTAssertEqual(zh.title, "计价依据 · 按日期映射")
		XCTAssertEqual(en.lines.map(\.text), [
			"acme-route-alias → gpt-5.4 · official API key · 2 calls",
			"Other 1 call · Model not confirmed",
			"codex-auto-review · Model not confirmed",
		])
		XCTAssertEqual(zh.lines.map(\.text), [
			"acme-route-alias → gpt-5.4 · 官方 API key · 2 次",
			"其余 1 次 · 实际模型未经确认",
			"codex-auto-review · 实际模型未经确认",
		])
		XCTAssertEqual(en.lines.map(\.id), [.interval(alias, "acme"), .remainder(alias), .unpriced("codex-auto-review")])
		XCTAssertEqual(en.lines.map(\.continuation), [false, true, false])
		XCTAssertEqual(en.lines[1].full, "acme-route-alias, Other 1 call · Model not confirmed")
		XCTAssertNil(en.more)
		XCTAssertEqual(en.note, "Cost remains visibly incomplete")
		XCTAssertEqual(zh.note, "成本仍明确标记为不完整")
		let unmapped = try identityPricing(priced: 3, unpriced: 1, identifiers: ["codex-auto-review"])
		for bundle in [english, chinese] {
			let prefix = unmapped.coverageLabel(bundle: bundle) + " · "
			XCTAssertTrue(fixture.coverageLabel(bundle: bundle).hasPrefix(prefix))
			XCTAssertEqual(fixture.basis(rows: 4, bundle: bundle).note, unmapped.basis(rows: 4, bundle: bundle).note)
		}

		let response = try identityPricing(priced: 0, unpriced: 1, identifiers: [alias],
			mapped: [identityGroups(alias, [identityGroup("fixture-unlisted-model", calls: 1, priced: 0, missing: 1)])])
		let fact = response.basis(rows: 4, bundle: english)
		XCTAssertEqual(fact.title, "Pricing basis")
		XCTAssertEqual(fact.lines.first?.id, .response(alias, "fixture-unlisted-model"))
		XCTAssertEqual(fact.lines.first?.text,
			"acme-route-alias → fixture-unlisted-model · response record · 1 call confirmed, target has no price")
		XCTAssertEqual(response.basis(rows: 4, bundle: chinese).lines.first?.text,
			"acme-route-alias → fixture-unlisted-model · 响应记录 · 1 次已确认，目标没有价格")
		XCTAssertNil(fact.more)
	}

	func testTrustPricingBasisFoldsWholeGroupsAtFourThreeAndTwoLines() throws {
		let english = try readabilityBundle("en")
		let chinese = try readabilityBundle("zh-Hans")
		let split = "split-alias"
		let s1 = identityGroup("gpt-5.4", rule: "S1", start: "2027-01-02T10:00:00+10:00", calls: 1, priced: 1)
		let s2 = identityGroup("late", rule: "S2", start: "2027-01-02T09:00:00Z", calls: 2, priced: 1, missing: 1)
		let fixture = try identityPricing(priced: 2, unpriced: 2, identifiers: [split],
			mapped: [identityGroups(split, [s2, s1], rest: 1, reasons: ["model_mapping_unproven"])])
		let full = fixture.basis(rows: 4, bundle: english)
		XCTAssertEqual(full.lines.map(\.id), [.interval(split, "S1"), .interval(split, "S2"), .remainder(split)])
		XCTAssertEqual(full.lines[1].text, "→ late · official API key · 2 calls, 1 without a target price")
		XCTAssertEqual(full.lines[2].text, "Other 1 call · Model not confirmed")
		XCTAssertNil(full.more)
		let medium = fixture.basis(rows: 3, bundle: english)
		XCTAssertEqual(medium.lines.map(\.id), [.interval(split, "S1")])
		XCTAssertEqual(medium.more, "1 more mapping · 1 more unpriced")
		let short = fixture.basis(rows: 2, bundle: english)
		XCTAssertTrue(short.lines.isEmpty)
		XCTAssertEqual(short.more, "2 more mappings · 1 more unpriced")
		XCTAssertEqual(short.note, full.note)

		for bundle in [english, chinese] {
			for rows in [4, 3, 2] {
				let names = (0..<(rows - 1)).map { "partial-\($0)" }
				let mapped = names.map { identityGroups($0, [identityGroup("gpt-5.4", rule: $0, calls: 2, priced: 1)]) }
				let partial = try identityPricing(priced: rows - 1, unpriced: rows - 1, identifiers: names, mapped: mapped)
				let basis = partial.basis(rows: rows, bundle: bundle)
				XCTAssertEqual(basis.lines.count, rows - 1)
				XCTAssertTrue(basis.lines.allSatisfy(\.explainsUnpriced))
				XCTAssertNil(basis.more, "visible groups already explain every unpriced identifier")
				XCTAssertNotNil(basis.note)
				if rows == 4 {
					let folded = partial.basis(rows: 3, bundle: bundle)
					XCTAssertEqual(folded.lines.count, 1)
					XCTAssertEqual(folded.more, bundle == english ? "2 more mappings · 2 more unpriced" : "另有 2 条映射依据、2 项未计价")
				}
			}
		}

		let relay = "relay-pool-alias"
		let dual = identityGroup("gpt-5.6-luna", rule: "relay-B", start: "2027-01-02T09:00:00Z", calls: 1, priced: 1,
			channels: ["personal_subscription", "api_key"])
		let steady = identityGroups("steady-alias", [identityGroup("gpt-5.4", rule: "steady", calls: 2, priced: 2)])
		let multi = try identityPricing(priced: 7, unpriced: 3, identifiers: [relay, "codex-auto-review", "fixture-mystery-model"],
			mapped: [steady, identityGroups(relay, [dual, identityGroup("gpt-5.4", rule: "relay-A", calls: 2, priced: 2)],
				rest: 1, reasons: ["model_mapping_unproven"])])
		let trimmed = multi.basis(rows: 4, bundle: english)
		XCTAssertEqual(multi.coverageLabel(bundle: english), "Pricing coverage · 2 mapped · 3 unpriced")
		XCTAssertEqual(trimmed.lines.map(\.id), [.interval(relay, "relay-A"), .remainder(relay)])
		XCTAssertEqual(trimmed.more, "2 more mappings · 2 more unpriced")

		let complete = try identityPricing(priced: 7, unpriced: 0,
			mapped: [steady, identityGroups(relay, [dual, identityGroup("gpt-5.4", rule: "relay-A", calls: 2, priced: 2)])])
		let completeBasis = complete.basis(rows: 4, bundle: english)
		XCTAssertEqual(complete.coverageLabel(bundle: english), "Pricing coverage · 2 mapped")
		XCTAssertEqual(complete.coverageLabel(bundle: chinese), "定价覆盖 · 映射 2")
		let legacyComplete = try identityPricing(priced: 7, unpriced: 0)
		for bundle in [english, chinese] {
			XCTAssertTrue(complete.coverageLabel(bundle: bundle).hasPrefix(legacyComplete.coverageLabel(bundle: bundle) + " · "))
			for rows in [4, 3, 2] {
				XCTAssertNil(complete.basis(rows: rows, bundle: bundle).note)
			}
		}
		XCTAssertEqual(completeBasis.lines[1].text, "→ gpt-5.6-luna · official API key, personal subscription · 1 call")
		XCTAssertEqual(completeBasis.lines.count, 3)
		XCTAssertFalse(completeBasis.incomplete)
		XCTAssertNil(completeBasis.note)
		XCTAssertNil(completeBasis.more)
	}

	func testTrustPricingBasisRetainsUnpricedComponentAndUnnamedFallbacks() throws {
		let english = try readabilityBundle("en")
		let chinese = try readabilityBundle("zh-Hans")
		let mapping = identityGroups("my-alias", [identityGroup("gpt-5.4", rule: "group", calls: 1, priced: 1)],
			rest: 1, reasons: ["component_unmetered"])
		let component = try identityPricing(priced: 1, unpriced: 2, identifiers: ["gpt-5.4", "my-alias"], mapped: [mapping],
			reasons: ["gpt-5.4": "component_unmetered"])
		let englishLines = component.basis(rows: 4, bundle: english).lines.map(\.text)
		let chineseLines = component.basis(rows: 4, bundle: chinese).lines.map(\.text)
		XCTAssertEqual(Array(englishLines.suffix(2)), ["Other 1 call · Some calls have no price", "gpt-5.4 · Some calls have no price"])
		XCTAssertEqual(Array(chineseLines.suffix(2)), ["其余 1 次 · 部分调用没有价格", "gpt-5.4 · 部分调用没有价格"])

		for identifier in ["", "antigravity/"] {
			let pricing = try identityPricing(priced: 3, unpriced: 1, identifiers: [identifier], reasons: [identifier: "model_unresolved"])
			XCTAssertEqual(pricing.basis(rows: 4, bundle: english).lines.first?.text, identifier + "Usage without a model name")
			XCTAssertEqual(pricing.basis(rows: 4, bundle: chinese).lines.first?.text, identifier + "客户端未记录模型的用量")
			let withMapping = try identityPricing(priced: 1, unpriced: 2, identifiers: [identifier, "other"], mapped: [mapping])
			XCTAssertEqual(withMapping.basis(rows: 2, bundle: english).more, "1 more mapping · 3 more unpriced")
		}
	}

	@MainActor
	func testTrustMappedLargeShowsCoverageWithAndWithoutProviderHeading() throws {
		let fixture = try widgetFixture("snapshot-complete")
		let mapping = identityGroups("alias", [identityGroup("gpt-5.4", rule: "a", calls: 2, priced: 2)])
		for providers in [true, false] {
			let base = try trustReadabilityFixture(fixture, priced: 2, unpriced: 0, available: true, hasProviders: providers)
			let snapshot = try snapshotEditingReadabilityScope(base, client: "codex") { scope in
				scope["pricing"] = ["available": true, "items": [identityPricingItem(priced: 2, unpriced: 0, mapped: [mapping])]]
			}
			let model = try readabilityModel(snapshot, kind: .trust, client: .codex)
			let lines = try ocrLines(entry: model.entry, family: .systemLarge)
			XCTAssertTrue(lines.contains { $0.contains("Pricing basis") }, "\(lines)")
			XCTAssertTrue(lines.contains("100%"), "\(lines)")
			XCTAssertEqual(lines.contains { $0.contains("By provider") }, providers, "\(lines)")
			XCTAssertFalse(lines.contains { $0.contains("visibly incomplete") }, "\(lines)")
		}
	}

	@MainActor
	func testTrustMediumCoverageSurvivesWidgetContentInsets() throws {
		let fixture = try widgetFixture("snapshot-complete")
		let chinese = WidgetCopy.resourceBundle.preferredLocalizations.first?.hasPrefix("zh") == true
		let languages = chinese ? ["zh-Hans", "en-US"] : ["en-US"]
		let sizes = [CGSize(width: 338, height: 155), CGSize(width: 316, height: 133), CGSize(width: 306, height: 123)]

		let acme = identityGroups("acme-route-alias", [identityGroup("gpt-5.4", rule: "acme", calls: 2, priced: 2)],
			rest: 1, reasons: ["model_mapping_unproven"])
		let relayGroup = [
			identityGroup("gpt-5.4", rule: "relay-A", calls: 2, priced: 2),
			identityGroup("gpt-5.6-luna", rule: "relay-B", start: "2027-01-02T09:00:00Z", calls: 1, priced: 1),
		]
		let relayPartial = identityGroups("relay-pool-alias", relayGroup, rest: 1, reasons: ["model_mapping_unproven"])
		let steady = identityGroups("steady-alias", [identityGroup("gpt-5.4", rule: "steady", calls: 2, priced: 2)])
		let cases: [(name: String, priced: Int, unpriced: Int, identifiers: [String], mapped: [[String: Any]], captions: [String])] = [
			("F-PRICING-1", 3, 2, ["acme-route-alias", "codex-auto-review"], [acme], chinese ? ["映射 1", "未计价 2"] : ["1 mapped", "2 unpriced"]),
			("F-PRICING-3", 7, 3, ["relay-pool-alias", "codex-auto-review", "fixture-mystery-model"], [relayPartial, steady],
			 chinese ? ["映射 2", "未计价 3"] : ["2 mapped", "3 unpriced"]),
			("complete", 7, 0, [], [identityGroups("relay-pool-alias", relayGroup), steady], chinese ? ["映射 2"] : ["2 mapped"]),
		]

		func normalized(_ text: String) -> String {
			text.lowercased().filter { $0.isLetter || $0.isNumber || $0 == "%" }
		}
		let contextLabels = ["Attribution", "Determinable", "Inferred", "Unattributed", "Cost incomplete", "Updated now", "Today"]
			.map { WidgetCopy.text($0) } + [WidgetCopy.client(.codex)]
		print("Medium Trust content widths and heights (\(languages[0])): 338×155, 316×133, 306×123")
		for sample in cases {
			let legacy = try trustReadabilityFixture(fixture, priced: sample.priced, unpriced: sample.unpriced, available: true, hasProviders: true)
			let updated = try snapshotEditingReadabilityScope(legacy, client: "codex") { scope in
				scope["pricing"] = ["available": true, "items": [identityPricingItem(
					priced: sample.priced, unpriced: sample.unpriced, identifiers: sample.identifiers, mapped: sample.mapped
				)]]
			}
			let legacyModel = try readabilityModel(legacy, kind: .trust, client: .codex)
			let model = try readabilityModel(updated, kind: .trust, client: .codex)
			let prefix = chinese ? "定价覆盖" : "Pricing coverage"
			let percent = try XCTUnwrap(model.trustCoverage(family: .systemMedium)).share.text
			for size in sizes {
				let legacyLines = try ocrLines(entry: legacyModel.entry, family: .systemMedium, recognitionLanguages: languages, size: size)
				let lines = try ocrLines(entry: model.entry, family: .systemMedium, recognitionLanguages: languages, size: size)
				let before = normalized(legacyLines.joined(separator: " "))
				let after = normalized(lines.joined(separator: " "))
				let context = "\(sample.name), \(languages[0]), \(Int(size.width))×\(Int(size.height)): \(lines)"
				for text in [prefix] + sample.captions + [percent] {
					XCTAssertTrue(after.contains(normalized(text)), "\(context) missing \(text)")
				}
				for text in contextLabels where before.contains(normalized(text)) {
					XCTAssertTrue(after.contains(normalized(text)), "\(context) lost \(text) from \(legacyLines)")
				}
			}
		}
	}

	private func identityPricing(
		priced: Int, unpriced: Int, identifiers: [String] = [], mapped: [[String: Any]] = [], reasons: [String: String] = [:]
	) throws -> WidgetTrustPricing {
		let item = identityPricingItem(priced: priced, unpriced: unpriced, identifiers: identifiers, mapped: mapped, reasons: reasons)
		return WidgetTrustPricing(item: try JSONDecoder().decode(DesktopUsagePricingItemV1.self, from: JSONSerialization.data(withJSONObject: item)))
	}

	private func identityPricingItem(
		priced: Int, unpriced: Int, identifiers: [String] = [], mapped: [[String: Any]] = [], reasons: [String: String] = [:]
	) -> [String: Any] {
		["period": "today", "priced_events": priced, "unpriced_events": unpriced, "coverage": "0",
			"unpriced_identifiers": identifiers, "mapped_identifiers": mapped, "unpriced_reasons": reasons]
	}

	private func identityGroups(_ identifier: String, _ groups: [[String: Any]], rest: Int = 0, reasons: [String] = []) -> [String: Any] {
		["identifier": identifier, "groups": groups, "unmapped_unpriced_calls": rest, "unmapped_reasons": reasons]
	}

	private func identityGroup(
		_ target: String, rule: String? = nil, start: String = "2027-01-02T00:00:00Z",
		calls: Int, priced: Int, missing: Int = 0, channels: [String] = ["api_key"]
	) -> [String: Any] {
		var object: [String: Any] = ["evidence_class": rule == nil ? "response_fact" : "scoped_vendor_identity",
			"resolved_model": target, "calls": calls, "priced_calls": priced, "rate_missing_calls": missing]
		if let rule {
			object["rule_id"] = rule
			object["effective_from"] = start
			object["scope"] = ["endpoint": "official", "include_channels": channels]
		}
		return object
	}
}
