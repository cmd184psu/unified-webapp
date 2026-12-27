package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"

	"cmd184psu/unified-webapp/internal/admin"
	"cmd184psu/unified-webapp/internal/agentflow"
	"cmd184psu/unified-webapp/internal/botchat"
	"cmd184psu/unified-webapp/internal/certmachine"
	"cmd184psu/unified-webapp/internal/grocery"
	"cmd184psu/unified-webapp/internal/haproxy"
	"cmd184psu/unified-webapp/internal/issuetracker"
	"cmd184psu/unified-webapp/internal/menuserver"
	"cmd184psu/unified-webapp/internal/multissh"
	"cmd184psu/unified-webapp/internal/obsidianoid"
	"cmd184psu/unified-webapp/internal/platform/auth"
	"cmd184psu/unified-webapp/internal/platform/config"
	"cmd184psu/unified-webapp/internal/platform/middleware"
	"cmd184psu/unified-webapp/internal/platform/sshclient"
	"cmd184psu/unified-webapp/internal/platform/static"
	"cmd184psu/unified-webapp/internal/sampler"
	"cmd184psu/unified-webapp/internal/slideshow"
	"cmd184psu/unified-webapp/internal/smbedit"
	"cmd184psu/unified-webapp/internal/taskmaster"
	"cmd184psu/unified-webapp/internal/termsvc"
	"cmd184psu/unified-webapp/internal/timetracker"
	"cmd184psu/unified-webapp/internal/todo"
	"cmd184psu/unified-webapp/internal/utuber"
)

// Dispatcher routes incoming requests to the correct module handler based on
// the Host header. HAProxy is expected to forward the original Host unchanged.
// closers holds the shutdown hooks of modules whose Build started background
// goroutines (their handlers implement io.Closer); Close runs them all.
type Dispatcher struct {
	handlers map[string]http.Handler
	closers  []io.Closer
}

func newDispatcher() *Dispatcher {
	return &Dispatcher{handlers: make(map[string]http.Handler)}
}

func (d *Dispatcher) register(host string, h http.Handler) {
	d.handlers[host] = h
}

// Close stops every module background goroutine the dispatcher's modules
// started. Production never calls it (modules live for the process); tests
// use it so the package can run under a goleak gate.
func (d *Dispatcher) Close() {
	for _, c := range d.closers {
		_ = c.Close()
	}
}

