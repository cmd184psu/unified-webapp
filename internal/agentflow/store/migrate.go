package store

import (
	"database/sql"
	"fmt"
)

// migration is one numbered schema step. Versions are positive, strictly
// increasing and never renumbered once released.
type migration struct {
	version int
	sql     string
}

// migrations is the append-only schema history. Numbering is owned per story:
//
//	1  B1  events (audit log)
//	2  B2  settings, backends, backend_models, role_candidates, projects, project_limits
//	3  B3  efforts, documents, approvals, queues, tasks, task_deps, attempts, stages, ...
//	4  C8  backend_cooldown setting
//	5  F1  backend_models.max_concurrent
//	6  F2  stages.role gains 'cleanup' (table rebuild); projects.cleanup_enabled
//	7  F3  stages.tokens; efforts.budget_tokens, efforts.budget_seconds
//	8  F4  project_plugins
//	9  P2  backends.api_key, browse_roots setting
//	10 P3  backend_models.context_tokens, projects.definition_of_done_json, frd_parts
//	11     backends.api_type may be 'opencode' (opencode's own built-in provider)
//	26     backends.api_type may be 'grok' (the Grok CLI)
//	27     backends.api_type may be 'codex' (the Codex CLI)
//	34 AF-6 projects.toolchains_json, projects.feedback_env_json, projects.verify_in_copy
//	35 AF-11 backends.api_type may be 'botchat_seat' or 'freebuff_seat'; seat and notify settings
//	36 AF-12 projects.sandbox, docker_image, docker_network, docker_mounts_json, docker_selinux
//	37 AF-6b tasks.toolchains_json, stages.relaxations_json
//	38 AF-10 service_hold
//	39 AF-13 role_candidates.role may be 'resolver'; stuck_threshold default 3 -> 2
//	40 AF-13 resolver_mode setting (off | advise | auto), default advise
//	41 AF-14 reviews (a branch checked by verify and one independent reviewer)
//	42 AF-14 projects.worker_env_json (environment for worker stages)
//	43 AF-14b backends.cli_path, backends.api_type may be 'kilo' (opencode fork)
//	46 AF-18 merger role (role_candidates and stages), merger_timeout setting
//	47 AF-15b stage-home pruning and disk-watchdog settings
//	48 AF-19 coordinator role (role_candidates and stages), coordinator settings
//	49 AF-20 backends.metered, daily_token_cap, monthly_token_cap
//	50 AF-19b coordinator_runbook and coordinator_actions_per_run settings
//	57 AF-26 tasks.risk, tasks.risk_reason
//	58 AF-26 auto_risk, risky_paths, risky_words settings
//	59 AF-26 risky_review_panel setting
//
// Later stories append the next integer; they never edit an earlier entry.
var migrations = []migration{
	{1, migration1SQL},
	{2, migration2SQL},
	{3, migration3SQL},
	{4, migration4SQL},
	{5, migration5SQL},
	{6, migration6SQL},
	{7, migration7SQL},
	{8, migration8SQL},
	{9, migration9SQL},
	{10, migration10SQL},
	{11, migration11SQL},
	{12, migration12SQL},
	{13, migration13SQL},
	{14, migration14SQL},
	{15, migration15SQL},
	{16, migration16SQL},
	{17, migration17SQL},
	{18, migration18SQL},
	{19, migration19SQL},
	{20, migration20SQL},
	{21, migration21SQL},
	{22, migration22SQL},
	{23, migration23SQL},
	{24, migration24SQL},
	{25, migration25SQL},
	{26, migration26SQL},
	{27, migration27SQL},
	{28, migration28SQL},
	{29, migration29SQL},
	{30, migration30SQL},
	{31, migration31SQL},
	{32, migration32SQL},
	{33, migration33SQL},
	{34, migration34SQL},
	{35, migration35SQL},
	{36, migration36SQL},
	{37, migration37SQL},
	{38, migration38SQL},
	{39, migration39SQL},
	{40, migration40SQL},
	{41, migration41SQL},
	{42, migration42SQL},
	{43, migration43SQL},
	{44, migration44SQL},
	{45, migration45SQL},
	{46, migration46SQL},
	{47, migration47SQL},
	{48, migration48SQL},
	{49, migration49SQL},
	{50, migration50SQL},
	{51, migration51SQL},
	{52, migration52SQL},
	{53, migration53SQL},
	{54, migration54SQL},
	{55, migration55SQL},
	{56, migration56SQL},
	{57, migration57SQL},
	{58, migration58SQL},
	{59, migration59SQL},
	{60, migration60SQL},
	{61, migration61SQL},
	{62, migration62SQL},
	{63, migration57PeerVisibilitySQL},
	{64, `DROP TABLE IF EXISTS delegations;` + transferSchema()}, // retires the AF-25 table of migration 60: the native transfer design replaces it
	{65, peerResultsSQL},
	{66, `ALTER TABLE projects ADD COLUMN release_branch TEXT NOT NULL DEFAULT '';`},
	{67, migration67SQL},
	{68, `ALTER TABLE projects ADD COLUMN allow_same_family_review INTEGER NOT NULL DEFAULT 0 CHECK (allow_same_family_review IN (0, 1));`},
	{69, `ALTER TABLE projects ADD COLUMN publish_remote TEXT NOT NULL DEFAULT ''; ALTER TABLE projects ADD COLUMN keep_merged_branches INTEGER NOT NULL DEFAULT 0 CHECK (keep_merged_branches IN (0, 1));`},
	{70, `ALTER TABLE projects ADD COLUMN unsandboxed INTEGER NOT NULL DEFAULT 0 CHECK (unsandboxed IN (0, 1));`},
	{71, `INSERT OR IGNORE INTO settings (key, value) VALUES ('cleanup_after_merge', 'on'); INSERT OR IGNORE INTO settings (key, value) VALUES ('cleaner_mode', 'script'); ALTER TABLE efforts ADD COLUMN cleanup_after_merge TEXT NOT NULL DEFAULT '';`},
	{72, migration72SQL},
	{73, migration73SQL},
	{74, migration74SQL},
	{75, migration75SQL},
	// The script cleaner is gone: cleanup runs in process, so a stored 'script' becomes 'live'.
	{76, `UPDATE settings SET value = 'live' WHERE key = 'cleaner_mode' AND value <> 'live';`},
	{77, migration77SQL},
	{78, migration78SQL},
	{79, migration79SQL},
	{80, migration80SQL},
	{81, migration81SQL},
	{82, migration82SQL},
	{83, migration83SQL},
	{84, "INSERT OR IGNORE INTO settings (key, value) VALUES ('lint_mode', 'warn');"},
	{85, migration85SQL},
	{86, migration86SQL},
	{87, migration87SQL},
	{88, migration88SQL},
	{89, migration89SQL},
	{90, migration90SQL},
	{91, migration91SQL},
	{92, migration92SQL},
	{93, migration93SQL},
	{94, migration94SQL},
	{95, migration95SQL},
	{96, migration96SQL},
	{97, migration97SQL},
	{98, migration98SQL},
	{99, migration99SQL},
	{100, migration100SQL},
	{101, migration101SQL},
	{102, migration102SQL},
}

// migration102SQL drops the partial unique index that allowed a project only one
// open effort. A project now holds several at once: an effort parked in the ready
// backlog waits for the one before it, and efforts whose files do not overlap are
// planned and built together, so the index made taking a turn for a ready effort
// fail. A plain index on the project column keeps the per-project lookups fast.
const migration102SQL = `
DROP INDEX IF EXISTS idx_efforts_one_active;
CREATE INDEX idx_efforts_project ON efforts(project);
`

