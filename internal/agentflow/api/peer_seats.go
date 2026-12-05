package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/coord"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// registerPeerSeats serves both halves of R6: the owning node's authenticated peer routes,
// and the Mac's operator routes that use them. A browser only reaches the Mac routes; it
// never receives a builder tmux session, attach command, queue path, or peer key.
func (a *API) registerPeerSeats(muxer muxer) {
	// The owning node. The peer key identifies the caller before any local action runs.
	muxer.HandleFunc("GET /api/peer/seats", a.peerSeatList)
	muxer.HandleFunc("PUT /api/peer/seats/{callsign}", a.peerSeatSave)
	muxer.HandleFunc("PATCH /api/peer/seats/{callsign}", a.peerSeatSave)
	muxer.HandleFunc("DELETE /api/peer/seats/{callsign}", a.peerSeatDelete)
	muxer.HandleFunc("POST /api/peer/seats/{callsign}/pause", a.peerSeatPause)
	muxer.HandleFunc("GET /api/peer/seats/{callsign}/queue", a.peerSeatQueue)
	muxer.HandleFunc("POST /api/peer/seats/{callsign}/nudge", a.peerSeatNudge)
	muxer.HandleFunc("GET /api/peer/seat-stages", a.peerSeatStages)
	muxer.HandleFunc("POST /api/peer/seat-stages/{stage}/answer", a.peerSeatStageAnswer)
	muxer.HandleFunc("POST /api/peer/seat-stages/{stage}/cancel", a.peerSeatStageCancel)

	// The Mac operator API. These proxy to one enabled, paired peer.
	muxer.HandleFunc("GET /api/peers/{name}/seats", a.peerSeatProxyList)
	muxer.HandleFunc("PUT /api/peers/{name}/seats/{callsign}", a.peerSeatProxySave)
	muxer.HandleFunc("PATCH /api/peers/{name}/seats/{callsign}", a.peerSeatProxySave)
	muxer.HandleFunc("DELETE /api/peers/{name}/seats/{callsign}", a.peerSeatProxyDelete)
	muxer.HandleFunc("POST /api/peers/{name}/seats/{callsign}/pause", a.peerSeatProxyPause)
	muxer.HandleFunc("GET /api/peers/{name}/seats/{callsign}/queue", a.peerSeatProxyQueue)
	muxer.HandleFunc("POST /api/peers/{name}/seats/{callsign}/nudge", a.peerSeatProxyNudge)
	muxer.HandleFunc("GET /api/peers/{name}/seat-stages", a.peerSeatProxyStages)
	muxer.HandleFunc("POST /api/peers/{name}/seat-stages/{stage}/answer", a.peerSeatProxyStageAnswer)
	muxer.HandleFunc("POST /api/peers/{name}/seat-stages/{stage}/cancel", a.peerSeatProxyStageCancel)
}

type peerSeatView struct {
	Provider   string            `json:"declared_provider,omitempty"`
	Node       string            `json:"node"`
	Callsign   string            `json:"callsign"`
	Kind       string            `json:"kind"`
	Running    bool              `json:"running"`
	Since      time.Time         `json:"since,omitempty"`
	Halt       string            `json:"halt,omitempty"`
	Dead       bool              `json:"dead,omitempty"`
	Ready      bool              `json:"ready"`
	LastNote   time.Time         `json:"last_note,omitempty"`
	LastAction string            `json:"last_action,omitempty"`
	Feed       bool              `json:"feed"`
	Nudge      bool              `json:"nudge"`
	Current    string            `json:"current,omitempty"`
	Policy     coord.NudgePolicy `json:"policy"`
	QueueName  string            `json:"queue_name,omitempty"`
	Status     string            `json:"status"`
}

type peerSeatStageView struct {
	Stage   int64           `json:"stage"`
	Project string          `json:"project"`
	Effort  int64           `json:"effort"`
	Task    string          `json:"task,omitempty"`
	Role    string          `json:"role"`
	Backend string          `json:"backend"`
	APIType string          `json:"api_type"`
	Model   string          `json:"model"`
	Waiting *peerSeatNotice `json:"waiting,omitempty"`
}

