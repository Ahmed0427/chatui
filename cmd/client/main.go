// Chat REPL client. For now it talks to a fake server (fakeServer);
// the next step replaces that with a real TCP connection.
package main

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/ergochat/readline"
)

type conv struct {
	name    string // group name; "" for a DM (null on the wire)
	members []string
	unread  int
}

// title is how a conv is shown and opened: the group name, or the
// other member's username for a DM.
func (c *conv) title() string {
	if c.name != "" {
		return c.name
	}
	for _, m := range c.members {
		if m != me {
			return m
		}
	}
	return me
}

var (
	me    = "alice"
	mu    sync.Mutex // network goroutine and the REPL share state
	convs = []*conv{
		{name: "team", members: []string{"alice", "bob", "eve"}},
		{members: []string{"alice", "dave"}},
	}
	cur    *conv // open conversation, nil at start
	last   *conv // conv of the latest incoming message; "/o" jumps there
	online = map[string]bool{"bob": true}
	rl     *readline.Instance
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

// show prints a line ABOVE the prompt without destroying what the user
// is typing. This is the whole trick that makes a REPL chat usable.
func show(format string, a ...any) {
	ts := time.Now().Format("15:04")
	fmt.Fprintf(rl.Stdout(), ts+" "+format+"\n", a...)
}

// prompt is "team (3)> ": open conv, then total unread if any.
func prompt() string {
	total, p := 0, ""
	for _, c := range convs {
		total += c.unread
	}
	if cur != nil {
		p = cur.title()
	}
	if total > 0 {
		p += fmt.Sprintf(" (%d)", total)
	}
	return strings.TrimSpace(p) + "> "
}

func find(name string) *conv {
	for _, c := range convs {
		if c.title() == name {
			return c
		}
	}
	return nil
}

func open(c *conv) {
	cur, c.unread = c, 0
	rl.SetPrompt(prompt())
	show("-- %s (%s) --", c.title(), strings.Join(c.members, ", "))
}

// incoming is what the real client does on a new_msg push.
func incoming(convName, sender, text string) {
	mu.Lock()
	defer mu.Unlock()
	c := find(convName)
	if c == cur {
		show("%s: %s", sender, text)
		return
	}
	c.unread, last = c.unread+1, c
	rl.SetPrompt(prompt())
	if c.name != "" {
		show("[%s] %s: %s", c.name, sender, text)
	} else {
		show("[%s]: %s", c.title(), text) // DM: title == sender
	}
}

func presence(user string, on bool) {
	mu.Lock()
	online[user] = on
	mu.Unlock()
	state := "offline"
	if on {
		state = "online"
	}
	show("* %s is %s", user, state)
}

// fakeServer plays a script of pushes, as if other people were chatting.
func fakeServer() {
	script := []func(){
		func() { incoming("team", "bob", "morning!") },
		func() { presence("eve", true) },
		func() { incoming("dave", "dave", "hey, got a sec?") },
		func() { incoming("team", "eve", "hi all") },
		func() { incoming("dave", "dave", "ping") },
		func() { presence("bob", false) },
	}
	for i := 0; ; i++ {
		time.Sleep(4 * time.Second)
		script[i%len(script)]()
	}
}

func handle(line string) (quit bool) {
	mu.Lock()
	defer mu.Unlock()
	if !strings.HasPrefix(line, "/") {
		if cur == nil {
			show("nothing open: /o <name>")
			return false
		}
		// Real client: send send_msg, and print nothing yet.
		// The line appears when the server echoes new_msg back.
		name := cur.title()
		go func() { time.Sleep(150 * time.Millisecond); incoming(name, me, line) }()
		return false
	}
	f := strings.Fields(line)
	switch f[0] {
	case "/o":
		c := last
		if len(f) > 1 {
			c = find(f[1])
		}
		if c == nil {
			show("no such conversation (see /c)")
			break
		}
		open(c)
	case "/x":
		if cur == nil {
			show("nothing open")
			break
		}
		show("-- closed %s --", cur.title())
		cur = nil
		rl.SetPrompt(prompt())
	case "/c":
		for _, c := range convs {
			line := c.title()
			if c == cur {
				line += " (open)" // "*" is reserved for events
			}
			if c.unread > 0 {
				line += fmt.Sprintf(" (%d new)", c.unread)
			}
			show("%s", line)
		}
	case "/dm":
		if len(f) != 2 {
			show("usage: /dm <user>")
			break
		}
		if c := find(f[1]); c != nil && c.name == "" {
			open(c) // the server also returns an existing DM
			break
		}
		convs = append(convs, &conv{members: []string{me, f[1]}})
		open(convs[len(convs)-1])
	case "/g":
		if len(f) < 3 {
			show("usage: /g <name> <user>...")
			break
		}
		if find(f[1]) != nil {
			show("name %q is taken", f[1]) // real check is server side
			break
		}
		members := append([]string{me}, f[2:]...)
		convs = append(convs, &conv{name: f[1], members: members})
		open(convs[len(convs)-1])
	case "/w":
		var on []string
		for u, ok := range online {
			if ok {
				on = append(on, u)
			}
		}
		show("online: %s", strings.Join(on, ", "))
	case "/q":
		return true
	case "/help", "/h":
		fmt.Fprintln(rl.Stdout(), help)
	default:
		show("unknown command, try /help")
	}
	return false
}

func main() {
	var err error
	rl, err = readline.New(prompt())
	if err != nil {
		panic(err)
	}
	defer rl.Close()

	show("logged in as %s. /help for commands", me)
	go fakeServer()

	for {
		line, err := rl.ReadLine()
		if err == io.EOF || err == readline.ErrInterrupt {
			return
		}
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if handle(line) {
			return
		}
	}
}
