import Foundation

enum SSHRemoteError: LocalizedError {
    case passwordRequired
    case wrongPassword
    case hostKey(String)
    case connection(String)

    var isConnectionFailure: Bool {
        if case .connection = self { return true }
        return false
    }

    var errorDescription: String? {
        switch self {
        case .passwordRequired: "Enter Password"
        case .wrongPassword: "Wrong password."
        case let .hostKey(message), let .connection(message): message
        }
    }
}

struct SSHEndpoint {
    let host: String
    let user: String
    let port: Int
    let socket: String

    init(_ address: URL) throws {
        guard let parts = URLComponents(url: address, resolvingAgainstBaseURL: false),
              parts.scheme == "ssh", parts.password == nil, parts.query == nil, parts.fragment == nil,
              let name = parts.host, !name.isEmpty, !name.hasPrefix("-"),
              name.unicodeScalars.allSatisfy(Self.hostCharacters.contains),
              (1...65535).contains(parts.port ?? 22) else {
            throw SpotError.message("Enter a valid SSH host.")
        }
        let user = parts.user ?? NSUserName()
        guard !user.isEmpty, user.unicodeScalars.allSatisfy(Self.userCharacters.contains) else {
            throw SpotError.message("Enter a valid SSH user.")
        }
        let path = parts.path.isEmpty ? "/run/spot/server.sock" : parts.path
        guard path.hasPrefix("/"), !path.contains(":"), !path.contains("\0"),
              path.rangeOfCharacter(from: .newlines) == nil else {
            throw SpotError.message("Enter an absolute remote socket path.")
        }
        host = name.lowercased()
        self.user = user
        port = parts.port ?? 22
        socket = path
    }

    private static let userCharacters = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-")
    private static let hostCharacters = userCharacters.union(CharacterSet(charactersIn: ":"))
}

enum SSHAgentChoice: String, CaseIterable {
    static let preferenceKey = "Workspace.sshAgent"
    static let socketPreferenceKey = "Workspace.sshAgentSocket"

    case system, custom

    func customSocket(_ value: String) throws -> String? {
        guard self == .custom else { return nil }
        let path = (value as NSString).expandingTildeInPath
        guard path.hasPrefix("/"), !path.contains("\0") else {
            throw SpotError.message("Enter an absolute path to the custom SSH agent socket.")
        }
        return path
    }
}

final class SSHRemoteTransport {
    private let directory: URL
    private let process = Process()
    private let path: String

    init(endpoint: SSHEndpoint, knownHosts: URL?, password: String?, agentSocket: String?) throws {
        var template = Array("/tmp/spot-ssh.XXXXXXXX".utf8CString)
        guard mkdtemp(&template) != nil else { throw SpotError.message("Could not create a private SSH directory") }
        directory = URL(fileURLWithPath: String(cString: template))
        path = directory.appendingPathComponent("socket").path
        let diagnostics = directory.appendingPathComponent("stderr")
        let secret = directory.appendingPathComponent("password")
        var keepDirectory = false
        defer {
            try? FileManager.default.removeItem(at: secret)
            if !keepDirectory {
                if process.isRunning { process.terminate() }
                try? FileManager.default.removeItem(at: directory)
            }
        }
        var env = ProcessInfo.processInfo.environment
        env["LC_ALL"] = "C"
        env.removeValue(forKey: "SSH_ASKPASS")
        env.removeValue(forKey: "SSH_ASKPASS_REQUIRE")
        if let password {
            guard password.rangeOfCharacter(from: .newlines) == nil, !password.contains("\0") else {
                throw SSHRemoteError.wrongPassword
            }
            let askpass = directory.appendingPathComponent("askpass")
            guard FileManager.default.createFile(atPath: secret.path, contents: Data(password.utf8),
                                                 attributes: [.posixPermissions: 0o600]),
                  FileManager.default.createFile(atPath: askpass.path,
                      contents: Data("#!/bin/sh\n/bin/cat \"$SPOT_ASKPASS_FILE\"\n/bin/rm -f \"$SPOT_ASKPASS_FILE\"\n".utf8),
                      attributes: [.posixPermissions: 0o700]) else {
                throw SpotError.message("Could not prepare SSH sign-in")
            }
            env["SSH_ASKPASS"] = askpass.path
            env["SSH_ASKPASS_REQUIRE"] = "force"
            env["SPOT_ASKPASS_FILE"] = secret.path
        }
        guard FileManager.default.createFile(atPath: diagnostics.path, contents: nil) else {
            throw SpotError.message("Could not create SSH diagnostics")
        }
        let log = try FileHandle(forWritingTo: diagnostics)
        defer { try? log.close() }
        process.executableURL = URL(fileURLWithPath: "/usr/bin/ssh")
        var arguments = [
            "-N", "-T", "-p", String(endpoint.port), "-l", endpoint.user,
            "-o", "BatchMode=\(password == nil ? "yes" : "no")", "-o", "NumberOfPasswordPrompts=1",
            "-o", "KbdInteractiveAuthentication=no", "-o", "ConnectTimeout=5", "-o", "ExitOnForwardFailure=yes",
            "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2",
            "-o", "StrictHostKeyChecking=yes", "-o", "UpdateHostKeys=no"
        ]
        if let knownHosts {
            arguments += ["-F", "/dev/null", "-o", "UserKnownHostsFile=\(knownHosts.path)",
                          "-o", "GlobalKnownHostsFile=/dev/null"]
        }
        if let agentSocket {
            env["SSH_AUTH_SOCK"] = agentSocket
            arguments += ["-o", "IdentityAgent=SSH_AUTH_SOCK"]
        }
        process.arguments = arguments + ["-L", "\(path):\(endpoint.socket)", "--", endpoint.host]
        process.environment = env
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = FileHandle.nullDevice
        process.standardError = log
        try process.run()
        let deadline = ProcessInfo.processInfo.systemUptime + 8
        while !FileManager.default.fileExists(atPath: path), process.isRunning,
              ProcessInfo.processInfo.systemUptime < deadline {
            Thread.sleep(forTimeInterval: 0.025)
        }
        guard process.isRunning && FileManager.default.fileExists(atPath: path) else {
            let message = (try? String(contentsOf: diagnostics, encoding: .utf8)) ?? ""
            if message.contains("Permission denied") {
                throw password == nil ? SSHRemoteError.passwordRequired : SSHRemoteError.wrongPassword
            }
            if message.contains("Host key verification failed") || message.contains("HOST IDENTIFICATION HAS CHANGED") {
                let detail = message.split(whereSeparator: \.isNewline).first {
                    $0.hasPrefix("No ") && $0.contains(" host key is known for ")
                }
                throw SSHRemoteError.hostKey(detail.map { "Host key verification failed.\nssh stderr: \($0)" }
                                             ?? "Host key verification failed.")
            }
            let detail = message.trimmingCharacters(in: .whitespacesAndNewlines)
            throw SSHRemoteError.connection(detail.isEmpty ? "Connection failed." : detail)
        }
        keepDirectory = true
    }

    func connect(onDisconnect: @escaping () -> Void,
                 onEvent: @escaping (ControlConnection.Object) -> Void) throws -> ControlConnection {
        try ControlConnection(path: path, onDisconnect: onDisconnect, onEvent: onEvent)
    }

    deinit {
        if process.isRunning { process.terminate() }
        try? FileManager.default.removeItem(at: directory)
    }
}