// migration78SQL (AF-??) adds the effort review-dry-spell column: the family
// that blocks review on the effort, empty when there is none.
const migration78SQL = `
ALTER TABLE efforts ADD COLUMN review_dry_spell TEXT NOT NULL DEFAULT '';
`

// migration79SQL (AF-7) rebuilds reviews to add the dry-spell columns and allow
// the 'dry' review state.
const migration79SQL = `
CREATE TABLE reviews_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project TEXT NOT NULL,
  repo_path TEXT NOT NULL DEFAULT '',
  branch TEXT NOT NULL,
  base TEXT NOT NULL DEFAULT '',
  commit_sha TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  objective TEXT NOT NULL DEFAULT '',
  acceptance TEXT NOT NULL DEFAULT '',
  exclusions TEXT NOT NULL DEFAULT '',
  author_model TEXT NOT NULL DEFAULT '',
  author_family TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'dry')),
  verify_json TEXT NOT NULL DEFAULT '',
  verdict TEXT NOT NULL DEFAULT '' CHECK (verdict IN ('', 'PASS', 'CHANGES-REQUESTED')),
  findings TEXT NOT NULL DEFAULT '',
  reviewer_backend TEXT NOT NULL DEFAULT '',
  reviewer_model TEXT NOT NULL DEFAULT '',
  notify_room TEXT NOT NULL DEFAULT '',
  notify_prefix TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0,
  dry_state TEXT,
  dry_family TEXT,
  dry_wait INTEGER,
  dry_reason TEXT,
  continue_review INTEGER,
  weaker_review INTEGER
);
INSERT INTO reviews_new (id, project, repo_path, branch, base, commit_sha, task_id, title, objective, acceptance, exclusions, author_model, author_family, state, verify_json, verdict, findings, reviewer_backend, reviewer_model, notify_room, notify_prefix, error, created, finished)
  SELECT id, project, repo_path, branch, base, commit_sha, task_id, title, objective, acceptance, exclusions, author_model, author_family, state, verify_json, verdict, findings, reviewer_backend, reviewer_model, notify_room, notify_prefix, error, created, finished FROM reviews;
DROP TABLE reviews;
ALTER TABLE reviews_new RENAME TO reviews;
CREATE INDEX idx_reviews_project ON reviews(project, id DESC);
`

// migration51SQL (AF-22) adds the decision_inbox table: pending ruling additions
// from coordinator/resolver stages that need owner or coord-fs3 confirmation
// before being written to the rulings file. The coordinator/resolver never
// writes the rulings file directly; they append via the guarded add_ruling action
// which writes a pending entry here.
const migration51SQL = `
CREATE TABLE decision_inbox (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  ruling_id TEXT NOT NULL,
  proposed_by TEXT NOT NULL,
  proposed_text TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'confirmed', 'rejected')),
  created INTEGER NOT NULL
);
CREATE INDEX idx_decision_inbox_pending ON decision_inbox(status) WHERE status = 'pending';

-- seed the new settings for the rulings oracle (idempotent; migration 49 may
-- already have run on this DB).
INSERT OR IGNORE INTO settings (key, value) VALUES ('rulings_file', 'docs/rulings/RULINGS.md');
INSERT OR IGNORE INTO settings (key, value) VALUES ('rulings_file_area_map', '{}');
`

// migration41SQL (AF-14) stores review requests: the branch and base, the task
// text the reviewer reads, the verify report, the chosen reviewer and the
// verdict. A review is independent of an effort and its tasks.
const migration41SQL = `
CREATE TABLE reviews (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project TEXT NOT NULL,
  repo_path TEXT NOT NULL DEFAULT '',
  branch TEXT NOT NULL,
  base TEXT NOT NULL DEFAULT '',
  commit_sha TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  objective TEXT NOT NULL DEFAULT '',
  acceptance TEXT NOT NULL DEFAULT '',
  exclusions TEXT NOT NULL DEFAULT '',
  author_model TEXT NOT NULL DEFAULT '',
  author_family TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed')),
  verify_json TEXT NOT NULL DEFAULT '',
  verdict TEXT NOT NULL DEFAULT '' CHECK (verdict IN ('', 'PASS', 'CHANGES-REQUESTED')),
  findings TEXT NOT NULL DEFAULT '',
  reviewer_backend TEXT NOT NULL DEFAULT '',
  reviewer_model TEXT NOT NULL DEFAULT '',
  notify_room TEXT NOT NULL DEFAULT '',
  notify_prefix TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_reviews_project ON reviews(project, id DESC);
INSERT OR IGNORE INTO settings (key, value) VALUES ('review_callsign', 'agentflow-review');
`

// migration42SQL (AF-14) gives a project an environment for worker stages, for
// values the oracle tests read such as FS3_SAVE. It is separate from
// feedback_env because a worker needs a path that verify must not inherit.
const migration42SQL = `
ALTER TABLE projects ADD COLUMN worker_env_json TEXT NOT NULL DEFAULT '{}';
`

// migration43SQL (AF-14b) lets an opencode-type backend name its own CLI, and
// lets the Kilo CLI (an opencode fork) be a backend type. Existing backends
// keep an empty path and therefore today's global opencode_path behaviour.
const migration43SQL = `
CREATE TABLE backends_new (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode', 'kilo', 'grok', 'codex', 'claude', 'muse', 'agy', 'botchat_seat', 'freebuff_seat')),
  cli_path TEXT NOT NULL DEFAULT '',
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0),
  window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0),
  duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99)
);
INSERT INTO backends_new (name, host, api_type, cli_path, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent)
  SELECT name, host, api_type, '', hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent FROM backends;
DROP TABLE backends;
ALTER TABLE backends_new RENAME TO backends;
`

// migration44SQL (AF-15) adds the ready backlog: a parked effort status, its
// priority and optional git start condition, and a project's base branch and
// cap on concurrently running efforts. SQLite cannot widen the status CHECK in
// place, so efforts is rebuilt (foreign keys off, checked before commit).
const migration44SQL = `
CREATE TABLE efforts_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project TEXT NOT NULL REFERENCES projects(slug),
  title TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft', 'planning', 'plan_ready', 'plan_approved', 'compiling', 'queue_draft', 'queue_approved', 'ready', 'running', 'paused', 'complete', 'abandoned')),
  run_state TEXT NOT NULL DEFAULT 'stopped' CHECK (run_state IN ('stopped', 'running', 'pausing', 'paused')),
  integration_branch TEXT NOT NULL DEFAULT '',
  base_commit TEXT NOT NULL DEFAULT '',
  yolo INTEGER NOT NULL DEFAULT 0 CHECK (yolo IN (0, 1)),
  deliberate INTEGER NOT NULL DEFAULT 0 CHECK (deliberate IN (0, 1)),
  budget_tokens INTEGER NOT NULL DEFAULT 0 CHECK (budget_tokens >= 0),
  budget_seconds INTEGER NOT NULL DEFAULT 0 CHECK (budget_seconds >= 0),
  priority INTEGER NOT NULL DEFAULT 0,
  start_condition TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
INSERT INTO efforts_new (id, project, title, status, run_state, integration_branch, base_commit, yolo, deliberate, budget_tokens, budget_seconds, priority, start_condition, created, updated)
  SELECT id, project, title, status, run_state, integration_branch, base_commit, yolo, deliberate, budget_tokens, budget_seconds, 0, '', created, updated FROM efforts;
DROP TABLE efforts;
ALTER TABLE efforts_new RENAME TO efforts;
CREATE UNIQUE INDEX idx_efforts_one_active ON efforts(project) WHERE status NOT IN ('complete', 'abandoned');
ALTER TABLE projects ADD COLUMN base_branch TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN max_running_efforts INTEGER NOT NULL DEFAULT 2 CHECK (max_running_efforts >= 1);
INSERT OR IGNORE INTO settings (key, value) VALUES ('min_running_efforts', '0');
INSERT OR IGNORE INTO settings (key, value) VALUES ('plan_revise_limit', '3');
`

