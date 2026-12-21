import CoreGraphics
import Foundation

enum TerminalBoldBrightMode: String, CaseIterable {
    static let preferenceKey = "Workspace.terminalBoldBrightMode"
    static let legacyPreferenceKey = "Workspace.terminalBoldBrightColors"

    case off, always
    case lightThemes = "light_themes"
    case darkThemes = "dark_themes"

    static var choices: [(String, String)] {
        [(off.rawValue, "Off"), (always.rawValue, "Always"),
         (lightThemes.rawValue, "Light Themes"), (darkThemes.rawValue, "Dark Themes")]
    }

    init(value: String, legacyEnabled: Bool) {
        self = Self(rawValue: value) ?? (legacyEnabled ? .always : .off)
    }

    func isEnabled(dark: Bool) -> Bool {
        self == .always || (dark ? self == .darkThemes : self == .lightThemes)
    }
}

struct TerminalColorOptions {
    var displayP3 = false
    var minimumContrast = false
    var boldBrightColors = false
    var textPalette: [UInt32] = []
    var textOpacity: Float = 1

    var colorSpace: CGColorSpace? {
        CGColorSpace(name: displayP3 ? CGColorSpace.displayP3 : CGColorSpace.sRGB)
    }

    static func ansiPalette(_ colors: [UInt32]) -> [UInt32] {
        colors.count == 8 ? colors + colors : colors
    }

    func resolvedText(_ color: SIMD4<Float>, background: SIMD4<Float>, usePalette: Bool,
                      ansiIndex: Int? = nil) -> SIMD4<Float> {
        var result = color
        if usePalette, !textPalette.isEmpty {
            func channels(_ rgb: UInt32) -> SIMD3<Float> {
                SIMD3(Float((rgb >> 16) & 255), Float((rgb >> 8) & 255), Float(rgb & 255)) / 255
            }
            let match: SIMD3<Float>?
            if let ansiIndex, textPalette.indices.contains(ansiIndex) {
                match = channels(textPalette[ansiIndex])
            } else {
                let original = SIMD3(color.x, color.y, color.z)
                match = textPalette.lazy.map(channels).min { lhs, rhs in
                    let a = lhs - original
                    let b = rhs - original
                    return (a * a).sum() < (b * b).sum()
                }
            }
            if let match { result = SIMD4(match.x, match.y, match.z, color.w) }
        }
        guard minimumContrast else { return result }
        let coefficients: SIMD3<Float> = displayP3 ? SIMD3(0.2290, 0.6917, 0.0793) : SIMD3(0.2126, 0.7152, 0.0722)
        func linear(_ value: Float) -> Float {
            value <= 0.04045 ? value / 12.92 : pow((value + 0.055) / 1.055, 2.4)
        }
        func luminance(_ color: SIMD4<Float>) -> Float {
            (SIMD3(linear(color.x), linear(color.y), linear(color.z)) * coefficients).sum()
        }
        let backdrop = luminance(background)
        let text = luminance(result)
        let darkContrast = (backdrop + 0.05) / 0.05
        let lightContrast = 1.05 / (backdrop + 0.05)
        let contrast = (max(backdrop, text) + 0.05) / (min(backdrop, text) + 0.05)
        guard contrast < 4.5 else { return result }
        let light = lightContrast >= darkContrast
        let target: Float = light ? (backdrop + 0.05) * 4.5 - 0.05 : (backdrop + 0.05) / 4.5 - 0.05
        let endpoint = SIMD4<Float>(light ? 1 : 0, light ? 1 : 0, light ? 1 : 0, result.w)
        var lower: Float = 0
        var upper: Float = 1
        for _ in 0..<10 {
            let fraction = (lower + upper) / 2
            let value = luminance(result + (endpoint - result) * fraction)
            if light ? value >= target : value <= target { upper = fraction }
            else { lower = fraction }
        }
        return result + (endpoint - result) * upper
    }
}
