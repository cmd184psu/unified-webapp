package agentflow

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/config"
)

// scaleBudget is how long a read route may take against production-size data.
// It is the regression gate for the attention hang (af/attention-fix): a
// handler that scans the whole history again will miss it by seconds.
const scaleBudget = 2 * time.Second

// The production-size fixture, about ten times the largest real install: 20
// projects, 40 efforts, 4000 tasks, 40000 stages and 200000 progress/event
// rows. Every effort is running, because Attention only scans running and
// paused efforts: all 40 x 100 tasks are the active set. That is what lets this
// fixture fail on the old code, which read each task's notes with its own query
// here (4000 of them); a fixture that left most efforts complete would keep
// those reads out of the measurement and the regression would pass unseen.
// Running efforts need a project each -- idx_efforts_one_active allows one
// active effort per project -- so there are 40 projects of one effort. Each
// effort has the usual joins (queue -> tasks -> ten attempts each with a stage).
const (
	scaleProjects        = 40
	scaleEffortsPerProj  = 1
	scaleTasksPerEffort  = 100
	scaleAttemptsPerTask = 10
	scaleProgressPerTask = 40
	scaleEvents          = 40000
)

// TestScale_ReadRoutesStayUnderTwoSeconds seeds a fresh store with
// production-size data and calls every list route the UI opens on a page load.
// It fails naming the route that took longer than scaleBudget. The history
// these handlers read is bounded (see Engine.Attention); this test is what
// proves the bounds hold at size, so it runs before a promotion
// (docs/guides/agentflow.md) and is skipped with -short.
func TestScale_ReadRoutesStayUnderTwoSeconds(t *testing.T) {
	if raceEnabled {
		t.Skip("the 2 second bound is a wall-clock budget; the race detector makes it meaningless")
	}
	if testing.Short() {
		t.Skip("scale test seeds 200000 progress/event rows; skipped with -short")
	}
	dataDir := t.TempDir()
	seedScaleStore(t, dataDir)

	cfg := config.AgentflowConfig{StaticDir: t.TempDir(), DataDir: dataDir, SSEMaxSubscribers: 4}
	e := newE2E(t, cfg, runner.NewFake())
	srv := httptest.NewServer(e.api)
	t.Cleanup(srv.Close)

	routes := []struct{ name, path string }{
		{"attention", "/api/attention"},
		{"projects", "/api/projects"},
		{"efforts", "/api/projects/" + scaleSlug(0) + "/efforts"},
		{"seats", "/api/seats"},
		{"backends", "/api/backends"},
	}
	client := &http.Client{}
	// Every route is called twice and the second (warm) time is judged: the first
	// call after seeding also pays for SQLite's page cache and the kernel's file
	// cache, which on a busy machine can put a healthy route over the budget.
	// Both numbers are logged so a rising warm time is visible in CI.
	timeout := 4 * scaleBudget
	for _, rt := range routes {
		rt := rt
		t.Run(rt.name, func(t *testing.T) {
			var cold, warm time.Duration
			var size int
			for attempt := 0; attempt < 2; attempt++ {
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+rt.path, nil)
				if err != nil {
					cancel()
					t.Fatal(err)
				}
				started := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					cancel()
					t.Fatalf("GET %s did not answer: %v", rt.path, err)
				}
				body, readErr := io.ReadAll(resp.Body)
				resp.Body.Close()
				took := time.Since(started)
				cancel()
				if readErr != nil {
					t.Fatalf("GET %s: read the body: %v", rt.path, readErr)
				}
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("GET %s = %d, want 200: %.200s", rt.path, resp.StatusCode, body)
				}
				size = len(body)
				if attempt == 0 {
					cold = took
				} else {
					warm = took
				}
			}
			t.Logf("GET %s %s cold, %s warm (%d bytes)", rt.path, cold.Round(time.Millisecond), warm.Round(time.Millisecond), size)
			if warm > scaleBudget {
				t.Fatalf("GET %s took %s warm (%s cold) at production size, over the %s limit: a handler is scanning history without a bound", rt.path, warm.Round(time.Millisecond), cold.Round(time.Millisecond), scaleBudget)
			}
		})
	}

	// The event stream never ends, so the gate is its first message: the
	// snapshot a page receives when it subscribes.
	t.Run("events", func(t *testing.T) {
		var cold, warm time.Duration
		for attempt := 0; attempt < 2; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), 4*scaleBudget)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
			if err != nil {
				cancel()
				t.Fatal(err)
			}
			started := time.Now()
			resp, err := client.Do(req)
			if err != nil {
				cancel()
				t.Fatalf("GET /api/events opened no stream: %v", err)
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				cancel()
				t.Fatalf("GET /api/events = %d, want 200", resp.StatusCode)
			}
			line, err := bufio.NewReader(resp.Body).ReadString('\n')
			took := time.Since(started)
			resp.Body.Close()
			cancel()
			if err != nil || strings.TrimSpace(line) == "" {
				t.Fatalf("GET /api/events sent no snapshot: %q (%v)", line, err)
			}
			if attempt == 0 {
				cold = took
			} else {
				warm = took
			}
		}
		t.Logf("GET /api/events first message %s cold, %s warm", cold.Round(time.Millisecond), warm.Round(time.Millisecond))
		if warm > scaleBudget {
			t.Fatalf("GET /api/events sent its first message after %s warm (%s cold), over the %s limit", warm.Round(time.Millisecond), cold.Round(time.Millisecond), scaleBudget)
		}
	})
}

func scaleSlug(i int) string { return fmt.Sprintf("scale-%02d", i) }

