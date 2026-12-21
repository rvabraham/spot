import CryptoKit
import Foundation

struct SSHHostKey: Codable, Equatable {
    let endpoint: String
    let type: String
    let key: Data

    var fingerprint: String {
        "SHA256:" + Data(SHA256.hash(data: key)).base64EncodedString().replacingOccurrences(of: "=", with: "")
    }

    var knownHost: String { "\(endpoint) \(type) \(key.base64EncodedString())\n" }
}

enum SSHRemoteError: LocalizedError {
    case passwordRequired
    case wrongPassword
    case hostKey(String)
    case connection(String)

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

    var knownHost: String { port == 22 ? host : "[\(host)]:\(port)" }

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

    func scanKey() throws -> SSHHostKey {
        let scan = Process()
        let output = Pipe()
        scan.executableURL = URL(fileURLWithPath: "/usr/bin/ssh-keyscan")
        scan.arguments = ["-T", "3", "-p", String(port), "-t", "ed25519,ecdsa,rsa", host]
        scan.standardInput = FileHandle.nullDevice
        scan.standardError = FileHandle.nullDevice
        scan.standardOutput = output
        try scan.run()
        let text = String(decoding: output.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
        scan.waitUntilExit()
        let keys = text.split(whereSeparator: \.isNewline).compactMap { line -> SSHHostKey? in
            let fields = line.split(whereSeparator: \.isWhitespace)
            guard fields.count == 3, let key = Data(base64Encoded: String(fields[2])), !key.isEmpty else { return nil }
            let type = String(fields[1])
            guard type == "ssh-ed25519" || type == "ssh-rsa" || type.hasPrefix("ecdsa-sha2-") else { return nil }
            return SSHHostKey(endpoint: knownHost, type: type, key: key)
        }
        guard let key = keys.first(where: { $0.type == "ssh-ed25519" }) ?? keys.first else {
            throw SSHRemoteError.connection("Couldn't Connect")
        }
        return key
    }
}

final class SSHRemoteTransport {
    private let directory: URL
    private let process = Process()
    private let path: String

    init(endpoint: SSHEndpoint, key: SSHHostKey, password: String?) throws {
        guard key.endpoint == endpoint.knownHost else { throw SSHRemoteError.hostKey("Host key verification failed.") }
        var template = Array("/tmp/spot-ssh.XXXXXXXX".utf8CString)
        guard mkdtemp(&template) != nil else { throw SpotError.message("Could not create a private SSH directory") }
        directory = URL(fileURLWithPath: String(cString: template))
        path = directory.appendingPathComponent("socket").path
        let knownHosts = directory.appendingPathComponent("known_hosts")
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
        try Data(key.knownHost.utf8).write(to: knownHosts)
        var env = ProcessInfo.processInfo.environment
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
        process.arguments = [
            "-F", "/dev/null", "-N", "-T", "-p", String(endpoint.port), "-l", endpoint.user,
            "-o", "BatchMode=\(password == nil ? "yes" : "no")", "-o", "NumberOfPasswordPrompts=1",
            "-o", "KbdInteractiveAuthentication=no", "-o", "ConnectTimeout=5", "-o", "ExitOnForwardFailure=yes",
            "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=\(knownHosts.path)",
            "-o", "GlobalKnownHostsFile=/dev/null", "-o", "CheckHostIP=no",
            "-o", "HostKeyAlgorithms=\(key.type == "ssh-rsa" ? "rsa-sha2-512,rsa-sha2-256" : key.type)",
            "-L", "\(path):\(endpoint.socket)", "--", endpoint.host
        ]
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
                throw SSHRemoteError.hostKey("Host key verification failed.")
            }
            throw SSHRemoteError.connection("Couldn't Connect")
        }
        keepDirectory = true
    }

    func connect(onEvent: @escaping (ControlConnection.Object) -> Void) throws -> ControlConnection {
        try ControlConnection(path: path, onEvent: onEvent)
    }

    deinit {
        if process.isRunning { process.terminate() }
        try? FileManager.default.removeItem(at: directory)
    }
}
