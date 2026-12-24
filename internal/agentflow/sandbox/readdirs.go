//go:build !darwin

package sandbox

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// readDirArgs mounts the folders of spec.ReadDirs read-only at their own paths, and blanks out what is closed
// inside them. A folder that does not exist is left out, and so is one that lies inside something closed.
func readDirArgs(spec Spec) []string {
	if len(spec.ReadDirs) == 0 {
		return nil
	}
	closed := closedPaths(spec)
	open := slices.Clone(spec.ReadDirs)
	slices.SortFunc(open, byLength) // a folder before those inside it
	var args, blanks []string
	for _, dir := range open {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || insideAny(closed, real) {
			continue
		}
		args = append(args, "--ro-bind", real, dir)
		for _, path := range closed {
			if inner, err := filepath.Rel(real, path); err == nil && filepath.IsLocal(inner) {
				blanks = append(blanks, blankArgs(path, filepath.Join(dir, inner))...)
			}
		}
	}
	return append(args, blanks...)
}

func byLength(a, b string) int { return cmp.Compare(len(a), len(b)) }

func insideAny(folders []string, path string) bool {
	for _, folder := range folders {
		if within(folder, path) {
			return true
		}
	}
	return false
}

// blankArgs puts an empty folder or file over a path. The folder is in memory: the stage's own folders may have to be
// mounted in it, and what the stage writes there goes with it.
func blankArgs(path, shown string) []string {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if fi.IsDir() {
		return []string{"--tmpfs", shown}
	}
	return []string{"--ro-bind", "/dev/null", shown}
}

// closedPaths are what no stage may read, with links resolved: the folders the project bars, AF's data folder, and
// the keys of the user AF runs as.
func closedPaths(spec Spec) []string {
	var out []string
	for _, dir := range spec.HideDirs {
		out = append(out, resolved(dir))
	}
	if data := dataDirOf(spec.StageHome); data != "" {
		out = append(out, resolved(data))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return out
	}
	home = resolved(home)
	for _, name := range homeSecrets {
		out = append(out, filepath.Join(home, name))
	}
	keyFile := regexp.MustCompile(fmt.Sprintf(homeSecretRegex, regexp.QuoteMeta(home)))
	entries, _ := os.ReadDir(home) // one that cannot be read has nothing to hide from a stage either
	for _, entry := range entries {
		if path := filepath.Join(home, entry.Name()); keyFile.MatchString(path) {
			out = append(out, path)
		}
	}
	return out
}
