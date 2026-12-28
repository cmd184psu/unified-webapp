package openaiapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

const testKey = "sk-test-SECRET-123"

// script is a stand-in for the model host: it answers each chat-completions
// call with the next canned reply and records what it was sent.
type script struct {
	mu      sync.Mutex
	replies []reply
	reqs    []map[string]any
	auth    []string
	paths   []string
}

type reply struct {
	status int
	body   string
}

func text(content, finish string) reply {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": finish,
		"message": map[string]any{"role": "assistant", "content": content}}},
		"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}})
	return reply{200, string(b)}
}

func toolCall(id, name, args string) reply {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": "tool_calls",
		"message": map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{
			"id": id, "type": "function", "function": map[string]any{"name": name, "arguments": args}}}}}},
		"usage": map[string]any{"prompt_tokens": 20, "completion_tokens": 7, "total_tokens": 27}})
	return reply{200, string(b)}
}

func (s *script) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(body, &m)
	s.mu.Lock()
	s.reqs = append(s.reqs, m)
	s.auth = append(s.auth, r.Header.Get("Authorization"))
	s.paths = append(s.paths, r.URL.Path)
	var rp reply
	if len(s.replies) > 0 {
		rp, s.replies = s.replies[0], s.replies[1:]
	} else {
		rp = text("(script exhausted)", "stop")
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rp.status)
	_, _ = w.Write([]byte(rp.body))
}

type fixture struct {
	t      *testing.T
	srv    *httptest.Server
	s      *script
	wt     string
	stage  string
	a      *Adapter
	events []runner.Event
}

func newFixture(t *testing.T, replies ...reply) *fixture {
	t.Helper()
	s := &script{replies: replies}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	f := &fixture{t: t, srv: srv, s: s, wt: filepath.Join(dir, "wt"), stage: filepath.Join(dir, "stage")}
	for _, d := range []string{f.wt, f.stage} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.a = &Adapter{
		KeyEnv:   func(b string) string { return "AGENTFLOW_KEY_" + strings.ToUpper(b) },
		Prompt:   func(role string) (string, float64, error) { return "ROLE PROMPT " + role, 0.2, nil },
		MaxTurns: 6,
	}
	return f
}

