package openaiapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

type timedEvent struct {
	at time.Time
	ev runner.Event
}

func readEventsFile(t *testing.T, stage string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(stage, "events.jsonl"))
	if err != nil {
		t.Fatalf("events.jsonl: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("event line is not JSON: %v (%q)", err, line)
		}
		out = append(out, m)
	}
	return out
}

func streamFixture(t *testing.T, h http.HandlerFunc, heartbeat time.Duration) (*Adapter, runner.Request, string, func() []timedEvent) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	wt, stage := filepath.Join(dir, "wt"), filepath.Join(dir, "stage")
	for _, d := range []string{wt, stage} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pp := filepath.Join(stage, "prompt.md")
	if err := os.WriteFile(pp, []byte("p"), 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var events []timedEvent
	a := &Adapter{
		KeyEnv:    func(b string) string { return "AGENTFLOW_KEY_" + strings.ToUpper(b) },
		Prompt:    func(role string) (string, float64, error) { return "ROLE PROMPT " + role, 0.2, nil },
		MaxTurns:  6,
		HTTP:      srv.Client(),
		Heartbeat: heartbeat,
	}
	req := runner.Request{
		Role: "critique", Model: "Beam-test", Workdir: wt, StageDir: stage, PromptPath: pp,
		Backend: runner.Backend{Name: "reflection2", Host: srv.URL + "/openai/v1", APIType: "openai_compatible"},
		Env:     []string{"AGENTFLOW_KEY_REFLECTION2=" + testKey},
		OnEvent: func(e runner.Event) {
			mu.Lock()
			events = append(events, timedEvent{at: time.Now(), ev: e})
			mu.Unlock()
		},
	}
	return a, req, stage, func() []timedEvent {
		mu.Lock()
		defer mu.Unlock()
		cp := make([]timedEvent, len(events))
		copy(cp, events)
		return cp
	}
}

func sseChunk(w io.Writer, fl http.Flusher, v any) {
	_, _ = io.WriteString(w, "data: "+mustJSON(v)+"\n\n")
	if fl != nil {
		fl.Flush()
	}
}

func deltaChunk(delta map[string]any, finish string) map[string]any {
	c := map[string]any{"index": 0, "delta": delta}
	if finish != "" {
		c["finish_reason"] = finish
	}
	return map[string]any{"choices": []any{c}}
}

