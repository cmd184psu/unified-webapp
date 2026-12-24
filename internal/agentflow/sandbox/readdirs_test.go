//go:build !darwin

package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeAt(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// says runs a script in the stage and returns what it prints.
func (f fixture) says(t *testing.T, s Spec) string {
	t.Helper()
	out, _ := f.run(t, s)
	return strings.TrimSpace(out)
}

func TestReadDirsAreThereAndOnlyToRead(t *testing.T) {
	f := newFixture(t)
	docs := filepath.Join(f.root, "docs")
	writeAt(t, filepath.Join(docs, "a.txt"), "open")
	writeAt(t, filepath.Join(docs, "private", "b.txt"), "closed")
	show := "cat " + docs + "/a.txt " + docs + "/private/b.txt 2>&1; echo no > " + docs + "/new 2>/dev/null && echo written"

	if got := f.says(t, sh(f, show)); strings.Contains(got, "open") {
		t.Errorf("without ReadDirs the stage sees %q", got)
	}
	spec := sh(f, show)
	spec.ReadDirs, spec.HideDirs = []string{docs, filepath.Join(f.root, "gone")}, []string{filepath.Join(docs, "private")}
	got := f.says(t, spec)
	if !strings.HasPrefix(got, "open") || strings.Contains(got, "closed") || strings.Contains(got, "written") {
		t.Errorf("the stage sees %q", got)
	}
}

func TestReadDirsNeverOpenDataOrKeys(t *testing.T) {
	f := newFixture(t)
	home := filepath.Join(f.root, "user")
	t.Setenv("HOME", home)
	writeAt(t, filepath.Join(home, ".ssh", "id"), "ssh key")
	writeAt(t, filepath.Join(home, ".some_api_key"), "api key")
	writeAt(t, filepath.Join(home, "notes.txt"), "notes")
	writeAt(t, filepath.Join(f.root, "stages", "agentflow.db"), "data")
	spec := sh(f, "cat "+home+"/.ssh/id "+home+"/.some_api_key "+home+"/notes.txt "+f.root+"/stages/agentflow.db 2>/dev/null; cat a.txt; echo x > new && cat new")
	spec.ReadDirs = []string{f.root}
	if got := f.says(t, spec); got != "noteshello\nx" {
		t.Errorf("the stage sees %q", got)
	}
	spec.ReadDirs = []string{filepath.Join(home, ".ssh")}
	if got := f.says(t, spec); got != "hello\nx" {
		t.Errorf("with the key folder itself the stage sees %q", got)
	}
}
