#if DEBUG && !AGENTDECK_PERF
import Darwin
import Foundation

@_spi(DesktopApp) public enum QuotaNativeFixtureOperation: String, Sendable {
	case draftWrite, draftRemove, denyWrite, denyReadBack, approvalWrite, approvalReadBack, faultWrite
}

extension AppGroupSnapshotStore {
	@_spi(DesktopApp) public static func quotaNativeFixture(
		directory: URL, operation: @escaping @Sendable (QuotaNativeFixtureOperation, String?) throws -> Void
	) -> Self {
		Self(directoryURL: directory, atomicReplace: { temporary, target in
			guard rename(temporary.path, target.path) == 0 else {
				throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
			}
		}, usesSystemContainer: true, beforeQuotaOperation: { next in
			switch next {
			case let .writeDraft(client): try operation(.draftWrite, client)
			case let .removeDraft(client): try operation(.draftRemove, client)
			case .writeReceipts(.withdrawal): try operation(.denyWrite, nil)
			case .readBackReceipts(.withdrawal): try operation(.denyReadBack, nil)
			case .writeReceipts(.approval): try operation(.approvalWrite, nil)
			case .readBackReceipts(.approval): try operation(.approvalReadBack, nil)
			case let .writeFaultSlot(client): try operation(.faultWrite, client)
			}
		})
	}
}
#endif
