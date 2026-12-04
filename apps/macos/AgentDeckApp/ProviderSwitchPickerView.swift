import AgentDeckShared
import AppKit
import SwiftUI

struct ProviderSwitchPickerView: View {
	let model: ProviderSwitchPickerModel
	var width: CGFloat = MenuBarGeometry.width
	let reasonCopy: (String?) -> String?
	let onChangeClient: (ProviderSwitchPickerModel.Client) -> Void
	let onBack: () -> Void
	let onSelect: (ProviderSwitchTarget) -> Void
	let onConfirm: (ProviderSwitchTarget) -> Void
	let onCancel: () -> Void
	let onRetry: (ProviderSwitchTarget) -> Void
	let onDismiss: () -> Void

	@State private var query = ""
	@State private var filter: ProviderSwitchPickerModel.Filter = .available
	@State private var expanded: String?
	@FocusState private var focus: Focus?
	private static let minimumListHeight: CGFloat = 99
	private static let groupRowHeight: CGFloat = 33
	private static let targetRowHeight: CGFloat = 30

	private enum Focus: Hashable {
		case search, client(ProviderSwitchPickerModel.Client)
		case target(String), disclosure(String)
		case close, retry, cancel, confirm
	}

	var body: some View {
		let results = model.results(query: query, filter: filter)
		let listHeight = catalogHeight(results)
		ViewThatFits(in: .vertical) {
			page(results, listHeight: listHeight).fixedSize(horizontal: false, vertical: true)
			page(results, listHeight: Self.minimumListHeight).fixedSize(horizontal: false, vertical: true)
			ScrollView { page(results, listHeight: Self.minimumListHeight) }
		}
		.foregroundStyle(DesktopVisualTheme.text)
		.background(DesktopVisualTheme.background)
		.tint(DesktopVisualTheme.accentStrong)
		.defaultFocus($focus, model.hasRetryableResult ? .close : .search)
		.onChange(of: model.client) {
			query = ""
			filter = .available
			expanded = nil
			if model.allowsBrowsing { focus = .search }
		}
		.onChange(of: model.operation) { _, operation in
			switch operation {
			case .failed, .indeterminate: focus = .close
			case .idle, .succeeded: focus = .search
			case .inFlight: break
			}
		}
		.onExitCommand(perform: escape)
	}

	private func page(_ results: ProviderSwitchPickerModel.Results, listHeight: CGFloat) -> some View {
		VStack(alignment: .leading, spacing: MenuBarGeometry.betweenRows) {
			HStack {
				Button(action: onBack) {
					Label(t(DesktopCopy.panelUsage), systemImage: "chevron.left")
						.font(.callout)
				}
				.buttonStyle(.plain)
				.foregroundStyle(DesktopVisualTheme.info)
				.disabled(!model.allowsBrowsing)
				Text(t(DesktopCopy.switchMenuTitle))
					.font(.callout.weight(.semibold))
					.accessibilityAddTraits(.isHeader)
			}
			clientTabs
			current
			if model.hasSchemaSignal {
				Text(t(DesktopCopy.schemaSignalSwitchUnavailable)).foregroundStyle(DesktopVisualTheme.warning)
			}
			search(results)
			filters(results)
			catalog(results).frame(height: listHeight)
			if let failure = model.refreshFailure {
				Text(failure).foregroundStyle(DesktopVisualTheme.warning).fixedSize(horizontal: false, vertical: true)
			}
			feedback
		}
		.font(.callout)
		.padding(MenuBarGeometry.padding)
		.frame(maxWidth: .infinity, alignment: .leading)
	}

