import AppKit
import UniformTypeIdentifiers

struct ClientAction: Decodable, Identifiable {
    let id: String
    let title: String
    let group: String

    var searchAliases: String {
        switch id {
        case "session.undo_close": "reopen last pane reopen last tab"
        case "client.setting.interface.pane_padding.vertical": "padding y"
        case "client.setting.interface.pane_padding.horizontal": "padding x"
        case "client.setting.server.channel": "bundled snapshot preview stable"
        default: ""
        }
    }

    func matches(_ terms: [Substring]) -> Bool {
        let haystack = "\(title) \(group) \(id) \(searchAliases)"
        return terms.allSatisfy { haystack.localizedCaseInsensitiveContains(String($0)) }
    }
}

struct DefaultShortcut: Decodable {
    let chord: String
    let action: String
    let evidence: String
    var slot: Int? = nil

    var preferenceID: String { "\(action):\(slot.map { "#\($0)" } ?? chord)" }
}

enum ShortcutPreferences {
    static let key = "Workspace.shortcutOverrides"
    static let recordable = ActionCatalog.shortcuts + ["client.onboarding", "client.version.copy", "client.debug.copy"].map {
        DefaultShortcut(chord: "", action: $0, evidence: "Recordable in Settings")
    }

    static let settingsOrder: [DefaultShortcut] = {
        let bindings = Dictionary(grouping: recordable, by: \.action)
        let first = ActionCatalog.actions.filter { $0.group == "Window" || $0.group == "App" }
        let firstIDs = Set(first.map(\.id))
        return first.flatMap { bindings[$0.id] ?? [] } + recordable.filter { !firstIDs.contains($0.action) }
    }()

    static func editableBinding(for action: String) -> DefaultShortcut {
        recordable.first { $0.action == action } ?? DefaultShortcut(chord: "", action: action, evidence: "Palette")
    }

    static func editorBindings(for action: String, overrides: [String: String]) -> [DefaultShortcut] {
        let standard = recordable.filter { $0.action == action }
        let prefix = "\(action):#"
        let slots = overrides.keys.filter { $0.hasPrefix(prefix) }.compactMap { Int($0.dropFirst(prefix.count)) }.sorted()
        let legacy = standard.isEmpty && overrides["\(action):"] != nil ? [editableBinding(for: action)] : []
        return standard + legacy + slots.map { DefaultShortcut(chord: "", action: action, evidence: "Palette", slot: $0) }
    }

    static func primaryChord(for action: String, overrides: [String: String]) -> String? {
        editorBindings(for: action, overrides: overrides)
            .lazy.map { overrides[$0.preferenceID] ?? $0.chord }.first { !$0.isEmpty }
    }

    static func add(_ chord: String, for action: String, defaults: UserDefaults = .standard) -> Bool {
        guard !chord.isEmpty else { return false }
        let existing = editorBindings(for: action, overrides: overrides(from: defaults.data(forKey: key)))
        let slot = (existing.compactMap(\.slot).max() ?? 0) + 1
        return record(chord, for: DefaultShortcut(chord: "", action: action, evidence: "Palette", slot: slot), defaults: defaults)
    }

    static func reset(_ action: String, defaults: UserDefaults = .standard) {
        let values = overrides(from: defaults.data(forKey: key)).filter { !$0.key.hasPrefix("\(action):") }
        defaults.set(try? JSONEncoder().encode(values), forKey: key)
    }

    static func overrides(from data: Data?) -> [String: String] {
        guard let data else { return [:] }
        return (try? JSONDecoder().decode([String: String].self, from: data)) ?? [:]
    }

    static func chord(for shortcut: DefaultShortcut, defaults: UserDefaults = .standard) -> String {
        overrides(from: defaults.data(forKey: key))[shortcut.preferenceID] ?? shortcut.chord
    }

    static func record(_ chord: String, for shortcut: DefaultShortcut, defaults: UserDefaults = .standard) -> Bool {
        guard chord == shortcut.chord ||
                !bindings(for: chord, defaults: defaults).contains(where: { $0.preferenceID != shortcut.preferenceID })
        else { return false }
        var overrides = overrides(from: defaults.data(forKey: key))
        overrides[shortcut.preferenceID] = chord == shortcut.chord ? nil : chord
        guard let data = try? JSONEncoder().encode(overrides) else { return false }
        defaults.set(data, forKey: key)
        return true
    }

    static func bindings(for chord: String, defaults: UserDefaults = .standard) -> [DefaultShortcut] {
        let overrides = overrides(from: defaults.data(forKey: key))
        guard !chord.isEmpty else { return [] }
        let defaultsMatching = recordable.filter { (overrides[$0.preferenceID] ?? $0.chord) == chord }
        let custom = overrides.compactMap { key, value -> DefaultShortcut? in
            guard value == chord, let separator = key.lastIndex(of: ":") else { return nil }
            let action = String(key[..<separator])
            let suffix = key[key.index(after: separator)...]
            if let first = suffix.first, first == "#", let slot = Int(suffix.dropFirst()) {
                return DefaultShortcut(chord: "", action: action, evidence: "Palette", slot: slot)
            }
            if suffix.isEmpty, !recordable.contains(where: { $0.action == action }) { return editableBinding(for: action) }
            return nil
        }
        return defaultsMatching + custom
    }
}

enum ActionCatalog {
    private final class ResourceBundleToken {}
    static let actions = read("actions", as: [ClientAction].self) + WorkspaceToolbarPlacement.allCases.map {
        ClientAction(id: $0.actionID, title: $0.actionTitle, group: "View")
    }
    static let shortcuts = read("default-shortcuts", as: [DefaultShortcut].self)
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
        chord(keyCode: event.keyCode, flags: event.modifierFlags,
              characters: event.characters(byApplyingModifiers: []),
              shiftedCharacters: event.characters(byApplyingModifiers: [.shift]))
    }

    static func chord(keyCode: UInt16, flags inputFlags: NSEvent.ModifierFlags,
                      characters: String?, shiftedCharacters: String?) -> String? {
        var flags = inputFlags
        let named: [UInt16: String] = [
            36: "enter", 48: "tab", 51: "backspace", 76: "enter",
            115: "home", 116: "pageup", 119: "end", 121: "pagedown",
            123: "left", 124: "right", 125: "down", 126: "up",
            18: "1", 19: "2", 20: "3", 21: "4", 23: "5", 22: "6", 26: "7", 28: "8", 25: "9", 29: "0",
            82: "0", 83: "1", 84: "2", 85: "3", 86: "4", 87: "5", 88: "6", 89: "7", 91: "8", 92: "9"
        ]
        let physical: [UInt16: String] = [0: "a", 1: "s", 2: "d", 3: "f", 4: "h", 5: "g", 6: "z", 7: "x",
                                          8: "c", 9: "v", 11: "b", 12: "q", 13: "w", 14: "e", 15: "r",
                                          16: "y", 17: "t", 31: "o", 32: "u", 34: "i", 35: "p", 37: "l",
                                          38: "j", 40: "k", 45: "n", 46: "m"]
        var key = named[keyCode] ?? characters?.lowercased()
        if flags.contains(.command) {
            if characters == "+" || (shiftedCharacters == "+" && flags.contains(.shift) && characters != "=") {
                key = "="
                flags.remove(.shift)
            } else if key?.unicodeScalars.contains(where: { !$0.isASCII && CharacterSet.letters.contains($0) }) == true {
                key = key == "ö" ? "[" : (physical[keyCode] ?? key)
            }
        }
        guard let key, !key.isEmpty else { return nil }
        let order: [(NSEvent.ModifierFlags, String)] = [(.option, "alt"), (.command, "cmd"), (.control, "ctrl"), (.shift, "shift")]
        return (order.compactMap { flags.contains($0.0) ? $0.1 : nil } + [key]).joined(separator: "+")
    }

