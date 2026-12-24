package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// The group in these tests: T1 sets up a.txt, b.txt and their test, T2 fills in a.txt and T3 b.txt. The test
// passes once both files say done.
const (
	groupBuildSh = "[ ! -e broken ]\n"
	groupTestSh  = "[ -e group_test.txt ] || exit 0\nfor f in a b; do grep -q done $f.txt || { echo \"FAIL: $f.txt is not done\"; exit 1; }; done\n"
)

func groupDefs() []model.TaskDef {
	return model.FormClusters([]model.TaskDef{
		{Key: "T1", Title: "Set up", Prompt: "Agreed names: a, b.", Acceptance: []string{"the test is there"}, FilesTouched: []string{"a.txt", "b.txt", "group_test.txt"}, Cluster: "ab", Part: model.PartSetup},
		{Key: "T2", Title: "Write a", Prompt: "Fill in a.", Acceptance: []string{"a is done"}, FilesTouched: []string{"a.txt"}, Cluster: "ab", Part: model.PartFile},
		{Key: "T3", Title: "Write b", Prompt: "Fill in b.", Acceptance: []string{"b is done"}, FilesTouched: []string{"b.txt"}, Cluster: "ab", Part: model.PartFile},
	})
}

// writers says what each task of a group writes: file name to content. A task that is not listed writes what
// its first part (T3 for T3-R1) does.
type writers map[string]map[string]string

func goodWriters() writers {
	return writers{
		"T1": {"a.txt": "empty\n", "b.txt": "empty\n", "group_test.txt": "both are done\n"},
		"T2": {"a.txt": "done\n"},
		"T3": {"b.txt": "done\n"},
	}
}

func (w writers) write(r runner.Request) error {
	key := filepath.Base(r.Workdir)
	files, ok := w[key]
	if !ok {
		key, _, _ = strings.Cut(key, "-")
		files = w[key]
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(r.Workdir, name), []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func newGroupRun(t *testing.T, defs []model.TaskDef) *chainRun {
	t.Helper()
	c := newChainRun(t, []string{"sh build.sh", "sh test.sh"}, defs)
	writeFile(t, filepath.Join(c.repo, "build.sh"), groupBuildSh)
	writeFile(t, filepath.Join(c.repo, "test.sh"), groupTestSh)
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-q", "-m", "checks")
	return c
}

// work has every writer do what w says, for up to n tries.
func (c *chainRun) work(n int, edit func(runner.Request) error) {
	for i := 0; i < n; i++ {
		c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: edit})
	}
}

func (c *chainRun) review(replies ...string) {
	for _, r := range replies {
		c.fake.Script("reviewer", runner.Step{Reply: r})
	}
}

// moreSlots lets the test's backend do n things at once.
func (c *chainRun) moreSlots(n int) {
	c.t.Helper()
	b, err := c.st.GetBackend(context.Background(), "gpu")
	if err != nil {
		c.t.Fatal(err)
	}
	b.Slots = n
	if err := c.eng.UpdateBackend(context.Background(), "t", b); err != nil {
		c.t.Fatal(err)
	}
}

func (c *chainRun) task(key string) model.Task {
	c.t.Helper()
	tasks, err := c.st.ListTasks(context.Background(), c.effort)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, t := range tasks {
		if t.Key == key {
			return t
		}
	}
	c.t.Fatalf("no task %s", key)
	return model.Task{}
}

// stagesOf are the roles of every stage a task went through.
func (c *chainRun) stagesOf(key string) []string {
	c.t.Helper()
	atts, err := c.st.ListAttempts(context.Background(), c.task(key).ID)
	if err != nil {
		c.t.Fatal(err)
	}
	var out []string
	for _, a := range atts {
		stages, err := c.st.ListAttemptStages(context.Background(), a.ID)
		if err != nil {
			c.t.Fatal(err)
		}
		for _, st := range stages {
			out = append(out, st.Role+" "+st.Outcome)
		}
	}
	return out
}