func (d *Dispatcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := strings.SplitN(r.Host, ":", 2)[0]
	h, ok := d.handlers[host]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

func main() {
	cfgPath := flag.String("config", config.DefaultConfigPath, "Path to config JSON")
	flagPort := flag.Int("port", 0, "Override port")
	flagCert := flag.String("tls-cert", "", "Override TLS cert path")
	flagKey := flag.String("tls-key", "", "Override TLS key path")
	flagInit := flag.Bool("init-config", false, "Write default config and exit")
	flagHashPin := flag.Bool("hash-pin", false, "Read a PIN from stdin, print its bcrypt hash, and exit")
	flagGenAPIKey := flag.Bool("gen-api-key", false, "Generate a new API key and its config hash, print both, and exit (with -name, also store the hash in the config file)")
	flagModules := flag.String("modules", "", "With -gen-api-key -name: where the key works, a comma-separated list of modules or \"all\" (required: a key is never unscoped)")
	flagName := flag.String("name", "", "With -gen-api-key: name of the auth.api_keys entry; the hash is stored (added or replaced) in the -config file")
	flag.Parse()

	if *flagInit {
		if err := config.WriteDefault(*cfgPath); err != nil {
			log.Fatalf("write default config: %v", err)
		}
		fmt.Printf("Default config written to %s\n", *cfgPath)
		return
	}

	if *flagHashPin {
		hashPINAndExit()
		return
	}

	if *flagName != "" && !*flagGenAPIKey {
		log.Fatalf("-name is only valid with -gen-api-key")
	}
	if *flagGenAPIKey {
		if err := runGenAPIKey(*flagName, *flagModules, *cfgPath, os.Stdout); err != nil {
			log.Fatalf("gen-api-key: %v", err)
		}
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	switch cfg.Server.OriginCheck {
	case "", "enforce", "log", "off":
	default:
		log.Fatalf("config: server.origin_check %q is invalid; must be one of \"\", \"enforce\", \"log\", \"off\"", cfg.Server.OriginCheck)
	}
	if *flagPort != 0 {
		cfg.Port = *flagPort
	}
	if *flagCert != "" {
		cfg.TLSCert = *flagCert
	}
	if *flagKey != "" {
		cfg.TLSKey = *flagKey
	}

	warnSharedStaticDir(cfg.Server.SharedStaticDir)

	adminRouted := adminIsRouted(cfg.Routing)
	cfg.Auth.Passkey.Hosts = routedHosts(cfg.Routing)
	svc, err := auth.FromConfig(cfg.Auth, knownModules, adminRouted)
	if err != nil {
		// Errors from the auth package are already "auth:"-prefixed.
		log.Fatalf("%v", err)
	}

	dispatch := buildDispatcher(cfg, svc)

	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	handler := middleware.Wrap(middleware.OriginCheck(cfg.Server.OriginCheck, dispatch))
	useTLS := cfg.TLSCert != "" && cfg.TLSKey != ""

	srv := newServer(addr, handler)
	runAndWaitForShutdown(srv, dispatch, useTLS, cfg.TLSCert, cfg.TLSKey, addr)
}

// runAndWaitForShutdown starts srv and blocks until either it fails to start
// (fatal) or the process receives SIGINT/SIGTERM, at which point it performs
// a graceful shutdown: stop accepting new connections, give in-flight HTTP
// requests a bounded window to finish, then run dispatch.Close() — which is
// what actually matters for a module like taskmaster: it cancels the
// worker's context, which kills every in-flight task command via
// CommandContext, joins those goroutines, and records each one "failed"
// with a clean, immediate error rather than leaving it as a "running" ghost
// in the database for ReconcileOrphanedExecutions to clean up on the NEXT
// boot. That reconciliation-on-boot path is the safety net for a genuine
// crash or `kill -9` (which cannot be intercepted, by design, in any Unix
// program) — this graceful path is what makes a NORMAL restart (`kill`
// without -9, Ctrl-C, `systemctl stop`) resolve immediately and cleanly
// instead of relying on that safety net at all.
//
// The HTTP shutdown itself is bounded (not unbounded like a "wait for every
// connection to finish" shutdown would be): slideshow's SSE streams and
// multissh's WebSocket/terminal sessions are deliberately long-lived
// (newServer's comment) and may never go idle on their own, so an unbounded
// http.Server.Shutdown could hang forever waiting for a client that simply
// never disconnects. After the bound, dispatch.Close() runs regardless.
func runAndWaitForShutdown(srv *http.Server, dispatch *Dispatcher, useTLS bool, tlsCert, tlsKey, addr string) {
	serveErr := make(chan error, 1)
	go func() {
		if useTLS {
			log.Printf("unified-webapp → https://%s (TLS)", addr)
			serveErr <- srv.ListenAndServeTLS(tlsCert, tlsKey)
		} else {
			log.Printf("unified-webapp → http://%s", addr)
			serveErr <- srv.ListenAndServe()
		}
	}()

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP error: %v", err)
		}
	case <-sigCtx.Done():
		log.Printf("shutdown signal received, draining (up to %s) then closing modules…", shutdownDrainTimeout)
		drainCtx, cancelDrain := context.WithTimeout(context.Background(), shutdownDrainTimeout)
		defer cancelDrain()
		if err := srv.Shutdown(drainCtx); err != nil {
			log.Printf("HTTP shutdown: %v (proceeding to close modules anyway)", err)
		}
		dispatch.Close()
		log.Printf("shutdown complete")
	}
}

// shutdownDrainTimeout bounds how long graceful shutdown waits for in-flight
// HTTP requests before moving on to dispatch.Close() regardless — see
// runAndWaitForShutdown's comment on why this must not be unbounded.
const shutdownDrainTimeout = 15 * time.Second

// hashPINAndExit reads a PIN from stdin, prints its bcrypt hash to stdout,
// and exits. When stdin is a terminal, the PIN is prompted for on stderr
// with no echo (term.ReadPassword); otherwise (piped/redirected input) a
// single line is read from stdin instead, so scripted invocations such as
// `go run ./cmd/server -hash-pin <<< "1234"` work without a TTY.
func hashPINAndExit() {
	var pin string
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, "PIN: ")
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			log.Fatalf("hash-pin: reading PIN: %v", err)
		}
		pin = string(b)
	} else {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			log.Fatalf("hash-pin: reading PIN: %v", err)
		}
		pin = line
	}

	pin = strings.TrimSpace(pin)
	if pin == "" {
		log.Fatalf("hash-pin: PIN must not be empty")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.DefaultCost)
	if err != nil {
		log.Fatalf("hash-pin: %v", err)
	}
	fmt.Println(string(hash))
}

