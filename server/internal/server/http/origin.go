package http

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

type verifiedOriginKey struct{}
type dataLoggerKey struct{}

func (h Control) checkOrigin(w http.ResponseWriter, r *http.Request) bool {
	if err := h.verifyConfiguredOrigin(r); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return false
	}
	return true
}

func (h Control) verifyConfiguredOrigin(r *http.Request) error {
	patterns := h.OriginPatterns
	if h.FilterOrigins != nil && len(patterns) > 0 {
		patterns = h.FilterOrigins(patterns)
	}
	return verifyOrigin(r, patterns)
}

func (h Control) watchOrigin(r *http.Request) (context.Context, context.CancelFunc) {
	if h.FilterOrigins == nil || verifyOrigin(r, nil) == nil {
		return r.Context(), func() {}
	}
	ctx, cancel := context.WithCancel(r.Context())
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if h.verifyConfiguredOrigin(r) != nil {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}

// ? The clean policy allows non-browser requests, same-origin browsers, and explicitly configured origin patterns.
func verifyOrigin(r *http.Request, patterns []string) error {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return nil
	}
	if len(values) != 1 {
		return errors.New("multiple Origin headers")
	}
	origin, err := url.Parse(values[0])
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Hostname() == "" || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return errors.New("invalid WebSocket origin")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if origin.Scheme == scheme && strings.EqualFold(origin.Host, r.Host) {
		return nil
	}
	for _, pattern := range patterns {
		if matchOrigin(pattern, origin) {
			return nil
		}
	}
	return errors.New("WebSocket origin not allowed")
}

func matchOrigin(pattern string, origin *url.URL) bool {
	if strings.Contains(pattern, "://") {
		scheme, host, _ := strings.Cut(pattern, "://")
		if !strings.EqualFold(scheme, origin.Scheme) {
			return false
		}
		pattern = host
	}
	if isIPOrLocalhost(strings.Trim(origin.Hostname(), "[]")) {
		return strings.EqualFold(pattern, origin.Host)
	}
	ok, _ := path.Match(strings.ToLower(pattern), strings.ToLower(origin.Host))
	return ok
}

func isIPOrLocalhost(host string) bool {
	return net.ParseIP(host) != nil || strings.EqualFold(host, "localhost")
}
