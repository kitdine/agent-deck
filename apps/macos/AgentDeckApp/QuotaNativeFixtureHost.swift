#if DEBUG && !AGENTDECK_PERF
@_spi(DesktopApp) import AgentDeckShared
import AppKit
import CryptoKit
import Darwin
import Foundation
import WidgetKit

/// Only the signed acceptance identity can instantiate this driver.
final class QuotaNativeFixtureHost: Sendable {
	private struct FileID: Decodable, Equatable {
		let device, inode: UInt64

		static func read(_ url: URL) throws -> Self {
			var s = stat()
			guard lstat(url.path, &s) == 0, s.st_uid == geteuid(),
				s.st_mode & mode_t(S_IFMT | 0o7777) == mode_t(S_IFDIR | 0o700),
				let canonical = realpath(url.path, nil)
			else { throw POSIXError(.EACCES) }
			defer { free(canonical) }
			guard String(cString: canonical) == url.path else { throw POSIXError(.EACCES) }
			return Self(device: UInt64(bitPattern: Int64(s.st_dev)), inode: s.st_ino)
		}
	}

	private struct Binding: Decodable {
		let run: String
		let home, state: FileID
	}

	struct Request: Decodable {
		let version, step: Int
		let action, fault: String
		let full_refresh: Bool
	}

	private let binding: Binding
	fileprivate let home: URL
	private let state: URL
	fileprivate let output: URL
	private let processSession = UUID().uuidString
	// This counter is shared by the host loop and the publisher callback.
	private let reloadJournal = ReloadJournal()
	private var widgetKind: String { "com.kitdine.agentdeck.acceptance.widget.quota." + binding.run }

	private final class ReloadJournal: @unchecked Sendable {
		private let lock = NSLock()
		private var attempts = 0

		func checkpoint(_ write: (Int) throws -> Void) {
			lock.withLock { _ = try? write(attempts) }
		}
		func record(_ write: () throws -> Void) {
			lock.withLock {
				attempts += 1
				try? write()
			}
		}
	}

	static func open(environment: [String: String], bundle: Bundle = .main) throws -> QuotaNativeFixtureHost? {
		let prefix = "com.kitdine.agentdeck.acceptance.quota."
		let identity = bundle.bundleIdentifier ?? ""
		guard environment["AGENTDECK_QUOTA_FIXTURE_RUN"] != nil || identity.hasPrefix(prefix) else { return nil }
		guard let run = environment["AGENTDECK_QUOTA_FIXTURE_RUN"],
			run.wholeMatch(of: /[a-z0-9]{12}/) != nil,
			identity == prefix + run,
			bundle.object(forInfoDictionaryKey: "AgentDeckQuotaFixtureWidgetKind") as? String
				== "com.kitdine.agentdeck.acceptance.widget.quota." + run,
			AppGroupSnapshotStore.appGroupIdentifier.wholeMatch(of: /[A-Z0-9]{10}\.group\.com\.kitdine\.agentdeck\.acceptance\.quota\.[a-z0-9]{12}/) != nil,
			AppGroupSnapshotStore.appGroupIdentifier.hasSuffix(".group." + identity),
			let home = try debugTestHome(environment: environment),
			home.path == "/private/tmp/agentdeck-menubar-acceptance.\(run)/home",
			environment["HOME"] == home.path
		else { throw POSIXError(.EACCES) }
		return try Self(home: home, run: run)
	}

	private init(home: URL, run: String) throws {
		self.home = home
		state = home.appendingPathComponent(".agentdeck-dev")
		output = home.deletingLastPathComponent().appendingPathComponent("events")
		binding = try Self.decode(Binding.self, home.appendingPathComponent("quota-native-binding.json"))
		guard binding.run == run else { throw POSIXError(.EACCES) }
		try checkRoots()
		NSLog("agentdeck-debug-quota-native-host-v1")
	}

	fileprivate func checkRoots() throws {
		guard try FileID.read(home) == binding.home, try FileID.read(state) == binding.state else {
			throw POSIXError(.EACCES)
		}
	}

