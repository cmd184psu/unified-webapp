package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/peerresult"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func (a *API) registerPeerResults(mux muxer) {
	mux.HandleFunc("GET /api/peer/results/{id}/{view}", a.peerResultRead)
	mux.HandleFunc("GET /api/projects/{slug}/efforts/{id}/peer-result", a.effortPeerResult)
	mux.HandleFunc("POST /api/projects/{slug}/efforts/{id}/peer-result/{delegation}/retry", a.retryPeerResult)
	mux.HandleFunc("POST /api/projects/{slug}/efforts/{id}/peer-result/dependencies", a.linkPeerResultDependency)
}

func (a *API) scopedPeerResult(w http.ResponseWriter, r *http.Request, direction string) (store.PeerResultDelegation, bool) {
	missing := func() (store.PeerResultDelegation, bool) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "result unavailable"})
		return store.PeerResultDelegation{}, false
	}
	if !a.peersEnabled() || !a.deps.Store.PeerResultPollReady() {
		return missing()
	}
	s := a.deps.Store
	peer, ok := s.ValidateInboundKey(r.Context(), extractBearer(r))
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return store.PeerResultDelegation{}, false
	}
	d, err := s.PeerResultDelegation(r.Context(), r.PathValue("id"))
	if err != nil || d.Peer != peer || d.Direction != direction || (d.Status != "running" && !(d.Status == "returned" && direction == "out")) {
		return missing()
	}
	allowed, err := s.PeerResultGrant(r.Context(), peer, d.Project)
	if err != nil || !allowed {
		return missing()
	}
	return d, true
}

func (a *API) peerResultRead(w http.ResponseWriter, r *http.Request) {
	view := r.PathValue("view")
	switch view {
	case "receipt":
		d, ok := a.scopedPeerResult(w, r, "out")
		if !ok {
			return
		}
		receipt, err := a.deps.Store.GetPeerResult(r.Context(), d.ID)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, store.PeerResultView{State: store.PeerResultWaiting})
			return
		}
		if err != nil || receipt.Peer != d.Peer || receipt.Effort != d.Effort || receipt.Project != d.Project ||
			receipt.RemoteEffort != d.RemoteEffort || receipt.BaseCommit != d.BaseCommit {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "result unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, store.PeerResultView{State: receipt.State, Blocker: receipt.Blocker, Commit: receipt.IntegratedCommit})
	case "manifest", "bundle":
		d, ok := a.scopedPeerResult(w, r, "in")
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		a.servePeerResult(ctx, w, r, d, view)
	default:
		writeJSON(w, http.StatusNotFound, errorBody{Error: "result unavailable"})
	}
}

func (a *API) effortPeerResult(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.ownerResultEffort(w, r)
	if !ok {
		return
	}
	view, err := a.deps.Store.EffortPeerResult(r.Context(), ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) ownerResultEffort(w http.ResponseWriter, r *http.Request) (model.Effort, bool) {
	if token := extractBearer(r); token != "" {
		if _, ok := a.deps.Store.ValidateInboundKey(r.Context(), token); ok {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "operator access required"})
			return model.Effort{}, false
		}
	}
	return a.loadEffort(w, r)
}

func (a *API) retryPeerResult(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.ownerResultEffort(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s := a.deps.Store
	result, err := s.GetPeerResult(ctx, r.PathValue("delegation"))
	if err != nil || result.Effort != ef.ID || result.Project != ef.Project {
		writeErr(w, store.ErrNotFound)
		return
	}
	allowed, err := s.PeerResultAuthorized(ctx, result.PeerResultBinding)
	if err != nil || !allowed {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "result policy refused this retry"})
		return
	}
	if err := s.RetryPeerResult(ctx, result.Delegation, time.Now()); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, store.PeerResultView{State: store.PeerResultReceived})
}

