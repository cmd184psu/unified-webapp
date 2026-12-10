package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestCountAddedLines(t *testing.T) {
	tests := []struct {
		name string
		diff string
		want int
	}{
		{name: "additions only", diff: "--- a/foo.go\n+++ b/foo.go\n@@ -0,0 +1,2 @@\n+one\n+two\n", want: 2},
		{name: "headers and removals ignored", diff: "+++ b/foo.go\n--- a/foo.go\n-old\n+new\n", want: 1},
		{name: "empty", diff: "", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := countAddedLines(tt.diff); got != tt.want {
				t.Errorf("countAddedLines() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestMergePayloadLinesAdded(t *testing.T) {
	tests := []struct {
		name string
		st   model.Stage
		want int
		ok   bool
	}{
		{
			name: "parsed payload carries a count",
			st:   model.Stage{Parsed: json.RawMessage(`{"kind":"merged","lines_added":42}`)},
			want: 42,
			ok:   true,
		},
		{
			name: "raw output fills an empty parsed payload",
			st:   model.Stage{RawOutput: `{"lines_added":7}`},
			want: 7,
			ok:   true,
		},
		{
			name: "payload without a count",
			st:   model.Stage{Parsed: json.RawMessage(`{"kind":"merged","commit":"abc"}`)},
		},
		{
			name: "no payload at all",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := mergePayloadLinesAdded(tt.st)
			if got != tt.want || ok != tt.ok {
				t.Errorf("mergePayloadLinesAdded() = %d, %v, want %d, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestAttemptLinesAddedPrefersMergePayload(t *testing.T) {
	e := &Engine{deps: Deps{DataDir: t.TempDir()}}
	merge := model.Stage{ID: 3, Role: "merge", Parsed: json.RawMessage(`{"lines_added":12}`)}
	if got := e.attemptLinesAdded(context.Background(), store.Project{}, 1, model.Attempt{}, &merge); got != 12 {
		t.Errorf("attemptLinesAdded() = %d, want the payload count 12", got)
	}
}

func TestAttemptMergeBase(t *testing.T) {
	dir := t.TempDir()
	e := &Engine{deps: Deps{DataDir: dir}}
	if err := os.MkdirAll(e.StageDir(9), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(preMerge{Project: "p", Effort: 1, Commit: "aaa111"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.preMergeFile(9), b, 0o600); err != nil {
		t.Fatal(err)
	}
	merge := model.Stage{ID: 9, Role: "merge"}
	if got := e.attemptMergeBase(1, &merge); got != "aaa111" {
		t.Errorf("attemptMergeBase() = %q, want the pre-merge commit aaa111", got)
	}

	// Without a pre-merge record the task's base commit is the fallback.
	if err := os.MkdirAll(filepath.Dir(e.baseCommitFile(2)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.baseCommitFile(2), []byte("bbb222\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := e.attemptMergeBase(2, nil); got != "bbb222" {
		t.Errorf("attemptMergeBase() = %q, want the task base commit bbb222", got)
	}

	// Nothing recorded: no base.
	if got := e.attemptMergeBase(3, nil); got != "" {
		t.Errorf("attemptMergeBase() = %q, want empty", got)
	}
}

func TestAttemptLinesAddedWithoutGitIsZero(t *testing.T) {
	e := &Engine{deps: Deps{DataDir: t.TempDir()}}
	if err := os.MkdirAll(filepath.Dir(e.baseCommitFile(1)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.baseCommitFile(1), []byte("bbb222"), 0o600); err != nil {
		t.Fatal(err)
	}
	att := model.Attempt{Worktree: filepath.Join(t.TempDir(), "wt")}
	if got := e.attemptLinesAdded(context.Background(), store.Project{}, 1, att, nil); got != 0 {
		t.Errorf("attemptLinesAdded() = %d, want 0 without a git service", got)
	}
}
