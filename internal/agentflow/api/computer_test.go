package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/platform/config"
)

const computerConfigBody = "{\n  \"port\": 9090,\n  \"agentflow\": {\n    \"memory_per_command_gb\": 6\n  }\n}\n"

// testProcessMemory is how the test env's engine measures the memory of a
// tracked command; newEnv hands it to the engine. It is the real measurement
// unless a test replaces it to force a known use. The limit for it comes from
// Deps.ConfigPath, so a saved value needs no restart to apply.
var testProcessMemory = computer.ProcessTreeMemory

// overLimitPID is a pid no live process has, so tracking it can never touch a
// real program.
const overLimitPID = 1 << 30

// overLimitProcessMemory reports 3 GB for overLimitPID and measures every
// other pid as usual.
func overLimitProcessMemory(pid int) uint64 {
	if pid == overLimitPID {
		return 3 << 30
	}
	return computer.ProcessTreeMemory(pid)
}

// TestSavedMemoryLimitApplies checks requirement 3.3: the owner saves a new
// per-command memory limit, and the watcher uses it without a restart.
func TestSavedMemoryLimitApplies(t *testing.T) {
	old := testProcessMemory
	testProcessMemory = overLimitProcessMemory
	t.Cleanup(func() { testProcessMemory = old })

	e, path, _ := newComputerConfigEnv(t)
	e.api.deps.ConfigPath = path

	code, out := e.call(nil, http.MethodPut, "/api/computer", map[string]any{"memory_per_command_gb": 2})
	if code != http.StatusOK {
		t.Fatalf("PUT /api/computer = %d %s, want 200", code, out)
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatalf("load saved config %s: %v", path, err)
	}
	if saved.Agentflow.MemoryPerCommandGB != 2 {
		t.Fatalf("saved memory_per_command_gb = %d, want 2", saved.Agentflow.MemoryPerCommandGB)
	}

	// Nothing restarts the server here: the watcher asks for the limit now and
	// stops the command over the saved 2 GB, not over the old 6 GB.
	cmdCtx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	e.eng.TrackCommand(engine.TrackedCommand{
		PID: overLimitPID, Kind: "check", Project: "p", Task: "t",
		Command: "memory over the saved limit", Started: time.Now(), Cancel: cancel,
	})
	e.eng.EnforceMemory(time.Now())

	stopped, ok := context.Cause(cmdCtx).(engine.MemoryStopped)
	if !ok {
		t.Fatalf("command cause = %v, want MemoryStopped with the saved 2 GB limit", context.Cause(cmdCtx))
	}
	want := engine.MemoryStopped{Amount: 3 << 30, Limit: 2 << 30}
	if stopped != want {
		t.Errorf("stopped = %+v, want %+v", stopped, want)
	}
}

// TestUnreadableConfigShown checks requirement 3.4: when the platform config
// file cannot be read or written, PUT /api/computer leaves the file untouched
// and answers with the reason, which the computer page shows.
func TestUnreadableConfigShown(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file and directory permission bits")
	}
	t.Run("unreadable file", testComputerConfigUnreadableFile)
	t.Run("unwritable directory", testComputerConfigUnwritableDirectory)
}

func testComputerConfigUnreadableFile(t *testing.T) {
	e, path, original := newComputerConfigEnv(t)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	e.api.deps.ConfigPath = path

	assertComputerPutRefused(t, e)

	restoreComputerMode(t, path, 0o600)
	assertComputerConfigUnchanged(t, path, original)
}

func testComputerConfigUnwritableDirectory(t *testing.T) {
	e, path, original := newComputerConfigEnv(t)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer restoreComputerMode(t, dir, 0o755)
	e.api.deps.ConfigPath = path

	assertComputerPutRefused(t, e)

	assertComputerConfigUnchanged(t, path, original)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "unified-webapp.json" {
		t.Errorf("config directory entries = %v, want only the config file", entries)
	}
}

// restoreComputerMode sets a file or directory back to its normal mode.
func restoreComputerMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// newComputerConfigEnv makes an API env and a config file with a known body.
func newComputerConfigEnv(t *testing.T) (*env, string, []byte) {
	t.Helper()
	e := newEnv(t, envOpt{})
	path := filepath.Join(t.TempDir(), "unified-webapp.json")
	if err := os.WriteFile(path, []byte(computerConfigBody), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return e, path, original
}

// assertComputerConfigUnchanged requires the config file to hold its old bytes.
func assertComputerConfigUnchanged(t *testing.T, path string, original []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Errorf("config file changed after refused save:\n got: %s\nwant: %s", got, original)
	}
}

// TestUnreadableConfigShownInComputerView checks requirement 3.4: when the
// config file cannot be read, GET /api/computer answers with the reason, which
// the computer page shows.
func TestUnreadableConfigShownInComputerView(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file and directory permission bits")
	}
	e, path, _ := newComputerConfigEnv(t)
	e.api.deps.ConfigPath = path

	code, out := e.call(nil, http.MethodGet, "/api/computer", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/computer = %d %s, want 200", code, out)
	}
	var view ComputerView
	if err := json.Unmarshal(out, &view); err != nil {
		t.Fatalf("GET /api/computer body %s: %v", out, err)
	}
	if view.MemoryPerCommandError != "" {
		t.Errorf("readable config memory_per_command_error = %q, want empty", view.MemoryPerCommandError)
	}

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	defer restoreComputerMode(t, path, 0o600)

	code, out = e.call(nil, http.MethodGet, "/api/computer", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/computer = %d %s, want 200", code, out)
	}
	view = ComputerView{}
	if err := json.Unmarshal(out, &view); err != nil {
		t.Fatalf("GET /api/computer body %s: %v", out, err)
	}
	if !strings.Contains(view.MemoryPerCommandError, "config") {
		t.Errorf("GET /api/computer memory_per_command_error = %q, want the config file failure reason", view.MemoryPerCommandError)
	}
}

// assertComputerPutRefused requires PUT /api/computer to answer 500 with the
// config file failure reason.
func assertComputerPutRefused(t *testing.T, e *env) {
	t.Helper()
	code, out := e.call(nil, http.MethodPut, "/api/computer", map[string]any{"memory_per_command_gb": 12})
	if code != http.StatusInternalServerError {
		t.Fatalf("PUT /api/computer = %d %s, want 500 with the reason", code, out)
	}
	var eb errorBody
	if err := json.Unmarshal(out, &eb); err != nil {
		t.Fatalf("PUT /api/computer body %s: %v", out, err)
	}
	if !strings.Contains(eb.Error, "config") {
		t.Errorf("PUT /api/computer error = %q, want the config file failure reason", eb.Error)
	}
}