    static func display(_ chord: String) -> String {
        let symbols = ["alt": "⌥", "cmd": "⌘", "ctrl": "⌃", "shift": "⇧", "enter": "↩",
                       "pageup": "⇞", "pagedown": "⇟", "home": "↖", "end": "↘",
                       "left": "←", "right": "→", "up": "↑", "down": "↓", "tab": "⇥", "backspace": "⌫"]
        return chord.split(separator: "+").map { symbols[String($0)] ?? $0.uppercased() }.joined()
    }
}

extension Workspace {
    func supports(_ action: String, chord: String? = nil) -> Bool {
        if WorkspaceToolbarPlacement.allCases.contains(where: { $0.actionID == action }) { return true }
        if action == "client.setting.interface.animation.style" {
            return !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        }
        if PalettePreference.actions[action] != nil { return true }
        if let input = PaletteInput.actions[action] { return input.available(self) }
        if let direction = Self.movePaneDirection(action) { return neighbor(in: direction) != nil }
        switch action {
        case "client.notice.dismiss":
            if sshChallengeNotice { return true }
            if case .failed = remoteSignIn { return true }
            return terminalNotice != nil
        case "client.sidebar.activity.toggle", "client.sidebar.activity.by_session", "client.sidebar.activity.by_priority",
             "client.sidebar.filter.focus":
            return true
        case "pane.view_activity":
            return activePane != nil
        case "client.host.switch":
            return currentSession != nil && !modifying && !hostSwitchDestinations.isEmpty
        case "session.switch", "session.select", "session.new", "session.refresh", "session.rename":
            return currentSession != nil
        case "session.close":
            return canCloseSession
        case "session.undo_close":
            return canCloseSession
        case "client.navigate.back", "client.navigate.forward":
            return canNavigateTab(forward: action == "client.navigate.forward")
        case "client.tab.rename", "client.tab.mute", "client.tab.unread":
            return tab != nil
        case "pane.rename", "pane.copy_id", "pane.paste", "com.superlogical.terminal.clear", "com.superlogical.terminal.reset":
            return activePane != nil
        case "pane.insert_file", "pane.insert_photo":
            return activePane != nil && window != nil
        case "pane.copy":
            return activePane?.surface?.hasSelection == true
        case "pane.select_all":
            return activePane?.surface != nil
        case "client.find.open":
            return activePane?.surface != nil
        case "client.find.next", "client.find.previous":
            return showFind && (activePane?.surface?.findResult.total ?? 0) > 0
        case "client.toolbar.reveal":
            return true
        case "client.pane_header.reveal":
            return activePane != nil
        case "client.tab.close_others":
            return tabs.count > 1
        case "pane.close_others":
            return activePane != nil && (tab?.panes.count ?? 0) > 1
        case "pane.float":
            guard let tab, activePane != nil else { return false }
            return tab.floatingIndex(containing: tab.focus) == nil
        case "pane.new_floating":
            return tab != nil && !modifying
        case "pane.minimize_floating":
            guard let tab, let index = tab.floatingIndex(containing: tab.focus) else { return false }
            return !tab.floating[index].minimized
        case "pane.minimize_all_floating":
            return tab?.floating.isEmpty == false
        case "session.next", "session.previous":
            return sessions.count > 1
        case "session.collapse", "session.expand", "session.collapse_others":
            return currentSession != nil
        case "client.settings", "client.theme.change":
            return openSettings != nil
        case "client.onboarding":
            return openOnboarding != nil
        case "client.pair_device":
            return openPairing != nil
        case "client.setting.server.channel":
            return openServerChannel != nil
        case "client.window.new":
            return openNewWindow != nil && currentSession != nil
        case "client.window.close", "client.window.fullscreen.toggle":
            return window != nil
        case "client.quick_terminal.toggle":
            return toggleQuickTerminal != nil
        case "client.update.check":
            return appUpdates?.canCheck == true
        case "client.update.status":
            return appUpdates != nil
        case "client.update.accept", "client.update.accept_when_idle", "client.update.install":
            return appUpdates?.canInstall == true
        case "client.palette.toggle", "client.sidebar.toggle", "client.tab_style.toggle", "client.host.add", "client.version.copy",
             "client.debug.copy",
             "client.font.increase", "client.font.decrease", "client.font.reset":
            return true
        case "pane.send_key":
            return activePane != nil && chord.flatMap { Self.terminalKeys[$0] } != nil
        case "client.tab.new":
            return currentSession != nil
        case "client.tab.next", "client.tab.previous", "client.tab.move.backward", "client.tab.move.forward",
             "client.tab.close", "pane.close", "client.close",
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
    func performShortcut(_ event: NSEvent, preferences: UserDefaults = .standard) -> Bool {
        guard let chord = ActionCatalog.chord(event) else { return false }
        let bindings = ShortcutPreferences.bindings(for: chord, defaults: preferences)
        if palette {
            guard bindings.contains(where: { $0.action == "client.palette.toggle" }) else { return false }
            return perform("client.palette.toggle", preferences: preferences)
        }
        return bindings.contains { perform($0.action, chord: $0.chord, preferences: preferences) }
    }

    func perform(_ action: String, chord: String? = nil, value: String? = nil, pasteboard: NSPasteboard = .general,
                 preferences: UserDefaults = .standard) -> Bool {
        guard supports(action, chord: chord) else { return false }
        if let placement = WorkspaceToolbarPlacement.allCases.first(where: { $0.actionID == action }) {
            preferences.set(placement.rawValue, forKey: WorkspacePreference.toolbarPlacement)
            palette = false
            return true
        }
        if let input = PaletteInput.actions[action] {
            let argument = value ?? (action == "client.tab.goto" ? chord?.split(separator: "+").last.map(String.init) : nil)
            guard let argument, let apply = input.operation(argument, self, preferences) else { return false }
            apply(preferences)
            palette = false
            return true
        }
        if let preference = PalettePreference.actions[action] {
            guard preference.apply(preferences, value: value) else { return false }
            palette = false
            return true
        }
        if let direction = Self.movePaneDirection(action) {
            movePane(direction)
            palette = false
            return true
        }
        switch action {
        case "client.quick_terminal.toggle": toggleQuickTerminal?()
        case "client.update.check":
            guard appUpdates?.check(quiet: true) == true else { return false }
        case "client.update.status":
            guard let appUpdates,
                  let data = try? JSONSerialization.data(withJSONObject: appUpdates.status, options: [.prettyPrinted, .sortedKeys]),
                  copyActionText(String(decoding: data, as: UTF8.self), to: pasteboard) else { return false }
            showAppUpdateResult(appUpdates.state)
        case "client.update.accept", "client.update.install":
            guard appUpdates?.install() == true else { return false }
        case "client.update.accept_when_idle":
            guard appUpdates?.install(whenIdle: true) == true else { return false }
        case "client.notice.dismiss":
            if sshChallengeNotice {
                dismissSSHChallengeNotice()
            } else {
                remoteSignIn = nil
                terminalNotice = nil
            }
        case "client.sidebar.activity.toggle":
            activityPane = nil
            if sessionPicker && sessionPickerPage == .activity { sessionPicker = false }
            else { showSessionPicker(page: .activity) }
        case "client.sidebar.activity.by_session", "client.sidebar.activity.by_priority":
            activityPane = nil
            activityGrouping = action == "client.sidebar.activity.by_session" ? .session : .priority
            showSessionPicker(page: .activity)
        case "client.sidebar.filter.focus": focusTabFilter(preferences: preferences)
        case "client.toolbar.reveal": revealToolbar()
        case "client.pane_header.reveal": revealPaneHeader()
        case "pane.view_activity":
            activityPane = activePane?.id
            activityVisible = true
        case "session.switch", "session.select": showSessionPicker()
        case "session.new": newSession()
        case "session.close": closeSession()
        case "session.undo_close": undoClose()
        case "client.navigate.back", "client.navigate.forward":
            navigateTab(forward: action == "client.navigate.forward")
        case "session.refresh": refreshWorkspace()
        case "session.rename":
            if let id = currentSession {
                renameSession(sessions.first { $0.id == id } ?? WorkspaceSession(id: id, label: ""))
            }
        case "client.tab.rename":
            if let tab { beginTabRename(tab, inline: false) }
        case "client.tab.mute", "client.tab.unread":
            let enabled = value.flatMap(Bool.init)
            guard let tab, value == nil || enabled != nil else { return false }
            if action == "client.tab.mute" { toggleTabMute(tab.id, muted: enabled) }
            else { markTabUnread(tab.id, unread: enabled ?? !unreadTabs.contains(tab.id)) }
        case "pane.rename":
            if let activePane { beginPaneRename(activePane) }
        case "pane.copy_id":
            guard let id = activePane?.id else { return false }
            return copyActionText(id, to: pasteboard)
        case "pane.paste":
            guard let pane = activePane, let session = currentSession,
                  PlatformRenderView.paste(from: pasteboard, acceptsLocalFiles: currentRemoteHost == nil,
                                           bracketed: pane.surface?.bracketsPaste == true, in: window,
                                           input: { [weak self] text in
                guard self?.currentSession == session else { return }
                self?.terminal("write", pane: pane.id, args: ["data": text])
            }) || uploadPaste(from: pasteboard, pane: pane.id) else { return false }
        case "pane.insert_file", "pane.insert_photo":
            guard let pane = activePane, let session = currentSession, let window,
                  window.attachedSheet == nil else { return false }
            let host = currentRemoteHost
            let panel = NSOpenPanel()
            panel.prompt = "Insert"
            panel.allowsMultipleSelection = true
            if action == "pane.insert_photo" { panel.allowedContentTypes = [.image] }
            panel.beginSheetModal(for: window) { [weak self] response in
                guard response == .OK, let self, self.currentSession == session,
                      self.currentRemoteHost == host else { return }
                self.insertFiles(panel.urls, pane: pane.id)
            }
        case "com.superlogical.terminal.clear":
            guard let id = activePane?.id else { return false }
            terminal("clear", pane: id, args: [:])
        case "com.superlogical.terminal.reset":
            guard let id = activePane?.id else { return false }
            terminal("reset", pane: id, args: [:])
        case "pane.copy":
            guard activePane?.surface?.copySelection(to: pasteboard) == true else { return false }
        case "pane.select_all":
            guard activePane?.surface?.selectAll() == true else { return false }
        case "client.find.open": openFind()
        case "client.find.next", "client.find.previous":
            guard stepFind(forward: action == "client.find.next") else { return false }
        case "client.version.copy":
            let version = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "development"
            let server = connectedServerVersion.map { "\nSpot Server \($0)" } ?? ""
            return copyActionText("Spot \(version)\(server)", to: pasteboard)
        case "client.debug.copy":
            let version = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "development"
            let server = localServerStatus.map { "PID \($0.pid), API \($0.apiRevision)" } ?? "unavailable"
            let location = currentRemoteHost == nil ? "Local" : "SSH"
            let text = "Spot \(version)\nmacOS \(ProcessInfo.processInfo.operatingSystemVersionString)\nServer: \(server)\nHost: \(location)\nTabs: \(tabs.count)"
            return copyActionText(text, to: pasteboard)
        case "session.next": cycleSession(1)
        case "session.previous": cycleSession(-1)
        case "session.collapse": setSessionCollapsed(true)
        case "session.expand": setSessionCollapsed(false)
        case "session.collapse_others": collapseOtherSessions()
        case "client.palette.toggle": palette.toggle(); return true
        case "client.host.add": remoteHostEditor = RemoteHosts.Draft()
        case "client.host.switch":
            guard let value else { choosingHost = true; palette = true; return true }
            guard let destination = hostSwitchDestinations.first(where: { $0.id == value }) else { return false }
            choosingHost = false
            if let host = destination.host { connectHost(host) }
            else { returnToLocalSession() }
        case "client.settings": openSettings?(.general)
        case "client.onboarding": openOnboarding?()
        case "client.pair_device": openPairing?()
        case "client.setting.server.channel": openServerChannel?()
        case "client.theme.change": openSettings?(.themes)
        case "client.sidebar.toggle": toggleSidebar(preferences: preferences)
        case "client.tab_style.toggle":
            let current = preferences.string(forKey: WorkspacePreference.toolbarPlacement)
                .flatMap(WorkspaceToolbarPlacement.init(rawValue:)) ?? .above
            preferences.set(current.vertical ? WorkspaceToolbarPlacement.above.rawValue : WorkspaceToolbarPlacement.left.rawValue,
                            forKey: WorkspacePreference.toolbarPlacement)
        case "client.window.new": openNewWindow?()
        case "client.window.close": window?.performClose(nil)
        case "client.window.fullscreen.toggle": window?.toggleFullScreen(nil)
        case "client.tab.new": newTab()
        case "client.tab.close": closeTab(preferences: preferences)
        case "client.tab.close_others": closeOtherTabs()
        case "pane.close", "client.close": closePane(preferences: preferences)
        case "pane.close_others": closeOtherPanes()
        case "client.tab.next", "client.tab.previous":
            let placement = preferences.string(forKey: WorkspacePreference.toolbarPlacement)
                .flatMap(WorkspaceToolbarPlacement.init(rawValue:))
            cycleTab(action == "client.tab.next" ? 1 : -1, acrossSessions: placement == .left || placement == .right)
        case "client.tab.move.backward": moveTab(-1)
        case "client.tab.move.forward": moveTab(1)
        case "pane.split.right": split(.right)
        case "pane.split.auto": split(activePane?.preferredSplit ?? .right)
        case "pane.split.down": split(.down)
        case "pane.split.left": split(.left)
        case "pane.split.up": split(.up)
        case "pane.float":
            if let activePane { floatPane(activePane) }
        case "pane.new_floating": newFloatingPane()
        case "pane.minimize_floating":
            if let tab, let index = tab.floatingIndex(containing: tab.focus) {
                setFloatingLayers([tab.floating[index].id], minimized: true)
            }
        case "pane.minimize_all_floating":
            if let tab {
                let visible = tab.floating.filter { !$0.minimized }
                setFloatingLayers((visible.isEmpty ? tab.floating : visible).map(\.id), minimized: !visible.isEmpty)
            }
        case "pane.focus_next": cyclePane(1)
        case "pane.focus_previous": cyclePane(-1)
        case "pane.focus.left": focus(.left)
        case "pane.focus.right": focus(.right)
        case "pane.focus.up": focus(.up)
        case "pane.focus.down": focus(.down)
        case "pane.zoom": zoom.toggle()
        case "client.font.increase": fontSize = min(Double(TerminalFontOptions.pointSizes.upperBound), fontSize + 1)
        case "client.font.decrease": fontSize = max(Double(TerminalFontOptions.pointSizes.lowerBound), fontSize - 1)
        case "client.font.reset": fontSize = 12
        case "client.scroll.top": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_TOP)
        case "client.scroll.bottom": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_BOTTOM)
        case "client.scroll.page_up": activePane?.surface?.scrollPages(-1)
        case "client.scroll.page_down": activePane?.surface?.scrollPages(1)
        case "client.prompt.previous": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA_PROMPT, delta: -1)
        case "client.prompt.next": activePane?.surface?.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA_PROMPT, delta: 1)
        case "pane.send_key":
            if let chord, let text = Self.terminalKeys[chord], let pane = activePane {
                terminal("write", pane: pane.id, args: ["data": text])
            }
        default: return false
        }
        if palette { palette = false }
        return true
    }

    private static let terminalKeys = ["cmd+backspace": "\u{15}", "cmd+left": "\u{01}", "cmd+right": "\u{05}",
                                       "alt+left": "\u{1b}b", "alt+right": "\u{1b}f"]

    private static func movePaneDirection(_ action: String) -> SplitDirection? {
        let prefix = "pane.move."
        guard action.hasPrefix(prefix) else { return nil }
        return SplitDirection(rawValue: String(action.dropFirst(prefix.count)))
    }

    func showAppUpdateResult(_ state: AppUpdates.State) {
        guard terminalNotice == nil else { return }
        let detail: String
        switch state {
        case .failed(let message): detail = message
        default: detail = ""
        }
        let notice = TerminalNotice(title: state.title, body: detail, open: { [weak self] in self?.openSettings?(.general) })
        terminalNotice = notice
        DispatchQueue.main.asyncAfter(deadline: .now() + 7) { [weak self] in
            if self?.terminalNotice?.id == notice.id { self?.terminalNotice = nil }
        }
    }
}

