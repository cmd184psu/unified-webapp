package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// writeReleaseNotes commits one short release-notes file under docs/releases/ to
// the effort's integration branch before the release review. It is idempotent:
// if the file already exists on the branch, a second call changes nothing.
func (e *Engine) writeReleaseNotes(ctx context.Context, args ...any) error {
	p, ef, err := e.resolveReleaseNotesArgs(ctx, args)
	if err != nil {
		return err
	}
	return e.writeReleaseNotesImpl(ctx, p, ef)
}

// Free-function form for callers that pass the engine explicitly.
func writeReleaseNotes(ctx context.Context, e *Engine, args ...any) error {
	if e == nil {
		return fmt.Errorf("writeReleaseNotes: nil engine")
	}
	return e.writeReleaseNotes(ctx, args...)
}

func (e *Engine) resolveReleaseNotesArgs(ctx context.Context, args []any) (store.Project, model.Effort, error) {
	var ef model.Effort
	var p store.Project
	haveEf, haveP := false, false
	for _, a := range args {
		switch v := a.(type) {
		case model.Effort:
			ef = v
			haveEf = true
		case *model.Effort:
			if v != nil {
				ef = *v
				haveEf = true
			}
		case store.Project:
			p = v
			haveP = true
		case *store.Project:
			if v != nil {
				p = *v
				haveP = true
			}
		case int64:
			got, err := e.deps.Store.GetEffort(ctx, v)
			if err != nil {
				return p, ef, err
			}
			ef = got
			haveEf = true
		case int:
			got, err := e.deps.Store.GetEffort(ctx, int64(v))
			if err != nil {
				return p, ef, err
			}
			ef = got
			haveEf = true
		}
	}
	if !haveEf {
		return p, ef, fmt.Errorf("writeReleaseNotes: effort required")
	}
	if !haveP {
		got, err := e.deps.Store.GetProject(ctx, ef.Project)
		if err != nil {
			return p, ef, err
		}
		p = got
	}
	return p, ef, nil
}

// releaseNotesFileName is a safe file name built from the effort title: letters
// and digits kept, every other run of characters (spaces, slashes, colons)
// becoming one hyphen, cut to a sane length. An empty result falls back to the
// effort id so a title can never name a path.
func releaseNotesFileName(ef model.Effort) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(ef.Title)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 60 {
		slug = strings.Trim(slug[:60], "-")
	}
	if slug == "" {
		slug = fmt.Sprintf("effort-%d", ef.ID)
	}
	return slug + ".md"
}

func (e *Engine) writeReleaseNotesImpl(ctx context.Context, p store.Project, ef model.Effort) error {
	g := e.deps.Git
	if g == nil {
		return fmt.Errorf("writeReleaseNotes: no git service")
	}
	if ef.IntegrationBranch == "" {
		return fmt.Errorf("writeReleaseNotes: no integration branch")
	}
	wt, err := g.AddIntegrationWorktree(ctx, p.RepoPath, p.Slug, effortName(ef.ID), ef.IntegrationBranch)
	if err != nil {
		return err
	}
	dir := filepath.Join(wt.Path, "docs", "releases")
	name := releaseNotesFileName(ef)
	path := filepath.Join(dir, name)
	// Leave an existing file as it is so a retry adds nothing.
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf("# Release notes: %s\n\n## What changed\n\n%s\n\n## Upgrade notes\n\nNone.\n\n## Issue\n\n%d\n", ef.Title, ef.Title, ef.ID)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	_, err = g.CommitAll(ctx, p.RepoPath, wt.Path, "Add release notes for effort "+fmt.Sprint(ef.ID), gitsvc.Trailers{Task: "release", Attempt: 1})
	if err != nil && err != gitsvc.ErrNothingToCommit {
		return err
	}
	return nil
}
