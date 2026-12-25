package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// smallRepo is a project with a dev branch and one file.
func smallRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "start"}, {"branch", "dev"}} {
		gitIn(t, dir, args...)
	}
	return dir
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := moveGit(t.Context(), dir, nil, append([]string{"-c", "user.name=fixture", "-c", "user.email=a@example.org"}, args...)...)
	moveMust(t, err)
	return out
}

// commitFile adds a commit with one file and returns it.
func commitFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	moveMust(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644))
	gitIn(t, dir, "add", name)
	gitIn(t, dir, "commit", "-q", "-m", name)
	return gitIn(t, dir, "rev-parse", "HEAD")
}

// lender and helper are two paired nodes, of which only the first has the project "game".
func lenderAndHelper(t *testing.T) (*transferNode, *transferNode, string) {
	t.Helper()
	repo, copies := smallRepo(t), t.TempDir()
	gitIn(t, repo, "checkout", "-q", "dev")
	commitFile(t, repo, "a.txt", "one\n")
	a, b := testNode(t, repo), testNode(t, smallRepo(t))
	a.pair("builder", b, "fixture-outbound-A", "fixture-outbound-B")
	b.pair("mac", a, "fixture-outbound-B", "fixture-outbound-A")
	b.sql("DELETE FROM projects WHERE slug='game'")
	moveMust(t, b.api.deps.Store.UpdateSettings(t.Context(), "t", map[string]string{"copies_folder": copies}))
	p := a.project("game")
	p.BaseBranch, p.ReleaseBranch, p.DefinitionOfDone = "dev", "dev", []string{"it works"}
	moveMust(t, a.api.deps.Store.UpdateProject(t.Context(), "t", p))
	return a, b, copies
}

func (n *transferNode) project(slug string) store.Project {
	n.t.Helper()
	p, err := n.api.deps.Store.GetProject(n.t.Context(), slug)
	moveMust(n.t, err)
	return p
}

// lend sends an agreed build and waits until the other node has it.
func (n *transferNode) lend(title, request string, other *transferNode) {
	n.t.Helper()
	s := n.api.deps.Store
	e, err := s.CreateEffort(n.t.Context(), "t", "game", title, false)
	moveMust(n.t, err)
	q, err := s.SaveQueue(n.t.Context(), "t", e.ID, []model.TaskDef{{Key: "T1", Title: title, Prompt: "do it", Acceptance: []string{"done"}}})
	moveMust(n.t, err)
	_, err = s.ApproveQueue(n.t.Context(), "t", e.ID, q.Hash)
	moveMust(n.t, err)
	scope := moveScope{Request: strings.Repeat(request, 32), Project: "game", Effort: e.ID}
	scope.Preview = true
	n.call("builder", scope, http.StatusOK)
	scope.Preview = false
	n.call("builder", scope, http.StatusAccepted)
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		n.api.recoverMoves(n.t.Context())
		if other.count("SELECT count(*) FROM efforts WHERE title=?", title) == 1 {
			return
		}
	}
	rows, _ := s.TransferRows(n.t.Context(), scope.Request)
	n.t.Fatalf("%s did not arrive: %+v", title, rows)
}

func TestAProjectGoesAlongWithABuild(t *testing.T) {
	a, b, copies := lenderAndHelper(t)
	a.lend("first", "1", b)
	p := b.project("game")
	if p.RepoPath != mustResolve(t, filepath.Join(copies, "game")) || p.BaseBranch != "dev" || p.ReleaseBranch != "" || len(p.DefinitionOfDone) != 1 {
		t.Fatalf("the copy: %+v", p)
	}
	if text, err := os.ReadFile(filepath.Join(p.RepoPath, "a.txt")); err != nil || string(text) != "one\n" {
		t.Errorf("a.txt in the copy: %q, %v", text, err)
	}

	// The next build starts from a newer commit, and the settings have changed.
	b.sql("UPDATE efforts SET status='complete' WHERE title='first'")
	newer := commitFile(t, a.repo, "b.txt", "two\n")
	source := a.project("game")
	source.DefinitionOfDone = []string{"it works", "it is fast"}
	moveMust(t, a.api.deps.Store.UpdateProject(t.Context(), "t", source))
	a.lend("second", "2", b)
	if got := gitIn(t, p.RepoPath, "rev-parse", "dev"); got != newer {
		t.Errorf("the copy's dev is at %s, want %s", got, newer)
	}
	if got := b.project("game").DefinitionOfDone; len(got) != 2 {
		t.Errorf("the copy's settings did not follow: %v", got)
	}
}

func TestAProjectTheOwnerSetUpThereIsLeftAlone(t *testing.T) {
	a, b, _ := lenderAndHelper(t)
	own := smallRepo(t)
	moveMust(t, b.api.deps.Store.CreateProject(t.Context(), "t", store.Project{Slug: "game", RepoPath: own, ModelScope: "local", DefinitionOfDone: []string{"mine"}}))
	before := gitIn(t, own, "show-ref", "dev", "main")
	a.lend("first", "1", b)
	p := b.project("game")
	if p.RepoPath != mustResolve(t, own) || p.DefinitionOfDone[0] != "mine" {
		t.Errorf("the owner's project was changed: %+v", p)
	}
	if after := gitIn(t, own, "show-ref", "dev", "main"); after != before {
		t.Errorf("its branches moved: %s, before %s", after, before)
	}
}

