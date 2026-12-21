import AppKit
import SwiftUI

enum ActivityNotificationEvent: String, CaseIterable {
    case working, blocked, error, done

    var enabledKey: String { "Workspace.activityNotifications.\(rawValue).enabled" }
    var soundNameKey: String { "Workspace.activityNotifications.\(rawValue).soundName" }

    func soundName(defaults: UserDefaults = .standard) -> ActivitySoundName? {
        defaults.string(forKey: soundNameKey).flatMap(ActivitySoundName.init(rawValue:))
    }

    func isEnabled(defaults: UserDefaults = .standard) -> Bool {
        defaults.object(forKey: enabledKey) as? Bool ?? true
    }

    func key(_ channel: ActivityNotificationChannel) -> String {
        "Workspace.activityNotifications.\(rawValue).\(channel.rawValue)"
    }

    func allows(_ channel: ActivityNotificationChannel, defaults: UserDefaults = .standard) -> Bool {
        isEnabled(defaults: defaults) && (defaults.object(forKey: key(channel)) as? Bool ?? (channel == .tabs))
    }
}

struct ActivityVisibility: DynamicProperty {
    @AppStorage(ActivityNotificationEvent.working.enabledKey) private var working = true
    @AppStorage(ActivityNotificationEvent.blocked.enabledKey) private var blocked = true
    @AppStorage(ActivityNotificationEvent.error.enabledKey) private var error = true
    @AppStorage(ActivityNotificationEvent.done.enabledKey) private var done = true

    func includes(_ state: String) -> Bool {
        switch ActivityNotificationEvent(rawValue: state) {
        case .working: working
        case .blocked: blocked
        case .error: error
        case .done: done
        case nil: true
        }
    }
}

enum ActivityNotificationChannel: String, CaseIterable {
    case tabs = "Tabs", alerts = "Notifications", badge = "Dock Badge", sound = "Sound"

    var argument: String {
        switch self {
        case .tabs: "tabs"
        case .alerts: "notifications"
        case .badge: "dock_badge"
        case .sound: "sound"
        }
    }
}

enum ActivitySoundName: String {
    case attention, warning, error, success, ready, loading, tap

    var systemSound: String {
        switch self {
        case .attention: "Glass"
        case .warning: "Sosumi"
        case .error: "Basso"
        case .success: "Hero"
        case .ready: "Ping"
        case .loading: "Purr"
        case .tap: "Tink"
        }
    }
}

enum NoticePosition: String, CaseIterable {
    case topLeft = "Top left", topCenter = "Top center", topRight = "Top right"
    case bottomLeft = "Bottom left", bottomCenter = "Bottom center", bottomRight = "Bottom right"

    var alignment: Alignment {
        switch self {
        case .topLeft: .topLeading
        case .topCenter: .top
        case .topRight: .topTrailing
        case .bottomLeft: .bottomLeading
        case .bottomCenter: .bottom
        case .bottomRight: .bottomTrailing
        }
    }

    var isTop: Bool { self == .topLeft || self == .topCenter || self == .topRight }
}

enum NotificationPreference {
    static let position = "Workspace.notificationPosition"
    static let terminalAlerts = "Workspace.terminalSystemNotifications"
    static let animateBlockedTabs = "Workspace.animateBlockedTabs"
    static let activityAlerts = "Workspace.activitySystemNotifications"
    static let badge = "Workspace.notificationDockBadge"
    static let sound = "Workspace.notificationSound"
    static let volume = "Workspace.notificationVolume"
    static let defaultVolume = 0.5
    static let volumeStep = 0.125
}

enum TailscaleNotification: String {
    case signIn, deviceApproval, failure

    var preferenceKey: String { "Workspace.tailscaleNotifications.\(rawValue)" }

    func isEnabled(in defaults: UserDefaults = .standard) -> Bool {
        defaults.object(forKey: preferenceKey) as? Bool ?? true
    }

    var title: String {
        switch self {
        case .signIn: "Tailscale sign-in"
        case .deviceApproval: "Tailscale device approval"
        case .failure: "Tailscale failure"
        }
    }
}

enum ActivityGrouping: String, CaseIterable {
    case session = "Session"
    case priority = "Priority"
}

struct TerminalActivity: Identifiable {
    let session: String
    let block: String
    let recordID: String
    let state: String
    let title: String
    let message: String?
    let progress: Int?

    var id: String { "\(session)/\(block)/\(recordID)" }
    func matches(_ filter: String) -> Bool {
        filter.split(whereSeparator: \.isWhitespace).allSatisfy {
            "\(title) \(state) \(message ?? "")".localizedCaseInsensitiveContains(String($0))
        }
    }

    var priority: Int {
        switch state {
        case "error", "blocked": 0
        case "working": 1
        case "done": 2
        default: 3
        }
    }

    var tabStatus: String {
        switch state {
        case "working": progress.map { "\(workingLabel) · \($0)%" } ?? workingLabel
        case "blocked": "Waiting for you"
        case "done": "Done"
        default: state.capitalized
        }
    }

    private var workingLabel: String { message.flatMap { $0.isEmpty ? nil : $0 } ?? title }

