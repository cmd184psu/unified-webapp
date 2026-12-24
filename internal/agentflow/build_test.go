package agentflow

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/platform/config"
	"cmd184psu/unified-webapp/internal/taskmaster"
)

// openHost opens a real taskmaster engine on a temp database.
func openHost(t *testing.T) *taskmaster.Engine {
	t.Helper()
	cfg := config.DefaultConfig().Taskmaster
	cfg.DBPath = filepath.Join(t.TempDir(), "taskmaster.db")
	cfg.StaticDir = t.TempDir()
	e, err := taskmaster.Open(cfg, taskmaster.OpenOptions{})
	if err != nil {
		t.Fatalf("taskmaster.Open: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })
	return e
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	b, _ := io.ReadAll(rec.Body)
	return rec.Code, string(b)
}

// AC-ST1: a clean clone (no data/, no prompts/, cwd = an empty directory)
// boots, answers /api/health, registers a project over a temp git repository
// and takes an effort with an FRD.
func TestCleanCloneBoot(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	static := filepath.Join(dir, "web")
	if err := os.MkdirAll(static, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "index.html"), []byte("AF INDEX"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := runner.NewFake()
	fake.SetVersion("9.9.9")

	h, err := buildWith(config.AgentflowConfig{StaticDir: static, DataDir: "./data/agentflow", SSEMaxSubscribers: 4}, openHost(t), fake)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer h.(io.Closer).Close()

	code, body := get(t, h, "/api/health")
	if code != http.StatusOK {
		t.Fatalf("GET /api/health = %d %s", code, body)
	}
	var hr struct {
		Status   string
		Opencode struct{ Status, Version string }
	}
	if err := json.Unmarshal([]byte(body), &hr); err != nil {
		t.Fatal(err)
	}
	if hr.Status != "ok" || hr.Opencode.Status != "ok" || hr.Opencode.Version != "9.9.9" {
		t.Errorf("health = %s", body)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "agentflow", "agentflow.db")); err != nil {
		t.Errorf("database not created under data_dir: %v", err)
	}
	if code, body := get(t, h, "/"); code != http.StatusOK || body != "AF INDEX" {
		t.Errorf("GET / = %d %q", code, body)
	}
	if code, _ := get(t, h, "/api/nope"); code != http.StatusNotFound {
		t.Errorf("unknown /api path = %d, want 404", code)
	}

	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if code, body := send(t, h, "POST", "/api/projects", `{"slug":"demo","repo_path":`+strconv.Quote(repo)+`}`); code != http.StatusCreated {
		t.Fatalf("POST /api/projects = %d %s", code, body)
	}
	code, body = send(t, h, "POST", "/api/projects/demo/efforts", `{"title":"first"}`)
	var ef struct{ ID int64 }
	if err := json.Unmarshal([]byte(body), &ef); err != nil || code != http.StatusCreated || ef.ID == 0 {
		t.Fatalf("POST efforts = %d %s", code, body)
	}
	frd := `{"id":"F","title":"t","objective":"o","requirements":[{"id":"R1","description":"d"}]}`
	if code, body := send(t, h, "PUT", "/api/projects/demo/efforts/"+strconv.FormatInt(ef.ID, 10)+"/frd", frd); code != http.StatusOK {
		t.Fatalf("PUT frd = %d %s", code, body)
	}
}

// OC1: a missing opencode is a health status, never a Build failure.
func TestBuildToleratesMissingOpencode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	h, err := Build(config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: filepath.Join(t.TempDir(), "af")}, openHost(t))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer h.(io.Closer).Close()
	code, body := get(t, h, "/api/health")
	if code != http.StatusOK {
		t.Fatalf("health = %d", code)
	}
	var hr struct {
		Status   string
		Opencode struct{ Status, Error string }
	}
	if err := json.Unmarshal([]byte(body), &hr); err != nil {
		t.Fatal(err)
	}
	if hr.Status != "degraded" || hr.Opencode.Status != "unavailable" || !strings.Contains(hr.Opencode.Error, "opencode") {
		t.Errorf("health = %s", body)
	}
}

// ST2: an unusable data_dir is an error that names the path.
func TestBuildDataDirError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(blocker, "af")
	_, err := buildWith(config.AgentflowConfig{DataDir: want}, openHost(t), runner.NewFake())
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Build error = %v, want it to name %s", err, want)
	}

	if os.Geteuid() != 0 {
		parent := t.TempDir()
		if err := os.Chmod(parent, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
		want := filepath.Join(parent, "af")
		_, err := buildWith(config.AgentflowConfig{DataDir: want}, openHost(t), runner.NewFake())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("read-only parent: error = %v, want it to name %s", err, want)
		}
	}
}

