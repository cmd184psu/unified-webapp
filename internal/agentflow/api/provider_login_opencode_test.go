package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	opencodeAddress       = "https://opencode.ai/device"
	opencodeCode          = "XXXX-XXXX"
	opencodeSignedInList  = `printf '%s\n' '[{"id":"opencode","name":"opencode","connections":[{"label":"opencode@example.com","token":"TOKEN-OPENCODE"}]}]'`
	opencodeSignedOutList = `printf '[]\n'`
	opencodeDeviceLines   = []string{
		`printf 'https://opencode.ai/device\n'`,
		`printf 'Enter code: XXXX-XXXX\n'`,
	}
)

// providerOpenCodeScript returns a stand-in opencode whose `auth list` runs authList and whose
// sign-in runs body.
func providerOpenCodeScript(t *testing.T, authList, body string) string {
	t.Helper()
	head := "if [ \"$1\" = \"auth\" ] && [ \"$2\" = \"list\" ]; then\n" + authList + "\nexit 0\nfi\n"
	return providerScript(t, head+body)
}

// opencodePrintsAddressAndCode checks that a stand-in printing the address and the code answers waiting.
func opencodePrintsAddressAndCode(t *testing.T) {
	t.Helper()
	sm, _ := newProviderLoginManager(t)
	body := strings.Join(opencodeDeviceLines, "\n") + "\nsleep 1\n"
	script := providerOpenCodeScript(t, opencodeSignedOutList, body)
	sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
	got := startProviderLogin(t, sm, "opencode", "home-1")
	if got.State != "waiting" || got.URL != opencodeAddress || got.Code != opencodeCode {
		t.Fatalf("start = %+v, want waiting with %s and code %s", got, opencodeAddress, opencodeCode)
	}
}

// opencodeRejectsForeignAddresses checks that an address on another host fails and that neither the
// address nor a secret reaches the answer.
func opencodeRejectsForeignAddresses(t *testing.T) {
	t.Helper()
	const secret = "OPENCODE-TOKEN-SECRET-5512"
	cases := []struct {
		name    string
		address string
	}{
		{"http scheme", "http://opencode.ai/device"},
		{"wrong host", "https://evil.example/device"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sm, _ := newProviderLoginManager(t)
			sm.LoginStartWait = 500 * time.Millisecond
			body := "printf '" + tc.address + "\\n'\nprintf '" + secret + "\\n'\nsleep 1\n"
			script := providerOpenCodeScript(t, opencodeSignedOutList, body)
			sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
			got := startProviderLogin(t, sm, "opencode", "home-1")
			if got.State != "failed" || got.Reason != "no address printed" {
				t.Fatalf("start = %+v, want failed with no address printed", got)
			}
			if got.URL != "" {
				t.Fatalf("the foreign address was returned: %q", got.URL)
			}
			raw, _ := json.Marshal(got)
			for _, carried := range []string{"evil.example", "http://", secret} {
				if strings.Contains(string(raw), carried) {
					t.Fatalf("the answer carries %q: %s", carried, raw)
				}
			}
		})
	}
}

// opencodeStopsAfterExpiry checks that the time limit fails the entry and stops the program.
func opencodeStopsAfterExpiry(t *testing.T) {
	t.Helper()
	sm, _ := newProviderLoginManager(t)
	sm.LoginLife = 800 * time.Millisecond
	sm.LoginTick = 15 * time.Millisecond
	beats := filepath.Join(t.TempDir(), "beats.txt")
	script := providerOpenCodeScript(t, opencodeSignedOutList, providerHeartbeatBody(beats, opencodeDeviceLines...))
	sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
	if got := startProviderLogin(t, sm, "opencode", "home-1"); got.State != "waiting" {
		t.Fatalf("start = %+v, want waiting", got)
	}
	got := waitProviderLoginNotWaiting(t, sm, "opencode", "home-1")
	if got.State != "failed" || got.Reason != "ran out after 15 minutes" {
		t.Fatalf("poll = %+v, want failed with ran out after 15 minutes", got)
	}
	assertProviderProgramStopped(t, beats)
}

// opencodeStopsAfterRecordedFailure checks that recording a failure stops a running program.
func opencodeStopsAfterRecordedFailure(t *testing.T) {
	t.Helper()
	sm, _ := newProviderLoginManager(t)
	beats := filepath.Join(t.TempDir(), "beats.txt")
	script := providerOpenCodeScript(t, opencodeSignedOutList, providerHeartbeatBody(beats, opencodeDeviceLines...))
	sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
	if got := startProviderLogin(t, sm, "opencode", "home-1"); got.State != "waiting" {
		t.Fatalf("start = %+v, want waiting", got)
	}
	sm.providerMu.Lock()
	entry := sm.providerSignIns[providerLoginKey("opencode", "home-1")]
	sm.providerMu.Unlock()
	if entry == nil {
		t.Fatal("no running entry for opencode home-1")
	}
	sm.providerLoginSetFailed(entry, providerReasonExited)
	assertProviderProgramStopped(t, beats)
}