// migration40SQL (AF-13 item 6) makes the resolver advise-only unless the owner chooses
// otherwise: its decision is recorded and the owner applies it.
const migration40SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('resolver_mode', 'advise');
`

// migration39SQL (AF-13 3b) lets a project list resolver candidates, the role that reads a
// stuck task's evidence and decides one way through, and stops the retry loop after two
// attempts that fail the same way (an owner who set another threshold keeps it).
const migration39SQL = `
CREATE TABLE role_candidates_new (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'resolver')),
  position INTEGER NOT NULL CHECK (position >= 0),
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  PRIMARY KEY (scope, project_id, role, position),
  CHECK ((scope = 'global') = (project_id = '')),
  FOREIGN KEY (backend, model) REFERENCES backend_models(backend, model) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO role_candidates_new (scope, project_id, role, position, backend, model)
  SELECT scope, project_id, role, position, backend, model FROM role_candidates;
DROP TABLE role_candidates;
ALTER TABLE role_candidates_new RENAME TO role_candidates;
UPDATE settings SET value = '2' WHERE key = 'stuck_threshold' AND value = '3';
`

// migration35SQL (AF-9, AF-11) lets a backend be a seat: 'botchat_seat' (a BotChat callsign)
// or 'freebuff_seat' (an interactive program agentflow runs in a terminal session). AF-9 added
// botchat_seat to the code but never to this CHECK, so such a backend could not be saved.
// It also adds the seat and notification settings.
const migration35SQL = `
CREATE TABLE backends_new (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode', 'grok', 'codex', 'claude', 'muse', 'agy', 'botchat_seat', 'freebuff_seat')),
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0),
  window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0),
  duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99)
);
INSERT INTO backends_new (name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent)
  SELECT name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent FROM backends;
DROP TABLE backends;
ALTER TABLE backends_new RENAME TO backends;
INSERT OR IGNORE INTO settings (key, value) VALUES
  ('seat_mux', 'tmux'), ('seat_profiles', ''),
  ('notify_macos', 'on'), ('notify_command', ''), ('notify_url', '');
`

// migration36SQL (AF-12) lets a project run its stages in a container instead
// of the host sandbox, with the image, network mode, extra mounts and SELinux
// relabelling it needs. Existing projects stay on the host sandbox.
const migration36SQL = `
ALTER TABLE projects ADD COLUMN sandbox TEXT NOT NULL DEFAULT 'host' CHECK (sandbox IN ('host', 'docker'));
ALTER TABLE projects ADD COLUMN docker_image TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN docker_network TEXT NOT NULL DEFAULT 'none' CHECK (docker_network IN ('none', 'provider', 'full'));
ALTER TABLE projects ADD COLUMN docker_mounts_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE projects ADD COLUMN docker_selinux INTEGER NOT NULL DEFAULT 0 CHECK (docker_selinux IN (0, 1));
`

// migration38SQL (AF-10, numbered 35 on its branch) keeps a hold on the whole service: while it is set,
// nothing new is dispatched in any project and a run/start is refused. It keeps
// the projects it paused, so lifting it starts them again, and it survives a
// restart. restart is set when a drain restart ran out of time and became a
// hold: the last open stage closing finishes that restart.
const migration38SQL = `
CREATE TABLE service_hold (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  reason TEXT NOT NULL DEFAULT '',
  since INTEGER NOT NULL,
  paused TEXT NOT NULL DEFAULT '[]',
  restart INTEGER NOT NULL DEFAULT 0 CHECK (restart IN (0, 1))
);
`

// migration32SQL adds the BotChat mode: 'mirror' posts what happens, 'dispatch' also hands each
// stage to an agent through BotChat.
// migration33SQL lets several projects share one repository (multi-project): the
// projects table is rebuilt without the UNIQUE on repo_path. Each project still
// has its own worktrees, integration branches and active effort; gitsvc already
// serialises git operations per repository.
// migration37SQL (AF-6b, numbered 35 on its branch) lets a task name the host toolchains its verify
// stage needs, so the engine can relax the sandbox for exactly those files,
// and records on a stage which protections were relaxed for it.
const migration37SQL = `
ALTER TABLE tasks ADD COLUMN toolchains_json TEXT NOT NULL DEFAULT '';
ALTER TABLE stages ADD COLUMN relaxations_json TEXT NOT NULL DEFAULT '';
`

// migration34SQL (AF-6) gives a project host toolchains to mount in its
// sandbox ('dotnet' first), extra environment for its feedback commands, and
// the switch that runs those commands on a copy of the worktree because the
// toolchain writes build output there.
const migration34SQL = `
ALTER TABLE projects ADD COLUMN toolchains_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE projects ADD COLUMN feedback_env_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE projects ADD COLUMN verify_in_copy INTEGER NOT NULL DEFAULT 0 CHECK (verify_in_copy IN (0, 1));
`

const migration33SQL = `
CREATE TABLE projects_new (
  slug TEXT PRIMARY KEY,
  repo_path TEXT NOT NULL,
  model_scope TEXT NOT NULL CHECK (model_scope IN ('local', 'any')),
  feedback_cmds_json TEXT NOT NULL DEFAULT '[]',
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  definition_of_done_json TEXT NOT NULL DEFAULT '',
  cleanup_enabled INTEGER NOT NULL DEFAULT 0 CHECK (cleanup_enabled IN (0, 1))
);
INSERT INTO projects_new (slug, repo_path, model_scope, feedback_cmds_json, created, updated, definition_of_done_json, cleanup_enabled)
  SELECT slug, repo_path, model_scope, feedback_cmds_json, created, updated, definition_of_done_json, cleanup_enabled FROM projects;
DROP TABLE projects;
ALTER TABLE projects_new RENAME TO projects;
CREATE INDEX idx_projects_repo_path ON projects(repo_path);
`

const migration32SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('botchat_mode', 'mirror');
`

// migration31SQL lets a backend be Google's Antigravity CLI (api type 'agy'): migration 29's
// rebuild with the wider api_type CHECK.
const migration31SQL = `
CREATE TABLE backends_new (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode', 'grok', 'codex', 'claude', 'muse', 'agy')),
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0),
  window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0),
  duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99)
);
INSERT INTO backends_new (name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent)
  SELECT name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent FROM backends;
DROP TABLE backends;
ALTER TABLE backends_new RENAME TO backends;
`

// migration30SQL adds the BotChat connection: the service's address and the file that holds the
// shared API key (empty means off), and the place the relay remembers how far it has posted.
const migration30SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('botchat_url', ''), ('botchat_key_file', '');
CREATE TABLE botchat_state (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`

// migration29SQL lets a backend be the Claude Code CLI (api type 'claude') or the Muse Code
// CLI ('muse'): migration 27's rebuild with the wider api_type CHECK.
const migration29SQL = `
CREATE TABLE backends_new (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode', 'grok', 'codex', 'claude', 'muse')),
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0),
  window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0),
  duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99)
);
INSERT INTO backends_new (name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent)
  SELECT name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent FROM backends;
DROP TABLE backends;
ALTER TABLE backends_new RENAME TO backends;
`

// migration28SQL keeps the models that are held: while a held model rests, the
// stages that would use it wait for it instead of falling to the next candidate.
const migration28SQL = `
CREATE TABLE model_hold (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  PRIMARY KEY (backend, model)
);
`

// migration27SQL lets a backend be the Codex CLI (api type 'codex'): migration
// 26's rebuild with the wider api_type CHECK.
const migration27SQL = `
CREATE TABLE backends_new (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode', 'grok', 'codex')),
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0),
  window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0),
  duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99)
);
INSERT INTO backends_new (name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent)
  SELECT name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent FROM backends;
