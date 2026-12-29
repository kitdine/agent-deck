import CryptoKit
import Darwin
import Foundation
import XCTest
@testable import AgentDeckShared

final class ResidentHelperSessionTests: XCTestCase {
    func testFixtureRootRejectsAliasAndMismatchedIdentity() throws {
        let env = ProcessInfo.processInfo.environment
        let rawRoot = try XCTUnwrap(env["AGENTDECK_RESIDENT_XCTEST_ROOT"])
        let identity = try XCTUnwrap(env["AGENTDECK_RESIDENT_XCTEST_ROOT_ID"])
        let root = try ResidentXCTestFixture.checkedRoot(rawRoot, identity: identity)
        let alias = "/tmp/\(root.lastPathComponent)"

        XCTAssertThrowsError(try ResidentXCTestFixture.checkedRoot(alias, identity: identity))
        XCTAssertThrowsError(try ResidentXCTestFixture.checkedRoot(rawRoot, identity: identity + "-stale"))
        XCTAssertThrowsError(try ResidentXCTestFixture.checkedRoot("/private/tmp", identity: identity))
    }

    func testConcurrentStartupReusesOneChild() async throws {
        let fixture = try ResidentXCTestFixture()
        let peers = ResidentTestPeers(fixture, modes: ["steady"])
        let pair = try fixture.pairing()
        let gate = ResidentPairGate()
        let session = ResidentHelperSession(resolve: { await gate.wait(); return pair }, timing: peers.timing, launch: peers.launch)
        let first = Task { try await session.read(.serving(recentLimit: 1)) }
        let second = Task { try await session.read(.serving(recentLimit: 2)) }
        do { try await waitForQueue(session) } catch {
            await gate.open()
            await session.stop()
            throw error
        }
        await gate.open()
        let replies = try await [first.value, second.value]
        XCTAssertEqual(try replies.map(resultID).sorted(), [1, 2])
        XCTAssertEqual(peers.launchCount, 1)
        await session.stop()
        assertReaped(try XCTUnwrap(peers.firstPID))
    }

    func testCancellationDiscardsLateResultAndLatestReplacesOnlyWaitingView() async throws {
        let fixture = try ResidentXCTestFixture()
        let peers = ResidentTestPeers(fixture, modes: ["late"])
        let session = try makeSession(fixture, peers)
        let first = Task { try await session.read(.serving(recentLimit: 1)) }
        let sent = try await peers.nextRequest()
        XCTAssertEqual(sent, 1)
        let waiting = Task { try await session.read(.serving(recentLimit: 2), queue: .latest("panel")) }
        try await waitForQueue(session)
        do {
            _ = try await session.read(.serving(recentLimit: 3), queue: .required)
            XCTFail("a required read displaced an existing queued view")
        } catch {
            XCTAssertEqual(error as? ResidentHelperFailure, .busy)
        }
        do {
            _ = try await session.read(.serving(recentLimit: 4), queue: .latest("other"))
            XCTFail("an unrelated view displaced the queued view")
        } catch {
            XCTAssertEqual(error as? ResidentHelperFailure, .busy)
        }
        let newest = Task { try await session.read(.serving(recentLimit: 5), queue: .latest("panel")) }
        await expectCancellation(waiting)
        first.cancel()
        await expectCancellation(first)
        let result = try await newest.value
        XCTAssertEqual(try resultID(result), 2)
        XCTAssertEqual(peers.launchCount, 1)
        await session.stop()
        assertReaped(try XCTUnwrap(peers.firstPID))
    }

    func testPrecancelledZeroBudgetReadReturnsCancellationWithoutStarting() async throws {
        try await assertZeroBudgetRead(cancelBeforeCall: true)
    }

    func testUncancelledZeroBudgetReadTimesOutWithoutStarting() async throws {
        try await assertZeroBudgetRead(cancelBeforeCall: false)
    }

