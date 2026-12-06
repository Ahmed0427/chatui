package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/ahmed0427/chatui/proto"
)

const (
	dialTimeout  = 5 * time.Second
	loginTimeout = 10 * time.Second
	retryDelay   = 3 * time.Second
)

var errNotConnected = errors.New("not connected")

// connect dials the server, logs in and applies the welcome.
func (a *app) connect() (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", a.addr, dialTimeout)
	if err != nil {
		return nil, err
	}
	w, err := login(conn, a.user, a.pass)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.conn = conn
	a.welcome(w)
	err = a.send(proto.TypeSync, proto.Sync{LastMsgID: a.lastID})
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return conn, nil
}

func login(conn net.Conn, user, pass string) (proto.Welcome, error) {
	var w proto.Welcome
	err := writeEnvelope(conn, proto.TypeLogin,
		proto.Login{Username: user, Password: pass})
	if err != nil {
		return w, err
	}
	if err := conn.SetReadDeadline(time.Now().Add(loginTimeout)); err != nil {
		return w, err
	}
	for {
		env, err := readEnvelope(conn)
		if err != nil {
			return w, err
		}
		switch env.Type {
		case proto.TypeWelcome:
			if err := json.Unmarshal(env.Data, &w); err != nil {
				return w, err
			}
			return w, conn.SetReadDeadline(time.Time{})
		case proto.TypeError:
			var e proto.Error
			if err := json.Unmarshal(env.Data, &e); err != nil {
				return w, err
			}
			return w, errors.New(e.Message)
		}
		// Pushes can arrive before welcome. They are safe to skip: the
		// welcome is built after them, and sync fetches the messages.
	}
}

// stayConnected reads from conn and reconnects whenever it drops.
func (a *app) stayConnected(conn net.Conn) {
	for {
		err := a.readLoop(conn)
		a.mu.Lock()
		a.conn = nil
		a.reconnected = true
		a.mu.Unlock()
		a.show("* disconnected (%v), retrying",
			errors.Join(err, conn.Close()))
		reported := false
		for {
			time.Sleep(retryDelay)
			conn, err = a.connect()
			if err == nil {
				break
			}
			if !reported {
				a.show("* still offline: %v", err)
				reported = true
			}
		}
		a.show("* reconnected")
	}
}

// readLoop handles frames from conn until reading fails.
func (a *app) readLoop(conn net.Conn) error {
	for {
		env, err := readEnvelope(conn)
		if err != nil {
			return err
		}
		if err := a.dispatch(env); err != nil {
			a.show("bad %s from server: %v", env.Type, err)
		}
	}
}

func (a *app) dispatch(env proto.Envelope) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch env.Type {
	case proto.TypeNewMsg:
		var m proto.Message
		if err := json.Unmarshal(env.Data, &m); err != nil {
			return err
		}
		a.addMsg(m, true)
	case proto.TypeHistory:
		var h proto.History
		if err := json.Unmarshal(env.Data, &h); err != nil {
			return err
		}
		for _, m := range h.Messages {
			a.addMsg(m, a.reconnected)
		}
	case proto.TypeConvAdded:
		var c proto.Conv
		if err := json.Unmarshal(env.Data, &c); err != nil {
			return err
		}
		a.addConv(c)
	case proto.TypePresence:
		var p proto.Presence
		if err := json.Unmarshal(env.Data, &p); err != nil {
			return err
		}
		a.presence(p)
	case proto.TypeError:
		var e proto.Error
		if err := json.Unmarshal(env.Data, &e); err != nil {
			return err
		}
		a.opening = ""
		a.show("error: %s", e.Message)
	default:
		return errors.New("unknown type")
	}
	return nil
}

// send writes one request; the caller holds a.mu.
func (a *app) send(typ string, v any) error {
	if a.conn == nil {
		return errNotConnected
	}
	return writeEnvelope(a.conn, typ, v)
}

func writeEnvelope(w io.Writer, typ string, v any) error {
	frame, err := proto.Marshal(typ, v)
	if err != nil {
		return err
	}
	return proto.WriteFrame(w, json.RawMessage(frame))
}

func readEnvelope(r io.Reader) (proto.Envelope, error) {
	var env proto.Envelope
	body, err := proto.ReadFrame(r)
	if err != nil {
		return env, err
	}
	return env, json.Unmarshal(body, &env)
}
