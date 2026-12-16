// Command termd runs the standalone terminal session daemon.
//
// It listens on a unix socket; clients (termctl, termsvc) connect over that
// socket. A later unified binary mode -role term runs this same daemon package.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os/signal"
	"syscall"

	"cmd184psu/unified-webapp/internal/termsvc/daemon"
)

func main() {
	socketPath := flag.String("socket-path", "/tmp/termd.sock", "unix socket path")
	dataDir := flag.String("data-dir", "", "data directory for termd state")
	homesRoot := flag.String("homes-root", "", "root directory for session homes")
	maxSessions := flag.Int("max-sessions", daemon.DefaultMaxSessions, "maximum sessions")
	ringBytes := flag.Int("ring-bytes", daemon.DefaultRingSize, "per-session ring buffer bytes")
	flag.Parse()

	// The daemon keeps no state directory and no homes root yet, so naming one
	// is an error rather than a silent no-op.
	if *dataDir != "" {
		log.Fatalf("termd: -data-dir is not supported by the daemon")
	}
	if *homesRoot != "" {
		log.Fatalf("termd: -homes-root is not supported by the daemon")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := serve(ctx, *socketPath, *maxSessions, *ringBytes); err != nil {
		log.Fatalf("termd: %v", err)
	}
}

// serve listens on socketPath and serves until ctx is cancelled, then removes
// the socket. A shutdown by signal returns nil.
func serve(ctx context.Context, socketPath string, maxSessions, ringBytes int) error {
	d := daemon.New(socketPath, maxSessions, ringBytes)
	if err := d.Listen(socketPath); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	log.Printf("termd: listening on %s", socketPath)

	err := d.Serve(ctx)
	if closeErr := d.Close(); closeErr != nil {
		return fmt.Errorf("close: %w", closeErr)
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