	private var clientTabs: some View {
		HStack(spacing: 2) {
			ForEach(ProviderSwitchPickerModel.Client.allCases, id: \.self) { client in
				Button { changeClient(client) } label: {
					Text(client.label)
						.font(.callout.weight(.semibold))
						.frame(maxWidth: .infinity, minHeight: MenuBarGeometry.rowMinimumHeight)
						.contentShape(Rectangle())
				}
				.buttonStyle(.plain)
				.desktopSelectedSegment(model.client == client)
				.focused($focus, equals: .client(client))
				.accessibilityAddTraits(model.client == client ? [.isSelected] : [])
			}
		}
		.padding(3)
		.background(DesktopVisualTheme.surfaceRaised, in: RoundedRectangle(cornerRadius: 8))
		.disabled(!model.allowsBrowsing)
		.accessibilityElement(children: .contain)
		.accessibilityLabel(t(DesktopCopy.clientFilter))
		.onMoveCommand { direction in
			guard model.allowsBrowsing, case .client = focus else { return }
			if direction == .left { changeClient(.codex) }
			if direction == .right { changeClient(.claude) }
		}
	}

	private var current: some View {
		let label = model.showsLastRead ? phrase("Last read", "上次读取") : phrase("Current provider", "当前使用")
		return HStack(spacing: MenuBarGeometry.betweenRows) {
			Text(label).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
			Text(currentProvider).fontWeight(.semibold).lineLimit(1).help(currentProvider)
			Spacer(minLength: 0)
			if let route = model.currentRoute {
				Text(mode(route.viaWrapper)).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
			}
		}
		.padding(.vertical, MenuBarGeometry.withinRow)
		.accessibilityElement(children: .combine)
		.accessibilityIdentifier("provider-picker.current")
	}

