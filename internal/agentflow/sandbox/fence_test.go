package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fenceCase struct {
	what, script, want string
}

// A seat's program works anywhere on the machine except in what belongs to AF, to other seats and to the owner.
func TestAFencedProgramCannotReachWhatIsClosed(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(root, "user"))
	for _, f := range []string{"user/.ssh/id", "user/.some_api_key", "user/Documents/letter", "user/plain", "data/agentflow.db", "data/peers/x.key", "data/stages/7/queue/TASK.md", "homes/one/file", "homes/two/file"} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("text of "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Some computers keep the owner's files elsewhere, with links to them in the home.
	kept := filepath.Join(root, "kept")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept+"/claude.json", []byte("a login"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(kept+"/claude.json", root+"/user/.claude.json"); err != nil {
		t.Fatal(err)
	}
	fence := Fence{Closed: []string{root + "/data", root + "/homes"}, Open: []string{root + "/data/stages", root + "/homes/one"}}
	for _, c := range []fenceCase{
		{"AF's database", "cat data/agentflow.db", ""},
		{"another node's key", "cat data/peers/x.key", ""},
		{"another seat's home", "cat homes/two/file", ""},
		{"the owner's key", "cat user/.ssh/id", ""},
		{"the owner's API key", "cat user/.some_api_key", ""},
		{"the owner's documents", "cat user/Documents/letter", ""},
		{"the owner's login behind a link", "cat user/.claude.json", ""},
		{"the file that link points to", "cat kept/claude.json", ""},
		{"writing beside AF's database", "echo x > data/new", ""},
		{"its task", "cat data/stages/7/queue/TASK.md", "text of data/stages/7/queue/TASK.md"},
		{"its result", "echo done > data/stages/7/queue/RESULT.json && cat data/stages/7/queue/RESULT.json", "done"},
		{"its own home", "cat homes/one/file", "text of homes/one/file"},
		{"any other file", "cat user/plain", "text of user/plain"},
	} {
		argv, err := fence.Wrap([]string{"/bin/sh", "-c", c.script})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = root
		out, _ := cmd.Output()
		if got := strings.TrimSpace(string(out)); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
	if exists(filepath.Join(root, "data", "new")) {
		t.Error("the program wrote beside AF's database")
	}
}
