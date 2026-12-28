// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

type moveScope struct {
	Pull      bool   `json:"pull,omitempty"`
	KeepLocal bool   `json:"keep_local,omitempty"`
	Request   string `json:"request_id"`
	Project   string `json:"project"`
	Effort    int64  `json:"effort,omitempty"`
	Preview   bool   `json:"preview,omitempty"`
}
type moveEnvelope struct {
	ID, Request, Project, Predecessor, Base, Tip string
	Source                                       int64
	Pack                                         []byte
	Checkpoint                                   store.TransferCheckpoint
	Start                                        bool // the owner sent this build to have it built
}
type moveAck struct {
	ID, Digest string
	Effort     int64
}
type moveRequirements struct {
	Project, Base string
	NeedsActive   bool
	MacGUI        bool
	Sources       []string `json:",omitempty"` // what its research reads outside the project
}
type moveDisposition struct {
	Blocker    string `json:"blocker,omitempty"`
	Compatible bool   `json:"compatible"`
}

func moveJSON(w http.ResponseWriter, r *http.Request, limit int64, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "invalid transfer body", 400)
		return false
	}
	return true
}
func (a *API) moveAllowed(ctx context.Context, peer, project string) bool {
	allowed, err := a.deps.Store.PeerTransferAllowed(ctx, peer, project)
	return err == nil && allowed
}
func (a *API) peerMoveIdentity(r *http.Request) (string, bool) {
	if !a.peersEnabled() {
		return "", false
	}
	return a.deps.Store.ValidateInboundKey(r.Context(), extractBearer(r))
}

// peerAnswerLimit is the most one node reads of what another one answers: a large build has hundreds of files.
const peerAnswerLimit = 4 << 20

func (a *API) moveCall(ctx context.Context, name, path string, body, out any) error {
	peer, err := a.deps.Store.GetPeer(ctx, name)
	if err != nil || !peer.Enabled {
		return errors.New("peer disabled")
	}
	key, err := a.readPeerKey(name)
	if err != nil || key == "" {
		return errors.New("peer key unavailable")
	}
	client := peerclient.Client{StatusReadLimit: peerAnswerLimit, Peer: name, Timeout: 30 * time.Second, InsecureSkipVerify: peer.InsecureSkipVerify}
	return client.Do(ctx, "POST", strings.TrimRight(peer.BaseURL, "/")+"/api/peer/"+path, key, peer.HostHeader, body, out)
}
func macGUI(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "mac-only") || strings.Contains(text, "macos gui") || strings.Contains(text, "mac gui") || strings.Contains(text, "xcodebuild") || strings.Contains(text, "osascript")
}

// What keeps a build away that the sending node can mend itself, by bringing the project (project_copy.go).
const (
	blockNoProject = "register the paired project"
	blockNoCommit  = "sync the pinned project base on the destination"
	blockNoSource  = "the project's research reads a folder that is not there: "
)

var errProjectMissing = errors.New("the project is not there yet")

