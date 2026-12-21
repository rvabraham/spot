import SwiftUI
import UserNotifications

private final class TerminalNotifications: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    private var actions: [String: (tab: String, open: () -> Void)] = [:]
    private var badgeCount = 0
    private var activitySound: NSSound?
    var reopenWorkspace: (() -> Void)?
    var openSettings: (() -> Void)?
    private var statusItem: NSStatusItem?

    func applicationDidFinishLaunching(_ notification: Notification) {
        UNUserNotificationCenter.current().delegate = self
        if let value = UserDefaults.standard.string(forKey: SpotAppIcon.preference),
           let icon = SpotAppIcon(rawValue: value) {
            icon.apply()
        }
        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(refreshAppIcon), name: UserDefaults.didChangeNotification, object: UserDefaults.standard)
        center.addObserver(self, selector: #selector(refreshAppIcon), name: NSWindow.didBecomeKeyNotification, object: nil)
        center.addObserver(self, selector: #selector(windowWillClose), name: NSWindow.willCloseNotification, object: nil)
        refreshAppIcon()
    }

    @objc private func windowWillClose() {
        DispatchQueue.main.async { self.refreshAppIcon() }
    }

    @objc private func refreshAppIcon() {
        let value = UserDefaults.standard.string(forKey: AppIconVisibility.preference)
        let visibility = value.flatMap(AppIconVisibility.init(rawValue:)) ?? .dockAndMenuBar
        let hasOpenWindows = NSApp.windows.contains { ($0.isVisible || $0.isMiniaturized) && $0.canBecomeKey }
        let policy = visibility.activationPolicy(hasOpenWindows: hasOpenWindows)
        if NSApp.activationPolicy() != policy { NSApp.setActivationPolicy(policy) }

        if visibility.showsMenuBarIcon, statusItem == nil {
            let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
            item.button?.image = NSImage(systemSymbolName: "terminal", accessibilityDescription: "Spot")
            let menu = NSMenu()
            for (title, action) in [("Open Spot", #selector(openFromStatusItem)),
                                    ("Settings…", #selector(settingsFromStatusItem))] {
                menu.addItem(withTitle: title, action: action, keyEquivalent: "").target = self
            }
            menu.addItem(.separator())
            menu.addItem(withTitle: "Quit Spot", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "").target = NSApp
            item.menu = menu
            statusItem = item
        } else if !visibility.showsMenuBarIcon, let statusItem {
            NSStatusBar.system.removeStatusItem(statusItem)
            self.statusItem = nil
        }
    }

    @objc private func openFromStatusItem() {
        NSApp.setActivationPolicy(.regular)
        NSApp.activate()
        reopenWorkspace?()
    }

    @objc private func settingsFromStatusItem() {
        NSApp.setActivationPolicy(.regular)
        NSApp.activate()
        openSettings?()
    }

    func applicationDidBecomeActive(_ notification: Notification) { clearBadge() }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        guard !flag, let reopenWorkspace else { return true }
        reopenWorkspace()
        return false
    }

    func clearBadge() {
        badgeCount = 0
        NSApp.dockTile.badgeLabel = nil
    }

    func deliverEffects(_ event: ActivityNotificationEvent) {
        let defaults = UserDefaults.standard
        if event.allows(.badge), !NSApp.isActive,
           defaults.object(forKey: NotificationPreference.badge) as? Bool ?? true {
            badgeCount += 1
            NSApp.dockTile.badgeLabel = String(badgeCount)
        }
        if event.allows(.sound), defaults.object(forKey: NotificationPreference.sound) as? Bool ?? true,
           let sound = NSSound(named: "Glass")?.copy() as? NSSound {
            activitySound?.stop()
            sound.volume = Float(defaults.object(forKey: NotificationPreference.volume) as? Double ?? NotificationPreference.defaultVolume)
            activitySound = sound
            sound.play()
        }
    }

    func deliver(_ tab: String, _ notice: Workspace.TerminalNotice) {
        let center = UNUserNotificationCenter.current()
        let id = UUID().uuidString
        actions[id] = (tab, notice.open)
        let content = UNMutableNotificationContent()
        content.title = notice.title
        content.body = notice.body
        center.requestAuthorization(options: [.alert]) { granted, _ in
            DispatchQueue.main.async {
                guard self.actions[id] != nil else { return }
                guard granted else { self.actions.removeValue(forKey: id); return }
                center.add(UNNotificationRequest(identifier: id, content: content, trigger: nil)) { error in
                    DispatchQueue.main.async {
                        if error != nil { self.actions.removeValue(forKey: id) }
                        if self.actions[id] == nil { center.removeDeliveredNotifications(withIdentifiers: [id]) }
                    }
                }
            }
        }
    }

    func remove(tab: String) {
        let ids = actions.compactMap { $0.value.tab == tab ? $0.key : nil }
        guard !ids.isEmpty else { return }
        for id in ids { actions.removeValue(forKey: id) }
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: ids)
        center.removeDeliveredNotifications(withIdentifiers: ids)
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .list])
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler completionHandler: @escaping () -> Void) {
        DispatchQueue.main.async {
            let open = self.actions.removeValue(forKey: response.notification.request.identifier)?.open
            if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
                NSApp.activate()
                open?()
            }
            completionHandler()
        }
    }
}

