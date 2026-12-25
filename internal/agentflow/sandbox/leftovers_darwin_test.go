package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestWaitsForever is the program that TestAProgramInAGroupOfItsOwnEndsToo starts.
func TestWaitsForever(t *testing.T) {
	if os.Getenv("WAIT_FOREVER") != "yes" {
		t.Skip("only for the other test")
	}
	time.Sleep(time.Minute)
}

// A program that a command started as a job of its own ends with the stage, and programs of others go on.
func TestAProgramInAGroupOfItsOwnEndsToo(t *testing.T) {
	home := t.TempDir()
	left, other := waiting(t, filepath.Join(home, "stages", "7")), waiting(t, home+"-2")
	EndHome(home)
	if state, err := left.Process.Wait(); err != nil || state.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Errorf("the program still ran: %v, %v", state, err)
	}
	if err := other.Process.Signal(syscall.Signal(0)); err != nil {
		t.Errorf("a program with another home was ended: %v", err)
	}
}

func waiting(t *testing.T, home string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestWaitsForever")
	cmd.Env = []string{"WAIT_FOREVER=yes", "HOME=" + home, "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd
}
