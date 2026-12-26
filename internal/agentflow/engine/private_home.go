package engine

import (
	"log"
	"path/filepath"
)

// privateHomes are the folders of a job or a review that only hold its program's caches and scratch files. What
// was asked and what came back lie beside them.
var privateHomes = []string{"home", "xdg"}

// dropPrivateHomes removes the private homes under dir. A failure is logged: the next clean can still take them.
func dropPrivateHomes(dir string) {
	for _, name := range privateHomes {
		if _, err := removeCleanPath(filepath.Join(dir, name), nil); err != nil {
			log.Printf("agentflow: remove a private home: %v", err)
		}
	}
}
