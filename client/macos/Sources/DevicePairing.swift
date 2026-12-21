import CoreImage.CIFilterBuiltins
import Darwin
import OSLog
import SwiftUI

enum DevicePairingCommand {
    case status, open, close, confirm(String), reject(String), remove(String), enableTailscale, loginTailscale

    var opensInvitation: Bool {
        if case .open = self { return true }
        return false
    }

    var readsStatus: Bool {
        if case .status = self { return true }
        return false
    }

    var method: String {
        switch self {
        case .status: "server.status"
        case .open: "server.pairing.open"
        case .close: "server.pairing.close"
        case .confirm: "server.pairing.confirm"
        case .reject: "server.pairing.reject"
        case .remove: "server.pairing.remove"
        case .enableTailscale: "server.tailscale.enable"
        case .loginTailscale: "server.tailscale.login"
        }
    }

    var payload: [String: String] {
        switch self {
        case .confirm(let id), .reject(let id), .remove(let id): ["device_id": id]
        default: [:]
        }
    }
}

typealias DevicePairingRequest = (DevicePairingCommand, @escaping (Result<DevicePairingReply, Error>) -> Void) -> Void

enum PairingInvitation {
    static func helper(in bundle: Bundle) -> URL {
        ServerVersions.bundledHelper(in: bundle).appendingPathComponent("Contents/MacOS/spot")
    }

    static func link(from url: URL) -> String? {
        guard var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.scheme == "rex" || parts.scheme == "spot",
              parts.host == "pair", parts.path.isEmpty, parts.user == nil, parts.password == nil,
              parts.port == nil, parts.fragment == nil, parts.query != nil else { return nil }
        parts.scheme = "rex"
        return parts.string
    }

    static func link(from address: String) -> String? {
        URL(string: address.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { link(from: $0) }
    }
}

struct PairingJoinContext {
    let helper: URL
    let state: URL
}

struct PairingJoinView: View {
    private static let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "Spot", category: "DevicePairing")
    let helper: URL
    let state: URL
    let connect: (URL, String) throws -> Void
    let invitation: String
    let goBack: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var process: Process?
    @State private var approval: String?
    @State private var error: String?

    private struct Reply: Decodable {
        let label: String
        let code: String?
        let endpoint: URL?
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Add Remote Host").font(.headline)
            if let approval {
                Text(approval).font(.title.monospacedDigit())
                Text("Check that the server shows the same code, then confirm there.")
            } else if error == nil {
                ProgressView("Contacting the server…")
            }
            if let error { Text(error).foregroundStyle(.red) }
            HStack {
                Spacer()
                Button(error == nil ? "Cancel" : "Back", action: goBack).keyboardShortcut(.cancelAction)
            }
        }
        .padding(20)
        .frame(width: 460)
        .onAppear(perform: join)
        .onDisappear {
            if let process, process.isRunning { process.terminate() }
            process = nil
        }
    }

    private func join() {
        Self.logger.notice("Add Remote Host accepted a pairing invitation")
        let child = Process()
        let input = Pipe()
        let output = Pipe()
        child.executableURL = helper
        child.arguments = ["__internal", "pair-join", state.path]
        child.standardInput = input
        child.standardOutput = output
        child.standardError = FileHandle.nullDevice
        Self.logger.notice("Starting pair-join; helper executable: \(FileManager.default.isExecutableFile(atPath: helper.path))")
        do {
            try child.run()
            Self.logger.notice("Pair-join started with PID \(child.processIdentifier)")
            process = child
            try input.fileHandleForWriting.write(contentsOf: Data(invitation.utf8))
            try input.fileHandleForWriting.close()
        } catch {
            let failure = error as NSError
            Self.logger.error("Pair-join launch or input failed: \(failure.domain, privacy: .public) code \(failure.code)")
            try? input.fileHandleForWriting.close()
            if child.isRunning { child.terminate() }
            process = nil
            self.error = "Could not start device pairing."
            return
        }
        DispatchQueue.global(qos: .userInitiated).async {
            var buffer = Data()
            var joined: Reply?
            while true {
                let chunk = output.fileHandleForReading.availableData
                if chunk.isEmpty { break }
                buffer.append(chunk)
                while let newline = buffer.firstIndex(of: 10) {
                    let reply = try? JSONDecoder().decode(Reply.self, from: buffer.prefix(upTo: newline))
                    buffer.removeSubrange(...newline)
                    guard let reply else { continue }
                    if let code = reply.code {
                        Self.logger.notice("Pair-join received an approval challenge")
                        DispatchQueue.main.async { if process === child { approval = code } }
                    } else if reply.endpoint != nil { joined = reply }
                }
            }
            child.waitUntilExit()
            Self.logger.notice("Pair-join exited with status \(child.terminationStatus); returned endpoint: \(joined != nil)")
            let result = child.terminationStatus == 0 ? joined : nil
            DispatchQueue.main.async {
                guard process === child else { return }
                process = nil
                approval = nil
                if let result, let address = result.endpoint {
                    do {
                        try connect(address, result.label)
                        dismiss()
                    } catch {
                        self.error = error.localizedDescription
                    }
                } else {
                    error = "Could not pair with the server. Ask for a new link and try again."
                }
            }
        }
    }
}

