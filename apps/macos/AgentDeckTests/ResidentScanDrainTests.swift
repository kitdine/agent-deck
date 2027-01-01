import Foundation
import XCTest
@_spi(DesktopApp) @testable import AgentDeckShared

final class ResidentScanDrainTests: XCTestCase, @unchecked Sendable {
	@MainActor func testMatchingFinalPublicationSealsProgressAndRejectsLateFrames() async throws {
		let committed = try DrainFixture("committed")
		let snapshot = try XCTUnwrap(committed.snapshot)
		let publication = try committed.publication()
		let frames = try committed.progressFrames()
		let importing = try XCTUnwrap(frames.first)
		let completed = try XCTUnwrap(frames.last)
		let late = try DrainFixture("before-recovery").publication()
		let reply = DrainFixture.reply([importing, importing, completed, publication, committed.terminal, importing, late])
		let peer = UsageRoundProcess([reply])
		let events = DrainEvents()
		let runner = try usageRoundRunner(peer)
		let verified = try await runner.bootstrapServingSnapshot(progress: { events.progress($0) },
			publication: { events.publication($0) })

		XCTAssertEqual(verified?.header, snapshot.header)
		XCTAssertEqual(events.sequences, committed.sequences)
		XCTAssertEqual(events.publicationIDs, [snapshot.header.publicationID])
		let calls = await peer.calls
		XCTAssertEqual(calls.count, 1, "matching terminal needs no additional serving read")
	}

