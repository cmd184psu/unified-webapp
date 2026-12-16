// Command termd runs the standalone terminal session daemon.
//
// It listens on a unix socket; clients (termctl, termsvc) connect over that
// socket. A later unified binary mode -role term runs this same daemon package.
package main

import (
	"context"
	"errors"
	"flag"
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

	if *dataDir != "" {
		log.Fatalf("termd: -data-dir is not supported by the daemon")
	}
	if *homesRoot != "" {
		log.Fatalf("termd: -homes-root is not supported by the daemon")
	}

	d := daemon.New(*socketPath, *maxSessions, *ringBytes)
	if err := d.Listen(*socketPath); err != nil {
		log.Fatalf("termd: listen: %v", err)
	}
	log.Printf("termd: listening on %s", *socketPath)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- d.Serve(ctx)
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("termd: serve: %v", err)
		}
	case <-ctx.Done():
		if err := <-serveErr; err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("termd: serve: %v", err)
		}
	}

	if err := d.Close(); err != nil {
		log.Printf("termd: close: %v", err)
	}
}
