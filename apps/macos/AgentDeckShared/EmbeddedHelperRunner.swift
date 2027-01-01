import CryptoKit
import Darwin
import Foundation
import Observation
import os

public struct HelperProcessOutput: Equatable, Sendable {
    public let exitStatus: Int32
    public let stdout: Data
    public let stderr: Data
    public let stdoutTruncated: Bool
    public let stderrTruncated: Bool

    public init(
        exitStatus: Int32,
        stdout: Data,
        stderr: Data = Data(),
        stdoutTruncated: Bool = false,
        stderrTruncated: Bool = false
    ) {
        self.exitStatus = exitStatus
        self.stdout = stdout
        self.stderr = stderr
        self.stdoutTruncated = stdoutTruncated
        self.stderrTruncated = stderrTruncated
    }
}

public struct HelperProcessLinesOutput: Equatable, Sendable {
	public let exitStatus: Int32
	public let stdoutLines: [Data]
	public let stdoutBytes: Int
	public let stderr: Data
	public let stdoutLineTruncated: Bool
	public let stderrTruncated: Bool

	public init(
		exitStatus: Int32,
		stdoutLines: [Data],
		stdoutBytes: Int,
		stderr: Data = Data(),
		stdoutLineTruncated: Bool = false,
		stderrTruncated: Bool = false
	) {
		self.exitStatus = exitStatus
		self.stdoutLines = stdoutLines
		self.stdoutBytes = stdoutBytes
		self.stderr = stderr
		self.stdoutLineTruncated = stdoutLineTruncated
		self.stderrTruncated = stderrTruncated
	}
}

public protocol EmbeddedHelperProcess: Sendable {
    func run(
        executableURL: URL,
        arguments: [String],
        environment: [String: String],
        timeout: Duration
    ) async throws -> HelperProcessOutput

	func runLines(
		executableURL: URL,
		arguments: [String],
		environment: [String: String],
		timeout: Duration,
		maximumLineBytes: Int,
		maximumLines: Int
	) async throws -> HelperProcessLinesOutput

	func runLines(
		executableURL: URL,
		arguments: [String],
		environment: [String: String],
		timeout: Duration,
		maximumLineBytes: Int,
		maximumLines: Int,
		onLine: @escaping @Sendable (Data) -> Void
	) async throws -> HelperProcessLinesOutput
}

public extension EmbeddedHelperProcess {
	func runLines(
		executableURL: URL,
		arguments: [String],
		environment: [String: String],
		timeout: Duration,
		maximumLineBytes: Int,
		maximumLines: Int,
		onLine: @escaping @Sendable (Data) -> Void
	) async throws -> HelperProcessLinesOutput {
		let output = try await runLines(
			executableURL: executableURL,
			arguments: arguments,
			environment: environment,
			timeout: timeout,
			maximumLineBytes: maximumLineBytes,
			maximumLines: maximumLines
		)
		for line in output.stdoutLines {
			onLine(line)
		}
		return output
	}

	func runLines(
		executableURL: URL,
		arguments: [String],
		environment: [String: String],
		timeout: Duration,
		maximumLineBytes _: Int,
		maximumLines _: Int
	) async throws -> HelperProcessLinesOutput {
		let output = try await run(
			executableURL: executableURL,
			arguments: arguments,
			environment: environment,
			timeout: timeout
		)
		return HelperProcessLinesOutput(
			exitStatus: output.exitStatus,
			stdoutLines: output.stdout.isEmpty ? [] : [output.stdout],
			stdoutBytes: output.stdout.count,
			stderr: output.stderr,
			stdoutLineTruncated: output.stdoutTruncated,
			stderrTruncated: output.stderrTruncated
		)
	}
}

public enum HelperExecutionError: Error, Equatable, Sendable, LocalizedError {
    case missingEmbeddedHelper
    case invalidRecentLimit(Int)
    case launchFailed
    case timedOut
    /// Another AgentDeck program kept the state for longer than this one waits.
    case stateBusy
    case cancelled
    case nonZeroExit(Int32)
    case outputLimitExceeded
    case malformedOutput

    public var errorDescription: String? {
        switch self {
        case .missingEmbeddedHelper:
            return "The embedded AgentDeck helper is unavailable."
        case .invalidRecentLimit:
            return "The desktop recent-session limit is invalid."
        case .launchFailed:
            return "The embedded AgentDeck helper could not start."
        case .timedOut:
            return "The embedded AgentDeck helper timed out."
        case .stateBusy:
            return "Another AgentDeck program is upgrading or using AgentDeck data."
        case .cancelled:
            return "The desktop refresh was cancelled."
        case .nonZeroExit:
            return "The embedded AgentDeck helper failed."
        case .outputLimitExceeded:
            return "The embedded AgentDeck helper produced too much output."
        case .malformedOutput:
            return "The embedded AgentDeck helper returned invalid output."
        }
    }
}

public enum DesktopScanStage: String, Codable, Equatable, Sendable {
	case waiting
	case checking
	case importing
	case statistics
	case completed
}

public struct DesktopScanDomainProgress: Codable, Equatable, Sendable {
	public let state: String
	public let committed: Int
	/// Absent until discovery/planning establishes the domain's inventory
	/// size — never a guessed zero.
	public let total: Int?
	public let skipped: Int
}

public struct DesktopScanProgress: Codable, Equatable, Sendable {
	public let sequence: UInt64
	public let stage: DesktopScanStage
	public let usage: DesktopScanDomainProgress
	public let session: DesktopScanDomainProgress

	public static let waiting = DesktopScanProgress(
		sequence: 0,
		stage: .waiting,
		usage: DesktopScanDomainProgress(state: "pending", committed: 0, total: nil, skipped: 0),
		session: DesktopScanDomainProgress(state: "pending", committed: 0, total: nil, skipped: 0)
	)
}

public final class FoundationEmbeddedHelperProcess: EmbeddedHelperProcess, @unchecked Sendable {
	/// The compact desktop snapshot is held below 128 KiB by contract tests. The
	/// process cap keeps one additional bounded margin for environment-dependent
	/// provider candidates and warnings without accepting unbounded output.
    public static let maximumCapturedBytes = 512 * 1024

    public init() {}

    public func run(
        executableURL: URL,
        arguments: [String],
        environment: [String: String],
        timeout: Duration
    ) async throws -> HelperProcessOutput {
        if Task.isCancelled {
            throw HelperExecutionError.cancelled
        }

        let process = Process()
        let stdoutPipe = Pipe()
        let stderrPipe = Pipe()
        let stdout = BoundedData(maximumBytes: Self.maximumCapturedBytes)
        let stderr = BoundedData(maximumBytes: Self.maximumCapturedBytes)

        process.executableURL = executableURL
        process.arguments = arguments
        process.environment = environment
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = stdoutPipe
        process.standardError = stderrPipe

        let stdoutBarrier = startCapture(from: stdoutPipe.fileHandleForReading, into: stdout)
        let stderrBarrier = startCapture(from: stderrPipe.fileHandleForReading, into: stderr)

        let running = RunningProcess(process)
        do {
            try process.run()
			PerfTrace.mark(.helperStart)
        } catch {
            try? stdoutPipe.fileHandleForWriting.close()
            try? stderrPipe.fileHandleForWriting.close()
            finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
            finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
            throw HelperExecutionError.launchFailed
        }
        try? stdoutPipe.fileHandleForWriting.close()
        try? stderrPipe.fileHandleForWriting.close()

        do {
            let exitStatus = try await withTaskCancellationHandler(
                operation: { try await waitForExit(running, timeout: timeout) },
                onCancel: { running.terminate() }
            )
            if Task.isCancelled {
                throw HelperExecutionError.cancelled
            }
            finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
            finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
            return HelperProcessOutput(
                exitStatus: exitStatus,
                stdout: stdout.value,
                stderr: stderr.value,
                stdoutTruncated: stdout.wasTruncated,
                stderrTruncated: stderr.wasTruncated
            )
        } catch is CancellationError {
            running.terminate()
            finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
            finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
            throw HelperExecutionError.cancelled
        } catch {
            running.terminate()
            finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
            finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
            if let helperError = error as? HelperExecutionError {
                throw helperError
            }
            throw HelperExecutionError.launchFailed
        }
    }

	public func runLines(
		executableURL: URL,
		arguments: [String],
		environment: [String: String],
		timeout: Duration,
		maximumLineBytes: Int,
		maximumLines: Int
	) async throws -> HelperProcessLinesOutput {
		try await runLines(
			executableURL: executableURL,
			arguments: arguments,
			environment: environment,
			timeout: timeout,
			maximumLineBytes: maximumLineBytes,
			maximumLines: maximumLines,
			onLine: { _ in }
		)
	}

	public func runLines(
		executableURL: URL,
		arguments: [String],
		environment: [String: String],
		timeout: Duration,
		maximumLineBytes: Int,
		maximumLines: Int,
		onLine: @escaping @Sendable (Data) -> Void
	) async throws -> HelperProcessLinesOutput {
		if Task.isCancelled {
			throw HelperExecutionError.cancelled
		}

		let process = Process()
		let stdoutPipe = Pipe()
		let stderrPipe = Pipe()
		let stdout = BoundedLines(maximumLineBytes: maximumLineBytes, maximumLines: maximumLines, onLine: onLine)
		let stderr = BoundedData(maximumBytes: Self.maximumCapturedBytes)

		process.executableURL = executableURL
		process.arguments = arguments
		process.environment = environment
		process.standardInput = FileHandle.nullDevice
		process.standardOutput = stdoutPipe
		process.standardError = stderrPipe

		let stdoutBarrier = startCapture(from: stdoutPipe.fileHandleForReading, into: stdout)
		let stderrBarrier = startCapture(from: stderrPipe.fileHandleForReading, into: stderr)

		let running = RunningProcess(process)
		do {
			try process.run()
			PerfTrace.mark(.helperStart)
		} catch {
			try? stdoutPipe.fileHandleForWriting.close()
			try? stderrPipe.fileHandleForWriting.close()
			finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
			finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
			throw HelperExecutionError.launchFailed
		}
		try? stdoutPipe.fileHandleForWriting.close()
		try? stderrPipe.fileHandleForWriting.close()

		do {
			let exitStatus = try await withTaskCancellationHandler(
				operation: { try await waitForExit(running, timeout: timeout) },
				onCancel: { running.terminate() }
			)
			if Task.isCancelled {
				throw HelperExecutionError.cancelled
			}
			finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
			finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
			return HelperProcessLinesOutput(
				exitStatus: exitStatus,
				stdoutLines: stdout.lines,
				stdoutBytes: stdout.totalBytes,
				stderr: stderr.value,
				stdoutLineTruncated: stdout.wasTruncated,
				stderrTruncated: stderr.wasTruncated
			)
		} catch is CancellationError {
			running.terminate()
			finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
			finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
			throw HelperExecutionError.cancelled
		} catch {
			running.terminate()
			finishCapture(from: stdoutPipe.fileHandleForReading, into: stdout, barrier: stdoutBarrier)
			finishCapture(from: stderrPipe.fileHandleForReading, into: stderr, barrier: stderrBarrier)
			if let helperError = error as? HelperExecutionError {
				throw helperError
			}
			throw HelperExecutionError.launchFailed
		}
	}

    private func startCapture(from handle: FileHandle, into capture: BoundedData) -> CaptureBarrier {
        let barrier = CaptureBarrier()
        handle.readabilityHandler = { readableHandle in
            barrier.withCallback {
                let chunk = readableHandle.availableData
                if chunk.isEmpty {
                    readableHandle.readabilityHandler = nil
                    return
                }
                capture.append(chunk)
            }
        }
        return barrier
    }

    private func finishCapture(from handle: FileHandle, into capture: BoundedData, barrier: CaptureBarrier) {
        barrier.stopAccepting()
        handle.readabilityHandler = nil
        barrier.waitUntilIdle()
        capture.append(handle.readDataToEndOfFile())
        try? handle.close()
    }

	private func startCapture(from handle: FileHandle, into capture: BoundedLines) -> CaptureBarrier {
		let barrier = CaptureBarrier()
		handle.readabilityHandler = { readableHandle in
			barrier.withCallback {
				let chunk = readableHandle.availableData
				if chunk.isEmpty {
					readableHandle.readabilityHandler = nil
					return
				}
				capture.append(chunk)
			}
		}
		return barrier
	}

	private func finishCapture(from handle: FileHandle, into capture: BoundedLines, barrier: CaptureBarrier) {
		barrier.stopAccepting()
		handle.readabilityHandler = nil
		barrier.waitUntilIdle()
		capture.append(handle.readDataToEndOfFile())
		capture.finish()
		try? handle.close()
	}
}

private final class CaptureBarrier: @unchecked Sendable {
	private let condition = NSCondition()
	private var accepting = true
	private var activeCallbacks = 0

	func withCallback(_ body: () -> Void) {
		condition.lock()
		guard accepting else {
			condition.unlock()
			return
		}
		activeCallbacks += 1
		condition.unlock()

		body()

		condition.lock()
		activeCallbacks -= 1
		if activeCallbacks == 0 {
			condition.broadcast()
		}
		condition.unlock()
	}

	func stopAccepting() {
		condition.lock()
		accepting = false
		condition.unlock()
	}

	func waitUntilIdle() {
		condition.lock()
		while activeCallbacks > 0 {
			condition.wait()
		}
		condition.unlock()
	}
}


// The helper owns state-path selection. This decoder deliberately does not
// accept a lock path or account identity from the wire.
struct NativeStateLocation: Decodable, Sendable {
    let installed: Bool
    let stateRoot: String
    /// The helper found databases of an older version. Absent in its answer
    /// when nothing is pending.
    var migrationRequired: Bool? = nil
    enum CodingKeys: String, CodingKey {
        case installed, stateRoot = "state_root", migrationRequired = "migration_required"
    }

    static func decode(_ data: Data) throws -> Self {
        struct Envelope: Decodable {
            let schema_version: Int
            let command: String
            let data: NativeStateLocation
            let partial: Bool
            let error: DesktopWireOutputErrorV1?
        }
        let envelope = try JSONDecoder().decode(Envelope.self, from: data)
        guard envelope.schema_version == 1, envelope.command == "desktop.state-location",
              !envelope.partial, envelope.error == nil,
              envelope.data.stateRoot.hasPrefix("/"),
              !envelope.data.stateRoot.utf8.contains(0) else {
            throw HelperExecutionError.malformedOutput
        }
        return envelope.data
    }
}

/// Another program holds the state, for example a CLI that is upgrading it.
struct NativeStateBusy: Error {
    static func isReported(in stderr: Data) -> Bool {
        struct Envelope: Decodable {
            struct Failure: Decodable {
                struct Details: Decodable { let reason: String? }
                let code: String
                let details: Details?
            }
            let error: Failure
        }
        guard let failure = try? JSONDecoder().decode(Envelope.self, from: stderr).error else { return false }
        return failure.code == "state_busy"
            || failure.code == "state_ownership_refused" && failure.details?.reason == "ownership_busy"
    }
}

/// The descriptor is synchronized separately so App termination can release it
/// synchronously, including while an asynchronous helper query is in flight.
private final class NativeOwnershipDescriptor: @unchecked Sendable {
    private let mutex = NSLock()
    private var descriptor: Int32 = -1
    private var stopped = false
    private var draining = false

    var isHeld: Bool { mutex.withLock { descriptor >= 0 } }
    func checkOpen() throws {
        try mutex.withLock { if stopped || draining { throw HelperExecutionError.cancelled } }
    }
    func install(_ fd: Int32) throws {
        try mutex.withLock {
            guard !stopped, !draining else { Darwin.close(fd); throw HelperExecutionError.cancelled }
            descriptor = fd
        }
    }
    /// From here on a failed or withdrawn resolution gives nothing up. Only
    /// the end of the drain does, through `release(stop: true)`.
    func beginDraining() { mutex.withLock { draining = true } }
    func release(stop: Bool = false) {
        mutex.withLock {
            if stop { stopped = true }
            guard stopped || !draining else { return }
            if descriptor >= 0 { Darwin.close(descriptor); descriptor = -1 }
        }
    }
    deinit { release(stop: true) }
}

actor NativeOwnershipSession {
    private let accountHome: @Sendable () throws -> URL
    private let lockWait: Duration
    private let restartWait: Duration
    private let restartDelay: Duration
    private nonisolated let descriptor = NativeOwnershipDescriptor()
    private var busy = false
    private var waiters: [(id: UInt64, turn: CheckedContinuation<Void, any Error>)] = []
    private var lastWaiter: UInt64 = 0

    init(accountHome: @escaping @Sendable () throws -> URL = NativeOwnershipSession.systemAccountHome,
         lockWait: Duration = .seconds(5), restartWait: Duration = .seconds(60), restartDelay: Duration = .milliseconds(500)) {
        self.accountHome = accountHome
        self.lockWait = lockWait
        self.restartWait = restartWait
        self.restartDelay = restartDelay
    }

    nonisolated func checkOpen() throws { try descriptor.checkOpen() }

    /// App exit: no resolution starts or goes on, and the lock stays held.
    nonisolated func beginDraining() { descriptor.beginDraining() }

    nonisolated func close() { descriptor.release(stop: true) }

    static func systemAccountHome() throws -> URL {
        var record = passwd()
        var result: UnsafeMutablePointer<passwd>?
        var buffer = [CChar](repeating: 0, count: 16 * 1024)
        let home: String? = buffer.withUnsafeMutableBufferPointer { bytes in
            guard getpwuid_r(getuid(), &record, bytes.baseAddress, bytes.count, &result) == 0,
                  result != nil, let directory = record.pw_dir else { return nil }
            return String(cString: directory)
        }
        guard let home, home.hasPrefix("/") else { throw HelperExecutionError.launchFailed }
        return URL(fileURLWithPath: home, isDirectory: true).resolvingSymlinksInPath()
    }

    // Foundation may preserve /private/tmp for a missing leaf while reducing
    // an existing parent to /tmp. Compare physical paths even before first use.
    static func physicalPath(_ url: URL) throws -> String {
        var path = url.standardizedFileURL.path
        guard path.hasPrefix("/") else { throw HelperExecutionError.malformedOutput }
        var missing: [String] = []
        while true {
            if let resolved = Darwin.realpath(path, nil) {
                defer { free(resolved) }
                return missing.reversed().reduce(String(cString: resolved)) {
                    ($0 as NSString).appendingPathComponent($1)
                }
            }
            guard errno == ENOENT, path != "/" else { throw HelperExecutionError.launchFailed }
            // A dangling symlink is not an absent ordinary component.
            var info = stat()
            if lstat(path, &info) == 0 { throw HelperExecutionError.launchFailed }
            missing.append((path as NSString).lastPathComponent)
            path = (path as NSString).deletingLastPathComponent
        }
    }

    /// An older state is upgraded before the shared lock is taken: the helper
    /// needs the lock exclusively, so this session never waits for it while
    /// holding its own. When the state is busy, or its root changed until the
    /// lock was held, the lock is given up and everything starts over. No new
    /// attempt starts after restartWait or callerDeadline; one that is under
    /// way, and with it an upgrade, is not cut short. The deadline also ends
    /// the wait for another caller's attempt and for the shared lock.
    func resolve(
        endingAt callerDeadline: ContinuousClock.Instant? = nil,
        query: @Sendable () async throws -> NativeStateLocation,
        migrate: @Sendable () async throws -> Void = { throw HelperExecutionError.malformedOutput }
    ) async throws -> URL {
        try await takeTurn(before: callerDeadline)
        defer {
            if waiters.isEmpty { busy = false } else { waiters.removeFirst().turn.resume() }
        }
        let clock = ContinuousClock()
        let retryDeadline = clock.now.advanced(by: restartWait)
        let deadline = min(retryDeadline, callerDeadline ?? retryDeadline)
        var upgraded = false
        while true {
            if let callerDeadline, clock.now >= callerDeadline { throw HelperExecutionError.timedOut }
            var expired = HelperExecutionError.timedOut
            do {
                if let root = try await enter(before: callerDeadline, query: query, migrate: migrate, upgradedUnderLock: &upgraded) { return root }
            } catch is NativeStateBusy {
                expired = .stateBusy
            } catch {
                descriptor.release()
                throw error
            }
            descriptor.release()
            guard clock.now.advanced(by: restartDelay) < deadline else { throw expired }
            try await Task.sleep(for: restartDelay)
            guard clock.now < deadline else { throw expired }
        }
    }

    /// A caller that is cancelled, or runs out of time, leaves the queue. The
    /// call it waited for goes on, and nobody else loses their turn.
    private func takeTurn(before deadline: ContinuousClock.Instant?) async throws {
        guard busy else {
            busy = true
            return
        }
        lastWaiter += 1
        let id = lastWaiter
        var expiry: Task<Void, any Error>?
        if let deadline {
            expiry = Task {
                try await Task.sleep(until: deadline, clock: .continuous)
                leaveQueue(id, throwing: HelperExecutionError.timedOut)
            }
        }
        defer { expiry?.cancel() }
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (turn: CheckedContinuation<Void, any Error>) in
                // A task cancelled by now has already run the handler below.
                if Task.isCancelled {
                    turn.resume(throwing: CancellationError())
                } else {
                    waiters.append((id, turn))
                }
            }
        } onCancel: {
            Task { await leaveQueue(id, throwing: CancellationError()) }
        }
    }

    private func leaveQueue(_ id: UInt64, throwing error: any Error) {
        guard let index = waiters.firstIndex(where: { $0.id == id }) else { return }
        waiters.remove(at: index).turn.resume(throwing: error)
    }

    /// One attempt. It returns nil when the root changed before the lock was
    /// held. A state that still needs an upgrade under the lock is upgraded
    /// without it, once per resolve.
    private func enter(
        before callerDeadline: ContinuousClock.Instant?,
        query: @Sendable () async throws -> NativeStateLocation,
        migrate: @Sendable () async throws -> Void,
        upgradedUnderLock restarted: inout Bool
    ) async throws -> URL? {
        try descriptor.checkOpen()
        try Task.checkCancellation()
        var location = try await query()
        try descriptor.checkOpen()
        if location.migrationRequired == true {
            location = try await upgrade(query: query, migrate: migrate)
        }
        let account = URL(fileURLWithPath: try Self.physicalPath(accountHome()))
        let realRoot = try Self.physicalPath(account.appendingPathComponent(".agentdeck"))
        func ownsRealState(_ value: NativeStateLocation) throws -> Bool {
            guard value.installed else { return false }
            return try Self.physicalPath(URL(fileURLWithPath: value.stateRoot)) == realRoot
        }
        let clock = ContinuousClock()
        // An action that is over takes no lock and starts no further read. An
        // upgrade above has its own budget and has ended by now.
        func checkCaller() throws {
            if let callerDeadline, clock.now >= callerDeadline { throw HelperExecutionError.timedOut }
        }
        while try ownsRealState(location), !descriptor.isHeld {
            try checkCaller()
            let directory = account.appendingPathComponent("Library/Application Support/AgentDeck")
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true,
                                                   attributes: [.posixPermissions: 0o700])
            let path = directory.appendingPathComponent("ownership.lock").path
            let fd = Darwin.open(path, O_CREAT | O_RDWR | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK, 0o600)
            guard fd >= 0 else { throw HelperExecutionError.launchFailed }
            var transferred = false
            defer { if !transferred { Darwin.close(fd) } }
            var info = stat()
            guard fstat(fd, &info) == 0, (info.st_mode & S_IFMT) == S_IFREG,
                  fchmod(fd, 0o600) == 0 else { throw HelperExecutionError.launchFailed }
            let deadline = clock.now.advanced(by: lockWait)
            while flock(fd, LOCK_SH | LOCK_NB) != 0 {
                guard errno == EWOULDBLOCK || errno == EAGAIN || errno == EINTR else {
                    throw HelperExecutionError.launchFailed
                }
                try descriptor.checkOpen()
                try Task.checkCancellation()
                guard clock.now < deadline else { throw HelperExecutionError.stateBusy }
                try checkCaller()
                try await Task.sleep(for: .milliseconds(10))
            }
            try checkCaller()
            // Publish even the provisional descriptor to the synchronous
            // close path before awaiting the lock-held recheck.
            transferred = true
            try descriptor.install(fd)
            location = try await query()
            try descriptor.checkOpen()
            try Task.checkCancellation()
            if location.migrationRequired == true {
                guard !restarted else { throw HelperExecutionError.timedOut }
                restarted = true
                location = try await upgrade(query: query, migrate: migrate)
                continue
            }
            if try !ownsRealState(location) { return nil }
        }
        if try !ownsRealState(location) { descriptor.release() }
        try Task.checkCancellation()
        try descriptor.checkOpen()
        return URL(fileURLWithPath: location.stateRoot, isDirectory: true).standardizedFileURL
    }
}