struct PaletteInput {
    let prompt: String
    var available: (Workspace) -> Bool = { _ in true }
    let operation: (String, Workspace, UserDefaults) -> ((UserDefaults) -> Void)?

    private init(prompt: String, available: @escaping (Workspace) -> Bool = { _ in true },
                 operation: @escaping (String, Workspace) -> ((UserDefaults) -> Void)?) {
        self.prompt = prompt
        self.available = available
        self.operation = { text, workspace, _ in operation(text, workspace) }
    }

    private init(prompt: String, usingPreferences operation: @escaping (String, Workspace, UserDefaults) -> ((UserDefaults) -> Void)?) {
        self.prompt = prompt
        self.operation = operation
    }

    private static func setting(_ key: String, prompt: String, parse: @escaping (String) -> Any?) -> Self {
        Self(prompt: prompt) { text, _ in
            guard let value = parse(text.trimmingCharacters(in: .whitespacesAndNewlines)) else { return nil }
            return { $0.set(value, forKey: key) }
        }
    }

    private static func number(_ key: String, _ range: ClosedRange<Double>, whole: Bool = false) -> Self {
        setting(key, prompt: "Enter a number") { text in
            guard let value = Double(text), value.isFinite else { return nil }
            let bounded = min(range.upperBound, max(range.lowerBound, value))
            return whole ? String(Int(bounded.rounded())) : bounded
        }
    }

