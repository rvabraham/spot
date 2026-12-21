import AppKit
import SwiftUI

final class TerminalPane: ObservableObject, Identifiable {
    let id: String
    @Published var revision = 0
    @Published var failure: String?
    @Published var label: String
    @Published private(set) var automaticTitle = "zsh ~"
    @Published private(set) var programName = "zsh"
    var title: String { label.isEmpty ? automaticTitle : label }
    private let home: String?
    private let resolvedHome: String?
    private let child: ControlConnection.Object?
    private var foreground: ControlConnection.Object?
    private var reportedTitle: ControlConnection.Object?
    private(set) var surface: TerminalSurface?
    private var stream: TerminalStream?
    private var grid: [String: Int]?

    init(_ id: String, stream: TerminalStream, label: String = "", process: ControlConnection.Object? = nil, local: Bool = false,
         reportedTitle: ControlConnection.Object? = nil) {
        self.id = id
        self.stream = stream
        self.label = label
        home = process?["home"] as? String
        resolvedHome = local ? home.flatMap {
            guard let path = realpath($0, nil) else { return nil }
            defer { free(path) }
            return String(cString: path)
        } : nil
        child = process?["child"] as? ControlConnection.Object
        foreground = process?["foreground"] as? ControlConnection.Object ?? child
        self.reportedTitle = reportedTitle
        refreshTitle()
        surface = TerminalSurface(nonce: stream.nonce) { [weak self] in self?.revision &+= 1 }
        DispatchQueue.global(qos: .userInitiated).async { [weak self, stream] in
            do {
                while true {
                    let bytes = try stream.receive()
                    DispatchQueue.main.async { [weak self] in
                        guard let self, self.failure == nil else { return }
                        do { try self.surface?.append(bytes) }
                        catch {
                            self.failure = error.localizedDescription
                            stream.shutdown()
                        }
                    }
                }
            } catch {
                DispatchQueue.main.async { [weak self] in
                    guard let self, self.failure == nil, self.surface?.childExited != true else { return }
                    self.failure = error.localizedDescription
                }
            }
        }
    }

    func updateTitle(_ payload: ControlConnection.Object) {
        reportedTitle = payload
        refreshTitle()
    }

    func updateForeground(_ payload: ControlConnection.Object) {
        let next = payload["foreground"] as? ControlConnection.Object ?? child
        if reportedTitle?["owner"] == nil, foreground?["pid"] as? Int != next?["pid"] as? Int {
            reportedTitle = nil
        }
        foreground = next
        refreshTitle()
    }

    func refreshTitle() {
        if let owner = reportedTitle?["owner"] as? ControlConnection.Object,
           let ownerPID = owner["pid"] as? Int, let foregroundPID = foreground?["pid"] as? Int,
           ownerPID != foregroundPID || owner["name"] as? String != foreground?["name"] as? String {
            reportedTitle = nil
        }
        let identity = Self.identity(foreground: foreground, child: child, homes: [home, resolvedHome], report: reportedTitle)
        if programName != identity.program { programName = identity.program }
        if automaticTitle != identity.title { automaticTitle = identity.title }
    }

    static func identity(foreground: ControlConnection.Object?, child: ControlConnection.Object?, homes: [String?],
                         report: ControlConnection.Object?, preferGenerated: Bool? = nil) -> (title: String, program: String) {
        let name = foreground?["name"] as? String ?? "zsh"
        let cwd = (foreground?["cwd"] ?? child?["cwd"]) as? String ?? "~"
        let directory: String
        if let base = homes.compactMap({ $0 }).first(where: { cwd == $0 || cwd.hasPrefix($0 + "/") }) {
            directory = "~" + cwd.dropFirst(base.count)
        } else {
            directory = cwd
        }
        let owner = report?["owner"] as? ControlConnection.Object ?? foreground
        let isShellTitle = (owner?["pid"] as? Int).map { $0 == child?["pid"] as? Int } ?? false
        let title = isShellTitle && (preferGenerated ?? prefersGeneratedTitles) ? "" : report?["title"] as? String ?? ""
        return (title.isEmpty ? "\(name == "vim" ? "Vim" : name) \(directory)" : title, name)
    }

    static var prefersGeneratedTitles: Bool {
        UserDefaults.standard.object(forKey: WorkspacePreference.prefersGeneratedTitles) as? Bool ?? true
    }

    deinit { stream?.shutdown() }

    func resized(_ newGrid: [String: Int]) -> Bool {
        guard grid != newGrid else { return false }
        grid = newGrid
        return true
    }

    var preferredSplit: SplitDirection {
        let width = (grid?["columns"] ?? 80) * (grid?["cell_width_px"] ?? 8)
        let height = (grid?["rows"] ?? 24) * (grid?["cell_height_px"] ?? 16)
        return width >= height ? .right : .down
    }
}

enum SplitDirection: String {
    case left, right, up, down

    var horizontal: Bool { self == .left || self == .right }
    var before: Bool { self == .left || self == .up }
}

indirect enum PaneTree {
    case empty
    case terminal(TerminalPane)
    case split(Bool, PaneTree, PaneTree)

    var panes: [TerminalPane] {
        switch self {
        case .empty: return []
        case let .terminal(pane): return [pane]
        case let .split(_, a, b): return a.panes + b.panes
        }
    }

    func positions(in rect: CGRect = CGRect(x: 0, y: 0, width: 1, height: 1)) -> [String: CGRect] {
        switch self {
        case .empty: return [:]
        case let .terminal(pane):
            return [pane.id: rect]
        case let .split(horizontal, a, b):
            let halves = rect.divided(atDistance: (horizontal ? rect.width : rect.height) / 2,
                                      from: horizontal ? .minXEdge : .minYEdge)
            return a.positions(in: halves.slice).merging(b.positions(in: halves.remainder)) { first, _ in first }
        }
    }

    func inserting(_ newPane: TerminalPane, at id: String, direction: SplitDirection) -> Self {
        switch self {
        case let .terminal(pane) where pane.id == id:
            let new = Self.terminal(newPane)
            return direction.before ? .split(direction.horizontal, new, self) : .split(direction.horizontal, self, new)
        case .empty, .terminal:
            return self
        case let .split(horizontal, a, b):
            return .split(horizontal, a.inserting(newPane, at: id, direction: direction),
                          b.inserting(newPane, at: id, direction: direction))
        }
    }

    func removing(_ id: String) -> Self? {
        switch self {
        case .empty: return nil
        case let .terminal(pane): return pane.id == id ? nil : self
        case let .split(horizontal, a, b):
            let left = a.removing(id), right = b.removing(id)
            if let left, let right { return .split(horizontal, left, right) }
            return left ?? right
        }
    }
}

struct FloatingPaneLayer: Identifiable {
    let id: String
    var bounds: CGRect
    var tree: PaneTree
    var minimized = false
}

struct WorkspaceTab: Identifiable {
    let id: String
    var tree: PaneTree
    var focus: String
    var label = ""
    var floating: [FloatingPaneLayer] = []

    var title: String {
        if !label.isEmpty { return label }
        return (panes.first { $0.id == focus } ?? panes.first)?.automaticTitle ?? "zsh ~"
    }
    var panes: [TerminalPane] { tree.panes + floating.flatMap { $0.tree.panes } }
    var visiblePanes: [TerminalPane] { tree.panes + floating.filter { !$0.minimized }.flatMap { $0.tree.panes } }

    func floatingIndex(containing id: String) -> Int? {
        floating.firstIndex { $0.tree.panes.contains { $0.id == id } }
    }

    mutating func removePane(_ id: String) {
        if let layer = floatingIndex(containing: id) {
            if let remaining = floating[layer].tree.removing(id) {
                floating[layer].tree = remaining
            } else {
                floating.remove(at: layer)
            }
        } else {
            tree = tree.removing(id) ?? .empty
        }
    }
}

struct WorkspaceSession: Identifiable {
    let id: String
    let label: String

    var title: String { label.isEmpty ? "Untitled Session" : label }
}

struct WorkspaceSidebarTab: Identifiable {
    let id: String
    let title: String
    let program: String?
}

struct WorkspacePaletteDestination: Identifiable {
    let session: String
    let tab: String?
    let title: String
    let sessionTitle: String

    var id: String { tab ?? session }

    func matches(_ terms: [Substring]) -> Bool {
        let name = "\(title) \(sessionTitle)"
        return terms.allSatisfy { name.localizedCaseInsensitiveContains(String($0)) }
    }
}

struct TabHoverPane: Identifiable {
    let id: String
    let title: String
    let directory: String?
    let child: String?
    let activity: [TerminalActivity]

    func hoverDirectory(tabTitle: String) -> String? {
        directory == "~" && tabTitle.hasSuffix(" ~") ? nil : directory
    }

    func hasHoverDetails(tabTitle: String, multiplePanes: Bool) -> Bool {
        multiplePanes || title != tabTitle || hoverDirectory(tabTitle: tabTitle) != nil || child != nil || !activity.isEmpty
    }
}

enum WorkspaceSessionLink {
    static func url(for sessionID: String) -> URL? {
        guard sessionID.hasPrefix("session:"), UUID(uuidString: String(sessionID.dropFirst("session:".count))) != nil else { return nil }
        return URL(string: "spot://session/\(sessionID)")
    }

    static func sessionID(from url: URL) -> String? {
        guard let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.scheme == "spot", parts.host == "session", parts.user == nil, parts.password == nil,
              parts.port == nil, parts.query == nil, parts.fragment == nil else { return nil }
        let id = String(parts.path.dropFirst())
        return Self.url(for: id) == nil ? nil : id
    }
}

struct WorkspaceRename {
    enum Target {
        case session(String), tab(String), pane(String)

        var title: String {
            switch self {
            case .session: "Rename Session"
            case .tab: "Rename Tab"
            case .pane: "Rename Pane"
            }
        }
    }

    let target: Target
    var label: String
    var inline = false
    var currentTitle: String? = nil

    var sessionResultTitle: String? {
        guard case .session = target else { return nil }
        let name = label.trimmingCharacters(in: .whitespacesAndNewlines)
        return name.isEmpty ? nil : "Rename to \(name)"
    }

    var titleResult: String {
        let name = label.trimmingCharacters(in: .whitespacesAndNewlines)
        return name.isEmpty ? "Restore Default Title" : "Rename to \(name)"
    }

    var isSession: Bool {
        if case .session = target { return true }
        return false
    }

    func editsTab(_ id: String) -> Bool {
        guard case .tab(let targetID) = target else { return false }
        return targetID == id
    }
}

final class Workspace: ObservableObject {
    private static let collapsedSessionsKey = "Workspace.collapsedSessions"
    static func remoteRetryDelay(after failures: Int) -> TimeInterval {
        let delays: [TimeInterval] = [1, 2, 4, 8, 16]
        return failures < delays.count ? delays[failures] : 30
    }

    @Published private(set) var tabs: [WorkspaceTab] = []
    @Published private(set) var selection: String?
    private struct TabVisit: Equatable {
        let session: String
        let tab: String
    }
    private var tabBack: [TabVisit] = []
    private var tabForward: [TabVisit] = []
    @Published private(set) var mutedTabs = Set<String>()
    @Published private var unreadTabSessions: [String: String] = [:]
    var unreadTabs: Set<String> { Set(unreadTabSessions.keys) }