// runGenAPIKey generates a new 32-byte random API key, encodes it as
// base64url without padding (the text a client will send in the
// Authorization/X-API-Key header), and prints it alongside its
// "sha256:<hex>" config hash. The hash is computed over the encoded key
// string itself -- exactly what a client sends -- so it matches what
// auth.checkAPIKey computes from the header value.
//
// With an empty name nothing is written anywhere. With a name, the hash is
// stored in cfgPath's auth.api_keys first, and the key is printed only if
// that succeeded: a key that was not stored is useless and must not be left
// on the terminal.
func runGenAPIKey(name, modules, cfgPath string, out io.Writer) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generating key: %w", err)
	}
	key := base64.RawURLEncoding.EncodeToString(raw)

	sum := sha256.Sum256([]byte(key))
	hash := "sha256:" + hex.EncodeToString(sum[:])

	if name == "" {
		fmt.Fprintf(out, "key:  %s\n", key)
		fmt.Fprintf(out, "hash: %s\n", hash)
		return nil
	}

	var requested []string
	for _, m := range strings.Split(modules, ",") {
		if strings.EqualFold(strings.TrimSpace(m), "all") {
			m = config.AllModules
		}
		requested = append(requested, m)
	}
	scope, err := admin.NormalizeKeyScope(requested, knownModules)
	if err != nil {
		return fmt.Errorf("-modules: %w (use -modules todo,grocery or -modules all)", err)
	}
	replaced, err := admin.AddAPIKeyToConfigFile(cfgPath, name, hash, scope)
	if err != nil {
		return fmt.Errorf("storing key %q in %s: %w", name, cfgPath, err)
	}
	verb := "added"
	if replaced {
		verb = "replaced existing entry"
	}
	fmt.Fprintf(out, "key:  %s\n", key)
	fmt.Fprintf(out, "hash: %s\n", hash)
	fmt.Fprintf(out, "works on: %s\n", strings.Join(scope, ", "))
	fmt.Fprintf(out, "stored as %q in %s (%s). The running service does not see the change until it is restarted (the admin module's Generate key applies live).\n", name, cfgPath, verb)
	return nil
}

// newServer builds the http.Server used to serve the app.
//
// ReadTimeout and WriteTimeout are deliberately left at zero (no timeout):
// slideshow SSE streams and multissh WebSocket/terminal sessions are
// long-lived connections that can sit idle or stream for hours, and a
// nonzero WriteTimeout would kill every one of them mid-stream. IdleTimeout
// only bounds the time a keep-alive connection may sit between requests, and
// ReadHeaderTimeout bounds how long a client may take to send request
// headers, guarding against slowloris-style attacks without affecting
// long-lived request bodies/responses.
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// buildDispatcher builds every routed module and returns the Host-header
// dispatcher for them.
//
// Each module is built once, however many hostnames route to it. Two entries
// pointing at the same module must share one handler: a second instance would
// carry its own copy of that module's state -- uploads staged through one
// hostname would be invisible through the other, and concurrent writes to the
// same data file would clobber each other.
//
// The same table records failures. A module that cannot build gets a handler
// that 503s with the reason, so one bad path takes down that module's
// hostnames and leaves the rest of the binary serving.
// warnSharedStaticDir logs a warning (not a failure) when dir does not stat
// as a readable directory, matching the posture of the per-module
// checkStaticDir helpers (internal/certmachine/build.go, internal/multissh,
// internal/smbedit) while staying non-fatal: an operator who has not yet
// deployed web/shared/ should still get a running binary.
func warnSharedStaticDir(dir string) {
	if dir == "" {
		return
	}
	info, err := os.Stat(dir)
	if err != nil {
		log.Printf("WARNING: server.shared_static_dir %q: %v; /shared/ will 404 on every request", dir, err)
		return
	}
	if !info.IsDir() {
		log.Printf("WARNING: server.shared_static_dir %q is not a directory; /shared/ will 404 on every request", dir)
	}
}

