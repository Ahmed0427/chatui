package server

import (
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ahmed0427/chatui/proto"
	"github.com/ahmed0427/chatui/server/store"
)

func startServer(t *testing.T) string {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() { errc <- New(st).Serve(ln) }()
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
		if err := <-errc; !errors.Is(err, net.ErrClosed) {
			t.Errorf("Serve: %v", err)
		}
	})
	return ln.Addr().String()
}

type testConn struct {
	t    *testing.T
	conn net.Conn
}

func dial(t *testing.T, addr string) *testConn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := conn.Close()
		if err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	return &testConn{t: t, conn: conn}
}

func (tc *testConn) send(typ string, v any) {
	tc.t.Helper()
	frame, err := proto.Marshal(typ, v)
	if err != nil {
		tc.t.Fatal(err)
	}
	err = proto.WriteFrame(tc.conn, json.RawMessage(frame))
	if err != nil {
		tc.t.Fatal(err)
	}
}

// expect reads the next frame, checks its type and decodes it into v.
func (tc *testConn) expect(typ string, v any) {
	tc.t.Helper()
	err := tc.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err != nil {
		tc.t.Fatal(err)
	}
	body, err := proto.ReadFrame(tc.conn)
	if err != nil {
		tc.t.Fatal(err)
	}
	var env proto.Envelope
	if err := json.Unmarshal(body, &env); err != nil {
		tc.t.Fatal(err)
	}
	if env.Type != typ {
		tc.t.Fatalf("got %s %s, want %s", env.Type, env.Data, typ)
	}
	if err := json.Unmarshal(env.Data, v); err != nil {
		tc.t.Fatal(err)
	}
}

func login(t *testing.T, addr, name string) (*testConn, proto.Welcome) {
	t.Helper()
	tc := dial(t, addr)
	tc.send(proto.TypeLogin, proto.Login{Username: name, Password: "pw"})
	var w proto.Welcome
	tc.expect(proto.TypeWelcome, &w)
	return tc, w
}

