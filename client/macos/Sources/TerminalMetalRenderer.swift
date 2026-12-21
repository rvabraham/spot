import AppKit
import Metal
import QuartzCore

final class TerminalMetalRenderer {
    private struct CellBackground {
        let bounds: SIMD4<Float>
        let color: SIMD4<Float>
        var radius: Float = 0
    }

    private struct TextInstance {
        let atlasOrigin: SIMD2<UInt32>
        let size: SIMD2<UInt32>
        let bearings: SIMD2<Int32>
        let grid: SIMD2<UInt16>
        let color: SIMD4<UInt8>
        let mode: UInt32
        let background: SIMD4<UInt8> = .zero
    }

    struct TextUniforms {
        struct SelectionPulseStyle {
            var slant: Float = 0
            var coreWidth: Float = 0
            var bloomWidth: Float = 0
            var rimLobeWidth: Float = 0
            var spanScale: Float = 0
            var coreStrength: Float = 0
            var bloomStrength: Float = 0
            var rimStrength: Float = 0
            var rimGlowWidth: Float = 0
            var rimHairline: Float = 0
            var rimTopBias: Float = 0
            var largeSelectionDimming: Float = 0
            var lightFillBoost: Float = 0
            var flankDeepening: Float = 0
            var textStrength: Float = 0
            var lightFillTintAmount: Float = 0
            var lightFillTintRed: Float = 0
            var lightFillTintGreen: Float = 0
            var lightFillTintBlue: Float = 0
            var reserved: Float = 0
        }

        let screen, cell: SIMD2<Float>
        var gridSize: SIMD2<UInt16> = .zero
        var cursorPosition: SIMD2<UInt16> = .zero
        var cursorTextColor: SIMD4<UInt8> = .zero
        var flags: UInt32 = 0
        var strokeThickness: Float = 0
        var selectionCornerRadius: Float = 0
        let origin: SIMD2<Float>
        var selectionPulseBounds: SIMD4<Float> = .zero
        var selectionPulseScale: Float = 0
        var selectionPulseSheen: Float = 0
        var selectionPulseStyle = SelectionPulseStyle()
        var contentClip: SIMD2<Float> = .zero
        var extensionBottomLimit: Float = 0
        var cursorGlideOffset: SIMD2<Float> = .zero
    }

    private let device: MTLDevice
    private let queue: MTLCommandQueue
    private let backgroundPipeline: MTLRenderPipelineState
    private let textPipeline: MTLRenderPipelineState
    private let imagePipeline: MTLRenderPipelineState
    private let imageTextures = TerminalImageTextures()
    private let compositor: TerminalFrameCompositor
    private var liveScene: MTLTexture?
    private var previousScene: (texture: MTLTexture, started: CFTimeInterval)?
    private var comet = CursorComet()
    private var cursorGlide = CursorGlide()
    private var atlas: (fontSize: CGFloat, cellSize: CGSize, options: TerminalFontOptions, value: TerminalGlyphAtlas)?

    init(device: MTLDevice, pixelFormat: MTLPixelFormat = .rgba8Unorm) throws {
        self.device = device
        guard let queue = device.makeCommandQueue() else {
            throw SpotError.message("Could not create the terminal Metal command queue")
        }
        self.queue = queue
        let library = try device.makeLibrary(source: Self.shaders, options: nil)
        let descriptor = MTLRenderPipelineDescriptor()
        descriptor.vertexFunction = library.makeFunction(name: "cell_background_vertex")
        descriptor.fragmentFunction = library.makeFunction(name: "cell_background_fragment")
        descriptor.colorAttachments[0].pixelFormat = pixelFormat
        backgroundPipeline = try device.makeRenderPipelineState(descriptor: descriptor)
        descriptor.vertexFunction = library.makeFunction(name: "text_vertex")
        descriptor.fragmentFunction = library.makeFunction(name: "text_fragment")
        let color = descriptor.colorAttachments[0]!
        color.isBlendingEnabled = true
        color.sourceRGBBlendFactor = .sourceAlpha
        color.destinationRGBBlendFactor = .oneMinusSourceAlpha
        color.sourceAlphaBlendFactor = .one
        color.destinationAlphaBlendFactor = .oneMinusSourceAlpha
        textPipeline = try device.makeRenderPipelineState(descriptor: descriptor)
        descriptor.vertexFunction = library.makeFunction(name: "image_vertex")
        descriptor.fragmentFunction = library.makeFunction(name: "image_fragment")
        imagePipeline = try device.makeRenderPipelineState(descriptor: descriptor)
        compositor = try TerminalFrameCompositor(device: device, pixelFormat: pixelFormat)
    }

