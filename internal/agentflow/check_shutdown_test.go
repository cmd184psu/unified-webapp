package agentflow

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/config"
)

type moduleCheckRunner struct {
	runner.Runner
	started  chan string
	canceled chan struct{}
	release  chan struct{}
	// finished is closed once Run has returned, so a test can tell whether the module waited for it.
	finished chan struct{}
}

func (r *moduleCheckRunner) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	r.started <- req.StageDir
	select {
	case <-r.release:
	case <-ctx.Done():
		close(r.canceled)
		<-r.release
	}
	defer close(r.finished)
	return runner.Result{Final: "ok"}, os.WriteFile(filepath.Join(req.StageDir, "last-output"), []byte("ok"), 0o600)
}

func TestModuleCloseDrainsStartupBackendCheck(t *testing.T) {
	const name = "shutdown-fixture"
	t.Setenv(opencode.KeyEnv(name), "")
	dir := t.TempDir()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(dir, "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateBackend(ctx, "test", store.Backend{Name: name, APIType: "opencode", Slots: 1,
		Models: []store.BackendModel{{Model: "test-model"}}}); err != nil {
		st.Close()
		t.Fatal(err)
	}
	if err := st.SaveModelCheck(ctx, store.ModelCheck{Backend: name, Model: "test-model", Class: "failing", Checked: 1}); err != nil {
		st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	fake := &moduleCheckRunner{Runner: runner.NewFake(), started: make(chan string, 1), canceled: make(chan struct{}), release: make(chan struct{}), finished: make(chan struct{})}
	h, err := buildWith(config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: dir}, openHost(t), fake)
	if err != nil {
		close(fake.release)
		t.Fatal(err)
	}
	closer := h.(io.Closer)
	var once sync.Once
	release := func() { once.Do(func() { close(fake.release) }) }
	defer func() { release(); _ = closer.Close() }()
	select {
	case <-fake.started:
	case <-time.After(5 * time.Second):
		t.Fatal("startup check did not reach the fake runner")
	}
	closed := make(chan error, 1)
	go func() { closed <- closer.Close() }()
	select {
	case <-fake.canceled:
	case err := <-closed:
		t.Fatalf("module returned before canceling the startup check: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("module did not cancel the startup check")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/backends/"+name+"/check", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "backend checks are shutting down") {
		t.Fatalf("check during module close returned %d %s", rec.Code, rec.Body)
	}
	release()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("module did not finish closing")
	}
	// The check removes its scratch directory when it ends, so the runner reports its own completion.
	select {
	case <-fake.finished:
	default:
		t.Fatal("module returned before the runner finished")
	}
	if err := os.RemoveAll(filepath.Join(dir, "checks")); err != nil {
		t.Fatal(err)
	}
}