func (a *API) disposition(ctx context.Context, req moveRequirements) moveDisposition {
	p, err := a.deps.Store.GetProject(ctx, req.Project)
	if err != nil {
		return moveDisposition{Blocker: blockNoProject}
	}
	if req.NeedsActive {
		if _, err := a.deps.Store.ActiveEffort(ctx, req.Project); err == nil {
			return moveDisposition{Blocker: "finish or park the destination active effort"}
		} else if !errors.Is(err, store.ErrNotFound) {
			return moveDisposition{Blocker: "destination state unavailable"}
		}
	}
	if req.MacGUI && !a.macMoveHost() {
		return moveDisposition{Blocker: "Mac-only verification requires a Mac execution host"}
	}
	if i := slices.IndexFunc(req.Sources, isMissing); i >= 0 {
		return moveDisposition{Blocker: blockNoSource + req.Sources[i]}
	}
	if req.Base != "" {
		if !objectID.MatchString(req.Base) {
			return moveDisposition{Blocker: "invalid base"}
		}
		if _, err := revision(ctx, p.RepoPath, req.Base); err != nil {
			return moveDisposition{Blocker: blockNoCommit}
		}
	}
	return moveDisposition{Compatible: true}
}
func (a *API) transferPreflight(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	var in moveRequirements
	if !moveJSON(w, r, 4096, &in) {
		return
	}
	writeJSON(w, 200, a.disposition(r.Context(), in))
}
func (a *API) transferRequirements(ctx context.Context, e model.Effort) (moveRequirements, string, error) {
	p, err := a.deps.Store.GetProject(ctx, e.Project)
	if err != nil {
		return moveRequirements{}, "", err
	}
	ref := e.BaseCommit
	if ref == "" {
		ref = p.BaseBranch
	}
	if ref == "" {
		ref = "HEAD"
	}
	base, err := revision(ctx, p.RepoPath, ref)
	if err != nil {
		return moveRequirements{}, "", err
	}
	need := moveRequirements{Project: e.Project, Base: base, NeedsActive: e.Status != "ready", MacGUI: macGUI(strings.Join(append(append([]string{}, p.FeedbackCmds...), p.DefinitionOfDone...), " "))}
	if err := a.deps.Store.TransferPortable(ctx, e.ID); err != nil {
		return need, "", err
	}
	q, err := a.deps.Store.GetQueue(ctx, e.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return need, "", err
	}
	// A build that is not planned yet may turn out to need research.
	if len(q.Tasks) == 0 || slices.ContainsFunc(q.Tasks, model.TaskDef.IsResearch) {
		need.Sources = p.Research.Read
	}
	for _, task := range q.Tasks {
		b, _ := json.Marshal(task)
		need.MacGUI = need.MacGUI || macGUI(string(b))
	}
	return need, p.RepoPath, nil
}
func (a *API) checkDestination(ctx context.Context, peer string, need moveRequirements) error {
	var out moveDisposition
	if a.moveCall(ctx, peer, "delegate/preflight", need, &out) != nil {
		return errors.New("check destination pairing and project grant")
	}
	if !out.Compatible {
		switch out.Blocker {
		case blockNoProject, blockNoCommit:
			return errProjectMissing
		case "finish or park the destination active effort", "Mac-only verification requires a Mac execution host":
			return errors.New(out.Blocker)
		}
		if strings.HasPrefix(out.Blocker, blockNoSource) {
			return errors.New(out.Blocker)
		}
		return errors.New("destination incompatible")
	}
	return nil
}

// readyDestination brings the project up to date on the other node and checks that the build can go there.
func (a *API) readyDestination(ctx context.Context, peer string, need moveRequirements) error {
	if err := a.bringProject(ctx, peer, need.Project, need.Base); err != nil {
		return err
	}
	return a.checkDestination(ctx, peer, need)
}

