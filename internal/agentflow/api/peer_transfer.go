// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

type moveScope struct {
	Request string `json:"request_id"`
	Project string `json:"project"`
	Effort  int64  `json:"effort,omitempty"`
	Preview bool   `json:"preview,omitempty"`
}
type moveEnvelope struct {
	ID, Request, Project, Predecessor, Base, Tip string
	Source                                       int64
	Pack                                         []byte
	Checkpoint                                   store.TransferCheckpoint
}
type moveAck struct {
	ID, Digest string
	Effort     int64
}
type moveRequirements struct {
	Project, Base string
	NeedsActive   bool
	MacGUI        bool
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
	allowed, err := a.deps.Store.PeerProjectAllowed(ctx, peer, project)
	return err == nil && allowed
}
func (a *API) peerMoveIdentity(r *http.Request) (string, bool) {
	if !a.peersEnabled() {
		return "", false
	}
	return a.deps.Store.ValidateInboundKey(r.Context(), extractBearer(r))
}
func (a *API) moveCall(ctx context.Context, name, path string, body, out any) error {
	peer, err := a.deps.Store.GetPeer(ctx, name)
	if err != nil || !peer.Enabled {
		return errors.New("peer disabled")
	}
	key, err := a.readPeerKey(name)
	if err != nil || key == "" {
		return errors.New("peer key unavailable")
	}
	client := peerclient.Client{StatusReadLimit: 65536, Peer: name, Timeout: 30 * time.Second, InsecureSkipVerify: peer.InsecureSkipVerify}
	return client.Do(ctx, "POST", strings.TrimRight(peer.BaseURL, "/")+"/api/peer/"+path, key, peer.HostHeader, body, out)
}
func macGUI(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "mac-only") || strings.Contains(text, "macos gui") || strings.Contains(text, "mac gui") || strings.Contains(text, "xcodebuild") || strings.Contains(text, "osascript")
}
func (a *API) disposition(ctx context.Context, req moveRequirements) moveDisposition {
	p, err := a.deps.Store.GetProject(ctx, req.Project)
	if err != nil {
		return moveDisposition{Blocker: "register the paired project"}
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
	if req.Base != "" {
		if !objectID.MatchString(req.Base) {
			return moveDisposition{Blocker: "invalid base"}
		}
		if _, err := revision(ctx, p.RepoPath, req.Base); err != nil {
			return moveDisposition{Blocker: "sync the pinned project base on the destination"}
		}
	}
	return moveDisposition{Compatible: true}
}
func (a *API) transferPreflight(w http.ResponseWriter, r *http.Request) {
	peer, ok := a.peerMoveIdentity(r)
	if !ok {
		http.Error(w, "denied", 403)
		return
	}
	var in moveRequirements
	if !moveJSON(w, r, 4096, &in) {
		return
	}
	if !a.moveAllowed(r.Context(), peer, in.Project) {
		http.Error(w, "denied", 403)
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
		case "finish or park the destination active effort", "Mac-only verification requires a Mac execution host", "sync the pinned project base on the destination":
			return errors.New(out.Blocker)
		}
		return errors.New("destination incompatible")
	}
	return nil
}
func (a *API) moveWork(w http.ResponseWriter, r *http.Request) {
	peer := r.PathValue("name")
	ctx := r.Context()
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.Subject == "" && p.Method == "apikey" || !(p.Method == "ldap" || p.Method == "admin_pin" || p.Method == "passkey" || p.Method == "apikey") || strings.HasPrefix(p.Subject, "peer:") || strings.HasPrefix(p.Subject, "seat:") || !a.peersEnabled() {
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
			if err != nil {
				writeJSON(w, 409, map[string]string{"error": err.Error(), "blocker": err.Error()})
				return
			}
		}
		if !found {
			if in.Effort != 0 {
				http.Error(w, "open effort not found", 404)
				return
			}
			if err = a.checkDestination(ctx, peer, moveRequirements{Project: in.Project}); err != nil {
				writeJSON(w, 409, map[string]string{"error": err.Error(), "blocker": err.Error()})
				return
			}
		}
	}
	if in.Preview {
		writeJSON(w, 200, moveDisposition{Compatible: true})
		return
	}
	if err := a.deps.Store.BeginMove(ctx, p.Subject, in.Request, peer, in.Project, in.Effort); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.syncPlacements(ctx, in.Request); err != nil {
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
	var placed bool
	if err := s.DB().QueryRowContext(ctx, "SELECT effort<>0 OR placed=1 FROM peer_moves WHERE id=?", d.Request).Scan(&placed); err != nil || !placed {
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
		if err = a.checkDestination(ctx, d.Peer, need); err != nil {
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
			out := moveEnvelope{ID: d.ID, Request: d.Request, Project: d.Project, Predecessor: d.Predecessor, Base: need.Base, Tip: tip, Source: d.Effort, Pack: pack, Checkpoint: cp}
			b, err := json.Marshal(out)
			if len(b) > maxMoveBody {
				return nil, "", store.ErrConflict
			}
			return b, moveDigest(b), err
		})
		if err != nil {
			block("checkpoint unavailable; inspect active work and linked efforts")
			return
		}
	}
	b, err := s.TransferPayload(ctx, d.ID)
	if err != nil {
		return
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
	if in.Predecessor != "" {
		pred, err := a.deps.Store.GetDelegation(ctx, in.Predecessor)
		if err != nil || pred.Direction != "out" || pred.Status != "running" || pred.Peer != peer || pred.Project != p.Slug || pred.RemoteEffort != in.Source || pred.BaseCommit != in.Base {
			http.Error(w, "handback identity mismatch", 409)
			return
		}
		old, err := a.deps.Store.GetEffort(ctx, pred.Effort)
		if err != nil || a.deps.Git.AttachReturnedBranch(ctx, p.RepoPath, p.Slug, fmt.Sprintf("effort-%d", pred.Effort), old.IntegrationBranch, branch) != nil {
			http.Error(w, "inspect the existing integration worktree", 409)
			return
		}
	}
	local, err := a.deps.Store.AcceptTransfer(ctx, d, digest, branch, in.Checkpoint)
	if err != nil {
		http.Error(w, "destination checkpoint conflict", 409)
		return
	}
	a.resumeTransfer(ctx, local, in.Project)
	writeJSON(w, 200, moveAck{in.ID, digest, local})
}
func (a *API) resumeTransfer(ctx context.Context, id int64, project string) {
	if a.deps.Engine == nil {
		return
	}
	ef, err := a.deps.Store.ActiveEffort(ctx, project)
	if err == nil && ef.ID == id && ef.RunState == model.RunRunning && a.deps.Engine.Runs().State(project) == model.RunStopped {
		_ = a.deps.Engine.Runs().Start(ctx, "peer-handoff", project)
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
		var ack struct{ ID string }
		if err = a.moveCall(ctx, p.Peer, "delegate/placement", p, &ack); err != nil || ack.ID != p.ID {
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
