import AgentDeckShared
import Foundation

struct ProviderSwitchPickerModel {
	enum Client: String, CaseIterable, Sendable {
		case codex, claude

		var label: String { DesktopPresentationModelV1.clientDisplayLabel(rawValue) }
	}

	enum Filter: CaseIterable {
		case available, all
	}

	struct Group: Identifiable {
		let provider: String
		let options: [DesktopProviderSwitchOptionV1]
		let readyOptions: [DesktopProviderSwitchOptionV1]

		init(provider: String, options: [DesktopProviderSwitchOptionV1]) {
			self.provider = provider
			self.options = options
			self.readyOptions = options.filter(\.ready)
		}

		var id: String { provider }
		var directOption: DesktopProviderSwitchOptionV1? { readyOptions.count == 1 ? readyOptions.first : nil }

		var disclosedOptions: [DesktopProviderSwitchOptionV1] {
			if directOption != nil { return options.filter { !$0.ready } }
			return options.count > 1 ? options : []
		}
	}

	struct Results {
		let available: [Group]
		let unavailable: [Group]

		var allCount: Int { available.count + unavailable.count }
	}

	let client: Client
	let currentRoute: DesktopProviderRouteV1?
	let groups: [Group]
	let operation: SwitchControllerState
	let confirmingTarget: ProviderSwitchTarget?
	let hasSnapshot: Bool
	let hasSchemaSignal: Bool
	let isLastRead: Bool
	let refreshFailure: String?

	init(
		client: Client,
		provider: DesktopProviderSnapshotV1?,
		operation: SwitchControllerState = .idle,
		pendingConfirmation: ProviderSwitchTarget? = nil,
		hasSchemaSignal: Bool = false,
		isLastRead: Bool = false,
		refreshFailure: String? = nil
	) {
		self.client = client
		let currentRoute = provider?.routes.first { $0.client == client.rawValue }
		self.currentRoute = currentRoute
		self.operation = operation
		self.confirmingTarget = operation == .idle && pendingConfirmation?.client == client.rawValue ? pendingConfirmation : nil
		self.hasSnapshot = provider != nil
		self.hasSchemaSignal = hasSchemaSignal
		self.isLastRead = isLastRead
		self.refreshFailure = refreshFailure

		// Use the option's provider and client, as the existing footer does.
		// Candidate-level readiness does not grant permission to an option.
		var order: [String] = []
		var byProvider: [String: [DesktopProviderSwitchOptionV1]] = [:]
		for candidate in provider?.candidates ?? [] {
			for option in candidate.options where option.client == client.rawValue && option.provider != currentRoute?.provider {
				if byProvider[option.provider] == nil { order.append(option.provider) }
				byProvider[option.provider, default: []].append(option)
			}
		}
		groups = order.map { Group(provider: $0, options: byProvider[$0, default: []]) }
	}

	var allowsBrowsing: Bool {
		switch operation {
		case .idle, .succeeded: true
		case .inFlight, .failed, .indeterminate: false
		}
	}

	var allowsChoosing: Bool { operation == .idle && hasSnapshot && !hasSchemaSignal }

	var hasRetryableResult: Bool {
		switch operation {
		case .failed, .indeterminate: true
		default: false
		}
	}

	var showsLastRead: Bool {
		if case .indeterminate = operation { return true }
		return isLastRead
	}

	func results(query: String, filter: Filter) -> Results {
		let terms = Self.searchText(query).split(whereSeparator: \.isWhitespace)
		var available: [Group] = []
		var unavailable: [Group] = []
		for group in groups {
			let match: Group
			if terms.isEmpty {
				match = group
			} else {
				let provider = Self.searchText(group.provider)
				let options = group.options.filter { option in
					let credential = Self.searchText(option.credential ?? "")
					return terms.allSatisfy { provider.contains($0) || credential.contains($0) }
				}
				guard !options.isEmpty else { continue }
				match = Group(provider: group.provider, options: options)
			}
			if match.readyOptions.isEmpty {
				unavailable.append(match)
			} else {
				available.append(filter == .available ? Group(provider: match.provider, options: match.readyOptions) : match)
			}
		}
		return Results(available: available, unavailable: unavailable)
	}

	private static func searchText(_ value: String) -> String {
		value.precomposedStringWithCompatibilityMapping.lowercased()
	}
}