// meeting lets two writers go on only once both are at work.
type meeting struct {
	mu   sync.Mutex
	here map[string]bool
	both chan struct{}
}

func (m *meeting) arrive(key string) bool {
	m.mu.Lock()
	m.here[key] = true
	if len(m.here) == 2 {
		close(m.both)
	}
	m.mu.Unlock()
	select {
	case <-m.both:
		return true
	case <-time.After(20 * time.Second):
		return false
	}
}

// C3, C6, C8, C9: the files of a group are written at the same time, get the cheap checks only, are tested and
// reviewed once as a whole, and reach the effort's branch in one merge.
func TestAGroupIsWrittenTogetherAndReviewedOnce(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	m := &meeting{here: map[string]bool{}, both: make(chan struct{})}
	good := goodWriters()
	c.work(3, func(r runner.Request) error {
		if key := filepath.Base(r.Workdir); key != "T1" && !m.arrive(key) {
			t.Errorf("%s was written alone", key)
		}
		return good.write(r)
	})
	c.review(reviewPass)
	c.run()
	c.waitComplete()

	for key, want := range map[string][]string{
		"T1": {"worker pass", "verify pass", "merge pass"},
		"T2": {"worker pass", "verify pass", "merge pass"},
		"T3": {"worker pass", "verify pass", "merge pass"},
		"ab": {"verify pass", "reviewer pass", "merge pass"},
	} {
		if got := c.stagesOf(key); !slices.Equal(got, want) {
			t.Errorf("%s went through %v, want %v", key, got, want)
		}
	}
	ef, err := c.st.GetEffort(context.Background(), c.effort)
	if err != nil {
		t.Fatal(err)
	}
	if n := gitT(t, c.repo, "rev-list", "--count", "--merges", "--first-parent", ef.IntegrationBranch); n != "1" {
		t.Errorf("merges into the effort's branch = %s, want 1", n)
	}
	if got := gitT(t, c.repo, "show", ef.IntegrationBranch+":b.txt"); got != "done" {
		t.Errorf("b.txt = %q", got)
	}
	if left := gitT(t, c.repo, "branch", "--list", "af-task/*"); left != "" {
		t.Errorf("branches left behind: %s", left)
	}
}

// S9: a test that passes before anything is written shows nothing.
func TestASetupWhoseTestsPassGoesBack(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	eager := goodWriters()
	eager["T1"] = map[string]string{"a.txt": "done\n", "b.txt": "done\n", "group_test.txt": "both\n"}
	good := goodWriters()
	first := true
	c.fake.Script("worker", runner.Step{Reply: workerOK, Edit: eager.write})
	c.work(3, func(r runner.Request) error {
		prompt, err := os.ReadFile(r.PromptPath)
		if first && (err != nil || !strings.Contains(string(prompt), "They must fail until")) {
			t.Errorf("the second try is not told what was wrong (%v):\n%s", err, prompt)
		}
		first = false
		return good.write(r)
	})
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.stagesOf("T1"); len(got) < 2 || got[1] != "verify repair" {
		t.Errorf("setup went through %v, want its first check to fail", got)
	}
}

