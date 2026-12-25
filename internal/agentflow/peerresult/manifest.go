// Package peerresult defines the result evidence exchanged by paired nodes.
package peerresult

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	Protocol    = 2 // 2: groups, and the files of every task
	BundleRef   = "refs/agentflow-peer/result"
	MaxBundle   = 64 << 20
	MaxManifest = 1 << 20
	MaxTasks    = 512
)

// Identity carries no local peer name. Each node resolves that name from its
// own authenticated pairing and compares these fields against its delegation.
type Identity struct {
	Delegation   string `json:"delegation"`
	Project      string `json:"project"`
	SourceEffort int64  `json:"source_effort"`
	RemoteEffort int64  `json:"remote_effort"`
	BaseCommit   string `json:"base_commit"`
	QueueHash    string `json:"queue_hash"`
}

func FromBinding(b store.PeerResultBinding) Identity {
	return Identity{b.Delegation, b.Project, b.Effort, b.RemoteEffort, b.BaseCommit, b.QueueHash}
}

// TaskProof names the actual native merge and its successful predecessor
// stages. A finished shadow without these stages cannot supply reviewed work.
type TaskProof struct {
	Task          string `json:"task"`
	Commit        string `json:"commit"`
	Verify        int64  `json:"verify"`
	Review        int64  `json:"review"`
	Merge         int64  `json:"merge"`
	WorkerModel   string `json:"worker_model"`
	ReviewerModel string `json:"reviewer_model"`
	// Group is the task that closes the group this one belongs to. The files of a group are reviewed together, so
	// a part of it has no review of its own: the closing task has it.
	Group string `json:"group,omitempty"`
	// Files are what the task could change on the node that built it. That node may have added the task.
	Files []string `json:"files,omitempty"`
}

type Manifest struct {
	Protocol int `json:"protocol"`
	Identity
	State        string      `json:"state"`
	Commit       string      `json:"commit,omitempty"`
	BundleSHA256 string      `json:"bundle_sha256,omitempty"`
	Tasks        []TaskProof `json:"tasks,omitempty"`
}

const EmptyBundleSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

var ErrEvidence = errors.New("peer result evidence is missing or invalid")

// reviewed says whether another model than the writer's has passed the task before it was merged. A part of a group
// is merged first and reviewed after that, together with its group.
func (p TaskProof) reviewed(all map[string]TaskProof, allowSame bool) bool {
	if p.Verify <= 0 {
		return false
	}
	if p.Group == "" || p.Group == p.Task || p.Review != 0 {
		return p.Review > p.Verify && p.Merge > p.Review && independent(p.WorkerModel, p.ReviewerModel, allowSame)
	}
	closing, there := all[p.Group]
	return there && closing.Group == closing.Task && p.Merge > p.Verify && closing.Verify > p.Merge &&
		independent(p.WorkerModel, closing.ReviewerModel, allowSame)
}

func independent(worker, reviewer string, allowSame bool) bool {
	if strings.TrimSpace(worker) == "" || strings.TrimSpace(reviewer) == "" || (worker == reviewer && !allowSame) {
		return false
	}
	return model.ReviewIndependence(worker, reviewer) != ""
}

// allowSame admits a reviewer that is the worker's own model: the owner's project has the
// same-family review override on.
func (m Manifest) Validate(b store.PeerResultBinding, assigned []string, allowSame bool) (store.PeerResultEvidenceID, error) {
	if m.Protocol != Protocol || m.Identity != FromBinding(b) {
		return store.PeerResultEvidenceID{}, ErrEvidence
	}
	if m.State == store.PeerResultFinished {
		if m.Commit != "" || m.BundleSHA256 != "" || len(m.Tasks) != 0 {
			return store.PeerResultEvidenceID{}, ErrEvidence
		}
		return store.PeerResultEvidenceID{}, nil
	}
	if m.State != store.PeerResultReviewed || len(assigned) == 0 || len(m.Tasks) > MaxTasks ||
		!store.ValidPeerCommit(m.Commit) || !store.ValidPeerDigest(m.BundleSHA256) ||
		(m.Commit == b.BaseCommit) != (m.BundleSHA256 == EmptyBundleSHA256) {
		return store.PeerResultEvidenceID{}, ErrEvidence
	}
	proofs := map[string]TaskProof{}
	for _, proof := range m.Tasks {
		proofs[proof.Task] = proof
	}
	for i, proof := range m.Tasks {
		if (i > 0 && proof.Task <= m.Tasks[i-1].Task) || !store.ValidPeerCommit(proof.Commit) ||
			(m.Commit == b.BaseCommit && proof.Commit != b.BaseCommit) || !proof.reviewed(proofs, allowSame) {
			return store.PeerResultEvidenceID{}, ErrEvidence
		}
	}
	for _, task := range assigned { // the other node may have added tasks, but every one it was given is done
		if _, done := proofs[task]; !done {
			return store.PeerResultEvidenceID{}, ErrEvidence
		}
	}
	body, err := json.Marshal(m)
	if err != nil {
		return store.PeerResultEvidenceID{}, err
	}
	sum := sha256.Sum256(body)
	return store.PeerResultEvidenceID{Commit: m.Commit, BundleHash: m.BundleSHA256, EvidenceHash: hex.EncodeToString(sum[:])}, nil
}
