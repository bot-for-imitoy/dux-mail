# Build output goes to bin/ only. Nothing executable may live in the repo root:
# a stale root-level binary is how people end up testing the wrong build.
BINDIR := bin
BINARY := $(BINDIR)/dmail

GO     ?= go
PREFIX ?= /usr/local

.PHONY: all build test vet fmt check selftest demo clean install run-daemon

all: check build

build:
	@mkdir -p $(BINDIR)
	$(GO) build -trimpath -o $(BINARY) ./cmd/dmail

test:
	$(GO) test ./... -count=1

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w ./cmd ./internal

# check is what CI should run: formatting must be clean, then vet and tests.
check:
	@out=$$(gofmt -l ./cmd ./internal); \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	$(GO) test ./... -count=1

# selftest runs the full dial -> SELECT -> FETCH -> MIME chain against the
# built-in fake IMAP server, then starts a real daemon and exercises the IPC
# protocol end to end. No network, no credentials.
selftest: build
	./$(BINARY) selftest

# run-daemon starts a foreground daemon (Ctrl-C to stop).
run-daemon: build
	./$(BINARY) daemon

# demo shows the CLI against the fake server.
demo: build
	./$(BINARY) cli inbox --limit 5 --demo
	./$(BINARY) cli mailboxes --demo

install: build
	install -Dm755 $(BINARY) $(DESTDIR)$(PREFIX)/bin/$(BINARY)

clean:
	rm -rf $(BINDIR) dmail
