import AppKit
import Darwin
import SwiftUI
import XCTest

final class SpotTests: XCTestCase {
    private func appBundle() throws -> Bundle {
        let products = Bundle(for: Self.self).bundleURL.deletingLastPathComponent()
        return try XCTUnwrap(Bundle(url: products.appendingPathComponent("Spot.app")))
    }

    func testBundledCatalogIncludesAllObservedRegistrations() throws {
        let bundle = try appBundle()
        func read<T: Decodable>(_ name: String, as type: T.Type) throws -> T {
            let url = try XCTUnwrap(bundle.url(forResource: name, withExtension: "json"))
            return try JSONDecoder().decode(type, from: Data(contentsOf: url))
        }
        let actions = try read("actions", as: [ClientAction].self)
        let shortcuts = try read("default-shortcuts", as: [DefaultShortcut].self)
        XCTAssertEqual(Set(actions.map(\.id)).count, 233)
        XCTAssertEqual(shortcuts.count, 86)
        XCTAssertEqual(Set(shortcuts.map(\.chord)).count, 84)
        XCTAssertTrue(Set(shortcuts.map(\.action)).isSubset(of: Set(actions.map(\.id))))
    }

    @MainActor
    func testSettingsActionsNavigateToTheirControls() throws {
        let workspace = Workspace()
        var destination = SettingsDestination.general
        workspace.openSettings = { destination = $0 }
        for (action, expected) in [
            ("client.setting.interface.appearance.scheme", SettingsDestination.appearance),
            ("client.setting.terminal.typography.size", .fontSize),
            ("client.settings", .general)
        ] {
            workspace.palette = true
            XCTAssertTrue(workspace.perform(action))
            XCTAssertEqual(destination, expected)
            XCTAssertFalse(workspace.palette)
        }
        for page in SettingsDestination.allCases {
            let content = SpotSettingsView(destination: .constant(page), appearance: .constant(.dark), fontSize: .constant(14))
                .environment(\.colorScheme, .dark)
                .frame(width: 740, height: 570)
            let renderer = ImageRenderer(content: content)
            let image = try XCTUnwrap(renderer.cgImage)
            XCTAssertEqual(image.width, 740)
            XCTAssertEqual(image.height, 570)
            let png = try XCTUnwrap(NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]))
            let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
            attachment.name = "spot-settings-\(page.rawValue.lowercased())"
            attachment.lifetime = .keepAlways
            add(attachment)
        }
    }

    func testPrivateServerRunsShellAndRendersOffscreen() throws {
        let endpoint = "SPOT_SERVER"
        let previous = getenv(endpoint).map { String(cString: $0) }
        setenv(endpoint, "unix:///tmp/spot-must-not-attach", 1)
        defer {
            if let previous { setenv(endpoint, previous, 1) }
            else { unsetenv(endpoint) }
        }
        let server = try LocalSpotServer(bundle: appBundle())
        let control = try server.connect()
        defer { control.close() }
        XCTAssertTrue(control.path.hasPrefix("/tmp/spot."))
        let runtime = URL(fileURLWithPath: control.path).deletingLastPathComponent()
        let home = runtime.appendingPathComponent("home")
        let permissions = try FileManager.default.attributesOfItem(atPath: runtime.path)[.posixPermissions] as? Int
        XCTAssertEqual(permissions, 0o700)
        let result = try control.request("session.create", ["initial_windows": [
            ["layout": ["block": ["flavor": "com.superlogical.terminal.shell"]]]
        ]])
        let session = try XCTUnwrap(result["session_id"] as? String)
        let windows = try XCTUnwrap(result["initial_windows"] as? [[String: Any]])
        let block = try XCTUnwrap((windows.first?["block_ids"] as? [String])?.first)
        _ = try control.request("session.attach", ["session_id": session])
        let stream = try TerminalStream(control: control, session: session, block: block)
        defer { stream.shutdown() }

        let marker = "SPOT_PRIVATE_HOME:\(home.path)"
        _ = try control.request("com.superlogical.terminal.write", [
            "session_id": session,
            "block_id": block,
            "args": ["data": "printf '\\nSPOT_PRIVATE_HOME:%s\\n' \"$HOME\"\r"]
        ])
        let watchdog = DispatchWorkItem { stream.shutdown() }
        DispatchQueue.global().asyncAfter(deadline: .now() + 8, execute: watchdog)
        defer { watchdog.cancel() }
        let surface = TerminalSurface(nonce: stream.nonce, onChange: {})
        var rendered = ""
        while !rendered.contains(marker) {
            try surface.append(stream.receive())
            rendered = ""
            var lastRow = -1
            surface.forEachCell { _, row, text, _, _, _ in
                if lastRow != row { rendered += "\n"; lastRow = row }
                rendered += text
            }
        }
        XCTAssertTrue(rendered.contains(marker))

        let frame = CGRect(x: 0, y: 0, width: 800, height: 240)
        let view = PlatformRenderView(frame: frame)
        view.appearance = NSAppearance(named: .aqua)
        view.surface = surface
        let bitmap = try XCTUnwrap(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(frame.width),
                                                 pixelsHigh: Int(frame.height), bitsPerSample: 8,
                                                 samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                                 colorSpaceName: .deviceRGB,
                                                 bytesPerRow: 0, bitsPerPixel: 0))
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = try XCTUnwrap(NSGraphicsContext(bitmapImageRep: bitmap))
        view.appearance?.performAsCurrentDrawingAppearance { view.draw(frame) }
        NSGraphicsContext.restoreGraphicsState()
        let bytes = try XCTUnwrap(bitmap.bitmapData)
        var darkPixels = 0
        for row in 0..<bitmap.pixelsHigh {
            let start = row * bitmap.bytesPerRow
            for index in stride(from: start, to: start + bitmap.pixelsWide * 4, by: 4) {
                if bytes[index] < 128, bytes[index + 1] < 128, bytes[index + 2] < 128, bytes[index + 3] > 240 {
                    darkPixels += 1
                }
            }
        }
        XCTAssertGreaterThan(darkPixels, 100)
        let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
        let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
        attachment.name = "spot-terminal-offscreen"
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
