import Darwin
import XCTest

class HelperOwningTestCase: XCTestCase {
    override class func setUp() {
        super.setUp()
        TestHelperProcesses.shared.observe()
    }

    override func tearDownWithError() throws {
        try super.tearDownWithError()
        let running = try TestHelperProcesses.running()
        XCTAssertTrue(running.isEmpty, "Test-spawned server helpers still running: \(running)")
    }
}

final class TestHelperProcesses: NSObject, XCTestObservation {
    static let shared = TestHelperProcesses()
    private let lock = NSLock()
    private var detached = [pid_t: String]()
    private lazy var observer: Void = XCTestObservationCenter.shared.addTestObserver(self)

    func observe() {
        lock.lock()
        defer { lock.unlock() }
        _ = observer
    }

    func trackDetached(_ pid: pid_t, socket: String) {
        lock.lock()
        defer { lock.unlock() }
        detached[pid] = socket
    }

    static func running() throws -> [pid_t] {
        try shared.runningHelpers()
    }

    private func runningHelpers() throws -> [pid_t] {
        lock.lock()
        let detached = detached
        lock.unlock()
        let ps = Process()
        let stdout = Pipe()
        ps.executableURL = URL(fileURLWithPath: "/bin/ps")
        ps.arguments = ["-axww", "-o", "pid=,ppid=,command="]
        ps.standardOutput = stdout
        try ps.run()
        let output = stdout.fileHandleForReading.readDataToEndOfFile()
        ps.waitUntilExit()
        guard ps.terminationStatus == 0 else {
            throw NSError(domain: "TestHelperProcesses", code: Int(ps.terminationStatus))
        }
        return String(decoding: output, as: UTF8.self).split(separator: "\n").compactMap { line in
            let fields = line.split(maxSplits: 2, whereSeparator: \.isWhitespace)
            guard fields.count == 3, let pid = pid_t(fields[0]), let parent = pid_t(fields[1]),
                  let args = fields[2].range(of: " server run --listen unix://") else { return nil }
            if parent == getpid() { return pid }
            guard let socket = detached[pid], fields[2][args.upperBound...].hasPrefix(socket + " ") else { return nil }
            return pid
        }
    }

    func testBundleDidFinish(_ testBundle: Bundle) {
        do {
            let running = try Self.running()
            guard running.isEmpty else {
                fatalError("Test-spawned server helpers still running at suite end: \(running)")
            }
            print("SPOT_TEST_HELPERS_RUNNING_AT_SUITE_END 0")
        } catch {
            fatalError("Could not check the suite for leaked server helpers: \(error)")
        }
    }
}
