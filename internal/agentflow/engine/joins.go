package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Many tasks work at the same time, and each brings in what the others have finished. A merge is finished only
// when the checks after it have passed: until then it can be taken back, so nobody may build on it.

// joins are the merges whose checks still run: for each branch, the commit it goes back to when they fail.
type joins struct {
	mu     sync.Mutex
	before map[string]string
}

func joinKey(repo, branch string) string { return repo + "\x00" + branch }

// startJoin says that a merge into the branch begins, and which commit it starts from.
func (e *Engine) startJoin(repo, branch, before string) {
	e.joins.mu.Lock()
	defer e.joins.mu.Unlock()
	if e.joins.before == nil {
		e.joins.before = map[string]string{}
	}
	e.joins.before[joinKey(repo, branch)] = before
}

// endJoin says that the merge is accepted, or taken back.
func (e *Engine) endJoin(repo, branch string) {
	e.joins.mu.Lock()
	defer e.joins.mu.Unlock()
	delete(e.joins.before, joinKey(repo, branch))
}

// acceptedCommit is the newest commit of the branch that others may build on. The lock keeps a merge from
// starting while git is asked.
func (e *Engine) acceptedCommit(ctx context.Context, repo, branch string) (string, error) {
	e.joins.mu.Lock()
	defer e.joins.mu.Unlock()
	if before, ok := e.joins.before[joinKey(repo, branch)]; ok {
		return before, nil
	}
	return e.deps.Git.HeadOfBranch(ctx, repo, branch)
}

// mergedCommit is the commit that an unfinished merge in a copy brings in. admin is the copy's git folder.
func mergedCommit(admin string) (string, error) {
	b, err := os.ReadFile(filepath.Join(admin, "MERGE_HEAD"))
	return strings.TrimSpace(string(b)), err
}
