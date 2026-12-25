package engine

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

const (
	// goLibrariesDir holds the Go libraries AF has fetched, under the data directory.
	goLibrariesDir = "go-libraries"
	// goModulesDir is the folder in it that Go keeps them in.
	goModulesDir = "mod"
	// checkGoLibraries is the check that fails when a library the task names cannot be had.
	checkGoLibraries = "go_libraries"
)

// noConnectionTexts are what Go prints when it could not reach the proxy at all.
var noConnectionTexts = []string{"dial tcp", "no such host", "connection refused", "connection reset", "i/o timeout", "TLS handshake timeout", "network is unreachable"}

// checkSpec is the sandbox for checks on the tree wt, with the Go libraries it names in reach. The text is
// not empty when one of them cannot be had, which is a fault of the tree.
func (e *Engine) checkSpec(ctx context.Context, p store.Project, wt, admin, home string, toolchains []string) (sandbox.Spec, string, error) {
	spec, err := e.feedbackSpec(ctx, p, wt, admin, home, toolchains)
	if err != nil || p.Sandbox == "docker" || !e.fetchesGoLibraries(spec) {
		return spec, "", err
	}
	have, err := goDownload(ctx, spec)
	if err != nil || !have.Failed() {
		return spec, "", err
	}
	return e.fetchGoLibraries(ctx, spec)
}

// fetchesGoLibraries says the tree is a Go module without a vendor folder, and checks take their libraries
// from AF's choice of folder.
func (e *Engine) fetchesGoLibraries(spec sandbox.Spec) bool {
	return e.deps.GoProxy != "" && spec.Env["GOMODCACHE"] == sandbox.GoModules &&
		isFile(filepath.Join(spec.Worktree, "go.mod")) && !isFile(filepath.Join(spec.Worktree, "vendor", "modules.txt"))
}

// fetchGoLibraries fetches what the tree's go.mod names into AF's own folder and returns the sandbox that
// reads it. Only the fetch has the network. It runs no code of the libraries, goes to the configured proxies
// alone, and Go compares every library with go.sum or the public checksum database.
func (e *Engine) fetchGoLibraries(ctx context.Context, spec sandbox.Spec) (sandbox.Spec, string, error) {
	folder := filepath.Join(e.deps.DataDir, goLibrariesDir)
	if err := os.MkdirAll(filepath.Join(folder, goModulesDir), 0o700); err != nil {
		return spec, "", err
	}
	fetch := spec
	fetch.StageHome, fetch.Net, fetch.LoopbackNet = folder, true, false
	fetch.ExtraROBinds = slices.DeleteFunc(slices.Clone(spec.ExtraROBinds), isGoModules)
	fetch.Env = maps.Clone(spec.Env)
	fetch.Env["GOMODCACHE"] = sandbox.SandboxHome + "/" + goModulesDir
	fetch.Env["GOPROXY"] = e.deps.GoProxy
	got, err := goDownload(ctx, fetch)
	if err != nil {
		return spec, "", err
	}
	if got.Failed() {
		if got.TimedOut || containsAny(got.Output, noConnectionTexts) {
			return spec, "", fmt.Errorf("fetch the Go libraries: %s", clip(got.Output, maxEntryDetail))
		}
		return spec, "Go could not fetch the libraries go.mod names: " + strings.TrimSpace(got.Output), nil
	}
	spec.ExtraROBinds = append(slices.DeleteFunc(slices.Clone(spec.ExtraROBinds), isGoModules),
		sandbox.Bind{Src: filepath.Join(folder, goModulesDir), Dst: sandbox.GoModules})
	return spec, "", nil
}

// goDownload makes Go look up every library the tree names; it fails when one is missing and cannot be fetched.
func goDownload(ctx context.Context, spec sandbox.Spec) (verify.CommandResult, error) {
	res, err := verify.RunFeedback(ctx, verify.FeedbackConfig{Spec: spec}, []verify.Argv{{"go", "mod", "download"}})
	if err != nil {
		return verify.CommandResult{}, err
	}
	return res[0], nil
}

func isGoModules(b sandbox.Bind) bool { return b.Dst == sandbox.GoModules }

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

func containsAny(text string, parts []string) bool {
	for _, p := range parts {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}
