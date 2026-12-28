package seat

import (
	"regexp"
	"strings"
)

// programMessageLines is the default size of the program region: the last non-empty lines of the
// screen, where the program puts its own prompt, status or message box.
const programMessageLines = 12

// ProgramRegion returns the part of screen where the program itself shows its messages: the last
// lines of the screen, never the scrollback above them. It is "" when the seat is working, because
// then the program's own text is a status line, not a message to act on.
//
// Working is judged on the tail only, as atPrompt does: an old "thinking..." line far up in the chat
// must not hide a real halt or retry message at the bottom. seatBusy keeps its own, wider guard for
// the live busy signs. Working-sign detectors do not use this helper.
func ProgramRegion(prof Profile, screen string, lines int) string {
	if lines <= 0 {
		lines = programMessageLines
	}
	tail := lastLines(screen, lines)
	if ReadScreenState(prof, tail) == ScreenStateWorking || seatBusy(prof, screen) {
		return ""
	}
	return tail
}

// ProgramSays reports whether one of texts appears in the program region of screen. It is the one
// rule for every program-message check.
func ProgramSays(prof Profile, screen string, lines int, texts []string) bool {
	region := ProgramRegion(prof, screen, lines)
	if region == "" {
		return false
	}
	for _, text := range texts {
		if text != "" && strings.Contains(region, text) {
			return true
		}
	}
	return false
}

// ProgramMatches reports whether re matches the program region of screen. It returns false while
// the program region is empty, so a working screen never matches.
func ProgramMatches(prof Profile, screen string, re *regexp.Regexp) bool {
	if re == nil {
		return false
	}
	region := ProgramRegion(prof, screen, programMessageLines)
	if region == "" {
		return false
	}
	return re.MatchString(region)
}
