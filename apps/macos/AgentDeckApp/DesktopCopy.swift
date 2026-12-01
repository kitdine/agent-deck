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
	static let schemaSignalFooter = "Unavailable · app is older"
	static let schemaSignalSwitchUnavailable = "Switching is unavailable while AgentDeck is older than its database"
	static let badgedSchemaSignal = "AgentDeck — older than its database"
	static let schemaSignalHookDropped = "%1$lld Hook deliveries were dropped while this AgentDeck could not open its database"

	// Surface and qualifier copy.
	static let loading = "Loading…"
	static let scanWaiting = "Waiting for current scan"
	static let scanChecking = "Checking source files"
	static let scanImporting = "Importing"
	static let scanStatistics = "Calculating statistics"
	static let scanFinished = "Scan finished"
	static let scanUsageProgress = "Usage %1$lld/%2$lld committed"
	static let scanSessionProgress = "Sessions %1$lld/%2$lld committed"
	static let scanSkipped = "%lld skipped"
	static let offline = "Cannot reach the AgentDeck helper"
	static let failing = "Data could not be read"
	static let partial = "Some data unavailable"
	static let emptyToday = "No local activity today"
	static let emptySnapshot = "No activity in this snapshot"
	static let freshnessUpdated = "Updated %@"
	static let freshnessLastUpdated = "Last updated %@"
	static let retry = "Retry"
	static let refreshNow = "Refresh now"
	static let refreshTimedOut = "Refresh timed out; showing the previous snapshot"
	static let refreshAction = "Refresh"
	static let refreshingAction = "Refreshing…"
	static let updatedAction = "Updated"
	static let refreshFailedAction = "Refresh failed. Retry"
	static let refreshFailedShowingPrevious = "Refresh failed · showing previous data"
	static let firstRefreshFailed = "First refresh failed · no data is available yet"
	static let firstRefreshEmpty = "No data available yet"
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
	static let pricingAPI = "API equivalent"
	static let pricingKnown = "Known API cost"
	static let pricingReference = "API reference"
	static let pricingUnavailable = "Cost unavailable"
	static let pricingProviderEstimate = "Provider estimate"
	static let pricingKnownEstimate = "Known provider estimate"
	static let pricingSeeDiagnostics = "See pricing diagnostics"
	static let pricingGuardianCoverage = "Codex approval review usage may be missing"
	static let pricingExecutionTiers = "Execution tiers"
	static let pricingUnknownTier = "Unknown tier"
	static let pricingContextAssumed = "Request-level context assumed"
	static let pricingTTLAssumed = "%@ cache writes assumed"
	static let pricingTierAssumed = "%@ tier assumed"
	static let pricingRequestedTier = "%@ requested tier assumed"
	static let pricingAsOf = "Prices as of %@"
	static let pricingLegacyCatalog = "Legacy catalog"
	static let pricingReferenceSubset = "Reference subset"
	static let pricingEffectiveFrom = "From %@"
	static let pricingEffectiveUntil = "Until %@ (exclusive)"
	static let pricingReasonModel = "Model unresolved"
	static let pricingReasonHistorical = "Historical tariff unavailable"
	static let pricingReasonBoundary = "Effective boundary unverified"
	static let pricingReasonTier = "Executed tier unverified"
	static let pricingReasonContext = "Context pricing scope unverified"
	static let pricingReasonInvocation = "Invocation boundary unverified"
	static let pricingReasonTTL = "Cache write TTL unverified"
	static let pricingReasonUnmetered = "Component not metered"
	static let pricingReasonCounts = "Conflicting token counts"
	static let pricingReasonRoute = "Billing path unverified"
	static let pricingReasonActivity = "Activity unverified"
	static let pricingReasonConflict = "Conflicting price rules"
	static let pricingReasonSelector = "Pricing conditions unverified"
	static let costIncomplete = "Cost incomplete · %lld unpriced"
	static let costIncompleteAttribution = "Cost incomplete · attribution unavailable"
	static let heroCounts = "%1$lld events · %2$lld sessions · %3$lld projects"
	static let heroCountsUnknownProjects = "%1$lld events · %2$lld sessions · — projects"
	static let sourceCoveragePartial = "Collected usage · source coverage is partial"
	static let sourceCoverageUnknown = "Stored usage · source coverage is unknown"
	static let sourceUpdatePending = "Stored usage · source updates are pending"

	// Panels.
	static let panelUsage = "Usage"
	static let panelBreakdown = "Breakdown"
	static let panelAttribution = "Attribution"
	static let panelSessions = "Sessions"
	static let panelUnavailableMark = "%@ · data unavailable"
	static let sectionUnavailable = "Section could not be read this refresh"

	static let trendTitle = "Trend"
	static let trendWindow = "Last %lld days"
	static let trendHours = "24 hours"
	static let trendEvents = "%lld events"
	static let trendNow = "Now"
	static let chipAveragePerDay = "AVG / DAY"
	static let chipPeak = "PEAK"
	static let chipCacheHit = "CACHE HIT"
	static let chipPriciestHour = "PRICIEST HOUR"
	static let chipEvents = "EVENTS"
	static let notCapturedYet = "Not captured yet"

	static let modelsTitle = "Models"
	static let modelsEmpty = "No models in this period"
	static let tokenMixTitle = "Token mix"
	static let tokenMixNote = "cache write is billed"
	static let tokenInput = "Input"
	static let tokenOutput = "Output"
	static let tokenCacheRead = "Cache read"
	static let tokenCacheWrite = "Cache write"
	static let perClientTitle = "Client subtotals"

	static let qualityTitle = "Attribution quality"
	static let qualityDeterminable = "Determinable"
	static let qualityInferred = "Inferred"
	static let qualityUnattributed = "Unattributed"
	static let qualityAllProviders = "All providers"
	static let qualityByProvider = "By provider"
	static let pricingTitle = "Pricing coverage"
	static let pricingPriced = "%1$lld / %2$lld priced"
	static let pricingUnpriced = "Unpriced: %@"

	static let sessionsCount = "Session count"
	static let sessionsAverage = "Avg length"
	static let sessionsTotalTime = "Total time"
	static let sessionsMedian = "Median length"
	static let sessionsProjects = "Projects"
	static let sessionsProjectRows = "By project"
	static let sessionsRecent = "Recent sessions"
	static let sessionsEmpty = "No sessions in this period"
	static let sessionsProjectUnnamed = "No project"
	/// Labels the helper gives projects that are not a directory.
	static let sessionProjectLabels = [
		originCodexName, "Claude background", "Temporary folders", "Home folder", "Codex chats", "Claude chats",
	]
	static func projectLabel(_ label: String?) -> String {
		guard let label else { return t(sessionsProjectUnnamed) }
		return sessionProjectLabels.contains(label) ? t(label) : label
	}
	static let sessionsProjectCount = "%lld sessions"
	static let sessionsSignals = "Work signals"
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
	static let sessionScopeNote = "Affects sessions and work analysis only. Session counts come from the session index; work analysis may include usage not linked to an indexed session. Usage and costs include all sessions."
	static let sessionScopeUsageOverview = "Usage overview: all sessions · unaffected by session scope"
	// Aliases of keys already in the inventory: one catalog key, one entry.
	static let sessionScopeAllClients = settingsMenuBarScopeAll
	static let sessionScopeSessions = panelSessions
	static let sessionOriginUnavailable = quotaUnavailable
	static let sessionOriginCopied = healthCopied
	static let sessionScopeUnknownIncluded = "Includes %lld sessions with unknown origin."
	static let sessionScopeUnknownUnavailable = "Unknown-origin count unavailable."
	static let sessionScopeEmpty = "No sessions in this selection. Try All or another period."
	static let sessionScopePartial = "Some origin metadata is missing; unknown sessions remain visible."
	static let sessionScopeStale = "Showing last successful data; classification update pending."
	static let sessionScopeLoading = "Loading %1$@; still showing previous %2$@ data."
	static let sessionScopeLoadingFirst = "Loading %@…"
	static let sessionScopeFailed = "%1$@ could not load; previous %2$@ data retained."
	static let sessionScopeRetry = "Retry %@"
	static let sessionScopeUnavailable = "Session data unavailable; counts cannot be reported."
	static let sessionScopeUnavailableHint = "Retry using Refresh above; existing scan behavior is unchanged."
	static let sessionScopeOverride = "Includes a user override; automatic classification retained."
	static let sessionScopeSourceUnavailable = "Origin metadata unavailable. Sessions remain in Work. User overrides remain effective."
	static let sessionScopeInputMismatch = "Source generation mismatch; stale origin does not hide sessions."
	static let sessionScopeLegacy = "Scope projection missing; session scope unavailable."
	static let sessionScopeLegacyHint = "Legacy all-session totals cannot be used as Work counts. Update AgentDeck, then refresh."
	static let sessionScopeDefaultUnknown = "Default session scope is unconfirmed; session view unavailable."
	static let sessionScopeDefaultUnknownHint = "Open Settings (⌘,) to read the saved value. No Work default or counts are assumed."
	static let sessionScopeSnapshotTime = "Session snapshot: %@"
	static let sessionScopeKnownDuration = "Known duration"
	static let sessionScopeMissingDuration = "%lld session durations unknown, not zero."
	static let sessionScopeNoMatches = "No matching sessions"
	static let sessionScopeProjectsNote = "Projects are distinct within the selection; Work and Auxiliary may overlap."
	static let sessionScopeAnnouncement = "%1$@ · %2$lld sessions"
	static let sessionOriginBack = "Back to sessions"
	static let sessionOriginEffective = "Effective origin"
	static let sessionOriginAutomatic = "Automatic origin"
	static let sessionOriginReason = "Reason"
	static let sessionOriginRuleVersion = "Rule version"
	static let sessionOriginOverride = "Override"
	static let sessionOriginOverrideRevision = "Override revision"
	static let sessionOriginUserOverrideSuffix = " (user override)"
	static let sessionOriginOverrideSuffix = " (override)"
	static let sessionOriginOverrideApplied = "Applied · %@"
	static let sessionOriginOverrideUnmatched = "Not applied · binding unmatched · %@"
	static let sessionOriginOverrideNone = "None"
	static let sessionOriginReadOnly = "Use the CLI to inspect or correct origin; this panel is read only."
	static let sessionOriginCopyCommand = "Copy inspect command"
	static let sessionOriginCopyFailed = "Copy failed; select the command above to copy manually."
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
	static let rhythmScope = "Last 30 days · not affected by the filters above"
	static let rhythmActive = "ACTIVE DAYS"
	static let rhythmBusiest = "BUSIEST DAY"
	static let rhythmQuietest = "QUIETEST DAY"
	static let rhythmPeakWindow = "PEAK WINDOW"
	static let rhythmHourOfWeek = "Hour of week"
	static let rhythmActiveNote = "days with tokens"
	static let rhythmBusiestNote = "most tokens"
	static let rhythmQuietestNote = "fewest tokens"
	static let rhythmPeakNote = "%@ · most tokens"
	static let rhythmActiveValue = "%1$lld / %2$lld"
	static let rhythmCell = "%1$@ %2$@"
	static let calendarTitle = "Last 90 days"

	// Notice strip and health detail.
	static let healthNotice = "%lld checks not passing"
	static let healthPassed = "%lld checks passed"
	static let healthTitle = "Health"
	static let healthBack = "Back"
	static let healthSource = "These checks come from agentdeck doctor."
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
		"price_provenance": "Price provenance",
		"unpriced_models": "Unpriced models",
		"telemetry": "Some usage is not recorded",
		"launchservices": "App registration",
	]
	static let healthNoticeStateLive = "AgentDeck state is busy"
	static let healthNoticeScanLive = "AgentDeck scan is running"
	static let healthNoticeLegacy = "Legacy lock needs confirmation"
	static let healthNoticeOwnerUnknown = "Lock ownership is unknown"
	static let healthNoticeStale = "Extension inventory is out of date"
	static let healthNoticeIncomplete = "Inventory updated, but its scan fingerprint did not"
	static let healthCauseStateLive = "Another AgentDeck state operation is still running."
	static let healthCauseScanLive = "Another AgentDeck scan is still running."
	static let healthEffectStale = "Updates only AgentDeck's derived extension inventory and scan fingerprint; client configuration and installed extensions stay unchanged."
	static let healthEffectIncomplete = "Client configuration did not change, and inventory was not rolled back."
	// Installation diagnostics put these classifications in code; reason holds
	// the installation cause or affected client list, not a copy lookup key.
	static let healthCodeCauseKeys: [String: String] = [
		"not_installed": "This copy is not installed; isolated state is in use.",
		"managed_command_owner_mismatch": "The Hook command belongs to another AgentDeck installation.",
		"launchservices_conflict": "macOS also has another build of AgentDeck registered, usually a development or backup copy.",
		"launchservices_stale": "macOS still has an AgentDeck copy registered that no longer exists.",
		"launchservices_unknown": "The app registration could not be fully read.",
	]
	// Location and reason of session files the last scan could not read.
	static let healthSourceLocation = "Other session folder"
	static let healthSourceLocationKeys: [String: String] = [
		"codex_active": "Codex sessions folder", "codex_archive": "Codex archived sessions folder",
		"claude_project": "Claude projects folder",
	]
	static let healthSourceReason = "The file could not be read."
	static let healthSourceReasonKeys: [String: String] = [
		"rollout_invalid": "The file is damaged.",
		"rollout_truncated_or_empty": "The file is incomplete or empty.",
		"rollout_limit_exceeded": "The file exceeds the size limit.",
		"source_permission_denied": "AgentDeck has no permission to read it.",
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
	static let warningHealthUnavailable = "Health checks could not be run"
	static let warningStateCloseFailed = "AgentDeck state did not close cleanly"
	static let warningSessionsCloseFailed = "The session index did not close cleanly"
	static let warningUnknown = "Unrecognized warning · %@"

	// Footer and provider switching.
	static let footerProviders = "Providers"
	static let footerProviderUnavailable = "Provider unavailable"
	static let switchingUnavailable = "Switching unavailable"
	static let switchNoOptions = "No available switches"
	static let switchMenuTitle = "Switch provider"
	static let switchNow = "NOW"
	static let switchReady = "Available"
	static let switchChooseTarget = "%lld targets"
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
	static let switchOptionBlocked = "Switch in progress"
	static let switchFailed = "Switch failed · %@"
	static let switchFailedDetail = "The switch did not complete. AgentDeck state is unchanged as far as the helper reported."
	static let switchIndeterminate = "The switch result could not be confirmed"
	static let switchIndeterminateDetail = "AgentDeck is refreshing to find out what the current route is."
	static let switchSucceeded = "Switched %1$@ to %2$@"
	static let reasonCredentialMissing = "No credential available"
	static let reasonCredentialClientMismatch = "Credential is not bound to this client"
	static let reasonWrapperNotConfigured = "No wrapper configured"
	static let reasonAlreadySelected = "Already selected"
	static let reasonUnknown = "Unavailable · %@"

	// Menu-bar item menu.
	static let menuShows = "Menu bar shows"
	static let menuSettings = "Settings…"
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
		"Only for clients whose provider is official. Invokes your already-signed-in client command; reads no credential"
	static let settingsQuotaClients = "Clients"
	static let settingsQuotaClientsHint = "Choose which signed-in clients AgentDeck may read; at least one stays selected"
	static let settingsQuotaInterval = "Read interval"
	static let settingsQuotaIntervalHint =
		"A manual refresh reads quota with the snapshot; background refresh keeps this separate, slower interval"
	static let settingsQuotaInterval5m = "5m"
	static let settingsQuotaInterval15m = "15m"
	static let settingsQuotaInterval30m = "30m"
	static let settingsQuotaStatusline = "Enable the Claude status-line route"
	static let settingsQuotaStatuslineHint =
		"Writes statusLine into ~/.claude/settings.json and chains your existing command; turning it off restores the previous configuration"
	static let settingsQuotaStatuslineChained = "Will chain: %@"
	static let settingsQuotaStatuslineNone = "No statusLine is currently configured"
	static let settingsQuotaStatuslineWriteRefused =
		"Could not write ~/.claude/settings.json, so the switch stayed off. Check the file's permissions, then turn it on again to retry."
	static let settingsQuotaStatuslineRestoreIncomplete =
		"AgentDeck's statusLine was removed, but the previous value had changed in the meantime and was not restored. Check ~/.claude/settings.json by hand."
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
	static let quotaShowCreditDetails = "Show reset credit details"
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
	static let quotaCreditGranted = "granted %@"
	static let quotaCreditExpires = "expires in %@"
	static let quotaCreditAvailable = switchReady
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
		schemaSignalNotice, schemaSignalCause, schemaSignalRecovery, schemaSignalSectionUnavailable, schemaSignalFooter, schemaSignalSwitchUnavailable, badgedSchemaSignal, schemaSignalHookDropped,
		loading, scanWaiting, scanChecking, scanImporting, scanStatistics, scanFinished,
		scanUsageProgress, scanSessionProgress, scanSkipped,
		offline, failing, partial, emptyToday, emptySnapshot,
		freshnessUpdated, freshnessLastUpdated, retry, refreshNow, refreshTimedOut,
		refreshAction, refreshingAction, updatedAction, refreshFailedAction,
		refreshFailedShowingPrevious, firstRefreshFailed, firstRefreshEmpty, widgetPublicationFailed, appName,
		badgedOffline, badgedFailing, qualifierList,
		clientFilter, periodFilter, clientAll, periodToday, period7d, period30d,
		pricingAPI, pricingKnown, pricingReference, pricingUnavailable,
		pricingProviderEstimate, pricingKnownEstimate, pricingSeeDiagnostics, pricingGuardianCoverage, pricingExecutionTiers,
		pricingUnknownTier, pricingContextAssumed, pricingTTLAssumed, pricingTierAssumed,
		pricingRequestedTier, pricingAsOf, pricingLegacyCatalog, pricingReferenceSubset,
		pricingEffectiveFrom, pricingEffectiveUntil, pricingReasonModel, pricingReasonHistorical,
		pricingReasonBoundary, pricingReasonTier, pricingReasonContext, pricingReasonInvocation,
		pricingReasonTTL, pricingReasonUnmetered, pricingReasonCounts, pricingReasonRoute,
		pricingReasonActivity, pricingReasonConflict, pricingReasonSelector,
		costIncomplete, costIncompleteAttribution, heroCounts, heroCountsUnknownProjects,
		sourceCoveragePartial, sourceCoverageUnknown, sourceUpdatePending,
		panelQuota, panelUsage, panelBreakdown, panelAttribution, panelSessions,
		quotaNotRead, quotaNotApplicable, quotaUnavailable,
		quotaAttributionUnconfirmed, quotaNoWindows, quotaPlan, quotaOfficialResets,
		quotaShowCreditDetails,
		quotaLocallyObservedReset, quotaLeft, quotaWindowDays, quotaWindowHours,
		quotaResetsIn, quotaResetsNow, quotaObservedAt, quotaJustRead, quotaStale, quotaReasonNotReported, quotaReasonNotOfficial,
		quotaReasonNeverProbed, quotaReasonProbeFailed, quotaReasonParseFailed,
		quotaReasonNotConsented, quotaReasonProbeDisabled, quotaCreditGranted, quotaCreditExpires, quotaCreditUsed, quotaCreditExpired,
		quotaSourceCodexAppServer, quotaSourceClaudeStatusLine, quotaSourceClaudeUsageProse, quotaSourceClaudeLocalCache,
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
		trendTitle, trendWindow, trendHours, trendEvents, trendNow,
		chipAveragePerDay, chipPeak, chipCacheHit,
		chipPriciestHour, chipEvents, notCapturedYet,
		modelsTitle, modelsEmpty, tokenMixTitle, tokenMixNote, tokenInput,
		tokenOutput, tokenCacheRead, tokenCacheWrite, perClientTitle,
		qualityTitle, qualityDeterminable, qualityInferred, qualityUnattributed,
		qualityAllProviders, qualityByProvider, pricingTitle, pricingPriced,
		pricingUnpriced,
		sessionsCount, sessionsAverage, sessionsTotalTime, sessionsMedian, sessionsProjects,
		sessionsProjectRows, sessionsRecent, sessionsEmpty,
		sessionsProjectUnnamed, sessionsProjectCount, sessionsSignals,
		sessionsActivity, sessionsWorkflow, sessionsTooling, sessionsPendingHint,
		sessionsActivityCoding, sessionsActivityDebugging,
		sessionsActivityConversation, sessionsActivityDelegation,
		sessionsFirstEdit, sessionsFilesTouched, sessionsRetries,
		sessionsRetriesNote, sessionsEditsPerSession, sessionsMetricMedian,
		sessionsTopFile, sessionsToolCalls, sessionsTopMCPServer,
		sessionsToolBash, sessionsToolRead, sessionsToolEdit, sessionsToolMCP,
		sessionsToolOther, sessionsSubFeature, sessionsSubRefactoring,
		sessionsSubTesting, sessionsSubMaintenance, sessionsSubInvestigation,
		sessionsSubRepair, sessionsSubExploration, sessionsSubBrainstorming,
		sessionsSubPlanning, sessionsSubagent, sessionsSubWorkflow,
		sessionScopeTitle, sessionScopeWork, sessionScopeAuxiliary, sessionClassUnknown,
		sessionScopeNote, sessionScopeUsageOverview,
		sessionScopeUnknownIncluded, sessionScopeUnknownUnavailable, sessionScopeEmpty,
		sessionScopePartial, sessionScopeStale, sessionScopeLoading, sessionScopeLoadingFirst,
		sessionScopeFailed, sessionScopeRetry, sessionScopeUnavailable, sessionScopeUnavailableHint,
		sessionScopeOverride, sessionScopeSourceUnavailable, sessionScopeInputMismatch,
		sessionScopeLegacy, sessionScopeLegacyHint, sessionScopeDefaultUnknown,
		sessionScopeDefaultUnknownHint, sessionScopeSnapshotTime,
		sessionScopeKnownDuration, sessionScopeMissingDuration, sessionScopeNoMatches,
		sessionScopeProjectsNote, sessionScopeAnnouncement, sessionOriginBack,
		sessionReasonDefaultWork, originTUIInference, originExecDefault, sessionOriginEffective, sessionOriginAutomatic, sessionOriginReason,
		sessionOriginRuleVersion, sessionOriginOverride, sessionOriginOverrideRevision,
		sessionOriginUserOverrideSuffix, sessionOriginOverrideSuffix,
		sessionOriginOverrideApplied, sessionOriginOverrideUnmatched, sessionOriginOverrideNone,
		sessionOriginReadOnly, sessionOriginCopyCommand,
		sessionOriginCopyFailed, sessionReasonMaintenance, sessionReasonMetadataMissing,
		sessionReasonTaskChild, sessionReasonConflicting, sessionReasonSourceUnavailable,
		sessionReasonRuleUnsupported, sessionReasonInputMismatch, sessionReasonUnknown,
		rhythmTitle, rhythmScope, rhythmActive, rhythmBusiest, rhythmQuietest,
		rhythmPeakWindow, rhythmHourOfWeek, rhythmActiveNote, rhythmBusiestNote,
		rhythmQuietestNote, rhythmPeakNote, rhythmActiveValue, rhythmCell, calendarTitle,
		healthNotice, healthPassed, healthTitle, healthBack, healthSource, healthStatusOK,
		healthStatusWarning, healthStatusFailed, healthCopyRecovery, healthCopied,
		healthCopySync, healthCopyDiagnostic, healthCopySafety,
		healthUnknownCheck, healthAffectedCount,
		healthNoticeStateLive, healthNoticeScanLive, healthNoticeLegacy, healthNoticeOwnerUnknown,
		healthNoticeStale, healthNoticeIncomplete, healthCauseStateLive, healthCauseScanLive,
		healthEffectStale, healthEffectIncomplete,
		healthSourceLocation, healthSourceReason,
	] + Array(healthSourceLocationKeys.values) + Array(healthSourceReasonKeys.values)
		+ sessionProjectLabels + Array(healthCheckNameKeys.values) + Array(healthCodeCauseKeys.values) + Array(healthReasonKeys.values) + Array(healthCauseKeys.values) + Array(healthNextKeys.values) + Array(healthPrerequisiteKeys.values) + [
		noticeMore,
		warningProviderUnavailable, warningProviderCandidatesUnavailable,
		warningUsageUnavailable, warningSessionsUnavailable,
		warningHealthUnavailable, warningStateCloseFailed,
		warningSessionsCloseFailed, warningUnknown,
		footerProviders, footerProviderUnavailable, switchingUnavailable,
		switchNoOptions, switchMenuTitle, switchNow, switchReady,
		switchChooseTarget, switchDirect, switchWrapper,
		switchConfirmDirect, switchConfirmWrapper, switchConfirmCredentialDirect,
		switchConfirmCredentialWrapper, switchConfirm, switchCancel,
		switchDismiss, switchInFlight, switchOptionBlocked, switchFailed,
		switchFailedDetail, switchIndeterminate, switchIndeterminateDetail,
		switchSucceeded, reasonCredentialMissing, reasonCredentialClientMismatch,
		reasonWrapperNotConfigured, reasonAlreadySelected, reasonUnknown,
		menuShows, menuSettings, menuAbout, menuQuit,
		settingsTitle, settingsGroupGeneral, settingsGroupMenuBar,
		settingsLoginItem, settingsLoginItemNote, settingsLoginItemRefused,
		settingsLoginItemApproval, settingsAutomaticUpdate,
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
		originOverridesSummaryUnavailable, originOverridesSummaryNone, originOverridesSummaryCount,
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
		originSourceCoreUnavailable, originSourceReasonUnknown, originCodexOwnership, originCodexRecords,
		originCodexReceiverOff, originCodexNoRecords, originCodexReceiverUnknown, originSourcesUnavailable,
		 originSourceNoteCore,
		settingsGroupQuota, settingsQuotaProbe, settingsQuotaProbeHint,
		settingsQuotaClients, settingsQuotaClientsHint,
		settingsQuotaInterval, settingsQuotaIntervalHint,
		settingsQuotaInterval5m, settingsQuotaInterval15m, settingsQuotaInterval30m,
		settingsQuotaStatusline, settingsQuotaStatuslineHint,
		settingsQuotaStatuslineChained, settingsQuotaStatuslineNone,
		settingsQuotaStatuslineWriteRefused, settingsQuotaStatuslineRestoreIncomplete,
		settingsQuotaAlerts, settingsQuotaAlertsHint, settingsQuotaThresholds,
		settingsQuotaThreshold75, settingsQuotaThreshold90, settingsQuotaThresholdBoth,
		settingsQuotaResetNotice, settingsQuotaWriteFailed,
		settingsQuotaAlertsNotificationsDenied, settingsQuotaAlertsOpenNotificationSettings,
		notificationQuotaTitle, notificationQuotaThresholdBody, notificationQuotaResetBody,
		notificationQuotaWindowFallback,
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

	static func cost(_ raw: String?, known: String, approximate: Bool) -> String {
		let value = raw ?? known
		guard let decimal = Decimal(string: value, locale: Locale(identifier: "en_US_POSIX")) else {
			return value
		}
		let rendered = decimal.formatted(.currency(code: "USD").locale(DesktopLocale.current))
		return approximate ? "≈\(rendered)" : rendered
	}

	static func tokens(_ value: Int64) -> String {
		value.formatted(.number.notation(.compactName).locale(DesktopLocale.current))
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
		guard let value else { return "—" }
		return value.formatted(.currency(code: "USD").precision(.fractionLength(2)).locale(DesktopLocale.current))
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
		guard let seconds else { return "—" }
		return Duration.seconds(max(0, seconds)).formatted(
			.units(allowed: [.hours, .minutes], width: .narrow).locale(DesktopLocale.current)
		)
	}

	static func decimalCompact(_ raw: String) -> String {
		guard let value = Double(raw) else { return raw }
		return value.formatted(.number.notation(.compactName).precision(.fractionLength(0 ... 1)).locale(DesktopLocale.current))
	}

	static func duration(_ seconds: Int64) -> String {
		guard seconds > 0 else { return "—" }
		return Duration.seconds(seconds).formatted(
			.units(allowed: [.hours, .minutes], width: .narrow).locale(DesktopLocale.current)
		)
	}

	static func day(_ value: String) -> String {
		guard let date = timestamp(value) else { return value }
		return date.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day().locale(DesktopLocale.current))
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

	static func relative(_ value: String, now: Date = Date()) -> String {
		guard let date = timestamp(value) else { return value }
		return date.formatted(.relative(presentation: .named).locale(DesktopLocale.current))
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
		let style = Date.FormatStyle.dateTime.hour().minute().locale(DesktopLocale.current)
		return "\(start.formatted(style))–\(end.formatted(style))"
	}

	static func hour(_ hour: Int) -> String {
		var calendar = Calendar(identifier: .gregorian)
		calendar.locale = DesktopLocale.current
		let start = calendar.date(from: DateComponents(year: 2000, month: 1, day: 1, hour: hour)) ?? Date()
		return start.formatted(.dateTime.hour().locale(DesktopLocale.current))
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
