package store

import (
	"context"
	"testing"
	"time"
)

func TestLimitHomeUsedUpPersists(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	now := time.Unix(1_800_000_000, 0)
	until := now.Add(2 * time.Hour).UnixMilli()
	banner := "› DeepSeek V4.1 Flash Fast • 1M context"

	if err := s.NoteHomeUsedUp(ctx, "home-a", banner, until, RefusalHours, now); err != nil {
		t.Fatalf("note home used up: %v", err)
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()

	// The refusal is still there after a restart.
	list, err := s2.ListHomeUsedUp(ctx)
	if err != nil {
		t.Fatalf("list after reopen: %v", err)
	}
	if len(list) != 1 || list[0].Home != "home-a" || list[0].Model != "DeepSeek V4.1 Flash Fast" ||
		list[0].Until != until || list[0].Reason != RefusalHours || list[0].Since != now.UnixMilli() {
		t.Fatalf("after reopen = %+v", list)
	}

	// It is active before the time it is back and gone at that time.
	active, err := s2.ActiveHomeUsedUp(ctx, "home-a", now.Add(time.Hour))
	if err != nil || len(active) != 1 {
		t.Fatalf("active before until = %+v, %v", active, err)
	}
	active, err = s2.ActiveHomeUsedUp(ctx, "home-a", time.UnixMilli(until))
	if err != nil || len(active) != 0 {
		t.Fatalf("active at until = %+v, %v", active, err)
	}

	// A new refusal after it expired replaces the expired row.
	later := time.UnixMilli(until).Add(time.Minute)
	beamUntil := later.Add(3 * time.Hour).UnixMilli()
	if err := s2.NoteHomeUsedUp(ctx, "home-a", "Beam 1.0", beamUntil, RefusalDailyLimit, later); err != nil {
		t.Fatalf("note after expiry: %v", err)
	}
	list, err = s2.ListHomeUsedUp(ctx)
	if err != nil || len(list) != 1 || list[0].Model != "Beam 1.0" || list[0].Until != beamUntil || list[0].Since != later.UnixMilli() {
		t.Fatalf("after re-record = %+v, %v", list, err)
	}

	// Another store takes the whole list.
	other, _ := openTemp(t)
	if err := other.ReplaceHomeUsedUp(ctx, list); err != nil {
		t.Fatalf("replace: %v", err)
	}
	got, err := other.ListHomeUsedUp(ctx)
	if err != nil || len(got) != 1 || got[0] != list[0] {
		t.Fatalf("replaced = %+v, %v", got, err)
	}

	// An hours refusal covers every DeepSeek form; a daily limit covers one model.
	if m := RefusedRecordModel("DeepSeek V4.1 Flash", RefusalHours); m != "DeepSeek" {
		t.Fatalf("hours record = %q, want DeepSeek", m)
	}
	if m := RefusedRecordModel("DeepSeek V4.1 Flash", RefusalDailyLimit); m != "DeepSeek V4.1 Flash" {
		t.Fatalf("daily record = %q, want DeepSeek V4.1 Flash", m)
	}
	if !HomeModelMatches("DeepSeek", "DeepSeek V4.1 Flash") ||
		!HomeModelMatches("DeepSeek", "DeepSeek V4.1 Flash Efficient") ||
		!HomeModelMatches("DeepSeek", "DeepSeek V4.1 Flash Fast") ||
		!HomeModelMatches("DeepSeek V4.1 Flash", "DeepSeek V4.1 Flash Efficient") {
		t.Fatal("hours refusal must cover the DeepSeek forms")
	}
	if HomeModelMatches("DeepSeek V4.1 Flash", "DeepSeek V4.1 Flash Fast") ||
		HomeModelMatches("Beam 1.0", "Solar Pro 4") ||
		HomeModelMatches("", "Beam 1.0") {
		t.Fatal("unrelated models must not match")
	}

	// A home's seat is sent back to the cleared model.
	seat := Seat{Callsign: "cs", Provider: "freebuff", Workdir: "/w", Backend: "fb-1", Profile: "p-1", Session: "cs", DesiredState: "stopped"}
	if err := s2.CreateSeat(ctx, "t", seat); err != nil {
		t.Fatalf("create seat: %v", err)
	}
	if err := s2.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": `{"p-1":{"home":"home-a"}}`}); err != nil {
		t.Fatalf("set profiles: %v", err)
	}
	seats, err := s2.ListSeats(ctx)
	if err != nil {
		t.Fatalf("list seats: %v", err)
	}
	if got := SeatHome(seats, `{"p-1":{"home":"home-a"}}`, "fb-1"); got != "home-a" {
		t.Fatalf("seat home = %q, want home-a", got)
	}
	if got := SeatHome(seats, "", "fb-x"); got != "fb-x" {
		t.Fatalf("unknown seat home = %q, want fb-x", got)
	}

	deepseekUntil := later.Add(4 * time.Hour).UnixMilli()
	refused := RefusedRecordModel("DeepSeek V4.1 Flash", RefusalHours)
	if err := s2.NoteHomeUsedUp(ctx, "home-a", refused, deepseekUntil, RefusalHours, later); err != nil {
		t.Fatalf("note deepseek: %v", err)
	}
	if err := s2.NoteSeatRefused(ctx, "fb-1", refused, deepseekUntil); err != nil {
		t.Fatalf("note seat refused: %v", err)
	}
	st, err := s2.GetSeatModelState(ctx, "fb-1")
	if err != nil || st.RefusedModel != "DeepSeek" || st.RefusedUntil != deepseekUntil || !st.Reclaim || st.Model != "DeepSeek" {
		t.Fatalf("state after refusal = %+v, %v", st, err)
	}
	removed, err := s2.ClearHomeUsedUp(ctx, "home-a", "DeepSeek")
	if err != nil || !removed {
		t.Fatalf("clear = %v, %v", removed, err)
	}
	st, err = s2.GetSeatModelState(ctx, "fb-1")
	if err != nil || st.RefusedModel != "" || !st.Reclaim {
		t.Fatalf("state after clear = %+v, %v", st, err)
	}
	list, err = s2.ActiveHomeUsedUp(ctx, "home-a", later)
	if err != nil {
		t.Fatalf("active after clear: %v", err)
	}
	for _, r := range list {
		if r.Model == "DeepSeek" {
			t.Fatalf("cleared refusal still active: %+v", r)
		}
	}

	// The seat model helpers keep one last model per seat.
	if err := s2.SetSeatLastModel(ctx, "fb-1", "Beam 1.0"); err != nil {
		t.Fatalf("set last model: %v", err)
	}
	st, err = s2.GetSeatModelState(ctx, "fb-1")
	if err != nil || st.Model != "Beam 1.0" || st.RefusedModel != "" || st.Reclaim {
		t.Fatalf("state after set = %+v, %v", st, err)
	}
	if err := s2.NoteSeatSessionEnded(ctx, "fb-1"); err != nil {
		t.Fatalf("note session ended: %v", err)
	}
	st, err = s2.GetSeatModelState(ctx, "fb-1")
	if err != nil || st.Model != "Beam 1.0" || st.RefusedModel != "" || !st.Reclaim {
		t.Fatalf("state after session end = %+v, %v", st, err)
	}
	states, err := s2.SeatModelStates(ctx)
	if err != nil || states["fb-1"] != st {
		t.Fatalf("states = %+v, %v", states, err)
	}
	missing, err := s2.GetSeatModelState(ctx, "nope")
	if err != nil || missing.Model != "" || missing.Reclaim {
		t.Fatalf("missing state = %+v, %v", missing, err)
	}

	if got := AllowedSeatModels(true); len(got) != 3 || got[0] != "DeepSeek V4.1 Flash Fast" {
		t.Fatalf("fast models = %v", got)
	}
	if got := AllowedSeatModels(false); len(got) != 3 || got[0] != "DeepSeek V4.1 Flash" {
		t.Fatalf("models = %v", got)
	}
	if !IsApprovedSeatModel("DeepSeek V4.1 Flash Efficient") || !IsApprovedSeatModel("Beam 1.0") || IsApprovedSeatModel("Other 2.0") {
		t.Fatal("approved model check is wrong")
	}
	if !IsSolarModel("Solar Pro 4") || SeatModelFamily("Beam 1.0") != "beam" || SeatModelFamily("Unknown 1") != "Unknown 1" {
		t.Fatal("model family check is wrong")
	}
}
