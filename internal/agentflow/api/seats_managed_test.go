package api

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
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

// The seats page shows who each seat is signed in as: the email in the login file of the seat's
// own home. Only the email and name are read; the token never leaves the file.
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
