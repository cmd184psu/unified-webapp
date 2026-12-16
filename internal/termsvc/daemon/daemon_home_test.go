package daemon

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// startDaemonHomes is startDaemon with a homes root, set the way termd's
// -homes-root flag sets it.
func startDaemonHomes(t *testing.T, root string) (string, *Daemon) {
	t.Helper()
	dir, err := os.MkdirTemp("", "dh")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "t.sock")
	d := New(sock, 0, 0)
	d.HomesRoot = root
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = d.Serve(context.Background()) }()
	t.Cleanup(func() {
		d.Close()
		_ = os.Remove(sock)
		_ = os.Remove(dir)
	})
	return sock, d
}

// FR8/AC9 through the daemon: a client that sets Spec.Home gets that home as
// HOME, and a second session with another Home sees only its own files.
func TestDaemonCreateAppliesSpecHome(t *testing.T) {
	root := t.TempDir()
	sock, _ := startDaemonHomes(t, root)
	c := dialDaemon(t, sock)
	ctx := context.Background()

	alice := proto.Spec{Name: "alice", Home: "alice", Argv: []string{"/bin/sh", "-c", `printf 'home-is-%s\n' "$(basename "$HOME")"; : > "$HOME/alices-file"; cat`}}
	bob := proto.Spec{Name: "bob", Home: "bob", Argv: []string{"/bin/sh", "-c", `printf 'home-is-%s\n' "$(basename "$HOME")"; : > "$HOME/bobs-file"; ls "$HOME"; cat`}}
	if err := c.Create(ctx, alice); err != nil {
		t.Fatalf("create alice: %v", err)
	}
	if err := c.Create(ctx, bob); err != nil {
		t.Fatalf("create bob: %v", err)
	}
	waitForClientCapture(t, c, "alice", "home-is-alice")
	waitForClientCapture(t, c, "bob", "bobs-file")

	out, err := c.Capture(ctx, "bob", 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "alices-file") {
		t.Errorf("bob sees alice's file: %q", out)
	}
	if !strings.Contains(out, "home-is-bob") {
		t.Errorf("bob HOME is not its own home: %q", out)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", "alices-file")); err != nil {
		t.Errorf("alice's file not in her home: %v", err)
	}
	fi, err := os.Stat(filepath.Join(root, "alice"))
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("alice home mode = %v, %v; want 0700", fi, err)
	}
}

// A Home outside the root is refused and no session is left behind.
func TestDaemonCreateRejectsHomeOutsideRoot(t *testing.T) {
	root := t.TempDir()
	sock, _ := startDaemonHomes(t, root)
	c := dialDaemon(t, sock)
	ctx := context.Background()
	for _, home := range []string{"/etc/evil", "../escape", filepath.Join(root, "..", "escape")} {
		err := c.Create(ctx, proto.Spec{Name: "bad", Home: home, Argv: []string{"/bin/sh", "-c", "cat"}})
		if err == nil || !strings.Contains(err.Error(), "outside homes root") {
			t.Errorf("home %q: err = %v, want an outside-homes-root error", home, err)
		}
		if has, _ := c.Has(ctx, "bad"); has {
			t.Errorf("home %q: a session was created anyway", home)
		}
	}
}

// With no homes root configured, a session that asks for a Home is refused
// with an error that says why, instead of silently running with the daemon's HOME.
func TestDaemonCreateHomeWithoutHomesRoot(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	err := c.Create(context.Background(), proto.Spec{Name: "x", Home: "alice", Argv: []string{"/bin/sh", "-c", "cat"}})
	if err == nil || !strings.Contains(err.Error(), "homes root") {
		t.Fatalf("err = %v, want an error naming the missing homes root", err)
	}
}

// FR7/AC8: a session that prints without bound keeps at most
// DefaultScrollbackLines of scrollback, and the daemon's heap stays bounded.
func TestDaemonFloodStaysBounded(t *testing.T) {
	sock, d := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	flood := `awk 'BEGIN{for(i=0;i<200000;i++) print "line", i, "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}'; printf 'flood-done\n'; cat`
	if err := c.Create(ctx, proto.Spec{Name: "flood", Argv: []string{"/bin/sh", "-c", flood}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		out, err := c.Capture(ctx, "flood", 0)
		if err == nil && strings.Contains(out, "flood-done") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("flood never finished; last capture %q", out)
		}
		time.Sleep(50 * time.Millisecond)
	}

	s := d.session("flood")
	if s == nil {
		t.Fatal("flood session missing")
	}
	if got := s.VT.ScrollbackLen(); got > DefaultScrollbackLines {
		t.Errorf("scrollback = %d lines, want <= %d", got, DefaultScrollbackLines)
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 64<<20 {
		t.Errorf("heap grew %d MiB after a 200000-line flood, want < 64", grew>>20)
	}
}
