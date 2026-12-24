package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadableInputsProbe(t *testing.T) {
	dir := t.TempDir()
	usable := "-fixture \"'`$(false); file"
	for _, name := range []string{usable, "unreadable"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(dir, "unreadable"), 0); err != nil {
		t.Fatal(err)
	}
	argv, err := readableInputsArgv([]string{"FIXTURE"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path     string
		readable bool
	}{
		{usable, true},
		{".", true},
		{"absent-synthetic-input", false},
		{"unreadable", os.Geteuid() == 0},
		{"", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
			cmd.Dir = dir
			cmd.Env = []string{"FIXTURE=" + tc.path, "OTHER=undeclared"}
			out, err := cmd.CombinedOutput()
			if tc.readable {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != UnreadableInputExit || string(out) != "FIXTURE\n" {
				t.Fatalf("want the failure code and variable name only, got %v output %q", err, out)
			}
		})
	}
	argv, err = readableInputsArgv([]string{"FIXTURE", "path"})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"FIXTURE=" + usable, "path=missing"}
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != UnreadableInputExit || string(out) != "path\n" {
		t.Fatalf("want failure for second declared variable, got %v output %q", err, out)
	}
	if _, err := readableInputsArgv([]string{"BAD KEY"}); err == nil || strings.Contains(err.Error(), "BAD KEY") {
		t.Fatalf("want a redacted invalid name error, got %v", err)
	}
}