private struct WorkspaceFocusKey: FocusedValueKey {
    typealias Value = Workspace
}

extension FocusedValues {
    fileprivate var workspace: Workspace? {
        get { self[WorkspaceFocusKey.self] }
        set { self[WorkspaceFocusKey.self] = newValue }
    }
}

@main
struct SpotApp: App {
    private static let serverRoot = FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/Application Support/spot/Server")
    @NSApplicationDelegateAdaptor(TerminalNotifications.self) private var notifications
    @StateObject private var workspace = Workspace(serverRoot: SpotApp.serverRoot)
    @StateObject private var quickTerminal = QuickTerminal()
    @StateObject private var appUpdates = AppUpdates()
    @AppStorage("Workspace.appearance") private var appearance = SpotAppearance.system
    @AppStorage("Workspace.terminalFontPointSize") private var fontSize = 12.0
    @AppStorage(ShortcutPreferences.key) private var shortcutOverrides = Data()
    @AppStorage(QuickTerminalShortcut.preferenceKey) private var quickShortcut = Data()
    @AppStorage(NotificationPreference.badge) private var notificationBadge = true
    @AppStorage(WorkspacePreference.showWindowAtLaunch) private var showWindowAtLaunch = true
    @State private var didOpenWorkspace = false
    @State private var firstRunOnboarding = SpotOnboarding.isRequested(in: ProcessInfo.processInfo.arguments)
    @State private var settingsDestination = SettingsDestination.general
    @State private var showPairing = false
    private struct PairingJoinPresentation: Identifiable {
        let id = UUID()
        let invitation: String
    }
    @State private var pairingJoin: PairingJoinPresentation?
    @State private var pendingPairedHost: SSHRemoteHost?
    @State private var pairingFailure: String?
    @State private var aboutWorkspaceFrame: CGRect?
    @State private var additionalWindows: [UUID: Workspace] = [:]
    @State private var pendingSessionLink: String?
    @Environment(\.openWindow) private var openWindow
    @FocusedValue(\.workspace) private var focusedWorkspace

    private var activeWorkspace: Workspace { focusedWorkspace ?? workspace }

    private func showSettings(_ destination: SettingsDestination) {
        settingsDestination = destination
        workspace.refreshLocalServerStatus()
        openWindow(id: "settings")
    }

    private func openPairing() {
        workspace.start()
        workspace.refreshLocalServerStatus()
        openWindow(id: "settings")
        showPairing = true
    }

    private func openPairingJoin(_ invitation: String = "") {
        firstRunOnboarding = false
        openWindow(id: "workspace")
        pairingJoin = PairingJoinPresentation(invitation: invitation)
    }

