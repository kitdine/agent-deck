#if DEBUG && !AGENTDECK_PERF
import Darwin
import Foundation
import WidgetKit

/// Sampling belongs only to the suite's uniquely named signed extension.
struct QuotaNativeWidgetSampler: Sendable {
	struct Authorization: Sendable {
		let publications: [String: AppGroupAuthorizedQuota.Publication]
		let wall: TimeInterval
		let uptime: UInt64
	}

	private struct Command: Decodable {
		let version, step: Int
		let run, action: String
	}

	private let run: String
	private let reader: WidgetSnapshotReader

	init?(identity: String? = Bundle.main.bundleIdentifier, group: String = WidgetSnapshotReader.appGroupIdentifier) {
		guard let match = identity?.wholeMatch(of: /com\.kitdine\.agentdeck\.acceptance\.quota\.([a-z0-9]{12})\.widget/),
			group.wholeMatch(of: /[A-Z0-9]{10}\.group\.com\.kitdine\.agentdeck\.acceptance\.quota\.[a-z0-9]{12}/) != nil,
			group.hasSuffix(".group.com.kitdine.agentdeck.acceptance.quota." + String(match.1)),
			let reader = WidgetSnapshotReader(appGroupIdentifier: group)
		else { return nil }
		run = String(match.1)
		self.reader = reader
	}

	static var isDedicatedIdentity: Bool {
		Bundle.main.bundleIdentifier?.hasPrefix("com.kitdine.agentdeck.acceptance.quota.") == true
	}

	static var dedicatedKind: String {
		guard let match = Bundle.main.bundleIdentifier?.wholeMatch(
			of: /com\.kitdine\.agentdeck\.acceptance\.quota\.([a-z0-9]{12})\.widget/
		) else { return "com.kitdine.agentdeck.acceptance.widget.invalid" }
		let expected = "com.kitdine.agentdeck.acceptance.widget.quota." + String(match.1)
		guard Bundle.main.object(forInfoDictionaryKey: "AgentDeckQuotaFixtureWidgetKind") as? String == expected
		else { return "com.kitdine.agentdeck.acceptance.widget.invalid" }
		return expected
	}

	private func command() -> Command? {
		let url = reader.directoryURL.appendingPathComponent("quota-acceptance-control.json")
		guard let bytes = try? AppGroupSnapshotBytes.readBounded(at: url),
			bytes.count <= 8192, let value = try? JSONDecoder().decode(Command.self, from: bytes),
			value.version == 1, value.run == run
		else { return nil }
		return value
	}

	private final class Observation: @unchecked Sendable {
		private let lock = NSLock()
		private var captured: Authorization?

		func set(_ item: Authorization?) { lock.withLock { captured = item } }
		func get() -> Authorization? { lock.withLock { captured } }
	}

	func sample<T>(
		_ provider: String, family: WidgetFamily, _ build: (WidgetSnapshotLoader) -> T,
		entries: (T) -> [AgentDeckWidgetEntry]
	) -> T {
		guard let request = command() else {
			return build(WidgetSnapshotLoader(reader: nil))
		}
		let observation = Observation()
		let eventID = UUID().uuidString
		record(provider, "requested", request: request, eventID: eventID)
		let outcome = build(WidgetSnapshotLoader(
			reader: reader,
			beforeFinalQuotaCheck: { pause(provider, "before-lock", request: request, eventID: eventID) },
			afterFinalQuotaCheck: { observation.set($0) }
		))
		let authorization = observation.get()
		let values = entries(outcome).map { entry -> [String: Any] in
			let windows = entry.quota?.clients.map { ($0.client, $0.windows.count) } ?? []
			let figures = entry.quota.flatMap { try? JSONEncoder().encode($0) }
				.flatMap { try? JSONSerialization.jsonObject(with: $0) } ?? NSNull()
			let presentation = entry.surfaceModel.presentedQuotaClients(family: family).map {
				["client": $0.id, "windows": $0.windows.count] as [String: Any]
			}
			return ["windows": Dictionary(uniqueKeysWithValues: windows), "quota": figures,
					"presented": presentation, "family": String(describing: family),
					"entry_wall": entry.date.timeIntervalSince1970, "presentation_wall": entry.presentationDate.timeIntervalSince1970,
					"legacy": entry.quotaCarriedOver.sorted()]
		}
		let facts: [String: Any] = [
			"entries": values,
			"authorized_wall": authorization?.wall as Any? ?? NSNull(),
			"authorized_uptime_ns": authorization?.uptime as Any? ?? NSNull(),
			"publications": authorization?.publications.mapValues { ["publication_id": $0.id, "withdrawal_sequence": $0.withdrawalSequence] } ?? [:],
		]
		record(provider, "sealed", request: request, eventID: eventID, fields: facts)
		pause(provider, "after-lock", request: request, eventID: eventID)
		record(provider, "returning", request: request, eventID: eventID)
		return outcome
	}

	private func pause(_ provider: String, _ point: String, request: Command, eventID: String) {
		guard request.action == "pause-\(provider)-\(point)", command()?.step == request.step else { return }
		record(provider, point, request: request, eventID: eventID)
		let start = clock_gettime_nsec_np(CLOCK_UPTIME_RAW)
		while clock_gettime_nsec_np(CLOCK_UPTIME_RAW) - start < 30_000_000_000 {
			if command()?.action == "release-widget" {
				record(provider, "released", request: request, eventID: eventID)
				return
			}
			Thread.sleep(forTimeInterval: 0.05)
		}
		record(provider, "barrier-timeout", request: request, eventID: eventID)
	}

	private func record(_ provider: String, _ stage: String, request: Command, eventID: String, fields: [String: Any] = [:]) {
		let record = fields.merging([
			"run": run, "step": request.step, "sample": eventID, "provider": provider, "stage": stage,
			"wall": Date().timeIntervalSince1970, "uptime_ns": clock_gettime_nsec_np(CLOCK_UPTIME_RAW),
			"pid": getpid(),
		]) { old, _ in old }
		let path = reader.directoryURL.appendingPathComponent("quota-evidence-\(UUID().uuidString).json")
		do {
			let data = try JSONSerialization.data(withJSONObject: record, options: [.sortedKeys])
			let fd = open(path.path, O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC | O_NOFOLLOW, mode_t(0o600))
			guard fd >= 0 else { return }
			let file = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
			try file.write(contentsOf: data)
			try file.close()
			NSLog("agentdeck-debug-quota-native-widget-v1 %@ %@", provider, stage)
		} catch {
			NSLog("agentdeck-debug-quota-native-widget-v1 sample unavailable")
		}
	}
}
#endif
