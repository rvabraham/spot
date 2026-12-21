import AppKit
import SwiftUI

final class TerminalPane: ObservableObject, Identifiable {
    let id: String
    @Published var revision = 0
    @Published var failure: String?
    private(set) var surface: TerminalSurface?
    private var stream: TerminalStream?
    private var grid: [String: Int]?

    init(_ id: String, stream: TerminalStream) {
        self.id = id
        self.stream = stream
        surface = TerminalSurface(nonce: stream.nonce) { [weak self] in self?.revision &+= 1 }
        DispatchQueue.global(qos: .userInitiated).async { [weak self, stream] in
            do {
                while true {
                    let bytes = try stream.receive()
                    DispatchQueue.main.async { [weak self] in
                        guard let self, self.failure == nil else { return }
                        do { try self.surface?.append(bytes) }
                        catch {
                            self.failure = error.localizedDescription
                            stream.shutdown()
                        }
                    }
                }
            } catch {
                DispatchQueue.main.async { [weak self] in
                    guard let self, self.failure == nil else { return }
                    self.failure = error.localizedDescription
                }
            }
        }
    }

    deinit { stream?.shutdown() }

    func resized(_ newGrid: [String: Int]) -> Bool {
        guard grid != newGrid else { return false }
        grid = newGrid
        return true
    }
}

enum SplitDirection {
    case left, right, up, down

    var horizontal: Bool { self == .left || self == .right }
    var before: Bool { self == .left || self == .up }
}

indirect enum PaneTree {
    case terminal(TerminalPane)
    case split(Bool, PaneTree, PaneTree)

    var panes: [TerminalPane] {
        switch self {
        case let .terminal(pane): return [pane]
        case let .split(_, a, b): return a.panes + b.panes
        }
    }

    func positions(in rect: CGRect = CGRect(x: 0, y: 0, width: 1, height: 1)) -> [String: CGRect] {
        switch self {
        case let .terminal(pane):
            return [pane.id: rect]
        case let .split(horizontal, a, b):
            let halves = rect.divided(atDistance: (horizontal ? rect.width : rect.height) / 2,
                                      from: horizontal ? .minXEdge : .minYEdge)
            return a.positions(in: halves.slice).merging(b.positions(in: halves.remainder)) { first, _ in first }
        }
    }

    func inserting(_ newPane: TerminalPane, at id: String, direction: SplitDirection) -> Self {
        switch self {
        case let .terminal(pane) where pane.id == id:
            let new = Self.terminal(newPane)
            return direction.before ? .split(direction.horizontal, new, self) : .split(direction.horizontal, self, new)
        case .terminal:
            return self
        case let .split(horizontal, a, b):
            return .split(horizontal, a.inserting(newPane, at: id, direction: direction),
                          b.inserting(newPane, at: id, direction: direction))
        }
    }

    func removing(_ id: String) -> Self? {
        switch self {
        case let .terminal(pane): return pane.id == id ? nil : self
        case let .split(horizontal, a, b):
            let left = a.removing(id), right = b.removing(id)
            if let left, let right { return .split(horizontal, left, right) }
            return left ?? right
        }
    }
}

struct WorkspaceTab: Identifiable {
    let id: String
    var tree: PaneTree
    var focus: String
}

final class Workspace: ObservableObject {
    @Published private(set) var tabs: [WorkspaceTab] = []
    @Published private(set) var selection: String?
    @Published var failure: String?
    @Published var sidebar = false
    @Published var palette = false
    @Published var fontSize: CGFloat = 12
    @Published var zoom = false
    var openSettings: ((SettingsDestination) -> Void)?
    private var starting = false
    private var modifying = false
    private let worker = DispatchQueue(label: "spot.control", qos: .userInitiated)
    private let runtime = Runtime()

    var tab: WorkspaceTab? { tabs.first { $0.id == selection } }
    var activePane: TerminalPane? { tab.flatMap { tab in tab.tree.panes.first { $0.id == tab.focus } } }

    init() {
        NotificationCenter.default.addObserver(forName: NSApplication.willTerminateNotification, object: nil,
                                               queue: nil) { [weak self] _ in
            guard let self else { return }
            self.worker.sync { self.runtime.close() }
        }
    }

    func start() {
        guard !starting else { return }
        starting = true
        update(taking: { runtime in
            let server = try LocalSpotServer()
            let control = try server.connect()
            runtime.server = server
            runtime.control = control
            let created = try control.request("session.create", ["initial_windows": [["layout": Self.shell]]])
            guard let session = created["session_id"] as? String,
                  let first = (created["initial_windows"] as? [[String: Any]])?.first else {
                throw SpotError.message("Spot did not create a terminal window")
            }
            runtime.session = session
            _ = try control.request("session.attach", ["session_id": session])
            return try runtime.openWindow(first)
        }, finish: { [weak self] opened in self?.add(opened) })
    }

    func newTab() {
        guard selection != nil, !modifying else { return }
        modifying = true
        update(taking: { runtime in
            try runtime.openWindow(runtime.request("session.new_window", ["layout": Self.shell]))
        }, finish: { [weak self] opened in self?.add(opened) })
    }

