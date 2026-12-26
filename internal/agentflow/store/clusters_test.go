package store

import (
	"path/filepath"
	"reflect"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func groupDef(key, kind string, files, waits []string) model.TaskDef {
	return model.TaskDef{Key: key, Title: key, Prompt: "p", Acceptance: []string{"a"}, FilesTouched: files, DependsOn: waits, Cluster: "g", Part: kind}
}

// groupQueue is an approved queue with one group in it.
func groupQueue(t *testing.T) (*Store, int64) {
	t.Helper()
	s, _ := openTemp(t)
	if err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := s.CreateEffort(ctx, "t", "p", "e", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.SaveQueue(ctx, "t", ef.ID, []model.TaskDef{
		groupDef("T1", model.PartSetup, []string{"a.go", "a_test.go"}, nil),
		groupDef("T2", model.PartFile, []string{"a.go"}, []string{"T1"}),
		groupDef("g", model.PartClose, []string{"a.go", "a_test.go"}, []string{"T1", "T2"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApproveQueue(ctx, "t", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	return s, ef.ID
}

func taskOf(t *testing.T, s *Store, effort int64, key string) model.Task {
	t.Helper()
	tasks, err := s.ListTasks(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if task.Key == key {
			return task
		}
	}
	t.Fatalf("no task %s", key)
	return model.Task{}
}

func TestATaskKeepsItsPlaceInItsGroup(t *testing.T) {
	s, effort := groupQueue(t)
	if got := taskOf(t, s, effort, "T1"); got.Cluster != "g" || got.Part != model.PartSetup {
		t.Errorf("T1 = %q %q", got.Cluster, got.Part)
	}
	edited := groupDef("T2", model.PartFile, []string{"b.go"}, []string{"T1"})
	edited.Cluster, edited.Part = "", "" // a page may leave them out
	if _, err := s.EditTask(ctx, "t", effort, edited); err != nil {
		t.Fatal(err)
	}
	if got := taskOf(t, s, effort, "T2"); got.Cluster != "g" || got.Part != model.PartFile {
		t.Errorf("T2 after an edit = %q %q", got.Cluster, got.Part)
	}
}

// A group is closed only when every part is in, also one that was added while it was built.
func TestAGroupWaitsForPartsAddedLater(t *testing.T) {
	s, effort := groupQueue(t)
	added := groupDef("T2-R1", model.PartFile, []string{"c.go"}, nil)
	if err := s.AddTasks(ctx, "t", effort, []model.TaskDef{added}, "x", nil); err != nil {
		t.Fatal(err)
	}
	closing := taskOf(t, s, effort, "g")
	if want := []string{"T1", "T2", "T2-R1"}; !reflect.DeepEqual(closing.DependsOn, want) {
		t.Errorf("waits for %v, want %v", closing.DependsOn, want)
	}
	if want := []string{"a.go", "a_test.go", "c.go"}; !reflect.DeepEqual(closing.FilesTouched, want) {
		t.Errorf("files %v, want %v", closing.FilesTouched, want)
	}
}

// A file that a part is given counts as one of the group's files.
func TestAFileGivenToAPartBelongsToTheGroup(t *testing.T) {
	s, effort := groupQueue(t)
	if err := s.AllowTaskFiles(ctx, "t", taskOf(t, s, effort, "T2").ID, []string{"extra.go"}); err != nil {
		t.Fatal(err)
	}
	if got := taskOf(t, s, effort, "g").FilesTouched; !reflect.DeepEqual(got, []string{"a.go", "a_test.go", "extra.go"}) {
		t.Errorf("the group's files = %v", got)
	}
}

func TestMigration91KeepsTheTasks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agentflow.db")
	old, err := openWith(path, migrations[:90])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO projects (slug, repo_path, model_scope, created, updated) VALUES ('p', '/r', 'local', 1, 1)`,
		`INSERT INTO efforts (project, title, status, created, updated) VALUES ('p', 'e', 'running', 1, 1)`,
		`INSERT INTO queues (effort, revision, hash, status) VALUES (1, 1, 'h', 'approved')`,
		`INSERT INTO tasks (queue, task_key, title, prompt, acceptance_json, files_touched_json) VALUES (1, 'T1', 't', 'p', '[]', '[]')`,
	} {
		if _, err := old.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := taskOf(t, s, 1, "T1"); got.Cluster != "" || got.Part != "" {
		t.Errorf("an old task = %q %q, want it on its own", got.Cluster, got.Part)
	}
}

// A task added while the queue is built may wait for a task that is there already: a second look at a research
// question waits for the first one's note.
func TestAnAddedTaskMayWaitForOneThatIsThere(t *testing.T) {
	s, effort := groupQueue(t)
	added := groupDef("A1-1", model.PartFile, []string{"c.go"}, []string{"T1"})
	if err := s.AddTasks(ctx, "t", effort, []model.TaskDef{added}, "x", nil); err != nil {
		t.Fatal(err)
	}
	if got := taskOf(t, s, effort, "A1-1").DependsOn; !reflect.DeepEqual(got, []string{"T1"}) {
		t.Errorf("waits for %v, want [T1]", got)
	}
	unknown := groupDef("A1-2", model.PartFile, []string{"d.go"}, []string{"T99"})
	if err := s.AddTasks(ctx, "t", effort, []model.TaskDef{unknown}, "x", nil); err == nil {
		t.Error("a task that waits for no task at all was taken")
	}
}
