import CryptoKit
import Darwin
import Dispatch
import Foundation

public struct ResidentHelperBuild: Codable, Equatable, Sendable {
    public let version: String
    public let commit: String
    public let branch: String
    public let buildTime: String
    public let goVersion: String

    enum CodingKeys: String, CodingKey {
        case version, commit, branch
        case buildTime = "build_time"
        case goVersion = "go_version"
    }
}

public enum ResidentHelperFailure: Error, Equatable, Sendable {
    case pairingChanged
    case incompatibleProtocol
    case malformedFrame
    case transport
    case timedOut
    case busy
    case retiring
    case stopped
}

/// Captured from the caller's ownership and bundle pairing checks. A new
/// observation is required for each request and each new child.
public struct ResidentHelperPairing: Equatable, Sendable {
    let paths: ResidentHelperPaths
    public let build: ResidentHelperBuild
    public var executable: URL { paths.executable }
    public var root: URL { paths.root }
    var environment: [String: String] { paths.environment }
    var rootIdentity: String { paths.rootIdentity }

    public init(executable: URL, root: URL, environment: [String: String], build: ResidentHelperBuild) throws {
        self.init(paths: try ResidentHelperPaths(executable: executable, root: root, environment: environment), build: build)
    }

    init(paths: ResidentHelperPaths, build: ResidentHelperBuild) {
        self.paths = paths
        self.build = build
    }

    func recheckPaths() throws { try paths.recheck() }
}

struct ResidentHelperPaths: Equatable, Sendable {
    let executable: URL
    let root: URL
    let environment: [String: String]
    let rootIdentity: String
    private let home: URL
    private let executableIdentity: ResidentFileIdentity

    init(executable: URL, root: URL, environment: [String: String]) throws {
        guard let homePath = environment["HOME"], homePath.hasPrefix("/"),
              environment.allSatisfy({ !$0.key.isEmpty && !$0.key.contains("=") &&
                  !$0.key.utf8.contains(0) && !$0.value.utf8.contains(0) }) else {
            throw ResidentHelperFailure.pairingChanged
        }
        let home = try residentRealPath(URL(fileURLWithPath: homePath))
        let root = try residentRealPath(root)
        let executable = try residentRealPath(executable)
        guard executable.path.hasSuffix(".app/Contents/Helpers/agentdeck") else {
            throw ResidentHelperFailure.pairingChanged
        }
        let rootStat = try residentStat(root, kind: S_IFDIR)
        guard rootStat.st_uid == getuid(), access(executable.path, X_OK) == 0 else {
            throw ResidentHelperFailure.pairingChanged
        }
        self.home = home
        self.root = root
        self.executable = executable
        self.environment = environment.merging(["HOME": home.path]) { _, canonical in canonical }
        executableIdentity = ResidentFileIdentity(try residentStat(executable, kind: S_IFREG))
        rootIdentity = residentRootIdentity(root: root, home: home, identity: rootStat)
    }

    func recheck() throws {
        guard try residentRealPath(home) == home, try residentRealPath(root) == root,
              try residentRealPath(executable) == executable,
              try ResidentFileIdentity(residentStat(executable, kind: S_IFREG)) == executableIdentity,
              try residentRootIdentity(root: root, home: home, identity: residentStat(root, kind: S_IFDIR)) == rootIdentity else {
            throw ResidentHelperFailure.pairingChanged
        }
    }
}

private struct ResidentFileIdentity: Equatable, Sendable {
    let device: dev_t
    let inode: ino_t
    let seconds: Int
    let nanoseconds: Int
    let size: off_t

    init(_ info: stat) {
        device = info.st_dev
        inode = info.st_ino
        seconds = info.st_mtimespec.tv_sec
        nanoseconds = info.st_mtimespec.tv_nsec
        size = info.st_size
    }
}

private func residentRealPath(_ url: URL) throws -> URL {
    guard url.isFileURL, url.path.hasPrefix("/"), !url.path.utf8.contains(0),
          let path = realpath(url.path, nil) else { throw ResidentHelperFailure.pairingChanged }
    defer { free(path) }
    return URL(fileURLWithPath: String(cString: path))
}

private func residentStat(_ url: URL, kind: mode_t) throws -> stat {
    var info = stat()
    guard lstat(url.path, &info) == 0, info.st_mode & S_IFMT == kind else {
        throw ResidentHelperFailure.pairingChanged
    }
    return info
}

private func residentRootIdentity(root: URL, home: URL, identity: stat) -> String {
    let components = ["agentdeck-resident-root-v1", root.path, home.path,
                      String(UInt64(bitPattern: Int64(identity.st_dev))), String(identity.st_ino)]
    return residentHex(SHA256.hash(data: Data(components.joined(separator: "\0").utf8)))
}

private func residentHex<S: Sequence>(_ bytes: S) -> String where S.Element == UInt8 {
    bytes.map { String(format: "%02x", $0) }.joined()
}

public struct ResidentHelperScope: Encodable, Sendable {
    public var scope: String
    public var client: String?
    public var period: String?
    public var recentLimit: Int?
    public var asOf: String?
    public var generationID: String?

    public init(scope: String, client: String? = nil, period: String? = nil, recentLimit: Int? = nil,
                asOf: String? = nil, generationID: String? = nil) {
        self.scope = scope
        self.client = client
        self.period = period
        self.recentLimit = recentLimit
        self.asOf = asOf
        self.generationID = generationID
    }

    enum CodingKeys: String, CodingKey {
        case scope, client, period
        case recentLimit = "recent_limit"
        case asOf = "as_of"
        case generationID = "generation_id"
    }
}