enum RemoteTransport {
    case ssh(SSHRemoteTransport)
    case proxied(ProxiedRemoteTransport)
    case unix(String)

    func connect(reconnectToken: String? = nil, onDisconnect: @escaping () -> Void,
                 onEvent: @escaping (ControlConnection.Object) -> Void) throws -> ControlConnection {
        switch self {
        case .ssh(let transport):
            try transport.connect(reconnectToken: reconnectToken, onDisconnect: onDisconnect, onEvent: onEvent)
        case .proxied(let transport):
            try transport.connect(reconnectToken: reconnectToken, onDisconnect: onDisconnect, onEvent: onEvent)
        case .unix(let path):
            try ControlConnection(path: path, reconnectToken: reconnectToken, onDisconnect: onDisconnect, onEvent: onEvent)
        }
    }
}

final class ProxiedRemoteTransport {
    private let directory: URL
    private let process = Process()
    private let lifetime = Pipe()
    private let path: String
    private let startupError: String

    convenience init(helper: URL, state: URL, endpoint: URL) throws {
        try self.init(helper: helper, arguments: ["pair-proxy", state.path, endpoint.absoluteString],
                      startupError: "Could not start the paired-device connection. Check that this Mac has paired with that server.")
    }

    convenience init(helper: URL, webEndpoint: URL) throws {
        try self.init(helper: helper, arguments: ["websocket-proxy", webEndpoint.absoluteString],
                      startupError: "Could not start the connection to the remote server.")
    }

    private init(helper: URL, arguments: [String], startupError: String) throws {
        var template = Array("/tmp/spot-web-proxy.XXXXXXXX".utf8CString)
        guard mkdtemp(&template) != nil else { throw SpotError.message("Could not create a private remote socket directory.") }
        directory = URL(fileURLWithPath: String(cString: template), isDirectory: true)
        path = directory.appendingPathComponent("s").path
        self.startupError = startupError
        process.executableURL = helper
        process.arguments = ["__internal"] + arguments + [path]
        process.standardInput = lifetime
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        do {
            try process.run()
        } catch {
            try? FileManager.default.removeItem(at: directory)
            throw error
        }
    }

    func connect(reconnectToken: String? = nil, onDisconnect: @escaping () -> Void,
                 onEvent: @escaping (ControlConnection.Object) -> Void) throws -> ControlConnection {
        let deadline = ProcessInfo.processInfo.systemUptime + 5
        while process.isRunning, ProcessInfo.processInfo.systemUptime < deadline {
            if let pid = try UnixWebSocket.localPeerPID(path) {
                guard pid == process.processIdentifier else { throw SpotError.message("Unexpected remote socket owner.") }
                return try ControlConnection(path: path, expectedPeerPID: pid, reconnectToken: reconnectToken,
                                             onDisconnect: onDisconnect, onEvent: onEvent)
            }
            Thread.sleep(forTimeInterval: 0.025)
        }
        throw SpotError.message(startupError)
    }

    deinit {
        try? lifetime.fileHandleForWriting.close()
        if process.isRunning {
            process.terminate()
            process.waitUntilExit()
        }
        try? FileManager.default.removeItem(at: directory)
    }
}

struct DevicePairingReply: Decodable {
    let pairing: Status?
    let link: String?
    let tailscale: Tailscale?

    struct Tailscale: Decodable {
        let state: String
        let auth_url: String?
        let control_url: String?
        let error: String?

        var isRunning: Bool { state == "running" }

        var signInURL: URL? {
            let status = TailscaleCLI.Status(BackendState: state, AuthURL: auth_url, SelfDevice: nil)
            return status.signInURL(controlServer: control_url.flatMap(URL.init(string:)))
        }
    }

    struct Status: Decodable {
        let state: String
        let error: String?
        let open_until: String?
        let request: Approval?
        let devices: [Device]?
    }

    struct Approval: Decodable {
        let device_id: String
        let name: String
        let code: String
    }

    struct Device: Decodable, Identifiable {
        let id: String
        let name: String
        let connected: Bool
    }
}

struct DevicePairingSheet: View {
    let request: DevicePairingRequest
    @Environment(\.dismiss) private var dismiss
    @State private var status: DevicePairingReply.Status?
    @State private var link: String?
    @State private var qr: CGImage?
    @State private var error: String?
    @State private var busy = false
    @State private var tailscale: DevicePairingReply.Tailscale?
    @State private var wantsSignIn = false
    @State private var visible = false
    @State private var ownsInvitation = false
    @State private var didTryOpen = false
    @State private var signedIn = false
    @State private var continued = false

