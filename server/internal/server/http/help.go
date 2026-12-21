package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/internal/server"
)

type Config struct {
	API            *server.Server
	Authorize      func(*http.Request) bool
	Principal      func(*http.Request) server.StreamPrincipal
	OriginPatterns []string
	Logger         *log.Logger
}

func (c Config) logger() *log.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return log.Default()
}

// ? This adapter exposes the reconstructed router through the clean control framing.
func NewConfig(c Config) (Control, error) {
	if c.API == nil {
		return Control{}, fmt.Errorf("server API is required")
	}
	r, err := DescribeHelp(c.API)
	if err != nil {
		return Control{}, err
	}
	methods := make(map[string]Method, len(r.methods))
	for name := range r.methods {
		methods[name] = func(ctx context.Context, payload json.RawMessage) (any, error) {
			return c.API.ServeAPI(ctx, server.Request{Method: name, Payload: payload, Local: isLocalControl(ctx)})
		}
	}
	return Control{Registry: r, Methods: methods, Authorize: c.Authorize, OriginPatterns: slices.Clone(c.OriginPatterns), log: c.logger(), api: c.API, principal: c.Principal}, nil
}

func DescribeHelp(api *server.Server) (*Registry, error) {
	catalog := api.DescribeHelp()
	doc := struct {
		HTTP map[string]string `json:"http"`
		server.HelpCatalog
	}{
		map[string]string{"help_path": "/api/help", "control_path": "/api/control", "data_path": "/api/data", "llms_txt_path": "/llms.txt", "llms_html_path": "/llms.html"},
		catalog,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return parseRegistry(raw)
}

func (h Control) handleLLMSTxt(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(renderLLMSTxt(h.Registry)))
}

func (h Control) handleLLMSHTML(w http.ResponseWriter) {
	body, err := renderLLMSHTML(renderLLMSTxt(h.Registry))
	if err != nil {
		http.Error(w, "could not render help", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(body)
}

func renderLLMSTxt(r *Registry) string {
	return llmsStatic() + "\n" + llmsTemplateDoc(r)
}

var llmsPage *template.Template

func init() {
	llmsPage = template.Must(template.New("llms").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>{{.Title}}</title></head><body><h1>{{.Title}}</h1>{{range .Doc}}{{if .Method}}<h2>{{.Text}}</h2>{{else if .Section}}<h3>{{.Text}}</h3>{{else}}<div>{{.Text}}</div>{{end}}{{end}}</body></html>`))
}

// ? Render the generated reference's headings and text without the native Markdown engine or stylesheet.
func renderLLMSHTML(doc string) ([]byte, error) {
	var out bytes.Buffer
	err := llmsPage.Execute(&out, struct {
		Title string
		Doc   []llmsLine
	}{extractLLMSTitle(doc), llmsMarkdownParser(doc)})
	return out.Bytes(), err
}

type llmsLine struct {
	Text            string
	Method, Section bool
}

func llmsMarkdownParser(doc string) []llmsLine {
	lines := strings.Split(doc, "\n")
	heading := func(s string) (string, bool, bool) {
		switch {
		case strings.HasPrefix(s, "### "):
			return strings.TrimPrefix(s, "### "), false, true
		case strings.HasPrefix(s, "## "):
			return strings.TrimPrefix(s, "## "), true, false
		default:
			return s, false, false
		}
	}
	out := make([]llmsLine, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(line, "# ") {
			continue
		}
		label, method, section := heading(line)
		out = append(out, llmsLine{label, method, section})
	}
	return out
}

func extractLLMSTitle(doc string) string {
	for _, line := range strings.Split(doc, "\n") {
		if title, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok && title != "" {
			return title
		}
	}
	return "Spot API"
}

func llmsStatic() string {
	return fmt.Sprintf("# Spot API\n\nControl WebSocket: `/api/control` (%s). Maximum message: %s.\n\nData WebSocket: `/api/data` (%s). Handshake timeout: %s.\n\nJSON reference: `/api/help`.\n", ControlProtocol, llmsBytes(maxControlBytes), BytesProtocol, llmsDuration(dataHandshakeTimeout))
}

func llmsTemplateDoc(r *Registry) string {
	names := make([]string, 0, len(r.methods))
	for name := range r.methods {
		names = append(names, name)
	}
	slices.Sort(names)
	var out strings.Builder
	for _, name := range names {
		d := r.methods[name]
		fmt.Fprintf(&out, "## %s\n\n%s\n\n", name, d.Description)
		input := d.Input
		if len(input) == 0 {
			input = d.Args
		}
		for _, part := range []struct {
			name   string
			schema json.RawMessage
		}{{"Arguments", input}, {"Result", d.Output}} {
			fmt.Fprintf(&out, "### %s\n\n%s\n", part.name, (&llmsFieldSet{}).render(part.schema))
		}
		for _, note := range d.ValidationNotes {
			fmt.Fprintf(&out, "- %s\n", note)
		}
		out.WriteString("\n")
	}
	return out.String()
}

func llmsBytes(n int) string {
	for _, unit := range []struct {
		size int
		name string
	}{{1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if n >= unit.size && n%unit.size == 0 {
			return fmt.Sprintf("%d %s", n/unit.size, unit.name)
		}
	}
	return fmt.Sprintf("%d bytes", n)
}

func llmsDuration(d time.Duration) string { return d.String() }
