package seatkit

import (
	"strings"
	"testing"
)

// Dropped, a seat had no way to ask for a file but to stop and put a question to somebody.
func TestSeatReportKeepsTheFilesItAsksFor(t *testing.T) {
	r, err := ParseReport([]byte(`{"status":"done","summary":"s","needs_files":[{"path":"static/a.css","reason":"why"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	final, err := Final("worker", r)
	if err != nil || !strings.Contains(final, `"needs_files":[{"path":"static/a.css","reason":"why"}]`) {
		t.Fatalf("err %v, final %s", err, final)
	}
}