public enum ResidentHelperRequest: Sendable {
    case serving(recentLimit: Int, requestID: String? = nil)
    case sessionScope(ResidentHelperScope)
    case sessionScopeBatch(ResidentHelperScope)

    var operation: String {
        switch self {
        case .serving: "serving"
        case .sessionScope: "session-scope"
        case .sessionScopeBatch: "session-scope-batch"
        }
    }

    var responseLimit: Int {
        if case .serving = self { return 8 * 1024 * 1024 }
        return 512 * 1024
    }
}

public enum ResidentHelperQueue: Sendable {
    case required
    case latest(String)
}

public struct ResidentHelperRejection: Error, Equatable, Sendable {
    public let code: String
    public let message: String
    public let resource: String?
    public let reason: String?
}

public enum ResidentHelperReply: Equatable, Sendable {
    /// The original finite command envelope, ready for its existing decoder.
    case data(Data)
    case miss
    case rejected(ResidentHelperRejection)
}

protocol ResidentHelperTransport: Sendable {
    func write(_ bytes: Data, completion: @escaping @Sendable (Bool) -> Void)
    func read(_ count: Int) async throws -> Data
    func drainDiagnostics() async throws
    func finishInput()
    func closePipes()
    func waitForExit() async
    func signal(_ signal: Int32)
}

struct ResidentHelperTiming: Sendable {
    var terminateAfter: Duration = .seconds(2)
    var killAfter: Duration = .seconds(5)
    /// Both limits run on while the Mac sleeps.
    var now: @Sendable () -> ContinuousClock.Instant = { ContinuousClock.now }
    var sleep: @Sendable (ContinuousClock.Instant) async throws -> Void = { try await ContinuousClock().sleep(until: $0) }
}

