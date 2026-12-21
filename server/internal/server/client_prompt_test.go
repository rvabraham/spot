package server

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestPromptFirstValidAnswerEndsOtherCalls(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s := NewConfig(Config{})
	defer s.Close()
	app := func(id string) *Stream {
		t.Helper()
		stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: id, Info: StreamClientInfo{Kind: "app"}})
		if err != nil {
			t.Fatal(err)
		}
		return stream
	}
	first, second := app("first"), app("second")
	type answer struct {
		result PromptResult
		err    error
	}
	result := make(chan answer, 1)
	go func() {
		out, err := first.Prompt(ctx, "choose", Prompt{Items: []PromptItem{{ID: "valid"}}})
		result <- answer{out, err}
	}()
	read := func(stream *Stream, kind string) string {
		t.Helper()
		ev, err := stream.nextEvent(ctx)
		if err != nil || ev.Kind != kind {
			t.Fatalf("event = %+v, %v; want %s", ev, err, kind)
		}
		var message struct {
			Payload struct {
				CallID string `json:"call_id"`
			}
		}
		if err = json.Unmarshal(ev.Payload, &message); err != nil || message.Payload.CallID == "" {
			t.Fatalf("event = %s, %v", ev.Payload, err)
		}
		return message.Payload.CallID
	}
	firstID, secondID := read(first, "client_prompt_requested"), read(second, "client_prompt_requested")
	reply := func(stream *Stream, id, choice string) error {
		_, err := stream.serveClientReply(json.RawMessage(fmt.Sprintf(`{"call_id":%q,"result":{"ids":[%q]}}`, id, choice)))
		return err
	}
	if err := reply(first, firstID, "invalid"); err == nil {
		t.Fatal("accepted invalid ID")
	}
	if err := reply(first, firstID, "valid"); err != nil {
		t.Fatal(err)
	}
	if ended := read(second, "client_prompt_ended"); ended != secondID {
		t.Fatalf("ended call %q", ended)
	}
	if err := reply(second, secondID, "valid"); err == nil {
		t.Fatal("accepted reply after prompt ended")
	}
	select {
	case got := <-result:
		if got.err != nil || got.result.IDs == nil || len(*got.result.IDs) != 1 || (*got.result.IDs)[0] != "valid" {
			t.Fatalf("answer = %+v", got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
