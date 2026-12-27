package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/platform/config"
)

func TestMemoryPerCommandDefault(t *testing.T) {
	if got := config.DefaultConfig().Agentflow.MemoryPerCommandGB; got != 6 {
		t.Errorf("DefaultConfig MemoryPerCommandGB = %d, want 6", got)
	}
	path := writeMemoryConfig(t, `{}`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 6 {
		t.Errorf("missing entry = %d, want 6", cfg.Agentflow.MemoryPerCommandGB)
	}
}

func TestSpliceMemoryPerCommandAtomic(t *testing.T) {
	body := `{
  "port": 9090,
  "agentflow": {
    "data_dir": "/custom/data",
    "memory_per_command_gb": 6
  },
  "trailing": 42
}`
	path := writeMemoryConfig(t, body)
	if err := config.SpliceAgentflowMemoryPerCommandGB(path, 12); err != nil {
		t.Fatalf("Splice: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read after splice: %v", err)
	}
	want := strings.Replace(body, `"memory_per_command_gb": 6`, `"memory_per_command_gb": 12`, 1)
	if string(got) != want {
		t.Errorf("bytes changed beyond target:\n got: %s\nwant: %s", got, want)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load after splice: %v", err)
	}
	if cfg.Agentflow.MemoryPerCommandGB != 12 {
		t.Errorf("MemoryPerCommandGB = %d, want 12", cfg.Agentflow.MemoryPerCommandGB)
	}
	if cfg.Agentflow.DataDir != "/custom/data" {
		t.Errorf("data_dir = %q, want /custom/data", cfg.Agentflow.DataDir)
	}
}

func writeMemoryConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "unified.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}