    func hasUnreadTabs(in session: String) -> Bool {
        unreadTabSessions.values.contains(session)
    }
    @Published var failure: String?
    @Published var sidebar = false
    @Published private(set) var sidebarFolded = false
    static let sidebarWidth: CGFloat = 232
    @Published var tabFilter = ""
    @Published private(set) var tabFilterFocus: UInt = 0
    @Published private(set) var toolbarRevealed = false
    @Published private(set) var revealedPaneHeader: String?
    @Published private(set) var collapsedSessions = Set<String>()
    private let sidebarPreferences: UserDefaults
    @Published private(set) var showFind = false
    @Published private(set) var findCount = ""
    private weak var findPane: TerminalPane?
    @Published var palette = false {
        didSet { if !palette && choosingHost { choosingHost = false } }
    }
    @Published var fontSize: CGFloat = 12
    @Published var zoom = false
    @Published private(set) var sessions: [WorkspaceSession] = []
    @Published private var backgroundTabs: [String: [WorkspaceSidebarTab]] = [:]
    @Published private(set) var currentSession: String?
    private(set) var connectedServerVersion: String?
    var emptySessionTitle: String? {
        guard tabs.isEmpty, let currentSession else { return nil }
        return sessions.first { $0.id == currentSession }?.title
    }
    var windowTitle: String {
        let sessionTitle = sessions.first { $0.id == currentSession }?.title
        if let tab, let sessionTitle { return "\(tab.title) - \(sessionTitle)" }
        return tab?.title ?? sessionTitle ?? "Spot"
    }
    @Published var sessionPicker = false
    @Published var sessionPickerPage: SessionPickerPage = .sessions
    @Published var sessionPickerDraft = ""
    @Published var activityVisible = false
    @Published var activityGrouping = ActivityGrouping.session
    @Published var activityPane: String?
    @Published private(set) var activity: [TerminalActivity] = []
    @Published private(set) var blockedTabClose: TerminalActivity?
    @Published var rename: WorkspaceRename?
    @Published var remoteHostEditor: RemoteHosts.Draft?
    @Published var choosingHost = false
    @Published var remoteSignIn: RemoteSignIn?
    @Published private(set) var sshChallenge: SSHChallenge?
    @Published private(set) var sshChallengeNotice = false
    @Published private(set) var currentRemoteHost: UUID? {
        didSet {
            if oldValue != currentRemoteHost {
                tabBack.removeAll()
                tabForward.removeAll()
                unreadTabSessions.removeAll()
            }
        }
    }
    @Published private(set) var portForwards: [SSHPortForward] = []
    @Published private(set) var connectingHost: UUID?
    @Published private(set) var reconnectingHost: SSHRemoteHost?
    @Published private(set) var reconnectFailures = 0
    @Published private(set) var reconnectError: String?
    @Published private(set) var localServerStatus: LocalServerStatus?
    @Published private(set) var serverStopped = false
    @Published private(set) var serverStartupFailure: String?
    @Published private(set) var serverUpdateFailure: String?
    let remoteHosts: RemoteHosts
    var openSettings: ((SettingsDestination) -> Void)?
    var openOnboarding: (() -> Void)?
    var openPairing: (() -> Void)?
    var openServerChannel: (() -> Void)?
    var openNewWindow: (() -> Void)?
    var toggleQuickTerminal: (() -> Void)?
    var appUpdates: AppUpdates?
    var deliverTerminalNotification: ((String, TerminalNotice) -> Void)?
    var removeTerminalNotifications: ((String) -> Void)?
    var deliverActivityEffects: ((ActivityNotificationEvent) -> Void)?
    @Published var terminalNotice: TerminalNotice?

    struct TerminalNotice: Identifiable {
        let id = UUID()
        let title: String
        let body: String
        let open: () -> Void
        var actionTitle: String? = nil
        var isError = false
    }
    weak var window: NSWindow?
    private var starting = false
    private weak var sharedServerWorkspace: Workspace?
    private var sharedSession: String?
    private var sharedRemoteHost: UUID?
    private var creatingLocalSession = false
    private(set) var startupRemoteHost: UUID?
    @Published private(set) var modifying = false
    private var tabRefreshTask: DispatchWorkItem?
    private var sidebarRefreshTask: DispatchWorkItem?
    private var titlePreferencesObserver: NSObjectProtocol?
    private var prefersGeneratedTitles = TerminalPane.prefersGeneratedTitles
    private var dirtySidebarSessions = Set<String>()
    private var toolbarRevealTask: DispatchWorkItem?
    private var paneHeaderRevealTask: DispatchWorkItem?
    private let worker = DispatchQueue(label: "spot.control", qos: .userInitiated)
    private let runtime: Runtime
    private let sshKnownHosts: URL?
    private var remoteConnection: UUID?
    private var remoteRetry: UUID?
    private var retryRemoteNow: (() -> Void)?
    private var sshReply: ((String?) -> Void)?

    var tab: WorkspaceTab? { tabs.first { $0.id == selection } }
    var activePane: TerminalPane? { tab.flatMap { tab in tab.visiblePanes.first { $0.id == tab.focus } } }

    var sidebarTabs: [WorkspaceTab] {
        if let currentSession, collapsedSessions.contains(currentSession) { return [] }
        return tabFilter.isEmpty ? tabs : tabs.filter { $0.title.localizedCaseInsensitiveContains(tabFilter) }
    }

    func inactiveSidebarTabs(in session: String) -> [WorkspaceSidebarTab] {
        guard session != currentSession, !collapsedSessions.contains(session) else { return [] }
        return (backgroundTabs[session] ?? []).filter { tabFilter.isEmpty || $0.title.localizedCaseInsensitiveContains(tabFilter) }
    }

    func selectSidebarTab(_ tab: WorkspaceSidebarTab, in session: String) {
        if session == currentSession { select(tab.id) }
        else { switchSession(session, selecting: tab.id) }
    }

    func toggleSidebar(preferences: UserDefaults = .standard) {
        let placement = preferences.string(forKey: WorkspacePreference.toolbarPlacement)
            .flatMap(WorkspaceToolbarPlacement.init(rawValue:)) ?? .above
        guard placement.vertical else { sidebar.toggle(); return }
        setSidebarFolded(!sidebarFolded, placement: placement, preferences: preferences)
    }

    private func setSidebarFolded(_ folded: Bool, placement: WorkspaceToolbarPlacement, preferences: UserDefaults) {
        guard sidebarFolded != folded else { return }
        sidebarFolded = folded
        guard preferences.object(forKey: WorkspacePreference.preserveSidebarWindowWidth) as? Bool == false,
              let window, !window.styleMask.contains(.fullScreen) else { return }
        var frame = window.frame
        let adjustment = folded ? -Self.sidebarWidth : Self.sidebarWidth
        let minimum = window.minSize.width
        let maximum = max(minimum, window.screen?.visibleFrame.width ?? frame.width + Self.sidebarWidth)
        frame.size.width = min(maximum, max(minimum, frame.width + adjustment))
        if placement == .left { frame.origin.x = window.frame.maxX - frame.width }
        if let visible = window.screen?.visibleFrame {
            frame.origin.x = min(max(visible.minX, frame.minX), max(visible.minX, visible.maxX - frame.width))
        }
        window.setFrame(frame, display: true)
    }

    func focusTabFilter(preferences: UserDefaults = .standard) {
        let placement = preferences.string(forKey: WorkspacePreference.toolbarPlacement)
            .flatMap(WorkspaceToolbarPlacement.init(rawValue:)) ?? .above
        if placement.vertical { setSidebarFolded(false, placement: placement, preferences: preferences) }
        sidebar = true
        tabFilterFocus &+= 1
    }

    func setSessionCollapsed(_ collapsed: Bool, id: String? = nil) {
        guard let id = id ?? currentSession else { return }
        if collapsed { collapsedSessions.insert(id) }
        else { collapsedSessions.remove(id) }
        saveCollapsedSessions()
    }

    func collapseOtherSessions() {
        guard let currentSession else { return }
        collapsedSessions.formUnion(sessions.lazy.map(\.id).filter { $0 != currentSession })
        collapsedSessions.remove(currentSession)
        saveCollapsedSessions()
    }

    private func saveCollapsedSessions() {
        sidebarPreferences.set(collapsedSessions.sorted(), forKey: Self.collapsedSessionsKey)
    }

    func openFind() {
        guard let activePane, activePane.surface != nil else { return }
        if findPane !== activePane { dismissFind() }
        findPane = activePane
        showFind = true
    }

    func find(_ text: String) {
        guard let surface = findPane?.surface else { return }
        surface.find(text)
        updateFindCount(surface)
    }

    func stepFind(forward: Bool) -> Bool {
        guard let surface = findPane?.surface, surface.stepFind(forward: forward) else { return false }
        updateFindCount(surface)
        return true
    }

    func dismissFind() {
        findPane?.surface?.dismissFind()
        findPane = nil
        showFind = false
        findCount = ""
    }

    private func updateFindCount(_ surface: TerminalSurface) {
        let result = surface.findResult
        findCount = result.total == 0 ? "No Matches" : "\(result.position) of \(result.total)"
    }
    var showsFullReconnect: Bool { reconnectingHost != nil && reconnectFailures >= 6 }

    init(bundle: Bundle = .main, remoteHosts: RemoteHosts = RemoteHosts(), sshKnownHosts: URL? = nil, serverRoot: URL? = nil,
         sidebarPreferences: UserDefaults = .standard) {
        self.remoteHosts = remoteHosts
        self.sshKnownHosts = sshKnownHosts
        self.sidebarPreferences = sidebarPreferences
        collapsedSessions = Set(sidebarPreferences.stringArray(forKey: Self.collapsedSessionsKey) ?? [])
        runtime = Runtime(bundle: bundle, serverRoot: serverRoot)
        NotificationCenter.default.addObserver(forName: NSApplication.willTerminateNotification, object: nil,
                                               queue: nil) { [weak self] _ in
            self?.shutdown()
        }
        titlePreferencesObserver = NotificationCenter.default.addObserver(
            forName: UserDefaults.didChangeNotification, object: UserDefaults.standard, queue: .main
        ) { [weak self] _ in
            guard let self, self.prefersGeneratedTitles != TerminalPane.prefersGeneratedTitles else { return }
            self.prefersGeneratedTitles = TerminalPane.prefersGeneratedTitles
            self.tabs.flatMap(\.panes).forEach { $0.refreshTitle() }
            self.objectWillChange.send()
            self.scheduleSidebarRefresh(Set(self.backgroundTabs.keys))
        }
    }

    deinit {
        if let titlePreferencesObserver { NotificationCenter.default.removeObserver(titlePreferencesObserver) }
    }

    func shutdown() {
        sshReply?(nil)
        worker.sync { runtime.close() }
    }

    func start(sharingLocalServerWith primary: Workspace? = nil, creatingLocalSession: Bool = false) {
        guard !starting else { return }
        starting = true
        sharedServerWorkspace = primary
        self.creatingLocalSession = creatingLocalSession
        sharedSession = creatingLocalSession ? nil : primary?.currentSession
        sharedRemoteHost = creatingLocalSession ? nil : primary?.currentRemoteHost
        startSelectedServer(retry: false)
    }

    func start(on host: SSHRemoteHost) {
        guard !starting else { return }
        starting = true
        startupRemoteHost = host.id
        connectHost(host)
    }

    func retryServerStartup() {
        guard serverStartupFailure != nil, !modifying else { return }
        startSelectedServer(retry: true)
    }

    private func startSelectedServer(retry: Bool) {
        let primary = sharedServerWorkspace
        let session = sharedSession
        let creatingLocalSession = creatingLocalSession
        let host = sharedRemoteHost.flatMap { id in remoteHosts.hosts.first(where: { $0.id == id }) }
        let connectionID = UUID()
        let onDisconnect: () -> Void = { [weak self] in
            DispatchQueue.main.async {
                guard let self, let host, self.remoteConnection == connectionID else { return }
                self.portForwards = []
                self.reconnectFailures = 0
                self.reconnectError = nil
                self.reconnectingHost = host
                self.scheduleRemoteRetry(host, password: nil)
            }
        }
        performServerStartup(remoteHost: host?.id, remoteConnection: host == nil ? nil : connectionID) { runtime, onEvent in
            if let primary {
                let source = primary.worker.sync { primary.runtime.windowSource() }
                return try runtime.startAdditionalWindow(from: source, sessionID: session, remote: host != nil,
                                                         creatingLocalSession: creatingLocalSession,
                                                         onDisconnect: onDisconnect, onEvent: onEvent)
            }
            return try runtime.newSession(retrySelected: retry, onEvent: onEvent)
        }
    }

