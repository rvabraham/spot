import AppKit
import Foundation

enum TerminalPermission: String, CaseIterable {
    static let clipboardReadKey = "Workspace.terminalClipboardRead"
    static let openLinksKey = "Workspace.terminalOpenAppLinks"
    case ask = "Ask", allow = "Allow", deny = "Deny"

    init(defaults: UserDefaults, key: String) {
        self = defaults.string(forKey: key).flatMap(Self.init(rawValue:)) ?? .ask
    }

    func permits(confirm: () -> Bool) -> Bool {
        switch self {
        case .ask: confirm()
        case .allow: true
        case .deny: false
        }
    }

    func clipboardText(isFocused: () -> Bool, confirm: () -> Bool, pasteboard: () -> String?) -> String? {
        guard isFocused(), permits(confirm: confirm), isFocused() else { return nil }
        return pasteboard()
    }

    func permitsLink(scheme: String, confirm: () -> Bool) -> Bool {
        switch scheme {
        case "http", "https", "mailto", "file": true
        case "javascript", "data", "vbscript": false
        default: permits(confirm: confirm)
        }
    }
}

final class TerminalSurface {
    struct ImagePlacement {
        let id: UInt32
        let generation: UInt64
        let layer: GhosttyImageLayer
        let cell: CGPoint
        let offset: CGPoint
        let size: CGSize
        let source: CGRect
        let image: GhosttyKittyGraphicsImage
    }

    private var terminal: GhosttyTerminal?
    private var render: GhosttyRenderState?
    private var iterator: GhosttyRenderStateRowIterator?
    private var cells: GhosttyRenderStateRowCells?
    private var images: GhosttyRenderStateImageIterator?
    private var search: GhosttySearch?
    private var stream = Data()
    private var queuedOutput = Data()
    private var appending = false
    private var replyingToClipboardRead = false
    private var snapshotOffset = 10
    private let controlPrefix: Data
    private let controlEnd = Data([27, 92])
    private let onChange: () -> Void
    private var selectionGesture: GhosttySelectionGesture?
    private(set) var selectionCopiedAt: TimeInterval?
    var selectionForeground = TerminalSelectionColor.theme
    var selectionBackground = TerminalSelectionColor.theme
    private var synchronizedOutputTimeout: DispatchWorkItem?
    var holdsPresentation: Bool { synchronizedOutputTimeout != nil || appending }
    var readClipboard: (() -> String?)?
    var sendClipboardReply: ((String) -> Void)?
    private(set) var childExited = false
    var defaultCursorShape = TerminalCursorShape.block {
        didSet { if defaultCursorShape != oldValue { applyDefaultCursorShape() } }
    }
    var forceCursorShape = false
    var themePalette: [UInt32] = [] {
        didSet { if themePalette != oldValue { applyThemePalette() } }
    }

    init(nonce: UInt64, onChange: @escaping () -> Void) {
        _ = TerminalImageDecoder.install
        controlPrefix = Data("\u{1b}_rex1;\(nonce);".utf8)
        self.onChange = onChange
        ghostty_render_state_new(nil, &render)
        ghostty_render_state_row_iterator_new(nil, &iterator)
        ghostty_render_state_row_cells_new(nil, &cells)
        ghostty_render_state_image_iterator_new(nil, &images)
        ghostty_selection_gesture_new(nil, &selectionGesture)
    }

    deinit {
        synchronizedOutputTimeout?.cancel()
        if let search { ghostty_search_free(search) }
        if let images { ghostty_render_state_image_iterator_free(images) }
        if let cells { ghostty_render_state_row_cells_free(cells) }
        if let iterator { ghostty_render_state_row_iterator_free(iterator) }
        if let render { ghostty_render_state_free(render) }
        if let selectionGesture { ghostty_selection_gesture_free(selectionGesture, terminal) }
        if let terminal { ghostty_terminal_free(terminal) }
    }

    func append(_ bytes: Data) throws {
        queuedOutput.append(bytes)
        guard !appending else { return }
        appending = true
        defer {
            appending = false
            onChange()
        }
        repeat {
            let output = queuedOutput
            queuedOutput = Data()
            try appendOutput(output)
        } while !queuedOutput.isEmpty
    }

