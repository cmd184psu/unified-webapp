package verify

import (
	"context"
	"fmt"
	"strings"

	agentflowlint "cmd184psu/unified-webapp/internal/agentflow/lint"
)

// LintCheck runs the diff lint over the changed files, applies the worktree's
// exceptions list, checks for stale exception entries and unapproved added
// entries, and honours mode. It returns the lint check, any warnings produced
// for warn mode, and whether it ran at all (off mode does not run).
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

	var details []string
	var warnings []string
	carry := func(msg string) {
		details = append(details, msg)
		if mode == "warn" {
			warnings = append(warnings, msg)
		}
	}

	for _, v := range reported {
		f := v.File
		if f == "" {
			f = v.Path
		}
		carry(fmt.Sprintf("%s:%d: %s (%s)", f, v.Line, v.Rule, v.Message))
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
			carry("stale exception entry: " + e.Raw)
		}
	}
	if agentflowlint.RejectsAddedEntries(baseList, worktreeExceptions) {
		msg := "the task adds an exception entry without owner approval"
		if err := agentflowlint.CheckExceptionChanges(violations, baseList, worktreeExceptions); err != nil {
			msg = err.Error()
		}
		carry(msg)
	}

	if mode == "warn" {
		lintCheck.Pass = true
		lintCheck.Details = nil
	} else {
		if len(details) > 0 {
			lintCheck.Pass = false
			lintCheck.Details = details
		} else {
			lintCheck.Pass = true
			lintCheck.Details = nil
		}
	}
	return lintCheck, warnings, true
}
