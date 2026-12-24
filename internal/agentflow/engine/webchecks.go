package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// Projects with pages often have npm scripts beside their other checks. Only a script that the project's own
// package.json names is ever run: a folder called web says nothing about npm.

// webScripts are the npm scripts that check pages, in the order they run.
var webScripts = []string{"typecheck", "test:web"}

// packageScripts are the npm scripts of the project in dir. A project without a package.json has none.
func packageScripts(dir string) map[string]string {
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil || json.Unmarshal(b, &pkg) != nil {
		return nil
	}
	return pkg.Scripts
}

// webChecks are the commands that check the pages of the project in dir.
func webChecks(dir string) []verify.Argv {
	scripts := packageScripts(dir)
	var out []verify.Argv
	for _, name := range webScripts {
		if scripts[name] != "" {
			out = append(out, verify.Argv{"npm", "run", name})
		}
	}
	return out
}

// touchesWeb reports whether any path in touched begins with web/.
func touchesWeb(touched []string) bool {
	return slices.ContainsFunc(touched, isWebPath)
}

func isWebPath(p string) bool { return strings.HasPrefix(p, "web/") }

// pagesChanged says whether a merge changed something the page build reads. The build's own results do not count.
func pagesChanged(changed, artifacts []string) bool {
	for _, f := range changed {
		if f == "scripts/descriptors.mjs" || isWebPath(f) && !slices.Contains(artifacts, f) {
			return true
		}
	}
	return false
}

// buildFailed is the output of a page build that did not work.
type buildFailed struct{ output string }

func (b *buildFailed) Error() string { return b.output }

// rebuildPages makes the generated page files again after a merge that changed their sources, and commits
// them (T30). It returns the newest commit. A project without a build script has nothing to make.
func (e *Engine) rebuildPages(ctx context.Context, repo, wt, before, merged string, by gitsvc.Trailers) (string, error) {
	g := e.deps.Git
	changed, err := g.ChangedFiles(ctx, repo, before, merged)
	if err != nil {
		return "", err
	}
	artifacts, err := g.ArtifactPaths(ctx, repo)
	if err != nil {
		return "", err
	}
	if !pagesChanged(changed, artifacts) || packageScripts(wt)["build"] == "" {
		return merged, nil
	}
	cmd := exec.CommandContext(ctx, "npm", "run", "build")
	cmd.Dir, cmd.Env = wt, os.Environ()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		if strings.TrimSpace(out.String()) == "" {
			return "", &buildFailed{err.Error()}
		}
		return "", &buildFailed{out.String()}
	}
	commit, err := g.CommitAll(ctx, repo, wt, "regenerate web artifacts", by)
	if errors.Is(err, gitsvc.ErrNothingToCommit) {
		return merged, nil
	}
	return commit, err
}