func TestAFolderThatIsNoCopyIsNotTouched(t *testing.T) {
	a, b, copies := lenderAndHelper(t)
	moveMust(t, os.Mkdir(filepath.Join(copies, "game"), 0o755))
	moveMust(t, os.WriteFile(filepath.Join(copies, "game", "notes.txt"), []byte("mine"), 0o644))
	err := a.api.bringProject(t.Context(), "builder", "game", "")
	if err == nil || !strings.Contains(err.Error(), "is not a copy AF made") {
		t.Fatalf("a folder with other things in it: %v", err)
	}
	if b.count("SELECT count(*) FROM projects") != 0 {
		t.Error("the project was registered all the same")
	}
}

func mustResolve(t *testing.T, path string) string {
	t.Helper()
	out, err := filepath.EvalSymlinks(path)
	moveMust(t, err)
	return out
}

// A project that names its own models is built by the same ones there: by any key and seat that node has.
func TestAProjectTakesItsOwnRolesAlong(t *testing.T) {
	a, b, _ := lenderAndHelper(t)
	for n, name := range map[*transferNode]string{a: "key-a", b: "key-b"} {
		beam := store.Backend{Name: name, Host: "https://api.example.com", APIType: "openai_compatible", Slots: 1, Hosted: true, Models: []store.BackendModel{{Model: "beam"}}}
		moveMust(t, n.api.deps.Store.CreateBackend(t.Context(), "t", beam))
	}
	from, to := a.api.deps.Store, b.api.deps.Store
	moveMust(t, from.SetRoleCandidates(t.Context(), "t", "project", "game", "reviewer", []store.CandidateRef{{Backend: "key-a", Model: "beam"}}))
	moveMust(t, from.SetProjectRoleSources(t.Context(), "t", "game", "worker", []string{"beam"}))
	a.lend("first", "1", b)
	snap, err := to.Snapshot(t.Context())
	moveMust(t, err)
	for _, role := range []string{"reviewer", "worker"} {
		if got := snap.CandidatesFor(role, "game"); len(got) != 1 || got[0].Backend != "key-b" {
			t.Errorf("%s there: %+v", role, got)
		}
	}

	// A role that goes back to the choice for all projects does so there too.
	b.sql("UPDATE efforts SET status='complete' WHERE title='first'")
	moveMust(t, from.SetProjectRoleSources(t.Context(), "t", "game", "worker", nil))
	a.lend("second", "2", b)
	snap, err = to.Snapshot(t.Context())
	moveMust(t, err)
	if snap.HasOwnSources("worker", "game") || !snap.HasOwnSources("reviewer", "game") {
		t.Error("the copy's own roles did not follow")
	}
}

// A folder that research reads may be on one computer only. Work that needs no research goes elsewhere all the same.
func TestABuildWithoutResearchGoesWhereItsSourcesAreNot(t *testing.T) {
	a, b, _ := lenderAndHelper(t)
	a.sql(`UPDATE projects SET research_json='{"read":["/only/on/the/mac"]}' WHERE slug='game'`)
	a.lend("first", "1", b)
	if read := b.project("game").Research.Read; len(read) != 0 {
		t.Errorf("the copy names folders that are not there: %v", read)
	}

	b.sql("UPDATE efforts SET status='complete' WHERE title='first'")
	e, err := a.api.deps.Store.CreateEffort(t.Context(), "t", "game", "second", false)
	moveMust(t, err)
	unplanned, _, err := a.api.transferRequirements(t.Context(), e)
	moveMust(t, err)
	if why := b.api.disposition(t.Context(), unplanned).Blocker; !strings.Contains(why, "/only/on/the/mac") {
		t.Errorf("a build that may still need research: %q", why)
	}
}

// Several tasks of one project can arrive at the same moment. Each brings the copy forward, one after the other.
func TestTasksThatArriveTogetherBringTheCopyForward(t *testing.T) {
	a, b, _ := lenderAndHelper(t)
	a.lend("first", "1", b)
	copied, source := b.project("game").RepoPath, a.project("game")
	for round := range 4 {
		for i := range 200 {
			moveMust(t, os.WriteFile(filepath.Join(a.repo, fmt.Sprintf("f%d.txt", i)), []byte(strings.Repeat(fmt.Sprint(round), 5000)), 0o644))
		}
		gitIn(t, a.repo, "add", ".")
		gitIn(t, a.repo, "commit", "-q", "-m", "round")
		newer := gitIn(t, a.repo, "rev-parse", "HEAD")
		gitIn(t, copied, "fetch", "-q", a.repo, "dev")
		faults := make(chan error, 8)
		for range cap(faults) {
			go func() {
				faults <- b.api.saveCopy(t.Context(), copied, projectCopy{Project: source, Branch: "dev", Commit: newer})
			}()
		}
		for range cap(faults) {
			if err := <-faults; err != nil {
				t.Errorf("round %d: %v", round, err)
			}
		}
		if got := gitIn(t, copied, "rev-parse", "dev"); got != newer {
			t.Errorf("round %d: the copy's dev is at %s, want %s", round, got, newer)
		}
	}
}
