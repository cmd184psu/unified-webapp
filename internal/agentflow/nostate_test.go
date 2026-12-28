package agentflow

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// stateWriters are the only places allowed to write files or marshal indented
// JSON: stage artifacts and per-task bookkeeping markers under the data dir.
// Everything else lives in SQLite (DBS1). Keys are "<slash path>:<function>".
var stateWriters = map[string]string{
	"api/peer_seat_journal.go:saveLocked": "peer seat request journal (0600)",
	"api/peer_result.go:buildPeerResult":  "immutable reviewed evidence published beside the bounded result bundle",
	"api/peer_result.go:importPeerResult": "verified incoming evidence archived with its quarantined result bundle",

	"engine/stages.go:modelCall":                  "prompt.md and corrective.md of a stage",
	"engine/correction.go:correctionPrompt":       "previous-reply.txt of a stage: the answer a seat has to correct",
	"engine/job.go:beginJob":                      "prompt.md of a job, in its own directory",
	"engine/review.go:RunReview":                  "prompt.md of a review",
	"engine/review.go:reviewPrompt":               "the verify report embedded in the review prompt",
	"engine/checks.go:checkOne":                   "the one-word prompt of a model check, in its own scratch directory",
	"engine/audition.go:auditionRequest":          "the case files and prompt of a reviewer check, in its own scratch directory",
	"engine/audition.go:caseRepository":           "the case files and prompt of a reviewer check, in its own scratch directory",
	"engine/cleanup.go:checkpoint":                "<data>/tasks/<id>/cleanup_checkpoint_<attempt> marker",
	"engine/merge.go:recordPreMerge":              "pre_merge.json, the merge recovery marker",
	"engine/merger.go:markResolved":               "merger_attempts and merger_baseline markers of the per-file merge sequence in <data>/tasks/<id>",
	"engine/merger.go:syncResolvedStage":          "the resolved_stage marker of the per-file merge sequence in <data>/tasks/<id>",
	"engine/merger.go:persistResolved":            "a resolved file's content under <data>/tasks/<id>/resolved, kept so later per-file mergers can restore it as context",
	"engine/merger.go:prepareMergerConflict":      "restores the persisted resolved files into the merger's own task worktree",
	"build.go:ensureDataDirModuleBoundary":        "go.mod and .gitignore that keep the data directory out of the host Go module and out of project history",
	"engine/repair.go:writeBaseCommit":            "<data>/tasks/<id>/base_commit of a task's own copy",
	"engine/effort_prompt.go:writeStageFile":      "earlier-plan.md of a planner's stage: the plan it has to revise",
	"engine/research.go:saveForReview":            "note.md and evidence.md of a verify stage: the note as it was checked and what stands at its places",
	"engine/research.go:markClaims":               "the note in the task's own copy, with the marks its review lowered",
	"engine/stageprompt.go:writePrompt":           "prompt.md of a stage",
	"engine/buildcache.go:forgetTestResults":      "a time in the build cache of a check, so that Go runs every test again",
	"engine/step_away.go:workAway":                "away.txt of a stage: which step another node does for it",
	"engine/step_away.go:lentRequest":             "prompt.md of a step done for another node",
	"runner/seat/result.go:keepBlockedScreen":     "blocked-screen.txt in the stage dir: what a seat showed when it was given up",
	"engine/effort_prompt.go:planJSON":            "the plan so far, inside the planner's prompt",
	"gitsvc/policy.go:DetectAndRevert":            "restores git's own MERGE_* files in the admin dir",
	"gitsvc/guard.go:GuardFiles":                  "files-guard.json in the stage dir: the files a review must leave as they are",
	"gitsvc/localfiles.go:ignoreLocally":          "git's own list of files that this clone ignores, in its admin dir",
	"gitsvc/guard.go:writeKept":                   "puts back a file of the task worktree that a review changed or deleted",
	"runner/opencode/run.go:installSandboxConfig": "copy of the frozen runner config in the stage home",
	"runner/openaiapi/adapter.go:Run":             "session.json in the stage dir: the conversation a corrective follow-up continues",
	"runner/openaiapi/tools.go:toolWrite":         "the write tool: the model creates a file in its own task worktree (worker, cleanup, merger roles only)",
	"runner/openaiapi/tools.go:toolEdit":          "the edit tool: the model edits a file in its own task worktree (worker, cleanup, merger roles only)",
	"botchat/dispatch.go:withContext":             "prompt.botchat.md: the stage prompt with what the agent read on BotChat in front of it",
	// AF-9/AF-11 seats outlive the process; the next one adopts the stage from these files.
	"runner/botchatseat/botchatseat.go:writeState": "botchat-seat.json in the stage dir: the stage's BotChat task and read cursor",
	"runner/seat/seat.go:writeState":               "seat.json in the stage dir: the stage's terminal session",
	"runner/seat/seat.go:writeSeatShell":           "seat-shell.sh in the stage home: the wrapper that reports the commands a seat runs",
	"runner/seat/seat.go:cancel":                   "<stage home>/seat-cmds/<pid>.stopped: why a command of a seat was stopped, printed to the seat",
	"runner/seat/seat.go:writeTask":                "TASK.md in the stage home: the prompt the seat reads",
	"runner/seat/seat.go:installConfig":            "the seat program's login copied into the stage home (0600, removed when the stage ends)",
	"runner/seat/seat.go:wait":                     "QUESTION.open and seat-screen.txt in the stage dir: the open question, the seat's last screen",
	"runner/seat/queue.go:writeQueueState":         "queue-seat.json in the stage dir: the queue seat stage (owner session, queue file, nudges)",
	"runner/seat/queue.go:writeKeepingMode":        "the queue seat's queue file the owner configured: only the stage's marked block is added or removed",
	"runner/seat/queue.go:runQueue":                "QUESTION.open in the stage dir: the queue seat's open question",
	"runner/seat/parts.go:writeTaskFiles":          "the task of a queue seat's stage, in several files when it is long, in the stage dir",
	// AF-25 delegation bundles are stage artifacts written under the data dir.
	"runner/mux/tmux.go:Create":         "<stage dir>/<session>.launch.sh: a command too long for tmux's command line",
	"coord/feed.go:feed":                "the hand-run seats' queue files (queues/<callsign>.md), which the seats read (AF-13)",
	"coord/feed.go:queueText":           "queues/review-TASK-n.md: a review verdict copied next to the queue for a reworking seat",
	"coord/seatfeed.go:RenderSeatQueue": "the hand-run seats' queue files rendered from the seat-task backlog (AF-21)",
	"coord/git.go:union":                "a union file (MANIFEST.md) resolved in the coordinator's scratch merge worktree",
	"coord/state.go:Save":               "coordinator.py's state.json, shared with the Python coordinator during the switch-over",
	"coord/registry.go:Save":            "owner seat registry and nudge log (AF-16)",
}

// AC-DBS1: no file-based state. Every os.WriteFile, os.Create and
// json.MarshalIndent call outside _test files must be in an allowlisted
// stage-artifact writer; a new one fails this test until it is reviewed.
func TestNoStateFiles(t *testing.T) {
	banned := map[string]bool{"os.WriteFile": true, "os.Create": true, "json.MarshalIndent": true}
	used := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "testdata" {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || !banned[pkg.Name+"."+sel.Sel.Name] {
					return true
				}
				key := filepath.ToSlash(path) + ":" + fn.Name.Name
				if _, ok := stateWriters[key]; ok {
					used[key] = true
					return true
				}
				t.Errorf("%s: %s.%s in %s is not an allowlisted stage-artifact writer", fset.Position(call.Pos()), pkg.Name, sel.Sel.Name, key)
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key := range stateWriters {
		if !used[key] {
			t.Errorf("allowlist entry %s matches no call; remove it", key)
		}
	}
}
