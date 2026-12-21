package server

import (
	"context"
	"errors"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type TailscaleError struct {
	Code apitypes.ErrorCode
	Err  error
}

func (e *TailscaleError) Error() string                 { return e.Err.Error() }
func (e *TailscaleError) Unwrap() error                 { return e.Err }
func (e *TailscaleError) ErrorCode() apitypes.ErrorCode { return e.Code }

type ServerTailscaleHTTPSStatus struct {
	State string `json:"state"`
	URL   string `json:"url,omitempty"`
}
type ServerTailscaleAccount struct {
	LoginName string `json:"login_name"`
}
type ServerTailscaleStatus struct {
	Error               string                     `json:"error,omitempty"`
	State               string                     `json:"state"`
	DNSName             string                     `json:"dns_name,omitempty"`
	AuthURL             string                     `json:"auth_url,omitempty"`
	Account             ServerTailscaleAccount     `json:"account,omitzero"`
	TailnetName         string                     `json:"tailnet_name,omitempty"`
	AllowTailnetMembers bool                       `json:"allow_tailnet_members"`
	Tags                []string                   `json:"tags,omitempty"`
	HTTPS               ServerTailscaleHTTPSStatus `json:"https,omitzero"`
	ControlURL          string                     `json:"control_url,omitempty"`
	Outbound            bool                       `json:"outbound,omitempty"`
}
type ServerTailscaleEnableInput struct {
	Hostname            string   `json:"hostname,omitempty"`
	AllowTailnetMembers bool     `json:"allow_tailnet_members"`
	AuthKey             string   `json:"auth_key,omitempty"`
	AdvertiseTags       []string `json:"advertise_tags,omitempty"`
	ControlURL          string   `json:"control_url,omitempty"`
	Outbound            bool     `json:"outbound,omitempty"`
}

type TailscaleController interface {
	TailscaleStatus() ServerTailscaleStatus
	TailscaleEnable(context.Context, ServerTailscaleEnableInput) (ServerTailscaleStatus, error)
	TailscaleDisable(context.Context) (ServerTailscaleStatus, error)
	TailscaleLogin(context.Context) (ServerTailscaleStatus, error)
	TailscaleLogout(context.Context) (ServerTailscaleStatus, error)
	TailscaleRename(context.Context, string) (ServerTailscaleStatus, error)
	SetTailscaleStatusListener(func(ServerTailscaleStatus))
}
type ServerTailscaleEnableOutput struct {
	Tailscale ServerTailscaleStatus `json:"tailscale"`
}

type ServerTailscaleDisableInput struct{}
type ServerTailscaleDisableOutput struct {
	Tailscale ServerTailscaleStatus `json:"tailscale"`
}

type ServerTailscaleLoginInput struct{}
type ServerTailscaleLoginOutput struct {
	Tailscale ServerTailscaleStatus `json:"tailscale"`
}

type ServerTailscaleLogoutInput struct{}
type ServerTailscaleLogoutOutput struct {
	Tailscale ServerTailscaleStatus `json:"tailscale"`
}

type ServerTailscaleRenameInput struct {
	Hostname string `json:"hostname"`
}
type ServerTailscaleRenameOutput struct {
	Tailscale ServerTailscaleStatus `json:"tailscale"`
}

type tailscaleStatusChanged struct {
	Type    string                `json:"type"`
	Payload ServerTailscaleStatus `json:"payload"`
}

// ? Listener lifetime is managed by the injected controller.
func (s *Server) SetTailscaleController(controller TailscaleController) {
	s.controllerMu.Lock()
	s.tailscale = controller
	s.controllerMu.Unlock()
	if controller != nil {
		controller.SetTailscaleStatusListener(func(status ServerTailscaleStatus) {
			s.emitEvent(tailscaleStatusChanged{Type: "tailscale_status_changed", Payload: status})
		})
	}
}
func (s *Server) tailscaleController() TailscaleController {
	s.controllerMu.RLock()
	defer s.controllerMu.RUnlock()
	return s.tailscale
}
func (s *Server) registerTailscale() {
	s.router.methods["server.tailscale.enable"] = apiMethod{local: true, handler: typedHandler(s.serverTailscaleEnable)}
	s.router.methods["server.tailscale.disable"] = apiMethod{local: true, handler: typedHandler(s.serverTailscaleDisable)}
	s.router.methods["server.tailscale.login"] = apiMethod{local: true, handler: typedHandler(s.serverTailscaleLogin)}
	s.router.methods["server.tailscale.logout"] = apiMethod{local: true, handler: typedHandler(s.serverTailscaleLogout)}
	s.router.methods["server.tailscale.rename"] = apiMethod{local: true, handler: typedHandler(s.serverTailscaleRename)}
}

func (s *Server) serverTailscaleEnable(ctx context.Context, in ServerTailscaleEnableInput) (ServerTailscaleEnableOutput, error) {
	controller := s.tailscaleController()
	if controller == nil {
		return ServerTailscaleEnableOutput{}, errors.New("not_supported: tailscale is unavailable")
	}
	status, err := controller.TailscaleEnable(ctx, in)
	if err != nil {
		return ServerTailscaleEnableOutput{}, err
	}
	return ServerTailscaleEnableOutput{Tailscale: status}, nil
}

func (s *Server) serverTailscaleDisable(ctx context.Context, _ ServerTailscaleDisableInput) (ServerTailscaleDisableOutput, error) {
	controller := s.tailscaleController()
	if controller == nil {
		return ServerTailscaleDisableOutput{}, errors.New("not_supported: tailscale is unavailable")
	}
	status, err := controller.TailscaleDisable(ctx)
	if err != nil {
		return ServerTailscaleDisableOutput{}, err
	}
	return ServerTailscaleDisableOutput{Tailscale: status}, nil
}

func (s *Server) serverTailscaleLogin(ctx context.Context, _ ServerTailscaleLoginInput) (ServerTailscaleLoginOutput, error) {
	controller := s.tailscaleController()
	if controller == nil {
		return ServerTailscaleLoginOutput{}, errors.New("not_supported: tailscale is unavailable")
	}
	status, err := controller.TailscaleLogin(ctx)
	if err != nil {
		return ServerTailscaleLoginOutput{}, err
	}
	return ServerTailscaleLoginOutput{Tailscale: status}, nil
}

func (s *Server) serverTailscaleLogout(ctx context.Context, _ ServerTailscaleLogoutInput) (ServerTailscaleLogoutOutput, error) {
	controller := s.tailscaleController()
	if controller == nil {
		return ServerTailscaleLogoutOutput{}, errors.New("not_supported: tailscale is unavailable")
	}
	status, err := controller.TailscaleLogout(ctx)
	if err != nil {
		return ServerTailscaleLogoutOutput{}, err
	}
	return ServerTailscaleLogoutOutput{Tailscale: status}, nil
}

func (s *Server) serverTailscaleRename(ctx context.Context, in ServerTailscaleRenameInput) (ServerTailscaleRenameOutput, error) {
	controller := s.tailscaleController()
	if controller == nil {
		return ServerTailscaleRenameOutput{}, errors.New("not_supported: tailscale is unavailable")
	}
	status, err := controller.TailscaleRename(ctx, in.Hostname)
	if err != nil {
		return ServerTailscaleRenameOutput{}, err
	}
	return ServerTailscaleRenameOutput{Tailscale: status}, nil
}
