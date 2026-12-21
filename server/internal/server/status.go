package server

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"time"

	"github.com/rvabraham/spot/server/internal/buildversion"
)

type RuntimeInfo struct {
	PID        int
	InstanceID string
	HostID     string
	StartedAt  time.Time
	ExitEmpty  bool
	Account    string
	Listeners  []ListenerStatus
}

// ? Fixture transport and admission are strings instead of SDK enum types.
type ListenerStatus struct {
	Endpoint  string   `json:"endpoint"`
	Addresses []string `json:"addresses,omitempty"`
	Transport string   `json:"transport"`
	Admission string   `json:"admission,omitempty"`
	Primary   bool     `json:"primary,omitempty"`
}

type ServerStatusInput struct{}

type ServerStatusOutput struct {
	PID            int                    `json:"pid"`
	InstanceID     string                 `json:"instance_id"`
	HostID         string                 `json:"host_id,omitempty"`
	StartedAt      time.Time              `json:"started_at"`
	ExitEmpty      bool                   `json:"exit_empty"`
	SessionCount   int                    `json:"session_count"`
	RexVersion     string                 `json:"rex_version"`
	APIRevision    uint32                 `json:"api_revision,omitempty"`
	APIMinRevision uint32                 `json:"api_min_revision,omitempty"`
	Config         ConfigStatus           `json:"config"`
	Listeners      []ListenerStatus       `json:"listeners,omitempty"`
	Pairing        *ServerPairingStatus   `json:"pairing,omitempty"`
	Tailscale      *ServerTailscaleStatus `json:"tailscale,omitempty"`
}

type ConfigStatus struct {
	Generation uint64 `json:"generation"`
	Hash       string `json:"hash"`
}

func (s *Server) SetRuntimeInfo(info RuntimeInfo) {
	info = normalizeRuntimeInfo(info)
	s.statusMu.Lock()
	s.runtime = info
	s.statusMu.Unlock()
}

func (s *Server) RuntimeInfo() RuntimeInfo {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	return s.runtime
}

func normalizeRuntimeInfo(info RuntimeInfo) RuntimeInfo {
	if info.PID < 1 {
		info.PID = os.Getpid()
	}
	if info.InstanceID == "" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			panic(err)
		}
		id[6] = id[6]&0x0f | 0x40
		id[8] = id[8]&0x3f | 0x80
		info.InstanceID = fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	}
	if info.StartedAt.IsZero() {
		info.StartedAt = time.Now().UTC()
	}
	return info
}

func (s *Server) serverStatus(ctx context.Context, _ ServerStatusInput) (ServerStatusOutput, error) {
	count := 0
	if s.sessions != nil {
		count = s.sessions.Count()
	}
	return s.serverStatusWithSessionCount(ctx, count), nil
}

func (s *Server) serverStatusWithSessionCount(_ context.Context, count int) ServerStatusOutput {
	info := s.RuntimeInfo()
	out := ServerStatusOutput{
		PID: info.PID, InstanceID: info.InstanceID, HostID: info.HostID,
		StartedAt: info.StartedAt, ExitEmpty: info.ExitEmpty, SessionCount: count,
		APIRevision: s.revision, APIMinRevision: s.minRevision, Listeners: info.Listeners,
		Config: s.configStatus(), RexVersion: buildversion.Or("fixture"),
	}
	if controller := s.pairingController(); controller != nil {
		status := controller.PairingStatus()
		out.Pairing = &status
	}
	if controller := s.tailscaleController(); controller != nil {
		status := controller.TailscaleStatus()
		out.Tailscale = &status
	}
	return out
}

func (s *Server) registerStatus() {
	s.router.methods["server.status"] = apiMethod{handler: typedHandler(s.serverStatus)}
}
