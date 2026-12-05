package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/coord"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type peerSeatFixture struct {
	ea, eb       *env
	srvA, srvB   *httptest.Server
	keyAtoB      string
	fake         *mux.Fake
	dataDir      string
	queueDir     string
	queueFile    string
	seatCallsign string
	session      string
}

func newPeerSeatFixture(t *testing.T) *peerSeatFixture {
	t.Helper()
	fake := &mux.Fake{}
	if err := fake.Create(context.Background(), mux.Spec{Name: "builder-seat", Argv: []string{"/bin/cat"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.KillAll)
	f := newPeerSeatFixtureWithMux(t, fake)
	f.fake = fake
	return f
}

func newPeerSeatFixtureWithMux(t *testing.T, mx mux.Multiplexer) *peerSeatFixture {
	t.Helper()
	ea, eb, srvA, srvB, keyAtoB, _ := pairPeers(t)
	dataDir := t.TempDir()
	queueDir := filepath.Join(dataDir, "queues")
	if err := os.MkdirAll(queueDir, 0o755); err != nil {
		t.Fatal(err)
	}
	queueFile := filepath.Join(queueDir, "builder.md")
	if err := os.WriteFile(queueFile, []byte("# Builder queue\n\n- TASK-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &coord.Config{
		QueueDir:  queueDir,
		StateFile: filepath.Join(dataDir, "state.json"),
		Seats:     []coord.Seat{{Callsign: "builder-seat", Session: "builder-seat", Nudge: true}},
	}
	if peers, err := eb.api.deps.Store.ListInboundPeers(t.Context()); err == nil && len(peers) > 0 {
		cfg.PeerSeatManagers = map[string]string{}
		for name, hash := range peers {
			cfg.PeerSeatManagers[name] = seatPairingID(hash)
		}
	}
	adapter := &seat.Adapter{
		Mux:      func(context.Context) (mux.Multiplexer, error) { return mx, nil },
		NudgeGap: time.Millisecond,
	}
	svc := &coord.Service{Cfg: cfg, Dir: dataDir, Watch: &coord.Watcher{Cfg: cfg, Screens: adapter}}
	if _, err := svc.SaveSeat(coord.RegistrySeat{
		Callsign: "builder-seat", Kind: coord.KindFreebuff, Where: "builder-seat", QueueFile: queueFile,
		Policy: coord.NudgePolicy{Enabled: true, Trigger: "idle", IdleMinutes: 60, MinGapMinutes: 60, MaxPerHour: 1},
	}); err != nil {
		t.Fatal(err)
	}
	eb.api.deps.Coord = svc
	return &peerSeatFixture{ea: ea, eb: eb, srvA: srvA, srvB: srvB, keyAtoB: keyAtoB,
		dataDir: dataDir, queueDir: queueDir, queueFile: queueFile, seatCallsign: "builder-seat", session: "builder-seat"}
}

func TestPeerSeatNudgeOnRealTmux(t *testing.T) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		if _, statErr := os.Stat("/opt/homebrew/bin/tmux"); statErr != nil {
			t.Skip("no tmux")
		}
		bin = "/opt/homebrew/bin/tmux"
	}
	sockDir, err := os.MkdirTemp("/tmp", "afps")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s")
	wrapper := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(wrapper, []byte(fmt.Sprintf("#!/bin/sh\nexec %s -S %s \"$@\"\n", bin, sock)), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Command(bin, "-S", sock, "kill-server").Run() })
	tm := &mux.Tmux{Bin: wrapper}
	ctx := context.Background()
	if err := tm.Create(ctx, mux.Spec{Name: "builder-seat", Dir: t.TempDir(),
		Argv: []string{"/bin/sh", "-c", `printf 'ready\n'; while IFS= read -r line; do printf 'read:%s\n' "$line"; done`},
		Env:  []string{"PATH=/usr/bin:/bin"}}); err != nil {
		t.Fatal(err)
	}
	f := newPeerSeatFixtureWithMux(t, tm)
	waitFor(t, "the disposable seat session", func() bool {
		s, _ := tm.Capture(ctx, "builder-seat", 0)
		return strings.Contains(s, "ready")
	})
	code, body := peerSeatRequest(t, f.srvB, http.MethodPost, "/api/peer/seats/"+f.seatCallsign+"/nudge",
		f.keyAtoB, map[string]string{"request_id": strings.Repeat("e", 32)})
	if code != http.StatusOK {
		t.Fatalf("real tmux nudge = %d: %s", code, body)
	}
	waitFor(t, "the submitted nudge line", func() bool {
		s, _ := tm.Capture(ctx, "builder-seat", 0)
		return strings.Contains(s, "read:"+seat.DefaultNudgeText)
	})
}

