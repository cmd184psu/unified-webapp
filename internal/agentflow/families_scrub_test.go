package agentflow

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The trees the retired families names must be gone from.
const (
	familiesGoRoot  = "."
	familiesWebRoot = "../../web/agentflow"
)

// TestFamiliesScrub proves the retired families UI names, button labels, API
// and store aliases are gone from the agentflow module and web client, and that
// one button opens the families editor. The forbidden tokens are rebuilt by
// concatenation so this file does not itself contain any of them.
func TestFamiliesScrub(t *testing.T) {
	patterns := familiesForbiddenPatterns()
	for _, root := range []string{familiesGoRoot, familiesWebRoot} {
		for _, path := range familiesFiles(t, root) {
			checkFamiliesPath(t, path, patterns)
			checkFamiliesContent(t, path, patterns)
		}
	}
	checkFamiliesEditorButtons(t, familiesWebRoot)
}

// familiesForbiddenPatterns matches each retired identifier and button label as
// a whole word.
func familiesForbiddenPatterns() []*regexp.Regexp {
	names := []string{
		"ADD" + "_" + "FIELDS",
		"ROW" + "_" + "FIELDS",
		"Model" + "Family",
		"Families" + "View",
		"Families" + "Lightbox",
		"Family" + "Editor",
		"Families" + "List" + "Editor",
		"Family" + "List" + "Editor",
		"open" + "Families" + "Editor",
		"Families" + "Editor",
		"mount" + "Families",
		"create" + "Families" + "Editor",
		// removed API and store aliases
		"family" + "StrField",
		"family" + "BoolField",
		"Create" + "Family",
		"New" + "Family",
		"Add" + "Family" + "Name",
		"Create" + "Family" + "Name",
		"Add" + "Families",
		"Rename" + "Family" + "To",
		"Rename" + "Family" + "Name",
		"Delete" + "Family" + "Confirmed",
		"Delete" + "Family" + "If" + "Unused",
		"Unlabel" + "And" + "Delete" + "Family",
		"Family" + "Models",
		"Family" + "Use" + "Names",
		"Load" + "Family" + "Labels",
		"Load" + "Family" + "Map",
		"load" + "Families",
		"load" + "Family" + "Labels",
		"load" + "Family" + "Map",
		// removed button labels
		"Manage" + " " + "families",
		"Edit" + " " + "families",
		"Family" + " " + "editor",
		"Open" + " " + "families",
	}
	patterns := make([]*regexp.Regexp, 0, len(names)+1)
	for _, name := range names {
		patterns = append(patterns, regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`))
	}
	return patterns
}

// familiesFiles lists the files under root, skipping the trees no source lives in.
func familiesFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	collectFamiliesFiles(t, root, &files)
	return files
}

func collectFamiliesFiles(t *testing.T, dir string, files *[]string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" {
				continue
			}
			collectFamiliesFiles(t, path, files)
			continue
		}
		*files = append(*files, path)
	}
}

// checkFamiliesPath fails when a file name carries a retired name.
func checkFamiliesPath(t *testing.T, path string, patterns []*regexp.Regexp) {
	t.Helper()
	for _, pattern := range patterns {
		if loc := pattern.FindStringIndex(path); loc != nil {
			t.Errorf("%s: forbidden family name %q in path", path, path[loc[0]:loc[1]])
		}
	}
	if match, bad := badOpenFamilies(path); bad {
		t.Errorf("%s: forbidden family name %q in path", path, match)
	}
}

// checkFamiliesContent fails when a line of the file carries a retired name.
func checkFamiliesContent(t *testing.T, path string, patterns []*regexp.Regexp) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	for i, line := range strings.Split(string(data), "\n") {
		for _, pattern := range patterns {
			if loc := pattern.FindStringIndex(line); loc != nil {
				t.Errorf("%s:%d: forbidden family name %q", path, i+1, line[loc[0]:loc[1]])
			}
		}
		if match, bad := badOpenFamilies(line); bad {
			t.Errorf("%s:%d: forbidden family name %q", path, i+1, match)
		}
	}
}

// familiesButtonCounts counts the controls in one file that open the editor.
type familiesButtonCounts struct {
	labelled int // buttons labelled Families
	openers  int // lines that open the list from a button
}

// checkFamiliesEditorButtons fails when one web file has more than one control
// that opens the families editor, or the source has more than one in total. The
// generated bundle mirrors the source, so it is left out of the total.
func checkFamiliesEditorButtons(t *testing.T, root string) {
	t.Helper()
	labelled := regexp.MustCompile(`button\s*\(\s*['"]Families['"]`)
	total := familiesButtonCounts{}
	for _, path := range familiesFiles(t, root) {
		counts := countFamiliesEditorButtons(t, path, labelled)
		if counts.labelled > 1 {
			t.Errorf("%s: %d buttons open the families editor (%d labelled Families), want one", path, counts.labelled, counts.labelled)
		}
		if counts.openers > 1 {
			t.Errorf("%s: %d buttons open the families editor (%d list openers), want one", path, counts.openers, counts.openers)
		}
		if familiesGeneratedFile(path) {
			continue
		}
		total.labelled += counts.labelled
		total.openers += counts.openers
	}
	if total.labelled > 1 {
		t.Errorf("%d buttons open the families editor, want one", total.labelled)
	}
	if total.openers > 1 {
		t.Errorf("%d buttons open the families editor, want one", total.openers)
	}
}

// familiesGeneratedFile reports whether path is a generated artifact (the
// bundle or a source map) that mirrors source already counted elsewhere.
func familiesGeneratedFile(path string) bool {
	base := filepath.Base(path)
	return base == "bundle.js" || strings.HasSuffix(base, ".map")
}

func countFamiliesEditorButtons(t *testing.T, path string, labelled *regexp.Regexp) familiesButtonCounts {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var counts familiesButtonCounts
	for _, line := range strings.Split(string(data), "\n") {
		if labelled.MatchString(line) {
			counts.labelled++
		}
		if strings.Contains(line, "button") && strings.Contains(line, "open"+"Families"+"List") {
			counts.openers++
		}
	}
	return counts
}

func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

// badOpenFamilies reports whether s contains the open-families token anywhere
// other than as the allowed list variant.
func badOpenFamilies(s string) (string, bool) {
	needle := "open" + "Families"
	allowed := "open" + "Families" + "List"
	i := 0
	for {
		j := strings.Index(s[i:], needle)
		if j < 0 {
			return "", false
		}
		j += i
		if j == 0 || !isIdentChar(s[j-1]) {
			if !strings.HasPrefix(s[j:], allowed) {
				return s[j : j+len(needle)], true
			}
		}
		i = j + len(needle)
		if i >= len(s) {
			return "", false
		}
	}
}
