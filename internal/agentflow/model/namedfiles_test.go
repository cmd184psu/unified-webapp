package model

import (
	"slices"
	"testing"
)

func TestCovers(t *testing.T) {
	names := []string{"a.txt", "web/js/"}
	for file, want := range map[string]bool{
		"a.txt": true, "a.txt.bak": false, "web/js/app.ts": true, "web/json.ts": false, "web": false,
	} {
		if got := Covers(names, file); got != want {
			t.Errorf("Covers(%q) = %v, want %v", file, got, want)
		}
	}
	if !Covers([]string{"."}, "anything") || Covers(nil, "anything") {
		t.Error("the whole project is \".\", and no names cover nothing")
	}
}

func TestWritableFilesAddsTheLockFileOfANamedPackageFile(t *testing.T) {
	got := WritableFiles(TaskDef{FilesTouched: []string{"main.go", "tool/go.mod", "web/package.json", "go.mod", "go.sum"}})
	want := []string{"main.go", "tool/go.mod", "web/package.json", "go.mod", "go.sum", "tool/go.sum", "web/package-lock.json"}
	if !slices.Equal(got, want) {
		t.Errorf("WritableFiles = %v, want %v", got, want)
	}
}