func peerSeatRequest(t *testing.T, srv *httptest.Server, method, path, key string, body any) (int, []byte) {
	t.Helper()
	var rd *strings.Reader
	if body == nil {
		rd = strings.NewReader("")
	} else {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(context.Background(), method, srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, readAll(resp)
}

func TestPeerSeatInventoryIsSanitized(t *testing.T) {
	f := newPeerSeatFixture(t)

	code, body := peerSeatRequest(t, f.srvB, http.MethodGet, "/api/peer/seats", f.keyAtoB, nil)
	if code != http.StatusOK {
		t.Fatalf("owning node list = %d: %s", code, body)
	}
	if !strings.Contains(string(body), `"queue_name":"builder.md"`) {
		t.Fatalf("queue basename missing: %s", body)
	}
	for _, leaked := range []string{f.dataDir, f.queueDir, "builder-seat:", "/bin/cat", "fake attach", "tmux attach"} {
		if strings.Contains(string(body), leaked) {
			t.Errorf("peer inventory leaks %q: %s", leaked, body)
		}
	}

	code, body = peerSeatRequest(t, f.srvA, http.MethodGet, "/api/peers/builder/seats", "", nil)
	if code != http.StatusOK {
		t.Fatalf("Mac list = %d: %s", code, body)
	}
	var out peerSeatListResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Node != "builder" {
		t.Fatalf("Mac list node = %q", out.Node)
	}
	found := false
	for _, s := range out.Seats {
		if s.Callsign != f.seatCallsign {
			continue
		}
		found = true
		if s.Status == "" {
			t.Fatal("Mac list has no seat status")
		}
	}
	if !found {
		t.Fatalf("Mac list lacks %s: %+v", f.seatCallsign, out)
	}
}

func TestPeerSeatNudgeIsIdempotentAndProxied(t *testing.T) {
	f := newPeerSeatFixture(t)
	id := strings.Repeat("a", 32)
	code, body := peerSeatRequest(t, f.srvB, http.MethodPost, "/api/peer/seats/"+f.seatCallsign+"/nudge",
		f.keyAtoB, map[string]string{"request_id": id})
	if code != http.StatusOK {
		t.Fatalf("direct nudge = %d: %s", code, body)
	}
	var result peerSeatNudgeResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Delivered || !result.Typed || result.Status != "delivered" {
		t.Fatalf("direct nudge = %+v", result)
	}
	typed := f.fake.TypedInto(f.session)
	if len(typed) != 3 {
		t.Fatalf("typed %v, want text and two Enters", typed)
	}

	code, body = peerSeatRequest(t, f.srvB, http.MethodPost, "/api/peer/seats/"+f.seatCallsign+"/nudge",
		f.keyAtoB, map[string]string{"request_id": id})
	if code != http.StatusOK {
		t.Fatalf("retry = %d: %s", code, body)
	}
	if got := f.fake.TypedInto(f.session); len(got) != len(typed) {
		t.Fatalf("retry typed again: %v", got)
	}

	macID := strings.Repeat("b", 32)
	code, body = peerSeatRequest(t, f.srvA, http.MethodPost,
		"/api/peers/builder/seats/"+f.seatCallsign+"/nudge", "", map[string]string{"request_id": macID})
	if code != http.StatusOK {
		t.Fatalf("Mac nudge = %d: %s", code, body)
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Delivered || result.RequestID != macID {
		t.Fatalf("Mac nudge = %+v", result)
	}
	code, body = peerSeatRequest(t, f.srvA, http.MethodPost,
		"/api/peers/builder/seats/"+f.seatCallsign+"/nudge", "", map[string]string{"request_id": macID})
	if code != http.StatusOK {
		t.Fatalf("Mac retry = %d: %s", code, body)
	}
	if got := f.fake.TypedInto(f.session); len(got) != len(typed)+3 {
		t.Fatalf("Mac retry typed again: %v", got)
	}
}

func TestPeerSeatPauseQueueAndDelete(t *testing.T) {
	f := newPeerSeatFixture(t)
	code, body := peerSeatRequest(t, f.srvB, http.MethodPatch, "/api/peer/seats/"+f.seatCallsign,
		f.keyAtoB, map[string]any{"policy": map[string]any{"paused": true}})
	if code != http.StatusOK {
		t.Fatalf("pause = %d: %s", code, body)
	}
	before := len(f.fake.TypedInto(f.session))
	code, body = peerSeatRequest(t, f.srvB, http.MethodPost, "/api/peer/seats/"+f.seatCallsign+"/nudge",
		f.keyAtoB, map[string]string{"request_id": strings.Repeat("c", 32)})
	if code != http.StatusOK || !strings.Contains(string(body), `"status":"paused"`) {
		t.Fatalf("paused nudge = %d: %s", code, body)
	}
	if got := f.fake.TypedInto(f.session); len(got) != before {
		t.Fatalf("paused nudge typed %v", got[before:])
	}

	code, body = peerSeatRequest(t, f.srvA, http.MethodGet,
		"/api/peers/builder/seats/"+f.seatCallsign+"/queue", "", nil)
	if code != http.StatusOK || !strings.Contains(string(body), "TASK-1") {
		t.Fatalf("Mac queue = %d: %s", code, body)
	}

	code, body = peerSeatRequest(t, f.srvB, http.MethodPost, "/api/peer/seats/"+f.seatCallsign+"/pause",
		f.keyAtoB, map[string]any{"paused": false})
	if code != http.StatusOK {
		t.Fatalf("resume = %d: %s", code, body)
	}
	code, body = peerSeatRequest(t, f.srvA, http.MethodDelete,
		"/api/peers/builder/seats/"+f.seatCallsign, "", nil)
	if code != http.StatusOK {
		t.Fatalf("Mac delete = %d: %s", code, body)
	}
	code, body = peerSeatRequest(t, f.srvB, http.MethodGet, "/api/peer/seats", f.keyAtoB, nil)
	if code != http.StatusOK || strings.Contains(string(body), f.seatCallsign) {
		t.Fatalf("deleted seat still listed = %d: %s", code, body)
	}
}

func TestPeerSeatLostNudgeReplyStaysUncertainUntilRetried(t *testing.T) {
	f := newPeerSeatFixture(t)
	var drop atomic.Bool
	drop.Store(true)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if drop.CompareAndSwap(true, false) && r.URL.Path == "/api/peer/seats/"+f.seatCallsign+"/nudge" {
			rec := httptest.NewRecorder()
			f.eb.mux.ServeHTTP(rec, r)
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		f.eb.mux.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	p, err := f.ea.st.GetPeer(t.Context(), "builder")
	if err != nil {
		t.Fatal(err)
	}
	p.BaseURL = proxy.URL
	if err := f.ea.st.UpsertPeer(t.Context(), p); err != nil {
		t.Fatal(err)
	}

	id := strings.Repeat("d", 32)
	code, body := peerSeatRequest(t, f.srvA, http.MethodPost,
		"/api/peers/builder/seats/"+f.seatCallsign+"/nudge", "", map[string]string{"request_id": id})
	if code != http.StatusBadGateway || !strings.Contains(string(body), `"status":"uncertain"`) {
		t.Fatalf("lost reply = %d: %s", code, body)
	}
	typed := f.fake.TypedInto(f.session)
	if len(typed) != 3 {
		t.Fatalf("first delivery typed %v", typed)
	}
	code, body = peerSeatRequest(t, f.srvA, http.MethodPost,
		"/api/peers/builder/seats/"+f.seatCallsign+"/nudge", "", map[string]string{"request_id": id})
	if code != http.StatusOK || !strings.Contains(string(body), `"status":"delivered"`) {
		t.Fatalf("reconcile = %d: %s", code, body)
	}
	if got := f.fake.TypedInto(f.session); len(got) != len(typed) {
		t.Fatalf("reconcile typed again: %v", got)
	}
}

func TestPeerSeatRoutesNeedKeyAndPeersEnabled(t *testing.T) {
	e := newEnv(t, envOpt{})
	code, body := peerSeatRequest(t, httptest.NewServer(e.mux), http.MethodGet, "/api/peer/seats", "", nil)
	if code != http.StatusNotFound {
		t.Fatalf("peers disabled = %d: %s", code, body)
	}
	enablePeers(t, e)
	srv := httptest.NewServer(e.mux)
	t.Cleanup(srv.Close)
	code, body = peerSeatRequest(t, srv, http.MethodGet, "/api/peer/seats", "not-a-key", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("bad key = %d: %s", code, body)
	}
}

func TestPeerSafeTextRemovesTerminalAccess(t *testing.T) {
	got := peerSafeText("run tmux attach -t builder-seat; see /Users/alice/queue.md")
	if strings.Contains(got, "builder-seat") || strings.Contains(got, "/Users/") || strings.Contains(got, "tmux attach") {
		t.Fatalf("sanitized text = %q", got)
	}
}

func TestDeclaredSeatProviderRegistrationAndClear(t *testing.T) {
	f := newPeerSeatFixture(t)
	cfg := &coord.Config{QueueDir: t.TempDir(), StateFile: filepath.Join(t.TempDir(), "state.json")}
	f.ea.api.deps.Coord = &coord.Service{Dir: t.TempDir(), Cfg: cfg, Watch: &coord.Watcher{Cfg: cfg}}
	req := func(method, path string, body map[string]string, want int) []byte {
		t.Helper()
		code, data := peerSeatRequest(t, f.srvA, method, path, "", body)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, path, code, data)
		}
		return data
	}
	local := "/api/seats/external"
	peer := "/api/peers/builder/seats/shared"
	req("POST", local, map[string]string{"callsign": "shared", "where": "shared", "kind": "freebuff", "provider": "freebuff"}, 200)
	req("PUT", peer, map[string]string{"where": "shared", "kind": "freebuff", "provider": "peer service"}, 200)
	req("PATCH", local+"/shared", map[string]string{"where": "same-local"}, 200)
	req("PATCH", peer, map[string]string{"where": "same-peer"}, 200)
	for _, tc := range []struct{ path, want, session string }{{"/api/seats/shared/terminal/info", "freebuff", "same-local"}, {peer + "/terminal/info", "peer service", "same-peer"}} {
		info := decode[seatTerminalInfo](t, req("GET", tc.path, nil, 200))
		if info.DeclaredProvider != tc.want || info.Kind != "freebuff" || info.Session != tc.session {
			t.Fatalf("wrong terminal identity: %+v", info)
		}
	}
	for _, path := range []string{local + "/shared", peer} {
		req("PATCH", path, map[string]string{"provider": "invalid\nline"}, 400)
		req("PATCH", path, map[string]string{"provider": strings.Repeat("x", 81)}, 400)
		req("PATCH", path, map[string]string{"provider": ""}, 200)
	}
	for _, svc := range []*coord.Service{f.ea.api.deps.Coord, f.eb.api.deps.Coord} {
		r, err := coord.LoadRegistry(filepath.Join(svc.Dir, coord.RegistryFile))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, s := range r.Seats {
			if s.Callsign == "shared" {
				found = true
				if s.Provider != "" || s.Kind != coord.KindFreebuff {
					t.Fatalf("wrong cold persisted seat: %+v", s)
				}
			}
		}
		if !found {
			t.Fatal("lost shared seat")
		}
	}
}

func TestLegacyPeerCannotSilentlyDiscardProvider(t *testing.T) {
	f := newPeerSeatFixture(t)
	var writes atomic.Int32
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes.Add(1)
		}
		writeJSON(w, 200, map[string]any{"node": "builder", "seats": []any{}})
	}))
	defer old.Close()
	ctx := t.Context()
	p, err := f.ea.api.deps.Store.GetPeer(ctx, "builder")
	if err != nil {
		t.Fatal(err)
	}
	p.BaseURL = old.URL
	if err = f.ea.api.deps.Store.UpsertPeer(ctx, p); err != nil {
		t.Fatal(err)
	}
	code, _ := peerSeatRequest(t, f.srvA, "PATCH", "/api/peers/builder/seats/shared", "", map[string]string{"provider": "new"})
	if code != 409 || writes.Load() != 0 {
		t.Fatalf("legacy status %d, writes %d", code, writes.Load())
	}
}

