import Darwin
import Foundation
import XCTest
@testable import AgentDeckShared

final class ResidentReadRoutingTests: XCTestCase, @unchecked Sendable {
    override func setUp() {
        super.setUp()
        executionTimeAllowance = 60
    }

    func testPairedReadsReuseOneChildAndSendTheOriginalSelectors() async throws {
        let fixture = try makeFixture()
        let snapshot = try servingCoordinatorFixture(id: "resident", full: true)
        let first = Self.selection
        let second = DesktopSessionScopeSelectionV1(scope: .work, client: "codex", period: "7d")
        let batch = WidgetSessionScopeBatchCollector.selections.map {
            Self.view(.init(scope: .work, client: $0.client, period: $0.period))
        }
        let serving = try Self.envelope("desktop.serving", snapshot)
        let single = try Self.envelope("desktop.session-scope", Self.view(first))
        let pinned = try Self.envelope("desktop.session-scope", Self.view(second))
        let many = try Self.envelope("desktop.session-scope-batch", ScopeBatch(views: batch))
        let peer = RoutingPeer { request in
            switch request.op {
            case "serving": .data(serving)
            case "session-scope": .data(request.params.client == first.client ? single : pinned)
            default: .data(many)
            }
        }
        let process = fixture.process()
        let runner = fixture.runner(process, peers: .init([peer]))

        let restored = try await runner.readServingSnapshot()
        let selected = try await runner.sessionScopeView(first)
        let selectedAgain = try await runner.sessionScopeView(second, recentLimit: 2, generationID: "generation", asOf: Self.asOf)
        let collected = try await runner.sessionScopeBatch(scope: .work, recentLimit: 3, asOf: Self.asOf)
        let repeated = try await runner.readServingSnapshot()
        XCTAssertEqual(restored, snapshot)
        XCTAssertEqual(repeated, snapshot)
        XCTAssertEqual(selected, Self.view(first))
        XCTAssertEqual(selectedAgain, Self.view(second))
        XCTAssertEqual(collected, batch)
        XCTAssertEqual(peer.requests.map(\.id), [1, 2, 3, 4, 5])
        XCTAssertEqual(peer.requests.map(\.op), ["serving", "session-scope", "session-scope", "session-scope-batch", "serving"])
        XCTAssertEqual(peer.requests.map(\.params.recent_limit), [6, 6, 2, 3, 6])
        let servingRequestIDs = [peer.requests[0].params.request_id, peer.requests[4].params.request_id]
        XCTAssertTrue(servingRequestIDs.allSatisfy { $0.flatMap(UUID.init(uuidString:)) != nil })
        XCTAssertNotEqual(servingRequestIDs[0], servingRequestIDs[1])
        XCTAssertEqual(peer.requests[2].params, .init(scope: "work", client: "codex", period: "7d",
            recent_limit: 2, generation_id: "generation", as_of: Self.asOf))
        XCTAssertEqual(peer.requests[3].params, .init(scope: "work", recent_limit: 3, as_of: Self.asOf))
        XCTAssertEqual(process.commands, [.location, .version, .location, .location, .location, .location])
        await runner.stopResidentReads()
        XCTAssertTrue(peer.reaped)
    }

    func testResidentQuotaAnswersOnlyItsOwnRequest() async throws {
        let fixture = try makeFixture()
        let snapshot = try servingCoordinatorFixture(id: "quota-answer", full: true)
        XCTAssertTrue(snapshot.payload.data.subscription.available)
        let unanswered = HelperProcessOutput(exitStatus: 0, stdout: try Self.envelope("desktop.serving", snapshot))
        for (name, echoes, reply, answered) in [("own", true, unanswered, true),
            ("replayed", false, unanswered.answering("an-earlier-request"), false), ("unanswered", false, unanswered, false)] {
            let peer = RoutingPeer(echoesRequestID: echoes) { _ in .data(reply.stdout) }
            let process = fixture.process()
            let runner = fixture.runner(process, peers: .init([peer]))
            let restored = try await runner.readServingSnapshot()
            XCTAssertEqual(restored.payload.data.subscription == .unavailable, !answered, name)
            XCTAssertEqual(restored.payload.data.subscription == snapshot.payload.data.subscription, answered, name)
            XCTAssertEqual(restored.header, snapshot.header, name)
            XCTAssertEqual(restored.payload.data.usage, snapshot.payload.data.usage, name)
            XCTAssertEqual(process.commands, [.location, .version], name)
            await runner.stopResidentReads()
        }
    }

