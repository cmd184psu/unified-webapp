package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// Project is a registered repository (PJ1). ModelScope "local" restricts it
// to operator-run backends (PP1); "any" also allows hosted ones. Limits holds
// only the overrides; a key that is absent uses the global value (CF2).
type Project struct {
	Slug         string
	RepoPath     string
	ModelScope   string
	FeedbackCmds []string
	// DefinitionOfDone overrides the items derived from the toolchain; nil
	// means derive them.
	DefinitionOfDone []string
	Limits           map[string]string
	// CleanupEnabled runs the optional cleanup stage after a review pass (AT11).
	CleanupEnabled bool
	// Plugins are the runner plugins the project opted into, each pinned to an
	// exact version (OA3); none by default.
	Plugins []runner.Plugin
	// Toolchains are the host toolchains the sandbox mounts for this project,
	// so a C# project needs no wrapper script (AF-6). None by default.
	Toolchains []string
	// FeedbackEnv is set for every feedback command, for values a project's
	// checks need such as an install path (AF-6).
	FeedbackEnv map[string]string
	// RequiredFeedbackEnv names feedback variables whose paths the verifier must read.
	RequiredFeedbackEnv []string
	// WorkerEnv is set for every worker model stage, for values the worker
	// needs to run the project's own checks, such as FS3_SAVE (AF-14). It is
	// separate from FeedbackEnv so a worker can read a save verify must not.
	WorkerEnv map[string]string
	// VerifyInCopy runs feedback commands on a throwaway copy of the worktree,
	// without .git, bin and obj, because the worktree is bound read-only and a
	// toolchain that writes build output cannot use it (AF-6).
	VerifyInCopy bool
	// Sandbox is host (bwrap or Seatbelt) or docker (AF-12). A docker project
	// runs every stage in its image, which is how a C# or Ghidra toolchain that
	// does not exist on the host becomes usable.
	Sandbox string
	// DockerImage is name:tag; empty means sandbox.DefaultDockerImage.
	DockerImage string
	// DockerNetwork is none, provider or full; empty means none.
	DockerNetwork string
	// DockerMounts are extra bind mounts, each "src:dst" or "src:dst:rw".
	DockerMounts []string
	// DockerSELinux relabels the bind mounts (:z) for hosts that need it.
	DockerSELinux bool
	// BaseBranch is the branch a new effort starts from (AF-15); empty uses
	// the clone's HEAD.
	BaseBranch string
	// ReleaseBranch is the local branch that receives explicitly requested release merges.
	ReleaseBranch string
	// PublishRemote names the git remote the release branch is synced from and published to after a release merge. Empty keeps
	// delivery local. Only the release branch is ever pushed, fast-forward only; never main or master.
	PublishRemote string
	// KeepMergedBranches turns off the retirement of an effort's branches (local and, when published, remote) once the release
	// branch contains them. The zero value retires them.
	KeepMergedBranches bool
	// Unsandboxed runs the project's feedback commands (build, vet, test) directly on the host, in the worktree and with the
	// usual clean environment, instead of inside the host sandbox. The owner's choice for a machine they trust.
	Unsandboxed bool
	// AllowSameFamilyReview lets a reviewer from the worker's own model family, or the worker's own model, review a task when no
	// independent reviewer exists. It exists for tests on a single local model and is shown as a warning in the UI.
	AllowSameFamilyReview bool
	// Research is what the project lets its research tasks use, and the folders its tasks may not read.
	Research model.ResearchSetup
	// LocalFiles are files and folders in the project's folder that are not in git, such as large data. Every working
	// copy gets a link to them, and no task can change them.
	LocalFiles []string
	// MaxRunningEfforts caps how many efforts of this project may run at once
	// (AF-15); unset (0 or less) uses the default of 2.
	MaxRunningEfforts int
	Created           time.Time
	Updated           time.Time
}

