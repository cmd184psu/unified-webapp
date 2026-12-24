package store

// migration90SQL brings a database to AgentFlow v0.1.
//
// A plan has one reviewer (R1) and code turns it into tasks (F9), so 'critic' becomes 'plan_reviewer' and
// the candidate lists of architect and compiler go. A task has one work review (K4) and goes back to the
// planner when it keeps failing (T5), so the lists of critique and resolver go too. Stages those roles ran
// in the past stay readable.
//
// Usage stops nothing any more (R21), and the settings nothing reads go.
//
// usage_limits notes when an account was used up and when it came back (R22), and stages.session the
// provider's session, so that a review that was cut off carries on in it (R15).
//
// frd_questions holds what the planner and the plan reviewer need settled about the requirements (F3).
const migration90SQL = `
CREATE TABLE role_candidates_new (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'plan_reviewer', 'merger', 'coordinator')),
  position INTEGER NOT NULL CHECK (position >= 0),
  backend TEXT NOT NULL REFERENCES backends(name),
  model TEXT NOT NULL,
  PRIMARY KEY (scope, project_id, role, position),
  CHECK ((scope = 'global') = (project_id = '')),
  FOREIGN KEY (backend, model) REFERENCES backend_models(backend, model) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO role_candidates_new (scope, project_id, role, position, backend, model)
  SELECT scope, project_id, CASE role WHEN 'critic' THEN 'plan_reviewer' ELSE role END, position, backend, model
  FROM role_candidates WHERE role NOT IN ('architect', 'compiler', 'critique', 'resolver');
DROP TABLE role_candidates;
ALTER TABLE role_candidates_new RENAME TO role_candidates;
CREATE TABLE stages_new (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  attempt INTEGER REFERENCES attempts(id) ON DELETE CASCADE,
  effort INTEGER REFERENCES efforts(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'plan_reviewer', 'verify', 'merge', 'cleanup', 'merger', 'coordinator', 'architect', 'critic', 'compiler', 'critique')),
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
  input_hash TEXT NOT NULL DEFAULT '',
  session TEXT NOT NULL DEFAULT '',
  CHECK ((attempt IS NULL) <> (effort IS NULL))
);
INSERT INTO stages_new (id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json, input_hash)
  SELECT id, attempt, effort, role, backend, model, lane_job_id, queue_hash, state, outcome, raw_output, parsed_json, prompt_path, started, finished, tokens, relaxations_json, input_hash FROM stages;
DROP TABLE stages;
ALTER TABLE stages_new RENAME TO stages;
CREATE INDEX idx_stages_attempt ON stages(attempt);
CREATE INDEX idx_stages_effort ON stages(effort);
CREATE INDEX idx_stages_open ON stages(state) WHERE state <> 'done';
CREATE INDEX idx_peer_result_stage ON stages(effort, prompt_path, id) WHERE role='merge';
CREATE UNIQUE INDEX idx_peer_result_open_stage ON stages(effort, prompt_path)
  WHERE role='merge' AND state!='done' AND prompt_path GLOB 'peer-result:*';
CREATE TRIGGER peer_stage_owner BEFORE INSERT ON stages WHEN NEW.state<>'done' AND EXISTS (
 SELECT 1 FROM delegations d WHERE d.direction='out'
 AND NOT (NEW.effort IS NOT NULL AND d.status='running' AND d.effort=NEW.effort AND NEW.role='merge' AND NEW.prompt_path GLOB ('peer-result:'||d.id||':[0-9]*') AND substr(NEW.prompt_path,46) NOT GLOB '*[^0-9]*')
 AND (d.effort=NEW.effort AND d.status IN ('draining','sending','running')
 OR d.status IN ('sending','running') AND d.effort=(SELECT q.effort FROM attempts a JOIN tasks t ON t.id=a.task JOIN queues q ON q.id=t.queue WHERE a.id=NEW.attempt)))
 BEGIN SELECT RAISE(ABORT,'effort assigned to peer'); END;
CREATE TABLE frd_questions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  effort INTEGER NOT NULL REFERENCES efforts(id) ON DELETE CASCADE,
  stage INTEGER NOT NULL DEFAULT 0,
  frd_revision INTEGER NOT NULL DEFAULT 0,
  reword_after INTEGER NOT NULL DEFAULT 0,
  source TEXT NOT NULL,
  kind TEXT NOT NULL,
  problem TEXT NOT NULL,
  lines_json TEXT NOT NULL DEFAULT '[]',
  changes_json TEXT NOT NULL DEFAULT '[]',
  state TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'rewording', 'agreed', 'left')),
  answer TEXT NOT NULL DEFAULT '',
  answered_by TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL,
  answered INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE usage_limits (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  backend TEXT NOT NULL,
  model TEXT NOT NULL,
  said TEXT NOT NULL DEFAULT '',
  counted_from INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER NOT NULL DEFAULT 0,
  used_up INTEGER NOT NULL,
  resets INTEGER NOT NULL DEFAULT 0,
  checked INTEGER NOT NULL,
  back INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX idx_usage_limits_open ON usage_limits(backend) WHERE back = 0;
CREATE INDEX idx_frd_questions_effort ON frd_questions(effort, state);
DELETE FROM settings WHERE key IN ('resolver_mode', 'plan_revise_limit', 'auto_allow_files', 'auto_approve', 'auto_budget', 'budget_raise_percent', 'budget_raise_cap');
DELETE FROM project_limits WHERE key IN ('resolver_mode', 'plan_revise_limit', 'auto_allow_files', 'auto_approve', 'auto_budget', 'budget_raise_percent', 'budget_raise_cap');
UPDATE efforts SET status = 'draft' WHERE status IN ('plan_ready', 'plan_approved', 'compiling');
`
