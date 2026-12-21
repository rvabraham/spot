import AppKit
import Carbon
import IOKit.hidsystem
import Metal
import QuartzCore
import SwiftUI

enum TerminalColors {
    static let background = NSColor(name: nil) { appearance in
        appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
            ? NSColor(srgbRed: 0.055, green: 0.067, blue: 0.094, alpha: 1) : .white
    }
    static let foreground = NSColor(name: nil) { appearance in
        appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
            ? NSColor(srgbRed: 0.88, green: 0.89, blue: 0.90, alpha: 1) : .textColor
    }
}

enum TerminalRenderDiagnostics {
    static let enabled = ProcessInfo.processInfo.environment["SPOT_DEBUG_TERMINAL_RENDER"] == "1"
    static let probe = "SPOT_RENDER_PROBE"

    static func log(_ message: @autoclosure () -> String) {
        if enabled { fputs("terminal-render: \(message())\n", stderr) }
    }
}

enum TerminalSelectionColor: String, CaseIterable {
    case theme = "Theme", cellForeground = "Cell Foreground", cellBackground = "Cell Background"

    static var choices: [(String, String)] { allCases.map { ($0.rawValue, $0.rawValue) } }
    static let actionValues = ["theme": theme.rawValue, "cell_foreground": cellForeground.rawValue,
                               "cell_background": cellBackground.rawValue]

    func resolve(theme: NSColor, foreground: NSColor, background: NSColor) -> NSColor {
        switch self {
        case .theme: theme
        case .cellForeground: foreground
        case .cellBackground: background
        }
    }
}

struct NativeTerminalView: NSViewRepresentable {
    @ObservedObject var pane: TerminalPane
    @ObservedObject var workspace: Workspace
    let focused: Bool
    let glassTint: CGFloat
    let showsBackdrop: Bool
    @AppStorage(WorkspacePreference.paddingX) private var paddingX = 8.0
    @AppStorage(WorkspacePreference.paddingY) private var paddingY = 8.0
    @AppStorage(WorkspacePreference.terminalPaddingColor) private var paddingColor = ""
    @AppStorage(WorkspacePreference.focusFollowsMouse) private var focusFollowsMouse = false
    @AppStorage(WorkspacePreference.inactiveContent) private var inactiveContent = 0.7
    @AppStorage(TerminalCursorShape.preferenceKey) private var cursorShape = TerminalCursorShape.block
    @AppStorage(TerminalCursorShape.forcePreferenceKey) private var forceCursorShape = false
    @AppStorage(TerminalCursorBlinkSpeed.preferenceKey) private var cursorBlinkSpeed = TerminalCursorBlinkSpeed.normal
    @AppStorage(TerminalCursorBlinkSpeed.intervalKey) private var cursorBlinkInterval = TerminalCursorBlinkSpeed.defaultInterval
    @AppStorage(WorkspacePreference.cursorShader) private var cursorShader = ""
    @AppStorage(WorkspacePreference.cursorShadersEnabled) private var cursorShadersEnabled = false
    @AppStorage(WorkspacePreference.darkTheme) private var darkTheme = "merino-dark"
    @AppStorage(WorkspacePreference.lightTheme) private var lightTheme = "merino-light"
    @AppStorage(WorkspacePreference.terminalDisplayP3) private var displayP3 = false
    @AppStorage(WorkspacePreference.terminalMinimumContrast) private var minimumContrast = true
    @AppStorage(TerminalBoldBrightMode.preferenceKey) private var boldBrightMode = ""
    @AppStorage(TerminalBoldBrightMode.legacyPreferenceKey) private var legacyBoldBright = false
    @AppStorage(WorkspacePreference.terminalForceThemePalette) private var forceThemePalette = false
    @AppStorage(SettingsTheme.importedKey) private var importedThemes = Data()
    @AppStorage(WorkspacePreference.characterSpacing) private var characterSpacing = "0"
    @AppStorage(WorkspacePreference.characterSpacingUnit) private var characterSpacingUnit = TerminalCharacterSpacingUnit.pixels
    @AppStorage(WorkspacePreference.terminalLigatures) private var ligatures = true
    @AppStorage(WorkspacePreference.terminalBold) private var bold = true
    @AppStorage(WorkspacePreference.terminalItalic) private var italic = true
    @AppStorage(WorkspacePreference.terminalSmoothing) private var fontSmoothing = false
    @AppStorage(WorkspacePreference.terminalFontName) private var fontName = TerminalFontOptions.defaultFace
    @AppStorage(WorkspacePreference.terminalBoldFace) private var boldFace = ""
    @AppStorage(WorkspacePreference.terminalItalicFace) private var italicFace = ""
    @AppStorage(WorkspacePreference.terminalBoldItalicFace) private var boldItalicFace = ""
    @AppStorage(WorkspacePreference.terminalBaseItalic) private var baseItalic = false
    @AppStorage(WorkspacePreference.terminalLineHeight) private var lineHeight = 100.0
    @AppStorage(TerminalOptionKey.preferenceKey) private var optionKey = TerminalOptionKey.automatic
    @AppStorage(WorkspacePreference.cursorThickness) private var cursorThickness = 1.0
    @AppStorage(WorkspacePreference.roundCursor) private var roundCursor = false
    @AppStorage(WorkspacePreference.smoothCursorMovement) private var smoothCursorMovement = false
    @AppStorage(WorkspacePreference.smoothTerminalResizing) private var smoothResizing = true
    @AppStorage(WorkspacePreference.smoothTerminalScrolling) private var smoothScrolling = false
    @AppStorage(WorkspacePreference.terminalCopyOnSelection) private var copyOnSelection = false
    @AppStorage(WorkspacePreference.terminalAnimateCopy) private var animateCopy = true
    @AppStorage(WorkspacePreference.terminalSelectionForeground) private var selectionForeground = TerminalSelectionColor.theme.rawValue
    @AppStorage(WorkspacePreference.terminalSelectionBackground) private var selectionBackground = TerminalSelectionColor.theme.rawValue
    @AppStorage(WorkspacePreference.terminalRoundSelection) private var roundSelection = true
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeNSView(context: Context) -> PlatformRenderView { PlatformRenderView() }

