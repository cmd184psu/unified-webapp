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
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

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
	// Heartbeat is how often a lasting runner state is repeated as a heartbeat
	// event; zero uses DefaultHeartbeat. It never cancels or retries anything.
	Heartbeat time.Duration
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

// DefaultHeartbeat is the interval between heartbeat events of a lasting state.
const DefaultHeartbeat = 30 * time.Second

// deltaBatchInterval is the shortest gap between two delta event writes.
const deltaBatchInterval = time.Second

type run struct {
	a      *Adapter
	req    runner.Request
	key    string
	events *os.File
	res    runner.Result
	usage  runner.Usage

	reasoningSeen bool

	mu               sync.Mutex
	state            string
	stateSince       time.Time
	stateDetail      string
	tokens           int
	pendingReasoning strings.Builder
	pendingText      strings.Builder
	lastDelta        time.Time
	stateCh          chan struct{}
	stopCh           chan struct{}
}

// emit records one event: in the result, in events.jsonl and to OnEvent. Text
// is redacted of the key first.
func (r *run) emit(typ string, v map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emitLocked(typ, v)
}

func (r *run) emitLocked(typ string, v map[string]any) {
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

// setState emits a state event when the state changes. A new state resets the
// heartbeat clock.
func (r *run) setState(state, detail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setStateLocked(state, detail)
}

func (r *run) setStateLocked(state, detail string) {
	if r.state == state {
		r.stateDetail = detail
		return
	}
	r.state = state
	r.stateSince = time.Now()
	r.stateDetail = detail
	r.emitLocked("state", map[string]any{
		"state":  state,
		"since":  r.stateSince.UTC().Format(time.RFC3339),
		"detail": detail,
	})
	select {
	case r.stateCh <- struct{}{}:
	default:
	}
}

func (r *run) clearState() {
	r.mu.Lock()
	r.state = ""
	r.stateDetail = ""
	r.mu.Unlock()
}

// firstByte moves the state to receiving when the first byte of a reply arrives.
func (r *run) firstByte() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != "receiving" {
		r.setStateLocked("receiving", fmt.Sprintf("%d tokens", r.tokens))
	}
}

// addDelta counts an arriving token piece and queues its delta event, writing
// at most one batch per deltaBatchInterval.
func (r *run) addDelta(kind, text string) {
	if text == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == "receiving" {
		r.tokens++
		r.stateDetail = fmt.Sprintf("%d tokens", r.tokens)
	}
	if kind == "reasoning" {
		r.pendingReasoning.WriteString(text)
	} else {
		r.pendingText.WriteString(text)
	}
	now := time.Now()
	if r.lastDelta.IsZero() || now.Sub(r.lastDelta) >= deltaBatchInterval {
		r.lastDelta = now
		r.flushDeltasLocked()
	}
}

func (r *run) flushDeltas() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushDeltasLocked()
}

func (r *run) flushDeltasLocked() {
	if r.pendingReasoning.Len() > 0 {
		text := r.pendingReasoning.String()
		r.pendingReasoning.Reset()
		r.emitLocked("reasoning_delta", map[string]any{"text": text})
	}
	if r.pendingText.Len() > 0 {
		text := r.pendingText.String()
		r.pendingText.Reset()
		r.emitLocked("text_delta", map[string]any{"text": text})
	}
}

// startHeartbeat repeats the current state as a heartbeat event with its
// elapsed time. The returned function stops the goroutine.
func (r *run) startHeartbeat() func() {
	interval := r.a.Heartbeat
	if interval <= 0 {
		interval = DefaultHeartbeat
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			r.mu.Lock()
			state := r.state
			since := r.stateSince
			r.mu.Unlock()
			if state == "" {
				select {
				case <-r.stopCh:
					return
				case <-r.stateCh:
					continue
				}
			}
			wait := interval - time.Since(since)
			if wait < 0 {
				wait = interval
			}
			timer := time.NewTimer(wait)
			select {
			case <-r.stopCh:
				timer.Stop()
				return
			case <-r.stateCh:
				timer.Stop()
				continue
			case <-timer.C:
				r.mu.Lock()
				if r.state != "" && r.state == state {
					r.emitLocked("heartbeat", map[string]any{
						"state":   r.state,
						"since":   r.stateSince.UTC().Format(time.RFC3339),
						"detail":  r.stateDetail,
						"elapsed": time.Since(r.stateSince).Round(time.Millisecond).String(),
					})
				}
				r.mu.Unlock()
			}
		}
	}()
	return func() {
		close(r.stopCh)
		<-done
	}
}

// toolDetail names the tool and gives the first 200 characters of its command.
func toolDetail(name, rawArgs string) string {
	cmd := rawArgs
	var args struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(rawArgs), &args) == nil && args.Command != "" {
		cmd = args.Command
	}
	if len(cmd) > 200 {
		cmd = cmd[:200]
	}
	return name + ": " + cmd
}

func sessionPath(stageDir string) string { return filepath.Join(stageDir, "session.json") }