func (a *API) servePeerResult(ctx context.Context, w http.ResponseWriter, r *http.Request, d store.PeerResultDelegation, view string) {
	if a.deps.Git == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "result unavailable"})
		return
	}
	m, dir, err := a.buildPeerResult(ctx, d)
	if err != nil {
		if view == "manifest" && m.Identity.Delegation == d.ID {
			writeJSON(w, http.StatusOK, peerresult.Manifest{Protocol: peerresult.Protocol,
				Identity: m.Identity, State: store.PeerResultFinished})
			return
		}
		writeJSON(w, http.StatusConflict, errorBody{Error: "reviewed evidence unavailable"})
		return
	}
	if view == "manifest" {
		writeJSON(w, http.StatusOK, m)
		return
	}
	if m.State != store.PeerResultReviewed || m.BundleSHA256 == peerresult.EmptyBundleSHA256 {
		writeJSON(w, http.StatusConflict, errorBody{Error: "reviewed evidence unavailable"})
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		writeJSON(w, http.StatusConflict, errorBody{Error: "result artifact unavailable"})
		return
	}
	defer root.Close()
	file, err := root.Open("result.bundle")
	if err != nil {
		writeJSON(w, http.StatusConflict, errorBody{Error: "result artifact unavailable"})
		return
	}
	defer file.Close()
	fi, err := file.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.Size() > peerresult.MaxBundle {
		writeJSON(w, http.StatusConflict, errorBody{Error: "result artifact unavailable"})
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	http.ServeContent(w, r, "result.bundle", fi.ModTime(), file)
}

func (a *API) buildPeerResult(ctx context.Context, d store.PeerResultDelegation) (peerresult.Manifest, string, error) {
	s := a.deps.Store
	ef, err := s.GetEffort(ctx, d.Effort)
	if err != nil || ef.Project != d.Project || ef.Status != model.EffortComplete {
		return peerresult.Manifest{}, "", store.ErrConflict
	}
	hash, err := s.ApprovedQueueHash(ctx, d.Effort)
	if err != nil {
		return peerresult.Manifest{}, "", err
	}
	identity := peerresult.Identity{Delegation: d.ID, Project: d.Project, SourceEffort: d.SourceEffort,
		RemoteEffort: d.Effort, BaseCommit: d.BaseCommit, QueueHash: hash}
	m := peerresult.Manifest{Protocol: peerresult.Protocol, Identity: identity, State: store.PeerResultFinished}
	parent := peerresult.Folder(a.dataDir())
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return m, "", err
	}
	dir := peerresult.ExportDir(a.dataDir(), d.ID)
	if data, err := peerresult.Read(dir); err == nil {
		var saved peerresult.Manifest
		if json.Unmarshal(data, &saved) == nil && saved.Protocol == peerresult.Protocol && saved.Identity == identity {
			return saved, dir, nil
		}
		return m, "", store.ErrConflict
	}
	proj, err := s.GetProject(ctx, d.Project)
	if err != nil {
		return m, "", err
	}
	m.Tasks, err = a.peerTaskProofs(ctx, ef.ID)
	if err != nil {
		return m, "", err
	}
	if len(m.Tasks) == 0 {
		return m, "", nil
	}
	m.Commit, err = a.deps.Git.HeadOfBranch(ctx, proj.RepoPath, ef.IntegrationBranch)
	if err != nil {
		return m, "", err
	}
	tmp, err := os.MkdirTemp(parent, ".result-")
	if err != nil {
		return m, "", err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "result.bundle")
	audit, err := a.peerResultObjectAudit(ctx)
	if err != nil {
		return m, "", err
	}
	if m.Commit == d.BaseCommit {
		m.BundleSHA256 = peerresult.EmptyBundleSHA256
	} else {
		if err := a.deps.Git.ScanPeerResultObjects(ctx, proj.RepoPath, d.BaseCommit, m.Commit, audit); err != nil {
			return m, "", err
		}
		if err := a.deps.Git.CreatePeerResultBundle(ctx, proj.RepoPath, file, m.Commit, d.BaseCommit); err != nil {
			return m, "", err
		}
		m.BundleSHA256, err = hashPeerResultFile(file)
		if err != nil {
			return m, "", err
		}
	}
	m.State = store.PeerResultReviewed
	data, err := json.Marshal(m)
	if err != nil || len(data) > peerresult.MaxManifest || audit(data) != nil {
		return m, "", peerresult.ErrEvidence
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), data, 0o600); err != nil {
		return m, "", err
	}
	if err := os.Rename(tmp, dir); err != nil {
		existing, rerr := peerresult.Read(dir)
		var published peerresult.Manifest
		if rerr != nil || json.Unmarshal(existing, &published) != nil ||
			published.Protocol != peerresult.Protocol || published.Identity != m.Identity ||
			published.State != store.PeerResultReviewed || published.Commit != m.Commit {
			return m, "", err
		}
		return published, dir, nil
	}
	return m, dir, nil
}

