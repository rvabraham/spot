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
