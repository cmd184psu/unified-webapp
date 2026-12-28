package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func newManagedSeatAPI(t *testing.T) (*store.Store, *mux.Fake, *http.ServeMux) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fake := &mux.Fake{}
	t.Cleanup(func() { fake.KillAll() })
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, Actor: "t"}
	api := New(Deps{Store: st, SeatManager: sm})
	m := http.NewServeMux()
	api.Register(m)
	return st, fake, m
}

func managedRequest(t *testing.T, m *http.ServeMux, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd *bytes.Reader
	switch b := body.(type) {
	case nil:
		rd = bytes.NewReader(nil)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func TestSeatsManagedAPICreateListGetUpdateDelete(t *testing.T) {
	st, fake, m := newManagedSeatAPI(t)
	workdir := t.TempDir()
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: workdir, Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running", Node: "local"}
	code, raw := managedRequest(t, m, "POST", "/api/seats/managed", seat)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, raw)
	}
	var ms ManagedSeat
	if err := json.Unmarshal(raw, &ms); err != nil {
		t.Fatal(err)
	}
	if ms.Node != "local" || ms.Callsign != "cs" || ms.Provider != "p" || ms.Backend != "b" || ms.Profile != "freebuff" || ms.Session != "sess" || ms.Workdir != workdir || ms.DesiredState != "running" || ms.State == "" || ms.TerminalLink == "" {
		t.Fatalf("enriched response missing fields: %+v", ms)
	}
	if ok, _ := fake.Has(context.Background(), "sess"); !ok {
		t.Fatal("session not started")
	}
	if _, err := st.GetBackend(context.Background(), "b"); err != nil {
		t.Fatalf("backend missing: %v", err)
	}
	set, _ := st.GetSettings(context.Background())
	if !bytes.Contains([]byte(set.SeatProfiles), []byte("freebuff")) {
		t.Fatal("profile missing")
	}
	if _, err := st.GetSeat(context.Background(), "cs"); err != nil {
		t.Fatal("seat record missing")
	}
	code, raw = managedRequest(t, m, "GET", "/api/seats/managed?node=local", nil)
	if code != http.StatusOK {
		t.Fatalf("list = %d %s", code, raw)
	}
	var lst []ManagedSeat
	if err := json.Unmarshal(raw, &lst); err != nil || len(lst) != 1 {
		t.Fatalf("list = %v %d", err, len(lst))
	}
	code, raw = managedRequest(t, m, "GET", "/api/seats/managed/cs?node=local", nil)
	if code != http.StatusOK {
		t.Fatalf("get = %d %s", code, raw)
	}
	seat.Workdir = workdir
	seat.DesiredState = "stopped"
	code, raw = managedRequest(t, m, "PATCH", "/api/seats/managed/cs", seat)
	if code != http.StatusOK {
		t.Fatalf("update = %d %s", code, raw)
	}
	code, raw = managedRequest(t, m, "POST", "/api/seats/managed/cs/start?node=local", nil)
	if code != http.StatusOK {
		t.Fatalf("start = %d %s", code, raw)
	}
	code, raw = managedRequest(t, m, "POST", "/api/seats/managed/cs/stop?node=local", nil)
	if code != http.StatusOK {
		t.Fatalf("stop = %d %s", code, raw)
	}
	code, raw = managedRequest(t, m, "POST", "/api/seats/managed/cs/restart?node=local", nil)
	if code != http.StatusOK {
		t.Fatalf("restart = %d %s", code, raw)
	}
	code, _ = managedRequest(t, m, "DELETE", "/api/seats/managed/cs?node=local", nil)
	if code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if ok, _ := fake.Has(context.Background(), "sess"); ok {
		t.Fatal("session not stopped")
	}
	if _, err := st.GetSeat(context.Background(), "cs"); err == nil {
		t.Fatal("seat record not removed")
	}
	if _, err := st.GetBackend(context.Background(), "b"); err == nil {
		t.Fatal("backend not removed")
	}
	set, _ = st.GetSettings(context.Background())
	if bytes.Contains([]byte(set.SeatProfiles), []byte(`"freebuff"`)) {
		t.Fatalf("profile not removed: %s", set.SeatProfiles)
	}
}

