import CryptoKit
import Darwin
import Foundation
import XCTest
@_spi(DesktopApp) @testable import AgentDeckShared

final class EmbeddedHelperRunnerTests: XCTestCase {
	func testHelperErrorLoggingKeepsOnlyAValidatedClassificationCode() {
		let typed = Data(#"{"error":{"code":"state_busy","message":"credential=secret"}}"#.utf8)
		let injected = Data(#"{"error":{"code":"state_busy\nsecret","message":"discarded"}}"#.utf8)

		XCTAssertEqual(desktopHelperErrorCode(stderr: typed), "state_busy")
		XCTAssertNil(desktopHelperErrorCode(stderr: injected))
		XCTAssertNil(desktopHelperErrorCode(stderr: Data("not-json secret".utf8)))
	}

	func testParallelIndexRefreshEnvelopeKeepsPerDomainOutcome() throws {
		let payload = Data(#"{"schema_version":1,"command":"desktop.refresh-indexes","generated_at":"2026-08-20T12:00:00Z","data":{"usage":{"success":true,"duration_ms":120,"changes":{"updated":1}},"sessions":{"success":false,"duration_ms":80,"error_code":"state_busy"}},"warnings":["session_index_refresh_failed"],"partial":true,"error":null}"#.utf8)
		let result = try decodeDesktopIndexRefreshResult(payload)

		XCTAssertEqual(result.usage, DesktopIndexDomainResult(success: true, durationMilliseconds: 120, errorCode: nil))
		XCTAssertEqual(result.sessions, DesktopIndexDomainResult(success: false, durationMilliseconds: 80, errorCode: "state_busy"))
	}

	func testFoundationProcessStreamsPastLegacyTotalCaptureLimit() async throws {
		let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
		try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
		defer { try? FileManager.default.removeItem(at: directory) }
		let payloadURL = directory.appendingPathComponent("stream.ndjson")
		let executableURL = directory.appendingPathComponent("emit")
		var payload = Data()
		for _ in 0 ..< 20 {
			payload.append(Data(repeating: 0x61, count: 48 * 1024))
			payload.append(0x0A)
		}
		try payload.write(to: payloadURL)
		try Data("#!/bin/sh\n/bin/cat \"$1\"\n".utf8).write(to: executableURL)
		try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: executableURL.path)

		let output = try await FoundationEmbeddedHelperProcess().runLines(
			executableURL: executableURL,
			arguments: [payloadURL.path],
			environment: ["PATH": "/usr/bin:/bin"],
			timeout: .seconds(5),
			maximumLineBytes: EmbeddedHelperRunner.maximumStreamLineBytes,
			maximumLines: EmbeddedHelperRunner.maximumStreamLines
		)
		XCTAssertEqual(output.exitStatus, 0)
		XCTAssertEqual(output.stdoutBytes, payload.count)
		XCTAssertEqual(output.stdoutLines.count, 20)
		XCTAssertFalse(output.stdoutLineTruncated)
		XCTAssertTrue(output.stdoutBytes > FoundationEmbeddedHelperProcess.maximumCapturedBytes)
	}

	func testStreamedSnapshotReassemblesAndRejectsIntegrityMismatch() throws {
		let snapshot = try producerFixtureData("snapshot-complete.json")
		let lines = try snapshotChunkLines(snapshot, chunkBytes: 8 * 1024)
		XCTAssertGreaterThan(lines.count, 1)
		XCTAssertEqual(try decodeDesktopSnapshotStream(lines), snapshot)

		var first = try XCTUnwrap(JSONSerialization.jsonObject(with: lines[0]) as? [String: Any])
		var data = try XCTUnwrap(first["data"] as? [String: Any])
		data["payload"] = Data("corrupt".utf8).base64EncodedString()
		first["data"] = data
		var corrupted = lines
		corrupted[0] = try JSONSerialization.data(withJSONObject: first, options: [.sortedKeys])
		XCTAssertThrowsError(try decodeDesktopSnapshotStream(corrupted)) { error in
			XCTAssertEqual(error as? HelperExecutionError, .malformedOutput)
		}
	}

	func testScanEventStreamRequiresOrderedProgressAndTerminalResult() throws {
		let bytes = [UInt8](successfulScanStream())
		let slices = bytes.split(separator: UInt8(0x0A), omittingEmptySubsequences: true)
		let lines = slices.map { Data($0) }
		let progress = try decodeDesktopScanEventStream(lines)
		XCTAssertEqual(progress.map(\.stage), [.waiting, .checking, .completed])
		XCTAssertEqual(progress.map(\.sequence), [0, 1, 2])

		var malformed = lines
		malformed.insert(Data(#"{"schema_version":1,"command":"scan","type":"unknown","partial":false}"#.utf8), at: 1)
		XCTAssertThrowsError(try decodeDesktopScanEventStream(malformed)) { error in
			XCTAssertEqual(error as? HelperExecutionError, .malformedOutput)
		}
	}

    func testUsesOnlyEmbeddedHelperAndArrayArguments() async throws {
        let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
        let bundleURL = try makeEmbeddedHelperBundle(in: temporaryDirectory)
        let process = RecordingHelperProcess(
			behaviors: [
				.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream())),
				.output(HelperProcessOutput(exitStatus: 0, stdout: try producerFixtureData("snapshot-complete.json"))),
			]
        )
        let runner = EmbeddedHelperRunner(
            appBundleURL: bundleURL,
            process: process,
            environment: ["HOME": "/tmp/isolated-home", "PATH": "/tmp/untrusted-path"],
            timeout: .seconds(1)
        )

		_ = try await runner.snapshot()
		let allInvocations = await process.recordedInvocations(includingStateLocation: true)
        XCTAssertEqual(allInvocations.first?.arguments, ["desktop", "state-location", "--format", "json"])
        XCTAssertEqual(allInvocations.count, 3)
        let invocations = await process.recordedInvocations()
		XCTAssertEqual(invocations.count, 2)
		XCTAssertTrue(invocations.allSatisfy {
			$0.executableURL.path == bundleURL.appendingPathComponent("Contents/Helpers/agentdeck").path
		})
		XCTAssertEqual(invocations[0].arguments, [
			"--format", "ndjson", "scan",
		])
		let snapshotArguments = invocations[1].arguments
		XCTAssertEqual(
			Array(snapshotArguments.dropLast()),
			[
					"--format", "json", "desktop", "snapshot", "--wire-version", "1", "--recent-limit", "6", "--stream", "--request-id",
			]
		)
		XCTAssertNotNil(snapshotArguments.last.flatMap(UUID.init(uuidString:)), "each snapshot names its own request")
		XCTAssertEqual(invocations[0].timeout, EmbeddedHelperRunner.indexRefreshTimeout)
		XCTAssertEqual(invocations[1].timeout, .seconds(1))
		XCTAssertTrue(invocations.allSatisfy { $0.environment["PATH"] == "/tmp/untrusted-path" })
	}

	func testSnapshotWaitsForItsCompletedScanWorkerToReleaseTheLock() async throws {
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let bundleURL = try makeEmbeddedHelperBundle(in: temporaryDirectory)
		let home = temporaryDirectory.appendingPathComponent("home", isDirectory: true)
		let state = home.appendingPathComponent(".agentdeck", isDirectory: true)
		try FileManager.default.createDirectory(at: state, withIntermediateDirectories: true)
		let lock = state.appendingPathComponent("scan.lock")
		try Data("v1:123:fixture".utf8).write(to: lock)
		let process = ScanLockReleasingProcess(lockURL: lock, snapshot: try producerFixtureData("snapshot-complete.json"))
		let runner = EmbeddedHelperRunner(
			appBundleURL: bundleURL,
			process: process,
			environment: ["HOME": home.path, "PATH": "/usr/bin:/bin"],
			timeout: .seconds(2)
		)

		_ = try await runner.snapshot()

		let snapshotObservedLock = await process.snapshotObservedLock()
		XCTAssertFalse(snapshotObservedLock, "desktop snapshot ran while its own completed scan worker still held scan.lock")
	}

	func testSnapshotStillReportsAScanLockHeldBeyondTheReleaseGrace() async throws {
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let bundleURL = try makeEmbeddedHelperBundle(in: temporaryDirectory)
		let home = temporaryDirectory.appendingPathComponent("home", isDirectory: true)
		let state = home.appendingPathComponent(".agentdeck", isDirectory: true)
		try FileManager.default.createDirectory(at: state, withIntermediateDirectories: true)
		let lock = state.appendingPathComponent("scan.lock")
		try Data("v1:456:external".utf8).write(to: lock)
		let process = ScanLockReleasingProcess(
			lockURL: lock,
			snapshot: try producerFixtureData("snapshot-complete.json"),
			releaseDelay: nil
		)
		let runner = EmbeddedHelperRunner(
			appBundleURL: bundleURL,
			process: process,
			environment: ["HOME": home.path, "PATH": "/usr/bin:/bin"],
			timeout: .seconds(4)
		)

		_ = try await runner.snapshot()

		let snapshotObservedLock = await process.snapshotObservedLock()
		XCTAssertTrue(snapshotObservedLock, "a continuing scan lock must remain visible after the bounded grace period")
	}

	func testDefaultEnvironmentFindsSupportedClientInstallLocations() async throws {
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		defer { try? FileManager.default.removeItem(at: temporaryDirectory) }
		let bundleURL = try makeEmbeddedHelperBundle(in: temporaryDirectory)
		let process = RecordingHelperProcess(behaviors: [
			.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream())),
			.output(HelperProcessOutput(exitStatus: 0, stdout: try producerFixtureData("snapshot-complete.json"))),
		])
		let runner = EmbeddedHelperRunner(appBundleURL: bundleURL, process: process)

		_ = try await runner.snapshot()

		let invocations = await process.recordedInvocations()
		XCTAssertTrue(invocations.allSatisfy {
			$0.environment["PATH"] == "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"
		})
	}

	func testScanFailureDoesNotPublishAReplacementSnapshot() async throws {
		let process = RecordingHelperProcess(behaviors: [
			.output(HelperProcessOutput(exitStatus: 7, stdout: Data(), stderr: Data("scan failed".utf8))),
			.output(HelperProcessOutput(exitStatus: 0, stdout: try producerFixtureData("snapshot-complete.json"))),
		])
		let runner = try makeRunner(process: process)

		await assertHelperError(runner, equals: .nonZeroExit(7))
		let invocations = await process.recordedInvocations()
		XCTAssertEqual(invocations.count, 1)
	}

    func testPartialSnapshotRemainsUsable() async throws {
        let runner = try makeSnapshotRunner(
            behavior: .output(HelperProcessOutput(exitStatus: 0, stdout: try producerFixtureData("snapshot-partial.json")))
        )

        let envelope = try await runner.snapshot()
        XCTAssertTrue(envelope.partial)
        XCTAssertFalse(envelope.warnings.isEmpty)
    }

    func testUnsupportedWireVersionIsSurfaced() async throws {
        var object = try XCTUnwrap(JSONSerialization.jsonObject(with: producerFixtureData("snapshot-complete.json")) as? [String: Any])
        var data = try XCTUnwrap(object["data"] as? [String: Any])
        data["wire_version"] = 2
        object["data"] = data
        let unsupported = try JSONSerialization.data(withJSONObject: object)
        let runner = try makeSnapshotRunner(behavior: .output(HelperProcessOutput(exitStatus: 0, stdout: unsupported)))

        await assertDesktopWireError(runner, equals: .unsupportedWireVersion(2))
    }

    func testHelperFailureDoesNotExposeStderr() async throws {
        let runner = try makeSnapshotRunner(
            behavior: .output(
                HelperProcessOutput(
                    exitStatus: 23,
                    stdout: Data(),
                    stderr: Data("credential=should-not-escape".utf8)
                )
            )
        )

        await assertHelperError(runner, equals: .nonZeroExit(23))
    }

    func testTimeoutCancellationAndOutputLimitAreClassified() async throws {
		let timeoutRunner = try makeSnapshotRunner(behavior: .helperError(.timedOut))
        await assertHelperError(timeoutRunner, equals: .timedOut)

		let cancelledRunner = try makeSnapshotRunner(behavior: .cancellation)
        await assertHelperError(cancelledRunner, equals: .cancelled)

		let limitedRunner = try makeSnapshotRunner(
            behavior: .output(
                HelperProcessOutput(
                    exitStatus: 0,
                    stdout: Data(),
                    stdoutTruncated: true
                )
            )
        )
        await assertHelperError(limitedRunner, equals: .outputLimitExceeded)
    }

    func testInvalidLimitDoesNotLaunchHelper() async throws {
        let process = RecordingHelperProcess(
            behavior: .output(HelperProcessOutput(exitStatus: 0, stdout: try producerFixtureData("snapshot-complete.json")))
        )
        let runner = try makeRunner(process: process)

        await assertHelperError(runner, equals: .invalidRecentLimit(0), recentLimit: 0)
        let invocations = await process.recordedInvocations()
        XCTAssertTrue(invocations.isEmpty)
    }