func buildDispatcher(cfg *config.Config, svc *auth.Service) *Dispatcher {
	dispatch := newDispatcher()
	built := make(map[string]http.Handler, len(cfg.Routing))
	deps := &moduleDeps{cfg: cfg, closers: &dispatch.closers}
	for host, module := range cfg.Routing {
		h, ok := built[module]
		if !ok {
			hh, err := buildModule(module, cfg, svc, deps)
			if err != nil {
				log.Printf("ERROR: module %q failed to build and will return 503 on every request: %v", module, err)
				h = unavailableHandler(module, err)
			} else {
				if c, ok := hh.(io.Closer); ok {
					dispatch.closers = append(dispatch.closers, c)
				}
				gated := svc.Gate(module, static.WithShared(hh, cfg.Server.SharedStaticDir))
				h = middleware.BodyLimit(limitFor(module, cfg), gated)
				if module == "agentflow" {
					normal := h
					transfer := middleware.BodyLimit(24<<20, gated)
					h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Method == "POST" && r.URL.Path == "/api/peer/delegate" {
							transfer.ServeHTTP(w, r)
							return
						}
						normal.ServeHTTP(w, r)
					})
				}
			}
			built[module] = h
		}
		dispatch.register(host, h)
		log.Printf("registered ( http://%s:%d ) → %s", host, cfg.Port, module)
	}
	return dispatch
}

// peerKeyHooks mirrors an inbound peer key into auth.api_keys through the same
// admin writer -gen-api-key uses, then swaps the auth policy so the gate
// accepts it on the next request without a restart (AF-24).
func peerKeyHooks(cfg *config.Config, svc *auth.Service) *agentflow.Hooks {
	path := cfg.ConfigPath()
	if path == "" || svc == nil {
		return nil
	}
	reload := func() error {
		c, err := config.Load(path)
		if err != nil {
			return err
		}
		p, err := auth.BuildPolicy(c.Auth)
		if err != nil {
			return err
		}
		svc.SwapPolicy(p)
		return nil
	}
	var mu sync.Mutex
	return &agentflow.Hooks{
		SetPeerKey: func(peerName, hash string) error {
			mu.Lock()
			defer mu.Unlock()
			if err := admin.SetPeerTransportAPIKey(path, peerName, hash); err != nil {
				return err
			}
			return reload()
		},
		DeletePeerKey: func(peerName string) error {
			mu.Lock()
			defer mu.Unlock()
			if err := admin.DeletePeerTransportAPIKey(path, peerName); err != nil {
				return err
			}
			return reload()
		},
	}
}

// defaultBodyLimit caps the request body of every module that has no larger
// need of its own.
const defaultBodyLimit int64 = 1 << 20 // 1 MiB

// limitFor returns the request-body ceiling for a module. multissh streams
// file uploads through the same body and enforces its own precise ceiling at
// cfg.Multissh.MaxUploadBytes; the extra 1 MiB headroom here covers the
// surrounding multipart framing so BodyLimit never clips a legitimate upload
// before multissh's own check gets to report it.
func limitFor(module string, cfg *config.Config) int64 {
	switch module {
	case "multissh":
		return cfg.Multissh.MaxUploadBytes + defaultBodyLimit
	case "admin":
		if cfg.Admin.MaxBodyBytes > 0 {
			return cfg.Admin.MaxBodyBytes
		}
	}
	return defaultBodyLimit
}

// knownModules is the buildModule universe -- exactly the module names the
// switch below handles. auth.FromConfig uses it to validate that every
// module named in auth.modules is one buildDispatcher can actually build.
var knownModules = []string{"agentflow", "botchat", "grocery", "todo", "slideshow", "menuserver", "obsidianoid", "multissh", "certmachine", "taskmaster", "admin", "utuber", "smbedit", "issuetracker", "timetracker", "sampler", "haproxy", "termsvc"}

// adminIsRouted reports whether "admin" appears among routing's module
// values (config.Config.Routing / host_routing). Both main's boot-time
// auth.FromConfig call and buildModule's "admin" case need this, and they
// must agree, so it lives in one place.
func adminIsRouted(routing map[string]string) bool {
	return moduleIsRouted(routing, "admin")
}

// moduleIsRouted reports whether module appears among routing's module
// values (config.Config.Routing / host_routing). It generalises
// adminIsRouted so taskmasterEngine can decide OwnedLanesOnly (plan P16):
// a module (e.g. utuber) can be routed while taskmaster itself is not.
func moduleIsRouted(routing map[string]string, module string) bool {
	for _, m := range routing {
		if m == module {
			return true
		}
	}
	return false
}

// moduleDeps carries per-dispatcher-build state that buildModule needs
// beyond cfg and svc. Today it exists solely to memoise the one shared
// *taskmaster.Engine that both the "taskmaster", "utuber" and "agentflow" cases open
// through (plan A1): whichever of them builds first opens the engine, and
// the other reuses it, so build-order (a random map iteration,
// buildDispatcher's `for host, module := range cfg.Routing`) never matters
// and the engine is registered as a closer exactly once.
type moduleDeps struct {
	cfg     *config.Config
	tm      *taskmaster.Engine
	tmErr   error
	tmTried bool
	closers *[]io.Closer
}

