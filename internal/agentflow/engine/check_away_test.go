package engine

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// otherNode stands in for a node that runs checks. It remembers what the commits it was given hold.
type otherNode struct {
	t      *testing.T
	repo   string
	exit   int
	fault  error
	orders []AwayCheck
	held   []string
}

func (n *otherNode) check(_ context.Context, order AwayCheck) ([]verify.CommandResult, error) {
	n.orders = append(n.orders, order)
	n.held = append(n.held, gitT(n.t, n.repo, "show", order.Commit+":T1.txt"))
	if n.fault != nil {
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

// A check that passes on another node counts. One that fails there, or that the node cannot run, runs at home.
func TestChecksGoToAnotherNode(t *testing.T) {
	run := newChainRun(t, nil, chainDefs()[:1])
	ctx, e := t.Context(), run.eng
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
		got, err := e.runChecks(ctx, c, verify.FeedbackConfig{Spec: spec}, tree.Path, cmds, verify.Baseline{}, nil)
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
