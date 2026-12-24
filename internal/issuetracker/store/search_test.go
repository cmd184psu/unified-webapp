package store

import (
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/db"
)

// searchFixture has two teams, UNIFIED and FS3, with ten issues each (numbers 1 to 10), plus one FS3
// issue whose text mentions "7" and one UNIFIED issue whose text mentions the identifier UNIFIED-7.
type searchFixture struct {
	st             *Store
	unified, fs3   string
	proseMentions7 string
}

func newSearchFixture(t *testing.T) *searchFixture {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	st := New(database)
	u, err := st.CreateTeam("UNIFIED", "unified-webapp", "#888888")
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.CreateTeam("FS3", "FreeSociety3", "#888888")
	if err != nil {
		t.Fatal(err)
	}
	mk := func(team, title, desc string) {
		t.Helper()
		if _, err := st.CreateIssue(IssueInput{TeamID: &team, Title: &title, Description: &desc}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 10; i++ {
		mk(u.ID, "unified filler issue", "")
		mk(f.ID, "fs3 filler issue", "")
	}
	mk(f.ID, "Production queue drops items", "seen again after 7 turns")
	mk(u.ID, "Notify when a task halts", "the same fault as UNIFIED-7 but unattended")
	return &searchFixture{st: st, unified: u.ID, fs3: f.ID}
}

func idents(t *testing.T, st *Store, f IssueFilter) []string {
	t.Helper()
	got, err := st.ListIssues(f)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, i := range got {
		out = append(out, i.Identifier)
	}
	return out
}

// A bare number puts the issues with that number first, in every team; text matches follow.
func TestSearchByNumberListsThatNumberFirst(t *testing.T) {
	fx := newSearchFixture(t)
	got := idents(t, fx.st, IssueFilter{Search: "7"})
	if len(got) < 3 {
		t.Fatalf("got %v", got)
	}
	first := map[string]bool{got[0]: true, got[1]: true}
	if !first["UNIFIED-7"] || !first["FS3-7"] {
		t.Fatalf("the two issues numbered 7 come first, got %v", got[:4])
	}
	rest := strings.Join(got[2:], " ")
	for _, want := range []string{"FS3-11", "UNIFIED-11"} {
		if !strings.Contains(rest, want) {
			t.Errorf("text matches for 7 should follow the number match: %s missing from %v", want, got)
		}
	}
}

// The identifier in any usual spelling finds exactly that issue first.
func TestSearchByIdentifierFindsThatIssueFirst(t *testing.T) {
	fx := newSearchFixture(t)
	for _, q := range []string{"UNIFIED-7", "unified-7", "Unified 7", "unified7", "#7 unified", "  unified-7  "} {
		got := idents(t, fx.st, IssueFilter{Search: q})
		if len(got) == 0 || got[0] != "UNIFIED-7" {
			t.Errorf("search %q: first hit %v, want UNIFIED-7", q, got)
		}
	}
	got := idents(t, fx.st, IssueFilter{Search: "fs3-7"})
	if len(got) == 0 || got[0] != "FS3-7" {
		t.Errorf("search fs3-7: first hit %v, want FS3-7", got)
	}
	// the other team's issue 7 is not a hit for a spelled-out identifier
	for _, id := range idents(t, fx.st, IssueFilter{Search: "unified-7"}) {
		if id == "FS3-7" {
			t.Errorf("unified-7 also returned FS3-7")
		}
	}
}

// Prose that mentions the identifier is still found, after the issue itself.
func TestSearchByIdentifierAlsoFindsProseMentions(t *testing.T) {
	fx := newSearchFixture(t)
	got := idents(t, fx.st, IssueFilter{Search: "UNIFIED-7"})
	if len(got) < 2 || got[0] != "UNIFIED-7" || got[1] != "UNIFIED-11" {
		t.Fatalf("got %v, want UNIFIED-7 then the issue that mentions it (UNIFIED-11)", got)
	}
}

// A project (team) filter narrows a number search to that team.
func TestSearchByNumberRespectsTheTeamFilter(t *testing.T) {
	fx := newSearchFixture(t)
	got := idents(t, fx.st, IssueFilter{Search: "7", TeamID: fx.unified})
	if len(got) == 0 || got[0] != "UNIFIED-7" {
		t.Fatalf("got %v", got)
	}
	for _, id := range got {
		if strings.HasPrefix(id, "FS3-") {
			t.Fatalf("team filter leaked %s in %v", id, got)
		}
	}
}

func TestSearchByWordsStillWorksAndIsCaseBlind(t *testing.T) {
	fx := newSearchFixture(t)
	got := idents(t, fx.st, IssueFilter{Search: "NOTIFY WHEN"})
	if len(got) != 1 || got[0] != "UNIFIED-11" {
		t.Fatalf("got %v", got)
	}
	if got := idents(t, fx.st, IssueFilter{Search: "no such words anywhere"}); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if got := idents(t, fx.st, IssueFilter{Search: "999"}); len(got) != 0 {
		t.Fatalf("a number nothing has returned %v", got)
	}
}

func TestEmptySearchKeepsTheUsualOrder(t *testing.T) {
	fx := newSearchFixture(t)
	if n := len(idents(t, fx.st, IssueFilter{})); n != 22 {
		t.Fatalf("all issues: %d, want 22", n)
	}
}

// When several teams have an issue with the searched number, the newest comes first: that is the one
// being worked on now.
func TestSearchByNumberPutsTheNewestIssueWithThatNumberFirst(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	st := New(database)
	old, _ := st.CreateTeam("OLD", "older project", "#888888")
	recent, _ := st.CreateTeam("NEW", "newer project", "#888888")
	title := "an issue"
	for _, team := range []string{old.ID, recent.ID} { // OLD-1 is created before NEW-1
		team := team
		if _, err := st.CreateIssue(IssueInput{TeamID: &team, Title: &title}); err != nil {
			t.Fatal(err)
		}
	}
	got := idents(t, st, IssueFilter{Search: "1"})
	if len(got) != 2 || got[0] != "NEW-1" || got[1] != "OLD-1" {
		t.Fatalf("got %v, want NEW-1 then OLD-1", got)
	}
}
