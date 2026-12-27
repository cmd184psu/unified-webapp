package config_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/platform/config"
)

func TestAgentflowDefaults(t *testing.T) {
	a := config.DefaultConfig().Agentflow
	if a.StaticDir != "./web/agentflow" {
		t.Errorf("static_dir = %q", a.StaticDir)
	}
	if a.DataDir != "./data/agentflow" {
		t.Errorf("data_dir = %q", a.DataDir)
	}
	if a.SSEMaxSubscribers != config.DefaultSSEMaxSubscribers {
		t.Errorf("sse cap = %d", a.SSEMaxSubscribers)
	}
}

func TestAgentflowPathsExpanded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg, err := config.Load(writeCfg(t, `{"agentflow": {"static_dir": "~/af/web", "data_dir": "~/af/data"}}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := filepath.Join(home, "af/web"); cfg.Agentflow.StaticDir != want {
		t.Errorf("static_dir = %q, want %q", cfg.Agentflow.StaticDir, want)
	}
	if want := filepath.Join(home, "af/data"); cfg.Agentflow.DataDir != want {
		t.Errorf("data_dir = %q, want %q", cfg.Agentflow.DataDir, want)
	}
}

// CF3: the removed keys (profiles, prompt_dir, ...) in an old config file are
// ignored rather than failing the load or re-appearing in the struct.
func TestAgentflowOldKeysIgnored(t *testing.T) {
	cfg, err := config.Load(writeCfg(t, `{"agentflow": {"default_profile": "m5", "prompt_dir": "/p", "profiles": [{"name": "m5"}], "data_dir": "/d"}}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Agentflow.DataDir != "/d" {
		t.Errorf("data_dir = %q", cfg.Agentflow.DataDir)
	}
}

func TestAgentflowSSECapFromServer(t *testing.T) {
	cfg, err := config.Load(writeCfg(t, `{"server": {"sse_max_subscribers": 7}}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Agentflow.SSEMaxSubscribers != 7 {
		t.Errorf("sse cap = %d, want 7", cfg.Agentflow.SSEMaxSubscribers)
	}
}

func TestMemoryPerCommandDefault(t *testing.T) {
	if config.DefaultConfig().Agentflow.MemoryPerCommandGB != 6 {
		t.Errorf("DefaultConfig MemoryPerCommandGB = %d, want 6", config.DefaultConfig().Agentflow.MemoryPerCommandGB)
	}
	path := writeCfg(t, `{}`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 6 {
		t.Errorf("missing entry = %d, want 6", cfg.Agentflow.MemoryPerCommandGB)
	}
	if cfg.Agentflow.ConfigPath != path {
		t.Errorf("ConfigPath = %q, want %q", cfg.Agentflow.ConfigPath, path)
	}
	b, err := json.Marshal(cfg.Agentflow)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(b), "config_path") || strings.Contains(string(b), "ConfigPath") {
		t.Errorf("ConfigPath serialized: %s", b)
	}

	cfg, err = config.Load(writeCfg(t, `{"agentflow":{"memory_per_command_gb":0}}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 6 {
		t.Errorf("zero value = %d, want 6", cfg.Agentflow.MemoryPerCommandGB)
	}
	if _, err := config.Load(writeCfg(t, `{"agentflow":{"memory_per_command_gb":-1}}`)); err == nil {
		t.Fatal("Load with value below 1 succeeded, want error")
	}
}

func TestSpliceMemoryPerCommandAtomic(t *testing.T) {
	t.Run("existing entry byte-for-byte", testSpliceExistingEntry)
	t.Run("agentflow absent in empty object", testSpliceAgentflowAbsentEmpty)
	t.Run("agentflow absent in non-empty object", testSpliceAgentflowAbsentNonEmpty)
	t.Run("memory absent in empty agentflow", testSpliceMemoryAbsentEmpty)
	t.Run("memory absent with sibling agentflow field", testSpliceMemoryAbsentWithSibling)
	t.Run("read error", testSpliceReadError)
	t.Run("parse error", testSpliceParseError)
	t.Run("write error", testSpliceWriteError)
}

func testSpliceExistingEntry(t *testing.T) {
	body := `{
  "port": 9090,
  "custom_top": "keep",
  "agentflow": {
    "static_dir": "/custom/static",
    "data_dir": "/custom/data",
    "memory_per_command_gb": 6,
    "unconfined_verification_owner": "alice"
  },
  "trailing": 42
}`
	path := writeCfg(t, body)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	mode := info.Mode().Perm()
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	if err := config.SpliceAgentflowMemoryPerCommandGB(path, 12); err != nil {
		t.Fatalf("Splice: %v", err)
	}

	expected := strings.Replace(string(original), `"memory_per_command_gb": 6`, `"memory_per_command_gb": 12`, 1)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read after: %v", err)
	}
	if string(got) != expected {
		t.Errorf("bytes changed beyond target:\n got: %s\nwant: %s", got, expected)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load after splice: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 12 {
		t.Errorf("MemoryPerCommandGB = %d, want 12", cfg.Agentflow.MemoryPerCommandGB)
	}
	if cfg.Agentflow.StaticDir != "/custom/static" {
		t.Errorf("static_dir = %q", cfg.Agentflow.StaticDir)
	}

	info2, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if info2.Mode().Perm() != mode {
		t.Errorf("mode = %v, want %v", info2.Mode().Perm(), mode)
	}

	assertNoStrayTemp(t, filepath.Dir(path))
}

func testSpliceAgentflowAbsentEmpty(t *testing.T) {
	assertSpliceOK(t, `{}`, []string{`"agentflow"`})
}

func testSpliceAgentflowAbsentNonEmpty(t *testing.T) {
	assertSpliceOK(t, `{"port": 9090}`, []string{`"port": 9090`, `"agentflow"`})
}

func testSpliceMemoryAbsentEmpty(t *testing.T) {
	assertSpliceOK(t, `{"agentflow": {}}`, []string{`"agentflow"`})
}

func testSpliceMemoryAbsentWithSibling(t *testing.T) {
	assertSpliceOK(t, `{"port": 9090, "agentflow": {"data_dir": "/custom"}}`,
		[]string{`"port": 9090`, `"data_dir": "/custom"`})
}

func assertSpliceOK(t *testing.T, body string, mustContain []string) {
	t.Helper()
	path := writeCfg(t, body)
	if err := config.SpliceAgentflowMemoryPerCommandGB(path, 12); err != nil {
		t.Fatalf("Splice: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	for _, s := range mustContain {
		if !strings.Contains(string(got), s) {
			t.Errorf("spliced file missing %q\n%s", s, got)
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load after splice: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 12 {
		t.Errorf("MemoryPerCommandGB = %d, want 12", cfg.Agentflow.MemoryPerCommandGB)
	}
	if body == `{"port": 9090, "agentflow": {"data_dir": "/custom"}}` {
		if cfg.Agentflow.DataDir != "/custom" {
			t.Errorf("data_dir = %q, want /custom", cfg.Agentflow.DataDir)
		}
	}
}

func testSpliceReadError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	err := config.SpliceAgentflowMemoryPerCommandGB(path, 12)
	if err == nil {
		t.Fatal("expected read error, got nil")
	}
}

func testSpliceParseError(t *testing.T) {
	body := `{not json`
	path := writeCfg(t, body)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	err = config.SpliceAgentflowMemoryPerCommandGB(path, 12)
	if err == nil {
		t.Fatal("expected parse error, got nil")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read after: %v", err)
	}
	if !bytes.Equal(got, original) {
		t.Errorf("file changed after parse error")
	}
}

func testSpliceWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "unified.json")
	if err := os.WriteFile(path, []byte(`{"port": 9090}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	defer os.Chmod(dir, 0o755)

	err = config.SpliceAgentflowMemoryPerCommandGB(path, 12)
	if err == nil {
		t.Fatal("expected write error, got nil")
	}
	got, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatalf("read after: %v", rerr)
	}
	if !bytes.Equal(got, original) {
		t.Errorf("file changed after write error")
	}
}

func assertNoStrayTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("stray temp file: %s", e.Name())
		}
	}
}
