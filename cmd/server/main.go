// Command server runs the chat server.
package main

import (
	"errors"
	"flag"
	"log/slog"
	"net"
	"os"

	"github.com/ahmed0427/chatui/server"
	"github.com/ahmed0427/chatui/server/store"
)

func main() {
	addr := flag.String("addr", ":7777", "address to listen on")
	dbPath := flag.String("db", "chat.db", "SQLite database file")
	flag.Parse()

	st, err := store.Open(*dbPath)
	if err != nil {
		slog.Error("open store", "err", err)
		os.Exit(1)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		slog.Error("listen", "err", errors.Join(err, st.Close()))
		os.Exit(1)
	}
	slog.Info("listening", "addr", ln.Addr().String(), "db", *dbPath)
	err = server.New(st).Serve(ln)
	slog.Error("serve", "err", errors.Join(err, st.Close()))
	os.Exit(1)
}
