import Darwin
import Foundation

final class ControlConnection {
    static let minimumAPIRevision = 31
    static let apiRevision = 57
    typealias Object = [String: Any]
    let path: String
    let expectedPeerPID: pid_t?
    let reconnectToken: String?
    private let socket: UnixWebSocket
    private let lock = NSLock()
    private var pending: [String: (Result<Object, Error>) -> Void] = [:]
    private var disconnect: Error?

    init(path: String, expectedPeerPID: pid_t? = nil, reconnectToken: String? = nil,
         onDisconnect: @escaping () -> Void = {},
         onEvent: @escaping (Object) -> Void) throws {
        self.path = path
        self.expectedPeerPID = expectedPeerPID
        socket = try UnixWebSocket(path: path, route: "/api/control", subprotocol: "rex.control.v1",
                                   expectedPeerPID: expectedPeerPID)
        var hello: Object = [
            "type": "hello", "api_revision": Self.apiRevision, "api_min_revision": Self.minimumAPIRevision
        ]
        if let reconnectToken { hello["reconnect_token"] = reconnectToken }
        try socket.send(opcode: 1, JSONSerialization.data(withJSONObject: hello))
        let (opcode, bytes) = try socket.receive()
        guard opcode == 1, let welcome = try JSONSerialization.jsonObject(with: bytes) as? Object,
              welcome["type"] as? String == "welcome" else {
            throw SpotError.message("Control connection did not receive WELCOME")
        }
        self.reconnectToken = (welcome["client"] as? Object)?["reconnect_token"] as? String
        socket.setTimeout(seconds: 0)
        DispatchQueue.global(qos: .userInitiated).async { [self] in
            readReplies(onEvent: onEvent)
            onDisconnect()
        }
    }

    func close() { socket.closeGracefully() }

    private func readReplies(onEvent: (Object) -> Void) {
        do {
            while true {
                let (opcode, bytes) = try socket.receive()
                guard opcode == 1, let reply = try JSONSerialization.jsonObject(with: bytes) as? Object else { continue }
                if reply["type"] as? String == "event", let event = reply["payload"] as? Object {
                    onEvent(event)
                    continue
                }
                guard
                      let id = reply["id"] as? String,
                      let type = reply["type"] as? String, type == "response" || type == "error" else { continue }
                lock.lock()
                let callback = pending.removeValue(forKey: id)
                lock.unlock()
                if let failure = reply["error"] {
                    let message = (failure as? Object)?["message"] as? String ?? String(describing: failure)
                    callback?(.failure(SpotError.message(message)))
                } else if type == "response" {
                    callback?(.success(reply["payload"] as? Object ?? [:]))
                } else {
                    callback?(.failure(SpotError.message("Control request failed")))
                }
            }
        } catch {
            lock.lock()
            disconnect = error
            let callbacks = pending.values
            pending.removeAll()
            lock.unlock()
            callbacks.forEach { $0(.failure(error)) }
        }
    }

    func request(_ method: String, _ payload: Object = [:], timeout: TimeInterval = 8) throws -> Object {
        let id = UUID().uuidString
        let bytes = try JSONSerialization.data(withJSONObject: ["type": "request", "id": id,
                                                                 "method": method, "payload": payload])
        let reply = Reply()
        lock.lock()
        if let disconnect {
            lock.unlock()
            throw disconnect
        }
        pending[id] = reply.complete
        lock.unlock()
        defer {
            lock.lock()
            pending.removeValue(forKey: id)
            lock.unlock()
        }
        try socket.send(opcode: 1, bytes)
        guard reply.ready.wait(timeout: .now() + timeout) == .success, let result = reply.result else {
            throw SpotError.message("\(method) timed out")
        }
        return try result.get()
    }

    private final class Reply {
        let ready = DispatchSemaphore(value: 0)
        var result: Result<Object, Error>?

        func complete(_ result: Result<Object, Error>) {
            self.result = result
            ready.signal()
        }
    }
}

final class LocalSpotServer {
    private let path: String
    private let directory: URL
    private let process: Process
    private let exited: DispatchGroup
    private let ephemeral: Bool
    var pid: Int { Int(process.processIdentifier) }
    var pairingState: URL { directory.appendingPathComponent("state", isDirectory: true) }

    convenience init(bundle: Bundle = .main) throws {
        guard let binary = bundle.url(forResource: "spot", withExtension: nil, subdirectory: "bin") else {
            throw SpotError.message("The Spot app is missing its bundled server")
        }
        try self.init(executable: binary)
    }

