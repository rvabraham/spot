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

    private var actionTint: Color {
        scheme == .dark ? Color(.sRGB, red: 36 / 255, green: 128 / 255, blue: 1)
            : Color(.sRGB, red: 0, green: 97 / 255, blue: 246 / 255)
    }

    private var footnoteColor: Color {
        scheme == .dark ? Color(.sRGB, red: 120 / 255, green: 125 / 255, blue: 132 / 255)
            : Color(.sRGB, red: 140 / 255, green: 142 / 255, blue: 144 / 255)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 18) {
                Image(systemName: "globe").font(.system(size: 26)).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text(draft.isNew ? "Add Remote Host" : "Edit Host").font(.system(size: 18, weight: .semibold))
                        .accessibilityAddTraits(.isHeader)
                    Text("Save an SSH address to connect from this Mac.")
                        .font(.system(size: 13)).foregroundStyle(footnoteColor)
                }
            }
            .padding(.horizontal, 20)
            .frame(height: 63)
            Divider()
            VStack(alignment: .leading, spacing: 10) {
                Text("Host Details").font(.system(size: 13, weight: .semibold))
                    .accessibilityAddTraits(.isHeader)
                    .padding(.leading, 10)
                VStack(spacing: 0) {
                    field("URL") {
                        TextField("Host URL", text: $draft.address, prompt: Text("ssh://you@studio.local"))
                            .textFieldStyle(.plain)
                            .accessibilityLabel("Host URL")
                            .focused($urlFocused)
                    }
                    Divider()
                    field("Name") {
                        TextField("Host name", text: $draft.name, prompt: Text("Host Name"))
                            .textFieldStyle(.plain)
                            .accessibilityLabel("Host name")
                    }
                    Divider()
                    field("Icon") {
                        Label("Globe", systemImage: "globe")
                            .frame(maxWidth: .infinity, alignment: .trailing)
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 2)
                .background(.primary.opacity(0.035), in: RoundedRectangle(cornerRadius: 12))
                Text(error ?? "Enter an SSH login, such as ssh://you@studio.local.")
                    .font(.system(size: 11))
                    .foregroundStyle(error == nil ? footnoteColor : .red)
                    .padding(.leading, 10)
            }
            .padding([.horizontal, .top], 20)
            .padding(.bottom, 16)
            Divider()
            HStack(spacing: 8) {
                Spacer()
                Button { dismiss() } label: {
                    Text("Cancel").foregroundStyle(actionTint)
                }
                .buttonStyle(.borderedProminent)
                .tint(scheme == .dark ? Color(.sRGB, red: 14 / 255, green: 31 / 255, blue: 55 / 255)
                      : Color(.sRGB, red: 212 / 255, green: 226 / 255, blue: 249 / 255))
                .keyboardShortcut(.cancelAction)
                Button(draft.isNew ? "Add" : "Save") {
                    do {
                        try save(draft)
                        dismiss()
                    } catch {
                        self.error = error.localizedDescription
                    }
                }
                .buttonStyle(.borderedProminent)
                .tint(actionTint)
                .keyboardShortcut(.defaultAction)
            }
            .buttonBorderShape(.capsule)
            .controlSize(.large)
            .padding(.horizontal, 16)
            .frame(height: 63)
        }
        .frame(width: 480)
        .background(scheme == .dark ? Color(.sRGB, red: 9 / 255, green: 13 / 255, blue: 19 / 255)
                    : Color(.sRGB, white: 249 / 255))
        .onAppear { urlFocused = true }
    }

    private func field(_ title: String, @ViewBuilder content: () -> some View) -> some View {
        HStack(spacing: 13) {
            Text(title).frame(width: 64, alignment: .leading)
            content()
                .padding(.trailing, 5)
        }
        .font(.system(size: 13))
        .frame(height: 38)
    }
}