type peerSeatNotice struct {
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
	Since   time.Time `json:"since"`
}

type peerSeatNudgeResult struct {
	Node      string    `json:"node"`
	Callsign  string    `json:"callsign"`
	RequestID string    `json:"request_id"`
	Status    string    `json:"status"`
	Delivered bool      `json:"delivered"`
	Typed     bool      `json:"typed"`
	Replayed  bool      `json:"replayed,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	At        time.Time `json:"at"`
}

var (
	peerAttachText = regexp.MustCompile("(?i)(?:fake attach|tmux attach(?: -t)?) [^\\s`,;]+")
	peerPathText   = regexp.MustCompile("(?:/Users|/home|/private|/tmp|/var/folders)/[^\\s`,;)]*")
)

func peerSafeText(s string) string {
	s = peerAttachText.ReplaceAllString(s, "the owning node's terminal")
	s = peerPathText.ReplaceAllString(s, "a path on the owning node")
	return s
}

func peerSafePolicy(p coord.NudgePolicy) coord.NudgePolicy {
	p.Templates = nil
	return p
}

func (a *API) peerSeatList(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.peerSeatManagerAuth(w, r); !ok {
		return
	}
	s, ok := a.coordOn(w)
	if !ok {
		return
	}
	list, err := s.Seats()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat registry could not be read"})
		return
	}
	out := make([]peerSeatView, 0, len(list))
	for _, e := range list {
		out = append(out, safePeerSeat(a.nodeName(), e))
	}
	writeJSON(w, http.StatusOK, peerSeatListResponse{Node: a.nodeName(), Seats: out, ProviderEditable: true})
}

func safePeerSeat(node string, e coord.ExternalSeat) peerSeatView {
	v := peerSeatView{
		Node: node, Provider: e.Provider, Callsign: e.Callsign, Kind: string(e.Kind), Running: e.Running,
		Since: e.Since, Halt: peerSafeText(e.Halt), Dead: e.Dead, Ready: e.Ready,
		LastNote: e.LastNote, LastAction: e.LastAction, Feed: e.Feed, Nudge: e.Nudge,
		Current: e.Current, Policy: peerSafePolicy(e.Policy), Status: peerSeatStatus(e),
	}
	if e.Queue != "" {
		v.QueueName = filepath.Base(e.Queue)
	}
	return v
}

func peerSeatStatus(e coord.ExternalSeat) string {
	if e.Kind == coord.KindGUI {
		return "state unknown"
	}
	switch {
	case !e.Running:
		return "no session"
	case e.Dead:
		return "session ended"
	case e.Halt != "":
		return "waiting for owner"
	case e.Ready:
		return "ready"
	default:
		return "working"
	}
}

func (a *API) peerSeatSave(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatManagerAuth(w, r)
	if !ok {
		return
	}
	s, ok := a.coordOn(w)
	if !ok {
		return
	}
	cs := r.PathValue("callsign")
	if strings.TrimSpace(cs) == "" {
		badRequest(w, "callsign", "the callsign is required")
		return
	}
	var body seatBody
	if !decodeBody(w, r, &body, false) {
		return
	}
	if body.Callsign != "" && body.Callsign != cs {
		badRequest(w, "callsign", "the path callsign and the body callsign differ")
		return
	}
	body.Callsign = cs
	// PUT and PATCH both preserve omitted registration fields. That keeps an
	// edit made from the Mac from clearing the owner's stored nudge policy, and
	// makes a retried partial request harmless. An explicit policy object still
	// replaces the policy.
	a.seatRegistryMu.Lock()
	defer a.seatRegistryMu.Unlock()
	existing, found, err := s.Seat(cs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat registry could not be read"})
		return
	}
	if r.Method == http.MethodPatch && !found {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such seat"})
		return
	}
	policyTemplatesProvided := body.Policy != nil && len(body.Policy.Templates) > 0
	if found {
		if body.Provider == nil {
			body.Provider = &existing.Provider
		}
		if body.Kind == "" {
			body.Kind = string(existing.Kind)
		}
		if body.Where == "" {
			body.Where = existing.Where
		}
		if body.QueueFile == "" {
			body.QueueFile = existing.QueueFile
		}
		if body.Policy == nil {
			p := existing.Policy
			body.Policy = &p
		}
	}
	if policyTemplatesProvided {
		badRequest(w, "policy", "custom nudge templates are not allowed")
		return
	}
	if body.QueueFile != "" && !queueFileInside(peerSeatQueueDir(s.Cfg), body.QueueFile) {
		badRequest(w, "queue_file", "queue_file must resolve inside the queue directory")
		return
	}
	entry := coord.RegistrySeat{Callsign: cs, Kind: coord.SeatKind(body.Kind), Where: body.Where, QueueFile: body.QueueFile}
	if body.Provider != nil {
		entry.Provider = *body.Provider
	}
	if body.Policy != nil {
		entry.Policy = *body.Policy
	}
	if err := entry.Validate(); err != nil {
		badRequest(w, "seat", peerSafeText(err.Error()))
		return
	}
	saved, err := s.SaveSeat(entry)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat registry could not be saved"})
		return
	}
	a.emit("seats.update", map[string]any{"seat": saved.Callsign, "peer": peer})
	writeJSON(w, http.StatusOK, a.peerSeatFor(s, saved.Callsign, saved))
}

