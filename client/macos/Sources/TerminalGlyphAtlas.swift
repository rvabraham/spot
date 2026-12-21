import AppKit
import CoreText
import Metal

enum TerminalFontWeight: String, CaseIterable {
    case regular, medium, semibold, bold

    var value: NSFont.Weight {
        switch self {
        case .regular: .regular
        case .medium: .medium
        case .semibold: .semibold
        case .bold: .bold
        }
    }
}

enum TerminalCharacterSpacingUnit: String, CaseIterable {
    case pixels = "px"
    case percent = "%"

    var range: ClosedRange<Int> {
        switch self {
        case .pixels: -3...16
        case .percent: -100...100
        }
    }

    func clamped(_ value: Double) -> Int {
        Int(min(Double(range.upperBound), max(Double(range.lowerBound), value)).rounded())
    }

    func adjustment(_ value: CGFloat, advance: CGFloat) -> CGFloat {
        switch self {
        case .pixels: value
        case .percent: advance * value / 100
        }
    }
}

struct TerminalFontOptions: Equatable {
    static let defaultFace = "Menlo-Regular"
    static let pointSizes = 8...64
    static let lineHeightAdjustments = 0...75
    static let lineHeightStep = 5

    var ligatures = true
    var bold = true
    var italic = true
    var smoothing = false
    var fontName = ""
    var boldFace = ""
    var italicFace = ""
    var boldItalicFace = ""
    var fallbackFonts: [String] = []
    var baseItalic = false
    var weight = TerminalFontWeight.regular

    static func installedFace(style: String, of name: String) -> String? {
        guard !style.isEmpty, let family = NSFont(name: name, size: 12)?.familyName else { return nil }
        for member in NSFontManager.shared.availableMembers(ofFontFamily: family) ?? [] {
            guard member.count >= 2, let face = member[0] as? String, let label = member[1] as? String else { continue }
            if [label, face].contains(where: { $0.caseInsensitiveCompare(style) == .orderedSame }) { return face }
        }
        return nil
    }

    static func reorderedFallbacks(_ fonts: [String], from index: Int, to target: Int) -> [String]? {
        guard index != target, fonts.indices.contains(index), fonts.indices.contains(target) else { return nil }
        var updated = fonts
        let family = updated.remove(at: index)
        updated.insert(family, at: target)
        return updated
    }

    func font(size: CGFloat, style: UInt16 = 0) -> NSFont {
        let name = switch style {
        case 1: boldFace
        case 2: italicFace
        case 3: boldItalicFace
        default: ""
        }
        if !name.isEmpty, name != "Regular", let exact = NSFont(name: name, size: size) { return exact }
        let italic = baseItalic || style & 2 != 0
        if (fontName != Self.defaultFace || weight == .regular || weight == .bold),
           let base = NSFont(name: fontName, size: size) {
            var traits = NSFontManager.shared.traits(of: base)
            if style & 1 != 0 || weight == .bold { traits.insert(.boldFontMask) }
            if italic { traits.insert(.italicFontMask) }
            if traits == NSFontManager.shared.traits(of: base) { return base }
            return NSFontManager.shared.convert(base, toHaveTrait: traits)
        }
        let font = NSFont.monospacedSystemFont(ofSize: size, weight: style & 1 == 0 ? weight.value : .bold)
        return italic ? NSFontManager.shared.convert(font, toHaveTrait: .italicFontMask) : font
    }

    static func cellAdvance(for font: NSFont) -> CGFloat {
        ("M" as NSString).size(withAttributes: [.font: font]).width
    }

    static func faceWeight(of font: NSFont) -> Int {
        switch NSFontManager.shared.weight(of: font) {
        case ...1: 100
        case 2: 200
        case 3...4: 300
        case 6: 500
        case 7...8: 600
        case 9: 700
        case 10...11: 800
        case 12...: 900
        default: 400
        }
    }

    static func cellWidth(advance: CGFloat, spacing: CGFloat, unit: TerminalCharacterSpacingUnit, scale: CGFloat) -> CGFloat {
        max(1, ((advance + unit.adjustment(spacing, advance: advance)) * scale).rounded())
    }

    func lineHeight(size: CGFloat, percent: Double) -> CGFloat {
        let font = font(size: size)
        return ceil((font.ascender - font.descender + font.leading) * max(1, percent / 100))
    }

    func style(for flags: UInt16) -> UInt16 {
        let style = flags & ((bold ? 1 : 0) | (italic ? 2 : 0))
        switch style {
        case 1 where boldFace == "Regular", 2 where italicFace == "Regular", 3 where boldItalicFace == "Regular": return 0
        default: return style
        }
    }
}

final class TerminalGlyphAtlas {
    struct Entry {
        let page: Int
        let origin: SIMD2<UInt32>
        let size: SIMD2<UInt32>
        let color: Bool
    }

    private struct Key: Hashable {
        let text: String
        let style: UInt16
        let columns: Int
    }

    private struct Page {
        let texture: MTLTexture
        var x = 1
        var y = 1
        var rowHeight = 0
    }

    private static let side = 1024
    private let device: MTLDevice
    private let fontSize: CGFloat
    private let cellSize: CGSize
    private let fontOptions: TerminalFontOptions
    private let spacing: CGFloat
    private var pages: [Page] = []
    private var colorPages: [Page] = []
    private var cache: [Key: Entry] = [:]

