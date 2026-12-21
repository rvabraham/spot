import AppKit
import CryptoKit
import Darwin
@preconcurrency import Metal
import Network
import QuartzCore
import SwiftUI
import XCTest

private final class PaletteEffectReport: NSObject, XCTestObservation {
    static let shared = PaletteEffectReport()
    private let lock = NSLock()
    private var effects = Set<String>()

    func testCaseDidFinish(_ testCase: XCTestCase) {
        guard let test = testCase as? SpotTests, test.testRun?.hasSucceeded == true else { return }
        lock.lock()
        effects.formUnion(test.verifiedPaletteEffects)
        lock.unlock()
    }

    func testBundleDidFinish(_ testBundle: Bundle) {
        lock.lock()
        print("SPOT_PALETTE_TESTED_EFFECTS \(effects.count)/120")
        print("SPOT_PALETTE_TESTED_IDS \(effects.sorted().joined(separator: " "))")
        lock.unlock()
    }
}

final class SpotTests: HelperOwningTestCase {
    fileprivate var verifiedPaletteEffects = Set<String>()

    override class func setUp() {
        super.setUp()
        XCTestObservationCenter.shared.addTestObserver(PaletteEffectReport.shared)
    }

    private func creditPaletteEffects(_ ids: String...) {
        verifiedPaletteEffects.formUnion(ids)
    }

    private func appBundle() throws -> Bundle {
        let products = Bundle(for: Self.self).bundleURL.deletingLastPathComponent()
        return try XCTUnwrap(Bundle(url: products.appendingPathComponent("Spot.app")))
    }

    @MainActor
    func testOnboardingFlagAndPaletteAction() {
        XCTAssertFalse(SpotOnboarding.isRequested(in: ["Spot"]))
        XCTAssertTrue(SpotOnboarding.isRequested(in: ["Spot", "--onboarding-first-run"]))
        XCTAssertEqual(SpotOnboarding.Step.welcome.next, .appearance)
        XCTAssertEqual(SpotOnboarding.Step.ready.previous, .remote)
        XCTAssertNil(SpotOnboarding.Step.ready.next)
        let workspace = Workspace()
        XCTAssertFalse(workspace.supports("client.onboarding"))
        var opened = false
        workspace.openOnboarding = { opened = true }
        workspace.palette = true
        XCTAssertTrue(workspace.perform("client.onboarding"))
        XCTAssertTrue(opened)
        XCTAssertFalse(workspace.palette)
        creditPaletteEffects("client.onboarding")
    }

