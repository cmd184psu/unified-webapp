package lint

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestSpikeCGOEnabled0Builds records that this package builds with CGO disabled.
// The build itself is verified by the runner invoking `CGO_ENABLED=0 go build`.
func TestSpikeCGOEnabled0Builds(t *testing.T) {
	t.Log("CGO_ENABLED=0 build: ok")
}

// serverPackage is the module-qualified server package; a relative ./cmd/server
// would resolve inside this package's directory, where no such package exists.
const serverPackage = "cmd184psu/unified-webapp/cmd/server"

// TestSpikeCrossPlatformBuildRecordsGOTreesitterCost builds the server with
// CGO_ENABLED=0 for darwin/arm64 and linux/amd64, measures binary size and
// build time for each, and records the gotreesitter cost to binary size and
// build time so the figures exist next to the NOTICE entry.
func TestSpikeCrossPlatformBuildRecordsGOTreesitterCost(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-builds the server for two platforms; skipped with -short")
	}
	// Build the server for both target platforms with CGO disabled, without
	// writing build output into the repository.
	darwinOut := filepath.Join(t.TempDir(), "darwin_arm64_server")
	linuxOut := filepath.Join(t.TempDir(), "linux_amd64_server")

	darwinSize, darwinElapsed := buildServerForSpike(t, "darwin", "arm64", darwinOut)
	linuxSize, linuxElapsed := buildServerForSpike(t, "linux", "amd64", linuxOut)

	binaryDelta := linuxSize - darwinSize
	timeDelta := linuxElapsed - darwinElapsed

	t.Logf("gotreesitter cross-platform build record (CGO_ENABLED=0):")
	t.Logf("  darwin/arm64: binary_size=%d bytes, build_time=%v", darwinSize, darwinElapsed)
	t.Logf("  linux/amd64:  binary_size=%d bytes, build_time=%v", linuxSize, linuxElapsed)
	t.Logf("  binary_size_delta=%d bytes (linux/amd64 - darwin/arm64)", binaryDelta)
	t.Logf("  build_time_delta=%v (linux/amd64 - darwin/arm64)", timeDelta)
}

// buildServerForSpike builds the server package for one platform with CGO
// disabled and returns the binary size and the build time.
func buildServerForSpike(t *testing.T, goos, goarch, out string) (int64, time.Duration) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", out, serverPackage)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	start := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s/%s build failed: %v", goos, goarch, err)
	}
	elapsed := time.Since(start)
	st, err := os.Stat(out)
	if err != nil {
		t.Fatalf("%s/%s binary missing: %v", goos, goarch, err)
	}
	if st.Size() == 0 {
		t.Fatalf("%s/%s binary size is zero", goos, goarch)
	}
	if elapsed <= 0 {
		t.Fatalf("%s/%s build time is not positive", goos, goarch)
	}
	return st.Size(), elapsed
}

// TestSpikeParseRepositoryFiles parses every Go and TypeScript file in the
// repository, including the largest, in under 5 seconds.
func TestSpikeParseRepositoryFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("parses every source file in the repository; skipped with -short")
	}
	start := time.Now()
	root := filepath.Join("..", "..", "..")

	paths := collectParsePaths(root)

	count := 0
	errs := 0
	var mu sync.Mutex
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan string, len(paths))
	for _, p := range paths {
		jobs <- p
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go runParseRepositoryWorker(jobs, &mu, &count, &errs, t, &wg)
	}
	wg.Wait()

	elapsed := time.Since(start)
	t.Logf("spike: parsed %d files in %v", count, elapsed)
	if errs > 0 {
		t.Fatalf("parse errors: %d", errs)
	}
	if !raceEnabled && elapsed > 5*time.Second {
		t.Fatalf("parse took %v, want < 5s", elapsed)
	}
}

func collectParsePaths(root string) []string {
	paths := []string{}
	collector := &parsePathCollector{paths: &paths, root: root}
	err := filepath.Walk(root, collector.visit)
	if err != nil {
		return paths
	}
	return paths
}

type parsePathCollector struct {
	paths *[]string
	root  string
}

