import AgentDeckShared
import Foundation

// Every user-visible string in the app target resolves through this file. The
// key inventory below is what the localization test iterates: a key that is not
// listed is a key nobody proves resolves in both shipped languages.
enum DesktopCopy {
	static let schemaSignalNotice = "This AgentDeck is older than its database, so local data cannot be read"
	static let schemaSignalCause = "Database version %1$lld · this app supports %2$lld"
	static let schemaSignalRecovery = "Upgrade AgentDeck to open this database"
	static let schemaSignalSectionUnavailable = "Unavailable · AgentDeck is older than its database"
	static let schemaSignalSwitchUnavailable = "Switching is unavailable while AgentDeck is older than its database"
	static let badgedSchemaSignal = "AgentDeck — older than its database"
	static let schemaSignalHookDropped = "%1$lld Hook deliveries were dropped while this AgentDeck could not open its database"
	static let schemaSignalHookDroppedOne = "%1$lld Hook delivery was dropped while this AgentDeck could not open its database"

	// Surface and qualifier copy.
	static let loading = "Loading…"
	static let scanWaiting = "Waiting for current scan"
	static let scanChecking = "Checking source files"
	static let scanImporting = "Importing"
	static let scanStatistics = "Calculating statistics"
	static let scanFinished = "Scan finished"

	struct UsageRoundNotice: Equatable {
		let scope: String
		let result: String
		let detail: String?

		init?(malformed: Int64, hasSourceIssues: Bool) {
			guard malformed > 0 else { return nil }
			// Use the App's display language even when the regional format differs.
			let language = DesktopLocale.override ?? Bundle.main.preferredLocalizations.first
			let chinese = language?.hasPrefix("zh") == true
			let count = malformed.formatted(.number.locale(Locale(identifier: chinese ? "zh-Hans" : "en-US")))
			if chinese {
				scope = "本轮用量扫描 · 所有客户端合计"
				result = "跳过了 \(count) 条格式损坏的记录"
				detail = hasSourceIssues ? "部分来源未能读取，仅统计本轮已返回的记录。" : nil
			} else {
				scope = "This usage scan · All clients combined"
				result = malformed == 1 ? "Skipped \(count) malformed record" : "Skipped \(count) malformed records"
				detail = hasSourceIssues ? "Some sources couldn’t be read. Only reported counts are included." : nil
			}
		}
	}

	static let offline = "Cannot reach the AgentDeck helper"
	static let failing = "Data could not be read"
	static let partial = "Some data unavailable"
	static let emptyToday = "No local activity today"
	static let emptySnapshot = "No activity in this snapshot"
	static let freshnessLastUpdated = "Last updated %@"
	static let retry = "Retry"
	static let refreshNow = "Refresh now"
	static let refreshTimedOut = "Refresh timed out; showing the previous snapshot"
	static let refreshAction = "Manual Refresh"
	static let keyboardRefreshAction = "Refresh"
	static let manualRefreshHelp = "Manual Refresh. ⌘R reads Antigravity locally."
	static let refreshingAction = "Refreshing…"
	static let updatedAction = "Updated"
	static let refreshFailedAction = "Refresh failed. Retry"
	static let refreshFailedShowingPrevious = "Refresh failed · showing previous data"
	static let firstRefreshFailed = "First refresh failed · no data is available yet"
	static let firstRefreshEmpty = "No data available yet"
	static let stateBusyShowingPrevious = "AgentDeck data is in use · showing previous data"
	static let stateBusyNoData = "AgentDeck data is in use · no data is available yet"
	static let stateBusyDetail = "Another AgentDeck program is upgrading or using AgentDeck data. Try again shortly."
	static let widgetPublicationFailed = "Menu-bar data is current · Widgets may be out of date"
	static let appName = "AgentDeck"
	static let badgedOffline = "AgentDeck — offline"
	static let badgedFailing = "AgentDeck — data could not be read"
	static let qualifierList = "State: %@"

	// Filters and hero.
	static let clientFilter = "Client"
	static let periodFilter = "Period"
	static let clientAll = "All"
	static let periodToday = "Today"
	static let period7d = "7D"
	static let period30d = "30D"
	static let pricingExecutionTiers = "Execution tiers"
	static let pricingUnknownTier = "Unknown tier"
	static let sourceCoveragePartial = "Usage shows the data collected so far. No action is needed while collection continues."
	static let sourceCoverageUnknown = "Usage shows stored data because source coverage could not be confirmed. Check AgentDeck diagnostics if you expected more data."
	static let sourceUpdatePending = "Usage shows stored data while source updates are pending. No action is needed while the updates finish."

	// Panels.
	static let freshnessJustNow = "Updated just now"
	static let listLess = "Show less"
	static let hourRangeShort = "%1$lld–%2$lldh"
	static let scanFileCounts = "%1$@ / %2$@"
	static let scanComplete = "Complete"
	static let historyPreparing = "Organizing history in the background. You can keep using AgentDeck."
	static let historyPreparingCount = "Organizing history in the background · %@. You can keep using AgentDeck."
	static let scanCountUnknown = "File count is not known yet"
	static let scanInitial = "Your data will appear when the snapshot is ready"
	static let scanRefreshProgress = "Refresh progress"
	static let heroPeriod7d = "7 Days"
	static let heroPeriod30d = "30 Days"
	static let heroToken = "Token"
	static let heroCalls = "calls"
	static let heroCallOne = "call"
	static let heroSessions = "sessions"
	static let heroSessionOne = "session"
	static let heroProjects = "projects"
	static let heroProjectOne = "project"
	static let heroUnavailable = "Open AgentDeck to refresh"
	static let heroPreparing = "Preparing this date window"
	static let panelPreparing = "Data for this date window will appear when ready"
	static let moneyAbout = "About this amount"
	static let moneyPartial = "%lld calls are not in this amount"
	static let moneyPartialOne = "%lld call is not in this amount"
	static let moneyNone = "No amount is available yet"
	static let moneyModelWithoutPrice = DesktopPricingReason.unresolved.shortKey
	static let moneyPartlyUnpriced = DesktopPricingReason.component.shortKey
	static let moneyModelNotConfirmed = DesktopPricingReason.unconfirmed.shortKey
	static let moneyExperimentalModel = DesktopPricingReason.experimental.shortKey
	static let moneyModelNoPrice = "No price for this model"
	static let trendTitle = "Trend"
	static let trendCalls = "%lld calls"
	static let trendCallOne = "%lld call"
	static let chipAveragePerDay = "Avg / day"
	static let chipPeak = "Peak"
	static let chipCacheHit = "Cache hit"
	static let listHintTokens = "Tokens %1$@ · %2$@"
	static let listHintAmount = "Amount %@"
	static let listHintAmountShare = "Amount %1$@ · %2$@"
	static let listHintCalls = "%@ calls in this row"
	static let listHintCallOne = "%@ call in this row"
	static let listHintCacheWrite = "Includes 1 h %@"
	static let modelUnknown = "Unknown model"
	static let breakdownUnavailable = "Unavailable for this period"
	static let attributionEmpty = "Nothing to break down yet"
	static let qualityByModel = "By model"
	static let providerUnknown = "Unknown provider"
	static let tierStandard = "Standard"
	static let tierFast = "Fast"
	static let tierUltrafast = "Ultrafast"
	static let tierBatch = "Batch"
	static let tierFlex = "Flex"
	static let rhythmWindow = "Last 30 days"
	static let rhythmScope = "Always the last 30 days of all clients; the filters above do not apply"
	static let rhythmActive = "Active"
	static let rhythmBusiest = "Busiest"
	static let rhythmQuietest = "Quietest"
	static let rhythmPeakWindow = "Peak hour"
	static let rhythmActiveHint = "Usage on %lld of the last 30 days"
	static let rhythmMostTokens = "Most tokens on %@"
	static let rhythmLeastTokens = "Fewest tokens on %@"
	static let rhythmLow = "Low"
	static let rhythmHigh = "High"
	static let rhythmStreak = "Longest streak"
	static let rhythmLateNight = "Late night"
	static let rhythmWeekend = "Weekend"
	static let rhythmDays = "%lld days"
	static let rhythmDayOne = "%lld day"
	static let calendarTitle = "Last 90 days"
	static let healthFailedOne = "%@ needs attention"
	static let healthFailedMany = "%1$@ and %3$lld more need attention"
	static let healthAttention = "items to review"
	static let openCodeReconciliationPending = "opencode.reconciliation.note_pending"
	static let openCodeReconciliationUnavailable = "opencode.reconciliation.note_unavailable"
	static let openCodeReconciliationUnavailableLimit = "opencode.reconciliation.note_unavailable_limit"
	static let openCodeReconciliationMixed = "opencode.reconciliation.note_mixed"
	static let openCodeReconciliationMixedLimit = "opencode.reconciliation.note_mixed_limit"

	static func openCodeReconciliationNote(_ reconciliation: DesktopUsageReconciliationV1) -> String? {
		let unavailable = reconciliation.unavailableCount ?? 0
		let pending = reconciliation.pendingCount ?? 0
		let exceedsBudget = reconciliation.reason == "session_view_limit"
		if unavailable > 0, pending > 0 {
			let key = exceedsBudget ? openCodeReconciliationMixedLimit : openCodeReconciliationMixed
			return t(key, unavailable, pending)
		}
		if unavailable > 0 {
			let key = exceedsBudget ? openCodeReconciliationUnavailableLimit : openCodeReconciliationUnavailable
			return t(key, unavailable)
		}
		if pending > 0 {
			return t(openCodeReconciliationPending, pending)
		}
		return nil
	}
	static let notCapturedYet = "Not captured yet"
	static let sessionsCount = "Sessions counted"
	static let sessionsRecent = "Recent"
	static let sessionsDuration = "Duration"
	static let sessionsMoreProjects = "%lld more projects"
	static let sessionsMoreProjectOne = "%lld more project"
	static let sessionsProjectCountOne = "%lld session"
	static let sessionScopeAbout = "About session scope"
	static let sessionScopeNote = "Filters sessions and work signals only. Usage and cost always include every session."
	static let sessionScopeProjectsNote = "Projects are distinct within this scope"
	static let sessionScopeUnknownIncluded = "%lld sessions with unconfirmed origin stay in Work"
	static let sessionScopeUnknownIncludedOne = "%lld session with unconfirmed origin stays in Work"
	static let sessionScopePartial = "Some origin metadata is missing; those sessions stay in Work"
	static let sessionScopeOverride = "Includes manually classified sessions"
	static let sessionScopeSourceUnavailable = "Origin metadata unavailable; unconfirmed sessions stay in Work"
	static let sessionScopeInputMismatch = "Origin does not match this generation; nothing is hidden by it"
	static let sessionScopeStale = "Previous session data"
	static let sessionScopeLoading = "Loading %@…"
	static let sessionScopeFailed = "%1$@ could not load; still showing %2$@"
	static let sessionScopeUnavailable = "Session data unavailable"
	static let sessionScopeLegacy = "Update AgentDeck to show sessions by scope"
	static let sessionScopeDefaultUnknown = "Open Settings (⌘,) to read the default session scope"
	static let sessionScopeMissingDuration = "%lld sessions have no recorded duration and are not counted"
	static let sessionScopeMissingDurationOne = "%lld session has no recorded duration and is not counted"
	static let sessionScopeEmptyWork = "No work sessions"
	static let sessionScopeEmptyAuxiliary = "No auxiliary sessions"
	static let sessionScopeEmptyAll = "No sessions"
	static let sessionOriginEffective = "Category"
	static let sessionOriginAutomatic = "Automatic category"
	static let sessionOriginLine = "%1$@: %2$@"
	static let sessionOriginCorrected = "Corrected"
	static let sessionOriginWrong = "Wrong category?"
	static let sessionOriginCopyCommand = "Copy correction command"
	static let sessionCopyFailed = "Copy failed"
	static let sessionCopyID = "Copy session ID"
	static let sessionID = "Session ID"
	static let sessionLastActivity = "Last activity"
	static let quotaCreditFullReset = "Full reset"
	static let healthNoticeLegacy = "A legacy state lock needs confirmation"
	static let healthNoticeLegacyScan = "A legacy scan lock needs confirmation"
	static let healthNoticeOwnerUnknown = "State-lock ownership is unknown"
	static let healthNoticeOwnerUnknownScan = "Scan-lock ownership is unknown"
	static let panelUsage = "Usage"
	static let panelBreakdown = "Breakdown"
	static let panelAttribution = "Attribution"
	static let panelSessions = "Sessions"
	static let panelUnavailableMark = "%@ · data unavailable"
	static let sectionUnavailable = "Section could not be read this refresh"

