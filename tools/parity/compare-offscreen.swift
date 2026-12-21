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

func compare(_ arguments: [String]) throws -> Int32 {
    guard (3...4).contains(arguments.count),
          let allowed = arguments.count == 4 ? Int(arguments[3]) : 0, allowed >= 0 else {
        throw ComparisonError("Usage: swift compare-offscreen.swift GOLDEN_IMAGE ACTUAL_IMAGE DIFF_PNG [MAX_CHANGED_PIXELS]")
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
