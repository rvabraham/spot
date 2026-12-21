package server

import (
	"context"
	"maps"
	"slices"
)

type privacyBackend struct {
	preflight       func(context.Context) (map[string]string, error)
	responsiblePath func() (string, error)
}

type ServerApplePrivacyStatusInput struct{}

type PrivacyServiceStatus struct {
	Service string `json:"service"`
	Status  string `json:"status"`
}

type ServerApplePrivacyStatusOutput struct {
	Services        []PrivacyServiceStatus `json:"services"`
	ResponsiblePath string                 `json:"responsible_path,omitempty"`
}

func (s *Server) registerPrivacyStatus() {
	s.router.methods["server.apple.privacy_status"] = apiMethod{local: true, handler: typedHandler(s.serverApplePrivacyStatus)}
}

// ? The fixture has no native TCC provider; the backend supplies service names.
func (s *Server) serverApplePrivacyStatus(ctx context.Context, _ ServerApplePrivacyStatusInput) (ServerApplePrivacyStatusOutput, error) {
	out := ServerApplePrivacyStatusOutput{Services: []PrivacyServiceStatus{}}
	if s.privacy.preflight != nil {
		statuses, err := s.privacy.preflight(ctx)
		if err != nil {
			return out, err
		}
		for _, name := range slices.Sorted(maps.Keys(statuses)) {
			out.Services = append(out.Services, PrivacyServiceStatus{Service: name, Status: statuses[name]})
		}
	}
	if s.privacy.responsiblePath != nil {
		out.ResponsiblePath, _ = s.privacy.responsiblePath()
	}
	return out, nil
}

func ApplePrivacyStatus(ctx context.Context, in ServerApplePrivacyStatusInput) (ServerApplePrivacyStatusOutput, error) {
	return (&Server{}).serverApplePrivacyStatus(ctx, in)
}