func (f *fixture) req(role, prompt string) runner.Request {
	f.t.Helper()
	pp := filepath.Join(f.stage, "prompt.md")
	if err := os.WriteFile(pp, []byte(prompt), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return runner.Request{
		Role: role, Model: "Beam-test", Workdir: f.wt, StageDir: f.stage, PromptPath: pp,
		Backend: runner.Backend{Name: "reflection2", Host: f.srv.URL + "/openai/v1", APIType: "openai_compatible"},
		Env:     []string{"AGENTFLOW_KEY_REFLECTION2=" + testKey},
		OnEvent: func(e runner.Event) { f.events = append(f.events, e) },
	}
}

func (f *fixture) write(rel, content string) {
	f.t.Helper()
	p := filepath.Join(f.wt, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// toolMessages returns the contents of the tool-result messages in request i.
func (f *fixture) toolMessages(i int) []string {
	var out []string
	msgs, _ := f.s.reqs[i]["messages"].([]any)
	for _, m := range msgs {
		mm := m.(map[string]any)
		if mm["role"] == "tool" {
			out = append(out, mm["content"].(string))
		}
	}
	return out
}

func toolNames(req map[string]any) []string {
	var names []string
	ts, _ := req["tools"].([]any)
	for _, t := range ts {
		fn := t.(map[string]any)["function"].(map[string]any)
		names = append(names, fn["name"].(string))
	}
	return names
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestRunReturnsTheModelsAnswer(t *testing.T) {
	f := newFixture(t, text("VERDICT: approve", "stop"))
	res, err := f.a.Run(context.Background(), f.req("reviewer", "judge this"))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Final != "VERDICT: approve" {
		t.Errorf("Final = %q", res.Final)
	}
	if res.Usage == nil || res.Usage.TotalTokens != 15 || res.Usage.InputTokens != 10 || res.Usage.OutputTokens != 5 {
		t.Errorf("Usage = %+v", res.Usage)
	}
	if got := f.s.paths[0]; got != "/openai/v1/chat/completions" {
		t.Errorf("path = %q", got)
	}
	if got := f.s.auth[0]; got != "Bearer "+testKey {
		t.Errorf("Authorization = %q", got)
	}
	r := f.s.reqs[0]
	if r["model"] != "Beam-test" {
		t.Errorf("model = %v", r["model"])
	}
	msgs := r["messages"].([]any)
	if msgs[0].(map[string]any)["role"] != "system" || !strings.Contains(msgs[0].(map[string]any)["content"].(string), "ROLE PROMPT reviewer") {
		t.Errorf("first message is not the role prompt: %v", msgs[0])
	}
	if !strings.Contains(msgs[0].(map[string]any)["content"].(string), "start in the project's folder") {
		t.Errorf("the model is not told where it is: %v", msgs[0])
	}
	if msgs[1].(map[string]any)["content"] != "judge this" {
		t.Errorf("second message is not the prompt file: %v", msgs[1])
	}
	if len(f.events) == 0 {
		t.Error("no events reached OnEvent")
	}
	log, err := os.ReadFile(filepath.Join(f.stage, "events.jsonl"))
	if err != nil || len(log) == 0 {
		t.Errorf("events.jsonl: %v (%d bytes)", err, len(log))
	}
}

func TestKeyNeverReachesEventsOrResult(t *testing.T) {
	f := newFixture(t, text("echo "+testKey, "stop"))
	res, err := f.a.Run(context.Background(), f.req("reviewer", "p"))
	if err != nil {
		t.Fatal(err)
	}
	log, _ := os.ReadFile(filepath.Join(f.stage, "events.jsonl"))
	if strings.Contains(string(log), testKey) {
		t.Error("API key in events.jsonl")
	}
	for _, e := range res.Events {
		if strings.Contains(e.Text, testKey) || strings.Contains(string(e.Raw), testKey) {
			t.Error("API key in an event")
		}
	}
}

func TestToolCallResultsGoBackToTheModel(t *testing.T) {
	f := newFixture(t,
		toolCall("c1", "read", `{"path":"notes.txt"}`),
		text("done", "stop"))
	f.write("notes.txt", "hello from the worktree")
	res, err := f.a.Run(context.Background(), f.req("reviewer", "p"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Final != "done" {
		t.Errorf("Final = %q", res.Final)
	}
	if len(f.s.reqs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(f.s.reqs))
	}
	got := f.toolMessages(1)
	if len(got) != 1 || !strings.Contains(got[0], "hello from the worktree") {
		t.Errorf("tool result = %q", got)
	}
	if res.Usage.TotalTokens != 27+15 {
		t.Errorf("usage not summed over turns: %+v", res.Usage)
	}
}

func TestReadOnlyRolesGetNoWriteTools(t *testing.T) {
	for _, role := range []string{"reviewer", "planner", "architect", "critic", "compiler", "coordinator"} {
		f := newFixture(t, text("ok", "stop"))
		if _, err := f.a.Run(context.Background(), f.req(role, "p")); err != nil {
			t.Fatal(err)
		}
		names := toolNames(f.s.reqs[0])
		if has(names, "write") || has(names, "edit") {
			t.Errorf("role %s is offered %v", role, names)
		}
		if !has(names, "read") {
			t.Errorf("role %s cannot read: %v", role, names)
		}
	}
}

func TestReadOnlyRoleCannotWriteEvenIfItAsks(t *testing.T) {
	f := newFixture(t,
		toolCall("c1", "write", `{"path":"x.txt","content":"pwned"}`),
		text("ok", "stop"))
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.wt, "x.txt")); err == nil {
		t.Fatal("a read-only role wrote a file")
	}
}

func TestWorkerCanWriteAndEdit(t *testing.T) {
	f := newFixture(t,
		toolCall("c1", "write", `{"path":"sub/a.txt","content":"one two three"}`),
		toolCall("c2", "edit", `{"path":"sub/a.txt","old":"two","new":"2"}`),
		text("done", "stop"))
	f.a.Exec = func(context.Context, runner.Request, string) (string, int, error) { return "", 0, nil }
	if _, err := f.a.Run(context.Background(), f.req("worker", "p")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(f.wt, "sub", "a.txt"))
	if err != nil || string(b) != "one 2 three" {
		t.Fatalf("file = %q, %v", b, err)
	}
	names := toolNames(f.s.reqs[0])
	for _, want := range []string{"read", "list", "grep", "glob", "write", "edit", "bash"} {
		if !has(names, want) {
			t.Errorf("worker lacks tool %s: %v", want, names)
		}
	}
}

func TestEditRefusesAmbiguousOrMissingText(t *testing.T) {
	f := newFixture(t,
		toolCall("c1", "edit", `{"path":"a.txt","old":"x","new":"y"}`),
		toolCall("c2", "edit", `{"path":"a.txt","old":"nope","new":"y"}`),
		text("done", "stop"))
	f.write("a.txt", "x and x")
	if _, err := f.a.Run(context.Background(), f.req("worker", "p")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(f.wt, "a.txt"))
	if string(b) != "x and x" {
		t.Errorf("file changed: %q", b)
	}
	if got := f.toolMessages(2); len(got) != 2 || !strings.Contains(got[0], "more than once") || !strings.Contains(got[1], "not found") {
		t.Errorf("edit errors = %q", got)
	}
}

func TestToolsStayInsideTheWorktree(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("OUTSIDE"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t,
		toolCall("c1", "read", `{"path":"../../etc/passwd"}`),
		toolCall("c2", "read", `{"path":"`+filepath.Join(outside, "secret.txt")+`"}`),
		toolCall("c3", "read", `{"path":"link/secret.txt"}`),
		toolCall("c4", "write", `{"path":"../escape.txt","content":"x"}`),
		text("done", "stop"))
	if err := os.Symlink(outside, filepath.Join(f.wt, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Run(context.Background(), f.req("worker", "p")); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		for _, m := range f.toolMessages(i) {
			if strings.Contains(m, "OUTSIDE") || strings.Contains(m, "root:") {
				t.Errorf("a path outside the worktree was read: %q", m)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.wt), "escape.txt")); err == nil {
		t.Error("a write escaped the worktree")
	}
	last := f.toolMessages(4)
	if len(last) != 4 {
		t.Fatalf("tool results = %d, want 4", len(last))
	}
	for _, m := range last {
		if !strings.Contains(m, "outside the worktree") {
			t.Errorf("refusal not explained: %q", m)
		}
	}
}

func TestToolsRefuseDotenvFiles(t *testing.T) {
	f := newFixture(t, toolCall("c1", "read", `{"path":".env"}`), toolCall("c2", "read", `{"path":"app.env.local"}`), text("done", "stop"))
	f.write(".env", "TOKEN=hunter2")
	f.write("app.env.local", "TOKEN=hunter3")
	if _, err := f.a.Run(context.Background(), f.req("worker", "p")); err != nil {
		t.Fatal(err)
	}
	for _, m := range f.toolMessages(2) {
		if strings.Contains(m, "hunter") {
			t.Errorf("a dotenv file was read: %q", m)
		}
	}
}

func TestListGrepGlob(t *testing.T) {
	f := newFixture(t,
		toolCall("c1", "list", `{"path":"."}`),
		toolCall("c2", "grep", `{"pattern":"needle"}`),
		toolCall("c3", "glob", `{"pattern":"**/*.go"}`),
		text("done", "stop"))
	f.write("a.txt", "a needle here\nnothing")
	f.write("pkg/b.go", "package b")
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	got := f.toolMessages(3)
	if len(got) != 3 || !strings.Contains(got[0], "a.txt") || !strings.Contains(got[0], "pkg/") ||
		!strings.Contains(got[1], "a.txt:1:") || !strings.Contains(got[2], "pkg/b.go") {
		t.Errorf("results = %q", got)
	}
}

func TestBashRunsThroughTheSandboxHook(t *testing.T) {
	f := newFixture(t, toolCall("c1", "bash", `{"command":"go test ./..."}`), text("done", "stop"))
	var gotCmd string
	var gotRole string
	f.a.Exec = func(ctx context.Context, req runner.Request, command string) (string, int, error) {
		gotCmd, gotRole = command, req.Role
		return "ok  \tpkg\t0.1s", 0, nil
	}
	if _, err := f.a.Run(context.Background(), f.req("worker", "p")); err != nil {
		t.Fatal(err)
	}
	if gotCmd != "go test ./..." || gotRole != "worker" {
		t.Errorf("Exec got %q for %q", gotCmd, gotRole)
	}
	if m := f.toolMessages(1); len(m) != 1 || !strings.Contains(m[0], "ok  \tpkg") || !strings.Contains(m[0], "exit 0") {
		t.Errorf("bash result = %q", m)
	}
}

func TestBashRefusesRemoteAndGitWriteCommands(t *testing.T) {
	f := newFixture(t,
		toolCall("c1", "bash", `{"command":"git commit -am x"}`),
		toolCall("c2", "bash", `{"command":"ssh host id"}`),
		toolCall("c3", "bash", `{"command":"gh pr create"}`),
		toolCall("c4", "bash", `{"command":"git status"}`),
		text("done", "stop"))
	var ran []string
	f.a.Exec = func(ctx context.Context, req runner.Request, command string) (string, int, error) {
		ran = append(ran, command)
		return "", 0, nil
	}
	if _, err := f.a.Run(context.Background(), f.req("worker", "p")); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 1 || ran[0] != "git status" {
		t.Errorf("commands that ran = %q, want only git status", ran)
	}
}

// A model that wants a file searches inside the repository. Searches that start from the disk root
// or the home directory read Documents, Desktop, Music and Photos, and macOS asks the owner to allow
// it for every one of them; the refusal tells the model to search the repository instead.
func TestBashRefusesSearchesOutsideTheRepository(t *testing.T) {
	f := newFixture(t,
		toolCall("c1", "bash", `{"command":"find / -name coord.json"}`),
		toolCall("c2", "bash", `{"command":"find ~ -name '*.go'"}`),
		toolCall("c3", "bash", `{"command":"grep -rn coord /Users/someone"}`),
		toolCall("c4", "bash", `{"command":"rg coord /"}`),
		toolCall("c5", "bash", `{"command":"du -sh $HOME"}`),
		toolCall("c6", "bash", `{"command":"find . -name coord.json"}`),
		toolCall("c7", "bash", `{"command":"grep -rn tmux internal"}`),
		toolCall("c8", "bash", `{"command":"ls /opt/af-work"}`),
		text("done", "stop"))
	f.a.MaxTurns = 20
	var ran []string
	f.a.Exec = func(ctx context.Context, req runner.Request, command string) (string, int, error) {
		ran = append(ran, command)
		return "", 0, nil
	}
	if _, err := f.a.Run(context.Background(), f.req("worker", "p")); err != nil {
		t.Fatal(err)
	}
	want := []string{"find . -name coord.json", "grep -rn tmux internal", "ls /opt/af-work"}
	if strings.Join(ran, "|") != strings.Join(want, "|") {
		t.Errorf("commands that ran = %q, want %q", ran, want)
	}
	if why := denyCommand("find / -name x"); !strings.Contains(why, "find .") {
		t.Errorf("the refusal must tell the model to search inside the repository, got %q", why)
	}
}

func TestReadOnlyRolesHaveNoBashWithoutSandboxHook(t *testing.T) {
	f := newFixture(t, text("ok", "stop"))
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	if has(toolNames(f.s.reqs[0]), "bash") {
		t.Error("bash offered with no Exec hook")
	}
}

func TestErrorClasses(t *testing.T) {
	cases := []struct {
		name  string
		reply reply
		want  runner.ErrClass
		msg   string
	}{
		{"rate limit", reply{429, `{"error":{"message":"Your organization has used its daily output token allowance of 1000000 tokens. It renews at 00:00 UTC (2026-12-17T00:00:00Z)."}}`}, runner.ErrRateLimit, "daily output token allowance"},
		{"payment", reply{402, `{"error":{"message":"payment required"}}`}, runner.ErrRateLimit, "payment required"},
		{"credential", reply{401, `{"error":{"message":"bad key"}}`}, runner.ErrCredentialRejected, ""},
		{"forbidden", reply{403, `{"error":{"message":"nope"}}`}, runner.ErrCredentialRejected, ""},
		{"server", reply{503, `upstream down`}, runner.ErrUnreachable, "upstream down"},
		{"bad request", reply{400, `{"error":{"message":"unknown model"}}`}, runner.ErrCrash, "unknown model"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, c.reply)
			res, err := f.a.Run(context.Background(), f.req("reviewer", "p"))
			var re *runner.Error
			if !errors.As(err, &re) || re.Class != c.want {
				t.Fatalf("err = %v, want class %s", err, c.want)
			}
			if res.ErrClass != c.want {
				t.Errorf("Result.ErrClass = %q", res.ErrClass)
			}
			if c.msg != "" && !strings.Contains(re.Error(), c.msg) {
				t.Errorf("error %q does not carry %q", re.Error(), c.msg)
			}
			if strings.Contains(re.Error(), testKey) {
				t.Error("error carries the key")
			}
		})
	}
}

// A model that thinks in circles until its reply is cut off is asked once for its answer, in the same
// session, so that what it has read and checked is not lost.
func TestACutOffReplyIsAskedForTheAnswerOnce(t *testing.T) {
	f := newFixture(t, toolCall("c1", "list", `{"path":"."}`), text("Now let's consider", "length"), text(`{"verdict":"pass"}`, "stop"))
	res, err := f.a.Run(context.Background(), f.req("reviewer", "p"))
	if err != nil || res.Final != `{"verdict":"pass"}` {
		t.Fatalf("Final = %q, err = %v, want the answer", res.Final, err)
	}
	msgs := f.s.reqs[2]["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if last["role"] != "user" || !strings.Contains(last["content"].(string), "cut off") {
		t.Errorf("the last message = %v, want AF asking for the answer", last)
	}
	if got := len(f.toolMessages(2)); got != 1 {
		t.Errorf("%d tool results in the request, want the one from before the cut", got)
	}
}

func TestASecondCutOffReplyEndsTheRun(t *testing.T) {
	f := newFixture(t, text("partial", "length"), text("partial", "length"), text("never asked for", "stop"))
	res, err := f.a.Run(context.Background(), f.req("reviewer", "p"))
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrContext || res.ErrClass != runner.ErrContext {
		t.Fatalf("err = %v, class = %q, want %s", err, res.ErrClass, runner.ErrContext)
	}
	if len(f.s.reqs) != 2 {
		t.Errorf("model calls = %d, want 2", len(f.s.reqs))
	}
}

func TestUnreachableHostIsClassified(t *testing.T) {
	f := newFixture(t)
	req := f.req("reviewer", "p")
	f.srv.Close()
	_, err := f.a.Run(context.Background(), req)
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrUnreachable {
		t.Fatalf("err = %v, want unreachable", err)
	}
}

func TestReasoningOnlyReplyIsIncomplete(t *testing.T) {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": "stop",
		"message": map[string]any{"role": "assistant", "content": nil, "reasoning_content": "thinking..."}}}})
	f := newFixture(t, reply{200, string(b)})
	res, err := f.a.Run(context.Background(), f.req("reviewer", "p"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Incomplete || res.Final != "" {
		t.Errorf("Incomplete=%v Final=%q, want an incomplete run with no answer", res.Incomplete, res.Final)
	}
}

func TestTurnLimitStopsARunawayLoop(t *testing.T) {
	var rs []reply
	for i := 0; i < 20; i++ {
		rs = append(rs, toolCall("c", "list", `{"path":"."}`))
	}
	f := newFixture(t, rs...)
	f.a.MaxTurns = 3
	_, err := f.a.Run(context.Background(), f.req("reviewer", "p"))
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrTimeout {
		t.Fatalf("err = %v, want a timeout-class turn limit", err)
	}
	if len(f.s.reqs) != 3 {
		t.Errorf("model calls = %d, want 3", len(f.s.reqs))
	}
}

func TestCancelledContextIsNotAFailure(t *testing.T) {
	f := newFixture(t, text("x", "stop"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.a.Run(ctx, f.req("reviewer", "p"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestFollowUpContinuesTheSession(t *testing.T) {
	f := newFixture(t, text("first", "stop"), text("second", "stop"))
	res, err := f.a.Run(context.Background(), f.req("reviewer", "question one"))
	if err != nil || res.SessionID == "" {
		t.Fatalf("first run: %v, session %q", err, res.SessionID)
	}
	req := f.req("reviewer", "fix your format")
	req.SessionID = res.SessionID
	if _, err := f.a.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	msgs := f.s.reqs[1]["messages"].([]any)
	var joined string
	for _, m := range msgs {
		if c, ok := m.(map[string]any)["content"].(string); ok {
			joined += c + "\n"
		}
	}
	for _, want := range []string{"question one", "first", "fix your format"} {
		if !strings.Contains(joined, want) {
			t.Errorf("follow-up request lacks %q", want)
		}
	}
}

func TestRequestAsksForTheRolesTemperature(t *testing.T) {
	f := newFixture(t, text("ok", "stop"))
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	if f.s.reqs[0]["temperature"] != 0.2 {
		t.Errorf("temperature = %v", f.s.reqs[0]["temperature"])
	}
}

func TestVersionNamesTheBuiltInClient(t *testing.T) {
	v, err := (&Adapter{}).Version(context.Background())
	if err != nil || v == "" {
		t.Fatalf("Version = %q, %v", v, err)
	}
}

// A reasoning model (Beam) refuses the next request unless each earlier
// assistant message carries back the reasoning_content it returned.
func TestReasoningContentIsSentBackWithTheAssistantMessage(t *testing.T) {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": "tool_calls",
		"message": map[string]any{"role": "assistant", "content": nil, "reasoning_content": "I should list first.",
			"tool_calls": []any{map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "list", "arguments": `{"path":"."}`}}}}}}})
	f := newFixture(t, reply{200, string(b)}, text("done", "stop"))
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, m := range f.s.reqs[1]["messages"].([]any) {
		mm := m.(map[string]any)
		if mm["role"] == "assistant" {
			found = true
			if mm["reasoning_content"] != "I should list first." {
				t.Errorf("assistant message reasoning_content = %v", mm["reasoning_content"])
			}
		}
	}
	if !found {
		t.Error("no assistant message in the follow-up request")
	}
}

