// Package agentflow is the composition root of the agentflow module: it opens
// the database, wires the engine to its collaborators (git service, sandbox,
// opencode adapter) and serves the API and the static UI.
package agentflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/api"
	"cmd184psu/unified-webapp/internal/agentflow/botchat"
	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/dockervm"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/agy"
	"cmd184psu/unified-webapp/internal/agentflow/runner/botchatseat"
	"cmd184psu/unified-webapp/internal/agentflow/runner/claude"
	"cmd184psu/unified-webapp/internal/agentflow/runner/codex"
	"cmd184psu/unified-webapp/internal/agentflow/runner/grok"
	"cmd184psu/unified-webapp/internal/agentflow/runner/muse"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/openaiapi"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	issuetrackerdb "cmd184psu/unified-webapp/internal/issuetracker/db"
	issuetrackermodels "cmd184psu/unified-webapp/internal/issuetracker/models"
	issuetrackerstore "cmd184psu/unified-webapp/internal/issuetracker/store"
	"cmd184psu/unified-webapp/internal/platform/config"
	"cmd184psu/unified-webapp/internal/platform/static"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

// handler is the module's http.Handler. Close stops the engine and closes the
// database; the dispatcher calls it at shutdown, after the taskmaster engine
// has already been closed, so it must not depend on the host being alive.
type handler struct {
	http.Handler
	once sync.Once
	stop func() error
}

// Close implements io.Closer. It is safe to call more than once.
func (h *handler) Close() error {
	var err error
	h.once.Do(func() { err = h.stop() })
	return err
}

// Hooks lets the composition root mirror inbound peer keys into the platform
// auth config. SetPeerKey is called with a "sha256:<hex>" hash; DeletePeerKey
// removes the mirror after revoke or rotation.
type Hooks struct {
	SetPeerKey    func(peerName, hash string) error
	DeletePeerKey func(peerName string) error
}

// Build returns a ready-to-use http.Handler for the agentflow module. host is
// the shared taskmaster engine: agentflow registers its lanes on it and owns no
// worker loop of its own. The returned handler implements io.Closer.
func Build(cfg config.AgentflowConfig, host golane.Host) (http.Handler, error) {
	return buildWithHooks(cfg, host, nil, nil)
}

// BuildWithHooks is Build plus the platform-auth peer-key hooks.
func BuildWithHooks(cfg config.AgentflowConfig, host golane.Host, hooks *Hooks) (http.Handler, error) {
	return buildWithHooks(cfg, host, nil, hooks)
}

// buildWith is the test seam: a non-nil rn replaces the opencode adapter, so
// tests never start a real agent (TM6).
func buildWith(cfg config.AgentflowConfig, host golane.Host, rn runner.Runner) (http.Handler, error) {
	return buildWithHooks(cfg, host, rn, nil)
}