    func testOptInRequiresPairedPhysicalTestHomeAndDefaultsToFinite() async throws {
        let fixture = try makeFixture()
        let alias = fixture.home.deletingLastPathComponent().appendingPathComponent("alias")
        try FileManager.default.createSymbolicLink(at: alias, withDestinationURL: fixture.home)
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        for (flag, testHome, paired) in [
            (nil as String?, fixture.home.path, true),
            ("1", fixture.home.path, false),
            ("1", fixture.root.path, true),
            ("1", alias.path, true),
        ] {
            let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: payload)])
            let peers = RoutingPeers([])
            let runner = fixture.runner(process, peers: peers, flag: flag, testHome: testHome, paired: paired)
            let view = try await runner.sessionScopeView(Self.selection)
            XCTAssertEqual(view, Self.view(Self.selection))
            XCTAssertEqual(process.commands, [.location, .single])
            XCTAssertEqual(peers.launchCount, 0)
        }
    }

    func testServingMissUsesOneFiniteReadAndKeepsTheChild() async throws {
        let fixture = try makeFixture()
        let snapshot = try servingCoordinatorFixture(id: "finite-after-miss", full: true)
        let payload = try Self.envelope("desktop.serving", snapshot)
        let peer = RoutingPeer { _ in .miss }
        let process = fixture.process(finite: [.serving: .init(exitStatus: 0, stdout: payload)])
        let peers = RoutingPeers([peer])
        let runner = fixture.runner(process, peers: peers)

        for expected in 1...2 {
            let restored = try await runner.readServingSnapshot()
            XCTAssertEqual(restored, snapshot)
            XCTAssertEqual(peer.requests.count, expected)
            XCTAssertEqual(process.commands.filter { $0 == .serving }.count, expected)
        }
        XCTAssertEqual(process.commands, [.location, .version, .location, .serving, .location, .location, .serving])
        XCTAssertEqual(peers.launchCount, 1)
        let servingArguments = try XCTUnwrap(process.arguments(for: .serving))
        XCTAssertEqual(Array(servingArguments.dropLast()), ["--format", "json", "desktop", "snapshot", "--wire-version", "2", "--request-id"])
        XCTAssertNotNil(servingArguments.last.flatMap(UUID.init(uuidString:)))
        XCTAssertLessThan(try XCTUnwrap(process.budget(for: .location)), EmbeddedHelperRunner.defaultTimeout)
        XCTAssertLessThan(try XCTUnwrap(process.budget(for: .serving)), EmbeddedHelperRunner.defaultTimeout)
        await runner.stopResidentReads()

        let failedPeer = RoutingPeer { _ in .miss }
        let failedProcess = fixture.process()
        let failed = fixture.runner(failedProcess, peers: .init([failedPeer]))
        await assertFailure(HelperExecutionError.malformedOutput) { try await failed.readServingSnapshot() }
        XCTAssertEqual(failedProcess.commands, [.location, .version, .location, .serving])
        XCTAssertEqual(failedPeer.requests.count, 1)
        await failed.stopResidentReads()
    }

    func testRejectedRequestIDRetriesWithinTheSameReadBudget() async throws {
        let rejection = HelperProcessOutput(exitStatus: 2, stdout: Data(), stderr: Data(
            #"{"schema_version":1,"command":"desktop.snapshot","partial":false,"error":{"code":"invalid_argument","message":"unknown flag"}}"#.utf8))
        for expired in [false, true] {
            let fixture = try makeFixture()
            let clock = RoutingClock()
            let process = fixture.process(finite: [.serving: rejection], onFinite: { if expired { clock.expire() } })
            let runner = fixture.runner(process, peers: .init([RoutingPeer { _ in .miss }]), now: clock.now)
            await assertFailure(expired ? HelperExecutionError.timedOut : .malformedOutput) { try await runner.readServingSnapshot() }
            XCTAssertEqual(process.commands, [.location, .version, .location, .serving] + (expired ? [] : [.serving]))
            await runner.stopResidentReads()
        }
    }

    func testOldProtocolAndBrokenPipeFallbackOnlyAfterReaping() async throws {
        let fixture = try makeFixture()
        let entry = Self.view(Self.selection)
        let payload = try Self.envelope("desktop.session-scope", entry)
        for protocolVersion in [0, 1] {
            let retired = expectation(description: "reaper waits for child \(protocolVersion)")
            let peer = RoutingPeer(protocolVersion: protocolVersion, waitForReap: { retired.fulfill() }) { _ in .eof }
            let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: payload)], onFinite: {
                XCTAssertTrue(peer.reaped, "finite fallback crossed the old resident process")
            })
            let runner = fixture.runner(process, peers: .init([peer]))
            let task = Task { try await runner.sessionScopeView(Self.selection) }
            await fulfillment(of: [retired], timeout: 5)
            XCTAssertFalse(process.commands.contains(.single))
            peer.allowReap()
            let value = try await task.value
            XCTAssertEqual(value, entry)
            XCTAssertEqual(process.commands, [.location, .version, .location, .single])
            await runner.stopResidentReads()
        }
    }

    func testTransportFailureCannotFallbackToAChangedRoot() async throws {
        let fixture = try makeFixture()
        let peer = RoutingPeer { _ in .eof }
        let process = fixture.process(locations: [.dev, .moved])
        let runner = fixture.runner(process, peers: .init([peer]))
        await assertFailure(ResidentHelperFailure.pairingChanged) {
            try await runner.sessionScopeBatch(scope: .work, recentLimit: 4, asOf: Self.asOf)
        }
        XCTAssertEqual(process.commands, [.location, .version, .location])
        XCTAssertTrue(peer.reaped)
        await runner.stopResidentReads()
    }

    func testReplacementAtTheSamePathClosesTheChildWithoutFallback() async throws {
        let fixture = try makeFixture()
        let snapshot = try servingCoordinatorFixture(id: "root-identity", full: true)
        let payload = try Self.envelope("desktop.serving", snapshot)
        let first = RoutingPeer { _ in .data(payload) }
        let second = RoutingPeer { _ in .data(payload) }
        let process = fixture.process()
        let peers = RoutingPeers([first, second])
        let runner = fixture.runner(process, peers: peers)

        _ = try await runner.readServingSnapshot()
        try FileManager.default.moveItem(at: fixture.root, to: fixture.home.appendingPathComponent("retired-root"))
        try fixture.seed()
        await assertFailure(ResidentHelperFailure.pairingChanged) { try await runner.readServingSnapshot() }
        XCTAssertEqual(first.requests.count, 1)
        XCTAssertTrue(first.reaped)
        XCTAssertEqual(peers.launchCount, 1)
        _ = try await runner.readServingSnapshot()
        XCTAssertEqual(second.requests.map(\.id), [1])
        XCTAssertEqual(process.commands, [.location, .version, .location, .location, .version])
        await runner.stopResidentReads()
    }

    func testOwnershipAndReadRejectionsDoNotFallback() async throws {
        let fixture = try makeFixture()
        let installed = fixture.process(locations: [.installed])
        let noPeers = RoutingPeers([])
        let ineligible = fixture.runner(installed, peers: noPeers)
        await assertFailure(ResidentHelperFailure.pairingChanged) { try await ineligible.readServingSnapshot() }
        XCTAssertEqual(installed.commands, [.location])
        XCTAssertEqual(noPeers.launchCount, 0)

        let handshake = RoutingPeer(refuseHandshake: true) { _ in .eof }
        let refused = fixture.process()
        let refusingRunner = fixture.runner(refused, peers: .init([handshake]))
        await assertFailure(ResidentHelperFailure.pairingChanged) { try await refusingRunner.readServingSnapshot() }
        XCTAssertEqual(refused.commands, [.location, .version])
        XCTAssertTrue(handshake.reaped)

        for code in ["state_ownership_refused", "invalid_argument", "schema_ahead", "runtime_error"] {
            let peer = RoutingPeer { _ in .error(code) }
            let process = fixture.process()
            let runner = fixture.runner(process, peers: .init([peer]))
            do {
                _ = try await runner.readServingSnapshot()
                XCTFail("read rejection became success")
            } catch {
                XCTAssertEqual((error as? ResidentHelperRejection)?.code, code)
            }
            XCTAssertEqual(process.commands, [.location, .version])
            await runner.stopResidentReads()
        }
    }

    func testStaleAndMismatchedScopeRepliesUseTheFiniteDecoderRules() async throws {
        let fixture = try makeFixture()
        let stale = Self.view(Self.selection, reason: "generation_unavailable")
        let unavailable = try Self.envelope("desktop.session-scope", stale)
        let other = try Self.envelope("desktop.session-scope", Self.view(.init(scope: .work, client: "claude", period: "30d")))
        let peer = RoutingPeer { request in
            request.params.generation_id == "old" ? .data(unavailable) : .data(other)
        }
        let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: other)])
        let runner = fixture.runner(process, peers: .init([peer]))
        let view = try await runner.sessionScopeView(Self.selection, recentLimit: 3, generationID: "old", asOf: Self.asOf)
        XCTAssertEqual(view, stale)
        XCTAssertFalse(view.available)
        await assertFailure(HelperExecutionError.malformedOutput) { try await runner.sessionScopeView(Self.selection) }
        XCTAssertEqual(process.commands, [.location, .version, .location])

        let finite = fixture.runner(process, peers: .init([]), flag: nil)
        await assertFailure(HelperExecutionError.malformedOutput) { try await finite.sessionScopeView(Self.selection) }
        XCTAssertEqual(Array(process.commands.suffix(2)), [.location, .single])
        await runner.stopResidentReads()
    }

    func testCancellationDiscardsLateViewAndDoesNotStartFiniteWork() async throws {
        let fixture = try makeFixture()
        let requestSeen = expectation(description: "old view reached the resident peer")
        let prior = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        let current = DesktopSessionScopeSelectionV1(scope: .work, client: "claude", period: "30d")
        let next = try Self.envelope("desktop.session-scope", Self.view(current))
        let peer = RoutingPeer(lateReply: prior) { request in
            if request.id == 1 {
                requestSeen.fulfill()
                return .hold
            }
            return .data(next)
        }
        let process = fixture.process()
        let runner = fixture.runner(process, peers: .init([peer]))
        let old = Task { try await runner.sessionScopeView(Self.selection) }
        await fulfillment(of: [requestSeen], timeout: 5)
        old.cancel()
        await assertFailure(HelperExecutionError.cancelled) { try await old.value }
        let fresh = try await runner.sessionScopeView(current)
        XCTAssertEqual(fresh, Self.view(current))
        XCTAssertEqual(peer.requests.map(\.id), [1, 2])
        XCTAssertEqual(peer.cancelCount, 1)
        XCTAssertEqual(process.commands, [.location, .version, .location])
        await runner.stopResidentReads()
    }

    func testRestoreAndBootstrapShareOneFullBudgetMigration() async throws {
        let fixture = try makeFixture()
        let snapshot = try servingCoordinatorFixture(id: "upgrade", full: true)
        let serving = try Self.envelope("desktop.serving", snapshot)
        let stream = try usageRoundPublication(snapshot) + usageRoundStream(scan: false, publicationID: snapshot.header.publicationID)
        let started = expectation(description: "restore started the migration")
        started.assertForOverFulfill = false
        let process = fixture.process(locations: [.migration], finite: [
            .serving: .init(exitStatus: 0, stdout: serving),
            .bootstrap: .init(exitStatus: 0, stdout: stream),
        ], onMigrate: {
            started.fulfill()
            try await Task.sleep(for: .seconds(1))
        })
        let runner = fixture.runner(process, peers: .init([]))
        let restore = Task { try await runner.readServingSnapshot() }
        await fulfillment(of: [started], timeout: 5)
        let prepared = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
        let restored = try await restore.value
        XCTAssertEqual(restored, snapshot)
        XCTAssertEqual(prepared, snapshot)
        XCTAssertEqual(process.commands.filter { $0 == .migrate }.count, 1)
        XCTAssertEqual(process.budget(for: .migrate), EmbeddedHelperRunner.stateMigrationTimeout)
        XCTAssertGreaterThan(try XCTUnwrap(process.budget(for: .serving)), .seconds(29))
        await runner.stopResidentReads()
    }

    func testQueuedReadFallsBackAfterActiveTimeout() async throws {
        let fixture = try makeFixture()
        let sent = expectation(description: "first read sent")
        let peer = RoutingPeer { _ in sent.fulfill(); return .hold }
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: payload)],
            onFinite: { XCTAssertTrue(peer.reaped) })
        let peers = RoutingPeers([peer])
        let session = ResidentHelperSession(launch: peers.launch)
        let short = fixture.runner(process, peers: peers, session: session, timeout: .seconds(2))
        let long = fixture.runner(process, peers: peers, session: session, timeout: .seconds(20))
        let first = Task { try await short.readServingSnapshot() }
        await fulfillment(of: [sent], timeout: 5)
        let next = Task { try await long.sessionScopeView(Self.selection) }
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while !(await session.hasWaitingRead), ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
        let queued = await session.hasWaitingRead
        XCTAssertTrue(queued)
        await assertFailure(HelperExecutionError.timedOut) { try await first.value }
        do {
            let view = try await next.value
            XCTAssertEqual(view, Self.view(Self.selection))
        } catch { XCTFail("queued read inherited \(error)") }
        XCTAssertEqual(process.commands.filter { $0 == .single }.count, 1)
        XCTAssertFalse(process.commands.contains(.serving))
        XCTAssertLessThan(try XCTUnwrap(process.budget(for: .single)), .seconds(20))
        XCTAssertEqual(peers.launchCount, 1)
        await long.stopResidentReads()
    }

    func testReadDuringRetirementWaitsForExitBeforeFiniteRead() async throws {
        let fixture = try makeFixture()
        let retiring = expectation(description: "child waiting for exit")
        let peer = RoutingPeer(waitForReap: { retiring.fulfill() }) { _ in .eof }
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: payload)],
            onFinite: { XCTAssertTrue(peer.reaped) })
        let peers = RoutingPeers([peer])
        let session = ResidentHelperSession(launch: peers.launch)
        let runner = fixture.runner(process, peers: peers, session: session)
        let first = Task { try await runner.sessionScopeView(Self.selection) }
        await fulfillment(of: [retiring], timeout: 5)
        let second = Task { try await runner.sessionScopeView(Self.selection) }
        await waitForRetirementReader(session)
        XCTAssertFalse(process.commands.contains(.single))
        peer.allowReap()
        _ = try await first.value
        do {
            let view = try await second.value
            XCTAssertEqual(view, Self.view(Self.selection))
        } catch { XCTFail("read during retirement failed with \(error)") }
        XCTAssertEqual(process.commands.filter { $0 == .single }.count, 2)
        XCTAssertEqual(peers.launchCount, 1)
        await runner.stopResidentReads()
    }

    private func waitForRetirementReader(_ session: ResidentHelperSession) async {
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while !(await session.hasRetirementWaiter), ContinuousClock.now < deadline {
            try? await Task.sleep(for: .milliseconds(10))
        }
        let waiting = await session.hasRetirementWaiter
        XCTAssertTrue(waiting, "read did not join retirement")
    }

    func testRetirementRefusesFallbackOnLostPairingOrStop() async throws {
        let fixture = try makeFixture()
        for stop in [false, true] {
            let retiring = expectation(description: "reaping old child")
            let peer = RoutingPeer(waitForReap: { retiring.fulfill() }) { _ in
                stop ? .eof : .error("state_ownership_refused")
            }
            let process = fixture.process()
            let peers = RoutingPeers([peer])
            let session = ResidentHelperSession(launch: peers.launch)
            let runner = fixture.runner(process, peers: peers, session: session)
            let first = Task { try await runner.readServingSnapshot() }
            await fulfillment(of: [retiring], timeout: 5)
            let second = Task { try await runner.sessionScopeView(Self.selection) }
            await waitForRetirementReader(session)
            if stop {
                runner.closeOwnershipSession()
                peer.allowReap()
                await assertFailure(HelperExecutionError.cancelled) { try await second.value }
            } else {
                peer.allowReap()
                await assertFailure(ResidentHelperFailure.pairingChanged) { try await second.value }
            }
            _ = try? await first.value
            XCTAssertEqual(process.commands, [.location, .version, .location])
            await runner.stopResidentReads()
        }
    }

    func testFallbackRefusesMigrationAfterMissOrDisconnect() async throws {
        let fixture = try makeFixture()
        for reply in [RoutingPeer.Reply.miss, .eof] {
            let peer = RoutingPeer { _ in reply }
            let process = fixture.process(locations: [.dev, .migration])
            let runner = fixture.runner(process, peers: .init([peer]))
            await assertFailure(ResidentHelperFailure.pairingChanged) { try await runner.readServingSnapshot() }
            XCTAssertEqual(process.commands, [.location, .version, .location], "fallback must not upgrade or read")
            XCTAssertTrue(peer.reaped)
            await runner.stopResidentReads()
        }
    }

    func testPairingLossDuringTransportRetirementRejectsBothReads() async throws {
        try await checkInterruptedRetirement(stop: false)
    }

    func testStopDuringTransportRetirementOverridesActiveFailure() async throws {
        try await checkInterruptedRetirement(stop: true)
    }

    private func checkInterruptedRetirement(stop: Bool) async throws {
        let fixture = try makeFixture()
        let retiring = expectation(description: "EOF started retirement")
        let peer = RoutingPeer(waitForReap: { retiring.fulfill() }) { _ in .eof }
        let peers = RoutingPeers([peer])
        let session = ResidentHelperSession(launch: peers.launch)
        let process = fixture.process()
        let runner = fixture.runner(process, peers: peers, session: session)
        let active = Task { try await runner.readServingSnapshot() }
        await fulfillment(of: [retiring], timeout: 5)
        let waiting = Task { try await runner.sessionScopeView(Self.selection) }
        await waitForRetirementReader(session)

        // Keep the runner open so sealing it cannot mask a transport error
        // incorrectly delivered to the active read or the waiting read.
        await session.interruptRetirement(of: peer, stop: stop)
        if stop {
            await assertFailure(HelperExecutionError.cancelled) { try await active.value }
            await assertFailure(HelperExecutionError.cancelled) { try await waiting.value }
        } else {
            await assertFailure(ResidentHelperFailure.pairingChanged) { try await active.value }
            await assertFailure(ResidentHelperFailure.pairingChanged) { try await waiting.value }
        }
        XCTAssertTrue(peer.reaped)
        XCTAssertEqual(process.commands, [.location, .version, .location])
        await runner.stopResidentReads()
    }

    func testRetirementWaiterKeepsItsOwnCancellationAndDeadline() async throws {
        let fixture = try makeFixture()
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        for cancel in [true, false] {
            let retiring = expectation(description: "transport failed")
            let peer = RoutingPeer(waitForReap: { retiring.fulfill() }) { _ in .eof }
            let peers = RoutingPeers([peer])
            let clock = RoutingClock()
            let session = ResidentHelperSession(launch: peers.launch, now: clock.now)
            let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: payload)])
            let runner = fixture.runner(process, peers: peers, session: session)
            let active = Task { try await runner.sessionScopeView(Self.selection) }
            await fulfillment(of: [retiring], timeout: 5)
            let waiting = Task { try await runner.readServingSnapshot() }
            await waitForRetirementReader(session)
            if cancel { waiting.cancel() } else { clock.expire() }
            peer.allowReap()
            await assertFailure(cancel ? HelperExecutionError.cancelled : .timedOut) { try await waiting.value }
            _ = try await active.value
            XCTAssertEqual(process.commands, [.location, .version, .location, .location, .single])
            await runner.stopResidentReads()
        }
    }

    func testUpgradeAndMissingRootDiscardThePreviousChild() async throws {
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        for upgrade in [true, false] {
            let fixture = try makeFixture()
            let peer = RoutingPeer { _ in .data(payload) }
            let peers = RoutingPeers([peer])
            let process = fixture.process(locations: upgrade ? [.dev, .migration, .dev] : [.dev],
                finite: [.single: .init(exitStatus: 0, stdout: payload)],
                onFinite: { XCTAssertTrue(peer.reaped, "finite read crossed the old child") },
                onMigrate: { XCTAssertTrue(peer.reaped, "upgrade crossed the old child") })
            let runner = fixture.runner(process, peers: peers)
            _ = try await runner.sessionScopeView(Self.selection)
            if !upgrade {
                try FileManager.default.moveItem(at: fixture.root, to: fixture.home.appendingPathComponent("old"))
            }
            _ = try await runner.sessionScopeView(Self.selection)
            XCTAssertEqual(process.commands, upgrade
                ? [.location, .version, .location, .migrate, .location, .single]
                : [.location, .version, .location, .single])
            XCTAssertEqual(peers.launchCount, 1)
            await runner.stopResidentReads()
        }
    }

    func testUpgradeRechecksHomeAndStopAfterDiscardingChild() async throws {
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        for stop in [true, false] {
            let fixture = try makeFixture()
            let retiring = expectation(description: "upgrade waiting for previous child")
            let peer = RoutingPeer(waitForReap: { retiring.fulfill() }) { _ in .data(payload) }
            let process = fixture.process(locations: [.dev, .migration, .dev])
            let runner = fixture.runner(process, peers: .init([peer]))
            _ = try await runner.sessionScopeView(Self.selection)
            let upgrade = Task { try await runner.sessionScopeView(Self.selection) }
            await fulfillment(of: [retiring], timeout: 5)
            if stop {
                runner.closeOwnershipSession()
            } else {
                try fixture.redirectHome()
            }
            peer.allowReap()
            if stop {
                await assertFailure(HelperExecutionError.cancelled) { try await upgrade.value }
            } else {
                await assertFailure(ResidentHelperFailure.pairingChanged) { try await upgrade.value }
            }
            XCTAssertEqual(process.commands, [.location, .version, .location])
            await runner.stopResidentReads()
        }
    }

    func testUpgradeRechecksHomeAndStopBeforeQueryingAgain() async throws {
        for stop in [true, false] {
            let fixture = try makeFixture()
            let started = expectation(description: "migration started")
            let gate = AsyncStream<Void>.makeStream()
            let process = fixture.process(locations: [.migration, .dev], onMigrate: {
                started.fulfill()
                for await _ in gate.stream {}
            })
            let runner = fixture.runner(process, peers: .init([]))
            let upgrade = Task { try await runner.readServingSnapshot() }
            await fulfillment(of: [started], timeout: 5)
            if stop {
                await runner.stopResidentReads()
            } else {
                try fixture.redirectHome()
            }
            gate.continuation.finish()
            if stop {
                await assertFailure(HelperExecutionError.cancelled) { try await upgrade.value }
            } else {
                await assertFailure(ResidentHelperFailure.pairingChanged) { try await upgrade.value }
            }
            XCTAssertEqual(process.commands, [.location, .migrate])
            await runner.stopResidentReads()
        }
    }

    func testFallbackCannotSwitchToAnotherBundle() async throws {
        let fixture = try makeFixture()
        let other = try makeFixture()
        let link = fixture.home.appendingPathComponent("Current.app")
        try FileManager.default.createSymbolicLink(at: link, withDestinationURL: fixture.bundle)
        let peer = RoutingPeer { _ in
            do {
                try FileManager.default.removeItem(at: link)
                try FileManager.default.createSymbolicLink(at: link, withDestinationURL: other.bundle)
            } catch { XCTFail("could not redirect bundle: \(error)") }
            return .miss
        }
        let process = fixture.process()
        let runner = fixture.runner(process, peers: .init([peer]), appBundle: link)
        await assertFailure(ResidentHelperFailure.pairingChanged) { try await runner.readServingSnapshot() }
        XCTAssertEqual(process.commands, [.location, .version, .location])
        XCTAssertTrue(peer.reaped)
        await runner.stopResidentReads()
    }

    func testLocationCannotAdmitAHomeRemovedDuringQuery() async throws {
        let fixture = try makeFixture()
        let process = fixture.process(onLocation: {
            do {
                try FileManager.default.moveItem(at: fixture.home,
                    to: fixture.home.deletingLastPathComponent().appendingPathComponent("moved-home"))
            } catch { XCTFail("could not move test home") }
        })
        let runner = fixture.runner(process, peers: .init([]))
        await assertFailure(ResidentHelperFailure.pairingChanged) { try await runner.readServingSnapshot() }
        XCTAssertEqual(process.commands, [.location])
        await runner.stopResidentReads()
    }

    func testExpiredFallbackLocationCannotReportAnEmptyRootInstead() async throws {
        let fixture = try makeFixture()
        let clock = RoutingClock()
        let peer = RoutingPeer { _ in .miss }
        let process = fixture.process(onLocation: {
            guard !peer.requests.isEmpty else { return }
            // Only the second location callback consumes the read budget.
            clock.expire()
            do {
                try FileManager.default.removeItem(at: fixture.root.appendingPathComponent("agentdeck.sqlite3"))
            } catch { XCTFail("could not remove fixture database") }
        })
        let runner = fixture.runner(process, peers: .init([peer]), now: clock.now)
        await assertFailure(HelperExecutionError.timedOut) { try await runner.readServingSnapshot() }
        XCTAssertEqual(process.commands, [.location, .version, .location])
        await runner.stopResidentReads()
    }

    func testStopDuringLocationTakesPrecedenceOverEmptyStateAndMissingHelper() async throws {
        let fixture = try makeFixture(seed: false)
        let queried = expectation(description: "location in progress")
        let gate = AsyncStream<Void>.makeStream()
        let process = fixture.process(onLocation: {
            queried.fulfill()
            for await _ in gate.stream {}
        })
        let runner = fixture.runner(process, peers: .init([]))
        let first = Task { try await runner.readServingSnapshot() }
        await fulfillment(of: [queried], timeout: 5)
        await runner.stopResidentReads()
        gate.continuation.finish()
        await assertFailure(HelperExecutionError.cancelled) { try await first.value }
        try FileManager.default.moveItem(at: fixture.bundle, to: fixture.home.appendingPathComponent("old.app"))
        await assertFailure(HelperExecutionError.cancelled) { try await runner.readServingSnapshot() }
        XCTAssertEqual(process.commands, [.location])
    }

    func testStoppedPairingResolverAlsoClosesTheQueuedRead() async throws {
        let started = expectation(description: "pairing in progress")
        let gate = AsyncStream<Void>.makeStream()
        let session = ResidentHelperSession(resolve: {
            started.fulfill()
            for await _ in gate.stream {}
            throw ResidentHelperFailure.stopped
        }, launch: { _ in
            XCTFail("stopped resolver launched a child")
            throw ResidentHelperFailure.transport
        })
        let first = Task { try await session.read(.serving(recentLimit: 1)) }
        await fulfillment(of: [started], timeout: 5)
        let second = Task { try await session.read(.serving(recentLimit: 2)) }
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while !(await session.hasWaitingRead), ContinuousClock.now < deadline {
            try await Task.sleep(for: .milliseconds(10))
        }
        let waiting = await session.hasWaitingRead
        XCTAssertTrue(waiting)
        gate.continuation.finish()
        await assertFailure(ResidentHelperFailure.stopped) { try await first.value }
        await assertFailure(ResidentHelperFailure.stopped) { try await second.value }
        await session.stop()
    }

    func testOptInRejectsOwnedHomeOutsideTemporaryRoot() async throws {
        let fixture = try makeFixture()
        // Use the system's per-user temporary directory as an existing, owned
        // directory outside /tmp. Only the fake process receives this HOME.
        var buffer = [CChar](repeating: 0, count: Int(PATH_MAX))
        let size = confstr(_CS_DARWIN_USER_TEMP_DIR, &buffer, buffer.count)
        XCTAssertTrue((1...buffer.count).contains(size))
        let spelling = String(decoding: buffer.prefix { $0 != 0 }.map { UInt8(bitPattern: $0) }, as: UTF8.self)
        let path = try NativeOwnershipSession.physicalPath(URL(fileURLWithPath: spelling))
        XCTAssertFalse(path.hasPrefix("/private/tmp/"))
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: payload)])
        let peers = RoutingPeers([])
        let runner = EmbeddedHelperRunner(appBundleURL: fixture.bundle, process: process, environment: ["HOME": path],
            ownershipSession: NativeOwnershipSession(), pairedUsageHelper: true,
            residentReadEnvironment: ["AGENTDECK_TEST_HOME": path, "AGENTDECK_RESIDENT_READS": "1"],
            residentSession: ResidentHelperSession(launch: peers.launch))
        do {
            _ = try await runner.sessionScopeView(Self.selection)
        } catch { XCTFail("non-isolated HOME entered resident routing: \(error)") }
        XCTAssertEqual(process.commands, [.location, .single])
        XCTAssertEqual(peers.launchCount, 0)
    }

    func testDeadlineRejectionTimesOutWithoutFallbackAndKeepsConnection() async throws {
        let fixture = try makeFixture()
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        let peer = RoutingPeer { request in
            request.id == 1 ? .error("deadline_exceeded") : .data(payload)
        }
        let process = fixture.process()
        let peers = RoutingPeers([peer])
        let runner = fixture.runner(process, peers: peers)
        await assertFailure(HelperExecutionError.timedOut) { try await runner.readServingSnapshot() }
        XCTAssertFalse(peer.reaped)
        let view = try await runner.sessionScopeView(Self.selection)
        XCTAssertEqual(view, Self.view(Self.selection))
        XCTAssertEqual(peer.requests.map(\.id), [1, 2])
        XCTAssertEqual(peers.launchCount, 1)
        XCTAssertEqual(process.commands, [.location, .version, .location])
        await runner.stopResidentReads()
    }

    func testFallbackRechecksRootBeforeStartingFiniteRead() async throws {
        try await checkFallbackReplacement(beforeRead: true)
    }

    func testFallbackRechecksRootBeforeDeliveringFiniteResult() async throws {
        try await checkFallbackReplacement(beforeRead: false)
    }

    private func checkFallbackReplacement(beforeRead: Bool) async throws {
        let fixture = try makeFixture()
        let snapshot = try servingCoordinatorFixture(id: "finite-replaced", full: true)
        let payload = try Self.envelope("desktop.serving", snapshot)
        let peer = RoutingPeer { _ in .miss }
        let process = fixture.process(finite: [.serving: .init(exitStatus: 0, stdout: payload)], onFinite: {
            if !beforeRead { fixture.replaceRoot() }
        }, onLocation: {
            if beforeRead && !peer.requests.isEmpty { fixture.replaceRoot() }
        })
        let runner = fixture.runner(process, peers: .init([peer]))
        await assertFailure(ResidentHelperFailure.pairingChanged) { try await runner.readServingSnapshot() }
        XCTAssertEqual(process.commands, beforeRead
            ? [.location, .version, .location]
            : [.location, .version, .location, .serving])
        XCTAssertTrue(peer.reaped)
        await runner.stopResidentReads()
    }

    func testFastExitingChildrenAreReapedUnderLoad() async throws {
        let width = 16
        for batch in 0..<100 {
            let done = XCTestExpectation(description: "reaped batch \(batch)")
            done.expectedFulfillmentCount = width
            var children: [ResidentProcess] = []
            defer { for child in children { child.closePipes() } }
            for _ in 0..<width {
                let child = try ResidentProcess.spawn(executable: "/bin/sh",
                    arguments: ["-c", "printf 'state_ownership_refused\\n' >&2"],
                    environment: ["PATH": "/usr/bin:/bin"])
                children.append(child)
                Task.detached {
                    await child.waitForExit()
                    done.fulfill()
                }
            }
            let result = await XCTWaiter.fulfillment(of: [done], timeout: 5)
            // Observe without ever stealing the reaper's ownership of a PID.
            let outstanding = children.filter { child in
                var info = siginfo_t()
                var status: Int32
                repeat {
                    status = waitid(P_PID, id_t(child.pid), &info, WEXITED | WNOHANG | WNOWAIT)
                } while status == -1 && errno == EINTR
                return status != -1 || errno != ECHILD
            }.map(\.pid)
            guard result == .completed, outstanding.isEmpty else {
                XCTFail("batch \(batch) wait \(result), unreaped children \(outstanding)")
                return
            }
        }
    }

    func testChildExitsWithoutAWaiterAndAcceptsLateWaiters() async throws {
        let pid = try suspendedShell()
        let child = ResidentChild(pid)
        child.signal(SIGKILL)
        let reaped = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in child.isReaped }, object: nil)
        await fulfillment(of: [reaped], timeout: 5)
        var info = siginfo_t()
        let status = waitid(P_PID, id_t(pid), &info, WEXITED | WNOHANG | WNOWAIT)
        let error = errno
        XCTAssertEqual(status, -1)
        XCTAssertEqual(error, ECHILD)

        let late = expectation(description: "exit was retained for late waiters")
        late.expectedFulfillmentCount = 2
        for _ in 0..<2 {
            Task {
                await child.waitForExit()
                late.fulfill()
            }
        }
        await fulfillment(of: [late], timeout: 5)
    }

    // The wait primitive itself fails: the child must still be ended and
    // collected, and nobody may be left waiting for it.
    func testUnusableWaitKillsAndCollectsTheChild() async throws {
        let pid = try suspendedShell()
        let child = ResidentChild(pid, observe: { _, _ in
            errno = EINVAL
            return -1
        })
        let collected = XCTestExpectation(description: "waiter resumed")
        Task {
            await child.waitForExit()
            collected.fulfill()
        }
        await assertChildCollected(pid, after: [collected])
        XCTAssertTrue(child.isReaped)
    }

    private func suspendedShell() throws -> pid_t {
        var attrs: posix_spawnattr_t?
        guard posix_spawnattr_init(&attrs) == 0 else { throw ResidentHelperFailure.transport }
        defer { posix_spawnattr_destroy(&attrs) }
        let flags = Int16(POSIX_SPAWN_START_SUSPENDED | POSIX_SPAWN_CLOEXEC_DEFAULT)
        guard posix_spawnattr_setflags(&attrs, flags) == 0 else { throw ResidentHelperFailure.transport }
        var args = [strdup("/bin/sh"), strdup("-c"), strdup("exit 0"), nil]
        defer { for arg in args { free(arg) } }
        var environment: [UnsafeMutablePointer<CChar>?] = [nil]
        var pid: pid_t = 0
        guard posix_spawn(&pid, "/bin/sh", nil, &attrs, &args, &environment) == 0 else {
            throw ResidentHelperFailure.transport
        }
        return pid
    }

    func testRealStderrRefusalClosesWithoutFiniteFallback() async throws {
        let fixture = try makeFixture()
        for code in ["state_ownership_refused", "resident_identity_changed"] {
            let process = fixture.process()
            let session = ResidentHelperSession(launch: { pair in
                try ResidentProcess.spawn(executable: "/bin/sh", arguments: ["-c", "printf '%s\\n' \(code) >&2"],
                    environment: pair.environment)
            })
            let runner = fixture.runner(process, peers: .init([]), session: session)
            let finished = expectation(description: "stderr refusal and child exit: \(code)")
            let read = Task {
                await self.assertFailure(ResidentHelperFailure.pairingChanged) { try await runner.readServingSnapshot() }
                await runner.stopResidentReads()
                finished.fulfill()
            }
            await fulfillment(of: [finished], timeout: 10)
            read.cancel()
            XCTAssertEqual(process.commands, [.location, .version])
        }
    }

    func testRootReplacedBeforeDataDeliveryRejectsReply() async throws {
        let fixture = try makeFixture()
        let payload = try Self.envelope("desktop.session-scope", Self.view(Self.selection))
        let peer = RoutingPeer { _ in
            fixture.replaceRoot()
            return .data(payload)
        }
        let process = fixture.process()
        let runner = fixture.runner(process, peers: .init([peer]))
        await assertFailure(ResidentHelperFailure.pairingChanged) { try await runner.sessionScopeView(Self.selection) }
        XCTAssertTrue(peer.reaped)
        XCTAssertEqual(process.commands, [.location, .version])
        await runner.stopResidentReads()
    }

    func testFullQueueUsesFiniteForLatestAndRequiredReads() async throws {
        let fixture = try makeFixture()
        let requestSeen = expectation(description: "resident read occupies the active slot")
        let peer = RoutingPeer { _ in
            requestSeen.fulfill()
            return .hold
        }
        let firstView = Self.view(Self.selection)
        let payload = try Self.envelope("desktop.session-scope", firstView)
        let process = fixture.process(finite: [.single: .init(exitStatus: 0, stdout: payload)])
        let peers = RoutingPeers([peer])
        let session = ResidentHelperSession(launch: peers.launch)
        let runner = fixture.runner(process, peers: peers, session: session)
        let active = Task { try await runner.sessionScopeView(Self.selection) }
        await fulfillment(of: [requestSeen], timeout: 5)
        let required = Task { try await runner.sessionScopeBatch(scope: .work, recentLimit: 2, asOf: Self.asOf) }
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while !(await session.hasWaitingRead), ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
        let waiting = await session.hasWaitingRead
        XCTAssertTrue(waiting)
        do {
            let latest = try await runner.sessionScopeView(Self.selection)
            XCTAssertEqual(latest, firstView)
        } catch { XCTFail("latest view dropped: \(error)") }
        let overflow = try await runner.sessionScopeView(Self.selection, recentLimit: 3, generationID: "generation", asOf: Self.asOf)
        XCTAssertEqual(overflow, firstView)
        XCTAssertFalse(peer.reaped, "queue pressure is independent of child failure")
        XCTAssertEqual(process.commands.filter { $0 == .single }.count, 2)
        XCTAssertFalse(process.commands.contains(.batch))
        await runner.stopResidentReads()
        await assertFailure(HelperExecutionError.cancelled) { try await active.value }
        await assertFailure(HelperExecutionError.cancelled) { try await required.value }
        XCTAssertTrue(peer.reaped)
    }

    func testExpiredReadCannotRetryOrReturnAResultAfterShutdown() async throws {
        let fixture = try makeFixture()
        let clock = RoutingClock()
        let snapshot = try servingCoordinatorFixture(id: "late", full: true)
        let payload = try Self.envelope("desktop.serving", snapshot)
        let peer = RoutingPeer { _ in
            clock.expire()
            return .data(payload)
        }
        let process = fixture.process()
        let peers = RoutingPeers([peer])
        let session = ResidentHelperSession(launch: peers.launch, now: clock.now)
        let runner = fixture.runner(process, peers: peers, session: session)
        await assertFailure(HelperExecutionError.timedOut) { try await runner.readServingSnapshot() }
        XCTAssertEqual(peer.requests.map(\.op), ["serving"])
        XCTAssertTrue(peer.reaped)
        XCTAssertEqual(process.commands, [.location, .version])
        await runner.stopResidentReads()
        await assertFailure(HelperExecutionError.cancelled) { try await runner.readServingSnapshot() }
        XCTAssertEqual(process.commands, [.location, .version])
    }

    func testV1ScanAndV2BootstrapRemainFiniteAndKeepTheirTerminals() async throws {
        let fixture = try makeFixture()
        let snapshot = try servingCoordinatorFixture(id: "stream", full: true)
        let chunks = try snapshotChunkLines(JSONEncoder().encode(snapshot.payload), chunkBytes: 64 * 1024)
        let snapshotOutput = chunks.reduce(into: Data()) { bytes, chunk in
            bytes.append(chunk)
            bytes.append(10)
        }
        let bootstrapOutput = try usageRoundPublication(snapshot) + usageRoundStream(scan: false, publicationID: snapshot.header.publicationID)
        let process = fixture.process(finite: [
            .scan: .init(exitStatus: 0, stdout: successfulScanStream()),
            .snapshot: .init(exitStatus: 0, stdout: snapshotOutput),
            .bootstrap: .init(exitStatus: 0, stdout: bootstrapOutput),
        ])
        let peers = RoutingPeers([])
        let runner = fixture.runner(process, peers: peers)
        let legacy = try await runner.snapshot()
        let prepared = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
        XCTAssertEqual(legacy, snapshot.payload)
        XCTAssertEqual(prepared, snapshot)
        XCTAssertEqual(process.commands, [.location, .scan, .snapshot, .location, .bootstrap])
        let snapshotArguments = try XCTUnwrap(process.arguments(for: .snapshot))
        XCTAssertEqual(Array(snapshotArguments.dropLast()),
            ["--format", "json", "desktop", "snapshot", "--wire-version", "1", "--recent-limit", "6", "--stream", "--request-id"])
        XCTAssertNotNil(snapshotArguments.last.flatMap(UUID.init(uuidString:)))
        XCTAssertEqual(peers.launchCount, 0)

        let failing = fixture.process(finite: [
            .scan: .init(exitStatus: 1, stdout: successfulScanStream()),
            .bootstrap: .init(exitStatus: 1, stdout: try usageRoundPublication(snapshot)),
        ])
        let failed = fixture.runner(failing, peers: peers)
        await assertFailure(HelperExecutionError.nonZeroExit(1)) { try await failed.snapshot() }
        await assertFailure(HelperExecutionError.nonZeroExit(1)) {
            try await failed.bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
        }
        XCTAssertEqual(failing.commands, [.location, .scan, .location, .bootstrap])
        XCTAssertEqual(peers.launchCount, 0)
    }

    func testEmptyServingStateAndPendingMigrationDoNotStartResident() async throws {
        let fixture = try makeFixture(seed: false)
        let empty = fixture.process()
        let peers = RoutingPeers([])
        let emptyRunner = fixture.runner(empty, peers: peers)
        await assertFailure(HelperExecutionError.nonZeroExit(1)) { try await emptyRunner.readServingSnapshot() }
        XCTAssertEqual(empty.commands, [.location])
        XCTAssertEqual(peers.launchCount, 0)
        try fixture.seed()

        let snapshot = try servingCoordinatorFixture(id: "migrated", full: true)
        let payload = try Self.envelope("desktop.serving", snapshot)
        let process = fixture.process(locations: [.migration, .dev], finite: [.serving: .init(exitStatus: 0, stdout: payload)])
        let runner = fixture.runner(process, peers: peers)
        let restored = try await runner.readServingSnapshot()
        XCTAssertEqual(restored, snapshot)
        XCTAssertEqual(process.commands, [.location, .migrate, .location, .serving])
        XCTAssertEqual(peers.launchCount, 0)
    }

    func testSessionShutdownKillsStoppedHelper() async throws {
        let fixture = try makeFixture()
        let stopped = XCTestExpectation(description: "collector saw SIGSTOP")
        let killed = XCTestExpectation(description: "collector saw SIGKILL")
        let launched = XCTestExpectation(description: "session owns the stopped helper")
        let child = try ResidentProcess.spawn(executable: "/bin/sh",
            arguments: ["-c", "trap '' TERM; kill -STOP $$; exit 0"], environment: ["PATH": "/usr/bin:/bin"],
            didObserve: { code, status in
                if code == CLD_STOPPED && status == SIGSTOP { stopped.fulfill() }
                if code == CLD_KILLED && status == SIGKILL { killed.fulfill() }
            })
        let session = ResidentHelperSession(timing: .init(terminateAfter: .milliseconds(10), killAfter: .milliseconds(50)),
            launch: { _ in
                launched.fulfill()
                return child
            })
        let runner = fixture.runner(fixture.process(), peers: .init([]), session: session)
        let settled = XCTestExpectation(description: "stopped read settled")
        Task {
            await self.assertFailure(HelperExecutionError.cancelled) { try await runner.readServingSnapshot() }
            settled.fulfill()
        }
        await fulfillment(of: [launched, stopped], timeout: 5)
        let closed = XCTestExpectation(description: "shutdown completed")
        Task {
            await runner.stopResidentReads()
            closed.fulfill()
        }
        await assertChildCollected(child.pid, after: [killed, closed, settled])
    }

    func testSuspendedLaunchAllowsKillBeforeExit() async throws {
        let pid = try suspendedShell()
        let stopped = XCTestExpectation(description: "collector saw suspended launch")
        let killed = XCTestExpectation(description: "collector saw SIGKILL")
        let child = ResidentChild(pid, didObserve: { code, status in
            if code == CLD_STOPPED { stopped.fulfill() }
            if code == CLD_KILLED && status == SIGKILL { killed.fulfill() }
        })
        await fulfillment(of: [stopped], timeout: 5)
        let collected = XCTestExpectation(description: "waiter resumed")
        // Never call signal on the test executor: a broken collector could
        // hold its lock until the timeout cleanup below releases the child.
        DispatchQueue.global().async { child.signal(SIGKILL) }
        Task {
            await child.waitForExit()
            collected.fulfill()
        }
        await assertChildCollected(pid, after: [killed, collected])
    }

    private func assertChildCollected(_ pid: pid_t, after events: [XCTestExpectation],
                                      file: StaticString = #filePath, line: UInt = #line) async {
        let result = await XCTWaiter.fulfillment(of: events, timeout: 3)
        var info = siginfo_t()
        var status: Int32
        repeat {
            status = waitid(P_PID, id_t(pid), &info, WEXITED | WNOHANG | WNOWAIT)
        } while status == -1 && errno == EINTR
        let gone = status == -1 && errno == ECHILD
        guard result == .completed, gone else {
            // Only rescue the recorded, still-owned stopped child. Do not
            // consume its exit status: the original waiter must finish.
            if status == 0 && (info.si_pid == 0 || (info.si_pid == pid && info.si_code == CLD_STOPPED)) {
                Darwin.kill(pid, SIGKILL)
            }
            XCTFail("child \(pid) did not complete shutdown in time: \(result), reaped: \(gone)", file: file, line: line)
            return
        }
    }

    private static let asOf = "2026-08-13T10:00:00Z"
    private static let selection = DesktopSessionScopeSelectionV1(scope: .work, client: "all", period: "today")

    private static func view(_ selection: DesktopSessionScopeSelectionV1, reason: String? = nil) -> DesktopSessionScopeViewV1 {
        let available = reason == nil
        return .init(available: available, reason: reason, default: .init(confirmed: true, value: .work, revision: 1, reason: nil),
            selection: selection, publicationID: available ? "published" : nil, generatedAt: available ? asOf : nil,
            originCoverage: available ? originCoverage : nil,
            counts: available ? .init(sessions: 0, projects: 0, knownDurationMS: 0, missingDurationCount: 0) : nil,
            recent: [], workSignals: .unavailable, generationID: available ? "generation" : nil)
    }

    private static let originCoverage = try! JSONDecoder().decode(DesktopSessionOriginCoverageV1.self,
        from: Data(#"{"complete":true,"unknown_count":0}"#.utf8))

    private struct ScopeBatch: Encodable { let views: [DesktopSessionScopeViewV1] }

    private static func envelope<Value: Encodable>(_ command: String, _ value: Value) throws -> Data {
        try JSONSerialization.data(withJSONObject: [
            "schema_version": 1, "command": command, "data": JSONSerialization.jsonObject(with: JSONEncoder().encode(value)),
        ])
    }

    private func assertFailure<Value, Failure: Error & Equatable>(_ expected: Failure,
        file: StaticString = #filePath, line: UInt = #line, _ read: () async throws -> Value) async {
        do {
            _ = try await read()
            XCTFail("read unexpectedly succeeded", file: file, line: line)
        } catch {
            XCTAssertEqual(error as? Failure, expected, file: file, line: line)
        }
    }

    private static func ownsDirectory(_ path: String) -> Bool {
        var entry = stat()
        return lstat(path, &entry) == 0 && entry.st_mode & S_IFMT == S_IFDIR && entry.st_uid == getuid()
    }

    private func makeFixture(seed: Bool = true) throws -> RoutingFixture {
        let environment = ProcessInfo.processInfo.environment
        let rootPath = try XCTUnwrap(environment["AGENTDECK_RESIDENT_XCTEST_ROOT"]
            ?? environment["AGENTDECK_TEST_HOME"].map { URL(fileURLWithPath: $0).deletingLastPathComponent().path })
        guard rootPath.hasPrefix("/private/tmp/"),
              try NativeOwnershipSession.physicalPath(URL(fileURLWithPath: rootPath)) == rootPath,
              Self.ownsDirectory(rootPath) else { throw ResidentHelperFailure.pairingChanged }

        // The hosted runner supplies tmp. The local test script only
        // creates home, and multiple test processes can race to add tmp.
        let directory = rootPath + "/tmp"
        var entry = stat()
        if lstat(directory, &entry) != 0 {
            guard errno == ENOENT, Darwin.mkdir(directory, 0o700) == 0 || errno == EEXIST else {
                throw POSIXError(.init(rawValue: errno) ?? .EIO)
            }
        }
        guard Self.ownsDirectory(directory) else { throw ResidentHelperFailure.pairingChanged }
        var template = (directory + "/agentdeck-read-routing.XXXXXX").utf8CString
        let path = try template.withUnsafeMutableBufferPointer {
            try String(cString: XCTUnwrap(mkdtemp(XCTUnwrap($0.baseAddress))))
        }
        let root = URL(fileURLWithPath: path, isDirectory: true)
        addTeardownBlock { try FileManager.default.removeItem(at: root) }
        return try RoutingFixture(directory: root, seed: seed)
    }
}

private extension ResidentHelperSession {
    func interruptRetirement(of peer: RoutingPeer, stop: Bool) async {
        // Exit can only be processed on this actor after stop/discard has
        // recorded its decision and suspended waiting for the child.
        Task { peer.allowReap() }
        if stop { await self.stop() } else { await discardPairing() }
    }
}

private struct RoutingFixture {
    let home: URL
    let root: URL
    let bundle: URL

    init(directory: URL, seed: Bool) throws {
        let home = directory.appendingPathComponent("home", isDirectory: true)
        try Self.makeDirectory(home)
        self.home = URL(fileURLWithPath: try NativeOwnershipSession.physicalPath(home), isDirectory: true)
        root = self.home.appendingPathComponent(".agentdeck-dev", isDirectory: true)
        bundle = directory.appendingPathComponent("RoutingFixture.app", isDirectory: true)
        let contents = bundle.appendingPathComponent("Contents", isDirectory: true)
        let helpers = contents.appendingPathComponent("Helpers", isDirectory: true)
        for path in [bundle, contents, helpers] { try Self.makeDirectory(path) }
        try Self.makeFile(helpers.appendingPathComponent("agentdeck"), mode: 0o700)
        if seed { try self.seed() }
    }

    private static func makeDirectory(_ url: URL) throws {
        guard Darwin.mkdir(url.path, 0o700) == 0 else { throw POSIXError(.init(rawValue: errno) ?? .EIO) }
    }

    // Create the empty fixture at its final path. Foundation's atomic writes
    // may stage a file outside the hosted test sandbox before renaming it.
    private static func makeFile(_ url: URL, mode: mode_t) throws {
        let fd = Darwin.open(url.path, O_CREAT | O_EXCL | O_WRONLY | O_CLOEXEC | O_NOFOLLOW, mode)
        guard fd >= 0 else { throw POSIXError(.init(rawValue: errno) ?? .EIO) }
        if fchmod(fd, mode) != 0 {
            let error = errno
            Darwin.close(fd)
            throw POSIXError(.init(rawValue: error) ?? .EIO)
        }
        guard Darwin.close(fd) == 0 else { throw POSIXError(.init(rawValue: errno) ?? .EIO) }
    }

    func replaceRoot() {
        do {
            try FileManager.default.moveItem(at: root, to: home.appendingPathComponent("old"))
            try seed()
        } catch { XCTFail("could not replace root: \(error)") }
    }

    func redirectHome() throws {
        let moved = home.deletingLastPathComponent().appendingPathComponent("previous-home")
        try FileManager.default.moveItem(at: home, to: moved)
        try FileManager.default.createSymbolicLink(at: home, withDestinationURL: moved)
    }

    func seed() throws {
        try Self.makeDirectory(root)
        try Self.makeFile(root.appendingPathComponent("agentdeck.sqlite3"), mode: 0o600)
    }

    func process(locations: [RoutingProcess.Location] = [.dev], finite: [RoutingProcess.Command: HelperProcessOutput] = [:],
                 onFinite: @escaping @Sendable () -> Void = {},
                 onLocation: @escaping @Sendable () async -> Void = {},
                 onMigrate: @escaping @Sendable () async throws -> Void = {}) -> RoutingProcess {
        RoutingProcess(root: root, locations: locations, finite: finite, onFinite: onFinite, onLocation: onLocation, onMigrate: onMigrate)
    }

    func runner(_ process: RoutingProcess, peers: RoutingPeers, flag: String? = "1", testHome: String? = nil,
                paired: Bool = true, session: ResidentHelperSession? = nil,
                timeout: Duration = EmbeddedHelperRunner.defaultTimeout, appBundle: URL? = nil,
                now: @escaping @Sendable () -> ContinuousClock.Instant = { ContinuousClock.now }) -> EmbeddedHelperRunner {
        var settings = ["AGENTDECK_TEST_HOME": testHome ?? home.path]
        settings["AGENTDECK_RESIDENT_READS"] = flag
        return EmbeddedHelperRunner(appBundleURL: appBundle ?? bundle, process: process, environment: ["HOME": home.path], timeout: timeout,
            ownershipSession: NativeOwnershipSession(), pairedUsageHelper: paired,
            residentReadEnvironment: settings, residentSession: session ?? ResidentHelperSession(launch: peers.launch),
            residentNow: now)
    }
}

private final class RoutingClock: @unchecked Sendable {
    private let lock = NSLock()
    private var expirationOffset = Duration.zero

    func now() -> ContinuousClock.Instant { lock.withLock { ContinuousClock.now.advanced(by: expirationOffset) } }
    func expire() { lock.withLock { expirationOffset = .seconds(60) } }
}

private final class RoutingProcess: EmbeddedHelperProcess, @unchecked Sendable {
    enum Location: Equatable { case dev, moved, installed, migration }
    enum Command: Equatable, Hashable { case location, version, serving, single, batch, migrate, scan, snapshot, bootstrap }
    private struct Call {
        let command: Command
        let arguments: [String]
        let timeout: Duration
    }

    private let root: URL
    private let finite: [Command: HelperProcessOutput]
    private let onFinite: @Sendable () -> Void
    private let onLocation: @Sendable () async -> Void
    private let onMigrate: @Sendable () async throws -> Void
    private let lock = NSLock()
    private var locations: [Location]
    private var calls: [Call] = []
    var commands: [Command] { lock.withLock { calls.map(\.command) } }

    init(root: URL, locations: [Location], finite: [Command: HelperProcessOutput],
         onFinite: @escaping @Sendable () -> Void, onLocation: @escaping @Sendable () async -> Void,
         onMigrate: @escaping @Sendable () async throws -> Void) {
        self.root = root
        self.locations = locations
        self.finite = finite
        self.onFinite = onFinite
        self.onLocation = onLocation
        self.onMigrate = onMigrate
    }

    func arguments(for command: Command) -> [String]? { lock.withLock { calls.last { $0.command == command }?.arguments } }
    func budget(for command: Command) -> Duration? { lock.withLock { calls.last { $0.command == command }?.timeout } }

    func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
        let command: Command
        if arguments.contains("state-location") { command = .location }
        else if arguments.contains("version") { command = .version }
        else if arguments.contains("session-scope") { command = arguments.contains("--batch") ? .batch : .single }
        else if arguments.contains("snapshot") { command = arguments.contains("--stream") ? .snapshot : .serving }
        else if arguments.contains("scan") { command = .scan }
        else if arguments.contains("bootstrap") { command = .bootstrap }
        else if arguments.contains("migrate") { command = .migrate }
        else { throw HelperExecutionError.launchFailed }
        lock.withLock { calls.append(.init(command: command, arguments: arguments, timeout: timeout)) }

        switch command {
        case .location:
            await onLocation()
            let location = lock.withLock { locations.count > 1 ? locations.removeFirst() : locations[0] }
            let path = location == .moved ? root.deletingLastPathComponent().appendingPathComponent("moved").path : root.path
            return .init(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
                "schema_version": 1, "command": "desktop.state-location", "partial": false,
                "data": ["installed": location == .installed, "state_root": path, "migration_required": location == .migration],
            ]))
        case .version:
            return .init(exitStatus: 0, stdout: Data(#"{"schema_version":1,"command":"version","partial":false,"data":{"version":"test","commit":"sha","branch":"topic","build_time":"test","go_version":"test"}}"#.utf8))
        case .migrate:
            try await onMigrate()
            lock.withLock { if locations == [.migration] { locations = [.dev] } }
            return .init(exitStatus: 0, stdout: Data())
        default:
            onFinite()
            guard let output = finite[command] else { return .init(exitStatus: 1, stdout: Data()) }
            if command == .snapshot, let flag = arguments.firstIndex(of: "--request-id"), flag + 1 < arguments.count {
                let lines = output.stdout.split(separator: 10).map { Data($0) }
                if let payload = try? decodeDesktopSnapshotStream(lines) {
                    let answered = HelperProcessOutput(exitStatus: 0, stdout: payload).answering(arguments[flag + 1]).stdout
                    let rechunked = try snapshotChunkLines(answered, chunkBytes: 64 * 1024).reduce(into: Data()) {
                        $0.append($1); $0.append(10)
                    }
                    return .init(exitStatus: output.exitStatus, stdout: rechunked, stderr: output.stderr,
                        stdoutTruncated: output.stdoutTruncated, stderrTruncated: output.stderrTruncated)
                }
            }
            return answeringRequest(output, arguments)
        }
    }

    func runLines(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
                  maximumLineBytes: Int, maximumLines: Int) async throws -> HelperProcessLinesOutput {
        let output = try await run(executableURL: executableURL, arguments: arguments, environment: environment, timeout: timeout)
        return .init(exitStatus: output.exitStatus, stdoutLines: output.stdout.split(separator: 10).map { Data($0) },
            stdoutBytes: output.stdout.count, stderr: output.stderr, stdoutLineTruncated: output.stdoutTruncated,
            stderrTruncated: output.stderrTruncated)
    }
}

