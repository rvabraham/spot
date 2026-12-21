import AppKit

struct ClientAction: Decodable, Identifiable {
    let id: String
    let title: String
    let group: String
}

struct DefaultShortcut: Decodable {
    let chord: String
    let action: String
    let evidence: String
}

enum ActionCatalog {
    private final class ResourceBundleToken {}
    static let actions = read("actions", as: [ClientAction].self)
    static let shortcuts = read("default-shortcuts", as: [DefaultShortcut].self)
    static let byChord = Dictionary(grouping: shortcuts, by: \.chord)
    static let byAction = Dictionary(grouping: shortcuts, by: \.action)

    private static func read<T: Decodable>(_ name: String, as type: T.Type) -> T where T: RangeReplaceableCollection {
        guard let url = Bundle(for: ResourceBundleToken.self).url(forResource: name, withExtension: "json"),
              let data = try? Data(contentsOf: url), let result = try? JSONDecoder().decode(type, from: data) else {
            assertionFailure("Missing action resource: \(name)")
            return T()
        }
        return result
    }

    static func chord(_ event: NSEvent) -> String? {
        let flags = event.modifierFlags
        let printable: [UInt16: String] = [
            24: "=", 27: "-", 30: "]", 33: "[", 43: ",", 44: "/", 47: ".",
            36: "enter", 48: "tab", 51: "backspace", 76: "enter",
            115: "home", 116: "pageup", 119: "end", 121: "pagedown",
            123: "left", 124: "right", 125: "down", 126: "up",
            18: "1", 19: "2", 20: "3", 21: "4", 23: "5", 22: "6", 26: "7", 28: "8", 25: "9", 29: "0"
        ]
        guard let key = printable[event.keyCode] ?? event.charactersIgnoringModifiers?.lowercased(), !key.isEmpty else { return nil }
        let order: [(NSEvent.ModifierFlags, String)] = [(.option, "alt"), (.command, "cmd"), (.control, "ctrl"), (.shift, "shift")]
        return (order.compactMap { flags.contains($0.0) ? $0.1 : nil } + [key]).joined(separator: "+")
    }

    static func display(_ chord: String) -> String {
        let symbols = ["alt": "⌥", "cmd": "⌘", "ctrl": "⌃", "shift": "⇧", "enter": "↩",
                       "left": "←", "right": "→", "up": "↑", "down": "↓", "tab": "⇥", "backspace": "⌫"]
        return chord.split(separator: "+").map { symbols[String($0)] ?? $0.uppercased() }.joined()
    }
}

extension Workspace {
    func supports(_ action: String, chord: String? = nil) -> Bool {
        switch action {
        case "client.notice.dismiss":
            if case .failed = remoteSignIn { return true }
            return false
        case "client.sidebar.activity.toggle", "client.sidebar.activity.by_session", "client.sidebar.activity.by_priority":
            return true
        case "pane.view_activity":
            return activePane != nil
        case "session.switch", "session.select", "session.new", "session.refresh", "session.rename":
            return currentSession != nil
        case "client.tab.rename":
            return tab != nil
        case "pane.rename", "pane.copy_id", "pane.paste", "com.superlogical.terminal.reset":
            return activePane != nil
        case "client.tab.close_others":
            return tabs.count > 1
        case "pane.close_others":
            return (tab?.tree.panes.count ?? 0) > 1
        case "session.next", "session.previous":
            return sessions.count > 1
        case "client.settings", "client.setting.interface.appearance.scheme", "client.setting.terminal.typography.size",
             "client.setting.interface.pane_padding.horizontal", "client.setting.interface.pane_padding.vertical",
             "client.setting.interface.splits_focus.focus_follows_mouse",
             "client.setting.notifications.activity.tab_activity", "client.setting.notifications.activity.idle_in_activity":
            return openSettings != nil
        case "client.palette.toggle", "client.sidebar.toggle", "client.tab_style.toggle", "client.host.add", "client.version.copy",
             "client.font.increase", "client.font.decrease", "client.font.reset", "client.window.close",
             "client.window.fullscreen.toggle":
            return true
        case "client.tab.goto", "pane.send_key":
            return tab != nil && chord != nil
        case "client.tab.next", "client.tab.previous", "client.tab.move.backward", "client.tab.move.forward",
             "client.tab.new", "client.tab.close", "pane.close", "client.close", "pane.split",
             "pane.split.left", "pane.split.right", "pane.split.up", "pane.split.down", "pane.split.auto",
             "pane.zoom", "pane.focus.left", "pane.focus.right", "pane.focus.up", "pane.focus.down",
             "pane.focus_next", "pane.focus_previous", "client.scroll.top", "client.scroll.bottom",
             "client.scroll.page_up", "client.scroll.page_down", "client.prompt.previous", "client.prompt.next":
            return tab != nil
        default:
            return false
        }
    }

