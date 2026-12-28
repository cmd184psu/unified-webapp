// Package seat is the runner.Runner for interactive seats: a terminal coding assistant with
// no headless mode (freebuff first) that agentflow starts itself, in a multiplexer session per
// stage, inside the stage's sandbox. The whole stage prompt goes to a file in the stage home
// and one short line typed into the session tells the seat to read it; the seat ends the
// stage by writing RESULT.json next to it (see seatkit). The session is not a child of
// agentflow: a restart leaves it running and the next process adopts it by name.
//
// A seat is never retried for being slow. Past the role's budget with nothing changing on
// its screen it is reported as needing attention and keeps its session, so the owner can
// attach to it, nudge it, or cancel the stage.
package seat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seatkit"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// APIType is the backend api type this adapter serves. The backend's model names the profile.
const APIType = "freebuff_seat"

// SessionPrefix starts every seat session name.
const SessionPrefix = "af-"

// Session tags.
const (
	tagInstance = "agentflow_instance"
	tagStage    = "agentflow_stage"
	tagStageDir = "agentflow_stage_dir"
)

// Files in the stage home.
const (
	TaskFile   = "TASK.md"
	ResultFile = "RESULT.json"
	stateFile  = "seat.json"
)

// The seat shell wrapper and the folder where it records the commands it runs, in the stage home.
const (
	seatShellFile   = "seat-shell.sh"
	seatCommandsDir = "seat-cmds"
	seatCommandsEnv = "AGENTFLOW_SEAT_COMMANDS"
)

// seatCommandPoll is how often the engine is told about the commands a seat terminal runs.
// The engine watches tracked commands every 2 seconds, so this must stay at or below 2s.
const seatCommandPoll = time.Second

// Duration is a time.Duration that reads "8s" style text from JSON.
type Duration time.Duration

// UnmarshalJSON reads a Go duration string or a number of seconds.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		v, err := time.ParseDuration(s)
		*d = Duration(v)
		return err
	}
	var n float64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*d = Duration(time.Duration(n * float64(time.Second)))
	return nil
}

// MarshalJSON writes the Go duration string.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

// ScreenState is a classification of what a seat's screen is currently showing.
type ScreenState string

// Screen states a seat's screen can be in.
const (
	ScreenStateIdle       ScreenState = "idle"
	ScreenStateWorking    ScreenState = "working"
	ScreenStateRefused    ScreenState = "refused"
	ScreenStateNeedsLogin ScreenState = "needs_login"
	ScreenStateAdOrBanner ScreenState = "ad_or_banner"
	ScreenStateError      ScreenState = "error"
	ScreenStateUnknown    ScreenState = "unknown"
)

// Aliases for the screen states, so callers can use either naming.
const (
	ScreenIdle       = ScreenStateIdle
	ScreenWorking    = ScreenStateWorking
	ScreenRefused    = ScreenStateRefused
	ScreenNeedsLogin = ScreenStateNeedsLogin
	ScreenAdOrBanner = ScreenStateAdOrBanner
	ScreenAdBanner   = ScreenStateAdOrBanner
	ScreenBanner     = ScreenStateAdOrBanner
	ScreenError      = ScreenStateError
	ScreenUnknown    = ScreenStateUnknown

	WorkingState    = ScreenStateWorking
	RefusedState    = ScreenStateRefused
	NeedsLoginState = ScreenStateNeedsLogin
	AdOrBannerState = ScreenStateAdOrBanner
	ErrorState      = ScreenStateError
	UnknownState    = ScreenStateUnknown

	StateIdle       = ScreenStateIdle
	StateWorking    = ScreenStateWorking
	StateRefused    = ScreenStateRefused
	StateNeedsLogin = ScreenStateNeedsLogin
	StateAdOrBanner = ScreenStateAdOrBanner
	StateError      = ScreenStateError
	StateUnknown    = ScreenStateUnknown

	Idle       = ScreenStateIdle
	Working    = ScreenStateWorking
	Refused    = ScreenStateRefused
	NeedsLogin = ScreenStateNeedsLogin
	AdOrBanner = ScreenStateAdOrBanner
	AdBanner   = ScreenStateAdOrBanner
	Banner     = ScreenStateAdOrBanner
	Error      = ScreenStateError
	Unknown    = ScreenStateUnknown
)

// Profile is how to run one interactive program as a seat.
type Profile struct {
	// Command is the program and arguments; "{workdir}" becomes the stage's worktree.
	Command []string `json:"command"`
	// StartupWait is how long to wait after start before typing; with ReadyText set it is
	// the most to wait for that text to show on the screen.
	StartupWait Duration `json:"startup_wait"`
	// ReadyText, when set, is text on the screen that says the program takes input.
	ReadyText string `json:"ready_text,omitempty"`
	// SubmitKeys are pressed after the line is typed (default Enter).
	SubmitKeys []string `json:"submit_keys,omitempty"`
	// Net gives the program the network; a hosted assistant needs it.
	Net bool `json:"net"`
	// ConfigDir is the program's own config directory under the server user's home
	// ("~/.config/manicode" for freebuff). The stage home gets the same directory, holding:
	ConfigDir string `json:"config_dir,omitempty"`
	// CopyFiles: files of ConfigDir copied in (mode 0600): the login. They are removed when
	// the stage ends and never logged.
	CopyFiles []string `json:"copy_files,omitempty"`
	// LinkFiles: large read-only files of ConfigDir linked in (the program's real binary, its
	// tools). The sandbox may read exactly these from the user's config.
	LinkFiles []string `json:"link_files,omitempty"`
	// HideDirs are directories under the server user's home the program may not read
	// ("~/.config"); LinkFiles stay readable inside them.
	HideDirs []string `json:"hide_dirs,omitempty"`
	// HaltTexts are screen texts that mean the program wants a decision only the owner may
	// make (log in; take over a session that is in use elsewhere, which would stop the
	// owner's other instance). While one shows, agentflow types nothing and presses no key,
	// not even an answer, and the stage waits as needing attention.
	HaltTexts []string `json:"halt_texts,omitempty"`
	// Env is extra environment for the program.
	Env map[string]string `json:"env,omitempty"`
	// QuietLines are regular expressions for screen lines that change on their own (a
	// spinner, a clock, an elapsed timer). A line matching one is left out when the screen is
	// compared to judge whether the seat has gone silent (or reacted to a nudge).
	QuietLines []string `json:"quiet_lines,omitempty"`

	// TmuxSession makes the profile a queue seat (AF-11b): the owner's own, already running
	// session. agentflow never starts, kills or sandboxes it; Command is not used.
	TmuxSession string `json:"tmux_session,omitempty"`
	// QueueFile is the queue seat's queue file (absolute or "~/..."): the stage's task is
	// written into it as a marked block, removed when the stage ends or is cancelled.
	QueueFile string `json:"queue_file,omitempty"`
	// NudgeText is typed to wake a queue seat (default "do this task: {queue}"), then Enter, a
	// pause and Enter again.
	NudgeText string `json:"nudge_text,omitempty"`
	// NudgeWait is how long a nudged screen may stand still before the next nudge (60s);
	// after three nudges the stage needs attention.
	NudgeWait Duration `json:"nudge_wait,omitempty"`
	// NudgeTexts are alternative wordings for a queue seat's nudge. One is chosen by stage and
	// attempt so no two nudges read alike; "{queue}" becomes the queue file and "{stage}" the stage id.
	// Without them NudgeText (or the built-in reminder) is used.
	NudgeTexts []string `json:"nudge_texts,omitempty"`
	// BusyTexts are texts that, near the bottom of a queue seat's screen, mean it is working on something (freebuff
	// shows "working..."). A seat that looks busy is not nudged: agentflow waits until it is idle, whoever it is busy for.
	BusyTexts []string `json:"busy_texts,omitempty"`
	// BlockedTexts are screen texts that mean the seat is stuck and needs the owner; a compacted screen containing one
	// raises a SeatBlocked notice at once.
	BlockedTexts []string `json:"blocked_texts,omitempty"`
	// ScreenTexts map each screen state to the screen texts that indicate it.
	ScreenTexts map[ScreenState][]string `json:"screen_texts,omitempty"`
	// Idle is how long an interactive seat may show no screen or report change before it is reported blocked.
	Idle Duration `json:"idle,omitempty"`
	// IdleMinutes is the same threshold in minutes.
	IdleMinutes int `json:"idle_minutes,omitempty"`

	// SessionEndedTexts are screen texts that mean the seat's session ended under a running stage (for
	// freebuff, "free session ended"). The seat then waits for a message that starts a new session in the same chat.
	SessionEndedTexts []string `json:"session_ended_texts,omitempty"`
	// UsedUpTexts are screen texts that mean the account has too little left for the seat's model: the seat rests
	// and the stage goes to another one. Empty uses defaultUsedUpTexts.
	UsedUpTexts []string `json:"used_up_texts,omitempty"`
	// OutOfUsageText, when set, is screen text that means the account is out of usage: the whole home rests
	// (see Adapter.RestHome) until a seat shows BackAgainText. Empty means a seat does not rest the home.
	OutOfUsageText string `json:"out_of_usage_text,omitempty"`
	// BackAgainText, when set, is screen text that means the account has usage again: the whole home rest is
	// cleared (see Adapter.ClearHomeRest). Empty means a seat does not clear the home rest.
	BackAgainText string `json:"back_again_text,omitempty"`
	// RetryTexts are screen texts that mean the program stopped and waits for one Enter to start
	// again (freebuff: "This session was released ... Enter: retry"). Agentflow presses Enter once
	// and submits the stage again, but never while a halt text shows. Empty uses defaultRetryTexts.
	RetryTexts []string `json:"retry_texts,omitempty"`
	// RecoverTexts are screen texts that mean the program refused the last message but the session
	// goes on ("Your session ended before this request started"). The seat is sent RecoverMessage and
	// carries on with the job it has: nothing is restarted or resubmitted. Empty uses defaultRecoverTexts.
	RecoverTexts []string `json:"recover_texts,omitempty"`
	// RecoverMessage is typed to recover. Empty uses defaultRecoverMessage.
	RecoverMessage string `json:"recover_message,omitempty"`
	// ResetCommand is typed to reset an idle seat to idle before its task (for freebuff, "/new").
	ResetCommand string `json:"reset_command,omitempty"`
	// ContextUseLimit is the context-use threshold above which a seat is reset to idle before its task.
	ContextUseLimit int `json:"context_use_limit,omitempty"`
	// ContextUsePattern is a regular expression that extracts the seat's current context use from its screen.
	ContextUsePattern string `json:"context_use_pattern,omitempty"`
	// Home is the private home directory of the seat, as one safe name under the terminal
	// service's homes root. Several seats may share one home (one login). Empty means the
	// seat's callsign.
	Home string `json:"home,omitempty"`

	// ModelCommand is typed to open the model menu (default "/model").
	ModelCommand string `json:"model_command,omitempty"`
	// ModelMenuTexts are screen texts that mean the model menu is open (default "choose model").
	ModelMenuTexts []string `json:"model_menu_texts,omitempty"`
	// ModelCursor is the marker of the highlighted menu entry (default "›").
	ModelCursor string `json:"model_cursor,omitempty"`
	// ModelWait is how long to wait for the seat's screen to change (default 15s).
	ModelWait Duration `json:"model_wait,omitempty"`
	// Models is the list of approved models this profile may select.
	Models []ApprovedModel `json:"models,omitempty"`
	// Fast says that the seat works on the fast form of its model where there is one. The owner sets it for
	// a whole home.
	Fast bool `json:"-"`
}