    var canStopLocalServer: Bool {
        localServerStatus != nil && runtime.serverRoot != nil && currentRemoteHost == nil && !modifying
    }

    func setClientLabel(_ label: String, completion: @escaping (Result<Void, Error>) -> Void) {
        worker.async { [runtime] in
            let result = Result { try runtime.setClientLabel(label) }
            DispatchQueue.main.async { completion(result) }
        }
    }

    func stopLocalServer() {
        guard canStopLocalServer else { return }
        modifying = true
        update(taking: { $0.close() }) { [weak self] _ in
            guard let self else { return }
            self.dismissFind()
            self.tabs = []
            self.selection = nil
            self.currentSession = nil
            self.connectedServerVersion = nil
            self.activity = []
            self.unreadTabSessions.removeAll()
            self.sessions = []
            self.backgroundTabs = [:]
            self.localServerStatus = nil
            self.serverStopped = true
        }
    }

    func startStoppedServer() {
        guard serverStopped, !modifying else { return }
        serverStopped = false
        startSelectedServer(retry: true)
    }

    private func performServerStartup(
        remoteHost: UUID? = nil, remoteConnection: UUID? = nil,
        _ operation: @escaping (Runtime, @escaping (ControlConnection.Object) -> Void) throws -> Runtime.OpenedSession
    ) {
        modifying = true
        serverStopped = false
        serverStartupFailure = nil
        update(taking: { runtime in
            let onEvent: (ControlConnection.Object) -> Void = { [weak self] event in
                DispatchQueue.main.async { self?.receiveEvent(event) }
            }
            return try operation(runtime, onEvent)
        }, onFailure: { [weak self] error in
            self?.serverStartupFailure = error.localizedDescription
            self?.refreshLocalServerStatus()
        }, finish: { [weak self] opened in
            self?.currentRemoteHost = remoteHost
            self?.remoteConnection = remoteConnection
            self?.show(opened, recordingVisit: false)
            self?.refreshLocalServerStatus()
        })
    }

    func newSession() {
        newSession(label: nil)
    }

    func newSession(label: String?) {
        guard currentSession != nil, !modifying else { return }
        modifying = true
        update(taking: { try $0.newSession(label: label) }, finish: { [weak self] in self?.show($0) })
    }

    var canCloseSession: Bool { currentSession != nil && !modifying && reconnectingHost == nil }

    func closeSession() {
        guard canCloseSession, let id = currentSession else { return }
        closeSession(id: id)
    }

    func closeSession(id: String) {
        guard canCloseSession else { return }
        let args = WorkspacePreference.undoCloseArguments(.standard)
        modifying = true
        update(taking: { runtime in
            _ = try runtime.request("session.destroy", args, sessionID: id)
        }, finish: { [weak self] _ in
            guard let self else { return }
            self.unreadTabSessions = self.unreadTabSessions.filter { $0.value != id }
            guard self.currentSession == id else {
                self.refreshSessions()
                return
            }
            self.dismissFind()
            self.mutedTabs.subtract(self.tabs.map(\.id))
            self.activity.removeAll { $0.session == id }
            self.tabs = []
            self.selection = nil
            self.currentSession = nil
            self.modifying = true
            self.update(taking: { try $0.openAfterClosingSession() },
                        finish: { [weak self] in self?.show($0) })
        })
    }

    func undoClose() {
        guard canCloseSession else { return }
        let panes = Dictionary(uniqueKeysWithValues: tabs.flatMap(\.panes).map { ($0.id, $0) })
        modifying = true
        update(taking: { try $0.undoClose(reusing: panes) }, finish: { [weak self] opened in
            guard let self else { return }
            if let opened {
                self.show(opened)
            } else {
                self.showTransientNotice(TerminalNotice(title: "End of undo history", body: "", open: { [weak self] in
                    self?.terminalNotice = nil
                }))
            }
        })
    }

    func pairingJoinContext() -> PairingJoinContext? {
        worker.sync { [runtime] in
            runtime.server.map {
                PairingJoinContext(helper: PairingInvitation.helper(in: runtime.bundle), state: $0.pairingState)
            }
        }
    }

    func connectHost(_ host: SSHRemoteHost, password: String? = nil) {
        connectHost(host, password: password, background: false)
    }

    struct HostSwitchDestination: Identifiable {
        let host: SSHRemoteHost?
        var id: String { host?.id.uuidString ?? "local" }
        var title: String { host?.title ?? "Local" }
    }

    var hostSwitchDestinations: [HostSwitchDestination] {
        var destinations = currentRemoteHost == nil ? [] : [HostSwitchDestination(host: nil)]
        destinations += remoteHosts.hosts.filter {
            $0.id != currentRemoteHost && (!$0.isPaired || remoteHosts.nativePairingJoinEnabled)
        }.map { HostSwitchDestination(host: $0) }
        return destinations
    }

    private func connectHost(_ host: SSHRemoteHost, password: String?, background: Bool) {
        guard !modifying, currentSession != nil || startupRemoteHost == host.id else { return }
        let currentSession = self.currentSession
        if host.isPaired && !remoteHosts.nativePairingJoinEnabled {
            reconnectingHost = nil
            remoteSignIn = nil
            terminalNotice = TerminalNotice(title: "Couldn’t connect to \(host.title)",
                body: "Couldn’t reach \(host.title). Check your network connection and the host’s address, and make sure Spot is running on the host, then retry.",
                open: { [weak self] in self?.connectHost(host) }, actionTitle: "Try Again", isError: true)
            return
        }
        let resuming = reconnectingHost?.id == host.id
        guard currentRemoteHost != host.id || resuming else { return }
        remoteRetry = nil
        retryRemoteNow = nil
        let connectionID = UUID()
        modifying = true
        connectingHost = host.id
        remoteSignIn = nil
        let preferences = UserDefaults.standard
        let agent = preferences.string(forKey: SSHAgentChoice.preferenceKey).flatMap(SSHAgentChoice.init(rawValue:)) ?? .system
        let agentSocket = preferences.string(forKey: SSHAgentChoice.socketPreferenceKey) ?? ""
        worker.async { [weak self, runtime, sshKnownHosts] in
            let result = Result {
                let transport: RemoteTransport
                if host.isPaired {
                    guard let state = runtime.server?.pairingState else {
                        throw SpotError.message("Start Spot Server to connect a paired device.")
                    }
                    transport = .proxied(try ProxiedRemoteTransport(
                        helper: PairingInvitation.helper(in: runtime.bundle), state: state, endpoint: host.address))
                } else if host.address.isFileURL {
                    transport = .unix(host.address.path)
                } else if host.isWeb {
                    transport = .proxied(try ProxiedRemoteTransport(
                        helper: PairingInvitation.helper(in: runtime.bundle), webEndpoint: host.address))
                } else {
                    let endpoint = try SSHEndpoint(host.address)
                    transport = .ssh(try SSHRemoteTransport(endpoint: endpoint, knownHosts: sshKnownHosts, password: password,
                                                           agentSocket: agent.socket(agentSocket)) { [weak self] challenge, reply in
                        DispatchQueue.main.async {
                            guard let self else { reply(nil); return }
                            self.sshChallenge = challenge
                            self.sshReply = reply
                            if background && !self.palette {
                                self.sshChallengeNotice = true
                            } else {
                                self.palette = true
                            }
                        }
                    })
                }
                return try runtime.openRemote(transport, attaching: resuming ? currentSession : nil, reconnecting: resuming,
                                              onDisconnect: { [weak self] in
                    DispatchQueue.main.async {
                        guard let self, self.remoteConnection == connectionID,
                              self.currentRemoteHost == host.id else { return }
                        self.portForwards = []
                        self.reconnectFailures = 0
                        self.reconnectError = nil
                        self.reconnectingHost = host
                        self.scheduleRemoteRetry(host, password: password)
                    }
                }) { [weak self] event in
                    DispatchQueue.main.async { self?.receiveEvent(event) }
                }
            }
            DispatchQueue.main.async {
                guard let self else { return }
                self.clearSSHChallenge()
                self.modifying = false
                self.connectingHost = nil
                switch result {
                case let .success(opened):
                    self.remoteHosts.recordFailure(nil, for: host)
                    self.remoteConnection = connectionID
                    self.reconnectingHost = nil
                    self.reconnectFailures = 0
                    self.reconnectError = nil
                    let sameHost = self.currentRemoteHost == host.id
                    self.currentRemoteHost = host.id
                    self.portForwards = []
                    self.show(opened, recordingVisit: sameHost)
                case .failure(SSHRemoteError.passwordRequired): self.remoteSignIn = .password(host, wrong: false)
                case .failure(SSHRemoteError.wrongPassword): self.remoteSignIn = .password(host, wrong: true)
                case .failure(SSHRemoteError.challengeCancelled): break
                case .failure(SSHRemoteError.challengeRejected):
                    self.connectHost(host, password: password, background: background)
                case let .failure(error as POSIXError) where resuming && host.address.isFileURL &&
                    (error.code == .ENOENT || error.code == .ECONNREFUSED):
                    self.reconnectFailures += 1
                    self.reconnectError = error.localizedDescription
                    self.scheduleRemoteRetry(host, password: nil)
                case let .failure(error as SSHRemoteError) where resuming && error.isConnectionFailure:
                    self.reconnectFailures += 1
                    self.reconnectError = error.localizedDescription
                    self.scheduleRemoteRetry(host, password: password)
                case let .failure(error) where resuming && (host.isPaired || host.isWeb):
                    self.reconnectFailures += 1
                    self.reconnectError = error.localizedDescription
                    self.scheduleRemoteRetry(host, password: nil)
                case let .failure(error):
                    self.remoteHosts.recordFailure(error.localizedDescription, for: host)
                    self.remoteSignIn = .failed(host, error.localizedDescription)
                }
            }
        }
    }

    func answerSSHChallenge(_ value: String?) {
        sshReply?(value)
        sshReply = nil
        if value == nil { clearSSHChallenge() }
    }

    func showSSHChallenge() {
        guard sshChallenge != nil else { return }
        sshChallengeNotice = false
        palette = true
    }

    func dismissSSHChallengeNotice() {
        sshChallengeNotice = false
    }

    private func clearSSHChallenge() {
        if sshChallenge != nil { palette = false }
        sshChallenge = nil
        sshChallengeNotice = false
        sshReply = nil
    }

    private func scheduleRemoteRetry(_ host: SSHRemoteHost, password: String?) {
        let attempt = UUID()
        remoteRetry = attempt
        retryRemoteNow = { [weak self] in self?.connectHost(host, password: password, background: true) }
        DispatchQueue.main.asyncAfter(deadline: .now() + Self.remoteRetryDelay(after: reconnectFailures)) { [weak self] in
            self?.runScheduledRemoteRetry(attempt)
        }
    }

    private func runScheduledRemoteRetry(_ attempt: UUID) {
        guard remoteRetry == attempt, reconnectingHost != nil else { return }
        if modifying {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { [weak self] in
                self?.runScheduledRemoteRetry(attempt)
            }
        } else {
            retryRemoteNow?()
        }
    }

    func retryRemoteConnection() {
        guard let attempt = remoteRetry else { return }
        runScheduledRemoteRetry(attempt)
    }

    func showRemoteHostFailure(_ host: SSHRemoteHost) {
        remoteSignIn = nil
        remoteHosts.selectedFailure = remoteHosts.failures[host.id]
        openSettings?(.remoteHosts)
    }