DROP TABLE backends;
ALTER TABLE backends_new RENAME TO backends;
`

// migration26SQL lets a backend be the Grok CLI (api type 'grok': no host, no
// key). backends is rebuilt with the wider api_type CHECK and every column it
// has by now; the rows copy as they are.
const migration26SQL = `
CREATE TABLE backends_new (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode', 'grok')),
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT '',
  memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0),
  window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0),
  duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99)
);
INSERT INTO backends_new (name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent)
  SELECT name, host, api_type, hosted, paid, slots, retired, created, updated, api_key, memory_budget_mb, window_cap_tokens, duty_percent FROM backends;
DROP TABLE backends;
ALTER TABLE backends_new RENAME TO backends;
`

// migration24SQL seeds the review panel: how many different reviewer models
// must each pass a task's work before it is merged. 1 is one reviewer, as before.
const migration24SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('review_panel', '1');
`

// migration25SQL keeps the models that are resting: a model that hit a rate
// limit or stalled is given no new stage until its rest ends, and a repeat
// lengthens the rest (streak). An answered stage clears the row.
const migration25SQL = `
CREATE TABLE model_rest (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  until INTEGER NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  streak INTEGER NOT NULL DEFAULT 1,
  since INTEGER NOT NULL,
  PRIMARY KEY (backend, model)
);
`

// migration21SQL (H30) seeds the stall limit: minutes of silence from a stage,
// or of nothing in flight in a running effort, before the engine acts.
const migration21SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('stall_minutes', '10');
`

// migration23SQL (H32) keeps the result of the last "Check reviewers" run of
// each model and layer: one row per seeded-defect case, variant and repeat.
const migration23SQL = `
CREATE TABLE reviewer_evals (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  layer TEXT NOT NULL,
  case_id TEXT NOT NULL,
  variant TEXT NOT NULL,
  run INTEGER NOT NULL,
  outcome TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  millis INTEGER NOT NULL DEFAULT 0,
  ran INTEGER NOT NULL,
  PRIMARY KEY (backend, model, layer, case_id, variant, run)
);
`

// migration22SQL (H31) seeds the number of acceptance rounds: how often a
// finished effort is checked against its FRD before it completes.
const migration22SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('acceptance_rounds', '2');
`

// migration20SQL (H27) keeps the result of the last "Check models" run for each
// model: whether a one-word prompt was answered, and if not, why. A model that
// failed its check is passed over until it passes a later one or the result
// goes stale.
const migration20SQL = `
CREATE TABLE model_checks (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  ok INTEGER NOT NULL CHECK (ok IN (0, 1)),
  class TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  millis INTEGER NOT NULL DEFAULT 0,
  checked INTEGER NOT NULL,
  PRIMARY KEY (backend, model)
);
`

// migration19SQL (H20) gives each backend a duty cap: the share of time it may
// be kept busy, so a host that runs hot can be held to a lower pace. 0 means
// no cap.
const migration19SQL = `
ALTER TABLE backends ADD COLUMN duty_percent INTEGER NOT NULL DEFAULT 0 CHECK (duty_percent = 0 OR duty_percent BETWEEN 10 AND 99);
`

// migration18SQL (H15e) marks a model whose weights leave no room for the
// minimum context inside its host's memory budget. Dispatch and planning pass
// over it; Extend windows sets and clears the mark.
const migration18SQL = `
ALTER TABLE backend_models ADD COLUMN too_big INTEGER NOT NULL DEFAULT 0 CHECK (too_big IN (0, 1));

`

// migration17SQL (H15d) gives each backend a memory budget and a cap on the
// context window it is extended to. 0 means no budget set (windows are not
// extended) and no cap.
const migration17SQL = `
ALTER TABLE backends ADD COLUMN memory_budget_mb INTEGER NOT NULL DEFAULT 0 CHECK (memory_budget_mb >= 0);
ALTER TABLE backends ADD COLUMN window_cap_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_cap_tokens >= 0);
`

// migration16SQL (H15) records the context window a model is actually served
// with, apart from the maximum it supports (context_tokens): configured by the
// owner, or learned when a host cut a model off. 0 means not known; the source
// says where the number came from.
const migration16SQL = `
ALTER TABLE backend_models ADD COLUMN window_tokens INTEGER NOT NULL DEFAULT 0 CHECK (window_tokens >= 0);
ALTER TABLE backend_models ADD COLUMN window_source TEXT NOT NULL DEFAULT '' CHECK (window_source IN ('', 'set', 'observed', 'host'));
INSERT INTO settings (key, value) VALUES ('context_floor_tokens', '16384');
`

// migration15SQL (H10) records whether the host says a model supports tool
// calls, which every runner role needs: yes, no, or empty when not known.
const migration15SQL = `
ALTER TABLE backend_models ADD COLUMN tools TEXT NOT NULL DEFAULT '' CHECK (tools IN ('', 'yes', 'no'));
`

// migration14SQL (H6) tracks the installs of a model on an Ollama host: one row
// per pull, with its progress, so a page reload or a restart still shows it.
const migration14SQL = `
CREATE TABLE model_installs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  tier INTEGER NOT NULL DEFAULT 0 CHECK (tier BETWEEN 0 AND 3),
  state TEXT NOT NULL CHECK (state IN ('running', 'done', 'failed', 'cancelled')),
  status TEXT NOT NULL DEFAULT '',
  completed INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_model_installs_backend ON model_installs(backend);
`

// migration13SQL (H7) records when the owner cleared a model's strikes. The
// strikes themselves are derived from the stages and attempts tables; only
// those after the reset count.
const migration13SQL = `
CREATE TABLE strike_resets (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  role TEXT NOT NULL,
  at INTEGER NOT NULL,
  PRIMARY KEY (backend, model, role)
);
`

// migration12SQL (H3) rates a model: 1 strong, 2 capable, 3 light, 0 not rated
// yet (treated as 2 where a tier matters).
const migration12SQL = `
ALTER TABLE backend_models ADD COLUMN tier INTEGER NOT NULL DEFAULT 0 CHECK (tier BETWEEN 0 AND 3);
`

// migration11SQL lets a backend be opencode's built-in provider (no host, no
// key). backends is rebuilt with the wider api_type CHECK; the rows copy as
// they are.
const migration11SQL = `
CREATE TABLE backends_new (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic', 'opencode')),
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL,
  api_key TEXT NOT NULL DEFAULT ''
);
INSERT INTO backends_new (name, host, api_type, hosted, paid, slots, retired, created, updated, api_key)
  SELECT name, host, api_type, hosted, paid, slots, retired, created, updated, api_key FROM backends;
DROP TABLE backends;
ALTER TABLE backends_new RENAME TO backends;
`

// migration10SQL (P3) adds what the FRD automation needs: a model's context
// window (0 means unknown), a project's optional definition-of-done override
// (empty means derive it from the toolchain), and the parts a split FRD is
// stored in. started_effort is the effort a part was started as (0 = not yet).
const migration10SQL = `
ALTER TABLE backend_models ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0 CHECK (context_tokens >= 0);
ALTER TABLE projects ADD COLUMN definition_of_done_json TEXT NOT NULL DEFAULT '';
CREATE TABLE frd_parts (
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  n INTEGER NOT NULL CHECK (n >= 1),
  title TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  json TEXT NOT NULL,
  tokens INTEGER NOT NULL DEFAULT 0,
  started_effort INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (effort, n)
);
`

