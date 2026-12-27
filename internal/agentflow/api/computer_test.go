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

// TestUnreadableConfigShown checks requirement 3.4: when the platform config
// file cannot be read or written, PUT /api/computer leaves the file untouched
// and answers with the reason, which the computer page shows.
func TestUnreadableConfigShown(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file and directory permission bits")
	}
	const body = "{\n  \"port\": 9090,\n  \"agentflow\": {\n    \"memory_per_command_gb\": 6\n  }\n}\n"
	t.Run("unreadable file", func(t *testing.T) {
		e := newEnv(t, envOpt{})
		path := filepath.Join(t.TempDir(), "unified-webapp.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		e.api.deps.ConfigPath = path

		assertComputerPutRefused(t, e)

		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, original) {
			t.Errorf("config file changed after refused save:\n got: %s\nwant: %s", got, original)
		}
	})
	t.Run("unwritable directory", func(t *testing.T) {
		e := newEnv(t, envOpt{})
		dir := t.TempDir()
		path := filepath.Join(dir, "unified-webapp.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		e.api.deps.ConfigPath = path

		assertComputerPutRefused(t, e)

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, original) {
			t.Errorf("config file changed after refused save:\n got: %s\nwant: %s", got, original)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "unified-webapp.json" {
			t.Errorf("config directory entries = %v, want only the config file", entries)
		}
	})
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