    private func openWorkspaceURL(_ url: URL) {
        if let invitation = PairingInvitation.link(from: url) {
            openPairingJoin(invitation)
        } else if let endpoint = RemoteHosts.pairedEndpoint(url) {
            firstRunOnboarding = false
            pendingPairedHost = workspace.remoteHosts.hosts.first { $0.address == endpoint }
            if pendingPairedHost == nil {
                pairingFailure = "This paired device is not saved on this Mac. Ask the server for a new pairing link."
            }
            openPendingPairedHost()
        } else if let id = WorkspaceSessionLink.sessionID(from: url) {
            pendingSessionLink = id
            openPendingSessionLink()
        }
    }

    private func openPendingPairedHost() {
        guard let pendingPairedHost, workspace.currentSession != nil, !workspace.modifying else { return }
        self.pendingPairedHost = nil
        workspace.connectHost(pendingPairedHost)
    }

    private func menuShortcut(_ action: String, _ defaultChord: String) -> KeyboardShortcut? {
        let chord = ShortcutPreferences.overrides(from: shortcutOverrides)["\(action):\(defaultChord)"] ?? defaultChord
        return WorkspaceView.keyboardShortcut(chord)
    }

    private func menuAction(_ title: String, _ action: String, shortcut: String? = nil) -> some View {
        WorkspaceMenuAction(title: title, action: action, workspace: activeWorkspace)
            .keyboardShortcut(shortcut.flatMap { menuShortcut(action, $0) })
    }

