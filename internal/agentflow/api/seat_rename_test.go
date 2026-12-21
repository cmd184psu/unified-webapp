package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func renameManager(t *testing.T) (*store.Store, *SeatManager, *mux.Fake, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fake := &mux.Fake{}
	t.Cleanup(fake.KillAll)
	queueDir := t.TempDir()
	sm := &SeatManager{Store: st, Mux: func(context.Context) (mux.Multiplexer, error) { return fake, nil }, Backoff: 0, QueueDir: queueDir, Actor: "t"}
	return st, sm, fake, queueDir
}

// A renamed seat keeps its login: the seat's home is named for the callsign, so the profile
// pins the old name as its home, and the session and queue file follow the new name.
func TestSeatsManagedRenameKeepsTheLoginAndMovesTheQueueFile(t *testing.T) {
	st, sm, fake, queueDir := renameManager(t)
	ctx := context.Background()
	if _, err := sm.Create(ctx, "local", store.Seat{Callsign: "fb-3", Provider: "freebuff", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}
	oldQueue := filepath.Join(queueDir, "fb-3.md")
	if err := os.WriteFile(oldQueue, []byte("the owner's brief\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := sm.Rename(ctx, "local", "fb-3", "fb-3a")
	if err != nil {
		t.Fatal(err)
	}
	if got.Callsign != "fb-3a" || got.Backend != "fb-3a" || got.Session != "fb-3a" || got.Profile != "fb-3a" {
		t.Fatalf("renamed seat = %+v", got)
	}
	if _, err := st.GetSeat(ctx, "fb-3"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old seat still there: %v", err)
	}
	prof := sm.profileFor(ctx, "fb-3a")
	if prof.TmuxSession != "fb-3a" {
		t.Fatalf("profile session = %q, want fb-3a", prof.TmuxSession)
	}
	if want := filepath.Join(queueDir, "fb-3a.md"); prof.QueueFile != want {
		t.Fatalf("profile queue file = %q, want %q", prof.QueueFile, want)
	}
	if prof.Home != "fb-3" {
		t.Fatalf("profile home = %q, want the old name fb-3 so the login stays", prof.Home)
	}
	if b, err := os.ReadFile(filepath.Join(queueDir, "fb-3a.md")); err != nil || string(b) != "the owner's brief\n" {
		t.Fatalf("queue file not moved: %q, %v", b, err)
	}
	if _, err := os.Stat(oldQueue); !os.IsNotExist(err) {
		t.Fatalf("old queue file still there: %v", err)
	}
	if sm.homeFor(ctx, "fb-3a") != "fb-3" {
		t.Fatalf("home = %q, want fb-3", sm.homeFor(ctx, "fb-3a"))
	}
	if _, err := sm.Start(ctx, "local", "fb-3a"); err != nil {
		t.Fatal(err)
	}
	if h := fake.Created["fb-3a"].Home; h != "fb-3" {
		t.Fatalf("the renamed seat started with home %q, want fb-3 (its login)", h)
	}
}

func TestSeatsManagedRenameKeepsAHomeTheProfileAlreadyNames(t *testing.T) {
	st, sm, _, _ := renameManager(t)
	ctx := context.Background()
	if _, err := sm.Create(ctx, "local", store.Seat{Callsign: "fb-3", Provider: "freebuff", Workdir: t.TempDir(), DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}
	set, _ := st.GetSettings(ctx)
	var profiles map[string]map[string]any
	if err := json.Unmarshal([]byte(set.SeatProfiles), &profiles); err != nil {
		t.Fatal(err)
	}
	profiles["fb-3"]["home"] = "shared-login"
	raw, _ := json.Marshal(profiles)
	if err := st.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": string(raw)}); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.Rename(ctx, "local", "fb-3", "fb-3a"); err != nil {
		t.Fatal(err)
	}
	if h := sm.profileFor(ctx, "fb-3a").Home; h != "shared-login" {
		t.Fatalf("home = %q, want the one the profile already named", h)
	}
}

func TestSeatsManagedRenameIsRefusedWhileTheSeatRuns(t *testing.T) {
	st, sm, fake, _ := renameManager(t)
	ctx := context.Background()
	if _, err := sm.Create(ctx, "local", store.Seat{Callsign: "fb-3", Provider: "freebuff", Command: []string{"/bin/sleep", "30"}, Workdir: t.TempDir(), DesiredState: "running"}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := fake.Has(ctx, "fb-3"); !ok {
		t.Fatal("the seat did not start")
	}
	_, err := sm.Rename(ctx, "local", "fb-3", "fb-3a")
	if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "stop") {
		t.Fatalf("rename of a running seat = %v, want a conflict that says to stop it", err)
	}
	if _, err := st.GetSeat(ctx, "fb-3"); err != nil {
		t.Fatalf("the seat moved anyway: %v", err)
	}
	// a stopped record whose session is still live is running too
	if _, err := sm.Stop(ctx, "local", "fb-3"); err != nil {
		t.Fatal(err)
	}
	if err := fake.Create(ctx, mux.Spec{Name: "fb-3", Argv: []string{"/bin/sleep", "30"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.Rename(ctx, "local", "fb-3", "fb-3a"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("rename with a live session = %v, want ErrConflict", err)
	}
}

func TestSeatsManagedRenameOnlyHandlesTheLocalNode(t *testing.T) {
	_, sm, _, _ := renameManager(t)
	ctx := context.Background()
	if _, err := sm.Create(ctx, "local", store.Seat{Callsign: "fb-3", Provider: "freebuff", Workdir: t.TempDir(), DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.Rename(ctx, "elsewhere", "fb-3", "fb-3a"); err == nil || !strings.Contains(err.Error(), "local") {
		t.Fatalf("rename on another node = %v, want a refusal that names the local node", err)
	}
}

func TestSeatsManagedRenameRoute(t *testing.T) {
	st, _, m := newManagedSeatAPI(t)
	workdir := t.TempDir()
	mk := func(name, state string) {
		code, raw := managedRequest(t, m, "POST", "/api/seats/managed", store.Seat{Callsign: name, Provider: "freebuff", Command: []string{"/bin/sleep", "30"}, Workdir: workdir, DesiredState: state})
		if code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", name, code, raw)
		}
	}
	mk("cs", "stopped")
	mk("busy", "running")

	code, raw := managedRequest(t, m, "POST", "/api/seats/managed/cs/rename", map[string]string{"to": "cs2"})
	if code != http.StatusOK {
		t.Fatalf("rename = %d %s", code, raw)
	}
	var ms ManagedSeat
	if err := json.Unmarshal(raw, &ms); err != nil || ms.Callsign != "cs2" || ms.Backend != "cs2" {
		t.Fatalf("response = %s, %v", raw, err)
	}
	if code, _ := managedRequest(t, m, "GET", "/api/seats/managed/cs?node=local", nil); code != http.StatusNotFound {
		t.Fatalf("old name = %d, want 404", code)
	}
	if code, _ := managedRequest(t, m, "GET", "/api/seats/managed/cs2?node=local", nil); code != http.StatusOK {
		t.Fatalf("new name = %d, want 200", code)
	}
	if code, raw := managedRequest(t, m, "POST", "/api/seats/managed/nope/rename", map[string]string{"to": "x"}); code != http.StatusNotFound {
		t.Fatalf("unknown seat = %d %s, want 404", code, raw)
	}
	if code, raw := managedRequest(t, m, "POST", "/api/seats/managed/busy/rename", map[string]string{"to": "busy2"}); code != http.StatusConflict {
		t.Fatalf("running seat = %d %s, want 409", code, raw)
	}
	if code, raw := managedRequest(t, m, "POST", "/api/seats/managed/cs2/rename", map[string]string{"to": "bad name"}); code != http.StatusBadRequest {
		t.Fatalf("bad name = %d %s, want 400", code, raw)
	}
	if code, raw := managedRequest(t, m, "POST", "/api/seats/managed/cs2/rename", map[string]string{"to": "busy"}); code != http.StatusConflict {
		t.Fatalf("taken name = %d %s, want 409", code, raw)
	}
	if code, raw := managedRequest(t, m, "POST", "/api/seats/managed/cs2/rename", map[string]string{}); code != http.StatusBadRequest {
		t.Fatalf("no name = %d %s, want 400", code, raw)
	}
	if _, err := st.GetSeat(context.Background(), "cs2"); err != nil {
		t.Fatal(err)
	}
}
