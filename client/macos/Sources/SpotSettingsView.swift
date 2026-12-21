import SwiftUI

enum SpotAppearance: String, CaseIterable {
    case system, light, dark

    var colorScheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

enum SettingsDestination: String, CaseIterable {
    case server = "Server"
    case general = "General"
    case remoteHosts = "Remote Hosts"
    case appearance = "Interface"
    case fontSize = "Terminal"
    case shortcuts = "Shortcuts"
    case notifications = "Notifications"
    case developer = "Developer"

    var systemImage: String {
        switch self {
        case .server: "server.rack"
        case .general: "gearshape"
        case .remoteHosts: "globe"
        case .appearance: "macwindow"
        case .fontSize: "terminal"
        case .shortcuts: "keyboard"
        case .notifications: "bell"
        case .developer: "hammer"
        }
    }

    var searchTerms: String {
        switch self {
        case .server: "Tailscale Server Version Pair Status"
        case .remoteHosts: "SSH Add Edit Host"
        case .appearance: "Color scheme Padding X Padding Y Focus follows mouse"
        case .fontSize: "Typography Font size"
        case .notifications: "Program Activity Show activity in tabs Include idle processes"
        case .developer: "Debugging API"
        default: ""
        }
    }
}

struct LocalServerStatus {
    let pid: Int
    let apiRevision: Int
}

enum WorkspacePreference {
    static let paddingX = "Workspace.terminalPaddingX"
    static let paddingY = "Workspace.terminalPaddingY"
    static let focusFollowsMouse = "Workspace.focusFollowsMouse"
    static let showsIdleActivity = "Workspace.showsIdleProgramsInActivity"
    static let showsTabActivity = "Workspace.showsProgramStatusInTabs"
    static let showsIdleActivityDefault = true
    static let showsTabActivityDefault = true
    static let interfaceStyle = "Workspace.interfaceStyle"
    static let toolbarBehavior = "Workspace.toolbarBehavior"
    static let terminalPaddingColor = "Workspace.terminalPaddingColor"
    static let tintsPanesWithProgramBackground = "Workspace.tintsPanesWithProgramBackground"
    static let cursorShader = "Workspace.cursorShader"
    static let cursorShadersEnabled = "Workspace.cursorShadersEnabled"
}

enum SettingsInterfaceStyle: String, CaseIterable {
    case classic = ""
    case glass = "blendTheme"
    case untintedGlass = "modern"

    var isGlass: Bool { self != .classic }
    var tintsWithTheme: Bool { self != .untintedGlass }

    static func glassStyle(tinted: Bool) -> Self { tinted ? .glass : .untintedGlass }
}

enum TerminalCursorShape: String, CaseIterable {
    case block, bar, underline

    static let preferenceKey = "Workspace.terminalCursorStyle"
    static let forcePreferenceKey = "Workspace.terminalCursorStyleForced"

    var visualStyle: GhosttyCursorStyle {
        switch self {
        case .block: GHOSTTY_CURSOR_STYLE_BLOCK
        case .bar: GHOSTTY_CURSOR_STYLE_BAR
        case .underline: GHOSTTY_CURSOR_STYLE_UNDERLINE
        }
    }
}

struct SpotSettingsView: View {
    @Binding var destination: SettingsDestination
    @Binding var appearance: SpotAppearance
    @Binding var fontSize: Double
    @ObservedObject var remoteHosts: RemoteHosts
    var serverStatus: LocalServerStatus? = nil
    var retryRemoteHost: ((SSHRemoteHost) -> Void)? = nil
    @State private var hostEditor: RemoteHosts.Draft?
    @State private var showServerDetails = false
    @AppStorage("rex.developer-mode-enabled") private var developerMode = false
    @Environment(\.colorScheme) private var scheme
    @State private var search = ""
    @State private var shortcutSearch = ""
    @State private var history: [SettingsDestination] = []
    @State private var forward: [SettingsDestination] = []
    @AppStorage(WorkspacePreference.paddingX) private var paddingX = 8.0
    @AppStorage(WorkspacePreference.paddingY) private var paddingY = 8.0
    @AppStorage(WorkspacePreference.focusFollowsMouse) private var focusFollowsMouse = false
    @AppStorage(WorkspacePreference.showsIdleActivity) private var showsIdle = WorkspacePreference.showsIdleActivityDefault
    @AppStorage(WorkspacePreference.showsTabActivity) private var showsInTabs = WorkspacePreference.showsTabActivityDefault
    @AppStorage(TerminalCursorShape.preferenceKey) private var cursorShape = TerminalCursorShape.block
    @AppStorage(TerminalCursorShape.forcePreferenceKey) private var forceCursorShape = false
    @AppStorage(WorkspacePreference.interfaceStyle) private var interfaceStyle = SettingsInterfaceStyle.classic
    @AppStorage(WorkspacePreference.toolbarBehavior) private var toolbarBehavior = ""
    @AppStorage(WorkspacePreference.terminalPaddingColor) private var paddingColor = ""
    @AppStorage(WorkspacePreference.tintsPanesWithProgramBackground) private var tintPaneHeader = true
    @AppStorage(WorkspacePreference.cursorShader) private var cursorShader = ""
    @AppStorage(WorkspacePreference.cursorShadersEnabled) private var cursorShadersEnabled = false

