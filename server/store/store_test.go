package store

import (
	"errors"
	"path/filepath"
	"testing"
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
