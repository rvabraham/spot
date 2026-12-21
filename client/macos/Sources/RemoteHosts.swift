import SwiftUI

struct SSHRemoteHost: Codable, Identifiable, Equatable {
    enum Icon: String, Codable, CaseIterable {
        case globe = "Globe", server = "Server", cloud = "Cloud", macBook = "MacBook"
        case macMini = "Mac mini", macStudio = "Mac Studio", desktop = "Desktop"

        var symbol: String {
            switch self {
            case .globe: "globe"
            case .server: "server.rack"
            case .cloud: "cloud"
            case .macBook: "macbook"
            case .macMini: "macmini"
            case .macStudio: "macstudio"
            case .desktop: "desktopcomputer"
            }
        }
    }

    let id: UUID
    let address: URL
    let name: String
    var icon: Icon?

    var displayIcon: Icon { icon ?? .globe }
    var isPaired: Bool { address.scheme == "pair" }
    var isWeb: Bool { address.scheme == "http" || address.scheme == "https" }
    var addressText: String { address.isFileURL ? address.path : address.absoluteString }

    var title: String {
        if !name.isEmpty { return name }
        if isPaired { return "Paired Server" }
        if address.isFileURL { return address.path }
        guard let user = address.user else { return address.host ?? address.absoluteString }
        return "\(user)@\(address.host ?? "")"
    }
}

final class RemoteHosts: ObservableObject {
    struct Failure: Identifiable {
        let host: SSHRemoteHost
        let reason: String
        var id: UUID { host.id }
    }

    struct Draft: Identifiable {
        let id: UUID
        let isNew: Bool
        var address: String
        var name: String
        var icon: SSHRemoteHost.Icon

        init(_ host: SSHRemoteHost? = nil) {
            id = host?.id ?? UUID()
            isNew = host == nil
            address = host?.addressText ?? ""
            name = host?.name ?? ""
            icon = host?.displayIcon ?? .globe
        }

        var trimmedAddress: String { address.trimmingCharacters(in: .whitespacesAndNewlines) }

        var pairedEndpoint: URL? {
            URL(string: trimmedAddress).flatMap(RemoteHosts.pairedEndpoint)
        }
    }

