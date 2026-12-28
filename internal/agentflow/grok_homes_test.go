package agentflow

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/platform/config"
)

// Startup provisions the four Grok homes with two seats each on the local node.
func TestBuildProvisionsGrokHomes(t *testing.T) {
	t.Setenv("AGENTFLOW_SEAT_BACKOFF", "10m")
	cfg := config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: filepath.Join(t.TempDir(), "af")}
	h, err := Build(cfg, openHost(t))
	if err != nil {
		t.Fatal(err)
	}
	defer h.(io.Closer).Close()

	code, body := get(t, h, "/api/seats/managed?node=local")
	if code != http.StatusOK {
		t.Fatalf("list = %d %s", code, body)
	}
	var list []struct {
		Callsign string `json:"callsign"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, s := range list {
		got[s.Callsign] = true
	}
	for _, home := range []string{"home-1", "home-2", "home-3", "home-4"} {
		for _, side := range []string{"a", "b"} {
			callsign := "grok-" + home + "-" + side
			if !got[callsign] {
				t.Errorf("missing provisioned seat %s; have %s", callsign, body)
			}
		}
	}
}