// seedScaleStore writes the fixture straight into the store with prepared
// inserts in one transaction: the API constructors are too slow for 200000
// rows and would start runs. Running efforts are left with run_state stopped,
// so the engine reconciles them but dispatches nothing. The inserts name the
// columns the fixture needs and rely on the migration defaults for the rest
// (tasks.risk, attempts.outcome, stages.queue_hash, ...): a migration that adds
// a NOT NULL column without a default must either default it or update this
// seeder, or the fixture fails with a confusing constraint error.
func seedScaleStore(t *testing.T, dataDir string) {
	t.Helper()
	st, err := store.Open(filepath.Join(dataDir, "agentflow.db"))
	if err != nil {
		t.Fatalf("open the scale store: %v", err)
	}
	defer st.Close()

	now := time.Now().UnixMilli()
	ctx := context.Background()
	err = st.WithTx(ctx, func(tx *sql.Tx) error {
		project, err := tx.PrepareContext(ctx, `INSERT INTO projects
			(slug, repo_path, model_scope, feedback_cmds_json, created, updated)
			VALUES (?, ?, 'local', '[]', ?, ?)`)
		if err != nil {
			return err
		}
		defer project.Close()
		effort, err := tx.PrepareContext(ctx, `INSERT INTO efforts
			(project, title, status, run_state, integration_branch, base_commit, yolo, deliberate, created, updated)
			VALUES (?, ?, ?, 'stopped', '', '', 0, 0, ?, ?)`)
		if err != nil {
			return err
		}
		defer effort.Close()
		queue, err := tx.PrepareContext(ctx, `INSERT INTO queues
			(effort, revision, hash, status, approved_by, approved_at)
			VALUES (?, 1, ?, 'approved', 'scale', ?)`)
		if err != nil {
			return err
		}
		defer queue.Close()
		task, err := tx.PrepareContext(ctx, `INSERT INTO tasks
			(queue, task_key, phase, title, prompt, acceptance_json, files_touched_json, waiting_reason)
			VALUES (?, ?, 'P1', ?, ?, '[]', '[]', '')`)
		if err != nil {
			return err
		}
		defer task.Close()
		attempt, err := tx.PrepareContext(ctx, `INSERT INTO attempts
			(task, n, kind, worktree, outcome, worker_model, reviewer_model, started, finished)
			VALUES (?, ?, 'normal', '', 'passed', 'scale-worker', 'scale-reviewer', ?, ?)`)
		if err != nil {
			return err
		}
		defer attempt.Close()
		stage, err := tx.PrepareContext(ctx, `INSERT INTO stages
			(attempt, role, backend, model, state, outcome, started, finished)
			VALUES (?, 'worker', 'scale', 'scale-worker', 'done', 'pass', ?, ?)`)
		if err != nil {
			return err
		}
		defer stage.Close()
		progress, err := tx.PrepareContext(ctx, `INSERT INTO progress_log
			(task, attempt, entry, at) VALUES (?, NULL, ?, ?)`)
		if err != nil {
			return err
		}
		defer progress.Close()
		event, err := tx.PrepareContext(ctx, `INSERT INTO events
			(ts, actor, action, subject_type, subject_id, detail_json)
			VALUES (?, 'scale', ?, 'effort', ?, ?)`)
		if err != nil {
			return err
		}
		defer event.Close()

		var all []int64
		for p := 0; p < scaleProjects; p++ {
			slug := scaleSlug(p)
			repo := filepath.Join(dataDir, "repos", slug)
			if err := os.MkdirAll(repo, 0o750); err != nil {
				return err
			}
			if _, err := project.ExecContext(ctx, slug, repo, now, now); err != nil {
				return err
			}
			for ef := 0; ef < scaleEffortsPerProj; ef++ {
				// Running, never complete: Attention skips complete efforts, so a
				// "one in five" spread would hide the scan this test exists to
				// bound (P1-1 of the review).
				res, err := effort.ExecContext(ctx, slug, fmt.Sprintf("%s effort %d", slug, ef), "running", now, now)
				if err != nil {
					return err
				}
				effortID, err := res.LastInsertId()
				if err != nil {
					return err
				}
				all = append(all, effortID)
				q, err := queue.ExecContext(ctx, effortID, fmt.Sprintf("scale-hash-%d-%d", p, ef), now)
				if err != nil {
					return err
				}
				queueID, err := q.LastInsertId()
				if err != nil {
					return err
				}
				for tk := 0; tk < scaleTasksPerEffort; tk++ {
					key := fmt.Sprintf("T%04d", tk+1)
					tr, err := task.ExecContext(ctx, queueID, key, "scale task "+key, "keep the read routes fast")
					if err != nil {
						return err
					}
					taskID, err := tr.LastInsertId()
					if err != nil {
						return err
					}
					for a := 1; a <= scaleAttemptsPerTask; a++ {
						ar, err := attempt.ExecContext(ctx, taskID, a, now, now)
						if err != nil {
							return err
						}
						attemptID, err := ar.LastInsertId()
						if err != nil {
							return err
						}
						if _, err := stage.ExecContext(ctx, attemptID, now, now); err != nil {
							return err
						}
					}
					for n := 0; n < scaleProgressPerTask; n++ {
						entry := fmt.Sprintf("progress note %d on %s: keep the queue hash stable", n, key)
						if _, err := progress.ExecContext(ctx, taskID, entry, now); err != nil {
							return err
						}
					}
				}
			}
		}
		// Events are shared out evenly over every effort, so each one carries
		// the same history size a real install's effort does.
		for i := 0; i < scaleEvents; i++ {
			id := all[i%len(all)]
			action, detail := "stage.done", `{}`
			if i%25 == 0 {
				action, detail = "auto_replan", `{"quote":"the FRD contradicts itself"}`
			}
			if _, err := event.ExecContext(ctx, now, action, fmt.Sprint(id), detail); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed the scale store: %v", err)
	}
}
