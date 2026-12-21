import SwiftUI

struct SSHRemoteHost: Codable, Identifiable, Equatable {
    let id: UUID
    let address: URL
    let name: String

    var title: String {
        if !name.isEmpty { return name }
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

        init(_ host: SSHRemoteHost? = nil) {
            id = host?.id ?? UUID()
            isNew = host == nil
            address = host?.address.absoluteString ?? ""
            name = host?.name ?? ""
        }
    }

    private static let storageKey = "Spot.remoteSSHHosts"
    private let defaults: UserDefaults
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
        defaults.set(try JSONEncoder().encode(updated), forKey: Self.storageKey)
        hosts = updated
        failures[host.id] = nil
        if selectedFailure?.id == host.id { selectedFailure = nil }
    }

    func save(_ draft: Draft) throws {
        let raw = draft.address.trimmingCharacters(in: .whitespacesAndNewlines)
        guard var parts = URLComponents(string: raw),
              parts.scheme?.lowercased() == "ssh",
              let host = parts.host, !host.isEmpty, !host.hasPrefix("-"),
              !host.unicodeScalars.contains(where: { CharacterSet.whitespacesAndNewlines.contains($0) }),
              parts.password == nil, parts.query == nil, parts.fragment == nil,
              parts.port.map({ (1...65535).contains($0) }) ?? true else {
            throw SpotError.message("Enter an SSH address such as ssh://me@host without a password.")
        }
        parts.scheme = "ssh"
        guard let address = parts.url else { throw SpotError.message("Invalid SSH address") }
        let hostRecord = SSHRemoteHost(id: draft.id, address: address,
                                       name: draft.name.trimmingCharacters(in: .whitespacesAndNewlines))
        var updated = hosts
        if let index = updated.firstIndex(where: { $0.id == draft.id }) {
            if updated[index].address != address { failures[draft.id] = nil }
            updated[index] = hostRecord
        }
        else { updated.append(hostRecord) }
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
    @State var draft: RemoteHosts.Draft
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var scheme
    @FocusState private var urlFocused: Bool
    @State private var error: String?
    let save: (RemoteHosts.Draft) throws -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 18) {
                Image(systemName: "globe").font(.system(size: 26)).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text(draft.isNew ? "Add Remote Host" : "Edit Host").font(.system(size: 18, weight: .bold))
                    Text("Spot saves the host on this Mac for SSH connections.")
                        .font(.system(size: 13)).foregroundStyle(.secondary)
                }
            }
            .padding(.horizontal, 20)
            .frame(height: 63)
            Divider()
            VStack(alignment: .leading, spacing: 10) {
                Text("Host Details").font(.system(size: 13, weight: .semibold))
                    .padding(.leading, 10)
                VStack(spacing: 0) {
                    field("URL") {
                        TextField("Host URL", text: $draft.address, prompt: Text("ssh://you@studio.local"))
                            .textFieldStyle(.roundedBorder)
                            .focused($urlFocused)
                    }
                    Divider()
                    field("Name") {
                        TextField("Host name", text: $draft.name, prompt: Text("Host Name"))
                            .textFieldStyle(.roundedBorder)
                    }
                    Divider()
                    field("Icon") {
                        Label("Globe", systemImage: "globe")
                            .frame(maxWidth: .infinity, alignment: .trailing)
                    }
                }
                .padding(.horizontal, 10)
                .background(.primary.opacity(0.035), in: RoundedRectangle(cornerRadius: 12))
                Text(error ?? "Enter the server’s SSH address, such as ssh://you@studio.local.")
                    .font(.system(size: 11))
                    .foregroundStyle(error == nil ? Color.secondary : .red)
                    .padding(.leading, 10)
            }
            .padding(20)
            Divider()
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }
                    .buttonStyle(.bordered).tint(.accentColor).keyboardShortcut(.cancelAction)
                Button(draft.isNew ? "Add" : "Save") {
                    do {
                        try save(draft)
                        dismiss()
                    } catch {
                        self.error = error.localizedDescription
                    }
                }
                .buttonStyle(.borderedProminent)
                .keyboardShortcut(.defaultAction)
            }
            .buttonBorderShape(.capsule)
            .controlSize(.large)
            .padding(.horizontal, 16)
            .frame(height: 61)
        }
        .frame(width: 480)
        .background(scheme == .dark ? Color(.sRGB, red: 11 / 255, green: 16 / 255, blue: 22 / 255) : Color(white: 0.98))
        .onAppear { urlFocused = true }
    }

    private func field(_ title: String, @ViewBuilder content: () -> some View) -> some View {
        HStack(spacing: 8) {
            Text(title).frame(width: 64, alignment: .leading)
            content()
        }
        .font(.system(size: 13))
        .frame(height: 38)
    }
}
