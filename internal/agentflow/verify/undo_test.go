package verify

import "testing"

func TestNoChangesUndoneBranchPasses(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc F() {}\n")
	run(t, dir, "commit", "-qam", "wrong change")
	run(t, dir, "checkout", "-q", base, "--", "a.go")
	rep := check(t, dir, base, "a.go")
	if !rep.Pass || rep.Failed(CheckNoChanges) || len(rep.Checks) <= 1 {
		t.Fatalf("want pass with no_changes passing and other checks run, got %+v", rep)
	}
}

func TestNoChangesFailsWithNoEarlierCommit(t *testing.T) {
	dir, base := newRepo(t)
	rep := check(t, dir, base, "a.go")
	if rep.Pass || !rep.Failed(CheckNoChanges) {
		t.Fatalf("want no_changes failure, got %+v", rep)
	}
}

func TestNoChangesFailsWhenBranchHoldsNoNetChange(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "a.go", "package a\n// extra\n")
	run(t, dir, "commit", "-qam", "change")
	write(t, dir, "a.go", "package a\n")
	run(t, dir, "commit", "-qam", "revert")
	rep := check(t, dir, base, "a.go")
	if rep.Pass || !rep.Failed(CheckNoChanges) {
		t.Fatalf("want no_changes failure, got %+v", rep)
	}
}
