package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// newProviderLoginManager builds a SeatManager whose homes root is a temporary folder, with short timings.
func newProviderLoginManager(t *testing.T) (*SeatManager, string) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root := t.TempDir()
	if err := st.UpdateSettings(context.Background(), "t", map[string]string{"seat_mux": "termsvc:" + root + "/termd.sock"}); err != nil {
		t.Fatal(err)
	}
	sm := &SeatManager{Store: st, LoginStartWait: providerLoginStartWait, LoginLife: 10 * time.Second, LoginTick: 20 * time.Millisecond}
	return sm, filepath.Join(root, "homes")
}

func providerScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "login.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
func writeProviderFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
func testProviderJWT(email string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"` + email + `","sub":"u1"}`))
	return header + "." + payload + ".signature"
}
func startProviderLogin(t *testing.T, sm *SeatManager, program, home string) ProviderLogin {
	t.Helper()
	got, err := sm.ProviderLoginStart(context.Background(), program, home)
	if err != nil {
		t.Fatalf("start %s %s: %v", program, home, err)
	}
	if got.State == "" {
		t.Fatalf("start %s %s returned no state: %+v", program, home, got)
	}
	return got
}
func pollProviderLoginUntil(t *testing.T, sm *SeatManager, program, home string, timeout time.Duration, want func(ProviderLogin) bool) ProviderLogin {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last ProviderLogin
	for {
		got, err := sm.ProviderLoginPoll(context.Background(), program, home)
		if err != nil {
			t.Fatalf("poll %s %s: %v", program, home, err)
		}
		last = got
		if want(got) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("poll %s %s did not reach the wanted state: last %+v", program, home, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func waitProviderLoginNotWaiting(t *testing.T, sm *SeatManager, program, home string) ProviderLogin {
	t.Helper()
	return pollProviderLoginUntil(t, sm, program, home, 5*time.Second, func(p ProviderLogin) bool {
		return p.State != "waiting" && p.State != ""
	})
}
func countProviderLines(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatal(err)
	}
	return strings.Count(string(raw), "\n")
}
func readProviderFields(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			out[k] = v
		}
	}
	return out
}

// providerHeartbeatBody returns the shell lines that print the given lines on the first loop and
// then keep a heartbeat. The loop is bounded so a missed stop cannot leave a program behind for long.
func providerHeartbeatBody(beats string, prints ...string) string {
	var b strings.Builder
	b.WriteString("i=0\nwhile [ $i -lt 100 ]; do\n")
	b.WriteString("  echo x >> " + fmt.Sprintf("%q", beats) + "\n")
	if len(prints) > 0 {
		b.WriteString("  if [ $i -eq 0 ]; then\n")
		for _, p := range prints {
			b.WriteString("    " + p + "\n")
		}
		b.WriteString("  fi\n")
	}
	b.WriteString("  sleep 0.05\n  i=$((i+1))\ndone\n")
	return b.String()
}

// providerHeartbeatScript writes a stand-in program that keeps the heartbeat body above.
func providerHeartbeatScript(t *testing.T, beats string, prints ...string) string {
	t.Helper()
	return providerScript(t, providerHeartbeatBody(beats, prints...))
}
func assertProviderProgramStopped(t *testing.T, beats string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		before := countProviderLines(t, beats)
		time.Sleep(200 * time.Millisecond)
		after := countProviderLines(t, beats)
		if before == after && after > 0 {
			return
		}
	}
	t.Fatalf("the sign-in program is still running: %s keeps growing", beats)
}

var (
	grokAddressLine  = `printf 'Open this URL: https://accounts.x.ai/device?user_code=ABCD-1234\n'`
	grokAddress      = "https://accounts.x.ai/device?user_code=ABCD-1234"
	codexAddress     = "https://auth.openai.com/codex/device"
	codexCode        = "ABCD-1234"
	codexColourLines = []string{
		`printf '\033[32mhttps://auth.openai.com/codex/device\033[0m\n'`,
		`printf 'Enter this one-time code: \033[1;33mABCD-1234\033[0m\n'`,
	}
)

func TestProviderLoginStateReadsGrokAndCodexAuthJSON(t *testing.T) {
	t.Run("grok signed in uses the first email in sorted key order", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		body := `{"zeta":{"email":"zeta@example.com","token":"TOKEN-GROK-Z"},"alpha":{"email":"alpha@example.com","token":"TOKEN-GROK-A"}}`
		writeProviderFile(t, filepath.Join(homesRoot, "home-1", ".grok", "auth.json"), body)
		got, err := sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "signed_in" || got.Email != "alpha@example.com" {
			t.Fatalf("state = %+v, want signed_in as alpha@example.com", got)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "TOKEN-GROK") {
			t.Fatalf("the answer carries a token: %s", raw)
		}
	})

	t.Run("grok signed out", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		writeProviderFile(t, filepath.Join(homesRoot, "home-1", ".grok", "auth.json"), `{"account":{"token":"TOKEN-GROK-OUT"}}`)
		got, err := sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" || got.Email != "" {
			t.Fatalf("state = %+v, want none", got)
		}
	})

	t.Run("grok invalid JSON", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		writeProviderFile(t, filepath.Join(homesRoot, "home-1", ".grok", "auth.json"), `{"account":{"email":`)
		got, err := sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" || got.Email != "" {
			t.Fatalf("state = %+v, want none", got)
		}
	})

	t.Run("grok unreadable file", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		// A directory where the file should be fails os.ReadFile even for root.
		if err := os.MkdirAll(filepath.Join(homesRoot, "home-1", ".grok", "auth.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		got, err := sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" || got.Email != "" {
			t.Fatalf("state = %+v, want none", got)
		}
	})

	t.Run("grok missing file", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		got, err := sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" || got.Email != "" {
			t.Fatalf("state = %+v, want none", got)
		}
	})

	t.Run("codex signed in reads the email claim of tokens.id_token", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		token := testProviderJWT("codex@example.com")
		body := `{"tokens":{"id_token":"` + token + `","access_token":"TOKEN-CODEX-ACCESS","refresh_token":"TOKEN-CODEX-REFRESH"}}`
		writeProviderFile(t, filepath.Join(homesRoot, "home-2", ".codex", "auth.json"), body)
		got, err := sm.ProviderLoginState(context.Background(), "codex", "home-2")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "signed_in" || got.Email != "codex@example.com" {
			t.Fatalf("state = %+v, want signed_in as codex@example.com", got)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "TOKEN-CODEX") || strings.Contains(string(raw), token) {
			t.Fatalf("the answer carries a token: %s", raw)
		}
	})

	t.Run("codex malformed token", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		writeProviderFile(t, filepath.Join(homesRoot, "home-2", ".codex", "auth.json"), `{"tokens":{"id_token":"not-a-jwt","access_token":"TOKEN-CODEX-BAD"}}`)
		got, err := sm.ProviderLoginState(context.Background(), "codex", "home-2")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" || got.Email != "" {
			t.Fatalf("state = %+v, want none", got)
		}
	})

	t.Run("codex missing file", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		got, err := sm.ProviderLoginState(context.Background(), "codex", "home-2")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" || got.Email != "" {
			t.Fatalf("state = %+v, want none", got)
		}
	})
}

func TestProviderLoginStartWaitsForAddressAndLimitsOnePerProgramAndHome(t *testing.T) {
	t.Run("passes home environment, closes stdin and creates folders", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		record := filepath.Join(t.TempDir(), "env.txt")
		body := `{
  printf 'argv=%s\n' "$*"
  printf 'HOME=%s\n' "$HOME"
  printf 'GROK_HOME=%s\n' "${GROK_HOME-}"
  printf 'CODEX_HOME=%s\n' "${CODEX_HOME-}"
  if read line; then printf 'stdin=open\n'; else printf 'stdin=closed\n'; fi
} >> ` + fmt.Sprintf("%q", record) + `
printf 'Open this URL: https://accounts.x.ai/device?user_code=ABCD-1234\n'
sleep 1
`
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State != "waiting" || got.URL != grokAddress {
			t.Fatalf("start = %+v, want waiting with %s", got, grokAddress)
		}
		if got.Code != "" {
			t.Fatalf("grok answer has a code: %q", got.Code)
		}
		fields := readProviderFields(t, record)
		if !strings.Contains(fields["argv"], "login") || !strings.Contains(fields["argv"], "--device-auth") {
			t.Errorf("argv = %q, want the login --device-auth arguments", fields["argv"])
		}
		homeDir := filepath.Join(homesRoot, "home-1")
		if fields["HOME"] != homeDir {
			t.Errorf("HOME = %q, want %q", fields["HOME"], homeDir)
		}
		if fields["GROK_HOME"] != filepath.Join(homeDir, ".grok") {
			t.Errorf("GROK_HOME = %q, want %q", fields["GROK_HOME"], filepath.Join(homeDir, ".grok"))
		}
		if fields["CODEX_HOME"] != "" {
			t.Errorf("CODEX_HOME = %q, want empty for grok", fields["CODEX_HOME"])
		}
		if fields["stdin"] != "closed" {
			t.Errorf("stdin = %q, want closed", fields["stdin"])
		}
	})

	t.Run("concurrent starts run one program and return the same address", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		count := filepath.Join(t.TempDir(), "count.txt")
		body := `echo started >> ` + fmt.Sprintf("%q", count) + "\n" +
			`printf 'https://accounts.x.ai/device?user_code=ABCD-1234\n'` + "\n" +
			"sleep 2\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }

		type result struct {
			got ProviderLogin
			err error
		}
		results := make(chan result, 2)
		ready := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-ready
				got, err := sm.ProviderLoginStart(context.Background(), "grok", "home-2")
				results <- result{got: got, err: err}
			}()
		}
		close(ready)
		wg.Wait()
		close(results)
		for r := range results {
			if r.err != nil {
				t.Fatalf("concurrent start: %v", r.err)
			}
			if r.got.State != "waiting" || r.got.URL != grokAddress {
				t.Fatalf("concurrent start = %+v, want waiting with %s", r.got, grokAddress)
			}
		}
		if n := countProviderLines(t, count); n != 1 {
			t.Fatalf("the sign-in program ran %d times, want 1", n)
		}
	})

	t.Run("grok and codex run at the same time for one home", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		grokBeats := filepath.Join(t.TempDir(), "grok.txt")
		codexBeats := filepath.Join(t.TempDir(), "codex.txt")
		grokScript := providerHeartbeatScript(t, grokBeats, grokAddressLine)
		codexScript := providerHeartbeatScript(t, codexBeats, codexColourLines...)
		sm.FindLoginProgram = func(program string) (string, error) {
			if program == "grok" {
				return grokScript, nil
			}
			return codexScript, nil
		}
		grok := startProviderLogin(t, sm, "grok", "home-3")
		if grok.State != "waiting" || grok.URL != grokAddress {
			t.Fatalf("grok start = %+v, want waiting with %s", grok, grokAddress)
		}
		codex := startProviderLogin(t, sm, "codex", "home-3")
		if codex.State != "waiting" || codex.URL != codexAddress || codex.Code != codexCode {
			t.Fatalf("codex start = %+v, want waiting with %s and code %s", codex, codexAddress, codexCode)
		}
		before := countProviderLines(t, grokBeats)
		time.Sleep(200 * time.Millisecond)
		after := countProviderLines(t, grokBeats)
		if after <= before {
			t.Fatalf("the grok program stopped when codex started: beats %d then %d", before, after)
		}
		if countProviderLines(t, codexBeats) == 0 {
			t.Fatal("the codex program did not run")
		}
	})

	t.Run("reads at most 64 KiB of output", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		sm.LoginStartWait = 400 * time.Millisecond
		body := "i=0\n" +
			"while [ $i -lt 700 ]; do\n" +
			"  printf 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\\n'\n" +
			"  i=$((i+1))\n" +
			"done\n" +
			"printf 'https://accounts.x.ai/device?user_code=ABCD-1234\\n'\n" +
			"sleep 1\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State != "failed" || got.Reason != "no address printed" || got.URL != "" {
			t.Fatalf("start = %+v, want failed with no address printed after reading 64 KiB", got)
		}
	})

	t.Run("no address within the start limit stops the program and fails", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		// The stand-in script is a fresh executable in a temp folder; the OS may take over 100 ms to start it.
		sm.LoginStartWait = 800 * time.Millisecond
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-2")
		if got.State != "failed" || got.Reason != "no address printed" {
			t.Fatalf("start = %+v, want failed with no address printed", got)
		}
		assertProviderProgramStopped(t, beats)
	})
}

func TestProviderLoginFailureReasons(t *testing.T) {
	t.Run("program not found", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		sm.FindLoginProgram = func(program string) (string, error) { return "", errors.New("no such program") }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State != "failed" || got.Reason != "program not found" {
			t.Fatalf("start = %+v, want failed with program not found", got)
		}
		if raw, _ := json.Marshal(got); strings.Contains(string(raw), "no such program") {
			t.Fatalf("the answer carries the lookup error: %s", raw)
		}
	})

	t.Run("program exits non-zero", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		body := `printf 'RAW-PROGRAM-OUTPUT\n'` + "\n" +
			`printf 'https://accounts.x.ai/device?user_code=ABCD-1234\n'` + "\n" +
			"sleep 0.2\n" +
			"exit 3\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State == "waiting" {
			got = waitProviderLoginNotWaiting(t, sm, "grok", "home-1")
		}
		if got.State != "failed" || got.Reason != "program exited with an error" {
			t.Fatalf("answer = %+v, want failed with program exited with an error", got)
		}
		if raw, _ := json.Marshal(got); strings.Contains(string(raw), "RAW-PROGRAM-OUTPUT") {
			t.Fatalf("the answer carries program output: %s", raw)
		}
	})

	t.Run("program exits zero without signing in", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		body := `printf 'RAW-PROGRAM-OUTPUT\n'` + "\n" +
			`printf 'https://accounts.x.ai/device?user_code=ABCD-1234\n'` + "\n" +
			"sleep 0.2\n" +
			"exit 0\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State == "waiting" {
			got = waitProviderLoginNotWaiting(t, sm, "grok", "home-1")
		}
		if got.State != "failed" || got.Reason != "program exited with an error" {
			t.Fatalf("answer = %+v, want failed with program exited with an error", got)
		}
	})

	t.Run("no address printed in time", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		sm.LoginStartWait = 800 * time.Millisecond
		beats := filepath.Join(t.TempDir(), "beats.txt")
		body := "i=0\n" +
			"echo RAW-PROGRAM-OUTPUT\n" +
			"while [ $i -lt 100 ]; do\n" +
			"  echo x >> " + fmt.Sprintf("%q", beats) + "\n" +
			"  sleep 0.05\n" +
			"  i=$((i+1))\n" +
			"done\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State != "failed" || got.Reason != "no address printed" {
			t.Fatalf("start = %+v, want failed with no address printed", got)
		}
		if raw, _ := json.Marshal(got); strings.Contains(string(raw), "RAW-PROGRAM-OUTPUT") {
			t.Fatalf("the answer carries program output: %s", raw)
		}
	})

	t.Run("ran out after the time limit", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		// Give the fresh stand-in script time to start and print its address before the life limit.
		sm.LoginLife = 800 * time.Millisecond
		sm.LoginTick = 15 * time.Millisecond
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats, grokAddressLine)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State != "waiting" {
			t.Fatalf("start = %+v, want waiting", got)
		}
		got = waitProviderLoginNotWaiting(t, sm, "grok", "home-1")
		if got.State != "failed" || got.Reason != "ran out after 15 minutes" {
			t.Fatalf("poll = %+v, want failed with ran out after 15 minutes", got)
		}
		assertProviderProgramStopped(t, beats)
	})

	t.Run("every failed reason is one of the four exact strings", func(t *testing.T) {
		allowed := map[string]bool{
			"program not found":            true,
			"no address printed":           true,
			"program exited with an error": true,
			"ran out after 15 minutes":     true,
		}
		sm, _ := newProviderLoginManager(t)
		sm.FindLoginProgram = func(program string) (string, error) { return "", errors.New("missing") }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State != "failed" || !allowed[got.Reason] {
			t.Fatalf("failed answer = %+v, reason is not one of the four exact reasons", got)
		}
	})
}

func TestProviderLoginRecordingAFailureStopsTheRunningProgram(t *testing.T) {
	sm, _ := newProviderLoginManager(t)
	beats := filepath.Join(t.TempDir(), "beats.txt")
	script := providerHeartbeatScript(t, beats, grokAddressLine)
	sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
	if got := startProviderLogin(t, sm, "grok", "home-1"); got.State != "waiting" {
		t.Fatalf("start = %+v, want waiting", got)
	}
	sm.providerMu.Lock()
	entry := sm.providerSignIns[providerLoginKey("grok", "home-1")]
	sm.providerMu.Unlock()
	if entry == nil {
		t.Fatal("no running entry for grok home-1")
	}
	// Record a failure reason the way every failing path does, while the program still runs.
	sm.providerLoginSetFailed(entry, providerReasonExited)
	assertProviderProgramStopped(t, beats)
}

func TestProviderLoginSignedInStateAndStoppingPrograms(t *testing.T) {
	t.Run("state is signed_in whenever auth.json is signed in, whatever else runs", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats, grokAddressLine)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		if got := startProviderLogin(t, sm, "grok", "home-1"); got.State != "waiting" {
			t.Fatalf("start = %+v, want waiting", got)
		}
		writeProviderFile(t, filepath.Join(homesRoot, "home-1", ".grok", "auth.json"), `{"a":{"email":"now@example.com"}}`)
		got, err := sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "signed_in" || got.Email != "now@example.com" {
			t.Fatalf("state = %+v, want signed_in as now@example.com", got)
		}
	})

	t.Run("start on a signed-in home starts nothing and answers signed_in", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		writeProviderFile(t, filepath.Join(homesRoot, "home-2", ".grok", "auth.json"), `{"a":{"email":"already@example.com"}}`)
		lookups := 0
		sm.FindLoginProgram = func(program string) (string, error) {
			lookups++
			return providerScript(t, "echo should-not-run\n"), nil
		}
		got := startProviderLogin(t, sm, "grok", "home-2")
		if got.State != "signed_in" || got.Email != "already@example.com" {
			t.Fatalf("start = %+v, want signed_in as already@example.com", got)
		}
		if lookups != 0 {
			t.Fatalf("start looked up a program %d times for a signed-in home", lookups)
		}
	})

	t.Run("auth.json becoming signed in while a program runs stops it", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats, grokAddressLine)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		if got := startProviderLogin(t, sm, "grok", "home-3"); got.State != "waiting" {
			t.Fatalf("start = %+v, want waiting", got)
		}
		writeProviderFile(t, filepath.Join(homesRoot, "home-3", ".grok", "auth.json"), `{"a":{"email":"done@example.com"}}`)
		got := pollProviderLoginUntil(t, sm, "grok", "home-3", 5*time.Second, func(p ProviderLogin) bool {
			return p.State == "signed_in"
		})
		if got.Email != "done@example.com" {
			t.Fatalf("poll = %+v, want signed_in as done@example.com", got)
		}
		assertProviderProgramStopped(t, beats)
	})

	t.Run("a program that exits while still signed out reports failed for exit code 0", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		body := `printf 'https://accounts.x.ai/device?user_code=ABCD-1234\n'` + "\n" + "sleep 0.2\nexit 0\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State == "waiting" {
			got = waitProviderLoginNotWaiting(t, sm, "grok", "home-1")
		}
		if got.State != "failed" || got.Reason != "program exited with an error" {
			t.Fatalf("answer = %+v, want failed with program exited with an error", got)
		}
	})

	t.Run("a program that exits while still signed out reports failed for exit code 1", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		body := `printf 'https://accounts.x.ai/device?user_code=ABCD-1234\n'` + "\n" + "sleep 0.2\nexit 1\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State == "waiting" {
			got = waitProviderLoginNotWaiting(t, sm, "grok", "home-1")
		}
		if got.State != "failed" || got.Reason != "program exited with an error" {
			t.Fatalf("answer = %+v, want failed with program exited with an error", got)
		}
	})
}

func TestProviderLoginValidatesHomeAndCreatesFolders(t *testing.T) {
	t.Run("refuses other homes and programs and creates nothing", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		started := 0
		script := providerScript(t, grokAddressLine+"\nsleep 1\n")
		sm.FindLoginProgram = func(program string) (string, error) {
			started++
			return script, nil
		}
		ctx := context.Background()
		for _, home := range []string{"home-5", "../x"} {
			for _, program := range []string{"grok", "codex"} {
				if _, err := sm.ProviderLoginState(ctx, program, home); err == nil {
					t.Errorf("state accepted home %q for %s", home, program)
				}
				if _, err := sm.ProviderLoginStart(ctx, program, home); err == nil {
					t.Errorf("start accepted home %q for %s", home, program)
				}
				if _, err := sm.ProviderLoginPoll(ctx, program, home); err == nil {
					t.Errorf("poll accepted home %q for %s", home, program)
				}
			}
		}
		for _, program := range []string{"claude"} {
			if _, err := sm.ProviderLoginState(ctx, program, "home-1"); err == nil {
				t.Errorf("state accepted program %q", program)
			}
			if _, err := sm.ProviderLoginStart(ctx, program, "home-1"); err == nil {
				t.Errorf("start accepted program %q", program)
			}
			if _, err := sm.ProviderLoginPoll(ctx, program, "home-1"); err == nil {
				t.Errorf("poll accepted program %q", program)
			}
		}
		if started != 0 {
			t.Fatalf("refused calls looked up a program %d times", started)
		}
		entries, err := os.ReadDir(homesRoot)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("refused calls created %d entries in the homes folder", len(entries))
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(homesRoot), "x")); !os.IsNotExist(err) {
			t.Fatalf("../x created a folder outside the homes root: %v", err)
		}
	})

	t.Run("creates a missing home and program folder with mode 0700", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		script := providerScript(t, grokAddressLine+"\nsleep 1\n")
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-3")
		if got.State != "waiting" {
			t.Fatalf("start = %+v, want waiting", got)
		}
		for _, dir := range []string{
			filepath.Join(homesRoot, "home-3"),
			filepath.Join(homesRoot, "home-3", ".grok"),
		} {
			fi, err := os.Stat(dir)
			if err != nil {
				t.Fatalf("folder %s was not created: %v", dir, err)
			}
			if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
				t.Fatalf("folder %s mode = %v, want directory 0700", dir, fi.Mode())
			}
		}
	})

	t.Run("accepts the four homes and both programs", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		script := providerScript(t, grokAddressLine+"\nsleep 1\n")
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		ctx := context.Background()
		for _, program := range []string{"grok", "codex", "opencode"} {
			for _, home := range []string{"home-1", "home-2", "home-3", "home-4"} {
				if _, err := sm.ProviderLoginState(ctx, program, home); err != nil {
					t.Errorf("state %s %s: %v", program, home, err)
				}
			}
		}
	})

	t.Run("a missing program answers failed with program not found", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		sm.FindLoginProgram = func(program string) (string, error) { return "", errors.New("not installed") }
		got := startProviderLogin(t, sm, "codex", "home-1")
		if got.State != "failed" || got.Reason != "program not found" {
			t.Fatalf("start = %+v, want failed with program not found", got)
		}
	})
}

func TestProviderLoginRejectsForeignAddresses(t *testing.T) {
	cases := []struct {
		name    string
		program string
		address string
	}{
		{"grok http scheme", "grok", "http://accounts.x.ai/device?user_code=ABCD-1234"},
		{"grok wrong host", "grok", "https://evil.example/device?user_code=ABCD-1234"},
		{"codex http scheme", "codex", "http://auth.openai.com/codex/device"},
		{"codex wrong host", "codex", "https://evil.example/codex/device"},
		{"codex grok host", "codex", "https://accounts.x.ai/codex/device"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sm, _ := newProviderLoginManager(t)
			sm.LoginStartWait = 500 * time.Millisecond
			body := "printf '" + tc.address + "\\n'\n" + "sleep 1\n"
			script := providerScript(t, body)
			sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
			got := startProviderLogin(t, sm, tc.program, "home-1")
			if got.State != "failed" || got.Reason != "no address printed" {
				t.Fatalf("start = %+v, want failed with no address printed", got)
			}
			if got.URL != "" {
				t.Fatalf("the foreign address was returned: %q", got.URL)
			}
			raw, _ := json.Marshal(got)
			if strings.Contains(string(raw), "evil.example") || strings.Contains(string(raw), "http://") {
				t.Fatalf("the foreign address is in the answer: %s", raw)
			}
		})
	}
}

func TestProviderLoginGrokAndCodexWithStandInScripts(t *testing.T) {
	t.Run("grok state signed out and signed in", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		got, err := sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" {
			t.Fatalf("signed out state = %+v, want none", got)
		}
		writeProviderFile(t, filepath.Join(homesRoot, "home-1", ".grok", "auth.json"), `{"a":{"email":"grok@example.com"}}`)
		got, err = sm.ProviderLoginState(context.Background(), "grok", "home-1")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "signed_in" || got.Email != "grok@example.com" {
			t.Fatalf("signed in state = %+v, want signed_in as grok@example.com", got)
		}
	})

	t.Run("grok stand-in prints the address", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		script := providerScript(t, grokAddressLine+"\nsleep 1\n")
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State != "waiting" || got.URL != grokAddress || got.Code != "" {
			t.Fatalf("start = %+v, want waiting with %s and no code", got, grokAddress)
		}
	})

	t.Run("grok stand-in signs in", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats, grokAddressLine)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		if got := startProviderLogin(t, sm, "grok", "home-2"); got.State != "waiting" || got.URL != grokAddress {
			t.Fatalf("start = %+v, want waiting with %s", got, grokAddress)
		}
		writeProviderFile(t, filepath.Join(homesRoot, "home-2", ".grok", "auth.json"), `{"a":{"email":"grok@example.com"}}`)
		got := pollProviderLoginUntil(t, sm, "grok", "home-2", 5*time.Second, func(p ProviderLogin) bool {
			return p.State == "signed_in"
		})
		if got.Email != "grok@example.com" {
			t.Fatalf("poll = %+v, want signed_in as grok@example.com", got)
		}
		assertProviderProgramStopped(t, beats)
	})

	t.Run("grok stand-in fails", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		script := providerScript(t, grokAddressLine+"\nsleep 0.2\nexit 1\n")
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "grok", "home-1")
		if got.State == "waiting" {
			got = waitProviderLoginNotWaiting(t, sm, "grok", "home-1")
		}
		if got.State != "failed" || got.Reason != "program exited with an error" {
			t.Fatalf("answer = %+v, want failed with program exited with an error", got)
		}
	})

	t.Run("grok stand-in runs out after the time limit", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		sm.LoginLife = 800 * time.Millisecond
		sm.LoginTick = 15 * time.Millisecond
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats, grokAddressLine)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		if got := startProviderLogin(t, sm, "grok", "home-1"); got.State != "waiting" {
			t.Fatalf("start = %+v, want waiting", got)
		}
		got := waitProviderLoginNotWaiting(t, sm, "grok", "home-1")
		if got.State != "failed" || got.Reason != "ran out after 15 minutes" {
			t.Fatalf("poll = %+v, want failed with ran out after 15 minutes", got)
		}
	})

	t.Run("codex state signed out and signed in", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		got, err := sm.ProviderLoginState(context.Background(), "codex", "home-2")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "none" {
			t.Fatalf("signed out state = %+v, want none", got)
		}
		body := `{"tokens":{"id_token":"` + testProviderJWT("codex@example.com") + `","access_token":"TOK"}}`
		writeProviderFile(t, filepath.Join(homesRoot, "home-2", ".codex", "auth.json"), body)
		got, err = sm.ProviderLoginState(context.Background(), "codex", "home-2")
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "signed_in" || got.Email != "codex@example.com" {
			t.Fatalf("signed in state = %+v, want signed_in as codex@example.com", got)
		}
	})

	t.Run("codex stand-in with colour codes prints the address and the code", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		body := strings.Join(codexColourLines, "\n") + "\nsleep 1\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "codex", "home-1")
		if got.State != "waiting" || got.URL != codexAddress || got.Code != codexCode {
			t.Fatalf("start = %+v, want waiting with %s and code %s", got, codexAddress, codexCode)
		}
	})

	t.Run("codex stand-in signs in", func(t *testing.T) {
		sm, homesRoot := newProviderLoginManager(t)
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats, codexColourLines...)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		if got := startProviderLogin(t, sm, "codex", "home-3"); got.State != "waiting" || got.Code != codexCode {
			t.Fatalf("start = %+v, want waiting with code %s", got, codexCode)
		}
		body := `{"tokens":{"id_token":"` + testProviderJWT("codex@example.com") + `","access_token":"TOK"}}`
		writeProviderFile(t, filepath.Join(homesRoot, "home-3", ".codex", "auth.json"), body)
		got := pollProviderLoginUntil(t, sm, "codex", "home-3", 5*time.Second, func(p ProviderLogin) bool {
			return p.State == "signed_in"
		})
		if got.Email != "codex@example.com" {
			t.Fatalf("poll = %+v, want signed_in as codex@example.com", got)
		}
		assertProviderProgramStopped(t, beats)
	})

	t.Run("codex stand-in fails", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		body := strings.Join(codexColourLines, "\n") + "\nsleep 0.2\nexit 2\n"
		script := providerScript(t, body)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		got := startProviderLogin(t, sm, "codex", "home-1")
		if got.State == "waiting" {
			got = waitProviderLoginNotWaiting(t, sm, "codex", "home-1")
		}
		if got.State != "failed" || got.Reason != "program exited with an error" {
			t.Fatalf("answer = %+v, want failed with program exited with an error", got)
		}
	})

	t.Run("codex stand-in runs out after the time limit", func(t *testing.T) {
		sm, _ := newProviderLoginManager(t)
		sm.LoginLife = 800 * time.Millisecond
		sm.LoginTick = 15 * time.Millisecond
		beats := filepath.Join(t.TempDir(), "beats.txt")
		script := providerHeartbeatScript(t, beats, codexColourLines...)
		sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
		if got := startProviderLogin(t, sm, "codex", "home-1"); got.State != "waiting" || got.Code != codexCode {
			t.Fatalf("start = %+v, want waiting with code %s", got, codexCode)
		}
		got := waitProviderLoginNotWaiting(t, sm, "codex", "home-1")
		if got.State != "failed" || got.Reason != "ran out after 15 minutes" {
			t.Fatalf("poll = %+v, want failed with ran out after 15 minutes", got)
		}
	})
}

func TestProviderLoginAnswersContainNoToken(t *testing.T) {
	sm, homesRoot := newProviderLoginManager(t)
	ctx := context.Background()

	grokToken := "GROK-TOKEN-SECRET-7731"
	grokAccess := "GROK-ACCESS-SECRET-7731"
	codexAccess := "CODEX-ACCESS-SECRET-7731"
	codexRefresh := "CODEX-REFRESH-SECRET-7731"
	codexID := testProviderJWT("codex@example.com")
	signedOutToken := "GROK-TOKEN-SIGNED-OUT-9942"

	secrets := []string{grokToken, grokAccess, codexAccess, codexRefresh, codexID, signedOutToken}

	writeProviderFile(t, filepath.Join(homesRoot, "home-1", ".grok", "auth.json"),
		`{"acct":{"email":"grok@example.com","token":"`+grokToken+`","access_token":"`+grokAccess+`"}}`)
	writeProviderFile(t, filepath.Join(homesRoot, "home-2", ".codex", "auth.json"),
		`{"tokens":{"id_token":"`+codexID+`","access_token":"`+codexAccess+`","refresh_token":"`+codexRefresh+`"}}`)
	writeProviderFile(t, filepath.Join(homesRoot, "home-3", ".grok", "auth.json"),
		`{"acct":{"token":"`+signedOutToken+`"}}`)

	assertNoSecrets := func(label string, v ProviderLogin) {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range secrets {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("%s answer carries secret %q: %s", label, secret, raw)
			}
		}
	}

	state, err := sm.ProviderLoginState(ctx, "grok", "home-1")
	if err != nil {
		t.Fatal(err)
	}
	if state.State != "signed_in" || state.Email != "grok@example.com" {
		t.Fatalf("grok state = %+v, want signed_in as grok@example.com", state)
	}
	assertNoSecrets("grok state", state)

	state, err = sm.ProviderLoginState(ctx, "codex", "home-2")
	if err != nil {
		t.Fatal(err)
	}
	if state.State != "signed_in" || state.Email != "codex@example.com" {
		t.Fatalf("codex state = %+v, want signed_in as codex@example.com", state)
	}
	assertNoSecrets("codex state", state)

	state, err = sm.ProviderLoginState(ctx, "grok", "home-3")
	if err != nil {
		t.Fatal(err)
	}
	if state.State != "none" || state.Email != "" {
		t.Fatalf("signed-out state = %+v, want none", state)
	}
	assertNoSecrets("signed-out state", state)

	start, err := sm.ProviderLoginStart(ctx, "grok", "home-1")
	if err != nil {
		t.Fatal(err)
	}
	if start.State != "signed_in" || start.Email != "grok@example.com" {
		t.Fatalf("grok start = %+v, want signed_in as grok@example.com", start)
	}
	assertNoSecrets("grok start", start)

	poll, err := sm.ProviderLoginPoll(ctx, "grok", "home-1")
	if err != nil {
		t.Fatal(err)
	}
	if poll.State != "signed_in" || poll.Email != "grok@example.com" {
		t.Fatalf("grok poll = %+v, want signed_in as grok@example.com", poll)
	}
	assertNoSecrets("grok poll", poll)

	start, err = sm.ProviderLoginStart(ctx, "codex", "home-2")
	if err != nil {
		t.Fatal(err)
	}
	if start.State != "signed_in" || start.Email != "codex@example.com" {
		t.Fatalf("codex start = %+v, want signed_in as codex@example.com", start)
	}
	assertNoSecrets("codex start", start)

	body := strings.Join(codexColourLines, "\n") + "\nsleep 1\n"
	script := providerScript(t, body)
	sm.FindLoginProgram = func(program string) (string, error) { return script, nil }
	start, err = sm.ProviderLoginStart(ctx, "codex", "home-3")
	if err != nil {
		t.Fatal(err)
	}
	if start.State != "waiting" || start.URL != codexAddress || start.Code != codexCode {
		t.Fatalf("codex start = %+v, want waiting with %s and code %s", start, codexAddress, codexCode)
	}
	assertNoSecrets("waiting codex start", start)

	poll, err = sm.ProviderLoginPoll(ctx, "codex", "home-3")
	if err != nil {
		t.Fatal(err)
	}
	if poll.State != "waiting" || poll.URL != codexAddress || poll.Code != codexCode {
		t.Fatalf("codex poll = %+v, want waiting with %s and code %s", poll, codexAddress, codexCode)
	}
	assertNoSecrets("waiting codex poll", poll)
}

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
