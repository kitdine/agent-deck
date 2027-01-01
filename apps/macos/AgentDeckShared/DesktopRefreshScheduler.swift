import Darwin
import Foundation
import CoreServices

@MainActor
struct DesktopRefreshClock {
	typealias Fire = @MainActor () -> Task<Void, Never>?
	typealias Cancel = @MainActor () -> Void

	let now: @MainActor () -> ContinuousClock.Instant
	let schedule: @MainActor (ContinuousClock.Instant, @escaping Fire) -> Cancel

	static let continuous = Self(now: { .now }, schedule: { deadline, fire in
		let task = Task {
			do { try await ContinuousClock().sleep(until: deadline) }
			catch { return }
			guard !Task.isCancelled else { return }
			_ = fire()
		}
		return { task.cancel() }
	})
}

struct DesktopRefreshTiming {
	private static let minimumInterval: Duration = .seconds(30)
	private static let maximumBackoff: Duration = .seconds(15 * 60)

	var lastStart: ContinuousClock.Instant?
	private var retryAfter: ContinuousClock.Instant?
	private var failureDelay: Duration = .zero

	func deadline(includesSourceChange: Bool, now: ContinuousClock.Instant) -> ContinuousClock.Instant {
		let sourceDeadline = includesSourceChange ? lastStart?.advanced(by: Self.minimumInterval) : nil
		return max(retryAfter ?? now, sourceDeadline ?? now)
	}

	mutating func recordFailure(at now: ContinuousClock.Instant) {
		failureDelay = min(Self.maximumBackoff, max(Self.minimumInterval, failureDelay * 2))
		retryAfter = now.advanced(by: failureDelay)
	}

	mutating func recordSuccess() {
		failureDelay = .zero
		retryAfter = nil
	}
}

/// One quota action as it was asked for. Its rights come from its source and
/// never change; which clients it may query is decided by the helper.
public struct DesktopQuotaRefreshIntent: Sendable {
	/// Everything the action waits for counts: this process, the helper's
	/// locks and the queries. Only what is left crosses to the helper.
	static let budget: Duration = .seconds(50)

	public enum Source: Equatable, Sendable {
		case periodic, legacyManual, explicitManual, localOnly

		var arguments: [String] {
			switch self {
			case .periodic: []
			case .legacyManual: ["--legacy-manual"]
			case .explicitManual: ["--manual"]
			case .localOnly: ["--local-only"]
			}
		}
	}

	public let actionID: QuotaOperationID
	public let source: Source
	public let deadline: ContinuousClock.Instant
	let stateIdentity: String?
	let coreEpoch: Int64?

	/// A data round can be queued behind another for longer than the budget.
	/// It has asked for nothing until then, so its budget starts with it.
	func startingRound(at now: ContinuousClock.Instant) -> Self {
		Self(actionID: actionID, source: source, deadline: now.advanced(by: Self.budget),
			stateIdentity: stateIdentity, coreEpoch: coreEpoch)
	}
}

/// A lifetime-bound event source. All scan scheduling, merging and cancellation
/// remain owned by DesktopRefreshCoordinator. No timer or second scanner lives here.
@MainActor
public final class DesktopSourceChangeMonitor {
	private let roots: [String]
	private let configuration: Bool
	private let exactFile: Bool
	private let sourceHome: String?
	private let request: @MainActor @Sendable () -> Void
	private let quotaRequest: @MainActor @Sendable () -> Void
	private var stream: FSEventStreamRef?
	private var exactPath: String?

	static let antigravityACPContainerRelativePath = ".t3/userdata/providers/antigravity"

	static func sourceRoots(home: String) -> [String] {
		let homeURL = URL(fileURLWithPath: home, isDirectory: true)
		return [
			".codex/sessions", ".codex/archived_sessions", ".claude/projects",
			".gemini/antigravity-cli", ".gemini/antigravity", ".gemini/antigravity-ide",
			antigravityACPContainerRelativePath,
		].map { homeURL.appendingPathComponent($0).path }
	}