// peerTaskProofs are the tasks this node has built, also those it had to add, with who checked them.
func (a *API) peerTaskProofs(ctx context.Context, effort int64) ([]peerresult.TaskProof, error) {
	inputs, err := a.deps.Store.TaskInputs(ctx, effort)
	if err != nil {
		return nil, err
	}
	tasks, err := a.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return nil, err
	}
	if len(tasks) > peerresult.MaxTasks {
		return nil, peerresult.ErrEvidence
	}
	defs := map[string]model.Task{}
	for _, t := range tasks {
		defs[t.Key] = t
	}
	var out []peerresult.TaskProof
	for _, in := range inputs {
		if in.Overridden {
			continue
		}
		if p, built := proofOf(in); built {
			p.Group, p.Files = defs[in.Key].Cluster, defs[in.Key].FilesTouched
			out = append(out, p)
		}
	}
	slices.SortFunc(out, byTask)
	return out, nil
}

func byTask(a, b peerresult.TaskProof) int { return strings.Compare(a.Task, b.Task) }

// proofOf names the stages that passed a task. It says false for a task this node did not merge: one that came
// along finished has no merge report here.
func proofOf(t model.TaskInput) (peerresult.TaskProof, bool) {
	for _, attempt := range t.Attempts {
		if attempt.Outcome != model.OutcomePassed {
			continue
		}
		p := peerresult.TaskProof{Task: t.Key, WorkerModel: attempt.WorkerModel}
		for _, st := range t.Stages {
			if st.Attempt == attempt.ID && st.Outcome == "pass" {
				addProof(&p, st)
			}
		}
		if p.Merge != 0 {
			return p, true
		}
	}
	return peerresult.TaskProof{}, false
}

func addProof(p *peerresult.TaskProof, st model.Stage) {
	switch st.Role {
	case "verify":
		if p.Verify == 0 {
			p.Verify = st.ID
		}
	case "reviewer":
		p.Review, p.ReviewerModel = st.ID, st.Model
	case "merge":
		var report struct {
			Commit string               `json:"commit"`
			Report *verify.VerifyReport `json:"report"`
		}
		if json.Unmarshal(st.Parsed, &report) == nil && report.Report != nil && (report.Report.Pass || len(report.Report.Checks) == 0) {
			p.Merge, p.Commit = st.ID, report.Commit
		}
	}
}

func hashPeerResultFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, peerresult.MaxBundle+1))
	if err != nil || n == 0 || n > peerresult.MaxBundle {
		return "", peerresult.ErrEvidence
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (a *API) peerResultClient(ctx context.Context, d store.PeerResultDelegation) (store.Peer, string, *peerclient.Client, error) {
	p, err := a.deps.Store.GetPeer(ctx, d.Peer)
	if err != nil || !p.Enabled {
		return p, "", nil, store.ErrNotFound
	}
	key, err := a.readPeerKey(d.Peer)
	if err != nil || key == "" {
		return p, "", nil, store.ErrNotFound
	}
	return p, key, &peerclient.Client{Peer: p.Name, Timeout: 30 * time.Second, InsecureSkipVerify: p.InsecureSkipVerify}, nil
}

func peerResultURL(p store.Peer, d store.PeerResultDelegation, view string) string {
	return strings.TrimRight(p.BaseURL, "/") + "/api/peer/results/" + d.ID + "/" + view
}

// PollPeerResults walks bounded pages of the two directions. A failure to
// contact one peer never abandons its execution or result ownership.
func (a *API) PollPeerResults(ctx context.Context) {
	a.resultPollMu.Lock()
	defer a.resultPollMu.Unlock()
	s := a.deps.Store
	if s == nil || a.deps.Git == nil || !a.peersEnabled() || !s.PeerResultPollReady() {
		return
	}
	for i, direction := range []string{"out", "in"} {
		rows, err := s.PeerResultDelegations(ctx, direction, a.resultCursor[i], 8)
		if err != nil {
			continue
		}
		if len(rows) < 8 {
			a.resultCursor[i] = ""
		} else {
			a.resultCursor[i] = rows[len(rows)-1].ID
		}
		for _, d := range rows {
			if ctx.Err() != nil {
				return
			}
			allowed, err := s.PeerResultGrant(ctx, d.Peer, d.Project)
			if err != nil || !allowed || !store.ValidPeerResultID(d.ID) {
				continue
			}
			run, cancel := context.WithTimeout(ctx, 40*time.Second)
			if direction == "out" {
				_ = a.pullPeerResult(run, d)
			} else {
				_ = a.pullPeerReceipt(run, d)
			}
			cancel()
		}
	}
}

func (a *API) pullPeerReceipt(ctx context.Context, d store.PeerResultDelegation) error {
	p, key, c, err := a.peerResultClient(ctx, d)
	if err != nil {
		return err
	}
	var data bytes.Buffer
	if err := c.GetBounded(ctx, peerResultURL(p, d, "receipt"), key, p.HostHeader, &data, 4096); err != nil {
		return err
	}
	var view store.PeerResultView
	if err := json.Unmarshal(data.Bytes(), &view); err != nil {
		return peerresult.ErrEvidence
	}
	return a.deps.Store.MirrorPeerResult(ctx, d, view, time.Now())
}

func (a *API) ensurePeerResultBinding(ctx context.Context, d store.PeerResultDelegation) (store.PeerResultBinding, []string, error) {
	s := a.deps.Store
	hash, err := s.ApprovedQueueHash(ctx, d.Effort)
	if err != nil {
		return store.PeerResultBinding{}, nil, err
	}
	b := store.PeerResultBinding{Delegation: d.ID, Peer: d.Peer, Project: d.Project, Effort: d.Effort,
		RemoteEffort: d.RemoteEffort, BaseCommit: d.BaseCommit, QueueHash: hash}
	r, err := s.GetPeerResult(ctx, d.ID)
	if err == nil && r.PeerResultBinding != b {
		if r.State == store.PeerResultReviewed || r.State == store.PeerResultFinished || r.State == store.PeerResultWaiting {
			_ = s.BlockPeerResult(ctx, d.ID, store.PeerResultPolicy, time.Now())
		}
		return b, nil, store.ErrConflict
	}
	if errors.Is(err, store.ErrNotFound) {
		set, err := s.EffectiveSettings(ctx, d.Project)
		if err != nil {
			return b, nil, err
		}
		status, err := s.TaskStatuses(ctx, d.Effort, model.Limits{MaxAttempts: set.MaxAttempts, StuckThreshold: set.StuckThreshold, MaxInfraRetries: set.MaxInfraRetries})
		if err != nil {
			return b, nil, err
		}
		tasks, err := s.ListTasks(ctx, d.Effort)
		if err != nil {
			return b, nil, err
		}
		var assigned []int64
		for _, t := range tasks {
			if !status[t.Key].Done() {
				assigned = append(assigned, t.ID)
			}
		}
		if len(assigned) == 0 || len(assigned) > peerresult.MaxTasks {
			return b, nil, peerresult.ErrEvidence
		}
		if err := s.BindPeerResult(ctx, b, assigned, nil, time.Now()); err != nil {
			return b, nil, err
		}
	} else if err != nil {
		return b, nil, err
	}
	ids, err := s.PeerResultAssignedTasks(ctx, d.ID)
	if err != nil {
		return b, nil, err
	}
	keys := make([]string, 0, len(ids))
	for _, id := range ids {
		t, err := s.GetTask(ctx, id)
		if err != nil {
			return b, nil, err
		}
		keys = append(keys, t.Key)
	}
	return b, keys, nil
}

func (a *API) pullPeerResult(ctx context.Context, d store.PeerResultDelegation) error {
	s := a.deps.Store
	b, assigned, err := a.ensurePeerResultBinding(ctx, d)
	if err != nil {
		return err
	}
	proj, err := s.GetProject(ctx, b.Project)
	if err != nil {
		return err
	}
	received := peerresult.ReceivedDir(a.dataDir(), d.ID)
	if cached, err := peerresult.Read(received); err == nil {
		var m peerresult.Manifest
		if json.Unmarshal(cached, &m) != nil {
			return peerresult.ErrEvidence
		}
		ev, err := m.Validate(b, assigned, proj.AllowSameFamilyReview)
		if err != nil || m.State != store.PeerResultReviewed {
			return peerresult.ErrEvidence
		}
		if err := s.RecordPeerResult(ctx, b, ev, store.PeerResultReviewed, time.Now()); err != nil {
			return err
		}
		return a.peerResultReceived(ctx, b, ev)
	}
	p, key, c, err := a.peerResultClient(ctx, d)
	if err != nil {
		return err
	}
	var data bytes.Buffer
	if err := c.GetBounded(ctx, peerResultURL(p, d, "manifest"), key, p.HostHeader, &data, peerresult.MaxManifest); err != nil {
		return err
	}
	var m peerresult.Manifest
	if err := json.Unmarshal(data.Bytes(), &m); err != nil {
		return peerresult.ErrEvidence
	}
	ev, err := m.Validate(b, assigned, proj.AllowSameFamilyReview)
	if err != nil {
		// Only the currently authorized peer can report a terminal but
		// incomplete result. Do not record untrusted identity or details.
		if m.Protocol == peerresult.Protocol && m.Identity == peerresult.FromBinding(b) {
			_ = s.BlockPeerResult(ctx, d.ID, store.PeerResultEvidence, time.Now())
		}
		return err
	}
	if m.State == store.PeerResultFinished {
		if err := s.RecordPeerResult(ctx, b, ev, store.PeerResultFinished, time.Now()); err != nil {
			return err
		}
		return s.BlockPeerResult(ctx, d.ID, store.PeerResultEvidence, time.Now())
	}
	if err := s.RecordPeerResult(ctx, b, ev, store.PeerResultReviewed, time.Now()); err != nil {
		return err
	}
	if err := a.importPeerResult(ctx, d, b, ev, m, c, p, key); err != nil {
		return errors.Join(err, s.BlockPeerResult(ctx, d.ID, store.PeerResultEvidence, time.Now()))
	}
	allowed, err := s.PeerResultAuthorized(ctx, b)
	if err != nil || !allowed {
		return errors.Join(err, store.ErrConflict)
	}
	return a.peerResultReceived(ctx, b, ev)
}

// peerResultReceived records that a result is here and has the engine merge it now, not on its next round.
func (a *API) peerResultReceived(ctx context.Context, b store.PeerResultBinding, ev store.PeerResultEvidenceID) error {
	if err := a.deps.Store.RecordPeerResult(ctx, b, ev, store.PeerResultReceived, time.Now()); err != nil {
		return err
	}
	if a.deps.Engine != nil {
		a.deps.Engine.Wake()
	}
	return nil
}

func (a *API) importPeerResult(ctx context.Context, d store.PeerResultDelegation, b store.PeerResultBinding,
	ev store.PeerResultEvidenceID, m peerresult.Manifest, c *peerclient.Client, p store.Peer, key string) error {
	parent := peerresult.Folder(a.dataDir())
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".receive-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	proj, err := a.deps.Store.GetProject(ctx, b.Project)
	if err != nil {
		return err
	}
	audit, err := a.peerResultObjectAudit(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := audit(body); err != nil {
		return err
	}
	if ev.BundleHash == peerresult.EmptyBundleSHA256 {
		if err := a.deps.Git.PinUnchangedPeerResult(ctx, proj.RepoPath, b.Delegation, b.BaseCommit); err != nil {
			return err
		}
	} else if err := a.downloadPeerResult(ctx, d, b, ev, m, c, p, key, filepath.Join(tmp, "result.bundle"), proj.RepoPath, audit); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), body, 0o600); err != nil {
		return err
	}
	dir := peerresult.ReceivedDir(a.dataDir(), d.ID)
	if err := os.Rename(tmp, dir); err != nil {
		existing, rerr := peerresult.Read(dir)
		if rerr != nil || !bytes.Equal(existing, body) {
			return err
		}
	}
	return nil
}

