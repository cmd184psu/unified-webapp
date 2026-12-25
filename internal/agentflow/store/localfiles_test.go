package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLocalFilesAreKeptAndChecked(t *testing.T) {
	st, _ := openTemp(t)
	ctx := context.Background()
	repo := mkRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "data", "big"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := Project{Slug: "proj", RepoPath: repo, ModelScope: "any", LocalFiles: []string{"data/big"}}
	if err := st.CreateProject(ctx, "t", p); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetProject(ctx, "proj")
	if err != nil || !slices.Equal(got.LocalFiles, p.LocalFiles) {
		t.Fatalf("local files = %q, %v", got.LocalFiles, err)
	}
	for _, name := range []string{"", ".", "..", "../other", "/data", "data/", ".git", ".git/config", "gone"} {
		p.LocalFiles = []string{name}
		var invalid *FieldError
		if err := st.UpdateProject(ctx, "t", p); !errors.As(err, &invalid) || invalid.Field != "local_files[0]" {
			t.Errorf("%q: %v", name, err)
		}
	}
}
