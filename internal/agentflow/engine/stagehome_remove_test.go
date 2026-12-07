//go:build darwin || linux

// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A Go module cache is read-only (dirs 0555, files 0444); removing a stage home
// that holds one must still work.
func TestRemoveStageHomeDirReadOnlyModuleCache(t *testing.T) {
	base := t.TempDir()
	mod := filepath.Join(base, "home", "go", "pkg", "mod", "x.org", "m@v1")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "a_test.go"), []byte("package m"), 0o444); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{mod, filepath.Dir(mod), filepath.Join(base, "home", "go", "pkg", "mod")} {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, _ error) error { _ = os.Chmod(p, 0o755); return nil })
	})
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	volume, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	mount, err := stageHomeMount(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeStageHomeDir(context.Background(), root, "home", volume, mount, nil); err != nil {
		t.Fatalf("remove read-only home: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "home")); !os.IsNotExist(err) {
		t.Fatalf("home still there: %v", err)
	}
}