extension NativeOwnershipSession {
    private func upgrade(
        query: @Sendable () async throws -> NativeStateLocation,
        migrate: @Sendable () async throws -> Void
    ) async throws -> NativeStateLocation {
        descriptor.release()
        try Task.checkCancellation()
        try await migrate()
        try descriptor.checkOpen()
        let location = try await query()
        try descriptor.checkOpen()
        guard location.migrationRequired != true else { throw HelperExecutionError.timedOut }
        return location
    }
}

/// What App exit may do with a helper call.
enum HelperCallRight: Sendable {
    /// A read, scan, upgrade or probe. Exit withdraws it: the helper is asked to
    /// end, and work the state has accepted goes on without the App.
    case withdrawable
    /// A change the user asked for. Once started it runs to its end.
    case write
    /// Records what the user has already been shown. Exit still lets it start.
    case acknowledgement
}

/// Every finite helper process of one runner and its copies. A call counts
/// until its child is reaped, also when nobody waits for its result any more,
/// so App exit can keep the shared lock until the last one is gone. It never
/// forces a child to end: the finite helpers write shared state.
private final class HelperCallLedger: EmbeddedHelperProcess, @unchecked Sendable {
    private enum Phase { case open, draining, closed }

    private let base: any EmbeddedHelperProcess
    private let lock = NSLock()
    private var phase = Phase.open
    private var lastID: UInt64 = 0
    private var running: [UInt64: (@Sendable () -> Void)?] = [:]
    private var idleWaiters: [CheckedContinuation<Void, Never>] = []

    init(_ base: any EmbeddedHelperProcess) { self.base = base }

    var isDraining: Bool { lock.withLock { phase == .draining } }

    func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration)
        async throws -> HelperProcessOutput {
        try await run(executableURL: executableURL, arguments: arguments, environment: environment, timeout: timeout,
                      right: .withdrawable)
    }

    func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
             right: HelperCallRight) async throws -> HelperProcessOutput {
        let base = self.base
        return try await track(right) {
            try await base.run(executableURL: executableURL, arguments: arguments, environment: environment, timeout: timeout)
        }
    }

    func runLines(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
                  maximumLineBytes: Int, maximumLines: Int) async throws -> HelperProcessLinesOutput {
        let base = self.base
        return try await track(.withdrawable) {
            try await base.runLines(executableURL: executableURL, arguments: arguments, environment: environment,
                                    timeout: timeout, maximumLineBytes: maximumLineBytes, maximumLines: maximumLines)
        }
    }

    func runLines(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
                  maximumLineBytes: Int, maximumLines: Int,
                  onLine: @escaping @Sendable (Data) -> Void) async throws -> HelperProcessLinesOutput {
        let base = self.base
        return try await track(.withdrawable) {
            try await base.runLines(executableURL: executableURL, arguments: arguments, environment: environment,
                                    timeout: timeout, maximumLineBytes: maximumLineBytes, maximumLines: maximumLines,
                                    onLine: onLine)
        }
    }

    /// Refuses new calls and withdraws the running ones that allow it.
    func beginDraining() {
        let withdrawals: [@Sendable () -> Void] = lock.withLock {
            guard phase == .open else { return [] }
            phase = .draining
            return running.values.compactMap { $0 }
        }
        for withdraw in withdrawals { withdraw() }
    }

    /// Returns once no child of this runner is left.
    func waitUntilIdle() async {
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            let idle = lock.withLock {
                if !running.isEmpty { idleWaiters.append(continuation) }
                return running.isEmpty
            }
            if idle { continuation.resume() }
        }
    }

    /// The end of a drain. A runner that never drained is not affected.
    func close() { lock.withLock { if phase == .draining { phase = .closed } } }

    private func track<Output: Sendable>(_ right: HelperCallRight, _ body: @escaping @Sendable () async throws -> Output)
        async throws -> Output {
        let id = try admit(right)
        defer { settle(id) }
        // A cancelled caller has nothing left to withdraw.
        guard right == .withdrawable, !Task.isCancelled else { return try await body() }
        let call = Task { try await body() }
        allowWithdrawal(id) { call.cancel() }
        return try await withTaskCancellationHandler { try await call.value } onCancel: { call.cancel() }
    }

    private func admit(_ right: HelperCallRight) throws -> UInt64 {
        try lock.withLock {
            switch phase {
            case .open: break
            case .draining: guard right == .acknowledgement else { throw HelperExecutionError.cancelled }
            case .closed: throw HelperExecutionError.cancelled
            }
            lastID += 1
            running.updateValue(nil, forKey: lastID)
            return lastID
        }
    }

    private func allowWithdrawal(_ id: UInt64, _ withdraw: @escaping @Sendable () -> Void) {
        let late = lock.withLock {
            running.updateValue(withdraw, forKey: id)
            return phase != .open
        }
        // The drain began while this call was being started.
        if late { withdraw() }
    }

    private func settle(_ id: UInt64) {
        let waiters: [CheckedContinuation<Void, Never>] = lock.withLock {
            running.removeValue(forKey: id)
            guard running.isEmpty else { return [] }
            defer { idleWaiters = [] }
            return idleWaiters
        }
        for waiter in waiters { waiter.resume() }
    }
}

// The App's existing isolated launch selects HOME. An opt-in can only use
// that same physical temporary home and the uninstalled helper's dev root.
private struct IsolatedResidentReads: Sendable {
    let home: URL
    let session: ResidentHelperSession
    private let closed = OSAllocatedUnfairLock(initialState: false)

    init?(paired: Bool, runnerHome: String?, launchEnvironment: [String: String],
          session: ResidentHelperSession?) {
        guard paired, launchEnvironment["AGENTDECK_RESIDENT_READS"] == "1",
              let runnerHome, let testHome = launchEnvironment["AGENTDECK_TEST_HOME"],
              testHome.hasPrefix("/"), !testHome.utf8.contains(0),
              let path = try? NativeOwnershipSession.physicalPath(URL(fileURLWithPath: testHome)),
              let temporary = try? NativeOwnershipSession.physicalPath(URL(fileURLWithPath: "/tmp")),
              path.hasPrefix(temporary + "/"),
              Self.matches(runnerHome, physical: path), Self.matches(testHome, physical: path),
              let account = try? NativeOwnershipSession.systemAccountHome(),
              let accountPath = try? NativeOwnershipSession.physicalPath(account), path != accountPath,
              Self.ownsDirectory(path) else { return nil }
        home = URL(fileURLWithPath: path, isDirectory: true)
        self.session = session ?? ResidentHelperSession(launch: ResidentProcess.spawn)
    }

    // Accept the system /tmp spelling, but no other alias or relative path.
    private static func matches(_ spelling: String, physical: String) -> Bool {
        let path = spelling.hasSuffix("/") ? String(spelling.dropLast()) : spelling
        return path == physical || path.hasPrefix("/tmp/") && "/private" + path == physical
    }

    private static func ownsDirectory(_ path: String) -> Bool {
        var info = stat()
        return lstat(path, &info) == 0 && info.st_mode & S_IFMT == S_IFDIR && info.st_uid == getuid()
    }

    func seal() { closed.withLock { $0 = true } }

    func checkOpen() throws {
        if closed.withLock({ $0 }) { throw HelperExecutionError.cancelled }
    }

    func validateHome() throws {
        guard (try? NativeOwnershipSession.physicalPath(home)) == home.path, Self.ownsDirectory(home.path) else {
            throw ResidentHelperFailure.pairingChanged
        }
    }

    var root: URL { home.appendingPathComponent(".agentdeck-dev", isDirectory: true) }

    func validate(_ location: NativeStateLocation) throws {
        guard !location.installed, Self.matches(location.stateRoot, physical: root.path),
              (try? NativeOwnershipSession.physicalPath(root)) == root.path else {
            throw ResidentHelperFailure.pairingChanged
        }
    }
}

public struct EmbeddedHelperRunner: Sendable {
    public static let defaultRecentLimit = 6
	public static let minimumRecentLimit = 1
	public static let maximumRecentLimit = 20
	public static let defaultTimeout: Duration = .seconds(30)
	public static let quotaRefreshTimeout: Duration = .seconds(55)
	public static let indexRefreshTimeout: Duration = .seconds(120)
	/// An upgrade rewrites tables of a multi-gigabyte state. Stopping it early
	/// only rolls it back, and the next attempt starts over.
	public static let stateMigrationTimeout: Duration = .seconds(900)
	public static let maximumStreamLineBytes = 96 * 1024
	public static let maximumStreamLines = 2_048
	public static let maximumSnapshotBytes = 64 * 1024 * 1024

    private let appBundleURL: URL
    private let process: HelperCallLedger
    private let environment: [String: String]
    private let ownershipSession: NativeOwnershipSession
    private let residentReads: IsolatedResidentReads?
    private let residentNow: @Sendable () -> ContinuousClock.Instant
    private let timeout: Duration
	/// Shared by every copy of this runner: the bootstrap stream fills it and
	/// the Widget collector reads it.
	private let deliveredSessionScope = DeliveredSessionScopeBatches()
	private let pairedUsageHelper: Bool

    public init(
        appBundleURL: URL,
        process: any EmbeddedHelperProcess = FoundationEmbeddedHelperProcess(),
        environment: [String: String]? = nil,
        timeout: Duration = Self.defaultTimeout
    ) {
        var resolvedEnvironment = environment ?? Self.defaultEnvironment()
		// Helpers record into the App's measurement directory, never their own.
		if PerfTrace.isEnabled, let traceDirectory = ProcessInfo.processInfo.environment[PerfTrace.environmentKey] {
			resolvedEnvironment[PerfTrace.environmentKey] = traceDirectory
		}
        if resolvedEnvironment["HOME"] == nil {
            resolvedEnvironment["HOME"] = Self.defaultEnvironment()["HOME"]
        }
        let launchEnvironment = ProcessInfo.processInfo.environment
        let paired = Self.isPairedUsageHelper(
            appBundleURL: appBundleURL, process: process, runnerHome: resolvedEnvironment["HOME"],
            mainBundleURL: Bundle.main.bundleURL, bundleIdentifier: Bundle.main.bundleIdentifier,
            appGroupIdentifier: AppGroupSnapshotStore.appGroupIdentifier,
            testHome: launchEnvironment["AGENTDECK_TEST_HOME"])
        self.init(appBundleURL: appBundleURL, process: process, environment: resolvedEnvironment, timeout: timeout,
                  ownershipSession: NativeOwnershipSession(), pairedUsageHelper: paired,
                  residentReadEnvironment: launchEnvironment)
    }

