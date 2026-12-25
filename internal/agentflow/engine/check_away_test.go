package engine

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// otherNode stands in for a node that runs checks. It remembers what the commits it was given hold.
type otherNode struct {
	t      *testing.T
	repo   string
	exit   int
	fault  error
	faults int // how often it refuses with fault, 0 for always
	orders []AwayCheck
	held   []string
}

func (n *otherNode) check(_ context.Context, order AwayCheck) ([]verify.CommandResult, error) {
	n.orders = append(n.orders, order)
	n.held = append(n.held, gitT(n.t, n.repo, "show", order.Commit+":T1.txt"))
	if n.fault != nil && (n.faults == 0 || len(n.orders) <= n.faults) {
		return nil, n.fault
	}
	var out []verify.CommandResult
	for _, cmd := range order.Commands {
		r := verify.CommandResult{Argv: cmd, ExitCode: n.exit, Node: "box"}
		if n.exit != 0 {
			r.Failures = []verify.Failure{{Sig: cmd.String() + "|only there"}}
		}
		out = append(out, r)
	}
	return out, nil
}

// unfinishedWork is a task's copy with a new file nobody has committed, and how its checks run at home.
func unfinishedWork(t *testing.T) (*chainRun, *chain, verify.FeedbackConfig) {
	t.Helper()
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
	if err := run.st.UpdateSettings(ctx, "t", map[string]string{"verify_slots": "1"}); err != nil {
		t.Fatal(err)
	}
	c := run.askerChain(t)
	head, err := e.deps.Git.Head(ctx, run.repo)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := e.deps.Git.AddTaskWorktree(ctx, run.repo, run.slug, "e1", "T1", head.Commit)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tree.Path, "T1.txt"), "work\n")
	admin, err := e.deps.Git.AdminGitDir(ctx, run.repo, tree.Path)
	if err != nil {
		t.Fatal(err)
	}
	spec, _, err := e.checkSpec(ctx, c.proj, tree.Path, admin, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return run, c, verify.FeedbackConfig{Spec: spec, Room: e.room.place("proj", "T1")}
}

// A check that passes on another node counts. One that fails there, or that the node cannot run, runs at home.
func TestChecksGoToAnotherNode(t *testing.T) {
	run, c, cfg := unfinishedWork(t)
	ctx, e := t.Context(), run.eng
	for name, away := range map[string]struct {
		exit  int
		fault error
		ranOn string
	}{
		"it passes there": {0, nil, "box"},
		"it fails there":  {1, nil, ""},
		"no node answers": {0, errors.New("no node has room"), ""},
	} {
		node := &otherNode{t: t, repo: run.repo, exit: away.exit, fault: away.fault}
		e.deps.CheckAway = node.check
		cmds := []verify.Argv{{"/usr/bin/true"}}
		got, err := e.runChecks(ctx, c, cfg, cfg.Spec.Worktree, cmds, verify.Baseline{}, nil)
		if err != nil || len(got) != 1 || got[0].Node != away.ranOn || got[0].Failed() {
			t.Errorf("%s: %+v, %v; want it to pass on %q", name, got, err, away.ranOn)
		}
		if len(node.held) != 1 || strings.TrimSpace(node.held[0]) != "work" {
			t.Errorf("%s: the other node was given a commit holding %q", name, node.held)
		}
		if left := gitT(t, run.repo, "for-each-ref", "refs/agentflow/aside"); strings.TrimSpace(left) != "" {
			t.Errorf("%s: commits left behind: %s", name, left)
		}
	}
}

// While this computer is busy with a check, the next one waits for the other node instead.
func TestAWaitingCheckGoesWhereRoomComesFirst(t *testing.T) {
	run, c, cfg := unfinishedWork(t)
	ctx, e := t.Context(), run.eng
	other := e.room.place("proj", "other")
	if _, err := other.Enter(ctx); err != nil {
		t.Fatal(err)
	}
	defer other.Leave()
	node := &otherNode{t: t, repo: run.repo, fault: errors.New("it is busy"), faults: 1}
	e.deps.CheckAway = node.check
	got, err := e.runChecks(ctx, c, cfg, cfg.Spec.Worktree, []verify.Argv{{"/usr/bin/true"}}, verify.Baseline{}, nil)
	if err != nil || len(got) != 1 || got[0].Node != "box" || len(node.orders) != 2 {
		t.Errorf("%+v, %v after %d requests; want the second request to be taken", got, err, len(node.orders))
	}
}

func TestNoMoreChecksRunHereThanAllowed(t *testing.T) {
	run, _, _ := unfinishedWork(t)
	e := run.eng
	first, second := e.room.place("proj", "first"), e.room.place("proj", "second")
	if _, err := first.Enter(t.Context()); err != nil {
		t.Fatal(err)
	}
	guest := e.room.place("proj", "guest")
	guest.what.For = "mac"
	if _, err := guest.Enter(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.RunningChecks(); len(got) != 2 || got[0].Name != "first" || got[1].For != "mac" || got[1].Since == 0 {
		t.Errorf("the running checks are %+v", got)
	}
	guest.Leave()
	short, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	if _, err := second.Enter(short); err == nil || e.room.free(t.Context()) {
		t.Errorf("a second check found room where one is allowed (%v)", err)
	}
	first.Leave()
	if _, err := second.Enter(t.Context()); err != nil || e.room.free(t.Context()) {
		t.Errorf("the room was not given back: %v", err)
	}
}

// Tests may skip without a project's local files, so what is merged is checked where they are.
func TestAMergeOfAProjectWithLocalFilesIsCheckedHere(t *testing.T) {
	run, c, cfg := unfinishedWork(t)
	run.eng.deps.CheckAway = (&otherNode{t: t, repo: run.repo}).check
	for _, want := range []struct {
		local         []string
		merging, away bool
	}{
		{nil, false, true}, {nil, true, true}, {[]string{"assets"}, false, true}, {[]string{"assets"}, true, false},
	} {
		c.proj.LocalFiles, c.merging = want.local, want.merging
		if got := run.eng.mayCheckAway(c, cfg); got != want.away {
			t.Errorf("local files %v, merging %v: may go away %v, want %v", want.local, want.merging, got, want.away)
		}
	}
}
