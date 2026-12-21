import Foundation
import Darwin

enum SSHRemoteError: LocalizedError {
    case passwordRequired
    case wrongPassword
    case challengeCancelled
    case challengeRejected
    case challengeInterrupted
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
        case .challengeCancelled: "Sign-in cancelled."
        case .challengeRejected: "Authentication rejected."
        case .challengeInterrupted: "enter a code"
        case let .hostKey(message), let .connection(message): message
        }
    }
}

struct SSHChallenge: Identifiable {
    let id = UUID()
    let prompt: String
    let echo: Bool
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

    init(endpoint: SSHEndpoint, knownHosts: URL?, password: String?, agentSocket: String?,
         answer: ((SSHChallenge, @escaping (String?) -> Void) -> Void)? = nil) throws {
        var template = Array("/tmp/spot-ssh.XXXXXXXX".utf8CString)
        guard mkdtemp(&template) != nil else { throw SpotError.message("Could not create a private SSH directory") }
        directory = URL(fileURLWithPath: String(cString: template))
        path = directory.appendingPathComponent("socket").path
        let diagnostics = directory.appendingPathComponent("stderr")
        var keepDirectory = false
        defer {
            if !keepDirectory {
                if process.isRunning { process.terminate() }
                try? FileManager.default.removeItem(at: directory)
            }
        }
        var env = ProcessInfo.processInfo.environment
        env["LC_ALL"] = "C"
        env.removeValue(forKey: "SSH_ASKPASS")
        env.removeValue(forKey: "SSH_ASKPASS_REQUIRE")
        env.removeValue(forKey: "SSH_ASKPASS_PROMPT")
        if let password {
            guard password.rangeOfCharacter(from: .newlines) == nil, !password.contains("\0") else {
                throw SSHRemoteError.wrongPassword
            }
        }
        let challenges = password == nil ? answer : nil
        let asks = password != nil || challenges != nil
        let promptFile = directory.appendingPathComponent("prompt")
        let response = directory.appendingPathComponent("response")
        let askpass = directory.appendingPathComponent("askpass")
        var responseFD: Int32 = -1
        defer { if responseFD >= 0 { Darwin.close(responseFD) } }
        if asks {
            guard mkfifo(response.path, 0o600) == 0,
                  FileManager.default.createFile(atPath: askpass.path, contents: Data("""
                  #!/bin/sh
                  [ -z "$SSH_ASKPASS_PROMPT" ] || exit 1
                  exec 3< "$SPOT_ASKPASS_RESPONSE"
                  printf '%s' "$1" > "$0.pending"
                  /bin/mv "$0.pending" "$SPOT_ASKPASS_PROMPT"
                  IFS= read -r answer <&3 || exit 1
                  printf '%s\\n' "$answer"

                  """.utf8), attributes: [.posixPermissions: 0o700]) else {
                throw SpotError.message("Could not prepare SSH sign-in")
            }
            responseFD = open(response.path, O_RDWR | O_NONBLOCK | O_CLOEXEC)
            guard responseFD >= 0 else { throw SpotError.message("Could not open SSH sign-in response pipe") }
            env["SSH_ASKPASS"] = askpass.path
            env["SSH_ASKPASS_REQUIRE"] = "force"
            env["SPOT_ASKPASS_PROMPT"] = promptFile.path
            env["SPOT_ASKPASS_RESPONSE"] = response.path
        }
        guard FileManager.default.createFile(atPath: diagnostics.path, contents: nil) else {
            throw SpotError.message("Could not create SSH diagnostics")
        }
        let log = try FileHandle(forWritingTo: diagnostics)
        defer { try? log.close() }
        process.executableURL = URL(fileURLWithPath: "/usr/bin/ssh")
        var arguments = [
            "-N", "-T", "-p", String(endpoint.port), "-l", endpoint.user,
            "-o", "BatchMode=\(asks ? "no" : "yes")", "-o", "NumberOfPasswordPrompts=1",
            "-o", "KbdInteractiveAuthentication=\(challenges == nil ? "no" : "yes")",
            "-o", "ConnectTimeout=5", "-o", "ExitOnForwardFailure=yes",
            "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2",
            "-o", "StrictHostKeyChecking=yes", "-o", "UpdateHostKeys=no"
        ]
        if password == nil { arguments += ["-o", "PasswordAuthentication=no"] }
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
        var deadline = ProcessInfo.processInfo.systemUptime + 8
        var challenged = false
        while !FileManager.default.fileExists(atPath: path), process.isRunning,
              ProcessInfo.processInfo.systemUptime < deadline {
            if let text = try? String(contentsOf: promptFile, encoding: .utf8) {
                try? FileManager.default.removeItem(at: promptFile)
                var value = password
                if let challenges {
                    let prefix = "(\(endpoint.user)@\(endpoint.host)) "
                    let prompt = text.hasPrefix(prefix) ? String(text.dropFirst(prefix.count)) : text
                    let challenge = SSHChallenge(prompt: prompt, echo: false)
                    challenged = true
                    let reply = SSHChallengeReply()
                    challenges(challenge, reply.complete)
                    while !reply.ready, process.isRunning {
                        Thread.sleep(forTimeInterval: 0.025)
                    }
                    value = reply.value
                    deadline = ProcessInfo.processInfo.systemUptime + 8
                }
                guard process.isRunning else { break }
                guard let value, !value.contains("\0"), value.rangeOfCharacter(from: .newlines) == nil else {
                    throw SSHRemoteError.challengeCancelled
                }
                let pipe = FileHandle(fileDescriptor: responseFD, closeOnDealloc: false)
                try pipe.write(contentsOf: Data((value + "\n").utf8))
            }
            Thread.sleep(forTimeInterval: 0.025)
        }
        guard process.isRunning && FileManager.default.fileExists(atPath: path) else {
            let message = (try? String(contentsOf: diagnostics, encoding: .utf8)) ?? ""
            if message.contains("Permission denied") {
                if challenged { throw SSHRemoteError.challengeRejected }
                throw password == nil ? SSHRemoteError.passwordRequired : SSHRemoteError.wrongPassword
            }
            if message.contains("Host key verification failed") || message.contains("HOST IDENTIFICATION HAS CHANGED") {
                let detail = message.split(whereSeparator: \.isNewline).first {
                    $0.hasPrefix("No ") && $0.contains(" host key is known for ")
                }
                throw SSHRemoteError.hostKey(detail.map { "Host key verification failed.\nssh stderr: \($0)" }
                                             ?? "Host key verification failed.")
            }
            if challenged, message.contains("Connection closed by") || message.contains("Connection reset") {
                throw SSHRemoteError.challengeInterrupted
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

private final class SSHChallengeReply {
    private let lock = NSLock()
    private var result: String??
    var ready: Bool { lock.withLock { result != nil } }
    var value: String? { lock.withLock { result ?? nil } }

    func complete(_ value: String?) {
        lock.withLock { if result == nil { result = .some(value) } }
    }
}
