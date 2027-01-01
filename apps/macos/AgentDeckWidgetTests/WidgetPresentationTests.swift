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
	func testCurrentCodexLoginWithoutAssociationShowsAndSpeaksTheHint() throws {
		try assertCodexLoginHint(association: nil, expected: true)
	}

	@MainActor
	func testOnlyExactCodexConfirmationSuppressesVisibleAndSpokenHint() throws {
		try assertCodexLoginHint(association: "confirmed", expected: false)
		try assertCodexLoginHint(association: "future", expected: true)
	}

	@MainActor
	private func assertCodexLoginHint(association: String?, expected: Bool,
		file: StaticString = #filePath, line: UInt = #line) throws {
		let snapshot = try identityWidgetFixture { clients in
			clients.removeAll { $0["client"] as? String != "codex" }
			var identity = clients[0]["identity"] as! [String: Any]
			identity["email_masked"] = "a***e@example.test"
			identity["quota_association"] = association
			clients[0]["identity"] = identity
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
		XCTAssertEqual(visible.contains(hint.filter { !$0.isWhitespace }), expected, "\(labels)", file: file, line: line)

		let model = WidgetSurfaceModel(entry: entry, now: now)
		let client = try XCTUnwrap(model.presentedQuotaClients(family: .systemLarge).first)
		let login = try XCTUnwrap(model.quotaLogin(client, family: .systemLarge))
		XCTAssertEqual(WidgetCopy.spokenLogin(login), spoken + (expected ? ", " + WidgetCopy.text("Sign-in link unverified") : ""), file: file, line: line)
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
	func testInvalidatedQuotaFootersFitAndPreferTheKnownReason() throws {
		let snapshot = try identityWidgetFixture { clients in
			clients[0]["quota_context"] = ["reason": "new-reason"]
			clients[1]["quota_context"] = ["reason": "identity_key_reset"]
		}
		let date = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
			let entry = AgentDeckWidgetEntry(date: date, outcome: .loaded(snapshot), kind: .quota, client: .claude, period: .today)
			let model = WidgetSurfaceModel(entry: entry, now: date)
			XCTAssertEqual(model.quotaFooterStatus(family: family)?.detailKey, "Prior quota unlinked")
			XCTAssertFalse(model.qualifiers(family: family).contains(.empty))
			let size = WidgetLayoutContract.canvas(family)
			let capture = QuotaGeometryCapture()
			let view = QuotaGeometryProbe(content: AgentDeckWidgetView(entry: entry, familyOverride: family)
				.frame(width: size.width, height: size.height)
				.background(GeometryReader { proxy in
					Color.clear.preference(key: QuotaWidgetGeometryPreferenceKey.self, value: ["canvas": proxy.frame(in: .global)])
				}), capture: capture)
			_ = try renderedViewPNG(view, size: NSSize(width: size.width, height: size.height))
			let footer = try XCTUnwrap(capture.frames[family == .systemLarge ? "footer" : "contextFooter"])
			let canvas = try XCTUnwrap(capture.frames["canvas"])
			XCTAssertTrue(canvas.insetBy(dx: -1, dy: -1).contains(footer))
			XCTAssertGreaterThan(footer.width, 0)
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
		// Only the small headline drops the cents. Neither form writes $1000.
		for (value, plain, small) in [
			(0, "$0.00", "$0.00"), (99.99, "$99.99", "$99.99"), (99.996, "$100.00", "$100"),
			(123.45, "$123.45", "$123"), (999.4, "$999.40", "$999"), (999.6, "$999.60", "$1.0k"),
			(999.99, "$999.99", "$1.0k"), (999.994, "$999.99", "$1.0k"), (999.995, "$1.0k", "$1.0k"),
			(999.999, "$1.0k", "$1.0k"), (1_000, "$1.0k", "$1.0k"), (1_234, "$1.2k", "$1.2k"),
			// An exact half goes to the even digit, as in the menu bar.
			(1.125, "$1.12", "$1.12"), (1.375, "$1.38", "$1.38"), (1_250, "$1.2k", "$1.2k"), (1_750, "$1.8k", "$1.8k"),
			(100.5, "$100.50", "$100"), (101.5, "$101.50", "$102"), (999.5, "$999.50", "$1.0k"), (1_249.5, "$1.2k", "$1.2k"),
		] as [(Double, String, String)] {
			XCTAssertEqual(WidgetFormat.cost(value, incomplete: false), plain)
			XCTAssertEqual(WidgetFormat.cost(value, incomplete: true), "≈\(plain)")
			XCTAssertEqual(WidgetFormat.cost(value, incomplete: false, compact: true), small)
			XCTAssertEqual(WidgetFormat.cost(value, incomplete: true, compact: true), "≈\(small)")
		}
		// A unit starts where the smaller one would round up into it.
		for (value, text) in [
			(0, "0"), (999, "999"), (1_000, "1K"), (1_440, "1K"), (27_300, "27K"), (999_499, "999K"), (999_500, "1.0M"),
			(16_400_000, "16.4M"), (99_949_999, "99.9M"), (99_950_000, "100M"), (391_200_000, "391M"),
			(999_950_000, "1.0B"), (13_300_000_000, "13.3B"),
		] as [(Int64, String)] {
			XCTAssertEqual(WidgetFormat.tokens(value), text, "\(value)")
		}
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
		XCTAssertTrue(WidgetHeaderPresentation(entry: entry, family: family).scope.contains(WidgetCopy.text("Quota owner unclear")))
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
			XCTAssertEqual(footer.notes.contains(WidgetCopy.text("Read time unknown")), unknown)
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
						XCTAssertFalse(semantics.accessibilityNodes[0].descriptor.value.isEmpty)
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

		let hourGrid = WidgetAccessibility.hourGrid(scope.rhythm, idle: WidgetCopy.text("No activity"))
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
				let unpriced = isChinese ? "3 项未计价" : "3 unpriced"
				let tokens = WidgetFormat.tokens(period.totals.tokens)
				let volume = isChinese ? "\(tokens) Token · 全部消耗" : "\(tokens) Tokens · All usage"
				let headline = WidgetMagnitudeLargeHeadline(totals: period.totals, period: .thirtyDays, bundle: bundle)
				let footer = WidgetFooterPresentation(qualifiers: qualifiers, relativeTime: nil, bundle: bundle)
				// Without an estimate the count adds nothing.
				XCTAssertEqual(headline.badgeText, expected.qualifier == .noEstimate ? status : "\(status) · \(unpriced)", language)
				XCTAssertEqual(headline.volume, isChinese ? "\(tokens) · 全部消耗" : "\(tokens) · All usage", language)
				XCTAssertEqual(footer.qualifierText, status, language)
				XCTAssertEqual(headline.accessibility, WidgetAccessibilityDescriptor(
					label: isChinese ? "30 天" : "30 Days", value: "\(expected.amount), \(volume), \(status)"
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
		for (tokens, peaks, shown, tied) in [
			([0, 0, 0, 0], [], [], nil),
			([0, 0, 0, 100], [3], ["Aug 13"], nil),
			([100, 99, 0, 100], [0, 3], ["Aug 10", "Aug 13"], 2),
			([100, 100, 100, 99], [0, 1, 2], ["Aug 12"], 3),
		] as [([Int], [Int], [String], Int?)] {
			let snapshot = try snapshotEditingReadabilityScope(fixture) { scope in
				let costs = ["7.00", "7.00", "1.00", "3.00"]
				let days = dates.indices.map { readabilityDay(dates[$0], tokens: tokens[$0], cost: costs[$0]) }
				scope["daily"] = ["available": true, "items": days]
			}
			let calendar = try readabilityModel(snapshot, kind: .rhythm).rhythmCalendar
			XCTAssertEqual(calendar.peakDates, peaks.map { dates[$0] })
			XCTAssertEqual(calendar.items.indices.filter { calendar.isPeak(calendar.items[$0]) }, peaks)
			XCTAssertEqual(calendar.items.map(calendar.level), tokens.map { $0 == 0 ? 0 : 5 })
			for (bundle, text) in [(english, tied.map { "\($0) tied" }), (chinese, tied.map { "并列 \($0) 天" })] {
				let visible = calendar.shownPeaks(bundle: bundle, locale: locale)
				XCTAssertEqual(visible.dates, shown)
				XCTAssertEqual(visible.tied, text)
			}
			let englishValue = WidgetAccessibility.calendar(calendar, bundle: english, locale: locale).value
			let chineseValue = WidgetAccessibility.calendar(calendar, bundle: chinese, locale: locale).value
			if peaks.isEmpty {
				XCTAssertTrue(englishValue.hasSuffix("No activity"))
				XCTAssertTrue(chineseValue.hasSuffix("无活动"))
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
						WidgetAccessibilityDescriptor(label: "计价覆盖", value: expectedZH + expectedSuffixZH))
					// Medium does not draw the line, so its description ends with it.
					XCTAssertEqual(WidgetAccessibility.pricingCoverage(coverage, costIncomplete: true, bundle: english).value,
						expectedEN + expectedSuffixEN + ", Cost incomplete")
					XCTAssertEqual(WidgetAccessibility.pricingCoverage(coverage, costIncomplete: true, bundle: chinese).value,
						expectedZH + expectedSuffixZH + ", 成本不完整")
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
		// The share ends the coverage heading's line, and OCR may join the two.
		XCTAssertTrue(lines.contains { $0 == "0%" || $0.hasSuffix(" 0%") }, "\(lines)")
		// The heading speaks the count. The note names what has no price.
		XCTAssertTrue(lines.contains { $0.contains("Unpriced identifiers") }, "\(lines)")
		XCTAssertFalse(lines.contains { $0.contains("unpriced events") }, "\(lines)")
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
		XCTAssertEqual(unattributed.amount, .tokens("2K"))
		XCTAssertEqual(unattributed.tokens, "2K")
		XCTAssertTrue(unattributed.costIncomplete)
		XCTAssertNil(unattributed.share)
		XCTAssertEqual(model.trustTiers.first { $0.quality == "inferred" }?.amount, .tokens("0"), "one card reads one unit")

		let headline = try XCTUnwrap(model.trustHeadline)
		XCTAssertEqual(headline.quality, "determinable")
		XCTAssertNil(headline.share, "an unavailable share must not become the small headline")

		let pricing = try XCTUnwrap(model.trustPricing)
		XCTAssertTrue(pricing.incomplete)
		XCTAssertEqual(pricing.pricedEvents, 0)
		XCTAssertEqual(model.trustCoverage(family: .systemMedium)?.share.text, "0%")
		XCTAssertEqual(pricing.unpricedIdentifiers, ["claude/claude-sonnet-5", "codex/gpt-5"])
		XCTAssertTrue(model.trustCostIncomplete, "every size must show or speak that cost is incomplete")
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
		XCTAssertEqual(unpriced.trustTiers.map(\.amount), [.cost("≈$1.25"), .cost("≈$0.50"), .cost("≈$0.25")])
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
		case (.rhythm, .systemMedium): ["legend", "hour-axis", "hour-grid"]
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
	private var sessionBatchClients: [WidgetClient] {
		DesktopSessionScopeSelectionV1.clients.compactMap { WidgetClient(rawValue: $0) }
	}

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
		for client in sessionBatchClients {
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
		for client in sessionBatchClients {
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
			for client in sessionBatchClients {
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
				for client in sessionBatchClients {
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
		XCTAssertEqual(smallAllModel.topModelLabel(smallTop).lead, "\(WidgetCopy.text("Short top model")) · Codex")
		XCTAssertTrue(smallAllLines.contains { $0.contains("Top") && $0.contains("Codex") }, "small all renders client in the top-model label: \(smallAllLines)")
		XCTAssertFalse(smallAllLines.contains { $0.contains("Top model") }, "the client takes the place of the long label: \(smallAllLines)")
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
		let model = WidgetSurfaceModel(entry: try quotaEntry(snapshot, client: .claude), now: Date())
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
			// W1/W2 large sign-in suffix follows Claude's own quota_association.
			let login = try XCTUnwrap(model.quotaLogin(try presented(model, "claude", .systemLarge), family: .systemLarge))
			XCTAssertEqual(login.associationUnconfirmed, !confirmed)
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
		inset: CGFloat = 0, dynamicType: DynamicTypeSize = .large
	) throws -> LayoutResult {
		let canvas = WidgetLayoutContract.canvas(family)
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
				let measured = try ["bar", "reset", "percent"].map { try XCTUnwrap(result.frame("\($0).\(id)"), file: file, line: line) }
				XCTAssertGreaterThanOrEqual(measured[0].height, 5, "\(id) bar", file: file, line: line)
				XCTAssertGreaterThan(measured[0].width, 16, "\(id) bar", file: file, line: line)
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
				XCTAssertTrue(readout.value.hasSuffix(quotaResetSentence(window, now: model.now)), file: file, line: line)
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
				required += ["name", "percent", "reset"].map { "\($0).\(id).\(window)" }
			}
			for role in ["title", "plan", "notes", "login"] where result.frame("\(role).\(id)") != nil {
				required.append("\(role).\(id)")
			}
		}
		for id in required {
			XCTAssertNotNil(layout.pointSizes[id], "\(context): missing rendered text role \(id)", file: file, line: line)
		}
		for (id, pointSize) in layout.pointSizes {
			XCTAssertGreaterThanOrEqual(pointSize, 11, "\(context): \(id) rendered at \(pointSize) pt", file: file, line: line)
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
			(LayoutCase(family: .systemMedium, claude: 2), true, ["claude": [.row]]),
			(LayoutCase(family: .systemMedium, codex: 3), false, ["codex": [.comfortable]]),
			(LayoutCase(family: .systemMedium, claude: 3, confirmed: false), true, ["claude": [.compact]]),
			(LayoutCase(family: .systemLarge, claude: 3, codex: 1), false, ["codex": [.headline], "claude": [.row]]),
			(LayoutCase(family: .systemLarge, claude: 3, codex: 3), true,
				["codex": [.row, .comfortable, .compact], "claude": [.row, .comfortable, .compact]]),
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

	func testQuotaPairingRequiresSupportedDurationUniqueLabelsAndAdjacency() throws {
		let snapshot = try observedQuotaShapes(antigravitySource: "antigravity_statusline")
		let windows = try XCTUnwrap(snapshot.subscription.clients.first { $0.client == "antigravity" }).windows
		XCTAssertEqual(windows.map(\.key), ["gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly"])

		func changing(_ window: AppGroupQuotaWindow, _ fields: Object) throws -> AppGroupQuotaWindow {
			var raw = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(window)) as? Object)
			raw.merge(fields) { _, changed in changed }
			return try JSONDecoder().decode(AppGroupQuotaWindow.self, from: JSONSerialization.data(withJSONObject: raw))
		}
		let extra = try changing(windows[0], ["key": "extra", "label": "Other pool", "window_minutes": 60])
		let thirdGemini = try changing(extra, ["label": "Gemini"])
		let sixty = try changing(windows[1], ["window_minutes": 60])
		let repeated = try changing(windows[1], ["window_minutes": 300])
		let unknownShort = try changing(windows[0], ["label": "Unknown pool"])
		let unknownLong = try changing(windows[1], ["label": "Unknown pool"])
		let pair = ["gemini-5h", "gemini-weekly"]
		let independent = [["gemini-5h"], ["gemini-weekly"]]
		let otherPair = [["3p-5h", "3p-weekly"]]
		let cases: [(String, [AppGroupQuotaWindow], [[String]])] = [
			("two valid pools", windows, [pair] + otherPair),
			("control with one unrelated extra row", windows + [extra], [pair] + otherPair + [["extra"]]),
			("60 minute duration", [windows[0], sixty] + Array(windows.suffix(2)), independent + otherPair),
			("repeated duration", [windows[0], repeated] + Array(windows.suffix(2)), independent + otherPair),
			("third row uses the same label", windows + [thirdGemini], independent + otherPair + [["extra"]]),
			("unrelated row separates the pair", [windows[0], extra] + Array(windows.dropFirst()), [["gemini-5h"], ["extra"], ["gemini-weekly"]] + otherPair),
			("same unknown label on both allowed durations", [unknownShort, unknownLong] + Array(windows.suffix(2)), independent + otherPair),
		]
		for (context, input, expectedGroups) in cases {
			XCTAssertGreaterThanOrEqual(input.count, 4, context)
			let readouts = input.map { QuotaWindowReadout(window: $0, name: $0.key, span: "", reset: "", resetSentence: "") }
			let groups = QuotaWindowGroup.groups(readouts, client: .antigravity)
			XCTAssertEqual(groups.map { $0.windows.map(\.id) }, expectedGroups, context)
			XCTAssertEqual(groups.flatMap { $0.windows.map(\.id) }, input.map(\.key), context)
			XCTAssertEqual(groups.filter { $0.pool != nil }.map { $0.windows.map(\.id) },
				expectedGroups.filter { $0.count == 2 }, context)
		}
	}

	@MainActor
	func testAntigravityMediumKeepsFourReportsAndConcurrentStatesWithOrWithoutPairing() throws {
		let family = WidgetFamily.systemMedium
		for source in ["antigravity_statusline", "antigravity_quota", "codex_app_server", nil] as [String?] {
			let snapshot = try observedQuotaShapes(antigravitySource: source)
			let entry = try quotaEntry(snapshot, client: .antigravity)
			let model = WidgetSurfaceModel(entry: entry, now: entry.date)
			let paired = source == "antigravity_statusline" || source == "antigravity_quota"
			for language in ["en", "zh-Hans"] {
				try withWidgetLanguage(language) {
					let typeSize: DynamicTypeSize = source == "antigravity_quota" ? .accessibility5 : .large
					let result = try renderQuota(entry, family: family, inset: 16, dynamicType: typeSize)
					try assertDisplayedWindows(result, model: model, family: family)
					if typeSize == .large {
						try assertQuotaTypography(result, styles: ["antigravity": [paired ? .paired : .singleLine]],
							context: "Medium four windows \(source ?? "missing source") \(language)")
						XCTAssertEqual(result.layout.pointSizes["marker.antigravity.gemini-5h"], 11)
					}
					XCTAssertEqual(result.shown["antigravity"], ["gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly"])
					XCTAssertEqual(result.frame("pool.antigravity.gemini-5h") != nil, paired)
					XCTAssertEqual(result.frame("pool.antigravity.3p-5h") != nil, paired)
					let header = WidgetHeaderPresentation(entry: entry, family: family)
					XCTAssertTrue(header.scope.contains(WidgetCopy.text("Quota owner unclear")))
					let footer = WidgetQuotaFooterPresentation(model: model, family: family)
					XCTAssertTrue(footer.notes.contains(WidgetCopy.text("Stale")))
					XCTAssertTrue(footer.notes.contains(WidgetCopy.text("Partial data")))
					let spoken = try XCTUnwrap(result.readingOrder.first?.descriptor.value)
					XCTAssertTrue(spoken.contains("example.test"))
					XCTAssertTrue(spoken.contains(WidgetCopy.text("Sign-in link unverified")))
					XCTAssertTrue(spoken.contains(WidgetCopy.text("Reset not reported")))
					XCTAssertTrue(spoken.contains(WidgetCopy.text("Usage percentage unavailable")))
					XCTAssertTrue(spoken.contains(WidgetCopy.format("Above zero, displayed as %@", value: "0%")))
					if paired && language == "en" {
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
				try assertQuotaTypography(all, styles: ["claude": [.vertical], "codex": [.vertical],
					"antigravity": [.vertical, .groupedCompact]], context: "Extra Large three columns")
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
			XCTAssertNil(model.quotaFooterStatus(family: family))
			let text = try ocrLines(entry: entry, family: family, recognitionLanguages: ["en-US"]).joined(separator: " ").lowercased()
			XCTAssertTrue(text.range(of: #"20\s*m"#, options: .regularExpression) != nil, "\(familyName(family)): \(text)")
		}
	}

	/// ux/menubar.md 「套餐的位置」 on the Widget: large names Claude's confirmed,
	/// current sign-in's plan where Codex's is; nowhere else, never at a price.
	@MainActor
	func testClaudePlanSitsWhereCodexsDoesUnderTheSameRule() throws {
		let windows = claudeWindows(count: 3)
		func model(_ snapshot: WidgetDesktopSnapshotV1, date: String = "2026-08-13T10:00:00Z") throws -> WidgetSurfaceModel {
			let date = try XCTUnwrap(WidgetTimelinePolicy.date(date))
			let entry = try quotaEntry(snapshot, client: .all).at(date)
			return WidgetSurfaceModel(entry: entry, now: date)
		}
		func claudePlan(_ snapshot: WidgetDesktopSnapshotV1, _ family: WidgetFamily, date: String = "2026-08-13T10:00:00Z") throws -> String? {
			let model = try model(snapshot, date: date)
			guard let client = model.presentedQuotaClients(family: family).first(where: { $0.client == .claude }) else { return nil }
			return model.quotaPlan(client, family: family)?.name
		}
		let confirmed = try claudeLocalSnapshot(windows: windows, confirmed: true, plan: "Max 5x")
		XCTAssertEqual(try claudePlan(confirmed, .systemLarge), "Max 5x")
		XCTAssertNil(try claudePlan(confirmed, .systemSmall))
		XCTAssertNil(try claudePlan(confirmed, .systemMedium))
		XCTAssertNil(try claudePlan(claudeLocalSnapshot(windows: windows, confirmed: true, association: "unconfirmed", plan: "Max 5x"), .systemLarge))
		XCTAssertNil(try claudePlan(claudeLocalSnapshot(windows: windows, confirmed: true, plan: nil), .systemLarge))
		// A stored plan the rule does not allow is not shown, whatever its name.
		for (state, shown) in [("raw_only", "Max 5x"), ("conflict", nil), ("missing", nil), ("future", nil)] as [(String, String?)] {
			let stored = try claudeLocalSnapshot(windows: windows, confirmed: true, plan: "Max 5x", planState: state)
			XCTAssertEqual(try claudePlan(stored, .systemLarge), shown, state)
		}
		// Re-evaluated at each entry's own date.
		let expiring = try claudeLocalSnapshot(windows: windows, confirmed: true, plan: "Max 5x", planUntil: "2026-08-13T10:01:00Z")
		XCTAssertEqual(try claudePlan(expiring, .systemLarge, date: "2026-08-13T10:00:59Z"), "Max 5x")
		XCTAssertNil(try claudePlan(expiring, .systemLarge, date: "2026-08-13T10:01:00Z"))
		// Codex: the quota side first; without one, the same identity rule.
		let codexClient = try presented(model(confirmed), "codex", .systemLarge)
		XCTAssertEqual(try model(confirmed).quotaPlan(codexClient, family: .systemLarge)?.name, "Plus")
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

	/// A plan whose sign-in expires adds its own timeline entry even when there
	/// is no mailbox to withdraw.
	func testPlanExpiryEntersLargeAndExtraLargeTimelines() throws {
		let now = try XCTUnwrap(WidgetTimelinePolicy.date("2026-08-13T10:00:00Z"))
		for seconds in [120, 180, 240] {
			let expiry = ISO8601DateFormatter().string(from: now.addingTimeInterval(Double(seconds)))
			let snapshot = try claudeLocalSnapshot(windows: claudeWindows(count: 3), confirmed: true, only: .claude, plan: "Max 5x", planUntil: expiry)
			var root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? Object)
			var subscription = try XCTUnwrap(root["subscription"] as? Object)
			var clients = try XCTUnwrap(subscription["clients"] as? [Object])
			var identity = try XCTUnwrap(clients[0]["identity"] as? Object)
			identity["email_masked"] = NSNull()
			clients[0]["identity"] = identity
			subscription["clients"] = clients
			root["subscription"] = subscription
			let bare = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: root))
			XCTAssertEqual(WidgetTimelinePolicy.refreshDate(suggestedAt: bare.nextRefreshAt, now: now).timeIntervalSince(now), 180)
			let provider = QuotaTimelineProvider(loader: .init(readSnapshot: { bare }), now: { now })
			for family in WidgetLayoutContract.quotaFamilies {
				let timeline = provider.timeline(configuration: quotaIntent(.claude, .some(.none)), family: family)
				// The windows' countdowns end hours later.
				let dates = timeline.entries.map { Int($0.date.timeIntervalSince(now)) }.filter { $0 < 3_600 }
				XCTAssertEqual(dates, family == .systemLarge || family == .systemExtraLarge ? [0, seconds] : [0], "\(familyName(family)) \(seconds)")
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
			case .rhythm: "Antigravity · 30 Days"
			default: "Antigravity · 7 Days"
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

// Usage portion of the 24b081e1 host transcode and Widget reader. Freeze the
// affected Codable layers and the old row key, while sharing the unchanged
// totals and period families. New metadata is lost by decoding, not by
// constructing a new helper payload in Swift.
private enum FrozenOpenCodeWidgetV1 {
	struct HelperEnvelope: Decodable {
		struct Payload: Decodable { let usage: Usage }
		let data: Payload
	}

	struct Snapshot: Decodable {
		let schemaVersion: Int
		let partial: Bool
		let usage: Usage
		enum CodingKeys: String, CodingKey {
			case schemaVersion = "schema_version"
			case partial, usage
		}
	}

	struct Usage: Decodable {
		let available: Bool
		let presentation: Presentation

		init(from decoder: Decoder) throws {
			let container = try decoder.container(keyedBy: CodingKeys.self)
			available = try container.decode(Bool.self, forKey: .available)
			presentation = try container.decodeIfPresent(Presentation.self, forKey: .presentation)
				?? Presentation(available: false, scopes: [], clientSubtotals: DesktopClientSubtotalsV1(available: false, items: []))
		}

		enum CodingKeys: String, CodingKey { case available, presentation }

		func period(_ client: String, _ period: String) -> Period? {
			guard available, presentation.available,
				let scope = presentation.scopes.first(where: { $0.client == client }), scope.periods.available
			else { return nil }
			return scope.periods.items.first { $0.period == period }
		}
	}

	struct Presentation: Codable {
		let available: Bool
		let scopes: [Scope]
		let clientSubtotals: DesktopClientSubtotalsV1

		enum CodingKeys: String, CodingKey {
			case available, scopes
			case clientSubtotals = "client_subtotals"
		}
	}

	struct Scope: Codable {
		let client: String
		let periods: Periods
		let daily: DesktopUsageDailyV1
		let hourly: DesktopUsageHourlyV1?
		let quality: DesktopUsageQualityV1
		let pricing: DesktopUsagePricingV1
		let rhythm: DesktopUsageRhythmV1

		enum CodingKeys: String, CodingKey {
			case client, periods, daily, hourly, quality, pricing, rhythm
		}

		init(from decoder: Decoder) throws {
			let fields = try decoder.container(keyedBy: CodingKeys.self)
			client = try fields.decode(String.self, forKey: .client)
			periods = try fields.decode(Periods.self, forKey: .periods)
			daily = try fields.decode(DesktopUsageDailyV1.self, forKey: .daily)
			// 24b081e1 permits an omitted hourly family, not explicit null.
			hourly = fields.contains(.hourly) ? try fields.decode(DesktopUsageHourlyV1.self, forKey: .hourly) : nil
			quality = try fields.decode(DesktopUsageQualityV1.self, forKey: .quality)
			pricing = try fields.decode(DesktopUsagePricingV1.self, forKey: .pricing)
			rhythm = try fields.decode(DesktopUsageRhythmV1.self, forKey: .rhythm)
		}
	}

	struct Periods: Codable {
		let available: Bool
		let items: [Period]
	}

	struct Period: Codable {
		let period: String
		let totals: DesktopPresentationTotalsV1
		let averagePerDay: DesktopPresentationAverageV1
		let peak: DesktopPresentationPeakV1
		let cacheHitShare: String?
		let models: [Model]

		enum CodingKeys: String, CodingKey {
			case period, totals, peak, models
			case averagePerDay = "average_per_day"
			case cacheHitShare = "cache_hit_share"
		}
	}

	struct Model: Codable, Identifiable {
		let client: String?
		let model: String
		let value: DesktopPresentationValueV1
		let share: String?
		var id: String { [client ?? "", model].joined(separator: "\u{0}") }

		enum CodingKeys: String, CodingKey { case client, model, value, totals, share }

		init(from decoder: Decoder) throws {
			let container = try decoder.container(keyedBy: CodingKeys.self)
			client = try container.decodeIfPresent(String.self, forKey: .client)
			model = try container.decode(String.self, forKey: .model)
			value = try container.decodeIfPresent(DesktopPresentationValueV1.self, forKey: .value)
				?? DesktopPresentationValueV1(legacy: container.decode(DesktopPresentationTotalsV1.self, forKey: .totals))
			share = try container.decodeIfPresent(String.self, forKey: .share)
		}

		func encode(to encoder: Encoder) throws {
			var container = encoder.container(keyedBy: CodingKeys.self)
			try container.encodeIfPresent(client, forKey: .client)
			try container.encode(model, forKey: .model)
			try container.encode(value, forKey: .value)
			try container.encodeIfPresent(share, forKey: .share)
		}
	}
}

@MainActor
private final class WidgetReconciliationRenderCapture {
	var notes = [WidgetReconciliationPresentation]()
	var geometry = [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement]()
	var spoken = [WidgetSpokenRole: WidgetAccessibilityDescriptor]()
}

/// Layout calls and the preference actions all run while the hosting view lays
/// out, on the main thread.
final class WidgetHeightReading: @unchecked Sendable {
	/// With no height limit: nothing is cut or squeezed.
	var needed: CGFloat?
	/// With no height at all: charts are at their minimum and texts keep one line.
	var least: CGFloat?
	var geometry = [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement]()
	var rows = [ClientComparisonRenderedRow]()
	var spoken = [WidgetSpokenRole: WidgetAccessibilityDescriptor]()
	var descriptors = [WidgetAccessibilityDescriptor]()
}

/// Takes exactly the canvas and places the card at its top left, so a card that
/// is too tall runs past the bottom by its whole excess. `fittingSize` reads
/// wrapped text too short; asking the card itself does not.
struct WidgetHeightLayout: Layout {
	let size: CGSize
	let reading: WidgetHeightReading

	func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
		size
	}

	func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
		guard let card = subviews.first else { return }
		let canvas = ProposedViewSize(width: size.width, height: size.height)
		reading.needed = card.sizeThatFits(ProposedViewSize(width: size.width, height: nil)).height
		reading.least = card.sizeThatFits(ProposedViewSize(width: size.width, height: 0)).height
		card.place(at: bounds.origin, anchor: .topLeading, proposal: canvas)
	}
}

@MainActor
func widgetHeightReading<Content: View>(_ content: Content, size: CGSize) -> WidgetHeightReading {
	let reading = WidgetHeightReading()
	let layout = WidgetHeightLayout(size: size, reading: reading)
	let probe = layout { content }
		.onPreferenceChange(WidgetUsageGeometryPreferenceKey.self) { reading.geometry = $0 }
		.onPreferenceChange(ClientComparisonRowPreferenceKey.self) { reading.rows = $0 }
		.onPreferenceChange(WidgetSpokenPreferenceKey.self) { reading.spoken = $0 }
		.onPreferenceChange(WidgetDescriptorsPreferenceKey.self) { reading.descriptors = $0 }
	let hosting = NSHostingView(rootView: probe)
	hosting.frame = NSRect(origin: .zero, size: size)
	hosting.layoutSubtreeIfNeeded()
	hosting.displayIfNeeded()
	if let bitmap = hosting.bitmapImageRepForCachingDisplay(in: hosting.bounds) {
		hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
	}
	return reading
}

/// One state of the small magnitude card: what it draws, and parts of what it speaks.
private struct SmallMagnitudeCase {
	typealias Pair = (en: String, zh: String)

	let name: String
	let client: WidgetClient
	var period: WidgetPeriod = .today
	let snapshot: WidgetDesktopSnapshotV1
	let amount: String
	let status: Pair?
	let volume: Pair
	let sessions: Pair
	let spokenAmount: [Pair]
	let spokenSessions: [Pair]
}

/// The width a small card's text takes alone, in the font the card gives it.
@MainActor
func widgetTextWidth(_ text: String, role: WidgetSmallText) -> CGFloat {
	let font: Font = switch role {
	case .amount, .trustReading: .system(size: 28, weight: .semibold, design: .rounded)
	case .topModel: .system(size: 13, weight: .semibold)
	case .topModelLabel, .topModelProvider, .trustLabel: .system(size: 11, weight: .semibold)
	case .footerUpdate, .footerPartial, .amountStatus, .volume, .sessions, .trustTiers, .trustTier, .busiest: .system(size: 11)
	}
	return NSHostingView(rootView: Text(verbatim: text).font(font).lineLimit(1).fixedSize()).fittingSize.width
}

extension WidgetPresentationTests {
	@MainActor
	func testOpenCodeUsageScopes() throws {
		let regular: [AgentDeckWidgetKind] = [.magnitude, .composition, .trust, .rhythm]
		let clients = ["all", "codex", "claude", "antigravity", "opencode"]
		XCTAssertEqual(WidgetClient.allCases.map(\.rawValue), clients)
		XCTAssertEqual(Set(WidgetClient.caseDisplayRepresentations.keys), Set(WidgetClient.allCases))
		XCTAssertEqual(QuotaWidgetClient.allCases.map(\.rawValue), Array(clients[1 ... 3]))
		XCTAssertEqual(QuotaWidgetSecondaryClient.allCases.map(\.rawValue), Array(clients[1 ... 3]))
		XCTAssertEqual(WidgetSessionScopeBatchCollector.selections.count, 12)
		XCTAssertEqual(ClientPeriodWidgetIntent().client, .all)
		XCTAssertEqual(ClientPeriodWidgetIntent().period, .today)
		XCTAssertEqual(ClientWidgetIntent().client, .all)
		for client in clients {
			XCTAssertEqual(try JSONDecoder().decode(WidgetClient.self, from: JSONEncoder().encode(client)).rawValue, client)
		}

		let directory = temporaryAppGroup()
		let legacy = try coldOpenCodeFixture("snapshot-complete", at: directory)
		XCTAssertFalse(legacy.snapshot.usage.presentation.scopes.contains { $0.client == "opencode" })
		for kind in regular {
			XCTAssertEqual(WidgetLayoutContract.supportedFamilies(kind), [.systemSmall, .systemMedium, .systemLarge])
			XCTAssertEqual(try readabilityModel(legacy.snapshot, kind: kind, client: .opencode).surface, .unavailable)
			for client in [WidgetClient.all, .codex, .claude, .antigravity] {
				let card = try readabilityModel(legacy.snapshot, kind: kind, client: client)
				XCTAssertEqual(card.surface, .data)
			}
		}
		let oldComparison = try readabilityModel(legacy.snapshot, kind: .clientComparison).comparison
		XCTAssertEqual(oldComparison.rows.map(\.client), Array(clients.dropFirst()))
		XCTAssertEqual(oldComparison.rows.last?.readout, .unavailable(.missingClient))
		XCTAssertEqual(WidgetLayoutContract.supportedFamilies(.clientComparison), [.systemExtraLarge])

		for frozenHost in [false, true] {
			let zero = try coldOpenCodeFixture("snapshot-opencode-zero", at: directory, frozenHost: frozenHost)
			let missing = try coldOpenCodeFixture("snapshot-opencode-missing", at: directory, frozenHost: frozenHost)
			XCTAssertFalse(zero.legacy.partial)
			XCTAssertTrue(missing.legacy.partial)
			XCTAssertEqual(zero.legacy.schemaVersion, 1)
			XCTAssertEqual(missing.legacy.schemaVersion, 1)
			XCTAssertEqual(missing.envelope.warnings, ["source_coverage_partial"])
			for period in WidgetPeriod.allCases {
				let key = period.rawValue
				for client in ["all", "codex"] {
					XCTAssertEqual(zero.legacy.usage.period(client, key)?.totals.tokens, 28)
					XCTAssertEqual(missing.legacy.usage.period(client, key)?.totals.tokens, 28)
				}
				XCTAssertEqual(zero.legacy.usage.period("opencode", key)?.totals.tokens, 0)
				XCTAssertNil(missing.legacy.usage.period("opencode", key))
				let confirmed = try readabilityModel(zero.snapshot, kind: .clientComparison, period: period).comparison
				let failedSource = try readabilityModel(missing.snapshot, kind: .clientComparison, period: period)
				XCTAssertEqual(confirmed.rows.last?.usage?.tokens, 0)
				XCTAssertEqual(confirmed.rows.last?.usage?.hasNoActivity, true)
				XCTAssertNil(failedSource.comparison.rows.last?.usage)
				XCTAssertEqual(failedSource.comparison.rows.first?.usage?.tokens, 28)
			}
			let oldAll = try readabilityModel(missing.snapshot, kind: .magnitude)
			XCTAssertEqual(oldAll.period?.totals.tokens, 28)
			XCTAssertTrue(oldAll.qualifiers.contains(.partial))
			let footer = WidgetFooterPresentation(qualifiers: oldAll.qualifiers, relativeTime: nil)
			XCTAssertTrue(footer.qualifierText.contains(WidgetCopy.text("Some data unavailable")))
			XCTAssertNil(try readabilityModel(missing.snapshot, kind: .magnitude, client: .opencode).period)
			let lost = try readabilityModel(missing.snapshot, kind: .magnitude, client: .opencode)
			let empty = try readabilityModel(zero.snapshot, kind: .magnitude, client: .opencode)
			XCTAssertNil(WidgetReconciliationCounts(lost.usageReconciliation))
			XCTAssertNil(WidgetReconciliationCounts(empty.usageReconciliation))
		}
		try assertOpenCodeWidgetPricing(at: directory)
		try assertOpenCodeWidgetRetention(at: directory)

		let mixed = try coldOpenCodeFixture("snapshot-opencode-reconciliation-mixed", at: directory).snapshot
		for kind in regular {
			let model = try readabilityModel(mixed, kind: kind, client: .opencode)
			XCTAssertEqual(model.surface, .data)
			XCTAssertEqual(model.period?.totals.tokens, 230)
			XCTAssertFalse(model.qualifiers.contains(.partial))
		}
		let sourceTime = try XCTUnwrap(WidgetTimelinePolicy.date(mixed.generatedAt))
		let entry = try readabilityModel(mixed, kind: .magnitude, client: .opencode).entry
		XCTAssertEqual(entry.surfaceModel.sessionScopeRow, .usageCount(3))
		XCTAssertEqual(entry.surfaceModel.usageAge, .current)
		XCTAssertEqual(entry.at(sourceTime.addingTimeInterval(15 * 60)).surfaceModel.usageAge, .aging)
		XCTAssertEqual(entry.at(sourceTime.addingTimeInterval(6 * 60 * 60)).surfaceModel.usageAge, .aging)
		XCTAssertEqual(entry.at(sourceTime.addingTimeInterval(6 * 60 * 60 + 1)).surfaceModel.usageAge, .old)
		let geometry = try coldOpenCodeFixture("snapshot-opencode-widget-mixed-geometry", at: directory).snapshot
		try assertOpenCodeWidgetReconciliation(mixed, geometry: geometry)
		try assertComparisonGeometry(at: directory)
		try assertCompositionGeometry(at: directory)
		try assertUsageCardGeometry(at: directory)
		try assertOpenCodeReconciliationCopy()

		let unreadable = directory.appendingPathComponent(WidgetSnapshotReader.fileName)
		try Data("{".utf8).write(to: unreadable)
		XCTAssertThrowsError(try WidgetSnapshotReader(directoryURL: directory).read()) {
			XCTAssertEqual($0 as? WidgetLoadFailure, .unreadable(category: .decode))
		}
		for kind in regular + [.clientComparison] {
			let failed = AgentDeckWidgetEntry(date: sourceTime, outcome: .failed(.unreadable(category: .decode)),
				kind: kind, client: .opencode, period: .today).surfaceModel
			XCTAssertEqual(failed.surface, .unavailable)
			XCTAssertNil(failed.period)
			XCTAssertNil(failed.usageReconciliation)
			XCTAssertTrue(failed.comparison.rows.allSatisfy { $0.readout == .unavailable(.usageUnavailable) })
			// The layout budget is for four rows. No input makes three.
			XCTAssertEqual(failed.comparison.rows.map(\.client), Array(clients.dropFirst()))
		}
	}

	private func coldOpenCodeFixture(
		_ name: String, at directory: URL, frozenHost: Bool = false,
		sessionScopeSummary: AppGroupSessionScopeSummarySetV1? = nil
	) throws -> (envelope: DesktopWireEnvelopeV1, snapshot: WidgetDesktopSnapshotV1, legacy: FrozenOpenCodeWidgetV1.Snapshot) {
		let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent()
		let data = try Data(contentsOf: root.appendingPathComponent("desktop/fixtures/v1/\(name).json"))
		let envelope = try decodeDesktopWireEnvelopeV1(data)
		let time = try XCTUnwrap(WidgetTimelinePolicy.date(envelope.data.generatedAt))
		let store = AppGroupSnapshotStore(directoryURL: directory)
		try store.write(AppGroupDesktopSnapshotV1(
			envelope: envelope, sessionScopeSummary: sessionScopeSummary, publicationTime: time
		), publicationTime: time)
		let url = directory.appendingPathComponent(WidgetSnapshotReader.fileName)
		if frozenHost {
			let old = try JSONDecoder().decode(FrozenOpenCodeWidgetV1.HelperEnvelope.self, from: data)
			var published = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? Object)
			var usage = try XCTUnwrap(published["usage"] as? Object)
			usage["presentation"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(old.data.usage.presentation))
			published["usage"] = usage
			// Emulate the old host's usage transcode. The producer payload and
			// every other App Group field are the fixture's original values.
			try JSONSerialization.data(withJSONObject: published).write(to: url)
		}
		let snapshot = try WidgetSnapshotReader(directoryURL: directory).read()
		let legacy = try JSONDecoder().decode(FrozenOpenCodeWidgetV1.Snapshot.self, from: Data(contentsOf: url))
		return (envelope, snapshot, legacy)
	}

	private func assertOpenCodeWidgetPricing(at directory: URL) throws {
		for (name, priced) in [("snapshot-opencode-widget-pricing", true), ("snapshot-opencode-widget-pricing-fallback", false)] {
			for frozenHost in [false, true] {
				let sample = try coldOpenCodeFixture(name, at: directory, frozenHost: frozenHost)
				XCTAssertEqual(sample.envelope.data.pricing != nil, priced)
				if priced {
					XCTAssertEqual(sample.envelope.data.pricing?.scope("all")?.period("today")?.pricing.apiEquivalent.knownAmount, "0.830000000")
					XCTAssertEqual(sample.envelope.data.pricing?.scope("opencode")?.period("today")?.pricing.apiEquivalent.knownAmount, "0.230000000")
				}
				let model = try readabilityModel(sample.snapshot, kind: .composition)
				let totals = try XCTUnwrap(model.period?.totals)
				XCTAssertEqual(totals.tokens, 530)
				XCTAssertEqual(totals.knownProviderCost, "0.600000000")
				XCTAssertEqual(WidgetMagnitudePrice(totals).amount, "≈$0.60")
				let top = try XCTUnwrap(model.period?.models.prefix(4))
				let openCode = top.filter { $0.client == "opencode" }
				let expectedNames: Set<String> = ["provider-a/model-x", "provider-b/model-x"]
				XCTAssertEqual(Set(openCode.map(\.model)), expectedNames)
				XCTAssertEqual(openCode.count, 2)
				XCTAssertEqual(Set(top.map(\.id)).count, top.count)
				XCTAssertEqual(openCode.map(\.value.tokens), [115, 115])
				let displayed = openCode.map { model.modelDisplay($0) }
				if frozenHost {
					XCTAssertEqual(Set(displayed.map(\.model)), expectedNames)
					XCTAssertTrue(openCode.allSatisfy { $0.openCodeIdentity == nil })
				} else {
					XCTAssertEqual(displayed.map(\.model), ["model-x", "model-x"])
					XCTAssertEqual(Set(displayed.compactMap(\.clientLabel)), ["OpenCode · provider-a", "OpenCode · provider-b"])
				}
				let legacy = try XCTUnwrap(sample.legacy.usage.period("all", "today"))
				let oldTop = legacy.models.prefix(4)
				let oldOpenCode = oldTop.filter { $0.client == "opencode" }
				XCTAssertEqual(Set(oldOpenCode.map(\.model)), expectedNames)
				XCTAssertEqual(Set(oldTop.map(\.id)).count, oldTop.count)
				XCTAssertEqual(oldOpenCode.map(\.value.tokens), [115, 115])
				XCTAssertEqual(legacy.totals.tokens, 530)

				let comparison = try readabilityModel(sample.snapshot, kind: .clientComparison).comparison
				let usage = try XCTUnwrap(comparison.rows.last?.usage)
				XCTAssertEqual(comparison.maximumTokens, 300)
				XCTAssertEqual(usage.tokens, 230)
				XCTAssertEqual(usage.amount, .noEstimate)
				XCTAssertEqual(ClientComparisonText.amount(usage.amount).text, "—")
				XCTAssertEqual(usage.coverage, .events(priced: 2, unpriced: 1))
				XCTAssertEqual(ClientComparisonText.coverage(usage.coverage).share.percent ?? -1, 200.0 / 3, accuracy: 0.001)
			}
		}
	}

	@MainActor
	private func assertOpenCodeWidgetRetention(at directory: URL) throws {
		for (name, client) in [
			("snapshot-opencode-retained-claude-unavailable", WidgetClient.claude),
			("snapshot-opencode-retained-opencode-unavailable", WidgetClient.opencode),
		] {
			let current = try coldOpenCodeFixture(name, at: directory)
			let frozen = try coldOpenCodeFixture(name, at: directory, frozenHost: true)
			XCTAssertTrue(frozen.legacy.partial)
			XCTAssertEqual(frozen.legacy.usage.period("codex", "today")?.totals.tokens, 28)
			XCTAssertEqual(frozen.legacy.usage.period(client.rawValue, "7d")?.totals.tokens, 115)
			let dailyExpected: [Int64] = [115, 0]
			var civilTrends = [WidgetClientComparison.Trend]()
			for peer in [WidgetClient.claude, .opencode] {
				let magnitude = try readabilityModel(current.snapshot, kind: .magnitude, client: peer, period: .sevenDays)
				let rhythm = try readabilityModel(current.snapshot, kind: .rhythm, client: peer)
				XCTAssertEqual(magnitude.period?.totals.tokens, 115)
				let daily = magnitude.magnitudeTrend(family: .systemMedium).items
				let calendar = rhythm.rhythmCalendar.items
				XCTAssertEqual(Array(daily.suffix(2).map(\.date)), ["2026-12-07", "2026-12-08"])
				XCTAssertEqual(Array(calendar.suffix(2).map(\.date)), ["2026-12-07", "2026-12-08"])
				XCTAssertEqual(Array(daily.suffix(2).map(\.value.tokens)), dailyExpected)
				XCTAssertEqual(Array(calendar.suffix(2).map(\.value.tokens)), dailyExpected)

				let comparison = try readabilityModel(current.snapshot, kind: .clientComparison, period: .sevenDays)
				let row = try XCTUnwrap(comparison.comparison.rows.first { $0.client == peer.rawValue })
				let trend = try XCTUnwrap(row.usage?.trend)
				civilTrends.append(trend)
				XCTAssertEqual(trend.tokens, [0, 0, 0, 0, 0, 115, 0])
				XCTAssertEqual(trend.lastDay, DesktopTimestamp.date(from: "2026-12-08T00:00:00Z"))
				let nextLocalDay = comparison.entry.at(comparison.now.addingTimeInterval(22 * 60 * 60)).surfaceModel
				XCTAssertEqual(nextLocalDay.comparison, comparison.comparison)
			}
			XCTAssertEqual(civilTrends.first, civilTrends.last)
			let today = try readabilityModel(current.snapshot, kind: .clientComparison).comparison
			if client == .opencode {
				XCTAssertEqual(today.rows.last?.readout, .unavailable(.missingPeriod))
				XCTAssertEqual(today.rows.last?.retainedObservation, "2026-12-08T10:00:00Z")
				let magnitude = try readabilityModel(current.snapshot, kind: .magnitude, client: .opencode, period: .sevenDays)
				XCTAssertEqual(magnitude.retainedUsageObservation, today.rows.last?.retainedObservation)
				XCTAssertEqual(magnitude.usageAge, .current)
				try assertOpenCodeObservationRendered(current.snapshot)
				XCTAssertNil(frozen.legacy.usage.period("opencode", "today"))
			} else {
				XCTAssertEqual(today.rows.first { $0.client == "claude" }?.usage?.tokens, 0)
			}
		}
		let active = try coldOpenCodeFixture("snapshot-opencode-widget-zero-event", at: directory).snapshot
		let usage = try XCTUnwrap(readabilityModel(active, kind: .clientComparison).comparison.rows.last?.usage)
		XCTAssertEqual(usage.tokens, 0)
		XCTAssertFalse(usage.hasNoActivity)
	}

	@MainActor
	private func assertOpenCodeWidgetReconciliation(_ mixed: WidgetDesktopSnapshotV1, geometry: WidgetDesktopSnapshotV1) throws {
		let copies = [
			("en", "Reconcile: 1 unavailable · 1 pending", "OpenCode reconciliation: 1 session exceeds the read budget; 1 session is pending."),
			("zh-Hans", "对账：1 不可用 · 1 待处理", "OpenCode 对账：1 个会话超出读取预算，1 个待处理。"),
		]
		for (language, compact, spoken) in copies {
			try withWidgetLanguage(language) {
				for kind in [AgentDeckWidgetKind.magnitude, .composition] {
					let selected = try readabilityModel(mixed, kind: kind, client: .opencode)
					let all = try readabilityModel(mixed, kind: kind)
					XCTAssertNil(all.usageReconciliation)
					XCTAssertEqual(WidgetReconciliationCopy.accessibility(selected.usageReconciliation), spoken)
					for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
						let capture = WidgetReconciliationRenderCapture()
						let size = WidgetLayoutContract.canvas(family)
						let view = AgentDeckWidgetView(entry: selected.entry, familyOverride: family)
							.frame(width: size.width, height: size.height)
							.onPreferenceChange(WidgetReconciliationPreferenceKey.self) { capture.notes = $0 }
						_ = try renderedViewPNG(view, size: size)
						let footnotes = capture.notes.compactMap { note -> String? in
							guard case let .footnote(text) = note else { return nil }
							return text
						}
						let values = capture.notes.compactMap { note -> String? in
							guard case let .accessibility(descriptor) = note else { return nil }
							return descriptor.value
						}
						if family == .systemLarge {
							XCTAssertEqual(footnotes, [compact], "\(language) \(kind) \(family)")
							XCTAssertTrue(values.isEmpty)
						} else {
							XCTAssertTrue(footnotes.isEmpty, "\(language) \(kind) \(family)")
							XCTAssertEqual(Set(values).count, 1, "\(language) \(kind) \(family): \(values)")
							XCTAssertTrue(try XCTUnwrap(values.first).hasSuffix(spoken))
						}
					}
				}
				try assertMixedCompositionGeometry(geometry, spoken: spoken, language: language)
			}
		}
		XCTAssertNil(WidgetReconciliationCopy.compact(nil))
	}

	private func assertOpenCodeReconciliationCopy() throws {
		let english = try readabilityBundle("en")
		let chinese = try readabilityBundle("zh-Hans")
		let limit = "session_view_limit"
		let cases: [(unavailable: Int64, pending: Int64, reason: String?, compactEN: String, compactZH: String, spokenEN: String, spokenZH: String)] = [
			(2, 1, nil, "Reconcile: 2 unavailable · 1 pending", "对账：2 不可用 · 1 待处理",
			 "OpenCode reconciliation: 2 sessions cannot be reconciled; 1 session is pending.",
			 "OpenCode 对账：2 个会话无法对账，1 个待处理。"),
			(2, 1, limit, "Reconcile: 2 unavailable · 1 pending", "对账：2 不可用 · 1 待处理",
			 "OpenCode reconciliation: 2 sessions cannot be reconciled; 1 session is pending. A session exceeds the read budget.",
			 "OpenCode 对账：2 个会话无法对账，1 个待处理。 有会话超出读取预算。"),
			(2, 0, nil, "Reconcile: 2 unavailable", "对账：2 不可用",
			 "OpenCode reconciliation: 2 sessions cannot be reconciled.", "OpenCode 对账：2 个会话无法对账。"),
			(2, 0, limit, "Reconcile: 2 unavailable", "对账：2 不可用",
			 "OpenCode reconciliation: 2 sessions cannot be reconciled. A session exceeds the read budget.",
			 "OpenCode 对账：2 个会话无法对账。 有会话超出读取预算。"),
			(0, 3, "view_timeout_retry", "Reconcile: 3 pending", "对账：3 待处理",
			 "OpenCode reconciliation: 3 sessions are pending.", "OpenCode 对账：3 个会话待处理。"),
			(1, 0, nil, "Reconcile: 1 unavailable", "对账：1 不可用",
			 "OpenCode reconciliation: 1 session cannot be reconciled.", "OpenCode 对账：1 个会话无法对账。"),
			(1, 0, limit, "Reconcile: 1 unavailable", "对账：1 不可用",
			 "OpenCode reconciliation: 1 session exceeds the read budget.", "OpenCode 对账：1 个会话超出读取预算。"),
		]
		for item in cases {
			let value = DesktopUsageReconciliationV1(state: "unavailable", reason: item.reason, asOf: nil,
				pendingCount: item.pending, unavailableCount: item.unavailable)
			let counts = WidgetReconciliationCounts(value)
			let name = "unavailable \(item.unavailable), pending \(item.pending), reason \(item.reason ?? "none")"
			XCTAssertEqual(WidgetReconciliationCopy.compact(counts, bundle: english), item.compactEN, name)
			XCTAssertEqual(WidgetReconciliationCopy.compact(counts, bundle: chinese), item.compactZH, name)
			XCTAssertEqual(WidgetReconciliationCopy.accessibility(value, bundle: english), item.spokenEN, name)
			XCTAssertEqual(WidgetReconciliationCopy.accessibility(value, bundle: chinese), item.spokenZH, name)
		}
	}

	/// Every full comparison row beside every OpenCode disclosure. The canvas is
	/// the smallest content area, after the system's margins.
	@MainActor
	private func assertComparisonGeometry(at directory: URL) throws {
		let clients = ["codex", "claude", "antigravity", "opencode"]
		let fourUsage = try coldOpenCodeFixture("snapshot-opencode-widget-four-usage", at: directory).snapshot
		let mixed = try coldOpenCodeFixture("snapshot-opencode-widget-mixed-geometry", at: directory).snapshot
		let observed = try coldOpenCodeFixture("snapshot-opencode-widget-observed-geometry", at: directory).snapshot
		let recovery = try coldOpenCodeFixture("snapshot-opencode-widget-recovery-geometry", at: directory).snapshot
		// `spare` is what the rows must leave over beyond their contents and the
		// regular spacing. The default mixed state has 10pt with a 20pt line for
		// the 17pt readings and 6pt with a 21pt line. A 3pt cell gap leaves 2pt
		// or none. The two-line English age note leaves 4pt and 3pt. At the
		// largest size the time takes a line of its own below the client's name.
		let aging: TimeInterval = 20 * 60
		let cases: [(name: String, snapshot: WidgetDesktopSnapshotV1, period: WidgetPeriod, age: TimeInterval,
			hasCounts: Bool, hasObservation: Bool, openCodeUsage: Bool, spare: (regular: CGFloat, largest: CGFloat))] = [
			("four usages", fourUsage, .today, 0, false, false, true, (16, 16)),
			("four usages, 30 days", fourUsage, .thirtyDays, 0, false, false, true, (16, 16)),
			("four usages, aging", fourUsage, .today, aging, false, false, true, (12, 16)),
			("observed", observed, .today, 0, false, true, true, (16, 6)),
			("mixed", mixed, .today, 0, true, false, true, (4, 4)),
			("mixed, aging", mixed, .today, aging, true, false, true, (2, 4)),
			("recovery", recovery, .sevenDays, 0, true, true, true, (4, 4)),
			("recovery without today", recovery, .today, 0, true, true, false, (12, 12)),
		]
		let canvas = WidgetLayoutContract.canvas(.systemExtraLarge)
		let size = CGSize(width: canvas.width - 32, height: canvas.height - 32)
		for (language, compact) in [("en", "Reconcile: 1 unavailable · 1 pending"), ("zh-Hans", "对账：1 不可用 · 1 待处理")] {
			try withWidgetLanguage(language) {
				for item in cases {
					let current = try readabilityModel(item.snapshot, kind: .clientComparison, period: item.period)
					let entry = current.entry.at(current.now.addingTimeInterval(item.age))
					let rows = entry.surfaceModel.comparison.rows
					XCTAssertEqual(rows.map(\.client), clients, item.name)
					XCTAssertEqual(rows.map { $0.usage?.trend != nil }, [true, true, true, item.openCodeUsage], item.name)
					XCTAssertTrue(rows.allSatisfy { $0.usage == nil || ($0.usage?.tokens ?? 0) > 0 }, item.name)
					XCTAssertEqual(rows.last?.reconciliation != nil, item.hasCounts, item.name)
					XCTAssertEqual(rows.last?.retainedObservation != nil, item.hasObservation, item.name)
					for typeSize in [DynamicTypeSize.large, .accessibility5] {
						let context = "\(item.name) \(language) \(typeSize)"
						let capture = try renderComparison(entry, typeSize: typeSize, size: size, name: context)
						XCTAssertEqual(capture.rows.map(\.accessibility.label), ["Codex", "Claude", "Antigravity", "OpenCode"], context)
						XCTAssertEqual(capture.rows.filter { $0.accessibility.value.contains(compact) }.map(\.accessibility.label),
							item.hasCounts ? ["OpenCode"] : [], context)
						let spare = try assertComparisonRows(capture, size: size, context: context)
						XCTAssertGreaterThanOrEqual(spare + 0.5, typeSize == .large ? item.spare.regular : item.spare.largest, context)
						for client in clients where client != "opencode" || item.openCodeUsage {
							try assertComparisonTrend(capture, client: client, hasChart: typeSize == .large, context: context)
						}
						let last = try XCTUnwrap(capture.geometry[.comparisonRow("opencode")]?.frame, context).insetBy(dx: -0.5, dy: -0.5)
						let observation = capture.geometry[.sourceObservation]
						XCTAssertEqual(observation != nil, item.hasObservation, context)
						if let observation {
							XCTAssertTrue(last.contains(observation.frame), context)
							// It starts below the client's name, in the same column.
							let content = try XCTUnwrap(capture.rows.last?.frame, context)
							XCTAssertEqual(observation.frame.minX, content.minX, accuracy: 0.5, context)
							XCTAssertGreaterThanOrEqual(observation.frame.minY, content.minY + 14, context)
						}
						let disclosure = capture.geometry[.comparisonCount]
						XCTAssertEqual(disclosure?.text, item.hasCounts ? compact : nil, context)
						if let disclosure {
							let line = (compact as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 11)])
							XCTAssertTrue(last.contains(disclosure.frame), context)
							XCTAssertGreaterThanOrEqual(disclosure.frame.width + 1, line.width, context)
							XCTAssertLessThanOrEqual(disclosure.frame.height, ceil(line.height) + 1, context)
							if item.openCodeUsage {
								let coverage = try XCTUnwrap(capture.geometry[.comparisonCoverage("opencode")]?.frame, context)
								XCTAssertTrue(coverage.insetBy(dx: -0.5, dy: -0.5).contains(disclosure.frame), context)
								if let observation, typeSize != .large {
									XCTAssertGreaterThanOrEqual(disclosure.frame.minY, observation.frame.maxY - 0.5, context)
								}
							} else if let observation {
								// The time stays below the client's name, beside the two lines.
								XCTAssertLessThan(observation.frame.maxX, disclosure.frame.minX, context)
							}
						}
					}
				}
			}
		}
	}

	@MainActor
	private func renderComparison(
		_ entry: AgentDeckWidgetEntry, typeSize: DynamicTypeSize, size: CGSize, name: String
	) throws -> ClientComparisonRenderCapture {
		let capture = ClientComparisonRenderCapture()
		let view = AgentDeckWidgetView(entry: entry, familyOverride: .systemExtraLarge)
			.environment(\.dynamicTypeSize, typeSize)
			.environment(\.colorScheme, .light)
			.frame(width: size.width, height: size.height)
			.background(Color.white)
			.onPreferenceChange(ClientComparisonRowPreferenceKey.self) { capture.rows = $0 }
			.onPreferenceChange(WidgetUsageGeometryPreferenceKey.self) { capture.geometry = $0 }
		let attachment = XCTAttachment(data: try renderedViewPNG(view, size: size), uniformTypeIdentifier: "public.png")
		attachment.name = "Client comparison · \(name)"
		attachment.lifetime = .keepAlways
		add(attachment)
		return capture
	}

	/// The four rows and the footer stay in the canvas, in order, with the
	/// prototype's 6pt gaps and 6pt row padding. Returns the height left over.
	@MainActor
	private func assertComparisonRows(_ capture: ClientComparisonRenderCapture, size: CGSize, context: String) throws -> CGFloat {
		let rows = try ["codex", "claude", "antigravity", "opencode"].map {
			try XCTUnwrap(capture.geometry[.comparisonRow($0)]?.frame, context)
		}
		let footer = try XCTUnwrap(capture.geometry[.comparisonFooter]?.frame, context)
		assertWidgetBounds(rows + [footer], size: size, context: context)
		for (upper, lower) in zip(rows, rows.dropFirst()) {
			XCTAssertEqual(lower.minY - upper.maxY, 6, accuracy: 0.5, context)
		}
		XCTAssertEqual(capture.rows.count, rows.count, context)
		var spare = footer.minY - (rows.last?.maxY ?? 0)
		for (row, content) in zip(rows, capture.rows.map(\.frame)) {
			XCTAssertGreaterThanOrEqual(content.minY - row.minY, 5.5, context)
			XCTAssertGreaterThanOrEqual(row.maxY - content.maxY, 5.5, context)
			spare += row.height - 12 - content.height
		}
		return spare
	}

	/// A 14pt chart above one line, or that line alone at the largest size. A
	/// second visible line, such as the date range, makes the cell taller.
	@MainActor
	private func assertComparisonTrend(
		_ capture: ClientComparisonRenderCapture, client: String, hasChart: Bool, context: String
	) throws {
		let cell = try XCTUnwrap(capture.geometry[.comparisonTrend(client)], context)
		let chart = capture.geometry[.comparisonTrendChart(client)]?.frame
		XCTAssertEqual(chart != nil, hasChart, context)
		if let chart { XCTAssertEqual(chart.height, 14, accuracy: 0.5, context) }
		XCTAssertLessThanOrEqual(cell.frame.height, (chart == nil ? 0 : 16) + 16, context)
	}

	/// Four models beside no line, and beside the observation line, below the
	/// footer. The count never takes a line of its own.
	@MainActor
	private func assertCompositionGeometry(at directory: URL) throws {
		let medium = WidgetLayoutContract.canvas(.systemMedium)
		let size = CGSize(width: medium.width - 32, height: medium.height - 32)
		let spoken = [
			"en": "OpenCode reconciliation: 1 session exceeds the read budget; 1 session is pending.",
			"zh-Hans": "OpenCode 对账：1 个会话超出读取预算，1 个待处理。",
		]
		let cases: [(name: String, period: WidgetPeriod, hasObservation: Bool, hasCounts: Bool)] = [
			("four-usage", .today, false, false),
			("observed-geometry", .today, true, false),
			("recovery-geometry", .sevenDays, true, true),
		]
		for item in cases {
			let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-\(item.name)", at: directory).snapshot
			for (language, sentence) in spoken {
				try withWidgetLanguage(language) {
					for count in [4, 3, 1] {
						let context = "\(item.name) \(language) \(count) models"
						let short = try shorteningComposition(snapshot, period: item.period, to: count)
						let sample = try renderMediumComposition(short, period: item.period, size: size)
						XCTAssertEqual(sample.models.count, count, context)
						assertSpokenReconciliation(sample, spoken: item.hasCounts ? sentence : nil, context: context)
						XCTAssertEqual(sample.geometry[.sourceObservation] != nil, item.hasObservation, context)
						// Only four models beside a second line need the gaps.
						try assertCompositionRows(sample.models, geometry: sample.geometry, size: size,
							keepsGaps: count < 4 || !item.hasObservation, context: context)
					}
				}
			}
		}
	}

	/// The last row's description ends with the sentence, and no line shows it.
	private func assertSpokenReconciliation(_ sample: MediumComposition, spoken: String?, context: String) {
		XCTAssertNil(sample.geometry[.reconciliationFootnote], context)
		let descriptors = sample.notes.compactMap { note -> WidgetAccessibilityDescriptor? in
			guard case let .accessibility(descriptor) = note else { return nil }
			return descriptor
		}
		XCTAssertEqual(descriptors.count, sample.notes.count, context)
		XCTAssertEqual(Set(descriptors.map(\.label)).count, spoken == nil ? 0 : 1, context)
		if let spoken {
			XCTAssertEqual(descriptors.last?.label, sample.lastLabel, context)
			XCTAssertEqual(descriptors.last?.value.hasSuffix(", \(spoken)"), true, context)
		}
	}

	/// The other states that hold their notes. The contents cannot shrink below
	/// their own height, so an overflow pushes the lines out of the canvas.
	@MainActor
	private func assertUsageCardGeometry(at directory: URL) throws {
		let mixed = try coldOpenCodeFixture("snapshot-opencode-widget-mixed-geometry", at: directory).snapshot
		let observed = try coldOpenCodeFixture("snapshot-opencode-widget-observed-geometry", at: directory).snapshot
		let recovery = try coldOpenCodeFixture("snapshot-opencode-widget-recovery-geometry", at: directory).snapshot
		let cases: [(kind: AgentDeckWidgetKind, family: WidgetFamily, snapshot: WidgetDesktopSnapshotV1, period: WidgetPeriod,
			hasObservation: Bool, hasCounts: Bool)] = [
			(.magnitude, .systemLarge, observed, .today, true, false),
			(.magnitude, .systemLarge, mixed, .today, false, true),
			(.composition, .systemLarge, observed, .today, true, false),
			(.composition, .systemLarge, mixed, .today, false, true),
			(.composition, .systemLarge, recovery, .sevenDays, true, true),
			(.trust, .systemLarge, observed, .today, true, false),
			(.rhythm, .systemLarge, observed, .today, true, false),
			(.magnitude, .systemMedium, mixed, .today, false, true),
			(.composition, .systemMedium, mixed, .today, false, true),
			(.trust, .systemMedium, observed, .today, true, false),
			(.rhythm, .systemMedium, observed, .today, true, false),
			// Today is missing. Medium magnitude still draws the other periods.
			(.magnitude, .systemMedium, recovery, .today, true, true),
			(.magnitude, .systemLarge, recovery, .today, true, true),
			(.composition, .systemMedium, recovery, .today, true, true),
			(.composition, .systemLarge, recovery, .today, true, true),
			(.trust, .systemMedium, recovery, .today, true, false),
		]
		for (language, compact, spoken) in [
			("en", "Reconcile: 1 unavailable · 1 pending", "OpenCode reconciliation: 1 session exceeds the read budget; 1 session is pending."),
			("zh-Hans", "对账：1 不可用 · 1 待处理", "OpenCode 对账：1 个会话超出读取预算，1 个待处理。"),
		] {
			try withWidgetLanguage(language) {
				for item in cases {
					let entry = try readabilityModel(item.snapshot, kind: item.kind, client: .opencode, period: item.period).entry
					let canvas = WidgetLayoutContract.canvas(item.family)
					let size = CGSize(width: canvas.width - 32, height: canvas.height - 32)
					// The largest type size draws the next smaller layout.
					for typeSize in [DynamicTypeSize.large, .accessibility5] {
						let context = "\(item.kind) \(item.family) \(item.period) \(language) \(typeSize)"
						let capture = WidgetReconciliationRenderCapture()
						let view = AgentDeckWidgetView(entry: entry, familyOverride: item.family)
							.environment(\.dynamicTypeSize, typeSize)
							.frame(width: size.width, height: size.height)
							.onPreferenceChange(WidgetReconciliationPreferenceKey.self) { capture.notes = $0 }
							.onPreferenceChange(WidgetUsageGeometryPreferenceKey.self) { capture.geometry = $0 }
							.onPreferenceChange(WidgetSpokenPreferenceKey.self) { capture.spoken = $0 }
						_ = try renderedViewPNG(view, size: size)
						let showsCount = item.hasCounts && item.family == .systemLarge && typeSize == .large
						let drawsMedium = item.family == (typeSize == .large ? .systemMedium : .systemLarge)
						let showsObservation = item.hasObservation
							&& (item.family == .systemLarge && typeSize == .large || item.kind == .composition && drawsMedium)
						let footer = try XCTUnwrap(capture.geometry[.usageFooter]?.frame, context)
						let observation = capture.geometry[.sourceObservation]
						let footnote = capture.geometry[.reconciliationFootnote]
						XCTAssertEqual(observation != nil, showsObservation, context)
						XCTAssertEqual(footnote?.text, showsCount ? compact : nil, context)
						let source = try XCTUnwrap(WidgetSourceObservationText.retained("2026-12-08T10:00:00Z", now: entry.presentationDate))
						XCTAssertEqual(capture.spoken[.footer]?.value.hasSuffix(source), item.hasObservation && !showsObservation, context)
						assertWidgetBounds([footer] + [observation?.frame, footnote?.frame].compactMap { $0 }, size: size, context: context)
						let values = capture.notes.compactMap { note -> String? in
							guard case let .accessibility(descriptor) = note else { return nil }
							return descriptor.value
						}
						XCTAssertEqual(Set(values).count, item.hasCounts && !showsCount ? 1 : 0, "\(context): \(values)")
						XCTAssertTrue(values.allSatisfy { $0.hasSuffix(spoken) }, context)
					}
				}
			}
		}
	}

	/// Every card on the canvas the system leaves inside its margins, at the
	/// default type size. No card needs more height than it has, and a small one
	/// cuts none of its lines.
	@MainActor
	func testUsageCardsFitTheirCanvasAtDefaultType() throws {
		let directory = temporaryAppGroup()
		let complete = try widgetFixture("snapshot-complete")
		var samples: [(name: String, client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, period: WidgetPeriod, hasObservation: Bool)] = [
			("complete", .codex, complete, .today, false),
			("complete", .claude, complete, .today, false),
			("complete", .all, complete, .thirtyDays, false),
		]
		for (name, period, hasObservation) in [
			("four-usage", WidgetPeriod.today, false), ("mixed-geometry", .today, false),
			("observed-geometry", .today, true), ("recovery-geometry", .sevenDays, true),
		] {
			let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-\(name)", at: directory).snapshot
			samples.append((name, .opencode, snapshot, period, hasObservation))
		}
		let kinds: [AgentDeckWidgetKind] = [.magnitude, .composition, .trust, .rhythm]
		// Every tier of the small footer. The larger footers only turn old.
		let ages: [(seconds: TimeInterval, smallOnly: Bool)] = [(0, false), (5 * 60, true), (59 * 60, true), (23 * 60 * 60, false)]
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for sample in samples {
					// A kept observation means a source that was not read.
					for isPartial in sample.hasObservation ? [true] : [false, true] {
						let snapshot = try settingPartial(isPartial, in: sample.snapshot)
						// Trust reads today, which the last fixture does not have.
						for kind in kinds where kind != .trust || sample.name != "recovery-geometry" {
							let current = try readabilityModel(snapshot, kind: kind, client: sample.client, period: sample.period).entry
							for age in ages {
								let entry = current.at(current.date.addingTimeInterval(age.seconds))
								for family in age.smallOnly ? [WidgetFamily.systemSmall] : [.systemSmall, .systemMedium, .systemLarge] {
									let context = "\(sample.client) \(sample.name) \(kind) \(family) partial=\(isPartial) \(Int(age.seconds))s \(language)"
									let size = contentSize(family)
									let reading = cardReading(entry, family: family)
									try assertSpokenLines(reading, entry: entry, family: family, language: language,
										hasObservation: sample.hasObservation, context: context)
									try assertCardFits(reading, kind: kind, family: family, size: size, context: context)
									if family == .systemSmall {
										try assertSmallFooter(reading, entry: entry, isPartial: isPartial, language: language, context: context)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	/// A period without tokens says so in the body and hides the chart that
	/// would have nothing to draw. Calls without tokens are not "No activity".
	/// The footer leaves the line out and only speaks it.
	@MainActor
	func testIdleUsageCardsStateItOnceAndHideEmptyCharts() throws {
		let directory = temporaryAppGroup()
		typealias Pair = SmallMagnitudeCase.Pair
		let idle: Pair = ("No activity", "无活动")
		let called: Pair = ("Calls, no tokens", "有调用，无 Token")
		let samples: [(client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, title: Pair, other: Pair)] = [
			(.opencode, try coldOpenCodeFixture("snapshot-opencode-zero", at: directory).snapshot, idle, called),
			(.claude, try coldOpenCodeFixture("snapshot-opencode-widget-usage-states", at: directory).snapshot, called, idle),
		]
		// Recognition may read a fullwidth comma as a halfwidth one.
		func letters(_ text: String) -> String { text.filter(\.isLetter) }
		for (language, recognition) in [("en", "en-US"), ("zh-Hans", "zh-Hans")] {
			try withWidgetLanguage(language) {
				for sample in samples {
					let title = language == "en" ? sample.title.en : sample.title.zh
					let other = language == "en" ? sample.other.en : sample.other.zh
					for kind in [AgentDeckWidgetKind.magnitude, .composition, .rhythm] {
						let model = try readabilityModel(sample.snapshot, kind: kind, client: sample.client)
						for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
							let context = "\(sample.client) \(kind) \(family) \(language)"
							let reading = cardReading(model.entry, family: family)
							try assertCardFits(reading, kind: kind, family: family, size: contentSize(family),
								hasChart: false, hasModels: false, context: context)
							XCTAssertNil(reading.geometry[.hourGrid], "\(context): an empty grid says nothing")
							let footer = try XCTUnwrap(reading.spoken[.footer]?.value, context)
							XCTAssertTrue(footer.contains(title), "\(context): \(footer)")
							XCTAssertFalse(footer.contains(other), "\(context): \(footer)")
							let lines = try ocrLines(entry: model.entry, family: family, recognitionLanguages: [recognition]).map(letters)
							XCTAssertEqual(lines.filter { $0.contains(letters(title)) }.count, 1, "\(context): \(lines)")
							XCTAssertFalse(lines.contains { $0.contains(letters(other)) }, "\(context): \(lines)")
						}
						if kind == .rhythm {
							XCTAssertTrue(WidgetAccessibility.calendar(model.rhythmCalendar).value.hasSuffix(title), "\(sample.client) \(language)")
						}
					}
					let comparison = try readabilityModel(sample.snapshot, kind: .clientComparison).comparison
					let usage = try XCTUnwrap(comparison.rows.first { $0.client == sample.client.rawValue }?.usage)
					XCTAssertEqual(ClientComparisonText.trend(usage, period: .today).summary, title, "\(sample.client) \(language)")
				}
			}
		}
	}

	/// The three ways a card has no usage of its client, each as Go publishes it:
	/// an older host leaves the client out, no usage was read at all, and the
	/// client has none. Every card says so in the words of the comparison.
	@MainActor
	func testCardsWithoutUsageSayWhyInTheComparisonWording() throws {
		typealias Pair = SmallMagnitudeCase.Pair
		let client: Pair = ("Usage unavailable for this client", "该端用量数据不可用")
		let all: Pair = ("Data unavailable", "数据不可用")
		let notRead: Pair = ("Data not read", "数据未读到")
		let noPeriods: Pair = ("Usage periods unavailable", "用量时段不可用")
		let unread = try widgetFixture("snapshot-partial")
		let sparse = try coldOpenCodeFixture("snapshot-opencode-missing", at: temporaryAppGroup()).snapshot
		let absent: Pair = ("Snapshot has no entry for this client", "快照缺少该客户端")
		let states: [(name: String, snapshot: WidgetDesktopSnapshotV1, client: WidgetClient,
			why: WidgetClientComparison.Unavailability, title: Pair, reason: Pair)] = [
			("missing client", try widgetFixture("snapshot-complete"), .opencode, .missingClient, client, absent),
			("unread", unread, .all, .usageUnavailable, all, notRead),
			("unread client", unread, .claude, .usageUnavailable, client, notRead),
			("no data", sparse, .claude, .periodsUnavailable, client, noPeriods),
			("no data, OpenCode", sparse, .opencode, .periodsUnavailable, client, noPeriods),
		]
		for (language, recognition) in [("en", "en-US"), ("zh-Hans", "zh-Hans")] {
			let english = language == "en"
			try withWidgetLanguage(language) {
				for state in states {
					let title = english ? state.title.en : state.title.zh
					let reason = english ? state.reason.en : state.reason.zh
					for kind in [AgentDeckWidgetKind.magnitude, .composition, .trust, .rhythm] {
						let entry = try readabilityModel(state.snapshot, kind: kind, client: state.client).entry
						for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
							let context = "\(state.name) \(kind) \(family) \(language)"
							XCTAssertEqual(entry.surfaceModel.usageUnavailability(family: family), state.why, context)
							let reading = cardReading(entry, family: family)
							XCTAssertEqual(reading.spoken[.unavailableUsage], WidgetAccessibilityDescriptor(label: title, value: reason), context)
							try assertCardFits(reading, kind: kind, family: family, size: contentSize(family),
								hasChart: false, hasModels: false, context: context)
							if family == .systemSmall {
								try assertSmallFooter(reading, entry: entry, isPartial: state.snapshot.partial, language: language, context: context)
							}
							// The body is the same for the four kinds.
							guard kind == .magnitude else { continue }
							// A small card wraps the sentences.
							let text = try ocrLines(entry: entry, family: family, recognitionLanguages: [recognition]).joined(separator: " ")
							for word in "\(title) \(reason)".split(separator: " ") {
								XCTAssertTrue(text.contains(word), "\(context): \(text)")
							}
							XCTAssertFalse(text.contains(english ? "No spend" : "暂无支出"), "\(context): \(text)")
						}
					}
					guard state.client != .all else { continue }
					let comparison = try readabilityModel(state.snapshot, kind: .clientComparison).comparison
					let row = try XCTUnwrap(comparison.rows.first { $0.client == state.client.rawValue })
					XCTAssertEqual(row.readout, .unavailable(state.why), state.name)
					XCTAssertEqual(ClientComparisonText.reason(state.why), reason, "\(state.name) \(language)")
				}
			}
		}
	}

	/// The age and the gaps belong to the snapshot, so a card without usage of
	/// its client keeps both in its footer. A failed load has neither.
	func testCardsWithoutUsageKeepTheSnapshotQualifiers() throws {
		let directory = temporaryAppGroup()
		let sixHoursOn: TimeInterval = 6 * 60 * 60 + 1
		let samples: [(snapshot: WidgetDesktopSnapshotV1, client: WidgetClient, gaps: [WidgetQualifier])] = [
			// An older host knows no OpenCode. A failed read has no usage at all.
			(try widgetFixture("snapshot-complete"), .opencode, []),
			(try widgetFixture("snapshot-partial"), .all, [.partial]),
			(try coldOpenCodeFixture("snapshot-opencode-missing", at: directory).snapshot, .opencode, [.partial]),
		]
		for (snapshot, client, gaps) in samples {
			for kind in [AgentDeckWidgetKind.magnitude, .composition, .trust, .rhythm] {
				let entry = try readabilityModel(snapshot, kind: kind, client: client).entry
				XCTAssertNotNil(entry.surfaceModel.usageUnavailability(family: .systemSmall), "\(kind) \(client)")
				XCTAssertEqual(entry.surfaceModel.qualifiers, gaps, "\(kind) \(client)")
				XCTAssertEqual(entry.at(entry.date.addingTimeInterval(sixHoursOn)).surfaceModel.qualifiers, gaps + [.old], "\(kind) \(client)")
			}
		}
		let failed = AgentDeckWidgetEntry(date: Date(timeIntervalSince1970: 0), outcome: .failed(.missing), kind: .magnitude, client: .all, period: .today)
		XCTAssertEqual(failed.surfaceModel.qualifiers, [])
		XCTAssertNil(failed.surfaceModel.usageUnavailability(family: .systemSmall))
		let placeholder = AgentDeckWidgetEntry(date: Date(timeIntervalSince1970: 0), outcome: .placeholder, kind: .magnitude, client: .all, period: .today)
		XCTAssertNil(placeholder.surfaceModel.usageUnavailability(family: .systemSmall))
	}

	/// Part of the OpenCode history is back, and today has no item yet. A card
	/// that reads today says so. Magnitude with several periods draws the others.
	@MainActor
	func testCardsWithoutTheirPeriodSaySoAndKeepTheOthers() throws {
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-recovery-geometry", at: temporaryAppGroup()).snapshot
		XCTAssertTrue(snapshot.partial)
		let cards: [(kind: AgentDeckWidgetKind, family: WidgetFamily)] = [
			(.magnitude, .systemSmall), (.magnitude, .systemLarge),
			(.composition, .systemSmall), (.composition, .systemMedium), (.composition, .systemLarge),
		]
		for (language, title, reason, sentence) in [
			("en", "Usage unavailable for this client", "No entry for this period",
				"OpenCode reconciliation: 1 session exceeds the read budget; 1 session is pending."),
			("zh-Hans", "该端用量数据不可用", "所选时段没有数据项", "OpenCode 对账：1 个会话超出读取预算，1 个待处理。"),
		] {
			let english = language == "en"
			try withWidgetLanguage(language) {
				for card in cards {
					let context = "\(card.kind) \(card.family) \(language)"
					let entry = try readabilityModel(snapshot, kind: card.kind, client: .opencode).entry
					XCTAssertEqual(entry.surfaceModel.usageUnavailability(family: card.family), .missingPeriod, context)
					XCTAssertEqual(entry.surfaceModel.qualifiers(family: card.family), [.partial], context)
					let reading = cardReading(entry, family: card.family)
					// Large draws the count below its footer instead.
					let value = card.family == .systemLarge ? reason : "\(reason), \(sentence)"
					XCTAssertEqual(reading.spoken[.unavailableUsage], WidgetAccessibilityDescriptor(label: title, value: value), context)
					XCTAssertEqual(reading.geometry[.reconciliationFootnote] != nil, card.family == .systemLarge, context)
					try assertCardFits(reading, kind: card.kind, family: card.family, size: contentSize(card.family),
						hasChart: false, hasModels: false, context: context)
				}

				let missing = WidgetAccessibilityDescriptor(label: english ? "Today" : "今日", value: english ? "Data unavailable" : "数据不可用")
				let tokens = "—, 230 \(english ? "Tokens" : "Token")"
				let medium = try readabilityModel(snapshot, kind: .magnitude, client: .opencode)
				XCTAssertNil(medium.usageUnavailability(family: .systemMedium))
				// The status speaks of 30 days, which are there.
				XCTAssertEqual(medium.qualifiers(family: .systemMedium), [.partial, .noEstimate])
				let mediumReading = cardReading(medium.entry, family: .systemMedium)
				XCTAssertEqual(mediumReading.spoken[.period(.today)], missing, language)
				XCTAssertEqual(mediumReading.spoken[.period(.sevenDays)]?.value, tokens, language)
				XCTAssertEqual(mediumReading.spoken[.period(.thirtyDays)]?.value, "\(tokens), \(sentence)", language)
				try assertCardFits(mediumReading, kind: .magnitude, family: .systemMedium, size: contentSize(.systemMedium), context: language)

				let week = try readabilityModel(snapshot, kind: .magnitude, client: .opencode, period: .sevenDays)
				XCTAssertNil(week.usageUnavailability(family: .systemLarge))
				let large = cardReading(week.entry, family: .systemLarge)
				XCTAssertEqual(large.spoken[.period(.today)], missing, language)
				XCTAssertEqual(large.spoken[.period(.sevenDays)]?.value, "—", language)
				XCTAssertNil(large.spoken[.period(.thirtyDays)], language)
			}
		}
	}

	/// While the history is imported for the first time Go publishes today alone.
	/// The longer periods and the rhythm read as missing, not as empty.
	@MainActor
	func testFirstImportReadsTodayAndSaysWhatIsMissing() throws {
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-first-import", at: temporaryAppGroup()).snapshot
		XCTAssertTrue(snapshot.partial)
		// Antigravity was last used three days before, so it has nothing at all.
		let clients: [WidgetClient] = [.all, .codex, .claude, .antigravity, .opencode]
		let cards: [(kind: AgentDeckWidgetKind, period: WidgetPeriod, families: [WidgetFamily])] = [
			(.rhythm, .today, [.systemSmall, .systemMedium, .systemLarge]),
			(.composition, .sevenDays, [.systemSmall, .systemMedium, .systemLarge]),
			(.magnitude, .thirtyDays, [.systemSmall, .systemLarge]),
		]
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			let missing = english ? "Data unavailable" : "数据不可用"
			let noPeriod = english ? "No entry for this period" : "所选时段没有数据项"
			let noPeriods = english ? "Usage periods unavailable" : "用量时段不可用"
			try withWidgetLanguage(language) {
				for client in clients {
					let title = client == .all ? missing : english ? "Usage unavailable for this client" : "该端用量数据不可用"
					let isUnused = client == .antigravity
					let expected = WidgetAccessibilityDescriptor(label: title, value: isUnused ? noPeriods : noPeriod)
					for card in cards {
						let entry = try readabilityModel(snapshot, kind: card.kind, client: client, period: card.period).entry
						for family in card.families {
							let context = "\(client) \(card.kind) \(family) \(language)"
							XCTAssertEqual(entry.surfaceModel.usageUnavailability(family: family),
								isUnused ? .periodsUnavailable : .missingPeriod, context)
							let reading = cardReading(entry, family: family)
							XCTAssertEqual(reading.spoken[.unavailableUsage], expected, context)
							XCTAssertNil(reading.geometry[.heatLegend], context)
							try assertCardFits(reading, kind: card.kind, family: family, size: contentSize(family),
								hasChart: false, hasModels: false, context: context)
							if family == .systemSmall {
								try assertSmallFooter(reading, entry: entry, isPartial: true, language: language, context: context)
							}
						}
					}
				}

				for kind in [AgentDeckWidgetKind.magnitude, .composition, .trust] {
					XCTAssertNil(try readabilityModel(snapshot, kind: kind, client: .claude).usageUnavailability(family: .systemSmall), "\(kind)")
				}
				let today = try readabilityModel(snapshot, kind: .magnitude, client: .claude)
				XCTAssertNil(today.usageUnavailability(family: .systemMedium))
				XCTAssertEqual(today.qualifiers(family: .systemMedium), [.partial])
				let columns = cardReading(today.entry, family: .systemMedium).spoken
				XCTAssertEqual(columns[.period(.today)]?.value, "—, 100 \(english ? "Tokens" : "Token")", language)
				XCTAssertEqual(columns[.period(.sevenDays)]?.value, missing, language)
				XCTAssertEqual(columns[.period(.thirtyDays)]?.value, missing, language)
			}
		}
		let comparison = try readabilityModel(snapshot, kind: .clientComparison, period: .thirtyDays).comparison
		XCTAssertEqual(comparison.rows.map(\.readout), [
			.unavailable(.missingPeriod), .unavailable(.missingPeriod), .unavailable(.periodsUnavailable), .unavailable(.missingPeriod),
		])
	}

	/// While the history is imported for the first time only today is published.
	/// One day is no trend, so magnitude draws neither a chart nor its dates.
	@MainActor
	func testMagnitudeDrawsNoTrendOfASingleDay() throws {
		let directory = temporaryAppGroup()
		let single = try coldOpenCodeFixture("snapshot-opencode-widget-first-import", at: directory).snapshot
		let whole = try coldOpenCodeFixture("snapshot-opencode-widget-four-usage", at: directory).snapshot
		for (language, recognition) in [("en", "en-US"), ("zh-Hans", "zh-Hans")] {
			try withWidgetLanguage(language) {
				for client in [WidgetClient.all, .codex, .claude, .opencode] {
					let model = try readabilityModel(single, kind: .magnitude, client: client)
					let charted = try readabilityModel(whole, kind: .magnitude, client: client)
					for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
						let context = "\(client) \(family) \(language)"
						XCTAssertEqual(model.magnitudeTrend(family: family).items.count, 1, context)
						try assertCardFits(cardReading(model.entry, family: family), kind: .magnitude, family: family,
							size: contentSize(family), hasChart: false, context: context)
						XCTAssertNotNil(cardReading(charted.entry, family: family).geometry[.usageTrendChart], context)
					}
				}
				let model = try readabilityModel(single, kind: .magnitude)
				let day = WidgetFormat.date(try XCTUnwrap(model.scope?.daily.items.first).date)
				let lines = try ocrLines(entry: model.entry, family: .systemMedium, recognitionLanguages: [recognition])
				XCTAssertFalse(lines.contains { $0.contains(day) }, "\(language): \(lines)")
			}
		}
	}

	/// A day without a single call says so in every size of the trust card. Calls
	/// without tokens still have their tiers to read.
	@MainActor
	func testTrustWithoutACallTodaySaysNoActivityInEverySize() throws {
		let directory = temporaryAppGroup()
		let called = try coldOpenCodeFixture("snapshot-opencode-widget-usage-states", at: directory).snapshot
		let samples: [(client: WidgetClient, snapshot: WidgetDesktopSnapshotV1)] = [
			(.opencode, try coldOpenCodeFixture("snapshot-opencode-zero", at: directory).snapshot),
			(.claude, try coldOpenCodeFixture("snapshot-opencode-retained-claude-unavailable", at: directory).snapshot),
		]
		for (language, recognition, title, unknown, unattributed) in [
			("en", "en-US", "No activity", "Nothing to price", "No attribution data"),
			("zh-Hans", "zh-Hans", "无活动", "无需计价的调用", "暂无归因数据"),
		] {
			try withWidgetLanguage(language) {
				for sample in samples {
					let model = try readabilityModel(sample.snapshot, kind: .trust, client: sample.client)
					XCTAssertFalse(model.trustTiers.isEmpty, "\(sample.client): Go publishes tiers of zero")
					for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
						let context = "\(sample.client) \(family) \(language)"
						let reading = cardReading(model.entry, family: family)
						try assertCardFits(reading, kind: .trust, family: family, size: contentSize(family), context: context)
						XCTAssertNil(reading.spoken[.trustSummary], context)
						if family == .systemMedium { XCTAssertEqual(reading.spoken[.pricingCoverage]?.value, unknown, context) }
						let footer = try XCTUnwrap(reading.spoken[.footer]?.value, context)
						XCTAssertTrue(footer.contains(title), "\(context): \(footer)")
						let lines = try ocrLines(entry: model.entry, family: family, recognitionLanguages: [recognition])
						XCTAssertEqual(lines.filter { $0.contains(title) }.count, 1, "\(context): \(lines)")
						XCTAssertFalse(lines.contains { $0.contains("$") || $0.contains(unattributed) }, "\(context): \(lines)")
					}
				}
				let model = try readabilityModel(called, kind: .trust, client: .claude)
				XCTAssertNil(model.trustNoticeKey)
				XCTAssertNotNil(cardReading(model.entry, family: .systemSmall).spoken[.trustSummary], language)
			}
		}
	}

	/// Part of the OpenCode history is back, and today has no attribution yet.
	/// Every size of the trust card says the same, and none calls it a day
	/// without activity. Medium and large keep the coverage line.
	@MainActor
	func testTrustWithoutAttributionTodayReadsTheSameInEverySize() throws {
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-recovery-geometry", at: temporaryAppGroup()).snapshot
		let model = try readabilityModel(snapshot, kind: .trust, client: .opencode)
		XCTAssertNil(model.usageUnavailability(family: .systemSmall))
		XCTAssertEqual(model.trustTiers, [])
		for (language, recognition, title, unknown, idle) in [
			("en", "en-US", "No attribution data", "Pricing unavailable", "No activity"),
			("zh-Hans", "zh-Hans", "暂无归因数据", "计价不可用", "无活动"),
		] {
			try withWidgetLanguage(language) {
				for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
					let context = "\(family) \(language)"
					let reading = cardReading(model.entry, family: family)
					try assertCardFits(reading, kind: .trust, family: family, size: contentSize(family), context: context)
					let footer = try XCTUnwrap(reading.spoken[.footer]?.value, context)
					XCTAssertFalse(footer.contains(idle), "\(context): \(footer)")
					if family == .systemMedium { XCTAssertEqual(reading.spoken[.pricingCoverage]?.value, unknown, context) }
					let lines = try ocrLines(entry: model.entry, family: family, recognitionLanguages: [recognition])
					XCTAssertEqual(lines.filter { $0.contains(title) }.count, 1, "\(context): \(lines)")
				}
			}
		}
	}

	/// Coverage reads 100% only when every call has a price, as in the menu bar.
	/// The track keeps the real ratio.
	func testCoverageStaysBelowOneHundredWhileACallHasNoPrice() throws {
		for (priced, unpriced, text) in [
			(4_999, 1, "99.9%"), (9_994, 6, "99.9%"), (2, 1, "66.7%"), (0, 3, "0%"), (5_000, 0, "100%"), (0, 0, "—"),
		] as [(Int64, Int64, String)] {
			let share = WidgetShare(priced: priced, unpriced: unpriced)
			XCTAssertEqual(share.text, text, "\(priced) \(unpriced)")
			XCTAssertEqual(share.percent, WidgetShare(part: priced, total: priced + unpriced).percent, "\(priced) \(unpriced)")
		}
		XCTAssertTrue(WidgetShare(priced: 1, unpriced: 99_999).roundsToZero)

		// Codex made 5,000 calls today and one of them has no price.
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-price-states", at: temporaryAppGroup()).snapshot
		let trust = try readabilityModel(snapshot, kind: .trust, client: .codex)
		XCTAssertEqual(trust.period?.totals.events, 5_000)
		let coverage = try XCTUnwrap(trust.trustCoverage(family: .systemMedium))
		XCTAssertEqual(coverage.share.text, "99.9%")
		XCTAssertEqual(coverage.share.fraction ?? 0, 0.9998, accuracy: 0.000001)
		XCTAssertTrue(WidgetAccessibility.pricingCoverage(coverage).value.hasPrefix("99.9%"))
		let comparison = try readabilityModel(snapshot, kind: .clientComparison).comparison
		let usage = try XCTUnwrap(comparison.rows.first { $0.client == "codex" }?.usage)
		XCTAssertEqual(ClientComparisonText.coverage(usage.coverage).share.text, "99.9%")
	}

	/// The chart of a free model's days lies flat, and its description names the
	/// amount.
	func testFlatMagnitudeTrendSpeaksWhatTheCardShows() throws {
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-trust-states", at: temporaryAppGroup()).snapshot
		let trend = try readabilityModel(snapshot, kind: .magnitude, client: .antigravity).magnitudeTrend(family: .systemSmall)
		XCTAssertTrue(trend.isDrawn)
		XCTAssertNil(trend.peakIndex)
		for (language, steady) in [("en", "Trend: Steady"), ("zh-Hans", "趋势: 持平")] {
			let spoken = WidgetAccessibility.trend(trend, bundle: try readabilityBundle(language)).value
			XCTAssertTrue(spoken.hasSuffix(", $0.00, \(steady)"), "\(language): \(spoken)")
		}
	}

	/// A card draws its trend when one of the days it shows has tokens, whatever
	/// the period around them holds. OpenCode made a call without tokens or a
	/// price, and in the other fixture two clients were last used 25 days ago.
	@MainActor
	func testMagnitudeDrawsNoTrendOfDaysWithoutTokens() throws {
		typealias Pair = SmallMagnitudeCase.Pair
		let directory = temporaryAppGroup()
		let called = try coldOpenCodeFixture("snapshot-opencode-widget-zero-event", at: directory).snapshot
		let quiet = try coldOpenCodeFixture("snapshot-opencode-widget-quiet-days", at: directory).snapshot
		let unpriced: Pair = ("No estimate", "无估价")
		let partial: Pair = ("Cost incomplete", "成本不完整")
		let charted: Set<WidgetFamily> = [.systemSmall, .systemMedium, .systemLarge]
		let samples: [(name: String, client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, tokens: Int64, volume: String,
			status: Pair?, drawn: Set<WidgetFamily>)] = [
			("calls", .opencode, called, 0, "0", unpriced, []),
			("unpriced month", .opencode, quiet, 230, "230", unpriced, [.systemLarge]),
			("partly priced month", .codex, quiet, 1_020_000, "1.0M", partial, [.systemLarge]),
			("recent days", .claude, quiet, 25_625_000, "25.6M", nil, charted),
		]
		for (language, recognition) in [("en", "en-US"), ("zh-Hans", "zh-Hans")] {
			let english = language == "en"
			try withWidgetLanguage(language) {
				for sample in samples {
					let model = try readabilityModel(sample.snapshot, kind: .magnitude, client: sample.client, period: .thirtyDays)
					XCTAssertEqual(model.period?.totals.tokens, sample.tokens, sample.name)
					for family in [WidgetFamily.systemSmall, .systemMedium, .systemLarge] {
						let context = "\(sample.name) \(family) \(language)"
						let reading = cardReading(model.entry, family: family)
						try assertCardFits(reading, kind: .magnitude, family: family, size: contentSize(family),
							hasChart: sample.drawn.contains(family), context: context)
						if family == .systemSmall {
							XCTAssertEqual(reading.geometry[.smallText(.volume)]?.text, "\(sample.volume) · \(english ? "All usage" : "全部消耗")", context)
						}
						guard family == .systemMedium else { continue }
						// The dates leave with the bars, and the qualifier stays.
						let lines = try ocrLines(entry: model.entry, family: family, recognitionLanguages: [recognition])
							.map { $0.filter { !$0.isWhitespace } }
						if !sample.drawn.contains(family) {
							let first = WidgetFormat.date(try XCTUnwrap(model.trendItems(family: family).first).date).filter { !$0.isWhitespace }
							XCTAssertFalse(lines.contains { $0.contains(first) }, "\(context): \(lines)")
						}
						if let status = sample.status.map({ english ? $0.en : $0.zh }) {
							XCTAssertEqual(lines.filter { $0.contains(status.filter { !$0.isWhitespace }) }.count, 1, "\(context): \(lines)")
							XCTAssertEqual(reading.spoken[.footer]?.value, status, context)
						}
					}
				}
			}
		}
	}

	/// Go names the first day as the peak of a period without tokens, and a cache
	/// share of 0%. A large card says neither.
	@MainActor
	func testLargeMagnitudeStatesNoPeakDayOrCacheShareWithoutTokens() throws {
		let directory = temporaryAppGroup()
		func published(_ name: String) throws -> WidgetDesktopSnapshotV1 {
			try coldOpenCodeFixture("snapshot-opencode-\(name)", at: directory).snapshot
		}
		let samples: [(name: String, client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, peakDay: String,
			average: String, peak: String, cache: String)] = [
			("unpriced calls", .opencode, try published("widget-zero-event"), "2026-11-09", "—", "—", "—"),
			("priced calls", .claude, try published("widget-usage-states"), "2026-11-09", "$0.00", "$0.00", "—"),
			("idle", .opencode, try published("zero"), "2026-11-09", "$0.00", "$0.00", "—"),
			("tokens", .codex, try published("widget-quiet-days"), "2026-11-13", "≈$0.04", "≈$1.25", "0%"),
		]
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for sample in samples {
					let model = try readabilityModel(sample.snapshot, kind: .magnitude, client: sample.client, period: .thirtyDays)
					let period = try XCTUnwrap(model.period, sample.name)
					XCTAssertEqual(period.cacheHitShare, "0.00", sample.name)
					XCTAssertEqual(period.peak.date, sample.peakDay, sample.name)
					let peak = period.totals.tokens == 0 ? sample.peak : "\(WidgetFormat.date(sample.peakDay)), \(sample.peak)"
					let spoken = cardReading(model.entry, family: .systemLarge).spoken
					for (key, value) in [("Average per day", sample.average), ("Peak", peak), ("Cache hit", sample.cache)] {
						let label = WidgetCopy.text(key)
						XCTAssertEqual(spoken[.stat(label)], WidgetAccessibilityDescriptor(label: label, value: value), "\(sample.name) \(key) \(language)")
					}
				}
			}
		}
	}

	private var usageKinds: [AppGroupWidgetKind] { AppGroupWidgetKind.allCases.filter { $0 != .quota } }

	private func affectedKinds(
		from old: AppGroupDesktopSnapshotV1, to new: AppGroupDesktopSnapshotV1
	) throws -> Set<AppGroupWidgetKind> {
		let time = try XCTUnwrap(DesktopTimestamp.date(from: old.generatedAt))
		return try WidgetSemanticProjection(snapshot: new).affectedKinds(comparedTo: WidgetSemanticProjection(snapshot: old), at: time)
	}

	private func usageEntry(
		_ published: AppGroupDesktopSnapshotV1, kind: AgentDeckWidgetKind, client: WidgetClient, period: WidgetPeriod
	) throws -> AgentDeckWidgetEntry {
		let snapshot = try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONEncoder().encode(published))
		return try readabilityModel(snapshot, kind: kind, client: client, period: period).entry
	}

	/// The cards of a kind draw and speak the same from both publications, at
	/// every size and period.
	@MainActor
	private func assertSameCards(
		_ kind: AppGroupWidgetKind, from old: AppGroupDesktopSnapshotV1, to new: AppGroupDesktopSnapshotV1,
		client: WidgetClient, context: String
	) throws {
		let kind = try XCTUnwrap(AgentDeckWidgetKind(rawValue: kind.rawValue))
		let periods = kind == .trust || kind == .rhythm ? [WidgetPeriod.today] : WidgetPeriod.allCases
		for period in periods {
			let before = try usageEntry(old, kind: kind, client: client, period: period)
			let after = try usageEntry(new, kind: kind, client: client, period: period)
			for family in WidgetLayoutContract.supportedFamilies(kind) {
				let context = "\(context): \(client) \(kind) \(period) \(family)"
				let reading = cardReading(before, family: family)
				let changed = cardReading(after, family: family)
				XCTAssertFalse(reading.descriptors.isEmpty, context)
				XCTAssertEqual(changed.descriptors, reading.descriptors, context)
				XCTAssertEqual(changed.geometry, reading.geometry, context)
				XCTAssertEqual(changed.rows, reading.rows, context)
				func bitmap(_ entry: AgentDeckWidgetEntry) throws -> Data {
					try renderedViewPNG(AgentDeckWidgetView(entry: entry, familyOverride: family, reduceMotionOverride: true), size: contentSize(family))
				}
				// Two renderings of one view can differ in a pixel.
				var isSame = false
				for _ in 0 ..< 3 where !isSame { isSame = try bitmap(before) == bitmap(after) }
				XCTAssertTrue(isSame, context)
			}
		}
	}

	/// Go's snapshots before and after a scan found calls without tokens on
	/// earlier days. Rhythm reloads and says so; what the host leaves alone stays.
	@MainActor
	func testLateCallsWithoutTokensChangeOnlyTheCardsTheHostReloads() throws {
		let directory = temporaryAppGroup()
		func published(_ name: String) throws -> AppGroupDesktopSnapshotV1 {
			try AppGroupDesktopSnapshotV1(envelope: coldOpenCodeFixture("snapshot-opencode-\(name)", at: directory).envelope)
		}
		let idle = try published("zero")
		let quarter = try published("widget-late-call-quarter")
		let month = try published("widget-late-call-month")
		for (name, old, new, sizes) in [
			("45 days ago", idle, quarter, [.systemLarge]),
			("10 days ago", quarter, month, [.systemSmall, .systemMedium, .systemLarge]),
		] as [(String, AppGroupDesktopSnapshotV1, AppGroupDesktopSnapshotV1, [WidgetFamily])] {
			let affected = try affectedKinds(from: old, to: new)
			XCTAssertTrue(affected.contains(.rhythm), name)
			for family in sizes {
				let before = try cardReading(usageEntry(old, kind: .rhythm, client: .opencode, period: .today), family: family)
				let after = try cardReading(usageEntry(new, kind: .rhythm, client: .opencode, period: .today), family: family)
				let none = WidgetCopy.text("No activity"), calls = WidgetCopy.text("Calls, no tokens")
				func count(_ text: String, in reading: WidgetHeightReading) -> Int {
					reading.descriptors.filter { $0.label.contains(text) || $0.value.contains(text) }.count
				}
				XCTAssertLessThan(count(none, in: after), count(none, in: before), "\(name) \(family)")
				XCTAssertGreaterThan(count(calls, in: after), count(calls, in: before), "\(name) \(family)")
			}
			for kind in usageKinds where !affected.contains(kind) {
				for client in [WidgetClient.all, .opencode] {
					try assertSameCards(kind, from: old, to: new, client: client, context: name)
				}
			}
		}
	}

	/// What a card says at an entry, without its running times. "Updated over 15
	/// minutes ago" is a state and stays whole: at that minute the running time
	/// is part of its words.
	@MainActor
	private func timedState(_ entry: AgentDeckWidgetEntry, family: WidgetFamily) -> [String] {
		let model = entry.surfaceModel
		let stamps = [entry.snapshot?.generatedAt, model.retainedUsageObservation] + model.comparison.rows.map(\.retainedObservation)
		var dates = stamps.compactMap { $0 }.compactMap { DesktopTimestamp.date(from: $0) }
		if case let .value(_, _, _, retainedAt?) = model.sessionScopeRow { dates.append(retainedAt) }
		let formatter = RelativeDateTimeFormatter()
		var times = [String]()
		for style in [RelativeDateTimeFormatter.UnitsStyle.full, .abbreviated] {
			formatter.unitsStyle = style
			times += dates.map { formatter.localizedString(for: min($0, entry.date), relativeTo: entry.date) }
		}
		times.sort { $0.count > $1.count }
		let aging = WidgetCopy.text("Updated over 15 minutes ago")
		return cardReading(entry, family: family).descriptors.map { said in
			let parts = "\(said.label) | \(said.value)".components(separatedBy: aging)
			return parts.map { part in
				times.reduce(part) { $0.replacingOccurrences(of: $1, with: "…") }
			}.joined(separator: aging)
		}
	}

	/// At some instants a card says another thing of the same snapshot. Each of
	/// them has its entry, and between two entries only running times go on.
	@MainActor
	func testEveryTimedStateOfAUsageCardHasItsEntry() async throws {
		let directory = temporaryAppGroup()
		let kept = try await collectedSessions(count: 12, unknown: 0, hoursOld: 3)
		let samples: [(name: String, client: WidgetClient, sessions: AppGroupSessionScopeSummarySetV1?)] = [
			("unread", .all, nil), ("observed-geometry", .opencode, nil), ("trust-states", .claude, kept),
		]
		for (name, client, sessions) in samples {
			let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-\(name)", at: directory, sessionScopeSummary: sessions).snapshot
			let published = try XCTUnwrap(DesktopTimestamp.date(from: snapshot.generatedAt))
			let loader = WidgetSnapshotLoader(readSnapshot: { snapshot })
			for kind in [AgentDeckWidgetKind.magnitude, .composition, .trust, .rhythm, .clientComparison] {
				let entries = switch kind {
				case .magnitude, .composition:
					ClientPeriodTimelineProvider(kind: kind, loader: loader, now: { published }).timeline(client: client, period: .today).entries
				case .clientComparison:
					ClientComparisonTimelineProvider(loader: loader, now: { published }).timeline(period: .today).entries
				default:
					ClientTimelineProvider(kind: kind, loader: loader, now: { published }).timeline(client: client).entries
				}
				let keepsSessions = kind == .magnitude && sessions != nil
				let expected = keepsSessions ? [0, 60, 900, 10_800, 21_600] : [0, 60, 900, 21_600]
				guard entries.map({ Int($0.date.timeIntervalSince(published)) }) == expected else {
					XCTFail("\(name) \(kind): \(entries.map(\.date))")
					continue
				}
				for family in WidgetLayoutContract.supportedFamilies(kind) {
					let context = "\(name) \(kind) \(family)"
					let states = entries.map { timedState($0, family: family) }
					for (index, entry) in entries.enumerated() {
						let end = index + 1 < entries.count ? entries[index + 1].date.addingTimeInterval(-1) : entry.date.addingTimeInterval(8 * 24 * 60 * 60)
						XCTAssertEqual(timedState(entry.at(end), family: family), states[index], "\(context) from \(expected[index]) s")
					}
					XCTAssertNotEqual(states[1], states[0], "\(context): the time is stated after a minute")
					XCTAssertNotEqual(states[states.count - 1], states[states.count - 2], "\(context): the snapshot is old after six hours")
					if kind == .clientComparison, name != "unread" { XCTAssertNotEqual(states[2], states[1], "\(context): a row says 15 minutes") }
					// Medium magnitude has no session row.
					if keepsSessions, family != .systemMedium { XCTAssertNotEqual(states[3], states[2], "\(context): the kept sessions are old") }
				}
			}
		}
	}

	/// Names each value of a JSON tree once, whatever its place in an array.
	private static func fields(of value: Any, at path: String = "") -> Set<String> {
		if let object = value as? Object {
			return object.reduce(into: Set<String>()) { $0.formUnion(fields(of: $1.value, at: "\(path).\($1.key)")) }
		}
		if let items = value as? [Any] {
			return items.reduce(into: Set<String>()) { $0.formUnion(fields(of: $1, at: "\(path)[]")) }
		}
		return value is NSNull ? [] : [path]
	}

	/// The same tree with other values of the same type in the named fields.
	private static func changing(_ fields: Set<String>, in value: Any, at path: String = "") -> Any {
		if let object = value as? Object {
			return Dictionary(uniqueKeysWithValues: object.map { key, value in
				(key, changing(fields, in: value, at: "\(path).\(key)"))
			})
		}
		if let items = value as? [Any] { return items.map { changing(fields, in: $0, at: "\(path)[]") } }
		guard fields.contains(path) else { return value }
		if let text = value as? String {
			if text.range(of: #"^\d{4}-"#, options: .regularExpression) != nil { return "2025\(text.dropFirst(4))" }
			return Double(text) == nil ? "\(text)x" : "1\(text)"
		}
		guard let number = value as? NSNumber else { return value }
		if CFGetTypeID(number) == CFBooleanGetTypeID() { return !number.boolValue }
		return number.int64Value + 1
	}

	/// The host reloads a card for what `WidgetSemanticProjection` keeps of the
	/// usage. All that it ignores for a kind changes here at once, and the cards
	/// of that kind stay the same. A card that comes to read another field fails
	/// this until the host compares that field.
	@MainActor
	func testCardsReadNoUsageFieldTheHostIgnores() throws {
		let directory = temporaryAppGroup()
		let samples: [(name: String, client: WidgetClient)] = [
			("zero", .opencode), ("widget-zero-event", .opencode), ("widget-observed-geometry", .opencode),
			("missing", .opencode), ("widget-first-import", .claude), ("widget-trust-states", .claude),
		]
		for (name, client) in samples {
			let envelope = try coldOpenCodeFixture("snapshot-opencode-\(name)", at: directory).envelope
			let published = try JSONEncoder().encode(AppGroupDesktopSnapshotV1(envelope: envelope))
			let root = try XCTUnwrap(JSONSerialization.jsonObject(with: published) as? Object)
			let whole = try XCTUnwrap(root["usage"] as? Object)
			let presentation = try XCTUnwrap(whole["presentation"] as? Object)
			let scopes = try XCTUnwrap(presentation["scopes"] as? [Object]).filter { $0["client"] as? String == client.rawValue }
			XCTAssertEqual(scopes.count, 1, name)
			let usage = whole.merging(["presentation": presentation.merging(["scopes": scopes]) { _, new in new }]) { _, new in new }
			func snapshot(changing fields: Set<String>) throws -> AppGroupDesktopSnapshotV1 {
				let changed = root.merging(["usage": Self.changing(fields, in: usage)]) { _, new in new }
				return try JSONDecoder().decode(AppGroupDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: changed))
			}
			let original = try snapshot(changing: [])
			let fields = Self.fields(of: usage)
			var ignored = [AppGroupWidgetKind: Set<String>]()
			for field in fields {
				guard let changed = try? snapshot(changing: [field]) else {
					// An hour out of its place is no series, and the decoder refuses it.
					XCTAssertTrue(field.contains(".hourly."), "\(name): \(field)")
					continue
				}
				let affected = try affectedKinds(from: original, to: changed)
				for kind in usageKinds where !affected.contains(kind) { ignored[kind, default: []].insert(field) }
			}
			for kind in usageKinds {
				let unread = ignored[kind, default: []]
				XCTAssertFalse(unread.isEmpty || unread.count == fields.count, "\(name) \(kind)")
				let changed = try snapshot(changing: unread)
				XCTAssertFalse(try affectedKinds(from: original, to: changed).contains(kind), "\(name) \(kind)")
				try assertSameCards(kind, from: original, to: changed, client: client, context: name)
			}
		}
	}

	/// Claude's three periods cost $100.50, $101.50 and $102.50.
	@MainActor
	func testAmountsWithoutCentsRoundHalfADollarToEven() throws {
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-quiet-days", at: temporaryAppGroup()).snapshot
		for (period, drawn, spoken) in [
			(.today, "$100", "$100.50"), (.sevenDays, "$102", "$101.50"), (.thirtyDays, "$102", "$102.50"),
		] as [(WidgetPeriod, String, String)] {
			let model = try readabilityModel(snapshot, kind: .magnitude, client: .claude, period: period)
			let small = cardReading(model.entry, family: .systemSmall)
			XCTAssertEqual(small.geometry[.smallText(.amount)]?.text, drawn, "\(period)")
			XCTAssertTrue(try XCTUnwrap(small.spoken[.magnitude]).value.hasPrefix("\(spoken), "), "\(period)")
			let medium = cardReading(model.entry, family: .systemMedium)
			XCTAssertEqual(medium.geometry[.periodAmount(period)]?.text, drawn, "\(period)")
			XCTAssertTrue(try XCTUnwrap(medium.spoken[.period(period)]).value.hasPrefix("\(spoken), "), "\(period)")
			// Large draws its own period in full above the two shorter ones.
			let large = cardReading(model.entry, family: .systemLarge)
			XCTAssertEqual(large.geometry[.largeAmount]?.text, spoken, "\(period)")
			for (shorter, amount, full) in [
				(.today, "$100", "$100.50"), (.sevenDays, "$102", "$101.50"),
			] as [(WidgetPeriod, String, String)] {
				XCTAssertEqual(large.geometry[.periodAmount(shorter)]?.text, amount, "\(shorter) beside \(period)")
				XCTAssertEqual(large.spoken[.period(shorter)]?.value, full, "\(shorter) beside \(period)")
			}
		}
	}

	/// The large composition card of all clients ends with one amount for each of
	/// the four. The names above it belong to the model rows.
	@MainActor
	func testLargeCompositionKeepsTheSubtotalsOfFourClients() throws {
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-four-usage", at: temporaryAppGroup()).snapshot
		let model = try readabilityModel(snapshot, kind: .composition, client: .all)
		let names = ["Codex", "Claude", "Antigravity", "OpenCode"]
		let rows = try XCTUnwrap(model.period).models.prefix(4).map { model.modelDisplay($0).text }
		for (language, recognition) in [("en", "en-US"), ("zh-Hans", "zh-Hans")] {
			try withWidgetLanguage(language) {
				let reading = cardReading(model.entry, family: .systemLarge)
				try assertCardFits(reading, kind: .composition, family: .systemLarge, size: contentSize(.systemLarge), context: language)
				let text = try ocrLines(entry: model.entry, family: .systemLarge, recognitionLanguages: [recognition]).joined()
					.filter { !$0.isWhitespace }
				for name in names {
					let inRows = rows.filter { $0.contains(name) }.count
					XCTAssertGreaterThan(text.components(separatedBy: name).count - 1, inRows, "\(name) \(language): \(text)")
				}
			}
		}
	}

	/// Medium magnitude draws three periods over a 30-day chart. Its status
	/// speaks of the 30 days, whatever today's cost is.
	@MainActor
	func testMediumMagnitudeStatusSpeaksOfThirtyDays() throws {
		let directory = temporaryAppGroup()
		let prices = try coldOpenCodeFixture("snapshot-opencode-widget-price-states", at: directory).snapshot
		let cases: [(name: String, client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, small: [WidgetQualifier])] = [
			("priced", .codex, try coldOpenCodeFixture("snapshot-opencode-widget-trust-states", at: directory).snapshot, []),
			("unestimated", .claude, prices, [.noEstimate]), ("idle", .antigravity, prices, [.empty]),
		]
		for (language, recognition, note) in [("en", "en-US", "Cost incomplete"), ("zh-Hans", "zh-Hans", "成本不完整")] {
			try withWidgetLanguage(language) {
				for item in cases {
					let context = "\(item.name) \(language)"
					let model = try readabilityModel(item.snapshot, kind: .magnitude, client: item.client)
					XCTAssertEqual(model.qualifiers(family: .systemSmall), item.small, context)
					XCTAssertEqual(model.qualifiers(family: .systemMedium), [.incompleteCost], context)
					XCTAssertEqual(cardReading(model.entry, family: .systemMedium).spoken[.footer]?.value, note, context)
					let lines = try ocrLines(entry: model.entry, family: .systemMedium, recognitionLanguages: [recognition])
						.map { $0.filter { !$0.isWhitespace } }
					XCTAssertEqual(lines.filter { $0.contains(note.filter { !$0.isWhitespace }) }.count, 1, "\(context): \(lines)")
				}
			}
		}
	}

	/// Large trust lists its providers by amount. Those that do not fit above
	/// the pricing note end in one line, which speaks their amounts.
	@MainActor
	func testLargeTrustFoldsTheProvidersThatDoNotFit() throws {
		let directory = temporaryAppGroup()
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-usage-states", at: directory).snapshot
		let model = try readabilityModel(snapshot, kind: .trust, client: .codex)
		let byAmount = ["provider-c", "official", "provider-b", "provider-d", "provider-a"]
		XCTAssertEqual(model.trustProviders.map(\.provider), byAmount)
		XCTAssertEqual(try readabilityModel(snapshot, kind: .trust, client: .claude).trustProviders.map(\.provider),
			["official", "provider-a", "provider-b"], "equal amounts keep the producer's order")
		// A call without a route leaves a gap that no model explains. The card
		// has one line in place of the note, and room for every provider.
		let costGap = try coldOpenCodeFixture("snapshot-opencode-widget-trust-states", at: directory).snapshot
		let gapRows = ["official", "provider-a", "provider-b", "provider-c", "unknown"]
		let size = contentSize(.systemLarge)
		for (language, recognition, more, incomplete) in [
			("en", "en-US", "3 more providers", "Cost incomplete"), ("zh-Hans", "zh-Hans", "另 3 个服务商", "成本不完整"),
		] {
			try withWidgetLanguage(language) {
				let folded = cardReading(model.entry, family: .systemLarge)
				XCTAssertLessThanOrEqual(try XCTUnwrap(folded.least), size.height + 0.5, language)
				let rows = byAmount.compactMap { folded.geometry[.trustProvider($0)]?.frame }
				XCTAssertEqual(byAmount.filter { folded.geometry[.trustProvider($0)] != nil }, ["provider-c", "official"], language)
				XCTAssertEqual(rows.map(\.minY), rows.map(\.minY).sorted(), language)
				let line = try XCTUnwrap(folded.geometry[.trustMoreProviders], language)
				let footer = try XCTUnwrap(folded.geometry[.usageFooter]?.frame, language)
				XCTAssertEqual(line.text, more, language)
				XCTAssertGreaterThanOrEqual(line.frame.minY, try XCTUnwrap(rows.last).maxY, language)
				XCTAssertLessThan(line.frame.maxY, footer.minY, language)
				XCTAssertEqual(folded.spoken[.moreProviders],
					WidgetAccessibilityDescriptor(label: more, value: "Provider-B ≈$2.36, Provider-D $1.77, Provider-A $0.85"), language)
				assertWidgetBounds(rows + [line.frame, footer], size: size, context: language)

				let gap = try readabilityModel(costGap, kind: .trust, client: .claude)
				XCTAssertEqual(gap.trustPricing?.incomplete, false, language)
				XCTAssertEqual(gap.trustProviders.map(\.provider), gapRows, language)
				let entry = gap.entry
				let whole = cardReading(entry, family: .systemLarge)
				try assertCardFits(whole, kind: .trust, family: .systemLarge, size: size, context: language)
				XCTAssertEqual(gapRows.filter { whole.geometry[.trustProvider($0)] != nil }, gapRows, language)
				XCTAssertNil(whole.geometry[.trustMoreProviders], language)
				let lines = try ocrLines(entry: entry, family: .systemLarge, recognitionLanguages: [recognition])
					.map { $0.filter { !$0.isWhitespace } }
				XCTAssertEqual(lines.filter { $0.contains(incomplete.filter { !$0.isWhitespace }) }.count, 1, "\(language): \(lines)")
			}
		}
	}

	/// The large trend is the card's largest element, so its amount takes one
	/// 16-point line. The badge beside it counts only what an estimate leaves out.
	@MainActor
	func testLargeMagnitudeHeadlineIsOneLineBesideItsBadge() throws {
		let directory = temporaryAppGroup()
		let codex = try coldOpenCodeFixture("snapshot-opencode-widget-price-states", at: directory).snapshot
		let idle = try coldOpenCodeFixture("snapshot-opencode-zero", at: directory).snapshot
		let cases: [(client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, amount: String, en: String, zh: String)] = [
			(.codex, codex, "≈$12.3k", "Cost incomplete", "成本不完整"),
			(.opencode, idle, "$0.00", "No activity", "无活动"),
		]
		for language in ["en", "zh-Hans"] {
			let bundle = try readabilityBundle(language)
			try withWidgetLanguage(language) {
				for item in cases {
					let context = "\(item.client) \(language)"
					let model = try readabilityModel(item.snapshot, kind: .magnitude, client: item.client)
					let headline = WidgetMagnitudeLargeHeadline(totals: try XCTUnwrap(model.period).totals, period: .today, bundle: bundle)
					XCTAssertEqual(headline.badgeText?.hasPrefix(language == "en" ? item.en : item.zh), true, context)
					let amount = try XCTUnwrap(cardReading(model.entry, family: .systemLarge).geometry[.largeAmount], context)
					XCTAssertEqual(amount.text, item.amount, context)
					XCTAssertEqual(amount.frame.height, 18, accuracy: 0.5, context)
					let whole = NSHostingView(rootView: Text(verbatim: item.amount)
						.font(.system(size: 16, weight: .bold, design: .rounded)).fixedSize()).fittingSize.width
					XCTAssertGreaterThanOrEqual(amount.frame.width, whole - 1, context)
				}
			}
		}
	}

	private func contentSize(_ family: WidgetFamily) -> CGSize {
		let canvas = WidgetLayoutContract.canvas(family)
		return CGSize(width: canvas.width - 32, height: canvas.height - 32)
	}

	@MainActor
	private func cardReading(_ entry: AgentDeckWidgetEntry, family: WidgetFamily, width: CGFloat? = nil) -> WidgetHeightReading {
		var size = contentSize(family)
		if let width { size.width = width }
		return widgetHeightReading(
			AgentDeckWidgetView(entry: entry, familyOverride: family).environment(\.dynamicTypeSize, .large), size: size
		)
	}

	@MainActor
	private func assertCardFits(
		_ reading: WidgetHeightReading, kind: AgentDeckWidgetKind, family: WidgetFamily, size: CGSize,
		hasChart: Bool = true, hasModels: Bool = true, context: String
	) throws {
		let needed = try XCTUnwrap(reading.needed, context)
		let least = try XCTUnwrap(reading.least, context)
		let lines = [WidgetUsageGeometryRole.usageFooter, .sourceObservation, .reconciliationFootnote]
			.compactMap { reading.geometry[$0]?.frame }
		assertWidgetBounds(lines, size: size, context: context)
		XCTAssertLessThanOrEqual(least, size.height + 0.5, context)
		let chart = reading.geometry[.usageTrendChart]?.frame.height
		if kind == .magnitude { XCTAssertEqual(chart != nil, hasChart, context) }
		switch (kind, family) {
		case (.composition, .systemMedium) where hasModels:
			// Four rows close their gaps beside the observation line.
			let rows = reading.geometry.compactMap { role, row -> CGRect? in
				guard case .compositionModel = role else { return nil }
				return row.frame
			}
			XCTAssertFalse(rows.isEmpty, context)
			let footer = try XCTUnwrap(lines.first, context)
			XCTAssertTrue(rows.allSatisfy { $0.maxY <= footer.minY + 0.5 }, "\(context): \(rows)")
		case (.magnitude, .systemLarge) where hasChart:
			// Only the chart gives way, and only by what is missing.
			let height = try XCTUnwrap(chart, context)
			XCTAssertEqual(height, min(96, 96 + size.height - needed), accuracy: 0.5, context)
			XCTAssertGreaterThanOrEqual(height, 64 - 0.5, context)
		default:
			XCTAssertLessThanOrEqual(needed, size.height + 0.5, context)
			if kind == .magnitude, hasChart {
				let height = try XCTUnwrap(chart, context)
				XCTAssertGreaterThanOrEqual(height, (family == .systemMedium ? 16 : 14) - 0.5, context)
			}
		}
		if family == .systemSmall { assertSmallTexts(reading, context: context) }
	}

	/// A text that was cut is narrower than the same text alone.
	@MainActor
	private func assertSmallTexts(_ reading: WidgetHeightReading, mayCut: Set<WidgetSmallText> = [], context: String) {
		let size = contentSize(.systemSmall)
		var count = 0
		for (role, measurement) in reading.geometry {
			guard case let .smallText(text) = role, let shown = measurement.text else { continue }
			count += 1
			let width = widgetTextWidth(shown, role: text)
			XCTAssertLessThanOrEqual(measurement.frame.maxX, size.width + 0.5, "\(context): \(text) leaves the card")
			if !mayCut.contains(text) {
				XCTAssertGreaterThanOrEqual(measurement.frame.width, width - 1, "\(context): \(text) cuts \(shown)")
			}
		}
		XCTAssertGreaterThan(count, 0, context)
	}

	/// The one line a small footer draws, and the full wording it speaks.
	private func assertSmallFooter(
		_ reading: WidgetHeightReading, entry: AgentDeckWidgetEntry, isPartial: Bool, language: String, context: String
	) throws {
		let english = language == "en"
		let snapshot = try XCTUnwrap(entry.snapshot)
		let generated = try XCTUnwrap(WidgetTimelinePolicy.date(snapshot.generatedAt))
		let age = entry.presentationDate.timeIntervalSince(generated)
		let period = WidgetSurfaceModel(entry: entry, now: entry.presentationDate).shownPeriod
		let periods: [WidgetPeriod: (short: String, full: String)] = english
			? [.today: ("Today", "Today"), .sevenDays: ("7 Days", "7 Days"), .thirtyDays: ("30d", "30 Days")]
			: [.today: ("今天", "今天"), .sevenDays: ("7 天", "7 天"), .thirtyDays: ("30 天", "30 天")]
		// The header of the All clients card names the period.
		let names = entry.client == .all ? nil : periods[period]
		func relative(_ style: RelativeDateTimeFormatter.UnitsStyle) -> String {
			let formatter = RelativeDateTimeFormatter()
			formatter.unitsStyle = style
			return formatter.localizedString(for: generated, relativeTo: entry.presentationDate)
		}
		let now = isPartial ? (english ? "now" : "刚刚") : (english ? "Updated now" : "刚刚更新")
		let update = [names?.short, age < 60 ? now : relative(.abbreviated)].compactMap { $0 }.joined(separator: isPartial ? "·" : " · ")
		XCTAssertEqual(reading.geometry[.smallText(.footerUpdate)]?.text, update, context)
		XCTAssertEqual(reading.geometry[.smallText(.footerPartial)]?.text, isPartial ? (english ? "·Partial" : "·缺数据") : nil, context)
		XCTAssertEqual(try XCTUnwrap(reading.geometry[.usageFooter]?.frame.height, context), 17, accuracy: 0.5, context)

		let full = switch age {
		case ..<60: english ? "Updated now" : "刚刚更新"
		case ...(6 * 60 * 60): english ? "Updated \(relative(.full))" : "\(relative(.full))更新"
		default: english ? "Last updated \(relative(.full))" : "上次更新于\(relative(.full))"
		}
		let spoken = try XCTUnwrap(reading.spoken[.footer], context)
		XCTAssertEqual(spoken.label, [names?.full, full].compactMap { $0 }.joined(separator: ", "), context)
		XCTAssertEqual(spoken.value.hasPrefix(english ? "Some data unavailable" : "部分数据不可用"), isPartial, "\(context): \(spoken.value)")
	}

	/// What a card has no line for stays in what it speaks.
	private func assertSpokenLines(
		_ reading: WidgetHeightReading, entry: AgentDeckWidgetEntry, family: WidgetFamily, language: String,
		hasObservation: Bool, context: String
	) throws {
		let english = language == "en"
		let footer = try XCTUnwrap(reading.spoken[.footer]?.value, context)
		let source = try XCTUnwrap(WidgetSourceObservationText.retained("2026-12-08T10:00:00Z", now: entry.presentationDate))
		XCTAssertTrue(source.hasPrefix(english ? "Source observed " : "来源观测于 "), context)
		let drawsLine = family == .systemLarge || family == .systemMedium && entry.kind == .composition
		XCTAssertEqual(reading.geometry[.sourceObservation]?.text, hasObservation && drawsLine ? source : nil, context)
		XCTAssertEqual(footer.hasSuffix(source), hasObservation && !drawsLine, "\(context): \(footer)")
		if entry.kind == .magnitude {
			XCTAssertTrue(footer.contains(english ? "No estimate" : "无估价"), "\(context): \(footer)")
		}
		if entry.kind == .trust, family != .systemLarge {
			let role: WidgetSpokenRole = family == .systemSmall ? .trustSummary : .pricingCoverage
			let value = try XCTUnwrap(reading.spoken[role]?.value, context)
			XCTAssertTrue(value.hasSuffix(english ? "Cost incomplete" : "成本不完整"), "\(context): \(value)")
		}
	}

	/// The snapshot's own flag. Any source that was not read raises it, so each
	/// state below is published with and without it. This only varies the footer
	/// of a decoded snapshot.
	private func settingPartial(_ isPartial: Bool, in snapshot: WidgetDesktopSnapshotV1) throws -> WidgetDesktopSnapshotV1 {
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot)) as? Object)
		root["partial"] = isPartial
		return try JSONDecoder().decode(WidgetDesktopSnapshotV1.self, from: JSONSerialization.data(withJSONObject: root))
	}

	/// Go's complete batch, collected as the host collects it for a confirmed Work
	/// default. No fixture holds thousands of sessions, so Claude's figures move to
	/// the one under test and the totals of all clients move with them. After a
	/// later batch failed the host keeps the last one, which then shows its own age.
	@MainActor
	private func collectedSessions(
		count: Int, unknown: Int, period: WidgetPeriod = .today, hoursOld: Int = 0
	) async throws -> AppGroupSessionScopeSummarySetV1 {
		let published = try XCTUnwrap(WidgetTimelinePolicy.date("2026-12-08T12:00:00Z"))
		let time = published.addingTimeInterval(TimeInterval(-hoursOld * 60 * 60))
		let stamp = ISO8601DateFormatter().string(from: time)
		let url = try XCTUnwrap(Bundle(for: WidgetBatchBundleMarker.self).url(forResource: "session-scope-batch", withExtension: "json"))
		let root = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? Object)
		let oracle = try XCTUnwrap((root["oracle"] as? [String: [String: [String: Int]]])?["all"])
		func figure(_ key: String, _ client: String, _ window: String, target: Int) throws -> Int {
			let own = try XCTUnwrap(oracle["\(client)/\(window)"]?[key])
			guard client == "claude" else { return own }
			let moved = try XCTUnwrap(oracle["claude/\(period.rawValue)"]?[key])
			return max(0, own + target - moved)
		}
		let views = try XCTUnwrap((root["batches"] as? [String: [Object]])?["all"]).map { envelope -> DesktopSessionScopeViewV1 in
			var envelope = envelope
			var data = try XCTUnwrap(envelope["data"] as? Object)
			var selection = try XCTUnwrap(data["selection"] as? Object)
			let client = try XCTUnwrap(selection["client"] as? String)
			let window = try XCTUnwrap(selection["period"] as? String)
			let clients = client == "all" ? ["codex", "claude", "antigravity"] : [client]
			selection["scope"] = "work"
			data["selection"] = selection
			data["default"] = try XCTUnwrap(data["default"] as? Object).merging(["value": "work"]) { _, new in new }
			data["counts"] = try XCTUnwrap(data["counts"] as? Object).merging([
				"sessions": clients.reduce(0) { try $0 + figure("count", $1, window, target: count) },
			]) { _, new in new }
			data["origin_coverage"] = try XCTUnwrap(data["origin_coverage"] as? Object).merging([
				"unknown_count": clients.reduce(0) { try $0 + figure("unknown", $1, window, target: unknown) },
			]) { _, new in new }
			data["generated_at"] = stamp
			envelope["generated_at"] = stamp
			envelope["data"] = data
			return try decodeDesktopSessionScopeEnvelopeV1(JSONSerialization.data(withJSONObject: envelope))
		}
		let collector = WidgetSessionScopeBatchCollector(reader: WidgetBatchReader(views), now: { time })
		guard case let .accepted(set) = await collector.collect(default: views[0].default) else {
			XCTFail("the host rejected the batch")
			throw WidgetBatchReaderError()
		}
		XCTAssertEqual(set.items.count, WidgetSessionScopeBatchCollector.selections.count)
		return hoursOld > 0 ? set.retained(reason: AppGroupSessionScopeSummaryReason.selectionUnavailable) : set
	}

	/// Each reading of the small magnitude card takes one line. The description
	/// carries what the line leaves out.
	@MainActor
	func testSmallMagnitudeKeepsOneLinePerReading() async throws {
		let directory = temporaryAppGroup()
		func priced(_ sessions: AppGroupSessionScopeSummarySetV1) throws -> WidgetDesktopSnapshotV1 {
			try coldOpenCodeFixture("snapshot-opencode-widget-trust-states", at: directory, sessionScopeSummary: sessions).snapshot
		}
		let work = try await priced(collectedSessions(count: 12, unknown: 0))
		let month = try coldOpenCodeFixture("snapshot-opencode-widget-price-states", at: directory,
			sessionScopeSummary: await collectedSessions(count: 12, unknown: 0, period: .thirtyDays)).snapshot
		let idle = try coldOpenCodeFixture("snapshot-opencode-zero", at: directory).snapshot
		let thousand = try await priced(collectedSessions(count: 1_234, unknown: 567))
		let retained = try await priced(collectedSessions(count: 12, unknown: 4, hoursOld: 3))
		let retainedThousands = try await priced(collectedSessions(count: 8_888, unknown: 0, hoursOld: 23))
		let many = WidgetFormat.sessionCount(1_234)
		typealias Pair = SmallMagnitudeCase.Pair
		func age(_ style: RelativeDateTimeFormatter.UnitsStyle, hours: Double = 3) -> String {
			let formatter = RelativeDateTimeFormatter()
			formatter.unitsStyle = style
			return formatter.localizedString(for: Date(timeIntervalSince1970: 0), relativeTo: Date(timeIntervalSince1970: hours * 60 * 60))
		}
		let wide = WidgetFormat.sessionCount(8_888)
		let volume: Pair = ("2.1M · All usage", "2.1M · 全部消耗")
		let workRow: Pair = ("Work 12 · Unknown 0", "工作 12 会话 · 未知 0")
		let incomplete: Pair = ("Cost incomplete", "成本不完整")
		let noEstimate: Pair = ("No estimate", "无估价")
		let cases = [
			SmallMagnitudeCase(
				name: "work", client: .claude, snapshot: work, amount: "≈$7.53", status: nil, volume: volume, sessions: workRow,
				spokenAmount: [("≈$7.53", "≈$7.53"), incomplete, ("2.1M Tokens · All usage", "2.1M Token · 全部消耗")],
				spokenSessions: [("Work, 12 sessions, Unknown 0", "工作, 12 会话, 未知 0")]
			),
			SmallMagnitudeCase(
				name: "many", client: .claude, snapshot: thousand,
				amount: "≈$7.53", status: nil, volume: volume, sessions: ("Work \(many)", "工作 \(many) 会话"),
				spokenAmount: [], spokenSessions: [("\(many) sessions, Unknown 567", "\(many) 会话, 未知 567")]
			),
			SmallMagnitudeCase(
				name: "retained", client: .claude, snapshot: retained,
				amount: "≈$7.53", status: nil, volume: volume,
				sessions: ("Work 12 · \(age(.abbreviated))", "工作 12 会话 · \(age(.abbreviated))"),
				spokenAmount: [], spokenSessions: [("Unknown 4", "未知 4"), ("Updated \(age(.full))", "\(age(.full))更新")]
			),
			SmallMagnitudeCase(
				name: "unavailable", client: .claude, snapshot: try priced(.unavailable("selection_unavailable")),
				amount: "≈$7.53", status: nil, volume: volume,
				sessions: ("Sessions unavailable", "会话范围不可用"),
				spokenAmount: [], spokenSessions: [("Session scope unavailable", "会话范围不可用")]
			),
			SmallMagnitudeCase(
				name: "hundred", client: .claude, period: .thirtyDays, snapshot: month,
				amount: "≈$123", status: nil, volume: ("30.9M · All usage", "30.9M · 全部消耗"), sessions: workRow,
				spokenAmount: [("≈$123.45", "≈$123.45"), incomplete], spokenSessions: []
			),
			SmallMagnitudeCase(
				name: "no estimate", client: .opencode, snapshot: work, amount: "—", status: noEstimate,
				volume: ("195 · All usage", "195 · 全部消耗"), sessions: ("Sessions · 2", "会话 · 2"),
				spokenAmount: [noEstimate, ("195 Tokens", "195 Token")], spokenSessions: []
			),
			SmallMagnitudeCase(
				name: "no activity", client: .opencode, snapshot: idle, amount: "$0.00", status: nil,
				volume: ("No activity", "无活动"), sessions: ("Sessions · 0", "会话 · 0"),
				spokenAmount: [("$0.00", "$0.00")], spokenSessions: []
			),
			SmallMagnitudeCase(
				name: "retained thousands", client: .claude, snapshot: retainedThousands,
				amount: "≈$7.53", status: nil, volume: volume,
				sessions: ("Work \(wide) · \(age(.abbreviated, hours: 23))", "工作 \(wide) · \(age(.abbreviated, hours: 23))"),
				spokenAmount: [], spokenSessions: [("\(wide) sessions, Unknown 0", "\(wide) 会话, 未知 0")]
			),
		]
		let spokenByFooter: [(item: SmallMagnitudeCase, qualifier: Pair)] = [
			(cases[0], incomplete), (cases[5], noEstimate), (cases[6], ("No activity", "无活动")),
		]
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			func text(_ pair: Pair) -> String { english ? pair.en : pair.zh }
			try withWidgetLanguage(language) {
				for item in cases {
					let context = "\(item.name) \(language)"
					let entry = try readabilityModel(item.snapshot, kind: .magnitude, client: item.client, period: item.period).entry
					let reading = cardReading(entry, family: .systemSmall)
					func shown(_ role: WidgetSmallText) -> String? { reading.geometry[.smallText(role)]?.text }
					XCTAssertEqual(shown(.amount), item.amount, context)
					XCTAssertEqual(shown(.amountStatus), item.status.map(text), context)
					XCTAssertEqual(shown(.volume), text(item.volume), context)
					XCTAssertEqual(shown(.sessions), text(item.sessions), context)
					try assertCardFits(reading, kind: .magnitude, family: .systemSmall, size: contentSize(.systemSmall),
						hasChart: item.name != "no activity", context: context)
					let amount = try XCTUnwrap(reading.spoken[.magnitude]?.value, context)
					let sessions = try XCTUnwrap(reading.spoken[.sessions]?.value, context)
					for part in item.spokenAmount { XCTAssertTrue(amount.contains(text(part)), "\(context): \(amount)") }
					for part in item.spokenSessions { XCTAssertTrue(sessions.contains(text(part)), "\(context): \(sessions)") }
				}
				// The footer has no room for these. It speaks them.
				for (item, qualifier) in spokenByFooter {
					let entry = try readabilityModel(item.snapshot, kind: .magnitude, client: item.client).entry
					let footer = try XCTUnwrap(cardReading(entry, family: .systemSmall).spoken[.footer]?.value)
					XCTAssertEqual(footer, text(qualifier), "\(item.name) \(language)")
				}
			}
		}
	}

	/// The label row names the client or the provider. Only a provider's name
	/// may be cut, and the description reads it whole.
	@MainActor
	func testSmallCompositionLabelKeepsTheClientAndCutsOnlyTheProvider() throws {
		let directory = temporaryAppGroup()
		let complete = try widgetFixture("snapshot-complete")
		let openCode = try coldOpenCodeFixture("snapshot-opencode-widget-four-usage", at: directory).snapshot
		let longName = "github-copilot-enterprise"
		let long = try coldOpenCodeFixture("snapshot-opencode-widget-trust-states", at: directory).snapshot
		let cases: [(client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, en: String, zh: String, provider: String?, spoken: String)] = [
			(.codex, complete, "Top model", "最大模型", nil, "gpt-5"),
			(.all, complete, "Top · Codex", "最大模型 · Codex", nil, "gpt-5 · Codex"),
			(.opencode, openCode, "Top", "最大模型", " · provider-a", "model-x · provider-a"),
			(.all, openCode, "OpenCode", "OpenCode", "·provider-a", "model-x · OpenCode · provider-a"),
			(.opencode, long, "Top", "最大模型", " · \(longName)", "model-x · \(longName)"),
		]
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			try withWidgetLanguage(language) {
				for item in cases {
					let context = "\(item.client) \(item.spoken) \(language)"
					let entry = try readabilityModel(item.snapshot, kind: .composition, client: item.client).entry
					let reading = cardReading(entry, family: .systemSmall)
					XCTAssertEqual(reading.geometry[.smallText(.topModelLabel)]?.text, english ? item.en : item.zh, context)
					XCTAssertEqual(reading.geometry[.smallText(.topModelProvider)]?.text, item.provider, context)
					XCTAssertEqual(reading.spoken[.topModel]?.label, "\(english ? "Top model" : "最大模型"): \(item.spoken)", context)
					let isLong = item.spoken.hasSuffix(longName)
					assertSmallTexts(reading, mayCut: isLong ? [.topModelProvider] : [], context: context)
					XCTAssertLessThanOrEqual(try XCTUnwrap(reading.needed), contentSize(.systemSmall).height + 0.5, context)
				}
			}
		}
	}

	/// The label row states the unit once when no tier has an amount. A pricing
	/// gap marks both amounts, also at zero, and no line repeats it.
	@MainActor
	func testSmallTrustStatesItsUnitOnceAndMarksPricingGaps() throws {
		let directory = temporaryAppGroup()
		let states = try coldOpenCodeFixture("snapshot-opencode-widget-trust-states", at: directory).snapshot
		let used = try coldOpenCodeFixture("snapshot-opencode-widget-usage-states", at: directory).snapshot
		// A call without a route never has an amount, so that tier is $0.00.
		let cases: [(name: String, client: WidgetClient, snapshot: WidgetDesktopSnapshotV1, reading: String?,
			inferred: String, unattributed: String, hasGap: Bool)] = [
			("tokens", .codex, try widgetFixture("snapshot-complete"), "0", "0", "1K", true),
			("complete", .codex, states, nil, "$0.50", "$0.00", false),
			("gap", .claude, states, nil, "≈$0.50", "≈$0.00", true),
			("zero", .codex, used, nil, "≈$0.00", "≈$0.00", true),
		]
		for language in ["en", "zh-Hans"] {
			let english = language == "en"
			try withWidgetLanguage(language) {
				for item in cases {
					let context = "\(item.name) \(language)"
					let entry = try readabilityModel(item.snapshot, kind: .trust, client: item.client).entry
					let reading = cardReading(entry, family: .systemSmall)
					func shown(_ role: WidgetSmallText) -> String? { reading.geometry[.smallText(role)]?.text }
					let readsTokens = item.reading != nil
					XCTAssertEqual(shown(.trustLabel), readsTokens ? (english ? "Determinable·Tokens" : "可确定·Token")
						: (english ? "Determinable" : "可确定"), context)
					XCTAssertEqual(shown(.trustReading), item.reading, context)
					let inferred = "\(english ? "Inferred" : "推断") \(item.inferred)"
					let unattributed = "\(english ? "Unattributed" : "未归因") \(item.unattributed)"
					// One line when it fits, otherwise one line for each tier.
					let line = "\(inferred) · \(unattributed)"
					let fits = widgetTextWidth(line, role: .trustTiers) <= contentSize(.systemSmall).width
					XCTAssertEqual(shown(.trustTiers), fits ? line : nil, context)
					XCTAssertEqual(shown(.trustTier("inferred")), fits ? nil : inferred, context)
					XCTAssertEqual(shown(.trustTier("unattributed")), fits ? nil : unattributed, context)
					try assertCardFits(reading, kind: .trust, family: .systemSmall, size: contentSize(.systemSmall), context: context)

					let spoken = try XCTUnwrap(reading.spoken[.trustSummary]?.value, context)
					let unit = readsTokens ? (english ? " Tokens" : " Token") : ""
					XCTAssertTrue(spoken.contains("\(english ? "Inferred" : "推断"): \(item.inferred)\(unit)"), "\(context): \(spoken)")
					XCTAssertTrue(spoken.contains("\(english ? "Unattributed" : "未归因"): \(item.unattributed)\(unit)"), "\(context): \(spoken)")
					XCTAssertEqual(spoken.hasSuffix(english ? "Cost incomplete" : "成本不完整"), item.hasGap, "\(context): \(spoken)")
				}
			}
		}
	}

	/// The busiest hours take one line with a short weekday. The description
	/// names it in full.
	@MainActor
	func testSmallRhythmKeepsTheBusiestHoursOnOneLine() throws {
		let snapshot = try coldOpenCodeFixture("snapshot-opencode-widget-price-states", at: temporaryAppGroup()).snapshot
		// The weekday follows the locale of the test process.
		let short = try XCTUnwrap(DateFormatter().shortStandaloneWeekdaySymbols)[3]
		let full = try XCTUnwrap(DateFormatter().standaloneWeekdaySymbols)[3]
		for (language, client, shown, spoken) in [
			("en", .antigravity, "Busiest at \(short) 14–17h", "Busiest at \(full) 14–17"),
			("zh-Hans", .antigravity, "\(short) 14–17 时 最忙", "最忙时段 \(full) 14–17"),
			// A range up to midnight ends at 0.
			("en", .claude, "Busiest at \(short) 23–0h", "Busiest at \(full) 23–0"),
			("zh-Hans", .claude, "\(short) 23–0 时 最忙", "最忙时段 \(full) 23–0"),
		] as [(String, WidgetClient, String, String)] {
			try withWidgetLanguage(language) {
				let entry = try readabilityModel(snapshot, kind: .rhythm, client: client).entry
				let reading = cardReading(entry, family: .systemSmall)
				XCTAssertEqual(reading.geometry[.smallText(.busiest)]?.text, shown, language)
				XCTAssertEqual(reading.spoken[.busiest]?.value.hasPrefix(spoken), true, language)
				try assertCardFits(reading, kind: .rhythm, family: .systemSmall, size: contentSize(.systemSmall), context: language)
			}
		}
	}

	/// The legend shares the header's line, and the hour axis spans the grid.
	@MainActor
	func testMediumRhythmKeepsItsLegendInTheHeader() throws {
		let snapshot = try widgetFixture("snapshot-complete")
		// A narrow header drops the legend's two words, never its swatches.
		let widths: [String: [(CGFloat, Bool)]] = ["en": [(306, true), (240, false)], "zh-Hans": [(306, true), (196, false)]]
		for (language, layouts) in widths {
			try withWidgetLanguage(language) {
				let entry = try readabilityModel(snapshot, kind: .rhythm, client: .codex).entry
				for (width, showsWords) in layouts {
					let context = "\(language) \(width)"
					let reading = cardReading(entry, family: .systemMedium, width: width)
					let legend = try XCTUnwrap(reading.geometry[.heatLegend], context)
					let scope = try XCTUnwrap(reading.geometry[.headerScope], context)
					let axis = try XCTUnwrap(reading.geometry[.hourAxis]?.frame, context)
					let grid = try XCTUnwrap(reading.geometry[.hourGrid]?.frame, context)
					let footer = try XCTUnwrap(reading.geometry[.usageFooter]?.frame, context)
					let scopeWidth = widgetTextWidth(try XCTUnwrap(scope.text), role: .volume)
					XCTAssertEqual(legend.text != nil, showsWords, context)
					XCTAssertLessThanOrEqual(legend.frame.maxX, scope.frame.minX, context)
					XCTAssertGreaterThanOrEqual(scope.frame.width, scopeWidth - 1, context)
					XCTAssertLessThanOrEqual(scope.frame.maxX, width + 0.5, context)
					XCTAssertLessThanOrEqual(legend.frame.maxY, axis.minY + 0.5, context)
					XCTAssertEqual(axis.height, 12, accuracy: 0.5, context)
					XCTAssertEqual(axis.minX, grid.minX, accuracy: 0.5, context)
					XCTAssertEqual(axis.maxX, grid.maxX, accuracy: 0.5, context)
					XCTAssertEqual(grid.minY - axis.maxY, 2, accuracy: 0.5, context)
					XCTAssertLessThanOrEqual(grid.maxY, footer.minY + 0.5, context)
				}
			}
		}
	}

	/// The price qualifier is drawn once on each magnitude card: beside the
	/// headline, or in the axis row on medium. Trust marks its amounts instead.
	@MainActor
	func testPriceQualifierIsDrawnOnceOnMagnitudeAndNeverOnSmallerTrust() throws {
		let snapshot = try widgetFixture("snapshot-complete")
		let cases: [(kind: AgentDeckWidgetKind, family: WidgetFamily, en: String, zh: String, count: Int)] = [
			(.magnitude, .systemSmall, "No estimate", "无估价", 1),
			(.magnitude, .systemMedium, "No estimate", "无估价", 1),
			(.magnitude, .systemLarge, "No estimate", "无估价", 1),
			(.trust, .systemSmall, "Cost incomplete", "成本不完整", 0),
			(.trust, .systemMedium, "Cost incomplete", "成本不完整", 0),
		]
		for (language, recognition) in [("en", "en-US"), ("zh-Hans", "zh-Hans")] {
			try withWidgetLanguage(language) {
				for item in cases {
					let model = try readabilityModel(snapshot, kind: item.kind, client: .codex)
					if item.kind == .magnitude { XCTAssertEqual(model.qualifiers(family: item.family), [.noEstimate]) }
					let note = (language == "en" ? item.en : item.zh).filter { !$0.isWhitespace }
					let lines = try ocrLines(entry: model.entry, family: item.family, recognitionLanguages: [recognition])
						.map { $0.filter { !$0.isWhitespace } }
					XCTAssertFalse(lines.isEmpty)
					XCTAssertEqual(lines.filter { $0.contains(note) }.count, item.count, "\(item.kind) \(item.family) \(language): \(lines)")
				}
			}
		}
	}

	@MainActor
	private func assertCompositionRows(
		_ models: [DesktopPresentationModelV1], geometry: [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement],
		size: CGSize, keepsGaps: Bool, context: String
	) throws {
		let rows = try models.map { try XCTUnwrap(geometry[.compositionModel($0.id)]?.frame, context) }
		let footer = try XCTUnwrap(geometry[.usageFooter]?.frame, context)
		let lines = [geometry[.sourceObservation]?.frame, geometry[.reconciliationFootnote]?.frame].compactMap { $0 }
		assertWidgetBounds(rows + [footer] + lines, size: size, context: context)
		for model in models {
			let readout = try XCTUnwrap(geometry[.compositionReadout(model.id)]?.frame, context)
			let track = try XCTUnwrap(geometry[.compositionTrack(model.id)]?.frame, context)
			XCTAssertEqual(track.height, 4, accuracy: 0.5, context)
			if keepsGaps { XCTAssertEqual(track.minY - readout.maxY, 1, accuracy: 0.5, context) }
			else { XCTAssertGreaterThanOrEqual(track.minY, readout.maxY - 0.5, context) }
		}
		for (upper, lower) in zip(rows, rows.dropFirst()) where keepsGaps {
			XCTAssertEqual(lower.minY - upper.maxY, 3, accuracy: 0.5, context)
		}
	}

	/// Exercise available height independently of the supply of comparison
	/// data. This only shortens the model list in the already decoded
	/// rendering input; the Go fixtures themselves stay unchanged.
	private func shorteningComposition(
		_ snapshot: WidgetDesktopSnapshotV1, period: WidgetPeriod = .today, to count: Int
	) throws -> WidgetDesktopSnapshotV1 {
		try snapshotEditingReadabilityScope(snapshot, client: "opencode") { scope in
			var periods = try XCTUnwrap(scope["periods"] as? Object)
			var items = try XCTUnwrap(periods["items"] as? [Object])
			let index = try XCTUnwrap(items.firstIndex { $0["period"] as? String == period.rawValue })
			let models = try XCTUnwrap(items[index]["models"] as? [Object])
			items[index]["models"] = Array(models.prefix(count))
			periods["items"] = items
			scope["periods"] = periods
		}
	}

	@MainActor
	private func assertMixedCompositionGeometry(_ snapshot: WidgetDesktopSnapshotV1, spoken: String, language: String) throws {
		let medium = WidgetLayoutContract.canvas(.systemMedium)
		let mediumSize = CGSize(width: medium.width - 32, height: medium.height - 32)
		let sample = try renderMediumComposition(snapshot, size: mediumSize)
		XCTAssertEqual(sample.models.count, 4)
		assertSpokenReconciliation(sample, spoken: spoken, context: "\(language) mixed composition")
		try assertCompositionRows(sample.models, geometry: sample.geometry, size: mediumSize, keepsGaps: true,
			context: "\(language) mixed composition")

		let positive = try XCTUnwrap(sample.models.first { $0.value.tokens == 115 })
		let zero = try XCTUnwrap(sample.models.first { $0.value.tokens == 0 })
		let positiveTrack = try XCTUnwrap(sample.geometry[.compositionTrack(positive.id)]?.frame)
		let zeroTrack = try XCTUnwrap(sample.geometry[.compositionTrack(zero.id)]?.frame)
		let positiveFill = try XCTUnwrap(sample.geometry[.compositionFill(positive.id)]?.frame)
		XCTAssertGreaterThan(positiveFill.height, 1)
		// The track starts with the text above it, and only its outline is left out.
		XCTAssertEqual(positiveTrack.width, mediumSize.width, accuracy: 0.5)
		XCTAssertEqual(positiveFill.width, (positiveTrack.width - 2) / 2, accuracy: 1)
		XCTAssertEqual(sample.geometry[.compositionFill(zero.id)]?.frame.width ?? 0, 0, accuracy: 0.5)
		let image = try XCTUnwrap(NSBitmapImageRep(data: sample.png))
		let scale = CGFloat(image.pixelsWide) / mediumSize.width
		func rgb(_ point: CGPoint) throws -> NSColor {
			try XCTUnwrap(image.colorAt(x: Int((point.x * scale).rounded()), y: Int((point.y * scale).rounded()))?.usingColorSpace(.sRGB))
		}
		let tint = try rgb(CGPoint(x: positiveFill.midX, y: positiveFill.midY))
		let empty = try rgb(CGPoint(x: zeroTrack.minX + positiveFill.midX - positiveTrack.minX, y: zeroTrack.midY))
		let colorDistance = abs(tint.redComponent - empty.redComponent)
			+ abs(tint.greenComponent - empty.greenComponent)
			+ abs(tint.blueComponent - empty.blueComponent)
		XCTAssertGreaterThan(colorDistance, 0.2, "\(language): a half-filled track must look different from an empty one")

		for count in [1, 2, 3] {
			let context = "\(language) mixed composition, \(count) models"
			let short = try renderMediumComposition(shorteningComposition(snapshot, to: count), size: mediumSize)
			XCTAssertEqual(short.models.count, count, context)
			assertSpokenReconciliation(short, spoken: spoken, context: context)
			try assertCompositionRows(short.models, geometry: short.geometry, size: mediumSize, keepsGaps: true, context: context)
		}
	}

	private typealias MediumComposition = (
		models: [DesktopPresentationModelV1], lastLabel: String?,
		geometry: [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement], notes: [WidgetReconciliationPresentation], png: Data
	)

	@MainActor
	private func renderMediumComposition(
		_ snapshot: WidgetDesktopSnapshotV1, period: WidgetPeriod = .today, size: CGSize
	) throws -> MediumComposition {
		let composition = try readabilityModel(snapshot, kind: .composition, client: .opencode, period: period)
		let models = Array(try XCTUnwrap(composition.period?.models).prefix(4))
		let capture = WidgetReconciliationRenderCapture()
		let view = AgentDeckWidgetView(entry: composition.entry, familyOverride: .systemMedium)
			.environment(\.colorScheme, .light)
			.frame(width: size.width, height: size.height)
			.background(Color.white)
			.onPreferenceChange(WidgetReconciliationPreferenceKey.self) { capture.notes = $0 }
			.onPreferenceChange(WidgetUsageGeometryPreferenceKey.self) { capture.geometry = $0 }
		let png = try renderedViewPNG(view, size: size)
		return (models, models.last.map { composition.modelDisplay($0).text }, capture.geometry, capture.notes, png)
	}

	private func assertWidgetBounds(_ frames: [CGRect], size: CGSize, context: String) {
		let boundary = CGRect(origin: .zero, size: size).insetBy(dx: -0.5, dy: -0.5)
		for frame in frames {
			XCTAssertFalse(frame.isEmpty, "\(context): empty view \(frame)")
			XCTAssertTrue(boundary.contains(frame), "\(context): \(frame) is outside \(boundary)")
		}
		for (upper, lower) in zip(frames, frames.dropFirst()) {
			XCTAssertLessThanOrEqual(upper.maxY, lower.minY + 0.5, "\(context): \(upper) overlaps \(lower)")
		}
	}

	@MainActor
	private func assertOpenCodeObservationRendered(_ snapshot: WidgetDesktopSnapshotV1) throws {
		for language in ["en", "zh-Hans"] {
			try withWidgetLanguage(language) {
				for (kind, family) in [(AgentDeckWidgetKind.magnitude, WidgetFamily.systemLarge),
					(.clientComparison, .systemExtraLarge)] {
					let model = try readabilityModel(snapshot, kind: kind,
						client: kind == .magnitude ? .opencode : .all, period: .sevenDays)
					let size = WidgetLayoutContract.canvas(family)
					let capture = WidgetReconciliationRenderCapture()
					let view = AgentDeckWidgetView(entry: model.entry, familyOverride: family)
						.frame(width: size.width, height: size.height)
						.onPreferenceChange(WidgetUsageGeometryPreferenceKey.self) { capture.geometry = $0 }
					_ = try renderedViewPNG(view, size: size)
					let rendered = try XCTUnwrap(capture.geometry[.sourceObservation], "\(kind) \(language)")
					let expected = try XCTUnwrap(WidgetSourceObservationText.retained("2026-12-08T10:00:00Z", now: model.now))
					XCTAssertEqual(rendered.text, expected)
					XCTAssertTrue(expected.hasPrefix(language == "en" ? "Source observed " : "来源观测于 "))
					XCTAssertFalse(rendered.frame.isEmpty)
					if kind == .clientComparison {
						let openCode = try XCTUnwrap(capture.geometry[.comparisonRow("opencode")]?.frame)
						XCTAssertTrue(openCode.insetBy(dx: -0.5, dy: -0.5).contains(rendered.frame))
					}
				}
			}
		}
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
		XCTAssertEqual(comparison.rows.map(\.client), ["codex", "claude", "antigravity", "opencode"])
		let codex = try XCTUnwrap(comparison.rows[0].usage)
		XCTAssertEqual(codex.tokens, 1_440)
		XCTAssertEqual(codex.amount, .noEstimate)
		XCTAssertEqual(codex.coverage, .events(priced: 1, unpriced: 0))
		XCTAssertEqual(comparison.rows[1].usage?.tokens, 360)
		XCTAssertEqual(comparison.rows[2].readout, .unavailable(.periodsUnavailable))
		XCTAssertEqual(comparison.rows[3].readout, .unavailable(.missingClient))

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
		XCTAssertEqual(ClientComparisonText.trend(zeroWithCalls, period: .today).summary, WidgetCopy.text("Calls, no tokens"))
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
		XCTAssertEqual(comparison.rows.map(\.client), ["codex", "claude", "antigravity", "opencode"])
		XCTAssertEqual(comparison.rows.map(\.readout), [
			.unavailable(.ambiguousClient), .unavailable(.ambiguousPeriod), .unavailable(.missingClient), .unavailable(.missingClient),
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
		XCTAssertEqual(unavailableModel.comparison.rows.map(\.readout), Array(repeating: .unavailable(.usageUnavailable), count: 4))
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
	func testClientComparisonXLShowsFourRowsAtDefaultAndLargestTypeAndRejectsOtherFamilies() throws {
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
						.onPreferenceChange(WidgetUsageGeometryPreferenceKey.self) { capture.geometry = $0 }
					let png = try renderedViewPNG(view, size: size)
					XCTAssertEqual(capture.rows.map(\.accessibility.label), ["Codex", "Claude", "Antigravity", "OpenCode"])
					let rowIDs = ["codex", "claude", "antigravity", "opencode"]
					let rowFrames = try rowIDs.map { try XCTUnwrap(capture.geometry[.comparisonRow($0)]?.frame) }
					for (upper, lower) in zip(rowFrames, rowFrames.dropFirst()) {
						XCTAssertEqual(lower.minY - upper.maxY, 6, accuracy: 0.5)
					}
					if type == .large {
						let coverage = try XCTUnwrap(capture.geometry[.comparisonCoverage("codex")]?.frame)
						XCTAssertEqual(coverage.width, (size.width - 20 - 48) * 0.21, accuracy: 0.5)
					}
					try assertComparisonTrend(capture, client: "codex", hasChart: type == .large, context: "\(language) \(type)")
					let canvas = CGRect(origin: .zero, size: size).insetBy(dx: -1, dy: -1)
					for row in capture.rows { XCTAssertTrue(canvas.contains(row.frame), "\(language) \(type): \(row.frame)") }
					for (upper, lower) in zip(capture.rows, capture.rows.dropFirst()) { XCTAssertLessThan(upper.frame.maxY, lower.frame.minY) }
					let descriptors = capture.rows.map(\.accessibility.value)
					XCTAssertTrue(descriptors[0].contains(WidgetCopy.text("Comparison no estimate")))
					XCTAssertTrue(descriptors[0].contains(WidgetCopy.format("Above zero, displayed as %@", value: "0%")))
					XCTAssertTrue(descriptors[0].contains(WidgetCopy.text("Stale")))
					XCTAssertTrue(descriptors[1].contains("≈$3.25"))
					XCTAssertTrue(descriptors[1].contains(WidgetCopy.text("No trend data")))
					XCTAssertTrue(descriptors[2].contains(WidgetCopy.text("Snapshot has no entry for this client")))
					XCTAssertTrue(descriptors[3].contains(WidgetCopy.text("Snapshot has no entry for this client")))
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
				XCTAssertEqual(capture.rows.map(\.accessibility.label), ["Codex", "Claude", "Antigravity", "OpenCode"], language)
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
	var geometry: [WidgetUsageGeometryRole: WidgetUsageGeometryMeasurement] = [:]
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
		XCTAssertEqual(fixture.coverageLabel(bundle: english), "Coverage · 1 mapped · 2 unpriced")
		XCTAssertEqual(fixture.coverageLabel(bundle: chinese), "计价覆盖 · 映射 1 · 未计价 2")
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
		XCTAssertEqual(zh.note, "成本仍然可见地不完整")
		let unmapped = try identityPricing(priced: 3, unpriced: 1, identifiers: ["codex-auto-review"])
		for bundle in [english, chinese] {
			XCTAssertEqual(unmapped.coverageLabel(bundle: bundle), bundle == english ? "Pricing coverage" : "计价覆盖")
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
		XCTAssertEqual(multi.coverageLabel(bundle: english), "Coverage · 2 mapped · 3 unpriced")
		XCTAssertEqual(trimmed.lines.map(\.id), [.interval(relay, "relay-A"), .remainder(relay)])
		XCTAssertEqual(trimmed.more, "2 more mappings · 2 more unpriced")

		let complete = try identityPricing(priced: 7, unpriced: 0,
			mapped: [steady, identityGroups(relay, [dual, identityGroup("gpt-5.4", rule: "relay-A", calls: 2, priced: 2)])])
		let completeBasis = complete.basis(rows: 4, bundle: english)
		XCTAssertEqual(complete.coverageLabel(bundle: english), "Coverage · 2 mapped")
		XCTAssertEqual(complete.coverageLabel(bundle: chinese), "计价覆盖 · 映射 2")
		let legacyComplete = try identityPricing(priced: 7, unpriced: 0)
		for bundle in [english, chinese] {
			XCTAssertEqual(legacyComplete.coverageLabel(bundle: bundle), bundle == english ? "Pricing coverage" : "计价覆盖")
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
			XCTAssertTrue(lines.contains { $0 == "100%" || $0.hasSuffix(" 100%") }, "\(lines)")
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
		let contextLabels = ["Attribution", "Determinable", "Inferred", "Unattributed", "Updated now", "Today"]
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
			let prefix = chinese ? "计价覆盖" : "Coverage"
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
