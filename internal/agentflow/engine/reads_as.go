package engine

import (
	"bytes"
	"encoding/json"
	"go/format"
	"os"
	"path"
	"path/filepath"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Before a file goes onto the branch, code looks at the file itself and at nothing else (C8): the other files may not
// be there yet.

const checkReads = "file_reads"

// readsAsItsLanguage checks that each file can be read as its language. A Go file is formatted on the way.
func readsAsItsLanguage(dir string, files []string) verify.Check {
	check := verify.Check{Name: checkReads}
	for _, f := range files {
		place := filepath.Join(dir, filepath.FromSlash(f))
		text, err := os.ReadFile(place)
		if err != nil {
			continue // a file that the task removes
		}
		if err := readFile(place, text); err != nil {
			check.Details = append(check.Details, f+": "+err.Error())
		}
	}
	check.Pass = len(check.Details) == 0
	return check
}

func readFile(place string, text []byte) error {
	switch path.Ext(place) {
	case ".go":
		neat, err := format.Source(text)
		if err != nil || bytes.Equal(neat, text) {
			return err
		}
		return os.WriteFile(place, neat, 0o644)
	case ".json":
		var any json.RawMessage
		return json.Unmarshal(text, &any)
	}
	return nil
}
