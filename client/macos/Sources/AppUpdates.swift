import AppKit
import Sparkle

final class AppUpdates: NSObject, ObservableObject, SPUUserDriver, SPUUpdaterDelegate {
    enum Channel: String, CaseIterable {
        case stable, preview, snapshot
        var title: String { rawValue.capitalized }
        var detail: String {
            switch self {
            case .stable: "Releases for everyone."
            case .preview: "Tagged builds for testers."
            case .snapshot: "Builds from every commit that passes CI."
            }
        }
    }

    enum Automation: String, CaseIterable {
        case notify, download, install
    }

    enum CheckFrequency: String, CaseIterable {
        case hourly = "Every Hour"
        case daily = "Every Day (default)"
        case weekly = "Every Week"
        case manual = "Manually"

        var interval: TimeInterval? {
            switch self {
            case .hourly: 3_600
            case .daily: 86_400
            case .weekly: 604_800
            case .manual: nil
            }
        }
    }

    enum State: Equatable {
        case idle, checking, current, available(String), downloading(String), ready(String), installing(String), failed(String)

        var title: String {
            switch self {
            case .idle: "Software Update"
            case .checking: "Checking for Updates…"
            case .current: "Spot is up to date"
            case .available(let version): "Spot \(version) is available"
            case .downloading(let version): "Downloading Spot \(version)…"
            case .ready(let version): "Spot \(version) is ready to install"
            case .installing(let version): "Installing Spot \(version)…"
            case .failed: "Could Not Check for Updates"
            }
        }

        var phase: String {
            switch self {
            case .idle: "idle"
            case .checking: "checking"
            case .current: "up_to_date"
            case .available: "available"
            case .downloading: "downloading"
            case .ready: "ready"
            case .installing: "installing"
            case .failed: "failed"
            }
        }
    }

    private let bundle: Bundle
    private let baseURL: URL
    private let defaults: UserDefaults
    private let isIdle: () -> Bool
    private lazy var updater = SPUUpdater(hostBundle: bundle, applicationBundle: bundle, userDriver: self, delegate: self)
    private var started = false
    private var manualResult: ((State) -> Void)?
    private var updateReply: ((SPUUserUpdateChoice) -> Void)?
    private var cancel: (() -> Void)?
    private var candidate: String?
    private var downloadOnly = false
    private var installWhenReady = false
    @Published private(set) var state = State.idle
    @Published private(set) var progress: Double?
    @Published private(set) var channel: Channel
    @Published private(set) var automation: Automation
    @Published private(set) var lastCheck: Date?
    @Published private(set) var idleInstallRequested = false

    init(bundle: Bundle = .main, baseURL: URL = URL(string: "https://rvabraham.github.io/spot")!,
         defaults: UserDefaults = .standard,
         isIdle: @escaping () -> Bool = {
             NSApplication.shared.isHidden || !NSApplication.shared.windows.contains { $0.isVisible && !$0.isMiniaturized }
         }) {
        self.bundle = bundle
        self.baseURL = baseURL
        self.defaults = defaults
        self.isIdle = isIdle
        channel = defaults.string(forKey: "AppUpdates.channel").flatMap(Channel.init(rawValue:)) ?? .stable
        automation = defaults.string(forKey: "AppUpdates.automation").flatMap(Automation.init(rawValue:)) ?? .notify
    }

    var configured: Bool {
        guard let key = bundle.object(forInfoDictionaryKey: "SUPublicEDKey") as? String,
              Data(base64Encoded: key)?.count == 32 else { return false }
        return bundle.object(forInfoDictionaryKey: "SURequireSignedFeed") as? Bool == true
    }

    var feed: URL { baseURL.appendingPathComponent("channel-" + channel.rawValue).appendingPathComponent("appcast.xml") }

    var checkFrequency: CheckFrequency {
        guard updater.automaticallyChecksForUpdates else { return .manual }
        return CheckFrequency.allCases.first { $0.interval == updater.updateCheckInterval } ?? .daily
    }

    func setCheckFrequency(_ frequency: CheckFrequency) {
        objectWillChange.send()
        if let interval = frequency.interval { updater.updateCheckInterval = interval }
        updater.automaticallyChecksForUpdates = frequency.interval != nil
    }

