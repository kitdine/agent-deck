import AppKit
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

    var isHeld: Bool { mutex.withLock { descriptor >= 0 } }
    func checkOpen() throws {
        try mutex.withLock { if stopped { throw HelperExecutionError.cancelled } }
    }
    func install(_ fd: Int32) throws {
        try mutex.withLock {
            guard !stopped else { Darwin.close(fd); throw HelperExecutionError.cancelled }
            descriptor = fd
        }
    }
    func release(stop: Bool = false) {
        mutex.withLock {
            if stop { stopped = true }
            if descriptor >= 0 { Darwin.close(descriptor); descriptor = -1 }
        }
    }
    deinit { release() }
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
    private let process: any EmbeddedHelperProcess
    private let environment: [String: String]
    private let ownershipSession: NativeOwnershipSession
    private let quotaDirectory = OSAllocatedUnfairLock<URL?>(initialState: nil)

    fileprivate var lastQuotaDirectory: URL? { quotaDirectory.withLock { $0 } }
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
        self.process = process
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
        let resolved = try await ownershipSession.resolve(endingAt: deadline, query: { try await stateLocation(timeout: timeout) },
                                                          migrate: {
                                                              guard allowStateMigration else { throw HelperExecutionError.stateBusy }
                                                              try await migrateState(timeout: Self.stateMigrationTimeout)
                                                          })
        quotaDirectory.withLock { $0 = resolved }
        return resolved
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

    /// The shutdown coordinator can await child reaping before closing ownership.
    public func stopResidentReads() async {
        guard let residentReads else { return }
        residentReads.seal()
        await residentReads.session.stop()
    }

    public func closeOwnershipSession() {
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
			let resolved = try await ownershipSession.resolve(query: {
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
			quotaDirectory.withLock { $0 = resolved }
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
	func runSessionOriginCommand(_ arguments: [String]) async -> DesktopOriginHelperRun {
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
				timeout: timeout
			)
		} catch {
			return .indeterminate
		}
		guard !output.stdoutTruncated, !output.stderrTruncated else { return .indeterminate }
		if output.exitStatus == 0 { return .succeeded(stdout: output.stdout) }
		guard let failure = SessionOriginDecoding.error(output.stderr) else { return .indeterminate }
		return .failed(code: failure.code, currentRevision: failure.currentRevision)
	}

	/// Returns as soon as the stream's terminal line reports a completed round.
	/// The helper may still be running then: it follows that line with the
	/// default scope's Widget batch for the last publication, which reaches
	/// the Widget collector through `widgetSessionScopeDelivered` instead of a
	/// second helper. A round that did not complete is reported, as before,
	/// when the helper has exited.
	public func bootstrapServingSnapshot(
		progress: @escaping @Sendable (DesktopScanProgress) -> Void,
		publication: @escaping @Sendable (DesktopServingSnapshotV2) -> Void
	) async throws -> DesktopServingSnapshotV2? {
		_ = try await resolveStateRoot()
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
									capture.install(prepared)
									publication(prepared)
								case "progress":
									let event = try JSONDecoder().decode(DesktopBootstrapProgress.self, from: line)
									capture.noteProgress(event.data)
									progress(event.data)
								case "terminal":
									if round != nil { capture.noteTerminal(DesktopUsageRoundTerminal.decode(line, bootstrap: true)) }
									guard let event = try? JSONDecoder().decode(DesktopBootstrapTerminal.self, from: line),
										event.data.usage.state == "completed", event.data.session.state == "completed"
									else { break }
									capture.finish()
									if capture.isComplete, let latest = capture.latest {
										delivered.expect(token, publication: latest.header.publicationID)
										settlement.resume(.success(latest), observation: capture.observation(exitStatus: 0, stderr: Data()))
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
				let observation = output.stdoutLineTruncated || output.stderrTruncated || Task.isCancelled ? nil
					: capture.observation(exitStatus: output.exitStatus, stderr: output.stderr)
				guard output.exitStatus == 0 else {
					settlement.resume(.failure(HelperExecutionError.nonZeroExit(output.exitStatus)), observation: observation)
					return
				}
				guard !output.stdoutLineTruncated, !output.stderrTruncated, capture.isComplete,
					let latest = capture.latest
				else {
					settlement.resume(.failure(HelperExecutionError.malformedOutput), observation: observation)
					return
				}
				settlement.resume(.success(latest), observation: observation)
			} catch {
				settlement.resume(.failure(error))
			}
		}
		return try await withTaskCancellationHandler {
			try await withCheckedThrowingContinuation { settlement.install($0) }
		} onCancel: {
			run.cancel()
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
				timeout: timeout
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
    fileprivate let runner: EmbeddedHelperRunner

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
	struct Part: Decodable { let state: String }
	struct Result: Decodable { let usage: Part; let session: Part }
	let data: Result
}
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
	private var continuation: CheckedContinuation<DesktopServingSnapshotV2?, Error>?
	private var result: Result<DesktopServingSnapshotV2?, Error>?
	private var settled = false

	func install(_ continuation: CheckedContinuation<DesktopServingSnapshotV2?, Error>) {
		lock.lock()
		if let result {
			lock.unlock()
			continuation.resume(with: result)
			return
		}
		self.continuation = continuation
		lock.unlock()
	}

	func resume(_ result: Result<DesktopServingSnapshotV2?, Error>, observation: DesktopUsageRoundTerminal? = nil) {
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
	private var terminal = false
	private var failed = false
	private var pending: DesktopUsageRoundTerminal?
	private var lastProgress: DesktopScanProgress?
	private var sawTerminal = false
	private var invalidObservation = false

	func install(_ value: DesktopServingSnapshotV2) {
		lock.withLock {
			if sawTerminal { invalidObservation = true }
			self.value = value
		}
	}

	func noteProgress(_ progress: DesktopScanProgress) {
		lock.withLock {
			if sawTerminal || lastProgress?.stage == .completed || lastProgress.map({ $0.sequence >= progress.sequence }) == true {
				invalidObservation = true
			}
			lastProgress = progress
		}
	}

	func noteTerminal(_ candidate: DesktopUsageRoundTerminal?) {
		lock.withLock {
			if sawTerminal { invalidObservation = true }
			sawTerminal = true
			pending = candidate
		}
	}

	func noteBatch() {
		lock.withLock {
			if !terminal { invalidObservation = true }
		}
	}

	func observation(exitStatus: Int32, stderr: Data) -> DesktopUsageRoundTerminal? {
		lock.withLock {
			guard !failed, !invalidObservation, let pending, pending.matchesExit(exitStatus, stderr: stderr) else { return nil }
			if let progress = lastProgress {
				guard progress.stage == .completed, progress.usage.state == "completed",
					progress.session.state == (pending.sessionFailure == nil ? "completed" : "failed")
				else { return nil }
			}
			return pending
		}
	}
	func finish() { lock.lock(); defer { lock.unlock() }; terminal = true }
	func fail() { lock.lock(); defer { lock.unlock() }; failed = true }
	var latest: DesktopServingSnapshotV2? { lock.lock(); defer { lock.unlock() }; return value }
	var isComplete: Bool { lock.lock(); defer { lock.unlock() }; return terminal && !failed }
}

@MainActor
public protocol DesktopSnapshotBootstrapping {
	func readServingSnapshot() async throws -> DesktopServingSnapshotV2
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
		let _: DesktopQuotaTransportOutcome<DesktopQuotaAlertsAckResultV1> = await runQuotaCommand(arguments)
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
		await runQuotaCommand(["desktop", "quota-settings"] + arguments)
	}

	public func setQuotaStatusLine(enabled: Bool) async -> DesktopQuotaTransportOutcome<DesktopQuotaStatusLineResultV1> {
		await runQuotaCommand(["desktop", "quota-statusline", enabled ? "enable" : "disable"])
	}

	public func setQuotaStatusLine(client: String, enabled: Bool) async -> DesktopQuotaTransportOutcome<DesktopQuotaStatusLineResultV1> {
		guard client == "claude" || client == "antigravity" else { return .undecodable }
		return await runQuotaCommand(["desktop", "quota-statusline", enabled ? "enable" : "disable", "--client", client])
	}

	func runQuotaCommand<Value: Codable & Equatable & Sendable>(
		_ subcommand: [String],
		requestTimeout: Duration? = nil,
		allowStateMigration: Bool = true,
		intent: DesktopQuotaRefreshIntent? = nil
	) async -> DesktopQuotaTransportOutcome<Value> {
		let executableURL: URL
		do {
			executableURL = try embeddedHelperURL()
            _ = try await resolveStateRoot(allowStateMigration: allowStateMigration, endingAt: intent?.deadline)
		} catch {
			return .undecodable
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
				timeout: limit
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
		await runQuotaCommand(["telemetry", "enable"] + (writeCodexConfig ? ["--write-codex-config"] : []))
	}

	public func disableTelemetryReceiver() async -> DesktopQuotaTransportOutcome<DesktopTelemetryReceiverResultV1> {
		await runQuotaCommand(["telemetry", "disable"])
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
	var readOrder: UInt64? = nil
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

/// The helper exports a verified directory identity, not a path. The path
/// comes from the runner's existing ownership resolution and is checked again
/// on the descriptor used to read/write the receipt.
private enum NativeQuotaWithdrawalFile {
	static let name = "quota-withdrawals-v1.json"
	static let lockName = "quota-withdrawals-v1.lock"
	enum ReceiptError: Error { case damaged, unsupported }

	struct Boundary: Codable, Equatable {
		let generation: Int64
		var sequence: Int64?
		var entireGeneration: Bool
		var operation: UInt64
		var keyResetAt: String? = nil
		var keyResetRevision: Int64? = nil
		var keyResetWriteCovered: Bool? = nil

		func forClient(_ client: String) -> Self {
			// Existing Antigravity files may contain the obsolete zero
			// fence. Retain the generation floor when reinterpreting it.
			guard client == "antigravity" else { return self }
			return Self(generation: generation, sequence: sequence == 0 ? nil : sequence,
				entireGeneration: false, operation: operation, keyResetAt: keyResetAt,
				keyResetRevision: keyResetRevision, keyResetWriteCovered: keyResetWriteCovered)
		}

		func rejects(_ candidateGeneration: Int64, _ candidateSequence: Int64) -> Bool {
			candidateGeneration < generation || candidateGeneration == generation &&
				(entireGeneration || candidateSequence <= (sequence ?? -1))
		}

		mutating func merge(_ other: Self) {
			if generation < other.generation { self = other }
			else if generation == other.generation {
				let advancesReset = other.keyResetAt != nil && (keyResetAt == nil ||
					(other.keyResetRevision ?? -1) > (keyResetRevision ?? -1) ||
					other.keyResetRevision == keyResetRevision && other.keyResetWriteCovered == true && keyResetWriteCovered != true)
				let strengthens = other.entireGeneration && !entireGeneration ||
					(other.sequence ?? -1) > (sequence ?? -1) ||
					advancesReset
				if let value = other.sequence { sequence = max(sequence ?? value, value) }
				entireGeneration = entireGeneration || other.entireGeneration
				if advancesReset {
					keyResetAt = other.keyResetAt
					keyResetRevision = other.keyResetRevision
					keyResetWriteCovered = other.keyResetWriteCovered
				}
				if strengthens { operation = max(operation, other.operation) }
			}
		}
	}

	struct Receipt: Codable, Equatable {
		var version = 1
		let rootInode: UInt64
		let epoch: Int64
		var clients: [String: Boundary] = [:]
	}

	static func identity(_ descriptor: Int32) -> (id: String, inode: UInt64)? {
		var info = stat()
		guard fstat(descriptor, &info) == 0, info.st_mode & 0o7777 == 0o700 else { return nil }
		// Go casts the signed Darwin device field to uint64.
		let device = UInt64(bitPattern: Int64(info.st_dev))
		return ("\(device):\(info.st_ino)", UInt64(info.st_ino))
	}

	static func open(_ url: URL, for root: String) throws -> AppGroupQuotaDirectory {
		let directory = try AppGroupQuotaDirectory(url)
		guard identity(directory.descriptor)?.id == root else { throw AppGroupSnapshotByteReadError.unsafeFile }
		return directory
	}

	static func load(_ directory: AppGroupQuotaDirectory, epoch: Int64) throws -> Receipt? {
		let bytes: Data
		do { bytes = try directory.read(name) }
		catch AppGroupSnapshotByteReadError.missing { return nil }
		let receipt = try JSONDecoder().decode(Receipt.self, from: bytes)
		guard receipt.version == 1 else { throw ReceiptError.unsupported }
		guard receipt.rootInode == identity(directory.descriptor)?.inode, receipt.epoch == epoch else { return nil }
		guard receipt.epoch >= 0, receipt.clients.allSatisfy({ client, boundary in
				DesktopSubscriptionClientV1.supportedClients.contains(client) && boundary.generation >= 0 &&
					(boundary.sequence ?? 0) >= 0 && (boundary.keyResetRevision ?? 0) >= 0
			})
		else { throw ReceiptError.damaged }
		return receipt
	}

	/// Writers merge under the root's own lock and publish a complete file.
	/// Failure is retried with the in-memory denial still in force.
	static func save(_ boundaries: [String: Boundary], to directory: AppGroupQuotaDirectory, epoch: Int64,
	                 repairing: Bool) throws {
		guard let identity = identity(directory.descriptor) else { throw AppGroupSnapshotByteReadError.unsafeFile }
		let lock = openat(directory.descriptor, lockName, O_RDWR | O_CREAT | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK, mode_t(0o600))
		guard lock >= 0 else { throw AppGroupSnapshotByteReadError.unreadable }
		defer { close(lock) }
		var info = stat()
		guard fstat(lock, &info) == 0, AppGroupQuotaDirectory.isPrivate(info, S_IFREG), info.st_nlink == 1,
			flock(lock, LOCK_EX | LOCK_NB) == 0
		else { throw AppGroupSnapshotByteReadError.unreadable }
		let previous: Receipt?
		do { previous = try load(directory, epoch: epoch) }
		catch is DecodingError where repairing { previous = nil }
		catch ReceiptError.damaged where repairing { previous = nil }
		var receipt = previous ?? Receipt(rootInode: identity.inode, epoch: epoch)
		for (client, boundary) in receipt.clients { receipt.clients[client] = boundary.forClient(client) }
		receipt.clients.merge(boundaries) { current, next in
			var merged = current
			merged.merge(next)
			return merged
		}
		guard receipt != previous else { return }
		let bytes = try JSONEncoder().encode(receipt)
		let temporary = ".quota-withdrawals-\(UUID().uuidString)"
		let fd = openat(directory.descriptor, temporary, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, mode_t(0o600))
		guard fd >= 0 else { throw AppGroupSnapshotByteReadError.unreadable }
		defer { close(fd); unlinkat(directory.descriptor, temporary, 0) }
		try bytes.withUnsafeBytes { buffer in
			var offset = 0
			while offset < buffer.count {
				let count = Darwin.write(fd, buffer.baseAddress!.advanced(by: offset), buffer.count - offset)
				if count < 0, errno == EINTR { continue }
				guard count > 0 else { throw AppGroupSnapshotByteReadError.unreadable }
				offset += count
			}
		}
		guard fchmod(fd, 0o600) == 0, fsync(fd) == 0, renameat(directory.descriptor, temporary, directory.descriptor, name) == 0,
			fsync(directory.descriptor) == 0, try load(directory, epoch: epoch) == receipt
		else { throw AppGroupSnapshotByteReadError.unreadable }
	}
}

private extension DesktopSubscriptionClientV1 {
	/// The wire DTO's stored properties are immutable outside DesktopWire.
	/// Re-project only when withholding evidence, using the existing decoder
	/// to keep window keys and nullable fields valid.
	func withholdingQuotaIdentity(retainingReadingsFrom previous: Self? = nil) -> Self? {
		let retained: [DesktopSubscriptionWindowV1]
		if let previous {
			guard previous.delivery?.kind == .snapshot, previous.delivery?.generation == delivery?.generation else { return nil }
			// Compare observations alone. A plan or display mark can change
			// while a window still carries the same admitted reading.
			retained = windows.filter { window in
				window.observedAt != nil && window.source != nil && previous.windows.contains {
					$0.key == window.key && $0.source == window.source && $0.observedAt == window.observedAt &&
						$0.usedPercent == window.usedPercent && $0.remainingAmount == window.remainingAmount &&
						$0.resetsAt == window.resetsAt && $0.windowMinutes == window.windowMinutes &&
						$0.poolKey == window.poolKey && $0.precisionPP == window.precisionPP
				}
			}
			guard !retained.isEmpty else { return nil }
		} else {
			retained = windows
		}
		let hidesWindows = retained.count != windows.count
		let retainedKeys = Set(retained.map(\.key))
		return changingQuotaFields { fields in
			Self.removeQuotaIdentity(from: &fields)
			if var windows = fields["windows"] as? [[String: Any]] {
				if hidesWindows {
					windows = windows.filter { ($0["key"] as? String).map(retainedKeys.contains) == true }
				}
				for index in windows.indices {
					if var display = windows[index]["display"] as? [String: Any] {
						display["attributed"] = false
						windows[index]["display"] = display
					}
				}
				fields["windows"] = windows
			}
			if hidesWindows {
				// The withheld sibling must not set the card's last read,
				// tightest window, or expiry summary.
				let latest = retained.max {
					($0.observedAt.flatMap(AppGroupQuotaClient.timestamp) ?? .distantPast) <
						($1.observedAt.flatMap(AppGroupQuotaClient.timestamp) ?? .distantPast)
				}
				let tightest = retained.filter { $0.usedPercent != nil && !$0.displayFacts.previousPeriod }
					.max { ($0.usedPercent ?? 0) < ($1.usedPercent ?? 0) }
				fields["observed_at"] = latest?.observedAt
				fields["source"] = latest?.source?.rawValue
				fields["tightest_window_key"] = tightest?.key
				fields["observed_reset_at"] = previous?.windows.count == retained.count ? previous?.observedResetAt : nil
				fields["stale"] = retained.contains { $0.displayFacts.expired }
			}
		}
	}

	func refusingQuota(
		_ reason: DesktopQuotaWithdrawalV1.Reason, permanent: Bool = false, through: Int64? = nil,
		keyResetAt: String? = nil
	) -> Self? {
		guard let delivery else { return nil }
		return changingQuotaFields { fields in
			Self.removeQuotaIdentity(from: &fields)
			for key in ["observed_at", "observed_reset_at", "tightest_window_key", "source", "failure", "failure_detail"] {
				fields.removeValue(forKey: key)
			}
			fields["windows"] = []
			fields["stale"] = false
			if let keyResetAt {
				fields["quota_context"] = ["reason": reason.rawValue, "invalidated_at": keyResetAt]
			}
			fields["delivery"] = [
				"kind": "withdrawal", "reason": reason.rawValue, "permanent": permanent,
				"generation": delivery.generation, "sequence": delivery.sequence,
				"rejected_through": through.map { $0 as Any } ?? NSNull(), "partial": false,
			]
		}
	}

	private static func removeQuotaIdentity(from fields: inout [String: Any]) {
		for key in ["identity", "plan", "plan_display", "credits_reported", "credits_source", "reset_allowance"] {
			fields.removeValue(forKey: key)
		}
		fields["attribution_confirmed"] = false
	}

	private func changingQuotaFields(_ change: (inout [String: Any]) -> Void) -> Self? {
		guard let bytes = try? JSONEncoder().encode(self),
			var fields = (try? JSONSerialization.jsonObject(with: bytes)) as? [String: Any]
		else { return nil }
		change(&fields)
		guard let updated = try? JSONSerialization.data(withJSONObject: fields) else { return nil }
		return try? JSONDecoder().decode(Self.self, from: updated)
	}
}

/// App-side ordering shares the publisher's interpretation of a receipt
/// position. Its additional durable floor covers read-time account vetoes
/// which the database has not committed yet.
@MainActor
private final class DesktopQuotaPublicationOrder {
	struct Binding: Hashable {
		/// The full wire identity still has to match the open directory.
		let root: String
		let epoch: Int64

		static func inode(of root: String) -> String {
			root.split(separator: ":", maxSplits: 1).last.map(String.init) ?? root
		}

		var inode: String { Self.inode(of: root) }

		static func == (lhs: Self, rhs: Self) -> Bool { lhs.epoch == rhs.epoch && lhs.inode == rhs.inode }

		func hash(into hasher: inout Hasher) {
			hasher.combine(inode)
			hasher.combine(epoch)
		}
	}

	struct Decision {
		let display, widget: DesktopSubscriptionSnapshotV1
		let withdrawFirst: Bool
	}

	private struct Client {
		var entry = AppGroupQuotaReceipts.Entry()
		var shown: DesktopSubscriptionClientV1?
	}

	private(set) var binding: Binding?
	private var observed: UInt64 = 0
	private var lastFacts: DesktopSubscriptionSnapshotV1?
	private var clients: [String: Client] = [:]
	private var durable: [Binding: [String: NativeQuotaWithdrawalFile.Boundary]] = [:]
	private var pending: Set<Binding> = []
	private var damagedThrough: UInt64?
	private var repairingReceipt = false
	private var latestPosition: AppGroupQuotaReceipts.Position?
	private var knownReceipts: [String: AppGroupQuotaReceipts.Entry] = [:]
	private var retired: [Binding: AppGroupQuotaReceipts.Position] = [:]

	var needsRetry: Bool { binding.map(pending.contains) ?? false }

	func retry(using directory: (String) -> URL?) {
		guard let binding, pending.contains(binding), let url = directory(binding.root),
			let opened = try? NativeQuotaWithdrawalFile.open(url, for: binding.root)
		else { return }
		do {
			try NativeQuotaWithdrawalFile.save(durable[binding] ?? [:], to: opened, epoch: binding.epoch,
				repairing: repairingReceipt)
			pending.remove(binding)
			if repairingReceipt {
				repairingReceipt = false
				damagedThrough = nil
			}
		} catch { return }
	}

	static func position(_ root: String, _ transaction: DesktopQuotaTransactionV1) -> AppGroupQuotaReceipts.Position {
		func digest(_ value: String) -> String {
			SHA256.hash(data: Data(value.utf8)).prefix(16).map { String(format: "%02x", $0) }.joined()
		}
		return .init(root: digest(root), epoch: transaction.coreEpoch, revision: transaction.revision,
			boot: transaction.boot.map(digest), mono: transaction.mono)
	}

	func accept(
		_ section: DesktopSubscriptionSnapshotV1, operation: UInt64, issuedThrough: UInt64, servingBound: Bool,
		group: AppGroupSnapshotStore?, directory: (String) -> URL?
	) -> Decision? {
		// Preserve observed receipts across a subsequent transient read failure.
		if let group, let receipts = try? group.quotaState().receipts {
			knownReceipts.merge(receipts.clients) { old, new in
				guard old.accepts(new.position) else { return old }
				if !new.position.changesContext(from: old.position),
					new.generation < old.generation || new.generation == old.generation && new.sequence < old.sequence {
					return old
				}
				return new
			}
		}
		let suppliedRoot = section.delivery?.root
		let verifiedRoot: String? = suppliedRoot ?? (section.delivery == nil ? binding.flatMap {
			guard let url = directory($0.root), (try? NativeQuotaWithdrawalFile.open(url, for: $0.root)) != nil else { return nil }
			return $0.root
		} : nil)
		guard let root = verifiedRoot else {
			guard operation > observed else { return nil }
			observed = operation
			// A failure to verify isn't evidence that the root changed. Keep
			// this session's vetted copy for when its root is verified again.
			return unavailable(refuseKnownRoot: true)
		}
		guard let transaction = section.delivery?.transaction else {
			guard operation > observed else { return nil }
			observed = operation
			if let old = binding, old.inode != Binding.inode(of: root) {
				clearContext()
				binding = nil
				return Decision(display: .unavailable, widget: section, withdrawFirst: true)
			}
			return retainedWithoutIdentity()
		}
		let candidate = Binding(root: root, epoch: transaction.coreEpoch)
		let projectsTransaction = section.projection.value.map {
			$0.coreEpoch == transaction.coreEpoch && $0.revision == transaction.revision &&
				$0.boot == transaction.boot && $0.mono == transaction.mono
		} == true
		let position = Self.position(root, transaction)
		let localPosition = Self.position(candidate.inode, transaction)
		let previous = retired[candidate]
		if let previous, !localPosition.followsRetirement(previous) { return nil }
		let opened: AppGroupQuotaDirectory?
		if let url = directory(root) {
			guard let verified = try? NativeQuotaWithdrawalFile.open(url, for: root) else {
				return operation >= observed ? unavailable(refuseKnownRoot: true) : nil
			}
			opened = verified
		} else { opened = nil }
		if case let .withdrawal(proof) = section.quotaReturn(for: "antigravity"), proof.reason == .identityKeyReset {
			// The transaction orders the withdrawal even without a projection.
			// Only an answered request under the verified directory can install it.
			guard proof.permanent, section.delivery?.requestID == nil, opened != nil else { return nil }
		}
		let changedContext = binding != nil && candidate != binding
		if changedContext {
			guard servingBound || operation >= observed else { return nil }
			if let latestPosition, localPosition.predates(latestPosition, allowEqual: previous == nil) { return nil }
			clearContext()
		}
		if let old = latestPosition {
			// A later transaction can finish an earlier-started bootstrap
			// read. A read ordinal can break a tie, but cannot make an old
			// transaction new or veto a strictly newer read.
			guard AppGroupQuotaReceipts.Entry(position: old).accepts(localPosition) else { return nil }
			let newerRevision = transaction.revision > (old.revision ?? -1)
			let newerStamp = old.boot != nil && old.boot == localPosition.boot &&
				(localPosition.mono ?? -1) > (old.mono ?? -1)
			guard operation >= observed || newerRevision || newerStamp else { return nil }
		}
		retired.removeValue(forKey: candidate)
		binding = candidate
		latestPosition = localPosition
		observed = max(observed, operation)
		var pauseForDamage: Decision?
		if let opened {
			do {
				if let disk = try NativeQuotaWithdrawalFile.load(opened, epoch: candidate.epoch) {
					for (client, boundary) in disk.clients {
						let value = boundary.forClient(client)
						if value != boundary { pending.insert(candidate) }
						var merged = durable[candidate]?[client] ?? value
						merged.merge(value)
						durable[candidate, default: [:]][client] = merged
					}
				}
			} catch {
				if damagedThrough == nil {
					damagedThrough = issuedThrough
					pauseForDamage = unavailable(refuseKnownRoot: true)
					// Keep known vetoes and transaction watermarks; the
					// prior display cache cannot repair a damaged receipt.
					lastFacts = nil
					for name in clients.keys { clients[name]?.shown = nil }
				}
			}
		}
		let waitForFreshRead = damagedThrough.map { operation <= $0 } == true
		guard section.available else {
			return changedContext ? Decision(display: .unavailable, widget: section, withdrawFirst: true) : retainedWithoutIdentity()
		}

		var verifiedSnapshot = false
		var shown: [DesktopSubscriptionClientV1] = []
		var outgoing: [DesktopSubscriptionClientV1] = []
		var withdrawal = changedContext
		var rejectedSettings = false
		var acceptedAny = false
		for name in DesktopSubscriptionClientV1.supportedClients {
			var client = clients[name] ?? Client()
			let received = section.clients.first { $0.client == name }
			let reply = section.quotaReturn(for: name)
			let shared = knownReceipts[name]
			let sameContext = shared.map {
				!position.changesContext(from: $0.position) || position.continuesAcrossDeviceChange(from: $0.position)
			} ?? false
			var olderKeyReset = false
			let generation: Int64?
			let sequence: Int64?
			switch reply {
			case let .snapshot(record):
				(generation, sequence) = (record.delivery?.generation, record.delivery?.sequence)
			case let .withdrawal(proof):
				generation = proof.generation
				if name == "antigravity", proof.reason == .identityKeyReset, let generation,
					let denial = durable[candidate]?[name] {
					olderKeyReset = generation < denial.generation
				}
				// A trusted comparison can invalidate the entire generation
				// independently of the sequence of its last numeric window.
				sequence = proof.permanent && received?.delivery?.comparison == .different ? nil : proof.sequence
			case .transportFailure:
				(generation, sequence) = (nil, nil)
			}
			func precedes(_ entry: AppGroupQuotaReceipts.Entry) -> Bool {
				guard let generation else { return false }
				if generation != entry.generation { return generation < entry.generation }
				return sequence.map { $0 < entry.sequence } ?? false
			}
			let sharedIsNewer = shared.map { entry in
				if !entry.accepts(position) || sameContext && precedes(entry) { return true }
				return false
			} ?? false
			let localIsNewer = olderKeyReset || !client.entry.accepts(localPosition) || precedes(client.entry)
			if sharedIsNewer || localIsNewer {
				if let previous = client.shown,
					!sharedIsNewer || previous.delivery.map({ value in
						shared.map { $0.allowed && value.generation == $0.generation && value.sequence >= $0.sequence } ?? true
					}) == true {
					shown.append(previous)
				}
				if case .withdrawal = reply { rejectedSettings = true }
				continue
			}
			let sameSetting = lastFacts?.reading == section.reading && lastFacts?.selectedClients == section.selectedClients
			let previousReason = client.entry.reason
			let previousRecord = client.shown
			client.entry.advance(to: localPosition)
			acceptedAny = true
			switch reply {
			case .transportFailure:
				if let previous = client.shown?.withholdingQuotaIdentity() {
					client.shown = previous
					shown.append(previous)
					outgoing.append(previous)
				}
			case let .withdrawal(proof):
				guard proof.reason != .routeUnknown, proof.reason != .unrecognized else {
					if let previous = client.shown?.withholdingQuotaIdentity() {
						client.shown = previous
						shown.append(previous)
						outgoing.append(previous)
					}
					clients[name] = client
					continue
				}
				let entireGeneration = name != "antigravity" && proof.permanent && received?.delivery?.comparison == .different
				if let generation = proof.generation, proof.permanent,
					[.contextChanged, .signedOut, .identityKeyReset].contains(proof.reason) {
					let through = max(proof.rejectedThrough ?? -1, proof.sequence ?? -1)
					let keyResetAt = name == "antigravity" && proof.reason == .identityKeyReset
						? received?.quotaContext.value?.invalidatedAt : nil
					record(.init(generation: generation, sequence: name == "antigravity" || through < 0 ? nil : through,
						entireGeneration: entireGeneration, operation: operation,
						keyResetAt: keyResetAt, keyResetRevision: keyResetAt == nil ? nil : transaction.revision,
						// The producer always withholds projection on read-time key resets.
						keyResetWriteCovered: keyResetAt == nil ? nil : projectsTransaction),
						for: name, binding: candidate)
				}
				if let generation = proof.generation, generation != client.entry.generation {
					client.entry.generation = generation
					client.entry.sequence = 0
				}
				client.entry.reason = proof.reason
				client.shown = received
				if let received {
					shown.append(received)
					outgoing.append(entireGeneration ?
						received.refusingQuota(proof.reason, permanent: true, through: .max) ?? received : received)
				}
				withdrawal = withdrawal || !sameSetting || previousReason != proof.reason || previousRecord != received
			case let .snapshot(record):
				guard let facts = record.delivery else { continue }
				if waitForFreshRead {
					clients[name] = client
					continue
				}
				if let sequence = facts.rejectedThrough {
					self.record(.init(generation: facts.generation, sequence: sequence, entireGeneration: false,
						operation: operation), for: name, binding: candidate)
				}
				// The current reply can be the first one to carry the database's fence.
				let denial = durable[candidate]?[name]
				let diskRejects = denial?.rejects(facts.generation, facts.sequence) == true
				let sameGeneration = sameContext && shared?.generation == facts.generation
				let sharedRejects = sameGeneration && facts.sequence <= (shared?.sequenceFloor(for: name) ?? -1)
				if diskRejects || sharedRejects {
					if diskRejects, let denial, denial.generation == facts.generation,
						let refused = record.refusingQuota(.contextChanged, permanent: true,
							through: denial.entireGeneration ? .max : denial.sequence) {
						client.shown = refused
						shown.append(refused)
						outgoing.append(refused)
						withdrawal = true
					}
					break
				}
				client.entry.generation = facts.generation
				client.entry.sequence = facts.sequence
				if let denial, let keyResetAt = denial.keyResetAt {
					let comparable = facts.comparison == nil || facts.comparison == .same
					if denial.keyResetWriteCovered != true || !comparable {
						// A changed revision, generation, or key readability cannot
						// by itself distinguish a new reading from a carried old one.
						if denial.keyResetWriteCovered == true, let previousRecord,
							let retained = record.withholdingQuotaIdentity(retainingReadingsFrom: previousRecord) {
							client.entry.reason = nil
							client.shown = retained
							shown.append(retained)
							outgoing.append(retained)
						} else {
							let refused = record.refusingQuota(.identityKeyReset, permanent: true, keyResetAt: keyResetAt)
							client.entry.reason = .identityKeyReset
							client.shown = refused
							if let refused {
								shown.append(refused)
								outgoing.append(refused)
								withdrawal = withdrawal || previousReason != .identityKeyReset || previousRecord != refused
							}
						}
						break
					}
				}
				verifiedSnapshot = true
				client.entry.reason = nil
				client.shown = record
				shown.append(record)
				outgoing.append(record)
			}
			clients[name] = client
		}
		if damagedThrough != nil, !waitForFreshRead, verifiedSnapshot, !repairingReceipt {
			repairingReceipt = true
			pending.insert(candidate)
		}
		retry(using: directory)
		if waitForFreshRead, !withdrawal {
			return pauseForDamage ?? unavailable(refuseKnownRoot: false)
		}
		guard acceptedAny else { return nil }
		// A stale global setting may not hide a client whose successor was
		// already observed. Leaving that client out of the Widget transfer
		// also prevents this frame from attempting to renew its permission.
		let settings = rejectedSettings ? lastFacts : section
		let display = waitForFreshRead && section.reading
			? DesktopSubscriptionSnapshotV1.unavailable : assemble(shown, using: section, settings: settings)
		let widget = assemble(outgoing, using: section, settings: rejectedSettings ? nil : section)
		lastFacts = display
		return Decision(display: display, widget: widget, withdrawFirst: withdrawal)
	}

	private func clearContext() {
		if let binding, let latestPosition { retired[binding] = latestPosition }
		clients.removeAll()
		lastFacts = nil
		latestPosition = nil
		damagedThrough = nil
		repairingReceipt = false
	}

	private func record(_ value: NativeQuotaWithdrawalFile.Boundary, for client: String, binding: Binding) {
		let previous = durable[binding]?[client]
		var merged = previous ?? value
		merged.merge(value)
		if merged != previous {
			durable[binding, default: [:]][client] = merged
			pending.insert(binding)
		}
	}

	private func assemble(
		_ clients: [DesktopSubscriptionClientV1], using position: DesktopSubscriptionSnapshotV1,
		settings: DesktopSubscriptionSnapshotV1?
	) -> DesktopSubscriptionSnapshotV1 {
		.init(available: true, reading: settings?.reading ?? true, clients: clients,
			projection: position.projection, selectedClients: settings?.selectedClients, delivery: position.delivery)
	}

	private func retainedWithoutIdentity() -> Decision {
		guard let lastFacts else { return unavailable(refuseKnownRoot: false) }
		var refusal = false
		let anonymous = lastFacts.clients.compactMap { record -> DesktopSubscriptionClientV1? in
			if let binding, let facts = record.delivery, facts.kind == .snapshot,
				let denial = durable[binding]?[record.client], denial.rejects(facts.generation, facts.sequence) {
				guard denial.generation == facts.generation else { return nil }
				refusal = true
				return record.refusingQuota(.contextChanged, permanent: true,
					through: denial.entireGeneration ? .max : denial.sequence)
			}
			if let receipt = knownReceipts[record.client], let facts = record.delivery,
				let binding, let transaction = lastFacts.delivery?.transaction {
				let position = Self.position(binding.root, transaction)
				// The receipt's sequence fence rejects figures, not the
				// zero-window withdrawal that installed that fence. A newer
				// context/transaction can still supersede the old reason.
				let isWithdrawal = facts.kind == .withdrawal && record.windows.isEmpty
				guard receipt.accepts(position),
					position.changesContext(from: receipt.position) ||
						(facts.generation >= receipt.generation &&
							(isWithdrawal || facts.sequence > (receipt.sequenceFloor(for: record.client) ?? -1)))
				else { return nil }
			}
			return record.withholdingQuotaIdentity()
		}
		let section = assemble(anonymous, using: lastFacts, settings: lastFacts)
		return Decision(display: section, widget: section, withdrawFirst: refusal)
	}

	private func unavailable(refuseKnownRoot: Bool) -> Decision {
		if refuseKnownRoot, let lastFacts {
			let refusals = lastFacts.clients.compactMap { $0.refusingQuota(.unrecognized) }
			let section = assemble(refusals, using: lastFacts, settings: lastFacts)
			return Decision(display: .unavailable, widget: section, withdrawFirst: !refusals.isEmpty)
		}
		return Decision(display: .unavailable, widget: .unavailable, withdrawFirst: false)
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
	@ObservationIgnored private let quotaStore: AppGroupSnapshotStore?
	@ObservationIgnored private let quotaOrder = DesktopQuotaPublicationOrder()
	@ObservationIgnored private var quotaReadSequence: UInt64 = 0
	@ObservationIgnored private var ignoredQuotaReadsThrough: UInt64 = 0
	@ObservationIgnored private var quotaDeliveryPaused = false
	@ObservationIgnored private var quotaRetry: DesktopRefreshClock.Cancel?
	@ObservationIgnored private var lastQuotaRetry: ContinuousClock.Instant?
	@ObservationIgnored private var quotaSleepObservers: [NSObjectProtocol] = []
	@ObservationIgnored var quotaDirectoryOverride: ((String) -> URL?)?
	@ObservationIgnored private var quotaForWidget: DesktopSubscriptionSnapshotV1?
	@ObservationIgnored private var quotaRefusals: [DesktopSubscriptionSnapshotV1] = []
	@ObservationIgnored private var quotaRecoveryOwed = false
	@ObservationIgnored private var quotaBeforeFirstEnvelope: DesktopSubscriptionSnapshotV1?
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
	@ObservationIgnored private var heldQuotaRead: UInt64?
	@ObservationIgnored private var heldQuotaWasAccepted = false
	@ObservationIgnored private var heldQuotaPending = false
	@ObservationIgnored private var acceptedQuotaDecision: DesktopQuotaPublicationOrder.Decision?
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
		restoreFirstFallback: Duration = .milliseconds(750),
		widgetPublisher: WidgetSnapshotPublisher? = nil
	) {
		self.host = host
		sessionScopeCollector = widgetSessionScopeCollector
		self.restoreFirstFallback = restoreFirstFallback
		self.quotaRefresher = quotaRefresher
		self.alertDeliverer = alertDeliverer
		self.wallNow = wallNow
		quotaStore = snapshotStore
		snapshotPublisher = widgetPublisher ?? snapshotStore.map { WidgetSnapshotPublisher(store: $0) }
		if snapshotStore?.usesSystemContainer == true, quotaRefresher != nil {
			observeQuotaSleep()
		}
	}

	isolated deinit {
		deferredRefresh?.cancel()
		quotaRetry?()
		removeQuotaSleepObservers()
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
				await self.snapshotPublisher?.retryQuotaWithdrawals()
				let readOrder = self.nextQuotaRead()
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
					self.installServingPublication(prepared, quotaRead: readOrder)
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
		quotaRetry?()
		quotaRetry = nil
		removeQuotaSleepObservers()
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
		installServingPublication(prepared, quotaRead: heldQuotaRead, releasingHold: true)
	}

	private func installServingPublication(_ prepared: DesktopServingSnapshotV2, quotaRead: UInt64?, releasingHold: Bool = false) {
		if publicationHolds > 0, let current = servingHeader?.generation {
			let new = prepared.header.generation
			if current.stateIdentity == new.stateIdentity, current.coreEpoch == new.coreEpoch,
				current.sessionEpoch == new.sessionEpoch, current.coreSchema == new.coreSchema,
				current.sessionSchema == new.sessionSchema {
				heldPublication = prepared
				heldQuotaRead = quotaRead
				heldQuotaWasAccepted = false
				let subscription = prepared.payload.data.subscription
				let mayWithdraw = DesktopSubscriptionClientV1.supportedClients.contains { name in
					if case .withdrawal = subscription.quotaReturn(for: name) { return true }
					return false
				}
				let visibleWidgetQuota = quotaForWidget
				if let visible = latestSnapshot, let quotaRead, subscription.delivery != nil, mayWithdraw,
					let accepted = acceptProtectedQuota(subscription, readOrder: quotaRead) {
					heldQuotaWasAccepted = true
					heldQuotaPending = true
					if acceptedQuotaDecision?.withdrawFirst == true {
						let updated = visible.replacingSubscription(accepted)
						showStandaloneQuota(updated)
						Task { await publishWidgetSnapshot(updated, collectsSessionScope: false) }
					} else {
						quotaForWidget = visibleWidgetQuota
					}
				}
				return
			}
		}
		// Anything that reaches install arrived after a held publication and
		// supersedes it; releasing must never bring back an older identity.
		// Quota may already have been accepted while checking for a refusal.
		// Use the latest accepted decision, including a newer standalone
		// result, instead of passing the held read through ordering twice.
		let acceptedHeldQuota = releasingHold && heldQuotaPending && !quotaDeliveryPaused &&
			(heldQuotaRead ?? 0) > ignoredQuotaReadsThrough ? acceptedQuotaDecision : nil
		let alreadyAccepted = releasingHold && heldQuotaWasAccepted
		heldPublication = nil
		heldQuotaRead = nil
		heldQuotaWasAccepted = false
		heldQuotaPending = false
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
		if let acceptedHeldQuota { quotaForWidget = acceptedHeldQuota.widget }
		let installed: DesktopWireEnvelopeV1
		if alreadyAccepted, let acceptedHeldQuota {
			installed = prepared.payload.replacingSubscription(acceptedHeldQuota.display)
		} else {
			installed = installSubscription(prepared.payload.data.subscription, into: prepared.payload,
				current: acceptedHeldQuota?.display, quotaRead: quotaRead, servingBound: true)
		}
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
		if snapshotPublisher != nil, publishFull || (subscriptionChanged && (quotaForWidget != nil || installed.data.subscription.projection.value != nil)) {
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
			let readOrder = nextQuotaRead()
			let quotaTask = Task { [weak self] in await self?.runRoundQuota(request, mode: .standalone) ?? [] }
			do {
				let prepared = try await observingUsageRound(usageRound, generation: currentGeneration) {
					try await bootstrap.bootstrapServingSnapshot(
						progress: { [weak self] progress in Task { @MainActor in self?.publishProgress(progress, generation: currentGeneration) } },
						publication: { [weak self] prepared in Task { @MainActor in
							guard let self, self.generation == currentGeneration else { return }
							self.installServingPublication(prepared, quotaRead: readOrder)
						} }
					)
				}
				guard currentGeneration == generation, !Task.isCancelled else { return }
				guard let prepared else { throw HelperExecutionError.malformedOutput }
				installServingPublication(prepared, quotaRead: readOrder)
				// A narrower result may leave a compatible older full snapshot
				// visible. It cannot stand in for a new-schema terminal result.
				if let envelope = latestSnapshot, servingHeader?.generation.coreSchema == prepared.header.generation.coreSchema {
					await publishSuccess(envelope, generation: currentGeneration)
				} else {
					update(\.scanProgress, nil)
					publishFailure(.unavailable, generation: currentGeneration)
				}
			} catch {
				if !Task.isCancelled, !(error is CancellationError), (error as? HelperExecutionError) != .cancelled {
					publishFailure(.helper((error as? HelperExecutionError) ?? .malformedOutput), generation: currentGeneration)
				}
			}
			for result in await quotaTask.value {
				guard currentGeneration == generation, !Task.isCancelled else { return }
				// Standalone failures were already handled when the read
				// finished. Replaying one after the terminal frame can hide a
				// sign-in just verified by that frame.
				guard result.subscription?.available == true else { continue }
				await publishStandaloneQuota(result, retryEqual: false)
			}
			return
		}
		let quotaStarted = PerfTrace.begin()
		let quotaResults = await runRoundQuota(request, mode: .deferToFull(generation: currentGeneration))
		PerfTrace.end(.quota, since: quotaStarted)
		guard currentGeneration == generation, !Task.isCancelled else { return }

		do {
			let readOrder = nextQuotaRead()
			let envelope = try await observingUsageRound(usageRound, generation: currentGeneration) {
				try await host.refresh(recentLimit: request.recentLimit) { [weak self] progress in
					Task { @MainActor in
						self?.publishProgress(progress, generation: currentGeneration)
					}
				}
			}
			guard currentGeneration == generation, !Task.isCancelled else { return }
			var installed = installSubscription(envelope.data.subscription, into: envelope, quotaRead: readOrder)
			for result in quotaResults where quotaIntentIsCurrent(result.intent) {
				// Protected quota is applied before scanning. Only legacy
				// projections still need the old post-scan merge here.
				if let candidate = result.subscription, candidate.delivery == nil,
					candidate.projection.value != nil {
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
		let readOrder = nextQuotaRead()
		let subscription = await quotaRefresher.fetchSubscription()
		guard quotaIntentIsCurrent(intent) else { return unavailable }
		let result = QuotaOperationResult(intent: intent, readOrder: readOrder, subscription: subscription)
		switch mode {
		case .standalone: await publishStandaloneQuota(result)
		case .deferToFull:
			// Local eligibility and committed invalidation can withdraw an
			// older card immediately while other sections are still scanning.
			if subscription?.delivery != nil || quotaOrder.binding != nil {
				await publishStandaloneQuota(result)
			} else if let subscription, subscription.projection.value != nil,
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
	                                 current: DesktopSubscriptionSnapshotV1? = nil,
	                                 quotaRead: UInt64? = nil, servingBound: Bool = false) -> DesktopWireEnvelopeV1 {
		let installed = current ?? latestSnapshot?.data.subscription ?? quotaBeforeFirstEnvelope
		if candidate.delivery != nil || quotaOrder.binding != nil {
			let accepted = quotaRead.flatMap { acceptProtectedQuota(candidate, readOrder: $0, servingBound: servingBound) }
			return envelope.replacingSubscription(accepted ?? installed ?? .unavailable)
		}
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
		guard quotaIntentIsCurrent(result.intent), let readOrder = result.readOrder else { return }
		let subscription = result.subscription ?? .unavailable
		guard result.subscription != nil || quotaOrder.binding != nil else { return }
		guard let baseline = latestSnapshot else {
			// A verified refusal is actionable even before the data scan.
			if let accepted = acceptProtectedQuota(subscription, readOrder: readOrder) {
				quotaBeforeFirstEnvelope = accepted
				if let snapshotPublisher { await sendQuotaRefusals(to: snapshotPublisher) }
				await scheduleQuotaRetryIfNeeded()
			}
			return
		}
		let updated = installSubscription(subscription, into: baseline, quotaRead: readOrder)
		guard updated != baseline else {
			// A rejected older response isn't a retry. An equal response can
			// finish a write that failed after the menu data was installed.
			if readOrder > ignoredQuotaReadsThrough, !quotaRefusals.isEmpty || quotaRecoveryOwed && subscription.available {
				await publishWidgetSnapshot(baseline, collectsSessionScope: false)
			} else if retryEqual, (subscription == baseline.data.subscription ||
				quotaForWidget != nil && readOrder > ignoredQuotaReadsThrough) {
				switch widgetPublication {
				case .failedBeforeCommit, .indeterminateAfterCommit:
					await publishWidgetSnapshot(baseline, collectsSessionScope: false)
				default: break
				}
			}
			return
		}
		showStandaloneQuota(updated)
		// A quota-only update keeps the session-scope batch already published.
		await publishWidgetSnapshot(updated, collectsSessionScope: false)
	}

	private func showStandaloneQuota(_ envelope: DesktopWireEnvelopeV1) {
		update(\.latestSnapshot, envelope)
		switch state {
		case .ready:
			update(\.state, .ready(envelope))
		case let .degraded(_, issue):
			update(\.state, .degraded(previous: envelope, issue: issue))
		case .refreshing:
			update(\.state, .refreshing(previous: envelope))
		case .uninitialized:
			break
		}
	}

	private func sendQuotaRefusals(to publisher: WidgetSnapshotPublisher) async {
		while !quotaDeliveryPaused, !appWorkStopped, !Task.isCancelled, !quotaRefusals.isEmpty {
			await publisher.withdrawQuota(requiredBy: quotaRefusals.removeFirst())
		}
	}

	private func nextQuotaRead() -> UInt64 {
		quotaReadSequence &+= 1
		return quotaReadSequence
	}

	private func quotaDirectory(for root: String) -> URL? {
		if let quotaDirectoryOverride { return quotaDirectoryOverride(root) }
		let runner = (quotaRefresher as? EmbeddedHelperRunner) ?? (host as? DesktopHost)?.runner
		return runner?.lastQuotaDirectory
	}

	private func acceptProtectedQuota(_ section: DesktopSubscriptionSnapshotV1,
	                                  readOrder: UInt64, servingBound: Bool = false) -> DesktopSubscriptionSnapshotV1? {
		guard readOrder > ignoredQuotaReadsThrough, !quotaDeliveryPaused, !appWorkStopped, !Task.isCancelled,
			section.delivery?.transaction?.coreEpoch == nil || servingHeader == nil ||
				section.delivery?.transaction?.coreEpoch == servingHeader?.generation.coreEpoch,
			let decision = quotaOrder.accept(section, operation: readOrder, issuedThrough: quotaReadSequence,
				servingBound: servingBound, group: quotaStore, directory: quotaDirectory(for:))
		else { return nil }
		acceptedQuotaDecision = decision
		quotaForWidget = decision.widget
		if decision.withdrawFirst { quotaRefusals.append(decision.widget) }
		return decision.display
	}

	private func observeQuotaSleep() {
		let center = NSWorkspace.shared.notificationCenter
		quotaSleepObservers = [
			center.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in
				Task { @MainActor in await self?.pauseQuotaDelivery() }
			},
			center.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
				Task { @MainActor in await self?.resumeQuotaDelivery() }
			},
		]
	}

	private func removeQuotaSleepObservers() {
		guard !quotaSleepObservers.isEmpty else { return }
		let center = NSWorkspace.shared.notificationCenter
		quotaSleepObservers.forEach { center.removeObserver($0) }
		quotaSleepObservers.removeAll()
	}

	func pauseQuotaDelivery() async {
		guard !appWorkStopped, !quotaDeliveryPaused else { return }
		quotaDeliveryPaused = true
		ignoredQuotaReadsThrough = quotaReadSequence
		quotaRetry?()
		quotaRetry = nil
		lastQuotaRetry = nil
		await snapshotPublisher?.pauseQuotaDelivery()
	}

	func resumeQuotaDelivery() async {
		guard !appWorkStopped, quotaDeliveryPaused else { return }
		ignoredQuotaReadsThrough = quotaReadSequence
		await snapshotPublisher?.resumeQuotaDelivery()
		guard !appWorkStopped else { return }
		quotaRecoveryOwed = true
		quotaDeliveryPaused = false
		await scheduleQuotaRetryIfNeeded()
		await verifyQuotaAfterResume()
	}

	private func scheduleQuotaRetryIfNeeded() async {
		guard !appWorkStopped, !quotaDeliveryPaused, quotaRetry == nil else { return }
		let owed = await snapshotPublisher?.undeliveredQuotaClients ?? []
		guard !appWorkStopped, !quotaDeliveryPaused, quotaRetry == nil else { return }
		guard quotaOrder.needsRetry || !owed.isEmpty else {
			lastQuotaRetry = nil
			return
		}
		let now = refreshClock.now()
		lastQuotaRetry = lastQuotaRetry ?? now
		quotaRetry = refreshClock.schedule(now.advanced(by: .seconds(30))) { [weak self] in
			guard let self else { return nil }
			self.quotaRetry = nil
			return Task { await self.retryQuotaDelivery() }
		}
	}

	private func retryQuotaDelivery() async {
		guard !appWorkStopped, !quotaDeliveryPaused else { return }
		let now = refreshClock.now()
		let resumed = lastQuotaRetry.map { $0.duration(to: now) > .seconds(90) } == true
		lastQuotaRetry = now
		quotaOrder.retry(using: quotaDirectory(for:))
		if resumed {
			ignoredQuotaReadsThrough = quotaReadSequence
			quotaRecoveryOwed = true
			await snapshotPublisher?.resumeQuotaDelivery()
		} else {
			await snapshotPublisher?.retryQuotaWithdrawals()
		}
		await scheduleQuotaRetryIfNeeded()
		if resumed { await verifyQuotaAfterResume() }
	}

	private func verifyQuotaAfterResume() async {
		guard let quotaRefresher, !appWorkStopped else { return }
		let intent = makeQuotaIntent(.localOnly)
		let readOrder = nextQuotaRead()
		// No probe or rescan is authorized by this delivery recovery.
		let subscription = await quotaRefresher.fetchSubscription()
		await publishStandaloneQuota(.init(intent: intent, readOrder: readOrder, subscription: subscription))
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

		quotaBeforeFirstEnvelope = nil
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
		guard let snapshotPublisher else {
			widgetPublicationGeneration &+= 1
			widgetPublication = .failedBeforeCommit(generation: widgetPublicationGeneration, issue: .storageUnavailable)
			return
		}
		guard !quotaDeliveryPaused, !appWorkStopped, !Task.isCancelled else { return }
		await sendQuotaRefusals(to: snapshotPublisher)
		await scheduleQuotaRetryIfNeeded()
		guard !quotaDeliveryPaused, !appWorkStopped, !Task.isCancelled else { return }
		let summary = collectsSessionScope
			? await widgetSessionScopeSummary(for: envelope, publisher: snapshotPublisher)
			: await snapshotPublisher.lastSessionScopeSummary() ?? .unavailable(AppGroupSessionScopeSummaryReason.summaryUnavailable)
		// A completed batch can finish the same source publication after
		// an independent quota update. Use that newer quota section. An
		// older standalone write or older source publication has no claim.
		guard let current = latestSnapshot,
			current == (collectsSessionScope ? envelope.replacingSubscription(current.data.subscription) : envelope)
		else { return }
		widgetPublicationGeneration &+= 1
		let publicationGeneration = widgetPublicationGeneration
		let widgetEnvelope = quotaForWidget.map { current.replacingSubscription($0) } ?? current
		let result = await snapshotPublisher.publish(
			AppGroupDesktopSnapshotV1(envelope: widgetEnvelope, sessionScopeSummary: summary, publicationTime: wallNow()),
			generation: publicationGeneration
		)
		await scheduleQuotaRetryIfNeeded()
		guard publicationGeneration == widgetPublicationGeneration else { return }
		switch result {
		case let .published(affectedKinds):
			if widgetEnvelope.data.subscription.available, affectedKinds.contains(.quota) { quotaRecoveryOwed = false }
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