	public init(home: URL, quotaRequest: @escaping @MainActor @Sendable () -> Void = {},
	            request: @escaping @MainActor @Sendable () -> Void) {
		configuration = false
		exactFile = false
		let physicalHome = home.resolvingSymlinksInPath().standardizedFileURL
		sourceHome = physicalHome.path
		roots = Self.sourceRoots(home: physicalHome.path)
		self.request = request
		self.quotaRequest = quotaRequest
	}

	/// Observe one configuration file, including atomic replacement and creation.
	/// This stream is independent of source watching and the listener lifetime.
	public init(configurationURL: URL, exactFile: Bool = false, request: @escaping @MainActor @Sendable () -> Void) {
		roots = [configurationURL.standardizedFileURL.path]
		configuration = true
		self.exactFile = exactFile
		self.request = request
		sourceHome = nil
		quotaRequest = {}
	}

	@discardableResult
	public func start() -> Bool {
		guard stream == nil else { return true }
		let ancestors: Set<String>
		if exactFile {
			// FSEvents reports canonical paths (e.g. /private/tmp). Resolve
			// only the parent once; the file may not exist or may be replaced.
			let file = URL(fileURLWithPath: roots[0])
			guard let parent = realpath(file.deletingLastPathComponent().path, nil) else { return false }
			defer { free(parent) }
			let directory = String(cString: parent)
			exactPath = URL(fileURLWithPath: directory, isDirectory: true).appendingPathComponent(file.lastPathComponent).path
			ancestors = [directory]
		} else {
			// Watch existing ancestors so a source directory created after launch
			// is also observed. Filter every callback back to the source roots.
			ancestors = Set(roots.map { path in
				var url = URL(fileURLWithPath: path)
				url.deleteLastPathComponent()
				while !FileManager.default.fileExists(atPath: url.path) && url.path != "/" {
					url.deleteLastPathComponent()
				}
				return url.path
			})
		}
		var context = FSEventStreamContext(version: 0,
			info: Unmanaged.passUnretained(self).toOpaque(), retain: nil, release: nil, copyDescription: nil)
		let callback: FSEventStreamCallback = { _, info, count, paths, flags, _ in
			guard let info else { return }
			let monitor = Unmanaged<DesktopSourceChangeMonitor>.fromOpaque(info).takeUnretainedValue()
			let changed = unsafeBitCast(paths, to: NSArray.self)
			MainActor.assumeIsolated {
				monitor.receive(paths: changed, flags: flags, count: count)
			}
		}
		guard let created = FSEventStreamCreate(nil, callback, &context, Array(ancestors) as CFArray,
			FSEventStreamEventId(kFSEventStreamEventIdSinceNow), 0.1,
			FSEventStreamCreateFlags(kFSEventStreamCreateFlagUseCFTypes | kFSEventStreamCreateFlagFileEvents)) else { return false }
		FSEventStreamSetDispatchQueue(created, .main)
		guard FSEventStreamStart(created) else {
			FSEventStreamInvalidate(created)
			FSEventStreamRelease(created)
			return false
		}
		stream = created
		return true
	}

	static func watchesTranscript(_ path: String, under root: String) -> Bool {
		if path.hasSuffix(".jsonl") { return true }
		let codexRoot = root.hasSuffix("/.codex/sessions") || root.hasSuffix("/.codex/archived_sessions")
		return codexRoot && path.hasSuffix(".jsonl.zst")
	}

	enum AntigravityChange: Equatable {
		case source, quota, directory
	}

	enum AntigravityACPChange: Equatable {
		case source, directory
	}

	struct EventDecision: Equatable {
		var sourceChanged: Bool
		var quotaChanged: Bool
	}

	/// Keep in step with platform.AntigravityACPInstanceName.
	static func isAntigravityACPInstanceName(_ name: Substring) -> Bool {
		let bytes = name.utf8
		guard !bytes.isEmpty, bytes.count <= 128, bytes.first != UInt8(ascii: ".") else { return false }
		return bytes.allSatisfy { b in
			(b >= UInt8(ascii: "A") && b <= UInt8(ascii: "Z")) ||
			(b >= UInt8(ascii: "a") && b <= UInt8(ascii: "z")) ||
			(b >= UInt8(ascii: "0") && b <= UInt8(ascii: "9")) ||
			b == UInt8(ascii: ".") || b == UInt8(ascii: "_") || b == UInt8(ascii: "-")
		}
	}