    func renderOffscreen(surface: TerminalSurface, width: Int, height: Int, cellSize: CGSize, fontSize: CGFloat,
                         origin: CGPoint = .zero, foreground: NSColor, background: NSColor,
                         focused: Bool = true, blinkVisible: Bool = true,
                         cursorComet: [CursorComet.Segment] = [], fontOptions: TerminalFontOptions = .init(),
                         colorOptions: TerminalColorOptions = .init()) throws -> MTLTexture {
        let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .rgba8Unorm,
                                                                    width: width, height: height, mipmapped: false)
        descriptor.storageMode = .shared
        descriptor.usage = .renderTarget
        guard let target = device.makeTexture(descriptor: descriptor) else {
            throw SpotError.message("Could not allocate an offscreen terminal frame")
        }
        let command = try encode(surface: surface, target: target, cellSize: cellSize, fontSize: fontSize,
                                 origin: origin, foreground: foreground, background: background,
                                 focused: focused, blinkVisible: blinkVisible, cursorComet: cursorComet, fontOptions: fontOptions,
                                 colorOptions: colorOptions)
        command.commit()
        command.waitUntilCompleted()
        if let error = command.error { throw error }
        return target
    }

    func present(surface: TerminalSurface?, drawable: CAMetalDrawable, cellSize: CGSize, fontSize: CGFloat,
                 origin: CGPoint, foreground: NSColor, background: NSColor,
                 transparentBackground: Bool = false,
                 extendCellBackgroundsIntoPadding: Bool = false,
                 smoothResizing: Bool = true, cursorThickness: Double = 1,
                 cursorRadius: Float = 0, smoothCursorMovement: Bool = false,
                 selectionRadius: Float = 0, copyPulse: Float = 0,
                 focused: Bool, blinkVisible: Bool, cometEnabled: Bool, fontOptions: TerminalFontOptions = .init(),
                 colorOptions: TerminalColorOptions = .init(),
                 observeDrawable: ((CAMetalDrawable, MTLCommandBuffer) -> Void)? = nil) throws -> Bool {
        let target = drawable.texture
        let now = CACurrentMediaTime()
        if !smoothResizing { previousScene = nil }
        if liveScene?.width != target.width || liveScene?.height != target.height {
            let description = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: target.pixelFormat,
                                                                         width: target.width, height: target.height,
                                                                         mipmapped: false)
            description.usage = [.renderTarget, .shaderRead]
            description.storageMode = .private
            guard let next = device.makeTexture(descriptor: description) else {
                throw SpotError.message("Could not allocate the live terminal scene")
            }
            if smoothResizing, let liveScene { previousScene = (liveScene, now) }
            liveScene = next
            comet = CursorComet()
            cursorGlide = CursorGlide()
        }
        guard let scene = liveScene else { throw SpotError.message("Missing live terminal scene") }
        let position = cometEnabled && focused ? surface?.cursor.map {
            CGPoint(x: CGFloat($0.viewport_x), y: CGFloat($0.viewport_y))
        } : nil
        let segments = comet.update(position, at: now)
        let clear = transparentBackground ? SIMD4<Float>.zero : Self.components(background)
        let command = try encode(surface: surface, target: scene, cellSize: cellSize, fontSize: fontSize,
                                 origin: origin, foreground: foreground, background: background,
                                 focused: focused, blinkVisible: blinkVisible, cursorComet: segments, fontOptions: fontOptions,
                                 clearColor: clear, extendCellBackgroundsIntoPadding: extendCellBackgroundsIntoPadding,
                                 cursorThickness: cursorThickness, selectionRadius: selectionRadius,
                                 copyPulse: copyPulse, cursorRadius: cursorRadius,
                                 cursorGlideTime: smoothCursorMovement ? now : nil, colorOptions: colorOptions)
        let previousWeight: Float
        if let previousScene {
            previousWeight = Float(max(0, 1 - (now - previousScene.started) / 0.12))
            if previousWeight == 0 { self.previousScene = nil }
        } else {
            previousWeight = 0
        }
        if let previousScene, previousWeight > 0 {
            try compositor.resize(scene: scene, previous: previousScene.texture, target: target,
                                  command: command, offset: .zero, previousWeight: previousWeight)
        } else {
            try compositor.rows([.init(sourceY: 0, destinationY: 0, height: Float(scene.height), opacity: 1)],
                                scene: scene, target: target, command: command, clearColor: clear)
        }
        observeDrawable?(drawable, command)
        command.present(drawable)
        if TerminalRenderDiagnostics.enabled {
            command.addCompletedHandler { buffer in
                if let error = buffer.error { TerminalRenderDiagnostics.log("presentation failed: \(error)") }
                else { TerminalRenderDiagnostics.log("presentation completed: \(buffer.status.rawValue)") }
            }
        }
        command.commit()
        return previousWeight > 0 || !segments.isEmpty || cursorGlide.isMoving
    }

    private func encode(surface: TerminalSurface?, target: MTLTexture, cellSize: CGSize, fontSize: CGFloat,
                        origin: CGPoint, foreground: NSColor, background: NSColor,
                        focused: Bool, blinkVisible: Bool, cursorComet: [CursorComet.Segment],
                        fontOptions: TerminalFontOptions = .init(),
                        clearColor: SIMD4<Float>? = nil, extendCellBackgroundsIntoPadding: Bool = false,
                        cursorThickness: Double = 1,
                        selectionRadius: Float = 0, copyPulse: Float = 0,
                        cursorRadius: Float = 0, cursorGlideTime: CFTimeInterval? = nil,
                        colorOptions: TerminalColorOptions) throws -> MTLCommandBuffer {
        guard let command = queue.makeCommandBuffer() else {
            throw SpotError.message("Could not allocate a terminal Metal command buffer")
        }
        if atlas?.fontSize != fontSize || atlas?.cellSize != cellSize || atlas?.options != fontOptions {
            atlas = (fontSize, cellSize, fontOptions,
                     TerminalGlyphAtlas(device: device, fontSize: fontSize, cellSize: cellSize, fontOptions: fontOptions))
        }
        guard let glyphAtlas = atlas?.value else { throw SpotError.message("Missing terminal glyph atlas") }
        glyphAtlas.beginFrame()
        let clear = Self.components(background)
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = target
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        let targetClear = clearColor ?? clear
        pass.colorAttachments[0].clearColor = MTLClearColor(red: Double(targetClear.x), green: Double(targetClear.y),
                                                             blue: Double(targetClear.z), alpha: Double(targetClear.w))
        var cells: [CellBackground] = []
        var text: [Int: [TextInstance]] = [:]
        func bounds(_ column: Int, _ row: Int) -> SIMD4<Float> {
            SIMD4(Float(origin.x + CGFloat(column) * cellSize.width),
                  Float(origin.y + CGFloat(row) * cellSize.height), Float(cellSize.width), Float(cellSize.height))
        }
        struct ColorPair: Hashable {
            let text: SIMD4<Float>
            let background: SIMD4<Float>
            let usePalette: Bool
            let ansiIndex: Int?
        }
        var resolved: [ColorPair: SIMD4<Float>] = [:]
        let textOpacity = min(1, max(0, colorOptions.textOpacity))
        let grid = extendCellBackgroundsIntoPadding ? surface?.gridSize : nil
        var glyphCells: [(column: Int, row: Int, string: String, tint: SIMD4<Float>, flags: UInt16, columns: Int)] = []
        var selectionSpan: (index: Int, row: Int, column: Int)?
        surface?.forEachRenderCell(defaultForeground: foreground, defaultBackground: background,
                                   boldBrightColors: colorOptions.boldBrightColors) {
            column, row, string, fg, bg, flags, columns, selected, ansiIndex in
            let rect = bounds(column, row)
            guard rect.x < Float(target.width), rect.y < Float(target.height) else { return }
            let inverse = !selected && flags & 16 != 0
            let fill = (inverse ? (fg ?? foreground) : bg).map {
                let color = Self.components($0)
                return selected ? color + (SIMD4(1, 1, 1, color.w) - color) * (0.28 * copyPulse) : color
            }
            if let fill {
                var fillBounds = rect
                if let grid, !selected {
                    if column == 0 { fillBounds.x = 0; fillBounds.z += rect.x }
                    if row == 0 { fillBounds.y = 0; fillBounds.w += rect.y }
                    if column == grid.columns - 1 { fillBounds.z = Float(target.width) - fillBounds.x }
                    if row == grid.rows - 1 { fillBounds.w = Float(target.height) - fillBounds.y }
                }
                if selected, let span = selectionSpan, span.row == row, span.column + 1 == column,
                   cells[span.index].color == fill {
                    let previous = cells[span.index]
                    var merged = previous.bounds
                    merged.z = rect.x + rect.z - merged.x
                    cells[span.index] = CellBackground(bounds: merged, color: fill, radius: selectionRadius)
                    selectionSpan = (span.index, row, column)
                } else {
                    if selected { selectionSpan = (cells.count, row, column) }
                    cells.append(CellBackground(bounds: fillBounds, color: fill, radius: selected ? selectionRadius : 0))
                }
            }
            guard !string.isEmpty, flags & 32 == 0 else { return }
            let source = inverse ? bg : fg
            var color = Self.components(source ?? (inverse ? background : foreground))
            let usePalette = !colorOptions.textPalette.isEmpty && !selected && source != nil
            if colorOptions.minimumContrast || usePalette {
                let pair = ColorPair(text: color, background: fill ?? clear, usePalette: usePalette,
                                     ansiIndex: usePalette ? ansiIndex : nil)
                if let result = resolved[pair] {
                    color = result
                } else {
                    color = colorOptions.resolvedText(color, background: pair.background, usePalette: usePalette,
                                                      ansiIndex: pair.ansiIndex)
                    resolved[pair] = color
                }
            }
            color.w *= textOpacity
            glyphCells.append((column, row, string, color, flags, columns))
            if flags & 0x700 != 0 {
                cells.append(CellBackground(bounds: SIMD4(rect.x, rect.y + rect.w - 2, rect.z, 1), color: color))
            }
            if flags & 64 != 0 {
                cells.append(CellBackground(bounds: SIMD4(rect.x, rect.y + floor(rect.w / 2), rect.z, 1), color: color))
            }
        }
        let actualCursor = surface?.cursor
        let cursor = actualCursor.flatMap { cursor in
            focused && cursor.blinking && !blinkVisible ? nil : cursor
        }
        let cursorPosition = actualCursor.map { CGPoint(x: Int($0.viewport_x), y: Int($0.viewport_y)) }
        let glidePosition = cursorGlide.update(focused ? cursorPosition : nil, at: cursorGlideTime)
        if TerminalRenderDiagnostics.enabled {
            let rows = Dictionary(grouping: glyphCells, by: \.row)
            let probe = rows.first { $0.value.map(\.string).joined().contains(TerminalRenderDiagnostics.probe) }
            TerminalRenderDiagnostics.log("size=\(target.width)x\(target.height) rows=\(rows.count) glyphs=\(glyphCells.count) probe=\(probe.map { "\($0.key):\(TerminalRenderDiagnostics.probe)" } ?? "absent")")
        }
        let cursorStyle = focused ? cursor?.visual_style : GHOSTTY_CURSOR_STYLE_BLOCK_HOLLOW
        if let cursor {
            var rect = bounds(Int(cursor.viewport_x), Int(cursor.viewport_y))
            if let glidePosition {
                rect.x = Float(origin.x + glidePosition.x * cellSize.width)
                rect.y = Float(origin.y + glidePosition.y * cellSize.height)
            }
            let color = Self.components(surface?.cursorColor ?? .systemBlue)
            let blue = Self.components(.systemBlue)
            for segment in cursorComet {
                let width = Float(cellSize.width)
                let height = Float(cellSize.height) * segment.strength
                let x = Float(origin.x + segment.position.x * cellSize.width)
                let y = Float(origin.y + segment.position.y * cellSize.height) + (Float(cellSize.height) - height) / 2
                let tint = clear + (blue - clear) * segment.strength
                cells.append(CellBackground(bounds: SIMD4(x, y, width, height), color: tint))
            }
            func append(_ rect: SIMD4<Float>) { cells.append(CellBackground(bounds: rect, color: color, radius: cursorRadius)) }
            let thickness = min(4, max(0.5, Float(cursorThickness))) * 2
            switch cursorStyle {
            case GHOSTTY_CURSOR_STYLE_BLOCK: append(rect)
            case GHOSTTY_CURSOR_STYLE_UNDERLINE:
                let height = min(rect.w, thickness)
                append(SIMD4(rect.x, rect.y + rect.w - height, rect.z, height))
            case GHOSTTY_CURSOR_STYLE_BLOCK_HOLLOW:
                append(SIMD4(rect.x, rect.y, rect.z, 1))
                append(SIMD4(rect.x, rect.y + rect.w - 1, rect.z, 1))
                append(SIMD4(rect.x, rect.y, 1, rect.w))
                append(SIMD4(rect.x + rect.z - 1, rect.y, 1, rect.w))
            default: append(SIMD4(rect.x, rect.y, min(rect.z, thickness), rect.w))
            }
        }
        var glyphIndex = 0
        while glyphIndex < glyphCells.count {
            var glyph = glyphCells[glyphIndex]
            glyphIndex += 1
            if glyph.columns == 1, glyph.string.utf8.count == 1 {
                let maxColumns = max(1, min(12, Int(1022 / cellSize.width)))
                while glyphIndex < glyphCells.count, glyph.columns < maxColumns {
                    let next = glyphCells[glyphIndex]
                    guard next.row == glyph.row, next.column == glyph.column + glyph.columns,
                          next.flags == glyph.flags, next.tint == glyph.tint,
                          next.columns == 1, next.string.utf8.count == 1 else { break }
                    glyph.string += next.string
                    glyph.columns += 1
                    glyphIndex += 1
                }
            }
            guard let entry = glyphAtlas.glyph(glyph.string, flags: glyph.flags, columns: glyph.columns) else { continue }
            var color = glyph.tint
            if glyph.flags & 4 != 0 { color.w *= 0.6 }
            let bytes = SIMD4<UInt8>(clamping: SIMD4<Int32>((color * 255).rounded(.toNearestOrAwayFromZero)))
            let batch = entry.page * 2 + (entry.color ? 1 : 0)
            text[batch, default: []].append(TextInstance(atlasOrigin: entry.origin, size: entry.size,
                                                               bearings: SIMD2(0, Int32(cellSize.height)),
                                                               grid: SIMD2(UInt16(glyph.column), UInt16(glyph.row)),
                                                               color: bytes, mode: entry.color ? 1 : 0))
        }
        guard let encoder = command.makeRenderCommandEncoder(descriptor: pass) else {
            throw SpotError.message("Could not encode terminal backgrounds")
        }
        imageTextures.beginFrame(surface: surface)
        var placements: [TerminalSurface.ImagePlacement] = []
        surface?.forEachImage { placements.append($0) }
        imageTextures.retainVisible(Set(placements.map(\.id)))
        func drawImages(layer: GhosttyImageLayer) {
            let images = placements.filter { $0.layer == layer }
            guard !images.isEmpty else { return }
            encoder.setRenderPipelineState(imagePipeline)
            var screen = SIMD2(Float(target.width), Float(target.height))
            encoder.setVertexBytes(&screen, length: MemoryLayout.size(ofValue: screen), index: 2)
            for image in images {
                guard image.size.width > 0, image.size.height > 0,
                      let texture = imageTextures.texture(for: image, device: device) else { continue }
                var destination = SIMD4(Float(origin.x + image.cell.x * cellSize.width + image.offset.x),
                                        Float(origin.y + image.cell.y * cellSize.height + image.offset.y),
                                        Float(image.size.width), Float(image.size.height))
                var source = SIMD4(Float(image.source.minX) / Float(texture.width),
                                   Float(image.source.minY) / Float(texture.height),
                                   Float(image.source.width) / Float(texture.width),
                                   Float(image.source.height) / Float(texture.height))
                encoder.setVertexBytes(&destination, length: MemoryLayout.size(ofValue: destination), index: 0)
                encoder.setVertexBytes(&source, length: MemoryLayout.size(ofValue: source), index: 1)
                encoder.setFragmentTexture(texture, index: 0)
                encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4)
            }
        }
        drawImages(layer: GHOSTTY_IMAGE_LAYER_BELOW_BACKGROUND)
        if !cells.isEmpty {
            guard let instanceBuffer = cells.withUnsafeBytes({ bytes in
                bytes.baseAddress.flatMap { device.makeBuffer(bytes: $0, length: bytes.count) }
            }) else {
                encoder.endEncoding()
                throw SpotError.message("Could not allocate terminal background instances")
            }
            var targetSize = SIMD2(Float(target.width), Float(target.height))
            encoder.setRenderPipelineState(backgroundPipeline)
            encoder.setVertexBuffer(instanceBuffer, offset: 0, index: 0)
            encoder.setVertexBytes(&targetSize, length: MemoryLayout.size(ofValue: targetSize), index: 1)
            encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4, instanceCount: cells.count)
        }
        drawImages(layer: GHOSTTY_IMAGE_LAYER_BELOW_TEXT)
        TerminalRenderDiagnostics.log("atlas instances=\(text.values.reduce(0) { $0 + $1.count }), foreground=\(Self.components(foreground))")
        if !text.isEmpty {
            var uniforms = TextUniforms(screen: SIMD2(Float(target.width), Float(target.height)),
                                        cell: SIMD2(Float(cellSize.width), Float(cellSize.height)),
                                        origin: SIMD2(Float(origin.x), Float(origin.y)))
            if let cursor, cursorStyle == GHOSTTY_CURSOR_STYLE_BLOCK {
                uniforms.cursorPosition = SIMD2(cursor.viewport_x, cursor.viewport_y)
                var cursorText = Self.components(background)
                cursorText.w *= textOpacity
                uniforms.cursorTextColor = SIMD4<UInt8>(clamping: SIMD4<Int32>((cursorText * 255).rounded(.toNearestOrAwayFromZero)))
                uniforms.flags = 1
            }
            encoder.setRenderPipelineState(textPipeline)
            encoder.setVertexBytes(&uniforms, length: MemoryLayout<TextUniforms>.stride, index: 1)
            encoder.setFragmentBytes(&uniforms, length: MemoryLayout<TextUniforms>.stride, index: 1)
            for (batch, instances) in text.sorted(by: { $0.key < $1.key }) {
                guard let buffer = instances.withUnsafeBytes({ bytes in
                    bytes.baseAddress.flatMap { device.makeBuffer(bytes: $0, length: bytes.count) }
                }) else {
                    encoder.endEncoding()
                    throw SpotError.message("Could not allocate terminal text instances")
                }
                encoder.setVertexBuffer(buffer, offset: 0, index: 0)
                let color = batch % 2 != 0
                let texture = glyphAtlas.texture(page: batch / 2, color: color)
                encoder.setFragmentTexture(texture, index: 0)
                encoder.setFragmentTexture(texture, index: 1)
                encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4, instanceCount: instances.count)
            }
        }
        drawImages(layer: GHOSTTY_IMAGE_LAYER_ABOVE_TEXT)
        encoder.endEncoding()
        return command
    }

    private static func components(_ color: NSColor) -> SIMD4<Float> {
        guard let rgb = color.usingColorSpace(.sRGB) else { return SIMD4(0, 0, 0, 1) }
        return SIMD4(Float(rgb.redComponent), Float(rgb.greenComponent), Float(rgb.blueComponent), Float(rgb.alphaComponent))
    }

    private static let shaders = """
        #include <metal_stdlib>
        using namespace metal;

        struct CellBackground {
            float4 bounds;
            float4 color;
            float radius;
        };

        struct BackgroundVertex {
            float4 position [[position]];
            float4 color [[flat]];
            float2 offset;
            float2 size [[flat]];
            float radius [[flat]];
        };

        vertex BackgroundVertex cell_background_vertex(
            uint corner [[vertex_id]], uint instance [[instance_id]],
            const device CellBackground *cells [[buffer(0)]],
            constant float2 &targetSize [[buffer(1)]]) {
            CellBackground cell = cells[instance];
            float2 offset = float2(corner & 1, corner >> 1) * cell.bounds.zw;
            float2 point = (cell.bounds.xy + offset) / targetSize;
            return { float4(point * float2(2, -2) + float2(-1, 1), 0, 1), cell.color,
                     offset, cell.bounds.zw, cell.radius };
        }

        fragment float4 cell_background_fragment(BackgroundVertex in [[stage_in]]) {
            if (in.radius > 0) {
                float2 halfSize = in.size * 0.5;
                float radius = min(in.radius, min(halfSize.x, halfSize.y));
                float2 corner = max(abs(in.offset - halfSize) - (halfSize - radius), 0.0);
                if (length(corner) > radius) discard_fragment();
            }
            return in.color;
        }

        struct ImageVertex {
            float4 position [[position]];
            float2 uv;
        };

        vertex ImageVertex image_vertex(uint corner [[vertex_id]], constant float4 &dst [[buffer(0)]],
                                        constant float4 &src [[buffer(1)]], constant float2 &screen [[buffer(2)]]) {
            float2 point = float2(corner & 1, corner >> 1);
            float2 pixel = (dst.xy + point * dst.zw) / screen;
            return {float4(pixel * float2(2, -2) + float2(-1, 1), 0, 1), src.xy + point * src.zw};
        }

        fragment float4 image_fragment(ImageVertex in [[stage_in]], texture2d<float> texture [[texture(0)]]) {
            constexpr sampler filter(coord::normalized, address::clamp_to_edge, filter::linear);
            return texture.sample(filter, in.uv);
        }

        struct TextInstance {
            uint2 atlasOrigin;
            uint2 size;
            int2 bearings;
            ushort2 grid;
            uchar4 color;
            uint mode;
            uchar4 background;
        };

        struct TextUniforms {
            float2 screen, cell;
            ushort2 gridSize, cursorPosition;
            uchar4 cursorTextColor;
            uint flags;
            float strokeThickness, selectionCornerRadius;
            float2 origin;
            float4 selectionPulseBounds;
            float selectionPulseScale, selectionPulseSheen;
            float selectionPulseStyle[20];
            float2 contentClip;
            float extensionBottomLimit;
            float2 cursorGlideOffset;
        };
        struct TextVertex {
            float4 position [[position]];
            float2 atlas;
            float4 color [[flat]];
            uint mode [[flat]];
        };

        vertex TextVertex text_vertex(uint corner [[vertex_id]], uint instance [[instance_id]],
                                      const device TextInstance *text [[buffer(0)]],
                                      constant TextUniforms &u [[buffer(1)]]) {
            const TextInstance glyph = text[instance];
            float2 extent = float2(corner & 1, corner >> 1) * float2(glyph.size);
            float2 pixel = u.origin + float2(glyph.grid) * u.cell
                         + float2(glyph.bearings.x, u.cell.y - glyph.bearings.y) + extent;
            float2 clip = pixel / u.screen * float2(2, -2) + float2(-1, 1);
            return { float4(clip, 0, 1), float2(glyph.atlasOrigin) + extent, float4(glyph.color) / 255.0, glyph.mode };
        }

        fragment float4 text_fragment(TextVertex in [[stage_in]], texture2d<float, access::read> atlas [[texture(0)]],
                                      texture2d<float, access::read> colorAtlas [[texture(1)]],
                                      constant TextUniforms &u [[buffer(1)]]) {
            if (in.mode == 1) {
                float4 sample = colorAtlas.read(uint2(in.atlas));
                return float4(sample.a > 0 ? sample.rgb / sample.a : float3(0), in.color.a * sample.a);
            }
            float2 offset = in.position.xy - (u.origin + float2(u.cursorPosition) * u.cell);
            bool cursor = (u.flags & 1) && all(offset >= 0.0) && all(offset < u.cell);
            float4 color = cursor ? float4(u.cursorTextColor) / 255.0 : in.color;
            return float4(color.rgb, color.a * atlas.read(uint2(in.atlas)).r);
        }
        """
}

