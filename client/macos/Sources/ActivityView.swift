import SwiftUI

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

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Activity").font(.headline).accessibilityAddTraits(.isHeader)
            Picker("Group by", selection: $grouping) {
                ForEach(ActivityGrouping.allCases, id: \.self) { Text($0.rawValue).tag($0) }
            }
            if activity.isEmpty {
                Text("No Activity").foregroundStyle(.secondary)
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
            Spacer(minLength: 0)
        }
        .padding(10)
        .frame(width: 220)
    }

    private var groups: [(key: String, title: String, items: [TerminalActivity])] {
        switch grouping {
        case .session:
            let bySession = Dictionary(grouping: activity, by: \.session)
            return bySession.keys.sorted().map { id in
                (id, sessions.first { $0.id == id }?.title ?? "Session", bySession[id] ?? [])
            }
        case .priority:
            let byState = Dictionary(grouping: activity, by: \.state)
            return byState.values.sorted { lhs, rhs in
                (lhs[0].priority, lhs[0].state) < (rhs[0].priority, rhs[0].state)
            }.map { ($0[0].state, $0[0].state.capitalized, $0) }
        }
    }
}