    init?(_ record: ControlConnection.Object, session: String, block: String, paneLabel: String? = nil) {
        guard let state = record["state"] as? String else { return nil }
        self.session = session
        self.block = block
        self.state = state
        recordID = record["id"] as? String ?? ""
        let fallback = paneLabel.flatMap { $0.isEmpty ? nil : $0 } ?? "Terminal"
        title = record["title"] as? String ?? record["effective_app"] as? String ?? record["app"] as? String ?? fallback
        message = record["msg"] as? String
        progress = record["progress"] as? Int
    }
}

struct ActivityView: View {
    let activity: [TerminalActivity]
    let sessions: [WorkspaceSession]
    @Binding var grouping: ActivityGrouping
    var window: NSWindow?
    var embedded = false
    let activate: (TerminalActivity) -> Void
    @State private var filter = ""
    @State private var selection: String?
    @State private var monitor: Any?
    @FocusState private var filterFocused: Bool

    private var filteredActivity: [TerminalActivity] { activity.filter { $0.matches(filter) } }

    var body: some View {
        VStack(spacing: 4) {
            if filteredActivity.isEmpty {
                Text(activity.isEmpty ? (embedded ? "No Activity" : "No processes are reporting activity") : "No matching processes")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollViewReader { scroll in
                    ScrollView {
                        VStack(alignment: .leading, spacing: 8) {
                            ForEach(groups, id: \.key) { group in
                                Text(group.title).font(.caption).foregroundStyle(.secondary)
                                ForEach(group.items) { item in
                                    Button { activate(item) } label: {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text(item.title).font(.callout.weight(.medium))
                                            Text(item.state.capitalized).font(.caption)
                                            if let message = item.message { Text(message).font(.caption) }
                                        }
                                        .padding(4)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .foregroundStyle(selection == item.id ? .white : .primary)
                                        .background(selection == item.id ? Color.accentColor : .clear,
                                                    in: RoundedRectangle(cornerRadius: 5))
                                        .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityAddTraits(selection == item.id ? .isSelected : [])
                                    .id(item.id)
                                }
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .onChange(of: selection) { _, id in
                        if let id { scroll.scrollTo(id) }
                    }
                }
            }
            HStack(spacing: 6) {
                Menu {
                    Picker("Group by", selection: $grouping) {
                        ForEach(ActivityGrouping.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                    }
                } label: {
                    Image(systemName: "line.3.horizontal.decrease.circle")
                }
                .accessibilityLabel("Group by")
                .menuIndicator(.hidden)
                .menuStyle(.borderlessButton)
                .fixedSize()
                TextField("Filter", text: $filter)
                    .textFieldStyle(.plain)
                    .focused($filterFocused)
            }
            .padding(.horizontal, 8)
            .frame(height: 32)
            .background(.primary.opacity(0.08), in: Capsule())
        }
        .padding(5)
        .frame(width: embedded ? nil : 300, height: embedded ? nil : 141)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 17))
        .overlay { RoundedRectangle(cornerRadius: 17).strokeBorder(.primary.opacity(0.14)).allowsHitTesting(false) }
        .shadow(radius: 4, y: 2)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Activity")
        .onAppear {
            filterFocused = true
            installMonitor()
        }
        .onDisappear {
            if let monitor { NSEvent.removeMonitor(monitor) }
            monitor = nil
        }
        .onChange(of: filter) { _, _ in selection = nil }
        .onChange(of: activity.map(\.id)) { _, _ in installMonitor() }
        .onChange(of: grouping) { _, _ in installMonitor() }
        .onChange(of: window) { _, _ in installMonitor() }
    }

    private func installMonitor() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            guard let window, filterFocused,
                  embedded ? event.window?.parent === window : event.window === window else { return event }
            if let delta = Self.movement(for: event) {
                let ids = groups.flatMap { $0.items.map(\.id) }
                selection = Self.move(selection, by: delta, in: ids)
                return nil
            }
            if event.keyCode == 36, let item = filteredActivity.first(where: { $0.id == selection }) {
                activate(item)
                return nil
            }
            return event
        }
    }

    static func movement(for event: NSEvent) -> Int? {
        switch event.modifierFlags.intersection([.shift, .control, .option, .command]) {
        case []:
            switch event.keyCode {
            case 125: return 1
            case 126: return -1
            default: return nil
            }
        case .control:
            switch event.charactersIgnoringModifiers?.lowercased() {
            case "j", "n": return 1
            case "k", "p": return -1
            default: return nil
            }
        default: return nil
        }
    }

    static func move(_ selection: String?, by delta: Int, in rows: [String]) -> String? {
        guard !rows.isEmpty else { return nil }
        guard let selection, let index = rows.firstIndex(of: selection) else {
            return delta < 0 ? rows.last : rows.first
        }
        return rows[min(max(0, index + delta), rows.count - 1)]
    }

    private var groups: [(key: String, title: String, items: [TerminalActivity])] {
        switch grouping {
        case .session:
            let bySession = Dictionary(grouping: filteredActivity, by: \.session)
            return bySession.keys.sorted().map { id in
                (id, sessions.first { $0.id == id }?.title ?? "Session", bySession[id] ?? [])
            }
        case .priority:
            let byState = Dictionary(grouping: filteredActivity, by: \.state)
            return byState.values.sorted { lhs, rhs in
                (lhs[0].priority, lhs[0].state) < (rhs[0].priority, rhs[0].state)
            }.map { ($0[0].state, $0[0].state.capitalized, $0) }
        }
    }
}
