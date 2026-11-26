package opencode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// harness is a stage with a fake opencode binary written by the test. The
// script records its argv, working directory, environment and stdin, then
// plays a fixture and exits with the given code. No model is ever started.
type harness struct {
	t        *testing.T
	stage    string
	worktree string
	bin      string
	rec      string
}

func newHarness(t *testing.T, fixture string, exit int, extra string) *harness {
	t.Helper()
	root := t.TempDir()
	h := &harness{t: t, stage: filepath.Join(root, "stage"), worktree: filepath.Join(root, "wt"), rec: filepath.Join(root, "rec")}
	for _, d := range []string{h.stage, h.worktree, h.rec} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	play := ""
	if fixture != "" {
		fx, err := filepath.Abs(filepath.Join("testdata", "events", fixture+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		play = "cat '" + fx + "'"
	}
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then echo "%s"; exit 0; fi
printf '%%s\n' "$@" > '%s/argv'
pwd > '%s/pwd'
env > '%s/env'
cat > '%s/stdin'
%s
%s
exit %d
`, "opencode 1.18.19", h.rec, h.rec, h.rec, h.rec, play, extra, exit)
	h.bin = filepath.Join(root, "opencode")
	if err := os.WriteFile(h.bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) adapter() *Adapter {
	return &Adapter{Path: h.bin, ParentEnv: []string{"PATH=/usr/bin:/bin", "LANG=C", "OPENCODE_CONFIG_DIR=/home/user/.config/opencode"}}
}

func (h *harness) request(prompt []byte) runner.Request {
	h.t.Helper()
	pp := filepath.Join(h.stage, "prompt.md")
	if err := os.WriteFile(pp, prompt, 0o644); err != nil {
		h.t.Fatal(err)
	}
	return runner.Request{
		Role: "reviewer", Backend: runner.Backend{Name: "local"}, Model: "qwen3:32b",
		Workdir: h.worktree, StageDir: h.stage, PromptPath: pp,
	}
}

func (h *harness) read(name string) string {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.rec, name))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

func runCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func wantClass(t *testing.T, err error, class runner.ErrClass) {
	t.Helper()
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != class {
		t.Fatalf("error = %v, want runner.Error class %q", err, class)
	}
}

func TestFinalMessageUsageAndSession(t *testing.T) {
	h := newHarness(t, "ok", 0, "")
	res, err := h.adapter().Run(runCtx(t), h.request([]byte("hello")))
	if err != nil {
		t.Fatal(err)
	}
	if res.Final != "FINAL-ANSWER-OK" || res.Incomplete || res.ErrClass != runner.ErrNone {
		t.Errorf("result = %+v", res)
	}
	if res.Usage == nil || res.Usage.InputTokens != 5566 || res.Usage.OutputTokens != 7 || res.Usage.TotalTokens != 5573 {
		t.Errorf("usage = %+v", res.Usage)
	}
	if res.SessionID != "ses_eca47694cffe13Q490oqcgoNGj" || len(res.Events) != 3 {
		t.Errorf("session %q, %d events", res.SessionID, len(res.Events))
	}
}

func TestUsageIsSummedAcrossSteps(t *testing.T) {
	h := newHarness(t, "tools-ask-rejected-noauto", 0, "")
	res, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
	if err != nil {
		t.Fatal(err)
	}
	// Each step_finish carries its own tokens; the run total is the sum.
	var sum int64
	for _, ev := range res.Events {
		if ev.Type == "step_finish" {
			sum += int64(strings.Count(string(ev.Raw), `"output":7`)) * 7
		}
	}
	if res.Usage == nil || res.Usage.OutputTokens != sum || sum < 14 {
		t.Errorf("usage = %+v, summed output = %d", res.Usage, sum)
	}
}

func TestErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		exit    int
		class   runner.ErrClass
	}{
		{"error-429", 1, runner.ErrRateLimit},
		{"error-500", 1, runner.ErrCrash},
		{"error-connection-refused", 1, runner.ErrUnreachable},
		{"error-socket-closed", 1, runner.ErrUnreachable},
		{"", 3, runner.ErrCrash},                     // non-zero exit, no events, no final message
		{"timeout-hang-empty", 0, runner.ErrTimeout}, // zero events
	} {
		t.Run(tc.fixture+"/"+strconv.Itoa(tc.exit), func(t *testing.T) {
			h := newHarness(t, tc.fixture, tc.exit, "echo boom >&2")
			res, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
			wantClass(t, err, tc.class)
			if res.ErrClass != tc.class {
				t.Errorf("Result.ErrClass = %q", res.ErrClass)
			}
		})
	}
}

func TestCrashNonZeroExitKeepsStderr(t *testing.T) {
	h := newHarness(t, "", 2, "echo kaboom >&2")
	_, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
	wantClass(t, err, runner.ErrCrash)
	if !strings.Contains(err.Error(), "kaboom") {
		t.Errorf("stderr missing from %v", err)
	}
}

func TestNonZeroExitWithFinalMessageIsStillACrash(t *testing.T) {
	h := newHarness(t, "ok", 1, "")
	_, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
	wantClass(t, err, runner.ErrCrash)
}

func TestDeadlineIsTimeoutAndParentCancelIsNot(t *testing.T) {
	h := newHarness(t, "", 0, "exec sleep 30")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := h.adapter().Run(ctx, h.request([]byte("p")))
	wantClass(t, err, runner.ErrTimeout)
	if time.Since(start) > 15*time.Second {
		t.Errorf("deadline not enforced: %v", time.Since(start))
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel2)
	_, err = h.adapter().Run(ctx2, h.request([]byte("p")))
	var re *runner.Error
	if !errors.Is(err, context.Canceled) || errors.As(err, &re) {
		t.Errorf("parent cancel = %v, want bare context.Canceled", err)
	}
}

func TestRejectedAskIsIncompleteNotAnError(t *testing.T) {
	h := newHarness(t, "tools-ask-rejected-noauto", 0, "")
	res, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Incomplete || res.Final != "" || res.ErrClass != runner.ErrNone {
		t.Errorf("result = incomplete %v final %q class %q", res.Incomplete, res.Final, res.ErrClass)
	}
}

func TestPromptIsNeverArgv(t *testing.T) {
	h := newHarness(t, "ok", 0, "")
	prompt := bytes.Repeat([]byte("0123456789abcdef"), 500<<10/16)
	prompt = append(prompt, []byte("\nEND-OF-PROMPT-MARKER\n")...)
	if len(prompt) < 500<<10 {
		t.Fatalf("prompt is only %d bytes", len(prompt))
	}
	req := h.request(prompt)
	req.Message = "short instruction that must not be passed"
	if _, err := h.adapter().Run(runCtx(t), req); err != nil {
		t.Fatal(err)
	}
	argv := h.read("argv")
	if len(argv) >= 1024 {
		t.Errorf("argv is %d bytes", len(argv))
	}
	if strings.Contains(argv, "END-OF-PROMPT") || strings.Contains(argv, "instruction") || strings.Contains(argv, req.PromptPath) {
		t.Errorf("argv carries prompt, message or prompt path: %q", argv)
	}
	if got := h.read("stdin"); got != string(prompt) {
		t.Errorf("stdin has %d bytes, want %d intact", len(got), len(prompt))
	}
	for _, flag := range []string{"run", "--pure", "--format", "json", "--auto", "--agent", "af-reviewer", "--model", "local/qwen3:32b"} {
		if !strings.Contains("\n"+argv, "\n"+flag+"\n") {
			t.Errorf("argv lacks %q: %q", flag, argv)
		}
	}
	if strings.Contains(argv, "-f\n") || strings.Contains(argv, "--session") {
		t.Errorf("unexpected flag in %q", argv)
	}
}

func TestSessionContinuation(t *testing.T) {
	h := newHarness(t, "session-continue", 0, "")
	req := h.request([]byte("correction"))
	req.SessionID = "ses_abc"
	res, err := h.adapter().Run(runCtx(t), req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.read("argv"), "--session\nses_abc\n") {
		t.Errorf("argv = %q", h.read("argv"))
	}
	if res.Final != "SECOND-ANSWER-AFTER-CORRECTION" {
		t.Errorf("final = %q", res.Final)
	}
}

func TestWorkingDirectoryIsTheWorktree(t *testing.T) {
	h := newHarness(t, "ok", 0, "")
	if _, err := h.adapter().Run(runCtx(t), h.request([]byte("p"))); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(h.worktree)
	if got := strings.TrimSpace(h.read("pwd")); got != want {
		t.Errorf("cwd = %q, want %q", got, want)
	}
}

func TestChildEnvIsIsolated(t *testing.T) {
	h := newHarness(t, "ok", 0, "")
	if _, err := h.adapter().Run(runCtx(t), h.request([]byte("p"))); err != nil {
		t.Fatal(err)
	}
	env := h.read("env")
	if !strings.Contains(env, "XDG_CONFIG_HOME="+filepath.Join(h.stage, "xdg")+"\n") ||
		!strings.Contains(env, "HOME="+filepath.Join(h.stage, "home")+"\n") {
		t.Errorf("stage isolation env missing:\n%s", env)
	}
	if strings.Contains(env, "OPENCODE_CONFIG_DIR") {
		t.Errorf("parent OPENCODE_CONFIG_DIR leaked:\n%s", env)
	}
}

func TestEventsAreLoggedAndStreamed(t *testing.T) {
	h := newHarness(t, "ok", 0, "")
	req := h.request([]byte("p"))
	var got []string
	req.OnEvent = func(e runner.Event) { got = append(got, e.Type+":"+e.Text) }
	if _, err := h.adapter().Run(runCtx(t), req); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "step_start:,text:FINAL-ANSWER-OK,step_finish:" {
		t.Errorf("streamed events = %v", got)
	}
	want, _ := os.ReadFile(filepath.Join("testdata", "events", "ok.jsonl"))
	logged, err := os.ReadFile(filepath.Join(h.stage, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(logged) != string(want) {
		t.Errorf("events.jsonl differs from the raw stream:\n%s", logged)
	}
	// A second run in the same stage (SO2 follow-up) appends.
	if _, err := h.adapter().Run(runCtx(t), req); err != nil {
		t.Fatal(err)
	}
	logged, _ = os.ReadFile(filepath.Join(h.stage, "events.jsonl"))
	if string(logged) != string(want)+string(want) {
		t.Errorf("second run did not append")
	}
}

func TestRequiredRequestFieldsAndMissingBinary(t *testing.T) {
	h := newHarness(t, "ok", 0, "")
	req := h.request([]byte("p"))
	req.PromptPath = ""
	if _, err := h.adapter().Run(runCtx(t), req); err == nil {
		t.Error("empty PromptPath accepted")
	}
	req = h.request([]byte("p"))
	a := &Adapter{Path: filepath.Join(h.stage, "nope")}
	_, err := a.Run(runCtx(t), req)
	wantClass(t, err, runner.ErrCrash)
}

func TestMissingHostlessCLITriggersBackendFailover(t *testing.T) {
	h := newHarness(t, "ok", 0, "")
	for _, apiType := range []string{KiloAPIType, BuiltinProvider} {
		t.Run(apiType, func(t *testing.T) {
			req := h.request([]byte("hello"))
			req.Backend = runner.Backend{Name: "local-cli", APIType: apiType, CLIPath: filepath.Join(h.stage, "missing")}
			result, err := h.adapter().Run(runCtx(t), req)
			wantClass(t, err, runner.ErrUnreachable)
			if result.ErrClass != runner.ErrUnreachable {
				t.Fatalf("result.ErrClass = %q, want unreachable", result.ErrClass)
			}
			req.Backend.CLIPath = h.bin
			if _, err := h.adapter().Run(runCtx(t), req); err != nil {
				t.Fatalf("restored CLI: %v", err)
			}
		})
	}
}

func TestMissingCLIOutsideHostlessProvidersRemainsCrash(t *testing.T) {
	h := newHarness(t, "", 0, "")
	for _, backend := range []runner.Backend{
		{Name: "configured-host", APIType: KiloAPIType, Host: "http://localhost"},
		{Name: "other-api", APIType: "openai-compatible"},
	} {
		t.Run(backend.Name, func(t *testing.T) {
			req := h.request([]byte("hello"))
			req.Backend = backend
			req.Backend.CLIPath = filepath.Join(h.stage, "missing")
			_, err := h.adapter().Run(runCtx(t), req)
			wantClass(t, err, runner.ErrCrash)
		})
	}
}

func TestVersion(t *testing.T) {
	h := newHarness(t, "", 0, "")
	v, err := h.adapter().Version(runCtx(t))
	if err != nil || v != "1.18.19" {
		t.Errorf("Version = %q, %v", v, err)
	}
	for out, ok := range map[string]bool{
		"1.18.19\n": true, "opencode v2.0.1-beta.3\n": true, "\n\n0.9.0": true,
		"": false, "command not found": false, "opencode version\n": false,
	} {
		got, err := parseVersion(out)
		if (err == nil) != ok {
			t.Errorf("parseVersion(%q) = %q, %v", out, got, err)
		}
	}
	if _, err := (&Adapter{Path: filepath.Join(h.stage, "missing")}).Version(runCtx(t)); err == nil {
		t.Error("missing binary accepted")
	}
	bad := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho garbage out\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Adapter{Path: bad}).Version(runCtx(t)); err == nil {
		t.Error("garbage version output accepted")
	}
}

func TestNoFileAttachFlag(t *testing.T) {
	// Documents S1: "-f" truncates prompts at about 50 KB, so the prompt goes
	// on stdin and the adapter never emits an attach flag.
	argv := Argv("/bin/opencode", runner.Request{Role: "worker", Backend: runner.Backend{Name: "b"}, Model: "m", PromptPath: "/x/prompt.md"})
	for _, a := range argv {
		if a == "-f" || a == "--file" || a == "--attach" || strings.HasSuffix(a, "prompt.md") {
			t.Errorf("argv contains %q", a)
		}
	}
}

// A changed opencode_path applies to the next run and the next probe without
// rebuilding the adapter.
func TestPathFuncIsReadAtUseTime(t *testing.T) {
	first := newHarness(t, "", 0, "echo '{\"type\":\"text\",\"part\":{\"text\":\"x\"}}'")
	second := newHarness(t, "", 0, "echo '{\"type\":\"text\",\"part\":{\"text\":\"x\"}}'")
	use := first.bin
	a := &Adapter{PathFunc: func() string { return use }, ParentEnv: []string{"PATH=/usr/bin:/bin", "LANG=C"}}

	_, _ = a.Run(runCtx(t), second.request([]byte("p")))
	if _, err := os.Stat(filepath.Join(second.rec, "argv")); err == nil {
		t.Fatal("second binary ran before the path moved to it")
	}
	use = second.bin
	_, _ = a.Run(runCtx(t), second.request([]byte("p")))
	if _, err := os.Stat(filepath.Join(second.rec, "argv")); err != nil {
		t.Fatalf("second binary did not run after the path moved: %v", err)
	}
	use = filepath.Join(t.TempDir(), "missing")
	if _, err := a.Version(runCtx(t)); err == nil {
		t.Fatal("Version used a stale path")
	}
}

func TestFullContextWindowIsItsOwnClass(t *testing.T) {
	h := newHarness(t, "context-full", 0, "")
	res, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrContext || res.ErrClass != runner.ErrContext {
		t.Fatalf("err = %v, class %q, want context_full", err, res.ErrClass)
	}
	if !strings.Contains(re.Msg, "16384") {
		t.Errorf("message %q should name the window size", re.Msg)
	}
}

func TestKiloModelsKeepTheirProviderPrefix(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "kilo")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'kilo/a/b:free\\nkilo/c/d:free\\nother/x\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{ParentEnv: []string{"PATH=/usr/bin:/bin", "LANG=C"}}
	got, err := a.BuiltinModelsForPath(runCtx(t), KiloAPIType, bin)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"kilo/a/b:free", "kilo/c/d:free"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("kilo models = %v, want %v", got, want)
	}
}

func TestKiloArgvUsesKiloModelAndNoStandalone(t *testing.T) {
	req := runner.Request{Role: "worker", Backend: runner.Backend{Name: "kilo", APIType: KiloAPIType}, Model: "kilo/liquid/lfm-3-1.7b:free"}
	got := strings.Join(ArgvFor("/bin/kilo", req, 7), " ")
	for _, want := range []string{"/bin/kilo run --pure ", "--format json", "--auto", "--model kilo/liquid/lfm-3-1.7b:free"} {
		if !strings.Contains(got, want) {
			t.Errorf("kilo argv = %q, want %q", got, want)
		}
	}
	for _, bad := range []string{"--standalone", "--agent"} {
		if strings.Contains(got, bad) {
			t.Errorf("kilo argv = %q must not contain %q", got, bad)
		}
	}
}

// opencode 2.x: no --pure (the env backup stays), --standalone keeps the
// server inside the stage instead of the host's background service.
func TestArgvForOpencode2(t *testing.T) {
	req := runner.Request{Role: "worker", Backend: runner.Backend{Name: "local"}, Model: "m"}
	v1 := strings.Join(ArgvFor("/bin/oc", req, 1), " ")
	v2 := strings.Join(ArgvFor("/bin/oc", req, 2), " ")
	if !strings.HasPrefix(v1, "/bin/oc run --pure ") || strings.Contains(v1, "--standalone") {
		t.Errorf("1.x argv = %q", v1)
	}
	if !strings.HasPrefix(v2, "/bin/oc run --standalone ") || strings.Contains(v2, "--pure") {
		t.Errorf("2.x argv = %q", v2)
	}
	if strings.Join(Argv("/bin/oc", req), " ") != v1 {
		t.Error("Argv must stay the 1.x form")
	}
}

func TestCredentialRejectedOnStderr(t *testing.T) {
	h := newHarness(t, "", 1, "echo 'Incorrect API key provided: synthetic-secret' >&2")
	res, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
	wantClass(t, err, runner.ErrCredentialRejected)
	if res.ErrClass != runner.ErrCredentialRejected || strings.Contains(err.Error(), "synthetic-secret") {
		t.Fatal("unsafe stderr credential failure")
	}
}

func TestCredentialStderrRequiresAnUnambiguousProviderDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		name, fixture, diagnostic string
		class                     runner.ErrClass
	}{
		{"provider-401", "", "ProviderAuthError: 401 Unauthorized", runner.ErrCredentialRejected},
		{"provider-invalid-key", "", "Incorrect API key provided: TEST_TOKEN", runner.ErrCredentialRejected},
		{"masked-with-advice", "", "Invalid api key provided: TEST_TOKEN****. Please check your settings.", runner.ErrCrash},
		{"file-key-with-link", "", "Invalid api key: TEST_TOKEN (see https://example.invalid/help)", runner.ErrCrash},
		{"truncated-auth-prefix-lost", "", "Invalid api key provided: " + strings.Repeat(" ", stderrTail) + "TEST_TOKEN****. Please check your settings.", runner.ErrCrash},
		{"quoted-command", "", "command failed: grep 'incorrect api key' TEST_TOKEN", runner.ErrCrash},
		{"bare-401", "", "401 Unauthorized", runner.ErrCrash},
		{"prompt", "", "prompt: summarize '401 unauthorized' TEST_TOKEN", runner.ErrCrash},
		{"multi-line", "", "command output TEST_TOKEN\nIncorrect API key provided: TEST_TOKEN", runner.ErrCrash},
		{"truncated-prefix", "", "command output " + strings.Repeat(" ", stderrTail) + "Incorrect API key provided: TEST_TOKEN", runner.ErrCrash},
		{"after-output", "ok", "Incorrect API key provided: TEST_TOKEN", runner.ErrCrash},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.fixture, 1, "cat >&2 <<'DIAGNOSTIC'\n"+tc.diagnostic+"\nDIAGNOSTIC")
			_, err := h.adapter().Run(runCtx(t), h.request([]byte("p")))
			wantClass(t, err, tc.class)
			if strings.Contains(err.Error(), "TEST_TOKEN") {
				t.Fatal("ambiguous diagnostic was not redacted")
			}
		})
	}
}

func TestTypedProviderStatusSanitizesOpaqueDetails(t *testing.T) {
	const marker = "opaque-fixture-detail"
	for _, event := range []string{
		`{"type":"error","error":{"status":401,"message":"opaque-fixture-detail"}}`,
		`{"type":"error","error":{"data":{"statusCode":401,"message":"opaque-fixture-detail"}}}`,
		`{"type":"error","error":{"status":401,"message":{"detail":"opaque-fixture-detail"}}}`,
		`{"type":"error","error":{"status":401,"data":"opaque-fixture-detail"}}`,
	} {
		h := newHarness(t, "", 1, "echo '"+event+"'")
		req := h.request([]byte("fixture"))
		check := func(ev runner.Event) {
			t.Helper()
			if ev.Type != "error" || ev.Text != "backend credential rejected" || strings.Contains(string(ev.Raw), marker) {
				t.Fatal("provider error event was not sanitized")
			}
		}
		var calls int
		req.OnEvent = func(ev runner.Event) { calls++; check(ev) }
		res, err := h.adapter().Run(runCtx(t), req)
		wantClass(t, err, runner.ErrCredentialRejected)
		log, readErr := os.ReadFile(filepath.Join(h.stage, "events.jsonl"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if calls != 1 || len(res.Events) != 1 || res.ErrClass != runner.ErrCredentialRejected || strings.Contains(err.Error()+res.Final+string(log), marker) {
			t.Fatal("unexpected result, callback count or persisted diagnostic")
		}
		check(res.Events[0])
	}
}
