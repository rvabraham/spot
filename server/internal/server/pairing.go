package server

import (
	"context"
	"errors"
	"time"
)

type ServerPairingDevice struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	PairedAt  time.Time `json:"paired_at"`
	Connected bool      `json:"connected"`
}
type ServerPairingRequest struct {
	DeviceID    string    `json:"device_id"`
	Name        string    `json:"name"`
	Code        string    `json:"code"`
	RequestedAt time.Time `json:"requested_at"`
}
type ServerPairingStatus struct {
	State     string                `json:"state"`
	Error     string                `json:"error,omitempty"`
	OpenUntil time.Time             `json:"open_until,omitzero"`
	Request   ServerPairingRequest  `json:"request,omitzero"`
	Devices   []ServerPairingDevice `json:"devices,omitempty"`
}

type PairingController interface {
	PairingStatus() ServerPairingStatus
	PairingOpen(context.Context, string) (ServerPairingOpenOutput, error)
	PairingClose(context.Context) (ServerPairingStatus, error)
	PairingConfirm(context.Context, string) (ServerPairingStatus, error)
	PairingReject(context.Context, string) (ServerPairingStatus, error)
	PairingRemove(context.Context, string) (ServerPairingStatus, error)
}

type ServerPairingOpenInput struct {
	Name string `json:"name"`
}
type ServerPairingOpenOutput struct {
	Pairing ServerPairingStatus `json:"pairing"`
	Link    string              `json:"link"`
}

type ServerPairingCloseInput struct{}
type ServerPairingCloseOutput struct {
	Pairing ServerPairingStatus `json:"pairing"`
}

type ServerPairingConfirmInput struct {
	DeviceID string `json:"device_id"`
}
type ServerPairingConfirmOutput struct {
	Pairing ServerPairingStatus `json:"pairing"`
}

type ServerPairingRejectInput struct {
	DeviceID string `json:"device_id"`
}
type ServerPairingRejectOutput struct {
	Pairing ServerPairingStatus `json:"pairing"`
}

type ServerPairingRemoveInput struct {
	DeviceID string `json:"device_id"`
}
type ServerPairingRemoveOutput struct {
	Pairing ServerPairingStatus `json:"pairing"`
}

func (s *Server) SetPairingController(controller PairingController) {
	s.controllerMu.Lock()
	s.pairing = controller
	s.controllerMu.Unlock()
}
func (s *Server) pairingController() PairingController {
	s.controllerMu.RLock()
	defer s.controllerMu.RUnlock()
	return s.pairing
}
func (s *Server) registerPairing() {
	s.router.methods["server.pairing.open"] = apiMethod{local: true, handler: typedHandler(s.serverPairingOpen)}
	s.router.methods["server.pairing.close"] = apiMethod{local: true, handler: typedHandler(s.serverPairingClose)}
	s.router.methods["server.pairing.confirm"] = apiMethod{local: true, handler: typedHandler(s.serverPairingConfirm)}
	s.router.methods["server.pairing.reject"] = apiMethod{local: true, handler: typedHandler(s.serverPairingReject)}
	s.router.methods["server.pairing.remove"] = apiMethod{local: true, handler: typedHandler(s.serverPairingRemove)}
}

func (s *Server) serverPairingOpen(ctx context.Context, in ServerPairingOpenInput) (ServerPairingOpenOutput, error) {
	controller := s.pairingController()
	if controller == nil {
		return ServerPairingOpenOutput{}, errors.New("not_supported: pairing is unavailable")
	}
	return controller.PairingOpen(ctx, in.Name)
}

func (s *Server) serverPairingClose(ctx context.Context, _ ServerPairingCloseInput) (ServerPairingCloseOutput, error) {
	controller := s.pairingController()
	if controller == nil {
		return ServerPairingCloseOutput{}, errors.New("not_supported: pairing is unavailable")
	}
	status, err := controller.PairingClose(ctx)
	if err != nil {
		return ServerPairingCloseOutput{}, err
	}
	return ServerPairingCloseOutput{Pairing: status}, nil
}

func (s *Server) serverPairingConfirm(ctx context.Context, in ServerPairingConfirmInput) (ServerPairingConfirmOutput, error) {
	controller := s.pairingController()
	if controller == nil {
		return ServerPairingConfirmOutput{}, errors.New("not_supported: pairing is unavailable")
	}
	status, err := controller.PairingConfirm(ctx, in.DeviceID)
	if err != nil {
		return ServerPairingConfirmOutput{}, err
	}
	return ServerPairingConfirmOutput{Pairing: status}, nil
}

func (s *Server) serverPairingReject(ctx context.Context, in ServerPairingRejectInput) (ServerPairingRejectOutput, error) {
	controller := s.pairingController()
	if controller == nil {
		return ServerPairingRejectOutput{}, errors.New("not_supported: pairing is unavailable")
	}
	status, err := controller.PairingReject(ctx, in.DeviceID)
	if err != nil {
		return ServerPairingRejectOutput{}, err
	}
	return ServerPairingRejectOutput{Pairing: status}, nil
}

func (s *Server) serverPairingRemove(ctx context.Context, in ServerPairingRemoveInput) (ServerPairingRemoveOutput, error) {
	controller := s.pairingController()
	if controller == nil {
		return ServerPairingRemoveOutput{}, errors.New("not_supported: pairing is unavailable")
	}
	status, err := controller.PairingRemove(ctx, in.DeviceID)
	if err != nil {
		return ServerPairingRemoveOutput{}, err
	}
	return ServerPairingRemoveOutput{Pairing: status}, nil
}
