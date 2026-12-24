package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestTheBuildScreensFirstViewIsASetting(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "af.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if s, err := st.GetSettings(ctx); err != nil || s.BuildView != "board" {
		t.Errorf("view = %q, %v; want the board on a new installation", s.BuildView, err)
	}
	if err := st.UpdateSettings(ctx, "t", map[string]string{"build_view": "checklist"}); err != nil {
		t.Fatal(err)
	}
	if s, err := st.GetSettings(ctx); err != nil || s.BuildView != "checklist" {
		t.Errorf("view = %q, %v", s.BuildView, err)
	}
	var invalid *FieldError
	if err := st.UpdateSettings(ctx, "t", map[string]string{"build_view": "graph"}); !errors.As(err, &invalid) {
		t.Errorf("err = %v, want an unknown view refused", err)
	}
}
