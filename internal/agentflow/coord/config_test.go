// Copyright (c) 2026 cmd184psu
// SPDX-License-Identifier: MIT

package coord

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigPeerSeatManagersRoundTrip(t *testing.T) {
	c := Config{PeerSeatManagers: map[string]string{"peer-a": "pairing-1"}}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"peer_seat_managers"`) {
		t.Fatalf("json name missing from %s", b)
	}
	var got Config
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(got.PeerSeatManagers) != 1 || got.PeerSeatManagers["peer-a"] != "pairing-1" {
		t.Fatalf("got %v, want peer-a -> pairing-1", got.PeerSeatManagers)
	}
}

func TestConfigPeerSeatManagersOmittedWhenUnset(t *testing.T) {
	b, err := json.Marshal(Config{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "peer_seat_managers") {
		t.Fatalf("unset map was written: %s", b)
	}
}

// coord-sample.json at the repo root is the example people copy to <data dir>/coord.json (the real
// file is runtime data and is not in the repo). It must stay valid: every key is one the Config
// knows (strict decoding), and Load accepts it.
func TestCoordSampleLoadsAndHasNoUnknownKeys(t *testing.T) {
	raw, err := os.ReadFile("../../../coord-sample.json")
	if err != nil {
		t.Fatalf("the sample is missing: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		t.Fatalf("coord-sample.json has a key the Config does not know, or is malformed: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ConfigFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load rejects the sample: %v", err)
	}
	if loaded == nil || len(loaded.Seats) == 0 || len(loaded.Repos) == 0 {
		t.Fatalf("the sample should show a seat and a repo, got %+v", loaded)
	}
	if loaded.Enabled {
		t.Fatal("the sample must be disabled and dry-run so copying it does nothing until it is edited")
	}
}
