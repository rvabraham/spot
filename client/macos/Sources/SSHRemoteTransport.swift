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

    case system, secretive
    case onePassword = "1password"
    case bitwarden
    case yubikey = "yubikey_agent"
    case gpg = "gpg_agent"
    case custom

    var title: String {
        switch self {
        case .system: "System"
        case .secretive: "Secretive"
        case .onePassword: "1Password"
        case .bitwarden: "Bitwarden"
        case .yubikey: "yubikey-agent"
        case .gpg: "gpg-agent"
        case .custom: "Custom"
        }
    }

    func socket(_ value: String, exists: (String) -> Bool = FileManager.default.fileExists(atPath:)) throws -> String? {
        let candidates: [String]
        switch self {
        case .system: return nil
        case .custom:
            let path = (value as NSString).expandingTildeInPath
            guard path.hasPrefix("/"), !path.contains("\0") else {
                throw SpotError.message("Enter an absolute path to the custom SSH agent socket.")
            }
            return path
        case .secretive: candidates = ["~/Library/Containers/com.maxgoedjen.Secretive.SecretAgent/Data/socket.ssh"]
        case .onePassword: candidates = ["~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock", "~/.1password/agent.sock"]
        case .bitwarden: candidates = ["~/Library/Containers/com.bitwarden.desktop/Data/.bitwarden-ssh-agent.sock", "~/.bitwarden-ssh-agent.sock"]
        case .yubikey: candidates = ["/opt/homebrew/var/run/yubikey-agent.sock", "/usr/local/var/run/yubikey-agent.sock"]
        case .gpg: candidates = ["~/.gnupg/S.gpg-agent.ssh"]
        }
        let paths = candidates.map { ($0 as NSString).expandingTildeInPath }
        guard let path = paths.first(where: exists) else {
            throw SpotError.message("Could not find the \(title) SSH agent socket.")
        }
        return path
    }

    func status(_ value: String) async -> SSHAgentStatus {
        await Task.detached(priority: .utility) {
            var environment = ProcessInfo.processInfo.environment
            do {
                if let path = try socket(value) { environment["SSH_AUTH_SOCK"] = path }
            } catch {
                return .unavailable
            }
            let process = Process()
            let output = Pipe()
            process.executableURL = URL(fileURLWithPath: "/usr/bin/ssh-add")
            process.arguments = ["-l"]
            process.environment = environment
            process.standardOutput = output
            process.standardError = FileHandle.nullDevice
            do { try process.run() }
            catch { return .unavailable }
            let timeout = DispatchWorkItem { if process.isRunning { process.terminate() } }
            DispatchQueue.global(qos: .utility).asyncAfter(deadline: .now() + 2, execute: timeout)
            let data = output.fileHandleForReading.readDataToEndOfFile()
            process.waitUntilExit()
            timeout.cancel()
            return SSHAgentStatus(exitCode: process.terminationStatus, output: data)
        }.value
    }
}

enum SSHAgentStatus: Equatable {
    case unavailable, keys(Int)

    init(exitCode: Int32, output: Data) {
        switch exitCode {
        case 0: self = .keys(output.split(separator: 10).count)
        case 1: self = .keys(0)
        default: self = .unavailable
        }
    }

    var title: String {
        switch self {
        case .unavailable: "Not running"
        case .keys(0): "No keys"
        case .keys(1): "1 key"
        case let .keys(count): "\(count) keys"
        }
    }
}

struct SSHForwardTarget: Equatable {
    let host: String
    let port: UInt16
    private let url: URLComponents

    init?(_ raw: String) {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let address: String
        if UInt16(value) != nil { address = "http://127.0.0.1:\(value)" }
        else { address = value.contains("://") ? value : "http://\(value)" }
        guard let url = URLComponents(string: address), let host = url.host, !host.isEmpty,
              host.utf8.allSatisfy({ $0.isASCIIHostCharacter }), url.user == nil, url.password == nil else { return nil }
        let defaults: [String: Int] = ["http": 80, "https": 443, "ssh": 22, "postgres": 5432, "postgresql": 5432,
                                       "mysql": 3306, "redis": 6379, "vnc": 5900]
        guard let number = url.port ?? (value.contains("://") ? defaults[url.scheme?.lowercased() ?? ""] : nil),
              let port = UInt16(exactly: number), port > 0 else { return nil }
        self.host = host == "localhost" ? "127.0.0.1" : host
        self.port = port
        self.url = url
    }

    func localURL(port: UInt16) -> URL? {
        var url = url
        url.host = "localhost"
        url.port = Int(port)
        return url.url
    }