func buildWithHooks(cfg config.AgentflowConfig, host golane.Host, rn runner.Runner, hooks *Hooks) (http.Handler, error) {
	if host == nil {
		return nil, errors.New("agentflow: no taskmaster engine")
	}
	if cfg.DataDir == "" {
		return nil, errors.New("agentflow: data_dir is not set")
	}
	if len(cfg.UnconfinedVerificationProfiles) != 0 && strings.TrimSpace(cfg.UnconfinedVerificationOwner) == "" {
		return nil, errors.New("agentflow: unconfined verification profiles require an owner identity")
	}
	dataDir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("agentflow: data_dir %s: %w", cfg.DataDir, err)
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("agentflow: data_dir %s: %w", dataDir, err)
	}
	// Bound the data directory off from the host Go module: its own go.mod makes
	// the Go toolchain treat it as a separate module, and a .gitignore keeps
	// its contents out of project history. Created only when missing.
	if err := ensureDataDirModuleBoundary(dataDir); err != nil {
		return nil, fmt.Errorf("agentflow: data_dir %s: %w", dataDir, err)
	}
	st, err := store.Open(filepath.Join(dataDir, "agentflow.db"))
	if err != nil {
		return nil, fmt.Errorf("agentflow: %w", err)
	}
	git, err := gitsvc.New(dataDir)
	if err != nil {
		st.Close()
		return nil, fmt.Errorf("agentflow: %w", err)
	}
	// One relay speaks for agentflow on BotChat; the dispatcher, which hands stages to agents
	// through BotChat in dispatch mode, shares its rooms. In any other mode it passes calls through.
	relay := &botchat.Relay{Store: st}
	// A docker project needs a container runtime that is up only while work
	// runs: Colima on macOS, the native daemon on Linux (AF-12).
	containers := dockervm.New(dockervm.Config{
		Instance: seat.InstanceID(dataDir),
		Idle:     envDuration("AGENTFLOW_DOCKER_IDLE", dockervm.DefaultIdle),
		Logf:     func(format string, args ...any) { log.Printf(format, args...) },
		Attention: func(msg string) {
			log.Printf("ATTENTION: %s", msg)
		},
	})
	var dispatcher *botchat.Dispatcher
	var seatCtl engine.SeatControl
	var ss *seats
	if rn == nil {
		// Containers a previous process left (a crash, or a kill mid-stage) cannot be adopted:
		// remove this instance's before anything runs. Never starts the VM.
		if removed, _ := sandbox.DockerSweep(context.Background(), containers.Instance()); len(removed) > 0 {
			log.Printf("agentflow: removed %d leftover container(s): %s", len(removed), strings.Join(removed, ", "))
		}
		ss = newSeats(dataDir, git, st)
		seatCtl = ss
		// Inner is set once the engine exists, so the runner can track its commands with it.
		dispatcher = &botchat.Dispatcher{Store: st, Relay: relay}
		rn = dispatcher
	}
	// Wire an issue-tracker client so the cleanup path can post a summary and
	// move the linked issue to done (FR-9).
	var tracker engine.Tracker
	var trackerDB *sql.DB
	itDBPath := filepath.Join(filepath.Dir(dataDir), "issuetracker", "issues.db")
	if db, err := issuetrackerdb.Open(itDBPath); err == nil {
		trackerDB = db
		tracker = &issueTrackerClient{st: issuetrackerstore.New(db), db: db}
	}

	// The engine exists before the API, so the event hooks reach it through a
	// pointer set once the API is built (D3). A notice before then is dropped.
	var later laterAPI
	eng, err := engine.New(engine.Deps{
		Store:                          st,
		Host:                           host,
		Meter:                          computer.NewMeter(),
		Runner:                         rn,
		DataDir:                        dataDir,
		FreezeConfig:                   freezeConfig,
		KeyEnv:                         opencode.KeyEnv,
		Git:                            git,
		Sandbox:                        feedbackSandbox(),
		GoProxy:                        goProxy(),
		UnconfinedVerificationProfiles: cfg.UnconfinedVerificationProfiles,
		Seats:                          seatCtl,
		Tracker:                        tracker,
		Containers:                     containers,
		DockerProxy:                    os.Getenv("AGENTFLOW_DOCKER_PROXY"),
		MemoryPerCommand:               func() int { return memoryPerCommandGB(cfg.ConfigPath) },
		ProcessMemory:                  computer.ProcessTreeMemory,
		PublishRun:                     later.publishRun,
		Kick:                           later.notify,
		CheckAway:                      later.checkAway,
		SeatsElsewhere:                 later.seatsElsewhere,
		StepAway:                       later.stepAway,
		StopStep:                       later.stopStep,
		// Prompt, Verify and Merge stay nil: the engine's defaults already
		// delegate effort stages to EffortPrompt, append the worker context
		// and the reviewer's evidence, and run the built-in verify and merge
		// executors. Kick only adds the event stream notice to the engine's
		// own dispatcher wake-up.
	})
	if err != nil {
		st.Close()
		return nil, fmt.Errorf("agentflow: %w", err)
	}
	if dispatcher != nil {
		ss.term.Engine = eng
		dispatcher.Inner = newRunner(git, st, ss, containers, eng)
	}
	// Projects boot stopped (RC1): Start reconciles, lifts the lane hold and
	// runs the engine's one tick goroutine, but dispatches nothing until a
	// project is started through the API.
	if err := api.CloseHomesAfterLongStop(context.Background(), st, time.Now()); err != nil {
		st.Close()
		return nil, fmt.Errorf("agentflow: %w", err)
	}
	sandbox.EndHome(dataDir) // checks and commands of an earlier run, which nobody waits for any more
	if err := eng.Start(context.Background()); err != nil {
		eng.Close()
		st.Close()
		return nil, fmt.Errorf("agentflow: start engine: %w", err)
	}

	coordSvc := newCoord(dataDir, ss, st)

	// Managed seats (D1-D7): adopt any that already exist on disk, then keep
	// their desired-running sessions alive in the background.
	seatBackoff := envDuration("AGENTFLOW_SEAT_BACKOFF", 100*time.Millisecond)
	seatMgr := &api.SeatManager{
		Store:     st,
		Mux:       seatMuxFactory(st),
		Backoff:   seatBackoff,
		Actor:     "system",
		SyncLanes: eng.SyncLanes,
		DataDir:   dataDir,
		QueueDir:  filepath.Join(dataDir, "seat-queues"),
		// Wire the outbound peer key reader so the duplicate-account guard can
		// query paired peers in production (R8). Mirrors api.readPeerKey.
		PeerKeyFunc: func(name string) (string, error) {
			b, err := os.ReadFile(filepath.Join(dataDir, "peers", filepath.Base(name)+".key"))
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(string(b)), nil
		},
	}
	_ = seatMgr.AdoptExisting(context.Background(), "local")

	mux := http.NewServeMux()
	a := api.New(api.Deps{
		Coord:                       coordSvc,
		Store:                       st,
		Engine:                      eng,
		Git:                         git,
		Version:                     rn.Version,
		BuiltinModels:               builtinModels(rn),
		BuiltinModelsFor:            builtinModelsFor(rn),
		BuiltinModelsForPath:        builtinModelsForPath(rn),
		Terminate:                   terminateHook,
		SSEMaxSubscribers:           cfg.SSEMaxSubscribers,
		UnconfinedVerificationOwner: cfg.UnconfinedVerificationOwner,
		DataDir:                     dataDir,
		ConfigPath:                  cfg.ConfigPath,
		PeerKeySink:                 peerKeySink(hooks),
		PeerKeyDelete:               peerKeyDelete(hooks),
		SeatManager:                 seatMgr,
	})
	if ss != nil {
		if err := a.ProvisionGrokHomes(context.Background(), "local"); err != nil {
			eng.Close()
			if trackerDB != nil {
				trackerDB.Close()
			}
			st.Close()
			return nil, fmt.Errorf("agentflow: %w", err)
		}
		if err := a.AddModelSeats(context.Background()); err != nil {
			log.Printf("agentflow: the Beam and Solar seats of a home could not be made: %v", err)
		}
		ss.term.RestHome = a.RestGrokHome
		ss.term.ClearHomeRest = a.ClearGrokHomeRest
	}
	a.Register(mux)
	later.Store(a)
	a.ResumeAfterRestart(context.Background())
	mux.Handle("/", static.NewHandler(cfg.StaticDir))

	// Models listed before the tool-support check existed learn whether their host
	// says they support tool calls (H10); best effort, in the background.
	capCtx, stopCaps := context.WithCancel(context.Background())
	go a.RefreshCapabilities(capCtx)
	go containers.Run(capCtx)
	coordSvc.Start(capCtx)

	// What happens in agentflow is posted to BotChat when the botchat settings name a service
	// and a key file; with them empty the relay idles.
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		relay.Run(capCtx)
	}()
	// The owner hears "Agentflow needs attention" when the Projects page lists something new that needs them.
	notifyDone := make(chan struct{})
	go func() {
		defer close(notifyDone)
		needWatcher(a, st).Run(capCtx)
	}()
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		eng.WatchComputer(capCtx)
	}()
	commandWatchDone := make(chan struct{})
	go newCommandWatch(eng, st).run(capCtx, commandWatchDone)
	// Paired nodes keep each other current: live status is polled here.
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		a.RunPeerPoller(capCtx)
	}()
	clusterDone := make(chan struct{})
	go func() {
		defer close(clusterDone)
		a.RunCluster(capCtx)
	}()
	// A Grok home rested on one computer rests on its peers too, without a page load.
	grokRestDone := make(chan struct{})
	go func() {
		defer close(grokRestDone)
		a.RunGrokRestSync(capCtx)
	}()
	// Managed seats: keep desired-running sessions alive (restart killed ones).
	reconcileDone := make(chan struct{})
	go func() {
		defer close(reconcileDone)
		ticker := time.NewTicker(seatBackoff)
		defer ticker.Stop()
		for {
			select {
			case <-capCtx.Done():
				return
			case <-ticker.C:
				_ = seatMgr.Reconcile(capCtx, "local")
			}
		}
	}()

	log.Printf("agentflow: data %s, static %s", dataDir, cfg.StaticDir)
	return &handler{Handler: mux, stop: func() error {
		stopCaps()
		eng.Close()
		<-relayDone
		<-notifyDone
		<-watchDone
		<-commandWatchDone
		<-peerDone
		<-clusterDone
		<-grokRestDone
		<-reconcileDone
		if dispatcher != nil {
			dispatcher.Close()
		}
		if trackerDB != nil {
			trackerDB.Close()
		}
		return st.Close()
	}}, nil
}

