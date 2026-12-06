package proto

import "encoding/json"

// Message types; see spec.md section 4.3.
const (
	TypeLogin      = "login"
	TypeSync       = "sync"
	TypeCreateConv = "create_conv"
	TypeSendMsg    = "send_msg"
	TypeWelcome    = "welcome"
	TypeHistory    = "history"
	TypeNewMsg     = "new_msg"
	TypeConvAdded  = "conv_added"
	TypePresence   = "presence"
	TypeError      = "error"
)

// Envelope is the JSON body of every frame.
type Envelope struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Marshal encodes an envelope of type typ carrying v.
func Marshal(typ string, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{Type: typ, Data: data})
}

// Login is sent by the client first; an unknown username registers it.
type Login struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Sync asks for every message newer than LastMsgID.
type Sync struct {
	LastMsgID int64 `json:"last_msg_id"`
}

// CreateConv creates a group when Name is set, otherwise a DM.
type CreateConv struct {
	Members []string `json:"members"`
	Name    string   `json:"name,omitempty"`
}

// SendMsg posts Text to a conversation.
type SendMsg struct {
	ConvID int64  `json:"conv_id"`
	Text   string `json:"text"`
}

// Welcome answers a successful login.
type Welcome struct {
	UserID   int64    `json:"user_id"`
	Username string   `json:"username"`
	Convs    []Conv   `json:"convs"`
	Online   []string `json:"online"`
}

// Conv is a conversation; Name is nil for a DM.
type Conv struct {
	ID      int64    `json:"id"`
	Name    *string  `json:"name"`
	Members []string `json:"members"`
}

// Message is the data of new_msg and an entry of history.
type Message struct {
	ID     int64  `json:"msg_id"`
	ConvID int64  `json:"conv_id"`
	Sender string `json:"sender"`
	Text   string `json:"text"`
	TS     int64  `json:"ts"`
}

// History answers sync, oldest message first.
type History struct {
	Messages []Message `json:"messages"`
}

// Presence reports a user going online or offline.
type Presence struct {
	User   string `json:"user"`
	Online bool   `json:"online"`
}

// Error is shown to the user as-is.
type Error struct {
	Message string `json:"message"`
}
