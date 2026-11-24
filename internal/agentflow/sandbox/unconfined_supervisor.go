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

// verificationParentPIDEnv is the Agentflow PID recorded before this process
// starts. Getppid at init is not that value when Agentflow has already exited
// and this process has been reparented.
const verificationParentPIDEnv = "AF_VERIFICATION_PARENT_PID"

func init() {
	if os.Getenv(verificationSupervisorEnv) != "1" {
		return
	}
	claimed, _ := strconv.Atoi(os.Getenv(verificationParentPIDEnv))
	os.Exit(runVerificationSupervisor(os.Args[1:], os.Environ(), os.NewFile(3, "agentflow-parent"), claimed))
}

func runVerificationSupervisor(args []string, env []string, parent *os.File, claimedParent int) int {
	if len(args) < 2 {
		return 1
	}
	timeoutSec, err := strconv.Atoi(args[0])
	if err != nil || timeoutSec < 1 || timeoutSec > 300 {
		return 1
	}
	// Arm signals before the helper exists. A cancel that arrives during start
	// then stops the helper instead of killing this process under the default
	// SIGTERM action.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	// Reject a lost parent before the helper exists. A matching Getppid is not
	// enough: the inherited write end closes when Agentflow exits.
	if os.Getppid() != claimedParent || parentWriterGone(parent) {
		return 126
	}
	select {
	case <-signals:
		return 130
	default:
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
			if parentWriterGone(parent) {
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
	out := make([]string, 0, len(env))
	for _, item := range env {
		if strings.HasPrefix(item, verificationSupervisorEnv+"=") || strings.HasPrefix(item, verificationParentPIDEnv+"=") {
			continue
		}
		out = append(out, item)
	}
	return out
}

// parentWriterGone reports that Agentflow has closed its end of the private
// pipe. The read is non-blocking, so a live parent returns immediately.
func parentWriterGone(parent *os.File) bool {
	if parent == nil {
		return true
	}
	fd := int(parent.Fd())
	if err := syscall.SetNonblock(fd, true); err != nil {
		return true
	}
	var buf [1]byte
	n, err := syscall.Read(fd, buf[:])
	if n > 0 || err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
		return false
	}
	return true
}

func commandVerifiedHost(ctx context.Context, command, dir string, env []string, args []string, timeoutSec int) (*exec.Cmd, func(), error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	// The write end stays in this process. Its close, including process death,
	// is what the supervisor observes. The read end is inherited as fd 3.
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	argv := append([]string{strconv.Itoa(timeoutSec), command}, args...)
	cmd := exec.CommandContext(ctx, exe, argv...)
	cmd.Dir = dir
	// A separate group survives SIGKILL of Agentflow's process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{readEnd}
	cmd.Env = append(append([]string{}, env...),
		verificationSupervisorEnv+"=1",
		verificationParentPIDEnv+"="+strconv.Itoa(os.Getpid()),
	)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	cmd.Cancel = func() error {
		_ = writeEnd.Close()
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := cmd.Process.Signal(syscall.SIGTERM)
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	release := func() {
		_ = writeEnd.Close()
		_ = readEnd.Close()
	}
	return cmd, release, nil
}
