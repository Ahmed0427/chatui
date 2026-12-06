# chatui

A small terminal chat: a Go server with SQLite, and a line-based REPL
client that works in narrow terminals. It has DMs, groups, live delivery,
offline sync, presence and multiple devices per user.

The full design is in [spec.md](spec.md). This file covers how to use it
and how the pieces fit together.

## Quick start

You need Go 1.24.4 or newer.

```sh
make server                # terminal 1: listens on :7777, uses chat.db
make client NAME=alice     # terminal 2
make client NAME=bob       # terminal 3
```

Each client asks for a password. A new username is registered on its first
login with that password. After that, the same password is required.

## Make targets

| Target          | What it does                                          |
|-----------------|-------------------------------------------------------|
| `make build`    | builds `bin/server` and `bin/client`                  |
| `make server`   | builds and runs the server                            |
| `make client`   | builds and runs a client; needs `NAME=<user>`         |
| `make test`     | runs all tests with the race detector                 |
| `make check`    | gofmt, go vet and tests, as run before each commit    |
| `make generate` | regenerates the sqlc code in `server/store/db`        |
| `make clean`    | removes `bin/`                                        |

Variables, with their defaults:

| Variable | Default          | Used by       | Meaning                    |
|----------|------------------|---------------|----------------------------|
| `LISTEN` | `:7777`          | `make server` | address the server binds   |
| `DB`     | `chat.db`        | `make server` | SQLite database file       |
| `ADDR`   | `localhost:7777` | `make client` | server the client dials    |
| `NAME`   | none             | `make client` | username to log in as      |

For example, to join a server on another machine:
`make client NAME=alice ADDR=192.168.1.20:7777`.

## Server

```sh
bin/server -addr :7777 -db chat.db
```

| Flag    | Default   | Meaning                                         |
|---------|-----------|-------------------------------------------------|
| `-addr` | `:7777`   | TCP address to listen on                        |
| `-db`   | `chat.db` | SQLite file; created with its tables if missing |

The server logs one line per connect, login, disconnect and error, using
`log/slog`. All data lives in the SQLite file, so stopping the server loses
nothing. Clients reconnect on their own when it comes back.

Traffic is plain TCP without TLS, so run it on a network you trust.

## Client

```sh
bin/client -user alice -addr localhost:7777
```

| Flag    | Default          | Meaning                                   |
|---------|------------------|-------------------------------------------|
| `-user` | required         | username, registered on first login       |
| `-addr` | `localhost:7777` | server address                            |

### Commands

| Command            | What it does                                        |
|--------------------|-----------------------------------------------------|
| `/o <name>`        | open a group, or the DM with that user              |
| `/o`               | open the chat of the latest incoming message        |
| `/x`               | close the open chat; the prompt goes back to `> `   |
| `/c`               | list chats, marking the open one and unread counts  |
| `/dm <user>`       | start a DM, or open it if it already exists         |
| `/g <name> <u..>`  | create a group called `name` with the given users   |
| `/w`               | show who is online                                  |
| `<text>`           | send text to the open chat                          |
| `/help`, `/h`      | print a short version of this list                  |
| `/q`, Ctrl-D       | quit the client                                     |

Usernames and group names share one namespace, so `/o <name>` always means
exactly one chat. Names are 2 to 16 characters of `a-z`, `0-9` and `_`.
Messages are 1 to 2000 characters. When you create a chat it opens once the
server confirms it; errors such as "name taken" are printed instead.

### Reading the screen

```
15:04 bob: morning!              message in the open conversation
15:04 [team] bob: hi             message in another group
15:04 [dave]: ping               message in another DM
15:04 * eve is online            event (presence, disconnects)
15:04 -- team (alice, bob) --    a conversation was opened
```

The prompt shows the open conversation and the total unread count, for
example `team (3)> `. With nothing open it is `> `, or `(3)> ` if there is
anything unread.