    private static func adjustableNumber(_ key: String, _ range: ClosedRange<Int>, step: Int = 1,
                                         initial: Double, offset: Double = 0, integerOnly: Bool = false,
                                         prompt: String = "Enter a number, increase <steps>, decrease <steps>, or reset",
                                         scale: Double = 1,
                                         baseline: ((UserDefaults) -> Double)? = nil) -> Self {
        Self(prompt: prompt, usingPreferences: { text, _, _ in
            let words = text.lowercased().split(whereSeparator: \.isWhitespace)
            if words == ["reset"] { return { $0.removeObject(forKey: key) } }
            let clamp: (Double) -> Double = { min(Double(range.upperBound), max(Double(range.lowerBound), $0)) }
            if words.count == 1, let value = Double(words[0]), value.isFinite {
                guard !integerOnly || Int(words[0]) != nil else { return nil }
                return { $0.set(clamp(value * scale) / scale + offset, forKey: key) }
            }
            guard words.count == 2, let steps = Int(words[1]), steps >= 0,
                  words[0] == "increase" || words[0] == "decrease" else { return nil }
            let delta = Double(steps) * Double(step) * (words[0] == "increase" ? 1 : -1)
            return { defaults in
                let current = baseline?(defaults) ?? defaults.object(forKey: key) as? Double ?? initial
                defaults.set(clamp((current - offset) * scale + delta) / scale + offset, forKey: key)
            }
        })
    }

    private static func theme(_ key: String, _ themes: [SettingsTheme]) -> Self {
        setting(key, prompt: themes.map(\.name).joined(separator: ", ")) { value in
            return themes.first {
                $0.name.caseInsensitiveCompare(value) == .orderedSame || $0.id.caseInsensitiveCompare(value) == .orderedSame
            }?.id
        }
    }

    private static func command<T>(prompt: String, available: @escaping (Workspace) -> Bool,
                                   parse: @escaping (String, Workspace) -> T?,
                                   run: @escaping (Workspace, T) -> Void) -> Self {
        Self(prompt: prompt, available: available) { text, workspace in
            guard let value = parse(text.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(), workspace) else { return nil }
            return { _ in run(workspace, value) }
        }
    }

    private static func host(named value: String, in hosts: [SSHRemoteHost]) -> SSHRemoteHost? {
        let matches = hosts.filter {
            $0.id.uuidString.caseInsensitiveCompare(value) == .orderedSame || $0.title.caseInsensitiveCompare(value) == .orderedSame
        }
        return matches.count == 1 ? matches[0] : nil
    }

