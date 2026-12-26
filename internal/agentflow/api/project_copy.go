package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/config"
)

// A build that goes to another node takes its project along (M3, M15). That node makes a copy of the project in its
// folder for copies, and brings it up to date for each later build. A project that the owner set up there is left as
// it is; it only gets the commits it lacks.

// projectCopy is what a node says about a project when it sends a build.
type projectCopy struct {
	Project store.Project       `json:"project"`
	Sources map[string][]string `json:"sources"` // the models it chose for itself, by role
	Branch  string              `json:"branch"`  // the branch its builds start from
	Commit  string              `json:"commit"`  // the commit this build starts from
}

type projectCopyAnswer struct {
	Ready bool   `json:"ready"`
	Why   string `json:"why,omitempty"` // why it is not ready
}

// projectCopies are the copies being made. A failure is kept until the next try.
type projectCopies struct {
	mu      sync.Mutex
	running map[string]bool
	failed  map[string]string
	saving  sync.Mutex // held while a copy goes forward: git allows one at a time in a folder
}

// start says whether a copy may be started, and what became of the last try.
func (c *projectCopies) start(slug string) (bool, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		c.running, c.failed = map[string]bool{}, map[string]string{}
	}
	if c.running[slug] {
		return false, ""
	}
	c.running[slug] = true
	return true, c.failed[slug]
}

func (c *projectCopies) end(slug string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.running, slug)
	delete(c.failed, slug)
	if err != nil {
		c.failed[slug] = err.Error()
	}
}

// errNoAnswer marks a node that could not be asked at all.
var errNoAnswer = errors.New("does not answer")

// copyFault says what kind of failure kept a project from another node: one that does not answer is left alone for
// a while, and one that is still copying is asked again soon.
func copyFault(err error) runner.ErrClass {
	if errors.Is(err, errNoAnswer) {
		return runner.ErrUnreachable
	}
	return runner.ErrSeatBusy
}

// bringProject sees to it that another node has a project with the commit named, "" for the newest of its branch.
// An error says what it waits for: the copy is made in the background, so asking again later is the way to go on.
func (a *API) bringProject(ctx context.Context, peer, slug, commit string) error {
	p, err := a.deps.Store.GetProject(ctx, slug)
	if err != nil {
		return err
	}
	out := projectCopy{Project: p, Branch: p.BaseBranch, Commit: commit}
	snap, err := a.deps.Store.Snapshot(ctx)
	if err != nil {
		return err
	}
	out.Sources = snap.GivenSources(slug)
	if out.Branch == "" {
		if out.Branch, err = moveGit(ctx, p.RepoPath, nil, "symbolic-ref", "--short", "HEAD"); err != nil {
			return errors.New("open a branch in the project's folder first")
		}
	}
	if out.Commit == "" {
		if out.Commit, err = revision(ctx, p.RepoPath, "refs/heads/"+out.Branch); err != nil {
			return err
		}
	}
	var answer projectCopyAnswer
	if err := a.moveCall(ctx, peer, "project", out, &answer); err != nil {
		return fmt.Errorf("%s %w: %w", peer, errNoAnswer, err)
	}
	if !answer.Ready {
		return errors.New(answer.Why)
	}
	return nil
}

// receiveProject hears of a project another node wants to send a build of.
func (a *API) receiveProject(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.clusterPeer(w, r)
	if !ok {
		return
	}
	var in projectCopy
	if !decodeNode(w, r, &in) {
		return
	}
	if !objectID.MatchString(in.Commit) {
		badRequest(w, "commit", "must name a commit")
		return
	}
	answer := projectCopyAnswer{Ready: true}
	if err := a.takeProject(r.Context(), peer, in); err != nil {
		answer = projectCopyAnswer{Why: err.Error()}
	}
	writeJSON(w, http.StatusOK, answer)
}

// takeProject brings the settings of a copy up to date. When the commit is missing it starts to fetch it, and says
// so with an error.
func (a *API) takeProject(ctx context.Context, peer string, in projectCopy) error {
	repo, err := a.projectFolder(ctx, in.Project.Slug)
	if err != nil {
		return err
	}
	if hasCommit(ctx, repo, in.Commit) {
		return a.saveCopy(ctx, repo, in)
	}
	started, failed := a.copies.start(in.Project.Slug)
	if started {
		go a.makeCopy(context.WithoutCancel(ctx), peer, repo, in)
	}
	if failed != "" {
		return fmt.Errorf("%s could not copy the project and tries again: %s", a.nodeName(), failed)
	}
	return fmt.Errorf("the project is being copied to %s", a.nodeName())
}

// projectFolder is where a project is on this node, or where its copy will be.
func (a *API) projectFolder(ctx context.Context, slug string) (string, error) {
	p, err := a.deps.Store.GetProject(ctx, slug)
	if err == nil {
		return p.RepoPath, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return "", err
	}
	copies, err := config.ExpandPath(set.CopiesFolder)
	if err != nil {
		return "", err
	}
	folder := filepath.Join(copies, slug)
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if len(entries) > 0 && !isCopy(ctx, folder) {
		return "", fmt.Errorf("%s on %s is not a copy AF made; add it there as the project %s, or move it away", folder, a.nodeName(), slug)
	}
	return folder, nil
}

