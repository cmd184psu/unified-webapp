package lint

import "testing"

func TestExceptionsIgnore(t *testing.T) {
	violations := []Violation{{Path: "a.go", Line: 10, Rule: "long-function"}}
	exceptions := []Exception{{Path: "a.go", Line: 10, Rule: "1"}}
	got := ApplyExceptions(violations, exceptions)
	if len(got) != 0 {
		t.Fatalf("expected ignored, got %+v", got)
	}
}

func TestExceptionsNewFailure(t *testing.T) {
	violations := []Violation{{Path: "a.go", Line: 10, Rule: "long-function"}, {Path: "b.go", Line: 5, Rule: "too-many-parameters"}}
	exceptions := []Exception{{Path: "a.go", Line: 10, Rule: "1"}}
	got := ApplyExceptions(violations, exceptions)
	if len(got) != 1 || got[0].Path != "b.go" {
		t.Fatalf("expected one unlisted failure, got %+v", got)
	}
}

func TestExceptionsStaleFailure(t *testing.T) {
	violations := []Violation{}
	exceptions := []Exception{{Path: "a.go", Line: 10, Rule: "1"}}
	stale := StaleExceptions(violations, exceptions)
	if len(stale) != 1 {
		t.Fatalf("expected stale entry, got %+v", stale)
	}
	if err := CheckStale(violations, exceptions); err == nil {
		t.Fatal("expected stale failure")
	}
}

func TestExceptionsRejectAddedEntries(t *testing.T) {
	base := []Exception{}
	added := []Exception{{Path: "a.go", Line: 10, Rule: "1"}}
	if !RejectsAddedEntries(base, added) {
		t.Fatal("expected added entry rejection")
	}
	if err := CheckExceptionChanges(nil, base, added); err == nil {
		t.Fatal("expected rejection of added entry")
	}
}

func TestExceptionsApprovalParsing(t *testing.T) {
	unapproved, ok := ParseExceptionLine("a.go 1 10 fix later")
	if !ok {
		t.Fatal("expected parse success")
	}
	if unapproved.IsApproved() {
		t.Fatal("expected unapproved entry")
	}
	approved, ok := ParseExceptionLine("a.go 1 10 approved by owner")
	if !ok {
		t.Fatal("expected parse success")
	}
	if !approved.IsApproved() {
		t.Fatal("expected approved entry")
	}
}

func TestExceptionsAllowApprovedAddedEntries(t *testing.T) {
	base := []Exception{}
	added := []Exception{{Path: "a.go", Line: 10, Rule: "1", ApprovedBy: "owner approved"}}
	if RejectsAddedEntries(base, added) {
		t.Fatal("expected approved added entry to be allowed")
	}
	if err := CheckExceptionChanges(nil, base, added); err != nil {
		t.Fatalf("expected no rejection, got %v", err)
	}
}