    func updateNSView(_ view: PlatformRenderView, context: Context) {
        _ = pane.revision
        view.surface = pane.surface
        view.surface?.defaultCursorShape = cursorShape
        view.surface?.forceCursorShape = forceCursorShape
        view.configureCursorBlink(speed: cursorBlinkSpeed, interval: cursorBlinkInterval)
        view.fontSize = workspace.fontSize
        view.darkTheme = darkTheme
        view.lightTheme = lightTheme
        view.displayP3 = displayP3
        view.minimumContrast = minimumContrast
        view.boldBrightMode = TerminalBoldBrightMode(value: boldBrightMode, legacyEnabled: legacyBoldBright)
        view.forceThemePalette = forceThemePalette
        view.importedThemes = SettingsTheme.imported(from: importedThemes)
        view.darkGlassTint = glassTint
        view.showsBackdrop = showsBackdrop
        view.textOpacity = focused ? 1 : Float(inactiveContent)
        view.characterSpacing = CGFloat(Int(characterSpacing) ?? 0)
        view.characterSpacingUnit = characterSpacingUnit
        view.fontOptions = .init(ligatures: ligatures, bold: bold, italic: italic, smoothing: fontSmoothing,
                                 fontName: fontName, boldFace: boldFace, italicFace: italicFace, boldItalicFace: boldItalicFace,
                                 fallbackFonts: UserDefaults.standard.stringArray(forKey: WorkspacePreference.terminalFallbacks) ?? [],
                                 baseItalic: baseItalic)
        view.lineHeight = lineHeight
        view.optionKey = optionKey
        view.cursorThickness = cursorThickness
        view.roundCursor = roundCursor
        view.smoothCursorMovement = smoothCursorMovement && !reduceMotion
        view.smoothResizing = smoothResizing && !reduceMotion
        view.smoothScrolling = smoothScrolling && !workspace.showFind
        view.copyOnSelection = copyOnSelection
        view.animateCopy = animateCopy && !reduceMotion
        view.roundSelection = roundSelection
        view.surface?.selectionForeground = TerminalSelectionColor(rawValue: selectionForeground) ?? .theme
        view.surface?.selectionBackground = TerminalSelectionColor(rawValue: selectionBackground) ?? .theme
        view.padding = CGSize(width: paddingX, height: paddingY)
        view.extendCellBackgroundsIntoPadding = paddingColor == "extend-always"
        view.cometEnabled = cursorShadersEnabled && cursorShader == "comet"
        view.focusFollowsMouse = focusFollowsMouse && !workspace.palette && !workspace.sessionPicker
        view.input = { [weak workspace] in workspace?.terminal("write", pane: pane.id, args: ["data": $0]) }
        if let surface = view.surface {
            surface.readClipboard = { [weak view, weak surface] in
                guard let view, view.surface === surface else { return nil }
                return view.clipboardTextForTerminal()
            }
            surface.sendClipboardReply = { [weak view, weak surface] in
                guard let view, view.surface === surface else { return }
                view.input?($0)
            }
        }
        view.acceptsLocalPasteFiles = workspace.currentRemoteHost == nil
        view.uploadPaste = workspace.currentRemoteHost == nil ? nil : { [weak workspace] pasteboard in
            workspace?.uploadPaste(from: pasteboard, pane: pane.id) == true
        }
        view.focus = { [weak workspace] in workspace?.focus(pane.id) }
        view.openRemoteLink = workspace.canForwardPort ? { [weak workspace] in workspace?.openRemoteLink($0) } : nil
        view.resize = { [weak workspace, weak pane] geometry in
            guard let pane, pane.resized(geometry) else { return }
            workspace?.terminal("resize", pane: pane.id, args: geometry)
        }
        view.wantsFocus = focused && !workspace.palette && !workspace.activityVisible && !workspace.sessionPicker
        view.requestRender()
        view.needsLayout = true
    }
}