// AC2: while the reply streams, reasoning_delta and text_delta events are
// written as text arrives (batched to at most one per second), and the final
// reasoning, text and step_finish events are still written after them.
func TestStreamEmitsDeltasAndKeepsFinalEvents(t *testing.T) {
	var mu sync.Mutex
	var finishAt time.Time
	h := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		sseChunk(w, fl, deltaChunk(map[string]any{"role": "assistant", "reasoning_content": "think "}, ""))
		time.Sleep(1100 * time.Millisecond)
		sseChunk(w, fl, deltaChunk(map[string]any{"reasoning_content": "more"}, ""))
		time.Sleep(1100 * time.Millisecond)
		sseChunk(w, fl, deltaChunk(map[string]any{"content": "Hel"}, ""))
		time.Sleep(1100 * time.Millisecond)
		sseChunk(w, fl, deltaChunk(map[string]any{"content": "lo"}, ""))
		sseChunk(w, fl, deltaChunk(map[string]any{}, "stop"))
		sseChunk(w, fl, map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7}})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
		mu.Lock()
		finishAt = time.Now()
		mu.Unlock()
	}
	a, req, stage, timed := streamFixture(t, h, 0)
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Final != "Hello" {
		t.Fatalf("Final = %q, want Hello", res.Final)
	}
	evs := readEventsFile(t, stage)
	var reasoningDelta, textDelta string
	lastDeltaIdx, firstFinalReasoning, firstFinalText, stepFinishIdx := -1, -1, -1, -1
	for i, e := range evs {
		switch e["type"] {
		case "reasoning_delta":
			lastDeltaIdx = i
			reasoningDelta += fmt.Sprint(e["text"])
		case "text_delta":
			lastDeltaIdx = i
			textDelta += fmt.Sprint(e["text"])
		case "reasoning":
			if firstFinalReasoning < 0 {
				firstFinalReasoning = i
			}
			if e["text"] != "think more" {
				t.Errorf("final reasoning text = %v", e["text"])
			}
		case "text":
			if firstFinalText < 0 {
				firstFinalText = i
			}
			if e["text"] != "Hello" {
				t.Errorf("final text = %v", e["text"])
			}
		case "step_finish":
			stepFinishIdx = i
		}
	}
	if reasoningDelta != "think more" {
		t.Errorf("reasoning_delta text = %q, want %q", reasoningDelta, "think more")
	}
	if textDelta != "Hello" {
		t.Errorf("text_delta text = %q, want %q", textDelta, "Hello")
	}
	if lastDeltaIdx < 0 || firstFinalReasoning < lastDeltaIdx || firstFinalText < lastDeltaIdx || stepFinishIdx < lastDeltaIdx {
		t.Errorf("delta events must come before final events: last delta %d, final reasoning %d, final text %d, step_finish %d",
			lastDeltaIdx, firstFinalReasoning, firstFinalText, stepFinishIdx)
	}
	var deltaEvents []timedEvent
	for _, te := range timed() {
		if te.ev.Type == "reasoning_delta" || te.ev.Type == "text_delta" {
			deltaEvents = append(deltaEvents, te)
		}
	}
	if len(deltaEvents) < 2 {
		t.Fatalf("delta events on OnEvent = %d, want at least 2", len(deltaEvents))
	}
	mu.Lock()
	done := finishAt
	mu.Unlock()
	if !deltaEvents[0].at.Before(done) {
		t.Errorf("first delta event at %v, after the reply finished at %v", deltaEvents[0].at, done)
	}
	for i := 1; i < len(deltaEvents); i++ {
		if gap := deltaEvents[i].at.Sub(deltaEvents[i-1].at); gap < 900*time.Millisecond {
			t.Errorf("delta events %d and %d are %v apart, want at least about one second", i-1, i, gap)
		}
	}
}

// AC3: with a short heartbeat interval, a stub that sends nothing for several
// intervals produces waiting_api, repeated heartbeats with growing elapsed
// time, then receiving when data arrives, and the request is not cancelled.
func TestStateEventsAndHeartbeat(t *testing.T) {
	var mu sync.Mutex
	cancelled := false
	h := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		if fl != nil {
			fl.Flush()
		}
		select {
		case <-r.Context().Done():
			mu.Lock()
			cancelled = true
			mu.Unlock()
			return
		case <-time.After(260 * time.Millisecond):
		}
		sseChunk(w, fl, deltaChunk(map[string]any{"content": "hi"}, "stop"))
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
	}
	a, req, stage, _ := streamFixture(t, h, 40*time.Millisecond)
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Final != "hi" {
		t.Fatalf("Final = %q, want hi", res.Final)
	}
	evs := readEventsFile(t, stage)
	var states []string
	var heartbeats []time.Duration
	receivingSeen := false
	for _, e := range evs {
		switch e["type"] {
		case "state":
			st := fmt.Sprint(e["state"])
			states = append(states, st)
			if _, err := time.Parse(time.RFC3339, fmt.Sprint(e["since"])); err != nil {
				t.Errorf("state since %q is not RFC3339: %v", e["since"], err)
			}
			if st == "receiving" {
				if !strings.Contains(fmt.Sprint(e["detail"]), "token") {
					t.Errorf("receiving detail = %q, want the token count so far", e["detail"])
				}
				receivingSeen = true
			}
		case "heartbeat":
			if receivingSeen {
				continue
			}
			if fmt.Sprint(e["state"]) != "waiting_api" {
				t.Errorf("heartbeat before receiving has state %v, want waiting_api", e["state"])
			}
			d, err := time.ParseDuration(fmt.Sprint(e["elapsed"]))
			if err != nil {
				t.Fatalf("heartbeat elapsed %q is not a duration: %v", e["elapsed"], err)
			}
			heartbeats = append(heartbeats, d)
		}
	}
	if len(states) == 0 || states[0] != "waiting_api" {
		t.Fatalf("states = %v, want waiting_api first", states)
	}
	if len(heartbeats) < 2 {
		t.Fatalf("heartbeats while waiting = %v, want at least 2", heartbeats)
	}
	for i := 1; i < len(heartbeats); i++ {
		if heartbeats[i] <= heartbeats[i-1] {
			t.Errorf("heartbeat elapsed times do not grow: %v", heartbeats)
			break
		}
	}
	if !receivingSeen {
		t.Error("no state receiving after the data arrived")
	}
	mu.Lock()
	wasCancelled := cancelled
	mu.Unlock()
	if wasCancelled {
		t.Error("the stub saw its request cancelled")
	}
}

