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
    case general = "General"
    case appearance = "Interface"
    case fontSize = "Terminal"
    case shortcuts = "Shortcuts"
    case notifications = "Notifications"

    var systemImage: String {
        switch self {
        case .general: "gearshape"
        case .appearance: "macwindow"
        case .fontSize: "terminal"
        case .shortcuts: "keyboard"
        case .notifications: "bell"
        }
    }

    var searchTerms: String {
        switch self {
        case .appearance: "Color scheme Padding X Padding Y Focus follows mouse"
        case .fontSize: "Typography Font size"
        case .notifications: "Program Activity Show activity in tabs Include idle processes"
        default: ""
        }
    }
}

enum WorkspacePreference {
    static let paddingX = "Workspace.terminalPaddingX"
    static let paddingY = "Workspace.terminalPaddingY"
    static let focusFollowsMouse = "Workspace.focusFollowsMouse"
    static let showsIdleActivity = "Workspace.showsIdleProgramsInActivity"
    static let showsTabActivity = "Workspace.showsProgramStatusInTabs"
    static let showsIdleActivityDefault = true
    static let showsTabActivityDefault = true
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
    @State private var search = ""
    @AppStorage(WorkspacePreference.paddingX) private var paddingX = 8.0
    @AppStorage(WorkspacePreference.paddingY) private var paddingY = 8.0
    @AppStorage(WorkspacePreference.focusFollowsMouse) private var focusFollowsMouse = false
    @AppStorage(WorkspacePreference.showsIdleActivity) private var showsIdle = WorkspacePreference.showsIdleActivityDefault
    @AppStorage(WorkspacePreference.showsTabActivity) private var showsInTabs = WorkspacePreference.showsTabActivityDefault
    @AppStorage(TerminalCursorShape.preferenceKey) private var cursorShape = TerminalCursorShape.block
    @AppStorage(TerminalCursorShape.forcePreferenceKey) private var forceCursorShape = false

    var body: some View {
        HStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 6) {
                TextField("Search Settings", text: $search)
                    .textFieldStyle(.roundedBorder)
                    .padding(.bottom, 4)
                ForEach(SettingsDestination.allCases.filter { page in
                    search.isEmpty || "\(page.rawValue) \(page.searchTerms)".localizedCaseInsensitiveContains(search)
                }, id: \.self) { page in
                    Button { destination = page } label: {
                        Label(page.rawValue, systemImage: page.systemImage)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(6)
                            .background(destination == page ? Color.primary.opacity(0.08) : .clear,
                                        in: RoundedRectangle(cornerRadius: 6))
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(destination == page ? .isSelected : [])
                }
                Spacer()
            }
            .padding(12)
            .frame(width: 205)
            .background(.quaternary.opacity(0.35))
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    Text(destination.rawValue).font(.headline).accessibilityAddTraits(.isHeader)
                    switch destination {
                    case .general:
                        LabeledContent("Spot", value: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "")
                    case .appearance:
                        Picker("Color scheme", selection: $appearance) {
                            ForEach(SpotAppearance.allCases, id: \.self) { option in
                                Text(option == .system ? "Auto" : option.rawValue.capitalized).tag(option)
                            }
                        }
                        .pickerStyle(.segmented)
                        Text("Padding").font(.subheadline.weight(.semibold))
                        Stepper(value: $paddingX, in: 0...40) {
                            LabeledContent("Padding X", value: "\(Int(paddingX)) pt")
                        }
                        Stepper(value: $paddingY, in: 0...40) {
                            LabeledContent("Padding Y", value: "\(Int(paddingY)) pt")
                        }
                        Text("Splits & Focus").font(.subheadline.weight(.semibold))
                        Toggle("Focus follows mouse", isOn: $focusFollowsMouse)
                    case .fontSize:
                        Text("Typography").font(.subheadline.weight(.semibold))
                        Stepper(value: $fontSize, in: 7...32) {
                            LabeledContent("Font size", value: "\(Int(fontSize)) pt")
                        }
                        Text("Cursor").font(.subheadline.weight(.semibold))
                        Picker("Cursor style", selection: $cursorShape) {
                            ForEach(TerminalCursorShape.allCases, id: \.self) { shape in
                                Text(shape.rawValue.capitalized).tag(shape)
                            }
                        }
                        Toggle("Force style", isOn: $forceCursorShape)
                    case .shortcuts:
                        ForEach(Array(ActionCatalog.shortcuts.enumerated()), id: \.offset) { _, shortcut in
                            LabeledContent(ActionCatalog.actions.first(where: { $0.id == shortcut.action })?.title ?? shortcut.action,
                                           value: ActionCatalog.display(shortcut.chord))
                        }
                    case .notifications:
                        Text("Program Activity").font(.subheadline.weight(.semibold))
                        Toggle("Show activity in tabs", isOn: $showsInTabs)
                        Toggle("Include idle processes in activity", isOn: $showsIdle)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(18)
            }
        }
        .frame(minWidth: 640, minHeight: 460)
        .background(Color(nsColor: .windowBackgroundColor))
    }
}