	// The App build embeds the matching Go producer. A caller supplying
	// a different bundle or process has no such capability guarantee.
	static func isPairedUsageHelper(
		appBundleURL: URL, process: any EmbeddedHelperProcess, runnerHome: String?,
		mainBundleURL: URL, bundleIdentifier: String?, appGroupIdentifier: String, testHome: String?
	) -> Bool {
		guard appBundleURL == mainBundleURL, appBundleURL.pathExtension == "app",
			process is FoundationEmbeddedHelperProcess, let bundleIdentifier else { return false }
		switch bundleIdentifier {
		case "com.kitdine.agentdeck", "com.kitdine.agentdeck.debug", "com.kitdine.agentdeck.perf":
			return true
		default:
			// run-macos-acceptance-app.sh renames the Debug copy and retains
			// its App Group in Info.plist. DEBUG is set on the App, not here.
			guard let match = bundleIdentifier.wholeMatch(of: /com\.kitdine\.agentdeck\.acceptance\.([a-z0-9]+)/),
				appBundleURL.lastPathComponent == "AgentDeckAcceptance-\(match.1).app",
				appGroupIdentifier == "N2FZ2FNRTU.group.com.kitdine.agentdeck.debug",
				let runnerHome, runnerHome.hasPrefix("/"),
				let testHome,
				testHome.wholeMatch(of: #//private/tmp/agentdeck-menubar-acceptance\.[A-Za-z0-9]{6}/home/#) != nil
			else { return false }
			let expectedHome = URL(fileURLWithPath: testHome, isDirectory: true).standardizedFileURL.path
			return URL(fileURLWithPath: runnerHome, isDirectory: true).standardizedFileURL.path == expectedHome
		}
	}

    public init(
        bundle: Bundle = .main,
        process: any EmbeddedHelperProcess = FoundationEmbeddedHelperProcess(),
        timeout: Duration = Self.defaultTimeout
    ) {
        self.init(appBundleURL: bundle.bundleURL, process: process, timeout: timeout)
    }

    init(appBundleURL: URL, process: any EmbeddedHelperProcess,
         environment: [String: String], timeout: Duration = Self.defaultTimeout,
         ownershipSession: NativeOwnershipSession, pairedUsageHelper: Bool = false,
         residentReadEnvironment: [String: String] = [:],
         residentSession: ResidentHelperSession? = nil,
         residentNow: @escaping @Sendable () -> ContinuousClock.Instant = { ContinuousClock.now }) {
        self.pairedUsageHelper = pairedUsageHelper
        self.appBundleURL = appBundleURL
        self.process = HelperCallLedger(process)
        self.environment = environment
        self.timeout = timeout
        self.ownershipSession = ownershipSession
        self.residentNow = residentNow
        residentReads = IsolatedResidentReads(paired: pairedUsageHelper, runnerHome: environment["HOME"],
                                             launchEnvironment: residentReadEnvironment, session: residentSession)
    }

    /// The result belongs to this operation only; never infer it from HOME.
    public func resolveStateRoot() async throws -> URL {
        try await resolveStateRoot(allowStateMigration: true)
    }

    private func resolveStateRoot(allowStateMigration: Bool, endingAt deadline: ContinuousClock.Instant? = nil) async throws -> URL {
        try await ownershipSession.resolve(endingAt: deadline, query: { try await stateLocation(timeout: timeout) },
                                           migrate: {
                                               guard allowStateMigration else { throw HelperExecutionError.stateBusy }
                                               try await migrateState(timeout: Self.stateMigrationTimeout)
                                           })
    }

    private func stateLocation(timeout: Duration, executable: URL? = nil) async throws -> NativeStateLocation {
        let output = try await process.run(
            executableURL: executable ?? embeddedHelperURL(), arguments: ["desktop", "state-location", "--format", "json"],
            environment: environment, timeout: timeout)
        if output.exitStatus != 0, NativeStateBusy.isReported(in: output.stderr) { throw NativeStateBusy() }
        guard output.exitStatus == 0, !output.stdoutTruncated, !output.stderrTruncated else {
            throw HelperExecutionError.malformedOutput
        }
        return try NativeStateLocation.decode(output.stdout)
    }

    private func migrateState(timeout: Duration, executable: URL? = nil) async throws {
        let output = try await process.run(
            executableURL: executable ?? embeddedHelperURL(), arguments: ["--format", "json", "state", "migrate"],
            environment: environment, timeout: timeout)
        guard output.exitStatus == 0 else {
            throw NativeStateBusy.isReported(in: output.stderr) ? HelperExecutionError.stateBusy : .nonZeroExit(output.exitStatus)
        }
    }

    /// App exit has begun. No further resolution, read or change starts, and the
    /// running reads, scans and probes are withdrawn. The shared lock stays
    /// with the App until `closeOwnershipSession()`.
    @_spi(DesktopApp) public func beginDraining() {
        ownershipSession.beginDraining()
        residentReads?.seal()
        process.beginDraining()
    }

    /// Returns once every finite helper this runner started has been reaped,
    /// including one whose result was already delivered.
    @_spi(DesktopApp) public func finishHelperCalls() async {
        await process.waitUntilIdle()
    }

    /// The shutdown coordinator can await child reaping before closing ownership.
    public func stopResidentReads() async {
        guard let residentReads else { return }
        residentReads.seal()
        await residentReads.session.stop()
    }

    public func closeOwnershipSession() {
        process.close()
        ownershipSession.close()
        if let residentReads {
            residentReads.seal()
            Task { await residentReads.session.stop() }
        }
    }

	public func snapshot(
		recentLimit: Int = Self.defaultRecentLimit,
		progress: @escaping @Sendable (DesktopScanProgress) -> Void = { _ in }
	) async throws -> DesktopWireEnvelopeV1 {
        guard (Self.minimumRecentLimit ... Self.maximumRecentLimit).contains(recentLimit) else {
            throw HelperExecutionError.invalidRecentLimit(recentLimit)
        }
		if Task.isCancelled {
			throw HelperExecutionError.cancelled
		}

		let refreshID = UUID().uuidString.lowercased()
		let refreshStartedAt = Date()
		DesktopLogger.recordRefreshStart(id: refreshID, recentLimit: recentLimit)
		let executableURL: URL
		do {
			executableURL = try embeddedHelperURL()
		} catch {
			DesktopLogger.recordRefreshFailure(
				id: refreshID,
				durationMilliseconds: elapsedMilliseconds(since: refreshStartedAt),
				errorCode: DesktopLogPolicy.helperFailureEvent(.missingEmbeddedHelper)
			)
			throw error
		}
		let stateRoot = try await resolveStateRoot()
		let scanStarted = PerfTrace.begin()
		let round = DesktopUsageRoundCall.claim(paired: pairedUsageHelper)
		let terminal = try await scanIndexes(executableURL: executableURL, refreshID: refreshID, progress: progress, round: round)
		PerfTrace.end(.scanRequest, since: scanStarted)
		let drainStarted = PerfTrace.begin()
		try await waitForCompletedScanWorkerToReleaseLock(stateRoot: stateRoot)
		PerfTrace.end(.workerDrain, since: drainStarted)
		let requestStarted = PerfTrace.begin()
		let requestStartedAt = Date()
		let quotaRequestID = UUID().uuidString
		let output: HelperProcessLinesOutput
        do {
			output = try await runNamingQuotaRequest(quotaRequestID, command: "desktop.snapshot", arguments: helperArguments([
				"--format", "json",
				"desktop", "snapshot",
				"--wire-version", "1",
				"--recent-limit", String(recentLimit),
				"--stream",
			])) { arguments in
				try await process.runLines(
					executableURL: executableURL,
					arguments: arguments,
					environment: environment,
					timeout: timeout,
					maximumLineBytes: Self.maximumStreamLineBytes,
					maximumLines: Self.maximumStreamLines
				)
			}
        } catch is CancellationError {
			DesktopLogger.recordHelperRequestFailure(id: refreshID, stage: "snapshot_stream", error: .cancelled, durationMilliseconds: elapsedMilliseconds(since: requestStartedAt))
            throw HelperExecutionError.cancelled
        } catch let error as HelperExecutionError {
			DesktopLogger.recordHelperRequestFailure(id: refreshID, stage: "snapshot_stream", error: error, durationMilliseconds: elapsedMilliseconds(since: requestStartedAt))
            throw error
        } catch {
			DesktopLogger.recordHelperRequestFailure(id: refreshID, stage: "snapshot_stream", error: .launchFailed, durationMilliseconds: elapsedMilliseconds(since: requestStartedAt))
            throw HelperExecutionError.launchFailed
        }

        if Task.isCancelled {
            throw HelperExecutionError.cancelled
        }
		DesktopLogger.recordHelperRequest(
			id: refreshID,
			stage: "snapshot_stream",
			durationMilliseconds: elapsedMilliseconds(since: requestStartedAt),
			stdoutBytes: output.stdoutBytes,
			stderrBytes: output.stderr.count,
			chunks: output.stdoutLines.count,
			exitStatus: output.exitStatus,
			stdoutTruncated: output.stdoutLineTruncated,
			stderrTruncated: output.stderrTruncated,
			errorCode: desktopHelperErrorCode(stderr: output.stderr)
		)
		PerfTrace.end(.snapshotRequest, since: requestStarted)
		guard !output.stdoutLineTruncated, !output.stderrTruncated else {
			DesktopLogger.recordRefreshFailure(
				id: refreshID,
				durationMilliseconds: elapsedMilliseconds(since: refreshStartedAt),
				errorCode: DesktopLogPolicy.helperFailureEvent(.outputLimitExceeded)
			)
            throw HelperExecutionError.outputLimitExceeded
        }
        guard output.exitStatus == 0 else {
			DesktopLogger.recordRefreshFailure(
				id: refreshID,
				durationMilliseconds: elapsedMilliseconds(since: refreshStartedAt),
				errorCode: DesktopLogPolicy.helperFailureEvent(.nonZeroExit(output.exitStatus))
			)
            throw HelperExecutionError.nonZeroExit(output.exitStatus)
        }

		// The managed scan has finished. Decoding a separate snapshot cannot
		// change its count, even when that snapshot proves unusable.
		round?.settle(terminal)
		do {
			let decodeStarted = PerfTrace.begin()
			let payload = try decodeDesktopSnapshotStream(output.stdoutLines)
			let envelope = try decodeDesktopWireEnvelopeV1(payload).answering(quotaRequestID)
			PerfTrace.end(.snapshotDecode, since: decodeStarted)
			DesktopLogger.recordRefreshFinish(
				id: refreshID,
				durationMilliseconds: elapsedMilliseconds(since: refreshStartedAt),
				snapshotBytes: payload.count,
				chunks: output.stdoutLines.count,
				partial: envelope.partial
			)
			return envelope
        } catch let error as DesktopWireError {
			DesktopLogger.recordRefreshFailure(
				id: refreshID,
				durationMilliseconds: elapsedMilliseconds(since: refreshStartedAt),
				errorCode: "invalid_wire"
			)
            throw error
		} catch let error as HelperExecutionError {
			DesktopLogger.recordRefreshFailure(
				id: refreshID,
				durationMilliseconds: elapsedMilliseconds(since: refreshStartedAt),
				errorCode: DesktopLogPolicy.helperFailureEvent(error)
			)
			throw error
        } catch {
			DesktopLogger.recordRefreshFailure(
				id: refreshID,
				durationMilliseconds: elapsedMilliseconds(since: refreshStartedAt),
				errorCode: DesktopLogPolicy.helperFailureEvent(.malformedOutput)
			)
            throw HelperExecutionError.malformedOutput
		}
	}

	public func readServingSnapshot() async throws -> DesktopServingSnapshotV2 {
		let quotaRequestID = UUID().uuidString
		return try await readDesktop(.serving(recentLimit: Self.defaultRecentLimit, requestID: quotaRequestID), finite: { executable, remaining in
			// The helper verifies the cache identity before it prints the snapshot.
			let identityStarted = PerfTrace.begin()
			let output = try await runNamingQuotaRequest(quotaRequestID, command: "desktop.snapshot",
				arguments: helperArguments(["--format", "json", "desktop", "snapshot", "--wire-version", "2"])) { arguments in
				try await process.runLines(
					executableURL: executable,
					arguments: arguments,
					environment: environment, timeout: remaining(),
					maximumLineBytes: 8 * 1024 * 1024, maximumLines: 1
				)
			}
			guard output.exitStatus == 0, !output.stdoutLineTruncated, !output.stderrTruncated,
				output.stdoutLines.count == 1 else { throw HelperExecutionError.malformedOutput }
			PerfTrace.end(.restoreIdentity, since: identityStarted)
			return output.stdoutLines[0]
		}, decode: { data in
			let decodeStarted = PerfTrace.begin()
			let envelope = try JSONDecoder().decode(DesktopServingOutput.self, from: data)
			guard envelope.schemaVersion == 1, envelope.command == "desktop.serving" else {
				throw HelperExecutionError.malformedOutput
			}
			try envelope.data.validate()
			PerfTrace.end(.restoreDecode, since: decodeStarted)
			return envelope.data.answering(quotaRequestID)
		})
	}

	/// Reads one explicit session-scope selection from committed state. It never
	/// scans: the helper command opens state read-only. The answer must name
	/// exactly the requested selection; anything else is malformed.
	public func sessionScopeView(
		_ selection: DesktopSessionScopeSelectionV1,
		recentLimit: Int = Self.defaultRecentLimit
	) async throws -> DesktopSessionScopeViewV1 {
		try await sessionScopeView(selection, recentLimit: recentLimit, generationID: nil, asOf: nil)
	}

	/// The same read pinned to one committed generation and one instant: the
	/// Widget batch's form (WidgetSessionScopeBatch.swift).
	public func sessionScopeView(
		_ selection: DesktopSessionScopeSelectionV1,
		recentLimit: Int,
		generationID: String?,
		asOf: String?
	) async throws -> DesktopSessionScopeViewV1 {
		guard (Self.minimumRecentLimit ... Self.maximumRecentLimit).contains(recentLimit) else {
			throw HelperExecutionError.invalidRecentLimit(recentLimit)
		}
		let request = ResidentHelperScope(scope: selection.scope.rawValue, client: selection.client, period: selection.period,
			recentLimit: recentLimit, asOf: asOf, generationID: generationID)
		let arguments = Self.sessionScopeArguments(selection, recentLimit: recentLimit, generationID: generationID, asOf: asOf)
		let queue: ResidentHelperQueue = generationID == nil && asOf == nil ? .latest("session-scope") : .required
		return try await readDesktop(.sessionScope(request), queue: queue, finite: { executable, remaining in
			try await readFiniteSessionScope(arguments, executable: executable, timeout: remaining())
		}, decode: { data in
			guard let view = try? decodeDesktopSessionScopeEnvelopeV1(data), view.selection == selection else {
				throw HelperExecutionError.malformedOutput
			}
			return view
		})
	}

	/// Reads one scope for every client and period from committed state in one
	/// helper process (`desktop session-scope --batch`): the Widget batch's
	/// production form. The producer pins every view to the first one's
	/// generation; the collector still verifies each view.
	public func sessionScopeBatch(
		scope: DesktopSessionScopeV1,
		recentLimit: Int,
		asOf: String
	) async throws -> [DesktopSessionScopeViewV1] {
		guard (Self.minimumRecentLimit ... Self.maximumRecentLimit).contains(recentLimit) else {
			throw HelperExecutionError.invalidRecentLimit(recentLimit)
		}
		let request = ResidentHelperScope(scope: scope.rawValue, recentLimit: recentLimit, asOf: asOf)
		let arguments = Self.sessionScopeBatchArguments(scope: scope, recentLimit: recentLimit, asOf: asOf)
		return try await readDesktop(.sessionScopeBatch(request), finite: { executable, remaining in
			try await readFiniteSessionScope(arguments, executable: executable, timeout: remaining())
		}, decode: { data in
			guard let views = try? decodeDesktopSessionScopeBatchEnvelopeV1(data) else {
				throw HelperExecutionError.malformedOutput
			}
			return views
		})
	}

	private func readFiniteSessionScope(_ arguments: [String], executable: URL, timeout: Duration) async throws -> Data {
		let output = try await process.run(executableURL: executable, arguments: helperArguments(arguments),
			environment: environment, timeout: timeout)
		guard output.exitStatus == 0, !output.stdoutTruncated, !output.stderrTruncated else {
			throw HelperExecutionError.nonZeroExit(output.exitStatus)
		}
		return output.stdout
	}

	/// The budget is read for each helper process: one read can run a second
	/// one when the first rejects its arguments.
	private typealias FiniteRead = (URL, () throws -> Duration) async throws -> Data

	private func readDesktop<Value>(_ request: ResidentHelperRequest, queue: ResidentHelperQueue = .required,
		finite: FiniteRead, decode: (Data) throws -> Value) async throws -> Value {
		guard let residentReads else {
			try requireServingState(request, at: await resolveStateRoot())
			return try decode(await finite(embeddedHelperURL(), { timeout }))
		}

		do {
			let (executable, migrated) = try await isolatedStateRoot(residentReads)
			// An upgrade is startup work. Only queueing, reading and fallback
			// share the read deadline.
			let deadline = residentNow().advanced(by: min(timeout, .seconds(30)))
			let data = try await readIsolated(request, queue: queue, reads: residentReads, executable: executable,
				migrated: migrated, deadline: deadline, finite: finite)
			let value = try decode(data)
			_ = try remaining(before: deadline)
			return value
		} catch is CancellationError {
			throw HelperExecutionError.cancelled
		}
	}

	private func readIsolated(_ request: ResidentHelperRequest, queue: ResidentHelperQueue, reads: IsolatedResidentReads,
		executable: URL, migrated: Bool, deadline: ContinuousClock.Instant, finite: FiniteRead) async throws -> Data {
		let root = reads.root
		if migrated || !FileManager.default.fileExists(atPath: root.path) {
			if !migrated { await reads.session.discardPairing() }
			try requireServingState(request, at: root)
			return try await finite(executable, { try remaining(before: deadline) })
		}
		try requireServingState(request, at: root)

		let paths: ResidentHelperPaths
		do {
			let environment = environment.merging(["AGENTDECK_TEST_HOME": reads.home.path]) { _, isolated in isolated }
			paths = try ResidentHelperPaths(executable: executable, root: root, environment: environment)
			guard paths.executable.path == executable.path, paths.root.path == root.path, paths.environment["HOME"] == reads.home.path else {
				throw ResidentHelperFailure.pairingChanged
			}
		} catch {
			await reads.session.discardPairing()
			throw error
		}
		do {
			let reply = try await reads.session.read(request, queue: queue, deadline: deadline, paths: paths) {
				try await residentBuild(paths, timeout: $0)
			}
			_ = try remaining(before: deadline)
			switch reply {
			case .data(let data):
				try await recheckResidentPaths(paths, reads: reads)
				return data
			case .rejected(let rejection):
				if rejection.code == "deadline_exceeded" { throw HelperExecutionError.timedOut }
				throw rejection
			case .miss:
				break
			}
		} catch ResidentHelperFailure.incompatibleProtocol, ResidentHelperFailure.transport,
			ResidentHelperFailure.malformedFrame, ResidentHelperFailure.busy {
			// A full queue leaves its required waiter intact. The new request
			// still needs an answer, including when it is the latest view.
		} catch ResidentHelperFailure.stopped {
			throw HelperExecutionError.cancelled
		} catch ResidentHelperFailure.timedOut {
			throw HelperExecutionError.timedOut
		}

		let (fallbackExecutable, _) = try await isolatedStateRoot(reads, deadline: deadline)
		guard fallbackExecutable == executable else {
			await reads.session.discardPairing()
			throw ResidentHelperFailure.pairingChanged
		}
		try await recheckResidentPaths(paths, reads: reads)
		try requireServingState(request, at: root)
		let data = try await finite(paths.executable, { try remaining(before: deadline) })
		try await recheckResidentPaths(paths, reads: reads)
		return data
	}

	private func isolatedStateRoot(_ reads: IsolatedResidentReads, deadline: ContinuousClock.Instant? = nil)
		async throws -> (executable: URL, migrated: Bool) {
		do {
			try reads.checkOpen()
			let bundle = try NativeOwnershipSession.physicalPath(appBundleURL)
			let physical = try NativeOwnershipSession.physicalPath(embeddedHelperURL())
			guard physical == bundle + "/Contents/Helpers/agentdeck" else { throw ResidentHelperFailure.pairingChanged }
			let executable = URL(fileURLWithPath: physical)
			let migrated = OSAllocatedUnfairLock(initialState: false)
			// Serialize with bootstrap. Validate every location before allowing
			// the ownership session to migrate, including its post-upgrade query.
			_ = try await ownershipSession.resolve(query: {
				try reads.checkOpen()
				try reads.validateHome()
				let budget = try deadline.map { try remaining(before: $0) } ?? timeout
				let location = try await stateLocation(timeout: budget, executable: executable)
				try reads.validate(location)
				return location
			}, migrate: {
				// A fallback must never start a new upgrade or extend the read.
				guard deadline == nil else { throw ResidentHelperFailure.pairingChanged }
				await reads.session.discardPairing()
				try reads.checkOpen()
				try reads.validateHome()
				try await migrateState(timeout: Self.stateMigrationTimeout, executable: executable)
				migrated.withLock { $0 = true }
			})
			try reads.checkOpen()
			try reads.validateHome()
			if let deadline { _ = try remaining(before: deadline) }
			return (executable, migrated.withLock { $0 })
		} catch {
			if !(error is CancellationError), error as? HelperExecutionError != .cancelled,
				error as? HelperExecutionError != .timedOut {
				await reads.session.discardPairing()
			}
			throw error
		}
	}

	private func recheckResidentPaths(_ paths: ResidentHelperPaths, reads: IsolatedResidentReads) async throws {
		do { try paths.recheck() }
		catch {
			await reads.session.discardPairing()
			throw error
		}
	}

	private func remaining(before deadline: ContinuousClock.Instant) throws -> Duration {
		try Task.checkCancellation()
		try ownershipSession.checkOpen()
		try residentReads?.checkOpen()
		let time = residentNow().duration(to: deadline)
		guard time > .zero else { throw HelperExecutionError.timedOut }
		return time
	}

	private func requireServingState(_ request: ResidentHelperRequest, at root: URL) throws {
		guard case .serving = request else { return }
		// Keep the empty-root shortcut for both transports. Committed facts
		// without a serving cache still qualify for the finite in-memory read.
		let files = FileManager.default
		guard files.fileExists(atPath: root.appendingPathComponent("desktop-serving-snapshot.json").path)
			|| files.fileExists(atPath: root.appendingPathComponent("agentdeck.sqlite3").path)
		else { throw HelperExecutionError.nonZeroExit(1) }
	}

	private func residentBuild(_ paths: ResidentHelperPaths, timeout: Duration) async throws -> ResidentHelperBuild {
		struct Version: Decodable {
			let schemaVersion: Int
			let command: String
			let partial: Bool
			let error: DesktopWireOutputErrorV1?
			let data: ResidentHelperBuild

			enum CodingKeys: String, CodingKey {
				case schemaVersion = "schema_version"
				case command, partial, error, data
			}
		}
		let output = try await process.run(executableURL: paths.executable, arguments: ["--format", "json", "version"],
			environment: paths.environment, timeout: timeout)
		guard output.exitStatus == 0, !output.stdoutTruncated, !output.stderrTruncated,
			let version = try? JSONDecoder().decode(Version.self, from: output.stdout),
			version.schemaVersion == 1, version.command == "version", !version.partial, version.error == nil else {
			throw ResidentHelperFailure.incompatibleProtocol
		}
		return version.data
	}

	public static func sessionScopeBatchArguments(scope: DesktopSessionScopeV1, recentLimit: Int, asOf: String) -> [String] {
		[
			"--format", "json", "desktop", "session-scope", "--scope", scope.rawValue, "--batch",
			"--recent-limit", String(recentLimit), "--as-of", asOf,
		]
	}

	public static func sessionScopeArguments(
		_ selection: DesktopSessionScopeSelectionV1,
		recentLimit: Int,
		generationID: String? = nil,
		asOf: String? = nil
	) -> [String] {
		var arguments = [
			"--format", "json", "desktop", "session-scope",
			"--scope", selection.scope.rawValue, "--client", selection.client,
			"--period", selection.period, "--recent-limit", String(recentLimit),
		]
		if let generationID { arguments += ["--generation-id", generationID] }
		if let asOf { arguments += ["--as-of", asOf] }
		return arguments
	}

	/// Runs one short session-origin command (SessionOriginTransport.swift) and
	/// classifies how far it got. Only a missing helper proves that a write did
	/// not happen: `launchFailed` is also raised after the process started, and
	/// a timeout or an unreadable failure may follow a commit.
	func runSessionOriginCommand(_ arguments: [String], right: HelperCallRight = .withdrawable) async -> DesktopOriginHelperRun {
		let executableURL: URL
		do {
			executableURL = try embeddedHelperURL()
		} catch {
			return .notStarted
		}
		let output: HelperProcessOutput
		do {
			_ = try await resolveStateRoot()
			output = try await process.run(
				executableURL: executableURL,
				arguments: helperArguments(arguments),
				environment: environment,
				timeout: timeout,
				right: right
			)
		} catch {
			return .indeterminate
		}
		guard !output.stdoutTruncated, !output.stderrTruncated else { return .indeterminate }
		if output.exitStatus == 0 { return .succeeded(stdout: output.stdout) }
		guard let failure = SessionOriginDecoding.error(output.stderr) else { return .indeterminate }
		return .failed(code: failure.code, currentRevision: failure.currentRevision)
	}

	/// A matching, validated publication can settle at the terminal line. The
	/// helper may still be handing that publication's Widget batch over. A
	/// replay can name a publication that was never delivered on this stream.
	public func bootstrapServingSnapshot(
		progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void
	) async throws -> DesktopServingSnapshotV2? {
		_ = try await resolveStateRoot()
		if Task.isCancelled { throw HelperExecutionError.cancelled }
		let capture = DesktopBootstrapCapture()
		let round = DesktopUsageRoundCall.claim(paired: pairedUsageHelper)
		let settlement = DesktopBootstrapSettlement(round: round)
		let delivered = deliveredSessionScope
		let token = delivered.begin()
		let process = self.process
		let executableURL = try embeddedHelperURL()
		// Each publication's quota section is read again under this id.
		let quotaRequestID = UUID().uuidString
		let arguments = helperArguments(["--format", "ndjson", "desktop", "bootstrap"])
		let environment = self.environment
		let run = Task {
			defer { delivered.end(token) }
			do {
				let output = try await runNamingQuotaRequest(quotaRequestID, command: "desktop.bootstrap", arguments: arguments) { arguments in
					try await process.runLines(
						executableURL: executableURL,
						arguments: arguments,
						environment: environment,
						// This is a lifetime-bound background job, not the legacy 120s UI
						// request. Cancellation closes its owner connection at App exit.
						timeout: .seconds(24 * 60 * 60),
						maximumLineBytes: 8 * 1024 * 1024, maximumLines: 0,
						onLine: { line in
							guard !capture.isCancelled else { return }
							if line.count > 8 * 1024 * 1024 { round?.discard() }
							do {
								let probe = try JSONDecoder().decode(DesktopBootstrapProbe.self, from: line)
								guard probe.schemaVersion == 2, probe.command == "desktop.bootstrap" else {
									throw HelperExecutionError.malformedOutput
								}
								switch probe.type {
								case "publication":
									let event = try JSONDecoder().decode(DesktopBootstrapPublication.self, from: line)
									try event.data.validate()
									let prepared = event.data.answering(quotaRequestID)
									if capture.install(prepared) { publication(prepared) }
								case "progress":
									let event = try JSONDecoder().decode(DesktopBootstrapProgress.self, from: line)
									if capture.noteProgress(event.data) { progress(event.data) }
								case "terminal":
									let event = try JSONDecoder().decode(DesktopBootstrapTerminal.self, from: line)
									let observation = round == nil ? nil : DesktopUsageRoundTerminal.decode(line, bootstrap: true)
									if let verified = capture.finish(event.data, observation: observation) {
										delivered.expect(token, publication: verified.header.publicationID)
										settlement.resume(.success(.streamed(verified)), observation: capture.observation(exitStatus: 0, stderr: Data()))
									}
								case "session_scope_batch":
									capture.noteBatch()
									// After the terminal line: a batch that cannot be read is
									// only a missing delivery, never a failed round.
									if let event = try? JSONDecoder().decode(DesktopBootstrapSessionScopeBatch.self, from: line) {
										delivered.deliver(token, publication: event.data.publicationID,
											WidgetSessionScopeDelivery(asOf: event.data.asOf, views: event.data.views))
									} else {
										delivered.end(token)
									}
								default: throw HelperExecutionError.malformedOutput
								}
							} catch { capture.fail() }
						}
					)
				}
				if Task.isCancelled { throw HelperExecutionError.cancelled }
				let truncated = output.stdoutLineTruncated || output.stderrTruncated
				let observation = truncated ? nil : capture.observation(exitStatus: output.exitStatus, stderr: output.stderr)
				let terminal = truncated ? nil : capture.receivedTerminal
				if output.exitStatus != 0 {
					let error: HelperExecutionError = terminal?.wasCancelled == true ? .cancelled : .nonZeroExit(output.exitStatus)
					settlement.resume(.failure(error), observation: observation)
				} else if let terminal, terminal.domainsCompleted {
					settlement.resume(.success(.terminal(terminal)), observation: observation)
				} else {
					settlement.resume(.failure(HelperExecutionError.malformedOutput), observation: observation)
				}
			} catch {
				settlement.resume(.failure(error))
			}
		}
		let completion: DesktopBootstrapCompletion
		do {
			completion = try await withTaskCancellationHandler {
				try await withCheckedThrowingContinuation { settlement.install($0) }
			} onCancel: {
				capture.cancel()
				run.cancel()
			}
		} catch {
			if Task.isCancelled {
				await run.value
				throw HelperExecutionError.cancelled
			}
			throw error
		}
		if Task.isCancelled {
			await run.value
			throw HelperExecutionError.cancelled
		}

		switch completion {
		case let .streamed(snapshot):
			return snapshot
		case let .terminal(terminal):
			switch terminal.finalPublication?.state {
			case "succeeded":
				guard let id = terminal.publicationID else { throw HelperExecutionError.malformedOutput }
				// A durable receipt proves what happened then. Verify what is
				// readable now, including after a CLI obligation was rerun.
				let snapshot = try await readServingSnapshot()
				if Task.isCancelled { throw HelperExecutionError.cancelled }
				guard snapshot.header.publicationID == id else { throw DesktopBootstrapPublicationFailure() }
				return snapshot
			case "failed":
				throw DesktopBootstrapPublicationFailure()
			case "not_attempted":
				throw HelperExecutionError.cancelled
			default:
				// Compatible older workers and receipts can omit the outcome.
				// An unrecognized outcome likewise supplies no publication proof.
				return nil
			}
		}
	}

	private func scanIndexes(
		executableURL: URL,
		refreshID: String,
		progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		round: DesktopUsageRoundCall?
	) async throws -> DesktopUsageRoundTerminal? {
		let stage = "global_scan_stream"
		let startedAt = Date()
		do {
			let output = try await process.runLines(
				executableURL: executableURL,
				arguments: helperArguments(["--format", "ndjson", "scan"]),
				environment: environment,
				timeout: Self.indexRefreshTimeout,
				maximumLineBytes: Self.maximumStreamLineBytes,
				maximumLines: Self.maximumStreamLines,
				onLine: { line in
					if let value = try? decodeDesktopScanProgress(line) {
						progress(value)
					}
				}
			)
			DesktopLogger.recordHelperRequest(
				id: refreshID,
				stage: stage,
				durationMilliseconds: elapsedMilliseconds(since: startedAt),
				stdoutBytes: output.stdoutBytes,
				stderrBytes: output.stderr.count,
				chunks: output.stdoutLines.count,
				exitStatus: output.exitStatus,
				stdoutTruncated: output.stdoutLineTruncated,
				stderrTruncated: output.stderrTruncated,
				errorCode: desktopHelperErrorCode(stderr: output.stderr)
			)
			guard !output.stdoutLineTruncated, !output.stderrTruncated else {
				throw HelperExecutionError.outputLimitExceeded
			}
			let observation = round == nil ? nil : usageRoundScanTerminal(output)
			guard output.exitStatus == 0 else {
				round?.settle(observation)
				// Only counts enter the trace; raw helper output stays private.
				PerfTrace.mark(.helperExit, PerfCount("exit_status", Int64(output.exitStatus)),
					PerfCount("stdout_bytes", Int64(output.stdoutBytes)), PerfCount("stderr_bytes", Int64(output.stderr.count)))
				throw HelperExecutionError.nonZeroExit(output.exitStatus)
			}
			do {
				_ = try decodeDesktopScanEventStream(output.stdoutLines)
			} catch {
				// A valid partial result is still a failure for the snapshot.
				round?.settle(observation)
				throw error
			}
			if Task.isCancelled {
				throw HelperExecutionError.cancelled
			}
			return observation
		} catch is CancellationError {
			throw HelperExecutionError.cancelled
		} catch let error as HelperExecutionError where error == .cancelled {
			throw error
		} catch let error as HelperExecutionError {
			DesktopLogger.recordHelperRequestFailure(
				id: refreshID,
				stage: stage,
				error: error,
				durationMilliseconds: elapsedMilliseconds(since: startedAt)
			)
			throw error
		} catch {
			DesktopLogger.recordHelperRequestFailure(id: refreshID, stage: stage, error: .malformedOutput, durationMilliseconds: elapsedMilliseconds(since: startedAt))
			throw HelperExecutionError.malformedOutput
		}
	}

	/// `scan` returns its terminal result before the detached worker's listener
	/// reaches its idle shutdown check. That worker still owns scan.lock for a
	/// short grace period; taking the health snapshot immediately would report
	/// this refresh's own completed scan as an external conflict. Wait only for
	/// that bounded handoff. A genuinely continuing scan remains visible after
	/// the grace period and is still reported by doctor.
	private func waitForCompletedScanWorkerToReleaseLock(stateRoot: URL) async throws {
		let lockPath = stateRoot
			.appendingPathComponent("scan.lock", isDirectory: false).path
		let clock = ContinuousClock()
		let deadline = clock.now.advanced(by: .seconds(2))
		while FileManager.default.fileExists(atPath: lockPath), clock.now < deadline {
			if Task.isCancelled { throw HelperExecutionError.cancelled }
			try await Task.sleep(for: .milliseconds(25))
		}
	}

	public func embeddedHelperURL() throws -> URL {
        let candidate = appBundleURL
            .appendingPathComponent("Contents", isDirectory: true)
            .appendingPathComponent("Helpers", isDirectory: true)
            .appendingPathComponent("agentdeck", isDirectory: false)
        guard FileManager.default.isExecutableFile(atPath: candidate.path) else {
            throw HelperExecutionError.missingEmbeddedHelper
        }
        return candidate
    }

	public func switchProvider(_ target: ProviderSwitchTarget) async -> ProviderSwitchTransportOutcome {
		let executableURL: URL
		do {
			executableURL = try embeddedHelperURL()
		} catch {
			return .opaque
		}
		var arguments = [
			"--quiet", "--format", "json",
			"provider", "use", target.provider,
			"--client", target.client,
		]
		if let credential = target.credential {
			arguments.append(contentsOf: ["--credential", credential])
		}
		if target.viaWrapper {
			arguments.append("--via")
		}
		arguments.append("--no-shell-setup")

		do {
			let output = try await process.run(
				executableURL: executableURL,
				arguments: helperArguments(arguments),
				environment: environment,
				timeout: timeout,
				right: .write
			)
			guard !output.stdoutTruncated, !output.stderrTruncated else {
				return .opaque
			}
			return classifyProviderUseOutput(output)
		} catch let error as HelperExecutionError where error == .timedOut {
			return .indeterminate
		} catch {
			return .opaque
		}
	}

	private func helperArguments(_ arguments: [String]) -> [String] {
		arguments
	}

    private static func defaultEnvironment() -> [String: String] {
        var environment = [
            "HOME": FileManager.default.homeDirectoryForCurrentUser.path,
            "LANG": "en_US_POSIX",
            "LC_ALL": "en_US_POSIX",
			// App-launched helpers do not inherit an interactive shell PATH.
			// Keep the search path fixed to supported, trusted installation
			// roots so quota probes can resolve Homebrew-installed codex/claude
			// without admitting arbitrary user-writable directories.
			"PATH": "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin",
        ]
		if let temporaryDirectory = ProcessInfo.processInfo.environment["TMPDIR"], !temporaryDirectory.isEmpty {
			environment["TMPDIR"] = temporaryDirectory
		}
		return environment
    }
}

private struct DesktopSnapshotChunkEnvelopeV1: Decodable {
	let schemaVersion: Int
	let command: String
	let data: DesktopSnapshotChunkV1
	let warnings: [String]
	let partial: Bool

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case command, data, warnings, partial
	}
}

