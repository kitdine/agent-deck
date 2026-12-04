import XCTest
@testable import AgentDeck
import AgentDeckShared

@MainActor
final class ProviderSwitchPickerTests: XCTestCase {
	func testMixedGroupCanBeSelectedDirectlyAndDisclosedForInspection() throws {
		let snapshot = ProviderPickerFixture.snapshot(candidates: [ProviderPickerFixture.mixed])
		let model = ProviderSwitchPickerModel(client: .codex, provider: snapshot)
		let available = try XCTUnwrap(model.results(query: "", filter: .available).available.first)
		let all = try XCTUnwrap(model.results(query: "", filter: .all).available.first)
		let target = try XCTUnwrap(all.directOption).target

		XCTAssertEqual(target, ProviderSwitchTarget(client: "codex", provider: "relay-hk", credential: "Team Primary", viaWrapper: true))
		XCTAssertEqual(target.id, all.directOption?.id)
		XCTAssertEqual(available.directOption, all.directOption)
		XCTAssertTrue(available.disclosedOptions.isEmpty)
		XCTAssertEqual(all.disclosedOptions.map(\.credential), ["Backup"])
		XCTAssertEqual(all.disclosedOptions.map(\.reasonCode), ["credential_missing"])
		XCTAssertFalse(try XCTUnwrap(all.disclosedOptions.first).ready)
	}

	func testCountsAndOrderUseMatchedGroupsAndOnlyReadyTargets() throws {
		let snapshot = ProviderPickerFixture.snapshot(candidates: [
			ProviderPickerFixture.candidate("first-unavailable", [ProviderPickerFixture.option("first-unavailable", ready: false)]),
			ProviderPickerFixture.mixed,
			ProviderPickerFixture.candidate("second-unavailable", [ProviderPickerFixture.option("second-unavailable", ready: false)]),
			ProviderPickerFixture.candidate("many", [
				ProviderPickerFixture.option("many", credential: "Office team", via: true),
				ProviderPickerFixture.option("many", credential: "Travel team"),
				ProviderPickerFixture.option("many", credential: "Personal"),
				ProviderPickerFixture.option("many", credential: "Spare team", ready: false),
			]),
		])
		let model = ProviderSwitchPickerModel(client: .codex, provider: snapshot)
		let results = model.results(query: "", filter: .all)
		XCTAssertEqual(results.available.map(\.provider), ["relay-hk", "many"])
		XCTAssertEqual(results.unavailable.map(\.provider), ["first-unavailable", "second-unavailable"])
		XCTAssertEqual(results.allCount, 4)

		let matched = model.results(query: " MＡＮＹ\tＴＥＡＭ ", filter: .all)
		let many = try XCTUnwrap(matched.available.first)
		XCTAssertEqual(matched.allCount, 1)
		XCTAssertNil(many.directOption)
		XCTAssertEqual(many.disclosedOptions.map(\.credential), ["Office team", "Travel team", "Spare team"])
		XCTAssertEqual(many.readyOptions.map(\.credential), ["Office team", "Travel team"])

		let unavailableMatch = model.results(query: "Backup", filter: .available)
		XCTAssertTrue(unavailableMatch.available.isEmpty)
		XCTAssertEqual(unavailableMatch.unavailable.map(\.provider), ["relay-hk"])
		XCTAssertEqual(unavailableMatch.allCount, 1)
	}

	func testSearchKeepsExactOptionAndMatchesTermsOnOneOption() throws {
		let snapshot = ProviderPickerFixture.snapshot(candidates: [ProviderPickerFixture.mixed])
		let model = ProviderSwitchPickerModel(client: .codex, provider: snapshot)
		let option = try XCTUnwrap(model.results(query: "ＲＥＬＡＹ primary TEAM", filter: .all).available.first?.directOption)
		XCTAssertEqual(option, snapshot.candidates[0].options[0])
		XCTAssertEqual(option.id, option.target.id)
		XCTAssertEqual(option.target.credential, "Team Primary")
		XCTAssertTrue(option.target.viaWrapper)
		for query in ["Primary Backup", "wrapper", "credential_missing", "catalog-only"] {
			XCTAssertEqual(model.results(query: query, filter: .all).allCount, 0, query)
		}
	}

	func testCurrentNameProtectsWholeGroupAndOnlyTwoClientsHaveTheirOwnOptions() throws {
		let snapshot = ProviderPickerFixture.snapshot(candidates: [
			ProviderPickerFixture.mixed,
			ProviderPickerFixture.candidate("shared", [
				ProviderPickerFixture.option("shared", client: "codex", credential: "spare"),
				ProviderPickerFixture.option("shared", client: "claude", credential: "another"),
				ProviderPickerFixture.option("shared", client: "antigravity"),
			]),
		], routes: [ProviderPickerFixture.route("shared", via: true), ProviderPickerFixture.route("official", client: "claude")])
		XCTAssertEqual(ProviderSwitchPickerModel.Client.allCases.map(\.rawValue), ["codex", "claude"])

		let codex = ProviderSwitchPickerModel(client: .codex, provider: snapshot)
		XCTAssertEqual(codex.currentRoute, snapshot.routes[0])
		XCTAssertEqual(codex.results(query: "spare", filter: .all).allCount, 0)
		XCTAssertEqual(codex.results(query: "", filter: .all).available.map(\.provider), ["relay-hk"])

		let claude = ProviderSwitchPickerModel(client: .claude, provider: snapshot)
		XCTAssertEqual(claude.currentRoute, snapshot.routes[1])
		XCTAssertEqual(claude.results(query: "", filter: .all).available.map(\.provider), ["shared"])
		XCTAssertEqual(claude.groups.first?.directOption?.target, ProviderSwitchTarget(client: "claude", provider: "shared", credential: "another", viaWrapper: false))
	}