    private static func terminalPath(prompt: String, changeDirectory: Bool) -> Self {
        Self(prompt: prompt, available: { $0.activePane != nil }) { text, workspace in
            guard !text.isEmpty, !text.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains),
                  let pane = workspace.activePane else { return nil }
            let quoted = "'" + text.replacingOccurrences(of: "'", with: "'\\''") + "'"
            return { _ in
                workspace.recordTerminalPath(text)
                workspace.terminal("write", pane: pane.id, args: [
                    "data": changeDirectory ? "\u{15}cd -- \(quoted)\r" : quoted
                ])
            }
        }
    }

    static let actions: [String: Self] = [
        "client.setting.remote_hosts.ssh.custom_path": setting(SSHAgentChoice.socketPreferenceKey, prompt: "SSH agent socket path") {
            $0
        },
        "client.setting.notifications.activity.sound_volume": Self(prompt: "Enter a volume, increase <steps>, decrease <steps>, or reset") { text, _ in
            let words = text.lowercased().split(whereSeparator: \.isWhitespace)
            if words == ["reset"] {
                return { $0.removeObject(forKey: NotificationPreference.volume) }
            }
            if words.count == 1, let amount = Double(words[0]), amount.isFinite {
                return { $0.set(min(1, max(0, amount)), forKey: NotificationPreference.volume) }
            }
            guard words.count == 2, let steps = Int(words[1]), steps >= 0,
                  words[0] == "increase" || words[0] == "decrease" else { return nil }
            let delta = Double(steps) * NotificationPreference.volumeStep * (words[0] == "increase" ? 1 : -1)
            return { defaults in
                let volume = defaults.object(forKey: NotificationPreference.volume) as? Double ?? NotificationPreference.defaultVolume
                defaults.set(min(1, max(0, volume + delta)), forKey: NotificationPreference.volume)
            }
        },
        "client.setting.terminal.shell.command": setting(ShellStartupCommand.preferenceKey, prompt: "Executable and arguments") {
            ShellStartupCommand.arguments($0) == nil ? nil : $0
        },
        "client.update.set_automation": command(prompt: "notify, download, or install",
            available: { $0.appUpdates != nil }, parse: { value, _ in AppUpdates.Automation(rawValue: value) },
            run: { $0.appUpdates?.setAutomation($1) }),
        "client.update.set_channel": command(prompt: "stable, preview, or snapshot",
            available: { $0.appUpdates?.canChangeChannel == true }, parse: { value, _ in AppUpdates.Channel(rawValue: value) },
            run: { $0.appUpdates?.setChannel($1) }),
        "pane.go_to_directory": terminalPath(prompt: "Enter a directory path", changeDirectory: true),
        "pane.insert_path": terminalPath(prompt: "Enter a path to insert", changeDirectory: false),
        "client.setting.interface.window.sidebar_text_size": adjustableNumber(WorkspacePreference.sidebarTextSize,
            SidebarTypography.range, initial: 13, baseline: {
                SidebarTypography.pointSize($0.double(forKey: WorkspacePreference.sidebarTextSize),
                                            system: SidebarTypography.systemPointSize($0))
            }),
        "client.setting.interface.pane_padding.horizontal": number(WorkspacePreference.paddingX, 0...40),
        "client.setting.interface.pane_padding.vertical": number(WorkspacePreference.paddingY, 0...40),
        "client.setting.terminal.typography.size": adjustableNumber("Workspace.terminalFontPointSize",
            TerminalFontOptions.pointSizes, initial: 12,
            prompt: "Enter a font size (\(TerminalFontOptions.pointSizes.lowerBound)–\(TerminalFontOptions.pointSizes.upperBound) pt), increase <steps>, decrease <steps>, or reset"),
        "client.setting.terminal.typography.line_height": adjustableNumber(WorkspacePreference.terminalLineHeight,
            TerminalFontOptions.lineHeightAdjustments, step: TerminalFontOptions.lineHeightStep, initial: 100, offset: 100),
        "client.setting.terminal.typography.font": setting(WorkspacePreference.terminalFontName, prompt: "Enter a font family") { name in
            let manager = NSFontManager.shared
            guard let family = manager.availableFontFamilies.first(where: { $0.caseInsensitiveCompare(name) == .orderedSame })
            else { return nil }
            return manager.font(withFamily: family, traits: [], weight: 5, size: 12)?.fontName
        },
        "client.setting.terminal.typography.style": Self(prompt: "Enter an installed style of the terminal font", usingPreferences: { text, _, preferences in
            let style = text.trimmingCharacters(in: .whitespacesAndNewlines)
            let name = preferences.string(forKey: WorkspacePreference.terminalFontName) ?? TerminalFontOptions.defaultFace
            guard let face = TerminalFontOptions.installedFace(style: style, of: name) else { return nil }
            return { defaults in
                defaults.set(face, forKey: WorkspacePreference.terminalFontName)
                defaults.set(false, forKey: WorkspacePreference.terminalBaseItalic)
            }
        }),
        "client.setting.terminal.advanced_fonts.character_spacing": Self(prompt: "Enter a number") { text, _ in
            guard let value = Double(text.trimmingCharacters(in: .whitespacesAndNewlines)), value.isFinite else { return nil }
            return { defaults in
                let unit = defaults.string(forKey: WorkspacePreference.characterSpacingUnit)
                    .flatMap(TerminalCharacterSpacingUnit.init(rawValue:)) ?? .pixels
                defaults.set(String(unit.clamped(value)), forKey: WorkspacePreference.characterSpacing)
            }
        },
        "client.setting.interface.tabs.count": setting(WorkspacePreference.tabIconCount, prompt: "Enter an icon count (0–5)") {
            Int($0).map { min(5, max(0, $0)) }
        },
        "client.setting.interface.active_panes.active_border_opacity":
            adjustableNumber(WorkspacePreference.paneBorderOpacity, 0...100, step: 5, initial: 1,
                             prompt: "Enter an opacity from 0 to 1, increase <steps>, decrease <steps>, or reset", scale: 100),
        "client.setting.interface.inactive_panes.content_opacity": number(WorkspacePreference.inactiveContent, 0...1),
        "client.setting.interface.inactive_panes.surface_opacity": number(WorkspacePreference.inactiveSurface, 0...1),
        "client.setting.terminal.advanced_fonts.fallback_fonts":
            setting(WorkspacePreference.terminalFallbacks, prompt: "Enter comma-separated font families") { text in
                let families = NSFontManager.shared.availableFontFamilies
                var result: [String] = []
                if !text.isEmpty {
                    for entry in text.components(separatedBy: ",") {
                        let name = entry.trimmingCharacters(in: .whitespacesAndNewlines)
                        guard let family = families.first(where: { $0.caseInsensitiveCompare(name) == .orderedSame }) else { return nil }
                        if !result.contains(family) { result.append(family) }
                    }
                }
                return result
            },
        "client.setting.terminal.cursor.interval":
            adjustableNumber(TerminalCursorBlinkSpeed.intervalKey, TerminalCursorBlinkSpeed.intervalRange,
                             step: TerminalCursorBlinkSpeed.intervalStep,
                             initial: Double(TerminalCursorBlinkSpeed.defaultInterval), integerOnly: true),
        "client.setting.terminal.new_sessions.default_folder":
            setting(WorkspacePreference.defaultTerminalFolder, prompt: "Enter an absolute folder path") {
                $0.isEmpty || $0.hasPrefix("/") ? $0 : nil
            },
        "client.setting.terminal.cursor.shader": Self(prompt: "Off or Comet") { text, _ in
            let value = text.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard value == "off" || value == "comet" else { return nil }
            return { defaults in
                if value == "comet" { defaults.set(value, forKey: WorkspacePreference.cursorShader) }
                defaults.set(value == "comet", forKey: WorkspacePreference.cursorShadersEnabled)
            }
        },
        "client.setting.themes.light.palette": theme(WorkspacePreference.lightTheme, SettingsTheme.light),
        "client.setting.themes.dark.palette": theme(WorkspacePreference.darkTheme, SettingsTheme.dark),
        "client.appearance.switch_mode": Self(prompt: "light, dark, or toggle") { text, _ in
            let mode = text.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard ["light", "dark", "toggle"].contains(mode) else { return nil }
            return { defaults in
                let key = "Workspace.appearance"
                guard mode == "toggle" else { defaults.set(mode, forKey: key); return }
                let current = defaults.string(forKey: key).flatMap(SpotAppearance.init(rawValue:)) ?? .system
                let dark = current == .dark || (current == .system && NSApp?.effectiveAppearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua)
                defaults.set(dark ? "light" : "dark", forKey: key)
            }
        },
        "client.tab.move": command(prompt: "backward or forward", available: { $0.tabs.count > 1 }, parse: { text, _ in
            text == "backward" ? -1 : text == "forward" ? 1 : nil
        }, run: { $0.moveTab($1) }),
        "pane.split": command(prompt: "left, right, up, down, or auto", available: { $0.activePane != nil }, parse: {
            $0 == "auto" ? $1.activePane?.preferredSplit : SplitDirection(rawValue: $0)
        }, run: { $0.split($1) }),
        "pane.focus": command(prompt: "left, right, up, or down", available: { ($0.tab?.tree.panes.count ?? 0) > 1 },
                              parse: { text, _ in SplitDirection(rawValue: text) }, run: { $0.focus($1, wrap: true) }),
        "pane.move": command(prompt: "left, right, up, or down", available: { ($0.tab?.tree.panes.count ?? 0) > 1 }, parse: {
            guard let direction = SplitDirection(rawValue: $0), $1.neighbor(in: direction) != nil else { return nil }
            return direction
        }, run: { $0.movePane($1) }),
        "client.tab.goto": Self(prompt: "Enter a tab number, or -1 for the last tab", available: { !$0.tabs.isEmpty }) {
            text, workspace in
            guard let index = Int(text.trimmingCharacters(in: .whitespacesAndNewlines)),
                  index == -1 || (index > 0 && index <= workspace.tabs.count),
                  let tab = index == -1 ? workspace.tabs.last : workspace.tabs[index - 1] else { return nil }
            return { _ in workspace.select(tab.id) }
        },
        "client.scroll.lines": Self(prompt: "Enter the number of lines (negative to scroll back)",
                                    available: { $0.activePane?.surface != nil }) { text, workspace in
            guard let count = Int(text.trimmingCharacters(in: .whitespacesAndNewlines)),
                  let surface = workspace.activePane?.surface else { return nil }
            return { _ in surface.scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA, delta: count) }
        },
        "client.scroll.pages": Self(prompt: "Enter the number of pages (negative to scroll back)",
                                    available: { $0.activePane?.surface != nil }) { text, workspace in
            guard let count = Double(text.trimmingCharacters(in: .whitespacesAndNewlines)), count.isFinite,
                  let surface = workspace.activePane?.surface else { return nil }
            return { _ in surface.scrollPages(count) }
        },
        "client.host.connect": command(prompt: "Enter a saved host name or ID",
                                      available: { workspace in
            workspace.currentSession != nil && workspace.remoteHosts.hosts.contains { $0.id != workspace.currentRemoteHost }
        }, parse: { text, workspace in
            host(named: text, in: workspace.remoteHosts.hosts.filter { $0.id != workspace.currentRemoteHost })
        }, run: { $0.connectHost($1) }),
        "client.host.forward_port": Self(prompt: "Port, host:port, or URL", available: { $0.canForwardPort }) { text, workspace in
            guard let target = SSHForwardTarget(text) else { return nil }
            return { _ in workspace.forwardPort(target) }
        },
        "client.host.close_port_forward": command(prompt: "Choose a port forward to close",
                                                  available: { $0.canForwardPort && !$0.portForwards.isEmpty },
                                                  parse: { text, workspace in
            guard let port = UInt16(text) else { return nil }
            return workspace.portForwards.first { $0.localPort == port }
        }, run: { $0.closePortForward($1) }),
        "client.host.disconnect": command(prompt: "Enter the connected host name or ID",
                                         available: { $0.startupRemoteHost == nil && $0.currentRemoteHost != nil }, parse: { text, workspace in
            host(named: text, in: workspace.remoteHosts.hosts.filter { $0.id == workspace.currentRemoteHost })
        }, run: { workspace, _ in workspace.returnToLocalSession() }),
        "client.host.remove": command(prompt: "Enter the name or ID of the saved host to remove",
                                     available: { workspace in
            workspace.remoteHosts.hosts.contains { $0.id != workspace.currentRemoteHost && $0.id != workspace.connectingHost }
        }, parse: { text, workspace in
            host(named: text, in: workspace.remoteHosts.hosts.filter {
                $0.id != workspace.currentRemoteHost && $0.id != workspace.connectingHost
            })
        }, run: { workspace, host in
            do { try workspace.remoteHosts.remove(host) }
            catch { workspace.failure = error.localizedDescription }
        })
    ]
}

