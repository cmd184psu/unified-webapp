package verify

import (
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/pages"
)

// pageFaultTexts says what a change leaves undone in a page, or in the tests of one (UNIFIED-294).
func pageFaultTexts(file string, before, after []byte) []string {
	var out []string
	for _, f := range pages.Faults(file, string(before), string(after)) {
		out = append(out, fmt.Sprintf("%s:%d: %s", file, f.Line, f.Text))
	}
	return out
}
