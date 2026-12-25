package research

import (
	"slices"
	"strings"
	"testing"
)

const goodNote = `# How prices work

The shop asks one function for every price.

- [confirmed] The price doubles above level 3. {demo:0x100000460}
- [partial] Level 0 is free, but one branch is unclear. {rules.txt:14-20} {demo:0x100000470}
- [guess] The seven is a handling fee. {rules.txt:3}
- [not found] A discount for members. Tried: every caller of price, and the word "member" in rules.txt.
- An ordinary list item.
- [A link](other.md) is not a claim.
`

func TestReadNoteFindsEveryClaim(t *testing.T) {
	claims, problems := ReadNote(goodNote)
	if len(problems) != 0 {
		t.Fatalf("problems in a good note: %v", problems)
	}
	if len(claims) != 4 {
		t.Fatalf("got %d claims, want 4: %+v", len(claims), claims)
	}
	first := claims[0]
	if first.Mark != Confirmed || first.Line != 5 || first.Text != "The price doubles above level 3." {
		t.Errorf("first claim read wrongly: %+v", first)
	}
	want := []Place{{Source: "rules.txt", From: 14, To: 20}, {Source: "demo", Address: "0x100000470"}}
	if !slices.Equal(claims[1].Places, want) {
		t.Errorf("places %+v, want %+v", claims[1].Places, want)
	}
	if claims[3].Mark != NotFound || len(claims[3].Places) != 0 {
		t.Errorf("a thing not found was read wrongly: %+v", claims[3])
	}
}

func TestReadNoteSaysWhatIsWrong(t *testing.T) {
	cases := []struct{ name, note, want string }{
		{"no claims", "# Title\n\nPrices are odd.\n", "no claim"},
		{"no place", "- [confirmed] The price doubles.\n", "line 1"},
		{"unknown mark", "- [sure] The price doubles. {demo:0x10}\n", "[sure]"},
		{"bad place", "- [guess] The price doubles. {demo:near the end}\n", "{demo:near the end}"},
		{"lines backwards", "- [guess] The price doubles. {rules.txt:9-3}\n", "{rules.txt:9-3}"},
		{"line zero", "- [guess] The price doubles. {rules.txt:0}\n", "{rules.txt:0}"},
		{"nothing tried", "- [not found] A discount.\n", "tried"},
		{"no words", "- [confirmed] {demo:0x10}\n", "says nothing"},
		{"part of an address", "- [guess] The price is at `0x...c0`. {demo:0x10}\n", "0x...c0 in full"},
	}
	for _, c := range cases {
		_, problems := ReadNote(c.note)
		if len(problems) != 1 || !strings.Contains(problems[0], c.want) {
			t.Errorf("%s: problems %q, want one with %q", c.name, problems, c.want)
		}
	}
}

func TestLowerOnlyEverLowersAMark(t *testing.T) {
	note, lowered := Lower(goodNote, 5, Partial, "Level 3 itself was not read.")
	if !lowered || !strings.Contains(note, "- [partial] The price doubles above level 3. {demo:0x100000460}\n  - Review: Level 3 itself was not read.\n") {
		t.Errorf("the mark was not lowered:\n%s", note)
	}
	if same, lowered := Lower(goodNote, 7, Confirmed, "Looks right."); lowered || same != goodNote {
		t.Error("a guess was raised to confirmed")
	}
	if same, lowered := Lower(goodNote, 8, Guess, "Hm."); lowered || same != goodNote {
		t.Error("a thing not found has no mark to lower")
	}
	if same, lowered := Lower(goodNote, 3, Guess, "Hm."); lowered || same != goodNote {
		t.Error("a line that is no claim was changed")
	}
}

func TestLowerKeepsLineNumbersUsableFromTheEnd(t *testing.T) {
	note, _ := Lower(goodNote, 6, Guess, "Only one\nbranch was read.")
	note, _ = Lower(note, 5, Guess, "Not read.")
	claims, problems := ReadNote(note)
	if len(problems) != 0 || len(claims) != 4 || claims[0].Mark != Guess || claims[1].Mark != Guess {
		t.Errorf("claims after two changes: %+v, problems %v", claims, problems)
	}
	if !strings.Contains(note, "Review: Only one branch was read.") {
		t.Errorf("a reason must stay on one line:\n%s", note)
	}
}

// Models double the braces now and then. The place is still clear, so the note is not sent back for it.
func TestAPlaceInDoubledBracesIsRead(t *testing.T) {
	claims, problems := ReadNote("- [confirmed] Two parts. {{demo:0x10}} {{rules.txt:3-4}} {demo:0x20}\n")
	if len(problems) != 0 || len(claims) != 1 {
		t.Fatalf("claims %+v, problems %q", claims, problems)
	}
	want := []Place{{Source: "demo", Address: "0x10"}, {Source: "rules.txt", From: 3, To: 4}, {Source: "demo", Address: "0x20"}}
	if !slices.Equal(claims[0].Places, want) || claims[0].Text != "Two parts." {
		t.Errorf("text %q, places %+v", claims[0].Text, claims[0].Places)
	}
}

// A note goes into the project and may be published. Where the folders lie on this computer is nobody's business,
// and the short name is found just as well.
func TestANoteNamesNoFoldersOfThisComputer(t *testing.T) {
	note := "Read in `/data/game/bin/demo`.\n- [confirmed] It doubles. {/data/game/rules.txt:14} {/data/game/bin/demo:0x10} {/data/lone.txt:3}\n- [guess] {src/a.go:1}\n"
	want := "Read in `bin/demo`.\n- [confirmed] It doubles. {rules.txt:14} {bin/demo:0x10} {lone.txt:3}\n- [guess] {src/a.go:1}\n"
	if got := ShortNames(note, []string{"/data/game", "/data/lone.txt"}); got != want {
		t.Errorf("got\n%s", got)
	}
}
