package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestSeatsManagedBasic(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	// create backend profile settings already default
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/echo", "hi"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	_, _ = sm.Create(context.Background(), "local", seat)
	ms, err := sm.Get(context.Background(), "local", "cs")
	if err != nil {
		t.Fatal(err)
	}
	if ms.State == "" {
		t.Fatal("no state")
	}
	lst, err := sm.List(context.Background(), "local")
	if err != nil || len(lst) == 0 {
		t.Fatalf("list: %v %d", err, len(lst))
	}
	// reconcile missing session
	_ = fake.Kill(context.Background(), "sess")
	_ = sm.Reconcile(context.Background(), "local")
	if ok, _ := fake.Has(context.Background(), "sess"); !ok {
		t.Fatal("not restarted")
	}
	// stop
	_, _ = sm.Stop(context.Background(), "local", "cs")
	if ms2, _ := sm.Get(context.Background(), "local", "cs"); ms2.State != "stopped" {
		t.Fatalf("state %s", ms2.State)
	}
}

// Every managed seat runs in its own home, named for its callsign, so two seats never share a
// login, a message history or a settings file, and each can be signed in to its own account.
func TestSeatsManagedStartGivesTheSeatItsOwnHome(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	seat := store.Seat{Callsign: "fb-7", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess-7", DesiredState: "running"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	if got := fake.Created["sess-7"].Home; got != "fb-7" {
		t.Fatalf("the seat's session was created with home %q, want its callsign fb-7", got)
	}
}

func TestSeatsManagedRestartCommandlessLeavesSession(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, Actor: "t"}
	// pre-create the live session adopted by name
	if err := fake.Create(context.Background(), mux.Spec{Name: "sess", Argv: []string{"/bin/sleep", "30"}, Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	_, err := sm.Restart(context.Background(), "local", "cs")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	var fe *store.FieldError
	if !errors.As(err, &fe) || fe.Field != "command" {
		t.Fatalf("field = %+v", fe)
	}
	if ok, _ := fake.Has(context.Background(), "sess"); !ok {
		t.Fatal("session killed")
	}
}

func TestSeatsManagedReconcileCommandlessRecordsEvent(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, Actor: "t"}
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running", Node: "local"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	// session missing
	if err := sm.Reconcile(context.Background(), "local"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := fake.Has(context.Background(), "sess"); ok {
		t.Fatal("session created")
	}
	evs, err := st.ListEvents(context.Background(), "seat", "cs", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		t.Fatal("no event recorded")
	}
	found := false
	for _, e := range evs {
		if e.Action == "seat.session_missing" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("seat.session_missing event not recorded")
	}
	// dedup: second reconcile does not add another
	if err := sm.Reconcile(context.Background(), "local"); err != nil {
		t.Fatal(err)
	}
	evs2, _ := st.ListEvents(context.Background(), "seat", "cs", 10)
	if len(evs2) != len(evs) {
		t.Fatalf("spam: %d -> %d", len(evs), len(evs2))
	}
}

func TestSeatsManagedRestingStatus(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, Clock: func() time.Time { return time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local) }}
	seat := store.Seat{Callsign: "cs", Provider: "p", Command: []string{"/bin/echo", "hi"}, Workdir: t.TempDir(), Backend: "b", Profile: "freebuff", Session: "sess", DesiredState: "running"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RestSeat(context.Background(), "b", "freebuff", "refused", 2, sm.clock()); err != nil {
		t.Fatal(err)
	}
	ms, err := sm.Get(context.Background(), "local", "cs")
	if err != nil {
		t.Fatal(err)
	}
	if ms.State != "resting, strike 2" || ms.Status != "resting, strike 2" {
		t.Fatalf("state/status = %q/%q", ms.State, ms.Status)
	}
	lst, err := sm.List(context.Background(), "local")
	if err != nil || len(lst) == 0 {
		t.Fatalf("list: %v %d", err, len(lst))
	}
	if lst[0].State != "resting, strike 2" {
		t.Fatalf("list state = %q", lst[0].State)
	}
}

