package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed fixtures/show.json
var showFixture []byte

// Script is a scenario file. The first scenario whose When matches a request
// answers it. A conversation is a run of requests that share the same system
// prompt and first user message; the step is how many assistant messages the
// request already carries, so each turn of a conversation gets the next step.
type Script struct {
	Models    []string   `json:"models"` // model names reported by /api/tags and /v1/models
	Scenarios []Scenario `json:"scenarios"`
}

type Scenario struct {
	Name  string `json:"name"`
	Group string `json:"group"` // scenarios in a group share the conversation counter (default: name)
	When  When   `json:"when"`
	// Fail answers every matching request with this HTTP error instead of a reply.
	Fail  *Fail  `json:"fail"`
	Steps []Step `json:"steps"`
}

type When struct {
	Model  string `json:"model"`  // exact model name
	System string `json:"system"` // substring of the system prompt
	User   string `json:"user"`   // substring of the first user message
	// Conv limits the scenario to the Nth..Mth conversation that matches the
	// other fields (1-based, inclusive; 0 means no limit).
	ConvFrom int `json:"conv_from"`
	ConvTo   int `json:"conv_to"`
}

type Fail struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// Step is one assistant turn: a tool call (Tool set) or the final text.
type Step struct {
	Tool    string `json:"tool"`    // write | read | bash
	Path    string `json:"path"`    // write/read
	Content string `json:"content"` // write
	Command string `json:"command"` // bash
	Text    string `json:"text"`    // final reply (when Tool is empty)
}

