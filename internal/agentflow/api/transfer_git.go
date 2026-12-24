// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var objectID = regexp.MustCompile("^(?:[a-f0-9]{40}|[a-f0-9]{64})$")
var moveID = regexp.MustCompile("^[a-f0-9]{32}$")

const maxMoveBody = 24 << 20
const maxMovePack = 12 << 20

func moveGit(ctx context.Context, repo string, input []byte, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-C", repo}, args...)...)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("git checkpoint unavailable")
	}
	return strings.TrimSpace(string(out)), nil
}
func revision(ctx context.Context, repo, ref string) (string, error) {
	sha, err := moveGit(ctx, repo, nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil || !objectID.MatchString(sha) {
		return "", errors.New("required revision unavailable")
	}
	return sha, nil
}

// Both paired repositories share a trusted base. Send only the integration
// delta from that base; never send unrelated refs or full repository history.
func transferPack(ctx context.Context, repo, base, tip string) ([]byte, error) {
	if base == tip {
		return nil, nil
	}
	if _, err := moveGit(ctx, repo, nil, "merge-base", "--is-ancestor", base, tip); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "pack-objects", "--stdout", "--revs")
	cmd.Stdin = strings.NewReader(tip + "\n^" + base + "\n")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(pipe, maxMovePack+1))
	pipe.Close()
	err = cmd.Wait()
	if err != nil || readErr != nil || len(data) > maxMovePack {
		return nil, errors.New("artifact exceeds transfer limit or cannot be packed")
	}
	return data, nil
}
func installTransfer(ctx context.Context, git *gitsvc.Service, scan transferScanner, repo, id, base, tip string, pack []byte) (string, error) {
	if _, err := revision(ctx, repo, base); err != nil {
		return "", err
	}
	branch := "agentflow/delegated-" + id
	if len(pack) > 0 {
		// Unpack into a disposable bare repository first. Only the verified commit
		// is fetched, so unreferenced objects in a peer's pack stay quarantined.
		dir, err := os.MkdirTemp("", "af-transfer-*")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)
		if _, err = moveGit(ctx, repo, nil, "clone", "--bare", "--shared", "--no-tags", "--", repo, dir); err != nil {
			return "", err
		}
		if _, err = moveGit(ctx, dir, pack, "index-pack", "--strict", "--stdin"); err != nil {
			return "", err
		}
		if _, err = moveGit(ctx, dir, nil, "merge-base", "--is-ancestor", base, tip); err != nil {
			return "", err
		}
		if err = scan.checkObjects(ctx, dir, base, tip); err != nil {
			return "", err
		}
		if _, err = moveGit(ctx, repo, nil, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--", dir, tip); err != nil {
			return "", err
		}
	}
	if _, err := moveGit(ctx, repo, nil, "merge-base", "--is-ancestor", base, tip); err != nil {
		return "", err
	}
	if git == nil {
		return "", errors.New("git service unavailable")
	}
	if _, err := git.EnsureIntegrationBranch(ctx, repo, "peer-"+id, tip, branch); err != nil {
		return "", err
	}
	current, err := revision(ctx, repo, "refs/heads/"+branch)
	if err != nil || current != tip {
		return "", errors.New("integration tip mismatch")
	}
	return branch, nil
}

var transferSecret = regexp.MustCompile(`(?i)(sk-[A-Za-z0-9_-]{16,}|rk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|Bearer[ =:]+[A-Za-z0-9._~+/=-]{20,})`)

type transferScanner [][]byte

func (a *API) moveScanner(ctx context.Context) (transferScanner, error) {
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		return nil, err
	}
	var scan transferScanner
	for _, p := range peers {
		key, err := a.readPeerKey(p.Name)
		if err == nil && len(key) >= 16 {
			scan = append(scan, []byte(key))
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return scan, nil
}
func (scan transferScanner) check(b []byte) error {
	if transferSecret.Match(b) {
		return errors.New("credential-shaped material in checkpoint")
	}
	for _, k := range scan {
		if bytes.Contains(b, k) {
			return errors.New("credential material in checkpoint")
		}
	}
	return nil
}
func (scan transferScanner) checkObjects(ctx context.Context, repo, base, tip string) error {
	if base == tip {
		return nil
	}
	objects, err := moveGit(ctx, repo, nil, "rev-list", "--objects", "--no-object-names", "--max-count=4097", tip, "^"+base)
	if err != nil {
		return err
	}
	names := strings.Fields(objects)
	if len(names) > 4096 {
		return errors.New("too many checkpoint objects")
	}
	var total int64
	for _, id := range names {
		if !objectID.MatchString(id) {
			return errors.New("invalid object")
		}
		size, err := moveGit(ctx, repo, nil, "cat-file", "-s", id)
		if err != nil {
			return err
		}
		n, err := strconv.ParseInt(size, 10, 64)
		if err != nil || n < 0 || n > maxMovePack || total+n > 32<<20 {
			return errors.New("expanded checkpoint too large")
		}
		total += n
		typ, err := moveGit(ctx, repo, nil, "cat-file", "-t", id)
		if err != nil {
			return err
		}
		body, err := moveGit(ctx, repo, nil, "cat-file", typ, id)
		if err != nil {
			return err
		}
		if err = scan.check([]byte(body)); err != nil {
			return err
		}
	}
	return nil
}
