import AppKit
import CoreText
import Metal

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
    private var pages: [Page] = []
    private var colorPages: [Page] = []
    private var cache: [Key: Entry] = [:]

    init(device: MTLDevice, fontSize: CGFloat, cellSize: CGSize) {
        self.device = device
        self.fontSize = fontSize
        self.cellSize = cellSize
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
        let key = Key(text: text, style: flags & 3, columns: columns)
        if let existing = cache[key] { return existing }
        let defaultFont = NSFont.monospacedSystemFont(ofSize: fontSize, weight: flags & 1 == 0 ? .regular : .bold)
        let font = flags & 2 == 0 ? defaultFont : NSFontManager.shared.convert(defaultFont, toHaveTrait: .italicFontMask)
        let line = CTLineCreateWithAttributedString(NSAttributedString(string: text, attributes: [
            .font: font, .foregroundColor: NSColor.white, .ligature: 2
        ]))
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
        context.setShouldSmoothFonts(false)
        if textWidth > 0, textWidth > CGFloat(width) || text.utf8.count == columns && columns > 1 {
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