	func helperEnvironment() throws -> [String: String] {
		try checkRoots()
		return [
			"HOME": home.path, "CFFIXED_USER_HOME": home.path,
			"LANG": "en_US_POSIX", "LC_ALL": "en_US_POSIX", "TZ": "UTC",
			"PATH": home.appendingPathComponent("bin").path,
			"TMPDIR": home.deletingLastPathComponent().appendingPathComponent("tmp").path,
			"AGENTDECK_QUOTA_FIXTURE_RUN": binding.run,
		]
	}

	private static func decode<T: Decodable>(_ type: T.Type, _ url: URL) throws -> T {
		let data = try AppGroupSnapshotBytes.readBounded(at: url)
		guard data.count <= 8192 else { throw POSIXError(.EFBIG) }
		return try JSONDecoder().decode(type, from: data)
	}

	func now() -> Date {
		struct Clock: Decodable { let now: String }
		let format = ISO8601DateFormatter()
		guard let clock = try? Self.decode(Clock.self, home.appendingPathComponent("clock.json")),
			let instant = format.date(from: clock.now) else { return Date() }
		return instant
	}

	fileprivate func request() -> Request? {
		guard (try? FileID.read(home)) == binding.home,
			let request = try? Self.decode(Request.self, home.appendingPathComponent("host-request.json")),
			request.version == 1, request.step >= 0 else { return nil }
		return request
	}

	func store() -> AppGroupSnapshotStore {
		AppGroupSnapshotStore.quotaNativeFixture(directory: home.appendingPathComponent("app-group")) { [self] operation, client in
			try checkRoots()
			guard let current = request() else { return }
			let key = operation.rawValue
			try event(["source_operation": key, "client": client ?? "", "step": current.step], in: output)
			if current.action == "interrupt-approval", operation == .approvalWrite {
				// The prepared draft has already been read back. Exit without
				// unwinding, so the source writer leaves that draft on disk.
				_exit(74)
			}
			if Self.blocks(operation, fault: current.fault, action: current.action) {
				try event(["injected_failure": key, "step": current.step], in: output)
				throw POSIXError(.EIO)
			}
		}
	}

	static func blocks(_ operation: QuotaNativeFixtureOperation, fault: String, action: String) -> Bool {
		switch operation {
		case .draftWrite, .draftRemove:
			return ["snapshot-write", "all-writes", "all-channels"].contains(fault)
		case .denyWrite:
			return ["deny-write", "all-writes", "all-channels"].contains(fault)
		case .approvalWrite:
			return ["approval-write", "all-writes", "all-channels"].contains(fault)
		case .denyReadBack:
			return action == "deny-readback"
		case .faultWrite:
			return fault == "all-channels"
		case .approvalReadBack:
			return false
		}
	}

	private func reloadFiles() throws -> [String: String] {
		let group = home.appendingPathComponent("app-group", isDirectory: true)
		let receiptName = "quota-visibility-v1.json"
		func digest(_ data: Data) -> String {
			SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
		}
		var files = [receiptName: "absent"]
		var clients: [String: [String: Any]] = [:]
		do {
			let receipt = try AppGroupSnapshotBytes.readBounded(at: group.appendingPathComponent(receiptName))
			guard let decoded = try JSONSerialization.jsonObject(with: receipt) as? [String: Any],
				let positions = decoded["clients"] as? [String: [String: Any]]
			else { throw POSIXError(.EINVAL) }
			files[receiptName] = digest(receipt)
			clients = positions
		} catch AppGroupSnapshotByteReadError.missing {
			// A legacy-only rewrite can legitimately precede the first receipt.
		}
		var names = ["desktop-snapshot-v1.json", "quota-delivery-fault-v1"]
		for (client, facts) in clients where facts["allowed"] as? Bool == true {
			guard DesktopSubscriptionClientV1.supportedClients.contains(client),
				let publication = facts["publication_id"] as? UInt64, publication > 0
			else { throw POSIXError(.EINVAL) }
			names.append("quota-snapshot-v1.\(client).\(publication).json")
		}
		for name in names {
			do {
				files[name] = digest(try AppGroupSnapshotBytes.readBounded(at: group.appendingPathComponent(name)))
			} catch AppGroupSnapshotByteReadError.missing {
				files[name] = "absent"
			}
		}
		return files
	}

