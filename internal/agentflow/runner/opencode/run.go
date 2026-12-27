package opencode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// CommandFactory builds the process for one run. argv[0] is the opencode
// binary, env the child environment (KEY=VALUE). The production factory is
// SandboxCommand; a nil Adapter.Command runs argv directly in req.Workdir.
type CommandFactory func(ctx context.Context, req runner.Request, argv, env []string) (*exec.Cmd, error)

// Engine tracks the runner's own process for the memory limit. The engine
// cannot import this adapter, so the composition root sets it.
type Engine interface {
	TrackCommand(runner.TrackedCommand)
	UntrackCommand(pid int)
}

// Adapter is the opencode runner.Runner.
type Adapter struct {
	// Engine, when set, watches each running command for memory use.
	Engine Engine
	// Path is the opencode binary: an absolute path or a name on PATH (OC1).
	// It must be the real binary, not a HOME-relative shim (spike findings).
	Path string
	// PathFunc, when set, is asked for the binary on every run and every
	// version probe and replaces Path, so a changed setting applies to the
	// next stage without rebuilding the adapter.
	PathFunc func() string
	// KiloPath, when set, is asked for the Kilo binary on every Kilo run. Nil
	// falls back to "kilo" on PATH.
	KiloPath func() string
	// Command builds the process; nil runs it directly without a sandbox.
	Command CommandFactory
	// ParentEnv is where PATH, LANG and key variables are taken from; nil means
	// os.Environ.
	ParentEnv []string
	// KeyEnvs names the AGENTFLOW_KEY_* variables to forward from ParentEnv.
	KeyEnvs []string

	backgroundGrace time.Duration // zero uses the normal post-answer drain window
}

var _ runner.Runner = (*Adapter)(nil)

// Unstructured stderr may contain prompts or command output. Only a complete
// standalone startup diagnostic identifies the provider without an error event.
var startupCredentialError = regexp.MustCompile(`(?i)^(?:ProviderAuthError: (?:HTTP )?401 unauthorized|(?:Error: )?(?:(?:HTTP )?401 unauthorized: )?(?:incorrect api key provided|invalid (?:api key|x-api-key|credentials)|api key (?:is )?(?:invalid|rejected|expired))(?:[.:] ?[a-z0-9_.*+/=-]+)?[.]?)$`)

const stderrTail = 4 << 10

func (a *Adapter) path() (string, error) {
	return a.resolvePath(a.Path, a.PathFunc)
}

// pathFor resolves the binary for one request. A backend's cli_path wins; a
// Kilo backend otherwise looks for kilo, and every other backend keeps the
// adapter-wide opencode path (the opencode_path setting).
func (a *Adapter) pathFor(b runner.Backend) (string, error) {
	if b.CLIPath != "" {
		return a.resolvePath(b.CLIPath, nil)
	}
	if b.APIType == KiloAPIType {
		p := "kilo"
		if a.KiloPath != nil {
			p = a.KiloPath()
		}
		return a.resolvePath(p, nil)
	}
	return a.path()
}

// resolvePath looks p up on PATH, after asking fn when p is empty.
func (a *Adapter) resolvePath(p string, fn func() string) (string, error) {
	if p == "" && fn != nil {
		p = fn()
	}
	if p == "" {
		p = "opencode"
	}
	resolved, err := exec.LookPath(p)
	if err != nil {
		return "", fmt.Errorf("opencode: binary not found: %w", err)
	}
	return resolved, nil
}

func (a *Adapter) parentEnv() []string {
	if a.ParentEnv != nil {
		return a.ParentEnv
	}
	return os.Environ()
}

func (a *Adapter) versionEnv() []string {
	var env []string
	for _, kv := range a.parentEnv() {
		if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "LANG=") {
			env = append(env, kv)
		}
	}
	return env
}

