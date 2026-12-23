import AppKit
import XCTest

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
		var path: String?
		var arguments: [String]?
		var choose: String?
		var screenshot: String?
		var window: String?
		var button: String?
		var text: String?
		var label: String?
		var on: Bool?
		var key: String?
		var name: String?
	}

	private struct ActionFailure: Error, CustomStringConvertible {
		let description: String
		init(_ description: String) { self.description = description }
	}

	private var app: XCUIApplication?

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
			}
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
		case "ready", "finish":
			return true
		case "launch":
			let application = XCUIApplication(url: URL(fileURLWithPath: try required(command.path)))
			application.launchArguments = command.arguments ?? []
			application.launch()
			app = application
			_ = try statusItem(timeout: timeout)
			return true
		case "menu":
			return try menu(choose: command.choose, screenshot: command.screenshot)
		case "wait":
			return try wait(for: targets(command), timeout: timeout)
		case "absent":
			for (kind, element) in try targets(command) where !element.waitForNonExistence(timeout: 5) {
				throw ActionFailure("still present: \(kind)")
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
			let element = try running().buttons[required(command.button)].firstMatch
			guard element.waitForExistence(timeout: timeout) else { throw ActionFailure("button not found") }
			element.click()
			return true
		case "toggle":
			return try toggle(required(command.label), on: required(command.on), timeout: timeout)
		case "key":
			guard command.key == "return" else { throw ActionFailure("unsupported key") }
			try running().typeKey(.return, modifierFlags: [])
			return true
		case "screenshot":
			attachScreenshot(try required(command.name))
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
		let item = try running().statusItems.firstMatch
		guard item.waitForExistence(timeout: timeout) else { throw ActionFailure("status item not found") }
		return item
	}

	/// Opens the status item's menu and returns its titles, choosing one if asked.
	private func menu(choose: String?, screenshot: String?) throws -> [String] {
		let item = try statusItem()
		item.rightClick()
		let items = try running().menuItems
		guard items["Quit AgentDeck"].firstMatch.waitForExistence(timeout: 10) else {
			throw ActionFailure("the status item menu did not open")
		}
		let titles = items.allElementsBoundByIndex.map(\.title).filter { !$0.isEmpty }
		if let screenshot { attachScreenshot(screenshot) }
		guard let choose else {
			try running().typeKey(.escape, modifierFlags: [])
			return titles
		}
		let choice = items[choose].firstMatch
		guard choice.exists, choice.isEnabled else {
			try running().typeKey(.escape, modifierFlags: [])
			throw ActionFailure("menu item missing or disabled: \(choose); shown: \(titles)")
		}
		choice.click()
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

	/// SwiftUI exposes a switch-style Toggle as a switch or a checkbox.
	private func toggle(_ label: String, on: Bool, timeout: Double) throws -> Bool {
		let app = try running()
		let candidates = [app.switches[label].firstMatch, app.checkBoxes[label].firstMatch]
		_ = try wait(for: candidates.map { ("toggle", $0) }, timeout: timeout)
		guard let control = candidates.first(where: \.exists) else { throw ActionFailure("toggle disappeared") }
		func isOn() -> Bool { "\(control.value ?? "")" == "1" }
		if isOn() != on { control.click() }
		RunLoop.current.run(until: Date(timeIntervalSinceNow: 1))
		guard isOn() == on else { throw ActionFailure("toggle did not change") }
		return true
	}

	private func attachScreenshot(_ name: String) {
		let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
		attachment.name = name
		attachment.lifetime = .keepAlways
		add(attachment)
	}
}
