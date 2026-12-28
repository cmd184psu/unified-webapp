package verify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// DefaultTimeout bounds one feedback command when FeedbackConfig.Timeout is
// unset. The engine passes the verify_timeout limit.
const DefaultTimeout = 10 * time.Minute

// maxOutputBytes bounds the output kept per command (head and tail halves). The
// rest is drained and counted so a chatty command can never exhaust memory or block on a pipe.
const maxOutputBytes = 256 << 10

// Argv is one feedback command as a fixed argument vector. It is never joined
// into a string and never reaches a shell.
type Argv []string

func (a Argv) String() string { return strings.Join(a, " ") }

// ParseArgv turns a stored project feedback command into an Argv by splitting
// on whitespace. One pair of matching single or double quotes around an
// argument is removed; there is no other quoting and no expansion: what is
// stored is what runs, so an operator needing a quoted argument with spaces
// wraps it in a script.
func ParseArgv(s string) (Argv, error) {
	f := strings.Fields(s)
	if len(f) == 0 {
		return nil, errors.New("verify: empty feedback command")
	}
	for i, arg := range f {
		f[i] = feedbackUnquote(arg)
	}
	return Argv(f), nil
}

// feedbackUnquote removes one pair of matching single or double quotes around
// an argument, or around its value after '=', so a stored -run='^(...)$'
// reaches go test as -run=^(...)$.
func feedbackUnquote(arg string) string {
	if u, ok := feedbackTrimQuotePair(arg); ok {
		return u
	}
	if key, value, ok := strings.Cut(arg, "="); ok {
		if u, ok := feedbackTrimQuotePair(value); ok {
			return key + "=" + u
		}
	}
	return arg
}

// feedbackTrimQuotePair removes matching surrounding quotes from s.
func feedbackTrimQuotePair(s string) (string, bool) {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1], true
	}
	return s, false
}

// FeedbackConfig describes where and how feedback commands run. Spec carries
// the worktree, trusted git dirs, stage home and any Go module cache binds or
// environment (for example GOPROXY=off); its Argv is replaced per command and
// the worktree is bound read-only unless WritableWorktree is set, because a
// feedback command has no business writing to the tree it verifies. Caches go
// to Spec.StageHome.
type FeedbackConfig struct {
	Spec sandbox.Spec
	// WritableWorktree binds the worktree read-write. Only verify_in_copy sets
	// it: the commands then run in a throwaway copy, because a toolchain such
	// as .NET writes build output next to the sources (AF-6).
	WritableWorktree bool
	Timeout          time.Duration
	// Room, when set, is waited for before the commands start.
	Room Room
	// Track, when set, is called with a started command's process-group id and argv. The func it returns is called
	// when the command ends. It lets the engine watch the command's memory (1.1).
	Track TrackFunc
}

// TrackFunc registers one started feedback command for the memory watch. The returned func unregisters it.
type TrackFunc func(pid int, argv Argv) (untrack func())

// Room limits how many checks run at once on a computer. Enter waits for a place; the context it returns ends when
// the check has to give its place back, and then it is repeated.
type Room interface {
	Enter(ctx context.Context) (context.Context, error)
	Leave()
}

// CommandResult is the outcome of one feedback command. Output is the first
// maxOutputBytes of the combined stdout and stderr.
type CommandResult struct {
	Argv      Argv      `json:"argv"`
	ExitCode  int       `json:"exit_code"`
	TimedOut  bool      `json:"timed_out"`
	Output    string    `json:"output"`
	Truncated bool      `json:"truncated"`
	Failures  []Failure `json:"failures"`
	// Unsteady are failures that did not come back when the check ran again.
	Unsteady []Failure `json:"unsteady,omitempty"`
	// Node is the other node that ran the command, empty for this one.
	Node  string `json:"node,omitempty"`
	again bool   // it ran again and passed
}

// Failed reports whether the command did not succeed.
func (r CommandResult) Failed() bool { return r.TimedOut || r.ExitCode != 0 }

// RunFeedback runs every command in the sandbox concurrently, each under its
// own timeout, and returns the results in input order with failure signatures
// filled. A command that exits non-zero is a result, not an error; an error
// means a command could not be run at all or ctx was cancelled.
func RunFeedback(ctx context.Context, cfg FeedbackConfig, cmds []Argv) ([]CommandResult, error) {
	if cfg.Room == nil {
		return runFeedback(ctx, cfg, cmds)
	}
	for {
		inRoom, err := cfg.Room.Enter(ctx)
		if err != nil {
			return nil, err
		}
		results, err := runFeedback(inRoom, cfg, cmds)
		cause := context.Cause(inRoom)
		hadToLeave := cause != nil && ctx.Err() == nil
		cfg.Room.Leave()
		if !hadToLeave || err == nil {
			return results, err
		}
		// A plain cancellation of the room context means the check only gave
		// its place back and runs again. A cause is a stop, so its message must
		// reach the caller and the check must not repeat.
		if !errors.Is(cause, context.Canceled) {
			return nil, cause
		}
	}
}