    func start() {
        guard configured, !started else { return }
        do {
            try updater.start()
            started = true
            for name in [NSWindow.willCloseNotification, NSWindow.didMiniaturizeNotification, NSApplication.didHideNotification] {
                NotificationCenter.default.addObserver(self, selector: #selector(windowVisibilityChanged), name: name, object: nil)
            }
        } catch {
            state = .failed(error.localizedDescription)
        }
    }

    @objc private func windowVisibilityChanged(_ notification: Notification) {
        DispatchQueue.main.async { [weak self] in self?.considerIdleInstall() }
    }

    var canCheck: Bool {
        guard configured else { return false }
        switch state {
        case .checking, .downloading, .ready, .installing: return false
        default: return !started || updater.canCheckForUpdates
        }
    }

    var canInstall: Bool {
        switch state {
        case .available, .ready: configured && (updateReply != nil || (started && updater.canCheckForUpdates))
        default: false
        }
    }

    var canChangeChannel: Bool {
        switch state {
        case .checking, .downloading, .installing: false
        default: true
        }
    }

    @discardableResult
    func check(quiet: Bool, result: ((State) -> Void)? = nil) -> Bool {
        guard canCheck else { return false }
        start()
        guard started else { return false }
        if let reply = updateReply {
            updateReply = nil
            reply(.dismiss)
        }
        guard updater.canCheckForUpdates else { return false }
        manualResult = result
        candidate = nil
        state = .checking
        if quiet { updater.checkForUpdateInformation() }
        else { updater.checkForUpdates() }
        return true
    }

    @discardableResult
    func install(whenIdle: Bool = false, download: Bool = false) -> Bool {
        guard canInstall, updateReply != nil || updater.canCheckForUpdates else { return false }
        idleInstallRequested = whenIdle
        downloadOnly = download || whenIdle
        installWhenReady = !downloadOnly
        if let reply = updateReply {
            if case .ready = state, downloadOnly {
                considerIdleInstall()
            } else {
                proceed(reply)
            }
        } else if updater.canCheckForUpdates {
            state = .checking
            updater.checkForUpdates()
        } else {
            return false
        }
        return true
    }

    func considerIdleInstall() {
        guard idleInstallRequested, isIdle(), case .ready = state, let reply = updateReply else { return }
        proceed(reply)
    }

    @discardableResult
    func setChannel(_ channel: Channel) -> Bool {
        guard canChangeChannel else { return false }
        guard self.channel != channel else { return true }
        let reply = updateReply
        updateReply = nil
        let cancel = cancel
        self.cancel = nil
        self.channel = channel
        defaults.set(channel.rawValue, forKey: "AppUpdates.channel")
        manualResult = nil
        candidate = nil
        idleInstallRequested = false
        installWhenReady = false
        downloadOnly = false
        state = .idle
        lastCheck = nil
        reply?(.dismiss)
        cancel?()
        return true
    }

    func setAutomation(_ automation: Automation) {
        self.automation = automation
        defaults.set(automation.rawValue, forKey: "AppUpdates.automation")
    }

    var status: [String: Any] {
        let current = ["build": bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "",
                       "version": bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""]
        let downloaded: Bool
        switch state {
        case .ready, .installing: downloaded = true
        default: downloaded = false
        }
        var status: [String: Any] = [
            "current": current, "channel": channel.rawValue, "automation": automation.rawValue,
            "configured": configured, "feed_url": feed.absoluteString,
            "automatic_checks": started && updater.automaticallyChecksForUpdates,
            "automatic_downloads": automation != .notify, "update_downloaded": downloaded,
            "install_requested": idleInstallRequested || installWhenReady, "phase": state.phase
        ]
        if let lastCheck { status["last_check"] = ISO8601DateFormatter().string(from: lastCheck) }
        return status
    }

    private func proceed(_ reply: (SPUUserUpdateChoice) -> Void) {
        updateReply = nil
        idleInstallRequested = false
        reply(.install)
    }

    private func finish(_ state: State) {
        self.state = state
        lastCheck = Date()
        let result = manualResult
        manualResult = nil
        result?(state)
    }

    func feedURLString(for updater: SPUUpdater) -> String? { feed.absoluteString }
    func allowedChannels(for updater: SPUUpdater) -> Set<String> { [channel.rawValue] }
    func updaterShouldPromptForPermissionToCheck(forUpdates updater: SPUUpdater) -> Bool { false }

    func updater(_ updater: SPUUpdater, didFindValidUpdate item: SUAppcastItem) {
        guard !item.isInformationOnlyUpdate else { return }
        candidate = item.displayVersionString
        finish(.available(item.displayVersionString))
    }

    func updaterDidNotFindUpdate(_ updater: SPUUpdater, error: Error) {
        finish(.current)
    }

    func updater(_ updater: SPUUpdater, didAbortWithError error: Error) {
        let error = error as NSError
        if error.domain == SUSparkleErrorDomain, error.code == Int(SUError.noUpdateError.rawValue) { return }
        guard state != .idle else { return }
        finish(.failed(error.localizedDescription))
    }

    func show(_ request: SPUUpdatePermissionRequest, reply: @escaping (SUUpdatePermissionResponse) -> Void) {
        reply(SUUpdatePermissionResponse(automaticUpdateChecks: configured, sendSystemProfile: false))
    }

    func showUserInitiatedUpdateCheck(cancellation: @escaping () -> Void) { cancel = cancellation }

    func showUpdateFound(with item: SUAppcastItem, state updateState: SPUUserUpdateState,
                         reply: @escaping (SPUUserUpdateChoice) -> Void) {
        cancel = nil
        guard !item.isInformationOnlyUpdate else { reply(.dismiss); return }
        candidate = item.displayVersionString
        updateReply = reply
        if updateState.stage == .notDownloaded {
            if installWhenReady || downloadOnly {
                let wait = idleInstallRequested
                proceed(reply)
                idleInstallRequested = wait
            } else if !updateState.userInitiated && automation != .notify {
                downloadOnly = true
                idleInstallRequested = automation == .install
                updateReply = nil
                reply(.install)
            }
        } else {
            state = .ready(item.displayVersionString)
            considerIdleInstall()
        }
    }

    func showUpdateReleaseNotes(with downloadData: SPUDownloadData) {}
    func showUpdateReleaseNotesFailedToDownloadWithError(_ error: Error) {}
    func showUpdateNotFoundWithError(_ error: Error, acknowledgement: @escaping () -> Void) {
        finish(.current)
        acknowledgement()
    }
    func showUpdaterError(_ error: Error, acknowledgement: @escaping () -> Void) {
        if state != .idle { finish(.failed(error.localizedDescription)) }
        acknowledgement()
    }
    func showDownloadInitiated(cancellation: @escaping () -> Void) {
        cancel = cancellation
        progress = nil
        state = .downloading(candidate ?? "")
    }
    private var expectedBytes: UInt64 = 0
    private var downloadedBytes: UInt64 = 0
    func showDownloadDidReceiveExpectedContentLength(_ expectedContentLength: UInt64) {
        expectedBytes = expectedContentLength
        downloadedBytes = 0
    }
    func showDownloadDidReceiveData(ofLength length: UInt64) {
        downloadedBytes += length
        if expectedBytes > 0 { progress = min(1, Double(downloadedBytes) / Double(expectedBytes)) }
    }
    func showDownloadDidStartExtractingUpdate() { cancel = nil; progress = nil }
    func showExtractionReceivedProgress(_ progress: Double) { self.progress = progress }
    func showReady(toInstallAndRelaunch reply: @escaping (SPUUserUpdateChoice) -> Void) {
        cancel = nil
        updateReply = reply
        state = .ready(candidate ?? "")
        if installWhenReady { proceed(reply) }
        else { considerIdleInstall() }
    }
    func showInstallingUpdate(withApplicationTerminated applicationTerminated: Bool,
                              retryTerminatingApplication: @escaping () -> Void) {
        state = .installing(candidate ?? "")
    }
    func showUpdateInstalledAndRelaunched(_ relaunched: Bool, acknowledgement: @escaping () -> Void) {
        finish(.current)
        acknowledgement()
    }
    func dismissUpdateInstallation() {
        cancel = nil
        updateReply = nil
        installWhenReady = false
        downloadOnly = false
    }
    func showUpdateInFocus() {}
}