// migration9SQL (P2) keeps a hosted backend's API key in the database, so it
// can be changed without a restart, and adds the directory picker's roots
// (empty means the server user's home directory).
const migration9SQL = `
ALTER TABLE backends ADD COLUMN api_key TEXT NOT NULL DEFAULT '';
INSERT INTO settings (key, value) VALUES ('browse_roots', '');
`

// migration8SQL (F4) holds the runner plugins a project opted into (OA3). A
// row is a pin: name and an exact version. A project with no rows uses none.
const migration8SQL = `
CREATE TABLE project_plugins (
  project TEXT NOT NULL REFERENCES projects(slug),
  name TEXT NOT NULL,
  version TEXT NOT NULL,
  PRIMARY KEY (project, name)
);
`

// migration7SQL (F3) adds the runner-reported token usage of a stage and the
// per-effort budgets (AT12); 0 budgets mean no limit.
const migration7SQL = `
ALTER TABLE stages ADD COLUMN tokens INTEGER NOT NULL DEFAULT 0 CHECK (tokens >= 0);
ALTER TABLE efforts ADD COLUMN budget_tokens INTEGER NOT NULL DEFAULT 0 CHECK (budget_tokens >= 0);
ALTER TABLE efforts ADD COLUMN budget_seconds INTEGER NOT NULL DEFAULT 0 CHECK (budget_seconds >= 0);
`

// rebuildsTables lists the migrations that rebuild a table other tables refer
// to. SQLite cannot widen a CHECK constraint in place, and dropping the old
// table with foreign keys on would fire the referencing rows' ON DELETE
// actions, so these run with foreign keys off (the documented procedure) and
// are checked with foreign_key_check before they commit.
var rebuildsTables = map[int]bool{6: true, 11: true, 26: true, 27: true, 29: true, 31: true, 33: true, 35: true, 43: true, 44: true, 46: true, 48: true, 79: true, 85: true, 90: true}

// migration6SQL (F2) lets a stage have the cleanup role (AT11) and adds the
// per-project cleanup switch. stages is rebuilt with the same columns, so rows
// copy in order.
const migration6SQL = `
CREATE TABLE stages_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  attempt INTEGER REFERENCES attempts(id) ON DELETE CASCADE,
  effort INTEGER REFERENCES efforts(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'verify', 'merge', 'cleanup')),
  backend TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  lane_job_id TEXT NOT NULL DEFAULT '',
  queue_hash TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done')),
  outcome TEXT NOT NULL DEFAULT '',
  raw_output TEXT NOT NULL DEFAULT '',
  parsed_json TEXT NOT NULL DEFAULT '',
  prompt_path TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL DEFAULT 0,
  finished INTEGER NOT NULL DEFAULT 0,
  CHECK ((attempt IS NULL) <> (effort IS NULL))
);
INSERT INTO stages_new SELECT * FROM stages;
DROP TABLE stages;
ALTER TABLE stages_new RENAME TO stages;
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
ALTER TABLE projects ADD COLUMN cleanup_enabled INTEGER NOT NULL DEFAULT 0 CHECK (cleanup_enabled IN (0, 1));
`

// migration5SQL (F1) adds the per-model concurrency hint (PX5): 0 means no
// limit beyond the backend's slots.
const migration5SQL = `
ALTER TABLE backend_models ADD COLUMN max_concurrent INTEGER NOT NULL DEFAULT 0 CHECK (max_concurrent >= 0);
`

// migration4SQL (C8) adds the backend health cooldown setting (MB7).
const migration4SQL = `
INSERT INTO settings (key, value) VALUES ('backend_cooldown', '2m0s');
`

const migration1SQL = `
CREATE TABLE events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  subject_type TEXT NOT NULL,
  subject_id TEXT NOT NULL,
  detail_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_events_subject ON events(subject_type, subject_id, id);
`

// migration2SQL (B2) holds configuration: global settings (seeded with their
// defaults), backends and their models, role candidate lists and the project
// registry. No backend, model or project is seeded.
const migration2SQL = `
CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
INSERT INTO settings (key, value) VALUES
  ('max_attempts', '5'),
  ('stuck_threshold', '3'),
  ('max_infra_retries', '5'),
  ('plan_max_rounds', '5'),
  ('worker_timeout', '30m0s'),
  ('review_timeout', '15m0s'),
  ('plan_timeout', '30m0s'),
  ('verify_timeout', '15m0s'),
  ('opencode_path', 'opencode'),
  ('verify_slots', '2');
CREATE TABLE backends (
  name TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  api_type TEXT NOT NULL CHECK (api_type IN ('ollama', 'openai_compatible', 'anthropic')),
  hosted INTEGER NOT NULL DEFAULT 0 CHECK (hosted IN (0, 1)),
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  slots INTEGER NOT NULL CHECK (slots >= 1),
  retired INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE TABLE backend_models (
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  paid INTEGER NOT NULL DEFAULT 0 CHECK (paid IN (0, 1)),
  PRIMARY KEY (backend, model)
);
CREATE TABLE projects (
  slug TEXT PRIMARY KEY,
  repo_path TEXT NOT NULL UNIQUE,
  model_scope TEXT NOT NULL CHECK (model_scope IN ('local', 'any')),
  feedback_cmds_json TEXT NOT NULL DEFAULT '[]',
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE TABLE project_limits (
  project TEXT NOT NULL REFERENCES projects(slug),
  key TEXT NOT NULL,
  value TEXT NOT NULL,
  PRIMARY KEY (project, key)
);
CREATE TABLE role_candidates (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler')),
  position INTEGER NOT NULL CHECK (position >= 0),
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  PRIMARY KEY (scope, project_id, role, position),
  CHECK ((scope = 'global') = (project_id = '')),
  FOREIGN KEY (backend, model) REFERENCES backend_models(backend, model) DEFERRABLE INITIALLY DEFERRED
);
`