private struct PalettePreference {
    private let assign: ((String, UserDefaults) -> Bool)?
    private let update: (UserDefaults) -> Void

    private init(assign: ((String, UserDefaults) -> Bool)? = nil, update: @escaping (UserDefaults) -> Void) {
        self.assign = assign
        self.update = update
    }

    func apply(_ defaults: UserDefaults, value: String?) -> Bool {
        if let value, let assign { return assign(value, defaults) }
        update(defaults)
        return true
    }

    private static func toggle(_ key: String, initial: Bool, acceptsValue: Bool = false) -> Self {
        Self(assign: acceptsValue ? { value, defaults in
            guard let enabled = Bool(value) else { return false }
            defaults.set(enabled, forKey: key)
            return true
        } : nil) { defaults in
            defaults.set(!((defaults.object(forKey: key) as? Bool) ?? initial), forKey: key)
        }
    }

    private static func cycle(_ key: String, _ choices: [String], values: [String: String]? = nil) -> Self {
        Self(assign: values.map { values in
            { value, defaults in
                guard let choice = values[value] else { return false }
                defaults.set(choice, forKey: key)
                return true
            }
        }) { defaults in
            let current = defaults.string(forKey: key) ?? choices[0]
            let index = choices.firstIndex(of: current) ?? -1
            defaults.set(choices[(index + 1) % choices.count], forKey: key)
        }
    }

    private static func select(_ key: String, _ choices: [String]) -> Self {
        cycle(key, choices, values: Dictionary(uniqueKeysWithValues: choices.map { ($0, $0) }))
    }

