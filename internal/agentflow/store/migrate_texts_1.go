package store

// The texts of the older steps, which migrations lists.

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
ALTER TABLE projects ADD COLUMN max_running_efforts INTEGER NOT NULL DEFAULT 1 CHECK (max_running_efforts >= 1);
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
