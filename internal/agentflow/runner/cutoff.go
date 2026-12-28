package runner

import (
	"os"
	"path/filepath"
	"strings"
)

// cutOffFile holds, in a stage's folder, what its worker had found out when it was cut off. A worker that never began
// leaves none.
const cutOffFile = "cut-off.txt"

// KeepCutOffNotes keeps the notes of a worker that was cut off, for the next one. Empty notes are not kept.
func KeepCutOffNotes(stageDir, notes string) error {
	if notes = strings.TrimSpace(notes); notes == "" {
		return nil
	}
	return os.WriteFile(filepath.Join(stageDir, cutOffFile), []byte(notes+"\n"), 0o600)
}

// CutOffNotes are the notes of the worker that was cut off in this stage, "" when it had not begun.
func CutOffNotes(stageDir string) string {
	text, err := os.ReadFile(filepath.Join(stageDir, cutOffFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(text))
}
