package seat

import (
	"regexp"
	"strings"
)

// ReadScreenState classifies a seat's screen using the profile's ScreenTexts table.
// Each state lists the texts that indicate it; the first state (in priority order)
// whose text appears in the screen wins. Whitespace is ignored when matching so that
// wording such as "log in" matches a "login" entry.
func ReadScreenState(profile Profile, screen string) ScreenState {
	compactedScreen := normalizeScreen(screen)

	// States are checked in priority order so that a screen showing several markers
	// (for example an error that mentions "refused", or an idle prompt that contains
	// "ad" in a capitalised word) is classified by its most specific marker.
	order := []ScreenState{
		ScreenStateWorking,
		ScreenStateError,
		ScreenStateRefused,
		ScreenStateNeedsLogin,
		ScreenStateIdle,
		ScreenStateAdOrBanner,
		ScreenStateUnknown,
	}

	seen := make(map[ScreenState]bool, len(order))
	for _, state := range order {
		seen[state] = true
		for _, text := range profile.ScreenTexts[state] {
			if text != "" && strings.Contains(compactedScreen, normalizeScreen(text)) {
				return state
			}
		}
	}
	// Any state not covered by the priority list above.
	for state, texts := range profile.ScreenTexts {
		if seen[state] {
			continue
		}
		for _, text := range texts {
			if text != "" && strings.Contains(compactedScreen, normalizeScreen(text)) {
				return state
			}
		}
	}
	return ScreenStateUnknown
}

// normalizeScreen lowercases s and removes all whitespace, so that screen texts can be
// matched case-insensitively and regardless of spacing ("log in" matches "login").
func normalizeScreen(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), "")
}

// RefusedStrike parses the strike number from Freebuff's "did not send this message"
// box. It returns 0 when no strike count is present.
func RefusedStrike(screen string) int {
	// "Strike count: 3" / "Strike: 3" / "3 strikes"
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)strike[^0-9]{0,30}(\d+)`),
		regexp.MustCompile(`(?i)(\d+)[^0-9]{0,30}strike`),
	}
	for _, re := range patterns {
		if m := re.FindStringSubmatch(screen); len(m) == 2 {
			n := 0
			for _, c := range m[1] {
				n = n*10 + int(c-'0')
			}
			return n
		}
	}
	return 0
}
