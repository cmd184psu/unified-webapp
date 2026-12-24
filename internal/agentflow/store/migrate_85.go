package store

// migration85SQL (D3) rebuilds role_candidates and stages so the 'critique'
// role is a valid value in both CHECK lists on databases created before
// critique was added. Every column through migration 84 is preserved,
// including stages.input_hash (migration 67).
const migration85SQL = `
CREATE TABLE role_candidates_new (
  scope TEXT NOT NULL CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'resolver', 'merger', 'coordinator', 'critique')),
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
  role TEXT NOT NULL CHECK (role IN ('worker', 'reviewer', 'planner', 'architect', 'critic', 'compiler', 'verify', 'merge', 'cleanup', 'merger', 'coordinator', 'critique')),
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
`
