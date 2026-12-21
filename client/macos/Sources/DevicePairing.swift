import CoreImage.CIFilterBuiltins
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

    var body: some View {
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
                        Text("Sign in to pair your other devices.")
                            .foregroundStyle(.secondary)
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
        .frame(width: 480)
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
