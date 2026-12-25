package engine

import (
	"archive/zip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

const greetMod = "module example.com/greet\n\ngo 1.21\n"

// greetProxy serves one small library, example.com/greet v1.0.0, the way a proxy does.
func greetProxy(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "example.com", "greet", "@v")
	writeTestFile(t, filepath.Join(dir, "list"), "v1.0.0\n")
	writeTestFile(t, filepath.Join(dir, "v1.0.0.info"), `{"Version":"v1.0.0"}`)
	writeTestFile(t, filepath.Join(dir, "v1.0.0.mod"), greetMod)
	f, err := os.Create(filepath.Join(dir, "v1.0.0.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for name, text := range map[string]string{"go.mod": greetMod, "greet.go": "package greet\n\nconst Hello = \"hello\"\n"} {
		w, err := z.Create("example.com/greet@v1.0.0/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(root)))
	t.Cleanup(server.Close)
	return server.URL
}

// greetTree is a git worktree whose program uses example.com/greet; the machine has never seen that library.
func greetTree(t *testing.T, proxy string) (tree, admin string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	writeTestFile(t, filepath.Join(repo, "main.go"), "package main\n\nimport \"example.com/greet\"\n\nfunc main() { println(greet.Hello) }\n")
	writeTestFile(t, filepath.Join(repo, "go.mod"), "module shelf\n\ngo 1.21\n\nrequire example.com/greet v1.0.0\n")
	tree = filepath.Join(t.TempDir(), "tree")
	for _, argv := range [][]string{
		{"go", "mod", "tidy"}, {"git", "init", "-q"}, {"git", "add", "-A"},
		{"git", "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "base"}, {"git", "worktree", "add", "-q", tree},
	} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GOPROXY="+proxy, "GONOSUMDB=*", "GOFLAGS=-modcacherw", "GOMODCACHE="+filepath.Join(t.TempDir(), "mod"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
	return tree, filepath.Join(repo, ".git", "worktrees", "tree")
}

func writeTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// emptyStore is a new database in the folder data.
func emptyStore(t *testing.T, data string) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(data, "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// libraryEngine has an empty library folder of the machine's and a data folder of its own.
func libraryEngine(t *testing.T, proxy string) *Engine {
	t.Helper()
	data := t.TempDir()
	return &Engine{deps: Deps{Store: emptyStore(t, data), DataDir: data, GoProxy: proxy, Sandbox: sandbox.Spec{
		ExtraROBinds: []sandbox.Bind{{Src: t.TempDir(), Dst: sandbox.GoModules}},
		Env:          map[string]string{"GOMODCACHE": sandbox.GoModules, "GOPROXY": "off"},
	}}}
}

func vet(t *testing.T, spec sandbox.Spec) verify.CommandResult {
	t.Helper()
	res, err := verify.RunFeedback(context.Background(), verify.FeedbackConfig{Spec: spec}, []verify.Argv{{"go", "vet", "./..."}})
	if err != nil {
		t.Fatal(err)
	}
	return res[0]
}

// A task adds a library the machine does not have. The checks run without the network, so AF fetches it first.
func TestChecksHaveTheLibrariesATaskAdds(t *testing.T) {
	proxy := greetProxy(t)
	tree, admin := greetTree(t, proxy)
	e := libraryEngine(t, proxy)
	home := filepath.Join(e.deps.DataDir, "stages", "1", "home")
	spec, fault, err := e.checkSpec(context.Background(), store.Project{}, tree, admin, home, nil)
	if err != nil || fault != "" {
		t.Fatalf("fault %q, err %v", fault, err)
	}
	if spec.Net || spec.Env["GOPROXY"] != "off" {
		t.Errorf("the checks themselves got the network: net %v, GOPROXY %s", spec.Net, spec.Env["GOPROXY"])
	}
	if res := vet(t, spec); res.Failed() {
		t.Errorf("go vet failed: %s", res.Output)
	}
}

// A library that does not exist is the task's fault, and the writer is told which one it is.
func TestALibraryThatDoesNotExistIsNamed(t *testing.T) {
	proxy := greetProxy(t)
	tree, admin := greetTree(t, proxy)
	writeTestFile(t, filepath.Join(tree, "go.mod"), "module shelf\n\ngo 1.21\n\nrequire example.com/greet v1.9.9\n")
	e := libraryEngine(t, proxy)
	_, fault, err := e.checkSpec(context.Background(), store.Project{}, tree, admin, filepath.Join(e.deps.DataDir, "stages", "1", "home"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fault, "example.com/greet@v1.9.9") {
		t.Errorf("fault = %q, want the library's name", fault)
	}
}

// No connection is nobody's fault: the check is repeated later.
func TestNoConnectionIsNotTheTasksFault(t *testing.T) {
	tree, admin := greetTree(t, greetProxy(t))
	e := libraryEngine(t, "http://127.0.0.1:1")
	_, fault, err := e.checkSpec(context.Background(), store.Project{}, tree, admin, filepath.Join(e.deps.DataDir, "stages", "1", "home"), nil)
	if err == nil || fault != "" {
		t.Errorf("fault %q, err %v; want an error to try again after", fault, err)
	}
}
