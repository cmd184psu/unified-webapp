package opencode

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

func TestStageDeadlineWithInheritedOutputPipe(t *testing.T) {
	h := newHarness(t, "ok", 0, `echo '{"type":"background_wait","jobs":["fake-job"]}'
sleep 3 &
wait`)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := h.adapter().Run(ctx, h.request([]byte("p")))
	wantClass(t, err, runner.ErrTimeout)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("deadline 300ms, adapter returned after %v", elapsed)
	}
}

func TestPostAnswerBackgroundDrain(t *testing.T) {
	const wait = `echo '{"type":"background_wait","jobs":[{"id":"opaque","kind":"shell","title":"job"}]}'`
	const next = `echo '{"type":"step_start"}'
sleep .6
echo '{"type":"text","part":{"text":"second answer"}}'
echo '{"type":"step_finish","part":{"reason":"stop"}}'`
	for _, tc := range []struct{ name, fixture, script, final string }{
		{"completed", "ok", wait + "\nsleep .05\necho finished > job-result", "FINAL-ANSWER-OK"},
		{"new foreground", "ok", wait + "\nsleep .05\n" + next, "second answer"},
		{"ordinary stop", "ok", "sleep .6\n" + next, "second answer"},
		{"wait during foreground", "", wait + "\nsleep .6\n" + next, "second answer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.fixture, 0, tc.script)
			a := h.adapter()
			a.backgroundGrace = 300 * time.Millisecond
			res, err := a.Run(runCtx(t), h.request([]byte("p")))
			if err != nil || res.Final != tc.final {
				t.Fatalf("got %q, %v", res.Final, err)
			}
			if tc.name == "completed" {
				if b, err := os.ReadFile(filepath.Join(h.worktree, "job-result")); err != nil || string(b) != "finished\n" {
					t.Fatal("background output missing", err)
				}
			}
		})
	}
}

func TestBackgroundDrainOnlyCancelsInvocation(t *testing.T) {
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	for _, mode := range []string{"direct", "factory", "factory-grace"} {
		t.Run(mode, func(t *testing.T) {
			factory := mode != "direct"
			job := "(sleep .85; touch escaped) &"
			limit := 700 * time.Millisecond
			if mode == "factory-grace" {
				job = "(trap '' TERM; sleep 5.8; touch escaped) &"
				limit = 7 * time.Second
			}
			// Let the leader exit while its own background job keeps both pipes.
			// The number in the provider event names the unrelated process.
			extra := fmt.Sprintf(`echo '{"type":"background_wait","jobs":[{"id":"%d","kind":"shell","title":"worker"}]}'
echo source > task.txt
%s
exit 0`, other.Process.Pid, job)
			h := newHarness(t, "ok", 0, extra)
			a := h.adapter()
			a.backgroundGrace = 100 * time.Millisecond
			var called atomic.Bool
			if factory {
				repo := filepath.Join(filepath.Dir(h.worktree), "repo", ".git")
				wtGit := filepath.Join(repo, "worktrees", "stage")
				if err := os.MkdirAll(wtGit, 0755); err != nil {
					t.Fatal(err)
				}
				if _, err := GenerateConfig(specs(), h.stage); err != nil {
					t.Fatal(err)
				}
				production := SandboxCommand(func(runner.Request) (string, string, error) { return repo, wtGit, nil }, nil)
				a.Command = func(ctx context.Context, req runner.Request, argv, env []string) (*exec.Cmd, error) {
					cmd, err := production(ctx, req, argv, env)
					if err != nil {
						return nil, err
					}
					// Keep the production factory's context, process group, grace,
					// and cancellation function. Substitute the harmless fixture
					// program for the sandbox frontend to exercise the process
					// lifecycle without needing a nested sandbox in this test.
					cmd.Path, cmd.Args, cmd.Dir, cmd.Env = argv[0], argv, req.Workdir, env
					if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid || cmd.Cancel == nil {
						t.Fatal("production factory has no stage-owned cancellation")
					}
					cancel := cmd.Cancel
					cmd.Cancel = func() error { called.Store(true); return cancel() }
					return cmd, nil
				}
			}
			start := time.Now()
			res, err := a.Run(runCtx(t), h.request([]byte("p")))
			wantClass(t, err, runner.ErrTimeout)
			if res.Final != "FINAL-ANSWER-OK" || !strings.Contains(err.Error(), "1 reported") {
				t.Fatalf("partial result or safe timeout diagnostic missing: %q %v", res.Final, err)
			}
			if time.Since(start) > limit {
				t.Fatal("unbounded background drain")
			}
			if factory && !called.Load() {
				t.Fatal("factory cleanup was bypassed")
			}
			if err := other.Process.Signal(syscall.Signal(0)); err != nil {
				t.Fatal("unrelated process signaled", err)
			}
			if b, err := os.ReadFile(filepath.Join(h.worktree, "task.txt")); err != nil || string(b) != "source\n" {
				t.Fatal("stage work lost", err)
			}
			if mode == "factory-grace" && time.Since(start) < 4*time.Second {
				t.Fatal("production group cleanup grace was bypassed")
			}
			time.Sleep(900 * time.Millisecond)
			if _, err := os.Stat(filepath.Join(h.worktree, "escaped")); !os.IsNotExist(err) {
				t.Fatalf("a stage descendant survived: %v", err)
			}
		})
	}
}

func TestRepeatedWaitDoesNotExtendDrain(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	stage, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	d := newBackgroundDrain(100*time.Millisecond, stop)
	defer d.stop()
	d.observe(runner.Event{Type: "text", Text: "answer"})
	d.observe(runner.Event{Type: "step_finish", Raw: []byte(`{"part":{"reason":"stop"}}`)})
	wait := runner.Event{Type: "background_wait", Raw: []byte(`{"jobs":[{"id":"a"},{"id":"a"}]}`)}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			d.observe(wait)
		case <-stage.Done():
			if !errors.Is(context.Cause(stage), errBackgroundDrain) || !strings.Contains(context.Cause(stage).Error(), "1 reported") {
				t.Fatalf("repeated wait renewed or double-counted jobs: %v", context.Cause(stage))
			}
			return
		}
	}
}
