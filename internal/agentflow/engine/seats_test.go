package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/taskmaster/worker"
)

const seatAPI = "freebuff_seat"

// fakeSeats stands in for the seat runners and their terminal sessions: a session per stage
// that outlives the engine (it lives in the test, like a tmux server outlives agentflow).
type fakeSeats struct {
	mu      sync.Mutex
	alive   map[int64]bool
	killed  map[int64]bool
	swept   []int64
	board   runner.SeatBoard
	calls   []runner.Request
	release map[int64]chan string // a reply sent here ends the stage's call
}

func newFakeSeats() *fakeSeats {
	return &fakeSeats{alive: map[int64]bool{}, killed: map[int64]bool{}, release: map[int64]chan string{}}
}

func (f *fakeSeats) ch(stage int64) chan string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.release[stage]
	if !ok {
		c = make(chan string, 1)
		f.release[stage] = c
	}
	return c
}

// Run is the seat runner: it waits for the test to release the stage, and when its call is
// stopped it detaches unless the session was killed.
func (f *fakeSeats) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.alive[req.Job.Stage] = true
	f.mu.Unlock()
	if _, has := ctx.Deadline(); has {
		return runner.Result{}, &runner.Error{Class: runner.ErrCrash, Msg: "a seat call must have no deadline"}
	}
	select {
	case reply := <-f.ch(req.Job.Stage):
		f.mu.Lock()
		delete(f.alive, req.Job.Stage)
		f.mu.Unlock()
		return runner.Result{Final: reply}, nil
	case <-ctx.Done():
		f.mu.Lock()
		killed := f.killed[req.Job.Stage]
		f.mu.Unlock()
		if killed {
			return runner.Result{}, ctx.Err()
		}
		return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrDetached, Msg: "keeps running", Cause: ctx.Err()}
	}
}

func (f *fakeSeats) Version(context.Context) (string, error) { return "fake seats", nil }

func (f *fakeSeats) IsSeat(t string) bool { return t == seatAPI }
func (f *fakeSeats) Alive(_ context.Context, _ string, stage int64, _ string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.alive[stage]
}
func (f *fakeSeats) Cancel(_ context.Context, _ string, stage int64, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.killed[stage] = true
	delete(f.alive, stage)
	return nil
}
func (f *fakeSeats) Answer(context.Context, string, int64, string, string) error { return nil }
func (f *fakeSeats) Attach(_ context.Context, _ string, stage int64, _ string) string {
	return "tmux attach -t af-test-" + strconv.FormatInt(stage, 10)
}
func (f *fakeSeats) Sweep(_ context.Context, open func(int64) bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.alive {
		if !open(id) {
			delete(f.alive, id)
			f.swept = append(f.swept, id)
		}
	}
	return nil
}
func (f *fakeSeats) Notices() []runner.SeatNotice { return f.board.List() }

func (f *fakeSeats) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeSeats) lastCall() runner.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

// seatRunner is what runs the jobs of the test seats and looks after them.
type seatRunner interface {
	runner.Runner
	SeatControl
}

// newSeatChain is newChainRun with a seat backend "fb" as the only worker.
func newSeatChain(t *testing.T, seats *fakeSeats, families *model.Families) *chainRun {
	t.Helper()
	return newSeatChainOn(t, seats, families)
}

