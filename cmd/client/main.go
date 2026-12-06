// Command client is the chat REPL.
package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ergochat/readline"

	"github.com/ahmed0427/chatui/proto"
)

const help = `/o <name>        open a group or DM by its name
/o               open the conversation of the latest message
/x               close the open conversation (back to >)
/c               list conversations and their unread counts
/dm <user>       start (or open) a direct message with a user
/g <name> <u..>  create a group with the given users
/w               show who is online
/q               quit
<text>           send text to the open conversation`

type conv struct {
	id      int64
	name    string // group name; "" for a DM, like null on the wire
	members []string
	unread  int
	msgs    []proto.Message // sorted by id
}

// openBacklog is how many earlier messages opening a conversation shows.
const openBacklog = 20

// app is the client state. The network goroutine and the REPL both use
// it, so every field after mu is guarded by mu.
type app struct {
	rl   *readline.Instance
	addr string
	user string
	pass string

	mu      sync.Mutex
	conn    net.Conn
	me      string
	convs   []*conv
	cur     *conv  // open conversation, nil when none is
	last    *conv  // conversation of the latest incoming message
	opening string // title to open once its conv_added arrives
	online  map[string]bool
	lastID  int64 // highest message id seen, the cursor for sync
	// reconnected makes history count as unread: after a drop it holds
	// what arrived while away, not the backlog of the first login.
	reconnected bool
}

// title is how c is shown and opened: the group name, or the other
// member's username for a DM.
func (a *app) title(c *conv) string {
	if c.name != "" {
		return c.name
	}
	for _, m := range c.members {
		if m != a.me {
			return m
		}
	}
	return a.me
}

// show prints a line above the prompt and redraws what the user was
// typing below it, which keeps a REPL chat usable while messages arrive.
func (a *app) show(format string, args ...any) {
	a.showAt(time.Now(), format, args...)
}

func (a *app) showAt(t time.Time, format string, args ...any) {
	fmt.Fprintf(a.rl.Stdout(), t.Format("15:04")+" "+format+"\n", args...)
}

// prompt is like "team (3)> ": the open conversation, then the total
// unread count if there is any.
func (a *app) prompt() string {
	total, p := 0, ""
	for _, c := range a.convs {
		total += c.unread
	}
	if a.cur != nil {
		p = a.title(a.cur)
	}
	if total > 0 {
		p += fmt.Sprintf(" (%d)", total)
	}
	return strings.TrimSpace(p) + "> "
}

func (a *app) byID(id int64) *conv {
	for _, c := range a.convs {
		if c.id == id {
			return c
		}
	}
	return nil
}

func (a *app) find(name string) *conv {
	for _, c := range a.convs {
		if a.title(c) == name {
			return c
		}
	}
	return nil
}

func (a *app) open(c *conv) {
	a.cur, c.unread = c, 0
	a.rl.SetPrompt(a.prompt())
	a.show("-- %s (%s) --", a.title(c), strings.Join(c.members, ", "))
	for _, m := range c.msgs[max(0, len(c.msgs)-openBacklog):] {
		a.showAt(time.UnixMilli(m.TS), "%s: %s", m.Sender, m.Text)
	}
}

// welcome takes the conversations and presence from the server. Known
// conversations keep their messages and unread counts across reconnects.
func (a *app) welcome(w proto.Welcome) {
	a.me = w.Username
	convs := make([]*conv, 0, len(w.Convs))
	for _, pc := range w.Convs {
		c := a.byID(pc.ID)
		if c == nil {
			c = newConv(pc)
		}
		convs = append(convs, c)
	}
	a.convs = convs
	a.online = make(map[string]bool)
	for _, u := range w.Online {
		a.online[u] = true
	}
}

func newConv(pc proto.Conv) *conv {
	c := &conv{id: pc.ID, members: pc.Members}
	if pc.Name != nil {
		c.name = *pc.Name
	}
	return c
}

func (a *app) addConv(pc proto.Conv) {
	c := a.byID(pc.ID)
	if c == nil {
		c = newConv(pc)
		a.convs = append(a.convs, c)
		if a.title(c) != a.opening {
			a.show("* new conversation: %s", a.title(c))
		}
	}
	if a.title(c) == a.opening {
		a.opening = ""
		a.open(c)
	}
}

