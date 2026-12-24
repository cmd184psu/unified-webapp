package mux

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/daemon"
)

func startTermd(t *testing.T) string {
	t.Helper()
	return startTermdHomes(t, "")
}

// startTermdHomes is startTermd with a homes root, set the way termd's -homes-root flag sets it.
func startTermdHomes(t *testing.T, root string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ds")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	d := daemon.New(sock, 0, 0)
	d.HomesRoot = root
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = d.Serve(context.Background()) }()
	t.Cleanup(func() { d.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			if c, err := net.Dial("unix", sock); err == nil {
				c.Close()
				return sock
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon socket not ready")
	return sock
}

// startCountingProxy forwards a unix socket to upstream and records open connections.
func startCountingProxy(t *testing.T, upstream string, active *atomic.Int64) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "p.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go acceptProxy(ln, upstream, active)
	return sock
}

func acceptProxy(ln net.Listener, upstream string, active *atomic.Int64) {
	for {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		go proxyConn(client, upstream, active)
	}
}

func proxyConn(client net.Conn, upstream string, active *atomic.Int64) {
	defer client.Close()
	server, err := net.Dial("unix", upstream)
	if err != nil {
		return
	}
	defer server.Close()
	active.Add(1)
	defer active.Add(-1)
	done := make(chan struct{}, 2)
	go copyConn(server, client, done)
	go copyConn(client, server, done)
	<-done
}

func copyConn(dst, src net.Conn, done chan<- struct{}) {
	_, _ = io.Copy(dst, src)
	done <- struct{}{}
}

type termStep struct {
	op              string
	query           string
	dir             string
	argv            []string
	env             []string
	tags            map[string]string
	key             string
	text            string
	keys            []string
	history         int
	prefix          string
	wants           []string
	want            string
	wantList        []string
	wantBool        bool
	wantErr         error
	wantErrContains string
}

func checkTermErr(t *testing.T, step termStep, err error) {
	t.Helper()
	if step.wantErrContains != "" {
		if err == nil || !strings.Contains(err.Error(), step.wantErrContains) {
			t.Errorf("%s: err = %v, want containing %q", step.op, err, step.wantErrContains)
		}
		return
	}
	if !errors.Is(err, step.wantErr) {
		t.Errorf("%s: err = %v, want %v", step.op, err, step.wantErr)
	}
}

func assertTermStep(t *testing.T, m *Termsvc, ctx context.Context, name string, step termStep) {
	t.Helper()
	query := step.query
	if query == "" {
		query = name
	}
	switch step.op {
	case "create":
		checkTermErr(t, step, m.Create(ctx, Spec{Name: query, Dir: step.dir, Argv: step.argv, Env: step.env, Tags: step.tags}))
	case "sendtext":
		checkTermErr(t, step, m.SendText(ctx, query, step.text))
	case "sendkeys":
		checkTermErr(t, step, m.SendKeys(ctx, query, step.keys...))
	case "capture":
		out, err := m.Capture(ctx, query, step.history)
		checkTermErr(t, step, err)
		for _, want := range step.wants {
			if !strings.Contains(out, want) {
				t.Errorf("capture: missing %q in:\n%s", want, out)
			}
		}
	case "wait":
		waitForTermsvcCapture(t, m, query, step.wants)
	case "list":
		names, err := m.List(ctx, step.prefix)
		checkTermErr(t, step, err)
		if len(names) != len(step.wantList) {
			t.Errorf("list: got %v, want %v", names, step.wantList)
			return
		}
		for i := range names {
			if names[i] != step.wantList[i] {
				t.Errorf("list: got %v, want %v", names, step.wantList)
				return
			}
		}
	case "has":
		ok, err := m.Has(ctx, query)
		checkTermErr(t, step, err)
		if err == nil && ok != step.wantBool {
			t.Errorf("has(%s) = %v, want %v", query, ok, step.wantBool)
		}
	case "dead":
		dead, err := m.Dead(ctx, query)
		checkTermErr(t, step, err)
		if err == nil && dead != step.wantBool {
			t.Errorf("dead(%s) = %v, want %v", query, dead, step.wantBool)
		}
	case "tag":
		val, err := m.Tag(ctx, query, step.key)
		checkTermErr(t, step, err)
		if err == nil && val != step.want {
			t.Errorf("tag(%s, %s) = %q, want %q", query, step.key, val, step.want)
		}
	case "attach":
		if got := m.AttachCommand(name); got != step.want {
			t.Errorf("attach = %q, want %q", got, step.want)
		}
	case "kill":
		checkTermErr(t, step, m.Kill(ctx, query))
	default:
		t.Fatalf("unknown step %q", step.op)
	}
}

func waitForTermsvcCapture(t *testing.T, m *Termsvc, name string, wants []string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var out string
	for time.Now().Before(deadline) {
		var err error
		out, err = m.Capture(context.Background(), name, 50)
		if err == nil && containsAll(out, wants) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("capture never contained %v; got %q", wants, out)
}

func containsAll(s string, wants []string) bool {
	for _, want := range wants {
		if !strings.Contains(s, want) {
			return false
		}
	}
	return true
}

func TestTermsvcRoundTrip(t *testing.T) {
	sock := startTermd(t)
	m := &Termsvc{Socket: sock}
	ctx := context.Background()
	name := "af-test-termsvc-1-T1-9"
	t.Cleanup(func() { _ = m.Kill(ctx, name) })
	steps := []termStep{
		{op: "create", dir: t.TempDir(), argv: []string{"/bin/sh", "-c", `echo "secret=[$SECRET] keep=[$KEEP]"; read l; echo "got $l"; sleep 30`}, env: []string{"KEEP=yes", "PATH=/usr/bin:/bin"}, tags: map[string]string{"agentflow_stage": "9"}},
		{op: "has", wantBool: true},
		{op: "has", query: "af-test-termsvc-1", wantBool: false},
		{op: "tag", key: "agentflow_stage", want: "9"},
		{op: "sendtext", text: "hello; $(touch /tmp/never)"},
		{op: "sendkeys", keys: []string{"Enter"}},
		{op: "wait", wants: []string{"got hello"}},
		{op: "capture", history: 50, wants: []string{"got hello; $(touch /tmp/never)", "secret=[] keep=[yes]"}},
		{op: "list", prefix: "af-", wantList: []string{name}},
		{op: "dead", wantBool: false},
		{op: "attach", want: "termctl attach " + name},
		{op: "kill"},
		{op: "has", wantBool: false},
		{op: "kill"},
	}
	for _, step := range steps {
		assertTermStep(t, m, ctx, name, step)
	}
}

// A session created with a Home sees only that home: its HOME is the directory under the homes
// root, not the service's own, so its login files and settings are its own.
func TestTermsvcCreateGivesTheSessionItsOwnHome(t *testing.T) {
	root := t.TempDir()
	m := &Termsvc{Socket: startTermdHomes(t, root)}
	ctx := context.Background()
	name := "af-test-home-1"
	t.Cleanup(func() { _ = m.Kill(ctx, name) })
	if err := m.Create(ctx, Spec{Name: name, Home: "seat-a", Dir: t.TempDir(), Argv: []string{"/bin/sh", "-c", `printf 'home=[%s]\n' "$HOME"; sleep 30`}, Env: []string{"PATH=/usr/bin:/bin", "HOME=/somewhere/else"}}); err != nil {
		t.Fatal(err)
	}
	want := "home=[" + filepath.Join(root, "seat-a") + "]"
	var screen string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		screen, _ = m.Capture(ctx, name, 0)
		// The screen wraps a long path at its width; compare without the line breaks.
		if strings.Contains(strings.ReplaceAll(screen, "\n", ""), want) {
			return
		}
	}
	t.Fatalf("the session did not get its own home: want %q, screen %q", want, screen)
}

func TestTermsvcMissingSession(t *testing.T) {
	sock := startTermd(t)
	m := &Termsvc{Socket: sock}
	ctx := context.Background()
	steps := []termStep{
		{op: "capture", query: "nope", wantErr: ErrNoSession},
		{op: "dead", query: "nope", wantErr: ErrNoSession},
		{op: "tag", query: "nope", key: "k", wantErr: ErrNoSession},
		{op: "sendtext", query: "nope", text: "x", wantErr: ErrNoSession},
		{op: "sendkeys", query: "nope", keys: []string{"Enter"}, wantErr: ErrNoSession},
		{op: "has", query: "nope", wantBool: false},
		{op: "kill", query: "nope"},
	}
	for _, step := range steps {
		assertTermStep(t, m, ctx, "unused", step)
	}
}

func TestTermsvcInvalidNames(t *testing.T) {
	m := &Termsvc{Socket: filepath.Join(t.TempDir(), "absent.sock")}
	ctx := context.Background()
	steps := []termStep{
		{op: "create", query: "../x", argv: []string{"/bin/true"}},
		{op: "sendtext", query: "../x", text: "a"},
		{op: "sendkeys", query: "../x", keys: []string{"Enter"}},
		{op: "capture", query: "../x"},
		{op: "has", query: "../x"},
		{op: "dead", query: "../x"},
		{op: "tag", query: "../x", key: "k"},
		{op: "kill", query: "../x"},
	}
	for _, step := range steps {
		step.wantErrContains = "invalid session name"
		assertTermStep(t, m, ctx, "unused", step)
	}
}

func TestTermsvcClosesConnections(t *testing.T) {
	upstream := startTermd(t)
	var active atomic.Int64
	sock := startCountingProxy(t, upstream, &active)
	m := &Termsvc{Socket: sock}
	ctx := context.Background()
	for i := 0; i < 25; i++ {
		if ok, err := m.Has(ctx, "nope"); err != nil || ok {
			t.Fatalf("call %d: ok=%v err=%v", i, ok, err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for active.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := active.Load(); n > 1 {
		t.Fatalf("daemon has %d open connections after 25 calls", n)
	}
}

func TestTermsvcDeadAfterExit(t *testing.T) {
	sock := startTermd(t)
	m := &Termsvc{Socket: sock}
	ctx := context.Background()
	name := "af-test-termsvc-dead"
	t.Cleanup(func() { _ = m.Kill(ctx, name) })
	if err := m.Create(ctx, Spec{Name: name, Argv: []string{"/bin/sh", "-c", "echo done; exit 0"}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if dead, _ := m.Dead(ctx, name); dead {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	dead, err := m.Dead(ctx, name)
	if err != nil || !dead {
		t.Fatalf("dead=%v err=%v", dead, err)
	}
	screen, _ := m.Capture(ctx, name, 0)
	if !strings.Contains(screen, "done") {
		t.Fatalf("screen:\n%s", screen)
	}
	if ok, _ := m.Has(ctx, name); !ok {
		t.Fatal("Has should report exited session")
	}
	names, _ := m.List(ctx, "af-test-termsvc-dead")
	if len(names) != 1 {
		t.Fatalf("List = %v", names)
	}
}
