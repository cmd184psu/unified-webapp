package seat

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestFreebuffProfileApprovedModels(t *testing.T) {
	prof := Freebuff()

	want := []ApprovedModel{
		{Family: "deepseek", Entry: "DeepSeek V4.1 Flash Efficient", FastEntry: "DeepSeek V4.1 Flash Fast"},
		{Family: "beam", Entry: "Beam 1.0"},
		{Family: "solar", Entry: "Solar Pro 4"},
	}
	if !reflect.DeepEqual(prof.Models, want) {
		t.Fatalf("Freebuff().Models = %+v, want %+v", prof.Models, want)
	}

	if prof.ModelCommand != "/model" {
		t.Errorf("ModelCommand = %q, want %q", prof.ModelCommand, "/model")
	}
	if len(prof.ModelMenuTexts) != 1 || prof.ModelMenuTexts[0] != "choose model" {
		t.Errorf("ModelMenuTexts = %q, want [\"choose model\"]", prof.ModelMenuTexts)
	}
	if prof.ModelCursor != "›" {
		t.Errorf("ModelCursor = %q, want %q", prof.ModelCursor, "›")
	}
	if time.Duration(prof.ModelWait) != 15*time.Second {
		t.Errorf("ModelWait = %s, want 15s", time.Duration(prof.ModelWait))
	}

	// Defaults on a profile without the model fields.
	empty := Profile{}
	if got := modelCommand(empty); got != "/model" {
		t.Errorf("modelCommand(empty) = %q, want %q", got, "/model")
	}
	if got := modelMenuTexts(empty); len(got) != 1 || got[0] != "choose model" {
		t.Errorf("modelMenuTexts(empty) = %q, want [\"choose model\"]", got)
	}
	if got := modelCursor(empty); got != "›" {
		t.Errorf("modelCursor(empty) = %q, want %q", got, "›")
	}
	if got := modelWait(empty); got != 15*time.Second {
		t.Errorf("modelWait(empty) = %s, want 15s", got)
	}

	// A profile JSON without the new fields still loads unchanged.
	const oldJSON = `{"command":["/bin/prog"],"net":true,"reset_command":"/new","halt_texts":["in use elsewhere"]}`
	var loaded Profile
	if err := json.Unmarshal([]byte(oldJSON), &loaded); err != nil {
		t.Fatalf("old profile JSON did not load: %v", err)
	}
	if !reflect.DeepEqual(loaded.Command, []string{"/bin/prog"}) || !loaded.Net || loaded.ResetCommand != "/new" {
		t.Errorf("old profile JSON loaded differently: %+v", loaded)
	}
	if loaded.ModelCommand != "" || len(loaded.ModelMenuTexts) != 0 || loaded.ModelCursor != "" || loaded.ModelWait != 0 || len(loaded.Models) != 0 {
		t.Errorf("old profile JSON set new fields: %+v", loaded)
	}
	if got := modelCommand(loaded); got != "/model" {
		t.Errorf("modelCommand(old profile) = %q, want %q", got, "/model")
	}
	if got := modelWait(loaded); got != 15*time.Second {
		t.Errorf("modelWait(old profile) = %s, want 15s", got)
	}

	// A stored freebuff profile laid over the built-in keeps the approved models.
	base := Freebuff()
	if err := json.Unmarshal([]byte(`{"config_dir":"~/.config/custom"}`), &base); err != nil {
		t.Fatalf("overlay profile JSON did not load: %v", err)
	}
	if base.ConfigDir != "~/.config/custom" {
		t.Errorf("overlay ConfigDir = %q", base.ConfigDir)
	}
	if !reflect.DeepEqual(base.Models, want) {
		t.Errorf("overlay Models = %+v, want %+v", base.Models, want)
	}
}
