package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const computerConfigBody = "{\n  \"port\": 9090,\n  \"agentflow\": {\n    \"memory_per_command_gb\": 6\n  }\n}\n"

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
