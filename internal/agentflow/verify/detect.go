package verify

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DetectedChecks says in words what Detect does, for the planner: a plan for a project that names no checks
// of its own has to make the files that call for them.
const DetectedChecks = "The project names no checks of its own, so AF runs the ones its files call for:\n" +
	"- a `go.mod` at the top: `go build ./...`, `go vet ./...` and `go test ./...`\n" +
	"- a `pyproject.toml` at the top: `python -m pytest -q`\n" +
	"- a `package.json` at the top with a test script: `npm test`; without one, any `*.test.js`: `node --test`\n" +
	"A new project needs a task that makes these files first."

// Detect returns the feedback commands implied by the worktree's project
// files, used when a project configures none: go.mod gives build, vet and
// test; pyproject.toml gives pytest; package.json gives npm test only when a
// test script exists, and node's own runner runs the JavaScript tests otherwise.
func Detect(worktree string) []Argv {
	var cmds []Argv
	has := func(name string) bool {
		fi, err := os.Stat(filepath.Join(worktree, name))
		return err == nil && fi.Mode().IsRegular()
	}
	if has("go.mod") {
		cmds = append(cmds, Argv{"go", "build", "-o", "/dev/null", "./..."}, Argv{"go", "vet", "./..."}, Argv{"go", "test", "./..."})
	}
	if has("pyproject.toml") {
		cmds = append(cmds, Argv{"python", "-m", "pytest", "-q"})
	}
	if has("package.json") && hasNpmTest(filepath.Join(worktree, "package.json")) {
		cmds = append(cmds, Argv{"npm", "test", "--silent"})
	} else if hasNodeTest(worktree) {
		cmds = append(cmds, Argv{"node", "--test"})
	}
	return cmds
}

// hasNodeTest says whether the project has JavaScript tests of its own, not those of installed packages.
func hasNodeTest(worktree string) bool {
	found := false
	_ = filepath.WalkDir(worktree, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || found:
			return filepath.SkipAll
		case d.IsDir() && p != worktree && (d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")):
			return filepath.SkipDir
		}
		found = isNodeTest(d.Name())
		return nil
	})
	return found
}

func isNodeTest(name string) bool {
	for _, end := range []string{".test.js", ".test.mjs", ".test.cjs"} {
		if strings.HasSuffix(name, end) {
			return true
		}
	}
	return false
}

func hasNpmTest(p string) bool {
	b, err := readRegular(p)
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	return json.Unmarshal(b, &pkg) == nil && pkg.Scripts["test"] != ""
}

// Commands resolves the feedback commands for a run: the project's stored
// commands when set, else Detect.
func Commands(stored []string, worktree string) ([]Argv, error) {
	if len(stored) == 0 {
		return Detect(worktree), nil
	}
	cmds := make([]Argv, 0, len(stored))
	for _, s := range stored {
		a, err := ParseArgv(s)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, a)
	}
	return cmds, nil
}
