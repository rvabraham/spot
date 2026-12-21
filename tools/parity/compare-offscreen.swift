import CoreGraphics
import Darwin
import Foundation
import ImageIO
import UniformTypeIdentifiers

struct ComparisonError: Error, CustomStringConvertible {
    let description: String
    init(_ message: String) { description = message }
}

struct Pixels {
    let width: Int
    let height: Int
    var rgba: [UInt8]
    static let colorSpace = CGColorSpace(name: CGColorSpace.sRGB)!
    static let format = CGBitmapInfo.byteOrder32Big.rawValue | CGImageAlphaInfo.premultipliedLast.rawValue

    init(path: String) throws {
        let url = URL(fileURLWithPath: path)
        guard let imageSource = CGImageSourceCreateWithURL(url as CFURL, nil),
              let image = CGImageSourceCreateImageAtIndex(imageSource, 0, nil) else {
            throw ComparisonError("Cannot decode image: \(path)")
        }
        width = image.width
        height = image.height
        guard let context = CGContext(data: nil, width: width, height: height,
                                      bitsPerComponent: 8, bytesPerRow: width * 4,
                                      space: Self.colorSpace, bitmapInfo: Self.format),
              let data = context.data else {
            throw ComparisonError("Cannot allocate pixels: \(path)")
        }
        context.setBlendMode(.copy)
        context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
        rgba = Array(UnsafeRawBufferPointer(start: data, count: width * height * 4))
    }

    func writePNG(path: String) throws {
        let url = URL(fileURLWithPath: path)
        guard let provider = CGDataProvider(data: Data(rgba) as CFData),
              let image = CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32,
                                  bytesPerRow: width * 4, space: Self.colorSpace,
                                  bitmapInfo: CGBitmapInfo(rawValue: Self.format), provider: provider,
                                  decode: nil, shouldInterpolate: false, intent: .defaultIntent),
              let destination = CGImageDestinationCreateWithURL(url as CFURL, UTType.png.identifier as CFString, 1, nil) else {
            throw ComparisonError("Cannot create diff: \(path)")
        }
        CGImageDestinationAddImage(destination, image, nil)
        guard CGImageDestinationFinalize(destination) else { throw ComparisonError("Cannot write diff: \(path)") }
    }
}

struct Lab {
    let l: Double
    let a: Double
    let b: Double

    private static let linear = (0...255).map { byte -> Double in
        let v = Double(byte) / 255
        return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
    }

    init(_ rgba: [UInt8], at i: Int) {
        let r = Self.linear[Int(rgba[i])]
        let g = Self.linear[Int(rgba[i + 1])]
        let b = Self.linear[Int(rgba[i + 2])]
        func f(_ v: Double) -> Double {
            v > 216.0 / 24389 ? cbrt(v) : (24389.0 / 27 * v + 16) / 116
        }
        let x = f((0.4124564 * r + 0.3575761 * g + 0.1804375 * b) / 0.95047)
        let y = f(0.2126729 * r + 0.7151522 * g + 0.0721750 * b)
        let z = f((0.0193339 * r + 0.1191920 * g + 0.9503041 * b) / 1.08883)
        self.l = 116 * y - 16
        self.a = 500 * (x - y)
        self.b = 200 * (y - z)
    }