// ApprovedModel is one model a profile allows: the family it belongs to and the
// menu entry text that selects it. FastEntry selects its fast form, which uses up more of the account's hours;
// a model without one leaves it empty.
type ApprovedModel struct {
	Family    string `json:"family"`
	Entry     string `json:"entry"`
	FastEntry string `json:"fast_entry,omitempty"`
}

// Defaults for the model menu fields of a profile.
const (
	defaultModelCommand  = "/model"
	defaultModelMenuText = "choose model"
	defaultModelCursor   = "›"
	defaultModelWait     = 15 * time.Second
)

func modelCommand(prof Profile) string {
	if strings.TrimSpace(prof.ModelCommand) != "" {
		return prof.ModelCommand
	}
	return defaultModelCommand
}

func modelMenuTexts(prof Profile) []string {
	if len(prof.ModelMenuTexts) > 0 {
		return prof.ModelMenuTexts
	}
	return []string{defaultModelMenuText}
}

func modelCursor(prof Profile) string {
	if prof.ModelCursor != "" {
		return prof.ModelCursor
	}
	return defaultModelCursor
}

func modelWait(prof Profile) time.Duration {
	if prof.ModelWait > 0 {
		return time.Duration(prof.ModelWait)
	}
	return defaultModelWait
}

// Freebuff is the built-in profile: freebuff in the worktree, given the network.
// freebuff 0.2.x keeps its login and its real CLI in ~/.config/manicode, found through $HOME.
func Freebuff() Profile {
	return Profile{
		Command:     []string{"/opt/homebrew/bin/freebuff", "--cwd", "{workdir}"},
		StartupWait: Duration(60 * time.Second),
		ReadyText:   "Enter a coding task",
		SubmitKeys:  []string{"Enter"},
		Net:         true,
		Env:         map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"},
		ConfigDir:   "~/.config/manicode",
		CopyFiles:   []string{"credentials.json", "device-key.json", "settings.json"},
		LinkFiles:   []string{"freebuff", "rg", "tree-sitter.wasm", "freebuff-metadata.json"},
		HideDirs:    []string{"~/.config"},
		// One freebuff login has one live session: Enter on this prompt would stop the owner's
		// own freebuff elsewhere.
		HaltTexts:      []string{"in use elsewhere", "Take over to move it here", "Press ENTER to login"},
		ResetCommand:   "/new",
		ModelCommand:   "/model",
		ModelMenuTexts: []string{"choose model"},
		ModelCursor:    "›",
		ModelWait:      Duration(15 * time.Second),
		Models: []ApprovedModel{
			{Family: "deepseek", Entry: "DeepSeek V4.1 Flash Efficient", FastEntry: "DeepSeek V4.1 Flash Fast"},
			{Family: "beam", Entry: "Beam 1.0"},
			{Family: "solar", Entry: "Solar Pro 4"},
		},
		// "Your free session ended, so the agent stopped here. Send a message to start a new session and continue."
		SessionEndedTexts: []string{"free session ended"},
		Idle:              Duration(5 * time.Minute),
		ScreenTexts: map[ScreenState][]string{
			ScreenStateIdle: {"Enter a coding task", "Type a message"},
			// The live signs only: the status line above the input box ("working...", "thinking...") and
			// the input prompt while a task runs. The bare words also appear in the chat history that stays
			// on screen after a task ("• Thinking", "the working tree").
			ScreenStateWorking:    {"working...", "thinking...", "generating...", "Add to the current task"},
			ScreenStateRefused:    {"refused", "I can't", "cannot", "did not send this message"},
			ScreenStateNeedsLogin: {"Press ENTER to login", "login"},
			ScreenStateAdOrBanner: {"ad", "banner", "sponsor"},
			ScreenStateError:      {"error", "Error"},
			ScreenStateUnknown:    {"unknown"},
		},
	}
}

// Grok is the built-in profile: the Grok CLI in the worktree, given the network.
// Assume one sign-in runs two sessions at once (proof 4.1), so it has no in-use halt texts.
// Grok Build 2.0.25 draws "You've hit your usage limit" in place of its prompt when the
// account is out of usage; the prompt ("Type a message") returns when usage is back.
func Grok() Profile {
	return Profile{
		Command:        []string{"grok"},
		StartupWait:    Duration(60 * time.Second),
		ReadyText:      "Type a message",
		SubmitKeys:     []string{"Enter"},
		Net:            true,
		Env:            map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"},
		ConfigDir:      "~/.grok",
		CopyFiles:      []string{"auth.json"},
		LinkFiles:      []string{"bin/grok"},
		HideDirs:       []string{"~/.grok"},
		ResetCommand:   "/new",
		ModelCommand:   "/model",
		ModelMenuTexts: []string{"choose model"},
		ModelCursor:    "›",
		ModelWait:      Duration(15 * time.Second),
		Idle:           Duration(5 * time.Minute),
		OutOfUsageText: "You've hit your usage limit",
		BackAgainText:  "Type a message",
		ScreenTexts: map[ScreenState][]string{
			ScreenStateIdle:       {"Type a message", "Ask Grok"},
			ScreenStateWorking:    {"working...", "thinking...", "generating..."},
			ScreenStateRefused:    {"refused", "I can't", "cannot"},
			ScreenStateNeedsLogin: {"login", "Sign in"},
			ScreenStateAdOrBanner: {"ad", "banner", "sponsor"},
			ScreenStateError:      {"error", "Error"},
			ScreenStateUnknown:    {"unknown"},
		},
	}
}

// halted returns the halt text on the screen, or "".
// stillView is the screen as silence detection compares it: without the profile's quiet
// lines. A pattern that does not compile is skipped (the setting refuses one on save).
func stillView(prof Profile, screen string) string {
	if len(prof.QuietLines) == 0 {
		return screen
	}
	var res []*regexp.Regexp
	for _, p := range prof.QuietLines {
		if re := quietRegexp(p); re != nil {
			res = append(res, re)
		}
	}
	lines := strings.Split(screen, "\n")
	kept := lines[:0]
	for _, l := range lines {
		quiet := false
		for _, re := range res {
			if re.MatchString(l) {
				quiet = true
				break
			}
		}
		if !quiet {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "\n")
}

var quietCache sync.Map // pattern -> *regexp.Regexp (nil when it does not compile)

func quietRegexp(p string) *regexp.Regexp {
	if v, ok := quietCache.Load(p); ok {
		re, _ := v.(*regexp.Regexp)
		return re
	}
	re, err := regexp.Compile(p)
	if err != nil {
		re = nil
	}
	quietCache.Store(p, re)
	return re
}

func halted(prof Profile, screen string) string {
	for _, t := range prof.HaltTexts {
		if t != "" && freebuffBox(prof, screen, t) {
			return t
		}
	}
	return ""
}

// inUseHalt reports whether the screen shows the in-use-elsewhere prompt.
// A login prompt is not an in-use halt.
func inUseHalt(prof Profile, screen string) bool {
	lower := strings.ToLower(screen)
	if freebuffBox(prof, lower, "press enter to login") {
		return false
	}
	return freebuffBox(prof, lower, "in use elsewhere") || freebuffBox(prof, lower, "take over to move it here")
}

var (
	freebuffNumberedRE   = regexp.MustCompile(`^\s*\d+\s*[:|│]`)
	freebuffDiffRE       = regexp.MustCompile(`^\s*[+-]{1,3}\s+\S`)
	freebuffTranscriptRE = regexp.MustCompile(`^\[\d{1,2}:\d{2}`)
)

var freebuffCodeMarkers = []string{"//", ":=", "[]string{", "func ", "const ", "var "}

// freebuffMatchLine returns the line on which Freebuff itself shows text in its own box or input area, or ""
// when the text is only part of what the agent reads, prints or writes.
func freebuffMatchLine(prof Profile, screen, text string) string {
	if text == "" {
		return ""
	}
	for _, line := range freebuffOwnLines(prof, screen) {
		if freebuffExcludedLine(line) {
			continue
		}
		if !freebuffHasUnquotedText(line, text) {
			continue
		}
		return line
	}
	return ""
}

// freebuffBox reports whether Freebuff itself shows text in its own box or input area.
func freebuffBox(prof Profile, screen, text string) bool {
	return freebuffMatchLine(prof, screen, text) != ""
}

// refusedScreen reports whether Freebuff itself shows its refusal box ("did not send this message").
func refusedScreen(prof Profile, screen string) bool {
	if freebuffBox(prof, screen, "Freebuff refused to send") || freebuffBox(prof, screen, "did not send this message") {
		return true
	}
	for _, t := range prof.ScreenTexts[ScreenStateRefused] {
		word := strings.TrimSpace(t)
		if word == "" || strings.EqualFold(word, "cannot") || strings.EqualFold(word, "I can't") {
			continue
		}
		if freebuffBox(prof, screen, word) {
			return true
		}
	}
	return false
}

// freebuffOwnLines returns the lines of the program region (see ProgramRegion) that are Freebuff's own. It is
// the one rule for every message check: none while the seat is working, only the bottom of the screen, and not
// inside an agent, tool or command block, and not a chat viewport scrollbar.
func freebuffOwnLines(prof Profile, screen string) []string {
	if ProgramRegion(prof, screen, programMessageLines) == "" {
		return nil
	}
	lines := strings.Split(screen, "\n")
	nonEmpty := 0
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
	}
	minRank := nonEmpty - programMessageLines
	if minRank < 0 {
		minRank = 0
	}
	var out []string
	inBlock := false
	rank := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "┌"), strings.HasPrefix(trimmed, "╭"),
			strings.HasPrefix(trimmed, "└"), strings.HasPrefix(trimmed, "╰"),
			strings.HasPrefix(trimmed, "│"),
			strings.HasPrefix(trimmed, ">"), strings.HasPrefix(trimmed, "❯"):
			inBlock = false
		case freebuffBlockStart(trimmed):
			inBlock = true
		case freebuffIdleLine(prof, trimmed):
			inBlock = false
		}
		if rank >= minRank && !inBlock && !freebuffScrollbarLine(line) {
			out = append(out, line)
		}
		rank++
	}
	return out
}