enum TerminalOptionKey: String, CaseIterable {
    static let preferenceKey = "Workspace.terminalOptionKeyBehavior"
    case automatic, composesCharacters = "composes-characters", sendsAlt = "sends-alt"
    case leftSendsAlt = "left-sends-alt", rightSendsAlt = "right-sends-alt"

    init?(rawValue: String) {
        if rawValue == "special-keys" {
            self = .composesCharacters
        } else if let mode = Self.allCases.first(where: { $0.rawValue == rawValue }) {
            self = mode
        } else {
            return nil
        }
    }

    var title: String {
        switch self {
        case .automatic: "Automatic"
        case .composesCharacters: "Composes Characters"
        case .sendsAlt: "Sends Alt"
        case .leftSendsAlt: "Left sends Alt"
        case .rightSendsAlt: "Right sends Alt"
        }
    }

    private static var keyboardLayout: String? {
        guard let source = TISCopyCurrentKeyboardLayoutInputSource()?.takeRetainedValue(),
              let identifier = TISGetInputSourceProperty(source, kTISPropertyInputSourceID) else { return nil }
        return Unmanaged<CFString>.fromOpaque(identifier).takeUnretainedValue() as String
    }

    func text(for event: NSEvent) -> String? {
        let option = event.modifierFlags.contains(.option)
        return text(characters: event.characters, option: option,
                    withoutOption: option ? event.characters(byApplyingModifiers: event.modifierFlags.subtracting(.option)) : nil,
                    deviceModifiers: event.modifierFlags.rawValue,
                    keyboardLayout: self == .automatic && option ? Self.keyboardLayout : nil)
    }

    func text(characters: String?, option: Bool, withoutOption: String?, deviceModifiers: UInt = 0,
              keyboardLayout: String? = nil) -> String? {
        let sendsAlt = switch self {
        case .automatic: keyboardLayout == "com.apple.keylayout.US" || keyboardLayout == "com.apple.keylayout.ABC"
        case .composesCharacters: false
        case .sendsAlt: true
        case .leftSendsAlt: deviceModifiers & UInt(NX_DEVICELALTKEYMASK) != 0
        case .rightSendsAlt: deviceModifiers & UInt(NX_DEVICERALTKEYMASK) != 0
        }
        guard sendsAlt, option, let withoutOption, !withoutOption.isEmpty else { return characters }
        return "\u{1b}" + withoutOption
    }
}

final class PlatformRenderView: NSView {
    private final class ScrollThumb: NSView {
        override func hitTest(_ point: NSPoint) -> NSView? { nil }
    }