// migration3SQL (B3) holds efforts and their documents, queues, tasks,
// attempts and stages. Task status is deliberately not a column: it is derived
// (model.DeriveTaskStatus) from attempts, stages, overrides and resets.
const migration3SQL = `
CREATE TABLE efforts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project TEXT NOT NULL REFERENCES projects(slug),
  title TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft', 'planning', 'plan_ready', 'plan_approved', 'compiling', 'queue_draft', 'queue_approved', 'running', 'paused', 'complete', 'abandoned')),
  run_state TEXT NOT NULL DEFAULT 'stopped' CHECK (run_state IN ('stopped', 'running', 'pausing', 'paused')),
  integration_branch TEXT NOT NULL DEFAULT '',
  base_commit TEXT NOT NULL DEFAULT '',
  yolo INTEGER NOT NULL DEFAULT 0 CHECK (yolo IN (0, 1)),
  deliberate INTEGER NOT NULL DEFAULT 0 CHECK (deliberate IN (0, 1)),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE UNIQUE INDEX idx_efforts_one_active ON efforts(project) WHERE status NOT IN ('complete', 'abandoned');
CREATE TABLE documents (
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  kind TEXT NOT NULL CHECK (kind IN ('frd', 'plan', 'review')),
  revision INTEGER NOT NULL CHECK (revision >= 1),
  json TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created INTEGER NOT NULL,
  PRIMARY KEY (effort, kind, revision)
);
CREATE TABLE approvals (
  effort INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('frd', 'plan')),
  revision INTEGER NOT NULL,
  approved_by TEXT NOT NULL,
  at INTEGER NOT NULL,
  PRIMARY KEY (effort, kind, revision),
  FOREIGN KEY (effort, kind, revision) REFERENCES documents(effort, kind, revision) ON DELETE CASCADE
);
CREATE TABLE queues (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  effort INTEGER NOT NULL UNIQUE REFERENCES efforts(id) ON DELETE CASCADE,
  revision INTEGER NOT NULL CHECK (revision >= 1),
  hash TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft', 'approved')),
  approved_by TEXT NOT NULL DEFAULT '',
  approved_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  queue INTEGER NOT NULL REFERENCES queues(id) ON DELETE CASCADE,
  task_key TEXT NOT NULL,
  phase TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  prompt TEXT NOT NULL,
  acceptance_json TEXT NOT NULL,
  files_touched_json TEXT NOT NULL,
  waiting_reason TEXT NOT NULL DEFAULT '',
  UNIQUE (queue, task_key)
);
CREATE TABLE task_deps (
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  depends_on INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  PRIMARY KEY (task, depends_on),
  CHECK (task <> depends_on)
);
CREATE TABLE attempts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  n INTEGER NOT NULL CHECK (n >= 1),
  kind TEXT NOT NULL CHECK (kind IN ('normal', 'repair')),
  worktree TEXT NOT NULL DEFAULT '',
  outcome TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('', 'passed', 'failed', 'blocked', 'policy_violation', 'abandoned')),
  fingerprint TEXT NOT NULL DEFAULT '',
  worker_model TEXT NOT NULL DEFAULT '',
  reviewer_model TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0,
  UNIQUE (task, n)
);
CREATE UNIQUE INDEX idx_attempts_one_open ON attempts(task) WHERE outcome = '';
CREATE INDEX idx_task_deps_on ON task_deps(depends_on);
CREATE TABLE stages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  attempt INTEGER REFERENCES attempts(id) ON DELETE CASCADE,
  effort INTEGER REFERENCES efforts(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'verify', 'merge')),
  backend TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  lane_job_id TEXT NOT NULL DEFAULT '',
  queue_hash TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done')),
  outcome TEXT NOT NULL DEFAULT '',
  raw_output TEXT NOT NULL DEFAULT '',
  parsed_json TEXT NOT NULL DEFAULT '',
  prompt_path TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL DEFAULT 0,
  finished INTEGER NOT NULL DEFAULT 0,
  CHECK ((attempt IS NULL) <> (effort IS NULL))
);
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
CREATE TABLE infra_retries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  stage INTEGER REFERENCES stages(id) ON DELETE SET NULL,
  reason TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE INDEX idx_infra_retries_task ON infra_retries(task);
CREATE TABLE overrides (
  task INTEGER PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  actor TEXT NOT NULL,
  reason TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE TABLE task_resets (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  after_attempt_id INTEGER NOT NULL,
  after_infra_id INTEGER NOT NULL,
  clean INTEGER NOT NULL DEFAULT 0 CHECK (clean IN (0, 1)),
  actor TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE INDEX idx_task_resets_task ON task_resets(task);
CREATE TABLE progress_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  attempt INTEGER REFERENCES attempts(id) ON DELETE SET NULL,
  entry TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE INDEX idx_progress_log_task ON progress_log(task);
CREATE TABLE baselines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  commit_sha TEXT NOT NULL,
  report_json TEXT NOT NULL,
  at INTEGER NOT NULL
);
CREATE INDEX idx_baselines_effort ON baselines(effort);
`

// migrate applies every migration in migs newer than the stored version, each
// with its schema_version bump in a single transaction. A database whose
// version exceeds the newest migration is refused with ErrSchemaTooNew before
// anything is changed.
func migrate(db *sql.DB, migs []migration) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER PRIMARY KEY)`); err != nil {
		return fmt.Errorf("create schema_version: %w", err)
	}
	var current int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&current); err != nil {
		return fmt.Errorf("read schema_version: %w", err)
	}
	latest := 0
	if len(migs) > 0 {
		latest = migs[len(migs)-1].version
	}
	if current > latest {
		return fmt.Errorf("%w: database is at version %d, this build knows up to %d", ErrSchemaTooNew, current, latest)
	}
	for _, m := range migs {
		if m.version <= current {
			continue
		}
		if err := applyMigrationTx(db, m); err != nil {
			return err
		}
	}
	return nil
}

// runMigrationSQL runs a migration's SQL, unless what it adds is there already.
func runMigrationSQL(tx *sql.Tx, m migration) error {
	if query := alreadyThere[m.version]; query != "" {
		var there int
		if err := tx.QueryRow(query).Scan(&there); err != nil || there > 0 {
			return err
		}
	}
	_, err := tx.Exec(m.sql)
	return err
}

// applyMigrationTx runs one migration's SQL and its version bump in one
// transaction, so a failure leaves the schema and version unchanged.
func applyMigrationTx(db *sql.DB, m migration) error {
	if rebuildsTables[m.version] {
		// The pool holds one connection, so the pragma and the transaction
		// below share it.
		if _, err := db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
		defer db.Exec(`PRAGMA foreign_keys = ON`)
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("migration %d: %w", m.version, err)
	}
	if err := runMigrationSQL(tx, m); err != nil {
		tx.Rollback()
		return fmt.Errorf("migration %d: %w", m.version, err)
	}
	if rebuildsTables[m.version] {
		var bad int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&bad); err != nil || bad > 0 {
			tx.Rollback()
			return fmt.Errorf("migration %d: foreign key check failed (%d violations): %v", m.version, bad, err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO schema_version (version) VALUES (?)`, m.version); err != nil {
		tx.Rollback()
		return fmt.Errorf("record migration %d: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration %d: %w", m.version, err)
	}
	return nil
}

// migration45SQL (AF-17) adds self-driving settings keys.
const migration45SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_allow_files', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_budget', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_retry', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_approve', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_replan', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('budget_raise_percent', '50');
INSERT OR IGNORE INTO settings (key, value) VALUES ('budget_raise_cap', '3');
`

// migration52SQL (AF-22) seeds the rulings oracle defaults: the default rulings
// file path (relative to the repo) and an empty area map (path prefix -> area
// tag). Empty rulings_file means the oracle is off for that project.
const migration52SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('rulings_file', 'docs/rulings/RULINGS.md');
INSERT OR IGNORE INTO settings (key, value) VALUES ('rulings_file_area_map', '{}');
`

// migration46SQL (AF-18) adds the merger role: the agent that resolves a merge
// too hairy for the deterministic merge. It has its own candidate list and
// timeout, and stages may carry the role.
const migration46SQL = `
CREATE TABLE role_candidates_new (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'resolver', 'merger')),
  position INTEGER NOT NULL CHECK (position >= 0),
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  PRIMARY KEY (scope, project_id, role, position),
  CHECK ((scope = 'global') = (project_id = '')),
  FOREIGN KEY (backend, model) REFERENCES backend_models(backend, model) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO role_candidates_new (scope, project_id, role, position, backend, model)
  SELECT scope, project_id, role, position, backend, model FROM role_candidates;
DROP TABLE role_candidates;
ALTER TABLE role_candidates_new RENAME TO role_candidates;
CREATE TABLE stages_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  attempt INTEGER REFERENCES attempts(id) ON DELETE CASCADE,
  effort INTEGER REFERENCES efforts(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'verify', 'merge', 'cleanup', 'merger')),
  backend TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  lane_job_id TEXT NOT NULL DEFAULT '',
  queue_hash TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done')),
  outcome TEXT NOT NULL DEFAULT '',
  raw_output TEXT NOT NULL DEFAULT '',
  parsed_json TEXT NOT NULL DEFAULT '',
  prompt_path TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL DEFAULT 0,
  finished INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER NOT NULL DEFAULT 0 CHECK (tokens >= 0),
  relaxations_json TEXT NOT NULL DEFAULT '',
  CHECK ((attempt IS NULL) <> (effort IS NULL))
);
INSERT INTO stages_new (id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json)
  SELECT id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json FROM stages;
DROP TABLE stages;
ALTER TABLE stages_new RENAME TO stages;
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
INSERT OR IGNORE INTO settings (key, value) VALUES ('merger_timeout', '30m0s');
`