/// One actor owns one child and at most one waiting read. It never retries a
/// request through either transport. An error from a failed transport is
/// delivered after the old process has been reaped.
public actor ResidentHelperSession {
    private enum Stage { case pairing, handshaking, reading }
    private typealias ReadResult = Result<ResidentHelperReply, Error>
    private typealias ResolvePairing = @Sendable (ResidentHelperPairing?, Duration) async throws -> ResidentHelperPairing

    private struct Delivery {
        let continuation: CheckedContinuation<ResidentHelperReply, Error>
        let result: ReadResult

        func resume() { continuation.resume(with: result) }
    }

    // Cancellation is recorded without waiting for the actor's decoder.
    // Claiming a reply samples its absolute deadline at the same decision point.
    private final class ReadCompletion: @unchecked Sendable {
        enum Interruption { case cancelled, timedOut }
        private enum State { case waiting, interrupted(Interruption), claimed }
        private let lock = NSLock()
        private var state = State.waiting

        func cancel(deadline: ContinuousClock.Instant,
                    now: () -> ContinuousClock.Instant) -> Interruption? {
            lock.withLock {
                guard case .waiting = state else { return nil }
                let interruption: Interruption = deadline <= now() ? .timedOut : .cancelled
                state = .interrupted(interruption)
                return interruption
            }
        }

        func claim(_ result: ReadResult, deadline: ContinuousClock.Instant,
                   now: (() -> ContinuousClock.Instant)?) -> ReadResult? {
            lock.withLock {
                if case .claimed = state { return nil }
                defer { state = .claimed }
                if case .interrupted(let interruption) = state {
                    switch interruption {
                    case .cancelled: return .failure(CancellationError())
                    case .timedOut: return .failure(ResidentHelperFailure.timedOut)
                    }
                }
                if let now, deadline <= now() { return .failure(ResidentHelperFailure.timedOut) }
                return result
            }
        }
    }

    private struct Job {
        let ticket: UUID
        let request: ResidentHelperRequest
        let queue: ResidentHelperQueue
        let deadline: ContinuousClock.Instant
        let completion: ReadCompletion
        let resolve: ResolvePairing
        var continuation: CheckedContinuation<ResidentHelperReply, Error>?
        var timer: Task<Void, Never>?
        var id: UInt64?

        func claim(_ result: ReadResult, now: (() -> ContinuousClock.Instant)? = nil) -> Delivery? {
            guard let continuation, let result = completion.claim(result, deadline: deadline, now: now) else {
                return nil
            }
            return Delivery(continuation: continuation, result: result)
        }
    }

    private struct Connection: Sendable {
        let token: UUID
        let session: String
        let pairing: ResidentHelperPairing
        let transport: any ResidentHelperTransport
        var reader: Task<Void, Never>?
        var diagnostics: Task<ResidentHelperFailure?, Never>?
    }

    private let clock = ContinuousClock()
    private let now: @Sendable () -> ContinuousClock.Instant
    private let didDecodeTerminal: (@Sendable () -> Void)?
    private let resolve: (@Sendable () async throws -> ResidentHelperPairing)?
    private let launch: @Sendable (ResidentHelperPairing) throws -> any ResidentHelperTransport
    private let timing: ResidentHelperTiming
    private var active: Job?
    private var pending: Job?
    private var stage = Stage.pairing
    private var pairingTask: Task<Void, Never>?
    private var connection: Connection?
    private var lastID: UInt64 = 0
    private var retirementFailure: ResidentHelperFailure?
    private var retiring: Bool { retirementFailure != nil }
    private var stopped = false
    private var retirementWaiters: [(ResidentHelperFailure) -> Void] = []

    var hasRetirementWaiter: Bool { !retirementWaiters.isEmpty }

    var hasWaitingRead: Bool { pending != nil }

    public init(resolve: @escaping @Sendable () async throws -> ResidentHelperPairing) {
        self.init(resolve: resolve, timing: ResidentHelperTiming(), launch: { try ResidentProcess.spawn($0) })
    }

    init(resolve: (@Sendable () async throws -> ResidentHelperPairing)? = nil,
         timing: ResidentHelperTiming = ResidentHelperTiming(),
         launch: @escaping @Sendable (ResidentHelperPairing) throws -> any ResidentHelperTransport,
         now: @escaping @Sendable () -> ContinuousClock.Instant = { ContinuousClock.now },
         didDecodeTerminal: (@Sendable () -> Void)? = nil) {
        self.resolve = resolve
        self.timing = timing
        self.launch = launch
        self.now = now
        self.didDecodeTerminal = didDecodeTerminal
    }

    deinit {
        connection?.reader?.cancel()
        connection?.diagnostics?.cancel()
        connection?.transport.closePipes()
    }

    public func read(_ request: ResidentHelperRequest, queue: ResidentHelperQueue = .required,
                     timeout: Duration = .seconds(30)) async throws -> ResidentHelperReply {
        try Task.checkCancellation()
        guard let resolve else { throw ResidentHelperFailure.pairingChanged }
        let deadline = now().advanced(by: min(max(timeout, .zero), .seconds(30)))
        return try await submit(request, queue: queue, deadline: deadline) { _, _ in try await resolve() }
    }

    /// The runner has just revalidated this request's state location. Only
    /// the first request on a connection needs to query the helper's build.
    func read(_ request: ResidentHelperRequest, queue: ResidentHelperQueue, deadline: ContinuousClock.Instant,
              paths: ResidentHelperPaths, build: @escaping @Sendable (Duration) async throws -> ResidentHelperBuild)
        async throws -> ResidentHelperReply {
        try await submit(request, queue: queue, deadline: deadline) { established, remaining in
            if let established {
                guard established.paths == paths else { throw ResidentHelperFailure.pairingChanged }
                return established
            }
            try paths.recheck()
            return ResidentHelperPairing(paths: paths, build: try await build(remaining))
        }
    }

    private func submit(_ request: ResidentHelperRequest, queue: ResidentHelperQueue,
                        deadline: ContinuousClock.Instant, resolve: @escaping ResolvePairing) async throws -> ResidentHelperReply {
        try Task.checkCancellation()
        let ticket = UUID()
        let now = self.now
        let completion = ReadCompletion()
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                let job = Job(ticket: ticket, request: request, queue: queue, deadline: deadline,
                              completion: completion, resolve: resolve, continuation: continuation)
                if Task.isCancelled {
                    job.claim(.failure(CancellationError()), now: now)?.resume()
                } else {
                    enqueue(job)
                }
            }
        } onCancel: {
            switch completion.cancel(deadline: deadline, now: now) {
            case .cancelled:
                Task { await self.cancel(ticket) }
            case .timedOut:
                Task { await self.expired(ticket) }
            case nil:
                break
            }
        }
    }

    public func stop() async {
        stopped = true
        guard retiring || connection != nil || active != nil else { return }
        await withCheckedContinuation { continuation in
            retirementWaiters.append { _ in continuation.resume() }
            if !retiring { retire(ResidentHelperFailure.stopped, graceful: true) }
        }
    }

    func discardPairing() async {
        retire(ResidentHelperFailure.pairingChanged)
        guard retiring else { return }
        await withCheckedContinuation { continuation in
            retirementWaiters.append { _ in continuation.resume() }
        }
    }

    private func waitForExit(_ job: Job) {
        let now = self.now
        retirementWaiters.append { failure in
            job.claim(.failure(failure), now: now)?.resume()
        }
    }

    private func enqueue(_ next: Job) {
        if stopped {
            next.claim(.failure(ResidentHelperFailure.stopped))?.resume()
            return
        }
        if retiring {
            waitForExit(next)
            return
        }
        if next.deadline <= now() {
            next.claim(.failure(ResidentHelperFailure.timedOut))?.resume()
            return
        }
        if let waiting = pending {
            guard case .latest(let newKey) = next.queue, case .latest(let oldKey) = waiting.queue,
                  newKey == oldKey, next.request.operation == waiting.request.operation else {
                next.claim(.failure(ResidentHelperFailure.busy))?.resume()
                return
            }
            waiting.timer?.cancel()
            waiting.claim(.failure(CancellationError()))?.resume()
        }
        var job = next
        let ticket = job.ticket
        let deadline = job.deadline
        let clock = self.clock
        job.timer = Task { [weak self] in
            do { try await clock.sleep(until: deadline) } catch { return }
            await self?.expired(ticket)
        }
        pending = job
        startPending()
    }

    private func startPending() {
        guard !retiring, active == nil, let job = pending else { return }
        pending = nil
        active = job
        stage = .pairing
        let established = connection?.pairing
        let remaining = now().duration(to: job.deadline)
        pairingTask = Task { [weak self] in
            do {
                let pair = try await job.resolve(established, remaining)
                await self?.paired(pair, ticket: job.ticket)
            } catch {
                await self?.pairingFailed(error, ticket: job.ticket)
            }
        }
    }

    private func pairingFailed(_ error: any Error, ticket: UUID) {
        guard active?.ticket == ticket else { return }
        retire(error)
    }

    private func paired(_ pair: ResidentHelperPairing, ticket: UUID) {
        guard active?.ticket == ticket, !retiring else { return }
        if let active, active.deadline <= now() { expired(ticket); return }
        pairingTask = nil
        do { try pair.recheckPaths() } catch { retire(ResidentHelperFailure.pairingChanged); return }
        if let established = connection {
            guard established.pairing == pair else { retire(ResidentHelperFailure.pairingChanged); return }
            sendRequest()
            return
        }
        do {
            let transport = try launch(pair)
            var generator = SystemRandomNumberGenerator()
            let session = residentHex((0..<16).map { _ in UInt8.random(in: .min ... .max, using: &generator) })
            let token = UUID()
            connection = Connection(token: token, session: session, pairing: pair, transport: transport)
            lastID = 0
            stage = .handshaking
            let diagnostics = Task { [weak self] () -> ResidentHelperFailure? in
                do {
                    try await transport.drainDiagnostics()
                    return nil
                } catch {
                    let failure = error as? ResidentHelperFailure ?? .transport
                    await self?.pipeFailed(token, reason: failure)
                    return failure
                }
            }
            connection?.diagnostics = diagnostics
            connection?.reader = Task { [weak self] in
                do {
                    while !Task.isCancelled {
                        let header = try await transport.read(4)
                        guard let limit = await self?.replyLimit(for: token) else { return }
                        if header.isEmpty {
                            // Before hello ack the Go helper can refuse ownership
                            // through its classified stderr and close stdout.
                            throw await diagnostics.value ?? ResidentHelperFailure.transport
                        }
                        guard header.count == 4 else { throw ResidentHelperFailure.malformedFrame }
                        let length = header.reduce(0) { $0 << 8 | Int($1) }
                        guard length > 0, length <= limit else { throw ResidentHelperFailure.malformedFrame }
                        let bytes = try await transport.read(length)
                        guard bytes.count == length else { throw ResidentHelperFailure.malformedFrame }
                        await self?.received(bytes, token: token)
                    }
                } catch {
                    await self?.pipeFailed(token, reason: error as? ResidentHelperFailure ?? .transport)
                }
            }
            send(ResidentHello(session: session, build: pair.build, rootIdentity: pair.rootIdentity), on: token)
        } catch let error as ResidentHelperFailure {
            retire(error)
        } catch {
            retire(ResidentHelperFailure.transport)
        }
    }

    private func replyLimit(for token: UUID) -> Int? {
        guard connection?.token == token else { return nil }
        if stage == .reading, let active { return active.request.responseLimit }
        return 16 * 1024
    }

    private func sendRequest() {
        guard let job = active, let connection else { return }
        do { try connection.pairing.recheckPaths() } catch { retire(ResidentHelperFailure.pairingChanged); return }
        let remaining = now().duration(to: job.deadline).components
        let milliseconds = remaining.seconds * 1_000 + remaining.attoseconds / 1_000_000_000_000_000
        guard milliseconds > 0 else { expired(job.ticket); return }
        guard lastID < UInt64.max else { retire(ResidentHelperFailure.transport); return }
        lastID += 1
        active?.id = lastID
        stage = .reading
        send(ResidentRequestFrame(session: connection.session, id: lastID, remaining: milliseconds, request: job.request),
             on: connection.token)
    }

    private func send<T: Encodable>(_ message: T, on token: UUID) {
        guard let connection, connection.token == token else { return }
        do {
            let transport = connection.transport
            transport.write(try residentFrame(message)) { success in
                // Let the reader classify the exit. A deadline still bounds
                // the request if the peer closed its input and stopped reading.
                if !success { transport.finishInput() }
            }
        } catch {
            retire(ResidentHelperFailure.malformedFrame)
        }
    }

    private func received(_ data: Data, token: UUID) {
        guard let connection, connection.token == token else { return }
        guard let active else { retire(ResidentHelperFailure.malformedFrame); return }
        if active.deadline <= now() { expired(active.ticket); return }
        do {
            let fields = try ResidentFields(data)
            guard try fields.value("session", as: String.self) == connection.session else {
                throw ResidentHelperFailure.malformedFrame
            }
            let type = try fields.value("type", as: String.self)
            if stage == .handshaking {
                try fields.require(["type", "protocol", "build", "root_identity", "session"])
                let build = try ResidentFields(fields.raw("build"))
                try build.require(["version", "commit", "branch", "build_time", "go_version"])
                guard type == "ack",
                      try fields.value("root_identity", as: String.self) == connection.pairing.rootIdentity,
                      try fields.value("build", as: ResidentHelperBuild.self) == connection.pairing.build else {
                    throw ResidentHelperFailure.pairingChanged
                }
                guard try fields.uint("protocol") == 1 else { throw ResidentHelperFailure.incompatibleProtocol }
                sendRequest()
                return
            }
            guard stage == .reading, let id = active.id, try fields.uint("id") == id else {
                throw ResidentHelperFailure.malformedFrame
            }
            let terminal = try fields.terminal(type: type, request: active.request)
            didDecodeTerminal?()
            switch terminal {
            case .cancelled:
                guard active.continuation == nil else { throw ResidentHelperFailure.malformedFrame }
                finishActive()
            case .reply(let reply):
                settleTerminalReply(reply, for: active)
            }
        } catch let error as ResidentHelperFailure {
            retire(error)
        } catch {
            retire(ResidentHelperFailure.malformedFrame)
        }
    }

    private func settleTerminalReply(_ reply: ResidentHelperReply, for job: Job) {
        let delivery = job.claim(.success(reply), now: now)
        active?.continuation = nil
        if case .failure(let error)? = delivery?.result, error as? ResidentHelperFailure == .timedOut {
            retire(ResidentHelperFailure.timedOut, delivering: delivery)
            return
        }
        delivery?.resume()
        if case .rejected(let error) = reply,
           error.code == "state_ownership_refused" || error.code == "resident_identity_changed" {
            retire(ResidentHelperFailure.pairingChanged)
        } else {
            finishActive()
        }
    }

    private func finishActive() {
        let done = active
        active = nil
        stage = .pairing
        done?.timer?.cancel()
        startPending()
    }

    private func expired(_ ticket: UUID) {
        if active?.ticket == ticket {
            retire(ResidentHelperFailure.timedOut)
        } else if pending?.ticket == ticket {
            let expired = pending
            pending = nil
            expired?.claim(.failure(ResidentHelperFailure.timedOut))?.resume()
        }
    }

    private func cancel(_ ticket: UUID) {
        if pending?.ticket == ticket {
            let cancelled = pending
            pending = nil
            cancelled?.timer?.cancel()
            cancelled?.claim(.failure(CancellationError()))?.resume()
        } else if let active, active.ticket == ticket, let delivery = active.claim(.failure(CancellationError())) {
            self.active?.continuation = nil
            delivery.resume()
            if let id = active.id, let connection {
                send(ResidentControl(type: "cancel", session: connection.session, id: id), on: connection.token)
            } else if stage == .handshaking {
                // No request names this child yet, so there is nothing to
                // cancel in it. App exit cancels the read first and stops the
                // session next: the child gets its stop frame either way.
                retire(ResidentHelperFailure.transport, graceful: true)
            } else {
                pairingTask?.cancel()
                pairingTask = nil
                finishActive()
            }
        }
    }

    private func pipeFailed(_ token: UUID, reason: ResidentHelperFailure) {
        if connection?.token == token { retire(reason) }
    }

    private func retire(_ error: any Error, graceful: Bool = false, delivering terminal: Delivery? = nil) {
        // A lost pairing or shutdown invalidates every outstanding read.
        // Other errors belong to the active job. Waiters lose the transport
        // but retain their own deadline and cancellation.
        if retiring {
            if error as? ResidentHelperFailure == .pairingChanged { retirementFailure = .pairingChanged }
            return
        }
        switch error as? ResidentHelperFailure {
        case .pairingChanged: retirementFailure = .pairingChanged
        case .stopped: retirementFailure = .stopped
        default: retirementFailure = .transport
        }
        pairingTask?.cancel()
        pairingTask = nil
        let inFlight = active
        let waiting = pending
        active = nil
        pending = nil
        inFlight?.timer?.cancel()
        waiting?.timer?.cancel()
        if let waiting { waitForExit(waiting) }
        let delivery = terminal ?? inFlight?.claim(.failure(error))
        guard let child = connection else {
            finishRetirement(delivery)
            return
        }
        connection = nil
        child.reader?.cancel()
        child.diagnostics?.cancel()
        if graceful, let stop = try? residentFrame(ResidentControl(type: "stop", session: child.session, id: nil)) {
            child.transport.write(stop) { _ in }
            child.transport.finishInput()
        } else {
            child.transport.closePipes()
        }
        let timing = self.timing
        let started = timing.now()
        let force = Task {
            do {
                try await timing.sleep(started.advanced(by: timing.terminateAfter))
                child.transport.closePipes()
                child.transport.signal(SIGTERM)
                try await timing.sleep(started.advanced(by: timing.killAfter))
                child.transport.signal(SIGKILL)
            } catch {}
        }
        Task {
            await child.transport.waitForExit()
            force.cancel()
            child.transport.closePipes()
            finishRetirement(delivery)
        }
    }

    private func finishRetirement(_ delivery: Delivery?) {
        let failure: ResidentHelperFailure = stopped ? .stopped : (retirementFailure ?? .transport)
        retirementFailure = nil
        if failure == .transport {
            delivery?.resume()
        } else {
            delivery?.continuation.resume(throwing: failure)
        }
        let waiters = retirementWaiters
        retirementWaiters.removeAll()
        for waiter in waiters { waiter(failure) }
    }
}

