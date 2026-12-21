import SwiftUI

@main
struct SpotApp: App {
    @StateObject private var workspace = Workspace(serverRoot: FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/Application Support/spot/Server"))
    @AppStorage("Workspace.appearance") private var appearance = SpotAppearance.system
    @AppStorage("Workspace.terminalFontPointSize") private var fontSize = 12.0
    @State private var settingsDestination = SettingsDestination.general
    @Environment(\.openWindow) private var openWindow

    private func showSettings(_ destination: SettingsDestination) {
        settingsDestination = destination
        workspace.refreshLocalServerStatus()
        openWindow(id: "settings")
    }

    var body: some Scene {
        Window("Spot", id: "workspace") {
            WorkspaceView(workspace: workspace)
                .preferredColorScheme(appearance.colorScheme)
                .onAppear {
                    workspace.fontSize = fontSize
                    workspace.openSettings = showSettings
                }
                .onChange(of: fontSize) { _, size in workspace.fontSize = size }
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1040, height: 720)
        .commands {
            CommandGroup(replacing: .appSettings) {
                Button("Settings…") { showSettings(.general) }
                    .keyboardShortcut(",", modifiers: .command)
            }
        }

        Window("Settings - \(settingsDestination.rawValue)", id: "settings") {
            SpotSettingsView(destination: $settingsDestination, appearance: $appearance, fontSize: $fontSize,
                             remoteHosts: workspace.remoteHosts, serverStatus: workspace.localServerStatus,
                             retryRemoteHost: { workspace.connectHost($0) },
                             useBundledServer: workspace.useBundledServer,
                             serverUpdateMessage: workspace.serverUpdateMessage)
                .preferredColorScheme(appearance.colorScheme)
                .ignoresSafeArea(.container, edges: .top)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 740, height: 520)
    }
}