    private var background: Color { color(dark: (9, 13, 19), light: (238, 238, 238)) }
    private var sidebarColor: Color { color(dark: (13, 17, 23), light: (255, 255, 255)) }
    private var cardColor: Color { color(dark: (16, 20, 26), light: (242, 242, 242)) }

    private func color(dark: (Double, Double, Double), light: (Double, Double, Double)) -> Color {
        let (r, g, b) = scheme == .dark ? dark : light
        return Color(.sRGB, red: r / 255, green: g / 255, blue: b / 255)
    }

    var body: some View {
        HStack(spacing: 0) {
            sidebar
            VStack(spacing: 0) {
                header
                ScrollView {
                    VStack(alignment: .leading, spacing: 30) { detail }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 20)
                        .padding(.top, 20)
                        .padding(.bottom, 20)
                }
                .id(destination)
            }
        }
        .frame(minWidth: 640, minHeight: 460)
        .background(background)
        .sheet(item: $hostEditor) { draft in
            RemoteHostEditor(draft: draft, save: remoteHosts.save)
        }
        .sheet(item: $remoteHosts.selectedFailure) { failure in
            VStack(alignment: .leading, spacing: 16) {
                Label("Couldn’t Connect to \(failure.host.title)", systemImage: "exclamationmark.triangle")
                    .font(.headline)
                Text("Host Details").font(.subheadline.bold())
                LabeledContent("URL", value: failure.host.address.absoluteString).textSelection(.enabled)
                LabeledContent("Reason") { Text(failure.reason).textSelection(.enabled) }
                HStack {
                    Spacer()
                    Button("Close") { remoteHosts.selectedFailure = nil }.keyboardShortcut(.cancelAction)
                    if let retryRemoteHost {
                        Button("Retry") {
                            remoteHosts.selectedFailure = nil
                            retryRemoteHost(failure.host)
                        }.keyboardShortcut(.defaultAction)
                    }
                }
            }
            .padding(20)
            .frame(width: 440)
        }
    }

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 0) {
            searchField("Search Settings", text: $search)
                .padding(.horizontal, 10)
                .padding(.top, 56)
                .padding(.bottom, 12)
            ScrollView {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(SettingsDestination.allCases.filter { page in
                        search.isEmpty || "\(page.rawValue) \(page.searchTerms)".localizedCaseInsensitiveContains(search)
                    }, id: \.self) { page in
                        if search.isEmpty && [.general, .appearance, .fontSize, .developer].contains(page) {
                            Spacer().frame(height: 12)
                        }
                        Button {
                            guard destination != page else { return }
                            history.append(destination)
                            forward.removeAll()
                            destination = page
                        } label: {
                            HStack(spacing: 8) {
                                Image(systemName: page.systemImage)
                                    .font(.system(size: 11, weight: .semibold))
                                    .foregroundStyle(.white)
                                    .frame(width: 20, height: 20)
                                    .background(iconColor(page).gradient, in: RoundedRectangle(cornerRadius: 5))
                                VStack(alignment: .leading, spacing: 1) {
                                    Text(page.rawValue)
                                        .font(.system(size: 13, weight: destination == page ? .semibold : .regular))
                                    if page == .server, serverStatus != nil {
                                        Text("Running").font(.caption2).foregroundStyle(.secondary)
                                    }
                                }
                                Spacer()
                            }
                            .padding(.horizontal, 10)
                            .frame(height: 30)
                            .background(destination == page ? Color.primary.opacity(0.06) : .clear,
                                        in: RoundedRectangle(cornerRadius: 8))
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(destination == page ? .isSelected : [])
                    }
                }
                .padding(.horizontal, 10)
            }
            .scrollIndicators(.hidden)
            .accessibilityLabel("Settings categories")
        }
        .frame(width: 207)
        .background(sidebarColor, in: RoundedRectangle(cornerRadius: 17))
        .overlay { RoundedRectangle(cornerRadius: 17).strokeBorder(.primary.opacity(0.13)).allowsHitTesting(false) }
        .padding(.leading, 8)
        .padding(.vertical, 8)
    }

    private var header: some View {
        HStack(spacing: 12) {
            HStack(spacing: 0) {
                Button {
                    if let page = history.popLast() { forward.append(destination); destination = page }
                } label: { Image(systemName: "chevron.left").frame(width: 36, height: 36) }
                    .disabled(history.isEmpty).accessibilityLabel("Back")
                Divider().frame(height: 18)
                Button {
                    if let page = forward.popLast() { history.append(destination); destination = page }
                } label: { Image(systemName: "chevron.right").frame(width: 35, height: 36) }
                    .disabled(forward.isEmpty).accessibilityLabel("Forward")
            }
            .buttonStyle(.plain)
            .background(.primary.opacity(0.04), in: Capsule())
            .overlay { Capsule().strokeBorder(.primary.opacity(0.10)).allowsHitTesting(false) }
            Text(destination.rawValue).font(.system(size: 15, weight: .semibold)).accessibilityAddTraits(.isHeader)
            Spacer()
        }
        .padding(.leading, 8)
        .padding(.top, 8)
    }

    @ViewBuilder private var detail: some View {
        switch destination {
        case .server:
            card {
                HStack(spacing: 10) {
                    Image(systemName: SettingsDestination.server.systemImage)
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundStyle(.white)
                        .frame(width: 32, height: 32)
                        .background(iconColor(.server).gradient, in: Circle())
                    VStack(alignment: .leading, spacing: 3) {
                        Text("Spot Server").font(.system(size: 13, weight: .semibold))
                        Text(serverStatus == nil ? "Not connected" : "Running")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button("Server details") { showServerDetails.toggle() }
                        .disabled(serverStatus == nil)
                        .popover(isPresented: $showServerDetails) {
                            if let serverStatus {
                                VStack(alignment: .leading) {
                                    LabeledContent("PID", value: "\(serverStatus.pid)")
                                    LabeledContent("API revision", value: "\(serverStatus.apiRevision)")
                                }.padding(16).frame(width: 230)
                            }
                        }
                }
                .frame(minHeight: 56)
            }
            section("Pair from Another Device") {
                card {
                    VStack(alignment: .leading, spacing: 3) {
                        Text("Set Up Required").font(.system(size: 13, weight: .medium))
                        Text("Sign in to Tailscale to get a remote address.")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, minHeight: 45, alignment: .leading)
                }
            }
            section("Server Version") {
                card {
                    row("Installed") {
                        Text(serverStatus.map { "API revision \($0.apiRevision)" } ?? "Bundled with Spot")
                            .foregroundStyle(.secondary)
                    }
                    Text("Bundled with Spot.").font(.caption).foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.bottom, 8)
                }
            }
            section("Tailscale") {
                card { row("Tailscale") { Text("Not configured").foregroundStyle(.secondary) } }
            }
        case .general:
            card {
                row("Spot") { Text(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "").foregroundStyle(.secondary) }
            }
        case .remoteHosts:
            card {
                if remoteHosts.hosts.isEmpty {
                    VStack(spacing: 8) {
                        Image(systemName: "globe").font(.title2).foregroundStyle(.secondary)
                        Text("No Remote Hosts").font(.headline)
                        Text("Add an SSH address to use its sessions in every window.")
                            .font(.callout).foregroundStyle(.secondary)
                        Button("Add Remote Host…") { hostEditor = .init() }
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 22)
                } else {
                    ForEach(remoteHosts.hosts) { host in
                        row(host.title) {
                            Text(host.address.absoluteString).foregroundStyle(.secondary).lineLimit(1)
                            if let failure = remoteHosts.failures[host.id] {
                                Button("Couldn’t connect") { remoteHosts.selectedFailure = failure }
                                    .buttonStyle(.plain).foregroundStyle(.orange)
                                if let retryRemoteHost {
                                    Button("Retry") { retryRemoteHost(host) }.buttonStyle(.plain)
                                }
                            }
                            Button { hostEditor = .init(host) } label: { Image(systemName: "info.circle") }
                                .buttonStyle(.plain).accessibilityLabel("Edit \(host.title)")
                        }
                        rule
                    }
                    row("") { Button("Add Remote Host…") { hostEditor = .init() } }
                }
            }
        case .appearance:
            section("Appearance") {
                card {
                    HStack(alignment: .top, spacing: 14) {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("Color scheme").font(.subheadline).foregroundStyle(.secondary)
                            HStack(spacing: 10) {
                                ForEach(SpotAppearance.allCases, id: \.self, content: colorSchemeOption)
                            }
                        }
                        Divider().frame(height: 92)
                        VStack(alignment: .leading, spacing: 8) {
                            Text("Interface style").font(.subheadline).foregroundStyle(.secondary)
                            HStack(spacing: 10) {
                                appearanceOption("Classic", symbol: "circle.fill", selected: !interfaceStyle.isGlass) {
                                    interfaceStyle = .classic
                                }
                                appearanceOption("Glass", symbol: "circle.lefthalf.filled", selected: interfaceStyle.isGlass) {
                                    interfaceStyle = .glass
                                }
                            }
                        }
                    }
                    .padding(.vertical, 10)
                    rule
                    row("Tint with theme") {
                        Toggle("Tint with theme", isOn: Binding(
                            get: { interfaceStyle.tintsWithTheme },
                            set: { interfaceStyle = .glassStyle(tinted: $0) }
                        ))
                        .labelsHidden().toggleStyle(.switch).controlSize(.small)
                    }
                }
            }
            section("Toolbar") {
                card {
                    row("Toolbar behavior") {
                        Picker("Toolbar behavior", selection: $toolbarBehavior) {
                            Text("Always show").tag("")
                            Text("Show on hover").tag("onHover")
                        }
                        .labelsHidden().frame(width: 152)
                    }
                }
            }
            section("Padding") {
                card {
                    row("Padding X") { Stepper("\(Int(paddingX)) pt", value: $paddingX, in: 0...40) }
                    rule
                    row("Padding Y") { Stepper("\(Int(paddingY)) pt", value: $paddingY, in: 0...40) }
                    rule
                    row("Fill with program colors") {
                        Picker("Fill with program colors", selection: $paddingColor) {
                            Text("Automatic").tag("")
                            Text("Always").tag("extend-always")
                        }
                        .labelsHidden().frame(width: 134)
                    }
                    rule
                    toggleRow("Include pane header", value: $tintPaneHeader)
                }
            }
            section("Splits & Focus") { card { toggleRow("Focus follows mouse", value: $focusFollowsMouse) } }
        case .fontSize:
            section("Typography") {
                card {
                    row("Font size") { Stepper("\(Int(fontSize)) pt", value: $fontSize, in: 7...32) }
                }
            }
            section("Cursor") {
                card {
                    row("Cursor style") {
                        Picker("Cursor style", selection: $cursorShape) {
                            ForEach(TerminalCursorShape.allCases, id: \.self) { shape in
                                Text(shape.rawValue.capitalized).tag(shape)
                            }
                        }
                        .labelsHidden().frame(width: 120)
                    }
                    rule
                    toggleRow("Force style", value: $forceCursorShape)
                    rule
                    row("Cursor shader") {
                        Picker("Cursor shader", selection: Binding(
                            get: { cursorShadersEnabled ? cursorShader : "" },
                            set: {
                                if !$0.isEmpty { cursorShader = $0 }
                                cursorShadersEnabled = !$0.isEmpty
                            }
                        )) {
                            Text("Off").tag("")
                            Text("Comet").tag("comet")
                        }
                        .labelsHidden().frame(width: 120)
                    }
                }
            }
        case .shortcuts:
            searchField("Filter Shortcuts…", text: $shortcutSearch)
            Text("Search for an action or a key, such as cmd+k, to see its shortcuts.")
                .font(.caption).foregroundStyle(.secondary)
                .padding(.horizontal, 10).padding(.top, -16)
            ForEach(shortcutGroups, id: \.name) { group in
                section(group.name) {
                    card {
                        ForEach(Array(group.rows.enumerated()), id: \.offset) { index, entry in
                            if index > 0 { rule }
                            row(entry.title) {
                                Text(ActionCatalog.display(entry.chord))
                                    .font(.system(size: 13, weight: .medium))
                                    .frame(width: 160, height: 24)
                                    .background(.primary.opacity(0.16), in: RoundedRectangle(cornerRadius: 5))
                            }
                        }
                    }
                }
            }
        case .notifications:
            section("Program Activity") {
                card {
                    toggleRow("Show activity in tabs", value: $showsInTabs)
                    rule
                    toggleRow("Include idle processes in activity", value: $showsIdle)
                }
            }
        case .developer:
            section("Developer") {
                card {
                    toggleRow("Developer Mode", value: $developerMode)
                    Text("Expose settings for development and debugging.")
                        .font(.caption).foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.bottom, 12)
                }
            }
            if developerMode {
                section("Local API") {
                    card {
                        row("API revision") { Text(serverStatus.map { String($0.apiRevision) } ?? "Not connected") }
                    }
                }
            }
        }
    }

    private func colorSchemeOption(_ option: SpotAppearance) -> some View {
        let title = option == .system ? "Auto" : option.rawValue.capitalized
        let symbol = option == .system ? "circle.lefthalf.filled" : option == .light ? "sun.max" : "moon.stars"
        return appearanceOption(title, symbol: symbol, selected: appearance == option) { appearance = option }
    }

    private func appearanceOption(_ title: String, symbol: String, selected: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            VStack(spacing: 4) {
                Image(systemName: symbol)
                    .font(.title2.weight(.medium))
                    .foregroundStyle(.white)
                    .frame(width: 76, height: 55)
                    .background(Color.blue.opacity(0.25).gradient, in: RoundedRectangle(cornerRadius: 12))
                    .overlay {
                        if selected { RoundedRectangle(cornerRadius: 12).strokeBorder(.blue, lineWidth: 2) }
                    }
                Text(title).font(.caption).foregroundStyle(.secondary)
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var shortcutGroups: [(name: String, rows: [(title: String, chord: String)])] {
        let actions = Dictionary(uniqueKeysWithValues: ActionCatalog.actions.map { ($0.id, $0) })
        var names: [String] = []
        var groups: [String: [(title: String, chord: String)]] = [:]
        for shortcut in ActionCatalog.shortcuts {
            guard let action = actions[shortcut.action],
                  shortcutSearch.isEmpty ||
                  "\(action.title) \(shortcut.chord)".localizedCaseInsensitiveContains(shortcutSearch) else { continue }
            if groups[action.group] == nil { names.append(action.group) }
            groups[action.group, default: []].append((action.title, shortcut.chord))
        }
        return names.map { ($0, groups[$0] ?? []) }
    }

    private func searchField(_ title: String, text: Binding<String>) -> some View {
        HStack(spacing: 7) {
            Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
            TextField(title, text: text).textFieldStyle(.plain)
        }
        .padding(.horizontal, 10).frame(height: 28)
        .background(.primary.opacity(0.07), in: Capsule())
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.system(size: 13, weight: .semibold))
                .padding(.leading, 10).accessibilityAddTraits(.isHeader)
            content()
        }
    }

    private func card<Content: View>(@ViewBuilder content: () -> Content) -> some View {
        VStack(spacing: 0, content: content)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, 10)
            .background(cardColor, in: RoundedRectangle(cornerRadius: 12))
    }

    private var rule: some View { Rectangle().fill(.primary.opacity(0.12)).frame(height: 1) }

    private func row<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        HStack {
            Text(title)
            Spacer(minLength: 12)
            content()
        }
        .font(.system(size: 13))
        .frame(minHeight: 38)
    }

    private func toggleRow(_ title: String, value: Binding<Bool>) -> some View {
        row(title) { Toggle(title, isOn: value).labelsHidden().toggleStyle(.switch).controlSize(.small) }
    }

    private func iconColor(_ page: SettingsDestination) -> Color {
        switch page {
        case .server: .pink
        case .general: .gray
        case .remoteHosts: .purple
        case .appearance: .indigo
        case .fontSize: .green
        case .shortcuts: .gray
        case .notifications: .orange
        case .developer: .blue
        }
    }
}
