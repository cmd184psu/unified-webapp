package research

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAnswersAreSplitByAddress(t *testing.T) {
	got := Answers("INFO starting\n=== 0x10\nint price()\n{\n}\n=== 0x20\n\n=== 0x30\nint tax()\n")
	if len(got) != 2 || got["0x10"] != "int price()\n{\n}" || got["0x30"] != "int tax()" {
		t.Errorf("answers = %q", got)
	}
}

func TestAddressesAreAskedForOncePerProgram(t *testing.T) {
	r, _, root := readerFor(t)
	file, err := r.find("bin/demo")
	if err != nil {
		t.Fatal(err)
	}
	claims := []Claim{
		{Places: []Place{{Source: "bin/demo", Address: "0x10"}, {Source: "rules.txt", From: 1, To: 1}}},
		{Places: []Place{{Source: "bin/demo", Address: "0x20"}, {Source: "rules.txt", Address: "0x30"}, {Source: "gone", Address: "0x40"}}},
		{Places: []Place{{Source: filepath.Join(root, "game", "bin", "demo"), Address: "0x50"}, {Source: "bin/demo", Address: "0x10"}}},
	}
	if got := r.AddressesIn(claims, file); !slices.Equal(got, []string{"0x10", "0x20", "0x50"}) {
		t.Errorf("addresses of demo = %v", got)
	}
}

func TestEvidenceStandsUnderItsClaim(t *testing.T) {
	r, _, _ := readerFor(t)
	note := "- [confirmed] Two comes second. {rules.txt:2}\n- [guess] Prices exist. {bin/demo:0x10}\n- [not found] Taxes. Tried: rules.txt.\n"
	claims, _ := ReadNote(note)
	ev, err := Gather(context.Background(), r, claims)
	if err != nil || len(ev.Problems) != 0 {
		t.Fatalf("%v, problems %v", err, ev.Problems)
	}
	for _, want := range []string{"### Line 1 [confirmed]", "Two comes second.", "{rules.txt:2}", "2  two", "### Line 2 [guess]", "int price", "### Line 3 [not found]"} {
		if !strings.Contains(ev.Text, want) {
			t.Errorf("the evidence lacks %q:\n%s", want, ev.Text)
		}
	}
	if len(ev.Code) != 1 || !strings.Contains(ev.Code[0], "int price") {
		t.Errorf("code shown = %q", ev.Code)
	}
}

// longProgram answers with a long function.
type longProgram struct{}

func (longProgram) ShowAddress(context.Context, string, string) (string, error) {
	return "first line\n" + strings.Repeat("another line\n", 200) + "last line", nil
}

// The work reviewer sees the start of a long answer. The check for copied code still gets all of it.
func TestALongAnswerIsCutForTheReviewer(t *testing.T) {
	r, _, _ := readerFor(t)
	r.Program, r.MostLines = longProgram{}, 5
	claims, _ := ReadNote("- [confirmed] It is long. {bin/demo:0x10}\n")
	ev, err := Gather(context.Background(), r, claims)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ev.Text, "first line") || !strings.Contains(ev.Text, "(197 more lines)") || strings.Contains(ev.Text, "last line") {
		t.Errorf("the evidence is not cut to 5 lines:\n%s", ev.Text)
	}
	if len(ev.Code) != 1 || !strings.HasSuffix(ev.Code[0], "last line") {
		t.Error("the check for copied code does not get the whole answer")
	}
}

// Many claims cite the same function. Its code stands once, and the later claims say where.
func TestAPlaceIsShownOnce(t *testing.T) {
	r, _, _ := readerFor(t)
	claims, _ := ReadNote("- [confirmed] It adds. {bin/demo:0x10}\n- [confirmed] It returns. {bin/demo:0x10}\n- [confirmed] One. {rules.txt:1} {bin/demo:0x10}\n")
	ev, err := Gather(context.Background(), r, claims)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(ev.Text, "int price"); n != 1 {
		t.Errorf("the function is shown %d times:\n%s", n, ev.Text)
	}
	if n := strings.Count(ev.Text, "{bin/demo:0x10}: shown under line 1"); n != 2 {
		t.Errorf("%d claims say where the function is shown, want 2:\n%s", n, ev.Text)
	}
	if len(ev.Code) != 1 {
		t.Errorf("the check for copied code gets the function %d times", len(ev.Code))
	}
}

func TestEvidenceNamesEveryPlaceThatIsMissing(t *testing.T) {
	r, _, _ := readerFor(t)
	claims, _ := ReadNote("- [confirmed] A. {rules.txt:99}\n- [confirmed] B. {rules.txt:1}\n- [guess] C. {bin/demo:0x99}\n")
	ev, err := Gather(context.Background(), r, claims)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Problems) != 2 || !strings.HasPrefix(ev.Problems[0], "line 1: ") || !strings.HasPrefix(ev.Problems[1], "line 3: ") {
		t.Errorf("problems = %q", ev.Problems)
	}
}

func TestANoteMayNotRepeatTheProgramsCode(t *testing.T) {
	code := []string{"int price(int base, int level)\n{\n  int result = base + level * 5;\n  if (level > 3)\n    result = base * 2 + 7;\n  return result;\n}"}
	copied := "# Prices\n\n```\nint result = base + level * 5;\nif (level > 3)\nresult = base * 2 + 7;\n```\n"
	if got := Copied(copied, code); got != 4 {
		t.Errorf("copied code was found at line %d, want 4", got)
	}
	own := "# Prices\n\nAbove level 3 the price is twice the base plus 7.\n\n    return result;\n\n- [confirmed] So it is. {demo:0x10}\n"
	if got := Copied(own, code); got != 0 {
		t.Errorf("the note's own words were taken for a copy, line %d", got)
	}
}