// Argv returns the opencode command line for req. The prompt is never part of
// it (OC2, S1): it goes on stdin, and no message argument is passed.
//
// --pure ("run without external plugins") is passed unless the project opted
// into plugins (OA3): with it opencode would ignore the pinned plugins in the
// generated config. Without it only those load, because the stage's config
// dirs are private (a fresh HOME and XDG_CONFIG_HOME) and project config is
// disabled, so nothing else can add a plugin.
func Argv(path string, req runner.Request) []string {
	return ArgvFor(path, req, 1)
}

// ArgvFor is Argv for an opencode of the given major version. opencode 2.x
// dropped --pure (OPENCODE_PURE=1 in the stage environment still keeps external
// plugins out) and by default hands the run to a background service outside the
// sandbox; --standalone keeps the server inside the stage.
func ArgvFor(path string, req runner.Request, major int) []string {
	argv := []string{path, "run"}
	kilo := req.Backend.APIType == KiloAPIType
	if kilo {
		// Kilo is an opencode fork but has no --standalone: its run command
		// owns the process, and --pure is the only flag it shares with 1.x.
		if len(req.Plugins) == 0 {
			argv = append(argv, "--pure")
		}
	} else if major >= 2 {
		argv = append(argv, "--standalone")
	} else if len(req.Plugins) == 0 {
		argv = append(argv, "--pure")
	}
	argv = append(argv, "--format", "json", "--auto")
	if !kilo {
		// Kilo keeps its own agents; the role prompt is in the prompt file.
		argv = append(argv, "--agent", AgentName(req.Role))
	}
	argv = append(argv, "--model", RefFor(req.Backend, req.Model))
	if req.SessionID != "" {
		argv = append(argv, "--session", req.SessionID)
	}
	return argv
}

// majorVersion returns the major version of the opencode binary at path,
// probed once per path; 1 when it cannot be read.
func (a *Adapter) majorVersion(ctx context.Context, path string) int {
	majorMu.Lock()
	defer majorMu.Unlock()
	if m, ok := majorByPath[path]; ok {
		return m
	}
	m := 1
	if v, err := a.Version(ctx); err == nil {
		if n, err := strconv.Atoi(strings.SplitN(v, ".", 2)[0]); err == nil {
			m = n
		}
	}
	majorByPath[path] = m
	return m
}

var (
	majorMu     sync.Mutex
	majorByPath = map[string]int{}
)

// childEnv is the isolated environment of req's child process. A project that
// opted into plugins also loses the OPENCODE_PURE backup of --pure (see Argv).
func childEnv(req runner.Request, parent, keyEnvs []string) []string {
	env := IsolationEnv(req.StageDir, parent, keyEnvs)
	if len(req.Plugins) > 0 {
		env = slices.DeleteFunc(env, func(kv string) bool { return kv == "OPENCODE_PURE=1" })
	}
	return append(env, req.Env...)
}