private final class RoutingPeers: @unchecked Sendable {
    private let lock = NSLock()
    private let peers: [RoutingPeer]
    private var launches = 0
    var launchCount: Int { lock.withLock { launches } }

    init(_ peers: [RoutingPeer]) { self.peers = peers }

    func launch(_ pair: ResidentHelperPairing) throws -> any ResidentHelperTransport {
        try lock.withLock {
            let index = launches
            launches += 1
            XCTAssertEqual(pair.environment["HOME"], pair.environment["AGENTDECK_TEST_HOME"])
            guard peers.indices.contains(index) else { throw ResidentHelperFailure.transport }
            return peers[index]
        }
    }
}

private final class RoutingPeer: ResidentHelperTransport, @unchecked Sendable {
    struct Request: Decodable, Equatable, Sendable {
        struct Params: Decodable, Equatable, Sendable {
            var scope: String?
            var client: String?
            var period: String?
            var recent_limit: Int?
            var request_id: String?
            var generation_id: String?
            var as_of: String?
        }
        let id: Int
        let op: String
        let params: Params
    }

    enum Reply { case data(Data), miss, error(String), eof, hold }

    private let lock = NSLock()
    private let protocolVersion: Int
    private let refuseHandshake: Bool
    private let waitForReap: (@Sendable () -> Void)?
    private let lateReply: Data?
    /// The real helper returns the frame's `request_id` in the quota section.
    private let echoesRequestID: Bool
    private let answer: @Sendable (Request) -> Reply
    private let diagnostics = AsyncStream<Void>.makeStream()
    private let exit = AsyncStream<Void>.makeStream()
    private var recorded: [Request] = []
    private var cancellations = 0
    private var didReap = false
    private var closed = false
    private var buffer = Data()
    private var waiter: (Int, CheckedContinuation<Data, Never>)?
    var requests: [Request] { lock.withLock { recorded } }
    var cancelCount: Int { lock.withLock { cancellations } }
    var reaped: Bool { lock.withLock { didReap } }