    var body: some Scene {
        Window(firstRunOnboarding ? SpotOnboarding.windowTitle : "Spot", id: "workspace") {
            Group {
                if firstRunOnboarding {
                    SpotOnboarding(appearance: $appearance, showSettings: showSettings, openPairing: openPairing) { firstRunOnboarding = false }
                        .preferredColorScheme(appearance.colorScheme)
                } else {
                    workspaceContent(workspace)
                        .onChange(of: workspace.currentSession) { _, _ in
                            openPendingSessionLink()
                            openPendingPairedHost()
                        }
                        .onChange(of: workspace.modifying) { _, _ in openPendingPairedHost() }
                        .onChange(of: workspace.sessions.map(\.id)) { _, _ in openPendingSessionLink() }
                        .onAppear {
                            appUpdates.start()
                            quickTerminal.onShortcut = { [weak workspace] in workspace?.perform("client.quick_terminal.toggle") }
                            quickTerminal.register(QuickTerminalShortcut.decode(quickShortcut))
                            if !didOpenWorkspace && !showWindowAtLaunch {
                                DispatchQueue.main.async { workspace.window?.orderOut(nil) }
                            }
                            didOpenWorkspace = true
                        }
                }
            }
            .onOpenURL(perform: openWorkspaceURL)
            .sheet(item: $pairingJoin, onDismiss: openPendingPairedHost) { presentation in
                PairingJoinSheet(helper: PairingInvitation.helper(in: .main),
                                 state: Self.serverRoot.appendingPathComponent("run/state"), connect: { address, label in
                    do {
                        pendingPairedHost = try workspace.remoteHosts.savePaired(address, name: label)
                    } catch {
                        pairingFailure = error.localizedDescription
                    }
                }, invitation: presentation.invitation)
            }
            .alert("Could Not Connect Paired Device", isPresented: Binding(get: { pairingFailure != nil }, set: {
                if !$0 { pairingFailure = nil }
            })) { Button("OK") { pairingFailure = nil } } message: { Text(pairingFailure ?? "") }
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: firstRunOnboarding ? 1120 : 1040, height: firstRunOnboarding ? 760 : 720)
        .commands {
            CommandGroup(replacing: .appInfo) {
                Button("About Spot") {
                    aboutWorkspaceFrame = activeWorkspace.window?.frame
                    openWindow(id: "about")
                }
                Button("Check for Updates…") {
                    let target = activeWorkspace
                    appUpdates.check(quiet: false) { [weak target] in target?.showAppUpdateResult($0) }
                }
                .disabled(!appUpdates.canCheck)
                if appUpdates.canInstall {
                    menuAction("Install Update", "client.update.accept", shortcut: "cmd+shift+u")
                    menuAction("Relaunch when Idle", "client.update.accept_when_idle", shortcut: "alt+cmd+shift+u")
                }
            }
            CommandGroup(replacing: .appSettings) {
                Button("Settings…") { showSettings(.general) }
                    .keyboardShortcut(menuShortcut("client.settings", "cmd+,"))
            }
            CommandGroup(after: .help) {
                menuAction("Open Onboarding Session…", "client.onboarding")
            }
            CommandGroup(replacing: .newItem) {
                menuAction("New Session", "session.new", shortcut: "cmd+n")
                Button("New Window") {
                    if activeWorkspace.currentSession == nil || activeWorkspace.window?.isVisible != true {
                        openWindow(id: "workspace")
                    }
                    else { activeWorkspace.perform("client.window.new") }
                }
                .keyboardShortcut(menuShortcut("client.window.new", "cmd+shift+n"))
                menuAction("Add Remote Host…", "client.host.add")
                Button("Pair with a Server…") { openPairingJoin() }
                menuAction("New Tab", "client.tab.new", shortcut: "cmd+t")
                Button("Go to Directory…") {
                    let panel = NSOpenPanel()
                    panel.canChooseFiles = false
                    panel.canChooseDirectories = true
                    if panel.runModal() == .OK, let path = panel.url?.path {
                        activeWorkspace.perform("pane.go_to_directory", value: path)
                    }
                }
                .disabled(!activeWorkspace.supports("pane.go_to_directory") || activeWorkspace.currentRemoteHost != nil)
                Divider()
                menuAction("Close", "client.close")
                menuAction("Close Tab", "client.tab.close", shortcut: "alt+cmd+w")
                menuAction("Close Session", "session.close")
                menuAction("Undo Close", "session.undo_close", shortcut: "cmd+shift+t")
                menuAction("Close Window", "client.window.close", shortcut: "cmd+shift+w")
            }
            CommandGroup(after: .toolbar) {
                menuAction("Toggle Quick Terminal", "client.quick_terminal.toggle")
                menuAction("Command Palette…", "client.palette.toggle", shortcut: "cmd+shift+p")
                menuAction("Change Session…", "session.switch", shortcut: "cmd+k")
                menuAction("Refresh Sessions", "session.refresh", shortcut: "cmd+r")
                Divider()
                Menu("Pane") {
                    menuAction("Split Left", "pane.split.left")
                    menuAction("Split Right", "pane.split.right")
                    menuAction("Split Up", "pane.split.up")
                    menuAction("Split Down", "pane.split.down")
                    menuAction("Split Best Fit", "pane.split.auto")
                    Divider()
                    menuAction("Float Pane", "pane.float")
                    menuAction("Minimize Floating Window", "pane.minimize_floating")
                    menuAction("Minimize All Floating Windows", "pane.minimize_all_floating")
                    menuAction("Zoom Pane", "pane.zoom")
                    Divider()
                    menuAction("Focus Left", "pane.focus.left")
                    menuAction("Focus Right", "pane.focus.right")
                    menuAction("Focus Up", "pane.focus.up")
                    menuAction("Focus Down", "pane.focus.down")
                    menuAction("Focus Previous Pane", "pane.focus_previous")
                    menuAction("Focus Next Pane", "pane.focus_next")
                    Divider()
                    menuAction("Move Pane Left", "pane.move.left")
                    menuAction("Move Pane Right", "pane.move.right")
                    menuAction("Move Pane Up", "pane.move.up")
                    menuAction("Move Pane Down", "pane.move.down")
                }
                Menu("Customize View") {
                    Menu("Toolbar Layout") {
                        ForEach(WorkspaceToolbarPlacement.allCases, id: \.self) { placement in
                            menuAction(placement.rawValue.capitalized, placement.actionID)
                        }
                    }
                }
                menuAction("Navigate Back", "client.navigate.back", shortcut: "alt+cmd+[")
                menuAction("Navigate Forward", "client.navigate.forward", shortcut: "alt+cmd+]")
                Divider()
                menuAction("Reset Font Size", "client.font.reset", shortcut: "cmd+0")
                menuAction("Increase Font Size", "client.font.increase", shortcut: "cmd+=")
                menuAction("Decrease Font Size", "client.font.decrease", shortcut: "cmd+-")
                Divider()
                menuAction("Toggle Sidebar", "client.sidebar.toggle", shortcut: "cmd+/")
                menuAction("Toggle Activity", "client.sidebar.activity.toggle", shortcut: "cmd+.")
                menuAction("Focus Tab Filter", "client.sidebar.filter.focus", shortcut: "alt+cmd+f")
                menuAction("Reveal Toolbar", "client.toolbar.reveal", shortcut: "alt+cmd+t")
                menuAction("Reveal Pane Header", "client.pane_header.reveal", shortcut: "alt+cmd+shift+t")
            }
            CommandGroup(after: .windowArrangement) {
                menuAction("Show Previous Tab", "client.tab.previous", shortcut: "cmd+shift+[")
                menuAction("Show Next Tab", "client.tab.next", shortcut: "cmd+shift+]")
            }
        }

        WindowGroup("Spot", id: "additional-workspace", for: UUID.self) { id in
            if let key = id.wrappedValue, let target = additionalWindows[key] {
                workspaceContent(target)
                    .onDisappear { additionalWindows.removeValue(forKey: key) }
            } else {
                AdditionalWorkspace(primary: workspace, content: workspaceContent)
            }
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1040, height: 720)
        .commandsRemoved()

        Window(SpotOnboarding.windowTitle, id: "onboarding") {
            SpotOnboardingWindow(appearance: $appearance, showSettings: showSettings, openPairing: openPairing)
                .preferredColorScheme(appearance.colorScheme)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1120, height: 760)

        Window("Settings", id: "settings") {
            SpotSettingsView(destination: $settingsDestination, appearance: $appearance, fontSize: $fontSize,
                             remoteHosts: workspace.remoteHosts, serverStatus: workspace.localServerStatus,
                             retryRemoteHost: { workspace.connectHost($0) },
                             useBundledServer: workspace.useBundledServer,
                             serverStartupFailure: workspace.serverStartupFailure,
                             updateServerChannel: { workspace.updateServerChannel($0) },
                             serverUpdateFailure: workspace.serverUpdateFailure,
                             stopServer: workspace.canStopLocalServer ? workspace.stopLocalServer : nil,
                             startServer: workspace.serverStopped ? workspace.startStoppedServer : nil,
                             setClientLabel: workspace.currentSession != nil ? workspace.setClientLabel : nil,
                             copyVersionInfo: { workspace.perform("client.version.copy") }, appUpdates: appUpdates,
                             deliverTailscaleNotification: { event, body in
                                 notifications.deliver("tailscale", .init(title: event.title, body: body) {
                                     showSettings(.server)
                                 })
                             },
                             showPairing: $showPairing, requestPairing: workspace.requestPairing)
                .preferredColorScheme(appearance.colorScheme)
                .ignoresSafeArea(.container, edges: .top)
                .onAppear {
                    notifications.reopenWorkspace = { openWindow(id: "workspace") }
                    notifications.openSettings = { showSettings(.general) }
                }
                .onChange(of: quickShortcut) { _, data in quickTerminal.register(QuickTerminalShortcut.decode(data)) }
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 740, height: 520)

        Window("About Spot", id: "about") {
            VStack(spacing: 3) {
                Image(nsImage: NSApplication.shared.applicationIconImage)
                    .resizable().frame(width: 72, height: 72)
                    .accessibilityLabel("Spot icon")
                    .padding(.bottom, 9)
                Text("Spot").font(.headline)
                    .padding(.bottom, 3)
                Text("Version \(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "development")")
                if let version = Bundle(url: ServerVersions.bundledHelper(in: .main))?
                    .object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String {
                    Text("Spot Server \(version)").foregroundStyle(.secondary)
                }
                Button("What’s new") {
                    NSWorkspace.shared.open(URL(string: "https://github.com/rvabraham/spot/releases")!)
                }
                .buttonStyle(.plain)
                .foregroundStyle(Color.accentColor)
                Button("Copy Version Info", systemImage: "document.on.clipboard") {
                    workspace.perform("client.version.copy")
                }
                .controlSize(.small)
                .padding(.top, 8)
            }
            .font(.system(size: 12))
            .frame(width: 280, height: 212, alignment: .top)
            .background(Color(nsColor: .windowBackgroundColor))
            .background(AboutWindowAnchor(workspaceFrame: aboutWorkspaceFrame))
            .preferredColorScheme(appearance.colorScheme)
        }
        .windowStyle(.hiddenTitleBar)
        .windowResizability(.contentSize)
    }

