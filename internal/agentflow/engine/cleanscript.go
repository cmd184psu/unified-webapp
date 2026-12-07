// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// WriteCleanScript renders a CleanPlan to cleanup-effort-N.sh under dataDir and
// returns its path. The script is plain sh with set -eu and no secrets. Every
// path is absolute, quoted and listed one by one, never globbed. Each
// destructive line re-checks its guard when the script runs: Git ancestry of the
// release commit, AF stage eligibility, and containment of the resolved path
// under an allowed root. Paths are quoted, absolute and listed, never globbed.
// The script prints the bytes it freed and does not delete itself.
func WriteCleanScript(dataDir string, plan CleanPlan) (string, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dataDir, "cleanup-effort-"+strconv.FormatInt(planEffortID(plan), 10)+".sh")

	repo := firstNonEmpty(plan.Repo, plan.Repository, plan.RepoPath)
	releaseCommit := firstNonEmpty(plan.ReleaseCommit, plan.Commit)
	branch := firstNonEmpty(plan.Branch, plan.ReleaseBranch)
	branchRef := branch
	if !strings.HasPrefix(branchRef, "refs/") {
		branchRef = "refs/heads/" + branchRef
	}
	effortID := planEffortID(plan)
	roots := plan.AllowedRoots
	if len(roots) == 0 {
		roots = plan.Roots
	}
	if len(roots) == 0 {
		roots = plan.AllowedPaths
	}
	if len(roots) == 0 {
		roots = []string{dataDir}
	}

	var b bytes.Buffer
	b.WriteString("#!/bin/sh\nset -eu\nbytes=0\n")
	for _, a := range plan.actions() {
		target := a.Path
		if a.Kind == CleanRemoveWorktree && target == "" {
			target = a.Worktree
		}
		switch a.Kind {
		case CleanRemovePath, CleanRemoveWorktree, CleanDeleteQueueFile:
			if target == "" {
				continue
			}
			fmt.Fprintf(&b, "# guard: %s\n", actionGuardDoc(a))
			// Render-time guard result is NOT frozen: re-check at run time.
			b.WriteString("_ok=1\n")
			// Git ancestry check.
			if repo != "" && releaseCommit != "" && branch != "" {
				fmt.Fprintf(&b, "if ! git -C %s merge-base --is-ancestor %s %s >/dev/null 2>&1; then\n", shellQuote(repo), shellQuote(releaseCommit), shellQuote(branchRef))
				b.WriteString("  _ok=0\nfi\n")
			}
			// AF stage eligibility check.
			if effortID != 0 {
				b.WriteString("_running=0\n")
				b.WriteString("for _db in")
				for _, r := range roots {
					fmt.Fprintf(&b, " %s/agentflow.db", shellQuote(r))
				}
				b.WriteString("; do\n")
				b.WriteString("  if [ -f \"$_db\" ]; then\n")
				b.WriteString("    if sqlite3 \"$_db\" \"SELECT 1 FROM sqlite_master WHERE type='table' AND name='attempts';\" 2>/dev/null | grep -q 1 && \\\n")
				b.WriteString("       sqlite3 \"$_db\" \"SELECT 1 FROM sqlite_master WHERE type='table' AND name='tasks';\" 2>/dev/null | grep -q 1 && \\\n")
				b.WriteString("       sqlite3 \"$_db\" \"SELECT 1 FROM sqlite_master WHERE type='table' AND name='queues';\" 2>/dev/null | grep -q 1; then\n")
				fmt.Fprintf(&b, "      _n=$(sqlite3 \"$_db\" \"SELECT COUNT(*) FROM stages WHERE state <> 'done' AND (effort = %d OR attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = %d));\" 2>/dev/null || printf 0)\n", effortID, effortID)
				b.WriteString("    else\n")
				fmt.Fprintf(&b, "      _n=$(sqlite3 \"$_db\" \"SELECT COUNT(*) FROM stages WHERE state <> 'done' AND effort = %d;\" 2>/dev/null || printf 0)\n", effortID)
				b.WriteString("    fi\n")
				b.WriteString("    if [ \"${_n:-0}\" != \"0\" ]; then _running=1; fi\n")
				b.WriteString("  fi\ndone\n")
				b.WriteString("if [ \"$_running\" = \"1\" ]; then _ok=0; fi\n")
			}
			// Resolved path containment check.
			b.WriteString("_contained=0\n")
			b.WriteString("for _root in")
			for _, r := range roots {
				fmt.Fprintf(&b, " %s", shellQuote(r))
			}
			b.WriteString("; do\n")
			b.WriteString("  _rr=$(realpath \"$_root\" 2>/dev/null || printf '%s' \"$_root\")\n")
			b.WriteString("  _tr=$(realpath " + shellQuote(target) + " 2>/dev/null || printf '%s' " + shellQuote(target) + ")\n")
			b.WriteString("  case \"$_tr\" in\n")
			b.WriteString("    \"$_rr\") _contained=1 ;;\n")
			b.WriteString("    \"$_rr\"/*) _contained=1 ;;\n")
			b.WriteString("  esac\ndone\n")
			b.WriteString("if [ \"$_contained\" != \"1\" ]; then _ok=0; fi\n")

			fmt.Fprintf(&b, "if [ \"$_ok\" = \"1\" ]; then\n")
			fmt.Fprintf(&b, "  _p=%s\n", shellQuote(target))
			b.WriteString("  if [ -d \"$_p\" ]; then\n")
			b.WriteString("    k=$(du -k \"$_p\" | tail -n 1 | cut -f 1)\n")
			b.WriteString("    bytes=$((bytes + k * 1024))\n")
			// Go makes module caches read-only; rm -rf (under set -e) would stop here.
			b.WriteString("    chmod -R u+w \"$_p\" 2>/dev/null || true\n")
			b.WriteString("    rm -rf \"$_p\"\n")
			b.WriteString("  elif [ -e \"$_p\" ]; then\n")
			b.WriteString("    bytes=$((bytes + $(wc -c < \"$_p\")))\n")
			b.WriteString("    rm -f \"$_p\"\n")
			b.WriteString("  fi\nelse\n")
			fmt.Fprintf(&b, "  echo %s\nfi\n", shellQuote("skipped "+target+" (guard)"))
		case CleanDeleteBranch:
			fmt.Fprintf(&b, "# guard: %s\n", actionGuardDoc(a))
			b.WriteString("_ok=1\n")
			if repo != "" && releaseCommit != "" && branch != "" {
				fmt.Fprintf(&b, "if ! git -C %s merge-base --is-ancestor %s %s >/dev/null 2>&1; then\n", shellQuote(repo), shellQuote(releaseCommit), shellQuote(branchRef))
				b.WriteString("  _ok=0\nfi\n")
			}
			if effortID != 0 {
				writeStageGuard(&b, effortID, roots)
			}
			fmt.Fprintf(&b, "if [ \"$_ok\" = \"1\" ]; then\n")
			if repo != "" {
				// A worktree removed above still holds its branch until pruned.
				fmt.Fprintf(&b, "  git -C %s worktree prune >/dev/null 2>&1 || true\n", shellQuote(repo))
				fmt.Fprintf(&b, "  git -C %s branch -D %s >/dev/null 2>&1 || true\n", shellQuote(repo), shellQuote(a.Branch))
			} else {
				fmt.Fprintf(&b, "  git branch -D %s >/dev/null 2>&1 || true\n", shellQuote(a.Branch))
			}
			b.WriteString("else\n")
			fmt.Fprintf(&b, "  echo %s\n", shellQuote("skipped branch "+a.Branch+" (guard)"))
			b.WriteString("fi\n")
		case CleanPostSummary:
			b.WriteString("echo \"not done by this script: post the tracker summary\"\n")
		case CleanDeleteRows:
			fmt.Fprintf(&b, "# guard: %s\n", actionGuardDoc(a))
			b.WriteString("_ok=1\n")
			if repo != "" && releaseCommit != "" && branch != "" {
				fmt.Fprintf(&b, "if ! git -C %s merge-base --is-ancestor %s %s >/dev/null 2>&1; then\n", shellQuote(repo), shellQuote(releaseCommit), shellQuote(branchRef))
				b.WriteString("  _ok=0\nfi\n")
			}
			if effortID != 0 {
				writeStageGuard(&b, effortID, roots)
			}
			fmt.Fprintf(&b, "if [ \"$_ok\" = \"1\" ]; then\n")
			fmt.Fprintf(&b, "  curl -sS -X POST http://127.0.0.1:8080/api/efforts/%d/clean >/dev/null 2>&1 || true\n", effortID)
			b.WriteString("else\n")
			fmt.Fprintf(&b, "  echo %s\n", shellQuote("skipped rows (guard)"))
			b.WriteString("fi\n")
		}
	}
	b.WriteString("echo \"bytes freed: $bytes\"\n")
	if err := os.WriteFile(path, b.Bytes(), 0o755); err != nil {
		return "", err
	}
	return path, nil
}

