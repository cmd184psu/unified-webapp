// Copyright (c) 2026 cmd184psu
// SPDX-License-Identifier: MIT

package coord

import (
	"encoding/json"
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
