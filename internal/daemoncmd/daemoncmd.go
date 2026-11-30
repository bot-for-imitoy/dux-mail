// Package daemoncmd implements the `dmail daemon` subcommand family.
package daemoncmd

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"duxmail/internal/daemon"
	"duxmail/internal/ipc"
)

// Run dispatches `dmail daemon ...`.
//
//	dmail daemon              run in the foreground
//	dmail daemon --background fork into the background after a health check
//	dmail daemon status       ask a running daemon for its status
//	dmail daemon stop         ask a running daemon to exit
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "status":
			return cmdStatus(args[1:], stdout, stderr)
		case "stop":
			return cmdStop(args[1:], stdout, stderr)
		}
	}

	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketPath := fs.String("socket", "", "Unix socket path (default $XDG_RUNTIME_DIR/dux-mail/sock)")
	configPath := fs.String("config", "", "config file path (default ~/.config/dux-mail/config.toml)")
	background := fs.Bool("background", false, "fork into the background and return once the socket answers")
	verbose := fs.Bool("verbose", false, "log every request")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *background {
		return spawnBackground(argsForChild(*socketPath, *configPath), stdout, stderr)
	}

	logger := log.New(stderr, "dmail: ", log.LstdFlags|log.Lmsgprefix)
	if *verbose {
		logger.SetPrefix("dmail[verbose]: ")
	}
	err := daemon.Run(daemon.Options{
		SocketPath: *socketPath,
		ConfigPath: *configPath,
		Logger:     logger,
	})
	if err != nil {
		return 1
	}
	return 0
}

// argsForChild rebuilds the flag list for a background child, dropping
// --background so it does not recurse.
func argsForChild(socketPath, configPath string) []string {
	args := []string{"daemon"}
	if socketPath != "" {
		args = append(args, "--socket", socketPath)
	}
	if configPath != "" {
		args = append(args, "--config", configPath)
	}
	return args
}

// spawnBackground re-executes this binary detached and waits for readiness.
func spawnBackground(childArgs []string, stdout, stderr io.Writer) int {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "daemon: locate own binary: %v\n", err)
		return 1
	}
	logPath := filepath.Join(os.TempDir(), "dmail-daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintf(stderr, "daemon: open log %s: %v\n", logPath, err)
		return 1
	}
	defer logFile.Close()

	cmd := exec.Command(self, childArgs...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "daemon: start background process: %v\n", err)
		return 1
	}

	// Confirm the child actually came up rather than claiming success blindly.
	socketPath := socketFromArgs(childArgs)
	client := ipc.NewClient(socketPath)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := client.Ping(); err == nil {
			fmt.Fprintf(stdout, "daemon started (pid %d)\n", cmd.Process.Pid)
			fmt.Fprintf(stdout, "socket: %s\n", socketPath)
			fmt.Fprintf(stdout, "log:    %s\n", logPath)
			return 0
		}
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Fprintf(stderr, "daemon: did not become ready within 10s; see %s\n", logPath)
	_ = cmd.Process.Kill()
	return 1
}

// socketFromArgs extracts --socket from a child argument list.
func socketFromArgs(args []string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--socket" {
			return args[i+1]
		}
	}
	p, err := ipc.SocketPathFor()
	if err != nil {
		return ""
	}
	return p
}

// cmdStatus prints daemon status, including the credential-backend warning.
func cmdStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("daemon status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketPath := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	path := *socketPath
	if path == "" {
		p, err := ipc.SocketPathFor()
		if err != nil {
			fmt.Fprintf(stderr, "status: %v\n", err)
			return 1
		}
		path = p
	}
	client := ipc.NewClient(path)
	var st ipc.StatusData
	if _, err := client.Call(ipc.MethodStatus, nil, &st); err != nil {
		fmt.Fprintf(stderr, "daemon is not running (%s): %v\n", path, err)
		return 1
	}
	fmt.Fprintf(stdout, "daemon running\n")
	fmt.Fprintf(stdout, "  pid:        %d\n", st.PID)
	fmt.Fprintf(stdout, "  uptime:     %ds\n", st.UptimeSec)
	fmt.Fprintf(stdout, "  protocol:   v%d\n", st.Version)
	fmt.Fprintf(stdout, "  socket:     %s\n", st.Socket)
	fmt.Fprintf(stdout, "  config:     %s\n", st.ConfigPath)
	fmt.Fprintf(stdout, "  accounts:   %d\n", len(st.Accounts))
	fmt.Fprintf(stdout, "  credential: %s\n", st.CredentialBackend)
	if !st.CredentialSecure {
		fmt.Fprintf(stdout, "\n  WARNING: %s\n", st.CredentialWarning)
		fmt.Fprintf(stdout, "  reason:  %s\n", st.CredentialReason)
	}
	return 0
}

// cmdStop asks the daemon to exit.
func cmdStop(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("daemon stop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketPath := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	path := *socketPath
	if path == "" {
		p, err := ipc.SocketPathFor()
		if err != nil {
			fmt.Fprintf(stderr, "stop: %v\n", err)
			return 1
		}
		path = p
	}
	client := ipc.NewClient(path)
	if _, err := client.Call(ipc.MethodShutdown, nil); err != nil {
		fmt.Fprintf(stderr, "daemon is not running (%s): %v\n", path, err)
		return 1
	}
	fmt.Fprintln(stdout, "shutdown requested")
	return 0
}

// DefaultSocketPath exposes the socket path for shell completion and docs.
func DefaultSocketPath() (string, error) { return ipc.SocketPathFor() }
