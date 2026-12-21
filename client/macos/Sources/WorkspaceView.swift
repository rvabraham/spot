import AppKit
import SwiftUI
import UniformTypeIdentifiers

struct WorkspaceView: View {
    @ObservedObject var workspace: Workspace
    var primary: Workspace? = nil
    var isQuickTerminal = false
    @State private var keyboardMonitor: Any?
    @State private var tabShortcutModifiers: NSEvent.ModifierFlags = []
    @State private var hoveringToolbar = false
    @State private var hoveringHorizontalToolbar = false
    @State private var fullScreen = false
    @State private var hoveredPane: String?
    @State private var showReconnectDiagnostics = false
    @State private var draggedSession: String?
    @State private var sessionDropTarget: String?
    @GestureState private var floatingDrag: FloatingDrag?
    @FocusState private var tabRenameFocused: Bool
    @FocusState private var sidebarFilterFocused: Bool
    @FocusState private var sessionRenameFocused: Bool
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @AppStorage(WorkspacePreference.showsIdleActivity) private var showsIdle = WorkspacePreference.showsIdleActivityDefault
    var activityVisibility = ActivityVisibility()
    @AppStorage(WorkspacePreference.showsTabActivity) private var showsInTabs = WorkspacePreference.showsTabActivityDefault
    @AppStorage(NotificationPreference.animateBlockedTabs) private var animateBlockedTabs = true
    @AppStorage(WorkspacePreference.tabIconCount) private var tabIconCount = 3
    @AppStorage(NotificationPreference.position) private var noticePosition = NoticePosition.topRight
    @AppStorage(ActivityNotificationEvent.working.key(.tabs)) private var showsWorking = true
    @AppStorage(ActivityNotificationEvent.blocked.key(.tabs)) private var showsBlocked = true
    @AppStorage(ActivityNotificationEvent.error.key(.tabs)) private var showsErrors = true
    @AppStorage(ActivityNotificationEvent.done.key(.tabs)) private var showsDone = true
    @AppStorage(WorkspacePreference.interfaceStyle) private var interfaceStyle = SettingsInterfaceStyle.classic
    @AppStorage(WorkspacePreference.animationStyle) private var animationStyle = WorkspaceAnimationStyle.snappy
    @AppStorage(WorkspacePreference.trackpadGestures) private var trackpadGestures = true
    @AppStorage(WorkspacePreference.toolbarBehavior) private var toolbarBehavior = ""
    @AppStorage(QuickTerminal.toolbarKey) private var quickTerminalToolbar = ""
    @AppStorage(QuickTerminal.styleKey) private var quickTerminalStyle = ""
    @AppStorage(QuickTerminal.paneDensityKey) private var quickTerminalPaneDensity = ""
    @AppStorage(QuickTerminal.transparencyKey) private var quickTerminalTransparency = 40
    @AppStorage(WorkspacePreference.toolbarPlacement) private var toolbarPlacement = WorkspaceToolbarPlacement.above
    @AppStorage(WorkspacePreference.sidebarTextSize) private var sidebarTextSize = 0.0
    @AppStorage(WorkspacePreference.sidebarSwipe) private var sidebarSwipe = SidebarSwipe.swipe
    @AppStorage("NSTableViewDefaultSizeMode") private var systemSidebarSizeMode = 2
    @AppStorage(WorkspacePreference.paneDensity) private var paneDensity = "comfortable"
    @AppStorage(WorkspacePreference.paneHeaderVisibility) private var paneHeaderVisibility = ""
    @AppStorage(WorkspacePreference.showsPaneHeaders) private var showsPaneHeaders = true
    @AppStorage(WorkspacePreference.tintsPanesWithProgramBackground) private var tintPaneHeader = true
    @AppStorage(ShortcutPreferences.key) private var workspaceShortcutOverrides = Data()
    @AppStorage(WorkspacePreference.darkTheme) private var darkTheme = "merino-dark"
    @AppStorage(WorkspacePreference.lightTheme) private var lightTheme = "merino-light"
    @AppStorage(WorkspacePreference.paneBorder) private var paneBorder = false
    @AppStorage(WorkspacePreference.paneBorderColor) private var paneBorderColor = PaneHighlightColor.accent
    @AppStorage(WorkspacePreference.paneBorderOpacity) private var paneBorderOpacity = 1.0
    @AppStorage(WorkspacePreference.paneBorderTransition) private var paneBorderTransition = PaneHighlightTransition.fade
    @Namespace private var paneHighlightNamespace
    @AppStorage(SettingsTheme.importedKey) private var importedThemes = Data()
    private let sidebarWidth = Workspace.sidebarWidth
    private var sidebarVisible: Bool { toolbarPlacement.vertical ? !workspace.sidebarFolded : workspace.sidebar }
    private var sidebarPointSize: CGFloat {
        SidebarTypography.pointSize(sidebarTextSize, system: SidebarTypography.systemPointSize(mode: systemSidebarSizeMode))
    }
    private var sidebarScale: CGFloat { sidebarPointSize / 13 }
    private var paneHighlightColor: Color {
        let themes = scheme == .dark ? SettingsTheme.dark : SettingsTheme.light
        let selected = scheme == .dark ? darkTheme : lightTheme
        let theme = (SettingsTheme.imported(from: importedThemes) + themes)
            .first { $0.id == selected } ?? themes[0]
        return paneBorderColor.color(in: theme)
    }
    private var effectiveToolbarBehavior: String { isQuickTerminal ? quickTerminalToolbar : toolbarBehavior }
    private var customQuickTerminalStyle: Bool { isQuickTerminal && quickTerminalStyle == "custom" }
    private var effectiveInterfaceStyle: SettingsInterfaceStyle { customQuickTerminalStyle ? .glass : interfaceStyle }

    private var chrome: Color {
        return scheme == .dark ? Color(red: 9.0 / 255, green: 13.0 / 255, blue: 19.0 / 255) : Color(white: 249.0 / 255)
    }

    private var darkGlassPaneTint: Color {
        let theme = (SettingsTheme.imported(from: importedThemes) + SettingsTheme.dark)
            .first { $0.id == darkTheme } ?? SettingsTheme.dark[0]
        return Color(nsColor: SettingsTheme.color(theme.background))
    }

    static let darkGlassActivePaneOpacity = 0.8

