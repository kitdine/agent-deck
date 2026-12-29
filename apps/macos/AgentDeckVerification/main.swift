import Darwin
import Foundation
import AgentDeckShared

@main
enum AgentDeckFoundationVerifier {
    static func main() async {
        let paths = Array(CommandLine.arguments.dropFirst())
        guard paths.count == 5 else {
            fail("expected the complete, partial, empty-client, legacy and schema-ahead fixture paths")
        }

        do {
            try await verify(
                completeData: Data(contentsOf: URL(fileURLWithPath: paths[0])),
                partialData: Data(contentsOf: URL(fileURLWithPath: paths[1])),
                emptyClientData: Data(contentsOf: URL(fileURLWithPath: paths[2])),
                legacyData: Data(contentsOf: URL(fileURLWithPath: paths[3])),
                schemaAheadData: Data(contentsOf: URL(fileURLWithPath: paths[4]))
            )
            print("verified AgentDeck macOS foundation fixtures and helper boundaries")
        } catch {
            fail("verification failed: \(error.localizedDescription)")
        }
    }

    private static func separatingQuota(_ snapshot: Data) throws -> (domains: NSDictionary, quota: [String: Any]) {
        guard var domains = try JSONSerialization.jsonObject(with: snapshot) as? [String: Any],
              let quota = domains.removeValue(forKey: "subscription") as? [String: Any] else { throw CocoaError(.coderReadCorrupt) }
        return (domains as NSDictionary, quota)
    }

    /// The settings are kept as they are. Quota that can be withdrawn is not,
    /// and `available` would offer it.
    private static func requireSettingsWithoutQuota(_ stored: [String: Any], from quota: [String: Any], label: String) throws {
        for setting in ["reading", "selected_clients"] {
            try require(quota[setting] != nil && stored[setting] as? NSObject == quota[setting] as? NSObject,
                        "App Group store must keep the quota setting \(setting) (\(label))")
        }
        try require(stored["available"] as? Bool == false && (stored["clients"] as? [Any])?.isEmpty == true,
                    "App Group store must not carry quota that can be withdrawn (\(label))")
        try require(Set(stored.keys) == ["available", "reading", "clients", "selected_clients"],
                    "App Group store must not add to the quota section (\(label))")
    }

    /// Holds a fixture to the fixed collection bounds the contract states, so a
    /// payload the producer cannot emit cannot pass this gate.
    private static func requirePresentationBounds(
        _ envelope: DesktopWireEnvelopeV1,
        distinguishPeriods: Bool,
        label: String
    ) throws {
        let presentation = envelope.data.usage.presentation
        try require(presentation.available, "\(label) fixture presentation is available")
        try require(
            presentation.scopes.map(\.client) == ["all", "codex", "claude", "antigravity"],
            "\(label) fixture carries exactly the four contract scopes"
        )
        try require(
            presentation.clientSubtotals.available && presentation.clientSubtotals.items.count == 9,
            "\(label) fixture carries one subtotal per period per concrete client"
        )
        for scope in presentation.scopes where scope.periods.available {
            try require(
                scope.periods.items.map(\.period) == ["today", "7d", "30d"],
                "\(label)/\(scope.client) carries every supported period in order"
            )
            try require(
                scope.daily.available && scope.daily.items.count == 90,
                "\(label)/\(scope.client) carries the bounded 90-day series"
            )
            try require(
                scope.rhythm.available && scope.rhythm.cells.count == 168,
                "\(label)/\(scope.client) carries the 7x24 rhythm grid"
            )
            try require(
                scope.pricing.available && scope.pricing.items.map(\.period) == ["today", "7d", "30d"],
                "\(label)/\(scope.client) carries one pricing record per period"
            )
            try require(
                scope.quality.available && Set(scope.quality.items.map(\.period)) == ["today", "7d", "30d"],
                "\(label)/\(scope.client) carries quality records for every period"
            )
            if distinguishPeriods {
                let totals = scope.periods.items.map(\.totals.tokens)
                try require(
                    totals[0] != totals[1] && totals[1] != totals[2],
                    "\(label)/\(scope.client) period totals distinguish the periods"
                )
            }
        }
    }

