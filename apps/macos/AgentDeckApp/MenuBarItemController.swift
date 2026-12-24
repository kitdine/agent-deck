import AgentDeckShared
import AppKit
import Observation
import SwiftUI

/// A display link retains its target. Keep preparation independent of the
/// controller's lifetime; this link is never added to a run loop.
private final class PopoverPreparationDisplayLinkTarget: NSObject {
	@objc func tick(_ link: CADisplayLink) {}
}

/// Runs its action on the first display refresh, then stops.
final class FirstRefreshTarget: NSObject {
	private var action: (() -> Void)?

	init(_ action: @escaping () -> Void) {
		self.action = action
	}

	@objc func tick(_ link: CADisplayLink) {
		link.invalidate()
		let action = self.action
		self.action = nil
		action?()
	}
}

/// The status item, its popover, and its own menu. `MenuBarExtra` cannot carry
/// a right-click menu, and the contract puts the application's exits there
/// rather than in the popover, so the item is managed directly.
@MainActor
final class MenuBarItemController: NSObject, NSMenuDelegate, NSMenuItemValidation, NSPopoverDelegate {
	struct ItemScreen: Equatable {
		let id: CGDirectDisplayID
		let frame: NSRect
		let visibleFrame: NSRect
	}

	struct ItemPlacement {
		let screen: ItemScreen
		let frame: NSRect
		let isRevealed: Bool
	}

	private let model: MenuBarViewModel
	private(set) lazy var statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
	private let popover: NSPopover
	private let events: PopoverEvents
	private let openSettings: () -> Void
	private let appUpdaterProvider: @MainActor () -> AppUpdater?
	private let activateApp: @MainActor () -> Void
	private var preparedHeight = MenuBarGeometry.maximumHeight
	private var hasPresentedPopover = false
    private(set) var presentationPreparationWindow: NSWindow?
	private var presentationPreparationDisplayLink: CADisplayLink?
	private(set) var isInitialPresentationPrepared = false
	private(set) var presentationPreparationCount = 0
	var popoverIsShown: Bool { popover.isShown }
	/// Show the popover once, invisibly, after the first preparation so its own
	/// window and backing store exist before the first click (architecture,
	/// open path step 2). The App enables it; it never runs otherwise.
	var warmsWindowAfterPreparation = false {
		didSet { if warmsWindowAfterPreparation, isInitialPresentationPrepared { scheduleWindowWarmUp() } }
	}
	private(set) var isWindowWarmed = false
	/// Ends an in-progress warm-up; a click during it finishes it first.
	private var finishWarm: (() -> Void)?
	/// The publication hold of the current open, released by its first frame.
	private var openHold: PublicationHold?
	private(set) var dateInvalidationTimer: Timer?
	private let dateNotificationCenter: NotificationCenter
	private let wakeNotificationCenter: NotificationCenter
	private var dateObservers = [NSObjectProtocol]()
	private var wakeObserver: NSObjectProtocol?
	/// Clear and click-through; ordered in while it anchors the open popover.
	private var popoverAnchorWindow: NSWindow?
	private let itemScreens: @MainActor () -> [ItemScreen]
	private var itemHistory = ItemHistory()
	private var tracking: PopoverTracking?
	private var anchoredScreen: ItemScreen?
	/// The mouse-down that closed the popover; its mouse-up must not reopen it.
	private var closingMouseDown: NSEvent?
	private var closingClickMonitor: Any?
	private var closingClickExpiry: Timer?
	var closingClickExpiryIsPending: Bool { closingClickExpiry?.isValid == true }
	/// The item's image and title wait until the item is revealed or the popover closes.
	private var isItemRenderDeferred = false
	/// The popover's window while it is shown.
	var shownPopoverWindow: NSWindow? { popover.isShown ? popover.contentViewController?.view.window : nil }

	isolated deinit {
		dateInvalidationTimer?.invalidate()
		for observer in dateObservers { dateNotificationCenter.removeObserver(observer) }
		if let wakeObserver { wakeNotificationCenter.removeObserver(wakeObserver) }
		presentationPreparationDisplayLink?.invalidate()
		presentationPreparationWindow?.close()
		clearClosingClick()
		popoverAnchorWindow?.close()
	}

	private static func defaultAppUpdater() -> AppUpdater? {
		(NSApp.delegate as? AgentDeckApplicationDelegate)?.appUpdater
	}

	private static func defaultActivateApp() {
		NSApp.activate(ignoringOtherApps: true)
	}

	convenience init(model: MenuBarViewModel, openSettings: @escaping () -> Void,
		appUpdater: @escaping @MainActor () -> AppUpdater? = MenuBarItemController.defaultAppUpdater,
		activateApp: @escaping @MainActor () -> Void = MenuBarItemController.defaultActivateApp,
		dateNotificationCenter: NotificationCenter = .default,
		wakeNotificationCenter: NotificationCenter = NSWorkspace.shared.notificationCenter,
		itemScreens: @escaping @MainActor () -> [ItemScreen] = MenuBarItemController.currentItemScreens) {
		self.init(model: model, openSettings: openSettings, popover: NSPopover(), events: PopoverEvents(),
			appUpdater: appUpdater, activateApp: activateApp,
			dateNotificationCenter: dateNotificationCenter, wakeNotificationCenter: wakeNotificationCenter,
			itemScreens: itemScreens)
		if let button = statusItem.button {
			button.target = self
			button.action = #selector(handleClick(_:))
			button.sendAction(on: [.leftMouseUp, .rightMouseUp])
			button.imagePosition = .imageLeading
		}
		observeDateChanges()
		render()
		observe()
		prepareInitialPresentationIfReady()
	}

	/// A presentation can be driven without publishing a system status item.
	init(model: MenuBarViewModel, openSettings: @escaping () -> Void, popover: NSPopover, events: PopoverEvents,
		appUpdater: @escaping @MainActor () -> AppUpdater? = MenuBarItemController.defaultAppUpdater,
		activateApp: @escaping @MainActor () -> Void = MenuBarItemController.defaultActivateApp,
		dateNotificationCenter: NotificationCenter = .default,
		wakeNotificationCenter: NotificationCenter = NSWorkspace.shared.notificationCenter,
		itemScreens: @escaping @MainActor () -> [ItemScreen]) {
		self.model = model
		self.openSettings = openSettings
		self.appUpdaterProvider = appUpdater
		self.activateApp = activateApp
		self.popover = popover
		self.events = events
		self.dateNotificationCenter = dateNotificationCenter
		self.wakeNotificationCenter = wakeNotificationCenter
		self.itemScreens = itemScreens
		super.init()

		popover.behavior = .transient
		popover.animates = false
		popover.delegate = self
		let hosting = NSHostingController(rootView: MenuBarSurfaceView(model: model))
		// Explicit sizing avoids re-measuring the surface on each update.
		hosting.sizingOptions = []
		popover.contentViewController = hosting
	}