    var body: some View {
        let showsToolbar = showsToolbarWithoutHover
        return VStack(spacing: 0) {
            if showsToolbar && toolbarPlacement == .above { toolbar }
            workspaceBody
                .padding(.top, showsToolbar && toolbarPlacement == .above ? 2 : 0)
            if showsToolbar && toolbarPlacement == .below { toolbar }
        }
        .frame(minWidth: isQuickTerminal ? 180 : 640, minHeight: isQuickTerminal ? 100 : 420)
        .navigationTitle(workspace.windowTitle)
        .background {
            ZStack {
                WorkspaceChrome(style: effectiveInterfaceStyle, workspace: workspace, windowTitle: workspace.windowTitle,
                                trafficLightInset: isQuickTerminal || fullScreen ? nil : Self.trafficLightInset(placement: toolbarPlacement))
                if customQuickTerminalStyle {
                    Color(nsColor: TerminalColors.background).opacity(1 - Double(quickTerminalTransparency) / 100)
                } else if interfaceStyle == .glass {
                    let tint = WorkspaceGlassTint.chrome(scheme)
                    Color(nsColor: tint.color).opacity(tint.opacity)
                } else if !interfaceStyle.isGlass {
                    chrome
                }
            }
            .accessibilityHidden(true)
        }
        .ignoresSafeArea(.container, edges: .top)
        .overlay {
            if effectiveToolbarBehavior == "onHover" && !toolbarPlacement.vertical {
                WorkspaceToolbarHover(placement: toolbarPlacement, hovering: $hoveringHorizontalToolbar)
                    .ignoresSafeArea(.container, edges: .top)
                    .accessibilityHidden(true)
            }
        }
        .overlay(alignment: toolbarPlacement.alignment) {
            if toolbarPlacement.vertical && workspace.sidebarFolded && effectiveToolbarBehavior != "hidden" {
                VStack {
                    chromeButton(toolbarPlacement == .left ? "sidebar.leading" : "sidebar.trailing", label: "Show Sidebar") {
                        workspace.toggleSidebar()
                    }
                    .padding(.top, toolbarPlacement == .left && !fullScreen ? 38 : 8)
                    .padding(.horizontal, 12)
                    Spacer()
                }
            }
            if effectiveToolbarBehavior == "onHover" && !toolbarPlacement.vertical &&
                (hoveringHorizontalToolbar || workspace.toolbarRevealed) {
                toolbar.background { if interfaceStyle != .glass || customQuickTerminalStyle { chrome } }
                    .ignoresSafeArea(.container, edges: toolbarPlacement == .above ? .top : [])
            }
        }
        .overlay(alignment: .top) {
            if workspace.palette { ActionPalette(workspace: workspace).padding(.top, 44) }
            if workspace.rename?.isSession == true {
                sessionRenameEditor.padding(.top, 44)
            } else if let rename = workspace.rename, !rename.inline {
                titleRenameEditor(rename).padding(.top, 64)
            }
            if let challenge = workspace.sshChallenge, !workspace.palette {
                if workspace.sshChallengeNotice {
                    HStack {
                        Text("SSH sign-in needs an answer")
                        Button("Answer", action: workspace.showSSHChallenge)
                        Button("Dismiss", action: workspace.dismissSSHChallengeNotice)
                    }
                    .padding(10)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
                    .padding(.top, 64)
                } else {
                    Button("Finish Setup", action: workspace.showSSHChallenge)
                        .padding(.top, 64)
                        .accessibilityHint(challenge.prompt)
                }
            } else if workspace.sshChallenge == nil, let connecting = workspace.connectingHost, workspace.reconnectingHost?.id != connecting,
               let host = workspace.remoteHosts.hosts.first(where: { $0.id == connecting }) {
                VStack(alignment: .leading, spacing: 8) {
                    Text("\(host.title)   Connecting…").font(.headline)
                    HStack {
                        ProgressView().controlSize(.small)
                        Text("Reaching the host over SSH…").font(.caption).foregroundStyle(.secondary)
                    }
                }
                .padding(10)
                .frame(width: 318, alignment: .leading)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
                .padding(.top, 64)
            }
            if case let .failed(host, message) = workspace.remoteSignIn {
                VStack(alignment: .leading, spacing: 6) {
                    Label("Couldn’t Connect", systemImage: "exclamationmark.circle")
                        .font(.headline)
                    Text(host.title).font(.caption).foregroundStyle(.secondary)
                    Text(message).font(.caption).foregroundStyle(.red).lineLimit(3)
                    Button("Retry") { workspace.connectHost(host) }
                        .keyboardShortcut(.defaultAction)
                    Button("Show in Settings") {
                        workspace.showRemoteHostFailure(host)
                    }
                }
                .padding(10)
                .frame(width: 318, alignment: .leading)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
                .padding(.top, 64)
                .onExitCommand { workspace.perform("client.notice.dismiss") }
            }
        }
        .overlay(alignment: .topTrailing) {
            if workspace.activityVisible {
                ActivityView(activity: activityRecords,
                             sessions: workspace.sessions, grouping: $workspace.activityGrouping,
                             window: workspace.window, activate: workspace.openActivity)
                    .padding(.top, 14)
                    .padding(.trailing, 68)
                    .onExitCommand { workspace.activityVisible = false }
            }
        }
        .overlay(alignment: .bottomTrailing) {
            if workspace.showFind {
                TerminalFindBar(workspace: workspace).padding(8)
            }
        }
        .overlay(alignment: noticePosition.alignment) {
            ZStack {
                if let notice = workspace.terminalNotice {
                    HStack(alignment: .top) {
                        if notice.isError {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .foregroundStyle(.red).accessibilityHidden(true)
                        }
                        VStack(alignment: .leading, spacing: 4) {
                            if notice.actionTitle == nil {
                                Button(action: notice.open) {
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(notice.title).font(.headline)
                                        Text(notice.body).font(.caption).foregroundStyle(.secondary)
                                    }
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                }
                                .buttonStyle(.plain)
                            } else {
                                Text(notice.title).font(.headline)
                                    .foregroundStyle(notice.isError ? Color.red : Color.primary)
                                Text(notice.body).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                        if let actionTitle = notice.actionTitle {
                            Button(actionTitle, action: notice.open)
                        }
                        Button("Dismiss", systemImage: "xmark") { workspace.terminalNotice = nil }
                            .labelStyle(.iconOnly).buttonStyle(.plain)
                    }
                    .padding(12)
                    .frame(width: 318)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
                    .padding(.horizontal, 12)
                    .padding(.top, noticePosition.isTop ? 48 : 0)
                    .padding(.bottom, noticePosition.isTop ? 0 : 12)
                    .id(notice.id)
                    .transition(.asymmetric(insertion: .opacity, removal: .identity))
                }
            }
            .animation(workspace.terminalNotice == nil ? nil : animationStyle.effective(reduceMotion: reduceMotion).noticeEntryAnimation,
                       value: workspace.terminalNotice?.id)
        }
        .background {
            SessionPickerPresenter(workspace: workspace, isPresented: workspace.sessionPicker)
                .accessibilityHidden(true)
        }
        .sheet(item: $workspace.remoteHostEditor) { draft in
            RemoteHostEditor(draft: draft, hosts: workspace.remoteHosts, pairingContext: workspace.pairingJoinContext,
                             connectPairedHost: { workspace.connectHost($0) })
        }
        .sheet(isPresented: $showReconnectDiagnostics) {
            VStack(alignment: .leading, spacing: 12) {
                Text("Diagnostics").font(.headline)
                if let host = workspace.reconnectingHost {
                    LabeledContent("Host", value: host.addressText).textSelection(.enabled)
                    LabeledContent("Failed attempts", value: String(workspace.reconnectFailures))
                }
                if let reason = workspace.serverStartupFailure ?? workspace.reconnectError {
                    LabeledContent("Reason") { Text(reason).textSelection(.enabled) }
                }
                HStack {
                    Spacer()
                    Button("Close") { showReconnectDiagnostics = false }.keyboardShortcut(.cancelAction)
                }
            }
            .padding(20).frame(width: 420)
        }
        .sheet(item: Binding(
            get: {
                if case .password = workspace.remoteSignIn { return workspace.remoteSignIn }
                return nil
            },
            set: { _ in
                if case .password = workspace.remoteSignIn { workspace.remoteSignIn = nil }
            }
        )) { prompt in
            if case let .password(host, wrong) = prompt {
                RemotePasswordView(host: host, wrong: wrong, connect: workspace.connectHost)
            }
        }
        .alert("Did you mean to close this tab?", isPresented: Binding(
            get: { workspace.blockedTabClose != nil },
            set: { if !$0 { workspace.resolveBlockedTabClose(false) } }
        ), presenting: workspace.blockedTabClose) { status in
            Button("\(status.title) is waiting on a response. Go to Pane") {
                workspace.resolveBlockedTabClose(false, goToPane: true)
            }
            Button("Cancel", role: .cancel) { workspace.resolveBlockedTabClose(false) }
            Button("Close Tab", role: .destructive) { workspace.resolveBlockedTabClose(true) }
                .keyboardShortcut(.defaultAction)
        }
        .onAppear {
            workspace.start(sharingLocalServerWith: primary)
            if keyboardMonitor == nil {
                keyboardMonitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .flagsChanged, .swipe]) { event in
                    if event.type == .flagsChanged {
                        if let window = workspace.window, window.isKeyWindow, event.window == nil || event.window === window {
                            tabShortcutModifiers = event.modifierFlags
                        }
                        return event
                    }
                    guard let window = workspace.window, event.window === window else { return event }
                    if event.type == .swipe {
                        let delta = Self.tabSwipeDelta(event.deltaX, event.deltaY)
                        guard trackpadGestures, !workspace.palette, !workspace.sessionPicker, workspace.rename == nil,
                              delta != 0 else { return event }
                        if toolbarPlacement.vertical {
                            guard sidebarSwipe.matches(option: event.modifierFlags.contains(.option)) else { return event }
                            let reveal = toolbarPlacement == .left ? delta < 0 : delta > 0
                            if reveal != sidebarVisible { workspace.toggleSidebar() }
                        } else {
                            guard workspace.tabs.count > 1 else { return event }
                            workspace.cycleTab(delta, acrossSessions: false)
                        }
                        return nil
                    }
                    (window.firstResponder as? PlatformRenderView)?.resetCursorBlink()
                    if workspace.rename?.inline == false {
                        if event.keyCode == 53 { workspace.rename = nil; return nil }
                        return event
                    }
                    if workspace.sessionPicker, event.keyCode == 53 {
                        workspace.sessionPicker = false
                        return nil
                    }
                    return workspace.performShortcut(event) ? nil : event
                }
            }
        }
        .onDisappear {
            if let keyboardMonitor { NSEvent.removeMonitor(keyboardMonitor) }
            keyboardMonitor = nil
            tabShortcutModifiers = []
        }
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didResignKeyNotification)) { notification in
            if let window = notification.object as? NSWindow, window === workspace.window {
                tabShortcutModifiers = []
                hoveringHorizontalToolbar = false
            }
        }
        .onChange(of: toolbarPlacement) { _, _ in hoveringHorizontalToolbar = false }
        .onChange(of: effectiveToolbarBehavior) { _, _ in hoveringHorizontalToolbar = false }
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didEnterFullScreenNotification)) { notification in
            if let window = notification.object as? NSWindow, window === workspace.window { fullScreen = true }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didExitFullScreenNotification)) { notification in
            if let window = notification.object as? NSWindow, window === workspace.window { fullScreen = false }
        }
        .onChange(of: workspace.tabFilterFocus) { _, _ in sidebarFilterFocused = true }
    }

    static func paneTopInset(placement: WorkspaceToolbarPlacement, fullScreen: Bool) -> CGFloat {
        if placement.vertical { return 8 }
        return placement == .below && !fullScreen ? 28 : 0
    }

    static func trafficLightInset(placement: WorkspaceToolbarPlacement) -> CGPoint {
        placement.vertical ? CGPoint(x: 18, y: 18) : CGPoint(x: 16, y: 16)
    }

    static func keyboardShortcut(_ chord: String) -> KeyboardShortcut? {
        let pieces = chord.split(separator: "+")
        guard let key = pieces.last else { return nil }
        let special: [Substring: KeyEquivalent] = [
            "enter": .return, "tab": .tab, "backspace": .delete,
            "left": .leftArrow, "right": .rightArrow, "up": .upArrow, "down": .downArrow,
            "home": .home, "end": .end, "pageup": .pageUp, "pagedown": .pageDown
        ]
        guard let equivalent = special[key] ?? (key.count == 1 ? key.first.map { KeyEquivalent($0) } : nil)
        else { return nil }
        let flags: [Substring: EventModifiers] = ["cmd": .command, "ctrl": .control, "alt": .option, "shift": .shift]
        return KeyboardShortcut(equivalent, modifiers: pieces.dropLast().reduce(into: []) {
            if let flag = flags[$1] { $0.insert(flag) }
        })
    }

    private var showsToolbarWithoutHover: Bool {
        effectiveToolbarBehavior != "onHover" && effectiveToolbarBehavior != "hidden"
    }

    static func tabShortcutHint(at index: Int, modifiers: NSEvent.ModifierFlags,
                                defaults: UserDefaults = .standard) -> String? {
        guard defaults.object(forKey: WorkspacePreference.keySequenceHints) as? Bool ?? true,
              modifiers.intersection([.command, .control, .option, .shift, .function]) == .command,
              (0..<9).contains(index) else { return nil }
        let chord = "cmd+\(index + 1)"
        guard ShortcutPreferences.bindings(for: chord, defaults: defaults).contains(where: { $0.action == "client.tab.goto" }) else {
            return nil
        }
        return ActionCatalog.display(chord)
    }

    static func tabSwipeDelta(_ x: CGFloat, _ y: CGFloat) -> Int {
        guard abs(x) > abs(y) else { return 0 }
        return x > 0 ? -1 : 1
    }

    private var activityRecords: [TerminalActivity] {
        workspace.activity.filter {
            (workspace.activityPane == nil || $0.block == workspace.activityPane) &&
                (showsIdle || $0.state != "idle") && activityVisibility.includes($0.state)
        }
    }

    private var sessionRenameEditor: some View {
        VStack(alignment: .leading, spacing: 6) {
            TextField("Rename Session", text: Binding(
                get: { workspace.rename?.label ?? "" },
                set: { workspace.rename?.label = $0 }
            ))
            .textFieldStyle(.plain)
            .focused($sessionRenameFocused)
            .onSubmit {
                if workspace.rename?.sessionResultTitle != nil { workspace.submitRename() }
            }
            .padding(7)
            .background(.primary.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
            if let title = workspace.rename?.sessionResultTitle {
                Button(action: { workspace.submitRename() }) {
                    Text(title).frame(maxWidth: .infinity, alignment: .leading).padding(7)
                }
                .buttonStyle(.plain)
                .background(Color.accentColor.opacity(0.16), in: RoundedRectangle(cornerRadius: 8))
            }
        }
        .padding(7)
        .frame(width: 330)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
        .shadow(radius: 8)
        .onAppear { sessionRenameFocused = true }
    }

    private func titleRenameEditor(_ rename: WorkspaceRename) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 5) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField(rename.target.title, text: Binding(
                    get: { workspace.rename?.label ?? "" },
                    set: { workspace.rename?.label = $0 }
                ), prompt: Text(rename.currentTitle ?? rename.target.title))
                .textFieldStyle(.plain)
                .focused($tabRenameFocused)
                .onSubmit { workspace.submitRename() }
            }
            .padding(6)
            .background(.primary.opacity(0.08), in: RoundedRectangle(cornerRadius: 7))
            Button(action: { workspace.submitRename() }) {
                HStack {
                    Text(rename.titleResult)
                    Spacer()
                    Image(systemName: "return")
                }
                .padding(6)
                .foregroundStyle(.white)
                .background(Color.accentColor, in: RoundedRectangle(cornerRadius: 7))
            }
            .buttonStyle(.plain)
        }
        .font(.system(size: 13))
        .padding(6)
        .frame(width: 330)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
        .shadow(radius: 8)
        .onAppear { tabRenameFocused = true }
        .onExitCommand { workspace.rename = nil }
    }

    private var workspaceBody: some View {
        let paneInsets = Self.paneHorizontalInsets(placement: toolbarPlacement)
        return WorkspaceSidebarLayout(width: sidebarVisible ? sidebarWidth : 0,
                               trailing: toolbarPlacement == .right) {
            sidebar
                .disabled(!sidebarVisible)
                .accessibilityHidden(!sidebarVisible)
            content.padding(.leading, paneInsets.leading).padding(.trailing, paneInsets.trailing).padding(.bottom, 5)
                .padding(.top, Self.paneTopInset(placement: toolbarPlacement, fullScreen: fullScreen))
        }
        .clipped()
        .animation(animationStyle.effective(reduceMotion: reduceMotion).sidebarAnimation, value: sidebarVisible)
    }

    static func paneHorizontalInsets(placement: WorkspaceToolbarPlacement) -> (leading: CGFloat, trailing: CGFloat) {
        placement == .right ? (8, 0) : (5, 5)
    }

    private var toolbar: some View {
        let revealed = effectiveToolbarBehavior == "onHover"
        return horizontalToolbar(revealed: revealed)
    }

    private func horizontalToolbar(revealed: Bool) -> some View {
        HStack(spacing: 9) {
            if toolbarPlacement == .above && !fullScreen { Color.clear.frame(width: 95) }
            Button { workspace.showSessionPicker() } label: {
                Label(workspace.sessions.first { $0.id == workspace.currentSession }?.title ?? "Sessions",
                      systemImage: "macwindow")
                    .font(.system(size: 13, weight: .medium))
                    .lineLimit(1)
                    .frame(maxWidth: 180)
                    .fixedSize(horizontal: true, vertical: false)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Change Session")
            .accessibilityValue(workspace.unreadTabs.isEmpty ? "" : "Unread")
            .contextMenu {
                Button(workspace.sidebar ? "Hide Sidebar" : "Show Sidebar") { workspace.sidebar.toggle() }
            }
            if !workspace.sidebar {
                ScrollView(.horizontal) {
                    HStack(spacing: 0) {
                        ForEach(workspace.tabs) { tab in tabButton(tab, width: 242, inline: true) }
                    }
                    .background(.primary.opacity(scheme != .dark ? 0.05 : effectiveInterfaceStyle == .glass ? 0.085 : 0.09), in: Capsule())
                }
                .padding(.leading, 3)
                .scrollIndicators(.hidden)
                .accessibilityElement(children: .contain)
                .accessibilityLabel("Tabs")
            }
            if workspace.sidebar { Spacer(minLength: 2) }
            workspaceControls(revealed: revealed)
                .offset(y: revealed ? (toolbarPlacement == .above ? 1 : -1) : 0)
        }
        .padding(.trailing, revealed ? 5 : 12)
        .frame(height: 44)
    }

    private func workspaceControls(revealed: Bool = false) -> some View {
        HStack(alignment: revealed ? .top : .center,
               spacing: revealed ? -2 : Self.workspaceControlSpacing(placement: toolbarPlacement)) {
            if toolbarPlacement == .right { chromeButton("plus", label: "New Tab") { workspace.newTab() } }
            if toolbarPlacement != .right { activityButton(revealed: revealed) }
            chromeButton("command", label: "Command Palette", size: revealed ? Self.hoverControlSize(compact: true) : nil) {
                workspace.palette.toggle()
            }
            if toolbarPlacement == .right { activityButton() }
            else { chromeButton("plus", label: "New Tab", size: revealed ? Self.hoverControlSize() : nil) { workspace.newTab() } }
        }
    }

    static func workspaceControlSpacing(placement: WorkspaceToolbarPlacement) -> CGFloat {
        placement.vertical ? 10 : 16
    }

    static func hoverControlSize(compact: Bool = false) -> CGSize {
        CGSize(width: 36, height: compact ? 30 : 32)
    }

    private func activityButton(revealed: Bool = false) -> some View {
        chromeButton("eye", label: "Activity", unread: !workspace.unreadTabs.isEmpty,
                     size: revealed ? Self.hoverControlSize() : nil) {
            if workspace.sessionPicker && workspace.sessionPickerPage == .activity { workspace.sessionPicker = false }
            else { workspace.showSessionPicker(page: .activity) }
        }
    }

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: toolbarPlacement.vertical ? 3 : 5) {
            if toolbarPlacement.vertical {
                Group {
                    if showsToolbarWithoutHover || (effectiveToolbarBehavior == "onHover" && (hoveringToolbar || workspace.toolbarRevealed)) {
                        HStack(spacing: 10) {
                            if toolbarPlacement == .left && !fullScreen { Color.clear.frame(width: 80) }
                            if toolbarPlacement == .left {
                                chromeButton("sidebar.leading", label: "Toggle Sidebar") { workspace.toggleSidebar() }
                                Spacer(minLength: 0)
                                workspaceControls()
                            } else {
                                workspaceControls()
                                Spacer(minLength: 0)
                                chromeButton("sidebar.trailing", label: "Toggle Sidebar") { workspace.toggleSidebar() }
                            }
                        }
                        .padding(.horizontal, 12)
                    } else {
                        Color.clear.contentShape(Rectangle())
                    }
                }
                .frame(height: 50)
                .onHover { hoveringToolbar = $0 }
            }
            if !toolbarPlacement.vertical || workspace.sidebar {
                TextField("Filter Tabs", text: $workspace.tabFilter)
                    .textFieldStyle(.roundedBorder)
                    .focused($sidebarFilterFocused)
                    .padding(.horizontal, 9).padding(.top, 6)
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 5) {
                    if workspace.startupRemoteHost == nil && (workspace.currentRemoteHost != nil || !toolbarPlacement.vertical) {
                        Button("Local", action: workspace.returnToLocalSession)
                            .buttonStyle(.plain).font(.caption).foregroundStyle(.secondary)
                            .padding(.horizontal, 9).padding(.top, 6)
                    }
                    if workspace.currentRemoteHost == nil { sidebarSessions }
                    RemoteHostRows(hosts: workspace.remoteHosts, active: workspace.currentRemoteHost,
                                   connecting: workspace.connectingHost, connect: { workspace.connectHost($0) },
                                   edit: { workspace.remoteHostEditor = RemoteHosts.Draft($0) })
                    if workspace.currentRemoteHost != nil { sidebarSessions }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .accessibilityLabel("Sidebar")
        }
        .frame(width: sidebarWidth)
    }

    private var sidebarSessions: some View {
        ForEach(previewSessionOrder) { session in
            let active = session.id == workspace.currentSession
            let collapsed = workspace.collapsedSessions.contains(session.id)
            Button {
                if toolbarPlacement.vertical || active { workspace.setSessionCollapsed(!collapsed, id: session.id) }
                else { workspace.switchSession(session.id) }
            } label: {
                if toolbarPlacement.vertical {
                    Text(session.title).foregroundStyle(.secondary)
                } else {
                    Label(session.title, systemImage: active && !collapsed ? "chevron.down" : "chevron.right")
                }
            }
            .buttonStyle(.plain).font(toolbarPlacement.vertical ? .system(size: sidebarPointSize - 3) : .caption)
            .accessibilityHint(toolbarPlacement.vertical ? (collapsed ? "Expand Session" : "Collapse Session") : "")
            .padding(.horizontal, toolbarPlacement.vertical ? 20 : 9)
            .padding(.vertical, toolbarPlacement.vertical ? 2 : 0)
            .contextMenu {
                Button("Rename Session…", systemImage: "pencil") {
                    workspace.renameSession(session)
                }
                .disabled(!active)
                Button(collapsed ? "Expand Session" : "Collapse Session") {
                    workspace.setSessionCollapsed(!collapsed, id: session.id)
                }
                Button("Collapse Other Sessions", action: workspace.collapseOtherSessions)
                    .disabled(!active)
                Button("Move Session Up") { workspace.moveSession(session.id, by: -1) }
                    .disabled(workspace.sessions.first?.id == session.id)
                Button("Move Session Down") { workspace.moveSession(session.id, by: 1) }
                    .disabled(workspace.sessions.last?.id == session.id)
            }
            .onDrag {
                draggedSession = session.id
                sessionDropTarget = nil
                return NSItemProvider(object: session.id as NSString)
            }
            .onDrop(of: [.plainText], delegate: SessionHeaderDrop(
                target: session.id, dragged: $draggedSession, preview: $sessionDropTarget, move: { id, target in
                    if let index = workspace.sessions.firstIndex(where: { $0.id == target }) {
                        workspace.moveSession(id, to: index)
                    }
                }
            ))
            if active {
                ForEach(workspace.sidebarTabs) { tab in
                    tabButton(tab, width: sidebarWidth - 16)
                        .padding(.leading, toolbarPlacement.vertical ? 8 : 0)
                }
            } else if toolbarPlacement.vertical {
                ForEach(workspace.inactiveSidebarTabs(in: session.id)) { tab in
                    Button { workspace.selectSidebarTab(tab, in: session.id) } label: {
                        HStack(spacing: 8) {
                            if let program = tab.program { ProgramGlyph(program: program, badge: true, scale: sidebarScale) }
                            Text(tab.title)
                            Spacer(minLength: 0)
                        }
                        .font(.system(size: sidebarPointSize))
                        .padding(.horizontal, 10)
                        .frame(width: sidebarWidth - 16, height: 28 * sidebarScale)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .padding(.leading, 8)
                }
            }
        }
    }

    private var previewSessionOrder: [WorkspaceSession] {
        var sessions = workspace.sessions
        if let source = sessions.firstIndex(where: { $0.id == draggedSession }),
           let target = sessions.firstIndex(where: { $0.id == sessionDropTarget }) {
            let moving = sessions.remove(at: source)
            sessions.insert(moving, at: target)
        }
        return sessions
    }

    private struct SessionHeaderDrop: DropDelegate {
        let target: String
        @Binding var dragged: String?
        @Binding var preview: String?
        let move: (String, String) -> Void

        func validateDrop(info: DropInfo) -> Bool { dragged != nil }
        func dropEntered(info: DropInfo) {
            if dragged != target { preview = target }
        }
        func dropUpdated(info: DropInfo) -> DropProposal? { DropProposal(operation: .move) }
        func dropExited(info: DropInfo) {
            if preview == target { preview = nil }
        }
        func performDrop(info: DropInfo) -> Bool {
            guard let dragged else { return false }
            move(dragged, preview ?? target)
            self.dragged = nil
            preview = nil
            return true
        }
    }

    private struct RemoteHostRows: View {
        @ObservedObject var hosts: RemoteHosts
        let active: UUID?
        let connecting: UUID?
        let connect: (SSHRemoteHost) -> Void
        let edit: (SSHRemoteHost?) -> Void

        var body: some View {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(hosts.hosts) { host in
                    Button { connect(host) } label: {
                        HStack {
                            Label(host.title, systemImage: host.displayIcon.symbol)
                            if active == host.id { Image(systemName: "checkmark") }
                            if connecting == host.id { Text("Connecting…").foregroundStyle(.secondary) }
                        }
                    }
                    .help(host.addressText)
                    .contextMenu { Button("Edit Host…") { edit(host) } }
                }
                Button { edit(nil) } label: {
                    Label("Add Remote Host…", systemImage: "plus")
                }
            }
            .buttonStyle(.plain)
            .font(.caption)
            .padding(.horizontal, 9)
        }
    }

    @ViewBuilder private func tabButton(_ tab: WorkspaceTab, width: CGFloat, inline: Bool = false) -> some View {
        if inline, let rename = workspace.rename, rename.inline, rename.editsTab(tab.id) {
            HStack(spacing: 4) {
                TextField("Tab title", text: Binding(
                    get: { workspace.rename?.label ?? "" },
                    set: { workspace.rename?.label = $0 }
                ))
                .textFieldStyle(.roundedBorder)
                .focused($tabRenameFocused)
                .onAppear { tabRenameFocused = true }
                .onSubmit { workspace.submitRename() }
                Button("Restore Default Title", systemImage: "arrow.uturn.backward") {
                    workspace.submitRename(restoringDefault: true)
                }
                .labelStyle(.iconOnly)
                .buttonStyle(.plain)
                .help("Restore Default Title")
            }
            .frame(width: width, height: 32)
            .onExitCommand { workspace.rename = nil }
        } else {
            tabSelectionButton(tab, width: width, inline: inline)
        }
    }

    private func tabSelectionButton(_ tab: WorkspaceTab, width: CGFloat, inline: Bool) -> some View {
        Button { workspace.select(tab.id) } label: {
            HStack(spacing: inline ? 10 : 8) {
                if inline {
                    horizontalTabIcons(tab)
                } else if let pane = tab.panes.first(where: { $0.id == tab.focus }) ?? tab.panes.first {
                    ProgramIcon(pane: pane, badge: true, scale: toolbarPlacement.vertical ? sidebarScale : 1)
                }
                Text(tab.title)
                Spacer(minLength: 0)
                if workspace.unreadTabs.contains(tab.id) {
                    Image(systemName: "circle.fill").font(.system(size: 6)).foregroundStyle(Color.accentColor)
                        .accessibilityLabel("Unread")
                }
                if workspace.mutedTabs.contains(tab.id) {
                    Image(systemName: "speaker.slash").accessibilityLabel("Muted")
                } else if showsInTabs, let status = workspace.activity
                    .filter({ item in
                        showsActivityState(item.state) && tab.panes.contains { $0.id == item.block }
                    })
                    .min(by: { $0.priority < $1.priority }) {
                    if let progress = status.progress, status.state == "working" {
                        ProgressView(value: Double(progress), total: 100)
                            .frame(width: 30)
                            .accessibilityLabel(status.tabStatus)
                    } else if status.state == "blocked" {
                        BlockedTabBadge(message: status.message ?? status.tabStatus,
                                        animates: animateBlockedTabs && !reduceMotion)
                    } else {
                        Image(systemName: "waveform").accessibilityLabel(status.tabStatus)
                    }
                }
                if inline, let index = workspace.tabs.firstIndex(where: { $0.id == tab.id }),
                   let hint = Self.tabShortcutHint(at: index, modifiers: tabShortcutModifiers) {
                    Text(hint)
                        .font(.system(size: 9, weight: .medium))
                        .padding(.horizontal, 4)
                        .background(.primary.opacity(0.06), in: Capsule())
                }
            }
            .font(.system(size: !inline && toolbarPlacement.vertical ? sidebarPointSize : 13))
            .padding(.horizontal, inline ? 12 : 10)
            .frame(width: width, height: inline ? 32 : 28 * (toolbarPlacement.vertical ? sidebarScale : 1))
            .background {
                if tab.id == workspace.selection {
                    Capsule().fill(selectedTabFill(inline: inline))
                        .overlay { Capsule().strokeBorder(.primary.opacity(0.10), lineWidth: 0.8) }
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .simultaneousGesture(TapGesture(count: 2).onEnded {
            workspace.select(tab.id)
            workspace.beginTabRename(tab, inline: inline)
        })
        .accessibilityAddTraits(tab.id == workspace.selection ? .isSelected : [])
        .background(TabHoverCard(id: tab.id, title: tab.title, load: { workspace.loadTabHover(tab, completion: $0) }))
        .contextMenu {
            Button("Rename Tab…", systemImage: "pencil") {
                workspace.beginTabRename(tab, inline: false)
            }
            Button(workspace.mutedTabs.contains(tab.id) ? "Unmute Tab" : "Mute Tab", systemImage: "speaker.slash") {
                workspace.toggleTabMute(tab.id)
            }
            .keyboardShortcut(ShortcutPreferences.primaryChord(for: "client.tab.mute",
                overrides: ShortcutPreferences.overrides(from: workspaceShortcutOverrides)).flatMap(Self.keyboardShortcut))
            Button("Mark as Unread", systemImage: "circle.fill") {
                workspace.markTabUnread(tab.id)
            }
            .keyboardShortcut(ShortcutPreferences.primaryChord(for: "client.tab.unread",
                overrides: ShortcutPreferences.overrides(from: workspaceShortcutOverrides)).flatMap(Self.keyboardShortcut))
            Divider()
            Button("Move Tab Left", systemImage: "arrow.left.square") {
                workspace.select(tab.id)
                workspace.moveTab(-1)
            }
            .keyboardShortcut(ShortcutPreferences.primaryChord(for: "client.tab.move.backward",
                overrides: ShortcutPreferences.overrides(from: workspaceShortcutOverrides)).flatMap(Self.keyboardShortcut))
            .disabled(workspace.tabs.first?.id == tab.id)
            Button("Move Tab Right", systemImage: "arrow.right.square") {
                workspace.select(tab.id)
                workspace.moveTab(1)
            }
            .keyboardShortcut(ShortcutPreferences.primaryChord(for: "client.tab.move.forward",
                overrides: ShortcutPreferences.overrides(from: workspaceShortcutOverrides)).flatMap(Self.keyboardShortcut))
            .disabled(workspace.tabs.last?.id == tab.id)
            Button("Move into Current Tab", systemImage: "rectangle.split.2x1") {
                workspace.mergeTabIntoCurrent(tab.id)
            }
            .disabled(!workspace.canMergeTab(tab.id))
            Menu("Move to Session") {
                ForEach(workspace.tabDestinations) { session in
                    Button(session.title) { workspace.transferTab(tab.id, to: session.id) }
                }
            }
            .disabled(workspace.tabDestinations.isEmpty)
            Divider()
            Button("Close Tab", systemImage: "xmark") { workspace.closeTab(tab.id) }
                .keyboardShortcut(ShortcutPreferences.primaryChord(for: "client.tab.close",
                    overrides: ShortcutPreferences.overrides(from: workspaceShortcutOverrides)).flatMap(Self.keyboardShortcut))
        }
    }

    private struct BlockedTabBadge: View {
        let message: String
        let animates: Bool
        @State private var start = Date()

        var body: some View {
            Group {
                if animates {
                    TimelineView(.animation) { timeline in
                        let elapsed = max(0, timeline.date.timeIntervalSince(start))
                        let bounce = min(1, elapsed.truncatingRemainder(dividingBy: 1.6) * 2)
                        let width = (message as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 10)]).width
                        let phase = max(0, elapsed - 1) * 24
                        HStack(spacing: 4) {
                            Image(systemName: "exclamationmark.circle.fill")
                                .offset(y: -3 * sin(bounce * .pi))
                            Text(message)
                                .font(.system(size: 10))
                                .fixedSize()
                                .offset(x: -(phase.truncatingRemainder(dividingBy: width + 64)))
                                .frame(width: 60, alignment: .leading)
                                .clipped()
                        }
                    }
                    .onAppear { start = Date() }
                } else {
                    Image(systemName: "exclamationmark.circle.fill")
                }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Waiting for you")
            .accessibilityValue(message)
        }
    }

    static func horizontalTabIconIDs(_ paneIDs: [String], focused: String, limit: Int) -> [String] {
        let ordered = paneIDs.contains(focused) ? [focused] + paneIDs.filter { $0 != focused } : paneIDs
        return Array(ordered.prefix(min(5, max(0, limit))))
    }

    @ViewBuilder private func horizontalTabIcons(_ tab: WorkspaceTab) -> some View {
        let panes = tab.panes
        let ids = Self.horizontalTabIconIDs(panes.map(\.id), focused: tab.focus, limit: tabIconCount)
        if !ids.isEmpty {
            let step: CGFloat = 5
            ZStack(alignment: .leading) {
                ForEach(Array(ids.enumerated().reversed()), id: \.element) { index, id in
                    if let pane = panes.first(where: { $0.id == id }) {
                        ProgramIcon(pane: pane, badge: true)
                            .background(.background, in: RoundedRectangle(cornerRadius: 4))
                            .offset(x: CGFloat(index) * step)
                    }
                }
            }
            .frame(width: 20 + CGFloat(ids.count - 1) * step, alignment: .leading)
            .accessibilityHidden(true)
        }
    }

    private func selectedTabFill(inline: Bool) -> AnyShapeStyle {
        if inline, !customQuickTerminalStyle {
            if scheme != .dark { return AnyShapeStyle(Color.white.opacity(0.72)) }
            if effectiveInterfaceStyle == .glass { return AnyShapeStyle(Color.black.opacity(0.33)) }
            return AnyShapeStyle(Color.white.opacity(0.075))
        }
        guard effectiveInterfaceStyle == .glass, !customQuickTerminalStyle else {
            return AnyShapeStyle(.background)
        }
        return AnyShapeStyle(scheme == .dark ? Color.primary.opacity(0.08) : Color.white.opacity(0.55))
    }

    private func showsActivityState(_ state: String) -> Bool {
        guard activityVisibility.includes(state) else { return false }
        return switch ActivityNotificationEvent(rawValue: state) {
        case .working: showsWorking
        case .blocked: showsBlocked
        case .error: showsErrors
        case .done: showsDone
        case nil: false
        }
    }

    @ViewBuilder private var content: some View {
        if workspace.serverStopped {
            ContentUnavailableView {
                Label("Spot Server Stopped", systemImage: "server.rack")
            } actions: {
                Button("Start Server", action: workspace.startStoppedServer)
            }
        } else if workspace.serverStartupFailure != nil {
            ContentUnavailableView {
                Label("Spot Server Failed", systemImage: "exclamationmark.triangle")
            } actions: {
                Button("Start Again", action: workspace.retryServerStartup)
                Button("Open Diagnostics…") { showReconnectDiagnostics = true }
            }
        } else if let tab = workspace.tab {
            Group {
                if workspace.zoom, let pane = workspace.activePane {
                    paneView(pane, focused: true)
                } else {
                    tree(tab.tree, focus: tab.focus, extendsUnderTitlebar: toolbarPlacement.vertical && !fullScreen && !isQuickTerminal)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .overlay {
                            if !tab.floating.isEmpty {
                                GeometryReader { geometry in
                                    ForEach(tab.floating.filter { !$0.minimized }) { layer in
                                        let size = geometry.size
                                        let bounds = floatingDrag.flatMap { $0.id == layer.id ? $0.bounds : nil } ?? layer.bounds
                                        tree(layer.tree, focus: tab.focus, floating: (layer, size))
                                            .frame(width: geometry.size.width * layer.bounds.width,
                                                   height: geometry.size.height * layer.bounds.height)
                                            .shadow(radius: 14, y: 5)
                                            .position(x: size.width * bounds.midX, y: size.height * bounds.midY)
                                            .accessibilityElement(children: .contain)
                                            .accessibilityLabel("Floating pane")
                                    }
                                }
                                .coordinateSpace(name: "floatingPaneArea")
                            }
                        }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Split layout")
            .animation(reduceMotion || animationStyle == .off || !paneBorder ? nil : paneBorderTransition.animation, value: tab.focus)
            .overlay(alignment: .bottomTrailing) {
                let minimized = tab.floating.filter(\.minimized)
                if !minimized.isEmpty {
                    HStack(spacing: 6) {
                        ForEach(minimized) { layer in
                            let title = layer.tree.panes.first?.title ?? "Floating Window"
                            Button {
                                workspace.setFloatingLayers([layer.id], minimized: false, focus: true)
                            } label: {
                                Label(title, systemImage: "macwindow")
                                    .font(.caption)
                                    .lineLimit(1)
                                    .padding(.horizontal, 9)
                                    .padding(.vertical, 4)
                                    .background(.regularMaterial, in: Capsule())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Show \(title)")
                        }
                    }
                    .padding(8)
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel("Minimized Floating Windows")
                }
            }
            .overlay(alignment: .bottomLeading) {
                if let error = workspace.failure {
                    Text(error).font(.caption).padding(8).background(.regularMaterial, in: RoundedRectangle(cornerRadius: 5))
                }
            }
            .overlay {
                if let host = workspace.reconnectingHost, workspace.showsFullReconnect {
                    VStack(spacing: 14) {
                        Image(systemName: "arrow.trianglehead.clockwise.rotate.90")
                            .font(.system(size: 30)).foregroundStyle(.tertiary)
                            .accessibilityHidden(true)
                        Text("Reconnecting to\n\(host.title)")
                            .font(.title2.bold()).multilineTextAlignment(.center)
                        Text("Connection attempt \(workspace.reconnectFailures) failed. Trying again automatically.")
                            .font(.caption).foregroundStyle(.secondary)
                        Button("Open Diagnostics…") { showReconnectDiagnostics = true }
                            .buttonStyle(.bordered).tint(.accentColor)
                    }
                    .padding(16)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Color(nsColor: TerminalColors.background), in: RoundedRectangle(cornerRadius: 7))
                }
            }
        } else if let error = workspace.failure {
            ContentUnavailableView("Could Not Open Spot", systemImage: "exclamationmark.triangle", description: Text(error))
        } else if workspace.currentSession != nil {
            VStack(spacing: 6) {
                if let title = workspace.emptySessionTitle {
                    Text(title).foregroundStyle(.secondary)
                }
                Button(action: workspace.newTab) {
                    Image(systemName: "plus").font(.title2).padding(12)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("New Tab")
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            ProgressView("Connecting to Spot…").frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private struct FloatingDrag {
        let id: String
        let bounds: CGRect
    }

    static func movedFloatingBounds(_ bounds: CGRect, translation: CGSize, in size: CGSize) -> CGRect {
        guard size.width > 0, size.height > 0 else { return bounds }
        return CGRect(x: min(1 - bounds.width, max(0, bounds.minX + translation.width / size.width)),
                      y: min(1 - bounds.height, max(0, bounds.minY + translation.height / size.height)),
                      width: bounds.width, height: bounds.height)
    }

    private func tree(_ node: PaneTree, focus: String, extendsUnderTitlebar: Bool = false,
                      floating: (FloatingPaneLayer, CGSize)? = nil) -> AnyView {
        if FlatPaneLayout.isDeep(node) {
            let layout = FlatPaneLayout(node, topInset: extendsUnderTitlebar
                ? Self.paneTopInset(placement: toolbarPlacement, fullScreen: fullScreen) : 0)
            return AnyView(layout {
                ForEach(layout.panes) { pane in
                    GeometryReader { geometry in
                        paneView(pane, focused: focus == pane.id, floating: floating, allowsSmallFrame: true,
                                 allowsHeader: geometry.size.height >= 60)
                    }
                }
            })
        }
        return splitView(node, focus: focus, extendsUnderTitlebar: extendsUnderTitlebar, floating: floating)
    }

    private func splitView(_ node: PaneTree, focus: String, extendsUnderTitlebar: Bool,
                           floating: (FloatingPaneLayer, CGSize)?) -> AnyView {
        switch node {
        case .empty: return AnyView(Color.clear)
        case let .terminal(pane): return AnyView(paneView(pane, focused: focus == pane.id, floating: floating))
        case let .split(horizontal, a, b):
            func branch(_ node: PaneTree, reachesTop: Bool) -> some View {
                let extends = extendsUnderTitlebar && reachesTop
                return splitView(node, focus: focus, extendsUnderTitlebar: false, floating: floating)
                    .padding(.top, extends ? Self.paneTopInset(placement: toolbarPlacement, fullScreen: fullScreen) : 0)
                    .ignoresSafeArea(.container, edges: extends ? .top : [])
            }
            if horizontal {
                return AnyView(HSplitView {
                    branch(a, reachesTop: true)
                    branch(b, reachesTop: true)
                })
            }
            return AnyView(VSplitView {
                branch(a, reachesTop: true)
                branch(b, reachesTop: false)
            })
        }
    }

    private func paneView(_ pane: TerminalPane, focused: Bool, floating: (FloatingPaneLayer, CGSize)? = nil,
                          allowsSmallFrame: Bool = false, allowsHeader: Bool = true) -> some View {
        let glassTint = PlatformRenderView.glassTint(scheme: scheme, style: effectiveInterfaceStyle, focused: focused)
        let blendsActivePane = focused && scheme == .dark && interfaceStyle == .glass && !customQuickTerminalStyle
        let showsBackdrop = !focused || blendsActivePane
        let paneBackground = glassTint > 0
            ? PlatformRenderView.tintedBackground(SettingsTheme.merinoDarkBackground, tint: glassTint)
            : TerminalColors.background
        let compact = (customQuickTerminalStyle ? quickTerminalPaneDensity : paneDensity) == "compact"
        let titleInset = Self.paneTitleInset(placement: toolbarPlacement, fullScreen: fullScreen,
                                            zoomed: workspace.zoom, leadingPane: workspace.tab?.tree.panes.first?.id == pane.id)
        return VStack(alignment: .leading, spacing: 0) {
            if allowsHeader && (showsPaneHeaders || workspace.revealedPaneHeader == pane.id
                || (paneHeaderVisibility == "onHover" && hoveredPane == pane.id)) {
                PaneHeader(pane: pane, tint: tintPaneHeader) {
                    HStack(spacing: 7) {
                        PaneTitle(pane: pane)
                            .padding(.top, compact ? 0 : 6)
                            .contentShape(Rectangle())
                            .onTapGesture(count: 2) {
                                workspace.focus(pane.id)
                                workspace.beginPaneRename(pane)
                            }
                        Spacer()
                        if focused {
                            chromeButton("rectangle.split.2x1", label: "Split Right") { workspace.split(.right) }
                            chromeButton("rectangle.split.1x2", label: "Split Down") { workspace.split(.down) }
                            chromeButton("rectangle.on.rectangle", label: "Float Pane") { workspace.floatPane(pane) }
                                .disabled(workspace.tab?.floatingIndex(containing: pane.id) != nil)
                            chromeButton(workspace.zoom ? "arrow.down.right.and.arrow.up.left" : "arrow.up.left.and.arrow.down.right",
                                         label: workspace.zoom ? "Unzoom Pane" : "Zoom Pane") { workspace.zoom.toggle() }
                            chromeButton("xmark", label: "Close Pane") { workspace.closePane() }
                        }
                        if let tab = workspace.tab, let index = tab.floatingIndex(containing: pane.id) {
                            chromeButton("minus", label: "Minimize Floating Window") {
                                workspace.setFloatingLayers([tab.floating[index].id], minimized: true)
                            }
                        }
                    }
                    .padding(.leading, titleInset)
                    .padding(.trailing, 9)
                    .frame(height: Self.paneHeaderHeight(compact: compact))
                    .contentShape(Rectangle())
                    .gesture(DragGesture(coordinateSpace: .named("floatingPaneArea"))
                        .updating($floatingDrag) { value, state, _ in
                            guard let (layer, size) = floating else { return }
                            state = FloatingDrag(id: layer.id, bounds: Self.movedFloatingBounds(layer.bounds, translation: value.translation, in: size))
                        }
                        .onEnded { value in
                            guard let (layer, size) = floating else { return }
                            workspace.moveFloatingLayer(layer.id, to: Self.movedFloatingBounds(layer.bounds, translation: value.translation, in: size))
                        }, including: floating == nil ? .none : .all)
                    .onTapGesture { workspace.focus(pane.id) }
                    .contextMenu {
                        Button("Rename Pane…", systemImage: "pencil") {
                            workspace.beginPaneRename(pane)
                        }
                        Button("Reset Terminal", systemImage: "arrow.counterclockwise") {
                            workspace.terminal("reset", pane: pane.id, args: [:])
                        }
                        Divider()
                        Button("Split Right", systemImage: "rectangle.split.2x1") {
                            workspace.focus(pane.id)
                            workspace.split(.right)
                        }
                        Button("Split Down", systemImage: "rectangle.split.1x2") {
                            workspace.focus(pane.id)
                            workspace.split(.down)
                        }
                        Divider()
                        Button("Float Pane", systemImage: "macwindow") { workspace.floatPane(pane) }
                            .disabled(workspace.tab?.floatingIndex(containing: pane.id) != nil)
                        if let tab = workspace.tab, let index = tab.floatingIndex(containing: pane.id) {
                            Button("Minimize Floating Window", systemImage: "minus") {
                                workspace.setFloatingLayers([tab.floating[index].id], minimized: true)
                            }
                        }
                        Button(workspace.zoom ? "Unzoom Pane" : "Zoom Pane", systemImage: "arrow.up.left.and.arrow.down.right") {
                            workspace.focus(pane.id)
                            workspace.zoom.toggle()
                        }
                        Divider()
                        Button("Close Pane", systemImage: "xmark") {
                            workspace.focus(pane.id)
                            workspace.closePane()
                        }
                    }
                }
                .padding(.bottom, Self.paneHeaderTerminalGap(compact: compact))
            }
            NativeTerminalView(pane: pane, workspace: workspace, focused: focused, glassTint: glassTint,
                               showsBackdrop: showsBackdrop)
                .overlay(alignment: .bottomLeading) {
                    if workspace.reconnectingHost == nil, let failure = pane.failure {
                        Text(failure).font(.caption).padding(8)
                    }
                }
                .overlay(alignment: .topTrailing) {
                    if let host = workspace.reconnectingHost, !workspace.showsFullReconnect {
                        HStack(spacing: 6) {
                            if workspace.connectingHost == host.id { ProgressView().controlSize(.mini) }
                            Text("Reconnecting… Content preserved.").font(.caption)
                            Button("Retry") { workspace.retryRemoteConnection() }
                                .disabled(workspace.connectingHost == host.id)
                        }
                        .padding(6)
                        .background(.regularMaterial, in: Capsule())
                        .padding(8)
                    } else {
                        PaneExitBadge(pane: pane)
                    }
                }
        }
        .frame(minWidth: allowsSmallFrame ? 0 : 135, maxWidth: allowsSmallFrame ? .infinity : nil,
               minHeight: allowsSmallFrame ? 0 : 105, maxHeight: allowsSmallFrame ? .infinity : nil)
        .onHover { inside in
            if inside { hoveredPane = pane.id }
            else if hoveredPane == pane.id { hoveredPane = nil }
        }
        .background {
            if blendsActivePane {
                darkGlassPaneTint.opacity(Self.darkGlassActivePaneOpacity)
            } else if !showsBackdrop {
                Color(nsColor: paneBackground)
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: 7))
        .overlay {
            RoundedRectangle(cornerRadius: 7)
                .strokeBorder(.primary.opacity(focused ? 0.16 : 0.07), lineWidth: 0.8)
                .allowsHitTesting(false)
        }
        .overlay {
            if paneBorder {
                if paneBorderTransition == .move && !reduceMotion && animationStyle != .off {
                    if focused {
                        RoundedRectangle(cornerRadius: 7)
                            .strokeBorder(paneHighlightColor.opacity(paneBorderOpacity), lineWidth: 1)
                            .matchedGeometryEffect(id: "activePaneHighlight", in: paneHighlightNamespace)
                            .transition(.identity)
                            .allowsHitTesting(false)
                    }
                } else {
                    RoundedRectangle(cornerRadius: 7)
                        .strokeBorder(paneHighlightColor, lineWidth: 1)
                        .opacity(focused ? paneBorderOpacity : 0)
                        .allowsHitTesting(false)
                }
            }
        }
    }

    static func paneHeaderHeight(compact: Bool) -> CGFloat { compact ? 18 : 28 }
    static func paneHeaderTerminalGap(compact: Bool) -> CGFloat { compact ? 0 : 3 }

    static func paneTitleInset(placement: WorkspaceToolbarPlacement, fullScreen: Bool, zoomed: Bool, leadingPane: Bool) -> CGFloat {
        placement == .right && !fullScreen && (zoomed || leadingPane) ? 94 : 14
    }

    private struct PaneExitBadge: View {
        @ObservedObject var pane: TerminalPane

        var body: some View {
            if pane.surface?.childExited == true {
                Label("Exited", systemImage: "nosign")
                    .font(.caption)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(.regularMaterial, in: Capsule())
                    .padding(8)
                    .allowsHitTesting(false)
            }
        }
    }

    private struct PaneHeader<Content: View>: View {
        @ObservedObject var pane: TerminalPane
        let tint: Bool
        @ViewBuilder var content: () -> Content

        var body: some View {
            content().background {
                if tint, let fill = pane.surface?.programBackground { Color(nsColor: fill) }
            }
        }
    }

    private struct PaneTitle: View {
        @ObservedObject var pane: TerminalPane

        var body: some View {
            HStack(spacing: 5) {
                ProgramIcon(pane: pane, badge: false)
                Text(pane.title)
            }
            .font(.system(size: 13, weight: .medium))
        }
    }

    fileprivate struct ProgramIcon: View {
        @ObservedObject var pane: TerminalPane
        let badge: Bool
        var scale: CGFloat = 1

        var body: some View { ProgramGlyph(program: pane.programName, badge: badge, scale: scale) }
    }

    private struct ProgramGlyph: View {
        let program: String
        let badge: Bool
        var scale: CGFloat = 1

        var body: some View {
            let glyph = switch program {
            case "zsh": "WorkspaceZshGlyph"
            case "sleep": "WorkspaceSleepGlyph"
            default: "WorkspaceTerminalGlyph"
            }
            Image(glyph)
                .resizable()
                .scaledToFit()
                .frame(width: 14 * scale, height: 14 * scale)
                .padding(.horizontal, badge ? 3 : 0)
                .background {
                    if badge {
                        RoundedRectangle(cornerRadius: 4).fill(program == "zsh" ? Color(white: 0.14) : Color.primary.opacity(0.07))
                    }
                }
                .accessibilityHidden(true)
        }
    }

    private func chromeButton(_ image: String, label: String, unread: Bool = false, size: CGSize? = nil,
                              action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: image)
                .font(.system(size: 11, weight: .medium))
                .frame(minWidth: size?.width ?? 18, minHeight: size?.height ?? 19)
                .contentShape(Rectangle())
                .overlay(alignment: .topTrailing) {
                    if unread { Circle().fill(Color.accentColor).frame(width: 5, height: 5) }
                }
        }
        .buttonStyle(.plain)
        .foregroundStyle(.secondary)
        .accessibilityLabel(label)
        .accessibilityValue(unread ? "Unread" : "")
        .help(label)
    }
}

private struct TabHoverCard: NSViewRepresentable {
    let id: String
    let title: String
    let load: (@escaping ([TabHoverPane]) -> Void) -> Void

    func makeNSView(context: Context) -> Anchor { Anchor() }

    func updateNSView(_ view: Anchor, context: Context) {
        if view.title != title || view.id != id {
            view.dismiss()
            view.title = title
            view.id = id
        }
        view.load = load
    }

    final class Anchor: NSView {
        var title = ""
        var id = ""
        var load: ((@escaping ([TabHoverPane]) -> Void) -> Void)?
        private var tracking: NSTrackingArea?
        private var pending: DispatchWorkItem?
        private var panel: NSPanel?
        private var hoverID: UUID?

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func updateTrackingAreas() {
            super.updateTrackingAreas()
            if let tracking { removeTrackingArea(tracking) }
            let tracking = NSTrackingArea(rect: .zero, options: [.inVisibleRect, .activeInKeyWindow, .mouseEnteredAndExited],
                                          owner: self)
            addTrackingArea(tracking)
            self.tracking = tracking
        }

        override func viewWillMove(toWindow newWindow: NSWindow?) {
            dismiss()
            super.viewWillMove(toWindow: newWindow)
        }

        override func mouseEntered(with event: NSEvent) {
            dismiss()
            let pending = DispatchWorkItem { [weak self] in self?.show() }
            self.pending = pending
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.65, execute: pending)
        }

        override func mouseExited(with event: NSEvent) { dismiss() }

        func dismiss() {
            pending?.cancel()
            pending = nil
            hoverID = nil
            if let panel {
                panel.parent?.removeChildWindow(panel)
                panel.orderOut(nil)
                self.panel = nil
            }
        }

        private func show() {
            let hoverID = UUID()
            self.hoverID = hoverID
            load? { [weak self] rows in
                guard let self, self.hoverID == hoverID else { return }
                self.show(rows)
            }
        }

        private func show(_ rows: [TabHoverPane]) {
            guard let window, window.isKeyWindow, !isHiddenOrHasHiddenAncestor,
                  visibleRect.contains(convert(window.mouseLocationOutsideOfEventStream, from: nil)) else { return }
            let anchor = window.convertToScreen(convert(bounds, to: nil))
            let screen = window.screen?.visibleFrame ?? window.frame
            let width = max(anchor.width, 190)
            let title = self.title
            let content = NSHostingView(rootView: VStack(alignment: .leading, spacing: 4) {
                Text(title).fontWeight(.semibold)
                ForEach(rows.filter {
                    $0.hasHoverDetails(tabTitle: title, multiplePanes: rows.count > 1)
                }) { row in
                    VStack(alignment: .leading, spacing: 2) {
                        if rows.count > 1 || row.title != title {
                            Label(row.title, systemImage: "terminal")
                        }
                        if let directory = row.hoverDirectory(tabTitle: title) {
                            Text(directory).foregroundStyle(.secondary)
                        }
                        ForEach(row.activity) { item in
                            Text(item.tabStatus)
                            if let message = item.message { Text(message).foregroundStyle(.secondary) }
                        }
                        if let child = row.child { Label(child, systemImage: "terminal").foregroundStyle(.secondary) }
                    }
                    .padding(.leading, 6)
                }
            }
            .font(.system(size: 11))
            .lineLimit(1)
            .padding(.horizontal, 12)
            .padding(.vertical, 5)
            .frame(width: width, alignment: .leading)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 9)))
            let height = content.fittingSize.height
            let x = min(max(screen.minX, anchor.minX), screen.maxX - width)
            let y = anchor.minY - height - 4
            let frame = CGRect(x: x, y: y >= screen.minY ? y : anchor.maxY + 4, width: width, height: height)
            let panel = NSPanel(contentRect: frame, styleMask: [.borderless, .nonactivatingPanel],
                                backing: .buffered, defer: false)
            panel.isOpaque = false
            panel.backgroundColor = .clear
            panel.ignoresMouseEvents = true
            panel.hidesOnDeactivate = true
            panel.setAccessibilitySubrole(.systemDialog)
            panel.appearance = window.effectiveAppearance
            panel.contentView = content
            window.addChildWindow(panel, ordered: .above)
            self.panel = panel
        }
    }
}

private struct SessionPickerPresenter: NSViewRepresentable {
    let workspace: Workspace
    let isPresented: Bool

    func makeNSView(context: Context) -> Anchor { Anchor() }

    func updateNSView(_ view: Anchor, context: Context) {
        view.workspace = workspace
        view.isPresented = isPresented
        view.updatePanel()
    }

    static func dismantleNSView(_ view: Anchor, coordinator: ()) { view.dismiss() }

    final class Anchor: NSView {
        weak var workspace: Workspace?
        var isPresented = false
        private var panel: Panel?
        private var monitor: Any?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            updatePanel()
        }

        func updatePanel() {
            guard isPresented, let workspace, let window else { dismiss(); return }
            guard panel == nil else { return }
            let frame = SessionPickerView.panelFrame(in: window.frame)
            let panel = Panel(contentRect: frame, styleMask: [.borderless, .nonactivatingPanel],
                              backing: .buffered, defer: false)
            panel.isOpaque = false
            panel.backgroundColor = .clear
            panel.hasShadow = true
            panel.hidesOnDeactivate = true
            panel.isReleasedWhenClosed = false
            panel.animationBehavior = .none
            panel.appearance = window.effectiveAppearance
            panel.contentView = NSHostingView(rootView: SessionPickerView(workspace: workspace))
            window.addChildWindow(panel, ordered: .above)
            self.panel = panel
            panel.makeKeyAndOrderFront(nil)
            monitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown, .keyDown]) {
                [weak workspace, weak window, weak panel] event in
                if event.type == .keyDown, event.window === panel, let workspace,
                   workspace.sessionPickerPage == .sessions,
                   let chord = ActionCatalog.chord(event),
                   ShortcutPreferences.bindings(for: chord).contains(where: { $0.action == "session.new" }) {
                    workspace.createSessionFromPicker()
                    return nil
                }
                if event.type == .keyDown, event.window === panel,
                   event.keyCode == 53 || ActionCatalog.chord(event) == "cmd+k" {
                    workspace?.sessionPicker = false
                    return nil
                }
                if event.type != .keyDown, event.window === window {
                    workspace?.sessionPicker = false
                }
                return event
            }
        }

        func dismiss() {
            if let monitor { NSEvent.removeMonitor(monitor) }
            monitor = nil
            guard let panel else { return }
            let parent = panel.parent
            let wasKey = panel.isKeyWindow
            parent?.removeChildWindow(panel)
            panel.orderOut(nil)
            self.panel = nil
            if wasKey { parent?.makeKey() }
        }
    }

    private final class Panel: NSPanel {
        override var canBecomeKey: Bool { true }
    }
}

