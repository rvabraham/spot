import XCTest

final class TailscaleSetupTests: XCTestCase {
    func testSignInArgumentsKeepOptionsSeparateAndDoNotResetPreferences() throws {
        let options = TailscaleCLI.Options(hostname: "test-spot", tags: "tag:spot,tag:dev",
                                           controlServer: "https://tailnet.example")
        XCTAssertEqual(try options.arguments(), [
            "up", "--timeout=8s", "--hostname=test-spot", "--advertise-tags=tag:spot,tag:dev",
            "--login-server=https://tailnet.example"
        ])
        XCTAssertEqual(try TailscaleCLI.Options().arguments(), ["up", "--timeout=8s"])
        XCTAssertThrowsError(try TailscaleCLI.Options(controlServer: "http://tailnet.example").arguments())
    }

    func testStatusDecodesTailnetAddressAndChecksBrowserDestination() throws {
        let connected = try JSONDecoder().decode(TailscaleCLI.Status.self, from: Data(
            #"{"BackendState":"Running","AuthURL":"","Self":{"DNSName":"spot.example.ts.net."}}"#.utf8))
        XCTAssertTrue(connected.isRunning)
        XCTAssertEqual(connected.address, "spot.example.ts.net")

        let login = TailscaleCLI.Status(BackendState: "NeedsLogin", AuthURL: "https://login.tailscale.com/a/test",
                                       SelfDevice: nil)
        XCTAssertFalse(login.isRunning)
        XCTAssertEqual(login.notification, .signIn)
        XCTAssertEqual(login.signInURL(controlServer: nil)?.host, "login.tailscale.com")
        XCTAssertNil(login.signInURL(controlServer: URL(string: "https://tailnet.example")))
        let unknown = TailscaleCLI.Status(BackendState: "NeedsLogin", AuthURL: "https://tailscale.com.example/a/test",
                                         SelfDevice: nil)
        XCTAssertNil(unknown.signInURL(controlServer: nil))
    }

    func testDeviceApprovalAndFailureNotificationsHaveIndependentPreferences() throws {
        let approval = try JSONDecoder().decode(TailscaleCLI.Status.self, from: Data(
            #"{"BackendState":"NeedsMachineAuth"}"#.utf8))
        XCTAssertEqual(approval.notification, .deviceApproval)
        let suite = "Spot.TailscaleNotificationTests.\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        XCTAssertTrue(TailscaleNotification.deviceApproval.isEnabled(in: defaults))
        defaults.set(false, forKey: TailscaleNotification.deviceApproval.preferenceKey)
        XCTAssertFalse(TailscaleNotification.deviceApproval.isEnabled(in: defaults))
        XCTAssertTrue(TailscaleNotification.failure.isEnabled(in: defaults))
        XCTAssertTrue(TailscaleNotification.signIn.isEnabled(in: defaults))
    }
}