// freebuffBlockStart reports whether a line starts an agent, tool or command block.
func freebuffBlockStart(trimmed string) bool {
	return strings.HasPrefix(trimmed, "• ") || strings.HasPrefix(trimmed, "$ ") || freebuffTranscriptRE.MatchString(trimmed)
}

// freebuffIdleLine reports whether a line is Freebuff's idle prompt line.
func freebuffIdleLine(prof Profile, trimmed string) bool {
	texts := prof.ScreenTexts[ScreenStateIdle]
	if len(texts) == 0 {
		texts = []string{"Enter a coding task", "Type a message"}
	}
	norm := normalizeScreen(trimmed)
	for _, t := range texts {
		if t != "" && strings.Contains(norm, normalizeScreen(t)) {
			return true
		}
	}
	return false
}

// freebuffScrollbarLine reports whether a line ends a chat viewport with its scrollbar.
func freebuffScrollbarLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasSuffix(trimmed, "█") || strings.HasSuffix(trimmed, "▄")
}

// freebuffExcludedLine reports whether a line is file content or code rather than Freebuff's own text.
func freebuffExcludedLine(line string) bool {
	if freebuffNumberedRE.MatchString(line) || freebuffDiffRE.MatchString(line) {
		return true
	}
	for _, marker := range freebuffCodeMarkers {
		if strings.Contains(line, marker) {
			return true
		}
	}
	return false
}

// freebuffHasUnquotedText reports whether text appears on line outside quotes.
func freebuffHasUnquotedText(line, text string) bool {
	from := 0
	for from <= len(line)-len(text) {
		i := strings.Index(line[from:], text)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(text)
		if !freebuffQuotedAt(line, start, end) {
			return true
		}
		from = end
	}
	return false
}

// freebuffQuotedAt reports whether the occurrence from start to end sits inside matching quotes.
func freebuffQuotedAt(line string, start, end int) bool {
	if start <= 0 || end >= len(line) {
		return false
	}
	var closing byte
	switch line[start-1] {
	case '"':
		closing = '"'
	case '`':
		closing = '`'
	case '\'':
		closing = '\''
	default:
		return false
	}
	return line[end] == closing
}

// errHalted: the program shows a halt text; nothing may be typed until the owner acts.
var errHalted = errors.New("the seat waits for the owner")

// errWorking: the seat is working on something; the task is not typed now, and
// the send is retried once the seat is idle again.
var errWorking = errors.New("the seat is working")

// Launch is a sandboxed command ready to run, and the stage home as the program sees it.
type Launch struct {
	Argv []string
	Env  []string
	Dir  string
	// Home is the stage home's path inside the sandbox, which the seat is told to use.
	Home string
}

// SandboxOpts is what a seat program needs from its sandbox.
type SandboxOpts struct {
	Argv []string
	Env  map[string]string
	Net  bool
	// HideDirs and ReadFiles are absolute host paths (see sandbox.Spec).
	HideDirs  []string
	ReadFiles []string
}

// Sandboxer builds the sandboxed command for a stage: the program runs in the stage's sandbox
// with the stage home, a writable worktree only for writing roles, and the network when asked.
type Sandboxer func(req runner.Request, o SandboxOpts) (Launch, error)

// Adapter is the interactive seat runner.
type Adapter struct {
	// Engine, when set, watches the commands run inside a seat's terminal for memory use.
	Engine *engine.Engine
	heldMu sync.Mutex
	held   map[string][]int64 // the stages and jobs running on each queue session
	// GuardEvery is how often a review's files are checked; 0 is ten seconds.
	GuardEvery time.Duration
	// Mux returns the multiplexer (read per call, so the setting needs no restart).
	Mux func(ctx context.Context) (mux.Multiplexer, error)
	// Profiles returns the configured profiles; missing names fall back to the built-ins.
	Profiles func(ctx context.Context) map[string]Profile
	// Sandbox wraps the program in the stage sandbox. Nil runs it unsandboxed (tests only).
	Sandbox Sandboxer
	// Instance tags every session with this process's data directory, so one agentflow
	// never adopts or kills another's sessions on the same tmux server.
	Instance string
	// Board receives the stage's question and silence notices.
	Board *runner.SeatBoard
	// Debug reports whether the owner's debug mode is on (read per stage). While it is on, a queue seat's
	// stage folder gets a full trace (seat-trace.jsonl) of what was typed and shown. Nil means off.
	Debug func(ctx context.Context) bool
	// Poll is how often RESULT.json and the screen are read (default 3s).
	Poll  time.Duration
	Clock func() time.Time
	// NudgeGap is the pause between a queue seat nudge's two Enters (default 2s).
	NudgeGap time.Duration
	// NudgeMinGap is the least time between any two queue-seat nudges, across all seats (0 = no limit).
	NudgeMinGap time.Duration
	// NudgeHourlyMax caps the nudges one session receives in any hour (0 = no cap).
	NudgeHourlyMax int
	// EngagedStall is how long an engaged queue stage's screen may stand still, with no result, before the
	// seat is nudged again (0 = never; a seat that is working keeps changing its screen).
	EngagedStall time.Duration
	// ReminderAfter overrides reminderAfter (tests).
	ReminderAfter time.Duration
	// IdleTimeout is how long an interactive seat may show no screen or report change before a SeatBlocked notice.
	IdleTimeout time.Duration
	// Idle is the same threshold (alias).
	Idle time.Duration
	// IdleWindow is the same threshold (alias).
	IdleWindow time.Duration
	// BlockedAfter is the same threshold (alias).
	BlockedAfter time.Duration
	// BlockedIdle is the same threshold (alias).
	BlockedIdle time.Duration
	// IdleMinutes is the same threshold in minutes.
	IdleMinutes int
	// BlockedMinutes is the same threshold in minutes.
	BlockedMinutes int

	// NudgeLoad and NudgeSave, when set, keep what has been typed into each session (recent texts and times) across
	// restarts, so a restart cannot make the adapter repeat itself or forget its rate limits. The service stores it in
	// its database; agentflow keeps no state files.
	NudgeLoad func() ([]byte, error)
	NudgeSave func([]byte) error

	// Store, when set, records a refusal rest persistently so the Seats page and
	// the engine see it and it survives a restart (FR4).
	Store *store.Store
	// SeatInUseRest is how long a seat's backend/model rests after it is shown in
	// use elsewhere (R3). The seat_in_use_rest setting wins when Store is set;
	// ten minutes when neither is set.
	SeatInUseRest time.Duration
	// RestHome, when set, rests a whole home (the profile's Home name) until the given time.
	// A Grok seat uses it when its profile shows OutOfUsageText; without it the adapter
	// falls back to Store.RestSeat for the current backend and model.
	RestHome func(ctx context.Context, home, reason string, until time.Time) error
	// ClearHomeRest, when set, clears a whole home rest. A Grok seat uses it when its profile
	// shows BackAgainText; without it the adapter falls back to Store.ClearSeatRest.
	ClearHomeRest func(ctx context.Context, home string) error
	// OnRefusalRest, when set, is invoked by runQueue's refused branch with the
	// session, backend, model, strike count and reset time. It may bridge the
	// refusal to a persistent store.
	OnRefusalRest interface{}
	// Aliases for OnRefusalRest, accepted for compatibility with callers.
	OnRefusedRest   interface{}
	RefusalRestHook interface{}
	RestSeatHook    interface{}

	nudgeMu    sync.Mutex
	nudgeState nudgeMemory
}

var _ runner.Runner = (*Adapter)(nil)

// Version names the runner; the program behind a profile reports nothing headless.
func (a *Adapter) Version(context.Context) (string, error) { return "interactive seats", nil }

// seatInUseRestDuration returns how long a seat's backend/model rests after it is
// shown in use elsewhere: the seat_in_use_rest setting first, then the adapter
// field, then ten minutes.
func (a *Adapter) seatInUseRestDuration(ctx context.Context) time.Duration {
	if a.Store != nil {
		if settings, err := a.Store.GetSettings(ctx); err == nil && settings.SeatInUseRest > 0 {
			return settings.SeatInUseRest
		}
	}
	if a.SeatInUseRest > 0 {
		return a.SeatInUseRest
	}
	return 10 * time.Minute
}

// inUseRestInfo is one in-memory in-use rest deadline.
type inUseRestInfo struct {
	until time.Time
}

var (
	inUseRestsMu sync.Mutex
	inUseRests   = map[*Adapter]map[string]inUseRestInfo{}
)

// inUseRest returns the session's in-memory in-use rest deadline, when one is recorded.
func (a *Adapter) inUseRest(session string) (time.Time, bool) {
	inUseRestsMu.Lock()
	defer inUseRestsMu.Unlock()
	info, ok := inUseRests[a][session]
	return info.until, ok
}

