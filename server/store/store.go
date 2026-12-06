// Package store is the SQLite persistence layer of the chat server.
package store

//go:generate -command sqlc go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
//go:generate sqlc generate -f ../../sqlc.yaml
