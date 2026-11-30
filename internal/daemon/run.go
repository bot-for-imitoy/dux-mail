package daemon

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"duxmail/internal/ipc"
)

// Run starts the daemon, serves until SIGINT/SIGTERM, and shuts down cleanly.
func Run(opts Options) error {
	if opts.Logger == nil {
		opts.Logger = log.New(os.Stderr, "dmail: ", log.LstdFlags)
	}
	d, err := New(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmail daemon: %v\n", err)
		return err
	}
	defer d.Close()

	socketPath, err := SocketPath(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmail daemon: %v\n", err)
		return err
	}
	d.opts.SocketPath = socketPath

	d.LogStartup(socketPath)

	ln, err := ipc.Listen(socketPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmail daemon: %v\n", err)
		return err
	}

	srv := &ipc.Server{
		SocketPath:   socketPath,
		Log:          opts.Logger,
		Handle:       d.Handle,
		HandleStream: d.HandleStream,
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	d.StartPolling()
	opts.Logger.Printf("ready; %d account(s) configured", len(d.resolver.Config().Accounts))

	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigc:
		opts.Logger.Printf("received %s, shutting down", sig)
	case <-d.ShutdownRequested():
		opts.Logger.Printf("shutdown requested over IPC, shutting down")
	case err := <-errc:
		if err != nil {
			opts.Logger.Printf("ipc server stopped: %v", err)
		}
	}

	if err := srv.Close(); err != nil {
		opts.Logger.Printf("close ipc server: %v", err)
	}
	opts.Logger.Printf("stopped")
	return nil
}