    private func workspaceContent(_ target: Workspace, primary: Workspace? = nil) -> some View {
        WorkspaceView(workspace: target, primary: primary)
            .focusedSceneValue(\.workspace, target)
            .preferredColorScheme(appearance.colorScheme)
            .onAppear {
                notifications.reopenWorkspace = { openWindow(id: "workspace") }
                notifications.openSettings = { showSettings(.general) }
                target.fontSize = fontSize
                target.openSettings = showSettings
                target.appUpdates = appUpdates
                target.openOnboarding = { openWindow(id: "onboarding") }
                target.openPairing = openPairing
                target.toggleQuickTerminal = toggleQuickTerminal
                target.openNewWindow = { [weak target] in
                    guard let target else { return }
                    let id = UUID()
                    let next = Workspace(remoteHosts: target.remoteHosts)
                    next.start(sharingLocalServerWith: target)
                    additionalWindows[id] = next
                    openWindow(id: "additional-workspace", value: id)
                }
                target.deliverTerminalNotification = notifications.deliver
                target.removeTerminalNotifications = notifications.remove
                target.deliverActivityEffects = notifications.deliverEffects
            }
            .onChange(of: fontSize) { _, size in target.fontSize = size }
            .onChange(of: notificationBadge) { _, enabled in if !enabled { notifications.clearBadge() } }
    }

