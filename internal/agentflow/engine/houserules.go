package engine

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
)

// House rules are the owner's rules for all code that comes out of AF. They are one text in the settings
// (T14), divided by headings into rules for all work and rules for one kind of work, and a task gets only
// the ones that fit its files (T17).

// A heading such as "## For Go" starts the rules of one kind of work.
const (
	kindPages        = "pages"
	kindGo           = "Go"
	kindConcurrentGo = "concurrent Go"
	ruleHeading      = "## For "
)

var pageFiles = []string{".html", ".css", ".js", ".mjs", ".jsx", ".ts", ".tsx"}

// kindsOfWork are the kinds of work these files are. No files means work on a whole project: every kind.
func kindsOfWork(files []string, concurrent bool) []string {
	if len(files) == 0 {
		return []string{kindPages, kindGo, kindConcurrentGo}
	}
	var kinds []string
	for _, f := range files {
		switch ext := strings.ToLower(filepath.Ext(f)); {
		case slices.Contains(pageFiles, ext):
			kinds = append(kinds, kindPages)
		case ext == ".go" && concurrent:
			kinds = append(kinds, kindGo, kindConcurrentGo)
		case ext == ".go":
			kinds = append(kinds, kindGo)
		}
	}
	return kinds
}

// rulesFor leaves out the parts that are for another kind of work. A heading that names no known kind is
// kept, so nothing the owner writes gets lost.
func rulesFor(text string, files []string, concurrent bool) string {
	known, kinds := []string{kindPages, kindGo, kindConcurrentGo}, kindsOfWork(files, concurrent)
	var out []string
	keep := true
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if kind, ok := strings.CutPrefix(line, ruleHeading); ok {
			kind = strings.TrimSpace(kind)
			keep = slices.Contains(kinds, kind) || !slices.Contains(known, kind)
		}
		if keep {
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// houseRules is the owner's text, or the built-in one, for work on these files.
func (e *Engine) houseRules(ctx context.Context, files []string, concurrent bool) (string, error) {
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return "", err
	}
	text := set.HouseRules
	if text == "" {
		if text, err = prompts.Load("standards"); err != nil {
			return "", err
		}
	}
	return rulesFor(text, files, concurrent), nil
}

// stageRules are the house rules for one stage: those of its task's files, or all of them for a stage that
// belongs to a whole effort.
func (e *Engine) stageRules(ctx context.Context, st model.Stage) (string, error) {
	if st.Attempt == 0 {
		return e.houseRules(ctx, nil, false)
	}
	att, err := e.deps.Store.GetAttempt(ctx, st.Attempt)
	if err != nil {
		return "", err
	}
	task, err := e.deps.Store.GetTask(ctx, att.Task)
	if err != nil {
		return "", err
	}
	return e.houseRules(ctx, task.FilesTouched, concurrentGo(att.Worktree, task))
}

var (
	concurrentCode = regexp.MustCompile(`\bgo func\b|\bgo [\w.]+\(|\bchan\b|\bsync\.|\batomic\.|"net/http"|"database/sql"`)
	concurrentWord = regexp.MustCompile(`(?i)goroutine|mutex|semaphore|in parallel|concurren|\bhttp\b|\bserver\b|\bdatabase\b|sqlite`)
)

// concurrentGo says whether a task's Go code runs things at the same time (T18): its files do already, or
// its description asks for it. A server and a database count: both serve many callers at once.
func concurrentGo(worktree string, task model.Task) bool {
	if concurrentWord.MatchString(task.Prompt) {
		return true
	}
	for _, f := range task.FilesTouched {
		if filepath.Ext(f) != ".go" {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(worktree, filepath.FromSlash(f))); err == nil && concurrentCode.Match(b) {
			return true
		}
	}
	return false
}
