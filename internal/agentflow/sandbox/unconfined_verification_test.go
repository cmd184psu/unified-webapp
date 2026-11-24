package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnconfinedVerificationPublishJSON(t *testing.T) {
	src := filepath.Join(t.TempDir(), "candidate.json")
	dest := filepath.Join(t.TempDir(), "fixture.json")
	const original = `{"version":1}`
	const updated = `{"version":2}`
	if err := os.WriteFile(dest, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	assert := func(want string) {
		t.Helper()
		body, err := os.ReadFile(dest)
		if err != nil || string(body) != want {
			t.Fatalf("output = %q, %v; want %s", body, err, want)
		}
	}
	if err := os.WriteFile(src, []byte("truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishVerificationJSON(src, dest); err == nil {
		t.Fatal("invalid JSON published")
	}
	assert(original)
	if err := os.WriteFile(src, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishVerificationJSON(src, dest); err != nil {
		t.Fatal(err)
	}
	assert(updated)
}
