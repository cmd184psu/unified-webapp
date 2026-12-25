package model

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const shelfDoc = `# Tool Shelf: lending tracker

## 1. Purpose

A small web application for a tool library.
It runs on one computer.

## 2. Terms

- **Tool:** one physical item.
- **Member:** a person who may borrow.

## 3. Borrowing

3.1 A member can borrow a tool that is on the shelf. A loan lasts 7 days.

3.2 A member may have at most 3 tools
out at once.

## 9. Pages

9.1 **Shelf page:** every tool, sorted by name.
`

// A numbered document keeps the author's numbers, and the explaining sections become background.
func TestFRDFromMarkdownKeepsTheNumbers(t *testing.T) {
	f, err := FRDFromMarkdown(shelfDoc)
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Tool Shelf: lending tracker" || !strings.HasPrefix(f.Objective, "A small web application") || !strings.Contains(f.Objective, "one computer") {
		t.Errorf("title %q, objective %q", f.Title, f.Objective)
	}
	if !strings.Contains(f.Context, "**Member:** a person") {
		t.Errorf("context = %q", f.Context)
	}
	var ids []string
	for _, r := range f.Requirements {
		ids = append(ids, r.ID+"/"+r.Group)
	}
	if strings.Join(ids, " ") != "3.1/3 3.2/3 9.1/9" {
		t.Errorf("requirements = %v", ids)
	}
	if got := f.Requirements[1].Description; got != "A member may have at most 3 tools\nout at once." {
		t.Errorf("a line that goes on = %q", got)
	}
}

// A document without numbers gets them: one for each paragraph or bullet.
func TestFRDFromMarkdownNumbersPlainText(t *testing.T) {
	f, err := FRDFromMarkdown("# Greeter\n\nSays hello.\n\n## Behaviour\n\n- `greet` prints Hello.\n- With a name it prints the name.\n\n## Build\n\nWritten in Go.\n")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range f.Requirements {
		got = append(got, r.ID+" "+r.Description)
	}
	want := "1.1 `greet` prints Hello.|1.2 With a name it prints the name.|2.1 Written in Go."
	if strings.Join(got, "|") != want || f.Objective != "Says hello." {
		t.Errorf("got %v, objective %q", got, f.Objective)
	}
	if _, err := FRDFromMarkdown("# Only a title\n"); err == nil {
		t.Error("a document that requires nothing was accepted")
	}
}

// Agreed wording replaces a line, adds one in its section, or takes one out.
func TestChangeFRD(t *testing.T) {
	f, _ := FRDFromMarkdown(shelfDoc)
	got, err := ChangeFRD(f, []LineChange{{"3.1", "A loan lasts 14 days."}, {"3.3", "A tool can be reserved."}, {"9.1", ""}})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, r := range got.Requirements {
		lines = append(lines, r.ID+" "+strings.Fields(r.Description)[1])
	}
	if strings.Join(lines, "|") != "3.1 loan|3.2 member|3.3 tool" {
		t.Errorf("lines = %v", lines)
	}
	if f.Requirements[0].Description == got.Requirements[0].Description {
		t.Error("the old revision was changed")
	}
}

// A model writes a line the way it reads it, with its name in front. The name is no part of the text.
func TestChangeFRDKeepsTheNameOfALineOutOfItsText(t *testing.T) {
	f := FRD{Requirements: []FRDRequirement{{ID: "R4", Description: "old"}, {ID: "7", Description: "old"}}}
	got, err := ChangeFRD(f, []LineChange{{"R4", "R4 R4 Step 114: a city grows."}, {"R5", "R5: It starves."}, {"7", "7 days are a week."}})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, r := range got.Requirements {
		lines = append(lines, r.ID+"|"+r.Description)
	}
	if want := []string{"R4|Step 114: a city grows.", "7|7 days are a week.", "R5|It starves."}; !slices.Equal(lines, want) {
		t.Errorf("lines = %q", lines)
	}
}

