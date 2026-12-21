package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"
	control "github.com/rvabraham/spot/server/internal/server/http"
)

func (t *endpoint) newEventsCommand() *cobra.Command {
	var selector string
	var all, asJSON bool
	cmd := &cobra.Command{Use: "events", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		sessionID := ""
		if selector != "" {
			ids, err := t.listSessionIDs(cmd, selector, false)
			if err != nil {
				return err
			}
			sessionID = ids[0]
		}
		return t.streamEvents(cmd.Context(), cmd.OutOrStdout(), sessionID, all, asJSON)
	}}
	cmd.Flags().StringVarP(&selector, "session", "s", "", "use session")
	cmd.Flags().BoolVar(&all, "all", false, "follow every server event")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write newline-delimited JSON")
	cmd.MarkFlagsMutuallyExclusive("session", "all")
	return cmd
}

func (t *endpoint) streamEvents(ctx context.Context, out io.Writer, sessionID string, all, asJSON bool) error {
	start, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	client, err := t.connect(start)
	if err != nil {
		return err
	}
	defer client.Close()
	method := "session.attach_all"
	scope := "session"
	if all {
		scope = "all"
	}
	input := map[string]string{"event_scope": scope}
	stream := scriptEventStream{&eventStream{client: client, all: all}}
	if sessionID != "" {
		if err := stream.Attach(start, sessionID); err != nil {
			return err
		}
	} else {
		raw, _ := json.Marshal(input)
		if _, err := client.Call(start, method, raw); err != nil {
			return err
		}
	}
	cancel()
	return readEvents(ctx, stream, out, asJSON)
}

func readEvents(ctx context.Context, stream scriptEventStream, out io.Writer, asJSON bool) error {
	render := newHumanEventRenderer(out)
	if asJSON {
		render = newJSONEventRenderer(out)
	}
	for {
		event, err := stream.Next(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if err := render(event); err != nil {
			return err
		}
	}
}

type streamEvent struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

func decodeStreamEvent(ev control.ControlMessage) (streamEvent, error) {
	// ? The fixture puts the event type in the control envelope's method field.
	if ev.Method != "" {
		return streamEvent{ev.Method, ev.Payload}, nil
	}
	var event streamEvent
	if err := json.Unmarshal(ev.Payload, &event); err != nil {
		return streamEvent{}, err
	}
	if event.Type == "" {
		return streamEvent{}, errors.New("event type is missing")
	}
	return event, nil
}

func classifyEventStreamError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	var closed websocket.CloseError
	switch {
	case errors.As(err, &closed) && closed.Reason != "":
		return withExitStatus(4, &streamClosedError{reason: closed.Reason, err: err})
	case errors.As(err, &closed), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return withExitStatus(4, fmt.Errorf("server went away: %w", err))
	default:
		return withExitStatus(1, err)
	}
}

type streamClosedError struct {
	reason string
	err    error
}

func (e *streamClosedError) Error() string {
	reason := cleanEventText(e.reason)
	message := "server closed the event stream: " + reason
	if strings.Contains(reason, "backlog") {
		message += " (more than 8 MiB of events were waiting to be read)"
	}
	return message
}

func (e *streamClosedError) Unwrap() error { return e.err }

func newJSONEventRenderer(out io.Writer) func(streamEvent) error {
	encoder := json.NewEncoder(out)
	return func(event streamEvent) error {
		return encoder.Encode(event)
	}
}

func newHumanEventRenderer(out io.Writer) func(streamEvent) error {
	return func(event streamEvent) error {
		kind, subject, detail := describeEvent(event)
		// ? The fixture does not carry a timestamp; display receive time.
		line := fmt.Sprintf("%s  %-28s  %-24s  %s", time.Now().Format("15:04:05"), cleanEventText(kind), cleanEventText(subject), cleanEventText(detail))
		_, err := fmt.Fprintln(out, strings.TrimRight(line, " "))
		return err
	}
}

func describeEvent(event streamEvent) (kind, subject, detail string) {
	// ? Use flexible payloads for fixture and custom events; not all native event types are known.
	var fields struct {
		SessionID string       `json:"session_id"`
		ClientID  string       `json:"client_id"`
		Client    listedClient `json:"client"`
		Event     streamEvent  `json:"event"`
		Session   struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"session"`
	}
	if json.Unmarshal(event.Payload, &fields) != nil {
		return event.Type, "", compactEventPayload(event.Payload)
	}
	switch event.Type {
	case "session_created":
		return event.Type, sessionSubject(fields.Session.ID, fields.Session.Label), ""
	case "session_destroyed":
		return event.Type, sessionSubject(fields.SessionID, ""), ""
	case "session_event":
		if fields.Event.Type != "" {
			return describeSessionEvent(fields.SessionID, fields.Event)
		}
	case "client_joined", "client_changed":
		return event.Type, describeEventClient(fields.Client), ""
	case "client_left":
		return event.Type, "client " + formatOwner(fields.ClientID), ""
	}
	return event.Type, "", compactEventPayload(event.Payload)
}

func describeSessionEvent(session string, event streamEvent) (kind, subject, detail string) {
	subject = sessionSubject(session, "")
	var fields struct {
		Window   string `json:"window_id"`
		Block    string `json:"block_id"`
		Owner    string `json:"owner"`
		Label    string `json:"label"`
		Revision uint64 `json:"revision"`
	}
	if json.Unmarshal(event.Payload, &fields) == nil {
		switch event.Type {
		case "session_label_changed":
			return event.Type, subject, "label " + fields.Label
		case "session_view_changed":
			return event.Type, subject, fmt.Sprintf("revision %d", fields.Revision)
		case "window_created", "window_label_changed":
			return event.Type, subject, "window " + formatOwner(fields.Window) + " label " + fields.Label
		case "window_closed", "active_window_changed":
			return event.Type, subject, "window " + formatOwner(fields.Window)
		case "block_closed":
			return event.Type, subject, "block " + formatOwner(fields.Block)
		case "block_owner_changed":
			return event.Type, subject, "block " + formatOwner(fields.Block) + " owner " + formatOwner(fields.Owner)
		}
	}
	return event.Type, subject, compactEventPayload(event.Payload)
}

func sessionSubject(id, label string) string {
	if label == "" {
		return "session " + formatOwner(id)
	}
	return "session " + label + " (" + formatOwner(id) + ")"
}

func describeEventClient(client listedClient) string {
	label := client.Info.Label
	if label == "" {
		label = client.Info.Name
	}
	id := formatOwner(client.ID)
	if label == "" {
		return "client " + id
	}
	return "client " + label + " (" + id + ")"
}

func formatOwner(owner string) string {
	if owner == "" {
		return "none"
	}
	// ? For ID-like fields, render the final three bytes in hex, as the native formatter does for typed IDs.
	if _, id, ok := strings.Cut(owner, ":"); ok && len(id) >= 6 {
		tail := id[len(id)-6:]
		if strings.IndexFunc(tail, func(r rune) bool {
			return !strings.ContainsRune("0123456789abcdefABCDEF", r)
		}) < 0 {
			return "…" + tail
		}
	}
	return owner
}

func compactEventPayload(payload json.RawMessage) string {
	var compact bytes.Buffer
	if err := json.Compact(&compact, payload); err != nil {
		return cleanEventText(string(payload))
	}
	return compact.String()
}

func cleanEventText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}
