package mux

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// countsItsDrawings says how often it has drawn its screen: at the start, and whenever its size changed.
const countsItsDrawings = `draw() {
  set -- $(stty size)
  [ "$1" = "$rows" ] && return
  rows=$1; n=$((n + 1)); printf '\033[2J\033[1;1Hdrawing %s of %s rows' "$n" "$rows"
}
trap draw WINCH
draw
while :; do sleep 0.05; done`

func showsSoon(t *testing.T, m Multiplexer, name, want string) {
	t.Helper()
	screen := ""
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if screen, _ = m.Capture(context.Background(), name, 0); strings.Contains(screen, want) {
			return
		}
	}
	t.Fatalf("the screen never shows %q: %q", want, screen)
}

func TestRedrawHasTheProgramDrawAgainAtTheSameSize(t *testing.T) {
	m := NewTermsvc(startTermd(t))
	ctx := context.Background()
	if err := m.Create(ctx, Spec{Name: "drawn", Argv: []string{"/bin/bash", "-c", countsItsDrawings}, Env: []string{"PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	showsSoon(t, m, "drawn", "drawing 1 of 24 rows")
	if err := Redraw(ctx, m, "drawn"); err != nil {
		t.Fatal(err)
	}
	showsSoon(t, m, "drawn", "drawing 3 of 24 rows")
	if err := Redraw(ctx, m, "nobody"); err == nil {
		t.Error("a session that does not exist was drawn again")
	}
}

// oldTermd answers like a terminal service that does not report the size of its sessions. It has one session, "seat".
type oldTermd struct {
	mu   sync.Mutex
	rows []float64 // of each change of size
}

func startOldTermd(t *testing.T) (*oldTermd, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ot")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	o := &oldTermd{}
	go o.serve(l)
	return o, sock
}

func (o *oldTermd) serve(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go o.answer(conn)
	}
}

func (o *oldTermd) answer(conn net.Conn) {
	defer conn.Close()
	lines := bufio.NewScanner(conn)
	for lines.Scan() {
		var ask map[string]any
		if json.Unmarshal(lines.Bytes(), &ask) != nil {
			return
		}
		reply := map[string]any{"ok": true, "sessions": []string{"seat"}, "has": ask["name"] == "seat"}
		if ask["op"] == nil {
			reply = map[string]any{"version": ask["version"]}
		}
		if ask["op"] == "resize" {
			o.mu.Lock()
			o.rows = append(o.rows, ask["rows"].(float64))
			o.mu.Unlock()
		}
		if json.NewEncoder(conn).Encode(reply) != nil {
			return
		}
	}
}

// A service that reports no size once made every job of a cut-off seat fail with "no such session".
func TestRedrawWorksWhenTheServiceDoesNotKnowTheSize(t *testing.T) {
	o, sock := startOldTermd(t)
	m := NewTermsvc(sock)
	if err := Redraw(context.Background(), m, "seat"); err != nil {
		t.Fatal(err)
	}
	o.mu.Lock()
	if len(o.rows) != 2 || o.rows[0] != drawnRows-1 || o.rows[1] != drawnRows {
		t.Errorf("the session was given %v rows, want %d and then %d", o.rows, drawnRows-1, drawnRows)
	}
	o.mu.Unlock()
	if err := Redraw(context.Background(), m, "nobody"); !errors.Is(err, ErrNoSession) {
		t.Errorf("a session that does not exist gave %v", err)
	}
}