// addMsg stores m and, if notify is set, shows it. Duplicates, which
// happen where sync and live pushes overlap, are dropped.
func (a *app) addMsg(m proto.Message, notify bool) {
	c := a.byID(m.ConvID)
	if c == nil {
		a.show("message for unknown conversation %d", m.ConvID)
		return
	}
	i, dup := slices.BinarySearchFunc(c.msgs, m.ID,
		func(x proto.Message, id int64) int { return cmp.Compare(x.ID, id) })
	if dup {
		return
	}
	c.msgs = slices.Insert(c.msgs, i, m)
	a.lastID = max(a.lastID, m.ID)
	if !notify {
		return
	}
	t := time.UnixMilli(m.TS)
	if c == a.cur {
		a.showAt(t, "%s: %s", m.Sender, m.Text)
		return
	}
	c.unread, a.last = c.unread+1, c
	a.rl.SetPrompt(a.prompt())
	if c.name != "" {
		a.showAt(t, "[%s] %s: %s", c.name, m.Sender, m.Text)
	} else {
		a.showAt(t, "[%s]: %s", a.title(c), m.Text) // title is the sender
	}
}

func (a *app) presence(p proto.Presence) {
	a.online[p.User] = p.Online
	state := "offline"
	if p.Online {
		state = "online"
	}
	a.show("* %s is %s", p.User, state)
}

func (a *app) handle(line string) (quit bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !strings.HasPrefix(line, "/") {
		if a.cur == nil {
			a.show("nothing open: /o <name>")
			return false
		}
		// Nothing is printed now: the line appears when the server
		// echoes it back as new_msg.
		err := a.send(proto.TypeSendMsg,
			proto.SendMsg{ConvID: a.cur.id, Text: line})
		if err != nil {
			a.show("error: %v", err)
		}
		return false
	}
	f := strings.Fields(line)
	switch f[0] {
	case "/o":
		c := a.last
		if len(f) > 1 {
			c = a.find(f[1])
		}
		if c == nil {
			a.show("no such conversation (see /c)")
			break
		}
		a.open(c)
	case "/x":
		if a.cur == nil {
			a.show("nothing open")
			break
		}
		a.show("-- closed %s --", a.title(a.cur))
		a.cur = nil
		a.rl.SetPrompt(a.prompt())
	case "/c":
		for _, c := range a.convs {
			line := a.title(c)
			if c == a.cur {
				line += " (open)" // "*" is reserved for events
			}
			if c.unread > 0 {
				line += fmt.Sprintf(" (%d new)", c.unread)
			}
			a.show("%s", line)
		}
	case "/dm":
		if len(f) != 2 {
			a.show("usage: /dm <user>")
			break
		}
		a.create(f[1], proto.CreateConv{Members: f[1:]})
	case "/g":
		if len(f) < 3 {
			a.show("usage: /g <name> <user>...")
			break
		}
		a.create(f[1], proto.CreateConv{Members: f[2:], Name: f[1]})
	case "/w":
		var on []string
		for u, ok := range a.online {
			if ok {
				on = append(on, u)
			}
		}
		slices.Sort(on)
		a.show("online: %s", strings.Join(on, ", "))
	case "/q":
		return true
	case "/help", "/h":
		fmt.Fprintln(a.rl.Stdout(), help)
	default:
		a.show("unknown command, try /help")
	}
	return false
}

// create asks the server for a conversation and opens it once the
// server confirms with conv_added. For an existing DM the server answers
// with that DM, so /dm also just opens one.
func (a *app) create(title string, req proto.CreateConv) {
	if err := a.send(proto.TypeCreateConv, req); err != nil {
		a.show("error: %v", err)
		return
	}
	a.opening = title
}

func main() {
	addr := flag.String("addr", "localhost:7777", "server address")
	user := flag.String("user", "", "username, registered on first login")
	flag.Parse()
	if *user == "" {
		fmt.Fprintln(os.Stderr, "usage: client -user <name> [-addr host:port]")
		os.Exit(2)
	}
	if err := run(*addr, *user); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(addr, user string) error {
	rl, err := readline.New("> ")
	if err != nil {
		return err
	}
	err = repl(rl, addr, user)
	return errors.Join(err, rl.Close())
}

func repl(rl *readline.Instance, addr, user string) error {
	pass, err := rl.ReadPassword("password: ")
	if err != nil {
		return err
	}
	a := &app{rl: rl, addr: addr, user: user, pass: string(pass)}
	conn, err := a.connect()
	if err != nil {
		return err
	}
	a.show("logged in as %s. /help for commands", user)
	go a.stayConnected(conn)
	for {
		line, err := rl.ReadLine()
		if errors.Is(err, io.EOF) || errors.Is(err, readline.ErrInterrupt) {
			return nil
		}
		if err != nil {
			return err
		}
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if a.handle(line) {
			return nil
		}
	}
}
