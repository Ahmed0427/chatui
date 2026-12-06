LISTEN ?= :7777
DB     ?= chat.db
ADDR   ?= localhost:7777

.PHONY: build server client android test check generate clean

build:
	go build -o bin/server ./cmd/server
	go build -o bin/client ./cmd/client

server: build
	bin/server -addr $(LISTEN) -db $(DB)

client: build
	@test -n "$(NAME)" || \
		{ echo "usage: make client NAME=<user> [ADDR=host:port]"; exit 2; }
	bin/client -addr $(ADDR) -user $(NAME)

# Building on the phone in Termux works too; this is for copying a binary.
android:
	GOOS=android GOARCH=arm64 go build -o bin/client-android ./cmd/client

test:
	go test -race ./...

check:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...
	go test ./...

# The first run compiles sqlc, which takes a few minutes.
generate:
	go generate ./server/store

clean:
	rm -rf bin
