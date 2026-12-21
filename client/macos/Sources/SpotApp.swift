import SwiftUI
import UserNotifications

private final class TerminalNotifications: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    private var actions: [String: () -> Void] = [:]

    func applicationDidFinishLaunching(_ notification: Notification) {
        UNUserNotificationCenter.current().delegate = self
    }

    func deliver(_ title: String, _ body: String, open: @escaping () -> Void) {
        let center = UNUserNotificationCenter.current()
        let id = UUID().uuidString
        actions[id] = open
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        center.requestAuthorization(options: [.alert]) { granted, _ in
            guard granted else {
                DispatchQueue.main.async { self.actions.removeValue(forKey: id) }
                return
            }
            center.add(UNNotificationRequest(identifier: id, content: content, trigger: nil)) { error in
                if error != nil { DispatchQueue.main.async { self.actions.removeValue(forKey: id) } }
            }
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .list])
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler completionHandler: @escaping () -> Void) {
        DispatchQueue.main.async {
            let open = self.actions.removeValue(forKey: response.notification.request.identifier)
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
    @NSApplicationDelegateAdaptor(TerminalNotifications.self) private var notifications
    @StateObject private var workspace = Workspace(serverRoot: FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/Application Support/spot/Server"))
    @AppStorage("Workspace.appearance") private var appearance = SpotAppearance.system
    @AppStorage("Workspace.terminalFontPointSize") private var fontSize = 12.0
    @State private var settingsDestination = SettingsDestination.general
    @Environment(\.openWindow) private var openWindow
    @FocusedValue(\.workspace) private var focusedWorkspace

    private var activeWorkspace: Workspace { focusedWorkspace ?? workspace }

    private func showSettings(_ destination: SettingsDestination) {
        settingsDestination = destination
        workspace.refreshLocalServerStatus()
        openWindow(id: "settings")
    }

    private func menuAction(_ title: String, _ action: String) -> some View {
        WorkspaceMenuAction(title: title, action: action, workspace: activeWorkspace)
    }

    var body: some Scene {
        Window("Spot", id: "workspace") {
            workspaceContent(workspace)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1040, height: 720)
        .commands {
            CommandGroup(replacing: .appInfo) {
                Button("About Spot") { openWindow(id: "about") }
            }
            CommandGroup(replacing: .appSettings) {
                Button("Settings…") { showSettings(.general) }
                    .keyboardShortcut(",", modifiers: .command)
            }
            CommandGroup(replacing: .newItem) {
                menuAction("New Session", "session.new").keyboardShortcut("n")
                menuAction("New Window", "client.window.new").keyboardShortcut("n", modifiers: [.command, .shift])
                menuAction("Add Remote Host…", "client.host.add")
                menuAction("New Tab", "client.tab.new").keyboardShortcut("t")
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
                menuAction("Close Tab", "client.tab.close").keyboardShortcut("w", modifiers: [.option, .command])
                menuAction("Close Session", "session.close")
                menuAction("Close Window", "client.window.close").keyboardShortcut("w", modifiers: [.command, .shift])
            }
            CommandGroup(after: .toolbar) {
                menuAction("Command Palette…", "client.palette.toggle").keyboardShortcut("p", modifiers: [.command, .shift])
                menuAction("Change Session…", "session.switch").keyboardShortcut("k")
                menuAction("Refresh Sessions", "session.refresh").keyboardShortcut("r")
                Divider()
                Menu("Pane") {
                    menuAction("Split Left", "pane.split.left")
                    menuAction("Split Right", "pane.split.right")
                    menuAction("Split Up", "pane.split.up")
                    menuAction("Split Down", "pane.split.down")
                    menuAction("Split Best Fit", "pane.split.auto")
                    Divider()
                    menuAction("Float Pane", "pane.float")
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
                Button("Customize View") { showSettings(.appearance) }
                Divider()
                menuAction("Reset Font Size", "client.font.reset").keyboardShortcut("0")
                menuAction("Increase Font Size", "client.font.increase").keyboardShortcut("=")
                menuAction("Decrease Font Size", "client.font.decrease").keyboardShortcut("-")
                Divider()
                menuAction("Toggle Sidebar", "client.sidebar.toggle").keyboardShortcut("/")
                menuAction("Toggle Activity", "client.sidebar.activity.toggle").keyboardShortcut(".")
                menuAction("Focus Tab Filter", "client.sidebar.filter.focus").keyboardShortcut("f", modifiers: [.option, .command])
                menuAction("Reveal Toolbar", "client.toolbar.reveal").keyboardShortcut("t", modifiers: [.option, .command])
                menuAction("Reveal Pane Header", "client.pane_header.reveal")
                    .keyboardShortcut("t", modifiers: [.option, .command, .shift])
            }
        }

        WindowGroup("Spot", id: "additional-workspace") {
            AdditionalWorkspace(primary: workspace, content: workspaceContent)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1040, height: 720)
        .commandsRemoved()

        Window("Settings", id: "settings") {
            SpotSettingsView(destination: $settingsDestination, appearance: $appearance, fontSize: $fontSize,
                             remoteHosts: workspace.remoteHosts, serverStatus: workspace.localServerStatus,
                             retryRemoteHost: { workspace.connectHost($0) },
                             useBundledServer: workspace.useBundledServer,
                             serverStartupFailure: workspace.serverStartupFailure,
                             updateServerChannel: { workspace.updateServerChannel($0) },
                             serverUpdateFailure: workspace.serverUpdateFailure)
                .preferredColorScheme(appearance.colorScheme)
                .ignoresSafeArea(.container, edges: .top)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 740, height: 520)

        Window("About Spot", id: "about") {
            VStack(spacing: 7) {
                Image(nsImage: NSApplication.shared.applicationIconImage)
                    .resizable().frame(width: 64, height: 64)
                    .accessibilityLabel("Spot icon")
                    .padding(.bottom, 7)
                Text("Spot").font(.headline)
                Text("Version \(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "development")")
                if let version = Bundle(url: ServerVersions.bundledHelper(in: .main))?
                    .object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String {
                    Text("Bundled Spot Server \(version)").foregroundStyle(.secondary)
                }
                Link("What’s new", destination: URL(string: "https://github.com/rvabraham/spot/releases")!)
                Button("Copy Version Info", systemImage: "document.on.clipboard") {
                    workspace.perform("client.version.copy")
                }
                .padding(.top, 6)
            }
            .font(.system(size: 12))
            .frame(width: 280, height: 244)
            .background(Color(nsColor: .windowBackgroundColor))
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
                target.fontSize = fontSize
                target.openSettings = showSettings
                target.openNewWindow = { openWindow(id: "additional-workspace") }
                target.deliverTerminalNotification = notifications.deliver
            }
            .onChange(of: fontSize) { _, size in target.fontSize = size }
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