    @discardableResult
    func perform(_ action: String, chord: String? = nil, pasteboard: NSPasteboard = .general) -> Bool {
        guard supports(action, chord: chord) else { return false }
        switch action {
        case "client.notice.dismiss":
            remoteSignIn = nil
        case "client.sidebar.activity.toggle":
            activityPane = nil
            activityVisible.toggle()
        case "client.sidebar.activity.by_session", "client.sidebar.activity.by_priority":
            activityPane = nil
            activityGrouping = action == "client.sidebar.activity.by_session" ? .session : .priority
            activityVisible = true
        case "pane.view_activity":
            activityPane = activePane?.id
            activityVisible = true
        case "session.switch", "session.select": showSessionPicker()
        case "session.new": newSession()
        case "session.refresh": refreshSessions()
        case "session.rename":
            if let id = currentSession {
                rename = .init(target: .session(id), label: sessions.first { $0.id == id }?.label ?? "")
            }
        case "client.tab.rename":
            if let tab { rename = .init(target: .tab(tab.id), label: tab.label) }
        case "pane.rename":
            if let activePane { rename = .init(target: .pane(activePane.id), label: activePane.label) }
        case "pane.copy_id":
            guard let id = activePane?.id else { return false }
            return copyActionText(id, to: pasteboard)
        case "pane.paste":
            guard let id = activePane?.id, let text = pasteboard.string(forType: .string), !text.isEmpty else { return false }
            terminal("write", pane: id, args: ["data": text])
        case "com.superlogical.terminal.reset":
            guard let id = activePane?.id else { return false }
            terminal("reset", pane: id, args: [:])
        case "client.version.copy":
            let info = Bundle.main.infoDictionary ?? [:]
            let version = info["CFBundleShortVersionString"] as? String ?? "development"
            let build = info["CFBundleVersion"] as? String
            return copyActionText(build.map { "Spot \(version) (\($0))" } ?? "Spot \(version)", to: pasteboard)
        case "session.next": cycleSession(1)
        case "session.previous": cycleSession(-1)
        case "client.palette.toggle": palette.toggle(); return true
        case "client.host.add": remoteHostEditor = RemoteHosts.Draft()
        case "client.settings": openSettings?(.general)
        case "client.setting.interface.appearance.scheme": openSettings?(.appearance)
        case "client.setting.terminal.typography.size": openSettings?(.fontSize)
        case "client.setting.interface.pane_padding.horizontal", "client.setting.interface.pane_padding.vertical",
             "client.setting.interface.splits_focus.focus_follows_mouse": openSettings?(.appearance)
        case "client.setting.notifications.activity.tab_activity",
             "client.setting.notifications.activity.idle_in_activity": openSettings?(.notifications)
        case "client.sidebar.toggle", "client.tab_style.toggle": sidebar.toggle()
        case "client.window.close": NSApp.keyWindow?.performClose(nil)
        case "client.window.fullscreen.toggle": NSApp.keyWindow?.toggleFullScreen(nil)
        case "client.tab.new": newTab()
        case "client.tab.close": closeTab()
        case "client.tab.close_others": closeOtherTabs()
        case "pane.close", "client.close": closePane()
        case "pane.close_others": closeOtherPanes()
        case "client.tab.next": cycleTab(1)
        case "client.tab.previous": cycleTab(-1)
        case "client.tab.move.backward": moveTab(-1)
        case "client.tab.move.forward": moveTab(1)
        case "client.tab.goto":
            if let last = chord?.last, let index = last.wholeNumberValue, index > 0, index <= tabs.count {
                select(tabs[index - 1].id)
            }
        case "pane.split", "pane.split.right", "pane.split.auto": split(.right)
        case "pane.split.down": split(.down)
        case "pane.split.left": split(.left)
        case "pane.split.up": split(.up)
        case "pane.focus_next": cyclePane(1)
        case "pane.focus_previous": cyclePane(-1)
        case "pane.focus.left": focus(.left)
        case "pane.focus.right": focus(.right)
        case "pane.focus.up": focus(.up)
        case "pane.focus.down": focus(.down)
        case "pane.zoom": zoom.toggle()
        case "client.font.increase": fontSize = min(32, fontSize + 1)
        case "client.font.decrease": fontSize = max(7, fontSize - 1)
        case "client.font.reset": fontSize = 12
        case "client.scroll.top": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_TOP)
        case "client.scroll.bottom": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_BOTTOM)
        case "client.scroll.page_up": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA, delta: -20)
        case "client.scroll.page_down": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA, delta: 20)
        case "client.prompt.previous": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA_PROMPT, delta: -1)
        case "client.prompt.next": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA_PROMPT, delta: 1)
        case "pane.send_key":
            let keys = ["cmd+backspace": "\u{15}", "cmd+left": "\u{01}", "cmd+right": "\u{05}",
                        "alt+left": "\u{1b}b", "alt+right": "\u{1b}f"]
            if let chord, let text = keys[chord], let pane = activePane { terminal("write", pane: pane.id, args: ["data": text]) }
        default: return false
        }
        if palette { palette = false }
        return true
    }
}

private func copyActionText(_ text: String, to pasteboard: NSPasteboard) -> Bool {
    pasteboard.clearContents()
    return pasteboard.setString(text, forType: .string)
}
