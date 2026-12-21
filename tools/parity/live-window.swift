import AppKit
import ApplicationServices

struct WindowSnapshot: Encodable {
    let id: UInt32
    let x: Int
    let y: Int
    let width: Int
    let height: Int
}

func attribute<T>(_ element: AXUIElement, _ name: String) -> T? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(element, name as CFString, &value) == .success else { return nil }
    return value as? T
}

struct AXNode: Encodable {
    var attributes: [String: String] = [:]
    var frame: Frame?
    var actions: [String] = []
    var children: [AXNode] = []

    init(_ element: AXUIElement, depth: Int = 0) {
        frame = Self.frame(of: element)
        for key in ["AXRole", "AXSubrole", "AXIdentifier", "AXTitle", "AXDescription", "AXHelp",
                    "AXEnabled", "AXFocused", "AXSelected"] {
            if let value: NSObject = attribute(element, key) { attributes[key] = value.description }
        }
        var names: CFArray?
        if AXUIElementCopyActionNames(element, &names) == .success {
            actions = names as? [String] ?? []
        }
        if depth < 24 {
            let descendants: [AXUIElement] = attribute(element, kAXChildrenAttribute) ?? []
            children = descendants.map { AXNode($0, depth: depth + 1) }
        }
    }

    private static func frame(of element: AXUIElement) -> Frame? {
        if let position: AXValue = attribute(element, kAXPositionAttribute),
           let size: AXValue = attribute(element, kAXSizeAttribute) {
            var origin = CGPoint.zero
            var dimensions = CGSize.zero
            if AXValueGetValue(position, .cgPoint, &origin),
               AXValueGetValue(size, .cgSize, &dimensions) {
                return Frame(x: origin.x, y: origin.y, width: dimensions.width, height: dimensions.height)
            }
        }
        var rect = CGRect.zero
        if let value: AXValue = attribute(element, "AXFrame"), AXValueGetValue(value, .cgRect, &rect) {
            return Frame(x: rect.origin.x, y: rect.origin.y, width: rect.width, height: rect.height)
        }
        return nil
    }

    private enum CodingKeys: String, CodingKey { case attributes, frame, actions, children }

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(attributes, forKey: .attributes)
        try container.encode(frame, forKey: .frame)
        try container.encode(actions, forKey: .actions)
        try container.encode(children, forKey: .children)
    }

    struct Frame: Encodable {
        let x: CGFloat
        let y: CGFloat
        let width: CGFloat
        let height: CGFloat
    }
}

func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(1)
}

func printJSON<T: Encodable>(_ value: T) throws {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    print(String(decoding: try encoder.encode(value), as: UTF8.self))
}

let args = Array(CommandLine.arguments.dropFirst())
guard args.count >= 2, let app = NSRunningApplication.runningApplications(withBundleIdentifier: args[1]).first else {
    fail("Usage: live-window (bounds|ax|frame|press|isolate|restore) BUNDLE_ID [X Y WIDTH HEIGHT | LABEL]")
}

let element = AXUIElementCreateApplication(app.processIdentifier)
switch args[0] {
case "bounds":
    guard app.isActive else { fail("Activate the app before capture") }
    let size = args.dropFirst(2).compactMap(Int.init)
    guard args.count == 2 || (args.count == 4 && size.count == 2 && size.allSatisfy({ $0 > 0 })) else {
        fail("Expected WIDTH HEIGHT")
    }
    let windows = CGWindowListCopyWindowInfo(.optionOnScreenOnly, kCGNullWindowID) as? [[String: Any]] ?? []
    for window in windows where window[kCGWindowOwnerPID as String] as? pid_t == app.processIdentifier {
        guard window[kCGWindowLayer as String] as? Int == 0,
              window[kCGWindowAlpha as String] as? Double == 1,
              let id = window[kCGWindowNumber as String] as? UInt32,
              let dictionary = window[kCGWindowBounds as String] as? [String: Any],
              let bounds = CGRect(dictionaryRepresentation: dictionary as CFDictionary),
              bounds.width > 200, bounds.height > 100,
              size.isEmpty || (Int(bounds.width) == size[0] && Int(bounds.height) == size[1]) else { continue }
        try printJSON(WindowSnapshot(id: id, x: Int(bounds.minX), y: Int(bounds.minY),
                                     width: Int(bounds.width), height: Int(bounds.height)))
        exit(0)
    }
    fail("No visible app window")
case "ax", "frame", "press", "isolate", "restore":
    guard AXIsProcessTrusted() else { fail("Accessibility permission is required") }
    if args[0] == "restore" {
        let windows: [AXUIElement] = attribute(element, kAXWindowsAttribute) ?? []
        guard let other = windows.first(where: {
            let minimized: Bool? = attribute($0, kAXMinimizedAttribute)
            return minimized == true
        }), AXUIElementSetAttributeValue(other, kAXMinimizedAttribute as CFString, kCFBooleanFalse) == .success,
            AXUIElementPerformAction(other, kAXRaiseAction as CFString) == .success else {
            fail("Cannot restore minimized app window")
        }
        exit(0)
    }
    guard let window: AXUIElement = attribute(element, kAXFocusedWindowAttribute) else {
        fail("No focused app window")
    }
    switch args[0] {
    case "ax":
        try printJSON(AXNode(window))
    case "press":
        guard args.count == 3 else { fail("Expected accessibility label") }
        func press(_ node: AXUIElement, depth: Int = 0) -> Bool {
            let title: String? = attribute(node, kAXTitleAttribute)
            let description: String? = attribute(node, kAXDescriptionAttribute)
            if title == args[2] || description == args[2] {
                if AXUIElementPerformAction(node, kAXPressAction as CFString) == .success { return true }
            }
            guard depth < 24 else { return false }
            let children: [AXUIElement] = attribute(node, kAXChildrenAttribute) ?? []
            return children.contains { press($0, depth: depth + 1) }
        }
        guard press(window) else { fail("No pressable element named \(args[2])") }
    case "isolate":
        let windows: [AXUIElement] = attribute(element, kAXWindowsAttribute) ?? []
        for other in windows where !CFEqual(other, window) {
            let minimized: Bool? = attribute(other, kAXMinimizedAttribute)
            if minimized == false,
               AXUIElementSetAttributeValue(other, kAXMinimizedAttribute as CFString, kCFBooleanTrue) != .success {
                fail("Cannot minimize background app window")
            }
        }
    default:
        let frame = args.dropFirst(2).compactMap(Double.init)
        guard args.count == 6, frame.count == 4, frame[2] > 0, frame[3] > 0 else {
            fail("Expected X Y WIDTH HEIGHT")
        }
        var position = CGPoint(x: frame[0], y: frame[1])
        var size = CGSize(width: frame[2], height: frame[3])
        guard let axPosition = AXValueCreate(.cgPoint, &position), let axSize = AXValueCreate(.cgSize, &size),
              AXUIElementSetAttributeValue(window, kAXSizeAttribute as CFString, axSize) == .success,
              AXUIElementSetAttributeValue(window, kAXPositionAttribute as CFString, axPosition) == .success else {
            fail("Cannot change focused window frame")
        }
    }
default:
    fail("Unknown command: \(args[0])")
}