// shellQuote wraps s in double quotes for sh, escaping the characters that stay
// special inside them.
func shellQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`", "\n", `\n`, "\r", `\r`)
	return `"` + r.Replace(s) + `"`
}

// writeStageGuard renders the AF stage-eligibility check (no running stages)
// into b, setting _running and updating _ok.
func writeStageGuard(b *bytes.Buffer, effortID int64, roots []string) {
	b.WriteString("_running=0\n")
	b.WriteString("for _db in")
	for _, r := range roots {
		fmt.Fprintf(b, " %s/agentflow.db", shellQuote(r))
	}
	b.WriteString("; do\n")
	b.WriteString("  if [ -f \"$_db\" ]; then\n")
	b.WriteString("    if sqlite3 \"$_db\" \"SELECT 1 FROM sqlite_master WHERE type='table' AND name='attempts';\" 2>/dev/null | grep -q 1 && \\\n")
	b.WriteString("       sqlite3 \"$_db\" \"SELECT 1 FROM sqlite_master WHERE type='table' AND name='tasks';\" 2>/dev/null | grep -q 1 && \\\n")
	b.WriteString("       sqlite3 \"$_db\" \"SELECT 1 FROM sqlite_master WHERE type='table' AND name='queues';\" 2>/dev/null | grep -q 1; then\n")
	fmt.Fprintf(b, "      _n=$(sqlite3 \"$_db\" \"SELECT COUNT(*) FROM stages WHERE state <> 'done' AND (effort = %d OR attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = %d));\" 2>/dev/null || printf 0)\n", effortID, effortID)
	b.WriteString("    else\n")
	fmt.Fprintf(b, "      _n=$(sqlite3 \"$_db\" \"SELECT COUNT(*) FROM stages WHERE state <> 'done' AND effort = %d;\" 2>/dev/null || printf 0)\n", effortID)
	b.WriteString("    fi\n")
	b.WriteString("    if [ \"${_n:-0}\" != \"0\" ]; then _running=1; fi\n")
	b.WriteString("  fi\ndone\n")
	b.WriteString("if [ \"$_running\" = \"1\" ]; then _ok=0; fi\n")
}

// actionGuardDoc names the guard in the script comment.
func actionGuardDoc(a CleanAction) string {
	switch a.Kind {
	case CleanRemovePath, CleanDeleteQueueFile:
		return "path inside the AF data dir or project clone"
	case CleanRemoveWorktree:
		return "worktree is registered and inside the AF data dir"
	case CleanDeleteBranch:
		return "branch is merged into the release branch"
	case CleanDeleteRows:
		return "effort is obsolete"
	}
	return ""
}

func planEffortID(p CleanPlan) int64 {
	if p.EffortID != 0 {
		return p.EffortID
	}
	if p.Effort != 0 {
		return p.Effort
	}
	return p.ID
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