struct CursorGlide {
    private var source: CGPoint?
    private var target: CGPoint?
    private var started: TimeInterval = 0
    var isMoving: Bool { source != nil }

    mutating func update(_ destination: CGPoint?, at time: TimeInterval?) -> CGPoint? {
        guard let destination, let time else {
            source = nil
            target = nil
            return destination
        }
        let current = position(at: time)
        if destination != target {
            source = current
            target = destination
            started = time
        }
        return position(at: time)
    }

    private mutating func position(at time: TimeInterval) -> CGPoint? {
        guard let source, let target else { return target }
        let fraction = min(1, max(0, (time - started) / 0.10))
        if fraction == 1 {
            self.source = nil
            return target
        }
        let progress = 1 - pow(1 - fraction, 3)
        return CGPoint(x: source.x + (target.x - source.x) * progress,
                       y: source.y + (target.y - source.y) * progress)
    }
}

struct CursorComet {
    struct Segment {
        let position: CGPoint
        let strength: Float
    }

    private var position: CGPoint?
    private var move: (from: CGPoint, time: CFTimeInterval)?

    mutating func update(_ next: CGPoint?, at time: CFTimeInterval) -> [Segment] {
        guard let next else {
            position = nil
            move = nil
            return []
        }
        if let position, next != position { move = (position, time) }
        position = next
        guard let move else { return [] }
        let fade = 1 - (time - move.time) / 0.22
        guard fade > 0 else {
            self.move = nil
            return []
        }
        let dx = move.from.x - next.x, dy = move.from.y - next.y
        let tail = min(1, 8 / max(1, hypot(dx, dy))) * fade
        return (1...8).reversed().map { step in
            let offset = tail * Double(step) / 8
            return Segment(position: CGPoint(x: next.x + dx * offset, y: next.y + dy * offset),
                           strength: Float(fade * (9 - Double(step)) / 10))
        }
    }
}
