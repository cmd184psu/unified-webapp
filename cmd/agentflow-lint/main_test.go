package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func commit(t *testing.T, dir, file, text string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", file}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	head, err := git(dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(head))
}

func newRepo(t *testing.T) (dir, base string) {
	t.Helper()
	dir = t.TempDir()
	if _, err := git(dir, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	return dir, commit(t, dir, "a.go", "package a\n")
}

func TestBrokenNamesWhatAChangeBreaks(t *testing.T) {
	dir, base := newRepo(t)
	bad := commit(t, dir, "b.go", "package a\n\nfunc b() { go func() {}() }\n")
	got, err := broken(change{dir: dir, from: base, to: bad})
	if text := strings.Join(got, "\n"); err != nil || len(got) != 2 || !strings.Contains(text, "b.go:3: a function without a name") || !strings.Contains(text, "b has no test") {
		t.Errorf("got %q (%v)", got, err)
	}
	good := commit(t, dir, "b_test.go", "package a\n\nvar called = b\n")
	if got, err := broken(change{dir: dir, from: bad, to: good}); err != nil || len(got) != 0 {
		t.Errorf("only a test was added: %q (%v)", got, err)
	}
	if _, err := broken(change{dir: dir, from: "nothing", to: good}); err == nil {
		t.Error("a commit that is not there has to be an error")
	}
}

// The answer is the same when the command is started in a folder of the repository.
func TestBrokenFromAFolder(t *testing.T) {
	dir, _ := newRepo(t)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	from := commit(t, dir, "b_test.go", "package a\n\nvar called = b\n")
	to := commit(t, dir, "b.go", "package a\n\nfunc b() {}\n")
	if got, err := broken(change{dir: filepath.Join(dir, "sub"), from: from, to: to}); err != nil || len(got) != 0 {
		t.Errorf("b has a test: %q (%v)", got, err)
	}
}

func TestInFile(t *testing.T) {
	dir, base := newRepo(t)
	to := commit(t, dir, "long.go", "package a\n"+strings.Repeat("\n", 1000))
	got := change{dir: dir, from: base, to: to}.inFile("long.go")
	if len(got) != 1 || !strings.Contains(got[0], "1001 lines") {
		t.Errorf("got %q", got)
	}
}

func TestAround(t *testing.T) {
	dir, base := newRepo(t)
	to := commit(t, dir, "a_test.go", "package a\n\nvar tested = 1\n")
	got := change{dir: dir, from: base, to: to}.around("a.go")
	if !strings.Contains(string(got.Before), "package a") || !strings.Contains(string(got.Tests), "tested") {
		t.Errorf("before %q, tests %q", got.Before, got.Tests)
	}
}