	static let modelsTitle = "Models"
	static let modelsEmpty = "No models in this period"
	static let tokenMixTitle = "Token mix"
	static let tokenInput = "Input"
	static let tokenOutput = "Output"
	static let tokenCacheRead = "Cache read"
	static let tokenCacheWrite = "Cache write"
	static let perClientTitle = "Client subtotals"

	static let qualityTitle = "Attribution quality"
	static let qualityDeterminable = "Determinable"
	static let qualityInferred = "Inferred"
	static let qualityUnattributed = "Unattributed"
	static let qualityByProvider = "By provider"
	static let pricingTitle = "Pricing coverage"

	static let sessionsAverage = "Avg length"
	static let sessionsTotalTime = "Total time"
	static let sessionsMedian = "Median length"
	static let sessionsProjects = "Projects"
	static let sessionsProjectRows = "By project"
	static let sessionsEmpty = "No sessions in this period"
	static let sessionsProjectUnnamed = "No project"
	/// Labels the helper gives projects that are not a directory.
	static let sessionProjectLabels = [
		originCodexName, "Claude background", "Temporary folders", "Home folder", "Codex chats", "Claude chats",
	]
	static let chatProjects: Set = ["Codex chats", "Claude chats"]
	static func projectLabel(_ label: String?) -> String {
		guard let label else { return t(sessionsProjectUnnamed) }
		return sessionProjectLabels.contains(label) ? t(label) : label
	}
	static let sessionsProjectCount = "%lld sessions"
	static let sessionsActivity = "Activity"
	static let sessionsWorkflow = "Workflow"
	static let sessionsTooling = "Tooling"
	static let sessionsPendingHint = "These fields are not in the snapshot yet"
	static let sessionsActivityCoding = "Coding"
	static let sessionsActivityDebugging = "Debugging"
	static let sessionsActivityConversation = "Conversation"
	static let sessionsActivityDelegation = "Delegation"
	static let sessionsFirstEdit = "First edit"
	static let sessionsFilesTouched = "Files touched"
	static let sessionsRetries = "Rework"
	static let sessionsRetriesNote = "edit, verify, edit again"
	static let sessionsEditsPerSession = "Edits per session"
	static let sessionsMetricMedian = "median"
	static let sessionsTopFile = "Most touched"
	static let sessionsToolCalls = "Tool calls"
	static let sessionsToolCall = "Tool call"
	static let sessionsTopMCPServer = "Top MCP server"
	static let sessionsToolBash = "Bash"
	static let sessionsToolRead = "Read"
	static let sessionsToolEdit = "Edit"
	static let sessionsToolMCP = "MCP"
	static let sessionsToolOther = "Other"
	static let sessionsSubFeature = "Feature"
	static let sessionsSubRefactoring = "Refactoring"
	static let sessionsSubTesting = "Testing"
	static let sessionsSubMaintenance = "Maintenance"
	static let sessionsSubInvestigation = "Investigation"
	static let sessionsSubRepair = "Repair"
	static let sessionsSubExploration = "Exploration"
	static let sessionsSubBrainstorming = "Brainstorming"
	static let sessionsSubPlanning = "Planning"
	static let sessionsSubagent = "Subagent"
	static let sessionsSubWorkflow = "Skill / workflow"

	// Session scope (auxiliary-session-classification final menu-bar surface).
	static let sessionScopeTitle = "Session scope"
	static let sessionScopeWork = "Work"
	static let sessionScopeAuxiliary = "Auxiliary"
	static let sessionClassUnknown = "Unknown"
	// Aliases of keys already in the inventory: one catalog key, one entry.
	static let sessionOriginUnavailable = quotaUnavailable
	static let sessionScopeAnnouncement = "%1$@ · %2$lld sessions"
	static let sessionScopeAnnouncementOne = "%1$@ · %2$lld session"
	static let sessionOriginBack = "Back to sessions"
	static let sessionOriginReason = "Reason"
	static let sessionOriginRuleVersion = "Rule version"
	static let sessionOriginOverride = "Override"
	static let sessionOriginOverrideRevision = "Override revision"
	static let sessionOriginOverrideUnmatched = "Not applied · binding unmatched · %@"
	static let sessionReasonDefaultWork = "Work by default"
	static let originTUIInference = "Inferred from TUI telemetry without JSONL; a main conversation may also match."
	static let originExecDefault = "Exec conversations default to Work, including background Memories activity."
	static let sessionReasonMaintenance = "Recognized background maintenance origin"
	static let sessionReasonMetadataMissing = "Waiting for automatic classification"
	static let sessionReasonTaskChild = "Task purpose unconfirmed; retained in Work"
	static let sessionReasonConflicting = "Conflicting origin evidence; retained in Work"
	static let sessionReasonSourceUnavailable = "Enhancement unavailable; sessions remain in Work"
	static let sessionReasonRuleUnsupported = "Origin marker not covered by the current rule version"
	static let sessionReasonInputMismatch = "Origin evidence does not match source generation"
	static let sessionReasonUnknown = "Reason cannot be shown"

	// Rhythm block.
	static let rhythmTitle = "Rhythm"
	static let rhythmHourOfWeek = "Hour of week"
	static let rhythmActiveValue = "%1$lld / %2$lld"
	static let rhythmCell = "%1$@ %2$@"