    static func cursorBlinkDelay(blinking: Bool, visible: Bool, speed: TerminalCursorBlinkSpeed = .normal,
                                 interval: Int = TerminalCursorBlinkSpeed.defaultInterval) -> TimeInterval? {
        guard blinking else { return nil }
        switch speed {
        case .off: return nil
        case .slow: return visible ? 0.8167 : 0.8164
        case .normal: return visible ? 0.5624 : 0.5634
        case .fast: return visible ? 0.2939 : 0.2886
        case .custom:
            let range = TerminalCursorBlinkSpeed.intervalRange
            return Double(min(range.upperBound, max(range.lowerBound, interval))) / 1000 + 0.066
        }
    }
    var surface: TerminalSurface?
    var fontSize: CGFloat = 12
    var darkTheme = "merino-dark"
    var lightTheme = "merino-light"
    var displayP3 = false
    var minimumContrast = true
    var boldBrightMode = TerminalBoldBrightMode.off
    var forceThemePalette = false
    var importedThemes: [SettingsTheme] = []
    var darkGlassTint: CGFloat = 0
    var textOpacity: Float = 1
    var showsBackdrop = false {
        didSet { layer?.isOpaque = isOpaque }
    }
    var characterSpacing: CGFloat = 0
    var characterSpacingUnit = TerminalCharacterSpacingUnit.pixels
    var fontOptions = TerminalFontOptions(fontName: TerminalFontOptions.defaultFace)
    var lineHeight = 100.0
    var optionKey = TerminalOptionKey.automatic
    var cursorThickness = 1.0
    var roundCursor = false
    var smoothCursorMovement = false
    var smoothResizing = true
    var smoothScrolling = false {
        didSet { if oldValue != smoothScrolling { scrollRemainder = 0 } }
    }
    private var scrollRemainder: CGFloat = 0
    var input: ((String) -> Void)?
    var acceptsLocalPasteFiles = true
    var uploadPaste: ((NSPasteboard) -> Bool)?
    var focus: (() -> Void)?
    var openRemoteLink: ((String) -> Void)?
    var copyOnSelection = false
    var animateCopy = false
    var roundSelection = false
    private var selecting = false
    var resize: (([String: Int]) -> Void)?
    var observeDrawable: ((CAMetalDrawable, MTLCommandBuffer) -> Void)?
    var wantsFocus = false {
        didSet {
            guard wantsFocus && !oldValue else { return }
            DispatchQueue.main.async { [weak self] in
                guard let self, self.wantsFocus else { return }
                self.window?.makeFirstResponder(self)
            }
        }
    }
    var padding = CGSize(width: 8, height: 8)
    var extendCellBackgroundsIntoPadding = false
    var cometEnabled = false
    var focusFollowsMouse = false
    private var focusTracking: NSTrackingArea?
    private var renderer: TerminalMetalRenderer?
    private var renderPending = false
    private var resizeUpdatePending = false
    private var cursorTimer: Timer?
    private var cursorBlinkVisible = true
    private var cursorBlinkSpeed = TerminalCursorBlinkSpeed.normal
    private var cursorBlinkInterval = TerminalCursorBlinkSpeed.defaultInterval
    private let scrollThumb = ScrollThumb()
    private var hideScrollThumb: DispatchWorkItem?

    override var acceptsFirstResponder: Bool { true }
    override var isFlipped: Bool { true }
    override var isOpaque: Bool { !showsBackdrop }

    override init(frame: CGRect) {
        super.init(frame: frame)
        setAccessibilityElement(true)
        setAccessibilityRole(.textArea)
        setAccessibilityLabel("Terminal")
        wantsLayer = true
    }

    required init?(coder: NSCoder) { nil }

    deinit { cursorTimer?.invalidate() }

    private var font: NSFont { fontOptions.font(size: fontSize) }
    private func cellPixels(scale: CGFloat) -> CGSize {
        let width = TerminalFontOptions.cellWidth(advance: TerminalFontOptions.cellAdvance(for: font),
                                                  spacing: characterSpacing, unit: characterSpacingUnit, scale: scale)
        return CGSize(width: width,
                      height: (fontOptions.lineHeight(size: fontSize, percent: lineHeight) * scale).rounded())
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        if let window {
            NotificationCenter.default.removeObserver(self, name: NSWindow.didBecomeKeyNotification, object: window)
            NotificationCenter.default.removeObserver(self, name: NSWindow.didResignKeyNotification, object: window)
        }
        updateCursorTimer(blinking: false)
        super.viewWillMove(toWindow: newWindow)
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if let window {
            NotificationCenter.default.addObserver(self, selector: #selector(windowFocusChanged),
                                                   name: NSWindow.didBecomeKeyNotification, object: window)
            NotificationCenter.default.addObserver(self, selector: #selector(windowFocusChanged),
                                                   name: NSWindow.didResignKeyNotification, object: window)
        }
        if wantsFocus { window?.makeFirstResponder(self) }
        requestRender()
    }

    @objc private func windowFocusChanged(_ notification: Notification) { requestRender() }