	private func search(_ results: ProviderSwitchPickerModel.Results) -> some View {
		let label = phrase("Search providers or credentials", "搜索 Provider 或凭据")
		return HStack(spacing: MenuBarGeometry.betweenRows) {
			Image(systemName: "magnifyingglass").accessibilityHidden(true)
			TextField(label, text: $query)
				.textFieldStyle(.plain)
				.accessibilityLabel(label)
				.focused($focus, equals: .search)
				.onSubmit {
					guard !isComposing, let first = focusOrder(results).first else { return }
					focus = first
					switch first {
					case let .target(id):
						if let option = results.available.compactMap(\.directOption).first(where: { $0.id == id }) {
							onSelect(ProviderSwitchTarget(option))
						}
					case let .disclosure(id): toggle(id)
					default: break
					}
				}
				.onMoveCommand { direction in
					guard direction == .down, !isComposing else { return }
					if let first = focusOrder(results).first { focus = first }
				}
			if !query.isEmpty {
				Button {
					query = ""
					focus = .search
				} label: {
					Image(systemName: "xmark.circle.fill")
				}
				.buttonStyle(.plain)
				.accessibilityLabel(phrase("Clear search", "清空搜索"))
			}
		}
		.padding(.horizontal, MenuBarGeometry.betweenRows)
		.frame(minHeight: 30)
		.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 7))
		.overlay {
			RoundedRectangle(cornerRadius: 7).stroke(focus == .search ? DesktopVisualTheme.info : DesktopVisualTheme.line)
		}
		.disabled(!model.allowsBrowsing)
	}

	private func filters(_ results: ProviderSwitchPickerModel.Results) -> some View {
		HStack(spacing: MenuBarGeometry.withinRow) {
			filterButton(.available, title: t(DesktopCopy.switchReady), count: results.available.count)
			filterButton(.all, title: t(DesktopCopy.clientAll), count: results.allCount)
			Spacer(minLength: 0)
			if filter == .available && !results.unavailable.isEmpty {
				Text(phrase("\(results.unavailable.count) unavailable", "\(results.unavailable.count) 项不可用"))
					.font(.caption).foregroundStyle(DesktopVisualTheme.muted)
			}
		}
		.disabled(!model.allowsBrowsing)
	}

	private func filterButton(_ value: ProviderSwitchPickerModel.Filter, title: String, count: Int) -> some View {
		Button {
			filter = value
		} label: {
			Text("\(title) \(count)")
				.font(.caption.weight(.medium))
				.padding(.horizontal, 7)
				.padding(.vertical, 4)
				.background(filter == value ? DesktopVisualTheme.surfaceRaised : .clear, in: RoundedRectangle(cornerRadius: 6))
		}
		.buttonStyle(.plain)
		.accessibilityAddTraits(filter == value ? [.isSelected] : [])
	}

	private func catalog(_ results: ProviderSwitchPickerModel.Results) -> some View {
		ScrollViewReader { scroll in
			ScrollView {
				VStack(spacing: 0) {
					Color.clear.frame(height: 0).id("catalog-start").accessibilityHidden(true)
					ForEach(results.available) { groupRow($0) }
					if filter == .all, !results.unavailable.isEmpty {
						Text(phrase("Unavailable", "不可用"))
							.font(.caption).foregroundStyle(DesktopVisualTheme.muted)
							.padding(6).frame(maxWidth: .infinity, alignment: .leading)
							.background(DesktopVisualTheme.surfaceRaised)
							.accessibilityAddTraits(.isHeader)
						ForEach(results.unavailable) { groupRow($0) }
					}
					if results.available.isEmpty && (filter == .available || results.unavailable.isEmpty) {
						Text(emptyMessage(results)).font(.callout).foregroundStyle(DesktopVisualTheme.muted)
							.padding(MenuBarGeometry.padding).frame(maxWidth: .infinity)
					}
				}
			}
			.onChange(of: query) {
				expanded = nil
				scroll.scrollTo("catalog-start", anchor: .top)
			}
			.onChange(of: filter) {
				expanded = nil
				scroll.scrollTo("catalog-start", anchor: .top)
			}
			.onChange(of: focus) {
				if let focus, focusOrder(results).contains(focus) { scroll.scrollTo(focus) }
			}
			.onMoveCommand { direction in
				let rows = focusOrder(results)
				guard let focus, let index = rows.firstIndex(of: focus) else { return }
				if direction == .up { self.focus = index > 0 ? rows[index - 1] : .search }
				if direction == .down, index + 1 < rows.count { self.focus = rows[index + 1] }
			}
		}
		.background(DesktopVisualTheme.surface, in: RoundedRectangle(cornerRadius: 8))
		.clipShape(RoundedRectangle(cornerRadius: 8))
		.overlay { RoundedRectangle(cornerRadius: 8).strokeBorder(DesktopVisualTheme.line) }
	}

	private func groupRow(_ group: ProviderSwitchPickerModel.Group) -> some View {
		let disclosed = group.disclosedOptions
		let isExpanded = expanded == group.id
		let selected = group.options.contains { $0.id == model.confirmingTarget?.id }
		let reason = group.options.compactMap { reasonCopy($0.reasonCode) }.first
		let detail = group.readyOptions.isEmpty ? reason ?? t(DesktopCopy.switchingUnavailable)
			: t(DesktopCopy.switchChooseTarget, Int64(group.readyOptions.count))
		let disclosureLabel = group.directOption == nil ? "\(group.provider) · \(detail)"
			: phrase("View targets for \(group.provider)", "查看 \(group.provider) 的目标")
		return VStack(spacing: 0) {
			HStack(spacing: 0) {
				if let option = group.directOption {
					optionRow(option, name: group.provider, nested: false)
				}
				if !disclosed.isEmpty {
					let id = Focus.disclosure(group.id)
					Button { toggle(group.id) } label: {
						HStack(spacing: MenuBarGeometry.withinRow) {
							if group.directOption == nil {
								rowLabel(group.provider, detail: detail, selected: selected)
							}
							Image(systemName: isExpanded ? "chevron.down" : "chevron.right")
								.font(.caption.weight(.semibold)).accessibilityHidden(true)
						}
						.padding(.horizontal, MenuBarGeometry.betweenRows)
						.frame(minWidth: 28, minHeight: Self.groupRowHeight - 1)
						.contentShape(Rectangle())
					}
					.buttonStyle(.plain)
					.focused($focus, equals: id)
					.onKeyPress(.return) {
						guard model.allowsBrowsing else { return .ignored }
						toggle(group.id)
						return .handled
					}
					.accessibilityLabel(disclosureLabel)
					.accessibilityValue(isExpanded ? phrase("Expanded", "已展开") : phrase("Collapsed", "已收合"))
					.accessibilityAddTraits(selected && group.directOption == nil ? [.isSelected] : [])
					.help(disclosureLabel)
					.disabled(!model.allowsBrowsing)
					.id(id)
				} else if group.directOption == nil, let option = group.options.first {
					optionRow(option, name: group.provider, nested: false)
				}
			}
			.background(group.directOption == nil && selected ? DesktopVisualTheme.surfaceEmphasis : .clear)
			.overlay(alignment: .leading) {
				if group.directOption == nil && selected { Rectangle().fill(DesktopVisualTheme.accent).frame(width: 2) }
			}
			Divider()
			if isExpanded {
				ForEach(disclosed) { option in
					optionRow(option, name: option.credential ?? mode(option.viaWrapper), nested: true)
					Divider()
				}
			}
		}
	}

	@ViewBuilder
	private func optionRow(_ option: DesktopProviderSwitchOptionV1, name: String, nested: Bool) -> some View {
		let selected = option.id == model.confirmingTarget?.id
		let access = mode(option.viaWrapper)
		let reason = option.ready ? nil : reasonCopy(option.reasonCode) ?? t(DesktopCopy.switchingUnavailable)
		let detail = [nested ? nil : option.credential, nested && option.credential == nil ? nil : access, reason]
			.compactMap { $0 }.joined(separator: " · ")
		let fullLabel = [nested ? option.provider : nil, name, detail].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
		let label = rowLabel(name, detail: detail, selected: selected)
			.padding(.leading, nested ? 20 : MenuBarGeometry.betweenRows)
			.padding(.trailing, MenuBarGeometry.betweenRows)
			.frame(minHeight: (nested ? Self.targetRowHeight : Self.groupRowHeight) - 1)
			.contentShape(Rectangle())
		if option.ready {
			let target = ProviderSwitchTarget(option)
			let id = Focus.target(target.id)
			Button { onSelect(target) } label: { label }
				.buttonStyle(.plain)
				.background(selected ? DesktopVisualTheme.surfaceEmphasis : .clear)
				.overlay(alignment: .leading) {
					if selected {
						Rectangle().fill(DesktopVisualTheme.accent).frame(width: 2).allowsHitTesting(false)
					}
				}
				.focused($focus, equals: id)
				.onKeyPress(.return) {
					guard model.allowsChoosing else { return .ignored }
					onSelect(target)
					return .handled
				}
				.accessibilityLabel(fullLabel)
				.accessibilityAddTraits(selected ? [.isSelected] : [])
				.help(fullLabel)
				.disabled(!model.allowsChoosing)
				.id(id)
		} else {
			label.foregroundStyle(DesktopVisualTheme.muted)
				.accessibilityElement(children: .ignore)
				.accessibilityLabel(fullLabel)
				.help(fullLabel)
		}
	}

	private func rowLabel(_ name: String, detail: String, selected: Bool) -> some View {
		HStack(spacing: MenuBarGeometry.withinRow) {
			Text(name).fontWeight(.medium).lineLimit(1)
				.frame(maxWidth: .infinity, alignment: .leading)
			if !detail.isEmpty {
				Text(detail).font(.caption).foregroundStyle(DesktopVisualTheme.muted).lineLimit(1)
					.frame(maxWidth: width * 0.5, alignment: .trailing)
			}
			if selected {
				Text(phrase("Selected", "已选")).font(.caption).foregroundStyle(DesktopVisualTheme.accent)
					.fixedSize()
			}
		}
	}

	@ViewBuilder
	private var feedback: some View {
		switch model.operation {
		case .idle:
			if let target = model.confirmingTarget { confirmation(target) }
		case let .inFlight(target):
			operationNotice(target, title: t(DesktopCopy.switchInFlight), detail: nil, tint: DesktopVisualTheme.info)
		case let .succeeded(target):
			operationNotice(target, title: t(DesktopCopy.switchSucceeded, DesktopPresentationModelV1.clientDisplayLabel(target.client), target.provider), detail: nil, tint: DesktopVisualTheme.good)
		case let .failed(target, code):
			operationNotice(target, title: t(DesktopCopy.switchFailed, code), detail: t(DesktopCopy.switchFailedDetail), tint: DesktopVisualTheme.error)
		case let .indeterminate(target):
			operationNotice(target, title: t(DesktopCopy.switchIndeterminate),
				detail: phrase("The helper did not return a confirmed result.", "未收到能确认这次切换的响应。"), tint: DesktopVisualTheme.warning)
		}
	}

	private func confirmation(_ target: ProviderSwitchTarget) -> some View {
		let confirm = { if model.allowsChoosing { onConfirm(target) } }
		let current = valuePair(phrase("Current", "当前"), currentProvider)
		let next = valuePair(phrase("Switch to", "切换到"), target.provider)
		return VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
			Divider()
			ViewThatFits(in: .horizontal) {
				HStack(spacing: MenuBarGeometry.betweenRows) {
					current
					Image(systemName: "arrow.right").foregroundStyle(DesktopVisualTheme.muted).accessibilityHidden(true)
					next
				}.fixedSize(horizontal: true, vertical: false)
				VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
					current
					next
				}
			}
			targetDetails(target)
			HStack {
				Spacer(minLength: 0)
				Button(t(DesktopCopy.switchCancel), action: cancel)
					.focused($focus, equals: .cancel)
					.onKeyPress(.return) { confirm(); return .handled }
				Button(phrase("Confirm switch", "确认切换"), action: confirm)
					.buttonStyle(.borderedProminent)
					.focused($focus, equals: .confirm)
					.onKeyPress(.return) { confirm(); return .handled }
					.disabled(!model.allowsChoosing)
			}
		}
		.accessibilityElement(children: .contain)
		.accessibilityIdentifier("provider-picker.confirmation")
	}

	private func operationNotice(_ target: ProviderSwitchTarget, title: String, detail: String?, tint: Color) -> some View {
		let retry = { if !model.hasSchemaSignal { onRetry(target) } }
		return VStack(alignment: .leading, spacing: MenuBarGeometry.withinRow) {
			Divider()
			Text(title).fontWeight(.semibold).foregroundStyle(tint).fixedSize(horizontal: false, vertical: true)
			if let detail {
				Text(detail).font(.caption).foregroundStyle(DesktopVisualTheme.muted).fixedSize(horizontal: false, vertical: true)
			}
			valuePair(phrase("Requested target", "本次目标"), target.provider)
			targetDetails(target)
			if model.hasRetryableResult {
				HStack {
					Spacer(minLength: 0)
					Button(t(DesktopCopy.switchDismiss), action: dismiss)
						.focused($focus, equals: .close)
						.onKeyPress(.return) {
							if model.hasSchemaSignal { dismiss() }
							else { retry() }
							return .handled
						}
					Button(t(DesktopCopy.retry), action: retry)
						.buttonStyle(.borderedProminent)
						.focused($focus, equals: .retry)
						.onKeyPress(.return) { retry(); return .handled }
						.disabled(model.hasSchemaSignal)
				}
			}
		}
		.accessibilityElement(children: .contain)
		.accessibilityIdentifier("provider-picker.operation")
	}

	private func valuePair(_ name: String, _ value: String) -> some View {
		VStack(alignment: .leading, spacing: 1) {
			Text(name).font(.caption).foregroundStyle(DesktopVisualTheme.muted)
			Text(value).fontWeight(.semibold).fixedSize(horizontal: false, vertical: true)
		}
		.accessibilityElement(children: .combine)
	}

	private func targetDetails(_ target: ProviderSwitchTarget) -> some View {
		let client = DesktopPresentationModelV1.clientDisplayLabel(target.client)
		return Text([client, mode(target.viaWrapper), target.credential].compactMap { $0 }.joined(separator: " · "))
			.font(.caption).foregroundStyle(DesktopVisualTheme.muted).fixedSize(horizontal: false, vertical: true)
	}

	private var currentProvider: String { model.currentRoute?.provider ?? t(DesktopCopy.footerProviderUnavailable) }
	private var isComposing: Bool { (NSApp.keyWindow?.firstResponder as? NSTextView)?.hasMarkedText() == true }

	private func mode(_ viaWrapper: Bool) -> String { t(viaWrapper ? DesktopCopy.switchWrapper : DesktopCopy.switchDirect) }

	// Task 2 moves the new strings into the shared desktop catalog with the host wiring.
	private func phrase(_ english: String, _ chinese: String) -> String { QuotaIdentityPunctuation.isChinese ? chinese : english }

	private func emptyMessage(_ results: ProviderSwitchPickerModel.Results) -> String {
		if !results.unavailable.isEmpty {
			return phrase("No available results. Choose All to see why.", "没有可用结果，切换到「全部」查看原因")
		}
		return model.groups.isEmpty ? t(DesktopCopy.switchNoOptions) : phrase("No matching providers", "没有匹配的 Provider")
	}

	private func focusOrder(_ results: ProviderSwitchPickerModel.Results) -> [Focus] {
		guard model.allowsBrowsing else { return [] }
		return visibleGroups(results).flatMap { group -> [Focus] in
			var order: [Focus] = []
			if model.allowsChoosing, let option = group.directOption { order.append(.target(option.id)) }
			let disclosed = group.disclosedOptions
			if !disclosed.isEmpty { order.append(.disclosure(group.id)) }
			if model.allowsChoosing, expanded == group.id { order += disclosed.filter(\.ready).map { .target($0.id) } }
			return order
		}
	}

	private func visibleGroups(_ results: ProviderSwitchPickerModel.Results) -> [ProviderSwitchPickerModel.Group] {
		filter == .all ? results.available + results.unavailable : results.available
	}

	private func catalogHeight(_ results: ProviderSwitchPickerModel.Results) -> CGFloat {
		let groups = visibleGroups(results)
		let nestedCount = groups.first { $0.id == expanded }?.disclosedOptions.count ?? 0
		let sectionHeight: CGFloat = filter == .all && !results.unavailable.isEmpty ? 24 : 0
		let contentHeight = CGFloat(groups.count) * Self.groupRowHeight
			+ CGFloat(nestedCount) * Self.targetRowHeight + sectionHeight
		let limit: CGFloat = width <= MenuBarGeometry.narrowWidth ? 175 : 204
		return min(limit, max(Self.minimumListHeight, contentHeight))
	}

	private func toggle(_ id: String) { expanded = expanded == id ? nil : id }

	private func changeClient(_ client: ProviderSwitchPickerModel.Client) {
		if model.client != client {
			if model.confirmingTarget != nil { onCancel() }
			onChangeClient(client)
		}
		focus = .search
	}

	private func cancel() {
		onCancel()
		focus = .search
	}

	private func dismiss() {
		onDismiss()
		focus = .search
	}

	private func escape() {
		guard !isComposing else { return }
		if model.hasRetryableResult { dismiss() }
		else if model.confirmingTarget != nil { cancel() }
		else if model.allowsBrowsing { onBack() }
	}
}
