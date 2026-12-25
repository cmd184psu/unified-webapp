package research

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// NotThere says that a cited place does not exist, in words for the worker who cited it.
type NotThere struct{ Why string }

func (n *NotThere) Error() string { return n.Why }

// AddressReader shows what stands at an address of a program. A project's research tool does this.
type AddressReader interface {
	ShowAddress(ctx context.Context, file, address string) (string, error)
}

// Reader fetches the places a note cites.
type Reader struct {
	// Folders are the folders, or single files, a claim may be read in. A source is named from one of them,
	// or by its full path.
	Folders []string
	// Program is nil when the project has no tool that shows an address.
	Program AddressReader
	// Around is how many lines before and after a place are shown with it.
	Around int
	// MostLines is the most lines one place shows.
	MostLines int
}

// Fetch returns what stands at a place. The error is a NotThere when the place does not exist.
func (r *Reader) Fetch(ctx context.Context, p Place) (string, error) {
	file, err := r.find(p.Source)
	if err != nil {
		return "", err
	}
	if p.Address == "" {
		return r.lines(file, p)
	}
	if r.Program == nil {
		return "", &NotThere{Why: fmt.Sprintf("%s:%s cannot be checked: the project has no research tool that shows an address", p.Source, p.Address)}
	}
	return r.Program.ShowAddress(ctx, file, p.Address)
}

// find turns the name of a source into a file inside the allowed folders. Links are followed first, so one may lead
// from an allowed folder to another, but none leads out.
func (r *Reader) find(source string) (string, error) {
	var roots []string
	for _, folder := range r.Folders {
		root, err := filepath.EvalSymlinks(folder)
		if err != nil {
			return "", fmt.Errorf("research folder: %w", err)
		}
		roots = append(roots, root)
	}
	outside := false
	for _, folder := range r.Folders {
		file, err := filepath.EvalSymlinks(candidate(folder, source))
		if err != nil {
			continue
		}
		if !insideAny(roots, file) {
			outside = true
			continue
		}
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
			return file, nil
		}
	}
	if outside {
		return "", &NotThere{Why: fmt.Sprintf("%s is outside the folders this task may read", source)}
	}
	return "", &NotThere{Why: fmt.Sprintf("there is no file %s; name it from one of the folders of the task", source)}
}

// candidate is where a source would be if it were named from the folder. The folder may be a single file.
func candidate(folder, source string) string {
	if filepath.IsAbs(source) {
		return source
	}
	if filepath.Base(folder) == source {
		if info, err := os.Stat(folder); err == nil && info.Mode().IsRegular() {
			return folder
		}
	}
	return filepath.Join(folder, source)
}

func insideAny(roots []string, file string) bool {
	for _, root := range roots {
		if inside(root, file) {
			return true
		}
	}
	return false
}

func inside(root, file string) bool {
	return file == root || strings.HasPrefix(file, strings.TrimSuffix(root, "/")+"/")
}

// lines shows the cited lines of a file with their numbers and a few lines around them.
func (r *Reader) lines(file string, p Place) (string, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	all := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
	if p.To > len(all) {
		return "", &NotThere{Why: fmt.Sprintf("%s has %d lines, so it has no line %d", p.Source, len(all), p.To)}
	}
	first, last := max(1, p.From-r.Around), min(len(all), p.To+r.Around)
	var out strings.Builder
	for n := first; n <= last; n++ {
		if n-first == r.MostLines {
			fmt.Fprintf(&out, "(%d more lines)\n", last-n+1)
			break
		}
		fmt.Fprintf(&out, "%d  %s\n", n, all[n-1])
	}
	return out.String(), nil
}
