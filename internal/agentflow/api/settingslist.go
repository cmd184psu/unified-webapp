package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// settingRow is one setting as the "All settings" page shows it.
type settingRow struct {
	store.SettingInfo
	Value string `json:"value"`
}

// getSettingsList answers the "All settings" page (U10): every setting with its value and its default.
func (a *API) getSettingsList(w http.ResponseWriter, r *http.Request) {
	s, err := a.deps.Store.GetSettings(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settingRows(s)})
}

func settingRows(s store.Settings) []settingRow {
	values := settingsView(s)
	var rows []settingRow
	for _, info := range store.SettingsList() {
		if info.Key == "house_rules" {
			info.Default = houseRulesText(store.Settings{})
		}
		rows = append(rows, settingRow{SettingInfo: info, Value: settingText(s, values, info.Key)})
	}
	return rows
}

// settingText is a setting's value as text, the way it is saved.
func settingText(s store.Settings, values map[string]any, key string) string {
	switch v := values[key].(type) {
	case nil:
		return fmt.Sprint(s.Tuned(key))
	case string:
		return v
	case []string:
		text, _ := json.Marshal(v)
		return string(text)
	default:
		return fmt.Sprint(v)
	}
}
