package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// ValidateVerificationInputs checks the owner-selected relative input paths.
func ValidateVerificationInputs(paths []string) error {
	if len(paths) > 128 {
		return errors.New("too many host verification inputs")
	}
	seen := make(map[string]bool, len(paths))
	for _, name := range paths {
		// Use a common spelling for metadata and duplicates across filesystems.
		folded := strings.ToLower(name)
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") ||
			slices.Contains(strings.Split(folded, "/"), ".git") || seen[folded] {
			return errors.New("invalid or duplicate host verification input path")
		}
		seen[folded] = true
	}
	return nil
}

// snapshotVerificationInputs copies only named data files, without executing
// repository tools or exposing the rest of the worktree to the verifier.
func snapshotVerificationInputs(ctx context.Context, root *os.Root, dst string, paths []string) (string, error) {
	if err := ValidateVerificationInputs(paths); err != nil {
		return "", err
	}
	if root == nil {
		return "", errors.New("missing verification task worktree")
	}
	ordered := slices.Clone(paths)
	slices.Sort(ordered)
	digest := sha256.New()
	remaining := int64(16 * 1024 * 1024)
	for _, name := range ordered {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
			if info, err := root.Lstat(parent); err != nil || !info.IsDir() {
				return "", errors.New("host verification input has an unavailable or linked parent")
			}
		}
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > remaining {
			return "", errors.New("host verification input must be a regular file within the size limit")
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Nlink != 1 {
			return "", errors.New("host verification input must not be a hard link")
		}
		if err := copyVerificationInput(root, name, info, dst, digest); err != nil {
			return "", err
		}
		remaining -= info.Size()
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func copyVerificationInput(root *os.Root, name string, info fs.FileInfo, dst string, digest io.Writer) error {
	in, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errors.New("cannot open host verification input")
	}
	defer in.Close()
	if opened, err := in.Stat(); err != nil || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		return errors.New("host verification input changed while staging")
	}
	path := filepath.Join(dst, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.New("cannot create staged input directory")
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400)
	if err != nil {
		return errors.New("cannot create staged verification input")
	}
	// Frame paths and sizes so the digest identifies the exact file set and bytes.
	_, _ = fmt.Fprintf(digest, "%d:%s:%d:", len(name), name, info.Size())
	n, copyErr := io.Copy(io.MultiWriter(out, digest), io.LimitReader(in, info.Size()+1))
	if closeErr := out.Close(); copyErr != nil || closeErr != nil || n != info.Size() {
		return errors.New("host verification input changed or could not be staged")
	}
	return nil
}
