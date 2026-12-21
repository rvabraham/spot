package terminal

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/dataspool"
	"github.com/rvabraham/spot/server/blocks/terminal/internal/sealfile"
)

const MaxCaptureBytes = 960 << 10
const clipboardResultTTL = time.Minute

var errResultNotFound = errors.New("not_found: terminal data not found")

func BlobReadError(terminalID string, req BlobReadReq, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errResultNotFound) {
		return fmt.Errorf("%w: reading result %d at byte %d: the server no longer has it, either because it expired or because a newer result replaced it", err, req.ID, req.Offset)
	}
	return fmt.Errorf("reading result %d at byte %d with terminal %s: %w", req.ID, req.Offset, terminalID, err)
}

func CapturePrefix(text string, budget int) string {
	return jsonPrefix(text, min(budget, MaxCaptureBytes))
}

func jsonPrefix(text string, budget int) string {
	end := 0
	for end < len(text) {
		r, size := utf8.DecodeRuneInString(text[end:])
		cost := jsonRuneLen(r, size)
		if cost > budget && end != 0 {
			break
		}
		budget -= cost
		end += size
	}
	return text[:end]
}

func jsonRuneLen(r rune, size int) int {
	switch r {
	case '"', '\\', '\b', '\t', '\n', '\f', '\r':
		return 2
	case '<', '>', '&', '\u2028', '\u2029':
		return 6
	}
	if r < 0x20 || (r == utf8.RuneError && size == 1) {
		return 6
	}
	return size
}

func ReadCapture(text string, offset, budget int) (string, bool, error) {
	if offset < 0 || budget < 0 {
		return "", false, fmt.Errorf("bad_request: invalid byte range")
	}
	if offset >= len(text) {
		return "", true, nil
	}
	if budget == 0 {
		budget = 48 << 10
	}
	part := CapturePrefix(text[offset:], budget)
	return strings.ToValidUTF8(part, "\uFFFD"), offset+len(part) == len(text), nil
}

type CaptureResult struct {
	ID    uint64 `json:"id"`
	Data  string `json:"data"`
	Total int    `json:"total"`
	EOF   bool   `json:"eof"`
}

type Results struct {
	spool *dataspool.Spool
	dir   string
	ports storedPorts
}

func NewResults(dir string) Results {
	return Results{dir: dir}
}

func (r *Results) Close() {
	if r.spool != nil {
		r.spool.Close()
	}
}

func (r *Results) store(kind, data string, now time.Time) (uint64, error) {
	if r.spool == nil {
		var key sealfile.Key
		if r.dir != "" {
			key = sealfile.NewKey()
		}
		r.spool = dataspool.New(dataspool.Config{
			Dir: r.dir, Key: key, MaxBytes: 8 << 20, MaxBlobs: 64, TTL: 5 * time.Minute,
		})
	}
	var blob dataspool.Blob
	var err error
	if kind == "clipboard" {
		blob, err = r.spool.PutWithTTL(kind, strings.NewReader(data), now, clipboardResultTTL)
	} else {
		blob, err = r.spool.PutAt(kind, strings.NewReader(data), now)
	}
	return blob.ID, err
}

func (r *Results) readBlob(in BlobReadReq) (CaptureResult, error) {
	if r.spool == nil {
		return CaptureResult{}, errResultNotFound
	}
	budget := in.MaxBytes
	if budget == 0 {
		budget = 48 << 10
	}
	if in.Offset < 0 || budget < 0 {
		return CaptureResult{}, fmt.Errorf("bad_request: invalid byte range")
	}
	chunk, err := r.spool.ReadChunk(in.ID, int64(in.Offset), int64(min(budget, MaxCaptureBytes))+utf8.UTFMax)
	if errors.Is(err, dataspool.ErrNotFound) {
		return CaptureResult{}, errResultNotFound
	}
	if err != nil {
		return CaptureResult{}, err
	}
	raw := string(chunk.Data)
	part := CapturePrefix(raw, budget)
	return CaptureResult{chunk.Blob.ID, strings.ToValidUTF8(part, "\uFFFD"), int(chunk.Blob.Size),
		chunk.EOF && len(part) == len(raw)}, nil
}

func (r *Results) BlobRead(in BlobReadReq) (CaptureResult, error) { return r.readBlob(in) }

func (r *Results) ClipboardRead(in ClipboardReadReq) (CaptureResult, error) {
	return r.readBlob(BlobReadReq(in))
}

func (r *Results) FirstPart(text string, budget int) (map[string]any, error) {
	text = strings.ToValidUTF8(text, "\uFFFD")
	limit := budget
	if limit == 0 {
		limit = MaxCaptureBytes
	}
	prefix := CapturePrefix(text, limit)
	if len(prefix) == len(text) {
		out := map[string]any{"content": text}
		if budget != 0 {
			out["total"], out["eof"] = len(text), true
		}
		return out, nil
	}
	if budget == 0 {
		return nil, fmt.Errorf("too_large: terminal capture exceeds the reply limit")
	}
	id, err := r.store("capture", text, time.Now())
	if err != nil {
		return nil, err
	}
	return map[string]any{"content": prefix, "id": id, "eof": false, "total": len(text)}, nil
}
