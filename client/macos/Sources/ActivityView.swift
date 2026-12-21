import SwiftUI

enum ActivityNotificationEvent: String, CaseIterable {
    case working, blocked, error, done

    func key(_ channel: ActivityNotificationChannel) -> String {
        "Workspace.activityNotifications.\(rawValue).\(channel.rawValue)"
    }

    func allows(_ channel: ActivityNotificationChannel, defaults: UserDefaults = .standard) -> Bool {
        defaults.object(forKey: key(channel)) as? Bool ?? (channel == .tabs)
    }
}

enum ActivityNotificationChannel: String, CaseIterable {
    case tabs = "Tabs", alerts = "Notifications", badge = "Dock Badge", sound = "Sound"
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
    static let activityAlerts = "Workspace.activitySystemNotifications"
    static let badge = "Workspace.notificationDockBadge"
    static let sound = "Workspace.notificationSound"
    static let volume = "Workspace.notificationVolume"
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

    init?(_ record: ControlConnection.Object, session: String, block: String) {
        guard let state = record["state"] as? String else { return nil }
        self.session = session
        self.block = block
        self.state = state
        recordID = record["id"] as? String ?? ""
        title = record["title"] as? String ?? record["effective_app"] as? String ?? record["app"] as? String ?? "Terminal"
        message = record["msg"] as? String
    }
}

struct ActivityView: View {
    let activity: [TerminalActivity]
    let sessions: [WorkspaceSession]
    @Binding var grouping: ActivityGrouping
    @State private var filter = ""
    @FocusState private var filterFocused: Bool

    private var filteredActivity: [TerminalActivity] { activity.filter { $0.matches(filter) } }

    var body: some View {
        VStack(spacing: 4) {
            if filteredActivity.isEmpty {
                Text(activity.isEmpty ? "No processes are reporting activity" : "No matching processes")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(groups, id: \.key) { group in
                            Text(group.title).font(.caption).foregroundStyle(.secondary)
                            ForEach(group.items) { item in
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(item.title).font(.callout.weight(.medium))
                                    Text(item.state.capitalized).font(.caption)
                                    if let message = item.message { Text(message).font(.caption) }
                                }
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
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
        .frame(width: 300, height: 141)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 17))
        .overlay { RoundedRectangle(cornerRadius: 17).strokeBorder(.primary.opacity(0.14)).allowsHitTesting(false) }
        .shadow(radius: 4, y: 2)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Activity")
        .onAppear { filterFocused = true }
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