func reasoningToolCall(id, name, args, reasoning string) reply {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": "tool_calls",
		"message": map[string]any{"role": "assistant", "content": nil, "reasoning_content": reasoning, "tool_calls": []any{map[string]any{
			"id": id, "type": "function", "function": map[string]any{"name": name, "arguments": args}}}}}},
		"usage": map[string]any{"prompt_tokens": 20, "completion_tokens": 7, "total_tokens": 27}})
	return reply{200, string(b)}
}

// Once reasoning occurred, an earlier assistant message with empty reasoning
// must still carry reasoning_content, as an empty string.
func TestReasoningContentEmptyIsSentBackWhenModelReasoned(t *testing.T) {
	f := newFixture(t,
		reasoningToolCall("c1", "list", `{"path":"."}`, "I should list first."),
		reasoningToolCall("c2", "list", `{"path":"."}`, ""),
		text("done", "stop"))
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	if len(f.s.reqs) != 3 {
		t.Fatalf("model calls = %d, want 3", len(f.s.reqs))
	}
	var assistants []map[string]any
	for _, m := range f.s.reqs[2]["messages"].([]any) {
		mm := m.(map[string]any)
		if mm["role"] == "assistant" {
			assistants = append(assistants, mm)
		}
	}
	if len(assistants) != 2 {
		t.Fatalf("assistant messages in the later request = %d, want 2", len(assistants))
	}
	if got := assistants[0]["reasoning_content"]; got != "I should list first." {
		t.Errorf("first assistant reasoning_content = %v, want %q", got, "I should list first.")
	}
	got, ok := assistants[1]["reasoning_content"]
	if !ok {
		t.Error("second assistant message has no reasoning_content field; an empty one must be sent back after reasoning occurred")
	} else if got != "" {
		t.Errorf("second assistant reasoning_content = %v, want empty string", got)
	}
}

