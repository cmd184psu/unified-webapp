package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/platform/config"
)

// RunUnconfined executes one command from the trusted server configuration.
// A caller must authorize and audit the run before calling this function.
// Neither the task nor its project feedback commands supply arguments or environment.
func RunUnconfined(ctx context.Context, p config.AgentflowVerificationProfile, dataDir string) error {
	if p.TimeoutSec < 1 || p.TimeoutSec > 300 {
		return errors.New("invalid host verification timeout")
	}
	executable, err := approvedHostPath(p.Executable, dataDir)
	if err != nil {
		return err
	}
	dir, err := approvedHostPath(p.Directory, dataDir)
	if err != nil {
		return err
	}
	var destination string
	if p.JSONOutput != "" {
		if !filepath.IsAbs(p.JSONOutput) || filepath.Clean(p.JSONOutput) != p.JSONOutput {
			return errors.New("invalid host verification output path")
		}
		parent, err := approvedHostPath(filepath.Dir(p.JSONOutput), dataDir)
		if err != nil {
			return err
		}
		destination = filepath.Join(parent, filepath.Base(p.JSONOutput))
		if info, err := os.Lstat(destination); (err == nil && !info.Mode().IsRegular()) || (err != nil && !errors.Is(err, os.ErrNotExist)) {
			return errors.New("host verification output must be a regular file")
		}
	}
	home, err := os.MkdirTemp("", "af-verification-")
	if err != nil {
		return errors.New("cannot create verification temporary directory")
	}
	defer os.RemoveAll(home)
	command := filepath.Join(home, "verify")
	if err := copyVerifiedExecutable(executable, command, p.SHA256); err != nil {
		return err
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutSec)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, command, p.Args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin", "LANG=C"}
	if destination != "" {
		cmd.Env = append(cmd.Env, "AF_VERIFICATION_OUTPUT="+filepath.Join(home, "result.json"))
	}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil {
			return runCtx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("host verification exited with status %d", exit.ExitCode())
		}
		return errors.New("host verification could not start")
	}
	if destination != "" {
		if err := runCtx.Err(); err != nil {
			return err
		}
		return publishVerificationJSON(filepath.Join(home, "result.json"), destination)
	}
	return nil
}

func publishVerificationJSON(src, dest string) error {
	const limit = 16 * 1024 * 1024
	if info, err := os.Lstat(src); err != nil || !info.Mode().IsRegular() {
		return errors.New("host verification did not produce a regular JSON file")
	}
	chosen, err := os.Open(src)
	if err != nil {
		return errors.New("cannot open host verification output")
	}
	defer chosen.Close()
	body, err := io.ReadAll(io.LimitReader(chosen, limit+1))
	if err != nil || len(body) > limit || !json.Valid(body) {
		return errors.New("host verification output is invalid JSON or exceeds the size limit")
	}
	temp, err := os.CreateTemp(filepath.Dir(dest), ".af-verified-*")
	if err != nil {
		return errors.New("cannot stage the verified output beside its destination")
	}
	name := temp.Name()
	defer os.Remove(name)
	_, writeErr := temp.Write(body)
	syncErr := temp.Sync()
	closeErr := temp.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil || os.Rename(name, dest) != nil {
		return errors.New("cannot publish the verified output")
	}
	return nil
}

func approvedHostPath(name, dataDir string) (string, error) {
	if !filepath.IsAbs(name) {
		return "", errors.New("host verification paths must be absolute")
	}
	name, err := filepath.EvalSymlinks(name)
	if err != nil {
		return "", errors.New("host verification path is unavailable")
	}
	root, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return "", errors.New("cannot resolve the Agentflow data directory")
	}
	rel, err := filepath.Rel(root, name)
	if err != nil {
		return "", errors.New("cannot compare the host verification and Agentflow data paths")
	}
	if filepath.IsLocal(rel) {
		return "", errors.New("host verification must use files outside Agentflow data")
	}
	return name, nil
}

func copyVerifiedExecutable(name, dest, want string) error {
	file, err := os.Open(name)
	if err != nil {
		return errors.New("host verification executable is unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 || info.Mode().Perm()&0o111 == 0 {
		return errors.New("host verification executable must be a regular, executable file protected from group and other writes")
	}
	dst, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o500)
	if err != nil {
		return errors.New("cannot stage host verification executable")
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(hash, dst), file)
	if closeErr := dst.Close(); copyErr != nil || closeErr != nil || hex.EncodeToString(hash.Sum(nil)) != want {
		return errors.New("host verification executable digest mismatch")
	}
	return nil
}