// recordInUseRest records an in-memory in-use rest for the session until the given time.
func (a *Adapter) recordInUseRest(session string, until time.Time) {
	inUseRestsMu.Lock()
	defer inUseRestsMu.Unlock()
	if inUseRests[a] == nil {
		inUseRests[a] = map[string]inUseRestInfo{}
	}
	inUseRests[a][session] = inUseRestInfo{until: until}
}

// clearInUseRest forgets the session's in-memory in-use rest.
func (a *Adapter) clearInUseRest(session string) {
	inUseRestsMu.Lock()
	defer inUseRestsMu.Unlock()
	delete(inUseRests[a], session)
}

// seatInUseLogin names the login behind a seat's in-use screen: the email in the
// stage home's credentials file, then the backend's account label, then the
// seat's callsign.
func (a *Adapter) seatInUseLogin(ctx context.Context, req runner.Request, prof Profile, home string) string {
	if email := credentialEmail(prof, home); email != "" {
		return email
	}
	if a.Store != nil {
		if b, err := a.Store.GetBackend(ctx, req.Backend.Name); err == nil {
			if account := strings.TrimSpace(b.Account); account != "" {
				return account
			}
		}
	}
	if name := strings.TrimSpace(req.Backend.Name); name != "" {
		return name
	}
	return strings.TrimSpace(req.Model)
}

// credentialEmail reads the account email from the stage home's credentials file.
// It reads only that field, never logging the file.
func credentialEmail(prof Profile, stageHome string) string {
	var candidates []string
	if prof.ConfigDir != "" {
		if _, cfg, err := configDirs(prof, stageHome); err == nil {
			candidates = append(candidates, filepath.Join(cfg, "credentials.json"))
		}
	}
	candidates = append(candidates, filepath.Join(stageHome, ".config", "manicode", "credentials.json"))
	for _, path := range candidates {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var f struct {
			Default struct {
				Email string `json:"email"`
			} `json:"default"`
		}
		if json.Unmarshal(b, &f) == nil {
			if email := strings.TrimSpace(f.Default.Email); email != "" {
				return email
			}
		}
	}
	return ""
}

// idleThreshold returns how long an interactive seat may show no screen or report change
// before it is reported blocked. Zero disables the check.
func (a *Adapter) idleThreshold(prof Profile, req runner.Request) time.Duration {
	for _, c := range []time.Duration{a.IdleTimeout, a.Idle, a.IdleWindow, a.BlockedAfter, a.BlockedIdle} {
		if c > 0 {
			return c
		}
	}
	if a.IdleMinutes > 0 {
		return time.Duration(a.IdleMinutes) * time.Minute
	}
	if a.BlockedMinutes > 0 {
		return time.Duration(a.BlockedMinutes) * time.Minute
	}
	if prof.Idle > 0 {
		return time.Duration(prof.Idle)
	}
	if prof.IdleMinutes > 0 {
		return time.Duration(prof.IdleMinutes) * time.Minute
	}
	// Queue seats fall back to their nudge wait, so an idle seat with no result
	// is cancelled and re-picked instead of sitting blocked forever.
	if prof.TmuxSession != "" {
		if nw := nudgeWait(prof); nw > 0 {
			return nw
		}
	}
	// Interactive seats fall back to the role's budget, then to the default nudge wait.
	if req.Budget > 0 {
		return req.Budget
	}
	return defaultNudgeWait
}

// compactScreen collapses whitespace in a screen so blocked texts can be matched loosely.
func compactScreen(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// blockedText returns the first profile blocked text present in the screen (raw or
// compacted), or "" when none matches.
func blockedText(prof Profile, screen string) string {
	var kept []string
	for _, line := range freebuffOwnLines(prof, screen) {
		if !freebuffExcludedLine(line) {
			kept = append(kept, line)
		}
	}
	compacted := compactScreen(strings.Join(kept, " "))
	for _, bt := range prof.BlockedTexts {
		if bt == "" {
			continue
		}
		if freebuffBox(prof, screen, bt) {
			return bt
		}
		wanted := compactScreen(bt)
		if wanted != "" && strings.Contains(compacted, wanted) && freebuffHasUnquotedText(compacted, wanted) {
			return bt
		}
	}
	return ""
}

func (a *Adapter) now() time.Time {
	if a.Clock != nil {
		return a.Clock()
	}
	return time.Now()
}

func (a *Adapter) poll() time.Duration {
	if a.Poll > 0 {
		return a.Poll
	}
	return 3 * time.Second
}

// InstanceID is the instance tag for a data directory.
func InstanceID(dataDir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dataDir)))
	return fmt.Sprintf("%x", sum[:6])
}

// SessionName is af-<project>-<effort>-<task>-<stage>; empty parts are left out, and the
// stage id is always last, so StageOf can read it back.
func SessionName(job runner.Job) string {
	parts := []string{"af"}
	if p := mux.Clean(job.Project); p != "" {
		parts = append(parts, p)
	}
	if job.Effort > 0 {
		parts = append(parts, strconv.FormatInt(job.Effort, 10))
	}
	if t := mux.Clean(job.Task); t != "" {
		parts = append(parts, t)
	}
	parts = append(parts, strconv.FormatInt(job.Stage, 10))
	return strings.Join(parts, "-")
}

// StageOf reads the stage id at the end of a session name.
func StageOf(name string) (int64, bool) {
	if !strings.HasPrefix(name, SessionPrefix) {
		return 0, false
	}
	i := strings.LastIndexByte(name, '-')
	id, err := strconv.ParseInt(name[i+1:], 10, 64)
	return id, err == nil && id > 0
}

// HomeDir is the stage home: the seat's private HOME, where TASK.md and RESULT.json live.
func HomeDir(stageDir string) string { return filepath.Join(stageDir, "home") }

func (a *Adapter) profile(ctx context.Context, name string) (Profile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "freebuff"
	}
	if a.Profiles != nil {
		if p, ok := a.Profiles(ctx)[name]; ok {
			if p.TmuxSession != "" {
				if !mux.Valid(p.TmuxSession) || p.QueueFile == "" {
					return p, fmt.Errorf("queue seat profile %q needs a valid tmux_session and a queue_file", name)
				}
				return p, nil
			}
			if len(p.Command) == 0 {
				return p, fmt.Errorf("seat profile %q has no command", name)
			}
			if len(p.SubmitKeys) == 0 {
				p.SubmitKeys = []string{"Enter"}
			}
			return p, nil
		}
	}
	if name == "freebuff" {
		return Freebuff(), nil
	}
	if name == "grok" {
		return Grok(), nil
	}
	return Profile{}, fmt.Errorf("no seat profile %q", name)
}

// profileForReq returns the name and the profile of the seat that runs the request's stage.
func (a *Adapter) profileForReq(ctx context.Context, req runner.Request) (string, Profile, error) {
	name := strings.TrimSpace(req.Model)
	if name == "" {
		name = "freebuff"
	}
	prof, err := a.profile(ctx, name)
	if err == nil {
		return name, prof, nil
	}
	if a.Store != nil && strings.TrimSpace(req.Backend.Name) != "" {
		if seats, serr := a.Store.ListSeats(ctx); serr == nil {
			for _, s := range seats {
				if s.Backend != req.Backend.Name || strings.TrimSpace(s.Profile) == "" {
					continue
				}
				if p, perr := a.profile(ctx, s.Profile); perr == nil {
					return s.Profile, p, nil
				}
			}
		}
		if b, berr := a.Store.GetBackend(ctx, req.Backend.Name); berr == nil && len(b.Models) > 0 {
			model := strings.TrimSpace(b.Models[0].Model)
			if model != "" {
				if p, perr := a.profile(ctx, model); perr == nil {
					return model, p, nil
				}
			}
		}
	}
	return "", Profile{}, err
}

// seatHome returns the private home of the seat that runs the request's stage.
func (a *Adapter) seatHome(ctx context.Context, req runner.Request, prof Profile) string {
	if home := strings.TrimSpace(prof.Home); home != "" {
		return home
	}
	if a.Store != nil {
		var profiles string
		if set, err := a.Store.GetSettings(ctx); err == nil {
			profiles = set.SeatProfiles
		}
		if seats, err := a.Store.ListSeats(ctx); err == nil {
			if home := store.SeatHome(seats, profiles, req.Backend.Name); home != "" {
				return home
			}
		}
	}
	return req.Backend.Name
}

// SeatBanner returns the banner on the session's screen, naming the model the seat runs on, or "".
func (a *Adapter) SeatBanner(ctx context.Context, session, profile string) string {
	if a.Mux == nil {
		return ""
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return ""
	}
	screen, err := m.Capture(ctx, session, 0)
	if err != nil {
		return ""
	}
	return ModelBanner(screen)
}

// state is what the adapter keeps in the stage dir so a later process can adopt the session.
type state struct {
	Session    string    `json:"session"`
	Created    time.Time `json:"created"`
	PromptSent bool      `json:"prompt_sent"`
	Home       string    `json:"home"`
	Profile    string    `json:"profile"`
	Questions  int       `json:"questions"`
}

func readState(stageDir string) (state, bool) {
	var s state
	b, err := os.ReadFile(filepath.Join(stageDir, stateFile))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	return s, true
}

func writeState(stageDir string, s state) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := filepath.Join(stageDir, stateFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(stageDir, stateFile))
}

func failed(class runner.ErrClass, msg string, cause error) (runner.Result, error) {
	return runner.Result{}, &runner.Error{Class: class, Msg: msg, Cause: cause}
}

// Run starts or adopts the stage's session and waits for the seat's report.
func (a *Adapter) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	res, err := a.run(ctx, req)
	var re *runner.Error
	if req.StageDir != "" && !(errors.As(err, &re) && re.Class == runner.ErrDetached) {
		// The call is over unless it detached (the next process adopts the session and still
		// needs the login): the stage's copy of the login goes, whatever ended it.
		a.forgetLogin(ctx, state{Profile: req.Model}, HomeDir(req.StageDir))
	}
	return res, err
}

