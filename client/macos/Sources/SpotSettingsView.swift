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

    var systemImage: String {
        switch self {
        case .general: "gearshape"
        case .appearance: "macwindow"
        case .fontSize: "terminal"
        case .shortcuts: "keyboard"
        }
    }

    var searchTerms: String {
        switch self {
        case .appearance: "Color scheme"
        case .fontSize: "Typography Font size"
        default: ""
        }
    }
}

struct SpotSettingsView: View {
    @Binding var destination: SettingsDestination
    @Binding var appearance: SpotAppearance
    @Binding var fontSize: Double
    @State private var search = ""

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
                                Text(option.rawValue.capitalized).tag(option)
                            }
                        }
                        .pickerStyle(.segmented)
                    case .fontSize:
                        Text("Typography").font(.subheadline.weight(.semibold))
                        Stepper(value: $fontSize, in: 7...32) {
                            LabeledContent("Font size", value: "\(Int(fontSize)) pt")
                        }
                    case .shortcuts:
                        ForEach(Array(ActionCatalog.shortcuts.enumerated()), id: \.offset) { _, shortcut in
                            LabeledContent(ActionCatalog.actions.first(where: { $0.id == shortcut.action })?.title ?? shortcut.action,
                                           value: ActionCatalog.display(shortcut.chord))
                        }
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