	func testProviderSwitchUsesCanonicalArgumentsAndClassifiesSuccess() async throws {
		let process = RecordingHelperProcess(
			behavior: .output(HelperProcessOutput(exitStatus: 0, stdout: providerUseEnvelope()))
		)
		let runner = try makeRunner(process: process)
		let target = ProviderSwitchTarget(client: "codex", provider: "relay", credential: "work", viaWrapper: true)

		let outcome = await runner.switchProvider(target)
		XCTAssertEqual(outcome, .succeeded)
		let invocations = await process.recordedInvocations()
		let invocation = try XCTUnwrap(invocations.only)
		XCTAssertEqual(invocation.arguments, [
			"--quiet", "--format", "json", "provider", "use", "relay",
			"--client", "codex", "--credential", "work", "--via", "--no-shell-setup",
		])
	}

	func testQuotaRefreshUsesBackgroundAndManualCommandShapes() async throws {
		let payload = Data(#"{"data":{"gate_reasons":{"codex":null,"claude":"not_official"},"alerts":[{"id":"qa1.abc","kind":"threshold","client":"codex","label":"GPT-5 Codex","window_minutes":300,"used_percent":80,"threshold":75},{"id":"qa1.def","kind":"reset","client":"claude","window_minutes":null,"used_percent":3}]}}"#.utf8)
		let process = RecordingHelperProcess(behaviors: [
			.output(HelperProcessOutput(exitStatus: 0, stdout: payload)),
			.output(HelperProcessOutput(exitStatus: 0, stdout: payload)),
		])
		let runner = try makeRunner(process: process)

		let alerts = await runner.refreshQuota(manual: false)
		_ = await runner.refreshQuota(manual: true)

		XCTAssertEqual(alerts, [
			DesktopQuotaAlertV1(id: "qa1.abc", kind: .threshold, client: "codex", label: "GPT-5 Codex", windowMinutes: 300, usedPercent: 80, threshold: 75),
		])

		let invocations = await process.recordedInvocations()
		XCTAssertEqual(invocations.map(\.arguments), [
			["--format", "json", "desktop", "quota-refresh"],
			["--format", "json", "desktop", "quota-refresh", "--legacy-manual"],
		])
		XCTAssertTrue(invocations.allSatisfy { $0.environment["HOME"] == "/tmp/isolated-home" })
		XCTAssertTrue(invocations.allSatisfy { $0.timeout == EmbeddedHelperRunner.quotaRefreshTimeout })
	}

	func testQuotaRefreshBindsOnlyEnvelopeIdentityAndToleratesBadProof() async throws {
		let process = RecordingHelperProcess(behaviors: [
			.output(HelperProcessOutput(exitStatus: 0, stdout: Data(#"{"data":{"state_root_id":"7:9","alerts":[{"id":"qa2.good","kind":"reset","client":"claude","used_percent":0,"generation":42,"state_root_id":"injected"}]}}"#.utf8))),
			.output(HelperProcessOutput(exitStatus: 0, stdout: Data(#"{"data":{"state_root_id":false,"alerts":[{"id":"qa2.bad","kind":"reset","client":"claude","used_percent":0,"generation":"42","state_root_id":"injected"},{"id":"legacy","kind":"reset","client":"codex","used_percent":0}]}}"#.utf8))),
		])
		let runner = try makeRunner(process: process)
		let good = await runner.refreshQuota(manual: false)
		XCTAssertEqual(good.first?.stateRootID, "7:9")
		XCTAssertEqual(good.first?.generation, 42)
		let bad = await runner.refreshQuota(manual: false)
		XCTAssertEqual(bad.map(\.id), ["legacy"])
		XCTAssertNil(bad.first?.generation)
		XCTAssertNil(bad.first?.stateRootID)
	}

	func testQuotaAntigravityBindsIndependentProofsAndOnlyExplicitUsesManualFlag() async throws {
		let payload = Data(#"{"data":{"state_root_ids":{"claude":false,"antigravity":"8:10"},"state_root_id":"7:9","alerts":[{"id":"claude","kind":"reset","client":"claude","used_percent":0,"generation":17},{"id":"agy","kind":"reset","client":"antigravity","used_percent":0,"generation":42,"state_root_id":"injected"},{"id":"codex","kind":"reset","client":"codex","used_percent":0}]}}"#.utf8)
		let process = RecordingHelperProcess(behaviors: [
			.output(HelperProcessOutput(exitStatus: 0, stdout: payload)),
			.output(HelperProcessOutput(exitStatus: 0, stdout: payload)),
			.output(HelperProcessOutput(exitStatus: 0, stdout: Data(#"{"data":{"state_root_id":"7:9","alerts":[{"id":"agy","kind":"reset","client":"antigravity","used_percent":0,"generation":42}]}}"#.utf8))),
		])
		let runner = try makeRunner(process: process)
		let alerts = await runner.refreshExplicitQuota()
		XCTAssertEqual(alerts.map(\.id), ["agy", "codex"])
		XCTAssertEqual(alerts[0].stateRootID, "8:10")
		XCTAssertEqual(alerts[0].generation, 42)
		XCTAssertNil(alerts[1].stateRootID)
		_ = await runner.refreshLocalQuota()
		let legacy = await runner.refreshQuota(manual: true)
		XCTAssertTrue(legacy.isEmpty)
		let invocations = await process.recordedInvocations()
		XCTAssertEqual(invocations.map { $0.arguments.last }, ["--manual", "--local-only", "--legacy-manual"])
	}

	func testQuotaAlertAcknowledgementPassesEveryIDAndSkipsAnEmptyBatch() async throws {
		let payload = Data(#"{"data":{"acknowledged":2}}"#.utf8)
		let process = RecordingHelperProcess(behaviors: [.output(HelperProcessOutput(exitStatus: 0, stdout: payload))])
		let runner = try makeRunner(process: process)

		await runner.acknowledgeQuotaAlerts(ids: [])
		await runner.acknowledgeQuotaAlerts(ids: ["qa1.abc", "qa1.def"])

		let invocations = await process.recordedInvocations()
		XCTAssertEqual(invocations.map(\.arguments), [
			["--format", "json", "desktop", "quota-alerts", "ack", "--id", "qa1.abc", "--id", "qa1.def"],
		])
	}

	func testSubscriptionComesOnlyFromTheReadOnlyQuotaSnapshot() async throws {
		let process = QuotaSnapshotProcess()
		let runner = try makeRunner(process: process)
		let fetched = await runner.fetchSubscription()
		let subscription = try XCTUnwrap(fetched)
		XCTAssertEqual(subscription.clients.map(\.client), ["codex", "claude", "antigravity"])
		XCTAssertEqual(subscription.delivery?.root, "1:1")
		let again = await runner.fetchSubscription()
		let commands = await process.commands
		XCTAssertEqual(commands.map { Array($0.dropLast()) }, Array(repeating: ["--format", "json", "desktop", "quota-snapshot", "--request-id"], count: 2))
		XCTAssertNotEqual(commands[0].last, commands[1].last, "each read has its own request")
		// Each answer was checked against its own id; two answers about one
		// state are equal, so a repeated read republishes nothing.
		XCTAssertNil(subscription.delivery?.requestID)
		XCTAssertEqual(again, subscription)
	}

	func testAnUnsupportedOrMismatchedQuotaSnapshotNeverFallsBackToThePublicCommand() async throws {
		for reply in [QuotaSnapshotProcess.Reply.unknownCommand, .otherRequest, .noRequest, .futureWire, .publicShape] {
			let process = QuotaSnapshotProcess(reply)
			let subscription = try await makeRunner(process: process).fetchSubscription()
			XCTAssertNil(subscription, "\(reply)")
			let commands = await process.commands
			XCTAssertEqual(commands.map { Array($0.dropFirst(2).prefix(2)) }, [["desktop", "quota-snapshot"]], "\(reply)")
		}
	}

	func testAnOlderHelperKeepsOtherDomainsWithoutItsQuota() async throws {
		for (bytes, available) in try [(desktopFixtureData("snapshot-complete.json"), false), (producerFixtureData("snapshot-complete.json"), true)] {
			let process = RecordingHelperProcess(behaviors: [
				.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream())),
				.output(HelperProcessOutput(exitStatus: 0, stdout: bytes)),
			])
			let envelope = try await makeRunner(process: process).snapshot()
			XCTAssertEqual(envelope.data.subscription.available, available)
			XCTAssertEqual(envelope.data.subscription.clients.isEmpty, !available)
			XCTAssertTrue(envelope.data.usage.available && envelope.data.sessions.available && envelope.data.provider.available)
		}
	}

	/// Each full snapshot names its own request. A reply answering another
	/// request, or none, keeps every other domain and withholds only quota.
	func testFullSnapshotQuotaAnswersOnlyItsOwnRequest() async throws {
		let bytes = try producerFixtureData("snapshot-complete.json")
		let scan = TestHelperBehavior.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream()))
		let echoing = RecordingHelperProcess(behaviors: [scan, .output(HelperProcessOutput(exitStatus: 0, stdout: bytes)), scan,
			.output(HelperProcessOutput(exitStatus: 0, stdout: bytes))])
		let runner = try makeRunner(process: echoing)
		for _ in 0..<2 {
			let subscription = try await runner.snapshot().data.subscription
			XCTAssertTrue(subscription.available && !subscription.clients.isEmpty)
		}
		let ids = await echoing.recordedInvocations().compactMap { $0.arguments.last }.filter { UUID(uuidString: $0) != nil }
		XCTAssertEqual(Set(ids).count, 2, "two requests, two ids")

		let replayed = HelperProcessOutput(exitStatus: 0, stdout: bytes).answering("an-earlier-request")
		for (name, reply) in [("replayed", replayed), ("unanswered", HelperProcessOutput(exitStatus: 0, stdout: bytes))] {
			let process = RecordingHelperProcess(behaviors: [scan, .output(reply)], echoesRequestID: false)
			let envelope = try await makeRunner(process: process).snapshot()
			XCTAssertEqual(envelope.data.subscription, .unavailable, name)
			XCTAssertTrue(envelope.data.usage.available && envelope.data.sessions.available && envelope.data.provider.available, name)
		}
	}

	private enum QuotaEntry: String, CaseIterable {
		case snapshot, serving, bootstrap

		var command: String { self == .bootstrap ? "desktop.bootstrap" : "desktop.snapshot" }
		/// What an older helper accepts, and what this one is asked first.
		var legacyArguments: [String] {
			switch self {
			case .snapshot: ["--format", "json", "desktop", "snapshot", "--wire-version", "1", "--recent-limit", "5", "--stream"]
			case .serving: ["--format", "json", "desktop", "snapshot", "--wire-version", "2"]
			case .bootstrap: ["--format", "ndjson", "desktop", "bootstrap"]
			}
		}
	}

	/// The reply of a helper that does not know `--request-id`, as v0.10.0
	/// printed it.
	private func argumentRejection(_ command: String, code: String = "invalid_argument", exitStatus: Int32 = 2,
		message: String = "unknown flag: --request-id", stdout: Data = Data()) -> TestHelperBehavior {
		.output(HelperProcessOutput(exitStatus: exitStatus, stdout: stdout, stderr: Data(
			#"{"schema_version":1,"command":"\#(command)","generated_at":"2026-12-25T08:19:01Z","data":null,"warnings":[],"partial":false,"error":{"code":"\#(code)","message":"\#(message)"}}"#.utf8)))
	}

	/// A successful reply of an older helper: numbers in the v1 quota slots.
	private func olderReply(_ entry: QuotaEntry) throws -> Data {
		let older = try desktopFixtureData("snapshot-complete.json")
		if entry == .snapshot { return older }
		let line = entry == .serving ? try sparseHealthServingLine(checks: [Any]())
			: try usageRoundPublication(servingCoordinatorFixture(id: "boot", full: true))
		let legacy = try XCTUnwrap(JSONSerialization.jsonObject(with: older) as? [String: Any])
		var root = try XCTUnwrap(JSONSerialization.jsonObject(with: line) as? [String: Any])
		var serving = try XCTUnwrap(root["data"] as? [String: Any])
		var payload = try XCTUnwrap(serving["payload"] as? [String: Any])
		var data = try XCTUnwrap(payload["data"] as? [String: Any])
		data["subscription"] = try XCTUnwrap((legacy["data"] as? [String: Any])?["subscription"])
		payload["data"] = data
		serving["payload"] = payload
		root["data"] = serving
		let bytes = try JSONSerialization.data(withJSONObject: root) + Data("\n".utf8)
		return entry == .serving ? bytes : bytes + usageRoundStream(scan: false, count: "0")
	}

	/// Runs one entry against scripted replies to its own command. The scan
	/// before a full snapshot always succeeds and is counted separately.
	@MainActor private func runQuotaEntry(_ entry: QuotaEntry, replies: [TestHelperBehavior], echoes: Bool = true) async throws
		-> (result: Result<DesktopSnapshotV1, Error>, commands: [[String]], scans: Int, publications: Int) {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		addTeardownBlock { try? FileManager.default.removeItem(at: home) }
		let stateRoot = home.appendingPathComponent(".agentdeck-dev")
		try FileManager.default.createDirectory(at: stateRoot, withIntermediateDirectories: true)
		XCTAssertTrue(FileManager.default.createFile(atPath: stateRoot.appendingPathComponent("agentdeck.sqlite3").path, contents: Data()))
		let scan = TestHelperBehavior.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream()))
		let process = UsageRoundProcess((entry == .snapshot ? [scan] : []) + replies, echoes: echoes)
		let runner = EmbeddedHelperRunner(appBundleURL: try makeEmbeddedHelperBundle(in: home.appendingPathComponent("bundle")),
			process: process, environment: ["HOME": home.path])
		let published = PublicationCounter()
		let result: Result<DesktopSnapshotV1, Error>
		do {
			switch entry {
			case .snapshot: result = .success(try await runner.snapshot(recentLimit: 5).data)
			case .serving: result = .success(try await runner.readServingSnapshot().payload.data)
			case .bootstrap:
				let final = try await runner.bootstrapServingSnapshot(progress: { _ in }, publication: { published.add($0) })
				XCTAssertNil(final, "the older helper's publication has no corresponding final outcome")
				result = .success(try XCTUnwrap(published.latest).payload.data)
			}
		} catch { result = .failure(error) }
		let calls = await process.calls
		let scans = calls.filter { $0 == ["--format", "ndjson", "scan"] }.count
		return (result, calls.filter { $0 != ["--format", "ndjson", "scan"] }, scans, published.count)
	}

	/// The app bundle can be replaced by an older one while this app runs. That
	/// helper refuses the request id; each entry then asks once more without
	/// it, keeps every other domain and withholds the unanswered quota.
	@MainActor func testAHelperRejectingTheRequestIDIsAskedOnceWithoutIt() async throws {
		for entry in QuotaEntry.allCases {
			let name = entry.rawValue
			let reply = TestHelperBehavior.output(HelperProcessOutput(exitStatus: 0, stdout: try olderReply(entry)))
			let run = try await runQuotaEntry(entry, replies: [argumentRejection(entry.command), reply])
			let data = try run.result.get()
			XCTAssertEqual(data.subscription, .unavailable, name)
			XCTAssertTrue(data.usage.available && data.sessions.available && data.provider.available, name)
			XCTAssertEqual(run.commands.count, 2, name)
			let first = try XCTUnwrap(run.commands.first, name)
			XCTAssertEqual(first.dropLast(), entry.legacyArguments + ["--request-id"], name)
			XCTAssertNotNil(UUID(uuidString: first.last ?? ""), name)
			XCTAssertEqual(run.commands.last, entry.legacyArguments, name)
			XCTAssertEqual(run.scans, entry == .snapshot ? 1 : 0, name)
			XCTAssertEqual(run.publications, entry == .bootstrap ? 1 : 0, name)

			// The wording is not what identifies the rejection, and a second
			// rejection is final.
			let again = try await runQuotaEntry(entry, replies: [
				argumentRejection(entry.command, message: "reworded"), argumentRejection(entry.command), reply])
			XCTAssertThrowsError(try again.result.get(), name)
			XCTAssertEqual(again.commands.count, 2, name)
			XCTAssertEqual(again.scans, entry == .snapshot ? 1 : 0, name)
		}
	}

	@MainActor func testOtherFailuresNeverRepeatTheCommandWithoutARequestID() async throws {
		for entry in QuotaEntry.allCases {
			let reply = TestHelperBehavior.output(HelperProcessOutput(exitStatus: 0, stdout: try olderReply(entry)))
			let failures: [(String, TestHelperBehavior)] = [
				("runtime error", argumentRejection(entry.command, code: "runtime_error", exitStatus: 1)),
				("other code, same status", argumentRejection(entry.command, code: "unsupported_wire_version")),
				("other status, same code", argumentRejection(entry.command, exitStatus: 1)),
				("another command", argumentRejection("scan")),
				("prose only", .output(HelperProcessOutput(exitStatus: 2, stdout: Data(), stderr: Data("unknown flag: --request-id\n".utf8)))),
				("silent", .output(HelperProcessOutput(exitStatus: 2, stdout: Data()))),
				("timeout", .helperError(.timedOut)),
				("cancelled", .cancellation),
			]
			for (failure, behavior) in failures {
				let run = try await runQuotaEntry(entry, replies: [behavior, reply])
				XCTAssertThrowsError(try run.result.get(), "\(entry) \(failure)")
				XCTAssertEqual(run.commands.count, 1, "\(entry) \(failure)")
			}
			// Answered without this request's id: quota is withheld, not retried.
			let unanswered = try await runQuotaEntry(entry, replies: [reply, reply], echoes: false)
			XCTAssertEqual(try unanswered.result.get().subscription, .unavailable, entry.rawValue)
			XCTAssertEqual(unanswered.commands.count, 1, entry.rawValue)
		}
	}

	/// Output means the command got past its arguments, so the same rejection
	/// after progress or a publication ends the call.
	@MainActor func testARejectionAfterOutputNeverRepeatsTheCommand() async throws {
		let publication = try usageRoundPublication(servingCoordinatorFixture(id: "boot", full: true))
		let progress = try XCTUnwrap(usageRoundStream(scan: false).split(separator: 10).first) + Data("\n".utf8)
		for (entry, output, publications) in [(QuotaEntry.bootstrap, Data(progress), 0), (.bootstrap, publication, 1),
			(.snapshot, Data("{}\n".utf8), 0), (.serving, Data("{}\n".utf8), 0)] {
			let reply = TestHelperBehavior.output(HelperProcessOutput(exitStatus: 0, stdout: try olderReply(entry)))
			let run = try await runQuotaEntry(entry, replies: [argumentRejection(entry.command, stdout: output), reply])
			XCTAssertThrowsError(try run.result.get(), entry.rawValue)
			XCTAssertEqual(run.commands.count, 1, entry.rawValue)
			XCTAssertEqual(run.publications, publications, entry.rawValue)
		}
	}

	func testServingRestoreQuotaAnswersOnlyItsOwnRequest() async throws {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		let stateRoot = home.appendingPathComponent(".agentdeck")
		try FileManager.default.createDirectory(at: stateRoot, withIntermediateDirectories: true)
		addTeardownBlock { try? FileManager.default.removeItem(at: home) }
		XCTAssertTrue(FileManager.default.createFile(atPath: stateRoot.appendingPathComponent("agentdeck.sqlite3").path, contents: Data()))
		let bundle = try makeEmbeddedHelperBundle(in: home.appendingPathComponent("bundle"))
		let line = HelperProcessOutput(exitStatus: 0, stdout: try sparseHealthServingLine(checks: [Any]()))
		for (name, echoes, reply, answered) in [("own", true, line, true), ("replayed", false, line.answering("an-earlier-request"), false),
			("unanswered", false, line, false)] {
			let process = RecordingHelperProcess(behaviors: [.output(reply)], echoesRequestID: echoes)
			let restored = try await EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": home.path]).readServingSnapshot()
			XCTAssertEqual(restored.payload.data.subscription.available, answered, name)
			XCTAssertEqual(restored.payload.data.subscription == .unavailable, !answered, name)
			XCTAssertEqual(restored.header.publicationID, "sparse-health", name)
			XCTAssertTrue(restored.payload.data.usage.available, name)
			let recorded = await process.recordedInvocations()
			let arguments = try XCTUnwrap(recorded.last?.arguments, name)
			XCTAssertEqual(arguments.dropLast(), ["--format", "json", "desktop", "snapshot", "--wire-version", "2", "--request-id"], name)
		}
	}

	func testQuotaRefreshWithUndecodableOutputOffersNoAlerts() async throws {
		let process = RecordingHelperProcess(behaviors: [.output(HelperProcessOutput(exitStatus: 0, stdout: Data("not json".utf8)))])
		let runner = try makeRunner(process: process)

		let alerts = await runner.refreshQuota(manual: false)

		XCTAssertEqual(alerts, [])
	}

	func testProviderSwitchClassifiesCanonicalFailureAndDiscardsMessage() async throws {
		let failure = providerUseEnvelope(code: "state_busy", message: "sql: secret storage detail")
		let runner = try makeRunner(
			behavior: .output(HelperProcessOutput(exitStatus: 7, stdout: Data(), stderr: failure))
		)
		let outcome = await runner.switchProvider(ProviderSwitchTarget(client: "claude", provider: "official", credential: nil, viaWrapper: false))
		XCTAssertEqual(outcome, .failed(code: "state_busy"))
		let decoded = try decodeProviderUseEnvelopeV1(failure)
		XCTAssertEqual(decoded.errorCode, "state_busy")
		XCTAssertFalse(String(describing: decoded).contains("secret storage detail"))
	}

	func testProviderSwitchWrongStreamAndOpaqueOutputAreNeverConclusive() async throws {
		let failureOnStdout = try makeRunner(
			behavior: .output(HelperProcessOutput(exitStatus: 7, stdout: providerUseEnvelope(code: "state_busy")))
		)
		let successOnStderr = try makeRunner(
			behavior: .output(HelperProcessOutput(exitStatus: 0, stdout: Data(), stderr: providerUseEnvelope()))
		)
		let opaque = try makeRunner(
			behavior: .output(HelperProcessOutput(exitStatus: 1, stdout: Data(), stderr: Data("not-json secret".utf8)))
		)
		let target = ProviderSwitchTarget(client: "codex", provider: "official", credential: nil, viaWrapper: false)
		let failureOnStdoutOutcome = await failureOnStdout.switchProvider(target)
		let successOnStderrOutcome = await successOnStderr.switchProvider(target)
		let opaqueOutcome = await opaque.switchProvider(target)
		XCTAssertEqual(failureOnStdoutOutcome, .indeterminate)
		XCTAssertEqual(successOnStderrOutcome, .indeterminate)
		XCTAssertEqual(opaqueOutcome, .opaque)
	}

	@MainActor
	func testSwitchControllerIsSingleFlightAndRetryRetainsExactTarget() async throws {
		let envelope = try decodeDesktopWireEnvelopeV1(producerFixtureData("snapshot-complete.json"))
		let refresher = StaticSnapshotRefresher(envelope: envelope)
		let coordinator = DesktopRefreshCoordinator(host: refresher, snapshotStore: nil)
		let transport = BlockingSwitchTransport()
		let controller = SwitchController(transport: transport, refreshCoordinator: coordinator)
		let target = ProviderSwitchTarget(client: "codex", provider: "relay", credential: "work", viaWrapper: true)
		let other = ProviderSwitchTarget(client: "claude", provider: "official", credential: nil, viaWrapper: false)

		XCTAssertTrue(controller.start(target))
		XCTAssertFalse(controller.start(other))
		await transport.waitForInvocationCount(1)
		await transport.complete(.failed(code: "state_busy"))
		await waitUntil { controller.state == .failed(target, code: "state_busy") }

		XCTAssertTrue(controller.retry())
		XCTAssertEqual(controller.state, .inFlight(target))
		XCTAssertFalse(controller.start(other))
		await transport.waitForInvocationCount(2)
		await transport.complete(.indeterminate)
		await waitUntil { controller.state == .indeterminate(target) }
		await waitUntil { refresher.calls == 1 }
		let targets = await transport.targets()
		XCTAssertEqual(targets, [target, target])
		XCTAssertEqual(refresher.calls, 1)
		controller.dismiss()
		XCTAssertEqual(controller.state, .idle)
	}

	// An empty state root has nothing to restore or fall back to: the restore
	// fails without launching the helper, so a first import is not delayed.
	// Committed facts without a serving file still go to the helper.
	func testRestoreOfAnEmptyStateRootQueriesLocationButDoesNotReadSnapshot() async throws {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
		addTeardownBlock { try? FileManager.default.removeItem(at: home) }
		let bundleURL = try makeEmbeddedHelperBundle(in: home.appendingPathComponent("bundle"))
		let process = RecordingHelperProcess(behaviors: [.output(HelperProcessOutput(exitStatus: 1, stdout: Data()))])
		let runner = EmbeddedHelperRunner(appBundleURL: bundleURL, process: process,
			environment: ["HOME": home.path], timeout: .milliseconds(50))
		do {
			_ = try await runner.readServingSnapshot()
			XCTFail("an empty state root restored a snapshot")
		} catch {
			XCTAssertEqual(error as? HelperExecutionError, .nonZeroExit(1))
		}
		let none = await process.recordedInvocations()
		XCTAssertTrue(none.isEmpty)
        let queries = await process.recordedInvocations(includingStateLocation: true)
        XCTAssertEqual(queries.count, 1)
        XCTAssertEqual(queries[0].arguments, ["desktop", "state-location", "--format", "json"])
		let stateRoot = home.appendingPathComponent(".agentdeck")
		try FileManager.default.createDirectory(at: stateRoot, withIntermediateDirectories: true)
		XCTAssertTrue(FileManager.default.createFile(atPath: stateRoot.appendingPathComponent("agentdeck.sqlite3").path, contents: Data()))
		_ = try? await runner.readServingSnapshot()
		let launched = await process.recordedInvocations()
		XCTAssertEqual(launched.count, 1, "committed facts without a serving file still reach the helper")
	}

	private func makeRunner(
		behavior: TestHelperBehavior? = nil,
		process: (any EmbeddedHelperProcess)? = nil
	) throws -> EmbeddedHelperRunner {
		let temporaryDirectory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		let bundleURL = try makeEmbeddedHelperBundle(in: temporaryDirectory)
		let helperProcess: any EmbeddedHelperProcess
		if let process {
			helperProcess = process
		} else {
			helperProcess = RecordingHelperProcess(behavior: try XCTUnwrap(behavior))
		}
		addTeardownBlock {
			try? FileManager.default.removeItem(at: temporaryDirectory)
		}
		return EmbeddedHelperRunner(
			appBundleURL: bundleURL,
			process: helperProcess,
            environment: ["HOME": "/tmp/isolated-home"],
            timeout: .milliseconds(50)
		)
	}

	private func makeSnapshotRunner(behavior: TestHelperBehavior) throws -> EmbeddedHelperRunner {
		try makeRunner(process: RecordingHelperProcess(behaviors: [
			.output(HelperProcessOutput(exitStatus: 0, stdout: successfulScanStream())),
			behavior,
		]))
	}

    private func assertDesktopWireError(
        _ runner: EmbeddedHelperRunner,
        equals expected: DesktopWireError,
        recentLimit: Int = EmbeddedHelperRunner.defaultRecentLimit
    ) async {
        do {
            _ = try await runner.snapshot(recentLimit: recentLimit)
            XCTFail("snapshot unexpectedly succeeded")
        } catch let error as DesktopWireError {
            XCTAssertEqual(error, expected)
        } catch {
            XCTFail("unexpected error: \(error)")
        }
    }

    private func assertHelperError(
        _ runner: EmbeddedHelperRunner,
        equals expected: HelperExecutionError,
        recentLimit: Int = EmbeddedHelperRunner.defaultRecentLimit
    ) async {
        do {
            _ = try await runner.snapshot(recentLimit: recentLimit)
            XCTFail("snapshot unexpectedly succeeded")
        } catch let error as HelperExecutionError {
            XCTAssertEqual(error, expected)
        } catch {
            XCTFail("unexpected error: \(error)")
        }
    }
}

func snapshotChunkLines(_ payload: Data, chunkBytes: Int) throws -> [Data] {
	let count = max(1, (payload.count + chunkBytes - 1) / chunkBytes)
	let digest = SHA256.hash(data: payload).map { String(format: "%02x", $0) }.joined()
	return try (0 ..< count).map { index in
		let start = index * chunkBytes
		let end = min(payload.count, start + chunkBytes)
		let chunk = Data(payload[start ..< end])
		return try JSONSerialization.data(withJSONObject: [
			"schema_version": 1,
			"command": "desktop.snapshot.chunk",
			"generated_at": "2026-08-20T12:00:00Z",
			"data": [
				"index": index,
				"count": count,
				"total_bytes": payload.count,
				"sha256": digest,
				"payload": chunk.base64EncodedString(),
			],
			"warnings": [],
			"partial": false,
		], options: [.sortedKeys])
	}
}

private final class PublicationCounter: @unchecked Sendable {
	private let lock = NSLock()
	private var value = 0
	private var publication: DesktopServingSnapshotV2?
	var count: Int { lock.withLock { value } }
	var latest: DesktopServingSnapshotV2? { lock.withLock { publication } }
	func add(_ snapshot: DesktopServingSnapshotV2) {
		lock.withLock {
			value += 1
			publication = snapshot
		}
	}
}

func successfulScanStream() -> Data {
	let domain = #"{"state":"pending","committed":0,"total":0,"skipped":0}"#
	let completed = #"{"state":"completed","committed":0,"total":0,"skipped":0}"#
	return Data(([
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:00Z","type":"progress","scope":"both","data":{"sequence":0,"stage":"waiting","usage":\#(domain),"session":\#(domain)},"partial":false}"#,
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:01Z","type":"progress","scope":"both","data":{"sequence":1,"stage":"checking","usage":\#(domain),"session":\#(domain)},"partial":false}"#,
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:02Z","type":"progress","scope":"both","data":{"sequence":2,"stage":"completed","usage":\#(completed),"session":\#(completed)},"partial":false}"#,
		#"{"schema_version":1,"command":"scan","generated_at":"2026-08-20T12:00:02Z","type":"result","scope":"both","data":{"scope":"both","usage":{"state":"completed","duration_ms":1},"session":{"state":"completed","duration_ms":1}},"partial":false}"#,
	].joined(separator: "\n") + "\n").utf8)
}

private func providerUseEnvelope(code: String? = nil, message: String = "discarded") -> Data {
	let error: String
	if let code {
		error = #", "error": {"code":"\#(code)","message":"\#(message)"}"#
	} else {
		error = #", "error": null"#
	}
	return Data(
		(#"{"schema_version":1,"command":"provider.use","generated_at":"2026-08-13T10:00:00Z","data":null,"warnings":[],"partial":false"# + error + "}").utf8
	)
}

@MainActor
private final class StaticSnapshotRefresher: DesktopSnapshotRefreshing {
	let envelope: DesktopWireEnvelopeV1
	private(set) var calls = 0

	init(envelope: DesktopWireEnvelopeV1) {
		self.envelope = envelope
	}

	func refresh(recentLimit: Int) async throws -> DesktopWireEnvelopeV1 {
		calls += 1
		return envelope
	}
}

private actor BlockingSwitchTransport: ProviderSwitching {
	private var invocations = [ProviderSwitchTarget]()
	private var continuations = [CheckedContinuation<ProviderSwitchTransportOutcome, Never>]()

	func switchProvider(_ target: ProviderSwitchTarget) async -> ProviderSwitchTransportOutcome {
		invocations.append(target)
		return await withCheckedContinuation { continuation in
			continuations.append(continuation)
		}
	}

	func complete(_ outcome: ProviderSwitchTransportOutcome) {
		continuations.removeFirst().resume(returning: outcome)
	}

	func waitForInvocationCount(_ count: Int) async {
		while invocations.count < count {
			await Task.yield()
		}
	}

	func targets() -> [ProviderSwitchTarget] {
		invocations
	}
}

private actor ScanLockReleasingProcess: EmbeddedHelperProcess {
	private let lockURL: URL
	private let snapshot: Data
	private let releaseDelay: Duration?
	private var calls = 0
	private var sawLockDuringSnapshot = false

	init(lockURL: URL, snapshot: Data, releaseDelay: Duration? = .milliseconds(50)) {
		self.lockURL = lockURL
		self.snapshot = snapshot
		self.releaseDelay = releaseDelay
	}

	func run(executableURL _: URL, arguments: [String], environment _: [String: String], timeout _: Duration) async throws -> HelperProcessOutput {
        if arguments.contains("state-location") { return try fixtureStateLocation(root: lockURL.deletingLastPathComponent().path) }
		return HelperProcessOutput(exitStatus: 1, stdout: Data(), stderr: Data("unexpected non-stream invocation".utf8))
	}

	func runLines(
		executableURL _: URL,
		arguments _: [String],
		environment _: [String: String],
		timeout _: Duration,
		maximumLineBytes _: Int,
		maximumLines _: Int
	) async throws -> HelperProcessLinesOutput {
		calls += 1
		if calls == 1 {
			if let releaseDelay {
				let lockURL = lockURL
				Task {
					try? await Task.sleep(for: releaseDelay)
					try? FileManager.default.removeItem(at: lockURL)
				}
			}
			let lines = [UInt8](successfulScanStream()).split(separator: 0x0A).map { Data($0) }
			return HelperProcessLinesOutput(exitStatus: 0, stdoutLines: lines, stdoutBytes: successfulScanStream().count)
		}
		sawLockDuringSnapshot = FileManager.default.fileExists(atPath: lockURL.path)
		let lines = try snapshotChunkLines(snapshot, chunkBytes: 8 * 1024)
		return HelperProcessLinesOutput(exitStatus: 0, stdoutLines: lines, stdoutBytes: lines.reduce(0) { $0 + $1.count })
	}

	func snapshotObservedLock() -> Bool { sawLockDuringSnapshot }
}

@MainActor
private func waitUntil(_ predicate: @escaping @MainActor () -> Bool) async {
	for _ in 0 ..< 1000 {
		if predicate() {
			return
		}
		await Task.yield()
	}
}

private extension Array {
    var only: Element? {
        count == 1 ? first : nil
    }
}

private actor NativeLocationSequence {
    var values: [Result<NativeStateLocation, HelperExecutionError>]
    private(set) var calls = 0
    init(_ values: [Result<NativeStateLocation, HelperExecutionError>]) { self.values = values }
    func next() throws -> NativeStateLocation {
        calls += 1
        return try (values.count > 1 ? values.removeFirst() : values[0]).get()
    }
}

extension EmbeddedHelperRunnerTests {
    func testSessionOriginOperationsRecheckOwnershipAndReleaseOnQueryFailure() async throws {
        for operation in ["view", "batch", "origin"] {
            let account = try ownershipAccount()
            let bundle = try makeEmbeddedHelperBundle(in: account)
            let process = OriginOwnershipProbe(root: account.appendingPathComponent(".agentdeck").path)
            let session = NativeOwnershipSession(accountHome: { account })
            let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process,
                environment: ["HOME": account.path], ownershipSession: session)
            defer { runner.closeOwnershipSession() }
            _ = try await runner.resolveStateRoot()
            let fd = try exclusiveDescriptor(account)
            defer { Darwin.close(fd) }
            XCTAssertNotEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
            await process.failQuery()
            if operation == "origin" {
                _ = await runner.runSessionOriginCommand(["--format", "json", "session", "scope", "get"])
            } else {
                do {
                    if operation == "view" {
                        _ = try await runner.sessionScopeView(.init(scope: .all, client: "all", period: "today"))
                    } else {
                        _ = try await runner.sessionScopeBatch(scope: .all, recentLimit: 5, asOf: "2026-11-16T00:00:00Z")
                    }
                    XCTFail("failed ownership query must stop \(operation)")
                } catch {}
            }
            let calls = await process.operationCalls
            XCTAssertEqual(calls, 0, "\(operation) reached the helper without a successful ownership query")
            XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0, "\(operation) retained the prior ownership session")
            flock(fd, LOCK_UN)
        }
    }

    private func ownershipAccount() throws -> URL {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        addTeardownBlock { try? FileManager.default.removeItem(at: root) }
        return root.resolvingSymlinksInPath()
    }

    private func exclusiveDescriptor(_ account: URL) throws -> Int32 {
        let directory = account.appendingPathComponent("Library/Application Support/AgentDeck")
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let fd = Darwin.open(directory.appendingPathComponent("ownership.lock").path, O_CREAT | O_RDWR | O_CLOEXEC, 0o600)
        XCTAssertGreaterThanOrEqual(fd, 0)
        return fd
    }

    func testOwnershipSessionRechecksUnderLockAndReleasesOnLossAndClose() async throws {
        let account = try ownershipAccount()
        let real = NativeStateLocation(installed: true, stateRoot: account.appendingPathComponent(".agentdeck").path)
        let isolated = NativeStateLocation(installed: false, stateRoot: account.appendingPathComponent("isolated").path)
        let query = NativeLocationSequence([.success(real), .success(real), .success(isolated)])
        let session = NativeOwnershipSession(accountHome: { account })
        let first = try await session.resolve { try await query.next() }
        XCTAssertEqual(first.path, real.stateRoot)
        let count = await query.calls
        XCTAssertEqual(count, 2, "the first ownership observation must be checked under flock")
        let fd = try exclusiveDescriptor(account)
        defer { Darwin.close(fd); session.close() }
        XCTAssertNotEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
        let second = try await session.resolve { try await query.next() }
        XCTAssertEqual(second.path, isolated.stateRoot)
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
        flock(fd, LOCK_UN)
        _ = try await session.resolve { real }
        XCTAssertNotEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
        session.close()
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
        do { _ = try await session.resolve { real }; XCTFail("closed session reopened") } catch {}
    }

    func testOwnershipTransferBeforeLockConfirmationDoesNotRetainLock() async throws {
        let account = try ownershipAccount()
        let query = NativeLocationSequence([
            .success(NativeStateLocation(installed: true, stateRoot: account.appendingPathComponent(".agentdeck").path)),
            .success(NativeStateLocation(installed: false, stateRoot: account.appendingPathComponent("isolation").path))
        ])
        let session = NativeOwnershipSession(accountHome: { account })
        defer { session.close() }
        let path = try await session.resolve { try await query.next() }
        XCTAssertEqual(path.lastPathComponent, "isolation")
        let fd = try exclusiveDescriptor(account); defer { Darwin.close(fd) }
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
    }

    func testInstalledHelperUsingIsolatedStateDoesNotTakeOwnershipLock() async throws {
        let account = try ownershipAccount()
        let session = NativeOwnershipSession(accountHome: { account })
        defer { session.close() }
        _ = try await session.resolve { NativeStateLocation(installed: true, stateRoot: account.appendingPathComponent("isolation").path) }
        let fd = try exclusiveDescriptor(account); defer { Darwin.close(fd) }
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
    }

    func testOwnershipQueryFailureReleasesExistingSession() async throws {
        let account = try ownershipAccount()
        let session = NativeOwnershipSession(accountHome: { account })
        defer { session.close() }
        _ = try await session.resolve { NativeStateLocation(installed: true, stateRoot: account.appendingPathComponent(".agentdeck").path) }
        do { _ = try await session.resolve { throw HelperExecutionError.malformedOutput }; XCTFail("query failure accepted") } catch {}
        let fd = try exclusiveDescriptor(account); defer { Darwin.close(fd) }
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
    }

    func testOwnershipLockTimeoutIsBoundedAndNeverQueriesUnderExclusiveLock() async throws {
        let account = try ownershipAccount()
        let fd = try exclusiveDescriptor(account); defer { Darwin.close(fd) }
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
        let query = NativeLocationSequence([.success(NativeStateLocation(installed: true, stateRoot: account.appendingPathComponent(".agentdeck").path))])
        let session = NativeOwnershipSession(accountHome: { account }, lockWait: .milliseconds(30))
        defer { session.close() }
        do { _ = try await session.resolve { try await query.next() }; XCTFail("exclusive lock ignored") }
        catch { XCTAssertEqual(error as? HelperExecutionError, .stateBusy) }
        let calls = await query.calls
        XCTAssertEqual(calls, 1)
    }

    func testStateLocationRejectsInvalidWireBeforeAnyDirectProbe() throws {
        for payload in [
            #"{"schema_version":2,"command":"desktop.state-location","partial":false,"data":{"installed":true,"state_root":"/tmp/x"}}"#,
            #"{"schema_version":1,"command":"desktop.snapshot","partial":false,"data":{"installed":true,"state_root":"/tmp/x"}}"#,
            #"{"schema_version":1,"command":"desktop.state-location","partial":false,"data":{"installed":true,"state_root":"relative"}}"#,
            #"{"schema_version":1,"command":"desktop.state-location","partial":true,"data":{"installed":true,"state_root":"/tmp/x"}}"#
        ] { XCTAssertThrowsError(try NativeStateLocation.decode(Data(payload.utf8))) }
    }

    func testNativeHelperAndGoReceiptDriverShareOwnershipLock() async throws {
        let env = ProcessInfo.processInfo.environment
        let path = try XCTUnwrap(env["AGENTDECK_NATIVE_FIXTURE_ROOT"], "native harness must supply its isolated fixture; no production fallback")
        let root = URL(fileURLWithPath: path)
        guard root.path.hasPrefix("/private/tmp/agentdeck-macos-xctest.") else {
            throw CocoaError(.fileReadNoPermission)
        }
        let account = root.appendingPathComponent("account")
        let process = FoundationEmbeddedHelperProcess()
        let fixtureEnvironment = ["HOME": account.path, "PATH": "/usr/bin:/bin", "AGENTDECK_ACCEPTANCE_ACCOUNT_HOME": account.path,
                                  "AGENTDECK_NATIVE_FIXTURE_ROOT": root.path]
        func drive(_ action: String) async throws -> String {
            var environment = fixtureEnvironment
            environment["AGENTDECK_NATIVE_FIXTURE_ACTION"] = action
            let result = try await process.run(executableURL: root.appendingPathComponent("native-driver"),
                arguments: ["-test.run=^TestNativeOwnershipFixture$", "-test.v"], environment: environment, timeout: .seconds(10))
            guard result.exitStatus == 0 else {
                XCTFail(String(decoding: result.stdout + result.stderr, as: UTF8.self))
                throw HelperExecutionError.nonZeroExit(result.exitStatus)
            }
            return String(decoding: result.stdout, as: UTF8.self)
        }
        let registration = try await drive("register")
        XCTAssertTrue(registration.contains(root.appendingPathComponent("AgentDeck.app/Contents/Helpers/agentdeck").path))
        XCTAssertTrue(registration.contains(account.appendingPathComponent("Library/Application Support/AgentDeck/ownership.lock").path))
        let runner = EmbeddedHelperRunner(appBundleURL: root.appendingPathComponent("AgentDeck.app"), process: process,
            environment: fixtureEnvironment, ownershipSession: NativeOwnershipSession(accountHome: { account }))
        defer { runner.closeOwnershipSession() }
        let installed = try await runner.resolveStateRoot()
        XCTAssertEqual(installed.path, account.appendingPathComponent(".agentdeck").path)
        let blocked = try await drive("probe")
        XCTAssertTrue(blocked.contains("NATIVE_LOCK_BUSY"))
        _ = try await drive("delete")
        let isolated = try await runner.resolveStateRoot()
        XCTAssertNotEqual(isolated.path, installed.path)
        let released = try await drive("probe")
        XCTAssertTrue(released.contains("NATIVE_LOCK_ACQUIRED"))
        _ = try await drive("mismatch")
        let mismatch = try await runner.resolveStateRoot()
        XCTAssertNotEqual(mismatch.path, installed.path)
        let uninstalled = try await drive("probe")
        XCTAssertTrue(uninstalled.contains("NATIVE_LOCK_ACQUIRED"))
        _ = try await drive("register")
        _ = try await runner.resolveStateRoot()
        runner.closeOwnershipSession()
        let closed = try await drive("probe")
        XCTAssertTrue(closed.contains("NATIVE_LOCK_ACQUIRED"))
        print("Native ownership fixture: helper=\(try runner.embeddedHelperURL().path) lock=\(account.appendingPathComponent("Library/Application Support/AgentDeck/ownership.lock").path); receipt and lock scenario assertions executed")
    }
}

private actor SuspendedOwnershipQuery {
    private var continuation: CheckedContinuation<NativeStateLocation, Never>?
    private var released: NativeStateLocation?
    private let installed: @Sendable () -> Void
    init(installed: @escaping @Sendable () -> Void) { self.installed = installed }
    func query() async -> NativeStateLocation {
        await withCheckedContinuation { continuation in
            // finish() may have run first during test cleanup; never strand.
            if let released { continuation.resume(returning: released); return }
            self.continuation = continuation
            installed()
        }
    }
    func finish(_ location: NativeStateLocation) {
        released = location
        continuation?.resume(returning: location)
        continuation = nil
    }
}

extension EmbeddedHelperRunnerTests {
    func testClosingWhileQueryIsInFlightCannotReacquireOwnership() async throws {
        let account = try ownershipAccount()
        let session = NativeOwnershipSession(accountHome: { account })
        let reachedQuery = expectation(description: "ownership query continuation installed")
        let suspended = SuspendedOwnershipQuery(installed: { reachedQuery.fulfill() })
        let location = NativeStateLocation(installed: true, stateRoot: account.appendingPathComponent(".agentdeck").path)
        let work = Task { try await session.resolve { await suspended.query() } }
        // Cleanup runs on every exit path, including assertion failure: close
        // releases ownership, cancel stops the pending resolve, and finish
        // resumes a suspended or not-yet-entered query so work.result settles.
        addTeardownBlock {
            session.close()
            work.cancel()
            await suspended.finish(location)
            _ = await work.result
        }
        // The query signals once its continuation is installed. Scheduler
        // yields cannot prove that the suspension point was reached.
        let readiness = await XCTWaiter.fulfillment(of: [reachedQuery], timeout: 5)
        XCTAssertEqual(readiness, .completed, "query never reached its suspension point")
        guard readiness == .completed else { return }
        session.close()
        await suspended.finish(location)
        do { _ = try await work.value; XCTFail("closed during query but returned a usable path") }
        catch { XCTAssertEqual(error as? HelperExecutionError, .cancelled) }
        let fd = try exclusiveDescriptor(account); defer { Darwin.close(fd) }
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
    }
}

extension EmbeddedHelperRunnerTests {
    func testRestoreUsesEachQueriedRootInsteadOfHomeOrCachedPath() async throws {
        let home = try ownershipAccount()
        let bundle = try makeEmbeddedHelperBundle(in: home.appendingPathComponent("bundle"))
        let legacy = home.appendingPathComponent(".agentdeck")
        let empty = home.appendingPathComponent("empty")
        let populated = home.appendingPathComponent("populated")
        for root in [legacy, populated] {
            try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
            try Data().write(to: root.appendingPathComponent("agentdeck.sqlite3"))
        }
        let process = RecordingHelperProcess(behaviors: [.output(HelperProcessOutput(exitStatus: 1, stdout: Data()))],
                                            stateRoots: [empty.path, populated.path])
        let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": home.path])
        _ = try? await runner.readServingSnapshot()
        let first = await process.recordedInvocations()
        XCTAssertTrue(first.isEmpty, "HOME has a database but the helper-selected root does not")
        _ = try? await runner.readServingSnapshot()
        let second = await process.recordedInvocations()
        XCTAssertEqual(second.count, 1, "second query points to committed facts; do not cache the first root")
        XCTAssertFalse(second[0].arguments.contains("--state-dir"))
        let all = await process.recordedInvocations(includingStateLocation: true)
        XCTAssertEqual(all.filter { $0.arguments.contains("state-location") }.count, 2)
    }
}

private actor SuspendedOwnershipRecheck {
    let location: NativeStateLocation
    let recheckStarted: @Sendable () -> Void
    var calls = 0
    private var continuation: CheckedContinuation<NativeStateLocation, Never>?
    init(_ location: NativeStateLocation, recheckStarted: @escaping @Sendable () -> Void) {
        self.location = location
        self.recheckStarted = recheckStarted
    }
    func query() async -> NativeStateLocation {
        calls += 1
        if calls == 1 { return location }
        return await withCheckedContinuation {
            continuation = $0
            recheckStarted()
        }
    }
    func finish() { continuation?.resume(returning: location); continuation = nil }
}

extension EmbeddedHelperRunnerTests {
    func testCloseReleasesProvisionalLockBeforeRecheckReturns() async throws {
        let account = try ownershipAccount()
        let session = NativeOwnershipSession(accountHome: { account })
        let reachedRecheck = expectation(description: "provisional ownership lock acquired; recheck suspended")
        let suspended = SuspendedOwnershipRecheck(
            NativeStateLocation(installed: true, stateRoot: account.appendingPathComponent(".agentdeck").path),
            recheckStarted: { reachedRecheck.fulfill() }
        )
        let work = Task { try await session.resolve { await suspended.query() } }
        // The actor signals after the real shared lock is acquired and the
        // recheck continuation is installed. Scheduler yields cannot prove it.
        await fulfillment(of: [reachedRecheck], timeout: 5)
        let fd = try exclusiveDescriptor(account); defer { Darwin.close(fd) }
        XCTAssertNotEqual(flock(fd, LOCK_EX | LOCK_NB), 0)
        session.close()
        XCTAssertEqual(flock(fd, LOCK_EX | LOCK_NB), 0, "termination must release even before recheck finishes")
        await suspended.finish()
        do { _ = try await work.value; XCTFail("closed recheck returned a path") }
        catch { XCTAssertEqual(error as? HelperExecutionError, .cancelled) }
    }
}

extension EmbeddedHelperRunnerTests {
    func testPhysicalStatePathMatchesAliasesBeforeFirstDatabaseExists() throws {
        let suffix = "agentdeck-path-check-" + UUID().uuidString + "/.agentdeck"
        let a = try NativeOwnershipSession.physicalPath(URL(fileURLWithPath: "/tmp/" + suffix))
        let b = try NativeOwnershipSession.physicalPath(URL(fileURLWithPath: "/private/tmp/" + suffix))
        XCTAssertEqual(a, b)
    }
}

private actor OriginOwnershipProbe: EmbeddedHelperProcess {
    let root: String
    var queryFails = false
    private(set) var operationCalls = 0
    init(root: String) { self.root = root }
    func failQuery() { queryFails = true }
    func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
        if arguments == ["desktop", "state-location", "--format", "json"] {
            if queryFails { throw HelperExecutionError.malformedOutput }
            let payload: [String: Any] = ["schema_version": 1, "command": "desktop.state-location", "partial": false, "data": ["installed": true, "state_root": root]]
            return HelperProcessOutput(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: payload))
        }
        operationCalls += 1
        throw HelperExecutionError.malformedOutput
    }
}

extension EmbeddedHelperRunnerTests {
	/// One helper `desktop snapshot --wire-version 2` line whose publication
	/// carries sparse health: a summary without rows, checks set to `checks`.
	private func sparseHealthServingLine(checks: Any,
		coreSchema: Int = DesktopServingGenerationV2.maximumSupportedCoreSchema,
		sessionSchema: Int = DesktopServingGenerationV2.supportedSessionSchema) throws -> Data {
		let generatedAt = "2026-08-13T10:00:00Z"
		var payload = try XCTUnwrap(JSONSerialization.jsonObject(with: producerFixtureData("snapshot-complete.json")) as? [String: Any])
		payload["generated_at"] = generatedAt
		var data = try XCTUnwrap(payload["data"] as? [String: Any])
		data["generated_at"] = generatedAt
		data["health"] = ["available": true, "status": "degraded", "healthy": false,
			"problems": 2, "warnings": 2, "errors": 0, "checks": checks] as [String: Any]
		payload["data"] = data
		let coverage: [String: Any] = ["state": "complete", "inventory_id": "fixture", "observed_at": generatedAt, "sources": 2, "committed": 2]
		let header: [String: Any] = [
			"format_version": 1, "wire_version": 2, "publication_id": "sparse-health", "projection_version": 1,
			"usage_parser_version": 1, "session_prepared": true, "timezone": "UTC",
			"window_start": "2026-08-13T00:00:00Z", "window_end": "2026-08-14T00:00:00Z", "generated_at": generatedAt,
			"active_generation": "1:3/2:4", "pricing_revision": 3, "data_observed_through": generatedAt, "freshness": "stale",
			"usage_coverage": coverage, "session_coverage": coverage,
			"generation": ["state_identity": "fixture-state", "core_epoch": 1, "session_epoch": 2, "core_schema": coreSchema,
				"session_schema": sessionSchema, "usage_revision": 3, "session_revision": 4] as [String: Any],
		]
		var line = try JSONSerialization.data(withJSONObject: [
			"schema_version": 1, "command": "desktop.serving", "partial": false, "warnings": [String](),
			"data": ["header": header, "payload": payload] as [String: Any],
		] as [String: Any])
		line.append(0x0A)
		return line
	}

	// Only a publication of two databases on the current coverage storage may
	// be restored: neither an older pair nor half an upgrade.
	func testRestoreRejectsMixedServingStorageVersion() async throws {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		let stateRoot = home.appendingPathComponent(".agentdeck")
		try FileManager.default.createDirectory(at: stateRoot, withIntermediateDirectories: true)
		addTeardownBlock { try? FileManager.default.removeItem(at: home) }
		XCTAssertTrue(FileManager.default.createFile(atPath: stateRoot.appendingPathComponent("agentdeck.sqlite3").path, contents: Data()))
		let bundle = try makeEmbeddedHelperBundle(in: home.appendingPathComponent("bundle"))
		let invalidPairs = [(43, 1), (44, 1), (45, 0), (45, 1), (45, 3), (46, 0), (46, 1), (46, 3), (47, 2)]
		let validPairs = [(45, 2), (46, 2)]
		let process = RecordingHelperProcess(behaviors: try (invalidPairs + validPairs).map { core, session in
			.output(HelperProcessOutput(exitStatus: 0, stdout: try sparseHealthServingLine(checks: [Any](), coreSchema: core, sessionSchema: session)))
		})
		let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": home.path])
		for (core, session) in invalidPairs {
			do {
				_ = try await runner.readServingSnapshot()
				XCTFail("restored core \(core) with session storage \(session)")
			} catch {
				XCTAssertEqual(error as? DesktopWireError, .invalidEnvelope, "core \(core), session \(session)")
			}
		}
		for (core, session) in validPairs {
			let restored = try await runner.readServingSnapshot()
			XCTAssertEqual(restored.header.generation.coreSchema, core)
			XCTAssertEqual(restored.header.generation.sessionSchema, session)
		}
	}

	// The upgrade needs the ownership lock exclusively, so it must run before
	// this App takes its long-lived shared lock, or after giving it up again.
	func testProtectedMigrationPrecedesSharedOwnershipSession() async throws {
		let location = ["desktop", "state-location", "--format", "json"]
		let migrate = ["--format", "json", "state", "migrate"]
		struct Case {
			let name: String
			let pending: [Bool]
			var status: Int32 = 0
			var reason: String?
			let calls: [[String]]
			let error: HelperExecutionError?
		}
		for item in [
			Case(name: "nothing pending", pending: [false], calls: [location, location], error: nil),
			Case(name: "pending", pending: [true, false], calls: [location, migrate, location, location], error: nil),
			Case(name: "pending under the lock", pending: [false, true, false], calls: [location, location, migrate, location, location], error: nil),
			Case(name: "still pending", pending: [true], calls: [location, migrate, location], error: .timedOut),
			Case(name: "always restored", pending: [false, true, false, true], calls: [location, location, migrate, location, location], error: .timedOut),
			Case(name: "failed", pending: [true], status: 1, calls: [location, migrate], error: .nonZeroExit(1)),
			Case(name: "busy", pending: [true], status: 1, reason: "ownership_busy", calls: [location, migrate], error: .stateBusy),
			Case(name: "refused", pending: [true], status: 1, reason: "receipt_other_executable", calls: [location, migrate], error: .nonZeroExit(1)),
			Case(name: "lock unavailable", pending: [true], status: 1, reason: "ownership_lock_unavailable", calls: [location, migrate], error: .nonZeroExit(1)),
		] {
			let account = try ownershipTestAccount()
			let process = MigratingHelperProcess(account: account, pending: item.pending, migrationStatus: item.status, migrationReason: item.reason)
			let bundle = try makeEmbeddedHelperBundle(in: account.appendingPathComponent("bundle"))
			let session = NativeOwnershipSession(accountHome: { account })
			let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": account.path], ownershipSession: session)
			do {
				let root = try await runner.resolveStateRoot()
				XCTAssertNil(item.error, item.name)
				XCTAssertEqual(root.path, account.appendingPathComponent(".agentdeck").path, item.name)
			} catch {
				XCTAssertEqual(error as? HelperExecutionError, item.error, item.name)
			}
			let calls = await process.calls, exclusive = await process.exclusiveDuringMigration, budget = await process.migrationTimeout
			XCTAssertEqual(calls, item.calls, item.name)
			XCTAssertEqual(exclusive, item.calls.filter { $0 == migrate }.map { _ in true }, "\(item.name): the App held its lock during the upgrade")
			if item.calls.contains(migrate) { XCTAssertEqual(budget, EmbeddedHelperRunner.stateMigrationTimeout, item.name) }
			XCTAssertEqual(try exclusiveOwnershipIsFree(account), item.error != nil, "\(item.name): shared session afterwards")
			session.close()
			XCTAssertTrue(try exclusiveOwnershipIsFree(account), item.name)
		}
	}

	func testReadOnlyQuotaSnapshotLeavesPendingMigrationToRefresh() async throws {
		let location = ["desktop", "state-location", "--format", "json"]
		for pending in [[true], [false, true]] {
			let account = try ownershipTestAccount()
			addTeardownBlock { try? FileManager.default.removeItem(at: account) }
			let bundle = try makeEmbeddedHelperBundle(in: account.appendingPathComponent("bundle"))
			let process = MigratingHelperProcess(account: account, pending: pending, migrationStatus: 0, migrationReason: nil)
			let session = NativeOwnershipSession(accountHome: { account })
			defer { session.close() }
			let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process,
				environment: ["HOME": account.path], ownershipSession: session)

			let subscription = await runner.fetchSubscription()
			let calls = await process.calls
			XCTAssertNil(subscription)
			XCTAssertEqual(calls, Array(repeating: location, count: pending.count))
			XCTAssertTrue(try exclusiveOwnershipIsFree(account))
		}
	}

	// Under the lock, a busy helper and a changed root both give the lock up
	// and start over from the first query, within a limit.
	func testOwnershipRecheckStartsOverWhenBusyOrMoved() async throws {
		struct Case {
			let name: String
			let answers: [StateLocationProcess.Answer]
			let calls: Int?
			let root: String?
			var error = HelperExecutionError.malformedOutput
		}
		for item in [
			Case(name: "busy once", answers: [.owned, .busy, .owned, .owned], calls: 4, root: ".agentdeck"),
			Case(name: "ownership busy at the entry", answers: [.ownershipBusy, .owned, .owned], calls: 3, root: ".agentdeck"),
			Case(name: "moved and back", answers: [.owned, .isolated, .owned, .owned], calls: 4, root: ".agentdeck"),
			Case(name: "moved for good", answers: [.owned, .isolated], calls: 3, root: "isolated"),
			Case(name: "always busy", answers: [.owned, .busy], calls: nil, root: nil, error: .stateBusy),
			Case(name: "ownership always busy", answers: [.ownershipBusy], calls: nil, root: nil, error: .stateBusy),
			Case(name: "always moving", answers: [.owned, .isolated, .owned, .isolated, .owned, .isolated, .owned, .isolated, .owned, .isolated, .owned, .isolated], calls: nil, root: nil, error: .timedOut),
			Case(name: "other failure", answers: [.owned, .broken], calls: 2, root: nil),
			// A lock file nobody holds but that cannot be opened: no waiting, not busy.
			Case(name: "lock unavailable", answers: [.lockUnavailable], calls: 1, root: nil),
		] {
			let account = try ownershipTestAccount()
			let process = StateLocationProcess(account: account, answers: item.answers)
			let bundle = try makeEmbeddedHelperBundle(in: account.appendingPathComponent("bundle"))
			let session = NativeOwnershipSession(accountHome: { account }, restartWait: .milliseconds(item.calls == nil ? 40 : 5_000), restartDelay: .milliseconds(20))
			let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": account.path], ownershipSession: session)
			do {
				let root = try await runner.resolveStateRoot()
				XCTAssertEqual(root.lastPathComponent, item.root, item.name)
			} catch {
				XCTAssertNil(item.root, "\(item.name): \(error)")
				XCTAssertEqual(error as? HelperExecutionError, item.error, item.name)
			}
			let calls = await process.calls, heldBeforeRestart = await process.heldAtEntry
			if let expected = item.calls { XCTAssertEqual(calls, expected, item.name) } else { XCTAssertLessThanOrEqual(calls, 8, item.name) }
			XCTAssertFalse(heldBeforeRestart, "\(item.name): started over with the lock held")
			XCTAssertEqual(try exclusiveOwnershipIsFree(account), item.root != ".agentdeck", item.name)
			session.close()
		}
	}

	func testOwnershipRestartNeverBeginsAfterItsWindow() async throws {
		let account = try ownershipTestAccount()
		let process = StateLocationProcess(account: account, answers: [.ownershipBusy])
		let bundle = try makeEmbeddedHelperBundle(in: account.appendingPathComponent("bundle"))
		let session = NativeOwnershipSession(accountHome: { account }, restartWait: .seconds(3), restartDelay: .seconds(4))
		let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": account.path], ownershipSession: session)
		do {
			_ = try await runner.resolveStateRoot()
			XCTFail("resolved a root nobody answered")
		} catch {
			XCTAssertEqual(error as? HelperExecutionError, .stateBusy)
		}
		let calls = await process.calls
		XCTAssertEqual(calls, 1)
		session.close()
	}

	// The helper serves a sparse publication's health with checks as []; the
	// native restore keeps its summary instead of failing. A null checks value
	// is outside the wire: the restore rejects it before installing anything,
	// which is why the helper normalizes absent checks to [].
	func testRestoreKeepsSparseHealthServedWithEmptyChecksAndRejectsNullChecks() async throws {
		let home = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
		let stateRoot = home.appendingPathComponent(".agentdeck")
		try FileManager.default.createDirectory(at: stateRoot, withIntermediateDirectories: true)
		addTeardownBlock { try? FileManager.default.removeItem(at: home) }
		XCTAssertTrue(FileManager.default.createFile(atPath: stateRoot.appendingPathComponent("agentdeck.sqlite3").path, contents: Data()))
		let bundle = try makeEmbeddedHelperBundle(in: home.appendingPathComponent("bundle"))
		let process = RecordingHelperProcess(behaviors: [
			.output(HelperProcessOutput(exitStatus: 0, stdout: try sparseHealthServingLine(checks: [Any]()))),
			.output(HelperProcessOutput(exitStatus: 0, stdout: try sparseHealthServingLine(checks: NSNull()))),
		])
		let runner = EmbeddedHelperRunner(appBundleURL: bundle, process: process, environment: ["HOME": home.path])

		let restored = try await runner.readServingSnapshot()
		let health = restored.payload.data.health
		XCTAssertEqual(restored.header.publicationID, "sparse-health")
		XCTAssertEqual(health.checks, [])
		XCTAssertEqual(health.status, "degraded")
		XCTAssertFalse(health.healthy)
		XCTAssertEqual([health.problems, health.warnings, health.errors], [2, 2, 0])

		do {
			_ = try await runner.readServingSnapshot()
			XCTFail("a null health.checks restored a snapshot")
		} catch DecodingError.valueNotFound(_, let context) {
			XCTAssertEqual(context.codingPath.last?.stringValue, "checks")
		}
	}
}

private func ownershipTestAccount() throws -> URL {
	let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
	try FileManager.default.createDirectory(at: root.appendingPathComponent("Library/Application Support/AgentDeck"), withIntermediateDirectories: true)
	return root.resolvingSymlinksInPath()
}

private func exclusiveOwnershipIsFree(_ account: URL) throws -> Bool {
	let fd = Darwin.open(account.appendingPathComponent("Library/Application Support/AgentDeck/ownership.lock").path, O_CREAT | O_RDWR | O_CLOEXEC, 0o600)
	guard fd >= 0 else { throw CocoaError(.fileReadUnknown) }
	defer { Darwin.close(fd) }
	return flock(fd, LOCK_EX | LOCK_NB) == 0
}

/// A helper that answers location queries from a list, repeating the last.
private actor StateLocationProcess: EmbeddedHelperProcess {
	enum Answer { case owned, isolated, busy, ownershipBusy, lockUnavailable, broken }
	private let account: URL
	private var answers: [Answer]
	private var entry = true
	private(set) var calls = 0
	private(set) var heldAtEntry = false

	init(account: URL, answers: [Answer]) {
		self.account = account
		self.answers = answers
	}

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		calls += 1
		let answer = answers.count > 1 ? answers.removeFirst() : answers[0]
		if entry, try !exclusiveOwnershipIsFree(account) { heldAtEntry = true }
		func failure(_ error: [String: Any]) throws -> HelperProcessOutput {
			entry = true
			return HelperProcessOutput(exitStatus: 1, stdout: Data(), stderr: try JSONSerialization.data(withJSONObject: ["schema_version": 1, "error": error] as [String: Any]))
		}
		switch answer {
		case .busy: return try failure(["code": "state_busy", "message": "busy"])
		case .ownershipBusy: return try failure(["code": "state_ownership_refused", "message": "refused", "details": ["resource": "state_root", "reason": "ownership_busy"]])
		case .lockUnavailable: return try failure(["code": "state_ownership_refused", "message": "refused", "details": ["resource": "state_root", "reason": "ownership_lock_unavailable"]])
		case .broken: return try failure(["code": "runtime_error", "message": "broken"])
		case .owned, .isolated:
			entry = answer == .isolated
			return HelperProcessOutput(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
				"schema_version": 1, "command": "desktop.state-location", "partial": false,
				"data": ["installed": answer == .owned, "state_root": account.appendingPathComponent(answer == .owned ? ".agentdeck" : "isolated").path]] as [String: Any]))
		}
	}
}

/// A helper whose state needs an upgrade according to `pending`, one answer
/// per location query. Its upgrade checks that it could own the state alone.
private actor MigratingHelperProcess: EmbeddedHelperProcess {
	private let account: URL
	private var pending: [Bool]
	private let migrationStatus: Int32
	private let migrationReason: String?
	private(set) var calls = [[String]]()
	private(set) var exclusiveDuringMigration = [Bool]()
	private(set) var migrationTimeout: Duration?

	init(account: URL, pending: [Bool], migrationStatus: Int32, migrationReason: String?) {
		self.migrationReason = migrationReason
		self.account = account
		self.pending = pending
		self.migrationStatus = migrationStatus
	}

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		calls.append(arguments)
		if arguments.contains("state-location") {
			let needed = pending.count > 1 ? pending.removeFirst() : pending[0]
			var data: [String: Any] = ["installed": true, "state_root": account.appendingPathComponent(".agentdeck").path]
			if needed { data["migration_required"] = true }
			return HelperProcessOutput(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
				"schema_version": 1, "command": "desktop.state-location", "partial": false, "data": data] as [String: Any]))
		}
		exclusiveDuringMigration.append(try exclusiveOwnershipIsFree(account))
		migrationTimeout = timeout
		let stderr = try migrationReason.map { try JSONSerialization.data(withJSONObject: ["schema_version": 1, "error": [
			"code": "state_ownership_refused", "message": "refused", "details": ["resource": "state_root", "reason": $0]] as [String: Any]] as [String: Any]) }
		return HelperProcessOutput(exitStatus: migrationStatus, stdout: Data(), stderr: stderr ?? Data())
	}
}

