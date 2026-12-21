package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The fixture represents client IDs as strings.
type ClientNotFoundError struct{ ClientID string }

func (e *ClientNotFoundError) Error() string { return fmt.Sprintf("client %s not found", e.ClientID) }

func (*ClientNotFoundError) ErrorCode() apitypes.ErrorCode { return "not_found" }

type StreamClientInfo struct {
	Kind     string `json:"kind,omitempty"`
	Platform string `json:"platform,omitempty"`
	Name     string `json:"name,omitempty"`
	Version  string `json:"version,omitempty"`
	Label    string `json:"label,omitempty"`
}

// ? Peer and Tailscale claims are not populated by the clean transport.
type ClientIdentity struct {
	Kind      string `json:"kind"`
	Transport string `json:"transport"`
	Display   string `json:"display"`
}

type ClientView struct {
	ClientID        string               `json:"client_id"`
	Info            StreamClientInfo     `json:"info"`
	Principal       ClientIdentity       `json:"principal"`
	ConnectedAt     time.Time            `json:"connected_at"`
	ConnectionState string               `json:"connection_state"`
	SessionIDs      []apitypes.SessionID `json:"session_ids"`
}

type ClientListInput struct {
	SessionID apitypes.SessionID `json:"session_id"`
	Kinds     []string           `json:"kinds"`
}

type ClientListOutput struct {
	Clients []ClientView `json:"clients"`
}

type ClientInspectInput struct {
	ClientID string `json:"client_id"`
}

type ClientInspectOutput struct {
	Client  ClientView        `json:"client"`
	Actions []json.RawMessage `json:"actions"`
}

func (s *Server) registerClientDirectory() {
	s.router.methods["client.list"] = apiMethod{handler: typedHandler(s.serveClientList)}
	s.router.methods["client.inspect"] = apiMethod{handler: typedHandler(s.serveClientInspect)}
}

func (s *Server) clientStreams() []*Stream { return s.streams.snapshot() }

func (s *Server) serveClientList(_ context.Context, in ClientListInput) (ClientListOutput, error) {
	out := ClientListOutput{Clients: []ClientView{}}
	for _, stream := range s.clientStreams() {
		view := stream.clientView()
		if !in.SessionID.IsZero() && !slices.Contains(view.SessionIDs, in.SessionID) {
			continue
		}
		if len(in.Kinds) != 0 {
			kind := view.Info.Kind
			switch kind {
			case "":
				continue
			case "app", "cli", "script", "other":
			default:
				kind = "other"
			}
			if !slices.Contains(in.Kinds, kind) {
				continue
			}
		}
		out.Clients = append(out.Clients, view)
	}
	return out, nil
}

func (s *Server) serveClientInspect(_ context.Context, in ClientInspectInput) (ClientInspectOutput, error) {
	if !validClientID(in.ClientID) {
		return ClientInspectOutput{}, errors.New("bad_request: invalid client_id")
	}
	stream := s.streams.lookup(in.ClientID)
	if stream == nil {
		return ClientInspectOutput{}, &ClientNotFoundError{ClientID: in.ClientID}
	}
	return ClientInspectOutput{Client: stream.clientView(), Actions: stream.declaredActions()}, nil
}

func (s *Stream) declaredActions() []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	actions := make([]clientActionDescription, 0, len(s.actions))
	for _, action := range s.actions {
		actions = append(actions, action)
	}
	slices.SortFunc(actions, func(a, b clientActionDescription) int { return strings.Compare(a.Name, b.Name) })
	out := make([]json.RawMessage, 0, len(actions))
	for _, action := range actions {
		data, err := json.Marshal(action)
		if err == nil {
			out = append(out, data)
		}
	}
	return out
}

func validClientID(id string) bool {
	raw, ok := strings.CutPrefix(id, "client:")
	if !ok || len(raw) != 36 || raw[8] != '-' || raw[13] != '-' || raw[18] != '-' || raw[23] != '-' {
		return false
	}
	var uuid [16]byte
	n, err := hex.Decode(uuid[:], []byte(strings.ReplaceAll(raw, "-", "")))
	return err == nil && n == len(uuid)
}

func (s *Stream) clientView() ClientView {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := ClientView{ClientID: s.principal.ClientID, Info: s.principal.Info, Principal: s.principal.Identity,
		ConnectedAt: s.connectedAt, ConnectionState: "connected", SessionIDs: []apitypes.SessionID{}}
	view.Info.Label = s.label
	if s.suspended {
		view.ConnectionState = "suspended"
	}
	for id, entry := range s.attached {
		if entry.session != nil {
			view.SessionIDs = append(view.SessionIDs, id)
		}
	}
	slices.SortFunc(view.SessionIDs, func(a, b apitypes.SessionID) int { return strings.Compare(a.String(), b.String()) })
	return view
}
