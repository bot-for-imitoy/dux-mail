// Command fakeimap runs the dux-mail test IMAP server as a standalone process.
//
// It exists so that acceptance testing can drive a real `dmail daemon` binary
// against a real socket without a real mailbox. It is a development tool: it
// speaks plaintext IMAP on loopback only and must never be exposed.
//
// Usage:
//
//	go run ./testdata/fakeimap                 # prints the address, waits for SIGINT
//	go run ./testdata/fakeimap -addr 127.0.0.1:1143
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"duxmail/internal/testmail"
)

func main() {
	addr := flag.String("addr", "", "listen address (default: random loopback port)")
	writeConfig := flag.String("write-config", "", "write a config.toml + credentials pair to this directory and exit")
	flag.Parse()

	srv, err := testmail.StartAt(*addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fakeimap: %v\n", err)
		os.Exit(1)
	}
	defer srv.Close()
	if err := srv.Seed(); err != nil {
		fmt.Fprintf(os.Stderr, "fakeimap: seed: %v\n", err)
		os.Exit(1)
	}

	if *writeConfig != "" {
		if err := srv.WriteFixture(*writeConfig); err != nil {
			fmt.Fprintf(os.Stderr, "fakeimap: write fixture: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "fakeimap: fixture written to %s (addr %s)\n", *writeConfig, srv.Addr)
		return
	}

	fmt.Printf("addr=%s\nuser=%s\n", srv.Addr, srv.User)
	os.Stdout.Sync()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
}
