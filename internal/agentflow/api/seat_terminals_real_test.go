// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/coord"

	"github.com/gorilla/websocket"
)

// TestSeatTerminalRealTmux proves the production attach path: a disposable
// tmux session survives detaching a browser viewer and can be reattached.
func TestSeatTerminalRealTmux(t *testing.T) {
	t.Skip("tmux is deprecated in AF; remove with UNIFIED-169")
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	name := fmt.Sprintf("af-seat-term-%d", time.Now().UnixNano())
	if out, err := exec.Command(bin, "new-session", "-d", "-s", name, "sh").CombinedOutput(); err != nil {
		t.Skipf("could not start a disposable tmux session: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command(bin, "kill-session", "-t", "="+name).Run() })

	e, _ := seatTerminalTestEnv(t, coord.RegistrySeat{Callsign: "real", Kind: coord.KindFreebuff, Where: name})
	srv := httptest.NewServer(e.mux)
	t.Cleanup(srv.Close)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/seats/real/terminal?cols=100&rows=30"

	dial := func() *websocket.Conn {
		conn, _, derr := websocket.DefaultDialer.Dial(url, nil)
		if derr != nil {
			t.Fatal(derr)
		}
		return conn
	}
	readUntil := func(conn *websocket.Conn, want string) {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
		for {
			_, data, rerr := conn.ReadMessage()
			if rerr != nil {
				t.Fatalf("reading %q: %v", want, rerr)
			}
			if strings.Contains(string(data), want) {
				return
			}
		}
	}

	first := dial()
	defer first.Close()
	readUntil(first, "$")
	if err := first.WriteMessage(websocket.BinaryMessage, []byte("echo seat-terminal-ok\r")); err != nil {
		t.Fatal(err)
	}
	readUntil(first, "seat-terminal-ok")
	_ = first.Close()

	if err := exec.Command(bin, "has-session", "-t", "="+name).Run(); err != nil {
		t.Fatalf("closing the viewer killed the tmux session: %v", err)
	}

	second := dial()
	defer second.Close()
	readUntil(second, "$")
}