	/// Keep in step with platform.AntigravityPathKind for T3 ACP roots.
	/// This is a routing predicate only; the helper applies physical file admission.
	static func antigravityACPChange(_ path: String, home: String) -> AntigravityACPChange? {
		let prefix = home + "/" + antigravityACPContainerRelativePath
		guard path == prefix || path.hasPrefix(prefix + "/") else { return nil }
		if path == prefix { return .directory }
		let parts = path.dropFirst(prefix.count + 1).split(separator: "/", omittingEmptySubsequences: false)
		guard let instance = parts.first, isAntigravityACPInstanceName(instance) else { return nil }
		if parts.count == 1 { return .directory }
		guard parts[1] == "antigravity-acp" else { return nil }
		if parts.count == 2 { return .directory }
		switch parts[2] {
		case "conversation_summaries.db", "conversation_summaries.db-wal", "conversation_summaries.db-shm":
			return parts.count == 3 ? .source : nil
		case "brain":
			if parts.count >= 4 {
				let id = parts[3]
				guard !id.isEmpty, id != ".", id != "..", id.utf8.count <= 255,
					!id.contains("\\"), id.unicodeScalars.allSatisfy({ $0.value >= 32 && $0.value != 127 }) else { return nil }
			}
			if parts.count >= 5 && parts[4] != ".system_generated" { return nil }
			if parts.count >= 6 && parts[5] != "logs" { return nil }
			if parts.count <= 6 { return .directory }
			return parts.count == 7 && ["transcript.jsonl", "transcript_full.jsonl"].contains(parts[6]) ? .source : nil
		default: return nil
		}
	}