    private func assertZeroBudgetRead(cancelBeforeCall: Bool) async throws {
        let fixture = try ResidentXCTestFixture()
        let peers = ResidentTestPeers(fixture, modes: ["steady"])
        let clock = ResidentTestInstant()
        let gate = ResidentPairGate()
        let session = ResidentHelperSession(resolve: {
            XCTFail("a zero-budget read attempted pairing")
            throw ResidentHelperFailure.transport
        }, timing: peers.timing, launch: peers.launch, now: clock.now)

        let caller = Task {
            await gate.wait()
            XCTAssertEqual(Task.isCancelled, cancelBeforeCall)
            return try await session.read(.serving(recentLimit: 1), timeout: .zero)
        }
        await gate.waitForCaller()
        if cancelBeforeCall { caller.cancel() }
        await gate.open()

        if cancelBeforeCall {
            await expectCancellation(caller)
        } else {
            do {
                _ = try await caller.value
                XCTFail("an uncancelled zero-budget read returned a value")
            } catch {
                XCTAssertEqual(error as? ResidentHelperFailure, .timedOut)
            }
        }

        let queued = await session.hasWaitingRead
        XCTAssertFalse(queued)
        XCTAssertEqual(peers.launchCount, 0)
        await session.stop()
    }

    func testCancellationWinsDuringTerminalSettlement() async throws {
        let context = try ResidentTerminalTestCase()
        let first = try await context.pauseAfterDecode()
        first.cancel()
        context.clock.advance(by: .seconds(11))
        context.gate.release()
        await expectCancellation(first)

        let next = try await context.session.read(.serving(recentLimit: 2))
        XCTAssertEqual(try resultID(next), 2)
        XCTAssertEqual(context.peers.launchCount, 1)
        XCTAssertTrue(context.gate.releasedInTime)
        await context.session.stop()
        assertReaped(try XCTUnwrap(context.peers.firstPID))
    }

    func testDeadlineWinsDuringTerminalSettlement() async throws {
        try await assertDeadlineWinsDuringTerminalSettlement(cancelAfterDeadline: false)
    }

    func testDeadlineBeforeCancellationWinsDuringTerminalSettlement() async throws {
        try await assertDeadlineWinsDuringTerminalSettlement(cancelAfterDeadline: true)
    }

    private func assertDeadlineWinsDuringTerminalSettlement(cancelAfterDeadline: Bool) async throws {
        let context = try ResidentTerminalTestCase()
        let first = try await context.pauseAfterDecode()
        context.clock.advance(by: .seconds(11))
        if cancelAfterDeadline { first.cancel() }
        context.gate.release()
        do {
            _ = try await first.value
            XCTFail("a terminal past the absolute deadline returned a value")
        } catch {
            XCTAssertEqual(error as? ResidentHelperFailure, .timedOut)
        }

        assertReaped(try XCTUnwrap(context.peers.firstPID))
        let next = try await context.session.read(.serving(recentLimit: 2))
        XCTAssertEqual(try resultID(next), 1)
        XCTAssertEqual(context.peers.launchCount, 2)
        XCTAssertTrue(context.peers.predecessorWasGone)
        XCTAssertTrue(context.gate.releasedInTime)
        await context.session.stop()
    }

    func testSuccessSettlesBeforeLaterCancellationAndDeadline() async throws {
        let context = try ResidentTerminalTestCase()
        let first = try await context.pauseAfterDecode()
        context.gate.release()
        let committed = try await first.value
        first.cancel()
        context.clock.advance(by: .seconds(11))
        XCTAssertEqual(try resultID(committed), 1)

        let next = try await context.session.read(.serving(recentLimit: 2))
        XCTAssertEqual(try resultID(next), 2)
        XCTAssertEqual(context.peers.launchCount, 1)
        XCTAssertTrue(context.gate.releasedInTime)
        await context.session.stop()
        assertReaped(try XCTUnwrap(context.peers.firstPID))
    }

    func testRejectsWrongPairingIDAndOversizedResponse() async throws {
        for (mode, expected) in [("wrong-root", ResidentHelperFailure.pairingChanged),
                                 ("wrong-id", .malformedFrame), ("oversize", .malformedFrame)] {
            let fixture = try ResidentXCTestFixture()
            let peers = ResidentTestPeers(fixture, modes: [mode])
            let session = try makeSession(fixture, peers)
            do {
                _ = try await session.read(.serving(recentLimit: 1), timeout: .seconds(5))
                XCTFail("accepted \(mode)")
            } catch {
                XCTAssertEqual(error as? ResidentHelperFailure, expected, mode)
            }
            assertReaped(try XCTUnwrap(peers.firstPID))
            await session.stop()
        }
    }

