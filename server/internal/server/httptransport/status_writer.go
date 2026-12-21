package httptransport

import "net/http"

type StatusWriter struct {
	http.ResponseWriter
	status int
}

// arm64: 0x100f57330 through 0x100f573b0.
func (w *StatusWriter) Status() int { return w.status }

func (w *StatusWriter) SetStatus(status int) { w.status = status }

func (w *StatusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *StatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *StatusWriter) Flush() {
	if writer, ok := w.ResponseWriter.(http.Flusher); ok {
		writer.Flush()
	}
}
