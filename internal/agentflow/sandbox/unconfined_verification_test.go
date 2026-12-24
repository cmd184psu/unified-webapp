package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/platform/config"
)

func TestUnconfinedVerificationRejectsDirectOutputDestination(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "fixture.json")
	executable := filepath.Join(dir, "producer")
	const producer = "#!/bin/sh\nprintf '%s' '{}' > \"$AF_VERIFICATION_OUTPUT\"\n"
	if err := os.WriteFile(executable, []byte(producer), 0o700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(producer))
	profile := config.AgentflowVerificationProfile{
		Executable: executable, Directory: dir, SHA256: hex.EncodeToString(digest[:]),
		Args: []string{dest}, TimeoutSec: 10, JSONOutput: dest,
	}
	if _, err := RunUnconfined(context.Background(), profile, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "cannot take arguments") {
		t.Fatalf("output producer accepted a destination argument: %v", err)
	}
}

func TestUnconfinedVerificationPublishJSON(t *testing.T) {
	src := filepath.Join(t.TempDir(), "candidate.json")
	dest := filepath.Join(t.TempDir(), "fixture.json")
	const original = `{"version":1}`
	const updated = `{"version":2}`
	if err := os.WriteFile(dest, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dest, 0o640); err != nil {
		t.Fatal(err)
	}
	assert := func(want string) {
		t.Helper()
		body, err := os.ReadFile(dest)
		if err != nil || string(body) != want {
			t.Fatalf("output = %q, %v; want %s", body, err, want)
		}
	}
	if err := os.WriteFile(src, []byte("truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readVerificationJSON(src); err == nil {
		t.Fatal("invalid JSON published")
	}
	assert(original)
	if err := os.WriteFile(src, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := readVerificationJSON(src)
	if err != nil {
		t.Fatal(err)
	}
	assert(original)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := publishVerificationJSON(ctx, output, dest); err == nil {
		t.Fatal("canceled publication succeeded")
	}
	assert(original)
	if err := publishVerificationJSON(context.Background(), output, dest); err != nil {
		t.Fatal(err)
	}
	assert(updated)
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o640 {
		t.Fatalf("published mode = %o; want 640", mode)
	}
}

func TestUnconfinedVerificationRejectsUnapprovedInputPaths(t *testing.T) {
	worktree := t.TempDir()
	outside := filepath.Join(t.TempDir(), "fixture.json")
	if err := os.WriteFile(outside, []byte(`{"outside":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(worktree, "file-link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(worktree, "dir-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(worktree, "hard-link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(worktree, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git", "config"), []byte("test metadata"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"../fixture.json", outside, ".git/config", ".GIT/config", "file-link.json", "dir-link/fixture.json", "hard-link.json", "missing.json"} {
		t.Run(name, func(t *testing.T) {
			if hash, err := snapshotVerificationInputs(context.Background(), root, t.TempDir(), []string{name}); err == nil || hash != "" {
				t.Fatalf("unapproved input accepted: hash %q, error %v", hash, err)
			}
		})
	}
	if err := ValidateVerificationInputs([]string{"fixtures/.Git/config"}); err == nil {
		t.Fatal("mixed-case git metadata path accepted")
	}
	if err := ValidateVerificationInputs([]string{"fixture.json", "Fixture.json"}); err == nil {
		t.Fatal("case-variant duplicate input accepted")
	}
}

func init() {
	if os.Getenv("AF_VERIFICATION_DISPATCH") != "1" {
		return
	}
	os.Exit(dispatchVerificationParent())
}

const verificationSleeper = `#!/bin/sh
set -u
dir=$1
echo $$ > "$dir/leader.pid"
perl -e '
  my $dir = shift;
  defined(my $pid = fork()) or die "fork: $!";
  if ($pid == 0) {
    open my $fh, ">", "$dir/child.pid" or exit 1;
    print $fh $$;
    close $fh;
    sleep 60;
    exit 0;
  }
  sleep 60;
' "$dir"
`

func dispatchVerificationParent() int {
	timeoutSec, err := strconv.Atoi(os.Getenv("AF_VERIFICATION_DISPATCH_TIMEOUT"))
	if err != nil {
		return 2
	}
	profile := config.AgentflowVerificationProfile{
		Executable: os.Getenv("AF_VERIFICATION_DISPATCH_EXE"),
		Directory:  os.Getenv("AF_VERIFICATION_DISPATCH_DIR"),
		SHA256:     os.Getenv("AF_VERIFICATION_DISPATCH_SHA"),
		Args:       []string{os.Getenv("AF_VERIFICATION_DISPATCH_MARKER")},
		TimeoutSec: timeoutSec,
	}
	_, err = RunUnconfined(context.Background(), profile, os.Getenv("AF_VERIFICATION_DISPATCH_DATA"), nil)
	if err != nil {
		_, _ = io.WriteString(os.Stderr, err.Error()+"\n")
		return 1
	}
	return 0
}

func TestUnconfinedVerificationStopsAfterParentExit(t *testing.T) {
	t.Run("ParentExit", func(t *testing.T) { assertVerificationStopsAfterDispatcherKill(t, false) })
	t.Run("ParentGroupExit", func(t *testing.T) { assertVerificationStopsAfterDispatcherKill(t, true) })
	t.Run("Deadline", func(t *testing.T) {
		assertVerificationStops(t, 1, func(cancel context.CancelFunc) {
			time.Sleep(2 * time.Second)
			cancel()
		}, context.DeadlineExceeded)
	})
	t.Run("Cancel", func(t *testing.T) {
		assertVerificationStops(t, 30, func(cancel context.CancelFunc) { cancel() }, context.Canceled)
	})
	t.Run("EarlyParentLoss", func(t *testing.T) {
		marker := t.TempDir()
		profile := verificationFixture(t, marker)
		t.Cleanup(func() { stopRecorded(marker) })
		readEnd, writeEnd, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := writeEnd.Close(); err != nil {
			t.Fatal(err)
		}
		code := runVerificationSupervisor([]string{"30", profile.Executable, marker}, []string{"PATH=/usr/bin:/bin"}, readEnd, os.Getppid())
		_ = readEnd.Close()
		if code != 126 {
			t.Fatalf("closed parent pipe exit = %d; want 126", code)
		}
		if _, err := os.Stat(filepath.Join(marker, "leader.pid")); !os.IsNotExist(err) {
			t.Fatal("helper started after the parent pipe was already closed")
		}
		readEnd, writeEnd, err = os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer readEnd.Close()
		defer writeEnd.Close()
		code = runVerificationSupervisor([]string{"30", profile.Executable, marker}, []string{"PATH=/usr/bin:/bin"}, readEnd, os.Getppid()+1)
		if code != 126 {
			t.Fatalf("parent pid mismatch exit = %d; want 126", code)
		}
		if _, err := os.Stat(filepath.Join(marker, "leader.pid")); !os.IsNotExist(err) {
			t.Fatal("helper started when the recorded parent pid did not match")
		}
	})
}

func assertVerificationStopsAfterDispatcherKill(t *testing.T, group bool) {
	t.Helper()
	marker := t.TempDir()
	profile := verificationFixture(t, marker)
	cmd := exec.Command(os.Args[0])
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = append(os.Environ(),
		"AF_VERIFICATION_DISPATCH=1",
		"AF_VERIFICATION_DISPATCH_TIMEOUT=30",
		"AF_VERIFICATION_DISPATCH_EXE="+profile.Executable,
		"AF_VERIFICATION_DISPATCH_DIR="+profile.Directory,
		"AF_VERIFICATION_DISPATCH_SHA="+profile.SHA256,
		"AF_VERIFICATION_DISPATCH_MARKER="+marker,
		"AF_VERIFICATION_DISPATCH_DATA="+t.TempDir(),
		"TMPDIR="+t.TempDir(),
	)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopRecorded(marker)
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})
	leader := waitPID(t, filepath.Join(marker, "leader.pid"))
	child := waitPID(t, filepath.Join(marker, "child.pid"))
	if leaderPgid, err := syscall.Getpgid(leader); err != nil || leaderPgid != leader {
		t.Fatalf("leader %d process group = %d, %v", leader, leaderPgid, err)
	}
	if childPgid, err := syscall.Getpgid(child); err != nil || childPgid != leader {
		t.Fatalf("descendant %d process group = %d, %v; want %d", child, childPgid, err, leader)
	}
	target := cmd.Process.Pid
	if group {
		if pgid, err := syscall.Getpgid(target); err != nil || pgid != target || pgid == syscall.Getpgrp() {
			t.Fatalf("dispatcher process group = %d, %v; want its private group %d", pgid, err, target)
		}
		target = -target
	}
	if err := syscall.Kill(target, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_, _ = cmd.Process.Wait()
	if !waitDead(leader, child, 2*time.Second) {
		t.Fatalf("helper still running after the dispatcher was killed: leader %d alive=%v child %d alive=%v", leader, processAlive(leader), child, processAlive(child))
	}
}

func assertVerificationStops(t *testing.T, timeoutSec int, stop func(context.CancelFunc), want error) {
	t.Helper()
	marker := t.TempDir()
	profile := verificationFixture(t, marker)
	profile.TimeoutSec = timeoutSec
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := RunUnconfined(ctx, profile, t.TempDir(), nil)
		done <- err
	}()
	leader := waitPID(t, filepath.Join(marker, "leader.pid"))
	child := waitPID(t, filepath.Join(marker, "child.pid"))
	t.Cleanup(func() { stopRecorded(marker) })
	stop(cancel)
	select {
	case err := <-done:
		if err != want {
			t.Fatalf("RunUnconfined error = %v; want %v", err, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not return")
	}
	if !waitDead(leader, child, 2*time.Second) {
		t.Fatalf("helper still running after %v: leader %d child %d", want, leader, child)
	}
}

func verificationFixture(t *testing.T, marker string) config.AgentflowVerificationProfile {
	t.Helper()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(outside, "sleeper")
	if err := os.WriteFile(script, []byte(verificationSleeper), 0o500); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	return config.AgentflowVerificationProfile{
		Executable: script,
		Directory:  outside,
		SHA256:     hex.EncodeToString(sum[:]),
		Args:       []string{marker},
		TimeoutSec: 30,
	}
}

func waitPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		body, err := os.ReadFile(path)
		if err == nil {
			pid, conv := strconv.Atoi(strings.TrimSpace(string(body)))
			if conv == nil && pid > 1 && processAlive(pid) {
				return pid
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("pid file %s did not appear", path)
	return 0
}

func waitDead(leader, child int, bound time.Duration) bool {
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if !processAlive(leader) && !processAlive(child) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return !processAlive(leader) && !processAlive(child)
}

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func stopRecorded(marker string) {
	for _, name := range []string{"leader.pid", "child.pid"} {
		body, err := os.ReadFile(filepath.Join(marker, name))
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
		if err != nil || pid <= 1 {
			continue
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}