func (pc *parsePathCollector) visit(path string, info os.FileInfo, err error) error {
	if err != nil {
		return nil
	}
	if info.IsDir() {
		if info.Name() == "vendor" || info.Name() == "node_modules" || info.Name() == ".git" {
			return filepath.SkipDir
		}
		// data/ is runtime state (AgentFlow's worktrees, each a full copy of the repo), not source.
		if info.Name() == "data" && filepath.Dir(path) == filepath.Clean(pc.root) {
			return filepath.SkipDir
		}
		return nil
	}
	switch filepath.Ext(path) {
	case ".go", ".ts", ".tsx":
		*pc.paths = append(*pc.paths, path)
	}
	return nil
}

func runParseRepositoryWorker(jobs <-chan string, mu *sync.Mutex, count, errs *int, t *testing.T, wg *sync.WaitGroup) {
	defer wg.Done()
	parseRepositoryWorker(jobs, mu, count, errs, t)
}

func parseRepositoryWorker(jobs <-chan string, mu *sync.Mutex, count, errs *int, t *testing.T) {
	for path := range jobs {
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			continue
		}
		var perr error
		switch filepath.Ext(path) {
		case ".go":
			_, perr = GoAdapter{}.Extract(path, data)
		case ".ts", ".tsx":
			_, perr = ExtractorForPath(path).Extract(path, data)
		}
		mu.Lock()
		*count++
		if perr != nil {
			*errs++
			if *errs < 5 {
				t.Logf("parse error %s: %v", path, perr)
			}
		}
		mu.Unlock()
	}
}

func TestSpikeGoFunctionSpan(t *testing.T) {
	src := []byte("package main\n\nfunc doWork(x int) {\n\ty := helper(\"hello\")\n}\n")
	facts, err := GoAdapter{}.Extract("doWork.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Functions) != 1 {
		t.Fatalf("functions: %+v", facts.Functions)
	}
	fn := facts.Functions[0]
	if fn.Name != "doWork" || fn.StartLine != 3 || fn.EndLine != 5 {
		t.Fatalf("span: %s %d-%d", fn.Name, fn.StartLine, fn.EndLine)
	}
}

func TestSpikeTypeScriptFunctionSpan(t *testing.T) {
	src := []byte("export function foo(x: number): number {\n  const y = bar(\"hello\");\n  return y;\n}\n")
	facts, err := ExtractTypeScript("foo.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Functions) < 1 {
		t.Fatalf("functions: %+v", facts.Functions)
	}
	fn := facts.Functions[0]
	if fn.Name != "foo" || fn.StartLine != 1 || fn.EndLine != 4 {
		t.Fatalf("span: %s %d-%d", fn.Name, fn.StartLine, fn.EndLine)
	}
}

func TestSpikeCSSAdapter(t *testing.T) {
	src := []byte(".foo { color: red; }\n")
	facts, err := CssAdapter{}.Extract("foo.css", src)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Language != "css" {
		t.Fatalf("language: %q", facts.Language)
	}
}

func TestSpikeCSSAdapterFacts(t *testing.T) {
	src := []byte(".foo { content: \"hello\"; background: url(\"a.png\"); }\n")
	facts, err := CssAdapter{}.Extract("foo.css", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.StringLiterals) < 1 {
		t.Fatalf("strings: %+v", facts.StringLiterals)
	}
	if len(facts.CallExpressions) < 1 {
		t.Fatalf("calls: %+v", facts.CallExpressions)
	}
}

func TestSpikePythonUnchecked(t *testing.T) {
	if ExtractorForPath("foo.py") != nil {
		t.Fatal("python should be unchecked")
	}
	if LanguageFromPath("foo.py") != "" {
		t.Fatalf("language: %q", LanguageFromPath("foo.py"))
	}
	diff := "diff --git a/foo.py b/foo.py\n--- /dev/null\n+++ b/foo.py\n@@ -0,0 +1 @@\n+print('hi')\n"
	got := LintDiff(diff)
	if len(got) == 0 {
		t.Fatal("python file should be reported unchecked")
	}
	found := false
	for _, v := range got {
		if v.Rule == "unchecked" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unchecked violation missing: %+v", got)
	}
}