	/// Re-renders on any change the item reads. There is no animation, ever,
	/// including during a refresh.
	private func observe() {
		withObservationTracking {
			_ = model.menuBarText
			_ = model.menuBarBadged
			_ = model.menuBarAccessibilityLabel
			_ = model.surface
			_ = model.coordinator.servingHeader
		} onChange: { [weak self] in
			Task { @MainActor in
				self?.render()
				self?.observe()
				self?.prepareInitialPresentationIfReady()
			}
		}
	}

	private func render() {
		scheduleDateInvalidation()
		guard let button = statusItem.button else { return }
		button.setAccessibilityLabel(model.menuBarAccessibilityLabel)
		// A new width re-anchors the open popover to the item. While the item is
		// off screen (the menu bar hidden in a full-screen space) AppKit then
		// moves the popover to the screen's corner.
		let placement = itemPlacement(for: button)
		if popover.isShown, placement?.isRevealed == false {
			isItemRenderDeferred = true
			return
		}
		renderItem(button)
	}

	private func renderItem(_ button: NSStatusBarButton) {
		isItemRenderDeferred = false
		button.image = MenuBarItemController.glyph(badged: model.menuBarBadged)
		button.image?.isTemplate = true
		button.title = model.menuBarText ?? ""
	}

	private static func screenID(_ screen: NSScreen?) -> CGDirectDisplayID? {
		(screen?.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber)?.uint32Value
	}

	private static func currentItemScreens() -> [ItemScreen] {
		NSScreen.screens.compactMap { screen in
			guard let id = screenID(screen) else { return nil }
			return ItemScreen(id: id, frame: screen.frame, visibleFrame: screen.visibleFrame)
		}
	}

	private func itemPlacement(for button: NSStatusBarButton, clicked: Bool = false) -> ItemPlacement? {
		guard let window = button.window else { return nil }
		return itemPlacement(in: window, clicked: clicked)
	}

	private func itemPlacement(in window: NSWindow, clicked: Bool = false) -> ItemPlacement? {
		itemHistory.resolve(window.frame, isVisible: window.isVisible, screenID: Self.screenID(window.screen),
			screens: itemScreens(), clicked: clicked)
	}

	@MainActor
	struct ItemHistory {
		private var lastRevealed: ItemPlacement?
		private var hiddenMenuScreen: ItemScreen?

		mutating func resolve(_ frame: NSRect, isVisible: Bool, screenID: CGDirectDisplayID?,
			screens: [ItemScreen], clicked: Bool = false) -> ItemPlacement? {
			let confirmed = screens.first { $0.id == hiddenMenuScreen?.id && $0.frame == hiddenMenuScreen?.frame }
			let placement = MenuBarItemController.itemPlacement(frame, isVisible: isVisible, screenID: screenID,
				screens: screens, lastRevealed: lastRevealed, confirmedScreenID: clicked ? screenID : confirmed?.id)
			hiddenMenuScreen = nil
			if let placement {
				if placement.isRevealed {
					lastRevealed = placement
				} else {
					// A hidden menu bar slides above its display. A parked frame
					// held at the prior position cannot supply this evidence.
					let gap = frame.minY - placement.screen.frame.maxY
					if gap >= 0, gap <= frame.height * 2 { hiddenMenuScreen = placement.screen }
				}
			}
			return placement
		}
	}

	static func itemPlacement(_ frame: NSRect, isVisible: Bool, screenID: CGDirectDisplayID? = nil,
		screens: [ItemScreen], lastRevealed: ItemPlacement? = nil,
		confirmedScreenID: CGDirectDisplayID? = nil) -> ItemPlacement? {
		// A status window parked above one display can be entirely inside the
		// display above it. A revealed menu bar belongs at the top of its screen.
		// Compare in points with one point of tolerance for pixel rounding.
		let spanning = screens.filter { $0.frame.minX <= frame.midX && frame.midX < $0.frame.maxX }
		let previous = screens.first { $0.id == lastRevealed?.screen.id }
		let revealed = spanning.filter {
			isVisible && abs(frame.maxY - $0.frame.maxY) <= 1 &&
			frame.minX >= $0.frame.minX - 1 && frame.maxX <= $0.frame.maxX + 1
		}
		let menuScreen = revealed.first(where: { $0.id == screenID }) ?? revealed.first

		// The startup frame can overlap the bottom by a few points, even
		// when another display occupies the space immediately below it.
		if let previous, let lastRevealed, frame.minY < previous.frame.minY,
			frame.maxY <= previous.frame.minY + frame.height / 2,
			frame.minY >= previous.frame.minY - frame.height - 1,
			abs(frame.minX - previous.frame.minX) <= 1,
			// At a stacked seam the ordered parking window can exactly
			// coincide with a lower menu item, including its window.screen.
			menuScreen == nil || menuScreen?.id != confirmedScreenID {
			let old = lastRevealed.frame
			let width = min(old.width, previous.frame.width)
			let offset = min(max(0, old.minX - lastRevealed.screen.frame.minX), previous.frame.width - width)
			let held = NSRect(x: previous.frame.minX + offset, y: previous.frame.maxY - old.height,
				width: width, height: old.height)
			return ItemPlacement(screen: previous, frame: held, isRevealed: false)
		}
		if let menuScreen { return ItemPlacement(screen: menuScreen, frame: frame, isRevealed: true) }
		let candidates = spanning.isEmpty ? screens : spanning
		func distanceToMenuBar(_ screen: ItemScreen) -> CGFloat {
			let horizontalGap = max(screen.frame.minX - frame.midX, frame.midX - screen.frame.maxX, 0)
			return hypot(horizontalGap, frame.minY - screen.frame.maxY)
		}
		guard let nearest = candidates.min(by: { distanceToMenuBar($0) < distanceToMenuBar($1) }) else { return nil }
		// Near a seam prefer known ownership when it agrees with the geometry.
		let screen = candidates.first {
			$0.id == previous?.id && distanceToMenuBar($0) <= distanceToMenuBar(nearest) + frame.height
		} ?? nearest
		let width = min(frame.width, screen.frame.width)
		let x = max(screen.frame.minX, min(frame.minX, screen.frame.maxX - width))
		let anchor = NSRect(x: x, y: screen.frame.maxY - frame.height, width: width, height: frame.height)
		return ItemPlacement(screen: screen, frame: anchor, isRevealed: false)
	}

