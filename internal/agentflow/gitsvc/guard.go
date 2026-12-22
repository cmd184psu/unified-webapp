package gitsvc

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ViolationFiles: a model that must not change anything changed or deleted a file.
const ViolationFiles = "files"

// FileGuard remembers a worktree's files so that a review can be held to reading them. It covers
// what git's own snapshot does not: the files on disk, including ones git has never stored. It
// keeps the contents that differ from HEAD itself, so nothing done to the repository loses them.
type FileGuard struct {
	Head string `json:"head"`
	// Kept is every file that differed from HEAD, or was untracked, when the guard was taken.
	Kept map[string]KeptFile `json:"kept"`
}

// KeptFile is one file as it was. Missing records a tracked file that was already deleted.
type KeptFile struct {
	Data    []byte      `json:"data,omitempty"`
	Mode    fs.FileMode `json:"mode,omitempty"`
	Missing bool        `json:"missing,omitempty"`
}

// GuardFiles records wt's files. With a file name it reuses the guard saved there, so a stage
// adopted after a restart is still held to the files it started with.
func (s *Service) GuardFiles(ctx context.Context, repo, wt, file string) (*FileGuard, error) {
	if b, err := os.ReadFile(file); err == nil {
		g := &FileGuard{}
		return g, json.Unmarshal(b, g)
	}
	pre, _, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return nil, err
	}
	head, err := s.runIn(ctx, repo, wt, pre, nil, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return nil, err
	}
	g := &FileGuard{Head: head, Kept: map[string]KeptFile{}}
	dirty, err := s.unlikeHead(ctx, repo, wt, pre, head)
	if err != nil {
		return nil, err
	}
	for _, p := range dirty {
		k, err := readKept(filepath.Join(wt, p))
		if err != nil {
			return nil, err
		}
		g.Kept[p] = k
	}
	if file != "" {
		b, err := json.Marshal(g)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(file, b, 0o600); err != nil {
			return nil, err
		}
	}
	return g, nil
}

// unlikeHead are the paths that differ from head, and the untracked ones git does not ignore.
func (s *Service) unlikeHead(ctx context.Context, repo, wt string, pre []string, head string) ([]string, error) {
	changed, err := s.runIn(ctx, repo, wt, pre, nil, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", head, "--")
	if err != nil {
		return nil, err
	}
	others, err := s.runIn(ctx, repo, wt, pre, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range strings.Split(changed+"\x00"+others, "\x00") {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// readKept reads a file, or a symlink's target, as it is now.
func readKept(path string) (KeptFile, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return KeptFile{Missing: true}, nil
	}
	if err != nil {
		return KeptFile{}, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		to, err := os.Readlink(path)
		return KeptFile{Data: []byte(to), Mode: fs.ModeSymlink}, err
	}
	if !fi.Mode().IsRegular() {
		return KeptFile{Missing: true}, nil
	}
	b, err := os.ReadFile(path)
	return KeptFile{Data: b, Mode: fi.Mode().Perm()}, err
}

// Damage lists the files that were changed or deleted since the guard was taken, and the files
// that have appeared since. It changes nothing.
func (s *Service) Damage(ctx context.Context, repo, wt string, g *FileGuard) (changed, added []string, err error) {
	pre, _, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return nil, nil, err
	}
	dirty, err := s.unlikeHead(ctx, repo, wt, pre, g.Head)
	if err != nil {
		return nil, nil, err
	}
	for p, was := range g.Kept {
		now, err := readKept(filepath.Join(wt, p))
		if err != nil {
			return nil, nil, err
		}
		if now.Missing != was.Missing || now.Mode != was.Mode || string(now.Data) != string(was.Data) {
			changed = append(changed, p)
		}
	}
	for _, p := range dirty {
		if _, kept := g.Kept[p]; kept {
			continue
		}
		// Clean when the guard was taken: in head it has been changed, otherwise it is new.
		if _, err := s.runIn(ctx, repo, wt, pre, nil, "cat-file", "-e", g.Head+":"+p); err == nil {
			changed = append(changed, p)
		} else {
			added = append(added, p)
		}
	}
	slices.Sort(changed)
	slices.Sort(added)
	return changed, added, nil
}

// RestoreFiles puts back every changed or deleted file and takes away the ones that appeared.
// Nothing is thrown away: what it replaces or takes away is moved under aside, by the same path.
// It returns the changed files; appearing files (a test run's leftovers) are not a violation.
func (s *Service) RestoreFiles(ctx context.Context, repo, wt string, g *FileGuard, aside string) ([]string, error) {
	changed, added, err := s.Damage(ctx, repo, wt, g)
	if err != nil {
		return nil, err
	}
	pre, _, err := s.wtPre(ctx, repo, wt)
	if err != nil {
		return nil, err
	}
	for _, p := range append(added, changed...) {
		if err := setAside(filepath.Join(wt, p), filepath.Join(aside, p)); err != nil {
			return changed, err
		}
	}
	for _, p := range changed {
		was, kept := g.Kept[p]
		if !kept {
			if _, err := s.runIn(ctx, repo, wt, pre, nil, "checkout", g.Head, "--", ":(literal)"+p); err != nil {
				return changed, err
			}
			continue
		}
		if err := writeKept(filepath.Join(wt, p), was); err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// setAside moves whatever is at path to to; nothing there is not an error.
func setAside(path, to string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if os.Rename(path, to) == nil {
		return nil
	}
	// Another volume: copy, then take the original away.
	k, err := readKept(path)
	if err != nil {
		return err
	}
	if err := writeKept(to, k); err != nil {
		return err
	}
	return os.Remove(path)
}

func writeKept(path string, k KeptFile) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if k.Missing {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if k.Mode == fs.ModeSymlink {
		return os.Symlink(string(k.Data), path)
	}
	return os.WriteFile(path, k.Data, k.Mode)
}
