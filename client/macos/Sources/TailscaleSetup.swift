import SwiftUI

struct TailscaleCLI: Sendable {
    struct Status: Decodable, Sendable {
        struct Device: Decodable, Sendable {
            let DNSName: String?
        }

        let BackendState: String
        let AuthURL: String?
        let SelfDevice: Device?

        enum CodingKeys: String, CodingKey {
            case BackendState, AuthURL
            case SelfDevice = "Self"
        }

        var isRunning: Bool { BackendState == "Running" }
        var address: String? { SelfDevice?.DNSName?.trimmingCharacters(in: CharacterSet(charactersIn: ".")) }
        var notification: TailscaleNotification? {
            switch BackendState {
            case "NeedsMachineAuth": .deviceApproval
            case "NeedsLogin": .signIn
            default: nil
            }
        }

        func signInURL(controlServer: URL?) -> URL? {
            guard let AuthURL, let url = URL(string: AuthURL), let host = url.host?.lowercased(),
                  url.scheme == "https", url.user == nil, url.password == nil else { return nil }
            let trusted = controlServer.map { host == $0.host?.lowercased() }
                ?? (host == "tailscale.com" || host.hasSuffix(".tailscale.com"))
            return trusted ? url : nil
        }
    }

    struct Options {
        var hostname = ""
        var tags = ""
        var controlServer = ""

        var controlURL: URL? {
            guard let url = URL(string: controlServer), url.scheme == "https",
                  let host = url.host, !host.isEmpty, url.user == nil, url.password == nil,
                  url.query == nil, url.fragment == nil else { return nil }
            return url
        }

        func arguments() throws -> [String] {
            var result = ["up", "--timeout=8s"]
            if !hostname.isEmpty { result.append("--hostname=\(hostname)") }
            if !tags.isEmpty { result.append("--advertise-tags=\(tags)") }
            if !controlServer.isEmpty {
                guard let controlURL else { throw SpotError.message("Enter a valid HTTPS control server URL.") }
                result.append("--login-server=\(controlURL.absoluteString)")
            }
            return result
        }
    }

    let executable: URL

    static func detect() -> Self? {
        let workspace = NSWorkspace.shared
        let appURLs = ["io.tailscale.ipn.macsys", "io.tailscale.ipn.macos"]
            .compactMap { workspace.urlForApplication(withBundleIdentifier: $0) }
        let bundled = (appURLs + [URL(fileURLWithPath: "/Applications/Tailscale.app")])
            .map { $0.appendingPathComponent("Contents/MacOS/Tailscale") }
        let standalone = ["/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale", "/usr/bin/tailscale"]
            .map { URL(fileURLWithPath: $0) }
        return (bundled + standalone).first { FileManager.default.isExecutableFile(atPath: $0.path) }
            .map { Self(executable: $0) }
    }

    func status() throws -> Status {
        let (data, _) = try run(["status", "--json"])
        return try JSONDecoder().decode(Status.self, from: data)
    }

    func signIn(arguments: [String]) throws -> Status {
        let (_, exitCode) = try run(arguments)
        let state = try status()
        guard exitCode == 0 || state.isRunning || state.notification == .deviceApproval || state.AuthURL?.isEmpty == false else {
            throw SpotError.message("Tailscale couldn’t connect. Open Tailscale to check its status and try again.")
        }
        return state
    }

    private func run(_ arguments: [String]) throws -> (Data, Int32) {
        let process = Process()
        let output = Pipe()
        process.executableURL = executable
        process.arguments = arguments
        var environment = ProcessInfo.processInfo.environment
        environment["TAILSCALE_BE_CLI"] = "1"
        process.environment = environment
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = output
        process.standardError = FileHandle.nullDevice
        try process.run()
        let data = output.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        return (data, process.terminationStatus)
    }
}

struct TailscaleBadge: View {
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let ink: Color = scheme == .dark ? .white : .black
        Grid(horizontalSpacing: 2, verticalSpacing: 2) {
            ForEach(0..<3) { row in
                GridRow {
                    ForEach(0..<3) { column in
                        Circle()
                            .fill(ink.opacity(row == 1 || (row == 2 && column == 1) ? 1 : 0.25))
                            .frame(width: 4, height: 4)
                    }
                }
            }
        }
        .frame(width: 32, height: 32)
        .background(.linearGradient(colors: scheme == .dark ? [.init(white: 0.19), .init(white: 0.08)]
                                    : [.white, .init(white: 0.91)],
                                    startPoint: .topLeading, endPoint: .bottomTrailing), in: Circle())
        .overlay { Circle().strokeBorder(ink.opacity(0.06)) }
        .accessibilityHidden(true)
    }
}

struct TailscaleSetupSheet: View {
    let cli: TailscaleCLI?
    let status: TailscaleCLI.Status?
    let busy: Bool
    let error: String?
    let refresh: () -> Void
    let signIn: (TailscaleCLI.Options) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var options = TailscaleCLI.Options(hostname:
        Host.current().localizedName?.lowercased().split(whereSeparator: { !$0.isASCII || !$0.isLetter && !$0.isNumber })
            .joined(separator: "-").appending("-spot") ?? "spot")

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 18) {
                TailscaleBadge()
                VStack(alignment: .leading, spacing: 3) {
                    Text("Sign in to Tailscale").font(.system(size: 18, weight: .bold))
                    Text("Choose a hostname, optional tags, and a control server for this Mac.")
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 22).padding(.vertical, 16)
            Divider()
            VStack(alignment: .leading, spacing: 18) {
                field("Preferred Hostname", label: "Tailscale hostname", text: $options.hostname,
                      hint: "Used to generate the Tailscale address.")
                field("Tags", label: "Tailscale tags", text: $options.tags, placeholder: "tag:name",
                      hint: "Optional. Run as a tagged device so your tailnet’s policy decides who can connect.")
                field("Control Server", label: "Tailscale control server", text: $options.controlServer,
                      placeholder: "Tailscale", hint: "Optional. The URL of a self-hosted control server. Leave empty to use Tailscale.")
                if cli == nil {
                    Text("Install and open Tailscale on this Mac, then check again.")
                        .foregroundStyle(.secondary)
                    Link("Download Tailscale", destination: URL(string: "https://tailscale.com/download/mac")!)
                }
                if let error {
                    Text(error).foregroundStyle(.secondary)
                }
                if status?.isRunning == true {
                    Text("Tailscale is connected. This does not publish Spot Server to your tailnet.")
                        .foregroundStyle(.secondary)
                }
            }
            .padding(24)
            Divider()
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button(status?.isRunning == true ? "Done" : "Cancel") { dismiss() }
                    .keyboardShortcut(.cancelAction)
                if status?.isRunning != true {
                    if cli == nil {
                        Button("Check Again", action: refresh)
                    } else {
                        Button("Sign In") { signIn(options) }
                            .disabled(busy)
                            .keyboardShortcut(.defaultAction)
                    }
                }
            }
            .buttonBorderShape(.capsule)
            .padding(16)
        }
        .frame(width: 480)
    }

    private func field(_ title: String, label: String, text: Binding<String>, placeholder: String = "",
                       hint: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title)
            TextField(label, text: text, prompt: Text(placeholder)).labelsHidden()
            Text(hint).font(.caption).foregroundStyle(.secondary)
        }
        .disabled(cli == nil || busy || status?.isRunning == true)
    }
}
