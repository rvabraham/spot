import ServiceManagement
import SwiftUI
import UniformTypeIdentifiers

enum AppIconVisibility: String, CaseIterable {
    case dockAndMenuBar = "Dock and menu bar"
    case dockOnly = "Dock only"
    case menuBarOnly = "Menu bar only"

    static let preference = "Workspace.appIconVisibility"

    var showsMenuBarIcon: Bool { self != .dockOnly }

    func activationPolicy(hasOpenWindows: Bool) -> NSApplication.ActivationPolicy {
        self == .menuBarOnly && !hasOpenWindows ? .accessory : .regular
    }
}

enum SpotAppIcon: String, CaseIterable {
    case system = "Default"
    case bright = "Bright"
    case twilight = "Twilight"
    case mono = "Mono"

    static let preference = "Spot.appIcon"

    func image(in bundle: Bundle = .main) -> NSImage? {
        return bundle.image(forResource: NSImage.Name("SpotIcon" + rawValue))
    }

    @MainActor func apply() {
        NSApp.applicationIconImage = image()
    }
}

private struct ActivityNotificationToggle: View {
    let event: ActivityNotificationEvent
    let channel: ActivityNotificationChannel
    @AppStorage private var enabled: Bool

    init(event: ActivityNotificationEvent, channel: ActivityNotificationChannel) {
        self.event = event
        self.channel = channel
        _enabled = AppStorage(wrappedValue: channel == .tabs, event.key(channel))
    }

    var body: some View {
        Toggle(channel.rawValue, isOn: $enabled)
            .font(.system(size: 11))
            .accessibilityLabel("\(event.rawValue.capitalized), \(channel.rawValue)")
    }
}

private struct ActivityNotificationStatusControls: View {
    let event: ActivityNotificationEvent
    let channels: [ActivityNotificationChannel]
    @AppStorage private var enabled: Bool

    init(event: ActivityNotificationEvent, channels: [ActivityNotificationChannel]) {
        self.event = event
        self.channels = channels
        _enabled = AppStorage(wrappedValue: true, event.enabledKey)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Toggle("Enable status", isOn: $enabled)
                .font(.system(size: 11))
            HStack {
                ForEach(channels, id: \.self) { channel in
                    ActivityNotificationToggle(event: event, channel: channel)
                }
            }
            .disabled(!enabled)
        }
        .padding(.bottom, 8)
    }
}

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

struct SettingsTheme: Identifiable, Codable {
    let id: String
    let name: String
    let background: UInt32
    let foreground: UInt32
    let palette: [UInt32]
    static let importedKey = "Workspace.importedTerminalThemes"

    static func imported(from data: Data) -> [Self] {
        ((try? JSONDecoder().decode([Self].self, from: data)) ?? []).filter(\.valid)
    }

    private var valid: Bool {
        !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
            (palette.count == 8 || palette.count == 16) &&
            ([background, foreground] + palette).allSatisfy { $0 <= 0xffffff }
    }

    var previewCursorAccent: UInt32 {
        switch id {
        case "buttercream-diner": palette[1]
        case "cathode-amber": palette[3]
        case "coastal-linen", "abyssal-trench", "basalt-shore": palette[6]
        default: palette[4]
        }
    }

    var previewPromptAccent: UInt32 {
        switch id {
        case "buttercream-diner": palette[3]
        case "abyssal-trench": palette[4]
        default: previewCursorAccent
        }
    }

    static func importing(_ data: Data) throws -> Self {
        struct FileTheme: Decodable {
            let name: String
            let background: UInt32
            let foreground: UInt32
            let palette: [UInt32]
        }
        let file = try JSONDecoder().decode(FileTheme.self, from: data)
        let theme = Self(UUID().uuidString, file.name, file.background, file.foreground, file.palette)
        guard theme.valid else { throw SpotError.message("Use a theme name, RGB colors, and 8 or 16 palette colors.") }
        return theme
    }

    init(_ id: String, _ name: String, _ background: UInt32, _ foreground: UInt32, _ palette: [UInt32]) {
        self.id = id
        self.name = name
        self.background = background
        self.foreground = foreground
        self.palette = palette
    }

    static let light = [
        Self("merino-light", "Merino Light", 0xffffff, 0x1f2328, [0x24292f, 0xcf222e, 0x116329, 0x9d5c00, 0x0969da, 0x8250df, 0x1b7c83, 0x6e7781]),
        Self("alpine-milk", "Alpine Milk", 0xfafafa, 0x333940, [0x333940, 0xc94f46, 0x4a9256, 0xb28422, 0x3d7cc9, 0x8a5fb0, 0x2e8fa0, 0xd7dade]),
        Self("buttercream-diner", "Buttercream Diner", 0xfbf3dd, 0x4d3f33, [0x4d3f33, 0xc8432f, 0x5c8a3c, 0xac7c14, 0x3f74a8, 0xa2538c, 0x38857a, 0xecdfc2]),
        Self("coastal-linen", "Coastal Linen", 0xfaf6ee, 0x3d4652, [0x3d4652, 0xc25547, 0x57904d, 0xac8125, 0x3a74ad, 0x91589a, 0x2f8fa6, 0xe3dccb]),
        Self("glacier-mint", "Glacier Mint", 0xeef9f6, 0x234741, [0x284541, 0xa94650, 0x287753, 0x8d661e, 0x276c9d, 0x78659a, 0x247e7f, 0xccdfd9]),
        Self("ivory-gallery", "Ivory Gallery", 0xfcf7ea, 0x443d31, [0x484237, 0xa34c3e, 0x647247, 0xa17b35, 0x466c86, 0x8b6189, 0x497d77, 0xe0d7c4]),
        Self("lavender-postcard", "Lavender Postcard", 0xf6effc, 0x483757, [0x493c56, 0xa74663, 0x567347, 0x8f712e, 0x536ab0, 0x8154aa, 0x407c87, 0xded0e6]),
        Self("newsprint-fog", "Newsprint Fog", 0xf2f1ed, 0x343639, [0x363739, 0xa8504c, 0x516b54, 0x8d713e, 0x4f6e85, 0x776384, 0x4e7778, 0xd3d2cb])
    ]
    static let dark = [
        Self("merino-dark", "Merino Dark", 0x0d1117, 0xe6edf3, [0x484f58, 0xff7b72, 0x3fb950, 0xd29922, 0x58a6ff, 0xbc8cff, 0x39c5cf, 0xb1bac4]),
        Self("abyssal-trench", "Abyssal Trench", 0x06101a, 0xb8cdd9, [0x0e1c29, 0xe26a6a, 0x52c79a, 0xd4b25e, 0x4a90c9, 0x9179c9, 0x3fbdc9, 0x9db4c2]),
        Self("basalt-shore", "Basalt Shore", 0x14181a, 0xc8d3d3, [0x1f2527, 0xdd7a72, 0x7cbfa0, 0xd2b071, 0x729fc0, 0xa68fc0, 0x66c2b5, 0xa9b7b7]),
        Self("cathode-amber", "Cathode Amber", 0x140f08, 0xf0c88a, [0x241a0e, 0xe8763f, 0xb8a83f, 0xffb642, 0xc98d4f, 0xcf8a62, 0xd4a852, 0xcfa972]),
        Self("charcoal-atelier", "Charcoal Atelier", 0x19191d, 0xe2dce5, [0x37343e, 0xe9818d, 0x9bb987, 0xe5b77b, 0x8cafe0, 0xc09cce, 0x83c4c4, 0xc7c1cd]),
        Self("cinder-peak", "Cinder Peak", 0x201818, 0xf1d7ce, [0x403033, 0xf28277, 0xa5bb85, 0xe9b975, 0x90aed2, 0xc792b7, 0x83bbaf, 0xd9bdb8]),
        Self("cobalt-foundry", "Cobalt Foundry", 0x101829, 0xd3e4fb, [0x23364e, 0xf08597, 0x84bd9c, 0xefbe75, 0x7eaef2, 0xb39bea, 0x78c9dc, 0xbdcce3]),
        Self("ember-hollow", "Ember Hollow", 0x201511, 0xf6d7c1, [0x3a2824, 0xe77a62, 0xb4ba79, 0xefae67, 0x8da7c8, 0xd391b9, 0x86b8af, 0xd7b7a5])
    ]
    static var merinoDarkBackground: NSColor { color(dark[0].background) }

    static func color(_ rgb: UInt32) -> NSColor {
        NSColor(srgbRed: CGFloat((rgb >> 16) & 255) / 255, green: CGFloat((rgb >> 8) & 255) / 255,
                blue: CGFloat(rgb & 255) / 255, alpha: 1)
    }
}

struct AboutWindowAnchor: NSViewRepresentable {
    let workspaceFrame: CGRect?

    func makeNSView(context: Context) -> AnchorView { AnchorView() }

    func updateNSView(_ view: AnchorView, context: Context) {
        view.workspaceFrame = workspaceFrame
    }

    static func topLeft(in workspace: CGRect, on screen: CGRect, windowWidth: CGFloat) -> CGPoint {
        CGPoint(x: screen.midX - windowWidth / 2, y: workspace.maxY - 80)
    }

    final class AnchorView: NSView {
        var workspaceFrame: CGRect?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            DispatchQueue.main.async { [weak self] in
                guard let window = self?.window, let frame = self?.workspaceFrame,
                      let screen = NSScreen.screens.first(where: { $0.frame.contains(CGPoint(x: frame.midX, y: frame.midY)) })
                        ?? window.screen else { return }
                window.setFrameTopLeftPoint(AboutWindowAnchor.topLeft(in: frame, on: screen.frame,
                                                                      windowWidth: window.frame.width))
            }
        }
    }
}

private struct NotificationDisclosureStyle: DisclosureGroupStyle {
    func makeBody(configuration: Configuration) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                configuration.isExpanded.toggle()
            } label: {
                HStack {
                    configuration.label
                    Spacer(minLength: 8)
                    Image(systemName: configuration.isExpanded ? "chevron.down" : "chevron.right")
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                }
                .frame(minHeight: 32)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(configuration.isExpanded ? "Expanded" : "Collapsed")
            .offset(y: 1)
            .padding(.vertical, 6)

            if configuration.isExpanded {
                configuration.content
            }
        }
    }
}

struct SettingsPopUpPicker: NSViewRepresentable {
    let title: String
    let choices: [(String, String)]
    @Binding var selection: String
    var symbols: [String: String] = [:]
    var separatorBefore: String? = nil
    @Environment(\.isEnabled) private var isEnabled

    func makeNSView(context: Context) -> NSPopUpButton {
        let button = SettingsPopUpButton(frame: .zero, pullsDown: false)
        button.isBordered = false
        button.font = .systemFont(ofSize: 13)
        setItems(on: button)
        button.setAccessibilityLabel(title)
        button.target = context.coordinator
        button.action = #selector(Coordinator.select(_:))
        return button
    }

    func updateNSView(_ button: NSPopUpButton, context: Context) {
        context.coordinator.selection = $selection
        context.coordinator.values = choices.map(\.1)
        let titles = choices.map(\.0)
        if button.itemArray.filter({ !$0.isSeparatorItem }).map(\.title) != titles {
            setItems(on: button)
        }
        let items = button.itemArray.filter { !$0.isSeparatorItem }
        if let index = choices.firstIndex(where: { $0.1 == selection }), items.indices.contains(index) {
            button.select(items[index])
        } else {
            button.select(items.first)
        }
        button.isEnabled = isEnabled
    }

    private func setItems(on button: NSPopUpButton) {
        button.removeAllItems()
        for choice in choices {
            if choice.1 == separatorBefore { button.menu?.addItem(.separator()) }
            button.addItem(withTitle: choice.0)
            guard let item = button.lastItem else { continue }
            if let symbol = symbols[choice.1] {
                item.image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)
            }
        }
    }

    func makeCoordinator() -> Coordinator {
        Coordinator(selection: $selection, values: choices.map(\.1))
    }

    final class Coordinator: NSObject {
        var selection: Binding<String>
        var values: [String]

        init(selection: Binding<String>, values: [String]) {
            self.selection = selection
            self.values = values
        }

        @objc func select(_ sender: NSPopUpButton) {
            guard let item = sender.selectedItem,
                  let index = sender.itemArray.filter({ !$0.isSeparatorItem }).firstIndex(of: item) else { return }
            guard values.indices.contains(index) else { return }
            selection.wrappedValue = values[index]
        }
    }
}

private final class SettingsPopUpButton: NSPopUpButton {
    override func accessibilityValue() -> Any? { titleOfSelectedItem }
}

struct SettingsFieldPrompt: ViewModifier {
    let title: String
    let color: Color
    let isEmpty: Bool

    func body(content: Content) -> some View {
        content.overlay(alignment: .leading) {
            if isEmpty {
                Text(title)
                    .foregroundStyle(color)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
        }
    }
}

struct SettingsSegmentedPicker<Value: Equatable>: NSViewRepresentable {
    let title: String
    let options: [(label: String, value: Value, width: CGFloat, symbol: String?)]
    @Binding var selection: Value
    var segmentImage: ((Value) -> NSImage)? = nil
    @Environment(\.isEnabled) private var isEnabled

    func makeNSView(context: Context) -> NSSegmentedControl {
        let control = NSSegmentedControl(labels: options.map(\.label), trackingMode: .selectOne,
                                         target: context.coordinator, action: #selector(Coordinator.select(_:)))
        control.controlSize = .large
        control.segmentStyle = .rounded
        for (index, option) in options.enumerated() {
            control.setWidth(option.width, forSegment: index)
            let image = segmentImage?(option.value)
                ?? option.symbol.flatMap { NSImage(systemSymbolName: $0, accessibilityDescription: nil) }
            control.setImage(image, forSegment: index)
        }
        control.setAccessibilityLabel(title)
        return control
    }

    func updateNSView(_ control: NSSegmentedControl, context: Context) {
        context.coordinator.picker = self
        control.selectedSegment = options.firstIndex(where: { $0.value == selection }) ?? 0
        control.isEnabled = isEnabled
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView control: NSSegmentedControl, context: Context) -> CGSize? {
        CGSize(width: control.intrinsicContentSize.width, height: 28)
    }

    func makeCoordinator() -> Coordinator { Coordinator(picker: self) }

    final class Coordinator: NSObject {
        var picker: SettingsSegmentedPicker

        init(picker: SettingsSegmentedPicker) { self.picker = picker }

        @objc func select(_ control: NSSegmentedControl) {
            guard picker.options.indices.contains(control.selectedSegment) else { return }
            picker.selection = picker.options[control.selectedSegment].value
        }
    }
}

extension SettingsSegmentedPicker where Value == String {
    init(title: String, comfortableValue: String, selection: Binding<String>) {
        self.init(title: title, options: [
            ("Comfortable", comfortableValue, 116, "rectangle.grid.2x2"),
            ("Compact", "compact", 95, "rectangle.split.2x2")
        ], selection: selection)
    }
}

private struct SettingsReorderAccessibility: NSViewRepresentable {
    let title: String
    let moveUp: (() -> Void)?
    let moveDown: (() -> Void)?

    func makeNSView(context: Context) -> RemoteHostReorderHandle {
        RemoteHostReorderHandle(frame: .zero)
    }

    func updateNSView(_ view: RemoteHostReorderHandle, context: Context) {
        view.setAccessibilityLabel(title)
        let actions = [("Move Up", moveUp), ("Move Down", moveDown)].compactMap { name, move -> NSAccessibilityCustomAction? in
            guard let move else { return nil }
            return NSAccessibilityCustomAction(name: name, handler: {
                move()
                return true
            })
        }
        view.setAccessibilityCustomActions(actions)
    }
}

final class RemoteHostReorderHandle: NSView {
    override init(frame: NSRect) {
        super.init(frame: frame)
        setAccessibilityElement(true)
        setAccessibilityRole(.handle)
    }

    required init?(coder: NSCoder) { nil }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }
}

private struct SettingsWindowTitle: NSViewRepresentable {
    let destination: SettingsDestination
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @AppStorage(WorkspacePreference.animationStyle) private var animationStyle = WorkspaceAnimationStyle.snappy

    func makeNSView(context: Context) -> SettingsWindowTitleView { SettingsWindowTitleView() }

    func updateNSView(_ view: SettingsWindowTitleView, context: Context) {
        view.destination = destination
        view.animationBehavior = animationStyle.effective(reduceMotion: reduceMotion).settingsWindowAnimation
    }
}

final class SettingsWindowTitleView: NSView {
    var destination = SettingsDestination.general {
        didSet { updateTitle() }
    }
    var animationBehavior = NSWindow.AnimationBehavior.default {
        didSet { updateWindow() }
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        NotificationCenter.default.removeObserver(self, name: NSWindow.didUpdateNotification, object: nil)
        if let window {
            window.isOpaque = false
            window.backgroundColor = .clear
            NotificationCenter.default.addObserver(self, selector: #selector(windowDidUpdate),
                                                   name: NSWindow.didUpdateNotification, object: window)
        }
        updateWindow()
        positionTrafficLights()
    }

    @objc private func windowDidUpdate(_ notification: Notification) {
        positionTrafficLights()
    }

    private func positionTrafficLights() {
        guard let window, !window.styleMask.contains(.fullScreen) else { return }
        let buttons: [NSWindow.ButtonType] = [.closeButton, .miniaturizeButton, .zoomButton]
        for (index, type) in buttons.enumerated() {
            guard let button = window.standardWindowButton(type), let parent = button.superview else { continue }
            let x = 19 + 23 * CGFloat(index)
            let top = window.frame.height - 19
            let y = parent.isFlipped ? top : top - button.frame.height
            let origin = parent.convert(NSPoint(x: x, y: y), from: nil)
            if button.frame.origin != origin { button.setFrameOrigin(origin) }
        }
    }

    private func updateTitle() {
        window?.title = "Settings - \(destination.rawValue)"
    }

    private func updateWindow() {
        updateTitle()
        window?.animationBehavior = animationBehavior
    }
}

enum SettingsDestination: String, CaseIterable {
    case server = "Server"
    case general = "General"
    case remoteHosts = "Remote Hosts"
    case appearance = "Interface"
    case themes = "Themes"
    case fontSize = "Terminal"
    case shortcuts = "Shortcuts"
    case integrations = "Integrations"
    case notifications = "Notifications"
    case developer = "Developer"
    case advancedFont = "Advanced Font Settings"
    case customizePanes = "Panes"
    case customizeQuickTerminal = "Quick Terminal"
    case customizeTabs = "Tabs"

    var parent: SettingsDestination? {
        switch self {
        case .advancedFont: .fontSize
        case .customizePanes, .customizeQuickTerminal, .customizeTabs: .appearance
        default: nil
        }
    }

    var captureName: String {
        switch self {
        case .advancedFont: "advanced-font"
        case .customizePanes: "customize-panes"
        case .customizeQuickTerminal: "customize-quick-terminal"
        case .customizeTabs: "customize-tabs"
        default: rawValue.lowercased().replacingOccurrences(of: " ", with: "-")
        }
    }

    var systemImage: String {
        switch self {
        case .server: "server.rack"
        case .general: "gearshape"
        case .remoteHosts: "globe"
        case .appearance: "macwindow"
        case .themes: "paintpalette"
        case .fontSize: "terminal"
        case .shortcuts: "keyboard"
        case .integrations: "puzzlepiece.extension.fill"
        case .notifications: "bell"
        case .developer: "hammer"
        case .advancedFont: "textformat"
        case .customizePanes: "rectangle.split.2x1"
        case .customizeQuickTerminal: "macwindow"
        case .customizeTabs: "rectangle.on.rectangle"
        }
    }

    var searchTerms: String {
        switch self {
        case .server: "Tailscale Server Version Pair Status"
        case .remoteHosts: "SSH Add Edit Host"
        case .appearance: "Color scheme Animation Style Padding X Padding Y Focus follows mouse"
        case .fontSize: "Typography Font size"
        case .notifications: "Program Activity Show activity in tabs Include idle processes"
        case .developer: "Debugging API"
        default: ""
        }
    }
}

enum ServerChannelSelection: Hashable {
    case bundled
    case download(ServerHelperCatalog.Channel)

    static let options: [Self] = [.bundled] + ServerHelperCatalog.Channel.allCases.reversed().map(Self.download)

    var title: String {
        switch self {
        case .bundled: "Bundled"
        case let .download(channel): channel.rawValue.capitalized
        }
    }
}

struct LocalServerStatus {
    let pid: Int
    let apiRevision: Int
    let version: String?
    let startedAt: Date?

    init(pid: Int, apiRevision: Int, version: String?, startedAt: String?) {
        self.pid = pid
        self.apiRevision = apiRevision
        self.version = version.flatMap { $0.isEmpty || $0 == "fixture" ? nil : $0 }
        self.startedAt = startedAt.flatMap {
            (try? Date($0, strategy: .iso8601)) ??
            (try? Date($0, strategy: .iso8601.time(includingFractionalSeconds: true)))
        }
    }

    var compatibilityLabel: String? {
        apiRevision == ControlConnection.apiRevision ? "Fully compatible with the current app version" : nil
    }

