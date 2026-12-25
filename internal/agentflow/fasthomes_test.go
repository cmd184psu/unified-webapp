package agentflow

import "testing"

func TestOnlyTheSeatsOfAFastHomeAreFast(t *testing.T) {
	profiles := withFastHomes(seatProfiles(`{"fb-1a":{"home":"home-1"},"fb-1b":{"home":"home-1"},"fb-2a":{"home":"home-2"},"alone":{}}`), []string{"home-1", "alone"})
	for name, want := range map[string]bool{"fb-1a": true, "fb-1b": true, "fb-2a": false, "alone": true, "freebuff": false} {
		if profiles[name].Fast != want {
			t.Errorf("%s is fast: %v, want %v", name, profiles[name].Fast, want)
		}
	}
}
