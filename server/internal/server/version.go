package server

import (
	"context"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/rvabraham/spot/server/internal/buildversion"
)

type VersionInput struct{}

type VersionOutput struct {
	RexVersion     string     `json:"rex_version"`
	Platform       string     `json:"platform"`
	Commit         string     `json:"commit,omitempty"`
	BuiltAt        *time.Time `json:"built_at,omitempty"`
	Dirty          bool       `json:"dirty"`
	APIRevision    uint32     `json:"api_revision,omitempty"`
	APIMinRevision uint32     `json:"api_min_revision,omitempty"`
}

// ? Read fixture build metadata instead of the original release's build constants.
func (s *Server) serverVersion(_ context.Context, _ VersionInput) (VersionOutput, error) {
	out := VersionOutput{
		RexVersion: buildversion.Or("fixture"), Platform: runtime.GOOS + "_" + runtime.GOARCH,
		APIRevision: s.revision, APIMinRevision: s.minRevision,
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return out, nil
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			out.Commit = setting.Value
		case "vcs.time":
			if t, err := time.Parse(time.RFC3339, setting.Value); err == nil {
				out.BuiltAt = &t
			}
		case "vcs.modified":
			out.Dirty = setting.Value == "true"
		}
	}
	return out, nil
}

func (s *Server) registerVersion() {
	s.router.methods["server.version"] = apiMethod{handler: typedHandler(s.serverVersion)}
}
