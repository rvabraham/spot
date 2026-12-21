import AppKit
import Carbon
import SwiftUI

struct QuickTerminalShortcut: Codable, Equatable {
    static let preferenceKey = "Workspace.quickTerminalShortcut"

    let keyCode: UInt32
    let modifiers: UInt32
    let chord: String

    init?(keyCode: UInt16, flags: NSEvent.ModifierFlags, chord: String) {
        let modifiers = (flags.contains(.command) ? cmdKey : 0)
            | (flags.contains(.control) ? controlKey : 0)
            | (flags.contains(.option) ? optionKey : 0)
            | (flags.contains(.shift) ? shiftKey : 0)
        guard modifiers & (cmdKey | controlKey | optionKey) != 0 else { return nil }
        self.keyCode = UInt32(keyCode)
        self.modifiers = UInt32(modifiers)
        self.chord = chord
    }

    static func decode(_ data: Data) -> Self? { try? JSONDecoder().decode(Self.self, from: data) }
}

final class QuickTerminal: NSObject, ObservableObject, NSWindowDelegate {
    static let hostKey = "Workspace.quickTerminalHost"
    static let hideOnBlurKey = "Workspace.quickTerminalHideOnBlur"
    static let displayKey = "Workspace.quickTerminalDisplay"
    static let pinKey = "Workspace.quickTerminalPin"
    static let widthKey = "Workspace.quickTerminalWidthPercent"
    static let heightKey = "Workspace.quickTerminalHeightPercent"
    static let toolbarKey = "Workspace.quickTerminalToolbarBehavior"
    static let styleKey = "Workspace.quickTerminalStyle"
    static let paneDensityKey = "Workspace.quickTerminalPaneDensity"
    static let transparencyKey = "Workspace.quickTerminalTransparencyPercent"
    static let hideDuringSharingKey = "Workspace.quickTerminalHidesDuringScreenSharing"

    private let defaults: UserDefaults
    private var panels: [UUID?: NSPanel] = [:]
    private var hotKey: EventHotKeyRef?
    private var handler: EventHandlerRef?
    var onShortcut: (() -> Void)?

    init(defaults: UserDefaults = .standard) { self.defaults = defaults }

    deinit {
        if let hotKey { UnregisterEventHotKey(hotKey) }
        if let handler { RemoveEventHandler(handler) }
    }

    func register(_ shortcut: QuickTerminalShortcut?) {
        if let hotKey { UnregisterEventHotKey(hotKey) }
        hotKey = nil
        guard let shortcut else { return }
        if handler == nil {
            var event = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
            InstallEventHandler(GetApplicationEventTarget(), { _, event, context in
                guard let event, let context else { return OSStatus(eventNotHandledErr) }
                var id = EventHotKeyID()
                let status = GetEventParameter(event, EventParamName(kEventParamDirectObject),
                                               EventParamType(typeEventHotKeyID), nil,
                                               MemoryLayout<EventHotKeyID>.size, nil, &id)
                guard status == noErr, id.signature == 0x53505154, id.id == 1 else {
                    return OSStatus(eventNotHandledErr)
                }
                Unmanaged<QuickTerminal>.fromOpaque(context).takeUnretainedValue().onShortcut?()
                return noErr
            }, 1, &event, Unmanaged.passUnretained(self).toOpaque(), &handler)
        }
        guard handler != nil else { return }
        RegisterEventHotKey(shortcut.keyCode, shortcut.modifiers, EventHotKeyID(signature: 0x53505154, id: 1),
                            GetApplicationEventTarget(), 0, &hotKey)
    }

    func toggle(primary: Workspace, configure: (Workspace) -> Void) {
        let host = Self.selectedHost(defaults.string(forKey: Self.hostKey), in: primary.remoteHosts.hosts)
        if let panel = panels[host?.id], panel.isVisible {
            panel.orderOut(nil)
            return
        }
        panels.values.filter(\.isVisible).forEach { $0.orderOut(nil) }
        let panel = panels[host?.id] ?? createPanel(primary: primary, host: host, configure: configure)
        panel.sharingType = defaults.bool(forKey: Self.hideDuringSharingKey) ? .none : .readOnly
        let pointer = NSEvent.mouseLocation
        let screen = defaults.string(forKey: Self.displayKey) == "primary" ? NSScreen.screens.first :
            NSScreen.screens.first { $0.frame.contains(pointer) }
        if let screen = screen ?? NSScreen.main {
            let pin = defaults.string(forKey: Self.pinKey)
            let width = defaults.integer(forKey: Self.widthKey)
            let height = defaults.integer(forKey: Self.heightKey)
            panel.setFrame(Self.frame(in: screen.visibleFrame, pin: pin, widthPercent: width > 0 ? width : nil,
                                      heightPercent: height > 0 ? height : nil),
                           display: true)
        }
        panel.makeKeyAndOrderFront(nil)
    }

    static func selectedHost(_ value: String?, in hosts: [SSHRemoteHost]) -> SSHRemoteHost? {
        guard let value, let id = UUID(uuidString: value) else { return nil }
        return hosts.first { $0.id == id }
    }

    static func frame(in screen: CGRect, pin: String?, widthPercent: Int? = nil, heightPercent: Int? = nil) -> CGRect {
        func size(_ length: CGFloat, _ percent: Int) -> CGFloat {
            (length * CGFloat(min(100, max(10, percent))) / 100).rounded()
        }
        let vertical = pin == "top" || pin == "bottom"
        let width = size(screen.width, widthPercent ?? (vertical ? 100 : 20))
        let height = size(screen.height, heightPercent ?? (vertical ? 20 : 100))
        switch pin {
        case "top", "bottom":
            return CGRect(x: screen.midX - width / 2, y: pin == "top" ? screen.maxY - height : screen.minY,
                          width: width, height: height)
        case "left", "right":
            return CGRect(x: pin == "right" ? screen.maxX - width : screen.minX, y: screen.midY - height / 2,
                          width: width, height: height)
        default:
            let width = min(850, screen.width)
            let height = min(500, screen.height)
            return CGRect(x: screen.midX - width / 2, y: screen.midY - height / 2, width: width, height: height)
        }
    }

    func windowDidResignKey(_ notification: Notification) {
        if defaults.object(forKey: Self.hideOnBlurKey) as? Bool ?? true {
            (notification.object as? NSPanel)?.orderOut(nil)
        }
    }

    private func createPanel(primary: Workspace, host: SSHRemoteHost?, configure: (Workspace) -> Void) -> NSPanel {
        let workspace = Workspace(remoteHosts: primary.remoteHosts)
        configure(workspace)
        if let host {
            workspace.start(on: host)
        } else {
            primary.start()
            workspace.start(sharingLocalServerWith: primary, creatingLocalSession: true)
        }
        let panel = NSPanel(contentRect: CGRect(x: 0, y: 0, width: 850, height: 500),
                            styleMask: [.titled, .closable, .resizable, .nonactivatingPanel, .fullSizeContentView],
                            backing: .buffered, defer: false)
        panel.title = "Quick Terminal"
        panel.titleVisibility = .hidden
        panel.titlebarAppearsTransparent = true
        panel.isReleasedWhenClosed = false
        panel.isFloatingPanel = true
        panel.level = .floating
        panel.animationBehavior = .none
        panel.hidesOnDeactivate = false
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.delegate = self
        panel.contentView = NSHostingView(rootView: WorkspaceView(workspace: workspace, isQuickTerminal: true))
        panels[host?.id] = panel
        return panel
    }
}
