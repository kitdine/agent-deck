import AgentDeckShared
import Foundation
import Observation

/// The subscription-quota settings group's three-choice alert threshold
/// control (ux/settings-quota.md: "Three choices — 75 %, 90 %, both").
/// Modeled as a case set rather than a raw `[Double]` so the segmented
/// control below binds to exactly the three combinations `ParseAlertThresholds`
/// accepts, with no state the CLI would reject.
enum QuotaAlertThresholdChoice: CaseIterable, Identifiable, Sendable {
	case seventyFive
	case ninety
	case both

	var id: Self { self }

	var values: [Double] {
		switch self {
		case .seventyFive: [75]
		case .ninety: [90]
		case .both: [75, 90]
		}
	}

	/// `.both` is the fallback for a stored value this UI's own three choices
	/// cannot represent, which is unreachable through this app (the CLI's own
	/// parser accepts only these three combinations) but keeps a value read
	/// from core state total rather than partial.
	init(values: [Double]) {
		let sorted = Set(values)
		if sorted == [75] {
			self = .seventyFive
		} else if sorted == [90] {
			self = .ninety
		} else {
			self = .both
		}
	}
}

/// Keeps the scheduler's local preferences in step with confirmed helper settings.
@MainActor
@Observable
final class QuotaSettingsController {
	static let captureClients = ["claude", "antigravity"]

	private struct RowFeedback {
		let key: String
		let severity: NoticeSeverity

		var localized: SettingsRowStatus { SettingsRowStatus(text: t(key), severity: severity) }
	}

	private let preferences: DesktopPreferences
	private let transport: any QuotaSettingsTransport
	private let notifications: any NotificationPermissionChecking
	private let refreshQuotaSnapshot: (() async -> Void)?

	private(set) var settings: DesktopQuotaSettingsValuesV1?
	private(set) var statuslinePreviews: [String: DesktopQuotaStatusLinePreviewV1] = [:]
	private var hasPerClientPreviews = false
	private(set) var settingsBusy = false
	private(set) var busyCaptureClients: Set<String> = []
	private var settingsFeedback: RowFeedback?
	private var statuslineFeedback: [String: RowFeedback] = [:]
	private(set) var notificationsDenied = false
	var settingsRow: SettingsRowStatus? { settingsFeedback?.localized }
	var statuslineRows: [String: SettingsRowStatus] { statuslineFeedback.mapValues(\.localized) }
	var statuslineRow: SettingsRowStatus? { statuslineFeedback["claude"]?.localized }

	@ObservationIgnored private var desiredSettings: DesktopQuotaSettingsDesiredV1?
	@ObservationIgnored private var pendingSettings: DesktopQuotaSettingsDesiredV1?
	@ObservationIgnored private var pendingSnapshotRefresh = false
	@ObservationIgnored private var pendingStatusline: [String: Bool] = [:]
	@ObservationIgnored private var writeGeneration = 0
	@ObservationIgnored private var isApplyingWrite = false

	init(
		preferences: DesktopPreferences,
		transport: any QuotaSettingsTransport,
		notifications: any NotificationPermissionChecking,
		refreshQuotaSnapshot: (() async -> Void)? = nil
	) {
		self.preferences = preferences
		self.transport = transport
		self.notifications = notifications
		self.refreshQuotaSnapshot = refreshQuotaSnapshot
	}

	var alertsRow: SettingsRowStatus? {
		guard notificationsDenied, settings?.alerts == true else { return nil }
		return SettingsRowStatus(text: t(DesktopCopy.settingsQuotaAlertsNotificationsDenied), severity: .warning)
	}

	var resetNoticeControlEnabled: Bool {
		settings?.reading == true && settings?.alerts == true
	}

	func clientEnabled(_ client: String) -> Bool {
		settings?.clients.contains(client) == true
	}

	var statuslineControlEnabled: Bool { statuslineControlEnabled(for: "claude") }

	func statuslineConsent(for client: String) -> Bool {
		statuslinePreviews[client]?.consent ?? (client == "claude" && settings?.statusline == true)
	}

	func statuslineControlEnabled(for client: String) -> Bool {
		guard !settingsBusy, !busyCaptureClients.contains(client) else { return false }
		let selectedForReading = settings?.reading == true && clientEnabled(client)
		guard let preview = statuslinePreviews[client] else {
			return !hasPerClientPreviews && client == "claude" && selectedForReading
		}
		if preview.consent { return preview.owner == .thisInstallation && preview.canRestore }
		return selectedForReading && preview.routeReason == nil && preview.owner == .none
	}

	var readingControlsEnabled: Bool {
		settings != nil && !settingsBusy && busyCaptureClients.isEmpty
	}

	func load() async {
		let generation = writeGeneration
		guard case let .decoded(result) = await transport.loadQuotaSettings(), generation == writeGeneration else { return }
		adopt(result)
		await refreshNotificationPermission()
	}