private struct ResidentHello: Encodable {
    let type = "hello"
    let session: String
    let protocolVersion = 1
    let build: ResidentHelperBuild
    let rootIdentity: String

    enum CodingKeys: String, CodingKey {
        case type, session, build
        case protocolVersion = "protocol"
        case rootIdentity = "root_identity"
    }
}

private struct ResidentControl: Encodable {
    let type: String
    let session: String
    let id: UInt64?
}

private struct ResidentRequestFrame: Encodable {
    let session: String
    let id: UInt64
    let remaining: Int64
    let request: ResidentHelperRequest

    enum CodingKeys: String, CodingKey {
        case type, session, id, op, params
        case remaining = "remaining_ms"
    }

    private struct ServingParams: Encodable {
        let recent_limit: Int
        let request_id: String?
    }

    func encode(to encoder: any Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode("request", forKey: .type)
        try container.encode(session, forKey: .session)
        try container.encode(id, forKey: .id)
        try container.encode(request.operation, forKey: .op)
        try container.encode(remaining, forKey: .remaining)
        switch request {
        case .serving(let recentLimit, let requestID):
            try container.encode(ServingParams(recent_limit: recentLimit, request_id: requestID), forKey: .params)
        case .sessionScope(let scope):
            try container.encode(scope, forKey: .params)
        case .sessionScopeBatch(var scope):
            scope.client = nil
            scope.period = nil
            try container.encode(scope, forKey: .params)
        }
    }
}

