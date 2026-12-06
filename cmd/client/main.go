// Command client is the chat REPL. For now it talks to a fake server;
// the real connection replaces fakeServer next.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ergochat/readline"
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
	name    string // group name; "" for a DM, like null on the wire
	members []string
	unread  int
}

// app is the client state. The network goroutine and the REPL both use
// it, so every field after mu is guarded by mu.
type app struct {
	rl *readline.Instance

	mu     sync.Mutex
	me     string
	convs  []*conv
	cur    *conv // open conversation, nil when none is
	last   *conv // conversation of the latest incoming message
	online map[string]bool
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
	ts := time.Now().Format("15:04")
	fmt.Fprintf(a.rl.Stdout(), ts+" "+format+"\n", args...)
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
}

func (a *app) incoming(convName, sender, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.find(convName)
	if c == a.cur {
		a.show("%s: %s", sender, text)
		return
	}
	c.unread, a.last = c.unread+1, c
	a.rl.SetPrompt(a.prompt())
	if c.name != "" {
		a.show("[%s] %s: %s", c.name, sender, text)
	} else {
		a.show("[%s]: %s", a.title(c), text) // in a DM, title is the sender
	}
}

func (a *app) presence(user string, on bool) {
	a.mu.Lock()
	a.online[user] = on
	a.mu.Unlock()
	state := "offline"
	if on {
		state = "online"
	}
	a.show("* %s is %s", user, state)
}

// fakeServer plays a script of pushes, as if other people were chatting.
func (a *app) fakeServer() {
	script := []func(){
		func() { a.incoming("team", "bob", "morning!") },
		func() { a.presence("eve", true) },
		func() { a.incoming("dave", "dave", "hey, got a sec?") },
		func() { a.incoming("team", "eve", "hi all") },
		func() { a.incoming("dave", "dave", "ping") },
		func() { a.presence("bob", false) },
	}
	for i := 0; ; i++ {
		time.Sleep(4 * time.Second)
		script[i%len(script)]()
	}
}

func (a *app) handle(line string) (quit bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !strings.HasPrefix(line, "/") {
		if a.cur == nil {
			a.show("nothing open: /o <name>")
			return false
		}
		name := a.title(a.cur)
		go func() {
			time.Sleep(150 * time.Millisecond)
			a.incoming(name, a.me, line)
		}()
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
		if c := a.find(f[1]); c != nil && c.name == "" {
			a.open(c)
			break
		}
		a.convs = append(a.convs, &conv{members: []string{a.me, f[1]}})
		a.open(a.convs[len(a.convs)-1])
	case "/g":
		if len(f) < 3 {
			a.show("usage: /g <name> <user>...")
			break
		}
		if a.find(f[1]) != nil {
			a.show("name %q is taken", f[1])
			break
		}
		members := append([]string{a.me}, f[2:]...)
		a.convs = append(a.convs, &conv{name: f[1], members: members})
		a.open(a.convs[len(a.convs)-1])
	case "/w":
		var on []string
		for u, ok := range a.online {
			if ok {
				on = append(on, u)
			}
		}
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

func main() {
	rl, err := readline.New("> ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	a := &app{
		rl: rl,
		me: "alice",
		convs: []*conv{
			{name: "team", members: []string{"alice", "bob", "eve"}},
			{members: []string{"alice", "dave"}},
		},
		online: map[string]bool{"bob": true},
	}
	a.show("logged in as %s. /help for commands", a.me)
	go a.fakeServer()
	for {
		line, err := rl.ReadLine()
		if err == io.EOF || err == readline.ErrInterrupt {
			break
		}
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if a.handle(line) {
			break
		}
	}
	if err := rl.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
