import XCTest
import WidgetKit

final class ResidentQuotaProjectionTests: XCTestCase {
	private struct Reading {
		let client: QuotaWidgetClient
		let used, at: Double
		let source: DesktopQuotaSourceV1
	}

	/// The section the menu bar shows for these readings.
	private func section(_ readings: [Reading], sequence: Int, revision: Int64) throws -> DesktopSubscriptionSnapshotV1 {
		let specimens = Dictionary(uniqueKeysWithValues: readings.map { reading in
			var specimen = QuotaClientSpecimen.signed
			specimen.sequence = sequence
			specimen.windows[0].used = reading.used
			specimen.windows[0].readAt = reading.at
			return (reading.client.rawValue, specimen)
		})
		let sources = Dictionary(uniqueKeysWithValues: readings.map { ($0.client.rawValue, $0.source.rawValue) })
		return try quotaSection(specimens, revision: revision, client: { name, record in
			guard let source = sources[name], var windows = record["windows"] as? [[String: Any]] else { return }
			record["source"] = source
			for index in windows.indices { windows[index]["source"] = source }
			record["windows"] = windows
		})
	}

	func testEachPublicationReplacesEveryClientsOwnReading() async throws {
		let group = try QuotaWidgetGroup(self)
		let publisher = group.app()
		let publications: [[Reading]] = [
			[.init(client: .codex, used: 31, at: -6, source: .codexAppServer),
				.init(client: .claude, used: 42, at: -4, source: .claudeLocalCache),
				.init(client: .antigravity, used: 53, at: -2, source: .antigravityQuota)],
			// Claude differs by its source alone, Antigravity by its delivery alone.
			[.init(client: .codex, used: 32, at: -1, source: .codexAppServer),
				.init(client: .claude, used: 42, at: -4, source: .claudeUsageProse),
				.init(client: .antigravity, used: 53, at: -2, source: .antigravityQuota)],
		]
		var batches = [String: UInt64]()
		for (index, readings) in publications.enumerated() {
			let sequence = 11 + index, revision = Int64(19 + index)
			let section = try section(readings, sequence: sequence, revision: revision)
			let projected = try AppGroupDesktopSnapshotV1(
				envelope: widgetEnvelopeFixture("snapshot-complete").replacingSubscription(section), publicationTime: group.now)
			_ = await publisher.publish(projected, generation: UInt64(index + 1))
			let receipts = try group.store.quotaState().receipts
			let provider = group.provider()
			let configuration = quotaIntent(.antigravity, .claude)
			let entry = provider.entry(configuration: configuration)
			let first = try XCTUnwrap(provider.timeline(configuration: configuration, family: .systemExtraLarge).entries.first)
			XCTAssertEqual(first.quota, entry.quota)
			for reading in readings {
				let name = "\(reading.client.rawValue), publication \(index + 1)"
				let shown = try XCTUnwrap(section.clients.first { $0.client == reading.client.rawValue })
				let record = try XCTUnwrap(entry.quota?.recordsWithFigures[reading.client.rawValue], name)
				XCTAssertEqual(shown.source, reading.source, name)
				XCTAssertEqual(record.source, reading.source, name)
				XCTAssertEqual(record.windows.map(\.source), shown.windows.map(\.source), name)
				let window = try XCTUnwrap(record.windows.first)
				XCTAssertEqual(window.source, reading.source, name)
				XCTAssertEqual(window.usedPercent, reading.used, name)
				XCTAssertEqual(window.observedAt, quotaStamp(reading.at), name)
				// The batch the Widget reads was made from this very delivery.
				let receipt = try XCTUnwrap(receipts.clients[reading.client.rawValue], name)
				XCTAssertTrue(receipt.allowed, name)
				XCTAssertEqual(receipt.sequence, shown.delivery?.sequence, name)
				XCTAssertEqual(receipt.sequence, Int64(sequence), name)
				XCTAssertEqual(receipt.position.revision, revision, name)
				if let old = batches.updateValue(receipt.publicationID, forKey: reading.client.rawValue) {
					XCTAssertGreaterThan(receipt.publicationID, old, name)
				}
			}
			XCTAssertEqual(try Set(group.files().keys.filter { $0.hasPrefix(AppGroupQuotaFile.draftPrefix) }),
				Set(batches.map { AppGroupQuotaFile.draft($0.key, $0.value) }), "a replaced batch was left")
			XCTAssertEqual(group.quotaReloads, index + 1)
		}
	}
}