    @MainActor
    func testWorkspaceGlassSwitchesWindowCompositing() {
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 640, height: 420),
                              styleMask: .titled, backing: .buffered, defer: true)
        let backdrop = WorkspaceChromeView()
        window.contentView?.addSubview(backdrop)

        XCTAssertTrue(window.isOpaque)
        XCTAssertTrue(backdrop.isHidden)
        backdrop.style = .glass
        XCTAssertFalse(window.isOpaque)
        XCTAssertEqual(window.backgroundColor, .clear)
        XCTAssertEqual(backdrop.blendingMode, .behindWindow)
        XCTAssertEqual(backdrop.material, .headerView)
        XCTAssertEqual(backdrop.state, .followsWindowActiveState)
        XCTAssertFalse(backdrop.isHidden)
        backdrop.style = .untintedGlass
        XCTAssertFalse(window.isOpaque)
        XCTAssertEqual(backdrop.material, .underWindowBackground)
        XCTAssertFalse(backdrop.isHidden)
        backdrop.style = .classic
        XCTAssertTrue(window.isOpaque)
        XCTAssertTrue(backdrop.isHidden)
        XCTAssertTrue(window.isMovableByWindowBackground)
    }

    func testGlassTintFitsMeasuredHeaderMaterialAndGreyHoldout() throws {
        let cases: [(ColorScheme, [Int], [[Int]])] = [
            (.dark, [22, 56, 89], [[18, 20, 23], [35, 37, 40], [53, 55, 58]]),
            (.light, [204, 230, 255], [[212, 212, 212], [233, 233, 233], [255, 255, 255]])
        ]
        for (scheme, backdrop, target) in cases {
            let tint = WorkspaceGlassTint.chrome(scheme)
            let color = try XCTUnwrap(tint.color.usingColorSpace(.sRGB))
            for (base, rgb) in zip(backdrop, target) {
                for (component, expected) in zip([color.redComponent, color.greenComponent, color.blueComponent], rgb) {
                    XCTAssertEqual(255 * component * tint.opacity + Double(base) * (1 - tint.opacity),
                                   Double(expected), accuracy: 1)
                }
            }
        }
    }

    func testWorkspaceMotionRespectsReduceMotion() {
        for style in WorkspaceAnimationStyle.allCases {
            XCTAssertEqual(style.effective(reduceMotion: false), style)
            XCTAssertEqual(style.effective(reduceMotion: true), .off)
            XCTAssertNil(style.effective(reduceMotion: true).sidebarAnimation)
            XCTAssertNil(style.effective(reduceMotion: true).noticeEntryAnimation)
            XCTAssertEqual(style.effective(reduceMotion: true).settingsWindowAnimation, .none)
        }
        XCTAssertNotNil(WorkspaceAnimationStyle.snappy.sidebarAnimation)
        XCTAssertNotNil(WorkspaceAnimationStyle.natural.sidebarAnimation)
        XCTAssertNil(WorkspaceAnimationStyle.off.sidebarAnimation)
        XCTAssertNotNil(WorkspaceAnimationStyle.snappy.noticeEntryAnimation)
        XCTAssertNotNil(WorkspaceAnimationStyle.natural.noticeEntryAnimation)
        XCTAssertNil(WorkspaceAnimationStyle.off.noticeEntryAnimation)
        XCTAssertEqual(WorkspaceAnimationStyle.snappy.settingsWindowAnimation, .default)
    }

    func testUndoCloseArgumentsUseConfiguredSecondsAndDisableZero() {
        let domain = "SpotTests.undoClose.\(UUID())"
        let defaults = UserDefaults(suiteName: domain)!
        defer { defaults.removePersistentDomain(forName: domain) }
        XCTAssertEqual(WorkspacePreference.undoCloseArguments(defaults)["undo_hold_seconds"] as? Int, 60)
        XCTAssertEqual(WorkspacePreference.undoCloseTimes.first(where: { $0 > 0 }), 2)
        defaults.set(120, forKey: WorkspacePreference.undoCloseSeconds)
        XCTAssertEqual(WorkspacePreference.undoCloseArguments(defaults)["undo_hold_seconds"] as? Int, 120)
        defaults.set(0, forKey: WorkspacePreference.undoCloseSeconds)
        XCTAssertEqual(WorkspacePreference.undoCloseArguments(defaults)["undoable"] as? Bool, false)
    }

    func testHorizontalTrackpadSwipesNavigateTabs() {
        XCTAssertEqual(WorkspaceView.tabSwipeDelta(1, 0), -1)
        XCTAssertEqual(WorkspaceView.tabSwipeDelta(-1, 0), 1)
        XCTAssertEqual(WorkspaceView.tabSwipeDelta(0, 1), 0)
    }

    func testHorizontalTabIconStackRespectsFocusAndIconCount() {
        let panes = ["one", "two", "three", "four", "five", "six"]
        XCTAssertEqual(WorkspaceView.horizontalTabIconIDs(panes, focused: "three", limit: 3), ["three", "one", "two"])
        XCTAssertEqual(WorkspaceView.horizontalTabIconIDs(panes, focused: "missing", limit: 1), ["one"])
        XCTAssertEqual(WorkspaceView.horizontalTabIconIDs(panes, focused: "two", limit: 99), ["two", "one", "three", "four", "five"])
        XCTAssertTrue(WorkspaceView.horizontalTabIconIDs(panes, focused: "two", limit: 0).isEmpty)
    }

    func testHorizontalTabShortcutHintsRequireCommandAndAnActiveNumberBinding() throws {
        let suite = UUID().uuidString
        let preferences = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        func hint(_ index: Int, _ flags: NSEvent.ModifierFlags) -> String? {
            WorkspaceView.tabShortcutHint(at: index, modifiers: flags, defaults: preferences)
        }
        XCTAssertNil(hint(0, []))
        XCTAssertEqual(hint(0, .command), "⌘1")
        XCTAssertEqual(hint(1, [.command, .capsLock]), "⌘2")
        XCTAssertNil(hint(0, [.command, .shift]))
        XCTAssertNil(hint(9, .command))
        preferences.set(false, forKey: WorkspacePreference.keySequenceHints)
        XCTAssertNil(hint(1, .command))
        preferences.removeObject(forKey: WorkspacePreference.keySequenceHints)
        let binding = try XCTUnwrap(ShortcutPreferences.bindings(for: "cmd+1", defaults: preferences).first)
        XCTAssertTrue(ShortcutPreferences.record("", for: binding, defaults: preferences))
        XCTAssertNil(hint(0, .command))
    }

    func testPaneHeaderBehaviorReflectsExistingWorkspacePreferences() {
        XCTAssertEqual(PaneHeaderBehavior(visible: true, preference: ""), .always)
        XCTAssertEqual(PaneHeaderBehavior(visible: false, preference: "onHover"), .onHover)
        XCTAssertEqual(PaneHeaderBehavior(visible: false, preference: "hidden"), .hidden)
        XCTAssertEqual(PaneHeaderBehavior(visible: false, preference: ""), .hidden)
    }

    @MainActor
    func testPaneStylePickerUsesNativeSegmentWidths() throws {
        var selection = ""
        let binding = Binding(get: { selection }, set: { selection = $0 })
        let host = NSHostingView(rootView: SettingsSegmentedPicker(title: "Pane style", comfortableValue: "",
                                                                    selection: binding).controlSize(.large).fixedSize())
        host.frame = NSRect(x: 0, y: 0, width: 240, height: 40)
        host.layoutSubtreeIfNeeded()
        func findControl(_ view: NSView) -> NSSegmentedControl? {
            (view as? NSSegmentedControl) ?? view.subviews.lazy.compactMap(findControl).first
        }
        let control = try XCTUnwrap(findControl(host))
        XCTAssertEqual(control.width(forSegment: 0), 116)
        XCTAssertEqual(control.width(forSegment: 1), 95)
        XCTAssertEqual(control.controlSize, .large)
        XCTAssertEqual(control.frame.height, 28)
        XCTAssertEqual(control.selectedSegment, 0)
        control.selectedSegment = 1
        XCTAssertTrue(control.sendAction(control.action, to: control.target))
        XCTAssertEqual(selection, "compact")
        control.selectedSegment = 0
        XCTAssertTrue(control.sendAction(control.action, to: control.target))
        XCTAssertEqual(selection, "")
    }

    @MainActor
    func testSettingsWindowTitleFollowsDestination() {
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 740, height: 520),
                              styleMask: .titled, backing: .buffered, defer: true)
        let titleView = SettingsWindowTitleView()
        titleView.destination = .shortcuts
        window.contentView?.addSubview(titleView)
        XCTAssertEqual(window.title, "Settings - Shortcuts")
        titleView.destination = .fontSize
        XCTAssertEqual(window.title, "Settings - Terminal")
    }

    @MainActor
    func testSettingsTrafficLightsUseWindowInsetAndSpacing() throws {
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 740, height: 520),
                              styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                              backing: .buffered, defer: false)
        let content = try XCTUnwrap(window.contentView)
        content.addSubview(SettingsWindowTitleView())
        let close = try XCTUnwrap(window.standardWindowButton(.closeButton))
        close.setFrameOrigin(.zero)
        NotificationCenter.default.post(name: NSWindow.didUpdateNotification, object: window)
        for (index, type) in [NSWindow.ButtonType.closeButton, .miniaturizeButton, .zoomButton].enumerated() {
            let button = try XCTUnwrap(window.standardWindowButton(type))
            let frame = button.convert(button.bounds, to: nil)
            XCTAssertEqual(frame.minX, 19 + 23 * CGFloat(index), accuracy: 0.01)
            XCTAssertEqual(window.frame.height - frame.maxY, 19, accuracy: 0.01)
        }
    }

    func testLocalServerStatusReadsISOUTCTimestampAndOptionalVersion() throws {
        for timestamp in ["2026-10-17T09:00:00Z", "2026-10-17T09:00:00.000000000Z"] {
            let status = LocalServerStatus(pid: 123, apiRevision: 57, version: "1.0.1", startedAt: timestamp)
            let start = try XCTUnwrap(status.startedAt)
            XCTAssertEqual(start.timeIntervalSince1970, 1792227600)
            XCTAssertEqual(status.version, "1.0.1")
            XCTAssertNotNil(status.uptime(at: start.addingTimeInterval(3900)))
        }
        let status = LocalServerStatus(pid: 123, apiRevision: 57, version: "fixture", startedAt: "invalid")
        XCTAssertNil(status.version)
        XCTAssertNil(status.uptime(at: Date()))
    }

    @MainActor
    func testServerChannelPaletteOpensPickerWithAllChannels() {
        let action = "client.setting.server.channel"
        let workspace = Workspace()
        XCTAssertFalse(workspace.supports(action))
        var opened = false
        workspace.openServerChannel = { opened = true }
        XCTAssertTrue(ActionCatalog.actions.contains { $0.id == action && $0.title == "Server Channel" })
        XCTAssertTrue(ActionCatalog.actions.contains { $0.id == action && $0.matches(["Stable"]) })
        XCTAssertTrue(workspace.perform(action))
        XCTAssertTrue(opened)
        XCTAssertEqual(ServerChannelSelection.options, [.bundled, .download(.snapshot), .download(.preview), .download(.stable)])
        XCTAssertEqual(ServerChannelSelection.options.map(\.title), ["Bundled", "Snapshot", "Preview", "Stable"])
        XCTAssertEqual(LocalServerStatus(pid: 1, apiRevision: ControlConnection.apiRevision,
                                         version: "1.0.1", startedAt: nil).compatibilityLabel,
                       "Fully compatible with the current app version")
        XCTAssertTrue(PaletteInput.actions["client.setting.terminal.typography.size"]?.prompt.contains("8–64 pt") == true)
    }

    @MainActor
    func testPairingUsesLocalServerAndRoutesPaletteAction() throws {
        let root = URL(fileURLWithPath: "/tmp/spot-pair-" + UUID().uuidString.prefix(8))
        defer { try? FileManager.default.removeItem(at: root) }
        let workspace = Workspace(bundle: try appBundle(), serverRoot: root)
        defer { workspace.shutdown() }
        var opened = false
        workspace.openPairing = { opened = true }
        XCTAssertTrue(workspace.perform("client.pair_device"))
        XCTAssertTrue(opened)
        workspace.start()
        let status = expectation(description: "Local pairing status")
        workspace.requestPairing(.status) { result in
            XCTAssertEqual(try? result.get().pairing?.state, "off")
            XCTAssertEqual(try? result.get().tailscale?.state, "disabled")
            status.fulfill()
        }
        let closed = expectation(description: "Local pairing invitation closed")
        workspace.requestPairing(.close) { result in
            XCTAssertEqual(try? result.get().pairing?.state, "off")
            closed.fulfill()
        }
        wait(for: [status, closed], timeout: 10)
        XCTAssertEqual(DevicePairingCommand.confirm("peer").payload, ["device_id": "peer"])
        XCTAssertNotNil(DevicePairingSheet.makeQR("rex://pair?a=test"))
    }

    @MainActor
    func testPairedHostURLsAndPersistence() throws {
        let suite = "SpotTests.pairing.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        let endpoint = try XCTUnwrap(URL(string: "pair://0123456789abcdef0123456789abcdef"))
        XCTAssertEqual(RemoteHosts.pairedEndpoint(endpoint), endpoint)
        for suffix in ["/", "?a=x", "#fragment", ":99"] {
            XCTAssertNil(RemoteHosts.pairedEndpoint(try XCTUnwrap(URL(string: endpoint.absoluteString + suffix))))
        }
        let invitation = try XCTUnwrap(URL(string: "spot://pair?a=a%2Bb&t=token&n=Lab%20Mac"))
        XCTAssertEqual(PairingInvitation.link(from: invitation), "rex://pair?a=a%2Bb&t=token&n=Lab%20Mac")
        XCTAssertNil(PairingInvitation.link(from: endpoint))
        var draft = RemoteHosts.Draft()
        draft.address = "  rex://pair?a=a%2Bb&t=token&n=Lab%20Mac\n"
        XCTAssertFalse(hosts.nativePairingJoinEnabled)
        XCTAssertNil(hosts.pairingInvitation(for: draft))
        XCTAssertEqual(hosts.addressRejection(for: draft),
            "“rex://pair?a=a%2Bb&t=token&n=Lab%20Mac” is not an HTTP, HTTPS, or ssh:// address or an absolute socket path")
        XCTAssertThrowsError(try hosts.save(draft))
        XCTAssertTrue(hosts.hosts.isEmpty)
        defaults.set(true, forKey: RemoteHosts.nativePairingJoinKey)
        XCTAssertEqual(hosts.pairingInvitation(for: draft), "rex://pair?a=a%2Bb&t=token&n=Lab%20Mac")
        draft.address = endpoint.absoluteString
        XCTAssertNil(hosts.pairingInvitation(for: draft))
        XCTAssertNil(hosts.pairedConnectionCandidate(for: draft))
        draft.address = "ssh://user@host"
        XCTAssertNil(hosts.pairingInvitation(for: draft))
        let first = try hosts.savePaired(endpoint, name: "Lab")
        let again = try hosts.savePaired(endpoint, name: "Lab Mac")
        XCTAssertTrue(again.isPaired)
        XCTAssertEqual(again.id, first.id)
        XCTAssertEqual(RemoteHosts(defaults: defaults).hosts, [again])
        draft.name = "  Office  "
        draft.icon = .macBook
        let joined = try hosts.savePaired(endpoint, label: "Peer Label", for: draft)
        XCTAssertEqual(joined.id, first.id)
        XCTAssertEqual(joined.name, "Office")
        XCTAssertEqual(joined.displayIcon, draft.icon)
        XCTAssertEqual(RemoteHosts(defaults: defaults).hosts, [joined])
    }

    @MainActor
    func testShippedPairedEndpointOffersConnectionButDoesNotSaveOrDial() throws {
        let suite = "SpotTests.pairing.disabled.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        var draft = RemoteHosts.Draft()
        draft.address = "pair://0123456789abcdef0123456789abcdef"
        let candidate = try XCTUnwrap(hosts.pairedConnectionCandidate(for: draft))
        XCTAssertEqual(candidate.title, "Paired Server")
        XCTAssertNil(hosts.addressRejection(for: draft))
        XCTAssertThrowsError(try hosts.save(draft))

        let workspace = Workspace(bundle: try appBundle(), remoteHosts: hosts)
        defer { workspace.shutdown() }
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.currentSession == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.current.run(until: Date().addingTimeInterval(0.025))
        }
        let session = try XCTUnwrap(workspace.currentSession)
        workspace.connectHost(candidate)
        XCTAssertEqual(workspace.terminalNotice?.title, "Couldn’t connect to Paired Server")
        XCTAssertEqual(workspace.terminalNotice?.actionTitle, "Try Again")
        XCTAssertTrue(workspace.terminalNotice?.isError == true)
        let notice = workspace.terminalNotice?.id
        workspace.terminalNotice?.open()
        XCTAssertNotEqual(workspace.terminalNotice?.id, notice)
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertNil(workspace.connectingHost)
        XCTAssertNil(workspace.currentRemoteHost)
        XCTAssertTrue(hosts.hosts.isEmpty)
    }

    func testRevealedToolbarControlSizes() {
        XCTAssertEqual(WorkspaceView.hoverControlSize(), CGSize(width: 36, height: 32))
        XCTAssertEqual(WorkspaceView.hoverControlSize(compact: true), CGSize(width: 36, height: 30))
    }

    @MainActor
    func testLiveTerminalSchedulesMetalFramesOnAttachAndResize() throws {
        _ = NSApplication.shared
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 320, height: 160),
                              styleMask: .borderless, backing: .buffered, defer: false)
        defer { window.orderOut(nil) }
        let view = PlatformRenderView(frame: window.contentView!.bounds)
        window.contentView?.addSubview(view)
        let layer = try XCTUnwrap(view.layer as? CAMetalLayer)
        _ = try XCTUnwrap(layer.device)
        layer.drawableSize = .zero
        window.orderFront(nil)

        func checkFrameSize() {
            let scale = window.backingScaleFactor
            let expected = CGSize(width: ceil(view.bounds.width * scale),
                                  height: ceil(view.bounds.height * scale))
            let deadline = Date().addingTimeInterval(2)
            while layer.drawableSize != expected, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertEqual(layer.drawableSize, expected)
        }

        checkFrameSize()
        view.setFrameSize(CGSize(width: 240, height: 120))
        checkFrameSize()
    }

    @MainActor
    func testTerminalSendsControlReturnSeparatelyFromPlainReturn() throws {
        let view = PlatformRenderView()
        var input = ""
        view.input = { input += $0 }
        for keyCode: UInt16 in [36, 76] {
            input = ""
            for flags: NSEvent.ModifierFlags in [.control, []] {
                let event = try XCTUnwrap(NSEvent.keyEvent(
                    with: .keyDown, location: .zero, modifierFlags: flags,
                    timestamp: 0, windowNumber: 0, context: nil, characters: "\r",
                    charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: keyCode
                ))
                view.keyDown(with: event)
            }
            XCTAssertEqual(Array(input.utf8), [27, 91, 50, 55, 59, 53, 59, 49, 51, 126, 13])
        }
    }

    @MainActor
    func testNativePasteReadsFileURLAndPNGWithoutPlainText() throws {
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        let view = PlatformRenderView()
        var input = [String]()
        view.input = { input.append($0) }
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        let file = directory.appendingPathComponent("Spot's file.txt")
        let marker = "FILE_READ_\(UUID().uuidString.prefix(8))"
        try Data((marker + "\n").utf8).write(to: file)
        XCTAssertTrue(pasteboard.setString(file.absoluteString, forType: .fileURL))
        view.paste(from: pasteboard)
        XCTAssertEqual(input, ["'\(directory.path)/Spot'\\''s file.txt'"])
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        workspace.start()
        let setupDeadline = Date().addingTimeInterval(8)
        while workspace.activePane?.surface?.gridSize == nil, workspace.failure == nil, Date() < setupDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let pane = try XCTUnwrap(workspace.activePane)
        let surface = try XCTUnwrap(pane.surface)
        workspace.terminal("write", pane: pane.id, args: ["data": "cat -- \(try XCTUnwrap(input.first))\r"])
        func visibleText() -> String {
            var contents = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in contents += cell }
            return contents
        }
        let readDeadline = Date().addingTimeInterval(8)
        while !visibleText().contains(marker), workspace.failure == nil, Date() < readDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertTrue(visibleText().contains(marker))
        let secondFile = directory.appendingPathComponent("second local.txt")
        let secondMarker = "INSERT_READ_\(UUID().uuidString.prefix(8))"
        try Data((secondMarker + "\n").utf8).write(to: secondFile)
        workspace.terminal("write", pane: pane.id, args: ["data": "cat -- "])
        workspace.insertFiles([file, secondFile], pane: pane.id)
        workspace.terminal("write", pane: pane.id, args: ["data": "\r"])
        let insertDeadline = Date().addingTimeInterval(8)
        while !visibleText().contains(secondMarker), workspace.failure == nil, Date() < insertDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertTrue(visibleText().contains(secondMarker))
        pasteboard.clearContents()
        let png = try XCTUnwrap(Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLttAAAAABJRU5ErkJggg=="))
        XCTAssertTrue(pasteboard.setData(png, forType: .png))
        view.paste(from: pasteboard)
        let quoted = try XCTUnwrap(input.last)
        XCTAssertTrue(quoted.hasPrefix("'") && quoted.hasSuffix("'"))
        let image = URL(fileURLWithPath: String(quoted.dropFirst().dropLast()))
        let temporary = image.deletingLastPathComponent()
        guard temporary.lastPathComponent.hasPrefix("spot-paste.") else {
            return XCTFail("Expected the PNG in a private paste directory")
        }
        defer { try? FileManager.default.removeItem(at: temporary) }
        XCTAssertEqual(try Data(contentsOf: image), png)
        XCTAssertEqual(try FileManager.default.attributesOfItem(atPath: temporary.path)[.posixPermissions] as? Int, 0o700)
        view.acceptsLocalPasteFiles = false
        view.paste(from: pasteboard)
        XCTAssertEqual(input.count, 2)
    }

    @MainActor
    func testNativePasteBracketsMultilineAndWheelShowsScrollThumb() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.activePane?.surface?.gridSize == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let surface = try XCTUnwrap(workspace.activePane?.surface)
        try surface.append(Data((String(repeating: "history\r\n", count: 120) + "\u{1b}[?2004h").utf8))
        let view = PlatformRenderView(frame: CGRect(x: 0, y: 0, width: 640, height: 400))
        view.surface = surface
        var input = [String]()
        view.input = { input.append($0) }
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        XCTAssertTrue(pasteboard.setString("one\ntwo", forType: .string))
        view.paste(from: pasteboard)
        XCTAssertEqual(input, ["\u{1b}[200~one\ntwo\u{1b}[201~"])
        try surface.append(Data("\u{1b}[?2004l".utf8))
        let window = NSWindow(contentRect: view.frame, styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = view
        defer { window.close() }
        window.orderFront(nil)
        view.paste(from: pasteboard)
        XCTAssertEqual(input.count, 1)
        window.endSheet(try XCTUnwrap(window.attachedSheet), returnCode: .alertFirstButtonReturn)
        XCTAssertEqual(input.count, 1)
        view.paste(from: pasteboard)
        window.endSheet(try XCTUnwrap(window.attachedSheet), returnCode: .alertSecondButtonReturn)
        XCTAssertEqual(input.last, "one\rtwo")
        let bottom = try XCTUnwrap(surface.scrollbar).offset
        let event = try XCTUnwrap(CGEvent(scrollWheelEvent2Source: nil, units: .line, wheelCount: 1,
                                          wheel1: 15, wheel2: 0, wheel3: 0).flatMap(NSEvent.init(cgEvent:)))
        view.scrollWheel(with: event)
        let thumb = try XCTUnwrap(view.subviews.first)
        XCTAssertFalse(thumb.isHidden)
        let before = thumb.frame.minY
        XCTAssertLessThan(try XCTUnwrap(surface.scrollbar).offset, bottom)
        view.scrollWheel(with: event)
        XCTAssertLessThan(thumb.frame.minY, before)
    }

    @MainActor
    func testNativeWindowSendsControlReturnAndNewlineToPTY() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 650, height: 430),
                              styleMask: .titled, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let host = NSHostingView(rootView: WorkspaceView(workspace: workspace))
        window.contentView = host
        window.makeKeyAndOrderFront(nil)
        defer { window.close() }
        func terminalView(in view: NSView) -> PlatformRenderView? {
            (view as? PlatformRenderView) ?? view.subviews.lazy.compactMap { terminalView(in: $0) }.first
        }
        func waitFor(_ predicate: () -> Bool, file: StaticString = #filePath, line: UInt = #line) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure, file: file, line: line)
            XCTAssertTrue(predicate(), file: file, line: line)
        }
        waitFor { workspace.activePane != nil && terminalView(in: host) != nil }
        let pane = try XCTUnwrap(workspace.activePane)
        let surface = try XCTUnwrap(pane.surface)
        let view = try XCTUnwrap(terminalView(in: host))
        XCTAssertTrue(window.makeFirstResponder(view))
        func visibleText() -> String {
            var result = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in result += cell }
            return result
        }
        workspace.terminal("write", pane: pane.id, args: [
            "data": "saved=$(stty -g); stty -icanon -echo icrnl min 1 time 0; printf 'PTY_%s\\n' READY; dd bs=1 count=11 2>/dev/null | od -An -tx1; stty \"$saved\"\r"
        ])
        waitFor { visibleText().contains("PTY_READY") }
        for flags: NSEvent.ModifierFlags in [.control, []] {
            let event = try XCTUnwrap(NSEvent.keyEvent(
                with: .keyDown, location: .zero, modifierFlags: flags,
                timestamp: 0, windowNumber: window.windowNumber, context: nil,
                characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36
            ))
            view.keyDown(with: event)
        }
        let expected = "1b 5b 32 37 3b 35 3b 31 33 7e 0a"
        func readback() -> String {
            visibleText().split(whereSeparator: \.isWhitespace).joined(separator: " ")
        }
        waitFor { readback().contains(expected) }
        XCTAssertTrue(readback().contains(expected), readback())
    }

    @MainActor
    func testInactiveTerminalDrawableLetsBackdropShowThrough() throws {
        _ = NSApplication.shared
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 320, height: 160),
                              styleMask: .borderless, backing: .buffered, defer: false)
        defer { window.orderOut(nil) }
        let view = PlatformRenderView(frame: window.contentView!.bounds)
        view.showsBackdrop = true
        window.contentView?.addSubview(view)
        let layer = try XCTUnwrap(view.layer as? CAMetalLayer)
        layer.framebufferOnly = false
        XCTAssertFalse(layer.isOpaque)
        let rendered = expectation(description: "The unset terminal background uses transparent pixels")
        view.observeDrawable = { drawable, command in
            view.observeDrawable = nil
            let texture = drawable.texture
            guard let buffer = texture.device.makeBuffer(length: 256, options: .storageModeShared),
                  let blit = command.makeBlitCommandEncoder() else {
                XCTFail("Could not read terminal drawable")
                rendered.fulfill()
                return
            }
            blit.copy(from: texture, sourceSlice: 0, sourceLevel: 0, sourceOrigin: .init(x: 0, y: 0, z: 0),
                      sourceSize: .init(width: 1, height: 1, depth: 1), to: buffer,
                      destinationOffset: 0, destinationBytesPerRow: 256, destinationBytesPerImage: 256)
            blit.endEncoding()
            command.addCompletedHandler { command in
                XCTAssertNil(command.error)
                XCTAssertEqual(buffer.contents().load(as: UInt32.self), 0)
                rendered.fulfill()
            }
        }
        defer { view.observeDrawable = nil }
        window.orderFront(nil)
        view.requestRender()
        wait(for: [rendered], timeout: 5)
    }

    func testTerminalClipboardReadPreferenceOnlyReadsAfterConsentFromFocusedPane() throws {
        let suite = "SpotTests.clipboard.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        XCTAssertTrue(pasteboard.setString("fixture text", forType: .string))
        var focused = true
        var prompts = 0
        var reads = 0
        func text(allow: Bool, losesFocus: Bool = false) -> String? {
            TerminalPermission(defaults: defaults, key: TerminalPermission.clipboardReadKey).clipboardText(isFocused: { focused }, confirm: {
                prompts += 1
                if losesFocus { focused = false }
                return allow
            }, pasteboard: {
                reads += 1
                return pasteboard.string(forType: .string)
            })
        }
        XCTAssertEqual(TerminalPermission(defaults: defaults, key: TerminalPermission.clipboardReadKey), .ask)
        XCTAssertNil(text(allow: false))
        XCTAssertNil(text(allow: true, losesFocus: true))
        XCTAssertNil(text(allow: true))
        XCTAssertEqual(prompts, 2)
        XCTAssertEqual(reads, 0)
        focused = true
        XCTAssertEqual(text(allow: true), "fixture text")
        defaults.set("Allow", forKey: TerminalPermission.clipboardReadKey)
        XCTAssertEqual(text(allow: false), "fixture text")
        defaults.set("Deny", forKey: TerminalPermission.clipboardReadKey)
        XCTAssertNil(text(allow: true))
        XCTAssertEqual(prompts, 3)
        XCTAssertEqual(reads, 2)
    }

    func testTerminalAppLinksUseTheirOwnPermission() throws {
        let suite = "SpotTests.links.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set("Allow", forKey: TerminalPermission.clipboardReadKey)
        let key = TerminalPermission.openLinksKey
        XCTAssertFalse(TerminalPermission(defaults: defaults, key: key).permitsLink(scheme: "ssh") { false })
        XCTAssertTrue(TerminalPermission(defaults: defaults, key: key).permitsLink(scheme: "ssh") { true })
        defaults.set("Deny", forKey: key)
        let denied = TerminalPermission(defaults: defaults, key: key)
        XCTAssertFalse(denied.permitsLink(scheme: "ssh") { XCTFail("Denied links should not prompt"); return true })
        for scheme in ["http", "https", "mailto", "file"] {
            XCTAssertTrue(denied.permitsLink(scheme: scheme) { XCTFail("Direct links should not prompt"); return false })
        }
    }

    func testOSC52ClipboardReadRepliesThroughGhostty() throws {
        let server = try LocalSpotServer(bundle: appBundle())
        defer { server.stop() }
        let control = try server.connect()
        defer { control.close() }
        let result = try control.request("session.create", ["initial_windows": [
            ["layout": ["block": ["flavor": "com.superlogical.terminal.shell"]]]
        ]])
        let session = try XCTUnwrap(result["session_id"] as? String)
        let windows = try XCTUnwrap(result["initial_windows"] as? [[String: Any]])
        let block = try XCTUnwrap((windows.first?["block_ids"] as? [String])?.first)
        _ = try control.request("session.attach", ["session_id": session])
        let stream = try TerminalStream(control: control, session: session, block: block)
        defer { stream.shutdown() }
        let watchdog = DispatchWorkItem { stream.shutdown() }
        DispatchQueue.global().asyncAfter(deadline: .now() + 8, execute: watchdog)
        defer { watchdog.cancel() }
        let surface = TerminalSurface(nonce: stream.nonce) {}
        while surface.gridSize == nil { try surface.append(stream.receive()) }
        var responses = [String]()
        surface.sendClipboardReply = { responses.append($0) }
        surface.readClipboard = { [weak surface] in
            try? surface?.append(Data("REENTRANT_OUTPUT".utf8))
            return "test ∑"
        }
        let query = Data("\u{1b}]52;c;?\u{7}".utf8)
        try surface.append(query)
        surface.readClipboard = { nil }
        try surface.append(query)
        let payload = Data("test ∑".utf8).base64EncodedString()
        XCTAssertEqual(responses, ["\u{1b}]52;c;\(payload)\u{7}", "\u{1b}]52;c;\u{7}"])
        var visible = ""
        surface.forEachCell { _, _, text, _, _, _, _ in visible += text }
        XCTAssertTrue(visible.contains("REENTRANT_OUTPUT"))
    }

    @MainActor
    func testProgramBackgroundColorsTerminalGridAndPaddingUntilReset() throws {
        _ = NSApplication.shared
        let server = try LocalSpotServer(bundle: appBundle())
        defer { server.stop() }
        let control = try server.connect()
        defer { control.close() }
        let result = try control.request("session.create", ["initial_windows": [
            ["layout": ["block": ["flavor": "com.superlogical.terminal.shell"]]]
        ]])
        let session = try XCTUnwrap(result["session_id"] as? String)
        let windows = try XCTUnwrap(result["initial_windows"] as? [[String: Any]])
        let block = try XCTUnwrap((windows.first?["block_ids"] as? [String])?.first)
        _ = try control.request("session.attach", ["session_id": session])
        let stream = try TerminalStream(control: control, session: session, block: block)
        defer { stream.shutdown() }
        let surface = TerminalSurface(nonce: stream.nonce) {}
        _ = try control.request("com.superlogical.terminal.write", [
            "session_id": session, "block_id": block,
            "args": ["data": "printf 'OSC_%s\\n' READY\r"]
        ])
        let watchdog = DispatchWorkItem { stream.shutdown() }
        DispatchQueue.global().asyncAfter(deadline: .now() + 8, execute: watchdog)
        defer { watchdog.cancel() }
        var visible = ""
        while !visible.contains("OSC_READY") {
            try surface.append(stream.receive())
            visible = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in visible += cell }
        }
        watchdog.cancel()
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 320, height: 160),
                              styleMask: .borderless, backing: .buffered, defer: false)
        defer { window.orderOut(nil) }
        let view = PlatformRenderView(frame: window.contentView!.bounds)
        view.surface = surface
        view.showsBackdrop = true
        window.contentView?.addSubview(view)
        let layer = try XCTUnwrap(view.layer as? CAMetalLayer)
        layer.framebufferOnly = false
        defer { view.observeDrawable = nil }
        window.orderFront(nil)

        func check(_ sequence: String, padding expectedPadding: [UInt8], grid expectedGrid: [UInt8]) throws {
            try surface.append(Data(sequence.utf8))
            let rendered = expectation(description: "Read padding and grid from the terminal drawable")
            let inset = Int((view.padding.width + 1) * window.backingScaleFactor)
            view.observeDrawable = { drawable, command in
                view.observeDrawable = nil
                let texture = drawable.texture
                let points = [MTLOrigin(x: 1, y: 1, z: 0), MTLOrigin(x: inset, y: inset, z: 0)]
                let expected = [expectedPadding, expectedGrid]
                guard let buffer = texture.device.makeBuffer(length: 256 * points.count, options: .storageModeShared),
                      let blit = command.makeBlitCommandEncoder() else {
                    XCTFail("Could not read terminal drawable")
                    rendered.fulfill()
                    return
                }
                for (index, point) in points.enumerated() {
                    blit.copy(from: texture, sourceSlice: 0, sourceLevel: 0, sourceOrigin: point,
                              sourceSize: .init(width: 1, height: 1, depth: 1), to: buffer,
                              destinationOffset: 256 * index, destinationBytesPerRow: 256, destinationBytesPerImage: 256)
                }
                blit.endEncoding()
                command.addCompletedHandler { command in
                    XCTAssertNil(command.error)
                    for index in points.indices {
                        let bytes = buffer.contents().advanced(by: 256 * index).assumingMemoryBound(to: UInt8.self)
                        XCTAssertEqual(Array(UnsafeBufferPointer(start: bytes, count: 4)), expected[index])
                    }
                    rendered.fulfill()
                }
            }
            view.requestRender()
            wait(for: [rendered], timeout: 5)
        }
        let navy: [UInt8] = [0x4a, 0x28, 0x10, 255]
        let transparent: [UInt8] = [0, 0, 0, 0]
        try check("\u{1b}[?25l\u{1b}[2J\u{1b}[H\u{1b}]11;#10284a\u{7}", padding: navy, grid: navy)
        try check("\u{1b}]111\u{7}", padding: transparent, grid: transparent)
        try check("\u{1b}[48;2;16;40;74m \u{1b}[0m", padding: transparent, grid: navy)
        view.extendCellBackgroundsIntoPadding = true
        try check("", padding: navy, grid: navy)
    }

    @MainActor
    func testDarkGlassPaneBackgroundFollowsFocus() throws {
        let base = SettingsTheme.merinoDarkBackground
        let view = PlatformRenderView()
        for (focused, expected) in [(true, [17, 21, 27]), (false, [26, 30, 35])] {
            view.darkGlassTint = PlatformRenderView.glassTint(scheme: .dark, style: .glass, focused: focused)
            let color = try XCTUnwrap(view.renderBackground(theme: base).usingColorSpace(.sRGB))
            let components = [color.redComponent, color.greenComponent, color.blueComponent]
            XCTAssertEqual(components.map { Int(($0 * 255).rounded()) }, expected)
        }
        XCTAssertEqual(PlatformRenderView.glassTint(scheme: .dark, style: .classic, focused: false), 0)
        XCTAssertEqual(PlatformRenderView.glassTint(scheme: .light, style: .glass, focused: false), 0)
    }

    @MainActor
    func testAboutWindowPositionsRelativeToWorkspace() {
        let workspace = CGRect(x: 160, y: 100, width: 1120, height: 760)
        let screen = CGRect(x: 0, y: 0, width: 1600, height: 1000)
        XCTAssertEqual(AboutWindowAnchor.topLeft(in: workspace, on: screen, windowWidth: 280), CGPoint(x: 660, y: 780))
    }

    func testLocalServerStopWaitsForGracefulHelperExit() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: root) }
        let script = root.appendingPathComponent("helper")
        try """
            #!/bin/sh
            trap ': > "$SPOT_RUNTIME_DIR/stopped"; exit' TERM
            : > "$SPOT_RUNTIME_DIR/ready"
            for i in 1 2 3 4 5; do /bin/sleep 1; done
            """
            .write(to: script, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: script.path)
        let run = root.appendingPathComponent("run")
        let server = try LocalSpotServer(executable: script, runtimeDirectory: run)
        defer { server.stop() }
        let ready = run.appendingPathComponent("ready").path
        let deadline = ProcessInfo.processInfo.systemUptime + 3
        while !FileManager.default.fileExists(atPath: ready), ProcessInfo.processInfo.systemUptime < deadline {
            Thread.sleep(forTimeInterval: 0.01)
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: ready))
        XCTAssertTrue(try TestHelperProcesses.running().contains(pid_t(server.pid)))
        server.stop()
        server.stop()
        XCTAssertFalse(try TestHelperProcesses.running().contains(pid_t(server.pid)))
        XCTAssertTrue(FileManager.default.fileExists(atPath: run.appendingPathComponent("stopped").path))
        XCTAssertEqual(Darwin.kill(pid_t(server.pid), 0), -1)
        XCTAssertEqual(errno, ESRCH)
    }

    func testOnlyDarkClassicPaletteUsesAnOpaqueFill() {
        XCTAssertNotNil(ActionPalette.classicDarkFill(scheme: .dark, style: .classic))
        XCTAssertNil(ActionPalette.classicDarkFill(scheme: .dark, style: .glass))
        XCTAssertNil(ActionPalette.classicDarkFill(scheme: .dark, style: .untintedGlass))
        XCTAssertNil(ActionPalette.classicDarkFill(scheme: .light, style: .classic))
    }

    @MainActor
    func testSettingsPopUpSelectionSkipsSeparator() {
        var selection = "daily"
        let coordinator = SettingsPopUpPicker.Coordinator(
            selection: Binding(get: { selection }, set: { selection = $0 }),
            values: ["daily", "manual"]
        )
        let button = NSPopUpButton()
        button.addItem(withTitle: "Every Day")
        button.menu?.addItem(.separator())
        button.addItem(withTitle: "Manually")
        button.selectItem(withTitle: "Manually")

        coordinator.select(button)

        XCTAssertEqual(selection, "manual")
    }

    func testBundledCatalogIncludesAllObservedRegistrations() throws {
        let bundle = try appBundle()
        func read<T: Decodable>(_ name: String, as type: T.Type) throws -> T {
            let url = try XCTUnwrap(bundle.url(forResource: name, withExtension: "json"))
            return try JSONDecoder().decode(type, from: Data(contentsOf: url))
        }
        let actions = try read("actions", as: [ClientAction].self)
        let shortcuts = try read("default-shortcuts", as: [DefaultShortcut].self)
        XCTAssertEqual(Set(actions.map(\.id)).count, 237)
        XCTAssertEqual(shortcuts.count, 86)
        XCTAssertEqual(Set(shortcuts.map(\.chord)).count, 84)
        XCTAssertTrue(Set(shortcuts.map(\.action)).isSubset(of: Set(actions.map(\.id))))
        XCTAssertEqual(actions.filter { $0.id == "pane.insert_photo" }.map(\.title), ["Insert Photo…"])
    }

    func testGlobalShortcutRowsAreFilteredByActionTitle() {
        XCTAssertEqual(GlobalShortcutSettings.titles(matching: ""), ["Toggle Visibility", "Toggle Quick Terminal"])
        XCTAssertEqual(GlobalShortcutSettings.titles(matching: "quick"), ["Toggle Quick Terminal"])
        XCTAssertTrue(GlobalShortcutSettings.titles(matching: "cmd+k").isEmpty)
    }

    func testMuxTabContextMenuUsesRecordedShortcut() {
        let action = "client.tab.mute"
        XCTAssertNil(ShortcutPreferences.primaryChord(for: action, overrides: [:]))
        let chord = ShortcutPreferences.primaryChord(for: action, overrides: ["\(action):#1": "ctrl+alt+shift+m"])
        XCTAssertEqual(chord, "ctrl+alt+shift+m")
    }

    func testShortcutOverridePersistsAndReplacesOnlyItsBinding() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let shortcut = try XCTUnwrap(ActionCatalog.byAction["client.window.new"]?.first)
        XCTAssertFalse(ShortcutPreferences.record("cmd+w", for: shortcut, defaults: defaults))
        XCTAssertTrue(ShortcutPreferences.record("ctrl+shift+9", for: shortcut, defaults: defaults))
        let loaded = try XCTUnwrap(UserDefaults(suiteName: suite))
        XCTAssertEqual(ShortcutPreferences.bindings(for: "ctrl+shift+9", defaults: loaded).map(\.action), [shortcut.action])
        XCTAssertFalse(ShortcutPreferences.bindings(for: shortcut.chord, defaults: loaded).contains { $0.action == shortcut.action })
        XCTAssertTrue(ShortcutPreferences.record(shortcut.chord, for: shortcut, defaults: loaded))
        XCTAssertEqual(ShortcutPreferences.chord(for: shortcut, defaults: defaults), shortcut.chord)
    }

    func testTabNavigationActionsFollowVisitsAndToolbarActionsSetPlacement() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.selection != nil }
        let originalSession = try XCTUnwrap(workspace.currentSession)
        let first = try XCTUnwrap(workspace.selection)
        XCTAssertFalse(workspace.supports("client.navigate.back"))
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 }
        let second = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(workspace.perform("client.navigate.back", chord: "alt+cmd+["))
        XCTAssertEqual(workspace.selection, first)
        XCTAssertTrue(workspace.perform("client.navigate.forward", chord: "alt+cmd+]"))
        XCTAssertEqual(workspace.selection, second)
        XCTAssertFalse(workspace.supports("client.navigate.forward"))

        workspace.newSession(label: "Navigation destination")
        waitFor { workspace.currentSession != originalSession && workspace.selection != nil }
        let destinationSession = try XCTUnwrap(workspace.currentSession)
        let destinationTab = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(workspace.perform("client.navigate.back", chord: "alt+cmd+["))
        waitFor { workspace.currentSession == originalSession && workspace.selection == second }
        waitFor { workspace.supports("client.navigate.forward") }
        XCTAssertTrue(workspace.perform("client.navigate.forward", chord: "alt+cmd+]"))
        waitFor { workspace.currentSession == destinationSession && workspace.selection == destinationTab }
        XCTAssertFalse(workspace.supports("client.navigate.forward"))

        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        for placement in [WorkspaceToolbarPlacement.right, .below] {
            let action = try XCTUnwrap(ActionCatalog.actions.first { $0.id == placement.actionID })
            XCTAssertTrue(workspace.perform(action.id, preferences: defaults))
            XCTAssertEqual(defaults.string(forKey: WorkspacePreference.toolbarPlacement), placement.rawValue)
        }
    }

    func testPalettePagingAndShortcutRecording() throws {
        XCTAssertEqual(ActionPalette.moveSelection(from: 0, chord: "pagedown", count: 37), 15)
        XCTAssertEqual(ActionPalette.moveSelection(from: 30, chord: "pagedown", count: 37), 36)
        XCTAssertEqual(ActionPalette.moveSelection(from: 15, chord: "pageup", count: 37), 0)
        XCTAssertEqual(ActionPalette.moveSelection(from: 15, chord: "cmd+down", count: 37), 36)
        XCTAssertNil(ActionPalette.moveSelection(from: 1, chord: "ctrl+j", count: 4))
        XCTAssertEqual(ActionPalette.moveSelection(from: 1, chord: "ctrl+j", count: 4, vim: true), 2)
        XCTAssertEqual(ActionPalette.moveSelection(from: 1, chord: "ctrl+k", count: 4, vim: true), 0)
        XCTAssertEqual(ActionCatalog.chord(keyCode: 36, flags: .command, characters: "\r", shiftedCharacters: nil), "cmd+enter")
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let binding = ShortcutPreferences.editableBinding(for: "session.switch")
        XCTAssertTrue(ShortcutPreferences.record("ctrl+shift+9", for: binding, defaults: defaults))
        XCTAssertEqual(ShortcutPreferences.bindings(for: "ctrl+shift+9", defaults: defaults).map(\.action), ["session.switch"])
        XCTAssertTrue(ShortcutPreferences.record(binding.chord, for: binding, defaults: defaults))
        XCTAssertTrue(ShortcutPreferences.bindings(for: "ctrl+shift+9", defaults: defaults).isEmpty)

        let action = "client.sidebar.activity.by_priority"
        for chord in ["pageup", "pagedown", "home", "end", "ctrl+j", "ctrl+k"] {
            XCTAssertTrue(ShortcutPreferences.add(chord, for: action, defaults: defaults))
            XCTAssertEqual(ShortcutPreferences.bindings(for: chord, defaults: defaults).map(\.action), [action])
        }
        let removed = try XCTUnwrap(ShortcutPreferences.bindings(for: "ctrl+k", defaults: defaults).first)
        for (code, character, flags, isRemoval) in [
            (UInt16(51), "\u{7f}", NSEvent.ModifierFlags(), true),
            (117, "\u{f728}", [], true),
            (51, "\u{7f}", .command, false)
        ] {
            let key = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags,
                                                     timestamp: 0, windowNumber: 0, context: nil, characters: character,
                                                     charactersIgnoringModifiers: character, isARepeat: false, keyCode: code))
            XCTAssertEqual(ActionPalette.isShortcutRemovalKey(key), isRemoval)
        }
        XCTAssertTrue(ShortcutPreferences.record("", for: removed, defaults: defaults))
        XCTAssertTrue(ShortcutPreferences.bindings(for: "ctrl+k", defaults: defaults).isEmpty)
        XCTAssertEqual(ShortcutPreferences.bindings(for: "ctrl+j", defaults: defaults).map(\.action), [action])
        ShortcutPreferences.reset(action, defaults: defaults)
        XCTAssertTrue(ShortcutPreferences.bindings(for: "pageup", defaults: defaults).isEmpty)
        XCTAssertTrue(ShortcutPreferences.bindings(for: "ctrl+j", defaults: defaults).isEmpty)
        let padding = try XCTUnwrap(ActionCatalog.actions.first { $0.id == "client.setting.interface.pane_padding.vertical" })
        XCTAssertEqual(padding.title, "Change Vertical Padding")
        XCTAssertTrue(padding.matches("Change Vertical Padding".split(separator: " ")))
        XCTAssertTrue(Workspace().supports(padding.id))
    }

    func testSSHAgentStatusChecksAnIsolatedAgent() async throws {
        let missing = "/tmp/spot-agent-\(UUID().uuidString)"
        let absent = await SSHAgentChoice.custom.status(missing)
        XCTAssertEqual(absent, .unavailable)
        XCTAssertEqual(SSHAgentStatus(exitCode: 0, output: Data("one\ntwo\n".utf8)), .keys(2))
        let agent = Process()
        agent.executableURL = URL(fileURLWithPath: "/usr/bin/ssh-agent")
        agent.arguments = ["-D", "-a", missing]
        agent.standardOutput = FileHandle.nullDevice
        agent.standardError = FileHandle.nullDevice
        try agent.run()
        defer {
            if agent.isRunning { agent.terminate(); agent.waitUntilExit() }
            try? FileManager.default.removeItem(atPath: missing)
        }
        for _ in 0..<50 where !FileManager.default.fileExists(atPath: missing) {
            try await Task.sleep(for: .milliseconds(20))
        }
        let online = await SSHAgentChoice.custom.status(missing)
        XCTAssertEqual(online, .keys(0))
    }

    func testSSHAgentSelectionUsesOnlyAbsoluteCustomSockets() throws {
        XCTAssertNil(try SSHAgentChoice.system.socket("/unused/agent.sock"))
        XCTAssertEqual(try SSHAgentChoice.custom.socket("/path with spaces/agent.sock"), "/path with spaces/agent.sock")
        XCTAssertThrowsError(try SSHAgentChoice.custom.socket("relative/agent.sock"))
        XCTAssertThrowsError(try SSHAgentChoice.custom.socket(""))
    }

    @MainActor
    func testSSHAgentPaletteSelectsPresetsAndResolvesTheirSockets() throws {
        let suite = "SpotTests.SSHAgent.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let action = "client.setting.remote_hosts.ssh.agent"
        let choices = ["system", "secretive", "1password", "bitwarden", "yubikey_agent", "gpg_agent", "custom"]
        for value in choices {
            XCTAssertTrue(workspace.perform(action, value: value, preferences: defaults))
            XCTAssertEqual(defaults.string(forKey: SSHAgentChoice.preferenceKey), value)
        }
        for value in choices {
            XCTAssertTrue(workspace.perform(action, preferences: defaults))
            XCTAssertEqual(defaults.string(forKey: SSHAgentChoice.preferenceKey), value)
        }
        XCTAssertFalse(workspace.perform(action, value: "unknown", preferences: defaults))
        XCTAssertEqual(try SSHAgentChoice.yubikey.socket("", exists: { $0.hasPrefix("/usr/local/") }),
                       "/usr/local/var/run/yubikey-agent.sock")
        XCTAssertEqual(try SSHAgentChoice.onePassword.socket("", exists: { $0.hasSuffix("/.1password/agent.sock") }),
                       FileManager.default.homeDirectoryForCurrentUser.path + "/.1password/agent.sock")
        XCTAssertThrowsError(try SSHAgentChoice.bitwarden.socket("", exists: { _ in false }))
        creditPaletteEffects(action)
    }

    func testSSHForwardTargetsUseLocalLoopbackAndPreserveURLPath() throws {
        let loopback = try XCTUnwrap(SSHForwardTarget("8080"))
        XCTAssertEqual(loopback.host, "127.0.0.1")
        XCTAssertEqual(loopback.port, 8080)
        let address = try XCTUnwrap(SSHForwardTarget("example.test:3000"))
        XCTAssertEqual(address.host, "example.test")
        XCTAssertEqual(address.port, 3000)
        let url = try XCTUnwrap(SSHForwardTarget("https://example.test/MyPath?q=Test#Section"))
        XCTAssertEqual(url.port, 443)
        XCTAssertEqual(url.localURL(port: 8080)?.absoluteString, "https://localhost:8080/MyPath?q=Test#Section")
        for invalid in ["0", "65536", "server:0", "ssh://username@server", "-bad name:7"] {
            XCTAssertNil(SSHForwardTarget(invalid), invalid)
        }
        XCTAssertEqual(SSHForwardTarget.remoteWebLink("http://LOCALHOST:8080/test")?.port, 8080)
        XCTAssertEqual(SSHForwardTarget.remoteWebLink("http://[::1]:8080/test")?.port, 8080)
        for invalid in ["http://localhost.example.com:8080", "http://localhost@example.com:8080", "file://localhost/tmp"] {
            XCTAssertNil(SSHForwardTarget.remoteWebLink(invalid), invalid)
        }
    }

    func testShortcutTranslationUsesLayoutCharactersAndPositionalFallbacks() {
        func chord(_ code: UInt16, _ text: String, flags: NSEvent.ModifierFlags = .command, shift: String? = nil) -> String? {
            ActionCatalog.chord(keyCode: code, flags: flags, characters: text, shiftedCharacters: shift)
        }
        XCTAssertEqual(chord(41, "ö"), "cmd+[")
        XCTAssertEqual(chord(30, "+"), "cmd+=")
        XCTAssertEqual(chord(2, "в"), "cmd+d")
        XCTAssertEqual(chord(18, "&"), "cmd+1")
        XCTAssertEqual(chord(19, "é"), "cmd+2")
        XCTAssertEqual(chord(18, "&", flags: [.command, .shift], shift: "1"), "cmd+shift+1")
        XCTAssertEqual(chord(83, "1", flags: [.command, .numericPad]), "cmd+1")
        XCTAssertEqual(chord(33, "/"), "cmd+/")
    }

    func testOptionFEncodingDependsOnTerminalOptionMode() {
        XCTAssertEqual(TerminalOptionKey.automatic.text(characters: "ƒ", option: true, withoutOption: "f"), "ƒ")
        XCTAssertEqual(TerminalOptionKey.automatic.text(characters: "ƒ", option: true, withoutOption: "f",
                                                       keyboardLayout: "com.apple.keylayout.ABC"), "\u{1b}f")
        XCTAssertEqual(TerminalOptionKey(rawValue: "special-keys")?.text(characters: "ƒ", option: true,
                                        withoutOption: "f", keyboardLayout: "com.apple.keylayout.ABC"), "ƒ")
        XCTAssertEqual(TerminalOptionKey.sendsAlt.text(characters: "ƒ", option: true, withoutOption: "f"), "\u{1b}f")
        XCTAssertEqual(TerminalOptionKey.sendsAlt.text(characters: "f", option: false, withoutOption: nil), "f")
        XCTAssertEqual(TerminalOptionKey.automatic.text(characters: "ƒ", option: true, withoutOption: "f",
                                                       keyboardLayout: "com.apple.keylayout.US"), "\u{1b}f")
        XCTAssertEqual(TerminalOptionKey.automatic.text(characters: "ƒ", option: true, withoutOption: "f",
                                                       keyboardLayout: "com.apple.keylayout.ABC"), "\u{1b}f")
        XCTAssertEqual(TerminalOptionKey.automatic.text(characters: "ƒ", option: true, withoutOption: "f",
                                                       keyboardLayout: "com.apple.keylayout.French"), "ƒ")
        XCTAssertEqual(TerminalOptionKey.composesCharacters.text(characters: "ƒ", option: true, withoutOption: "f",
                                                                keyboardLayout: "com.apple.keylayout.US"), "ƒ")
        for (mode, left, right) in [(TerminalOptionKey.leftSendsAlt, "\u{1b}f", "ƒ"), (.rightSendsAlt, "ƒ", "\u{1b}f")] {
            XCTAssertEqual(mode.text(characters: "ƒ", option: true, withoutOption: "f", deviceModifiers: 0x20), left)
            XCTAssertEqual(mode.text(characters: "ƒ", option: true, withoutOption: "f", deviceModifiers: 0x40), right)
        }
    }

    func testTerminalFallbackReorderingPreservesTheOtherFamilies() {
        let fonts = ["Monaco", "Menlo", "Apple Symbols"]
        XCTAssertEqual(TerminalFontOptions.reorderedFallbacks(fonts, from: 0, to: 2), ["Menlo", "Apple Symbols", "Monaco"])
        XCTAssertEqual(TerminalFontOptions.reorderedFallbacks(fonts, from: 2, to: 0), ["Apple Symbols", "Monaco", "Menlo"])
        XCTAssertNil(TerminalFontOptions.reorderedFallbacks(fonts, from: 0, to: 0))
        XCTAssertNil(TerminalFontOptions.reorderedFallbacks(fonts, from: 1, to: 3))
    }

    func testCursorBlinkIntervalsAndSteadyBlock() {
        XCTAssertEqual(TerminalCursorBlinkSpeed(rawValue: "Fast"), .fast)
        XCTAssertEqual(PlatformRenderView.cursorBlinkDelay(blinking: true, visible: true), 0.5624)
        XCTAssertEqual(PlatformRenderView.cursorBlinkDelay(blinking: true, visible: false), 0.5634)
        XCTAssertNil(PlatformRenderView.cursorBlinkDelay(blinking: false, visible: true))
        XCTAssertNil(PlatformRenderView.cursorBlinkDelay(blinking: true, visible: true, speed: .off))
        XCTAssertNil(PlatformRenderView.cursorBlinkDelay(blinking: false, visible: true, speed: .custom))
        for (visible, slow, fast) in [(true, 0.8167, 0.2939), (false, 0.8164, 0.2886)] {
            XCTAssertEqual(PlatformRenderView.cursorBlinkDelay(blinking: true, visible: visible, speed: .slow), slow)
            XCTAssertEqual(PlatformRenderView.cursorBlinkDelay(blinking: true, visible: visible, speed: .fast), fast)
            for (interval, expected) in [(-1, 0.066), (0, 0.066), (1, 0.067), (500, 0.566), (550, 0.616), (2000, 2.066), (2001, 2.066)] {
                XCTAssertEqual(PlatformRenderView.cursorBlinkDelay(blinking: true, visible: visible,
                                                                  speed: .custom, interval: interval) ?? 0,
                               expected, accuracy: 0.0001)
            }
        }
    }

    @MainActor
    func testPaletteCursorBlinkPreferences() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let speed = "client.setting.terminal.cursor.blink"
        let interval = "client.setting.terminal.cursor.interval"
        let speedKey = TerminalCursorBlinkSpeed.preferenceKey
        let intervalKey = TerminalCursorBlinkSpeed.intervalKey

        XCTAssertTrue(workspace.perform(speed, preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: speedKey), "fast")
        XCTAssertFalse(workspace.perform(speed, value: "invalid", preferences: defaults))
        XCTAssertTrue(workspace.perform(speed, value: "custom", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: speedKey), "custom")
        XCTAssertTrue(workspace.perform(interval, value: "increase 1", preferences: defaults))
        XCTAssertEqual(defaults.integer(forKey: intervalKey), 550)
        XCTAssertTrue(workspace.perform(interval, value: "decrease 2", preferences: defaults))
        XCTAssertEqual(defaults.integer(forKey: intervalKey), 450)
        XCTAssertTrue(workspace.perform(interval, value: "600", preferences: defaults))
        XCTAssertEqual(defaults.integer(forKey: intervalKey), 600)
        XCTAssertFalse(workspace.perform(interval, value: "1.5", preferences: defaults))
        XCTAssertTrue(workspace.perform(interval, value: "1", preferences: defaults))
        XCTAssertEqual(defaults.integer(forKey: intervalKey), 1)
        XCTAssertTrue(workspace.perform(interval, value: "decrease 1", preferences: defaults))
        XCTAssertEqual(defaults.integer(forKey: intervalKey), 0)
        XCTAssertTrue(workspace.perform(interval, value: "99999", preferences: defaults))
        XCTAssertEqual(defaults.integer(forKey: intervalKey), TerminalCursorBlinkSpeed.intervalRange.upperBound)
        XCTAssertTrue(workspace.perform(interval, value: "reset", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: intervalKey))
    }

    func testInitiallyUnboundShortcutCanBeRecordedAndDispatched() throws {
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        XCTAssertEqual(Array(ShortcutPreferences.settingsOrder.prefix(4).map(\.action)),
                       ["client.window.new", "client.window.close", "client.window.fullscreen.toggle", "client.close"])
        let shortcut = try XCTUnwrap(ShortcutPreferences.recordable.first { $0.action == "client.version.copy" })
        XCTAssertTrue(ShortcutPreferences.chord(for: shortcut, defaults: defaults).isEmpty)
        XCTAssertTrue(ShortcutPreferences.bindings(for: "", defaults: defaults).isEmpty)
        XCTAssertTrue(ShortcutPreferences.record("ctrl+shift+9", for: shortcut, defaults: defaults))
        XCTAssertEqual(ShortcutPreferences.bindings(for: "ctrl+shift+9", defaults: defaults).map(\.action), [shortcut.action])
        for (action, chord) in [("client.onboarding", "ctrl+shift+8"), ("client.debug.copy", "ctrl+shift+7")] {
            let binding = try XCTUnwrap(ShortcutPreferences.recordable.first { $0.action == action })
            XCTAssertTrue(ShortcutPreferences.chord(for: binding, defaults: defaults).isEmpty)
            XCTAssertTrue(ShortcutPreferences.record(chord, for: binding, defaults: defaults))
            XCTAssertEqual(ShortcutPreferences.bindings(for: chord, defaults: defaults).map(\.action), [action])
        }
    }

    func testBuiltInThemeCatalogsHaveDistinctIDsAndValidPalettes() throws {
        let themes = SettingsTheme.light + SettingsTheme.dark
        XCTAssertEqual(SettingsTheme.light.first?.id, "merino-light")
        XCTAssertEqual(SettingsTheme.dark.first?.id, "merino-dark")
        XCTAssertEqual(Set(themes.map(\.id)).count, themes.count)
        XCTAssertEqual(SettingsTheme.imported(from: try JSONEncoder().encode(themes)).map(\.id), themes.map(\.id))
    }

    func testImportedThemeValidatesAndPersistsColors() throws {
        let data = Data(#"{"name":"Studio","background":0,"foreground":16777215,"palette":[0,1,2,3,4,5,6,7]}"#.utf8)
        let theme = try SettingsTheme.importing(data)
        let restored = try XCTUnwrap(SettingsTheme.imported(from: JSONEncoder().encode([theme])).first)
        XCTAssertEqual(restored.id, theme.id)
        XCTAssertEqual(restored.palette, Array(0...7))
        XCTAssertEqual(restored.previewPromptAccent, restored.previewCursorAccent)
        XCTAssertThrowsError(try SettingsTheme.importing(Data(#"{"name":"Invalid","background":16777216,"foreground":0,"palette":[]}"#.utf8)))
    }

    func testThemePreviewUsesPaletteColorsForPromptAndCursor() throws {
        let theme = try XCTUnwrap(SettingsTheme.light.first { $0.id == "buttercream-diner" })
        XCTAssertEqual(theme.previewPromptAccent, theme.palette[3])
        XCTAssertEqual(theme.previewCursorAccent, theme.palette[1])
    }

    func testTabHoverOmitsDuplicateSinglePaneDetails() {
        let home = TabHoverPane(id: "home", title: "zsh ~", directory: "~", child: nil, activity: [])
        XCTAssertFalse(home.hasHoverDetails(tabTitle: "zsh ~", multiplePanes: false))
        XCTAssertTrue(home.hasHoverDetails(tabTitle: "zsh ~", multiplePanes: true))
        XCTAssertEqual(home.hoverDirectory(tabTitle: "Shell"), "~")
        let project = TabHoverPane(id: "project", title: "Shell", directory: "~/project", child: nil, activity: [])
        XCTAssertTrue(project.hasHoverDetails(tabTitle: "Shell", multiplePanes: false))
        XCTAssertEqual(project.hoverDirectory(tabTitle: "Shell"), "~/project")
    }

    func testToolbarPlacementSelectsAxisAndOrder() {
        XCTAssertEqual(WorkspaceToolbarPlacement.allCases.filter(\.vertical), [.left, .right])
        XCTAssertEqual(WorkspaceToolbarPlacement.allCases.filter(\.precedesContent), [.above, .left])
        XCTAssertEqual(WorkspaceView.paneTopInset(placement: .left, fullScreen: false), 8)
        XCTAssertEqual(WorkspaceView.paneTopInset(placement: .right, fullScreen: false), 8)
        XCTAssertEqual(WorkspaceView.paneTopInset(placement: .below, fullScreen: true), 0)
        XCTAssertEqual(WorkspaceView.paneHorizontalInsets(placement: .right).leading, 8)
        XCTAssertEqual(WorkspaceView.paneHorizontalInsets(placement: .right).trailing, 0)
        XCTAssertEqual(WorkspaceView.paneHorizontalInsets(placement: .left).leading, 5)
        XCTAssertEqual(WorkspaceView.paneHorizontalInsets(placement: .left).trailing, 5)
        XCTAssertEqual(WorkspaceView.trafficLightInset(placement: .left), CGPoint(x: 18, y: 18))
        XCTAssertEqual(WorkspaceView.trafficLightInset(placement: .above), CGPoint(x: 16, y: 16))
        XCTAssertEqual(WorkspaceView.workspaceControlSpacing(placement: .above), 16)
        XCTAssertEqual(WorkspaceView.workspaceControlSpacing(placement: .left), 10)
    }

    func testPaneHeaderHeightPreservesCompactDensity() {
        XCTAssertEqual(WorkspaceView.paneHeaderHeight(compact: true), 18)
        XCTAssertEqual(WorkspaceView.paneHeaderHeight(compact: false), 28)
        XCTAssertEqual(WorkspaceView.paneHeaderTerminalGap(compact: true), 0)
        XCTAssertEqual(WorkspaceView.paneHeaderTerminalGap(compact: false), 3)
    }

    func testRightLayoutReservesTrafficLightSpaceForTheLeadingOrZoomedPane() {
        XCTAssertEqual(WorkspaceView.paneTitleInset(placement: .right, fullScreen: false, zoomed: false, leadingPane: true), 94)
        XCTAssertEqual(WorkspaceView.paneTitleInset(placement: .right, fullScreen: false, zoomed: false, leadingPane: false), 14)
        XCTAssertEqual(WorkspaceView.paneTitleInset(placement: .right, fullScreen: false, zoomed: true, leadingPane: false), 94)
        XCTAssertEqual(WorkspaceView.paneTitleInset(placement: .right, fullScreen: true, zoomed: true, leadingPane: false), 14)
        XCTAssertEqual(WorkspaceView.paneTitleInset(placement: .left, fullScreen: false, zoomed: true, leadingPane: false), 14)
    }

    @MainActor
    func testHorizontalToolbarHoverEntersAtEdgeAndStaysAcrossToolbar() {
        let view = WorkspaceToolbarHoverView(frame: CGRect(x: 0, y: 0, width: 640, height: 420))
        var changes: [Bool] = []
        view.onChange = { changes.append($0) }
        view.updateHover(CGPoint(x: 600, y: 395))
        view.updateHover(CGPoint(x: 600, y: 416))
        view.updateHover(CGPoint(x: 600, y: 395))
        view.updateHover(CGPoint(x: 600, y: 370))
        view.placement = .below
        view.updateHover(CGPoint(x: 600, y: 4))
        view.updateHover(CGPoint(x: 600, y: 25))
        view.updateHover(nil)
        XCTAssertEqual(changes, [true, false, true, false])
        XCTAssertNil(view.hitTest(CGPoint(x: 600, y: 4)))
    }

    func testMetalCompositionOffsetsAndBlendsRetainedPixels() throws {
        let device = try XCTUnwrap(MTLCreateSystemDefaultDevice())
        let queue = try XCTUnwrap(device.makeCommandQueue())
        let compositor = try TerminalFrameCompositor(device: device, pixelFormat: .rgba8Unorm)
        let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .rgba8Unorm,
                                                                    width: 4, height: 4, mipmapped: false)
        descriptor.storageMode = .shared
        descriptor.usage = [.shaderRead, .renderTarget]
        func texture(_ fill: [UInt8]? = nil) throws -> MTLTexture {
            let target = try XCTUnwrap(device.makeTexture(descriptor: descriptor))
            if let fill {
                var bytes = Array(repeating: fill, count: 16).flatMap { $0 }
                target.replace(region: MTLRegionMake2D(0, 0, 4, 4), mipmapLevel: 0, withBytes: &bytes, bytesPerRow: 16)
            }
            return target
        }
        func rgba(_ target: MTLTexture, _ x: Int, _ y: Int) -> [UInt8] {
            var bytes = [UInt8](repeating: 0, count: 4)
            target.getBytes(&bytes, bytesPerRow: 4, from: MTLRegionMake2D(x, y, 1, 1), mipmapLevel: 0)
            return bytes
        }
        let red = try texture([255, 0, 0, 255])
        let blue = try texture([0, 0, 255, 255])
        let blended = try texture()
        let rows = try texture()
        let command = try XCTUnwrap(queue.makeCommandBuffer())
        try compositor.resize(scene: red, previous: blue, target: blended, command: command,
                              offset: SIMD2(1, 0), previousWeight: 0.5)
        try compositor.rows([.init(sourceY: -1, destinationY: 1, height: 2, opacity: 0.5)],
                            scene: red, target: rows, command: command, clearColor: SIMD4(0, 0, 1, 1))
        command.commit()
        command.waitUntilCompleted()
        XCTAssertNil(command.error)
        XCTAssertEqual(rgba(blended, 0, 0), [255, 0, 0, 255])
        XCTAssertEqual(rgba(blended, 1, 0), [128, 0, 128, 255])
        XCTAssertEqual(rgba(rows, 0, 0), [0, 0, 255, 255])
        XCTAssertEqual(rgba(rows, 0, 1), [0, 0, 255, 255])
        XCTAssertEqual(rgba(rows, 0, 2), [128, 0, 128, 255])
        XCTAssertEqual(rgba(rows, 0, 3), [0, 0, 255, 255])
    }

    func testMetalTextUniformLayoutMatchesRecoveredShaderOffsets() {
        typealias Uniforms = TerminalMetalRenderer.TextUniforms
        XCTAssertEqual(MemoryLayout<Uniforms>.size, 176)
        XCTAssertEqual(MemoryLayout<Uniforms>.alignment, 16)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.gridSize), 16)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.cursorPosition), 20)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.origin), 40)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.selectionPulseBounds), 48)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.selectionPulseStyle), 72)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.contentClip), 152)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.extensionBottomLimit), 160)
        XCTAssertEqual(MemoryLayout<Uniforms>.offset(of: \.cursorGlideOffset), 168)
    }

    func testTerminalColorOptionsApplyANSIOverridesAndMinimumContrast() {
        let theme: [UInt32] = [0, 0x00ff00, 0x0000ff, 0xffffff, 0, 0, 0, 0]
        let palette = TerminalColorOptions.ansiPalette(theme)
        XCTAssertEqual(palette.count, 16)
        XCTAssertEqual(TerminalColorOptions.ansiPalette(palette), palette)
        let white = SIMD4<Float>(1, 1, 1, 1)
        let gray = SIMD4<Float>(0.8, 0.8, 0.8, 1)
        let options = TerminalColorOptions(textPalette: palette)
        XCTAssertEqual(options.resolvedText(gray, background: white, usePalette: true, ansiIndex: 9),
                       SIMD4(0, 1, 0, 1))
        XCTAssertEqual(options.resolvedText(SIMD4(0.1, 0.1, 0.9, 1), background: white, usePalette: true),
                       SIMD4(0, 0, 1, 1))
        XCTAssertEqual(options.resolvedText(gray, background: white, usePalette: false), gray)
        let contrast = TerminalColorOptions(minimumContrast: true)
        XCTAssertLessThan(contrast.resolvedText(gray, background: white, usePalette: false).x, 0.466)
        XCTAssertGreaterThan(contrast.resolvedText(SIMD4(0.1, 0.1, 0.1, 1),
                                                   background: SIMD4(0, 0, 0, 1), usePalette: false).x, 0.455)
        XCTAssertEqual(contrast.resolvedText(SIMD4(0, 0, 0, 1), background: white, usePalette: false),
                       SIMD4(0, 0, 0, 1))
    }

    @MainActor
    func testTerminalMetalLayerUsesSelectedColorSpace() {
        let view = PlatformRenderView()
        XCTAssertEqual((view.makeBackingLayer() as? CAMetalLayer)?.colorspace?.name, CGColorSpace.sRGB)
        view.displayP3 = true
        XCTAssertEqual((view.makeBackingLayer() as? CAMetalLayer)?.colorspace?.name, CGColorSpace.displayP3)
    }

    func testGlyphAtlasSeparatesColorGlyphsFromTextMasks() throws {
        let device = try XCTUnwrap(MTLCreateSystemDefaultDevice())
        let atlas = TerminalGlyphAtlas(device: device, fontSize: 16, cellSize: CGSize(width: 10, height: 22))
        let text = try XCTUnwrap(atlas.glyph("A", flags: 0))
        let emoji = try XCTUnwrap(atlas.glyph("😀", flags: 0, columns: 2))
        let combined = try XCTUnwrap(atlas.glyph("A\u{301}", flags: 0))
        XCTAssertEqual(combined.size.x, 10)
        XCTAssertEqual(emoji.size.x, 20)
        XCTAssertFalse(text.color)
        XCTAssertTrue(emoji.color)
        XCTAssertEqual(atlas.texture(page: text.page, color: text.color).pixelFormat, .r8Unorm)
        let texture = atlas.texture(page: emoji.page, color: emoji.color)
        XCTAssertEqual(texture.pixelFormat, .rgba8Unorm)
        var pixels = [UInt8](repeating: 0, count: Int(emoji.size.x * emoji.size.y) * 4)
        texture.getBytes(&pixels, bytesPerRow: Int(emoji.size.x) * 4,
                         from: MTLRegionMake2D(Int(emoji.origin.x), Int(emoji.origin.y),
                                               Int(emoji.size.x), Int(emoji.size.y)), mipmapLevel: 0)
        XCTAssertTrue(stride(from: 0, to: pixels.count, by: 4).contains {
            pixels[$0 + 3] > 128 && pixels[$0] > pixels[$0 + 2]
        })
    }

    func testGlyphAtlasAddsCharacterSpacingWithoutStretchingASCIIGlyphs() throws {
        let device = try XCTUnwrap(MTLCreateSystemDefaultDevice())
        let atlas = TerminalGlyphAtlas(device: device, fontSize: 16, cellSize: CGSize(width: 16, height: 22),
                                       fontOptions: .init(fontName: TerminalFontOptions.defaultFace))
        func inkColumns(_ text: String, columns: Int) throws -> [Int] {
            let entry = try XCTUnwrap(atlas.glyph(text, flags: 0, columns: columns))
            let width = Int(entry.size.x), height = Int(entry.size.y)
            var pixels = [UInt8](repeating: 0, count: width * height)
            atlas.texture(page: entry.page, color: entry.color).getBytes(
                &pixels, bytesPerRow: width,
                from: MTLRegionMake2D(Int(entry.origin.x), Int(entry.origin.y), width, height), mipmapLevel: 0
            )
            return (0..<width).filter { column in (0..<height).contains { pixels[$0 * width + column] > 128 } }
        }
        let single = try inkColumns("H", columns: 1)
        XCTAssertFalse(single.isEmpty)
        XCTAssertEqual(try inkColumns("HH", columns: 2), single + single.map { $0 + 16 })
    }

    @MainActor
    func testStopLocalServerAllowsRestartingTheSamePrivateSession() throws {
        let bundle = try appBundle()
        let root = URL(fileURLWithPath: "/tmp/spot-stop-" + UUID().uuidString.prefix(8))
        defer { try? FileManager.default.removeItem(at: root) }
        let workspace = Workspace(bundle: bundle, serverRoot: root)
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(10)
            while !predicate(), Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
            }
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.canStopLocalServer }
        let session = try XCTUnwrap(workspace.currentSession)
        let pid = try XCTUnwrap(workspace.localServerStatus?.pid)
        workspace.stopLocalServer()
        waitFor { workspace.serverStopped }
        XCTAssertNil(workspace.localServerStatus)
        XCTAssertNil(workspace.activePane)
        XCTAssertFalse(workspace.canStopLocalServer)
        workspace.startStoppedServer()
        waitFor { workspace.canStopLocalServer }
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertNotEqual(workspace.localServerStatus?.pid, pid)
        XCTAssertFalse(workspace.serverStopped)
    }

    @MainActor
    func testBundledServerRecoversAnOrphanWithoutStoppingAnotherInstall() throws {
        let bundle = try appBundle()
        let root = URL(fileURLWithPath: "/tmp/spot-orphan-" + UUID().uuidString.prefix(8))
        defer { try? FileManager.default.removeItem(at: root) }
        let helper = ServerVersions.bundledHelper(in: bundle)
        let versions = ServerVersions(directory: root.appendingPathComponent("Versions"), bundledHelper: helper)
        let previous = root.appendingPathComponent("Previous").appendingPathComponent(ServerVersions.helperName)
        try FileManager.default.createDirectory(at: previous.deletingLastPathComponent(), withIntermediateDirectories: true)
        try FileManager.default.copyItem(at: helper, to: previous)
        let infoURL = previous.appendingPathComponent("Contents/Info.plist")
        var info = try XCTUnwrap(Bundle(url: previous)?.infoDictionary)
        info["CFBundleName"] = "Previous Spot Server"
        try PropertyListSerialization.data(fromPropertyList: info, format: .xml, options: 0).write(to: infoURL)
        let sign = Process()
        sign.executableURL = URL(fileURLWithPath: "/usr/bin/codesign")
        sign.arguments = ["--force", "--sign", "-", previous.path]
        try sign.run()
        sign.waitUntilExit()
        XCTAssertEqual(sign.terminationStatus, 0)
        let previousVersions = ServerVersions(directory: versions.directory, bundledHelper: previous)
        try previousVersions.prepare()
        let oldExecutable = previousVersions.executable.resolvingSymlinksInPath()
        let run = root.appendingPathComponent("run")
        let state = run.appendingPathComponent("state")
        try FileManager.default.createDirectory(at: run, withIntermediateDirectories: false,
                                                attributes: [.posixPermissions: 0o700])
        try FileManager.default.createDirectory(at: state, withIntermediateDirectories: false,
                                                attributes: [.posixPermissions: 0o700])
        let path = run.appendingPathComponent("s").path
        var orphanPIDs = [pid_t]()
        defer {
            for pid in orphanPIDs where (try? TestHelperProcesses.running().contains(pid)) == true {
                Darwin.kill(pid, SIGTERM)
                let deadline = Date().addingTimeInterval(5)
                while kill(pid, 0) == 0, Date() < deadline {
                    Thread.sleep(forTimeInterval: 0.02)
                }
            }
        }
        func orphan(_ binary: URL) throws -> (pid_t, ControlConnection) {
            let process = Process()
            process.executableURL = URL(fileURLWithPath: "/bin/sh")
            process.arguments = ["-c", "\"$@\" </dev/null >&2 & echo $!", "sh",
                                 binary.path, "server", "run", "--listen", "unix://\(path)", "--state-dir", state.path]
            process.environment = ["HOME": run.path, "PATH": "/usr/bin:/bin", "SHELL": "/bin/zsh"]
            let output = Pipe()
            process.standardOutput = output
            process.standardError = FileHandle.standardError
            try process.run()
            process.waitUntilExit()
            let pid = try XCTUnwrap(pid_t(String(decoding: output.fileHandleForReading.readDataToEndOfFile(),
                                                as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)))
            TestHelperProcesses.shared.trackDetached(pid, socket: path)
            orphanPIDs.append(pid)
            let deadline = Date().addingTimeInterval(5)
            while try UnixWebSocket.localPeerPID(path) != pid, Date() < deadline {
                Thread.sleep(forTimeInterval: 0.02)
            }
            return (pid, try ControlConnection(path: path, expectedPeerPID: pid, onEvent: { _ in }))
        }
        let (foreignPID, foreign) = try orphan(helper.appendingPathComponent("Contents/MacOS/spot"))
        defer {
            try? _ = foreign.request("server.stop")
            foreign.close()
        }
        XCTAssertThrowsError(try LocalSpotServer(executable: versions.executable, runtimeDirectory: run,
                                                  verifyOrphan: versions.verifyOrphan)) {
            XCTAssertEqual($0.localizedDescription, "The Spot server socket is already in use by another process")
        }
        XCTAssertEqual(try foreign.request("server.status")["pid"] as? Int, Int(foreignPID))
        _ = try foreign.request("server.stop")
        foreign.close()
        let deadline = Date().addingTimeInterval(5)
        while FileManager.default.fileExists(atPath: path), Date() < deadline {
            Thread.sleep(forTimeInterval: 0.02)
        }
        let (oldPID, old) = try orphan(oldExecutable)
        defer {
            try? _ = old.request("server.stop")
            old.close()
        }
        let created = try old.request("session.create", ["label": "Crash recovery", "initial_windows": [
            ["layout": ["block": ["flavor": "com.superlogical.terminal.shell"]]]
        ]])
        let session = try XCTUnwrap(created["session_id"] as? String)
        old.close()

        let workspace = Workspace(bundle: bundle, serverRoot: root)
        defer { workspace.shutdown() }
        workspace.start()
        let startupDeadline = Date().addingTimeInterval(10)
        while workspace.localServerStatus == nil, workspace.serverStartupFailure == nil, Date() < startupDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.02))
        }
        XCTAssertNil(workspace.serverStartupFailure)
        XCTAssertNotEqual(try XCTUnwrap(workspace.localServerStatus?.pid), Int(oldPID))
        XCTAssertNotEqual(versions.executable.resolvingSymlinksInPath(), oldExecutable)
        XCTAssertEqual(kill(oldPID, 0), -1)
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertNotNil(workspace.activePane)
    }

    @MainActor
    func testBundledServerStagesAndRestartsWithoutDiscardingSessions() throws {
        let bundle = try appBundle()
        let root = URL(fileURLWithPath: "/tmp/spot-upd-" + UUID().uuidString.prefix(8))
        defer { try? FileManager.default.removeItem(at: root) }
        let workspace = Workspace(bundle: bundle, serverRoot: root)
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(10)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        let pane = try XCTUnwrap(workspace.activePane?.id)
        workspace.refreshLocalServerStatus()
        waitFor { workspace.localServerStatus != nil }
        let oldPID = try XCTUnwrap(workspace.localServerStatus?.pid)
        let versions = ServerVersions(directory: root.appendingPathComponent("Versions"),
                                     bundledHelper: ServerVersions.bundledHelper(in: bundle))
        let staged = try versions.stageBundled()
        let current = versions.directory.appendingPathComponent("Current")
        XCTAssertEqual(try FileManager.default.destinationOfSymbolicLink(atPath: current.path), staged)
        XCTAssertEqual(workspace.localServerStatus?.pid, oldPID)
        var starts = 0
        XCTAssertThrowsError(try versions.switchTo(staged, stop: {}, start: {
            starts += 1
            throw SpotError.message("startup failed")
        })) {
            XCTAssertEqual($0.localizedDescription, "startup failed")
        }
        XCTAssertEqual(starts, 1)
        XCTAssertEqual(try FileManager.default.destinationOfSymbolicLink(atPath: current.path), staged)
        workspace.useBundledServer()
        waitFor { workspace.localServerStatus?.pid != oldPID }
        XCTAssertNotNil(workspace.localServerStatus)
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.activePane?.id, pane)
    }

    @MainActor
    func testBuiltAppStartsBundledServerWithAnOlderAdHocCopyOfTheSameBuild() throws {
        let bundle = try appBundle()
        let files = FileManager.default
        let root = URL(fileURLWithPath: "/tmp/spot-upd-" + UUID().uuidString.prefix(8))
        defer { try? files.removeItem(at: root) }
        let bundled = ServerVersions.bundledHelper(in: bundle)
        let versions = ServerVersions(directory: root.appendingPathComponent("Versions"), bundledHelper: bundled)
        let current = versions.directory.appendingPathComponent("Current")
        let info = try XCTUnwrap(Bundle(url: bundled)?.infoDictionary)
        let build = try XCTUnwrap(info["CFBundleVersion"] as? String)
        let legacyKey = "bundled-" + build
        let legacy = versions.directory.appendingPathComponent(legacyKey)
        try files.createDirectory(at: legacy, withIntermediateDirectories: true)
        let oldHelper = legacy.appendingPathComponent(ServerVersions.helperName)
        try files.copyItem(at: bundled, to: oldHelper)
        var oldInfo = info
        oldInfo["CFBundleName"] = "Previous Spot Server"
        let plist = try PropertyListSerialization.data(fromPropertyList: oldInfo, format: .xml, options: 0)
        try plist.write(to: oldHelper.appendingPathComponent("Contents/Info.plist"))
        let sign = Process()
        sign.executableURL = URL(fileURLWithPath: "/usr/bin/codesign")
        sign.arguments = ["--force", "--sign", "-", oldHelper.path]
        try sign.run()
        sign.waitUntilExit()
        XCTAssertEqual(sign.terminationStatus, 0)
        try files.createSymbolicLink(atPath: current.path, withDestinationPath: legacyKey)

        let workspace = Workspace(bundle: bundle, serverRoot: root)
        defer { workspace.shutdown() }
        workspace.start()
        let deadline = Date().addingTimeInterval(10)
        while workspace.localServerStatus == nil, workspace.serverStartupFailure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.02))
        }
        XCTAssertNil(workspace.serverStartupFailure)
        XCTAssertNotNil(workspace.localServerStatus?.pid)
        XCTAssertNotNil(workspace.activePane)
        let selected = try files.destinationOfSymbolicLink(atPath: current.path)
        XCTAssertTrue(selected.hasPrefix(legacyKey + "-"))
        XCTAssertTrue(files.fileExists(atPath: oldHelper.path))
        try versions.verifySelected()
    }

    @MainActor
    func testSignedServerCatalogDownloadSwitchAndBundledRollback() async throws {
        let bundle = try appBundle()
        let files = FileManager.default
        let root = URL(fileURLWithPath: "/tmp/spot-upd-" + UUID().uuidString.prefix(8))
        try files.createDirectory(at: root, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        defer { try? files.removeItem(at: root) }
        let mirror = root.appendingPathComponent("mirror")
        let channel = ServerHelperCatalog.Channel.preview
        let channelDirectory = mirror.appendingPathComponent("channel-preview")
        try files.createDirectory(at: channelDirectory, withIntermediateDirectories: true)
        let helper = root.appendingPathComponent(ServerVersions.helperName)
        try files.copyItem(at: ServerVersions.bundledHelper(in: bundle), to: helper)
        let version = "1.1.0-preview.1"
        let plistURL = helper.appendingPathComponent("Contents/Info.plist")
        let contents = try Data(contentsOf: plistURL)
        var plist = try XCTUnwrap(PropertyListSerialization.propertyList(from: contents, format: nil) as? [String: Any])
        plist["CFBundleShortVersionString"] = version
        try PropertyListSerialization.data(fromPropertyList: plist, format: .xml, options: 0).write(to: plistURL)
        func run(_ executable: String, _ arguments: [String]) throws {
            let process = Process()
            process.executableURL = URL(fileURLWithPath: executable)
            process.arguments = arguments
            try process.run()
            process.waitUntilExit()
            XCTAssertEqual(process.terminationStatus, 0)
        }
        try run("/usr/bin/codesign", ["--force", "--sign", "-", helper.path])
        let archive = mirror.appendingPathComponent("server.zip")
        try run("/usr/bin/ditto", ["-c", "-k", "--keepParent", helper.path, archive.path])

        let http = Process()
        let ready = Pipe()
        http.executableURL = URL(fileURLWithPath: "/usr/bin/python3")
        http.currentDirectoryURL = mirror
        http.arguments = ["-uc", """
            from http.server import HTTPServer, SimpleHTTPRequestHandler
            server = HTTPServer(("127.0.0.1", 0), SimpleHTTPRequestHandler)
            print(server.server_port)
            server.serve_forever()
            """]
        http.standardOutput = ready
        try http.run()
        defer { if http.isRunning { http.terminate(); http.waitUntilExit() } }
        let port = try XCTUnwrap(Int(String(decoding: ready.fileHandleForReading.availableData, as: UTF8.self)
            .trimmingCharacters(in: .whitespacesAndNewlines)))
        let base = try XCTUnwrap(URL(string: "http://127.0.0.1:\(port)"))
        let key = Curve25519.Signing.PrivateKey()
        let source = ServerHelperSource(baseURL: base, key: key.publicKey)
        let catalogURL = channelDirectory.appendingPathComponent("server-helper.json")
        let artifactURL = base.appendingPathComponent(archive.lastPathComponent).absoluteString
        let checksum = SHA256.hash(data: try Data(contentsOf: archive)).map { String(format: "%02x", $0) }.joined()
        func publish(_ digest: String) throws {
            let payload = Data(["spot-server-helper-v1", "preview", version, "31", "57", artifactURL, digest, ""]
                .joined(separator: "\n").utf8)
            let signature = try key.signature(for: payload)
            try JSONSerialization.data(withJSONObject: [
                "version": version, "min_api_revision": 31, "max_api_revision": 57, "url": artifactURL,
                "sha256": digest, "ed25519_signature": signature.base64EncodedString()
            ]).write(to: catalogURL, options: .atomic)
        }

        let workspace = Workspace(bundle: bundle, serverRoot: root)
        defer { workspace.shutdown() }
        let versions = ServerVersions(directory: root.appendingPathComponent("Versions"),
                                      bundledHelper: ServerVersions.bundledHelper(in: bundle))
        let current = versions.directory.appendingPathComponent("Current")
        func waitFor(_ predicate: () -> Bool) async throws {
            let deadline = Date().addingTimeInterval(10)
            while !predicate(), Date() < deadline { try await Task.sleep(for: .milliseconds(20)) }
            XCTAssertTrue(predicate(), workspace.serverStartupFailure ?? workspace.serverUpdateFailure ?? "")
        }
        workspace.start()
        try await waitFor { workspace.localServerStatus != nil }
        let previousPID = try XCTUnwrap(workspace.localServerStatus?.pid)
        let session = try XCTUnwrap(workspace.currentSession)
        let pane = try XCTUnwrap(workspace.activePane?.id)
        let bundled = try files.destinationOfSymbolicLink(atPath: current.path)

        try publish(String(repeating: "0", count: 64))
        workspace.updateServerChannel(channel, source: source)
        try await waitFor { workspace.serverUpdateFailure != nil }
        XCTAssertEqual(workspace.serverUpdateFailure, "The Spot server download did not match its SHA-256")
        XCTAssertEqual(workspace.localServerStatus?.pid, previousPID)
        XCTAssertEqual(try files.destinationOfSymbolicLink(atPath: current.path), bundled)

        try publish(checksum)
        workspace.updateServerChannel(channel, source: source)
        try await waitFor { workspace.localServerStatus.map { $0.pid != previousPID } ?? false }
        let updatedPID = try XCTUnwrap(workspace.localServerStatus?.pid)
        XCTAssertEqual(try files.destinationOfSymbolicLink(atPath: current.path), "download-" + version)
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.activePane?.id, pane)

        workspace.useBundledServer()
        try await waitFor { workspace.localServerStatus.map { $0.pid != updatedPID } ?? false }
        XCTAssertEqual(try files.destinationOfSymbolicLink(atPath: current.path), bundled)
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.activePane?.id, pane)
    }

    @MainActor
    func testFailedServerStartupRetriesSelectionAndOnlyExplicitlyUsesBundledServer() throws {
        let bundle = try appBundle()
        let root = URL(fileURLWithPath: "/tmp/spot-upd-" + UUID().uuidString.prefix(8))
        let files = FileManager.default
        defer { try? files.removeItem(at: root) }
        let versions = ServerVersions(directory: root.appendingPathComponent("Versions"),
                                     bundledHelper: ServerVersions.bundledHelper(in: bundle))
        let bundled = try versions.stageBundled()
        let selected = "download-1.1.0-preview.1"
        let current = versions.directory.appendingPathComponent("Current")
        try files.createSymbolicLink(atPath: current.path, withDestinationPath: selected)

        let workspace = Workspace(bundle: bundle, serverRoot: root)
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(10)
            while !predicate(), Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
            }
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.serverStartupFailure != nil }
        XCTAssertNil(workspace.activePane)
        XCTAssertEqual(try files.destinationOfSymbolicLink(atPath: current.path), selected)
        workspace.retryServerStartup()
        waitFor { workspace.serverStartupFailure != nil }
        XCTAssertEqual(try files.destinationOfSymbolicLink(atPath: current.path), selected)

        workspace.useBundledServer()
        waitFor { workspace.activePane != nil }
        XCTAssertNil(workspace.serverStartupFailure)
        XCTAssertEqual(try files.destinationOfSymbolicLink(atPath: current.path), bundled)
    }

    @MainActor
    func testRemoteReconnectBackoffCapsAtThirtySeconds() {
        XCTAssertEqual((0..<9).map { Workspace.remoteRetryDelay(after: $0) }, [1, 2, 4, 8, 16, 30, 30, 30, 30])
    }

    @MainActor
    func testTerminalFontPreferencesChooseTheRenderedFace() {
        let options = TerminalFontOptions(bold: false, italicFace: "Regular")
        XCTAssertEqual(options.style(for: 1), 0)
        XCTAssertEqual(options.style(for: 3), 0)
        XCTAssertEqual(TerminalFontOptions(boldItalicFace: "Regular").style(for: 3), 0)
        XCTAssertEqual(TerminalFontOptions(boldFace: "Regular").style(for: 3), 3)
    }

    func testTerminalTypographyUsesSelectedWeightAndLineHeight() {
        let options = TerminalFontOptions(weight: .semibold)
        XCTAssertEqual(options.font(size: 14), NSFont.monospacedSystemFont(ofSize: 14, weight: .semibold))
        XCTAssertEqual(options.font(size: 14, style: 1), NSFont.monospacedSystemFont(ofSize: 14, weight: .bold))
        XCTAssertGreaterThan(options.lineHeight(size: 14, percent: 125), options.lineHeight(size: 14, percent: 100))
    }

    func testTerminalCellWidthRoundsAfterApplyingCharacterSpacing() {
        XCTAssertEqual(TerminalFontOptions.cellWidth(advance: 7.22, spacing: 0, unit: .pixels, scale: 1), 7)
        XCTAssertEqual(TerminalFontOptions.cellWidth(advance: 7.22, spacing: 25, unit: .percent, scale: 2), 18)
        XCTAssertEqual(TerminalFontOptions.cellWidth(advance: 7.22, spacing: -100, unit: .percent, scale: 1), 1)
    }

    func testTerminalBoldUsesExplicitFaceAndDoesNotIncreaseBoldBase() throws {
        let face = try XCTUnwrap(NSFont(name: "Menlo-Bold", size: 14))
        XCTAssertEqual(TerminalFontOptions(fontName: "Menlo-Regular", boldFace: face.fontName)
            .font(size: 14, style: 1), face)
        let boldBase = TerminalFontOptions(fontName: face.fontName, weight: .bold)
        XCTAssertEqual(boldBase.font(size: 14), face)
        XCTAssertEqual(boldBase.font(size: 14, style: 1), face)
        let regular = try XCTUnwrap(NSFont(name: "Menlo-Regular", size: 14))
        XCTAssertEqual(TerminalFontOptions.faceWeight(of: regular), 400)
        XCTAssertEqual(TerminalFontOptions.faceWeight(of: face), 700)
    }

    @MainActor
    func testLiveTerminalUsesMenloAtItsPixelRoundedAdvance() throws {
        let view = PlatformRenderView(frame: CGRect(x: 0, y: 0, width: 306, height: 160))
        let menlo = try XCTUnwrap(NSFont(name: "Menlo-Regular", size: view.fontSize))
        XCTAssertEqual(view.fontOptions.font(size: view.fontSize), menlo)
        let advance = ("M" as NSString).size(withAttributes: [.font: menlo]).width
        let usableWidth = view.bounds.width - view.padding.width * 2
        XCTAssertEqual(view.gridGeometry?["columns"], Int(usableWidth / advance.rounded()))
        view.characterSpacing = 3
        XCTAssertEqual(view.gridGeometry?["cell_width_px"], Int((advance + 3).rounded()))
        XCTAssertEqual(view.gridGeometry?["columns"], Int(usableWidth / (advance + 3).rounded()))
    }

    @MainActor
    func testTerminalCharacterSpacingPercentScalesWithFontAdvance() throws {
        let view = PlatformRenderView(frame: CGRect(x: 0, y: 0, width: 306, height: 160))
        view.characterSpacingUnit = .percent
        view.characterSpacing = 25
        for size in [14.0, 26.0] {
            view.fontSize = size
            let font = try XCTUnwrap(NSFont(name: "Menlo-Regular", size: size))
            let advance = ("M" as NSString).size(withAttributes: [.font: font]).width
            let adjustedWidth = (advance * 1.25).rounded()
            XCTAssertEqual(view.gridGeometry?["cell_width_px"], Int(adjustedWidth))
            XCTAssertEqual(view.gridGeometry?["columns"], Int((view.bounds.width - view.padding.width * 2) / adjustedWidth))
        }
    }

    private func assertBlockCursorOnlyChangesPixelsInItsOwnCell(
        surface: TerminalSurface, renderer: TerminalMetalRenderer
    ) throws {
        try surface.append(Data("\u{1b}[0m\u{1b}[2J\u{1b}[H===\u{1b}[1;2H\u{1b}[2 q\u{1b}[?25l".utf8))
        func render(blinkVisible: Bool = true) throws -> [UInt8] {
            let frame = try renderer.renderOffscreen(surface: surface, width: 24, height: 18,
                                                     cellSize: CGSize(width: 8, height: 18), fontSize: 12,
                                                     foreground: .black, background: .white, blinkVisible: blinkVisible,
                                                     fontOptions: TerminalFontOptions(fontName: "FiraCode-Regular"))
            var pixels = [UInt8](repeating: 0, count: 24 * 18 * 4)
            frame.getBytes(&pixels, bytesPerRow: 24 * 4, from: MTLRegionMake2D(0, 0, 24, 18), mipmapLevel: 0)
            return pixels
        }
        let hidden = try render()
        try surface.append(Data("\u{1b}[?25h".utf8))
        let shown = try render(blinkVisible: false)
        var changedInCursorCell = false
        for row in 0..<18 {
            for column in 0..<24 {
                let start = (row * 24 + column) * 4
                let changed = shown[start..<(start + 4)] != hidden[start..<(start + 4)]
                if (8..<16).contains(column) { changedInCursorCell = changedInCursorCell || changed }
                else { XCTAssertFalse(changed, "Cursor changed pixel \(column),\(row)") }
            }
        }
        XCTAssertTrue(changedInCursorCell)
    }

    @MainActor
    func testBundledAppIconsResolve() {
        let bundle = Bundle(for: Self.self)
        for icon in SpotAppIcon.allCases {
            XCTAssertEqual(icon.image(in: bundle)?.size, NSSize(width: 128, height: 128), icon.rawValue)
        }
    }

    func testAppIconVisibilityPolicyKeepsOpenWindowsInDock() {
        XCTAssertEqual(AppIconVisibility.allCases.map(\.rawValue), ["Dock and menu bar", "Dock only", "Menu bar only"])
        for visibility in AppIconVisibility.allCases {
            XCTAssertEqual(visibility.activationPolicy(hasOpenWindows: true), .regular)
            XCTAssertEqual(visibility.activationPolicy(hasOpenWindows: false),
                           visibility == .menuBarOnly ? .accessory : .regular)
            XCTAssertEqual(visibility.showsMenuBarIcon, visibility != .dockOnly)
        }
    }

    @MainActor
    func testPaletteAppIconVisibilityPersistsSelectionAndCycles() throws {
        let suite = "SpotTests.AppIconVisibility.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let action = "client.setting.interface.app_icon.show_app_icon"
        XCTAssertFalse(workspace.perform(action, value: "invalid", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: AppIconVisibility.preference))
        XCTAssertTrue(workspace.perform(action, preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: AppIconVisibility.preference), AppIconVisibility.dockOnly.rawValue)
        XCTAssertTrue(workspace.perform(action, value: "menu_bar_only", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: AppIconVisibility.preference), AppIconVisibility.menuBarOnly.rawValue)
        XCTAssertTrue(workspace.perform(action, preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: AppIconVisibility.preference), AppIconVisibility.dockAndMenuBar.rawValue)
    }

    @MainActor
    func testSettingsActionsNavigateToTheirControls() throws {
        let workspace = Workspace()
        var destination = SettingsDestination.appearance
        workspace.openSettings = { destination = $0 }
        workspace.palette = true
        XCTAssertTrue(workspace.perform("client.settings"))
        XCTAssertEqual(destination, .general)
        XCTAssertFalse(workspace.palette)
        creditPaletteEffects("client.settings")
        XCTAssertTrue(workspace.perform("client.theme.change"))
        XCTAssertEqual(destination, .themes)
        creditPaletteEffects("client.theme.change")
        let suite = "SpotSettingsHosts.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        var draft = RemoteHosts.Draft()
        draft.address = "ssh://localhost:2222"
        draft.name = "Loopback"
        try hosts.save(draft)
        hosts.recordFailure("Connection refused", for: try XCTUnwrap(hosts.hosts.first))
        for page in SettingsDestination.allCases {
            let content = SpotSettingsView(destination: .constant(page), appearance: .constant(.dark),
                                           fontSize: .constant(12), remoteHosts: hosts,
                                           appUpdates: page == .general ? AppUpdates() : nil)
                .environment(\.colorScheme, .dark)
                .frame(width: 740, height: 520)
            let hosting = NSHostingView(rootView: content)
            hosting.frame = CGRect(x: 0, y: 0, width: 740, height: 520)
            hosting.layoutSubtreeIfNeeded()
            let bitmap = try XCTUnwrap(hosting.bitmapImageRepForCachingDisplay(in: hosting.bounds))
            hosting.cacheDisplay(in: hosting.bounds, to: bitmap)
            XCTAssertEqual(bitmap.pixelsWide, 740)
            XCTAssertEqual(bitmap.pixelsHigh, 520)
            let detail = try XCTUnwrap(bitmap.colorAt(x: 600, y: 220)?.usingColorSpace(.sRGB))
            let hasDetail = stride(from: 221, to: 715, by: 2).contains { x in
                stride(from: 12, to: 155, by: 2).contains { y in
                    guard let pixel = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.sRGB) else { return false }
                    return abs(pixel.redComponent - detail.redComponent) > 0.15
                }
            }
            XCTAssertTrue(hasDetail, "Missing detail content for \(page.rawValue)")
            let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
            let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
            attachment.name = "spot-settings-\(page.rawValue.lowercased())"
            attachment.lifetime = .keepAlways
            add(attachment)
        }
    }

    @MainActor
    func testSettingsAppearanceModesMatchSampledBackgrounds() throws {
        let suite = "SpotTests.settingsAppearance.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.activePane == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.02))
        }
        XCTAssertNotNil(workspace.activePane)
        workspace.refreshLocalServerStatus()
        while workspace.localServerStatus == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.02))
        }
        let status = try XCTUnwrap(workspace.localServerStatus)
        XCTAssertGreaterThan(status.pid, 0)
        XCTAssertEqual(status.apiRevision, 57)
        XCTAssertNotNil(status.startedAt)
        XCTAssertEqual(SettingsInterfaceStyle.classic.rawValue, "")
        XCTAssertEqual(SettingsInterfaceStyle.glassStyle(tinted: true).rawValue, "blendTheme")
        XCTAssertEqual(SettingsInterfaceStyle.glassStyle(tinted: false).rawValue, "modern")
        for appearance in [SpotAppearance.light, .dark] {
            let scheme = try XCTUnwrap(appearance.colorScheme)
            for style in [SettingsInterfaceStyle.classic, .glass] {
                defaults.set(style.rawValue, forKey: WorkspacePreference.interfaceStyle)
                let mode = "\(appearance.rawValue)-\(style.isGlass ? "glass" : "classic")"
                for page in SettingsDestination.allCases {
                    let content = SpotSettingsView(destination: .constant(page), appearance: .constant(appearance),
                                                   fontSize: .constant(12), remoteHosts: RemoteHosts(defaults: defaults),
                                                   serverStatus: status, updateServerChannel: { _ in })
                        .defaultAppStorage(defaults)
                        .environment(\.colorScheme, scheme)
                        .frame(width: 740, height: 520)
                    let frame = CGRect(x: 0, y: 0, width: 740, height: 520)
                    let hosting = NSHostingView(rootView: content)
                    hosting.frame = frame
                    hosting.layoutSubtreeIfNeeded()
                    let bitmap = try XCTUnwrap(hosting.bitmapImageRepForCachingDisplay(in: frame))
                    hosting.cacheDisplay(in: frame, to: bitmap)
                    let backdropX = page == .customizeTabs ? 260 : 228
                    let backdrop = try XCTUnwrap(bitmap.colorAt(x: backdropX, y: 55)?.usingColorSpace(.sRGB))
                    let expected = scheme == .light ? [249, 249, 249] : [9, 13, 19]
                    for (channel, value) in zip([backdrop.redComponent, backdrop.greenComponent, backdrop.blueComponent], expected) {
                        XCTAssertEqual(Double(channel) * 255, Double(value), accuracy: 2, "\(mode), \(page.rawValue)")
                    }
                    let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
                    let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
                    attachment.name = "spot-settings-\(mode)-\(page.captureName)"
                    attachment.lifetime = .keepAlways
                    add(attachment)
                }
            }
        }
    }

    @MainActor
    func testTerminalPaddingChangesGridIndependentlyOnEachAxis() throws {
        let view = PlatformRenderView(frame: CGRect(x: 0, y: 0, width: 320, height: 240))
        let initial = try XCTUnwrap(view.gridGeometry)
        view.padding = CGSize(width: 32, height: 8)
        let horizontal = try XCTUnwrap(view.gridGeometry)
        XCTAssertLessThan(try XCTUnwrap(horizontal["columns"]), try XCTUnwrap(initial["columns"]))
        XCTAssertEqual(horizontal["rows"], initial["rows"])
        view.padding = CGSize(width: 8, height: 32)
        let vertical = try XCTUnwrap(view.gridGeometry)
        XCTAssertLessThan(try XCTUnwrap(vertical["rows"]), try XCTUnwrap(initial["rows"]))
        XCTAssertEqual(vertical["columns"], initial["columns"])
    }

    @MainActor
    func testMergeTabIntoCurrentPreservesBothSplitTrees() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }

        workspace.start()
        waitFor { workspace.selection != nil }
        let source = try XCTUnwrap(workspace.selection)
        XCTAssertFalse(workspace.canMergeTab(source))
        workspace.split(.down)
        waitFor { workspace.tab?.panes.count == 2 }
        let sourcePanes = try XCTUnwrap(workspace.tab?.panes)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 }
        let target = try XCTUnwrap(workspace.selection)
        workspace.split(.right)
        waitFor { workspace.tab?.panes.count == 2 }
        let targetPanes = try XCTUnwrap(workspace.tab?.panes)
        let focus = workspace.tab?.focus
        XCTAssertTrue(workspace.canMergeTab(source))
        workspace.mergeTabIntoCurrent(source)
        waitFor { workspace.tabs.map(\.id) == [target] }

        XCTAssertEqual(workspace.selection, target)
        XCTAssertEqual(workspace.tab?.focus, focus)
        guard case let .split(true, targetTree, sourceTree)? = workspace.tab?.tree,
              case .split(true, _, _) = targetTree,
              case .split(false, _, _) = sourceTree else {
            return XCTFail("Expected the original split trees joined side by side")
        }
        XCTAssertEqual(targetTree.panes.map(ObjectIdentifier.init), targetPanes.map(ObjectIdentifier.init))
        XCTAssertEqual(sourceTree.panes.map(ObjectIdentifier.init), sourcePanes.map(ObjectIdentifier.init))
    }

    @MainActor
    func testTransferTabMovesSplitWindowBetweenSessions() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }

        workspace.start()
        waitFor { workspace.currentSession != nil }
        let source = try XCTUnwrap(workspace.currentSession)
        let original = try XCTUnwrap(workspace.selection)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 }
        let moved = try XCTUnwrap(workspace.selection)
        workspace.split(.right)
        waitFor { workspace.tab?.panes.count == 2 }
        let panes = try XCTUnwrap(workspace.tab?.panes.map(\.id))
        workspace.newSession()
        waitFor { workspace.currentSession != source && workspace.sessions.count == 2 }
        let destination = try XCTUnwrap(workspace.currentSession)
        workspace.switchSession(source)
        waitFor { workspace.currentSession == source }
        XCTAssertEqual(workspace.tabDestinations.map(\.id), [destination])
        workspace.transferTab(moved, to: destination)
        waitFor { workspace.currentSession == source && workspace.tabs.map(\.id) == [original] }
        workspace.switchSession(destination)
        waitFor { workspace.currentSession == destination }
        XCTAssertEqual(workspace.tabs.first { $0.id == moved }?.panes.map(\.id), panes)
        workspace.switchSession(source)
        waitFor { workspace.currentSession == source }
        workspace.transferTab(original, to: destination)
        waitFor { workspace.currentSession == destination && workspace.tabs.count == 3 }
        XCTAssertTrue(workspace.tabs.contains { $0.id == original })
    }

    @MainActor
    func testAttachingDepthSixtySplitTreeLaysOutAllPanesWithinBudget() throws {
        let root = URL(fileURLWithPath: "/tmp/spot-deep-" + UUID().uuidString.prefix(8))
        defer { try? FileManager.default.removeItem(at: root) }
        let workspace = Workspace(bundle: try appBundle(), serverRoot: root)
        defer { workspace.shutdown() }
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 1200, height: 800),
                              styleMask: .titled, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let host = NSHostingView(rootView: WorkspaceView(workspace: workspace))
        window.contentView = host
        window.orderBack(nil)
        defer { window.close() }

        func terminals() -> [PlatformRenderView] {
            var pending: [NSView] = [host]
            var views: [PlatformRenderView] = []
            while let view = pending.popLast() {
                if let view = view as? PlatformRenderView { views.append(view) }
                pending.append(contentsOf: view.subviews)
            }
            return views
        }

        func residentBytes() throws -> UInt64 {
            var info = mach_task_basic_info()
            var count = mach_msg_type_number_t(MemoryLayout<mach_task_basic_info>.size / MemoryLayout<integer_t>.size)
            let result = withUnsafeMutablePointer(to: &info) {
                $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                    task_info(mach_task_self_, task_flavor_t(MACH_TASK_BASIC_INFO), $0, &count)
                }
            }
            XCTAssertEqual(result, KERN_SUCCESS)
            return info.resident_size
        }

        let startupDeadline = Date().addingTimeInterval(8)
        while (workspace.activePane == nil || terminals().isEmpty), workspace.failure == nil, Date() < startupDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        workspace.refreshLocalServerStatus()
        while workspace.localServerStatus == nil, workspace.failure == nil, Date() < startupDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertNil(workspace.failure)
        XCTAssertEqual(terminals().count, 1)
        let pid = try XCTUnwrap(workspace.localServerStatus?.pid)
        let control = try ControlConnection(path: root.appendingPathComponent("run/s").path,
                                            expectedPeerPID: pid_t(pid), onEvent: { _ in })
        defer { control.close() }
        let leaf: [String: Any] = ["block": ["flavor": "com.superlogical.terminal.shell",
                                             "options": ["shell": "none", "command": ["/bin/cat"]]]]
        var tree = leaf
        for depth in 0..<60 {
            tree = ["split": ["direction": depth.isMultiple(of: 2) ? "horizontal" : "vertical",
                              "before": leaf, "after": tree]]
        }
        let created = try control.request("session.create", ["initial_windows": [["layout": tree]]])
        let session = try XCTUnwrap(created["session_id"] as? String)

        let baseline = try residentBytes()
        let timer = ContinuousClock()
        let start = timer.now
        workspace.switchSession(session)
        var peak = baseline
        while timer.now - start < .seconds(5), workspace.failure == nil {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            host.layoutSubtreeIfNeeded()
            peak = max(peak, try residentBytes())
            let views = terminals()
            if workspace.currentSession == session && views.count == 61 &&
                views.allSatisfy({ $0.window === window && !$0.bounds.isEmpty }) { break }
        }
        let elapsed = timer.now - start
        let views = terminals()
        let growth = peak - baseline
        print("SPOT_DEPTH_60_ATTACH elapsed=\(elapsed) rss_growth_bytes=\(growth) terminals=\(views.count)")
        XCTAssertNil(workspace.failure)
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.tab?.tree.panes.count, 61)
        XCTAssertEqual(views.count, 61)
        let unlaid = views.filter { $0.window !== window || $0.bounds.isEmpty }
        XCTAssertTrue(unlaid.isEmpty, "\(unlaid.count) terminals did not receive frames")
        XCTAssertLessThan(elapsed, .seconds(5))
        XCTAssertLessThan(growth, 256 * 1024 * 1024)
    }

    @MainActor
    func testSessionPickerReopensSplitSession() throws {
        let root = URL(fileURLWithPath: "/tmp/spot-sessions-" + UUID().uuidString.prefix(8))
        defer { try? FileManager.default.removeItem(at: root) }
        let suite = UUID().uuidString
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace(bundle: try appBundle(), serverRoot: root, sidebarPreferences: defaults)
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.currentSession != nil }
        let first = try XCTUnwrap(workspace.currentSession)
        workspace.split(.down)
        waitFor { workspace.tab?.tree.panes.count == 2 }
        let panes = workspace.tab?.tree.panes.map(\.id)
        XCTAssertTrue(workspace.perform("session.new"))
        waitFor { workspace.currentSession != first && workspace.sessions.count == 2 }
        XCTAssertEqual(workspace.tab?.tree.panes.count, 1)
        XCTAssertTrue(workspace.perform("session.switch"))
        XCTAssertTrue(workspace.sessionPicker)
        workspace.switchSession(first)
        waitFor { workspace.currentSession == first }
        XCTAssertEqual(workspace.tab?.tree.panes.map(\.id), panes)
        XCTAssertFalse(workspace.sessionPicker)
        let renderer = ImageRenderer(content: SessionPickerView(workspace: workspace))
        XCTAssertNotNil(renderer.cgImage)
        creditPaletteEffects("session.new", "session.switch")
        let other = try XCTUnwrap(workspace.sessions.first { $0.id != first }?.id)
        workspace.showSessionPicker()
        workspace.renameSession(try XCTUnwrap(workspace.sessions.first { $0.id == other }))
        XCTAssertFalse(workspace.sessionPicker)
        workspace.rename?.label = "Other session"
        workspace.submitRename()
        waitFor { workspace.sessions.contains { $0.id == other && $0.label == "Other session" } }
        XCTAssertEqual(workspace.currentSession, first)
        XCTAssertEqual(SessionPickerView.panelFrame(in: CGRect(x: 160, y: 0, width: 1120, height: 760)),
                       CGRect(x: 242, y: 340, width: 194, height: 377))
        let link = try XCTUnwrap(WorkspaceSessionLink.url(for: other))
        XCTAssertEqual(WorkspaceSessionLink.sessionID(from: link), other)
        XCTAssertNil(WorkspaceSessionLink.sessionID(from: try XCTUnwrap(URL(string: link.absoluteString + "?host=remote"))))
        workspace.moveSession(other, by: -1)
        waitFor { workspace.sessions.first?.id == other }
        workspace.moveSession(other, to: 1)
        waitFor { workspace.sessions.last?.id == other }
        workspace.moveSession(other, to: 0)
        waitFor { workspace.sessions.first?.id == other }
        workspace.newTab(in: other)
        waitFor { workspace.currentSession == other && workspace.tabs.count == 2 }
        let lastOtherTab = try XCTUnwrap(workspace.tabs.last?.id)
        workspace.switchSession(first)
        waitFor { workspace.currentSession == first }
        waitFor { workspace.inactiveSidebarTabs(in: other).count == 2 }
        defaults.set(WorkspaceToolbarPlacement.above.rawValue, forKey: WorkspacePreference.toolbarPlacement)
        XCTAssertTrue(workspace.perform("client.tab.previous", preferences: defaults))
        XCTAssertEqual(workspace.currentSession, first)
        defaults.set(WorkspaceToolbarPlacement.left.rawValue, forKey: WorkspacePreference.toolbarPlacement)
        XCTAssertTrue(workspace.perform("client.tab.previous", preferences: defaults))
        waitFor { workspace.currentSession == other && workspace.selection == lastOtherTab }
        XCTAssertTrue(workspace.perform("client.tab.next", preferences: defaults))
        waitFor { workspace.currentSession == first }
        XCTAssertEqual(workspace.sidebarTabs.count, 1)
        XCTAssertTrue(workspace.perform("session.collapse"))
        XCTAssertTrue(workspace.sidebarTabs.isEmpty)
        XCTAssertTrue(workspace.perform("session.expand"))
        XCTAssertEqual(workspace.sidebarTabs.count, 1)
        XCTAssertTrue(workspace.perform("session.collapse_others"))
        XCTAssertEqual(workspace.collapsedSessions, [other])
        XCTAssertTrue(workspace.inactiveSidebarTabs(in: other).isEmpty)
        let reopened = Workspace(bundle: try appBundle(), sidebarPreferences: defaults)
        XCTAssertEqual(reopened.collapsedSessions, [other])
        XCTAssertEqual(workspace.sidebarTabs.count, 1)
        creditPaletteEffects("session.collapse", "session.expand", "session.collapse_others")
        XCTAssertTrue(workspace.perform("session.next"))
        waitFor { workspace.currentSession == other }
        XCTAssertTrue(workspace.sidebarTabs.isEmpty)
        XCTAssertTrue(workspace.perform("session.previous"))
        waitFor { workspace.currentSession == first }
        XCTAssertEqual(workspace.tab?.tree.panes.map(\.id), panes)
        creditPaletteEffects("session.next", "session.previous")

        workspace.showSessionPicker()
        workspace.sessionPickerDraft = "  Named from picker  "
        workspace.createSessionFromPicker()
        waitFor { workspace.currentSession != first && workspace.sessions.contains {
            $0.id == workspace.currentSession && $0.label == "Named from picker"
        } }
        XCTAssertFalse(workspace.sessionPicker)

        workspace.refreshLocalServerStatus()
        waitFor { workspace.localServerStatus != nil }
        let pid = try XCTUnwrap(workspace.localServerStatus?.pid)
        let control = try ControlConnection(path: root.appendingPathComponent("run/s").path,
                                            expectedPeerPID: pid_t(pid), onEvent: { _ in })
        defer { control.close() }
        let created = try control.request("session.create", ["label": "External session"])
        let id = try XCTUnwrap(created["session_id"] as? String)
        XCTAssertFalse(workspace.sessions.contains { $0.id == id })
        XCTAssertTrue(workspace.perform("session.refresh"))
        waitFor { workspace.sessions.contains { $0.id == id && $0.label == "External session" } }
        creditPaletteEffects("session.refresh")

        let activeSession = try XCTUnwrap(workspace.currentSession)
        let originalPane = workspace.activePane
        let originalTab = workspace.selection
        var externalTabs: [String] = []
        for index in 0..<12 {
            let result = try control.request("session.new_window", [
                "session_id": activeSession, "window_label": "Initial \(index)", "focus": false,
                "layout": ["block": ["flavor": "com.superlogical.terminal.shell"]]
            ])
            externalTabs.append(try XCTUnwrap(result["window_id"] as? String))
        }
        for (index, tabID) in externalTabs.enumerated() {
            _ = try control.request("session.set_window_label", [
                "session_id": activeSession, "window_id": tabID, "label": "External tab \(index)"
            ])
        }
        waitFor { externalTabs.enumerated().allSatisfy { index, tabID in
            workspace.sidebarTabs.contains { $0.id == tabID && $0.title == "External tab \(index)" }
        } }
        XCTAssertEqual(workspace.selection, originalTab)
        XCTAssertTrue(workspace.activePane === originalPane)
        var destinations: [WorkspacePaletteDestination]?
        workspace.loadPaletteDestinations { destinations = $0 }
        waitFor { destinations != nil }
        let found = try XCTUnwrap(destinations?.first { $0.matches(["External", "tab", "11"]) })
        XCTAssertEqual(found.tab, externalTabs.last)
        XCTAssertTrue(destinations?.contains { $0.tab == nil && $0.id == id && $0.matches(["external", "session"]) } == true)
        workspace.openPaletteDestination(found)
        XCTAssertEqual(workspace.selection, found.tab)

        let inactive = try control.request("session.new_window", [
            "session_id": id, "window_label": "Inactive original", "focus": false,
            "layout": ["block": ["flavor": "com.superlogical.terminal.shell"]]
        ])
        let inactiveID = try XCTUnwrap(inactive["window_id"] as? String)
        waitFor { workspace.inactiveSidebarTabs(in: id).contains { $0.id == inactiveID && $0.title == "Inactive original" } }
        _ = try control.request("session.set_window_label", ["session_id": id, "window_id": inactiveID, "label": "Inactive renamed"])
        waitFor { workspace.inactiveSidebarTabs(in: id).contains { $0.id == inactiveID && $0.title == "Inactive renamed" } }
        XCTAssertEqual(workspace.currentSession, activeSession)
        workspace.setSessionCollapsed(true, id: id)
        XCTAssertTrue(workspace.inactiveSidebarTabs(in: id).isEmpty)
        workspace.setSessionCollapsed(false, id: id)
        let row = try XCTUnwrap(workspace.inactiveSidebarTabs(in: id).first { $0.id == inactiveID })
        workspace.selectSidebarTab(row, in: id)
        waitFor { workspace.currentSession == id && workspace.selection == inactiveID }

        workspace.showSessionPicker()
        workspace.newSession(label: "Picker session")
        waitFor { workspace.sessions.contains { $0.id == workspace.currentSession && $0.label == "Picker session" } }
        XCTAssertFalse(workspace.sessionPicker)
    }

    @MainActor
    func testAddRemoteHostActionAndEditPersistSSHHost() throws {
        let suite = "SpotRemoteHostTest.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        let workspace = Workspace(remoteHosts: hosts)
        XCTAssertTrue(workspace.perform("client.host.add"))
        var draft = try XCTUnwrap(workspace.remoteHostEditor)
        XCTAssertTrue(draft.isNew)
        draft.address = "ssh://test:must-not-save@localhost:2222"
        XCTAssertThrowsError(try hosts.save(draft))
        XCTAssertTrue(hosts.hosts.isEmpty)
        draft.address = "ssh://test@localhost:2222"
        try hosts.save(draft)
        let host = try XCTUnwrap(hosts.hosts.first)
        XCTAssertEqual(host.title, "test@localhost")
        XCTAssertEqual(host.displayIcon, .globe)
        XCTAssertEqual(RemoteHosts(defaults: defaults).hosts, [host])

        draft = RemoteHosts.Draft(host)
        XCTAssertFalse(draft.isNew)
        draft.address = "ssh://test@localhost:2223"
        draft.name = "Loopback"
        draft.icon = .macStudio
        try hosts.save(draft)
        let edited = try XCTUnwrap(RemoteHosts(defaults: defaults).hosts.first)
        XCTAssertEqual(edited.id, host.id)
        XCTAssertEqual(edited.title, "Loopback")
        XCTAssertEqual(edited.address.port, 2223)
        XCTAssertEqual(edited.displayIcon, .macStudio)
        XCTAssertEqual(RemoteHosts.Draft(edited).icon, .macStudio)
        XCTAssertEqual(hosts.hosts.count, 1)
        creditPaletteEffects("client.host.add")
    }

    func testBareUnixRemoteHostSavesAndConnects() throws {
        let suite = "SpotUnixRemoteHost.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        let server = try LocalSpotServer(bundle: appBundle())
        defer { server.stop() }
        let initial = try server.connect()
        defer { initial.close() }
        var draft = RemoteHosts.Draft()
        draft.address = initial.path
        try hosts.save(draft)
        let host = try XCTUnwrap(RemoteHosts(defaults: defaults).hosts.first)
        XCTAssertEqual(RemoteHosts.Draft(host).address, initial.path)
        XCTAssertEqual(host.addressText, initial.path)
        XCTAssertEqual(host.title, initial.path)
        let connection = try RemoteTransport.unix(host.address.path).connect(onDisconnect: {}, onEvent: { _ in })
        defer { connection.close() }
        XCTAssertEqual(try connection.request("server.status")["pid"] as? Int, server.pid)
    }

    @MainActor
    func testHTTPRemoteHostSavesStreamsTerminalOutputAndReconnects() throws {
        let suite = "SpotHTTPRemoteHost.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let bundle = try appBundle()
        let helper = PairingInvitation.helper(in: bundle)
        let server = try LocalSpotServer(executable: helper, localHTTPListener: true)
        defer { server.stop() }
        let observer = try server.connect()
        defer { observer.close() }
        let listeners = try XCTUnwrap(observer.request("server.status")["listeners"] as? [ControlConnection.Object])
        let http = try XCTUnwrap(listeners.first { $0["transport"] as? String == "tcp" })
        let address = try XCTUnwrap((http["addresses"] as? [String])?.first)
        let upstream = try XCTUnwrap(NWEndpoint.Port(address.split(separator: ":").last.map(String.init) ?? ""))
        var port = NWEndpoint.Port.any
        func startRelay() throws -> () -> Void {
            let parameters = NWParameters.tcp
            parameters.allowLocalEndpointReuse = true
            parameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: port)
            let listener = try NWListener(using: parameters)
            let stop = try startTestRelay(listener, to: .hostPort(host: "127.0.0.1", port: upstream))
            port = try XCTUnwrap(listener.port)
            return stop
        }
        var relay: (() -> Void)? = try startRelay()
        defer { relay?() }
        let hosts = RemoteHosts(defaults: defaults)
        var draft = RemoteHosts.Draft()
        for malformed in ["https://user@example.com", "https://example.com/path", "https://example.com#fragment"] {
            draft.address = malformed
            XCTAssertThrowsError(try hosts.save(draft))
            XCTAssertTrue(hosts.hosts.isEmpty)
        }
        draft.address = "HTTPS://example.com:9443/"
        try hosts.save(draft)
        XCTAssertEqual(hosts.hosts.first?.addressText, "https://example.com:9443/")
        draft.address = "http://127.0.0.1:\(port.rawValue)"
        try hosts.save(draft)
        let host = try XCTUnwrap(RemoteHosts(defaults: defaults).hosts.first)
        XCTAssertEqual(host.addressText, draft.address)
        let workspace = Workspace(bundle: bundle, remoteHosts: hosts)
        defer { workspace.shutdown() }
        workspace.start(on: host)
        func waitFor(_ predicate: () -> Bool, line: UInt = #line) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
            }
            XCTAssertTrue(predicate(), "HTTP workspace did not reach expected state", line: line)
        }
        waitFor { workspace.currentRemoteHost == host.id && workspace.activePane?.surface != nil }
        XCTAssertFalse(workspace.canForwardPort)
        let pane = try XCTUnwrap(workspace.activePane)
        let session = try XCTUnwrap(workspace.currentSession)
        workspace.terminal("write", pane: pane.id, args: ["data": "printf '%s%s\\n' SPOT_HTTP_ CONNECTED\n"])
        func contains(_ marker: String) -> Bool {
            var text = ""
            workspace.activePane?.surface?.forEachCell { _, _, cell, _, _, _, _ in text += cell }
            return text.contains(marker)
        }
        waitFor { contains("SPOT_HTTP_CONNECTED") }
        relay?()
        relay = nil
        waitFor { workspace.reconnectFailures == 1 }
        XCTAssertNil(workspace.remoteSignIn)
        XCTAssertTrue(contains("SPOT_HTTP_CONNECTED"))
        relay = try startRelay()
        waitFor { workspace.reconnectingHost == nil }
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.activePane?.id, pane.id)
        workspace.terminal("write", pane: pane.id, args: ["data": "printf '%s%s\\n' SPOT_HTTP_ RESUMED\n"])
        waitFor { contains("SPOT_HTTP_CONNECTED") && contains("SPOT_HTTP_RESUMED") }
    }

    private func startTestRelay(_ listener: NWListener, to target: NWEndpoint) throws -> () -> Void {
        @Sendable nonisolated func forward(_ source: NWConnection, to destination: NWConnection) {
            source.receive(minimumIncompleteLength: 1, maximumLength: 64 * 1024) { data, _, finished, error in
                if let data, !data.isEmpty {
                    destination.send(content: data, completion: .contentProcessed { writeError in
                        if finished || error != nil || writeError != nil {
                            destination.cancel()
                            source.cancel()
                        } else {
                            forward(source, to: destination)
                        }
                    })
                } else {
                    destination.cancel()
                    source.cancel()
                }
            }
        }
        let queue = DispatchQueue(label: "SpotTests.remote.reconnect")
        let ready = DispatchSemaphore(value: 0)
        nonisolated(unsafe) var connections: [NWConnection] = []
        listener.stateUpdateHandler = { if case .ready = $0 { ready.signal() } }
        listener.newConnectionHandler = { inbound in
            let outbound = NWConnection(to: target, using: .tcp)
            connections.append(contentsOf: [inbound, outbound])
            inbound.start(queue: queue)
            outbound.start(queue: queue)
            forward(inbound, to: outbound)
            forward(outbound, to: inbound)
        }
        listener.start(queue: queue)
        guard ready.wait(timeout: .now() + 3) == .success else {
            listener.cancel()
            throw SpotError.message("Test relay did not start")
        }
        return {
            queue.sync {
                listener.cancel()
                connections.forEach { $0.cancel() }
            }
        }
    }

    @MainActor
    func testUnixRemoteAutomaticallyResumesAfterMissingAndRefusedSocket() throws {
        let root = URL(fileURLWithPath: "/tmp/spot-reconnect-" + UUID().uuidString.prefix(8))
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: false,
                                                attributes: [.posixPermissions: 0o700])
        defer { try? FileManager.default.removeItem(at: root) }
        let bundle = try appBundle()
        let server = try LocalSpotServer(bundle: bundle)
        defer { server.stop() }
        let probe = try server.connect()
        defer { probe.close() }
        let path = root.appendingPathComponent("relay socket").path
        var relay: (() -> Void)?
        defer { relay?() }
        func startRelay() throws -> () -> Void {
            let parameters = NWParameters.tcp
            parameters.requiredLocalEndpoint = .unix(path: path)
            return try startTestRelay(NWListener(using: parameters), to: .unix(path: probe.path))
        }
        relay = try startRelay()

        let suite = try XCTUnwrap(UserDefaults(suiteName: root.lastPathComponent))
        defer { suite.removePersistentDomain(forName: root.lastPathComponent) }
        let hosts = RemoteHosts(defaults: suite)
        var draft = RemoteHosts.Draft()
        draft.address = path
        draft.name = "Retry Test"
        try hosts.save(draft)
        let host = try XCTUnwrap(RemoteHosts(defaults: suite).hosts.first)
        XCTAssertEqual(host.addressText, path)
        let workspace = Workspace(bundle: bundle, remoteHosts: hosts)
        defer { workspace.shutdown() }
        func waitFor(file: StaticString = #filePath, line: UInt = #line, _ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(10)
            while !predicate(), Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
            }
            XCTAssertTrue(predicate(), "Unix reconnect did not reach expected state", file: file, line: line)
        }
        workspace.start(on: host)
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        let pane = try XCTUnwrap(workspace.activePane?.id)
        func terminalContains(_ marker: String) -> Bool {
            var text = ""
            workspace.activePane?.surface?.forEachCell { _, _, cell, _, _, _, _ in text += cell }
            return text.contains(marker)
        }
        workspace.terminal("write", pane: pane, args: ["data": "printf '%s%s\\n' SPOT_UNIX_ BEFORE_DROP\n"])
        waitFor { terminalContains("SPOT_UNIX_BEFORE_DROP") }
        func client() throws -> ControlConnection.Object {
            let result = try probe.request("session.list_clients", ["session_id": session])
            let clients = try XCTUnwrap(result["clients"] as? [ControlConnection.Object])
            XCTAssertEqual(clients.count, 1)
            return try XCTUnwrap(clients.first)
        }
        let id = try XCTUnwrap(client()["client_id"] as? String)

        relay?()
        relay = nil
        try? FileManager.default.removeItem(atPath: path)
        waitFor { workspace.reconnectFailures == 1 }
        XCTAssertNil(workspace.remoteSignIn)
        XCTAssertTrue(terminalContains("SPOT_UNIX_BEFORE_DROP"))
        XCTAssertEqual(try client()["connection_state"] as? String, "lost")
        let deadSocket = socket(AF_UNIX, SOCK_STREAM, 0)
        XCTAssertGreaterThanOrEqual(deadSocket, 0)
        defer { Darwin.close(deadSocket) }
        var address = sockaddr_un()
        address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        address.sun_family = sa_family_t(AF_UNIX)
        withUnsafeMutableBytes(of: &address.sun_path) {
            $0.copyBytes(from: path.utf8CString.map(UInt8.init(bitPattern:)))
        }
        XCTAssertEqual(withUnsafePointer(to: &address) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.bind(deadSocket, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }, 0)
        waitFor { workspace.reconnectFailures == 2 }
        XCTAssertNil(workspace.remoteSignIn)
        XCTAssertEqual(try client()["client_id"] as? String, id)
        try FileManager.default.removeItem(atPath: path)
        relay = try startRelay()

        waitFor { workspace.reconnectingHost == nil }
        XCTAssertNil(workspace.remoteSignIn)
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.activePane?.id, pane)
        XCTAssertEqual(try client()["client_id"] as? String, id)
        XCTAssertEqual(try client()["connection_state"] as? String, "connected")
        workspace.terminal("write", pane: pane, args: ["data": "printf '%s%s\\n' SPOT_UNIX_ AFTER_RESUME\n"])
        waitFor { terminalContains("SPOT_UNIX_BEFORE_DROP") && terminalContains("SPOT_UNIX_AFTER_RESUME") }
    }

    @MainActor
    func testRemoteHostReorderHandleExposesNativeAccessibilityRole() {
        let handle = RemoteHostReorderHandle(frame: NSRect(x: 0, y: 0, width: 20, height: 28))
        XCTAssertTrue(handle.isAccessibilityElement())
        XCTAssertEqual(handle.accessibilityRole(), .handle)
        XCTAssertNil(handle.hitTest(NSPoint(x: 10, y: 14)))
    }

    @MainActor
    func testRemoteHostOrderPersistsWithoutChangingHostIdentity() throws {
        let suite = "SpotRemoteHostOrder.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        for name in ["one", "two", "three"] {
            var draft = RemoteHosts.Draft()
            draft.address = "ssh://\(name)@localhost"
            try hosts.save(draft)
        }
        let original = hosts.hosts
        hosts.recordFailure("offline", for: original[0])
        try hosts.move(original[0].id, to: original[2].id)
        XCTAssertEqual(RemoteHosts(defaults: defaults).hosts, [original[1], original[2], original[0]])
        XCTAssertEqual(hosts.failures[original[0].id]?.reason, "offline")
        try hosts.move(original[0].id, to: original[1].id)
        try hosts.move(original[0].id, to: UUID())
        XCTAssertEqual(RemoteHosts(defaults: defaults).hosts, original)
    }

    @MainActor
    func testPrivateSSHHostKeyFailurePasswordAndRemotePane() throws {
        let env = ProcessInfo.processInfo.environment
        guard let fixturePath = env["SPOT_SSH_FIXTURE"] ?? env["TEST_RUNNER_SPOT_SSH_FIXTURE"] else {
            throw XCTSkip("Set TEST_RUNNER_SPOT_SSH_FIXTURE to a built tools/ssh-fixture")
        }
        let bundle = try appBundle()
        let remote = try LocalSpotServer(bundle: bundle)
        defer { remote.stop() }
        let probe = try remote.connect()
        defer { probe.close() }
        let tcpParameters = NWParameters.tcp
        tcpParameters.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        let tcp = try NWListener(using: tcpParameters)
        let tcpQueue = DispatchQueue(label: "SpotTests.ssh.forward")
        let tcpReady = DispatchSemaphore(value: 0)
        tcp.stateUpdateHandler = { if case .ready = $0 { tcpReady.signal() } }
        tcp.newConnectionHandler = { conn in
            conn.start(queue: tcpQueue)
            conn.receive(minimumIncompleteLength: 1, maximumLength: 4096) { _, _, _, _ in
                let response = Data("HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: 12\r\n\r\nforwarded-ok".utf8)
                conn.send(content: response, contentContext: .finalMessage, isComplete: true,
                          completion: .contentProcessed { _ in conn.cancel() })
            }
        }
        tcp.start(queue: tcpQueue)
        defer { tcp.cancel() }
        XCTAssertEqual(tcpReady.wait(timeout: .now() + 3), .success)
        let remotePort = try XCTUnwrap(tcp.port).rawValue
        let suite = "SpotTests.ssh.\(UUID())"
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(suite)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false,
                                                attributes: [.posixPermissions: 0o700])
        defer { try? FileManager.default.removeItem(at: directory) }
        let hostKey = directory.appendingPathComponent("fixture_host_key")
        let keygen = Process()
        keygen.executableURL = URL(fileURLWithPath: "/usr/bin/ssh-keygen")
        keygen.arguments = ["-q", "-t", "ed25519", "-N", "", "-f", hostKey.path]
        try keygen.run()
        keygen.waitUntilExit()
        XCTAssertEqual(keygen.terminationStatus, 0)
        var fixture: Process?
        defer {
            if let fixture, fixture.isRunning {
                fixture.terminate()
                fixture.waitUntilExit()
            }
        }
        func startFixture(port: Int = 0, challengeOutcome: String? = nil) throws -> [String: String] {
            let process = Process()
            let input = Pipe(), output = Pipe()
            process.executableURL = URL(fileURLWithPath: fixturePath)
            process.standardInput = input
            process.standardOutput = output
            process.standardError = FileHandle.standardError
            try process.run()
            fixture = process
            var options: [String: Any] = [
                "User": "fixture", "UnixTarget": probe.path,
                "HostKeyPath": hostKey.path, "ListenPort": port, "TCPPort": remotePort
            ]
            if let challengeOutcome {
                options["KeyboardInteractive"] = [
                    "Instruction": "First line\nSecond line",
                    "Prompts": [
                        ["Text": "Label:", "Echo": true, "Answer": "fixture-label"],
                        ["Text": "Code:", "Echo": false, "Answer": "fixture-code"]
                    ],
                    "Outcome": challengeOutcome
                ]
            } else {
                options["Password"] = "fixture-only"
            }
            try input.fileHandleForWriting.write(contentsOf: JSONSerialization.data(withJSONObject: options))
            try input.fileHandleForWriting.close()
            var ready = Data()
            while let next = try output.fileHandleForReading.read(upToCount: 1), next != Data([10]) {
                ready.append(next)
            }
            return try XCTUnwrap(JSONSerialization.jsonObject(with: ready) as? [String: String])
        }
        let response = try startFixture()
        let target = try XCTUnwrap(response["address"])
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        var draft = RemoteHosts.Draft()
        draft.address = "ssh://fixture@\(target)\(probe.path)"
        try hosts.save(draft)
        let host = try XCTUnwrap(hosts.hosts.first)
        let knownHosts = directory.appendingPathComponent("known_hosts")
        try Data().write(to: knownHosts)
        let workspace = Workspace(bundle: bundle, remoteHosts: hosts, sshKnownHosts: knownHosts)
        defer { workspace.shutdown() }
        func waitFor(file: StaticString = #filePath, line: UInt = #line, _ state: () -> Bool) {
            let deadline = Date().addingTimeInterval(10)
            while !state(), Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.02))
            }
            XCTAssertTrue(state(), workspace.failure ?? "Workspace did not reach the expected state", file: file, line: line)
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let localSession = try XCTUnwrap(workspace.currentSession)
        workspace.connectHost(host)
        func hostKeyRejected() -> Bool {
            if case let .failed(rejected, message) = workspace.remoteSignIn {
                return rejected.id == host.id && message.components(separatedBy: "\n").first
                    == "Host key verification failed."
            }
            return false
        }
        waitFor(hostKeyRejected)
        XCTAssertTrue(workspace.perform("client.notice.dismiss"))
        XCTAssertNil(workspace.remoteSignIn)
        XCTAssertFalse(workspace.perform("client.notice.dismiss"))
        creditPaletteEffects("client.notice.dismiss")
        workspace.connectHost(host)
        waitFor(hostKeyRejected)
        XCTAssertEqual(try Data(contentsOf: knownHosts), Data())
        XCTAssertEqual(workspace.currentSession, localSession)
        var settingsDestination: SettingsDestination?
        workspace.openSettings = { settingsDestination = $0 }
        workspace.showRemoteHostFailure(host)
        XCTAssertEqual(settingsDestination, .remoteHosts)
        XCTAssertEqual(hosts.selectedFailure?.host.address, host.address)
        XCTAssertTrue(try XCTUnwrap(hosts.selectedFailure?.reason).hasPrefix("Host key verification failed."))
        XCTAssertNil(workspace.remoteSignIn)
        hosts.selectedFailure = nil
        let key = try XCTUnwrap(response["hostKey"])
        let endpoint = try SSHEndpoint(host.address)
        try Data("[\(endpoint.host)]:\(endpoint.port) \(key)\n".utf8).write(to: knownHosts)
        XCTAssertFalse(workspace.perform("client.host.connect", value: "missing host"))
        XCTAssertTrue(workspace.perform("client.host.connect", value: host.title))
        waitFor {
            if case .password(_, wrong: false) = workspace.remoteSignIn { return true }
            return false
        }
        creditPaletteEffects("client.host.connect")
        workspace.connectHost(host, password: "wrong")
        waitFor {
            if case .password(_, wrong: true) = workspace.remoteSignIn { return true }
            return false
        }
        XCTAssertEqual(workspace.currentSession, localSession)
        workspace.connectHost(host, password: "fixture-only")
        waitFor { workspace.currentRemoteHost == host.id }
        XCTAssertNotEqual(workspace.currentSession, localSession)
        do {
            let additional = Workspace(bundle: bundle, remoteHosts: workspace.remoteHosts)
            defer { additional.shutdown() }
            additional.start(sharingLocalServerWith: workspace)
            waitFor { additional.currentSession != nil || additional.serverStartupFailure != nil }
            XCTAssertNil(additional.serverStartupFailure)
            XCTAssertEqual(additional.currentRemoteHost, host.id)
            XCTAssertEqual(additional.currentSession, workspace.currentSession)
            XCTAssertEqual(additional.activePane?.id, workspace.activePane?.id)
        }
        XCTAssertFalse(workspace.perform("client.host.forward_port", value: "invalid"))
        XCTAssertTrue(workspace.perform("client.host.forward_port", value: "\(remotePort)"))
        waitFor { workspace.portForwards.count == 1 }
        let forward = try XCTUnwrap(workspace.portForwards.first)
        XCTAssertNotEqual(forward.localPort, remotePort)
        XCTAssertEqual(forward.pickerTitle, "localhost:\(forward.localPort)")
        XCTAssertEqual(ActionPalette.matchingForwards(workspace.portForwards, query: "").map(\.id), [forward.id])
        XCTAssertEqual(ActionPalette.matchingForwards(workspace.portForwards, query: "LOCALHOST \(forward.localPort)").map(\.id), [forward.id])
        XCTAssertTrue(ActionPalette.matchingForwards(workspace.portForwards, query: "not a match").isEmpty)
        XCTAssertEqual(workspace.terminalNotice?.actionTitle, "Copy Link")
        func fetchForward() throws -> (Int32, String) {
            let curl = Process()
            let output = Pipe()
            curl.executableURL = URL(fileURLWithPath: "/usr/bin/curl")
            curl.arguments = ["--noproxy", "*", "--silent", "--fail", "--max-time", "2", forward.localURL.absoluteString]
            curl.standardOutput = output
            try curl.run()
            let bytes = output.fileHandleForReading.readDataToEndOfFile()
            curl.waitUntilExit()
            return (curl.terminationStatus, String(decoding: bytes, as: UTF8.self))
        }
        let (forwardStatus, forwardBody) = try fetchForward()
        XCTAssertEqual(forwardStatus, 0)
        XCTAssertEqual(forwardBody, "forwarded-ok")
        XCTAssertTrue(workspace.perform("client.host.close_port_forward", value: "\(forward.localPort)"))
        waitFor { workspace.portForwards.isEmpty }
        XCTAssertFalse(workspace.supports("client.host.close_port_forward"))
        XCTAssertEqual(try fetchForward().0, 7)
        let pane = try XCTUnwrap(workspace.activePane)
        let surface = try XCTUnwrap(pane.surface)
        let link = "http://localhost:\(remotePort)/first?x=1"
        try surface.append(Data("\u{1b}[2J\u{1b}[H(\(link)).\r\n\u{1b}]8;;\(link)\u{7}open\u{1b}]8;;\u{7}".utf8))
        XCTAssertEqual(surface.link(column: 2, row: 0), link)
        XCTAssertNil(surface.link(column: 0, row: 0))
        XCTAssertEqual(surface.link(column: 2, row: 1), link)
        let view = PlatformRenderView(frame: CGRect(x: 0, y: 0, width: 500, height: 200))
        view.surface = surface
        view.padding = .zero
        var opened: [URL] = []
        var clicked: [String] = []
        view.openRemoteLink = { link in
            clicked.append(link)
            workspace.openRemoteLink(link) { opened.append($0) }
        }
        for flags: NSEvent.ModifierFlags in [[], .command] {
            let location = view.convert(NSPoint(x: 10, y: 2), to: nil)
            let click = try XCTUnwrap(NSEvent.mouseEvent(with: .leftMouseDown, location: location, modifierFlags: flags,
                                                       timestamp: 0, windowNumber: 0, context: nil,
                                                       eventNumber: 0, clickCount: 1, pressure: 1))
            view.mouseDown(with: click)
            XCTAssertEqual(clicked, flags.isEmpty ? [] : [link])
        }
        waitFor { opened.count == 1 }
        XCTAssertEqual(opened.first?.path, "/first")
        XCTAssertEqual(opened.first?.query, "x=1")
        XCTAssertEqual(opened.first?.host, "localhost")
        XCTAssertEqual(opened.first?.port, Int(try XCTUnwrap(workspace.portForwards.first).localPort))
        workspace.openRemoteLink("http://127.0.0.1:\(remotePort)/second") { opened.append($0) }
        XCTAssertEqual(opened.last?.path, "/second")
        XCTAssertEqual(opened.first?.port, opened.last?.port)
        XCTAssertEqual(workspace.portForwards.count, 1)
        workspace.terminal("write", pane: pane.id, args: ["data": "printf '%s%s\\n' SPOT_SSH_ REMOTE_OUTPUT\n"])
        waitFor {
            var text = ""
            pane.surface?.forEachCell { _, _, cell, _, _, _, _ in text += cell }
            return text.contains("SPOT_SSH_REMOTE_OUTPUT")
        }
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        func screenContains(_ value: String) -> Bool {
            var text = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in text += cell }
            return text.contains(value)
        }
        let uploadFile = directory.appendingPathComponent("Spot's-upload.txt")
        try Data("SPOT_REMOTE_UPLOAD_PAYLOAD\n".utf8).write(to: uploadFile)
        XCTAssertTrue(pasteboard.setString(uploadFile.absoluteString, forType: .fileURL))
        workspace.terminal("write", pane: pane.id, args: ["data": "cat -- "])
        XCTAssertTrue(workspace.perform("pane.paste", pasteboard: pasteboard))
        waitFor { screenContains("s-upload.txt") }
        workspace.terminal("write", pane: pane.id, args: ["data": "\r"])
        waitFor { screenContains("SPOT_REMOTE_UPLOAD_PAYLOAD") }

        pasteboard.clearContents()
        let png = try XCTUnwrap(Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLttAAAAABJRU5ErkJggg=="))
        XCTAssertTrue(pasteboard.setData(png, forType: .png))
        view.acceptsLocalPasteFiles = false
        view.input = { workspace.terminal("write", pane: pane.id, args: ["data": $0]) }
        view.uploadPaste = { workspace.uploadPaste(from: $0, pane: pane.id) }
        workspace.terminal("write", pane: pane.id, args: ["data": "/usr/bin/xxd -p -l 8 "])
        view.paste(from: pasteboard)
        waitFor { screenContains("Clipboard.png") }
        workspace.terminal("write", pane: pane.id, args: ["data": "\r"])
        waitFor { screenContains("89504e470d0a1a0a") }

        let firstInsert = directory.appendingPathComponent("first selection.txt")
        let secondInsert = directory.appendingPathComponent("second selection.txt")
        try Data("SPOT_FIRST_SELECTION\n".utf8).write(to: firstInsert)
        try Data("SPOT_SECOND_SELECTION\n".utf8).write(to: secondInsert)
        workspace.terminal("write", pane: pane.id, args: ["data": "cat -- "])
        workspace.insertFiles([firstInsert, secondInsert], pane: pane.id)
        waitFor { screenContains("second selection.txt") }
        workspace.terminal("write", pane: pane.id, args: ["data": "\r"])
        waitFor { screenContains("SPOT_FIRST_SELECTION") && screenContains("SPOT_SECOND_SELECTION") }

        let remoteSession = try XCTUnwrap(workspace.currentSession)
        func attachedClientID() throws -> String {
            let result = try probe.request("session.list_clients", ["session_id": remoteSession])
            let clients = try XCTUnwrap(result["clients"] as? [ControlConnection.Object])
            XCTAssertEqual(clients.count, 1)
            return try XCTUnwrap(clients.first?["client_id"] as? String)
        }
        let remoteClient = try attachedClientID()
        fixture?.terminate()
        fixture?.waitUntilExit()
        waitFor { workspace.reconnectingHost?.id == host.id }
        let detectedOutage = ProcessInfo.processInfo.systemUptime
        XCTAssertNil(workspace.connectingHost)
        XCTAssertEqual(workspace.reconnectFailures, 0)
        XCTAssertEqual(workspace.currentSession, remoteSession)
        XCTAssertTrue(workspace.activePane === pane)
        var preserved = ""
        pane.surface?.forEachCell { _, _, cell, _, _, _, _ in preserved += cell }
        XCTAssertTrue(preserved.contains("SPOT_SSH_REMOTE_OUTPUT"))
        waitFor { workspace.reconnectFailures == 1 && workspace.connectingHost == nil }
        XCTAssertGreaterThanOrEqual(ProcessInfo.processInfo.systemUptime - detectedOutage, 0.9)
        XCTAssertNotNil(workspace.reconnectError)
        XCTAssertFalse(workspace.showsFullReconnect)
        XCTAssertEqual(workspace.reconnectingHost?.id, host.id)
        XCTAssertNil(workspace.remoteSignIn)
        XCTAssertEqual(try startFixture(port: endpoint.port)["hostKey"], key)
        waitFor { workspace.reconnectingHost == nil }
        XCTAssertEqual(workspace.reconnectFailures, 0)
        XCTAssertNil(workspace.reconnectError)
        XCTAssertEqual(workspace.currentSession, remoteSession)
        XCTAssertEqual(try attachedClientID(), remoteClient)
        XCTAssertNil(hosts.failures[host.id])
        let restoredPane = try XCTUnwrap(workspace.activePane)
        XCTAssertEqual(restoredPane.id, pane.id)
        workspace.terminal("write", pane: restoredPane.id, args: ["data": "printf '%s%s\\n' SPOT_SSH_ RESUMED_OUTPUT\n"])
        waitFor {
            var text = ""
            restoredPane.surface?.forEachCell { _, _, cell, _, _, _, _ in text += cell }
            return text.contains("SPOT_SSH_REMOTE_OUTPUT") && text.contains("SPOT_SSH_RESUMED_OUTPUT")
        }
        XCTAssertFalse(workspace.perform("client.host.remove", value: host.title))
        XCTAssertTrue(workspace.perform("client.host.disconnect", value: host.id.uuidString))
        waitFor { workspace.currentSession == localSession && workspace.currentRemoteHost == nil }
        XCTAssertNil(workspace.reconnectingHost)
        fixture?.terminate()
        fixture?.waitUntilExit()
        _ = try startFixture(port: endpoint.port, challengeOutcome: "reject")
        workspace.connectHost(host)
        waitFor { workspace.sshChallenge?.prompt == "Label:" && workspace.palette }
        workspace.answerSSHChallenge("fixture-label")
        waitFor { workspace.sshChallenge?.prompt == "Code:" }
        let rejectedChallenge = workspace.sshChallenge?.id
        workspace.answerSSHChallenge("fixture-code")
        waitFor { workspace.sshChallenge?.prompt == "Label:" && workspace.sshChallenge?.id != rejectedChallenge }
        XCTAssertNil(workspace.remoteSignIn)
        workspace.answerSSHChallenge(nil)
        waitFor { workspace.connectingHost == nil }

        fixture?.terminate()
        fixture?.waitUntilExit()
        _ = try startFixture(port: endpoint.port, challengeOutcome: "disconnect")
        workspace.connectHost(host)
        waitFor { workspace.sshChallenge?.prompt == "Label:" }
        workspace.answerSSHChallenge("fixture-label")
        waitFor { workspace.sshChallenge?.prompt == "Code:" }
        workspace.answerSSHChallenge("fixture-code")
        waitFor {
            if case .failed(_, "enter a code") = workspace.remoteSignIn { return true }
            return false
        }
        fixture?.terminate()
        fixture?.waitUntilExit()
        workspace.connectHost(host)
        waitFor {
            if case let .failed(_, message) = workspace.remoteSignIn { return message.contains("Connection refused") }
            return false
        }
        _ = try startFixture(port: endpoint.port, challengeOutcome: "accept")
        workspace.connectHost(host)
        waitFor { workspace.sshChallenge?.prompt == "Label:" }
        workspace.answerSSHChallenge("fixture-label")
        waitFor { workspace.sshChallenge?.prompt == "Code:" }
        workspace.answerSSHChallenge("fixture-code")
        waitFor { workspace.currentRemoteHost == host.id && workspace.sshChallenge == nil && !workspace.palette }
        let challengeSession = workspace.currentSession
        let challengePane = workspace.activePane?.id
        fixture?.terminate()
        fixture?.waitUntilExit()
        waitFor { workspace.reconnectingHost?.id == host.id }
        _ = try startFixture(port: endpoint.port, challengeOutcome: "accept")
        waitFor { workspace.sshChallengeNotice && !workspace.palette && workspace.sshChallenge?.prompt == "Label:" }
        let pending = workspace.sshChallenge?.id
        XCTAssertNotNil(pending)
        XCTAssertTrue(workspace.perform("client.notice.dismiss"))
        XCTAssertFalse(workspace.sshChallengeNotice)
        XCTAssertEqual(workspace.sshChallenge?.id, pending)
        workspace.showSSHChallenge()
        XCTAssertTrue(workspace.palette)
        XCTAssertEqual(workspace.sshChallenge?.id, pending)
        workspace.answerSSHChallenge("fixture-label")
        waitFor { workspace.sshChallenge?.prompt == "Code:" }
        workspace.answerSSHChallenge("fixture-code")
        waitFor { workspace.reconnectingHost == nil && workspace.sshChallenge == nil && !workspace.palette }
        XCTAssertEqual(workspace.currentSession, challengeSession)
        XCTAssertEqual(workspace.activePane?.id, challengePane)
        XCTAssertTrue(workspace.perform("client.host.switch"))
        XCTAssertTrue(workspace.choosingHost)
        XCTAssertTrue(workspace.palette)
        XCTAssertEqual(workspace.hostSwitchDestinations.map(\.id), ["local"])
        XCTAssertTrue(workspace.perform("client.palette.toggle"))
        XCTAssertFalse(workspace.choosingHost)
        XCTAssertTrue(workspace.perform("client.host.switch"))
        XCTAssertFalse(workspace.perform("client.host.switch", value: host.id.uuidString))
        XCTAssertTrue(workspace.perform("client.host.switch", value: "local"))
        XCTAssertFalse(workspace.choosingHost)
        waitFor { workspace.currentRemoteHost == nil }
        XCTAssertEqual(workspace.currentSession, localSession)
        XCTAssertEqual(workspace.hostSwitchDestinations.map(\.id), [host.id.uuidString])
        XCTAssertTrue(workspace.perform("client.host.switch", value: host.id.uuidString))
        waitFor { workspace.sshChallenge?.prompt == "Label:" }
        workspace.answerSSHChallenge(nil)
        waitFor { workspace.connectingHost == nil }
        XCTAssertTrue(workspace.perform("client.host.remove", value: host.title))
        XCTAssertTrue(hosts.hosts.isEmpty)
        XCTAssertTrue(RemoteHosts(defaults: defaults).hosts.isEmpty)
        creditPaletteEffects("client.host.disconnect", "client.host.remove")
    }

    @MainActor
    func testPaletteClosesOtherTabsAndPanesAndPastesIntoSurvivor() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 }
        let tab = try XCTUnwrap(workspace.tab?.id)
        XCTAssertTrue(workspace.perform("client.tab.close_others"))
        waitFor { workspace.tabs.map(\.id) == [tab] }
        workspace.split(.right)
        waitFor { workspace.tab?.tree.panes.count == 2 }
        let pane = try XCTUnwrap(workspace.activePane?.id)
        XCTAssertTrue(workspace.perform("pane.close_others"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [pane] }
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 640, height: 400),
                              styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        workspace.window = window
        defer { window.close() }
        window.orderFront(nil)
        let surface = try XCTUnwrap(workspace.activePane?.surface)
        try surface.append(Data("\u{1b}[?2004l".utf8))
        pasteboard.setString("printf '%s%s\\n' SPOT_ PASTE_MARKER\n", forType: .string)
        XCTAssertTrue(workspace.perform("pane.paste", pasteboard: pasteboard))
        window.endSheet(try XCTUnwrap(window.attachedSheet), returnCode: .alertSecondButtonReturn)
        waitFor {
            var text = ""
            workspace.activePane?.surface?.forEachCell { _, _, cell, _, _, _, _ in text += cell }
            return text.contains("SPOT_PASTE_MARKER")
        }
        workspace.newSession()
        waitFor { workspace.currentSession != session }
        workspace.switchSession(session)
        waitFor { workspace.currentSession == session }
        XCTAssertEqual(workspace.tabs.map(\.id), [tab])
        XCTAssertEqual(workspace.tab?.tree.panes.map(\.id), [pane])
        creditPaletteEffects("client.tab.close_others", "pane.close_others", "pane.paste")
    }

    @MainActor
    func testMuteAndUnreadAreScopedToTheTab() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.activePane == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let first = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(workspace.perform("client.tab.mute"))
        XCTAssertEqual(workspace.mutedTabs, [first])
        XCTAssertTrue(workspace.perform("client.tab.unread"))
        XCTAssertEqual(workspace.unreadTabs, [first])
        workspace.select(first)
        XCTAssertTrue(workspace.unreadTabs.isEmpty)
        XCTAssertTrue(workspace.perform("client.tab.mute"))
        XCTAssertTrue(workspace.mutedTabs.isEmpty)
    }

    func testCloseSessionReturnsToAnExistingSessionOrCreatesOne() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.currentSession != nil }
        let first = try XCTUnwrap(workspace.currentSession)
        workspace.newSession()
        waitFor { workspace.sessions.count == 2 && workspace.currentSession != first }
        let second = try XCTUnwrap(workspace.currentSession)
        XCTAssertTrue(workspace.perform("session.close"))
        waitFor { workspace.currentSession == first && workspace.sessions.map(\.id) == [first] }
        XCTAssertTrue(workspace.perform("session.close"))
        waitFor { workspace.currentSession != nil && workspace.currentSession != first && workspace.sessions.count == 1 }
        XCTAssertNotEqual(workspace.currentSession, second)
        XCTAssertNotNil(workspace.activePane)
    }

    func testNewWindowAttachesToTheSelectedSessionOnOriginalServer() throws {
        let bundle = try appBundle()
        let primary = Workspace(bundle: bundle)
        defer { primary.shutdown() }
        let additional = Workspace(bundle: bundle, remoteHosts: primary.remoteHosts)
        defer { additional.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), primary.failure == nil, additional.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(primary.failure)
            XCTAssertNil(additional.failure)
            XCTAssertTrue(predicate())
        }
        XCTAssertFalse(primary.supports("client.window.new"))
        XCTAssertFalse(primary.perform("client.window.new"))
        primary.start()
        waitFor { primary.currentSession != nil }
        let original = try XCTUnwrap(primary.currentSession)
        XCTAssertTrue(primary.perform("session.new"))
        waitFor { primary.currentSession != original && primary.sessions.count == 2 }
        let selected = try XCTUnwrap(primary.currentSession)
        XCTAssertFalse(primary.supports("client.window.new"))
        primary.openNewWindow = { additional.start(sharingLocalServerWith: primary) }
        defer { primary.openNewWindow = nil }
        XCTAssertTrue(primary.perform("client.window.new"))
        waitFor { additional.currentSession != nil && additional.sessions.count == 2 }
        XCTAssertEqual(primary.currentSession, selected)
        XCTAssertEqual(additional.currentSession, selected)
        XCTAssertTrue(additional.sessions.contains { $0.id == original })
        XCTAssertNotNil(additional.activePane)
        XCTAssertEqual(additional.activePane?.id, primary.activePane?.id)
        primary.refreshLocalServerStatus()
        additional.refreshLocalServerStatus()
        waitFor { primary.localServerStatus != nil && additional.localServerStatus != nil }
        XCTAssertEqual(primary.localServerStatus?.pid, additional.localServerStatus?.pid)
        creditPaletteEffects("client.window.new")
    }

    @MainActor
    func testWindowPaletteActionsDispatchToTheAttachedWindow() {
        class Window: NSWindow {
            var closeCount = 0
            var fullScreenCount = 0
            override func performClose(_ sender: Any?) { closeCount += 1 }
            override func toggleFullScreen(_ sender: Any?) { fullScreenCount += 1 }
        }
        let workspace = Workspace()
        let close = "client.window.close"
        let fullScreen = "client.window.fullscreen.toggle"
        XCTAssertFalse(workspace.perform(close))
        XCTAssertFalse(workspace.perform(fullScreen))
        let window = Window(contentRect: CGRect(x: 0, y: 0, width: 320, height: 200),
                            styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        workspace.window = window
        XCTAssertTrue(workspace.perform(fullScreen))
        XCTAssertTrue(workspace.perform(close))
        XCTAssertEqual(window.fullScreenCount, 1)
        XCTAssertEqual(window.closeCount, 1)
        creditPaletteEffects(close, fullScreen)
    }

    @MainActor
    func testTabMuteAndUnreadPaletteActionsToggleAndSetTheSelectedTab() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let mute = "client.tab.mute"
        let unread = "client.tab.unread"
        XCTAssertFalse(workspace.perform(mute))
        XCTAssertFalse(workspace.perform(unread))
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.tab == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let tab = try XCTUnwrap(workspace.tab?.id)
        XCTAssertTrue(workspace.perform(mute))
        XCTAssertTrue(workspace.mutedTabs.contains(tab))
        XCTAssertFalse(workspace.perform(mute, value: "invalid"))
        XCTAssertTrue(workspace.mutedTabs.contains(tab))
        XCTAssertTrue(workspace.perform(mute, value: "true"))
        XCTAssertTrue(workspace.mutedTabs.contains(tab))
        XCTAssertTrue(workspace.perform(mute, value: "false"))
        XCTAssertFalse(workspace.mutedTabs.contains(tab))
        XCTAssertTrue(workspace.perform(unread))
        XCTAssertTrue(workspace.unreadTabs.contains(tab))
        XCTAssertFalse(workspace.perform(unread, value: "invalid"))
        XCTAssertTrue(workspace.unreadTabs.contains(tab))
        XCTAssertTrue(workspace.perform(unread))
        XCTAssertFalse(workspace.unreadTabs.contains(tab))
        XCTAssertTrue(workspace.perform(unread, value: "true"))
        XCTAssertTrue(workspace.unreadTabs.contains(tab))
        XCTAssertTrue(workspace.perform(unread, value: "false"))
        XCTAssertFalse(workspace.unreadTabs.contains(tab))
        creditPaletteEffects(mute, unread)
    }

    @MainActor
    func testSessionReorderUpdatesAlreadyAttachedWorkspaces() throws {
        let bundle = try appBundle()
        let primary = Workspace(bundle: bundle)
        defer { primary.shutdown() }
        let additional = Workspace(bundle: bundle, remoteHosts: primary.remoteHosts)
        defer { additional.shutdown() }
        func waitFor(_ predicate: () -> Bool, line: UInt = #line) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), primary.failure == nil, additional.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(primary.failure, line: line)
            XCTAssertNil(additional.failure, line: line)
            XCTAssertTrue(predicate(), line: line)
        }
        primary.start()
        waitFor { primary.sessions.count == 1 }
        let first = try XCTUnwrap(primary.currentSession)
        primary.newSession()
        waitFor { primary.sessions.count == 2 }
        let second = try XCTUnwrap(primary.currentSession)
        additional.start(sharingLocalServerWith: primary)
        waitFor { additional.sessions.map(\.id) == [first, second] }
        primary.moveSession(second, to: 0)
        waitFor { primary.sessions.map(\.id) == [second, first] && additional.sessions.map(\.id) == [second, first] }
        additional.moveSession(first, to: 0)
        waitFor { primary.sessions.map(\.id) == [first, second] && additional.sessions.map(\.id) == [first, second] }
        XCTAssertEqual(primary.currentSession, second)
        XCTAssertEqual(additional.currentSession, second)
    }

    @MainActor
    func testQuickTerminalUsesAnIndependentSessionAndRetainsThePaneWhenHidden() throws {
        let primary = Workspace(bundle: try appBundle())
        defer { primary.shutdown() }
        let quickTerminal = QuickTerminal()
        var quickWorkspace: Workspace?
        primary.toggleQuickTerminal = {
            quickTerminal.toggle(primary: primary) { quickWorkspace = $0 }
        }
        defer {
            if quickWorkspace?.window?.isVisible == true { primary.perform("client.quick_terminal.toggle") }
            primary.toggleQuickTerminal = nil
            quickWorkspace?.shutdown()
        }
        XCTAssertTrue(primary.perform("client.quick_terminal.toggle"))
        let quick = try XCTUnwrap(quickWorkspace)
        let deadline = Date().addingTimeInterval(8)
        while (quick.activePane == nil || quick.window == nil), quick.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let session = try XCTUnwrap(quick.currentSession)
        let pane = try XCTUnwrap(quick.activePane)
        let panel = try XCTUnwrap(quick.window as? NSPanel)
        XCTAssertNotEqual(session, primary.currentSession)
        XCTAssertTrue(panel.isVisible)
        XCTAssertTrue(panel.styleMask.contains(.nonactivatingPanel))
        XCTAssertTrue(primary.perform("client.quick_terminal.toggle"))
        XCTAssertFalse(panel.isVisible)
        XCTAssertTrue(primary.perform("client.quick_terminal.toggle"))
        XCTAssertTrue(panel.isVisible)
        XCTAssertEqual(quick.currentSession, session)
        XCTAssertTrue(quick.activePane === pane)
    }

    @MainActor
    func testQuickTerminalUsesTheSelectedRemoteHostWithoutCreatingALocalSession() throws {
        let suite = "SpotQuickTerminalHost.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let hosts = RemoteHosts(defaults: defaults)
        var draft = RemoteHosts.Draft()
        draft.address = "ssh://127.0.0.1:1"
        draft.name = "Unavailable"
        try hosts.save(draft)
        let host = try XCTUnwrap(hosts.hosts.first)
        defaults.set(host.id.uuidString, forKey: QuickTerminal.hostKey)
        let primary = Workspace(remoteHosts: hosts)
        let quickTerminal = QuickTerminal(defaults: defaults)
        var quickWorkspace: Workspace?
        quickTerminal.toggle(primary: primary) { quickWorkspace = $0 }
        let quick = try XCTUnwrap(quickWorkspace)
        defer {
            quick.window?.orderOut(nil)
            quick.shutdown()
            primary.shutdown()
        }
        let deadline = Date().addingTimeInterval(8)
        while hosts.failures[host.id] == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertNotNil(hosts.failures[host.id])
        XCTAssertNil(quick.currentSession)
        XCTAssertNil(primary.currentSession)
        XCTAssertNil(QuickTerminal.selectedHost(host.id.uuidString, in: []))
    }

    @MainActor
    func testStartupCommandRunsInFreshTabSplitAndQuickTerminal() throws {
        let key = ShellStartupCommand.preferenceKey
        let previous = UserDefaults.standard.object(forKey: key)
        UserDefaults.standard.removeObject(forKey: key)
        defer { UserDefaults.standard.set(previous, forKey: key) }
        let folderKey = WorkspacePreference.defaultTerminalFolder
        let previousFolder = UserDefaults.standard.object(forKey: folderKey)
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false)
        defer {
            UserDefaults.standard.set(previousFolder, forKey: folderKey)
            try? FileManager.default.removeItem(at: folder)
        }
        let primary = Workspace(bundle: try appBundle())
        defer { primary.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertTrue(predicate(), primary.failure ?? "")
        }
        func showsStartup(_ pane: TerminalPane?) -> Bool {
            var output = ""
            pane?.surface?.forEachCell { _, _, text, _, _, _, _ in output += text }
            return output.contains("STARTUP grouped argument")
        }
        primary.start()
        waitFor { primary.activePane?.surface != nil }
        let original = try XCTUnwrap(primary.activePane)
        XCTAssertTrue(primary.perform("client.setting.terminal.shell.command",
            value: #"/bin/sh -c 'echo STARTUP "$1"; exec /bin/sh' spot "grouped argument""#))
        XCTAssertFalse(primary.perform("client.setting.terminal.shell.command", value: "/bin/sh 'invalid"))
        XCTAssertTrue(primary.perform("client.tab.new"))
        waitFor { primary.tabs.count == 2 && showsStartup(primary.activePane) }
        XCTAssertFalse(showsStartup(original))
        XCTAssertTrue(primary.perform("pane.split.right"))
        waitFor { primary.tab?.panes.count == 2 && showsStartup(primary.activePane) }

        let quickTerminal = QuickTerminal()
        XCTAssertTrue(primary.perform("client.setting.terminal.new_sessions.default_folder", value: folder.path))
        var quick: Workspace?
        quickTerminal.toggle(primary: primary) { quick = $0 }
        defer {
            if quick?.window?.isVisible == true { quickTerminal.toggle(primary: primary) { _ in } }
            quick?.shutdown()
        }
        waitFor { showsStartup(quick?.activePane) }
        let quickPane = try XCTUnwrap(quick?.activePane)
        quick?.terminal("write", pane: quickPane.id, args: ["data": "printf 'FOLDER_%s\\n' \"${PWD##*/}\"\r"])
        waitFor {
            var output = ""
            quickPane.surface?.forEachCell { _, _, text, _, _, _, _ in output += text }
            return output.contains("FOLDER_" + folder.lastPathComponent)
        }
    }

    func testNewTabAndSplitInheritTheSourceWorkingDirectory() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) throws {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            _ = try XCTUnwrap(predicate() ? true : nil)
        }
        func hasOutput(_ text: String, in pane: TerminalPane) -> Bool {
            var output = ""
            pane.surface?.forEachCell { _, _, cell, _, _, _, _ in output += cell }
            return output.contains(text)
        }
        let directory = FileManager.default.temporaryDirectory
            .appendingPathComponent(UUID().uuidString).resolvingSymlinksInPath()
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        workspace.start()
        try waitFor { workspace.activePane != nil }
        let original = try XCTUnwrap(workspace.activePane)
        workspace.terminal("write", pane: original.id, args: [
            "data": "cd '\(directory.path)' && printf 'SOURCE_%s\\n' \"${PWD##*/}\"\r"
        ])
        try waitFor { hasOutput("SOURCE_" + directory.lastPathComponent, in: original) }
        var source = original
        for action in ["client.tab.new", "pane.split.right"] {
            XCTAssertTrue(workspace.perform(action))
            try waitFor { workspace.activePane?.id != source.id }
            let pane = try XCTUnwrap(workspace.activePane)
            workspace.terminal("write", pane: pane.id, args: [
                "data": "printf 'INHERITED_%s\\n' \"${PWD##*/}\"\r"
            ])
            try waitFor { hasOutput("INHERITED_" + directory.lastPathComponent, in: pane) }
            source = pane
        }
    }

    func testShellStartupCommandParsesArgumentsWithoutShellExpansion() {
        XCTAssertEqual(ShellStartupCommand.arguments(#" /bin/zsh -l 'a b' "" c\ d '$HOME' "#),
                       ["/bin/zsh", "-l", "a b", "", "c d", "$HOME"])
        XCTAssertEqual(ShellStartupCommand.arguments(" \n "), [])
        XCTAssertNil(ShellStartupCommand.arguments("'' foo"))
        XCTAssertNil(ShellStartupCommand.arguments("echo \\"))
    }

    func testQuickTerminalShortcutPersistsPhysicalKeyAndPinUsesVisibleScreenBounds() throws {
        XCTAssertNil(QuickTerminalShortcut(keyCode: 17, flags: [.shift], chord: "shift+t"))
        let shortcut = try XCTUnwrap(QuickTerminalShortcut(keyCode: 17, flags: [.control, .option, .shift],
                                                          chord: "alt+ctrl+shift+t"))
        XCTAssertEqual(QuickTerminalShortcut.decode(try JSONEncoder().encode(shortcut)), shortcut)
        XCTAssertEqual(shortcut.keyCode, 17)
        let screen = CGRect(x: -400, y: 30, width: 1_000, height: 700)
        XCTAssertEqual(QuickTerminal.frame(in: screen, pin: "top"), CGRect(x: -400, y: 590, width: 1_000, height: 140))
        XCTAssertEqual(QuickTerminal.frame(in: screen, pin: "right"), CGRect(x: 400, y: 30, width: 200, height: 700))
    }

    func testWorkspaceClientLabelUsesServerValidation() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.currentSession == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertNotNil(workspace.currentSession)
        let assigned = expectation(description: "Client label set")
        let rejected = expectation(description: "Invalid client label rejected")
        workspace.setClientLabel("Studio") { result in
            if case let .failure(error) = result { XCTFail(error.localizedDescription) }
            assigned.fulfill()
        }
        workspace.setClientLabel(String(repeating: "x", count: 65)) { result in
            if case .success = result { XCTFail("Server accepted an invalid client label") }
            rejected.fulfill()
        }
        wait(for: [assigned, rejected], timeout: 5)
    }

    func testFloatedPaneRemainsUsableAndReopens() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        let paneID = try XCTUnwrap(workspace.activePane?.id)
        weak var pane = workspace.activePane
        XCTAssertTrue(workspace.perform("pane.float"))
        waitFor { workspace.tab?.floating.first?.tree.panes.first === pane }
        XCTAssertTrue(workspace.tab?.tree.panes.isEmpty == true)
        XCTAssertTrue(workspace.activePane === pane)
        XCTAssertFalse(workspace.supports("pane.float"))
        workspace.newSession()
        waitFor { workspace.currentSession != session }
        waitFor { pane == nil }
        workspace.switchSession(session)
        waitFor { workspace.currentSession == session }
        XCTAssertEqual(workspace.activePane?.id, paneID)
        XCTAssertEqual(workspace.tab?.floating.first?.tree.panes.map(\.id), [paneID])
    }

    @MainActor
    func testClosingLastTiledPaneDocksFloatingPane() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let tiled = try XCTUnwrap(workspace.activePane?.id)
        let session = try XCTUnwrap(workspace.currentSession)
        workspace.newFloatingPane()
        waitFor { workspace.tab?.floating.count == 1 }
        let layer = try XCTUnwrap(workspace.tab?.floating.first?.id)
        let bounds = try XCTUnwrap(workspace.tab?.floating.first?.bounds)
        let pane = try XCTUnwrap(workspace.tab?.floating.first?.tree.panes.first?.id)
        let moved = WorkspaceView.movedFloatingBounds(bounds, translation: CGSize(width: 1_000, height: -1_000),
                                                      in: CGSize(width: 800, height: 600))
        XCTAssertEqual(moved.minX, 1 - bounds.width)
        XCTAssertEqual(moved.minY, 0)
        workspace.moveFloatingLayer(layer, to: moved)
        workspace.newSession()
        waitFor { workspace.currentSession != session }
        workspace.switchSession(session)
        waitFor { workspace.currentSession == session }
        XCTAssertEqual(workspace.tab?.floating.first?.bounds, moved)
        workspace.focus(tiled)
        workspace.closePane()
        waitFor { workspace.tab?.tree.panes.first?.id == pane && workspace.tab?.floating.isEmpty == true }
        workspace.newSession()
        waitFor { workspace.currentSession != session }
        workspace.switchSession(session)
        waitFor { workspace.currentSession == session }
        XCTAssertEqual(workspace.tab?.tree.panes.map(\.id), [pane])
        XCTAssertEqual(workspace.tab?.floating.count, 0)
    }

    @MainActor
    func testPaletteCreatesAndTogglesMultipleFloatingPanes() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }

        XCTAssertFalse(workspace.supports("pane.new_floating"))
        workspace.start()
        waitFor { workspace.activePane != nil }
        let tiled = try XCTUnwrap(workspace.activePane)
        let tabID = try XCTUnwrap(workspace.selection)

        for count in 1...2 {
            XCTAssertTrue(workspace.perform("pane.new_floating"))
            waitFor { workspace.tab?.floating.count == count }
            XCTAssertEqual(workspace.selection, tabID)
            XCTAssertTrue(workspace.tab?.tree.panes.first === tiled)
            XCTAssertEqual(workspace.activePane?.id, workspace.tab?.floating.last?.tree.panes.first?.id)
        }
        let layers = try XCTUnwrap(workspace.tab).floating
        XCTAssertEqual(Set(layers.flatMap { $0.tree.panes.map(\.id) }).count, 2)

        XCTAssertTrue(workspace.perform("pane.minimize_all_floating"))
        waitFor { workspace.tab?.floating.filter(\.minimized).count == 2 }
        XCTAssertTrue(workspace.activePane === tiled)
        XCTAssertTrue(workspace.perform("pane.minimize_all_floating"))
        waitFor { workspace.tab?.floating.filter { !$0.minimized }.count == 2 }
        XCTAssertEqual(workspace.tab?.floating.map(\.id), layers.map(\.id))
        for (restored, original) in zip(try XCTUnwrap(workspace.tab).floating, layers) {
            XCTAssertTrue(restored.tree.panes.first === original.tree.panes.first)
        }
    }

    @MainActor
    func testMinimizedFloatingPaneKeepsItsShellAndRestoresAfterReattaching() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        let pane = try XCTUnwrap(workspace.activePane?.id)
        workspace.terminal("write", pane: pane, args: ["data": "export SPOT_FLOAT_MARKER=still-here\r"])
        XCTAssertTrue(workspace.perform("pane.float"))
        waitFor { workspace.tab?.floating.count == 1 }
        let layer = try XCTUnwrap(workspace.tab?.floating.first?.id)
        XCTAssertTrue(workspace.perform("pane.minimize_floating"))
        waitFor { workspace.tab?.floating.first?.minimized == true }
        XCTAssertNil(workspace.activePane)
        workspace.newSession()
        waitFor { workspace.currentSession != session }
        workspace.switchSession(session)
        waitFor { workspace.currentSession == session }
        XCTAssertTrue(workspace.tab?.floating.first?.minimized == true)
        workspace.setFloatingLayers([layer], minimized: false, focus: true)
        waitFor { workspace.activePane?.id == pane }
        workspace.terminal("write", pane: pane, args: ["data": "printf 'RESTORED-%s\\n' \"$SPOT_FLOAT_MARKER\"\r"])
        waitFor {
            var text = ""
            workspace.activePane?.surface?.forEachCell { _, _, cell, _, _, _, _ in text += cell }
            return text.contains("RESTORED-still-here")
        }
        XCTAssertTrue(workspace.perform("pane.minimize_all_floating"))
        waitFor { workspace.tab?.floating.first?.minimized == true }
        XCTAssertTrue(workspace.perform("pane.minimize_all_floating"))
        waitFor { workspace.tab?.floating.first?.minimized == false }
    }

    func testClosingZoomedSplitRestoresOriginalPaneAndAllowsAnotherSplit() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let original = try XCTUnwrap(workspace.activePane)
        workspace.terminal("write", pane: original.id, args: ["data": "printf '%s\\n' ORIGINAL-PANE\r"])
        func hasOriginalOutput() -> Bool {
            var output = ""
            original.surface?.forEachCell { _, _, cell, _, _, _, _ in output += cell }
            return output.contains("ORIGINAL-PANE")
        }
        waitFor(hasOriginalOutput)
        XCTAssertTrue(workspace.perform("pane.split.right"))
        waitFor { workspace.tab?.panes.count == 2 }
        let right = try XCTUnwrap(workspace.activePane)
        XCTAssertNotEqual(right.id, original.id)
        XCTAssertTrue(workspace.perform("pane.zoom"))
        XCTAssertTrue(workspace.zoom)
        XCTAssertTrue(workspace.perform("pane.close"))
        XCTAssertFalse(workspace.zoom)
        XCTAssertTrue(workspace.activePane === original)
        XCTAssertTrue(hasOriginalOutput())
        XCTAssertTrue(workspace.perform("pane.split.right"))
        waitFor { workspace.tab?.panes.count == 2 }
        XCTAssertFalse(workspace.zoom)
        XCTAssertNotEqual(workspace.activePane?.id, right.id)
    }

    func testUndoCloseRestoresPaneTabAndSession() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        let action = try XCTUnwrap(ActionCatalog.actions.first { $0.id == "session.undo_close" })
        for query in ["Undo Close", "reopen last pane", "reopen last tab"] {
            XCTAssertTrue(action.matches(query.split(separator: " ")))
            XCTAssertTrue("\(action.title) \(action.searchAliases)".localizedCaseInsensitiveContains(query))
        }
        XCTAssertTrue(ActionCatalog.byAction[action.id]?.contains { $0.chord == "cmd+shift+t" } == true)
        workspace.start()
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        let original = try XCTUnwrap(workspace.activePane)
        XCTAssertTrue(workspace.perform("pane.split.right"))
        waitFor { workspace.tab?.panes.count == 2 }
        let split = try XCTUnwrap(workspace.activePane?.id)
        workspace.terminal("write", pane: split, args: ["data": "export SPOT_UNDO_MARKER=keptalive\r"])
        XCTAssertTrue(workspace.perform("pane.close"))
        XCTAssertTrue(workspace.perform(action.id, chord: "cmd+shift+t"))
        waitFor { workspace.tab?.panes.contains { $0.id == split } == true }
        XCTAssertTrue(workspace.tab?.panes.contains { $0 === original } == true)
        workspace.terminal("write", pane: split, args: ["data": "printf 'UNDO_%s\\n' \"$SPOT_UNDO_MARKER\"\r"])
        waitFor {
            var output = ""
            workspace.tab?.panes.first { $0.id == split }?.surface?.forEachCell { _, _, cell, _, _, _, _ in
                output += cell
            }
            return output.contains("UNDO_keptalive")
        }

        XCTAssertTrue(workspace.perform("client.tab.new"))
        waitFor { workspace.tabs.count == 2 }
        let tab = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(workspace.perform("client.tab.close"))
        XCTAssertTrue(workspace.perform(action.id))
        waitFor { workspace.selection == tab && workspace.tabs.count == 2 }

        XCTAssertTrue(workspace.perform("session.close"))
        waitFor { workspace.currentSession != nil && workspace.currentSession != session }
        XCTAssertTrue(workspace.perform(action.id))
        waitFor { workspace.currentSession == session && workspace.tabs.count == 2 }

        XCTAssertTrue(workspace.perform(action.id))
        waitFor { workspace.terminalNotice?.title == "End of undo history" }
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.tabs.count, 2)
    }

    func testTwoSecondUndoCloseRestoresImmediatelyButExpiresAfterTheHold() throws {
        let suite = UUID().uuidString
        let preferences = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        preferences.set(2, forKey: WorkspacePreference.undoCloseSeconds)
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 }
        let tab = try XCTUnwrap(workspace.selection)
        workspace.closeTab(tab, preferences: preferences)
        workspace.undoClose()
        waitFor { workspace.tabs.count == 2 && workspace.selection == tab }
        workspace.closeTab(tab, preferences: preferences)
        RunLoop.main.run(until: Date().addingTimeInterval(3.2))
        workspace.undoClose()
        waitFor { workspace.terminalNotice?.title == "End of undo history" }
        XCTAssertEqual(workspace.tabs.count, 1)
        XCTAssertNotEqual(workspace.selection, tab)
    }

    func testKeepingSessionAfterLastPaneClosesAllowsNewTab() throws {
        let suite = UUID().uuidString
        let preferences = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        preferences.set("keepSession", forKey: WorkspacePreference.lastTabCloseBehavior)
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        workspace.newSession(label: "Retained workspace")
        waitFor { workspace.activePane != nil && workspace.sessions.contains {
            $0.id == workspace.currentSession && $0.label == "Retained workspace"
        } }
        let session = try XCTUnwrap(workspace.currentSession)
        let original = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(workspace.perform("pane.close", preferences: preferences))
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertNil(workspace.selection)
        XCTAssertTrue(workspace.tabs.isEmpty)
        XCTAssertEqual(workspace.emptySessionTitle, "Retained workspace")
        XCTAssertTrue(workspace.perform("client.tab.new"))
        waitFor { workspace.activePane != nil }
        XCTAssertEqual(workspace.currentSession, session)
        XCTAssertEqual(workspace.tabs.count, 1)
        XCTAssertNil(workspace.emptySessionTitle)
        XCTAssertNotEqual(workspace.selection, original)
    }

    func testPaletteTabOrderPaneFocusAndZoom() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let first = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(workspace.perform("client.tab.new"))
        waitFor { workspace.tabs.count == 2 }
        let second = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(workspace.perform("client.tab.previous"))
        XCTAssertEqual(workspace.selection, first)
        XCTAssertTrue(workspace.perform("client.tab.next"))
        XCTAssertEqual(workspace.selection, second)
        XCTAssertTrue(workspace.perform("client.tab.move.backward"))
        XCTAssertEqual(workspace.tabs.map(\.id), [second, first])
        XCTAssertTrue(workspace.perform("client.tab.move.forward"))
        XCTAssertEqual(workspace.tabs.map(\.id), [first, second])
        XCTAssertFalse(workspace.perform("client.tab.goto", value: "3"))
        XCTAssertTrue(workspace.perform("client.tab.goto", value: "1"))
        XCTAssertEqual(workspace.selection, first)
        XCTAssertTrue(workspace.perform("client.tab.goto", value: "-1"))
        XCTAssertEqual(workspace.selection, second)
        creditPaletteEffects("client.tab.goto")
        XCTAssertTrue(workspace.perform("client.tab.move", value: "backward"))
        XCTAssertEqual(workspace.tabs.map(\.id), [second, first])
        XCTAssertTrue(workspace.perform("client.tab.move", value: "forward"))
        XCTAssertEqual(workspace.tabs.map(\.id), [first, second])
        creditPaletteEffects("client.tab.move")
        let focusRequest = workspace.tabFilterFocus
        XCTAssertFalse(workspace.sidebar)
        XCTAssertTrue(workspace.perform("client.sidebar.filter.focus"))
        XCTAssertTrue(workspace.sidebar)
        XCTAssertNotEqual(workspace.tabFilterFocus, focusRequest)
        workspace.tabFilter = "does not match"
        XCTAssertTrue(workspace.sidebarTabs.isEmpty)
        workspace.tabFilter = ""
        XCTAssertEqual(workspace.sidebarTabs.map(\.id), [first, second])
        creditPaletteEffects("client.sidebar.filter.focus")
        let original = try XCTUnwrap(workspace.activePane?.id)
        XCTAssertTrue(workspace.perform("pane.view_activity"))
        XCTAssertTrue(workspace.activityVisible)
        XCTAssertEqual(workspace.activityPane, original)
        creditPaletteEffects("pane.view_activity")
        for (direction, opposite) in [("right", "left"), ("left", "right"), ("up", "down"), ("down", "up")] {
            XCTAssertTrue(workspace.perform("pane.split.\(direction)"))
            waitFor { workspace.tab?.tree.panes.count == 2 }
            let new = try XCTUnwrap(workspace.activePane?.id)
            XCTAssertNotEqual(original, new)
            XCTAssertTrue(workspace.perform("pane.focus.\(opposite)"))
            XCTAssertEqual(workspace.activePane?.id, original)
            XCTAssertTrue(workspace.perform("pane.focus.\(direction)"))
            XCTAssertEqual(workspace.activePane?.id, new)
            XCTAssertTrue(workspace.perform("pane.focus_next"))
            XCTAssertEqual(workspace.activePane?.id, original)
            XCTAssertTrue(workspace.perform("pane.focus_previous"))
            XCTAssertEqual(workspace.activePane?.id, new)
            XCTAssertTrue(workspace.perform("pane.zoom"))
            XCTAssertTrue(workspace.zoom)
            XCTAssertTrue(workspace.perform("pane.zoom"))
            XCTAssertFalse(workspace.zoom)
            XCTAssertTrue(workspace.perform("pane.close"))
            waitFor { workspace.tab?.tree.panes.map(\.id) == [original] }
            creditPaletteEffects("pane.split.\(direction)", "pane.focus.\(direction)", "pane.focus.\(opposite)")
        }
        XCTAssertTrue(workspace.perform("pane.split.right"))
        waitFor { workspace.tab?.tree.panes.count == 2 }
        XCTAssertTrue(workspace.perform("client.close"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [original] }
        creditPaletteEffects("client.close")
        XCTAssertTrue(workspace.perform("client.tab.close"))
        waitFor { workspace.tabs.map(\.id) == [first] }
        creditPaletteEffects("client.tab.new", "client.tab.previous", "client.tab.next", "client.tab.move.backward",
                             "client.tab.move.forward", "pane.focus_next", "pane.focus_previous", "pane.zoom",
                             "pane.close", "client.tab.close")
    }

    @MainActor
    func testPalettePanePlacementChangesPrivateServerLayout() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        let original = try XCTUnwrap(workspace.activePane?.id)
        XCTAssertEqual(workspace.activePane?.resized(["columns": 80, "rows": 48, "cell_width_px": 8, "cell_height_px": 16]), true)
        XCTAssertTrue(workspace.perform("pane.split.auto"))
        waitFor { workspace.tab?.tree.panes.count == 2 }
        let vertical = try XCTUnwrap(workspace.tab?.tree.positions()[original])
        XCTAssertEqual(vertical.height, 0.5)
        XCTAssertEqual(vertical.width, 1)
        XCTAssertTrue(workspace.perform("pane.close"))
        waitFor { workspace.tab?.tree.panes.count == 1 }
        creditPaletteEffects("pane.split.auto")

        XCTAssertTrue(workspace.perform("pane.split", value: "left"))
        waitFor { workspace.tab?.tree.panes.count == 2 }
        let mover = try XCTUnwrap(workspace.activePane?.id)
        XCTAssertEqual(workspace.tab?.tree.panes.map(\.id), [mover, original])
        XCTAssertTrue(workspace.perform("pane.focus", value: "left"))
        XCTAssertEqual(workspace.activePane?.id, original)
        XCTAssertTrue(workspace.perform("pane.focus", value: "left"))
        XCTAssertEqual(workspace.activePane?.id, mover)
        XCTAssertTrue(workspace.perform("pane.move", value: "right"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [original, mover] }
        XCTAssertTrue(workspace.perform("pane.move.left"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [mover, original] }
        XCTAssertTrue(workspace.perform("pane.move.right"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [original, mover] }
        XCTAssertTrue(workspace.perform("pane.close"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [original] }
        creditPaletteEffects("pane.split", "pane.focus", "pane.move", "pane.move.left", "pane.move.right")

        XCTAssertTrue(workspace.perform("pane.split.up"))
        waitFor { workspace.tab?.tree.panes.count == 2 }
        let above = try XCTUnwrap(workspace.activePane?.id)
        XCTAssertTrue(workspace.perform("pane.move.down"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [original, above] }
        XCTAssertTrue(workspace.perform("pane.move.up"))
        waitFor { workspace.tab?.tree.panes.map(\.id) == [above, original] }
        XCTAssertTrue(workspace.perform("session.new"))
        waitFor { workspace.currentSession != session }
        workspace.switchSession(session)
        waitFor { workspace.currentSession == session }
        XCTAssertEqual(workspace.tab?.tree.panes.map(\.id), [above, original])
        XCTAssertEqual(workspace.tab?.tree.positions()[above]?.height, 0.5)
        creditPaletteEffects("pane.move.down", "pane.move.up")
    }

    @MainActor
    func testPaletteSettingActionsChangePersistedPreferences() throws {
        let suite = "SpotTests.Palette.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        func perform(_ action: String) {
            workspace.palette = true
            XCTAssertTrue(workspace.perform(action, preferences: defaults))
            XCTAssertFalse(workspace.palette)
            creditPaletteEffects(action)
        }
        for (action, key, initial) in [
            ("client.setting.notifications.activity.system_notifications", NotificationPreference.activityAlerts, true),
            ("client.setting.notifications.activity.dock_badge", NotificationPreference.badge, true),
            ("client.setting.notifications.activity.sounds", NotificationPreference.sound, true),
            ("client.setting.notifications.macos.terminal_notifications", NotificationPreference.terminalAlerts, true),
            ("client.setting.notifications.activity.tab_activity", WorkspacePreference.showsTabActivity, true),
            ("client.setting.notifications.activity.idle_in_activity", WorkspacePreference.showsIdleActivity, true),
            ("client.setting.interface.pane_padding.program_background", WorkspacePreference.tintsPanesWithProgramBackground, true),
            ("client.setting.interface.tab_behavior.fill", WorkspacePreference.fillTabs, false),
            ("client.setting.interface.active_panes.active_border", WorkspacePreference.paneBorder, false),
            ("client.setting.interface.splits_focus.autobalance", "Workspace.balancesSplitsOnCreation", true),
            ("client.setting.themes.light.extended_palette", "Workspace.lightUsesExtendedThemePalette", true),
            ("client.setting.themes.dark.extended_palette", "Workspace.darkUsesExtendedThemePalette", true),
            ("client.setting.terminal.colors.display_p3", WorkspacePreference.terminalDisplayP3, false),
            ("client.setting.terminal.colors.contrast", WorkspacePreference.terminalMinimumContrast, true),
            ("client.setting.terminal.colors.palette", WorkspacePreference.terminalForceThemePalette, false),
            ("client.setting.interface.splits_focus.focus_follows_mouse", WorkspacePreference.focusFollowsMouse, false),
            ("client.setting.terminal.advanced_fonts.ligatures", WorkspacePreference.terminalLigatures, true),
            ("client.setting.terminal.advanced_fonts.smoothing", WorkspacePreference.terminalSmoothing, false),
            ("client.setting.terminal.cursor.force", TerminalCursorShape.forcePreferenceKey, false),
            ("client.setting.terminal.keyboard.sequence_hints", WorkspacePreference.keySequenceHints, true),
            ("client.setting.terminal.scrolling.smooth", WorkspacePreference.smoothTerminalScrolling, false),
            ("client.setting.terminal.resizing.smooth", WorkspacePreference.smoothTerminalResizing, true),
            ("client.setting.terminal.selection.copy_on_select", WorkspacePreference.terminalCopyOnSelection, false),
            ("client.setting.terminal.selection.play_animation_on_copy", WorkspacePreference.terminalAnimateCopy, true),
            ("client.setting.terminal.selection.corners", WorkspacePreference.terminalRoundSelection, true),
            ("client.setting.terminal.path_browser.recent_paths", WorkspacePreference.recentTerminalPaths, true),
            ("client.setting.developer.mode.enabled", "rex.developer-mode-enabled", false)
        ] {
            XCTAssertNil(defaults.object(forKey: key))
            perform(action)
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, !initial, action)
            perform(action)
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, initial, action)
        }
        let terminalNotifications = "client.setting.notifications.macos.terminal_notifications"
        XCTAssertTrue(workspace.perform(terminalNotifications, value: "false", preferences: defaults))
        XCTAssertFalse(defaults.bool(forKey: NotificationPreference.terminalAlerts))
        XCTAssertFalse(workspace.perform(terminalNotifications, value: "invalid", preferences: defaults))
        XCTAssertFalse(defaults.bool(forKey: NotificationPreference.terminalAlerts))
        XCTAssertTrue(workspace.perform(terminalNotifications, value: "true", preferences: defaults))
        XCTAssertTrue(defaults.bool(forKey: NotificationPreference.terminalAlerts))
        let placement = "client.setting.notifications.overview.position"
        perform(placement)
        XCTAssertEqual(defaults.string(forKey: NotificationPreference.position), NoticePosition.bottomLeft.rawValue)
        XCTAssertTrue(workspace.perform(placement, value: "bottom_right", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: NotificationPreference.position), NoticePosition.bottomRight.rawValue)
        XCTAssertFalse(workspace.perform(placement, value: "middle", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: NotificationPreference.position), NoticePosition.bottomRight.rawValue)
        perform(placement)
        XCTAssertEqual(defaults.string(forKey: NotificationPreference.position), NoticePosition.topLeft.rawValue)
        for (action, key, values) in [
            ("client.setting.interface.appearance.scheme", "Workspace.appearance", ["light", "dark", "system"]),
            ("client.setting.interface.appearance.style", WorkspacePreference.interfaceStyle, ["blendTheme", ""]),
            ("client.setting.interface.appearance.tint", WorkspacePreference.interfaceStyle, ["modern", "blendTheme"]),
            ("client.setting.interface.toolbar.auto_hide_toolbar", WorkspacePreference.toolbarBehavior, ["onHover", ""]),
            ("client.setting.interface.tab_closing.last_tab", WorkspacePreference.lastTabCloseBehavior, ["keepSession", ""]),
            ("client.setting.interface.tabs.color", WorkspacePreference.tabIconColor, ["never", ""]),
            ("client.setting.interface.tabs.shell_icon_theme", WorkspacePreference.shellIconTheme, ["themed", ""]),
            ("client.setting.interface.panes.density", WorkspacePreference.paneDensity, ["compact", "comfortable"]),
            ("client.setting.interface.pane_padding.color", WorkspacePreference.terminalPaddingColor, ["extend-always", ""]),
            ("client.setting.terminal.cursor.style", TerminalCursorShape.preferenceKey, ["bar", "underline", "block"])
        ] {
            for value in values {
                perform(action)
                XCTAssertEqual(defaults.string(forKey: key), value, action)
            }
        }
        for (bold, italic) in [(true, false), (false, true), (false, false), (true, true)] {
            perform("client.setting.terminal.advanced_fonts.bold_italic")
            XCTAssertEqual(defaults.object(forKey: WorkspacePreference.terminalBold) as? Bool, bold)
            XCTAssertEqual(defaults.object(forKey: WorkspacePreference.terminalItalic) as? Bool, italic)
        }
        perform("client.setting.terminal.cursor.shaders")
        XCTAssertTrue(defaults.bool(forKey: WorkspacePreference.cursorShadersEnabled))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.cursorShader), "comet")
        perform("client.setting.interface.panes.headers")
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.paneHeaderVisibility), "onHover")
        XCTAssertFalse(defaults.bool(forKey: WorkspacePreference.showsPaneHeaders))
        perform("client.setting.interface.panes.headers")
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.paneHeaderVisibility), "")
        XCTAssertTrue(defaults.bool(forKey: WorkspacePreference.showsPaneHeaders))
        perform("client.setting.terminal.cursor.shaders")
        XCTAssertFalse(defaults.bool(forKey: WorkspacePreference.cursorShadersEnabled))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.cursorShader), "comet")
    }

    @MainActor
    func testPaletteSelectsTerminalAndWorkspacePreferences() throws {
        let suite = "SpotTests.Palette.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let cases = [
            ("client.setting.interface.toolbar.layout", WorkspacePreference.toolbarPlacement,
             ["above", "left", "right", "below"], ["above", "left", "right", "below"]),
            ("client.setting.terminal.keyboard.option", TerminalOptionKey.preferenceKey,
             ["automatic", "composes_characters", "sends_alt", "left_sends_alt", "right_sends_alt"],
             ["automatic", "composes-characters", "sends-alt", "left-sends-alt", "right-sends-alt"]),
            ("client.setting.interface.animation.style", WorkspacePreference.animationStyle,
             ["snappy", "natural", "off"], ["snappy", "natural", "off"])
        ]
        for (action, key, values, stored) in cases {
            if action == "client.setting.interface.animation.style", NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
                XCTAssertFalse(workspace.perform(action, value: "natural", preferences: defaults))
                XCTAssertNil(defaults.object(forKey: key))
                continue
            }
            for (value, expected) in zip(values, stored) {
                XCTAssertTrue(workspace.perform(action, value: value, preferences: defaults), action)
                XCTAssertEqual(defaults.string(forKey: key), expected, action)
            }
            XCTAssertFalse(workspace.perform(action, value: "unsupported", preferences: defaults), action)
            XCTAssertEqual(defaults.string(forKey: key), stored.last, action)
            XCTAssertTrue(workspace.perform(action, preferences: defaults), action)
            XCTAssertEqual(defaults.string(forKey: key), stored.first, action)
            creditPaletteEffects(action)
        }
        let fontAction = "client.setting.terminal.typography.font"
        XCTAssertTrue(workspace.perform(fontAction, value: " Menlo ", preferences: defaults))
        let fontName = try XCTUnwrap(defaults.string(forKey: WorkspacePreference.terminalFontName))
        XCTAssertEqual(TerminalFontOptions(fontName: fontName).font(size: 12).familyName, "Menlo")
        XCTAssertFalse(workspace.perform(fontAction, value: "Not an installed Spot test font", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.terminalFontName), fontName)
        creditPaletteEffects(fontAction)
    }

    @MainActor
    func testPaletteSelectionColorsLinksDefaultFolderAndBoldColors() throws {
        let suite = "SpotTests.TerminalPreferences.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        for (action, key, choices, values) in [
            ("client.setting.terminal.selection.foreground", WorkspacePreference.terminalSelectionForeground,
             ["Theme", "Cell Foreground", "Cell Background"], ["theme", "cell_foreground", "cell_background"]),
            ("client.setting.terminal.selection.background", WorkspacePreference.terminalSelectionBackground,
             ["Theme", "Cell Foreground", "Cell Background"], ["theme", "cell_foreground", "cell_background"]),
            ("client.setting.terminal.links.custom_schemes", TerminalPermission.openLinksKey,
             ["Ask", "Allow", "Deny"], ["ask", "always", "never"])
        ] {
            for choice in choices.dropFirst() + choices.prefix(1) {
                XCTAssertTrue(workspace.perform(action, preferences: defaults), action)
                XCTAssertEqual(defaults.string(forKey: key), choice)
            }
            for (value, choice) in zip(values, choices) {
                XCTAssertTrue(workspace.perform(action, value: value, preferences: defaults), action)
                XCTAssertEqual(defaults.string(forKey: key), choice)
            }
            XCTAssertFalse(workspace.perform(action, value: "unsupported", preferences: defaults), action)
            XCTAssertEqual(defaults.string(forKey: key), choices.last)
            creditPaletteEffects(action)
        }
        for (action, key) in [
            ("keyboard.sequence_hints", WorkspacePreference.keySequenceHints),
            ("scrolling.smooth", WorkspacePreference.smoothTerminalScrolling),
            ("resizing.smooth", WorkspacePreference.smoothTerminalResizing),
            ("selection.copy_on_select", WorkspacePreference.terminalCopyOnSelection),
            ("selection.play_animation_on_copy", WorkspacePreference.terminalAnimateCopy),
            ("selection.corners", WorkspacePreference.terminalRoundSelection),
            ("path_browser.recent_paths", WorkspacePreference.recentTerminalPaths)
        ] {
            let id = "client.setting.terminal.\(action)"
            XCTAssertTrue(workspace.perform(id, value: "true", preferences: defaults), id)
            XCTAssertTrue(defaults.bool(forKey: key))
            XCTAssertFalse(workspace.perform(id, value: "unsupported", preferences: defaults), id)
            XCTAssertTrue(defaults.bool(forKey: key))
            XCTAssertTrue(workspace.perform(id, value: "false", preferences: defaults), id)
            XCTAssertFalse(defaults.bool(forKey: key))
        }
        let folder = "client.setting.terminal.new_sessions.default_folder"
        XCTAssertFalse(workspace.perform(folder, preferences: defaults))
        XCTAssertTrue(workspace.perform(folder, value: "/Users/Shared/Project Space", preferences: defaults))
        XCTAssertFalse(workspace.perform(folder, value: "relative/path", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.defaultTerminalFolder), "/Users/Shared/Project Space")
        XCTAssertTrue(workspace.perform(folder, value: "", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.defaultTerminalFolder), "")
        creditPaletteEffects(folder)

        let bold = "client.setting.terminal.colors.bold_bright"
        let key = TerminalBoldBrightMode.preferenceKey
        defaults.set(true, forKey: TerminalBoldBrightMode.legacyPreferenceKey)
        XCTAssertTrue(workspace.perform(bold, preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: key), "light_themes")
        for (value, light, dark) in [
            ("off", false, false), ("always", true, true),
            ("light_themes", true, false), ("dark_themes", false, true)
        ] {
            XCTAssertTrue(workspace.perform(bold, value: value, preferences: defaults))
            let mode = try XCTUnwrap(defaults.string(forKey: key).flatMap(TerminalBoldBrightMode.init(rawValue:)))
            XCTAssertEqual(mode.isEnabled(dark: false), light)
            XCTAssertEqual(mode.isEnabled(dark: true), dark)
        }
        XCTAssertFalse(workspace.perform(bold, value: "unsupported", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: key), "dark_themes")
        XCTAssertTrue(workspace.perform(bold, preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: key), "off")
        creditPaletteEffects(bold)
    }

    @MainActor
    func testTerminalFontStyleSelectsAnInstalledFaceOfTheCurrentFamily() throws {
        let suite = "SpotTests.FontStyle.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let action = "client.setting.terminal.typography.style"
        defaults.set(true, forKey: WorkspacePreference.terminalBaseItalic)
        XCTAssertTrue(workspace.perform(action, value: " Bold ", preferences: defaults))
        let face = try XCTUnwrap(defaults.string(forKey: WorkspacePreference.terminalFontName))
        XCTAssertEqual(face, "Menlo-Bold")
        XCTAssertEqual(TerminalFontOptions(fontName: face).font(size: 12).fontName, face)
        XCTAssertFalse(defaults.bool(forKey: WorkspacePreference.terminalBaseItalic))
        XCTAssertEqual(TerminalFontOptions.faceWeight(of: TerminalFontOptions(fontName: face).font(size: 12)), 700)
        XCTAssertFalse(workspace.perform(action, value: "Helvetica-Bold", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.terminalFontName), face)
        XCTAssertTrue(workspace.perform(action, value: "Regular", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.terminalFontName), "Menlo-Regular")
        creditPaletteEffects(action)
    }

    @MainActor
    func testTerminalFontSizeActionsReachRexMaximum() throws {
        let suite = "SpotTests.FontSize.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let action = "client.setting.terminal.typography.size"
        for value in ["64", "65"] {
            XCTAssertTrue(workspace.perform(action, value: value, preferences: defaults))
            XCTAssertEqual(defaults.double(forKey: "Workspace.terminalFontPointSize"), 64)
        }
        XCTAssertTrue(workspace.perform(action, value: "decrease 2", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: "Workspace.terminalFontPointSize"), 62)
        XCTAssertTrue(workspace.perform(action, value: "reset", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: "Workspace.terminalFontPointSize"))
        XCTAssertTrue(workspace.perform(action, value: "increase 1", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: "Workspace.terminalFontPointSize"), 13)
        workspace.fontSize = 63
        XCTAssertTrue(workspace.perform("client.font.increase"))
        XCTAssertEqual(workspace.fontSize, 64)
        XCTAssertTrue(workspace.perform("client.font.increase"))
        XCTAssertEqual(workspace.fontSize, 64)
    }

    @MainActor
    func testTerminalLineHeightPaletteUsesSettingsUnitsAndSteps() throws {
        let suite = "SpotTests.LineHeight.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let action = "client.setting.terminal.typography.line_height"
        let key = WorkspacePreference.terminalLineHeight
        for (value, expected) in [("increase 1", 105.0), ("25", 125.0), ("decrease 2", 115.0),
                                  ("999", 175.0), ("decrease 20", 100.0)] {
            XCTAssertTrue(workspace.perform(action, value: value, preferences: defaults))
            XCTAssertEqual(defaults.double(forKey: key), expected)
        }
        XCTAssertFalse(workspace.perform(action, value: "increase -1", preferences: defaults))
        XCTAssertTrue(workspace.perform(action, value: "reset", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: key))
        creditPaletteEffects(action)
    }

    @MainActor
    func testDefaultShortcutsDispatchWindowPaletteAndSidebarActions() throws {
        final class Window: NSWindow {
            var closes = 0
            var fullscreenToggles = 0
            override func performClose(_ sender: Any?) { closes += 1 }
            override func toggleFullScreen(_ sender: Any?) { fullscreenToggles += 1 }
        }
        let suite = "SpotTests.ShortcutDispatch.\(UUID())"
        let preferences = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        func press(_ text: String, code: UInt16, flags: NSEvent.ModifierFlags) throws -> Bool {
            let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags,
                timestamp: 0, windowNumber: 0, context: nil, characters: text,
                charactersIgnoringModifiers: text, isARepeat: false, keyCode: code))
            return workspace.performShortcut(event, preferences: preferences)
        }
        XCTAssertFalse(try press("W", code: 13, flags: [.command, .shift]))
        XCTAssertFalse(try press("f", code: 3, flags: [.command, .control]))

        let window = Window(contentRect: CGRect(x: 0, y: 0, width: 640, height: 420),
                            styleMask: [.titled, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        workspace.window = window
        XCTAssertTrue(try press("W", code: 13, flags: [.command, .shift]))
        XCTAssertTrue(try press("f", code: 3, flags: [.command, .control]))
        XCTAssertEqual(window.closes, 1)
        XCTAssertEqual(window.fullscreenToggles, 1)

        XCTAssertTrue(try press("P", code: 35, flags: [.command, .shift]))
        XCTAssertTrue(workspace.palette)
        XCTAssertFalse(try press("/", code: 44, flags: .command))
        XCTAssertFalse(workspace.sidebar)
        XCTAssertTrue(try press("P", code: 35, flags: [.command, .shift]))
        XCTAssertFalse(workspace.palette)
        XCTAssertTrue(try press("S", code: 1, flags: [.command, .shift]))
        XCTAssertEqual(preferences.string(forKey: WorkspacePreference.toolbarPlacement), "left")
        XCTAssertTrue(try press("/", code: 44, flags: .command))
        XCTAssertTrue(workspace.sidebarFolded)
        XCTAssertTrue(try press("f", code: 3, flags: [.command, .option]))
        XCTAssertFalse(workspace.sidebarFolded)
        XCTAssertEqual(workspace.tabFilterFocus, 1)
    }

    @MainActor
    func testSidebarFoldKeepsWindowWidthUnlessDisabled() throws {
        let suite = "SpotTests.Sidebar.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let window = NSWindow(contentRect: CGRect(x: 300, y: 220, width: 850, height: 420),
                              styleMask: [.titled, .resizable], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        workspace.window = window
        let placement = WorkspacePreference.toolbarPlacement
        defaults.set("left", forKey: placement)
        let initial = window.frame.width
        let toggle = "client.sidebar.toggle"
        XCTAssertTrue(workspace.perform(toggle, preferences: defaults))
        XCTAssertTrue(workspace.sidebarFolded)
        XCTAssertEqual(window.frame.width, initial)
        XCTAssertTrue(workspace.perform(toggle, preferences: defaults))
        XCTAssertFalse(workspace.sidebarFolded)

        let width = "client.setting.interface.window.window_width"
        XCTAssertTrue(workspace.perform(width, value: "false", preferences: defaults))
        XCTAssertTrue(workspace.perform(toggle, preferences: defaults))
        XCTAssertEqual(window.frame.width, initial - Workspace.sidebarWidth)
        XCTAssertTrue(workspace.perform("client.sidebar.filter.focus", preferences: defaults))
        XCTAssertFalse(workspace.sidebarFolded)
        XCTAssertEqual(window.frame.width, initial)

        let swipe = "client.setting.interface.window.sidebar_swipe"
        XCTAssertTrue(workspace.perform(swipe, value: "option_swipe", preferences: defaults))
        let mode = try XCTUnwrap(defaults.string(forKey: WorkspacePreference.sidebarSwipe).flatMap(SidebarSwipe.init(rawValue:)))
        XCTAssertTrue(mode.matches(option: true))
        XCTAssertFalse(mode.matches(option: false))
        XCTAssertTrue(workspace.perform(swipe, preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.sidebarSwipe), "off")
        XCTAssertFalse(SidebarSwipe.off.matches(option: true))

        XCTAssertTrue(workspace.perform("client.tab_style.toggle", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: placement), "above")
        XCTAssertTrue(workspace.perform("client.tab_style.toggle", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: placement), "left")
    }

    @MainActor
    func testSidebarTypographyAndActivePaneHighlightPalettePreferences() throws {
        let suite = "SpotTests.Interface.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let sidebar = "client.setting.interface.window.sidebar_text_size"
        let highlight = "client.setting.interface.active_panes.active_border"
        defaults.set(3, forKey: "NSTableViewDefaultSizeMode")
        XCTAssertEqual(SidebarTypography.systemPointSize(defaults), 15)
        XCTAssertTrue(workspace.perform(sidebar, value: "increase 1", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: WorkspacePreference.sidebarTextSize), 16)
        XCTAssertTrue(workspace.perform(sidebar, value: "13", preferences: defaults))
        XCTAssertEqual(SidebarTypography.pointSize(defaults.double(forKey: WorkspacePreference.sidebarTextSize), system: 15), 13)
        XCTAssertTrue(workspace.perform(sidebar, value: "reset", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: WorkspacePreference.sidebarTextSize))
        XCTAssertEqual(SidebarTypography.pointSize(0, system: 15), 15)
        XCTAssertTrue(workspace.perform(highlight, value: "true", preferences: defaults))
        XCTAssertTrue(defaults.bool(forKey: WorkspacePreference.paneBorder))
        XCTAssertTrue(workspace.perform(highlight + "_color", value: "blue", preferences: defaults))
        XCTAssertFalse(workspace.perform(highlight + "_color", value: "orange", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.paneBorderColor), "blue")
        XCTAssertTrue(workspace.perform(highlight + "_animation", value: "move", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.paneBorderTransition), "move")
        XCTAssertTrue(workspace.perform(highlight + "_animation", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.paneBorderTransition), "off")
        XCTAssertTrue(workspace.perform(highlight + "_opacity", value: "0.55", preferences: defaults))
        XCTAssertTrue(workspace.perform(highlight + "_opacity", value: "increase 1", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: WorkspacePreference.paneBorderOpacity), 0.6, accuracy: 0.0001)
        XCTAssertTrue(workspace.perform(highlight + "_opacity", value: "decrease 100", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: WorkspacePreference.paneBorderOpacity), 0)
        XCTAssertTrue(workspace.perform(highlight + "_opacity", value: "reset", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: WorkspacePreference.paneBorderOpacity))
    }

    @MainActor
    func testPaletteSettingValuesSetAndClampPersistedPreferences() throws {
        let suite = "SpotTests.Palette.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        let socketAction = "client.setting.remote_hosts.ssh.custom_path"
        for (action, key) in [
            ("client.setting.interface.keyboard_trackpad.use_gestures", WorkspacePreference.trackpadGestures),
            ("client.setting.interface.launch.show_window", WorkspacePreference.showWindowAtLaunch)
        ] {
            XCTAssertFalse(workspace.perform(action, value: "invalid", preferences: defaults))
            XCTAssertNil(defaults.object(forKey: key))
            XCTAssertTrue(workspace.perform(action, preferences: defaults))
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, false)
            XCTAssertTrue(workspace.perform(action, value: "true", preferences: defaults))
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, true)
            XCTAssertTrue(workspace.perform(action, value: "false", preferences: defaults))
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, false)
        }
        let socketPath = "~/Library/Application Support/Agent/agent.sock"
        XCTAssertTrue(workspace.perform(socketAction, value: socketPath, preferences: defaults))
        let persistedSocket = try XCTUnwrap(defaults.string(forKey: SSHAgentChoice.socketPreferenceKey))
        XCTAssertEqual(persistedSocket, socketPath)
        XCTAssertEqual(try SSHAgentChoice.custom.socket(persistedSocket),
                       FileManager.default.homeDirectoryForCurrentUser.path + "/Library/Application Support/Agent/agent.sock")
        creditPaletteEffects(socketAction)
        for (action, key, value, expected) in [
            ("client.setting.notifications.activity.sound_volume", NotificationPreference.volume, "2", 1.0),
            ("client.setting.interface.pane_padding.horizontal", WorkspacePreference.paddingX, "12", 12.0),
            ("client.setting.interface.pane_padding.vertical", WorkspacePreference.paddingY, "99", 40.0),
            ("client.setting.terminal.typography.size", "Workspace.terminalFontPointSize", "1", 8.0),
            ("client.setting.interface.inactive_panes.content_opacity", WorkspacePreference.inactiveContent, "0.35", 0.35),
            ("client.setting.interface.inactive_panes.surface_opacity", WorkspacePreference.inactiveSurface, "1.2", 1.0)
        ] {
            workspace.palette = true
            XCTAssertFalse(workspace.perform(action, value: "nan", preferences: defaults))
            XCTAssertNil(defaults.object(forKey: key))
            XCTAssertTrue(workspace.palette)
            XCTAssertTrue(workspace.perform(action, value: value, preferences: defaults))
            XCTAssertEqual(defaults.double(forKey: key), expected)
            XCTAssertFalse(workspace.palette)
            creditPaletteEffects(action)
        }
        let volume = "client.setting.notifications.activity.sound_volume"
        for (suffix, key) in [("system_notifications", NotificationPreference.activityAlerts),
                              ("dock_badge", NotificationPreference.badge),
                              ("sounds", NotificationPreference.sound)] {
            let action = "client.setting.notifications.activity.\(suffix)"
            XCTAssertTrue(workspace.perform(action, value: "false", preferences: defaults))
            XCTAssertTrue(workspace.perform(action, value: "false", preferences: defaults))
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, false)
            XCTAssertFalse(workspace.perform(action, value: "invalid", preferences: defaults))
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, false)
            XCTAssertTrue(workspace.perform(action, value: "true", preferences: defaults))
            XCTAssertEqual(defaults.object(forKey: key) as? Bool, true)
        }
        XCTAssertTrue(workspace.perform(volume, value: "reset", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: NotificationPreference.volume))
        XCTAssertTrue(workspace.perform(volume, value: "increase 2", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: NotificationPreference.volume), 0.75)
        XCTAssertFalse(workspace.perform(volume, value: "increase 1.5", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: NotificationPreference.volume), 0.75)
        XCTAssertTrue(workspace.perform(volume, value: "decrease 1", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: NotificationPreference.volume), 0.625)
        XCTAssertTrue(workspace.perform(volume, value: "decrease 100", preferences: defaults))
        XCTAssertEqual(defaults.double(forKey: NotificationPreference.volume), 0)
        let icons = "client.setting.interface.tabs.count"
        XCTAssertFalse(workspace.perform(icons, value: "2.5", preferences: defaults))
        XCTAssertTrue(workspace.perform(icons, value: "8", preferences: defaults))
        XCTAssertEqual(defaults.integer(forKey: WorkspacePreference.tabIconCount), 5)
        creditPaletteEffects(icons)

        let fonts = "client.setting.terminal.advanced_fonts.fallback_fonts"
        let family = try XCTUnwrap(NSFontManager.shared.availableFontFamilies.first { !$0.contains(",") })
        XCTAssertFalse(workspace.perform(fonts, value: "\(family), this font does not exist", preferences: defaults))
        XCTAssertNil(defaults.object(forKey: WorkspacePreference.terminalFallbacks))
        XCTAssertTrue(workspace.perform(fonts, value: "\(family), \(family)", preferences: defaults))
        XCTAssertEqual(defaults.stringArray(forKey: WorkspacePreference.terminalFallbacks), [family])
        XCTAssertTrue(workspace.perform(fonts, value: "", preferences: defaults))
        XCTAssertEqual(defaults.stringArray(forKey: WorkspacePreference.terminalFallbacks), [])
        creditPaletteEffects(fonts)

        let shader = "client.setting.terminal.cursor.shader"
        XCTAssertFalse(workspace.perform(shader, value: "rainbow", preferences: defaults))
        XCTAssertTrue(workspace.perform(shader, value: "Comet", preferences: defaults))
        XCTAssertTrue(defaults.bool(forKey: WorkspacePreference.cursorShadersEnabled))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.cursorShader), "comet")
        XCTAssertTrue(workspace.perform(shader, value: "Off", preferences: defaults))
        XCTAssertFalse(defaults.bool(forKey: WorkspacePreference.cursorShadersEnabled))
        creditPaletteEffects(shader)
        XCTAssertTrue(workspace.perform("client.appearance.switch_mode", value: "dark", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: "Workspace.appearance"), "dark")
        XCTAssertTrue(workspace.perform("client.appearance.switch_mode", value: "toggle", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: "Workspace.appearance"), "light")
        creditPaletteEffects("client.appearance.switch_mode")
        for (action, key, value, expected) in [
            ("client.setting.terminal.advanced_fonts.character_spacing", WorkspacePreference.characterSpacing, "3", "3"),
            ("client.setting.themes.light.palette", WorkspacePreference.lightTheme, "Alpine Milk", "alpine-milk"),
            ("client.setting.themes.dark.palette", WorkspacePreference.darkTheme, "BASALT-SHORE", "basalt-shore")
        ] {
            XCTAssertFalse(workspace.perform(action, preferences: defaults))
            XCTAssertNil(defaults.object(forKey: key))
            XCTAssertTrue(workspace.perform(action, value: value, preferences: defaults))
            XCTAssertEqual(defaults.string(forKey: key), expected)
            creditPaletteEffects(action)
        }
        let spacingAction = "client.setting.terminal.advanced_fonts.character_spacing"
        defaults.set(TerminalCharacterSpacingUnit.percent.rawValue, forKey: WorkspacePreference.characterSpacingUnit)
        XCTAssertTrue(workspace.perform(spacingAction, value: "25", preferences: defaults))
        XCTAssertEqual(defaults.string(forKey: WorkspacePreference.characterSpacing), "25")
    }

    @MainActor
    func testPaletteActivityStatusArgumentsAreAtomicAndScoped() throws {
        let suite = "SpotTests.ActivityChannels.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        for event in ActivityNotificationEvent.allCases {
            let action = "client.setting.notifications.activity.status_\(event.rawValue)"
            XCTAssertTrue(workspace.perform(action, value: "tabs=false notifications=true, dock_badge=true sound=true sound_name=success", preferences: defaults))
            XCTAssertFalse(event.allows(.tabs, defaults: defaults))
            XCTAssertTrue(event.allows(.alerts, defaults: defaults))
            XCTAssertTrue(event.allows(.badge, defaults: defaults))
            XCTAssertTrue(event.allows(.sound, defaults: defaults))
            XCTAssertEqual(event.soundName(defaults: defaults), .success)
            XCTAssertEqual(event.soundName(defaults: defaults)?.systemSound, "Hero")
            for malformed in ["tabs=true sound_name=unknown", "tabs=true tabs=true", "tabs=true sound=maybe", "tabs=true unknown=false"] {
                XCTAssertFalse(workspace.perform(action, value: malformed, preferences: defaults), malformed)
                XCTAssertFalse(event.allows(.tabs, defaults: defaults))
            }
            XCTAssertTrue(workspace.perform(action, value: "value=false", preferences: defaults))
            XCTAssertFalse(event.allows(.sound, defaults: defaults))
            XCTAssertTrue(workspace.perform(action, value: "value=true", preferences: defaults))
            XCTAssertTrue(event.allows(.sound, defaults: defaults))
            XCTAssertFalse(event.allows(.tabs, defaults: defaults))
        }
    }

    @MainActor
    func testWorkingStatusCanDeliverExplicitlyEnabledNotificationAndEffects() throws {
        let defaults = UserDefaults.standard
        let event = ActivityNotificationEvent.working
        let keys = [event.enabledKey, event.key(.alerts), event.key(.badge), NotificationPreference.activityAlerts]
        let previous = keys.map { ($0, defaults.object(forKey: $0)) }
        defer { for (key, value) in previous { defaults.set(value, forKey: key) } }
        defaults.set(true, forKey: NotificationPreference.activityAlerts)
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        XCTAssertTrue(workspace.perform("client.setting.notifications.activity.status_working",
                                        value: "value=true notifications=true dock_badge=true"))
        let effects = expectation(description: "Working status delivers effects")
        workspace.deliverActivityEffects = { status in
            XCTAssertEqual(status, .working)
            effects.fulfill()
        }
        let alerts = expectation(description: "Working status delivers notification")
        workspace.deliverTerminalNotification = { tab, notice in
            XCTAssertEqual(tab, workspace.selection)
            XCTAssertEqual(notice.title, "Parity")
            alerts.fulfill()
        }
        defer { workspace.deliverTerminalNotification = nil }
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.activePane == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let pane = try XCTUnwrap(workspace.activePane)
        workspace.terminal("write", pane: pane.id, args: ["data": "printf '\\033]7501;id=build:state=working:title=UGFyaXR5\\007'\r"])
        wait(for: [effects, alerts], timeout: 8)
    }

    @MainActor
    func testPaletteActivityStatusEnableMutesChannelsWithoutOverwritingTheirSettings() throws {
        let suite = "SpotTests.ActivityStatus.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let workspace = Workspace()
        for event in ActivityNotificationEvent.allCases {
            let action = "client.setting.notifications.activity.status_\(event.rawValue)"
            defaults.set(false, forKey: event.key(.tabs))
            defaults.set(true, forKey: event.key(.alerts))
            XCTAssertTrue(event.isEnabled(defaults: defaults))
            XCTAssertTrue(workspace.perform(action, preferences: defaults))
            XCTAssertFalse(event.isEnabled(defaults: defaults))
            XCTAssertFalse(event.allows(.alerts, defaults: defaults))
            XCTAssertTrue(ActivityNotificationEvent.allCases.filter { $0 != event }.allSatisfy {
                $0.isEnabled(defaults: defaults)
            })
            XCTAssertFalse(workspace.perform(action, value: "invalid", preferences: defaults))
            XCTAssertFalse(event.isEnabled(defaults: defaults))
            XCTAssertTrue(workspace.perform(action, value: "true", preferences: defaults))
            XCTAssertTrue(event.allows(.alerts, defaults: defaults))
            XCTAssertFalse(event.allows(.tabs, defaults: defaults))
        }
    }

    @MainActor
    func testPaletteFontAndActivityActionsChangeWorkspaceState() {
        let workspace = Workspace()
        XCTAssertFalse(workspace.palette)
        XCTAssertTrue(workspace.perform("client.palette.toggle"))
        XCTAssertTrue(workspace.palette)
        XCTAssertTrue(workspace.perform("client.palette.toggle"))
        XCTAssertFalse(workspace.palette)
        XCTAssertFalse(workspace.sidebar)
        XCTAssertTrue(workspace.perform("client.sidebar.toggle"))
        XCTAssertTrue(workspace.sidebar)
        creditPaletteEffects("client.palette.toggle", "client.sidebar.toggle")
        workspace.fontSize = 16
        XCTAssertTrue(workspace.perform("client.font.increase"))
        XCTAssertEqual(workspace.fontSize, 17)
        XCTAssertTrue(workspace.perform("client.font.decrease"))
        XCTAssertEqual(workspace.fontSize, 16)
        XCTAssertTrue(workspace.perform("client.font.reset"))
        XCTAssertEqual(workspace.fontSize, 12)
        XCTAssertTrue(workspace.perform("client.sidebar.activity.by_session"))
        XCTAssertFalse(workspace.activityVisible)
        XCTAssertTrue(workspace.sessionPicker)
        XCTAssertEqual(workspace.sessionPickerPage, .activity)
        XCTAssertEqual(workspace.activityGrouping, .session)
        XCTAssertTrue(workspace.perform("client.sidebar.activity.by_priority"))
        XCTAssertFalse(workspace.activityVisible)
        XCTAssertTrue(workspace.sessionPicker)
        XCTAssertEqual(workspace.sessionPickerPage, .activity)
        XCTAssertEqual(workspace.activityGrouping, .priority)
        XCTAssertTrue(workspace.perform("client.sidebar.activity.toggle"))
        XCTAssertFalse(workspace.activityVisible)
        XCTAssertFalse(workspace.sessionPicker)
        creditPaletteEffects("client.font.increase", "client.font.decrease", "client.font.reset",
                             "client.sidebar.activity.by_session", "client.sidebar.activity.by_priority",
                             "client.sidebar.activity.toggle")
    }

    @MainActor
    func testPaletteCopiesVersionAndActiveBlockToPasteboard() throws {
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        let bundle = try appBundle()
        let workspace = Workspace(bundle: bundle)
        defer { workspace.shutdown() }
        XCTAssertFalse(workspace.perform("pane.copy_id", pasteboard: pasteboard))
        XCTAssertTrue(workspace.perform("client.version.copy", pasteboard: pasteboard))
        XCTAssertTrue(try XCTUnwrap(pasteboard.string(forType: .string)).hasPrefix("Spot "))
        workspace.start()
        let deadline = Date().addingTimeInterval(8)
        while workspace.activePane == nil, workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let block = try XCTUnwrap(workspace.activePane?.id)
        let serverVersion = try XCTUnwrap(workspace.connectedServerVersion)
        let helper = ServerVersions.bundledHelper(in: bundle)
        let helperVersion = try XCTUnwrap(Bundle(url: helper)?.infoDictionary?["CFBundleShortVersionString"] as? String)
        XCTAssertEqual(serverVersion, helperVersion)
        let clientVersion = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "development"
        XCTAssertTrue(workspace.perform("client.version.copy", pasteboard: pasteboard))
        XCTAssertEqual(pasteboard.string(forType: .string), "Spot \(clientVersion)\nSpot Server \(serverVersion)")
        XCTAssertTrue(workspace.perform("pane.copy_id", pasteboard: pasteboard))
        XCTAssertEqual(pasteboard.string(forType: .string), block)
        creditPaletteEffects("client.version.copy", "pane.copy_id")
        XCTAssertTrue(workspace.perform("client.debug.copy", pasteboard: pasteboard))
        let report = try XCTUnwrap(pasteboard.string(forType: .string))
        XCTAssertTrue(report.hasPrefix("Spot "))
        XCTAssertTrue(report.contains("\nmacOS "))
        XCTAssertTrue(report.contains("\nServer: "))
        XCTAssertTrue(report.hasSuffix("\nHost: Local\nTabs: 1"))
        creditPaletteEffects("client.debug.copy")
    }

    @MainActor
    func testOpeningPaletteTransfersFocusFromTheTerminal() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 660, height: 460),
                              styleMask: .titled, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let host = NSHostingView(rootView: WorkspaceView(workspace: workspace))
        window.contentView = host
        window.makeKeyAndOrderFront(nil)
        defer { window.close() }

        func terminal(in view: NSView) -> PlatformRenderView? {
            (view as? PlatformRenderView) ?? view.subviews.lazy.compactMap { terminal(in: $0) }.first
        }
        let startupDeadline = Date().addingTimeInterval(8)
        while terminal(in: host) == nil, workspace.failure == nil, Date() < startupDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let renderer = try XCTUnwrap(terminal(in: host))
        XCTAssertTrue(window.makeFirstResponder(renderer))
        XCTAssertTrue(window.firstResponder === renderer)
        workspace.palette.toggle()

        let focusDeadline = Date().addingTimeInterval(2)
        while !(window.firstResponder is NSTextView), Date() < focusDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        let editor = try XCTUnwrap(window.firstResponder as? NSTextView)
        XCTAssertTrue(editor.isFieldEditor)
        editor.insertText("Copy Version Info", replacementRange: editor.selectedRange())
        XCTAssertEqual(editor.string, "Copy Version Info")
    }

    @MainActor
    func testPaletteRenamesSessionTabAndPaneOnPrivateServer() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 650, height: 430),
                              styleMask: .titled, backing: .buffered, defer: false)
        let previousWindowsMenu = NSApp.windowsMenu
        let windowsMenu = NSMenu(title: "Window")
        NSApp.windowsMenu = windowsMenu
        NSApp.addWindowsItem(window, title: "Spot", filename: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: WorkspaceView(workspace: workspace))
        window.orderBack(nil)
        defer {
            window.close()
            NSApp.windowsMenu = previousWindowsMenu
        }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        waitFor { workspace.sessions.contains { $0.id == session } }
        let actions = [
            ("session.rename", workspace.sessions.first { $0.id == session }?.label, "Build session"),
            ("client.tab.rename", workspace.tab?.label, "Build tab"),
            ("pane.rename", workspace.activePane?.label, "Build pane")
        ]
        for (action, original, label) in actions {
            XCTAssertTrue(workspace.perform(action))
            XCTAssertEqual(workspace.rename?.label, original)
            workspace.rename?.label = label
            if action == "session.rename" {
                XCTAssertEqual(workspace.rename?.sessionResultTitle, "Rename to Build session")
                workspace.rename?.label.insert("X", at: label.index(after: label.startIndex))
                XCTAssertEqual(workspace.rename?.sessionResultTitle, "Rename to BXuild session")
                workspace.rename?.label = label
            }
            workspace.submitRename()
            switch action {
            case "session.rename": waitFor { workspace.sessions.first { $0.id == session }?.label == label }
            case "client.tab.rename": waitFor { workspace.tab?.title == label }
            default: waitFor { workspace.activePane?.title == label }
            }
        }
        workspace.newSession()
        waitFor { workspace.currentSession != session }
        workspace.switchSession(session)
        waitFor { workspace.currentSession == session }
        XCTAssertEqual(workspace.sessions.first { $0.id == session }?.label, "Build session")
        XCTAssertEqual(workspace.tab?.title, "Build tab")
        XCTAssertEqual(workspace.activePane?.title, "Build pane")
        waitFor { window.title == "Build tab - Build session" }
        waitFor { window.accessibilityTitle() == "Build tab - Build session" }
        waitFor { windowsMenu.items.contains { $0.title == "Build tab - Build session" } }
        let pane = try XCTUnwrap(workspace.activePane)
        workspace.beginPaneRename(pane)
        XCTAssertEqual(workspace.rename?.currentTitle, "Build pane")
        XCTAssertEqual(workspace.rename?.titleResult, "Restore Default Title")
        workspace.submitRename()
        waitFor { pane.title == pane.automaticTitle && pane.label.isEmpty }
        let tab = try XCTUnwrap(workspace.tab)
        workspace.beginTabRename(tab, inline: false)
        XCTAssertEqual(workspace.rename?.currentTitle, "Build tab")
        XCTAssertEqual(workspace.rename?.titleResult, "Restore Default Title")
        workspace.rename?.label = "New draft"
        XCTAssertEqual(workspace.rename?.titleResult, "Rename to New draft")
        workspace.beginTabRename(tab, inline: true)
        XCTAssertTrue(workspace.rename?.inline == true && workspace.rename?.editsTab(tab.id) == true)
        workspace.submitRename(restoringDefault: true)
        waitFor { workspace.tab?.title == "zsh ~" }
        waitFor { window.title == "zsh ~ - Build session" }
        waitFor { window.accessibilityTitle() == "zsh ~ - Build session" }
        waitFor { windowsMenu.items.contains { $0.title == "zsh ~ - Build session" } }
        XCTAssertTrue(workspace.perform("client.tab.rename"))
        workspace.rename?.label = "Temporary tab title"
        workspace.submitRename()
        waitFor { workspace.tab?.title == "Temporary tab title" }
        XCTAssertTrue(workspace.perform("client.tab.rename"))
        XCTAssertEqual(workspace.rename?.label, "")
        workspace.submitRename()
        waitFor { workspace.tab?.title == "zsh ~" }
        print("SPOT_RESTORED_TITLES tab=\(workspace.tab?.title ?? "nil") pane=\(pane.title) window=\(window.title)")
        creditPaletteEffects("session.rename", "client.tab.rename", "pane.rename")
    }

    @MainActor
    func testDefaultSplitAndZoomShortcutsUsePrivatePaneLayout() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let suite = "SpotTests.SplitShortcuts.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        func waitFor(_ condition: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !condition(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(condition())
        }
        func press(_ text: String, _ code: UInt16, _ flags: NSEvent.ModifierFlags) throws -> Bool {
            let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags,
                timestamp: 0, windowNumber: 0, context: nil, characters: text,
                charactersIgnoringModifiers: text, isARepeat: false, keyCode: code))
            return workspace.performShortcut(event, preferences: defaults)
        }
        let shifted: NSEvent.ModifierFlags = [.command, .shift]
        XCTAssertFalse(try press("d", 2, .command))
        XCTAssertFalse(try press("\r", 36, shifted))
        workspace.start()
        waitFor { workspace.activePane != nil }
        let original = try XCTUnwrap(workspace.activePane)
        let splits: [(String, UInt16, NSEvent.ModifierFlags, CGRect)] = [
            ("d", 2, .command, CGRect(x: 0.5, y: 0, width: 0.5, height: 1)),
            ("\u{F703}", 124, shifted, CGRect(x: 0.5, y: 0, width: 0.5, height: 1)),
            ("d", 2, shifted, CGRect(x: 0, y: 0.5, width: 1, height: 0.5)),
            ("\u{F701}", 125, shifted, CGRect(x: 0, y: 0.5, width: 1, height: 0.5)),
            ("\u{F702}", 123, shifted, CGRect(x: 0, y: 0, width: 0.5, height: 1)),
            ("\u{F700}", 126, shifted, CGRect(x: 0, y: 0, width: 1, height: 0.5)),
            ("\r", 36, .command, CGRect(x: 0, y: 0.5, width: 1, height: 0.5))
        ]
        for (text, code, flags, expected) in splits {
            if code == 36 {
                XCTAssertTrue(original.resized(["columns": 80, "rows": 48, "cell_width_px": 8, "cell_height_px": 16]))
            }
            XCTAssertTrue(try press(text, code, flags))
            waitFor { workspace.tab?.tree.panes.count == 2 }
            let split = try XCTUnwrap(workspace.activePane?.id)
            XCTAssertNotEqual(split, original.id)
            XCTAssertEqual(workspace.tab?.tree.positions()[split], expected)
            if code == 36 {
                XCTAssertTrue(try press("\r", 36, shifted))
                XCTAssertTrue(workspace.zoom)
                XCTAssertTrue(try press("\r", 36, shifted))
                XCTAssertFalse(workspace.zoom)
            }
            workspace.closePane(preferences: defaults)
            waitFor { workspace.tab?.tree.panes.map(\.id) == [original.id] }
        }
    }

    @MainActor
    func testDefaultTabNavigationShortcutsUsePrivateWorkspace() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let suite = "SpotTests.TabNavigationShortcuts.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set("above", forKey: WorkspacePreference.toolbarPlacement)
        func waitFor(_ condition: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !condition(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(condition())
        }
        func press(_ text: String, _ code: UInt16, _ flags: NSEvent.ModifierFlags) throws -> Bool {
            let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags,
                timestamp: 0, windowNumber: 0, context: nil, characters: text,
                charactersIgnoringModifiers: text, isARepeat: false, keyCode: code))
            return workspace.performShortcut(event, preferences: defaults)
        }

        XCTAssertFalse(try press("t", 17, .command))
        XCTAssertFalse(try press("\t", 48, .control))
        workspace.start()
        waitFor { workspace.selection != nil }
        let first = try XCTUnwrap(workspace.selection)
        XCTAssertTrue(try press("t", 17, .command))
        waitFor { workspace.tabs.count == 2 }
        let second = try XCTUnwrap(workspace.selection)
        XCTAssertNotEqual(second, first)
        XCTAssertTrue(try press("\t", 48, .control))
        XCTAssertEqual(workspace.selection, first)
        XCTAssertTrue(try press("\t", 48, [.control, .shift]))
        XCTAssertEqual(workspace.selection, second)
        XCTAssertTrue(try press("]", 30, [.command, .shift]))
        XCTAssertEqual(workspace.selection, first)
        XCTAssertTrue(try press("[", 33, [.command, .shift]))
        XCTAssertEqual(workspace.selection, second)
        XCTAssertTrue(try press("\u{F700}", 126, [.control, .shift]))
        XCTAssertEqual(workspace.tabs.map(\.id), [second, first])
        XCTAssertTrue(try press("\u{F701}", 125, [.control, .shift]))
        XCTAssertEqual(workspace.tabs.map(\.id), [first, second])
        XCTAssertTrue(try press("w", 13, [.command, .option]))
        waitFor { workspace.tabs.map(\.id) == [first] }
    }

    @MainActor
    func testDefaultNumberShortcutsSelectTabsAndRejectMissingTargets() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let suite = "SpotTests.TabShortcuts.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        func waitForTabs(_ count: Int) throws {
            let deadline = Date().addingTimeInterval(8)
            while (workspace.tabs.count != count || workspace.selection == nil), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertNotNil(workspace.selection)
            _ = try XCTUnwrap(workspace.tabs.indices.contains(count - 1) && workspace.tabs.count == count ? workspace.tabs.last : nil)
        }
        func press(_ index: Int, code: UInt16) throws -> Bool {
            let text = String(index)
            let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: .command,
                timestamp: 0, windowNumber: 0, context: nil, characters: text,
                charactersIgnoringModifiers: text, isARepeat: false, keyCode: code))
            return workspace.performShortcut(event, preferences: defaults)
        }
        XCTAssertFalse(try press(1, code: 18))
        workspace.start()
        try waitForTabs(1)
        XCTAssertFalse(try press(9, code: 25))
        for count in 2...9 {
            workspace.newTab()
            try waitForTabs(count)
        }
        for (offset, code) in ([18, 19, 20, 21, 23, 22, 26, 28, 25] as [UInt16]).enumerated() {
            let tab = try XCTUnwrap(workspace.tabs.indices.contains(offset) ? workspace.tabs[offset] : nil)
            XCTAssertTrue(try press(offset + 1, code: code))
            XCTAssertEqual(workspace.selection, tab.id)
        }
    }

    @MainActor
    func testDefaultShortcutsChangeFontAndToggleSessionActivity() throws {
        let workspace = Workspace()
        let suite = "SpotTests.TerminalShortcuts.\(UUID())"
        let preferences = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        func press(_ text: String, code: UInt16, flags: NSEvent.ModifierFlags = .command) throws -> Bool {
            let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags,
                timestamp: 0, windowNumber: 0, context: nil, characters: text,
                charactersIgnoringModifiers: text, isARepeat: false, keyCode: code))
            return workspace.performShortcut(event, preferences: preferences)
        }
        workspace.fontSize = 16
        XCTAssertFalse(try press("=", code: 24, flags: []))
        XCTAssertEqual(workspace.fontSize, 16)
        XCTAssertTrue(try press("=", code: 24))
        XCTAssertEqual(workspace.fontSize, 17)
        XCTAssertTrue(try press("=", code: 24, flags: [.command, .shift]))
        XCTAssertEqual(workspace.fontSize, 18)
        XCTAssertTrue(try press("-", code: 27))
        XCTAssertEqual(workspace.fontSize, 17)
        XCTAssertTrue(try press("0", code: 29))
        XCTAssertEqual(workspace.fontSize, 12)
        XCTAssertTrue(try press(".", code: 47))
        XCTAssertTrue(workspace.sessionPicker)
        XCTAssertEqual(workspace.sessionPickerPage, .activity)
        XCTAssertTrue(try press(".", code: 47))
        XCTAssertFalse(workspace.sessionPicker)
    }

    @MainActor
    func testPaletteScrollActionsMoveTheTerminalViewport() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let pane = try XCTUnwrap(workspace.activePane)
        let surface = try XCTUnwrap(pane.surface)
        func text() -> String {
            var result = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in result += cell }
            return result
        }
        workspace.terminal("write", pane: pane.id, args: [
            "data": "for i in {1..120}; do printf 'SCROLL_ROW_%03d\\n' \"$i\"; done\r"
        ])
        waitFor { text().contains("SCROLL_ROW_120") && !text().contains("SCROLL_ROW_001") }
        let bottom = text()
        XCTAssertTrue(workspace.perform("client.scroll.page_up"))
        let previous = text()
        XCTAssertNotEqual(previous, bottom)
        XCTAssertFalse(previous.contains("SCROLL_ROW_120"))
        XCTAssertTrue(workspace.perform("client.scroll.page_down"))
        XCTAssertEqual(text(), bottom)
        XCTAssertTrue(workspace.perform("client.scroll.top"))
        XCTAssertTrue(text().contains("SCROLL_ROW_001"))
        XCTAssertFalse(text().contains("SCROLL_ROW_120"))
        XCTAssertTrue(workspace.perform("client.scroll.bottom"))
        XCTAssertEqual(text(), bottom)
        creditPaletteEffects("client.scroll.page_up", "client.scroll.page_down", "client.scroll.top", "client.scroll.bottom")
        let suite = "SpotTests.ScrollShortcuts.\(UUID())"
        let preferences = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { preferences.removePersistentDomain(forName: suite) }
        func press(_ code: UInt16, _ scalar: UInt32) throws -> Bool {
            let characters = String(try XCTUnwrap(UnicodeScalar(scalar)))
            let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: .command,
                timestamp: 0, windowNumber: 0, context: nil, characters: characters,
                charactersIgnoringModifiers: characters, isARepeat: false, keyCode: code))
            return workspace.performShortcut(event, preferences: preferences)
        }
        XCTAssertTrue(try press(116, 0xF72C))
        XCTAssertEqual(text(), previous)
        XCTAssertTrue(try press(121, 0xF72D))
        XCTAssertEqual(text(), bottom)
        XCTAssertTrue(try press(115, 0xF729))
        XCTAssertTrue(text().contains("SCROLL_ROW_001"))
        XCTAssertTrue(try press(119, 0xF72B))
        XCTAssertEqual(text(), bottom)
        XCTAssertFalse(workspace.perform("client.scroll.lines", value: "-2.5"))
        XCTAssertTrue(workspace.perform("client.scroll.lines", value: "-2"))
        XCTAssertFalse(text().contains("SCROLL_ROW_120"))
        XCTAssertTrue(workspace.perform("client.scroll.lines", value: "2"))
        XCTAssertEqual(text(), bottom)
        XCTAssertTrue(workspace.perform("client.scroll.pages", value: "-0.5"))
        XCTAssertFalse(text().contains("SCROLL_ROW_120"))
        XCTAssertTrue(workspace.perform("client.scroll.pages", value: "0.5"))
        XCTAssertEqual(text(), bottom)
        creditPaletteEffects("client.scroll.lines", "client.scroll.pages")
        let pasteboard = NSPasteboard.withUniqueName()
        defer { pasteboard.releaseGlobally() }
        XCTAssertFalse(workspace.perform("pane.copy", pasteboard: pasteboard))
        XCTAssertNil(pasteboard.string(forType: .string))
        XCTAssertNil(surface.selectionCopiedAt)
        XCTAssertTrue(workspace.perform("pane.select_all"))
        XCTAssertTrue(surface.hasSelection)
        var highlightedEnd = false
        surface.forEachCell { _, _, cell, _, background, _, _ in
            if cell == "0", background == NSColor.selectedTextBackgroundColor { highlightedEnd = true }
        }
        XCTAssertTrue(highlightedEnd)
        XCTAssertTrue(workspace.perform("pane.copy", pasteboard: pasteboard))
        XCTAssertNotNil(surface.selectionCopiedAt)
        let selection = try XCTUnwrap(pasteboard.string(forType: .string))
        XCTAssertTrue(selection.contains("SCROLL_ROW_001"))
        XCTAssertTrue(selection.contains("SCROLL_ROW_120"))
        creditPaletteEffects("pane.select_all", "pane.copy")
        XCTAssertFalse(workspace.perform("client.find.next"))
        XCTAssertTrue(workspace.perform("client.find.open"))
        XCTAssertTrue(workspace.showFind)
        workspace.find("SCROLL_ROW_0")
        XCTAssertEqual(surface.findResult.total, 99)
        let firstMatch = try XCTUnwrap(surface.selectedText())
        let firstIndex = surface.findResult.position
        XCTAssertTrue(workspace.perform("client.find.next"))
        XCTAssertNotEqual(surface.findResult.position, firstIndex)
        XCTAssertEqual(firstMatch, "SCROLL_ROW_0")
        XCTAssertTrue(workspace.perform("client.find.previous"))
        XCTAssertEqual(surface.findResult.position, firstIndex)
        XCTAssertEqual(surface.selectedText(), firstMatch)
        workspace.dismissFind()
        XCTAssertFalse(workspace.showFind)
        XCTAssertFalse(surface.hasSelection)
        creditPaletteEffects("client.find.open", "client.find.next", "client.find.previous")

        try surface.append(Data("\u{1b}[2J\u{1b}[Hselect me".utf8))
        let cellSize = CGSize(width: 8, height: 16)
        surface.select(GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_PRESS, at: CGPoint(x: 0, y: 4),
                       cell: cellSize, timestamp: 1)
        surface.select(GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_DRAG, at: CGPoint(x: 71, y: 4),
                       cell: cellSize, timestamp: 1.1)
        surface.select(GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_RELEASE, at: CGPoint(x: 71, y: 4),
                       cell: cellSize, timestamp: 1.2)
        XCTAssertEqual(surface.selectedText(), "select me")
        surface.selectionForeground = .cellBackground
        surface.selectionBackground = .cellForeground
        var checkedSelectionColors = false
        surface.forEachRenderCell(defaultForeground: .red, defaultBackground: .blue) { _, _, cell, fg, bg, _, _, selected, _ in
            if cell == "s", selected {
                XCTAssertEqual(fg, .blue)
                XCTAssertEqual(bg, .red)
                checkedSelectionColors = true
            }
        }
        XCTAssertTrue(checkedSelectionColors)

        let transcript = (1...4).map { index in
            "\u{1b}]133;P;k=i\u{7}PALETTE_PROMPT_\(index)\r\n"
                + "\u{1b}]133;B\u{7}command\r\n\u{1b}]133;C\u{7}"
                + String(repeating: "output\r\n", count: 32)
        }.joined()
        try surface.append(Data(("\r\n" + transcript).utf8))
        XCTAssertFalse(text().contains("PALETTE_PROMPT_3"))
        XCTAssertTrue(workspace.perform("client.prompt.previous"))
        let fourth = text()
        XCTAssertTrue(fourth.contains("PALETTE_PROMPT_4"))
        XCTAssertTrue(workspace.perform("client.prompt.previous"))
        XCTAssertTrue(text().contains("PALETTE_PROMPT_3"))
        XCTAssertTrue(workspace.perform("client.prompt.next"))
        XCTAssertEqual(text(), fourth)
        creditPaletteEffects("client.prompt.previous", "client.prompt.next")

        XCTAssertFalse(workspace.toolbarRevealed)
        XCTAssertTrue(workspace.perform("client.toolbar.reveal"))
        XCTAssertTrue(workspace.toolbarRevealed)
        XCTAssertNil(workspace.revealedPaneHeader)
        XCTAssertTrue(workspace.perform("client.pane_header.reveal"))
        XCTAssertEqual(workspace.revealedPaneHeader, pane.id)
        creditPaletteEffects("client.toolbar.reveal", "client.pane_header.reveal")
    }

    @MainActor
    func testTerminalTitlesFollowForegroundAndRespectTabRename() throws {
        let preferences = UserDefaults.standard
        let key = WorkspacePreference.prefersGeneratedTitles
        let previousPreference = preferences.object(forKey: key)
        preferences.removeObject(forKey: key)
        defer {
            if let previousPreference { preferences.set(previousPreference, forKey: key) }
            else { preferences.removeObject(forKey: key) }
        }
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool, file: StaticString = #filePath, line: UInt = #line) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure, file: file, line: line)
            XCTAssertTrue(predicate(), "Pane: \(workspace.activePane?.title ?? "nil"); tab: \(workspace.tab?.title ?? "nil")",
                          file: file, line: line)
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let pane = try XCTUnwrap(workspace.activePane)
        workspace.terminal("write", pane: pane.id, args: ["data": "cd /private/tmp; /bin/sleep 2\r"])
        waitFor { pane.title == "sleep /private/tmp" && workspace.tab?.title == pane.title }
        XCTAssertEqual(pane.programName, "sleep")
        waitFor { pane.title == "zsh /private/tmp" }
        XCTAssertTrue(workspace.perform("client.setting.terminal.titles.prefer_generated", value: "false"))
        workspace.terminal("write", pane: pane.id, args: ["data": "printf '\\033]0;Spot shell title\\007'\r"])
        waitFor { pane.title == "Spot shell title" && workspace.tab?.title == pane.title }
        XCTAssertTrue(workspace.perform("client.setting.terminal.titles.prefer_generated"))
        waitFor { pane.title == "zsh /private/tmp" && workspace.tab?.title == pane.title }
        XCTAssertTrue(workspace.perform("client.setting.terminal.titles.prefer_generated", value: "false"))
        waitFor { pane.title == "Spot shell title" && workspace.tab?.title == pane.title }
        preferences.removeObject(forKey: key)
        waitFor { pane.title == "zsh /private/tmp" && workspace.tab?.title == pane.title }
        let command = #" /usr/bin/perl -e '$|=1; select(undef,undef,undef,0.5); print qq(\033]0;Spot OSC title\007); select(undef,undef,undef,10)' "#
        workspace.terminal("write", pane: pane.id, args: ["data": command + "\r"])
        defer { workspace.terminal("write", pane: pane.id, args: ["data": "\u{3}"]) }
        waitFor { pane.title == "Spot OSC title" && workspace.tab?.title == pane.title }
        XCTAssertEqual(pane.programName, "perl")
        let tab = try XCTUnwrap(workspace.tab)
        workspace.beginTabRename(tab, inline: false)
        workspace.rename?.label = "Manual tab title"
        workspace.submitRename()
        waitFor { workspace.tab?.title == "Manual tab title" }
        XCTAssertEqual(pane.title, "Spot OSC title")
        workspace.beginTabRename(try XCTUnwrap(workspace.tab), inline: true)
        workspace.submitRename(restoringDefault: true)
        waitFor { workspace.tab?.title == "Spot OSC title" }
    }

    func testGeneratedTerminalTitlePreferenceOnlyReplacesTheShellTitle() {
        let shell: ControlConnection.Object = ["name": "zsh", "pid": 13, "cwd": "/Users/local"]
        let editor: ControlConnection.Object = ["name": "vim", "pid": 14, "cwd": "/Users/local"]
        let homes = ["/Users/local"]
        let shellReport: ControlConnection.Object = ["owner": shell, "title": "Shell title"]
        let editorReport: ControlConnection.Object = ["owner": editor, "title": "Editor title"]
        XCTAssertEqual(TerminalPane.identity(foreground: shell, child: shell, homes: homes,
                                             report: shellReport, preferGenerated: true).title, "zsh ~")
        XCTAssertEqual(TerminalPane.identity(foreground: shell, child: shell, homes: homes,
                                             report: shellReport, preferGenerated: false).title, "Shell title")
        XCTAssertEqual(TerminalPane.identity(foreground: editor, child: shell, homes: homes,
                                             report: editorReport, preferGenerated: true).title, "Editor title")
    }

    @MainActor
    func testTerminalNotificationFallsBackToOriginatingTabTitleAndActivatesIt() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        var notifications: [(title: String, body: String, activate: () -> Void)] = []
        var notificationTabs: [String] = []
        var closedTabs: [String] = []
        workspace.deliverTerminalNotification = { tab, notice in
            notificationTabs.append(tab)
            notifications.append((notice.title, notice.body, notice.open))
        }
        workspace.removeTerminalNotifications = { closedTabs.append($0) }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let origin = try XCTUnwrap(workspace.tab)
        let pane = try XCTUnwrap(workspace.activePane)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 && workspace.selection != origin.id }

        workspace.terminal("write", pane: pane.id, args: ["data": "printf '\\033]777;notify;Title only;\\007'\r"])
        waitFor { notifications.count == 1 }
        let notice = try XCTUnwrap(notifications.first)
        XCTAssertEqual(notice.title, "Title only")
        XCTAssertEqual(notice.body, origin.title)
        XCTAssertNotEqual(workspace.selection, origin.id)
        notice.activate()
        XCTAssertEqual(workspace.selection, origin.id)
        workspace.terminal("write", pane: pane.id, args: ["data": "printf '\\033]777;notify;Title;Explicit body\\007'\r"])
        waitFor { notifications.count == 2 }
        XCTAssertEqual(notifications.last?.body, "Explicit body")

        let defaults = UserDefaults.standard
        let previous = defaults.object(forKey: NotificationPreference.terminalAlerts)
        defer { defaults.set(previous, forKey: NotificationPreference.terminalAlerts) }
        defaults.set(false, forKey: NotificationPreference.terminalAlerts)
        workspace.terminal("write", pane: pane.id, args: ["data": "printf '\\033]777;notify;In app only;Body\\007'\r"])
        waitFor { workspace.terminalNotice?.title == "In app only" }
        XCTAssertEqual(notifications.count, 2)
        XCTAssertTrue(workspace.perform("client.notice.dismiss"))
        XCTAssertNil(workspace.terminalNotice)
        XCTAssertEqual(notificationTabs, [origin.id, origin.id])
        workspace.closeTab(origin.id)
        waitFor { closedTabs == [origin.id] }
    }

    @MainActor
    func testPaletteTerminalInputUsesPrivatePane() throws {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("spot palette's " + UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let pane = try XCTUnwrap(workspace.activePane)
        let surface = try XCTUnwrap(pane.surface)
        func text() -> String {
            var result = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in result += cell }
            return result
        }
        func write(_ line: String) {
            workspace.terminal("write", pane: pane.id, args: ["data": line])
        }
        XCTAssertFalse(workspace.perform("pane.go_to_directory", value: "/tmp\nother"))
        XCTAssertTrue(workspace.perform("pane.go_to_directory", value: directory.path))
        write("printf 'DIR_%s\\n' \"${PWD##*/}\"\r")
        waitFor { text().contains("DIR_" + directory.lastPathComponent) }
        creditPaletteEffects("pane.go_to_directory")
        write("printf 'PATH_%s\\n' ")
        XCTAssertTrue(workspace.perform("pane.insert_path", value: "one 'two'"))
        write("\r")
        waitFor { text().contains("PATH_one 'two'") }
        creditPaletteEffects("pane.insert_path")
        write("false && ")
        XCTAssertFalse(workspace.perform("pane.send_key", chord: "cmd+x"))
        XCTAssertTrue(workspace.perform("pane.send_key", chord: "cmd+backspace"))
        write("printf 'LINE_%s\\n' CLEARED\r")
        waitFor { text().contains("LINE_CLEARED") }
        creditPaletteEffects("pane.send_key")
    }

    @MainActor
    func testPaletteClearTerminalClearsHistoryWithoutStoppingForegroundProcess() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        let action = try XCTUnwrap(ActionCatalog.actions.first { $0.title == "Clear Terminal" })
        XCTAssertFalse(workspace.supports(action.id))
        workspace.start()
        waitFor { workspace.activePane != nil }
        let pane = try XCTUnwrap(workspace.activePane)
        let surface = try XCTUnwrap(pane.surface)
        func text() -> String {
            var result = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in result += cell }
            return result
        }
        workspace.terminal("write", pane: pane.id, args: [
            "data": "for i in {1..175}; do printf 'CLEAR_OLD_%03d\\n' \"$i\"; done; cat\r"
        ])
        waitFor { pane.programName == "cat" && text().contains("CLEAR_OLD_175") }
        XCTAssertTrue(workspace.perform("client.scroll.top"))
        XCTAssertTrue(text().contains("CLEAR_OLD_001"))
        XCTAssertTrue(workspace.supports(action.id))
        XCTAssertTrue(workspace.perform(action.id))
        waitFor { !text().contains("CLEAR_OLD") }
        XCTAssertTrue(workspace.perform("client.scroll.top"))
        XCTAssertFalse(text().contains("CLEAR_OLD"))
        workspace.terminal("write", pane: pane.id, args: ["data": "CLEAR_LIVE_MARKER\r"])
        waitFor { text().components(separatedBy: "CLEAR_LIVE_MARKER").count == 3 }
        XCTAssertEqual(pane.programName, "cat")
        creditPaletteEffects(action.id)
    }

    @MainActor
    func testResetTerminalClearsOutputWithoutRestartingShell() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let pane = try XCTUnwrap(workspace.activePane)
        let surface = try XCTUnwrap(pane.surface)
        func visibleText() -> String {
            var result = ""
            surface.forEachCell { _, _, cell, _, _, _, _ in result += cell }
            return result
        }
        workspace.terminal("write", pane: pane.id, args: ["data": "spot_test_token=7391; printf 'reset-%s\\n' \"$spot_test_token\"\r"])
        waitFor { visibleText().contains("reset-7391") }
        XCTAssertTrue(workspace.perform("com.superlogical.terminal.reset"))
        waitFor { !visibleText().contains("reset-7391") }
        workspace.terminal("write", pane: pane.id, args: ["data": "printf 'after-%s\\n' \"$spot_test_token\"\r"])
        waitFor { visibleText().contains("after-7391") }
        creditPaletteEffects("com.superlogical.terminal.reset")
    }

    @MainActor
    func testActivityReceivesDelayedStatusFromBackgroundTab() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let first = try XCTUnwrap(workspace.selection)
        let pane = try XCTUnwrap(workspace.activePane?.id)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 && workspace.selection != first }
        let second = try XCTUnwrap(workspace.selection)
        workspace.select(first)
        let openActivityAt = ProcessInfo.processInfo.systemUptime + 3.5
        workspace.terminal("write", pane: pane, args: [
            "data": "sleep 3; printf '\\033]7501;id=parity:state=working:progress=41:msg=UzIzIFdvcmtpbmc=\\007'; sleep 40\r"
        ])
        workspace.select(second)
        defer { workspace.terminal("write", pane: pane, args: ["data": "\u{3}"]) }
        waitFor {
            ProcessInfo.processInfo.systemUptime >= openActivityAt &&
                workspace.activity.contains { $0.block == pane && $0.recordID == "parity" }
        }
        workspace.showSessionPicker(page: .activity)
        XCTAssertEqual(workspace.selection, second)
        XCTAssertEqual(workspace.sessionPickerPage, .activity)
        let item = try XCTUnwrap(workspace.activity.first { $0.block == pane && $0.recordID == "parity" })
        XCTAssertEqual(item.state, "working")
        XCTAssertEqual(item.tabStatus, "S23 Working · 41%")
    }

    @MainActor
    func testActivityReceivesPrivateTerminalStatusAndClear() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let reportingTab = try XCTUnwrap(workspace.selection)
        workspace.split(.right)
        waitFor { workspace.tab?.panes.count == 2 }
        let pane = try XCTUnwrap(workspace.activePane?.id)
        XCTAssertTrue(workspace.perform("pane.rename"))
        workspace.rename?.label = "Reporting Pane"
        workspace.submitRename()
        waitFor { workspace.activePane?.title == "Reporting Pane" }
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\033]7501;id=build:state=working:title=UzIzIFdvcmtpbmc=:progress=41\\007'\r"])
        waitFor { workspace.activity.first?.state == "working" }
        XCTAssertEqual(workspace.activity.first?.title, "S23 Working")
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\033]7501;id=build:state=working:progress=41:msg=UzIzIFdvcmtpbmc=\\033\\\\'; sleep 30\r"])
        waitFor { workspace.activity.first?.message == "S23 Working" }
        waitFor { workspace.activity.first?.state == "working" }
        XCTAssertEqual(workspace.activity.first?.block, pane)
        XCTAssertEqual(workspace.activity.first?.message, "S23 Working")
        XCTAssertEqual(workspace.activity.first?.title, "Reporting Pane")
        XCTAssertTrue(try XCTUnwrap(workspace.activity.first).matches("WORKING"))
        XCTAssertEqual(workspace.activity.first?.tabStatus, "S23 Working · 41%")
        let tab = try XCTUnwrap(workspace.tab)
        let hoverReady = expectation(description: "Tab hover process details")
        workspace.loadTabHover(tab) { rows in
            XCTAssertEqual(rows.map(\.id), tab.panes.map(\.id))
            XCTAssertTrue(rows.allSatisfy { $0.directory != nil })
            XCTAssertEqual(rows.first { $0.id == pane }?.activity.first?.progress, 41)
            hoverReady.fulfill()
        }
        wait(for: [hoverReady], timeout: 8)
        XCTAssertFalse(try XCTUnwrap(workspace.activity.first).matches("working missing"))
        XCTAssertTrue(workspace.perform("client.sidebar.activity.by_priority"))
        XCTAssertEqual(workspace.activityGrouping, .priority)
        XCTAssertFalse(workspace.activityVisible)
        XCTAssertTrue(workspace.sessionPicker)
        XCTAssertEqual(workspace.sessionPickerPage, .activity)
        let renderer = ImageRenderer(content: ActivityView(activity: workspace.activity, sessions: workspace.sessions,
                                                           grouping: .constant(.priority), activate: workspace.openActivity).frame(height: 240))
        XCTAssertNotNil(renderer.cgImage)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 }
        XCTAssertNotEqual(workspace.selection, reportingTab)
        workspace.showSessionPicker(page: .activity)
        XCTAssertTrue(workspace.sessionPicker)
        XCTAssertEqual(workspace.sessionPickerPage, .activity)
        XCTAssertNotNil(ImageRenderer(content: SessionPickerView(workspace: workspace)).cgImage)
        workspace.openActivity(try XCTUnwrap(workspace.activity.first))
        XCTAssertEqual(workspace.selection, reportingTab)
        XCTAssertEqual(workspace.activePane?.id, pane)
        XCTAssertFalse(workspace.activityVisible)
        XCTAssertFalse(workspace.sessionPicker)
        workspace.terminal("write", pane: pane, args: ["data": "\u{3}"])
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\033]7501;id=build:state=blocked:kind=question\\007'\r"])
        waitFor { workspace.activity.first?.state == "blocked" }
        XCTAssertEqual(workspace.activity.first?.tabStatus, "Waiting for you")
        workspace.closeTab(reportingTab)
        XCTAssertEqual(workspace.blockedTabClose?.block, pane)
        workspace.resolveBlockedTabClose(false)
        XCTAssertNil(workspace.blockedTabClose)
        XCTAssertEqual(workspace.tabs.count, 2)
        workspace.closeTab(reportingTab)
        workspace.resolveBlockedTabClose(false, goToPane: true)
        XCTAssertEqual(workspace.activePane?.id, pane)
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\033]7501;id=build:state=done\\007'\r"])
        waitFor { workspace.activity.first?.state == "done" }
        XCTAssertEqual(workspace.activity.first?.tabStatus, "Done")
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\033]7501;id=build:state=clear\\007'\r"])
        waitFor { workspace.activity.isEmpty }
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\033]7501;id=build:state=blocked:kind=question\\007'\r"])
        waitFor { workspace.activity.first?.state == "blocked" }
        workspace.closeTab(reportingTab)
        workspace.resolveBlockedTabClose(true)
        XCTAssertEqual(workspace.tabs.count, 1)
        XCTAssertNotEqual(workspace.selection, reportingTab)
    }

    func testActivityMovementKeysNavigateVisibleRows() throws {
        for (key, code, flags, delta) in [
            ("\u{f701}", UInt16(125), NSEvent.ModifierFlags(), 1),
            ("\u{f700}", 126, [], -1),
            ("j", 38, .control, 1), ("k", 40, .control, -1),
            ("n", 45, .control, 1), ("p", 35, .control, -1)
        ] {
            let event = try XCTUnwrap(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags,
                                                       timestamp: 0, windowNumber: 0, context: nil, characters: key,
                                                       charactersIgnoringModifiers: key, isARepeat: false, keyCode: code))
            XCTAssertEqual(ActivityView.movement(for: event), delta)
            XCTAssertEqual(ActivityView.move("working", by: delta, in: ["blocked", "working", "done"]),
                           delta < 0 ? "blocked" : "done")
        }
    }

    @MainActor
    func testBackgroundTerminalBellMarksItsTabUnreadAndRecordsActivity() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }
        workspace.start()
        waitFor { workspace.activePane != nil }
        let firstTab = try XCTUnwrap(workspace.selection)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 }
        let backgroundTab = try XCTUnwrap(workspace.selection)
        let pane = try XCTUnwrap(workspace.activePane?.id)
        workspace.select(firstTab)
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\a'\r"])
        waitFor { workspace.unreadTabs.contains(backgroundTab) }
        XCTAssertEqual(workspace.activity.first?.state, "bell")
        XCTAssertEqual(workspace.activity.first?.block, pane)
        XCTAssertFalse(workspace.unreadTabs.contains(firstTab))
        workspace.select(backgroundTab)
        XCTAssertFalse(workspace.unreadTabs.contains(backgroundTab))
    }

    @MainActor
    func testBackgroundDoneMarksTabAndSessionUnreadUntilViewed() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        func waitFor(_ predicate: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !predicate(), workspace.failure == nil, Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertNil(workspace.failure)
            XCTAssertTrue(predicate())
        }

        workspace.start()
        waitFor { workspace.activePane != nil }
        let session = try XCTUnwrap(workspace.currentSession)
        let reportingTab = try XCTUnwrap(workspace.selection)
        let pane = try XCTUnwrap(workspace.activePane?.id)
        workspace.newTab()
        waitFor { workspace.tabs.count == 2 && workspace.selection != reportingTab }
        workspace.terminal("write", pane: pane, args: ["data": "printf '\\033]7501;state=done\\007'\r"])
        waitFor { workspace.unreadTabs.contains(reportingTab) }
        XCTAssertTrue(workspace.hasUnreadTabs(in: session))
        let report = try XCTUnwrap(workspace.activity.first { $0.block == pane && $0.state == "done" })

        workspace.newSession(label: "Other session")
        waitFor { workspace.currentSession != session }
        XCTAssertTrue(workspace.hasUnreadTabs(in: session))
        workspace.openActivity(report)
        waitFor { workspace.currentSession == session && workspace.selection == reportingTab }
        XCTAssertTrue(workspace.unreadTabs.isEmpty)
        XCTAssertFalse(workspace.hasUnreadTabs(in: session))
        XCTAssertTrue(workspace.activity.contains { $0.id == report.id && $0.state == "done" })
    }

    @MainActor
    func testWorkspacePresentsPrivateTerminalOutputInWindowDrawable() throws {
        let workspace = Workspace(bundle: try appBundle())
        defer { workspace.shutdown() }
        let window = NSWindow(contentRect: CGRect(x: 0, y: 0, width: 650, height: 430),
                              styleMask: .titled, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        let host = NSHostingView(rootView: WorkspaceView(workspace: workspace))
        window.contentView = host
        window.orderBack(nil)
        defer { window.close() }

        func renderView(in view: NSView) -> PlatformRenderView? {
            (view as? PlatformRenderView) ?? view.subviews.lazy.compactMap { renderView(in: $0) }.first
        }
        let deadline = Date().addingTimeInterval(8)
        while (workspace.activePane == nil || renderView(in: host) == nil), workspace.failure == nil, Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertNil(workspace.failure)
        let pane = try XCTUnwrap(workspace.activePane)
        let view = try XCTUnwrap(renderView(in: host))
        let layer = try XCTUnwrap(view.layer as? CAMetalLayer)
        XCTAssertTrue(view.window === window)
        layer.framebufferOnly = false
        let rendered = expectation(description: "The window drawable contains the terminal's red cells")
        var found = false
        var presentedPartial = false
        var presentedCommit = false
        view.observeDrawable = { drawable, command in
            let texture = drawable.texture
            let width = texture.width
            let height = texture.height
            let rowBytes = ((width * 4 + 255) / 256) * 256
            guard let buffer = texture.device.makeBuffer(length: rowBytes * height, options: .storageModeShared),
                  let blit = command.makeBlitCommandEncoder() else { return }
            blit.copy(from: texture, sourceSlice: 0, sourceLevel: 0, sourceOrigin: .init(x: 0, y: 0, z: 0),
                      sourceSize: .init(width: width, height: height, depth: 1), to: buffer,
                      destinationOffset: 0, destinationBytesPerRow: rowBytes,
                      destinationBytesPerImage: rowBytes * height)
            blit.endEncoding()
            command.addCompletedHandler { command in
                let bytes = buffer.contents().assumingMemoryBound(to: UInt8.self)
                let pixels = (0..<height).reduce(into: (red: 0, green: 0, blue: 0)) { count, row in
                    for index in stride(from: row * rowBytes, to: row * rowBytes + width * 4, by: 4) {
                        let b = bytes[index], g = bytes[index + 1], r = bytes[index + 2]
                        guard bytes[index + 3] > 240 else { continue }
                        if b < 20 && g < 20 && r > 230 { count.red += 1 }
                        if b < 20 && g > 230 && r < 20 { count.green += 1 }
                        if b > 230 && g < 20 && r < 20 { count.blue += 1 }
                    }
                }
                DispatchQueue.main.async {
                    if let error = command.error { XCTFail(error.localizedDescription) }
                    if pixels.red > 200 && !found {
                        found = true
                        rendered.fulfill()
                    }
                    if pixels.blue > 200 && pixels.green <= 200 { presentedPartial = true }
                    if pixels.blue > 200 && pixels.green > 200 { presentedCommit = true }
                }
            }
        }
        defer { view.observeDrawable = nil }
        workspace.terminal("write", pane: pane.id, args: [
            "data": "printf '\\033[2J\\033[H\\033[48;2;255;0;0m  WINDOW-%s  \\033[0m\\n' PTY\r"
        ])
        wait(for: [rendered], timeout: 8)
        var text = ""
        pane.surface?.forEachCell { _, _, cell, _, _, _, _ in text += cell }
        XCTAssertTrue(text.contains("WINDOW-PTY"), pane.failure ?? "Missing private PTY marker")

        let surface = try XCTUnwrap(pane.surface)
        let partial = "\u{1b}[?2026h\u{1b}[2J\u{1b}[H\u{1b}[48;2;0;0;255m  PARTIAL WRITE  \u{1b}[0m"
        try surface.append(Data(partial.utf8))
        view.requestRender()
        RunLoop.main.run(until: Date().addingTimeInterval(0.45))
        XCTAssertFalse(presentedPartial, "The synchronized partial write reached a drawable")
        try surface.append(Data("\r\n\u{1b}[48;2;0;255;0m  COMMITTED WRITE  \u{1b}[0m\u{1b}[?2026l".utf8))
        let commitDeadline = Date().addingTimeInterval(1)
        while !presentedCommit && Date() < commitDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertTrue(presentedCommit, "Reset must present both synchronized writes together")
        XCTAssertFalse(presentedPartial)

        let timeoutStart = ProcessInfo.processInfo.systemUptime
        try surface.append(Data(partial.utf8))
        RunLoop.main.run(until: Date().addingTimeInterval(0.45))
        XCTAssertFalse(presentedPartial, "A second synchronized write must also be held")
        let timeoutDeadline = Date().addingTimeInterval(2)
        while !presentedPartial && Date() < timeoutDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        XCTAssertTrue(presentedPartial, "The synchronized write must be presented even without a reset")
        XCTAssertGreaterThanOrEqual(ProcessInfo.processInfo.systemUptime - timeoutStart, 0.9)
    }

    @MainActor
    func testKeptTerminalHidesCursorOnExitAndReopen() throws {
        let server = try LocalSpotServer(bundle: appBundle())
        defer { server.stop() }
        let control = try server.connect()
        defer { control.close() }
        let result = try control.request("session.create", ["initial_windows": [
            ["layout": ["block": ["flavor": "com.superlogical.terminal.shell",
                                  "options": ["shell": "none", "command": ["/bin/sh"],
                                              "exit": ["on_completion": false]]]]]
        ]])
        let session = try XCTUnwrap(result["session_id"] as? String)
        let windows = try XCTUnwrap(result["initial_windows"] as? [[String: Any]])
        let block = try XCTUnwrap((windows.first?["block_ids"] as? [String])?.first)
        _ = try control.request("session.attach", ["session_id": session])

        func visibleText(_ surface: TerminalSurface) -> String {
            var content = ""
            surface.forEachCell { _, _, text, _, _, _, _ in content += text }
            return content
        }

        let marker = "KEPT_READY"
        func openPane() throws -> TerminalPane {
            TerminalPane(block, stream: try TerminalStream(control: control, session: session, block: block))
        }
        func waitFor(_ condition: () -> Bool) {
            let deadline = Date().addingTimeInterval(5)
            while !condition(), Date() < deadline {
                RunLoop.main.run(until: Date().addingTimeInterval(0.01))
            }
            XCTAssertTrue(condition())
        }
        let pane = try openPane()
        let surface = try XCTUnwrap(pane.surface)
        func write(_ data: String) throws {
            _ = try control.request("com.superlogical.terminal.write", [
                "session_id": session, "block_id": block, "args": ["data": data]
            ])
        }
        try write("printf '\\033[?25h\\033[2 qKEPT_%s\\n' READY\r")
        waitFor { visibleText(surface).contains(marker) }
        XCTAssertNotNil(surface.cursor)
        try write("exit 7\r")
        waitFor { surface.childExited }
        XCTAssertTrue(visibleText(surface).contains(marker))
        XCTAssertNil(surface.cursor)
        XCTAssertNil(pane.failure)

        let reopened = try openPane()
        let restored = try XCTUnwrap(reopened.surface)
        waitFor { restored.childExited }
        XCTAssertTrue(visibleText(restored).contains(marker))
        XCTAssertNil(restored.cursor)
        XCTAssertNil(reopened.failure)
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
        defer { server.stop() }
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
            surface.forEachCell { _, row, text, _, _, _, _ in
                if lastRow != row { rendered += "\n"; lastRow = row }
                rendered += text
            }
        }
        XCTAssertTrue(rendered.contains(marker))

        let renderer = try TerminalMetalRenderer(device: XCTUnwrap(MTLCreateSystemDefaultDevice()))
        let frame = try renderer.renderOffscreen(surface: surface, width: 800, height: 240,
                                                cellSize: CGSize(width: 8, height: 16), fontSize: 12,
                                                origin: CGPoint(x: 8, y: 8), foreground: .black, background: .white)
        let bitmap = try XCTUnwrap(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: frame.width,
                                                  pixelsHigh: frame.height, bitsPerSample: 8, samplesPerPixel: 4,
                                                  hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                                                  bytesPerRow: 0, bitsPerPixel: 0))
        let bytes = try XCTUnwrap(bitmap.bitmapData)
        frame.getBytes(bytes, bytesPerRow: bitmap.bytesPerRow,
                       from: MTLRegionMake2D(0, 0, frame.width, frame.height), mipmapLevel: 0)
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

        try surface.append(Data("\u{1b}[0m\u{1b}[2J\u{1b}[H\u{1b}[31;44m█\u{1b}[0;38;2;204;204;204m█\u{1b}[0m\u{1b}[?25l".utf8))
        func colorFrame(_ options: TerminalColorOptions) throws -> [UInt8] {
            let texture = try renderer.renderOffscreen(surface: surface, width: 24, height: 18,
                                                       cellSize: CGSize(width: 8, height: 18), fontSize: 12,
                                                       foreground: .black, background: .white, colorOptions: options)
            var pixels = [UInt8](repeating: 0, count: 24 * 18 * 4)
            texture.getBytes(&pixels, bytesPerRow: 24 * 4, from: MTLRegionMake2D(0, 0, 24, 18), mipmapLevel: 0)
            return pixels
        }
        let standard = try colorFrame(.init())
        var palette = Array(repeating: UInt32(0), count: 16)
        palette[1] = 0x00ff00
        let overridden = try colorFrame(.init(textPalette: palette))
        let legible = try colorFrame(.init(minimumContrast: true))
        let first = (0..<18).flatMap { row in (0..<8).map { (row * 24 + $0) * 4 } }
        let second = first.map { $0 + 8 * 4 }
        XCTAssertTrue(first.contains { Int(overridden[$0 + 1]) > Int(standard[$0 + 1]) + 30 })
        XCTAssertTrue(first.contains { standard[$0 + 2] > 40 && overridden[$0...$0 + 3] == standard[$0...$0 + 3] })
        XCTAssertTrue(second.contains { Int(legible[$0]) + 50 < Int(standard[$0]) })
        let faded = try colorFrame(.init(textOpacity: 0.5))
        let hiddenText = try colorFrame(.init(textOpacity: 0))
        XCTAssertTrue(first.contains { standard[$0] > faded[$0] && faded[$0] > hiddenText[$0] })
        try surface.append(Data("\u{1b}[H\u{1b}[44m \u{1b}[0m".utf8))
        let backgroundOnly = try colorFrame(.init(textOpacity: 0))
        XCTAssertTrue(first.allSatisfy { hiddenText[$0...$0 + 3] == backgroundOnly[$0...$0 + 3] })

        try surface.append(Data("\u{1b}[2J\u{1b}[H\u{1b}[1;31m█\u{1b}[0;31m█\u{1b}[0;1;38;2;50;80;120m█\u{1b}[0m".utf8))
        let originalPalette = surface.themePalette
        var boldTestPalette = Array(repeating: UInt32(0), count: 16)
        boldTestPalette[1] = 0x800000
        boldTestPalette[9] = 0x00ff00
        surface.themePalette = boldTestPalette
        let normalBold = try colorFrame(.init())
        let brightBold = try colorFrame(.init(boldBrightColors: true))
        surface.themePalette = originalPalette
        let third = first.map { $0 + 16 * 4 }
        XCTAssertTrue(first.contains { Int(brightBold[$0 + 1]) > Int(normalBold[$0 + 1]) + 30 })
        XCTAssertTrue((second + third).allSatisfy { brightBold[$0...$0 + 3] == normalBold[$0...$0 + 3] })

        try surface.append(Data("\u{1b}[2J\u{1b}[H\u{1b}[48;2;255;0;0m \u{1b}[0;7m \u{1b}[0m\u{1b}[6 q\u{1b}[?25h".utf8))
        let frameTexture = try renderer.renderOffscreen(surface: surface, width: 32, height: 16,
                                                         cellSize: CGSize(width: 8, height: 8), fontSize: 12,
                                                         origin: CGPoint(x: 2, y: 2),
                                                         foreground: .white, background: .black)
        func pixel(_ x: Int, _ y: Int, in texture: MTLTexture = frameTexture) -> [UInt8] {
            var bytes = [UInt8](repeating: 0, count: 4)
            texture.getBytes(&bytes, bytesPerRow: 4, from: MTLRegionMake2D(x, y, 1, 1), mipmapLevel: 0)
            return bytes
        }
        XCTAssertEqual(pixel(1, 2), [0, 0, 0, 255])
        XCTAssertEqual(pixel(2, 2), [255, 0, 0, 255])
        XCTAssertEqual(pixel(9, 9), [255, 0, 0, 255])
        XCTAssertEqual(pixel(10, 2), [255, 255, 255, 255])
        XCTAssertNotEqual(pixel(18, 2), [0, 0, 0, 255])
        XCTAssertEqual(pixel(20, 2), [0, 0, 0, 255])
        XCTAssertEqual(pixel(2, 10), [0, 0, 0, 255])

        var glide = CursorGlide()
        let destination = CGPoint(x: 2, y: 3)
        XCTAssertEqual(glide.update(.zero, at: 1), .zero)
        XCTAssertEqual(glide.update(destination, at: 1.01), .zero)
        XCTAssertTrue(glide.isMoving)
        let halfway = try XCTUnwrap(glide.update(destination, at: 1.06))
        XCTAssertGreaterThan(halfway.x, 0)
        XCTAssertLessThan(halfway.x, destination.x)
        XCTAssertEqual(glide.update(destination, at: 1.12), destination)
        XCTAssertFalse(glide.isMoving)
        XCTAssertEqual(glide.update(.zero, at: nil), .zero)
        XCTAssertFalse(glide.isMoving)

        var comet = CursorComet()
        XCTAssertTrue(comet.update(.zero, at: 1).isEmpty)
        let trail = comet.update(CGPoint(x: 2, y: 0), at: 1.01)
        let trailFrame = try renderer.renderOffscreen(surface: surface, width: 32, height: 16,
                                                      cellSize: CGSize(width: 8, height: 8), fontSize: 12,
                                                      origin: CGPoint(x: 2, y: 2), foreground: .white,
                                                      background: .black, cursorComet: trail)
        XCTAssertNotEqual(pixel(8, 6, in: trailFrame), pixel(8, 6))
        XCTAssertTrue(comet.update(CGPoint(x: 2, y: 0), at: 1.24).isEmpty)

        try surface.append(Data("\u{1b}[1 q\u{1b}[?12h".utf8))
        let hidden = try renderer.renderOffscreen(surface: surface, width: 32, height: 16,
                                                   cellSize: CGSize(width: 8, height: 8), fontSize: 12,
                                                   origin: CGPoint(x: 2, y: 2), foreground: .white, background: .black,
                                                   blinkVisible: false)
        XCTAssertEqual(pixel(18, 2, in: hidden), [0, 0, 0, 255])
        let unfocused = try renderer.renderOffscreen(surface: surface, width: 32, height: 16,
                                                      cellSize: CGSize(width: 8, height: 8), fontSize: 12,
                                                      origin: CGPoint(x: 2, y: 2), foreground: .white, background: .black,
                                                      focused: false, blinkVisible: false)
        XCTAssertNotEqual(pixel(18, 2, in: unfocused), [0, 0, 0, 255])
        XCTAssertEqual(pixel(20, 5, in: unfocused), [0, 0, 0, 255])
        try assertBlockCursorOnlyChangesPixelsInItsOwnCell(surface: surface, renderer: renderer)

        let resize = "\u{1b}_rex1;\(stream.nonce);{\"type\":\"resize\",\"cols\":4,\"rows\":2,\"cell_width_px\":8,\"cell_height_px\":8}\u{1b}\\"
        let place = "\u{1b}[?25l\u{1b}[H\u{1b}_Ga=T,f=24,s=1,v=1,c=1,r=1,i=42,q=2;AP8A\u{1b}\\"
        try surface.append(Data((resize + place).utf8))
        let kittyFrame = try renderer.renderOffscreen(surface: surface, width: 32, height: 16,
                                                       cellSize: CGSize(width: 8, height: 8), fontSize: 12,
                                                       origin: CGPoint(x: 2, y: 2), foreground: .white, background: .black)
        XCTAssertEqual(pixel(5, 5, in: kittyFrame), [0, 255, 0, 255])
        let pngPlace = "\u{1b}[1;2H\u{1b}_Ga=T,f=100,c=1,r=1,i=43,q=2;" +
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==" +
            "\u{1b}\\"
        try surface.append(Data(pngPlace.utf8))
        let pngFrame = try renderer.renderOffscreen(surface: surface, width: 32, height: 16,
                                                      cellSize: CGSize(width: 8, height: 8), fontSize: 12,
                                                      origin: CGPoint(x: 2, y: 2), foreground: .white, background: .black)
        XCTAssertEqual(pixel(13, 5, in: pngFrame), [255, 0, 0, 255])

        try surface.append(Data("\u{1b}[2;1HA\u{301}界".utf8))
        var widths: [String: Int] = [:]
        surface.forEachCell { _, _, text, _, _, _, width in widths[text] = width }
        XCTAssertEqual(widths["A\u{301}"], 1)
        XCTAssertEqual(widths["界"], 2)

        surface.defaultCursorShape = .bar
        try surface.append(Data("\u{1b}[?25h\u{1b}[0 q".utf8))
        surface.forEachCell { _, _, _, _, _, _, _ in }
        XCTAssertEqual(surface.cursor?.visual_style, GHOSTTY_CURSOR_STYLE_BAR)
        try surface.append(Data("\u{1b}[4 q".utf8))
        surface.forEachCell { _, _, _, _, _, _, _ in }
        XCTAssertEqual(surface.cursor?.visual_style, GHOSTTY_CURSOR_STYLE_UNDERLINE)
        surface.forceCursorShape = true
        surface.defaultCursorShape = .block
        let forcedCursor = try renderer.renderOffscreen(surface: surface, width: 32, height: 16,
                                                         cellSize: CGSize(width: 8, height: 8), fontSize: 12,
                                                         foreground: .white, background: .black)
        let cursor = try XCTUnwrap(surface.cursor)
        XCTAssertEqual(cursor.visual_style, GHOSTTY_CURSOR_STYLE_BLOCK)
        XCTAssertNotEqual(pixel(Int(cursor.viewport_x) * 8 + 4, Int(cursor.viewport_y) * 8 + 3, in: forcedCursor),
                          [0, 0, 0, 255])
        surface.forceCursorShape = false
        XCTAssertEqual(surface.cursor?.visual_style, GHOSTTY_CURSOR_STYLE_UNDERLINE)
    }
}