    private static func verify(
        completeData: Data,
        partialData: Data,
        emptyClientData: Data,
        legacyData: Data,
        schemaAheadData: Data
    ) async throws {
        let complete = try decodeDesktopWireEnvelopeV1(completeData)
        let partial = try decodeDesktopWireEnvelopeV1(partialData)
        try require(!complete.partial && complete.warnings.isEmpty, "complete fixture must remain complete")
        try require(partial.partial && !partial.warnings.isEmpty, "partial fixture must remain usable")
        try require(partial.data.health.available, "available sections survive a partial snapshot")

        // The production decoder must accept the exact payload the producer
        // emits when the session index is unavailable. It reports the family as
        // unavailable with an empty collection; a null collection is rejected,
        // which is why the producer must never emit one.
        try require(
            !partial.data.sessions.periods.available && partial.data.sessions.periods.items.isEmpty,
            "an unavailable session index reports an empty period family"
        )
        try requirePresentationBounds(complete, distinguishPeriods: true, label: "complete")

        // A concrete client with no data keeps its record and reports that no
        // family was supplied, rather than presenting synthetic zeros.
        let emptyClient = try decodeDesktopWireEnvelopeV1(emptyClientData)
        try requirePresentationBounds(emptyClient, distinguishPeriods: false, label: "empty-client")
        let emptyScope = emptyClient.data.usage.presentation.scopes.first { $0.client == "claude" }
        try require(emptyScope != nil, "the empty-client fixture keeps the claude record")
        if let emptyScope {
            try require(
                !emptyScope.periods.available && emptyScope.periods.items.isEmpty
                    && !emptyScope.daily.available && emptyScope.daily.items.isEmpty
                    && !emptyScope.quality.available && emptyScope.quality.items.isEmpty
                    && !emptyScope.pricing.available && emptyScope.pricing.items.isEmpty
                    && !emptyScope.rhythm.available && emptyScope.rhythm.cells.isEmpty,
                "an empty concrete client reports unavailable families with empty collections"
            )
        }

        // Both additive families are absent from a legacy v1 payload. It decodes
        // as unavailable rather than failing, and wire_version stays 1.
        let legacy = try decodeDesktopWireEnvelopeV1(legacyData)
        try require(legacy.data.health.checks.isEmpty, "legacy health check list remains empty")
        let oldCheck = try JSONDecoder().decode(DesktopHealthCheckV1.self, from: Data(#"{"name":"database","status":"ok","count":23}"#.utf8))
        try require(oldCheck.supportedCount == nil, "old check omits supported count")
        let ahead = try decodeDesktopWireEnvelopeV1(schemaAheadData)
        let schema = ahead.data.health.checks.first { $0.code == "schema_ahead" }
        let hook = ahead.data.health.checks.first { $0.code == "hook_deliveries_dropped" }
        try require(ahead.data.wireVersion == 1 && ahead.partial && !ahead.data.provider.available && !ahead.data.usage.available && !ahead.data.sessions.available && ahead.data.health.available, "schema-ahead section availability")
        try require(ahead.warnings.contains("sessions_unavailable"), "independent session warning survives")
		try require(schema?.count == 99 && schema?.supportedCount == DesktopServingGenerationV2.maximumSupportedCoreSchema && schema?.recoveryCommand == nil, "schema version pair")
		try require(DesktopServingGenerationV2.maximumSupportedCoreSchema == 46
			&& DesktopServingGenerationV2.supportedSessionSchema == 2
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 31, current: 32)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 32, current: 31)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 30, current: 32)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 31, current: 33)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 32, current: 33)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 33, current: 32)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 31, current: 35)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 34, current: 35)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 35, current: 34)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 35, current: 36)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 30, current: 36)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 36, current: 35)
			&& (31...36).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 37) }
			&& (31...36).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 38) }
			&& (31...36).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 39) }
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 37, current: 37)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 37, current: 38)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 38, current: 38)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 38, current: 37)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 37, current: 39)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 38, current: 39)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 39, current: 39)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 39, current: 38)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 40)
			&& (31...39).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 40) }
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 39)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 41, current: 40)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 41)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 41, current: 41)
			&& (31...39).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 41) }
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 42, current: 41)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 41, current: 42)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 42, current: 42)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 40, current: 42)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 43, current: 42)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 43, current: 43)
			&& (31...42).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 43) }
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 44, current: 43)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 44, current: 44)
			&& (31...43).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 44) }
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 45, current: 44)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 45, current: 45)
			&& (31...44).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 45) }
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 46, current: 45), "serving schema transition through 45")
		try require(DesktopServingGenerationV2.compatibleCoreSchema(stored: 45, current: 46)
			&& DesktopServingGenerationV2.compatibleCoreSchema(stored: 46, current: 46)
			&& (31...44).allSatisfy { !DesktopServingGenerationV2.compatibleCoreSchema(stored: $0, current: 46) }
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 47, current: 46)
			&& !DesktopServingGenerationV2.compatibleCoreSchema(stored: 47, current: 47), "serving schema transition to 46")
        try require(hook?.count == 2 && hook?.supportedCount == nil && hook?.recoveryCommand == nil, "Hook refusal count")

        try require(legacy.data.wireVersion == 1, "the legacy fixture stays at wire version 1")
        try require(
            !legacy.data.usage.presentation.available && legacy.data.usage.presentation.scopes.isEmpty,
            "a legacy payload decodes presentation as unavailable"
        )
        try require(
            !legacy.data.sessions.periods.available && legacy.data.sessions.periods.items.isEmpty,
            "a legacy payload decodes the session period family as unavailable"
        )

        let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
        let bundleURL = try makeEmbeddedHelperBundle(in: temporaryDirectory, script: "#!/bin/sh\nexit 0\n")

        let recordingProcess = VerifierProcess(
			behaviors: [
				.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream())),
				.output(HelperProcessOutput(exitStatus: 0, stdout: completeData)),
			]
        )
        let embeddedRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
            process: recordingProcess,
            environment: ["HOME": "/tmp/agentdeck-fixture-home", "PATH": "/tmp/untrusted-path"],
            timeout: .seconds(1)
        )
        _ = try await embeddedRunner.snapshot()
        let invocations = await recordingProcess.recordedInvocations()
        try require(invocations.count == 3, "expected one global scan followed by one streamed snapshot")
        // State location is resolved before the scan and snapshot.
        try require(invocations[0].arguments == ["desktop", "state-location", "--format", "json"], "state-location must precede direct state probes")
        for invocation in invocations {
            try require(
                invocation.executableURL.path == bundleURL.appendingPathComponent("Contents/Helpers/agentdeck").path,
                "host must not resolve agentdeck from PATH"
            )
        }
        try require(
            invocations[1].arguments == ["--format", "ndjson", "scan"],
            "the global scan must use the approved event-stream argument array"
        )
        let snapshotArguments = invocations[2].arguments
        try require(
            snapshotArguments.dropLast() == ["--format", "json", "desktop", "snapshot", "--wire-version", "1", "--recent-limit", "6", "--stream", "--request-id"]
                && snapshotArguments.last.flatMap { UUID(uuidString: $0) } != nil,
            "helper command must use the approved argument array and a quota request ID"
        )

        let partialRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
			process: VerifierProcess(behaviors: [
				.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream())),
				.output(HelperProcessOutput(exitStatus: 0, stdout: partialData)),
			])
        )
        let partialEnvelope = try await partialRunner.snapshot()
        try require(partialEnvelope.partial, "partial helper output must be returned, not discarded")

        let unsupportedData = try replacingWireVersion(in: completeData, with: 2)
        let unsupportedRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
			process: VerifierProcess(behaviors: [
				.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream())),
				.output(HelperProcessOutput(exitStatus: 0, stdout: unsupportedData)),
			])
        )
        try await expectDesktopWireError(.unsupportedWireVersion(2)) {
            _ = try await unsupportedRunner.snapshot()
        }

        let failureRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
            process: VerifierProcess(
                behavior: .output(
                    HelperProcessOutput(
                        exitStatus: 23,
                        stdout: Data(),
                        stderr: Data("credential=never-log-this".utf8)
                    )
                )
            )
        )
        try await expectHelperError(.nonZeroExit(23)) {
            _ = try await failureRunner.snapshot()
        }

        let timeoutRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
            process: VerifierProcess(behavior: .helperError(.timedOut))
        )
        try await expectHelperError(.timedOut) {
            _ = try await timeoutRunner.snapshot()
        }

        let cancellationRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
            process: VerifierProcess(behavior: .cancellation)
        )
        try await expectHelperError(.cancelled) {
            _ = try await cancellationRunner.snapshot()
        }

        let limitedRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
            process: VerifierProcess(
                behavior: .output(HelperProcessOutput(exitStatus: 0, stdout: Data(), stdoutTruncated: true))
            )
        )
        try await expectHelperError(.outputLimitExceeded) {
            _ = try await limitedRunner.snapshot()
        }

		let scanText = String(decoding: successfulScanStream(), as: UTF8.self)
		let timeoutScript = """
		#!/bin/sh
		if [ "$4" = "ndjson" ] && [ "$5" = "scan" ]; then
		cat <<'AGENTDECK_SCAN'
		\(scanText)AGENTDECK_SCAN
		exit 0
		fi
		sleep 1
		"""
		try Data(timeoutScript.utf8).write(
            to: bundleURL.appendingPathComponent("Contents/Helpers/agentdeck"),
            options: .atomic
        )
        try FileManager.default.setAttributes(
            [.posixPermissions: 0o700],
            ofItemAtPath: bundleURL.appendingPathComponent("Contents/Helpers/agentdeck").path
        )
        let realTimeoutRunner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
            timeout: .milliseconds(20)
        )
        try await expectHelperError(.timedOut) {
            _ = try await realTimeoutRunner.snapshot()
        }

        let snapshotStore = AppGroupSnapshotStore(directoryURL: temporaryDirectory.appendingPathComponent("AppGroup"))
        let projection = AppGroupDesktopSnapshotV1(envelope: complete)
        try snapshotStore.write(projection)
        let restoredProjection = try snapshotStore.read()
        let written = try separatingQuota(JSONEncoder().encode(projection))
        let restored = try separatingQuota(JSONEncoder().encode(restoredProjection))
        try require(restored.domains == written.domains, "App Group store must round-trip atomically")
        try require(written.quota["available"] as? Bool == true && (written.quota["clients"] as? [Any])?.isEmpty == false,
                    "complete fixture must carry quota to keep out of the App Group store")
        try requireSettingsWithoutQuota(separatingQuota(Data(contentsOf: snapshotStore.snapshotURL)).quota, from: written.quota, label: "file")
        try requireSettingsWithoutQuota(restored.quota, from: written.quota, label: "read back")
        let persisted = try String(contentsOf: snapshotStore.snapshotURL, encoding: .utf8)
        try require(!persisted.contains("session_id") && !persisted.contains("session-1"), "App Group data must omit session identity")
        try require(!persisted.contains("recovery_command") && !persisted.contains("credential"), "App Group data must omit sensitive fields")

        try require(
            DesktopLogPolicy.snapshotEvent(for: complete) == "desktop_snapshot_complete",
            "OSLog policy must use a fixed snapshot classification"
        )
        try require(
            DesktopLogPolicy.helperFailureEvent(.nonZeroExit(23)) == "embedded_helper_failed",
            "OSLog policy must not include helper output or exit detail"
        )
    }
}

