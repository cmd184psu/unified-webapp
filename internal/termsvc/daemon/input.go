package daemon

import "bytes"

// focusReports are what a terminal sends when it has been asked for focus reports
// (mode 1004): ESC [ I when it gains focus and ESC [ O when it loses it.
var focusReports = [][]byte{[]byte("\x1b[I"), []byte("\x1b[O")}

// stripFocusReports returns input without terminal focus reports. A seat's program has no window
// of its own: the focus of whichever browser or terminal happens to be attached says nothing
// about it, and a program that was told "focus out" ignores typed text until it hears "focus in".
// Dropping the reports keeps a seat always ready for input, from a viewer and from AF alike.
func stripFocusReports(input []byte) []byte {
	out := input
	for _, r := range focusReports {
		if bytes.Contains(out, r) {
			out = bytes.ReplaceAll(out, r, nil)
		}
	}
	return out
}