// The dispatcher closes the taskmaster engine before this handler. Close must
// cope with the host already gone, and with being called twice.
func TestCloseAfterHostClosed(t *testing.T) {
	host := openHost(t)
	h, err := buildWith(config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: filepath.Join(t.TempDir(), "af")}, host, runner.NewFake())
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}
	c := h.(io.Closer)
	if err := c.Close(); err != nil {
		t.Errorf("Close after host closed: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

// send issues a JSON request to the module and returns status and body.
func send(t *testing.T, h http.Handler, method, path, body string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	h.ServeHTTP(rec, req)
	b, _ := io.ReadAll(rec.Body)
	return rec.Code, string(b)
}

// AC-CF1: a limit changed over HTTP survives rebuilding the module on the same
// data_dir (CF1).
func TestCF1_SettingsSurviveRebuild(t *testing.T) {
	cfg := config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: filepath.Join(t.TempDir(), "af")}
	h, err := buildWith(cfg, openHost(t), runner.NewFake())
	if err != nil {
		t.Fatal(err)
	}
	if code, body := send(t, h, "PUT", "/api/settings", `{"max_attempts":9}`); code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	if err := h.(io.Closer).Close(); err != nil {
		t.Fatal(err)
	}

	h2, err := buildWith(cfg, openHost(t), runner.NewFake())
	if err != nil {
		t.Fatal(err)
	}
	defer h2.(io.Closer).Close()
	code, body := send(t, h2, "GET", "/api/settings", "")
	var s struct {
		MaxAttempts int `json:"max_attempts"`
	}
	if err := json.Unmarshal([]byte(body), &s); err != nil || code != http.StatusOK || s.MaxAttempts != 9 {
		t.Fatalf("GET after rebuild = %d %s", code, body)
	}
}

// FR4: the data dir carries its own module boundary, so `go list ./...` at the
// repo root never descends into it.
func TestFR4_DataDirModuleBoundary(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: dataDir, SSEMaxSubscribers: 4}
	h, err := buildWith(cfg, openHost(t), runner.NewFake())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	defer h.(io.Closer).Close()

	if _, err := os.Stat(filepath.Join(dataDir, "go.mod")); err != nil {
		t.Fatalf("boundary go.mod missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, ".gitignore")); err != nil {
		t.Fatalf("boundary .gitignore missing: %v", err)
	}
	// A Go file under the data dir must stay inside its own module.
	if err := os.WriteFile(filepath.Join(dataDir, "probe.go"), []byte("package main\nfunc main(){}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, thisFile, _, _ := runtime.Caller(0)
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(thisFile)))

	modBytes, _ := os.ReadFile(filepath.Join(repoRoot, "go.mod"))
	modulePath := "cmd184psu/unified-webapp"
	if fields := strings.Fields(string(modBytes)); len(fields) >= 2 {
		modulePath = fields[1]
	}
	forbiddenPrefix := ""
	if rel, err := filepath.Rel(repoRoot, dataDir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		forbiddenPrefix = modulePath + "/" + filepath.ToSlash(rel)
	}

	listCmd := exec.Command("go", "list", "./...")
	listCmd.Dir = repoRoot
	out, err := listCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list ./...: %v\n%s", err, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		if forbiddenPrefix != "" && (line == forbiddenPrefix || strings.HasPrefix(line, forbiddenPrefix+"/")) {
			t.Errorf("go list includes data-dir package: %s", line)
		}
	}

	buildCmd := exec.Command("go", "build", "./...")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./...: %v\n%s", err, out)
	}
}

