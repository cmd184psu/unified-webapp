package store

import (
	"context"
	"testing"
)

// seat_mux is "tmux" or "termsvc:<absolute termd socket path>".
func TestSeatMuxSettingAcceptsTheTerminalService(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.UpdateSettings(ctx, "t", map[string]string{"seat_mux": "termsvc:/run/termd/termd.sock"}); err != nil {
		t.Fatalf("termsvc with a socket: %v", err)
	}
	set, err := s.GetSettings(ctx)
	if err != nil || set.SeatMux != "termsvc:/run/termd/termd.sock" {
		t.Fatalf("SeatMux = %q, %v", set.SeatMux, err)
	}
	for _, bad := range []string{"termsvc", "termsvc:", "termsvc:rel.sock", "screen"} {
		if err := s.UpdateSettings(ctx, "t", map[string]string{"seat_mux": bad}); err == nil {
			t.Errorf("seat_mux %q was accepted", bad)
		}
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"seat_mux": "tmux"}); err != nil {
		t.Fatalf("tmux: %v", err)
	}
}