	@MainActor func testRecoveredTerminalUsesItsOwnIDAndRejectsAnOlderReadback() async throws {
		let before = try DrainFixture("before-recovery")
		let recovered = try DrainFixture("recovered")
		let old = try XCTUnwrap(before.snapshot)
		let new = try XCTUnwrap(recovered.snapshot)
		XCTAssertEqual(old.header.generation.stateIdentity, new.header.generation.stateIdentity)
		XCTAssertNotEqual(old.header.publicationID, new.header.publicationID)

		let scenarios: [(DrainFixture?, DrainFixture, Bool)] = [(before, recovered, true), (nil, before, false)]
		for (streamFrame, readback, shouldConfirm) in scenarios {
			// A recovery can produce a different publication. A receipt-only
			// replay can also name a publication that is no longer current.
			let frames = try streamFrame.map { [try $0.publication()] } ?? []
			let peer = UsageRoundProcess([
				DrainFixture.reply([try before.publication(), before.terminal]),
				DrainFixture.reply(frames + [recovered.terminal]),
				.output(.init(exitStatus: 0, stdout: try readback.servingRead())),
			])
			let runner = try usageRoundRunner(peer)
			let root = try await runner.resolveStateRoot()
			try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
			try Data().write(to: root.appendingPathComponent("agentdeck.sqlite3"))
			let now = try XCTUnwrap(DesktopTimestamp.date(from: new.header.generatedAt))
			let coordinator = DesktopRefreshCoordinator(host: DesktopHost(runner: runner), snapshotStore: nil, wallNow: { now })
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.servingHeader, old.header)
			guard case .succeeded = coordinator.fullAttempt else { return XCTFail("seed publication did not settle") }

			await coordinator.requestExplicitManualRefresh()
			let commands = await peer.calls.map { $0.contains("bootstrap") ? "bootstrap" : "serving" }
			XCTAssertEqual(commands, ["bootstrap", "bootstrap", "serving"])
			XCTAssertEqual(coordinator.servingHeader, shouldConfirm ? new.header : old.header)
			XCTAssertNil(coordinator.scanProgress)
			if shouldConfirm {
				guard case .succeeded = coordinator.fullAttempt else { return XCTFail("verified recovery did not settle") }
			} else {
				guard case .failed(_, .unavailable, _) = coordinator.fullAttempt else { return XCTFail("old readback confirmed recovery") }
			}
		}
	}

	@MainActor func testPublicationFailureRetainsDisplayWithoutSettlingSuccess() async throws {
		let committed = try DrainFixture("committed")
		let failed = try DrainFixture("failed")
		let peer = UsageRoundProcess([DrainFixture.reply([try committed.publication(), failed.terminal])])
		let coordinator = try makeCoordinator(peer, usingDayOf: committed)
		await coordinator.requestExplicitManualRefresh()
		guard case .failed(_, .unavailable, _) = coordinator.fullAttempt else { return XCTFail("dual-domain completion used the preview as success") }
		XCTAssertEqual(coordinator.servingHeader, committed.snapshot?.header)
		XCTAssertNotNil(coordinator.latestSnapshot)
		XCTAssertEqual(coordinator.widgetPublication, .neverPublished)
		let calls = await peer.calls
		XCTAssertEqual(calls.count, 1, "failed publication does not seek proof from another read")
	}

	@MainActor func testCompatibleOldWorkerUsesFirstReadFailureThenKeepsValidDisplay() async throws {
		let committed = try DrainFixture("committed")
		let failed = try DrainFixture("failed")
		// In the isolated mixed-protocol-4 probe the older worker sent both
		// completed domains, no publication frame and no final_publication.
		// Use the captured Go domains with the older Result's omitted field.
		let legacy = try failed.terminalWithPublication(nil)
		let unknown = try failed.terminalWithPublication(["state": "future_outcome"])
		let peer = UsageRoundProcess([
			DrainFixture.reply([legacy]),
			DrainFixture.reply([try committed.publication(), committed.terminal]),
			DrainFixture.reply([legacy]),
			DrainFixture.reply([unknown]),
		])
		let coordinator = try makeCoordinator(peer, usingDayOf: committed)
		await coordinator.requestExplicitManualRefresh()
		XCTAssertNil(coordinator.latestSnapshot)
		XCTAssertNil(coordinator.scanProgress)
		guard case .degraded(nil, .unavailable) = coordinator.state,
			case .failed = coordinator.fullAttempt else { return XCTFail("the cold legacy round did not reach the existing retry state") }

		await coordinator.requestExplicitManualRefresh()
		let valid = try XCTUnwrap(coordinator.latestSnapshot)
		guard case .succeeded = coordinator.fullAttempt else { return XCTFail("explicit retry did not settle") }
		for _ in [legacy, unknown] {
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.fullAttempt, .idle)
			XCTAssertEqual(coordinator.state, .ready(valid))
			XCTAssertEqual(coordinator.servingHeader, committed.snapshot?.header)
			XCTAssertNil(coordinator.scanProgress)
		}
		let calls = await peer.calls
		XCTAssertEqual(calls.count, 4)
	}

	@MainActor func testCancelledCheckpointAndLostOwnerDoNotSettlePublication() async throws {
		let committed = try DrainFixture("committed")
		let cancelled = try DrainFixture("cancelled")
		let lost = try DrainFixture("lost")
		let peer = UsageRoundProcess([
			DrainFixture.reply([try committed.publication(), committed.terminal]),
			DrainFixture.reply([cancelled.terminal], status: 1),
			DrainFixture.reply([lost.terminal], status: 1),
		])
		let coordinator = try makeCoordinator(peer, usingDayOf: committed)
		await coordinator.requestExplicitManualRefresh()
		let valid = try XCTUnwrap(coordinator.latestSnapshot)
		for _ in [cancelled, lost] {
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.fullAttempt, .idle)
			XCTAssertEqual(coordinator.state, .ready(valid))
			XCTAssertNil(coordinator.scanProgress)
		}
		let calls = await peer.calls
		XCTAssertEqual(calls.count, 3)
	}

	@MainActor func testOwnerCancellationReapsHelperAndIgnoresItsRacingOutput() async throws {
		let committed = try DrainFixture("committed")
		let frames = try committed.progressFrames()
		let started = expectation(description: "this owner delivered its first progress")
		let cancelled = expectation(description: "this owner's helper received cancellation")
		let importing = try XCTUnwrap(frames.first)
		let completed = try XCTUnwrap(frames.last)
		let peer = DrainCancellationProcess(first: importing,
			late: [completed, try committed.publication(), committed.terminal],
			started: started, cancelled: cancelled)
		let events = DrainEvents()
		let runner = try usageRoundRunner(peer)
		let call = Task {
			try await runner.bootstrapServingSnapshot(progress: { events.progress($0) },
				publication: { events.publication($0) })
		}
		await fulfillment(of: [started], timeout: 5)
		call.cancel()
		await fulfillment(of: [cancelled], timeout: 5)
		await peer.release()
		switch await call.result {
		case .success: XCTFail("cancelled owner received a successful result")
		case let .failure(error): XCTAssertEqual(error as? HelperExecutionError, .cancelled)
		}
		let exited = await peer.exited
		XCTAssertTrue(exited)
		XCTAssertEqual(events.sequences, Array(committed.sequences.prefix(1)))
		XCTAssertTrue(events.publicationIDs.isEmpty)
	}

	/// The App has its result at the terminal line, and nobody waits for the
	/// helper any more. Leaving the App still has to.
	@MainActor func testAppExitWaitsForTheHelperBehindAnEarlyResult() async throws {
		let committed = try DrainFixture("committed")
		let started = expectation(description: "the helper delivered its terminal line")
		let cancelled = expectation(description: "the helper was asked to end")
		let peer = DrainCancellationProcess(first: try committed.publication(), then: [committed.terminal], late: [],
			started: started, cancelled: cancelled)
		let runner = try usageRoundRunner(peer)
		let verified = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
		XCTAssertEqual(verified?.header, committed.snapshot?.header)
		await fulfillment(of: [started], timeout: 5)
		let ended = await peer.exited
		XCTAssertFalse(ended, "the early result is not the helper's exit")

		runner.beginDraining()
		await fulfillment(of: [cancelled], timeout: 5)
		let drained = Task {
			await runner.finishHelperCalls()
			return await peer.exited
		}
		for _ in 0 ..< 50 { await Task.yield() }
		await peer.release()
		let reaped = await drained.value
		XCTAssertTrue(reaped, "the drain ended with the helper still running")
	}

	@MainActor private func makeCoordinator(_ peer: UsageRoundProcess, usingDayOf fixture: DrainFixture) throws -> DesktopRefreshCoordinator {
		let snapshot = try XCTUnwrap(fixture.snapshot)
		let now = try XCTUnwrap(DesktopTimestamp.date(from: snapshot.header.generatedAt))
		return DesktopRefreshCoordinator(host: DesktopHost(runner: try usageRoundRunner(peer)), snapshotStore: nil, wallNow: { now })
	}
}

