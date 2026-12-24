package api

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// An acceptance criterion that names a Go test file or a `go test` package the project's
// feedback commands never run cannot be confirmed by the verifier. Effort 147 was planned,
// compiled and worked through five attempts on AC6 ("go test ./internal/agentflow/engine
// -run Release passes") before anyone noticed the verifier never ran that package. This
// check refuses such an FRD at import, when it costs nothing to fix.

var (
	scopeTestFileRe = regexp.MustCompile(`[A-Za-z0-9_./-]+_test\.go`)
	scopeGoTestRe   = regexp.MustCompile(`go test\s+((?:-\S+\s+)*)((?:\./\S+\s*)+)`)
)

// frdScopeProblems returns one message per acceptance criterion whose Go tests the project's
// feedback commands do not run. It stays quiet when it cannot tell: no feedback commands, no
// `go test` among them, or a test file it cannot find in the repo.
func frdScopeProblems(acs []model.FRDAC, feedback []string, repo string) []string {
	patterns, ok := feedbackGoPatterns(feedback)
	if !ok {
		return nil
	}
	var out []string
	for _, ac := range acs {
		seen := map[string]bool{}
		check := func(dir, what string) {
			if dir == "" || seen[dir] || scopeCovered(patterns, dir) {
				return
			}
			seen[dir] = true
			out = append(out, fmt.Sprintf("%s: %s is in package %s, which the project's feedback commands do not test (they cover %s); add the package to feedback_cmds or reword the criterion",
				ac.ID, what, dir, strings.Join(patterns, " ")))
		}
		for _, m := range scopeGoTestRe.FindAllStringSubmatch(ac.Criterion, -1) {
			for _, pkg := range strings.Fields(m[2]) {
				check(normalizePkg(pkg), "`go test "+pkg+"`")
			}
		}
		for _, f := range scopeTestFileRe.FindAllString(ac.Criterion, -1) {
			if rel, found := findRepoFile(repo, f); found {
				check(filepath.ToSlash(filepath.Dir(rel)), f)
			}
		}
	}
	return out
}

// feedbackGoPatterns collects the ./pkg arguments of every `go test` command. ok is false
// when there is nothing to compare against.
func feedbackGoPatterns(feedback []string) ([]string, bool) {
	var patterns []string
	for _, cmd := range feedback {
		fields := strings.Fields(cmd)
		isTest := false
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "go" && fields[i+1] == "test" {
				isTest = true
			}
		}
		if !isTest {
			continue
		}
		for _, f := range fields {
			if strings.HasPrefix(f, "./") {
				patterns = append(patterns, normalizePkg(f))
			}
		}
	}
	return patterns, len(patterns) > 0
}

func normalizePkg(p string) string {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "./")
	return strings.TrimSuffix(p, "/")
}

// scopeCovered reports whether a go test pattern list includes the package directory dir.
func scopeCovered(patterns []string, dir string) bool {
	for _, p := range patterns {
		switch {
		case p == "..." || p == "":
			return true
		case strings.HasSuffix(p, "/..."):
			base := strings.TrimSuffix(p, "/...")
			if dir == base || strings.HasPrefix(dir, base+"/") {
				return true
			}
		case p == dir:
			return true
		}
	}
	return false
}

// findRepoFile resolves a path named in a criterion to a repo-relative path: as given, or by
// its unique tail ("engine/release_test.go" for internal/agentflow/engine/release_test.go).
func findRepoFile(repo, name string) (string, bool) {
	if repo == "" {
		return "", false
	}
	name = filepath.ToSlash(strings.TrimPrefix(name, "./"))
	if st, err := os.Stat(filepath.Join(repo, filepath.FromSlash(name))); err == nil && !st.IsDir() {
		return name, true
	}
	var hit string
	n := 0
	_ = filepath.WalkDir(repo, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "data", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(repo, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == name || strings.HasSuffix(rel, "/"+name) {
			hit = rel
			n++
		}
		return nil
	})
	return hit, n == 1
}
