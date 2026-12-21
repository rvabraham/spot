package cli

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	control "github.com/rvabraham/spot/server/internal/server/http"
)

// ? The adapter uses the fixture control connection and expects serial use.
type eventStream struct {
	client   *control.ControlClient
	sessions map[string]struct{}
	all      bool
}

func (s *eventStream) AddSession(id string) {
	if s.sessions == nil {
		s.sessions = make(map[string]struct{})
	}
	s.sessions[id] = struct{}{}
}

func (s *eventStream) RemoveSession(id string) { delete(s.sessions, id) }
func (s *eventStream) Sessions() []string      { return slices.Sorted(maps.Keys(s.sessions)) }
func (s *eventStream) AllSessions() bool       { return s.all }

func (s *eventStream) Attach(ctx context.Context, id string) error {
	body, _ := json.Marshal(map[string]string{"session_id": id})
	_, err := s.client.Call(ctx, "session.attach", body)
	if err == nil {
		s.AddSession(id)
	}
	return err
}

func (s *eventStream) Detach(ctx context.Context, id string) error {
	body, _ := json.Marshal(map[string]string{"session_id": id})
	_, err := s.client.Call(ctx, "session.detach", body)
	if err == nil {
		s.RemoveSession(id)
	}
	return err
}

type scriptEventStream struct{ *eventStream }

func (s scriptEventStream) AddSession(id string)    { s.eventStream.AddSession(id) }
func (s scriptEventStream) RemoveSession(id string) { s.eventStream.RemoveSession(id) }
func (s scriptEventStream) Sessions() []string      { return s.eventStream.Sessions() }
func (s scriptEventStream) AllSessions() bool       { return s.eventStream.AllSessions() }
func (s scriptEventStream) Attach(ctx context.Context, id string) error {
	return s.eventStream.Attach(ctx, id)
}
func (s scriptEventStream) Detach(ctx context.Context, id string) error {
	return s.eventStream.Detach(ctx, id)
}

func (s scriptEventStream) Next(ctx context.Context) (streamEvent, error) {
	ev, err := s.client.ReadEvent(ctx)
	if err != nil {
		return streamEvent{}, classifyEventStreamError(err)
	}
	return decodeStreamEvent(ev)
}
