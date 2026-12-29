package gitsvc

import (
	"context"
	"strconv"
	"strings"
)

// FileLengths counts the lines of the files at a commit that have one of the endings, such as ".go".
func (s *Service) FileLengths(ctx context.Context, repo, commit string, endings []string) (map[string]int, error) {
	args := []string{"grep", "-I", "--count", "-z", "-e", "", commit, "--"}
	for _, ending := range endings {
		args = append(args, "*"+ending)
	}
	out, err := s.run(ctx, repo, args...)
	if err != nil {
		return nil, err
	}
	lengths := map[string]int{}
	for _, line := range strings.Split(string(out), "\n") {
		name, count, ok := strings.Cut(strings.TrimPrefix(line, commit+":"), "\x00")
		n, err := strconv.Atoi(count)
		if ok && err == nil {
			lengths[name] = n
		}
	}
	return lengths, nil
}
