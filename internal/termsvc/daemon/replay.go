package daemon

import "regexp"

// queryRE matches the escape sequences with which a program asks its terminal a question and
// waits for the answer: colour and palette queries, device attributes, cursor position and status
// reports, mode queries, the keyboard protocol query, the terminal version, window size reports
// and status-string queries. Sequences that only change state (setting a colour, pushing or
// popping the keyboard protocol, saving a title, moving the cursor) are not matched.
var queryRE = regexp.MustCompile(
	// OSC colour queries: foreground, background, cursor, palette entries; BEL or ST terminated.
	`\x1b\](?:4;[0-9]+|10|11|12|17|19);\?(?:\x07|\x1b\\)` +
		// Device attributes: primary, secondary, tertiary.
		`|\x1b\[[>=]?0?c` +
		// Device status and cursor position reports.
		`|\x1b\[\??(?:5|6|15|25|26|53|55|56|62|63|75|85)n` +
		// Mode queries (DECRQM), ANSI and private.
		`|\x1b\[\??[0-9;]*\$p` +
		// Keyboard protocol query.
		`|\x1b\[\?u` +
		// Terminal version (XTVERSION).
		`|\x1b\[>0?q` +
		// Window state and size reports.
		`|\x1b\[(?:11|13|14|15|16|18|19|20|21)t` +
		// Status string (DECRQSS) and terminfo (XTGETTCAP) queries.
		`|\x1bP[$+]q[^\x1b]*\x1b\\`,
)

// stripQueries returns replay without its terminal queries. The replay a client gets when it
// attaches is history: a query inside it was asked and answered long ago, and the client's own
// terminal would answer it again, delivering the stale answers to the program as typed input.
func stripQueries(replay []byte) []byte {
	return queryRE.ReplaceAll(replay, nil)
}
