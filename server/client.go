// Package server runs the chat server: connections, presence and routing.
package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/ahmed0427/chatui/proto"
)

// outBuffer is how many frames a client may fall behind before it is
// considered too slow and dropped.
const outBuffer = 64

// writeTimeout bounds a single frame write, so a peer that stops reading
// is dropped instead of blocking writeLoop forever.
const writeTimeout = 10 * time.Second

// client is one TCP connection of a logged-in user.
type client struct {
	userID   int64
	username string
	conn     net.Conn
	out      chan []byte
}

// send queues an encoded envelope without ever blocking, so one slow
// client can't stall the sender. Closing the connection makes readLoop
// fail, and readLoop does all the cleanup.
func (c *client) send(frame []byte) {
	select {
	case c.out <- frame:
	default:
		c.drop("too slow")
	}
}

// reply queues an answer to c's own request. It may block: only c's
// readLoop waits, which slows c down instead of dropping it. It can't
// block forever, because writeLoop drains out even after a write error.
func (c *client) reply(frame []byte) {
	c.out <- frame
}

// writeLoop is the only writer to conn. After a write error it keeps
// draining out until it is closed, so senders never block on it.
func (c *client) writeLoop() {
	for frame := range c.out {
		err := c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
		if err == nil {
			err = proto.WriteFrame(c.conn, json.RawMessage(frame))
		}
		if err != nil {
			c.drop(err.Error())
		}
	}
}

func (c *client) drop(reason string) {
	err := c.conn.Close()
	if errors.Is(err, net.ErrClosed) {
		return
	}
	slog.Info("drop", "user", c.username, "reason", reason, "err", err)
}