    func uptime(at now: Date) -> String? {
        guard let startedAt else { return nil }
        let elapsed = max(0, now.timeIntervalSince(startedAt))
        let formatter = DateComponentsFormatter()
        formatter.unitsStyle = .abbreviated
        formatter.allowedUnits = elapsed < 60 ? [.second] : [.day, .hour, .minute]
        formatter.maximumUnitCount = 2
        return formatter.string(from: elapsed.rounded(.down))
    }
}

enum WorkspacePreference {
    static let paddingX = "Workspace.terminalPaddingX"
    static let terminalFontName = "Workspace.terminalFontName"
    static let paddingY = "Workspace.terminalPaddingY"
    static let focusFollowsMouse = "Workspace.focusFollowsMouse"
    static let showsIdleActivity = "Workspace.showsIdleProgramsInActivity"
    static let showsTabActivity = "Workspace.showsProgramStatusInTabs"
    static let showsIdleActivityDefault = true
    static let showsTabActivityDefault = true
    static let interfaceStyle = "Workspace.interfaceStyle"
    static let animationStyle = "Workspace.animationStyle"
    static let undoCloseSeconds = "Workspace.undoCloseSeconds"
    static let vimListMotions = "Workspace.vimListMotions"
    static let trackpadGestures = "Workspace.trackpadGestures"
    static let undoCloseTimes = [0, 2, 15, 30, 60, 120, 300, 600]

    static func undoCloseArguments(_ defaults: UserDefaults) -> [String: Any] {
        let seconds = defaults.object(forKey: undoCloseSeconds) as? Int ?? 60
        return ["undoable": seconds > 0, "undo_hold_seconds": seconds]
    }
    static let toolbarBehavior = "Workspace.toolbarBehavior"
    static let toolbarPlacement = "Workspace.toolbarPlacement"
    static let sidebarTextSize = "Workspace.sidebarTextPointSize"
    static let preserveSidebarWindowWidth = "Workspace.preservesWindowWidthOnSidebarToggle"
    static let sidebarSwipe = "Workspace.sidebarSwipe"
    static let terminalPaddingColor = "Workspace.terminalPaddingColor"
    static let tintsPanesWithProgramBackground = "Workspace.tintsPanesWithProgramBackground"
    static let cursorShader = "Workspace.cursorShader"
    static let cursorThickness = "Workspace.cursorThickness"
    static let roundCursor = "Workspace.roundCursor"
    static let smoothCursorMovement = "Workspace.smoothCursorMovement"
    static let smoothTerminalResizing = "Workspace.smoothTerminalResizing"
    static let smoothTerminalScrolling = "Workspace.smoothTerminalScrolling"
    static let terminalCopyOnSelection = "Workspace.terminalCopyOnSelection"
    static let terminalAnimateCopy = "Workspace.terminalAnimateCopy"
    static let terminalSelectionForeground = "Workspace.terminalSelectionForeground"
    static let terminalSelectionBackground = "Workspace.terminalSelectionBackground"
    static let terminalRoundSelection = "Workspace.terminalRoundSelection"
    static let defaultTerminalFolder = "Workspace.defaultTerminalFolder"
    static let keySequenceHints = "Workspace.terminalKeySequenceHints"
    static let recentTerminalPaths = "Workspace.showRecentTerminalPaths"
    static let cursorShadersEnabled = "Workspace.cursorShadersEnabled"
    static let prefersGeneratedTitles = "Workspace.prefersGeneratedTitles"
    static let darkTheme = "Workspace.darkThemeID"
    static let lightTheme = "Workspace.lightThemeID"
    static let terminalDisplayP3 = "Workspace.terminalDisplayP3"
    static let terminalMinimumContrast = "Workspace.terminalMinimumContrast"
    static let terminalForceThemePalette = "Workspace.terminalForceThemePalette"
    static let characterSpacing = "Workspace.terminalCharacterSpacing"
    static let characterSpacingUnit = "Workspace.terminalCharacterSpacingUnit"
    static let terminalLigatures = "Workspace.terminalAllowsLigatures"
    static let terminalBold = "Workspace.terminalUsesBoldFace"
    static let terminalItalic = "Workspace.terminalUsesItalicFace"
    static let terminalSmoothing = "Workspace.terminalFontSmoothing"
    static let terminalBoldFace = "Workspace.terminalBoldFaceStyle"
    static let terminalItalicFace = "Workspace.terminalItalicFaceStyle"
    static let terminalBoldItalicFace = "Workspace.terminalBoldItalicFaceStyle"
    static let terminalBaseItalic = "Workspace.terminalBaseItalic"
    static let terminalLineHeight = "Workspace.terminalLineHeight"
    static let showWindowAtLaunch = "Workspace.showWindowAtLaunch"
    static let clientLabel = "Workspace.clientLabel"
    static let terminalFallbacks = "Workspace.terminalFallbackFontNames"
    static let paneBorder = "Workspace.showsActivePaneBorder"
    static let paneBorderColor = "Workspace.activePaneBorderColor"
    static let paneBorderOpacity = "Workspace.activePaneBorderOpacity"
    static let paneBorderTransition = "Workspace.activePaneBorderTransition"
    static let paneDensity = "Workspace.paneDensity"
    static let paneHeaderVisibility = "Workspace.paneHeaderVisibility"
    static let showsPaneHeaders = "Workspace.showsPaneHeaders"
    static let inactiveContent = "Workspace.inactivePaneContentOpacity"
    static let inactiveSurface = "Workspace.inactivePaneSurfaceOpacity"
    static let fillTabs = "Workspace.tabsFillAvailableSpace"
    static let tabIconCount = "Workspace.tabIconCount"
    static let tabIconColor = "Workspace.tabIconColorMode"
    static let shellIconTheme = "Workspace.shellIconTheme"
    static let lastTabCloseBehavior = "Workspace.lastTabCloseBehavior"
}

enum SettingsInterfaceStyle: String, CaseIterable {
    case classic = ""
    case glass = "blendTheme"
    case untintedGlass = "modern"

    var isGlass: Bool { self != .classic }
    var tintsWithTheme: Bool { self != .untintedGlass }

    static func glassStyle(tinted: Bool) -> Self { tinted ? .glass : .untintedGlass }
}

enum WorkspaceAnimationStyle: String, CaseIterable {
    case snappy, natural, off

    func effective(reduceMotion: Bool) -> Self { reduceMotion ? .off : self }

    var sidebarAnimation: Animation? {
        switch self {
        case .snappy: .interpolatingSpring(mass: 1, stiffness: 1000, damping: 63.246)
        case .natural: .interpolatingSpring(mass: 1, stiffness: 340, damping: 31.346)
        case .off: nil
        }
    }

    var noticeEntryAnimation: Animation? {
        self == .off ? nil : .linear(duration: 0.1 / 0.9)
    }

    var settingsWindowAnimation: NSWindow.AnimationBehavior {
        self == .off ? .none : .default
    }
}

enum PaneHeaderBehavior: String, CaseIterable {
    case always = ""
    case onHover
    case hidden

    init(visible: Bool, preference: String) {
        self = visible ? .always : preference == Self.onHover.rawValue ? .onHover : .hidden
    }

    var title: String {
        switch self {
        case .always: "Always show"
        case .onHover: "Show on hover"
        case .hidden: "Hidden"
        }
    }
}

enum WorkspaceToolbarPlacement: String, CaseIterable {
    case above, left, right, below

    var actionID: String { "client.setting.interface.toolbar.layout.\(rawValue)" }
    var actionTitle: String {
        switch self {
        case .above: "Tabs Above"
        case .left: "Tabs on the Left"
        case .right: "Tabs on the Right"
        case .below: "Tabs Below"
        }
    }

    var vertical: Bool { self == .left || self == .right }
    var precedesContent: Bool { self == .above || self == .left }
    var alignment: Alignment {
        switch self {
        case .above: .top
        case .left: .leading
        case .right: .trailing
        case .below: .bottom
        }
    }
}

enum SidebarSwipe: String, CaseIterable {
    case swipe, optionSwipe, off

    var actionValue: String { self == .optionSwipe ? "option_swipe" : rawValue }

    var title: String {
        switch self {
        case .swipe: "Swipe"
        case .optionSwipe: "Option-swipe"
        case .off: "Off"
        }
    }

    func matches(option: Bool) -> Bool {
        switch self {
        case .swipe: !option
        case .optionSwipe: option
        case .off: false
        }
    }
}

enum SidebarTypography {
    static let range = 9...20

    static func systemPointSize(_ defaults: UserDefaults = .standard) -> Double {
        systemPointSize(mode: defaults.integer(forKey: "NSTableViewDefaultSizeMode"))
    }

    static func systemPointSize(mode: Int) -> Double {
        switch mode {
        case 1: 11
        case 3: 15
        default: 13
        }
    }

    static func pointSize(_ override: Double, system: Double) -> Double {
        override == 0 ? system : min(Double(range.upperBound), max(Double(range.lowerBound), override))
    }
}

enum PaneHighlightColor: String, CaseIterable {
    case accent, red, blue, green, yellow, cyan, magenta, text

    var title: String { rawValue.capitalized }

    func color(in theme: SettingsTheme) -> Color {
        let rgb: UInt32
        switch self {
        case .accent: return .accentColor
        case .red: rgb = theme.palette[1]
        case .blue: rgb = theme.palette[4]
        case .green: rgb = theme.palette[2]
        case .yellow: rgb = theme.palette[3]
        case .cyan: rgb = theme.palette[6]
        case .magenta: rgb = theme.palette[5]
        case .text: rgb = theme.foreground
        }
        return Color(nsColor: SettingsTheme.color(rgb))
    }
}

enum PaneHighlightTransition: String, CaseIterable {
    case fade, move, off

    var animation: Animation? { self == .off ? nil : .easeInOut(duration: 0.18) }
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

enum TerminalCursorBlinkSpeed: String, CaseIterable {
    case off, slow, normal, fast, custom

    init?(rawValue: String) {
        guard let speed = Self.allCases.first(where: { $0.rawValue == rawValue.lowercased() }) else { return nil }
        self = speed
    }

    static let preferenceKey = "Workspace.terminalCursorBlinkSpeed"
    static let intervalKey = "Workspace.terminalCursorBlinkIntervalMilliseconds"
    static let defaultInterval = 500
    static let intervalRange = 0...2000
    static let intervalStep = 50
}

enum GlobalShortcutSettings {
    static func titles(matching query: String) -> [String] {
        ActionCatalog.actions.filter {
            ($0.id == "client.visibility.toggle" || $0.id == "client.quick_terminal.toggle")
                && (query.isEmpty || $0.title.localizedCaseInsensitiveContains(query))
        }.map(\.title)
    }
}

struct SpotSettingsView: View {
    @Binding var destination: SettingsDestination
    @Binding var appearance: SpotAppearance
    @Binding var fontSize: Double
    @ObservedObject var remoteHosts: RemoteHosts
    var serverStatus: LocalServerStatus? = nil
    var retryRemoteHost: ((SSHRemoteHost) -> Void)? = nil
    var useBundledServer: (() -> Void)? = nil
    var serverStartupFailure: String? = nil
    var updateServerChannel: ((ServerHelperCatalog.Channel) -> Void)? = nil
    var serverUpdateFailure: String? = nil
    var stopServer: (() -> Void)? = nil
    var startServer: (() -> Void)? = nil
    var setClientLabel: ((String, @escaping (Result<Void, Error>) -> Void) -> Void)? = nil
    var copyVersionInfo: (() -> Void)? = nil
    var appUpdates: AppUpdates? = nil
    var deliverTailscaleNotification: ((TailscaleNotification, String) -> Void)? = nil
    var showPairing: Binding<Bool> = .constant(false)
    var showServerChannel: Binding<Bool> = .constant(false)
    var requestPairing: DevicePairingRequest = { _, complete in
        complete(.failure(SpotError.message("Spot Server is unavailable.")))
    }
    var pairingContext: () -> PairingJoinContext? = { nil }
    var connectPairedHost: (SSHRemoteHost) -> Void = { _ in }
    @State private var appUpdateAutomationVisible = false
    @State private var loginItemEnabled = SMAppService.mainApp.status == .enabled
    @State private var loginItemMessage: String?
    @AppStorage(WorkspacePreference.showWindowAtLaunch) private var showWindowAtLaunch = true
    @AppStorage(SpotAppIcon.preference) private var appIcon: SpotAppIcon = .system
    @AppStorage(AppIconVisibility.preference) private var appIconVisibility = AppIconVisibility.dockAndMenuBar.rawValue
    @AppStorage(WorkspacePreference.clientLabel) private var clientLabel = ""
    @State private var clientLabelDraft: String?
    @State private var clientLabelMessage: String?
    @State private var hostEditor: RemoteHosts.Draft?
    @GestureState private var remoteHostDropTarget: UUID?
    @State private var showServerDetails = false
    @State private var showTailscaleSetup = false
    @State private var tailscaleCLI: TailscaleCLI?
    @State private var tailscaleStatus: TailscaleCLI.Status?
    @State private var tailscaleBusy = false
    @State private var tailscaleError: String?
    @State private var lastTailscaleNotification: TailscaleNotification?
    @State private var confirmBundledServer = false
    @State private var confirmStopServer = false
    @State private var confirmServerChannel: ServerHelperCatalog.Channel?
    @State private var pendingServerChannel: ServerChannelSelection?
    @State private var submittedServerChannel: ServerChannelSelection?
    @AppStorage("rex.developer-mode-enabled") private var developerMode = false
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var search = ""
    @State private var shortcutSearch = ""
    @State private var recordingShortcut: DefaultShortcut?
    private static let quickTerminalBinding = DefaultShortcut(chord: "", action: "client.quick_terminal.toggle", evidence: "")
    @AppStorage(QuickTerminalShortcut.preferenceKey) private var quickShortcut = Data()
    @AppStorage(QuickTerminal.hostKey) private var quickHost = ""
    @AppStorage(QuickTerminal.hideOnBlurKey) private var quickHideOnBlur = true
    @State private var shortcutMonitor: Any?
    @State private var shortcutConflict = false
    @AppStorage(SSHAgentChoice.preferenceKey) private var sshAgent = SSHAgentChoice.system
    @AppStorage(SSHAgentChoice.socketPreferenceKey) private var sshAgentSocket = ""
    @State private var sshAgentStatus: SSHAgentStatus?
    @State private var sshAgentStatusRefresh = 0
    @State private var history: [SettingsDestination] = []
    @State private var forward: [SettingsDestination] = []
    @AppStorage(WorkspacePreference.paddingX) private var paddingX = 8.0
    @AppStorage(WorkspacePreference.terminalFontName) private var terminalFontName = TerminalFontOptions.defaultFace
    @AppStorage(TerminalOptionKey.preferenceKey) private var terminalOptionKey = TerminalOptionKey.automatic
    @AppStorage(ShellStartupCommand.preferenceKey) private var shellStartupCommand = ""
    @AppStorage(WorkspacePreference.terminalBaseItalic) private var baseItalic = false
    @AppStorage(WorkspacePreference.terminalLineHeight) private var lineHeight = 100.0
    @AppStorage(WorkspacePreference.paddingY) private var paddingY = 8.0
    @AppStorage(WorkspacePreference.focusFollowsMouse) private var focusFollowsMouse = false
    @AppStorage(WorkspacePreference.showsIdleActivity) private var showsIdle = WorkspacePreference.showsIdleActivityDefault
    @AppStorage(WorkspacePreference.showsTabActivity) private var showsInTabs = WorkspacePreference.showsTabActivityDefault
    @AppStorage(NotificationPreference.position) private var noticePosition = NoticePosition.topRight
    @AppStorage(NotificationPreference.terminalAlerts) private var terminalAlerts = true
    @AppStorage(NotificationPreference.animateBlockedTabs) private var animateBlockedTabs = true
    @AppStorage(TailscaleNotification.signIn.preferenceKey) private var tailscaleSignInAlerts = true
    @AppStorage(TailscaleNotification.deviceApproval.preferenceKey) private var tailscaleApprovalAlerts = true
    @AppStorage(TailscaleNotification.failure.preferenceKey) private var tailscaleFailureAlerts = true
    @AppStorage(NotificationPreference.activityAlerts) private var activityAlerts = true
    @AppStorage(NotificationPreference.badge) private var notificationBadge = true
    @AppStorage(NotificationPreference.sound) private var notificationSound = true
    @AppStorage(NotificationPreference.volume) private var notificationVolume = NotificationPreference.defaultVolume
    @AppStorage(TerminalCursorShape.preferenceKey) private var cursorShape = TerminalCursorShape.block
    @AppStorage(TerminalCursorShape.forcePreferenceKey) private var forceCursorShape = false
    @AppStorage(TerminalCursorBlinkSpeed.preferenceKey) private var cursorBlinkSpeed = TerminalCursorBlinkSpeed.normal
    @AppStorage(TerminalCursorBlinkSpeed.intervalKey) private var cursorBlinkInterval = TerminalCursorBlinkSpeed.defaultInterval
    @AppStorage(WorkspacePreference.cursorThickness) private var cursorThickness = 1.0
    @AppStorage(WorkspacePreference.roundCursor) private var roundCursor = false
    @AppStorage(WorkspacePreference.smoothCursorMovement) private var smoothCursorMovement = false
    @State private var cursorPreviewColumn = 0
    @AppStorage(WorkspacePreference.smoothTerminalResizing) private var smoothTerminalResizing = true
    @AppStorage(WorkspacePreference.smoothTerminalScrolling) private var smoothTerminalScrolling = false
    @AppStorage(WorkspacePreference.terminalCopyOnSelection) private var terminalCopyOnSelection = false
    @AppStorage(WorkspacePreference.terminalAnimateCopy) private var terminalAnimateCopy = true
    @AppStorage(WorkspacePreference.terminalSelectionForeground) private var terminalSelectionForeground = TerminalSelectionColor.theme.rawValue
    @AppStorage(WorkspacePreference.terminalSelectionBackground) private var terminalSelectionBackground = TerminalSelectionColor.theme.rawValue
    @AppStorage(WorkspacePreference.terminalRoundSelection) private var terminalRoundSelection = true
    @AppStorage(TerminalPermission.clipboardReadKey) private var clipboardRead = TerminalPermission.ask.rawValue
    @AppStorage(TerminalPermission.openLinksKey) private var openAppLinks = TerminalPermission.ask.rawValue
    @AppStorage(WorkspacePreference.defaultTerminalFolder) private var defaultTerminalFolder = ""
    @AppStorage(WorkspacePreference.keySequenceHints) private var keySequenceHints = true
    @AppStorage(WorkspacePreference.recentTerminalPaths) private var recentTerminalPaths = true
    @AppStorage(WorkspacePreference.prefersGeneratedTitles) private var prefersGeneratedTitles = true
    @AppStorage(WorkspacePreference.interfaceStyle) private var interfaceStyle = SettingsInterfaceStyle.classic
    @AppStorage(WorkspacePreference.sidebarTextSize) private var sidebarTextSize = 0.0
    @AppStorage(WorkspacePreference.preserveSidebarWindowWidth) private var preserveSidebarWindowWidth = true
    @AppStorage(WorkspacePreference.sidebarSwipe) private var sidebarSwipe = SidebarSwipe.swipe.rawValue
    @AppStorage(WorkspacePreference.animationStyle) private var animationStyle = WorkspaceAnimationStyle.snappy
    @AppStorage(WorkspacePreference.toolbarBehavior) private var toolbarBehavior = ""
    @AppStorage(WorkspacePreference.undoCloseSeconds) private var undoCloseSeconds = 60
    @AppStorage(WorkspacePreference.vimListMotions) private var vimListMotions = false
    @AppStorage(WorkspacePreference.trackpadGestures) private var trackpadGestures = true
    @AppStorage(WorkspacePreference.toolbarPlacement) private var toolbarPlacement = WorkspaceToolbarPlacement.above
    @AppStorage(WorkspacePreference.terminalPaddingColor) private var paddingColor = ""
    @AppStorage(WorkspacePreference.tintsPanesWithProgramBackground) private var tintPaneHeader = true
    @AppStorage(WorkspacePreference.cursorShader) private var cursorShader = ""
    @AppStorage(WorkspacePreference.cursorShadersEnabled) private var cursorShadersEnabled = false
    @AppStorage(WorkspacePreference.darkTheme) private var darkTheme = "merino-dark"
    @AppStorage(SettingsTheme.importedKey) private var importedThemes = Data()
    @State private var importingTheme = false
    @State private var creatingTheme = false
    @State private var newThemeIsDark = false
    @State private var newThemeName = ""
    @State private var themeImportError: String?
    @AppStorage(WorkspacePreference.lightTheme) private var lightTheme = "merino-light"
    @AppStorage("Workspace.darkUsesExtendedThemePalette") private var darkExtendedPalette = true
    @AppStorage("Workspace.lightUsesExtendedThemePalette") private var lightExtendedPalette = true
    @AppStorage(WorkspacePreference.terminalDisplayP3) private var terminalDisplayP3 = false
    @AppStorage(WorkspacePreference.terminalMinimumContrast) private var terminalMinimumContrast = true
    @AppStorage(WorkspacePreference.terminalForceThemePalette) private var terminalForceThemePalette = false
    @AppStorage(TerminalBoldBrightMode.preferenceKey) private var terminalBoldBrightMode = ""
    @AppStorage(TerminalBoldBrightMode.legacyPreferenceKey) private var legacyBoldBright = false
    @AppStorage(WorkspacePreference.characterSpacing) private var characterSpacing = "0"
    @AppStorage(WorkspacePreference.characterSpacingUnit) private var characterSpacingUnit = TerminalCharacterSpacingUnit.pixels
    @AppStorage(WorkspacePreference.terminalLigatures) private var ligatures = true
    @AppStorage(WorkspacePreference.terminalBold) private var bold = true
    @AppStorage(WorkspacePreference.terminalItalic) private var italic = true
    @AppStorage(WorkspacePreference.terminalSmoothing) private var fontSmoothing = false
    @AppStorage(WorkspacePreference.terminalBoldFace) private var boldFace = ""
    @AppStorage(WorkspacePreference.terminalItalicFace) private var italicFace = ""
    @AppStorage(WorkspacePreference.terminalBoldItalicFace) private var boldItalicFace = ""
    @State private var fallbackFonts: [String] = []
    @GestureState private var fallbackFontDropIndex: Int?
    @State private var addingFallbackFont = false
    @AppStorage(WorkspacePreference.paneBorder) private var activePaneBorder = false
    @AppStorage(WorkspacePreference.paneBorderColor) private var paneBorderColor = PaneHighlightColor.accent.rawValue
    @AppStorage(WorkspacePreference.paneBorderOpacity) private var paneBorderOpacity = 1.0
    @AppStorage(WorkspacePreference.paneBorderTransition) private var paneBorderTransition = PaneHighlightTransition.fade.rawValue
    @AppStorage(WorkspacePreference.paneDensity) private var paneDensity = "comfortable"
    @AppStorage(WorkspacePreference.showsPaneHeaders) private var showsPaneHeaders = true
    @AppStorage(WorkspacePreference.paneHeaderVisibility) private var paneHeaderVisibility = ""
    @AppStorage(WorkspacePreference.inactiveContent) private var inactiveContent = 0.7
    @AppStorage(WorkspacePreference.inactiveSurface) private var inactiveSurface = 0.7
    @AppStorage("Workspace.balancesSplitsOnCreation") private var autobalance = true
    @AppStorage("Workspace.floatingTaskbarCorner") private var floatingCorner = "bottomRight"
    @AppStorage(WorkspacePreference.fillTabs) private var fillTabs = false
    @AppStorage(WorkspacePreference.tabIconCount) private var tabIconCount = 3
    @AppStorage(WorkspacePreference.tabIconColor) private var tabIconColor = ""
    @AppStorage(WorkspacePreference.shellIconTheme) private var shellIconTheme = ""
    @AppStorage(WorkspacePreference.lastTabCloseBehavior) private var lastTabClose = ""
    @AppStorage(QuickTerminal.displayKey) private var quickDisplay = ""
    @AppStorage(QuickTerminal.toolbarKey) private var quickToolbar = ""
    @AppStorage(QuickTerminal.hideDuringSharingKey) private var quickHideSharing = false
    @AppStorage(QuickTerminal.pinKey) private var quickPin = ""
    @AppStorage(QuickTerminal.widthKey) private var quickWidth = 0
    @AppStorage(QuickTerminal.heightKey) private var quickHeight = 0
    @AppStorage(QuickTerminal.styleKey) private var quickStyle = ""
    @AppStorage(QuickTerminal.paneDensityKey) private var quickDensity = ""
    @AppStorage(QuickTerminal.transparencyKey) private var quickTransparency = 40
    @State private var integrationEnabled = false
    @State private var integrationBusy = false
    @State private var integrationError: String?

