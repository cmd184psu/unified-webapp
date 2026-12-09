// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/coord"
	"cmd184psu/unified-webapp/internal/agentflow/store"

	"github.com/gorilla/websocket"
)

type fakeTerminalProcess struct {
	inputs  chan []byte
	outputs chan []byte
	resizes chan [2]int
	done    chan struct{}
	once    sync.Once
}

func newFakeTerminalProcess() *fakeTerminalProcess {
	return &fakeTerminalProcess{
		inputs: make(chan []byte, 8), outputs: make(chan []byte, 8), resizes: make(chan [2]int, 8), done: make(chan struct{}),
	}
}

func (f *fakeTerminalProcess) Read(p []byte) (int, error) {
	select {
	case b := <-f.outputs:
		return copy(p, b), nil
	case <-f.done:
		return 0, io.EOF
	}
}

func (f *fakeTerminalProcess) Write(p []byte) (int, error) {
	select {
	case f.inputs <- append([]byte(nil), p...):
		return len(p), nil
	case <-f.done:
		return 0, io.ErrClosedPipe
	}
}

func (f *fakeTerminalProcess) Resize(cols, rows int) error {
	select {
	case f.resizes <- [2]int{cols, rows}:
		return nil
	case <-f.done:
		return io.ErrClosedPipe
	}
}

func (f *fakeTerminalProcess) Wait() error {
	<-f.done
	return nil
}

func (f *fakeTerminalProcess) Close() error {
	f.once.Do(func() { close(f.done) })
	return nil
}

func seatTerminalTestEnv(t *testing.T, seat coord.RegistrySeat) (*env, string) {
	t.Helper()
	e := newEnv(t, envOpt{})
	e.api.deps.Coord = &coord.Service{Dir: t.TempDir()}
	queue := filepath.Join(t.TempDir(), "seat.md")
	seat.QueueFile = queue
	if _, err := e.api.deps.Coord.SaveSeat(seat); err != nil {
		t.Fatal(err)
	}
	return e, queue
}

