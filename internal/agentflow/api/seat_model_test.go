package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/coord"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
)

type modelScreens struct {
	screen  map[string]string
	modeled []string
	err     error
}

func (f *modelScreens) Capture(_ context.Context, s string, _ int) (string, error) {
	if v, ok := f.screen[s]; ok {
		return v, nil
	}
	return "", context.Canceled
}
func (f *modelScreens) Nudge(context.Context, string, seat.Profile) error { return nil }
func (f *modelScreens) ProfileNamed(context.Context, string) (seat.Profile, error) {
	return seat.Profile{}, context.Canceled
}
func (f *modelScreens) SetModel(_ context.Context, s string, p seat.Profile, family string) (seat.EnsureResult, error) {
	if seat.Halted(p, f.screen[s]) != "" {
		return seat.EnsureResult{}, seat.ErrHalted
	}
	if f.err != nil {
		return seat.EnsureResult{}, f.err
	}
	entry := ""
	for _, m := range p.Models {
		if m.Family == family {
			entry = m.Entry
		}
	}
	if entry == "" {
		return seat.EnsureResult{}, seat.ErrModelNotApproved
	}
	f.modeled = append(f.modeled, s+":"+family)
	banner := entry + " · /opt/unified-webapp · /model to change · Chat: New chat"
	f.screen[s] = banner + "\nEnter a coding task"
	return seat.EnsureResult{Banner: banner, Steps: 8, Attempts: 1}, nil
}
func (f *modelScreens) CurrentModel(ctx context.Context, s string, p seat.Profile) (string, string, error) {
	scr, err := f.Capture(ctx, s, 0)
	if err != nil {
		return "", "", err
	}
	banner := seat.ModelBanner(scr)
	return banner, seat.ApprovedFamily(p, banner), nil
}

func newSeatModelAPI(t *testing.T, dry bool) (*coord.Config, *modelScreens, *httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := &coord.Config{DryRun: dry, QueueDir: dir, Seats: []coord.Seat{{Callsign: "deepseek4", Session: "deepseek4"}}}
	sc := &modelScreens{screen: map[string]string{"deepseek4": "Enter a coding task"}}
	svc := &coord.Service{Cfg: cfg, Watch: &coord.Watcher{Cfg: cfg, Screens: sc}}
	a := New(Deps{Coord: svc})
	mux := http.NewServeMux()
	a.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return cfg, sc, srv, dir
}

func TestSeatModelEndpoint(t *testing.T) {
	_, sc, srv, dir := newSeatModelAPI(t, false)

	// GET is read-only: no banner yet, empty family.
	code, out := seatCall(t, srv, "GET", "/api/seats/deepseek4/model", "")
	if code != 200 {
		t.Fatalf("GET = %d: %s", code, out)
	}
	var got struct {
		Callsign string `json:"callsign"`
		Banner   string `json:"banner"`
		Family   string `json:"family"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Callsign != "deepseek4" || got.Family != "" || got.Banner != "" {
		t.Fatalf("GET body = %+v", got)
	}

	// POST claims an idle seat.
	code, out = seatCall(t, srv, "POST", "/api/seats/deepseek4/model", `{"family":"beam"}`)
	if code != 200 {
		t.Fatalf("POST = %d: %s", code, out)
	}
	var set struct {
		Callsign string `json:"callsign"`
		Family   string `json:"family"`
		Banner   string `json:"banner"`
		Steps    int    `json:"steps"`
		Attempts int    `json:"attempts"`
	}
	if err := json.Unmarshal(out, &set); err != nil {
		t.Fatal(err)
	}
	if set.Callsign != "deepseek4" || set.Family != "beam" || !strings.Contains(set.Banner, "Beam 1.0") || set.Steps != 8 || set.Attempts != 1 {
		t.Fatalf("POST body = %+v", set)
	}
	if len(sc.modeled) != 1 || sc.modeled[0] != "deepseek4:beam" {
		t.Fatalf("modeled %v", sc.modeled)
	}

	// GET now names the family of the entry the banner names, and types nothing.
	code, out = seatCall(t, srv, "GET", "/api/seats/deepseek4/model", "")
	if code != 200 {
		t.Fatalf("GET after = %d: %s", code, out)
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Family != "beam" || !strings.Contains(got.Banner, "Beam 1.0") {
		t.Fatalf("GET after body = %+v", got)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("GET typed: %v", sc.modeled)
	}

	// 400: a family that is not approved, nothing typed.
	for _, fam := range []string{"flint", "gpt", ""} {
		code, out = seatCall(t, srv, "POST", "/api/seats/deepseek4/model", `{"family":"`+fam+`"}`)
		if code != 400 {
			t.Fatalf("POST family %q = %d, want 400: %s", fam, code, out)
		}
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("unapproved typed: %v", sc.modeled)
	}

	// 404: unknown seat.
	code, _ = seatCall(t, srv, "POST", "/api/seats/nobody/model", `{"family":"beam"}`)
	if code != 404 {
		t.Fatalf("POST unknown seat = %d, want 404", code)
	}
	code, _ = seatCall(t, srv, "GET", "/api/seats/nobody/model", "")
	if code != 404 {
		t.Fatalf("GET unknown seat = %d, want 404", code)
	}

	// 409: a halt text shows, nothing typed.
	sc.screen["deepseek4"] = "This session is in use elsewhere. Take over to move it here"
	code, _ = seatCall(t, srv, "POST", "/api/seats/deepseek4/model", `{"family":"beam"}`)
	if code != 409 {
		t.Fatalf("POST halt = %d, want 409", code)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("halt typed: %v", sc.modeled)
	}
	sc.screen["deepseek4"] = "Enter a coding task"

	// 409: a task is in the queue file.
	qf := filepath.Join(dir, "deepseek4.md")
	if err := os.WriteFile(qf, []byte("# Queue\n\n## CURRENT TASK: TASK-1  x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out = seatCall(t, srv, "POST", "/api/seats/deepseek4/model", `{"family":"beam"}`)
	if code != 409 {
		t.Fatalf("POST busy = %d, want 409: %s", code, out)
	}
	if len(sc.modeled) != 1 {
		t.Fatalf("busy typed: %v", sc.modeled)
	}
	if err := os.WriteFile(qf, []byte("# Queue\n\n## No task right now.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 503: seat unresponsive; 502: unconfirmed or not in menu, with the error text.
	cases := []struct {
		err  error
		want int
	}{
		{seat.ErrSeatUnresponsive, 503},
		{seat.ErrModelUnconfirmed, 502},
		{seat.ErrModelNotInMenu, 502},
	}
	for _, c := range cases {
		sc.err = c.err
		code, out = seatCall(t, srv, "POST", "/api/seats/deepseek4/model", `{"family":"beam"}`)
		if code != c.want || !strings.Contains(string(out), c.err.Error()) {
			t.Fatalf("POST err %v = %d %s, want %d with the error text", c.err, code, out, c.want)
		}
	}
	sc.err = nil
}

func TestSeatModelEndpointDryRun(t *testing.T) {
	_, sc, srv, _ := newSeatModelAPI(t, true)
	code, out := seatCall(t, srv, "POST", "/api/seats/deepseek4/model", `{"family":"beam"}`)
	if code != 409 {
		t.Fatalf("POST dry-run = %d, want 409: %s", code, out)
	}
	if len(sc.modeled) != 0 {
		t.Fatalf("dry-run typed: %v", sc.modeled)
	}
}
