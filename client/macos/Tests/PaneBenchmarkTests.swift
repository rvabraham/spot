import AppKit
import Darwin
import Metal
import XCTest

final class PaneBenchmarkTests: XCTestCase {
    private let workload = "LC_ALL=C awk 'BEGIN {for (i=1;i<=2048;i++) printf \"%05d Spot pane benchmark: abcdefghijklmnopqrstuvwxyz0123456789\\n\",i}'; printf '\\nSPOT_%s\\n' THROUGHPUT_DONE"
    private let input = "printf '\\nSPOT_%s\\n' INPUT_DONE"

    func testPrivatePanePerformance() throws {
        let env = ProcessInfo.processInfo.environment
        guard env["SPOT_PANE_BENCHMARK"] == "1" || env["TEST_RUNNER_SPOT_PANE_BENCHMARK"] == "1" else {
            throw XCTSkip("Set TEST_RUNNER_SPOT_PANE_BENCHMARK=1 to measure private panes")
        }
        let paneCount = try XCTUnwrap(Int(env["SPOT_BENCHMARK_PANES"] ?? env["TEST_RUNNER_SPOT_BENCHMARK_PANES"] ?? "50"))
        XCTAssertTrue((1...50).contains(paneCount))
        guard (1...50).contains(paneCount) else { return }
        let products = Bundle(for: Self.self).bundleURL.deletingLastPathComponent()
        let bundle = try XCTUnwrap(Bundle(url: products.appendingPathComponent("Spot.app")))
        let server = try LocalSpotServer(bundle: bundle)
        let control = try server.connect()
        defer { control.close() }
        let device = try XCTUnwrap(MTLCreateSystemDefaultDevice())
        let renderer = try TerminalMetalRenderer(device: device)
        let layout = ["block": ["flavor": "com.superlogical.terminal.shell"]]
        let created = try control.request("session.create", ["initial_windows": [["layout": layout]]])
        let session = try XCTUnwrap(created["session_id"] as? String)
        let first = try XCTUnwrap((created["initial_windows"] as? [[String: Any]])?.first)
        let anchor = try XCTUnwrap((first["block_ids"] as? [String])?.first)
        _ = try control.request("session.attach", ["session_id": session])
        let baseline = try footprint()
        var panes: [(id: String, stream: TerminalStream, surface: TerminalSurface)] = []
        defer { panes.forEach { $0.stream.shutdown() } }
        let clock = ProcessInfo.processInfo

        func open(_ block: String) throws {
            do {
                let stream = try TerminalStream(control: control, session: session, block: block)
                panes.append((block, stream, TerminalSurface(nonce: stream.nonce, onChange: {})))
            } catch {
                throw SpotError.message("Opening pane \(panes.count + 1) of \(paneCount): \(error.localizedDescription)")
            }
        }

        func renderCommand(in index: Int, command: String, marker: String) throws -> (bytes: Int, seconds: Double) {
            let (block, stream, surface) = panes[index]
            let timeout = DispatchWorkItem { stream.shutdown() }
            DispatchQueue.global().asyncAfter(deadline: .now() + 20, execute: timeout)
            defer { timeout.cancel() }
            let completion = Data(marker.utf8)
            var tail = Data()
            var byteCount = 0
            let start = clock.systemUptime
            _ = try control.request("com.superlogical.terminal.write",
                                    ["session_id": session, "block_id": block, "args": ["data": command + "\r"]])
            repeat {
                let bytes = try stream.receive()
                byteCount += bytes.count
                try surface.append(bytes)
                tail.append(bytes)
                if tail.range(of: completion) != nil { break }
                tail = Data(tail.suffix(completion.count - 1))
            } while true
            _ = try renderer.renderOffscreen(surface: surface, width: 656, height: 400,
                                              cellSize: CGSize(width: 8, height: 16), fontSize: 12,
                                              origin: CGPoint(x: 8, y: 8), foreground: .white, background: .black)
            return (byteCount, clock.systemUptime - start)
        }

        func measure() throws {
            var bytes = 0
            var elapsed = 0.0
            var latency: [Double] = []
            for index in panes.indices {
                let burst = try renderCommand(in: index, command: workload, marker: "SPOT_THROUGHPUT_DONE")
                XCTAssertGreaterThan(burst.bytes, 120_000)
                bytes += burst.bytes
                elapsed += burst.seconds
                latency.append(1000 * (try renderCommand(in: index, command: input, marker: "SPOT_INPUT_DONE")).seconds)
            }
            latency.sort()
            let resident = try footprint()
            let average = Int64(resident) - Int64(baseline)
            print(String(format: "SPOT_PANE_BENCH panes=%d samples=%d wire_bytes=%d throughput_Bps=%.0f p50_input_to_frame_ms=%.2f p95_input_to_frame_ms=%.2f client_footprint_delta_bytes=%lld client_delta_bytes_per_pane=%lld",
                         panes.count, latency.count, bytes, Double(bytes) / elapsed,
                         latency[(latency.count - 1) / 2], latency[Int(ceil(Double(latency.count) * 0.95)) - 1],
                         average, average / Int64(panes.count)))
        }

        try open(anchor)
        try measure()
        guard paneCount > 1 else { return }
        var previous = anchor
        for _ in 1..<paneCount {
            let split = try control.request("session.new_split", [
                "session_id": session, "anchor_id": previous, "direction": "horizontal",
                "side": "after", "layout": layout
            ])
            previous = try XCTUnwrap((split["block_ids"] as? [String])?.first)
            try open(previous)
        }
        try measure()
    }

    private func footprint() throws -> UInt64 {
        var info = task_vm_info_data_t()
        let length = MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<integer_t>.size
        var count = mach_msg_type_number_t(length)
        let status = withUnsafeMutablePointer(to: &info) {
            $0.withMemoryRebound(to: integer_t.self, capacity: length) {
                task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count)
            }
        }
        guard status == KERN_SUCCESS else { throw SpotError.message("Could not read benchmark task footprint: \(status)") }
        return info.phys_footprint
    }
}