	func refreshNotificationPermission() async {
		guard settings?.alerts == true else {
			notificationsDenied = false
			return
		}
		notificationsDenied = await !notifications.authorizationGranted()
	}

	func setReading(_ on: Bool) async {
		var desired = currentDesired()
		desired.reading = on
		pendingSnapshotRefresh = true
		await applySettings(desired)
	}

	func setClient(_ client: String, enabled: Bool) async {
		guard DesktopSubscriptionClientV1.supportedClients.contains(client) else { return }
		var desired = currentDesired()
		var selected = Set(desired.clients)
		if enabled {
			selected.insert(client)
		} else {
			guard selected.count > 1 else { return }
			selected.remove(client)
		}
		desired.clients = DesktopSubscriptionClientV1.supportedClients.filter(selected.contains)
		pendingSnapshotRefresh = true
		await applySettings(desired)
	}

	func setInterval(_ interval: QuotaProbeInterval) async {
		var desired = currentDesired()
		desired.interval = DesktopQuotaIntervalV1(interval)
		await applySettings(desired)
	}

	func setAlerts(_ on: Bool) async {
		var desired = currentDesired()
		desired.alerts = on
		await applySettings(desired)
		if !isApplyingWrite, settingsFeedback == nil, settings?.alerts == true {
			notificationsDenied = await !notifications.requestAuthorization()
		} else {
			notificationsDenied = false
		}
	}

	func setThresholds(_ choice: QuotaAlertThresholdChoice) async {
		var desired = currentDesired()
		desired.thresholds = choice.values
		await applySettings(desired)
	}

	func setResetNotice(_ on: Bool) async {
		var desired = currentDesired()
		desired.resetNotice = on
		await applySettings(desired)
	}

	func setStatuslineConsent(_ on: Bool, client: String = "claude") async {
		guard Self.captureClients.contains(client) else { return }
		writeGeneration += 1
		busyCaptureClients.insert(client)
		pendingStatusline[client] = on
		await drainPendingWrites()
	}

	private func currentDesired() -> DesktopQuotaSettingsDesiredV1 {
		if let desiredSettings { return desiredSettings }
		return DesktopQuotaSettingsDesiredV1(
			reading: settings?.reading ?? preferences.quotaProbeEnabled,
			clients: settings?.clients ?? ["codex", "claude"],
			interval: settings?.interval ?? DesktopQuotaIntervalV1(preferences.quotaProbeInterval),
			alerts: settings?.alerts ?? false,
			thresholds: settings?.thresholds ?? [75, 90],
			resetNotice: settings?.resetNotice ?? true
		)
	}

	private func applySettings(_ desired: DesktopQuotaSettingsDesiredV1) async {
		writeGeneration += 1
		desiredSettings = desired
		pendingSettings = desired
		settingsBusy = true
		await drainPendingWrites()
	}

	/// The helper serializes all quota writes. Keep one local drain so parent
	/// changes and per-client writes also observe each other's confirmed result.
	private func drainPendingWrites() async {
		guard !isApplyingWrite else { return }
		isApplyingWrite = true
		var refresh = false
		while pendingSettings != nil || !pendingStatusline.isEmpty {
			if let request = pendingSettings {
				pendingSettings = nil
				if await writeSettings(request) { refresh = true }
				settingsBusy = pendingSettings != nil
			} else if let client = Self.captureClients.first(where: { pendingStatusline[$0] != nil }),
				let enabled = pendingStatusline.removeValue(forKey: client) {
				await writeStatusline(client: client, enabled: enabled)
				if pendingStatusline[client] == nil { busyCaptureClients.remove(client) }
			}
		}
		isApplyingWrite = false
		// A saved setting can request a refresh that joins a long scan. The
		// remaining controls only need to wait for the settings writes.
		if refresh { await refreshQuotaSnapshot?() }
	}

	private func writeSettings(_ request: DesktopQuotaSettingsDesiredV1) async -> Bool {
		guard case let .decoded(result) = await transport.applyQuotaSettings(request) else {
			settingsFeedback = RowFeedback(key: DesktopCopy.settingsQuotaWriteFailed, severity: .error)
			if pendingSettings == nil { pendingSnapshotRefresh = false }
			return false
		}
		if let restores = result.statuslineRestores {
			for restore in restores {
				if let client = restore.client, Self.captureClients.contains(client) {
					updateStatuslineFeedback(restore, for: client, enabling: false)
				}
			}
		} else if let restore = result.statuslineRestore {
			updateStatuslineFeedback(restore, for: "claude", enabling: false)
		}

		let confirmed = result.settings.reading == request.reading && result.settings.clients == request.clients
		settingsFeedback = confirmed ? nil : RowFeedback(key: DesktopCopy.settingsQuotaWriteFailed, severity: .error)
		adopt(result, keepDesired: pendingSettings != nil)
		if pendingSettings == nil, pendingSnapshotRefresh {
			pendingSnapshotRefresh = false
			return confirmed
		}
		return false
	}