    var body: some View {
        Group {
            if continued {
                pairing
            } else {
                VStack(spacing: 14) {
                    Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 56, height: 56)
                    Text("Get Spot for iOS and iPadOS").font(.headline)
                    Text("Open Spot on your iPhone or iPad to pair with this Mac.")
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    Divider()
                    HStack {
                        Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                        Spacer()
                        Button("Continue") { continued = true }
                            .keyboardShortcut(.defaultAction)
                            .buttonStyle(.borderedProminent)
                    }
                }
                .padding(22)
            }
        }
        .frame(width: 480)
    }

    private var pairing: some View {
        VStack(spacing: 0) {
            HStack(spacing: 14) {
                Image(systemName: "desktopcomputer.and.macbook").font(.system(size: 25))
                VStack(alignment: .leading) {
                    Text("Pair Device").font(.headline)
                    Text("Tap “Pair via QR Code” in Spot on your other device.")
                        .font(.subheadline).foregroundStyle(.secondary)
                }
                Spacer()
            }
            .padding(18)
            Divider()
            Group {
                if tailscale?.isRunning == true {
                    invitation
                } else {
                    VStack(spacing: 10) {
                        Image(systemName: "globe").font(.title2)
                        Text("Sign In to Tailscale").font(.headline)
                        Text("Spot has its own Tailscale connection, separate from the Tailscale app. Sign in to pair your other devices.")
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                        Button("Sign In…") { signIn() }
                            .buttonStyle(.borderedProminent).buttonBorderShape(.capsule)
                            .disabled(busy || tailscale == nil || tailscale?.state == "starting")
                        if let problem = error ?? tailscale?.error {
                            Text(problem).font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
            }
            .padding(22)
            Divider()
            Button("Done") { dismiss() }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.borderedProminent).buttonBorderShape(.capsule)
                .frame(maxWidth: .infinity, alignment: .trailing)
                .padding(14)
        }
        .onAppear { visible = true }
        .task {
            send(.status)
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(1)) } catch { return }
                if !busy { send(.status) }
            }
        }
        .task(id: tailscale?.isRunning == true) {
            signedIn = tailscale?.isRunning == true
            guard signedIn else {
                closeInvitation()
                didTryOpen = false
                return
            }
            if !didTryOpen {
                didTryOpen = true
                send(.open)
            }
        }
        .onDisappear {
            visible = false
            closeInvitation()
        }
    }

    private var invitation: some View {
        VStack(spacing: 12) {
            if let approval = status?.request, ownsInvitation {
                Text("Pair with \(approval.name)?").font(.headline)
                Text("Verify this code matches the one on your other device.")
                    .foregroundStyle(.secondary)
                Text(approval.code).font(.title.monospacedDigit())
                HStack {
                    Button("Reject", role: .destructive) { send(.reject(approval.device_id)) }
                    Button("Confirm") { send(.confirm(approval.device_id)) }.buttonStyle(.borderedProminent)
                }
                .disabled(busy)
            } else if let link, let qr {
                Image(decorative: qr, scale: 1)
                    .resizable().interpolation(.none)
                    .frame(width: 180, height: 180)
                    .padding(10).background(.white)
                    .accessibilityLabel("Pairing QR code")
                Button("Copy Link") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(link, forType: .string)
                }
            } else if busy && status == nil {
                ProgressView().controlSize(.small)
            } else {
                Button("New Pairing Link") { send(.open) }.disabled(busy)
            }
            if let problem = error ?? status?.error {
                Text(problem).font(.subheadline).foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
            ForEach(status?.devices ?? []) { device in
                HStack {
                    Text(device.name)
                    if device.connected {
                        Text("Connected").font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button("Remove", role: .destructive) { send(.remove(device.id)) }
                        .disabled(busy)
                }
            }
        }
        .frame(maxWidth: .infinity)
    }

    private func closeInvitation() {
        guard ownsInvitation else { return }
        ownsInvitation = false
        link = nil
        qr = nil
        request(.close) { _ in }
    }

    private func signIn() {
        wantsSignIn = true
        if let url = tailscale?.signInURL {
            wantsSignIn = false
            NSWorkspace.shared.open(url)
        } else {
            send(tailscale?.state == "disabled" ? .enableTailscale : .loginTailscale)
        }
    }

    private func send(_ command: DevicePairingCommand) {
        guard !busy else { return }
        if !command.readsStatus {
            busy = true
            error = nil
        }
        request(command) { result in
            if !command.readsStatus { busy = false }
            switch result {
            case .success(let reply):
                if command.opensInvitation && (!visible || !signedIn) {
                    request(.close) { _ in }
                    return
                }
                guard visible else { return }
                if let tailnet = reply.tailscale {
                    tailscale = tailnet
                    if wantsSignIn, let url = tailnet.signInURL {
                        wantsSignIn = false
                        NSWorkspace.shared.open(url)
                    }
                }
                if let pairing = reply.pairing { status = pairing }
                if command.opensInvitation {
                    ownsInvitation = reply.link != nil
                    link = reply.link
                    qr = reply.link.flatMap(Self.makeQR)
                }
                if let pairing = reply.pairing, pairing.open_until == nil {
                    ownsInvitation = false
                    link = nil
                    qr = nil
                }
            case .failure(let failure):
                if command.readsStatus && tailscale != nil { return }
                if visible { error = failure.localizedDescription }
            }
        }
    }

    static func makeQR(_ link: String) -> CGImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(link.utf8)
        guard let output = filter.outputImage else { return nil }
        return CIContext().createCGImage(output, from: output.extent)
    }
}