	// Notice strip and health detail.
	static let healthNotice = "%lld checks not passing"
	static let healthPassed = "%lld checks passed"
	static let healthPassedOne = "%lld check passed"
	static let healthTitle = "Health"
	static let healthBack = "Back"
	static let healthSource = "These checks come from agentdeck doctor; run it in a terminal for the recovery steps."
	static let healthStatusOK = "OK"
	static let healthStatusWarning = "Warning"
	static let healthStatusFailed = "Failed"
	static let healthCopyRecovery = "Copy recovery command"
	static let healthCopied = "Copied"
	static let healthCopySync = "Copy sync command"
	static let healthCopyDiagnostic = "Copy diagnostic command"
	static let healthCopySafety = "Copy safety steps"
	static let healthStateLock = "State lock"
	static let healthScanLock = "Scan lock"
	static let healthExtensions = "Extension inventory"
	static let healthUnknownCheck = "Other health check"
	static let healthAffectedCount = "Affected: %1$lld"
	static let healthCheckNameKeys: [String: String] = [
		"installation": "Installation",
		"managed_command_owner": "Hook command owner",
		"antigravity_capture": "Antigravity quota capture",
		"claude_quota_delivery": "Claude quota updates",
		"antigravity_quota_delivery": "Antigravity quota updates",
		"state": "State",
		"state_permissions": "State file permissions",
		"state_lock": healthStateLock,
		"scan_lock": healthScanLock,
		"hook_deliveries": "Hook deliveries",
		"database": "Core database",
		"schema": "Database schema",
		"database_integrity": "Database integrity",
		"pending_operations": "Pending operations",
		"provider_operation_state": "Provider operation state",
		"provider_configuration": "Provider configuration",
		"provider_credentials": "Provider credentials",
		"provider_credential_key": "Provider credential key",
		"provider_credential_authentication": "Provider credential decryption",
		"project_attribution_gate": "Project attribution gate",
		"sessions": "Session index",
		"source": "Unreadable session files",
		"session_sources": "Session sources",
		"extensions": healthExtensions,
		"usage": "Usage index",
		"usage_sources": "Usage sources",
		"prices": "Price catalog",
		"price_freshness": "Price catalog age",
		"price_provenance": "Price provenance",
		"unpriced_models": "Unpriced models",
		"model_not_recorded": "Usage without a model name",
		"telemetry": "Some usage is not recorded",
		"launchservices": "App registration",
	]
	static let healthNoticeStale = "Extension inventory is out of date"
	static let priceHealthConfirmed = "The price catalog was last confirmed online %1$lld days ago"
	static let priceHealthConfirmedOne = "The price catalog was last confirmed online 1 day ago"
	static let priceHealthConfirmedToday = "The price catalog was confirmed online within the last 24 hours"
	static let priceHealthUnconfirmed = "This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and is at least %1$lld days old"
	static let priceHealthUnconfirmedOne = "This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and is at least 1 day old"
	static let priceHealthUnconfirmedToday = "This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and was first seen here less than a day ago"
	static let priceHealthStale = "%1$@, which is over 30 days."
	static let priceHealthCurrent = "%1$@, still within 30 days."
	static let priceHealthMissing = "The price catalog has no usable recorded time, so its age cannot be computed."
	static let priceHealthFutureConfirmed = "The price catalog's last online confirmation is later than this Mac's clock, so its age cannot be computed."
	static let priceHealthFutureUnconfirmed = "The time this catalog was first seen on this Mac is later than this Mac's clock, so its age cannot be computed."
	static let priceHealthFailure = "The last update failed on %1$@; the current catalog is unchanged."
	static let priceHealthFailureNoTime = "The last update failed, and the record has no time for it; the current catalog is unchanged."
	static let priceHealthFailureDate = "MMM d, HH:mm"
	static let priceHealthFailureDateWithYear = "MMM d, yyyy, HH:mm"
	static let priceHealthRetryCurrent = "Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this failure note goes away after it succeeds."
	static let priceHealthCheckClockAfterFailure = "Check the system clock, then run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds."
	static let priceHealthCheckClock = "Check the system clock, then run agentdeck price update in a terminal to confirm the catalog again; this check clears after it succeeds."
	static let priceHealthUpdate = "Run agentdeck price update in a terminal to download and confirm the current models.dev catalog; this check clears after it succeeds."
	static let priceHealthEffect = "Only that command contacts the network; health checks and the menu bar read local records only."
	static let priceHealthCopyUpdate = "Copy update command"
	static let healthNoticeIncomplete = "Inventory updated, but its scan fingerprint did not"
	static let healthCauseStateLive = "Another AgentDeck state operation is still running."
	static let healthCauseScanLive = "Another AgentDeck scan is still running."
	static let healthEffectStale = "Updates only AgentDeck's derived extension inventory and scan fingerprint; client configuration and installed extensions stay unchanged."
	static let healthEffectIncomplete = "Client configuration did not change, and inventory was not rolled back."
	// Guidance for a check that doctor could not give a runnable command. It is
	// prose: the row shows no command and no copy button.
	static let healthNextGateSwitch = "Run agentdeck provider use in a terminal for the provider you intend to use."
	static let healthNextGateUnreadable = "Check the permissions of AgentDeck's state directory, then switch to the provider you intend to use again."
	static let healthNextCredential = "Add a credential for each provider that lacks one, giving its endpoint and clients."
	static let healthNextDrift = "Check the client configuration file, then switch to the provider you intend to use again."
	static let healthCodeNextKeys: [String: String] = [
		"project_attribution_gate_missing": healthNextGateSwitch,
		"project_attribution_gate_stale": healthNextGateSwitch,
		"project_attribution_gate_unreadable": healthNextGateUnreadable,
		"credential_missing": healthNextCredential,
		"provider_config_drift": healthNextDrift,
	]
	// Installation diagnostics put these classifications in code; reason holds
	// the installation cause or affected client list, not a copy lookup key.
	static let healthCodeCauseKeys: [String: String] = [
		"not_installed": "This copy is not installed; isolated state is in use.",
		"managed_command_owner_mismatch": "The Hook command belongs to another AgentDeck installation.",
		"quota_delivery_unavailable": "AgentDeck's quota lock file was replaced or damaged, so new quota readings are not saved.",
		"antigravity_capture_inactive": "Antigravity's settings no longer hold AgentDeck's status-line command, so no quota is captured.",
		"launchservices_conflict": "macOS also has another build of AgentDeck registered, usually a development or backup copy.",
		"launchservices_stale": "macOS still has an AgentDeck copy registered that no longer exists.",
		"launchservices_unknown": "The app registration could not be fully read.",
	]
	static let healthManagedClientKeys: [String: String] = [
		"antigravity": "Antigravity status-line command",
		"claude,antigravity": "Claude and Antigravity managed commands",
		"codex,antigravity": "Codex and Antigravity managed commands",
		"claude,codex,antigravity": "Claude, Codex, and Antigravity managed commands",
	]
	static let healthAntigravityOwnerCause = "The Antigravity status-line command belongs to another AgentDeck installation."
	static let healthMixedOwnerCause = "These managed commands belong to another AgentDeck installation."
	// Location and reason of session files the last scan could not read.
	static let healthSourceLocation = "Other session folder"
	static let healthSourceLocationKeys: [String: String] = [
		"codex_active": "Codex sessions folder", "codex_archive": "Codex archived sessions folder",
		"claude_project": "Claude projects folder", "opencode_db": "OpenCode database",
	]
	static let healthSourceReason = "The file could not be read."
	static let healthSourceReasonKeys: [String: String] = [
		"opencode_unsupported_schema": "OpenCode database format is not supported.",
		"rollout_invalid": "The file is damaged.",
		"rollout_truncated_or_empty": "The file is incomplete or empty.",
		"rollout_limit_exceeded": "The file exceeds the size limit.",
		"source_format_unrecognized": "AgentDeck doesn’t recognize this file’s format yet. Usage already counted is kept.",
		"source_permission_denied": "AgentDeck has no permission to read it.",
		"source_proof_unverifiable": "AgentDeck couldn’t verify the database connection. Antigravity sources were skipped this scan and will be retried automatically.",
		"source_changed": "The file changed during the scan.",
		"source_disappeared": "The file disappeared during the scan.",
	]
	static let healthReasonKeys: [String: String] = [
		"lock_live": "Active lock", "lock_legacy": "Legacy lock", "lock_owner_unknown": "Lock owner unknown",
		"lock_reclaimable": "Reclaimable lock", "extension_state_missing": "Extension state missing",
		"extension_inventory_unreadable": "Extension inventory unreadable", "extension_discovery_failed": "Extension discovery failed",
		"extension_duplicate_id": "Duplicate extension identity", "extension_management_anomaly": "Extension management anomaly",
		"extension_managed_drift": "Managed extension drift", "extension_stale_inventory": "Stale extension inventory",
		"extension_native_unavailable": "Native extension unavailable", "extension_fingerprint_update_failed": "Scan fingerprint update failed",
	]
	static let healthCauseKeys: [String: String] = [
		"lock_legacy": "This lock has no verifiable modern owner information.",
		"lock_owner_unknown": "AgentDeck cannot safely prove whether this lock still has an owner.",
		"lock_reclaimable": "The lock owner is gone; AgentDeck can reclaim it on the next operation.",
		"extension_state_missing": "AgentDeck has no persisted extension inventory yet.",
		"extension_inventory_unreadable": "The extension inventory could not be read safely.",
		"extension_stale_inventory": "Stored extension identities are absent from successful live discovery.",
		"extension_discovery_failed": "Native extension discovery did not finish, so stale inventory cannot be determined.",
		"extension_duplicate_id": "Live discovery found duplicate extension identities.",
		"extension_management_anomaly": "A managed extension record has no adoption fingerprint.",
		"extension_managed_drift": "A managed extension differs from its adopted fingerprint.",
		"extension_native_unavailable": "An installed extension is unavailable to native discovery.",
		"extension_fingerprint_update_failed": "The inventory transaction committed, but the later scan fingerprint did not update.",
	]
	static let healthNextKeys: [String: String] = [
		"lock_live": "Wait for the operation to finish, then retry the failed command.",
		"lock_legacy": "AgentDeck will not remove it automatically.",
		"lock_owner_unknown": "Do not remove the lock; stop its process normally, or wait and diagnose again.",
		"extension_stale_inventory": "Synchronize AgentDeck's extension inventory, then refresh health again.",
		"extension_discovery_failed": "Resolve discovery first, then refresh health again; no sync command is offered now.",
		"extension_fingerprint_update_failed": "Diagnose the committed inventory before deciding whether to retry sync.",
	]
	static let healthPrerequisiteKeys: [String: String] = [
		"prereq_legacy_lock_removal": "First confirm that no AgentDeck process is using this state directory; only then may you remove the legacy lock.",
		"prereq_extension_discovery_failed": "Resolve native extension discovery errors, then refresh health before synchronizing inventory.",
		"prereq_extension_inventory_unreadable": "Check AgentDeck state permissions and database health before retrying extension diagnostics.",
		"prereq_extension_duplicate_id": "Inspect duplicate extension identities and resolve the conflict before synchronizing inventory.",
		"prereq_extension_managed_drift": "Review the managed extension's current source and intended version before changing inventory.",
		"prereq_extension_management_anomaly": "Review the managed extension record and its missing adoption fingerprint before changing inventory.",
		"prereq_extension_native_unavailable": "Restore native extension access, then refresh health before synchronizing inventory.",
	]
	static let healthPrerequisiteReasons: [String: Set<String>] = [
		"prereq_legacy_lock_removal": ["lock_legacy"],
		"prereq_extension_discovery_failed": ["extension_discovery_failed", "extension_state_missing"],
		"prereq_extension_inventory_unreadable": ["extension_inventory_unreadable"],
		"prereq_extension_duplicate_id": ["extension_duplicate_id"],
		"prereq_extension_managed_drift": ["extension_managed_drift"],
		"prereq_extension_management_anomaly": ["extension_management_anomaly"],
		"prereq_extension_native_unavailable": ["extension_native_unavailable"],
	]
	static let noticeMore = "and %lld more"

	// Warning codes.
	static let warningProviderUnavailable = "Provider state could not be read"
	static let warningProviderCandidatesUnavailable = "Provider switch options could not be read"
	static let warningUsageUnavailable = "Usage data could not be read"
	static let warningSessionsUnavailable = "Session data could not be read"
	static let warningWorkSignalsUnavailable = "Some activity, workflow, and tool usage details could not be loaded. Refresh to try again."
	static let warningSubscriptionUnavailable = "Subscription and quota details could not be loaded. Refresh to try again."
	static let warningHealthUnavailable = "Health checks could not be run"
	static let warningStateCloseFailed = "AgentDeck state did not close cleanly. The data already loaded is still shown. If this persists, check AgentDeck diagnostics."
	static let warningSessionsCloseFailed = "The session index did not close cleanly. The sessions already loaded are still shown. If this persists, check AgentDeck diagnostics."
	static let warningUnknown = "Some snapshot details may be unavailable. If this persists after refreshing, check AgentDeck diagnostics."

	// Provider switching.
	static let pickerProviderUnavailable = "Provider unavailable"
	static let switchingUnavailable = "Switching unavailable"
	static let switchNoOptions = "No available switches"
	static let switchMenuTitle = "Switch provider"
	static let switchNow = "NOW"
	static let switchReady = "Available"
	static let switchChooseTarget = "%lld targets"
	static let switchChooseTargetOne = "%lld target"
	static let switchDirect = "direct"
	static let switchWrapper = "wrapper"
	static let switchConfirmDirect = "Switch %1$@ to %2$@, directly?"
	static let switchConfirmWrapper = "Switch %1$@ to %2$@, through the wrapper?"
	static let switchConfirmCredentialDirect = "Switch %1$@ to %2$@ using credential “%3$@”, directly?"
	static let switchConfirmCredentialWrapper = "Switch %1$@ to %2$@ using credential “%3$@”, through the wrapper?"
	static let switchConfirm = "Switch"
	static let switchCancel = "Cancel"
	static let switchDismiss = "Dismiss"
	static let switchInFlight = "Switching…"
	static let switchFailed = "Switch failed · %@"
	static let switchFailedDetail = "The switch did not complete. AgentDeck state is unchanged as far as the helper reported."
	static let switchIndeterminate = "The switch result could not be confirmed"
	static let switchIndeterminateDetail = "AgentDeck is refreshing to find out what the current route is."
	static let switchSucceeded = "Switched %1$@ to %2$@"
	static let pickerEntry = "Provider"
	static let pickerCurrentProvider = "Current provider"
	static let pickerLastRead = "Last read"
	static let pickerSearch = "Search providers or credentials"
	static let pickerClearSearch = "Clear search"
	static let pickerUnavailableCount = "%lld unavailable"
	static let pickerInspectTargets = "View targets for %@"
	static let pickerExpanded = "Expanded"
	static let pickerCollapsed = "Collapsed"
	static let pickerSelected = "Selected"
	static let pickerCurrent = "Current"
	static let pickerSwitchTo = "Switch to"
	static let pickerConfirm = "Confirm switch"
	static let pickerClose = "Close"
	static let pickerRequested = "Requested target"
	static let pickerNoMatches = "No matching providers"
	static let pickerOnlyUnavailable = "No available results. Choose All to see why."
	static let pickerUnconfirmedDetail = "The helper did not return a confirmed result."
	static let pickerSwitchingTo = "Switching %1$@ to %2$@…"
	static let pickerReadingRoute = "Reading the active provider…"
	static let reasonCredentialMissing = "No credential available"
	static let reasonCredentialClientMismatch = "Credential is not bound to this client"
	static let reasonWrapperNotConfigured = "No wrapper configured"
	static let reasonAlreadySelected = "Already selected"
	static let reasonUnknown = "Unavailable · %@"

	// Menu-bar item menu.
	static let menuShows = "Menu bar shows"
	static let menuSettings = "Settings…"
	static let menuCheckForUpdates = "Check for Updates…"
	static let menuUpdateAvailable = "Update Available…"
	static let menuAbout = "About AgentDeck"
	static let menuQuit = "Quit AgentDeck"