// Run executes one model call. It reads req.PromptPath onto the child's stdin,
// appends the raw events to <StageDir>/events.jsonl, streams parsed events to
// req.OnEvent and classifies failures into *runner.Error (S5).
func (a *Adapter) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	var res runner.Result
	if req.PromptPath == "" || req.StageDir == "" || req.Workdir == "" || req.Role == "" {
		return res, errors.New("opencode: Role, Workdir, StageDir and PromptPath are required")
	}
	path, err := a.pathFor(req.Backend)
	if err != nil {
		// These backends run through a local CLI and have no host to probe.
		// An unavailable executable rests the backend until the next cooldown check.
		if req.Backend.Host == "" && (req.Backend.APIType == KiloAPIType || req.Backend.APIType == BuiltinProvider) {
			res.ErrClass = runner.ErrUnreachable
			return res, &runner.Error{Class: res.ErrClass, Msg: err.Error(), Cause: err}
		}
		return res, &runner.Error{Class: runner.ErrCrash, Msg: err.Error(), Cause: err}
	}
	prompt, err := os.Open(req.PromptPath)
	if err != nil {
		return res, fmt.Errorf("opencode: open prompt: %w", err)
	}
	defer prompt.Close()
	if err := os.MkdirAll(HomeDir(req.StageDir), 0o755); err != nil {
		return res, fmt.Errorf("opencode: stage home: %w", err)
	}
	events, err := os.OpenFile(filepath.Join(req.StageDir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return res, fmt.Errorf("opencode: events log: %w", err)
	}
	defer events.Close()

	argv := ArgvFor(path, req, a.majorVersion(ctx, path))
	env := childEnv(req, a.parentEnv(), a.KeyEnvs)
	runCtx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)
	var cmd *exec.Cmd
	if a.Command != nil {
		cmd, err = a.Command(runCtx, req, argv, env)
		if err != nil {
			if req.Backend.APIType == KiloAPIType && req.Backend.Host == "" && errors.Is(err, errKiloLoginUnavailable) {
				res.ErrClass = runner.ErrUnreachable
				return res, &runner.Error{Class: res.ErrClass, Msg: err.Error(), Cause: err}
			}
			return res, fmt.Errorf("opencode: build command: %w", err)
		}
	} else {
		cmd = exec.CommandContext(runCtx, argv[0], argv[1:]...)
		// Only direct commands create a group here. A supplied factory owns
		// its cancellation (including named-container cleanup).
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
				return err
			}
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if err == syscall.ESRCH {
				return os.ErrProcessDone
			}
			return err
		}
		cmd.Dir = req.Workdir
		cmd.Env = env
	}
	// Always set stdin explicitly: an inherited open pipe hangs opencode (S1).
	cmd.Stdin = prompt
	tail := &tailBuffer{max: stderrTail}
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = 5 * time.Second
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return res, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stdout.Close()
		return res, err
	}
	// Invoke factory cleanup once even if cancellation races pipe closure and
	// Wait. In particular, reap a leader holding a group only after sending
	// cancellation to its own group.
	if cmd.Cancel != nil {
		cmd.Cancel = sync.OnceValue(cmd.Cancel)
	}
	if err := cmd.Start(); err != nil {
		// A deadline or cancel that lands before the process starts fails Start
		// with the context error; report it like the post-wait classification.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			res.ErrClass = runner.ErrTimeout
			return res, &runner.Error{Class: runner.ErrTimeout, Msg: "deadline exceeded", Cause: ctx.Err()}
		}
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		return res, &runner.Error{Class: runner.ErrCrash, Msg: "start: " + err.Error(), Cause: err}
	}
	// Track only the process this run started; commands AF did not start are
	// never tracked.
	if a.Engine != nil {
		pid := cmd.Process.Pid
		a.Engine.TrackCommand(runner.TrackedCommand{
			PID:     pid,
			Kind:    "runner",
			Project: req.Job.Project,
			Task:    req.Job.Task,
			Role:    req.Role,
			Command: strings.Join(argv, " "),
			Started: time.Now(),
			Cancel:  cancelRun,
		})
		defer a.Engine.UntrackCommand(pid)
	}
	var keys []string
	for _, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		if ok && strings.HasPrefix(name, "AGENTFLOW_KEY_") && value != "" {
			keys = append(keys, value)
		}
	}
	// A descendant can inherit either pipe. Stop local reads independently
	// of the factory's process/container cancellation and join both readers.
	readersDone := make(chan struct{})
	closed := make(chan struct{})
	stopClose := context.AfterFunc(runCtx, func() {
		if cmd.Cancel != nil {
			_ = cmd.Cancel()
		} else {
			_ = cmd.Process.Kill()
		}
		if a.Command != nil && cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid && cmd.SysProcAttr.Pgid == 0 {
			// The sandbox factory first sends TERM and escalates its own group
			// after a grace period. Keep a pipe-holding child observable until
			// that cleanup completes, even if the group leader already exited.
			timer := time.NewTimer(cmd.WaitDelay)
			select {
			case <-readersDone:
			case <-timer.C:
			}
			timer.Stop()
		}
		stdout.Close()
		stderr.Close()
		close(closed)
	})
	stderrDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(tail, stderr)
		close(stderrDone)
	}()
	drain := newBackgroundDrain(a.backgroundGrace, cancelRun)
	out, parseErr := parseStream(stdout, events, func(event runner.Event) {
		if req.Backend.APIType != KiloAPIType {
			drain.observe(event)
		}
		if req.OnEvent != nil {
			req.OnEvent(event)
		}
	}, keys...)
	if parseErr != nil {
		cancelRun(parseErr)
	}
	<-stderrDone
	close(readersDone)
	waitErr := cmd.Wait()
	drain.stop()
	if !stopClose() {
		<-closed
	}

	res = runner.Result{Final: out.final, Events: out.events, Usage: out.usagePtr(), SessionID: out.sessionID}
	fail := func(class runner.ErrClass, msg string, cause error) (runner.Result, error) {
		res.ErrClass = class
		return res, &runner.Error{Class: class, Msg: msg, Cause: cause}
	}
	stop := stopCause(runCtx)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fail(runner.ErrTimeout, "deadline exceeded", ctx.Err())
	case ctx.Err() != nil:
		return res, ctx.Err()
	case errors.Is(context.Cause(runCtx), errBackgroundDrain):
		cause := context.Cause(runCtx)
		return fail(runner.ErrTimeout, cause.Error(), cause)
	case stop != nil && !errors.Is(stop, parseErr):
		// The memory limit stopped the run: return its cause so the
		// MemoryStopped message reaches the caller.
		return res, stop
	case parseErr != nil:
		return fail(runner.ErrCrash, "read events: "+parseErr.Error(), parseErr)
	case out.hasError:
		return fail(out.errClass, out.errMessage, waitErr)
	case waitErr != nil && len(out.events) == 0 && !tail.truncated && startupCredentialError.MatchString(strings.TrimSpace(tail.String())):
		return fail(runner.ErrCredentialRejected, "backend credential rejected", nil)
	case waitErr != nil:
		detail := tail.String()
		// Truncation can discard the diagnostic prefix and leave only a
		// partial credential from the provider's configuration.
		if tail.truncated || credentialDiagnostic.MatchString(detail) || containsCredential(detail, keys) {
			detail = "provider diagnostic redacted"
		}
		return fail(runner.ErrCrash, exitMsg(waitErr, detail), waitErr)
	case out.lastReason == "length":
		// The last step stopped because the context window was full: the model
		// was cut off mid-task, so whatever it said last is not an answer.
		res.ErrClass = runner.ErrContext
		return res, &runner.Error{Class: runner.ErrContext, Tokens: out.lastTotal,
			Msg: fmt.Sprintf("the context window filled up at %d tokens (finish reason length): raise the host's context length", out.lastTotal)}
	case len(out.events) == 0:
		// Exit 0 with no event at all: the model never answered (S5).
		return fail(runner.ErrTimeout, "no events received", nil)
	case out.final == "":
		// Nothing failed but there is no answer, e.g. an ask permission was
		// rejected and the loop stopped with reason tool-calls (S2, S5).
		res.Incomplete = true
	}
	return res, nil
}