// memoryPerCommandGB reads the per-command memory limit from the platform
// config file now, so a saved value needs no restart. An unreadable or
// malformed file falls back to the default of 6 GB.
func memoryPerCommandGB(path string) int {
	loaded, err := config.Load(path)
	if err != nil {
		return config.DefaultConfig().Agentflow.MemoryPerCommandGB
	}
	return loaded.Agentflow.MemoryPerCommandGB
}

func peerKeySink(h *Hooks) func(string, string) error {
	if h == nil {
		return nil
	}
	return h.SetPeerKey
}

func peerKeyDelete(h *Hooks) func(string) error {
	if h == nil {
		return nil
	}
	return h.DeletePeerKey
}

// freezeConfig renders the stage's opencode configuration (BK5, OC2). The
// engine cannot import the adapter, so the composition root hands it this.
func freezeConfig(b engine.FrozenBackend, stageDir string) (string, error) {
	if store.HostlessAPIType(b.APIType) && b.APIType != "opencode" {
		return "", nil // these CLIs keep their own configuration
	}
	return opencode.GenerateConfig([]opencode.BackendSpec{{Backend: b.Backend, Models: b.Models}}, stageDir, b.Plugins...)
}

// newOpencode builds the production runner: the real opencode binary in a
// bwrap sandbox. The binary comes from the opencode_path setting at every run
// and probe, and API keys are resolved per stage by the engine, so neither
// needs a restart.
func newOpencode(git *gitsvc.Service, st *store.Store, containers *dockervm.Manager) *opencode.Adapter {
	return &opencode.Adapter{
		PathFunc: func() string { return resolveOpencode(st) },
		KiloPath: kiloPath,
		Command:  opencode.SandboxCommand(gitDirs(git, st), dockerFor(git, st, containers)),
	}
}

