import AppKit
import Metal

final class TerminalMetalRenderer {
    private struct CellBackground {
        let bounds: SIMD4<Float>
        let color: SIMD4<Float>
    }

    private let device: MTLDevice
    private let queue: MTLCommandQueue
    private let backgroundPipeline: MTLRenderPipelineState

    init(device: MTLDevice) throws {
        self.device = device
        guard let queue = device.makeCommandQueue() else {
            throw SpotError.message("Could not create the terminal Metal command queue")
        }
        self.queue = queue
        let library = try device.makeLibrary(source: Self.shaders, options: nil)
        let descriptor = MTLRenderPipelineDescriptor()
        descriptor.vertexFunction = library.makeFunction(name: "cell_background_vertex")
        descriptor.fragmentFunction = library.makeFunction(name: "cell_background_fragment")
        descriptor.colorAttachments[0].pixelFormat = .rgba8Unorm
        backgroundPipeline = try device.makeRenderPipelineState(descriptor: descriptor)
    }

    func renderBackgrounds(surface: TerminalSurface, width: Int, height: Int, cellSize: CGSize,
                           origin: CGPoint = .zero, foreground: NSColor, background: NSColor) throws -> MTLTexture {
        let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .rgba8Unorm,
                                                                    width: width, height: height, mipmapped: false)
        descriptor.storageMode = .shared
        descriptor.usage = .renderTarget
        guard let target = device.makeTexture(descriptor: descriptor),
              let command = queue.makeCommandBuffer() else {
            throw SpotError.message("Could not allocate an offscreen terminal frame")
        }
        let clear = Self.components(background)
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = target
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        pass.colorAttachments[0].clearColor = MTLClearColor(red: Double(clear.x), green: Double(clear.y),
                                                             blue: Double(clear.z), alpha: Double(clear.w))
        var cells: [CellBackground] = []
        surface.forEachCell { column, row, _, fg, bg, flags in
            let color = flags & 16 != 0 ? fg ?? foreground : bg
            guard let color else { return }
            let bounds = SIMD4(Float(origin.x + CGFloat(column) * cellSize.width),
                               Float(origin.y + CGFloat(row) * cellSize.height),
                               Float(cellSize.width), Float(cellSize.height))
            cells.append(CellBackground(bounds: bounds, color: Self.components(color)))
        }
        guard let encoder = command.makeRenderCommandEncoder(descriptor: pass) else {
            throw SpotError.message("Could not encode terminal backgrounds")
        }
        if !cells.isEmpty {
            guard let instanceBuffer = cells.withUnsafeBytes({ bytes in
                bytes.baseAddress.flatMap { device.makeBuffer(bytes: $0, length: bytes.count) }
            }) else {
                encoder.endEncoding()
                throw SpotError.message("Could not allocate terminal background instances")
            }
            var targetSize = SIMD2(Float(width), Float(height))
            encoder.setRenderPipelineState(backgroundPipeline)
            encoder.setVertexBuffer(instanceBuffer, offset: 0, index: 0)
            encoder.setVertexBytes(&targetSize, length: MemoryLayout.size(ofValue: targetSize), index: 1)
            encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4, instanceCount: cells.count)
        }
        encoder.endEncoding()
        command.commit()
        command.waitUntilCompleted()
        if let error = command.error { throw error }
        return target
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
        };

        struct BackgroundVertex {
            float4 position [[position]];
            float4 color [[flat]];
        };

        vertex BackgroundVertex cell_background_vertex(
            uint corner [[vertex_id]], uint instance [[instance_id]],
            const device CellBackground *cells [[buffer(0)]],
            constant float2 &targetSize [[buffer(1)]]) {
            CellBackground cell = cells[instance];
            float2 offset = float2(corner & 1, corner >> 1) * cell.bounds.zw;
            float2 point = (cell.bounds.xy + offset) / targetSize;
            return { float4(point * float2(2, -2) + float2(-1, 1), 0, 1), cell.color };
        }

        fragment float4 cell_background_fragment(BackgroundVertex in [[stage_in]]) {
            return in.color;
        }
        """
}
