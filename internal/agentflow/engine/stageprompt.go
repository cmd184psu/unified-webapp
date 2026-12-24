package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// The files a stage's prompts are kept in.
const (
	promptFile     = "prompt.md"
	correctionFile = "corrective.md"
)

// stagePrompt is the prompt a stage runs on.
type stagePrompt struct {
	path string
	text string
	// corrects says it is the one correction a stage gets.
	corrects bool
}

// keptPrompt is the prompt a seat was working from before a restart. The seat never stopped, so it goes on
// with the same words, even when this version would choose others. It is false for a stage that starts now.
func keptPrompt(dir string) (stagePrompt, bool, error) {
	for _, name := range []string{correctionFile, promptFile} {
		p := stagePrompt{path: filepath.Join(dir, name), corrects: name == correctionFile}
		text, err := os.ReadFile(p.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		p.text = string(text)
		return p, err == nil, err
	}
	return stagePrompt{}, false, nil
}

// writePrompt keeps a stage's prompt beside its other records.
func writePrompt(dir, name, text string) (stagePrompt, error) {
	p := stagePrompt{path: filepath.Join(dir, name), text: text, corrects: name == correctionFile}
	return p, os.WriteFile(p.path, []byte(text), 0o600)
}

// promptFor is the prompt of a model's stage: the one its seat already has, or the one that was built for it.
func promptFor(dir, built string, seat bool) (stagePrompt, error) {
	if seat {
		if p, kept, err := keptPrompt(dir); kept || err != nil {
			return p, err
		}
	}
	return writePrompt(dir, promptFile, built)
}