// The running_tool state names the tool and the command's first 200
// characters, and the state returns to idle between steps.
func TestStateEventsNameToolAndIdle(t *testing.T) {
	command := strings.Repeat("x", 250)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		if len(m["tools"].([]any)) > 0 && !strings.Contains(mustJSON(m), `"role":"tool"`) {
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			sseChunk(w, fl, deltaChunk(map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "c1", "type": "function",
				"function": map[string]any{"name": "bash", "arguments": `{"command":"` + command + `"}`},
			}}}, ""))
			sseChunk(w, fl, deltaChunk(map[string]any{}, "tool_calls"))
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			if fl != nil {
				fl.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		sseChunk(w, fl, deltaChunk(map[string]any{"content": "done"}, "stop"))
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if fl != nil {
			fl.Flush()
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	wt, stage := filepath.Join(dir, "wt"), filepath.Join(dir, "stage")
	for _, d := range []string{wt, stage} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pp := filepath.Join(stage, "prompt.md")
	if err := os.WriteFile(pp, []byte("p"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{
		KeyEnv:   func(b string) string { return "AGENTFLOW_KEY_" + strings.ToUpper(b) },
		Prompt:   func(role string) (string, float64, error) { return "ROLE PROMPT " + role, 0.2, nil },
		MaxTurns: 6,
		HTTP:     srv.Client(),
		Exec:     func(context.Context, runner.Request, string) (string, int, error) { return "ok", 0, nil },
	}
	req := runner.Request{
		Role: "worker", Model: "Beam-test", Workdir: wt, StageDir: stage, PromptPath: pp,
		Backend: runner.Backend{Name: "reflection2", Host: srv.URL + "/openai/v1", APIType: "openai_compatible"},
		Env:     []string{"AGENTFLOW_KEY_REFLECTION2=" + testKey},
	}
	res, err := a.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Final != "done" {
		t.Fatalf("Final = %q, want done", res.Final)
	}
	evs := readEventsFile(t, stage)
	var states []string
	var toolDetail, idleDetail string
	for _, e := range evs {
		if e["type"] != "state" {
			continue
		}
		st := fmt.Sprint(e["state"])
		states = append(states, st)
		switch st {
		case "running_tool":
			toolDetail = fmt.Sprint(e["detail"])
		case "idle":
			idleDetail = fmt.Sprint(e["detail"])
		}
	}
	want := []string{"waiting_api", "receiving", "idle", "running_tool", "idle", "waiting_api", "receiving", "idle"}
	if strings.Join(states, ",") != strings.Join(want, ",") {
		t.Errorf("states = %v, want %v", states, want)
	}
	if !strings.Contains(toolDetail, "bash") || !strings.Contains(toolDetail, strings.Repeat("x", 200)) {
		t.Errorf("running_tool detail = %q, want the tool name and the command", toolDetail)
	}
	if strings.Contains(toolDetail, strings.Repeat("x", 201)) {
		t.Errorf("running_tool detail carries more than 200 characters of the command: %q", toolDetail)
	}
	if idleDetail == "" {
		t.Error("idle state has no detail")
	}
}
