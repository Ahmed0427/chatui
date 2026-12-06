package store

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ahmed0427/chatui/server/store/db"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestOpenEnforcesForeignKeys(t *testing.T) {
	s := openTest(t)
	// A user whose name was never claimed in names must be rejected.
	_, err := s.conn.Exec(
		"INSERT INTO users (username, pass_hash) VALUES ('x', 'h')")
	if err == nil {
		t.Fatal("insert without a names row succeeded")
	}
}

func TestLogin(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	u, err := s.Login(ctx, "alice", "pw")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Login(ctx, "alice", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != u.ID {
		t.Fatalf("second login got id %d, want %d", again.ID, u.ID)
	}
	_, err = s.Login(ctx, "alice", "nope")
	if !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("got %v, want ErrWrongPassword", err)
	}
	_, err = s.Login(ctx, "Alice!", "pw")
	if !errors.Is(err, ErrBadName) {
		t.Fatalf("got %v, want ErrBadName", err)
	}
}

func TestLoginNameTakenByGroup(t *testing.T) {
	s := openTest(t)
	if err := s.Q.InsertName(t.Context(), "team"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Login(t.Context(), "team", "pw")
	if !errors.Is(err, ErrNameTaken) {
		t.Fatalf("got %v, want ErrNameTaken", err)
	}
}

func mustLogin(t *testing.T, s *Store, name string) db.User {
	t.Helper()
	u, err := s.Login(t.Context(), name, "pw")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestCreateGroup(t *testing.T) {
	s := openTest(t)
	alice := mustLogin(t, s, "alice")
	mustLogin(t, s, "bob")
	ctx := t.Context()
	conv, created, err := s.CreateConv(ctx, alice, []string{"bob"}, "team")
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	names, err := s.Q.ConvMemberNames(ctx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"alice", "bob"}) {
		t.Fatalf("members %v", names)
	}
	_, _, err = s.CreateConv(ctx, alice, []string{"bob"}, "bob")
	if !errors.Is(err, ErrNameTaken) {
		t.Fatalf("got %v, want ErrNameTaken", err)
	}
	_, _, err = s.CreateConv(ctx, alice, []string{"zed"}, "crew")
	if !errors.Is(err, ErrNoSuchUser) {
		t.Fatalf("got %v, want ErrNoSuchUser", err)
	}
}

func TestCreateDMReturnsExisting(t *testing.T) {
	s := openTest(t)
	alice := mustLogin(t, s, "alice")
	dave := mustLogin(t, s, "dave")
	ctx := t.Context()
	first, created, err := s.CreateConv(ctx, alice, []string{"dave"}, "")
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	again, created, err := s.CreateConv(ctx, dave, []string{"alice"}, "")
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("created=%v err=%v id=%d", created, err, again.ID)
	}
	_, _, err = s.CreateConv(ctx, alice, []string{"alice"}, "")
	if !errors.Is(err, ErrDMSize) {
		t.Fatalf("got %v, want ErrDMSize", err)
	}
}