// C10: when the group's test fails, only the file at fault is written again.
func TestAFailedGroupTestGoesToTheFileAtFault(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	w := goodWriters()
	w["T3"] = map[string]string{"b.txt": "wrong\n"}
	w["T3-R1"] = map[string]string{"b.txt": "done\n"}
	c.work(4, w.write)
	c.review(reviewPass)
	c.run()
	c.waitComplete()

	repair := c.task("T3-R1")
	if !slices.Equal(repair.FilesTouched, []string{"b.txt"}) || repair.Cluster != "ab" {
		t.Errorf("repair = %+v", repair.TaskDef)
	}
	if !strings.Contains(repair.Prompt, "b.txt is not done") || !strings.Contains(repair.Prompt, "Fill in b.") {
		t.Errorf("the repair does not carry the failure and the whole task:\n%s", repair.Prompt)
	}
	if got := c.stagesOf("T2"); len(got) != 3 {
		t.Errorf("T2 was written again: %v", got)
	}
	if got := c.stagesOf("ab"); !slices.Equal(got, []string{"verify repair", "verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("the group went through %v", got)
	}
}

// C10: a finding of the group's review goes to the file it names.
func TestAReviewFindingGoesToTheFileItNames(t *testing.T) {
	c := newGroupRun(t, groupDefs())
	c.work(4, func(r runner.Request) error {
		if filepath.Base(r.Workdir) == "T2-R1" {
			return os.WriteFile(filepath.Join(r.Workdir, "a.txt"), []byte("done well\n"), 0o644)
		}
		return goodWriters().write(r)
	})
	c.review(`{"verdict":"repair","summary":"a is sloppy","issues":[{"description":"a.txt says done but not well","severity":"major","file":"a.txt","line":1}],"repair_prompt":"Say done well."}`, reviewPass)
	c.run()
	c.waitComplete()
	if got := c.task("T2-R1"); !strings.Contains(got.Prompt, "says done but not well") {
		t.Errorf("repair prompt:\n%s", got.Prompt)
	}
	ef, _ := c.st.GetEffort(context.Background(), c.effort)
	if got := gitT(t, c.repo, "show", ef.IntegrationBranch+":a.txt"); got != "done well" {
		t.Errorf("a.txt = %q", got)
	}
}

// C3: a group that uses another one's names starts when they are there, not when their code is.
func TestAGroupStartsOnTheNamesOfAnother(t *testing.T) {
	defs := groupDefs()[:3]
	for i := range defs {
		defs[i].DependsOn = nil
	}
	defs = append(defs,
		model.TaskDef{Key: "T4", Title: "Set up c", Prompt: "p", Acceptance: []string{"ok"}, FilesTouched: []string{"c.txt", "c_test.txt"}, DependsOn: []string{"T3"}, Cluster: "cc", Part: model.PartSetup},
		model.TaskDef{Key: "T5", Title: "Write c", Prompt: "p", Acceptance: []string{"ok"}, FilesTouched: []string{"c.txt"}, Cluster: "cc", Part: model.PartFile})
	c := newGroupRun(t, model.FormClusters(defs))
	c.moreSlots(4)
	m := &meeting{here: map[string]bool{}, both: make(chan struct{})}
	w := goodWriters()
	w["T4"] = map[string]string{"c.txt": "empty\n", "c_test.txt": "c\n"}
	w["T5"] = map[string]string{"c.txt": "done\n"}
	c.work(5, func(r runner.Request) error {
		key := filepath.Base(r.Workdir)
		if key == "T4" {
			if b, err := os.ReadFile(filepath.Join(r.Workdir, "b.txt")); err != nil || !strings.Contains("empty done", strings.TrimSpace(string(b))) {
				t.Errorf("T4 does not see the names of the other group: %q %v", b, err)
			}
		}
		if (key == "T3" || key == "T4") && !m.arrive(key) {
			t.Errorf("%s was written alone", key)
		}
		return w.write(r)
	})
	c.review(reviewPass, reviewPass)
	c.run()
	c.waitComplete()
	if got := c.stagesOf("cc"); !slices.Equal(got, []string{"verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("the second group went through %v", got)
	}
}

// The build page puts the files of a group under its name and shows its tests and its last step by what they are.
func TestAGroupOnTheBuildPage(t *testing.T) {
	want := map[string]string{"T1": "ab|ab_test.go", "T2": "ab|a.txt", "T3": "ab|b.txt", "ab": "ab|ab: tests and review"}
	for _, d := range groupDefs() {
		if d.Part == model.PartSetup {
			d.FilesTouched = []string{"a.go", "ab_test.go"}
		}
		f := fileOf(model.Task{TaskDef: d}, model.StatusBlocked)
		if got := f.Part + "|" + f.Name; got != want[d.Key] {
			t.Errorf("%s shows as %q, want %q", d.Key, got, want[d.Key])
		}
	}
}
