// Package openaiapi is the runner for backends of api type openai_compatible:
// it talks to the host's chat-completions endpoint directly, with tool calls,
// and runs no agent program. The agent loop, the file tools and the error
// classes live here; shell commands go through the sandbox hook the
// composition root supplies. The API key is read from the request and sent
// only to the backend's host; it never enters the sandbox or a log.
package openaiapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// APIType is the backend api type this runner serves.
const APIType = "openai_compatible"

// OllamaAPIType is the other api type this runner serves: Ollama answers the same
// chat-completions calls at <host>/v1 and needs no key.
const OllamaAPIType = "ollama"

// DefaultMaxTurns bounds the model calls of one run.
const DefaultMaxTurns = 200

const sessionID = "openaiapi-session"

// Adapter is the direct chat-completions runner.Runner.
type Adapter struct {
	// KeyEnv names the request environment variable that carries a backend's
	// API key. A backend with no key is called without Authorization.
	KeyEnv func(backend string) string
	// Prompt returns the role's system prompt and sampling temperature.
	Prompt func(role string) (prompt string, temperature float64, err error)
	// Exec runs a shell command in the stage's sandbox; nil offers no bash tool.
	Exec ExecFunc
	// HTTP is the client used for model calls; nil uses http.DefaultClient.
	HTTP *http.Client
	// MaxTurns bounds the model calls of one run; zero uses DefaultMaxTurns.
	MaxTurns int
}

var _ runner.Runner = (*Adapter)(nil)

// Version reports the built-in client; there is no external program.
func (a *Adapter) Version(ctx context.Context) (string, error) { return "builtin-1", nil }

func (a *Adapter) key(req runner.Request) string {
	if a.KeyEnv == nil {
		return ""
	}
	prefix := a.KeyEnv(req.Backend.Name) + "="
	var key string
	for _, kv := range req.Env {
		if strings.HasPrefix(kv, prefix) {
			key = strings.TrimPrefix(kv, prefix)
		}
	}
	return key
}

type run struct {
	a      *Adapter
	req    runner.Request
	key    string
	events *os.File
	res    runner.Result
	usage  runner.Usage
}

// emit records one event: in the result, in events.jsonl and to OnEvent. Text
// is redacted of the key first.
func (r *run) emit(typ string, v map[string]any) {
	if v == nil {
		v = map[string]any{}
	}
	v["type"] = typ
	raw, _ := json.Marshal(v)
	raw = []byte(redact(string(raw), r.key))
	text, _ := v["text"].(string)
	ev := runner.Event{Type: typ, Text: redact(text, r.key), Raw: raw}
	r.res.Events = append(r.res.Events, ev)
	if r.events != nil {
		_, _ = r.events.Write(append(raw, '\n'))
	}
	if r.req.OnEvent != nil {
		r.req.OnEvent(ev)
	}
}

func sessionPath(stageDir string) string { return filepath.Join(stageDir, "session.json") }