func (a *Adapter) run(ctx context.Context, req runner.Request) (runner.Result, error) {
	if req.StageDir == "" || req.Job.Stage == 0 {
		return failed(runner.ErrCrash, "seat: a seat runs only as a stage", nil)
	}
	if a.Mux == nil {
		return failed(runner.ErrCrash, "seat: no multiplexer configured", nil)
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return failed(runner.ErrCrash, "seat: "+err.Error(), err)
	}
	profName, prof, profErr := a.profileForReq(ctx, req)
	if profErr == nil && prof.TmuxSession != "" {
		return a.runQueue(ctx, m, req, profName, prof)
	} else if q, ok := readQueueState(req.StageDir); ok {
		return failed(runner.ErrCrash, fmt.Sprintf("seat: stage was queued to %s but profile %q is no longer a queue seat", q.Session, req.Model), profErr)
	}
	name := SessionName(req.Job)
	if info := a.refusalRest(name); info != nil && a.now().Before(info.until) {
		return runner.Result{Incomplete: true}, context.Canceled
	}
	if until, ok := a.inUseRest(name); ok && a.now().Before(until) {
		return runner.Result{Incomplete: true, ErrClass: runner.ErrSeatInUse}, &runner.Error{Class: runner.ErrSeatInUse, Msg: fmt.Sprintf("seat %s is resting after being in use elsewhere until %s", name, until.Format(time.RFC3339))}
	}
	if a.Store != nil {
		_, _ = a.Store.ClearInUseSeatRest(ctx, req.Backend.Name, req.Model)
	}
	a.clearInUseRest(name)
	home := HomeDir(req.StageDir)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return failed(runner.ErrCrash, "seat: stage home", err)
	}
	st, have := readState(req.StageDir)
	alive, err := m.Has(ctx, name)
	if err != nil {
		return failed(runner.ErrUnreachable, "seat: multiplexer: "+err.Error(), err)
	}
	if alive {
		if inst, _ := m.Tag(ctx, name, tagInstance); inst != a.Instance {
			return failed(runner.ErrCrash, fmt.Sprintf("seat: session %s belongs to another agentflow (%q)", name, inst), nil)
		}
	}
	emit := func(t, text string) {
		if req.OnEvent != nil {
			req.OnEvent(runner.Event{Type: t, Text: text})
		}
	}
	if !alive || !have {
		if alive { // a session with no state: left by a crash between create and state write
			_ = m.Kill(ctx, name)
		}
		st, err = a.start(ctx, m, name, req)
		if err != nil {
			var re *runner.Error
			if errors.As(err, &re) {
				return runner.Result{}, re
			}
			return failed(runner.ErrCrash, "seat: start: "+err.Error(), err)
		}
		emit("seat.started", "seat session "+name+" started: "+m.AttachCommand(name))
	} else {
		emit("seat.adopted", "seat session "+name+" adopted: "+m.AttachCommand(name))
	}
	if !st.PromptSent && alive && have {
		// Adopted before the line was confirmed: it may have gone in after all.
		if screen, err := m.Capture(ctx, name, 2000); err == nil && strings.Contains(screen, TaskFile) {
			st.PromptSent = true
		}
	}
	if !st.PromptSent {
		if err := a.sendPrompt(ctx, m, name, req, st.Home); err != nil && !errors.Is(err, errHalted) && !errors.Is(err, errWorking) {
			if ctx.Err() != nil {
				return stopped(ctx, m, name)
			}
			return failed(runner.ErrCrash, "seat: type the task: "+err.Error(), err)
		} else if err == nil {
			st.PromptSent = true
			if err := writeState(req.StageDir, st); err != nil {
				return failed(runner.ErrCrash, "seat: state", err)
			}
		}
		// Halted: wait sends the line once the owner has dealt with the program.
	}
	return a.wait(ctx, m, name, req, st)
}

// start creates the session: auth files into the stage home, TASK.md, then the program.
func (a *Adapter) start(ctx context.Context, m mux.Multiplexer, name string, req runner.Request) (state, error) {
	profName, prof, err := a.profileForReq(ctx, req)
	if err != nil {
		return state{}, &runner.Error{Class: runner.ErrCrash, Msg: "seat: " + err.Error()}
	}
	home := HomeDir(req.StageDir)
	readFiles, err := installConfig(prof, home)
	if err != nil {
		return state{}, &runner.Error{Class: runner.ErrCrash, Msg: "seat: " + err.Error()}
	}
	hide := make([]string, 0, len(prof.HideDirs))
	for _, d := range prof.HideDirs {
		if p, err := underHome(d); err == nil {
			hide = append(hide, p)
		}
	}
	_ = os.Remove(filepath.Join(home, ResultFile))
	argv := make([]string, len(prof.Command))
	for i, s := range prof.Command {
		argv[i] = strings.ReplaceAll(s, "{workdir}", req.Workdir)
	}
	env := map[string]string{}
	for k, v := range prof.Env {
		env[k] = v
	}
	for _, kv := range req.Env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	var l Launch
	if a.Sandbox != nil {
		if l, err = a.Sandbox(req, SandboxOpts{Argv: argv, Env: env, Net: prof.Net, HideDirs: hide, ReadFiles: readFiles}); err != nil {
			return state{}, fmt.Errorf("sandbox: %w", err)
		}
	} else {
		l = Launch{Argv: argv, Dir: req.Workdir, Home: home, Env: []string{"HOME=" + home, "PATH=/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin"}}
		for k, v := range env {
			l.Env = append(l.Env, k+"="+v)
		}
	}
	if err := writeTask(req, home, l.Home); err != nil {
		return state{}, err
	}
	if a.Engine != nil {
		if err := writeSeatShell(home); err != nil {
			return state{}, &runner.Error{Class: runner.ErrCrash, Msg: "seat: " + err.Error(), Cause: err}
		}
		l.Env = appendEnv(l.Env, "SHELL", filepath.Join(l.Home, seatShellFile))
		l.Env = appendEnv(l.Env, seatCommandsEnv, filepath.Join(l.Home, seatCommandsDir))
	}
	if err := m.Create(ctx, mux.Spec{Name: name, Dir: l.Dir, Argv: l.Argv, Env: l.Env, ScriptDir: req.StageDir,
		Tags: map[string]string{tagInstance: a.Instance, tagStage: strconv.FormatInt(req.Job.Stage, 10), tagStageDir: req.StageDir}}); err != nil {
		return state{}, err
	}
	st := state{Session: name, Created: a.now(), Home: l.Home, Profile: profName}
	if err := writeState(req.StageDir, st); err != nil {
		_ = m.Kill(ctx, name)
		return state{}, err
	}
	// Wait for the program to take input.
	deadline := a.now().Add(time.Duration(prof.StartupWait))
	for {
		if dead, _ := m.Dead(ctx, name); dead {
			screen, _ := m.Capture(ctx, name, 200)
			_ = m.Kill(ctx, name)
			return state{}, &runner.Error{Class: runner.ErrCrash, Msg: "seat: the program exited at start: " + tail(screen, 1500)}
		}
		if prof.ReadyText != "" || len(prof.HaltTexts) > 0 {
			if screen, err := m.Capture(ctx, name, 0); err == nil &&
				((prof.ReadyText != "" && strings.Contains(screen, prof.ReadyText)) || halted(prof, screen) != "") {
				break
			}
		}
		if !a.now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return st, nil // the prompt goes in when the stage is adopted again
		case <-time.After(min(500*time.Millisecond, time.Duration(prof.StartupWait)+time.Millisecond)):
		}
	}
	return st, nil
}

// seatShellScript is the shell the seat's commands run through: it starts each command in its
// own process group and records its PID, so the memory limiter can stop the command alone.
const seatShellScript = `#!/bin/sh
case "$1" in
  -c|-lc|-cl) cmd="$2" ;;
  *) exec /bin/sh "$@" ;;
esac
dir="$AGENTFLOW_SEAT_COMMANDS"
if [ -z "$dir" ]; then exec /bin/sh -c "$cmd"; fi
mkdir -p "$dir" || exit 1
if command -v setsid >/dev/null 2>&1; then
  setsid /bin/sh -c "$cmd" &
elif command -v perl >/dev/null 2>&1; then
  perl -e 'setpgrp(0,0); exec "/bin/sh", "-c", $ARGV[0]' "$cmd" &
else
  /bin/sh -c "$cmd" &
fi
pid=$!
printf '%s' "$cmd" > "$dir/$pid.cmd.tmp" && mv "$dir/$pid.cmd.tmp" "$dir/$pid.cmd"
wait "$pid"
code=$?
rm -f "$dir/$pid.cmd"
if [ -f "$dir/$pid.stopped" ]; then
  cat "$dir/$pid.stopped" >&2
  rm -f "$dir/$pid.stopped"
  exit 137
fi
exit $code
`

// writeSeatShell installs the seat shell wrapper and an empty command folder in the stage home.
func writeSeatShell(home string) error {
	dir := filepath.Join(home, seatCommandsDir)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("seat commands: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("seat commands: %w", err)
	}
	if err := os.WriteFile(filepath.Join(home, seatShellFile), []byte(seatShellScript), 0o700); err != nil {
		return fmt.Errorf("seat shell: %w", err)
	}
	return nil
}

// appendEnv sets key=value in an environment list, replacing an earlier value for key.
func appendEnv(env []string, key, value string) []string {
	out := env[:0]
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && k == key {
			continue
		}
		out = append(out, kv)
	}
	return append(out, key+"="+value)
}

// seatCommand is one command running inside a seat's terminal.
type seatCommand struct {
	pid         int
	commandsDir string
}

// cancel ends the command's whole process group, never the seat's terminal program, and
// leaves the reason where the seat shell wrapper prints it to the seat.
func (c seatCommand) cancel(cause error) {
	if cause != nil {
		_ = os.WriteFile(filepath.Join(c.commandsDir, strconv.Itoa(c.pid)+".stopped"), []byte(cause.Error()), 0o600)
	}
	if err := syscall.Kill(-c.pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = syscall.Kill(c.pid, syscall.SIGKILL)
	}
}

