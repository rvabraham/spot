import SwiftUI

struct SpotOnboarding: View {
    enum Step: Int, CaseIterable {
        case welcome, appearance, integrations, remote, ready

        var next: Self? { Self(rawValue: rawValue + 1) }
        var previous: Self? { Self(rawValue: rawValue - 1) }
    }

    static var welcomeTitle: String { "Welcome, \(NSUserName())" }
    static var windowTitle: String { "\(welcomeTitle) - Onboarding" }

    static func isRequested(in arguments: [String]) -> Bool {
        arguments.dropFirst().contains("--onboarding-first-run")
    }

    @Binding var appearance: SpotAppearance
    let showSettings: (SettingsDestination) -> Void
    var openPairing: (() -> Void)? = nil
    let finish: () -> Void
    @Environment(\.colorScheme) private var scheme
    @AppStorage(WorkspacePreference.interfaceStyle) private var interfaceStyle = SettingsInterfaceStyle.classic
    @AppStorage(WorkspacePreference.toolbarPlacement) private var toolbarPlacement = WorkspaceToolbarPlacement.above
    @AppStorage(WorkspacePreference.lightTheme) private var lightTheme = "merino-light"
    @AppStorage(WorkspacePreference.darkTheme) private var darkTheme = "merino-dark"
    @State private var step = Step.welcome

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Label("Onboarding", systemImage: "rectangle.on.rectangle")
                    .fontWeight(.semibold).foregroundStyle(.secondary)
                Label(Self.welcomeTitle, systemImage: "sparkles")
                    .frame(width: 222, alignment: .leading)
                    .padding(.horizontal, 10).frame(height: 32)
                    .background(.primary.opacity(0.04), in: Capsule())
                    .overlay { Capsule().strokeBorder(.primary.opacity(0.10)) }
                Spacer()
            }
            .font(.system(size: 13))
            .padding(.leading, 98)
            .frame(height: 46)
            VStack(spacing: 0) {
                Label("Get Started with Spot", systemImage: "sparkles")
                    .font(.system(size: 13))
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 10).frame(height: 36)
                GeometryReader { geometry in
                    ScrollView {
                        VStack(spacing: 20) { page }
                            .frame(maxWidth: .infinity)
                            .frame(minHeight: geometry.size.height)
                    }
                }
            }
            .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: 9))
            .overlay { RoundedRectangle(cornerRadius: 9).strokeBorder(.primary.opacity(0.12)).allowsHitTesting(false) }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Get Started with Spot")
            .padding([.horizontal, .bottom], 8)
        }
        .frame(minWidth: 620, minHeight: 520)
        .ignoresSafeArea(.container, edges: .top)
        .background(Color(nsColor: .windowBackgroundColor))
    }

    @ViewBuilder private var page: some View {
        switch step {
        case .welcome:
            emblem("sparkles", size: 156).padding(.bottom, 13)
            heading("Get Started with Spot",
                    "Take a moment to customize Spot’s appearance, set up permissions, and configure your connections.",
                    size: 34)
            navigation
            Button("Skip for now", action: finish)
                .buttonStyle(.plain).foregroundStyle(Color.accentColor)
        case .appearance:
            emblem("paintpalette.fill")
            heading("Customize the look and feel of Spot", "Choose a color scheme, style, preferred tab layout and theme.")
            VStack(alignment: .leading, spacing: 13) {
                HStack(alignment: .top, spacing: 20) {
                    choices("Color scheme", SpotAppearance.allCases, selection: $appearance) {
                        $0 == .system ? "Auto" : $0.rawValue.capitalized
                    } icon: { $0 == .dark ? "moon.fill" : $0 == .light ? "sun.max.fill" : "circle.lefthalf.filled" }
                    choices("Interface style", [.classic, .glass], selection: $interfaceStyle) {
                        $0 == .classic ? "Classic" : "Glass"
                    } icon: { $0 == .classic ? "circle.fill" : "circle.lefthalf.filled" }
                }
                Divider()
                choices("Toolbar layout", WorkspaceToolbarPlacement.allCases, selection: $toolbarPlacement, width: 101) {
                    $0.rawValue.capitalized
                } icon: { _ in "rectangle.split.2x1" }
                Divider()
                Text("Theme").font(.system(size: 12, weight: .medium)).foregroundStyle(.secondary)
                ScrollView(.horizontal) {
                    HStack(spacing: 9) {
                        ForEach(scheme == .dark ? SettingsTheme.dark : SettingsTheme.light) { theme in
                            themeButton(theme)
                        }
                    }
                    .padding(2)
                }
                .scrollIndicators(.hidden)
            }
            .padding(14).frame(width: 480)
            .background(.primary.opacity(0.025), in: RoundedRectangle(cornerRadius: 13))
            navigation
        case .integrations:
            emblem("puzzlepiece.extension.fill")
            heading("Integrations & Permissions", "Install the Spot skill and grant permission to let agents use Spot.")
            HStack(spacing: 0) {
                setupCard("Spot Agent Skill", icon: "sparkle", detail: "Integrate with available coding agents.",
                          button: "Install") { showSettings(.integrations) }
                Divider().frame(height: 216)
                setupCard("System Permissions", icon: "hand.raised.fill", detail: "Manage accessibility permissions in System Settings.",
                          button: "Grant…") {
                    if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility") {
                        NSWorkspace.shared.open(url)
                    }
                }
            }
            .frame(width: 480)
            .background(.primary.opacity(0.025), in: RoundedRectangle(cornerRadius: 13))
            navigation
        case .remote:
            emblem("iphone.and.macbook")
            heading("Connect to a Remote Host", "Access your sessions on another machine over SSH.")
            VStack(spacing: 20) {
                Image(systemName: "desktopcomputer.and.arrow.down")
                    .font(.system(size: 100, weight: .ultraLight))
                    .foregroundStyle(Color.accentColor)
                    .frame(height: 208)
                    .accessibilityHidden(true)
                Button("Set Up Now…") { showSettings(.remoteHosts) }.buttonBorderShape(.capsule)
                if let openPairing {
                    Button("Pair…", action: openPairing).buttonBorderShape(.capsule)
                        .accessibilityLabel("Pair with This Mac")
                }
            }
            .frame(width: 400).padding(.vertical, 16)
            .background(.primary.opacity(0.025), in: RoundedRectangle(cornerRadius: 13))
            navigation
        case .ready:
            emblem("checkmark.circle.fill", size: 104)
            heading("You’re all set", "A few keys worth knowing, from your keymap.")
            VStack(spacing: 0) {
                shortcut("Command palette", action: "client.palette.toggle")
                Divider()
                shortcut("Switch session", action: "session.switch")
                Divider()
                shortcut("Split pane", action: "pane.split.auto")
            }
            .padding(.horizontal, 14).frame(width: 400)
            .background(.primary.opacity(0.025), in: RoundedRectangle(cornerRadius: 13))
            Button("Start Using Spot", action: finish)
                .buttonStyle(.borderedProminent).buttonBorderShape(.capsule).controlSize(.large)
        }
    }

    private func heading(_ title: String, _ subtitle: String, size: CGFloat = 26) -> some View {
        VStack(spacing: 9) {
            Text(title).font(.system(size: size, weight: .bold)).accessibilityAddTraits(.isHeader)
            Text(subtitle).font(.system(size: 15)).foregroundStyle(.secondary)
                .multilineTextAlignment(.center).frame(maxWidth: size > 26 ? 420 : nil)
        }
    }

    private func emblem(_ icon: String, size: CGFloat = 60) -> some View {
        Image(systemName: icon)
            .font(.system(size: size * 0.50, weight: .semibold))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(.linearGradient(colors: [.cyan, .blue, .purple, .orange], startPoint: .bottomLeading,
                                        endPoint: .topTrailing), in: RoundedRectangle(cornerRadius: size * 0.27))
            .accessibilityHidden(true)
    }

    private var navigation: some View {
        HStack(spacing: 10) {
            if let previous = step.previous {
                Button { step = previous } label: { Image(systemName: "arrow.left") }
                    .accessibilityLabel("Previous").buttonStyle(.bordered)
            }
            if let next = step.next {
                Button { step = next } label: {
                    Label("Continue", systemImage: "arrow.right").labelStyle(.titleAndIcon)
                }
                .buttonStyle(.borderedProminent).accessibilityLabel("Continue")
            }
        }
        .buttonBorderShape(.capsule).controlSize(step == .welcome ? .large : .regular)
    }

    private func choices<Value: Hashable>(_ title: String, _ values: [Value], selection: Binding<Value>,
                                          width: CGFloat = 74, label: @escaping (Value) -> String,
                                          icon: @escaping (Value) -> String) -> some View {
        VStack(alignment: .leading, spacing: 9) {
            Text(title).foregroundStyle(.secondary)
            HStack(spacing: 12) {
                ForEach(values, id: \.self) { value in
                    Button { selection.wrappedValue = value } label: {
                        VStack(spacing: 5) {
                            Image(systemName: icon(value)).font(.system(size: 28)).foregroundStyle(.white)
                                .frame(width: width, height: 68)
                                .background(.linearGradient(colors: [.cyan, .blue], startPoint: .topLeading,
                                                            endPoint: .bottomTrailing), in: RoundedRectangle(cornerRadius: 12))
                                .overlay {
                                    RoundedRectangle(cornerRadius: 12)
                                        .strokeBorder(Color.accentColor, lineWidth: selection.wrappedValue == value ? 3 : 0)
                                }
                            Text(label(value))
                        }
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(selection.wrappedValue == value ? .isSelected : [])
                }
            }
        }
        .font(.system(size: 12))
        .accessibilityElement(children: .contain).accessibilityLabel(title)
    }

    private func themeButton(_ theme: SettingsTheme) -> some View {
        let selected = theme.id == (scheme == .dark ? darkTheme : lightTheme)
        return Button {
            if scheme == .dark { darkTheme = theme.id } else { lightTheme = theme.id }
        } label: {
            VStack(spacing: 5) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Aa  ~/").font(.system(size: 17, weight: .semibold))
                        .foregroundStyle(Color(nsColor: SettingsTheme.color(theme.foreground)))
                    HStack(spacing: 1) {
                        ForEach(Array(theme.palette.enumerated()), id: \.offset) { _, color in
                            Circle().fill(Color(nsColor: SettingsTheme.color(color))).frame(width: 10, height: 10)
                        }
                    }
                }
                .frame(width: 112, height: 65)
                .background(Color(nsColor: SettingsTheme.color(theme.background)), in: RoundedRectangle(cornerRadius: 10))
                .overlay {
                    RoundedRectangle(cornerRadius: 10)
                        .strokeBorder(selected ? Color.accentColor : .secondary.opacity(0.2), lineWidth: selected ? 2 : 1)
                }
                Text(theme.name).font(.system(size: 11))
            }
        }
        .buttonStyle(.plain).accessibilityLabel("\(theme.name) theme")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func setupCard(_ title: String, icon: String, detail: String, button: String,
                           action: @escaping () -> Void) -> some View {
        VStack(spacing: 11) {
            Image(systemName: icon).font(.system(size: 29)).foregroundStyle(Color.accentColor).accessibilityHidden(true)
            Text(title).font(.system(size: 15, weight: .semibold))
            Text(detail).font(.system(size: 13)).foregroundStyle(.secondary)
                .multilineTextAlignment(.center).frame(height: 42)
            Button(button, action: action).buttonBorderShape(.capsule)
        }
        .frame(maxWidth: .infinity).padding(16)
    }

    private func shortcut(_ title: String, action: String) -> some View {
        HStack {
            Text(title)
            Spacer()
            if let shortcut = ActionCatalog.byAction[action]?.first {
                Text(ActionCatalog.display(ShortcutPreferences.chord(for: shortcut)))
                    .foregroundStyle(.secondary)
            }
        }
        .font(.system(size: 13)).frame(height: 44)
    }

}