    private static let storageKey = "Spot.remoteSSHHosts"
    static let nativePairingJoinKey = "Spot.internal.nativePairingJoin"
    static let addressPlaceholder = "ssh://studio.local:22"
    private let defaults: UserDefaults
    var nativePairingJoinEnabled: Bool { defaults.bool(forKey: Self.nativePairingJoinKey) }
    @Published private(set) var hosts: [SSHRemoteHost]
    @Published private(set) var failures: [UUID: Failure] = [:]
    @Published var selectedFailure: Failure?

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        hosts = defaults.data(forKey: Self.storageKey)
            .flatMap { try? JSONDecoder().decode([SSHRemoteHost].self, from: $0) } ?? []
    }

    func recordFailure(_ reason: String?, for host: SSHRemoteHost) {
        failures[host.id] = reason.map { Failure(host: host, reason: $0) }
    }

    func remove(_ host: SSHRemoteHost) throws {
        let updated = hosts.filter { $0.id != host.id }
        try store(updated)
        failures[host.id] = nil
        if selectedFailure?.id == host.id { selectedFailure = nil }
    }

    func move(_ id: UUID, to target: UUID) throws {
        guard id != target,
              let from = hosts.firstIndex(where: { $0.id == id }),
              let to = hosts.firstIndex(where: { $0.id == target }) else { return }
        var updated = hosts
        let host = updated.remove(at: from)
        updated.insert(host, at: to)
        try store(updated)
    }

    func pairingInvitation(for draft: Draft) -> String? {
        guard nativePairingJoinEnabled else { return nil }
        return PairingInvitation.link(from: draft.trimmedAddress)
    }

    func pairedConnectionCandidate(for draft: Draft) -> SSHRemoteHost? {
        guard !nativePairingJoinEnabled, let address = draft.pairedEndpoint else { return nil }
        return SSHRemoteHost(id: draft.id, address: address, name: "", icon: nil)
    }

    func addressRejection(for draft: Draft) -> String? {
        let raw = draft.trimmedAddress
        guard !nativePairingJoinEnabled,
              let url = URL(string: raw), ["rex", "spot"].contains(url.scheme?.lowercased() ?? ""),
              url.host?.lowercased() == "pair" else { return nil }
        return "“\(raw)” is not an HTTP, HTTPS, or ssh:// address or an absolute socket path"
    }

    func save(_ draft: Draft) throws {
        if let rejection = addressRejection(for: draft) { throw SpotError.message(rejection) }
        if let address = draft.pairedEndpoint {
            guard nativePairingJoinEnabled else {
                throw SpotError.message("Unsupported server endpoint scheme \"pair\"")
            }
            let name = draft.name.trimmingCharacters(in: .whitespacesAndNewlines)
            try savePaired(address, name: name, id: draft.id, icon: draft.icon)
            return
        }
        let address: URL
        if draft.trimmedAddress.hasPrefix("/"), !draft.trimmedAddress.contains("\0") {
            address = URL(fileURLWithPath: draft.trimmedAddress)
        } else {
            guard var parts = URLComponents(string: draft.trimmedAddress),
                  let scheme = parts.scheme?.lowercased(), ["ssh", "http", "https"].contains(scheme),
                  let host = parts.host, !host.isEmpty, !host.hasPrefix("-"),
                  !host.unicodeScalars.contains(where: { CharacterSet.whitespacesAndNewlines.contains($0) }),
                  parts.password == nil, parts.query == nil, parts.fragment == nil,
                  parts.port.map({ (1...65535).contains($0) }) ?? true,
                  scheme == "ssh" || (parts.user == nil && ["", "/"].contains(parts.path)) else {
                throw SpotError.message("Enter an HTTP, HTTPS, or ssh:// address without a password, or an absolute socket path.")
            }
            parts.scheme = scheme
            guard let endpoint = parts.url else { throw SpotError.message("Invalid server address") }
            address = endpoint
        }
        let hostRecord = SSHRemoteHost(id: draft.id, address: address,
                                       name: draft.name.trimmingCharacters(in: .whitespacesAndNewlines),
                                       icon: draft.icon == .globe ? nil : draft.icon)
        var updated = hosts
        if let index = updated.firstIndex(where: { $0.id == draft.id }) {
            if updated[index].address != address { failures[draft.id] = nil }
            updated[index] = hostRecord
        }
        else { updated.append(hostRecord) }
        try store(updated)
    }

    static func pairedEndpoint(_ url: URL) -> URL? {
        guard url.scheme == "pair", let host = url.host, host.utf8.count == 32,
              host.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) }),
              url.absoluteString == "pair://\(host)" else { return nil }
        return url
    }

    @discardableResult
    func savePaired(_ endpoint: URL, name: String, id: UUID? = nil,
                    icon: SSHRemoteHost.Icon? = nil) throws -> SSHRemoteHost {
        guard let address = Self.pairedEndpoint(endpoint) else { throw SpotError.message("Invalid paired-device address.") }
        var updated = hosts
        let previous = updated.first { $0.address == address }
        if let id, let previous, previous.id != id {
            throw SpotError.message("This paired device already has a saved host.")
        }
        let record = SSHRemoteHost(id: id ?? previous?.id ?? UUID(), address: address,
                                   name: name, icon: icon ?? previous?.icon)
        if let index = updated.firstIndex(where: { $0.id == record.id }) {
            if updated[index].address != address { failures[record.id] = nil }
            updated[index] = record
        } else {
            updated.append(record)
        }
        try store(updated)
        return record
    }

    func savePaired(_ endpoint: URL, label: String, for draft: Draft) throws -> SSHRemoteHost {
        let name = draft.name.trimmingCharacters(in: .whitespacesAndNewlines)
        return try savePaired(endpoint, name: name.isEmpty ? label : name, id: draft.isNew ? nil : draft.id,
                              icon: draft.icon == .globe ? nil : draft.icon)
    }

    private func store(_ updated: [SSHRemoteHost]) throws {
        defaults.set(try JSONEncoder().encode(updated), forKey: Self.storageKey)
        hosts = updated
    }
}

