package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type dataFixtureBlock struct{ fixtureBlock }

func (dataFixtureBlock) ServeBlockData(_ context.Context, ref string, stream io.ReadWriter) error {
	if _, err := io.WriteString(stream, ref+":"); err != nil {
		return err
	}
	_, err := io.Copy(stream, stream)
	return err
}

type resumableFixtureBlock struct {
	fixtureBlock
	next <-chan struct{}
}

func (b resumableFixtureBlock) ServeBlockData(ctx context.Context, _ string, stream io.ReadWriter) error {
	if _, err := io.WriteString(stream, "abc"); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.next:
		_, err := io.WriteString(stream, "def")
		return err
	}
}

type notifyingSink struct {
	first chan struct{}
	bytes.Buffer
}

func (s *notifyingSink) Write(data []byte) (int, error) {
	n, err := s.Buffer.Write(data)
	if s.first != nil {
		close(s.first)
		s.first = nil
	}
	return n, err
}

func TestDataSinkResumesRetainedBytes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s := NewConfig(Config{ReconnectGrace: 2 * time.Second})
	defer s.Close()
	next := make(chan struct{})
	sess, err := s.sessions.create(session.WithCreator("test.resume", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return resumableFixtureBlock{next: next}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	block, err := sess.NewBlock(ctx, "test.resume.Sample")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.NewStream(ctx, StreamPrincipal{ClientID: "client:resume", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.attach(ctx, sess.ID()); err != nil {
		t.Fatal(err)
	}
	ticket, err := owner.dataConnect(DataConnectInput{SessionID: sess.ID(), BlockID: block.ID(), DataRefID: "sample"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := base64.RawURLEncoding.DecodeString(ticket.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	identity := owner.Principal().Identity
	c, err := s.RedeemDataHello(identity, true, [16]byte(token), dataBytesProtocol, nil)
	if err != nil {
		t.Fatal(err)
	}
	sink := c.Sink()
	welcome, err := sink.PrepareWelcome()
	if err != nil {
		t.Fatal(err)
	}
	sink.ConfirmWelcome()
	first := make(chan struct{})
	if err := sink.Attach(&notifyingSink{first: first}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	sink.Detach()
	c.outMu.Lock()
	c.outMu.Unlock()
	if _, err := s.RedeemDataResume(identity, false, welcome.Secret, dataBytesProtocol, 2); err == nil {
		t.Fatal("principal mismatch accepted")
	}
	resumed, err := s.RedeemDataResume(identity, true, welcome.Secret, dataBytesProtocol, 2)
	if err != nil {
		t.Fatal(err)
	}
	second, err := resumed.PrepareWelcome()
	if err != nil || second.Secret == welcome.Secret {
		t.Fatalf("welcome did not rotate: %v", err)
	}
	resumed.ConfirmWelcome()
	if _, err := s.RedeemDataResume(identity, true, welcome.Secret, dataBytesProtocol, 2); err == nil {
		t.Fatal("old token accepted")
	}
	var output bytes.Buffer
	if err := resumed.Attach(&output); err != nil {
		t.Fatal(err)
	}
	close(next)
	select {
	case <-c.Done():
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if c.Err() != nil || output.String() != "cdef" {
		t.Fatalf("output = %q, %v", output.String(), c.Err())
	}
}

func TestBootstrapSelectsAndIssuesTickets(t *testing.T) {
	ctx := context.Background()
	s := NewConfig(Config{})
	defer s.Close()
	_, err := s.sessions.create()
	if err != nil {
		t.Fatal(err)
	}
	selected, err := s.sessions.create(session.WithCreator("test.data", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return dataFixtureBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	block, err := selected.NewBlock(ctx, "test.data.Sample")
	if err != nil {
		t.Fatal(err)
	}
	for _, explicit := range []bool{false, true} {
		stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: "client:bootstrap"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(stream.Close)
		in := BootstrapInput{
			SessionAttachAllInput: SessionAttachAllInput{EventScope: "session"},
			PreferredSessionID:    selected.ID(),
			DataTickets:           []BootstrapDataRequest{{CreatorName: "test.data", DataRefID: "sample"}},
		}
		if explicit {
			ids := []apitypes.SessionID{{}, selected.ID(), selected.ID()}
			in.AttachSessionIDs = &ids
		}
		payload, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		req := Request{Method: "session.bootstrap", Payload: payload}
		value, err := stream.APIHandler().ServeAPI(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		out := value.(BootstrapOutput)
		if explicit {
			if out.SelectedSession != nil || out.AttachedSessions == nil || len(*out.AttachedSessions) != 1 || (*out.AttachedSessions)[0].Session.SessionID != selected.ID() {
				t.Fatalf("unexpected explicit attachment: %+v", out)
			}
		} else if out.SelectedSession == nil || out.SelectedSession.Session.SessionID != selected.ID() {
			t.Fatalf("unexpected selected session: %+v", out)
		}
		if len(out.DataTickets) != 1 || out.DataTickets[0].BlockID != block.ID() {
			t.Fatalf("unexpected bootstrap tickets: %+v", out.DataTickets)
		}
		if _, err := stream.APIHandler().ServeAPI(ctx, req); err == nil {
			t.Fatal("accepted a second bootstrap")
		}
		stream.Close()
	}
}

func TestDataTicketAdmissionAndTransfer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s := NewConfig(Config{})
	defer s.Close()
	sess, err := s.sessions.create(session.WithCreator("test.data", func(context.Context, session.BlockRecord) (session.BlockImplementation, error) {
		return dataFixtureBlock{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	block, err := sess.NewBlock(ctx, "test.data.Sample")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := s.NewStream(ctx, StreamPrincipal{ClientID: "client:fixture", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.attach(ctx, sess.ID()); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(DataConnectInput{SessionID: sess.ID(), BlockID: block.ID(), DataRefID: "sample", Subprotocol: dataBytesProtocol})
	if err != nil {
		t.Fatal(err)
	}
	out, err := stream.APIHandler().ServeAPI(ctx, Request{Method: "data.connect", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	key, err := base64.RawURLEncoding.DecodeString(out.(DataConnectOutput).Ticket)
	if err != nil || len(key) != 16 {
		t.Fatal("invalid data ticket shape")
	}
	input := strings.NewReader("payload")
	c, err := s.RedeemDataHello(stream.Principal().Identity, true, [16]byte(key), dataBytesProtocol, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RedeemDataHello(stream.Principal().Identity, true, [16]byte(key), dataBytesProtocol, nil); err == nil {
		t.Fatal("redeemed a single-use ticket twice")
	}
	var output bytes.Buffer
	if err := c.Serve(&output); err != nil {
		t.Fatal(err)
	}
	if output.String() != "sample:payload" {
		t.Fatalf("output %q", output.String())
	}
}
