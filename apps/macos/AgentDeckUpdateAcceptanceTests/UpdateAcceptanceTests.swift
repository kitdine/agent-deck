import AppKit
import CoreGraphics
import XCTest

private enum AcceptanceSystemPrompt {
	static let notifications = "com.apple.UserNotificationCenter"
	private static let hosts: Set = [
		notifications, "com.apple.CoreServicesUIAgent", "com.apple.SecurityAgent", "com.apple.LocalAuthentication.UIAgent",
	]

	static func shouldInspect(_ bundleID: String, pid: Int32, visiblePIDs: Set<Int32>) -> Bool {
		hosts.contains(bundleID) && visiblePIDs.contains(pid)
	}

	static var pythonHeading: NSPredicate {
		NSPredicate(
			format: "label MATCHES %@ OR title MATCHES %@ OR value MATCHES %@",
			argumentArray: Array(repeating: "Allow [“\"]Python[”\"] to find devices on\\s+local networks\\?", count: 3)
		)
	}

	static var denyButton: NSPredicate {
		NSPredicate(
			format: "label IN %@ OR title IN %@ OR value IN %@",
			argumentArray: Array(repeating: ["Don’t Allow", "Don't Allow"], count: 3)
		)
	}

	static func canDeny(_ bundleID: String, headings: Int, buttons: Int, actionable: Bool) -> Bool {
		bundleID == notifications && headings == 1 && buttons == 1 && actionable
	}
}

/// The hands of the Sparkle update acceptance. It performs one interface action
/// at a time for scripts/sparkle_update_acceptance.py, which owns the scenarios,
/// the observations, and every verdict. It runs only from
/// scripts/test-sparkle-update-acceptance.sh on a GitHub-hosted runner.
@MainActor
final class UpdateAcceptanceTests: XCTestCase {
	private struct Command: Decodable {
		let id: Int
		let action: String
		var timeout: Double?
		var duration: Double?
		var path: String?
		var arguments: [String]?
		var choose: String?
		var screenshot: String?
		var window: String?
		var button: String?
		var text: String?
		var label: String?
		var on: Bool?
		var name: String?
	}

	private struct ActionFailure: Error, CustomStringConvertible {
		let description: String
		init(_ description: String) { self.description = description }
	}

	private var app: XCUIApplication?
	private var targetBundleID: String?
	private var systemEvents: [String] = []

	override func setUp() async throws {
		continueAfterFailure = false
	}

	func testPerformScenarioActions() async throws {
		let environment = ProcessInfo.processInfo.environment
		guard environment["GITHUB_ACTIONS"] == "true", environment["RUNNER_ENVIRONMENT"] == "github-hosted" else {
			XCTFail("The update acceptance runs only on a GitHub-hosted runner.")
			return
		}
		let address = try XCTUnwrap(environment["AGENTDECK_ACCEPTANCE_BRIDGE"].flatMap(URL.init(string:)))
		XCTAssertEqual(address.host, "127.0.0.1")

		var performed = 0
		while true {
			let (data, _) = try await URLSession.shared.data(from: address)
			let command = try JSONDecoder().decode(Command.self, from: data)
			if command.action == "idle" { continue }
			var answer: [String: Any] = ["id": command.id, "ok": true]
			do {
				answer["value"] = try perform(command)
			} catch {
				answer["ok"] = false
				answer["error"] = String(describing: error)
				print("Acceptance UI action \(command.id) \(command.action): \(error)")
				attachDiagnostics("failed-action-\(command.id)")
			}
			answer["events"] = systemEvents
			systemEvents.removeAll()
			var request = URLRequest(url: address)
			request.httpMethod = "POST"
			request.httpBody = try JSONSerialization.data(withJSONObject: answer)
			_ = try await URLSession.shared.data(for: request)
			performed += 1
			if command.action == "finish" { break }
		}
		XCTAssertGreaterThan(performed, 1, "The scenario asked for no action.")
	}