enum RemoteSignIn: Identifiable {
    case password(SSHRemoteHost, wrong: Bool)
    case failed(SSHRemoteHost, String)

    var id: String {
        switch self {
        case let .password(host, _): "password-\(host.id)"
        case let .failed(host, _): "failed-\(host.id)"
        }
    }
}

struct RemotePasswordView: View {
    let host: SSHRemoteHost
    let wrong: Bool
    let connect: (SSHRemoteHost, String?) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Enter Password").font(.headline)
            Text("Sign in to \(host.title) as \(host.address.user ?? NSUserName()).")
                .font(.callout).foregroundStyle(.secondary)
            Text("Account").font(.subheadline.bold())
            LabeledContent("User", value: host.address.user ?? NSUserName())
            SecureField("Password", text: $password)
            if wrong { Label("Wrong password.", systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Sign In") {
                    let input = password
                    password = ""
                    connect(host, input)
                }
                .keyboardShortcut(.defaultAction)
                .disabled(password.isEmpty)
            }
        }
        .padding(20)
        .frame(width: 390)
    }
}

struct RemoteHostEditor: View {
    private struct Join {
        let invitation: String
        let context: PairingJoinContext
    }

    @State var draft: RemoteHosts.Draft
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var scheme
    @FocusState private var urlFocused: Bool
    @State private var error: String?
    @State private var join: Join?
    let hosts: RemoteHosts
    let pairingContext: () -> PairingJoinContext?
    let connectPairedHost: (SSHRemoteHost) -> Void

    private var actionTint: Color {
        scheme == .dark ? Color(.sRGB, red: 36 / 255, green: 128 / 255, blue: 1)
            : Color(.sRGB, red: 0, green: 97 / 255, blue: 246 / 255)
    }

    private func fieldPrompt(_ title: String, text: String, dark: UInt32, light: UInt32) -> SettingsFieldPrompt {
        SettingsFieldPrompt(title: title, color: Color(nsColor: SettingsTheme.color(scheme == .dark ? dark : light)),
                            isEmpty: text.isEmpty)
    }

    private var footnoteColor: Color {
        scheme == .dark ? Color(.sRGB, red: 120 / 255, green: 125 / 255, blue: 132 / 255)
            : Color(.sRGB, red: 140 / 255, green: 142 / 255, blue: 144 / 255)
    }

    private var sheetDivider: some View {
        Rectangle()
            .fill(Color(nsColor: SettingsTheme.color(scheme == .dark ? 0x25292e : 0xe5e6e7)))
            .frame(height: 1)
            .accessibilityHidden(true)
    }

    private var fieldDivider: some View {
        Rectangle()
            .fill(Color(nsColor: SettingsTheme.color(scheme == .dark ? 0x292d32 : 0xe1e2e4)))
            .frame(height: 1)
            .accessibilityHidden(true)
    }

    var body: some View {
        if let join {
            PairingJoinView(helper: join.context.helper, state: join.context.state, connect: { endpoint, label in
                let host = try hosts.savePaired(endpoint, label: label, for: draft)
                connectPairedHost(host)
            }, invitation: join.invitation, goBack: { self.join = nil })
        } else {
            form
        }
    }

