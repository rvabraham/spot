import Metal

final class TerminalFrameCompositor {
    struct RowStrip {
        let sourceY, destinationY, height, opacity: Float
    }

    private let resizePipeline: MTLRenderPipelineState
    private let rowPipeline: MTLRenderPipelineState

    init(device: MTLDevice, pixelFormat: MTLPixelFormat) throws {
        let library = try device.makeLibrary(source: Self.shaders, options: nil)
        let descriptor = MTLRenderPipelineDescriptor()
        descriptor.colorAttachments[0].pixelFormat = pixelFormat
        descriptor.vertexFunction = library.makeFunction(name: "full_screen_vertex")
        descriptor.fragmentFunction = library.makeFunction(name: "resize_transition_fragment")
        resizePipeline = try device.makeRenderPipelineState(descriptor: descriptor)
        descriptor.vertexFunction = library.makeFunction(name: "row_strip_vertex")
        descriptor.fragmentFunction = library.makeFunction(name: "row_strip_fragment")
        rowPipeline = try device.makeRenderPipelineState(descriptor: descriptor)
    }

    func resize(scene: MTLTexture, previous: MTLTexture, target: MTLTexture, command: MTLCommandBuffer,
                offset: SIMD2<Float>, previousWeight: Float) throws {
        let encoder = try makeEncoder(target: target, command: command)
        var parameters = SIMD4(offset.x, offset.y, previousWeight, 0)
        var previousSize = SIMD2(Float(previous.width), Float(previous.height))
        encoder.setRenderPipelineState(resizePipeline)
        encoder.setFragmentTexture(scene, index: 0)
        encoder.setFragmentTexture(previous, index: 1)
        encoder.setFragmentBytes(&parameters, length: MemoryLayout.size(ofValue: parameters), index: 0)
        encoder.setFragmentBytes(&previousSize, length: MemoryLayout.size(ofValue: previousSize), index: 1)
        encoder.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 3)
        encoder.endEncoding()
    }

    func rows(_ strips: [RowStrip], scene: MTLTexture, target: MTLTexture, command: MTLCommandBuffer,
              clearColor: SIMD4<Float>) throws {
        let encoder = try makeEncoder(target: target, command: command, clear: clearColor)
        if !strips.isEmpty {
            guard let instances = strips.withUnsafeBytes({ bytes in
                bytes.baseAddress.flatMap { target.device.makeBuffer(bytes: $0, length: bytes.count) }
            }) else {
                encoder.endEncoding()
                throw SpotError.message("Could not allocate Metal row-strip instances")
            }
            var size = SIMD2(Float(target.width), Float(target.height))
            var color = clearColor
            encoder.setRenderPipelineState(rowPipeline)
            encoder.setVertexBuffer(instances, offset: 0, index: 0)
            encoder.setVertexBytes(&size, length: MemoryLayout.size(ofValue: size), index: 1)
            encoder.setFragmentTexture(scene, index: 0)
            encoder.setFragmentBytes(&color, length: MemoryLayout.size(ofValue: color), index: 0)
            encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4, instanceCount: strips.count)
        }
        encoder.endEncoding()
    }

    private func makeEncoder(target: MTLTexture, command: MTLCommandBuffer,
                             clear: SIMD4<Float>? = nil) throws -> MTLRenderCommandEncoder {
        let pass = MTLRenderPassDescriptor()
        let attachment = pass.colorAttachments[0]!
        attachment.texture = target
        attachment.storeAction = .store
        if let color = clear {
            attachment.loadAction = .clear
            attachment.clearColor = MTLClearColor(red: Double(color.x), green: Double(color.y),
                                                   blue: Double(color.z), alpha: Double(color.w))
        } else {
            attachment.loadAction = .dontCare
        }
        guard let encoder = command.makeRenderCommandEncoder(descriptor: pass) else {
            throw SpotError.message("Could not encode terminal frame composition")
        }
        return encoder
    }

    private static let shaders = """
        #include <metal_stdlib>
        using namespace metal;

        vertex float4 full_screen_vertex(uint vid [[vertex_id]]) {
            return float4(vid == 2 ? 3 : -1, vid == 0 ? -3 : 1, 0, 1);
        }

        fragment float4 resize_transition_fragment(float4 position [[position]],
                                                    texture2d<float, access::read> scene [[texture(0)]],
                                                    texture2d<float, access::read> previous [[texture(1)]],
                                                    constant float4 &parameters [[buffer(0)]],
                                                    constant float2 &previousSize [[buffer(1)]]) {
            float4 current = scene.read(uint2(position.xy));
            float2 oldPosition = position.xy - parameters.xy;
            if (parameters.z == 0 || any(oldPosition < 0) || any(oldPosition >= previousSize)) {
                return current;
            }
            return mix(current, previous.read(uint2(oldPosition)), parameters.z);
        }

        struct RowVertex {
            float4 position [[position]];
            float shift [[flat]];
            float opacity [[flat]];
        };

        vertex RowVertex row_strip_vertex(uint vid [[vertex_id]], uint instance [[instance_id]],
                                          const device float4 *strips [[buffer(0)]],
                                          constant float2 &size [[buffer(1)]]) {
            float4 row = strips[instance];
            float x = float(vid & 1) * 2 - 1;
            float y = row.y + float(vid >> 1) * row.z;
            return {float4(x, 1 - y * 2 / size.y, 0, 1), row.x - row.y, row.w};
        }

        fragment float4 row_strip_fragment(RowVertex in [[stage_in]],
                                           texture2d<float, access::read> scene [[texture(0)]],
                                           constant float4 &clearColor [[buffer(0)]]) {
            float y = in.position.y + in.shift;
            if (y < 0 || y >= scene.get_height() || in.position.x >= scene.get_width()) {
                return clearColor;
            }
            return mix(clearColor, scene.read(uint2(in.position.x, y)), in.opacity);
        }
        """
}