// UNIFIED-136: creating a managed seat stores its backend, but the backend's
// lane was only registered by the next server restart (SyncLanes ran at boot
// and on a verify_slots change), so work sent to the new seat's backend had
// no lane until then. The manager now asks for a lane sync after storing the
// backend, and the backend must already exist when it does.
func TestSeatsManagedCreateRegistersTheBackendLane(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	var synced []bool
	sm := &SeatManager{
		Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0,
		SyncLanes: func(ctx context.Context) error {
			_, err := st.GetBackend(ctx, "lanes-b")
			synced = append(synced, err == nil)
			return nil
		},
	}
	seat := store.Seat{Callsign: "lanes", Provider: "p", Command: []string{"/bin/echo", "hi"}, Workdir: t.TempDir(), Backend: "lanes-b", Profile: "freebuff", Session: "lanes-s", DesiredState: "stopped"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 1 {
		t.Fatalf("lane sync ran %d times after Create, want 1", len(synced))
	}
	if !synced[0] {
		t.Error("lane sync ran before the seat's backend was stored")
	}
}

func TestSeatsManagedCreateDefaultsNameProfileAfterCallsignAndLaunchFreebuff(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	ctx := context.Background()
	if _, err := sm.Create(ctx, "local", store.Seat{Callsign: "fb-1"}); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSeat(ctx, "fb-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile != "fb-1" {
		t.Fatalf("profile = %q, want the callsign fb-1", got.Profile)
	}
	if len(got.Command) != 1 || got.Command[0] != "freebuff" {
		t.Fatalf("command = %v, want [freebuff]", got.Command)
	}
	backend, err := st.GetBackend(ctx, got.Backend)
	if err != nil {
		t.Fatal(err)
	}
	if len(backend.Models) != 1 || backend.Models[0].Model != "fb-1" {
		t.Fatalf("backend models = %+v, want one model named fb-1", backend.Models)
	}
}

func TestSeatsManagedCreateDefaultsKeepsGivenProfileAndCommand(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	ctx := context.Background()
	seat := store.Seat{Callsign: "fb-2", Profile: "mine", Command: []string{"/bin/echo", "hi"}}
	if _, err := sm.Create(ctx, "local", seat); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSeat(ctx, "fb-2")
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile != "mine" {
		t.Fatalf("profile = %q, want mine", got.Profile)
	}
	if len(got.Command) != 2 || got.Command[0] != "/bin/echo" || got.Command[1] != "hi" {
		t.Fatalf("command = %v, want [/bin/echo hi]", got.Command)
	}
}

// The seats page shows who each seat is signed in as: the email in the login file of the seat's
// own home. Only the email and name are read; the token never leaves the file.
func TestSeatsManagedCreateGrokDefaultsProfileAndCommand(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	ctx := context.Background()
	if _, err := sm.Create(ctx, "local", store.Seat{Callsign: "gr-1", Provider: "grok"}); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSeat(ctx, "gr-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile != "grok" {
		t.Fatalf("profile = %q, want grok", got.Profile)
	}
	if len(got.Command) != 1 || got.Command[0] != "grok" {
		t.Fatalf("command = %v, want [grok]", got.Command)
	}
	backend, err := st.GetBackend(ctx, got.Backend)
	if err != nil {
		t.Fatal(err)
	}
	if backend.APIType != "freebuff_seat" {
		t.Fatalf("backend api_type = %q, want freebuff_seat", backend.APIType)
	}
}

func TestSeatsManagedUpdateGrokDefaultsProfileAndCommand(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	ctx := context.Background()
	if err := st.CreateSeat(ctx, "t", store.Seat{Callsign: "gr-2", Provider: "grok", Command: []string{}, Workdir: "/", Backend: "gr-2", Session: "gr-2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.Update(ctx, "local", store.Seat{Callsign: "gr-2", Provider: "grok", Command: []string{}}); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetSeat(ctx, "gr-2")
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile != "grok" {
		t.Fatalf("profile = %q, want grok", got.Profile)
	}
	if len(got.Command) != 1 || got.Command[0] != "grok" {
		t.Fatalf("command = %v, want [grok]", got.Command)
	}
}

func TestSeatsManagedProfileForGrokUsesGrokDefaults(t *testing.T) {
	ctx := context.Background()
	if got := (&SeatManager{}).profileFor(ctx, "grok"); len(got.Command) != 1 || got.Command[0] != "grok" {
		t.Fatalf("no-store profileFor(grok) command = %v, want [grok]", got.Command)
	}
	st, sm := newProfileSeatManager(t, "")
	if got := sm.profileFor(ctx, "grok"); len(got.Command) != 1 || got.Command[0] != "grok" {
		t.Fatalf("profileFor(grok) command = %v, want [grok]", got.Command)
	}
	if err := st.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": `{"grok":{"startup_wait":"1s"}}`}); err != nil {
		t.Fatal(err)
	}
	got := sm.profileFor(ctx, "grok")
	if len(got.Command) != 1 || got.Command[0] != "grok" {
		t.Fatalf("stored grok profile with no command = %v, want the grok defaults", got.Command)
	}
	if got.StartupWait != seat.Duration(time.Second) {
		t.Fatalf("startup_wait = %v, want the stored override 1s", got.StartupWait)
	}
	if got.ReadyText != seat.Grok().ReadyText {
		t.Fatalf("ready_text = %q, want the grok default %q", got.ReadyText, seat.Grok().ReadyText)
	}
}

func TestSeatsManagedShowTheAccountOfTheSeatsHome(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(root, "homes", "fb-7", ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"default":{"id":"u1","name":"Seven Seat","email":"seven@example.com","authToken":"SECRET-TOKEN-VALUE","fingerprintId":"f"}}`
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	for _, cs := range []string{"fb-7", "fb-8"} {
		seat := store.Seat{Callsign: cs, Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-" + cs, Profile: "freebuff", Session: "sess-" + cs, DesiredState: "running"}
		if _, err := sm.Create(context.Background(), "local", seat); err != nil {
			t.Fatal(err)
		}
	}
	got, err := sm.Get(context.Background(), "local", "fb-7")
	if err != nil {
		t.Fatal(err)
	}
	if got.AccountEmail != "seven@example.com" || got.AccountName != "Seven Seat" {
		t.Fatalf("account = %q / %q, want seven@example.com / Seven Seat", got.AccountEmail, got.AccountName)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "SECRET-TOKEN-VALUE") {
		t.Fatalf("the seat's JSON carries the token: %s", raw)
	}
	if other, _ := sm.Get(context.Background(), "local", "fb-8"); other.AccountEmail != "" {
		t.Fatalf("a seat whose home has no login shows an account: %q", other.AccountEmail)
	}
}

// A person signs a seat in by opening a login URL. AgentFlow runs the seat program's own login
// in the seat's home, hands back the URL it printed, and reports when the sign-in is done.
func loginSeat(t *testing.T, script string) (*SeatManager, *mux.Fake, string) {
	t.Helper()
	st, _ := store.Open(t.TempDir() + "/t.db")
	t.Cleanup(func() { st.Close() })
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{}
	t.Cleanup(fake.KillAll)
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	seat := store.Seat{Callsign: "fb-9", Provider: "freebuff", Command: []string{"/bin/sh", "-c", script}, Workdir: t.TempDir(), Backend: "b9", Profile: "freebuff", Session: "sess-9", DesiredState: "stopped"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	return sm, fake, root
}

func TestSeatsManagedLoginHandsBackTheURLAndRunsInTheSeatsHome(t *testing.T) {
	sm, fake, _ := loginSeat(t, `echo "Open this URL: https://freebuff.com/login?auth_code=abc&cli_flow=xyz"; sleep 30`)
	ctx := context.Background()
	got, err := sm.Login(ctx, "fb-9", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "waiting" || got.URL != "https://freebuff.com/login?auth_code=abc&cli_flow=xyz" {
		t.Fatalf("login = %+v, want waiting with the printed URL", got)
	}
	spec, ok := fake.Created["login-fb-9"]
	if !ok || spec.Home != "fb-9" || len(spec.Argv) == 0 || spec.Argv[len(spec.Argv)-1] != "login" {
		t.Fatalf("the login session was created as %+v, want the seat's home and the program's login command", spec)
	}
	again, err := sm.Login(ctx, "fb-9", false)
	if err != nil || again.URL != got.URL {
		t.Fatalf("a second start must reuse the login in progress: %+v %v", again, err)
	}
	if len(fake.Created) != 1 {
		t.Fatalf("a second login session was started: %d sessions", len(fake.Created))
	}
}

func TestSeatsManagedLoginReportsTheSignInAndCleansUp(t *testing.T) {
	sm, fake, root := loginSeat(t, `echo "Open this URL: https://freebuff.com/login?auth_code=abc"; sleep 0.4; echo "Logged in as Nine (nine@example.com)"; sleep 30`)
	ctx := context.Background()
	if _, err := sm.Login(ctx, "fb-9", false); err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(root, "homes", "fb-9", ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(`{"default":{"name":"Nine","email":"nine@example.com","authToken":"TOKEN-NINE"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var got SeatLogin
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var err error
		if got, err = sm.Login(ctx, "fb-9", true); err != nil {
			t.Fatal(err)
		}
		if got.State == "signed_in" {
			break
		}
	}
	if got.State != "signed_in" || got.Email != "nine@example.com" {
		t.Fatalf("login = %+v, want signed_in as nine@example.com", got)
	}
	if ok, _ := fake.Has(ctx, "login-fb-9"); ok {
		t.Fatal("the login session is still running after the sign-in")
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "TOKEN-NINE") {
		t.Fatalf("the login result carries the token: %s", raw)
	}
	if none, _ := sm.Login(ctx, "fb-9", true); none.State != "none" {
		t.Fatalf("polling with no login in progress must not start one: %+v", none)
	}
}

func seatProfilesSetting(t *testing.T, st *store.Store) map[string]json.RawMessage {
	t.Helper()
	set, err := st.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw := map[string]json.RawMessage{}
	if strings.TrimSpace(set.SeatProfiles) != "" {
		if err := json.Unmarshal([]byte(set.SeatProfiles), &raw); err != nil {
			t.Fatal(err)
		}
	}
	return raw
}

func newProfileSeatManager(t *testing.T, queueDir string) (*store.Store, *SeatManager) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fake := &mux.Fake{}
	t.Cleanup(fake.KillAll)
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, QueueDir: queueDir}
	return st, sm
}

func TestSeatProfileDefaultCreateStoresQueueProfile(t *testing.T) {
	queueDir := t.TempDir()
	st, sm := newProfileSeatManager(t, queueDir)
	ctx := context.Background()
	created := store.Seat{Callsign: "fb-9", Session: "sess-fb-9", DesiredState: "stopped"}
	if _, err := sm.Create(ctx, "local", created); err != nil {
		t.Fatal(err)
	}
	raw := seatProfilesSetting(t, st)["fb-9"]
	if len(raw) == 0 {
		t.Fatal("no seat_profiles entry for fb-9")
	}
	var prof seat.Profile
	if err := json.Unmarshal(raw, &prof); err != nil {
		t.Fatal(err)
	}
	if prof.TmuxSession != "sess-fb-9" {
		t.Fatalf("tmux_session = %q, want sess-fb-9", prof.TmuxSession)
	}
	if !strings.HasPrefix(prof.QueueFile, queueDir) || !strings.HasSuffix(prof.QueueFile, "fb-9.md") {
		t.Fatalf("queue_file = %q, want under %s ending fb-9.md", prof.QueueFile, queueDir)
	}
	if len(prof.NudgeTexts) != 0 {
		t.Fatalf("nudge_texts = %q, want none: the owner's list is used", prof.NudgeTexts)
	}
	if len(prof.BusyTexts) != 1 || prof.BusyTexts[0] != "working..." {
		t.Fatalf("busy_texts = %v, want [working...]", prof.BusyTexts)
	}
	if len(prof.HaltTexts) != 3 {
		t.Fatalf("halt_texts = %v, want 3", prof.HaltTexts)
	}
	if prof.ResetCommand != "/new" {
		t.Fatalf("reset_command = %q, want /new", prof.ResetCommand)
	}
	if len(prof.ScreenTexts[seat.ScreenStateIdle]) == 0 || len(prof.ScreenTexts[seat.ScreenStateWorking]) == 0 {
		t.Fatalf("screen_texts = %v, want idle and working texts", prof.ScreenTexts)
	}
	if got := sm.profileFor(ctx, "fb-9"); got.TmuxSession != "sess-fb-9" {
		t.Fatalf("profileFor tmux_session = %q, want sess-fb-9", got.TmuxSession)
	}
}

func TestSeatProfileDefaultKeepsExistingEntry(t *testing.T) {
	queueDir := t.TempDir()
	st, sm := newProfileSeatManager(t, queueDir)
	ctx := context.Background()
	if err := st.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": `{"fb-9":{"tmux_session":"keep-me"}}`}); err != nil {
		t.Fatal(err)
	}
	created := store.Seat{Callsign: "fb-9", Session: "sess-fb-9", DesiredState: "stopped"}
	if _, err := sm.Create(ctx, "local", created); err != nil {
		t.Fatal(err)
	}
	var prof seat.Profile
	if err := json.Unmarshal(seatProfilesSetting(t, st)["fb-9"], &prof); err != nil {
		t.Fatal(err)
	}
	if prof.TmuxSession != "keep-me" {
		t.Fatalf("tmux_session = %q, existing entry was overwritten", prof.TmuxSession)
	}
}

