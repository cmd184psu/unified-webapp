package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnsandboxedCommandRunsInTheWorktreeWithTheCleanEnvironment(t *testing.T) {
	root := t.TempDir()
	wt, home, mc := filepath.Join(root, "wt"), filepath.Join(root, "home"), filepath.Join(root, "modcache")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{wt, home, mc, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	spec := Spec{Worktree: wt, StageHome: home, Unsandboxed: true,
		ExtraROBinds: []Bind{{Src: mc, Dst: "/gomod"}},
		Env:          map[string]string{"GOMODCACHE": "/gomod", "MY_VAR": "kept"},
		Argv:         []string{"/bin/sh", "-c", "pwd; echo HOME=$HOME; echo TMP=$TMPDIR; echo MOD=$GOMODCACHE; echo GIT=$GIT_CONFIG_GLOBAL; echo MY=$MY_VAR; echo secret=$SECRET_FROM_SERVER; echo wrote > " + filepath.Join(outside, "f")},
	}
	t.Setenv("SECRET_FROM_SERVER", "leak")
	cmd, err := Command(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got := string(out)
	realWT, _ := filepath.EvalSymlinks(wt)
	realMC, _ := filepath.EvalSymlinks(mc)
	for _, want := range []string{realWT, "HOME=" + home, "TMP=" + filepath.Join(home, "tmp"), "MOD=" + realMC, "GIT=/dev/null", "MY=kept", "secret=\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "f")); err != nil {
		t.Error("an unsandboxed command can write anywhere the owner can; this one could not")
	}
}

func TestUnsandboxedCommandNeedsAWorktreeAndAHome(t *testing.T) {
	for name, spec := range map[string]Spec{
		"no argv":     {Worktree: "/a", StageHome: "/b", Unsandboxed: true},
		"no worktree": {StageHome: "/b", Unsandboxed: true, Argv: []string{"true"}},
		"no home":     {Worktree: "/a", Unsandboxed: true, Argv: []string{"true"}},
	} {
		if _, err := Command(context.Background(), spec); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestUnsandboxedPathHasTheUsualToolDirectories(t *testing.T) {
	root := t.TempDir()
	wt, home := filepath.Join(root, "wt"), filepath.Join(root, "home")
	for _, d := range []string{wt, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	cmd, err := Command(context.Background(), Spec{Worktree: wt, StageHome: home, Unsandboxed: true, Argv: []string{"/bin/sh", "-c", "echo $PATH"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "/opt/homebrew/bin") || strings.Count(string(out), "/usr/bin") != 1 {
		t.Fatalf("PATH = %q (%v)", out, err)
	}
}
