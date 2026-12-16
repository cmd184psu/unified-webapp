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
	homesRoot := flag.String("homes-root", "", "directory every session Spec.Home must resolve under (empty: sessions may not set a home)")
	maxSessions := flag.Int("max-sessions", daemon.DefaultMaxSessions, "maximum sessions")
	ringBytes := flag.Int("ring-bytes", daemon.DefaultRingSize, "per-session ring buffer bytes")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := serve(ctx, *socketPath, *homesRoot, *maxSessions, *ringBytes); err != nil {
		log.Fatalf("termd: %v", err)
	}
}

// serve listens on socketPath and serves until ctx is cancelled, then removes
// the socket. A shutdown by signal returns nil.
func serve(ctx context.Context, socketPath, homesRoot string, maxSessions, ringBytes int) error {
	d := daemon.New(socketPath, maxSessions, ringBytes)
	d.HomesRoot = homesRoot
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