Your own messages appear when the server echoes them back, so a line on
screen means the server has stored it.

## Architecture

```mermaid
flowchart LR
  subgraph CL["client process, one per device"]
    direction TB
    KB["keyboard"] --> REPL["REPL goroutine<br/>rl.ReadLine, handle"]
    NET["network goroutine<br/>stayConnected, readLoop"]
    ST[("app state<br/>convs, msgs, online, cur<br/>guarded by app.mu")]
    TERM["terminal<br/>readline redraws the prompt"]
    REPL -- "commands" --> ST
    NET -- "dispatch frames" --> ST
    ST -- "show, SetPrompt" --> TERM
  end

  subgraph SV["server process"]
    direction TB
    ACC["Serve<br/>accept loop"]
    subgraph PC["per connection"]
      direction TB
      LOGIN["login<br/>10s deadline"]
      RL["readLoop<br/>ReadFrame, dispatch"]
      OUT[["out channel<br/>64 frames"]]
      WL["writeLoop<br/>the only writer to conn"]
      LOGIN --> RL
      RL -- "reply: may block" --> OUT
      OUT --> WL
    end
    H["handlers<br/>sync, create_conv, send_msg"]
    HUB["hub<br/>user id to devices<br/>RWMutex"]
    STORE["store<br/>sqlc queries, transactions"]
    DB[("SQLite<br/>chat.db")]
    ACC -- "go handleConn" --> LOGIN
    RL --> H
    H --> STORE
    STORE --> DB
    H -- "sendTo, sendAll" --> HUB
    HUB -- "send: never blocks" --> OUT
  end

  REPL -- "login, sync,<br/>create_conv, send_msg" --> RL
  WL -- "welcome, history, new_msg,<br/>conv_added, presence, error" --> NET
```

How to read it:

- **Wire format.** Every arrow between the two processes is a frame: a
  4-byte big-endian length, then one JSON envelope `{type, data}` of at
  most 64 KiB (`proto/`).
- **Client.** Two goroutines share one state struct under one mutex. The
  REPL turns input into requests. The network goroutine applies frames to
  the state and prints them. readline keeps a half-typed line intact while
  lines are printed above it.
- **Server, per connection.** `readLoop` handles requests one at a time,
  and `writeLoop` is the only goroutine that writes to the socket.
  Everything else puts frames on the `out` channel.
- **Two ways onto `out`.** Pushes from the hub use `send`, which never
  blocks: if a client's buffer is full it is dropped, so one slow client
  can't stall everyone. Answers to a client's own request use `reply`,
  which may block, so a big sync slows only that client.
- **Hub.** The only state shared between connections: which users are
  online, and on which devices. It fans out `new_msg`, `conv_added` and
  `presence`.
- **Store.** sqlc generates typed queries from `server/store/query.sql`.
  `store.go` adds the two steps that need a transaction: login with
  auto-register, and creating a conversation.

### A typical session

```mermaid
sequenceDiagram
  participant A as alice client
  participant S as server
  participant D as SQLite
  participant B as bob client
  A->>S: login {username, password}
  S->>D: find user, register if new
  S-->>B: presence {alice, online}
  S-->>A: welcome {convs, online}
  A->>S: sync {last_msg_id}
  S->>D: messages newer than last_msg_id
  S-->>A: history, split over 1..n frames
  A->>S: send_msg {conv_id, text}
  S->>D: check membership, insert message
  S-->>A: new_msg, the echo shown on screen
  S-->>B: new_msg
  Note over S,B: offline members get it on their next sync
```

## Layout

```
cmd/server/       server entry point: flags, open DB, listen
cmd/client/       REPL client: main.go (state, commands), conn.go (network)
proto/            framing and message types shared by both sides
server/           hub, per-connection loops, handlers
server/store/     schema, sqlc queries, transactions
server/store/db/  generated by sqlc, never edited by hand
```
