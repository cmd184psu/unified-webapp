// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// WriteCleanScript renders a CleanPlan to cleanup-effort-N.sh under dataDir and
// returns its path. The script is plain sh with set -eu and no secrets. Every
// path is absolute, quoted and listed one by one, never globbed. Each
// destructive line sits behind its action's guard and re-checks that the path
// still exists when the script runs. A guard is a Go predicate, which a
// standalone script cannot re-run, so it is evaluated while rendering and the
// script keeps the result (cleanEffort refuses unmerged and running efforts
// before it renders anything). The script prints the bytes it freed and does
// not delete itself: the owner removes it with `bash script && rm script`.
func WriteCleanScript(dataDir string, plan CleanPlan) (string, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dataDir, "cleanup-effort-"+strconv.FormatInt(plan.EffortID, 10)+".sh")
	ctx := context.Background()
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
			fmt.Fprintf(&b, "if %t; then\n", guardOK(ctx, a))
			fmt.Fprintf(&b, "  _p=%s\n", shellQuote(target))
			b.WriteString("  if [ -d \"$_p\" ]; then\n")
			b.WriteString("    k=$(du -k \"$_p\" | tail -n 1 | cut -f 1)\n")
			b.WriteString("    bytes=$((bytes + k * 1024))\n")
			b.WriteString("    rm -rf \"$_p\"\n")
			b.WriteString("  elif [ -e \"$_p\" ]; then\n")
			b.WriteString("    bytes=$((bytes + $(wc -c < \"$_p\")))\n")
			b.WriteString("    rm -f \"$_p\"\n")
			b.WriteString("  fi\nelse\n")
			fmt.Fprintf(&b, "  echo %s\nfi\n", shellQuote("skipped "+target+" (guard)"))
		case CleanDeleteBranch:
			// The script has no repository path, so it names the command
			// instead of claiming to have run it.
			fmt.Fprintf(&b, "echo %s\n", shellQuote("not done by this script: git branch -D "+a.Branch))
		case CleanPostSummary:
			b.WriteString("echo \"not done by this script: post the tracker summary\"\n")
		case CleanDeleteRows:
			b.WriteString("echo \"not done by this script: delete the effort rows\"\n")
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

// actionGuardDoc names the guard in the script comment.
func actionGuardDoc(a CleanAction) string {
	switch a.Kind {
	case CleanRemovePath, CleanDeleteQueueFile:
		return "path inside the AF data dir or project clone"
	case CleanRemoveWorktree:
		return "worktree is registered and inside the AF data dir"
	}
	return ""
}