// Run executes one model call: it sends the role prompt and the prompt file,
// executes the tool calls the model makes, and returns its final answer.
func (a *Adapter) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	var res runner.Result
	if req.PromptPath == "" || req.StageDir == "" || req.Workdir == "" || req.Role == "" {
		return res, errors.New("openaiapi: Role, Workdir, StageDir and PromptPath are required")
	}
	prompt, err := os.ReadFile(req.PromptPath)
	if err != nil {
		return res, errors.New("openaiapi: read prompt: " + err.Error())
	}
	system, temp := "", 0.2
	if a.Prompt != nil {
		if system, temp, err = a.Prompt(req.Role); err != nil {
			return res, &runner.Error{Class: runner.ErrCrash, Msg: err.Error(), Cause: err}
		}
	}
	events, err := os.OpenFile(filepath.Join(req.StageDir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return res, errors.New("openaiapi: events log: " + err.Error())
	}
	defer events.Close()
	r := &run{a: a, req: req, key: a.key(req), events: events}

	var msgs []message
	if req.SessionID != "" {
		if b, err := os.ReadFile(sessionPath(req.StageDir)); err == nil {
			_ = json.Unmarshal(b, &msgs)
		}
	}
	if len(msgs) == 0 {
		msgs = append(msgs, message{Role: "system", Content: str(system)})
	}
	msgs = append(msgs, message{Role: "user", Content: str(string(prompt))})

	out, err := r.loop(ctx, &msgs, temp)
	r.res.SessionID = sessionID
	if b, merr := json.Marshal(msgs); merr == nil {
		_ = os.WriteFile(sessionPath(req.StageDir), b, 0o600)
	}
	if r.usage.TotalTokens > 0 {
		u := r.usage
		r.res.Usage = &u
	}
	r.res.Final = out
	if err != nil {
		var re *runner.Error
		if errors.As(err, &re) {
			r.res.ErrClass = re.Class
			r.emit("error", map[string]any{"text": re.Error()})
		}
		return r.res, err
	}
	if out == "" {
		r.res.Incomplete = true
	}
	return r.res, nil
}

// loop calls the model until it answers without tool calls.
func (r *run) loop(ctx context.Context, msgs *[]message, temp float64) (string, error) {
	max := r.a.MaxTurns
	if max <= 0 {
		max = DefaultMaxTurns
	}
	base := strings.TrimRight(r.req.Backend.Host, "/")
	if r.req.Backend.APIType == OllamaAPIType {
		base += "/v1"
	}
	url := base
	if !strings.HasSuffix(base, "/chat/completions") {
		url += "/chat/completions"
	}
	tools := r.a.toolsFor(r.req.Role)
	for turn := 0; turn < max; turn++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		r.emit("step_start", nil)
		resp, err := r.a.complete(ctx, url, r.key, chatRequest{
			Model: r.req.Model, Messages: *msgs, Tools: tools, Temperature: temp, TopP: 0.9,
		})
		if err != nil {
			return "", err
		}
		r.usage.InputTokens += resp.Usage.PromptTokens
		r.usage.OutputTokens += resp.Usage.CompletionTokens
		r.usage.TotalTokens += resp.Usage.TotalTokens
		ch := resp.Choices[0]
		content := ""
		if ch.Message.Content != nil {
			content = *ch.Message.Content
		}
		if ch.Message.ReasoningContent != "" {
			r.emit("reasoning", map[string]any{"text": ch.Message.ReasoningContent})
		}
		if content != "" {
			r.emit("text", map[string]any{"text": content})
		}
		r.emit("step_finish", map[string]any{"reason": ch.FinishReason, "tokens": resp.Usage.TotalTokens})
		if ch.FinishReason == "length" {
			return "", &runner.Error{Class: runner.ErrContext, Tokens: resp.Usage.TotalTokens,
				Msg: "the reply was cut off at the length limit (finish reason length)"}
		}
		asst := message{Role: "assistant", ToolCalls: ch.Message.ToolCalls, ReasoningContent: ch.Message.ReasoningContent}
		if content != "" || len(ch.Message.ToolCalls) == 0 {
			asst.Content = str(content)
		}
		*msgs = append(*msgs, asst)
		if len(ch.Message.ToolCalls) == 0 {
			return content, nil
		}
		for _, tc := range ch.Message.ToolCalls {
			r.emit("tool_use", map[string]any{"tool": tc.Function.Name, "text": tc.Function.Arguments})
			result := r.a.runTool(ctx, r.req, tc.Function.Name, tc.Function.Arguments)
			if err := ctx.Err(); err != nil {
				return "", err
			}
			r.emit("tool_result", map[string]any{"tool": tc.Function.Name, "text": clip(result)})
			*msgs = append(*msgs, message{Role: "tool", ToolCallID: tc.ID, Content: str(result)})
		}
	}
	return "", &runner.Error{Class: runner.ErrTimeout, Msg: "turn limit reached without a final answer"}
}