func TestSeatProfileDefaultEmptyQueueDirStoresEmpty(t *testing.T) {
	st, sm := newProfileSeatManager(t, "")
	ctx := context.Background()
	created := store.Seat{Callsign: "fb-9", Session: "sess-fb-9", DesiredState: "stopped"}
	if _, err := sm.Create(ctx, "local", created); err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSpace(string(seatProfilesSetting(t, st)["fb-9"]))
	if raw != "{}" {
		t.Fatalf("seat_profiles entry = %s, want {}", raw)
	}
}

func TestSeatsManagedLoginIsForFreebuffSeats(t *testing.T) {
	sm, _, _ := loginSeat(t, `sleep 30`)
	ctx := context.Background()
	other := store.Seat{Callsign: "x-1", Provider: "something-else", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "bx", Profile: "freebuff", Session: "sess-x", DesiredState: "stopped"}
	if _, err := sm.Create(ctx, "local", other); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.Login(ctx, "x-1", false); err == nil || !strings.Contains(err.Error(), "Freebuff") {
		t.Fatalf("a seat that is not a Freebuff seat must be refused a Freebuff login, got %v", err)
	}
}

// The queue directory of a new seat is created with the seat: a queue file cannot be written into a
// directory that does not exist, and on a fresh install nothing else makes it.
func TestSeatProfileDefaultCreatesTheQueueDirectory(t *testing.T) {
	queueDir := filepath.Join(t.TempDir(), "seat-queues")
	_, sm := newProfileSeatManager(t, queueDir)
	if _, err := sm.Create(context.Background(), "local", store.Seat{Callsign: "fb-9", Session: "sess-fb-9", DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(queueDir); err != nil || !fi.IsDir() {
		t.Fatalf("queue directory %s was not created: %v", queueDir, err)
	}
}

// Two seats of one account may run at the same time on the same node (owner rule:
// up to four seats share one login and home on a node).
func TestSeatsManagedStartAllowsSameAccountOnSameNode(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	for _, cs := range []string{"fb-1", "fb-2"} {
		creds := filepath.Join(root, "homes", cs, ".config", "manicode")
		if err := os.MkdirAll(creds, 0o700); err != nil {
			t.Fatal(err)
		}
		body := `{"default":{"email":"dup@example.com","name":"Dup User"}}`
		if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}
	for _, cs := range []string{"fb-1", "fb-2"} {
		seat := store.Seat{Callsign: cs, Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-" + cs, Profile: "freebuff", Session: "sess-" + cs, DesiredState: "stopped"}
		if cs == "fb-1" {
			seat.DesiredState = "running"
		}
		if _, err := sm.Create(context.Background(), "local", seat); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sm.Start(context.Background(), "local", "fb-2"); err != nil {
		t.Fatalf("a second seat of the same account on the same node must start: %v", err)
	}
	if ok, _ := fake.Has(context.Background(), "sess-fb-2"); !ok {
		t.Fatal("session was not created for the second seat")
	}
}

// The same login live on a paired peer is still refused: one paid login must not be
// used on two machines.
func TestSeatsManagedStartRefusesAccountLiveOnPeer(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(root, "homes", "fb-1", ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"default":{"email":"peer@example.com","name":"Peer User"}}`
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/peer/accounts" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"node":"rockymac","seats":[{"callsign":"fb-peer","account_email":"peer@example.com","running":true}]}`))
	}))
	defer srv.Close()
	if err := st.UpsertPeer(context.Background(), store.Peer{Name: "rockymac", BaseURL: srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{
		Store:       st,
		Mux:         func(context.Context) (mux.Multiplexer, error) { return fake, nil },
		Backoff:     0,
		PeerKeyFunc: func(name string) string { return "k" },
	}
	seat := store.Seat{Callsign: "fb-1", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-1", Profile: "freebuff", Session: "sess-1", DesiredState: "stopped", Node: "local"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	_, err := sm.Start(context.Background(), "local", "fb-1")
	if err == nil {
		t.Fatal("an account live on a peer was not refused")
	}
	if !strings.Contains(err.Error(), "your paid account is in use elsewhere") {
		t.Fatalf("refusal lacks the required text: %v", err)
	}
	if !strings.Contains(err.Error(), "fb-peer") {
		t.Fatalf("refusal does not name the peer's seat: %v", err)
	}
	if ok, _ := fake.Has(context.Background(), "sess-1"); ok {
		t.Fatal("a session was created for the refused seat")
	}
}

// Different accounts both start (no false positive when emails differ).
func TestSeatsManagedStartAllowsDifferentAccounts(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	for _, cs := range []string{"fb-1", "fb-2"} {
		creds := filepath.Join(root, "homes", cs, ".config", "manicode")
		if err := os.MkdirAll(creds, 0o700); err != nil {
			t.Fatal(err)
		}
		email := "user1@example.com"
		if cs == "fb-2" {
			email = "user2@example.com"
		}
		body := `{"default":{"email":"` + email + `","name":"User"}}`
		if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	fake := &mux.Fake{}
	defer fake.KillAll()

	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}

	for _, cs := range []string{"fb-1", "fb-2"} {
		seat := store.Seat{Callsign: cs, Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-" + cs, Profile: "freebuff", Session: "sess-" + cs, DesiredState: "stopped"}
		if cs == "fb-1" {
			seat.DesiredState = "running"
		}
		if _, err := sm.Create(context.Background(), "local", seat); err != nil {
			t.Fatal(err)
		}
	}

	_, err := sm.Start(context.Background(), "local", "fb-2")
	if err != nil {
		t.Fatalf("different accounts should both start: %v", err)
	}
	if ok, _ := fake.Has(context.Background(), "sess-fb-2"); !ok {
		t.Fatal("session was not created for the second seat")
	}
}

// A seat with no known account is not refused.
func TestSeatsManagedStartAllowsNoAccount(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	// No credentials file for fb-1

	fake := &mux.Fake{}
	defer fake.KillAll()

	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}

	seat := store.Seat{Callsign: "fb-1", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-1", Profile: "freebuff", Session: "sess-1", DesiredState: "stopped"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}

	_, err := sm.Start(context.Background(), "local", "fb-1")
	if err != nil {
		t.Fatalf("seat with no account should start: %v", err)
	}
	if ok, _ := fake.Has(context.Background(), "sess-1"); !ok {
		t.Fatal("session was not created")
	}
}

// A no-account seat starts alongside a live-account holder (exemption tested in required scenario).
func TestSeatsManagedStartNoAccountBesideLiveAccount(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	// fb-1 has an account
	creds := filepath.Join(root, "homes", "fb-1", ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"default":{"email":"live@example.com","name":"Live User"}}`
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// fb-2 has NO credentials file

	fake := &mux.Fake{}
	defer fake.KillAll()

	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0}

	// Create fb-1 with account, running
	seat1 := store.Seat{Callsign: "fb-1", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-1", Profile: "freebuff", Session: "sess-1", DesiredState: "running"}
	if _, err := sm.Create(context.Background(), "local", seat1); err != nil {
		t.Fatal(err)
	}
	// Create fb-2 without account, stopped
	seat2 := store.Seat{Callsign: "fb-2", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-2", Profile: "freebuff", Session: "sess-2", DesiredState: "stopped"}
	if _, err := sm.Create(context.Background(), "local", seat2); err != nil {
		t.Fatal(err)
	}

	// Start fb-2 (no account) - should succeed even though fb-1 has a live account
	_, err := sm.Start(context.Background(), "local", "fb-2")
	if err != nil {
		t.Fatalf("no-account seat should start beside live-account holder: %v", err)
	}
	if ok, _ := fake.Has(context.Background(), "sess-2"); !ok {
		t.Fatal("session was not created for no-account seat")
	}
}

// The check is this node against every other node, not one named pair: with three nodes, the login live on the third is
// still refused, and a peer that holds a different login does not matter.
func TestSeatsManagedStartRefusesAccountLiveOnAnyOfSeveralPeers(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(root, "homes", "fb-1", ".config", "manicode")
	if err := os.MkdirAll(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(creds, "credentials.json"), []byte(`{"default":{"email":"shared@example.com","name":"S"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	peer := func(node, email string, running bool) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/peer/accounts" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"node":%q,"seats":[{"callsign":"fb-%s","account_email":%q,"running":%v}]}`, node, node, email, running)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for name, url := range map[string]string{
		"node-a": peer("node-a", "other@example.com", true),
		"node-b": peer("node-b", "shared@example.com", true),
	} {
		if err := st.UpsertPeer(context.Background(), store.Peer{Name: name, BaseURL: url, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	fake := &mux.Fake{}
	defer fake.KillAll()
	sm := &SeatManager{
		Store:       st,
		Mux:         func(context.Context) (mux.Multiplexer, error) { return fake, nil },
		PeerKeyFunc: func(name string) string { return "k" },
	}
	seat := store.Seat{Callsign: "fb-1", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-1", Profile: "freebuff", Session: "sess-1", DesiredState: "stopped", Node: "local"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	_, err := sm.Start(context.Background(), "local", "fb-1")
	if err == nil || !strings.Contains(err.Error(), "fb-node-b") {
		t.Fatalf("err = %v, want a refusal naming the seat on node-b", err)
	}
	if ok, _ := fake.Has(context.Background(), "sess-1"); ok {
		t.Fatal("a refused seat was started")
	}
}

// errorAfterCreateMux starts the session through Fake.Create and then reports a create failure.
type errorAfterCreateMux struct {
	*mux.Fake
}

func (m *errorAfterCreateMux) Create(ctx context.Context, s mux.Spec) error {
	if err := m.Fake.Create(ctx, s); err != nil {
		return err
	}
	return errors.New("simulated create failure")
}

// A start that fails after the session was launched must stop that session, not leave it running.
func TestSeatsManagedStartStopsSessionWhenCreateFails(t *testing.T) {
	st, _ := store.Open(t.TempDir() + "/t.db")
	defer st.Close()
	fake := &mux.Fake{}
	defer fake.KillAll()
	mx := &errorAfterCreateMux{Fake: fake}
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return mx, nil }, Backoff: 0}
	seat := store.Seat{Callsign: "fb-9", Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), Backend: "b-9", Profile: "freebuff", Session: "sess-9", DesiredState: "stopped", Node: "local"}
	if _, err := sm.Create(context.Background(), "local", seat); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.Start(context.Background(), "local", "fb-9"); err == nil {
		t.Fatal("expected Start to fail when Create fails")
	}
	if ok, _ := fake.Has(context.Background(), "sess-9"); ok {
		t.Fatal("a session launched by a failed start was left running")
	}
}