func (a *API) moveWork(w http.ResponseWriter, r *http.Request) {
	peer := r.PathValue("name")
	ctx := r.Context()
	actor, ok := a.moveOperator(r)
	if !ok {
		http.Error(w, "operator or agent authentication required", 403)
		return
	}
	var in moveScope
	if !moveJSON(w, r, 4096, &in) {
		return
	}
	if !validPeerName(peer) || !moveID.MatchString(in.Request) || in.Effort < 0 {
		http.Error(w, "invalid move", 400)
		return
	}
	if !a.moveAllowed(ctx, peer, in.Project) {
		http.Error(w, "project grant required", 403)
		return
	}
	if in.Pull {
		in.Pull = false
		var out remoteMoveResponse
		if err := a.moveCall(ctx, peer, "delegate/request", in, &out); err != nil {
			writeJSON(w, 503, map[string]string{"error": "check the source transfer grant and retry the same request"})
			return
		}
		if out.Code != 200 && out.Code != 202 && out.Code != 400 && out.Code != 403 && out.Code != 404 && out.Code != 409 && out.Code != 503 {
			http.Error(w, "invalid peer response", 502)
			return
		}
		if !json.Valid(out.Body) {
			http.Error(w, "invalid peer response", 502)
			return
		}
		writeJSON(w, out.Code, out.Body)
		return
	}
	a.moveFromHere(w, r, peer, actor, in)
}
func (a *API) moveFromHere(w http.ResponseWriter, r *http.Request, peer, actor string, in moveScope) {
	ctx := r.Context()
	if in.KeepLocal {
		if in.Preview || in.Effort <= 0 {
			http.Error(w, "select a draining effort", 400)
			return
		}
		if err := a.deps.Store.KeepDrainingEffort(ctx, peer, in.Project, in.Request, in.Effort); err != nil {
			writeErr(w, err)
			return
		}
		rows, err := a.deps.Store.TransferRows(ctx, in.Request)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 202, rows)
		return
	}
	var exists bool
	if err := a.deps.Store.DB().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM peer_moves WHERE id=?)", in.Request).Scan(&exists); err != nil {
		writeErr(w, err)
		return
	}
	if !exists || in.Preview {
		efforts, err := a.deps.Store.ListEfforts(ctx, in.Project)
		if err != nil {
			writeErr(w, err)
			return
		}
		found := false
		for _, e := range efforts {
			if in.Effort != 0 && e.ID != in.Effort || e.Status == "complete" || e.Status == "abandoned" {
				continue
			}
			found = true
			if in.Effort == 0 {
				fenced, err := a.deps.Store.TransferFenced(ctx, e.ID)
				if err != nil {
					writeErr(w, err)
					return
				}
				if fenced {
					continue
				}
			}
			need, _, err := a.transferRequirements(ctx, e)
			if err == nil {
				err = a.checkDestination(ctx, peer, need)
			}
			if err != nil && !errors.Is(err, errProjectMissing) {
				writeJSON(w, 409, map[string]string{"error": err.Error(), "blocker": err.Error()})
				return
			}
		}
		if !found {
			if in.Effort != 0 {
				http.Error(w, "open effort not found", 404)
				return
			}
			if err = a.checkDestination(ctx, peer, moveRequirements{Project: in.Project}); err != nil && !errors.Is(err, errProjectMissing) {
				writeJSON(w, 409, map[string]string{"error": err.Error(), "blocker": err.Error()})
				return
			}
		}
	}
	if in.Preview {
		writeJSON(w, 200, moveDisposition{Compatible: true})
		return
	}
	if err := a.deps.Store.BeginMove(ctx, actor, in.Request, peer, in.Project, in.Effort); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.syncPlacements(ctx, in.Request); err != nil && !errors.Is(err, errProjectMissing) {
		http.Error(w, "placement acknowledgment pending; retry the same request", 503)
		return
	}
	rows, err := a.deps.Store.TransferRows(ctx, in.Request)
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, d := range rows {
		a.advanceTransfer(ctx, d)
	}
	rows, err = a.deps.Store.TransferRows(ctx, in.Request)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 202, rows)
}
func moveDigest(body []byte) string { return fmt.Sprintf("%x", sha256.Sum256(body)) }
func (a *API) advanceTransfer(ctx context.Context, d store.Delegation) {
	if d.Status != "draining" && d.Status != "sending" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	s := a.deps.Store
	var named, placed bool // whether the move names this build, or is about the whole project and that has been told
	if err := s.DB().QueryRowContext(ctx, "SELECT effort<>0, placed=1 FROM peer_moves WHERE id=?", d.Request).Scan(&named, &placed); err != nil || !named && !placed {
		return
	}
	block := func(reason string) { _ = s.TransferBlocker(ctx, d.ID, reason) }
	if !a.moveAllowed(ctx, d.Peer, d.Project) {
		block("restore the project grant")
		return
	}
	if d.Status == "draining" {
		idle, err := s.TransferIdle(ctx, d.Effort)
		if err != nil || !idle {
			block("waiting for the current attempt or stage to finish")
			return
		}
		e, err := s.GetEffort(ctx, d.Effort)
		if err != nil {
			return
		}
		need, repo, err := a.transferRequirements(ctx, e)
		if err != nil {
			block("check the source repository and queue")
			return
		}
		if err = a.readyDestination(ctx, d.Peer, need); err != nil {
			block(err.Error())
			return
		}
		tip := need.Base
		if e.IntegrationBranch != "" {
			tip, err = revision(ctx, repo, "refs/heads/"+e.IntegrationBranch)
			if err != nil {
				block("restore the source integration branch")
				return
			}
		}
		if a.deps.Git != nil {
			dir, err := a.deps.Git.IntegrationPath(d.Project, fmt.Sprintf("effort-%d", d.Effort))
			if err != nil {
				block("invalid local integration checkout")
				return
			}
			if _, err = os.Stat(dir); err == nil {
				dirty, err := moveGit(ctx, dir, nil, "status", "--porcelain")
				if err != nil || dirty != "" {
					block("commit or preserve local integration checkout edits")
					return
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				block("check the source integration checkout")
				return
			}
		}
		scan, err := a.moveScanner(ctx)
		if err != nil || scan.checkObjects(ctx, repo, need.Base, tip) != nil {
			block("inspect outgoing artifacts for credentials or oversized objects")
			return
		}
		pack, err := transferPack(ctx, repo, need.Base, tip)
		if err != nil {
			block("cannot pack the pinned integration artifacts")
			return
		}
		err = s.FreezeTransfer(ctx, d, need.Base, func(cp store.TransferCheckpoint) ([]byte, string, error) {
			raw, err := json.Marshal(cp)
			if err != nil {
				return nil, "", err
			}
			if err = scan.check(raw); err != nil {
				return nil, "", err
			}
			out := moveEnvelope{ID: d.ID, Request: d.Request, Project: d.Project, Predecessor: d.Predecessor, Base: need.Base, Tip: tip, Source: d.Effort, Pack: pack, Checkpoint: cp, Start: named && e.RunState != model.RunPaused}
			b, err := json.Marshal(out)
			if len(b) > maxMoveBody {
				return nil, "", store.ErrConflict
			}
			return b, moveDigest(b), err
		})
		if err != nil {
			block("checkpoint unavailable; inspect credentials, size, active work and linked efforts")
			return
		}
	}
	b, err := s.TransferPayload(ctx, d.ID)
	if err != nil {
		return
	}
	if a.deps.Engine != nil {
		a.deps.Engine.Runs().RetireTransferred(ctx, d.Project, d.Effort, d.ID)
	}
	var ack moveAck
	if err = a.moveCall(ctx, d.Peer, "delegate", json.RawMessage(b), &ack); err != nil || ack.ID != d.ID || ack.Digest != moveDigest(b) || ack.Effort <= 0 {
		block("destination acknowledgment pending; retry the same move")
		return
	}
	_ = s.ConfirmTransfer(ctx, d, ack.Effort)
}
func (a *API) receiveMove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	peer, ok := a.peerMoveIdentity(r)
	if !ok {
		http.Error(w, "denied", 403)
		return
	}
	var in moveEnvelope
	if !moveJSON(w, r, maxMoveBody, &in) {
		return
	}
	if !a.moveAllowed(ctx, peer, in.Project) {
		http.Error(w, "denied", 403)
		return
	}
	if !moveID.MatchString(in.ID) || !moveID.MatchString(in.Request) || in.Predecessor != "" && !moveID.MatchString(in.Predecessor) || !objectID.MatchString(in.Base) || !objectID.MatchString(in.Tip) || in.Source <= 0 || len(in.Pack) > maxMovePack {
		http.Error(w, "invalid checkpoint identity", 400)
		return
	}
	b, _ := json.Marshal(in)
	digest := moveDigest(b)
	var ack moveAck
	err := a.deps.Store.DB().QueryRowContext(ctx, "SELECT id,digest,effort FROM delegations WHERE id=? AND direction='in' AND peer=? AND project=?", in.ID, peer, in.Project).Scan(&ack.ID, &ack.Digest, &ack.Effort)
	if err == nil {
		if ack.Digest != digest {
			http.Error(w, "changed checkpoint", 409)
			return
		}
		writeJSON(w, 200, ack)
		return
	}
	if err = in.Checkpoint.Validate(in.Source); err != nil {
		http.Error(w, "invalid checkpoint", 400)
		return
	}
	taskText, _ := json.Marshal(in.Checkpoint.Tables["tasks"])
	disp := a.disposition(ctx, moveRequirements{Project: in.Project, Base: in.Base, MacGUI: macGUI(string(taskText))})
	if !disp.Compatible {
		writeJSON(w, 409, disp)
		return
	}
	p, err := a.deps.Store.GetProject(ctx, in.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	scan, err := a.moveScanner(ctx)
	cpraw, _ := json.Marshal(in.Checkpoint)
	if err != nil || scan.check(cpraw) != nil {
		http.Error(w, "checkpoint requires credential review", 409)
		return
	}
	branch, err := installTransfer(ctx, a.deps.Git, scan, p.RepoPath, in.ID, in.Base, in.Tip, in.Pack)
	if err != nil {
		http.Error(w, "artifact verification failed", 409)
		return
	}
	d := store.Delegation{ID: in.ID, Request: in.Request, Peer: peer, Project: in.Project, SourceEffort: in.Source, Predecessor: in.Predecessor, BaseCommit: in.Base}
	var attach func() error
	if in.Predecessor != "" {
		pred, err := a.deps.Store.GetDelegation(ctx, in.Predecessor)
		if err != nil || pred.Direction != "out" || pred.Status != "running" || pred.Peer != peer || pred.Project != p.Slug || pred.RemoteEffort != in.Source || pred.BaseCommit != in.Base {
			http.Error(w, "handback identity mismatch", 409)
			return
		}
		idle, err := a.deps.Store.TransferIdle(ctx, pred.Effort)
		if err != nil || !idle {
			http.Error(w, "wait for local result verification", 409)
			return
		}
		old, err := a.deps.Store.GetEffort(ctx, pred.Effort)
		if err != nil {
			writeErr(w, err)
			return
		}
		attach = func() error {
			return a.deps.Git.AttachReturnedBranch(ctx, p.RepoPath, p.Slug, fmt.Sprintf("effort-%d", pred.Effort), old.IntegrationBranch, branch)
		}

	}
	local, err := a.deps.Store.AcceptTransfer(ctx, d, digest, branch, in.Checkpoint, attach)
	if err != nil {
		http.Error(w, "destination checkpoint conflict", 409)
		return
	}
	a.resumeTransfer(ctx, local, in.Project)
	if in.Start {
		a.startArrived(ctx, local, in.Project)
	}
	writeJSON(w, 200, moveAck{in.ID, digest, local})
}

// startArrived starts a build that was sent here to be built, when its tasks are agreed and nothing else runs.
func (a *API) startArrived(ctx context.Context, id int64, project string) {
	ef, err := a.deps.Store.GetEffort(ctx, id)
	if err != nil || a.deps.Engine == nil || ef.RunState == model.RunRunning {
		return
	}
	if err := a.deps.Engine.Runs().Start(ctx, "peer-handoff", project); err != nil {
		log.Printf("agentflow: starting %s, which another node sent: %v", project, err)
	}
}

func (a *API) resumeTransfer(ctx context.Context, id int64, project string) {
	if a.deps.Engine == nil {
		return
	}
	ef, err := a.deps.Store.GetEffort(ctx, id)
	if err == nil && ef.Project == project && ef.RunState == model.RunRunning && a.deps.Engine.Runs().State(project) == model.RunStopped {
		_ = a.deps.Engine.Runs().StartEffort(ctx, "peer-handoff", project, id)
	}
}
func (a *API) recoverMoves(ctx context.Context) {
	_ = a.syncPlacements(ctx, "")
	if a.deps.Engine != nil {
		rs, err := a.deps.Store.DB().QueryContext(ctx, "SELECT DISTINCT e.id,e.project FROM efforts e JOIN delegations d ON d.effort=e.id WHERE d.direction='in' AND d.status='running' AND e.execution_peer='' AND e.run_state='running'")
		if err == nil {
			var list []model.Effort
			for rs.Next() {
				var e model.Effort
				if rs.Scan(&e.ID, &e.Project) == nil {
					list = append(list, e)
				}
			}
			rs.Close()
			for _, e := range list {
				a.resumeTransfer(ctx, e.ID, e.Project)
			}
		}
	}
	rows, err := a.deps.Store.TransferRows(ctx, "")
	if err != nil {
		return
	}
	for _, d := range rows {
		a.advanceTransfer(ctx, d)
	}
}

func (a *API) syncPlacements(ctx context.Context, request string) error {
	pending, err := a.deps.Store.PendingPlacements(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, p := range pending {
		if request != "" && p.ID != request {
			continue
		}
		if !a.moveAllowed(ctx, p.Peer, p.Project) {
			failed = store.ErrConflict
			continue
		}
		if errors.Is(a.checkDestination(ctx, p.Peer, moveRequirements{Project: p.Project}), errProjectMissing) && a.bringProject(ctx, p.Peer, p.Project, "") != nil {
			failed = errProjectMissing
			continue
		}
		var ack struct{ ID string }
		if err = a.moveCall(ctx, p.Peer, "delegate/placement", p, &ack); err != nil || ack.ID != p.ID {
			var he *peerclient.HTTPError
			if errors.As(err, &he) && he.StatusCode == 409 {
				if err = a.deps.Store.RejectPlacement(ctx, p.ID); err != nil {
					return err
				}
			}
			failed = store.ErrConflict
			continue
		}
		if _, err = a.deps.Store.DB().ExecContext(ctx, "UPDATE peer_moves SET placed=1 WHERE id=?", p.ID); err != nil {
			return err
		}
	}
	return failed
}
func (a *API) receivePlacement(w http.ResponseWriter, r *http.Request) {
	name, ok := a.peerMoveIdentity(r)
	if !ok {
		http.Error(w, "denied", 403)
		return
	}
	var p store.ProjectPlacement
	if !moveJSON(w, r, 4096, &p) {
		return
	}
	if !moveID.MatchString(p.ID) || !a.moveAllowed(r.Context(), name, p.Project) {
		http.Error(w, "denied", 403)
		return
	}
	p.Peer = name
	if err := a.deps.Store.RecordPlacement(r.Context(), p); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"ID": p.ID})
}

