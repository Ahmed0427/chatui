package server

import (
	"context"
	"encoding/json"

	"github.com/ahmed0427/chatui/proto"
	"github.com/ahmed0427/chatui/server/store/db"
)

// historyBudget is the most message JSON put in one history frame,
// leaving room for the envelope around it.
const historyBudget = proto.MaxFrame - 1024

func (s *Server) handleSync(ctx context.Context, c *client,
	data json.RawMessage) error {
	var req proto.Sync
	if err := decode(data, &req); err != nil {
		return err
	}
	rows, err := s.store.Q.MessagesSince(ctx, db.MessagesSinceParams{
		UserID:  c.userID,
		AfterID: req.LastMsgID,
	})
	if err != nil {
		return err
	}
	// Everything since last_msg_id can exceed proto.MaxFrame, so it is
	// split across as many history frames as needed.
	batch := []proto.Message{}
	size := 0
	for _, r := range rows {
		m := proto.Message{
			ID:     r.ID,
			ConvID: r.ConvID,
			Sender: r.Sender,
			Text:   r.Text,
			TS:     r.CreatedAt,
		}
		b, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if size+len(b) > historyBudget && len(batch) > 0 {
			if err := replyHistory(c, batch); err != nil {
				return err
			}
			batch, size = []proto.Message{}, 0
		}
		batch = append(batch, m)
		size += len(b) + 1 // +1 for the comma between messages
	}
	return replyHistory(c, batch)
}

func replyHistory(c *client, msgs []proto.Message) error {
	frame, err := proto.Marshal(proto.TypeHistory,
		proto.History{Messages: msgs})
	if err != nil {
		return err
	}
	c.reply(frame)
	return nil
}

func (s *Server) handleCreateConv(ctx context.Context, c *client,
	data json.RawMessage) error {
	var req proto.CreateConv
	if err := decode(data, &req); err != nil {
		return err
	}
	creator := db.User{ID: c.userID, Username: c.username}
	conv, created, err := s.store.CreateConv(ctx, creator, req.Members,
		req.Name)
	if err != nil {
		return err
	}
	pc, err := s.protoConv(ctx, conv)
	if err != nil {
		return err
	}
	frame, err := proto.Marshal(proto.TypeConvAdded, pc)
	if err != nil {
		return err
	}
	if !created {
		// Every member already knows this DM; only the asker needs it.
		c.reply(frame)
		return nil
	}
	ids, err := s.store.Q.ConvMemberIDs(ctx, conv.ID)
	if err != nil {
		return err
	}
	s.hub.sendTo(ids, frame)
	return nil
}