enum SessionPickerPage: String, CaseIterable {
    case sessions = "Sessions"
    case activity = "Activity"
}

struct SessionPickerView: View {
    @AppStorage(WorkspacePreference.vimListMotions) private var vimListMotions = false
    @State private var resultIndex: Int?
    @ObservedObject var workspace: Workspace
    @FocusState private var searchFocused: Bool
    @Environment(\.colorScheme) private var scheme
    @AppStorage(WorkspacePreference.showsIdleActivity) private var showsIdle = WorkspacePreference.showsIdleActivityDefault
    var activityVisibility = ActivityVisibility()
    @AppStorage(WorkspacePreference.interfaceStyle) private var interfaceStyle = SettingsInterfaceStyle.classic

    static func panelFrame(in window: CGRect) -> CGRect {
        CGRect(x: window.minX + 82, y: window.maxY - 43 - 377, width: 194, height: 377)
    }

    private var query: String { workspace.sessionPickerQuery }

    private var matches: [WorkspaceSession] {
        workspace.sessions.filter { query.isEmpty || $0.title.localizedCaseInsensitiveContains(query) }
    }

    private var panelFill: [Color] {
        if scheme == .light { return [Color(white: 0.97)] }
        let colors: [UInt32] = interfaceStyle.isGlass ? [0x202328, 0x17191e] : [0x1e2023]
        return colors.map { Color(nsColor: SettingsTheme.color($0)) }
    }

