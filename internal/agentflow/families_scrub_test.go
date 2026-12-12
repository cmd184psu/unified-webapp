package agentflow

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestFamiliesScrub proves the retired families UI names and button labels are
// gone from the agentflow module and web client. The forbidden tokens are rebuilt
// by concatenation so this file does not itself contain any of them.
func TestFamiliesScrub(t *testing.T) {
	identifiers := []string{
		"ADD" + "_" + "FIELDS",
		"ROW" + "_" + "FIELDS",
		"Model" + "Family",
		"Families" + "View",
		"Families" + "Lightbox",
		"Family" + "Editor",
		"Families" + "List" + "Editor",
		"Family" + "List" + "Editor",
		"open" + "Families",
		"open" + "Families" + "Editor",
		"Families" + "Editor",
		"mount" + "Families",
		"create" + "Families" + "Editor",
	}
	labels := []string{
		"Manage" + " " + "families",
		"Edit" + " " + "families",
		"Family" + " " + "editor",
		"Open" + " " + "families",
	}

	patterns := make([]*regexp.Regexp, 0, len(identifiers)+len(labels))
	for _, name := range identifiers {
		patterns = append(patterns, regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`))
	}
	for _, name := range labels {
		patterns = append(patterns, regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`))
	}

	roots := []string{".", "../../web/agentflow"}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				name := entry.Name()
				if name == ".git" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			for _, pattern := range patterns {
				if loc := pattern.FindStringIndex(path); loc != nil {
					t.Errorf("%s: forbidden family name %q in path", path, path[loc[0]:loc[1]])
				}
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text := string(data)
			lines := strings.Split(text, "\n")
			for i, line := range lines {
				for _, pattern := range patterns {
					if loc := pattern.FindStringIndex(line); loc != nil {
						t.Errorf("%s:%d: forbidden family name %q", path, i+1, line[loc[0]:loc[1]])
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
}