	func testConfirmationSurvivesReplacementSnapshotForSelectedClient() throws {
		let snapshot = ProviderPickerFixture.snapshot(candidates: [ProviderPickerFixture.mixed])
		let first = ProviderSwitchPickerModel(client: .codex, provider: snapshot)
		let selection = try XCTUnwrap(first.groups.first?.directOption).target
		let replacement = ProviderPickerFixture.snapshot(candidates: [], routes: [ProviderPickerFixture.route("relay-hk", via: true)])
		let model = ProviderSwitchPickerModel(client: .codex, provider: replacement, pendingConfirmation: selection)
		XCTAssertEqual(model.currentRoute?.provider, selection.provider)
		XCTAssertEqual(model.confirmingTarget, selection)
		XCTAssertTrue(model.allowsChoosing, "The helper receives the original tuple even if a later snapshot no longer lists it")

		let otherClient = ProviderSwitchPickerModel(client: .claude, provider: replacement, pendingConfirmation: selection)
		XCTAssertNil(otherClient.confirmingTarget)

		let schemaAhead = ProviderSwitchPickerModel(client: .codex, provider: snapshot, pendingConfirmation: selection, hasSchemaSignal: true)
		XCTAssertEqual(schemaAhead.groups.first?.directOption?.target, selection)
		XCTAssertFalse(schemaAhead.allowsChoosing)
	}

	func testOperationRetainsOriginalTargetIndependentlyOfReadback() throws {
		let snapshot = ProviderPickerFixture.snapshot(candidates: [ProviderPickerFixture.mixed])
		let target = try XCTUnwrap(snapshot.candidates.first?.options.first).target
		let states: [SwitchControllerState] = [.inFlight(target), .succeeded(target), .failed(target, code: "permission_denied"), .indeterminate(target)]
		for state in states {
			let model = ProviderSwitchPickerModel(client: .codex, provider: snapshot, operation: state, pendingConfirmation: target)
			XCTAssertEqual(model.operation.target, target)
			XCTAssertEqual(model.currentRoute?.provider, "trusted-before")
			XCTAssertNil(model.confirmingTarget)
			XCTAssertFalse(model.allowsChoosing)
			XCTAssertEqual(model.allowsBrowsing, state == .succeeded(target))
		}

		let matchingReadback = ProviderPickerFixture.snapshot(candidates: [], routes: [ProviderPickerFixture.route(target.provider, via: target.viaWrapper)])
		let unknown = ProviderSwitchPickerModel(client: .codex, provider: matchingReadback, operation: .indeterminate(target))
		XCTAssertEqual(unknown.operation, .indeterminate(target))
		XCTAssertTrue(unknown.showsLastRead)
		XCTAssertTrue(unknown.hasRetryableResult)

		let stale = ProviderSwitchPickerModel(client: .codex, provider: snapshot, isLastRead: true, refreshFailure: "Refresh failed")
		XCTAssertEqual(stale.currentRoute, snapshot.routes.first)
		XCTAssertTrue(stale.showsLastRead)
		XCTAssertEqual(stale.refreshFailure, "Refresh failed")
		let noSnapshot = ProviderSwitchPickerModel(client: .codex, provider: nil, operation: .indeterminate(target))
		XCTAssertNil(noSnapshot.currentRoute)
		XCTAssertEqual(noSnapshot.operation.target, target)
	}
}

private extension DesktopProviderSwitchOptionV1 {
	var target: ProviderSwitchTarget { ProviderSwitchTarget(self) }
}

@MainActor
enum ProviderPickerFixture {
	static var mixed: [String: Any] {
		candidate("relay-hk", [
			option("relay-hk", credential: "Team Primary", via: true),
			option("relay-hk", credential: "Backup", ready: false, reason: "credential_missing"),
		], ready: false)
	}

	static func snapshot(candidates: [[String: Any]], routes: [[String: Any]] = [route("trusted-before")]) -> DesktopProviderSnapshotV1 {
		WireFixture.envelope(candidates: candidates, routes: routes).data.provider
	}

	static func route(_ provider: String, client: String = "codex", via: Bool = false) -> [String: Any] {
		["client": client, "provider": provider, "via_wrapper": via]
	}

	static func candidate(_ provider: String, _ options: [[String: Any]], ready: Bool = true) -> [String: Any] {
		[
			"provider": provider, "built_in": false, "clients": ["codex", "claude"], "has_wrapper": true,
			"credentials": [["name": "catalog-only", "clients": ["codex"], "present": true]],
			"options": options, "ready": ready,
		]
	}

	static func option(_ provider: String, client: String = "codex", credential: String? = nil, via: Bool = false,
		ready: Bool = true, reason: String? = nil) -> [String: Any] {
		var option: [String: Any] = ["provider": provider, "client": client, "via_wrapper": via, "ready": ready]
		option["credential"] = credential
		option["reason_code"] = reason
		return option
	}
}
