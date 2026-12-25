package peerresult

import (
	"errors"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

var (
	base   = strings.Repeat("a", 40)
	commit = strings.Repeat("b", 40)
)

func bound() store.PeerResultBinding {
	return store.PeerResultBinding{Delegation: strings.Repeat("1", 32), Peer: "box", Project: "p", Effort: 1, RemoteEffort: 2,
		BaseCommit: base, QueueHash: strings.Repeat("c", 64)}
}

func result(tasks ...TaskProof) Manifest {
	for i := range tasks {
		tasks[i].Commit = commit
	}
	return Manifest{Protocol: Protocol, Identity: FromBinding(bound()), State: store.PeerResultReviewed,
		Commit: commit, BundleSHA256: strings.Repeat("d", 64), Tasks: tasks}
}

// alone is a task with a review of its own, part one of the group "g", and closing the task that closes it.
func alone(key string, first int64) TaskProof {
	return TaskProof{Task: key, Verify: first, Review: first + 1, Merge: first + 2, WorkerModel: "writer", ReviewerModel: "reader"}
}

func part(key string, first int64) TaskProof {
	return TaskProof{Task: key, Group: "g", Verify: first, Merge: first + 1, WorkerModel: "writer"}
}

func closing(first int64) TaskProof {
	p := alone("g", first)
	p.Group = "g"
	return p
}

func TestAPartOfAGroupIsReviewedWithItsGroup(t *testing.T) {
	bySelf := closing(20)
	bySelf.WorkerModel, bySelf.ReviewerModel = "other", "writer"
	for _, tc := range []struct {
		name     string
		m        Manifest
		assigned []string
		ok       bool
	}{
		{"a task alone", result(alone("T1", 1)), []string{"T1"}, true},
		{"a task alone without a review", result(TaskProof{Task: "T1", Verify: 1, Merge: 2, WorkerModel: "writer"}), []string{"T1"}, false},
		{"a group", result(part("T1", 1), part("T2", 3), closing(20)), []string{"T2", "g", "T1"}, true},
		{"a group whose other node added a task", result(part("T1", 1), part("T1-R1", 8), closing(20)), []string{"T1", "g"}, true},
		{"a part without its group", result(part("T1", 1)), []string{"T1"}, false},
		{"a part written after the review of its group", result(part("T1", 30), closing(20)), []string{"T1", "g"}, false},
		{"a part reviewed by its own writer", result(part("T1", 1), bySelf), []string{"T1", "g"}, false},
		{"a task is missing", result(alone("T1", 1)), []string{"T1", "T2"}, false},
		{"a task comes twice", result(alone("T1", 1), alone("T1", 1)), []string{"T1"}, false},
	} {
		_, err := tc.m.Validate(bound(), tc.assigned, false)
		if tc.ok && err != nil || !tc.ok && !errors.Is(err, ErrEvidence) {
			t.Errorf("%s: %v, want it accepted: %v", tc.name, err, tc.ok)
		}
	}
}