	/// Pure per-event decision extracted from `receive` for deterministic testing.
	static func evaluateEvent(
		path rawPath: String,
		flags: FSEventStreamEventFlags,
		roots: [String],
		sourceHome: String?,
		configuration: Bool
	) -> EventDecision {
		let path = URL(fileURLWithPath: rawPath).standardizedFileURL.path
		let recovery = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs | kFSEventStreamEventFlagRootChanged)
		let isDirectory = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsDir)
		let isLink = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsSymlink)
		let lostEvents = flags & recovery != 0
		let acpContainer = sourceHome.map { $0 + "/" + antigravityACPContainerRelativePath }

		if lostEvents {
			let coveredRoots = roots.filter { $0 == path || $0.hasPrefix(path + "/") }
			if !coveredRoots.isEmpty {
				let coversNonACP = coveredRoots.contains { $0 != acpContainer }
				return EventDecision(sourceChanged: true, quotaChanged: sourceHome != nil && coversNonACP)
			}
		}

		if let sourceHome, let acpContainer, path == acpContainer || path.hasPrefix(acpContainer + "/") {
			guard flags & isLink == 0 else { return EventDecision(sourceChanged: false, quotaChanged: false) }
			switch antigravityACPChange(path, home: sourceHome) {
			case .source:
				return EventDecision(sourceChanged: flags & isDirectory == 0, quotaChanged: false)
			case .directory:
				return EventDecision(sourceChanged: lostEvents || flags & isDirectory != 0, quotaChanged: false)
			case nil:
				return EventDecision(sourceChanged: false, quotaChanged: false)
			}
		}

		if let sourceHome, path == sourceHome + "/.gemini" || path.hasPrefix(sourceHome + "/.gemini/") {
			guard flags & isLink == 0 else { return EventDecision(sourceChanged: false, quotaChanged: false) }
			switch antigravityChange(path, home: sourceHome) {
			case .source:
				return EventDecision(sourceChanged: flags & isDirectory == 0, quotaChanged: false)
			case .quota:
				return EventDecision(sourceChanged: false, quotaChanged: flags & isDirectory == 0)
			case .directory:
				if lostEvents || flags & isDirectory != 0 {
					return EventDecision(sourceChanged: true, quotaChanged: true)
				}
				return EventDecision(sourceChanged: false, quotaChanged: false)
			case nil:
				return EventDecision(sourceChanged: false, quotaChanged: false)
			}
		}

		let matched = roots.contains(where: { root in
			(path == root || path.hasPrefix(root + "/")) &&
				(lostEvents || configuration || watchesTranscript(path, under: root) || flags & isDirectory != 0)
		})
		return EventDecision(sourceChanged: matched, quotaChanged: false)
	}

	/// Aggregates a batch of FSEvents callbacks into a single decision.
	static func evaluateEvents(
		paths: [String],
		flags: [FSEventStreamEventFlags],
		roots: [String],
		sourceHome: String?,
		configuration: Bool
	) -> EventDecision {
		let count = min(paths.count, flags.count)
		var sourceChanged = false, quotaChanged = false
		for index in 0..<count {
			let decision = evaluateEvent(
				path: paths[index],
				flags: flags[index],
				roots: roots,
				sourceHome: sourceHome,
				configuration: configuration
			)
			sourceChanged = sourceChanged || decision.sourceChanged
			quotaChanged = quotaChanged || decision.quotaChanged
		}
		return EventDecision(sourceChanged: sourceChanged, quotaChanged: quotaChanged)
	}

	/// Keep in step with platform.AntigravityPathKind. This is a routing
	/// predicate only; the helper applies the physical file admission rules.
	static func antigravityChange(_ path: String, home: String) -> AntigravityChange? {
		let prefix = home + "/.gemini"
		guard path == prefix || path.hasPrefix(prefix + "/") else { return nil }
		if path == prefix { return .directory }
		let parts = path.dropFirst(prefix.count + 1).split(separator: "/", omittingEmptySubsequences: false)
		guard let root = parts.first, ["antigravity-cli", "antigravity", "antigravity-ide"].contains(root) else { return nil }
		if parts.count == 1 { return .directory }
		switch parts[1] {
		case "conversation_summaries.db", "conversation_summaries.db-wal", "conversation_summaries.db-shm":
			return parts.count == 2 ? .source : nil
		case "settings.json":
			return root == "antigravity-cli" && parts.count == 2 ? .quota : nil
		case "cache":
			guard root == "antigravity-cli" else { return nil }
			if parts.count == 2 { return .directory }
			return parts.count == 3 && parts[2] == "onboarding.json" ? .quota : nil
		case "brain":
			if parts.count >= 3 {
				let id = parts[2]
				guard !id.isEmpty, id != ".", id != "..", id.utf8.count <= 255,
					!id.contains("\\"), id.unicodeScalars.allSatisfy({ $0.value >= 32 && $0.value != 127 }) else { return nil }
			}
			if parts.count >= 4 && parts[3] != ".system_generated" { return nil }
			if parts.count >= 5 && parts[4] != "logs" { return nil }
			if parts.count <= 5 { return .directory }
			return parts.count == 6 && ["transcript.jsonl", "transcript_full.jsonl"].contains(parts[5]) ? .source : nil
		default: return nil
		}
	}

	private func receive(paths: NSArray, flags: UnsafePointer<FSEventStreamEventFlags>, count: Int) {
		guard stream != nil else { return }
		if let exactPath {
			guard paths.contains(exactPath) else { return }
			PerfTrace.mark(.sourceFSEvent)
			request()
			return
		}
		let changed = paths as! [String]
		let eventFlags = Array(UnsafeBufferPointer(start: flags, count: count))
		let decision = Self.evaluateEvents(
			paths: changed,
			flags: eventFlags,
			roots: roots,
			sourceHome: sourceHome,
			configuration: configuration
		)
		guard decision.sourceChanged || decision.quotaChanged else { return }
		PerfTrace.mark(.sourceFSEvent)
		if decision.quotaChanged { quotaRequest() }
		if decision.sourceChanged { request() }
	}

	public func stop() {
		guard let stream else { return }
		self.stream = nil
		FSEventStreamStop(stream)
		FSEventStreamInvalidate(stream)
		FSEventStreamRelease(stream)
	}
}

