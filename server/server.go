package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/ahmed0427/chatui/proto"
	"github.com/ahmed0427/chatui/server/store"
	"github.com/ahmed0427/chatui/server/store/db"
)

const loginTimeout = 10 * time.Second

var (
	errLoginFirst = errors.New("log in first")
	errBadRequest = errors.New("bad request")
)

// publicErrors may be shown to users; anything else is logged and
// reported as "internal error" so internals don't leak.
var publicErrors = []error{
	errLoginFirst, errBadRequest, errTextLength, errNotMember,
	store.ErrBadName, store.ErrNameTaken, store.ErrWrongPassword,
	store.ErrNoSuchUser, store.ErrDMSize, store.ErrGroupSize,
}

type handler func(ctx context.Context, c *client, data json.RawMessage) error

// Server serves chat clients.
type Server struct {
	store    *store.Store
	hub      *hub
	handlers map[string]handler
}

// New returns a Server backed by st.
func New(st *store.Store) *Server {
	s := &Server{store: st, hub: newHub()}
	s.handlers = map[string]handler{
		proto.TypeSync:       s.handleSync,
		proto.TypeCreateConv: s.handleCreateConv,
		proto.TypeSendMsg:    s.handleSendMsg,
	}
	return s
}

// Serve accepts connections on ln until accepting fails.
func (s *Server) Serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.handleConn(conn)
	}
}

func (s *Server) handleConn(conn net.Conn) {
	log := slog.With("remote", conn.RemoteAddr().String())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	user, err := s.login(ctx, conn)
	if err != nil {
		log.Info("login failed", "err", err)
		frame, err := errorFrame(log, err)
		if err == nil {
			err = proto.WriteFrame(conn, json.RawMessage(frame))
		}
		if err != nil {
			log.Info("send login error", "err", err)
		}
		closeConn(log, conn)
		return
	}

	c := &client{
		userID:   user.ID,
		username: user.Username,
		conn:     conn,
		out:      make(chan []byte, outBuffer),
	}
	log = log.With("user", c.username)
	log.Info("login")
	go c.writeLoop()
	// Register before building welcome: anything that changes after this
	// point is pushed to c, so welcome plus pushes never miss an update.
	if s.hub.add(c) {
		s.presence(log, c, true)
	}
	if err := s.welcome(ctx, c); err != nil {
		log.Error("welcome", "err", err)
		c.drop("no welcome")
	}
	s.readLoop(ctx, log, c)

	last := s.hub.remove(c)
	close(c.out)
	closeConn(log, conn)
	if last {
		s.presence(log, c, false)
	}
	log.Info("disconnect")
}

func (s *Server) login(ctx context.Context, conn net.Conn) (db.User, error) {
	err := conn.SetReadDeadline(time.Now().Add(loginTimeout))
	if err != nil {
		return db.User{}, err
	}
	body, err := proto.ReadFrame(conn)
	if err != nil {
		return db.User{}, err
	}
	var env proto.Envelope
	if err := decode(body, &env); err != nil {
		return db.User{}, err
	}
	if env.Type != proto.TypeLogin {
		return db.User{}, errLoginFirst
	}
	var req proto.Login
	if err := decode(env.Data, &req); err != nil {
		return db.User{}, err
	}
	u, err := s.store.Login(ctx, req.Username, req.Password)
	if err != nil {
		return db.User{}, err
	}
	return u, conn.SetReadDeadline(time.Time{})
}

func (s *Server) welcome(ctx context.Context, c *client) error {
	rows, err := s.store.Q.ListConvsForUser(ctx, c.userID)
	if err != nil {
		return err
	}
	convs := make([]proto.Conv, 0, len(rows))
	for _, row := range rows {
		conv, err := s.protoConv(ctx, row)
		if err != nil {
			return err
		}
		convs = append(convs, conv)
	}
	frame, err := proto.Marshal(proto.TypeWelcome, proto.Welcome{
		UserID:   c.userID,
		Username: c.username,
		Convs:    convs,
		Online:   s.hub.onlineNames(),
	})
	if err != nil {
		return err
	}
	c.reply(frame)
	return nil
}

func (s *Server) protoConv(ctx context.Context, conv db.Conversation) (
	proto.Conv, error) {
	members, err := s.store.Q.ConvMemberNames(ctx, conv.ID)
	if err != nil {
		return proto.Conv{}, err
	}
	var name *string
	if conv.Name.Valid {
		name = &conv.Name.String
	}
	return proto.Conv{ID: conv.ID, Name: name, Members: members}, nil
}

func (s *Server) presence(log *slog.Logger, c *client, online bool) {
	frame, err := proto.Marshal(proto.TypePresence, proto.Presence{
		User:   c.username,
		Online: online,
	})
	if err != nil {
		log.Error("presence", "err", err)
		return
	}
	s.hub.sendAll(frame, c.userID)
}

func (s *Server) readLoop(ctx context.Context, log *slog.Logger, c *client) {
	for {
		body, err := proto.ReadFrame(c.conn)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				log.Info("read", "err", err)
			}
			return
		}
		var env proto.Envelope
		err = decode(body, &env)
		if err == nil {
			h, ok := s.handlers[env.Type]
			if !ok {
				err = fmt.Errorf("%w: type %q", errBadRequest, env.Type)
			} else {
				err = h(ctx, c, env.Data)
			}
		}
		if err == nil {
			continue
		}
		frame, err := errorFrame(log, err)
		if err != nil {
			log.Error("error frame", "err", err)
			continue
		}
		c.reply(frame)
	}
}

// errorFrame encodes err for the user, hiding and logging internal ones.
func errorFrame(log *slog.Logger, err error) ([]byte, error) {
	msg := "internal error"
	public := false
	for _, e := range publicErrors {
		if errors.Is(err, e) {
			msg, public = err.Error(), true
			break
		}
	}
	if !public {
		log.Error("request", "err", err)
	}
	return proto.Marshal(proto.TypeError, proto.Error{Message: msg})
}

func decode(data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return nil
}

func closeConn(log *slog.Logger, conn net.Conn) {
	err := conn.Close()
	if err != nil && !errors.Is(err, net.ErrClosed) {
		log.Info("close", "err", err)
	}
}