    init(protocolVersion: Int = 1, refuseHandshake: Bool = false, waitForReap: (@Sendable () -> Void)? = nil,
         lateReply: Data? = nil, echoesRequestID: Bool = true, _ answer: @escaping @Sendable (Request) -> Reply) {
        self.protocolVersion = protocolVersion
        self.refuseHandshake = refuseHandshake
        self.waitForReap = waitForReap
        self.lateReply = lateReply
        self.echoesRequestID = echoesRequestID
        self.answer = answer
    }

    func write(_ bytes: Data, completion: @escaping @Sendable (Bool) -> Void) {
        do {
            let body = Data(bytes.dropFirst(4))
            var frame = try XCTUnwrap(JSONSerialization.jsonObject(with: body) as? [String: Any])
            switch frame["type"] as? String {
            case "hello":
                if refuseHandshake { closePipes(); break }
                frame["type"] = "ack"
                frame["protocol"] = protocolVersion
                try send(frame)
            case "request":
                let request = try JSONDecoder().decode(Request.self, from: body)
                lock.withLock { recorded.append(request) }
                var reply = answer(request)
                if echoesRequestID, case .data(let data) = reply, let requestID = request.params.request_id {
                    reply = .data(HelperProcessOutput(exitStatus: 0, stdout: data).answering(requestID).stdout)
                }
                try send(reply, session: frame["session"], id: request.id)
            case "cancel":
                lock.withLock { cancellations += 1 }
                let id = try XCTUnwrap(frame["id"] as? Int)
                if let lateReply { try send(.data(lateReply), session: frame["session"], id: id) }
            case "stop":
                closePipes()
            default:
                XCTFail("unexpected frame: \(frame["type"] ?? "missing type")")
                closePipes()
            }
            completion(true)
        } catch {
            XCTFail("could not decode or send fixture frame: \(error)")
            closePipes()
            completion(false)
        }
    }

