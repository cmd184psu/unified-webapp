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
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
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

// modelMux is a fake screen with the model menu: "/model" opens the menu and Enter picks the
// highlighted entry.
type modelMux struct {
	screen  string
	menu    bool
	pending bool
	cursor  int
	typed   []string
}

var modelMenuEntries = []string{"DeepSeek V4.1 Flash Efficient", "Beam 1.0", "Solar Pro 4"}

func (m *modelMux) Create(context.Context, mux.Spec) error { return nil }
func (m *modelMux) SendText(_ context.Context, _ string, text string) error {
	m.typed = append(m.typed, text)
	if text == "/model" {
		m.pending = true
	}
	return nil
}
func (m *modelMux) SendKeys(_ context.Context, _ string, keys ...string) error {
	for _, k := range keys {
		m.typed = append(m.typed, "<"+k+">")
		switch k {
		case "Down":
			if m.menu {
				m.cursor = (m.cursor + 1) % len(modelMenuEntries)
				m.drawMenu()
			}
		case "Escape":
			if m.menu {
				m.menu = false
				m.screen = "Enter a coding task"
			}
		case "Enter":
			if m.pending {
				m.pending = false
				m.menu = true
				m.drawMenu()
			} else if m.menu {
				m.menu = false
				m.screen = modelMenuEntries[m.cursor] + " · /opt/unified-webapp · /model to change · Chat: New chat\nEnter a coding task"
			}
		}
	}
	return nil
}
func (m *modelMux) drawMenu() {
	var b strings.Builder
	b.WriteString("choose model\n")
	for i, e := range modelMenuEntries {
		if i == m.cursor {
			b.WriteString("› " + e + "\n")
		} else {
			b.WriteString("  " + e + "\n")
		}
	}
	m.screen = b.String()
}
func (m *modelMux) Capture(context.Context, string, int) (string, error) { return m.screen, nil }
func (m *modelMux) List(context.Context, string) ([]string, error)       { return []string{"s1"}, nil }
func (m *modelMux) Has(context.Context, string) (bool, error)            { return true, nil }
func (m *modelMux) Dead(context.Context, string) (bool, error)           { return false, nil }
func (m *modelMux) Tag(context.Context, string, string) (string, error)  { return "", nil }
func (m *modelMux) Kill(context.Context, string) error                   { return nil }
func (m *modelMux) AttachCommand(name string) string                     { return "fake attach " + name }

func newManagedSeatModelAPI(t *testing.T, svc ...*coord.Service) (*store.Store, *modelMux, *httptest.Server) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	queue := filepath.Join(t.TempDir(), "q.md")
	profiles := `{"seats":{"tmux_session":"s1","queue_file":"` + queue + `","halt_texts":["Take over to move it here","in use elsewhere"]}}`
	if err := st.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": profiles}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateBackend(ctx, "t", store.Backend{
		Name: "b-seat", APIType: "freebuff_seat", Slots: 1,
		Models: []store.BackendModel{{Model: "seats"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSeat(ctx, "t", store.Seat{
		Callsign: "managed-1", Provider: "freebuff", Workdir: t.TempDir(),
		Backend: "b-seat", Profile: "seats", Session: "s1", DesiredState: "running",
	}); err != nil {
		t.Fatal(err)
	}
	fm := &modelMux{screen: "Enter a coding task"}
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fm, nil }, Actor: "t"}
	deps := Deps{Store: st, SeatManager: sm}
	if len(svc) > 0 {
		deps.Coord = svc[0]
	}
	a := New(deps)
	m := http.NewServeMux()
	a.Register(m)
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return st, fm, srv
}

func TestManagedSeatModelWithoutCoordinator(t *testing.T) {
	st, fm, srv := newManagedSeatModelAPI(t)
	ctx := context.Background()

	code, out := seatCall(t, srv, "GET", "/api/seats/managed-1/model", "")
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
	if got.Callsign != "managed-1" || got.Banner != "" || got.Family != "" {
		t.Fatalf("GET body = %+v", got)
	}

	code, out = seatCall(t, srv, "POST", "/api/seats/managed-1/model", `{"family":"beam"}`)
	if code != 200 {
		t.Fatalf("POST = %d: %s", code, out)
	}
	var set struct {
		Callsign string `json:"callsign"`
		Family   string `json:"family"`
		Banner   string `json:"banner"`
	}
	if err := json.Unmarshal(out, &set); err != nil {
		t.Fatal(err)
	}
	if set.Callsign != "managed-1" || set.Family != "beam" || !strings.Contains(set.Banner, "Beam 1.0") {
		t.Fatalf("POST body = %+v", set)
	}

	code, out = seatCall(t, srv, "GET", "/api/seats/managed-1/model", "")
	if code != 200 {
		t.Fatalf("GET after = %d: %s", code, out)
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Family != "beam" || !strings.Contains(got.Banner, "Beam 1.0") {
		t.Fatalf("GET after body = %+v", got)
	}

	b, err := st.GetBackend(ctx, "b-seat")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Models) != 1 || b.Models[0].Family != "beam" {
		t.Fatalf("backend models = %+v, want family beam", b.Models)
	}

	fm.screen = "This session is in use elsewhere. Take over to move it here"
	code, out = seatCall(t, srv, "POST", "/api/seats/managed-1/model", `{"family":"beam"}`)
	if code != 409 {
		t.Fatalf("POST halt = %d, want 409: %s", code, out)
	}
}

// A coordinator in dry-run mode does not hold the model switch of agentflow's own seats.
func TestManagedSeatModelWithCoordinatorInDryRun(t *testing.T) {
	cfg := &coord.Config{DryRun: true, QueueDir: t.TempDir()}
	sc := &modelScreens{screen: map[string]string{"s1": "Enter a coding task"}}
	_, _, srv := newManagedSeatModelAPI(t, &coord.Service{Cfg: cfg, Watch: &coord.Watcher{Cfg: cfg, Screens: sc}})
	code, out := seatCall(t, srv, "POST", "/api/seats/managed-1/model", `{"family":"beam"}`)
	if code != 200 {
		t.Fatalf("POST = %d: %s", code, out)
	}
	if len(sc.modeled) != 1 || sc.modeled[0] != "s1:beam" {
		t.Fatalf("modeled %v", sc.modeled)
	}
}

func TestManagedSeatModelBusyRefused(t *testing.T) {
	st, fm, srv := newManagedSeatModelAPI(t)
	ctx := context.Background()
	if err := st.SaveJob(ctx, store.JobRow{
		ID: "j1", State: "running", Started: 1,
		Body: []byte(`{"id":"j1","state":"running","backend":"b-seat","model":"seats"}`),
	}); err != nil {
		t.Fatal(err)
	}
	code, out := seatCall(t, srv, "POST", "/api/seats/managed-1/model", `{"family":"beam"}`)
	if code != 409 {
		t.Fatalf("POST busy = %d, want 409: %s", code, out)
	}
	if len(fm.typed) != 0 {
		t.Fatalf("busy seat typed: %v", fm.typed)
	}
	b, err := st.GetBackend(ctx, "b-seat")
	if err != nil {
		t.Fatal(err)
	}
	if b.Models[0].Family == "beam" {
		t.Fatalf("busy seat changed backend family: %+v", b.Models)
	}
}