/// Captured by the opted-in Go drain tests. Keep sequence, generation,
/// publication IDs and terminal domains as emitted by those paths.
private struct DrainFixture {
	private let data: [String: Any]
	private let terminalData: [String: Any]
	let terminal: Data
	let snapshot: DesktopServingSnapshotV2?
	private let progress: [[String: Any]]

	init(_ name: String) throws {
		let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
			.appendingPathComponent("Fixtures/ResidentScanDrain/\(name).json")
		data = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
		terminalData = try XCTUnwrap(data["terminal"] as? [String: Any])
		terminal = try Self.frame("terminal", terminalData)
		snapshot = try data["snapshot"].map { try decodeDesktopServingSnapshotV2(JSONSerialization.data(withJSONObject: $0)) }
		progress = data["progress"] as? [[String: Any]] ?? []
	}

	var sequences: [UInt64] { progress.compactMap { ($0["sequence"] as? NSNumber)?.uint64Value } }
	func progressFrames() throws -> [Data] { try progress.map { try Self.frame("progress", $0) } }
	func publication() throws -> Data { try Self.frame("publication", XCTUnwrap(data["snapshot"])) }
	func servingRead() throws -> Data {
		try JSONSerialization.data(withJSONObject: ["schema_version": 1, "command": "desktop.serving",
			"data": XCTUnwrap(data["snapshot"])])
	}
	func terminalWithPublication(_ publication: [String: String]?) throws -> Data {
		var value = terminalData
		if let publication {
			value["final_publication"] = publication
		} else {
			value.removeValue(forKey: "final_publication")
		}
		return try Self.frame("terminal", value)
	}

	private static func frame(_ type: String, _ data: Any) throws -> Data {
		try JSONSerialization.data(withJSONObject: ["schema_version": 2, "command": "desktop.bootstrap", "type": type, "data": data])
	}

	static func reply(_ lines: [Data], status: Int32 = 0) -> TestHelperBehavior {
		let stdout = lines.reduce(into: Data()) { bytes, line in
			bytes.append(line)
			bytes.append(10)
		}
		return .output(.init(exitStatus: status, stdout: stdout, stderr: status == 0 ? Data() : usageRoundFailure(scan: false)))
	}
}

private final class DrainEvents: @unchecked Sendable {
	private let lock = NSLock()
	private var progressSequences = [UInt64]()
	private var publications = [String]()
	var sequences: [UInt64] { lock.withLock { progressSequences } }
	var publicationIDs: [String] { lock.withLock { publications } }
	func progress(_ value: DesktopScanProgress) { lock.withLock { progressSequences.append(value.sequence) } }
	func publication(_ value: DesktopServingSnapshotV2) { lock.withLock { publications.append(value.header.publicationID) } }
}

private actor DrainCancellationProcess: EmbeddedHelperProcess {
	private let first: Data
	private let then: [Data]
	private let late: [Data]
	private let started: XCTestExpectation
	private let cancelled: XCTestExpectation
	private var exitGate: CheckedContinuation<Void, Never>?
	private var released = false
	private(set) var exited = false

	init(first: Data, then: [Data] = [], late: [Data], started: XCTestExpectation, cancelled: XCTestExpectation) {
		self.first = first
		self.then = then
		self.late = late
		self.started = started
		self.cancelled = cancelled
	}

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		guard arguments == ["desktop", "state-location", "--format", "json"] else { throw HelperExecutionError.malformedOutput }
		return try fixtureStateLocation(root: XCTUnwrap(environment["HOME"]) + "/.agentdeck-dev")
	}

	func runLines(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
		maximumLineBytes: Int, maximumLines: Int, onLine: @escaping @Sendable (Data) -> Void) async throws -> HelperProcessLinesOutput {
		guard arguments.contains("bootstrap") else { throw HelperExecutionError.malformedOutput }
		onLine(first)
		then.forEach(onLine)
		let cancellation = cancelled
		await withTaskCancellationHandler {
			started.fulfill()
			await withCheckedContinuation { continuation in
				if released { continuation.resume() } else { exitGate = continuation }
			}
		} onCancel: {
			cancellation.fulfill()
		}
		late.forEach(onLine)
		exited = true
		return HelperProcessLinesOutput(exitStatus: 0, stdoutLines: [], stdoutBytes: 0)
	}

	func release() {
		released = true
		exitGate?.resume()
		exitGate = nil
	}
}