    static func remoteWebLink(_ link: String) -> Self? {
        guard let url = URLComponents(string: link), let scheme = url.scheme?.lowercased(),
              ["http", "https"].contains(scheme), let host = url.host?.lowercased(),
              ["localhost", "127.0.0.1", "[::1]", "::1"].contains(host) else { return nil }
        return Self(link)
    }
}

private extension UInt8 {
    var isASCIIHostCharacter: Bool {
        (48...57).contains(self) || (65...90).contains(self) || (97...122).contains(self) || [45, 46, 58, 91, 93, 95].contains(self)
    }
}

struct SSHPortForward: Identifiable {
    var id: UInt16 { localPort }
    var pickerTitle: String { "localhost:\(localPort)" }
    let localPort: UInt16
    let localURL: URL
    let target: SSHForwardTarget
}

final class SSHRemoteTransport {
    private let directory: URL
    private let process = Process()
    private let path: String
    private let controlPath: String
    private let endpoint: SSHEndpoint

    init(endpoint: SSHEndpoint, knownHosts: URL?, password: String?, agentSocket: String?,
         answer: ((SSHChallenge, @escaping (String?) -> Void) -> Void)? = nil) throws {
        var template = Array("/tmp/spot-ssh.XXXXXXXX".utf8CString)
        guard mkdtemp(&template) != nil else { throw SpotError.message("Could not create a private SSH directory") }
        directory = URL(fileURLWithPath: String(cString: template))
        path = directory.appendingPathComponent("socket").path
        controlPath = directory.appendingPathComponent("control").path
        self.endpoint = endpoint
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
            "-o", "ControlMaster=yes", "-o", "ControlPersist=no", "-S", controlPath,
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

    func connect(reconnectToken: String? = nil, onDisconnect: @escaping () -> Void,
                 onEvent: @escaping (ControlConnection.Object) -> Void) throws -> ControlConnection {
        try ControlConnection(path: path, reconnectToken: reconnectToken, onDisconnect: onDisconnect, onEvent: onEvent)
    }

    func forward(_ target: SSHForwardTarget) throws -> SSHPortForward {
        var port = target.port
        do {
            try configureForward("forward", target: target, localPort: port)
        } catch {
            port = try Self.availableLoopbackPort()
            try configureForward("forward", target: target, localPort: port)
        }
        guard let url = target.localURL(port: port) else {
            try? configureForward("cancel", target: target, localPort: port)
            throw SpotError.message("Could not create the forwarded link.")
        }
        return SSHPortForward(localPort: port, localURL: url, target: target)
    }

    func closeForward(_ forward: SSHPortForward) throws {
        try configureForward("cancel", target: forward.target, localPort: forward.localPort)
    }

    private func configureForward(_ operation: String, target: SSHForwardTarget, localPort: UInt16) throws {
        guard process.isRunning else { throw SpotError.message("The SSH connection is closed.") }
        let child = Process()
        child.executableURL = process.executableURL
        let destination = target.host.contains(":") && !target.host.hasPrefix("[") ? "[\(target.host)]" : target.host
        child.arguments = ["-F", "/dev/null", "-S", controlPath, "-O", operation,
                           "-L", "127.0.0.1:\(localPort):\(destination):\(target.port)", "--", endpoint.host]
        child.standardInput = FileHandle.nullDevice
        child.standardOutput = FileHandle.nullDevice
        let errors = Pipe()
        child.standardError = errors
        try child.run()
        let message = String(decoding: errors.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
        child.waitUntilExit()
        guard child.terminationStatus == 0 else {
            throw SpotError.message(message.trimmingCharacters(in: .whitespacesAndNewlines))
        }
    }

    private static func availableLoopbackPort() throws -> UInt16 {
        let fd = socket(AF_INET, SOCK_STREAM, 0)
        guard fd >= 0 else { throw POSIXError(.EADDRNOTAVAIL) }
        defer { Darwin.close(fd) }
        var addr = sockaddr_in()
        addr.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        addr.sin_family = sa_family_t(AF_INET)
        addr.sin_addr.s_addr = inet_addr("127.0.0.1")
        var length = socklen_t(addr.sin_len)
        let result = withUnsafeMutablePointer(to: &addr) { ptr in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                bind(fd, $0, length) == 0 && getsockname(fd, $0, &length) == 0
            }
        }
        guard result else { throw POSIXError(.EADDRNOTAVAIL) }
        return UInt16(bigEndian: addr.sin_port)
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
