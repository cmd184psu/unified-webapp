// Package api is agentflow's HTTP surface. It sits on the store and the engine
// and holds no state of its own beyond the cached opencode probe. Routes are
// registered under /api/; the composition root mounts the static UI at /.
package api

import (
	"cmd184psu/unified-webapp/internal/agentflow/coord"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/broker"
)

// Deps are the collaborators of the API.
type Deps struct {
	Store                       *store.Store
	Engine                      *engine.Engine
	UnconfinedVerificationOwner string
	// Git offers git init for a directory that is not a repository (PJ1).
	Git *gitsvc.Service
	// Version reports the agent program's version (OC1). An error is not fatal:
	// it is surfaced by /api/health so the operator sees why runs cannot start.
	Version func(ctx context.Context) (string, error)
	// BuiltinModels lists opencode's own models, for backends of api type "opencode".
	BuiltinModels func(ctx context.Context) ([]string, error)
	// BuiltinModelsFor lists the own models of the runner serving an api type
	// ("grok" asks the Grok CLI); when nil BuiltinModels answers for every type.
	BuiltinModelsFor func(ctx context.Context, apiType string) ([]string, error)
	// BuiltinModelsForPath is BuiltinModelsFor with the backend's CLI path, so a
	// probe uses the same binary the backend runs.
	BuiltinModelsForPath func(ctx context.Context, apiType, cliPath string) ([]string, error)
	// Terminate ends the process for a restart; nil sends SIGTERM to this process
	// (the supervisor starts the service again). Tests set it.
	Terminate func()
	// SSEMaxSubscribers caps the event stream's subscribers (D3).
	SSEMaxSubscribers int
	// Coord is the external seats module (AF-13); nil when it is off (no coord.json).
	Coord *coord.Service
	// SeatManager manages managed seats; nil disables the managed seat API.
	SeatManager *SeatManager
	// ReviewRunner runs a stored review (AF-14). Nil uses Engine. Tests replace it.
	ReviewRunner ReviewRunner
	// Jobs runs a-la-carte jobs (job.go in the engine). Nil uses Engine. Tests replace it.
	Jobs JobRunner
	// DataDir is agentflow's data directory (for peer key files).
	DataDir string
	// ConfigPath is the platform config file that holds agentflow.memory_per_command_gb.
	ConfigPath string
	// PeerKeySink mirrors an inbound peer key's hash into the platform auth
	// config (auth.api_keys, module agentflow) and reloads the gate. Nil in
	// tests; agentflow still validates against its own peer_inbound table.
	PeerKeySink func(peerName, hash string) error
	// PeerKeyDelete removes the mirror for peerName after revoke or rotation.
	PeerKeyDelete func(peerName string) error
}

// ReviewRunner is the engine method the review API calls.
type ReviewRunner interface {
	RunReview(ctx context.Context, id int64) (model.Review, error)
}

// API serves the agentflow routes.
type API struct {
	// Serialize owning-node registry edits, including read/modify/write partial updates.
	seatRegistryMu sync.Mutex
	deps           Deps
	transferOS     string // optional host override for the two-node fixture
	disk           diskUses
	// bus carries the event stream (RC5, UI3).
	bus *broker.Broker

	mu sync.Mutex
	oc OpenCodeStatus

	peerCredentialMu sync.Mutex
	peerMu           sync.Mutex
	peerBoardCache   map[string]peerBoardNode
	peerSampleMu     sync.Mutex
	peerSample       peerclient.Visibility
	// pulls cancels the running model installs by id (H6).
	pulls map[int64]context.CancelFunc
	// restart is the restart waiting for running work to end, if any.
	restart restartState
	cluster clusterState
	copies  projectCopies
	// grokCopiedRests records, per peer, the Grok homes whose rest this node copied from it.
	grokCopiedRests map[string]map[string]bool
	// grokHomes lets one change of the number of Grok seats run at a time.
	grokHomes    sync.Mutex
	checks       guestJobs // for other nodes
	steps        guestJobs // for other nodes
	resultCursor [2]string
	resultPollMu sync.Mutex

	// providerAskFor is how long a page waits for another node's provider sign-in state; zero is 2 s.
	providerAskFor time.Duration
	// providerStartAskFor is how long a start waits for another node; zero is 20 s.
	providerStartAskFor time.Duration

	// peerSeatOnce and peerSeatJournal remember remote operator requests for idempotent
	// retries. They are created lazily so tests and callers need no extra setup.
	peerSeatOnce    sync.Once
	peerSeatJournal *peerSeatJournal
}

// OpenCodeStatus is the result of the last opencode version probe.
type OpenCodeStatus struct {
	Status  string `json:"status"` // "ok" or "unavailable"
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

const probeTimeout = 10 * time.Second

// New builds the API and probes opencode once (OC1).
func New(d Deps) *API {
	a := &API{deps: d, bus: broker.NewBroker(0)}
	a.cluster.wake = make(chan struct{}, 1)
	if d.Store != nil && d.Coord != nil && d.Coord.Watch != nil && d.Coord.Watch.Store == nil {
		d.Coord.Watch.Store = d.Store
	}
	a.bus.SetMaxSubscribers(d.SSEMaxSubscribers)
	a.probe(context.Background())
	if d.Store != nil {
		// A pull that was running died with the old process; pulling again resumes it.
		_, _ = d.Store.FailRunningInstalls(context.Background(), "interrupted by a restart of the service; install it again to resume")
	}
	return a
}

// probe asks the runner for its version and caches the answer. A missing or
// broken opencode is a status, not an error: agentflow still serves its data.
func (a *API) probe(ctx context.Context) OpenCodeStatus {
	st := OpenCodeStatus{Status: "unavailable", Error: "no runner"}
	if a.deps.Version != nil {
		ctx, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()
		if v, err := a.deps.Version(ctx); err != nil {
			st.Error = err.Error()
		} else {
			st = OpenCodeStatus{Status: "ok", Version: v}
		}
	}
	a.mu.Lock()
	a.oc = st
	a.mu.Unlock()
	return st
}

// openCode returns the cached probe result.
func (a *API) openCode() OpenCodeStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.oc
}