    func testDuplicateTerminalInvalidatesIdleChild() async throws {
        let fixture = try ResidentXCTestFixture()
        let peers = ResidentTestPeers(fixture, modes: ["duplicate"])
        let session = try makeSession(fixture, peers)
        let reply = try await session.read(.serving(recentLimit: 1), timeout: .seconds(5))
        XCTAssertEqual(try resultID(reply), 1)
        let pid = try XCTUnwrap(peers.firstPID)
        let limit = ContinuousClock.now.advanced(by: .seconds(4))
        while kill(pid, 0) == 0, ContinuousClock.now < limit {
            try await Task.sleep(for: .milliseconds(5))
        }
        assertReaped(pid)
        await session.stop()
    }

    func testTimeoutIncludesPairingAndQueue() async throws {
        let fixture = try ResidentXCTestFixture()
        let peers = ResidentTestPeers(fixture, modes: ["steady"])
        let pair = try fixture.pairing()
        let gate = ResidentPairGate()
        let session = ResidentHelperSession(resolve: { await gate.wait(); return pair }, timing: peers.timing, launch: peers.launch)
        let first = Task { try await session.read(.serving(recentLimit: 1), timeout: .seconds(2)) }
        await gate.waitForCaller()
        do {
            _ = try await session.read(.serving(recentLimit: 2), timeout: .milliseconds(40))
            XCTFail("the queued deadline waited for the handshake")
        } catch {
            XCTAssertEqual(error as? ResidentHelperFailure, .timedOut)
        }
        do {
            _ = try await first.value
            XCTFail("the first deadline waited for pairing")
        } catch {
            XCTAssertEqual(error as? ResidentHelperFailure, .timedOut)
        }
        XCTAssertEqual(peers.launchCount, 0)
        await gate.open()
        await session.stop()
    }

    func testStalledChildIsReapedBeforeAReplacementStarts() async throws {
        let fixture = try ResidentXCTestFixture()
        let peers = ResidentTestPeers(fixture, modes: ["hang", "steady"])
        let session = try makeSession(fixture, peers)
        let first = Task { try await session.read(.serving(recentLimit: 1), timeout: .seconds(2)) }
        let sent = try await peers.nextRequest()
        XCTAssertEqual(sent, 1)
        do {
            _ = try await first.value
            XCTFail("a stalled peer returned a terminal")
        } catch {
            XCTAssertEqual(error as? ResidentHelperFailure, .timedOut)
        }
        let old = try XCTUnwrap(peers.firstPID)
        assertReaped(old)
        let next = try await session.read(.serving(recentLimit: 1), timeout: .seconds(5))
        XCTAssertEqual(try resultID(next), 1)
        XCTAssertEqual(peers.launchCount, 2)
        XCTAssertTrue(peers.predecessorWasGone)
        await session.stop()
    }

    func testEmbeddedHelperHandshakeAndMiss() async throws {
        let fixture = try ResidentXCTestFixture()
        let pair = try await fixture.embeddedPairing()
        let session = ResidentHelperSession(resolve: { pair }, timing: ResidentHelperTiming(), launch: fixture.launchEmbedded)
        let reply = try await session.read(.serving(recentLimit: 1), timeout: .seconds(12))
        XCTAssertEqual(reply, .miss)
        await session.stop()
        #if !AGENTDECK_RESIDENT_HEADLESS_XCTEST
        try fixture.recordHandshake()
        #endif
        XCTAssertEqual(try FileManager.default.contentsOfDirectory(atPath: pair.root.path), [])
    }

    func testParentEOFAndUnmarkedDescriptorWithLiveFoundationSibling() async throws {
        try await assertParentEOF(retainingWriterInSibling: false)
    }

    func testExplicitSiblingWriterDelaysResidentEOF() async throws {
        try await assertParentEOF(retainingWriterInSibling: true)
    }