private func residentFrame<T: Encodable>(_ value: T) throws -> Data {
    let body = try JSONEncoder().encode(value)
    guard body.count <= 16 * 1024 else { throw ResidentHelperFailure.malformedFrame }
    var length = UInt32(body.count).bigEndian
    var frame = withUnsafeBytes(of: &length) { Data($0) }
    frame.append(body)
    return frame
}

private enum ResidentTerminal {
    case cancelled
    case reply(ResidentHelperReply)
}

/// Foundation validates the JSON syntax. Retaining the original field ranges
/// preserves the finite envelope exactly and rejects duplicate protocol keys.
private struct ResidentFields {
    private let data: Data
    private let fields: [String: Range<Int>]

    init(_ data: Data) throws {
        guard String(data: data, encoding: .utf8) != nil,
              try JSONSerialization.jsonObject(with: data) is [String: Any] else {
            throw ResidentHelperFailure.malformedFrame
        }
        var scanner = ResidentFieldScanner(bytes: Array(data))
        self.fields = try scanner.readObject()
        self.data = data
    }

    func require(_ keys: Set<String>) throws {
        guard Set(fields.keys) == keys else { throw ResidentHelperFailure.malformedFrame }
    }

    func raw(_ key: String) throws -> Data {
        guard let range = fields[key] else { throw ResidentHelperFailure.malformedFrame }
        return data.subdata(in: range)
    }

