import AppKit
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

struct NativeTerminalView: NSViewRepresentable {
    @ObservedObject var pane: TerminalPane
    @ObservedObject var workspace: Workspace
    let focused: Bool

    func makeNSView(context: Context) -> PlatformRenderView { PlatformRenderView() }

    func updateNSView(_ view: PlatformRenderView, context: Context) {
        _ = pane.revision
        view.surface = pane.surface
        view.fontSize = workspace.fontSize
        view.input = { [weak workspace] in workspace?.terminal("write", pane: pane.id, args: ["data": $0]) }
        view.focus = { [weak workspace] in workspace?.focus(pane.id) }
        view.resize = { [weak workspace, weak pane] geometry in
            guard let pane, pane.resized(geometry) else { return }
            workspace?.terminal("resize", pane: pane.id, args: geometry)
        }
        view.wantsFocus = focused && !workspace.palette
        view.needsDisplay = true
        view.needsLayout = true
    }
}

final class PlatformRenderView: NSView {
    var surface: TerminalSurface?
    var fontSize: CGFloat = 12
    var input: ((String) -> Void)?
    var focus: (() -> Void)?
    var resize: (([String: Int]) -> Void)?
    var wantsFocus = false {
        didSet {
            guard wantsFocus && !oldValue else { return }
            DispatchQueue.main.async { [weak self] in
                guard let self, self.wantsFocus else { return }
                self.window?.makeFirstResponder(self)
            }
        }
    }
    private let padding: CGFloat = 8

    override var acceptsFirstResponder: Bool { true }
    override var isFlipped: Bool { true }
    override var isOpaque: Bool { true }

    override init(frame: CGRect) {
        super.init(frame: frame)
        setAccessibilityElement(true)
        setAccessibilityRole(.textArea)
        setAccessibilityLabel("Terminal")
    }

    required init?(coder: NSCoder) { nil }

    private var font: NSFont { NSFont.monospacedSystemFont(ofSize: fontSize, weight: .regular) }
    private var cell: CGSize {
        CGSize(width: ceil(("M" as NSString).size(withAttributes: [.font: font]).width),
               height: ceil(font.ascender - font.descender + font.leading))
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if wantsFocus { window?.makeFirstResponder(self) }
    }

    override func layout() {
        super.layout()
        guard bounds.width > padding * 2, bounds.height > padding * 2 else { return }
        let cell = cell
        let scale = window?.backingScaleFactor ?? 1
        let geometry = ["columns": max(1, Int((bounds.width - padding * 2) / cell.width)),
                        "rows": max(1, Int((bounds.height - padding * 2) / cell.height)),
                        "cell_width_px": Int(cell.width * scale), "cell_height_px": Int(cell.height * scale)]
        DispatchQueue.main.async { [weak self] in self?.resize?(geometry) }
    }

    override func draw(_ dirtyRect: NSRect) {
        TerminalColors.background.setFill()
        dirtyRect.fill()
        let cell = cell
        let font = font
        let bold = NSFont.monospacedSystemFont(ofSize: fontSize, weight: .bold)
        surface?.forEachCell { x, y, text, fg, bg, flags in
            let rect = CGRect(x: padding + CGFloat(x) * cell.width, y: padding + CGFloat(y) * cell.height,
                              width: cell.width, height: cell.height)
            guard rect.intersects(bounds) else { return }
            let inverse = flags & 16 != 0
            if let fill = inverse ? (fg ?? TerminalColors.foreground) : bg {
                fill.setFill()
                rect.fill()
            }
            guard !text.isEmpty, flags & 32 == 0 else { return }
            let color = inverse ? (bg ?? TerminalColors.background) : (fg ?? TerminalColors.foreground)
            var attributes: [NSAttributedString.Key: Any] = [
                .font: flags & 1 != 0 ? bold : font,
                .foregroundColor: flags & 4 != 0 ? color.withAlphaComponent(0.6) : color
            ]
            if flags & 0x700 != 0 { attributes[.underlineStyle] = NSUnderlineStyle.single.rawValue }
            if flags & 64 != 0 { attributes[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
            (text as NSString).draw(at: rect.origin, withAttributes: attributes)
        }
        if let cursor = surface?.cursor {
            let rect = CGRect(x: padding + CGFloat(cursor.viewport_x) * cell.width,
                              y: padding + CGFloat(cursor.viewport_y) * cell.height,
                              width: wantsFocus ? 2 : 1, height: cell.height)
            NSColor.systemBlue.setFill()
            rect.fill()
        }
    }

    override func mouseDown(with event: NSEvent) {
        focus?()
        window?.makeFirstResponder(self)
    }

    override func scrollWheel(with event: NSEvent) {
        let delta = Int(event.scrollingDeltaY.rounded(.awayFromZero))
        if delta != 0 { surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA, delta: -delta) }
    }

    override func keyDown(with event: NSEvent) {
        if event.modifierFlags.contains(.command) { super.keyDown(with: event); return }
        let escape = "\u{1b}"
        let special: [UInt16: String] = [36: "\r", 76: "\r", 48: "\t", 51: "\u{7f}", 53: escape,
                                         123: escape + "[D", 124: escape + "[C", 125: escape + "[B",
                                         126: escape + "[A", 115: escape + "[H", 119: escape + "[F",
                                         116: escape + "[5~", 121: escape + "[6~", 117: escape + "[3~"]
        if let key = special[event.keyCode] { input?(key) }
        else if let characters = event.characters, !characters.isEmpty { input?(characters) }
        else { super.keyDown(with: event) }
    }

    @objc func paste(_ sender: Any?) {
        if let text = NSPasteboard.general.string(forType: .string) { input?(text) }
    }
}