// pollSeatCommands tracks each command the seat shell has recorded and untracks commands that
// have ended. Each command has its own cancel that ends only its own process group.
func (a *Adapter) pollSeatCommands(req runner.Request, tracked map[int]seatCommand) {
	cmdsDir := filepath.Join(HomeDir(req.StageDir), seatCommandsDir)
	entries, err := os.ReadDir(cmdsDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".cmd") {
				continue
			}
			pid, perr := strconv.Atoi(strings.TrimSuffix(e.Name(), ".cmd"))
			if perr != nil || pid <= 0 {
				continue
			}
			if _, ok := tracked[pid]; ok {
				continue
			}
			b, _ := os.ReadFile(filepath.Join(cmdsDir, e.Name()))
			command := seatCommand{pid: pid, commandsDir: cmdsDir}
			tracked[pid] = command
			a.Engine.TrackCommand(engine.TrackedCommand{
				PID: pid, Kind: "seat", Project: req.Job.Project, Task: req.Job.Task, Role: req.Role,
				Command: strings.TrimSpace(string(b)), Started: a.now(), Cancel: command.cancel,
			})
		}
	}
	for pid := range tracked {
		if _, err := os.Stat(filepath.Join(cmdsDir, strconv.Itoa(pid)+".cmd")); errors.Is(err, os.ErrNotExist) {
			a.Engine.UntrackCommand(pid)
			delete(tracked, pid)
		}
	}
}

// watchSeatCommands registers the seat's commands with the engine every seatCommandPoll
// until ctx ends, then closes done so the caller can untrack what is left.
func (a *Adapter) watchSeatCommands(ctx context.Context, req runner.Request, tracked map[int]seatCommand, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(seatCommandPoll)
	defer ticker.Stop()
	a.pollSeatCommands(req, tracked)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pollSeatCommands(req, tracked)
		}
	}
}

// untrackSeatCommands stops watching the commands that were still running when a call ended.
func (a *Adapter) untrackSeatCommands(tracked map[int]seatCommand) {
	if a.Engine == nil {
		return
	}
	for pid := range tracked {
		a.Engine.UntrackCommand(pid)
	}
	clear(tracked)
}

// writeTask writes TASK.md: the stage prompt and how to finish, in the stage home.
func writeTask(req runner.Request, home, seenHome string) error {
	prompt, err := stagePrompt(req)
	if err != nil {
		return err
	}
	if seenHome == "" {
		seenHome = home
	}
	text := prompt + seatkit.Instructions(req.AnswerForm(), filepath.Join(seenHome, ResultFile))
	return os.WriteFile(filepath.Join(home, TaskFile), []byte(text), 0o600)
}

// sendPrompt types the one line that points the seat at TASK.md.
func (a *Adapter) sendPrompt(ctx context.Context, m mux.Multiplexer, name string, req runner.Request, seenHome string) error {
	_, prof, err := a.profileForReq(ctx, req)
	if err != nil {
		return err
	}
	if seenHome == "" {
		seenHome = HomeDir(req.StageDir)
	}
	// Read the screen first: a working seat gets nothing, and an idle seat is
	// reset to idle (/new) before it is given the task (D2/AC2).
	if screen, err := m.Capture(ctx, name, 200); err == nil {
		if ReadScreenState(prof, screen) == ScreenStateWorking {
			return errWorking
		}
		if IdleState(prof, screen) {
			if rerr := resetToIdle(ctx, m, name, prof, true); rerr != nil {
				return rerr
			}
		}
	}
	task := filepath.Join(seenHome, TaskFile)
	result := filepath.Join(seenHome, ResultFile)
	// Build the interactive prompt through the per-stage message builder, so
	// consecutive tasks to this seat do not share one template (D3/AC3). The
	// recent-message rule gates it; on a refusal the variant is bumped and
	// rebuilt until an allowed shape is found.
	seatKey := "interactive"
	sent := a.messageSendCount(seatKey)
	var line string
	for {
		header := a.BuildStageMessage(seatKey, req, result, sent)
		line = fmt.Sprintf("%s Read the file %s and do exactly what it says. When you stop, write %s as that file describes.",
			header, task, result)
		if a.AllowMessage(seatKey, line) {
			break
		}
		sent++
		if sent > 100 {
			break
		}
	}
	// A TUI that is still drawing can drop what is typed: the line counts as sent once the
	// screen shows it, and is typed again (at most three times) when it does not.
	looks := echoConfirmLooks(a.echoWait())
	for try := 0; try < 3; try++ {
		if screen, err := m.Capture(ctx, name, 200); err == nil && halted(prof, screen) != "" {
			return errHalted
		}
		if err := m.SendText(ctx, name, line); err != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond) // some TUIs drop a key pressed in the same burst as a paste
		if err := m.SendKeys(ctx, name, prof.SubmitKeys...); err != nil {
			return err
		}
		for wait := 0; wait < looks; wait++ {
			if screen, err := m.Capture(ctx, name, 200); err == nil && strings.Contains(screen, TaskFile) {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(a.echoWait()):
			}
		}
	}
	return fmt.Errorf("the seat never showed the typed line naming %s", task)
}

// echoWait is how long to wait between looks for the typed line on the screen.
func (a *Adapter) echoWait() time.Duration {
	if a.Poll > 0 && a.Poll < 500*time.Millisecond {
		return a.Poll
	}
	return 500 * time.Millisecond
}

// Grok home rest settings.
const (
	grokReasonOutOfUsage = "out of usage"
	grokReasonFailed     = "failed"
	grokFailureRest      = 30 * time.Minute
	// grokOutOfUsageYears is how far ahead an out-of-usage rest runs: until the seat shows
	// BackAgainText, not a fixed time.
	grokOutOfUsageYears = 100
	// grokHomeState is the last rest action taken for the current screen.
	grokHomeRested = "rested"
	grokHomeClear  = "cleared"
)

// isGrokProfile reports whether the resolved profile runs the grok program.
func isGrokProfile(prof Profile) bool {
	return len(prof.Command) > 0 && filepath.Base(prof.Command[0]) == "grok"
}

// restHome rests the whole home: through RestHome when set, otherwise through the store for
// the current backend and model.
func (a *Adapter) restHome(ctx context.Context, prof Profile, req runner.Request, reason string, until time.Time) {
	if a.RestHome != nil {
		_ = a.RestHome(ctx, prof.Home, reason, until)
		return
	}
	if a.Store != nil {
		_, _ = a.Store.RestSeat(ctx, req.Backend.Name, req.Model, reason, 1, a.now(), until)
	}
}

// clearHomeRest clears the whole home rest: through ClearHomeRest when set, otherwise
// through the store for the current backend and model.
func (a *Adapter) clearHomeRest(ctx context.Context, prof Profile, req runner.Request) {
	if a.ClearHomeRest != nil {
		_ = a.ClearHomeRest(ctx, prof.Home)
		return
	}
	if a.Store != nil {
		_, _ = a.Store.ClearSeatRest(ctx, req.Backend.Name, req.Model)
	}
}

// syncGrokHomeRest rests the home when the screen shows the out-of-usage text and clears
// that rest when the screen shows the back-again text. state holds the last action taken.
func (a *Adapter) syncGrokHomeRest(ctx context.Context, prof Profile, req runner.Request, screen string, state *string) {
	if prof.OutOfUsageText != "" && strings.Contains(screen, prof.OutOfUsageText) {
		if *state != grokHomeRested {
			a.restHome(ctx, prof, req, grokReasonOutOfUsage, a.now().AddDate(grokOutOfUsageYears, 0, 0))
			*state = grokHomeRested
		}
		return
	}
	if prof.BackAgainText != "" && strings.Contains(screen, prof.BackAgainText) {
		if *state != grokHomeClear {
			a.clearHomeRest(ctx, prof, req)
			*state = grokHomeClear
		}
	}
}

// echoConfirmPolls is how many looks at the screen a typed line gets before it is typed
// again, and echoConfirmWait is the least time those looks take: a fast poll must not cut
// the wait below what a busy seat needs to echo the line, or the task is typed twice.
const (
	echoConfirmPolls = 20
	echoConfirmWait  = 500 * time.Millisecond
)

// echoConfirmLooks is how many looks at the screen, spaced every apart, fit echoConfirmWait.
func echoConfirmLooks(every time.Duration) int {
	if every <= 0 || every*echoConfirmPolls >= echoConfirmWait {
		return echoConfirmPolls
	}
	return int((echoConfirmWait + every - 1) / every)
}