private struct DesktopSnapshotChunkV1: Decodable {
	let index: Int
	let count: Int
	let totalBytes: Int
	let sha256: String
	let payload: String

	enum CodingKeys: String, CodingKey {
		case index, count
		case totalBytes = "total_bytes"
		case sha256, payload
	}
}

private struct DesktopSnapshotCommandProbe: Decodable {
	let command: String
}

private struct DesktopHelperErrorProbe: Decodable {
	let command: String?
	let error: DesktopHelperErrorCode?
}

private struct DesktopHelperErrorCode: Decodable {
	let code: String
}

private struct DesktopIndexRefreshEnvelope: Decodable {
	let schemaVersion: Int
	let command: String
	let data: DesktopIndexRefreshResult
	let error: DesktopWireOutputErrorV1?

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case command, data, error
	}
}

struct DesktopIndexRefreshResult: Decodable, Equatable, Sendable {
	let usage: DesktopIndexDomainResult
	let sessions: DesktopIndexDomainResult
}

struct DesktopIndexDomainResult: Decodable, Equatable, Sendable {
	let success: Bool
	let durationMilliseconds: Int64
	let errorCode: String?

	enum CodingKeys: String, CodingKey {
		case success
		case durationMilliseconds = "duration_ms"
		case errorCode = "error_code"
	}
}

func decodeDesktopIndexRefreshResult(_ data: Data) throws -> DesktopIndexRefreshResult {
	let envelope = try JSONDecoder().decode(DesktopIndexRefreshEnvelope.self, from: data)
	guard envelope.schemaVersion == DesktopWireEnvelopeV1.schemaVersion,
		envelope.command == "desktop.refresh-indexes",
		envelope.error == nil
	else {
		throw HelperExecutionError.malformedOutput
	}
	return envelope.data
}

private struct DesktopScanEventProbe: Decodable {
	let schemaVersion: Int
	let command: String
	let type: String
	let scope: String
	let partial: Bool

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case command, type, scope, partial
	}
}

private struct DesktopScanProgressEnvelope: Decodable {
	let schemaVersion: Int
	let command: String
	let type: String
	let scope: String
	let data: DesktopScanProgress

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case command, type, scope, data
	}
}

private struct DesktopScanResultEnvelope: Decodable {
	struct DataValue: Decodable {
		struct Domain: Decodable { let state: String }
		let scope: String
		let usage: Domain
		let session: Domain
	}

	let schemaVersion: Int
	let command: String
	let type: String
	let scope: String
	let data: DataValue
	let partial: Bool

	enum CodingKeys: String, CodingKey {
		case schemaVersion = "schema_version"
		case command, type, scope, data, partial
	}
}

func decodeDesktopScanProgress(_ line: Data) throws -> DesktopScanProgress {
	let envelope = try JSONDecoder().decode(DesktopScanProgressEnvelope.self, from: line)
	guard envelope.schemaVersion == DesktopWireEnvelopeV1.schemaVersion,
		envelope.command == "scan",
		envelope.type == "progress",
		envelope.scope == "both"
	else {
		throw HelperExecutionError.malformedOutput
	}
	return envelope.data
}

@discardableResult
func decodeDesktopScanEventStream(_ lines: [Data]) throws -> [DesktopScanProgress] {
	do {
		return try decodeDesktopScanEventStreamUnchecked(lines)
	} catch let error as HelperExecutionError {
		throw error
	} catch {
		throw HelperExecutionError.malformedOutput
	}
}

private func usageRoundScanTerminal(_ output: HelperProcessLinesOutput) -> DesktopUsageRoundTerminal? {
	let lines = output.stdoutLines
	guard lines.count <= EmbeddedHelperRunner.maximumStreamLines,
		lines.allSatisfy({ $0.count <= EmbeddedHelperRunner.maximumStreamLineBytes }),
		let last = lines.last, let terminal = DesktopUsageRoundTerminal.decode(last, bootstrap: false),
		terminal.matchesExit(output.exitStatus, stderr: output.stderr),
		let progress = try? decodeDesktopScanEventStreamUnchecked(lines, observing: true),
		progress.last?.usage.state == "completed",
		progress.last?.session.state == (terminal.sessionFailure == nil ? "completed" : "failed")
	else { return nil }
	return terminal
}

private func decodeDesktopScanEventStreamUnchecked(_ lines: [Data], observing: Bool = false) throws -> [DesktopScanProgress] {
	guard !lines.isEmpty else {
		throw HelperExecutionError.malformedOutput
	}
	var progress = [DesktopScanProgress]()
	var lastSequence: UInt64?
	var resultCount = 0
	for (index, line) in lines.enumerated() {
		let probe = try JSONDecoder().decode(DesktopScanEventProbe.self, from: line)
		guard probe.schemaVersion == DesktopWireEnvelopeV1.schemaVersion,
			probe.command == "scan",
			probe.scope == "both"
		else {
			throw HelperExecutionError.malformedOutput
		}
		switch probe.type {
		case "progress":
			guard resultCount == 0, !observing || (!probe.partial && progress.last?.stage != .completed) else {
				throw HelperExecutionError.malformedOutput
			}
			let value = try decodeDesktopScanProgress(line)
			if let lastSequence, value.sequence <= lastSequence {
				throw HelperExecutionError.malformedOutput
			}
			lastSequence = value.sequence
			progress.append(value)
		case "result":
			let result = try JSONDecoder().decode(DesktopScanResultEnvelope.self, from: line)
			guard index == lines.count - 1,
				(observing || !probe.partial),
				result.schemaVersion == DesktopWireEnvelopeV1.schemaVersion,
				result.command == "scan",
				result.type == "result",
				result.scope == "both",
				result.data.scope == "both",
				result.data.usage.state == "completed",
				(result.data.session.state == "completed" || (observing && result.data.session.state == "failed"))
			else {
				throw HelperExecutionError.malformedOutput
			}
			resultCount += 1
		default:
			throw HelperExecutionError.malformedOutput
		}
	}
	guard resultCount == 1, progress.last?.stage == .completed else {
		throw HelperExecutionError.malformedOutput
	}
	return progress
}

func desktopHelperErrorCode(stderr: Data) -> String? {
	guard !stderr.isEmpty,
		let code = try? JSONDecoder().decode(DesktopHelperErrorProbe.self, from: stderr).error?.code,
		(1 ... 64).contains(code.utf8.count),
		code.utf8.allSatisfy({ byte in
			(byte >= 0x61 && byte <= 0x7A) || (byte >= 0x30 && byte <= 0x39) || byte == 0x5F
		})
	else {
		return nil
	}
	return code
}

/// Runs one desktop command under `requestID`. A helper from before
/// `--request-id` rejects the whole command while parsing its arguments; only
/// that rejection runs the command once more, as that helper knows it. The
/// caller still checks the reply against `requestID`, so the older reply keeps
/// its other domains and has its quota withheld.
private func runNamingQuotaRequest(
	_ requestID: String,
	command: String,
	arguments: [String],
	run: ([String]) async throws -> HelperProcessLinesOutput
) async throws -> HelperProcessLinesOutput {
	let output = try await run(arguments + ["--request-id", requestID])
	guard rejectedArguments(output, command: command) else { return output }
	if Task.isCancelled { throw HelperExecutionError.cancelled }
	return try await run(arguments)
}

/// Whether the helper refused this command's arguments before doing anything:
/// the input-error exit status, the structured error naming this command, and
/// not one byte of output. The code covers every input error, but the other
/// arguments are fixed ones that older helpers accept. The message is prose
/// and is not consulted.
private func rejectedArguments(_ output: HelperProcessLinesOutput, command: String) -> Bool {
	output.exitStatus == 2 && output.stdoutBytes == 0 && output.stdoutLines.isEmpty
		&& !output.stdoutLineTruncated && !output.stderrTruncated
		&& desktopHelperErrorCode(stderr: output.stderr) == "invalid_argument"
		&& (try? JSONDecoder().decode(DesktopHelperErrorProbe.self, from: output.stderr))?.command == command
}

func decodeDesktopSnapshotStream(_ lines: [Data]) throws -> Data {
	guard !lines.isEmpty else {
		throw HelperExecutionError.malformedOutput
	}
	if lines.count == 1,
		let probe = try? JSONDecoder().decode(DesktopSnapshotCommandProbe.self, from: lines[0]),
		probe.command == DesktopWireEnvelopeV1.command
	{
		return lines[0]
	}

	var rebuilt = Data()
	var expectedCount: Int?
	var expectedBytes: Int?
	var expectedDigest: String?
	for (expectedIndex, line) in lines.enumerated() {
		let frame = try JSONDecoder().decode(DesktopSnapshotChunkEnvelopeV1.self, from: line)
		guard frame.schemaVersion == DesktopWireEnvelopeV1.schemaVersion,
			frame.command == "desktop.snapshot.chunk",
			frame.warnings.isEmpty,
			!frame.partial,
			frame.data.index == expectedIndex,
			frame.data.count == lines.count,
			frame.data.count > 0,
			frame.data.totalBytes >= 0,
			frame.data.totalBytes <= EmbeddedHelperRunner.maximumSnapshotBytes,
			let chunk = Data(base64Encoded: frame.data.payload)
		else {
			throw HelperExecutionError.malformedOutput
		}
		if let expectedCount {
			guard expectedCount == frame.data.count,
				expectedBytes == frame.data.totalBytes,
				expectedDigest == frame.data.sha256
			else {
				throw HelperExecutionError.malformedOutput
			}
		} else {
			expectedCount = frame.data.count
			expectedBytes = frame.data.totalBytes
			expectedDigest = frame.data.sha256
		}
		rebuilt.append(chunk)
		guard rebuilt.count <= EmbeddedHelperRunner.maximumSnapshotBytes else {
			throw HelperExecutionError.outputLimitExceeded
		}
	}
	guard expectedCount == lines.count,
		expectedBytes == rebuilt.count,
		let expectedDigest,
		SHA256.hash(data: rebuilt).hexString == expectedDigest
	else {
		throw HelperExecutionError.malformedOutput
	}
	return rebuilt
}

private func elapsedMilliseconds(since start: Date) -> Int64 {
	Int64(max(0, Date().timeIntervalSince(start) * 1_000).rounded())
}

private extension Digest {
	var hexString: String {
		map { String(format: "%02x", $0) }.joined()
	}
}

@MainActor
public final class DesktopHost {
    private let runner: EmbeddedHelperRunner

    public init(runner: EmbeddedHelperRunner = EmbeddedHelperRunner()) {
        self.runner = runner
    }

	public func refresh(recentLimit: Int = EmbeddedHelperRunner.defaultRecentLimit) async throws -> DesktopWireEnvelopeV1 {
		try await refresh(recentLimit: recentLimit, progress: { _ in })
	}

	public func refresh(
		recentLimit: Int,
		progress: @escaping @Sendable (DesktopScanProgress) -> Void
	) async throws -> DesktopWireEnvelopeV1 {
		do {
			let envelope = try await runner.snapshot(recentLimit: recentLimit, progress: progress)
            DesktopLogger.recordSnapshot(envelope)
            return envelope
        } catch let error as HelperExecutionError {
            DesktopLogger.recordHelperFailure(error)
            throw error
        }
	}
}

private struct DesktopServingOutput: Decodable {
	let schemaVersion: Int
	let command: String
	let data: DesktopServingSnapshotV2
	enum CodingKeys: String, CodingKey { case schemaVersion = "schema_version", command, data }
}

private struct DesktopBootstrapProbe: Decodable {
	let schemaVersion: Int
	let command: String
	let type: String
	enum CodingKeys: String, CodingKey { case schemaVersion = "schema_version", command, type }
}
private struct DesktopBootstrapPublication: Decodable { let data: DesktopServingSnapshotV2 }
private struct DesktopBootstrapProgress: Decodable { let data: DesktopScanProgress }
private struct DesktopBootstrapTerminal: Decodable {
	struct Part: Decodable, Sendable {
		let state: String
		let errorCode: String?
		enum CodingKeys: String, CodingKey { case state, errorCode = "error_code" }
	}
	struct FinalPublication: Decodable, Sendable {
		let state: String
		let publicationID: String?
		enum CodingKeys: String, CodingKey { case state, publicationID = "publication_id" }
	}
	struct Result: Decodable, Sendable {
		let usage: Part
		let session: Part
		let finalPublication: FinalPublication?
		enum CodingKeys: String, CodingKey { case usage, session, finalPublication = "final_publication" }

		var domainsCompleted: Bool { usage.state == "completed" && session.state == "completed" }
		var wasCancelled: Bool {
			let incomplete = [usage, session].filter { $0.state != "completed" }
			return !incomplete.isEmpty && incomplete.allSatisfy { $0.state == "failed" && $0.errorCode == "cancelled" }
		}
		var publicationID: String? {
			guard finalPublication?.state == "succeeded", let id = finalPublication?.publicationID, !id.isEmpty else { return nil }
			return id
		}
	}
	let data: Result
}

private enum DesktopBootstrapCompletion: Sendable {
	case streamed(DesktopServingSnapshotV2)
	case terminal(DesktopBootstrapTerminal.Result)
}

private struct DesktopBootstrapPublicationFailure: Error {}

private struct DesktopBootstrapSessionScopeBatch: Decodable {
	struct Batch: Decodable {
		let publicationID: String
		let asOf: String
		let views: [DesktopSessionScopeViewV1]
		enum CodingKeys: String, CodingKey { case publicationID = "publication_id", asOf = "as_of", views }
	}
	let data: Batch
}

/// The bootstrap call's result, settled once: at a completed terminal line, or
/// when the helper has exited.
private final class DesktopBootstrapSettlement: @unchecked Sendable {
	private let lock = NSLock()
	private let round: DesktopUsageRoundCall?
	init(round: DesktopUsageRoundCall?) { self.round = round }
	private var continuation: CheckedContinuation<DesktopBootstrapCompletion, Error>?
	private var result: Result<DesktopBootstrapCompletion, Error>?
	private var settled = false

	func install(_ continuation: CheckedContinuation<DesktopBootstrapCompletion, Error>) {
		lock.lock()
		if let result {
			lock.unlock()
			continuation.resume(with: result)
			return
		}
		self.continuation = continuation
		lock.unlock()
	}

	func resume(_ result: Result<DesktopBootstrapCompletion, Error>, observation: DesktopUsageRoundTerminal? = nil) {
		lock.lock()
		guard !settled else { lock.unlock(); return }
		settled = true
		round?.settle(observation)
		let continuation = self.continuation
		self.continuation = nil
		if continuation == nil { self.result = result }
		lock.unlock()
		continuation?.resume(with: result)
	}
}

/// The Widget batch a bootstrap stream hands over after its terminal line.
/// A reader asking for the stream's last publication waits for it, bounded by
/// the helper's exit and by `patience`; any other publication has none.
final class DeliveredSessionScopeBatches: @unchecked Sendable {
	static let patience: Duration = .seconds(10)

	private enum State {
		case idle
		case awaiting(publication: String)
		case delivered(publication: String, WidgetSessionScopeDelivery)
	}

	private let lock = NSLock()
	private var token = 0
	private var state = State.idle
	private var nextWaiter = 0
	private var waiters: [Int: CheckedContinuation<WidgetSessionScopeDelivery?, Never>] = [:]

	/// A new stream: whatever an earlier one promised or delivered is gone.
	func begin() -> Int {
		lock.lock()
		token += 1
		let current = token
		let abandoned = settle(.idle)
		lock.unlock()
		abandoned.forEach { $0.resume(returning: nil) }
		return current
	}

	func expect(_ token: Int, publication: String) {
		lock.lock()
		guard token == self.token, case .idle = state else { lock.unlock(); return }
		state = .awaiting(publication: publication)
		lock.unlock()
	}

	func deliver(_ token: Int, publication: String, _ delivery: WidgetSessionScopeDelivery) {
		lock.lock()
		guard token == self.token, case let .awaiting(expected) = state, expected == publication else {
			lock.unlock()
			return
		}
		let waiting = settle(.delivered(publication: publication, delivery))
		lock.unlock()
		waiting.forEach { $0.resume(returning: delivery) }
	}

	/// The stream's helper is gone: a batch not delivered by now never will be.
	func end(_ token: Int) {
		lock.lock()
		guard token == self.token, case .awaiting = state else { lock.unlock(); return }
		let abandoned = settle(.idle)
		lock.unlock()
		abandoned.forEach { $0.resume(returning: nil) }
	}

	func delivery(for publication: String, patience: Duration = DeliveredSessionScopeBatches.patience) async -> WidgetSessionScopeDelivery? {
		await withCheckedContinuation { continuation in
			lock.lock()
			switch state {
			case let .delivered(delivered, delivery) where delivered == publication:
				lock.unlock()
				continuation.resume(returning: delivery)
			case let .awaiting(expected) where expected == publication:
				nextWaiter += 1
				let id = nextWaiter
				waiters[id] = continuation
				lock.unlock()
				Task { [weak self] in
					try? await Task.sleep(for: patience)
					self?.expire(id)
				}
			default:
				lock.unlock()
				continuation.resume(returning: nil)
			}
		}
	}

	private func expire(_ id: Int) {
		lock.lock()
		let waiter = waiters.removeValue(forKey: id)
		lock.unlock()
		waiter?.resume(returning: nil)
	}

	/// Call with the lock held.
	private func settle(_ next: State) -> [CheckedContinuation<WidgetSessionScopeDelivery?, Never>] {
		state = next
		let waiting = Array(waiters.values)
		waiters.removeAll()
		return waiting
	}
}

private final class DesktopBootstrapCapture: @unchecked Sendable {
	private let lock = NSLock()
	private var value: DesktopServingSnapshotV2?
	private var terminal: DesktopBootstrapTerminal.Result?
	private var failed = false
	private var cancelled = false
	private var pending: DesktopUsageRoundTerminal?
	private var lastProgress: DesktopScanProgress?
	private var invalidObservation = false

