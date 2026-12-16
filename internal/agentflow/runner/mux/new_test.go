package mux

import "testing"

// seat_mux names the multiplexer; "termsvc:<socket>" is the terminal service
// reached over that termd unix socket.
func TestNewBuildsTheTermsvcMultiplexerFromItsSocket(t *testing.T) {
	m, err := New("termsvc:/run/termd/termd.sock")
	if err != nil {
		t.Fatal(err)
	}
	ts, ok := m.(*Termsvc)
	if !ok || ts.Socket != "/run/termd/termd.sock" {
		t.Fatalf("New(termsvc:...) = %#v, want a Termsvc on that socket", m)
	}
	if m, err := New("tmux"); err != nil || m == nil {
		t.Fatalf("tmux: %v", err)
	}
	for _, bad := range []string{"termsvc", "termsvc:", "termsvc:relative.sock", "screen"} {
		if _, err := New(bad); err == nil {
			t.Errorf("New(%q) did not fail", bad)
		}
	}
}