    func value<T: Decodable>(_ key: String, as type: T.Type) throws -> T {
        try JSONDecoder().decode(type, from: raw(key))
    }

    func uint(_ key: String) throws -> UInt64 {
        let bytes = try raw(key)
        guard !bytes.isEmpty, bytes.allSatisfy({ (48...57).contains($0) }),
              let id = UInt64(String(decoding: bytes, as: UTF8.self)) else {
            throw ResidentHelperFailure.malformedFrame
        }
        return id
    }

    func terminal(type: String, request: ResidentHelperRequest) throws -> ResidentTerminal {
        let identity: Set<String> = ["type", "session", "id"]
        switch type {
        case "cancelled":
            try require(identity)
            return .cancelled
        case "result":
            if fields["miss"] != nil {
                try require(identity.union(["miss"]))
                guard case .serving = request, try raw("miss") == Data("true".utf8) else {
                    throw ResidentHelperFailure.malformedFrame
                }
                return .reply(.miss)
            }
            try require(identity.union(["data"]))
            let envelope = try raw("data")
            guard envelope.first == UInt8(ascii: "{") else { throw ResidentHelperFailure.malformedFrame }
            return .reply(.data(envelope))
        case "error":
            try require(identity.union(["error"]))
            let error = try ResidentFields(raw("error"))
            var resource: String?
            var reason: String?
            var keys: Set<String> = ["code", "message"]
            if error.fields["details"] != nil {
                keys.insert("details")
                let details = try ResidentFields(error.raw("details"))
                try details.require(["resource", "reason"])
                resource = try details.value("resource", as: String.self)
                reason = try details.value("reason", as: String.self)
            }
            try error.require(keys)
            return .reply(.rejected(try ResidentHelperRejection(code: error.value("code", as: String.self),
                                                               message: error.value("message", as: String.self),
                                                               resource: resource, reason: reason)))
        default:
            throw ResidentHelperFailure.malformedFrame
        }
    }
}

/// Locates top-level field values in an already validated JSON object. It
/// doesn't materialize a second object tree or normalize the envelope bytes.
private struct ResidentFieldScanner {
    let bytes: [UInt8]
    var offset = 0

    mutating func readObject() throws -> [String: Range<Int>] {
        var fields: [String: Range<Int>] = [:]
        guard take(123) else { throw ResidentHelperFailure.malformedFrame }
        if !take(125) {
            repeat {
                skipWhitespace()
                let keyIndex = offset
                guard offset < bytes.count, bytes[offset] == 34 else { throw ResidentHelperFailure.malformedFrame }
                try skipString()
                let key = try JSONDecoder().decode(String.self, from: Data(bytes[keyIndex..<offset]))
                guard fields[key] == nil, take(58) else { throw ResidentHelperFailure.malformedFrame }
                skipWhitespace()
                let start = offset
                try skipValue()
                var end = offset
                while end > start, isWhitespace(bytes[end - 1]) { end -= 1 }
                fields[key] = start..<end
            } while take(44)
            guard take(125) else { throw ResidentHelperFailure.malformedFrame }
        }
        skipWhitespace()
        guard offset == bytes.count else { throw ResidentHelperFailure.malformedFrame }
        return fields
    }

    private mutating func skipValue() throws {
        var depth = 0
        while offset < bytes.count {
            let byte = bytes[offset]
            switch byte {
            case 34:
                try skipString()
                continue
            case 123, 91: depth += 1
            case 125, 93:
                if depth == 0 { return }
                depth -= 1
            case 44:
                if depth == 0 { return }
            default: break
            }
            offset += 1
        }
    }

    private mutating func skipString() throws {
        offset += 1
        while offset < bytes.count {
            let byte = bytes[offset]
            offset += 1
            if byte == 34 { return }
            if byte == 92 { offset += 1 }
        }
        throw ResidentHelperFailure.malformedFrame
    }

    private mutating func take(_ byte: UInt8) -> Bool {
        skipWhitespace()
        guard offset < bytes.count, bytes[offset] == byte else { return false }
        offset += 1
        return true
    }

    private mutating func skipWhitespace() {
        while offset < bytes.count, isWhitespace(bytes[offset]) { offset += 1 }
    }

    private func isWhitespace(_ byte: UInt8) -> Bool {
        byte == 9 || byte == 10 || byte == 13 || byte == 32
    }
}

/// Darwin has no pipe2. This lock spans pipe creation and all native launches
/// in this transport. The other App launch sites use Foundation Process,
/// whose Darwin launch also closes descriptors outside its explicit set.
final class ResidentProcess: ResidentHelperTransport, @unchecked Sendable {
    private static let spawnLock = NSLock()
    private let input: DispatchIO
    private let output: DispatchIO
    private let stderr: DispatchIO
    private let writer = DispatchQueue(label: "AgentDeck.resident.write")
    private let reader = DispatchQueue(label: "AgentDeck.resident.read")
    private let drainer = DispatchQueue(label: "AgentDeck.resident.diagnostics")
    private let child: ResidentChild
    let pid: pid_t