	// Settings window.
	static let settingsTitle = "AgentDeck Settings"
	static let settingsGroupGeneral = "General"
	static let settingsGroupMenuBar = "Menu bar"
	static let settingsLoginItem = "Launch at login"
	static let settingsLoginItemNote = "Registered as a system login item; no background daemon is installed"
	static let settingsLoginItemRefused = "Could not change the login item"
	static let settingsLoginItemApproval = "Waiting for approval in System Settings"
	static let settingsAppUpdates = "App Updates"
	static let settingsCheckAutomatically = "Automatically check for updates"
	static let settingsCheckAutomaticallyNote = "Checks GitHub for a new release once a day. Requests contain no usage or account data."
	static let settingsInstallAutomatically = "Automatically download and install"
	static let settingsInstallAutomaticallyNote = "Downloads new versions and installs them when AgentDeck quits."
	static let settingsAppVersion = "Version %@"
	static let settingsLastChecked = "Last checked: %@"
	static let settingsNotChecked = "Not checked yet"
	static let settingsAutomaticUpdate = "Automatically update local data"
	static let settingsAutomaticUpdateNote =
		"Update when logs change, without an interval. Manual updates remain available when off; OTel is controlled separately."
	static let settingsGroupLiveUsage = "Live usage"
	static let settingsOTel = "Enable OTel usage collection"
	static let settingsOTelHint = "Off by default. Receive live Codex usage without a refresh interval. Collected data is kept when disabled."
	static let settingsOTelPrivacy = "Only usage, model and required identity fields are retained. Prompts, response text and tool output are not stored."
	static let settingsOTelViewConfiguration = "View connection configuration"
	static let settingsOTelHideConfiguration = "Hide configuration"
	static let settingsOTelPreviewNote = "Not applied to Codex. Token is redacted. Review and merge with existing configuration."
	static let settingsOTelOff = "Collection is off"
	static let settingsOTelUnknown = "Receiver ready · Waiting for first event; connection unknown"
	static let settingsOTelUnknownHint = "No verified configuration or reception observation yet. Silence does not mean unconfigured or disconnected."
	static let settingsOTelUnconfigured = "Receiver enabled · Configuration check found no valid exporter"
	static let settingsOTelSetup = "First-time setup requires checking Codex telemetry configuration. The switch changes Codex configuration only after you agree."
	static let settingsOTelReady = "Receiving · Usage can be counted"
	static let settingsOTelCaptureOnly = "Receiving · Usage is not counted yet"
	static let settingsOTelCaptureHint = "Request identity is not verified. Observations are saved without adding them to totals."
	static let settingsOTelDisconnected = "Confirmed reception failure · Previous data is retained"
	static let settingsOTelMemoriesOff = "Codex Memories is off · Collection is not needed"
	static let settingsOTelMemoriesOffHint = "Other Codex usage is already counted from local logs. Turn on Codex Memories to enable collection here."
	static let settingsOTelMemoriesStopped = "Codex Memories turned off · Receiver stopped"
	static let settingsOTelMemoriesStoppedHint = "Turn off collection to remove AgentDeck's block from the Codex configuration. If you leave it on, receiving resumes when Codex Memories is turned back on."
	static let settingsOTelNotCounted = "Codex Memories background usage is not counted"
	static let settingsOTelNotCountedHint = "Turn on collection and allow the Codex configuration change to count it."
	static let settingsOTelConsentTitle = "Collection needs a Codex configuration change"
	static let settingsOTelConsentFile = "File: ~/.codex/config.toml"
	static let settingsOTelConsentBody = "Only this block is appended; nothing else changes. It is removed when collection is turned off. Takes effect after Codex restarts."
	static let settingsOTelWriteAndOn = "Write and turn on"
	static let settingsOTelSelfConfigure = "I'll configure it"
	static let settingsOTelConflict = "Codex already has another OTel configuration. AgentDeck will not overwrite it. Merge the connection configuration yourself."
	static let settingsOTelReceiverOnly = "Turn on receiver only"
	static let settingsOTelWritten = "Codex configuration updated · Takes effect after Codex restarts"
	static let settingsOTelRefused = "Could not update the Codex configuration; nothing was changed. Retry or configure it yourself."
	static let settingsOTelSelfConfigured = "Connection configuration is shown below; merge it into your Codex configuration"
	static let settingsOTelRemoved = "Removed AgentDeck's block from the Codex configuration · Codex stops exporting after restart"
	static let settingsOTelRestoreIncomplete = "The Codex configuration was changed elsewhere; AgentDeck left it untouched. Check the [otel] section of ~/.codex/config.toml."
	static let settingsOTelUserConfigKept = "Receiver turned off · Your own Codex OTel configuration was not changed"
	static let settingsMenuBarValue = "Shows"
	static let settingsMenuBarValueNote = "Switch to icon only when sharing your screen"
	static let settingsMenuBarValueCost = "Cost"
	static let settingsMenuBarValueTokens = "Tokens"
	static let settingsMenuBarValueIcon = "Icon only"
	static let settingsMenuBarScope = "Scope"
	static let settingsMenuBarScopeNote =
		"When following the panel, picking Codex there also narrows the menu bar to Codex"
	static let settingsMenuBarScopeAll = "All clients"
	static let settingsMenuBarScopeFollow = "Follow panel filter"

	// Settings window — Sessions group
	// (auxiliary-session-classification ux/settings.md, 2026-11-07 redesign).
	static let originDefaultTitle = "Default session scope"
	static let originDefaultNote = "Used when the menu bar Sessions tab or the Widget next opens. Work includes sessions of unconfirmed origin."
	static let originDefaultReading = "Reading the saved scope…"
	static let originDefaultReadFailed = "The saved scope could not be read. Work is not assumed."
	static let originDefaultSaving = "Saving as %@…"
	static let originDefaultNotSaved = "Not saved. Still %@."
	static let originDefaultReloaded = "Loaded the latest value, %@. Choose again to change it."
	static let originDefaultSaved = "Saved. An open menu bar keeps its scope; the next open uses this default."
	static let originDefaultPublicationPending = "Saved. The Widget updates on its next system refresh."
	static let originUnknown = "The save could not be confirmed. Changes are paused until it is."
	static let originStillUnknown = "Still unable to confirm whether it was saved."
	static let originConflict = "Changed elsewhere. Nothing was overwritten."
	static let originNoChange = "No change."
	static let originReplayed = "That request had already completed. The latest state is shown."
	static let originInvalidRequest = "The request ID does not match its contents. Nothing was written."
	static let originPermissionWarning = "Saved, but hardening the state file permissions failed. Run agentdeck doctor to check; the saved value is kept."
	static let originLockedByManual = "A classification change is still in progress."
	static let originLockedByDefault = "A default scope change is still in progress."
	static let originRequestLabel = "Request"
	static let originActionReadAgain = "Read again"
	static let originActionCheckResult = "Check result"
	static let originActionCheckAgain = "Check again"
	static let originActionRetryOriginal = "Retry the original request"
	static let originActionLoadLatest = "Load latest"
	static let originManualTitle = "Manual classification"
	static let originManage = "Manage…"
	static let originOverridesSummaryUnavailable = "Override list unavailable"
	static let originOverridesSummaryNone = "Correct individual sessions that were detected wrongly"
	static let originOverridesSummaryCount = "%lld sessions classified manually"
	static let originOverridesSummaryCountOne = "%lld session classified manually"
	static let originOverridesSummaryUnmatched = ", %lld not applied"
	static let originManualSaving = "Setting %1$@ to %2$@…"
	static let originManualClearing = "Removing the manual classification of %@…"
	static let originManualNotSaved = "Not saved. The classification is unchanged."
	static let originManualReloaded = "Loaded the latest state. Choose again to change it."
	static let originManualSaved = "Saved. Session views reflect it on their next update."
	static let originManualCleared = "Manual classification removed. Automatic detection applies."
	static let originManualPublicationPending = "Saved. Session views have not been updated yet and may be briefly out of date."
	static let originSheetDescription = "When automatic detection is wrong, set a single session to Work or Auxiliary. Only session statistics change; sessions and source logs are never deleted or modified."
	static let originSheetCoreUnavailable = "The local usage database cannot be read right now, so sessions cannot be found or reclassified."
	static let originFindTitle = "Find a session"
	static let originSessionID = "Complete session ID"
	static let originFind = "Find"
	static let originFindHelp = "Copy the complete ID from the menu bar session details or agentdeck session list."
	static let originNotFound = "No visible session found. Check the client and the complete ID."
	static let originLookupUnavailable = "Classification unavailable; the session index could not be read."
	static let originCardClassification = "Classification"
	static let originCardClassificationLabel = "Classification for this session"
	static let originChoiceAutomatic = "Automatic"
	static let originCountsAs = "Counts as"
	static let originDetected = "Detected"
	static let originCountsManual = "manual"
	static let originCountsDetected = "detected"
	static let originCountsIncludedInWork = ", included in Work"
	static let originReading = "Reading…"
	static let originClassificationUnavailable = "Current classification unavailable"
	static let originCardNote = "Automatic only removes the manual classification; the session is not deleted."
	static let originOverridesTitle = "Manually classified"
	static let originOverridesEmpty = "No sessions are classified manually yet."
	static let originOverridesUnavailable = "The list cannot be read right now; it is not treated as empty."
	static let originUnmatched = "No matching session; not applied"
	static let originRemove = "Remove"
	static let originRemoveLabel = "Remove the manual classification of %1$@ %2$@"
	static let originShowLabel = "Show %1$@ %2$@"
	static let originPage = "Page %1$lld of %2$lld"
	static let originPreviousPage = "Previous page"
	static let originNextPage = "Next page"
	static let originDone = "Done"
	static let originDetectionTitle = "Automatic classification enabled"
	static let originDetectionNote = "Sessions default to Work. Supported TUI background activity and optional exact mappings can classify as Auxiliary."
	static let originObserverPath = "Started by claude-mem in the background"
	static let originLocalCommand = "Holds only local commands, no model call"
	static let originGuardianReview = "Codex automatic review"
	static let originSourceAvailableVersion = "Available · %@"
	static let originSourceNotConfigured = "Optional enhancement not enabled"
	static let originSourceMetadataUnreadable = "Optional source not readable"
	static let originSourceVersionUnsupported = "Version not supported"
	static let originSourceDisabled = "Optional enhancement disabled"
	static let originSourceNotYetRead = "Waiting for automatic classification"
	static let originSourceConfigUnreadable = "Local source configuration unreadable"
	static let originSourceCoreUnavailable = "Local usage database unreadable"
	static let originSourceReasonUnknown = "Status reason cannot be shown"
	static let originCodexName = "Codex background"
	static let originCodexOwnership = "Inferred auxiliary: %1$lld · OTel-owned: %2$lld"
	static let originCodexRecords = "%lld background session records"
	static let originCodexRecord = "%lld background session record"
	static let originCodexReceiverOff = "No records · OTel capture is off (see Live usage)"
	static let originCodexNoRecords = "No records · capture is on, no background session yet"
	static let originCodexReceiverUnknown = "No records · capture state unknown"
	static let originSourcesUnavailable = "Origin source status unavailable"
	static let originSourceNoteAdapter = "Enhancement unavailable; sessions remain in Work"
	static let originSourceNoteCore = "The local usage database cannot be read right now: current and manual classifications are unavailable and cannot be changed. Saved manual classifications are not deleted."