    private func assertParentEOF(retainingWriterInSibling: Bool) async throws {
        let fixture = try ResidentXCTestFixture()
        var testPipe: [Int32] = [-1, -1]
        XCTAssertEqual(pipe(&testPipe), 0)
        defer { for fd in testPipe { Darwin.close(fd) } }
        let unmarked = fcntl(testPipe[1], F_DUPFD, 64)
        guard unmarked >= 64 else { throw ResidentHelperFailure.transport }
        defer { Darwin.close(unmarked) }
        XCTAssertEqual(fcntl(unmarked, F_GETFD) & FD_CLOEXEC, 0)

        let window = ResidentFirstPipeWindow()
        let launch = Task.detached {
            var descriptors: [Int32] = []
            var flagsAtSpawn: [Int32] = []
            let process = try ResidentProcess.spawn(executable: fixture.peer.path,
                                                    arguments: ["fd-eof", String(unmarked)],
                                                    environment: fixture.environment, openPipe: { ends in
                guard Darwin.pipe(ends) == 0 else { return -1 }
                if descriptors.isEmpty, !window.pause(read: ends[0], write: ends[1]) {
                    Darwin.close(ends[0])
                    Darwin.close(ends[1])
                    return -1
                }
                descriptors.append(contentsOf: [ends[0], ends[1]])
                return 0
            }, runSpawn: { spawn in
                flagsAtSpawn = descriptors.map { fcntl($0, F_GETFD) }
                return spawn()
            })
            return (process: process, descriptors: descriptors, flagsAtSpawn: flagsAtSpawn)
        }

        let sibling = Process()
        sibling.executableURL = fixture.peer
        sibling.environment = fixture.environment
        let siblingInput = Pipe()
        let siblingOutput = Pipe()
        sibling.standardInput = siblingInput
        sibling.standardOutput = siblingOutput
        sibling.standardError = Pipe()
        var siblingStarted = false
        var explicitWriter: FileHandle?
        defer {
            try? explicitWriter?.close()
            if siblingStarted {
                try? siblingInput.fileHandleForWriting.close()
                if sibling.isRunning { sibling.terminate() }
                sibling.waitUntilExit()
            }
        }

        let spawned: (process: ResidentProcess, descriptors: [Int32], flagsAtSpawn: [Int32])
        do {
            let input = try await window.waitForPipe()
            for fd in [input.read, input.write] {
                let flags = fcntl(fd, F_GETFD)
                XCTAssertGreaterThanOrEqual(flags, 0)
                XCTAssertEqual(flags & FD_CLOEXEC, 0)
            }
            sibling.arguments = ["fd-sibling", String(unmarked), String(input.write)]
            if retainingWriterInSibling {
                var identity = stat()
                guard fstat(input.write, &identity) == 0 else { throw ResidentHelperFailure.transport }
                let duplicate = fcntl(input.write, F_DUPFD_CLOEXEC, 3)
                guard duplicate >= 0 else { throw ResidentHelperFailure.transport }
                let writer = FileHandle(fileDescriptor: duplicate, closeOnDealloc: true)
                explicitWriter = writer
                sibling.standardError = writer
                sibling.arguments = ["fd-sibling-writer", String(unmarked), String(input.write),
                                     String(identity.st_dev), String(identity.st_ino)]
            }
            try sibling.run()
            siblingStarted = true
            if let writer = explicitWriter {
                try writer.close()
                explicitWriter = nil
            }
            let siblingReader = siblingOutput.fileHandleForReading
            var ready = pollfd(fd: siblingReader.fileDescriptor, events: Int16(POLLIN), revents: 0)
            guard poll(&ready, 1, 3_000) == 1 else { throw ResidentHelperFailure.timedOut }
            XCTAssertEqual(try siblingReader.read(upToCount: 6), Data("ready\n".utf8))
            XCTAssertTrue(sibling.isRunning)
            window.release()
            spawned = try await launch.value
        } catch {
            window.release()
            if let child = try? await launch.value.process {
                child.closePipes()
                child.signal(SIGKILL)
                await child.waitForExit()
            }
            throw error
        }

        let child = spawned.process
        XCTAssertEqual(spawned.flagsAtSpawn.count, 6)
        for flags in spawned.flagsAtSpawn {
            XCTAssertGreaterThanOrEqual(flags, 0)
            XCTAssertEqual(flags & FD_CLOEXEC, FD_CLOEXEC)
        }
        for index in [0, 3, 5] {
            let status = fcntl(spawned.descriptors[index], F_GETFD)
            let failure = errno
            XCTAssertEqual(status, -1)
            XCTAssertEqual(failure, EBADF)
        }

        let deadline = ContinuousClock.now.advanced(by: .seconds(4))
        let watchdog = Task {
            do { try await ContinuousClock().sleep(until: deadline) } catch { return false }
            child.closePipes()
            child.signal(SIGKILL)
            return true
        }
        defer { watchdog.cancel(); child.closePipes() }
        do {
            let ready = try await child.read(6)
            XCTAssertEqual(ready, Data("ready\n".utf8))
            child.finishInput()
            if retainingWriterInSibling {
                while fcntl(spawned.descriptors[1], F_GETFD) >= 0 {
                    guard ContinuousClock.now < deadline else { throw ResidentHelperFailure.timedOut }
                    try await Task.sleep(for: .milliseconds(1))
                }
                XCTAssertEqual(errno, EBADF)
                var withheldEOF = pollfd(fd: spawned.descriptors[2], events: Int16(POLLIN), revents: 0)
                XCTAssertEqual(poll(&withheldEOF, 1, 100), 0)
                XCTAssertTrue(sibling.isRunning)
                try siblingInput.fileHandleForWriting.close()
            }
            let eof = try await child.read(4)
            XCTAssertEqual(eof, Data("eof\n".utf8))
            let closed = try await child.read(1)
            XCTAssertTrue(closed.isEmpty)
            await child.waitForExit()
            watchdog.cancel()
            let forced = await watchdog.value
            XCTAssertFalse(forced)
            assertReaped(child.pid)
            if !retainingWriterInSibling {
                XCTAssertTrue(sibling.isRunning)
                try siblingInput.fileHandleForWriting.close()
            }
            sibling.waitUntilExit()
            XCTAssertEqual(sibling.terminationReason, .exit)
            XCTAssertEqual(sibling.terminationStatus, 0)
        } catch {
            child.closePipes()
            child.signal(SIGKILL)
            await child.waitForExit()
            throw error
        }
    }

