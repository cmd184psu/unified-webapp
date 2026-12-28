package sandbox

import (
	"os"
	"path/filepath"
)

// Fence keeps a program away from some files, while it works as usual on the rest of the machine. It is for a seat's
// program, which AF does not run itself and which works in many folders. What belongs to the owner is always closed.
type Fence struct {
	Closed []string // folders the program can neither read nor change
	Open   []string // folders inside a closed one that it needs
}

// personalFolders are the owner's own. A program that only looks into one makes macOS ask the owner for permission.
var personalFolders = []string{"Desktop", "Documents", "Downloads", "Library", "Movies", "Music", "Pictures"}

// ownersFiles are the keys and the personal folders of the user AF runs as.
func ownersFiles() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	out := userSecrets(home)
	for _, name := range personalFolders {
		out = append(out, filepath.Join(resolved(home), name))
	}
	// bwrap refuses to cover a link, and closing only the link would leave the file open.
	for i, path := range out {
		out[i] = resolved(path)
	}
	return out, nil
}