    private func updateCursorTimer(blinking: Bool) {
        if cursorTimer == nil, let delay = Self.cursorBlinkDelay(blinking: blinking, visible: cursorBlinkVisible,
                                                                speed: cursorBlinkSpeed, interval: cursorBlinkInterval) {
            let timer = Timer(timeInterval: delay, repeats: false) { [weak self] _ in
                guard let self else { return }
                self.cursorTimer = nil
                self.cursorBlinkVisible.toggle()
                self.requestRender()
                self.updateCursorTimer(blinking: self.cursorShouldBlink)
            }
            cursorTimer = timer
            RunLoop.main.add(timer, forMode: .common)
        } else if !blinking {
            cursorTimer?.invalidate()
            cursorTimer = nil
            cursorBlinkVisible = true
        }
    }

    private var cursorShouldBlink: Bool {
        cursorBlinkSpeed != .off && wantsFocus && window?.isKeyWindow == true && surface?.cursor?.blinking == true
    }

    func configureCursorBlink(speed: TerminalCursorBlinkSpeed, interval: Int) {
        guard speed != cursorBlinkSpeed || interval != cursorBlinkInterval else { return }
        cursorBlinkSpeed = speed
        cursorBlinkInterval = interval
        resetCursorBlink()
    }

    func resetCursorBlink() {
        updateCursorTimer(blinking: false)
        updateCursorTimer(blinking: cursorShouldBlink)
        requestRender()
    }

    override func viewDidChangeBackingProperties() {
        super.viewDidChangeBackingProperties()
        needsLayout = true
        requestRender()
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        requestRender()
    }

    override func makeBackingLayer() -> CALayer {
        let layer = CAMetalLayer()
        layer.device = MTLCreateSystemDefaultDevice()
        layer.pixelFormat = .bgra8Unorm
        layer.colorspace = TerminalColorOptions(displayP3: displayP3).colorSpace
        layer.isOpaque = isOpaque
        return layer
    }

    override func layout() {
        super.layout()
        if !scrollThumb.isHidden, scrollThumb.superview != nil { updateScrollThumb() }
        requestRender()
        guard let geometry = gridGeometry else { return }
        DispatchQueue.main.async { [weak self] in self?.resize?(geometry) }
    }

    var gridGeometry: [String: Int]? {
        guard bounds.width > padding.width * 2, bounds.height > padding.height * 2 else { return nil }
        let scale = window?.backingScaleFactor ?? 1
        let cell = cellPixels(scale: scale)
        return ["columns": max(1, Int((bounds.width - padding.width * 2) * scale / cell.width)),
                        "rows": max(1, Int((bounds.height - padding.height * 2) * scale / cell.height)),
                        "cell_width_px": Int(cell.width), "cell_height_px": Int(cell.height)]
    }