	func install(_ value: DesktopServingSnapshotV2) -> Bool {
		lock.withLock {
			guard acceptsStreamEvent() else { return false }
			self.value = value
			return true
		}
	}

	func noteProgress(_ progress: DesktopScanProgress) -> Bool {
		lock.withLock {
			guard acceptsStreamEvent() else { return false }
			if lastProgress?.stage == .completed || lastProgress.map({ $0.sequence >= progress.sequence }) == true {
				invalidObservation = true
				return false
			}
			lastProgress = progress
			return true
		}
	}

	func finish(_ terminal: DesktopBootstrapTerminal.Result, observation: DesktopUsageRoundTerminal?) -> DesktopServingSnapshotV2? {
		lock.withLock {
			guard acceptsStreamEvent() else { return nil }
			self.terminal = terminal
			pending = observation
			guard terminal.domainsCompleted, let id = terminal.publicationID, value?.header.publicationID == id else { return nil }
			return value
		}
	}

	// Called with the lock held. Nothing after the first terminal can change
	// the publication or scan progress for that round.
	private func acceptsStreamEvent() -> Bool {
		guard !failed, !cancelled else { return false }
		guard terminal == nil else {
			invalidObservation = true
			return false
		}
		return true
	}

	func noteBatch() {
		lock.withLock {
			if terminal?.domainsCompleted != true { invalidObservation = true }
		}
	}

	func observation(exitStatus: Int32, stderr: Data) -> DesktopUsageRoundTerminal? {
		lock.withLock {
			guard !failed, !cancelled, !invalidObservation, let pending, pending.matchesExit(exitStatus, stderr: stderr) else { return nil }
			if let progress = lastProgress {
				guard progress.stage == .completed, progress.usage.state == "completed",
					progress.session.state == (pending.sessionFailure == nil ? "completed" : "failed")
				else { return nil }
			}
			return pending
		}
	}

	func fail() { lock.withLock { failed = true } }
	func cancel() { lock.withLock { cancelled = true } }
	var isCancelled: Bool { lock.withLock { cancelled } }
	var receivedTerminal: DesktopBootstrapTerminal.Result? {
		lock.withLock { failed || cancelled ? nil : terminal }
	}
}

@MainActor
public protocol DesktopSnapshotBootstrapping {
	func readServingSnapshot() async throws -> DesktopServingSnapshotV2
	/// Returns the verified final publication, or nil when the completed
	/// round provides no recognized final publication outcome.
	func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2?
}

extension DesktopHost: DesktopSnapshotBootstrapping {
	public func readServingSnapshot() async throws -> DesktopServingSnapshotV2 { try await runner.readServingSnapshot() }
	public func bootstrapServingSnapshot(progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void) async throws -> DesktopServingSnapshotV2? {
		try await runner.bootstrapServingSnapshot(progress: progress, publication: publication)
	}
}

public struct ProviderSwitchTarget: Equatable, Sendable, Identifiable {
	public var id: String {
		[client, provider, credential ?? "", viaWrapper ? "via" : "direct"].joined(separator: "\u{0}")
	}
	public let client: String
	public let provider: String
	public let credential: String?
	public let viaWrapper: Bool

	public init(client: String, provider: String, credential: String?, viaWrapper: Bool) {
		self.client = client
		self.provider = provider
		self.credential = credential
		self.viaWrapper = viaWrapper
	}

	public init(_ option: DesktopProviderSwitchOptionV1) {
		self.init(client: option.client, provider: option.provider, credential: option.credential, viaWrapper: option.viaWrapper)
	}
}

public enum ProviderSwitchTransportOutcome: Equatable, Sendable {
	case succeeded
	case failed(code: String)
	case indeterminate
	case opaque
}

public protocol ProviderSwitching: Sendable {
	func switchProvider(_ target: ProviderSwitchTarget) async -> ProviderSwitchTransportOutcome
}

extension EmbeddedHelperRunner: ProviderSwitching {}

private func classifyProviderUseOutput(_ output: HelperProcessOutput) -> ProviderSwitchTransportOutcome {
	let stdoutEmpty = output.stdout.isEmpty
	let stderrEmpty = output.stderr.isEmpty
	let stdoutEnvelope = stdoutEmpty ? nil : try? decodeProviderUseEnvelopeV1(output.stdout)
	let stderrEnvelope = stderrEmpty ? nil : try? decodeProviderUseEnvelopeV1(output.stderr)

	if output.exitStatus == 0,
		stderrEmpty,
		let stdoutEnvelope,
		stdoutEnvelope.errorCode == nil
	{
		return .succeeded
	}
	if output.exitStatus != 0,
		stdoutEmpty,
		let stderrEnvelope,
		let code = stderrEnvelope.errorCode
	{
		return .failed(code: code)
	}
	if stdoutEnvelope != nil || stderrEnvelope != nil {
		return .indeterminate
	}
	return .opaque
}

// MARK: - Quota settings transport (subscription-quota task 7)
//
// `desktop quota-settings` and `desktop quota-statusline` always write their
// full result to stdout before returning a non-zero exit on a partial
// failure (task 6's `runDesktopQuotaSettings`/`runDesktopQuotaStatusLine`):
// the settings view or the statusline outcome, including a `failed` or
// `restore_incomplete` sub-result, is data on stdout, not something read off
// the exit code or a stderr error envelope. So unlike `switchProvider`'s
// `classifyProviderUseOutput`, these two only need to decode stdout — an
// exit status is not part of their presentation contract.

/// C9's three background cadences, spelled the way `time.Duration.String()`
/// renders them (`5m0s`) — the wire form `QuotaProbeInterval`'s own raw value
/// does not share, since it decodes an integer number of minutes, not text.
public enum DesktopQuotaIntervalV1: String, Codable, Equatable, Sendable {
	case fiveMinutes = "5m0s"
	case fifteenMinutes = "15m0s"
	case thirtyMinutes = "30m0s"

	public var flagValue: String {
		switch self {
		case .fiveMinutes: "5m"
		case .fifteenMinutes: "15m"
		case .thirtyMinutes: "30m"
		}
	}
}

public struct DesktopQuotaSettingsValuesV1: Codable, Equatable, Sendable {
	public let reading: Bool
	public let clients: [String]
	public let interval: DesktopQuotaIntervalV1
	public let alerts: Bool
	public let thresholds: [Double]
	public let resetNotice: Bool
	public let statusline: Bool

	enum CodingKeys: String, CodingKey {
		case reading, clients, alerts, thresholds, statusline, interval
		case resetNotice = "reset_notice"
	}

	public init(reading: Bool, clients: [String] = ["codex", "claude"], interval: DesktopQuotaIntervalV1, alerts: Bool, thresholds: [Double], resetNotice: Bool, statusline: Bool) {
		self.reading = reading
		self.clients = clients
		self.interval = interval
		self.alerts = alerts
		self.thresholds = thresholds
		self.resetNotice = resetNotice
		self.statusline = statusline
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		reading = try container.decode(Bool.self, forKey: .reading)
		clients = try container.decodeIfPresent([String].self, forKey: .clients) ?? ["codex", "claude"]
		interval = try container.decode(DesktopQuotaIntervalV1.self, forKey: .interval)
		alerts = try container.decode(Bool.self, forKey: .alerts)
		thresholds = try container.decode([Double].self, forKey: .thresholds)
		resetNotice = try container.decode(Bool.self, forKey: .resetNotice)
		statusline = try container.decode(Bool.self, forKey: .statusline)
	}
}

/// `usagehook.Outcome`'s closed set (internal/usagehook/config.go). An
/// unrecognized raw value decodes as `.unknown` rather than failing the whole
/// settings read — a forward-compatible outcome must still let the rest of
/// the result render.
public enum DesktopUsageHookOutcomeV1: String, Codable, Equatable, Sendable {
	case configured
	case unchanged
	case removed
	case absent
	case skipped
	case failed
	case restoreIncomplete = "restore_incomplete"
	case unknown

	public init(from decoder: Decoder) throws {
		let raw = try decoder.singleValueContainer().decode(String.self)
		self = DesktopUsageHookOutcomeV1(rawValue: raw) ?? .unknown
	}
}

/// The status-line write/restore result the settings-quota UX names: only
/// `outcome` and `error` reach presentation, so the client/path/configuration
/// state fields `usagehook.Result` also carries are not decoded here.
public struct DesktopUsageHookResultV1: Codable, Equatable, Sendable {
	public let outcome: DesktopUsageHookOutcomeV1
	public let error: String?
	public let client: String?

	enum CodingKeys: String, CodingKey {
		case outcome, error, client
	}

	public init(outcome: DesktopUsageHookOutcomeV1, error: String? = nil, client: String? = nil) {
		self.outcome = outcome
		self.error = error
		self.client = client
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		outcome = try container.decodeIfPresent(DesktopUsageHookOutcomeV1.self, forKey: .outcome) ?? .unknown
		error = try container.decodeIfPresent(String.self, forKey: .error)
		client = try container.decodeIfPresent(String.self, forKey: .client)
	}
}

public struct DesktopQuotaStatusLinePreviewV1: Codable, Equatable, Sendable {
	public enum Owner: String, QuotaWireToken { case thisInstallation = "self", other, none, unknown, unrecognized }
	public let client: String
	public let consent: Bool
	public let effectiveCapture: Bool
	public let priorCommandPresent: Bool?
	public let owner: Owner
	public let fingerprintMatches: Bool?
	public let canRestore: Bool
	public let routeReason: DesktopQuotaReasonV1?

	enum CodingKeys: String, CodingKey {
		case client, consent, owner
		case effectiveCapture = "effective_capture", priorCommandPresent = "prior_command_present"
		case fingerprintMatches = "fingerprint_matches", canRestore = "can_restore", routeReason = "route_reason"
	}
}

public struct DesktopQuotaSettingsResultV1: Codable, Equatable, Sendable {
	public let settings: DesktopQuotaSettingsValuesV1
	public let statuslineRestore: DesktopUsageHookResultV1?
	public let statuslineClients: [DesktopQuotaStatusLinePreviewV1]?
	public let statuslineRestores: [DesktopUsageHookResultV1]?

	enum CodingKeys: String, CodingKey {
		case settings
		case statuslineRestore = "statusline_restore"
		case statuslineClients = "statusline_clients", statuslineRestores = "statusline_restores"
	}

	public init(settings: DesktopQuotaSettingsValuesV1, statuslineRestore: DesktopUsageHookResultV1?,
	            statuslineClients: [DesktopQuotaStatusLinePreviewV1]? = nil, statuslineRestores: [DesktopUsageHookResultV1]? = nil) {
		self.settings = settings
		self.statuslineRestore = statuslineRestore
		self.statuslineClients = statuslineClients
		self.statuslineRestores = statuslineRestores
	}
}

public struct DesktopQuotaStatusLineResultV1: Codable, Equatable, Sendable {
	public let consent: Bool
	public let result: DesktopUsageHookResultV1
}

private struct DesktopQuotaEnvelopeV1<Data: Codable & Equatable & Sendable>: Codable, Equatable, Sendable {
	let data: Data
}

/// What the desired write leaves unspecified stays at its current value —
/// callers always resend every field they know, matching `quota-settings`'
/// per-flag `Changed()` semantics without needing to track which single field
/// moved.
public struct DesktopQuotaSettingsDesiredV1: Equatable, Sendable {
	public var reading: Bool
	public var clients: [String]
	public var interval: DesktopQuotaIntervalV1
	public var alerts: Bool
	public var thresholds: [Double]
	public var resetNotice: Bool

	public init(reading: Bool, clients: [String] = ["codex", "claude"], interval: DesktopQuotaIntervalV1, alerts: Bool, thresholds: [Double], resetNotice: Bool) {
		self.reading = reading
		self.clients = clients
		self.interval = interval
		self.alerts = alerts
		self.thresholds = thresholds
		self.resetNotice = resetNotice
	}
}

/// One transport call's outcome as the controller needs to render it: a
/// decoded result, or a reason nothing could be decoded at all (the helper is
/// missing, the call timed out, or stdout was not the expected JSON) — as
/// distinct from a *decoded* `failed`/`restore_incomplete` sub-result, which
/// is success at the transport layer carrying a real failure as data.
public enum DesktopQuotaTransportOutcome<Value: Equatable & Sendable>: Equatable, Sendable {
	case decoded(Value)
	case undecodable
}

public protocol QuotaSettingsTransport: Sendable {
	func loadQuotaSettings() async -> DesktopQuotaTransportOutcome<DesktopQuotaSettingsResultV1>
	func applyQuotaSettings(_ desired: DesktopQuotaSettingsDesiredV1) async -> DesktopQuotaTransportOutcome<DesktopQuotaSettingsResultV1>
	func setQuotaStatusLine(enabled: Bool) async -> DesktopQuotaTransportOutcome<DesktopQuotaStatusLineResultV1>
	func setQuotaStatusLine(client: String, enabled: Bool) async -> DesktopQuotaTransportOutcome<DesktopQuotaStatusLineResultV1>
}

public extension QuotaSettingsTransport {
	func setQuotaStatusLine(client: String, enabled: Bool) async -> DesktopQuotaTransportOutcome<DesktopQuotaStatusLineResultV1> {
		guard client == "claude" else { return .undecodable }
		return await setQuotaStatusLine(enabled: enabled)
	}
}

public protocol DesktopQuotaRefreshing: Sendable {
	/// Runs one quota refresh and returns the alerts that are due. The helper
	/// records none of them as sent (architecture.md C10): the app posts them
	/// and acknowledges only the ones the notification service accepted.
	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1]
	func refreshLocalQuota() async -> [DesktopQuotaAlertV1]
	func refreshExplicitQuota() async -> [DesktopQuotaAlertV1]
	func refreshQuota(intent: DesktopQuotaRefreshIntent) async -> [DesktopQuotaAlertV1]
	func acknowledgeQuotaAlerts(ids: [String]) async
	/// Reads the current subscription section without probing anything --
	/// the same read-only, no-network `agentdeck quota` (C12) a quota-only
	/// refresh reuses to publish fresh figures without paying for the full
	/// desktop snapshot's session/usage scan.
	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1?
}

public extension DesktopQuotaRefreshing {
	// A transport without local-only support must never substitute a probe.
	func refreshLocalQuota() async -> [DesktopQuotaAlertV1] { [] }
	func refreshExplicitQuota() async -> [DesktopQuotaAlertV1] { await refreshQuota(manual: true) }
	func refreshQuota(intent: DesktopQuotaRefreshIntent) async -> [DesktopQuotaAlertV1] {
		switch intent.source {
		case .periodic: await refreshQuota(manual: false)
		case .legacyManual: await refreshQuota(manual: true)
		case .explicitManual: await refreshExplicitQuota()
		case .localOnly: await refreshLocalQuota()
		}
	}
}

/// Posts due quota alerts under the app's own identity and returns the ids the
/// notification service accepted. Anything not returned stays due and is
/// offered again by the next refresh.
public protocol QuotaAlertDelivering: Sendable {
	func deliver(_ alerts: [DesktopQuotaAlertV1]) async -> [String]
}

extension EmbeddedHelperRunner: DesktopQuotaRefreshing {
	public func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		await refreshQuota(flags: manual ? ["--legacy-manual"] : [])
	}

	public func refreshLocalQuota() async -> [DesktopQuotaAlertV1] {
		await refreshQuota(flags: ["--local-only"])
	}

	public func refreshExplicitQuota() async -> [DesktopQuotaAlertV1] {
		await refreshQuota(flags: ["--manual"])
	}

	public func refreshQuota(intent: DesktopQuotaRefreshIntent) async -> [DesktopQuotaAlertV1] {
		await refreshQuota(flags: intent.source.arguments, intent: intent)
	}

	private func refreshQuota(flags: [String], intent: DesktopQuotaRefreshIntent? = nil) async -> [DesktopQuotaAlertV1] {
		let outcome: DesktopQuotaTransportOutcome<DesktopQuotaRefreshResultV1> = await runQuotaCommand(
			["desktop", "quota-refresh"] + flags, requestTimeout: Self.quotaRefreshTimeout, intent: intent
		)
		guard case let .decoded(result) = outcome else { return [] }
		// Bind candidates to this response only. The proof is never a path.
		return result.alerts.compactMap {
			var alert = $0
			switch alert.client {
			case "codex": break
			case "claude", "antigravity":
				let proof = result.stateRootIDs?[alert.client] ??
					(result.stateRootIDs == nil && alert.client == "claude" ? result.stateRootID : nil)
				guard let proof else { return nil }
				alert.stateRootID = proof
			default: return nil
			}
			return alert
		}
	}

	public func acknowledgeQuotaAlerts(ids: [String]) async {
		guard !ids.isEmpty else { return }
		let arguments = ["desktop", "quota-alerts", "ack"] + ids.flatMap { ["--id", $0] }
		let _: DesktopQuotaTransportOutcome<DesktopQuotaAlertsAckResultV1> = await runQuotaCommand(arguments, right: .acknowledgement)
	}

	public func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? {
		// A helper without this command is an unsupported transport. The
		// public `quota` output cannot be withdrawn, so it is no substitute.
		let requestID = UUID().uuidString
		// Pending upgrades belong to the normal desktop refresh.
		let outcome: DesktopQuotaTransportOutcome<DesktopQuotaSnapshotResultV1> = await runQuotaCommand(
			["desktop", "quota-snapshot", "--request-id", requestID], allowStateMigration: false
		)
		guard case let .decoded(result) = outcome, result.wireVersion == 1,
			result.subscription.delivery?.requestID == requestID
		else { return nil }
		return result.subscription.answering(requestID)
	}
}

private struct DesktopQuotaSnapshotResultV1: Codable, Equatable, Sendable {
	let wireVersion: Int
	let subscription: DesktopSubscriptionSnapshotV1
	enum CodingKeys: String, CodingKey { case wireVersion = "wire_version", subscription }
}

public struct DesktopQuotaRefreshResultV1: Codable, Equatable, Sendable {
	public let stateRootID: String?
	public let stateRootIDs: [String: String]?
	public let gateReasons: [String: String?]
	public let alerts: [DesktopQuotaAlertV1]

	enum CodingKeys: String, CodingKey {
		case gateReasons = "gate_reasons"
		case stateRootID = "state_root_id"
		case stateRootIDs = "state_root_ids"
		case alerts
	}

	public init(gateReasons: [String: String?], alerts: [DesktopQuotaAlertV1], stateRootID: String? = nil, stateRootIDs: [String: String]? = nil) {
		self.stateRootID = stateRootID
		self.stateRootIDs = stateRootIDs
		self.gateReasons = gateReasons
		self.alerts = alerts
	}

	public init(from decoder: Decoder) throws {
		let container = try decoder.container(keyedBy: CodingKeys.self)
		gateReasons = try container.decodeIfPresent([String: String?].self, forKey: .gateReasons) ?? [:]
		stateRootID = try? container.decode(String.self, forKey: .stateRootID)
		// A present but unusable map must not revive the legacy scalar.
		stateRootIDs = container.contains(.stateRootIDs)
			? ((try? container.decode([String: QuotaRootProof].self, forKey: .stateRootIDs)) ?? [:]).compactMapValues(\.value)
			: nil
		alerts = try container.decodeIfPresent([DesktopQuotaAlertV1].self, forKey: .alerts) ?? []
	}

	private struct QuotaRootProof: Decodable {
		let value: String?
		init(from decoder: Decoder) throws {
			value = try? decoder.singleValueContainer().decode(String.self)
		}
	}
}

/// One due quota alert (architecture.md C10). `id` is opaque and passed back
/// unchanged on acknowledgement; it doubles as the notification request
/// identifier so a re-offered alert replaces rather than duplicates.
public struct DesktopQuotaAlertV1: Codable, Equatable, Sendable {
	public enum Kind: String, Codable, Sendable {
		case threshold
		case reset
	}

	public let id: String
	public let kind: Kind
	public let client: String
	public let label: String?
	public let windowMinutes: Int?
	public let usedPercent: Double
	public let threshold: Double?
	public let generation: Int64?
	public fileprivate(set) var stateRootID: String? = nil

	enum CodingKeys: String, CodingKey {
		case id, kind, client, label, threshold, generation
		case windowMinutes = "window_minutes"
		case usedPercent = "used_percent"
	}

	public init(from decoder: Decoder) throws {
		let c = try decoder.container(keyedBy: CodingKeys.self)
		self.init(id: try c.decode(String.self, forKey: .id), kind: try c.decode(Kind.self, forKey: .kind),
		          client: try c.decode(String.self, forKey: .client), label: try c.decodeIfPresent(String.self, forKey: .label),
		          windowMinutes: try c.decodeIfPresent(Int.self, forKey: .windowMinutes), usedPercent: try c.decode(Double.self, forKey: .usedPercent),
		          threshold: try c.decodeIfPresent(Double.self, forKey: .threshold), generation: try? c.decode(Int64.self, forKey: .generation))
	}

	public init(id: String, kind: Kind, client: String, label: String? = nil, windowMinutes: Int? = nil, usedPercent: Double, threshold: Double? = nil, generation: Int64? = nil, stateRootID: String? = nil) {
		self.generation = generation
		self.stateRootID = stateRootID
		self.id = id
		self.kind = kind
		self.client = client
		self.label = label
		self.windowMinutes = windowMinutes
		self.usedPercent = usedPercent
		self.threshold = threshold
	}
}

public struct DesktopQuotaAlertsAckResultV1: Codable, Equatable, Sendable {
	public let acknowledged: Int
}

extension EmbeddedHelperRunner: QuotaSettingsTransport {
	public func loadQuotaSettings() async -> DesktopQuotaTransportOutcome<DesktopQuotaSettingsResultV1> {
		await runQuotaSettings(arguments: [])
	}

	public func applyQuotaSettings(_ desired: DesktopQuotaSettingsDesiredV1) async -> DesktopQuotaTransportOutcome<DesktopQuotaSettingsResultV1> {
		await runQuotaSettings(arguments: [
			"--reading", desired.reading ? "on" : "off",
			"--clients", desired.clients.joined(separator: ","),
			"--interval", desired.interval.flagValue,
			"--alerts", desired.alerts ? "on" : "off",
			"--thresholds", desired.thresholds.map { String(format: $0.truncatingRemainder(dividingBy: 1) == 0 ? "%.0f" : "%g", $0) }.joined(separator: ","),
			"--reset-notice", desired.resetNotice ? "on" : "off",
		])
	}