    func deltaE2000(to other: Self) -> Double {
        let degree = Double.pi / 180
        let twentyFive7 = 6103515625.0
        let c = (hypot(a, b) + hypot(other.a, other.b)) / 2
        let c7 = pow(c, 7)
        let g = 0.5 * (1 - sqrt(c7 / (c7 + twentyFive7)))
        let a1 = (1 + g) * a
        let a2 = (1 + g) * other.a
        let c1 = hypot(a1, b)
        let c2 = hypot(a2, other.b)
        func hue(_ a: Double, _ b: Double) -> Double {
            if a == 0 && b == 0 { return 0 }
            let angle = atan2(b, a) / degree
            return angle < 0 ? angle + 360 : angle
        }
        let h1 = hue(a1, b)
        let h2 = hue(a2, other.b)
        let bothChromatic = c1 != 0 && c2 != 0
        var dh = bothChromatic ? h2 - h1 : 0
        if dh > 180 { dh -= 360 }
        if dh < -180 { dh += 360 }
        let sumH = h1 + h2
        let h: Double
        if !bothChromatic { h = sumH }
        else if abs(h1 - h2) <= 180 { h = sumH / 2 }
        else { h = (sumH + (sumH < 360 ? 360 : -360)) / 2 }
        let dH = 2 * sqrt(c1 * c2) * sin(dh * degree / 2)
        let meanL = (l + other.l) / 2 - 50
        let meanC = (c1 + c2) / 2
        let t = 1 - 0.17 * cos((h - 30) * degree) + 0.24 * cos(2 * h * degree)
            + 0.32 * cos((3 * h + 6) * degree) - 0.20 * cos((4 * h - 63) * degree)
        let meanC7 = pow(meanC, 7)
        let theta = 30 * exp(-pow((h - 275) / 25, 2))
        let rotation = -2 * sqrt(meanC7 / (meanC7 + twentyFive7)) * sin(2 * theta * degree)
        let dl = (other.l - l) / (1 + 0.015 * meanL * meanL / sqrt(20 + meanL * meanL))
        let dc = (c2 - c1) / (1 + 0.045 * meanC)
        let deltaH = dH / (1 + 0.015 * meanC * t)
        return sqrt(max(0, dl * dl + dc * dc + deltaH * deltaH + rotation * dc * deltaH))
    }
}

func compareStructure(_ golden: Pixels, _ actual: Pixels, output: String, heatmap: Bool) throws {
    guard stride(from: 3, to: golden.rgba.count, by: 4).allSatisfy({
        golden.rgba[$0] == 255 && actual.rgba[$0] == 255
    }) else { throw ComparisonError("Perceptual comparison requires opaque images") }
    let width = golden.width
    let height = golden.height
    let count = width * height
    func luma(_ rgba: [UInt8], _ i: Int) -> Double {
        0.2126 * Double(rgba[i]) + 0.7152 * Double(rgba[i + 1]) + 0.0722 * Double(rgba[i + 2])
    }
    var edges = actual
    var changed = 0
    var moments = [SIMD8<Double>]()
    moments.reserveCapacity(count)
    for i in 0..<count {
        let p = i * 4
        let x = luma(golden.rgba, p)
        let y = luma(actual.rgba, p)
        moments.append(SIMD8(x, y, x * x, y * y, x * y, 0, 0, 0))
        if golden.rgba[p] != actual.rgba[p] || golden.rgba[p + 1] != actual.rgba[p + 1]
            || golden.rgba[p + 2] != actual.rgba[p + 2] {
            let delta = Lab(golden.rgba, at: p).deltaE2000(to: Lab(actual.rgba, at: p))
            if delta > 3 { changed += 1 }
            if heatmap {
                edges.rgba[p] = delta > 3 ? 255 : 0
                edges.rgba[p + 1] = UInt8(min(delta * 8, 255))
                edges.rgba[p + 2] = 0
            }
        } else if heatmap {
            edges.rgba[p] = 0
            edges.rgba[p + 1] = 0
            edges.rgba[p + 2] = 0
        }
    }
    let radius = 5
    let weights = (-radius...radius).map { exp(-Double($0 * $0) / (2 * 1.5 * 1.5)) }
    let weightSum = weights.reduce(0, +)
    let kernel = weights.map { $0 / weightSum }
    let zero = SIMD8<Double>(repeating: 0)
    var horizontal = [SIMD8<Double>](repeating: zero, count: count)
    for row in 0..<height {
        for col in 0..<width {
            let i = row * width + col
            for k in -radius...radius {
                let j = row * width + min(width - 1, max(0, col + k))
                horizontal[i] += moments[j] * kernel[k + radius]
            }
        }
    }
    let c1: Double = pow(2.55, 2)
    let c2: Double = pow(7.65, 2)
    var ssim = 0.0
    for row in 0..<height {
        for col in 0..<width {
            let i = row * width + col
            var m = zero
            for k in -radius...radius {
                let j = min(height - 1, max(0, row + k)) * width + col
                m += horizontal[j] * kernel[k + radius]
            }
            let x2 = m[0] * m[0]
            let y2 = m[1] * m[1]
            let xy = m[0] * m[1]
            ssim += ((2 * xy + c1) * (2 * (m[4] - xy) + c2))
                / ((x2 + y2 + c1) * (m[2] - x2 + m[3] - y2 + c2))
            if heatmap { continue }
            let dx = moments[row * width + min(width - 1, col + 1)] - moments[row * width + max(0, col - 1)]
            let dy = moments[min(height - 1, row + 1) * width + col] - moments[max(0, row - 1) * width + col]
            let goldenEdge = hypot(dx[0], dy[0]) >= 18
            let actualEdge = hypot(dx[1], dy[1]) >= 18
            let gray = UInt8(32 + moments[i][0] / 3)
            let color: (UInt8, UInt8, UInt8)
            switch (goldenEdge, actualEdge) {
            case (true, false): color = (255, 149, 0)
            case (false, true): color = (0, 222, 255)
            case (true, true): color = (235, 235, 235)
            case (false, false): color = (gray, gray, gray)
            }
            let p = i * 4
            edges.rgba[p] = color.0
            edges.rgba[p + 1] = color.1
            edges.rgba[p + 2] = color.2
        }
    }
    try edges.writePNG(path: output)
    print(String(format: "DeltaE2000 > 3: %d/%d (%.4f%%); SSIM: %.6f",
                 changed, count, 100 * Double(changed) / Double(count), ssim / Double(count)))
}