    private func makeSession(_ fixture: ResidentXCTestFixture, _ peers: ResidentTestPeers) throws -> ResidentHelperSession {
        let pair = try fixture.pairing()
        return ResidentHelperSession(resolve: { pair }, timing: peers.timing, launch: peers.launch)
    }

    private func waitForQueue(_ session: ResidentHelperSession) async throws {
        let limit = ContinuousClock.now.advanced(by: .seconds(3))
        while ContinuousClock.now < limit {
            if await session.hasWaitingRead { return }
            try await Task.sleep(for: .milliseconds(1))
        }
        throw ResidentHelperFailure.timedOut
    }

    private func expectCancellation(_ task: Task<ResidentHelperReply, Error>, file: StaticString = #filePath,
                                    line: UInt = #line) async {
        do {
            _ = try await task.value
            XCTFail("cancelled read produced a value", file: file, line: line)
        } catch {
            XCTAssertTrue(error is CancellationError, "\(error)", file: file, line: line)
        }
    }

    private func resultID(_ reply: ResidentHelperReply) throws -> UInt64 {
        guard case .data(let bytes) = reply else { throw ResidentHelperFailure.malformedFrame }
        struct Envelope: Decodable {
            let schema_version: Int
            let command: String
            struct Payload: Decodable { let request: UInt64 }
            let data: Payload
        }
        let envelope = try JSONDecoder().decode(Envelope.self, from: bytes)
        XCTAssertEqual(envelope.schema_version, 1)
        XCTAssertEqual(envelope.command, "desktop.serving")
        return envelope.data.request
    }

    private func assertReaped(_ pid: pid_t, file: StaticString = #filePath, line: UInt = #line) {
        let status = kill(pid, 0)
        let failure = errno
        XCTAssertEqual(status, -1, file: file, line: line)
        XCTAssertEqual(failure, ESRCH, file: file, line: line)
    }
}

private actor ResidentPairGate {
    private var calls: [CheckedContinuation<Void, Never>] = []
    private var listeners: [CheckedContinuation<Void, Never>] = []
    private var opened = false

    func wait() async {
        guard !opened else { return }
        await withCheckedContinuation { cont in
            calls.append(cont)
            listeners.forEach { $0.resume() }
            listeners.removeAll()
        }
    }

    func waitForCaller() async {
        if calls.isEmpty { await withCheckedContinuation { listeners.append($0) } }
    }

    func open() {
        opened = true
        calls.forEach { $0.resume() }
        calls.removeAll()
    }
}