// maxRunning is the stored cap, treating an unset value (0 or less) as the default of 2.
func maxRunning(n int) int {
	if n < 1 {
		return 2
	}
	return n
}

func projectSlugs(ctx context.Context, q querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT slug FROM projects ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func requireProject(ctx context.Context, tx *sql.Tx, slug string) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE slug = ?`, slug).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("project %q: %w", slug, ErrNotFound)
	}
	return nil
}

func (s *Store) validateProject(p Project) (resolved string, err error) {
	if !slugRE.MatchString(p.Slug) {
		return "", Invalid("slug", "must match "+slugRE.String())
	}
	if p.ModelScope != "local" && p.ModelScope != "any" {
		return "", Invalid("model_scope", "must be local or any")
	}
	if p.MaxRunningEfforts < 0 {
		return "", Invalid("max_running_efforts", "must be 1 or more")
	}
	if strings.HasPrefix(strings.TrimSpace(p.BaseBranch), "-") {
		return "", Invalid("base_branch", "must be a branch name, not an option")
	}
	if p.ReleaseBranch != "" {
		if err := gitsvc.ValidateReleaseBranch(p.ReleaseBranch); err != nil {
			return "", Invalid("release_branch", err.Error())
		}
	}
	if p.PublishRemote != "" {
		if p.ReleaseBranch == "" {
			return "", Invalid("publish_remote", "needs a release_branch to publish")
		}
		if err := gitsvc.ValidateRemoteName(p.PublishRemote); err != nil {
			return "", Invalid("publish_remote", err.Error())
		}
	}
	for i, c := range p.FeedbackCmds {
		if strings.TrimSpace(c) == "" {
			return "", Invalid(fmt.Sprintf("feedback_cmds[%d]", i), "must not be blank")
		}
	}
	for i, c := range p.DefinitionOfDone {
		if strings.TrimSpace(c) == "" {
			return "", Invalid(fmt.Sprintf("definition_of_done[%d]", i), "must not be blank")
		}
	}
	if err := validatePlugins(p.Plugins); err != nil {
		return "", err
	}
	if err := validateToolchains(p.Toolchains); err != nil {
		return "", err
	}
	if err := validateFeedbackEnv(p.FeedbackEnv); err != nil {
		return "", err
	}
	if err := validateRequiredFeedbackEnv(p.RequiredFeedbackEnv, p.FeedbackEnv); err != nil {
		return "", err
	}
	if err := validateWorkerEnv(p.WorkerEnv); err != nil {
		return "", err
	}
	if err := validateDocker(p); err != nil {
		return "", err
	}
	if err := validateResearch(p.Research); err != nil {
		return "", err
	}
	if err := validateLocalFiles(p); err != nil {
		return "", err
	}
	for k := range p.Limits {
		if !isLimitKey(k) {
			return "", Invalid("limits."+k, "not an overridable limit")
		}
	}
	return s.validateRepoPath(p.RepoPath)
}

// validatePlugins requires every plugin to be pinned to an exact version and
// each name to appear once (OA3). The error names the offending entry.
func validatePlugins(plugins []runner.Plugin) error {
	seen := map[string]bool{}
	for i, pl := range plugins {
		if err := pl.Validate(); err != nil {
			field := fmt.Sprintf("plugins[%d].version", i)
			if strings.HasPrefix(err.Error(), "plugin name") {
				field = fmt.Sprintf("plugins[%d].name", i)
			}
			return Invalid(field, err.Error())
		}
		if seen[pl.Name] {
			return Invalid(fmt.Sprintf("plugins[%d].name", i), fmt.Sprintf("plugin %q is listed twice", pl.Name))
		}
		seen[pl.Name] = true
	}
	return nil
}

// envKeyRE is a portable environment variable name.
var envKeyRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateToolchains accepts only toolchains agentflow can mount, each named
// once.
func validateToolchains(names []string) error {
	seen := map[string]bool{}
	for i, n := range names {
		if !sandbox.ValidToolchain(n) {
			return Invalid(fmt.Sprintf("toolchains[%d]", i), fmt.Sprintf("unknown toolchain %q (known: %s)", n, strings.Join(sandbox.Toolchains, ", ")))
		}
		if seen[n] {
			return Invalid(fmt.Sprintf("toolchains[%d]", i), fmt.Sprintf("toolchain %q is listed twice", n))
		}
		seen[n] = true
	}
	return nil
}

// validateFeedbackEnv rejects an environment the sandbox cannot apply: a
// malformed name, a blank value, or HOME and PATH, which the sandbox sets
// itself. Keys are checked in sorted order so the error is deterministic.
func validateFeedbackEnv(env map[string]string) error {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !envKeyRE.MatchString(k) {
			return Invalid("feedback_env."+k, "must be a variable name such as CIV3_PATH")
		}
		if k == "HOME" || k == "PATH" {
			return Invalid("feedback_env."+k, "is set by the sandbox")
		}
		if strings.TrimSpace(env[k]) == "" {
			return Invalid("feedback_env."+k, "must not be blank")
		}
	}
	return nil
}

func validateRequiredFeedbackEnv(names []string, env map[string]string) error {
	seen := make(map[string]bool, len(names))
	for i, name := range names {
		field := fmt.Sprintf("required_feedback_env[%d]", i)
		if _, ok := env[name]; !ok {
			return Invalid(field, "must name a variable defined in feedback_env")
		}
		if seen[name] {
			return Invalid(field, "variable is already declared")
		}
		if strings.ContainsRune(env[name], 0) {
			return Invalid(field, "the path in feedback_env must not contain NUL")
		}
		seen[name] = true
	}
	return nil
}

// validateWorkerEnv rejects an environment the worker sandbox cannot apply.
func validateWorkerEnv(env map[string]string) error {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !envKeyRE.MatchString(k) {
			return Invalid("worker_env."+k, "must be a variable name such as FS3_SAVE")
		}
		if k == "HOME" || k == "PATH" {
			return Invalid("worker_env."+k, "is set by the sandbox")
		}
		if strings.TrimSpace(env[k]) == "" {
			return Invalid("worker_env."+k, "must not be blank")
		}
	}
	return nil
}

// validateDocker checks a container project's settings (AF-12). The mode is
// host (bwrap or Seatbelt) or docker; a docker project names an image and may
// narrow its network, add mounts and enable SELinux relabelling.
func validateDocker(p Project) error {
	switch p.Sandbox {
	case "", "host", "docker":
	default:
		return Invalid("sandbox", "must be host or docker")
	}
	if p.Sandbox != "docker" {
		return nil
	}
	if p.DockerImage != "" && !strings.Contains(p.DockerImage, ":") {
		return Invalid("docker_image", "must be name:tag")
	}
	switch p.DockerNetwork {
	case "", sandbox.NetworkNone, sandbox.NetworkProvider, sandbox.NetworkFull:
	default:
		return Invalid("docker_network", "must be none, provider or full")
	}
	for i, m := range p.DockerMounts {
		if _, err := sandbox.ParseMount(m); err != nil {
			return Invalid(fmt.Sprintf("docker_mounts[%d]", i), "must be src:dst or src:dst:rw with absolute paths")
		}
	}
	return nil
}

// checkOverrides validates p's overrides on top of the global settings, so
// range and cross-field rules (stuck_threshold <= max_attempts) hold for the
// project's effective limits. Blank values are not overrides.
func checkOverrides(ctx context.Context, tx *sql.Tx, p Project) error {
	m, err := readKV(ctx, tx, `SELECT key, value FROM settings`)
	if err != nil {
		return err
	}
	for k, v := range p.Limits {
		if strings.TrimSpace(v) != "" {
			m[k] = strings.TrimSpace(v)
		}
	}
	if _, err := parseSettings(m); err != nil {
		var fe *FieldError
		if errors.As(err, &fe) && isLimitKey(fe.Field) {
			return Invalid("limits."+fe.Field, fe.Msg)
		}
		return err
	}
	return nil
}

// Dedicated settings keys store project declarations without a schema change.
// They are written in the same transaction as the feedback environment.
const requiredFeedbackEnvPrefix = "project_required_feedback_env:"

func writeRequiredFeedbackEnv(ctx context.Context, tx *sql.Tx, p Project) error {
	key := requiredFeedbackEnvPrefix + p.Slug
	if len(p.RequiredFeedbackEnv) == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
		return err
	}
	value, err := json.Marshal(p.RequiredFeedbackEnv)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(value))
	return err
}

func writeProjectBody(ctx context.Context, tx *sql.Tx, p Project) error {
	if err := writeRequiredFeedbackEnv(ctx, tx, p); err != nil {
		return err
	}
	if err := writeResearch(ctx, tx, p); err != nil {
		return err
	}
	if err := writeLocalFiles(ctx, tx, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_limits WHERE project = ?`, p.Slug); err != nil {
		return err
	}
	keys := make([]string, 0, len(p.Limits))
	for k, v := range p.Limits {
		if strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_limits (project, key, value) VALUES (?, ?, ?)`,
			p.Slug, k, strings.TrimSpace(p.Limits[k])); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_plugins WHERE project = ?`, p.Slug); err != nil {
		return err
	}
	for _, pl := range p.Plugins {
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_plugins (project, name, version) VALUES (?, ?, ?)`,
			p.Slug, pl.Name, pl.Version); err != nil {
			return err
		}
	}
	return nil
}

// dodJSON stores a definition-of-done override; none (derive) is the empty
// string.
func dodJSON(items []string) (string, error) {
	if len(items) == 0 {
		return "", nil
	}
	b, err := json.Marshal(items)
	return string(b), err
}

// toolchainJSON stores the toolchain names; none is "[]".
func toolchainJSON(names []string) (string, error) {
	if names == nil {
		names = []string{}
	}
	b, err := json.Marshal(names)
	return string(b), err
}

// sandboxMode is the stored mode: an unset field is the host sandbox, which
// keeps every project that predates AF-12 unchanged.
func sandboxMode(p Project) string {
	if p.Sandbox == "" {
		return "host"
	}
	return p.Sandbox
}

// dockerNetwork is the stored network mode: an unset field is none.
func dockerNetwork(p Project) string {
	if p.DockerNetwork == "" {
		return sandbox.NetworkNone
	}
	return p.DockerNetwork
}

// dockerMountsJSON stores a container project's extra mounts; none is "[]".
func dockerMountsJSON(mounts []string) (string, error) {
	if mounts == nil {
		mounts = []string{}
	}
	b, err := json.Marshal(mounts)
	return string(b), err
}

// envJSON stores a project's feedback environment; none is "{}".
func envJSON(env map[string]string) (string, error) {
	if env == nil {
		env = map[string]string{}
	}
	b, err := json.Marshal(env)
	return string(b), err
}

func feedbackJSON(cmds []string) (string, error) {
	if cmds == nil {
		cmds = []string{}
	}
	b, err := json.Marshal(cmds)
	return string(b), err
}

// CreateProject validates and registers a project. The stored repo_path is
// the symlink-resolved path. A duplicate slug is ErrConflict; several projects
// may share one repository (migration 33).
func (s *Store) CreateProject(ctx context.Context, actor string, p Project) error {
	repo, err := s.validateProject(p)
	if err != nil {
		return err
	}
	fb, err := feedbackJSON(p.FeedbackCmds)
	if err != nil {
		return Invalid("feedback_cmds", "not JSON-encodable")
	}
	dod, err := dodJSON(p.DefinitionOfDone)
	if err != nil {
		return Invalid("definition_of_done", "not JSON-encodable")
	}
	tl, err := toolchainJSON(p.Toolchains)
	if err != nil {
		return Invalid("toolchains", "not JSON-encodable")
	}
	env, err := envJSON(p.FeedbackEnv)
	if err != nil {
		return Invalid("feedback_env", "not JSON-encodable")
	}
	wenv, err := envJSON(p.WorkerEnv)
	if err != nil {
		return Invalid("worker_env", "not JSON-encodable")
	}
	dm, err := dockerMountsJSON(p.DockerMounts)
	if err != nil {
		return Invalid("docker_mounts", "not JSON-encodable")
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE slug = ?`, p.Slug).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("project %q: %w", p.Slug, ErrConflict)
		}
		if err := checkOverrides(ctx, tx, p); err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO projects (slug, repo_path, model_scope, feedback_cmds_json, definition_of_done_json, cleanup_enabled, toolchains_json, feedback_env_json, worker_env_json, verify_in_copy, sandbox, docker_image, docker_network, docker_mounts_json, docker_selinux, base_branch, release_branch, publish_remote, keep_merged_branches, allow_same_family_review, unsandboxed, max_running_efforts, created, updated)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.Slug, repo, p.ModelScope, fb, dod, b2i(p.CleanupEnabled), tl, env, wenv, b2i(p.VerifyInCopy), sandboxMode(p), p.DockerImage, dockerNetwork(p), dm, b2i(p.DockerSELinux), p.BaseBranch, p.ReleaseBranch, p.PublishRemote, b2i(p.KeepMergedBranches), b2i(p.AllowSameFamilyReview), b2i(p.Unsandboxed), maxRunning(p.MaxRunningEfforts), now, now); err != nil {
			return err
		}
		if err := writeProjectBody(ctx, tx, p); err != nil {
			return err
		}
		_, err := AppendEvent(tx, actor, "project.create", "project", p.Slug, map[string]string{"repo_path": repo})
		return err
	})
}