	func publisher(store: AppGroupSnapshotStore) -> WidgetSnapshotPublisher {
		WidgetSnapshotPublisher(store: store, reloader: .init { [self] kinds in
			if kinds.contains(.quota), let request = request() {
				let files = try? reloadFiles()
				reloadJournal.record {
					try event(["reload_intent": UUID().uuidString, "step": request.step,
							   "source_files": files as Any? ?? NSNull(), "action": request.action], in: output)
				}
			}
		}, now: { [self] in now() })
	}

	@MainActor func run(coordinator: DesktopRefreshCoordinator, model: MenuBarViewModel,
						publisher: WidgetSnapshotPublisher) async {
		let center = NSWorkspace.shared.notificationCenter
		let watches = [(NSWorkspace.willSleepNotification, "will-sleep"), (NSWorkspace.didWakeNotification, "did-wake")].map { notification, kind in
			center.addObserver(forName: notification, object: nil, queue: .main) { [self] _ in
				if let current = request() {
					reloadJournal.checkpoint { attempts in
						try event(["sleep_event": kind, "step": current.step, "reload_attempts": attempts], in: output)
					}
				}
			}
		}
		defer { watches.forEach { center.removeObserver($0) } }
		var lastStep = -1
		var requestedReloads = Set<String>()
		var closedReloadObservations = Set<Int>()
		var writerLease: FileHandle?
		defer { try? writerLease?.close() }
		while !Task.isCancelled {
			if let next = request(), next.step > lastStep {
				lastStep = next.step
				reloadJournal.checkpoint { attempts in
					try event(["reload_observation": "opened", "step": next.step,
							   "reload_attempts": attempts], in: output)
				}
				if next.action == "lease-held" {
					let url = home.appendingPathComponent("app-group/quota-writer-v1.lock")
					let fd = Darwin.open(url.path, O_RDONLY | O_CLOEXEC | O_NOFOLLOW)
					if fd >= 0 {
						if flock(fd, LOCK_EX | LOCK_NB) == 0 {
							writerLease = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
							try? event(["writer_lease": "held", "step": next.step], in: output)
						} else { close(fd) }
					}
				} else if next.action == "lease-released" {
					try? writerLease?.close()
					writerLease = nil
					try? event(["writer_lease": "released", "step": next.step], in: output)
				}
				if next.full_refresh || next.action == "all" || next.action == "restart" {
					await coordinator.requestFullRefresh(trigger: .startup)
				} else if ["periodic", "claude-periodic", "agy-usage"].contains(next.action) {
					await coordinator.requestQuotaRefresh(manual: false)
				} else {
					await coordinator.requestLocalQuotaRefresh()
				}
				let clients = model.quotaClients
				let counts = Dictionary(uniqueKeysWithValues: clients.map { ($0.client, $0.windows.count) })
				let snapshot = model.snapshot
				let transaction = snapshot?.subscription.delivery?.transaction
				let figures = (try? JSONEncoder().encode(clients)).flatMap { try? JSONSerialization.jsonObject(with: $0) }
				try? event(["step": next.step, "action": next.action, "windows": counts,
							"full_refresh": next.full_refresh || next.action == "all" || next.action == "restart",
							"desktop_envelope": snapshot != nil,
							"quota_available": snapshot?.subscription.available as Any? ?? NSNull(),
							"clients": figures ?? NSNull(),
							"withdrawal_timing": await publisher.quotaNativeFixtureTiming(),
							"desktop_revision": transaction?.revision as Any? ?? NSNull(),
							"core_epoch": transaction?.coreEpoch as Any? ?? NSNull()],
						   in: home, filename: "host-ack-\(next.step).json")
			}
			struct ReloadBatch: Decodable {
				struct Reload: Decodable {
					let id, origin: String
					let destination_files: [String: String]?
					let readback_uptime_ns: UInt64?
				}
				let step: Int
				let requests: [Reload]
			}
			if let batch = try? Self.decode(ReloadBatch.self, home.appendingPathComponent("widget-reload.json")) {
				for item in batch.requests where requestedReloads.insert(item.id).inserted {
					WidgetCenter.shared.reloadTimelines(ofKind: widgetKind)
					reloadJournal.record {
						try event(["reload_request": item.id, "reload_origin": item.origin, "step": batch.step,
								   "destination_files": item.destination_files as Any? ?? NSNull(),
								   "readback_uptime_ns": item.readback_uptime_ns as Any? ?? NSNull()], in: output)
					}
				}
				if batch.step == lastStep, closedReloadObservations.insert(batch.step).inserted {
					reloadJournal.checkpoint { attempts in
						try event(["reload_observation": "closed", "step": batch.step,
								   "reload_attempts": attempts], in: output)
					}
				}
			}
			try? await Task.sleep(for: .milliseconds(100))
		}
	}