private struct ResidentXCTestFixture: Sendable {
    let home: URL
    let state: URL
    let peer: URL
    let helper: URL
    private let root: URL
    let digest: String
    let environment: [String: String]

    init() throws {
        let env = ProcessInfo.processInfo.environment
        let rawRoot = try XCTUnwrap(env["AGENTDECK_RESIDENT_XCTEST_ROOT"], "run through test-resident-xcode.sh")
        let identity = try XCTUnwrap(env["AGENTDECK_RESIDENT_XCTEST_ROOT_ID"])
        let root = try Self.checkedRoot(rawRoot, identity: identity)
        home = root.appendingPathComponent("home")
        let temporary = root.appendingPathComponent("tmp")
        func matches(_ key: String, _ expected: URL) -> Bool {
            guard let value = env[key] else { return false }
            return Self.canonicalPath(value) == expected.path
        }
        guard matches("HOME", home), matches("CFFIXED_USER_HOME", home),
              matches("AGENTDECK_TEST_HOME", home), matches("TMPDIR", temporary) else {
            throw ResidentHelperFailure.pairingChanged
        }
        state = home.appendingPathComponent(".agentdeck-dev")
        peer = root.appendingPathComponent("resident-pipe-peer")
        self.root = root
        helper = root.appendingPathComponent("build/DerivedData/Build/Products/Debug/AgentDeck.app/Contents/Helpers/agentdeck")
        for url in [home, temporary, state, peer, root.appendingPathComponent("embedded.sb"), helper] where Self.canonicalPath(url.path) != url.path {
            throw ResidentHelperFailure.pairingChanged
        }
        digest = try XCTUnwrap(env["AGENTDECK_RESIDENT_EMBEDDED_SHA256"])
        environment = ["HOME": home.path, "CFFIXED_USER_HOME": home.path, "TMPDIR": temporary.path,
                       "AGENTDECK_TEST_HOME": home.path, "LANG": "en_US_POSIX"]
        // No peer (including the Foundation sibling) is accessible before
        // the test process proves it inherited this run's sandbox.
        _ = try Self.requireInheritedSandbox(root)
    }

    static func checkedRoot(_ rawRoot: String, identity: String) throws -> URL {
        let prefix = "/private/tmp/agentdeck-macos-xctest."
        let suffix = rawRoot.dropFirst(prefix.count)
        var info = stat()
        guard rawRoot.hasPrefix(prefix), !suffix.isEmpty, !suffix.contains("/"),
              canonicalPath(rawRoot) == rawRoot, lstat(rawRoot, &info) == 0,
              info.st_mode & S_IFMT == S_IFDIR, info.st_mode & 0o7777 == 0o700,
              info.st_uid == geteuid(), identity == "\(info.st_dev):\(info.st_ino)" else {
            throw ResidentHelperFailure.pairingChanged
        }
        return URL(fileURLWithPath: rawRoot, isDirectory: true)
    }

    // Foundation may display /private/tmp as /tmp. Compare the physical paths
    // using the same POSIX spelling as the launcher and the Go helper.
    private static func canonicalPath(_ path: String) -> String? {
        guard path.hasPrefix("/"), !path.utf8.contains(0), let actual = realpath(path, nil) else { return nil }
        defer { free(actual) }
        return String(cString: actual)
    }

    private enum FixtureFailure: Error {
        case embeddedSandboxNotInherited
    }

    private static func requireInheritedSandbox(_ root: URL) throws -> String {
        let canary = root.appendingPathComponent("headless-sandbox-canary")
        var info = stat()
        guard canonicalPath(canary.path) == canary.path, lstat(canary.path, &info) == 0,
              info.st_mode & S_IFMT == S_IFREG, info.st_mode & 0o7777 == 0o600, info.st_nlink == 1,
              info.st_uid == geteuid() else {
            throw FixtureFailure.embeddedSandboxNotInherited
        }
        let descriptor = open(canary.path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC)
        let denied = descriptor == -1 && errno == EPERM
        if descriptor >= 0 { Darwin.close(descriptor) }
        guard denied else { throw FixtureFailure.embeddedSandboxNotInherited }
        return "\(info.st_dev):\(info.st_ino)"
    }

