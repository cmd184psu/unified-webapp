package model

import (
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Covers reports whether file is one of names, or lies in a folder that is one of them.
func Covers(names []string, file string) bool {
	for _, name := range names {
		name = path.Clean(filepath.ToSlash(name))
		if name == "." || file == name || strings.HasPrefix(file, name+"/") {
			return true
		}
	}
	return false
}

// lockFiles are the files a package tool writes itself beside the one a task edits.
var lockFiles = map[string]string{
	"go.mod":       "go.sum",
	"package.json": "package-lock.json",
}

// WritableFiles are the files a task may leave changed: the ones it names, and the lock file of a
// named package file. A task that names no files is not held to any.
func WritableFiles(d TaskDef) []string {
	out := slices.Clone(d.FilesTouched)
	for _, f := range d.FilesTouched {
		lock, ok := lockFiles[path.Base(f)]
		if !ok {
			continue
		}
		if lock = path.Join(path.Dir(f), lock); !slices.Contains(out, lock) {
			out = append(out, lock)
		}
	}
	return out
}