// wait polls RESULT.json and the screen until the seat reports, the program dies, or the
// call is stopped.
func (a *Adapter) wait(ctx context.Context, m mux.Multiplexer, name string, req runner.Request, st state) (runner.Result, error) {
	stage := req.Job.Stage
	home := HomeDir(req.StageDir)
	attach := m.AttachCommand(name)
	board := a.Board
	if board == nil {
		board = &runner.SeatBoard{}
	}
	prof, _ := a.profile(ctx, st.Profile)
	grok := isGrokProfile(prof)
	homeRestState := ""
	lastScreen, lastChange := "", a.now()
	silent, haltedNow := false, false
	refused := false
	inUse := false
	nudged := false
	// reportedWrongShape remembers that the current wrong-shaped RESULT file has already been
	// answered, so a file that survives a poll (or is polled more than once) is not answered
	// again; it is cleared when a later poll reads an accepted (or no) result file.
	reportedWrongShape := false
	seatTracked := map[int]seatCommand{}
	seatPollCtx, stopSeatPoll := context.WithCancel(ctx)
	seatPollDone := make(chan struct{})
	if a.Engine != nil {
		go a.watchSeatCommands(seatPollCtx, req, seatTracked, seatPollDone)
	} else {
		close(seatPollDone)
	}
	defer func() {
		stopSeatPoll()
		<-seatPollDone
		a.untrackSeatCommands(seatTracked)
	}()
	defer func() {
		if ctx.Err() == nil && !refused && !inUse {
			board.Clear(stage)
		}
	}()
	for {
		if rep, ok, err := readReport(home); err != nil {
			lastChange = a.now()
			if n, ok := board.Get(stage); ok && n.Kind == runner.SeatBlocked {
				board.Clear(stage)
			}
			// A half-written or malformed file: tell the seat once, keep waiting;
			// a second wrong answer cancels and re-picks the stage.
			_ = os.Rename(filepath.Join(home, ResultFile), filepath.Join(home, fmt.Sprintf("RESULT.rejected.%d.json", a.now().UnixNano())))
			capRejectedResults(home)
			if rejectedResultCount(home) >= 2 {
				_ = m.Kill(context.WithoutCancel(ctx), name)
				a.forgetLogin(ctx, st, home)
				board.Clear(stage)
				return runner.Result{Incomplete: true}, context.Canceled
			}
			if !reportedWrongShape {
				_ = m.SendText(ctx, name, "agentflow could not read RESULT.json ("+oneLine(err.Error())+"); required shape: "+resultSchema(req.AnswerForm())+". Write it again as TASK.md describes.")
				_ = m.SendKeys(ctx, name, "Enter")
				reportedWrongShape = true
			}
		} else {
			reportedWrongShape = false
			if ok {
				lastChange = a.now()
				if n, ok := board.Get(stage); ok && n.Kind == runner.SeatBlocked {
					board.Clear(stage)
				}
				switch rep.Status {
				case seatkit.StatusQuestion:
					st.Questions++
					_ = os.Rename(filepath.Join(home, ResultFile), filepath.Join(home, fmt.Sprintf("QUESTION.%d.json", st.Questions)))
					_ = writeState(req.StageDir, st)
					_ = os.WriteFile(filepath.Join(home, "QUESTION.open"), []byte(rep.Question), 0o600)
				default:
					final, ferr := seatkit.Final(req.AnswerForm(), rep)
					if ferr != nil {
						_ = os.Rename(filepath.Join(home, ResultFile), filepath.Join(home, fmt.Sprintf("RESULT.rejected.%d.json", a.now().UnixNano())))
						capRejectedResults(home)
						if rejectedResultCount(home) >= 2 {
							_ = m.Kill(context.WithoutCancel(ctx), name)
							a.forgetLogin(ctx, st, home)
							board.Clear(stage)
							return runner.Result{Incomplete: true}, context.Canceled
						}
						if !reportedWrongShape {
							_ = m.SendText(ctx, name, "agentflow rejected RESULT.json: "+oneLine(ferr.Error())+"; required shape: "+resultSchema(req.AnswerForm())+". Write it again as TASK.md describes.")
							_ = m.SendKeys(ctx, name, "Enter")
							reportedWrongShape = true
						}
						break
					}
					screen, _ := m.Capture(ctx, name, 2000)
					_ = os.WriteFile(filepath.Join(req.StageDir, "seat-screen.txt"), []byte(screen), 0o600)
					_ = os.Rename(filepath.Join(home, ResultFile), filepath.Join(home, takenResultFile))
					_ = m.Kill(context.WithoutCancel(ctx), name)
					a.forgetLogin(ctx, st, home)
					board.Clear(stage)
					return runner.Result{Final: final}, nil
				}
			}
		}
		if q, err := os.ReadFile(filepath.Join(home, "QUESTION.open")); err == nil {
			board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatQuestion, Message: "The seat asks: " + oneLine(string(q)), Since: a.now(), Session: name, Attach: attach})
		}
		alive, err := m.Has(ctx, name)
		if err == nil && !alive {
			a.forgetLogin(ctx, st, home)
			if ctx.Err() != nil {
				return runner.Result{Incomplete: true}, ctx.Err() // cancelled: the session was killed first
			}
			if grok {
				screen, _ := m.Capture(ctx, name, 200)
				_ = os.WriteFile(filepath.Join(req.StageDir, "seat-screen.txt"), []byte(screen), 0o600)
				a.restHome(ctx, prof, req, grokReasonFailed, a.now().Add(grokFailureRest))
			}
			return failed(runner.ErrCrash, "seat: session "+name+" is gone without a report", nil)
		}
		if dead, err := m.Dead(ctx, name); err == nil && dead {
			if _, ok, _ := readReport(home); !ok {
				screen, _ := m.Capture(ctx, name, 200)
				_ = os.WriteFile(filepath.Join(req.StageDir, "seat-screen.txt"), []byte(screen), 0o600)
				_ = m.Kill(context.WithoutCancel(ctx), name)
				a.forgetLogin(ctx, st, home)
				if grok {
					a.restHome(ctx, prof, req, grokReasonFailed, a.now().Add(grokFailureRest))
				}
				return failed(runner.ErrCrash, "seat: the program exited without a report: "+tail(screen, 1500), nil)
			}
			continue
		}
		blockedNow := ""
		if screen, err := m.Capture(ctx, name, 200); err == nil {
			if grok {
				a.syncGrokHomeRest(ctx, prof, req, screen, &homeRestState)
			}
			screenState := ReadScreenState(prof, screen)
			// Report the seat's screen state on every poll.
			noResult := true
			if _, err := os.Stat(filepath.Join(home, ResultFile)); err == nil {
				noResult = false
			}
			if req.OnEvent != nil {
				text := string(screenState)
				switch screenState {
				case ScreenStateWorking:
					text = fmt.Sprintf("working for %d minutes", int(a.now().Sub(lastChange)/time.Minute))
				case ScreenStateIdle:
					if noResult {
						text = "idle with no result"
					}
				case ScreenStateRefused:
					text = "refused"
				}
				req.OnEvent(runner.Event{Type: "seat.state", Text: text})
			}
			// A refused screen cancels this stage, records the rest, and re-picks.
			if refusedScreen(prof, screen) {
				strike := RefusedStrike(screen)
				if strike <= 0 {
					strike = 1
				}
				reset := parseRefusalReset(screen, a.now())
				_ = m.Kill(context.WithoutCancel(ctx), name)
				a.forgetLogin(ctx, st, home)
				a.recordRefusalRest(name, strike, reset, a.now())
				until := reset
				info := a.refusalRest(name)
				finalStrike := strike
				if info != nil {
					if info.strike > 0 {
						finalStrike = info.strike
					}
					if !info.until.IsZero() {
						until = info.until
					}
				}
				backend := req.Backend.Name
				model := req.Model
				if a.Store != nil {
					_, _ = a.Store.RestSeat(ctx, backend, model, "refused", finalStrike, a.now(), until)
				}
				for _, hook := range []interface{}{a.OnRefusalRest, a.OnRefusedRest, a.RefusalRestHook, a.RestSeatHook} {
					invokeRefusalRestHook(ctx, hook, name, backend, model, finalStrike, until, a.now())
				}
				board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked,
					Message: fmt.Sprintf("%s refused the message (strike %d); resting until %s. Attach with `%s`", name, strike, until.Format(time.RFC3339), attach),
					Since:   a.now(), Session: name, Attach: attach})
				if req.OnEvent != nil {
					req.OnEvent(runner.Event{Type: "seat.refused", Text: fmt.Sprintf("%s refused the message (strike %d); resting until %s", name, strike, until.Format(time.RFC3339))})
				}
				refused = true
				return runner.Result{Incomplete: true}, context.Canceled
			}
			if inUseHalt(prof, screen) {
				login := a.seatInUseLogin(ctx, req, prof, home)
				now := a.now()
				until := now.Add(a.seatInUseRestDuration(ctx))
				_ = m.Kill(context.WithoutCancel(ctx), name)
				a.forgetLogin(ctx, st, home)
				a.recordInUseRest(name, until)
				if a.Store != nil {
					_, _ = a.Store.RestSeat(ctx, req.Backend.Name, req.Model, "in use: "+login, 1, now, until)
				}
				inUse = true
				return runner.Result{Incomplete: true, ErrClass: runner.ErrSeatInUse}, &runner.Error{Class: runner.ErrSeatInUse}
			}
			if h := halted(prof, screen); h != "" {
				board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatQuestion, Since: a.now(), Session: name, Attach: attach,
					Message: fmt.Sprintf("The seat program shows %q and needs the owner; agentflow types nothing until it is gone. Attach with `%s`", h, attach)})
				haltedNow = true
			} else if haltedNow {
				haltedNow = false
				if n, ok := board.Get(stage); ok && n.Kind == runner.SeatQuestion && strings.Contains(n.Message, "needs the owner") {
					board.Clear(stage)
				}
			}
			if !haltedNow {
				if bt := blockedText(prof, screen); bt != "" {
					blockedNow = bt
					board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked,
						Message: fmt.Sprintf("The seat screen shows %q and needs the owner; attach with `%s`", bt, attach),
						Since:   a.now(), Session: name, Attach: attach})
				}
			}
			// FR5: an idle-with-no-result interactive seat gets one reworded nudge,
			// then cancel/re-pick and reset after the idle limit.
			if screenState == ScreenStateIdle && noResult && !haltedNow {
				if !nudged {
					if err := a.sendPrompt(ctx, m, name, req, st.Home); err == nil {
						nudged = true
						if s, err := m.Capture(ctx, name, 200); err == nil {
							lastScreen, lastChange = stillView(prof, s), a.now()
						}
						if req.OnEvent != nil {
							req.OnEvent(runner.Event{Type: "seat.nudged", Text: fmt.Sprintf("nudged %s (1 of 1)", name)})
						}
					}
				} else {
					limit := a.idleThreshold(prof, req)
					if limit > 0 && a.now().Sub(lastChange) >= limit {
						_ = resetToIdle(ctx, m, name, prof, true)
						board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked,
							Message: fmt.Sprintf("%s cancelled after %s idle with no result; re-picking. Attach with `%s`", name, limit.Round(time.Second), attach),
							Since:   a.now(), Session: name, Attach: attach})
						if req.OnEvent != nil {
							req.OnEvent(runner.Event{Type: "seat.cancelled", Text: fmt.Sprintf("cancelled %s after %s idle with no result; re-picking", name, limit.Round(time.Second))})
						}
						return runner.Result{Incomplete: true}, context.Canceled
					}
				}
			}
			if !haltedNow && !st.PromptSent {
				if err := a.sendPrompt(ctx, m, name, req, st.Home); err == nil {
					st.PromptSent = true
					_ = writeState(req.StageDir, st)
				}
			}
		}
		if screen, err := m.Capture(ctx, name, 0); err == nil && stillView(prof, screen) != lastScreen {
			lastScreen, lastChange = stillView(prof, screen), a.now()
			if silent {
				silent = false
				if n, ok := board.Get(stage); ok && n.Kind == runner.SeatSilent {
					board.Clear(stage)
				}
			}
			if blockedNow == "" {
				if n, ok := board.Get(stage); ok && n.Kind == runner.SeatBlocked {
					board.Clear(stage)
				}
			}
			if req.OnEvent != nil {
				req.OnEvent(runner.Event{Type: "seat.screen"})
			}
		}
		if req.Budget > 0 && !silent && a.now().Sub(lastChange) >= req.Budget {
			silent = true
			if _, ok := board.Get(stage); !ok {
				board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatSilent,
					Message: fmt.Sprintf("The seat has shown nothing new for %s; attach with `%s`", req.Budget.Round(time.Second), attach),
					Since:   a.now(), Session: name, Attach: attach})
			}
		}
		if threshold := a.idleThreshold(prof, req); threshold > 0 {
			if _, ok := board.Get(stage); !ok && a.now().Sub(lastChange) >= threshold {
				board.Set(runner.SeatNotice{Stage: stage, Kind: runner.SeatBlocked,
					Message: fmt.Sprintf("The seat has shown no screen or report change for %s; attach with `%s`", threshold.Round(time.Second), attach),
					Since:   a.now(), Session: name, Attach: attach})
			}
		}
		select {
		case <-ctx.Done():
			return stopped(ctx, m, name)
		case <-time.After(a.poll()):
		}
	}
}

