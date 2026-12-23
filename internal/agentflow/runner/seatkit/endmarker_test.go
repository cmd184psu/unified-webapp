package seatkit

import (
	"strings"
	"testing"
)

func TestCheckWordInsideOutputIsTakenOut(t *testing.T) {
	for name, in := range map[string]string{
		"in both places": `{"status":"done","end_marker":"cw-1","output":{"verdict":"pass","end_marker":"cw-1"}}`,
		"only inside":    `{"status":"done","output":{"verdict":"pass","end_marker":"cw-1"}}`,
	} {
		r, err := ParseReport([]byte(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		final, err := Final("critique", r)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.EndMarker != "cw-1" || strings.Contains(final, "end_marker") || !strings.Contains(final, "pass") {
			t.Errorf("%s: word %q, final %s", name, r.EndMarker, final)
		}
	}
}
