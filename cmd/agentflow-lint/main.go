// Command agentflow-lint holds the changes between two commits to the binding code rules, whoever wrote them (S2).
// Usage: agentflow-lint <from> <to>, inside the repository. It ends with 1 when the change breaks a rule.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/lint"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: agentflow-lint <from> <to>")
		os.Exit(2)
	}
	from, to := os.Args[1], os.Args[2]
	names, err := git("diff", "--name-only", "--no-renames", "--diff-filter=AM", from, to)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agentflow-lint:", err)
		os.Exit(2)
	}
	broken := 0
	for _, file := range strings.Fields(string(names)) {
		broken += report(file, from, to)
	}
	if broken > 0 {
		fmt.Printf("%d places break the code rules (prompts/standards.md)\n", broken)
		os.Exit(1)
	}
}

// report prints what a change breaks in one file and says how many places that are.
func report(file, from, to string) int {
	after, err := git("show", to+":"+file)
	if err != nil {
		return 0
	}
	before, _ := git("show", from+":"+file) // none for a new file
	broken := lint.Added(file, before, after)
	for _, v := range broken {
		fmt.Printf("%s:%d: %s\n", file, v.Line, v.Message)
	}
	if text := lint.TooLong(file, before, after); text != "" {
		fmt.Println(text)
		return len(broken) + 1
	}
	return len(broken)
}

func git(args ...string) ([]byte, error) { return exec.Command("git", args...).Output() }
