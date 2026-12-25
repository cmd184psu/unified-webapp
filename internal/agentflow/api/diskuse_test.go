package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// No page waits until AF has added up what its folders take: it shows the last figure, and AF measures beside it.
func TestAPageDoesNotWaitForDiskUse(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.addProject("p1")
	ef, err := e.st.CreateEffort(t.Context(), "t", "p1", "a build", false)
	if err != nil {
		t.Fatal(err)
	}
	st, err := e.st.CreateStage(t.Context(), store.StageSpec{Effort: ef.ID, Role: "planner", Backend: "x"})
	if err != nil {
		t.Fatal(err)
	}
	dir := e.eng.StageDir(st.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.md"), make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if one, all := e.api.diskUse(t.Context(), ef.ID); one != 0 || all != 0 {
		t.Errorf("the first page waited for %d and %d", one, all)
	}
	deadline := time.Now().Add(10 * time.Second)
	for one, all := int64(0), int64(0); one < 1000 || all < one; one, all = e.api.diskUse(t.Context(), ef.ID) {
		if time.Now().After(deadline) {
			t.Fatalf("measured %d and %d", one, all)
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.api.disk.mu.Lock()
	defer e.api.disk.mu.Unlock()
	if left := time.Until(e.api.disk.again); left < 50*time.Second {
		t.Errorf("measured again in %s already", left)
	}
}
