package verify

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// shownLines is how much of a command's output a page shows while a check runs. The report keeps the rest.
const shownLines = 200

// progress tells a page what a check does. The commands run at once, so each one writes its lines together.
type progress struct {
	mu sync.Mutex
	to io.Writer // nil: nobody is told
}

func (p *progress) say(format string, args ...any) {
	if p == nil || p.to == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.to, format+"\n", args...)
}

func (p *progress) ended(r CommandResult, err error, took time.Duration) {
	took = took.Round(time.Second)
	if err != nil {
		p.say("%s\nit could not run, after %s: %v\n", r.Argv, took, err)
		return
	}
	p.say("%s, after %s\n", DescribeResult(r), took)
}

// DescribeResult is a command, the end of its output and how it ended, for a page.
func DescribeResult(r CommandResult) string {
	lines := strings.Split(strings.TrimSpace(r.Output), "\n")
	if len(lines) > shownLines {
		lines = append([]string{"…"}, lines[len(lines)-shownLines:]...)
	}
	how := "passed"
	switch {
	case r.TimedOut:
		how = "stopped: it took too long"
	case r.Failed():
		how = fmt.Sprintf("failed with exit code %d", r.ExitCode)
	}
	if r.Node != "" {
		how += " on " + r.Node
	}
	return strings.Join([]string{"$ " + r.Argv.String(), strings.Join(lines, "\n"), "→ " + how}, "\n")
}
