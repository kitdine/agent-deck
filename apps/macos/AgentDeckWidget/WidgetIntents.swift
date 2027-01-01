import AppIntents

enum WidgetClient: String, AppEnum, CaseIterable, Codable, Sendable {
	case all
	case codex
	case claude
	case antigravity
	case opencode

	static let typeDisplayRepresentation = TypeDisplayRepresentation(name: "Client")
	static let caseDisplayRepresentations: [Self: DisplayRepresentation] = [
		.all: "All clients",
		.codex: "Codex",
		.claude: "Claude",
		.antigravity: "Antigravity",
		.opencode: "OpenCode",
	]
}

enum WidgetPeriod: String, AppEnum, CaseIterable, Codable, Sendable {
	case today
	case sevenDays = "7d"
	case thirtyDays = "30d"

	static let typeDisplayRepresentation = TypeDisplayRepresentation(name: "Period")
	static let caseDisplayRepresentations: [Self: DisplayRepresentation] = [
		.today: "Today",
		.sevenDays: "7 days",
		.thirtyDays: "30 days",
	]
}

struct ClientPeriodWidgetIntent: WidgetConfigurationIntent {
	static let title: LocalizedStringResource = "AgentDeck usage"
	static let description = IntentDescription("Choose the client and period shown by this widget.")

	@Parameter(title: "Client", default: .all) var client: WidgetClient?
	@Parameter(title: "Period", default: .today) var period: WidgetPeriod?

	init() {
		client = .all
		period = .today
	}
}

struct ClientWidgetIntent: WidgetConfigurationIntent {
	static let title: LocalizedStringResource = "AgentDeck usage"
	static let description = IntentDescription("Choose the client shown by this widget.")

	@Parameter(title: "Client", default: .all) var client: WidgetClient?

	init() {
		client = .all
	}
}

struct ClientComparisonWidgetIntent: WidgetConfigurationIntent {
	static let title: LocalizedStringResource = "Client comparison"
	static let description = IntentDescription("Compare usage across Codex, Claude, and Antigravity.")

	@Parameter(title: "Period", default: .today) var period: WidgetPeriod

	init() {
		period = .today
	}
}

enum QuotaWidgetClient: String, AppEnum, CaseIterable, Codable, Sendable {
	case none
	case codex
	case claude
	case antigravity
	case unrecognized

	// An installed configuration may carry a value this version cannot show.
	// Keep that slot distinct from a missing parameter on an older install.
	init?(rawValue: String) {
		self = switch rawValue {
		case "none": .none
		case "codex": .codex
		case "claude": .claude
		case "antigravity": .antigravity
		default: .unrecognized
		}
	}

	static let allCases: [Self] = [.codex, .claude, .antigravity]
	static let typeDisplayRepresentation = TypeDisplayRepresentation(name: "Client")
	static let caseDisplayRepresentations: [Self: DisplayRepresentation] = [
		.codex: "Codex",
		.claude: "Claude",
		.antigravity: "Antigravity",
	]

	var widgetClient: WidgetClient? { WidgetClient(rawValue: rawValue) }
}

enum QuotaWidgetSecondaryClient: String, AppEnum, CaseIterable, Codable, Sendable {
	case none
	case codex
	case claude
	case antigravity
	case unrecognized

	init?(rawValue: String) {
		self = switch rawValue {
		case "none": .none
		case "codex": .codex
		case "claude": .claude
		case "antigravity": .antigravity
		default: .unrecognized
		}
	}

	static let allCases: [Self] = [.codex, .claude, .antigravity]
	static let typeDisplayRepresentation = TypeDisplayRepresentation(name: "Second client")
	static let caseDisplayRepresentations: [Self: DisplayRepresentation] = [
		.codex: "Codex",
		.claude: "Claude",
		.antigravity: "Antigravity",
	]

	var widgetClient: WidgetClient? { WidgetClient(rawValue: rawValue) }
}

struct QuotaWidgetIntent: WidgetConfigurationIntent {
	static let title: LocalizedStringResource = "AgentDeck quota"
	static let description = IntentDescription("Choose the clients shown by this widget.")

	@Parameter(title: "Client", default: .codex, supportedValues: [.codex, .claude, .antigravity])
	var client: QuotaWidgetClient?
	@Parameter(title: "Second client", default: .claude, supportedValues: [.codex, .claude, .antigravity])
	var secondClient: QuotaWidgetSecondaryClient?

	init() {
		client = .codex
		secondClient = .claude
	}
}
