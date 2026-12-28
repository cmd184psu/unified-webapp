package verify

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// skippedInCopy are the build directories a verify copy leaves out: the
// command regenerates them, and they are stale the moment they are copied. A
// worktree's .git file is copied: it points at git data that a check sees read-only.
var skippedInCopy = map[string]bool{"bin": true, "obj": true}

// leftOutOfCopy says whether a verify copy goes without a folder. The programs of installed web packages are in
// folders named bin too, and no command builds those again.
func leftOutOfCopy(rel, name string) bool {
	if name == ".git" {
		return true
	}
	return skippedInCopy[name] && !strings.Contains("/"+filepath.ToSlash(rel), "/node_modules/")
}

// CopyWorktree copies src into dst for a verify run that has to write inside
// the tree (verify_in_copy, AF-6): a feedback command verifies a worktree
// bound read-only, and a toolchain such as .NET writes bin/ and obj/ next to
// the sources. dst is replaced. Symlinks are recreated as links and other
// irregular files are skipped.
func CopyWorktree(dst, src string) error {
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("verify: reset copy %s: %w", dst, err)
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if d.IsDir() && leftOutOfCopy(rel, d.Name()) {
			return fs.SkipDir
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			fi, err := d.Info()
			if err != nil {
				return err
			}
			return os.MkdirAll(target, fi.Mode().Perm())
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case d.Type().IsRegular():
			return copyFile(p, target)
		default:
			return nil
		}
	})
}

func copyFile(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// Keep the source's last-change time: a check runs this copy with no
	// network, and make takes a tool whose time moved for out of date.
	if err := os.Chtimes(dst, fi.ModTime(), fi.ModTime()); err != nil {
		return fmt.Errorf("verify: set time on %s: %w", dst, err)
	}
	return nil
}