// newOpenAIAPI builds the direct chat-completions runner for openai_compatible backends: no agent
// program, the role prompts opencode uses, and shell commands in the same sandbox.
func newOpenAIAPI(git *gitsvc.Service, st *store.Store, containers *dockervm.Manager, eng *engine.Engine) *openaiapi.Adapter {
	return &openaiapi.Adapter{
		KeyEnv: opencode.KeyEnv,
		Prompt: opencode.AgentPrompt,
		Exec:   shellExec(eng, gitDirs(git, st), dockerFor(git, st, containers)),
	}
}

// newRunner routes backends of api type "grok", "codex", "claude", "muse" and "agy" to their CLI runners,
// "openai_compatible" and "ollama" to the direct chat-completions runner, and every other backend to opencode; api type
// "kilo" is an opencode fork that the same adapter runs with its own binary.
func newRunner(git *gitsvc.Service, st *store.Store, ss *seats, containers *dockervm.Manager, eng *engine.Engine) runner.Runner {
	direct := newOpenAIAPI(git, st, containers, eng)
	oc := newOpencode(git, st, containers)
	oc.Engine = eng
	return &runner.Mux{
		Default: oc,
		ByType: map[string]runner.Runner{
			openaiapi.APIType: direct, openaiapi.OllamaAPIType: direct,
			grok.APIType: &grok.Adapter{Engine: eng}, codex.APIType: &codex.Adapter{Engine: eng},
			claude.APIType: &claude.Adapter{Engine: eng}, muse.APIType: &muse.Adapter{Engine: eng}, agy.APIType: &agy.Adapter{Engine: eng},
			// A seat costs no tokens: the stage waits for its callsign to report on BotChat,
			// or for the interactive program agentflow runs in a terminal session.
			botchatseat.APIType: ss.chat,
			seat.APIType:        ss.term,
		},
	}
}

