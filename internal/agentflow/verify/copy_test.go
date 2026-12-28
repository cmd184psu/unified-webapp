package verify

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCopyFixture(t *testing.T, src string) {
	t.Helper()
	for rel, body := range map[string]string{
		"Main.cs":                          "class A {}\n",
		"sub/Deep.cs":                      "class B {}\n",
		".git":                             "gitdir: elsewhere\n",
		"bin/Debug/app.dll":                "x",
		"src/obj/project.assets.json":      "{}",
		"node_modules/esbuild/bin/esbuild": "x",
	} {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCopyWorktreeSkipsBuildOutput: a verify copy holds the sources and
// leaves out bin and obj at any depth, but not in installed web packages (AF-6).
func TestCopyWorktreeSkipsBuildOutput(t *testing.T) {
	src := t.TempDir()
	writeCopyFixture(t, src)
	dst := filepath.Join(t.TempDir(), "copy")
	if err := CopyWorktree(dst, src); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Main.cs", "sub/Deep.cs", ".git", "node_modules/esbuild/bin/esbuild"} {
		if _, err := os.Stat(filepath.Join(dst, want)); err != nil {
			t.Errorf("%s was not copied: %v", want, err)
		}
	}
	for _, gone := range []string{"bin", "src/obj"} {
		if _, err := os.Stat(filepath.Join(dst, gone)); !os.IsNotExist(err) {
			t.Errorf("%s must not be copied (err = %v)", gone, err)
		}
	}
}

// TestCopyWorktreePreservesModTime: a copied file keeps its source's
// last-change time, so make does not take an installed tool for out of date
// (2.1).
func TestCopyWorktreePreservesModTime(t *testing.T) {
	src := t.TempDir()
	path := filepath.Join(src, "Main.cs")
	if err := os.WriteFile(path, []byte("class A {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2020, time.March, 4, 5, 6, 7, 0, time.UTC)
	if err := os.Chtimes(path, want, want); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if err := CopyWorktree(dst, src); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dst, "Main.cs"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.ModTime(); !got.Equal(want) {
		t.Errorf("ModTime = %v, want %v", got, want)
	}
}

// TestCopyWorktreeReplacesAndLinks: a second run replaces the copy, a symlink
// stays a link and a file's mode is kept.
func TestCopyWorktreeReplacesAndLinks(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("run.sh", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "stale.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CopyWorktree(dst, src); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "stale.txt")); !os.IsNotExist(err) {
		t.Error("the previous copy's files must be replaced")
	}
	if target, err := os.Readlink(filepath.Join(dst, "link")); err != nil || target != "run.sh" {
		t.Errorf("link = %q (%v), want run.sh", target, err)
	}
	if fi, err := os.Stat(filepath.Join(dst, "run.sh")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("run.sh lost its mode: %v (%v)", fi.Mode(), err)
	}
}