    private func toggleQuickTerminal() {
        quickTerminal.toggle(primary: workspace) { target in
            target.fontSize = fontSize
            target.openSettings = showSettings
            target.appUpdates = appUpdates
            target.openOnboarding = { openWindow(id: "onboarding") }
            target.openPairing = openPairing
            target.toggleQuickTerminal = toggleQuickTerminal
            target.deliverTerminalNotification = notifications.deliver
            target.removeTerminalNotifications = notifications.remove
            target.deliverActivityEffects = notifications.deliverEffects
        }
    }

    private func openPendingSessionLink() {
        guard workspace.currentRemoteHost == nil, let pendingSessionLink,
              let session = workspace.sessions.first(where: { $0.id.caseInsensitiveCompare(pendingSessionLink) == .orderedSame })
        else { return }
        self.pendingSessionLink = nil
        workspace.switchSession(session.id)
    }
}

private struct SpotOnboardingWindow: View {
    @Binding var appearance: SpotAppearance
    let showSettings: (SettingsDestination) -> Void
    let openPairing: () -> Void
    @Environment(\.openWindow) private var openWindow
    @Environment(\.dismissWindow) private var dismissWindow

    var body: some View {
        SpotOnboarding(appearance: $appearance, showSettings: showSettings, openPairing: openPairing) {
            openWindow(id: "workspace")
            dismissWindow(id: "onboarding")
        }
    }
}

private struct WorkspaceMenuAction: View {
    let title: String
    let action: String
    @ObservedObject var workspace: Workspace

    var body: some View {
        Button(title) { workspace.perform(action) }
            .disabled(!workspace.supports(action))
    }
}

private struct AdditionalWorkspace<Content: View>: View {
    @StateObject private var workspace: Workspace
    let primary: Workspace
    let content: (Workspace, Workspace?) -> Content

    init(primary: Workspace, content: @escaping (Workspace, Workspace?) -> Content) {
        _workspace = StateObject(wrappedValue: Workspace(remoteHosts: primary.remoteHosts))
        self.primary = primary
        self.content = content
    }

    var body: some View { content(workspace, primary) }
}
