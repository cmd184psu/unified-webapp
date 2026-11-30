package coord

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestB122OwnerDeclaredProviderRoundTrip(t *testing.T) {
	for _, provider := range []string{"demo-local-provider", "demo-peer-provider"} {
		t.Run(provider, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "seats.json")
			data := map[string]any{"seats": []any{map[string]any{"callsign": "shared", "kind": "freebuff", "where": "sharedterm", "provider": provider}}}
			b, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
			r, err := LoadRegistry(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Save(path); err != nil {
				t.Fatal(err)
			}
			b, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var after struct {
				Seats []struct{ Provider, Kind string }
			}
			if err := json.Unmarshal(b, &after); err != nil {
				t.Fatal(err)
			}
			if len(after.Seats) != 1 || after.Seats[0].Kind != "freebuff" {
				t.Fatal("lost control seat")
			}
			if after.Seats[0].Provider != provider {
				t.Errorf("registry lost provider %q after owning-node read/write, got %q", provider, after.Seats[0].Provider)
			}
		})
	}
}
