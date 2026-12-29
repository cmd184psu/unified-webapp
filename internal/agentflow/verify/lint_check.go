package verify

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	agentflowlint "cmd184psu/unified-webapp/internal/agentflow/lint"
)

// LintCheck holds a change to the code rules (S1, S2). With mode enforce, a change that brings in what a binding rule
// forbids, a file that is too long, or an exception nobody approved fails. With warn that is only noted. The other rules
// guess, and an exception that is not needed any more does no harm: both are noted in either mode. It returns the check,
// the notes, and whether it ran at all (off does not).
func LintCheck(ctx context.Context, root, gitDir, base string, files []string, mode string) (Check, []string, bool) {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		mode = "warn"
	}
	if mode == "off" {
		return Check{}, []string{}, false
	}

	violations := agentflowlint.LintDiff(changedDiff(ctx, gitDir, root, base, files))
	exceptionsRel := exceptionsFile(root)
	worktreeExceptions := headExceptions(root, exceptionsRel)
	baseList := baseExceptions(ctx, gitDir, root, base, exceptionsRel)
	relevantList := relevantExceptions(worktreeExceptions, files)

	lintCheck := Check{Name: CheckLint, Pass: true}
	reported := violations
	if len(worktreeExceptions) > 0 {
		reported = agentflowlint.ApplyExceptions(violations, worktreeExceptions)
	}

	details := brokenRules(ctx, root, gitDir, base, files, worktreeExceptions)
	var warnings []string
	for _, v := range reported {
		if text := violationText(v); !agentflowlint.IsBinding(v.Rule) && !slices.Contains(details, text) {
			warnings = append(warnings, text)
		}
	}
	if len(relevantList) > 0 {
		alreadyStale := map[string]bool{}
		for _, e := range agentflowlint.StaleExceptions(baseFileViolations(ctx, gitDir, root, base, files), relevantList) {
			alreadyStale[e.Identity()] = true
		}
		for _, e := range agentflowlint.StaleExceptions(worktreeFileViolations(root, files), relevantList) {
			if alreadyStale[e.Identity()] {
				continue
			}
			warnings = append(warnings, "stale exception entry: "+e.Raw)
		}
	}
	if agentflowlint.RejectsAddedEntries(baseList, worktreeExceptions) {
		msg := "the task adds an exception entry without owner approval"
		if err := agentflowlint.CheckExceptionChanges(violations, baseList, worktreeExceptions); err != nil {
			msg = err.Error()
		}
		details = append(details, msg)
	}

	if mode == "warn" {
		return lintCheck, append(details, warnings...), true
	}
	lintCheck.Pass, lintCheck.Details = len(details) == 0, details
	return lintCheck, warnings, true
}

// brokenRules compares every changed file as a whole with what it was before, and says which binding rules the change breaks.
func brokenRules(ctx context.Context, root, gitDir, base string, files []string, allowed agentflowlint.Exceptions) []string {
	var out []string
	for _, f := range files {
		after, ok, _ := readCapped(filepath.Join(root, filepath.FromSlash(f)))
		if !ok {
			continue
		}
		before, err := git(ctx, gitDir, root, "show", base+":"+f)
		if err != nil {
			before = nil // a new file
		}
		added := agentflowlint.Added(f, before, after)
		added = append(added, agentflowlint.Untested(f, after, folderAround(ctx, root, gitDir, base, f, files))...)
		if len(allowed) > 0 {
			added = agentflowlint.ApplyExceptions(added, allowed)
		}
		for _, v := range added {
			out = append(out, violationText(v))
		}
		out = append(out, pageFaultTexts(f, before, after)...)
		if text := agentflowlint.TooLong(f, before, after); text != "" {
			out = append(out, text+". Make it shorter. When that cannot be done, ask in `needs_files` for a new file and say which part of this one it takes over.")
		}
	}
	return out
}

func violationText(v agentflowlint.Violation) string {
	f := v.File
	if f == "" {
		f = v.Path
	}
	return fmt.Sprintf("%s:%d: %s (%s)", f, v.Line, v.Rule, v.Message)
}