// isCopy says whether AF made a folder as a copy of another node's project.
func isCopy(ctx context.Context, folder string) bool {
	mark, err := moveGit(ctx, folder, nil, "config", "--local", "--get", copyMark)
	return err == nil && mark == "true"
}

func (a *API) makeCopy(ctx context.Context, peer, repo string, in projectCopy) {
	ctx, cancel := context.WithTimeout(ctx, copyTimeLimit)
	defer cancel()
	err := a.copyProject(ctx, peer, repo, in)
	if err != nil {
		log.Printf("agentflow: copying %s from %s: %v", in.Project.Slug, peer, err)
	}
	a.copies.end(in.Project.Slug, err)
}

func (a *API) copyProject(ctx context.Context, peer, repo string, in projectCopy) error {
	if _, err := os.Stat(filepath.Join(repo, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := newCopy(ctx, repo, in.Branch); err != nil {
			return err
		}
	}
	if err := a.fetchHistory(ctx, peer, in.Project.Slug, repo, in.Commit); err != nil {
		return err
	}
	return a.saveCopy(ctx, repo, in)
}

// newCopy makes an empty repository with the mark of a copy.
func newCopy(ctx context.Context, repo, branch string) error {
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return err
	}
	if err := runGit(ctx, repo, nil, io.Discard, "init", "-q", "-b", branch); err != nil {
		return err
	}
	return runGit(ctx, repo, nil, io.Discard, "config", "--local", copyMark, "true")
}

// saveCopy gives a copy the settings its project has at home, and its branch the newest commit. A project the owner
// set up on this node is left alone.
func (a *API) saveCopy(ctx context.Context, repo string, in projectCopy) error {
	if !isCopy(ctx, repo) {
		return nil
	}
	a.copies.saving.Lock()
	defer a.copies.saving.Unlock()
	if err := moveBranchOn(ctx, repo, in.Commit); err != nil {
		return err
	}
	p := in.Project
	p.RepoPath, p.BaseBranch, p.ReleaseBranch, p.PublishRemote = repo, in.Branch, "", "" // it is released at home
	p.Research.Barred = slices.DeleteFunc(p.Research.Barred, isMissing)
	p.Research.Read = slices.DeleteFunc(p.Research.Read, isMissing) // a build that needs them does not come here
	p.LocalFiles = nil                                              // they are not in git, so a copy does not have them
	_, err := a.deps.Store.GetProject(ctx, p.Slug)
	if errors.Is(err, store.ErrNotFound) {
		err = a.deps.Store.CreateProject(ctx, "system", p)
	} else if err == nil {
		err = a.deps.Store.UpdateProject(ctx, "system", p)
	}
	if err == nil {
		err = a.saveCopyRoles(ctx, p.Slug, in.Sources)
	}
	a.emit("project.update", map[string]any{"project": p.Slug})
	return err
}

func isMissing(path string) bool {
	_, err := os.Stat(path)
	return err != nil
}

// moveBranchOn takes the copy's branch forward to a commit. An older commit, or one from beside it, leaves the
// branch where it is: the build names the commit it starts from.
func moveBranchOn(ctx context.Context, repo, commit string) error {
	if hasCommit(ctx, repo, "HEAD") {
		if _, err := moveGit(ctx, repo, nil, "merge-base", "--is-ancestor", "HEAD", commit); err != nil {
			return nil
		}
	}
	return runGit(ctx, repo, nil, io.Discard, "merge", "-q", "--ff-only", commit)
}

// saveCopyRoles gives a copy the models its project chose for itself, as far as this node has them.
func (a *API) saveCopyRoles(ctx context.Context, slug string, wanted map[string][]string) error {
	snap, err := a.deps.Store.Snapshot(ctx)
	if err != nil {
		return err
	}
	now := snap.GivenSources(slug)
	for role := range now {
		if len(wanted[role]) == 0 {
			if err := a.deps.Store.SetProjectRoleSources(ctx, "system", slug, role, nil); err != nil {
				return err
			}
		}
	}
	for role, sources := range wanted {
		here := servedHere(snap, sources)
		if len(here) == 0 {
			return fmt.Errorf("%s has none of the models the project names for the role %s", a.nodeName(), role)
		}
		if slices.Equal(here, now[role]) {
			continue
		}
		if err := a.deps.Store.SetProjectRoleSources(ctx, "system", slug, role, here); err != nil {
			return err
		}
	}
	return nil
}

// servedHere keeps what a provider or seat of this node can do now.
func servedHere(snap store.Snapshot, sources []string) []string {
	var here []string
	for _, source := range sources {
		if len(snap.Serving(source)) > 0 {
			here = append(here, source)
		}
	}
	return here
}