private enum VerificationError: Error, LocalizedError {
    case failed(String)

    var errorDescription: String? {
        switch self {
        case let .failed(message):
            return message
        }
    }
}

private func require(_ condition: @autoclosure () -> Bool, _ message: String) throws {
    guard condition() else {
        throw VerificationError.failed(message)
    }
}

private func expectDesktopWireError(
    _ expected: DesktopWireError,
    operation: () async throws -> Void
) async throws {
    do {
        try await operation()
        throw VerificationError.failed("expected desktop wire error \(expected)")
    } catch let error as DesktopWireError {
        try require(error == expected, "unexpected desktop wire error")
    }
}

private func expectHelperError(
    _ expected: HelperExecutionError,
    operation: () async throws -> Void
) async throws {
    do {
        try await operation()
        throw VerificationError.failed("expected helper error \(expected)")
    } catch let error as HelperExecutionError {
		try require(error == expected, "unexpected helper error: got \(error), expected \(expected)")
    }
}

private func replacingWireVersion(in data: Data, with version: Int) throws -> Data {
    guard var envelope = try JSONSerialization.jsonObject(with: data) as? [String: Any],
          var snapshot = envelope["data"] as? [String: Any]
    else {
        throw VerificationError.failed("fixture is not a desktop envelope")
    }
    snapshot["wire_version"] = version
    envelope["data"] = snapshot
    return try JSONSerialization.data(withJSONObject: envelope)
}

