import AppKit
import CryptoKit
import XCTest

final class AppUpdatesTests: XCTestCase {
    @MainActor
    func testSignedLocalAppcastCheckDownloadAndChannelSwitch() async throws {
        let files = FileManager.default
        let temp = files.temporaryDirectory.appendingPathComponent("spot-app-update-" + UUID().uuidString)
        try files.createDirectory(at: temp, withIntermediateDirectories: false)
        defer { try? files.removeItem(at: temp) }
        let products = Bundle(for: Self.self).bundleURL.deletingLastPathComponent()
        let app = products.appendingPathComponent("Spot.app")
        let key = Curve25519.Signing.PrivateKey()
        let identifier = "com.rvabraham.spot.update-fixture." + UUID().uuidString.lowercased()
        let defaults = try XCTUnwrap(UserDefaults(suiteName: identifier))
        defer { defaults.removePersistentDomain(forName: identifier) }
        let mirror = temp.appendingPathComponent("mirror")
        try files.createDirectory(at: mirror, withIntermediateDirectories: false)
        let source = temp.appendingPathComponent("Fixture.swift")
        let executable = temp.appendingPathComponent("Fixture")
        try Data("import AppKit\nNSApplication.shared.run()\n".utf8).write(to: source)

        func run(_ executable: String, _ arguments: [String]) throws {
            let process = Process()
            process.executableURL = URL(fileURLWithPath: executable)
            process.arguments = arguments
            try process.run()
            process.waitUntilExit()
            XCTAssertEqual(process.terminationStatus, 0)
        }

        func copyApp(_ name: String, build: Int, version: String) throws -> URL {
            let directory = temp.appendingPathComponent(name)
            try files.createDirectory(at: directory, withIntermediateDirectories: false)
            let copy = directory.appendingPathComponent("Spot.app")
            try files.copyItem(at: app, to: copy)
            let infoURL = copy.appendingPathComponent("Contents/Info.plist")
            let data = try Data(contentsOf: infoURL)
            var info = try XCTUnwrap(PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any])
            info["SUPublicEDKey"] = key.publicKey.rawRepresentation.base64EncodedString()
            info["SURequireSignedFeed"] = true
            info["SUVerifyUpdateBeforeExtraction"] = true
            info["SUEnableAutomaticChecks"] = false
            info["CFBundleIdentifier"] = identifier
            info["CFBundleVersion"] = String(build)
            info["CFBundleShortVersionString"] = version
            try PropertyListSerialization.data(fromPropertyList: info, format: .xml, options: 0).write(to: infoURL)
            let executableName = try XCTUnwrap(info["CFBundleExecutable"] as? String)
            let target = copy.appendingPathComponent("Contents/MacOS").appendingPathComponent(executableName)
            try files.removeItem(at: target)
            try files.copyItem(at: executable, to: target)
            try run("/usr/bin/codesign", ["--force", "--sign", "-", copy.path])
            return copy
        }

        try run("/usr/bin/swiftc", [source.path, "-o", executable.path])
        let old = try copyApp("current", build: 1, version: "0.1.0")
        let update = try copyApp("update", build: 2, version: "0.1.1")
        let archive = mirror.appendingPathComponent("Spot.zip")
        try run("/usr/bin/ditto", ["-c", "-k", "--keepParent", update.path, archive.path])
        let archiveBytes = try Data(contentsOf: archive)
        let signature = try key.signature(for: archiveBytes).base64EncodedString()

