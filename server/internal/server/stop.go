package server

import (
	"context"
	"errors"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type StopInput struct {
	IfIdle bool `json:"if_idle"`
}

type StopController interface {
	Stop(context.Context, StopInput) error
}

type StopError struct {
	Code apitypes.ErrorCode
	Err  error
}

func (e *StopError) Error() string {
	return e.Err.Error()
}

func (e *StopError) Unwrap() error                 { return e.Err }
func (e *StopError) ErrorCode() apitypes.ErrorCode { return e.Code }

func (s *Server) SetStopController(stop StopController) {
	s.statusMu.Lock()
	s.stop = stop
	s.statusMu.Unlock()
}

func (s *Server) stopController() StopController {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	return s.stop
}

func (s *Server) serverStop(ctx context.Context, args StopInput) error {
	stop := s.stopController()
	if stop == nil {
		// ? Native unsupported error contains transport-specific detail.
		return &StopError{Code: "not_supported", Err: errors.New("no stop controller configured")}
	}
	return stop.Stop(ctx, args)
}

func (s *Server) registerStop() {
	s.router.methods["server.stop"] = apiMethod{handler: typedHandler(func(ctx context.Context, in StopInput) (struct{}, error) {
		return struct{}{}, s.serverStop(ctx, in)
	}), local: true}
}