    var body: some View {
        VStack(spacing: 5) {
            Picker("Workspace Picker", selection: $workspace.sessionPickerPage) {
                ForEach(SessionPickerPage.allCases, id: \.self) { page in
                    Text(page.rawValue).tag(page)
                }
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            if workspace.sessionPickerPage == .activity {
                ActivityView(activity: workspace.activity.filter {
                    (showsIdle || $0.state != "idle") && activityVisibility.includes($0.state)
                },
                             sessions: workspace.sessions, grouping: $workspace.activityGrouping,
                             window: workspace.window, embedded: true, activate: workspace.openActivity)
            } else {
                sessionsPage
            }
        }
        .font(.system(size: 12))
        .padding(5)
        .frame(width: 194, height: 377)
        .background(LinearGradient(colors: panelFill, startPoint: .top, endPoint: .bottom),
                    in: RoundedRectangle(cornerRadius: 10))
        .overlay { RoundedRectangle(cornerRadius: 10).strokeBorder(.primary.opacity(0.16)).allowsHitTesting(false) }
    }

    private var sessionsPage: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                    .frame(width: 17)
                TextEditor(text: $workspace.sessionPickerDraft)
                    .scrollContentBackground(.hidden)
                    .contentMargins(0, for: .scrollContent)
                    .frame(height: 16)
                    .overlay(alignment: .leading) {
                        if workspace.sessionPickerDraft.isEmpty {
                            Text("Filter or create…").foregroundStyle(.secondary)
                                .padding(.leading, 4)
                                .allowsHitTesting(false)
                                .accessibilityHidden(true)
                        }
                    }
                    .accessibilityLabel("Session Filter")
                    .focused($searchFocused)
                    .onKeyPress(phases: .down) { press in
                        guard vimListMotions, press.modifiers == .control, !matches.isEmpty else { return .ignored }
                        let chord: String
                        switch press.characters.lowercased() {
                        case "j", "\u{a}": chord = "ctrl+j"
                        case "k", "\u{b}": chord = "ctrl+k"
                        default: return .ignored
                        }
                        resultIndex = ActionPalette.moveSelection(from: resultIndex ?? 0, chord: chord, count: matches.count, vim: true)
                        return .handled
                    }
                    .onKeyPress(.return) {
                        if !matches.isEmpty { workspace.switchSession(matches[min(matches.count - 1, resultIndex ?? 0)].id) }
                        else if !query.isEmpty { workspace.createSessionFromPicker() }
                        return .handled
                    }
            }
            .padding(.horizontal, 9)
            .frame(height: 30)
            .background(.primary.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
            ScrollViewReader { scroll in
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(matches) { session in
                            sessionRow(session).id(session.id)
                        }
                    }
                }
                .onAppear {
                    if let current = workspace.currentSession { scroll.scrollTo(current) }
                }
                .onChange(of: resultIndex) { _, index in
                    if let index, matches.indices.contains(index) { scroll.scrollTo(matches[index].id) }
                }
            }
            Divider()
            Button("New Session", systemImage: "rectangle.on.rectangle.badge.plus", action: workspace.createSessionFromPicker)
                .buttonStyle(.plain)
                .padding(.horizontal, 9)
                .frame(height: 26)
            Divider()
            Button("Add Remote Host…", systemImage: "network") {
                workspace.sessionPicker = false
                workspace.perform("client.host.add")
            }
            .buttonStyle(.plain)
            .padding(.horizontal, 9)
            .frame(height: 26)
        }
        .defaultFocus($searchFocused, true)
        .onChange(of: query) { _, _ in resultIndex = nil }
        .onAppear {
            DispatchQueue.main.async { searchFocused = true }
        }
    }

    private func sessionRow(_ session: WorkspaceSession) -> some View {
        let selected = workspace.currentSession == session.id
        let highlighted = resultIndex.flatMap { matches.indices.contains($0) ? matches[$0].id : nil }
            .map { $0 == session.id } ?? selected
        return Button { workspace.switchSession(session.id) } label: {
            HStack(spacing: 6) {
                Image(systemName: "checkmark")
                    .opacity(selected ? 1 : 0)
                    .frame(width: 14)
                    .accessibilityHidden(true)
                Text(session.title).lineLimit(1)
                if workspace.hasUnreadTabs(in: session.id) {
                    Image(systemName: "circle.fill").font(.system(size: 6))
                        .foregroundStyle(highlighted ? Color.white : Color.accentColor)
                        .accessibilityLabel("Unread")
                }
                Spacer(minLength: 0)
            }
            .foregroundStyle(highlighted ? Color.white : Color.primary)
            .padding(.horizontal, 9)
            .frame(height: 28)
            .background(highlighted ? Color.accentColor : Color.clear, in: RoundedRectangle(cornerRadius: 6))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .contextMenu {
            Button("New Tab in Session", systemImage: "plus") { workspace.newTab(in: session.id) }
            Divider()
            Button("Rename Session…", systemImage: "pencil") { workspace.renameSession(session) }
            Button("Copy Session Link", systemImage: "link") {
                guard let url = WorkspaceSessionLink.url(for: session.id) else { return }
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(url.absoluteString, forType: .string)
            }
            .disabled(workspace.currentRemoteHost != nil || WorkspaceSessionLink.url(for: session.id) == nil)
            Divider()
            Button("Move Session Up", systemImage: "arrow.up.square") { workspace.moveSession(session.id, by: -1) }
                .disabled(workspace.sessions.first?.id == session.id)
            Button("Move Session Down", systemImage: "arrow.down.square") { workspace.moveSession(session.id, by: 1) }
                .disabled(workspace.sessions.last?.id == session.id)
            Divider()
            Button("Close Session", systemImage: "rectangle.badge.minus") { workspace.closeSession(id: session.id) }
                .disabled(!workspace.canCloseSession)
        }
        .accessibilityAddTraits(highlighted ? .isSelected : [])
    }
}