	// Settings window — subscription quota (ux/settings-quota.md).
	static let settingsGroupQuota = "Subscription quota"
	static let settingsQuotaProbe = "Read quota"
	static let settingsQuotaProbeHint =
		"Codex and Claude use their signed-in local client when the provider is official. Antigravity requires the native personal subscription route. AgentDeck reads no credentials."
	static let settingsQuotaClients = "Clients"
	static let settingsQuotaClientsHint = "Choose which signed-in clients AgentDeck may read; at least one stays selected"
	static let settingsQuotaInterval = "Read interval"
	static let settingsQuotaIntervalHint =
		"A manual refresh reads quota with the snapshot. When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is read with the official agy usage command at this interval, skipped when a recent reading exists. Otherwise the background only checks local state and status-line readings. Manual Refresh also requires reading on, Antigravity selected, an eligible route, and a supported version and response format."
	static let settingsQuotaInterval5m = "5m"
	static let settingsQuotaInterval15m = "15m"
	static let settingsQuotaInterval30m = "30m"
	static let settingsQuotaStatusline = "Enable the Claude status-line route"
	static let settingsQuotaStatuslineHint =
		"Updates statusLine in ~/.claude/settings.json. Turn off to restore the previous setting."
	static let settingsQuotaStatuslineNone = "No statusLine is currently configured"
	static let settingsQuotaStatuslineWriteRefused =
		"Could not write ~/.claude/settings.json, so the switch stayed off. Check the file's permissions, then turn it on again to retry."
	static let settingsQuotaStatuslineRestoreIncomplete =
		"AgentDeck's statusLine was removed, but the previous value had changed in the meantime and was not restored. Check ~/.claude/settings.json by hand."
	static let settingsAntigravityStatusline = "Enable Antigravity status-line capture"
	static let settingsAntigravityStatuslineHint = "Updates statusLine in ~/.gemini/antigravity-cli/settings.json and keeps the default bar. Turn off to restore the previous setting."
	static let settingsStatuslineWillChain = "Will chain your existing command."
	static let settingsStatuslinePreviewUnknown = "Status-line preview unavailable"
	static let settingsStatuslineOff = "Off"
	static let settingsStatuslineManaged = "Managed by this installation"
	static let settingsStatuslineOtherOwner = "Managed by another installation"
	static let settingsStatuslineInactive = "Capture is paused"
	static let settingsAntigravityNeedsSelection = "Turn on Read quota and select Antigravity."
	static let settingsAntigravityWriteRefused = "Could not update Antigravity status-line settings. Capture stayed off. Try enabling it again after checking permissions."
	static let settingsAntigravityDisableRefused = "Could not update Antigravity status-line settings. The previous state was kept."
	static let settingsAntigravityRestoreIncomplete = "Antigravity status-line capture stopped. The previous setting could not be restored. Check ~/.gemini/antigravity-cli/settings.json."
	static let settingsStatuslineOwnerMismatch = "Another installation manages this status-line command. Run agentdeck doctor for recovery steps."
	static let settingsStatuslineConfigChanged = "Status-line settings changed. Run agentdeck doctor for recovery steps."
	static let settingsAntigravityRouteBlocked = "Personal subscription quota cannot be captured for this route."
	static let settingsQuotaStatuslineUnconfirmed = "Could not confirm the status-line setting. Read Settings again before retrying."
	static let settingsQuotaAlerts = "Quota alerts"
	static let settingsQuotaAlertsHint = "Off by default. When on, each window notifies once per threshold crossing"
	static let settingsQuotaThresholds = "Alert thresholds"
	static let settingsQuotaThreshold75 = "75%"
	static let settingsQuotaThreshold90 = "90%"
	static let settingsQuotaThresholdBoth = "75% · 90%"
	static let settingsQuotaResetNotice = "Notify when a window resets"
	static let settingsQuotaAlertsNotificationsDenied =
		"Notifications for AgentDeck are turned off in System Settings, so quota alerts will not appear."
	static let settingsQuotaAlertsOpenNotificationSettings = "Open Notification Settings"

	// Quota alert notifications (architecture.md C10; ux/settings-quota.md copy).
	static let notificationQuotaTitle = "%@ quota"
	static let notificationQuotaThresholdBody = "%1$@ at %2$lld%% (alert threshold %3$lld%%)"
	static let notificationQuotaResetBody = "%1$@ has reset — now at %2$lld%%"
	static let notificationQuotaWindowFallback = "Quota window"
	/// Shown for an unpriced identifier that has no model name. The same key is
	/// the `model_not_recorded` health name, which already puts it in `allKeys`.
	static let unpricedModelNotRecorded = "Usage without a model name"
	/// The Antigravity pool AgentDeck names; see `QuotaWindowName.ownLabels`.
	static let quotaWindowLabelClaudeAndGPT = "Claude and GPT"
	/// Not part of ux/settings-quota.md's own copy table: that document's two
	/// named failures are specific to the status-line file write. A plain
	/// settings write goes to AgentDeck's own core state and fails only on a
	/// helper transport problem (missing helper, timeout) — an edge case the
	/// document does not name because it assumes AgentDeck's own database
	/// write succeeds. Reuses the existing failure-row component with its own
	/// generic wording rather than inventing a second row shape for it.
	static let settingsQuotaWriteFailed = "Could not save this setting. Check the AgentDeck helper and try again."
	static let panelQuota = "Quota"
	static let quotaTitle = "Subscription quota"
	static let quotaNotRead = "Not read"
	static let quotaNotApplicable = "Not applicable"
	static let quotaUnavailable = "Unavailable"
	static let quotaAttributionUnconfirmed = "account attribution unconfirmed"
	static let quotaNoWindows = "No quota window to show"
	static let quotaPlan = "Plan"
	static let quotaOfficialResets = "Official resets"
	static let quotaLocallyObservedReset = "Locally observed reset"
	static let quotaLeft = "%lld left"
	static let quotaWindowDays = QuotaWindowSpan.daysKey
	static let quotaWindowHours = QuotaWindowSpan.hoursKey
	// Takes DesktopFormat.quotaCountdown's bare span, never a relative phrase
	// that carries its own preposition.
	static let quotaResetsIn = "resets in %@"
	static let quotaResetsNow = "resetting now"
	static let quotaObservedAt = "read %@"
	static let quotaJustRead = "just read"
	static let quotaStale = "Stale"
	static let quotaReasonNotReported = "This client does not report it"
	static let quotaReasonNotOfficial = "Provider is not official; not probed"
	static let quotaReasonNeverProbed = "Never probed successfully"
	static let quotaReasonProbeFailed = "Probe failed"
	static let quotaReasonParseFailed = "Output shape not recognized"
	static let quotaReasonNotConsented = "Status-line route not enabled"
	static let quotaReasonProbeDisabled = "Quota reading is off"
	static let quotaAntigravityNeverObserved = "Quota not observed yet"
	static let quotaAntigravityManualHint =
		"The status line can supply readings during use. When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is queried at the read interval unless a recent reading exists. Manual Refresh also requires an eligible route and a supported version and response format."
	static let quotaAntigravityAPIRoute = "Subscription quota unavailable in Gemini API key mode"
	static let quotaAntigravityConflictingRoute = "Personal subscription quota is unavailable for this route"
	static let quotaAntigravityUnknownRoute = "Personal subscription route could not be verified"
	static let quotaCreditGranted = "granted %@"
	static let quotaCreditExpires = "expires in %@"
	static let quotaCreditUsed = "Used"
	static let quotaCreditExpired = "Expired"
	// Codex PR #5 eighth review, P2: sourceLabel returned hard-coded English
	// strings that Text renders verbatim (runtime values, not literals the
	// catalog can resolve), leaving source captions unlocalized in the
	// Chinese UI while every surrounding string was.
	static let quotaSourceCodexAppServer = "Codex app-server"
	static let quotaSourceClaudeStatusLine = "Claude status line"
	static let quotaSourceClaudeUsageProse = "Claude /usage"
	// claude-local-quota A15: the local cache source name (ux/menubar.md §4).
	static let quotaSourceClaudeLocalCache = "Claude local cache"
	static let quotaSourceAntigravityStatusline = "Antigravity status line"
	static let quotaSourceAntigravityQuota = "Antigravity /quota"
	static let quotaSourceAntigravityCredits = "Antigravity /credits"
	static let quotaCredits = "Credits"
	static let quotaCreditsReported = "Reported"
	// subscription-account-identity ux/menubar.md §5. Each key doubles as its
	// en-US value; the catalog carries the reviewed zh-Hans wording.
	static let quotaIdentityTitle = "Signed in"
	static let quotaIdentityLastKnown = "Last known sign-in"
	static let quotaIdentityPastStatus = "Last read · %@"
	static let quotaIdentityUnknown = "Current identity unknown"
	static let quotaIdentitySignedOut = "Not signed in to a subscription"
	static let quotaIdentityNonSubscription = "Not a subscription sign-in"
	static let quotaIdentityLastRead = "last read %@"
	static let quotaIdentityOrganization = "Organization: %@"
	static let quotaIdentityPlanPrefix = "Sign-in plan: %@"
	static let quotaIdentityAssociationUnconfirmed = "Not confirmed as the quota account"
	static let quotaIdentityAssociationConfirmed = "Same account as quota"
	static let quotaIdentityReasonNeverProbed = "Identity not read yet"
	static let quotaIdentityReasonProbeFailed = "Identity read failed"
	static let quotaIdentityReasonParseFailed = "Identity output not recognized"
	static let quotaIdentityReasonIncomparable = "Identity fields incomplete"
	static let quotaIdentityMaskedSpoken = "partly hidden"
	static let quotaPlanDisplayConflict = "Plan sources disagree"
	static let quotaPlanDisplayRaw = "raw value %@"
	// claude-local-quota A3: an unmapped claude_local_config plan names both raw values.
	static let quotaPlanDisplayRawList = "raw values %@"
	static let quotaReasonPlanUnsafe = "plan value cannot be safely displayed"
	static let quotaDiscarded = "Discarded"
	static let quotaContextChanged = "Sign-in context changed; earlier quota discarded"
	static let quotaContextSignedOut = "Signed out of the subscription; earlier quota discarded"
	static let quotaContextNonSubscription = "Switched to a non-subscription sign-in; earlier quota discarded"
	static let quotaContextKeyReset = "Cannot compare with the earlier sign-in; earlier quota discarded"
	static let quotaParseDetailMissingLine = "expected usage line missing"
	static let quotaParseDetailShapeInvalid = "usage line shape or value invalid"
	static let quotaParseDetailTimezoneUnresolved = "reset time or time zone unresolved"

