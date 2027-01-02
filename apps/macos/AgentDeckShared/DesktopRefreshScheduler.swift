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
		let existing = folders.map { folder in
			Self.nearestExisting(folder == place ? (folder as NSString).deletingLastPathComponent : folder)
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

	/// The path, or the nearest folder above it that exists.
	static func nearestExisting(_ path: String) -> String {
		var path = path
		while !FileManager.default.fileExists(atPath: path) && path != "/" {
			path = (path as NSString).deletingLastPathComponent
		}
		return path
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

/// One state of a regular file, as far as its metadata tell. Every write makes
/// another one, and closing the file does not.
private struct FileVersion: Equatable, Sendable {
	struct Moment: Comparable, Sendable {
		let seconds: Int, nanoseconds: Int

		init(_ time: timespec) {
			seconds = time.tv_sec
			nanoseconds = time.tv_nsec
		}

		static var now: Moment {
			var time = timespec()
			clock_gettime(CLOCK_REALTIME, &time)
			return Moment(time)
		}

		static func < (one: Moment, other: Moment) -> Bool {
			(one.seconds, one.nanoseconds) < (other.seconds, other.nanoseconds)
		}
	}

	let device: dev_t, inode: ino_t, size: off_t
	let modified: Moment, changed: Moment

	init?(_ info: stat) {
		guard info.st_mode & S_IFMT == S_IFREG else { return nil }
		device = info.st_dev
		inode = info.st_ino
		size = info.st_size
		modified = Moment(info.st_mtimespec)
		changed = Moment(info.st_ctimespec)
	}

	/// The file that the path names itself, not one that a link there leads to.
	init?(at path: String) {
		var info = stat()
		guard lstat(path, &info) == 0 else { return nil }
		self.init(info)
	}

	init?(descriptor: Int32) {
		var info = stat()
		guard fstat(descriptor, &info) == 0 else { return nil }
		self.init(info)
	}

	func isSameFile(as other: FileVersion) -> Bool {
		device == other.device && inode == other.inode
	}
}

/// Tells of writes to one file while its writer keeps it open. FSEvents tells of
/// them only once the file is closed. SQLite keeps the write-ahead log open for as
/// long as its connection lasts, and Codex the file of a session.
@MainActor
private final class FileWriteWatch {
	let opened: FileVersion
	private let path: String
	private let source: any DispatchSourceFileSystemObject

	/// Nil unless a regular file is there. The descriptor is for events only: it
	/// reads nothing, takes no lock and lets the volume be unmounted. The system
	/// closes it some time after the watch is cancelled, and then tells.
	init?(path: String, changed: @escaping @MainActor @Sendable () -> Void,
	      closed: @escaping @MainActor @Sendable () -> Void = {}) {
		let descriptor = open(path, O_EVTONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
		guard descriptor >= 0 else { return nil }
		guard let opened = FileVersion(descriptor: descriptor) else {
			close(descriptor)
			return nil
		}
		let source = DispatchSource.makeFileSystemObjectSource(
			fileDescriptor: descriptor, eventMask: [.write, .extend, .delete, .rename, .revoke], queue: .main)
		source.setEventHandler { MainActor.assumeIsolated { changed() } }
		source.setRegistrationHandler {
			MainActor.assumeIsolated {
				// Writes before this moment are not reported.
				if FileVersion(descriptor: descriptor) != opened { changed() }
			}
		}
		source.setCancelHandler {
			close(descriptor)
			MainActor.assumeIsolated { closed() }
		}
		source.activate()
		self.path = path
		self.opened = opened
		self.source = source
	}

	/// Whether this is the file that the path names now.
	func isCurrent(at path: String) -> Bool {
		path == self.path && FileVersion(at: path)?.isSameFile(as: opened) == true
	}

	func cancel() { source.cancel() }
}

/// Watches the session files of Codex and Claude that were written last, because
/// their writer can keep them open. Which files there are, the events of their
/// folders tell: from its first event on a file is watched, and once it is gone,
/// renamed or replaced it is not. Files that were open before come from a survey.
///
/// The same write can show in a file's watch and, when the file is closed, in the
/// events of its folder. Whichever comes first is reported; the version of the file
/// then tells that the other one is no news, also when the file is not watched any
/// more by then.
@MainActor
private final class TranscriptWatches {
	typealias File = (path: String, version: FileVersion)

	/// Of how many files the last report is remembered. A forgotten one can count
	/// once more when its writer closes it.
	private let memory: Int
	/// How many files are watched at most in each folder. The folders have their
	/// physical spelling, as FSEvents reports them. Links can lead one into another,
	/// and a file then belongs to the innermost: the many sessions of one client do not
	/// push out those of the other.
	private(set) var shares = [String: Int]()
	private let changed: @MainActor @Sendable () -> Void
	private var watches = [String: FileWriteWatch]()
	/// How many files are open, with those whose watch is cancelled and that the
	/// system has not closed yet. Never more than all shares together.
	private var descriptors = 0
	/// The files as of their last report.
	private var reported = [String: FileVersion]()
	/// Those of them that the callback or report at hand has added.
	private var fresh = Set<String>()
	private var written = Set<String>()
	/// The files to watch, until there is a descriptor for them.
	private var noticed = [String: FileVersion]()
	/// The folders in which the events of one callback missed a file.
	private var gone = Set<String>()

	init(memory: Int, changed: @escaping @MainActor @Sendable () -> Void) {
		self.memory = memory
		self.changed = changed
	}

	/// Whether all that the watched files hold is reported, and none waits to be
	/// watched. What the system still tells of them by then is no news.
	var isSettled: Bool {
		written.isEmpty && noticed.isEmpty && watches.keys.allSatisfy { reported[$0] == FileVersion(at: $0) }
	}

	/// Takes in where the clients have their folders now. The files can belong to
	/// another one than before, so all are let go. What was reported stays known: a
	/// link can lead back. To be followed by a survey.
	func look(in shares: [String: Int]) {
		guard shares != self.shares else { return }
		cancel()
		self.shares = shares
	}

	/// For each folder as many files as its share, those written last. Once the task is
	/// cancelled it is of no use and ends with the name at hand. Tests see each folder
	/// and each name here.
	nonisolated static func survey(_ shares: [String: Int], looked: (@Sendable (String) -> Void)?) -> [File] {
		var found = [File]()
		for (folder, share) in shares.sorted(by: { $0.key < $1.key }) where share > 0 {
			guard !Task.isCancelled else { return [] }
			looked?(folder)
			guard let names = FileManager.default.enumerator(atPath: folder) else { continue }
			var latest = [File]()
			while !Task.isCancelled, let name = names.nextObject() as? String {
				let path = folder + "/" + name
				looked?(path)
				// What lies in the folder of another client belongs to that one.
				if shares[path] != nil { names.skipDescendants() }
				guard name.hasSuffix(".jsonl"), let version = FileVersion(at: path) else { continue }
				keep((path, version), in: &latest, atMost: share)
			}
			found += latest
		}
		return Task.isCancelled ? [] : found
	}

	/// Puts a file among the latest, which stand at the end, and drops the oldest if
	/// there are too many.
	nonisolated private static func keep(_ file: File, in latest: inout [File], atMost share: Int) {
		latest.insert(file, at: latest.firstIndex { $0.version.modified > file.version.modified } ?? latest.count)
		if latest.count > share { latest.removeFirst() }
	}

	/// Takes in what a survey found. An update may have missed what was written
	/// after the survey was asked for, so that is reported.
	func adopt(_ found: [File], since start: FileVersion.Moment) {
		for (path, watch) in watches where !watch.isCurrent(at: path) { letGo(path) }
		for (path, version) in found where watches[path] == nil && folder(of: path) != nil {
			if version.modified < start, reported[path].map({ $0.modified < version.modified }) ?? true {
				remember(path, version)
			}
			noticed[path] = version
		}
		followNoticed()
	}

	/// Takes in an event of the folders. It is no news if a report already covers
	/// all that the file holds. To be followed by followNoticed.
	func isNews(_ path: String) -> Bool {
		guard path.hasSuffix(".jsonl"), let folder = self.folder(of: path) else { return true }
		guard let version = FileVersion(at: path) else {
			letGo(path)
			reported[path] = nil
			gone.insert(folder)
			return true
		}
		if watches[path]?.opened.isSameFile(as: version) != true {
			letGo(path)
			noticed[path] = version
		}
		let isNews = reported[path] != version
		remember(path, version)
		return isNews
	}

	/// Watches the noticed files, as far as they are among the latest. Of many at once
	/// only those are opened that stay. While too many are open, the rest waits until
	/// the system has closed one. Tells whether a file has gone and left its place to
	/// one that no event names.
	@discardableResult
	func followNoticed() -> Bool {
		watchNoticed()
		forgetOldest()
		defer { gone = [] }
		return gone.contains { folder in
			(Array(watches.keys) + Array(noticed.keys)).filter { self.folder(of: $0) == folder }.count < shares[folder] ?? 0
		}
	}

	private func watchNoticed() {
		let descriptorLimit = shares.values.reduce(0, +)
		for (folder, share) in shares where share > 0 {
			var latest = [File]()
			for (path, version) in noticed where self.folder(of: path) == folder {
				noticed[path] = nil
				Self.keep((path, version), in: &latest, atMost: share)
			}
			for (path, version) in latest.reversed() {
				guard hasPlace(for: version, in: folder, atMost: share) else { break }
				if descriptors < descriptorLimit {
					watch(path)
				} else {
					noticed[path] = version
				}
			}
		}
	}

	/// Whether files may have come or gone without an event of their own: the
	/// system lost events, or a whole folder was moved.
	func needsSurvey(_ path: String, flags: FSEventStreamEventFlags) -> Bool {
		let lost = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs | kFSEventStreamEventFlagRootChanged)
		let movedFolder = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsDir | kFSEventStreamEventFlagItemRenamed)
		guard flags & lost != 0 || flags & movedFolder == movedFolder else { return false }
		let place = path.hasSuffix("/") ? path : path + "/"
		return shares.contains { folder, share in
			share > 0 && ((folder + "/").hasPrefix(place) || place.hasPrefix(folder + "/"))
		}
	}

	/// The files that were written to since their last report. One that is not at
	/// its path any more is let go: what became of it, its folder's events tell.
	func takeWritten() -> [String] {
		let paths = written.sorted()
		written = []
		defer { forgetOldest() }
		return paths.filter { path in
			guard let version = FileVersion(at: path), watches[path]?.opened.isSameFile(as: version) != false else {
				letGo(path)
				return false
			}
			guard reported[path] != version else { return false }
			remember(path, version)
			return true
		}
	}

	/// Lets go of all files. What was reported stays known.
	func cancel() {
		for path in watches.keys { letGo(path) }
		noticed = [:]
		written = []
	}

	/// The folder that a file belongs to, if files are watched there.
	private func folder(of path: String) -> String? {
		let innermost = shares.filter { path.hasPrefix($0.key + "/") }.max { $0.key.utf8.count < $1.key.utf8.count }
		guard let innermost, innermost.value > 0 else { return nil }
		return innermost.key
	}

	/// Whether one more file of the folder can be watched. If need be, the one that
	/// was written to longest ago gives way. What counts is what the files themselves
	/// say now, because a write may not have been told of yet.
	private func hasPlace(for version: FileVersion, in folder: String, atMost share: Int) -> Bool {
		let watched = watches.keys.filter { self.folder(of: $0) == folder }
		guard watched.count >= share else { return true }
		let times = watched.map { (path: $0, modified: FileVersion(at: $0)?.modified ?? FileVersion.Moment(timespec())) }
		guard let oldest = times.min(by: { $0.modified < $1.modified }), oldest.modified < version.modified else { return false }
		if FileVersion(at: oldest.path) != reported[oldest.path] { wrote(oldest.path) }
		letGo(oldest.path)
		return true
	}

	private func watch(_ path: String) {
		guard let watch = FileWriteWatch(path: path, changed: { [weak self] in self?.wrote(path) },
			closed: { [weak self] in self?.closed() }) else { return }
		descriptors += 1
		watches[path] = watch
		if watch.opened != reported[path] { wrote(path) }
	}

	private func closed() {
		descriptors -= 1
		watchNoticed()
	}

	private func wrote(_ path: String) {
		guard watches[path] != nil else { return }
		written.insert(path)
		changed()
	}

	private func remember(_ path: String, _ version: FileVersion) {
		reported[path] = version
		fresh.insert(path)
	}

	/// Keeps the memory bounded, once per callback, survey or report and after all of
	/// it was taken in. What was just reported stays, and so does every version that is
	/// still to be compared: of a file that is watched, that waits to be, or whose
	/// writes wait for their report.
	private func forgetOldest() {
		defer { fresh = [] }
		guard reported.count > memory else { return }
		let kept = fresh.union(written).union(watches.keys).union(noticed.keys)
		let others = reported.filter { !kept.contains($0.key) }.sorted { $0.value.modified < $1.value.modified }
		for (path, _) in others.prefix(reported.count - memory / 2) { reported[path] = nil }
	}

	/// The file is not watched any more. A write that is still to be reported is.
	private func letGo(_ path: String) {
		noticed[path] = nil
		watches.removeValue(forKey: path)?.cancel()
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
	private static let latency: Duration = .milliseconds(100)
	private var stream: FSEventStreamRef?
	private var exactPath: String?
	/// The folders that the stream covers, in their physical spelling.
	private var covered = Set<String>()

	/// A folder of sessions as its client names it, and where it is: the helper
	/// follows a link there or above it, as Discover does, but none below it.
	private struct SessionFolder: Equatable {
		let name: String
		let place: String
		/// How many of its files are watched at most.
		let share: Int
		/// Whether the clients do not know its events by their path, or the stream
		/// above does not report them.
		let isElsewhere: Bool
	}

	/// Where links lead: to OpenCode's database and to the folders of sessions. Those
	/// of these folders that the stream above leaves out have a second stream,
	/// because links can change at any time and the first one is not to.
	private struct Places: Equatable {
		let openCode: OpenCodeEventSource
		let sessions: [SessionFolder]
		let folders: Set<String>
	}
	private var places: Places?
	private var secondStream: FSEventStreamRef?
	private var move: Task<Void, Never>?
	private var openCodeLog: FileWriteWatch?
	/// The report of writes to the log that waits for the stream's latency.
	private(set) var openCodeLogReport: Task<Void, Never>?

	private var transcripts: TranscriptWatches?
	private(set) var transcriptSurvey: Task<Void, Never>?
	/// Since when another survey is due.
	private var surveyDue: FileVersion.Moment?
	/// The report of writes to session files that waits for the stream's latency.
	private(set) var transcriptReport: Task<Void, Never>?
	private static let fileModified = FSEventStreamEventFlags(kFSEventStreamEventFlagItemIsFile | kFSEventStreamEventFlagItemModified)

	/// Tests see the events of every callback and every report here, after they
	/// were acted on.
	var onEvents: (@MainActor ([String], [FSEventStreamEventFlags]) -> Void)?
	/// Tests see here what a survey looks at, in the survey's own task.
	var onSurvey: (@Sendable (String) -> Void)?
	/// Of how many session files the last report is remembered. Tests lower it before
	/// watching starts.
	var sessionMemory = 1024
	/// Whether nothing that was written to a watched session file is still to be reported.
	var isSettled: Bool { transcripts?.isSettled ?? true }

	static let antigravityACPContainerRelativePath = ".t3/userdata/providers/antigravity"
	/// The clients' folders of sessions, and how many files are watched in each. Many
	/// short sessions of one client do not push out those of the other. An update
	/// reads every file, so it also covers a file beyond that as soon as any other one
	/// is written to. Nobody writes to an archived session any more.
	private static let sessionFolders = [(".codex/sessions", 16), (".claude/projects", 16), (".codex/archived_sessions", 0)]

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
		if sourceHome != nil {
			covered = Set(ancestors.map { OpenCodeEventSource.physicalPath($0) })
			// Kept when watching stops: it knows which files are still to be closed.
			if transcripts == nil {
				transcripts = TranscriptWatches(memory: sessionMemory) { [weak self] in self?.transcriptsWritten() }
			}
		}
		watchPlaces()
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
				monitor.receive(paths: changed, flags: flags, count: count, fromSecond: stream == monitor.secondStream)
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

	private func findPlaces() -> Places? {
		guard let sourceHome else { return nil }
		let openCode = OpenCodeEventSource(home: sourceHome)
		let home = OpenCodeEventSource.physicalPath(sourceHome)
		let sessions = Self.sessionFolders.map { name, share in
			let place = OpenCodeEventSource.physicalPath(home + "/" + name)
			return SessionFolder(name: sourceHome + "/" + name, place: place, share: share,
				isElsewhere: place != home + "/" + name || !isCovered(place))
		}
		let all = openCode.watchedFolders.union(sessions.map { OpenCodeEventSource.nearestExisting($0.place) })
		return Places(openCode: openCode, sessions: sessions, folders: all.filter { path in
			path != "/" && !isCovered(path) && !all.contains { path.hasPrefix($0 + "/") }
		})
	}

	private func isCovered(_ path: String) -> Bool {
		covered.contains { path == $0 || path.hasPrefix($0 + "/") }
	}

	/// Watches OpenCode's database and the folders of sessions where they are now. Not
	/// for a stream's callback: a stream cannot be replaced there.
	private func watchPlaces() {
		guard let found = findPlaces() else { return }
		let isMoved = found.folders != places?.folders || found.sessions != places?.sessions
		if found.folders != places?.folders ?? [] {
			if let secondStream { Self.close(secondStream) }
			secondStream = found.folders.isEmpty ? nil : makeStream(watching: found.folders)
		}
		places = found
		watchOpenCodeLog()
		if isMoved {
			// Where links lead two clients to the same folder, it has the share of both.
			transcripts?.look(in: Dictionary(found.sessions.map { ($0.place, $0.share) }, uniquingKeysWith: +))
			surveyTranscripts()
		}
	}

	/// Follows the log: SQLite removes it with the last connection and makes a new
	/// one for the next, and the database itself can be replaced.
	private func watchOpenCodeLog() {
		guard let log = places?.openCode.log, openCodeLog?.isCurrent(at: log) != true else { return }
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
			guard let log = self.places?.openCode.log else { return }
			self.deliver(paths: [log], flags: [Self.fileModified], openCodeOnly: true)
		}
	}

	/// Looks for the session files to watch, away from the main thread: there can be
	/// many. It runs when watching starts, when events do not tell which files there
	/// are and when one that was watched leaves its place to others, never on a
	/// schedule. Whatever asks for it while it runs is met by one more.
	private func surveyTranscripts() {
		if surveyDue == nil { surveyDue = FileVersion.Moment.now }
		guard transcriptSurvey == nil else { return }
		transcriptSurvey = Task { [weak self] in
			while !Task.isCancelled, let survey = self?.takeDueSurvey() {
				let looked = self?.onSurvey
				let search = Task.detached(priority: .utility) {
					TranscriptWatches.survey(survey.shares, looked: looked)
				}
				let found = await withTaskCancellationHandler {
					await search.value
				} onCancel: {
					search.cancel()
				}
				guard !Task.isCancelled else { return }
				self?.transcripts?.adopt(found, since: survey.start)
			}
		}
	}

	/// The survey to make next. Without one, the task that asks ends.
	private func takeDueSurvey() -> (shares: [String: Int], start: FileVersion.Moment)? {
		guard let start = surveyDue, let transcripts else {
			transcriptSurvey = nil
			return nil
		}
		surveyDue = nil
		return (transcripts.shares, start)
	}

	/// Like a report of the log, this waits for what follows within the latency. The
	/// clients judge it as they judge the events of their folders.
	private func transcriptsWritten() {
		guard transcriptReport == nil else { return }
		transcriptReport = Task { [weak self] in
			try? await Task.sleep(for: Self.latency)
			guard !Task.isCancelled, let self else { return }
			self.transcriptReport = nil
			let paths = self.transcripts?.takeWritten() ?? []
			guard !paths.isEmpty else { return }
			self.deliver(paths: paths, flags: paths.map { _ in Self.fileModified })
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
	/// have no part in what comes from the second stream or from OpenCode's log.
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

	private func receive(paths: NSArray, flags: UnsafePointer<FSEventStreamEventFlags>, count: Int, fromSecond: Bool) {
		guard stream != nil else { return }
		if let exactPath {
			guard paths.contains(exactPath) else { return }
			PerfTrace.mark(.sourceFSEvent)
			request()
			return
		}
		let events = zip(paths as! [String], UnsafeBufferPointer(start: flags, count: count))
		// The second stream can start above the folders of the first one, as at the home
		// while ~/.local is missing. The system reports what happens in them to both
		// streams, and only the first one acts on it.
		let seen = events.filter { path, _ in !fromSecond || !isCovered(path) }
		let own = seen.filter { path, _ in transcripts?.isNews(path) ?? true }
		if let transcripts {
			let hasFreePlace = transcripts.followNoticed()
			if hasFreePlace || seen.contains(where: { transcripts.needsSurvey($0, flags: $1) }) { surveyTranscripts() }
		}
		guard !own.isEmpty else { return }
		deliver(paths: own.map { $0.0 }, flags: own.map { $0.1 }, openCodeOnly: fromSecond)
	}

	/// The names by which the clients know what happened behind a link. Links can lead
	/// one folder into another, and then it has a name in each. Events that were lost
	/// above a folder concern all of it.
	private func clientPaths(_ reportedPath: String, flags: FSEventStreamEventFlags) -> [String] {
		let path = reportedPath.hasSuffix("/") ? String(reportedPath.dropLast()) : reportedPath
		let lost = FSEventStreamEventFlags(kFSEventStreamEventFlagMustScanSubDirs | kFSEventStreamEventFlagRootChanged)
		return (places?.sessions ?? []).filter(\.isElsewhere).compactMap { folder in
			if path == folder.place || path.hasPrefix(folder.place + "/") {
				return folder.name + path.dropFirst(folder.place.count)
			}
			return flags & lost != 0 && folder.place.hasPrefix(path + "/") ? folder.name : nil
		}
	}

	/// Acts on one callback's events. Whatever they are, it asks for each kind of
	/// refresh at most once.
	func deliver(paths: [String], flags: [FSEventStreamEventFlags], openCodeOnly: Bool = false) {
		var decision = Self.decide(
			paths: paths,
			flags: flags,
			roots: roots,
			sourceHome: sourceHome,
			configuration: configuration,
			openCode: places?.openCode,
			openCodeOnly: openCodeOnly
		)
		// Codex and Claude judge what happens behind a link as in their own folder.
		// There is nothing in it that decides on quota.
		let named = zip(paths, flags).flatMap { path, flags in
			clientPaths(path, flags: flags).map { (path: $0, flags: flags) }
		}
		if !named.isEmpty, Self.evaluateEvents(paths: named.map { $0.path }, flags: named.map { $0.flags },
			roots: roots, sourceHome: sourceHome, configuration: configuration).sourceChanged {
			decision.sourceChanged = true
		}
		let moved = stream != nil && findPlaces() != places
		if decision.sourceChanged || decision.quotaChanged || moved { PerfTrace.mark(.sourceFSEvent) }
		if decision.quotaChanged { quotaRequest() }
		if moved {
			followPlaces()
		} else {
			watchOpenCodeLog()
			if decision.sourceChanged { request() }
		}
		onEvents?(paths, flags)
	}

	/// The database or a folder of sessions has moved, or a watched folder came or
	/// went. What happened in the new place until it is watched is unknown, so the one
	/// request for all of this comes after that.
	private func followPlaces() {
		guard move == nil else { return }
		move = Task { [weak self] in
			guard !Task.isCancelled, let self else { return }
			self.move = nil
			self.watchPlaces()
			self.request()
		}
	}

	public func stop() {
		guard let stream else { return }
		self.stream = nil
		Self.close(stream)
		if let secondStream { Self.close(secondStream) }
		secondStream = nil
		move?.cancel()
		move = nil
		openCodeLog?.cancel()
		openCodeLog = nil
		openCodeLogReport?.cancel()
		openCodeLogReport = nil
		places = nil
		transcripts?.cancel()
		transcriptSurvey?.cancel()
		transcriptSurvey = nil
		surveyDue = nil
		transcriptReport?.cancel()
		transcriptReport = nil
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
