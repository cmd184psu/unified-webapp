package store

// migration105SQL lets a task be one of a build with one branch: a writer, its correction, or the check of a group. The
// column is swapped for one that takes the new kinds. The trigger is set aside meanwhile, because it would refuse the
// copying for a build that another node has.
const migration105SQL = `
DROP TRIGGER peer_task_readonly;
ALTER TABLE tasks ADD COLUMN part_new TEXT NOT NULL DEFAULT '' CHECK (part_new IN ('', 'setup', 'file', 'repair', 'close', 'write', 'mend', 'check'));
UPDATE tasks SET part_new = part;
ALTER TABLE tasks DROP COLUMN part;
ALTER TABLE tasks RENAME COLUMN part_new TO part;
CREATE TRIGGER peer_task_readonly BEFORE UPDATE ON tasks WHEN EXISTS(SELECT 1 FROM efforts e JOIN queues q ON q.effort=e.id WHERE q.id=OLD.queue AND e.execution_peer NOT IN ('','receiving')) BEGIN SELECT RAISE(ABORT,'effort assigned to peer');END;
`
