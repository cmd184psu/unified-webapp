package mux

import (
	"context"
	"strings"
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