func TestPeerNudgeReceiptsSeparateDirectionAndPairingAfterReopen(t *testing.T) {
	dir := t.TempDir()
	j := newPeerSeatJournal(dir)
	peer := "laptop"
	id := strings.Repeat("a", 32)
	incomingPairing := seatPairingID("incoming-hash")
	outgoingPairing := seatPairingID("outgoing-hash")
	inRef := peerSeatRequestRef{direction: "incoming", peer: peer, id: id, pairingID: incomingPairing}
	outRef := peerSeatRequestRef{direction: "outgoing", peer: peer, id: id, pairingID: outgoingPairing}

	cur, replay, err := j.begin(inRef, "builder-seat", "nudge")
	if err != nil || replay {
		t.Fatalf("begin incoming: %v replay=%v", err, replay)
	}
	res := peerSeatReceipt{Peer: peer, ID: id, Callsign: "builder-seat", Action: "nudge", Status: "delivered", Delivered: true, Typed: true, At: time.Now().UTC()}
	if err := j.finish(inRef, res); err != nil {
		t.Fatal(err)
	}
	cur2, replay2, err := j.begin(outRef, "builder-seat", "nudge")
	if err != nil || replay2 {
		t.Fatalf("begin outgoing: %v replay=%v", err, replay2)
	}
	_ = cur
	_ = cur2
	res2 := peerSeatReceipt{Peer: peer, ID: id, Callsign: "builder-seat", Action: "nudge", Status: "delivered", Delivered: true, Typed: true, At: time.Now().UTC()}
	if err := j.finish(outRef, res2); err != nil {
		t.Fatal(err)
	}

	j2 := newPeerSeatJournal(dir)
	rIn, replayIn, err := j2.begin(inRef, "builder-seat", "nudge")
	if err != nil || !replayIn {
		t.Fatalf("reopen incoming: %v replay=%v", err, replayIn)
	}
	if rIn.Direction != "incoming" || rIn.PairingID != incomingPairing {
		t.Fatalf("incoming receipt = %+v", rIn)
	}
	rOut, replayOut, err := j2.begin(outRef, "builder-seat", "nudge")
	if err != nil || !replayOut {
		t.Fatalf("reopen outgoing: %v replay=%v", err, replayOut)
	}
	if rOut.Direction != "outgoing" || rOut.PairingID != outgoingPairing {
		t.Fatalf("outgoing receipt = %+v", rOut)
	}
	if rIn.Direction == rOut.Direction {
		t.Fatal("directions not separate")
	}

	// ambiguous legacy entry becomes a conflict
	legacy := map[string]peerSeatReceipt{
		peer + "|" + id: {Peer: peer, ID: id, Callsign: "builder-seat", Action: "nudge", Status: "delivered", At: time.Now().UTC()},
	}
	b, _ := json.MarshalIndent(legacy, "", " ")
	if err := os.WriteFile(filepath.Join(dir, peerSeatReceiptFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	j3 := newPeerSeatJournal(dir)
	if _, _, err := j3.begin(inRef, "builder-seat", "nudge"); !errors.Is(err, errPeerSeatRequestConflict) {
		t.Fatalf("legacy err = %v, want conflict", err)
	}
}

func TestPeerSeatManagementRequiresExplicitAccess(t *testing.T) {
	f := newPeerSeatFixture(t)
	if f.eb.api.deps.Coord != nil && f.eb.api.deps.Coord.Cfg != nil {
		f.eb.api.deps.Coord.Cfg.PeerSeatManagers = nil
	}
	code, body := peerSeatRequest(t, f.srvB, http.MethodGet, "/api/peer/seats", f.keyAtoB, nil)
	if code != http.StatusForbidden || !strings.Contains(string(body), "seat-management access") {
		t.Fatalf("list = %d: %s", code, body)
	}
	before := len(f.fake.TypedInto(f.session))
	code, body = peerSeatRequest(t, f.srvB, http.MethodPost, "/api/peer/seats/"+f.seatCallsign+"/nudge", f.keyAtoB, map[string]string{"request_id": strings.Repeat("e", 32)})
	if code != http.StatusForbidden || !strings.Contains(string(body), "seat-management access") {
		t.Fatalf("nudge = %d: %s", code, body)
	}
	if got := len(f.fake.TypedInto(f.session)); got != before {
		t.Fatalf("denied nudge typed %d, want %d", got, before)
	}
	code, body = peerSeatRequest(t, f.srvA, http.MethodGet, "/api/peers/builder/seats", "", nil)
	if code != http.StatusForbidden {
		t.Fatalf("proxy list = %d: %s", code, body)
	}
}

func TestPeerSeatGrantDoesNotFollowReusedName(t *testing.T) {
	f := newPeerSeatFixture(t)
	code, body := peerSeatRequest(t, f.srvB, http.MethodGet, "/api/peer/seats", f.keyAtoB, nil)
	if code != http.StatusOK {
		t.Fatalf("granted list = %d: %s", code, body)
	}
	if f.eb.api.deps.Coord != nil && f.eb.api.deps.Coord.Cfg != nil {
		f.eb.api.deps.Coord.Cfg.PeerSeatManagers["laptop"] = seatPairingID("stale-pairing-id")
	}
	code, body = peerSeatRequest(t, f.srvB, http.MethodGet, "/api/peer/seats", f.keyAtoB, nil)
	if code != http.StatusForbidden || !strings.Contains(string(body), "seat-management access") {
		t.Fatalf("stale grant list = %d: %s", code, body)
	}
}

// recordingSeatControl is a fake engine.SeatControl that records Answer and
// Cancel calls so a test can assert a denied stage never reaches the seat.
type recordingSeatControl struct {
	mu        sync.Mutex
	isSeat    map[string]bool
	answered  []int64
	cancelled []int64
}

func newRecordingSeatControl() *recordingSeatControl {
	return &recordingSeatControl{isSeat: map[string]bool{"freebuff_seat": true, "botchat_seat": true}}
}

func (r *recordingSeatControl) IsSeat(apiType string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isSeat == nil {
		return apiType == "freebuff_seat" || apiType == "botchat_seat"
	}
	return r.isSeat[apiType]
}

func (r *recordingSeatControl) Alive(context.Context, string, int64, string) bool { return true }

func (r *recordingSeatControl) Cancel(_ context.Context, _ string, stage int64, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancelled = append(r.cancelled, stage)
	return nil
}

func (r *recordingSeatControl) Answer(_ context.Context, _ string, stage int64, _ string, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answered = append(r.answered, stage)
	return nil
}

func (r *recordingSeatControl) Attach(context.Context, string, int64, string) string { return "" }

func (r *recordingSeatControl) Sweep(context.Context, func(int64) bool) error { return nil }

func (r *recordingSeatControl) Notices() []runner.SeatNotice { return nil }

func (r *recordingSeatControl) answeredStages() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]int64, len(r.answered))
	copy(out, r.answered)
	return out
}