func (a *API) downloadPeerResult(ctx context.Context, d store.PeerResultDelegation, b store.PeerResultBinding,
	ev store.PeerResultEvidenceID, m peerresult.Manifest, c *peerclient.Client, p store.Peer, key, bundle, repo string, audit func([]byte) error) error {
	f, err := os.OpenFile(bundle, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = c.GetBounded(ctx, peerResultURL(p, d, "bundle"), key, p.HostHeader, io.MultiWriter(f, h), peerresult.MaxBundle)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != ev.BundleHash {
		return peerresult.ErrEvidence
	}
	ancestry := make([]string, 0, len(m.Tasks))
	for _, proof := range m.Tasks {
		ancestry = append(ancestry, proof.Commit)
	}
	return a.deps.Git.ImportPeerResult(ctx, repo, bundle, b.Delegation, ev.Commit, b.BaseCommit, ancestry, audit)
}

// The PEER-2 key-material protection runs on expanded objects, rather than
// attempting to find uncompressed strings in the wire bundle.
var resultSecretShape = regexp.MustCompile(`(?i)-----BEGIN [^-]*PRIVATE KEY-----|github_pat_[a-z0-9_]{20,}|gh[pousr]_[a-z0-9]{20,}|sk-[a-z0-9_-]{20,}`)

func (a *API) peerResultObjectAudit(ctx context.Context) (func([]byte) error, error) {
	var protected [][]byte
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range peers {
		if key, err := a.readPeerKey(p.Name); err == nil && len(key) >= 16 {
			protected = append(protected, []byte(key))
		}
	}
	backends, err := a.deps.Store.ListBackends(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range backends {
		key, err := a.deps.Store.BackendKey(ctx, b.Name)
		if err != nil {
			return nil, err
		}
		if len(key) >= 16 {
			protected = append(protected, []byte(key))
		}
	}
	return func(body []byte) error {
		if resultSecretShape.Match(body) {
			return peerresult.ErrEvidence
		}
		for _, key := range protected {
			if bytes.Contains(body, key) {
				return peerresult.ErrEvidence
			}
		}
		return nil
	}, nil
}

func (a *API) linkPeerResultDependency(w http.ResponseWriter, r *http.Request) {
	ef, ok := a.ownerResultEffort(w, r)
	if !ok {
		return
	}
	var req struct {
		Delegation string `json:"delegation"`
		Task       string `json:"task"`
	}
	if !decodeBody(w, r, &req, false) {
		return
	}
	ctx := r.Context()
	s := a.deps.Store
	d, err := s.PeerResultDelegation(ctx, req.Delegation)
	if err != nil || d.Direction != "out" || d.Status != "running" {
		writeErr(w, store.ErrNotFound)
		return
	}
	allowed, err := s.PeerResultGrant(ctx, d.Peer, d.Project)
	if err != nil || !allowed {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "project policy refused this dependency"})
		return
	}
	if _, _, err := a.ensurePeerResultBinding(ctx, d); err != nil {
		writeErr(w, err)
		return
	}
	tasks, err := s.ListTasks(ctx, ef.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	for _, task := range tasks {
		if task.Key == req.Task {
			if err := s.LinkPeerResultDependency(ctx, actorOf(r), d.ID, task.ID); err != nil {
				writeErr(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	writeErr(w, store.ErrNotFound)
}