// dockerFor maps a model stage's worktree to its project's container (AF-12).
// A host project, or a stage outside every project, keeps the host sandbox.
func dockerFor(git *gitsvc.Service, st *store.Store, containers *dockervm.Manager) opencode.DockerFor {
	return func(req runner.Request) (*sandbox.Docker, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		wd, err := filepath.EvalSymlinks(req.Workdir)
		if err != nil {
			return nil, fmt.Errorf("agentflow: workdir: %w", err)
		}
		var p store.Project
		found := false
		if rel, relErr := filepath.Rel(git.WorktreeRoot(), wd); relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			slug, _, _ := strings.Cut(rel, string(filepath.Separator))
			if p, err = st.GetProject(ctx, slug); err != nil {
				return nil, err
			}
			found = true
		} else if ps, err := st.ListProjects(ctx); err != nil {
			return nil, err
		} else {
			for _, cand := range ps {
				if resolved, err := filepath.EvalSymlinks(cand.RepoPath); err == nil && resolved == wd {
					p, found = cand, true
					break
				}
			}
		}
		if !found || p.Sandbox != "docker" {
			return nil, nil
		}
		name := sandbox.ContainerName(p.Slug, 0, 0, "stage-"+filepath.Base(req.StageDir))
		d, err := sandbox.NewDocker(p.DockerImage, p.DockerNetwork, p.DockerSELinux,
			os.Getenv("AGENTFLOW_DOCKER_PROXY"), name, sandbox.HostUser(), p.DockerMounts)
		if err != nil {
			return nil, fmt.Errorf("project %s: %w", p.Slug, err)
		}
		// A macOS host's runner binary cannot run in a Linux container; the
		// image must carry one and name it here.
		d.Runner = os.Getenv("AGENTFLOW_DOCKER_RUNNER")
		if containers != nil {
			d.Shared = containers.SharedPaths()
			d.Instance = containers.Instance()
			// Refuse before booting the VM: the rest of the mounts are checked when the
			// command is built.
			for _, path := range []string{wd, filepath.Join(req.StageDir, "home")} {
				if r, err := filepath.EvalSymlinks(path); err == nil && !sandbox.SharedWith(r, d.Shared) {
					return nil, fmt.Errorf("project %s: %s is not shared with the docker VM; add it to the VM's mounts", p.Slug, r)
				}
			}
			if err := containers.Ensure(ctx); err != nil {
				return nil, err
			}
		}
		return d, nil
	}
}

// envDuration reads a duration override from the environment, falling back to
// def when it is unset or malformed.
func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return def
}

// resolveOpencode reads the opencode_path setting now. The default value
// ("opencode") means auto-detect; anything else is used as given.
func resolveOpencode(st *store.Store) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if set, err := st.GetSettings(ctx); err == nil && set.OpencodePath != defaultOpencodePath {
		return set.OpencodePath
	}
	return opencodePath()
}

// defaultOpencodePath is the seeded opencode_path: not a path to use but the
// request to find the binary.
const defaultOpencodePath = "opencode"

// kiloPath finds the Kilo CLI: the Homebrew install first, then PATH. The
// adapter only uses it for a backend whose api type is kilo and whose own
// cli_path is empty.
func kiloPath() string {
	def := "/opt/homebrew/bin/kilo"
	if isExecutable(def) {
		return def
	}
	if p, err := exec.LookPath("kilo"); err == nil {
		return p
	}
	return def
}