// A model that never reasoned gets no reasoning_content field in any message.
func TestNoReasoningContentWhenModelNeverReasoned(t *testing.T) {
	f := newFixture(t, toolCall("c1", "list", `{"path":"."}`), text("done", "stop"))
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	if len(f.s.reqs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(f.s.reqs))
	}
	for i, req := range f.s.reqs {
		for j, m := range req["messages"].([]any) {
			mm := m.(map[string]any)
			if v, ok := mm["reasoning_content"]; ok {
				t.Errorf("request %d message %d (%v) carries reasoning_content %v, want none", i, j, mm["role"], v)
			}
		}
	}
}

// When the model reasoned, user, system and tool messages still never carry reasoning_content.
func TestReasoningContentAbsentOnNonAssistantMessages(t *testing.T) {
	f := newFixture(t,
		reasoningToolCall("c1", "list", `{"path":"."}`, "thinking..."),
		text("done", "stop"))
	if _, err := f.a.Run(context.Background(), f.req("reviewer", "p")); err != nil {
		t.Fatal(err)
	}
	if len(f.s.reqs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(f.s.reqs))
	}
	roles := map[string]bool{}
	for i, req := range f.s.reqs {
		for _, m := range req["messages"].([]any) {
			mm := m.(map[string]any)
			role, _ := mm["role"].(string)
			roles[role] = true
			if role == "assistant" {
				continue
			}
			if v, ok := mm["reasoning_content"]; ok {
				t.Errorf("request %d %s message carries reasoning_content %v, want none", i, role, v)
			}
		}
	}
	for _, want := range []string{"system", "user", "tool"} {
		if !roles[want] {
			t.Errorf("no %s message was checked", want)
		}
	}
}

