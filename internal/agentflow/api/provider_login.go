package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// ProviderLogin is where a Grok or Codex sign-in of a home stands: "waiting" (the address to open is in URL),
// "signed_in" (Email says as whom), "failed" (Reason says why) or "none".
type ProviderLogin struct {
	State  string `json:"state"`
	URL    string `json:"url,omitempty"`
	Code   string `json:"code,omitempty"`
	Email  string `json:"email,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// providerSignIn is one sign-in program running for a program and a home.
type providerSignIn struct {
	program, home, state, url, code string // state is "starting", "waiting" or "failed"
	reason                          string // one of the four providerReason constants when state is "failed"
	startedAt                       time.Time
	cancel                          context.CancelFunc
	done                            chan struct{} // closed when the program has stopped
	exited                          bool
	exitErr                         error
}

// providerProgram says how a provider's sign-in program runs and what its auth file looks like.
type providerProgram struct {
	name, dir, env, host string
	argv                 []string
	showsCode            bool
}

const (
	providerLoginOutputCap  = 64 << 10
	providerLoginStartWait  = 15 * time.Second
	providerLoginLife       = 15 * time.Minute
	providerLoginTick       = 500 * time.Millisecond
	providerReasonNoProgram = "program not found"
	providerReasonNoAddress = "no address printed"
	providerReasonExited    = "program exited with an error"
	providerReasonRanOut    = "ran out after 15 minutes"

	providerLoginAuthTimeout = 5 * time.Second
)

var providerHomes = []string{"home-1", "home-2", "home-3", "home-4"}

// providerProgramTable says how a provider's sign-in runs. Only grok, codex and opencode have one.
func providerProgramTable(program string) (providerProgram, bool) {
	switch program {
	case "grok":
		return providerProgram{
			name: "grok",
			dir:  ".grok",
			env:  "GROK_HOME",
			host: "accounts.x.ai",
			argv: []string{"login", "--device-auth"},
		}, true
	case "codex":
		return providerProgram{
			name:      "codex",
			dir:       ".codex",
			env:       "CODEX_HOME",
			host:      "auth.openai.com",
			argv:      []string{"login", "--device-auth"},
			showsCode: true,
		}, true
	case "opencode":
		return providerProgram{
			name:      "opencode",
			dir:       ".local/share/opencode",
			host:      "opencode.ai",
			argv:      []string{"--standalone", "auth", "login", "opencode", "--method", "device"},
			showsCode: true,
		}, true
	}
	return providerProgram{}, false
}

// providerLoginValidate accepts only the grok, codex and opencode programs and the home-1 to home-4 homes.
func providerLoginValidate(program, home string) (providerProgram, error) {
	pp, ok := providerProgramTable(program)
	if !ok {
		return providerProgram{}, store.Invalid("program", fmt.Sprintf("unknown sign-in program %q", program))
	}
	for _, h := range providerHomes {
		if h == home {
			return pp, nil
		}
	}
	return providerProgram{}, store.Invalid("home", fmt.Sprintf("unknown home %q", home))
}

// ProviderLoginState reports whether the home is signed in for the program and as whom.
func (m *SeatManager) ProviderLoginState(ctx context.Context, program, home string) (ProviderLogin, error) {
	pp, err := providerLoginValidate(program, home)
	if err != nil {
		return ProviderLogin{}, err
	}
	root := m.seatHomesRoot(ctx)
	if email, ok := m.providerLoginEmail(pp, root, home); ok {
		m.providerLoginClear(providerLoginKey(program, home))
		return ProviderLogin{State: "signed_in", Email: email}, nil
	}
	return ProviderLogin{State: "none"}, nil
}

// ProviderLoginStart starts a sign-in for the program and home and returns the address it prints.
func (m *SeatManager) ProviderLoginStart(ctx context.Context, program, home string) (ProviderLogin, error) {
	pp, err := providerLoginValidate(program, home)
	if err != nil {
		return ProviderLogin{}, err
	}
	root := m.seatHomesRoot(ctx)
	if root == "" {
		return ProviderLogin{}, fmt.Errorf("provider login: no seat homes root")
	}
	key := providerLoginKey(program, home)
	if email, ok := m.providerLoginEmail(pp, root, home); ok {
		m.providerLoginClear(key)
		return ProviderLogin{State: "signed_in", Email: email}, nil
	}
	startWait, life, tick := m.loginTiming()
	entry, created := m.providerLoginReserve(key, program, home)
	if !created {
		return m.providerLoginWait(key, entry, pp, root, home, startWait, tick), nil
	}
	homeDir := filepath.Join(root, home)
	programDir := filepath.Join(homeDir, pp.dir)
	if err := os.MkdirAll(programDir, 0o700); err != nil {
		m.providerLoginDiscard(key, entry)
		return ProviderLogin{}, fmt.Errorf("provider login: create folders: %w", err)
	}
	programPath, err := m.findLoginProgram(program)
	if err != nil {
		m.providerLoginSetFailed(entry, providerReasonNoProgram)
		return ProviderLogin{State: "failed", Reason: providerReasonNoProgram}, nil
	}
	m.providerLoginLaunch(entry, pp, programPath, homeDir, programDir, startWait, life, tick)
	go m.providerLoginWatchFailure(entry)
	return m.providerLoginWait(key, entry, pp, root, home, startWait, tick), nil
}

// ProviderLoginPoll reports how the sign-in for the program and home stands.
func (m *SeatManager) ProviderLoginPoll(ctx context.Context, program, home string) (ProviderLogin, error) {
	pp, err := providerLoginValidate(program, home)
	if err != nil {
		return ProviderLogin{}, err
	}
	key := providerLoginKey(program, home)
	root := m.seatHomesRoot(ctx)
	if email, ok := m.providerLoginEmail(pp, root, home); ok {
		m.providerLoginClear(key)
		return ProviderLogin{State: "signed_in", Email: email}, nil
	}
	m.providerMu.Lock()
	entry := m.providerSignIns[key]
	var answer ProviderLogin
	if entry == nil {
		answer = ProviderLogin{State: "none"}
	} else {
		answer = providerLoginAnswer(entry)
	}
	m.providerMu.Unlock()
	return answer, nil
}

// providerLoginKey names one program and home pair in providerSignIns.
func providerLoginKey(program, home string) string { return program + "/" + home }

// providerLoginAnswer builds the answer of one entry. The caller holds providerMu.
func providerLoginAnswer(entry *providerSignIn) ProviderLogin {
	switch entry.state {
	case "starting":
		return ProviderLogin{State: "waiting"}
	case "waiting":
		return ProviderLogin{State: "waiting", URL: entry.url, Code: entry.code}
	case "failed":
		return ProviderLogin{State: "failed", Reason: entry.reason}
	}
	return ProviderLogin{State: entry.state}
}

// providerLoginReserve returns the running entry for key, or reserves a new "starting" entry.
// The lookup and the reservation are one lock hold, so parallel starts run one program.
func (m *SeatManager) providerLoginReserve(key, program, home string) (*providerSignIn, bool) {
	m.providerMu.Lock()
	defer m.providerMu.Unlock()
	if m.providerSignIns == nil {
		m.providerSignIns = make(map[string]*providerSignIn)
	}
	entry := m.providerSignIns[key]
	if entry != nil && (entry.state == "starting" || entry.state == "waiting") {
		return entry, false
	}
	entry = &providerSignIn{
		program:   program,
		home:      home,
		state:     "starting",
		startedAt: time.Now(),
		done:      make(chan struct{}),
	}
	m.providerSignIns[key] = entry
	return entry, true
}

// providerLoginDiscard drops a reserved entry when its folders could not be made.
func (m *SeatManager) providerLoginDiscard(key string, entry *providerSignIn) {
	m.providerMu.Lock()
	if m.providerSignIns[key] == entry {
		delete(m.providerSignIns, key)
	}
	m.providerMu.Unlock()
}

// providerLoginDelete drops the entry when it is still the one in the map.
func (m *SeatManager) providerLoginDelete(entry *providerSignIn) {
	key := providerLoginKey(entry.program, entry.home)
	m.providerMu.Lock()
	if m.providerSignIns[key] == entry {
		delete(m.providerSignIns, key)
	}
	m.providerMu.Unlock()
}

// providerLoginClear stops the running program for key, if any, and drops its entry.
// It is called when auth.json is signed in and must run without providerMu.
func (m *SeatManager) providerLoginClear(key string) {
	m.providerMu.Lock()
	entry := m.providerSignIns[key]
	var cancel context.CancelFunc
	var done chan struct{}
	if entry != nil {
		cancel = entry.cancel
		done = entry.done
		delete(m.providerSignIns, key)
	}
	m.providerMu.Unlock()
	if cancel != nil {
		providerLoginStop(cancel, done)
	}
}

// providerLoginSetFailed records one of the four exact failure reasons on an entry and stops
// the program that may still be running for it, so a failed entry never keeps a program alive.
func (m *SeatManager) providerLoginSetFailed(entry *providerSignIn, reason string) {
	m.providerMu.Lock()
	if entry.state == "failed" {
		m.providerMu.Unlock()
		return
	}
	entry.state = "failed"
	entry.reason = reason
	entry.url = ""
	entry.code = ""
	cancel := entry.cancel
	done := entry.done
	m.providerMu.Unlock()
	if cancel != nil {
		providerLoginStop(cancel, done)
	}
}

// providerLoginStop cancels the program's context and waits for the process to end.
func providerLoginStop(cancel context.CancelFunc, done chan struct{}) {
	cancel()
	<-done
	time.Sleep(200 * time.Millisecond)
}

// providerLoginWait waits for the entry to leave "starting" and returns its answer.
// An entry already waiting or failed answers straight away.
func (m *SeatManager) providerLoginWait(key string, entry *providerSignIn, pp providerProgram, root, home string, startWait, tick time.Duration) ProviderLogin {
	deadline := time.Now().Add(startWait + 2*tick + 50*time.Millisecond)
	for {
		m.providerMu.Lock()
		state := entry.state
		answer := providerLoginAnswer(entry)
		reason := entry.reason
		current := m.providerSignIns[key] == entry
		m.providerMu.Unlock()
		if state == "waiting" {
			return answer
		}
		if state == "failed" {
			if entry.done != nil {
				select {
				case <-entry.done:
				case <-time.After(startWait + 2*tick + 50*time.Millisecond):
				}
			}
			time.Sleep(200 * time.Millisecond)
			m.providerMu.Lock()
			answer = providerLoginAnswer(entry)
			m.providerMu.Unlock()
			return answer
		}
		if !current {
			if email, ok := m.providerLoginEmail(pp, root, home); ok {
				return ProviderLogin{State: "signed_in", Email: email}
			}
			if reason != "" {
				return ProviderLogin{State: "failed", Reason: reason}
			}
			return ProviderLogin{State: "failed", Reason: providerReasonNoAddress}
		}
		if time.Now().After(deadline) {
			m.providerLoginSetFailed(entry, providerReasonNoAddress)
			continue
		}
		time.Sleep(tick)
	}
}

// providerLoginLaunch starts the program and its monitor goroutine under its own context.
func (m *SeatManager) providerLoginLaunch(entry *providerSignIn, pp providerProgram, programPath, homeDir, programDir string, startWait, life, tick time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, programPath, pp.argv...)
	cmd.Stdin = nil
	cmd.Env = providerLoginEnv(pp, homeDir, programDir)
	buf := &providerLoginBuffer{}
	cmd.Stdout = buf
	cmd.Stderr = buf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	done := entry.done
	startedAt := entry.startedAt
	m.providerMu.Lock()
	entry.cancel = cancel
	m.providerMu.Unlock()
	go m.providerLoginRun(entry, cmd, cancel, done)
	watch := &providerLoginWatch{
		entry:     entry,
		program:   pp,
		root:      filepath.Dir(homeDir),
		home:      entry.home,
		cancel:    cancel,
		done:      done,
		startedAt: startedAt,
		startWait: startWait,
		life:      life,
		tick:      tick,
	}
	go m.providerLoginMonitor(watch, buf)
}

// providerLoginWatchFailure watches one entry and stops its program once it has failed or exited.
func (m *SeatManager) providerLoginWatchFailure(entry *providerSignIn) {
	for {
		m.providerMu.Lock()
		state := entry.state
		exitErr := entry.exitErr
		cancel := entry.cancel
		done := entry.done
		key := providerLoginKey(entry.program, entry.home)
		tracked := m.providerSignIns[key] == entry
		m.providerMu.Unlock()
		if !tracked {
			return
		}
		if state == "failed" || exitErr != nil {
			if cancel != nil {
				providerLoginStop(cancel, done)
			}
			return
		}
		select {
		case <-done:
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// providerLoginRun runs the sign-in program to its end and records the exit.
func (m *SeatManager) providerLoginRun(entry *providerSignIn, cmd *exec.Cmd, cancel context.CancelFunc, done chan struct{}) {
	err := cmd.Start()
	if err == nil {
		err = cmd.Wait()
	}
	m.providerMu.Lock()
	entry.exited = true
	entry.exitErr = err
	m.providerMu.Unlock()
	cancel()
	close(done)
}

// providerLoginWatch holds what the monitor goroutine needs for one sign-in run.
type providerLoginWatch struct {
	entry      *providerSignIn
	program    providerProgram
	root, home string
	cancel     context.CancelFunc
	done       chan struct{}
	startedAt  time.Time
	startWait  time.Duration
	life       time.Duration
	tick       time.Duration
}

// providerLoginMonitor is the only writer of the entry state while the program runs.
func (m *SeatManager) providerLoginMonitor(w *providerLoginWatch, buf *providerLoginBuffer) {
	ticker := time.NewTicker(w.tick)
	defer ticker.Stop()
	for range ticker.C {
		text := providerLoginStripANSI(buf.String())
		if m.providerLoginStep(w, text) {
			return
		}
	}
}

// providerLoginStep checks the entry once and says whether the monitor must stop.
func (m *SeatManager) providerLoginStep(w *providerLoginWatch, text string) bool {
	m.providerMu.Lock()
	state := w.entry.state
	exited := w.entry.exited
	m.providerMu.Unlock()
	switch state {
	case "starting":
		return m.providerLoginStepStarting(w, text, exited)
	case "waiting":
		return m.providerLoginStepWaiting(w, exited)
	}
	return true
}

// providerLoginStepStarting looks for the address and code while the entry is starting.
func (m *SeatManager) providerLoginStepStarting(w *providerLoginWatch, text string, exited bool) bool {
	addr, invalid := providerLoginFindAddress(text, w.program.host)
	if invalid {
		m.providerLoginSetFailed(w.entry, providerReasonNoAddress)
		return true
	}
	if addr != "" {
		code := ""
		if w.program.showsCode {
			code = providerLoginCodeFromText(text)
		}
		if !w.program.showsCode || code != "" {
			m.providerMu.Lock()
			w.entry.state = "waiting"
			w.entry.url = addr
			w.entry.code = code
			m.providerMu.Unlock()
			return false
		}
	}
	if exited {
		return m.providerLoginFinishExit(w)
	}
	if !time.Now().Before(w.startedAt.Add(w.startWait)) {
		m.providerLoginSetFailed(w.entry, providerReasonNoAddress)
		return true
	}
	return false
}

// providerLoginStepWaiting watches a waiting entry for sign-in, exit and the time limit.
func (m *SeatManager) providerLoginStepWaiting(w *providerLoginWatch, exited bool) bool {
	if exited {
		return m.providerLoginFinishExit(w)
	}
	if _, ok := m.providerLoginEmail(w.program, w.root, w.home); ok {
		providerLoginStop(w.cancel, w.done)
		m.providerLoginDelete(w.entry)
		return true
	}
	if !time.Now().Before(w.startedAt.Add(w.life)) {
		m.providerLoginSetFailed(w.entry, providerReasonRanOut)
		return true
	}
	return false
}

// providerLoginFinishExit handles a program that ended: signed in clears the entry, else failed.
func (m *SeatManager) providerLoginFinishExit(w *providerLoginWatch) bool {
	if _, ok := m.providerLoginEmail(w.program, w.root, w.home); ok {
		m.providerLoginDelete(w.entry)
		return true
	}
	m.providerLoginSetFailed(w.entry, providerReasonExited)
	return true
}

// providerLoginEnv builds the program environment: the caller's environment without any HOME
// or provider home variable, plus this home's HOME and provider home. The opencode program has
// no provider home: it finds its folders through the XDG variables under this home instead.
func providerLoginEnv(pp providerProgram, homeDir, programDir string) []string {
	keep := []string{"HOME=" + homeDir}
	if pp.name == "opencode" {
		keep = append(keep,
			"XDG_DATA_HOME="+filepath.Join(homeDir, ".local", "share"),
			"XDG_CONFIG_HOME="+filepath.Join(homeDir, ".config"),
			"XDG_STATE_HOME="+filepath.Join(homeDir, ".local", "state"),
			"XDG_CACHE_HOME="+filepath.Join(homeDir, ".cache"),
		)
	} else {
		keep = append(keep, pp.env+"="+programDir)
	}
	base := os.Environ()
	env := make([]string, 0, len(base)+len(keep))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if providerLoginEnvDropped(pp, name) {
			continue
		}
		env = append(env, kv)
	}
	return append(env, keep...)
}

// providerLoginEnvDropped reports whether an inherited variable is left out of the program environment.
func providerLoginEnvDropped(pp providerProgram, name string) bool {
	if name == "HOME" || name == "GROK_HOME" || name == "CODEX_HOME" {
		return true
	}
	return pp.name == "opencode" && strings.HasPrefix(name, "XDG_")
}

// providerLoginEmail reads the signed-in email for the program from its auth.json.
func (m *SeatManager) providerLoginEmail(pp providerProgram, root, home string) (string, bool) {
	if root == "" || home == "" {
		return "", false
	}
	if pp.name == "opencode" {
		return m.providerLoginOpenCodeEmail(root, home)
	}
	path := filepath.Join(root, home, pp.dir, "auth.json")
	if pp.name == "codex" {
		return providerLoginCodexEmail(path)
	}
	return providerLoginGrokEmail(path)
}

// providerLoginOpenCodeEmail asks `opencode auth list` as whom the home is signed in.
// Any error, non-zero exit or timeout means not signed in, and the output never leaves this function.
func (m *SeatManager) providerLoginOpenCodeEmail(root, home string) (string, bool) {
	pp, ok := providerProgramTable("opencode")
	if !ok || root == "" || home == "" {
		return "", false
	}
	programPath, err := m.findLoginProgram("opencode")
	if err != nil {
		return "", false
	}
	homeDir := filepath.Join(root, home)
	ctx, cancel := context.WithTimeout(context.Background(), providerLoginAuthTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, programPath, "auth", "list")
	cmd.Stdin = nil
	cmd.Env = providerLoginEnv(pp, homeDir, filepath.Join(homeDir, pp.dir))
	out := &providerLoginBuffer{}
	cmd.Stdout = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return providerLoginOpenCodeName(out.String())
}

// providerLoginOpenCodeName returns the opencode integration name from `opencode auth list`:
// the connection label or the name of the matching JSON entry, else the first token of the
// first text line that names opencode.
func providerLoginOpenCodeName(output string) (string, bool) {
	var list []providerLoginOpenCodeEntry
	if json.Unmarshal([]byte(output), &list) == nil {
		return providerLoginOpenCodeEntryName(list)
	}
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(strings.ToLower(line), "opencode") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.Contains(fields[0], "://") {
			continue // an address is never an account name
		}
		return fields[0], true
	}
	return "", false
}

// providerLoginOpenCodeEntry is one integration of the `opencode auth list` JSON.
type providerLoginOpenCodeEntry struct {
	ID          string                            `json:"id"`
	Name        string                            `json:"name"`
	Connections []providerLoginOpenCodeConnection `json:"connections"`
}

// providerLoginOpenCodeConnection is one account of an integration.
type providerLoginOpenCodeConnection struct {
	Label string `json:"label"`
}

// providerLoginOpenCodeEntryName returns the label of the opencode entry's first connection
// that has one, else its name.
func providerLoginOpenCodeEntryName(list []providerLoginOpenCodeEntry) (string, bool) {
	for _, entry := range list {
		id := strings.ToLower(entry.ID)
		name := strings.ToLower(entry.Name)
		if id != "opencode" && name != "opencode" {
			continue
		}
		for _, conn := range entry.Connections {
			if conn.Label != "" {
				return conn.Label, true
			}
		}
		if entry.Name != "" {
			return entry.Name, true
		}
		return "", false
	}
	return "", false
}

// providerLoginGrokEmail uses the first non-empty email of an object value in sorted key order.
func providerLoginGrokEmail(path string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var accounts map[string]json.RawMessage
	if json.Unmarshal(raw, &accounts) != nil {
		return "", false
	}
	keys := make([]string, 0, len(accounts))
	for k := range accounts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		var acct struct {
			Email string `json:"email"`
		}
		if json.Unmarshal(accounts[k], &acct) != nil {
			continue
		}
		if acct.Email != "" {
			return acct.Email, true
		}
	}
	return "", false
}

// providerLoginCodexEmail reads the email claim from the middle part of tokens.id_token.
func providerLoginCodexEmail(path string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var f struct {
		Tokens struct {
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return "", false
	}
	parts := strings.Split(f.Tokens.IDToken, ".")
	if len(parts) != 3 || parts[1] == "" {
		return "", false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	var claims struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return "", false
	}
	if claims.Email == "" {
		return "", false
	}
	return claims.Email, true
}

// providerLoginFindAddress finds the first http(s) token. A token that is not https on host
// is reported as invalid, and the token is never returned in that case.
func providerLoginFindAddress(text, host string) (addr string, invalid bool) {
	for _, tok := range strings.Fields(text) {
		if !strings.HasPrefix(tok, "http://") && !strings.HasPrefix(tok, "https://") {
			continue
		}
		u, err := url.Parse(tok)
		if err != nil || u.Scheme != "https" || u.Host != host {
			return "", true
		}
		return tok, false
	}
	return "", false
}

// providerLoginCodeFromText returns the first one-time code token after ANSI removal.
func providerLoginCodeFromText(text string) string {
	for _, tok := range strings.Fields(text) {
		if providerLoginIsCode(tok) {
			return tok
		}
	}
	return ""
}

// providerLoginIsCode reports whether tok is four to five capital letters or digits on each
// side of a dash, as the Codex device code is printed.
func providerLoginIsCode(tok string) bool {
	if len(tok) < 9 || len(tok) > 10 || tok[4] != '-' {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if i == 4 {
			continue
		}
		c := tok[i]
		if !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// providerLoginStripANSI removes ANSI CSI sequences, such as colour codes, from program output.
func providerLoginStripANSI(s string) string {
	if !strings.Contains(s, "\x1b[") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j >= len(s) {
				break
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// providerLoginBuffer keeps at most providerLoginOutputCap bytes of program output.
// It is safe for the concurrent stdout and stderr writers.
type providerLoginBuffer struct {
	mu  sync.Mutex
	buf []byte
}

// Write keeps the first providerLoginOutputCap bytes and accepts the rest without storing it.
func (b *providerLoginBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	if room := providerLoginOutputCap - len(b.buf); room > 0 {
		if len(p) > room {
			b.buf = append(b.buf, p[:room]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	b.mu.Unlock()
	return len(p), nil
}

// String returns the stored output so far.
func (b *providerLoginBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