private struct FlatPaneLayout: Layout {
    private struct Node {
        let tree: PaneTree
        let reachesTop: Bool
        var children: (Int, Int)?
        var minimum = CGSize.zero
    }

    private let nodes: [Node]
    private let topInset: CGFloat
    let panes: [TerminalPane]

    static func isDeep(_ tree: PaneTree) -> Bool {
        var pending = [(tree, 0)]
        while let (node, depth) = pending.popLast() {
            guard case let .split(_, first, second) = node else { continue }
            if depth == 7 { return true }
            pending.append((second, depth + 1))
            pending.append((first, depth + 1))
        }
        return false
    }

    init(_ tree: PaneTree, topInset: CGFloat) {
        self.topInset = topInset
        var nodes = [Node(tree: tree, reachesTop: true)]
        var pending = [0]
        var panes: [TerminalPane] = []
        while let index = pending.popLast() {
            let node = nodes[index]
            switch node.tree {
            case .empty:
                break
            case let .terminal(pane):
                nodes[index].minimum = CGSize(width: 135, height: 105 + (node.reachesTop ? topInset : 0))
                panes.append(pane)
            case let .split(horizontal, first, second):
                let child = nodes.count
                nodes[index].children = (child, child + 1)
                nodes.append(Node(tree: first, reachesTop: node.reachesTop))
                nodes.append(Node(tree: second, reachesTop: horizontal && node.reachesTop))
                pending.append(child + 1)
                pending.append(child)
            }
        }
        for index in nodes.indices.reversed() {
            guard let (first, second) = nodes[index].children,
                  case let .split(horizontal, _, _) = nodes[index].tree else { continue }
            let a = nodes[first].minimum, b = nodes[second].minimum
            nodes[index].minimum = horizontal
                ? CGSize(width: a.width + b.width + 1, height: max(a.height, b.height))
                : CGSize(width: max(a.width, b.width), height: a.height + b.height + 1)
        }
        self.nodes = nodes
        self.panes = panes
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        proposal.replacingUnspecifiedDimensions()
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var pending = [(0, bounds)]
        var paneIndex = 0
        while let (index, frame) = pending.popLast() {
            let node = nodes[index]
            switch node.tree {
            case .empty:
                break
            case .terminal:
                let inset = node.reachesTop ? min(frame.height, topInset) : 0
                subviews[paneIndex].place(at: CGPoint(x: frame.minX, y: frame.minY + inset), anchor: .topLeading,
                                          proposal: ProposedViewSize(width: frame.width, height: frame.height - inset))
                paneIndex += 1
            case let .split(horizontal, _, _):
                guard let (first, second) = node.children else { continue }
                let a = horizontal ? nodes[first].minimum.width : nodes[first].minimum.height
                let b = horizontal ? nodes[second].minimum.width : nodes[second].minimum.height
                let length = horizontal ? frame.width : frame.height
                let spacing = min(1, length / max(1, a + b))
                let available = max(0, length - spacing)
                let offset = available >= a + b
                    ? min(available - b, max(a, available / 2))
                    : available * a / max(1, a + b)
                let edge: CGRectEdge = horizontal ? .minXEdge : .minYEdge
                let parts = frame.divided(atDistance: offset, from: edge)
                pending.append((second, parts.remainder.divided(atDistance: spacing, from: edge).remainder))
                pending.append((first, parts.slice))
            }
        }
    }
}

