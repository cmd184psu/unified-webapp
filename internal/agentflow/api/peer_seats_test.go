package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
		PeerSeatManagers: map[string]string{"laptop": seatPairingID(sha256Hex(keyAtoB))},
		QueueDir:         queueDir,
		StateFile:        filepath.Join(dataDir, "state.json"),
		Seats:            []coord.Seat{{Callsign: "builder-seat", Session: "builder-seat", Nudge: true}},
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
	t.Skip("tmux is deprecated in AF; remove with UNIFIED-169")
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
	code, body = peerSeatRequest(t, f.srvA, http.MethodPost, "/api/peers/builder/seat-stages/999/answer",
		"", map[string]string{"text": "go on"})
	if code != http.StatusNotFound {
		t.Fatalf("Mac stage answer = %d: %s", code, body)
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

func TestPeerSeatManagementRequiresExplicitAccess(t *testing.T) {
	f := newPeerSeatFixture(t)
	f.eb.api.deps.Coord.Cfg.PeerSeatManagers = nil
	for _, op := range []struct {
		method, path string
		body         any
	}{
		{"GET", "", nil}, {"GET", "/builder-seat/queue", nil}, {"PUT", "/extra", map[string]string{"kind": "freebuff", "where": "unused"}},
		{"PATCH", "/builder-seat", map[string]string{"where": "unused"}}, {"POST", "/builder-seat/pause", map[string]bool{"paused": true}},
		{"POST", "/builder-seat/nudge", map[string]string{"request_id": strings.Repeat("a", 32)}}, {"DELETE", "/builder-seat", nil},
	} {
		code, body := peerSeatRequest(t, f.srvA, op.method, "/api/peers/builder/seats"+op.path, "", op.body)
		if code != 403 || !strings.Contains(string(body), "seat-management access") {
			t.Fatalf("%s %s = %d %s", op.method, op.path, code, body)
		}
	}
	seat, found, err := f.eb.api.deps.Coord.Seat("builder-seat")
	if err != nil || !found || seat.Where != "builder-seat" || seat.Policy.Paused || len(f.fake.TypedInto(f.session)) != 0 {
		t.Fatal("denied operations changed the fake seat")
	}
}

type recordingSeatControl struct {
	answers, cancellations []int64
}

func (*recordingSeatControl) Sweep(context.Context, func(int64) bool) error        { return nil }
func (*recordingSeatControl) Alive(context.Context, string, int64, string) bool    { return true }
func (*recordingSeatControl) IsSeat(s string) bool                                 { return s == "freebuff_seat" }
func (*recordingSeatControl) Attach(context.Context, string, int64, string) string { return "" }
func (*recordingSeatControl) Notices() []runner.SeatNotice                         { return nil }
func (f *recordingSeatControl) Answer(_ context.Context, _ string, id int64, _, _ string) error {
	f.answers = append(f.answers, id)
	return nil
}
func (f *recordingSeatControl) Cancel(_ context.Context, _ string, id int64, _ string) error {
	f.cancellations = append(f.cancellations, id)
	return nil
}

func TestPeerSeatStagesConfinedToGrantedProject(t *testing.T) {
	ctl := &recordingSeatControl{}
	_, e, srvA, _, keyAtoB, _ := pairPeersWithReceiver(t, envOpt{seats: ctl})
	e.api.deps.Coord = &coord.Service{Cfg: &coord.Config{PeerSeatManagers: map[string]string{"laptop": seatPairingID(sha256Hex(keyAtoB))}}}
	ctx := t.Context()
	if err := e.st.CreateBackend(ctx, "fixture", store.Backend{Name: "fixture-seat", APIType: "freebuff_seat", Slots: 1}); err != nil {
		t.Fatal(err)
	}
	stage := func(project string) int64 {
		effort := seedVisibilityProject(t, e, project, "fixture")
		spec := store.StageSpec{Effort: effort, Role: "planner", Backend: "fixture-seat", Model: "fixture"}
		if project == "shared" {
			tasks, err := e.st.ListTasks(ctx, effort)
			if err != nil || len(tasks) != 1 {
				t.Fatal("missing fixture task", err)
			}
			attempt, err := e.st.StartAttempt(ctx, tasks[0].ID, "normal", t.TempDir(), "fixture")
			if err != nil {
				t.Fatal(err)
			}
			spec.Effort = 0
			spec.Attempt = attempt.ID
			spec.Role = "worker"
		}
		st, err := e.st.CreateStage(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		if err = e.st.StartStage(ctx, st.ID, "fixture"); err != nil {
			t.Fatal(err)
		}
		return st.ID
	}
	shared := stage("shared")
	private := stage("private")
	grant := func(allow bool) {
		if err := e.st.SetPeerProjectAccess(ctx, "fixture", "laptop", "shared", allow); err != nil {
			t.Fatal(err)
		}
	}
	list := func(want int) {
		code, body := peerSeatRequest(t, srvA, "GET", "/api/peers/builder/seat-stages", "", nil)
		var out struct{ Stages []peerSeatStageView }
		if code != 200 || json.Unmarshal(body, &out) != nil || len(out.Stages) != want || want == 1 && out.Stages[0].Stage != shared {
			t.Fatalf("stage list %d %s", code, body)
		}
	}
	act := func(id int64, action string, want int) {
		path := fmt.Sprintf("/api/peers/builder/seat-stages/%d/%s", id, action)
		code, body := peerSeatRequest(t, srvA, "POST", path, "", map[string]string{"text": "fixture answer"})
		if code != want || want == 404 && !strings.Contains(string(body), "no such stage") {
			t.Fatalf("%s = %d %s", path, code, body)
		}
	}
	list(0)
	grant(true)
	list(1)
	for _, id := range []int64{private, 99999} {
		act(id, "answer", 404)
		act(id, "cancel", 404)
	}
	if len(ctl.answers)+len(ctl.cancellations) != 0 {
		t.Fatal("denied request reached a seat")
	}
	e.api.deps.Coord.Cfg.PeerSeatManagers = nil
	act(shared, "answer", 200)
	grant(false)
	list(0)
	act(shared, "cancel", 404)
	grant(true)
	act(shared, "cancel", 200)
	list(0)
	if len(ctl.answers) != 1 || ctl.answers[0] != shared || len(ctl.cancellations) != 1 || ctl.cancellations[0] != shared {
		t.Fatal("unexpected fake seat actions")
	}
}

func TestPeerSeatSharesOnlyOwnerQueueFiles(t *testing.T) {
	f := newPeerSeatFixture(t)
	update := func(queue string, want int) {
		code, body := peerSeatRequest(t, f.srvA, "PATCH", "/api/peers/builder/seats/builder-seat", "", map[string]string{"queue_file": queue})
		if code != want {
			t.Fatalf("remote queue registration %d: %s", code, body)
		}
	}
	update("other.md", 200)
	target := filepath.Join(f.dataDir, "unshared.md")
	if err := os.WriteFile(target, []byte("fixture private note"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(f.queueDir, "other.md")); err != nil {
		t.Fatal(err)
	}
	update(target, 400)
	code, body := peerSeatRequest(t, f.srvA, "GET", "/api/peers/builder/seats/builder-seat/queue", "", nil)
	if code != 403 || strings.Contains(string(body), "fixture private note") {
		t.Fatalf("queue boundary %d", code)
	}
	code, _ = peerSeatRequest(t, f.srvA, "PATCH", "/api/peers/builder/seats/builder-seat", "", map[string]any{"policy": map[string]any{"templates": []string{"fixture"}}})
	if code != 400 || len(f.fake.TypedInto(f.session)) != 0 {
		t.Fatal("custom remote nudge template was accepted")
	}
}

// With no queue directory configured there is no boundary to check a path against, so reading a seat's queue is refused,
// never allowed through: a seat registered by the owner with a queue file elsewhere must not be readable by a peer.
func TestPeerSeatQueueReadFailsClosedWithoutAQueueDir(t *testing.T) {
	f := newPeerSeatFixture(t)
	outside := filepath.Join(f.dataDir, "outside-queue.md")
	if err := os.WriteFile(outside, []byte("fixture private note"), 0600); err != nil {
		t.Fatal(err)
	}
	// The owner's own registry entry points outside the directory (an operator edit, not a peer request).
	seat, found, err := f.eb.api.deps.Coord.Seat("builder-seat")
	if err != nil || !found {
		t.Fatalf("seat: %v %v", found, err)
	}
	if _, err := f.eb.api.deps.Coord.SaveSeat(coord.RegistrySeat{Provider: seat.Provider, Callsign: seat.Callsign, Kind: seat.Kind,
		Where: seat.Where, QueueFile: outside, Policy: seat.Policy}); err != nil {
		t.Fatal(err)
	}
	f.eb.api.deps.Coord.Cfg.QueueDir = ""
	code, body := peerSeatRequest(t, f.srvA, "GET", "/api/peers/builder/seats/builder-seat/queue", "", nil)
	if code != 403 || strings.Contains(string(body), "fixture private note") {
		t.Fatalf("queue read without a queue dir = %d: %s", code, body)
	}
}

func TestPeerSeatGrantDoesNotFollowReusedName(t *testing.T) {
	f := newPeerSeatFixture(t)
	ctx := t.Context()
	original := f.eb.api.deps.Coord.Cfg.PeerSeatManagers["laptop"]
	access := func(key string, want int) {
		code, _ := peerSeatRequest(t, f.srvB, "POST", "/api/peer/seats/builder-seat/nudge", key, map[string]string{"request_id": strings.Repeat("f", 32)})
		if code != want {
			t.Fatalf("pairing access status %d, want %d", code, want)
		}
	}
	peer, err := f.eb.st.GetPeer(ctx, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	peer.Enabled = false
	if err := f.eb.st.UpsertPeer(ctx, peer); err != nil {
		t.Fatal(err)
	}
	access(f.keyAtoB, 403)
	if err := f.eb.st.RevokePeer(ctx, peer.Name); err != nil {
		t.Fatal(err)
	}
	access(f.keyAtoB, 401)
	// Pair a different fixture node at the same local name using the ordinary API.
	replacement := newEnv(t, envOpt{})
	enablePeers(t, replacement)
	host := httptest.NewServer(replacement.mux)
	t.Cleanup(host.Close)
	code, b := peerSeatRequest(t, host, "POST", "/api/peers/invite", "", map[string]string{"name": "owner"})
	var inv struct{ Code string }
	if code != 200 || json.Unmarshal(b, &inv) != nil {
		t.Fatalf("fixture invite %d", code)
	}
	code, _ = peerSeatRequest(t, f.srvB, "POST", "/api/peers/accept", "", map[string]string{"a_url": host.URL, "code": inv.Code, "name": "laptop", "b_url": f.srvB.URL, "host_header": "owner.example"})
	if code != 200 {
		t.Fatalf("fixture re-pair %d", code)
	}
	key, err := replacement.api.readPeerKey("owner")
	if err != nil {
		t.Fatal(err)
	}
	access(key, 403)
	access(f.keyAtoB, 401)
	code, b = peerSeatRequest(t, f.srvB, "GET", "/api/peers", "", nil)
	var ls struct {
		Peers []struct {
			ID string `json:"seat_pairing_id"`
		}
	}
	if code != 200 || json.Unmarshal(b, &ls) != nil || len(ls.Peers) != 1 || ls.Peers[0].ID == "" || ls.Peers[0].ID == original {
		t.Fatal("replacement pairing needs its own public identifier")
	}
	if len(f.fake.TypedInto(f.session)) != 0 {
		t.Fatal("an unauthorized pairing delivered seat input")
	}
}

func TestPeerNudgeReceiptsSeparateDirectionAndPairingAfterReopen(t *testing.T) {
	dir := t.TempDir()
	j := newPeerSeatJournal(dir)
	outgoing := peerSeatRequestRef{direction: "outgoing", peer: "fixture", id: strings.Repeat("0", 32), pairingID: "first"}
	incoming := outgoing
	incoming.direction = "incoming"
	for _, ref := range []peerSeatRequestRef{outgoing, incoming} {
		receipt, replay, err := j.begin(ref, "fixture-seat", "nudge")
		if err != nil || replay {
			t.Fatal("distinct direction could not begin its own delivery", err)
		}
		receipt.Status = "delivered"
		receipt.Delivered = true
		if err := j.finish(ref, receipt); err != nil {
			t.Fatal(err)
		}
		j = newPeerSeatJournal(dir)
	}
	for _, ref := range []peerSeatRequestRef{outgoing, incoming} {
		receipt, replay, err := j.begin(ref, "fixture-seat", "nudge")
		if err != nil || !replay || !receipt.Delivered {
			t.Fatal("direction did not recover its own durable receipt", err)
		}
		ref.pairingID = "replacement"
		if _, _, err := j.begin(ref, "fixture-seat", "nudge"); err != errPeerSeatRequestConflict {
			t.Fatal("reused peer name claimed prior delivery")
		}
	}
	// A file created by the undirected journal has no evidence of its direction.
	key := outgoing.peer + "|" + outgoing.id
	b, err := json.Marshal(map[string]peerSeatReceipt{key: {Peer: outgoing.peer, ID: outgoing.id, Callsign: "fixture-seat", Action: "nudge", Status: "delivered", Delivered: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(j.path, b, 0600); err != nil {
		t.Fatal(err)
	}
	j = newPeerSeatJournal(dir)
	for _, ref := range []peerSeatRequestRef{outgoing, incoming} {
		if _, _, err := j.begin(ref, "fixture-seat", "nudge"); err != errPeerSeatRequestConflict {
			t.Fatal("ambiguous old receipt caused a replay or another delivery")
		}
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

func TestPeerSeatInventoryIncludesAccountEmail(t *testing.T) {
	f := newPeerSeatFixture(t)

	root := t.TempDir()
	creds := filepath.Join(root, "homes", f.seatCallsign, ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(`{"default":{"email":"seat@example.com","name":"Seat User"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.eb.st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	f.eb.api.deps.SeatManager = &SeatManager{Store: f.eb.st, Backoff: 0}

	code, body := peerSeatRequest(t, f.srvB, http.MethodGet, "/api/peer/seats", f.keyAtoB, nil)
	if code != http.StatusOK {
		t.Fatalf("owning node list = %d: %s", code, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	seats, _ := out["seats"].([]any)
	if len(seats) == 0 {
		t.Fatalf("no seats: %s", body)
	}
	var seat map[string]any
	for _, raw := range seats {
		m, _ := raw.(map[string]any)
		if m != nil && m["callsign"] == f.seatCallsign {
			seat = m
			break
		}
	}
	if seat == nil {
		t.Fatalf("builder seat missing: %s", body)
	}
	if got, _ := seat["account_email"].(string); got != "seat@example.com" {
		t.Fatal("peer seat view lacks account_email")
	}
}