    private func appendOutput(_ bytes: Data) throws {
        stream.append(bytes)
        if terminal == nil {
            guard try loadSnapshot() else { return }
        }
        while let marker = stream.range(of: controlPrefix) {
            write(stream.prefix(marker.lowerBound))
            discard(marker.lowerBound)
            guard let end = stream.range(of: controlEnd, in: controlPrefix.count..<stream.count) else {
                if stream.count > 1 << 20 { throw SpotError.message("Oversized terminal control record") }
                return
            }
            let payload = stream.subdata(in: controlPrefix.count..<end.lowerBound)
            if let record = (try? JSONSerialization.jsonObject(with: payload)) as? [String: Any] {
                apply(record)
            }
            discard(end.upperBound)
        }
        let keep = (1..<controlPrefix.count).reversed().first { length in
            stream.count >= length && stream.suffix(length).elementsEqual(controlPrefix.prefix(length))
        } ?? 0
        write(stream.prefix(stream.count - keep))
        discard(stream.count - keep)
    }

    private func loadSnapshot() throws -> Bool {
        guard stream.count >= 10 else { return false }
        guard stream.prefix(10).elementsEqual(Array("GHOSTSNP".utf8) + [1, 0]), stream.count <= 64 << 20 else {
            throw SpotError.message("Invalid Ghostty snapshot envelope")
        }
        while stream.count >= snapshotOffset + 10 {
            let tag = UInt16(stream[snapshotOffset]) | UInt16(stream[snapshotOffset + 1]) << 8
            let size = stream[(snapshotOffset + 2)..<(snapshotOffset + 6)].reversed().reduce(0) {
                ($0 << 8) | Int($1)
            }
            guard size <= 64 << 20 else { throw SpotError.message("Oversized Ghostty snapshot record") }
            let end = snapshotOffset + 10 + size
            guard stream.count >= end else { return false }
            snapshotOffset = end
            if tag == 6 {
                try stream.prefix(end).withUnsafeBytes { bytes in
                    var decoder: GhosttySnapshotDecoder?
                    guard ghostty_snapshot_decoder_new_buf(nil, &decoder, bytes.bindMemory(to: UInt8.self).baseAddress,
                                                           bytes.count) == GHOSTTY_SUCCESS, let decoder else {
                        throw SpotError.message("Could not create the Ghostty snapshot decoder")
                    }
                    defer { ghostty_snapshot_decoder_free(decoder) }
                    guard ghostty_snapshot_decoder_decode(decoder, &terminal) == GHOSTTY_SUCCESS, terminal != nil else {
                        throw SpotError.message("Ghostty rejected the terminal snapshot")
                    }
                    if let terminal {
                        var storageLimit: UInt64 = 64 * 1024 * 1024
                        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_KITTY_IMAGE_STORAGE_LIMIT, &storageLimit)
                        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_USERDATA, Unmanaged.passUnretained(self).toOpaque())
                        let clipboardRead: GhosttyTerminalClipboardReadFn = { _, context, request in
                            guard let context, let request else { return }
                            Unmanaged<TerminalSurface>.fromOpaque(context).takeUnretainedValue().answerClipboardRead(request)
                        }
                        let writePTY: GhosttyTerminalWritePtyFn = { _, context, bytes, count in
                            guard let context, let bytes else { return }
                            let surface = Unmanaged<TerminalSurface>.fromOpaque(context).takeUnretainedValue()
                            guard surface.replyingToClipboardRead else { return }
                            surface.sendClipboardReply?(String(decoding: UnsafeBufferPointer(start: bytes, count: count), as: UTF8.self))
                        }
                        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_CLIPBOARD_READ,
                                             unsafeBitCast(clipboardRead, to: UnsafeRawPointer.self))
                        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_WRITE_PTY,
                                             unsafeBitCast(writePTY, to: UnsafeRawPointer.self))
                        let renderHold: GhosttyTerminalRenderHoldFn = { _, context, held in
                            guard let context else { return }
                            Unmanaged<TerminalSurface>.fromOpaque(context).takeUnretainedValue().setSynchronizedOutput(held)
                        }
                        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_RENDER_HOLD,
                                             unsafeBitCast(renderHold, to: UnsafeRawPointer.self))
                        var mode = GhosttyTerminalModeConfig()
                        mode.mode = ghostty_mode_new(2026, false)
                        if ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_MODE, &mode) == GHOSTTY_SUCCESS {
                            setSynchronizedOutput(mode.value)
                        }
                    }
                }
                applyDefaultCursorShape()
                applyThemePalette()
                discard(end)
                return true
            }
        }
        return false
    }

    private func write(_ bytes: Data) {
        guard let terminal, !bytes.isEmpty else { return }
        bytes.withUnsafeBytes {
            ghostty_terminal_vt_write(terminal, $0.bindMemory(to: UInt8.self).baseAddress, $0.count)
        }
    }

    private func answerClipboardRead(_ request: UnsafePointer<GhosttyClipboardRead>) {
        var reply = GhosttyClipboardReadReply()
        reply.size = MemoryLayout<GhosttyClipboardReadReply>.size
        reply.result = GHOSTTY_CLIPBOARD_READ_RESULT_DENIED
        let mime = Array("text/plain".utf8)
        let read = request.pointee
        let wantsText = UnsafeBufferPointer(start: read.mimes, count: read.mimes_len).contains { requested in
            UnsafeBufferPointer(start: requested.ptr, count: requested.len).elementsEqual(mime)
        }
        let text: String?
        if read.location == GHOSTTY_CLIPBOARD_LOCATION_STANDARD, wantsText, sendClipboardReply != nil {
            let activeTerminal = terminal
            terminal = nil
            text = readClipboard?()
            terminal = activeTerminal
        } else {
            text = nil
        }
        replyingToClipboardRead = true
        defer { replyingToClipboardRead = false }
        guard let text else {
            read.reply?(request, &reply)
            return
        }
        mime.withUnsafeBufferPointer { mime in
            Array(text.utf8).withUnsafeBufferPointer { data in
                var content = GhosttyClipboardContent(
                    mime: GhosttyString(ptr: mime.baseAddress, len: mime.count),
                    data: GhosttyString(ptr: data.baseAddress, len: data.count))
                withUnsafePointer(to: &content) {
                    reply.result = GHOSTTY_CLIPBOARD_READ_RESULT_SUCCESS
                    reply.contents = $0
                    reply.contents_len = 1
                    read.reply?(request, &reply)
                }
            }
        }
    }

    private func setSynchronizedOutput(_ held: Bool) {
        guard held else {
            synchronizedOutputTimeout?.cancel()
            synchronizedOutputTimeout = nil
            return
        }
        guard synchronizedOutputTimeout == nil else { return }
        let timeout = DispatchWorkItem { [weak self] in
            guard let self else { return }
            self.synchronizedOutputTimeout = nil
            self.onChange()
        }
        synchronizedOutputTimeout = timeout
        DispatchQueue.main.asyncAfter(deadline: .now() + 1, execute: timeout)
    }

    private func discard(_ count: Int) {
        if count > 0 { stream = Data(stream.dropFirst(count)) }
    }

    private func apply(_ record: [String: Any]) {
        guard let terminal else { return }
        switch record["type"] as? String {
        case "resize":
            guard let cols = record["cols"] as? Int, let rows = record["rows"] as? Int,
                  cols > 0, rows > 0, let width = UInt16(exactly: cols), let height = UInt16(exactly: rows) else { return }
            let cellWidth = UInt32(clamping: record["cell_width_px"] as? Int ?? 0)
            let cellHeight = UInt32(clamping: record["cell_height_px"] as? Int ?? 0)
            ghostty_terminal_resize(terminal, width, height, cellWidth, cellHeight)
        case "child_exited":
            childExited = true
        default:
            break
        }
    }

    func scroll(_ tag: GhosttyTerminalScrollViewportTag, delta: Int = 0) {
        guard let terminal else { return }
        var scroll = GhosttyTerminalScrollViewport()
        scroll.tag = tag
        if tag == GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA_PROMPT { scroll.value.delta_prompt = delta }
        else { scroll.value.delta = delta }
        ghostty_terminal_scroll_viewport(terminal, scroll)
        onChange()
    }

    func scrollPages(_ count: Double) {
        guard let terminal else { return }
        var rows: UInt16 = 0
        guard ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_ROWS, &rows) == GHOSTTY_SUCCESS else { return }
        let delta = (count * Double(rows)).rounded()
        scroll(GHOSTTY_TERMINAL_SCROLL_VIEWPORT_DELTA,
               delta: Int(exactly: delta) ?? (delta < 0 ? -Int.max : Int.max))
    }

    var bracketsPaste: Bool {
        guard let terminal else { return false }
        var mode = GhosttyTerminalModeConfig()
        mode.mode = ghostty_mode_new(2004, false)
        return ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_MODE, &mode) == GHOSTTY_SUCCESS && mode.value
    }

    var scrollbar: GhosttyTerminalScrollbar? {
        guard let terminal else { return nil }
        var scrollbar = GhosttyTerminalScrollbar()
        return ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_SCROLLBAR, &scrollbar) == GHOSTTY_SUCCESS
            ? scrollbar : nil
    }

    var hasSelection: Bool {
        guard let terminal else { return false }
        var selection = GhosttySelection()
        return ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_SELECTION, &selection) == GHOSTTY_SUCCESS
    }

    var gridSize: (columns: Int, rows: Int)? {
        guard let terminal else { return nil }
        var columns: UInt16 = 0, rows: UInt16 = 0
        guard ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_COLS, &columns) == GHOSTTY_SUCCESS,
              ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_ROWS, &rows) == GHOSTTY_SUCCESS else { return nil }
        return (Int(columns), Int(rows))
    }

    private static let linkURL = #/(?:[a-z][a-z0-9+.-]*://|mailto:)[^\s<>"`]+/#.ignoresCase()

    func link(column: Int, row: Int) -> String? {
        guard let terminal, let grid = gridSize,
              (0..<grid.columns).contains(column), (0..<grid.rows).contains(row) else { return nil }
        func reference(_ x: Int) -> GhosttyGridRef? {
            var point = GhosttyPoint()
            point.tag = GHOSTTY_POINT_TAG_VIEWPORT
            point.value.coordinate = GhosttyPointCoordinate(x: UInt16(x), y: UInt32(row))
            var ref = GhosttyGridRef()
            return ghostty_terminal_grid_ref(terminal, point, &ref) == GHOSTTY_SUCCESS ? ref : nil
        }
        var length = 0
        if var ref = reference(column),
           ghostty_grid_ref_hyperlink_uri(&ref, nil, 0, &length) == GHOSTTY_OUT_OF_SPACE, length > 0 {
            var bytes = [UInt8](repeating: 0, count: length)
            if ghostty_grid_ref_hyperlink_uri(&ref, &bytes, bytes.count, &length) == GHOSTTY_SUCCESS {
                return String(decoding: bytes.prefix(length), as: UTF8.self)
            }
        }

        var line = ""
        var clickOffset = 0
        var codepoints = [UInt32](repeating: 0, count: 8)
        for x in 0..<grid.columns {
            if x == column { clickOffset = line.utf8.count }
            guard var ref = reference(x),
                  ghostty_grid_ref_graphemes(&ref, &codepoints, codepoints.count, &length) == GHOSTTY_SUCCESS, length > 0 else {
                line.append(" ")
                continue
            }
            for scalar in codepoints.prefix(length).compactMap(Unicode.Scalar.init) {
                line.unicodeScalars.append(scalar)
            }
        }
        for match in line.matches(of: Self.linkURL) {
            let raw = match.output
            let link = raw.reversed().drop(while: { ".,;!)]}".contains($0) }).reversed()
            let start = line[..<match.range.lowerBound].utf8.count
            if (start..<(start + String(link).utf8.count)).contains(clickOffset) { return String(link) }
        }
        return nil
    }

    var findResult: (position: Int, total: Int) {
        guard let search else { return (0, 0) }
        var total = 0, index = 0
        _ = ghostty_search_get(search, GHOSTTY_SEARCH_DATA_TOTAL_MATCHES, &total)
        let selected = ghostty_search_get(search, GHOSTTY_SEARCH_DATA_SELECTED_INDEX, &index) == GHOSTTY_SUCCESS
        return (selected ? index + 1 : 0, total)
    }

    func find(_ text: String) {
        guard let terminal else { return }
        if search == nil { _ = ghostty_search_new(nil, &search, terminal) }
        guard let search else { return }
        let bytes = Array(text.utf8)
        let result = bytes.withUnsafeBufferPointer { bytes in
            var needle = GhosttyString(ptr: bytes.baseAddress, len: bytes.count)
            return ghostty_search_set(search, GHOSTTY_SEARCH_OPT_NEEDLE, &needle)
        }
        guard result == GHOSTTY_SUCCESS else { return }
        _ = ghostty_search_run(search)
        if findResult.total != 0 { _ = stepFind(forward: true) }
        else { highlightFindMatch() }
    }

    @discardableResult
    func stepFind(forward: Bool) -> Bool {
        guard let search else { return false }
        _ = ghostty_search_run(search)
        guard (forward ? ghostty_search_select_next(search) : ghostty_search_select_prev(search)) == GHOSTTY_SUCCESS
        else { return false }
        highlightFindMatch()
        return true
    }

    func dismissFind() {
        guard let search else { return }
        ghostty_search_free(search)
        self.search = nil
        highlightFindMatch()
    }

    private func highlightFindMatch() {
        guard let terminal else { return }
        var match = GhosttySelection()
        if let search, ghostty_search_get(search, GHOSTTY_SEARCH_DATA_SELECTED_MATCH, &match) == GHOSTTY_SUCCESS {
            _ = ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SELECTION, &match)
        } else {
            _ = ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SELECTION, nil)
        }
        onChange()
    }

    func selectAll() -> Bool {
        guard let terminal else { return false }
        var selection = GhosttySelection()
        guard ghostty_terminal_select_all(terminal, &selection) == GHOSTTY_SUCCESS,
              ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SELECTION, &selection) == GHOSTTY_SUCCESS else { return false }
        onChange()
        return true
    }

    func select(_ kind: GhosttySelectionGestureEventType, at position: CGPoint, cell: CGSize,
                timestamp: TimeInterval) {
        guard let terminal, let selectionGesture, let grid = gridSize, grid.columns > 0, grid.rows > 0,
              cell.width >= 1, cell.height >= 1 else { return }
        var event: GhosttySelectionGestureEvent?
        guard ghostty_selection_gesture_event_new(nil, &event, kind) == GHOSTTY_SUCCESS, let event else { return }
        defer { ghostty_selection_gesture_event_free(event) }
        var point = GhosttyPoint()
        point.tag = GHOSTTY_POINT_TAG_VIEWPORT
        point.value.coordinate = GhosttyPointCoordinate(
            x: UInt16(min(CGFloat(grid.columns - 1), max(0, position.x / cell.width))),
            y: UInt32(min(CGFloat(grid.rows - 1), max(0, position.y / cell.height))))
        var reference = GhosttyGridRef()
        guard ghostty_terminal_grid_ref(terminal, point, &reference) == GHOSTTY_SUCCESS else { return }
        ghostty_selection_gesture_event_set(event, GHOSTTY_SELECTION_GESTURE_EVENT_OPT_REF, &reference)
        if kind != GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_RELEASE {
            var location = GhosttySurfacePosition(x: position.x, y: position.y)
            ghostty_selection_gesture_event_set(event, GHOSTTY_SELECTION_GESTURE_EVENT_OPT_POSITION, &location)
        }
        if kind == GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_PRESS {
            ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SELECTION, nil)
            var time = UInt64(max(0, timestamp) * 1_000_000_000)
            ghostty_selection_gesture_event_set(event, GHOSTTY_SELECTION_GESTURE_EVENT_OPT_TIME_NS, &time)
        }
        if kind == GHOSTTY_SELECTION_GESTURE_EVENT_TYPE_DRAG {
            var geometry = GhosttySelectionGestureGeometry(columns: UInt32(grid.columns), cell_width: UInt32(cell.width),
                                                           padding_left: 0, screen_height: UInt32(CGFloat(grid.rows) * cell.height))
            ghostty_selection_gesture_event_set(event, GHOSTTY_SELECTION_GESTURE_EVENT_OPT_GEOMETRY, &geometry)
        }
        var selection = GhosttySelection()
        if ghostty_selection_gesture_event(selectionGesture, terminal, event, &selection) == GHOSTTY_SUCCESS {
            ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SELECTION, &selection)
        }
        onChange()
    }

    @discardableResult
    func copySelection(to pasteboard: NSPasteboard) -> Bool {
        guard let text = selectedText(), !text.isEmpty else { return false }
        pasteboard.clearContents()
        guard pasteboard.setString(text, forType: .string) else { return false }
        selectionCopiedAt = ProcessInfo.processInfo.systemUptime
        onChange()
        return true
    }

    func selectedText() -> String? {
        guard let terminal else { return nil }
        var selection = GhosttySelection()
        guard ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_SELECTION, &selection) == GHOSTTY_SUCCESS else { return nil }
        var formatter: GhosttyFormatter?
        guard ghostty_formatter_terminal_new(nil, &formatter, terminal) == GHOSTTY_SUCCESS,
              let formatter else { return nil }
        defer { ghostty_formatter_free(formatter) }
        guard ghostty_formatter_set(formatter, GHOSTTY_FORMATTER_OPT_SELECTION, &selection) == GHOSTTY_SUCCESS else { return nil }
        var length = 0
        guard ghostty_formatter_format_buf(formatter, nil, 0, &length) == GHOSTTY_OUT_OF_SPACE,
              length > 0 else { return nil }
        var bytes = [UInt8](repeating: 0, count: length)
        guard ghostty_formatter_format_buf(formatter, &bytes, bytes.count, &length) == GHOSTTY_SUCCESS else { return nil }
        return String(decoding: bytes.prefix(length), as: UTF8.self)
    }

    func forEachCell(_ draw: (Int, Int, String, NSColor?, NSColor?, UInt16, Int) -> Void) {
        forEachRenderCell { x, y, text, fg, bg, flags, width, _, _ in
            draw(x, y, text, fg, bg, flags, width)
        }
    }

    func forEachRenderCell(defaultForeground: NSColor = .textColor, defaultBackground: NSColor = .textBackgroundColor,
                           boldBrightColors: Bool = false,
                           _ draw: (Int, Int, String, NSColor?, NSColor?, UInt16, Int, Bool, Int?) -> Void) {
        guard let terminal, let render, let iterator, let cells,
              ghostty_render_state_update(render, terminal) == GHOSTTY_SUCCESS else { return }
        var iteratorRef: GhosttyRenderStateRowIterator? = iterator
        guard ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_ROW_ITERATOR, &iteratorRef) == GHOSTTY_SUCCESS else { return }
        var palette: [GhosttyColorRgb] = []
        if boldBrightColors {
            palette = Array(repeating: GhosttyColorRgb(), count: 256)
            let result = palette.withUnsafeMutableBufferPointer {
                ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_COLOR_PALETTE, $0.baseAddress)
            }
            if result != GHOSTTY_SUCCESS { palette = [] }
        }
        var buffer = [UInt8](repeating: 0, count: 128)
        let hasSelection = hasSelection
        var y = 0
        while ghostty_render_state_row_iterator_next(iterator) {
            var cellsRef: GhosttyRenderStateRowCells? = cells
            guard ghostty_render_state_row_get(iterator, GHOSTTY_RENDER_STATE_ROW_DATA_CELLS, &cellsRef) == GHOSTTY_SUCCESS else { break }
            var selection = GhosttyRenderStateRowSelection()
            selection.size = MemoryLayout<GhosttyRenderStateRowSelection>.size
            let selectedRow = hasSelection &&
                ghostty_render_state_row_get(iterator, GHOSTTY_RENDER_STATE_ROW_DATA_SELECTION, &selection) == GHOSTTY_SUCCESS
            var x = 0
            while ghostty_render_state_row_cells_next(cells) {
                func readGrapheme() -> (String, Int) {
                    buffer.withUnsafeMutableBufferPointer { pointer in
                        var utf8 = GhosttyBuffer(ptr: pointer.baseAddress, cap: pointer.count, len: 0)
                        let result = ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_GRAPHEMES_UTF8, &utf8)
                        if result == GHOSTTY_OUT_OF_SPACE { return ("", utf8.len) }
                        guard result == GHOSTTY_SUCCESS else { return ("", 0) }
                        return (String(decoding: pointer.prefix(utf8.len), as: UTF8.self), 0)
                    }
                }
                var (text, required) = readGrapheme()
                if required > buffer.count {
                    buffer = [UInt8](repeating: 0, count: required)
                    (text, _) = readGrapheme()
                }
                var fg = GhosttyColorRgb(), bg = GhosttyColorRgb()
                let selected = selectedRow && x >= selection.start_x && x <= selection.end_x
                var background = ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_BG_COLOR, &bg) == GHOSTTY_SUCCESS ? Self.color(bg) : nil
                var foreground = (selected || !text.isEmpty) &&
                    ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_FG_COLOR, &fg) == GHOSTTY_SUCCESS ? Self.color(fg) : nil
                var style = GhosttyStyle()
                ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_STYLE, &style)
                func ansiIndex(_ color: GhosttyStyleColor) -> Int? {
                    color.tag == UInt8(GHOSTTY_STYLE_COLOR_PALETTE.rawValue) ? Int(color.value.palette) : nil
                }
                var foregroundIndex = ansiIndex(style.fg_color)
                if style.flags & 17 == 1, let index = foregroundIndex, index < 8, palette.indices.contains(index + 8) {
                    foregroundIndex = index + 8
                    foreground = Self.color(palette[index + 8])
                }
                if selected {
                    let inverse = style.flags & 16 != 0
                    let cellForeground = foreground ?? defaultForeground
                    let cellBackground = background ?? defaultBackground
                    let front = inverse ? cellBackground : cellForeground
                    let back = inverse ? cellForeground : cellBackground
                    foreground = selectionForeground.resolve(theme: .selectedTextColor, foreground: front, background: back)
                    background = selectionBackground.resolve(theme: .selectedTextBackgroundColor, foreground: front, background: back)
                }
                if !text.isEmpty || background != nil || style.flags & 16 != 0 {
                    var width = 1
                    if !text.isEmpty {
                        var raw = GhosttyCell()
                        var wide = GHOSTTY_CELL_WIDE_NARROW
                        if ghostty_render_state_row_cells_get(cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_RAW, &raw) == GHOSTTY_SUCCESS,
                           ghostty_cell_get(raw, GHOSTTY_CELL_DATA_WIDE, &wide) == GHOSTTY_SUCCESS,
                           wide == GHOSTTY_CELL_WIDE_WIDE { width = 2 }
                    }
                    let index = style.flags & 16 != 0 ? ansiIndex(style.bg_color) : foregroundIndex
                    draw(x, y, text, foreground, background, style.flags, width, selected, index)
                }
                x += 1
            }
            y += 1
        }
    }

    var cursor: GhosttyRenderStateCursor? {
        guard !childExited, let render, terminal != nil else { return nil }
        var info = GhosttyRenderStateCursor()
        info.size = MemoryLayout<GhosttyRenderStateCursor>.size
        guard ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_CURSOR, &info) == GHOSTTY_SUCCESS,
              info.viewport_has_value, info.visible else { return nil }
        if forceCursorShape { info.visual_style = defaultCursorShape.visualStyle }
        return info
    }

    private func applyDefaultCursorShape() {
        guard let terminal else { return }
        var style = defaultCursorShape.visualStyle
        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_DEFAULT_CURSOR_STYLE, &style)
    }

    private func applyThemePalette() {
        guard let terminal else { return }
        guard !themePalette.isEmpty else {
            ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_COLOR_PALETTE, nil)
            return
        }
        let base: [UInt32] = [0x000000, 0x800000, 0x008000, 0x808000, 0x000080, 0x800080, 0x008080, 0xc0c0c0,
                              0x808080, 0xff0000, 0x00ff00, 0xffff00, 0x0000ff, 0xff00ff, 0x00ffff, 0xffffff]
        let levels: [UInt32] = [0, 95, 135, 175, 215, 255]
        var colors = base
        colors.replaceSubrange(0..<themePalette.count, with: themePalette)
        for red in levels {
            for green in levels {
                for blue in levels { colors.append(red << 16 | green << 8 | blue) }
            }
        }
        colors += (0..<24).map { UInt32(8 + $0 * 10) * 0x010101 }
        let palette = colors.map {
            GhosttyColorRgb(r: UInt8(truncatingIfNeeded: $0 >> 16), g: UInt8(truncatingIfNeeded: $0 >> 8),
                            b: UInt8(truncatingIfNeeded: $0))
        }
        palette.withUnsafeBufferPointer {
            _ = ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_COLOR_PALETTE, $0.baseAddress)
        }
    }

    func forEachImage(_ draw: (ImagePlacement) -> Void) {
        guard let terminal, let render, let images else { return }
        var iterator: GhosttyRenderStateImageIterator? = images
        var graphics: GhosttyKittyGraphics?
        guard ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_IMAGE_ITERATOR, &iterator) == GHOSTTY_SUCCESS,
              ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_KITTY_GRAPHICS, &graphics) == GHOSTTY_SUCCESS,
              let graphics else { return }
        func read<T>(_ key: GhosttyRenderStateImageData, _ initial: T) -> T {
            var value = initial
            withUnsafeMutablePointer(to: &value) { _ = ghostty_render_state_image_get(images, key, $0) }
            return value
        }
        while ghostty_render_state_image_iterator_next(images) {
            guard read(GHOSTTY_RENDER_STATE_IMAGE_DATA_PROTOCOL, GHOSTTY_IMAGE_PROTOCOL_KITTY) == GHOSTTY_IMAGE_PROTOCOL_KITTY
            else { continue }
            let id = read(GHOSTTY_RENDER_STATE_IMAGE_DATA_IMAGE_ID, UInt32(0))
            guard let image = ghostty_kitty_graphics_image(graphics, id) else { continue }
            func pixels(_ key: GhosttyRenderStateImageData) -> CGFloat { CGFloat(read(key, UInt32(0))) }
            draw(ImagePlacement(id: id, generation: read(GHOSTTY_RENDER_STATE_IMAGE_DATA_IMAGE_GENERATION, UInt64(0)),
                                layer: read(GHOSTTY_RENDER_STATE_IMAGE_DATA_LAYER, GHOSTTY_IMAGE_LAYER_BELOW_TEXT),
                                cell: CGPoint(x: CGFloat(read(GHOSTTY_RENDER_STATE_IMAGE_DATA_VIEWPORT_COL, Int32(0))),
                                              y: CGFloat(read(GHOSTTY_RENDER_STATE_IMAGE_DATA_VIEWPORT_ROW, Int32(0)))),
                                offset: CGPoint(x: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_CELL_OFFSET_X),
                                                y: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_CELL_OFFSET_Y)),
                                size: CGSize(width: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_PIXEL_WIDTH),
                                             height: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_PIXEL_HEIGHT)),
                                source: CGRect(x: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_SOURCE_X),
                                               y: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_SOURCE_Y),
                                               width: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_SOURCE_WIDTH),
                                               height: pixels(GHOSTTY_RENDER_STATE_IMAGE_DATA_SOURCE_HEIGHT)),
                                image: image))
        }
    }

    var cursorColor: NSColor? {
        guard let render else { return nil }
        var color = GhosttyColorRgb()
        guard ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_COLOR_CURSOR, &color) == GHOSTTY_SUCCESS else { return nil }
        return Self.color(color)
    }

    var programBackground: NSColor? {
        guard let terminal else { return nil }
        var color = GhosttyColorRgb(), defaultColor = GhosttyColorRgb()
        guard ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_COLOR_BACKGROUND, &color) == GHOSTTY_SUCCESS else { return nil }
        if ghostty_terminal_get(terminal, GHOSTTY_TERMINAL_DATA_COLOR_BACKGROUND_DEFAULT, &defaultColor) == GHOSTTY_SUCCESS,
           color.r == defaultColor.r, color.g == defaultColor.g, color.b == defaultColor.b { return nil }
        return Self.color(color)
    }

    private static func color(_ value: GhosttyColorRgb) -> NSColor {
        NSColor(srgbRed: CGFloat(value.r) / 255, green: CGFloat(value.g) / 255,
                blue: CGFloat(value.b) / 255, alpha: 1)
    }
}