        let ready = Pipe()
        let server = Process()
        server.executableURL = URL(fileURLWithPath: "/usr/bin/python3")
        server.currentDirectoryURL = mirror
        server.arguments = ["-uc", """
            from http.server import HTTPServer, SimpleHTTPRequestHandler
            server = HTTPServer(("127.0.0.1", 0), SimpleHTTPRequestHandler)
            print(server.server_port)
            server.serve_forever()
            """]
        server.standardOutput = ready
        try server.run()
        defer { if server.isRunning { server.terminate(); server.waitUntilExit() } }
        let port = try XCTUnwrap(Int(String(decoding: ready.fileHandleForReading.availableData, as: UTF8.self)
            .trimmingCharacters(in: .whitespacesAndNewlines)))
        let base = try XCTUnwrap(URL(string: "http://127.0.0.1:\(port)"))
        func publish(_ channel: String, build: Int, tampered: Bool = false) throws {
            let directory = mirror.appendingPathComponent("channel-" + channel)
            try files.createDirectory(at: directory, withIntermediateDirectories: true)
            let tag = channel == "stable" ? "" : "<sparkle:channel>\(channel)</sparkle:channel>"
            let xml = """
                <?xml version="1.0" encoding="utf-8"?>
                <rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
                <channel><title>Spot for Mac</title><item><title>Spot fixture</title>\(tag)
                <enclosure url="\(base)/Spot.zip" length="\(archiveBytes.count)" type="application/zip"
                sparkle:version="\(build)" sparkle:shortVersionString="0.1.1" sparkle:edSignature="\(signature)"/>
                </item></channel></rss>

                """
            let payload = Data(xml.utf8)
            let signed = try key.signature(for: payload).base64EncodedString()
            let comment = "<!-- sparkle-signatures:\nedSignature: \(signed)\nlength: \(payload.count)\n-->\n"
            let content = tampered ? xml.replacingOccurrences(of: "Spot for Mac", with: "Spot for Bad") : xml
            try Data((content + comment).utf8).write(to: directory.appendingPathComponent("appcast.xml"), options: .atomic)
        }
        try publish("stable", build: 1)
        try publish("preview", build: 2)
        try publish("snapshot", build: 2, tampered: true)

        let launch = NSWorkspace.OpenConfiguration()
        launch.activates = false
        launch.createsNewApplicationInstance = true
        let running = try await NSWorkspace.shared.openApplication(at: old, configuration: launch)
        defer { running.forceTerminate() }
        let updates = AppUpdates(bundle: try XCTUnwrap(Bundle(url: old)), baseURL: base, defaults: defaults, isIdle: { false })
        updates.setCheckFrequency(.weekly)
        XCTAssertEqual(updates.checkFrequency, .weekly)
        updates.setCheckFrequency(.manual)
        XCTAssertEqual(updates.checkFrequency, .manual)
        let workspace = Workspace(bundle: try XCTUnwrap(Bundle(url: app)))
        workspace.appUpdates = updates
        func waitForState(_ predicate: (AppUpdates.State) -> Bool) async throws {
            let deadline = Date().addingTimeInterval(10)
            while !predicate(updates.state), Date() < deadline {
                try await Task.sleep(for: .milliseconds(20))
            }
            _ = try XCTUnwrap(predicate(updates.state) ? true : nil, "Unexpected update state: \(updates.state)")
        }
        XCTAssertFalse(workspace.perform("client.update.install"))
        XCTAssertTrue(workspace.perform("client.update.check"))
        XCTAssertEqual(updates.state, .checking)
        try await waitForState { $0 == .current && updates.canCheck }
        XCTAssertTrue(workspace.perform("client.update.set_channel", value: "snapshot"))
        XCTAssertTrue(workspace.perform("client.update.check"))
        try await waitForState { if case .failed = $0 { return updates.canCheck }; return false }
        XCTAssertTrue(workspace.perform("client.update.set_channel", value: "preview"))
        XCTAssertTrue(workspace.perform("client.update.check"))
        try await waitForState { $0 == .available("0.1.1") && updates.canInstall }
        XCTAssertTrue(workspace.perform("client.update.accept_when_idle", chord: "alt+cmd+shift+u"))
        try await waitForState { $0 == .ready("0.1.1") }
        XCTAssertTrue(updates.idleInstallRequested)
        XCTAssertEqual(updates.status["update_downloaded"] as? Bool, true)
        XCTAssertFalse(workspace.perform("client.update.set_automation", value: "unexpected"))
        XCTAssertTrue(workspace.perform("client.update.set_automation", value: "download"))
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        XCTAssertTrue(workspace.perform("client.update.status", pasteboard: pasteboard))
        let report = try XCTUnwrap(pasteboard.string(forType: .string))
        let json = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(report.utf8)) as? [String: Any])
        XCTAssertEqual(json["channel"] as? String, "preview")
        XCTAssertEqual(json["automation"] as? String, "download")
        XCTAssertEqual(json["automatic_checks"] as? Bool, false)
        XCTAssertEqual(json["update_downloaded"] as? Bool, true)
        XCTAssertEqual(json["install_requested"] as? Bool, true)
        XCTAssertEqual(json["phase"] as? String, "ready")
        XCTAssertTrue(workspace.perform("client.update.set_channel", value: "stable"))
        XCTAssertFalse(updates.idleInstallRequested)
    }
}