    private var form: some View {
        let rejection = hosts.addressRejection(for: draft)
        let pairedCandidate = hosts.pairedConnectionCandidate(for: draft)
        let footnote = rejection ?? error
        return VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 20) {
                Image(systemName: draft.icon.symbol).font(.system(size: 26))
                    .offset(y: -1)
                    .frame(width: 28).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(draft.isNew ? "Add Remote Host" : "Edit Host").font(.system(size: 17.5, weight: .semibold))
                        .offset(y: -1)
                        .accessibilityAddTraits(.isHeader)
                    Text("Spot connects to the address and saves it on this Mac.")
                        .font(.system(size: 13)).foregroundStyle(footnoteColor)
                }
            }
            .padding(.horizontal, 20)
            .frame(height: 63)
            .padding(.top, 1)
            sheetDivider
            VStack(alignment: .leading, spacing: 10) {
                Text("Host Details").font(.system(size: 13, weight: .semibold))
                    .accessibilityAddTraits(.isHeader)
                    .padding(.leading, 10)
                VStack(spacing: 0) {
                    field("URL") {
                        TextField("Host URL", text: $draft.address, prompt: Text(""))
                            .textFieldStyle(.plain)
                            .modifier(fieldPrompt(RemoteHosts.addressPlaceholder, text: draft.address,
                                                  dark: 0x505357, light: 0xc3c5c7))
                            .accessibilityLabel("Host URL")
                            .accessibilityHint("For example, \(RemoteHosts.addressPlaceholder)")
                            .focused($urlFocused)
                            .modifier(HostTextFieldBezel(focused: urlFocused))
                    }
                    fieldDivider
                    field("Name") {
                        TextField("Host name", text: $draft.name, prompt: Text(""))
                            .textFieldStyle(.plain)
                            .modifier(fieldPrompt("Host Name", text: draft.name, dark: 0x666a6f, light: 0x878a8e))
                            .padding(.leading, 1)
                            .accessibilityLabel("Host name")
                            .modifier(HostTextFieldBezel(focused: false))
                    }
                    fieldDivider
                    field("Icon", spacing: 13, height: 36, labelOffset: 1) {
                        SettingsPopUpPicker(
                            title: "Host icon",
                            choices: SSHRemoteHost.Icon.allCases.map { ($0.rawValue, $0.rawValue) },
                            selection: Binding(get: { draft.icon.rawValue }, set: { value in
                                if let icon = SSHRemoteHost.Icon(rawValue: value) { draft.icon = icon }
                            }),
                            symbols: Dictionary(uniqueKeysWithValues: SSHRemoteHost.Icon.allCases.map { ($0.rawValue, $0.symbol) })
                        )
                        .frame(width: 101, height: 24)
                        .background(alignment: .trailing) {
                            Circle().fill(.primary.opacity(0.08))
                                .frame(width: 20, height: 20)
                                .padding(.trailing, 1)
                        }
                        .frame(maxWidth: .infinity, alignment: .trailing)
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 2)
                .background(.primary.opacity(0.035), in: RoundedRectangle(cornerRadius: 12))
                Text(footnote ?? (hosts.nativePairingJoinEnabled
                    ? "Enter an ssh:// login, an absolute socket path, or a pairing invitation."
                    : "Enter an ssh:// login or an absolute socket path."))
                    .font(.system(size: 11))
                    .foregroundStyle(footnote == nil ? footnoteColor : .red)
                    .lineLimit(rejection == nil ? nil : 1)
                    .padding(.leading, 10)
                    .offset(x: footnote == nil ? -1 : 0, y: footnote == nil ? -1 : 0)
            }
            .padding([.horizontal, .top], 20)
            .padding(.bottom, 18)
            sheetDivider.offset(y: 1)
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                .buttonStyle(FooterButton(width: 71, foreground: actionTint,
                    background: scheme == .dark ? Color(.sRGB, red: 14 / 255, green: 31 / 255, blue: 55 / 255)
                    : Color(.sRGB, red: 212 / 255, green: 226 / 255, blue: 249 / 255)))
                .keyboardShortcut(.cancelAction)
                Button(pairedCandidate.map { "Connect to “\($0.title)”" } ?? (draft.isNew ? "Add" : "Save")) {
                    submit()
                }
                .buttonStyle(FooterButton(width: pairedCandidate == nil ? (draft.isNew ? 53 : 60) : 166,
                    foreground: scheme == .dark ? Color(.sRGB, red: 13 / 255, green: 17 / 255, blue: 23 / 255) : .white,
                    background: actionTint))
                .keyboardShortcut(.defaultAction)
                .disabled(rejection != nil)
            }
            .padding(.horizontal, 16)
            .frame(height: 63)
        }
        .frame(width: 480)
        .background(scheme == .dark ? Color(.sRGB, red: 9 / 255, green: 13 / 255, blue: 19 / 255)
                    : Color(.sRGB, white: 249 / 255))
        .onAppear { urlFocused = true }
    }

    private func submit() {
        if let host = hosts.pairedConnectionCandidate(for: draft) {
            dismiss()
            connectPairedHost(host)
            return
        }
        if let invitation = hosts.pairingInvitation(for: draft) {
            guard let context = pairingContext() else {
                error = "Start Spot Server to pair with a remote host."
                return
            }
            error = nil
            join = Join(invitation: invitation, context: context)
            return
        }
        do {
            try hosts.save(draft)
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }

    private struct HostTextFieldBezel: ViewModifier {
        let focused: Bool
        @Environment(\.colorScheme) private var scheme

        func body(content: Content) -> some View {
            content
                .padding(.horizontal, 5)
                .padding(.vertical, 3)
                .background(scheme == .dark ? Color(.sRGB, red: 30 / 255, green: 32 / 255, blue: 35 / 255)
                            : Color(.sRGB, red: 250 / 255, green: 251 / 255, blue: 252 / 255), in: RoundedRectangle(cornerRadius: 5))
                .overlay {
                    let border = scheme == .dark ? Color(.sRGB, red: 48 / 255, green: 51 / 255, blue: 54 / 255)
                        : Color(.sRGB, red: 229 / 255, green: 231 / 255, blue: 233 / 255)
                    if focused {
                        let focus = scheme == .dark ? Color(.sRGB, red: 29 / 255, green: 74 / 255, blue: 137 / 255)
                            : Color(.sRGB, red: 126 / 255, green: 173 / 255, blue: 244 / 255)
                        RoundedRectangle(cornerRadius: 7)
                            .inset(by: -3)
                            .strokeBorder(focus, lineWidth: 3)
                            .padding([.bottom, .trailing], -1)
                            .allowsHitTesting(false)
                        RoundedRectangle(cornerRadius: 5)
                            .strokeBorder(border)
                            .allowsHitTesting(false)
                        let focusedBorder = Color(nsColor: SettingsTheme.color(scheme == .dark ? 0x2d5a98 : 0x77a7ef))
                        RoundedRectangle(cornerRadius: 5)
                            .strokeBorder(focusedBorder)
                            .mask {
                                Rectangle().frame(height: 5).frame(maxHeight: .infinity, alignment: .top)
                                Rectangle().frame(width: 5).frame(maxWidth: .infinity, alignment: .leading)
                            }
                            .allowsHitTesting(false)
                        let innerFocus = Color(nsColor: SettingsTheme.color(scheme == .dark ? 0x2a5696 : 0x75a4ec))
                        RoundedRectangle(cornerRadius: 5)
                            .inset(by: -1)
                            .strokeBorder(innerFocus, lineWidth: 1)
                            .allowsHitTesting(false)
                    } else {
                        let outerBorder = Color(nsColor: SettingsTheme.color(scheme == .dark ? 0x292d32 : 0xe1e2e4))
                        RoundedRectangle(cornerRadius: 5)
                            .inset(by: -1)
                            .strokeBorder(outerBorder)
                            .allowsHitTesting(false)
                        RoundedRectangle(cornerRadius: 5)
                            .strokeBorder(border)
                            .allowsHitTesting(false)
                    }
                }
        }
    }

    private struct FooterButton: ButtonStyle {
        let width: CGFloat
        let foreground: Color
        let background: Color

        func makeBody(configuration: Configuration) -> some View {
            configuration.label
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(foreground)
                .frame(width: width, height: 30)
                .background(background.opacity(configuration.isPressed ? 0.8 : 1), in: Capsule())
                .contentShape(Capsule())
        }
    }

    private func field(_ title: String, spacing: CGFloat = 8, height: CGFloat = 38, labelOffset: CGFloat = 0,
                       @ViewBuilder content: () -> some View) -> some View {
        HStack(spacing: spacing) {
            Text(title).frame(width: 64, alignment: .leading)
                .offset(y: labelOffset)
            content()
        }
        .font(.system(size: 13))
        .frame(height: height)
    }
}