	private func perform(_ command: Command) throws -> Any {
		let timeout = command.timeout ?? 60
		switch command.action {
		case "ready":
			try checkSystemDialogs()
			return true
		case "finish":
			return true
		case "launch":
			let url = URL(fileURLWithPath: try required(command.path)).resolvingSymlinksInPath()
			let bundleID = try XCTUnwrap(Bundle(url: url)?.bundleIdentifier)
			guard NSRunningApplication.runningApplications(withBundleIdentifier: bundleID).isEmpty else {
				throw ActionFailure("refusing to launch over an existing \(bundleID) process")
			}
			let application = XCUIApplication(url: url)
			application.launchArguments = command.arguments ?? []
			targetBundleID = bundleID
			application.launch()
			app = application
			let launched = NSRunningApplication.runningApplications(withBundleIdentifier: bundleID)
			guard launched.count == 1, let process = launched.first,
			      process.bundleURL?.resolvingSymlinksInPath().path == url.path else {
				throw ActionFailure("launch did not produce exactly one process from \(url.path)")
			}
			return Int(process.processIdentifier)
		case "status-item":
			_ = try statusItem(timeout: timeout)
			return true
		case "menu":
			return try menu(choose: command.choose, screenshot: command.screenshot)
		case "wait":
			return try wait(for: targets(command), timeout: timeout)
		case "absent":
			let elements = try targets(command)
			if let duration = command.duration {
				try assertAbsent(elements, for: duration)
			} else {
				for (kind, element) in elements where !element.waitForNonExistence(timeout: 5) {
					throw ActionFailure("still present: \(kind)")
				}
			}
			return true
		case "front":
			// Hittable means no other window covers it.
			let (_, element) = try XCTUnwrap(targets(command).first)
			guard element.waitForExistence(timeout: timeout), element.isHittable else {
				throw ActionFailure("not in front")
			}
			return true
		case "background":
			// Another App in front is the control for a later "frontmost".
			let finder = "com.apple.finder"
			XCUIApplication(bundleIdentifier: finder).activate()
			let deadline = Date(timeIntervalSinceNow: 10)
			while NSWorkspace.shared.frontmostApplication?.bundleIdentifier != finder {
				guard Date() < deadline else { throw ActionFailure("Finder did not come to the front") }
				RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.2))
			}
			return true
		case "frontmost":
			RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.2))
			return Int(NSWorkspace.shared.frontmostApplication?.processIdentifier ?? 0)
		case "click":
			let app = try running()
			let button = try required(command.button)
			if let window = command.window {
				try click(button, in: app.windows.matching(identifier: window), scope: window, timeout: timeout)
			} else {
				let heading = try required(command.text)
				// The permission and error panels have no stable window identifier.
				// Use their heading, with a fallback for panels exposed as dialogs.
				try click(button, in: app.windows.containing(.staticText, identifier: heading),
				          dialogs: app.dialogs.containing(.staticText, identifier: heading),
				          scope: heading, timeout: timeout)
			}
			return true
		case "close":
			let scope = try required(command.window)
			let windows = try running().windows.matching(identifier: scope)
			try click(XCUIIdentifierCloseWindow, in: windows, scope: scope, timeout: timeout)
			return true
		case "toggle":
			return try toggle(required(command.label), in: required(command.window), on: required(command.on), timeout: timeout)
		case "screenshot":
			let name = try required(command.name)
			if name.hasPrefix("failed-") {
				attachDiagnostics(name)
			} else {
				attachScreenshot(name)
			}
			return true
		default:
			throw ActionFailure("unknown action \(command.action)")
		}
	}

	private func required<Value>(_ value: Value?) throws -> Value {
		guard let value else { throw ActionFailure("missing argument") }
		return value
	}

	private func running() throws -> XCUIApplication {
		guard let app, app.state != .notRunning else { throw ActionFailure("the App is not running") }
		return app
	}

	/// An LSUIElement App has no menu bar of its own; its status item is the one
	/// element it puts there.
	private func statusItem(timeout: Double = 20) throws -> XCUIElement {
		// The product has no AX identifier here; health badges extend the label.
		let predicate = NSPredicate(format: "label == %@ OR label BEGINSWITH %@", "AgentDeck", "AgentDeck — ")
		let query = try running().statusItems.matching(predicate)
		guard query.firstMatch.waitForExistence(timeout: timeout), query.count == 1 else {
			throw ActionFailure("status item: \(describe(query)); all App status items: \(describe(try running().statusItems))")
		}
		return query.element
	}

	/// Opens the status item's menu and returns its titles, choosing one if asked.
	private func menu(choose: String?, screenshot: String?) throws -> [String] {
		let item = try statusItem()
		try checkSystemDialogs()
		item.rightClick()
		let app = try running()
		// AppKit exposes the actions as AX identifiers. The hidden main menu
		// has the same titles but uses terminate: and openSettings.
		let query = app.menus.containing(.menuItem, identifier: "quit")
		_ = query.firstMatch.waitForExistence(timeout: 10)
		let menus = query.allElementsBoundByIndex.filter { $0.children(matching: .menuItem)["quit"].exists }
		guard menus.count == 1, let menu = menus.first else {
			throw ActionFailure("expected the open status menu: \(menus.count) direct candidates; \(describe(query))")
		}
		let items = menu.children(matching: .menuItem)
		let quit = items.matching(NSPredicate(format: "identifier == %@", "quit"))
		guard quit.count == 1, quit.element.isHittable else {
			throw ActionFailure("status menu Quit: \(describe(quit))")
		}
		let updates = items.matching(NSPredicate(format: "identifier == %@", "checkForUpdates"))
		let titles = updates.allElementsBoundByIndex.filter(\.isHittable).map(\.title)
		if let screenshot { attachScreenshot(screenshot) }
		guard let choose else {
			app.typeKey(.escape, modifierFlags: [])
			return titles
		}
		let actions = ["Quit AgentDeck": "quit", "Settings…": "showSettings",
			       "Check for Updates…": "checkForUpdates", "Update Available…": "checkForUpdates"]
		guard let action = actions[choose] else { throw ActionFailure("unsupported menu choice \(choose)") }
		let choices = items.matching(NSPredicate(format: "identifier == %@ AND title == %@", action, choose))
		guard choices.count == 1, choices.element.isHittable, choices.element.isEnabled else {
			let detail = describe(choices)
			app.typeKey(.escape, modifierFlags: [])
			throw ActionFailure("status menu \(choose); shown: \(titles); \(detail)")
		}
		try checkSystemDialogs()
		print("Status menu: \(choose) [\(action)]")
		choices.element.click()
		return titles
	}

	private func targets(_ command: Command) throws -> [(String, XCUIElement)] {
		let app = try running()
		var found = [(String, XCUIElement)]()
		if let window = command.window { found.append(("window", app.windows[window].firstMatch)) }
		if let text = command.text { found.append(("text", app.staticTexts[text].firstMatch)) }
		if let button = command.button { found.append(("button", app.buttons[button].firstMatch)) }
		guard !found.isEmpty else { throw ActionFailure("nothing to look for") }
		return found
	}

	/// The kind of the first target to appear.
	private func wait(for targets: [(String, XCUIElement)], timeout: Double) throws -> String {
		let deadline = Date(timeIntervalSinceNow: timeout)
		repeat {
			if let (kind, _) = targets.first(where: { $0.1.exists }) { return kind }
			RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.5))
		} while Date() < deadline
		throw ActionFailure("not found within \(Int(timeout)) seconds")
	}

	private func click(_ identifier: String, in windows: XCUIElementQuery, dialogs: XCUIElementQuery? = nil,
	                   scope: String, timeout: Double) throws {
		func panels() -> [XCUIElement] {
			let matches = windows.allElementsBoundByIndex
			return matches.isEmpty ? dialogs?.allElementsBoundByIndex ?? [] : matches
		}
		let deadline = ProcessInfo.processInfo.systemUptime + timeout
		repeat {
			try checkSystemDialogs()
			let matches = panels()
			if matches.count == 1, let panel = matches.first {
				let buttons = panel.buttons.matching(identifier: identifier)
				if buttons.count == 1 {
					let button = buttons.element
					if button.isEnabled && button.isHittable {
						button.click()
						return
					}
				}
			}
			RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.25))
		} while ProcessInfo.processInfo.systemUptime < deadline
		let locations = panels().map { panel in
			"\(panel.debugDescription) -> \(describe(panel.buttons.matching(identifier: identifier)))"
		}
		throw ActionFailure("button \(identifier) in \(scope): \(locations.count) matching panels; \(locations.joined(separator: "; "))")
	}

	private func describe(_ query: XCUIElementQuery) -> String {
		let matches = query.allElementsBoundByIndex
		return "\(matches.count) matches: \(matches.map(\.debugDescription).joined(separator: "; "))"
	}

	/// Never grant a permission or dismiss another prompt. A previous runner
	/// left Python's local-network request over Sparkle's controls.
	private func checkSystemDialogs() throws {
		guard let onScreen = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID)
			as? [[String: Any]] else {
			throw ActionFailure("could not inspect visible system prompt windows")
		}
		let visiblePIDs = Set(onScreen.compactMap { ($0[kCGWindowOwnerPID as String] as? NSNumber)?.int32Value })
		for host in NSWorkspace.shared.runningApplications {
			guard let id = host.bundleIdentifier, id != targetBundleID,
			      AcceptanceSystemPrompt.shouldInspect(id, pid: host.processIdentifier, visiblePIDs: visiblePIDs) else { continue }
			let application = XCUIApplication(bundleIdentifier: id)
			// A dedicated prompt agent can expose consent as a dialog or as a window.
			let dialogs = application.dialogs.allElementsBoundByIndex
				+ application.sheets.allElementsBoundByIndex + application.alerts.allElementsBoundByIndex
			let surfaces = dialogs.isEmpty ? application.windows.allElementsBoundByIndex : dialogs
			for dialog in surfaces where dialog.exists && !dialog.frame.isEmpty {
				let pythonPrompt = dialog.staticTexts.matching(AcceptanceSystemPrompt.pythonHeading)
				let deny = dialog.buttons.matching(AcceptanceSystemPrompt.denyButton)
				let buttonCount = deny.count
				let actionable = buttonCount == 1 && deny.element.isEnabled && deny.element.isHittable
				guard AcceptanceSystemPrompt.canDeny(id, headings: pythonPrompt.count, buttons: buttonCount,
				                                     actionable: actionable) else {
					throw ActionFailure("unexpected system dialog from \(id): \(dialog.debugDescription); "
					                    + "Python heading: \(describe(pythonPrompt)); deny button: \(describe(deny))")
				}
				attachScreenshot("python-local-network-prompt")
				deny.element.click()
				let event = "Clicked Don't Allow on Python local-network request in \(id)"
				print(event)
				systemEvents.append(event)
				guard dialog.waitForNonExistence(timeout: 10) else {
					throw ActionFailure("Python local-network prompt remained after Don't Allow")
				}
			}
		}
	}

	private func assertAbsent(_ targets: [(String, XCUIElement)], for duration: Double) throws {
		let deadline = ProcessInfo.processInfo.systemUptime + duration
		repeat {
			for (kind, element) in targets where element.exists {
				throw ActionFailure("unexpected \(kind) during quiet observation")
			}
			if ProcessInfo.processInfo.systemUptime >= deadline { return }
			RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.25))
		} while true
	}

	/// SwiftUI exposes a switch-style Toggle as a switch or a checkbox.
	private func toggle(_ label: String, in window: String, on: Bool, timeout: Double) throws -> Bool {
		try checkSystemDialogs()
		let panes = try running().windows.matching(identifier: window)
		guard panes.firstMatch.waitForExistence(timeout: timeout), panes.count == 1 else {
			throw ActionFailure("\(window): \(describe(panes))")
		}
		let pane = panes.element
		let switches = pane.switches.matching(identifier: label)
		let checkboxes = pane.checkBoxes.matching(identifier: label)
		do {
			_ = try wait(for: [("switch", switches.firstMatch), ("checkbox", checkboxes.firstMatch)], timeout: timeout)
		} catch {
			throw ActionFailure("\(window) -> \(label): switches: \(describe(switches)); checkboxes: \(describe(checkboxes))")
		}
		let matches = switches.allElementsBoundByIndex + checkboxes.allElementsBoundByIndex
		guard matches.count == 1, let control = matches.first, control.isEnabled, control.isHittable else {
			throw ActionFailure("\(window) -> \(label): \(matches.count) matches \(matches.map(\.debugDescription))")
		}
		func isOn() -> Bool { "\(control.value ?? "")" == "1" }
		if isOn() != on {
			try checkSystemDialogs()
			control.click()
		}
		RunLoop.current.run(until: Date(timeIntervalSinceNow: 1))
		guard isOn() == on else { throw ActionFailure("toggle did not change") }
		return true
	}

	private func attachDiagnostics(_ name: String) {
		attachScreenshot(name)
		if let app, app.state != .notRunning {
			let tree = XCTAttachment(string: app.debugDescription)
			tree.name = "\(name)-hierarchy"
			tree.lifetime = .keepAlways
			add(tree)
		}
	}

	private func attachScreenshot(_ name: String) {
		let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
		attachment.name = name
		attachment.lifetime = .keepAlways
		add(attachment)
	}
}