	private func observeDateChanges() {
		for name in [Notification.Name.NSCalendarDayChanged, .NSSystemClockDidChange, .NSSystemTimeZoneDidChange] {
			dateObservers.append(dateNotificationCenter.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
				Task { @MainActor [weak self] in self?.dateDidChange() }
			})
		}
		wakeObserver = wakeNotificationCenter.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
			Task { @MainActor [weak self] in self?.dateDidChange() }
		}
	}

	private func scheduleDateInvalidation() {
		dateInvalidationTimer?.invalidate()
		let timer = Timer(timeInterval: model.nextDateInvalidationDelay, repeats: false) { [weak self] _ in
			Task { @MainActor [weak self] in self?.dateDidChange() }
		}
		dateInvalidationTimer = timer
		// Fire while a popover/menu is open too, independently of refresh/quota.
		RunLoop.main.add(timer, forMode: .common)
	}

	private func dateDidChange() {
		model.invalidateDate()
		render()
	}

	/// The base glyph is the monochrome template asset, so macOS owns light,
	/// dark, and highlight appearance. The badge is composited only for the two
	/// states that mean the data cannot be trusted.
	static func glyph(badged: Bool, base suppliedBase: NSImage? = nil) -> NSImage? {
		guard let base = suppliedBase ?? bundledMenuBarIcon() else { return nil }
		let size = NSSize(width: 18, height: 18)
		guard badged else {
			let resized = NSImage(size: size)
			resized.lockFocus()
			base.draw(in: NSRect(origin: .zero, size: size))
			resized.unlockFocus()
			resized.isTemplate = true
			return resized
		}
		let composed = NSImage(size: size)
		composed.lockFocus()
		base.draw(in: NSRect(origin: .zero, size: size))
		if let badge = NSImage(systemSymbolName: "exclamationmark.triangle.fill", accessibilityDescription: nil) {
			NSGraphicsContext.saveGraphicsState()
			NSGraphicsContext.current?.compositingOperation = .clear
			NSBezierPath(ovalIn: NSRect(x: 8, y: -1, width: 11, height: 11)).fill()
			NSGraphicsContext.restoreGraphicsState()
			badge.draw(in: NSRect(x: 9.5, y: 0.5, width: 8, height: 8))
		}
		composed.unlockFocus()
		composed.isTemplate = true
		return composed
	}

	private static func bundledMenuBarIcon() -> NSImage? {
		bundledImage(named: "AgentDeckMenuBarIcon")
	}

	static func aboutPanelOptions() -> [NSApplication.AboutPanelOptionKey: Any] {
		guard let icon = bundledImage(named: "AgentDeckAppIcon") else { return [:] }
		return [.applicationIcon: icon]
	}

	private static func bundledImage(named name: String) -> NSImage? {
		guard let url = Bundle.main.url(forResource: name, withExtension: "png") else {
			return nil
		}
		return NSImage(contentsOf: url)
	}

	@objc private func handleClick(_ sender: NSStatusBarButton) {
		let event = events.current()
		// clickCount raises for a non-mouse event, which is current when the
		// action arrives without a click (an accessibility press, or the perf
		// driver's action stimulus).
		let isMouseUp = event?.type == .leftMouseUp || event?.type == .rightMouseUp
		let wantsMenu = event?.type == .rightMouseUp || (isMouseUp && (event?.clickCount ?? 1) >= 2)
		// Button tracking can receive the up event without dispatching it
		// through the application's local event monitor.
		if let event, consumeClosingClick(event) { return }
		clearClosingClick()
		if PerfTrace.isEnabled {
			// Which branch the click takes, as integers only.
			PerfTrace.mark(.inputAction, PerfCount("menu", wantsMenu ? 1 : 0), PerfCount("shown", popover.isShown ? 1 : 0),
				PerfCount("event_type", Int64(event?.type.rawValue ?? 0)))
			PerfFrameProbe.shared.inputActionHandled()
		}
		if wantsMenu {
			closePopover()
			presentMenu()
			return
		}
		Self.routeToggle(sender, event: event, toggle: togglePopover)
	}

	static func routeToggle<Sender: NSView>(_ sender: Sender, event: NSEvent?, toggle: (Sender, Bool) -> Void) {
		toggle(sender, event?.type == .leftMouseUp && event?.window === sender.window)
	}

	private func togglePopover(_ sender: NSStatusBarButton, clicked: Bool) {
		finishWarm?()
		if popover.isShown {
			closePopover()
		} else {
			hasPresentedPopover = true
			// Each open starts the session area from the confirmed default; the
			// previous open's temporary scope and pending answers do not carry over.
			model.beginSessionScopePresentation()
			model.beginProviderPickerPresentation()
			PerfTrace.mark(.popoverShowBegin)
			if PerfTrace.isEnabled { PerfFrameProbe.shared.rearm() }
			let placement = itemPlacement(for: sender, clicked: clicked)
			if placement?.isRevealed != false {
				configurePopoverGeometry(visibleFrameHeight: placement?.screen.visibleFrame.height
					?? sender.window?.screen?.visibleFrame.height)
			}
			holdPublicationsUntilFirstFrame()
			if let placement, !placement.isRevealed {
				showAnchoredPopover(at: placement, from: sender)
			} else if sender.window != nil {
				popover.show(relativeTo: sender.bounds, of: sender, preferredEdge: .minY)
			}
			trackShownPopover(from: sender, placement: placement)
			retirePreparationWindow()
			let window = popover.contentViewController?.view.window
			if model.providerPickerClient != nil {
				window?.makeKey()
			} else {
				MenuBarItemController.activatePopoverWindow(window)
			}
			// Show/activation only; the open ends at the data frame's frame.vsync.
			PerfTrace.mark(.popoverShowEnd)
		}
	}

	func trackShownPopover(from sender: NSView, placement: ItemPlacement? = nil) {
		if popover.isShown, let itemWindow = sender.window {
			trackPopover(item: itemWindow, anchoredTo: anchoredScreen, openingFrame: placement?.frame)
		}
	}

	@MainActor
	struct PopoverEvents {
		var center = NotificationCenter.default
		var workspace = NSWorkspace.shared.notificationCenter
		var global: (NSEvent.EventTypeMask, @escaping (NSEvent) -> Void) -> Any? = {
			NSEvent.addGlobalMonitorForEvents(matching: $0, handler: $1)
		}
		var local: (NSEvent.EventTypeMask, @escaping (NSEvent) -> NSEvent?) -> Any? = {
			NSEvent.addLocalMonitorForEvents(matching: $0, handler: $1)
		}
		var remove: (Any) -> Void = { NSEvent.removeMonitor($0) }
		var current: () -> NSEvent? = { NSApp.currentEvent }
		var leftPressed: () -> Bool = { NSEvent.pressedMouseButtons & 1 != 0 }
	}

	func trackPopover(item: NSWindow, anchoredTo screen: ItemScreen?, openingFrame: NSRect? = nil) {
		// AppKit can overlap the menu bar by a few points. Measure once per
		// presentation, before the item hides or a resize changes the frame.
		let openingY = (openingFrame ?? item.frame).minY
		let topOffset = screen == nil ? (shownPopoverWindow?.frame.maxY ?? openingY) - openingY : 0
		anchoredScreen = screen
		tracking = PopoverTracking(item: item, anchored: screen != nil, events: events,
			update: { [weak self, weak item] in
				if let item { self?.updatePopoverPosition(item: item, topOffset: topOffset) }
			},
			panel: { [weak self] in self?.shownPopoverWindow },
			close: { [weak self] in self?.closePopover() })
	}

	/// Owned for exactly one presentation. The native transient path keeps
	/// its own dismissal handling even when the menu bar slides away.
	@MainActor
	private final class PopoverTracking {
		private var observers: [(NotificationCenter, NSObjectProtocol)] = []
		private var monitors: [Any] = []
		weak var item: NSWindow?
		private let events: PopoverEvents

		init(item: NSWindow, anchored: Bool, events: PopoverEvents,
			update: @escaping @MainActor () -> Void, panel: @escaping @MainActor () -> NSWindow?,
			close: @escaping @MainActor () -> Void) {
			self.item = item
			self.events = events
			let center = events.center
			let workspace = events.workspace
			func observe(_ source: NotificationCenter, _ name: Notification.Name, object: AnyObject? = nil,
				action: @escaping @MainActor () -> Void) {
				let token = source.addObserver(forName: name, object: object, queue: .main) { _ in
					MainActor.assumeIsolated { action() }
				}
				observers.append((source, token))
			}
			for name in [NSWindow.didMoveNotification, NSWindow.didResizeNotification, NSWindow.didChangeScreenNotification] {
				observe(center, name, object: item, action: update)
			}
			observe(center, NSApplication.didChangeScreenParametersNotification, action: update)
			observe(workspace, NSWorkspace.activeSpaceDidChangeNotification, action: update)
			guard anchored else { return }
			observe(center, NSApplication.didResignActiveNotification, action: close)
			monitors = Self.installMonitors(events) { [weak item] target in
				if Self.isOutside(target, item: item, panel: panel()) { close() }
			}
		}

		private static func installMonitors(_ events: PopoverEvents, _ down: @escaping @MainActor (NSWindow?) -> Void) -> [Any] {
			let downs: NSEvent.EventTypeMask = [.leftMouseDown, .rightMouseDown, .otherMouseDown]
			let global = events.global(downs) { _ in
				MainActor.assumeIsolated { down(nil) }
			}
			let local = events.local(downs) { event in
				MainActor.assumeIsolated { down(event.window) }
				return event
			}
			return [global, local].compactMap { $0 }
		}

		static func isOutside(_ window: NSWindow?, item: NSWindow?, panel: NSWindow?) -> Bool {
			var target = window
			while let current = target {
				if current === item || current === panel { return false }
				target = current.parent
			}
			return true
		}

		isolated deinit {
			for (center, token) in observers { center.removeObserver(token) }
			for monitor in monitors { events.remove(monitor) }
		}
	}

	private static func nativeTop(at placement: ItemPlacement, offset: CGFloat) -> CGFloat {
		min(placement.screen.frame.maxY, placement.frame.minY + offset)
	}

	/// Moving the existing native window preserves AppKit's transient owner.
	/// In particular, never ask AppKit to show again from an offscreen button.
	static func nativeOrigin(for panel: NSRect, at placement: ItemPlacement, anchored: Bool,
		topOffset: CGFloat = 0) -> NSPoint? {
		guard !anchored else { return nil }
		let screen = placement.screen.frame
		let x = max(screen.minX, min(placement.frame.midX - panel.width / 2, screen.maxX - panel.width))
		let top = nativeTop(at: placement, offset: topOffset)
		return NSPoint(x: x, y: max(screen.minY, top - panel.height))
	}

	private func updatePopoverPosition(item: NSWindow, topOffset: CGFloat) {
		guard popover.isShown, var placement = itemPlacement(in: item) else { return }
		if placement.isRevealed, isItemRenderDeferred, let button = statusItem.button {
			renderItem(button)
			placement = itemPlacement(for: button) ?? placement
		}
		guard let window = shownPopoverWindow else { return }
		if anchoredScreen == nil {
			// Measure the existing frame decoration before updating the hosting
			// view. AppKit need not resize the transient window synchronously.
			let chrome = max(0, window.frame.height - preparedHeight)
			let top = Self.nativeTop(at: placement, offset: topOffset)
			let bottom = max(placement.screen.frame.minY, placement.screen.visibleFrame.minY)
			let belowItem = max(0, top - bottom - chrome)
			let height = min(belowItem, MenuBarGeometry.height(visibleFrameHeight: placement.screen.visibleFrame.height))
			if height != preparedHeight {
				configurePopoverGeometry(height: height)
				var frame = window.frame
				frame.size.height = preparedHeight + chrome
				if frame != window.frame { window.setFrame(frame, display: false) }
			}
		}
		if let origin = Self.nativeOrigin(for: window.frame, at: placement,
			anchored: anchoredScreen != nil, topOffset: topOffset) {
			if abs(window.frame.minX - origin.x) > 1 || window.frame.minY != origin.y {
				window.setFrameOrigin(origin)
			}
		} else if let button = statusItem.button {
			showAnchoredPopover(at: placement, from: button)
		}
	}

	private func showAnchoredPopover(at placement: ItemPlacement, from button: NSStatusBarButton) {
		let anchor = popoverAnchorWindow ?? Self.makePopoverAnchorWindow()
		popoverAnchorWindow = anchor
		guard let anchorView = anchor.contentView else { return }
		let buttonRect = button.convert(button.bounds, to: nil)
		let rect = buttonRect.intersection(NSRect(origin: .zero, size: placement.frame.size))
		let positioningRect = rect.isEmpty ? NSRect(origin: .zero, size: placement.frame.size) : rect
		guard anchoredScreen != placement.screen || anchor.frame != placement.frame ||
			popover.positioningRect != positioningRect else { return }
		anchor.setFrame(placement.frame, display: false)
		// A popover is not shown from a window that is not ordered in.
		if !anchor.isVisible { anchor.orderFrontRegardless() }
		if anchoredScreen?.visibleFrame.height != placement.screen.visibleFrame.height {
			configurePopoverGeometry(visibleFrameHeight: placement.screen.visibleFrame.height)
		}
		// On an open popover, show updates its positioning view and rect in place.
		popover.show(relativeTo: positioningRect, of: anchorView, preferredEdge: .minY)
		if popover.isShown {
			anchoredScreen = placement.screen
		} else {
			anchor.orderOut(nil)
		}
	}

	private static func makePopoverAnchorWindow() -> NSWindow {
		let window = NSWindow(contentRect: .zero, styleMask: [.borderless], backing: .buffered, defer: true)
		window.isReleasedWhenClosed = false
		window.isOpaque = false
		window.backgroundColor = .clear
		window.hasShadow = false
		window.ignoresMouseEvents = true
		window.level = .statusBar
		window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
		return window
	}

	/// A publication arriving while the popover opens would lay the whole
	/// surface out again before its first frame; let that frame commit and reach
	/// the display with the data already shown, then install it (at most 300 ms
	/// later).
	private func holdPublicationsUntilFirstFrame() {
		openHold?.release()
		let hold = PublicationHold(model.coordinator)
		openHold = hold
		CATransaction.setCompletionBlock {
			// After the first frame's commit, wait for the refresh that shows it;
			// release on a later main-queue turn so other work of that refresh
			// runs before the new data's layout.
			DispatchQueue.main.async {
				MainActor.assumeIsolated { [weak self] in
					guard let view = self?.popover.contentViewController?.view else { return hold.release() }
					// The display link retains its target until it is invalidated.
					let target = FirstRefreshTarget { DispatchQueue.main.async { MainActor.assumeIsolated { hold.release() } } }
					view.displayLink(target: target, selector: #selector(FirstRefreshTarget.tick(_:))).add(to: .main, forMode: .common)
				}
			}
		}
		DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(300)) { MainActor.assumeIsolated { hold.release() } }
	}

	/// The popover has adopted the same hosting view. Its preparation window was
	/// never ordered onscreen and no longer owns the content.
	private func retirePreparationWindow() {
		let preparationWindow = presentationPreparationWindow
		presentationPreparationWindow = nil
		if let preparationWindow {
			// Retiring an unshown window is not needed to display the popover.
			// Keep AppKit teardown out of this synchronous input action.
			Task { @MainActor in preparationWindow.close() }
		}
	}

	/// Shows the same popover once, transparent and ignoring the mouse, without
	/// activation or key, keeps it for one Core Animation commit so AppKit and
	/// the window server create its window, then closes it. It must never draw
	/// a visible frame, change the front app, or leave the key window changed;
	/// popover.warm records them, and whether the popover was key meanwhile.
	private func warmPopoverWindow() {
		guard warmsWindowAfterPreparation, !isWindowWarmed, finishWarm == nil, !hasPresentedPopover, !popover.isShown,
			let button = statusItem.button else { return }
		let keyBefore = NSApp.keyWindow
		let frontBefore = NSWorkspace.shared.frontmostApplication?.processIdentifier
		let began = PerfTrace.now()
		configurePopoverGeometry(for: button)
		popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
		retirePreparationWindow()
		guard let window = popover.contentViewController?.view.window else {
			popover.performClose(nil)
			return
		}
		// Before this pass's commit: no frame of it is ever drawn opaque.
		window.alphaValue = 0
		window.ignoresMouseEvents = true
		var visible: Int64 = 0
		var keyDuring: Int64 = 0
		var keyChanged: Int64 = 0
		var frontChanged: Int64 = 0
		let checkFront = {
			if NSWorkspace.shared.frontmostApplication?.processIdentifier != frontBefore { frontChanged = 1 }
		}
		var observer: CFRunLoopObserver?
		finishWarm = { [weak self] in
			guard let self else { return }
			if let observer { CFRunLoopRemoveObserver(CFRunLoopGetMain(), observer, .commonModes) }
			observer = nil
			self.finishWarm = nil
			// Visibility only while ordered in, before alpha is restored.
			if window.isVisible, window.alphaValue > 0 { visible = 1 }
			// AppKit may make the shown popover the App's key window; give the
			// key back so a window the user was typing in keeps it.
			if NSApp.keyWindow !== keyBefore { keyDuring = 1 }
			checkFront()
			self.popover.performClose(nil)
			window.alphaValue = 1
			window.ignoresMouseEvents = false
			// AppKit settles the key window after the close returns; restore and
			// check it on the next main-queue turn.
			DispatchQueue.main.async { [weak self] in
				MainActor.assumeIsolated {
					if let keyBefore, NSApp.keyWindow !== keyBefore, keyBefore.isVisible { keyBefore.makeKey() }
					if NSApp.keyWindow !== keyBefore { keyChanged = 1 }
					checkFront()
					self?.isWindowWarmed = true
					PerfTrace.mark(.popoverWarm, PerfCount("visible", visible), PerfCount("key_during", keyDuring),
						PerfCount("key_changed", keyChanged), PerfCount("front_changed", frontChanged),
						PerfCount("dur_ns", Int64(PerfTrace.now() - began)))
				}
			}
		}
		// Core Animation commits in a beforeWaiting observer at order 2,000,000;
		// this one runs after the commit that ordered the window in.
		observer = CFRunLoopObserverCreateWithHandler(nil, CFRunLoopActivity.beforeWaiting.rawValue, false, 2_000_001) {
			_, _ in MainActor.assumeIsolated { [weak self] in self?.finishWarm?() }
		}
		CFRunLoopAddObserver(CFRunLoopGetMain(), observer, .commonModes)
	}

	private func configurePopoverGeometry(for button: NSStatusBarButton) {
		configurePopoverGeometry(visibleFrameHeight: button.window?.screen?.visibleFrame.height)
	}

	private func configurePopoverGeometry(visibleFrameHeight: CGFloat?) {
		let height = MenuBarGeometry.height(visibleFrameHeight: visibleFrameHeight
			?? MenuBarGeometry.maximumHeight + MenuBarGeometry.screenMargin)
		configurePopoverGeometry(height: height)
	}

	private func configurePopoverGeometry(height: CGFloat) {
		// Keep the same hosting hierarchy and native control identity. Geometry
		// changes update its root, not the controller or focus ownership.
		if height != preparedHeight,
			let hosting = popover.contentViewController as? NSHostingController<MenuBarSurfaceView> {
			hosting.rootView = MenuBarSurfaceView(model: model, height: height)
			preparedHeight = height
		}
		popover.contentSize = NSSize(width: MenuBarGeometry.width, height: height)
	}

	private func prepareInitialPresentationIfReady() {
		guard !isInitialPresentationPrepared, !hasPresentedPopover, !popover.isShown,
			model.surface == .dataSurface, let button = statusItem.button,
			let hosting = popover.contentViewController else { return }
		// AppKit creates a display link during the first visible layout. Resolve
		// its screen resources now, without scheduling callbacks or animation.
		presentationPreparationDisplayLink = (button.window?.screen ?? NSScreen.main)?.displayLink(
			target: PopoverPreparationDisplayLinkTarget(),
			selector: #selector(PopoverPreparationDisplayLinkTarget.tick(_:)))
		configurePopoverGeometry(for: button)
		// Detached layout cannot prepare window-dependent SwiftUI traits or
		// AppKit's first display-link setup. Give the existing view a window
		// environment without ordering it onscreen or requesting focus.
		let preparationWindow = NSWindow(contentRect: NSRect(origin: .zero, size: popover.contentSize),
			styleMask: [.borderless], backing: .buffered, defer: false, screen: button.window?.screen)
		preparationWindow.isReleasedWhenClosed = false
		preparationWindow.contentView?.addSubview(hosting.view)
		presentationPreparationWindow = preparationWindow
		hosting.view.frame = NSRect(origin: .zero, size: popover.contentSize)
		hosting.view.layoutSubtreeIfNeeded()
		hosting.view.displayIfNeeded()
		preparationWindow.displayIfNeeded()
		isInitialPresentationPrepared = true
		presentationPreparationCount += 1
		// Never show a window, request focus, or start a helper here.
		if warmsWindowAfterPreparation { scheduleWindowWarmUp() }
	}

	/// After preparation, on a later idle pass of the main run loop.
	private func scheduleWindowWarmUp() {
		RunLoop.main.perform(inModes: [.default]) { [weak self] in
			MainActor.assumeIsolated { self?.warmPopoverWindow() }
		}
	}

	static func activatePopoverWindow(_ window: NSWindow?) {
		window?.makeKey()
		window?.makeFirstResponder(nil)
	}

	func closePopover() {
		openHold?.release()
		openHold = nil
		popover.performClose(nil)
	}

	func popoverWillClose(_ notification: Notification) {
		clearClosingClick()
		// The real button belongs to the transient popover's positioning view
		// only on the direct path. With an anchor, its down can close the panel
		// before the button's up action arrives.
		guard anchoredScreen != nil, let event = events.current(),
			event.type == .leftMouseDown, let window = event.window,
			window === tracking?.item else { return }
		closingMouseDown = event
		closingClickMonitor = events.local([.leftMouseDown, .leftMouseUp, .keyDown]) { [weak self] event in
			if event.type == .keyDown, event.keyCode != 53 { return event } // Only Escape cancels tracking.
			let suppress = MainActor.assumeIsolated { self?.consumeClosingClick(event) == true }
			return suppress ? nil : event
		}
		scheduleClosingClickExpiry()
	}

	// A control's nested tracking loop can consume the release without
	// dispatching an event or an action. Check only while a press is pending,
	// in default mode so the tracking loop can complete a long press first.
	private func scheduleClosingClickExpiry() {
		closingClickExpiry = Timer.scheduledTimer(withTimeInterval: 0.2, repeats: false) { [weak self] _ in
			MainActor.assumeIsolated {
				guard let self, self.closingMouseDown != nil else { return }
				if self.events.leftPressed() {
					self.scheduleClosingClickExpiry()
				} else {
					self.clearClosingClick()
				}
			}
		}
	}

	func consumeClosingClick(_ event: NSEvent) -> Bool {
		guard let down = closingMouseDown else { return false }
		// AppKit can close before the originating down reaches local monitors.
		if event.type == .leftMouseDown, abs(event.timestamp - down.timestamp) <= 1e-9,
			event.eventNumber == down.eventNumber, event.window === down.window { return false }
		let suppress = event.type == .leftMouseUp && event.eventNumber == down.eventNumber &&
			event.timestamp >= down.timestamp && event.window === down.window
		clearClosingClick()
		return suppress
	}

	private func clearClosingClick() {
		closingMouseDown = nil
		closingClickExpiry?.invalidate()
		closingClickExpiry = nil
		if let closingClickMonitor { events.remove(closingClickMonitor) }
		closingClickMonitor = nil
	}

	func popoverDidClose(_ notification: Notification) {
		tracking = nil
		anchoredScreen = nil
		popoverAnchorWindow?.orderOut(nil)
		if isItemRenderDeferred { render() }
		model.endProviderPickerPresentation()
	}

	/// Menu-bar value, Settings, optional Updates, About, and Quit. The popover
	/// carries no exits.
	func buildMenu() -> NSMenu {
		let menu = NSMenu()
		let shows = NSMenuItem(title: t(DesktopCopy.menuShows), action: nil, keyEquivalent: "")
		let showsMenu = NSMenu()
		for mode in MenuBarValueMode.allCases {
			let item = NSMenuItem(title: mode.label, action: #selector(selectValueMode(_:)), keyEquivalent: "")
			item.target = self
			item.representedObject = mode.rawValue
			item.state = model.preferences.menuBarValue == mode ? .on : .off
			showsMenu.addItem(item)
		}
		shows.submenu = showsMenu
		menu.addItem(shows)
		menu.addItem(.separator())
		let settings = NSMenuItem(title: t(DesktopCopy.menuSettings), action: #selector(showSettings), keyEquivalent: ",")
		settings.target = self
		menu.addItem(settings)
		if let updater = appUpdaterProvider(), updater.isAvailable {
			let titleKey = updater.hasPendingUpdate ? DesktopCopy.menuUpdateAvailable : DesktopCopy.menuCheckForUpdates
			let updates = NSMenuItem(title: t(titleKey), action: #selector(checkForUpdates), keyEquivalent: "")
			updates.target = self
			updates.isEnabled = updater.canCheckForUpdates
			menu.addItem(updates)
		}
		let about = NSMenuItem(title: t(DesktopCopy.menuAbout), action: #selector(showAbout), keyEquivalent: "")
		about.target = self
		menu.addItem(about)
		menu.addItem(.separator())
		let quit = NSMenuItem(title: t(DesktopCopy.menuQuit), action: #selector(quit), keyEquivalent: "q")
		quit.target = self
		menu.addItem(quit)
		return menu
	}

	private func presentMenu() {
		let menu = buildMenu()
		statusItem.menu = menu
		statusItem.button?.performClick(nil)
		statusItem.menu = nil
	}

	func validateMenuItem(_ menuItem: NSMenuItem) -> Bool {
		if menuItem.action == #selector(checkForUpdates) {
			guard let updater = appUpdaterProvider(), updater.isAvailable else { return false }
			return updater.canCheckForUpdates
		}
		return true
	}

	@objc private func selectValueMode(_ sender: NSMenuItem) {
		guard let raw = sender.representedObject as? String, let mode = MenuBarValueMode(rawValue: raw) else { return }
		model.preferences.menuBarValue = mode
	}

	@objc private func showSettings() {
		openSettings()
	}

	@objc private func checkForUpdates() {
		guard let updater = appUpdaterProvider(), updater.isAvailable, updater.canCheckForUpdates else { return }
		activateApp()
		updater.checkForUpdates()
	}

	@objc private func showAbout() {
		NSApp.activate(ignoringOtherApps: true)
		NSApp.orderFrontStandardAboutPanel(options: MenuBarItemController.aboutPanelOptions())
	}

	@objc private func quit() {
		NSApp.terminate(nil)
	}
}

/// Escape closes the settings window from anywhere in it, and focus opens on
/// the window rather than on its close control.
final class SettingsWindow: NSWindow {
	/// Runs after the window closes by any route (Escape, the close button or
	/// a programmatic close), so window-scoped drafts are discarded once.
	var onClose: (@MainActor () -> Void)?

	override func cancelOperation(_ sender: Any?) {
		performClose(sender)
	}

	override func close() {
		super.close()
		onClose?()
	}
}

/// The Settings window's toolbar pages. It reports each selection before and
/// after it happens, and refuses one while a page says it cannot be left (the
/// manual-classification sheet is open) (ux/settings.md 窗口分页).
@MainActor
final class SettingsTabViewController: NSTabViewController {
	var canChangePane: (() -> Bool)?
	var paneWillChange: ((SettingsPane) -> Void)?
	var paneDidChange: ((SettingsPane) -> Void)?

	override func tabView(_ tabView: NSTabView, shouldSelect tabViewItem: NSTabViewItem?) -> Bool {
		guard canChangePane?() ?? true else {
			// Keep the toolbar showing the page that stays.
			let current = tabView.selectedTabViewItem?.identifier as? String
			RunLoop.main.perform(inModes: [.common]) { [weak self] in
				MainActor.assumeIsolated {
					if let current { self?.view.window?.toolbar?.selectedItemIdentifier = NSToolbarItem.Identifier(current) }
				}
			}
			return false
		}
		return super.tabView(tabView, shouldSelect: tabViewItem)
	}

	override func tabView(_ tabView: NSTabView, willSelect tabViewItem: NSTabViewItem?) {
		if let raw = tabViewItem?.identifier as? String, let pane = SettingsPane(rawValue: raw) {
			paneWillChange?(pane)
		}
		super.tabView(tabView, willSelect: tabViewItem)
	}

	override func tabView(_ tabView: NSTabView, didSelect tabViewItem: NSTabViewItem?) {
		super.tabView(tabView, didSelect: tabViewItem)
		if let raw = tabViewItem?.identifier as? String, let pane = SettingsPane(rawValue: raw) {
			paneDidChange?(pane)
		}
	}
}

/// Owns the Settings window: toolbar pages, each one hosting controller kept
/// for the window's lifetime. Switching pages only changes which one shows,
/// so nothing a page still needs acted on is rebuilt or reset; the states that
/// matter live in the App-level controllers anyway (ux/settings.md 窗口分页).
@MainActor
final class SettingsWindowController {
	private(set) var window: SettingsWindow?
	/// The page shown last in this App run; a reopened window comes back to
	/// it, and the first open shows General.
	private(set) var selectedPane: SettingsPane = .general
	private(set) var tabs: SettingsTabViewController?
	private var paneControllers: [SettingsPane: NSHostingController<SettingsPaneView>] = [:]
	private var isResizing = false
	private var refitAfterResize = false
	/// A page changed size while the window was not on screen; the window
	/// fits it once it shows again.
	private var refitWhenVisible = false
	private var occlusionObserver: NSObjectProtocol?
	/// Applies a resize. The system decides whether a requested transition is
	/// drawn: with Reduce Motion on it lands in one step. A test reads the
	/// request here, where it does not depend on that setting.
	var resizeWindow: (NSWindow, NSRect, Bool) -> Void = { window, frame, animate in
		window.setFrame(frame, display: true, animate: animate)
	}
	/// The usable height of the window's screen; with no window, of the main
	/// screen, whose height each page's scroll limit follows. A test fixes it
	/// so a page's fit does not depend on the display the tests run on.
	var visibleScreenHeight: (NSWindow?) -> CGFloat = { window in
		(window?.screen ?? NSScreen.main)?.visibleFrame.height ?? 800
	}
	private let preferences: DesktopPreferences
	private let quotaSettings: QuotaSettingsController
	private let telemetrySettings: TelemetrySettingsController
	private let sessionOrigin: SessionOriginSettingsController?

	init(
		preferences: DesktopPreferences, quotaSettings: QuotaSettingsController, telemetrySettings: TelemetrySettingsController,
		sessionOrigin: SessionOriginSettingsController? = nil
	) {
		self.preferences = preferences
		self.quotaSettings = quotaSettings
		self.telemetrySettings = telemetrySettings
		self.sessionOrigin = sessionOrigin
	}

	isolated deinit {
		tearDown()
	}

	/// Sessions exists only with its controller.
	var panes: [SettingsPane] {
		SettingsPane.allCases.filter { $0 != .sessions || sessionOrigin != nil }
	}

	/// The hosting controller of one page; the same instance for as long as
	/// the window exists.
	func paneController(_ pane: SettingsPane) -> NSViewController? {
		paneControllers[pane]
	}

	/// A page's natural size: its SwiftUI ideal size at the window's width.
	func naturalSize(of pane: SettingsPane) -> NSSize? {
		paneControllers[pane]?.sizeThatFits(in: NSSize(width: 460, height: CGFloat.greatestFiniteMagnitude))
	}

	/// The size the tab controller resizes the window to when it shows a page.
	private func measure(_ pane: SettingsPane) {
		// A view that stretches reports an unbounded height; never size a
		// window from it.
		guard let hosting = paneControllers[pane], let size = naturalSize(of: pane), size.height > 0, size.height.isFinite else { return }
		hosting.preferredContentSize = NSSize(width: 460, height: size.height.rounded(.up))
	}

	/// Shows the window on the remembered page, or on `pane` when another
	/// surface needs to open one page directly.
	func show(pane: SettingsPane? = nil) {
		let wasVisible = window?.isVisible == true
		if window == nil {
			makeWindow()
		}
		if let pane {
			select(pane)
		}
		NSApp.activate(ignoringOtherApps: true)
		window?.makeKeyAndOrderFront(nil)
		window?.makeFirstResponder(nil)
		refitIfShownAgain()
		let quotaSettings = quotaSettings
		if !wasVisible {
			let telemetrySettings = telemetrySettings
			Task { await quotaSettings.load() }
			Task { await telemetrySettings.load() }
		}
		Task { await quotaSettings.refreshNotificationPermission() }
		if let sessionOrigin {
			Task { await sessionOrigin.open() }
		}
	}

	/// Selects a page the way a toolbar click does: refused while the sheet
	/// is open.
	func select(_ pane: SettingsPane) {
		guard let tabs, let index = panes.firstIndex(of: pane) else { return }
		tabs.selectedTabViewItemIndex = index
	}

	/// Takes the window down: ends a sheet, closes the window (discarding its
	/// drafts once) and detaches the pages, the tabs and every closure that
	/// reaches back here, so nothing of a closed window stays in AppKit's
	/// layout and display cycle. The App-level controllers keep every state
	/// that matters; the next `show()` builds the window again on the page
	/// shown last. A hidden window (ordered out, or the App hidden) is closed
	/// too, so its drafts are discarded as for a visible one.
	func tearDown() {
		tearDown(afterClose: false)
	}

	/// `afterClose` is true only when the window's own close runs this.
	private func tearDown(afterClose: Bool) {
		guard let window else { return }
		// The close below runs `onClose` again; that call returns here.
		self.window = nil
		if let sheet = window.attachedSheet {
			window.endSheet(sheet)
		}
		if !afterClose {
			// Discards the window's drafts once, through `onClose`.
			window.close()
		}
		window.onClose = nil
		if let occlusionObserver {
			NotificationCenter.default.removeObserver(occlusionObserver)
		}
		occlusionObserver = nil
		window.contentViewController = nil
		// The toolbar is the tab controller's.
		window.toolbar = nil
		if let tabs {
			tabs.canChangePane = nil
			tabs.paneWillChange = nil
			tabs.paneDidChange = nil
			// The shown page last, so removing the others selects nothing new.
			let shown = tabs.tabView.selectedTabViewItem
			for item in tabs.tabViewItems where item !== shown {
				tabs.removeTabViewItem(item)
			}
			for item in tabs.tabViewItems {
				tabs.removeTabViewItem(item)
			}
		}
		tabs = nil
		paneControllers.removeAll()
		refitWhenVisible = false
		// AppKit may still be inside this window's close; the emptied window
		// object goes away on the next run-loop turn.
		RunLoop.main.perform(inModes: [.common]) { withExtendedLifetime(window) {} }
	}

	private func makeWindow() {
		let tabs = SettingsTabViewController()
		tabs.tabStyle = .toolbar
		// The tab controller's own transitions resize the window to a size
		// measured before the incoming page is laid out; the window
		// controller animates the resize to the measured page instead.
		tabs.transitionOptions = []
		for pane in panes {
			let hosting = NSHostingController(
				rootView: SettingsPaneView(
					pane: pane, preferences: preferences, quotaSettings: quotaSettings,
					telemetrySettings: telemetrySettings, sessionOrigin: sessionOrigin,
					onNaturalHeight: { [weak self] _ in self?.paneContentChanged(pane) },
					screenLimit: { [weak self] in
						self.map { SettingsPaneView.maximumHeight(visibleHeight: $0.visibleScreenHeight(nil)) } ?? SettingsPaneView.maximumHeight
					}
				)
			)
			// No constraints or SwiftUI-managed preferred size: the controller
			// measures each page and sets its preferred size, so resizing the
			// window never feeds back into another constraint pass and the tab
			// controller's transition already targets the incoming page.
			hosting.sizingOptions = []
			hosting.title = pane.title
			let item = NSTabViewItem(viewController: hosting)
			item.identifier = pane.rawValue
			item.label = pane.title
			item.image = NSImage(systemSymbolName: pane.symbol, accessibilityDescription: nil)
			tabs.addTabViewItem(item)
			paneControllers[pane] = hosting
		}
		if !panes.contains(selectedPane) { selectedPane = .general }
		tabs.selectedTabViewItemIndex = panes.firstIndex(of: selectedPane) ?? 0
		tabs.canChangePane = { [weak sessionOrigin] in !(sessionOrigin?.isManaging ?? false) }
		tabs.paneWillChange = { [weak self] pane in self?.measure(pane) }
		tabs.paneDidChange = { [weak self] pane in self?.paneDidChange(pane) }

		let created = SettingsWindow(contentViewController: tabs)
		created.styleMask = [.titled, .closable]
		created.toolbarStyle = .preference
		created.title = selectedPane.title
		created.isReleasedWhenClosed = false
		// The App-level controller keeps the operation and discards only the
		// window's drafts; the closed window is then taken down.
		created.onClose = { [weak self, weak sessionOrigin] in
			sessionOrigin?.windowClosed()
			self?.tearDown(afterClose: true)
		}
		// Showing again after the App was hidden fits a page that changed
		// while the window was off screen.
		occlusionObserver = NotificationCenter.default.addObserver(
			forName: NSWindow.didChangeOcclusionStateNotification, object: created, queue: .main
		) { [weak self] _ in
			MainActor.assumeIsolated { self?.refitIfShownAgain() }
		}
		window = created
		self.tabs = tabs
		fitSelectedPane(animate: false)
		created.center()
	}

	private func paneDidChange(_ pane: SettingsPane) {
		selectedPane = pane
		guard let window else { return }
		window.title = pane.title
		fitSelectedPane(animate: window.isVisible)
	}

	/// A page that grows or shrinks while shown (a warning row appearing)
	/// resizes the window after the SwiftUI update that changed it. A window
	/// that is not on screen is not resized; it fits the page when it shows
	/// again.
	private func paneContentChanged(_ pane: SettingsPane) {
		guard pane == selectedPane, let window else { return }
		guard window.isVisible else {
			refitWhenVisible = true
			return
		}
		// A run-loop turn, not the main queue: it also runs inside a nested
		// run loop such as a modal sheet's.
		RunLoop.main.perform(inModes: [.common]) { [weak self] in
			MainActor.assumeIsolated {
				guard let self, pane == self.selectedPane, let window = self.window else { return }
				guard window.isVisible else {
					self.refitWhenVisible = true
					return
				}
				self.fitSelectedPane(animate: false)
			}
		}
	}

	private func refitIfShownAgain() {
		guard refitWhenVisible, window?.isVisible == true else { return }
		refitWhenVisible = false
		fitSelectedPane(animate: false)
	}

	private func fitSelectedPane(animate: Bool) {
		measure(selectedPane)
		guard let size = paneControllers[selectedPane]?.preferredContentSize else { return }
		fit(size, animate: animate)
	}

	/// Sizes the content to the page's natural height, keeping the top edge
	/// in place; a page taller than the screen scrolls inside instead.
	private func fit(_ size: NSSize, animate: Bool) {
		guard let window, let contentView = window.contentView, size.height > 0 else { return }
		// An animated resize runs the run loop; a size report arriving during
		// it waits until that resize ends.
		guard !isResizing else {
			refitAfterResize = true
			return
		}
		let chrome = window.frame.height - contentView.frame.height
		let available = visibleScreenHeight(window)
		let height = min(size.height, available - chrome)
		let width: CGFloat = 460
		guard abs(contentView.frame.height - height) > 0.5 || abs(contentView.frame.width - width) > 0.5 else { return }
		let frameHeight = height + chrome
		let frame = NSRect(
			x: window.frame.minX, y: window.frame.maxY - frameHeight,
			width: width + (window.frame.width - contentView.frame.width), height: frameHeight
		)
		isResizing = true
		resizeWindow(window, frame, animate)
		isResizing = false
		if refitAfterResize {
			refitAfterResize = false
			fitSelectedPane(animate: false)
		}
	}
}
