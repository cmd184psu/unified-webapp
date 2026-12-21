package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
	markers := e.releaseNotesMarkers(ctx, ef.ID)
	overrides := e.releaseNotesOverrides(ctx, ef.ID)

	// Read any existing file so a retry or an inherited title-derived path
	// preserves prior notes instead of being discarded.
	existing, readErr := os.ReadFile(path)
	fileExists := readErr == nil

	if fileExists {
		content := string(existing)
		// Only touch the file when there are markers or the accepted-overrides
		// section to add that are missing.
		needMarkers := false
		for _, m := range markers {
			if !strings.Contains(content, m) {
				needMarkers = true
				break
			}
		}
		haveOverrides := overrides == "" || strings.Contains(content, releaseOverridesHeading)
		if !needMarkers && haveOverrides {
			return nil
		}
		if needMarkers && len(markers) > 0 {
			if !strings.Contains(content, "## Work not delivered") {
				content = strings.TrimRight(content, "\n") + "\n\n## Work not delivered\n\n" + strings.Join(markers, "\n") + "\n"
			} else {
				var missing []string
				for _, m := range markers {
					if !strings.Contains(content, m) {
						missing = append(missing, m)
					}
				}
				if len(missing) > 0 {
					content = strings.TrimRight(content, "\n") + "\n" + strings.Join(missing, "\n") + "\n"
				}
			}
		}
		if !haveOverrides {
			content = strings.TrimRight(content, "\n") + "\n\n" + overrides
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
		_, err = g.CommitAll(ctx, p.RepoPath, wt.Path, "Add release notes for effort "+fmt.Sprint(ef.ID), gitsvc.Trailers{Task: "release", Attempt: 1})
		if err != nil && err != gitsvc.ErrNothingToCommit {
			return err
		}
		return nil
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf("# Release notes: %s\n\n## What changed\n\n%s\n\n## Upgrade notes\n\nNone.\n\n## Issue\n\n%d\n", ef.Title, ef.Title, ef.ID)
	// Surface work-not-delivered markers recorded by skipped overrides (D5).
	if len(markers) > 0 {
		content += "\n## Work not delivered\n\n" + strings.Join(markers, "\n") + "\n"
	}
	if overrides != "" {
		content += "\n" + overrides
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	_, err = g.CommitAll(ctx, p.RepoPath, wt.Path, "Add release notes for effort "+fmt.Sprint(ef.ID), gitsvc.Trailers{Task: "release", Attempt: 1})
	if err != nil && err != gitsvc.ErrNothingToCommit {
		return err
	}
	return nil
}

// releaseNotesMarkers collects work-not-delivered markers recorded for tasks in
// the effort that were overridden with skip (D5).
func eventDetailReason(detailJSON string) string {
	var detail map[string]any
	if json.Unmarshal([]byte(detailJSON), &detail) != nil {
		return ""
	}
	r, _ := detail["reason"].(string)
	return strings.TrimSpace(r)
}

const releaseOverridesHeading = "## Work not delivered (overridden)"

// releaseNotesOverrides builds the accepted-overrides section from the latest
// release.overrides_accepted event and each task's task.override event. It
// returns an empty string when the effort has no accepted-overrides event.
func (e *Engine) releaseNotesOverrides(ctx context.Context, effortID int64) string {
	s := e.deps.Store
	ev, err := s.LatestEffortEvent(ctx, effortID, eventReleaseOverridesAccepted)
	if err != nil || ev.ID == 0 {
		return ""
	}
	var accepted releaseOverridesDetail
	if err := json.Unmarshal([]byte(ev.DetailJSON), &accepted); err != nil {
		return ""
	}
	tasks, err := s.ListTasks(ctx, effortID)
	if err != nil {
		return ""
	}
	var lines []string
	for _, t := range tasks {
		found := false
		overrideReason := ""
		evs, err := s.ListEvents(ctx, "task", strconv.FormatInt(t.ID, 10), 1000000)
		if err == nil {
			for _, tev := range evs {
				if tev.Action == "task.override" {
					found = true
					overrideReason = eventDetailReason(tev.DetailJSON)
					break
				}
			}
		}
		if !found {
			continue
		}
		line := "- " + t.Key + ": " + t.Title
		if overrideReason != "" {
			line += " (override reason: " + overrideReason + ")"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(releaseOverridesHeading + "\n\n")
	if reason := strings.TrimSpace(accepted.Reason); reason != "" {
		b.WriteString("Acceptance reason: " + reason + "\n\n")
	}
	b.WriteString(strings.Join(lines, "\n") + "\n")
	return b.String()
}

func (e *Engine) releaseNotesMarkers(ctx context.Context, effortID int64) []string {
	s := e.deps.Store
	tasks, err := s.ListTasks(ctx, effortID)
	if err != nil {
		return nil
	}
	var markers []string
	seen := map[string]bool{}
	for _, t := range tasks {
		// Only tasks overridden with skip contribute a marker; an ordinary
		// worker progress note containing the phrase is not a skip. Release
		// notes list only task.work_skipped events.
		skipped := false
		var reason string
		evs, err := s.ListEvents(ctx, "task", strconv.FormatInt(t.ID, 10), 1000000)
		if err == nil {
			for _, ev := range evs {
				if ev.Action == "task.work_skipped" {
					skipped = true
					reason = eventDetailReason(ev.DetailJSON)
					break
				}
			}
		}
		if !skipped {
			continue
		}
		// Render markers directly from task.work_skipped event payloads; an
		// ordinary progress entry containing the phrase must not replace the
		// recorded reason (D5).
		markerText := "work not delivered (overridden)"
		if reason != "" {
			markerText = "work not delivered (overridden): " + reason
		}
		m := "- " + t.Key + ": " + markerText
		if !seen[m] {
			seen[m] = true
			markers = append(markers, m)
		}
	}
	return markers
}
