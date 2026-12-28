package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func (c *chainRun) commitFile(name, text string) {
	c.t.Helper()
	writeFile(c.t, filepath.Join(c.repo, name), text)
	gitT(c.t, c.repo, "add", "-A")
	gitT(c.t, c.repo, "commit", "-q", "-m", name)
}

func lookOften(t *testing.T) {
	t.Cleanup(lookAgainEvery(commandLookEvery).set)
	lookAgainEvery(100 * time.Millisecond).set()
}

type lookAgainEvery time.Duration

func (d lookAgainEvery) set() { commandLookEvery = time.Duration(d) }

// writesOwnName is a writer whose file has the name of its task.
func writesOwnName(r runner.Request) error {
	return os.WriteFile(filepath.Join(r.Workdir, filepath.Base(r.Workdir)+".txt"), []byte("x\n"), 0o644)
}

// writesRun is a writer of the script that a check runs.
type writesRun string

func (text writesRun) write(r runner.Request) error {
	return os.WriteFile(filepath.Join(r.Workdir, "run.sh"), []byte(text), 0o644)
}

func (c *chainRun) saysWhatIsMissing() bool { return len(c.told("check_missing")) > 0 }

func (c *chainRun) told(kind string) []string {
	c.t.Helper()
	items, err := c.eng.Attention(context.Background())
	if err != nil {
		c.t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if it.Kind == kind {
			out = append(out, it.Message)
		}
	}
	return out
}

// On 28 December one missing program was tried up to 19 times for each task, and the tasks were stopped for it.
func TestABuildWaitsForACommandThatIsNotThere(t *testing.T) {
	lookOften(t)
	tool := filepath.Join(t.TempDir(), "tool")
	c := newChainRun(t, []string{"sh run.sh"}, []model.TaskDef{chainDefs()[0], chainDefs()[2]})
	c.commitFile("run.sh", tool+"\n")
	c.work(2, writesOwnName)
	c.review(reviewPass, reviewPass)
	c.run()
	if ok, err := c.st.UpdateEffortStatusIf(context.Background(), "t", c.effort, model.EffortDraft, model.EffortRunning); err != nil || !ok {
		t.Fatalf("start the build: %v, %v", ok, err)
	}
	waitFor(t, "AF to say what is missing", c.saysWhatIsMissing)
	time.Sleep(time.Second) // several looks
	if said := c.told("check_missing"); len(said) != 1 || !strings.Contains(said[0], "sh run.sh") || !strings.Contains(said[0], "tool") {
		t.Errorf("AF says %q, want it once, with the command and what it lacks", said)
	}
	if n := len(c.fake.CallsFor("worker")); n != 0 {
		t.Errorf("%d models were asked before the checks could run", n)
	}
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c.waitComplete()
	if said := c.told("check_missing"); len(said) != 0 {
		t.Errorf("AF still says %q", said)
	}
	for _, key := range []string{"T1", "T3"} {
		task := c.task(key)
		atts, err := c.st.ListAttempts(context.Background(), task.ID)
		if err != nil || len(atts) != 1 || task.WaitingReason != "" {
			t.Errorf("%s had %d tries (%v) and says %q", key, len(atts), err, task.WaitingReason)
		}
	}
}

// A writer that breaks the command of a check gets it back like any other mistake. AF does not wait for that.
func TestAWriterThatBreaksACommandGetsItBack(t *testing.T) {
	lookOften(t)
	def := chainDefs()[0]
	def.FilesTouched = []string{"run.sh"}
	c := newChainRun(t, []string{"sh run.sh"}, []model.TaskDef{def})
	c.commitFile("run.sh", "exit 0\n")
	for _, text := range []string{"no-such-program-here\n", "true\n"} {
		c.work(1, writesRun(text).write)
	}
	c.review(reviewPass)
	c.run()
	c.waitComplete()
	if got := c.stagesOf("T1"); !slices.Equal(got, []string{"worker pass", "verify repair", "worker pass", "verify pass", "reviewer pass", "merge pass"}) {
		t.Errorf("T1 went through %v", got)
	}
	if calls := c.fake.CallsFor("worker"); len(calls) < 2 || !strings.Contains(calls[1].Prompt, "so this work broke it") {
		t.Error("the writer was not told what it broke")
	}
	if said := c.told("check_missing"); len(said) != 0 {
		t.Errorf("AF blames the setup: %q", said)
	}
}
