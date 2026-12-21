package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/rvabraham/spot/server/blocks/filesystem"
)

type cpProgress struct {
	w        io.Writer
	totals   filesystem.DownloadTotals
	live     bool
	interval time.Duration
	last     time.Time
	width    int
}

func (p *cpProgress) update(entries int, size int64) {
	if p == nil {
		return
	}
	now := time.Now()
	if now.Sub(p.last) >= p.interval {
		p.last = now
		p.print(entries, size)
	}
}

func (p *cpProgress) done(success bool) {
	if p == nil {
		return
	}
	if success {
		p.print(p.totals.Entries, p.totals.Size)
		if p.live {
			fmt.Fprintln(p.w)
		}
	} else if p.live && p.width > 0 {
		fmt.Fprintf(p.w, "\r%*s\r", p.width, "")
	}
}

func (p *cpProgress) print(entries int, size int64) {
	line := fmt.Sprintf("%s / %s, %d / %d entries", formatByteCount(size), formatByteCount(p.totals.Size), entries, p.totals.Entries)
	if !p.live {
		fmt.Fprintln(p.w, line)
		return
	}
	p.width = max(p.width, len(line))
	fmt.Fprintf(p.w, "\r%-*s", p.width, line)
}

func formatByteCount(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	const units = "KMGTPE"
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		if value < 1024 {
			return fmt.Sprintf("%.1f %ciB", value, units[unit])
		}
		unit++
	}
	return fmt.Sprintf("%.1f %ciB", value/1024, units[unit])
}

type cpProgressWriter struct {
	io.Writer
	progress *cpProgress
	size     int64
}

func (w *cpProgressWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 {
		w.size += int64(n)
		w.progress.update(0, w.size)
	}
	return n, err
}
