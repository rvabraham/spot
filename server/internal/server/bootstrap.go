package server

import (
	"context"
	"errors"
	"slices"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type BootstrapInput struct {
	SessionAttachAllInput
	PreferredSessionID apitypes.SessionID     `json:"preferred_session_id"`
	AttachSessionIDs   *[]apitypes.SessionID  `json:"attach_session_ids"`
	DataTickets        []BootstrapDataRequest `json:"data_tickets"`
}

type BootstrapDataRequest struct {
	CreatorName string `json:"creator_name"`
	DataRefID   string `json:"data_ref_id"`
	Subprotocol string `json:"subprotocol"`
}

type BootstrapDataTicket struct {
	SessionID   apitypes.SessionID `json:"session_id"`
	BlockID     apitypes.BlockID   `json:"block_id"`
	DataRefID   string             `json:"data_ref_id"`
	Subprotocol string             `json:"subprotocol,omitempty"`
	DataConnectOutput
}

type BootstrapAttachment struct {
	Session ListedSession  `json:"session"`
	View    session.Record `json:"view"`
}

type BootstrapOutput struct {
	ClientID         string                 `json:"client_id"`
	ServerStatus     ServerStatusOutput     `json:"server_status"`
	AttachAll        SessionAttachAllOutput `json:"attach_all"`
	SelectedSession  *BootstrapAttachment   `json:"selected_session"`
	AttachedSessions *[]BootstrapAttachment `json:"attached_sessions,omitempty"`
	DataTickets      []BootstrapDataTicket  `json:"data_tickets,omitempty"`
}

// ? The fixture tracks the first dispatched request, not native transport sequence numbers.
func (s *Stream) checkBootstrapFirst() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.requestSeen
	s.requestSeen = true
	return first
}

func (s *Stream) bootstrap(ctx context.Context, in BootstrapInput) (BootstrapOutput, error) {
	if err := validateBootstrapDataTickets(in.DataTickets); err != nil {
		return BootstrapOutput{}, err
	}
	all, err := s.attachAll(in.SessionAttachAllInput)
	if err != nil {
		return BootstrapOutput{}, err
	}
	out := BootstrapOutput{ClientID: s.principal.ClientID, AttachAll: all, ServerStatus: s.server.serverStatusWithSessionCount(ctx, len(all.Sessions))}
	if err := s.bootstrapAttach(ctx, in, &out); err != nil {
		return BootstrapOutput{}, err
	}
	return out, nil
}

func (s *Stream) bootstrapAttach(ctx context.Context, in BootstrapInput, out *BootstrapOutput) error {
	attach := func(listed ListedSession) (BootstrapAttachment, error) {
		a, err := s.attach(ctx, listed.SessionID)
		if err != nil {
			return BootstrapAttachment{}, err
		}
		out.DataTickets = append(out.DataTickets, s.bootstrapDataTickets(a.View, in.DataTickets)...)
		return BootstrapAttachment{Session: listed, View: publicSessionView(a.View)}, nil
	}
	available := out.AttachAll.Sessions
	if in.AttachSessionIDs == nil {
		if len(available) == 0 {
			return nil
		}
		idx := slices.IndexFunc(available, func(item ListedSession) bool { return item.SessionID == in.PreferredSessionID })
		selected := available[max(idx, 0)]
		item, err := attach(selected)
		if isSessionGone(err) {
			return &SessionNotFoundError{SessionID: selected.SessionID}
		}
		if err != nil {
			return err
		}
		out.SelectedSession = &item
		return nil
	}
	index := make(map[apitypes.SessionID]ListedSession, len(available))
	for _, listed := range available {
		index[listed.SessionID] = listed
	}
	attached := make([]BootstrapAttachment, 0)
	for _, id := range *in.AttachSessionIDs {
		listed, ok := index[id]
		if !ok {
			continue
		}
		delete(index, id)
		item, err := attach(listed)
		if isSessionGone(err) {
			continue
		}
		if err != nil {
			return err
		}
		attached = append(attached, item)
	}
	out.AttachedSessions = &attached
	return nil
}

func isSessionGone(err error) bool {
	var missing *SessionNotFoundError
	return errors.As(err, &missing) || errors.Is(err, session.ErrSessionClosing)
}

// ? Attachments are checked against the clean registry without native resume markers.
func (s *Stream) checkResumedAttachments() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entry := range s.attached {
		if entry.session == nil {
			continue
		}
		if current, ok := s.server.sessions.Lookup(id); !ok || current != entry.session {
			delete(s.attached, id)
		}
	}
}

func validateBootstrapDataTickets(requests []BootstrapDataRequest) error {
	if len(requests) > 8 {
		return errors.New("bad_request: at most eight data ticket requests")
	}
	for _, request := range requests {
		if request.CreatorName == "" || !dataRefPattern.MatchString(request.DataRefID) {
			return errors.New("bad_request: creator_name and valid data_ref_id are required")
		}
	}
	return nil
}

func (s *Stream) bootstrapDataTickets(view session.Record, requests []BootstrapDataRequest) []BootstrapDataTicket {
	var out []BootstrapDataTicket
	for _, block := range view.Blocks {
		for _, req := range requests {
			if req.CreatorName != block.CreatorName || req.Subprotocol != "" && req.Subprotocol != dataBytesProtocol {
				continue
			}
			ticket, err := s.dataConnect(DataConnectInput{SessionID: view.SessionID, BlockID: block.BlockID, DataRefID: req.DataRefID, Subprotocol: req.Subprotocol})
			if err == nil {
				out = append(out, BootstrapDataTicket{SessionID: view.SessionID, BlockID: block.BlockID, DataRefID: req.DataRefID, Subprotocol: req.Subprotocol, DataConnectOutput: ticket})
			}
			break
		}
	}
	return out
}

// ? The fixture exposes its record-shaped view, not the native layer geometry.
func publicSessionView(view session.Record) session.Record {
	view.Blocks = slices.Clone(view.Blocks)
	for i := range view.Blocks {
		view.Blocks[i].Options = nil
		view.Blocks[i].Snapshot = nil
	}
	return view
}
