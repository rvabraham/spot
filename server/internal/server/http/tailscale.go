package http

import (
	"context"
	"errors"

	"github.com/rvabraham/spot/server/internal/server"
)

func (s *SessionControl) SetTailscaleController(controller server.TailscaleController) {
	s.mu.Lock()
	s.tailscale = controller
	s.mu.Unlock()
	controller.SetTailscaleStatusListener(func(status server.ServerTailscaleStatus) {
		_, _ = s.events.Publish("tailscale_status_changed", status)
	})
}

func (s *SessionControl) addTailscaleMethods(methods map[string]Method) {
	methods["server.tailscale.enable"] = withTailscale(s, func(c server.TailscaleController, ctx context.Context, input server.ServerTailscaleEnableInput) (server.ServerTailscaleStatus, error) {
		return c.TailscaleEnable(ctx, input)
	})
	methods["server.tailscale.disable"] = withTailscale(s, func(c server.TailscaleController, ctx context.Context, _ server.ServerTailscaleDisableInput) (server.ServerTailscaleStatus, error) {
		return c.TailscaleDisable(ctx)
	})
	methods["server.tailscale.login"] = withTailscale(s, func(c server.TailscaleController, ctx context.Context, _ server.ServerTailscaleLoginInput) (server.ServerTailscaleStatus, error) {
		return c.TailscaleLogin(ctx)
	})
	methods["server.tailscale.logout"] = withTailscale(s, func(c server.TailscaleController, ctx context.Context, _ server.ServerTailscaleLogoutInput) (server.ServerTailscaleStatus, error) {
		return c.TailscaleLogout(ctx)
	})
	methods["server.tailscale.rename"] = withTailscale(s, func(c server.TailscaleController, ctx context.Context, input server.ServerTailscaleRenameInput) (server.ServerTailscaleStatus, error) {
		return c.TailscaleRename(ctx, input.Hostname)
	})
}

func withTailscale[I any](s *SessionControl, run func(server.TailscaleController, context.Context, I) (server.ServerTailscaleStatus, error)) Method {
	return decodeMethod(func(ctx context.Context, input I) (any, error) {
		s.mu.RLock()
		controller := s.tailscale
		s.mu.RUnlock()
		if controller == nil {
			switch any(input).(type) {
			case server.ServerTailscaleDisableInput, server.ServerTailscaleLogoutInput:
				return map[string]any{"tailscale": map[string]any{"state": "disabled", "allow_tailnet_members": false}}, nil
			}
			return nil, errors.New("not_supported: tailscale is unavailable")
		}
		if !isLocalControl(ctx) {
			return nil, errors.New("forbidden: local control is required")
		}
		status, err := run(controller, ctx, input)
		return server.ServerTailscaleEnableOutput{Tailscale: status}, err
	})
}