// adapterNormalizeReasoning reports whether any assistant message carries
// reasoning, and makes every assistant message carry the field when it does:
// a nil one becomes an empty string. Non-assistant messages always carry nil.
func adapterNormalizeReasoning(msgs []message) bool {
	seen := false
	for i := range msgs {
		if msgs[i].Role == "assistant" && msgs[i].ReasoningContent != nil {
			seen = true
			break
		}
	}
	for i := range msgs {
		if msgs[i].Role != "assistant" {
			msgs[i].ReasoningContent = nil
			continue
		}
		if !seen {
			msgs[i].ReasoningContent = nil
		} else if msgs[i].ReasoningContent == nil {
			msgs[i].ReasoningContent = str("")
		}
	}
	return seen
}

// adapterBackfillReasoning gives earlier assistant messages with no reasoning
// an empty reasoning_content, now that the model has produced reasoning.
func adapterBackfillReasoning(msgs []message) {
	for i := range msgs {
		if msgs[i].Role == "assistant" && msgs[i].ReasoningContent == nil {
			msgs[i].ReasoningContent = str("")
		}
	}
}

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
	r := &run{a: a, req: req, key: a.key(req), events: events, stateCh: make(chan struct{}, 1), stopCh: make(chan struct{})}
	stopHeartbeat := r.startHeartbeat()

	var msgs []message
	if req.SessionID != "" {
		if b, err := os.ReadFile(sessionPath(req.StageDir)); err == nil {
			_ = json.Unmarshal(b, &msgs)
		}
	}
	r.reasoningSeen = adapterNormalizeReasoning(msgs)
	if len(msgs) == 0 {
		msgs = append(msgs, message{Role: "system", Content: str(system + whereItIs)})
	}
	msgs = append(msgs, message{Role: "user", Content: str(string(prompt))})

	out, err := r.loop(ctx, &msgs, temp)
	r.flushDeltas()
	r.clearState()
	stopHeartbeat()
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

// whereItIs keeps a model from looking for the project: some start with cd /app and then search the whole disk.
const whereItIs = "\n\nYour commands and paths already start in the project's folder. Use relative paths. " +
	"Do not cd anywhere first, and do not search the disk for the project."

// answerNow is what a model is told when its reply was cut off, which is mostly one that thinks in circles.
const answerNow = "Your last reply was cut off because it was too long or went in circles, and nothing of it arrived. Do not check anything again. " +
	"Go by what you have read and tested so far, and give your final answer now, in exactly the form the task asks for."

// loop calls the model until it answers without tool calls. A reply that was cut off is asked for once more.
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
	asked := false // whether a cut-off reply has been answered with answerNow
	for turn := 0; turn < max; turn++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		r.emit("step_start", nil)
		r.setState("waiting_api", "request sent, waiting for the first byte")
		sink := &streamSink{onFirst: r.firstByte, onDelta: r.addDelta}
		resp, err := r.a.completeWith(ctx, url, r.key, chatRequest{
			Model: r.req.Model, Messages: *msgs, Tools: tools, Temperature: temp, TopP: 0.9, Stream: true,
		}, sink)
		r.flushDeltas()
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
		r.setState("idle", "between steps")
		if ch.Message.ReasoningContent != "" && !r.reasoningSeen {
			r.reasoningSeen = true
			adapterBackfillReasoning(*msgs)
		}
		cut := ch.FinishReason == "length" || ch.FinishReason == finishCircles
		if cut && !asked {
			asked = true
			*msgs = append(*msgs, message{Role: "user", Content: str(answerNow)})
			continue
		}
		if cut {
			return "", &runner.Error{Class: runner.ErrContext, Tokens: resp.Usage.TotalTokens,
				Msg: "the reply was cut off (finish reason " + ch.FinishReason + ")"}
		}
		asst := message{Role: "assistant", ToolCalls: ch.Message.ToolCalls}
		if r.reasoningSeen {
			asst.ReasoningContent = str(ch.Message.ReasoningContent)
		}
		if content != "" || len(ch.Message.ToolCalls) == 0 {
			asst.Content = str(content)
		}
		*msgs = append(*msgs, asst)
		if len(ch.Message.ToolCalls) == 0 {
			return content, nil
		}
		for _, tc := range ch.Message.ToolCalls {
			r.emit("tool_use", map[string]any{"tool": tc.Function.Name, "text": tc.Function.Arguments})
			r.setState("running_tool", toolDetail(tc.Function.Name, tc.Function.Arguments))
			result := r.a.runTool(ctx, r.req, tc.Function.Name, tc.Function.Arguments)
			if err := ctx.Err(); err != nil {
				return "", err
			}
			r.emit("tool_result", map[string]any{"tool": tc.Function.Name, "text": clip(result)})
			*msgs = append(*msgs, message{Role: "tool", ToolCallID: tc.ID, Content: str(result)})
			r.setState("idle", "between steps")
		}
	}
	return "", &runner.Error{Class: runner.ErrTimeout, Msg: "turn limit reached without a final answer"}
}