// migration47SQL (AF-15b) adds stage-home pruning and disk-watchdog settings.
const migration47SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('stage_home_keep_days', '1');
INSERT OR IGNORE INTO settings (key, value) VALUES ('min_free_space_gb', '20');
`

// migration49SQL (AF-20) marks a backend whose tokens cost money and caps what
// it may spend per UTC day and per UTC month. 0 means no cap; metered is off by
// default so an existing backend keeps behaving exactly as it did.
const migration49SQL = `
ALTER TABLE backends ADD COLUMN metered INTEGER NOT NULL DEFAULT 0 CHECK (metered IN (0, 1));
ALTER TABLE backends ADD COLUMN daily_token_cap INTEGER NOT NULL DEFAULT 0 CHECK (daily_token_cap >= 0);
ALTER TABLE backends ADD COLUMN monthly_token_cap INTEGER NOT NULL DEFAULT 0 CHECK (monthly_token_cap >= 0);
`

// migration48SQL (AF-19) adds the coordinator role: an agent that runs the
// coordination self-check on a schedule. It has its own candidate list and
// timeout, and stages may carry the role.
const migration48SQL = `
CREATE TABLE role_candidates_new (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'resolver', 'merger', 'coordinator')),
  position INTEGER NOT NULL CHECK (position >= 0),
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  PRIMARY KEY (scope, project_id, role, position),
  CHECK ((scope = 'global') = (project_id = '')),
  FOREIGN KEY (backend, model) REFERENCES backend_models(backend, model) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO role_candidates_new (scope, project_id, role, position, backend, model)
  SELECT scope, project_id, role, position, backend, model FROM role_candidates;
DROP TABLE role_candidates;
ALTER TABLE role_candidates_new RENAME TO role_candidates;
CREATE TABLE stages_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  attempt INTEGER REFERENCES attempts(id) ON DELETE CASCADE,
  effort INTEGER REFERENCES efforts(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'verify', 'merge', 'cleanup', 'merger', 'coordinator')),
  backend TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  lane_job_id TEXT NOT NULL DEFAULT '',
  queue_hash TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done')),
  outcome TEXT NOT NULL DEFAULT '',
  raw_output TEXT NOT NULL DEFAULT '',
  parsed_json TEXT NOT NULL DEFAULT '',
  prompt_path TEXT NOT NULL DEFAULT '',
  started INTEGER NOT NULL DEFAULT 0,
  finished INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER NOT NULL DEFAULT 0 CHECK (tokens >= 0),
  relaxations_json TEXT NOT NULL DEFAULT '',
  CHECK ((attempt IS NULL) <> (effort IS NULL))
);
INSERT INTO stages_new (id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json)
  SELECT id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json FROM stages;
DROP TABLE stages;
ALTER TABLE stages_new RENAME TO stages;
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_check_minutes', '60');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_runs_per_day', '24');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_timeout', '30m0s');
`

// migration50SQL (AF-19b) adds the coordinator run's two knobs: the runbook file
// its prompt points at, and how many of a run's declared actions the engine may
// apply.
const migration50SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_runbook', '~/work/coordinator/BEAM-COORD.md');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coordinator_actions_per_run', '20');
`

// migration53SQL (AF-21) adds the seat task backlog.
const migration53SQL = `
CREATE TABLE seat_tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT NOT NULL,
  objective TEXT NOT NULL DEFAULT '',
  acceptance TEXT NOT NULL DEFAULT '',
  exclusions TEXT NOT NULL DEFAULT '',
  eligible_seats TEXT NOT NULL DEFAULT '[]',
  eligible_kinds TEXT NOT NULL DEFAULT '[]',
  priority INTEGER NOT NULL DEFAULT 0,
  state TEXT NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'fed', 'done')),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
`