	/// The inventory the localization test walks. Every key above appears here.
	static let allKeys: [String] = [
		healthNoticeOwnerUnknownScan,
		healthNoticeOwnerUnknown,
		healthNoticeLegacyScan,
		healthNoticeLegacy,
		quotaCreditFullReset,
		sessionLastActivity,
		sessionID,
		sessionCopyID,
		sessionCopyFailed,
		sessionOriginCopyCommand,
		sessionOriginWrong,
		sessionOriginCorrected,
		sessionOriginLine,
		sessionOriginAutomatic,
		sessionOriginEffective,
		sessionScopeEmptyAll,
		sessionScopeEmptyAuxiliary,
		sessionScopeEmptyWork,
		sessionScopeMissingDuration, sessionScopeMissingDurationOne,
		sessionScopeDefaultUnknown,
		sessionScopeLegacy,
		sessionScopeUnavailable,
		sessionScopeFailed,
		sessionScopeLoading,
		sessionScopeStale,
		sessionScopeInputMismatch,
		sessionScopeSourceUnavailable,
		sessionScopeOverride,
		sessionScopePartial,
		sessionScopeUnknownIncluded, sessionScopeUnknownIncludedOne,
		sessionScopeProjectsNote,
		sessionScopeNote,
		sessionScopeAbout,
		sessionsProjectCountOne,
		sessionsMoreProjects, sessionsMoreProjectOne,
		sessionsDuration,
		sessionsRecent,
		sessionsCount,
		notCapturedYet,
		healthAttention,
		openCodeReconciliationPending, openCodeReconciliationUnavailable, openCodeReconciliationUnavailableLimit,
		openCodeReconciliationMixed, openCodeReconciliationMixedLimit,
		healthFailedMany,
		healthFailedOne,
		calendarTitle,
		rhythmDays, rhythmDayOne,
		rhythmWeekend,
		rhythmLateNight,
		rhythmStreak,
		rhythmHigh,
		rhythmLow,
		rhythmLeastTokens,
		rhythmMostTokens,
		rhythmActiveHint,
		rhythmPeakWindow,
		rhythmQuietest,
		rhythmBusiest,
		rhythmActive,
		rhythmScope,
		rhythmWindow,
		tierFlex,
		tierBatch,
		tierUltrafast,
		tierFast,
		tierStandard,
		providerUnknown,
		qualityByModel,
		attributionEmpty,
		breakdownUnavailable,
		modelUnknown,
		listHintCacheWrite,
		listHintCalls, listHintCallOne,
		listHintAmountShare,
		listHintAmount,
		listHintTokens,
		chipCacheHit,
		chipPeak,
		chipAveragePerDay,
		trendCalls, trendCallOne,
		trendTitle,
		moneyModelNoPrice,
		moneyPartlyUnpriced, moneyModelNotConfirmed, moneyExperimentalModel,
		moneyModelWithoutPrice,
		moneyNone,
		moneyPartial, moneyPartialOne,
		moneyAbout,
		panelPreparing,
		heroPreparing,
		heroUnavailable,
		heroProjects, heroProjectOne,
		heroSessions, heroSessionOne,
		heroCalls, heroCallOne,
		heroToken,
		heroPeriod30d,
		heroPeriod7d,
		scanRefreshProgress,
		scanInitial,
		scanCountUnknown,
		historyPreparingCount,
		historyPreparing,
		scanComplete,
		scanFileCounts,
		hourRangeShort,
		listLess,
		freshnessJustNow,
		schemaSignalNotice, schemaSignalCause, schemaSignalRecovery, schemaSignalSectionUnavailable, schemaSignalSwitchUnavailable, badgedSchemaSignal, schemaSignalHookDropped, schemaSignalHookDroppedOne,
		loading, scanWaiting, scanChecking, scanImporting, scanStatistics, scanFinished,
		offline, failing, partial, emptyToday, emptySnapshot,
		freshnessLastUpdated, retry, refreshNow, refreshTimedOut,
		refreshAction, keyboardRefreshAction, manualRefreshHelp, refreshingAction, updatedAction, refreshFailedAction,
		refreshFailedShowingPrevious, firstRefreshFailed, firstRefreshEmpty,
		stateBusyShowingPrevious, stateBusyNoData, stateBusyDetail, widgetPublicationFailed, appName,
		badgedOffline, badgedFailing, qualifierList,
		clientFilter, periodFilter, clientAll, periodToday, period7d, period30d,
		pricingExecutionTiers,
		pricingUnknownTier,
		sourceCoveragePartial, sourceCoverageUnknown, sourceUpdatePending,
		panelQuota, panelUsage, panelBreakdown, panelAttribution, panelSessions,
		quotaNotRead, quotaNotApplicable, quotaUnavailable,
		quotaAttributionUnconfirmed, quotaNoWindows, quotaPlan, quotaOfficialResets,
		quotaLocallyObservedReset, quotaLeft, quotaWindowDays, quotaWindowHours,
		quotaResetsIn, quotaResetsNow, quotaObservedAt, quotaJustRead, quotaStale, quotaReasonNotReported, quotaReasonNotOfficial,
		quotaReasonNeverProbed, quotaReasonProbeFailed, quotaReasonParseFailed,
		quotaReasonNotConsented, quotaReasonProbeDisabled, quotaCreditGranted, quotaCreditExpires, quotaCreditUsed, quotaCreditExpired,
		quotaSourceCodexAppServer, quotaSourceClaudeStatusLine, quotaSourceClaudeUsageProse, quotaSourceClaudeLocalCache,
		quotaSourceAntigravityStatusline, quotaSourceAntigravityQuota, quotaSourceAntigravityCredits, quotaCredits, quotaCreditsReported,
		quotaAntigravityNeverObserved, quotaAntigravityManualHint, quotaAntigravityAPIRoute,
		quotaAntigravityConflictingRoute, quotaAntigravityUnknownRoute,
		quotaIdentityTitle, quotaIdentityLastKnown, quotaIdentityPastStatus, quotaIdentityUnknown,
		quotaIdentitySignedOut, quotaIdentityNonSubscription, quotaIdentityLastRead,
		quotaIdentityOrganization, quotaIdentityPlanPrefix,
		quotaIdentityAssociationUnconfirmed, quotaIdentityAssociationConfirmed,
		quotaIdentityReasonNeverProbed, quotaIdentityReasonProbeFailed, quotaIdentityReasonParseFailed,
		quotaIdentityReasonIncomparable, quotaIdentityMaskedSpoken,
		quotaPlanDisplayConflict, quotaPlanDisplayRaw, quotaPlanDisplayRawList, quotaReasonPlanUnsafe,
		quotaDiscarded, quotaContextChanged, quotaContextSignedOut, quotaContextNonSubscription, quotaContextKeyReset,
		quotaParseDetailMissingLine, quotaParseDetailShapeInvalid, quotaParseDetailTimezoneUnresolved,
		panelUnavailableMark, sectionUnavailable,
		modelsTitle, modelsEmpty, tokenMixTitle, tokenInput,
		tokenOutput, tokenCacheRead, tokenCacheWrite, perClientTitle,
		qualityTitle, qualityDeterminable, qualityInferred, qualityUnattributed,
		qualityByProvider, pricingTitle,
		sessionsAverage, sessionsTotalTime, sessionsMedian, sessionsProjects,
		sessionsProjectRows, sessionsEmpty,
		sessionsProjectUnnamed, sessionsProjectCount,
		sessionsActivity, sessionsWorkflow, sessionsTooling, sessionsPendingHint,
		sessionsActivityCoding, sessionsActivityDebugging,
		sessionsActivityConversation, sessionsActivityDelegation,
		sessionsFirstEdit, sessionsFilesTouched, sessionsRetries,
		sessionsRetriesNote, sessionsEditsPerSession, sessionsMetricMedian,
		sessionsTopFile, sessionsToolCalls, sessionsToolCall, sessionsTopMCPServer,
		sessionsToolBash, sessionsToolRead, sessionsToolEdit, sessionsToolMCP,
		sessionsToolOther, sessionsSubFeature, sessionsSubRefactoring,
		sessionsSubTesting, sessionsSubMaintenance, sessionsSubInvestigation,
		sessionsSubRepair, sessionsSubExploration, sessionsSubBrainstorming,
		sessionsSubPlanning, sessionsSubagent, sessionsSubWorkflow,
		sessionScopeTitle, sessionScopeWork, sessionScopeAuxiliary, sessionClassUnknown,
		sessionScopeAnnouncement, sessionScopeAnnouncementOne, sessionOriginBack,
		sessionReasonDefaultWork, originTUIInference, originExecDefault, sessionOriginReason,
		sessionOriginRuleVersion, sessionOriginOverride, sessionOriginOverrideRevision,
		sessionOriginOverrideUnmatched,
		sessionReasonMaintenance, sessionReasonMetadataMissing,
		sessionReasonTaskChild, sessionReasonConflicting, sessionReasonSourceUnavailable,
		sessionReasonRuleUnsupported, sessionReasonInputMismatch, sessionReasonUnknown,
		rhythmTitle,
		rhythmHourOfWeek,
		rhythmActiveValue, rhythmCell,
		healthNotice, healthPassed, healthPassedOne, healthTitle, healthBack, healthSource, healthStatusOK,
		healthStatusWarning, healthStatusFailed, healthCopyRecovery, healthCopied,
		healthCopySync, healthCopyDiagnostic, healthCopySafety,
		healthUnknownCheck, healthAffectedCount,
		healthNoticeStale, healthNoticeIncomplete, healthCauseStateLive, healthCauseScanLive,
		priceHealthConfirmed, priceHealthConfirmedOne, priceHealthConfirmedToday,
		priceHealthUnconfirmed, priceHealthUnconfirmedOne, priceHealthUnconfirmedToday,
		priceHealthStale, priceHealthCurrent, priceHealthMissing, priceHealthFutureConfirmed, priceHealthFutureUnconfirmed,
		priceHealthFailure, priceHealthFailureNoTime, priceHealthFailureDate, priceHealthFailureDateWithYear,
		priceHealthRetryCurrent, priceHealthCheckClock, priceHealthCheckClockAfterFailure, priceHealthUpdate, priceHealthEffect, priceHealthCopyUpdate,
		healthEffectStale, healthEffectIncomplete,
		healthSourceLocation, healthSourceReason, healthAntigravityOwnerCause, healthMixedOwnerCause,
		healthNextGateSwitch, healthNextGateUnreadable, healthNextCredential, healthNextDrift,
	] + PricingMappingHoverCopy.keys + Array(healthSourceLocationKeys.values) + Array(healthSourceReasonKeys.values)
		+ sessionProjectLabels + Array(healthCheckNameKeys.values) + Array(healthCodeCauseKeys.values) + Array(healthManagedClientKeys.values) + Array(healthReasonKeys.values) + Array(healthCauseKeys.values) + Array(healthNextKeys.values) + Array(healthPrerequisiteKeys.values) + [
		noticeMore,
		warningProviderUnavailable, warningProviderCandidatesUnavailable,
		warningUsageUnavailable, warningSessionsUnavailable,
		warningHealthUnavailable, warningStateCloseFailed, warningWorkSignalsUnavailable, warningSubscriptionUnavailable,
		warningSessionsCloseFailed, warningUnknown,
		pickerProviderUnavailable, switchingUnavailable,
		switchNoOptions, switchMenuTitle, switchNow, switchReady,
		switchChooseTarget, switchChooseTargetOne, switchDirect, switchWrapper,
		switchConfirmDirect, switchConfirmWrapper, switchConfirmCredentialDirect,
		switchConfirmCredentialWrapper, switchConfirm, switchCancel,
		switchDismiss, switchInFlight, switchFailed,
		switchFailedDetail, switchIndeterminate, switchIndeterminateDetail,
		switchSucceeded, reasonCredentialMissing, reasonCredentialClientMismatch,
		pickerEntry, pickerCurrentProvider, pickerLastRead, pickerSearch,
		pickerClearSearch, pickerUnavailableCount, pickerInspectTargets, pickerExpanded,
		pickerCollapsed, pickerSelected, pickerCurrent, pickerSwitchTo,
		pickerConfirm, pickerClose, pickerRequested, pickerNoMatches,
		pickerOnlyUnavailable, pickerUnconfirmedDetail, pickerSwitchingTo, pickerReadingRoute,
		reasonWrapperNotConfigured, reasonAlreadySelected, reasonUnknown,
		menuShows, menuSettings, menuCheckForUpdates, menuUpdateAvailable, menuAbout, menuQuit,
		settingsTitle, settingsGroupGeneral, settingsGroupMenuBar,
		settingsLoginItem, settingsLoginItemNote, settingsLoginItemRefused,
		settingsLoginItemApproval, settingsAutomaticUpdate,
		settingsAppUpdates, settingsCheckAutomatically,
		settingsCheckAutomaticallyNote, settingsInstallAutomatically,
		settingsInstallAutomaticallyNote, settingsAppVersion,
		settingsLastChecked, settingsNotChecked,
		settingsAutomaticUpdateNote, settingsGroupLiveUsage, settingsOTel, settingsOTelHint, settingsOTelPrivacy, settingsOTelViewConfiguration, settingsOTelHideConfiguration, settingsOTelPreviewNote, settingsOTelOff, settingsOTelUnknown, settingsOTelUnknownHint, settingsOTelUnconfigured, settingsOTelSetup, settingsOTelReady, settingsOTelCaptureOnly, settingsOTelCaptureHint, settingsOTelDisconnected, settingsOTelMemoriesOff, settingsOTelMemoriesOffHint, settingsOTelMemoriesStopped, settingsOTelMemoriesStoppedHint, settingsOTelNotCounted, settingsOTelNotCountedHint, settingsOTelConsentTitle, settingsOTelConsentFile, settingsOTelConsentBody, settingsOTelWriteAndOn, settingsOTelSelfConfigure, settingsOTelConflict, settingsOTelReceiverOnly, settingsOTelWritten, settingsOTelRefused, settingsOTelSelfConfigured, settingsOTelRemoved, settingsOTelRestoreIncomplete, settingsOTelUserConfigKept,
		settingsMenuBarValue,
		settingsMenuBarValueNote, settingsMenuBarValueCost,
		settingsMenuBarValueTokens, settingsMenuBarValueIcon,
		settingsMenuBarScope, settingsMenuBarScopeNote, settingsMenuBarScopeAll,
		settingsMenuBarScopeFollow,
		originDefaultTitle, originDefaultNote, originDefaultReading, originDefaultReadFailed, originDefaultSaving,
		originDefaultNotSaved, originDefaultReloaded, originDefaultSaved, originDefaultPublicationPending, originUnknown,
		originStillUnknown, originConflict, originNoChange, originReplayed, originInvalidRequest, originPermissionWarning,
		originLockedByManual, originLockedByDefault, originRequestLabel, originActionReadAgain, originActionCheckResult,
		originActionCheckAgain, originActionRetryOriginal, originActionLoadLatest, originManualTitle, originManage,
		originOverridesSummaryUnavailable, originOverridesSummaryNone, originOverridesSummaryCount, originOverridesSummaryCountOne,
		originOverridesSummaryUnmatched, originManualSaving, originManualClearing, originManualNotSaved,
		originManualReloaded, originManualSaved, originManualCleared, originManualPublicationPending,
		originSheetDescription, originSheetCoreUnavailable, originFindTitle, originSessionID, originFind, originFindHelp,
		originNotFound, originLookupUnavailable, originCardClassification, originCardClassificationLabel,
		originChoiceAutomatic, originCountsAs, originDetected, originCountsManual, originCountsDetected,
		originCountsIncludedInWork, originReading, originClassificationUnavailable, originCardNote, originOverridesTitle,
		originOverridesEmpty, originOverridesUnavailable, originUnmatched, originRemove, originRemoveLabel,
		originShowLabel, originPage, originPreviousPage, originNextPage, originDone, originDetectionTitle,
		originDetectionNote, originSourceAvailableVersion, originSourceNotConfigured,
		originSourceVersionUnsupported, originSourceDisabled,  originSourceConfigUnreadable,
		originSourceCoreUnavailable, originSourceReasonUnknown, originCodexOwnership, originCodexRecords, originCodexRecord,
		originCodexReceiverOff, originCodexNoRecords, originCodexReceiverUnknown, originSourcesUnavailable,
		 originSourceNoteCore,
		settingsGroupQuota, settingsQuotaProbe, settingsQuotaProbeHint,
		settingsQuotaClients, settingsQuotaClientsHint,
		settingsQuotaInterval, settingsQuotaIntervalHint,
		settingsQuotaInterval5m, settingsQuotaInterval15m, settingsQuotaInterval30m,
		settingsQuotaStatusline, settingsQuotaStatuslineHint,
		settingsQuotaStatuslineNone, settingsAntigravityStatusline, settingsAntigravityStatuslineHint,
		settingsStatuslineWillChain, settingsStatuslinePreviewUnknown, settingsStatuslineOff,
		settingsStatuslineManaged, settingsStatuslineOtherOwner, settingsStatuslineInactive,
		settingsAntigravityNeedsSelection, settingsAntigravityWriteRefused, settingsAntigravityDisableRefused,
		settingsAntigravityRestoreIncomplete, settingsStatuslineOwnerMismatch, settingsStatuslineConfigChanged,
		settingsAntigravityRouteBlocked, settingsQuotaStatuslineUnconfirmed,
		settingsQuotaStatuslineWriteRefused, settingsQuotaStatuslineRestoreIncomplete,
		settingsQuotaAlerts, settingsQuotaAlertsHint, settingsQuotaThresholds,
		settingsQuotaThreshold75, settingsQuotaThreshold90, settingsQuotaThresholdBoth,
		settingsQuotaResetNotice, settingsQuotaWriteFailed,
		settingsQuotaAlertsNotificationsDenied, settingsQuotaAlertsOpenNotificationSettings,
		notificationQuotaTitle, notificationQuotaThresholdBody, notificationQuotaResetBody,
		notificationQuotaWindowFallback, quotaWindowLabelClaudeAndGPT,
	]
}

