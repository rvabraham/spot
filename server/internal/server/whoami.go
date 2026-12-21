package server

import (
	"context"
	"errors"
)

type streamPrincipalKey struct{}
type ServerWhoamiInput struct{}

type ServerWhoamiOutput struct {
	Principal ClientIdentity `json:"principal"`
	Account   string         `json:"account"`
}

func (s *Server) registerWhoami() {
	s.router.methods["server.whoami"] = apiMethod{handler: typedHandler(s.serverWhoami)}
}

// ? Only the fixture transport's principal claims are available.
func (s *Server) serverWhoami(ctx context.Context, _ ServerWhoamiInput) (ServerWhoamiOutput, error) {
	principal, ok := ctx.Value(streamPrincipalKey{}).(StreamPrincipal)
	if !ok {
		return ServerWhoamiOutput{}, errors.New("not_supported: no transport principal")
	}
	return ServerWhoamiOutput{Principal: principal.Identity, Account: s.RuntimeInfo().Account}, nil
}
