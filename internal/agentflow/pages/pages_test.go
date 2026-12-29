package pages

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func sample(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// The resume app of 28 December: over forty routes on the server, and a page that calls none of them. It passed every
// check and every review (UNIFIED-294).
func TestTheResumePageCallsNothing(t *testing.T) {
	routes := Routes(sample(t, "resume-routes.txt"))
	if len(routes) < 30 || !slices.Contains(routes, "GET /api/jobs") {
		t.Fatalf("%d routes: %q", len(routes), routes)
	}
	page := []string{sample(t, "resume-main.txt"), sample(t, "resume-index.txt")}
	if got := Uncalled(routes, page); !slices.Equal(got, routes) {
		t.Errorf("%d of %d routes are not called, and it is all of them", len(got), len(routes))
	}
}

func TestTheResumePageIsStillTheMockup(t *testing.T) {
	if got := MockupLeft(sample(t, "resume-index.txt")); len(got) == 0 || got[0] != 18 {
		t.Errorf("lines %v, want 18: Draft mockup. All names and numbers are made up.", got)
	}
	if got := MockupLeft(sample(t, "resume-main.txt")); len(got) == 0 {
		t.Error("the script says that the real app would do the work, and nobody noticed")
	}
	if got := MockupLeft("// Looks like the accepted mockup.\nload();\n"); len(got) != 0 {
		t.Errorf("a page that works may name its mockup: %v", got)
	}
}

func TestTheResumeTestsNeverRunThePage(t *testing.T) {
	if !OnlyReadsSource(sample(t, "resume-main-test.txt")) {
		t.Error("these tests only look for words in the source")
	}
	runs := "import { start } from './main.js';\nconst html = readFileSync('web/a/index.html', 'utf8');\n"
	if OnlyReadsSource(runs) || OnlyReadsSource("import { add } from './sum.js';\n") || OnlyReadsSource("const data = readFileSync('data.json');\n") {
		t.Error("a test that runs the code may read files too")
	}
}

func TestRoutes(t *testing.T) {
	got := Routes(`mux.HandleFunc("GET /api/jobs", h.list)` + "\n" + `mux.HandleFunc("/api/jobs", notAllowed)` + "\n" + `mux.Handle("PUT /api/jobs/{id}", x)` + "\n" + `say("GET /api/nothing")`)
	if !slices.Equal(got, []string{"GET /api/jobs", "PUT /api/jobs/{id}"}) {
		t.Errorf("got %q", got)
	}
}

func TestIsCalled(t *testing.T) {
	calls := map[string]string{
		"GET /api/jobs":                `fetch('/api/jobs')`,
		"POST /api/jobs":               "fetch(`/api/jobs?x=1`, { method: 'POST' })",
		"PUT /api/jobs/{id}":           "send('PUT', `/api/jobs/${encodeURIComponent(id)}`)",
		"DELETE /api/jobs/{id}":        `send('DELETE', '/api/jobs/' + id)`,
		"GET /api/jobs/{id}/contacts":  `fetch('/api/jobs/' + job.id + '/contacts')`,
		"POST /api/jobs/{id}/unlock":   "post(`/api/jobs/${id}/unlock`)",
		"GET /api/lists/{list}/{item}": "get(`/api/lists/${list}/${item}`)",
	}
	for route, page := range calls {
		if !isCalled(route, page) {
			t.Errorf("%s is called by %s", route, page)
		}
	}
	for route, page := range map[string]string{"GET /api/jobs": "fetch(`/api/jobs/${id}`)", "GET /api/job": `fetch('/api/jobs')`, "PUT /api/jobs/{id}": `fetch('/api/jobs')`} {
		if isCalled(route, page) {
			t.Errorf("%s is not called by %s", route, page)
		}
	}
}

func TestIsPage(t *testing.T) {
	for file, want := range map[string]bool{"web/resume/js/main.ts": true, "web/a/index.html": true, "web/a/App.tsx": true, "web/a/main.test.ts": false,
		"docs/design/resume/mockups/screens.html": false, "web/a/mockups/x.html": false, "internal/a.go": false, "web/a/dist/bundle.js": false} {
		if IsPage(file) != want {
			t.Errorf("%s: %v", file, !want)
		}
	}
}

func TestFaults(t *testing.T) {
	got := Faults("web/resume/index.html", "", sample(t, "resume-index.txt"))
	if len(got) == 0 || got[0].Line != 18 || !strings.Contains(got[0].Text, "mockup") {
		t.Errorf("got %+v", got)
	}
	if got := Faults("web/resume/js/main.test.ts", "", sample(t, "resume-main-test.txt")); len(got) != 1 || !strings.Contains(got[0].Text, "never run the page") {
		t.Errorf("got %+v", got)
	}
	if got := Faults("web/resume/index.html", sample(t, "resume-index.txt"), sample(t, "resume-index.txt")); len(got) != 0 {
		t.Errorf("what was there before is not held against a change: %+v", got)
	}
	if got := Faults("docs/mockups/a.html", "", sample(t, "resume-index.txt")); len(got) != 0 {
		t.Errorf("a mockup is a mockup: %+v", got)
	}
}