    private init(pid: pid_t, input: Int32, output: Int32, stderr: Int32,
                 didObserve: (@Sendable (Int32, Int32) -> Void)?) {
        self.pid = pid
        self.input = DispatchIO(type: .stream, fileDescriptor: input, queue: writer) { _ in Darwin.close(input) }
        self.output = DispatchIO(type: .stream, fileDescriptor: output, queue: reader) { _ in Darwin.close(output) }
        self.stderr = DispatchIO(type: .stream, fileDescriptor: stderr, queue: drainer) { _ in Darwin.close(stderr) }
        child = ResidentChild(pid, didObserve: didObserve)
    }

    static func spawn(_ pair: ResidentHelperPairing) throws -> ResidentProcess {
        try pair.recheckPaths()
        return try spawn(executable: pair.executable.path, arguments: ["desktop-resident"], environment: pair.environment)
    }

    // The fixture can start its own synthetic peer or put the exact embedded
    // helper behind a test sandbox. Public callers only get the paired entry.
    static func spawn(executable: String, arguments: [String], environment: [String: String],
                      didObserve: (@Sendable (Int32, Int32) -> Void)? = nil,
                      openPipe: (UnsafeMutablePointer<Int32>) -> Int32 = Darwin.pipe,
                      runSpawn: (() -> Int32) -> Int32 = { $0() }) throws -> ResidentProcess {
        try spawnLock.withLock {
            var owned: Set<Int32> = []
            defer { for descriptor in owned { Darwin.close(descriptor) } }

            func makePipe() throws -> (read: Int32, write: Int32) {
                var fds: [Int32] = [-1, -1]
                guard openPipe(&fds) == 0 else { throw ResidentHelperFailure.transport }
                owned.formUnion(fds)
                for i in fds.indices {
                    // Keep actions independent of a closed standard descriptor.
                    if fds[i] <= STDERR_FILENO {
                        let duplicate = fcntl(fds[i], F_DUPFD_CLOEXEC, 3)
                        guard duplicate >= 0 else { throw ResidentHelperFailure.transport }
                        Darwin.close(fds[i])
                        owned.remove(fds[i])
                        fds[i] = duplicate
                        owned.insert(duplicate)
                    } else {
                        guard fcntl(fds[i], F_SETFD, FD_CLOEXEC) == 0 else { throw ResidentHelperFailure.transport }
                    }
                }
                return (fds[0], fds[1])
            }

            let input = try makePipe(), output = try makePipe(), stderr = try makePipe()
            guard fcntl(input.write, F_SETNOSIGPIPE, 1) == 0 else { throw ResidentHelperFailure.transport }
            var actions: posix_spawn_file_actions_t?
            guard posix_spawn_file_actions_init(&actions) == 0 else { throw ResidentHelperFailure.transport }
            defer { posix_spawn_file_actions_destroy(&actions) }
            guard posix_spawn_file_actions_adddup2(&actions, input.read, STDIN_FILENO) == 0,
                  posix_spawn_file_actions_adddup2(&actions, output.write, STDOUT_FILENO) == 0,
                  posix_spawn_file_actions_adddup2(&actions, stderr.write, STDERR_FILENO) == 0 else {
                throw ResidentHelperFailure.transport
            }
            var attributes: posix_spawnattr_t?
            guard posix_spawnattr_init(&attributes) == 0 else { throw ResidentHelperFailure.transport }
            defer { posix_spawnattr_destroy(&attributes) }
            var defaultSignals = sigset_t(), mask = sigset_t()
            sigemptyset(&defaultSignals)
            sigaddset(&defaultSignals, SIGTERM)
            sigaddset(&defaultSignals, SIGINT)
            sigemptyset(&mask)
            guard posix_spawnattr_setsigdefault(&attributes, &defaultSignals) == 0,
                  posix_spawnattr_setsigmask(&attributes, &mask) == 0,
                  posix_spawnattr_setflags(&attributes, Int16(POSIX_SPAWN_CLOEXEC_DEFAULT | POSIX_SPAWN_SETSIGDEF | POSIX_SPAWN_SETSIGMASK)) == 0 else {
                throw ResidentHelperFailure.transport
            }

            var pid: pid_t = 0
            let code = try residentCStrings([executable] + arguments) { argv in
                try residentCStrings(environment.sorted(by: { $0.key < $1.key }).map { "\($0.key)=\($0.value)" }) { envp in
                    runSpawn { posix_spawn(&pid, executable, &actions, &attributes, argv, envp) }
                }
            }
            guard code == 0 else { throw ResidentHelperFailure.transport }
            for fd in [input.read, output.write, stderr.write] {
                Darwin.close(fd)
                owned.remove(fd)
            }
            for fd in [input.write, output.read, stderr.read] { owned.remove(fd) }
            return ResidentProcess(pid: pid, input: input.write, output: output.read, stderr: stderr.read,
                                   didObserve: didObserve)
        }
    }

    deinit { closePipes(); child.signal(SIGTERM) }

    func write(_ bytes: Data, completion: @escaping @Sendable (Bool) -> Void) {
        input.write(offset: 0, data: bytes.withUnsafeBytes { DispatchData(bytes: $0) }, queue: writer) { done, _, code in
            if done { completion(code == 0) }
        }
    }

    func read(_ count: Int) async throws -> Data {
        try await read(output, count: count, queue: reader)
    }

