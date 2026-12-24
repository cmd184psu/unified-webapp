package opencode

import (
	"context"
	"errors"
	"os"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestKiloDirsKeepsAuthOutOfTheRealDataDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	config := filepath.Join(home, ".config", "kilo")
	data := filepath.Join(home, ".local", "share", "kilo")
	if err := os.MkdirAll(config, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	auth := filepath.Join(data, "auth.json")
	if err := os.WriteFile(auth, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	binds, env, err := kiloDirs(stage)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(HomeDir(stage), ".local", "share", "kilo", "auth.json")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("auth link: %v", err)
	}
	if runtime.GOOS == "darwin" {
		if target != auth || env["XDG_CONFIG_HOME"] != filepath.Join(home, ".config") {
			t.Fatalf("darwin target=%q env=%v", target, env)
		}
	} else {
		if target != "/sandbox/kilo-auth" || env["XDG_CONFIG_HOME"] != "/sandbox/kilo-config" {
			t.Fatalf("target=%q env=%v", target, env)
		}
	}
	var got []string
	for _, b := range binds {
		got = append(got, b.Src+"->"+b.Dst)
	}
	want := config + "->" + config
	if runtime.GOOS != "darwin" {
		want = config + "->/sandbox/kilo-config/kilo"
	}
	if !strings.Contains(strings.Join(got, ","), want) {
		t.Fatalf("binds = %v, want %s", got, want)
	}
}

func TestKiloLoginPreflightClassification(t *testing.T) {
	for _, tc := range []struct {
		name            string
		wantUnavailable bool
	}{
		{"missing-config", true}, {"missing-auth", true}, {"wrong-auth-type", true}, {"missing-project", false}, {"broken-stage", false}, {"explicit-host", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			h := newHarness(t, "", 0, "")
			a := h.adapter()
			req := h.request([]byte("test"))
			req.Backend.APIType = KiloAPIType
			req.Backend.CLIPath = h.bin
			if tc.name == "explicit-host" {
				req.Backend.Host = "https://example.invalid"
			}
			if tc.name != "missing-config" {
				if err := os.MkdirAll(filepath.Join(home, ".config", "kilo"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			auth := filepath.Join(home, ".local", "share", "kilo", "auth.json")
			if tc.name == "wrong-auth-type" {
				if err := os.MkdirAll(auth, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "broken-stage" {
				if err := os.MkdirAll(filepath.Dir(auth), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(auth, []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(HomeDir(h.stage), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(HomeDir(h.stage), ".local"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			a.Command = SandboxCommand(func(r runner.Request) (string, string, error) {
				if tc.name == "missing-project" {
					return "", "", os.ErrNotExist
				}
				return h.worktree, h.worktree, nil
			}, nil)
			res, err := a.Run(context.Background(), req)
			if err == nil {
				t.Fatal("expected failed preflight")
			}
			var re *runner.Error
			classified := errors.As(err, &re) && re.Class == runner.ErrUnreachable
			if classified != tc.wantUnavailable || (res.ErrClass == runner.ErrUnreachable) != tc.wantUnavailable {
				t.Fatalf("unavailable=%v result=%s err=%v; want unavailable=%v", classified, res.ErrClass, err, tc.wantUnavailable)
			}
			if _, e := os.Stat(filepath.Join(h.rec, "argv")); !errors.Is(e, os.ErrNotExist) {
				t.Fatalf("model command ran: %v", e)
			}
		})
	}
}
