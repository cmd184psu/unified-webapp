package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The defaults the page shows are the ones a new installation has, and going back to one is accepted.
func TestEverySettingShowsItsRealDefault(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "af.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	s, err := st.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range settingRows(s) {
		if row.Value != row.Default {
			t.Errorf("%s: a new installation has %q, the page says the default is %q", row.Key, row.Value, row.Default)
		}
		if row.Label == "" || row.Group == "" || row.Kind == "" || seen[row.Key] {
			t.Errorf("%s: no label, group or kind, or listed twice", row.Key)
		}
		seen[row.Key] = true
		if err := st.UpdateSettings(ctx, "t", map[string]string{row.Key: row.Default}); err != nil {
			t.Errorf("%s: going back to the default is refused: %v", row.Key, err)
		}
	}
	for key := range settingsView(s) {
		if !seen[key] && !shownElsewhere[key] {
			t.Errorf("%s is on no page", key)
		}
	}
}

// shownElsewhere are settings with their own place, or none on purpose.
var shownElsewhere = map[string]bool{
	"opening_lines": true, "seat_mux": true, "seat_profiles": true, // the Seats page and the seats' own set-up
	"botchat_mode":         true, // handing work out through BotChat is going away
	"save_critic_findings": true, // a study that ends
}

func TestTheSettingsPageGetsAChangedValueWithItsDefault(t *testing.T) {
	f := newFlow(t, envOpt{widthZero: true})
	if err := f.st.UpdateSettings(context.Background(), "t", map[string]string{"load_cap_tenths": "20", "house_rules": "# All\n- short"}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Settings []settingRow `json:"settings"`
	}
	if err := json.Unmarshal(f.ok("GET", "/api/settings/all", nil, http.StatusOK), &got); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, row := range got.Settings {
		switch row.Key {
		case "load_cap_tenths":
			found++
			if row.Value != "20" || row.Default != "15" {
				t.Errorf("load cap = %q, default %q", row.Value, row.Default)
			}
		case "house_rules":
			found++
			if row.Value != "# All\n- short" || row.Default == "" || row.Default == row.Value {
				t.Errorf("house rules = %q, default %q", row.Value, row.Default)
			}
		}
	}
	if found != 2 {
		t.Errorf("%d of the 2 settings are on the page", found)
	}
}
