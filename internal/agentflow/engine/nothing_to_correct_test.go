package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

const aIsSloppy = `{"verdict":"repair","summary":"a is sloppy","issues":[{"description":"a.txt could be better","severity":"major","file":"a.txt","line":1}],"repair_prompt":"Make it better."}`

// A correction that rightly changes nothing gets one try, and then the group is looked at again. On 28 December such a
// correction was failed until its writer made something up.
func correctsNothing(t *testing.T, c *chainRun, w writers, key string, want []string) {
	t.Helper()
	c.work(5, w.write) // the correction writes what is there already
	c.review(aIsSloppy, reviewPass)
	c.run()
	c.waitComplete()
	if got := c.stagesOf(key); !slices.Equal(got, want) {
		t.Errorf("the correction went through %v, want %v", got, want)
	}
	if got := c.stagesOf("ab"); !slices.Equal(got, []string{"verify pass", "reviewer repair", "verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("the group went through %v", got)
	}
}

func TestACorrectionInAGroupMayChangeNothing(t *testing.T) {
	correctsNothing(t, newGroupRun(t, groupDefs()), goodWriters(), "T2-R1", []string{"worker pass", "verify pass"})
}

func TestACorrectionOnTheBranchMayChangeNothing(t *testing.T) {
	w := writers{"T1": {"a.txt": "done\n", "group_test.txt": "both\n"}, "T2": {"b.txt": "done\n"}}
	correctsNothing(t, newGroupRun(t, pairDefs()), w, "T1-R1", []string{"worker pass", "verify pass", "merge pass"})
}

// byHandFirst is a set of writers beside whom somebody puts files on the branch by hand, while one of them works.
type byHandFirst struct {
	writers
	c     *chainRun
	while string
	files map[string]string
}

func (b byHandFirst) write(r runner.Request) error {
	if filepath.Base(r.Workdir) == b.while {
		if err := b.c.putByHand(b.files); err != nil {
			return err
		}
	}
	return b.writers.write(r)
}

// putByHand commits files to the effort's branch, as a person who merges by hand does.
func (c *chainRun) putByHand(files map[string]string) error {
	dir, err := c.eng.deps.Git.IntegrationPath(c.slug, effortName(c.effort))
	if err != nil {
		return err
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return err
		}
	}
	gitT(c.t, dir, "add", "-A")
	gitT(c.t, dir, "commit", "-q", "-m", "by hand")
	return nil
}

// A group whose work is on the build branch already is checked and reviewed there, and nobody writes anything for it.
func TestAGroupThatIsOnTheBuildBranchAlready(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	byHand := map[string]string{"a.txt": "done\n", "b.txt": "done\n", "group_test.txt": "both are done\n"}
	c.work(3, byHandFirst{goodWriters(), c, "T3", byHand}.write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.stagesOf("ab"); !slices.Equal(got, []string{"verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("the group went through %v", got)
	}
	tasks, err := c.st.ListTasks(context.Background(), c.effort)
	if err != nil || len(tasks) != 4 {
		t.Errorf("%d tasks (%v), want the four of the plan and no correction", len(tasks), err)
	}
	if calls := c.fake.CallsFor("reviewer"); len(calls) != 1 || !strings.Contains(calls[0].Prompt, "It added these files") {
		t.Error("the reviewer was not shown what the build changed in the group's files")
	}
}

// A writer leaves alone what it did not change: its copy can be older than the branch.
func TestAWriterDoesNotTakeAFileOffTheBranch(t *testing.T) {
	c := newGroupRun(t, pairDefs())
	w := writers{"T1": {"a.txt": "done\n"}, "T2": {"b.txt": "done\n"}}
	c.work(2, byHandFirst{w, c, "T1", map[string]string{"group_test.txt": "both\n"}}.write)
	c.review(reviewPass)
	c.run()
	ef := c.waitComplete()
	if text := gitT(t, c.repo, "show", ef.IntegrationBranch+":group_test.txt"); text != "both" {
		t.Errorf("group_test.txt = %q", text)
	}
}

func TestOnlyTheEmptyChangeIsForgiven(t *testing.T) {
	idle := verify.VerifyReport{Checks: []verify.Check{{Name: verify.CheckNoChanges, Details: []string{"the worker stage changed no files"}}}}
	if !allowNoChange(&idle, nothingToCorrect) || !idle.Pass {
		t.Errorf("a correction without a change: %+v", idle)
	}
	wrong := verify.VerifyReport{Checks: []verify.Check{{Name: verify.CheckNoChanges, Pass: true}, {Name: verify.CheckScope}}}
	if allowNoChange(&wrong, nothingToCorrect) || wrong.Pass {
		t.Error("a correction that wrote another file passed")
	}
	if mends(model.Task{TaskDef: model.TaskDef{Part: model.PartWrite}}) {
		t.Error("a first writer that writes nothing has not done its task")
	}
}
