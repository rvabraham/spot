package http

import (
	"context"
	"errors"

	"github.com/rvabraham/spot/server/internal/server"
)

func (s *SessionControl) SetPairingController(controller server.PairingController) {
	s.mu.Lock()
	s.pairing = controller
	s.mu.Unlock()
}

func (s *SessionControl) addPairingMethods(methods map[string]Method) {
	methods["server.pairing.open"] = withPairing(s, func(c server.PairingController, ctx context.Context, in server.ServerPairingOpenInput) (any, error) {
		return c.PairingOpen(ctx, in.Name)
	})
	methods["server.pairing.close"] = withPairing(s, func(c server.PairingController, ctx context.Context, _ server.ServerPairingCloseInput) (any, error) {
		status, err := c.PairingClose(ctx)
		return server.ServerPairingCloseOutput{Pairing: status}, err
	})
	methods["server.pairing.confirm"] = withPairing(s, func(c server.PairingController, ctx context.Context, in server.ServerPairingConfirmInput) (any, error) {
		status, err := c.PairingConfirm(ctx, in.DeviceID)
		return server.ServerPairingConfirmOutput{Pairing: status}, err
	})
	methods["server.pairing.reject"] = withPairing(s, func(c server.PairingController, ctx context.Context, in server.ServerPairingRejectInput) (any, error) {
		status, err := c.PairingReject(ctx, in.DeviceID)
		return server.ServerPairingRejectOutput{Pairing: status}, err
	})
	methods["server.pairing.remove"] = withPairing(s, func(c server.PairingController, ctx context.Context, in server.ServerPairingRemoveInput) (any, error) {
		status, err := c.PairingRemove(ctx, in.DeviceID)
		return server.ServerPairingRemoveOutput{Pairing: status}, err
	})
}

func withPairing[T any](s *SessionControl, run func(server.PairingController, context.Context, T) (any, error)) Method {
	return decodeMethod(func(ctx context.Context, in T) (any, error) {
		if !isLocalControl(ctx) {
			return nil, errors.New("forbidden: local control is required")
		}
		s.mu.RLock()
		c := s.pairing
		s.mu.RUnlock()
		if c == nil {
			return nil, errors.New("not_supported: pairing is unavailable")
		}
		return run(c, ctx, in)
	})
}
