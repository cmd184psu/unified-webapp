package verify

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"

	agentflowlint "cmd184psu/unified-webapp/internal/agentflow/lint"
	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// folderAround reads the folder of a changed file as it was at base, and the tests there now. The tests that belong to
// the same work count as well, wherever they are.
func folderAround(ctx context.Context, root, gitDir, base, file string, work []string) agentflowlint.Folder {
	dir := path.Dir(file)
	before, err := git(ctx, gitDir, root, "grep", "-h", "-I", "-e", "", base, "--", ":(glob)"+path.Join(dir, "*"+path.Ext(file)))
	if err != nil {
		before = nil // a new folder
	}
	var tests []string
	entries, _ := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
	for _, entry := range entries {
		tests = append(tests, path.Join(dir, entry.Name()))
	}
	return agentflowlint.Folder{Before: before, Tests: textOfTests(root, append(tests, work...))}
}

func textOfTests(root string, files []string) []byte {
	var out bytes.Buffer
	for _, f := range files {
		if !model.IsTestFile(f) {
			continue
		}
		if text, ok, _ := readCapped(filepath.Join(root, filepath.FromSlash(f))); ok {
			out.Write(text)
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}
