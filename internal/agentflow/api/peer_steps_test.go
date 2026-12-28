package api

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// lendingNodes are two paired nodes. "box" works in home-2 and has two free seats there; "mac" has a project with work
// that no branch holds.
func lendingNodes(t *testing.T) (*clusterNode, *clusterNode, engine.AwayStep) {
	t.Helper()
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1", "home-2"), newClusterNode(t, "box", "1")
	box.set("copies_folder", filepath.Join(t.TempDir(), "copies"), "processors_most", "100", "min_free_space_gb", "1")
	pairNodes(t, mac, box)
	mac.until("home-1 home-2", mac, box)
	moveMust(t, mac.api.moveHome(t.Context(), "home-2", "box", cluster.Moving{}))
	box.until("home-2", box, mac)
	repo := smallRepo(t)
	moveMust(t, mac.st.CreateProject(t.Context(), "t", store.Project{Slug: "p1", RepoPath: repo, ModelScope: "any"}))
	gitIn(t, repo, "checkout", "-q", "--detach")
	commit := commitFile(t, repo, "begun.txt", "half\n")
	gitIn(t, repo, "checkout", "-q", "main")
	return mac, box, engine.AwayStep{ID: "7-0123456789abcdef", Project: "p1", Commit: commit, Seat: "home-2-a", Model: "m", Role: "worker",
		Prompt: "write it", Effort: 7, Task: "T1", Name: "done.txt"}
}

// borrow asks again while the project is still being copied, as AF does at its next try.
func (n *clusterNode) borrow(step engine.AwayStep, heard func()) (engine.AwayWork, error) {
	n.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		work, err := n.api.StepAway(n.t.Context(), step, heard)
		if err == nil || !strings.Contains(err.Error(), "being copied") || time.Now().After(end) {
			return work, err
		}
	}
}

func (n *clusterNode) folderOf(project string) string {
	n.t.Helper()
	p, err := n.st.GetProject(n.t.Context(), project)
	moveMust(n.t, err)
	return p.RepoPath
}

// keepsAny says whether a repository still holds on to one of the commits.
func keepsAny(t *testing.T, repo string, commits ...string) bool {
	t.Helper()
	kept := gitIn(t, repo, "for-each-ref", "--format=%(objectname)", "refs/agentflow")
	return slices.ContainsFunc(commits, func(c string) bool { return strings.Contains(kept, c) })
}

func writesDone(r runner.Request) error {
	return os.WriteFile(filepath.Join(r.Workdir, "done.txt"), []byte("done\n"), 0o644)
}

func TestASeatOfAnotherNodeWritesATask(t *testing.T) {
	mac, box, step1 := lendingNodes(t)
	mac.api.clusterStep(t.Context(), true)
	free := slices.Sorted(maps.Keys(mac.api.SeatsElsewhere(t.Context())))
	if strings.Join(free, " ") != "home-2-a home-2-b" {
		t.Fatalf("mac may borrow %q", free)
	}
	box.fake.Script("worker", runner.Step{Reply: "written", Edit: writesDone, Delay: 3 * time.Second})
	heard := 0
	work, err := mac.borrow(step1, func() { heard++ })
	if err != nil || work.Final != "written" || heard == 0 {
		t.Fatalf("%+v, %v, heard %d times", work, err, heard)
	}
	repo := mac.folderOf("p1")
	for file, want := range map[string]string{"begun.txt": "half", "done.txt": "done"} {
		if got := gitIn(t, repo, "show", work.Commit+":"+file); strings.TrimSpace(got) != want {
			t.Errorf("%s holds %q", file, got)
		}
	}
	there := box.folderOf("p1")
	for end := time.Now().Add(10 * time.Second); keepsAny(t, there, step1.Commit, work.Commit); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("box keeps %s", gitIn(t, there, "for-each-ref", "refs/agentflow"))
		}
	}
	if left := gitIn(t, repo, "for-each-ref", "--format=%(refname)", "refs/agentflow"); strings.TrimSpace(left) != asideRefs+work.Commit {
		t.Errorf("mac keeps %q beside the work", left)
	}
	moveMust(t, runGit(t.Context(), repo, nil, io.Discard, "update-ref", "-d", asideRefs+work.Commit))
}

// A seat that has work of its own, or that is used up, is a fault outside the task, and says which.
func TestASeatOfAnotherNodeMayRefuse(t *testing.T) {
	mac, box, step1 := lendingNodes(t)
	for want, answer := range map[runner.ErrClass]runner.Step{
		runner.ErrSeatBusy:    {ErrClass: runner.ErrSeatBusy},
		runner.ErrUsageTapped: {ErrClass: runner.ErrUsageTapped},
	} {
		box.fake.Script("worker", answer)
		_, err := mac.borrow(step1, nil)
		var fault *runner.Error
		if !errors.As(err, &fault) || fault.Class != want {
			t.Errorf("got %v, want %s", err, want)
		}
		mac.api.StopStep(t.Context(), step1.Seat, step1.ID)
	}
}

// A node that cannot be reached is not a busy seat: the seat rests for a while instead of being asked again at once,
// and what went wrong is kept.
func TestAStepForANodeThatCannotBeReached(t *testing.T) {
	mac, box, step := lendingNodes(t)
	mac.api.clusterStep(t.Context(), true)
	box.web.Close()
	_, err := mac.api.StepAway(t.Context(), step, func() {})
	var fault *runner.Error
	if !errors.As(err, &fault) || fault.Class != runner.ErrUnreachable {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(err.Error(), "does not answer: ") {
		t.Errorf("the cause is lost: %v", err)
	}
}

func writesHalf(r runner.Request) error {
	if err := os.WriteFile(filepath.Join(r.Workdir, "half.txt"), []byte("half\n"), 0o644); err != nil {
		return err
	}
	return runner.KeepCutOffNotes(r.StageDir, "half is written")
}

// What a seat of another node had written comes back although it was cut off, and the step still counts as failed.
func TestTheWorkOfACutOffSeatElsewhereComesBack(t *testing.T) {
	mac, box, step1 := lendingNodes(t)
	box.fake.Script("worker", runner.Step{ErrClass: runner.ErrUsageTapped, EditBeforeBlock: writesHalf})
	work, err := mac.borrow(step1, nil)
	var fault *runner.Error
	if !errors.As(err, &fault) || fault.Class != runner.ErrUsageTapped {
		t.Errorf("the step ended with %v", err)
	}
	if work.Notes != "half is written" || work.Commit == "" {
		t.Fatalf("mac got %+v", work)
	}
	if got := gitIn(t, mac.folderOf("p1"), "show", work.Commit+":half.txt"); strings.TrimSpace(got) != "half" {
		t.Errorf("the file holds %q", got)
	}
}
