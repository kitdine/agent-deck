import CryptoKit
import Foundation
import WidgetKit
import os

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

	private let baseStore: AppGroupSnapshotStore
	private var activeWriter: AppGroupSnapshotStore?
	private var store: AppGroupSnapshotStore { activeWriter ?? baseStore }
	private var writerDepth = 0
	/// Closed by App exit. It is read where a write gets its permission and can
	/// be closed without waiting for this actor: a publication that is already
	/// queued here when the App begins to leave finds it closed.
	private let writingClosed = OSAllocatedUnfairLock(initialState: false)
	private var writingWaiters: [CheckedContinuation<Void, Never>] = []
	private struct WritingClosed: Error {}

	/// Reentrant calls on this actor may withdraw while a publication awaits
	/// preparation. Keep the lease until the last overlapping call returns.
	/// A publication never joins: only a write that had begun is completed.
	private func beginWriting(joining: Bool = true) throws {
		guard (joining && writerDepth > 0) || !writingClosed.withLock({ $0 }) else { throw WritingClosed() }
		if activeWriter == nil { activeWriter = try baseStore.acquiringWriter() }
		writerDepth += 1
	}

	private func endWriting() {
		writerDepth -= 1
		guard writerDepth == 0 else { return }
		activeWriter = nil
		let waiters = writingWaiters
		writingWaiters = []
		for waiter in waiters { waiter.resume() }
	}

	/// From here on no write begins, also none that is queued on this actor.
	/// One that had its permission goes on.
	nonisolated func stopWriting() { writingClosed.withLock { $0 = true } }

	/// Returns once the writes that had begun are complete and the writer
	/// lease is given back. Later publications are superseded.
	func finishWriting() async {
		stopWriting()
		guard writerDepth > 0 else { return }
		await withCheckedContinuation { writingWaiters.append($0) }
	}

	private let reloader: WidgetTimelineReloader
	private let beforeCommit: @Sendable () async throws -> Void
	private let now: @Sendable () -> Date
	private var baseline: AppGroupSnapshotExisting?
	/// What the last quota reload handed the Widget timeline: until when each
	/// client's sign-in shows, and when that was. Nothing is known at launch.
	private var deliveredSignIns: (deadlines: [String: Date], at: Date)?

	/// A withdrawal whose refusal has not reached the App Group. The time is
	/// this process's own running time and is never stored.
	private struct Undelivered {
		var order: AppGroupQuotaWithdrawalOrder
		var elapsed: TimeInterval = 0
		var checkedAt: TimeInterval?
		var signalled = AppGroupQuotaFaults.State.normal
	}

	/// How long a failing withdrawal may last before the draft is marked expired.
	static let withdrawalLimit: TimeInterval = 10 * 60
	/// Checks run every 30 s. A longer silence means the process did not run
	/// and is not counted.
	static let maximumCheckGap: TimeInterval = 90
	private let uptime: @Sendable () -> TimeInterval
	private var undelivered = [String: Undelivered]()
	private var deliveryPaused = false
	/// Counts withdrawals per client. A publication prepared before one of
	/// them no longer speaks for that client.
	private var withdrawalCounts = [String: Int]()
	/// What was learnt about clients whose old figures stand and is not in the
	/// shared file yet. A later section may say nothing of it.
	/// It holds for the record it was learnt about and for no later one.
	private var revisions = [String: (record: AppGroupQuotaClient, revision: AppGroupQuotaRevision)]()
	/// The first quota this process publishes, and the first after it resumes
	/// or recovers a failed withdrawal, reload once even when nothing changed.
	private var owesQuotaReload = true

	public init(
		store: AppGroupSnapshotStore,
		reloader: WidgetTimelineReloader? = nil,
		now: @escaping @Sendable () -> Date = Date.init,
		uptime: @escaping @Sendable () -> TimeInterval = { TimeInterval(clock_gettime_nsec_np(CLOCK_UPTIME_RAW)) / 1e9 },
		beforeCommit: @escaping @Sendable () async throws -> Void = {}
	) {
		self.baseStore = store
		self.reloader = reloader ?? (store.usesSystemContainer ? .live : WidgetTimelineReloader { _ in })
		self.beforeCommit = beforeCommit
		self.now = now
		self.uptime = uptime
	}

	public func publish(
		_ snapshot: AppGroupDesktopSnapshotV1,
		generation: UInt64
	) async -> WidgetSnapshotPublicationResult {
		guard generation > highestAcceptedGeneration else { return .superseded }
		do { try beginWriting(joining: false) }
		catch is WritingClosed { return .superseded }
		catch AppGroupSnapshotByteReadError.unreadable {
			if let facts = snapshot.subscription.origin.facts {
				withdrawQuota(requiredBy: facts)
				learnWithoutWriting(from: facts)
			}
			return .superseded
		}
		catch { return .failedBeforeCommit(retainedVerifiedGeneration: lastVerifiedGeneration, issue: issue(for: error)) }
		defer { endWriting() }
		highestAcceptedGeneration = generation

		let existing = baseline ?? store.readExisting()
		baseline = existing

		// Refuse what may no longer be shown before preparing anything else.
		let facts = snapshot.subscription.origin.facts
		let oldQuotaBefore = oldQuota()
		let quotaBefore = shownQuota(with: oldQuotaBefore) ?? Self.subscription(of: existing)
		if let facts { withdrawQuota(requiredBy: facts) }
		let withdrawalsSeen = withdrawalCounts
		let accepted = facts == nil ? nil : (try? store.quotaState().receipts) ?? AppGroupQuotaReceipts()
		// After an upgrade each client's old figures stand until it is decided.
		let oldQuotaSeen = facts.flatMap(revisedOldQuota)
		let preparationTime = now()
		let staged = snapshot.forPublication(at: preparationTime)
		var prepared: AppGroupSnapshotPreparedWrite
		do {
			prepared = try store.prepareWrite(staged, publicationTime: preparationTime, oldQuota: oldQuotaSeen)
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
				prepared = try store.prepareWrite(published, publicationTime: publicationTime, oldQuota: oldQuotaSeen)
			}
			// Delivered quota is compared below, as it is actually authorized.
			let quotaShown = facts == nil ? nil : Self.subscription(of: existing)
			let next = try WidgetSemanticProjection(snapshot: quotaShown.map(published.replacingSubscription) ?? published)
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

		var stored = published
		if let facts {
			// Written: from here on the file says it, and another writer may
			// know better since.
			revisions = [:]
			let complete = publishQuota(published.subscription, facts, withdrawalsSeen: withdrawalsSeen, accepted: accepted)
			// A client's first decision, by this section or while it was
			// prepared, ends its old figures for good. The receipts already hide
			// them; should this write fail, the next one does it.
			let oldQuotaLeft = oldQuota()
			if oldQuotaLeft != oldQuotaSeen { try? store.write(published, publicationTime: publicationTime, oldQuota: oldQuotaLeft) }
			stored = published.replacingSubscription(shownQuota(with: oldQuotaLeft) ?? .unavailable)
			if (try? WidgetSemanticProjection.quotaChanged(from: quotaBefore, to: stored.subscription)) != false { affectedKinds.insert(.quota) }
			// Equal figures are announced too when they stop being the old ones.
			let replaced = (oldQuotaBefore?.recordsWithFigures ?? [:]).keys.contains { oldQuotaLeft?.recordsWithFigures[$0] == nil }
			if replaced { affectedKinds.insert(.quota) }
			if complete, owesQuotaReload, facts.settings != nil {
				affectedKinds.insert(.quota)
				owesQuotaReload = false
			}
			guard complete else {
				// The other domains are committed; the quota is not what was asked.
				baseline = .known(stored)
				if !affectedKinds.isEmpty { reloader.reload(kinds: affectedKinds) }
				return .indeterminateAfterCommit(attemptedGeneration: generation, issue: .storageUnavailable)
			}
		}

		lastVerifiedGeneration = generation
		baseline = .known(stored)
		if affectedKinds.contains(.quota) { deliveredSignIns = (shownSignIns, publicationTime) }
		if !affectedKinds.isEmpty {
			reloader.reload(kinds: affectedKinds)
		}
		return .published(affectedKinds: affectedKinds)
	}

	// MARK: Quota authorization

	/// Refuses, before any replacement is prepared, whatever `subscription`
	/// proves may no longer be shown. A caller that still has to collect other
	/// domains calls this first; `publish` repeats it at no cost.
	@discardableResult
	func withdrawQuota(requiredBy subscription: DesktopSubscriptionSnapshotV1) -> Bool {
		let acquired = (try? beginWriting()) != nil
		defer { if acquired { endWriting() } }
		if let facts = AppGroupQuotaOrigin(subscription).facts { withdrawQuota(requiredBy: facts) }
		return acquired && undelivered.isEmpty
	}

	/// Refuses what these clients show now, for a reason no section carries.
	/// `.unrecognized` says only that quota is unavailable.
	@discardableResult
	func withdrawQuota(_ reasons: [String: DesktopQuotaWithdrawalV1.Reason]) -> Bool {
		let acquired = (try? beginWriting()) != nil
		defer { if acquired { endWriting() } }
		if acquired { adoptSignalledWithdrawals() }
		let receipts = try? store.quotaState().receipts
		let orders = reasons.map { client, reason in
			(client, AppGroupQuotaWithdrawalOrder(reason: reason, permanent: reason == .signedOut || reason == .identityKeyReset,
				expected: receipts?.clients[client]))
		}
		withdraw(Dictionary(uniqueKeysWithValues: orders), settings: nil)
		return acquired && undelivered.isEmpty
	}

	/// The clients whose withdrawal has not been delivered. While there are
	/// any, call `retryQuotaWithdrawals` on every periodic check.
	var undeliveredQuotaClients: Set<String> { Set(undelivered.keys) }

	/// Counts the running time since the last check and tries again.
	func retryQuotaWithdrawals() {
		guard (try? beginWriting()) != nil else { return }
		defer { endWriting() }
		adoptSignalledWithdrawals()
		guard !undelivered.isEmpty else { return }
		withdraw(undelivered.mapValues(\.order), settings: nil)
	}

	/// The Mac is about to sleep or the process to be suspended.
	func pauseQuotaDelivery() {
		countRunningTime()
		deliveryPaused = true
	}

	/// The process runs again. Withdrawals are retried at once; the next quota
	/// published reloads the Widget even when it is the same.
	func resumeQuotaDelivery() {
		deliveryPaused = false
		for client in undelivered.keys { undelivered[client]?.checkedAt = uptime() }
		owesQuotaReload = true
		retryQuotaWithdrawals()
	}

	/// What an earlier App left for the clients nothing was decided about here.
	/// A refusal that could not be written is a decision too.
	private func oldQuota() -> AppGroupSubscriptionV1? { store.oldQuota(except: Set(undelivered.keys)) }

	/// The same with what this section adds about their accounts, plans and
	/// last updates.
	private func revisedOldQuota(by facts: AppGroupQuotaFacts) -> AppGroupSubscriptionV1? {
		guard let old = oldQuota() else { return nil }
		learn(from: facts, about: old)
		return old.revised(revisions.mapValues(\.revision))
	}

	/// Another writer holds the lease. The next write keeps what this section
	/// says, unless something newer was published before it arrived.
	private func learnWithoutWriting(from facts: AppGroupQuotaFacts) {
		let position = Self.position(of: facts)
		guard let old = oldQuota(), let receipts = try? store.quotaState().receipts,
			receipts.clients.values.allSatisfy({ $0.accepts(position) }) else { return }
		learn(from: facts, about: old)
	}

	private func learn(from facts: AppGroupQuotaFacts, about old: AppGroupSubscriptionV1) {
		let time = now()
		for record in old.clients {
			var known = revisions[record.client].flatMap { $0.record.holdsSameFigures(as: record) ? $0.revision : nil } ?? .init()
			if let report = facts.reports[record.client] { known.follow(report.revision(of: record, at: time)) }
			revisions[record.client] = (record, known)
		}
	}

	/// The clients whose old figures still stand.
	private var oldFigures: [String: AppGroupQuotaClient] { oldQuota()?.recordsWithFigures ?? [:] }

	/// The quota the Widget reads: the authorized one and what is left of the old.
	private func shownQuota(with old: AppGroupSubscriptionV1?) -> AppGroupSubscriptionV1? {
		store.authorizedQuota()?.carrying(old).subscription ?? old
	}

	private func withdrawQuota(requiredBy facts: AppGroupQuotaFacts) {
		if activeWriter != nil {
			adoptSignalledWithdrawals()
			if !undelivered.isEmpty { withdraw(undelivered.mapValues(\.order), settings: nil) }
		}
		let receipts = (try? store.quotaState().receipts) ?? AppGroupQuotaReceipts()
		let position = Self.position(of: facts)
		let oldFigures = oldFigures
		var orders = [String: AppGroupQuotaWithdrawalOrder]()
		for (client, state) in facts.returns {
			guard undelivered[client] == nil else { continue }
			let entry = receipts.clients[client] ?? .init()
			guard entry.accepts(position) else { continue }
			let changed = position.changesContext(from: entry.position)
			var order = AppGroupQuotaWithdrawalOrder(reason: .contextChanged, position: position, expected: entry)
			switch state {
			case .failure:
				guard changed else { continue }
			case let .withdrawal(value):
				// A disabled or unselected peer is part of a same-value check
				// too. Its verification stamp alone must not rewrite receipts.
				if !changed, !entry.allowed, entry.reason == value.reason,
					entry.position.root == position.root, entry.position.epoch == position.epoch,
					entry.position.revision == position.revision, entry.position.boot == position.boot,
					(value.generation ?? entry.generation) == entry.generation,
					(value.sequence ?? entry.sequence) == entry.sequence,
					(value.rejectedThrough ?? -1) <= (entry.rejectedThrough ?? -1),
					!value.permanent || entry.permanent { continue }
				order = .init(reason: value.reason, position: position, generation: value.generation,
					sequence: value.sequence, rejectedThrough: value.rejectedThrough, permanent: value.permanent, expected: entry)
			case let .snapshot(generation, _, rejectedThrough):
				if let old = oldFigures[client]?.identity.value?.emailMasked.value, let new = facts.reports[client]?.current, old != new {
					// Another account is signed in than the one beside the old
					// figures. They go before anything can name the new one. The
					// sequence makes this a refusal of its own, also without
					// figures to follow.
					(order.generation, order.sequence, order.rejectedThrough) = (generation, 0, rejectedThrough)
					break
				}
				guard changed || generation >= entry.generation else { continue }
				let rejected = rejectedThrough.map { $0 > (entry.rejectedThrough ?? -1) && entry.sequence <= $0 } ?? false
				guard changed || (entry.allowed && generation > entry.generation) || rejected else { continue }
				order.generation = generation
				order.rejectedThrough = rejectedThrough
			}
			orders[client] = order
		}
		withdraw(orders, settings: Self.newSettings(facts, receipts))
	}

	/// Writes the refusals, trying a second time at once, and signals the ones
	/// that still fail through their fault slots.
	private func withdraw(_ requested: [String: AppGroupQuotaWithdrawalOrder], settings: AppGroupQuotaSettings?) {
		var orders = requested
		guard !orders.isEmpty else { return }
		guard activeWriter != nil else {
			// Lock contention is not a delivery fault. Remember the observation,
			// then validate it against the actual receipt on the next attempt.
			for (client, order) in orders where undelivered[client] == nil {
				undelivered[client] = Undelivered(order: order, checkedAt: nil)
			}
			return
		}
		countRunningTime()
		if let receipts = try? store.quotaState().receipts {
			for client in orders.keys { rebase(&orders[client]!, for: client, on: receipts.clients[client] ?? .init()) }
		}
		for client in orders.keys { withdrawalCounts[client, default: 0] += 1 }
		let shown = Set((store.authorizedQuota()?.publications ?? [:]).keys).union(oldFigures.keys)
		var failed = orders
		var outcomes = [String: AppGroupSnapshotStore.QuotaWithdrawalOutcome]()
		for _ in 0 ..< 2 where !failed.isEmpty {
			outcomes.merge(store.withdrawQuota(failed, settings: settings)) { _, next in next }
			failed = failed.filter { outcomes[$0.key] != .refused && outcomes[$0.key] != .superseded }
		}
		var reload = orders.contains { client, _ in (outcomes[client] == .refused || outcomes[client] == .unmatched) && shown.contains(client) }
		for (client, order) in orders {
			guard failed[client] != nil else {
				if undelivered.removeValue(forKey: client) != nil { owesQuotaReload = true }
				continue
			}
			var pending = undelivered[client] ?? Undelivered(order: order, checkedAt: deliveryPaused ? nil : uptime())
			pending.order = order
			if outcomes[client] != .failed {
				undelivered[client] = pending
				continue
			}
			let state: AppGroupQuotaFaults.State = pending.elapsed >= Self.withdrawalLimit ? .expired : .withdrawalFailing
			// A mark that was delivered is never taken back. One that was not
			// is owed again at the next check, against the receipts of then.
			if state.rawValue > pending.signalled.rawValue, (try? store.markQuotaFault(state, for: client, expected: order.expected)) == true {
				pending.signalled = state
				if state == .expired { reload = true }
			}
			undelivered[client] = pending
		}
		if reload { reloader.reload(kinds: [.quota]) }
	}

	/// The lease is held, so the receipts stand still. Another writer may have
	/// changed them since the order was made, above all while the lease was
	/// busy: aim it at what they show now. The store decides whether it still
	/// applies; an order for an account no longer shown keeps its old aim.
	private func rebase(_ order: inout AppGroupQuotaWithdrawalOrder, for client: String, on entry: AppGroupQuotaReceipts.Entry) {
		guard let expected = order.expected, expected != entry,
			order.position.root != nil || entry.continues(expected) else { return }
		order.expected = entry
		// A delivered mark names one publication and says nothing of this one.
		undelivered[client]?.signalled = .normal
	}

	private func countRunningTime() {
		guard !deliveryPaused else { return }
		let time = uptime()
		for client in undelivered.keys {
			if let last = undelivered[client]?.checkedAt, time >= last, time - last <= Self.maximumCheckGap {
				undelivered[client]?.elapsed += time - last
			}
			undelivered[client]?.checkedAt = time
		}
	}

	/// An earlier process may have ended with a withdrawal undelivered. Its
	/// slot says so; the time it had run is gone and counting starts at zero.
	private func adoptSignalledWithdrawals() {
		guard let (receipts, faults) = try? store.quotaState() else { return }
		for (client, order) in store.pendingWithdrawals() where undelivered[client] == nil {
			let signal = faults.slots[client]?.state ?? .normal
			undelivered[client] = Undelivered(order: order, checkedAt: deliveryPaused ? nil : uptime(), signalled: signal)
		}
		for (client, slot) in faults.slots where slot.state != .normal && undelivered[client] == nil {
			guard let entry = receipts.clients[client], entry.allowed, faults.marks(slot.state, client, entry) else { continue }
			undelivered[client] = Undelivered(order: .init(reason: .unrecognized, permanent: true, expected: entry), checkedAt: deliveryPaused ? nil : uptime(), signalled: slot.state)
		}
	}

	/// Shows the section's snapshots. Unchanged clients are left alone. False
	/// when something that should be shown or refused could not be.
	private func publishQuota(
		_ subscription: AppGroupSubscriptionV1, _ facts: AppGroupQuotaFacts, withdrawalsSeen: [String: Int], accepted: AppGroupQuotaReceipts?
	) -> Bool {
		guard let receipts = try? store.quotaState().receipts else { return false }
		let shown = store.authorizedQuota()
		let position = Self.position(of: facts)
		let oldFigures = oldFigures
		var drafts = [(client: AppGroupQuotaClient, entry: AppGroupQuotaReceipts.Entry)]()
		for client in DesktopSubscriptionClientV1.supportedClients {
			guard case let .snapshot(generation, sequence, rejectedThrough) = facts.returns[client],
				let record = subscription.clients.first(where: { $0.client == client })?.published,
				undelivered[client] == nil, withdrawalCounts[client] == withdrawalsSeen[client] else { continue }
			// Not read yet, or not successfully: no reason to end the old ones.
			if oldFigures[client] != nil, record.readableWindows.isEmpty { continue }
			var entry = receipts.clients[client] ?? .init()
			guard accepted?.clients[client] == receipts.clients[client],
				position.root != nil, position.epoch != nil, entry.accepts(position),
				!position.changesContext(from: entry.position), generation >= entry.generation else { continue }
			if generation > entry.generation {
				entry.rejectedThrough = nil
				entry.permanent = false
				entry.sequence = 0
			}
			entry.reject(through: rejectedThrough)
			guard sequence >= entry.sequence, sequence > (entry.rejectedThrough ?? -1) else { continue }
			entry.advance(to: position)
			entry.generation = generation
			entry.sequence = sequence
			entry.permanent = false
			if shown?.publications[client]?.id == entry.publicationID,
				entry.position.revision == receipts.clients[client]?.position.revision,
				entry.position.boot == receipts.clients[client]?.position.boot,
				entry.rejectedThrough == receipts.clients[client]?.rejectedThrough,
				shown?.subscription.clients.first(where: { $0.client == client }) == record { continue }
			drafts.append((record, entry))
		}
		let settings = accepted == receipts ? Self.newSettings(facts, receipts) : nil
		if drafts.isEmpty, settings == nil { return undelivered.isEmpty }
		let approved = try? store.publishQuota(drafts, settings: settings, expected: receipts)
		return approved == Set(drafts.map(\.client.client)) && undelivered.isEmpty
	}

	/// Nil when the section was not read or the receipts already say the same.
	private static func newSettings(_ facts: AppGroupQuotaFacts, _ receipts: AppGroupQuotaReceipts) -> AppGroupQuotaSettings? {
		let position = Self.position(of: facts)
		guard receipts.clients.values.allSatisfy({ $0.accepts(position) && !position.changesContext(from: $0.position) }) else { return nil }
		return facts.settings == .init(reading: receipts.reading, selectedClients: receipts.selectedClients) ? nil : facts.settings
	}

	private static func position(of facts: AppGroupQuotaFacts) -> AppGroupQuotaReceipts.Position {
		func digest(_ value: String) -> String {
			SHA256.hash(data: Data(value.utf8)).prefix(16).map { String(format: "%02x", $0) }.joined()
		}
		let tx = facts.transaction
		return .init(root: facts.root.map(digest), epoch: tx?.coreEpoch, revision: tx?.revision,
			boot: tx?.boot.map(digest), mono: tx?.mono)
	}

	private static func subscription(of existing: AppGroupSnapshotExisting) -> AppGroupSubscriptionV1? {
		if case let .known(snapshot) = existing { snapshot.subscription } else { nil }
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
