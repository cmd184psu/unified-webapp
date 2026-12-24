package store

import "testing"

func TestValidKey(t *testing.T) {
	good := map[string]string{"eng": "ENG", " PLAT ": "PLAT", "fs3": "FS3", "unified": "UNIFIED", "ABCDEFGH": "ABCDEFGH", "a1b2c3": "A1B2C3"}
	for in, want := range good {
		got, err := validKey(in)
		if err != nil || got != want {
			t.Errorf("validKey(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "AB", "ABCDEFGHI", "3FS", "123", "FS-3", "FS 3", "FS_3", "É12"} {
		if got, err := validKey(in); err == nil {
			t.Errorf("validKey(%q) = %q; want an error", in, got)
		}
	}
}