func (a *API) peerSeatFor(s *coord.Service, cs string, fallback coord.RegistrySeat) peerSeatView {
	list, err := s.Seats()
	if err == nil {
		for _, e := range list {
			if e.Callsign == cs {
				return safePeerSeat(a.nodeName(), e)
			}
		}
	}
	return peerSeatView{Node: a.nodeName(), Provider: fallback.Provider, Callsign: cs, Kind: string(fallback.Kind), Policy: peerSafePolicy(fallback.Policy), Status: "registered"}
}

func (a *API) peerSeatDelete(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatManagerAuth(w, r)
	if !ok {
		return
	}
	s, ok := a.coordOn(w)
	if !ok {
		return
	}
	a.seatRegistryMu.Lock()
	defer a.seatRegistryMu.Unlock()
	cs := r.PathValue("callsign")
	if err := s.DeleteSeat(cs); err != nil {
		if errors.Is(err, coord.ErrUnknownSeat) {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "no such seat"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat registry could not be saved"})
		return
	}
	a.emit("seats.update", map[string]any{"seat": cs, "peer": peer})
	writeJSON(w, http.StatusOK, map[string]string{"deleted": cs})
}

func (a *API) peerSeatPause(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatManagerAuth(w, r)
	if !ok {
		return
	}
	s, ok := a.coordOn(w)
	if !ok {
		return
	}
	a.seatRegistryMu.Lock()
	defer a.seatRegistryMu.Unlock()
	var body struct {
		Paused bool `json:"paused"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	cs := r.PathValue("callsign")
	seat, err := s.PauseSeat(cs, body.Paused)
	if errors.Is(err, coord.ErrUnknownSeat) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such seat"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat registry could not be saved"})
		return
	}
	a.emit("seats.update", map[string]any{"seat": cs, "peer": peer})
	writeJSON(w, http.StatusOK, a.peerSeatFor(s, cs, seat))
}

func (a *API) peerSeatQueue(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.peerSeatManagerAuth(w, r); !ok {
		return
	}
	s, ok := a.coordOn(w)
	if !ok {
		return
	}
	cs := r.PathValue("callsign")
	registered, found, err := s.Seat(cs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat registry could not be read"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such seat"})
		return
	}
	queueDir := peerSeatQueueDir(s.Cfg)
	qPath := registered.QueueFile
	if strings.TrimSpace(qPath) == "" {
		if s.Cfg != nil {
			qPath = filepath.Join(strings.TrimRight(s.Cfg.QueueDir, "/"), cs+".md")
		}
	}
	candidate := qPath
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(queueDir, candidate)
	}
	candidate = filepath.Clean(candidate)
	if queueDir != "" && !queueFileInside(queueDir, candidate) {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "the seat queue is outside the queue directory"})
		return
	}
	text := ""
	if candidate != "" {
		b, err := os.ReadFile(candidate)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat queue could not be read"})
			return
		}
		if err == nil {
			text = string(b)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"callsign": cs, "text": text})
}

func (a *API) peerSeatNudge(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatManagerAuth(w, r)
	if !ok {
		return
	}
	s, ok := a.coordOn(w)
	if !ok {
		return
	}
	cs := r.PathValue("callsign")
	var body struct {
		RequestID string `json:"request_id"`
	}
	if !decodeBody(w, r, &body, true) {
		return
	}
	if !validPeerSeatRequestID(body.RequestID) {
		badRequest(w, "request_id", "request_id must be 32 lowercase hexadecimal characters")
		return
	}
	registered, found, err := s.Seat(cs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat registry could not be read"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such seat"})
		return
	}
	journal := a.peerSeatJournalFor()
	inboundHash, _ := a.deps.Store.InboundKeyHash(r.Context(), peer)
	ref := peerSeatRequestRef{direction: "incoming", peer: peer, id: body.RequestID, pairingID: sha256Hex(inboundHash)}
	receipt, replay, err := journal.begin(ref, cs, "nudge")
	if errors.Is(err, errPeerSeatRequestConflict) {
		writeJSON(w, http.StatusConflict, errorBody{Error: "that request id belongs to another seat or node"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the delivery receipt could not be read"})
		return
	}
	if replay {
		writeJSON(w, http.StatusOK, peerSeatResultFromReceipt(a.nodeName(), receipt))
		return
	}
	result := peerSeatReceipt{Peer: peer, ID: body.RequestID, Callsign: cs, Action: "nudge", Status: "failed", At: time.Now().UTC()}
	if registered.Policy.Paused {
		result.Status = "paused"
		result.Detail = "nudges are paused for this seat"
	} else if s.Watch == nil {
		result.Status = "failed"
		result.Detail = "the seat watcher is not configured"
	} else {
		outcome, nerr := s.Watch.NudgeNowResult(r.Context(), cs)
		result.Typed = outcome.Typed
		switch {
		case nerr == nil || outcome.Submitted:
			result.Status, result.Delivered = "delivered", true
			result.Detail = "the nudge text and Enter reached the seat"
			if nerr != nil {
				result.Detail = "the nudge text and Enter reached the seat; the confirmation Enter failed"
			}
		case errors.Is(nerr, seat.ErrHalted):
			result.Status, result.Detail = "halted", "the seat shows a halt text; nothing was typed"
		case errors.Is(nerr, mux.ErrNoSession):
			result.Status, result.Detail = "unavailable", "the seat's session is not running"
		case outcome.Typed:
			result.Status, result.Detail = "uncertain", "the nudge text was typed but Enter was not confirmed"
		default:
			result.Status, result.Detail = "failed", "the nudge could not be typed"
		}
	}
	_ = journal.finish(ref, result)
	writeJSON(w, http.StatusOK, peerSeatResultFromReceipt(a.nodeName(), result))
}

func peerSeatResultFromReceipt(node string, receipt peerSeatReceipt) peerSeatNudgeResult {
	return peerSeatNudgeResult{
		Node: node, Callsign: receipt.Callsign, RequestID: receipt.ID, Status: receipt.Status,
		Delivered: receipt.Delivered, Typed: receipt.Typed, Replayed: receipt.Replayed,
		Detail: receipt.Detail, At: receipt.At,
	}
}

func (a *API) peerSeatStages(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatAuth(w, r)
	if !ok {
		return
	}
	if a.deps.Engine == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "seat stages are unavailable"})
		return
	}
	list, err := a.deps.Engine.SeatStages(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat stages could not be read"})
		return
	}
	out := make([]peerSeatStageView, 0, len(list))
	for _, st := range list {
		project := st.Project
		if strings.TrimSpace(project) == "" {
			project = a.peerSeatStageProject(r.Context(), st.Stage)
		}
		allowed, err := a.deps.Store.PeerProjectAllowed(r.Context(), peer, project)
		if err != nil || !allowed {
			continue
		}
		v := peerSeatStageView{Stage: st.Stage, Project: project, Effort: st.Effort, Task: st.Task,
			Role: st.Role, Backend: st.Backend, APIType: st.APIType, Model: st.Model}
		if st.Waiting != nil {
			v.Waiting = &peerSeatNotice{Kind: st.Waiting.Kind, Message: peerSafeText(st.Waiting.Message), Since: st.Waiting.Since}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"node": a.nodeName(), "stages": out})
}

func (a *API) peerSeatStageShared(ctx context.Context, peer string, id int64) bool {
	if a.deps.Store == nil {
		return false
	}
	st, err := a.deps.Store.GetStage(ctx, id)
	if err != nil {
		return false
	}
	project := ""
	if st.Effort != 0 {
		p, err := a.deps.Store.GetEffortProject(ctx, st.Effort)
		if err != nil {
			return false
		}
		project = p
	} else if st.Attempt != 0 {
		if att, err := a.deps.Store.GetAttempt(ctx, st.Attempt); err == nil {
			if task, err := a.deps.Store.GetTask(ctx, att.Task); err == nil {
				var effort int64
				if err := a.deps.Store.DB().QueryRowContext(ctx, `SELECT effort FROM queues WHERE id = ?`, task.Queue).Scan(&effort); err == nil && effort != 0 {
					if p, err := a.deps.Store.GetEffortProject(ctx, effort); err == nil {
						project = p
					}
				}
			}
		}
	}
	allowed, err := a.deps.Store.PeerProjectAllowed(ctx, peer, project)
	return err == nil && allowed
}

func peerStageID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("stage"), 10, 64)
	if err != nil || id <= 0 {
		badRequest(w, "stage", "stage must be a positive stage id")
		return 0, false
	}
	return id, true
}

func (a *API) peerSeatStageAnswer(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatAuth(w, r)
	if !ok {
		return
	}
	if a.deps.Engine == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "seat stages are unavailable"})
		return
	}
	id, ok := peerStageID(w, r)
	if !ok {
		return
	}
	if !a.peerSeatStageShared(r.Context(), peer, id) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such stage"})
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		badRequest(w, "text", "the answer is empty")
		return
	}
	if err := a.deps.Engine.AnswerSeat(r.Context(), "peer:"+peer, id, body.Text); err != nil {
		writePeerSeatStageErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stage": id, "answered": true})
}

func (a *API) peerSeatStageCancel(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerSeatAuth(w, r)
	if !ok {
		return
	}
	if a.deps.Engine == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "seat stages are unavailable"})
		return
	}
	id, ok := peerStageID(w, r)
	if !ok {
		return
	}
	if !a.peerSeatStageShared(r.Context(), peer, id) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such stage"})
		return
	}
	if err := a.deps.Engine.CancelSeat(r.Context(), "peer:"+peer, id); err != nil {
		writePeerSeatStageErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stage": id, "cancelled": true})
}

func writePeerSeatStageErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such stage"})
	case errors.Is(err, engine.ErrNotSeat):
		writeJSON(w, http.StatusConflict, errorBody{Error: "the stage is not an open seat stage"})
	case errors.Is(err, mux.ErrNoSession):
		writeJSON(w, http.StatusConflict, errorBody{Error: "the seat's session is gone"})
	default:
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat did not accept the request"})
	}
}

func (a *API) peerSeatAuth(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !a.peersEnabled() || a.deps.Store == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return "", false
	}
	peer, ok := a.deps.Store.ValidateInboundKey(r.Context(), extractBearer(r))
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return "", false
	}
	return peer, true
}

func (a *API) peerSeatManagerAuth(w http.ResponseWriter, r *http.Request) (string, bool) {
	peer, ok := a.peerSeatAuth(w, r)
	if !ok {
		return "", false
	}
	deny := func() {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "seat-management access"})
	}
	// A disabled pairing stays forbidden.
	if a.deps.Store != nil {
		if p, err := a.deps.Store.GetPeer(r.Context(), peer); err == nil && !p.Enabled {
			deny()
			return "", false
		}
	}
	inboundHash, err := a.deps.Store.InboundKeyHash(r.Context(), peer)
	if err != nil {
		deny()
		return "", false
	}
	granted := false
	if a.deps.Coord != nil && a.deps.Coord.Cfg != nil {
		if a.deps.Coord.Cfg.PeerSeatManagers != nil {
			if a.deps.Coord.Cfg.PeerSeatManagers[peer] == seatPairingID(inboundHash) {
				granted = true
			}
		}
	}
	if !granted {
		deny()
		return "", false
	}
	return peer, true
}

func validPeerSeatRequestID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func newPeerSeatRequestID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// --- Mac-side proxy -------------------------------------------------------------------------

type peerSeatListResponse struct {
	ProviderEditable bool           `json:"provider_editable,omitempty"`
	Node             string         `json:"node"`
	Seats            []peerSeatView `json:"seats"`
}

type peerSeatStageListResponse struct {
	Node   string              `json:"node"`
	Stages []peerSeatStageView `json:"stages"`
}

func (a *API) peerProxy(w http.ResponseWriter, r *http.Request) (store.Peer, string, *peerclient.Client, bool) {
	if !a.peersEnabled() || a.deps.Store == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return store.Peer{}, "", nil, false
	}
	name := r.PathValue("name")
	p, err := a.deps.Store.GetPeer(r.Context(), name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such peer"})
		return store.Peer{}, "", nil, false
	}
	if !p.Enabled {
		writeJSON(w, http.StatusConflict, errorBody{Error: "the peer is disabled"})
		return store.Peer{}, "", nil, false
	}
	key, err := a.readPeerKey(name)
	if err != nil || key == "" {
		writeJSON(w, http.StatusConflict, errorBody{Error: "the peer has no outbound key"})
		return store.Peer{}, "", nil, false
	}
	return p, key, &peerclient.Client{Peer: p.Name, Timeout: 15 * time.Second, InsecureSkipVerify: p.InsecureSkipVerify}, true
}

func peerURL(p store.Peer, suffix string) string {
	return strings.TrimRight(p.BaseURL, "/") + suffix
}

func (a *API) peerSeatProxyList(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	var out peerSeatListResponse
	if err := client.Do(r.Context(), http.MethodGet, peerURL(p, "/api/peer/seats"), key, p.HostHeader, nil, &out); err != nil {
		writePeerSeatProxyErr(w, err)
		return
	}
	for i := range out.Seats {
		out.Seats[i].Node = p.Name
	}
	out.Node = p.Name
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxySave(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	raw, err := readPeerSeatBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "the seat body is too large or unreadable"})
		return
	}
	var declaration struct {
		Provider *string `json:"provider"`
	}
	if err := json.Unmarshal(raw, &declaration); err != nil {
		badRequest(w, "seat", "invalid seat input")
		return
	}
	if declaration.Provider != nil {
		var inventory peerSeatListResponse
		if err := client.Do(r.Context(), http.MethodGet, peerURL(p, "/api/peer/seats"), key, p.HostHeader, nil, &inventory); err != nil {
			writePeerSeatProxyErr(w, err)
			return
		}
		if !inventory.ProviderEditable {
			writeJSON(w, http.StatusConflict, errorBody{Error: "this peer cannot edit seat providers"})
			return
		}
	}
	var out peerSeatView
	method := r.Method
	suffix := "/api/peer/seats/" + url.PathEscape(r.PathValue("callsign"))
	if err := client.Do(r.Context(), method, peerURL(p, suffix), key, p.HostHeader, json.RawMessage(raw), &out); err != nil {
		writePeerSeatProxyErr(w, err)
		return
	}
	out.Node = p.Name
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxyDelete(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	suffix := "/api/peer/seats/" + url.PathEscape(r.PathValue("callsign"))
	var out map[string]string
	if err := client.Do(r.Context(), http.MethodDelete, peerURL(p, suffix), key, p.HostHeader, nil, &out); err != nil {
		writePeerSeatProxyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxyPause(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	raw, err := readPeerSeatBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "the pause body is too large or unreadable"})
		return
	}
	suffix := "/api/peer/seats/" + url.PathEscape(r.PathValue("callsign")) + "/pause"
	var out peerSeatView
	if err := client.Do(r.Context(), http.MethodPost, peerURL(p, suffix), key, p.HostHeader, json.RawMessage(raw), &out); err != nil {
		writePeerSeatProxyErr(w, err)
		return
	}
	out.Node = p.Name
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxyQueue(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	suffix := "/api/peer/seats/" + url.PathEscape(r.PathValue("callsign")) + "/queue"
	var out map[string]string
	if err := client.Do(r.Context(), http.MethodGet, peerURL(p, suffix), key, p.HostHeader, nil, &out); err != nil {
		writePeerSeatProxyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxyNudge(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	var body struct {
		RequestID string `json:"request_id"`
	}
	if !decodeBody(w, r, &body, true) {
		return
	}
	if body.RequestID == "" {
		body.RequestID = newPeerSeatRequestID()
	}
	if !validPeerSeatRequestID(body.RequestID) {
		badRequest(w, "request_id", "request_id must be 32 lowercase hexadecimal characters")
		return
	}
	cs := r.PathValue("callsign")
	journal := a.peerSeatJournalFor()
	ref := peerSeatRequestRef{direction: "outgoing", peer: p.Name, id: body.RequestID, pairingID: sha256Hex(sha256Hex(key))}
	receipt, replay, err := journal.begin(ref, cs, "nudge")
	if errors.Is(err, errPeerSeatRequestConflict) {
		writeJSON(w, http.StatusConflict, errorBody{Error: "that request id belongs to another seat or node"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the delivery receipt could not be read"})
		return
	}
	if replay && receipt.Status != "uncertain" {
		out := peerSeatResultFromReceipt(p.Name, receipt)
		writeJSON(w, http.StatusOK, out)
		return
	}

	suffix := "/api/peer/seats/" + url.PathEscape(cs) + "/nudge"
	var out peerSeatNudgeResult
	err = client.DoOnce(r.Context(), http.MethodPost, peerURL(p, suffix), key, p.HostHeader,
		map[string]string{"request_id": body.RequestID}, &out)
	if err != nil {
		if he, isHTTP := err.(*peerclient.HTTPError); isHTTP {
			if he.StatusCode == http.StatusForbidden {
				receipt.Status = "failed"
				receipt.Detail = "seat-management access"
				_ = journal.finish(ref, receipt)
				writeJSON(w, http.StatusForbidden, errorBody{Error: "seat-management access"})
				return
			}
			status, detail := "failed", "the peer refused the nudge"
			var remote map[string]any
			if json.Unmarshal([]byte(he.Body), &remote) == nil {
				if s, ok := remote["status"].(string); ok && s != "" {
					status = s
				}
				if e, ok := remote["error"].(string); ok && e != "" {
					detail = peerSafeText(e)
				}
			}
			receipt.Status, receipt.Detail = status, detail
			_ = journal.finish(ref, receipt)
			writeJSON(w, he.StatusCode, map[string]any{"error": detail, "status": status, "request_id": body.RequestID})
			return
		}
		receipt.Status = "uncertain"
		receipt.Detail = "the peer did not answer; delivery is uncertain"
		_ = journal.finish(ref, receipt)
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":  "the peer did not answer; delivery is uncertain; retry the same request_id to reconcile",
			"status": "uncertain", "request_id": body.RequestID,
		})
		return
	}
	out.Node = p.Name
	receipt.Status, receipt.Delivered, receipt.Typed, receipt.Detail, receipt.At = out.Status, out.Delivered, out.Typed, out.Detail, out.At
	_ = journal.finish(ref, receipt)
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxyStages(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	var out peerSeatStageListResponse
	if err := client.Do(r.Context(), http.MethodGet, peerURL(p, "/api/peer/seat-stages"), key, p.HostHeader, nil, &out); err != nil {
		writePeerSeatProxyErr(w, err)
		return
	}
	out.Node = p.Name
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxyStageAnswer(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	raw, err := readPeerSeatBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "the answer body is too large or unreadable"})
		return
	}
	suffix := "/api/peer/seat-stages/" + url.PathEscape(r.PathValue("stage")) + "/answer"
	var out map[string]any
	if err := client.Do(r.Context(), http.MethodPost, peerURL(p, suffix), key, p.HostHeader, json.RawMessage(raw), &out); err != nil {
		var he *peerclient.HTTPError
		if errors.As(err, &he) && he.StatusCode == http.StatusNotFound {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "no such stage"})
			return
		}
		writePeerSeatProxyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) peerSeatProxyStageCancel(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.peerProxy(w, r)
	if !ok {
		return
	}
	suffix := "/api/peer/seat-stages/" + url.PathEscape(r.PathValue("stage")) + "/cancel"
	var out map[string]any
	if err := client.Do(r.Context(), http.MethodPost, peerURL(p, suffix), key, p.HostHeader, map[string]any{}, &out); err != nil {
		var he *peerclient.HTTPError
		if errors.As(err, &he) && he.StatusCode == http.StatusNotFound {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "no such stage"})
			return
		}
		writePeerSeatProxyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func readPeerSeatBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return []byte("{}"), nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return []byte("{}"), nil
	}
	return b, nil
}

func writePeerSeatProxyErr(w http.ResponseWriter, err error) {
	var he *peerclient.HTTPError
	if errors.As(err, &he) {
		if he.StatusCode == http.StatusForbidden {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "seat-management access"})
			return
		}
		var body map[string]any
		if json.Unmarshal([]byte(he.Body), &body) == nil && body != nil {
			if e, ok := body["error"].(string); ok {
				body["error"] = peerSafeText(e)
			}
			writeJSON(w, he.StatusCode, body)
			return
		}
		writeJSON(w, he.StatusCode, errorBody{Error: "the peer refused the request"})
		return
	}
	writeJSON(w, http.StatusBadGateway, errorBody{Error: "the peer is offline or did not answer"})
}

func (a *API) peerSeatStageProject(ctx context.Context, id int64) string {
	if a.deps.Store == nil {
		return ""
	}
	st, err := a.deps.Store.GetStage(ctx, id)
	if err != nil {
		return ""
	}
	if st.Effort != 0 {
		if p, err := a.deps.Store.GetEffortProject(ctx, st.Effort); err == nil {
			return p
		}
		return ""
	}
	if st.Attempt != 0 {
		if att, err := a.deps.Store.GetAttempt(ctx, st.Attempt); err == nil {
			if task, err := a.deps.Store.GetTask(ctx, att.Task); err == nil {
				var effort int64
				if err := a.deps.Store.DB().QueryRowContext(ctx, `SELECT effort FROM queues WHERE id = ?`, task.Queue).Scan(&effort); err == nil && effort != 0 {
					if p, err := a.deps.Store.GetEffortProject(ctx, effort); err == nil {
						return p
					}
				}
			}
		}
	}
	return ""
}

func cleanQueueDir(dir string) string {
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return filepath.Clean(dir)
}

func peerSeatQueueDir(cfg *coord.Config) string {
	if cfg == nil {
		return ""
	}
	return cleanQueueDir(cfg.QueueDir)
}

func queueFileCandidate(queueDir, queueFile string) string {
	if strings.TrimSpace(queueFile) == "" {
		return ""
	}
	if filepath.IsAbs(queueFile) {
		return filepath.Clean(queueFile)
	}
	if queueDir == "" {
		if abs, err := filepath.Abs(queueFile); err == nil {
			return filepath.Clean(abs)
		}
		return filepath.Clean(queueFile)
	}
	return filepath.Clean(filepath.Join(queueDir, queueFile))
}

func queueFileInside(queueDir, queueFile string) bool {
	if strings.TrimSpace(queueFile) == "" {
		return true
	}
	if queueDir == "" {
		return false
	}
	cleanDir := cleanQueueDir(queueDir)
	candidate := queueFileCandidate(cleanDir, queueFile)
	rel, err := filepath.Rel(cleanDir, candidate)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(candidate); err == nil {
		resolvedDir := cleanDir
		if r, err := filepath.EvalSymlinks(cleanDir); err == nil {
			resolvedDir = r
		}
		rel2, err := filepath.Rel(resolvedDir, resolved)
		if err != nil || rel2 == ".." || strings.HasPrefix(rel2, ".."+string(filepath.Separator)) {
			return false
		}
	}
	return true
}