private let usageRoundIssue = #"[{"path":"fixture","category":"transcript","reason":"unreadable"}]"#

// Keep the raw count token: JSONSerialization would normalize 3.0 and 3e0.
func usageRoundStream(scan: Bool, count: String? = "3", usage: String = "completed",
	session: String = "completed", usageIssues: String? = nil, sessionIssues: String? = nil,
	partial: Bool = false, round: String = "round-a", failure: String = "scan_failed",
	publicationID: String? = nil) -> Data {
	let changes = count.map { #","changes":{"malformed":\#($0)}"# } ?? ""
	let issues = usageIssues.map { #","source_issues":\#($0)"# } ?? ""
	let other = sessionIssues.map { #","source_issues":\#($0)"# } ?? ""
	let error = session == "failed" ? #","error_code":"\#(failure)""# : ""
	let domains = #""usage":{"state":"\#(usage)"\#(changes)\#(issues)},"session":{"state":"\#(session)"\#(error)\#(other)}"#
	let header = scan ? #""schema_version":1,"command":"scan","scope":"both","generated_at":"2026-08-13T10:00:00Z""#
		: #""schema_version":2,"command":"desktop.bootstrap""#
	let progress = #""sequence":2,"stage":"completed","usage":{"state":"\#(usage)","committed":2,"skipped":0},"session":{"state":"\#(session)","committed":2,"skipped":0}"#
	let first = #"{\#(header),"type":"progress","data":{\#(progress)}\#(scan ? ",\"partial\":false" : "")}"#
	// Result.FinalPublication is set only for App-owned whole-round results.
	let publication = publicationID.map { #","final_publication":{"state":"succeeded","publication_id":"\#($0)"}"# } ?? ""
	let last = scan ? #"{\#(header),"type":"result","data":{"scope":"both",\#(domains)},"partial":\#(partial)}"#
		: #"{\#(header),"type":"terminal","data":{"round_id":"\#(round)",\#(domains)\#(publication)}}"#
	return Data((first + "\n" + last + "\n").utf8)
}

func usageRoundFailure(scan: Bool) -> Data {
	Data(#"{"schema_version":1,"command":"\#(scan ? "scan" : "desktop.bootstrap")","error":{"code":"runtime_error","message":"synthetic"}}"#.utf8)
}

func usageRoundPublication(_ snapshot: DesktopServingSnapshotV2) throws -> Data {
	var data = try JSONSerialization.data(withJSONObject: ["schema_version": 2, "command": "desktop.bootstrap",
		"type": "publication", "data": JSONSerialization.jsonObject(with: JSONEncoder().encode(snapshot))])
	data.append(10)
	return data
}

extension EmbeddedHelperRunnerTests {
	/// A bootstrap publication's quota section answers the bootstrap's own
	/// request; one answering another keeps the rest of the publication.
	@MainActor func testBootstrapPublicationQuotaAnswersOnlyItsOwnRequest() async throws {
		let snapshot = try servingCoordinatorFixture(id: "boot", full: true)
		let line = try usageRoundPublication(snapshot)
		let replayed = HelperProcessOutput(exitStatus: 0, stdout: line).answering("an-earlier-request").stdout
		let tail = usageRoundStream(scan: false, count: "0", publicationID: snapshot.header.publicationID)
		for (name, echoes, publication, answered) in [("own", true, line, true), ("replayed", false, replayed, false), ("unanswered", false, line, false)] {
			let process = UsageRoundProcess([.output(.init(exitStatus: 0, stdout: publication + tail))], echoes: echoes)
			let result = try await usageRoundRunner(process).bootstrapServingSnapshot(progress: { _ in }, publication: { _ in })
			let delivered = try XCTUnwrap(result, name)
			XCTAssertEqual(delivered.payload.data.subscription, answered ? snapshot.payload.data.subscription : .unavailable, name)
			XCTAssertEqual(delivered.payload.data.usage, snapshot.payload.data.usage, name)
			let calls = await process.calls
			let bootstrap = try XCTUnwrap(calls.first { $0.contains("bootstrap") }, name)
			XCTAssertEqual(bootstrap.dropLast().suffix(1), ["--request-id"], name)
			XCTAssertNotNil(UUID(uuidString: bootstrap.last ?? ""), name)
		}
	}

	func testUsageRoundAcceptanceHelperPairing() throws {
		func makeHome() throws -> String {
			var template = "/private/tmp/agentdeck-menubar-acceptance.XXXXXX".utf8CString
			let root = try template.withUnsafeMutableBufferPointer { bytes in
				try String(cString: XCTUnwrap(mkdtemp(XCTUnwrap(bytes.baseAddress))))
			}
			addTeardownBlock { try FileManager.default.removeItem(atPath: root) }
			let home = root + "/home"
			try FileManager.default.createDirectory(atPath: home, withIntermediateDirectories: false)
			return home
		}

		let home = try makeHome()
		let alias = String(home.dropFirst("/private".count))
		let otherHome = try makeHome()
		let hostedHome = "/private/tmp/agentdeck-macos-xctest.Abc123/home"
		let debugGroup = "N2FZ2FNRTU.group.com.kitdine.agentdeck.debug"
		func paired(_ suffix: String, name: String? = nil, group: String = debugGroup,
			testHome: String? = home, runnerHome: String = home) -> Bool {
			let app = URL(fileURLWithPath: "/apps/macos/build/acceptance/AgentDeckAcceptance-\(name ?? suffix).app")
			return EmbeddedHelperRunner.isPairedUsageHelper(
				appBundleURL: app, process: FoundationEmbeddedHelperProcess(), runnerHome: runnerHome,
				mainBundleURL: app, bundleIdentifier: "com.kitdine.agentdeck.acceptance.\(suffix)",
				appGroupIdentifier: group, testHome: testHome)
		}

		XCTAssertTrue(paired("quotaalerts"))
		XCTAssertTrue(paired("atp13"))
		XCTAssertTrue(paired("atp13", runnerHome: alias))
		XCTAssertFalse(paired("atp13", runnerHome: otherHome))
		XCTAssertFalse(paired("atp13", runnerHome: String(otherHome.dropFirst("/private".count))))
		XCTAssertFalse(paired("atp13", testHome: alias, runnerHome: alias))
		XCTAssertFalse(paired("atp13", name: "quotaalerts"))
		XCTAssertFalse(paired("atp13", group: "N2FZ2FNRTU.group.com.kitdine.agentdeck"))
		XCTAssertFalse(paired("atp13", testHome: nil))
		XCTAssertFalse(paired("atp13", testHome: hostedHome, runnerHome: hostedHome))
		XCTAssertFalse(paired("atp13", runnerHome: hostedHome))
	}

	func testUsageRoundMainAppHelperPairing() {
		let app = URL(fileURLWithPath: "/Applications/AgentDeck.app")
		func paired(_ id: String, bundle: URL = app,
			process: any EmbeddedHelperProcess = FoundationEmbeddedHelperProcess()) -> Bool {
			EmbeddedHelperRunner.isPairedUsageHelper(
				appBundleURL: bundle, process: process, runnerHome: nil, mainBundleURL: app,
				bundleIdentifier: id, appGroupIdentifier: "", testHome: nil)
		}

		for id in ["com.kitdine.agentdeck", "com.kitdine.agentdeck.debug", "com.kitdine.agentdeck.perf"] {
			XCTAssertTrue(paired(id))
		}
		XCTAssertFalse(paired("com.kitdine.agentdeck.shared"))
		XCTAssertFalse(paired("com.kitdine.agentdeck", bundle: URL(fileURLWithPath: "/tmp/AgentDeck.app")))
		XCTAssertFalse(paired("com.kitdine.agentdeck.debug", bundle: URL(fileURLWithPath: "/tmp/AgentDeck.app")))
		XCTAssertFalse(paired("com.kitdine.agentdeck.debug", process: UsageRoundProcess([])))
	}

	@MainActor private func usageResult(_ output: HelperProcessOutput, scan: Bool, paired: Bool = true,
		publication: Bool = true) async throws -> DesktopRefreshCoordinator {
		let now = try XCTUnwrap(DesktopTimestamp.date(from: "2026-08-13T10:00:00Z"))
		let full = try servingCoordinatorFixture(id: "fixture", full: true)
		let prefix = !scan && publication ? try usageRoundPublication(full) : Data()
		let result = HelperProcessOutput(exitStatus: output.exitStatus, stdout: prefix + output.stdout, stderr: output.stderr,
			stdoutTruncated: output.stdoutTruncated, stderrTruncated: output.stderrTruncated)
		let process = UsageRoundProcess([.output(result), .output(.init(exitStatus: 0, stdout: try JSONEncoder().encode(full.payload)))])
		let runner = try usageRoundRunner(process, paired: paired)
		let host: any DesktopSnapshotRefreshing = scan ? UsageRoundScanHost(runner) : DesktopHost(runner: runner)
		let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
		await coordinator.requestFullRefresh(trigger: .manual)
		return coordinator
	}

	@MainActor func testUsageRoundOnlyStrictPositiveInt64AndKnownCoverage() async throws {
		for scan in [false, true] {
			let publicationID = scan ? nil : "fixture"
			for count in [nil, "null", "0", "-1", "true", "\"3\"", "3.5", "3.0", "3e0", "9223372036854775808", "1,\"malformed\":3"] {
				let result = try await usageResult(.init(exitStatus: 0, stdout: usageRoundStream(scan: scan, count: count, publicationID: publicationID)), scan: scan)
				XCTAssertNil(result.usageRoundObservation, count ?? "absent")
				guard case .succeeded = result.fullAttempt else { return XCTFail("invalid statistic damaged the snapshot") }
			}
			for issues in ["null", "true", "{}", "[1]", "[{}]", "\"bad\""] {
				let result = try await usageResult(.init(exitStatus: 0, stdout: usageRoundStream(scan: scan, usageIssues: issues, publicationID: publicationID)), scan: scan)
				XCTAssertNil(result.usageRoundObservation)
				guard case .succeeded = result.fullAttempt else { return XCTFail("unknown coverage damaged the snapshot") }
			}
			let max = usageRoundStream(scan: scan, count: String(Int64.max), usageIssues: "[]", publicationID: publicationID)
			let result = try await usageResult(.init(exitStatus: 0, stdout: max), scan: scan)
			XCTAssertEqual(result.usageRoundObservation?.malformed, Int64.max)
			XCTAssertEqual(result.usageRoundObservation?.hasSourceIssues, false)
			let legacy = try await usageResult(.init(exitStatus: 0, stdout: usageRoundStream(scan: scan, publicationID: publicationID)),
				scan: scan, paired: false)
			XCTAssertNil(legacy.usageRoundObservation)
			guard case .succeeded = legacy.fullAttempt else { return XCTFail("legacy success changed") }
		}
	}

	@MainActor func testUsageRoundIndependentDomainsAndGoOmissionRules() async throws {
		for scan in [true, false] {
			for (name, partial, other, usageFailed, sessionFailed) in [
				("partial", true, false, false, false), ("session-issue", false, true, false, false),
				("session-failed", false, false, false, true), ("partial-session-failed", true, false, false, true),
				("usage-failed", false, false, true, false), ("both-failed", false, false, true, true),
			] {
				let stream: Data
				if let dir = ProcessInfo.processInfo.environment["AGENTDECK_USAGE_ROUND_TEST_DIR"] {
					let file = (scan ? "scan-" : "desktop.bootstrap-") + name + ".ndjson"
					stream = try Data(contentsOf: URL(fileURLWithPath: dir).appendingPathComponent(file))
				} else {
					stream = usageRoundStream(scan: scan, usage: usageFailed ? "failed" : "completed",
						session: sessionFailed ? "failed" : "completed", usageIssues: partial ? usageRoundIssue : nil,
						sessionIssues: other ? usageRoundIssue : nil, partial: true)
				}
				let failed = usageFailed || sessionFailed
				let result = try await usageResult(.init(exitStatus: failed ? 1 : 0, stdout: stream,
					stderr: failed ? usageRoundFailure(scan: scan) : Data()), scan: scan)
				XCTAssertEqual(result.usageRoundObservation?.malformed, usageFailed ? nil : 3, name)
				XCTAssertEqual(result.usageRoundObservation?.hasSourceIssues, usageFailed ? nil : partial, name)
				if failed || scan {
					guard case let .failed(_, issue, _) = result.fullAttempt else { return XCTFail("failure changed: " + name) }
					XCTAssertEqual(issue, .helper(failed ? .nonZeroExit(1) : .malformedOutput))
				} else {
					XCTAssertNotNil(result.latestSnapshot, "domain observation must retain a usable publication")
					// The Go domain-boundary encoder fixture also omits final_publication.
					XCTAssertEqual(result.fullAttempt, .idle, "a domain-only terminal provides no final publication evidence")
				}
			}
		}
	}

	@MainActor func testUsageRoundUnknownSessionSchemaRetainsCountAndRetry() async throws {
		for scan in [true, false] {
			let name = scan ? "scan" : "desktop.bootstrap"
			let stdout, stderr: Data
			if let dir = ProcessInfo.processInfo.environment["AGENTDECK_USAGE_ROUND_TEST_DIR"] {
				let root = URL(fileURLWithPath: dir)
				stdout = try Data(contentsOf: root.appendingPathComponent(name + "-unknown-schema.ndjson"))
				stderr = try Data(contentsOf: root.appendingPathComponent(name + "-unknown-schema-stderr.ndjson"))
			} else {
				stdout = usageRoundStream(scan: scan, session: "failed", partial: true, failure: "unknown_schema")
				stderr = usageRoundFailure(scan: scan)
			}
			let snapshot = try servingCoordinatorFixture(id: "retry", full: true,
				generationChanges: ["core_schema": DesktopServingGenerationV2.maximumSupportedCoreSchema])
			let now = try XCTUnwrap(DesktopTimestamp.date(from: snapshot.header.generatedAt))
			let prefix = scan ? Data() : try usageRoundPublication(snapshot)
			let retry = prefix + usageRoundStream(scan: scan, count: "0", round: "retry",
				publicationID: scan ? nil : snapshot.header.publicationID)
			let process = UsageRoundProcess([
				.output(.init(exitStatus: 1, stdout: stdout, stderr: stderr)),
				.output(.init(exitStatus: 0, stdout: retry)),
				.output(.init(exitStatus: 0, stdout: try JSONEncoder().encode(snapshot.payload))),
			])
			let runner = try usageRoundRunner(process)
			let host: any DesktopSnapshotRefreshing = scan ? UsageRoundScanHost(runner) : DesktopHost(runner: runner)
			let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil, wallNow: { now })
			await coordinator.requestExplicitManualRefresh()
			XCTAssertEqual(coordinator.usageRoundObservation, .init(malformed: 3, hasSourceIssues: false), name)
			guard case let .failed(_, issue, _) = coordinator.fullAttempt else { return XCTFail(name + " unexpectedly succeeded") }
			XCTAssertEqual(issue, .helper(.nonZeroExit(1)))
			XCTAssertEqual(coordinator.state, .degraded(previous: coordinator.latestSnapshot, issue: issue))
			await coordinator.requestExplicitManualRefresh()
			XCTAssertNil(coordinator.usageRoundObservation)
			XCTAssertEqual(coordinator.state, .ready(snapshot.payload))
			guard case .succeeded = coordinator.fullAttempt else { return XCTFail("retry failed: " + name) }
		}
	}

	func testUsageRoundSessionFailureRequiresMatchingCommandError() throws {
		for scan in [true, false] {
			for code in ["scan_failed", "source_identity_pending", "unknown_schema", "state_busy", "schema_ahead",
				"lock_lost", "unrecognized", "cancelled", "deadline_exceeded", "state_ownership_refused"] {
				let bytes = usageRoundStream(scan: scan, session: "failed", partial: true, failure: code)
				let last = try XCTUnwrap(bytes.split(separator: 10).last)
				let terminal = DesktopUsageRoundTerminal.decode(Data(last), bootstrap: !scan)
				if ["lock_lost", "unrecognized", "cancelled", "deadline_exceeded", "state_ownership_refused"].contains(code) {
					XCTAssertNil(terminal, code)
					continue
				}
				let value = try XCTUnwrap(terminal, code)
				let expected = scan && ["state_busy", "schema_ahead"].contains(code) ? code : "runtime_error"
				for outer in ["runtime_error", "state_busy", "schema_ahead", "state_ownership_refused", "unrecognized"] {
					let message = String(decoding: usageRoundFailure(scan: scan), as: UTF8.self)
						.replacingOccurrences(of: "runtime_error", with: outer)
					let stderr = Data(message.utf8)
					XCTAssertEqual(value.matchesExit(1, stderr: stderr), outer == expected, "\(scan) \(code) \(outer)")
					let conflicting = message.replacingOccurrences(of: #""code":"#, with: #""code":"state_ownership_refused","code":"#)
					XCTAssertFalse(value.matchesExit(1, stderr: Data(conflicting.utf8)))
					XCTAssertFalse(value.matchesExit(0, stderr: stderr))
					XCTAssertFalse(value.matchesExit(2, stderr: stderr))
				}
				XCTAssertFalse(value.matchesExit(1, stderr: usageRoundFailure(scan: !scan)))
				XCTAssertFalse(value.matchesExit(1, stderr: Data()))
			}
		}
	}

	@MainActor func testUsageRoundMissingOrInvalidSnapshotDoesNotNegateValidScan() async throws {
		let scan = usageRoundStream(scan: true)
		let process = UsageRoundProcess([.output(.init(exitStatus: 0, stdout: scan)),
			.output(.init(exitStatus: 0, stdout: Data("{}".utf8)))])
		let host = try UsageRoundScanHost(usageRoundRunner(process))
		let legacy = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
		await legacy.requestExplicitManualRefresh()
		let bootstrap = try await usageResult(.init(exitStatus: 0, stdout: usageRoundStream(scan: false)),
			scan: false, publication: false)
		for coordinator in [legacy, bootstrap] {
			XCTAssertEqual(coordinator.usageRoundObservation?.malformed, 3)
			XCTAssertNil(coordinator.latestSnapshot)
			guard case .failed = coordinator.fullAttempt else { return XCTFail("count created a successful refresh") }
		}
	}

	@MainActor func testUsageRoundTransportLimitsAndCancellation() async throws {
		for scan in [true, false] {
			let good = usageRoundStream(scan: scan)
			let limit = scan ? EmbeddedHelperRunner.maximumStreamLineBytes : 8 * 1024 * 1024
			let oversized = Data(repeating: 32, count: limit) + good
			let stream = try await usageResult(.init(exitStatus: 0, stdout: oversized), scan: scan)
			XCTAssertNil(stream.usageRoundObservation)
			for failure in [TestHelperBehavior.cancellation, .helperError(.timedOut), .helperError(.outputLimitExceeded)] {
				let runner = try usageRoundRunner(UsageRoundProcess([failure]))
				let host: any DesktopSnapshotRefreshing = scan ? UsageRoundScanHost(runner) : DesktopHost(runner: runner)
				let coordinator = DesktopRefreshCoordinator(host: host, snapshotStore: nil)
				await coordinator.requestFullRefresh(trigger: .startup)
				XCTAssertNil(coordinator.usageRoundObservation)
			}
		}
	}

	@MainActor func testUsageRoundUntrustedStreams() async throws {
		for scan in [true, false] {
			let good = usageRoundStream(scan: scan)
			let rows = good.split(separator: 10).map { Data($0) + Data([10]) }
			let failed = usageRoundStream(scan: scan, session: "failed", partial: true)
			let error = usageRoundFailure(scan: scan)
			let invalid: [HelperProcessOutput] = [
				.init(exitStatus: 0, stdout: rows[0]), .init(exitStatus: 0, stdout: rows[0] + good),
				.init(exitStatus: 0, stdout: failed), .init(exitStatus: 1, stdout: good, stderr: error),
				.init(exitStatus: 2, stdout: failed, stderr: error),
				.init(exitStatus: 1, stdout: failed + rows[1], stderr: error),
				.init(exitStatus: 1, stdout: failed + failed, stderr: error),
				.init(exitStatus: 1, stdout: failed, stderr: error, stdoutTruncated: true),
				.init(exitStatus: 1, stdout: failed, stderr: error, stderrTruncated: true),
				.init(exitStatus: 1, stdout: failed, stderr: Data(#"{"error":{"code":"state_ownership_refused"}}"#.utf8)),
				.init(exitStatus: 1, stdout: usageRoundStream(scan: scan, session: "failed", partial: true, failure: "cancelled"), stderr: error),
				.init(exitStatus: 1, stdout: usageRoundStream(scan: scan, session: "failed", partial: true, failure: "deadline_exceeded"), stderr: error),
				.init(exitStatus: 1, stdout: usageRoundStream(scan: scan, session: "failed", partial: true, failure: "state_ownership_refused"), stderr: error),
				.init(exitStatus: 0, stdout: usageRoundStream(scan: scan, usage: "pending")),
				.init(exitStatus: 0, stdout: usageRoundStream(scan: scan, partial: true, round: "")),
			]
			for (i, output) in invalid.enumerated() {
				let result = try await usageResult(output, scan: scan, publication: false)
				XCTAssertNil(result.usageRoundObservation, "scan=\(scan) case=\(i)")
			}
			let text = String(decoding: good, as: UTF8.self)
			for (from, to) in [("schema_version", "other_version"), (scan ? "scan" : "desktop.bootstrap", "watch"),
				(scan ? "both" : "round_id", scan ? "session" : "missing_id")] {
				let changed = Data(text.replacingOccurrences(of: from, with: to).utf8)
				let result = try await usageResult(.init(exitStatus: 0, stdout: changed), scan: scan)
				XCTAssertNil(result.usageRoundObservation)
			}
		}
	}
}

/// Answers `desktop quota-snapshot` from the producer's fixture.
private actor QuotaSnapshotProcess: EmbeddedHelperProcess {
	enum Reply { case echo, otherRequest, noRequest, futureWire, publicShape, unknownCommand }
	private let reply: Reply
	private(set) var commands = [[String]]()

	init(_ reply: Reply = .echo) { self.reply = reply }

	func run(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration) async throws -> HelperProcessOutput {
		if arguments.contains("state-location") { return try fixtureStateLocation(root: "/tmp/isolated-home/.agentdeck") }
		commands.append(arguments)
		if reply == .unknownCommand {
			return .init(exitStatus: 2, stdout: Data(), stderr: Data(#"{"schema_version":1,"error":{"code":"invalid_input","message":"unknown command"}}"#.utf8))
		}
		let sections = try JSONSerialization.jsonObject(with: producerFixtureData("quota-presentation.json")) as! [String: [String: Any]]
		var section = sections["readings"]!
		if reply == .publicShape {
			section = section["presentation"] as! [String: Any]
			return .init(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: ["data": section]))
		}
		var presentation = section["presentation"] as! [String: Any]
		presentation["request_id"] = switch reply {
		case .otherRequest: "another-request" as Any
		case .noRequest: NSNull()
		default: arguments.last!
		}
		section["presentation"] = presentation
		return .init(exitStatus: 0, stdout: try JSONSerialization.data(withJSONObject: [
			"data": ["wire_version": reply == .futureWire ? 2 : 1, "subscription": section] as [String: Any],
		]))
	}

	func runLines(executableURL: URL, arguments: [String], environment: [String: String], timeout: Duration,
		maximumLineBytes: Int, maximumLines: Int, onLine: @escaping @Sendable (Data) -> Void) async throws -> HelperProcessLinesOutput {
		throw HelperExecutionError.malformedOutput
	}
}