func TestSeatsManagedAPIDeleteConflict(t *testing.T) {
	st, _, m := newManagedSeatAPI(t)
	workdir := t.TempDir()
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: workdir, Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	code, raw := managedRequest(t, m, "POST", "/api/seats/managed", seat)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, raw)
	}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateProject(context.Background(), "t", store.Project{Slug: "p", RepoPath: repo, ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	eff, err := st.CreateEffort(context.Background(), "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec("INSERT INTO stages (effort, role, backend, model, state) VALUES (?, 'worker', 'b', 'm', 'running')", eff.ID); err != nil {
		t.Fatal(err)
	}
	code, raw = managedRequest(t, m, "DELETE", "/api/seats/managed/cs?node=local", nil)
	if code != http.StatusConflict {
		t.Fatalf("delete conflict = %d %s", code, raw)
	}
}

func TestSeatsManagedAPILoginNeeded(t *testing.T) {
	_, fake, m := newManagedSeatAPI(t)
	workdir := t.TempDir()
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/sh", "-c", "printf 'Press ENTER to login\\n'; sleep 30"}, Workdir: workdir, Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	code, raw := managedRequest(t, m, "POST", "/api/seats/managed", seat)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, raw)
	}
	var ms ManagedSeat
	if err := json.Unmarshal(raw, &ms); err != nil {
		t.Fatal(err)
	}
	if ms.State != "needs_attention" || !ms.NeedsAttention {
		t.Fatalf("login not detected: %+v", ms)
	}
	if ms.TerminalLink == "" {
		t.Fatal("missing terminal link")
	}
	code, raw = managedRequest(t, m, "GET", "/api/seats/managed/cs?node=local", nil)
	if code != http.StatusOK {
		t.Fatalf("get = %d %s", code, raw)
	}
	var got ManagedSeat
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "needs_attention" || !got.NeedsAttention || got.TerminalLink == "" {
		t.Fatalf("get not flagged: %+v", got)
	}
	_ = fake
}

// A halt word in scrollback, or a halt word on a working screen, is not the program's own
// message and must not set NeedsAttention. seatState uses seat.Halted, which checks only the
// program region at the bottom of the screen.
func TestSeatsManagedNeedsAttentionIgnoresScrollback(t *testing.T) {
	tests := []struct {
		name   string
		screen string
	}{
		{
			name:   "halt word only in scrollback",
			screen: "Press ENTER to login\n" + strings.Repeat("older line\n", 14) + "Enter a coding task\n",
		},
		{
			name:   "halt word on a working screen",
			screen: "Press ENTER to login\nworking...\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, m := newManagedSeatAPI(t)
			screenFile := filepath.Join(t.TempDir(), "screen.txt")
			if err := os.WriteFile(screenFile, []byte(tc.screen), 0o600); err != nil {
				t.Fatal(err)
			}
			seat := store.Seat{
				Callsign:     "cs",
				Provider:     "p",
				Command:      []string{"/bin/sh", "-c", `cat "$1"; sleep 30`, "sh", screenFile},
				Workdir:      t.TempDir(),
				Backend:      "b",
				Profile:      "freebuff",
				Session:      "sess",
				DesiredState: "running",
			}
			code, raw := managedRequest(t, m, "POST", "/api/seats/managed", seat)
			if code != http.StatusCreated {
				t.Fatalf("create = %d %s", code, raw)
			}
			var ms ManagedSeat
			if err := json.Unmarshal(raw, &ms); err != nil {
				t.Fatal(err)
			}
			if ms.NeedsAttention || ms.State == "needs_attention" {
				t.Fatalf("halt detected outside the program region: %+v", ms)
			}
		})
	}
}

