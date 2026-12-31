import AppKit
import XCTest
@testable import AgentDeck
@_spi(DesktopApp) @testable import AgentDeckShared

/// The App's own flag encoder in front of the isolated acceptance helper,
/// which finds only counting stand-ins for the client programs. The number of
/// queries is read from what those programs were started with.
final class ResidentQuotaActionFixture: Sendable {
	/// What the helper decided for one quota refresh.
	struct Refresh: Equatable, Sendable {
		let flags: [String]
		/// Nil for a client that was read or needed no query.
		let gates: [String: String?]
	}

	private struct Transport: EmbeddedHelperProcess {
		let stateRoot: String
		let refreshes: ReportedRefreshes

		func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
			let output = try await FoundationEmbeddedHelperProcess().run(executableURL: executableURL,
				arguments: ["--state-dir", stateRoot] + arguments, environment: environment, timeout: timeout)
			if let command = arguments.firstIndex(of: "quota-refresh") { refreshes.add(Array(arguments[(command + 1)...]), output.stdout) }
			return output
		}
	}

	private final class ReportedRefreshes: @unchecked Sendable {
		private struct Envelope: Decodable { let data: DesktopQuotaRefreshResultV1 }
		private let lock = NSLock()
		private var reported = [Refresh]()

		func add(_ flags: [String], _ output: Data) {
			let gates = (try? JSONDecoder().decode(Envelope.self, from: output))?.data.gateReasons
			lock.withLock { reported.append(Refresh(flags: flags, gates: gates ?? ["": "no readable report"])) }
		}

		func take() -> [Refresh] {
			lock.withLock { defer { reported = [] }; return reported }
		}
	}

	private let home: URL
	private let refreshes = ReportedRefreshes()
	let runner: EmbeddedHelperRunner

	/// `base` holds the helper as `AgentDeck.app/Contents/Helpers/agentdeck`.
	init(base: URL, usage: URL) throws {
		let home = base.appendingPathComponent(UUID().uuidString, isDirectory: true)
		self.home = home
		let fm = FileManager.default
		try fm.createDirectory(at: home, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
		for path in ["bin", "account", ".claude", ".gemini/antigravity-cli"] {
			try fm.createDirectory(at: home.appendingPathComponent(path), withIntermediateDirectories: true)
		}
		for path in [".claude/settings.json", ".gemini/antigravity-cli/settings.json"] {
			try Data("{}".utf8).write(to: home.appendingPathComponent(path))
		}
		try fm.copyItem(at: usage, to: home.appendingPathComponent("usage.json"))
		// A query held for longer than any test waits gives up with an error of
		// its own, so that it cannot pass for one that was released.
		let hold = #"""
		hold() {
			[ -e "$HOME/hold" ] || return 0
			: > "$HOME/holding"
			n=0
			while [ -e "$HOME/hold" ]; do
				n=$((n+1))
				[ "$n" -le 200 ] || { : > "$HOME/overrun"; /bin/rm -f "$HOME/holding"; exit 19; }
				/bin/sleep 0.1
			done
			/bin/rm -f "$HOME/holding"
		}
		"""#
		let scripts = [
			"claude": #"""
			printf '%s\n' "$*" >> "$HOME/claude.log"
			case "$*" in
			'auth status --json') /bin/cat "$HOME/auth.json" ;;
			'-p /usage')
				[ ! -e "$HOME/fail" ] || exit 19
				hold
				at() { TZ=UTC /bin/date -v"$1" '+%b %-d at %-I:%M%p' | /usr/bin/sed 's/AM$/am/;s/PM$/pm/'; }
				echo "Current session: $(/bin/cat "$HOME/used")% used · resets $(at +2H) (UTC)"
				echo "Current week (all models): 30% used · resets $(at +3d) (UTC)" ;;
			*) exit 19 ;;
			esac
			"""#,
			"agy": #"""
			printf '%s\n' "$*" >> "$HOME/agy.log"
			case "$*" in
			--version) echo '1.5.26' ;;
			'usage --json')
				[ ! -e "$HOME/fail" ] || exit 19
				hold
				/bin/cat "$HOME/usage.json" ;;
			*) exit 19 ;;
			esac
			"""#,
		]
		for (name, script) in scripts {
			let path = home.appendingPathComponent("bin/" + name)
			try Data("#!/bin/sh\n\(hold)\n\(script)".utf8).write(to: path)
			try fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: path.path)
			try Data().write(to: home.appendingPathComponent(name + ".log"))
		}
		let account = home.appendingPathComponent("account")
		runner = EmbeddedHelperRunner(appBundleURL: base.appendingPathComponent("AgentDeck.app"),
			process: Transport(stateRoot: home.appendingPathComponent("state").path, refreshes: refreshes),
			environment: ["HOME": home.path, "PATH": home.appendingPathComponent("bin").path,
				"AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": account.path],
			ownershipSession: NativeOwnershipSession(accountHome: { account }))
		try signInClaude(as: "alice", used: 80)
	}

	func remove() { try? FileManager.default.removeItem(at: home) }

	/// `used` is what this account's own usage query answers.
	func signInClaude(as name: String, used: Int) throws {
		try Data("\(used)".utf8).write(to: home.appendingPathComponent("used"))
		try JSONSerialization.data(withJSONObject: ["loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty",
			"email": name + "@example.test", "orgId": "synthetic-" + name, "orgName": "Example", "subscriptionType": "pro"])
			.write(to: home.appendingPathComponent("auth.json"))
	}

	/// `hold` keeps every usage query running for up to twenty seconds, `fail`
	/// ends it with an error.
	func set(_ switchName: String, _ on: Bool) throws {
		let path = home.appendingPathComponent(switchName)
		if on { try Data().write(to: path) } else { try FileManager.default.removeItem(at: path) }
	}

	/// A held query is running: neither released nor over by itself.
	var isHolding: Bool { exists("holding") && exists("hold") && !exists("overrun") }

	/// A helper has looked at this client's marker, or queried the client.
	func hasMarker(_ client: String) -> Bool { exists("state/quota-query-\(client).lock") }

	private func exists(_ path: String) -> Bool { FileManager.default.fileExists(atPath: home.appendingPathComponent(path).path) }

	/// The finished quota refreshes since the last call.
	func takeRefreshes() -> [Refresh] { refreshes.take() }

	func command(_ arguments: [String]) async throws {
		let output = try await Transport(stateRoot: home.appendingPathComponent("state").path, refreshes: refreshes).run(
			executableURL: runner.embeddedHelperURL(), arguments: ["--format", "json"] + arguments,
			environment: ["HOME": home.path, "PATH": home.appendingPathComponent("bin").path,
				"AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": home.appendingPathComponent("account").path], timeout: .seconds(15))
		guard output.exitStatus == 0 else { throw HelperExecutionError.nonZeroExit(output.exitStatus) }
	}

	func read(_ clients: String, _ on: Bool = true) async throws {
		try await command(["desktop", "quota-settings", "--clients", clients, "--reading", on ? "on" : "off"])
	}

	func calls(_ client: String) throws -> [String] {
		try String(contentsOf: home.appendingPathComponent(client + ".log"), encoding: .utf8).split(separator: "\n").map(String.init)
	}

	/// The programs' starts since the last call, one list for each client.
	func takeCalls() throws -> [[String]] {
		try ["claude", "agy"].map { client in
			let started = try calls(client)
			try Data().write(to: home.appendingPathComponent(client + ".log"))
			return started
		}
	}
}

@MainActor
final class ResidentRefreshActionTests: XCTestCase {
	private static let claudeQuery = ["auth status --json", "-p /usage"]
	private static let retained = ["usage --json"]
	/// Without a quota section of its own: every reading shown below came
	/// from the helper under test.
	private static let data = WireFixture.envelope().replacingSubscription(.unavailable)

	/// The five ways to use the refresh control, in the App's own dispatch.
	private enum Action: CaseIterable {
		case action, keyboard, performClick, pointer, press
		var ownsAntigravity: Bool { self == .pointer || self == .press }
	}

	private struct Surface {
		let fixture: ResidentQuotaActionFixture
		let model: MenuBarViewModel
		let host: StubDesktopHost
		let store: AppGroupSnapshotStore
		let popover: ProviderSwitchPopoverTests.Fixture
		let button: NSButton
		let nativeAction: Selector
	}

	private func surface(reading clients: String) async throws -> Surface {
		let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
			.deletingLastPathComponent().deletingLastPathComponent()
		let fixture = try ResidentQuotaActionFixture(base: RefreshEntryProcess.nativeFixtureRoot(),
			usage: repo.appendingPathComponent("internal/quota/testdata/antigravity/usage-1.5.26.json"))
		addTeardownBlock { fixture.remove() }
		try await fixture.command(["provider", "use", "official", "--client", "claude", "--no-shell-setup"])
		try await fixture.read(clients)
		_ = try fixture.takeCalls()
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		addTeardownBlock { try? FileManager.default.removeItem(at: directory) }
		let store = AppGroupSnapshotStore(directoryURL: directory)
		let host = StubDesktopHost(behavior: .envelope(Self.data))
		let model = await makeModel(host: host, snapshotStore: store, quotaRefresher: fixture.runner)
		// Data first and without a quota action, so every query below belongs
		// to the entry under test.
		try await fixture.read(clients, false)
		await model.coordinator.requestFullRefresh(trigger: .startup)
		try await fixture.read(clients)
		XCTAssertEqual(try fixture.takeCalls(), [[], []], "a disabled startup check queried a client")
		let popover = try ProviderSwitchPopoverTests.Fixture(model: model)
		addTeardownBlock { @MainActor in popover.close() }
		try popover.show()
		let button = try XCTUnwrap(refreshButton(in: popover.hosting))
		return Surface(fixture: fixture, model: model, host: host, store: store, popover: popover, button: button,
			nativeAction: try XCTUnwrap(button.action))
	}

	/// Uses the control once and returns when the Widget publication of its
	/// round is over, or its failure is shown. It does not wait for the refresh
	/// loop to end: the next action has to work without that.
	private func perform(_ action: Action, on surface: Surface, failing: Bool = false, within limit: Duration = .seconds(20)) async throws {
		let coordinator = surface.model.coordinator
		let before = surface.host.refreshCount
		let end = ContinuousClock.now + limit
		func left() -> Duration { ContinuousClock.now.duration(to: end) }
		func release() {
			surface.host.behavior = failing ? .failure(HelperExecutionError.timedOut) : .envelope(Self.data)
			surface.host.resume()
		}
		surface.host.behavior = failing ? .suspendedFailure(HelperExecutionError.timedOut) : .suspendedEnvelope(Self.data)
		defer { release() }
		switch action {
		case .action: XCTAssertTrue(NSApp.sendAction(surface.nativeAction, to: surface.button.target, from: surface.button))
		case .keyboard: XCTAssertTrue(NSApp.sendAction(NSSelectorFromString("keyboardRefresh"), to: surface.model, from: nil))
		case .performClick: surface.button.performClick(nil)
		case .press: XCTAssertTrue(surface.button.accessibilityPerformPress())
		case .pointer:
			let button = surface.button
			let window = try XCTUnwrap(button.window)
			let point = button.convert(NSPoint(x: button.bounds.midX, y: button.bounds.midY), to: nil)
			func event(_ type: NSEvent.EventType) throws -> NSEvent {
				try XCTUnwrap(NSEvent.mouseEvent(with: type, location: point, modifierFlags: [],
					timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
					context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
			}
			NSApp.postEvent(try event(.leftMouseUp), atStart: true)
			button.mouseDown(with: try event(.leftMouseDown))
		}
		// A round reads its data after its quota has been queried and published.
		// So whatever is published once the held data goes on belongs to it.
		try await wait(left(), "\(action): its data round to start") { surface.host.refreshCount > before }
		XCTAssertTrue(surface.model.isRefreshing, "\(action)")
		let earlier = coordinator.widgetPublication
		release()
		if failing {
			try await wait(left(), "\(action): its failure to show") {
				if case .failed = coordinator.fullAttempt { return true }
				return false
			}
		} else {
			try await wait(left(), "\(action): its Widget publication, still \(earlier)") { coordinator.widgetPublication != earlier }
			guard case .succeeded = coordinator.widgetPublication else {
				return XCTFail("\(action): the Widget publication ended as \(coordinator.widgetPublication)")
			}
		}
		try await wait(left(), "\(action): the button to be usable again") { !surface.model.isRefreshing && surface.button.isEnabled }
		XCTAssertEqual(surface.host.refreshCount, before + 1, "\(action)")
	}

	/// What one action published: the core's revision and, for each client,
	/// the identity of the Widget batch.
	private struct Publication {
		let revision: Int64
		let batches: [String: UInt64]

		func replaces(_ previous: Self) -> Bool {
			revision > previous.revision && batches.keys == previous.batches.keys
				&& batches.allSatisfy { client, batch in previous.batches[client].map { batch > $0 } == true }
		}
	}

	/// The Widget batch of each client was made from the very delivery that the
	/// menu bar shows, and both name that client's own source.
	private func checkPublication(_ surface: Surface, _ name: String,
	                              clients: Set<String> = ["claude", "antigravity"]) throws -> Publication {
		let shown = try XCTUnwrap(surface.model.coordinator.latestSnapshot).data.subscription
		let projection = try XCTUnwrap(shown.projection.value, name)
		let stored = try surface.store.read().subscription
		let receipts = try surface.store.quotaState().receipts
		let sources: [String: DesktopQuotaSourceV1] = ["claude": .claudeUsageProse, "antigravity": .antigravityQuota]
		XCTAssertEqual(Set(shown.clients.filter { !$0.windows.isEmpty }.map(\.client)), clients, name)
		var batches = [String: UInt64]()
		for client in shown.clients where !client.windows.isEmpty {
			let source = sources[client.client]
			XCTAssertEqual(client.source, source, name)
			let widget = try XCTUnwrap(stored.clients.first { $0.client == client.client }, name)
			XCTAssertEqual(widget.source, source, name)
			XCTAssertEqual(client.windows.map(\.source), client.windows.map { _ in source }, name)
			XCTAssertEqual(widget.windows.map(\.source), client.windows.map(\.source), name)
			XCTAssertEqual(widget.windows.map(\.observedAt), client.windows.map(\.observedAt), name)
			XCTAssertEqual(widget.windows.map(\.usedPercent), client.windows.map(\.usedPercent), name)
			let delivery = try XCTUnwrap(client.delivery, name)
			let receipt = try XCTUnwrap(receipts.clients[client.client], name)
			XCTAssertTrue(receipt.allowed, name)
			XCTAssertEqual([receipt.position.epoch, receipt.position.revision, receipt.generation, receipt.sequence],
				[projection.coreEpoch, projection.revision, delivery.generation, delivery.sequence], "\(name): \(client.client)")
			batches[client.client] = receipt.publicationID
		}
		return Publication(revision: projection.revision, batches: batches)
	}

	func testEveryActionQueriesOnlyWhatItsSourceMay() async throws {
		let surface = try await surface(reading: "claude,antigravity")
		// Due: a check queries both clients once.
		await surface.model.coordinator.requestQuotaRefresh(manual: false)
		XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, ["--version", "usage --json"]])
		var last = try checkPublication(surface, "due")
		// Not due: none.
		await surface.model.coordinator.requestQuotaRefresh(manual: false)
		XCTAssertEqual(try surface.fixture.takeCalls(), [[], []])
		XCTAssertEqual(surface.host.refreshCount, 1, "a quota check must not refresh data")
		for action in Action.allCases {
			try await perform(action, on: surface)
			XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, action.ownsAntigravity ? Self.retained : []], "\(action)")
			let next = try checkPublication(surface, "\(action)")
			XCTAssertTrue(next.replaces(last), "\(action): \(last) stayed after \(next)")
			last = next
		}
	}

	func testDisabledReadingLeavesEveryActionWithoutAQuery() async throws {
		let surface = try await surface(reading: "claude,antigravity")
		try await surface.fixture.read("claude,antigravity", false)
		await surface.model.coordinator.requestQuotaRefresh(manual: false)
		for action in Action.allCases { try await perform(action, on: surface) }
		XCTAssertEqual(try surface.fixture.takeCalls(), [[], []])
	}

	func testButtonDuringAQuerySettlesBeforeItEndsAndQueriesNothingAfterwards() async throws {
		let surface = try await surface(reading: "antigravity")
		var last: Publication?
		// First a check of this App, then a command the App knows nothing about.
		for action in [Action.pointer, .press] {
			try surface.fixture.set("hold", true)
			let holder = Task {
				if action == .pointer { await surface.model.coordinator.requestQuotaRefresh(manual: false) }
				else { _ = await surface.fixture.runner.refreshExplicitQuota() }
			}
			try await wait { surface.fixture.isHolding }
			_ = surface.fixture.takeRefreshes()
			try await perform(action, on: surface, within: .seconds(8))
			let settled = surface.fixture.takeRefreshes()
			XCTAssertEqual(settled.map(\.flags), [["--manual"]], "\(action)")
			XCTAssertEqual(settled.first?.gates["antigravity"], "busy", "\(action)")
			XCTAssertEqual(try surface.fixture.takeCalls(), [[], action == .pointer ? ["--version", "usage --json"] : Self.retained],
				"\(action) started a query of its own")
			XCTAssertTrue(surface.fixture.isHolding, "\(action) settled only after the running query")
			try surface.fixture.set("hold", false)
			await holder.value
			XCTAssertEqual(surface.fixture.takeRefreshes().map { $0.gates["antigravity"] }, [.some(nil)], "\(action): the held query failed")
			XCTAssertEqual(try surface.fixture.takeCalls(), [[], []], "\(action) queried after the release")
			// The command publishes nothing, so its reading shows with the next check.
			await surface.model.coordinator.requestQuotaRefresh(manual: false)
			XCTAssertEqual(try surface.fixture.takeCalls(), [[], []], "\(action): the check was not due")
			let next = try checkPublication(surface, "\(action)", clients: ["antigravity"])
			if let last { XCTAssertTrue(next.replaces(last), "\(action)") }
			last = next
		}
	}

	func testButtonDuringAnotherClientsQueryStillQueriesTheRest() async throws {
		let surface = try await surface(reading: "claude,antigravity")
		try surface.fixture.set("hold", true)
		// A refresh without the button's right to Antigravity.
		let holder = Task { _ = await surface.fixture.runner.refreshQuota(manual: true) }
		try await wait { surface.fixture.isHolding }
		XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, []])
		XCTAssertFalse(surface.fixture.hasMarker("antigravity"))
		_ = surface.fixture.takeRefreshes()
		let button = Task { try await perform(.press, on: surface) }
		// The helper looks at Claude first: from here on that decision is made.
		try await wait { surface.fixture.hasMarker("antigravity") }
		XCTAssertEqual(try surface.fixture.takeCalls(), [[], []], "queried without the write lock")
		XCTAssertEqual(surface.fixture.takeRefreshes(), [])
		XCTAssertTrue(surface.fixture.isHolding)
		try surface.fixture.set("hold", false)
		await holder.value
		try await button.value
		XCTAssertEqual(try surface.fixture.takeCalls(), [[], ["--version", "usage --json"]])
		let refreshes = surface.fixture.takeRefreshes()
		XCTAssertEqual(refreshes.map(\.flags), [["--legacy-manual"], ["--manual"]])
		XCTAssertEqual(refreshes.map { $0.gates["claude"] }, [.some(nil), "busy"])
		XCTAssertEqual(refreshes.last?.gates["antigravity"], .some(nil))
		_ = try checkPublication(surface, "the rest")
	}

	func testFailureIsOneAttemptAndTheNextActionIsANewOne() async throws {
		let surface = try await surface(reading: "claude,antigravity")
		try await perform(.pointer, on: surface)
		XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, ["--version", "usage --json"]])
		let before = try checkPublication(surface, "before")
		try surface.fixture.set("fail", true)
		for action in [Action.press, .performClick] {
			// The data round fails as well; neither failure repeats a query.
			try await perform(action, on: surface, failing: true)
			XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, action.ownsAntigravity ? Self.retained : []], "\(action)")
		}
		try surface.fixture.set("fail", false)
		try await perform(.press, on: surface)
		XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, Self.retained])
		XCTAssertTrue(try checkPublication(surface, "after").replaces(before))
	}

	func testAccountSwitchKeepsEachActionsRights() async throws {
		let surface = try await surface(reading: "claude,antigravity")
		try await perform(.pointer, on: surface)
		_ = try surface.fixture.takeCalls()
		_ = try checkPublication(surface, "the first account")
		XCTAssertEqual(try claude(surface).windows.first?.usedPercent, 80)
		// Another account signs in and its first reading fails: the figures
		// of the first account are withdrawn, not kept as the last known.
		try surface.fixture.signInClaude(as: "bob", used: 20)
		try surface.fixture.set("fail", true)
		try await perform(.keyboard, on: surface)
		XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, []])
		_ = try checkPublication(surface, "after the switch", clients: ["antigravity"])
		XCTAssertEqual(try claude(surface).quotaContext.value?.reason, .contextChanged)
		try surface.fixture.set("fail", false)
		try await perform(.press, on: surface)
		XCTAssertEqual(try surface.fixture.takeCalls(), [Self.claudeQuery, Self.retained])
		_ = try checkPublication(surface, "the new account")
		XCTAssertEqual(try claude(surface).windows.first?.usedPercent, 20)
	}

	private func claude(_ surface: Surface) throws -> DesktopSubscriptionClientV1 {
		let shown = try XCTUnwrap(surface.model.coordinator.latestSnapshot).data.subscription
		return try XCTUnwrap(shown.clients.first { $0.client == "claude" })
	}

	private func wait(_ limit: Duration = .seconds(15), _ event: String = "the fixture", file: StaticString = #filePath, line: UInt = #line,
	                  for condition: () throws -> Bool) async throws {
		let deadline = ContinuousClock.now + limit
		while try !condition() {
			guard ContinuousClock.now < deadline else {
				XCTFail("still waiting for \(event)", file: file, line: line)
				throw HelperExecutionError.timedOut
			}
			try await Task.sleep(for: .milliseconds(10))
		}
	}

	private func refreshButton(in view: NSView) -> NSButton? {
		if let button = view as? NSButton, button.identifier?.rawValue.hasPrefix("menubar.refresh.") == true {
			return button
		}
		return view.subviews.lazy.compactMap { self.refreshButton(in: $0) }.first
	}
}
