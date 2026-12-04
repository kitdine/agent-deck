import Foundation
import WidgetKit

public struct WidgetTimelineReloader: Sendable {
	private let reloadKinds: @Sendable (Set<AppGroupWidgetKind>) -> Void

	public init(reloadKinds: @escaping @Sendable (Set<AppGroupWidgetKind>) -> Void) {
		self.reloadKinds = reloadKinds
	}

	public func reload(kinds: Set<AppGroupWidgetKind>) {
		reloadKinds(kinds)
	}

	public static let live = WidgetTimelineReloader { kinds in
		for kind in kinds {
			WidgetCenter.shared.reloadTimelines(ofKind: kind.widgetKitKindIdentifier)
		}
	}
}

public enum WidgetSnapshotPublisherIssue: Equatable, Sendable {
	case unsafeOutput
	case oversizedOutput
	case storageUnavailable
}

public enum WidgetSnapshotPublicationResult: Equatable, Sendable {
	case published(affectedKinds: Set<AppGroupWidgetKind>)
	case superseded
	case failedBeforeCommit(retainedVerifiedGeneration: UInt64?, issue: WidgetSnapshotPublisherIssue)
	case indeterminateAfterCommit(attemptedGeneration: UInt64, issue: WidgetSnapshotPublisherIssue)
}

public actor WidgetSnapshotPublisher {
	public private(set) var highestAcceptedGeneration: UInt64 = 0
	public private(set) var lastVerifiedGeneration: UInt64?

	private let store: AppGroupSnapshotStore
	private let reloader: WidgetTimelineReloader
	private let beforeCommit: @Sendable () async throws -> Void
	private let now: @Sendable () -> Date
	private var baseline: AppGroupSnapshotExisting?
	/// What the last quota reload handed the Widget timeline: until when each
	/// client's sign-in shows, and when that was. Nothing is known at launch.
	private var deliveredSignIns: (deadlines: [String: Date], at: Date)?

	public init(
		store: AppGroupSnapshotStore,
		reloader: WidgetTimelineReloader? = nil,
		now: @escaping @Sendable () -> Date = Date.init,
		beforeCommit: @escaping @Sendable () async throws -> Void = {}
	) {
		self.store = store
		self.reloader = reloader ?? (store.usesSystemContainer ? .live : WidgetTimelineReloader { _ in })
		self.beforeCommit = beforeCommit
		self.now = now
	}

	public func publish(
		_ snapshot: AppGroupDesktopSnapshotV1,
		generation: UInt64
	) async -> WidgetSnapshotPublicationResult {
		guard generation > highestAcceptedGeneration else { return .superseded }
		highestAcceptedGeneration = generation

		let existing = baseline ?? store.readExisting()
		baseline = existing
		let preparationTime = now()
		let staged = snapshot.forPublication(at: preparationTime)
		var prepared: AppGroupSnapshotPreparedWrite
		do {
			prepared = try store.prepareWrite(staged, publicationTime: preparationTime)
		} catch {
			return .failedBeforeCommit(
				retainedVerifiedGeneration: lastVerifiedGeneration,
				issue: issue(for: error)
			)
		}

		do {
			try await beforeCommit()
		} catch {
			store.discard(prepared)
			guard generation == highestAcceptedGeneration else { return .superseded }
			return .failedBeforeCommit(
				retainedVerifiedGeneration: lastVerifiedGeneration,
				issue: .storageUnavailable
			)
		}
		guard generation == highestAcceptedGeneration else {
			store.discard(prepared)
			return .superseded
		}

		// Recheck after the suspension, using the same projection for the bytes,
		// the semantic diff and the last verified snapshot.
		let publicationTime = now()
		let published = staged.forPublication(at: publicationTime)
		var affectedKinds: Set<AppGroupWidgetKind>
		let shownSignIns: [String: Date]
		do {
			if published != staged {
				store.discard(prepared)
				prepared = try store.prepareWrite(published, publicationTime: publicationTime)
			}
			let next = try WidgetSemanticProjection(snapshot: published)
			switch existing {
			case let .known(previous):
				affectedKinds = next.affectedKinds(comparedTo: try WidgetSemanticProjection(snapshot: previous), at: publicationTime)
			case .unknown:
				affectedKinds = Set(AppGroupWidgetKind.allCases)
			}
			shownSignIns = next.shownSignInDeadlines.filter { $0.value > publicationTime }
			if needsSignInDelivery(shownSignIns, at: publicationTime) { affectedKinds.insert(.quota) }
		} catch {
			store.discard(prepared)
			return .failedBeforeCommit(retainedVerifiedGeneration: lastVerifiedGeneration, issue: issue(for: error))
		}

		do {
			try store.commit(prepared)
		} catch AppGroupSnapshotCommitError.failedBeforeCommit {
			store.discard(prepared)
			return .failedBeforeCommit(
				retainedVerifiedGeneration: lastVerifiedGeneration,
				issue: .storageUnavailable
			)
		} catch AppGroupSnapshotCommitError.indeterminateAfterCommit {
			baseline = .unknown(.unreadable)
			return .indeterminateAfterCommit(attemptedGeneration: generation, issue: .storageUnavailable)
		} catch {
			store.discard(prepared)
			return .failedBeforeCommit(
				retainedVerifiedGeneration: lastVerifiedGeneration,
				issue: .storageUnavailable
			)
		}

		lastVerifiedGeneration = generation
		baseline = .known(published)
		if affectedKinds.contains(.quota) { deliveredSignIns = (shownSignIns, publicationTime) }
		if !affectedKinds.isEmpty {
			reloader.reload(kinds: affectedKinds)
		}
		return .published(affectedKinds: affectedKinds)
	}

	/// A delivered timeline hides the sign-in at the deadline it was built with,
	/// so a renewal has to reach it shortly before: 90 s, three beats of the local
	/// read. A deadline too short for that waits for its last third, so that one
	/// delivery never causes the next beat's.
	private func needsSignInDelivery(_ shown: [String: Date], at time: Date) -> Bool {
		shown.contains { client, deadline in
			guard deadline > time else { return false }
			guard let delivered = deliveredSignIns, let old = delivered.deadlines[client] else { return true }
			let margin = min(90, old.timeIntervalSince(delivered.at) / 3)
			return deadline > old && old.timeIntervalSince(time) <= max(0, margin)
		}
	}

	/// The last accepted, complete session-scope batch in the snapshot this
	/// publisher last verified (or, before its first publication, in the App
	/// Group file). A set without items carries no numbers to keep.
	public func retainedSessionScopeSummary() -> AppGroupSessionScopeSummarySetV1? {
		let existing = baseline ?? store.readExisting()
		baseline = existing
		guard case let .known(snapshot) = existing, let set = snapshot.sessionScopeSummary, !set.items.isEmpty else {
			return nil
		}
		return set
	}

	/// The summary set exactly as last verified, including an unavailable one,
	/// for a publication that changes nothing about sessions.
	public func lastSessionScopeSummary() -> AppGroupSessionScopeSummarySetV1? {
		let existing = baseline ?? store.readExisting()
		baseline = existing
		guard case let .known(snapshot) = existing else { return nil }
		return snapshot.sessionScopeSummary
	}

	private func issue(for error: Error) -> WidgetSnapshotPublisherIssue {
		switch error {
		case AppGroupSnapshotStoreError.oversizedSnapshot:
			.oversizedOutput
		case AppGroupSnapshotStoreError.insecureDirectory, AppGroupSnapshotStoreError.insecureFile:
			.unsafeOutput
		default:
			.storageUnavailable
		}
	}
}