// muxer is the part of *http.ServeMux the route tables use.
type muxer interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

type recorder struct{ patterns []string }

func (r *recorder) HandleFunc(pattern string, _ func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
}

// Patterns lists every route pattern ("METHOD /path") the API registers,
// without the /api/ catch-all, so a test can prove each one is exercised.
func Patterns() []string {
	rec := &recorder{}
	New(Deps{}).Register(rec)
	var out []string
	for _, p := range rec.patterns {
		if p != "/api/" {
			out = append(out, p)
		}
	}
	return out
}

// Register adds the routes to mux. Every path under /api/ that no route claims
// answers a JSON 404 instead of falling through to the static handler. Each
// route is wrapped with the read deadline and slow-request log (AF-27b), and
// non-peer routes refuse a peer key.
func (a *API) Register(m muxer) {
	mux := deadlineMux{next: peerRouteMux{muxer: m, api: a}, a: a}
	mux.HandleFunc("GET /api/health", a.health)
	a.registerProjects(mux)
	a.registerBackends(mux)
	a.registerFamilies(mux)
	a.registerInstalls(mux)
	a.registerConfig(mux)
	a.registerSettings(mux)
	a.registerDigest(mux)
	a.registerFS(mux)
	a.registerStats(mux)
	a.registerEfforts(mux)
	a.registerWork(mux)
	a.registerHomes(mux)
	a.registerProviderSwitch(mux)
	a.registerProviderLogins(mux)
	a.registerCluster(mux)
	a.registerNodes(mux)
	a.registerRoles(mux)
	a.registerClean(mux)
	mux.HandleFunc("/api/efforts/{id}/clean", a.cleanEffort)
	mux.HandleFunc("POST /api/efforts/{id}/review-dry-spell", a.reviewDrySpellEffort)
	mux.HandleFunc("POST /api/projects/{slug}/efforts/{id}/review-dry-spell", a.reviewDrySpellEffort)
	a.registerDocs(mux)
	a.registerFRDTools(mux)
	a.registerQueue(mux)
	a.registerTasks(mux)
	a.registerRun(mux)
	a.registerService(mux)
	a.registerHold(mux)
	a.registerEvents(mux)
	a.registerStageHome(mux)
	a.registerExport(mux)
	a.registerSeats(mux)
	a.registerSeatTerminals(mux)
	a.registerSeatsManaged(mux)
	a.registerCoord(mux)
	a.registerReviews(mux)
	a.registerJobs(mux)
	a.registerPeers(mux)
	a.registerPeerVisibility(mux)
	a.registerPeerResults(mux)
	a.registerPeerSeats(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	})
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	oc := a.openCode()
	status := "ok"
	if oc.Status != "ok" {
		status = "degraded"
	}
	body := map[string]any{"status": status, "opencode": oc}
	// Projects whose reviews may come from the worker's own family or model:
	// the UI shows a warning banner for as long as any exists.
	if ps, err := a.deps.Store.ListProjects(r.Context()); err == nil {
		var slugs []string
		for _, p := range ps {
			if p.AllowSameFamilyReview {
				slugs = append(slugs, p.Slug)
			}
		}
		if len(slugs) > 0 {
			body["same_family_review"] = slugs
		}
	}
	writeJSON(w, http.StatusOK, body)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// emit pushes a state-change notice to every event stream subscriber. fields
// ride along with the type; a failed marshal drops the notice, which is only
// a hint to refetch.
func (a *API) emit(typ string, fields map[string]any) {
	if typ == "settings.update" || typ == "backend.update" {
		a.tellSoon() // the nodes share these
	}
	msg := map[string]any{"type": typ}
	for k, v := range fields {
		msg[k] = v
	}
	if b, err := json.Marshal(msg); err == nil {
		a.bus.Publish(string(b))
	}
}

// PublishRun pushes a run-state transition to the event stream (RC5). The
// composition root hands it to the engine as Deps.PublishRun.
func (a *API) PublishRun(ev engine.RunEvent) {
	a.emit("project.run_state", map[string]any{
		"project": ev.Project, "effort": ev.Effort, "state": ev.State, "action": ev.Action, "actor": ev.Actor,
	})
}

// Notify tells event stream subscribers that engine-driven state (a stage
// ended, an effort moved on) may have changed, so they refetch what they show.
func (a *API) Notify() { a.emit("state.changed", nil) }

func (a *API) peerSeatJournalFor() *peerSeatJournal {
	a.peerSeatOnce.Do(func() { a.peerSeatJournal = newPeerSeatJournal(a.dataDir()) })
	return a.peerSeatJournal
}
