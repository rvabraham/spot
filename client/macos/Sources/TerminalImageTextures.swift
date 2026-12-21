import ImageIO
import Metal

enum TerminalImageDecoder {
    static let install: Void = {
        let decode: GhosttySysDecodePngFn = { _, allocator, input, length, output in
            guard let input, let output, length > 0, length <= 64 << 20,
                  let source = CGImageSourceCreateWithData(Data(bytes: input, count: length) as CFData, nil),
                  CGImageSourceGetType(source) as String? == "public.png",
                  let metadata = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
                  let width = metadata[kCGImagePropertyPixelWidth] as? Int,
                  let height = metadata[kCGImagePropertyPixelHeight] as? Int,
                  (1...16384).contains(width), (1...16384).contains(height),
                  width * height <= 16 << 20,
                  let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return false }
            let byteCount = width * height * 4
            guard let pixels = ghostty_alloc(allocator, byteCount) else { return false }
            guard let space = CGColorSpace(name: CGColorSpace.sRGB),
                  let context = CGContext(data: pixels, width: width, height: height, bitsPerComponent: 8,
                                          bytesPerRow: width * 4, space: space,
                                          bitmapInfo: CGBitmapInfo.byteOrder32Big.rawValue |
                                            CGImageAlphaInfo.premultipliedLast.rawValue) else {
                ghostty_free(allocator, pixels, byteCount)
                return false
            }
            context.setBlendMode(.copy)
            context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
            for index in stride(from: 0, to: byteCount, by: 4) {
                let alpha = Int(pixels[index + 3])
                if alpha == 0 || alpha == 255 { continue }
                for channel in 0..<3 {
                    pixels[index + channel] = UInt8(clamping: (Int(pixels[index + channel]) * 255 + alpha / 2) / alpha)
                }
            }
            output.pointee.width = UInt32(width)
            output.pointee.height = UInt32(height)
            output.pointee.data = pixels
            output.pointee.data_len = byteCount
            return true
        }
        ghostty_sys_set(GHOSTTY_SYS_OPT_DECODE_PNG, unsafeBitCast(decode, to: UnsafeRawPointer.self))
    }()
}

final class TerminalImageTextures {
    private var cache: [UInt32: (generation: UInt64, texture: MTLTexture)] = [:]
    private weak var previousSurface: TerminalSurface?

    func beginFrame(surface: TerminalSurface?) {
        if previousSurface !== surface { cache.removeAll() }
        previousSurface = surface
    }

    func retainVisible(_ ids: Set<UInt32>) {
        cache = cache.filter { ids.contains($0.key) }
    }

    func texture(for placement: TerminalSurface.ImagePlacement, device: MTLDevice) -> MTLTexture? {
        if let cached = cache[placement.id], cached.generation == placement.generation { return cached.texture }
        let image = placement.image
        var width: UInt32 = 0, height: UInt32 = 0
        var format = GHOSTTY_KITTY_IMAGE_FORMAT_RGBA
        var bytes = GhosttyString()
        guard ghostty_kitty_graphics_image_get(image, GHOSTTY_KITTY_GRAPHICS_IMAGE_DATA_WIDTH, &width) == GHOSTTY_SUCCESS,
              ghostty_kitty_graphics_image_get(image, GHOSTTY_KITTY_GRAPHICS_IMAGE_DATA_HEIGHT, &height) == GHOSTTY_SUCCESS,
              ghostty_kitty_graphics_image_get(image, GHOSTTY_KITTY_GRAPHICS_IMAGE_DATA_FORMAT, &format) == GHOSTTY_SUCCESS,
              ghostty_kitty_graphics_image_get(image, GHOSTTY_KITTY_GRAPHICS_IMAGE_DATA_PIXELS, &bytes) == GHOSTTY_SUCCESS,
              let input = bytes.ptr, width > 0, height > 0, width <= 16384, height <= 16384 else { return nil }
        let channels: Int
        switch format {
        case GHOSTTY_KITTY_IMAGE_FORMAT_RGBA: channels = 4
        case GHOSTTY_KITTY_IMAGE_FORMAT_RGB: channels = 3
        case GHOSTTY_KITTY_IMAGE_FORMAT_GRAY_ALPHA: channels = 2
        case GHOSTTY_KITTY_IMAGE_FORMAT_GRAY: channels = 1
        default: return nil
        }
        let pixelCount = Int(width) * Int(height)
        guard pixelCount * channels == bytes.len else { return nil }
        let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .rgba8Unorm, width: Int(width),
                                                                    height: Int(height), mipmapped: false)
        descriptor.storageMode = .shared
        descriptor.usage = .shaderRead
        guard let texture = device.makeTexture(descriptor: descriptor) else { return nil }
        let region = MTLRegionMake2D(0, 0, Int(width), Int(height))
        if channels == 4 {
            texture.replace(region: region, mipmapLevel: 0, withBytes: input, bytesPerRow: Int(width) * 4)
        } else {
            var rgba = [UInt8](repeating: 255, count: pixelCount * 4)
            for index in 0..<pixelCount {
                let src = index * channels, dst = index * 4
                rgba[dst] = input[src]
                rgba[dst + 1] = channels == 3 ? input[src + 1] : input[src]
                rgba[dst + 2] = channels == 3 ? input[src + 2] : input[src]
                if channels == 2 { rgba[dst + 3] = input[src + 1] }
            }
            texture.replace(region: region, mipmapLevel: 0, withBytes: &rgba, bytesPerRow: Int(width) * 4)
        }
        cache[placement.id] = (placement.generation, texture)
        return texture
    }
}
