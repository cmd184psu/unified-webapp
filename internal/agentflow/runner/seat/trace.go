package seat

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
)

// TraceFile is the stage folder's record of a queue seat, written only while the owner's debug mode is on.
const TraceFile = "seat-trace.jsonl"

// traceMux wraps a seat's multiplexer and records, one JSON line each, everything typed into the session,
// every key pressed, every change of what the screen shows, and the notes the adapter adds about why it did
// what it did. Because it wraps the multiplexer, it sees every path: a nudge, /new, a recovery, a model flip.
// It never changes what is sent or returned, and a failure to write a line never fails the stage.
type traceMux struct {
	mux.Multiplexer
	mu      sync.Mutex
	f       *os.File
	session string
	screens map[int]string // last screen recorded for each scrollback depth
}

func newTraceMux(inner mux.Multiplexer, path, session string) *traceMux {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	return &traceMux{Multiplexer: inner, f: f, session: session, screens: map[int]string{}}
}

func (t *traceMux) write(kind string, fields map[string]any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if fields == nil {
		fields = map[string]any{}
	}
	fields["t"] = time.Now().Format(time.RFC3339Nano)
	fields["kind"] = kind
	fields["session"] = t.session
	if b, err := json.Marshal(fields); err == nil {
		_, _ = t.f.Write(append(b, '\n'))
	}
}

func (t *traceMux) SendText(ctx context.Context, name, text string) error {
	err := t.Multiplexer.SendText(ctx, name, text)
	f := map[string]any{"text": text}
	if err != nil {
		f["error"] = err.Error()
	}
	t.write("typed", f)
	return err
}

func (t *traceMux) SendKeys(ctx context.Context, name string, keys ...string) error {
	err := t.Multiplexer.SendKeys(ctx, name, keys...)
	f := map[string]any{"keys": keys}
	if err != nil {
		f["error"] = err.Error()
	}
	t.write("keys", f)
	return err
}

func (t *traceMux) Capture(ctx context.Context, name string, history int) (string, error) {
	s, err := t.Multiplexer.Capture(ctx, name, history)
	if err != nil {
		return s, err
	}
	t.mu.Lock()
	same := false
	if prev, ok := t.screens[history]; ok && prev == s {
		same = true
	}
	t.screens[history] = s
	t.mu.Unlock()
	if !same {
		t.write("screen", map[string]any{"history": history, "screen": s})
	}
	return s, nil
}

func (t *traceMux) Redraw(ctx context.Context, name string) error {
	err := mux.Redraw(ctx, t.Multiplexer, name)
	t.write("redraw", map[string]any{"error": errString(err)})
	return err
}

func (t *traceMux) Create(ctx context.Context, s mux.Spec) error {
	err := t.Multiplexer.Create(ctx, s)
	t.write("create", map[string]any{"name": s.Name, "argv": s.Argv, "error": errString(err)})
	return err
}

func (t *traceMux) Kill(ctx context.Context, name string) error {
	err := t.Multiplexer.Kill(ctx, name)
	t.write("kill", map[string]any{"name": name, "error": errString(err)})
	return err
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// traceNote records why the adapter did something. It does nothing unless m is a tracing multiplexer, so
// the calls cost nothing when debug mode is off.
func traceNote(m mux.Multiplexer, text string) {
	if t, ok := m.(*traceMux); ok && t != nil {
		t.write("note", map[string]any{"text": text})
	}
}