    init(device: MTLDevice, fontSize: CGFloat, cellSize: CGSize, fontOptions: TerminalFontOptions = .init()) {
        self.device = device
        self.fontSize = fontSize
        self.cellSize = cellSize
        self.fontOptions = fontOptions
        spacing = cellSize.width - ("M" as NSString).size(withAttributes: [.font: fontOptions.font(size: fontSize)]).width
    }

    func texture(page: Int, color: Bool) -> MTLTexture {
        color ? colorPages[page].texture : pages[page].texture
    }

    func beginFrame() {
        if pages.count + colorPages.count > 16 {
            cache.removeAll(keepingCapacity: true)
            pages.removeAll()
            colorPages.removeAll()
        }
    }

    func glyph(_ text: String, flags: UInt16, columns: Int = 1) -> Entry? {
        let style = fontOptions.style(for: flags)
        let key = Key(text: text, style: style, columns: columns)
        if let existing = cache[key] { return existing }
        let font = fontOptions.font(size: fontSize, style: style)
        var attributes: [NSAttributedString.Key: Any] = [
            .font: font, .foregroundColor: NSColor.white, .ligature: fontOptions.ligatures ? 2 : 0
        ]
        if !fontOptions.fallbackFonts.isEmpty {
            let cascade = fontOptions.fallbackFonts.map {
                CTFontDescriptorCreateWithAttributes([kCTFontFamilyNameAttribute: $0] as CFDictionary)
            }
            let descriptor = CTFontDescriptorCreateWithAttributes([kCTFontCascadeListAttribute: cascade] as CFDictionary)
            attributes[.font] = CTFontCreateCopyWithAttributes(font as CTFont, fontSize, nil, descriptor)
        }
        let asciiRun = columns > 1 && text.utf8.count == columns
        let spacedRun = asciiRun && spacing > 0.5
        if spacedRun { attributes[NSAttributedString.Key(kCTKernAttributeName as String)] = spacing }
        let line = CTLineCreateWithAttributedString(NSAttributedString(string: text, attributes: attributes))
        let textWidth = CTLineGetTypographicBounds(line, nil, nil, nil)
        let color = (CTLineGetGlyphRuns(line) as NSArray).contains { run in
            let attributes = CTRunGetAttributes(run as! CTRun) as NSDictionary
            guard let font = attributes[kCTFontAttributeName] as? NSFont else { return false }
            return CTFontGetSymbolicTraits(font).rawValue & (1 << 13) != 0
        }
        let width = max(1, Int(ceil(cellSize.width * CGFloat(columns))))
        let height = max(1, Int(ceil(cellSize.height)))
        let bytesPerRow = width * (color ? 4 : 1)
        let bitmapInfo = color ? CGImageAlphaInfo.premultipliedLast.rawValue | CGBitmapInfo.byteOrder32Big.rawValue
                               : CGImageAlphaInfo.none.rawValue
        guard width + 2 <= Self.side, height + 2 <= Self.side,
              let space = color ? CGColorSpace(name: CGColorSpace.sRGB) : CGColorSpaceCreateDeviceGray(),
              let context = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8,
                                      bytesPerRow: bytesPerRow, space: space, bitmapInfo: bitmapInfo),
              let bytes = context.data else { return nil }
        context.clear(CGRect(x: 0, y: 0, width: width, height: height))
        context.setFillColor(gray: 1, alpha: 1)
        context.setShouldSmoothFonts(fontOptions.smoothing)
        if textWidth > 0, textWidth > CGFloat(width) || asciiRun && !spacedRun {
            context.scaleBy(x: CGFloat(width) / textWidth, y: 1)
        }
        context.textPosition = CGPoint(x: 0, y: max(0, -font.descender))
        CTLineDraw(line, context)
        let region = color ? Self.allocate(width: width, height: height, color: true, device: device, pages: &colorPages)
                           : Self.allocate(width: width, height: height, color: false, device: device, pages: &pages)
        guard let region else { return nil }
        texture(page: region.page, color: color).replace(
            region: MTLRegionMake2D(Int(region.origin.x), Int(region.origin.y), width, height),
            mipmapLevel: 0, withBytes: bytes, bytesPerRow: bytesPerRow)
        cache[key] = region
        return region
    }

    private static func allocate(width: Int, height: Int, color: Bool, device: MTLDevice, pages: inout [Page]) -> Entry? {
        if let last = pages.indices.last {
            if pages[last].x + width >= Self.side {
                pages[last].x = 1
                pages[last].y += pages[last].rowHeight + 1
                pages[last].rowHeight = 0
            }
        }
        if pages.last.map({ $0.y + height >= Self.side }) ?? true {
            let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: color ? .rgba8Unorm : .r8Unorm, width: Self.side,
                                                                        height: Self.side, mipmapped: false)
            descriptor.usage = .shaderRead
            descriptor.storageMode = .shared
            guard let texture = device.makeTexture(descriptor: descriptor) else { return nil }
            pages.append(Page(texture: texture))
        }
        let page = pages.count - 1
        let origin = SIMD2(UInt32(pages[page].x), UInt32(pages[page].y))
        pages[page].x += width + 1
        pages[page].rowHeight = max(pages[page].rowHeight, height)
        return Entry(page: page, origin: origin, size: SIMD2(UInt32(width), UInt32(height)), color: color)
    }
}