func (r *recordingSeatControl) cancelledStages() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]int64, len(r.cancelled))
	copy(out, r.cancelled)
	return out
}

func TestPeerSeatStagesConfinedToGrantedProject(t *testing.T) {
	rec := newRecordingSeatControl()
	_, eb, srvA, srvB, keyAtoB, _ := pairPeersWithReceiver(t, envOpt{seats: rec})

	ctx := t.Context()
	// owning node backend that counts as a seat
	if err := eb.st.CreateBackend(ctx, "fixture", store.Backend{Name: "seat", Host: "", APIType: "freebuff_seat", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.CreateProject(ctx, "fixture", store.Project{Slug: "granted", RepoPath: repo(t), ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.CreateProject(ctx, "fixture", store.Project{Slug: "denied", RepoPath: repo(t), ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	eg, err := eb.st.CreateEffort(ctx, "fixture", "granted", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	ed, err := eb.st.CreateEffort(ctx, "fixture", "denied", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	grantedStage, err := eb.st.CreateStage(ctx, store.StageSpec{Effort: eg.ID, Role: "worker", Backend: "seat", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	deniedStage, err := eb.st.CreateStage(ctx, store.StageSpec{Effort: ed.ID, Role: "worker", Backend: "seat", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}

	grant := any(eb.st).(interface {
		SetPeerProjectAccess(context.Context, string, string, string, bool) error
	})
	if err := grant.SetPeerProjectAccess(ctx, "fixture", "laptop", "granted", true); err != nil {
		t.Fatal(err)
	}

	// list on owning node
	code, body := peerSeatRequest(t, srvB, http.MethodGet, "/api/peer/seat-stages", keyAtoB, nil)
	if code != http.StatusOK {
		t.Fatalf("owning list = %d: %s", code, body)
	}
	if !strings.Contains(string(body), fmt.Sprintf("%d", grantedStage.ID)) {
		t.Fatalf("granted stage missing: %s", body)
	}
	if strings.Contains(string(body), fmt.Sprintf("%d", deniedStage.ID)) {
		t.Fatalf("denied stage listed: %s", body)
	}

	// list on operator proxy
	code, body = peerSeatRequest(t, srvA, http.MethodGet, "/api/peers/builder/seat-stages", "", nil)
	if code != http.StatusOK {
		t.Fatalf("proxy list = %d: %s", code, body)
	}
	if !strings.Contains(string(body), fmt.Sprintf("%d", grantedStage.ID)) {
		t.Fatalf("proxy granted stage missing: %s", body)
	}
	if strings.Contains(string(body), fmt.Sprintf("%d", deniedStage.ID)) {
		t.Fatalf("proxy denied stage listed: %s", body)
	}

	// denied stage answer/cancel -> 404 no such stage, never reaches seat
	for _, tc := range []struct {
		path string
	}{
		{path: fmt.Sprintf("/api/peer/seat-stages/%d/answer", deniedStage.ID)},
		{path: fmt.Sprintf("/api/peer/seat-stages/%d/cancel", deniedStage.ID)},
	} {
		method := http.MethodPost
		var body any = map[string]string{"text": "go on"}
		if strings.HasSuffix(tc.path, "cancel") {
			body = map[string]any{}
		}
		c, b := peerSeatRequest(t, srvB, method, tc.path, keyAtoB, body)
		if c != http.StatusNotFound || !strings.Contains(string(b), "no such stage") {
			t.Fatalf("%s = %d: %s", tc.path, c, b)
		}
	}
	// nonexistent stage
	c, b := peerSeatRequest(t, srvB, http.MethodPost, "/api/peer/seat-stages/999999/answer", keyAtoB, map[string]string{"text": "go on"})
	if c != http.StatusNotFound || !strings.Contains(string(b), "no such stage") {
		t.Fatalf("nonexistent answer = %d: %s", c, b)
	}

	if len(rec.answeredStages()) != 0 {
		t.Fatalf("denied answer reached seat: %v", rec.answeredStages())
	}
	if len(rec.cancelledStages()) != 0 {
		t.Fatalf("denied cancel reached seat: %v", rec.cancelledStages())
	}

	// granted stage can be answered and reaches the seat
	c, b = peerSeatRequest(t, srvB, http.MethodPost, fmt.Sprintf("/api/peer/seat-stages/%d/answer", grantedStage.ID), keyAtoB, map[string]string{"text": "go on"})
	if c != http.StatusOK {
		t.Fatalf("granted answer = %d: %s", c, b)
	}
	if len(rec.answeredStages()) != 1 || rec.answeredStages()[0] != grantedStage.ID {
		t.Fatalf("granted answer did not reach seat: %v", rec.answeredStages())
	}

	// proxy denied path also 404 without reaching seat (via owning node)
	c, b = peerSeatRequest(t, srvA, http.MethodPost, fmt.Sprintf("/api/peers/builder/seat-stages/%d/cancel", deniedStage.ID), "", map[string]any{})
	if c != http.StatusNotFound {
		t.Fatalf("proxy denied cancel = %d: %s", c, b)
	}
}

func TestPeerSeatStagesRoutes(t *testing.T) {
	f := newPeerSeatFixture(t)
	code, body := peerSeatRequest(t, f.srvB, http.MethodGet, "/api/peer/seat-stages", f.keyAtoB, nil)
	if code != http.StatusOK {
		t.Fatalf("owning stage list = %d: %s", code, body)
	}
	code, body = peerSeatRequest(t, f.srvA, http.MethodGet, "/api/peers/builder/seat-stages", "", nil)
	if code != http.StatusOK {
		t.Fatalf("Mac stage list = %d: %s", code, body)
	}
	code, body = peerSeatRequest(t, f.srvA, http.MethodPost, "/api/peers/builder/seat-stages/999/answer", "", map[string]string{"text": "go on"})
	if code != http.StatusNotFound {
		t.Fatalf("Mac stage answer = %d: %s", code, body)
	}
	code, body = peerSeatRequest(t, f.srvB, http.MethodPost, "/api/peer/seat-stages/999/cancel", f.keyAtoB, map[string]any{})
	if code != http.StatusNotFound {
		t.Fatalf("owning stage cancel = %d: %s", code, body)
	}
}