private struct WorkspaceSidebarLayout: Layout {
    var width: CGFloat
    var trailing: Bool

    var animatableData: CGFloat {
        get { width }
        set { width = newValue }
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        proposal.replacingUnspecifiedDimensions()
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let width = max(0, width)
        let edge = trailing ? bounds.maxX - width : bounds.minX + width
        subviews[0].place(at: CGPoint(x: edge, y: bounds.minY), anchor: trailing ? .topLeading : .topTrailing,
                          proposal: ProposedViewSize(width: nil, height: bounds.height))
        subviews[1].place(at: CGPoint(x: edge, y: bounds.minY), anchor: trailing ? .topTrailing : .topLeading,
                          proposal: ProposedViewSize(width: max(0, bounds.width - width), height: bounds.height))
    }
}

private struct WorkspaceChrome: NSViewRepresentable {
    let style: SettingsInterfaceStyle
    let workspace: Workspace
    let windowTitle: String
    let trafficLightInset: CGPoint?

    func makeNSView(context: Context) -> WorkspaceChromeView {
        let view = WorkspaceChromeView()
        view.workspace = workspace
        view.windowTitle = windowTitle
        return view
    }

    func updateNSView(_ view: WorkspaceChromeView, context: Context) {
        view.style = style
        view.windowTitle = windowTitle
        view.trafficLightInset = trafficLightInset
    }
}