    func requestRender() {
        guard !renderPending else { return }
        renderPending = true
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.renderPending = false
            self.renderFrame()
        }
    }

    private func renderFrame() {
        guard surface?.holdsPresentation != true else { return }
        guard let window, window.isVisible, let layer = layer as? CAMetalLayer, let device = layer.device,
              bounds.width > 0, bounds.height > 0 else {
            TerminalRenderDiagnostics.log("skipped window=\(self.window != nil) bounds=\(bounds) layer=\(type(of: layer))")
            return
        }
        let scale = window.backingScaleFactor
        let dark = effectiveAppearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
        var colors = TerminalColorOptions(displayP3: displayP3, minimumContrast: minimumContrast,
                                          boldBrightColors: boldBrightMode.isEnabled(dark: dark))
        if layer.colorspace != colors.colorSpace { layer.colorspace = colors.colorSpace }
        layer.contentsScale = scale
        let drawableSize = CGSize(width: ceil(bounds.width * scale), height: ceil(bounds.height * scale))
        if layer.drawableSize != drawableSize { layer.drawableSize = drawableSize }
        do {
            if renderer == nil { renderer = try TerminalMetalRenderer(device: device, pixelFormat: layer.pixelFormat) }
            guard let renderer, let drawable = layer.nextDrawable() else {
                TerminalRenderDiagnostics.log("no drawable on \(device.name), size=\(layer.drawableSize)")
                return
            }
            let cell = cellPixels(scale: scale)
            var fg = NSColor.black
            var bg = NSColor.white
            effectiveAppearance.performAsCurrentDrawingAppearance {
                fg = TerminalColors.foreground.usingColorSpace(.sRGB) ?? fg
                bg = TerminalColors.background.usingColorSpace(.sRGB) ?? bg
                let selected = dark ? darkTheme : lightTheme
                let imported = importedThemes.first { $0.id == selected }
                let builtIn = dark ? SettingsTheme.dark : SettingsTheme.light
                if let theme = imported ?? builtIn.first(where: { $0.id == selected }) {
                    fg = SettingsTheme.color(theme.foreground)
                    bg = SettingsTheme.color(theme.background)
                }
                if forceThemePalette {
                    let theme = imported ?? builtIn.first(where: { $0.id == selected }) ?? builtIn[0]
                    colors.textPalette = TerminalColorOptions.ansiPalette(theme.palette)
                }
                surface?.themePalette = imported?.palette ?? []
            }
            let programBackground = surface?.programBackground
            bg = programBackground ?? renderBackground(theme: bg)
            colors.textOpacity = textOpacity
            let copyPulse = animateCopy ? surface?.selectionCopiedAt.map {
                Float(max(0, 1 - (ProcessInfo.processInfo.systemUptime - $0) / 0.22))
            } ?? 0 : 0
            let animating = try renderer.present(surface: surface, drawable: drawable,
                                                cellSize: cell,
                                                fontSize: fontSize * scale,
                                                origin: CGPoint(x: padding.width * scale, y: padding.height * scale),
                                                foreground: fg, background: bg,
                                                transparentBackground: showsBackdrop && programBackground == nil,
                                                extendCellBackgroundsIntoPadding: extendCellBackgroundsIntoPadding,
                                                smoothResizing: smoothResizing, cursorThickness: cursorThickness,
                                                cursorRadius: roundCursor ? Float(2 * scale) : 0,
                                                smoothCursorMovement: smoothCursorMovement,
                                                selectionRadius: roundSelection ? Float(3 * scale) : 0, copyPulse: copyPulse,
                                                focused: wantsFocus && window.isKeyWindow, blinkVisible: cursorBlinkVisible,
                                                cometEnabled: cometEnabled, fontOptions: fontOptions, colorOptions: colors,
                                                observeDrawable: observeDrawable)
            updateCursorTimer(blinking: cursorShouldBlink)
            if (animating || copyPulse > 0) && !resizeUpdatePending {
                resizeUpdatePending = true
                DispatchQueue.main.asyncAfter(deadline: .now() + 1.0 / 60.0) { [weak self] in
                    self?.resizeUpdatePending = false
                    self?.requestRender()
                }
            }
        } catch {
            TerminalRenderDiagnostics.log("update failed: \(error)")
            setAccessibilityValue(error.localizedDescription)
        }
    }

    func renderBackground(theme: NSColor) -> NSColor {
        Self.tintedBackground(theme, tint: darkGlassTint)
    }

    static func glassTint(scheme: ColorScheme, style: SettingsInterfaceStyle, focused: Bool) -> CGFloat {
        scheme == .dark && style.isGlass ? (focused ? 0.016 : 0.053) : 0
    }

    static func tintedBackground(_ color: NSColor, tint: CGFloat) -> NSColor {
        guard tint > 0, let rgb = color.usingColorSpace(.sRGB) else { return color }
        return NSColor(srgbRed: rgb.redComponent + (1 - rgb.redComponent) * tint,
                       green: rgb.greenComponent + (1 - rgb.greenComponent) * tint,
                       blue: rgb.blueComponent + (1 - rgb.blueComponent) * tint,
                       alpha: rgb.alphaComponent)
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let focusTracking { removeTrackingArea(focusTracking) }
        let area = NSTrackingArea(rect: .zero, options: [.mouseEnteredAndExited, .inVisibleRect, .activeInKeyWindow],
                                  owner: self, userInfo: nil)
        addTrackingArea(area)
        focusTracking = area
    }

    override func mouseEntered(with event: NSEvent) {
        if focusFollowsMouse { focus?() }
    }

    override func mouseDown(with event: NSEvent) {
        focus?()
        window?.makeFirstResponder(self)
        selecting = false
        if event.clickCount == 1, event.modifierFlags.contains(.command) {
            let location = convert(event.locationInWindow, from: nil)
            let scale = window?.backingScaleFactor ?? 1
            let cell = cellPixels(scale: scale)
            let x = (location.x - padding.width) * scale / cell.width
            let y = (location.y - padding.height) * scale / cell.height
            if x >= 0, y >= 0, let link = surface?.link(column: Int(x), row: Int(y)) {
                openTerminalLink(link)
                return
            }
        }
        guard !event.modifierFlags.contains(.command) else { return }
        selecting = true
        select(GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_PRESS, with: event)
    }

    override func mouseDragged(with event: NSEvent) {
        guard selecting else { return }
        select(GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_DRAG, with: event)
    }

    override func mouseUp(with event: NSEvent) {
        guard selecting else { return }
        selecting = false
        select(GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_RELEASE, with: event)
        if copyOnSelection { surface?.copySelection(to: .general) }
    }

    private func select(_ kind: GhosttySelectionGestureEventType, with event: NSEvent) {
        let location = convert(event.locationInWindow, from: nil)
        let scale = window?.backingScaleFactor ?? 1
        let position = CGPoint(x: (location.x - padding.width) * scale, y: (location.y - padding.height) * scale)
        surface?.select(kind, at: position, cell: cellPixels(scale: scale), timestamp: event.timestamp)
    }

    override func scrollWheel(with event: NSEvent) {
        let delta: Int
        if smoothScrolling, event.hasPreciseScrollingDeltas {
            if event.phase == .began { scrollRemainder = 0 }
            let scale = window?.backingScaleFactor ?? 1
            scrollRemainder += event.scrollingDeltaY * scale / max(1, cellPixels(scale: scale).height)
            delta = Int(scrollRemainder)
            scrollRemainder -= CGFloat(delta)
        } else {
            scrollRemainder = 0
            delta = Int(event.scrollingDeltaY.rounded(.awayFromZero))
        }
        guard delta != 0 else { return }
        surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA, delta: -delta)
        updateScrollThumb()
        hideScrollThumb?.cancel()
        let hide = DispatchWorkItem { [weak self] in self?.scrollThumb.isHidden = true }
        hideScrollThumb = hide
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.8, execute: hide)
    }

    private func updateScrollThumb() {
        guard let scrollbar = surface?.scrollbar, scrollbar.total > scrollbar.len else {
            scrollThumb.isHidden = true
            return
        }
        if scrollThumb.superview == nil {
            scrollThumb.wantsLayer = true
            scrollThumb.layer?.cornerRadius = 3
            addSubview(scrollThumb)
        }
        let trackHeight = max(0, bounds.height - 8)
        let height = min(trackHeight, max(14, trackHeight * CGFloat(scrollbar.len) / CGFloat(scrollbar.total)))
        let progress = CGFloat(scrollbar.offset) / CGFloat(scrollbar.total - scrollbar.len)
        scrollThumb.frame = CGRect(x: bounds.maxX - 9, y: bounds.minY + 4 + (trackHeight - height) * progress,
                                   width: 6, height: height)
        let dark = effectiveAppearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
        scrollThumb.layer?.backgroundColor = NSColor(white: dark ? 1 : 0, alpha: 0.35).cgColor
        scrollThumb.isHidden = false
    }

    override func keyDown(with event: NSEvent) {
        resetCursorBlink()
        if event.modifierFlags.contains(.command) { super.keyDown(with: event); return }
        let escape = "\u{1b}"
        let modifiers = event.modifierFlags.intersection([.control, .option, .shift])
        if modifiers == .control, event.keyCode == 36 || event.keyCode == 76 {
            input?(escape + "[27;5;13~")
            return
        }
        let special: [UInt16: String] = [36: "\r", 76: "\r", 48: "\t", 51: "\u{7f}", 53: escape,
                                         123: escape + "[D", 124: escape + "[C", 125: escape + "[B",
                                         126: escape + "[A", 115: escape + "[H", 119: escape + "[F",
                                         116: escape + "[5~", 121: escape + "[6~", 117: escape + "[3~"]
        if let key = special[event.keyCode] { input?(key) }
        else if let characters = optionKey.text(for: event), !characters.isEmpty { input?(characters) }
        else { super.keyDown(with: event) }
    }

    @objc func paste(_ sender: Any?) {
        paste(from: .general)
    }

    func paste(from pasteboard: NSPasteboard) {
        guard let input else { return }
        if !Self.paste(from: pasteboard, acceptsLocalFiles: acceptsLocalPasteFiles,
                       bracketed: surface?.bracketsPaste == true, in: window, input: input),
           !acceptsLocalPasteFiles {
            _ = uploadPaste?(pasteboard)
        }
    }

    @discardableResult
    static func paste(from pasteboard: NSPasteboard, acceptsLocalFiles: Bool, bracketed: Bool,
                      in window: NSWindow?, input: @escaping (String) -> Void) -> Bool {
        guard let text = pasteText(from: pasteboard, acceptsLocalFiles: acceptsLocalFiles), !text.isEmpty,
              let encoded = encodePaste(text, bracketed: bracketed) else { return false }
        if !bracketed && text.utf8.contains(where: { $0 == 10 || $0 == 13 }) {
            guard let window, window.attachedSheet == nil else { return false }
            let alert = NSAlert()
            alert.messageText = "Paste Multiple Lines?"
            alert.informativeText = "Pasting this text may run commands in the terminal."
            alert.addButton(withTitle: "Cancel")
            alert.addButton(withTitle: "Paste")
            alert.beginSheetModal(for: window) { response in
                if response == .alertSecondButtonReturn { input(encoded) }
            }
        } else {
            input(encoded)
        }
        return true
    }

    static func pasteText(from pasteboard: NSPasteboard, acceptsLocalFiles: Bool) -> String? {
        if let text = pasteboard.string(forType: .string), !text.isEmpty { return text }
        guard acceptsLocalFiles else { return nil }
        let files = pasteFiles(from: pasteboard)
        if !files.isEmpty { return quotedPaths(files) }
        guard let png = pasteboard.data(forType: .png), !png.isEmpty else { return nil }
        let templatePath = FileManager.default.temporaryDirectory.appendingPathComponent("spot-paste.XXXXXXXX").path
        var template = Array(templatePath.utf8CString)
        guard mkdtemp(&template) != nil else { return nil }
        let directory = URL(fileURLWithPath: String(cString: template), isDirectory: true)
        let image = directory.appendingPathComponent("Clipboard.png")
        do {
            try png.write(to: image)
            return quotedPath(image.path)
        } catch {
            try? FileManager.default.removeItem(at: directory)
            return nil
        }
    }

    static func pasteFiles(from pasteboard: NSPasteboard) -> [URL] {
        (pasteboard.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true])
         as? [URL] ?? []).filter(\.isFileURL)
    }

    static func quotedPaths(_ files: [URL]) -> String {
        files.map { quotedPath($0.path) }.joined(separator: " ")
    }

    private static func quotedPath(_ path: String) -> String {
        "'" + path.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    static func encodePaste(_ text: String, bracketed: Bool) -> String? {
        var bytes = text.utf8.map { CChar(bitPattern: $0) }
        var output = [UInt8](repeating: 0, count: bytes.count + 12)
        var length = 0
        guard ghostty_paste_encode(&bytes, bytes.count, bracketed, &output, output.count, &length) == GHOSTTY_SUCCESS else {
            return nil
        }
        return String(decoding: output.prefix(length), as: UTF8.self)
    }

    func clipboardTextForTerminal() -> String? {
        guard let window else { return nil }
        return TerminalPermission(defaults: .standard, key: TerminalPermission.clipboardReadKey).clipboardText(isFocused: {
            self.window === window && wantsFocus && NSApp.isActive && NSApp.modalWindow == nil &&
            window.isKeyWindow && window.firstResponder === self
        }, confirm: {
            let alert = NSAlert()
            alert.messageText = "Allow terminal clipboard access?"
            alert.informativeText = "A program in the focused terminal pane wants to read text from the clipboard."
            alert.addButton(withTitle: "Don’t Allow")
            alert.addButton(withTitle: "Allow")
            alert.buttons[0].keyEquivalent = "\u{1b}"
            return alert.runModal() == .alertSecondButtonReturn
        }, pasteboard: { NSPasteboard.general.string(forType: .string) })
    }

    private func openTerminalLink(_ link: String) {
        if let openRemoteLink, SSHForwardTarget.remoteWebLink(link) != nil {
            openRemoteLink(link)
            return
        }
        guard let url = URL(string: link), let scheme = url.scheme?.lowercased() else { return }
        let permission = TerminalPermission(defaults: .standard, key: TerminalPermission.openLinksKey)
        guard permission.permitsLink(scheme: scheme, confirm: {
            let alert = NSAlert()
            alert.messageText = "Open a link from the terminal?"
            alert.informativeText = "This link opens an app registered to handle \(scheme) links."
            alert.addButton(withTitle: "Cancel")
            alert.addButton(withTitle: "Open")
            alert.buttons[0].keyEquivalent = "\u{1b}"
            return alert.runModal() == .alertSecondButtonReturn
        }) else { return }
        NSWorkspace.shared.open(url)
    }
}