// UpdateProject replaces a project's repo_path, scope, feedback commands and
// limit overrides (the slug identifies it). Unknown slug is ErrNotFound.
func (s *Store) UpdateProject(ctx context.Context, actor string, p Project) error {
	repo, err := s.validateProject(p)
	if err != nil {
		return err
	}
	fb, err := feedbackJSON(p.FeedbackCmds)
	if err != nil {
		return Invalid("feedback_cmds", "not JSON-encodable")
	}
	dod, err := dodJSON(p.DefinitionOfDone)
	if err != nil {
		return Invalid("definition_of_done", "not JSON-encodable")
	}
	tl, err := toolchainJSON(p.Toolchains)
	if err != nil {
		return Invalid("toolchains", "not JSON-encodable")
	}
	env, err := envJSON(p.FeedbackEnv)
	if err != nil {
		return Invalid("feedback_env", "not JSON-encodable")
	}
	wenv, err := envJSON(p.WorkerEnv)
	if err != nil {
		return Invalid("worker_env", "not JSON-encodable")
	}
	dm, err := dockerMountsJSON(p.DockerMounts)
	if err != nil {
		return Invalid("docker_mounts", "not JSON-encodable")
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := requireProject(ctx, tx, p.Slug); err != nil {
			return err
		}
		previous, err := loadProjects(ctx, tx, p.Slug)
		if err != nil {
			return err
		}
		if verifierInputsChanged(previous[0], p) {
			if err := requestInputRechecks(ctx, tx, actor, p.Slug); err != nil {
				return err
			}
		}
		if err := checkOverrides(ctx, tx, p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE projects SET repo_path = ?, model_scope = ?, feedback_cmds_json = ?, definition_of_done_json = ?, cleanup_enabled = ?, toolchains_json = ?, feedback_env_json = ?, worker_env_json = ?, verify_in_copy = ?, sandbox = ?, docker_image = ?, docker_network = ?, docker_mounts_json = ?, docker_selinux = ?, base_branch = ?, release_branch = ?, publish_remote = ?, keep_merged_branches = ?, allow_same_family_review = ?, unsandboxed = ?, max_running_efforts = ?, updated = ?
			WHERE slug = ?`, repo, p.ModelScope, fb, dod, b2i(p.CleanupEnabled), tl, env, wenv, b2i(p.VerifyInCopy), sandboxMode(p), p.DockerImage, dockerNetwork(p), dm, b2i(p.DockerSELinux), p.BaseBranch, p.ReleaseBranch, p.PublishRemote, b2i(p.KeepMergedBranches), b2i(p.AllowSameFamilyReview), b2i(p.Unsandboxed), maxRunning(p.MaxRunningEfforts), time.Now().UnixMilli(), p.Slug); err != nil {
			return err
		}
		if err := writeProjectBody(ctx, tx, p); err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "project.update", "project", p.Slug, map[string]string{"repo_path": repo})
		return err
	})
}

func loadProjects(ctx context.Context, q querier, slug string) ([]Project, error) {
	query := `SELECT p.slug, p.repo_path, p.model_scope, p.feedback_cmds_json, p.definition_of_done_json,
		p.cleanup_enabled, p.toolchains_json, p.feedback_env_json, COALESCE(cfg.value, '[]'),
		p.worker_env_json, p.verify_in_copy, p.sandbox, p.docker_image, p.docker_network,
		p.docker_mounts_json, p.docker_selinux, p.base_branch, p.release_branch, p.publish_remote, p.keep_merged_branches, p.allow_same_family_review, p.unsandboxed, p.max_running_efforts, p.created, p.updated
		FROM projects p LEFT JOIN settings cfg ON cfg.key = ? || p.slug`
	args := []any{requiredFeedbackEnvPrefix}
	if slug != "" {
		query += ` WHERE p.slug = ?`
		args = append(args, slug)
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY p.slug`, args...)
	if err != nil {
		return nil, err
	}
	var out []Project
	for rows.Next() {
		var p Project
		var fb, dod, tl, env, required, wenv, dm string
		var cleanup, inCopy, selinux, sameFam, keepMerged, unsand int
		var created, updated int64
		if err := rows.Scan(&p.Slug, &p.RepoPath, &p.ModelScope, &fb, &dod, &cleanup, &tl, &env, &required, &wenv, &inCopy, &p.Sandbox, &p.DockerImage, &p.DockerNetwork, &dm, &selinux, &p.BaseBranch, &p.ReleaseBranch, &p.PublishRemote, &keepMerged, &sameFam, &unsand, &p.MaxRunningEfforts, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal([]byte(fb), &p.FeedbackCmds); err != nil {
			rows.Close()
			return nil, fmt.Errorf("project %q feedback commands: %w", p.Slug, err)
		}
		if dod != "" {
			if err := json.Unmarshal([]byte(dod), &p.DefinitionOfDone); err != nil {
				rows.Close()
				return nil, fmt.Errorf("project %q definition of done: %w", p.Slug, err)
			}
		}
		if err := json.Unmarshal([]byte(tl), &p.Toolchains); err != nil {
			rows.Close()
			return nil, fmt.Errorf("project %q toolchains: %w", p.Slug, err)
		}
		if err := json.Unmarshal([]byte(env), &p.FeedbackEnv); err != nil {
			rows.Close()
			return nil, fmt.Errorf("project %q feedback environment: %w", p.Slug, err)
		}
		if err := json.Unmarshal([]byte(required), &p.RequiredFeedbackEnv); err != nil {
			rows.Close()
			return nil, fmt.Errorf("project %q required feedback environment: %w", p.Slug, err)
		}
		if err := json.Unmarshal([]byte(wenv), &p.WorkerEnv); err != nil {
			rows.Close()
			return nil, fmt.Errorf("project %q worker environment: %w", p.Slug, err)
		}
		if err := json.Unmarshal([]byte(dm), &p.DockerMounts); err != nil {
			rows.Close()
			return nil, fmt.Errorf("project %q docker mounts: %w", p.Slug, err)
		}
		p.CleanupEnabled = cleanup != 0
		p.VerifyInCopy = inCopy != 0
		p.AllowSameFamilyReview = sameFam != 0
		p.Unsandboxed = unsand != 0
		p.KeepMergedBranches = keepMerged != 0
		p.DockerSELinux = selinux != 0
		p.Created, p.Updated = time.UnixMilli(created), time.UnixMilli(updated)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		lim, err := readKV(ctx, q, `SELECT key, value FROM project_limits WHERE project = ?`, out[i].Slug)
		if err != nil {
			return nil, err
		}
		out[i].Limits = lim
		if out[i].Research, err = readResearch(ctx, q, out[i].Slug); err != nil {
			return nil, err
		}
		if out[i].LocalFiles, err = readLocalFiles(ctx, q, out[i].Slug); err != nil {
			return nil, err
		}
		prows, err := q.QueryContext(ctx, `SELECT name, version FROM project_plugins WHERE project = ? ORDER BY name`, out[i].Slug)
		if err != nil {
			return nil, err
		}
		for prows.Next() {
			var pl runner.Plugin
			if err := prows.Scan(&pl.Name, &pl.Version); err != nil {
				prows.Close()
				return nil, err
			}
			out[i].Plugins = append(out[i].Plugins, pl)
		}
		if err := prows.Err(); err != nil {
			prows.Close()
			return nil, err
		}
		prows.Close()
	}
	return out, nil
}

// GetProject returns one project or ErrNotFound.
func (s *Store) GetProject(ctx context.Context, slug string) (Project, error) {
	ps, err := loadProjects(ctx, s.db, slug)
	if err != nil {
		return Project{}, err
	}
	if len(ps) == 0 {
		return Project{}, fmt.Errorf("project %q: %w", slug, ErrNotFound)
	}
	return ps[0], nil
}

// ListProjects returns every project ordered by slug.
func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	return loadProjects(ctx, s.db, "")
}

// ProjectStageIDs lists every stage of every effort of a project (effort-level
// and attempt-level), so the engine can remove their working directories
// before the rows go.
func (s *Store) ProjectStageIDs(ctx context.Context, slug string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT st.id FROM stages st
		WHERE st.effort IN (SELECT id FROM efforts WHERE project = ?)
		OR st.attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task
			JOIN queues q ON q.id = t.queue JOIN efforts e ON e.id = q.effort WHERE e.project = ?)
		ORDER BY st.id`, slug, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteProject unregisters a project and removes its AgentFlow records: its
// efforts with everything under them (documents, queues, tasks, attempts,
// stages, baselines and the rest cascade from the effort), limit overrides,
// plugins and per-project role candidates, in one transaction. A project with
// an active effort cannot be deleted (ErrConflict). Audit events about the
// deleted subjects stay as history.
func (s *Store) DeleteProject(ctx context.Context, actor, slug string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := requireProject(ctx, tx, slug); err != nil {
			return err
		}
		var open bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM efforts WHERE project=? AND status NOT IN ('complete','abandoned'))", slug).Scan(&open); err != nil {
			return err
		}
		if open {
			return fmt.Errorf("project %q has open efforts: %w", slug, ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key IN (?, ?)`, requiredFeedbackEnvPrefix+slug, projectSourcesPrefix+slug); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM efforts WHERE project = ?`,
			`DELETE FROM project_limits WHERE project = ?`,
			`DELETE FROM project_plugins WHERE project = ?`,
			`DELETE FROM role_candidates WHERE scope = 'project' AND project_id = ?`,
			`DELETE FROM projects WHERE slug = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, slug); err != nil {
				return err
			}
		}
		_, err := AppendEvent(tx, actor, "project.delete", "project", slug, nil)
		return err
	})
}
