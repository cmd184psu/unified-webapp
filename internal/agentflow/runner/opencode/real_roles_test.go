package opencode

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// TestRealOpencodeRunsEveryDispatchableRole starts the real opencode binary once
// per stage role the engine can dispatch, against a local stub model server (an
// Ollama-shaped backend, the same kind of host a Beam backend presents), and
// requires each run to start and return the stub's answer. This is the
// integration test for UNIFIED-125: a critique on an opencode-routed backend
// crashed because opencode refused to start with --agent af-critique when the
// generated config defined no such agent. It is opt-in like
// TestRealOpencodeAgainstStub; run it with
//
//	AGENTFLOW_REAL_OPENCODE=$HOME/.opencode/bin/opencode go test -run TestRealOpencodeRunsEveryDispatchableRole ./internal/agentflow/runner/opencode
func TestRealOpencodeRunsEveryDispatchableRole(t *testing.T) {
	bin := os.Getenv(realEnv)
	if bin == "" {
		t.Skip(realEnv + " not set (opt-in)")
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "stub")
	if out, err := exec.Command("go", "build", "-o", stub, "./testdata/stub/main.go").CombinedOutput(); err != nil {
		t.Fatalf("build stub: %v\n%s", err, out)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	script := filepath.Join(dir, "script.json")
	if err := os.WriteFile(script, []byte(`[{"kind":"text","text":"ROLE-STUB-ANSWER"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	sctx, stop := context.WithCancel(context.Background())
	defer stop()
	sc := exec.CommandContext(sctx, stub, "-addr", addr, "-script", script, "-log", filepath.Join(dir, "stub.log"))
	if err := sc.Start(); err != nil {
		t.Fatal(err)
	}
	defer sc.Wait()
	defer stop()
	for i := 0; ; i++ {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			c.Close()
			break
		}
		if i > 50 {
			t.Fatal("stub did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}

	backends := []BackendSpec{{Backend: runner.Backend{Name: "stub", Host: "http://" + addr, APIType: "ollama"}, Models: []string{"stub-model"}}}
	a := &Adapter{Path: bin}
	for _, role := range model.StageRoles {
		if engineOnly[role] {
			continue
		}
		t.Run(role, func(t *testing.T) {
			stage := filepath.Join(dir, "stage-"+role)
			wt := filepath.Join(dir, "wt-"+role)
			if err := os.MkdirAll(wt, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := GenerateConfig(backends, stage); err != nil {
				t.Fatal(err)
			}
			pp := filepath.Join(stage, "prompt.md")
			if err := os.WriteFile(pp, []byte("Answer with one word.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			res, err := a.Run(ctx, runner.Request{
				Role: role, Backend: backends[0].Backend, Model: "stub-model",
				Workdir: wt, StageDir: stage, PromptPath: pp,
			})
			if err != nil {
				t.Fatalf("run %s: %v (%+v)", role, err, res)
			}
			if res.Final != "ROLE-STUB-ANSWER" {
				t.Errorf("role %s final = %q, want the stub's answer", role, res.Final)
			}
		})
	}
}
