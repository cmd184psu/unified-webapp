package api

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/client"
)

// seatMuxSocket reads a seat_mux setting of the form "termsvc:<absolute termd socket>" and
// returns the socket. Any other value (tmux, empty, a relative path) is not the terminal service.
func seatMuxSocket(seatMux string) (string, bool) {
	sock, ok := strings.CutPrefix(strings.TrimSpace(seatMux), "termsvc:")
	if !ok || sock == "" || !filepath.IsAbs(sock) {
		return "", false
	}
	return sock, true
}

// seatTerminalStarter returns how a seat's browser terminal is opened for the given seat_mux
// setting: through termd for the terminal service, otherwise through the startSeatTerminal seam
// (tmux in production).
func seatTerminalStarter(seatMux string) func(target string, cols, rows int) (terminalProcess, error) {
	if sock, ok := seatMuxSocket(seatMux); ok {
		return func(target string, cols, rows int) (terminalProcess, error) {
			return startTermsvcTerminal(sock, target, cols, rows)
		}
	}
	return func(target string, cols, rows int) (terminalProcess, error) {
		return startSeatTerminal(target, cols, rows)
	}
}

// termsvcTerminal is a seat session attached through termd. It speaks the same terminalProcess
// interface as a local pty, so the websocket handler does not care which multiplexer runs the seat.
type termsvcTerminal struct {
	cl     *client.Client
	conn   net.Conn
	name   string
	socket string

	done chan struct{}
	once sync.Once
}

// startTermsvcTerminal attaches to the named session on the termd socket. The session's screen is
// replayed first, so a person who opens the terminal sees what the seat has been doing.
func startTermsvcTerminal(socket, name string, cols, rows int) (terminalProcess, error) {
	cl, err := client.Dial(socket)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := cl.Attach(ctx, name, cols, rows, 0)
	if err != nil {
		cl.Close()
		return nil, err
	}
	return &termsvcTerminal{cl: cl, conn: conn, name: name, socket: socket, done: make(chan struct{})}, nil
}

func (t *termsvcTerminal) Read(b []byte) (int, error) {
	n, err := t.conn.Read(b)
	if err != nil {
		t.finish()
	}
	return n, err
}

func (t *termsvcTerminal) Write(b []byte) (int, error) { return t.conn.Write(b) }

func (t *termsvcTerminal) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return t.cl.Resize(ctx, t.name, cols, rows)
}

// Wait returns when the attach connection ends or the session is gone: it exited, was killed, or
// Close ran. It checks the session itself on a short timer, so it does not depend on anything
// reading from the terminal.
func (t *termsvcTerminal) Wait() error {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-t.done:
			return nil
		case <-tick.C:
			if t.sessionGone() {
				t.finish()
				return nil
			}
		}
	}
}

// sessionGone reports whether the seat's session no longer exists or has exited. A check on its own
// short connection keeps it clear of the resize calls on the terminal's control connection.
func (t *termsvcTerminal) sessionGone() bool {
	cl, err := client.Dial(t.socket)
	if err != nil {
		return true
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	dead, err := cl.Dead(ctx, t.name)
	return err != nil || dead
}

func (t *termsvcTerminal) finish() { t.once.Do(func() { close(t.done) }) }

// Close detaches. It never kills the seat's session.
func (t *termsvcTerminal) Close() error {
	_ = t.conn.Close()
	_ = t.cl.Close()
	t.finish()
	return nil
}