// runFeedback runs the commands once.
func runFeedback(ctx context.Context, cfg FeedbackConfig, cmds []Argv) ([]CommandResult, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	module := modulePath(cfg.Spec.Worktree)
	results := make([]CommandResult, len(cmds))
	errs := make([]error, len(cmds))
	var wg sync.WaitGroup
	for i, argv := range cmds {
		wg.Add(1)
		spec := cfg.Spec
		if spec.Docker != nil {
			// The commands run at once, each in its own container: one name each (AF-12).
			d := *spec.Docker
			d.Name = fmt.Sprintf("%s-c%d", d.Name, i)
			spec.Docker = &d
		}
		go func() {
			defer wg.Done()
			results[i], errs[i] = runOne(ctx, spec, argv, timeout, cfg.WritableWorktree, cfg.Track)
			if errs[i] == nil {
				results[i].Failures = fingerprint(results[i], module)
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	for i, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("verify: feedback command %q: %w", cmds[i], err)
		}
	}
	// A host sandbox can start its launcher yet fail before the payload runs.
	// Establish that this same sandbox can execute a known-successful command
	// before treating any failing feedback as evidence about the project.
	if cfg.Spec.Docker == nil {
		for _, result := range results {
			if !result.Failed() {
				continue
			}
			probe, err := runOne(ctx, cfg.Spec, Argv{"/usr/bin/true"}, min(timeout, 5*time.Second), cfg.WritableWorktree, nil)
			if ctx.Err() != nil {
				return nil, context.Cause(ctx)
			}
			if err != nil {
				return nil, fmt.Errorf("verify: host sandbox readiness: %w", err)
			}
			if probe.Failed() {
				return nil, fmt.Errorf("verify: host sandbox could not execute readiness check (exit %d, timeout %t)", probe.ExitCode, probe.TimedOut)
			}
			break
		}
	}
	return results, nil
}

func runOne(ctx context.Context, spec sandbox.Spec, argv Argv, timeout time.Duration, writable bool, track TrackFunc) (CommandResult, error) {
	res := CommandResult{Argv: argv}
	if len(argv) == 0 {
		return res, errors.New("empty command")
	}
	spec.Argv = argv
	spec.ReadOnlyWorktree = !writable
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := sandbox.Command(cctx, spec)
	if err != nil {
		return res, err
	}
	out := &limitedBuffer{max: maxOutputBytes}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return res, err
	}
	if track != nil {
		defer track(cmd.Process.Pid, argv)()
	}
	err = cmd.Wait()
	sandbox.EndLeftovers(cmd)
	res.Output, res.Truncated = out.String(), out.truncated
	var exit *exec.ExitError
	switch {
	case err == nil:
	case cctx.Err() != nil && ctx.Err() == nil:
		res.TimedOut = true
		res.ExitCode = -1
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
		// 126 and 127 mean the command never started (not found, not
		// executable); docker's 125 means the CLI or runtime refused it. A
		// verifier that recorded that as an ordinary failure would make the
		// baseline hold the broken command and every later run pass silently
		// (the 11-19 bridge bug). Compare must never see these as results.
		if startFailure(res.ExitCode, spec.Docker != nil) {
			return res, fmt.Errorf("command could not start (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Output))
		}
	default:
		return res, err
	}
	// A command given a read-only tree that fails for that reason does not
	// fault the task: the project needs verify_in_copy or another command.
	if !writable && res.Failed() && strings.Contains(res.Output, readOnlyFilesystem) {
		return res, fmt.Errorf("%w: the worktree is read-only (%s); set verify_in_copy for the project, or change the command", ErrFeedbackEnvironment, readOnlyFilesystem)
	}
	return res, nil
}

// readOnlyFilesystem is the system's message when a write to a read-only
// mount is refused.
const readOnlyFilesystem = "Read-only file system"

// startFailure reports whether a command's exit status means it never ran: 126
// (not executable), 127 (not found) or, in a container, 125 (the docker CLI or
// runtime refused it). Such a result must never reach Compare, or the broken
// command would be recorded in the baseline and every later run would pass
// silently.
func startFailure(code int, docker bool) bool {
	return code == 126 || code == 127 || (docker && code == 125)
}

// limitedBuffer keeps the first and last max/2 bytes written and counts the
// rest. go test prints its FAIL summary at the end, so the tail matters as
// much as the head.
type limitedBuffer struct {
	mu        sync.Mutex
	head      []byte
	tail      []byte
	max       int
	dropped   int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	half := b.max / 2
	if room := half - len(b.head); room > 0 {
		k := min(room, len(p))
		b.head = append(b.head, p[:k]...)
		p = p[k:]
	}
	if len(p) > 0 {
		b.tail = append(b.tail, p...)
		if over := len(b.tail) - half; over > 0 {
			b.dropped += over
			b.truncated = true
			b.tail = append(b.tail[:0], b.tail[over:]...)
		}
	}
	return n, nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped == 0 {
		return string(b.head) + string(b.tail)
	}
	return fmt.Sprintf("%s\n[... %d bytes elided ...]\n%s", b.head, b.dropped, b.tail)
}

// modulePath returns the module path declared by root/go.mod, or "".
func modulePath(root string) string {
	b, err := readRegular(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`)
		}
	}
	return ""
}

// readRegular reads a small regular file.
func readRegular(p string) ([]byte, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return nil, errors.New("not a small regular file")
	}
	return os.ReadFile(p)
}