	private func runQuotaSettings(arguments: [String]) async -> DesktopQuotaTransportOutcome<DesktopQuotaSettingsResultV1> {
		await runQuotaCommand(["desktop", "quota-settings"] + arguments, right: arguments.isEmpty ? .withdrawable : .write)
	}

	public func setQuotaStatusLine(enabled: Bool) async -> DesktopQuotaTransportOutcome<DesktopQuotaStatusLineResultV1> {
		await runQuotaCommand(["desktop", "quota-statusline", enabled ? "enable" : "disable"], right: .write)
	}

	public func setQuotaStatusLine(client: String, enabled: Bool) async -> DesktopQuotaTransportOutcome<DesktopQuotaStatusLineResultV1> {
		guard client == "claude" || client == "antigravity" else { return .undecodable }
		return await runQuotaCommand(["desktop", "quota-statusline", enabled ? "enable" : "disable", "--client", client], right: .write)
	}

	func runQuotaCommand<Value: Codable & Equatable & Sendable>(
		_ subcommand: [String],
		requestTimeout: Duration? = nil,
		allowStateMigration: Bool = true,
		intent: DesktopQuotaRefreshIntent? = nil,
		right: HelperCallRight = .withdrawable
	) async -> DesktopQuotaTransportOutcome<Value> {
		guard let executableURL = try? embeddedHelperURL() else { return .undecodable }
		do {
			_ = try await resolveStateRoot(allowStateMigration: allowStateMigration, endingAt: intent?.deadline)
		} catch {
			// A draining App resolves no more roots but still holds the one it
			// resolved. What the user was shown is recorded all the same, or
			// the next launch shows it again.
			guard right == .acknowledgement, process.isDraining else { return .undecodable }
		}
		var requestEnvironment = environment
		var limit = requestTimeout ?? timeout
		if let intent {
			guard !Task.isCancelled else { return .undecodable }
			let remaining = ContinuousClock.now.duration(to: intent.deadline)
			let parts = remaining.components
			let milliseconds = parts.seconds * 1_000 + parts.attoseconds / 1_000_000_000_000_000
			guard milliseconds > 0 else { return .undecodable }
			// The helper ends itself at the deadline. The rest of the
			// transport limit lets it stop its query and report.
			limit = remaining + (limit - DesktopQuotaRefreshIntent.budget)
			requestEnvironment["AGENTDECK_QUOTA_BUDGET_MS"] = String(milliseconds)
			requestEnvironment["AGENTDECK_QUOTA_ACTION_ID"] = String(intent.actionID.rawValue)
		}
		let output: HelperProcessOutput
		do {
			output = try await process.run(
				executableURL: executableURL,
				arguments: ["--format", "json"] + subcommand,
				environment: requestEnvironment,
				timeout: limit,
				right: right
			)
		} catch {
			return .undecodable
		}
		guard !output.stdout.isEmpty,
			let envelope = try? JSONDecoder().decode(DesktopQuotaEnvelopeV1<Value>.self, from: output.stdout)
		else {
			return .undecodable
		}
		return .decoded(envelope.data)
	}
}

/// telemetry.status as the App reads it (cmd/agentdeck telemetry status,
/// field names from the reviewed CLI specimen). Preference, listener fact,
/// last observation, metering capability and Codex configuration facts are
/// separate fields; nil stays unknown and is never inferred from another.
public struct DesktopTelemetryStatusV1: Codable, Equatable, Sendable {
	public let receiver: String
	public let listener: String
	public let listenerReason: String?
	public let port: Int
	public let producerConfigured: String
	public let lastReceivedAt: String?
	public let lastRefusedAt: String?
	public let metering: String
	public let pendingObservations: Int
	public let codexMemories: String
	public let codexExporter: String

	public init(
		receiver: String, listener: String, listenerReason: String? = nil, port: Int = 4318, producerConfigured: String = "unknown",
		lastReceivedAt: String? = nil, lastRefusedAt: String? = nil, metering: String, pendingObservations: Int = 0,
		codexMemories: String = "unknown", codexExporter: String = "unknown"
	) {
		self.receiver = receiver
		self.listener = listener
		self.listenerReason = listenerReason
		self.port = port
		self.producerConfigured = producerConfigured
		self.lastReceivedAt = lastReceivedAt
		self.lastRefusedAt = lastRefusedAt
		self.metering = metering
		self.pendingObservations = pendingObservations
		self.codexMemories = codexMemories
		self.codexExporter = codexExporter
	}

	public var receiverEnabled: Bool { receiver == "enabled" }

	enum CodingKeys: String, CodingKey {
		case receiver, listener, metering, port
		case listenerReason = "listener_reason"
		case producerConfigured = "producer_configured"
		case lastReceivedAt = "last_received_at"
		case lastRefusedAt = "last_refused_at"
		case pendingObservations = "pending_observations"
		case codexMemories = "codex_memories"
		case codexExporter = "codex_exporter"
	}
}

/// telemetry.enable / telemetry.disable. codexConfig is written, removed,
/// restore_incomplete or unchanged.
public struct DesktopTelemetryReceiverResultV1: Codable, Equatable, Sendable {
	public let receiver: String
	public let codexConfig: String
	public let codexExporter: String

	public init(receiver: String, codexConfig: String = "unchanged", codexExporter: String = "unknown") {
		self.receiver = receiver
		self.codexConfig = codexConfig
		self.codexExporter = codexExporter
	}

	enum CodingKeys: String, CodingKey {
		case receiver
		case codexConfig = "codex_config"
		case codexExporter = "codex_exporter"
	}
}

/// telemetry.config-preview with the local token redacted. The App never
/// asks for the token.
public struct DesktopTelemetryPreviewV1: Codable, Equatable, Sendable {
	public let snippet: String
	public let applied: Bool

	public init(snippet: String, applied: Bool = false) {
		self.snippet = snippet
		self.applied = applied
	}
}

public protocol TelemetryTransport: Sendable {
	func loadTelemetryStatus() async -> DesktopQuotaTransportOutcome<DesktopTelemetryStatusV1>
	/// writeCodexConfig is the user's consent to append the managed Codex
	/// block; a refused write changes nothing and is undecodable here.
	func enableTelemetryReceiver(writeCodexConfig: Bool) async -> DesktopQuotaTransportOutcome<DesktopTelemetryReceiverResultV1>
	func disableTelemetryReceiver() async -> DesktopQuotaTransportOutcome<DesktopTelemetryReceiverResultV1>
	func loadTelemetryPreview() async -> DesktopQuotaTransportOutcome<DesktopTelemetryPreviewV1>
}

extension EmbeddedHelperRunner: TelemetryTransport {
	public func loadTelemetryStatus() async -> DesktopQuotaTransportOutcome<DesktopTelemetryStatusV1> {
		await runQuotaCommand(["telemetry", "status"])
	}

	public func enableTelemetryReceiver(writeCodexConfig: Bool) async -> DesktopQuotaTransportOutcome<DesktopTelemetryReceiverResultV1> {
		await runQuotaCommand(["telemetry", "enable"] + (writeCodexConfig ? ["--write-codex-config"] : []), right: .write)
	}

	public func disableTelemetryReceiver() async -> DesktopQuotaTransportOutcome<DesktopTelemetryReceiverResultV1> {
		await runQuotaCommand(["telemetry", "disable"], right: .write)
	}

	public func loadTelemetryPreview() async -> DesktopQuotaTransportOutcome<DesktopTelemetryPreviewV1> {
		await runQuotaCommand(["telemetry", "config-preview"])
	}

	/// The App-attached listener: `telemetry serve --owner app` exits when the
	/// App closes its stdin, so it never outlives the App.
	public func telemetryListenerCommand() throws -> (executableURL: URL, arguments: [String], environment: [String: String]) {
		(try embeddedHelperURL(), ["telemetry", "serve", "--owner", "app"], environment)
	}
}

/// Explicit session-scope reads. The Popover controller and any other consumer
/// (such as a Widget publisher) name their own selection; nothing reads the
/// Popover's current choice through this.
public protocol DesktopSessionScopeReading: Sendable {
	func sessionScopeView(_ selection: DesktopSessionScopeSelectionV1, recentLimit: Int) async throws -> DesktopSessionScopeViewV1
}

extension EmbeddedHelperRunner: DesktopSessionScopeReading {}

/// The Widget batch needs only counts, so each read asks for the minimum of
/// recent rows; those rows never leave the host.
extension EmbeddedHelperRunner: WidgetSessionScopeReading {
	public func widgetSessionScopeView(
		_ selection: DesktopSessionScopeSelectionV1,
		generationID: String?,
		asOf: String
	) async throws -> DesktopSessionScopeViewV1 {
		// The default recent rows, so the Popover can show a batch view as it is.
		try await sessionScopeView(selection, recentLimit: Self.defaultRecentLimit, generationID: generationID, asOf: asOf)
	}

	public func widgetSessionScopeBatch(
		scope: DesktopSessionScopeV1,
		asOf: String
	) async throws -> [DesktopSessionScopeViewV1]? {
		try await sessionScopeBatch(scope: scope, recentLimit: Self.defaultRecentLimit, asOf: asOf)
	}

	public func widgetSessionScopeDelivered(publication: String) async -> WidgetSessionScopeDelivery? {
		await deliveredSessionScope.delivery(for: publication)
	}
}

@MainActor
public protocol DesktopSnapshotRefreshing: AnyObject {
	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1
	func refresh(recentLimit: Int, progress: @escaping @Sendable (DesktopScanProgress) -> Void) async throws -> DesktopWireEnvelopeV1
}

public extension DesktopSnapshotRefreshing {
	func refresh(recentLimit: Int, progress: @escaping @Sendable (DesktopScanProgress) -> Void) async throws -> DesktopWireEnvelopeV1 {
		progress(.waiting)
		return try await refresh(recentLimit: recentLimit)
	}
}

extension DesktopHost: DesktopSnapshotRefreshing {}

public enum DesktopRefreshState: Equatable, Sendable {
	case uninitialized
	case refreshing(previous: DesktopWireEnvelopeV1?)
	case ready(DesktopWireEnvelopeV1)
	case degraded(previous: DesktopWireEnvelopeV1?, issue: DesktopRefreshIssue)
}

public enum DesktopRefreshIssue: Equatable, Sendable {
	case helper(HelperExecutionError)
	case invalidWire(DesktopWireError)
	case storageUnavailable
	case unavailable
}

public enum DesktopPresentationSurface: Equatable, Sendable {
	case loadingSurface
	case dataSurface
	case errorSurface
}

public enum DesktopPresentationQualifier: String, Equatable, Sendable {
	case stale
	case aged
	case offline
	case failing
	case partial
	case empty
}

public struct DesktopPresentationState: Equatable, Sendable {
	public let surface: DesktopPresentationSurface
	public let qualifiers: [DesktopPresentationQualifier]
	public let snapshot: DesktopWireEnvelopeV1?

	public var isBadged: Bool {
		qualifiers.contains(.offline) || qualifiers.contains(.failing)
	}

	public static func derive(from state: DesktopRefreshState, now: Date = Date()) -> DesktopPresentationState {
		var surface: DesktopPresentationSurface
		var snapshot: DesktopWireEnvelopeV1?
		var stale = false
		var issue: DesktopRefreshIssue?

		switch state {
		case .uninitialized:
			surface = .loadingSurface
		case let .refreshing(previous):
			snapshot = previous
			surface = previous == nil ? .loadingSurface : .dataSurface
			stale = previous != nil
		case let .ready(envelope):
			snapshot = envelope
			surface = .dataSurface
		case let .degraded(previous, currentIssue):
			snapshot = previous
			issue = currentIssue
			surface = previous == nil ? .errorSurface : .dataSurface
			stale = previous != nil
		}

		var qualifiers = [DesktopPresentationQualifier]()
		if stale {
			qualifiers.append(.stale)
		}
		if let snapshot,
			let generatedAt = DesktopTimestamp.date(from: snapshot.data.generatedAt),
			now.timeIntervalSince(generatedAt) > 15 * 60
		{
			qualifiers.append(.aged)
		}
		if let issue {
			switch issue {
			case .invalidWire, .storageUnavailable:
				qualifiers.append(.failing)
			case let .helper(error):
				switch error {
				case .missingEmbeddedHelper, .launchFailed:
					qualifiers.append(.offline)
				default:
					qualifiers.append(.failing)
				}
			case .unavailable:
				qualifiers.append(.offline)
			}
		}
		if let snapshot {
			let partial = desktopSnapshotIsPartial(snapshot)
			if partial {
				qualifiers.append(.partial)
			} else if desktopSnapshotIsEmpty(snapshot) {
				qualifiers.append(.empty)
			}
		}
		return DesktopPresentationState(surface: surface, qualifiers: qualifiers, snapshot: snapshot)
	}
}

private func desktopSnapshotIsPartial(_ envelope: DesktopWireEnvelopeV1) -> Bool {
	let data = envelope.data
	guard !envelope.partial,
		data.provider.available,
		data.usage.available,
		data.sessions.available,
		data.health.available,
		data.usage.presentation.available
	else {
		return true
	}
	return data.usage.presentation.scopes.contains { scope in
		let families = [scope.periods.available, scope.daily.available, scope.quality.available,
		                scope.pricing.available, scope.rhythm.available]
		// An unused Antigravity client has a scope record with no supplied
		// families. Its local gap does not degrade the aggregate publication.
		if scope.client == "antigravity", !families.contains(true) { return false }
		return families.contains(false)
	} || !data.usage.presentation.clientSubtotals.available
}

private func desktopSnapshotIsEmpty(_ envelope: DesktopWireEnvelopeV1) -> Bool {
	guard let scope = envelope.data.usage.presentation.scopes.first(where: { $0.client == "all" }),
		let today = scope.periods.items.first(where: { $0.period == "today" })
	else {
		return true
	}
	return today.totals.tokens == 0 && today.totals.events == 0 && today.totals.sessions == 0
}

public enum SwitchControllerState: Equatable, Sendable {
	case idle
	case inFlight(ProviderSwitchTarget)
	case succeeded(ProviderSwitchTarget)
	case failed(ProviderSwitchTarget, code: String)
	case indeterminate(ProviderSwitchTarget)

	public var target: ProviderSwitchTarget? {
		switch self {
		case .idle:
			return nil
		case let .inFlight(target), let .succeeded(target), let .failed(target, _), let .indeterminate(target):
			return target
		}
	}

	public var isInFlight: Bool {
		if case .inFlight = self {
			return true
		}
		return false
	}
}

@MainActor
@Observable
public final class SwitchController {
	public private(set) var state: SwitchControllerState = .idle

	private let transport: any ProviderSwitching
	private let refreshCoordinator: DesktopRefreshCoordinator
	@ObservationIgnored private var activeTask: Task<Void, Never>?
	@ObservationIgnored private var successTimer: Task<Void, Never>?

	public init(
		transport: any ProviderSwitching = EmbeddedHelperRunner(),
		refreshCoordinator: DesktopRefreshCoordinator
	) {
		self.transport = transport
		self.refreshCoordinator = refreshCoordinator
	}

	@discardableResult
	public func start(_ target: ProviderSwitchTarget) -> Bool {
		guard case .idle = state else {
			return false
		}
		launch(target)
		return true
	}

	@discardableResult
	public func retry() -> Bool {
		let target: ProviderSwitchTarget
		switch state {
		case let .failed(value, _), let .indeterminate(value):
			target = value
		default:
			return false
		}
		launch(target)
		return true
	}

	public func dismiss() {
		switch state {
		case .failed, .indeterminate, .succeeded:
			state = .idle
		default:
			break
		}
	}

	private func launch(_ target: ProviderSwitchTarget) {
		successTimer?.cancel()
		state = .inFlight(target)
		let transport = self.transport
		let detached = Task.detached(priority: .userInitiated) {
			await transport.switchProvider(target)
		}
		activeTask = Task { [weak self] in
			let outcome = await detached.value
			await self?.finish(outcome, target: target)
		}
	}

	private func finish(_ outcome: ProviderSwitchTransportOutcome, target: ProviderSwitchTarget) async {
		guard state == .inFlight(target) else {
			return
		}
		activeTask = nil
		switch outcome {
		case .succeeded:
			state = .succeeded(target)
			successTimer = Task { [weak self] in
				try? await Task.sleep(for: .seconds(10))
				guard let self, self.state == .succeeded(target) else { return }
				self.state = .idle
			}
			await refreshCoordinator.requestFullRefresh(trigger: .providerSwitch)
			if state == .succeeded(target) {
				state = .idle
			}
		case let .failed(code):
			state = .failed(target, code: code)
		case .indeterminate, .opaque:
			state = .indeterminate(target)
			await refreshCoordinator.requestFullRefresh(trigger: .providerSwitch)
		}
	}
}

public enum DesktopFullRefreshTrigger: Int, Equatable, Sendable {
	case startup
	case periodic
	case wake
	case sourceChange
	case manual
	case providerSwitch
	case keyboardRefresh

	// A running update may have frozen its inventory before the event, so each
	// of these leaves exactly one follow-up; any burst of them merges into it.
	var requestsFollowUp: Bool { self == .wake || self == .sourceChange || bypassesAutomaticLimits }
	var bypassesAutomaticLimits: Bool { self == .manual || self == .providerSwitch || self == .keyboardRefresh }
	var quotaIsManual: Bool { bypassesAutomaticLimits }
}

public enum DesktopFullAttemptState: Equatable, Sendable {
	case idle
	case running(generation: Int)
	case succeeded(generation: Int, completedAt: Date)
	case failed(generation: Int, issue: DesktopRefreshIssue, completedAt: Date)
}

public enum DesktopWidgetPublicationState: Equatable, Sendable {
	case neverPublished
	case succeeded(generation: UInt64, affectedKinds: Set<AppGroupWidgetKind>)
	case failedBeforeCommit(generation: UInt64, issue: WidgetSnapshotPublisherIssue)
	case indeterminateAfterCommit(generation: UInt64, issue: WidgetSnapshotPublisherIssue)
}

public struct QuotaOperationID: Hashable, Sendable {
	public let rawValue: UInt64
}

private enum QuotaPublicationMode: Sendable {
	case standalone
	case deferToFull(generation: Int)
}

private struct QuotaOperationResult: Sendable {
	let intent: DesktopQuotaRefreshIntent
	let subscription: DesktopSubscriptionSnapshotV1?
}

private struct DesktopFullRefreshRequest {
	var trigger: DesktopFullRefreshTrigger
	var recentLimit: Int
	var includesSourceChange: Bool
	var bypassesAutomaticLimits: Bool
	// A round asks once for each ordinary source. The two have different
	// rights, so neither stands in for the other.
	var legacyQuota: DesktopQuotaRefreshIntent?
	var periodicQuota: DesktopQuotaRefreshIntent?
	/// Buttons reached the helper when they were pressed; the round only
	/// waits for their results.
	var buttonQuota: [Task<QuotaOperationResult, Never>] = []

	mutating func merge(_ incoming: Self) {
		if incoming.trigger.rawValue > trigger.rawValue { trigger = incoming.trigger }
		recentLimit = max(recentLimit, incoming.recentLimit)
		includesSourceChange = includesSourceChange || incoming.includesSourceChange
		bypassesAutomaticLimits = bypassesAutomaticLimits || incoming.bypassesAutomaticLimits
		legacyQuota = Self.newest(legacyQuota, incoming.legacyQuota)
		periodicQuota = Self.newest(periodicQuota, incoming.periodicQuota)
		buttonQuota += incoming.buttonQuota
	}

	private static func newest(_ first: DesktopQuotaRefreshIntent?, _ second: DesktopQuotaRefreshIntent?) -> DesktopQuotaRefreshIntent? {
		guard let first, let second else { return first ?? second }
		return first.actionID.rawValue > second.actionID.rawValue ? first : second
	}
}

private struct PendingDesktopFullRefresh {
	var watcherNotification: DesktopFullRefreshRequest?
	private var independentNotification: DesktopFullRefreshRequest?
	var waiterRequests: [UUID: DesktopFullRefreshRequest] = [:]

	mutating func mergeNotification(_ request: DesktopFullRefreshRequest, fromWatcher: Bool) {
		if fromWatcher {
			if watcherNotification == nil { watcherNotification = request } else { watcherNotification?.merge(request) }
		} else {
			if independentNotification == nil { independentNotification = request } else { independentNotification?.merge(request) }
		}
	}

	var mergedRequest: DesktopFullRefreshRequest? {
		var merged = watcherNotification
		if let independentNotification {
			if merged == nil { merged = independentNotification } else { merged?.merge(independentNotification) }
		}
		for request in waiterRequests.values {
			if merged == nil { merged = request } else { merged?.merge(request) }
		}
		return merged
	}
}

@MainActor
@Observable
public final class DesktopRefreshCoordinator {
	public private(set) var state: DesktopRefreshState = .uninitialized
	public private(set) var latestSnapshot: DesktopWireEnvelopeV1?
	public private(set) var servingHeader: DesktopServingHeaderV2?
	public private(set) var scanProgress: DesktopScanProgress?
	private var observedUsageRound: DesktopUsageRoundObservation?
	@_spi(DesktopApp) public var usageRoundObservation: DesktopUsageRoundObservation? { observedUsageRound }
	public private(set) var fullAttempt: DesktopFullAttemptState = .idle
	/// Changes when a button-authorized round enters the running state.
	@_spi(DesktopApp) @ObservationIgnored public private(set) var explicitManualRefreshGeneration = 0
	public private(set) var widgetPublication: DesktopWidgetPublicationState = .neverPublished
	/// The complete default-scope views of the last accepted Widget batch and
	/// the publication they were read for. They are the same Go answers the
	/// Widget shows; the Popover uses them for client and period changes.
	public private(set) var sessionScopeBatch: (publication: String, views: [DesktopSessionScopeViewV1])?

	/// The batch view answering `selection` for the installed publication.
	public func sessionScopeBatchView(_ selection: DesktopSessionScopeSelectionV1, publication: String?) -> DesktopSessionScopeViewV1? {
		guard let batch = sessionScopeBatch, batch.publication == publication else { return nil }
		return batch.views.first { $0.available && $0.selection == selection }
	}