func newSeatChainOn(t *testing.T, seats seatRunner, families *model.Families) *chainRun {
	t.Helper()
	worker.SetPollIntervalForTest(20 * time.Millisecond)
	t.Cleanup(func() { worker.SetPollIntervalForTest(5 * time.Second) })
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "readme\n")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")
	h := newHarness(t)
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) {
		d.Git, d.DataDir = git, dataDir
		d.Runner = &runner.Mux{Default: h.fake, ByType: map[string]runner.Runner{seatAPI: seats}}
		d.Seats = seats
		d.Families = families
	}
	h.start()
	ctx := context.Background()
	if err := h.eng.AddBackend(ctx, "t", store.Backend{Name: "fb", APIType: seatAPI, Slots: 1, Models: []store.BackendModel{{Model: "freebuff"}}}); err != nil {
		t.Fatal(err)
	}
	h.addBackend("gpu", 2, false, false, "m2")
	h.candidates("global", "", "worker", "fb/freebuff")
	h.candidates("global", "", "reviewer", "gpu/m2")
	slug := "proj"
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, chainDefs()[:1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := h.st.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &chainRun{harness: h, repo: repo, slug: slug, effort: ef.ID, tasks: tasks}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (c *chainRun) openSeatStage() model.Stage {
	c.t.Helper()
	open, err := c.st.OpenStages(context.Background())
	if err != nil {
		c.t.Fatal(err)
	}
	for _, st := range open {
		if st.Backend == "fb" {
			return st
		}
	}
	return model.Stage{}
}

// A seat call has no deadline and gets the role timeout as its budget; a seat that goes
// silent is an attention item for the owner and is never given a new attempt.
func TestSeatTimeoutIsAttentionNotARetry(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	req := seats.lastCall()
	set, _ := c.st.EffectiveSettings(context.Background(), c.slug)
	if req.Budget != set.WorkerTimeout || req.Budget == 0 {
		t.Fatalf("budget = %s, want the worker timeout %s", req.Budget, set.WorkerTimeout)
	}
	if req.Job.Project != c.slug || req.Job.Task == "" {
		t.Fatalf("job = %+v", req.Job)
	}
	st := c.openSeatStage()
	seats.board.Set(runner.SeatNotice{Stage: st.ID, Kind: runner.SeatSilent, Message: "silent", Since: time.Now(), Attach: "tmux attach -t x"})
	items, err := c.eng.Attention(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == runner.SeatSilent && it.Stage == st.ID && it.Task == c.tasks[0].Key && it.Project == c.slug {
			found = true
		}
	}
	if !found {
		t.Fatalf("no seat_silent attention item: %+v", items)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(c.attempts(0)); n != 1 {
		t.Fatalf("attempts = %d; a silent seat must not get another", n)
	}
	if seats.callCount() != 1 {
		t.Fatalf("calls = %d", seats.callCount())
	}
	list, err := c.eng.SeatStages(context.Background())
	if err != nil || len(list) != 1 || list[0].Attach == "" || list[0].Waiting == nil {
		t.Fatalf("seat stages = %+v (%v)", list, err)
	}
	if n, _ := c.eng.OpenStagesExceptSeats(context.Background()); n != 0 {
		t.Fatalf("a restart would wait for %d stages; seat stages do not count", n)
	}
	seats.ch(st.ID) <- workerOK
	waitUntil(t, "the stage outcome", func() bool {
		cur, _ := c.st.GetStage(context.Background(), st.ID)
		return cur.State == model.StageDone
	})
}

// A restart leaves the seat working: no outcome is written, the next process adopts the
// stage by giving it a new job, and the seat's report then moves the chain on.
func TestSeatStageSurvivesARestart(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	if st.ID == 0 {
		t.Fatal("no open seat stage")
	}
	// The version that comes back may word its prompts differently; the seat works from the one it has.
	given := filepath.Join(c.eng.StageDir(st.ID), "prompt.md")
	if err := os.WriteFile(given, []byte("the prompt of the version before"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.eng.Close()
	c.restart()
	if err := c.eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Runs().Start(context.Background(), "t", c.slug); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the adopted call", func() bool { return seats.callCount() == 2 })
	if text, _ := os.ReadFile(seats.lastCall().PromptPath); string(text) != "the prompt of the version before" {
		t.Errorf("the adopted seat got another prompt: %.80q", text)
	}
	if got := seats.lastCall().Job.Stage; got != st.ID {
		t.Fatalf("adopted stage %d, want %d", got, st.ID)
	}
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	seats.ch(st.ID) <- workerOK
	waitUntil(t, "the worker outcome", func() bool {
		cur, _ := c.st.GetStage(context.Background(), st.ID)
		return cur.State == model.StageDone && cur.Outcome == OutcomePass
	})
	if n := len(c.attempts(0)); n != 1 {
		t.Fatalf("attempts = %d; the restart must not start another", n)
	}
	if _, ok := c.event("stage", st.ID, "stage.seat_adopted"); !ok {
		t.Error("no stage.seat_adopted event")
	}
}

// A restart in the middle of a correction goes on with the correction, and does not start a second one.
func TestASeatsCorrectionSurvivesARestart(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	seats.ch(st.ID) <- `{"summary": 5}`
	waitUntil(t, "the correction", func() bool { return seats.callCount() == 2 })
	asked := seats.lastCall().PromptPath
	c.eng.Close()
	c.restart()
	if err := c.eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Runs().Start(context.Background(), "t", c.slug); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the adopted call", func() bool { return seats.callCount() == 3 })
	if got := seats.lastCall().PromptPath; got != asked {
		t.Errorf("adopted with %s, want the correction %s", got, asked)
	}
	seats.ch(st.ID) <- `{"summary": 5}`
	waitUntil(t, "the end of the stage", func() bool {
		cur, _ := c.st.GetStage(context.Background(), st.ID)
		return cur.State == model.StageDone && cur.Outcome == OutcomeInfraUnparseable
	})
}

// After a crash restart every project boots stopped while an adopted seat keeps working. A
// result it reports then is kept and applied once the project runs again; the attempt is not
// abandoned.
func TestASeatResultWhileStoppedIsKeptForTheResume(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	// Build the chain with the effort's auto_start off, so it does not start
	// the run again by itself.
	off := false
	if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{AutoStart: &off}); err != nil {
		t.Fatal(err)
	}
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	if st.ID == 0 {
		t.Fatal("no open seat stage")
	}
	c.eng.Close() // a crash: no drain, no pause
	// The stored run state is stopped, so the restarted engine boots stopped
	// while the adopted seat keeps working.
	stopped := model.RunStopped
	if _, err := c.st.UpdateEffort(context.Background(), "t", c.effort, store.EffortPatch{RunState: &stopped}); err != nil {
		t.Fatal(err)
	}
	c.restart()
	if err := c.eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := c.eng.Runs().State(c.slug); got != model.RunStopped {
		t.Fatalf("the project boots %s, want stopped", got)
	}
	waitUntil(t, "the adopted call", func() bool { return seats.callCount() == 2 })
	seats.ch(st.ID) <- workerOK
	waitUntil(t, "the worker outcome", func() bool {
		cur, _ := c.st.GetStage(context.Background(), st.ID)
		return cur.State == model.StageDone && cur.Outcome == OutcomePass
	})
	for i := 0; i < 3; i++ {
		if err := c.eng.Advance(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	atts := c.attempts(0)
	if len(atts) != 1 || atts[0].Outcome != "" {
		t.Fatalf("attempts %+v: the seat's result must be kept while the project is stopped", atts)
	}
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	if err := c.eng.Runs().Start(context.Background(), "t", c.slug); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the attempt to go on past the seat stage", func() bool {
		_ = c.eng.Advance(context.Background())
		stages, _ := c.st.ListAttemptStages(context.Background(), atts[0].ID)
		return len(stages) > 1
	})
	if n := len(c.attempts(0)); n != 1 {
		t.Fatalf("attempts = %d; the resume must continue the same attempt", n)
	}
}

// Cancelling a seat stage stops the seat first, so the call ends as cancelled, not detached.
func TestCancelSeatKillsTheSession(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	if err := c.eng.CancelSeat(context.Background(), "owner", st.ID); err != nil {
		t.Fatal(err)
	}
	cur, _ := c.st.GetStage(context.Background(), st.ID)
	if cur.State != model.StageDone || cur.Outcome != OutcomeInfraCancel {
		t.Fatalf("stage = %s %s, want done infra:cancel", cur.State, cur.Outcome)
	}
	seats.mu.Lock()
	killed := seats.killed[st.ID]
	seats.mu.Unlock()
	if !killed {
		t.Fatal("the seat was not stopped")
	}
	if err := c.eng.CancelSeat(context.Background(), "owner", st.ID); err == nil {
		t.Fatal("cancelling a closed stage should fail")
	}
}

// Sessions whose stage is closed are ended at start.
func TestStartSweepsOrphanSeats(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	seats.alive[999] = true
	if err := c.eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(seats.swept) != 1 || seats.swept[0] != 999 {
		t.Fatalf("swept %v", seats.swept)
	}
}

// The seat view reports its family from the resolver snapshot when the model
// is labeled, and empty when the model is unknown.
func TestSeatViewReportsFamily(t *testing.T) {
	seats := newFakeSeats()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "readme\n")
	gitT(t, repo, "add", "-A")
	gitT(t, repo, "commit", "-q", "-m", "initial")
	h := newHarness(t)
	dataDir := t.TempDir()
	git, err := gitsvc.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.tweak = func(d *Deps) {
		d.Git, d.DataDir = git, dataDir
		d.Families = &model.Families{Labels: map[string]string{"fb\x00freebuff": "freebuff_family"}}
		d.Seats = seats
	}
	h.start()
	ctx := context.Background()
	if err := h.eng.AddBackend(ctx, "t", store.Backend{Name: "fb", APIType: seatAPI, Slots: 1, Models: []store.BackendModel{{Model: "freebuff"}}}); err != nil {
		t.Fatal(err)
	}
	h.addBackend("gpu", 2, false, false, "m2")
	h.candidates("global", "", "worker", "fb/freebuff")
	h.candidates("global", "", "reviewer", "gpu/m2")
	slug := "proj"
	if err := h.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef, err := h.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := h.st.SaveQueue(ctx, "t", ef.ID, chainDefs()[:1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	c := &chainRun{harness: h, repo: repo}
	if err := c.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.Runs().Start(ctx, "t", slug); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	list, err := c.eng.SeatStages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("seat stages = %d, want 1 (labeled)", len(list))
	}
	if list[0].Family != "freebuff_family" {
		t.Fatalf("labeled seat family = %q, want freebuff_family", list[0].Family)
	}

	seats2 := newFakeSeats()
	h2 := newHarness(t)
	dataDir2 := t.TempDir()
	git2, err := gitsvc.New(dataDir2)
	if err != nil {
		t.Fatal(err)
	}
	h2.tweak = func(d *Deps) {
		d.Git, d.DataDir = git2, dataDir2
		d.Families = &model.Families{}
		d.Seats = seats2
	}
	h2.start()
	repo2 := t.TempDir()
	gitT(t, repo2, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo2, "README"), "readme\n")
	gitT(t, repo2, "add", "-A")
	gitT(t, repo2, "commit", "-q", "-m", "initial")
	if err := h2.eng.AddBackend(ctx, "t", store.Backend{Name: "fb", APIType: seatAPI, Slots: 1, Models: []store.BackendModel{{Model: "freebuff"}}}); err != nil {
		t.Fatal(err)
	}
	h2.addBackend("gpu", 2, false, false, "m2")
	h2.candidates("global", "", "worker", "fb/freebuff")
	h2.candidates("global", "", "reviewer", "gpu/m2")
	if err := h2.st.CreateProject(ctx, "t", store.Project{Slug: slug, RepoPath: repo2, ModelScope: "any"}); err != nil {
		t.Fatal(err)
	}
	ef2, err := h2.st.CreateEffort(ctx, "t", slug, "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q2, err := h2.st.SaveQueue(ctx, "t", ef2.ID, chainDefs()[:1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h2.st.ApproveQueue(ctx, "t", ef2.ID, q2.Hash); err != nil {
		t.Fatal(err)
	}
	c2 := &chainRun{harness: h2, repo: repo2}
	if err := c2.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c2.eng.Runs().Start(ctx, "t", slug); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	list2, err := c2.eng.SeatStages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list2) != 1 {
		t.Fatalf("seat stages = %d, want 1 (unknown model)", len(list2))
	}
	if list2[0].Family != "" {
		t.Fatalf("unknown model family = %q, want empty", list2[0].Family)
	}
}

// A blocked seat writes seat.blocked once, even if watchSeats runs again.
func TestSeatBlockedEventOncePerBlock(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	if st.ID == 0 {
		t.Fatal("no open seat stage")
	}
	seats.board.Set(runner.SeatNotice{Stage: st.ID, Kind: runner.SeatBlocked, Message: "blocked", Since: time.Now()})
	ctx := context.Background()
	_, _ = c.eng.Attention(ctx)
	_, _ = c.eng.Attention(ctx)
	evs, err := c.st.ListEvents(ctx, "stage", strconv.FormatInt(st.ID, 10), 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Action == "seat.blocked" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("seat.blocked events = %d, want 1", n)
	}
}

// A seat that recovers from a block writes seat.unblocked.
func TestSeatUnblockedOnRecovery(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	if st.ID == 0 {
		t.Fatal("no open seat stage")
	}
	seats.board.Set(runner.SeatNotice{Stage: st.ID, Kind: runner.SeatBlocked, Message: "blocked", Since: time.Now()})
	ctx := context.Background()
	_, _ = c.eng.Attention(ctx)
	seats.board.Clear(st.ID)
	_, _ = c.eng.Attention(ctx)
	evs, err := c.st.ListEvents(ctx, "stage", strconv.FormatInt(st.ID, 10), 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Action == "seat.unblocked" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("seat.unblocked events = %d, want 1", n)
	}
}

// A blocked seat shows up as a seat_blocked attention item.
func TestSeatBlockedAttentionItem(t *testing.T) {
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	if st.ID == 0 {
		t.Fatal("no open seat stage")
	}
	seats.board.Set(runner.SeatNotice{Stage: st.ID, Kind: runner.SeatBlocked, Message: "blocked", Since: time.Now()})
	ctx := context.Background()
	items, err := c.eng.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == runner.SeatBlocked && it.Stage == st.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("no seat_blocked attention item: %+v", items)
	}
}

