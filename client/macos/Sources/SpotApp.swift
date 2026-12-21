import SwiftUI

@main
struct SpotApp: App {
    @StateObject private var workspace = Workspace()

    var body: some Scene {
        Window("Spot", id: "workspace") {
            WorkspaceView(workspace: workspace)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1040, height: 720)
    }
}