// taskmasterEngine opens the shared engine exactly once per dispatcher (a
// fresh moduleDeps per buildDispatcher/buildControlDispatcher call, so tests
// that build many dispatchers each get their own engine); on success it
// appends e to *closers so dispatch.Close stops it exactly once. Every
// later call in the same dispatcher build returns the memoised
// engine/error without re-opening.
func (d *moduleDeps) taskmasterEngine() (*taskmaster.Engine, error) {
	if d.tmTried {
		return d.tm, d.tmErr
	}
	d.tmTried = true
	d.tm, d.tmErr = taskmaster.Open(d.cfg.Taskmaster, taskmaster.OpenOptions{
		OwnedLanesOnly: !moduleIsRouted(d.cfg.Routing, "taskmaster"),
	})
	if d.tmErr == nil {
		*d.closers = append(*d.closers, d.tm)
	}
	return d.tm, d.tmErr
}

func buildModule(module string, cfg *config.Config, svc *auth.Service, deps *moduleDeps) (http.Handler, error) {
	switch module {
	case "agentflow":
		e, err := deps.taskmasterEngine()
		if err != nil {
			return nil, fmt.Errorf("agentflow needs the taskmaster engine: %w", err)
		}
		// The agentflow module reads and updates the server config file.
		cfg.Agentflow.ConfigPath = cfg.ConfigPath()
		return agentflow.BuildWithHooks(cfg.Agentflow, e, peerKeyHooks(cfg, svc))
	case "botchat":
		return botchat.Build(cfg.Botchat)
	case "grocery":
		return grocery.Build(cfg.Grocery)
	case "todo":
		return todo.Build(cfg.Todo)
	case "slideshow":
		return slideshow.Build(cfg.Slideshow)
	case "menuserver":
		return menuserver.Build(cfg.Menuserver)
	case "obsidianoid":
		return obsidianoid.Build(cfg.Obsidianoid)
	case "multissh":
		return multissh.Build(cfg.Multissh)
	case "taskmaster":
		e, err := deps.taskmasterEngine()
		if err != nil {
			return nil, err
		}
		return e.Handler(), nil
	case "timetracker":
		return timetracker.Build(cfg.Timetracker)
	case "sampler":
		return sampler.Build(cfg.Sampler)
	case "certmachine":
		// Remote CA trust shares multissh's SSH settings: one key folder and
		// one host-key policy for every SSH connection the app makes.
		return certmachine.Build(cfg.Certmachine, sshclient.Settings{
			SSHDir:         cfg.Multissh.SSHDir,
			KnownHostsPath: cfg.Multissh.KnownHostsPath,
			StrictHostKey:  cfg.Multissh.StrictHostKey,
		})
	case "utuber":
		e, err := deps.taskmasterEngine()
		if err != nil {
			return nil, fmt.Errorf("utuber needs the taskmaster engine: %w", err)
		}
		return utuber.Build(cfg.Utuber, e)
	case "admin":
		return admin.Build(cfg, admin.Deps{
			Service:      svc,
			ConfigPath:   cfg.ConfigPath(),
			KnownModules: knownModules,
			AdminRouted:  adminIsRouted(cfg.Routing),
			Hosts:        routedHosts(cfg.Routing),
		})
	case "smbedit":
		return smbedit.Build(cfg.Smbedit)
	case "haproxy":
		return haproxy.Build(cfg.Haproxy)
	case "issuetracker":
		return issuetracker.Build(cfg.IssueTracker)
	case "termsvc":
		return termsvc.Build(cfg.Termsvc)
	default:
		return nil, fmt.Errorf("unknown module %q", module)
	}
}

// unavailableHandler answers every request to a module that failed to build.
// This surface sits outside the auth gate (there is no working module to
// gate), so the build error -- which can name filesystem paths -- must not
// travel in the response. The cause lives in the boot log only (see
// buildDispatcher); the response says which module is down and nothing else.
func unavailableHandler(module string, cause error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":  "module unavailable",
			"module": module,
		})
	})
}

// routedHosts are the host names in host_routing, the origins passkeys are
// allowed from (see auth.PasskeyOrigins).
func routedHosts(routing map[string]string) []string {
	hosts := make([]string, 0, len(routing))
	for h := range routing {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	return hosts
}