// A seat blocked longer than the reroute window is rerouted.
func TestSeatBlockedReroutesAfterWindow(t *testing.T) {
	old := stallUnit
	stallUnit = 20 * time.Millisecond
	t.Cleanup(func() { stallUnit = old })
	seats := newFakeSeats()
	c := newSeatChain(t, seats, nil)
	c.run()
	c.setLimits(map[string]string{"stall_minutes": "1"})
	waitUntil(t, "the seat call", func() bool { return seats.callCount() == 1 })
	st := c.openSeatStage()
	if st.ID == 0 {
		t.Fatal("no open seat stage")
	}
	seats.board.Set(runner.SeatNotice{Stage: st.ID, Kind: runner.SeatBlocked, Message: "blocked", Since: time.Now().Add(-time.Second)})
	ctx := context.Background()
	_, _ = c.eng.Attention(ctx)
	cur, _ := c.st.GetStage(ctx, st.ID)
	if cur.State != model.StageDone || cur.Outcome != OutcomeInfraRerouted {
		t.Fatalf("stage = %s %s, want done %s", cur.State, cur.Outcome, OutcomeInfraRerouted)
	}
	seats.mu.Lock()
	killed := seats.killed[st.ID]
	seats.mu.Unlock()
	if !killed {
		t.Fatal("the blocked seat was not stopped")
	}
}