/// Debounces writes and atomic replacements of Claude's config file. The
/// periodic refresh remains the fallback if FSEvents cannot start or drops events.
@MainActor
public final class ClaudeQuotaFileWatcher {
	private let fileURL: URL
	private let request: @MainActor @Sendable () async -> Void
	private let clock: DesktopRefreshClock
	private var monitor: DesktopSourceChangeMonitor?
	private var cancelDebounce: DesktopRefreshClock.Cancel?

	var isWatching: Bool { monitor != nil }

	public convenience init(fileURL: URL, request: @escaping @MainActor @Sendable () async -> Void) {
		self.init(fileURL: fileURL, clock: .continuous, request: request)
	}

	init(fileURL: URL, clock: DesktopRefreshClock, request: @escaping @MainActor @Sendable () async -> Void) {
		self.fileURL = fileURL
		self.clock = clock
		self.request = request
	}

	@discardableResult
	public func setEnabled(_ enabled: Bool) -> Bool {
		guard enabled else {
			stop()
			return false
		}
		if monitor != nil { return true }
		let monitor = DesktopSourceChangeMonitor(configurationURL: fileURL, exactFile: true) { [weak self] in
			self?.fileChanged()
		}
		guard monitor.start() else { return false }
		self.monitor = monitor
		return true
	}

	func fileChanged() {
		cancelDebounce?()
		cancelDebounce = clock.schedule(clock.now() + .seconds(1)) { [weak self] in
			guard let self else { return nil }
			self.cancelDebounce = nil
			return Task { await self.request() }
		}
	}

	private func stop() {
		monitor?.stop()
		monitor = nil
		cancelDebounce?()
		cancelDebounce = nil
	}
}

/// Automatic local-data updates are event driven: a source change requests a
/// finite update, and start, wake and re-enable request one finite
/// reconciliation for changes no event reported. There is no refresh period.
/// While disabled nothing is watched; startup, manual and CLI updates remain.
@MainActor
public final class DesktopAutomaticUpdates {
	public private(set) var isEnabled: Bool
	public private(set) var isWatching = false

	private let startWatching: @MainActor () -> Bool
	private let stopWatching: @MainActor () -> Void
	private let request: @MainActor @Sendable (DesktopFullRefreshTrigger) -> Void
	private var started = false

	public init(
		enabled: Bool,
		startWatching: @escaping @MainActor () -> Bool,
		stopWatching: @escaping @MainActor () -> Void,
		request: @escaping @MainActor @Sendable (DesktopFullRefreshTrigger) -> Void
	) {
		isEnabled = enabled
		self.startWatching = startWatching
		self.stopWatching = stopWatching
		self.request = request
	}

	/// Called once the startup restore and its finite update settle; that
	/// startup update is the launch reconciliation, so none is requested here.
	public func start() {
		guard !started else { return }
		started = true
		if isEnabled { watch() }
	}

	public func setEnabled(_ enabled: Bool) {
		guard enabled != isEnabled else { return }
		isEnabled = enabled
		guard started else { return }
		if enabled {
			watch()
			request(.wake)
		} else {
			unwatch()
		}
	}

	public func didWake() {
		guard started, isEnabled else { return }
		request(.wake)
	}

	public func stop() {
		started = false
		unwatch()
	}

	private func watch() {
		guard !isWatching else { return }
		isWatching = startWatching()
	}

	private func unwatch() {
		guard isWatching else { return }
		isWatching = false
		stopWatching()
	}
}

/// The quota probe's own schedule; it never requests a full data update.
@MainActor
public final class DesktopRefreshPeriodicDriver {
	public static let evaluatorInterval: Duration = .seconds(30)

	private let requestQuota: @MainActor @Sendable () async -> Void
	private var quotaTask: Task<Void, Never>?

	public var hasActiveQuotaRequest: Bool { quotaTask != nil }

