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

/// Where the helper finds OpenCode's database, in the physical spelling that
/// FSEvents reports. Keep in step with ingest.DiscoverOpenCode and OpenCodeAdapter:
/// they start at the standard path and follow links, so the folder may lead
/// elsewhere, and so may the database, under another name.
struct OpenCodeEventSource: Equatable {
	private static let folderRelativePath = ".local/share/opencode"
	private static let databaseName = "opencode.db"

	/// The standard folder's own place, where a link to it would be.
	let place: String
	/// That place and the folders that the links lead to.
	let folders: Set<String>
	/// The database by its standard and its final name, with SQLite's companions.
	let files: Set<String>
	/// The write-ahead log, which SQLite keeps beside the final name.
	let log: String

	init(home: String) {
		let standard = (home as NSString).appendingPathComponent(Self.folderRelativePath) as NSString
		self.init(
			place: (Self.physicalPath(standard.deletingLastPathComponent) as NSString)
				.appendingPathComponent(standard.lastPathComponent),
			folder: Self.physicalPath(standard as String),
			database: Self.physicalPath(standard.appendingPathComponent(Self.databaseName))
		)
	}

	init(place: String, folder: String, database: String) {
		self.place = place
		folders = [place, folder, (database as NSString).deletingLastPathComponent]
		files = Set([(folder as NSString).appendingPathComponent(Self.databaseName), database].flatMap { name in
			["", "-wal", "-shm", "-journal"].map { name + $0 }
		})
		log = database + "-wal"
	}

	/// The existing folders to watch, but never the whole disk for a missing one.
	/// The standard folder is watched from above, to see it created or replaced.
	var watchedFolders: Set<String> {
		let existing = folders.map { folder -> String in
			var path = folder == place ? (folder as NSString).deletingLastPathComponent : folder
			while !FileManager.default.fileExists(atPath: path) && path != "/" {
				path = (path as NSString).deletingLastPathComponent
			}
			return path
		}
		return Set(existing.filter { path in
			path != "/" && !existing.contains { path.hasPrefix($0 + "/") }
		})
	}

	/// Whether an event asks for another look at the database. It names no
	/// database, and it never says that one is gone.
	func isChange(_ reportedPath: String, flags: FSEventStreamEventFlags) -> Bool {
		let path = reportedPath.hasSuffix("/") ? String(reportedPath.dropLast()) : reportedPath
		let isDirectory = flags & FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsDir) != 0
		if files.contains(path) { return !isDirectory }
		let lost = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs | kFSEventStreamEventFlagRootChanged)
		if flags & lost != 0 { return folders.contains { $0 == path || $0.hasPrefix(path + "/") } }
		return folders.contains(path)
			&& (isDirectory || flags & FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsSymlink) != 0)
	}

	/// The path with every link followed. Its last parts may not exist yet, also
	/// behind a link.
	static func physicalPath(_ path: String, links: Int = 32) -> String {
		if let resolved = realpath(path, nil) {
			defer { free(resolved) }
			return String(cString: resolved)
		}
		let parent = (path as NSString).deletingLastPathComponent
		guard !parent.isEmpty, parent != path else { return path }
		let folder = physicalPath(parent, links: links) as NSString
		if links > 0, let target = try? FileManager.default.destinationOfSymbolicLink(atPath: path) {
			return physicalPath(target.hasPrefix("/") ? target : folder.appendingPathComponent(target), links: links - 1)
		}
		return folder.appendingPathComponent((path as NSString).lastPathComponent)
	}
}

/// Tells of writes to one file while its writer keeps it open. FSEvents tells of
/// them only once the file is closed, and SQLite keeps the write-ahead log open
/// for as long as its connection lasts.
@MainActor
private final class FileWriteWatch {
	private struct Version: Equatable, Sendable {
		let device: dev_t, inode: ino_t, size: off_t, seconds: Int, nanoseconds: Int

		init(_ info: stat) {
			device = info.st_dev
			inode = info.st_ino
			size = info.st_size
			seconds = info.st_mtimespec.tv_sec
			nanoseconds = info.st_mtimespec.tv_nsec
		}
	}

	private let path: String
	private let opened: Version
	private let source: any DispatchSourceFileSystemObject