    func returnToLocalSession() {
        guard startupRemoteHost == nil, currentRemoteHost != nil, !modifying else { return }
        modifying = true
        update(taking: { try $0.openLocal() }, finish: { [weak self] opened in
            self?.currentRemoteHost = nil
            self?.portForwards = []
            self?.remoteConnection = nil
            self?.reconnectingHost = nil
            self?.remoteRetry = nil
            self?.retryRemoteNow = nil
            self?.reconnectFailures = 0
            self?.reconnectError = nil
            self?.show(opened, recordingVisit: false)
        })
    }

    var canForwardPort: Bool {
        remoteHosts.hosts.contains { $0.id == currentRemoteHost && $0.address.scheme == "ssh" } &&
            reconnectingHost == nil && !modifying
    }

    var forwardHostTitle: String {
        remoteHosts.hosts.first { $0.id == currentRemoteHost }?.title ?? "the remote host"
    }

    private var recentTerminalPathsKey: String {
        "Workspace.recentTerminalPaths.\(currentRemoteHost?.uuidString ?? "local")"
    }

    var recentTerminalPaths: [String] {
        UserDefaults.standard.stringArray(forKey: recentTerminalPathsKey) ?? []
    }

    func recordTerminalPath(_ path: String) {
        let paths = [path] + recentTerminalPaths.filter { $0 != path }
        UserDefaults.standard.set(Array(paths.prefix(8)), forKey: recentTerminalPathsKey)
    }

    func forwardPort(_ target: SSHForwardTarget) {
        forwardPort(target, open: nil)
    }

    func openRemoteLink(_ link: String, open: @escaping (URL) -> Void = { NSWorkspace.shared.open($0) }) {
        guard let target = SSHForwardTarget.remoteWebLink(link) else { return }
        forwardPort(target, open: open)
    }

    private func forwardPort(_ target: SSHForwardTarget, open: ((URL) -> Void)?) {
        guard canForwardPort else { return }
        if let existing = portForwards.first(where: { $0.target.host == target.host && $0.target.port == target.port }),
           let url = target.localURL(port: existing.localPort) {
            showPortForward(SSHPortForward(localPort: existing.localPort, localURL: url, target: target))
            open?(url)
            return
        }
        modifying = true
        let connectionID = remoteConnection
        update(taking: { try $0.forwardPort(target) }, finish: { [weak self] forward in
            guard let self, self.remoteConnection == connectionID, self.reconnectingHost == nil else { return }
            self.portForwards.append(forward)
            self.showPortForward(forward)
            open?(forward.localURL)
        })
    }

    func closePortForward(_ forward: SSHPortForward) {
        guard canForwardPort, portForwards.contains(where: { $0.id == forward.id }) else { return }
        modifying = true
        update(taking: { try $0.closePortForward(forward) }, finish: { [weak self] _ in
            self?.portForwards.removeAll { $0.id == forward.id }
            self?.terminalNotice = nil
        })
    }

    private func showPortForward(_ forward: SSHPortForward) {
        terminalNotice = TerminalNotice(title: "Forwarding localhost:\(forward.localPort)",
                                        body: "\(forwardHostTitle):\(forward.target.port) opens on this Mac.",
                                        open: {
                                            let pasteboard = NSPasteboard.general
                                            pasteboard.clearContents()
                                            pasteboard.setString(forward.localURL.absoluteString, forType: .string)
                                        }, actionTitle: "Copy Link")
    }

    func refreshSessions() {
        worker.async { [weak self, runtime] in
            do {
                let sessions = try runtime.listSessions()
                DispatchQueue.main.async {
                    guard let self else { return }
                    self.sessions = sessions
                    let ids = Set(sessions.map(\.id))
                    self.backgroundTabs = self.backgroundTabs.filter { ids.contains($0.key) }
                    self.scheduleSidebarRefresh(ids.subtracting([self.currentSession].compactMap { $0 }))
                }
            } catch {
                DispatchQueue.main.async { self?.failure = error.localizedDescription }
            }
        }
    }