// A resting seat (one that refused work) is skipped by candidate selection.
func TestSeatRestingSeatIsSkipped(t *testing.T) {
	until := time.Date(2026, 10, 19, 17, 30, 0, 0, time.UTC)
	v := &view{
		snap:     store.Snapshot{Backends: []store.Backend{{Name: "fb", Slots: 1, Models: []store.BackendModel{{Model: "freebuff"}}}}},
		free:     map[string]int{"fb": 1},
		down:     map[string]bool{},
		restSeat: map[string]store.SeatRest{"fb\x00freebuff": {Backend: "fb", Model: "freebuff", Until: until.UnixMilli(), Reason: "refused"}},
	}
	c := store.Candidate{Backend: "fb", Model: "freebuff", Role: "worker"}
	got := skipReason(v, store.Project{}, c, true)
	if !strings.Contains(got, "resting until") {
		t.Fatalf("reason = %q, want a resting-seat skip", got)
	}
	if got := skipReason(v, store.Project{}, c, false); got != "" {
		t.Fatalf("a resting seat still could serve later; got %q", got)
	}
}

func TestSeatInUseRestsTheSeat(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.start()
	st := h.st
	if err := h.eng.AddBackend(ctx, "t", store.Backend{Name: "fb", APIType: seatAPI, Slots: 1, Models: []store.BackendModel{{Model: "freebuff"}}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := st.RestSeat(ctx, "fb", "freebuff", "in use: user@example.com", 1, now, now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	items, err := h.eng.computeAttention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "seat_in_use" {
			found = true
		}
	}
	if !found {
		t.Fatalf("seat_in_use item missing while resting: %+v", items)
	}
	if _, err := st.ClearSeatRest(ctx, "fb", "freebuff"); err != nil {
		t.Fatal(err)
	}
	items, err = h.eng.computeAttention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Kind == "seat_in_use" {
			t.Fatalf("seat_in_use item should clear when rest ends: %+v", items)
		}
	}
}

func TestSeatInUseTaskFinishesOnAnotherSeat(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	inUse := runner.Step{ErrClass: runner.ErrSeatInUse, Err: fmt.Errorf("seat fb-1 is in use elsewhere")}
	c.fake.Script("worker", inUse, runner.Step{Reply: workerOK, Edit: writeWork})
	c.fake.Script("reviewer", runner.Step{Reply: reviewPass})
	c.run()
	waitFor(t, "task passed", func() bool { return c.taskStatus() == model.StatusPassed })
}
