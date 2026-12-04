package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// peerSeatReceiptFile keeps the operator requests this node has already handled. A retried
// nudge must return the first result instead of typing into the seat again.
const peerSeatReceiptFile = "peer-seat-requests.json"

var errPeerSeatRequestConflict = errors.New("the request id belongs to a different seat or node")

// peerSeatReceipt is the durable answer to one remote operator request. in_flight is written
// before the action runs. If the process stops between that write and the final answer, a
// retry reports uncertain and must not repeat the action. Direction and PairingID make the
// receipt belong to one direction of one request under one pairing.
type peerSeatReceipt struct {
	Peer      string    `json:"peer"`
	ID        string    `json:"id"`
	Direction string    `json:"direction"`
	PairingID string    `json:"pairing_id"`
	Callsign  string    `json:"callsign"`
	Action    string    `json:"action"`
	Status    string    `json:"status"`
	Delivered bool      `json:"delivered"`
	Typed     bool      `json:"typed"`
	Replayed  bool      `json:"replayed,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	At        time.Time `json:"at"`
}

// peerSeatRequestRef is the identity of one operator request: the direction it travels,
// the peer, the request id and the pairing it was granted under. Two requests with the same
// id but opposite directions are different requests and never share a receipt.
type peerSeatRequestRef struct {
	direction string
	peer      string
	id        string
	pairingID string
}

type peerSeatJournal struct {
	mu      sync.Mutex
	path    string
	loadErr error
	entries map[string]peerSeatReceipt
}

func newPeerSeatJournal(dir string) *peerSeatJournal {
	j := &peerSeatJournal{entries: map[string]peerSeatReceipt{}}
	if dir == "" {
		return j
	}
	j.path = filepath.Join(dir, peerSeatReceiptFile)
	b, err := os.ReadFile(j.path)
	if errors.Is(err, os.ErrNotExist) {
		return j
	}
	if err != nil {
		j.loadErr = err
		return j
	}
	var entries map[string]peerSeatReceipt
	if err := json.Unmarshal(b, &entries); err != nil {
		j.loadErr = fmt.Errorf("read %s: %w", j.path, err)
		return j
	}
	if entries != nil {
		j.entries = entries
	}
	return j
}

func peerSeatKey(peer, id string) string { return peer + "|" + id }

// peerSeatRefKey is the journal key for a ref. Direction and pairing id are part of the
// key, so an incoming and an outgoing request with the same id never overwrite each other.
func peerSeatRefKey(ref peerSeatRequestRef) string {
	return ref.direction + "|" + ref.peer + "|" + ref.id
}

// refConflictLocked reports whether a stored entry already claims this peer and id for an
// identity that cannot answer ref. A legacy peer|id entry (the old key format) is never
// migrated or replayed. An entry under another direction is a separate request and does not
// conflict. An entry for the same direction under another pairing id is an old pairing and
// conflicts. Only equality of both identities rules out a conflict.
func (j *peerSeatJournal) refConflictLocked(ref peerSeatRequestRef) bool {
	want := peerSeatRefKey(ref)
	for key, cur := range j.entries {
		if cur.Peer != ref.peer || cur.ID != ref.id {
			continue
		}
		// Legacy peer|id entry: never migrated or replayed.
		if key == peerSeatKey(cur.Peer, cur.ID) {
			return true
		}
		// Another direction: a separate request, not a conflict.
		if key != want {
			continue
		}
		// Same direction as ref: an old pairing never answers a new one.
		if cur.PairingID != ref.pairingID {
			return true
		}
	}
	return false
}

// begin reserves a request id. The first call returns replay=false; a repeat returns the
// recorded receipt with replay=true. An in-flight receipt is reported as uncertain, never as
// permission to run the action again.
func (j *peerSeatJournal) begin(peer, id, callsign, action string) (peerSeatReceipt, bool, error) {
	return j.beginRef(peerSeatRequestRef{peer: peer, id: id}, callsign, action)
}

// beginRef reserves a request ref. The first call returns replay=false; a repeat returns the
// recorded receipt with replay=true. An in-flight receipt is reported as uncertain, never as
// permission to run the action again. A receipt from another pairing, or a legacy peer|id
// entry, is a conflict.
func (j *peerSeatJournal) beginRef(ref peerSeatRequestRef, callsign, action string) (peerSeatReceipt, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.loadErr != nil {
		return peerSeatReceipt{}, false, j.loadErr
	}
	key := peerSeatRefKey(ref)
	if cur, ok := j.entries[key]; ok {
		if cur.Peer != ref.peer || cur.Callsign != callsign || cur.Action != action || cur.PairingID != ref.pairingID {
			return peerSeatReceipt{}, false, errPeerSeatRequestConflict
		}
		cur.Replayed = true
		if cur.Status == "in_flight" {
			cur.Status = "uncertain"
			cur.Detail = "the earlier request was still in flight; delivery is uncertain"
		}
		return cur, true, nil
	}
	if j.refConflictLocked(ref) {
		return peerSeatReceipt{}, false, errPeerSeatRequestConflict
	}
	now := time.Now().UTC()
	cur := peerSeatReceipt{Peer: ref.peer, ID: ref.id, Direction: ref.direction, PairingID: ref.pairingID, Callsign: callsign, Action: action, Status: "in_flight", At: now}
	j.entries[key] = cur
	if err := j.saveLocked(); err != nil {
		delete(j.entries, key)
		return peerSeatReceipt{}, false, err
	}
	return cur, false, nil
}

// finish records the terminal answer. A later duplicate returns it unchanged.
func (j *peerSeatJournal) finish(peer, id string, result peerSeatReceipt) error {
	return j.finishRef(peerSeatRequestRef{peer: peer, id: id}, result)
}

// finishRef records the terminal answer for a ref. A later duplicate for the same ref returns
// it unchanged; another pairing or a legacy peer|id entry is a conflict.
func (j *peerSeatJournal) finishRef(ref peerSeatRequestRef, result peerSeatReceipt) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.loadErr != nil {
		return j.loadErr
	}
	key := peerSeatRefKey(ref)
	if j.refConflictLocked(ref) {
		return errPeerSeatRequestConflict
	}
	result.Peer, result.ID = ref.peer, ref.id
	result.Direction, result.PairingID = ref.direction, ref.pairingID
	result.Replayed = false
	result.At = time.Now().UTC()
	j.entries[key] = result
	if len(j.entries) > 512 {
		// Keep the newest receipts. The map is small and this only runs at the boundary.
		var oldestKey string
		var oldest time.Time
		for k, v := range j.entries {
			if oldestKey == "" || v.At.Before(oldest) {
				oldestKey, oldest = k, v.At
			}
		}
		delete(j.entries, oldestKey)
	}
	return j.saveLocked()
}

func (j *peerSeatJournal) saveLocked() error {
	if j.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(j.entries, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(j.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(j.path), ".peer-seat-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, j.path)
}