    init(executable binary: URL, runtimeDirectory: URL? = nil, referenceRex: Bool = false,
         localHTTPListener: Bool = false, verifyOrphan: ((pid_t) throws -> Void)? = nil) throws {
        let directory: URL
        if let runtimeDirectory {
            directory = runtimeDirectory
        } else {
            var template = Array("/tmp/spot.XXXXXXXX".utf8CString)
            guard mkdtemp(&template) != nil else { throw SpotError.message("Could not create a private Spot runtime directory") }
            directory = URL(fileURLWithPath: String(cString: template))
        }
        ephemeral = runtimeDirectory == nil
        self.directory = directory
        path = directory.appendingPathComponent("s").path
        let home = directory.appendingPathComponent("home", isDirectory: true)
        let state = directory.appendingPathComponent("state", isDirectory: true)
        let process = Process()
        process.executableURL = binary
        process.arguments = ["server", "run", "--listen", "unix://\(path)", "--state-dir", state.path,
                             "--restore=\(!ephemeral)"]
        if localHTTPListener { process.arguments?.append(contentsOf: ["--extra-listen", "http://127.0.0.1:0", "--allow-anonymous"]) }
        process.currentDirectoryURL = home
        var environment = [
            "HOME": home.path,
            "PATH": "/usr/bin:/bin:/usr/sbin:/sbin",
            "SHELL": "/bin/zsh",
            "TMPDIR": directory.path,
            "SPOT_RUNTIME_DIR": directory.path,
            "XDG_CONFIG_HOME": home.appendingPathComponent(".config").path,
            "XDG_DATA_HOME": home.appendingPathComponent(".local/share").path,
            "XDG_STATE_HOME": home.appendingPathComponent(".local/state").path,
            "XDG_CACHE_HOME": home.appendingPathComponent(".cache").path
        ]
        if referenceRex { environment["REX_RUNTIME_DIR"] = directory.path }
        process.environment = environment
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = FileHandle.standardError
        self.process = process
        let exited = DispatchGroup()
        exited.enter()
        self.exited = exited
        do {
            let launchLock: FileHandle?
            if !ephemeral {
                try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true,
                                                        attributes: [.posixPermissions: 0o700])
                launchLock = try Self.lockRuntime(directory)
                try Self.clearPreviousSocket(path, verifyOrphan: verifyOrphan)
            } else {
                launchLock = nil
            }
            process.terminationHandler = { _ in
                try? launchLock?.close()
                exited.leave()
            }
            try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
            try FileManager.default.createDirectory(at: state, withIntermediateDirectories: true,
                                                    attributes: [.posixPermissions: 0o700])
            try process.run()
        } catch {
            exited.leave()
            if ephemeral { try? FileManager.default.removeItem(at: directory) }
            throw error
        }
    }

    private static func lockRuntime(_ directory: URL) throws -> FileHandle {
        var info = stat()
        guard lstat(directory.path, &info) == 0, info.st_mode & S_IFMT == S_IFDIR,
              info.st_mode & 0o777 == 0o700, info.st_uid == getuid() else {
            throw SpotError.message("The bundled Spot server requires a private runtime directory")
        }
        let fd = open(directory.appendingPathComponent("client.lock").path,
                      O_CREAT | O_NOFOLLOW | O_CLOEXEC | O_RDWR, S_IRUSR | S_IWUSR)
        guard fd >= 0 else { throw SpotError.message("Could not lock the Spot server runtime directory") }
        let handle = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        guard flock(fd, LOCK_EX | LOCK_NB) == 0 else {
            throw SpotError.message("Another Spot instance is using this server")
        }
        return handle
    }

    private static func clearPreviousSocket(_ path: String, verifyOrphan: ((pid_t) throws -> Void)?) throws {
        var old = stat()
        if lstat(path, &old) != 0, errno == ENOENT { return }
        let occupied = SpotError.message("The Spot server socket is already in use by another process")
        guard old.st_mode & S_IFMT == S_IFSOCK, old.st_uid == getuid() else { throw occupied }
        if let pid = try UnixWebSocket.localPeerPID(path) {
            guard let verifyOrphan else { throw occupied }
            try verifyOrphan(pid)
            let connection = try ControlConnection(path: path, expectedPeerPID: pid, onEvent: { _ in })
            defer { connection.close() }
            let status = try connection.request("server.status")
            guard status["pid"] as? Int == Int(pid) else { throw occupied }
            _ = try connection.request("server.stop")
            connection.close()
            let deadline = ProcessInfo.processInfo.systemUptime + 15
            while kill(pid, 0) == 0 {
                guard ProcessInfo.processInfo.systemUptime < deadline else {
                    throw SpotError.message("The previous Spot server did not finish saving its state")
                }
                Thread.sleep(forTimeInterval: 0.025)
            }
            guard errno == ESRCH else { throw occupied }
            while lstat(path, &old) == 0 {
                guard ProcessInfo.processInfo.systemUptime < deadline else {
                    throw SpotError.message("The previous Spot server did not release its socket")
                }
                Thread.sleep(forTimeInterval: 0.025)
            }
            guard errno == ENOENT else { throw occupied }
        } else {
            var current = stat()
            if lstat(path, &current) != 0, errno == ENOENT { return }
            guard current.st_dev == old.st_dev, current.st_ino == old.st_ino, unlink(path) == 0 else {
                throw occupied
            }
        }
    }

    func connect(onEvent: @escaping (ControlConnection.Object) -> Void = { _ in }) throws -> ControlConnection {
        let deadline = ProcessInfo.processInfo.systemUptime + 8
        while !FileManager.default.fileExists(atPath: path) {
            guard process.isRunning else { throw SpotError.message("The bundled Spot server exited at startup") }
            guard ProcessInfo.processInfo.systemUptime < deadline else {
                throw SpotError.message("The bundled Spot server did not create its socket")
            }
            Thread.sleep(forTimeInterval: 0.025)
        }
        return try ControlConnection(path: path, expectedPeerPID: process.processIdentifier, onEvent: onEvent)
    }

    func stop() {
        if process.isRunning { process.terminate() }
        exited.wait()
    }

    deinit {
        stop()
        if ephemeral { try? FileManager.default.removeItem(at: directory) }
    }
}