	fileprivate func event(_ fields: [String: Any], in directory: URL, filename: String? = nil) throws {
		guard try FileID.read(home) == binding.home else { throw POSIXError(.EACCES) }
		let record = fields.merging([
			"wall": Date().timeIntervalSince1970,
			"uptime_ns": clock_gettime_nsec_np(CLOCK_UPTIME_RAW),
			"continuous_ns": clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW),
			"pid": getpid(), "process_session": processSession, "run": binding.run,
		]) { old, _ in old }
		let data = try JSONSerialization.data(withJSONObject: record, options: [.sortedKeys])
		let url = directory.appendingPathComponent(filename ?? "source-\(UUID().uuidString).json")
		try data.write(to: url, options: .withoutOverwriting)
	}
}

/// The seed has already run the producer for scripted steps. Read the real
/// helper projection without launching a second write. The saved frame for a
/// late reply is the prior helper's actual output, including its revision.
actor QuotaNativeFixtureTransport: DesktopQuotaRefreshing {
	let runner: EmbeddedHelperRunner
	let host: QuotaNativeFixtureHost

	init(runner: EmbeddedHelperRunner, host: QuotaNativeFixtureHost) {
		self.runner = runner
		self.host = host
	}

	func refreshQuota(manual: Bool) async -> [DesktopQuotaAlertV1] {
		guard manual, (try? host.checkRoots()) != nil else { return [] }
		return await runner.refreshQuota(manual: true)
	}

	func refreshExplicitQuota() async -> [DesktopQuotaAlertV1] {
		guard (try? host.checkRoots()) != nil else { return [] }
		return await runner.refreshExplicitQuota()
	}

	func acknowledgeQuotaAlerts(ids: [String]) async {}

	func fetchSubscription() async -> DesktopSubscriptionSnapshotV1? {
		let before = host.request()
		let path = host.home.appendingPathComponent("quota-native-late-frame.json")
		if let before, before.action == "late", let raw = try? AppGroupSnapshotBytes.readBounded(at: path),
			let old = try? JSONDecoder().decode(DesktopSubscriptionSnapshotV1.self, from: raw),
			let revision = old.delivery?.transaction?.revision {
			try? host.event(["replayed_revision": revision, "step": before.step], in: host.output)
			return old
		}
		let started = clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW)
		let view = await runner.fetchSubscription()
		if let before, before.action == "comparison-timeout" {
			let finished = clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW)
			try? host.event(["comparison_transport_returned": true, "step": before.step,
							 "comparison_decoded": view != nil,
							 "comparison_started_continuous_ns": started,
							 "comparison_finished_continuous_ns": finished,
							 "comparison_elapsed_ns": finished - started], in: host.output)
		}
		if let view, view.clients.contains(where: { !$0.windows.isEmpty }),
			!FileManager.default.fileExists(atPath: path.path), (try? host.checkRoots()) != nil,
			let bytes = try? JSONEncoder().encode(view) {
			try? bytes.write(to: path, options: .withoutOverwriting)
		}
		return view
	}
}
#endif