type chatReq struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name       string `json:"name"`
			Parameters struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"parameters"`
		} `json:"function"`
	} `json:"tools"`
}

func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return string(raw)
}

type server struct {
	script Script
	mu     sync.Mutex
	conv   map[string]map[string]int // group -> conversation fingerprint -> ordinal
	log    []LogEntry
}

// LogEntry records which scenario answered which request; /_afm/log serves it
// so a test can assert what the model was asked.
type LogEntry struct {
	Scenario string `json:"scenario"`
	Model    string `json:"model"`
	Conv     int    `json:"conv"`
	Step     int    `json:"step"`
	Kind     string `json:"kind"` // tool | text | fail
}

func replay(listen, dir, script string) error {
	s := &server{conv: map[string]map[string]int{}}
	if script == "" {
		script = dir + "/script.json"
	}
	b, err := os.ReadFile(script)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &s.script); err != nil {
		return fmt.Errorf("%s: %w", script, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.chat)
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(showFixture)
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		var ms []map[string]any
		for _, m := range s.script.Models {
			ms = append(ms, map[string]any{"name": m, "model": m, "size": 1})
		}
		writeJSON(w, map[string]any{"models": ms})
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		var ms []map[string]any
		for _, m := range s.script.Models {
			ms = append(ms, map[string]any{"id": m, "object": "model"})
		}
		writeJSON(w, map[string]any{"object": "list", "data": ms})
	})
	mux.HandleFunc("GET /_afm/log", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, s.log)
	})
	mux.HandleFunc("POST /_afm/reset", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.conv, s.log = map[string]map[string]int{}, nil
		s.mu.Unlock()
		writeJSON(w, map[string]bool{"ok": true})
	})
	log.Printf("afmodel replay: %s, script %s (%d scenarios)", listen, script, len(s.script.Scenarios))
	return http.ListenAndServe(listen, mux)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// pick returns the scenario answering req, with the conversation ordinal.
func (s *server) pick(req chatReq) (*Scenario, int) {
	var system, user string
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			if system == "" {
				system = text(m.Content)
			}
		case "user":
			if user == "" {
				user = text(m.Content)
			}
		}
	}
	fp := fmt.Sprintf("%x", sha256.Sum256([]byte(req.Model+"\x00"+system+"\x00"+user)))
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.script.Scenarios {
		sc := &s.script.Scenarios[i]
		w := sc.When
		if (w.Model != "" && w.Model != req.Model) || !strings.Contains(system, w.System) || !strings.Contains(user, w.User) {
			continue
		}
		g := sc.Group
		if g == "" {
			g = sc.Name
		}
		if s.conv[g] == nil {
			s.conv[g] = map[string]int{}
		}
		n, ok := s.conv[g][fp]
		if !ok {
			n = len(s.conv[g]) + 1
			s.conv[g][fp] = n
		}
		if (w.ConvFrom > 0 && n < w.ConvFrom) || (w.ConvTo > 0 && n > w.ConvTo) {
			continue
		}
		return sc, n
	}
	return nil, 0
}

func (s *server) chat(w http.ResponseWriter, r *http.Request) {
	var req chatReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	sc, conv := s.pick(req)
	if sc == nil {
		s.note(LogEntry{Scenario: "(none)", Model: req.Model, Kind: "fail"})
		http.Error(w, `{"error":{"message":"afmodel: no scenario matches this request"}}`, 500)
		return
	}
	step := 0
	for _, m := range req.Messages {
		if m.Role == "assistant" {
			step++
		}
	}
	if sc.Fail != nil {
		s.note(LogEntry{Scenario: sc.Name, Model: req.Model, Conv: conv, Step: step, Kind: "fail"})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(sc.Fail.Status)
		_, _ = w.Write([]byte(sc.Fail.Body))
		return
	}
	var st Step
	switch {
	case len(sc.Steps) == 0:
		st = Step{Text: "done"}
	case step < len(sc.Steps):
		st = sc.Steps[step]
	default:
		st = sc.Steps[len(sc.Steps)-1]
		if st.Tool != "" {
			st = Step{Text: "done"}
		}
	}
	msg := map[string]any{"role": "assistant"}
	finish := "stop"
	kind := "text"
	if st.Tool != "" {
		name, args, err := toolCall(req, st)
		if err != nil {
			s.note(LogEntry{Scenario: sc.Name, Model: req.Model, Conv: conv, Step: step, Kind: "fail"})
			http.Error(w, `{"error":{"message":"afmodel: `+err.Error()+`"}}`, 500)
			return
		}
		msg["tool_calls"] = []map[string]any{{"index": 0, "id": fmt.Sprintf("call_%d_%d", conv, step), "type": "function",
			"function": map[string]any{"name": name, "arguments": args}}}
		finish, kind = "tool_calls", "tool"
	} else {
		msg["content"] = st.Text
	}
	s.note(LogEntry{Scenario: sc.Name, Model: req.Model, Conv: conv, Step: step, Kind: kind})
	id := fmt.Sprintf("chatcmpl-afm-%d", time.Now().UnixNano())
	usage := map[string]int{"prompt_tokens": 100, "completion_tokens": 20, "total_tokens": 120}
	if !req.Stream {
		writeJSON(w, map[string]any{"id": id, "object": "chat.completion", "created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{"index": 0, "message": msg, "finish_reason": finish}}, "usage": usage})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	send := func(delta map[string]any, fin any, u any) {
		chunk := map[string]any{"id": id, "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": fin}}}
		if u != nil {
			chunk["usage"] = u
			chunk["choices"] = []map[string]any{}
		}
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
	}
	send(map[string]any{"role": "assistant", "content": ""}, nil, nil)
	d := map[string]any{}
	if c, ok := msg["content"]; ok {
		d["content"] = c
	}
	if t, ok := msg["tool_calls"]; ok {
		d["tool_calls"] = t
	}
	send(d, nil, nil)
	send(map[string]any{}, finish, nil)
	send(nil, nil, usage)
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
}

func (s *server) note(e LogEntry) {
	s.mu.Lock()
	s.log = append(s.log, e)
	s.mu.Unlock()
}

// toolCall maps a logical step onto whatever tool names and argument names the
// calling agent offers, because the worker and reviewer toolsets differ.
func toolCall(req chatReq, st Step) (name, args string, err error) {
	alias := map[string][]string{"write": {"write", "write_file"}, "read": {"read", "read_file"}, "bash": {"bash", "shell", "execute"}}
	keys := map[string][]string{"path": {"filePath", "path", "file_path"}, "content": {"content"}, "command": {"command", "cmd"}}
	for _, cand := range alias[st.Tool] {
		for _, t := range req.Tools {
			if t.Function.Name != cand {
				continue
			}
			pick := func(logical string) string {
				for _, k := range keys[logical] {
					if _, ok := t.Function.Parameters.Properties[k]; ok {
						return k
					}
				}
				return keys[logical][0]
			}
			m := map[string]string{}
			switch st.Tool {
			case "write":
				m[pick("path")], m[pick("content")] = st.Path, st.Content
			case "read":
				m[pick("path")] = st.Path
			case "bash":
				m[pick("command")] = st.Command
			}
			b, _ := json.Marshal(m)
			return cand, string(b), nil
		}
	}
	return "", "", fmt.Errorf("the agent offered no %q tool", st.Tool)
}
