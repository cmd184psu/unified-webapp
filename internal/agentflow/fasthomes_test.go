package agentflow

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

func TestOnlyTheSeatsOfAFastHomeAreFast(t *testing.T) {
	profiles := withFastHomes(seatProfiles(`{"fb-1a":{"home":"home-1"},"fb-1b":{"home":"home-1"},"fb-2a":{"home":"home-2"},"alone":{}}`), []string{"home-1", "alone"})
	for name, want := range map[string]bool{"fb-1a": true, "fb-1b": true, "fb-2a": false, "alone": true, "freebuff": false} {
		if profiles[name].Fast != want {
			t.Errorf("%s is fast: %v, want %v", name, profiles[name].Fast, want)
		}
	}
}

// bannerMux is a multiplexer that shows a fixed screen for one session.
type bannerMux struct {
	mux.Fake
	session string
	screen  string
}

func (b *bannerMux) Capture(_ context.Context, name string, _ int) (string, error) {
	if name != b.session {
		return "", mux.ErrNoSession
	}
	return b.screen, nil
}

func TestSeatBannerForwardsToTerminalAdapter(t *testing.T) {
	screen := "› DeepSeek V4.1 Flash • /model to change · Chat: New chat\n"
	term := &bannerMux{session: "sess-fb-1a", screen: screen}
	s := &seats{term: &seat.Adapter{Mux: func(context.Context) (mux.Multiplexer, error) { return term, nil }}}
	if got := s.SeatBanner(context.Background(), "sess-fb-1a", "fb-1a"); got != "› DeepSeek V4.1 Flash • /model to change · Chat: New chat" {
		t.Fatalf("SeatBanner = %q, want the terminal adapter's banner", got)
	}
	if got := s.SeatBanner(context.Background(), "other", "fb-1a"); got != "" {
		t.Fatalf("SeatBanner for an unknown session = %q, want empty", got)
	}
	if got := (&seats{}).SeatBanner(context.Background(), "sess-fb-1a", "fb-1a"); got != "" {
		t.Fatalf("SeatBanner without a terminal adapter = %q, want empty", got)
	}
}