    func recordHandshake() throws {
        let identity = try Self.requireInheritedSandbox(root)
        let proof = Data("\(identity)\n\(digest)\n".utf8)
        try proof.write(to: root.appendingPathComponent("resident-handshake.proof"), options: .withoutOverwriting)
    }

    func pairing() throws -> ResidentHelperPairing {
        let fixtureBuild = ResidentHelperBuild(version: "fixture", commit: "fixture", branch: "test", buildTime: "test", goVersion: "test")
        return try ResidentHelperPairing(executable: helper, root: state, environment: environment, build: fixtureBuild)
    }

    func embeddedPairing() async throws -> ResidentHelperPairing {
        let actual = try SHA256.hash(data: Data(contentsOf: helper, options: .mappedIfSafe))
            .map { String(format: "%02x", $0) }.joined()
        XCTAssertEqual(actual, digest)
        guard actual == digest else { throw ResidentHelperFailure.pairingChanged }
        let version = try launchHelper(arguments: ["--format", "json", "version"])
        let watchdog = Task {
            do { try await Task.sleep(for: .seconds(8)) } catch { return }
            version.closePipes()
            version.signal(SIGKILL)
        }
        defer { watchdog.cancel(); version.closePipes() }
        version.finishInput()
        let bytes = try await version.read(4096)
        await version.waitForExit()
        struct Envelope: Decodable { let command: String; let data: ResidentHelperBuild }
        let result = try JSONDecoder().decode(Envelope.self, from: bytes)
        guard result.command == "version" else { throw ResidentHelperFailure.pairingChanged }
        return try ResidentHelperPairing(executable: helper, root: state, environment: environment, build: result.data)
    }

    func launchEmbedded(_ pairing: ResidentHelperPairing) throws -> any ResidentHelperTransport {
        guard pairing.executable.path == helper.path else { throw ResidentHelperFailure.pairingChanged }
        return try launchHelper(arguments: ["desktop-resident"])
    }

    private func launchHelper(arguments: [String]) throws -> ResidentProcess {
        _ = try Self.requireInheritedSandbox(root)
        return try ResidentProcess.spawn(executable: helper.path, arguments: arguments, environment: environment)
    }
}

private final class ResidentFirstPipeWindow: @unchecked Sendable {
    private let lock = NSLock()
    private let hold = DispatchSemaphore(value: 0)
    private var endpoints: (read: Int32, write: Int32)?

    func pause(read: Int32, write: Int32) -> Bool {
        lock.withLock { endpoints = (read, write) }
        return hold.wait(timeout: .now() + 4) == .success
    }

    func waitForPipe() async throws -> (read: Int32, write: Int32) {
        let deadline = ContinuousClock.now.advanced(by: .seconds(4))
        while ContinuousClock.now < deadline {
            if let endpoints = lock.withLock({ endpoints }) { return endpoints }
            try await Task.sleep(for: .milliseconds(1))
        }
        throw ResidentHelperFailure.timedOut
    }

    func release() { hold.signal() }
}

private struct ResidentTerminalTestCase {
    let peers: ResidentTestPeers
    let clock: ResidentTestInstant
    let gate: ResidentTerminalGate
    let session: ResidentHelperSession

    init() throws {
        let fixture = try ResidentXCTestFixture()
        let pair = try fixture.pairing()
        peers = ResidentTestPeers(fixture, modes: ["steady"])
        clock = ResidentTestInstant()
        gate = ResidentTerminalGate()
        session = ResidentHelperSession(resolve: { pair }, timing: peers.timing, launch: peers.launch,
                                        now: clock.now, didDecodeTerminal: gate.didDecode)
    }

    func pauseAfterDecode() async throws -> Task<ResidentHelperReply, Error> {
        let read = Task { try await session.read(.serving(recentLimit: 1), timeout: .seconds(10)) }
        do {
            try await gate.waitUntilDecoded()
            return read
        } catch {
            read.cancel()
            gate.release()
            await session.stop()
            throw error
        }
    }
}

