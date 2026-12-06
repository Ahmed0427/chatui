package store

import (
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