// register creates a user that is offline afterwards.
func register(t *testing.T, addr, name string) {
	t.Helper()
	tc, _ := login(t, addr, name)
	if err := tc.conn.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLoginWelcomeAndPresence(t *testing.T) {
	addr := startServer(t)
	bob, w := login(t, addr, "bob")
	if w.Username != "bob" || len(w.Convs) != 0 {
		t.Fatalf("welcome %+v", w)
	}
	_, w = login(t, addr, "alice")
	if len(w.Online) != 2 {
		t.Fatalf("online %v, want alice and bob", w.Online)
	}
	var p proto.Presence
	bob.expect(proto.TypePresence, &p)
	if p != (proto.Presence{User: "alice", Online: true}) {
		t.Fatalf("presence %+v", p)
	}
}

func TestLoginErrors(t *testing.T) {
	addr := startServer(t)
	login(t, addr, "alice")

	tc := dial(t, addr)
	tc.send(proto.TypeLogin, proto.Login{Username: "alice", Password: "x"})
	var e proto.Error
	tc.expect(proto.TypeError, &e)
	if e.Message != store.ErrWrongPassword.Error() {
		t.Fatalf("error %q", e.Message)
	}

	tc = dial(t, addr)
	tc.send(proto.TypeSync, proto.Sync{})
	tc.expect(proto.TypeError, &e)
	if e.Message != errLoginFirst.Error() {
		t.Fatalf("error %q", e.Message)
	}
}

func TestSyncEmpty(t *testing.T) {
	addr := startServer(t)
	alice, _ := login(t, addr, "alice")
	alice.send(proto.TypeSync, proto.Sync{})
	var h proto.History
	alice.expect(proto.TypeHistory, &h)
	if h.Messages == nil || len(h.Messages) != 0 {
		t.Fatalf("history %#v, want an empty list", h.Messages)
	}
}

func TestCreateConv(t *testing.T) {
	addr := startServer(t)
	bob, _ := login(t, addr, "bob")
	alice, _ := login(t, addr, "alice")
	var p proto.Presence
	bob.expect(proto.TypePresence, &p)

	alice.send(proto.TypeCreateConv,
		proto.CreateConv{Members: []string{"bob"}, Name: "team"})
	for _, tc := range []*testConn{alice, bob} {
		var conv proto.Conv
		tc.expect(proto.TypeConvAdded, &conv)
		if conv.Name == nil || *conv.Name != "team" ||
			len(conv.Members) != 2 {
			t.Fatalf("conv %+v", conv)
		}
	}

	alice.send(proto.TypeCreateConv, proto.CreateConv{Members: []string{"bob"}})
	var dm proto.Conv
	alice.expect(proto.TypeConvAdded, &dm)
	bob.expect(proto.TypeConvAdded, &dm)
	alice.send(proto.TypeCreateConv, proto.CreateConv{Members: []string{"bob"}})
	var again proto.Conv
	alice.expect(proto.TypeConvAdded, &again)
	if dm.Name != nil || again.ID != dm.ID {
		t.Fatalf("dm %+v, again %+v", dm, again)
	}

	alice.send(proto.TypeCreateConv,
		proto.CreateConv{Members: []string{"bob"}, Name: "bob"})
	var e proto.Error
	alice.expect(proto.TypeError, &e)
	if e.Message != "name taken" {
		t.Fatalf("error %q", e.Message)
	}
}

func TestSendMsgAndSync(t *testing.T) {
	addr := startServer(t)
	register(t, addr, "eve")
	bob, _ := login(t, addr, "bob")
	alice, _ := login(t, addr, "alice")
	var p proto.Presence
	bob.expect(proto.TypePresence, &p)

	alice.send(proto.TypeCreateConv,
		proto.CreateConv{Members: []string{"bob", "eve"}, Name: "team"})
	var conv proto.Conv
	alice.expect(proto.TypeConvAdded, &conv)
	bob.expect(proto.TypeConvAdded, &conv)

	alice.send(proto.TypeSendMsg,
		proto.SendMsg{ConvID: conv.ID, Text: "  hi team "})
	for _, tc := range []*testConn{alice, bob} {
		var m proto.Message
		tc.expect(proto.TypeNewMsg, &m)
		if m.Sender != "alice" || m.Text != "hi team" {
			t.Fatalf("message %+v", m)
		}
	}

	bob.send(proto.TypeSendMsg, proto.SendMsg{ConvID: conv.ID, Text: " "})
	var e proto.Error
	bob.expect(proto.TypeError, &e)
	if e.Message != errTextLength.Error() {
		t.Fatalf("error %q", e.Message)
	}

	carol, _ := login(t, addr, "carol")
	carol.send(proto.TypeSendMsg, proto.SendMsg{ConvID: conv.ID, Text: "x"})
	carol.expect(proto.TypeError, &e)
	if e.Message != errNotMember.Error() {
		t.Fatalf("error %q", e.Message)
	}

	eve, _ := login(t, addr, "eve")
	eve.send(proto.TypeSync, proto.Sync{})
	var h proto.History
	eve.expect(proto.TypeHistory, &h)
	if len(h.Messages) != 1 || h.Messages[0].Text != "hi team" {
		t.Fatalf("history %+v", h.Messages)
	}
}

func TestSyncSplitsLargeHistory(t *testing.T) {
	addr := startServer(t)
	register(t, addr, "bob")
	alice, _ := login(t, addr, "alice")
	alice.send(proto.TypeCreateConv, proto.CreateConv{Members: []string{"bob"}})
	var conv proto.Conv
	alice.expect(proto.TypeConvAdded, &conv)

	const n = 50 // 50 × 2000 chars is well over one frame
	text := strings.Repeat("x", maxText)
	for range n {
		alice.send(proto.TypeSendMsg,
			proto.SendMsg{ConvID: conv.ID, Text: text})
		var m proto.Message
		alice.expect(proto.TypeNewMsg, &m)
	}

	bob, _ := login(t, addr, "bob")
	bob.send(proto.TypeSync, proto.Sync{})
	frames, got := 0, 0
	for got < n {
		var h proto.History
		bob.expect(proto.TypeHistory, &h)
		frames++
		got += len(h.Messages)
	}
	if frames < 2 || got != n {
		t.Fatalf("%d messages in %d frames", got, frames)
	}
}
