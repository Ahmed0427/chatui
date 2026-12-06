// Package store is the SQLite persistence layer of the chat server.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"golang.org/x/crypto/bcrypt"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/ahmed0427/chatui/server/store/db"
)

//go:generate -command sqlc go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
//go:generate sqlc generate -f ../../sqlc.yaml

//go:embed schema.sql
var schema string

// Errors meant to be shown to the user as-is.
var (
	ErrBadName       = errors.New("names are 2-16 chars of a-z, 0-9 or _")
	ErrNameTaken     = errors.New("name taken")
	ErrWrongPassword = errors.New("wrong password")
	ErrNoSuchUser    = errors.New("no such user")
	ErrDMSize        = errors.New("a DM needs exactly one other user")
	ErrGroupSize     = errors.New("a group needs at least one other user")
)

var nameRE = regexp.MustCompile(`^[a-z0-9_]{2,16}$`)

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

// Login returns the user, registering it first if the name is new.
func (s *Store) Login(ctx context.Context, name, pass string) (db.User,
	error) {
	u, err := s.Q.GetUserByName(ctx, name)
	if err == nil {
		err = bcrypt.CompareHashAndPassword([]byte(u.PassHash),
			[]byte(pass))
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return db.User{}, ErrWrongPassword
		}
		return u, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return db.User{}, err
	}
	if !nameRE.MatchString(name) {
		return db.User{}, ErrBadName
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass),
		bcrypt.DefaultCost)
	if err != nil {
		return db.User{}, err
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		if err := claimName(ctx, q, name); err != nil {
			return err
		}
		u, err = q.InsertUser(ctx, db.InsertUserParams{
			Username: name,
			PassHash: string(hash),
		})
		return err
	})
	return u, err
}

// CreateConv creates a group when name is set, otherwise a DM. For a DM
// that already exists it returns that one with created set to false.
func (s *Store) CreateConv(ctx context.Context, creator db.User,
	members []string, name string) (conv db.Conversation, created bool,
	err error) {
	others := slices.DeleteFunc(slices.Clone(members), func(m string) bool {
		return m == creator.Username
	})
	slices.Sort(others)
	others = slices.Compact(others)
	switch {
	case name == "" && len(others) != 1:
		return conv, false, ErrDMSize
	case name != "" && len(others) == 0:
		return conv, false, ErrGroupSize
	case name != "" && !nameRE.MatchString(name):
		return conv, false, ErrBadName
	}

	// Everything runs in one transaction, and the store has a single
	// connection, so two clients can't both create the same DM.
	err = s.tx(ctx, func(q *db.Queries) error {
		users, err := q.GetUsersByNames(ctx, others)
		if err != nil {
			return err
		}
		if len(users) != len(others) {
			return missingUser(others, users)
		}
		if name == "" {
			conv, err = q.FindDM(ctx, db.FindDMParams{
				UserA: creator.ID,
				UserB: users[0].ID,
			})
			if err == nil {
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		} else if err := claimName(ctx, q, name); err != nil {
			return err
		}
		conv, err = q.InsertConv(ctx, sql.NullString{
			String: name,
			Valid:  name != "",
		})
		if err != nil {
			return err
		}
		created = true
		ids := []int64{creator.ID}
		for _, u := range users {
			ids = append(ids, u.ID)
		}
		for _, id := range ids {
			err := q.InsertMember(ctx, db.InsertMemberParams{
				ConvID: conv.ID,
				UserID: id,
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	return conv, created, err
}

func missingUser(names []string, found []db.GetUsersByNamesRow) error {
	for _, n := range names {
		if !slices.ContainsFunc(found, func(u db.GetUsersByNamesRow) bool {
			return u.Username == n
		}) {
			return fmt.Errorf("%w: %s", ErrNoSuchUser, n)
		}
	}
	return ErrNoSuchUser
}

// claimName reserves name for a user or group. Uniqueness is left to the
// primary key, so two concurrent claims can't both succeed.
func claimName(ctx context.Context, q *db.Queries, name string) error {
	err := q.InsertName(ctx, name)
	var se *sqlite.Error
	if errors.As(err, &se) &&
		se.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return ErrNameTaken
	}
	return err
}

func (s *Store) tx(ctx context.Context, fn func(*db.Queries) error) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(s.Q.WithTx(tx)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}