	public init(requestQuota: @escaping @MainActor @Sendable () async -> Void) {
		self.requestQuota = requestQuota
	}

	public func tick(quotaEnabled: Bool) async {
		guard quotaEnabled, quotaTask == nil else { return }
		quotaTask = Task { [weak self] in
			guard let self else { return }
			await self.requestQuota()
			self.quotaTask = nil
		}
	}

	public func cancel() {
		quotaTask?.cancel()
	}

	public func waitForQuotaIdle() async {
		await quotaTask?.value
	}
}

/// Leaves the App once, in order. Every way out (the user's, another App's or
/// an updater's quit, SIGTERM) joins the same run: nothing new starts, the
/// App's own work and its helpers unwind, a Widget write that had begun is
/// completed, and only then is the shared ownership lock given up.
///
/// The budget is a target, not a limit. When it is missed the run is recorded
/// and goes on: the lock is never given up, and the App never leaves, while a
/// helper may still be using the state.
@MainActor
@_spi(DesktopApp) public final class DesktopAppDrain {
	/// Counted from the first request to leave, including time asleep.
	static let budget: Duration = .seconds(25)

	public private(set) var hasBegun = false
	public private(set) var isFinished = false
	private(set) var missedBudget = false

	private let clock: DesktopRefreshClock
	private let runner: EmbeddedHelperRunner
	private let coordinator: DesktopRefreshCoordinator
	private let seal: @MainActor () -> Void
	private let settle: @MainActor () async -> Void
	private let finished: @MainActor () -> Void
	private var started: ContinuousClock.Instant?
	private var cancelDeadline: DesktopRefreshClock.Cancel?

	/// `seal` stops what the App itself schedules and listens to, at once.
	/// `settle` returns when the App's own children are reaped. `finished` runs
	/// last, with the lock given up.
	public convenience init(
		runner: EmbeddedHelperRunner, coordinator: DesktopRefreshCoordinator,
		seal: @escaping @MainActor () -> Void, settle: @escaping @MainActor () async -> Void,
		finished: @escaping @MainActor () -> Void
	) {
		self.init(clock: .continuous, runner: runner, coordinator: coordinator, seal: seal, settle: settle, finished: finished)
	}

	init(
		clock: DesktopRefreshClock, runner: EmbeddedHelperRunner, coordinator: DesktopRefreshCoordinator,
		seal: @escaping @MainActor () -> Void, settle: @escaping @MainActor () async -> Void,
		finished: @escaping @MainActor () -> Void
	) {
		self.clock = clock
		self.runner = runner
		self.coordinator = coordinator
		self.seal = seal
		self.settle = settle
		self.finished = finished
	}

	/// Returns at once. A later request neither restarts the run nor extends
	/// its budget.
	public func begin() {
		guard !hasBegun else { return }
		hasBegun = true
		let started = clock.now()
		self.started = started
		cancelDeadline = clock.schedule(started.advanced(by: Self.budget)) { [weak self] in
			self?.checkBudget()
			return nil
		}
		seal()
		coordinator.stopAppWork()
		runner.beginDraining()
		Task { await self.run() }
	}

	private func run() async {
		// The read-only child first: its own 2 s and 5 s limits start here. The
		// rest is already unwinding meanwhile.
		await runner.stopResidentReads()
		await coordinator.finishAppWork()
		await settle()
		await runner.finishHelperCalls()
		checkBudget()
		cancelDeadline?()
		cancelDeadline = nil
		runner.closeOwnershipSession()
		isFinished = true
		record()
		finished()
	}

	private func checkBudget() {
		guard !missedBudget, let started, clock.now() >= started.advanced(by: Self.budget) else { return }
		missedBudget = true
		record()
	}

	private func record() {
		guard let started else { return }
		let elapsed = started.duration(to: clock.now()).components
		DesktopLogger.recordDrain(
			durationMilliseconds: elapsed.seconds * 1_000 + elapsed.attoseconds / 1_000_000_000_000_000,
			finished: isFinished, withinBudget: !missedBudget
		)
	}
}