// An ollama host is called at <host>/v1 and needs no key.
func TestOllamaBackendUsesTheV1EndpointWithoutAKey(t *testing.T) {
	f := newFixture(t, text("ok", "stop"))
	req := f.req("reviewer", "p")
	req.Backend = runner.Backend{Name: "local", Host: f.srv.URL, APIType: "ollama"}
	req.Env = nil
	if _, err := f.a.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := f.s.paths[0]; got != "/v1/chat/completions" {
		t.Errorf("path = %q, want /v1/chat/completions", got)
	}
	if got := f.s.auth[0]; got != "" {
		t.Errorf("Authorization = %q, want none", got)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// A streamed reply assembles into the same response as the non-streaming body.
func TestCompleteStreamsAndAssembles(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		got = append(got, m)
		if m["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			chunks := []any{
				map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "reasoning_content": "think "}}}},
				map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"reasoning_content": "more"}}}},
				map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Hel"}}}},
				map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "lo"}}}},
				map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": "read", "arguments": `{"pa`}}}}}}},
				map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": `th":"a.txt"}`}}}}}}},
				map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}}},
				map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18}},
			}
			for _, c := range chunks {
				_, _ = io.WriteString(w, "data: "+mustJSON(c)+"\n\n")
				if fl != nil {
					fl.Flush()
				}
			}
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		b, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "tool_calls",
				"message": map[string]any{"role": "assistant", "content": "Hello", "reasoning_content": "think more",
					"tool_calls": []any{map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "read", "arguments": `{"path":"a.txt"}`}}}},
			}},
			"usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18},
		})
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	a := &Adapter{HTTP: srv.Client()}
	url := srv.URL + "/v1/chat/completions"
	streamed, err := a.complete(context.Background(), url, "k", chatRequest{Model: "m", Stream: true})
	if err != nil {
		t.Fatalf("streamed complete: %v", err)
	}
	plain, err := a.complete(context.Background(), url, "k", chatRequest{Model: "m"})
	if err != nil {
		t.Fatalf("plain complete: %v", err)
	}
	if !reflect.DeepEqual(streamed, plain) {
		t.Errorf("streamed response differs from plain:\nstreamed: %s\nplain:    %s", mustJSON(streamed), mustJSON(plain))
	}
	if len(got) != 2 || got[0]["stream"] != true {
		t.Errorf("first request did not ask for streaming: %v", got)
	}
	so, _ := got[0]["stream_options"].(map[string]any)
	if so["include_usage"] != true {
		t.Errorf("stream_options = %v, want include_usage true", got[0]["stream_options"])
	}
	if got[1]["stream"] == true {
		t.Errorf("non-streaming request asked for streaming: %v", got[1])
	}
}