    private var background: Color { color(dark: (9, 13, 19), light: (249, 249, 249)) }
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
                if destination == .shortcuts {
                    searchField("Filter Shortcuts…", text: $shortcutSearch, outlined: true)
                        .padding(.horizontal, 20)
                        .padding(.top, 20)
                        .padding(.bottom, 12)
                }
                ScrollView {
                    VStack(alignment: .leading, spacing: 30) { detail }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 20)
                        .padding(.top, destination == .shortcuts ? 4 : 20)
                        .padding(.bottom, 20)
                }
                .id(destination)
            }
        }
        .frame(minWidth: 640, minHeight: 460)
        .background(background)
        .clipShape(RoundedRectangle(cornerRadius: 28, style: .circular))
        .background {
            SettingsWindowTitle(destination: destination)
                .accessibilityHidden(true)
        }
        .alert("Use Bundled Server?", isPresented: $confirmBundledServer) {
            Button("Cancel", role: .cancel) {}
            Button("Use Bundled Server", role: .destructive) { useBundledServer?() }
        } message: {
            Text("Restarting the server will stop running processes.")
        }
        .alert("Stop Spot Server?", isPresented: $confirmStopServer) {
            Button("Cancel", role: .cancel) {}
            Button("Stop Server", role: .destructive) { stopServer?() }
        } message: {
            Text("Stopping the server will stop running processes in all local sessions.")
        }
        .sheet(isPresented: showServerChannel, onDismiss: {
            switch submittedServerChannel {
            case .bundled: confirmBundledServer = true
            case let .download(channel): confirmServerChannel = channel
            case nil: break
            }
            pendingServerChannel = nil
            submittedServerChannel = nil
        }) {
            VStack(spacing: 0) {
                card {
                    HStack {
                        VStack(alignment: .leading, spacing: 3) {
                            Text("Server Channel").font(.system(size: 13, weight: .medium))
                            Text("Choose which server build to use.").font(.caption).foregroundStyle(.secondary)
                        }
                        Spacer()
                        Picker("Server Channel", selection: $pendingServerChannel) {
                            Text("Select…").tag(nil as ServerChannelSelection?)
                            ForEach(ServerChannelSelection.options, id: \.self) { option in
                                Text(option.title).tag(Optional(option))
                                    .disabled(option == .bundled && (!showBundledServerManagement || serverStatus == nil))
                            }
                        }
                        .labelsHidden()
                        .frame(width: 98)
                    }
                    .frame(minHeight: 45)
                }
                .padding(20)
                Divider()
                Button("Done") {
                    submittedServerChannel = pendingServerChannel
                    showServerChannel.wrappedValue = false
                }
                    .keyboardShortcut(.defaultAction)
                    .frame(maxWidth: .infinity, alignment: .trailing)
                    .padding(16)
            }
            .frame(width: 480)
        }
        .sheet(isPresented: $showTailscaleSetup) {
            TailscaleSetupSheet(cli: tailscaleCLI, status: tailscaleStatus, busy: tailscaleBusy,
                               error: tailscaleError, refresh: refreshTailscale, signIn: signInToTailscale)
        }
        .sheet(isPresented: showPairing) {
            DevicePairingSheet(request: requestPairing)
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            if destination == .server || showPairing.wrappedValue { refreshTailscale() }
        }
        .task(id: destination) {
            if destination == .server { refreshTailscale() }
        }
        .sheet(item: $hostEditor) { draft in
            RemoteHostEditor(draft: draft, hosts: remoteHosts, pairingContext: pairingContext, connectPairedHost: connectPairedHost)
        }
        .sheet(isPresented: Binding(
            get: { recordingShortcut != nil },
            set: { if !$0 { recordingShortcut = nil } }
        )) {
            VStack(spacing: 12) {
                Text("Press a shortcut").font(.headline)
                Text(shortcutConflict ? "That shortcut is already assigned." : "Press a key with Command, Control, or Option.")
                Button("Cancel", role: .cancel) { recordingShortcut = nil }
            }
            .padding(24)
            .onAppear {
                shortcutConflict = false
                shortcutMonitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
                    guard let shortcut = recordingShortcut, event.window?.isSheet == true else { return event }
                    if event.keyCode == 53 {
                        recordingShortcut = nil
                        return nil
                    }
                    guard !event.modifierFlags.intersection([.command, .control, .option]).isEmpty,
                          let chord = ActionCatalog.chord(event) else { return nil }
                    if shortcut.action == Self.quickTerminalBinding.action {
                        if ShortcutPreferences.bindings(for: chord).isEmpty,
                           let binding = QuickTerminalShortcut(keyCode: event.keyCode, flags: event.modifierFlags, chord: chord),
                           let data = try? JSONEncoder().encode(binding) {
                            quickShortcut = data
                            recordingShortcut = nil
                        } else {
                            shortcutConflict = true
                        }
                    } else if QuickTerminalShortcut.decode(quickShortcut)?.chord != chord,
                              ShortcutPreferences.record(chord, for: shortcut) {
                        recordingShortcut = nil
                    } else {
                        shortcutConflict = true
                    }
                    return nil
                }
            }
            .onDisappear {
                if let shortcutMonitor { NSEvent.removeMonitor(shortcutMonitor) }
                shortcutMonitor = nil
            }
        }
        .sheet(item: $remoteHosts.selectedFailure) { failure in
            VStack(alignment: .leading, spacing: 16) {
                Label("Couldn’t Connect to \(failure.host.title)", systemImage: "exclamationmark.triangle")
                    .font(.headline)
                Text("Host Details").font(.subheadline.bold())
                LabeledContent("URL", value: failure.host.addressText).textSelection(.enabled)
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
                        search.isEmpty ? page.parent == nil : "\(page.rawValue) \(page.searchTerms)".localizedCaseInsensitiveContains(search)
                    }, id: \.self) { page in
                        if search.isEmpty && [.general, .appearance, .fontSize, .developer].contains(page) {
                            Spacer().frame(height: 12)
                        }
                        Button {
                            navigate(to: page)
                        } label: {
                            HStack(spacing: 8) {
                                sidebarIcon(page)
                                VStack(alignment: .leading, spacing: 0) {
                                    Text(page.rawValue)
                                        .font(.system(size: 13, weight: isSelected(page) ? .semibold : .regular))
                                        .offset(y: page == .server && serverStatus != nil ? -1 : 0)
                                    if page == .server, serverStatus != nil {
                                        Text("Running").font(.system(size: 10)).foregroundStyle(settingsFootnoteColor)
                                    }
                                }
                                Spacer()
                            }
                            .padding(.horizontal, 10)
                            .frame(height: page == .server ? 42 : 30)
                            .offset(y: 1)
                            .background(isSelected(page) ? Color.primary.opacity(0.06) : .clear,
                                        in: RoundedRectangle(cornerRadius: 8))
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(isSelected(page) ? .isSelected : [])
                    }
                }
                .padding(.horizontal, 10)
            }
            .scrollIndicators(.hidden)
            .accessibilityLabel("Settings categories")
        }
        .frame(width: 207)
        .background(sidebarColor, in: RoundedRectangle(cornerRadius: 17))
        .overlay {
            if scheme == .dark {
                RoundedRectangle(cornerRadius: 17).strokeBorder(color(dark: (36, 45, 59), light: (255, 255, 255)))
                    .allowsHitTesting(false)
            }
        }
        .padding(.leading, 8)
        .padding(.vertical, 8)
    }

    private var header: some View {
        HStack(spacing: 12) {
            HStack(spacing: 0) {
                Button {
                    if let page = history.popLast() { forward.append(destination); destination = page }
                } label: {
                    Image(systemName: "chevron.left").font(.system(size: 13, weight: .medium))
                        .frame(width: 37, height: 36).contentShape(Rectangle())
                }
                    .disabled(history.isEmpty).accessibilityLabel("Back")
                Divider().frame(height: 18)
                Button {
                    if let page = forward.popLast() { history.append(destination); destination = page }
                } label: {
                    Image(systemName: "chevron.right").font(.system(size: 13, weight: .medium))
                        .frame(width: 36, height: 36).contentShape(Rectangle())
                }
                    .disabled(forward.isEmpty).accessibilityLabel("Forward")
            }
            .buttonStyle(.plain)
            .background(color(dark: (19, 22, 26), light: (252, 252, 252)), in: Capsule())
            .overlay { Capsule().strokeBorder(color(dark: (39, 45, 52), light: (255, 255, 255))).allowsHitTesting(false) }
            Text(destination.rawValue).font(.system(size: 15, weight: .semibold))
                .offset(y: -1)
                .accessibilityAddTraits(.isHeader)
            Spacer()
        }
        .padding(.leading, 8)
        .padding(.top, 8)
    }

    private var serverDetailsButton: some View {
        Button { showServerDetails.toggle() } label: {
            Image(systemName: "info.circle").font(.system(size: 11))
        }
            .buttonStyle(.plain)
            .accessibilityLabel("Server details")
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

    private var bundledServerButton: some View {
        Button("Use Bundled Server") { confirmBundledServer = true }
            .disabled(serverStatus == nil && serverStartupFailure == nil)
    }

    private var showBundledServerManagement: Bool {
        useBundledServer != nil && serverStartupFailure == nil
    }

    private func openTailscaleSetup() {
        showTailscaleSetup = true
        refreshTailscale()
    }

    private func refreshTailscale() {
        guard !tailscaleBusy else { return }
        tailscaleError = nil
        tailscaleCLI = TailscaleCLI.detect()
        guard let cli = tailscaleCLI else {
            tailscaleStatus = nil
            lastTailscaleNotification = nil
            return
        }
        tailscaleBusy = true
        Task { @MainActor in
            defer { tailscaleBusy = false }
            do {
                let status = try await Task.detached { try cli.status() }.value
                updateTailscaleStatus(status)
            } catch {
                tailscaleStatus = nil
                let message = "Open Tailscale on this Mac, then try again."
                tailscaleError = message
                notifyTailscale(.failure, message)
            }
        }
    }

    private func signInToTailscale(_ options: TailscaleCLI.Options) {
        guard let cli = tailscaleCLI, !tailscaleBusy, tailscaleStatus?.isRunning != true else { return }
        let arguments: [String]
        do {
            arguments = try options.arguments()
        } catch {
            tailscaleError = error.localizedDescription
            return
        }
        tailscaleBusy = true
        tailscaleError = nil
        Task { @MainActor in
            defer { tailscaleBusy = false }
            do {
                let status = try await Task.detached { try cli.signIn(arguments: arguments) }.value
                updateTailscaleStatus(status)
                if status.notification == .deviceApproval {
                    tailscaleError = "Ask a tailnet admin to approve this device."
                } else if !status.isRunning {
                    if let url = status.signInURL(controlServer: options.controlURL), NSWorkspace.shared.open(url) {
                        tailscaleError = "Complete sign-in in your browser, then return to Spot."
                    } else {
                        tailscaleError = "Open Tailscale to finish signing in."
                    }
                }
            } catch {
                let message = "Tailscale couldn’t connect. Open Tailscale to check its status and try again."
                tailscaleError = message
                notifyTailscale(.failure, message)
            }
        }
    }

    private func updateTailscaleStatus(_ status: TailscaleCLI.Status) {
        tailscaleStatus = status
        switch status.notification {
        case .signIn: notifyTailscale(.signIn, "Sign in to Tailscale to reconnect this Mac.")
        case .deviceApproval: notifyTailscale(.deviceApproval, "Ask a tailnet admin to approve this device.")
        case .failure, nil: lastTailscaleNotification = nil
        }
    }

    private func notifyTailscale(_ event: TailscaleNotification, _ message: String) {
        guard event.isEnabled(), lastTailscaleNotification != event else { return }
        lastTailscaleNotification = event
        deliverTailscaleNotification?(event, message)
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
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        Text("Spot Server").font(.system(size: 13, weight: .semibold))
                            .foregroundStyle(settingsPrimaryLabelColor)
                        HStack(spacing: 6) {
                            Group {
                                if startServer != nil {
                                    Text("Stopped")
                                } else if let serverStatus {
                                    TimelineView(.periodic(from: .now, by: 1)) { context in
                                        if let uptime = serverStatus.uptime(at: context.date) {
                                            Text("Running for \(uptime)")
                                        } else {
                                            Text("Running")
                                        }
                                    }
                                } else {
                                    Text("Not connected")
                                }
                            }
                            .font(.caption)
                            if serverStatus != nil { serverDetailsButton }
                        }
                        .foregroundStyle(settingsSecondaryLabelColor)
                    }
                    Spacer()
                    if serverStartupFailure != nil, useBundledServer != nil {
                        bundledServerButton
                    } else if let startServer {
                        Button("Start Server", action: startServer).buttonBorderShape(.capsule)
                    } else {
                        Button(role: .destructive) { confirmStopServer = true } label: {
                            Text("Stop Server…").padding(.horizontal, -2)
                        }
                            .buttonBorderShape(.capsule)
                            .foregroundStyle(.red)
                            .disabled(stopServer == nil)
                    }
                }
                .frame(minHeight: 56)
                .padding(.leading, 2)
            }
            section("Pair from Another Device") {
                card {
                    HStack {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(tailscaleStatus?.isRunning == true ? "Tailscale Connected" : "Set Up Required")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(settingsPrimaryLabelColor)
                            Text(tailscaleStatus?.isRunning == true
                                 ? "This doesn’t publish Spot Server to your tailnet."
                                 : "Sign in to Tailscale to get a remote address.")
                                .font(.system(size: 11)).foregroundStyle(settingsSecondaryLabelColor)
                        }
                        Spacer()
                        Button { showPairing.wrappedValue = true } label: {
                            Label(tailscaleStatus?.isRunning == true ? "Pair…" : "Set Up…", systemImage: "qrcode")
                                .foregroundStyle(serverActionForeground)
                                .padding(.horizontal, -2)
                        }
                            .buttonStyle(.borderedProminent)
                            .buttonBorderShape(.capsule)
                            .tint(serverActionTint)
                            .accessibilityLabel("Pair Device")
                    }
                    .frame(maxWidth: .infinity, minHeight: 45, alignment: .leading)
                }
            }
            section("Server Version") {
                card {
                    HStack {
                        VStack(alignment: .leading, spacing: 3) {
                            Text("Installed").font(.system(size: 13)).foregroundStyle(settingsPrimaryLabelColor)
                            Text("Bundled with Spot.").foregroundStyle(settingsSecondaryLabelColor)
                            Button("What’s new") {
                                NSWorkspace.shared.open(URL(string: "https://github.com/rvabraham/spot/releases")!)
                            }
                            .buttonStyle(.plain)
                            .foregroundStyle(Color.accentColor)
                            .font(.system(size: 12))
                        }
                        .font(.system(size: 11))
                        Spacer(minLength: 12)
                        VStack(alignment: .trailing, spacing: 3) {
                            Text(serverStatus.map { $0.version ?? "Unknown version" } ?? "Not connected")
                                .font(.system(size: 13))
                            if let compatibility = serverStatus?.compatibilityLabel {
                                Text(compatibility).font(.system(size: 11))
                            }
                        }
                        .foregroundStyle(settingsSecondaryLabelColor)
                        if updateServerChannel != nil {
                            Button {
                                showServerChannel.wrappedValue = true
                            } label: {
                                Image(systemName: "info.circle").font(.system(size: 16)).frame(width: 17, height: 17)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Server Channel")
                            .help("Server Channel")
                            .confirmationDialog("Restart Spot Server?", isPresented: Binding(
                                get: { confirmServerChannel != nil },
                                set: { if !$0 { confirmServerChannel = nil } }
                            ), titleVisibility: .visible, presenting: confirmServerChannel) { channel in
                                Button("Update and Restart", role: .destructive) { updateServerChannel?(channel) }
                            } message: { _ in
                                Text("Restarting the server will stop running processes.")
                            }
                        }
                    }
                    .frame(minHeight: 63)
                }
            }
            section("Tailscale") {
                card {
                    HStack(spacing: 10) {
                        TailscaleBadge()
                        VStack(alignment: .leading, spacing: 3) {
                            Text(tailscaleStatus?.isRunning == true ? "Tailscale is connected" : "Sign in to Tailscale")
                                .font(.system(size: 13, weight: .semibold))
                                .foregroundStyle(settingsPrimaryLabelColor)
                            Text(tailscaleStatus?.isRunning == true
                                 ? tailscaleStatus?.address ?? "This Mac is on your tailnet."
                                 : "Access Spot securely from your other devices.")
                                .font(.system(size: 11)).foregroundStyle(settingsSecondaryLabelColor)
                        }
                        .accessibilityElement(children: .combine)
                        Spacer()
                        if tailscaleStatus?.isRunning == true {
                            Button("Refresh", action: refreshTailscale)
                                .buttonBorderShape(.capsule)
                                .disabled(tailscaleBusy)
                        } else {
                            Button(action: openTailscaleSetup) {
                                Text("Sign In").foregroundStyle(serverActionForeground).padding(.horizontal, -2)
                            }
                                .buttonStyle(.borderedProminent)
                                .buttonBorderShape(.capsule)
                                .tint(serverActionTint)
                                .accessibilityLabel("Sign in to Tailscale")
                        }
                    }
                    .frame(minHeight: 56)
                    .padding(.leading, 2)
                }
            }
            if serverUpdateFailure != nil || (showBundledServerManagement && updateServerChannel == nil) {
                section("Server Management") {
                    card {
                        if let serverUpdateFailure {
                            Text(serverUpdateFailure).font(.caption).foregroundStyle(.secondary)
                        }
                        if showBundledServerManagement && updateServerChannel == nil {
                            if serverUpdateFailure != nil { rule }
                            row("Bundled with Spot") {
                                bundledServerButton
                            }
                        }
                    }
                }
            }
        case .general:
            card {
                HStack(spacing: 10) {
                    Image(nsImage: NSApp.applicationIconImage)
                        .resizable().frame(width: 32, height: 32)
                        .accessibilityHidden(true)
                        .padding(.leading, 2)
                    VStack(alignment: .leading, spacing: 3) {
                        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
                        Text(version.map { "Spot \($0)" } ?? "Spot").font(.system(size: 13, weight: .semibold))
                            .foregroundStyle(settingsPrimaryLabelColor)
                        if let appUpdates {
                            let status = appUpdateStatus(appUpdates)
                            Text(status).font(.system(size: 11))
                                .foregroundStyle(settingsSecondaryLabelColor).help(status)
                        }
                    }
                    .accessibilityElement(children: .combine)
                    Spacer()
                    if let appUpdates {
                        appUpdateActions(appUpdates)
                    }
                }
                .frame(minHeight: 56)
                if let appUpdates {
                    rule
                    appUpdateSettings(appUpdates)
                }
            }
            section("Startup") {
                card {
                    toggleRow("Open Spot at login", value: Binding(get: { loginItemEnabled }, set: setLoginItem),
                              controlSize: .mini)
                    if let loginItemMessage {
                        Text(loginItemMessage).font(.caption).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading).padding(.bottom, 8)
                    }
                    rule
                    toggleRow("Show a window when Spot opens", value: $showWindowAtLaunch, controlSize: .mini)
                }
            }
            section("App Icon") {
                card {
                    ScrollView(.horizontal) {
                        HStack(alignment: .top, spacing: 25) {
                            VStack(alignment: .leading, spacing: 10) {
                                appIconHeading("Dynamic")
                                appIconButton(.system, width: 184)
                            }
                            .overlay(alignment: .topTrailing) {
                                Divider()
                                    .frame(height: 42)
                                    .offset(x: 13, y: 28)
                                    .accessibilityHidden(true)
                            }
                            .accessibilityElement(children: .contain)
                            VStack(alignment: .leading, spacing: 10) {
                                appIconHeading("Alternates")
                                HStack(spacing: 8) {
                                    ForEach(SpotAppIcon.allCases.filter { $0 != .system }, id: \.self) { icon in
                                        appIconButton(icon, width: 88)
                                    }
                                }
                            }
                            .padding(.trailing, 10)
                            .accessibilityElement(children: .contain)
                        }
                        .padding(.vertical, 5)
                        .padding(.horizontal, 15)
                        .padding(.bottom, 3)
                        .offset(y: 2)
                    }
                    .scrollIndicators(.hidden)
                    .frame(height: 121)
                    .padding(.horizontal, -10)
                    rule
                    menu("Show app icon", $appIconVisibility, AppIconVisibility.allCases.map { ($0.rawValue, $0.rawValue) },
                         roundIndicator: true, popupTitlePadding: 38)
                        .help("With Menu bar only, the Dock icon is hidden only while all Spot windows are closed.")
                }
            }
            section("Client Info") {
                card {
                    row("Client label") {
                        TextField("Client label", text: Binding(
                            get: { clientLabelDraft ?? clientLabel },
                            set: { clientLabelDraft = $0 }
                        ))
                        .labelsHidden()
                        .frame(width: 190)
                        .onSubmit(saveClientLabel)
                        Button("Apply", action: saveClientLabel)
                            .disabled(setClientLabel == nil || clientLabelDraft == nil)
                    }
                    if let clientLabelMessage {
                        Text(clientLabelMessage).font(.caption).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading).padding(.bottom, 8)
                    }
                    rule
                    row("Version info") {
                        if let build = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String {
                            Text("Build \(build)").foregroundStyle(.secondary)
                        }
                        Button("What’s new") {
                            NSWorkspace.shared.open(URL(string: "https://github.com/rvabraham/spot/releases")!)
                        }
                        Button("Copy Version Info") { copyVersionInfo?() }
                            .disabled(copyVersionInfo == nil)
                    }
                }
            }
        case .remoteHosts:
            if remoteHosts.hosts.isEmpty {
                card {
                    VStack(spacing: 8) {
                        Image(systemName: "globe").font(.system(size: 26)).foregroundStyle(.secondary)
                        Text("No Remote Hosts").font(.system(size: 15, weight: .bold))
                        Text("Add an SSH address\nto use its sessions in Spot.")
                            .font(.system(size: 13)).multilineTextAlignment(.center).foregroundStyle(.secondary)
                        Button("Add Remote Host…") { hostEditor = .init() }
                            .buttonBorderShape(.capsule)
                    }
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: 173)
                }
            } else {
                VStack(alignment: .trailing, spacing: 10) {
                    card {
                        ForEach(remoteHosts.hosts) { host in
                            if host.id != remoteHosts.hosts.first?.id {
                                rule.offset(y: 1)
                            }
                            settingsRemoteHostRow(host)
                        }
                    }
                    .coordinateSpace(name: "remoteHostRows")
                    Button { hostEditor = .init() } label: {
                        Text("Add Remote Host…").padding(.horizontal, -2)
                    }
                    .buttonBorderShape(.capsule)
                    .offset(y: 1)
                }
            }
            section("Install Spot on Other Devices") {
                card {
                    HStack(spacing: 0) {
                        VStack(spacing: 10) {
                            Image(systemName: "laptopcomputer.and.iphone").font(.system(size: 24))
                                .foregroundStyle(.secondary).offset(x: -2, y: -2).accessibilityHidden(true)
                            Text("Use on another device").font(.system(size: 13, weight: .semibold))
                            Button("Set Up…") { showPairing.wrappedValue = true }
                                .buttonBorderShape(.capsule)
                        }
                        .frame(maxWidth: .infinity)
                        Divider().frame(height: 98)
                        VStack(spacing: 10) {
                            HStack(spacing: 10) {
                                Image(systemName: "face.smiling.inverse")
                                Image(systemName: "terminal.fill")
                                Image(systemName: "square.grid.2x2.fill")
                            }
                            .font(.system(size: 24)).foregroundStyle(.secondary)
                            .offset(y: -1)
                            .accessibilityHidden(true)
                            Text("Set up a new server").font(.system(size: 13, weight: .semibold))
                            Button("Installation Guide") {
                                NSWorkspace.shared.open(URL(string: "https://github.com/rvabraham/spot/blob/main/docs/releases.md")!)
                            }
                            .buttonBorderShape(.capsule)
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .frame(minHeight: 130)
                }
            }
            section("SSH") {
                card {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("SSH agent").font(.system(size: 13))
                            Text("Where ssh finds keys for ssh:// hosts.").font(.caption).foregroundStyle(.secondary)
                        }
                        Spacer()
                        Picker("SSH agent", selection: $sshAgent) {
                            ForEach(SSHAgentChoice.allCases, id: \.self) { choice in
                                Text(choice.title).tag(choice)
                            }
                        }
                        .labelsHidden()
                        .frame(width: 93)
                    }
                    .frame(minHeight: 45)
                    if sshAgent == .custom {
                        rule
                        row("Socket path") {
                            TextField("Socket path", text: $sshAgentSocket, prompt: Text("/path/to/agent.sock"))
                                .labelsHidden().frame(width: 230)
                        }
                    }
                    rule
                    row("SSH agent status") {
                        Text(sshAgentStatus?.title ?? "Checking…").foregroundStyle(.secondary)
                        Button("Check Again") { sshAgentStatusRefresh += 1 }
                    }
                    .task(id: "\(sshAgent.rawValue):\(sshAgent == .custom ? sshAgentSocket : ""):\(sshAgentStatusRefresh)") {
                        sshAgentStatus = nil
                        do { try await Task.sleep(for: .milliseconds(200)) }
                        catch { return }
                        let status = await sshAgent.status(sshAgentSocket)
                        if !Task.isCancelled { sshAgentStatus = status }
                    }
                }
            }
        case .appearance:
            section("Appearance") {
                card {
                    HStack(alignment: .top, spacing: 16) {
                        VStack(alignment: .leading, spacing: 8) {
                            settingsControlHeading("Color scheme")
                                .accessibilityAddTraits(.isHeader)
                            HStack(alignment: .top, spacing: 12) {
                                ForEach(SpotAppearance.allCases, id: \.self, content: colorSchemeOption)
                            }
                        }
                        .accessibilityElement(children: .contain)
                        .accessibilityLabel("Color scheme")
                        Divider().frame(height: 106).padding(.leading, 2)
                        VStack(alignment: .leading, spacing: 8) {
                            settingsControlHeading("Interface style")
                                .accessibilityAddTraits(.isHeader)
                            HStack(alignment: .top, spacing: 12) {
                                appearanceOption("Classic", selected: !interfaceStyle.isGlass) {
                                    interfaceStyle = .classic
                                } preview: {
                                    Circle().fill(color(dark: (9, 14, 20), light: (249, 249, 249)))
                                        .frame(width: 40, height: 40)
                                }
                                appearanceOption("Glass", selected: interfaceStyle.isGlass,
                                                 labelOffset: interfaceStyle.isGlass ? 1 : 0) {
                                    interfaceStyle = .glass
                                } preview: {
                                    Circle().fill(LinearGradient(
                                        colors: [color(dark: (19, 26, 38), light: (225, 241, 251)),
                                                 color(dark: (19, 26, 38), light: (225, 236, 247))],
                                        startPoint: .top, endPoint: .bottom
                                    ))
                                        .overlay { Circle().strokeBorder(.primary.opacity(0.08)) }
                                        .frame(width: 40, height: 40)
                                }
                            }
                        }
                        .accessibilityElement(children: .contain)
                        .accessibilityLabel("Interface style")
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.leading, 5)
                    .padding(.top, 11)
                    .padding(.bottom, 8)
                    rule
                    row("Tint with theme") {
                        Toggle("Tint with theme", isOn: Binding(
                            get: { interfaceStyle.tintsWithTheme },
                            set: { interfaceStyle = .glassStyle(tinted: $0) }
                        ))
                        .labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(settingsControlTint)
                    }
                }
            }
            section("Toolbar") {
                card {
                    row("Toolbar layout", minHeight: 44) {
                        SettingsSegmentedPicker(title: "Toolbar layout",
                                                options: toolbarLayoutOptions, selection: $toolbarPlacement,
                                                segmentImage: toolbarLayoutImage)
                            .controlSize(.large)
                            .fixedSize()
                            .offset(x: 1)
                    }
                    rule
                    row("Toolbar behavior") {
                        roundPopUp("Toolbar behavior", $toolbarBehavior,
                                   [("Always show", ""), ("Show on hover", "onHover")], width: 115)
                    }
                    rule
                    settingsLink("Customize tabs", to: .customizeTabs)
                }
            }
            section("Panes") {
                card {
                    row("Pane style", minHeight: 44) {
                        SettingsSegmentedPicker(title: "Pane style", comfortableValue: "comfortable", selection: $paneDensity)
                            .controlSize(.large)
                            .fixedSize()
                            .offset(x: 1)
                    }
                    rule
                    menu("Pane header behavior", Binding(
                        get: { PaneHeaderBehavior(visible: showsPaneHeaders, preference: paneHeaderVisibility).rawValue },
                        set: {
                            paneHeaderVisibility = $0
                            showsPaneHeaders = $0 == PaneHeaderBehavior.always.rawValue
                        }
                    ), PaneHeaderBehavior.allCases.map { ($0.title, $0.rawValue) })
                    rule
                    settingsLink("Customize panes", to: .customizePanes)
                }
            }
            if toolbarPlacement.vertical {
                sidebarWindowSettings
            }
            section("Undo Close") {
                card {
                    row("Undo Close time limit", subtitle: "Closed programs keep running until the time is up, so Undo Close can bring them back. Off ends them at once.") {
                        let times = WorkspacePreference.undoCloseTimes
                        Slider(value: Binding(
                            get: { Double(times.firstIndex(of: undoCloseSeconds) ?? times.firstIndex(of: 60) ?? 0) },
                            set: { undoCloseSeconds = times[Int($0)] }
                        ), in: 0...Double(times.count - 1), step: 1) {
                            Text("Undo Close time limit")
                        }
                        .labelsHidden()
                        .accessibilityLabel("Undo Close time limit")
                        .frame(width: 160)
                        Text(undoCloseSeconds == 0 ? "Off" : undoCloseSeconds < 60
                             ? "\(undoCloseSeconds) sec" : "\(undoCloseSeconds / 60) min")
                            .monospacedDigit()
                            .frame(width: 43, alignment: .trailing)
                    }
                }
            }
            section("Keyboard and Trackpad") {
                card {
                    toggleRow("Vim motions in list search fields", value: $vimListMotions,
                              subtitle: "Use Control-J and Control-K to move through search results.")
                    rule
                    toggleRow("Use trackpad gestures", value: $trackpadGestures,
                              subtitle: "Swipe horizontally to switch tabs.")
                }
            }
            section("Animation") {
                card {
                    row("Animation style", minHeight: 44) {
                        SettingsSegmentedPicker(title: "Animation style",
                                                options: [("Snappy", .snappy, 62, nil),
                                                          ("Natural", .natural, 61, nil), ("Off", .off, 36, nil)],
                                                selection: Binding(
                            get: { animationStyle.effective(reduceMotion: reduceMotion) },
                            set: { animationStyle = $0 }
                        ))
                        .controlSize(.large)
                        .fixedSize()
                        .disabled(reduceMotion)
                    }
                    if reduceMotion {
                        Text("Animations are off because Reduce Motion is enabled in System Settings.")
                            .font(.caption).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.bottom, 8)
                    }
                }
            }
            section("Quick Terminal") {
                card {
                    row("Shortcut") { quickTerminalShortcutEditor }
                    rule
                    let choices = [("This Mac", "")] + remoteHosts.hosts.map { ($0.title, $0.id.uuidString) }
                    let host = Binding(
                        get: { QuickTerminal.selectedHost(quickHost, in: remoteHosts.hosts)?.id.uuidString ?? "" },
                        set: { quickHost = $0 }
                    )
                    row("Host") {
                        let title = choices.first { $0.1 == host.wrappedValue }?.0 ?? "This Mac"
                        let width = ceil((title as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 13)]).width)
                        roundPopUp("Host", host, choices, width: min(232, max(103, width + 48)))
                    }
                    rule
                    toggleRow("Close when focus is lost", value: $quickHideOnBlur,
                              subtitle: "Hide the quick terminal when you click another window. When off, it stays on top.",
                              minHeight: 45)
                    rule
                    settingsLink("Customize Quick Terminal", to: .customizeQuickTerminal)
                }
            }
            .padding(.top, -1)
        case .themes:
            let imported = SettingsTheme.imported(from: importedThemes)
            themeSection("Light Mode", choices: SettingsTheme.light + imported, selection: $lightTheme,
                         extended: $lightExtendedPalette, dark: false)
            themeSection("Dark Mode", choices: SettingsTheme.dark + imported, selection: $darkTheme,
                         extended: $darkExtendedPalette, dark: true)
                .alert(newThemeIsDark ? "New Dark Theme" : "New Light Theme", isPresented: $creatingTheme) {
                    TextField("Theme name", text: $newThemeName)
                    Button("Cancel", role: .cancel) {}
                    Button("Create", action: createTheme)
                        .disabled(newThemeName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            section("Import Theme") {
                card {
                    row("Import a terminal theme from a JSON file.", minHeight: 45) {
                        Button("Import") { importingTheme = true }.buttonBorderShape(.capsule)
                    }
                    if let themeImportError {
                        Text(themeImportError).font(.caption).foregroundStyle(.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading).padding(.bottom, 8)
                    }
                }
            }
            .fileImporter(isPresented: $importingTheme, allowedContentTypes: [.json], onCompletion: importTheme)
        case .fontSize:
            section("Typography") {
                card {
                    row("Terminal font") {
                        Text(TerminalFontOptions(fontName: terminalFontName).font(size: fontSize).familyName ?? "")
                            .font(.system(size: 12, design: .monospaced))
                        Menu("Choose…") {
                            ForEach(NSFontManager.shared.availableFontFamilies, id: \.self) { family in
                                terminalFontFamily(family)
                            }
                        }
                        .menuIndicator(.hidden)
                        .buttonBorderShape(.capsule)
                    }
                    rule
                    HStack(alignment: .top, spacing: 10) {
                        typographyControl("Font style") {
                            Picker("Font style", selection: $baseItalic) {
                                Text("Regular").tag(false)
                                Text("Italic").tag(true)
                            }
                            .labelsHidden().frame(width: 113, alignment: .leading)
                        }
                        .frame(width: 117)
                        Divider()
                        typographyControl("Font size") {
                            typographyNumber("Font size", value: Binding(
                                get: { Int(fontSize) }, set: { fontSize = Double($0) }
                            ), range: TerminalFontOptions.pointSizes, symbol: "textformat.size", unit: "pt", fieldWidth: 32)
                        }
                        .frame(width: 104)
                        Divider()
                        typographyControl("Weight") {
                            terminalFaceWeight
                        }
                        .frame(width: 85)
                        Divider()
                        typographyControl("Line height") {
                            typographyNumber("Line height adjustment in percent", value: Binding(
                                get: { Int(lineHeight) - 100 }, set: { lineHeight = Double($0 + 100) }
                            ), range: TerminalFontOptions.lineHeightAdjustments, step: TerminalFontOptions.lineHeightStep,
                               symbol: "line.3.horizontal", unit: "%", fieldWidth: 28)
                        }
                    }
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.top, 10)
                    .padding(.bottom, 10)
                    terminalSample(directory: "~/spot")
                        .padding(.horizontal, -4)
                        .padding(.bottom, 6)
                }
                card { settingsLink("Advanced font settings", to: .advancedFont) }
            }
            section("Colors") {
                card {
                    toggleRow("Use Display P3 color space", value: $terminalDisplayP3, controlSize: .mini)
                    rule
                    toggleRow("Improve text contrast", value: $terminalMinimumContrast,
                              subtitle: "Adjust unreadable text against its background.", subtitleSpacing: 4, controlSize: .mini)
                    rule
                    toggleRow("Force theme palette for text", value: $terminalForceThemePalette,
                              subtitle: "Map text colors to the nearest theme color.", subtitleSpacing: 4, controlSize: .mini)
                    rule
                    let title = "Bold text uses bright colors"
                    row(title) {
                        roundPopUp(title, Binding(
                            get: { TerminalBoldBrightMode(value: terminalBoldBrightMode, legacyEnabled: legacyBoldBright).rawValue },
                            set: { terminalBoldBrightMode = $0 }
                        ), TerminalBoldBrightMode.choices, width: 104)
                    }
                }
            }
            section("Cursor") {
                card {
                    cursorPreview
                    row("Cursor style") {
                        Picker("Cursor style", selection: $cursorShape) {
                            ForEach(TerminalCursorShape.allCases, id: \.self) { shape in
                                Text(shape.rawValue.capitalized).tag(shape)
                            }
                        }
                        .labelsHidden().pickerStyle(.segmented).controlSize(.large).frame(width: 209)
                    }
                    rule
                    row("Blink speed") {
                        roundPopUp("Blink speed", Binding(
                            get: { cursorBlinkSpeed.rawValue },
                            set: { if let speed = TerminalCursorBlinkSpeed(rawValue: $0) { cursorBlinkSpeed = speed } }
                        ), TerminalCursorBlinkSpeed.allCases.map { ($0.rawValue.capitalized, $0.rawValue) }, width: 92)
                    }
                    if cursorBlinkSpeed == .custom {
                        rule
                        row("Blink interval") {
                            typographyNumber("Blink interval", value: $cursorBlinkInterval,
                                             range: TerminalCursorBlinkSpeed.intervalRange, step: TerminalCursorBlinkSpeed.intervalStep,
                                             symbol: "timer", unit: "ms", fieldWidth: 38, rejectsOutOfRange: true)
                        }
                    }
                    rule
                    row("Adjust thickness") {
                        Slider(value: $cursorThickness, in: 0.5...4, step: 0.25) { Text("Adjust thickness") }
                            .labelsHidden().frame(width: 160)
                    }
                    rule
                    toggleRow("Rounded corners", value: $roundCursor)
                    rule
                    toggleRow("Smooth movement", value: $smoothCursorMovement)
                    rule
                    toggleRow("Force style", value: $forceCursorShape,
                              subtitle: "Ignore program requests to change cursor shape.")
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
            section("Keyboard") {
                card {
                    toggleRow("Show key sequence hints", value: $keySequenceHints)
                    rule
                    row("Option key") {
                        roundPopUp("Option key", Binding(
                            get: { terminalOptionKey.rawValue },
                            set: { if let mode = TerminalOptionKey(rawValue: $0) { terminalOptionKey = mode } }
                        ), TerminalOptionKey.allCases.map { ($0.title, $0.rawValue) }, width: 238)
                    }
                }
                terminalSettingsFootnote("Automatic sends Alt on U.S. layouts and types special keys elsewhere. Applies to all terminals on this Mac, including remote hosts.")
            }
            section("Scrolling") {
                card {
                    toggleRow("Smooth scrolling", value: $smoothTerminalScrolling)
                }
                terminalSettingsFootnote("Move through terminal history smoothly with a trackpad or Magic Mouse. Programs that handle scrolling themselves, and scrolling while Find is open, still move by whole lines.")
            }
            section("Resizing") {
                card {
                    toggleRow("Smooth terminal resizing", value: $smoothTerminalResizing,
                              subtitle: "Reflow text on the frame a pane changes size, without waiting for the server.")
                }
            }
            section("Selection") {
                card {
                    selectionPreview
                    toggleRow("Copy on selection", value: $terminalCopyOnSelection)
                    rule
                    toggleRow("Play animation on copy", value: $terminalAnimateCopy)
                    rule
                    row("Foreground") {
                        roundPopUp("Foreground", $terminalSelectionForeground, TerminalSelectionColor.choices, width: 90)
                    }
                    rule
                    row("Background") {
                        roundPopUp("Background", $terminalSelectionBackground, TerminalSelectionColor.choices, width: 90)
                    }
                    rule
                    toggleRow("Rounded corners", value: $terminalRoundSelection)
                }
            }
            section("Permissions") {
                card {
                    terminalPermissionRow("Clipboard read access", value: $clipboardRead,
                                          detail: "Allow lets programs in the focused pane, including remote programs, read clipboard text without asking.",
                                          detailWidth: 429)
                    rule
                    terminalPermissionRow("Links that open apps", value: $openAppLinks,
                                          detail: "Web, mail, and file links open directly. Other links, such as ssh://, launch the app registered for them, and any program in a terminal can print one.",
                                          detailWidth: 458)
                }
            }
            section("Integrated Path Browser") {
                card {
                    toggleRow("Show recently used paths", value: $recentTerminalPaths)
                }
                terminalSettingsFootnote("Insert Path types the path of a file or folder at the cursor. Recently used paths are shared by every session on the same host.")
            }
            section("Titles") {
                card {
                    toggleRow("Prefer generated titles", value: $prefersGeneratedTitles)
                }
                terminalSettingsFootnote("Show the running program and its directory instead of titles that shells set. Titles that programs set for themselves, and names you give tabs, still appear.")
            }
            section("New Sessions") {
                card {
                    row("Default folder") {
                        Button(defaultTerminalFolder.isEmpty ? "Home folder" : URL(fileURLWithPath: defaultTerminalFolder).lastPathComponent) {
                            let panel = NSOpenPanel()
                            panel.canChooseFiles = false
                            panel.canChooseDirectories = true
                            panel.prompt = "Choose"
                            if panel.runModal() == .OK, let url = panel.url { defaultTerminalFolder = url.path }
                        }
                        .accessibilityLabel("Default folder for new sessions")
                        if !defaultTerminalFolder.isEmpty {
                            Button("Reset") { defaultTerminalFolder = "" }
                                .accessibilityLabel("Reset default folder to home folder")
                        }
                    }
                }
                terminalSettingsFootnote("New tabs and splits start in the source pane’s folder. A folder that doesn’t exist on a host, such as a remote one, falls back to that host’s home folder.")
            }
            section("Shell") {
                card {
                    Text("Startup command")
                    TextEditor(text: $shellStartupCommand)
                        .font(.system(.body, design: .monospaced))
                        .frame(minHeight: 48)
                        .accessibilityLabel("Startup command")
                    Text("Executable and arguments. Use quotes to group arguments. Applies to new terminals on this Mac. Remote hosts use their own default shell.")
                        .font(.caption).foregroundStyle(.secondary)
                    if ShellStartupCommand.arguments(shellStartupCommand) == nil {
                        Text("Enter a valid executable and arguments. Until then, new terminals use the default shell.")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
        case .advancedFont: advancedFontSettings
        case .customizePanes: panesSettings
        case .customizeQuickTerminal: quickTerminalSettings
        case .customizeTabs: tabsSettings
        case .integrations: integrationsSettings
        case .shortcuts:
            Text("Shortcuts you set here override Spot’s defaults. Search for a key, such as cmd+k, to see what it does.")
                .font(.system(size: 10)).foregroundStyle(settingsFootnoteColor)
                .frame(minHeight: 28, alignment: .topLeading)
                .padding(.horizontal, 10).padding(.bottom, -2)
            let globalTitles = GlobalShortcutSettings.titles(matching: shortcutSearch)
            if !globalTitles.isEmpty {
                section("Global", titleWeight: .bold) {
                    VStack(alignment: .leading, spacing: 8) {
                        card {
                            ForEach(Array(globalTitles.enumerated()), id: \.element) { index, title in
                                if index > 0 {
                                    rule
                                }
                                row(title) {
                                    if title == "Toggle Quick Terminal" {
                                        quickTerminalShortcutEditor
                                    } else {
                                        Button("Record Shortcut") {}
                                            .buttonStyle(.plain)
                                            .frame(width: 160, height: 24)
                                            .background(color(dark: (29, 33, 39), light: (229, 230, 230)),
                                                        in: RoundedRectangle(cornerRadius: 5))
                                            .disabled(true)
                                            .accessibilityLabel("Record a shortcut for \(title)")
                                    }
                                }
                            }
                        }
                        Text("These shortcuts work from any app, even when Spot isn't in front.")
                            .font(.system(size: 10)).foregroundStyle(settingsFootnoteColor)
                            .padding(.horizontal, 10)
                    }
                }
            }
            ForEach(shortcutGroups, id: \.name) { group in
                section(group.name, titleWeight: .bold) {
                    card {
                        ForEach(Array(group.rows.enumerated()), id: \.offset) { index, entry in
                            if index > 0 {
                                rule
                            }
                            row(entry.title) {
                                let chord = ShortcutPreferences.chord(for: entry.binding)
                                Button(chord.isEmpty ? "Record Shortcut" : settingsShortcutDisplay(chord)) {
                                    recordingShortcut = entry.binding
                                }
                                    .buttonStyle(.plain)
                                    .font(.system(size: 13, weight: scheme == .light ? .medium : .semibold))
                                    .foregroundStyle(color(dark: (227, 231, 236), light: (31, 35, 40)))
                                    .frame(width: 160, height: 24)
                                    .background(color(dark: (63, 68, 74), light: (217, 217, 218)),
                                                in: RoundedRectangle(cornerRadius: 5))
                                    .accessibilityLabel(chord.isEmpty ? "Record a shortcut for \(entry.title)" :
                                        "Change the shortcut for \(entry.title)")
                            }
                        }
                    }
                }
            }
        case .notifications:
            section("In-App Notifications") {
                card {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Notification position").font(.system(size: 13))
                            Text("Displayed \(noticePosition.rawValue.lowercased())")
                                .font(.system(size: 11)).foregroundStyle(settingsSecondaryLabelColor)
                        }
                        Spacer()
                        Grid(horizontalSpacing: 0, verticalSpacing: 0) {
                            ForEach(0..<2) { row in
                                GridRow {
                                    ForEach(0..<3) { column in
                                        let position = NoticePosition.allCases[row * 3 + column]
                                        Button { noticePosition = position } label: {
                                            Capsule()
                                                .fill(noticePosition == position ? settingsControlTint : Color.primary.opacity(0.045))
                                                .overlay {
                                                    if noticePosition == position {
                                                        Image(systemName: "checkmark")
                                                            .font(.system(size: 7, weight: .semibold))
                                                            .foregroundStyle(scheme == .dark ? sidebarColor : .white)
                                                    }
                                                }
                                                .frame(width: 28, height: 14)
                                                .offset(x: CGFloat(column - 1) * 3,
                                                        y: row == 0 ? -7 : 6)
                                                .frame(width: 34, height: 27)
                                                .contentShape(Rectangle())
                                        }
                                        .buttonStyle(.plain)
                                        .accessibilityLabel(position.rawValue)
                                        .accessibilityAddTraits(noticePosition == position ? .isSelected : [])
                                    }
                                }
                            }
                        }
                        .frame(width: 112, height: 64)
                        .background(Color(nsColor: .controlBackgroundColor).opacity(0.52), in: RoundedRectangle(cornerRadius: 12))
                        .overlay { RoundedRectangle(cornerRadius: 12).strokeBorder(.primary.opacity(0.08)).allowsHitTesting(false) }
                        .accessibilityElement(children: .contain)
                        .accessibilityLabel("Notification position")
                    }
                    .frame(minHeight: 82)
                }
            }
            section("Program Activity", subtitle: "How status from processes and agents is handled", fixedSubtitleLine: true) {
                card {
                    VStack(spacing: 0) {
                        toggleRow("Show activity in tabs", value: $showsInTabs, controlSize: .mini)
                        rule
                        toggleRow("Show system notifications", value: $activityAlerts, controlSize: .mini)
                        rule
                        toggleRow("Badge Dock icon", value: $notificationBadge, controlSize: .mini)
                        rule
                        toggleRow("Play sounds", value: $notificationSound, controlSize: .mini)
                    }
                    .offset(y: 1)
                    rule
                    row("Sound volume", labelOffset: 1) {
                        HStack(spacing: 6) {
                            Button { notificationVolume = max(0, notificationVolume - 0.1) } label: {
                                Image(systemName: "speaker.fill").frame(width: 9)
                            }
                            .accessibilityLabel("Volume Lower")
                            .offset(y: 1)
                            Slider(value: $notificationVolume, in: 0...1, step: NotificationPreference.volumeStep)
                                .accessibilityLabel("Sound volume")
                                .help("Sets how loud the blocked, error, and done sounds play.")
                                .controlSize(.small)
                                .frame(width: 158)
                                .tint(settingsControlTint)
                            Button { notificationVolume = min(1, notificationVolume + 0.1) } label: {
                                Image(systemName: "speaker.wave.2.fill").font(.system(size: 14)).frame(width: 19)
                            }
                            .accessibilityLabel("Volume Higher")
                        }
                        .buttonStyle(.plain)
                        .disabled(!notificationSound)
                    }
                }
                .foregroundStyle(color(dark: (230, 237, 243), light: (31, 35, 40)))
                card {
                    ForEach(Array(ActivityNotificationEvent.allCases.enumerated()), id: \.element) { index, event in
                        if index > 0 { rule }
                        DisclosureGroup {
                            ActivityNotificationStatusControls(event: event, channels: notificationChannels(for: event))
                        } label: {
                            HStack(spacing: 12) {
                                Image(systemName: notificationIcon(for: event))
                                    .font(.system(size: 10)).foregroundStyle(.white)
                                    .frame(width: 24, height: 24)
                                    .background(notificationColor(for: event).gradient, in: Circle())
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(event.rawValue.capitalized).font(.system(size: 13))
                                    Text(notificationChannels(for: event).map(\.rawValue).joined(separator: ", "))
                                        .font(.system(size: 11)).foregroundStyle(settingsSecondaryLabelColor)
                                        .lineLimit(1)
                                }
                            }
                            .padding(.leading, 2)
                        }
                        .disclosureGroupStyle(NotificationDisclosureStyle())
                    }
                }
                card {
                    toggleRow("Include idle processes in activity", value: $showsIdle)
                    rule
                    toggleRow("Animate blocked tabs", value: $animateBlockedTabs,
                              subtitle: "Bounce the icon and scroll the message. The badge always shows.",
                              minHeight: 54, prominentSubtitle: true)
                }
            }
            section("System Notifications") {
                card {
                    toggleRow("Terminal notifications", value: $terminalAlerts,
                              subtitle: "Allow terminal programs to send system notifications.",
                              minHeight: 45, prominentSubtitle: true)
                    rule
                    toggleRow("Tailscale sign-in", value: $tailscaleSignInAlerts)
                    rule
                    toggleRow("Tailscale device approval", value: $tailscaleApprovalAlerts)
                    rule
                    toggleRow("Tailscale failures", value: $tailscaleFailureAlerts)
                }
            }
        case .developer:
            section("Developer") {
                card {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Developer Mode").font(.system(size: 13))
                            Text("Expose settings for development and debugging.")
                                .font(.system(size: 11)).foregroundStyle(.secondary)
                        }
                        Spacer(minLength: 12)
                        Toggle("Developer Mode", isOn: $developerMode)
                            .labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(settingsControlTint)
                    }
                    .frame(minHeight: 45)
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

    private func notificationChannels(for event: ActivityNotificationEvent) -> [ActivityNotificationChannel] {
        event == .working ? [.tabs] : ActivityNotificationChannel.allCases
    }

    private func notificationIcon(for event: ActivityNotificationEvent) -> String {
        switch event {
        case .working: "ellipsis"
        case .blocked: "hand.raised.fill"
        case .error: "exclamationmark"
        case .done: "checkmark"
        }
    }

    private func notificationColor(for event: ActivityNotificationEvent) -> Color {
        switch event {
        case .working: .blue
        case .blocked: .orange
        case .error: .red
        case .done: .green
        }
    }

    private func appIconHeading(_ title: String) -> some View {
        settingsControlHeading(title)
            .accessibilityAddTraits(.isHeader)
    }

    private func appIconButton(_ icon: SpotAppIcon, width: CGFloat) -> some View {
        let selected = icon == appIcon
        return Button {
            appIcon = icon
            icon.apply()
        } label: {
            VStack(spacing: 7) {
                HStack(spacing: 8) {
                    if icon == .system {
                        appIconPreview(.system)
                        appIconPreview(.twilight)
                        appIconPreview(.mono)
                    } else {
                        appIconPreview(icon)
                    }
                }
                .frame(width: width, height: 56)
                .background {
                    previewBackdrop(radius: 14, appIcon: true, wide: icon == .system)
                }
                .overlay { selectionOutline(selected, radius: 16, tint: previewSelectionTint, softened: true) }
                Group {
                    if icon == .system {
                        let name = Text("Spot").fontWeight(.semibold).foregroundStyle(.primary)
                        let description = Text("Default").foregroundStyle(settingsFootnoteColor)
                        Text("\(name) – \(description)")
                    } else {
                        Text(icon.rawValue).foregroundStyle(selected ? settingsPrimaryLabelColor : settingsSecondaryLabelColor)
                    }
                }
                .font(.caption)
            }
            .contentShape([.interaction, .accessibility], Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(icon == .system ? "Spot – Default" : icon.rawValue)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func appIconPreview(_ icon: SpotAppIcon) -> some View {
        Image(nsImage: icon.image() ?? NSApp.applicationIconImage)
            .resizable()
            .interpolation(.high)
            .frame(width: 44, height: 44)
    }

    private func appUpdateStatus(_ updates: AppUpdates) -> String {
        if !updates.configured { return "App updates are not configured for this build." }
        switch updates.state {
        case .failed(let error): return error
        case .idle, .current:
            if let date = updates.lastCheck {
                return "Last checked \(date.formatted(.relative(presentation: .named)))"
            }
            return updates.state.title
        default: return updates.state.title
        }
    }

    @ViewBuilder private func appUpdateActions(_ updates: AppUpdates) -> some View {
        switch updates.state {
        case .checking, .installing:
            ProgressView().controlSize(.small)
        case .downloading:
            if let progress = updates.progress {
                ProgressView(value: progress).frame(width: 92)
            } else {
                ProgressView().controlSize(.small)
            }
        case .available:
            Button("Download") { updates.install(download: true) }
            Button("Install and Relaunch") { updates.install() }
        case .ready:
            Button(updates.idleInstallRequested ? "Waiting for Idle…" : "Relaunch when Idle") {
                updates.install(whenIdle: true)
            }
            .disabled(updates.idleInstallRequested)
            Button("Install and Relaunch") { updates.install() }
        default:
            Button { updates.check(quiet: false) } label: {
                Text("Check Now").font(.system(size: 12))
            }
                .buttonBorderShape(.capsule)
                .disabled(!updates.canCheck)
        }
    }

    private func appUpdateSettings(_ updates: AppUpdates) -> some View {
        row("Update Channel", subtitle: updates.channel.detail, minHeight: 44, prominentSubtitle: true) {
            roundPopUp("Update Channel", Binding(
                get: { updates.channel.rawValue },
                set: { if let channel = AppUpdates.Channel(rawValue: $0) { _ = updates.setChannel(channel) } }
            ), AppUpdates.Channel.allCases.map { ($0.title, $0.rawValue) }, width: 96)
                .disabled(!updates.canChangeChannel)
            Button { appUpdateAutomationVisible = true } label: {
                Image(systemName: "info.circle").frame(width: 17, height: 17)
                    .offset(y: -2)
                    .contentShape(Rectangle())
            }
                .offset(x: -1)
                .buttonStyle(.plain)
                .accessibilityLabel("Automatic Updates")
                .help("Automatic Updates")
                .sheet(isPresented: $appUpdateAutomationVisible) {
                    VStack(spacing: 0) {
                        VStack(spacing: 0) {
                            row("Check for updates") {
                                roundPopUp("Check for updates", Binding(
                                    get: { updates.checkFrequency.rawValue },
                                    set: {
                                        if let frequency = AppUpdates.CheckFrequency(rawValue: $0) {
                                            updates.setCheckFrequency(frequency)
                                        }
                                    }
                                ), AppUpdates.CheckFrequency.allCases.map { ($0.rawValue, $0.rawValue) },
                                width: 164, separatorBefore: AppUpdates.CheckFrequency.manual.rawValue)
                            }
                            rule
                            toggleRow("Download new updates when available", value: Binding(
                                get: { updates.automation != .notify },
                                set: { updates.setAutomation($0 ? .download : .notify) }
                            ), subtitle: "Downloads updates in the background and asks to install.",
                                prominentSubtitle: true)
                            .disabled(updates.automation == .install)
                            rule
                            toggleRow("Install updates automatically", value: Binding(
                                get: { updates.automation == .install },
                                set: { updates.setAutomation($0 ? .install : .download) }
                            ), subtitle: "Waits until Spot is not visible and then relaunches.\nSessions will continue to run uninterrupted.",
                                prominentSubtitle: true)
                            .frame(minHeight: 59)
                        }
                        .padding(.horizontal, 10)
                        .background(cardColor, in: RoundedRectangle(cornerRadius: 10))
                        .padding(20)
                        Spacer(minLength: 0)
                        Divider().overlay(color(dark: (37, 41, 46), light: (229, 230, 231)))
                        Button("Done") { appUpdateAutomationVisible = false }
                            .buttonStyle(.borderedProminent)
                            .buttonBorderShape(.capsule)
                            .controlSize(.large)
                            .tint(serverActionTint)
                            .foregroundStyle(serverActionForeground)
                            .keyboardShortcut(.defaultAction)
                            .frame(height: 30)
                            .frame(maxWidth: .infinity, alignment: .trailing)
                            .padding(16)
                    }
                    .frame(width: 480, height: 247)
                    .background(background)
                }
        }
    }

    private func colorSchemeOption(_ option: SpotAppearance) -> some View {
        let title = option == .system ? "Auto" : option.rawValue.capitalized
        return appearanceOption(title, selected: appearance == option, width: option == .dark ? 76 : 77,
                                labelOffset: scheme == .light && option != .system ? -1 : 0) {
            appearance = option
        } preview: {
            if option == .system {
                appearanceWindow(dark: true)
                    .overlay {
                        appearanceWindow(dark: false)
                            .mask {
                                Rectangle().rotationEffect(.degrees(17)).offset(x: -23)
                            }
                    }
            } else {
                appearanceWindow(dark: option == .dark)
                    .offset(y: option == .dark ? (scheme == .dark ? 1 : -1) : 0)
            }
        }
    }

    private var toolbarLayoutOptions: [(String, WorkspaceToolbarPlacement, CGFloat, String?)] {
        [
            ("Above", .above, 79, nil),
            ("Left", .left, 64, nil),
            ("Right", .right, 72, nil),
            ("Below", .below, 77, nil)
        ]
    }

    private func toolbarLayoutImage(_ placement: WorkspaceToolbarPlacement) -> NSImage {
        let image = NSImage(size: NSSize(width: 22, height: 14), flipped: false) { _ in
            NSColor.black.set()
            let window = NSBezierPath(roundedRect: NSRect(x: 7.5, y: 1.5, width: 14, height: 11),
                                      xRadius: 1.5, yRadius: 1.5)
            window.lineWidth = 1
            window.stroke()
            switch placement {
            case .above, .below:
                NSBezierPath(rect: NSRect(x: 8, y: placement == .above ? 10 : 2, width: 13, height: 2)).fill()
            case .left, .right:
                let x: CGFloat = placement == .left ? 10 : 18
                NSBezierPath(rect: NSRect(x: placement == .left ? 12 : 16, y: 2, width: 1, height: 10)).fill()
                for y in [6.0, 9.0] {
                    NSBezierPath(rect: NSRect(x: x, y: y, width: 1, height: 1)).fill()
                }
            }
            return true
        }
        image.isTemplate = true
        return image
    }

    private func appearanceWindow(dark: Bool) -> some View {
        let glass = interfaceStyle.isGlass
        let lightClassic = scheme == .light && !glass
        let divider = Color(nsColor: SettingsTheme.color(
            dark ? (glass ? (scheme == .light ? 0x30343a : 0x343740) : 0x303439)
                 : (glass ? 0xc7d5df : (lightClassic ? 0xf3f3f3 : 0xededed))
        ))
        let darkDetail: UInt32 = glass ? (scheme == .light ? 0x10161c : 0x10141b) : 0x0d1117
        let darkShell: UInt32 = glass ? (scheme == .light ? 0x1e2831 : 0x1b202b) : 0x090d13
        let detail = Color(nsColor: SettingsTheme.color(dark ? darkDetail : (lightClassic ? 0xfcfcfc : 0xffffff)))
        let shell = Color(nsColor: SettingsTheme.color(dark ? darkShell : 0xf9f9f9))
        let top = glass && !dark ? Color(nsColor: SettingsTheme.color(scheme == .light ? 0xdbe8f2 : 0xd7dde3)) : shell
        let bottom = glass && !dark ? Color(nsColor: SettingsTheme.color(scheme == .light ? 0xc4d1dc : 0xcad1d9)) : shell
        return VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 1.5) {
                ForEach([Color(red: 1, green: 0.33, blue: 0.29), .yellow, .green], id: \.self) { color in
                    Circle().fill(color).frame(width: 3, height: 3)
                }
            }
            VStack(spacing: 2) {
                RoundedRectangle(cornerRadius: 2).fill(detail)
                    .overlay { RoundedRectangle(cornerRadius: 2).strokeBorder(divider, lineWidth: 0.7) }
                    .frame(height: scheme == .light ? 16 : 14)
                    .shadow(color: dark && glass && scheme == .dark ? .black.opacity(0.65) : .clear,
                            radius: 4, y: 2)
                HStack(spacing: 2) {
                    ForEach(0..<2) { _ in
                        RoundedRectangle(cornerRadius: 2).fill(detail)
                            .overlay { RoundedRectangle(cornerRadius: 2).strokeBorder(divider, lineWidth: 0.7) }
                    }
                }
            }
        }
        .padding(3)
        .frame(width: 44, height: 40)
        .background(LinearGradient(colors: [top, bottom], startPoint: .top, endPoint: .bottom),
                    in: RoundedRectangle(cornerRadius: scheme == .light ? 8 : 6))
    }

    private func previewBackdrop(radius: CGFloat, appIcon: Bool = false, wide: Bool = false) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius)
        let top = appIcon ? color(dark: (0, 68, 132), light: (0, 160, 255))
            : color(dark: (0, 70, 136), light: (0, 165, 255))
        let bottom = appIcon ? color(dark: (0, 39, 89), light: (0, 80, 183))
            : color(dark: (0, 41, 91), light: (0, 87, 197))
        let highlight = appIcon ? color(dark: (0, 117, 187), light: (0, 194, 255))
            : color(dark: (0, 115, 191), light: (0, 193, 255))
        let shadow = appIcon ? color(dark: (0, 24, 67), light: (0, 63, 165))
            : color(dark: (0, 27, 76), light: (0, 98, 219))
        return shape.fill(LinearGradient(colors: [top, bottom], startPoint: .top, endPoint: .bottom))
            .overlay {
                Canvas { context, size in
                    func facet(_ points: [CGPoint], _ shading: GraphicsContext.Shading) {
                        let vertices = points.map { CGPoint(x: $0.x * size.width, y: $0.y * size.height) }
                        var path = Path()
                        path.addLines(vertices)
                        path.closeSubpath()
                        context.fill(path, with: shading)
                    }
                    if appIcon {
                        func gradient(_ colors: [Color]) -> GraphicsContext.Shading {
                            .linearGradient(Gradient(colors: colors), startPoint: .zero,
                                            endPoint: CGPoint(x: size.width, y: size.height))
                        }
                        facet([.init(x: 0, y: 0.25), .init(x: wide ? 0.19 : 0.27, y: 0.75),
                               .init(x: wide ? 0.05 : 0.15, y: 1), .init(x: 0, y: 1)],
                              gradient([.clear, highlight.opacity(wide ? 0.36 : 0.90), .clear]))
                        facet([.init(x: wide ? 0.20 : 0.04, y: 1), .init(x: wide ? 0.53 : 0.46, y: 0),
                               .init(x: wide ? 0.66 : 0.62, y: 0), .init(x: wide ? 0.32 : 0.19, y: 1)],
                              gradient([shadow.opacity(0.20), shadow.opacity(0.37), shadow.opacity(0.54)]))
                        facet([.init(x: wide ? 0.60 : 0.32, y: 1), .init(x: 1, y: wide ? 0.08 : 0.25),
                               .init(x: 1, y: wide ? 0.78 : 0.51), .init(x: wide ? 0.97 : 0.56, y: 1)],
                              gradient([.clear, highlight.opacity(wide ? 0.58 : 0.17), highlight.opacity(wide ? 0.55 : 0.44)]))
                    } else {
                        func diagonalGradient(_ colors: [Color]) -> GraphicsContext.Shading {
                            .linearGradient(Gradient(colors: colors), startPoint: .zero,
                                            endPoint: CGPoint(x: size.width, y: size.height))
                        }
                        facet([.init(x: scheme == .light ? 0.25 : 0.29, y: 0),
                               .init(x: scheme == .light ? 0.43 : 0.44, y: 0), .init(x: 1, y: 0.44),
                               .init(x: 1, y: 0.68)], diagonalGradient([shadow.opacity(0.65), shadow.opacity(0.20)]))
                        facet([.init(x: 0.34, y: 0), .init(x: 0.49, y: 0), .init(x: 0.01, y: 1),
                               .init(x: 0, y: 1), .init(x: 0, y: 0.65)],
                              diagonalGradient([.clear, highlight.opacity(0.82), highlight.opacity(0.22)]))
                        facet([.init(x: 0.39, y: 1), .init(x: 1, y: 0.47), .init(x: 1, y: 0.70),
                               .init(x: 0.64, y: 1)], diagonalGradient([.clear, highlight.opacity(0.35)]))
                    }
                }
                .clipShape(shape)
            }
            .overlay { shape.strokeBorder(.white.opacity(0.08)) }
            .accessibilityHidden(true)
    }

    private func setLoginItem(_ enabled: Bool) {
        loginItemMessage = nil
        do {
            if enabled { try SMAppService.mainApp.register() }
            else { try SMAppService.mainApp.unregister() }
        } catch {
            loginItemMessage = error.localizedDescription
        }
        let status = SMAppService.mainApp.status
        loginItemEnabled = status == .enabled
        if status == .requiresApproval { loginItemMessage = "Approve Spot in System Settings → Login Items." }
    }

    private func saveClientLabel() {
        guard let draft = clientLabelDraft, let setClientLabel else { return }
        let label = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        setClientLabel(label) { result in
            switch result {
            case .success:
                clientLabel = label
                if clientLabelDraft == draft { clientLabelDraft = nil }
                clientLabelMessage = nil
            case let .failure(error):
                clientLabelMessage = error.localizedDescription
            }
        }
    }

    private func appearanceOption<Preview: View>(_ title: String, selected: Bool, width: CGFloat = 77,
                                                  labelOffset: CGFloat = 0, action: @escaping () -> Void,
                                                  @ViewBuilder preview: () -> Preview) -> some View {
        Button(action: action) {
            VStack(spacing: 6) {
                preview()
                    .frame(width: width, height: 60)
                    .background { previewBackdrop(radius: 12) }
                    .overlay { selectionOutline(selected, radius: 15, tint: previewSelectionTint, softened: true) }
                Text(title).font(.system(size: 11, weight: selected ? .semibold : .regular))
                    .foregroundStyle(selected ? .primary : .secondary)
                    .lineLimit(1)
                    .offset(x: labelOffset)
            }
            .frame(width: width)
            .fixedSize(horizontal: true, vertical: true)
            .contentShape([.interaction, .accessibility], Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .padding(.top, 2)
    }

    private var shortcutGroups: [(name: String, rows: [(title: String, binding: DefaultShortcut)])] {
        let actions = Dictionary(uniqueKeysWithValues: ActionCatalog.actions.map { ($0.id, $0) })
        var names: [String] = []
        var groups: [String: [(title: String, binding: DefaultShortcut)]] = [:]
        for shortcut in ShortcutPreferences.settingsOrder {
            guard let action = actions[shortcut.action],
                  shortcutSearch.isEmpty ||
                  "\(action.title) \(ShortcutPreferences.chord(for: shortcut)) \(action.searchAliases)"
                    .localizedCaseInsensitiveContains(shortcutSearch) else { continue }
            if groups[action.group] == nil { names.append(action.group) }
            groups[action.group, default: []].append((action.title, shortcut))
        }
        return names.map { ($0, groups[$0] ?? []) }
    }

    private func settingsShortcutDisplay(_ chord: String) -> String {
        let parts = chord.split(separator: "+")
        guard let key = parts.last else { return "" }
        let modifiers = ["ctrl", "alt", "shift", "cmd"].filter { parts.dropLast().contains(Substring($0)) }
        return (modifiers + [String(key)]).map(ActionCatalog.display).joined(separator: "\u{2009}")
    }

    private func searchField(_ title: String, text: Binding<String>, outlined: Bool = false) -> some View {
        HStack(spacing: outlined ? 7 : 9) {
            Image(systemName: "magnifyingglass")
                .font(outlined ? nil : .system(size: 13, weight: .medium))
                .foregroundStyle(outlined ? .secondary : color(dark: (151, 157, 162), light: (113, 116, 119)))
                .offset(y: outlined ? 0 : -1)
                .accessibilityHidden(true)
            if outlined {
                TextEditor(text: text)
                    .font(.system(size: 13))
                    .scrollContentBackground(.hidden)
                    .frame(height: 16)
                    .overlay(alignment: .leading) {
                        if text.wrappedValue.isEmpty {
                            Text(title).foregroundStyle(.secondary).allowsHitTesting(false).accessibilityHidden(true)
                        }
                    }
                    .accessibilityLabel("Filter Shortcuts")
            } else {
                TextField(title, text: text, prompt: Text(""))
                    .textFieldStyle(.plain)
                    .modifier(SettingsFieldPrompt(title: title,
                        color: color(dark: (130, 135, 140), light: (105, 109, 113)),
                        isEmpty: text.wrappedValue.isEmpty))
                    .accessibilityLabel(title)
            }
        }
        .padding(.leading, 10).padding(.trailing, outlined ? 6 : 10).frame(height: 28)
        .background(outlined ? color(dark: (30, 32, 35), light: (250, 251, 252))
                             : color(dark: (30, 35, 41), light: (237, 237, 238)),
                    in: Capsule())
        .overlay {
            if outlined {
                Capsule().strokeBorder(color(dark: (48, 51, 54), light: (229, 231, 233)))
                    .allowsHitTesting(false)
                Capsule().inset(by: -1).strokeBorder(color(dark: (37, 41, 46), light: (229, 230, 231)))
                    .allowsHitTesting(false)
            }
        }
    }

    private func navigate(to page: SettingsDestination) {
        guard destination != page else { return }
        history.append(destination)
        forward.removeAll()
        destination = page
    }

    private func isSelected(_ page: SettingsDestination) -> Bool {
        destination == page || destination.parent == page
    }

    private func settingsLink(_ title: String, to page: SettingsDestination) -> some View {
        Button { navigate(to: page) } label: {
            row(title) { Image(systemName: "chevron.right").foregroundStyle(.secondary) }
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private func menu(_ title: String, _ selection: Binding<String>, _ choices: [(String, String)],
                      subtitle: String? = nil, roundIndicator: Bool = false, popupTitlePadding: CGFloat = 50) -> some View {
        row(title, subtitle: subtitle) {
            let picker = Picker(title, selection: selection) {
                ForEach(choices, id: \.1) { choice in
                    Text(choice.0).tag(choice.1)
                }
            }
            .labelsHidden().fixedSize()
            if roundIndicator {
                let text = choices.first { $0.1 == selection.wrappedValue }?.0 ?? title
                let width = ceil((text as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: 13)]).width)
                    + popupTitlePadding
                roundPopUp(title, selection, choices, width: width)
            } else {
                picker
            }
        }
    }

    private var sidebarWindowSettings: some View {
        let minimum = Double(SidebarTypography.range.lowerBound)
        let positions: ClosedRange<Double> = 0...Double(SidebarTypography.range.count)
        let size = Binding<Double>(
            get: { sidebarTextSize == 0 ? 0 : sidebarTextSize - minimum + 1 },
            set: { sidebarTextSize = $0 == 0 ? 0 : $0 + minimum - 1 }
        )
        return section("Window") {
            card {
                row("Sidebar text size") {
                    Slider(value: size, in: positions, step: 1) { Text("Sidebar text size") }
                        .labelsHidden().frame(width: 120)
                    Text(sidebarTextSize == 0 ? "System" : sidebarTextSize.formatted() + " pt")
                        .foregroundStyle(.secondary).monospacedDigit()
                }
                rule
                toggleRow("Preserve width when resizing sidebar", value: $preserveSidebarWindowWidth, controlSize: .mini)
                rule
                menu("Use a gesture to toggle the sidebar", $sidebarSwipe, SidebarSwipe.allCases.map { ($0.title, $0.rawValue) })
            }
        }
    }

    private func roundPopUp(_ title: String, _ selection: Binding<String>, _ choices: [(String, String)],
                            width: CGFloat, separatorBefore: String? = nil) -> some View {
        SettingsPopUpPicker(title: title, choices: choices, selection: selection, separatorBefore: separatorBefore)
            .frame(width: width, height: 24)
            .background(alignment: .trailing) {
                Circle().fill(.primary.opacity(0.08))
                    .frame(width: 20, height: 20).padding(.trailing, 1)
            }
    }

    private func percent(_ title: String, _ value: Binding<Double>, controlSize: ControlSize = .regular,
                         showsTickMarks: Bool = true) -> some View {
        row(title) {
            Group {
                if showsTickMarks {
                    Slider(value: value, in: 0...1, step: 0.05) { Text(title) }
                } else {
                    Slider(value: Binding(get: { value.wrappedValue },
                                          set: { value.wrappedValue = ($0 * 20).rounded() / 20 }),
                           in: 0...1) { Text(title) }
                }
            }
            .labelsHidden().controlSize(controlSize).frame(width: 120)
            Text(value.wrappedValue.formatted(.percent.precision(.fractionLength(0))))
                .foregroundStyle(.secondary).monospacedDigit().frame(width: 41, alignment: .trailing)
        }
    }

    private func themeSection(_ title: String, choices: [SettingsTheme], selection: Binding<String>,
                              extended: Binding<Bool>, dark: Bool) -> some View {
        section(title, status: (scheme == .dark) == dark ? " — Active" : nil) {
            card {
                ScrollView(.horizontal) {
                    HStack(alignment: .top, spacing: 8) {
                        if let defaultTheme = choices.first {
                            themeGroup("Default") { themeButton(defaultTheme, selection: selection, dark: dark) }
                            Divider().frame(height: 44).padding(.horizontal, 4).padding(.top, 36)
                            themeGroup("Built-in") {
                                HStack(spacing: 8) {
                                    ForEach(choices.dropFirst()) { theme in
                                        themeButton(theme, selection: selection, dark: dark)
                                    }
                                }
                            }
                        }
                    }
                    .padding(.top, 11).padding(.bottom, 9).padding(.horizontal, 15)
                }
                .scrollIndicators(.hidden)
                .padding(.horizontal, -10)
                rule
                toggleRow("Use extended theme palette", value: extended, controlSize: .mini)
            }
        }
        .overlay(alignment: .topTrailing) {
            Button {
                newThemeIsDark = dark
                newThemeName = ""
                themeImportError = nil
                creatingTheme = true
            } label: {
                HStack(spacing: 3) {
                    Image(systemName: "plus.circle")
                    Text("New")
                }
                    .font(.system(size: 13))
                    .foregroundStyle(Color.accentColor)
                    .frame(width: 45, alignment: .trailing)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(dark ? "New Dark Theme" : "New Light Theme")
            .padding(.trailing, 10)
        }
    }

    private func themeGroup<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.system(size: 12, weight: .medium)).foregroundStyle(.secondary)
                .accessibilityAddTraits(.isHeader)
            content()
        }
        .accessibilityElement(children: .contain)
    }

    private func createTheme() {
        let name = newThemeName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        let builtIn = newThemeIsDark ? SettingsTheme.dark : SettingsTheme.light
        let selected = newThemeIsDark ? darkTheme : lightTheme
        let source = (builtIn + SettingsTheme.imported(from: importedThemes)).first { $0.id == selected } ?? builtIn[0]
        do {
            try saveTheme(SettingsTheme(UUID().uuidString, name, source.background, source.foreground, source.palette),
                          dark: newThemeIsDark)
        } catch {
            themeImportError = error.localizedDescription
        }
    }

    private func saveTheme(_ theme: SettingsTheme, dark: Bool) throws {
        importedThemes = try JSONEncoder().encode(SettingsTheme.imported(from: importedThemes) + [theme])
        if dark { darkTheme = theme.id }
        else { lightTheme = theme.id }
        themeImportError = nil
    }

    private func importTheme(_ result: Result<URL, Error>) {
        do {
            let url = try result.get()
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            let handle = try FileHandle(forReadingFrom: url)
            defer { try? handle.close() }
            let data = try handle.read(upToCount: 65_537) ?? Data()
            guard data.count <= 65_536 else { throw SpotError.message("Theme files must be at most 64 KB.") }
            try saveTheme(SettingsTheme.importing(data), dark: scheme == .dark)
        } catch {
            themeImportError = error.localizedDescription
        }
    }

    private func themeButton(_ theme: SettingsTheme, selection: Binding<String>, dark: Bool) -> some View {
        let selected = selection.wrappedValue == theme.id
        let foreground = Color(nsColor: SettingsTheme.color(theme.foreground))
        let background = Color(nsColor: SettingsTheme.color(theme.background))
        let ringTint = Color(nsColor: SettingsTheme.color(dark ? 0x2b83ff : 0x0061f6))
        let promptAccent = themePreviewAccent(theme.previewPromptAccent)
        let isDefault = theme.id == (dark ? SettingsTheme.dark.first?.id : SettingsTheme.light.first?.id)
        let cursorAccent = isDefault && dark ? Color(nsColor: SettingsTheme.color(0x2580ff))
            : isDefault ? ringTint : themePreviewAccent(theme.previewCursorAccent)
        return Button { selection.wrappedValue = theme.id } label: {
            VStack(spacing: 6) {
                VStack(alignment: .leading, spacing: 13) {
                    HStack(spacing: 7) {
                        Text("Aa").font(.system(size: 19, weight: .medium))
                            .offset(y: 1)
                        Spacer(minLength: 0)
                        Text("~/")
                            .font(.system(size: 13, weight: .semibold, design: .monospaced))
                            .foregroundStyle(selected ? background : foreground)
                            .frame(width: 24, height: 22)
                            .background(selected ? foreground : promptAccent.opacity(dark ? 0.30 : 0.22),
                                        in: RoundedRectangle(cornerRadius: 4))
                        RoundedRectangle(cornerRadius: 3)
                            .fill(cursorAccent)
                            .frame(width: 12, height: 22)
                            .overlay(alignment: .bottom) {
                                Capsule().fill(dark && !isDefault ? background : .white.opacity(0.8))
                                    .frame(width: 6, height: 1).padding(.bottom, 2.5)
                            }
                    }
                    .padding(.leading, 5).padding(.trailing, 9)
                    HStack(spacing: -2) {
                        ForEach(Array(theme.palette.prefix(8).enumerated()), id: \.offset) { index, rgb in
                            Circle().fill(themePreviewAccent(rgb))
                                .frame(width: 14, height: 14)
                                .background(Circle().fill(background).padding(-3))
                                .zIndex(-Double(index))
                        }
                    }
                }
                .padding(.horizontal, 7)
                .padding(.vertical, 6)
                .offset(y: 2)
                .frame(width: 112, height: 68)
                .foregroundStyle(foreground)
                .background(background, in: RoundedRectangle(cornerRadius: 12))
                .overlay {
                    RoundedRectangle(cornerRadius: 12)
                        .strokeBorder(foreground.opacity(dark ? 0.16 : (selected ? 0.03 : 0.12)))
                    selectionOutline(selected, radius: 15, tint: ringTint, softened: true)
                }
                Text(theme.name).font(.system(size: 11, weight: selected ? .semibold : .regular))
                    .foregroundStyle(selected ? .primary : .secondary)
            }
            .frame(width: 112, height: 88)
            .contentShape([.interaction, .accessibility], Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(theme.name) theme")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func themePreviewAccent(_ rgb: UInt32) -> Color {
        Color(.displayP3, red: Double((rgb >> 16) & 255) / 255,
              green: Double((rgb >> 8) & 255) / 255, blue: Double(rgb & 255) / 255)
    }

    private var previewSelectionTint: Color { color(dark: (43, 131, 255), light: (0, 97, 246)) }

    private func selectionOutline(_ selected: Bool, radius: CGFloat, tint: Color, softened: Bool = false) -> some View {
        let inset: CGFloat = softened ? 2 : 1
        return Canvas { context, size in
            guard selected else { return }
            let rect = CGRect(origin: .zero, size: size).insetBy(dx: inset, dy: inset)
            let ring = Path(roundedRect: rect, cornerRadius: radius - 1)
            if softened { context.stroke(ring, with: .color(tint.opacity(0.25)), lineWidth: 4) }
            context.stroke(ring, with: .color(tint), lineWidth: 2)
        }
        .padding(-3 - inset)
        .accessibilityHidden(true)
        .allowsHitTesting(false)
    }

    private func typographyControl<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            settingsControlHeading(title)
                .accessibilityAddTraits(.isHeader)
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func settingsControlHeading(_ title: String) -> some View {
        Text(title).font(.system(size: 12, weight: .medium)).foregroundStyle(settingsSecondaryLabelColor)
    }

    @ViewBuilder private func terminalFontFamily(_ family: String) -> some View {
        let faces = (NSFontManager.shared.availableMembers(ofFontFamily: family) ?? []).compactMap { member -> (String, String)? in
            guard let name = member.first as? String, let label = member.dropFirst().first as? String else { return nil }
            return (name, label)
        }
        if faces.count > 1 {
            Menu(family) {
                ForEach(faces, id: \.0) { face in
                    Button(face.1) { terminalFontName = face.0 }
                }
            }
        } else if let face = faces.first {
            Button(family) { terminalFontName = face.0 }
        }
    }

    private var terminalFaceWeight: some View {
        let font = TerminalFontOptions(fontName: terminalFontName).font(size: fontSize)
        return HStack(spacing: 6) {
            Image(systemName: "line.3.horizontal.decrease").frame(width: 13)
                .accessibilityHidden(true)
            TextField("Font weight, fixed by the font", text: .constant(String(TerminalFontOptions.faceWeight(of: font))))
                .labelsHidden()
                .textFieldStyle(.plain)
                .accessibilityLabel("Font weight, fixed by the font")
        }
        .font(.system(size: 13))
        .foregroundStyle(settingsFootnoteColor)
        .padding(.leading, 8)
        .frame(width: 81, height: 22)
        .background(.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 5))
        .disabled(true)
    }

    private func typographyNumber(_ title: String, value: Binding<Int>, range: ClosedRange<Int>,
                                  step: Int = 1, symbol: String, unit: String? = nil, compact: Bool = false,
                                  fieldWidth: CGFloat = 26, rejectsOutOfRange: Bool = false) -> some View {
        let bounded = Binding(get: { value.wrappedValue }, set: { value.wrappedValue = min(range.upperBound, max(range.lowerBound, $0)) })
        let typed = rejectsOutOfRange ? Binding(get: { value.wrappedValue }, set: {
            if range.contains($0) { value.wrappedValue = $0 }
        }) : bounded
        return HStack(spacing: unit == nil ? 4 : 6) {
            HStack(spacing: 5) {
                Image(systemName: symbol).foregroundStyle(.secondary).accessibilityHidden(true)
                    .frame(width: compact ? 14 : 16)
                TextField(title, value: typed, format: .number)
                    .labelsHidden().textFieldStyle(.plain).frame(width: compact ? 20 : fieldWidth)
                    .accessibilityLabel(title)
                Stepper(title, value: bounded, in: range, step: step)
                    .labelsHidden().controlSize(.mini)
            }
            .padding(.leading, compact ? 6 : 9)
            .frame(width: compact ? 64 : nil, height: 23, alignment: .leading)
            .background(unit != nil || compact
                        ? color(dark: (30, 32, 35), light: (250, 251, 252))
                        : .primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 5))
            .overlay {
                if unit != nil || compact {
                    RoundedRectangle(cornerRadius: 5).strokeBorder(.primary.opacity(0.11))
                        .allowsHitTesting(false)
                }
            }
            if let unit { Text(unit).foregroundStyle(.secondary) }
        }
    }

    private func terminalSample(directory: String) -> some View {
        let options = TerminalFontOptions(fontName: terminalFontName, baseItalic: baseItalic)
        let font = options.font(size: fontSize)
        let advance = TerminalFontOptions.cellAdvance(for: font)
        let spacing = TerminalFontOptions.cellWidth(advance: advance, spacing: CGFloat(Int(characterSpacing) ?? 0),
                                                    unit: characterSpacingUnit, scale: 1) - advance
        return VStack(alignment: .leading, spacing: max(0, options.lineHeight(size: fontSize, percent: lineHeight) -
                                                       options.lineHeight(size: fontSize, percent: 100))) {
            (Text(directory).foregroundColor(scheme == .dark ? Color(red: 88/255, green: 166/255, blue: 1) : .blue)
                + Text(" ⑂ main").foregroundColor(scheme == .dark ? Color(red: 188/255, green: 140/255, blue: 1) : .purple)
                + Text(" $ swift build && swift test"))
                .tracking(spacing)
            (Text("main.swift:4: ") + Text("warning:")
                .foregroundColor(scheme == .dark ? Color(red: 210/255, green: 153/255, blue: 34/255) : .orange)
                + Text(" 'run() -> Bool' is deprecated"))
                .tracking(spacing)
            (Text("Build complete!").bold().foregroundColor(color(dark: (63, 185, 80), light: (0, 104, 48)))
                + Text(" (1.24 sec)").italic().foregroundColor(settingsFootnoteColor))
                .tracking(spacing)
        }
        .font(Font(font))
        .foregroundStyle(settingsPrimaryLabelColor)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 8).padding(.horizontal, 12)
        .background(sidebarColor, in: RoundedRectangle(cornerRadius: 9))
        .overlay { RoundedRectangle(cornerRadius: 9).strokeBorder(.primary.opacity(0.09)) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Typography preview: regular, bold, and italic terminal text.")
    }

    private var selectionPreview: some View {
        let themes = scheme == .dark ? SettingsTheme.dark : SettingsTheme.light
        let id = scheme == .dark ? darkTheme : lightTheme
        let theme = (SettingsTheme.imported(from: importedThemes) + themes).first { $0.id == id }
        let foreground = theme.map { SettingsTheme.color($0.foreground) } ?? TerminalColors.foreground
        let background = theme.map { SettingsTheme.color($0.background) } ?? TerminalColors.background
        func color(_ selection: String, defaultColor: NSColor) -> Color {
            let source = TerminalSelectionColor(rawValue: selection) ?? .theme
            return Color(nsColor: source.resolve(theme: defaultColor, foreground: foreground, background: background))
        }
        return HStack(spacing: 0) {
            Text("On branch ")
            Text("feature/tabs")
                .foregroundStyle(color(terminalSelectionForeground, defaultColor: .selectedTextColor))
                .background(color(terminalSelectionBackground, defaultColor: .selectedTextBackgroundColor),
                            in: RoundedRectangle(cornerRadius: terminalRoundSelection ? 2 : 0))
        }
            .font(.system(size: 12, design: .monospaced))
            .foregroundStyle(Color(nsColor: foreground))
            .padding(.horizontal, 8)
            .frame(maxWidth: .infinity, minHeight: 30, alignment: .leading)
            .background(Color(nsColor: background), in: RoundedRectangle(cornerRadius: 9))
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Selection preview: highlighted terminal text.")
    }

    private var cursorPreview: some View {
        let prompt = "~/spot ❯"
        let font = NSFont.monospacedSystemFont(ofSize: fontSize, weight: .regular)
        let promptWidth = (prompt as NSString).size(withAttributes: [.font: font]).width + 14
        let cellWidth = (" " as NSString).size(withAttributes: [.font: font]).width
        return HStack(spacing: 1) {
            Text(prompt).padding(.trailing, 5)
            RoundedRectangle(cornerRadius: roundCursor ? 2 : 0)
                .fill(Color.accentColor)
                .frame(width: cursorShape == .bar ? 2 * cursorThickness : 8,
                       height: cursorShape == .underline ? 2 * cursorThickness : 14)
                .offset(x: CGFloat(cursorPreviewColumn) * cellWidth)
        }
        .font(.system(size: fontSize, design: .monospaced))
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 8)
        .frame(height: 30)
        .background(sidebarColor, in: RoundedRectangle(cornerRadius: 7))
        .contentShape(Rectangle())
        .onTapGesture { location in
            let column = max(0, Int((location.x - promptWidth - cellWidth) / cellWidth))
            withAnimation(smoothCursorMovement && !reduceMotion ? .easeOut(duration: 0.1) : nil) {
                cursorPreviewColumn = column
            }
        }
        .padding(.top, 5)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Cursor preview: the selected cursor at a terminal prompt. Click its input line to move the cursor.")
        .padding(.horizontal, -4)
    }

    private func terminalSettingsFootnote(_ text: String) -> some View {
        Text(text).font(.caption).foregroundStyle(settingsFootnoteColor)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 10)
    }

    private func terminalPermissionRow(_ title: String, value: Binding<String>, detail: String,
                                       detailWidth: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            row(title, minHeight: 24) {
                roundPopUp(title, value, TerminalPermission.allCases.map { ($0.rawValue, $0.rawValue) }, width: 71)
            }
            Text(detail).font(.caption).foregroundStyle(settingsFootnoteColor)
                .frame(maxWidth: detailWidth, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.vertical, 6)
    }

    private var advancedFontSettings: some View {
        let spacingLabel = "Character spacing adjustment in \(characterSpacingUnit == .pixels ? "pixels" : "percent")"
        let spacing = Binding(
            get: { Int(characterSpacing) ?? 0 },
            set: { characterSpacing = String(characterSpacingUnit.clamped(Double($0))) }
        )
        let unit = Binding(
            get: { characterSpacingUnit.rawValue },
            set: {
                guard let selected = TerminalCharacterSpacingUnit(rawValue: $0) else { return }
                characterSpacing = String(selected.clamped(Double(spacing.wrappedValue)))
                characterSpacingUnit = selected
            }
        )
        return VStack(spacing: 10) {
            card {
                terminalSample(directory: "~/app").padding(.horizontal, -4).padding(.top, 6)
                row("Character spacing", minHeight: 39) {
                    HStack(spacing: 5) {
                        HStack(spacing: 4) {
                            VStack(spacing: 0) {
                                Text("Abc").font(.system(size: 11))
                                Image(systemName: "arrow.left.and.right").font(.system(size: 7))
                            }
                            .foregroundStyle(settingsSecondaryLabelColor)
                            .accessibilityHidden(true)
                            TextField(spacingLabel, value: spacing, format: .number)
                                .labelsHidden().textFieldStyle(.plain).frame(width: 28)
                                .offset(x: -1)
                                .accessibilityLabel(spacingLabel)
                            Stepper(spacingLabel, value: spacing, in: characterSpacingUnit.range)
                                .labelsHidden().controlSize(.mini)
                        }
                        .padding(.leading, 9)
                        .frame(width: 79, height: 24, alignment: .leading)
                        .background(color(dark: (30, 32, 35), light: (250, 251, 252)), in: RoundedRectangle(cornerRadius: 5))
                        .overlay { RoundedRectangle(cornerRadius: 5).strokeBorder(.primary.opacity(0.12)) }
                        roundPopUp("Character spacing unit", unit,
                                   TerminalCharacterSpacingUnit.allCases.map { ($0.rawValue, $0.rawValue) }, width: 54)
                    }
                }
                rule
                row("Ligatures") {
                    Toggle("Ligatures", isOn: $ligatures).labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(settingsControlTint)
                }
                rule
                menu("Render bold and italic", Binding(
                    get: { String((bold ? 1 : 0) | (italic ? 2 : 0)) },
                    set: { if let flags = Int($0) { bold = flags & 1 != 0; italic = flags & 2 != 0 } }
                ), [("Both", "3"), ("Bold", "1"), ("Italic", "2"), ("Neither", "0")],
                     roundIndicator: true, popupTitlePadding: 48)
                rule
                menu("Bold face", $boldFace, [("Automatic (Bold)", ""), ("Regular", "Regular")],
                     roundIndicator: true, popupTitlePadding: 48)
                rule
                menu("Italic face", $italicFace, [("Automatic (Italic)", ""), ("Regular", "Regular")],
                     roundIndicator: true, popupTitlePadding: 48)
                rule
                menu("Bold italic face", $boldItalicFace, [("Automatic (Bold Italic)", ""), ("Regular", "Regular")],
                     roundIndicator: true, popupTitlePadding: 48)
            }
            card {
                row("Font smoothing") {
                    Toggle("Font smoothing", isOn: $fontSmoothing).labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(settingsControlTint)
                }
            }
            card {
                row("Fallback fonts", subtitle: "Used in order for characters the terminal font doesn’t have.",
                    subtitleSpacing: 4) {
                    Button { addingFallbackFont = true } label: {
                        Text("Add…").padding(.horizontal, -2)
                    }
                        .buttonBorderShape(.capsule)
                        .popover(isPresented: $addingFallbackFont) {
                            ScrollView {
                                VStack(alignment: .leading) {
                                    ForEach(NSFontManager.shared.availableFontFamilies, id: \.self) { family in
                                        Button(family) {
                                            saveFallbackFonts(fallbackFonts + [family])
                                            addingFallbackFont = false
                                        }
                                        .buttonStyle(.plain)
                                        .disabled(fallbackFonts.contains(family))
                                    }
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(10)
                            }
                            .frame(width: 220, height: 240)
                        }
                }
                VStack(spacing: 1) {
                    ForEach(Array(fallbackFonts.enumerated()), id: \.element) { index, family in
                        HStack {
                            Image(systemName: "line.3.horizontal")
                                .foregroundStyle(.tertiary)
                                .accessibilityHidden(true)
                                .frame(width: 20, height: 28)
                                .contentShape(Rectangle())
                                .gesture(DragGesture(minimumDistance: 4, coordinateSpace: .named("fallbackFontRows"))
                                    .updating($fallbackFontDropIndex) { drag, target, _ in
                                        target = fallbackFontIndex(at: drag.location.y)
                                    }
                                    .onEnded { drag in
                                        if let target = fallbackFontIndex(at: drag.location.y) { moveFallbackFont(from: index, to: target) }
                                    })
                                .overlay {
                                    SettingsReorderAccessibility(title: "Reorder \(family)",
                                        moveUp: index > 0 ? { moveFallbackFont(from: index, to: index - 1) } : nil,
                                        moveDown: index + 1 < fallbackFonts.count
                                            ? { moveFallbackFont(from: index, to: index + 1) } : nil)
                                }
                            row(family) {
                                Button { saveFallbackFonts(fallbackFonts.filter { $0 != family }) } label: {
                                    Image(systemName: "minus.circle")
                                }.accessibilityLabel("Remove \(family)")
                            }
                        }
                        .frame(height: Self.fallbackFontRowHeight)
                        .background(fallbackFontDropIndex == index ? Color.accentColor.opacity(0.15) : .clear)
                    }
                }
                .coordinateSpace(name: "fallbackFontRows")
            }
        }
        .onAppear {
            fallbackFonts = UserDefaults.standard.stringArray(forKey: WorkspacePreference.terminalFallbacks) ?? []
        }
    }

    private static let fallbackFontRowHeight: CGFloat = 38

    private func fallbackFontIndex(at y: CGFloat) -> Int? {
        guard y >= 0 else { return nil }
        let index = Int(y / (Self.fallbackFontRowHeight + 1))
        return fallbackFonts.indices.contains(index) ? index : nil
    }

    private func moveFallbackFont(from index: Int, to target: Int) {
        guard let fonts = TerminalFontOptions.reorderedFallbacks(fallbackFonts, from: index, to: target) else { return }
        withAnimation { saveFallbackFonts(fonts) }
    }

    private func saveFallbackFonts(_ fonts: [String]) {
        UserDefaults.standard.set(fonts, forKey: WorkspacePreference.terminalFallbacks)
        fallbackFonts = fonts
    }

    @ViewBuilder private var panesSettings: some View {
        section("Padding") {
            card {
                row("Minimum size", minHeight: 40) {
                    HStack(spacing: 6) {
                        typographyNumber("Horizontal padding", value: Binding(
                            get: { Int(paddingX) }, set: { paddingX = Double($0) }
                        ), range: 0...40, symbol: "arrow.left.and.right", compact: true)
                        typographyNumber("Vertical padding", value: Binding(
                            get: { Int(paddingY) }, set: { paddingY = Double($0) }
                        ), range: 0...40, symbol: "arrow.up.and.down", compact: true)
                    }
                }
                .offset(y: 1)
                rule
                row("Fill with program colors", subtitle: "Extends background colors into the padding area.", minHeight: 44,
                    prominentSubtitle: true) {
                    roundPopUp("Fill with program colors", $paddingColor,
                               [("Automatic", ""), ("Always", "extend-always")], width: 110)
                }
                rule
                toggleRow("Include pane header", value: $tintPaneHeader,
                          subtitle: "Extends the background color into the pane headers.",
                          minHeight: 44, prominentSubtitle: true)
            }
        }
        section("Active Pane") {
            card {
                toggleRow("Highlight active pane edges", value: $activePaneBorder, controlSize: .mini)
                if activePaneBorder {
                    rule
                    menu("Highlight color", $paneBorderColor, PaneHighlightColor.allCases.map { ($0.title, $0.rawValue) })
                    rule
                    row("Highlight opacity") {
                        Slider(value: $paneBorderOpacity, in: 0...1) { Text("Highlight opacity") }
                            .labelsHidden().controlSize(.small).frame(width: 120)
                        Text(paneBorderOpacity.formatted(.percent.precision(.fractionLength(0))))
                            .foregroundStyle(.secondary).monospacedDigit().frame(width: 41, alignment: .trailing)
                    }
                    rule
                    menu("Animate active pane highlight", $paneBorderTransition,
                         PaneHighlightTransition.allCases.map { ($0.rawValue.capitalized, $0.rawValue) })
                }
            }
        }
        section("Inactive Panes") {
            card {
                percent("Content opacity", $inactiveContent, controlSize: .small, showsTickMarks: false)
                rule
                percent("Surface opacity", $inactiveSurface, controlSize: .small, showsTickMarks: false)
            }
        }
        section("Splits & Focus") {
            card {
                toggleRow("Autobalance splits", value: $autobalance, controlSize: .mini)
                rule
                toggleRow("Focus follows mouse", value: $focusFollowsMouse)
            }
        }
        section("Floating Windows") {
            card {
                menu("Minimized floating windows", $floatingCorner, [
                    ("Top Left", "topLeft"), ("Top Right", "topRight"),
                    ("Bottom Left", "bottomLeft"), ("Bottom Right", "bottomRight")
                ])
            }
        }
    }

    private var quickTerminalShortcutEditor: some View {
        let shortcut = QuickTerminalShortcut.decode(quickShortcut)
        return Button(shortcut.map { ActionCatalog.display($0.chord) } ?? "Record Shortcut") {
            recordingShortcut = Self.quickTerminalBinding
        }
        .buttonStyle(.plain)
        .foregroundStyle(shortcut == nil ? settingsSecondaryLabelColor : .primary)
        .frame(width: 160, height: 24)
        .background(color(dark: (29, 33, 39), light: (229, 230, 230)), in: RoundedRectangle(cornerRadius: 5))
        .accessibilityLabel(shortcut == nil ? "Record a shortcut for Toggle Quick Terminal" : "Change the shortcut for Toggle Quick Terminal")
        .contextMenu {
            if shortcut != nil {
                Button("Remove Shortcut") { quickShortcut = Data() }
            }
        }
    }

    @ViewBuilder private var quickTerminalSettings: some View {
        section("Window") {
            card {
                menu("Open on", $quickDisplay, [("Display containing mouse", ""), ("Primary display", "primary")],
                     roundIndicator: true, popupTitlePadding: 48)
                rule
                menu("Toolbar", $quickToolbar, [("Always show", ""), ("Show on hover", "onHover"), ("Hidden", "hidden")],
                     roundIndicator: true, popupTitlePadding: 48)
                rule
                row("Hide during screen sharing",
                    subtitle: "Leave the quick terminal out of screen sharing, recordings, and screenshots.",
                    subtitleSpacing: 4) {
                    Toggle("Hide during screen sharing", isOn: $quickHideSharing)
                        .labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(settingsControlTint)
                }
            }
        }
        section("Position") {
            card {
                menu("Pin to", $quickPin, [("Off", ""), ("Top", "top"), ("Left", "left"), ("Right", "right"), ("Bottom", "bottom")],
                     roundIndicator: true, popupTitlePadding: 48)
                if !quickPin.isEmpty {
                    let vertical = quickPin == "top" || quickPin == "bottom"
                    rule
                    percent("Width", quickTerminalSize($quickWidth, default: vertical ? 100 : 20))
                    rule
                    percent("Height", quickTerminalSize($quickHeight, default: vertical ? 20 : 100))
                }
            }
        }
        section("Style") {
            card {
                menu("Style", $quickStyle, [("Inherit", ""), ("Custom", "custom")],
                     roundIndicator: true, popupTitlePadding: 48)
                rule
                row("Pane style", minHeight: 40) {
                    SettingsSegmentedPicker(title: "Quick terminal pane style", comfortableValue: "", selection: $quickDensity)
                    .controlSize(.large)
                    .fixedSize()
                    .disabled(quickStyle != "custom")
                    .opacity(quickStyle == "custom" ? 1 : 0.5)
                }
                .offset(y: -2)
                rule
                percent("Transparency", Binding(get: { Double(quickTransparency) / 100 },
                                                 set: { quickTransparency = Int(($0 * 100).rounded()) }),
                        controlSize: .small)
                    .disabled(quickStyle != "custom")
            }
        }
    }

    private func quickTerminalSize(_ stored: Binding<Int>, default fallback: Int) -> Binding<Double> {
        Binding(get: { Double(stored.wrappedValue == 0 ? fallback : stored.wrappedValue) / 100 },
                set: { stored.wrappedValue = max(10, Int(($0 * 100).rounded())) })
    }

    @ViewBuilder private var tabsSettings: some View {
        section("Tab icons") {
            card {
                HStack(spacing: 0) {
                    HStack(spacing: 6) {
                        tabIconPreview("Feature work", selected: true)
                        tabIconPreview("Code review", selected: false)
                    }
                    .padding(2)
                    .background(color(dark: (34, 38, 44), light: (238, 238, 239)), in: Capsule())
                    Spacer()
                }
                .padding(.horizontal, 12)
                .frame(height: 54)
                .background(scheme == .dark && interfaceStyle.isGlass
                            ? color(dark: (25, 27, 31), light: (249, 249, 249))
                            : background, in: RoundedRectangle(cornerRadius: 6))
                .overlay {
                    RoundedRectangle(cornerRadius: 6).strokeBorder(.primary.opacity(interfaceStyle.isGlass ? 0.105 : 0.07))
                }
                .padding(.horizontal, -4)
                .padding(.top, 6)
                .accessibilityElement(children: .contain)
                .accessibilityLabel("Tab icons preview")
                row("Show tab icons", minHeight: 39) {
                    Slider(value: Binding(get: { Double(tabIconCount) }, set: { tabIconCount = Int($0) }), in: 0...5, step: 1) {
                        Text("Show tab icons")
                    }.labelsHidden().controlSize(.mini).frame(width: 160).tint(settingsControlTint)
                    Text("\(tabIconCount)").foregroundStyle(.secondary)
                }
                rule
                menu("Use color for tab icons", $tabIconColor, [("Always", ""), ("Never", "never")],
                     roundIndicator: true)
                rule
                menu("Shell icon theme", $shellIconTheme, [("Default", ""), ("Use theme", "themed")],
                     roundIndicator: true)
            }
        }
        section("Closing tabs") {
            card { menu("Closing last tab", $lastTabClose, [("Close session", ""), ("Keep session", "keepSession")],
                        roundIndicator: true) }
            Text("Applies when you close a session’s last tab and when the program in it exits. A kept session stays in the sidebar with no tabs until you open one.")
                .font(.caption).foregroundStyle(settingsFootnoteColor).padding(.horizontal, 10)
                .fixedSize(horizontal: false, vertical: true)
        }
        section("Horizontal tab behavior") {
            card { toggleRow("Tabs fill available space", value: $fillTabs, controlSize: .mini) }
        }
    }

    private func tabIconPreview(_ title: String, selected: Bool) -> some View {
        HStack(spacing: 6) {
            if tabIconCount > 0 {
                HStack(spacing: -12) {
                    if tabIconCount > 2 {
                        RoundedRectangle(cornerRadius: 5)
                            .fill(tabIconColor == "never" ? Color.secondary : Color.orange)
                            .frame(width: 17, height: 16)
                    }
                    if tabIconCount > 1 {
                        RoundedRectangle(cornerRadius: 5)
                            .fill(tabIconColor == "never" ? Color.gray : Color.cyan)
                            .frame(width: 17, height: 16)
                    }
                    Image("WorkspaceZshGlyph")
                        .resizable()
                        .frame(width: 14, height: 14)
                        .saturation(tabIconColor == "never" ? 0 : 1)
                        .frame(width: 23, height: 16)
                        .background(Color(red: 45 / 255, green: 48 / 255, blue: 52 / 255),
                                    in: RoundedRectangle(cornerRadius: 5))
                        .zIndex(1)
                }
                .environment(\.layoutDirection, .rightToLeft)
                .accessibilityHidden(true)
            }
            Text(title).font(.system(size: 13))
                .foregroundStyle(selected ? .primary : .secondary)
        }
        .padding(.horizontal, 10)
        .frame(height: 29)
        .background {
            if selected {
                if scheme == .light {
                    Capsule().fill(Color(white: 0.98))
                        .shadow(color: .black.opacity(0.18), radius: 2, y: 1)
                } else {
                    Capsule().fill(interfaceStyle.isGlass ? .black.opacity(0.3) : .primary.opacity(0.09))
                }
            }
        }
    }

    private var integrationsSettings: some View {
        section("Coding Agents") {
            card {
                HStack(spacing: 8) {
                    ForEach(["sparkle", "hexagon", "rectangle", "p.square"], id: \.self) { Image(systemName: $0) }
                    Spacer()
                }
                .foregroundStyle(.secondary)
                .frame(height: 18)
                .padding(.top, 9)
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Integrate with available agents").font(.system(size: 13))
                        Text("Installs a Spot skill and session hooks for supported agents.")
                            .font(.system(size: 11)).foregroundStyle(.secondary)
                    }
                    Spacer(minLength: 12)
                    Toggle("Integrate with available agents", isOn: Binding(
                        get: { integrationEnabled }, set: { enabled in
                            Task { await updateIntegration(enabled ? "setup" : "remove") }
                        }
                    )).labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(settingsControlTint).disabled(integrationBusy)
                }
                .frame(minHeight: 34)
                .padding(.top, 6)
                .padding(.bottom, 5)
            }
            Text(integrationError ?? "Teach Claude Code, Codex, OpenCode and Pi to use Spot.")
                .font(.caption2).foregroundStyle(.secondary).padding(.leading, 10)
        }
        .task { await updateIntegration(nil) }
    }

    @MainActor private func updateIntegration(_ change: String?) async {
        integrationBusy = true
        defer { integrationBusy = false }
        do {
            integrationEnabled = try await Task.detached {
                guard let binary = Bundle.main.url(forResource: "spot", withExtension: nil, subdirectory: "bin") else {
                    throw SpotError.message("The Spot app is missing its bundled server")
                }
                func skill(_ command: String) throws -> Data {
                    let process = Process()
                    let output = Pipe()
                    process.executableURL = binary
                    process.arguments = ["skill", command, "--json"]
                    process.standardOutput = output
                    process.standardError = FileHandle.nullDevice
                    try process.run()
                    let data = output.fileHandleForReading.readDataToEndOfFile()
                    process.waitUntilExit()
                    guard process.terminationStatus == 0 else { throw SpotError.message("Could not \(command) the Spot skill.") }
                    return data
                }
                if let change { _ = try skill(change) }
                let response = try JSONSerialization.jsonObject(with: skill("status")) as? [String: Any]
                let agents = response?["agents"] as? [[String: Any]] ?? []
                return agents.contains { ($0["state"] as? String) == "current" }
            }.value
            integrationError = nil
        } catch {
            integrationError = error.localizedDescription
        }
    }

    private static let remoteHostRowHeight: CGFloat = 51

    private func remoteHostTarget(at y: CGFloat) -> UUID? {
        guard y >= 0 else { return nil }
        let index = Int(y / (Self.remoteHostRowHeight + 1))
        return remoteHosts.hosts.indices.contains(index) ? remoteHosts.hosts[index].id : nil
    }

    private func settingsRemoteHostRow(_ host: SSHRemoteHost) -> some View {
        let failure = remoteHosts.failures[host.id]
        let index = remoteHosts.hosts.firstIndex(where: { $0.id == host.id })
        return HStack(spacing: 8) {
            Image(systemName: "line.3.horizontal")
                .font(.system(size: 10, weight: .medium))
                .foregroundStyle(.tertiary)
                .accessibilityHidden(true)
                .frame(width: 20, height: 28)
                .contentShape(Rectangle())
                .gesture(DragGesture(minimumDistance: 4, coordinateSpace: .named("remoteHostRows"))
                    .updating($remoteHostDropTarget) { drag, target, _ in
                        target = remoteHostTarget(at: drag.location.y)
                    }
                    .onEnded { drag in
                        guard let target = remoteHostTarget(at: drag.location.y), target != host.id else { return }
                        reorderRemoteHost(host.id, to: target)
                    })
                .overlay {
                    SettingsReorderAccessibility(
                        title: "Reorder \(host.title)",
                        moveUp: index.map { $0 > 0 } == true ? { moveRemoteHost(host.id, by: -1) } : nil,
                        moveDown: index.map { $0 + 1 < remoteHosts.hosts.count } == true
                            ? { moveRemoteHost(host.id, by: 1) } : nil
                    )
                }
            Image(systemName: host.displayIcon.symbol)
                .font(.system(size: 18, weight: .medium))
                .foregroundStyle(color(dark: (111, 116, 121), light: (153, 156, 160)))
                .frame(width: 32, height: 32)
                .background(color(dark: (30, 34, 40), light: (225, 226, 226)), in: RoundedRectangle(cornerRadius: 9))
                .overlay(alignment: .topTrailing) {
                    if failure != nil {
                        Circle().fill(.orange).frame(width: 7, height: 7).padding(4)
                    }
                }
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(host.title).font(.system(size: 13)).foregroundStyle(settingsPrimaryLabelColor).lineLimit(1)
                HStack(spacing: 4) {
                    Text(host.addressText)
                        .foregroundStyle(settingsSecondaryLabelColor)
                        .lineLimit(1)
                        .frame(maxWidth: 183, alignment: .leading)
                        .fixedSize(horizontal: true, vertical: false)
                    if let failure {
                        Text("·").foregroundStyle(.secondary).accessibilityHidden(true)
                        Button("Couldn’t connect") { remoteHosts.selectedFailure = failure }
                            .buttonStyle(.plain).foregroundStyle(color(dark: (232, 161, 0), light: (146, 77, 14)))
                            .accessibilityLabel("Couldn’t connect, connection details for \(host.title)")
                    }
                }
                .font(.system(size: 11))
            }
            .offset(y: 0.5)
            Spacer(minLength: 5)
            if failure != nil, let retryRemoteHost {
                Button { retryRemoteHost(host) } label: {
                    Text("Retry")
                        .font(.system(size: 10))
                        .foregroundStyle(.orange)
                        .offset(y: 1)
                        .frame(width: 42, height: 20)
                        .background(color(dark: (52, 39, 29), light: (244, 227, 212)), in: Capsule())
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .padding(.trailing, 4)
            }
            Button { hostEditor = .init(host) } label: {
                Image(systemName: "info.circle").font(.system(size: 18)).foregroundStyle(.secondary)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Host Details")
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(host.title)
        .frame(height: Self.remoteHostRowHeight)
        .background {
            if remoteHostDropTarget == host.id {
                RoundedRectangle(cornerRadius: 8).fill(settingsControlTint.opacity(0.15))
            }
        }
        .contentShape(Rectangle())
        .contextMenu {
            Button("Move Up") { moveRemoteHost(host.id, by: -1) }
                .disabled(index == nil || index == 0)
            Button("Move Down") { moveRemoteHost(host.id, by: 1) }
                .disabled(index == nil || index == remoteHosts.hosts.count - 1)
        }
    }

    private func moveRemoteHost(_ id: UUID, by offset: Int) {
        guard let index = remoteHosts.hosts.firstIndex(where: { $0.id == id }),
              remoteHosts.hosts.indices.contains(index + offset) else { return }
        reorderRemoteHost(id, to: remoteHosts.hosts[index + offset].id)
    }

    private func reorderRemoteHost(_ id: UUID, to target: UUID) {
        try? withAnimation { try remoteHosts.move(id, to: target) }
    }

    private var settingsFootnoteColor: Color { color(dark: (120, 125, 132), light: (140, 142, 144)) }

    private var settingsSecondaryLabelColor: Color { color(dark: (130, 135, 140), light: (105, 109, 113)) }

    private func section<Content: View>(_ title: String, subtitle: String? = nil, status: String? = nil,
                                        titleWeight: Font.Weight = .semibold, fixedSubtitleLine: Bool = false,
                                        @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                let heading = Text(title).fontWeight(titleWeight)
                let suffix = Text(status ?? "").foregroundColor(settingsSecondaryLabelColor)
                (heading + suffix).font(.system(size: 13))
                    .accessibilityAddTraits(.isHeader)
                if let subtitle {
                    Text(subtitle)
                        .font(fixedSubtitleLine ? .system(size: 11) : .caption)
                        .foregroundStyle(.secondary)
                        .frame(height: fixedSubtitleLine ? 13 : nil, alignment: .top)
                }
            }
            .padding(.leading, 10)
            content()
        }
    }

    private func card<Content: View>(@ViewBuilder content: () -> Content) -> some View {
        VStack(spacing: 0, content: content)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, 10)
            .background(cardColor, in: RoundedRectangle(cornerRadius: 12))
    }

    private var rule: some View {
        Rectangle().fill(color(dark: (41, 45, 50), light: (225, 226, 228))).frame(height: 1)
    }

    private func row<Content: View>(_ title: String, subtitle: String? = nil, minHeight: CGFloat? = nil,
                                    prominentSubtitle: Bool = false, subtitleSpacing: CGFloat = 2,
                                    labelOffset: CGFloat = 0,
                                    @ViewBuilder content: () -> Content) -> some View {
        HStack {
            VStack(alignment: .leading, spacing: subtitleSpacing) {
                Text(title)
                if let subtitle {
                    Text(subtitle).font(prominentSubtitle ? .system(size: 11) : .caption)
                        .foregroundStyle(prominentSubtitle ? settingsSecondaryLabelColor : settingsFootnoteColor)
                }
            }
            .offset(y: labelOffset)
            Spacer(minLength: 12)
            content()
        }
        .font(.system(size: 13))
        .frame(minHeight: minHeight ?? (subtitle == nil ? 38 : 45))
    }

    private func toggleRow(_ title: String, value: Binding<Bool>, subtitle: String? = nil,
                           minHeight: CGFloat? = nil, subtitleSpacing: CGFloat = 2, labelOffset: CGFloat = 0,
                           controlSize: ControlSize = .mini, prominentSubtitle: Bool = false) -> some View {
        row(title, subtitle: subtitle, minHeight: minHeight, prominentSubtitle: prominentSubtitle,
            subtitleSpacing: subtitleSpacing, labelOffset: labelOffset) {
            Toggle(title, isOn: value).labelsHidden().toggleStyle(.switch).controlSize(controlSize).tint(settingsControlTint)
        }
    }

    private var settingsControlTint: Color { color(dark: (47, 130, 251), light: (0, 89, 233)) }

    private var serverActionTint: Color { color(dark: (36, 128, 255), light: (0, 89, 233)) }

    private var serverActionForeground: Color { scheme == .dark ? sidebarColor : .white }

    private var settingsPrimaryLabelColor: Color {
        scheme == .dark ? Color(red: 230/255, green: 237/255, blue: 243/255) : .primary
    }

    private func iconColor(_ page: SettingsDestination) -> Color {
        switch page {
        case .server: .pink
        case .general: .gray
        case .remoteHosts: .purple
        case .appearance: .indigo
        case .themes: .pink
        case .fontSize: .green
        case .shortcuts: .gray
        case .integrations: .purple
        case .notifications: .orange
        case .developer: .blue
        case .advancedFont, .customizePanes, .customizeQuickTerminal, .customizeTabs: .indigo
        }
    }

    private func sidebarIcon(_ page: SettingsDestination) -> some View {
        let isServer = page == .server
        let shape = RoundedRectangle(cornerRadius: isServer ? 14 : 5)
        return ZStack {
            shape.fill(sidebarIconGradient(page))
            switch page {
            case .server:
                Circle().fill(.indigo.gradient).frame(width: 19, height: 19)
                Image(systemName: "server.rack").font(.system(size: 10, weight: .semibold))
            case .appearance:
                RoundedRectangle(cornerRadius: 3)
                    .fill(color(dark: (34, 34, 35), light: (244, 246, 249)))
                    .padding(.horizontal, 2).padding(.vertical, 3)
                    .overlay {
                        RoundedRectangle(cornerRadius: 3)
                            .strokeBorder(color(dark: (100, 108, 117), light: (158, 170, 183)))
                            .padding(.horizontal, 2).padding(.vertical, 3)
                    }
                HStack(spacing: 1) {
                    ForEach([Color.red, .yellow, .green], id: \.self) {
                        Circle().fill($0).frame(width: 3, height: 3)
                    }
                }
                .offset(x: -1, y: -4)
                HStack(spacing: 1) {
                    ForEach(0..<3) { _ in
                        RoundedRectangle(cornerRadius: 1)
                            .fill(color(dark: (68, 78, 90), light: (191, 204, 219)))
                    }
                }
                .frame(width: 14, height: 7).offset(y: 3)
            case .themes:
                Circle()
                    .fill(AngularGradient(colors: [.purple, .red, .orange, .yellow, .cyan, .blue, .purple],
                                          center: .center))
                    .overlay { Circle().strokeBorder(.white.opacity(0.7), lineWidth: 0.6) }
                    .frame(width: 17, height: 17)
                Image(systemName: page.systemImage).font(.system(size: 10, weight: .medium))
            case .fontSize:
                Image(systemName: "chevron.right")
                    .font(.system(size: 10, weight: .semibold)).offset(x: -2)
                    .foregroundStyle(Color(nsColor: SettingsTheme.color(0xb4f6a5)))
                Capsule().fill(Color(nsColor: SettingsTheme.color(0x79b36b)))
                    .frame(width: 5, height: 1).offset(x: 5, y: 4)
            case .integrations:
                Image(systemName: page.systemImage)
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(color(dark: (235, 231, 238), light: (81, 76, 89)))
            case .developer:
                Image(systemName: page.systemImage)
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(Color(nsColor: SettingsTheme.color(0xf4f7fb)))
            default:
                Image(systemName: page == .shortcuts ? "command" : page.systemImage)
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(page == .shortcuts
                        ? color(dark: (255, 255, 255), light: (85, 88, 92)) : .white)
            }
        }
        .foregroundStyle(.white)
        .frame(width: isServer ? 28 : 20, height: isServer ? 28 : 20)
        .overlay { shape.strokeBorder(.white.opacity(0.16)) }
        .offset(y: page == .shortcuts || page == .notifications ? -1 : 0)
        .accessibilityHidden(true)
    }

    private func sidebarIconGradient(_ page: SettingsDestination) -> LinearGradient {
        let colors: [Color]
        switch page {
        case .server: colors = [.orange, .pink, .purple, .cyan, .yellow]
        case .general: colors = [Color(nsColor: SettingsTheme.color(0xb0b7be)), Color(nsColor: SettingsTheme.color(0x8e939c))]
        case .remoteHosts: colors = [Color(nsColor: SettingsTheme.color(0xda6aff)), Color(nsColor: SettingsTheme.color(0xbb36fe))]
        case .appearance: colors = [color(dark: (60, 61, 62), light: (244, 246, 249)),
                                    color(dark: (23, 23, 23), light: (226, 229, 234))]
        case .themes: colors = [.purple, .pink, .orange, .yellow]
        case .fontSize: colors = [Color(nsColor: SettingsTheme.color(0x394b36)), Color(nsColor: SettingsTheme.color(0x182014))]
        case .shortcuts: colors = [color(dark: (109, 110, 110), light: (244, 246, 249)),
                                   color(dark: (76, 79, 82), light: (225, 227, 233))]
        case .integrations: colors = [color(dark: (57, 53, 62), light: (255, 240, 235)),
                                      color(dark: (37, 28, 45), light: (255, 228, 249)),
                                      color(dark: (22, 22, 22), light: (237, 238, 248))]
        case .notifications: colors = [Color(nsColor: SettingsTheme.color(0xff8a62)), Color(nsColor: SettingsTheme.color(0xff4c21))]
        case .developer: colors = [Color(nsColor: SettingsTheme.color(0xc6d5df)), Color(nsColor: SettingsTheme.color(0x879fb3))]
        default: return LinearGradient(colors: [iconColor(page).opacity(0.72), iconColor(page)], startPoint: .top, endPoint: .bottom)
        }
        return LinearGradient(colors: colors, startPoint: .top, endPoint: .bottom)
    }
}
