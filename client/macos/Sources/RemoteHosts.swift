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
    private static let trustKey = "Spot.trustedSSHHostKeys"
    private let defaults: UserDefaults
    @Published private(set) var hosts: [SSHRemoteHost]

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        hosts = defaults.data(forKey: Self.storageKey)
            .flatMap { try? JSONDecoder().decode([SSHRemoteHost].self, from: $0) } ?? []
    }

    func trustedKey(for host: SSHRemoteHost) -> SSHHostKey? {
        let endpoint = try? SSHEndpoint(host.address)
        return trustedKeys()[host.id.uuidString].flatMap { $0.endpoint == endpoint?.knownHost ? $0 : nil }
    }

    func trust(_ key: SSHHostKey, for host: SSHRemoteHost) throws {
        guard try SSHEndpoint(host.address).knownHost == key.endpoint else {
            throw SSHRemoteError.hostKey("Host key verification failed.")
        }
        var keys = trustedKeys()
        keys[host.id.uuidString] = key
        defaults.set(try JSONEncoder().encode(keys), forKey: Self.trustKey)
    }

    private func trustedKeys() -> [String: SSHHostKey] {
        defaults.data(forKey: Self.trustKey)
            .flatMap { try? JSONDecoder().decode([String: SSHHostKey].self, from: $0) } ?? [:]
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
        if let index = updated.firstIndex(where: { $0.id == draft.id }) { updated[index] = hostRecord }
        else { updated.append(hostRecord) }
        defaults.set(try JSONEncoder().encode(updated), forKey: Self.storageKey)
        hosts = updated
    }
}

enum RemoteSignIn: Identifiable {
    case trust(SSHRemoteHost, SSHHostKey)
    case password(SSHRemoteHost, wrong: Bool)
    case failed(SSHRemoteHost, String)

    var id: String {
        switch self {
        case let .trust(host, _): "trust-\(host.id)"
        case let .password(host, _): "password-\(host.id)"
        case let .failed(host, _): "failed-\(host.id)"
        }
    }
}

struct RemoteSignInView: View {
    let prompt: RemoteSignIn
    let trust: (SSHRemoteHost, SSHHostKey) -> Void
    let connect: (SSHRemoteHost, String?) -> Void
    let edit: (SSHRemoteHost) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            switch prompt {
            case let .trust(host, key):
                Text("Trust This Host?").font(.headline)
                Text("Verify the SSH host key fingerprint for \(host.title) before signing in.")
                Text(key.fingerprint).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                HStack {
                    Spacer()
                    Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                    Button("Trust") { trust(host, key) }
                }
            case let .password(host, wrong):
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
            case let .failed(host, message):
                Text("Couldn't Connect").font(.headline)
                Text(message).foregroundStyle(.red)
                HStack {
                    Button("Show in Settings") { edit(host) }
                    Spacer()
                    Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                    Button("Retry") { connect(host, nil) }.keyboardShortcut(.defaultAction)
                }
            }
        }
        .padding(20)
        .frame(width: 390)
    }
}

struct RemoteHostEditor: View {
    @State var draft: RemoteHosts.Draft
    @Environment(\.dismiss) private var dismiss
    @State private var error: String?
    let save: (RemoteHosts.Draft) throws -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(draft.isNew ? "Add Remote Host" : "Edit Host").font(.headline)
            TextField("URL", text: $draft.address, prompt: Text("ssh://me@host"))
            TextField("Name", text: $draft.name)
            if let error { Text(error).font(.caption).foregroundStyle(.red) }
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button(draft.isNew ? "Add" : "Save") {
                    do {
                        try save(draft)
                        dismiss()
                    } catch {
                        self.error = error.localizedDescription
                    }
                }
                .keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(width: 390)
    }
}
