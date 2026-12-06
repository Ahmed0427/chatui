// Package store is the SQLite persistence layer of the chat server.
package store

import (
	"database/sql"
	_ "embed"
	"errors"

	_ "modernc.org/sqlite"

	"github.com/ahmed0427/chatui/server/store/db"
)

//go:generate -command sqlc go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
//go:generate sqlc generate -f ../../sqlc.yaml

//go:embed schema.sql
var schema string

// Store is the database shared by all connections.
type Store struct {
	conn *sql.DB
	Q    *db.Queries
}

// Open opens the SQLite database at path, creating tables if needed.
func Open(path string) (*Store, error) {
	// Pragmas go in the DSN so every new connection gets them; SQLite
	// ignores foreign keys unless each connection turns them on.
	dsn := "file:" + path +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite has a single writer; more connections only add
	// "database is locked" errors.
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec(schema); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return &Store{conn: conn, Q: db.New(conn)}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.conn.Close()
}