    private static func activityStatus(_ event: ActivityNotificationEvent) -> Self {
        Self(assign: { text, defaults in
            if let enabled = Bool(text) {
                defaults.set(enabled, forKey: event.enabledKey)
                return true
            }
            let arguments = text.split { $0.isWhitespace || $0 == "," }
            guard !arguments.isEmpty else { return false }
            let boolKeys = Dictionary(uniqueKeysWithValues: [("value", event.enabledKey)] +
                ActivityNotificationChannel.allCases.map { ($0.argument, event.key($0)) })
            var updates: [String: Any] = [:]
            for argument in arguments {
                let parts = argument.split(separator: "=", omittingEmptySubsequences: false)
                guard parts.count == 2 else { return false }
                let name = String(parts[0])
                let value = String(parts[1])
                if name == "sound_name", let sound = ActivitySoundName(rawValue: value), updates[event.soundNameKey] == nil {
                    updates[event.soundNameKey] = sound.rawValue
                } else if let key = boolKeys[name], let enabled = Bool(value), updates[key] == nil {
                    updates[key] = enabled
                } else {
                    return false
                }
            }
            for (key, value) in updates { defaults.set(value, forKey: key) }
            return true
        }) { defaults in
            defaults.set(!event.isEnabled(defaults: defaults), forKey: event.enabledKey)
        }
    }

