package verify

import (
	"context"
	"fmt"
	"path/filepath"

	agentflowlint "cmd184psu/unified-webapp/internal/agentflow/lint"
)

// CheckFileLength is the check that no file of code is longer than the limit (S1).
const CheckFileLength = "file_length"

// fileLengths fails a file that passes the limit on lines, and one that was over it before and got longer. A long file
// that stays as long or gets shorter is let through, so that it can be mended and taken apart.
func fileLengths(ctx context.Context, gitDir, root, base string, files []string) Check {
	check := Check{Name: CheckFileLength, Pass: true}
	for _, f := range files {
		if !agentflowlint.HasLineLimit(f) {
			continue
		}
		data, ok, _ := readCapped(filepath.Join(root, filepath.FromSlash(f)))
		lines := agentflowlint.CountLines(data)
		if !ok || lines <= agentflowlint.MaxFileLines || agentflowlint.Generated(data) {
			continue
		}
		before := 0
		if old, err := git(ctx, gitDir, root, "show", base+":"+f); err == nil {
			before = agentflowlint.CountLines(old)
		}
		if lines <= before {
			continue
		}
		check.Pass = false
		check.Details = append(check.Details, fmt.Sprintf(
			"%s has %d lines, it had %d, and a file may have %d. Make it shorter. When that cannot be done, ask in `needs_files` for a new file and say which part of this one it takes over.",
			f, lines, before, agentflowlint.MaxFileLines))
	}
	return check
}