func TestSeatTerminalInfoAndWebSocket(t *testing.T) {
	e, queue := seatTerminalTestEnv(t, coord.RegistrySeat{Callsign: "solar", Kind: coord.KindFreebuff, Where: "seat-test"})
	fake := newFakeTerminalProcess()
	oldStart := startSeatTerminal
	startSeatTerminal = func(target string, cols, rows int) (terminalProcess, error) {
		if target != "seat-test" {
			t.Fatalf("target = %q, want the registered seat", target)
		}
		if cols != 120 || rows != 30 {
			t.Fatalf("initial size = %dx%d, want 120x30", cols, rows)
		}
		return fake, nil
	}
	t.Cleanup(func() { startSeatTerminal = oldStart })

	infoRaw := e.ok(http.MethodGet, "/api/seats/solar/terminal/info", nil, http.StatusOK)
	info := decode[seatTerminalInfo](t, infoRaw)
	if info.Callsign != "solar" || info.Session != "seat-test" || info.QueueFile != queue || !info.Terminal {
		t.Fatalf("info = %+v", info)
	}

	srv := httptest.NewServer(e.mux)
	t.Cleanup(srv.Close)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/seats/solar/terminal?cols=120&rows=30"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	var status map[string]string
	if err := conn.ReadJSON(&status); err != nil {
		t.Fatal(err)
	}
	if status["type"] != "status" || status["state"] != "connected" {
		t.Fatalf("first frame = %v", status)
	}

	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-fake.inputs:
		if string(got) != "hello" {
			t.Fatalf("input = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("input did not reach the attach process")
	}

	fake.outputs <- []byte("welcome")
	mt, got, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if mt != websocket.BinaryMessage || string(got) != "welcome" {
		t.Fatalf("output = type %d %q", mt, got)
	}

	if err := conn.WriteJSON(map[string]any{"type": "resize", "cols": 90, "rows": 40}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-fake.resizes:
		if got != [2]int{90, 40} {
			t.Fatalf("resize = %v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resize did not reach the attach process")
	}

	if err := conn.WriteJSON(map[string]any{"type": "disconnect"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fake.done:
	case <-time.After(2 * time.Second):
		t.Fatal("disconnect did not close the attach process")
	}
}

func TestSeatTerminalGUISeatAllocatesNothing(t *testing.T) {
	e, _ := seatTerminalTestEnv(t, coord.RegistrySeat{Callsign: "opus-gui", Kind: coord.KindGUI, Where: "freemilk"})
	started := false
	oldStart := startSeatTerminal
	startSeatTerminal = func(string, int, int) (terminalProcess, error) {
		started = true
		return nil, nil
	}
	t.Cleanup(func() { startSeatTerminal = oldStart })

	info := decode[seatTerminalInfo](t, e.ok(http.MethodGet, "/api/seats/opus-gui/terminal/info", nil, http.StatusOK))
	if info.Terminal || info.Session != "freemilk" {
		t.Fatalf("GUI info = %+v", info)
	}
	code, _ := e.call(nil, http.MethodGet, "/api/seats/opus-gui/terminal", nil)
	if code != http.StatusConflict {
		t.Fatalf("GUI terminal = %d, want 409", code)
	}
	if started {
		t.Fatal("GUI seat started a terminal process")
	}
}

func TestSeatTerminalRejectsUnknownAndInvalidTarget(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.api.deps.Coord = &coord.Service{Dir: t.TempDir()}
	if _, err := e.api.deps.Coord.SaveSeat(coord.RegistrySeat{Callsign: "bad", Kind: coord.KindFreebuff, Where: "not a tmux target"}); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.call(nil, http.MethodGet, "/api/seats/missing/terminal/info", nil); code != http.StatusNotFound {
		t.Fatalf("missing seat = %d", code)
	}
	info := decode[seatTerminalInfo](t, e.ok(http.MethodGet, "/api/seats/bad/terminal/info", nil, http.StatusOK))
	if info.Terminal {
		t.Fatal("an invalid tmux target must not advertise a terminal")
	}
	code, _ := e.call(nil, http.MethodGet, "/api/seats/bad/terminal", nil)
	if code != http.StatusConflict {
		t.Fatalf("invalid target terminal = %d, want 409", code)
	}
}

func TestSeatTerminalPeerInfoRequiresPeerKey(t *testing.T) {
	e, _ := seatTerminalTestEnv(t, coord.RegistrySeat{Callsign: "solar", Kind: coord.KindFreebuff, Where: "seat-test"})
	// Peers are off in this fixture, so the peer route must fail closed without
	// ever starting a terminal.
	code, body := e.call(nil, http.MethodGet, "/api/peer/seats/solar/terminal/info", nil)
	if code == http.StatusOK {
		t.Fatalf("peer info without peers = %d %s", code, body)
	}
	if code == http.StatusInternalServerError {
		t.Fatalf("peer route returned a server error: %s", body)
	}
}

func TestSeatTerminalMetadataDecodesFromJSON(t *testing.T) {
	raw := []byte(`{"node":"builder","callsign":"solar","kind":"freebuff","provider":"freebuff","session":"solar","queue_file":"/q/solar.md","terminal":true}`)
	var got seatTerminalInfo
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Terminal || got.Node != "builder" {
		t.Fatalf("decoded = %+v", got)
	}
}

func TestSeatTerminalInfoQueueSeat(t *testing.T) {
	st, fake, m := newManagedSeatAPI(t)
	defer fake.KillAll()
	workdir := t.TempDir()
	seat := store.Seat{Callsign: "qs", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: workdir, Backend: "b", Profile: "freebuff", Session: "qsess", DesiredState: "running", Node: "local"}
	code, raw := managedRequest(t, m, "POST", "/api/seats/managed", seat)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, raw)
	}
	code, raw = managedRequest(t, m, "GET", "/api/seats/qs/terminal/info", nil)
	if code != http.StatusOK {
		t.Fatalf("queue seat terminal info = %d %s", code, raw)
	}
	info := decode[seatTerminalInfo](t, raw)
	if info.Callsign != "qs" || info.Session != "qsess" || !info.Terminal {
		t.Fatalf("info = %+v", info)
	}
	_ = st
}

func TestSeatTerminalInfoUnknownCallsign404(t *testing.T) {
	_, _, m := newManagedSeatAPI(t)
	code, _ := managedRequest(t, m, "GET", "/api/seats/nope/terminal/info", nil)
	if code != http.StatusNotFound {
		t.Fatalf("unknown callsign info = %d, want 404", code)
	}
	code, _ = managedRequest(t, m, "GET", "/api/seats/nope/terminal", nil)
	if code != http.StatusNotFound {
		t.Fatalf("unknown callsign terminal = %d, want 404", code)
	}
}