private struct WorkspaceToolbarHover: NSViewRepresentable {
    let placement: WorkspaceToolbarPlacement
    @Binding var hovering: Bool

    func makeNSView(context: Context) -> WorkspaceToolbarHoverView { WorkspaceToolbarHoverView() }

    func updateNSView(_ view: WorkspaceToolbarHoverView, context: Context) {
        view.placement = placement
        view.hovering = hovering
        view.onChange = { hovering = $0 }
    }
}

final class WorkspaceToolbarHoverView: NSView {
    var placement: WorkspaceToolbarPlacement = .above
    var onChange: ((Bool) -> Void)?
    private var tracking: NSTrackingArea?
    var hovering = false

    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let tracking { removeTrackingArea(tracking) }
        let area = NSTrackingArea(rect: .zero, options: [.inVisibleRect, .activeInKeyWindow, .mouseMoved, .mouseEnteredAndExited],
                                  owner: self)
        addTrackingArea(area)
        tracking = area
    }

    override func mouseEntered(with event: NSEvent) { updateHover(convert(event.locationInWindow, from: nil)) }
    override func mouseMoved(with event: NSEvent) { updateHover(convert(event.locationInWindow, from: nil)) }
    override func mouseExited(with event: NSEvent) { updateHover(nil) }

    func updateHover(_ point: CGPoint?) {
        let next = point.map { point in
            let distance = placement == .above ? bounds.maxY - point.y : point.y - bounds.minY
            return bounds.contains(point) && distance <= (hovering ? 44 : 8)
        } ?? false
        guard next != hovering else { return }
        hovering = next
        onChange?(next)
    }
}

struct WorkspaceGlassTint {
    let color: NSColor
    let opacity: Double

    static func chrome(_ scheme: ColorScheme) -> Self {
        if scheme == .dark {
            // Fit the tint over the measured header material, not over raw wallpaper.
            return Self(color: NSColor(srgbRed: 13.625 / 255, green: 17.813 / 255, blue: 24.094 / 255, alpha: 1),
                        opacity: 1 - 35.0 / 67)
        }
        return Self(color: .white, opacity: 1 - 43.0 / 51)
    }
}

final class WorkspaceChromeView: NSVisualEffectView {
    weak var workspace: Workspace?
    var trafficLightInset: CGPoint? {
        didSet { positionTrafficLights() }
    }
    var windowTitle: String? {
        didSet { updateWindowTitle() }
    }
    var style: SettingsInterfaceStyle = .classic {
        didSet { applyStyle() }
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        workspace?.window = window
        applyStyle()
        updateWindowTitle()
        positionTrafficLights()
    }

    override func layout() {
        super.layout()
        positionTrafficLights()
    }

    private func positionTrafficLights() {
        guard let window, let trafficLightInset, !window.styleMask.contains(.fullScreen),
              let content = window.contentView else { return }
        let buttons: [NSWindow.ButtonType] = [.closeButton, .miniaturizeButton, .zoomButton]
        for (index, type) in buttons.enumerated() {
            guard let button = window.standardWindowButton(type), let parent = button.superview else { continue }
            let x = content.bounds.minX + trafficLightInset.x + 23 * CGFloat(index)
            let y = content.isFlipped ? content.bounds.minY + trafficLightInset.y :
                content.bounds.maxY - trafficLightInset.y - button.frame.height
            let point = content.convert(NSPoint(x: x, y: y), to: parent)
            let origin = NSPoint(x: point.x, y: point.y - (content.isFlipped == parent.isFlipped ? 0 : button.frame.height))
            if button.frame.origin != origin { button.setFrameOrigin(origin) }
        }
    }

    private func updateWindowTitle() {
        guard let window, let windowTitle else { return }
        if window.title != windowTitle { window.title = windowTitle }
        if window.accessibilityTitle() != windowTitle { window.setAccessibilityTitle(windowTitle) }
        NSApp.changeWindowsItem(window, title: windowTitle, filename: false)
    }

    private func applyStyle() {
        blendingMode = .behindWindow
        material = style == .glass ? .headerView : .underWindowBackground
        state = .followsWindowActiveState
        isHidden = !style.isGlass
        window?.isMovableByWindowBackground = true
        window?.isOpaque = !style.isGlass
        window?.backgroundColor = style.isGlass ? .clear : .windowBackgroundColor
    }
}

private struct TerminalFindBar: View {
    @ObservedObject var workspace: Workspace
    @State private var query = ""
    @FocusState private var focused: Bool

    var body: some View {
        HStack {
            TextField("Find", text: $query)
                .focused($focused)
                .onChange(of: query) { _, value in workspace.find(value) }
                .onSubmit { workspace.perform("client.find.next") }
            Text(workspace.findCount).font(.caption)
            Button { workspace.perform("client.find.previous") } label: { Image(systemName: "chevron.up") }
                .accessibilityLabel("Find Previous")
            Button { workspace.perform("client.find.next") } label: { Image(systemName: "chevron.down") }
                .accessibilityLabel("Find Next")
            Button { workspace.dismissFind() } label: { Image(systemName: "xmark") }
                .accessibilityLabel("Close Find")
        }
        .padding(8)
        .frame(width: 350)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 9))
        .onAppear { focused = true }
        .onExitCommand { workspace.dismissFind() }
    }
}

struct ActionPalette: View {
    private enum Row: Identifiable {
        case action(ClientAction), destination(WorkspacePaletteDestination), forward(SSHPortForward)
        case host(Workspace.HostSwitchDestination)

        var id: String {
            switch self {
            case let .action(action): action.id
            case let .destination(destination): destination.id
            case let .forward(forward): "forward:\(forward.id)"
            case let .host(host): "host:\(host.id)"
            }
        }
    }
    static func classicDarkFill(scheme: ColorScheme, style: SettingsInterfaceStyle) -> Color? {
        guard scheme == .dark, !style.isGlass else { return nil }
        return Color(red: 30.0 / 255, green: 32.0 / 255, blue: 35.0 / 255)
    }

    @ObservedObject var workspace: Workspace
    @State private var query = ""
    @State private var destinations: [WorkspacePaletteDestination] = []
    @State private var index = 0
    @State private var inputAction: ClientAction?
    @State private var inputValue = ""
    @AppStorage(WorkspacePreference.recentTerminalPaths) private var showRecentTerminalPaths = true
    @State private var choosingForward = false
    @State private var forwardQuery = ""
    @State private var hostQuery = ""
    @State private var editingShortcut: ClientAction?
    @State private var choosingShortcut = false
    @State private var previousQuery = ""
    @State private var selectedBinding: String?
    @State private var recordingShortcut = false
    @State private var shortcutConflict = false
    @State private var paletteMonitor: Any?
    @FocusState private var searchFocused: Bool
    @Environment(\.colorScheme) private var scheme
    @AppStorage(WorkspacePreference.interfaceStyle) private var interfaceStyle = SettingsInterfaceStyle.classic
    @AppStorage(ShortcutPreferences.key) private var shortcutOverrides = Data()
    @AppStorage(WorkspacePreference.vimListMotions) private var vimListMotions = false

    private static let suggested = [
        "session.switch", "session.rename", "client.tab.rename", "client.host.add",
        "session.new", "client.tab.new", "client.window.new", "client.tab.close", "session.refresh"
    ]

    private var rows: [Row] {
        if workspace.choosingHost {
            let terms = hostQuery.split(whereSeparator: \.isWhitespace)
            return workspace.hostSwitchDestinations.filter { host in
                terms.allSatisfy { host.title.localizedCaseInsensitiveContains(String($0)) }
            }.map(Row.host)
        }
        if choosingForward { return Self.matchingForwards(workspace.portForwards, query: forwardQuery).map(Row.forward) }
        let terms = query.split(whereSeparator: \.isWhitespace)
        let matches = ActionCatalog.actions.filter { action in
            (action.id == "client.shortcuts.edit" ? !choosingShortcut : workspace.supports(action.id)) && action.matches(terms)
        }
        if !terms.isEmpty {
            let local = destinations.map { destination in
                guard destination.session == workspace.currentSession,
                      let tab = workspace.tabs.first(where: { $0.id == destination.tab }) else { return destination }
                return WorkspacePaletteDestination(session: destination.session, tab: destination.tab,
                                                   title: tab.title, sessionTitle: destination.sessionTitle)
            }
            let targets = choosingShortcut ? [] : local.filter { $0.matches(terms) }.map(Row.destination)
            return matches.map(Row.action) + targets
        }
        let suggested = Self.suggested.compactMap { id in matches.first { $0.id == id } }
        return (suggested + matches.filter { !Self.suggested.contains($0.id) }).map(Row.action)
    }

    static func matchingForwards(_ forwards: [SSHPortForward], query: String) -> [SSHPortForward] {
        let terms = query.split(whereSeparator: \.isWhitespace)
        return forwards.filter { forward in
            terms.allSatisfy { forward.pickerTitle.localizedCaseInsensitiveContains(String($0)) }
        }
    }

