package http

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/internal/server"
	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type attachAllArgs struct {
	EventScope string `json:"event_scope"`
}

func (s *SessionControl) attachAll(ctx context.Context, args attachAllArgs) (any, error) {
	if args.EventScope != "session" && args.EventScope != "all" {
		return nil, errors.New("bad_request: invalid event_scope")
	}
	scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
	if scope == nil {
		return nil, errors.New("control connection required")
	}
	scope.startEvents()
	scope.eventScope = args.EventScope
	return s.list(ctx, struct{}{})
}

type bootstrapArgs struct {
	attachAllArgs
	Preferred   apitypes.SessionID     `json:"preferred_session_id"`
	IDs         *[]apitypes.SessionID  `json:"attach_session_ids"`
	DataTickets []bootstrapDataRequest `json:"data_tickets"`
}

type bootstrapDataRequest struct {
	Creator     string `json:"creator_name"`
	Ref         string `json:"data_ref_id"`
	Subprotocol string `json:"subprotocol"`
}

type bootstrapDataTicket struct {
	blockTarget
	fileTicketResult
	Ref         string `json:"data_ref_id"`
	Subprotocol string `json:"subprotocol,omitempty"`
}

type bootstrapAttachment struct {
	Session sessionSummary    `json:"session"`
	View    sessionViewResult `json:"view"`
}

func (s *SessionControl) bootstrap(ctx context.Context, args bootstrapArgs) (any, error) {
	if len(args.DataTickets) > 8 {
		return nil, errors.New("bad_request: at most eight data ticket requests")
	}
	for _, request := range args.DataTickets {
		if request.Creator == "" || !blockDataRef.MatchString(request.Ref) {
			return nil, errors.New("bad_request: creator_name and valid data_ref_id are required")
		}
	}
	all, err := s.attachAll(ctx, args.attachAllArgs)
	if err != nil {
		return nil, err
	}
	scope := ctx.Value(connectionKey{}).(*connectionScope)
	result := struct {
		ClientID    string                `json:"client_id"`
		Status      any                   `json:"server_status"`
		All         any                   `json:"attach_all"`
		Selected    *bootstrapAttachment  `json:"selected_session"`
		Attached    []bootstrapAttachment `json:"attached_sessions,omitempty"`
		DataTickets []bootstrapDataTicket `json:"data_tickets,omitempty"`
	}{ClientID: scope.id, Status: s.fixtureStatus(ctx), All: all}
	s.mu.RLock()
	sessions := slices.Clone(s.sessions)
	s.mu.RUnlock()
	attach := func(sess *session.Session) (bootstrapAttachment, bool) {
		out, err := scope.attach(sess)
		if err != nil {
			return bootstrapAttachment{}, false
		}
		result.DataTickets = append(result.DataTickets, scope.bootstrapTickets(sess, out.View, args.DataTickets)...)
		return bootstrapAttachment{sessionSummary{out.View.ID, out.View.Label}, out.View}, true
	}
	if args.IDs != nil {
		seen := make(map[apitypes.SessionID]bool)
		for _, id := range *args.IDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			if i := slices.IndexFunc(sessions, func(sess *session.Session) bool { return sess.ID() == id }); i >= 0 {
				if item, ok := attach(sessions[i]); ok {
					result.Attached = append(result.Attached, item)
				}
			}
		}
	} else {
		if i := slices.IndexFunc(sessions, func(sess *session.Session) bool { return sess.ID() == args.Preferred }); i > 0 {
			preferred := sessions[i]
			copy(sessions[1:i+1], sessions[:i])
			sessions[0] = preferred
		}
		for _, sess := range sessions {
			if item, ok := attach(sess); ok {
				result.Selected = &item
				break
			}
		}
	}
	return result, nil
}

func (c *connectionScope) bootstrapTickets(sess *session.Session, view sessionViewResult, requests []bootstrapDataRequest) []bootstrapDataTicket {
	if len(requests) == 0 {
		return nil
	}
	var tickets []bootstrapDataTicket
	for _, window := range view.Windows {
		for _, layer := range window.Layers {
			for _, block := range layer.Blocks {
				for _, request := range requests {
					if request.Creator != block.Creator {
						continue
					}
					result, err := c.issueBlockData(sess, block.ID, request.Ref, request.Subprotocol)
					if err == nil {
						tickets = append(tickets, bootstrapDataTicket{blockTarget{sessionTarget{sess.ID()}, block.ID}, result, request.Ref, request.Subprotocol})
					}
					break
				}
			}
		}
	}
	return tickets
}

func (c *connectionScope) receives(ev server.Event) bool {
	if ev.Kind == "keymap_changed" {
		return true
	}
	if ev.Kind == "block_creators_changed" {
		return c.apiRevision == PreviewRevision && c.eventScope != ""
	}
	if ev.Kind == "session_event" {
		var target struct {
			sessionTarget
			Event struct {
				Type string `json:"type"`
			} `json:"event"`
		}
		if json.Unmarshal(ev.Payload, &target) != nil {
			return false
		}
		return c.attached[target.SessionID] != nil || c.eventScope == "all" ||
			(c.eventScope == "session" && target.Event.Type != "block_event")
	}
	if strings.HasPrefix(ev.Kind, "client_") {
		return c.eventScope == "all"
	}
	return c.eventScope != ""
}

func (s *SessionControl) publishSessionEvent(id apitypes.SessionID, event apitypes.SessionEventPayload) {
	var kind string
	payload := map[string]any{}
	switch v := event.(type) {
	case apitypes.ActiveWindowChanged:
		kind = "active_window_changed"
		payload["window_id"] = v.WindowID
	case apitypes.SessionLabelChanged:
		kind = "session_label_changed"
		payload["label"] = v.Label
	case apitypes.SessionViewChanged:
		kind = "session_view_changed"
		payload["revision"] = v.Revision
	case apitypes.BlockAvailabilityChanged:
		kind = "block_availability_changed"
		payload["block_id"] = v.BlockID
		if v.Availability != nil {
			payload["availability"] = v.Availability
		}
	case apitypes.WindowClosed:
		kind = "window_closed"
		payload["window_id"] = v.WindowID
	case apitypes.BlockClosed:
		kind = "block_closed"
		payload["block_id"] = v.BlockID
	case apitypes.BlockEvent:
		kind = "block_event"
		payload["block_id"], payload["creator_name"] = v.BlockID, v.Creator
		payload["name"], payload["payload"] = v.Kind, v.Payload
	case apitypes.BlockOwnerChanged:
		kind = "block_owner_changed"
		payload["block_id"], payload["owner"] = v.BlockID, nil
		if v.Owner != "" {
			payload["owner"] = v.Owner
		}
	case apitypes.WindowCreated:
		kind = "window_created"
		payload["window_id"], payload["label"] = v.WindowID, v.Label
	case apitypes.WindowLabelChanged:
		kind = "window_label_changed"
		payload["window_id"], payload["label"] = v.WindowID, v.Label
	default:
		return
	}
	_, _ = s.events.Publish("session_event", map[string]any{"session_id": id, "event": map[string]any{"type": kind, "payload": payload}})
}

func (s *SessionControl) publishSessionClientConnection(id apitypes.SessionID, client, state string) {
	_, _ = s.events.Publish("session_event", map[string]any{"session_id": id, "event": map[string]any{
		"type": "client_connection_changed", "payload": map[string]string{"client_id": client, "connection_state": state},
	}})
}