enum TerminalUpload {
    enum Source {
        case file(URL), image(Data)

        var name: String {
            switch self {
            case let .file(url): url.lastPathComponent
            case .image: "Clipboard.png"
            }
        }
    }

    static func send(_ sources: [Source], control: ControlConnection, session: String, pane: String) throws {
        guard sources.count <= 64 else { throw SpotError.message("A terminal can receive up to 64 files at a time.") }
        let batch = UUID().uuidString.lowercased()
        for (index, source) in sources.enumerated() {
            let size: Int
            let file: FileHandle?
            switch source {
            case let .file(url):
                let values = try url.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey])
                guard values.isRegularFile == true, let length = values.fileSize else {
                    throw SpotError.message("Terminal uploads require regular files.")
                }
                size = length
                file = try FileHandle(forReadingFrom: url)
            case let .image(data):
                size = data.count
                file = nil
            }
            defer { try? file?.close() }
            guard size <= 256 << 20 else { throw SpotError.message("A terminal file upload is limited to 256 MB.") }
            let reply = try control.request("com.superlogical.terminal.upload_begin", [
                "session_id": session, "block_id": pane,
                "args": ["ref": "upload:" + UUID().uuidString.lowercased(), "name": source.name, "size": size,
                         "batch": batch, "index": index, "count": sources.count]
            ])
            guard let encoded = reply["ticket"] as? String,
                  let ticket = Data(base64Encoded: encoded.replacingOccurrences(of: "-", with: "+")
                      .replacingOccurrences(of: "_", with: "/") + "=="), ticket.count == 16 else {
                throw SpotError.message("Invalid upload ticket")
            }
            let socket = try UnixWebSocket(path: control.path, route: "/api/data", subprotocol: "rex.data.bytes.v1",
                                           expectedPeerPID: control.expectedPeerPID)
            defer { socket.shutdown() }
            try socket.send(opcode: 2, Data([1]) + ticket)
            let (opcode, welcome) = try socket.receive()
            guard opcode == 2, welcome.count == 32, welcome.first == 0x81 else {
                throw SpotError.message("The server rejected the terminal upload.")
            }
            let chunkSize = 64 << 10
            if let file {
                while let chunk = try file.read(upToCount: chunkSize), !chunk.isEmpty {
                    try socket.send(opcode: 2, chunk)
                }
            } else if case let .image(data) = source {
                for start in stride(from: 0, to: data.count, by: chunkSize) {
                    try socket.send(opcode: 2, data.subdata(in: start..<min(start + chunkSize, data.count)))
                }
            }
            try socket.send(opcode: 2, Data())
            let (endOpcode, end) = try socket.receive()
            guard endOpcode == 2, end.isEmpty else { throw SpotError.message("The terminal upload did not finish.") }
        }
    }
}

final class TerminalStream {
    static let protocolName = "rex.data.terminal.v1"
    private let socket: UnixWebSocket
    let nonce: UInt64

    init(control: ControlConnection, session: String, block: String) throws {
        let response = try control.request("data.connect", [
            "session_id": session, "block_id": block,
            "data_ref_id": "terminal", "subprotocol": Self.protocolName
        ])
        guard let encoded = response["ticket"] as? String,
              let ticket = Data(base64Encoded: encoded.replacingOccurrences(of: "-", with: "+")
                  .replacingOccurrences(of: "_", with: "/") + "=="), ticket.count == 16 else {
            throw SpotError.message("Invalid terminal ticket")
        }
        socket = try UnixWebSocket(path: control.path, route: "/api/data", subprotocol: Self.protocolName,
                                   expectedPeerPID: control.expectedPeerPID)
        try socket.send(opcode: 2, Data([1]) + ticket)
        let (opcode, bytes) = try socket.receive()
        if opcode == 2, bytes.count == 2, bytes.first == 0x82, let reason = bytes.last {
            throw SpotError.message("Terminal data handshake rejected (reason \(reason))")
        }
        guard opcode == 2, bytes.count == 32, bytes.first == 0x81 else {
            throw SpotError.message("Terminal stream did not receive WELCOME")
        }
        nonce = bytes.suffix(8).reversed().reduce(0) { ($0 << 8) | UInt64($1) }
        guard nonce != 0 else { throw SpotError.message("Terminal WELCOME is missing its nonce") }
        socket.setTimeout(seconds: 0)
    }

    func receive() throws -> Data {
        let (opcode, bytes) = try socket.receive()
        guard opcode == 2 else { throw SpotError.message("Expected binary terminal output") }
        return bytes
    }

    func shutdown() { socket.shutdown() }
}