// stopCause is the cause a cancellation other than the parent context and the
// background drain gave the run, or nil when the run was not stopped.
func stopCause(runCtx context.Context) error {
	cause := context.Cause(runCtx)
	if cause == nil || errors.Is(cause, errBackgroundDrain) {
		return nil
	}
	return cause
}

func exitMsg(err error, stderr string) string {
	msg := err.Error()
	if s := strings.TrimSpace(stderr); s != "" {
		msg += ": " + s
	}
	return msg
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	truncated bool
	max       int
	buf       bytes.Buffer
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if over := t.buf.Len() - t.max; over > 0 {
		t.truncated = true
		t.buf.Next(over)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return t.buf.String() }

// GitDirs returns the main repository's .git directory and the task
// worktree's admin directory (<repo>/.git/worktrees/<id>) for a request.
type GitDirs func(req runner.Request) (repoGitDir, worktreeGitDir string, err error)

// sandboxBin is where the real opencode binary is mounted read-only inside the
// sandbox.
const sandboxBin = "/sandbox/bin/opencode"

// installSandboxConfig copies the stage's frozen config to where opencode finds
// it inside the sandbox: <stage>/home/.config/opencode, which the sandbox maps
// to $HOME/.config. opencode writes next to its config at start-up, so it
// cannot be bound read-only. The copy is refreshed on every run.
func installSandboxConfig(stageDir string) error {
	data, err := os.ReadFile(ConfigPath(stageDir))
	if err != nil {
		return fmt.Errorf("opencode: frozen stage config: %w", err)
	}
	dir := filepath.Join(HomeDir(stageDir), ".config", "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "opencode.json"), data, 0o644)
}

// DockerFor resolves the container a request's project runs in (AF-12), or nil
// for the host sandbox. The composition root owns it because only it can map a
// worktree to a project.
type DockerFor func(req runner.Request) (*sandbox.Docker, error)

// SandboxCommand returns the production CommandFactory: it runs opencode in a
// bwrap sandbox (B8) with the real binary bound read-only, the stage home bound
// as HOME (holding a copy of the frozen config) and the host network shared so
// the model backend is reachable. Only the worker role gets a writable
// worktree. With a docker project the same spec runs as a container; its image
// must carry the runner, named by Docker.Runner.
func SandboxCommand(gitDirs GitDirs, dockerFor DockerFor) CommandFactory {
	return func(ctx context.Context, req runner.Request, argv, env []string) (*exec.Cmd, error) {
		repo, wt, err := gitDirs(req)
		if err != nil {
			return nil, err
		}
		if req.Backend.APIType != KiloAPIType {
			if err := installSandboxConfig(req.StageDir); err != nil {
				return nil, err
			}
		}
		bin, rest := argv[0], argv[1:]
		sbEnv := map[string]string{}
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			// HOME, PATH and the XDG dirs are the sandbox's own; the stage
			// home is bound at the sandbox HOME.
			if k == "HOME" || k == "PATH" || strings.HasPrefix(k, "XDG_") {
				continue
			}
			sbEnv[k] = v
		}
		extraBinds := []sandbox.Bind{{Src: bin, Dst: sandboxBin}}
		if req.Backend.APIType == KiloAPIType {
			kiloBinds, kiloEnv, err := kiloDirs(req.StageDir)
			if err != nil {
				return nil, err
			}
			extraBinds = append(extraBinds, kiloBinds...)
			for k, v := range kiloEnv {
				sbEnv[k] = v
			}
		}
		spec := sandbox.Spec{
			Worktree:         req.Workdir,
			ReadOnlyWorktree: !writesWorktree(req.Role),
			RepoGitDir:       repo,
			WorktreeGitDir:   wt,
			StageHome:        HomeDir(req.StageDir),
			Net:              true,
			ExtraROBinds:     extraBinds,
			Env:              sbEnv,
			HideDirs:         req.Barred,
			ReadDirs:         req.Read,
			Argv:             append([]string{sandboxBin}, rest...),
		}
		if dockerFor != nil {
			d, err := dockerFor(req)
			if err != nil {
				return nil, err
			}
			if d != nil {
				spec.Docker = d
				if d.Runner != "" {
					// The image carries the runner; the host binary is not mounted.
					spec.ExtraROBinds = nil
					spec.Argv = append([]string{d.Runner}, rest...)
				}
			}
		}
		return sandbox.Command(ctx, spec)
	}
}