    static let actions: [String: Self] = [
        "client.setting.notifications.overview.position": Self(assign: { value, defaults in
            guard let position = NoticePosition.allCases.first(where: {
                $0.rawValue.lowercased().replacingOccurrences(of: " ", with: "_") == value
            }) else { return false }
            defaults.set(position.rawValue, forKey: NotificationPreference.position)
            return true
        }) { defaults in
            let positions = NoticePosition.allCases
            let current = defaults.string(forKey: NotificationPreference.position)
                .flatMap(NoticePosition.init(rawValue:)) ?? .topRight
            let index = positions.firstIndex(of: current) ?? 0
            defaults.set(positions[(index + 1) % positions.count].rawValue, forKey: NotificationPreference.position)
        },
        "client.setting.notifications.macos.terminal_notifications":
            toggle(NotificationPreference.terminalAlerts, initial: true, acceptsValue: true),
        "client.setting.notifications.activity.system_notifications": toggle(NotificationPreference.activityAlerts, initial: true, acceptsValue: true),
        "client.setting.notifications.activity.dock_badge": toggle(NotificationPreference.badge, initial: true, acceptsValue: true),
        "client.setting.notifications.activity.sounds": toggle(NotificationPreference.sound, initial: true, acceptsValue: true),
        "client.setting.notifications.activity.tab_activity":
            toggle(WorkspacePreference.showsTabActivity, initial: WorkspacePreference.showsTabActivityDefault),
        "client.setting.notifications.activity.idle_in_activity":
            toggle(WorkspacePreference.showsIdleActivity, initial: WorkspacePreference.showsIdleActivityDefault),
        "client.setting.notifications.activity.status_working": activityStatus(.working),
        "client.setting.notifications.activity.status_blocked": activityStatus(.blocked),
        "client.setting.notifications.activity.status_error": activityStatus(.error),
        "client.setting.notifications.activity.status_done": activityStatus(.done),
        "client.setting.interface.appearance.scheme": cycle("Workspace.appearance", SpotAppearance.allCases.map(\.rawValue)),
        "client.setting.interface.animation.style":
            select(WorkspacePreference.animationStyle, WorkspaceAnimationStyle.allCases.map(\.rawValue)),
        "client.setting.interface.toolbar.layout":
            select(WorkspacePreference.toolbarPlacement, WorkspaceToolbarPlacement.allCases.map(\.rawValue)),
        "client.setting.interface.appearance.style": Self { defaults in
            let style = defaults.string(forKey: WorkspacePreference.interfaceStyle)
                .flatMap(SettingsInterfaceStyle.init(rawValue:)) ?? .classic
            defaults.set((style.isGlass ? SettingsInterfaceStyle.classic : .glass).rawValue,
                         forKey: WorkspacePreference.interfaceStyle)
        },
        "client.setting.interface.appearance.tint": Self { defaults in
            let style = defaults.string(forKey: WorkspacePreference.interfaceStyle)
                .flatMap(SettingsInterfaceStyle.init(rawValue:)) ?? .classic
            defaults.set(SettingsInterfaceStyle.glassStyle(tinted: !style.tintsWithTheme).rawValue,
                         forKey: WorkspacePreference.interfaceStyle)
        },
        "client.setting.interface.pane_padding.program_background":
            toggle(WorkspacePreference.tintsPanesWithProgramBackground, initial: true),
        "client.setting.interface.toolbar.auto_hide_toolbar": cycle(WorkspacePreference.toolbarBehavior, ["", "onHover"]),
        "client.setting.interface.tab_behavior.fill": toggle(WorkspacePreference.fillTabs, initial: false),
        "client.setting.interface.tab_closing.last_tab": cycle(WorkspacePreference.lastTabCloseBehavior, ["", "keepSession"]),
        "client.setting.interface.tabs.color": cycle(WorkspacePreference.tabIconColor, ["", "never"]),
        "client.setting.interface.tabs.shell_icon_theme": cycle(WorkspacePreference.shellIconTheme, ["", "themed"]),
        "client.setting.interface.panes.density": cycle(WorkspacePreference.paneDensity, ["comfortable", "compact"]),
        "client.setting.interface.panes.headers": Self { defaults in
            let hover = defaults.string(forKey: WorkspacePreference.paneHeaderVisibility) != "onHover"
            defaults.set(hover ? "onHover" : "", forKey: WorkspacePreference.paneHeaderVisibility)
            defaults.set(!hover, forKey: WorkspacePreference.showsPaneHeaders)
        },
        "client.setting.interface.pane_padding.color": cycle(WorkspacePreference.terminalPaddingColor, ["", "extend-always"]),
        "client.setting.interface.active_panes.active_border": toggle(WorkspacePreference.paneBorder, initial: false, acceptsValue: true),
        "client.setting.interface.window.window_width": toggle(WorkspacePreference.preserveSidebarWindowWidth, initial: true, acceptsValue: true),
        "client.setting.interface.window.sidebar_swipe":
            cycle(WorkspacePreference.sidebarSwipe, SidebarSwipe.allCases.map(\.rawValue),
                  values: Dictionary(uniqueKeysWithValues: SidebarSwipe.allCases.map { ($0.actionValue, $0.rawValue) })),
        "client.setting.interface.active_panes.active_border_color":
            select(WorkspacePreference.paneBorderColor, PaneHighlightColor.allCases.map(\.rawValue)),
        "client.setting.interface.active_panes.active_border_animation":
            select(WorkspacePreference.paneBorderTransition, PaneHighlightTransition.allCases.map(\.rawValue)),
        "client.setting.interface.splits_focus.autobalance": toggle("Workspace.balancesSplitsOnCreation", initial: true),
        "client.setting.themes.light.extended_palette": toggle("Workspace.lightUsesExtendedThemePalette", initial: true),
        "client.setting.themes.dark.extended_palette": toggle("Workspace.darkUsesExtendedThemePalette", initial: true),
        "client.setting.terminal.colors.display_p3": toggle(WorkspacePreference.terminalDisplayP3, initial: false),
        "client.setting.terminal.colors.contrast": toggle(WorkspacePreference.terminalMinimumContrast, initial: true),
        "client.setting.terminal.colors.palette": toggle(WorkspacePreference.terminalForceThemePalette, initial: false),
        "client.setting.interface.splits_focus.focus_follows_mouse":
            toggle(WorkspacePreference.focusFollowsMouse, initial: false),
        "client.setting.interface.keyboard_trackpad.use_gestures":
            toggle(WorkspacePreference.trackpadGestures, initial: true, acceptsValue: true),
        "client.setting.interface.launch.show_window":
            toggle(WorkspacePreference.showWindowAtLaunch, initial: true, acceptsValue: true),
        "client.setting.interface.app_icon.show_app_icon":
            cycle(AppIconVisibility.preference, AppIconVisibility.allCases.map(\.rawValue),
                  values: Dictionary(uniqueKeysWithValues: AppIconVisibility.allCases.map {
                      ($0.rawValue.lowercased().replacingOccurrences(of: " ", with: "_"), $0.rawValue)
                  })),
        "client.setting.terminal.advanced_fonts.ligatures": toggle(WorkspacePreference.terminalLigatures, initial: true),
        "client.setting.terminal.advanced_fonts.smoothing": toggle(WorkspacePreference.terminalSmoothing, initial: false),
        "client.setting.terminal.advanced_fonts.bold_italic": Self { defaults in
            let bold = defaults.object(forKey: WorkspacePreference.terminalBold) as? Bool ?? true
            let italic = defaults.object(forKey: WorkspacePreference.terminalItalic) as? Bool ?? true
            let modes = [(true, true), (true, false), (false, true), (false, false)]
            let index = modes.firstIndex { $0 == (bold, italic) } ?? 0
            let next = modes[(index + 1) % modes.count]
            defaults.set(next.0, forKey: WorkspacePreference.terminalBold)
            defaults.set(next.1, forKey: WorkspacePreference.terminalItalic)
        },
        "client.setting.terminal.cursor.style": cycle(TerminalCursorShape.preferenceKey, TerminalCursorShape.allCases.map(\.rawValue)),
        "client.setting.terminal.cursor.blink": Self(assign: { value, defaults in
            guard let speed = TerminalCursorBlinkSpeed(rawValue: value) else { return false }
            defaults.set(speed.rawValue, forKey: TerminalCursorBlinkSpeed.preferenceKey)
            return true
        }) { defaults in
            let key = TerminalCursorBlinkSpeed.preferenceKey
            let speed = defaults.string(forKey: key).flatMap(TerminalCursorBlinkSpeed.init(rawValue:)) ?? .normal
            let choices = TerminalCursorBlinkSpeed.allCases
            if let index = choices.firstIndex(of: speed) {
                defaults.set(choices[(index + 1) % choices.count].rawValue, forKey: key)
            }
        },
        "client.setting.terminal.keyboard.option":
            cycle(TerminalOptionKey.preferenceKey, TerminalOptionKey.allCases.map(\.rawValue),
                  values: Dictionary(uniqueKeysWithValues: TerminalOptionKey.allCases.map {
                      ($0.rawValue.replacingOccurrences(of: "-", with: "_"), $0.rawValue)
                  })),
        "client.setting.terminal.keyboard.sequence_hints": toggle(WorkspacePreference.keySequenceHints, initial: true, acceptsValue: true),
        "client.setting.terminal.scrolling.smooth": toggle(WorkspacePreference.smoothTerminalScrolling, initial: false, acceptsValue: true),
        "client.setting.terminal.resizing.smooth": toggle(WorkspacePreference.smoothTerminalResizing, initial: true, acceptsValue: true),
        "client.setting.terminal.selection.copy_on_select":
            toggle(WorkspacePreference.terminalCopyOnSelection, initial: false, acceptsValue: true),
        "client.setting.terminal.selection.play_animation_on_copy":
            toggle(WorkspacePreference.terminalAnimateCopy, initial: true, acceptsValue: true),
        "client.setting.terminal.selection.foreground":
            cycle(WorkspacePreference.terminalSelectionForeground, TerminalSelectionColor.allCases.map(\.rawValue),
                  values: TerminalSelectionColor.actionValues),
        "client.setting.terminal.selection.background":
            cycle(WorkspacePreference.terminalSelectionBackground, TerminalSelectionColor.allCases.map(\.rawValue),
                  values: TerminalSelectionColor.actionValues),
        "client.setting.terminal.selection.corners": toggle(WorkspacePreference.terminalRoundSelection, initial: true, acceptsValue: true),
        "client.setting.terminal.links.custom_schemes":
            cycle(TerminalPermission.openLinksKey, TerminalPermission.allCases.map(\.rawValue),
                  values: ["ask": TerminalPermission.ask.rawValue, "always": TerminalPermission.allow.rawValue,
                           "never": TerminalPermission.deny.rawValue]),
        "client.setting.terminal.path_browser.recent_paths":
            toggle(WorkspacePreference.recentTerminalPaths, initial: true, acceptsValue: true),
        "client.setting.terminal.colors.bold_bright": Self(assign: { value, defaults in
            guard let mode = TerminalBoldBrightMode(rawValue: value) else { return false }
            defaults.set(mode.rawValue, forKey: TerminalBoldBrightMode.preferenceKey)
            return true
        }) { defaults in
            let key = TerminalBoldBrightMode.preferenceKey
            let current = TerminalBoldBrightMode(value: defaults.string(forKey: key) ?? "",
                                                 legacyEnabled: defaults.bool(forKey: TerminalBoldBrightMode.legacyPreferenceKey))
            let choices = TerminalBoldBrightMode.allCases
            if let index = choices.firstIndex(of: current) {
                defaults.set(choices[(index + 1) % choices.count].rawValue, forKey: key)
            }
        },
        "client.setting.terminal.cursor.force": toggle(TerminalCursorShape.forcePreferenceKey, initial: false),
        "client.setting.terminal.titles.prefer_generated":
            toggle(WorkspacePreference.prefersGeneratedTitles, initial: true, acceptsValue: true),
        "client.setting.terminal.cursor.shaders": Self { defaults in
            let enabled = !defaults.bool(forKey: WorkspacePreference.cursorShadersEnabled)
            if enabled, (defaults.string(forKey: WorkspacePreference.cursorShader) ?? "").isEmpty {
                defaults.set("comet", forKey: WorkspacePreference.cursorShader)
            }
            defaults.set(enabled, forKey: WorkspacePreference.cursorShadersEnabled)
        },
        "client.setting.remote_hosts.ssh.agent":
            select(SSHAgentChoice.preferenceKey, SSHAgentChoice.allCases.map(\.rawValue)),
        "client.setting.developer.mode.enabled": toggle("rex.developer-mode-enabled", initial: false)
    ]
}

private func copyActionText(_ text: String, to pasteboard: NSPasteboard) -> Bool {
    pasteboard.clearContents()
    return pasteboard.setString(text, forType: .string)
}
