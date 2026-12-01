// Package peerresult defines the result evidence exchanged by paired nodes.
package peerresult

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	Protocol    = 1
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
	if m.State != store.PeerResultReviewed || len(assigned) == 0 || len(m.Tasks) != len(assigned) || len(m.Tasks) > MaxTasks ||
		!store.ValidPeerCommit(m.Commit) || !store.ValidPeerDigest(m.BundleSHA256) ||
		(m.Commit == b.BaseCommit) != (m.BundleSHA256 == EmptyBundleSHA256) {
		return store.PeerResultEvidenceID{}, ErrEvidence
	}
	want := slices.Clone(assigned)
	slices.Sort(want)
	for i, proof := range m.Tasks {
		if proof.Task != want[i] || (i > 0 && proof.Task == m.Tasks[i-1].Task) || !store.ValidPeerCommit(proof.Commit) ||
			(m.Commit == b.BaseCommit && proof.Commit != b.BaseCommit) ||
			proof.Verify <= 0 || proof.Review <= proof.Verify || proof.Merge <= proof.Review ||
			strings.TrimSpace(proof.WorkerModel) == "" || strings.TrimSpace(proof.ReviewerModel) == "" ||
			(proof.WorkerModel == proof.ReviewerModel && !allowSame) || model.ReviewIndependence(proof.WorkerModel, proof.ReviewerModel) == "" {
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