// New wording for an acceptance criterion changes the criterion. It is no new requirement.
func TestChangeFRDChangesACriterion(t *testing.T) {
	f := FRD{
		Requirements:       []FRDRequirement{{ID: "R1", Description: "a"}, {ID: "R2", Description: "b"}},
		AcceptanceCriteria: []FRDAC{{ID: "AC1", Requirements: []string{"R1"}, Criterion: "old"}, {ID: "AC2", Requirements: []string{"R1"}, Criterion: "old"}},
	}
	got, err := ChangeFRD(f, []LineChange{{"AC1", "AC1 (for R1, R2) Both work."}, {"AC2", ""}, {"AC3", "AC3 (for R2) It is quick."}, {"AC4", "It is small."}})
	if err != nil {
		t.Fatal(err)
	}
	want := []FRDAC{{"AC1", []string{"R1", "R2"}, "Both work."}, {"AC3", []string{"R2"}, "It is quick."}, {"AC4", []string{"R1", "R2"}, "It is small."}}
	if !reflect.DeepEqual(got.AcceptanceCriteria, want) || len(got.Requirements) != 2 {
		t.Errorf("criteria %+v, requirements %+v", got.AcceptanceCriteria, got.Requirements)
	}
	if f.AcceptanceCriteria[0].Criterion != "old" || len(f.AcceptanceCriteria) != 2 {
		t.Error("the old revision was changed")
	}
}

// The rules that hold for the whole work stand outside the numbered lines, and bind as much.
func TestWordsOfTheWholeDocumentProveAnIssue(t *testing.T) {
	f, _ := FRDFromMarkdown(shelfDoc)
	f.Context = "No new library. Show each new test *failing* before the correction."
	for _, words := range []string{"show each new test failing before", "a loan lasts 7 days"} {
		if !WordsStand(f, words) {
			t.Errorf("%q was refused", words)
		}
	}
	for _, words := range []string{"show no test", " ", "a loan lasts 14 days"} {
		if WordsStand(f, words) {
			t.Errorf("%q was accepted", words)
		}
	}
}

func TestQuoteStands(t *testing.T) {
	f, _ := FRDFromMarkdown(shelfDoc)
	if !QuoteStands(f, QuotedLine{"3.1", "a loan lasts 7 days"}) {
		t.Error("a true quote was refused")
	}
	if QuoteStands(f, QuotedLine{"3.1", "a loan lasts 14 days"}) || QuoteStands(f, QuotedLine{"8.1", "a loan"}) || QuoteStands(f, QuotedLine{"3.1", ""}) {
		t.Error("a false quote was accepted")
	}
}

// A model that wants to change a sentence outside the numbered lines names it in words. The new wording becomes a line
// with the next free number, so that a plan and its tests can name it. The words stay in front of the text: they can be
// half of the sentence.
func TestChangeFRDNumbersALineThatIsNamedInWords(t *testing.T) {
	letters := FRD{Requirements: []FRDRequirement{{ID: "R1", Description: "a"}, {ID: "R9", Description: "b"}, {ID: "R10", Description: "c"}}}
	sections := FRD{Requirements: []FRDRequirement{{ID: "3.1", Group: "3", Description: "a"}, {ID: "3.2", Group: "3", Description: "b"}}}
	for want, f := range map[string]FRD{"R11": letters, "3.3": sections} {
		for _, text := range []string{"stability.go and its tests.", "Do not touch: stability.go and its tests."} {
			got, err := ChangeFRD(f, []LineChange{{"Do not touch", text}})
			if err != nil {
				t.Fatal(err)
			}
			last := got.Requirements[len(got.Requirements)-1]
			if last.ID != want || last.Description != "Do not touch: stability.go and its tests." {
				t.Errorf("the new line = %+v, want the name %s and the whole sentence", last, want)
			}
		}
	}
	got, err := ChangeFRD(letters, []LineChange{{"the text around the lines", ""}})
	if err != nil || len(got.Requirements) != 3 {
		t.Errorf("taking out a line that has no number = %+v, %v", got.Requirements, err)
	}
}
