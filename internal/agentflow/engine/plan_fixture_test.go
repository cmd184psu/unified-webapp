package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/taskmaster/worker"
)

const (
	frdJSON = `{"id":"FRD-T","title":"t","objective":"o","requirements":[{"id":"R1","description":"a.txt holds a greeting"}]}`
	// planReply is a sound plan for frdJSON: one task that writes a.txt.
	planReply = `{"approach":"One file.","tasks":[{"id":"T001","title":"first","prompt":"create a.txt","files_touched":["a.txt"]}],` +
		`"tests":[{"requirement":"R1","task":"T001","shows":"a.txt exists","cannot_test":"it is plain text"}]}`
	// planTwoTasks is planReply with a second task after the first.
	planTwoTasks = `{"approach":"Two files.","tasks":[{"id":"T001","title":"first","prompt":"create a.txt","files_touched":["a.txt"]},` +
		`{"id":"T002","title":"second","prompt":"create b.txt","files_touched":["b.txt"],"depends_on":["T001"]}],` +
		`"tests":[{"requirement":"R1","task":"T001","shows":"a.txt exists","cannot_test":"it is plain text"}]}`
	approveReply = `{"summary":"fine","issues":[],"questions":[]}`
)

// fastPoll makes taskmaster's worker poll every 20 ms; it must run before the
// harness opens taskmaster.
func fastPoll(t *testing.T) {
	t.Helper()
	worker.SetPollIntervalForTest(20 * time.Millisecond)
	t.Cleanup(func() { worker.SetPollIntervalForTest(5 * time.Second) })
}

// planFix is a started harness with a project whose effort has a saved FRD.
type planFix struct {
	*harness
	slug   string
	effort int64
}

// newPlanFix builds the harness (lanes at width 0 when widthZero, so no stage
// ever runs) and a project with an effort holding an FRD. The engine is not
// started and no backend exists yet.
func newPlanFix(t *testing.T, widthZero bool) *planFix {
	t.Helper()
	fastPoll(t)
	h := newHarness(t)
	h.widthZ = widthZero
	h.start()
	return seedPlanFix(t, h, bareRepo(t))
}

// bareRepo is a folder that passes for a git repository.
func bareRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return repo
}

// seedPlanFix creates the project over repo and an effort with a saved FRD on
// a started harness.
func seedPlanFix(t *testing.T, h *harness, repo string) *planFix {
	t.Helper()
	ctx := context.Background()
	f := &planFix{harness: h, slug: "proj"}
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: f.slug, RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", f.slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	f.effort = ef.ID
	f.saveFRD(frdJSON)
	return f
}

func (f *planFix) saveFRD(frd string) {
	f.t.Helper()
	if _, err := f.st.SaveDoc(context.Background(), "t", f.effort, model.DocFRD, []byte(frd)); err != nil {
		f.t.Fatal(err)
	}
}

// standardPool is one backend with a planner and a plan reviewer of different families.
func (f *planFix) standardPool() {
	f.addBackend("gpu", 2, false, false, "m1", "m2", "m3")
	f.candidates("global", "", "planner", "gpu/m1")
	f.candidates("global", "", "plan_reviewer", "gpu/m2")
}

func (f *planFix) status() string {
	f.t.Helper()
	ef, err := f.st.GetEffort(context.Background(), f.effort)
	if err != nil {
		f.t.Fatal(err)
	}
	return ef.Status
}

func (f *planFix) waitStatus(want string) {
	f.t.Helper()
	waitFor(f.t, "effort status "+want, func() bool { return f.status() == want })
}

func (f *planFix) effortStages(role string) []model.Stage {
	f.t.Helper()
	all, err := f.st.ListEffortStages(context.Background(), f.effort)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []model.Stage
	for _, st := range all {
		if role == "" || st.Role == role {
			out = append(out, st)
		}
	}
	return out
}

// plan starts the engine and planning, as agreeing to the requirements does.
func (f *planFix) plan() {
	f.t.Helper()
	f.startEngine()
	if err := f.eng.GeneratePlan(context.Background(), "alice", f.effort); err != nil {
		f.t.Fatal(err)
	}
}

func (f *planFix) view() PlanView {
	f.t.Helper()
	v, err := f.eng.PlanView(context.Background(), f.effort)
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

// openQuestions waits until n questions wait for the owner and returns them.
func (f *planFix) openQuestions(n int) []model.FRDQuestion {
	f.t.Helper()
	var open []model.FRDQuestion
	waitFor(f.t, "questions for the owner", func() bool {
		open = nil
		for _, q := range f.view().Questions {
			if q.State == store.QuestionOpen {
				open = append(open, q)
			}
		}
		return len(open) == n
	})
	return open
}

func (f *planFix) answer(q model.FRDQuestion, a QuestionAnswer) {
	f.t.Helper()
	if err := f.eng.AnswerQuestion(context.Background(), "alice", f.effort, q.ID, a); err != nil {
		f.t.Fatal(err)
	}
}

func (f *planFix) line(id string) string {
	f.t.Helper()
	frd, _, err := f.eng.effortFRD(context.Background(), f.effort)
	if err != nil {
		f.t.Fatal(err)
	}
	return lineText(frd, id)
}

// effortAttemptStages are the stages of every attempt of the effort's tasks.
func (f *planFix) effortAttemptStages() []model.Stage {
	f.t.Helper()
	var out []model.Stage
	ts, err := f.st.ListTasks(context.Background(), f.effort)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, task := range ts {
		as, err := f.st.ListAttempts(context.Background(), task.ID)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, a := range as {
			ss, err := f.st.ListAttemptStages(context.Background(), a.ID)
			if err != nil {
				f.t.Fatal(err)
			}
			out = append(out, ss...)
		}
	}
	return out
}