    var body: some View {
        Group {
            if let challenge = workspace.sshChallenge {
                SSHChallengeField(host: workspace.remoteHosts.hosts.first { $0.id == workspace.connectingHost },
                                  challenge: challenge, answer: workspace.answerSSHChallenge).id(challenge.id)
            } else if let inputAction, let input = PaletteInput.actions[inputAction.id] {
                VStack(alignment: .leading, spacing: 8) {
                    Text(inputAction.title).font(.headline)
                    if inputAction.id == "client.host.forward_port" {
                        Text("Type a port on \(workspace.forwardHostTitle), such as 8080")
                            .font(.caption).foregroundStyle(.secondary)
                    } else {
                        Text(input.prompt).font(.caption).foregroundStyle(.secondary)
                    }
                    TextField(inputAction.id == "client.host.forward_port"
                              ? "Port, host:port, or URL on \(workspace.forwardHostTitle)" : "Value", text: $inputValue)
                        .focused($searchFocused)
                        .onSubmit { submit(inputAction) }
                    if inputAction.id == "pane.insert_path", showRecentTerminalPaths {
                        ForEach(workspace.recentTerminalPaths, id: \.self) { path in
                            Button(path) { inputValue = path; submit(inputAction) }
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                    }
                    HStack {
                        Button("Back") { self.inputAction = nil; searchFocused = true }
                        Spacer()
                        Button("Apply") { submit(inputAction) }
                            .disabled(input.operation(inputValue, workspace, .standard) == nil)
                    }
                }
                .padding(12)
            } else if let editingShortcut {
                shortcutEditor(editingShortcut)
            } else {
                commandList
            }
        }
        .frame(width: 330)
        .background {
            if scheme == .light {
                RoundedRectangle(cornerRadius: 18)
                    .fill(Color(white: 0.975))
                    .shadow(color: .black.opacity(0.25), radius: 5, y: 3)
            } else if let fill = Self.classicDarkFill(scheme: scheme, style: interfaceStyle) {
                RoundedRectangle(cornerRadius: 18)
                    .fill(fill)
            } else {
                RoundedRectangle(cornerRadius: 18).fill(.regularMaterial)
                    .overlay {
                        RoundedRectangle(cornerRadius: 18).fill(Color(nsColor: TerminalColors.background).opacity(0.62))
                    }
            }
        }
        .overlay { RoundedRectangle(cornerRadius: 18).strokeBorder(.primary.opacity(0.16)).allowsHitTesting(false) }
        .shadow(radius: scheme == .dark ? 18 : 0, y: scheme == .dark ? 8 : 0)
        .defaultFocus($searchFocused, true)
        .onAppear {
            DispatchQueue.main.async {
                if workspace.palette { searchFocused = true }
            }
            workspace.loadPaletteDestinations { destinations = $0 }
            paletteMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
                guard let window = workspace.window, window === event.window else { return event }
                if event.keyCode == 53 {
                    if recordingShortcut { recordingShortcut = false }
                    else if editingShortcut != nil { closeShortcutEditor() }
                    else if choosingShortcut { choosingShortcut = false; query = previousQuery }
                    else if choosingForward { choosingForward = false; index = 0; searchFocused = true }
                    else if workspace.choosingHost { workspace.choosingHost = false; index = 0; searchFocused = true }
                    else if inputAction != nil { inputAction = nil; searchFocused = true }
                    else { workspace.palette = false }
                    return nil
                }
                guard workspace.sshChallenge == nil, inputAction == nil else { return event }
                let chord = ActionCatalog.chord(event)
                if let editingShortcut {
                    if !recordingShortcut, Self.isShortcutRemovalKey(event) {
                        removeShortcut(selectedBinding, for: editingShortcut)
                        return nil
                    }
                    return handleShortcutEditor(chord, action: editingShortcut) ? nil : event
                }
                if chord == "cmd+enter", rows.indices.contains(index),
                   case let .action(action) = rows[index], action.id != "client.shortcuts.edit" {
                    openShortcutEditor(action)
                    return nil
                }
                if let next = Self.moveSelection(from: index, chord: chord, count: rows.count, vim: vimListMotions) {
                    index = next
                    return nil
                }
                return event
            }
        }
        .onDisappear {
            if let paletteMonitor { NSEvent.removeMonitor(paletteMonitor) }
            paletteMonitor = nil
        }
        .accessibilityLabel("Command Palette")
    }

    private func shortcutEditor(_ action: ClientAction) -> some View {
        let bindings = currentBindings(for: action.id)
        return VStack(alignment: .leading, spacing: 8) {
            Text(action.title).font(.headline)
            if recordingShortcut { Text("Press a shortcut") }
            else if bindings.isEmpty { Text("No shortcut yet") }
            ForEach(bindings, id: \.preferenceID) { binding in
                let chord = ShortcutPreferences.chord(for: binding)
                Button { removeShortcut(binding.preferenceID, for: action) } label: {
                    Label(ActionCatalog.display(chord), systemImage: "minus.circle")
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(4)
                        .background(selectedBinding == binding.preferenceID ? Color.accentColor.opacity(0.3) : .clear)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Remove \(ActionCatalog.display(chord))")
                .accessibilityAddTraits(selectedBinding == binding.preferenceID ? .isSelected : [])
            }
            if shortcutConflict { Text("That shortcut is already assigned.").foregroundStyle(.secondary) }
            HStack {
                Button("Back", action: closeShortcutEditor)
                Spacer()
                Button("Reset to Default") {
                    ShortcutPreferences.reset(action.id)
                    selectedBinding = nil
                    recordingShortcut = false
                    shortcutConflict = false
                }
                Button("Record Shortcut") { recordingShortcut = true; shortcutConflict = false }
            }
        }
        .padding(12)
    }

    private func currentBindings(for action: String) -> [DefaultShortcut] {
        let values = ShortcutPreferences.overrides(from: shortcutOverrides)
        return ShortcutPreferences.editorBindings(for: action, overrides: values)
            .filter { !(values[$0.preferenceID] ?? $0.chord).isEmpty }
    }

    static func isShortcutRemovalKey(_ event: NSEvent) -> Bool {
        (event.keyCode == 51 || event.keyCode == 117) &&
            event.modifierFlags.intersection([.shift, .control, .option, .command]).isEmpty
    }

    private func removeShortcut(_ id: String?, for action: ClientAction) {
        guard let binding = currentBindings(for: action.id).first(where: { $0.preferenceID == id }),
              ShortcutPreferences.record("", for: binding) else { return }
        selectedBinding = nil
    }

    private func handleShortcutEditor(_ chord: String?, action: ClientAction) -> Bool {
        if recordingShortcut {
            guard let chord else { return true }
            let global = UserDefaults.standard.data(forKey: QuickTerminalShortcut.preferenceKey)
                .flatMap(QuickTerminalShortcut.decode)
            shortcutConflict = global?.chord == chord || !ShortcutPreferences.add(chord, for: action.id)
            if !shortcutConflict { recordingShortcut = false }
            return true
        }
        let bindings = currentBindings(for: action.id)
        switch chord {
        case "left": closeShortcutEditor()
        case "up", "down":
            let delta = chord == "up" ? -1 : 1
            selectedBinding = ActivityView.move(selectedBinding, by: delta, in: bindings.map(\.preferenceID))
        default: return false
        }
        return true
    }

    private func openShortcutEditor(_ action: ClientAction) {
        editingShortcut = action
        selectedBinding = currentBindings(for: action.id).first?.preferenceID
        shortcutConflict = false
    }

    private func closeShortcutEditor() {
        editingShortcut = nil
        recordingShortcut = false
        searchFocused = true
    }

    static func moveSelection(from index: Int, chord: String?, count: Int, vim: Bool = false) -> Int? {
        let last = max(0, count - 1)
        switch chord {
        case "ctrl+k" where vim: return max(0, index - 1)
        case "ctrl+j" where vim: return min(last, index + 1)
        case "up": return max(0, index - 1)
        case "down": return min(last, index + 1)
        case "pageup", "alt+up": return max(0, index - 15)
        case "pagedown", "alt+down": return min(last, index + 15)
        case "cmd+up": return 0
        case "cmd+down": return last
        default: return nil
        }
    }

    private var commandList: some View {
        let rows = rows
        let selectedID = rows.indices.contains(index) ? rows[index].id : nil
        return VStack(spacing: 0) {
            HStack {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField(workspace.choosingHost ? "Search hosts…" : "Search commands…",
                          text: workspace.choosingHost ? $hostQuery : choosingForward ? $forwardQuery : $query)
                    .textFieldStyle(.plain)
                    .focused($searchFocused)
                    .onSubmit { performSelection() }
            }
            .padding(.horizontal, 9)
            .frame(height: 32)
            .background(.primary.opacity(0.08), in: RoundedRectangle(cornerRadius: 11))
            .padding(4)
            .padding(.bottom, scheme == .light ? 5 : 0)
            ScrollViewReader { scroll in
                ScrollView {
                    if rows.isEmpty {
                        Text("No Results").foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity).padding(22)
                    } else {
                        LazyVStack(spacing: 0) {
                            ForEach(rows, id: \.id) { row in
                                let selected = row.id == selectedID
                                Button { activate(row) } label: {
                                    HStack(spacing: 8) {
                                        switch row {
                                        case let .action(action):
                                            Text(action.title)
                                            Spacer()
                                            let binding = ShortcutPreferences.editableBinding(for: action.id)
                                            let chord = ShortcutPreferences.overrides(from: shortcutOverrides)[binding.preferenceID] ?? binding.chord
                                            if !chord.isEmpty {
                                                Text(ActionCatalog.display(chord)).foregroundStyle(.secondary)
                                            }
                                        case let .destination(destination):
                                            if let tab = workspace.tabs.first(where: { $0.id == destination.tab }),
                                               let pane = tab.panes.first(where: { $0.id == tab.focus }) ?? tab.panes.first {
                                                WorkspaceView.ProgramIcon(pane: pane, badge: true)
                                            } else {
                                                Image(systemName: destination.tab == nil ? "macwindow" : "terminal")
                                            }
                                            Text(destination.title)
                                            Spacer()
                                            if destination.tab != nil {
                                                Text(destination.sessionTitle).foregroundStyle(.secondary)
                                            }
                                        case let .forward(forward):
                                            Text(forward.pickerTitle)
                                            Spacer()
                                        case let .host(host):
                                            Label(host.title, systemImage: host.host?.displayIcon.symbol ?? "desktopcomputer")
                                            Spacer()
                                        }
                                    }
                                    .padding(.horizontal, 10).frame(height: 28)
                                    .foregroundStyle(selected ? .white : .primary)
                                    .background(selected ? Color.accentColor : .clear, in: RoundedRectangle(cornerRadius: 11))
                                    .contentShape(Rectangle())
                                }
                                .id(row.id)
                                .buttonStyle(.plain)
                                .accessibilityAddTraits(selected ? .isSelected : [])
                            }
                        }
                        .padding(.horizontal, 4)
                    }
                }
                .frame(maxHeight: 420)
                .onChange(of: selectedID) { _, id in
                    if let id { scroll.scrollTo(id, anchor: .center) }
                }
            }
            if !choosingForward && !workspace.choosingHost {
                HStack {
                    Spacer()
                    Text("Change Keybinding ⌘↩     Action ↩")
                }
                .font(.caption2).foregroundStyle(.secondary)
                .padding(.horizontal, 12).frame(height: scheme == .light ? 35 : 29)
                .background(.primary.opacity(0.025))
            }
        }
        .onChange(of: query) { _, _ in index = 0 }
        .onChange(of: forwardQuery) { _, _ in index = 0 }
        .onChange(of: hostQuery) { _, _ in index = 0 }
        .onChange(of: workspace.choosingHost) { _, choosing in
            if choosing { hostQuery = ""; index = 0; searchFocused = true }
        }
    }

    private func performSelection() {
        if rows.indices.contains(index) { activate(rows[index]) }
    }

    private func activate(_ row: Row) {
        guard case let .action(action) = row else {
            if case let .destination(destination) = row { workspace.openPaletteDestination(destination) }
            if case let .forward(forward) = row {
                workspace.perform("client.host.close_port_forward", value: String(forward.localPort))
            }
            if case let .host(host) = row { workspace.perform("client.host.switch", value: host.id) }
            return
        }
        if action.id == "client.shortcuts.edit" {
            previousQuery = query
            choosingShortcut = true
            query = ""
            searchFocused = true
        } else if choosingShortcut {
            openShortcutEditor(action)
        } else if action.id == "client.host.close_port_forward" {
            forwardQuery = ""
            index = 0
            choosingForward = true
            searchFocused = true
        } else if PaletteInput.actions[action.id] != nil {
            inputValue = ""
            inputAction = action
            searchFocused = true
        } else {
            workspace.perform(action.id)
        }
    }

    private func submit(_ action: ClientAction) {
        workspace.perform(action.id, value: inputValue)
    }
}

private struct SSHChallengeField: View {
    let host: SSHRemoteHost?
    let challenge: SSHChallenge
    let answer: (String?) -> Void
    @State private var value = ""
    @State private var submitted = false
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text([host?.title, challenge.prompt].compactMap { $0 }.joined(separator: "   ")).font(.headline)
            Group {
                if challenge.echo { TextField("Answer", text: $value) }
                else { SecureField("Answer", text: $value) }
            }
            .focused($focused)
            .onSubmit(submit)
            HStack {
                Button("Cancel") { answer(nil) }
                Spacer()
                Button("Continue", action: submit)
            }
        }
        .disabled(submitted)
        .padding(12)
        .onAppear { focused = true }
    }

    private func submit() {
        guard !submitted else { return }
        submitted = true
        answer(value)
        value = ""
    }
}