// readReport reads RESULT.json; ok is false when there is none yet.
func readReport(home string) (seatkit.Report, bool, error) {
	b, err := os.ReadFile(filepath.Join(home, ResultFile))
	if err != nil {
		return seatkit.Report{}, false, nil
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return seatkit.Report{}, false, nil // being written
	}
	r, err := seatkit.ParseReport(b)
	if err != nil {
		return r, false, err
	}
	return r, true, nil
}

// Answer types the owner's answer into the seat's session and closes its open question.
func (a *Adapter) Answer(ctx context.Context, stage int64, stageDir, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("seat: the answer is empty")
	}
	if isQueue(stageDir) {
		return a.answerQueue(ctx, stage, stageDir, text)
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return err
	}
	name, err := a.SessionFor(ctx, stage)
	if err != nil {
		return err
	}
	st, _ := readState(stageDir)
	prof, perr := a.profile(ctx, st.Profile)
	if perr != nil {
		prof = Freebuff()
	}
	if screen, err := m.Capture(ctx, name, 200); err == nil {
		if h := halted(prof, screen); h != "" {
			return fmt.Errorf("seat: the program shows %q; answer it yourself with `%s`, agentflow types nothing there", h, m.AttachCommand(name))
		}
	}
	if err := m.SendText(ctx, name, oneLine(text)); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	if err := m.SendKeys(ctx, name, prof.SubmitKeys...); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(HomeDir(stageDir), "QUESTION.open"))
	if a.Board != nil {
		if n, ok := a.Board.Get(stage); ok && n.Kind == runner.SeatQuestion {
			a.Board.Clear(stage)
		}
	}
	return nil
}

// Sessions lists this instance's live seat sessions by stage.
func (a *Adapter) Sessions(ctx context.Context) (map[int64]string, error) {
	m, err := a.Mux(ctx)
	if err != nil {
		return nil, err
	}
	names, err := m.List(ctx, SessionPrefix)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, n := range names {
		id, ok := StageOf(n)
		if !ok {
			continue
		}
		if inst, err := m.Tag(ctx, n, tagInstance); err != nil || inst != a.Instance {
			continue
		}
		if tag, _ := m.Tag(ctx, n, tagStage); tag != strconv.FormatInt(id, 10) {
			continue
		}
		out[id] = n
	}
	return out, nil
}

// SessionFor finds the stage's live session.
func (a *Adapter) SessionFor(ctx context.Context, stage int64) (string, error) {
	all, err := a.Sessions(ctx)
	if err != nil {
		return "", err
	}
	n, ok := all[stage]
	if !ok {
		return "", mux.ErrNoSession
	}
	return n, nil
}

// Attach is the command that opens the stage's session, or "" with none.
func (a *Adapter) Attach(ctx context.Context, stage int64, stageDir string) string {
	if q, ok := readQueueState(stageDir); ok {
		return "tmux attach -t " + q.Session
	}
	n, err := a.SessionFor(ctx, stage)
	if err != nil {
		return ""
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return ""
	}
	return m.AttachCommand(n)
}

// Alive says the stage has a live session of this instance.
func (a *Adapter) Alive(ctx context.Context, stage int64, stageDir string) bool {
	if q, ok := readQueueState(stageDir); ok {
		return !q.Cancelled // the task waits in the queue file even while the session is down
	}
	_, err := a.SessionFor(ctx, stage)
	return err == nil
}

// Kill ends the stage's session; the running call then returns as cancelled. A queue seat's
// session is never killed: its task leaves the queue file instead.
func (a *Adapter) Kill(ctx context.Context, stage int64, stageDir string) error {
	if isQueue(stageDir) {
		a.stopCancelled(ctx, stage, stageDir)
		return a.cancelQueue(stage, stageDir)
	}
	n, err := a.SessionFor(ctx, stage)
	if errors.Is(err, mux.ErrNoSession) {
		return nil
	}
	if err != nil {
		return err
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return err
	}
	if a.Board != nil {
		a.Board.Clear(stage)
	}
	return m.Kill(ctx, n)
}

// Sweep kills this instance's sessions whose stage is no longer open and returns their names.
func (a *Adapter) Sweep(ctx context.Context, open func(stage int64) bool) ([]string, error) {
	all, err := a.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	m, err := a.Mux(ctx)
	if err != nil {
		return nil, err
	}
	var killed []string
	for id, n := range all {
		if open(id) {
			continue
		}
		dir, _ := m.Tag(ctx, n, tagStageDir)
		if err := m.Kill(ctx, n); err == nil {
			killed = append(killed, n)
			if st, ok := readState(dir); ok && dir != "" {
				a.forgetLogin(ctx, st, HomeDir(dir))
			}
			if a.Board != nil {
				a.Board.Clear(id)
			}
		}
	}
	return killed, nil
}

// underHome resolves "~/x" or "x" (relative to the home directory) to an absolute path under
// the server user's home, refusing anything outside it.
func underHome(p string) (string, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	src := p
	if strings.HasPrefix(p, "~/") {
		src = filepath.Join(userHome, p[2:])
	} else if !filepath.IsAbs(p) {
		src = filepath.Join(userHome, p)
	}
	src = filepath.Clean(src)
	rel, err := filepath.Rel(userHome, src)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("%s is not under the home directory", p)
	}
	return src, nil
}

// configDirs is the profile's config directory on the host and in the stage home.
func configDirs(prof Profile, stageHome string) (host, stage string, err error) {
	host, err = underHome(prof.ConfigDir)
	if err != nil {
		return "", "", err
	}
	userHome, _ := os.UserHomeDir()
	rel, _ := filepath.Rel(userHome, host)
	return host, filepath.Join(stageHome, rel), nil
}

// installConfig gives the stage home the program's config directory: a private copy of the
// login files and links to the large read-only ones. It returns the linked files' host paths,
// which the sandbox lets the program read. Nothing is logged.
func installConfig(prof Profile, stageHome string) ([]string, error) {
	if prof.ConfigDir == "" {
		return nil, nil
	}
	host, stage, err := configDirs(prof, stageHome)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return nil, err
	}
	for _, f := range prof.CopyFiles {
		if f != filepath.Base(f) {
			return nil, fmt.Errorf("copy file %q must be a plain name in %s", f, prof.ConfigDir)
		}
		b, err := os.ReadFile(filepath.Join(host, f))
		if err != nil {
			return nil, fmt.Errorf("the seat's login file %s in %s cannot be read: %w", f, prof.ConfigDir, errors.Unwrap(err))
		}
		if err := os.WriteFile(filepath.Join(stage, f), b, 0o600); err != nil {
			return nil, err
		}
	}
	var read []string
	for _, f := range prof.LinkFiles {
		rel, err := linkFileRel(f, prof.ConfigDir)
		if err != nil {
			return nil, err
		}
		src := filepath.Join(host, rel)
		if _, err := os.Stat(src); err != nil {
			continue // an optional tool the program may not have installed
		}
		dst := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		_ = os.Remove(dst)
		if err := os.Symlink(src, dst); err != nil {
			return nil, err
		}
		read = append(read, src)
	}
	return read, nil
}

// linkFileRel checks a LinkFiles entry and returns it relative to ConfigDir: a plain name
// or a relative path that stays inside ConfigDir (such as "bin/grok").
func linkFileRel(f, configDir string) (string, error) {
	rel := filepath.Clean(f)
	if rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("link file %q must stay inside %s", f, configDir)
	}
	return rel, nil
}

// removeLogin deletes the stage's copy of the login files once the stage is over.
func removeLogin(prof Profile, stageHome string) {
	if prof.ConfigDir == "" {
		return
	}
	if _, stage, err := configDirs(prof, stageHome); err == nil {
		for _, f := range prof.CopyFiles {
			_ = os.Remove(filepath.Join(stage, filepath.Base(f)))
		}
	}
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// resultSchema is the RESULT.json shape a seat must write for the stage's role.
func resultSchema(role string) string {
	switch role {
	case "reviewer":
		return `{"status":"done","verdict":"pass|repair","summary":"...","issues":[],"repair_prompt":"..."}`
	case "worker", "cleanup":
		return `{"status":"done","summary":"...","files_changed":["..."],"learnings":[]}`
	default:
		return `{"status":"done","output":{...}}`
	}
}

// forgetLogin removes the stage's copy of the seat's login.
func (a *Adapter) forgetLogin(ctx context.Context, st state, home string) {
	if prof, err := a.profile(context.WithoutCancel(ctx), st.Profile); err == nil {
		removeLogin(prof, home)
	}
}

// stopped ends a call whose context is done: as cancelled when the session was killed (a
// cancel kills it first), as detached when it lives on (a restart): the next process adopts it.
func stopped(ctx context.Context, m mux.Multiplexer, name string) (runner.Result, error) {
	if ok, err := m.Has(context.WithoutCancel(ctx), name); err == nil && !ok {
		return runner.Result{Incomplete: true}, ctx.Err()
	}
	return runner.Result{Incomplete: true}, &runner.Error{Class: runner.ErrDetached, Msg: "seat " + name + " keeps running", Cause: ctx.Err()}
}