    private func send(_ reply: Reply, session: Any?, id: Int) throws {
        var frame: [String: Any] = ["type": "result", "id": id, "session": try XCTUnwrap(session)]
        switch reply {
        case .data(let data): frame["data"] = try JSONSerialization.jsonObject(with: data)
        case .miss: frame["miss"] = true
        case .error(let code):
            frame["type"] = "error"
            frame["error"] = ["code": code, "message": "fixture"]
        case .eof: closePipes(); return
        case .hold: return
        }
        try send(frame)
    }

    private func send(_ frame: [String: Any]) throws {
        let body = try JSONSerialization.data(withJSONObject: frame)
        var length = UInt32(body.count).bigEndian
        var message = withUnsafeBytes(of: &length) { Data($0) }
        message.append(body)
        lock.withLock {
            buffer.append(message)
            if let (count, continuation) = waiter {
                waiter = nil
                continuation.resume(returning: take(count))
            }
        }
    }

    func read(_ count: Int) async throws -> Data {
        await withCheckedContinuation { continuation in
            lock.withLock {
                if buffer.count >= count || closed {
                    continuation.resume(returning: take(min(count, buffer.count)))
                } else {
                    waiter = (count, continuation)
                }
            }
        }
    }

    private func take(_ count: Int) -> Data {
        let result = Data(buffer.prefix(count))
        buffer.removeFirst(count)
        return result
    }

    func drainDiagnostics() async throws {
        for await _ in diagnostics.stream {}
        if refuseHandshake { throw ResidentHelperFailure.pairingChanged }
    }

    func finishInput() { closePipes() }

    func closePipes() {
        lock.withLock {
            closed = true
            if let (_, continuation) = waiter {
                waiter = nil
                continuation.resume(returning: Data())
            }
        }
        diagnostics.continuation.finish()
        if waitForReap == nil { allowReap() }
    }

    func allowReap() { exit.continuation.finish() }
    func signal(_ signal: Int32) {
        closePipes()
        if signal == SIGKILL { allowReap() }
    }

    func waitForExit() async {
        waitForReap?()
        for await _ in exit.stream {}
        lock.withLock { didReap = true }
    }
}