    func split(_ direction: SplitDirection) {
        guard let tab, !modifying else { return }
        modifying = true
        let anchor = tab.focus
        update(taking: { runtime in
            let result = try runtime.request("session.new_split", [
                "window_id": tab.id, "anchor_id": anchor,
                "direction": direction.horizontal ? "horizontal" : "vertical",
                "side": direction.before ? "before" : "after", "focus": true, "layout": Self.shell
            ])
            return try runtime.openPane(result)
        }, finish: { [weak self] opened in
            guard let self, let index = self.tabs.firstIndex(where: { $0.id == tab.id }) else {
                opened.stream.shutdown()
                return
            }
            let pane = TerminalPane(opened.id, stream: opened.stream)
            self.tabs[index].tree = self.tabs[index].tree.inserting(pane, at: anchor, direction: direction)
            self.tabs[index].focus = pane.id
        })
    }

    func select(_ id: String) {
        guard selection != id, tabs.contains(where: { $0.id == id }) else { return }
        selection = id
        zoom = false
        send("session.focus_window", ["window_id": id])
    }

    func focus(_ id: String) {
        guard let index = tabs.firstIndex(where: { $0.id == selection }), tabs[index].focus != id else { return }
        tabs[index].focus = id
        send("session.focus_block", ["block_id": id])
    }

    func cycleTab(_ delta: Int) {
        guard let index = tabs.firstIndex(where: { $0.id == selection }) else { return }
        select(tabs[(index + delta + tabs.count) % tabs.count].id)
    }

    func cyclePane(_ delta: Int) {
        guard let tab, let index = tab.tree.panes.firstIndex(where: { $0.id == tab.focus }) else { return }
        let panes = tab.tree.panes
        focus(panes[(index + delta + panes.count) % panes.count].id)
    }

    func focus(_ direction: SplitDirection) {
        guard let tab else { return }
        let positions = tab.tree.positions()
        guard let base = positions[tab.focus] else { return }
        let nearest = tab.tree.panes.compactMap { pane -> (id: String, distance: CGFloat)? in
            guard let rect = positions[pane.id] else { return nil }
            let dx = rect.midX - base.midX, dy = rect.midY - base.midY
            let primary = direction.horizontal ? dx : dy
            let secondary = direction.horizontal ? dy : dx
            guard direction.before ? primary < 0 : primary > 0 else { return nil }
            return (pane.id, abs(primary) + 2 * abs(secondary))
        }.min { $0.distance < $1.distance }
        if let nearest { focus(nearest.id) }
    }

    func moveTab(_ delta: Int) {
        guard let index = tabs.firstIndex(where: { $0.id == selection }), tabs.indices.contains(index + delta) else { return }
        let moved = tabs.remove(at: index)
        let destination = index + delta
        var args = ["window_id": moved.id]
        if tabs.indices.contains(destination) { args["before_window_id"] = tabs[destination].id }
        tabs.insert(moved, at: destination)
        send("session.move_window", args)
    }

    func closePane() {
        guard let tab, let index = tabs.firstIndex(where: { $0.id == tab.id }) else { return }
        guard let tree = tab.tree.removing(tab.focus) else {
            closeTab()
            return
        }
        send("block.close", ["block_id": tab.focus])
        tabs[index].tree = tree
        tabs[index].focus = tree.panes[0].id
    }

    func closeTab() {
        guard let index = tabs.firstIndex(where: { $0.id == selection }) else { return }
        guard tabs.count > 1 else { NSApp.keyWindow?.performClose(nil); return }
        send("session.close_window", ["window_id": tabs[index].id])
        tabs.remove(at: index)
        selection = tabs[min(index, tabs.count - 1)].id
        zoom = false
    }

    func terminal(_ method: String, pane: String, args: [String: Any]) {
        send("com.superlogical.terminal." + method, ["block_id": pane, "args": args])
    }

    private func send(_ method: String, _ args: [String: Any]) {
        worker.async { [weak self, runtime] in
            do { _ = try runtime.request(method, args) }
            catch { DispatchQueue.main.async { self?.failure = error.localizedDescription } }
        }
    }

    private static let shell = ["block": ["flavor": "com.superlogical.terminal.shell"]]

    private func add(_ opened: Runtime.OpenedWindow) {
        let pane = TerminalPane(opened.pane.id, stream: opened.pane.stream)
        tabs.append(.init(id: opened.id, tree: .terminal(pane), focus: pane.id))
        selection = opened.id
        zoom = false
    }

    private func update<T>(taking operation: @escaping (Runtime) throws -> T, finish: @escaping (T) -> Void) {
        worker.async { [weak self, runtime] in
            let result = Result { try operation(runtime) }
            DispatchQueue.main.async {
                self?.modifying = false
                switch result {
                case let .success(value): finish(value)
                case let .failure(error): self?.failure = error.localizedDescription
                }
            }
        }
    }

    private final class Runtime {
        typealias OpenedPane = (id: String, stream: TerminalStream)
        typealias OpenedWindow = (id: String, pane: OpenedPane)
        var server: LocalSpotServer?
        var control: ControlConnection?
        var session = ""

        func request(_ method: String, _ args: [String: Any]) throws -> [String: Any] {
            guard let control else { throw SpotError.message("Spot is not connected") }
            var args = args
            args["session_id"] = session
            return try control.request(method, args)
        }

        func openWindow(_ result: [String: Any]) throws -> OpenedWindow {
            guard let id = result["window_id"] as? String else { throw SpotError.message("Missing window ID") }
            return (id, try openPane(result))
        }

        func openPane(_ result: [String: Any]) throws -> OpenedPane {
            guard let control, let id = (result["block_ids"] as? [String])?.first else {
                throw SpotError.message("Missing terminal block ID")
            }
            return (id, try TerminalStream(control: control, session: session, block: id))
        }

        func close() {
            control?.close()
            control = nil
            server = nil
        }

        deinit { close() }
    }
}