// opencodePath finds the real opencode binary (spike S0): ~/.opencode/bin, then
// PATH. The HOME-relative shim under ~/.agents fails once HOME is replaced, so
// it is never used. With no binary found it returns the default install path,
// so the version probe reports exactly where it looked.
func opencodePath() string {
	home, _ := os.UserHomeDir()
	def := filepath.Join(home, ".opencode", "bin", "opencode")
	if isExecutable(def) {
		return def
	}
	if p, err := exec.LookPath("opencode"); err == nil {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if !strings.Contains(p, string(filepath.Separator)+".agents"+string(filepath.Separator)) {
			return p
		}
	}
	return def
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// gitDirs resolves the trusted git directories for a runner request. A task
// worktree lives under <data>/worktrees/<project>/...: its admin dir comes from
// gitsvc.AdminGitDir, never from the worktree's own .git. A plan stage runs in
// the project repo itself; both dirs are then its .git and the sandbox binds
// the repo read-only.
func gitDirs(git *gitsvc.Service, st *store.Store) opencode.GitDirs {
	return func(req runner.Request) (string, string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		wd, err := filepath.EvalSymlinks(req.Workdir)
		if err != nil {
			return "", "", fmt.Errorf("agentflow: workdir: %w", err)
		}
		if rel, err := filepath.Rel(git.WorktreeRoot(), wd); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			slug, _, _ := strings.Cut(rel, string(filepath.Separator))
			p, err := st.GetProject(ctx, slug)
			if err != nil {
				return "", "", err
			}
			admin, err := git.AdminGitDir(ctx, p.RepoPath, wd)
			if err != nil {
				return "", "", err
			}
			return filepath.Dir(filepath.Dir(admin)), admin, nil
		}
		gd := filepath.Join(wd, ".git")
		if fi, err := os.Stat(gd); err != nil || !fi.IsDir() {
			return "", "", fmt.Errorf("agentflow: %s is not a git repository root", wd)
		}
		return gd, gd, nil
	}
}

// feedbackSandbox is the sandbox template for verify and baseline commands:
// the host's Go module cache bound read-only, GOPROXY=off so nothing is
// fetched, and the Go toolchain's directory on PATH when it lives under /usr.
func feedbackSandbox() sandbox.Spec {
	var spec sandbox.Spec
	if mc := goModCache(); mc != "" {
		spec.ExtraROBinds = []sandbox.Bind{{Src: mc, Dst: sandbox.GoModules}}
		spec.Env = map[string]string{"GOMODCACHE": sandbox.GoModules, "GOPROXY": "off"}
	}
	if p, err := exec.LookPath("go"); err == nil {
		if dir := filepath.Dir(p); strings.HasPrefix(dir, "/usr/") {
			spec.PathDirs = []string{dir}
		}
	}
	return spec
}

// goProxy is the machine's own choice of Go proxies, without "direct": a library a model names is never
// cloned from an address of its choosing. It is empty when Go is not installed or has no proxy.
func goProxy() string {
	out, err := exec.Command("go", "env", "GOPROXY").Output()
	if err != nil {
		return ""
	}
	var proxies []string
	for _, p := range strings.FieldsFunc(strings.TrimSpace(string(out)), isProxySeparator) {
		if p != "direct" && p != "off" {
			proxies = append(proxies, p)
		}
	}
	return strings.Join(proxies, ",")
}

func isProxySeparator(r rune) bool { return r == ',' || r == '|' }

