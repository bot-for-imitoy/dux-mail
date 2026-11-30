# Build output goes to bin/ only. Nothing executable may live in the repo root:
# a stale root-level binary is how people end up testing the wrong build.
BINDIR := bin
BINARY := $(BINDIR)/dmail
VERSION := $(shell sed -n 's/^var Version = "\(.*\)"$$/\1/p' internal/version/version.go)
DISTNAME := dux-mail-$(VERSION)

QMLTESTRUNNER ?= /usr/lib/qt6/bin/qmltestrunner
XVFB_RUN      ?= xvfb-run -a

GO     ?= go
PREFIX ?= /usr/local

# TAGS adds optional Go build tags. The only one that matters here is duxqt,
# which links the dux-qt-base runtime in-process; without it dmail falls back
# to the qml6 runtime and does not depend on that library at all.
TAGS ?=

.PHONY: all build test vet fmt check check-duxqt selftest demo clean install run-daemon qml-test dist pkg

all: check build

build:
	@mkdir -p $(BINDIR)
	$(GO) build -trimpath $(if $(TAGS),-tags "$(TAGS)",) -o $(BINARY) ./cmd/dmail

test:
	$(GO) test $(if $(TAGS),-tags "$(TAGS)",) ./... -count=1

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w ./cmd ./internal

# qml-test runs the QML unit and pixel tests under a headless X server.
# QML_XHR_ALLOW_FILE_READ=1 is required for Qt6 to let the snapshot loader read
# a file:// URL; the launcher sets the same variable for the real window.
qml-test:
	@command -v $(QMLTESTRUNNER) >/dev/null 2>&1 || { \
		echo "qmltestrunner not found; install qt6-declarative"; exit 1; }
	QML_XHR_ALLOW_FILE_READ=1 $(XVFB_RUN) $(QMLTESTRUNNER) \
		-input qml/tests -import qml

# check is what CI should run: formatting must be clean, then vet and tests.
check:
	@out=$$(gofmt -l ./cmd ./internal); \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	$(GO) test ./... -count=1
	$(MAKE) qml-test

# check-duxqt is check for the optional in-process dux-qt-base runtime.
# It needs libdux-qt-base + its pkg-config file; the default build does not.
check-duxqt:
	$(GO) vet -tags duxqt ./...
	$(GO) test -tags duxqt ./... -count=1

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

# dist packs the tracked tree into the release tarball the PKGBUILD consumes.
# It uses git archive, so only committed files ship: a dirty worktree cannot
# leak a stray binary or a credential into the package.
dist:
	@test -n "$(VERSION)" || { echo "could not read the version"; exit 1; }
	rm -rf dist/$(DISTNAME)
	mkdir -p dist
	git archive --prefix=$(DISTNAME)/ HEAD | tar -x -C dist
	tar -czf dist/$(DISTNAME).tar.gz -C dist $(DISTNAME)
	rm -rf dist/$(DISTNAME)
	@echo "dist/$(DISTNAME).tar.gz"

# pkg stages the tarball next to the PKGBUILD and builds the package.
#
# makepkg verifies runtime dependencies before building; on a machine that does
# not have dux-qt-base installed yet, pass the documented escape hatch:
#   make pkg MAKEPKG_FLAGS=--nodeps
MAKEPKG_FLAGS ?=
pkg: dist
	cp dist/$(DISTNAME).tar.gz packaging/
	cd packaging && makepkg -f $(MAKEPKG_FLAGS)

clean:
	rm -rf $(BINDIR) dmail dist packaging/src packaging/pkg packaging/*.tar.gz packaging/*.pkg.tar.zst