	private let host: any DesktopSnapshotRefreshing
	private let quotaRefresher: (any DesktopQuotaRefreshing)?
	private let alertDeliverer: (any QuotaAlertDelivering)?
	private let snapshotPublisher: WidgetSnapshotPublisher?
	@ObservationIgnored private let sessionScopeCollector: WidgetSessionScopeBatchCollector?
	@ObservationIgnored private let wallNow: @MainActor @Sendable () -> Date
	@ObservationIgnored private var activeRefresh: Task<Void, Never>?
	@ObservationIgnored private var activeRestore: Task<Void, Never>?
	@ObservationIgnored private var startupSettled = false
	@ObservationIgnored private var startupWaiters: [CheckedContinuation<Void, Never>] = []
	@ObservationIgnored private let restoreFirstFallback: Duration
	@ObservationIgnored private var modelUsableMarked = false
	@ObservationIgnored private var coverageCompleteMarked = false
	/// While the menu-bar surface draws its first frame after opening, a new
	/// publication of the same identity waits; swapping data under that frame
	/// would lay the whole surface out again before anything is shown.
	@ObservationIgnored private var publicationHolds = 0
	@ObservationIgnored private var heldPublication: DesktopServingSnapshotV2?
	@ObservationIgnored private var quotaOperations: [QuotaOperationID: Task<QuotaOperationResult, Never>] = [:]
	@ObservationIgnored private var activePeriodicQuota: DesktopQuotaRefreshIntent?
	/// Alerts already handed over while any quota operation runs. Another one
	/// can be given the same due alert before it is acknowledged.
	@ObservationIgnored private var offeredQuotaAlertIDs = Set<String>()
	@ObservationIgnored var refreshClock = DesktopRefreshClock.continuous
	@ObservationIgnored private var refreshTiming = DesktopRefreshTiming()
	@ObservationIgnored private var pendingFullRefresh = PendingDesktopFullRefresh()
	@ObservationIgnored private var fullRefreshWaiters: [UUID: CheckedContinuation<Void, Never>] = [:]
	@ObservationIgnored private var activeFullWaiterIDs: Set<UUID> = []
	@ObservationIgnored private var deferredRefresh: (deadline: ContinuousClock.Instant, id: UInt64, cancel: DesktopRefreshClock.Cancel)?
	@ObservationIgnored private var deferredRefreshID: UInt64 = 0
	@ObservationIgnored private var appWorkStopped = false
	@ObservationIgnored private var generation = 0
	// A receipt can outlive intervening rounds. Keep only the opaque IDs
	// of accepted v2 observations, O(distinct IDs) until stop or deinit.
	@ObservationIgnored private var observedBootstrapRoundIDs = Set<String>()
	@ObservationIgnored private var quotaOperationSequence: UInt64 = 0
	@ObservationIgnored private var widgetPublicationGeneration: UInt64 = 0
	@ObservationIgnored private var successResetToken: UInt64 = 0
	@ObservationIgnored private var fullAttemptTerminalHandler: (@MainActor @Sendable () -> Void)?

	public init(
		host: any DesktopSnapshotRefreshing = DesktopHost(),
		quotaRefresher: (any DesktopQuotaRefreshing)? = nil,
		alertDeliverer: (any QuotaAlertDelivering)? = nil,
		snapshotStore: AppGroupSnapshotStore? = AppGroupSnapshotStore(),
		widgetSessionScopeCollector: WidgetSessionScopeBatchCollector? = nil,
		wallNow: @escaping @MainActor @Sendable () -> Date = Date.init,
		restoreFirstFallback: Duration = .milliseconds(750)
	) {
		self.host = host
		sessionScopeCollector = widgetSessionScopeCollector
		self.restoreFirstFallback = restoreFirstFallback
		self.quotaRefresher = quotaRefresher
		self.alertDeliverer = alertDeliverer
		self.wallNow = wallNow
		snapshotPublisher = snapshotStore.map { WidgetSnapshotPublisher(store: $0) }
	}

	isolated deinit {
		deferredRefresh?.cancel()
		fullRefreshWaiters.values.forEach { $0.resume() }
	}

	public func setFullAttemptTerminalHandler(_ handler: @escaping @MainActor @Sendable () -> Void) {
		fullAttemptTerminalHandler = handler
	}

	// Starts startup work without making the application launch wait for the
	// embedded helper. Later views use refresh() for an awaitable manual retry.
	//
	// Startup order (architecture): the restore runs first; the full refresh
	// (bootstrap and quota) and the App's watcher and periodic work start once
	// it has finished, or after the fallback, never later.
	@discardableResult
	public func startInitialRefresh() -> Task<Void, Never> {
		if let bootstrap = host as? any DesktopSnapshotBootstrapping {
			activeRestore = Task { [weak self] in
				guard let self else { return }
				if let prepared = try? await bootstrap.readServingSnapshot(), !Task.isCancelled {
					if self.latestSnapshot != nil {
						// After the startup fallback a partial publication can already
						// be visible. A late restore must never roll its schema back.
						let restored = prepared.header.generation
						guard let current = self.servingHeader, !current.sessionPrepared, prepared.header.sessionPrepared,
							current.generation.stateIdentity == restored.stateIdentity,
							current.generation.coreEpoch == restored.coreEpoch,
							current.generation.sessionEpoch == restored.sessionEpoch,
							current.generation.sessionSchema == restored.sessionSchema,
							DesktopServingGenerationV2.compatibleCoreSchema(stored: current.generation.coreSchema, current: restored.coreSchema)
						else { return }
					}
					self.installServingPublication(prepared)
				}
			}
		}
		// Whichever comes first settles startup. A task group would also wait for
		// a restore that never returns, so each side settles independently.
		let restore = activeRestore
		let fallback = restoreFirstFallback
		Task { [weak self] in
			await restore?.value
			self?.settleStartup()
		}
		Task { [weak self] in
			try? await Task.sleep(for: fallback)
			self?.settleStartup()
		}
		return Task { [weak self] in
			await self?.waitForStartupSettled()
			guard !Task.isCancelled else { return }
			await self?.requestFullRefresh(trigger: .startup)
		}
	}

	/// Returns once the startup restore has finished or its fallback elapsed.
	/// Observation invalidates every reader on each assignment, equal or not.
	/// An unchanged value must not re-render the menu-bar surface, which costs
	/// a full layout of the open popover.
	private func update<Value: Equatable>(_ keyPath: ReferenceWritableKeyPath<DesktopRefreshCoordinator, Value>, _ value: Value) {
		if self[keyPath: keyPath] != value { self[keyPath: keyPath] = value }
	}

	public func waitForStartupSettled() async {
		guard !startupSettled else { return }
		await withCheckedContinuation { startupWaiters.append($0) }
	}

	private func settleStartup() {
		guard !startupSettled else { return }
		startupSettled = true
		let waiters = startupWaiters
		startupWaiters = []
		for waiter in waiters { waiter.resume() }
	}

	public func stopAppWork() {
		appWorkStopped = true
		snapshotPublisher?.stopWriting()
		// What is still running belongs to no round the App will show.
		generation &+= 1
		observedUsageRound = nil
		observedBootstrapRoundIDs.removeAll()
		activeRestore?.cancel()
		activeRefresh?.cancel()
		for operation in quotaOperations.values { operation.cancel() }
		cancelDeferredRefresh()
		pendingFullRefresh = PendingDesktopFullRefresh()
		activeFullWaiterIDs.removeAll()
		let waiters = fullRefreshWaiters
		fullRefreshWaiters.removeAll()
		waiters.values.forEach { $0.resume() }
	}

	/// Returns once nothing of the App's work is left: the withdrawn restore,
	/// round and quota actions have unwound with their callbacks, and a Widget
	/// write that had begun is complete. None starts again.
	@_spi(DesktopApp) public func finishAppWork() async {
		stopAppWork()
		let work = [activeRestore, activeRefresh].compactMap { $0 }
		let operations = Array(quotaOperations.values)
		for task in work { await task.value }
		for operation in operations { _ = await operation.value }
		await snapshotPublisher?.finishWriting()
	}

	/// The App has bound a publication; the first binding makes the model usable.
	private func markPublicationBound() {
		PerfTrace.mark(.publicationBound)
		if !modelUsableMarked {
			modelUsableMarked = true
			PerfTrace.mark(.modelUsable)
		}
	}

	/// Defers same-identity publications until every hold is released. An
	/// identity change is never held: old data must not stay visible. Each
	/// holdPublications() must be balanced by one releasePublications().
	public func holdPublications() {
		publicationHolds += 1
	}

	public func releasePublications() {
		publicationHolds = max(0, publicationHolds - 1)
		guard publicationHolds == 0, let prepared = heldPublication else { return }
		heldPublication = nil
		installServingPublication(prepared, releasingHold: true)
	}

	private func installServingPublication(_ prepared: DesktopServingSnapshotV2, releasingHold: Bool = false) {
		if publicationHolds > 0, let current = servingHeader?.generation {
			let new = prepared.header.generation
			if current.stateIdentity == new.stateIdentity, current.coreEpoch == new.coreEpoch,
				current.sessionEpoch == new.sessionEpoch, current.coreSchema == new.coreSchema,
				current.sessionSchema == new.sessionSchema {
				heldPublication = prepared
				return
			}
		}
		// Anything that reaches install arrived after a held publication and
		// supersedes it; releasing must never bring back an older identity.
		heldPublication = nil
		let installStarted = PerfTrace.begin()
		if let previous = servingHeader {
			let old = previous.generation
			let new = prepared.header.generation
			if old.stateIdentity != new.stateIdentity || old.coreEpoch != new.coreEpoch
				|| old.sessionEpoch != new.sessionEpoch || !DesktopServingGenerationV2.compatibleCoreSchema(stored: old.coreSchema, current: new.coreSchema)
				|| old.sessionSchema != new.sessionSchema {
				// Identity invalidation precedes date/fullness checks: even an
				// unusable replacement must not leave the old identity visible.
				update(\.servingHeader, nil)
				update(\.latestSnapshot, nil)
				if case .running = fullAttempt {
					update(\.state, .refreshing(previous: nil))
				} else {
					update(\.state, .uninitialized)
				}
			}
		}
		guard prepared.header.matchesCurrentDay(now: wallNow()) else {
			PerfTrace.mark(.servingSkip, PerfCount("reason", 1))
			return
		}
		if !prepared.header.sessionPrepared, let previous = servingHeader,
			previous.sessionPrepared, previous.matchesCurrentDay(now: wallNow()) {
			PerfTrace.mark(.servingSkip, PerfCount("reason", 2))
			return
		}
		update(\.servingHeader, prepared.header)
		let installed = installSubscription(prepared.payload.data.subscription, into: prepared.payload)
		let subscriptionChanged = latestSnapshot?.data.subscription != installed.data.subscription
		update(\.latestSnapshot, installed)
		switch fullAttempt {
		case .running:
			update(\.state, .refreshing(previous: installed))
		case let .failed(_, issue, _):
			// A late restore supplies display data, not a successful refresh.
			update(\.state, .degraded(previous: installed, issue: issue))
		case .idle, .succeeded:
			update(\.state, .ready(installed))
		}
		let publishFull: Bool
		if releasingHold, case .succeeded = fullAttempt { publishFull = true } else { publishFull = false }
		if snapshotPublisher != nil, publishFull || (subscriptionChanged && installed.data.subscription.projection.value != nil) {
			Task {
				guard latestSnapshot == installed else { return }
				await publishWidgetSnapshot(installed, collectsSessionScope: publishFull)
			}
		}
		PerfTrace.end(.servingInstall, since: installStarted)
		markPublicationBound()
		// P11's full-history end: the first bound publication whose usage and
		// session coverage are both complete.
		if PerfTrace.isEnabled, !coverageCompleteMarked, prepared.header.usageCoverage.state == "complete",
			prepared.header.sessionCoverage.state == "complete" {
			coverageCompleteMarked = true
			PerfTrace.mark(.publicationComplete)
		}
	}

	/// Runs only C9's quota probe and C10's alert delivery, without the full
	/// desktop snapshot refresh `refresh(...)` otherwise couples it to.
	///
	/// Codex PR #5 tenth review, P1: quota alerts were evaluated only as a
	/// side effect of `refresh(...)`, whose own background schedule
	/// (`AgentDeckApp.startPeriodicRefresh`) is gated on the separate,
	/// independently opt-in-and-off-by-default "Periodic refresh" General
	/// preference -- rescanning sessions/usage on every tick. A user who
	/// enables quota reading and alerts but leaves that unrelated preference
	/// untouched got no threshold or reset notifications until a manual
	/// refresh or relaunch. This lighter entry point lets a caller schedule
	/// alert evaluation on its own cadence, independent of that preference
	/// and without paying for a full snapshot rescan every tick.
	public func refreshQuotaAlertsOnly(manual: Bool) async {
		await requestQuotaRefresh(manual: manual)
	}

	public func requestQuotaRefresh(manual: Bool) async {
		await requestQuotaRefresh(source: manual ? .legacyManual : .periodic)
	}

	public func requestLocalQuotaRefresh() async {
		await requestQuotaRefresh(source: .localOnly)
	}

	/// The top-bar pointer and accessibility actions are the sole callers.
	@_spi(DesktopApp) public func requestExplicitManualRefresh() async {
		let operation = startQuotaOperation(makeQuotaIntent(.explicitManual), mode: .standalone)
		await withTaskCancellationHandler {
			await waitForFullRefresh(
				DesktopFullRefreshRequest(trigger: .manual, recentLimit: EmbeddedHelperRunner.defaultRecentLimit,
					includesSourceChange: false, bypassesAutomaticLimits: true, buttonQuota: operation.map { [$0] } ?? []),
				requiresFollowUp: true
			)
		} onCancel: { operation?.cancel() }
	}

	private func requestQuotaRefresh(source: DesktopQuotaRefreshIntent.Source) async {
		let intent = makeQuotaIntent(source)
		let operation = startQuotaOperation(intent, mode: .standalone)
		await withTaskCancellationHandler {
			_ = await operation?.value
		} onCancel: {
			if source != .periodic { operation?.cancel() }
		}
	}

	public func refresh(
		recentLimit: Int = EmbeddedHelperRunner.defaultRecentLimit,
		manualQuota: Bool = true
	) async {
		let trigger: DesktopFullRefreshTrigger = manualQuota ? .manual : .periodic
		await requestFullRefresh(trigger: trigger, recentLimit: recentLimit)
	}

	public func requestFullRefresh(
		trigger: DesktopFullRefreshTrigger,
		recentLimit: Int = EmbeddedHelperRunner.defaultRecentLimit
	) async {
		await waitForFullRefresh(
			DesktopFullRefreshRequest(trigger: trigger, recentLimit: recentLimit,
				includesSourceChange: trigger == .sourceChange, bypassesAutomaticLimits: trigger.bypassesAutomaticLimits,
				legacyQuota: trigger.quotaIsManual ? makeQuotaIntent(.legacyManual) : nil,
				periodicQuota: trigger.quotaIsManual ? nil : makeQuotaIntent(.periodic)),
			requiresFollowUp: trigger.requestsFollowUp
		)
	}

	/// Explicit settings refreshes keep their existing follow-up policy.
	@_spi(DesktopApp) public func requestSettingsRefresh(requiresFollowUp: Bool) async {
		await waitForFullRefresh(
			DesktopFullRefreshRequest(trigger: .periodic, recentLimit: EmbeddedHelperRunner.defaultRecentLimit,
				includesSourceChange: false, bypassesAutomaticLimits: true, periodicQuota: makeQuotaIntent(.periodic)),
			requiresFollowUp: requiresFollowUp
		)
	}

	private func waitForFullRefresh(_ request: DesktopFullRefreshRequest, requiresFollowUp: Bool) async {
		let id = UUID()
		await withTaskCancellationHandler {
			await withCheckedContinuation { waiter in
				guard !appWorkStopped, !Task.isCancelled else {
					waiter.resume()
					return
				}
				fullRefreshWaiters[id] = waiter
				if activeRefresh != nil, !requiresFollowUp {
					activeFullWaiterIDs.insert(id)
				} else {
					if request.includesSourceChange { PerfTrace.mark(.jobEnqueue) }
					pendingFullRefresh.waiterRequests[id] = request
					startPendingFullRefreshWhenDue()
				}
			}
		} onCancel: {
			Task { @MainActor [weak self] in self?.cancelFullRefreshWaiter(id) }
		}
	}

	private func cancelFullRefreshWaiter(_ id: UUID) {
		fullRefreshWaiters.removeValue(forKey: id)?.resume()
		activeFullWaiterIDs.remove(id)
		if pendingFullRefresh.waiterRequests.removeValue(forKey: id) != nil {
			startPendingFullRefreshWhenDue()
		}
	}

	/// Source notifications can arrive throughout a cooldown and need no waiter.
	@_spi(DesktopApp) public func enqueueAutomaticRefresh(trigger: DesktopFullRefreshTrigger, fromWatcher: Bool) {
		guard !appWorkStopped, trigger == .sourceChange || trigger == .wake else { return }
		if trigger == .sourceChange { PerfTrace.mark(.jobEnqueue) }
		pendingFullRefresh.mergeNotification(
			DesktopFullRefreshRequest(trigger: trigger, recentLimit: EmbeddedHelperRunner.defaultRecentLimit,
				includesSourceChange: trigger == .sourceChange, bypassesAutomaticLimits: false,
				periodicQuota: makeQuotaIntent(.periodic)),
			fromWatcher: fromWatcher
		)
		startPendingFullRefreshWhenDue()
	}

	@_spi(DesktopApp) public func cancelBackgroundRefresh() {
		pendingFullRefresh.watcherNotification = nil
		startPendingFullRefreshWhenDue()
	}

	@discardableResult
	private func startPendingFullRefreshWhenDue() -> Task<Void, Never>? {
		guard activeRefresh == nil, let request = takePendingFullRefreshWhenDue() else { return nil }
		let task = Task { [weak self] in
			guard let self else { return }
			await self.runFullRefresh(request)
		}
		activeRefresh = task
		return task
	}

	private func takePendingFullRefreshWhenDue() -> DesktopFullRefreshRequest? {
		guard !appWorkStopped else { return nil }
		guard let request = pendingFullRefresh.mergedRequest else {
			cancelDeferredRefresh()
			return nil
		}
		let now = refreshClock.now()
		let deadline = request.bypassesAutomaticLimits ? now
			: refreshTiming.deadline(includesSourceChange: request.includesSourceChange, now: now)
		if deadline <= now {
			cancelDeferredRefresh()
			activeFullWaiterIDs.formUnion(pendingFullRefresh.waiterRequests.keys)
			pendingFullRefresh = PendingDesktopFullRefresh()
			return request
		}
		// New writes during this interval share the existing deadline.
		guard deferredRefresh?.deadline != deadline else { return nil }
		cancelDeferredRefresh()
		deferredRefreshID &+= 1
		let id = deferredRefreshID
		let cancel = refreshClock.schedule(deadline) { [weak self] in
			guard let self, self.deferredRefresh?.id == id else { return nil }
			self.deferredRefresh = nil
			return self.startPendingFullRefreshWhenDue()
		}
		deferredRefresh = (deadline, id, cancel)
		return nil
	}

	private func cancelDeferredRefresh() {
		deferredRefresh?.cancel()
		deferredRefresh = nil
	}

	private func runFullRefresh(_ request: DesktopFullRefreshRequest) async {
		var next: DesktopFullRefreshRequest? = request
		while !Task.isCancelled, let request = next {
			refreshTiming.lastStart = refreshClock.now()
			await performFullRefresh(request)
			next = Task.isCancelled ? nil : takePendingFullRefreshWhenDue()
		}
		activeRefresh = nil
		let completedWaiterIDs = activeFullWaiterIDs
		activeFullWaiterIDs.removeAll()
		defer {
			for id in completedWaiterIDs { fullRefreshWaiters.removeValue(forKey: id)?.resume() }
		}
		guard !appWorkStopped, !Task.isCancelled else { return }
		fullAttemptTerminalHandler?()
	}

	private func installUsageObservation(_ terminal: DesktopUsageRoundTerminal) {
		// v1 has only the managed invocation's identity and cannot retire v2 IDs.
		if let id = terminal.roundID, !observedBootstrapRoundIDs.insert(id).inserted { return }
		observedUsageRound = terminal.observation
	}

	private func observingUsageRound<T: Sendable>(_ call: DesktopUsageRoundCall, generation: Int,
		operation: @MainActor () async throws -> T) async rethrows -> T {
		defer {
			if let terminal = call.take(), generation == self.generation, !Task.isCancelled, !appWorkStopped {
				installUsageObservation(terminal)
			}
		}
		return try await DesktopUsageRoundCall.$current.withValue(call, operation: operation)
	}

	private func performFullRefresh(_ request: DesktopFullRefreshRequest) async {
		if request.trigger == .sourceChange { PerfTrace.mark(.sourceProcessing) }
		generation &+= 1
		let currentGeneration = generation
		let usageRound = DesktopUsageRoundCall()
		update(\.observedUsageRound, nil)
		successResetToken &+= 1
		update(\.fullAttempt, .running(generation: currentGeneration))
		if !request.buttonQuota.isEmpty { explicitManualRefreshGeneration = currentGeneration }
		update(\.state, .refreshing(previous: latestSnapshot))
		update(\.scanProgress, .waiting)

		if let bootstrap = host as? any DesktopSnapshotBootstrapping {
			let quotaTask = Task { [weak self] in await self?.runRoundQuota(request, mode: .standalone) ?? [] }
			await performBootstrap(bootstrap, generation: currentGeneration, usageRound: usageRound)
			for result in await quotaTask.value {
				guard currentGeneration == generation, !Task.isCancelled else { return }
				await publishStandaloneQuota(result, retryEqual: false)
			}
			return
		}
		let quotaStarted = PerfTrace.begin()
		let quotaResults = await runRoundQuota(request, mode: .deferToFull(generation: currentGeneration))
		PerfTrace.end(.quota, since: quotaStarted)
		guard currentGeneration == generation, !Task.isCancelled else { return }

		do {
			let envelope = try await observingUsageRound(usageRound, generation: currentGeneration) {
				try await host.refresh(recentLimit: request.recentLimit) { [weak self] progress in
					Task { @MainActor in
						self?.publishProgress(progress, generation: currentGeneration)
					}
				}
			}
			guard currentGeneration == generation, !Task.isCancelled else { return }
			var installed = installSubscription(envelope.data.subscription, into: envelope)
			for result in quotaResults where quotaIntentIsCurrent(result.intent) {
				if let candidate = result.subscription, candidate.projection.value != nil {
					installed = installSubscription(candidate, into: installed, current: installed.data.subscription)
				}
			}
			await publishSuccess(installed, generation: currentGeneration)
		} catch is CancellationError {
			return
		} catch let error as HelperExecutionError {
			guard error != .cancelled else { return }
			publishFailure(.helper(error), generation: currentGeneration)
		} catch let error as DesktopWireError {
			publishFailure(.invalidWire(error), generation: currentGeneration)
		} catch {
			publishFailure(.unavailable, generation: currentGeneration)
		}
	}