// FR3/AC3: first load adopts existing queue seats by name without touching sessions.
func TestBuildAdoptsExistingSeats(t *testing.T) {
	t.Setenv("AGENTFLOW_SEAT_BACKOFF", "10ms")
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "agentflow.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	profiles := map[string]map[string]string{}
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("fb-%d", i)
		b := store.Backend{Name: name, APIType: "freebuff_seat", Slots: 1, Models: []store.BackendModel{{Model: name}}}
		if err := st.CreateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
		profiles[name] = map[string]string{"tmux_session": name}
	}
	raw, _ := json.Marshal(profiles)
	if err := st.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": string(raw)}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	fake := &mux.Fake{}
	t.Cleanup(func() { fake.KillAll() })
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("fb-%d", i)
		if err := fake.Create(ctx, mux.Spec{Name: name, Dir: t.TempDir(), Argv: []string{"/bin/sleep", "30"}}); err != nil {
			t.Fatal(err)
		}
	}
	SetSeatMuxFactoryForTest(func(st *store.Store) func(context.Context) (mux.Multiplexer, error) {
		return func(ctx context.Context) (mux.Multiplexer, error) { return fake, nil }
	})
	t.Cleanup(func() { SetSeatMuxFactoryForTest(nil) })

	h, err := buildWith(config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: dataDir, SSEMaxSubscribers: 4}, openHost(t), runner.NewFake())
	if err != nil {
		t.Fatal(err)
	}
	defer h.(io.Closer).Close()

	code, body := get(t, h, "/api/seats/managed")
	if code != http.StatusOK {
		t.Fatalf("list = %d %s", code, body)
	}
	var lst []map[string]any
	if err := json.Unmarshal([]byte(body), &lst); err != nil || len(lst) != 3 {
		t.Fatalf("adopted = %d (%v) %s", len(lst), err, body)
	}
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("fb-%d", i)
		ok, _ := fake.Has(ctx, name)
		if !ok {
			t.Fatalf("session %s killed/started", name)
		}
	}
}

// AC2: a killed desired-running session is restarted after the backoff.
func TestBuildReconcilesKilledSeat(t *testing.T) {
	t.Setenv("AGENTFLOW_SEAT_BACKOFF", "10ms")
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "agentflow.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running", Node: "local"}
	if err := st.CreateSeat(ctx, "t", seat); err != nil {
		t.Fatal(err)
	}
	st.Close()

	fake := &mux.Fake{}
	t.Cleanup(func() { fake.KillAll() })
	SetSeatMuxFactoryForTest(func(st *store.Store) func(context.Context) (mux.Multiplexer, error) {
		return func(ctx context.Context) (mux.Multiplexer, error) { return fake, nil }
	})
	t.Cleanup(func() { SetSeatMuxFactoryForTest(nil) })

	h, err := buildWith(config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: dataDir, SSEMaxSubscribers: 4}, openHost(t), runner.NewFake())
	if err != nil {
		t.Fatal(err)
	}
	defer h.(io.Closer).Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok, _ := fake.Has(ctx, "sess"); ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ok, _ := fake.Has(ctx, "sess"); !ok {
		t.Fatal("session not restarted")
	}
}

// TestBuildPeerKeyFileIsReadBySeatManager verifies production builds wire the
// peer key reader into SeatManager (R8).
func TestBuildPeerKeyFileIsReadBySeatManager(t *testing.T) {
	fake := &mux.Fake{}
	t.Cleanup(func() { fake.KillAll() })
	SetSeatMuxFactoryForTest(func(st *store.Store) func(context.Context) (mux.Multiplexer, error) {
		return func(ctx context.Context) (mux.Multiplexer, error) { return fake, nil }
	})
	t.Cleanup(func() { SetSeatMuxFactoryForTest(nil) })

	dataDir := t.TempDir()
	const peerKey = "secret-peer-key"
	if err := os.MkdirAll(filepath.Join(dataDir, "peers"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "peers", "laptop.key"), []byte(peerKey), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+peerKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"node": "laptop",
			"seats": []map[string]any{{
				"callsign":      "peer-seat",
				"running":       true,
				"account_email": "dup@example.com",
			}},
		})
	}))
	t.Cleanup(srv.Close)

	cfg := config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: dataDir, SSEMaxSubscribers: 4}
	host := openHost(t)
	h, err := buildWith(cfg, host, runner.NewFake())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.(io.Closer).Close() })

	st, err := store.Open(filepath.Join(dataDir, "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.UpsertPeer(ctx, store.Peer{Name: "laptop", BaseURL: srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	if err := st.UpdateSettings(ctx, "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(root, "homes", "cs", ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(`{"default":{"email":"dup@example.com","name":"Dup"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess-cs", DesiredState: "stopped", Node: "local"}
	code, raw := send(t, h, "POST", "/api/seats/managed", mustJSON(t, seat))
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, raw)
	}

	code, raw = send(t, h, "POST", "/api/seats/managed/cs/start?node=local", "")
	if code == http.StatusOK {
		t.Fatalf("start should be refused by peer guard: %s", raw)
	}
	if !strings.Contains(string(raw), "your paid account is in use elsewhere") {
		t.Fatalf("refusal lacks required text: %s", raw)
	}
	if ok, _ := fake.Has(ctx, "sess-cs"); ok {
		t.Fatal("a session was created for the refused seat")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
