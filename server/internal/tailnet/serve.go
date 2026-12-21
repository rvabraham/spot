package tailnet

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"time"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"tailscale.com/client/local"
	"tailscale.com/tsnet"
)

func (c *Controller) serve(ctx context.Context, ts *tsnet.Server, client *local.Client, allowMembers bool) (*http.Server, error) {
	ln, err := ts.Listen("tcp", ":443")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer, err := client.WhoIs(r.Context(), r.RemoteAddr)
			if err != nil || peer.Node == nil || peer.UserProfile == nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if !allowMembers {
				st, err := client.StatusWithoutPeers(r.Context())
				if err != nil || st.Self == nil || (st.Self.Tags != nil && st.Self.Tags.Len() > 0) || !admitPeer(st.Self.UserID, peer.Node.User, peer.Node.IsTagged(), false) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
			}
			display := peer.UserProfile.LoginName
			if peer.Node.IsTagged() {
				display = peer.Node.Name
			}
			c.handler.ServeHTTP(w, r.WithContext(control.SetTailnetPrincipal(r.Context(), display)))
		}),
	}
	go func() {
		if err := srv.Serve(tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: client.GetCertificate})); err != nil && err != http.ErrServerClosed {
			c.logger.Warn("Tailscale listener stopped", "error", err)
		}
	}()
	return srv, nil
}