	private enum BootstrapUpdate: Sendable {
		case progress(DesktopScanProgress)
		case publication(DesktopServingSnapshotV2)
	}

	private func performBootstrap(_ bootstrap: any DesktopSnapshotBootstrapping, generation: Int, usageRound: DesktopUsageRoundCall) async {
		// Consume callbacks in wire order and drain this round's events
		// before settling it. A queued preview cannot replace the verified
		// terminal snapshot, and progress cannot outlive App ownership.
		let (updates, sender) = AsyncStream<BootstrapUpdate>.makeStream()
		let applyUpdates = Task { @MainActor in
			for await update in updates {
				guard generation == self.generation, !self.appWorkStopped else { break }
				switch update {
				case let .progress(progress): acceptProgress(progress)
				case let .publication(snapshot): installServingPublication(snapshot)
				}
			}
		}
		let result: Result<DesktopServingSnapshotV2?, Error>
		do {
			let verified = try await observingUsageRound(usageRound, generation: generation) {
				try await bootstrap.bootstrapServingSnapshot(
					progress: { _ = sender.yield(.progress($0)) },
					publication: { _ = sender.yield(.publication($0)) }
				)
			}
			result = .success(verified)
		} catch {
			result = .failure(error)
		}
		sender.finish()
		await applyUpdates.value
		guard generation == self.generation, !Task.isCancelled, !appWorkStopped else { return }

		do {
			guard let verified = try result.get() else {
				// A new helper can join a compatible old worker before any
				// cache exists. Reuse the first-read error and retry surface.
				if latestSnapshot == nil {
					update(\.scanProgress, nil)
					publishFailure(.unavailable, generation: generation)
				} else {
					endUnconfirmedBootstrap()
				}
				return
			}
			installServingPublication(verified)
			// A same-day narrow or held final publication can leave a
			// compatible wider view visible until it is ready to be replaced.
			if verified.header.matchesCurrentDay(now: wallNow()), let envelope = latestSnapshot,
				servingHeader?.generation.coreSchema == verified.header.generation.coreSchema {
				await publishSuccess(envelope, generation: generation)
			} else {
				update(\.scanProgress, nil)
				publishFailure(.unavailable, generation: generation)
			}
		} catch is CancellationError {
			endUnconfirmedBootstrap()
		} catch HelperExecutionError.cancelled {
			endUnconfirmedBootstrap()
		} catch is DesktopBootstrapPublicationFailure {
			update(\.scanProgress, nil)
			publishFailure(.unavailable, generation: generation)
		} catch {
			publishFailure(.helper((error as? HelperExecutionError) ?? .malformedOutput), generation: generation)
		}
	}

	private func endUnconfirmedBootstrap() {
		update(\.scanProgress, nil)
		update(\.fullAttempt, .idle)
		update(\.state, latestSnapshot.map { .ready($0) } ?? .uninitialized)
	}

	/// The ordinary sources of one round run one after the other: the second
	/// sees what the first committed instead of meeting its query.
	private func runRoundQuota(_ request: DesktopFullRefreshRequest, mode: QuotaPublicationMode) async -> [QuotaOperationResult] {
		let started = refreshClock.now()
		let ordinary = [request.legacyQuota, request.periodicQuota].compactMap { $0?.startingRound(at: started) }
		var results: [QuotaOperationResult] = []
		for intent in ordinary {
			if let operation = startQuotaOperation(intent, mode: mode) { results.append(await operation.value) }
		}
		for operation in request.buttonQuota { results.append(await operation.value) }
		return results
	}

	private func makeQuotaIntent(_ source: DesktopQuotaRefreshIntent.Source) -> DesktopQuotaRefreshIntent {
		quotaOperationSequence &+= 1
		return DesktopQuotaRefreshIntent(actionID: QuotaOperationID(rawValue: quotaOperationSequence), source: source,
			deadline: refreshClock.now().advanced(by: DesktopQuotaRefreshIntent.budget),
			stateIdentity: servingHeader?.generation.stateIdentity,
			coreEpoch: servingHeader?.generation.coreEpoch ?? latestSnapshot?.data.subscription.projection.value?.coreEpoch)
	}

	/// Whether results of this action still belong to what the App shows. The
	/// deadline limits starting and waiting only: what the helper committed in
	/// time is not dropped because reading it back took longer.
	private func quotaIntentIsCurrent(_ intent: DesktopQuotaRefreshIntent) -> Bool {
		guard !appWorkStopped, !Task.isCancelled else { return false }
		if let identity = intent.stateIdentity, identity != servingHeader?.generation.stateIdentity { return false }
		let epoch = servingHeader?.generation.coreEpoch ?? latestSnapshot?.data.subscription.projection.value?.coreEpoch
		return intent.coreEpoch == nil || intent.coreEpoch == epoch
	}

	private func startQuotaOperation(
		_ intent: DesktopQuotaRefreshIntent,
		mode: QuotaPublicationMode
	) -> Task<QuotaOperationResult, Never>? {
		guard quotaRefresher != nil, quotaIntentIsCurrent(intent), refreshClock.now() < intent.deadline else { return nil }
		if intent.source == .periodic, let active = activePeriodicQuota, quotaIntentIsCurrent(active),
			active.stateIdentity == intent.stateIdentity, active.coreEpoch == intent.coreEpoch {
			return quotaOperations[active.actionID]
		}
		let id = intent.actionID
		let task = Task { @MainActor [weak self] in
			guard let self else { return QuotaOperationResult(intent: intent, subscription: nil) }
			defer {
				self.quotaOperations[id] = nil
				if self.quotaOperations.isEmpty { self.offeredQuotaAlertIDs.removeAll() }
				if self.activePeriodicQuota?.actionID == id { self.activePeriodicQuota = nil }
			}
			return await self.performQuotaOperation(intent, mode: mode)
		}
		quotaOperations[id] = task
		if intent.source == .periodic { activePeriodicQuota = intent }
		return task
	}

	private func performQuotaOperation(
		_ intent: DesktopQuotaRefreshIntent,
		mode: QuotaPublicationMode
	) async -> QuotaOperationResult {
		let unavailable = QuotaOperationResult(intent: intent, subscription: nil)
		guard let quotaRefresher, quotaIntentIsCurrent(intent) else { return unavailable }
		let alerts = await quotaRefresher.refreshQuota(intent: intent)
		guard quotaIntentIsCurrent(intent) else { return unavailable }
		await deliverQuotaAlerts(alerts, acknowledgingTo: quotaRefresher)
		guard quotaIntentIsCurrent(intent) else { return unavailable }
		let subscription = await quotaRefresher.fetchSubscription()
		guard quotaIntentIsCurrent(intent) else { return unavailable }
		let result = QuotaOperationResult(intent: intent, subscription: subscription)
		switch mode {
		case .standalone: await publishStandaloneQuota(result)
		case .deferToFull:
			// Local eligibility and committed invalidation can withdraw an
			// older card immediately while other sections are still scanning.
			if let subscription, subscription.projection.value != nil,
				subscription.clients.contains(where: {
					$0.client == "antigravity" && (!$0.applicable || $0.quotaContext.value != nil || $0.failure == .probeDisabled)
				}) || subscription.selectedClients?.contains("antigravity") == false &&
					latestSnapshot?.data.subscription.clients.contains(where: { $0.client == "antigravity" }) == true {
				await publishStandaloneQuota(result)
			}
		}
		return result
	}

	private func deliverQuotaAlerts(_ alerts: [DesktopQuotaAlertV1], acknowledgingTo quotaRefresher: any DesktopQuotaRefreshing) async {
		guard let alertDeliverer else { return }
		let offered = alerts.filter { offeredQuotaAlertIDs.insert($0.id).inserted }
		guard !offered.isEmpty else { return }
		let delivered = await alertDeliverer.deliver(offered)
		// A refused alert stays due and may be offered again.
		offeredQuotaAlertIDs.subtract(Set(offered.map(\.id)).subtracting(delivered))
		// A shown alert is acknowledged even when its action has ended by now;
		// otherwise the next refresh shows it again.
		await Task { await quotaRefresher.acknowledgeQuotaAlerts(ids: delivered) }.value
	}

	private func installSubscription(_ candidate: DesktopSubscriptionSnapshotV1, into envelope: DesktopWireEnvelopeV1,
	                                 current: DesktopSubscriptionSnapshotV1? = nil) -> DesktopWireEnvelopeV1 {
		let installed = current ?? latestSnapshot?.data.subscription
		let previous = installed?.projection.value
		let accept: Bool
		if let key = candidate.projection.value {
			if let epoch = servingHeader?.generation.coreEpoch, epoch != key.coreEpoch {
				accept = false
			} else if let previous {
				if key.coreEpoch != previous.coreEpoch {
					accept = servingHeader?.generation.coreEpoch == key.coreEpoch
				} else {
					accept = key.revision > previous.revision || (key.revision == previous.revision
						&& key.boot == previous.boot && key.mono > previous.mono)
				}
			} else { accept = true }
		} else {
			accept = previous == nil
		}
		return envelope.replacingSubscription(accept ? candidate : installed ?? .unavailable)
	}

	private func publishStandaloneQuota(_ result: QuotaOperationResult, retryEqual: Bool = true) async {
		guard quotaIntentIsCurrent(result.intent), let subscription = result.subscription,
			let baseline = latestSnapshot
		else { return }
		let updated = installSubscription(subscription, into: baseline)
		guard updated != baseline else {
			// A rejected older response isn't a retry. An equal response can
			// finish a write that failed after the menu data was installed.
			if retryEqual, subscription == baseline.data.subscription {
				switch widgetPublication {
				case .failedBeforeCommit, .indeterminateAfterCommit:
					await publishWidgetSnapshot(baseline, collectsSessionScope: false)
				default: break
				}
			}
			return
		}
		update(\.latestSnapshot, updated)
		switch state {
		case .ready:
			update(\.state, .ready(updated))
		case let .degraded(_, issue):
			update(\.state, .degraded(previous: updated, issue: issue))
		case .refreshing:
			update(\.state, .refreshing(previous: updated))
		case .uninitialized:
			return
		}
		// A quota-only update keeps the session-scope batch already published.
		await publishWidgetSnapshot(updated, collectsSessionScope: false)
	}

	private func publishProgress(_ progress: DesktopScanProgress, generation: Int) {
		guard generation == self.generation else {
			return
		}
		switch state {
		case .refreshing:
			break
		case .degraded where progress.stage == .completed:
			break
		default:
			return
		}
		acceptProgress(progress)
	}

	private func acceptProgress(_ progress: DesktopScanProgress) {
		// The synthetic .waiting seed is reported by DesktopSnapshotRefreshing's
		// default extension through an unawaited Task, so it can arrive at any
		// point relative to the refresh's own completion — including after a
		// fast failure has already cleared it (see publishFailure). It never
		// carries information beyond the seed refresh() already set directly,
		// so it is never worth accepting, early or late.
		guard progress.stage != .waiting else { return }
		if let current = scanProgress, progress.sequence < current.sequence {
			return
		}
		update(\.scanProgress, progress)
	}

	private func publishSuccess(_ envelope: DesktopWireEnvelopeV1, generation: Int) async {
		guard generation == self.generation else {
			return
		}

		update(\.latestSnapshot, envelope)
		update(\.scanProgress, nil)
		update(\.state, .ready(envelope))
		markPublicationBound()
		refreshTiming.recordSuccess()
		update(\.fullAttempt, .succeeded(generation: generation, completedAt: wallNow()))
		await publishWidgetSnapshot(envelope)
		scheduleSuccessReset(generation: generation)
	}

	private func publishWidgetSnapshot(_ envelope: DesktopWireEnvelopeV1, collectsSessionScope: Bool = true) async {
		guard !appWorkStopped else { return }
		guard let snapshotPublisher else {
			widgetPublicationGeneration &+= 1
			widgetPublication = .failedBeforeCommit(generation: widgetPublicationGeneration, issue: .storageUnavailable)
			return
		}
		let summary = collectsSessionScope
			? await widgetSessionScopeSummary(for: envelope, publisher: snapshotPublisher)
			: await snapshotPublisher.lastSessionScopeSummary() ?? .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)
		// A completed batch can finish the same source publication after
		// an independent quota update. Use that newer quota section. An
		// older standalone write or older source publication has no claim.
		guard !appWorkStopped, let current = latestSnapshot,
			current == (collectsSessionScope ? envelope.replacingSubscription(current.data.subscription) : envelope)
		else { return }
		widgetPublicationGeneration &+= 1
		let publicationGeneration = widgetPublicationGeneration
		let result = await snapshotPublisher.publish(
			AppGroupDesktopSnapshotV1(envelope: current, sessionScopeSummary: summary),
			generation: publicationGeneration
		)
		guard publicationGeneration == widgetPublicationGeneration else { return }
		switch result {
		case let .published(affectedKinds):
			widgetPublication = .succeeded(generation: publicationGeneration, affectedKinds: affectedKinds)
		case .superseded:
			break
		case let .failedBeforeCommit(_, issue):
			widgetPublication = .failedBeforeCommit(generation: publicationGeneration, issue: issue)
		case let .indeterminateAfterCommit(_, issue):
			widgetPublication = .indeterminateAfterCommit(generation: publicationGeneration, issue: issue)
		}
	}

	/// The session-scope summaries this publication carries. Their scope is the
	/// confirmed persistent default the publication reports — never the
	/// Popover's temporary choice, which is not an input here. Without a
	/// complete new batch the previous accepted set is kept whole, marked
	/// stale, so a saved but unpublished default never relabels old numbers;
	/// with none, the reason is published as unavailable.
	private func widgetSessionScopeSummary(
		for envelope: DesktopWireEnvelopeV1,
		publisher: WidgetSnapshotPublisher
	) async -> AppGroupSessionScopeSummarySetV1 {
		let outcome: WidgetSessionScopeBatchOutcome
		if let sessionScopeCollector {
			let defaults = envelope.data.sessionScopeView.view?.default ?? .unconfirmed
			// A publication held while the surface draws is still the bootstrap's
			// last one: the batch handed over with it is the committed state a
			// read made now would answer from.
			let delivered = heldPublication?.header.publicationID ?? servingHeader?.publicationID
			let collected = await sessionScopeCollector.collectWithViews(default: defaults, publication: delivered)
			outcome = collected.outcome
			if case .accepted = outcome, let current = latestSnapshot,
				current == envelope.replacingSubscription(current.data.subscription),
				delivered == (heldPublication?.header.publicationID ?? servingHeader?.publicationID) {
				sessionScopeBatch = (servingHeader?.publicationID ?? envelope.data.generatedAt, collected.views)
			}
		} else {
			outcome = .rejected(reason: AppGroupSessionScopeSummaryReason.summaryUnavailable)
		}
		switch outcome {
		case let .accepted(set):
			return set
		case let .rejected(reason):
			if let previous = await publisher.retainedSessionScopeSummary() {
				return previous.retained(reason: reason)
			}
			return .unavailable(reason)
		}
	}

	private func publishFailure(_ issue: DesktopRefreshIssue, generation: Int) {
		guard generation == self.generation else {
			return
		}
		if PerfTrace.isEnabled {
			let code: Int64 = switch issue {
			case .helper: 1
			case .invalidWire: 2
			case .storageUnavailable: 3
			case .unavailable: 4
			}
			// Helper failures add their kind and exit status; integers only.
			var helperKind: Int64 = 0
			var exitStatus: Int64 = 0
			if case let .helper(error) = issue {
				switch error {
				case .missingEmbeddedHelper: helperKind = 1
				case .invalidRecentLimit: helperKind = 2
				case .launchFailed: helperKind = 3
				case .timedOut: helperKind = 4
				case .cancelled: helperKind = 5
				case let .nonZeroExit(status): helperKind = 6; exitStatus = Int64(status)
				case .outputLimitExceeded: helperKind = 7
				case .malformedOutput: helperKind = 8
				case .stateBusy: helperKind = 9
				}
			}
			PerfTrace.mark(.refreshFailed, PerfCount("issue", code), PerfCount("helper_kind", helperKind),
				PerfCount("exit_status", exitStatus))
		}
		refreshTiming.recordFailure(at: refreshClock.now())
		update(\.fullAttempt, .failed(generation: generation, issue: issue, completedAt: wallNow()))
		update(\.state, .degraded(previous: latestSnapshot, issue: issue))
		// A retained terminal progress report (e.g. completed with a domain
		// marked failed) is meaningful and the menu bar displays it alongside
		// the failure. Only the synthetic seed set at refresh start — meaning
		// the helper never reported real progress before failing — is stale.
		if scanProgress == .waiting {
			update(\.scanProgress, nil)
		}
	}

	private func scheduleSuccessReset(generation: Int) {
		successResetToken &+= 1
		let token = successResetToken
		DispatchQueue.main.asyncAfter(deadline: .now() + 1.6) { [weak self] in
			guard let self, self.successResetToken == token else { return }
			if case let .succeeded(currentGeneration, _) = self.fullAttempt,
				currentGeneration == generation
			{
				self.update(\.fullAttempt, .idle)
			}
		}
	}
}

private func waitForExit(_ running: RunningProcess, timeout: Duration) async throws -> Int32 {
    try await withThrowingTaskGroup(of: Int32.self) { group in
        group.addTask {
            await running.waitForTermination()
        }
        group.addTask {
            try await Task.sleep(for: timeout)
            throw HelperExecutionError.timedOut
        }

        defer { group.cancelAll() }
        do {
            guard let result = try await group.next() else {
                throw HelperExecutionError.launchFailed
            }
            return result
        } catch {
            running.terminate()
            throw error
        }
    }
}

private final class RunningProcess: @unchecked Sendable {
    private let process: Process
    private let lock = NSLock()

    init(_ process: Process) {
        self.process = process
    }

    func waitForTermination() async -> Int32 {
        await withCheckedContinuation { continuation in
            lock.lock()
            if !process.isRunning {
                let exitStatus = process.terminationStatus
                lock.unlock()
                continuation.resume(returning: exitStatus)
                return
            }
            process.terminationHandler = { finishedProcess in
                continuation.resume(returning: finishedProcess.terminationStatus)
            }
            lock.unlock()
        }
    }

    func terminate() {
        lock.lock()
        defer { lock.unlock() }
        if process.isRunning {
            process.terminate()
        }
    }
}

private final class BoundedData: @unchecked Sendable {
	private let round = DesktopUsageRoundCall.current
    private let maximumBytes: Int
    private let lock = NSLock()
    private var storage = Data()
    private var truncated = false

    init(maximumBytes: Int) {
        self.maximumBytes = maximumBytes
    }

    func append(_ data: Data) {
        lock.lock()
        defer { lock.unlock() }

        let remaining = max(0, maximumBytes - storage.count)
        if remaining > 0 {
            storage.append(data.prefix(remaining))
        }
        if data.count > remaining {
            truncated = true
			round?.discard()
        }
    }

    var value: Data {
        lock.lock()
        defer { lock.unlock() }
        return storage
    }

    var wasTruncated: Bool {
        lock.lock()
        defer { lock.unlock() }
        return truncated
    }
}

private final class BoundedLines: @unchecked Sendable {
	// Bootstrap may settle before the process returns its truncation flags.
	private let round = DesktopUsageRoundCall.current
	private let maximumLineBytes: Int
	private let maximumLines: Int
	private let lock = NSLock()
	private var storage = [Data]()
	private var current = Data()
	private var byteCount = 0
	private var truncated = false
	private var discardingLine = false
	private let onLine: @Sendable (Data) -> Void

	init(maximumLineBytes: Int, maximumLines: Int, onLine: @escaping @Sendable (Data) -> Void = { _ in }) {
		self.maximumLineBytes = maximumLineBytes
		self.maximumLines = maximumLines
		self.onLine = onLine
	}

	func append(_ data: Data) {
		lock.lock()
		defer { lock.unlock() }
		byteCount += data.count
		for byte in data {
			if byte == 0x0A {
				finishCurrentLine()
				continue
			}
			guard !discardingLine else { continue }
			guard current.count < maximumLineBytes else {
				truncated = true
				round?.discard()
				discardingLine = true
				current.removeAll(keepingCapacity: false)
				continue
			}
			current.append(byte)
		}
	}

	func finish() {
		lock.lock()
		defer { lock.unlock() }
		if !current.isEmpty || discardingLine {
			round?.discard()
			finishCurrentLine()
		}
	}

	private func finishCurrentLine() {
		defer {
			current.removeAll(keepingCapacity: true)
			discardingLine = false
		}
		guard !discardingLine, !current.isEmpty else { return }
		// Zero opts into callback-only streaming. Long bootstrap jobs retain no
		// historical publications or progress lines in this transport buffer.
		if maximumLines == 0 { onLine(current); return }
		guard storage.count < maximumLines else {
			truncated = true
			return
		}
		storage.append(current)
		onLine(current)
	}

	var lines: [Data] {
		lock.lock()
		defer { lock.unlock() }
		return storage
	}

	var totalBytes: Int {
		lock.lock()
		defer { lock.unlock() }
		return byteCount
	}

	var wasTruncated: Bool {
		lock.lock()
		defer { lock.unlock() }
		return truncated
	}
}

/// One actual main refresh owns exactly one managed scan. Task-local scope
/// carries the invocation through existing host protocols without changing
/// callers or starting a second helper. Only its owner consumes the result.
private final class DesktopUsageRoundCall: @unchecked Sendable {
	@TaskLocal static var current: DesktopUsageRoundCall?
	private let lock = NSLock()
	private var claimed = false
	private var settled = false
	private var discarded = false
	private var terminal: DesktopUsageRoundTerminal?

	static func claim(paired: Bool) -> DesktopUsageRoundCall? {
		guard let call = current else { return nil }
		return call.lock.withLock {
			guard paired, !call.claimed, !call.settled else { call.discarded = true; return nil }
			call.claimed = true
			return call
		}
	}

	func discard() {
		lock.withLock { if !settled { discarded = true } }
	}

	func settle(_ value: DesktopUsageRoundTerminal?) {
		lock.withLock {
			guard !settled else { return }
			settled = true
			if !discarded { terminal = value }
		}
	}

	func take() -> DesktopUsageRoundTerminal? {
		lock.withLock {
			settled = true
			defer { terminal = nil }
			return discarded ? nil : terminal
		}
	}
}