    private func scheduleSidebarRefresh(_ ids: Set<String>) {
        guard !ids.isEmpty else { return }
        dirtySidebarSessions.formUnion(ids)
        guard sidebarRefreshTask == nil else { return }
        let task = DispatchWorkItem { [weak self] in
            guard let self else { return }
            self.sidebarRefreshTask = nil
            let requested = self.dirtySidebarSessions.intersection(self.sessions.map(\.id))
            self.dirtySidebarSessions.removeAll()
            let runtime = self.runtime
            self.worker.async { [weak self] in
                let rows = requested.compactMap { id in
                    (try? runtime.readSidebarTabs(id)).map { (id, $0) }
                }
                DispatchQueue.main.async {
                    guard let self else { return }
                    let available = Set(self.sessions.map(\.id))
                    for (id, tabs) in rows where available.contains(id) { self.backgroundTabs[id] = tabs }
                }
            }
        }
        sidebarRefreshTask = task
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.12, execute: task)
    }

    func refreshWorkspace() {
        refreshSessions()
        scheduleTabRefresh()
    }

    private func scheduleTabRefresh() {
        guard currentSession != nil else { return }
        tabRefreshTask?.cancel()
        let task = DispatchWorkItem { [weak self] in self?.refreshTabs() }
        tabRefreshTask = task
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.12, execute: task)
    }

    private func refreshTabs() {
        if modifying {
            scheduleTabRefresh()
            return
        }
        guard let session = currentSession else { return }
        let panes = Dictionary(uniqueKeysWithValues: tabs.flatMap(\.panes).map { ($0.id, $0) })
        worker.async { [weak self, runtime] in
            guard runtime.session == session, let result = try? runtime.readTabs(session, reusing: panes) else { return }
            DispatchQueue.main.async {
                guard let self, self.currentSession == session else { return }
                guard !self.modifying else { self.scheduleTabRefresh(); return }
                self.tabs = result.tabs
                if !result.tabs.contains(where: { $0.id == self.selection }) {
                    self.selection = result.active ?? result.tabs.first?.id
                    self.zoom = false
                }
            }
        }
    }

    func loadPaletteDestinations(_ completion: @escaping ([WorkspacePaletteDestination]) -> Void) {
        worker.async { [runtime] in
            let destinations = (try? runtime.paletteDestinations()) ?? []
            DispatchQueue.main.async { completion(destinations) }
        }
    }

    func openPaletteDestination(_ destination: WorkspacePaletteDestination) {
        palette = false
        if destination.session == currentSession {
            if let tab = destination.tab { select(tab) }
        } else {
            switchSession(destination.session, selecting: destination.tab)
        }
    }

    func refreshLocalServerStatus() {
        worker.async { [weak self, runtime] in
            let status = runtime.readLocalServerStatus()
            DispatchQueue.main.async { self?.localServerStatus = status }
        }
    }

    func requestPairing(_ command: DevicePairingCommand, completion: @escaping (Result<DevicePairingReply, Error>) -> Void) {
        worker.async { [runtime] in
            let result = Result { try runtime.requestPairing(command) }
            DispatchQueue.main.async { completion(result) }
        }
    }

    func useBundledServer() {
        guard !modifying, currentRemoteHost == nil else { return }
        serverUpdateFailure = nil
        performServerStartup { try $0.useBundledServer(onEvent: $1) }
    }

    func updateServerChannel(_ channel: ServerHelperCatalog.Channel, source: ServerHelperSource? = nil) {
        guard !modifying, currentRemoteHost == nil, let versions = runtime.versions else { return }
        modifying = true
        serverUpdateFailure = nil
        Task { @MainActor [weak self, runtime] in
            do {
                let source = try source ?? ServerHelperSource(bundle: runtime.bundle)
                let staged = try await source.download(channel, to: versions)
                self?.performServerStartup { try $0.switchServer(to: staged, onEvent: $1) }
            } catch {
                self?.modifying = false
                self?.serverUpdateFailure = error.localizedDescription
            }
        }
    }

    func showSessionPicker(page: SessionPickerPage = .sessions) {
        if !sessionPicker { sessionPickerDraft = "" }
        sessionPickerPage = page
        activityVisible = false
        sessionPicker = true
        refreshSessions()
    }

    var sessionPickerQuery: String {
        sessionPickerDraft.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func createSessionFromPicker() {
        let query = sessionPickerQuery
        newSession(label: query.isEmpty ? nil : query)
    }

    func openActivity(_ item: TerminalActivity) {
        guard !modifying else { return }
        if item.session == currentSession {
            focusActivity(item)
        } else {
            modifying = true
            update(taking: { try $0.attach(item.session) }, finish: { [weak self] opened in
                self?.show(opened)
                self?.focusActivity(item, recordingVisit: false)
            })
        }
    }

    private func focusActivity(_ item: TerminalActivity, recordingVisit: Bool = true) {
        guard let tab = tabs.first(where: { $0.visiblePanes.contains { $0.id == item.block } }) else { return }
        select(tab.id, recordingVisit: recordingVisit)
        zoom = false
        focus(item.block)
        activityVisible = false
        sessionPicker = false
    }

    func revealToolbar() {
        toolbarRevealTask?.cancel()
        toolbarRevealed = true
        let hide = DispatchWorkItem { [weak self] in self?.toolbarRevealed = false }
        toolbarRevealTask = hide
        DispatchQueue.main.asyncAfter(deadline: .now() + 2, execute: hide)
    }

    func revealPaneHeader() {
        paneHeaderRevealTask?.cancel()
        revealedPaneHeader = activePane?.id
        let hide = DispatchWorkItem { [weak self] in self?.revealedPaneHeader = nil }
        paneHeaderRevealTask = hide
        DispatchQueue.main.asyncAfter(deadline: .now() + 2, execute: hide)
    }

    func switchSession(_ id: String) {
        switchSession(id, selecting: nil)
    }

    private func switchSession(_ id: String, selecting tab: String?) {
        guard !modifying else { return }
        guard id != currentSession else { sessionPicker = false; return }
        modifying = true
        update(taking: { try $0.attach(id) }, finish: { [weak self] in
            guard let self else { return }
            self.show($0)
            if let tab {
                self.select(tab, recordingVisit: false)
                self.window?.makeKeyAndOrderFront(nil)
            }
        })
    }

    func cycleSession(_ delta: Int) {
        guard sessions.count > 1, let index = sessions.firstIndex(where: { $0.id == currentSession }) else { return }
        switchSession(sessions[(index + delta + sessions.count) % sessions.count].id)
    }

    func moveSession(_ id: String, by delta: Int) {
        guard delta == -1 || delta == 1, let index = sessions.firstIndex(where: { $0.id == id }) else { return }
        moveSession(id, to: index + delta)
    }

    func moveSession(_ id: String, to index: Int) {
        guard currentSession != nil, !modifying, sessions.indices.contains(index),
              let source = sessions.firstIndex(where: { $0.id == id }), source != index else { return }
        var order = sessions
        let moving = order.remove(at: source)
        order.insert(moving, at: index)
        let before = index + 1 < order.count ? order[index + 1].id : nil
        modifying = true
        update(taking: { runtime in
            var arguments: [String: Any] = [:]
            if let before { arguments["before_session_id"] = before }
            _ = try runtime.request("session.move", arguments, sessionID: id)
        }, finish: { [weak self] _ in self?.refreshSessions() })
    }

    func renameSession(_ session: WorkspaceSession) {
        sessionPicker = false
        rename = .init(target: .session(session.id), label: session.label)
    }

    func beginTabRename(_ tab: WorkspaceTab, inline: Bool) {
        rename = .init(target: .tab(tab.id), label: inline ? tab.label : "", inline: inline, currentTitle: tab.title)
    }

    func beginPaneRename(_ pane: TerminalPane) {
        rename = .init(target: .pane(pane.id), label: "", currentTitle: pane.title)
    }

    func submitRename(restoringDefault: Bool = false) {
        guard let rename, !modifying else { return }
        modifying = true
        self.rename = nil
        let label = restoringDefault ? "" : rename.label.trimmingCharacters(in: .whitespacesAndNewlines)
        update(taking: { runtime in
            switch rename.target {
            case let .session(id):
                _ = try runtime.request("session.set_label", ["label": label], sessionID: id)
            case let .tab(id):
                _ = try runtime.request("session.set_window_label", ["window_id": id, "label": label])
            case let .pane(id):
                _ = try runtime.request("session.set_block_label", ["block_id": id, "label": label])
            }
        }, finish: { [weak self] _ in
            guard let self else { return }
            switch rename.target {
            case .session: self.refreshSessions()
            case let .tab(id):
                if let index = self.tabs.firstIndex(where: { $0.id == id }) {
                    self.tabs[index].label = label
                }
            case let .pane(id):
                self.tabs.lazy.flatMap(\.panes).first { $0.id == id }?.label = label
            }
        })
    }

    private func show(_ opened: Runtime.OpenedSession, recordingVisit: Bool = true) {
        if recordingVisit, opened.id != currentSession { recordTabVisit() }
        dismissFind()
        tabs = opened.tabs
        selection = opened.active ?? tabs.first?.id
        if let selection { unreadTabSessions.removeValue(forKey: selection) }
        zoom = false
        currentSession = opened.id
        connectedServerVersion = opened.serverVersion
        sessionPicker = false
        activityPane = nil
        for record in opened.activity where !activity.contains(where: { $0.id == record.id }) {
            activity.append(record)
        }
        refreshSessions()
    }

    private func showTransientNotice(_ notice: TerminalNotice) {
        terminalNotice = notice
        DispatchQueue.main.asyncAfter(deadline: .now() + 5) { [weak self] in
            if self?.terminalNotice?.id == notice.id { self?.terminalNotice = nil }
        }
    }

    private func receiveEvent(_ envelope: ControlConnection.Object) {
        if ["session_created", "session_destroyed", "session_moved"].contains(envelope["type"] as? String ?? "") {
            refreshSessions()
            return
        }
        guard envelope["type"] as? String == "session_event",
              let session = envelope["payload"] as? ControlConnection.Object,
              let sessionID = session["session_id"] as? String,
              let event = session["event"] as? ControlConnection.Object,
              let data = event["payload"] as? ControlConnection.Object else { return }
        switch event["type"] as? String {
        case "session_label_changed":
            refreshSessions()
        case "session_view_changed", "window_created", "window_label_changed", "window_closed":
            if sessionID == currentSession { scheduleTabRefresh() }
            else { scheduleSidebarRefresh([sessionID]) }
        default:
            break
        }
        if event["type"] as? String == "window_closed", let tab = data["window_id"] as? String {
            tabBack.removeAll { $0.session == sessionID && $0.tab == tab }
            tabForward.removeAll { $0.session == sessionID && $0.tab == tab }
            unreadTabSessions.removeValue(forKey: tab)
            removeTerminalNotifications?(tab)
            return
        }
        guard let block = data["block_id"] as? String else { return }
        if event["type"] as? String == "block_closed" {
            activity.removeAll { $0.session == sessionID && $0.block == block }
            return
        }
        guard event["type"] as? String == "block_event",
              let payload = data["payload"] as? ControlConnection.Object else { return }
        switch data["name"] as? String {
        case let name? where name == "title_changed" || name == "process_changed":
            if sessionID != currentSession {
                scheduleSidebarRefresh([sessionID])
                return
            }
            guard currentSession == sessionID,
                  let pane = tabs.lazy.flatMap(\.panes).first(where: { $0.id == block }) else { return }
            let previousTitle = pane.automaticTitle
            if name == "title_changed" { pane.updateTitle(payload) }
            else { pane.updateForeground(payload) }
            if pane.automaticTitle != previousTitle { objectWillChange.send() }
        case "bell":
            guard currentSession == sessionID,
                  let tab = tabs.first(where: { $0.panes.contains { $0.id == block } }),
                  !mutedTabs.contains(tab.id),
                  tab.id != selection || tab.focus != block,
                  let item = TerminalActivity(["id": "bell", "state": "bell", "title": tab.title],
                                              session: sessionID, block: block) else { return }
            activity.removeAll { $0.id == item.id }
            activity.append(item)
            markTabUnread(tab.id)
        case "desktop_notification":
            guard currentSession == sessionID,
                  let tab = tabs.first(where: { $0.panes.contains { $0.id == block } }),
                  let title = payload["title"] as? String else { return }
            let body = payload["body"] as? String ?? ""
            let notice = makeTerminalNotice(title, body.isEmpty ? tab.title : body, session: sessionID, tab: tab)
            showTransientNotice(notice)
            if UserDefaults.standard.object(forKey: NotificationPreference.terminalAlerts) as? Bool ?? true {
                deliverTerminalNotification?(tab.id, notice)
            }
        case "program_status_changed":
            let source = currentSession == sessionID ? tabs.first { $0.panes.contains { $0.id == block } } : nil
            guard let record = payload["record"] as? ControlConnection.Object,
                  let item = TerminalActivity(record, session: sessionID, block: block,
                                              paneLabel: source?.panes.first { $0.id == block }?.label) else { return }
            let changed = activity.first { $0.id == item.id }?.state != item.state
            activity.removeAll { $0.id == item.id }
            activity.append(item)
            guard changed, let tab = source,
                  !mutedTabs.contains(tab.id),
                  let notification = ActivityNotificationEvent(rawValue: item.state),
                  notification.isEnabled() else { return }
            if notification == .done, notification.allows(.tabs), tab.id != selection {
                markTabUnread(tab.id)
            }
            if notification != .working || notification.allows(.badge) || notification.allows(.sound) {
                deliverActivityEffects?(notification)
            }
            if notification.allows(.alerts),
               UserDefaults.standard.object(forKey: NotificationPreference.activityAlerts) as? Bool ?? true {
                let notice = makeTerminalNotice(item.title, item.message ?? notification.rawValue.capitalized,
                                                session: sessionID, tab: tab)
                deliverTerminalNotification?(tab.id, notice)
            }
        case "program_status_removed":
            let ids = payload["ids"] as? [String] ?? []
            activity.removeAll { $0.session == sessionID && $0.block == block && ids.contains($0.recordID) }
        default: break
        }
    }

    private func makeTerminalNotice(_ title: String, _ body: String, session: String, tab: WorkspaceTab) -> TerminalNotice {
        let host = currentRemoteHost
        return TerminalNotice(title: title, body: body) { [weak self] in
            guard let self, self.currentRemoteHost == host else { return }
            self.terminalNotice = nil
            if self.currentSession == session {
                self.select(tab.id)
                self.window?.makeKeyAndOrderFront(nil)
            } else {
                self.switchSession(session, selecting: tab.id)
            }
        }
    }

    func newTab() {
        guard currentSession != nil, !modifying else { return }
        let source = activePane?.id
        modifying = true
        update(taking: { runtime in
            let layout = runtime.shellLayout(inheritingFrom: source)
            return try runtime.openWindow(runtime.request("session.new_window", ["layout": layout]))
        }, finish: { [weak self] opened in self?.add(opened) })
    }

    func newTab(in id: String) {
        sessionPicker = false
        if id == currentSession {
            newTab()
            return
        }
        guard currentSession != nil, !modifying else { return }
        modifying = true
        update(taking: { runtime in
            _ = try runtime.request("session.new_window", ["layout": runtime.shellLayout()], sessionID: id)
            return try runtime.attach(id)
        }, finish: { [weak self] opened in self?.show(opened) })
    }

    func split(_ direction: SplitDirection) {
        guard let tab, !modifying else { return }
        modifying = true
        let anchor = tab.focus
        update(taking: { runtime in
            let result = try runtime.request("session.new_split", [
                "anchor_id": anchor,
                "direction": direction.horizontal ? "horizontal" : "vertical",
                "side": direction.before ? "before" : "after", "focus": true,
                "layout": runtime.shellLayout(inheritingFrom: anchor)
            ])
            return try runtime.openPane(result)
        }, finish: { [weak self] pane in
            guard let self, let index = self.tabs.firstIndex(where: { $0.id == tab.id }) else { return }
            if self.selection == tab.id { self.dismissFind() }
            if let layer = self.tabs[index].floatingIndex(containing: anchor) {
                let tree = self.tabs[index].floating[layer].tree
                self.tabs[index].floating[layer].tree = tree.inserting(pane, at: anchor, direction: direction)
            } else {
                self.tabs[index].tree = self.tabs[index].tree.inserting(pane, at: anchor, direction: direction)
            }
            self.tabs[index].focus = pane.id
        })
    }

    func canNavigateTab(forward: Bool) -> Bool {
        !modifying && currentVisit != nil && navigationTarget(forward: forward) != nil
    }

    private var currentVisit: TabVisit? {
        guard let session = currentSession, let selection else { return nil }
        return TabVisit(session: session, tab: selection)
    }

    private func navigationTarget(forward: Bool) -> TabVisit? {
        (forward ? tabForward : tabBack).last { visit in
            guard visit != currentVisit else { return false }
            if visit.session == currentSession { return tabs.contains { $0.id == visit.tab } }
            return sessions.contains { $0.id == visit.session }
        }
    }

    func navigateTab(forward: Bool) {
        guard !modifying, let current = currentVisit,
              let target = navigationTarget(forward: forward) else { return }
        var history = forward ? tabForward : tabBack
        guard let index = history.lastIndex(of: target) else { return }
        history.removeSubrange(index...)
        let navigate: () -> Void = { [weak self] in
            guard let self else { return }
            if forward {
                self.tabForward = history
                self.tabBack.append(current)
            } else {
                self.tabBack = history
                self.tabForward.append(current)
            }
            self.select(target.tab, recordingVisit: false)
        }
        if target.session == current.session {
            navigate()
        } else {
            modifying = true
            update(taking: { try $0.attach(target.session) }, finish: { [weak self] opened in
                self?.show(opened, recordingVisit: false)
                navigate()
            })
        }
    }

    private func recordTabVisit() {
        guard let currentVisit else { return }
        tabBack.append(currentVisit)
        tabForward.removeAll()
    }

    func select(_ id: String, recordingVisit: Bool = true) {
        guard tabs.contains(where: { $0.id == id }) else { return }
        unreadTabSessions.removeValue(forKey: id)
        guard selection != id else { return }
        if recordingVisit { recordTabVisit() }
        dismissFind()
        selection = id
        zoom = false
        send("session.focus_window", ["window_id": id])
    }

    func toggleTabMute(_ id: String, muted: Bool? = nil) {
        guard tabs.contains(where: { $0.id == id }) else { return }
        if muted ?? !mutedTabs.contains(id) { mutedTabs.insert(id) }
        else { mutedTabs.remove(id) }
    }

    func markTabUnread(_ id: String, unread: Bool = true) {
        guard let currentSession, tabs.contains(where: { $0.id == id }) else { return }
        unreadTabSessions[id] = unread ? currentSession : nil
    }

    func focus(_ id: String) {
        guard let index = tabs.firstIndex(where: { $0.id == selection }), tabs[index].focus != id else { return }
        dismissFind()
        tabs[index].focus = id
        if let layer = tabs[index].floatingIndex(containing: id) {
            let raised = tabs[index].floating.remove(at: layer)
            tabs[index].floating.append(raised)
        }
        send("session.focus_block", ["block_id": id])
    }

    func cycleTab(_ delta: Int, acrossSessions: Bool) {
        guard !modifying, let index = tabs.firstIndex(where: { $0.id == selection }) else { return }
        let target = index + delta
        if acrossSessions, !tabs.indices.contains(target), sessions.count > 1,
           let current = sessions.firstIndex(where: { $0.id == currentSession }) {
            let adjacent = sessions[(current + delta + sessions.count) % sessions.count].id
            modifying = true
            update(taking: { try $0.attach(adjacent) }, finish: { [weak self] opened in
                guard let self else { return }
                self.show(opened)
                if let edge = delta < 0 ? opened.tabs.last : opened.tabs.first { self.select(edge.id, recordingVisit: false) }
            })
        } else {
            select(tabs[(target + tabs.count) % tabs.count].id)
        }
    }

    func cyclePane(_ delta: Int) {
        guard let tab else { return }
        let panes = tab.visiblePanes
        guard let index = panes.firstIndex(where: { $0.id == tab.focus }) else { return }
        focus(panes[(index + delta + panes.count) % panes.count].id)
    }

    func focus(_ direction: SplitDirection, wrap: Bool = false) {
        if let nearest = neighbor(in: direction, wrap: wrap) { focus(nearest) }
    }

    func neighbor(in direction: SplitDirection, wrap: Bool = false) -> String? {
        guard let tab else { return nil }
        let tree = tab.floatingIndex(containing: tab.focus).map { tab.floating[$0].tree } ?? tab.tree
        let positions = tree.positions()
        guard let base = positions[tab.focus] else { return nil }
        let offsets = tree.panes.compactMap { pane -> (id: String, primary: CGFloat, secondary: CGFloat)? in
            guard pane.id != tab.focus, let rect = positions[pane.id] else { return nil }
            let dx = rect.midX - base.midX, dy = rect.midY - base.midY
            let primary = direction.horizontal ? dx : dy
            let secondary = direction.horizontal ? dy : dx
            return (pane.id, direction.before ? -primary : primary, abs(secondary))
        }
        if let target = offsets.filter({ $0.primary > 0 }).min(by: {
            $0.primary + 2 * $0.secondary < $1.primary + 2 * $1.secondary
        }) { return target.id }
        return wrap ? offsets.filter({ $0.primary < 0 }).min(by: {
            $0.primary == $1.primary ? $0.secondary < $1.secondary : $0.primary < $1.primary
        })?.id : nil
    }

    func movePane(_ direction: SplitDirection) {
        guard let tab, let pane = activePane, let anchor = neighbor(in: direction), !modifying else { return }
        modifying = true
        update(taking: { runtime in
            _ = try runtime.request("session.move_block", [
                "block_id": pane.id, "anchor_block_id": anchor,
                "direction": direction.horizontal ? "horizontal" : "vertical",
                "side": direction.before ? "before" : "after"
            ])
        }, finish: { [weak self] _ in
            guard let self, let index = self.tabs.firstIndex(where: { $0.id == tab.id }) else { return }
            if let layer = self.tabs[index].floatingIndex(containing: pane.id),
               let tree = self.tabs[index].floating[layer].tree.removing(pane.id) {
                self.tabs[index].floating[layer].tree = tree.inserting(pane, at: anchor, direction: direction)
            } else if let tree = self.tabs[index].tree.removing(pane.id) {
                self.tabs[index].tree = tree.inserting(pane, at: anchor, direction: direction)
            }
        })
    }

    private static let floatingPaneBounds = [0.2, 0.18, 0.6, 0.64]

    func newFloatingPane() {
        guard let session = currentSession, let tab, !modifying else { return }
        let source = activePane?.id
        let panes = Dictionary(uniqueKeysWithValues: tabs.flatMap(\.panes).map { ($0.id, $0) })
        modifying = true
        update(taking: { runtime in
            _ = try runtime.request("session.new_layer", [
                "window_id": tab.id, "bounds": Self.floatingPaneBounds,
                "layout": runtime.shellLayout(inheritingFrom: source), "focus": true
            ])
            return try runtime.readTabs(session, reusing: panes).tabs
        }, finish: { [weak self] tabs in
            guard let self, self.currentSession == session else { return }
            self.tabs = tabs
            if self.selection == tab.id {
                self.dismissFind()
                self.zoom = false
            }
        })
    }

    func floatPane(_ pane: TerminalPane) {
        guard let tab, tab.tree.panes.contains(where: { $0.id == pane.id }), !modifying else { return }
        modifying = true
        let bounds = Self.floatingPaneBounds
        update(taking: { runtime in
            let result = try runtime.request("session.float_block", ["block_id": pane.id, "bounds": bounds])
            guard let id = result["layer_id"] as? String else { throw SpotError.message("Missing floating layer ID") }
            return id
        }, finish: { [weak self] id in
            guard let self, let index = self.tabs.firstIndex(where: { $0.id == tab.id }) else { return }
            self.tabs[index].removePane(pane.id)
            self.tabs[index].floating.append(.init(id: id, bounds: CGRect(x: bounds[0], y: bounds[1],
                                                                        width: bounds[2], height: bounds[3]),
                                                   tree: .terminal(pane)))
            self.focus(pane.id)
            self.zoom = false
        })
    }

    func setFloatingLayers(_ ids: [String], minimized: Bool, focus: Bool = false) {
        guard let session = currentSession, !ids.isEmpty, !modifying else { return }
        let panes = Dictionary(uniqueKeysWithValues: tabs.flatMap(\.panes).map { ($0.id, $0) })
        modifying = true
        update(taking: { runtime in
            for id in ids {
                _ = try runtime.request("session.set_layer_state", [
                    "layer_id": id, "state": minimized ? "minimized" : "normal", "focus": focus
                ])
            }
            return try runtime.attach(session, reusing: panes)
        }, finish: { [weak self] opened in self?.show(opened) })
    }

    func moveTab(_ delta: Int) {
        guard let index = tabs.firstIndex(where: { $0.id == selection }), tabs.indices.contains(index + delta) else { return }
        let moved = tabs.remove(at: index)
        let destination = index + delta
        var args = ["window_id": moved.id]
        if tabs.indices.contains(destination) { args["before_window_id"] = tabs[destination].id }
        tabs.insert(moved, at: destination)
        send("session.move_window", args)
    }

    func canMergeTab(_ id: String) -> Bool {
        !modifying && currentSession != nil && selection != nil && selection != id
    }

    func mergeTabIntoCurrent(_ id: String) {
        guard canMergeTab(id), let session = currentSession, let destination = selection,
              tabs.contains(where: { $0.id == id }) else { return }
        let panes = Dictionary(uniqueKeysWithValues: tabs.flatMap(\.panes).map { ($0.id, $0) })
        modifying = true
        update(taking: { runtime in
            _ = try runtime.request("session.merge_window", [
                "window_id": id, "into_window_id": destination
            ], sessionID: session)
            return try runtime.readTabs(session, reusing: panes).tabs
        }, finish: { [weak self] tabs in
            guard let self, self.currentSession == session else { return }
            self.tabs = tabs
            self.mutedTabs.remove(id)
            self.unreadTabSessions.removeValue(forKey: id)
            self.zoom = false
        })
    }

    var tabDestinations: [WorkspaceSession] {
        guard currentSession != nil, !modifying else { return [] }
        return sessions.filter { $0.id != currentSession }
    }

    func transferTab(_ id: String, to destination: String) {
        guard let source = currentSession, tabDestinations.contains(where: { $0.id == destination }),
              let moved = tabs.first(where: { $0.id == id }) else { return }
        modifying = true
        let movingLastTab = tabs.count == 1
        update(taking: { runtime -> Runtime.OpenedSession? in
            _ = try runtime.request("session.transfer_window", [
                "window_id": id, "to_session_id": destination, "focus": movingLastTab
            ])
            return movingLastTab ? try runtime.attach(destination) : nil
        }, finish: { [weak self] opened in
            guard let self else { return }
            let blocks = Set(moved.panes.map(\.id))
            self.activity.removeAll { $0.session == source && blocks.contains($0.block) }
            if self.unreadTabSessions[id] != nil { self.unreadTabSessions[id] = destination }
            if let opened {
                self.show(opened)
            } else if let index = self.tabs.firstIndex(where: { $0.id == id }) {
                self.tabs.remove(at: index)
                if self.selection == id {
                    self.dismissFind()
                    self.selection = self.tabs[min(index, self.tabs.count - 1)].id
                    if let selection = self.selection { self.unreadTabSessions.removeValue(forKey: selection) }
                    self.zoom = false
                }
            }
        })
    }

    func closePane(preferences: UserDefaults = .standard) {
        guard let tab, activePane != nil, !modifying, let index = tabs.firstIndex(where: { $0.id == tab.id }) else { return }
        dismissFind()
        zoom = false
        guard tab.panes.count > 1 else {
            closeTab(preferences: preferences)
            return
        }
        var args = WorkspacePreference.undoCloseArguments(preferences)
        args["block_id"] = tab.focus
        send("block.close", args)
        let closedTiledPane = tab.tree.panes.contains { $0.id == tab.focus }
        tabs[index].removePane(tab.focus)
        if closedTiledPane, tabs[index].tree.panes.isEmpty,
           tabs[index].floating.count == 1, let layer = tabs[index].floating.first, !layer.minimized {
            tabs[index].tree = layer.tree
            tabs[index].floating.removeAll()
        }
        tabs[index].focus = (tabs[index].visiblePanes.first ?? tabs[index].panes.first)?.id ?? ""
    }

    func moveFloatingLayer(_ id: String, to bounds: CGRect) {
        guard let session = currentSession, let tab,
              let index = tabs.firstIndex(where: { $0.id == tab.id }),
              let layer = tab.floating.firstIndex(where: { $0.id == id }) else { return }
        tabs[index].floating[layer].bounds = bounds
        send("session.resize_layer", ["layer_id": id,
                                     "bounds": [bounds.minX, bounds.minY, bounds.width, bounds.height]], in: session)
    }

    func closeTab(_ id: String? = nil, preferences: UserDefaults = .standard) {
        guard let tab = tabs.first(where: { $0.id == (id ?? selection) }) else { return }
        if let blocked = activity.first(where: { item in
            item.session == currentSession && item.state == "blocked" && tab.panes.contains { $0.id == item.block }
        }) {
            blockedTabClose = blocked
            return
        }
        closeTabImmediately(tab.id, preferences: preferences)
    }

    func resolveBlockedTabClose(_ close: Bool, goToPane: Bool = false) {
        guard let item = blockedTabClose else { return }
        blockedTabClose = nil
        guard item.session == currentSession else { return }
        if goToPane {
            openActivity(item)
        } else if close, let tab = tabs.first(where: { $0.panes.contains { $0.id == item.block } }) {
            closeTabImmediately(tab.id)
        }
    }

    private func closeTabImmediately(_ id: String, preferences: UserDefaults = .standard) {
        guard let index = tabs.firstIndex(where: { $0.id == id }) else { return }
        dismissFind()
        if tabs.count == 1, preferences.string(forKey: WorkspacePreference.lastTabCloseBehavior) != "keepSession" {
            window?.performClose(nil)
            return
        }
        var args = WorkspacePreference.undoCloseArguments(preferences)
        args["window_id"] = id
        send("session.close_window", args)
        tabs.remove(at: index)
        mutedTabs.remove(id)
        unreadTabSessions.removeValue(forKey: id)
        if selection == id {
            selection = tabs.isEmpty ? nil : tabs[min(index, tabs.count - 1)].id
            if let selection { unreadTabSessions.removeValue(forKey: selection) }
            zoom = false
        }
    }

    func closeOtherTabs() {
        guard let selection, tabs.count > 1, !modifying else { return }
        modifying = true
        let others = tabs.map(\.id).filter { $0 != selection }
        update(taking: { runtime in
            for id in others { _ = try runtime.request("session.close_window", ["window_id": id]) }
        }, finish: { [weak self] _ in
            self?.tabs.removeAll { others.contains($0.id) }
            self?.mutedTabs.subtract(others)
            for tab in others { self?.unreadTabSessions.removeValue(forKey: tab) }
        })
    }

    func closeOtherPanes() {
        guard let tab, let activePane, tab.panes.count > 1, !modifying else { return }
        modifying = true
        let others = tab.panes.map(\.id).filter { $0 != activePane.id }
        update(taking: { runtime in
            for id in others { _ = try runtime.request("block.close", ["block_id": id]) }
        }, finish: { [weak self] _ in
            guard let self, let index = self.tabs.firstIndex(where: { $0.id == tab.id }) else { return }
            for id in others { self.tabs[index].removePane(id) }
            self.tabs[index].focus = activePane.id
            self.zoom = false
        })
    }

    func terminal(_ method: String, pane: String, args: [String: Any]) {
        guard let session = currentSession, tabs.contains(where: { $0.panes.contains { $0.id == pane } }) else { return }
        send("com.superlogical.terminal." + method, ["block_id": pane, "args": args], in: session)
    }

    func uploadPaste(from pasteboard: NSPasteboard, pane: String) -> Bool {
        guard currentRemoteHost != nil,
              (pasteboard.string(forType: .string) ?? "").isEmpty else { return false }
        let files = PlatformRenderView.pasteFiles(from: pasteboard)
        let sources: [TerminalUpload.Source]
        if !files.isEmpty {
            sources = files.map(TerminalUpload.Source.file)
        } else if let png = pasteboard.data(forType: .png), !png.isEmpty {
            sources = [.image(png)]
        } else {
            return false
        }
        return uploadFiles(sources, pane: pane)
    }

    func insertFiles(_ files: [URL], pane: String) {
        let files = files.filter(\.isFileURL)
        guard !files.isEmpty else { return }
        if currentRemoteHost != nil {
            _ = uploadFiles(files.map(TerminalUpload.Source.file), pane: pane)
        } else if let target = tabs.lazy.flatMap(\.panes).first(where: { $0.id == pane }),
                  let text = PlatformRenderView.encodePaste(PlatformRenderView.quotedPaths(files),
                                                            bracketed: target.surface?.bracketsPaste == true) {
            terminal("write", pane: pane, args: ["data": text])
        }
    }

    private func uploadFiles(_ sources: [TerminalUpload.Source], pane: String) -> Bool {
        guard let session = currentSession, let host = currentRemoteHost,
              tabs.contains(where: { $0.panes.contains { $0.id == pane } }) else { return false }
        worker.async { [weak self, runtime] in
            guard runtime.session == session, let control = runtime.control else { return }
            DispatchQueue.global(qos: .userInitiated).async {
                do {
                    try TerminalUpload.send(sources, control: control, session: session, pane: pane)
                } catch {
                    DispatchQueue.main.async {
                        guard let self, self.currentSession == session, self.currentRemoteHost == host else { return }
                        self.showTransientNotice(TerminalNotice(title: "Upload Failed", body: error.localizedDescription, open: {}))
                    }
                }
            }
        }
        return true
    }

    func loadTabHover(_ tab: WorkspaceTab, completion: @escaping ([TabHoverPane]) -> Void) {
        guard let session = currentSession else { completion([]); return }
        let activity = self.activity.filter { $0.session == session }
        let panes = tab.panes.map { ($0.id, $0.title) }
        worker.async { [weak self, runtime] in
            let rows = panes.map { id, title in
                let info = try? runtime.request("com.superlogical.terminal.process", ["block_id": id], sessionID: session)
                let shell = info?["child"] as? [String: Any]
                let foreground = info?["foreground"] as? [String: Any]
                let cwd = (foreground?["cwd"] ?? shell?["cwd"]) as? String
                let home = info?["home"] as? String
                let directory = cwd.map { path in
                    guard let home, !home.isEmpty else { return path }
                    if path == home { return "~" }
                    return path.hasPrefix(home + "/") ? "~" + path.dropFirst(home.count) : path
                }
                let child = (foreground?["pid"] as? Int) == (shell?["pid"] as? Int) ? nil : foreground?["name"] as? String
                return TabHoverPane(id: id, title: title, directory: directory, child: child,
                                    activity: activity.filter { $0.block == id })
            }
            DispatchQueue.main.async {
                guard self?.currentSession == session else { return }
                completion(rows)
            }
        }
    }

    private func send(_ method: String, _ args: [String: Any], in session: String? = nil) {
        worker.async { [weak self, runtime] in
            guard session == nil || session == runtime.session else { return }
            do { _ = try runtime.request(method, args) }
            catch { DispatchQueue.main.async { self?.failure = error.localizedDescription } }
        }
    }

    private func add(_ opened: Runtime.OpenedWindow) {
        dismissFind()
        let pane = opened.pane
        tabs.append(.init(id: opened.id, tree: .terminal(pane), focus: pane.id))
        recordTabVisit()
        selection = opened.id
        zoom = false
    }

    private func update<T>(taking operation: @escaping (Runtime) throws -> T,
                           onFailure: ((Error) -> Void)? = nil, finish: @escaping (T) -> Void) {
        worker.async { [weak self, runtime] in
            let result = Result { try operation(runtime) }
            DispatchQueue.main.async {
                self?.modifying = false
                switch result {
                case let .success(value): finish(value)
                case let .failure(error):
                    if let onFailure { onFailure(error) }
                    else { self?.failure = error.localizedDescription }
                }
            }
        }
    }

    private final class Runtime {
        typealias OpenedWindow = (id: String, pane: TerminalPane)
        typealias OpenedSession = (id: String, tabs: [WorkspaceTab], active: String?, activity: [TerminalActivity],
                                   serverVersion: String?)
        let bundle: Bundle
        let serverRoot: URL?
        var server: LocalSpotServer?
        var control: ControlConnection?
        var session = ""
        private var localControl: ControlConnection?
        private weak var sessionEventsControl: ControlConnection?
        private var localSession = ""
        private var remote: RemoteTransport?

        init(bundle: Bundle, serverRoot: URL?) {
            self.bundle = bundle
            self.serverRoot = serverRoot
        }

        var versions: ServerVersions? {
            serverRoot.map { ServerVersions(directory: $0.appendingPathComponent("Versions"),
                                            bundledHelper: ServerVersions.bundledHelper(in: bundle)) }
        }

        private func startLocal(_ versions: ServerVersions, root: URL, onEvent: @escaping (ControlConnection.Object) -> Void) throws {
            let next = try LocalSpotServer(executable: versions.executable, runtimeDirectory: root,
                                           verifyOrphan: versions.verifyOrphan)
            do {
                let connection = try next.connect(onEvent: onEvent)
                do {
                    let status = try connection.request("server.status")
                    guard let revision = status["api_revision"] as? Int, revision >= ControlConnection.minimumAPIRevision,
                          status["pid"] as? Int == next.pid else {
                        throw SpotError.message("Unexpected status from the selected Spot server")
                    }
                    control = connection
                    localControl = connection
                    server = next
                } catch {
                    connection.close()
                    throw error
                }
            } catch {
                next.stop()
                throw error
            }
        }

        func useBundledServer(onEvent: @escaping (ControlConnection.Object) -> Void) throws -> OpenedSession {
            guard let versions else { throw SpotError.message("The local bundled server is not available") }
            return try switchServer(to: versions.stageBundled(), onEvent: onEvent)
        }

        func switchServer(to staged: String, onEvent: @escaping (ControlConnection.Object) -> Void) throws -> OpenedSession {
            guard let serverRoot, let versions, control === localControl else {
                throw SpotError.message("The local bundled server is not available")
            }
            return try versions.switchTo(staged, stop: {
                close()
            }, start: {
                try openSelectedServer(versions, root: serverRoot, onEvent: onEvent)
            })
        }

        private func openSelectedServer(_ versions: ServerVersions, root: URL,
                                        onEvent: @escaping (ControlConnection.Object) -> Void) throws -> OpenedSession {
            try startLocal(versions, root: root.appendingPathComponent("run"), onEvent: onEvent)
            do {
                if !session.isEmpty { return try attach(session) }
                if let saved = try listSessions().first { return try attach(saved.id) }
                return try createSession()
            } catch {
                close()
                throw error
            }
        }

        func readLocalServerStatus() -> LocalServerStatus? {
            guard let result = try? localControl?.request("server.status"),
                  let pid = result["pid"] as? Int, let revision = result["api_revision"] as? Int else { return nil }
            let reported = result["rex_version"] as? String
            let helper = versions.map { $0.executable.deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent() }
                ?? ServerVersions.bundledHelper(in: bundle)
            let bundledVersion = Bundle(url: helper)?.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
            let version = reported.flatMap { $0.isEmpty || $0 == "fixture" ? nil : $0 } ?? bundledVersion
            return LocalServerStatus(pid: pid, apiRevision: revision, version: version,
                                     startedAt: result["started_at"] as? String)
        }

        func requestPairing(_ command: DevicePairingCommand) throws -> DevicePairingReply {
            guard let localControl else { throw SpotError.message("Start Spot Server to pair a device.") }
            let reply = try localControl.request(command.method, command.payload, timeout: command.opensInvitation ? 30 : 8)
            let data = try JSONSerialization.data(withJSONObject: reply)
            return try JSONDecoder().decode(DevicePairingReply.self, from: data)
        }

        func newSession(retrySelected: Bool = false, label: String? = nil,
                        onEvent: @escaping (ControlConnection.Object) -> Void = { _ in }) throws -> OpenedSession {
            if control == nil {
                if let serverRoot, let versions {
                    if retrySelected { try versions.verifySelected() }
                    else { try versions.prepare() }
                    return try openSelectedServer(versions, root: serverRoot, onEvent: onEvent)
                } else {
                    let server = try LocalSpotServer(bundle: bundle)
                    control = try server.connect(onEvent: onEvent)
                    localControl = control
                    self.server = server
                }
            }
            return try createSession(label: label)
        }

        func windowSource() -> (server: LocalSpotServer?, remote: RemoteTransport?, localSession: String) {
            (server, remote, localSession.isEmpty ? session : localSession)
        }

        func startAdditionalWindow(from source: (server: LocalSpotServer?, remote: RemoteTransport?, localSession: String),
                                   sessionID: String?, remote: Bool, creatingLocalSession: Bool,
                                   onDisconnect: @escaping () -> Void,
                                   onEvent: @escaping (ControlConnection.Object) -> Void) throws -> OpenedSession {
            guard let server = source.server else { throw SpotError.message("The local bundled server is not available") }
            let connection = try server.connect(onEvent: onEvent)
            control = connection
            localControl = connection
            self.server = server
            do {
                if creatingLocalSession { return try createSession() }
                if remote {
                    guard let transport = source.remote, let sessionID else {
                        throw SpotError.message("The source window is no longer connected to its remote session")
                    }
                    session = source.localSession
                    return try openRemote(transport, attaching: sessionID, onDisconnect: onDisconnect, onEvent: onEvent)
                }
                if let sessionID { return try attach(sessionID) }
                if let existing = try listSessions().first { return try attach(existing.id) }
                return try createSession()
            } catch {
                close()
                throw error
            }
        }

        func shellLayout(inheritingFrom source: String? = nil) -> [String: Any] {
            var block: [String: Any] = ["flavor": "com.superlogical.terminal.shell"]
            var options: [String: Any] = [:]
            if control === localControl,
               let input = UserDefaults.standard.string(forKey: ShellStartupCommand.preferenceKey),
               let command = ShellStartupCommand.arguments(input), !command.isEmpty {
                options["shell"] = "none"
                options["command"] = command
            }
            if let folder = UserDefaults.standard.string(forKey: WorkspacePreference.defaultTerminalFolder),
               folder.hasPrefix("/") {
                options["cwd"] = folder
            }
            if let source, let process = try? request("com.superlogical.terminal.process", ["block_id": source, "args": [:]]) {
                for key in ["foreground", "child"] {
                    let info = process[key] as? [String: Any]
                    if let directory = info?["cwd"] as? String, directory.hasPrefix("/") {
                        options["cwd"] = directory
                        break
                    }
                }
            }
            if !options.isEmpty { block["options"] = options }
            return ["block": block]
        }

        private func createSession(label: String? = nil) throws -> OpenedSession {
            guard let control else { throw SpotError.message("Spot is not connected") }
            var arguments: [String: Any] = ["initial_windows": [["layout": shellLayout()]]]
            if let label { arguments["label"] = label }
            let result = try control.request("session.create", arguments)
            guard let id = result["session_id"] as? String else { throw SpotError.message("Missing session ID") }
            return try attach(id)
        }

        func openAfterClosingSession() throws -> OpenedSession {
            session = ""
            if let next = try listSessions().first { return try attach(next.id) }
            return try createSession()
        }

        func openRemote(_ transport: RemoteTransport, attaching sessionID: String?, reconnecting: Bool = false,
                        onDisconnect: @escaping () -> Void,
                        onEvent: @escaping (ControlConnection.Object) -> Void) throws -> OpenedSession {
            let token = reconnecting ? control?.reconnectToken : nil
            let next = try transport.connect(reconnectToken: token, onDisconnect: onDisconnect, onEvent: onEvent)
            let previous = control
            let previousSession = session
            if previous === localControl { localSession = previousSession }
            control = next
            session = ""
            do {
                let opened = try sessionID.map { try attach($0) } ?? createSession()
                if previous !== localControl { previous?.close() }
                remote = transport
                return opened
            } catch {
                next.close()
                control = previous
                session = previousSession
                throw error
            }
        }

        func openLocal() throws -> OpenedSession {
            guard let localControl, !localSession.isEmpty else { throw SpotError.message("No local Spot session") }
            let previous = control
            let previousSession = session
            control = localControl
            session = ""
            do {
                let opened = try attach(localSession)
                previous?.close()
                remote = nil
                return opened
            } catch {
                control = previous
                session = previousSession
                throw error
            }
        }

        func forwardPort(_ target: SSHForwardTarget) throws -> SSHPortForward {
            guard case let .ssh(remote) = remote else { throw SpotError.message("No SSH connection.") }
            return try remote.forward(target)
        }

        func closePortForward(_ forward: SSHPortForward) throws {
            guard case let .ssh(remote) = remote else { throw SpotError.message("No SSH connection.") }
            try remote.closeForward(forward)
        }

        func listSessions() throws -> [WorkspaceSession] {
            guard let control else { throw SpotError.message("Spot is not connected") }
            let result = try control.request("session.list")
            return (result["sessions"] as? [[String: Any]] ?? []).compactMap { item in
                guard let id = item["session_id"] as? String else { return nil }
                return WorkspaceSession(id: id, label: item["label"] as? String ?? "")
            }
        }

        func paletteDestinations() throws -> [WorkspacePaletteDestination] {
            try listSessions().flatMap { session in
                var results = [WorkspacePaletteDestination(session: session.id, tab: nil, title: session.title,
                                                           sessionTitle: session.title)]
                guard let view = try? request("session.view", [:], sessionID: session.id),
                      let windows = view["windows"] as? [ControlConnection.Object] else { return results }
                results += windows.compactMap { window in
                    guard let id = window["window_id"] as? String, let title = window["label"] as? String else { return nil }
                    return WorkspacePaletteDestination(session: session.id, tab: id, title: title, sessionTitle: session.title)
                }
                return results
            }
        }

        func undoClose(reusing panes: [String: TerminalPane]) throws -> OpenedSession? {
            guard let control else { throw SpotError.message("Spot is not connected") }
            let reopened: [String: Any]
            do {
                reopened = try control.request("client.undo_close")
            } catch SpotError.message(let message) where message == "nothing to undo" || message == "not_found: nothing to undo" {
                return nil
            }
            guard let id = reopened["session_id"] as? String else {
                throw SpotError.message("Missing restored session ID")
            }
            return try attach(id, reusing: id == session ? panes : [:])
        }

        func attach(_ id: String, reusing panes: [String: TerminalPane] = [:]) throws -> OpenedSession {
            guard let control else { throw SpotError.message("Spot is not connected") }
            if control !== sessionEventsControl {
                _ = try control.request("session.attach_all", ["event_scope": "all"])
                sessionEventsControl = control
            }
            if let label = UserDefaults.standard.string(forKey: WorkspacePreference.clientLabel), !label.isEmpty {
                try? setClientLabel(label)
            }
            let result = try control.request("session.attach", ["session_id": id])
            do {
                guard let view = result["view"] as? [String: Any] else { throw SpotError.message("Missing session view") }
                let (tabs, active) = try readTabs(view, control: control, session: id, reusing: panes)
                if !session.isEmpty && session != id { _ = try control.request("session.detach", ["session_id": session]) }
                session = id
                let activity = tabs.flatMap(\.panes).flatMap { pane -> [TerminalActivity] in
                    let status = try? request("com.superlogical.terminal.program_status", ["block_id": pane.id])
                    return (status?["records"] as? [ControlConnection.Object] ?? []).compactMap {
                        TerminalActivity($0, session: id, block: pane.id, paneLabel: pane.label)
                    }
                }
                let serverVersion = (try? control.request("server.version"))?["rex_version"] as? String
                return (id, tabs, active, activity, serverVersion)
            } catch {
                if session != id { _ = try? control.request("session.detach", ["session_id": id]) }
                throw error
            }
        }

        func readTabs(_ id: String, reusing panes: [String: TerminalPane]) throws -> (tabs: [WorkspaceTab], active: String?) {
            guard let control else { throw SpotError.message("Spot is not connected") }
            let view = try request("session.view", [:], sessionID: id)
            return try readTabs(view, control: control, session: id, reusing: panes)
        }

        func readSidebarTabs(_ id: String) throws -> [WorkspaceSidebarTab] {
            let view = try request("session.view", [:], sessionID: id)
            return (view["windows"] as? [ControlConnection.Object] ?? []).compactMap { window in
                guard let windowID = window["window_id"] as? String else { return nil }
                let label = window["label"] as? String ?? ""
                let block = window["focused_block_id"] as? String
                let process = block.flatMap { try? request("com.superlogical.terminal.process", ["block_id": $0], sessionID: id) }
                let child = process?["child"] as? ControlConnection.Object
                let foreground = process?["foreground"] as? ControlConnection.Object ?? child
                let report = block.flatMap { try? request("com.superlogical.terminal.title", ["block_id": $0], sessionID: id) }
                let home = process?["home"] as? String
                let resolvedHome = control === localControl ? home.map { URL(fileURLWithPath: $0).resolvingSymlinksInPath().path } : nil
                let identity = TerminalPane.identity(foreground: foreground, child: child, homes: [home, resolvedHome], report: report)
                let title = label.isEmpty || label == "Window " + windowID.suffix(8) ? identity.title : label
                return WorkspaceSidebarTab(id: windowID, title: title, program: block == nil ? nil : identity.program)
            }
        }

        private func readTabs(_ view: ControlConnection.Object, control: ControlConnection, session id: String,
                              reusing panes: [String: TerminalPane]) throws -> (tabs: [WorkspaceTab], active: String?) {
                let windows = view["windows"] as? [[String: Any]] ?? []
                let tabs = try windows.map { window -> WorkspaceTab in
                    guard let windowID = window["window_id"] as? String,
                          let layers = window["layers"] as? [[String: Any]],
                          let tiled = layers.first(where: { $0["kind"] as? String == "tiled" })
                    else { throw SpotError.message("Missing tiled window layout") }
                    var labels: [String: String] = [:]
                    for block in layers.flatMap({ $0["blocks"] as? [[String: Any]] ?? [] }) {
                        guard let blockID = block["block_id"] as? String, let label = block["label"] as? String else { continue }
                        let generated = label == "Block " + blockID.suffix(8) ||
                            (block["flavor"] as? String == "com.superlogical.terminal.shell" && label == "shell")
                        if !generated { labels[blockID] = label }
                    }
                    let tree = try (tiled["layout"] as? [String: Any]).map {
                        try openTree($0, control: control, session: id, labels: labels, reusing: panes)
                    } ?? .empty
                    let floating = try layers.filter { $0["kind"] as? String == "floating" }.map { layer in
                        guard let layerID = layer["layer_id"] as? String, let bounds = layer["bounds"] as? [Double],
                              bounds.count == 4, let layout = layer["layout"] as? [String: Any] else {
                            throw SpotError.message("Invalid floating window layout")
                        }
                        return FloatingPaneLayer(id: layerID, bounds: CGRect(x: bounds[0], y: bounds[1],
                                                                              width: bounds[2], height: bounds[3]),
                                                 tree: try openTree(layout, control: control, session: id, labels: labels, reusing: panes),
                                                 minimized: layer["state"] as? String == "minimized")
                    }
                    let focused = window["focused_block_id"] as? String
                    let label = window["label"] as? String ?? ""
                    let tabLabel = label == "Window " + windowID.suffix(8) ? "" : label
                    var tab = WorkspaceTab(id: windowID, tree: tree, focus: "", label: tabLabel,
                                           floating: floating)
                    tab.focus = tab.visiblePanes.first(where: { $0.id == focused })?.id ?? tab.visiblePanes.first?.id ?? ""
                    return tab
                }
                return (tabs, view["active_window_id"] as? String)
        }

        private func openTree(_ node: [String: Any], control: ControlConnection, session: String,
                              labels: [String: String], reusing panes: [String: TerminalPane]) throws -> PaneTree {
            if let block = node["block_id"] as? String {
                if let pane = panes[block] { return .terminal(pane) }
                return .terminal(try openTerminal(block, control: control, session: session, label: labels[block] ?? ""))
            }
            if let split = node["split"] as? [String: Any],
               let first = split["before"] as? [String: Any], let second = split["after"] as? [String: Any] {
                return try .split(split["direction"] as? String == "horizontal",
                                  openTree(first, control: control, session: session, labels: labels, reusing: panes),
                                  openTree(second, control: control, session: session, labels: labels, reusing: panes))
            }
            throw SpotError.message("Invalid terminal layout")
        }

        func setClientLabel(_ label: String) throws {
            guard let control else { throw SpotError.message("Spot is not connected") }
            _ = try control.request("client.set_label", ["label": label])
        }

        func request(_ method: String, _ args: [String: Any], sessionID: String? = nil) throws -> [String: Any] {
            guard let control else { throw SpotError.message("Spot is not connected") }
            var args = args
            args["session_id"] = sessionID ?? session
            return try control.request(method, args)
        }

        func openWindow(_ result: [String: Any]) throws -> OpenedWindow {
            guard let id = result["window_id"] as? String else { throw SpotError.message("Missing window ID") }
            return (id, try openPane(result))
        }

        func openPane(_ result: [String: Any]) throws -> TerminalPane {
            guard let control, let id = (result["block_ids"] as? [String])?.first else {
                throw SpotError.message("Missing terminal block ID")
            }
            return try openTerminal(id, control: control, session: session)
        }

        private func openTerminal(_ id: String, control: ControlConnection, session: String, label: String = "") throws -> TerminalPane {
            let stream = try TerminalStream(control: control, session: session, block: id)
            let target: ControlConnection.Object = ["session_id": session, "block_id": id]
            return TerminalPane(id, stream: stream, label: label,
                                process: try? control.request("com.superlogical.terminal.process", target),
                                local: control === localControl,
                                reportedTitle: try? control.request("com.superlogical.terminal.title", target))
        }

        func close() {
            control?.close()
            if localControl !== control { localControl?.close() }
            control = nil
            localControl = nil
            remote = nil
            if serverRoot != nil { server?.stop() }
            server = nil
        }

        deinit { close() }
    }
}