// goModCache returns the host's module cache directory, or "" if it has none.
func goModCache() string {
	dir := os.Getenv("GOMODCACHE")
	if dir == "" {
		gopath := os.Getenv("GOPATH")
		if gopath == "" {
			home, _ := os.UserHomeDir()
			gopath = filepath.Join(home, "go")
		}
		dir = filepath.Join(filepath.SplitList(gopath)[0], "pkg", "mod")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}

// builtinModelsFor lists a runner's own models per api type, when it can.
func builtinModelsFor(rn runner.Runner) func(context.Context, string) ([]string, error) {
	if m, ok := rn.(interface {
		BuiltinModelsFor(context.Context, string) ([]string, error)
	}); ok {
		return m.BuiltinModelsFor
	}
	return nil
}

// builtinModelsForPath lists a runner's own models with a backend's CLI path,
// when the runner can use one.
func builtinModelsForPath(rn runner.Runner) func(context.Context, string, string) ([]string, error) {
	if m, ok := rn.(interface {
		BuiltinModelsForPath(context.Context, string, string) ([]string, error)
	}); ok {
		return m.BuiltinModelsForPath
	}
	return nil
}

// builtinModels is the runner's list of opencode's own models, when it has one.
func builtinModels(rn runner.Runner) func(context.Context) ([]string, error) {
	if b, ok := rn.(interface {
		BuiltinModels(context.Context) ([]string, error)
	}); ok {
		return b.BuiltinModels
	}
	return nil
}

// ensureDataDirModuleBoundary creates, if missing, the files that separate the
// data directory from the host Go module: a go.mod declaring its own module
// (so `go list ./...` at the repo root does not descend into it) and a
// .gitignore that keeps its contents out of project history.
func ensureDataDirModuleBoundary(dataDir string) error {
	goMod := filepath.Join(dataDir, "go.mod")
	if _, err := os.Stat(goMod); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		goLine := "go 1.26.2"
		if bi, ok := debug.ReadBuildInfo(); ok && bi.GoVersion != "" {
			goLine = "go " + strings.TrimPrefix(bi.GoVersion, "go")
		}
		content := "module agentflow-data\n\n" + goLine + "\n"
		if err := os.WriteFile(goMod, []byte(content), 0o644); err != nil {
			return err
		}
	}
	gitignore := filepath.Join(dataDir, ".gitignore")
	if _, err := os.Stat(gitignore); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if err := os.WriteFile(gitignore, []byte("*\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// seatMuxFactory builds the multiplexer factory handed to the SeatManager. It reads
// the seat_mux setting per call, so a change needs no restart. Tests may override it.
var seatMuxFactory = func(st *store.Store) func(context.Context) (mux.Multiplexer, error) {
	return func(ctx context.Context) (mux.Multiplexer, error) {
		if st == nil {
			return mux.New("")
		}
		set, err := st.GetSettings(ctx)
		if err != nil {
			return mux.New("")
		}
		return mux.New(set.SeatMux)
	}
}

// SetSeatMuxFactoryForTest overrides the seat multiplexer factory for tests.
func SetSeatMuxFactoryForTest(f func(*store.Store) func(context.Context) (mux.Multiplexer, error)) {
	if f == nil {
		seatMuxFactory = func(st *store.Store) func(context.Context) (mux.Multiplexer, error) {
			return func(ctx context.Context) (mux.Multiplexer, error) { return mux.New("") }
		}
		return
	}
	seatMuxFactory = f
}

// terminateHook replaces how a service restart ends the process; nil keeps the
// default (SIGTERM to this process, which the supervisor answers by starting it
// again). Tests that call the restart route set it so they do not end the test.
var terminateHook func()

// SetTerminateForTest sets the restart hook for tests.
func SetTerminateForTest(f func()) { terminateHook = f }

// issueTrackerClient is a minimal in-process client over the issue tracker's
// store, used to post an effort summary (as an appended note on the issue) and
// to move the linked issue to done.
type issueTrackerClient struct {
	st *issuetrackerstore.Store
	db *sql.DB
}

func (c *issueTrackerClient) Comment(ctx context.Context, issue, body string) error {
	if c == nil || c.st == nil || strings.TrimSpace(issue) == "" {
		return nil
	}
	it, err := c.st.GetIssueByIdentifier(issue)
	if err != nil {
		return err
	}
	desc := it.Description
	if strings.TrimSpace(desc) != "" {
		desc += "\n\n"
	}
	desc += body
	_, err = c.st.UpdateIssue(it.ID, issuetrackerstore.IssueInput{Description: &desc})
	return err
}

func (c *issueTrackerClient) Done(ctx context.Context, issue string) error {
	if c == nil || c.st == nil || strings.TrimSpace(issue) == "" {
		return nil
	}
	it, err := c.st.GetIssueByIdentifier(issue)
	if err != nil {
		return err
	}
	state := issuetrackermodels.StateCompleted
	_, err = c.st.UpdateIssue(it.ID, issuetrackerstore.IssueInput{State: &state})
	return err
}