private func makeEmbeddedHelperBundle(in temporaryDirectory: URL, script: String) throws -> URL {
    let fileManager = FileManager.default
    let bundleURL = temporaryDirectory.appendingPathComponent("AgentDeck.app", isDirectory: true)
    let helperURL = bundleURL
        .appendingPathComponent("Contents", isDirectory: true)
        .appendingPathComponent("Helpers", isDirectory: true)
        .appendingPathComponent("agentdeck", isDirectory: false)
    try fileManager.createDirectory(at: helperURL.deletingLastPathComponent(), withIntermediateDirectories: true)
    try Data(script.utf8).write(to: helperURL, options: .atomic)
    try fileManager.setAttributes([.posixPermissions: 0o700], ofItemAtPath: helperURL.path)
    return bundleURL
}

private enum VerifierProcessBehavior: Sendable {
    case output(HelperProcessOutput)
    case helperError(HelperExecutionError)
    case cancellation
}

private struct VerifierInvocation: Sendable {
    let executableURL: URL
    let arguments: [String]
}

private actor VerifierProcess: EmbeddedHelperProcess {
	private var behaviors: [VerifierProcessBehavior]
    private var invocations = [VerifierInvocation]()

    init(behavior: VerifierProcessBehavior) {
		behaviors = [behavior]
	}

	init(behaviors: [VerifierProcessBehavior]) {
		precondition(!behaviors.isEmpty)
		self.behaviors = behaviors
    }

    func run(
        executableURL: URL,
        arguments: [String],
        environment _: [String: String],
        timeout _: Duration
    ) async throws -> HelperProcessOutput {
        invocations.append(VerifierInvocation(executableURL: executableURL, arguments: arguments))
		if arguments == ["desktop", "state-location", "--format", "json"] {
            return HelperProcessOutput(exitStatus: 0, stdout: Data(#"{"schema_version":1,"command":"desktop.state-location","partial":false,"data":{"installed":false,"state_root":"/tmp/agentdeck-fixture-home/.agentdeck"}}"#.utf8))
        }
        let behavior = behaviors.count == 1 ? behaviors[0] : behaviors.removeFirst()
		switch behavior {
        case let .output(output):
            return output
        case let .helperError(error):
            throw error
        case .cancellation:
            throw CancellationError()
        }
    }

	func runLines(
		executableURL: URL,
		arguments: [String],
		environment: [String: String],
		timeout: Duration,
		maximumLineBytes: Int,
		maximumLines: Int,
		onLine: @escaping @Sendable (Data) -> Void
	) async throws -> HelperProcessLinesOutput {
		let output = try await run(executableURL: executableURL, arguments: arguments, environment: environment, timeout: timeout)
		let bytes = [UInt8](output.stdout)
		let slices = bytes.split(separator: UInt8(0x0A), omittingEmptySubsequences: true)
		let lines = slices.map { Data($0) }
		let truncated = output.stdoutTruncated || lines.count > maximumLines || lines.contains { $0.count > maximumLineBytes }
		let bounded = Array(lines.prefix(maximumLines)).map { Data($0.prefix(maximumLineBytes)) }
		for line in bounded {
			onLine(line)
		}
		return HelperProcessLinesOutput(exitStatus: output.exitStatus, stdoutLines: bounded, stdoutBytes: output.stdout.count, stderr: output.stderr, stdoutLineTruncated: truncated, stderrTruncated: output.stderrTruncated)
	}

    func recordedInvocations() -> [VerifierInvocation] {
        invocations
    }
}

private func successfulScanStream() -> Data {
	let domain = #"{"state":"pending","committed":0,"total":0,"skipped":0}"#
	let completed = #"{"state":"completed","committed":0,"total":0,"skipped":0}"#
	return Data(([
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:00Z","type":"progress","scope":"both","data":{"sequence":0,"stage":"waiting","usage":\#(domain),"session":\#(domain)},"partial":false}"#,
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:01Z","type":"progress","scope":"both","data":{"sequence":1,"stage":"checking","usage":\#(domain),"session":\#(domain)},"partial":false}"#,
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:02Z","type":"progress","scope":"both","data":{"sequence":2,"stage":"completed","usage":\#(completed),"session":\#(completed)},"partial":false}"#,
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:02Z","type":"result","scope":"both","data":{"scope":"both","usage":{"state":"completed","duration_ms":1},"session":{"state":"completed","duration_ms":1}},"partial":false}"#,
	].joined(separator: "\n") + "\n").utf8)
}

private func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data("AgentDeck macOS foundation verifier: \(message)\n".utf8))
    exit(EXIT_FAILURE)
}
