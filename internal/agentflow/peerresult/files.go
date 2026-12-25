package peerresult

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Results are kept in a folder of their own: one per build that is given, and one per build that was received.

// Folder holds the results that a node gives and receives.
func Folder(dataDir string) string { return filepath.Join(dataDir, "peer-results") }

// ExportDir is where the result of a build is kept for the node that lent it. The form is part of the name, so a
// result in an older form is made again.
func ExportDir(dataDir, delegation string) string {
	return filepath.Join(Folder(dataDir), fmt.Sprintf("export-%d-%s", Protocol, delegation))
}

// ReceivedDir is where a result is kept that another node has sent.
func ReceivedDir(dataDir, delegation string) string {
	return filepath.Join(Folder(dataDir), "received-"+delegation)
}

// Read is the manifest of a result as it was written.
func Read(dir string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open("manifest.json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxManifest+1))
	if err != nil || len(b) > MaxManifest {
		return nil, ErrEvidence
	}
	return b, nil
}

// Received is the manifest of a received result, if it is still the one that was accepted.
func Received(dataDir, delegation, evidence string) (Manifest, error) {
	var m Manifest
	body, err := Read(ReceivedDir(dataDir, delegation))
	if err != nil {
		return m, err
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != evidence || json.Unmarshal(body, &m) != nil {
		return m, ErrEvidence
	}
	return m, nil
}