// migration54SQL (AF-21) adds cutover/comparison settings for the coordinator module.
const migration54SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('coord_live', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coord_compare', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('coord_rollback', 'on');
`

// migration57SQL (AF-26) adds tasks.risk and tasks.risk_reason. A task is
// normal unless a caller marks it risky; nothing derives the value.
const migration57SQL = `
ALTER TABLE tasks ADD COLUMN risk TEXT NOT NULL DEFAULT 'normal' CHECK (risk IN ('normal', 'risky'));
ALTER TABLE tasks ADD COLUMN risk_reason TEXT NOT NULL DEFAULT '';
`

// migration58SQL (AF-26) seeds the auto-risk settings: the switch and the paths
// and words that make a task risky on its own. The same defaults are in
// DefaultRiskyPaths and DefaultRiskyWords, for a database without the keys.
const migration58SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('auto_risk', 'on');
INSERT OR IGNORE INTO settings (key, value) VALUES ('risky_paths', 'internal/agentflow/store/migrate.go, migrations/, internal/platform/auth/, internal/platform/config/, deploy/');
INSERT OR IGNORE INTO settings (key, value) VALUES ('risky_words', 'migration, promote, auth, key, credential');
`

// migration59SQL (AF-26) seeds the risky review panel: how many distinct
// reviewer families must each pass a risky task before it merges.
const migration59SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('risky_review_panel', '2');
`

// migration55SQL (AF-24) adds peer pairing: a paired peer node and one-time
// pairing codes. Outbound keys live only in 0600 files. Inbound hashes live in
// peer_inbound (agentflow validates them itself) and are mirrored into
// auth.api_keys as "peer:<name>" so the platform gate accepts a peer key.
const migration55SQL = `
CREATE TABLE peers (
  name TEXT PRIMARY KEY,
  base_url TEXT NOT NULL,
  host_header TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  protocol INTEGER NOT NULL DEFAULT 1,
  remote_build TEXT NOT NULL DEFAULT '',
  paired_at INTEGER NOT NULL,
  last_seen INTEGER NOT NULL DEFAULT 0,
  last_ok INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  insecure_skip_verify INTEGER NOT NULL DEFAULT 0 CHECK (insecure_skip_verify IN (0, 1)),
  delegable_json TEXT NOT NULL DEFAULT '[]'
);
CREATE TABLE peer_pairing_codes (
  code_hash TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  expires INTEGER NOT NULL,
  used INTEGER NOT NULL DEFAULT 0 CHECK (used IN (0, 1)),
  created INTEGER NOT NULL
);
CREATE TABLE peer_inbound (
  peer_name TEXT PRIMARY KEY,
  key_hash TEXT NOT NULL
);
INSERT OR IGNORE INTO settings (key, value) VALUES ('peers_enabled', 'off');
INSERT OR IGNORE INTO settings (key, value) VALUES ('node_name', '');
INSERT OR IGNORE INTO settings (key, value) VALUES ('peer_poll_seconds', '60');
`

// migration56SQL (AF-21) records who a seat task was fed to, and the switch
// that turns native queue rendering and feeding on. Default false: coord/feed.go
// keeps writing queue files until the owner sets seat_feed_native to true.
const migration56SQL = `
ALTER TABLE seat_tasks ADD COLUMN fed_to TEXT NOT NULL DEFAULT '';
ALTER TABLE seat_tasks ADD COLUMN fed_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE seat_tasks ADD COLUMN done_at INTEGER NOT NULL DEFAULT 0;
INSERT OR IGNORE INTO settings (key, value) VALUES ('seat_feed_native', 'false');
`

// migration62SQL (AF-27b) adds the API read deadline and slow-request log
// thresholds: a GET handler that runs past the first answers 503, and every
// request past the second is logged once.
const migration62SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('api_read_timeout_ms', '5000');
INSERT OR IGNORE INTO settings (key, value) VALUES ('api_slow_log_ms', '2000');
`

// migration60SQL (AF-25 rework) adds delegation tracking and load-gate
// settings.
const migration60SQL = `
CREATE TABLE delegations (
  id TEXT PRIMARY KEY,
  peer TEXT NOT NULL,
  project TEXT NOT NULL,
  effort INTEGER NOT NULL,
  task_keys TEXT NOT NULL DEFAULT '[]',
  reason TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  remote_effort INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE INDEX idx_delegations_peer ON delegations(peer);
INSERT OR IGNORE INTO settings (key, value) VALUES ('load_cap_tenths', '15');
INSERT OR IGNORE INTO settings (key, value) VALUES ('min_free_mem_gb', '2');
INSERT OR IGNORE INTO settings (key, value) VALUES ('delegation_timeout_minutes', '30');
INSERT OR IGNORE INTO settings (key, value) VALUES ('account_group', '');
`

// migration61SQL (AF-25 rework) records the direction and remote identity of a
// delegation on both nodes, and marks a shadow effort with the node it was
// delegated from.
const migration61SQL = `
ALTER TABLE delegations ADD COLUMN direction TEXT NOT NULL DEFAULT 'out';
ALTER TABLE delegations ADD COLUMN source_effort INTEGER NOT NULL DEFAULT 0;
ALTER TABLE delegations ADD COLUMN last_contact INTEGER NOT NULL DEFAULT 0;
ALTER TABLE delegations ADD COLUMN detail TEXT NOT NULL DEFAULT '';
ALTER TABLE delegations ADD COLUMN base_commit TEXT NOT NULL DEFAULT '';
ALTER TABLE efforts ADD COLUMN delegated_from TEXT NOT NULL DEFAULT '';
`

// migration67SQL (QA2) scopes stage invalidation to the stage's effective
// inputs. Legacy rows keep an empty input_hash and the queue-hash rule; new
// attempt stages record the task, dependency, policy, worktree and reviewer
// inputs they actually depend on.
const migration67SQL = `
ALTER TABLE stages ADD COLUMN input_hash TEXT NOT NULL DEFAULT '';
`

// migration72SQL (FR-9) links an effort to its tracker issue and queues a
// single comment for an unreachable tracker, so the summary survives.
const migration72SQL = `
ALTER TABLE efforts ADD COLUMN issue TEXT NOT NULL DEFAULT '';
CREATE TABLE tracker_outbox (
  effort INTEGER NOT NULL,
  issue TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  attempts INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_tracker_outbox_state ON tracker_outbox(state);
`

// migration73SQL adds the monthly effort rollup. DeleteEffortRows adds an
// effort's counts to its row in the same transaction that deletes the effort,
// so a cleaned effort is counted once. The table starts empty on purpose:
// efforts that still have rows are read live, and backfilling them here would
// count them twice when they are cleaned later.
const migration73SQL = `
CREATE TABLE effort_rollups (
  month TEXT NOT NULL,
  month_int INTEGER NOT NULL DEFAULT 0,
  project TEXT NOT NULL,
  efforts INTEGER NOT NULL DEFAULT 0,
  tasks INTEGER NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER NOT NULL DEFAULT 0,
  cost REAL NOT NULL DEFAULT 0,
  seconds INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_effort_rollups_month_project ON effort_rollups(month, project);
`

// migration74SQL (FR-6) stores the reason a task is in the needs-repair state
// (D9). It stays on the task until the owner resets the task or a later retry
// clean succeeds.
const migration74SQL = `
ALTER TABLE tasks ADD COLUMN needs_repair_reason TEXT NOT NULL DEFAULT '';
`

// migration75SQL adds the per-effort auto_start flag (FR5): whether a ready
// effort is auto-started from the backlog. Off by default.
const migration75SQL = `
ALTER TABLE efforts ADD COLUMN auto_start INTEGER NOT NULL DEFAULT 0;
`

// migration77SQL (families) creates the families table, adds the family label
// to backend_models, and seeds the families the name table already knows.
const migration77SQL = `
CREATE TABLE IF NOT EXISTS families (
  name TEXT PRIMARY KEY,
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
ALTER TABLE backend_models ADD COLUMN family TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('qwen', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('mistral', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('gpt-oss', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('openai', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('llama', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('deepseek', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('gemma', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('phi', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('kimi', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('claude', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('glm', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('minimax', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('granite', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('cohere', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
INSERT OR IGNORE INTO families (name, created, updated) VALUES ('nemotron', (strftime('%s', 'now') * 1000), (strftime('%s', 'now') * 1000));
`

// migration80SQL creates the seats table (seat records).
const migration80SQL = `
CREATE TABLE seats (
  callsign TEXT PRIMARY KEY,
  node TEXT NOT NULL DEFAULT 'local',
  provider TEXT NOT NULL,
  command_json TEXT NOT NULL DEFAULT '[]',
  workdir TEXT NOT NULL,
  backend TEXT NOT NULL,
  profile TEXT NOT NULL,
  session TEXT NOT NULL,
  desired_state TEXT NOT NULL CHECK (desired_state IN ('running','stopped')),
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
`

// migration81SQL adds the tasks.reference column: the path and name of the
// nearest existing code that does a similar job, filled by the compiler for
// tasks that add UI or API code (D7).
const migration81SQL = `
ALTER TABLE tasks ADD COLUMN reference TEXT NOT NULL DEFAULT '';
`

// migration82SQL (AF-??) creates the seat_rest table: a seat (backend/model)
// that is resting is given no new stage until Until. Strike counts the failures
// in a row, and each one lengthens the rest.
const migration82SQL = `
CREATE TABLE seat_rest (
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  until INTEGER NOT NULL,
  strike INTEGER NOT NULL DEFAULT 1,
  since INTEGER NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (backend, model)
);
`

// migration83SQL removes the names migration 77 seeded: the prefix table is
// gone, so a family exists only when the owner added it. A seeded name that a
// model still references as an explicit label is kept.
const migration83SQL = `
DELETE FROM families WHERE name IN ('qwen','mistral','gpt-oss','openai','llama','deepseek','gemma','phi','kimi','claude','glm','minimax','granite','cohere','nemotron') AND NOT EXISTS (SELECT 1 FROM backend_models WHERE family = families.name);
`

// migration86SQL creates the jobs table: a-la-carte jobs an agent hands to a seat or runs as a
// deterministic check outside every effort. body holds the job's status as JSON.
const migration86SQL = `
CREATE TABLE jobs (
  id TEXT PRIMARY KEY,
  state TEXT NOT NULL,
  started INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0,
  body TEXT NOT NULL
);
`

// migration87SQL adds the optional account label on backends and the two job
// concurrency limits: jobs per account and jobs per node.
const migration87SQL = `
ALTER TABLE backends ADD COLUMN account TEXT NOT NULL DEFAULT '';
INSERT OR IGNORE INTO settings (key, value) VALUES ('job_per_account_limit', '4');
INSERT OR IGNORE INTO settings (key, value) VALUES ('job_node_limit', '4');
`

// migration88SQL seeds the per-node build (verify job) limit.
const migration88SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('job_build_limit', '2');
`

// migration89SQL stores effort clean summaries in SQLite (DBS1) instead of
// loose files under <data>/clean-summaries, and seeds the seat_in_use_rest
// setting (R3) with its 10-minute default.
const migration89SQL = `
CREATE TABLE effort_clean_summaries (
  effort INTEGER PRIMARY KEY,
  body TEXT NOT NULL,
  updated INTEGER NOT NULL
);
INSERT OR IGNORE INTO settings (key, value) VALUES ('seat_in_use_rest', '10m');
`