	/// Nil unless a regular file is there. The descriptor is for events only: it
	/// reads nothing, takes no lock and lets the volume be unmounted.
	init?(path: String, changed: @escaping @MainActor @Sendable () -> Void) {
		let descriptor = open(path, O_EVTONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
		guard descriptor >= 0 else { return nil }
		var info = stat()
		guard fstat(descriptor, &info) == 0, info.st_mode & S_IFMT == S_IFREG else {
			close(descriptor)
			return nil
		}
		let opened = Version(info)
		let source = DispatchSource.makeFileSystemObjectSource(
			fileDescriptor: descriptor, eventMask: [.write, .extend, .delete, .rename, .revoke], queue: .main)
		source.setEventHandler { MainActor.assumeIsolated { changed() } }
		source.setRegistrationHandler {
			MainActor.assumeIsolated {
				// Writes before this moment are not reported.
				var info = stat()
				if fstat(descriptor, &info) == 0, Version(info) != opened { changed() }
			}
		}
		source.setCancelHandler { close(descriptor) }
		source.activate()
		self.path = path
		self.opened = opened
		self.source = source
	}

	/// Whether this is the file that the path names now.
	func isCurrent(at path: String) -> Bool {
		var info = stat()
		return path == self.path && lstat(path, &info) == 0
			&& info.st_dev == opened.device && info.st_ino == opened.inode
	}

	func cancel() { source.cancel() }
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
	private static let latency: Duration = .milliseconds(100)
	private var stream: FSEventStreamRef?
	private var exactPath: String?
	/// The folders that the stream covers, in their physical spelling.
	private var covered = Set<String>()

	/// Where OpenCode's database is, and the folders there that the stream above
	/// leaves out. They have a stream of their own, because links can move the
	/// database at any time and the other clients' stream is not to change for it.
	private struct OpenCodeWatch: Equatable {
		let source: OpenCodeEventSource
		let folders: Set<String>
	}
	private var openCode: OpenCodeWatch?
	private var openCodeStream: FSEventStreamRef?
	private var openCodeMove: Task<Void, Never>?
	private var openCodeLog: FileWriteWatch?
	/// The report of writes to the log that waits for the stream's latency.
	private(set) var openCodeLogReport: Task<Void, Never>?

	/// Tests see the events of every callback and log report here, after they
	/// were acted on.
	var onEvents: (@MainActor ([String], [FSEventStreamEventFlags]) -> Void)?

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
		guard let created = makeStream(watching: ancestors) else { return false }
		stream = created
		if sourceHome != nil { covered = Set(ancestors.map { OpenCodeEventSource.physicalPath($0) }) }
		watchOpenCode()
		return true
	}

	private func makeStream(watching folders: Set<String>) -> FSEventStreamRef? {
		var context = FSEventStreamContext(version: 0,
			info: Unmanaged.passUnretained(self).toOpaque(), retain: nil, release: nil, copyDescription: nil)
		let callback: FSEventStreamCallback = { stream, info, count, paths, flags, _ in
			guard let info else { return }
			let monitor = Unmanaged<DesktopSourceChangeMonitor>.fromOpaque(info).takeUnretainedValue()
			let changed = unsafeBitCast(paths, to: NSArray.self)
			MainActor.assumeIsolated {
				monitor.receive(paths: changed, flags: flags, count: count, fromOpenCode: stream == monitor.openCodeStream)
			}
		}
		guard let created = FSEventStreamCreate(nil, callback, &context, Array(folders) as CFArray,
			FSEventStreamEventId(kFSEventStreamEventIdSinceNow), 0.1,
			FSEventStreamCreateFlags(kFSEventStreamCreateFlagUseCFTypes | kFSEventStreamCreateFlagFileEvents)) else { return nil }
		FSEventStreamSetDispatchQueue(created, .main)
		guard FSEventStreamStart(created) else {
			FSEventStreamInvalidate(created)
			FSEventStreamRelease(created)
			return nil
		}
		return created
	}

	private static func close(_ stream: FSEventStreamRef) {
		FSEventStreamStop(stream)
		FSEventStreamInvalidate(stream)
		FSEventStreamRelease(stream)
	}

	private func findOpenCode() -> OpenCodeWatch? {
		guard let sourceHome else { return nil }
		let source = OpenCodeEventSource(home: sourceHome)
		return OpenCodeWatch(source: source, folders: source.watchedFolders.filter { !isCovered($0) })
	}

	private func isCovered(_ path: String) -> Bool {
		covered.contains { path == $0 || path.hasPrefix($0 + "/") }
	}

	/// Watches OpenCode's database where it is now. Not for a stream's callback: a
	/// stream cannot be replaced there.
	private func watchOpenCode() {
		guard let found = findOpenCode() else { return }
		if found.folders != openCode?.folders ?? [] {
			if let openCodeStream { Self.close(openCodeStream) }
			openCodeStream = found.folders.isEmpty ? nil : makeStream(watching: found.folders)
		}
		openCode = found
		watchOpenCodeLog()
	}

