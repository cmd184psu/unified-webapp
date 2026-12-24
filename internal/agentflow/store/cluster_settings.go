package store

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
)

const (
	defaultNodeSilence = 3 * time.Minute
	defaultHomeGrace   = 4 * time.Hour
	defaultHomeRelease = 4*time.Hour + 10*time.Minute
	highestNodeRank    = 1000

	copiesFolderKey     = "copies_folder"
	defaultCopiesFolder = "~/agentflow-projects"
)

// readClusterSettings reads this node's rank and how long the nodes wait for each other.
func readClusterSettings(m map[string]string, s *Settings) error {
	var err error
	if strings.TrimSpace(m["node_rank"]) != "" {
		if s.NodeRank, err = validateInt("node_rank", m["node_rank"], 0, highestNodeRank); err != nil {
			return err
		}
	}
	if s.CopiesFolder, err = readFolder(copiesFolderKey, m[copiesFolderKey], defaultCopiesFolder); err != nil {
		return err
	}
	w := cluster.Waits{}
	if w.Silence, err = readWait(m, "node_silence", defaultNodeSilence); err != nil {
		return err
	}
	if w.Grace, err = readWait(m, "home_grace", defaultHomeGrace); err != nil {
		return err
	}
	if w.Release, err = readWait(m, "home_release", defaultHomeRelease); err != nil {
		return err
	}
	if w.Grace <= w.Silence {
		return Invalid("home_grace", "must be longer than node_silence")
	}
	if w.Release <= w.Grace {
		return Invalid("home_release", "must be longer than home_grace: a node has to give its homes up before another gets them")
	}
	s.ClusterWaits = w
	return nil
}

// readFolder reads a full path, or one that starts with ~/, and gives the full path.
func readFolder(key, text, otherwise string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		text = otherwise
	}
	if strings.HasPrefix(text, "~/") {
		home, err := os.UserHomeDir()
		return filepath.Join(home, text[2:]), err
	}
	if !filepath.IsAbs(text) || filepath.Clean(text) == "/" {
		return "", Invalid(key, "must be a full path to a folder, or start with ~/")
	}
	return filepath.Clean(text), nil
}

// readWait reads a duration of more than nothing. A database from before the setting has none.
func readWait(m map[string]string, key string, otherwise time.Duration) (time.Duration, error) {
	text := strings.TrimSpace(m[key])
	if text == "" {
		return otherwise, nil
	}
	d, err := time.ParseDuration(text)
	if err != nil || d <= 0 {
		return 0, Invalid(key, "must be a duration such as 3m")
	}
	return d, nil
}
