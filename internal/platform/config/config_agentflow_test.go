package config_test

import (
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
	cfg, err := config.Load(writeCfg(t, `{}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 6 {
		t.Errorf("missing entry = %d, want 6", cfg.Agentflow.MemoryPerCommandGB)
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
	body := `{
  "port": 8080,
  "agentflow": {
    "static_dir": "./web/agentflow",
    "data_dir": "./data/agentflow",
    "memory_per_command_gb": 6
  }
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

	if err := config.SpliceAgentflowMemoryPerCommandGB(path, 12); err != nil {
		t.Fatalf("Splice: %v", err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load after splice: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 12 {
		t.Errorf("MemoryPerCommandGB = %d, want 12", cfg.Agentflow.MemoryPerCommandGB)
	}

	info2, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if info2.Mode().Perm() != mode {
		t.Errorf("mode = %v, want %v", info2.Mode().Perm(), mode)
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("stray temp file: %s", e.Name())
		}
	}
}
