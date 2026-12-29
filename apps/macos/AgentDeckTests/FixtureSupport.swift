import Foundation
@testable import AgentDeckShared

func desktopFixtureURL(_ name: String) -> URL {
	URL(fileURLWithPath: #filePath)
		.deletingLastPathComponent()
		.deletingLastPathComponent()
		.deletingLastPathComponent()
		.deletingLastPathComponent()
		.appendingPathComponent("desktop/fixtures/v1/\(name)")
}

/// The producer's own bytes.
func producerFixtureData(_ name: String) throws -> Data {
    try Data(contentsOf: desktopFixtureURL(name))
}

/// The same fixture with its quota records in the v1 slots, the shape an
/// older producer sent. Tests that edit client records use it; tests of the
/// presentation extension read `producerFixtureData`.
func desktopFixtureData(_ name: String) throws -> Data {
	let bytes = try producerFixtureData(name)
	guard var root = try JSONSerialization.jsonObject(with: bytes) as? [String: Any],
		var data = root["data"] as? [String: Any],
		let subscription = data["subscription"] as? [String: Any],
		var section = subscription["presentation"] as? [String: Any]
	else { return bytes }
	for key in ["format_version", "root", "request_id", "transaction"] { section.removeValue(forKey: key) }
	section["clients"] = (section["clients"] as? [[String: Any]])?.map { record in
		var client = record
		client.removeValue(forKey: "delivery")
		// It described an unnamed login, and a plan beside unproven figures.
		if client["identity"] is NSNull {
			client["identity"] = [
				"state": "unknown", "unknown_reason": "never_probed", "freshness": "last_read",
				"source": client["client"] as? String == "codex" ? "codex_account_read" : "claude_auth_status",
				"current_until": NSNull(), "observed_at": NSNull(), "attempted_at": NSNull(), "failure": NSNull(), "failure_at": NSNull(),
				"email_masked": NSNull(), "organization_kind": NSNull(), "organization_name": NSNull(), "plan_display": NSNull(),
				"quota_association": NSNull(),
			]
		}
		if client["client"] as? String == "codex", client["plan_display"] is NSNull {
			client["plan_display"] = [
				"state": "known", "name": "ChatGPT Pro 100", "short_name": "Pro 100", "basis": "mapping",
				"source": "codex_rate_limits", "raw": [["field": "planType", "value": "prolite"]], "reason": NSNull(),
			]
		}
		client["windows"] = (record["windows"] as? [[String: Any]])?.map { $0.filter { $0.key != "display" } }
		return client
	}
	data["subscription"] = section
	root["data"] = data
	return try JSONSerialization.data(withJSONObject: root)
}

func makeEmbeddedHelperBundle(in temporaryDirectory: URL) throws -> URL {
    let fileManager = FileManager.default
    let bundleURL = temporaryDirectory.appendingPathComponent("AgentDeck.app", isDirectory: true)
    let helperURL = bundleURL
        .appendingPathComponent("Contents", isDirectory: true)
        .appendingPathComponent("Helpers", isDirectory: true)
        .appendingPathComponent("agentdeck", isDirectory: false)
    try fileManager.createDirectory(at: helperURL.deletingLastPathComponent(), withIntermediateDirectories: true)
    guard fileManager.createFile(atPath: helperURL.path, contents: Data("#!/bin/sh\nexit 0\n".utf8)) else {
        throw CocoaError(.fileWriteUnknown)
    }
    try fileManager.setAttributes([.posixPermissions: 0o700], ofItemAtPath: helperURL.path)
    return bundleURL
}

enum TestHelperBehavior: Sendable {
    case output(HelperProcessOutput)
    case helperError(HelperExecutionError)
    case cancellation
}

struct RecordedHelperInvocation: Equatable, Sendable {
    let executableURL: URL
    let arguments: [String]
    let environment: [String: String]
    let timeout: Duration
}

actor RecordingHelperProcess: EmbeddedHelperProcess {
	private var behaviors: [TestHelperBehavior]
    private var stateRoots: [String] = []
	private var invocations = [RecordedHelperInvocation]()
	/// The real helper returns a call's `--request-id` in the quota section.
	/// Plain fixture bytes carry null, so the double answers the same way.
	private let echoesRequestID: Bool

	init(behavior: TestHelperBehavior, echoesRequestID: Bool = true) {
		behaviors = [behavior]
		self.echoesRequestID = echoesRequestID
	}

	init(behaviors: [TestHelperBehavior], stateRoots: [String] = [], echoesRequestID: Bool = true) {
        self.stateRoots = stateRoots
		self.echoesRequestID = echoesRequestID
		precondition(!behaviors.isEmpty)
		self.behaviors = behaviors
    }

    func run(
        executableURL: URL,
        arguments: [String],
        environment: [String: String],
        timeout: Duration
    ) async throws -> HelperProcessOutput {
        invocations.append(
            RecordedHelperInvocation(
                executableURL: executableURL,
                arguments: arguments,
                environment: environment,
                timeout: timeout
            )
        )
        if arguments == ["desktop", "state-location", "--format", "json"] {
            let root = stateRoots.isEmpty ? (environment["HOME"] ?? "/tmp/isolated-home") + "/.agentdeck"
                : (stateRoots.count > 1 ? stateRoots.removeFirst() : stateRoots[0])
            return try fixtureStateLocation(root: root)
        }
		let behavior = behaviors.count == 1 ? behaviors[0] : behaviors.removeFirst()
		switch behavior {
        case let .output(output):
			return echoesRequestID ? answeringRequest(output, arguments) : output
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
		return HelperProcessLinesOutput(
			exitStatus: output.exitStatus,
			stdoutLines: bounded,
			stdoutBytes: output.stdout.count,
			stderr: output.stderr,
			stdoutLineTruncated: truncated,
			stderrTruncated: output.stderrTruncated
		)
	}

    func recordedInvocations(includingStateLocation: Bool = false) -> [RecordedHelperInvocation] {
        invocations.filter { includingStateLocation || !$0.arguments.contains("state-location") }
    }
}

extension HelperProcessOutput {
	/// The same output with every quota presentation answering `id`, as the
	/// real helper answers a call's `--request-id`. Each JSON line is edited;
	/// other bytes, such as chunked streams, pass through unchanged.
	func answering(_ id: String) -> HelperProcessOutput {
		var answered = false
		func edit(_ value: Any) -> Any {
			if var object = value as? [String: Any] {
				for (key, child) in object { object[key] = edit(child) }
				if object["format_version"] != nil, object["clients"] != nil, object["available"] != nil {
					object["request_id"] = id
					answered = true
				}
				return object
			}
			if let array = value as? [Any] { return array.map(edit) }
			return value
		}
		// One document, or one per line. Bytes without a presentation stay exact.
		func answer(_ bytes: Data) -> Data? {
			answered = false
			guard let object = try? JSONSerialization.jsonObject(with: bytes), object is [String: Any] else { return nil }
			let value = edit(object)
			return answered ? try? JSONSerialization.data(withJSONObject: value) : nil
		}
		var body = stdout
		if var whole = answer(stdout) {
			if stdout.last == 0x0A { whole.append(0x0A) }
			body = whole
		} else if (try? JSONSerialization.jsonObject(with: stdout)) == nil {
			body = Data(stdout.split(separator: 0x0A, omittingEmptySubsequences: false)
				.map { answer(Data($0)) ?? Data($0) }.joined(separator: [0x0A]))
		}
		return HelperProcessOutput(exitStatus: exitStatus, stdout: body, stderr: stderr,
			stdoutTruncated: stdoutTruncated, stderrTruncated: stderrTruncated)
	}
}

/// The output a helper double sends for `arguments`: it answers their
/// `--request-id` when they carry one.
func answeringRequest(_ output: HelperProcessOutput, _ arguments: [String]) -> HelperProcessOutput {
	guard let flag = arguments.firstIndex(of: "--request-id"), flag + 1 < arguments.count else { return output }
	return output.answering(arguments[flag + 1])
}

func fixtureStateLocation(root: String, installed: Bool = false) throws -> HelperProcessOutput {
    HelperProcessOutput(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
        "schema_version": 1, "command": "desktop.state-location", "partial": false,
        "data": ["installed": installed, "state_root": root], "warnings": []
    ]))
}
