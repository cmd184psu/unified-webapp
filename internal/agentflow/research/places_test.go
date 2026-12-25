package research

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeProgram answers for one address of one program, the way a project's tool would.
type fakeProgram struct{ asked []string }

func (f *fakeProgram) ShowAddress(_ context.Context, file, address string) (string, error) {
	f.asked = append(f.asked, filepath.Base(file)+" "+address)
	if address != "0x10" {
		return "", &NotThere{Why: "no code at " + address}
	}
	return "int price(int base, int level)", nil
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readerFor(t *testing.T) (*Reader, *fakeProgram, string) {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "copy", "rules.txt"), "one\ntwo\nthree\nfour\nfive\n")
	write(t, filepath.Join(root, "game", "bin", "demo"), "program")
	write(t, filepath.Join(root, "secret", "keys.txt"), "do not read\n")
	if err := os.Symlink(filepath.Join(root, "secret"), filepath.Join(root, "game", "way-out")); err != nil {
		t.Fatal(err)
	}
	program := &fakeProgram{}
	folders := []string{filepath.Join(root, "copy"), filepath.Join(root, "game")}
	return &Reader{Folders: folders, Program: program, Around: 1, MostLines: 10}, program, root
}

func TestFetchShowsLinesWithTheirNeighbours(t *testing.T) {
	r, _, _ := readerFor(t)
	got, err := r.Fetch(context.Background(), Place{Source: "rules.txt", From: 2, To: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got != "1  one\n2  two\n3  three\n4  four\n" {
		t.Errorf("lines 2-3 with one around: %q", got)
	}
}

func TestFetchAsksTheToolForAnAddress(t *testing.T) {
	r, program, root := readerFor(t)
	r.Folders = append(r.Folders, filepath.Join(root, "game", "bin", "demo")) // a single file may be allowed too
	for _, name := range []string{"bin/demo", "demo", filepath.Join(root, "game", "bin", "demo")} {
		got, err := r.Fetch(context.Background(), Place{Source: name, Address: "0x10"})
		if err != nil || !strings.Contains(got, "int price") {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	if len(program.asked) != 3 || program.asked[0] != "demo 0x10" {
		t.Errorf("the tool was asked %v", program.asked)
	}
}

func TestFetchSaysWhenAPlaceIsNotThere(t *testing.T) {
	r, _, root := readerFor(t)
	cases := []struct {
		name  string
		place Place
		want  string
	}{
		{"line past the end", Place{Source: "rules.txt", From: 4, To: 90}, "5 lines"},
		{"no such file", Place{Source: "other.txt", From: 1, To: 1}, "other.txt"},
		{"no such address", Place{Source: "bin/demo", Address: "0x99"}, "0x99"},
		{"outside by a full path", Place{Source: filepath.Join(root, "secret", "keys.txt"), From: 1, To: 1}, "folders"},
		{"outside by dots", Place{Source: "../secret/keys.txt", From: 1, To: 1}, "folders"},
		{"outside by a link", Place{Source: "way-out/keys.txt", From: 1, To: 1}, "folders"},
	}
	for _, c := range cases {
		_, err := r.Fetch(context.Background(), c.place)
		var missing *NotThere
		if !errors.As(err, &missing) || !strings.Contains(missing.Why, c.want) {
			t.Errorf("%s: %v, want a missing place with %q", c.name, err, c.want)
		}
	}
}

// A project's files that are not in git are linked into the copy a task works in.
func TestALinkMayLeadToAnotherAllowedFolder(t *testing.T) {
	r, _, root := readerFor(t)
	if err := os.Symlink(filepath.Join(root, "secret"), filepath.Join(root, "copy", "texts")); err != nil {
		t.Fatal(err)
	}
	place := Place{Source: "texts/keys.txt", From: 1, To: 1}
	if _, err := r.Fetch(context.Background(), place); err == nil {
		t.Fatal("the link led out of the allowed folders")
	}
	r.Folders = append(r.Folders, filepath.Join(root, "copy", "texts"))
	if got, err := r.Fetch(context.Background(), place); err != nil || !strings.Contains(got, "do not read") {
		t.Errorf("the linked file, now allowed: %q, %v", got, err)
	}
}

func TestFetchNeedsAToolForAnAddress(t *testing.T) {
	r, _, _ := readerFor(t)
	r.Program = nil
	_, err := r.Fetch(context.Background(), Place{Source: "bin/demo", Address: "0x10"})
	var missing *NotThere
	if !errors.As(err, &missing) || !strings.Contains(missing.Why, "tool") {
		t.Errorf("without a tool: %v", err)
	}
}

func TestFetchCutsALongPlace(t *testing.T) {
	r, _, root := readerFor(t)
	write(t, filepath.Join(root, "copy", "long.txt"), strings.Repeat("line\n", 50))
	got, err := r.Fetch(context.Background(), Place{Source: "long.txt", From: 1, To: 50})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(got, "line"); n != 11 || !strings.Contains(got, "40 more lines") {
		t.Errorf("a long place was not cut to 10 lines:\n%s", got)
	}
}
