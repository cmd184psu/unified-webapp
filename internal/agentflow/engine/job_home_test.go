package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The private home of a job is a cache: it goes when the job ends, and what the job left to read stays.
func TestAJobLeavesNoPrivateHomeBehind(t *testing.T) {
	c := newChainRun(t, []string{"sh check.sh"}, chainDefs()[:1])
	job, err := c.eng.StartJob(context.Background(), JobSpec{Kind: "verify", Project: c.slug, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, c, job.ID)
	c.eng.jobs.mu.Lock()
	ended := c.eng.jobs.live[job.ID]
	c.eng.jobs.mu.Unlock()
	if ended != nil {
		<-ended
	}
	home := filepath.Join(c.eng.jobDir(job.ID), "home")
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("the job's home is still there: %v", err)
	}
}

func TestDropPrivateHomesRemovesReadOnlyModuleCaches(t *testing.T) {
	dir := t.TempDir()
	module := filepath.Join(dir, "home", "go", "pkg", "mod")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "a.go"), []byte("package a\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(module, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.md"), []byte("asked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dropPrivateHomes(dir)
	if _, err := os.Stat(filepath.Join(dir, "home")); !os.IsNotExist(err) {
		t.Fatalf("home is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "prompt.md")); err != nil {
		t.Fatalf("the record is gone: %v", err)
	}
}
