import CryptoKit
import Darwin
import Foundation

enum SpotError: LocalizedError {
    case message(String)

    var errorDescription: String? {
        switch self {
        case let .message(message): return message
        }
    }
}

final class UnixWebSocket {
    private let fd: Int32
    private let writeLock = NSLock()
    private var buffer = Data()
    private var offset = 0
    private static let frameLimit = 64 << 20

    init(path: String, route: String, subprotocol: String, expectedPeerPID: pid_t? = nil) throws {
        fd = try Self.connectSocket(path)
        do {
            var noSignal: Int32 = 1
            _ = setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &noSignal, socklen_t(MemoryLayout<Int32>.size))
            setTimeout(seconds: 8)
            if let expectedPeerPID, Self.peerPID(fd) != expectedPeerPID {
                throw SpotError.message("Unix socket peer is not the launched Spot server")
            }
            try upgrade(route: route, subprotocol: subprotocol)
        } catch {
            Darwin.close(fd)
            throw error
        }
    }

    static func localPeerPID(_ path: String) throws -> pid_t? {
        let fd: Int32
        do {
            fd = try connectSocket(path)
        } catch let error as POSIXError where error.code == .ENOENT || error.code == .ECONNREFUSED {
            return nil
        }
        defer { Darwin.close(fd) }
        guard let pid = peerPID(fd) else { throw systemError("LOCAL_PEERPID") }
        return pid
    }

    private static func peerPID(_ fd: Int32) -> pid_t? {
        var peer: pid_t = 0
        var length = socklen_t(MemoryLayout<pid_t>.size)
        guard getsockopt(fd, SOL_LOCAL, LOCAL_PEERPID, &peer, &length) == 0,
              length == MemoryLayout<pid_t>.size, peer > 0 else { return nil }
        return peer
    }

    private static func connectSocket(_ path: String) throws -> Int32 {
        var address = sockaddr_un()
        let bytes = Array(path.utf8CString)
        guard bytes.count <= MemoryLayout.size(ofValue: address.sun_path) else {
            throw SpotError.message("Unix socket path is too long")
        }
        address.sun_family = sa_family_t(AF_UNIX)
        address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        withUnsafeMutableBytes(of: &address.sun_path) { $0.copyBytes(from: bytes.map(UInt8.init(bitPattern:))) }
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw systemError("socket") }
        var timeout = timeval(tv_sec: 8, tv_usec: 0)
        _ = setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, socklen_t(MemoryLayout<timeval>.size))
        let connected = withUnsafePointer(to: &address) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard connected == 0 else {
            let error = POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
            Darwin.close(fd)
            throw error
        }
        return fd
    }

    deinit { Darwin.close(fd) }

    func shutdown() { _ = Darwin.shutdown(fd, SHUT_RDWR) }

    func closeGracefully() {
        try? send(opcode: 8, Data([3, 232]), nonblocking: true)
        shutdown()
    }

    func setTimeout(seconds: Int) {
        var timeout = timeval(tv_sec: seconds, tv_usec: 0)
        _ = setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, socklen_t(MemoryLayout<timeval>.size))
        _ = setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, socklen_t(MemoryLayout<timeval>.size))
    }

    private static func systemError(_ operation: String) -> SpotError {
        .message("\(operation): \(String(cString: strerror(errno)))")
    }

    private func upgrade(route: String, subprotocol: String) throws {
        let key = Data((0..<16).map { _ in UInt8.random(in: .min ... .max) }).base64EncodedString()
        let lines = ["GET \(route) HTTP/1.1", "Host: localhost", "Upgrade: websocket",
                     "Connection: Upgrade", "Sec-WebSocket-Version: 13",
                     "Sec-WebSocket-Key: \(key)", "Sec-WebSocket-Protocol: \(subprotocol)", "", ""]
        try write(Data(lines.joined(separator: "\r\n").utf8))
        let terminator = Data([13, 10, 13, 10])
        while buffer.range(of: terminator) == nil {
            guard buffer.count <= 16 << 10 else { throw SpotError.message("Oversized WebSocket response") }
            try readMore()
        }
        let end = buffer.range(of: terminator)!.upperBound
        let response = String(decoding: buffer.prefix(end), as: UTF8.self).components(separatedBy: "\r\n")
        offset = end
        var headers: [String: String] = [:]
        for line in response.dropFirst() {
            guard let colon = line.firstIndex(of: ":") else { continue }
            headers[line[..<colon].lowercased()] = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
        }
        let accept = Data(Insecure.SHA1.hash(data: Data((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").utf8))).base64EncodedString()
        guard response.first?.split(separator: " ").dropFirst().first == "101",
              headers["upgrade"]?.lowercased() == "websocket",
              headers["sec-websocket-accept"] == accept,
              headers["sec-websocket-protocol"] == subprotocol else {
            throw SpotError.message("Unix listener did not accept the \(subprotocol) upgrade")
        }
    }

    func send(opcode: UInt8, _ payload: Data) throws {
        try send(opcode: opcode, payload, nonblocking: false)
    }

    private func send(opcode: UInt8, _ payload: Data, nonblocking: Bool) throws {
        var message = Data([0x80 | opcode])
        switch payload.count {
        case 0..<126:
            message.append(0x80 | UInt8(payload.count))
        case 126...65535:
            message.append(0x80 | 126)
            var size = UInt16(payload.count).bigEndian
            withUnsafeBytes(of: &size) { message.append(contentsOf: $0) }
        default:
            message.append(0x80 | 127)
            var size = UInt64(payload.count).bigEndian
            withUnsafeBytes(of: &size) { message.append(contentsOf: $0) }
        }
        let mask = (0..<4).map { _ in UInt8.random(in: .min ... .max) }
        message.append(contentsOf: mask)
        message.append(contentsOf: payload.enumerated().map { $0.element ^ mask[$0.offset % 4] })
        try write(message, nonblocking: nonblocking)
    }

    func receive() throws -> (UInt8, Data) {
        var message = Data()
        var messageOpcode: UInt8?
        while true {
            let base = [UInt8](try take(2))
            let final = base[0] & 0x80 != 0
            let opcode = base[0] & 0x0F
            guard base[0] & 0x70 == 0, base[1] & 0x80 == 0 else {
                throw SpotError.message("Unsupported WebSocket frame flags")
            }
            var size = UInt64(base[1])
            if size == 126 || size == 127 {
                size = try take(size == 126 ? 2 : 8).reduce(0) { ($0 << 8) | UInt64($1) }
            }
            guard size <= UInt64(Self.frameLimit - message.count),
                  opcode < 8 || (size <= 125 && final) else {
                throw SpotError.message("Invalid WebSocket frame size")
            }
            let payload = try take(Int(size))
            switch opcode {
            case 0 where messageOpcode != nil:
                message.append(payload)
            case 1, 2:
                guard messageOpcode == nil else { throw SpotError.message("Unexpected WebSocket message") }
                messageOpcode = opcode
                message = payload
            case 8:
                try? send(opcode: 8, payload)
                throw SpotError.message("Server closed its WebSocket")
            case 9:
                try send(opcode: 10, payload)
                continue
            case 10:
                continue
            default:
                throw SpotError.message("Unexpected WebSocket opcode \(opcode)")
            }
            if final, let messageOpcode { return (messageOpcode, message) }
        }
    }

    private func write(_ message: Data, nonblocking: Bool = false) throws {
        if nonblocking {
            guard writeLock.try() else { return }
        } else {
            writeLock.lock()
        }
        defer { writeLock.unlock() }
        try message.withUnsafeBytes { bytes in
            guard let base = bytes.baseAddress else { return }
            var sent = 0
            while sent < bytes.count {
                let size = Darwin.send(fd, base.advanced(by: sent), bytes.count - sent, nonblocking ? MSG_DONTWAIT : 0)
                if size < 0 && errno == EINTR { continue }
                guard size > 0 else { throw Self.systemError("send") }
                sent += size
            }
        }
    }

    private func take(_ count: Int) throws -> Data {
        while buffer.count - offset < count { try readMore() }
        defer { offset += count }
        return buffer.subdata(in: offset ..< offset + count)
    }

    private func readMore() throws {
        if offset > 0 {
            buffer = Data(buffer.dropFirst(offset))
            offset = 0
        }
        var scratch = [UInt8](repeating: 0, count: 16384)
        let result: Int
        while true {
            let size = Darwin.recv(fd, &scratch, scratch.count, 0)
            if size < 0 && errno == EINTR { continue }
            result = size
            break
        }
        guard result > 0 else {
            if result == 0 { throw SpotError.message("Server disconnected") }
            throw Self.systemError("receive")
        }
        buffer.append(contentsOf: scratch.prefix(result))
    }
}