/// The locale the surface formats in. Production is the viewer's locale; the
/// acceptance harness pins it so the manual localization checklist can address
/// one language at a time.
enum DesktopLocale {
	static var override: String? {
		#if DEBUG
		// Read the live override without copying the entire process environment
		// for every formatted value in a native view.
		let identifier = getenv("AGENTDECK_TEST_LOCALE").map { String(cString: $0) }
		return identifier == "en" || identifier == "zh-Hans" ? identifier : nil
		#else
		return nil
		#endif
	}

	static var current: Locale {
		guard let override else { return .current }
		return Locale(identifier: override)
	}

	static var bundle: Bundle {
		guard let override else { return .main }
		return localizedBundles[override] ?? .main
	}

	// The shipped resources are immutable; the selected language remains live.
	private static let localizedBundles: [String: Bundle] = {
		var bundles = [String: Bundle]()
		for identifier in ["en", "zh-Hans"] {
			if let path = Bundle.main.path(forResource: identifier, ofType: "lproj"),
				let bundle = Bundle(path: path) { bundles[identifier] = bundle }
		}
		return bundles
	}()
}

/// Resolves one catalog key in the active bundle. The key doubles as the `en`
/// source string, so a missing translation is observable: the lookup returns the
/// key itself, which is what the localization test asserts never happens.
func t(_ key: String) -> String {
	DesktopLocale.bundle.localizedString(forKey: key, value: key, table: nil)
}

func t(_ key: String, _ arguments: any CVarArg...) -> String {
	String(format: t(key), locale: DesktopLocale.current, arguments: arguments)
}

enum PricingMappingHoverCopy {
	static let unconfirmed = "No source confirms the model; these calls are unpriced"
	static let unconfirmedRemainder = "No source confirms the model for the other calls"
	static let experimental = "Experimental model, no published price"

	static let keys = [
		unconfirmed, unconfirmedRemainder, experimental,
		"%lld call priced as %@", "%lld calls priced as %@",
		"%lld call confirmed as %@, which has no catalog price", "%lld calls confirmed as %@, which has no catalog price",
		"%lld call confirmed as %@: %@", "%lld calls confirmed as %@: %@",
		"%lld priced", "%lld without a catalog price", "%lld missing other price components", ", ",
		"Basis: vendor-confirmed model on the %@, %@", "Basis: the model each response reported, for those responses only",
		"%lld more mapping", "%lld more mappings", "MMM d", "MMM d, yyyy", "%@ – %@",
		DesktopPricingMappingScopeV1.channelSeparator, "official %@", "personal subscription", "route", "routes",
	]

	static func lines(_ groups: [DesktopPricingMappingV1], now: Date) -> [String] {
		let ordered = DesktopPricingMappingV1.ordered(groups)
		var lines = ordered.prefix(3).flatMap { group -> [String] in
			let headline = head(group)
			if group.isResponseFact {
				return [headline, t("Basis: the model each response reported, for those responses only")]
			}
			guard let scope = group.scope, let range = dateRange(group, now: now) else { return [headline] }
			return [headline, t("Basis: vendor-confirmed model on the %@, %@", scope.label(localized: t, route: true), range)]
		}
		let more = ordered.count - 3
		if more > 0 {
			lines.append(t(more == 1 ? "%lld more mapping" : "%lld more mappings", Int64(more)))
		}
		return lines
	}

	private static func head(_ group: DesktopPricingMappingV1) -> String {
		let n = group.calls
		if group.pricedCalls == n {
			return t(n == 1 ? "%lld call priced as %@" : "%lld calls priced as %@", n, group.resolvedModel)
		}
		if group.rateMissingCalls == n {
			return t(n == 1 ? "%lld call confirmed as %@, which has no catalog price" : "%lld calls confirmed as %@, which has no catalog price",
				n, group.resolvedModel)
		}
		let counts = [
			(group.pricedCalls, "%lld priced"), (group.rateMissingCalls, "%lld without a catalog price"),
			(group.otherUnpricedCalls, "%lld missing other price components"),
		].compactMap { count, key in count > 0 ? t(key, count) : nil }
		return t(n == 1 ? "%lld call confirmed as %@: %@" : "%lld calls confirmed as %@: %@",
			n, group.resolvedModel, counts.joined(separator: t(", ")))
	}

	private static func dateRange(_ group: DesktopPricingMappingV1, now: Date) -> String? {
		guard let from = group.fromDate, let until = group.untilDate else { return nil }
		var calendar = Calendar(identifier: .gregorian)
		calendar.timeZone = TimeZone(secondsFromGMT: 0)!
		let formatter = DateFormatter()
		formatter.locale = Locale(identifier: "en_US_POSIX")
		formatter.calendar = calendar
		formatter.timeZone = calendar.timeZone
		formatter.dateFormat = "yyyy-MM-dd"
		guard let start = formatter.date(from: from), let end = formatter.date(from: until) else { return nil }
		let year = calendar.component(.year, from: now)
		let withYear = calendar.component(.year, from: start) != year || calendar.component(.year, from: end) != year
		formatter.dateFormat = t(withYear ? "MMM d, yyyy" : "MMM d")
		let first = formatter.string(from: start)
		return from == until ? first : t("%@ – %@", first, formatter.string(from: end))
	}
}