func compare(_ inputs: [String]) throws -> Int32 {
    var arguments = inputs
    let heatmap = arguments.first == "--heatmap"
    let perceptual = arguments.first == "--perceptual" || heatmap
    if perceptual { arguments.removeFirst() }
    guard (3...4).contains(arguments.count),
          !perceptual || arguments.count == 3,
          let allowed = arguments.count == 4 ? Int(arguments[3]) : 0, allowed >= 0 else {
        throw ComparisonError("Usage: swift compare-offscreen.swift [--perceptual|--heatmap] GOLDEN_IMAGE ACTUAL_IMAGE DIFF_PNG [MAX_CHANGED_PIXELS]")
    }
    let golden = try Pixels(path: arguments[0])
    let actual = try Pixels(path: arguments[1])
    guard golden.width == actual.width, golden.height == actual.height else {
        throw ComparisonError("Size mismatch: golden \(golden.width)×\(golden.height), actual \(actual.width)×\(actual.height)")
    }
    let diffURL = URL(fileURLWithPath: arguments[2]).standardizedFileURL.resolvingSymlinksInPath()
    guard !FileManager.default.fileExists(atPath: diffURL.path) else {
        throw ComparisonError("Diff path already exists: \(diffURL.path)")
    }
    if perceptual {
        try compareStructure(golden, actual, output: diffURL.path, heatmap: heatmap)
        return 0
    }
    var diff = actual
    var changed = 0
    for offset in stride(from: 0, to: actual.rgba.count, by: 4) {
        let matches = (0..<4).allSatisfy { golden.rgba[offset + $0] == actual.rgba[offset + $0] }
        if matches {
            for channel in 0..<3 { diff.rgba[offset + channel] = 32 + actual.rgba[offset + channel] / 4 }
        } else {
            changed += 1
            diff.rgba[offset] = 255
            diff.rgba[offset + 1] = 0
            diff.rgba[offset + 2] = 255
        }
        diff.rgba[offset + 3] = 255
    }
    try diff.writePNG(path: diffURL.path)
    print("\(golden.width)×\(golden.height): \(changed)/\(golden.width * golden.height) pixels differ (limit \(allowed))")
    return changed <= allowed ? 0 : 1
}

do {
    exit(try compare(Array(CommandLine.arguments.dropFirst())))
} catch {
    FileHandle.standardError.write(Data("\(error)\n".utf8))
    exit(2)
}
