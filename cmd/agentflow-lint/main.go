// Command agentflow-lint holds the changes between two commits to the binding code rules, whoever wrote them (S2).
// Usage: agentflow-lint <from> <to>, inside the repository. It ends with 1 when the change breaks a rule.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/lint"
)

// change is what lies between two commits of the repository in dir.
type change struct{ dir, from, to string }

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: agentflow-lint <from> <to>")
		os.Exit(2)
	}
	found, err := broken(change{dir: ".", from: os.Args[1], to: os.Args[2]})
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentflow-lint:", err)
		os.Exit(2)
	}
	if len(found) > 0 {
		fmt.Printf("%s\n%d places break the code rules (internal/agentflow/prompts/standards.md)\n", strings.Join(found, "\n"), len(found))
		os.Exit(1)
	}
}

// broken lists every place where the change breaks a binding rule.
func broken(c change) ([]string, error) {
	names, err := git(c.dir, "diff", "--name-only", "--no-renames", "--diff-filter=AM", c.from, c.to)
	if err != nil {
		return nil, fmt.Errorf("compare %s with %s: %w", c.from, c.to, err)
	}
	var out []string
	for _, file := range strings.Fields(string(names)) {
		out = append(out, c.inFile(file)...)
	}
	return out, nil
}

func (c change) inFile(file string) []string {
	after, err := git(c.dir, "show", c.to+":"+file)
	if err != nil {
		return []string{file + ": cannot be read: " + err.Error()}
	}
	before, _ := git(c.dir, "show", c.from+":"+file) // none for a new file
	var out []string
	for _, v := range append(lint.Added(file, before, after), lint.Untested(file, after, c.around(file))...) {
		out = append(out, fmt.Sprintf("%s:%d: %s", file, v.Line, v.Message))
	}
	if text := lint.TooLong(file, before, after); text != "" {
		out = append(out, text)
	}
	return out
}

// around reads the folder of a file: its code before the change, and its tests after it.
func (c change) around(file string) lint.Folder {
	dir, ext := path.Dir(file), path.Ext(file)
	before, _ := git(c.dir, "grep", "-h", "-I", "-e", "", c.from, "--", ":(top,glob)"+path.Join(dir, "*"+ext))
	tests, _ := git(c.dir, "grep", "-h", "-I", "-e", "", c.to, "--", ":(top,glob)"+path.Join(dir, "*_test"+ext), ":(top,glob)"+path.Join(dir, "*.test"+ext))
	return lint.Folder{Before: before, Tests: tests}
}

func git(dir string, args ...string) ([]byte, error) {
	return exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
}
