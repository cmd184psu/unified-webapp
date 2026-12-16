package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/daemon"
	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func buildTermd(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "termd")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build termd: %v\n%s", err, out)
	}
	return bin
}

func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "termd")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func waitForSocket(t *testing.T, sock string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("socket %s never appeared", sock)
}

func stopTermd(t *testing.T, cmd *exec.Cmd, waitCh <-chan error) {
	t.Helper()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal termd: %v", err)
	}
	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("termd exit after SIGTERM: %v", err)
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-waitCh
		t.Fatal("termd did not exit after SIGTERM")
	}
}

func TestTermdBinaryStartsAndStopsOnSIGTERM(t *testing.T) {
	bin := buildTermd(t)
	sock := filepath.Join(socketDir(t), "t.sock")
	cmd := exec.Command(bin, "-socket-path", sock, "-max-sessions", "4", "-ring-bytes", "1024")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start termd: %v", err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	waitForSocket(t, sock)

	c, err := daemon.Dial(sock)
	if err != nil {
		_ = cmd.Process.Kill()
		<-waitCh
		t.Fatalf("handshake: %v", err)
	}
	spec := proto.Spec{Name: "ss", Argv: []string{"/bin/sh", "-c", "printf hi; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		c.Close()
		_ = cmd.Process.Kill()
		<-waitCh
		t.Fatalf("create: %v", err)
	}
	sessions, err := c.List(context.Background(), "")
	if err != nil || len(sessions) != 1 {
		c.Close()
		_ = cmd.Process.Kill()
		<-waitCh
		t.Fatalf("list: %v %v", sessions, err)
	}
	c.Close()

	stopTermd(t, cmd, waitCh)
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket not removed: %v", err)
	}
}

func TestTermdRejectsUnsupportedHomesRoot(t *testing.T) {
	bin := buildTermd(t)
	sock := filepath.Join(socketDir(t), "t.sock")
	cmd := exec.Command(bin, "-socket-path", sock, "-homes-root", t.TempDir())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("termd with -homes-root exited 0, output: %s", out)
	}
	if _, statErr := os.Stat(sock); !os.IsNotExist(statErr) {
		t.Fatalf("socket created despite unsupported flag: %v", statErr)
	}
}