// The seats page starts a Freebuff login from a button: POST .../login hands back the URL, and
// POST .../login with {"poll":true} reports on the login in progress without starting another.
func TestSeatsManagedAPILoginRoute(t *testing.T) {
	_, fake, m := newManagedSeatAPI(t)
	seat := store.Seat{Callsign: "fb-5", Provider: "freebuff", Command: []string{"/bin/sh", "-c", `echo "https://freebuff.com/login?auth_code=route"; sleep 30`}, Workdir: t.TempDir(), Backend: "b5", Profile: "freebuff", Session: "sess-5", DesiredState: "stopped", Node: "local"}
	if code, raw := managedRequest(t, m, "POST", "/api/seats/managed", seat); code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, raw)
	}
	code, raw := managedRequest(t, m, "POST", "/api/seats/managed/fb-5/login", map[string]any{})
	var got SeatLogin
	if err := json.Unmarshal(raw, &got); err != nil || code != http.StatusOK {
		t.Fatalf("login = %d %s (%v)", code, raw, err)
	}
	if got.State != "waiting" || got.URL != "https://freebuff.com/login?auth_code=route" {
		t.Fatalf("login = %+v", got)
	}
	code, raw = managedRequest(t, m, "POST", "/api/seats/managed/fb-5/login", map[string]any{"poll": true})
	if err := json.Unmarshal(raw, &got); err != nil || code != http.StatusOK || got.State != "waiting" || got.URL == "" {
		t.Fatalf("poll = %d %s", code, raw)
	}
	if len(fake.Created) != 1 {
		t.Fatalf("polling started another login: %d sessions", len(fake.Created))
	}
	if code, _ := managedRequest(t, m, "POST", "/api/seats/managed/nobody/login", map[string]any{}); code != http.StatusNotFound {
		t.Fatalf("an unknown seat = %d, want 404", code)
	}
}

// The start route forwards the force query parameter to SeatManager.Start so a stuck peer
// (unreachable) does not block a forced start (AC16 / R8 force path).
func TestSeatsManagedAPIStartForceReachesStart(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fake := &mux.Fake{}
	t.Cleanup(func() { fake.KillAll() })
	// An enabled but unreachable peer: Start refuses unless force is passed through.
	if err := st.UpsertPeer(context.Background(), store.Peer{Name: "p1", BaseURL: "http://127.0.0.1:1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	sm := &SeatManager{
		Store:       st,
		Mux:         func(context.Context) (mux.Multiplexer, error) { return fake, nil },
		Backoff:     0,
		Actor:       "t",
		PeerKeyFunc: func(name string) string { return "k" },
	}
	api := New(Deps{Store: st, SeatManager: sm})
	m := http.NewServeMux()
	api.Register(m)

	// Give the seat a known account (login file in the termd-style homes dir) so the
	// duplicate-account guard runs and consults peers.
	root := t.TempDir()
	homes := filepath.Join(root, "homes")
	if err := os.MkdirAll(filepath.Join(homes, "cs", ".config", "manicode"), 0o755); err != nil {
		t.Fatal(err)
	}
	cred := []byte("{\"default\":{\"email\":\"u@example.com\",\"name\":\"U\"}}")
	if err := os.WriteFile(filepath.Join(homes, "cs", ".config", "manicode", "credentials.json"), cred, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + filepath.Join(root, "termd.sock")}); err != nil {
		t.Fatal(err)
	}

	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "stopped", Node: "local"}
	code, raw := managedRequest(t, m, "POST", "/api/seats/managed", seat)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, raw)
	}

	// Without force the unreachable peer refuses the start.
	code, _ = managedRequest(t, m, "POST", "/api/seats/managed/cs/start?node=local", nil)
	if code == http.StatusOK {
		t.Fatal("start without force should be refused when peer is unreachable")
	}

	// With force the API must pass force through to SeatManager.Start so the start is allowed.
	code, _ = managedRequest(t, m, "POST", "/api/seats/managed/cs/start?node=local&force=true", nil)
	if code != http.StatusOK {
		t.Fatalf("force query parameter did not reach SeatManager.Start")
	}
}