// opencodeFailsAfterExitError checks that a program that ends with an error fails the entry.
func opencodeFailsAfterExitError(t *testing.T) {
	t.Helper()
	sm, _ := newProviderLoginManager(t)
	body := strings.Join(opencodeDeviceLines, "\n") + "\nsleep 0.2\nexit 3\n"
	script := providerOpenCodeScript(t, opencodeSignedOutList, body)
	sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
	got := startProviderLogin(t, sm, "opencode", "home-1")
	if got.State == "waiting" {
		got = waitProviderLoginNotWaiting(t, sm, "opencode", "home-1")
	}
	if got.State != "failed" || got.Reason != "program exited with an error" {
		t.Fatalf("answer = %+v, want failed with program exited with an error", got)
	}
}

// opencodeStopsAfterSuccess checks that `auth list` reporting a sign-in stops the running program.
func opencodeStopsAfterSuccess(t *testing.T) {
	t.Helper()
	sm, _ := newProviderLoginManager(t)
	beats := filepath.Join(t.TempDir(), "beats.txt")
	signedIn := filepath.Join(t.TempDir(), "signed-in")
	authList := "if [ -e " + fmt.Sprintf("%q", signedIn) + " ]; then\n" + opencodeSignedInList +
		"\nelse\n" + opencodeSignedOutList + "\nfi"
	script := providerOpenCodeScript(t, authList, providerHeartbeatBody(beats, opencodeDeviceLines...))
	sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
	if got := startProviderLogin(t, sm, "opencode", "home-1"); got.State != "waiting" {
		t.Fatalf("start = %+v, want waiting", got)
	}
	writeProviderFile(t, signedIn, "")
	got := pollProviderLoginUntil(t, sm, "opencode", "home-1", 5*time.Second, func(p ProviderLogin) bool {
		return p.State == "signed_in"
	})
	if got.Email != "opencode@example.com" {
		t.Fatalf("poll = %+v, want signed_in as opencode@example.com", got)
	}
	assertProviderProgramStopped(t, beats)
}

func TestProviderLoginOpenCodeStandInPrintsAddressAndCode(t *testing.T) {
	opencodePrintsAddressAndCode(t)
}

func TestProviderLoginStateReadsOpenCodeAuthJSON(t *testing.T) {
	t.Run("opencode signed in", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		script := providerOpenCodeScript(t, opencodeSignedInList, "")
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got, err := sm.ProviderLoginState(context.Background(), "opencode", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "signed_in" || got.Email != "opencode@example.com" {
			t.Fatalf("state = %+v, want signed_in as opencode@example.com", got)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "TOKEN-OPENCODE") {
			t.Fatalf("the answer carries a token: %s", raw)
		}
	})

	t.Run("opencode signed out", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		script := providerOpenCodeScript(t, opencodeSignedOutList, "")
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got, err := sm.ProviderLoginState(context.Background(), "opencode", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" || got.Email != "" {
			t.Fatalf("state = %+v, want none", got)
		}
	})
}

func TestProviderLoginRejectsForeignOpenCodeAddresses(t *testing.T) {
	opencodeRejectsForeignAddresses(t)
}

func TestProviderLoginOpenCodeStopsTheProgram(t *testing.T) {
	t.Run("success stops the program", opencodeStopsAfterSuccess)
	t.Run("failure stops the program", opencodeFailsAfterExitError)
	t.Run("expiry stops the program", opencodeStopsAfterExpiry)
	t.Run("recorded failure stops the program", opencodeStopsAfterRecordedFailure)
}

func TestProviderLoginOpenCode(t *testing.T) {
	t.Run("stand-in prints the address and the code", opencodePrintsAddressAndCode)
	t.Run("foreign-host address fails and stays out of the answer", opencodeRejectsForeignAddresses)
	t.Run("failure fails the program", opencodeFailsAfterExitError)
	t.Run("expiry stops the program", opencodeStopsAfterExpiry)
}

func TestProviderLoginFindLoginProgramOpenCodeCommonLocation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(binDir, "opencode")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sm := &SeatManager{}
	got, err := sm.findLoginProgram("opencode")
	if err != nil {
		t.Fatalf("findLoginProgram: %v", err)
	}
	if got != path {
		t.Fatalf("findLoginProgram = %q, want %q", got, path)
	}
}

func TestProviderLoginOpenCodeNameTextFallback(t *testing.T) {
	got, ok := providerLoginOpenCodeName("nothing here\nOpenCode alice extra\n")
	if !ok || got != "OpenCode" {
		t.Fatalf("text fallback = %q, %v, want OpenCode, true", got, ok)
	}
}
