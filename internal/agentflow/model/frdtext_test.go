package model

import (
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