// A stream that stops before [DONE] and before a finish_reason is unreachable.
func TestStreamCutOffIsUnreachable(t *testing.T) {
	payload := "data: " + mustJSON(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "partial"}}}}) + "\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, payload)
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}))
	defer srv.Close()
	a := &Adapter{HTTP: srv.Client()}
	_, err := a.complete(context.Background(), srv.URL+"/v1/chat/completions", "k", chatRequest{Model: "m", Stream: true})
	var re *runner.Error
	if !errors.As(err, &re) || re.Class != runner.ErrUnreachable {
		t.Fatalf("err = %v, want runner.Error unreachable", err)
	}
	if !strings.Contains(re.Error(), fmt.Sprintf("%d bytes", len(payload))) {
		t.Errorf("error %q does not carry the byte count %d", re.Error(), len(payload))
	}
}

// A backend that answers a stream request with HTTP 400 mentioning stream is
// retried once without streaming, and the host is not streamed again.
func TestStreamUnsupportedFallsBack(t *testing.T) {
	var mu sync.Mutex
	streamAttempts, plainAttempts := 0, 0
	var streamFlags []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		mu.Lock()
		streamFlags = append(streamFlags, m["stream"])
		if m["stream"] == true {
			streamAttempts++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"stream is not supported by this backend"}}`)
			return
		}
		plainAttempts++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(text("ok", "stop").body))
	}))
	defer srv.Close()
	a := &Adapter{HTTP: srv.Client()}
	url := srv.URL + "/v1/chat/completions"
	for i := 0; i < 2; i++ {
		resp, err := a.complete(context.Background(), url, "k", chatRequest{Model: "m", Stream: true})
		if err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
		if resp.Choices[0].Message.Content == nil || *resp.Choices[0].Message.Content != "ok" {
			t.Errorf("call %d: bad reply %+v", i+1, resp)
		}
	}
	if streamAttempts != 1 || plainAttempts != 2 {
		t.Errorf("stream attempts = %d, plain attempts = %d, want 1 and 2", streamAttempts, plainAttempts)
	}
	if len(streamFlags) != 3 {
		t.Errorf("requests = %v, want 3", streamFlags)
	}
}

// A backend may be stored with the full endpoint as its host (openrouter was
// entered as .../api/v1/chat/completions); the path is not appended twice.
func TestHostThatAlreadyNamesTheEndpointIsUsedAsIs(t *testing.T) {
	f := newFixture(t, text("ok", "stop"))
	req := f.req("reviewer", "p")
	req.Backend.Host = f.srv.URL + "/api/v1/chat/completions/"
	if _, err := f.a.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := f.s.paths[0]; got != "/api/v1/chat/completions" {
		t.Errorf("path = %q, want /api/v1/chat/completions", got)
	}
}

// TestRunToolReturnsWhenChildHoldsPipe: a command that starts a background child holding stdout open and then exits
// returns its output within the test's deadline, with a pipe note appended.
func TestRunToolReturnsWhenChildHoldsPipe(t *testing.T) {
	f := newFixture(t, toolCall("c1", "bash", `{"command":"/bin/sh -c 'echo hello; sleep 2 &'"}`), text("done", "stop"))
	// Model the sandbox hook: Wait returns ErrWaitDelay when the command
	// exited but a child still holds the output pipe.
	f.a.Exec = func(ctx context.Context, req runner.Request, command string) (string, int, error) {
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
		cmd.WaitDelay = 200 * time.Millisecond
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		switch {
		case err == nil:
			return string(out), 0, nil
		case errors.As(err, &ee):
			return string(out), ee.ExitCode(), nil
		}
		return string(out), 0, err
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.a.Run(context.Background(), f.req("worker", "p"))
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return while a child held the pipe open")
	}
	got := f.toolMessages(1)
	if len(got) != 1 {
		t.Fatalf("tool result = %d event, want 1", len(got))
	}
	if !strings.Contains(got[0], "hello") {
		t.Errorf("result missing output: %q", got[0])
	}
	if !strings.Contains(got[0], "child process kept the pipe open") {
		t.Errorf("pipe note missing: %q", got[0])
	}
}

// A command that takes too long is stopped, and the model hears why and what to do. It then carries on.
func TestACommandIsStoppedAtItsLimit(t *testing.T) {
	f := newFixture(t, toolCall("c1", "bash", `{"command":"go test ./..."}`), text("done", "stop"))
	f.a.Exec = waitUntilStopped
	req := f.req("reviewer", "p")
	req.CommandLimit, req.CommandHint = 20*time.Millisecond, "Run one test."
	res, err := f.a.Run(context.Background(), req)
	if err != nil || res.Final != "done" {
		t.Fatalf("%q, %v", res.Final, err)
	}
	if m := f.toolMessages(1); len(m) != 1 || !strings.Contains(m[0], "stopped after 20ms") || !strings.Contains(m[0], "Run one test.") {
		t.Errorf("the model heard %q", m)
	}
}

func waitUntilStopped(ctx context.Context, _ runner.Request, _ string) (string, int, error) {
	<-ctx.Done()
	return "", -1, ctx.Err()
}