func (a *API) macMoveHost() bool {
	if a.transferOS != "" {
		return a.transferOS == "darwin"
	}
	return runtime.GOOS == "darwin"
}

func (a *API) moveOperator(r *http.Request) (string, bool) {
	if !a.peersEnabled() {
		return "", false
	}
	p, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		// An open module (no auth gate, a trusted LAN) passes every request without a principal:
		// the operator is anonymous, as for every other operator action.
		return anonymousActor, true
	}
	switch p.Method {
	case "ldap", "admin_pin", "passkey":
		return p.Subject, true
	case "apikey":
		return p.Subject, p.Subject != "" && !strings.HasPrefix(p.Subject, "peer:") && !strings.HasPrefix(p.Subject, "seat:")
	}
	return "", false
}
func (a *API) transferAccess(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.moveOperator(r)
	if !ok {
		http.Error(w, "denied", 403)
		return
	}
	var in struct {
		Allowed bool `json:"allowed"`
	}
	if !moveJSON(w, r, 512, &in) {
		return
	}
	if err := a.deps.Store.SetPeerTransferAccess(r.Context(), actor, r.PathValue("name"), r.PathValue("slug"), in.Allowed); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, in)
}

type remoteMoveResponse struct {
	Code int
	Body json.RawMessage
}
type moveWriter struct {
	bytes.Buffer
	header http.Header
	code   int
}

func (w *moveWriter) Header() http.Header  { return w.header }
func (w *moveWriter) WriteHeader(code int) { w.code = code }
func (a *API) requestedMove(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerMoveIdentity(r)
	if !ok {
		http.Error(w, "denied", 403)
		return
	}
	var in moveScope
	if !moveJSON(w, r, 4096, &in) {
		return
	}
	if !a.moveAllowed(r.Context(), peer, in.Project) || !moveID.MatchString(in.Request) || in.Effort < 0 || in.Pull {
		http.Error(w, "denied", 403)
		return
	}
	cap := moveWriter{header: make(http.Header), code: 200}
	a.moveFromHere(&cap, r, peer, "peer:"+peer, in)
	body := cap.Bytes()
	if !json.Valid(body) {
		body, _ = json.Marshal(map[string]string{"error": http.StatusText(cap.code)})
	}
	writeJSON(w, 200, remoteMoveResponse{cap.code, body})
}