    func drainDiagnostics() async throws {
        var count = 0
        var classification = Data()
        while !Task.isCancelled {
            let bytes = try await read(stderr, count: 4096, queue: drainer)
            if bytes.isEmpty { break }
            count += bytes.count
            if count <= 32 { classification.append(bytes) }
            guard count <= 512 * 1024 else { throw ResidentHelperFailure.transport }
        }
        if count == classification.count,
           classification == Data("state_ownership_refused\n".utf8)
            || classification == Data("resident_identity_changed\n".utf8) {
            throw ResidentHelperFailure.pairingChanged
        }
    }

    func finishInput() { input.close() }

    func closePipes() {
        input.close(flags: .stop)
        output.close(flags: .stop)
        stderr.close(flags: .stop)
    }

    func signal(_ signal: Int32) { child.signal(signal) }

    func waitForExit() async { await child.waitForExit() }

    private func read(_ channel: DispatchIO, count: Int, queue: DispatchQueue) async throws -> Data {
        try await withCheckedThrowingContinuation { continuation in
            let bytes = ResidentReadBuffer()
            channel.read(offset: 0, length: count, queue: queue) { done, chunk, code in
                if let chunk { bytes.data.append(contentsOf: chunk) }
                if done {
                    if code == 0 { continuation.resume(returning: bytes.data) }
                    else { continuation.resume(throwing: ResidentHelperFailure.transport) }
                }
            }
        }
    }
}

/// Accessed only by one DispatchIO stream operation on its serial queue.
private final class ResidentReadBuffer: @unchecked Sendable {
    var data = Data()
}

private func residentCStrings<T>(_ strings: [String], _ body: (UnsafeMutablePointer<UnsafeMutablePointer<CChar>?>) throws -> T) throws -> T {
    guard strings.allSatisfy({ !$0.utf8.contains(0) }) else { throw ResidentHelperFailure.pairingChanged }
    var pointers = strings.map { strdup($0) }
    defer { for pointer in pointers { free(pointer) } }
    guard pointers.allSatisfy({ $0 != nil }) else { throw ResidentHelperFailure.transport }
    pointers.append(nil)
    return try pointers.withUnsafeMutableBufferPointer { try body($0.baseAddress!) }
}

final class ResidentChild: @unchecked Sendable {
    private let lock = NSLock()
    private var pid: pid_t?
    // nil means that reaping is complete, including the error path.
    private var waiters: [CheckedContinuation<Void, Never>]? = []

    var isReaped: Bool { lock.withLock { waiters == nil } }

    init(_ pid: pid_t, didObserve: (@Sendable (Int32, Int32) -> Void)? = nil,
         observe: @escaping @Sendable (pid_t, UnsafeMutablePointer<siginfo_t>) -> Int32 = {
             waitid(P_PID, id_t($0), $1, WEXITED | WNOWAIT)
         }) {
        self.pid = pid
        // Wait for the kernel's waitable state, not an exit notification
        // that can arrive before waitpid(WNOHANG) can collect the child.
        // Retain the owner until exit even if no reader ever waits.
        Thread.detachNewThread { self.collect(pid, didObserve: didObserve, observe: observe) }
    }

    func signal(_ value: Int32) {
        lock.withLock {
            if let pid { Darwin.kill(pid, value) }
        }
    }

    func waitForExit() async {
        await withCheckedContinuation { waiter in
            let exited = lock.withLock {
                guard waiters != nil else { return true }
                waiters?.append(waiter)
                return false
            }
            if exited { waiter.resume() }
        }
    }

    private func collect(_ child: pid_t, didObserve: (@Sendable (Int32, Int32) -> Void)?,
                         observe: (pid_t, UnsafeMutablePointer<siginfo_t>) -> Int32) {
        while true {
            // Darwin can report CLD_STOPPED even with WEXITED alone.
            // Keep the PID reserved until we own the signal lock.
            var info = siginfo_t()
            var observed: Int32
            repeat {
                observed = observe(child, &info)
            } while observed == -1 && errno == EINTR
            let alreadyGone = observed == -1 && errno == ECHILD

            let outcome: Outcome = lock.withLock {
                var outcome = Outcome.finished
                if observed == 0 {
                    // Test synchronization only. The observer must not block.
                    didObserve?(info.si_code, info.si_status)
                    // Consume the pending change once so the next WNOWAIT
                    // sleeps. A stop may have become an exit before we got
                    // the lock, or disappeared after SIGCONT.
                    var change = siginfo_t()
                    var result: Int32
                    repeat {
                        result = waitid(P_PID, id_t(child), &change, WEXITED | WSTOPPED | WCONTINUED | WNOHANG)
                    } while result == -1 && errno == EINTR
                    if result == 0 {
                        guard change.si_pid == child else { return .waiting }
                        switch change.si_code {
                        case CLD_EXITED, CLD_KILLED, CLD_DUMPED: break
                        default: return .waiting
                        }
                    } else if errno != ECHILD {
                        outcome = .waitFailed
                    }
                } else if !alreadyGone {
                    outcome = .waitFailed
                }
                if outcome == .waitFailed {
                    // Disarm signals before the fallback reap releases the PID.
                    Darwin.kill(child, SIGKILL)
                }
                pid = nil
                return outcome
            }
            if outcome == .waiting { continue }
            if outcome == .waitFailed {
                var status: Int32 = 0
                var result: pid_t
                repeat { result = waitpid(child, &status, 0) } while result == -1 && errno == EINTR
            }
            let done = lock.withLock {
                defer { waiters = nil }
                return waiters ?? []
            }
            for waiter in done { waiter.resume() }
            return
        }
    }

    private enum Outcome { case waiting, finished, waitFailed }
}
