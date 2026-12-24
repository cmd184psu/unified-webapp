package db

import (
	"path/filepath"
	"testing"

	"go.uber.org/goleak"
)

// A failed Open must not leave the connection opener goroutine behind.
func TestOpenFailureClosesTheDatabase(t *testing.T) {
	defer goleak.VerifyNone(t)
	if _, err := Open(filepath.Join(t.TempDir(), "missing-dir", "issues.db")); err == nil {
		t.Fatal("Open in a directory that does not exist succeeded")
	}
}