	private func writeStatusline(client: String, enabled: Bool) async {
		let legacyClaude = client == "claude" && !hasPerClientPreviews
		let outcome = legacyClaude
			? await transport.setQuotaStatusLine(enabled: enabled)
			: await transport.setQuotaStatusLine(client: client, enabled: enabled)
		guard case let .decoded(result) = outcome,
			result.result.client == client || (result.result.client == nil && legacyClaude) else {
			statuslineFeedback[client] = RowFeedback(key: DesktopCopy.settingsQuotaWriteFailed, severity: .error)
			return
		}
		updateStatuslineFeedback(result.result, for: client, enabling: enabled)
		guard result.result.outcome != .failed, result.result.outcome != .unknown else { return }
		if legacyClaude {
			// The legacy command returns its committed Claude consent directly.
			adoptLegacyConsent(result.consent)
			return
		}
		guard case let .decoded(readback) = await transport.loadQuotaSettings(),
			let preview = readback.statuslineClients?.first(where: { $0.client == client }),
			preview.consent == result.consent else {
			statuslineFeedback[client] = RowFeedback(key: DesktopCopy.settingsQuotaStatuslineUnconfirmed, severity: .error)
			return
		}
		adopt(readback, keepDesired: pendingSettings != nil)
		if statuslineFeedback[client] == nil && (preview.consent != enabled || (enabled && !preview.effectiveCapture)) {
			statuslineFeedback[client] = RowFeedback(key: DesktopCopy.settingsQuotaStatuslineUnconfirmed, severity: .error)
		}
	}

	private func updateStatuslineFeedback(_ result: DesktopUsageHookResultV1, for client: String, enabling: Bool) {
		let antigravity = client == "antigravity"
		let feedback: (String, NoticeSeverity)?
		switch (result.outcome, result.error) {
		case (.restoreIncomplete, _), (_, "restore_incomplete"):
			feedback = (antigravity ? DesktopCopy.settingsAntigravityRestoreIncomplete : DesktopCopy.settingsQuotaStatuslineRestoreIncomplete, .warning)
		case (_, "owner_mismatch"):
			feedback = (DesktopCopy.settingsStatuslineOwnerMismatch, .warning)
		case (_, "config_changed"):
			feedback = (DesktopCopy.settingsStatuslineConfigChanged, .warning)
		case (_, "route_unknown"), (_, "route_conflict"), (_, "non_subscription"):
			feedback = (DesktopCopy.settingsAntigravityRouteBlocked, .warning)
		case (.failed, _), (.unknown, _):
			let message = antigravity
				? (enabling ? DesktopCopy.settingsAntigravityWriteRefused : DesktopCopy.settingsAntigravityDisableRefused)
				: DesktopCopy.settingsQuotaStatuslineWriteRefused
			feedback = (message, .error)
		default: feedback = nil
		}
		statuslineFeedback[client] = feedback.map { RowFeedback(key: $0.0, severity: $0.1) }
	}

	private func adoptLegacyConsent(_ consent: Bool) {
		let base = currentDesired()
		settings = DesktopQuotaSettingsValuesV1(
			reading: settings?.reading ?? base.reading, clients: settings?.clients ?? base.clients,
			interval: settings?.interval ?? base.interval, alerts: settings?.alerts ?? base.alerts,
			thresholds: settings?.thresholds ?? base.thresholds, resetNotice: settings?.resetNotice ?? base.resetNotice,
			statusline: consent
		)
	}

	private func adopt(_ result: DesktopQuotaSettingsResultV1, keepDesired: Bool = false) {
		let values = result.settings
		hasPerClientPreviews = result.statuslineClients != nil
		statuslinePreviews = Dictionary((result.statuslineClients ?? []).filter {
			Self.captureClients.contains($0.client)
		}.map { ($0.client, $0) }, uniquingKeysWith: { prior, _ in prior })
		settings = values
		if !keepDesired { desiredSettings = nil }
		preferences.quotaProbeEnabled = values.reading
		preferences.quotaProbeInterval = QuotaProbeInterval(values.interval)
		preferences.quotaAlertsEnabled = values.alerts
	}
}

extension DesktopQuotaIntervalV1 {
	init(_ interval: QuotaProbeInterval) {
		switch interval {
		case .fiveMinutes: self = .fiveMinutes
		case .fifteenMinutes: self = .fifteenMinutes
		case .thirtyMinutes: self = .thirtyMinutes
		}
	}
}

extension QuotaProbeInterval {
	init(_ interval: DesktopQuotaIntervalV1) {
		switch interval {
		case .fiveMinutes: self = .fiveMinutes
		case .fifteenMinutes: self = .fifteenMinutes
		case .thirtyMinutes: self = .thirtyMinutes
		}
	}
}