struct PriceFreshnessHealthCopy {
	let cause: String
	let failure: String?
	let next: String
	let effect = t(DesktopCopy.priceHealthEffect)

	init?(check: DesktopHealthCheckV1, now: Date, timeZone: TimeZone) {
		guard check.name == "price_freshness", let reason = check.reason else { return nil }
		let failed = reason == "price_update_failed"
			|| (check.code == "price_catalog_age_unknown" && check.lastUpdateOutcome == "failed")
		let lowerBound = check.ageBasis == "content_lower_bound"
		switch reason {
		case "price_catalog_time_missing":
			cause = t(DesktopCopy.priceHealthMissing)
		case "price_catalog_time_in_future":
			cause = t(lowerBound ? DesktopCopy.priceHealthFutureUnconfirmed : DesktopCopy.priceHealthFutureConfirmed)
		case "price_catalog_stale", "price_catalog_unconfirmed", "price_update_failed":
			let days = check.count ?? 0
			let age: String
			switch (lowerBound, days) {
			case (true, 0): age = t(DesktopCopy.priceHealthUnconfirmedToday)
			case (true, 1): age = t(DesktopCopy.priceHealthUnconfirmedOne)
			case (true, _): age = t(DesktopCopy.priceHealthUnconfirmed, Int64(days))
			case (false, 0): age = t(DesktopCopy.priceHealthConfirmedToday)
			case (false, 1): age = t(DesktopCopy.priceHealthConfirmedOne)
			case (false, _): age = t(DesktopCopy.priceHealthConfirmed, Int64(days))
			}
			cause = t(check.status == "warning" ? DesktopCopy.priceHealthStale : DesktopCopy.priceHealthCurrent, age)
		default:
			return nil
		}
		failure = failed ? Self.failureText(check.lastUpdateAt, now: now, timeZone: timeZone) : nil
		if check.status == "ok" {
			next = t(DesktopCopy.priceHealthRetryCurrent)
		} else if reason == "price_catalog_time_in_future" {
			next = t(failed ? DesktopCopy.priceHealthCheckClockAfterFailure : DesktopCopy.priceHealthCheckClock)
		} else {
			next = t(DesktopCopy.priceHealthUpdate)
		}
	}

	private static func failureText(_ timestamp: String?, now: Date, timeZone: TimeZone) -> String {
		guard let timestamp, let at = DesktopTimestamp.date(from: timestamp) else {
			return t(DesktopCopy.priceHealthFailureNoTime)
		}
		var calendar = Calendar(identifier: .gregorian)
		calendar.timeZone = timeZone
		let sameYear = calendar.isDate(at, equalTo: now, toGranularity: .year)
		let formatter = DateFormatter()
		formatter.locale = Locale(identifier: "en_US_POSIX")
		formatter.calendar = calendar
		formatter.timeZone = timeZone
		formatter.dateFormat = t(sameYear ? DesktopCopy.priceHealthFailureDate : DesktopCopy.priceHealthFailureDateWithYear)
		let zone = timeZone.identifier == "GMT" ? "UTC" : (timeZone.abbreviation(for: at) ?? timeZone.identifier)
		return t(DesktopCopy.priceHealthFailure, "\(formatter.string(from: at)) \(zone)")
	}
}

/// Locale-aware presentation of the decimal strings and counts the wire carries.
/// Cost strings arrive as decimal text and are formatted without changing the
/// value; an inexact total keeps the `≈` the hero explains underneath.
enum DesktopFormat {
	private static let calendarDayParser = CalendarDayParser()

	// Local midnight of a "yyyy-MM-dd" day in the default timezone, as the
	// strict en_US_POSIX DateFormatter returned, without its ICU parse (which
	// clones its formatter on every call and dominated surface rebuilds).
	// Out-of-range fields are rejected rather than rolled over; other widths
	// (such as "2026-2-9") keep the DateFormatter. Serialize timezone updates
	// and reads; the default timezone can change at run time.
	private final class CalendarDayParser: @unchecked Sendable {
		private let lock = NSLock()
		private var calendar: Calendar = {
			var calendar = Calendar(identifier: .gregorian)
			calendar.timeZone = NSTimeZone.default
			return calendar
		}()
		private let formatter: DateFormatter = {
			let formatter = DateFormatter()
			formatter.locale = Locale(identifier: "en_US_POSIX")
			formatter.dateFormat = "yyyy-MM-dd"
			formatter.timeZone = NSTimeZone.default
			return formatter
		}()

		func date(from value: String) -> Date? {
			let digits = Array(value.utf8)
			guard digits.count == 10, digits[4] == 45, digits[7] == 45 else {
				lock.lock()
				defer { lock.unlock() }
				let timezone = NSTimeZone.default
				if formatter.timeZone != timezone { formatter.timeZone = timezone }
				return formatter.date(from: value)
			}
			func number(_ range: Range<Int>) -> Int? {
				var result = 0
				for index in range {
					guard (48 ... 57).contains(digits[index]) else { return nil }
					result = result * 10 + Int(digits[index] - 48)
				}
				return result
			}
			guard let year = number(0 ..< 4), let month = number(5 ..< 7), let day = number(8 ..< 10),
				(1 ... 12).contains(month), (1 ... 31).contains(day)
			else { return nil }
			lock.lock()
			defer { lock.unlock() }
			let timezone = NSTimeZone.default
			if calendar.timeZone != timezone { calendar.timeZone = timezone }
			guard let date = calendar.date(from: DateComponents(year: year, month: month, day: day)) else { return nil }
			let parsed = calendar.dateComponents([.year, .month, .day], from: date)
			guard parsed.year == year, parsed.month == month, parsed.day == day else { return nil }
			return date
		}
	}

	static func count(_ value: Int64) -> String {
		value.formatted(.number.locale(DesktopLocale.current))
	}

	static func percent(_ raw: String?) -> String {
		guard let raw, let value = Double(raw) else { return "—" }
		return (value / 100).formatted(.percent.precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current))
	}

	static func workSignalPercent(_ value: Double?) -> String {
		guard let value else { return "—" }
		return (value / 100).formatted(.percent.precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current))
	}

	static func workSignalCost(_ value: Double?) -> String {
		PanelMoney(value.map { Decimal($0) }, .exact).text
	}

	static func workSignalCount(_ value: Int?) -> String {
		guard let value else { return "—" }
		return value.formatted(.number.locale(DesktopLocale.current))
	}

	static func workSignalDecimal(_ value: Double?) -> String {
		guard let value else { return "—" }
		return value.formatted(.number.precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current))
	}

	static func workSignalDuration(_ seconds: Int?) -> String {
		seconds.map { span(seconds: Int64($0)) } ?? "—"
	}

	static func day(_ value: String) -> String {
		guard let date = timestamp(value) else { return value }
		return date.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day().locale(DesktopLocale.current))
			.replacingOccurrences(of: "日 周", with: "日周")
	}

	static func compactDay(_ value: String) -> String {
		guard let date = timestamp(value) else { return value }
		return date.formatted(.dateTime.month(.abbreviated).day().locale(DesktopLocale.current))
	}

	/// The bare span until a quota window resets, in the vendor's own compact
	/// units (`6d18h`, `2h40m`, `22h`); `spoken` names the units instead.
	/// Whole minutes, and whole hours past a day, always rounded down.
	static func quotaCountdown(seconds: TimeInterval, spoken: Bool = false) -> String {
		let minutes = max(0, Int(seconds / 60))
		let hours = minutes / 60
		if spoken {
			return Duration.seconds(60 * (hours < 24 ? minutes : hours * 60)).formatted(
				.units(allowed: [.days, .hours, .minutes], width: .wide).locale(DesktopLocale.current)
			)
		}
		if minutes < 60 { return "\(minutes)m" }
		if hours < 24 { return minutes % 60 == 0 ? "\(hours)h" : "\(hours)h\(minutes % 60)m" }
		return hours % 24 == 0 ? "\(hours / 24)d" : "\(hours / 24)d\(hours % 24)h"
	}

	/// Time passed in minutes, hours or days, never weeks or months.
	static func ago(_ value: String, now: Date) -> String {
		guard let date = timestamp(value) else { return value }
		let minutes = max(0, Int((now.timeIntervalSince(date) / 60).rounded()))
		let formatter = RelativeDateTimeFormatter()
		formatter.locale = DesktopLocale.current
		formatter.dateTimeStyle = .named
		let passed = switch minutes {
		case 0: DateComponents(second: 0)
		case ..<60: DateComponents(minute: -minutes)
		case ..<1440: DateComponents(hour: -Int((Double(minutes) / 60).rounded()))
		default: DateComponents(day: -Int((Double(minutes) / 1440).rounded()))
		}
		return formatter.localizedString(from: passed)
	}

	/// The wire indexes weekdays from Monday, as the rhythm producer does.
	/// Gregorian symbols start at Sunday, so the index is rotated rather than
	/// the weekday name being translated in the catalog.
	static func weekday(mondayBased index: Int) -> String {
		var calendar = Calendar(identifier: .gregorian)
		calendar.locale = DesktopLocale.current
		let symbols = calendar.shortWeekdaySymbols
		guard index >= 0, index < 7, symbols.count == 7 else { return "—" }
		return symbols[(index + 1) % 7]
	}

	/// `busiest_day` and `quietest_day` arrive as stable lowercase tokens.
	static func weekdayName(_ token: String) -> String {
		let order = ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"]
		guard let index = order.firstIndex(of: token.lowercased()) else { return "—" }
		return weekday(mondayBased: index)
	}

	static func hourWindow(_ hour: Int) -> String {
		var calendar = Calendar(identifier: .gregorian)
		calendar.locale = DesktopLocale.current
		let start = calendar.date(from: DateComponents(year: 2000, month: 1, day: 1, hour: hour)) ?? Date()
		let end = calendar.date(byAdding: .hour, value: 1, to: start) ?? start
		var style = Date.FormatStyle.dateTime.hour().minute().locale(DesktopLocale.current)
		// The zone that placed the instant also names it: the calendar follows the
		// process default, a format style the system zone.
		style.timeZone = calendar.timeZone
		return "\(start.formatted(style))–\(end.formatted(style))"
	}

	static func hour(_ hour: Int) -> String {
		var calendar = Calendar(identifier: .gregorian)
		calendar.locale = DesktopLocale.current
		let start = calendar.date(from: DateComponents(year: 2000, month: 1, day: 1, hour: hour)) ?? Date()
		var style = Date.FormatStyle.dateTime.hour().locale(DesktopLocale.current)
		style.timeZone = calendar.timeZone
		return start.formatted(style)
	}

	static func timestamp(_ value: String) -> Date? {
		// Calendar buckets are dates, not timestamps. Avoid constructing the
		// timestamp fallback formatters for every day in the rhythm calendar.
		let isCalendarDay = value.utf8.count == 10 && value.utf8.enumerated().allSatisfy { index, byte in
			index == 4 || index == 7 ? byte == 45 : (48 ... 57).contains(byte)
		}
		if !isCalendarDay, let parsed = DesktopTimestamp.date(from: value) { return parsed }
		return calendarDayParser.date(from: value)
	}
}
