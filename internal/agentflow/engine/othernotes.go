package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/research"
)

// otherNotes are the claims of the notes in the same folder that were read from the same source, at most so many.
// Two notes can contradict each other, and only the reviewer of the later one can see it.
func otherNotes(path, note string, most int) (string, error) {
	mine, _ := research.ReadNote(note)
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || filepath.Ext(name) != ".md" || name == filepath.Base(path) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			return "", err
		}
		claims, _ := research.ReadNote(string(b))
		claims = claims[:min(len(claims), most)]
		if !research.SameSource(mine, claims) {
			continue
		}
		most -= len(claims)
		fmt.Fprintf(&out, "\n### %s\n\n", name)
		for _, claim := range claims {
			fmt.Fprintf(&out, "- [%s] %s\n", claim.Mark, claim.Text)
		}
	}
	return out.String(), nil
}