private final class ResidentTestInstant: @unchecked Sendable {
    private let lock = NSLock()
    private var instant = ContinuousClock.now

    func now() -> ContinuousClock.Instant { lock.withLock { instant } }

    func advance(by interval: Duration) {
        lock.withLock { instant = instant.advanced(by: interval) }
    }
}

private final class ResidentTerminalGate: @unchecked Sendable {
    private let lock = NSLock()
    private let hold = DispatchSemaphore(value: 0)
    private var firstTerminalDecoded = false
    private var waitExpired = false

    var releasedInTime: Bool { lock.withLock { !waitExpired } }

    func didDecode() {
        let isFirst = lock.withLock {
            guard !firstTerminalDecoded else { return false }
            firstTerminalDecoded = true
            return true
        }
        if isFirst, hold.wait(timeout: .now() + 4) == .timedOut {
            lock.withLock { waitExpired = true }
        }
    }

    func waitUntilDecoded() async throws {
        let limit = ContinuousClock.now.advanced(by: .seconds(4))
        while ContinuousClock.now < limit {
            if lock.withLock({ firstTerminalDecoded }) { return }
            try await Task.sleep(for: .milliseconds(1))
        }
        throw ResidentHelperFailure.timedOut
    }

    func release() { hold.signal() }
}

private final class ResidentTestPeers: @unchecked Sendable {
    private let fixture: ResidentXCTestFixture
    private let modes: [String]
    private let lock = NSLock()
    private var pids: [pid_t] = []
    private var cleanPredecessor = true
    private let writes: AsyncStream<UInt64>
    private let events: AsyncStream<UInt64>.Continuation
    let timing = ResidentHelperTiming(terminateAfter: .milliseconds(80), killAfter: .milliseconds(200))

    init(_ fixture: ResidentXCTestFixture, modes: [String]) {
        self.fixture = fixture
        self.modes = modes
        (writes, events) = AsyncStream.makeStream(bufferingPolicy: .bufferingOldest(16))
    }

    var launchCount: Int { lock.withLock { pids.count } }
    var firstPID: pid_t? { lock.withLock { pids.first } }
    var predecessorWasGone: Bool { lock.withLock { cleanPredecessor } }

    func launch(_ pair: ResidentHelperPairing) throws -> any ResidentHelperTransport {
        let process = try lock.withLock {
            if let previous = pids.last { cleanPredecessor = cleanPredecessor && kill(previous, 0) == -1 && errno == ESRCH }
            let mode = modes[min(pids.count, modes.count - 1)]
            let process = try ResidentProcess.spawn(executable: fixture.peer.path, arguments: [mode], environment: fixture.environment)
            pids.append(process.pid)
            return process
        }
        return ResidentObservedProcess(process: process, events: events)
    }

    func nextRequest() async throws -> UInt64 {
        try await withThrowingTaskGroup(of: UInt64.self) { group in
            let writes = writes
            group.addTask {
                var iterator = writes.makeAsyncIterator()
                guard let id = await iterator.next() else { throw ResidentHelperFailure.transport }
                return id
            }
            group.addTask {
                try await Task.sleep(for: .seconds(5))
                throw ResidentHelperFailure.timedOut
            }
            defer { group.cancelAll() }
            guard let first = try await group.next() else { throw ResidentHelperFailure.transport }
            return first
        }
    }
}

private struct ResidentObservedProcess: ResidentHelperTransport {
    let process: ResidentProcess
    let events: AsyncStream<UInt64>.Continuation

    func write(_ bytes: Data, completion: @escaping @Sendable (Bool) -> Void) {
        process.write(bytes, completion: completion)
        if let frame = try? JSONSerialization.jsonObject(with: Data(bytes.dropFirst(4))) as? [String: Any],
           frame["type"] as? String == "request", let id = frame["id"] as? UInt64 {
            events.yield(id)
        }
    }

    func read(_ count: Int) async throws -> Data { try await process.read(count) }
    func drainDiagnostics() async throws { try await process.drainDiagnostics() }
    func finishInput() { process.finishInput() }
    func closePipes() { process.closePipes() }
    func waitForExit() async { await process.waitForExit() }
    func signal(_ signal: Int32) { process.signal(signal) }
}