	/// Follows the log: SQLite removes it with the last connection and makes a new
	/// one for the next, and the database itself can be replaced.
	private func watchOpenCodeLog() {
		guard let log = openCode?.source.log, openCodeLog?.isCurrent(at: log) != true else { return }
		openCodeLog?.cancel()
		openCodeLog = FileWriteWatch(path: log) { [weak self] in self?.openCodeLogChanged() }
	}

	/// One commit writes several times. Like the stream, this waits for what
	/// follows within its latency, and then reports all of it as one change.
	private func openCodeLogChanged() {
		guard openCodeLog != nil, openCodeLogReport == nil else { return }
		openCodeLogReport = Task { [weak self] in
			try? await Task.sleep(for: Self.latency)
			guard !Task.isCancelled, let self else { return }
			self.openCodeLogReport = nil
			guard let log = self.openCode?.source.log else { return }
			self.deliver(paths: [log], flags: [FSEventStreamEventFlags(
				kFSEventStreamEventFlagItemIsFile | kFSEventStreamEventFlagItemModified)], openCodeOnly: true)
		}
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

	/// The decision for one callback. The other clients judge the events as they
	/// were reported; OpenCode can only add a source change to their answer. They
	/// have no part in what comes from OpenCode's own stream or its log.
	static func decide(
		paths: [String],
		flags: [FSEventStreamEventFlags],
		roots: [String],
		sourceHome: String?,
		configuration: Bool,
		openCode: OpenCodeEventSource?,
		openCodeOnly: Bool = false
	) -> EventDecision {
		var decision = openCodeOnly ? EventDecision(sourceChanged: false, quotaChanged: false) : evaluateEvents(
			paths: paths,
			flags: flags,
			roots: roots,
			sourceHome: sourceHome,
			configuration: configuration
		)
		if let openCode, zip(paths, flags).contains(where: { openCode.isChange($0, flags: $1) }) {
			decision.sourceChanged = true
		}
		return decision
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

	private func receive(paths: NSArray, flags: UnsafePointer<FSEventStreamEventFlags>, count: Int, fromOpenCode: Bool) {
		guard stream != nil else { return }
		if let exactPath {
			guard paths.contains(exactPath) else { return }
			PerfTrace.mark(.sourceFSEvent)
			request()
			return
		}
		let events = zip(paths as! [String], UnsafeBufferPointer(start: flags, count: count))
		// OpenCode's stream can start above the folders of the other one, as at the
		// home while ~/.local is missing. The system reports what happens in them to
		// both streams, and only the other one acts on it.
		let own = fromOpenCode ? events.filter { path, _ in !isCovered(path) } : Array(events)
		guard !own.isEmpty else { return }
		deliver(paths: own.map { $0.0 }, flags: own.map { $0.1 }, openCodeOnly: fromOpenCode)
	}

	/// Acts on one callback's events. Whatever they are, it asks for each kind of
	/// refresh at most once.
	func deliver(paths: [String], flags: [FSEventStreamEventFlags], openCodeOnly: Bool = false) {
		let decision = Self.decide(
			paths: paths,
			flags: flags,
			roots: roots,
			sourceHome: sourceHome,
			configuration: configuration,
			openCode: openCode?.source,
			openCodeOnly: openCodeOnly
		)
		let moved = stream != nil && findOpenCode() != openCode
		if decision.sourceChanged || decision.quotaChanged || moved { PerfTrace.mark(.sourceFSEvent) }
		if decision.quotaChanged { quotaRequest() }
		if moved {
			followOpenCode()
		} else {
			watchOpenCodeLog()
			if decision.sourceChanged { request() }
		}
		onEvents?(paths, flags)
	}

	/// The database has moved, or a watched folder came or went. What happened in
	/// the new place until it is watched is unknown, so the one request for all of
	/// this comes after that.
	private func followOpenCode() {
		guard openCodeMove == nil else { return }
		openCodeMove = Task { [weak self] in
			guard !Task.isCancelled, let self else { return }
			self.openCodeMove = nil
			self.watchOpenCode()
			self.request()
		}
	}

	public func stop() {
		guard let stream else { return }
		self.stream = nil
		Self.close(stream)
		if let openCodeStream { Self.close(openCodeStream) }
		openCodeStream = nil
		openCodeMove?.cancel()
		openCodeMove = nil
		openCodeLog?.cancel()
		openCodeLog = nil
		openCodeLogReport?.cancel()
		openCodeLogReport = nil
		openCode = nil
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
