package api

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
)

// A project's history travels as one git pack: the node that lacks a commit asks for it, names the newest commits
// it has, and gets what is missing.

const (
	copyMark      = "agentflow.copy"         // the git setting that marks a folder AF made
	copiedRefs    = "refs/agentflow/copied/" // keeps the commits that were sent
	newestCommits = 50                       // how many commits the asking node names
	copyTimeLimit = 2 * time.Hour            // for one project's whole history
	copySizeLimit = int64(64) << 30          // bytes
)

// runGit runs git in a repository with its input and output streamed.
func runGit(ctx context.Context, repo string, in io.Reader, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", repo}, args...)...)
	var said strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, &said
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, lastLine(said.String()))
	}
	return nil
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

func hasCommit(ctx context.Context, repo, commit string) bool {
	_, err := revision(ctx, repo, commit)
	return err == nil
}

// sendHistory streams a commit's history, without what the asking node already has.
func (a *API) sendHistory(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	p, err := a.deps.Store.GetProject(r.Context(), r.PathValue("slug"))
	if err != nil {
		writeErr(w, err)
		return
	}
	commit := r.URL.Query().Get("commit")
	if !objectID.MatchString(commit) || !hasCommit(r.Context(), p.RepoPath, commit) {
		badRequest(w, "commit", "this node does not have it")
		return
	}
	known, err := knownCommits(r.Context(), p.RepoPath, strings.Split(r.URL.Query().Get("have"), ","))
	if err != nil {
		writeErr(w, err)
		return
	}
	wanted := commit + "\n"
	for _, c := range known {
		wanted += "^" + c + "\n"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	if err := runGit(r.Context(), p.RepoPath, strings.NewReader(wanted), w, "pack-objects", "--stdout", "--revs", "--thin", "-q"); err != nil {
		log.Printf("agentflow: sending the history of %s: %v", p.Slug, err)
		panic(http.ErrAbortHandler) // the answer has begun, so breaking it off is the only way to say that it failed
	}
}

// knownCommits picks the commits that are in this repository too.
func knownCommits(ctx context.Context, repo string, commits []string) ([]string, error) {
	ask := ""
	for _, c := range commits {
		if objectID.MatchString(c) {
			ask += c + "^{commit}\n"
		}
	}
	out, err := moveGit(ctx, repo, []byte(ask), "cat-file", "--batch-check")
	if err != nil {
		return nil, err
	}
	var known []string
	lines := bufio.NewScanner(strings.NewReader(out))
	for lines.Scan() {
		if words := strings.Fields(lines.Text()); len(words) == 3 && words[1] == "commit" {
			known = append(known, words[0])
		}
	}
	return known, lines.Err()
}

// fetchHistory gets a commit and all that leads to it from another node into a repository here. It moves no branch.
func (a *API) fetchHistory(ctx context.Context, peer, slug, repo, commit string) error {
	have, err := moveGit(ctx, repo, nil, "for-each-ref", "--count", fmt.Sprint(newestCommits), "--sort=-committerdate", "--format=%(objectname)", "refs/heads", copiedRefs)
	if err != nil {
		return err
	}
	pack, err := a.downloadHistory(ctx, peer, slug, url.Values{"commit": {commit}, "have": {strings.Join(strings.Fields(have), ",")}})
	if err != nil {
		return err
	}
	defer os.Remove(pack.Name())
	defer pack.Close()
	if err := runGit(ctx, repo, pack, io.Discard, "index-pack", "--stdin", "--fix-thin"); err != nil {
		return err
	}
	if err := runGit(ctx, repo, nil, io.Discard, "rev-list", "--objects", "--quiet", commit); err != nil {
		return fmt.Errorf("the history came incomplete: %w", err)
	}
	return runGit(ctx, repo, nil, io.Discard, "update-ref", copiedRefs+commit, commit)
}

// downloadHistory puts a pack from another node in a file, ready to be read.
func (a *API) downloadHistory(ctx context.Context, peer, slug string, wanted url.Values) (*os.File, error) {
	p, err := a.deps.Store.GetPeer(ctx, peer)
	if err != nil {
		return nil, err
	}
	key, err := a.readPeerKey(peer)
	if err != nil {
		return nil, err
	}
	folder := filepath.Join(a.deps.DataDir, "history")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(folder, slug+"-*.pack")
	if err != nil {
		return nil, err
	}
	client := &peerclient.Client{Peer: p.Name, Timeout: copyTimeLimit, InsecureSkipVerify: p.InsecureSkipVerify}
	from := strings.TrimRight(p.BaseURL, "/") + "/api/peer/projects/" + url.PathEscape(slug) + "/history?" + wanted.Encode()
	err = client.GetBounded(ctx, from, key, p.HostHeader, f, copySizeLimit)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}
