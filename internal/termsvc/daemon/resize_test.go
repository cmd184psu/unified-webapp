package daemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// drawsItsLowestLine is a full-screen program in small: it draws its lowest line at the start and whenever it finds
// that its size is not what it was.
const drawsItsLowestLine = `draw() {
  set -- $(stty size)
  if [ "$1" != "$rows" ]; then rows=$1; printf '\033[%s;1Hlowest line of %s' "$rows" "$rows"; fi
}
trap draw WINCH
draw
while :; do sleep 0.05; done`

// A window that opens makes the terminal smaller and larger again at once. The program must still draw what the
// smaller screen cut off.
func TestTheLowestLineComesBackAfterAQuickChangeOfSize(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()
	spec := proto.Spec{Name: "drawn", Cols: 80, Rows: 30, Argv: []string{"/bin/bash", "-c", drawsItsLowestLine}}
	if err := c.Create(ctx, spec); err != nil {
		t.Fatal(err)
	}
	waitForClientCapture(t, c, "drawn", "lowest line of 30")
	for _, rows := range []int{27, 30} {
		if err := c.Resize(ctx, "drawn", 80, rows); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(resizeGap + 500*time.Millisecond)
	screen, err := c.Capture(ctx, "drawn", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screen, "lowest line of 30") {
		t.Fatalf("the lowest line is lost: %q", screen)
	}
}
