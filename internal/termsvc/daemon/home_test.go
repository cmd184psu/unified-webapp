package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func containsString(list []string, want string) bool {
	for _, entry := range list {
		if entry == want {
			return true
		}
	}
	return false
}

func TestValidateHomeUnderRoot(t *testing.T) {
	root := t.TempDir()
	if err := ValidateHome(filepath.Join(root, "alice"), root); err != nil {
		t.Fatalf("under root rejected: %v", err)
	}
	if err := ValidateHome("bob", root); err != nil {
		t.Fatalf("relative home rejected: %v", err)
	}
	outside := filepath.Join(root, "..", "outside")
	if err := ValidateHome(outside, root); !errors.Is(err, ErrHomeOutsideRoot) {
		t.Fatalf("outside home error = %v, want ErrHomeOutsideRoot", err)
	}
	sibling := root + "-other"
	if err := ValidateHome(sibling, root); !errors.Is(err, ErrHomeOutsideRoot) {
		t.Fatalf("sibling home error = %v, want ErrHomeOutsideRoot", err)
	}
	if err := ValidateHome(filepath.Join(root, "alice"), ""); !errors.Is(err, ErrHomeOutsideRoot) {
		t.Fatalf("missing root error = %v, want ErrHomeOutsideRoot", err)
	}
}

func TestPrepareHomeMode0700(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "bob")
	if err := PrepareHome(home, root); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("mode = %o, want 0700", info.Mode().Perm())
	}
}

func TestApplyHomeSetsXdgAndOverridesExisting(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "carol")
	spec, err := ApplyHome(proto.Spec{
		Home: home,
		Env:  []string{"ONLY=one", "HOME=/wrong", "XDG_CONFIG_HOME=/wrong"},
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	want := HomeEnv(home)
	for _, entry := range want {
		if !containsString(spec.Env, entry) {
			t.Fatalf("env %v missing %q", spec.Env, entry)
		}
	}
	if !containsString(spec.Env, "ONLY=one") {
		t.Fatalf("env %v lost ONLY=one", spec.Env)
	}
	if containsString(spec.Env, "HOME=/wrong") || containsString(spec.Env, "XDG_CONFIG_HOME=/wrong") {
		t.Fatalf("env %v kept wrong home entries", spec.Env)
	}
}

func TestApplyHomeRejectsOutsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "..", "escape")
	_, err := ApplyHome(proto.Spec{Home: outside}, root)
	if !errors.Is(err, ErrHomeOutsideRoot) {
		t.Fatalf("error = %v, want ErrHomeOutsideRoot", err)
	}
	if _, statErr := os.Stat(outside); statErr == nil {
		t.Fatal("outside home directory was created")
	}
}

func TestTwoSessionsIsolatedHomes(t *testing.T) {
	root := t.TempDir()
	script := `printf '%s\n' "$HOME"; printf '%s\n' "$XDG_CONFIG_HOME"; printf '%s\n' "$XDG_DATA_HOME"; printf '%s\n' "$XDG_CACHE_HOME"; printf 'own\n' > "$HOME/own"`
	aliceSpec, err := ApplyHome(proto.Spec{
		Name: "alice",
		Argv: []string{"/bin/sh", "-c", script},
		Home: filepath.Join(root, "alice"),
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	bobSpec, err := ApplyHome(proto.Spec{
		Name: "bob",
		Argv: []string{"/bin/sh", "-c", script},
		Home: filepath.Join(root, "bob"),
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	alice, err := Start(aliceSpec, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.Kill() })
	bob, err := Start(bobSpec, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bob.Kill() })

	waitForDead(t, alice)
	waitForDead(t, bob)

	aliceHome := filepath.Join(root, "alice")
	bobHome := filepath.Join(root, "bob")
	for _, tc := range []struct {
		name  string
		home  string
		other string
		s     *Session
	}{
		{"alice", aliceHome, bobHome, alice},
		{"bob", bobHome, aliceHome, bob},
	} {
		out := string(tc.s.Ring.Read())
		for _, want := range []string{
			tc.home,
			filepath.Join(tc.home, ".config"),
			filepath.Join(tc.home, ".local", "share"),
			filepath.Join(tc.home, ".cache"),
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("%s output %q missing %q", tc.name, out, want)
			}
		}
		if strings.Contains(out, tc.other) {
			t.Fatalf("%s output %q saw other home %q", tc.name, out, tc.other)
		}
		if _, err := os.Stat(filepath.Join(tc.home, "own")); err != nil {
			t.Fatalf("%s file missing: %v", tc.name, err)
		}
	}
}
