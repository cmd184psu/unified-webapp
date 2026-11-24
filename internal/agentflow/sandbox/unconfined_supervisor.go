package sandbox

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// verificationSupervisorEnv marks the re-exec that owns the host command's
// process group. The service process can be killed without running its own
// cancel function, so this process enforces the bound on both macOS and Linux.
const verificationSupervisorEnv = "AF_VERIFICATION_SUPERVISOR"

func init() {
	if os.Getenv(verificationSupervisorEnv) != "1" {
		return
	}
	os.Exit(runVerificationSupervisor(os.Args[1:], os.Environ(), os.Getppid()))
}

func runVerificationSupervisor(args []string, env []string, parent int) int {
	if len(args) < 2 {
		return 1
	}
	timeoutSec, err := strconv.Atoi(args[0])
	if err != nil || timeoutSec < 1 || timeoutSec > 300 {
		return 1
	}
	cmd := exec.Command(args[1], args[2:]...)
	cmd.Env = withoutVerificationSupervisor(env)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return 1
	}
	pgid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	reason := 0
	for reason == 0 {
		select {
		case err := <-waitCh:
			if err == nil {
				return 0
			}
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() > 0 {
				return exit.ExitCode()
			}
			return 1
		case <-signals:
			reason = 130
		case now := <-ticker.C:
			if os.Getppid() != parent {
				reason = 126
			} else if !now.Before(deadline) {
				reason = 124
			}
		}
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	<-waitCh
	return reason
}

func withoutVerificationSupervisor(env []string) []string {
	prefix := verificationSupervisorEnv + "="
	out := make([]string, 0, len(env))
	for _, item := range env {
		if !strings.HasPrefix(item, prefix) {
			out = append(out, item)
		}
	}
	return out
}

func commandVerifiedHost(ctx context.Context, command, dir string, env []string, args []string, timeoutSec int) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	argv := append([]string{strconv.Itoa(timeoutSec), command}, args...)
	cmd := exec.CommandContext(ctx, exe, argv...)
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, env...), verificationSupervisorEnv+"=1")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := cmd.Process.Signal(syscall.SIGTERM)
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	return cmd, nil
}
