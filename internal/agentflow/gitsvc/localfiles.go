package gitsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LinkLocalFiles puts links to files of the project's folder that are not in git, such as large data, into a
// worktree, and returns where they really are. Git is told to ignore the links, so they never become part of the
// work. A file that this computer does not have is left out, and so is a name the worktree has already.
func (s *Service) LinkLocalFiles(ctx context.Context, repo, wt string, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if err := s.ignoreLocally(ctx, repo, names); err != nil {
		return nil, err
	}
	var places []string
	for _, name := range names {
		place, err := filepath.EvalSymlinks(filepath.Join(repo, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		places = append(places, place)
		link := filepath.Join(wt, name)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			return nil, err
		}
		if err := os.Symlink(place, link); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	return places, nil
}

// ignoreLocally adds the names to the list of ignored files that git keeps for this clone only.
func (s *Service) ignoreLocally(ctx context.Context, repo string, names []string) error {
	unlock := s.lockRepo(ctx, repo)
	defer unlock()
	common, err := s.raw(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	file := filepath.Join(strings.TrimSpace(common), "info", "exclude")
	text, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines := strings.Split(string(text), "\n")
	var missing []string
	for _, name := range names {
		if line := "/" + filepath.ToSlash(name); !slices.Contains(lines, line) {
			missing = append(missing, line)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if len(text) > 0 && !strings.HasSuffix(string(text), "\n") {
		text = append(text, '\n')
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append(text, strings.Join(missing, "\n")+"\n"...), 0o644)
}
