package lint

import "testing"

func TestFileFactsFixture(t *testing.T) {
	facts := FileFacts{
		Path:     "fixture.go",
		Language: "go",
		Functions: []Function{{
			Name:       "doWork",
			Parameters: []string{"x int"},
			StartLine:  1,
			EndLine:    4,
			Calls:      []string{"helper"},
			Assigned:   []string{"y"},
		}},
		Closures:        []Closure{{StartLine: 2, EndLine: 3}},
		StringLiterals:  []StringLiteral{{Value: "hello", Length: 5, Line: 2}},
		CallExpressions: []CallExpression{{Callee: "helper", Line: 3}},
		Controls:        []Control{{Kind: "button", Handler: "onClick", Label: "Save", Line: 5}},
	}
	if len(facts.Functions) != 1 || facts.Functions[0].Name != "doWork" {
		t.Fatalf("functions not recorded: %+v", facts.Functions)
	}
	if len(facts.Closures) != 1 {
		t.Fatalf("closures not recorded: %+v", facts.Closures)
	}
	if len(facts.StringLiterals) != 1 || facts.StringLiterals[0].Length != 5 {
		t.Fatalf("string literals not recorded: %+v", facts.StringLiterals)
	}
	if len(facts.CallExpressions) != 1 || facts.CallExpressions[0].Callee != "helper" {
		t.Fatalf("call expressions not recorded: %+v", facts.CallExpressions)
	}
	if len(facts.Controls) != 1 || facts.Controls[0].Kind != "button" {
		t.Fatalf("controls not recorded: %+v", facts.Controls)
	}
}

// Adapter checks for the TypeScript/TSX/JavaScript adapter.
func TestTSAdapterTypeScript(t *testing.T) {
	src := []byte(`export function foo(x: number): number {
  const y = bar("hello");
  return y;
}
const arrow = (a: any) => { baz(); };
`)
	facts, err := ExtractTypeScript("foo.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Language != "typescript" {
		t.Fatalf("language: %q", facts.Language)
	}
	if len(facts.Functions) < 1 {
		t.Fatalf("expected function, got %+v", facts.Functions)
	}
	if len(facts.Closures) < 1 {
		t.Fatalf("expected closure, got %+v", facts.Closures)
	}
	if len(facts.StringLiterals) != 1 || facts.StringLiterals[0].Value != "hello" {
		t.Fatalf("strings: %+v", facts.StringLiterals)
	}
	if len(facts.CallExpressions) < 1 {
		t.Fatalf("calls: %+v", facts.CallExpressions)
	}
}

func TestTSAdapterTSXControls(t *testing.T) {
	src := []byte(`function Cmp() {
  return <button onClick={handleClick}>Save</button>;
}
`)
	facts, err := ExtractTSX("cmp.tsx", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Controls) != 1 {
		t.Fatalf("controls: %+v", facts.Controls)
	}
	if facts.Controls[0].Kind != "button" || facts.Controls[0].Handler != "handleClick" {
		t.Fatalf("control: %+v", facts.Controls[0])
	}
}

func TestTSAdapterJavaScript(t *testing.T) {
	src := []byte(`function run() { console.log("hi"); }
`)
	facts, err := ExtractJavaScript("run.js", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Functions) != 1 {
		t.Fatalf("funcs: %+v", facts.Functions)
	}
	if len(facts.CallExpressions) < 1 {
		t.Fatalf("calls: %+v", facts.CallExpressions)
	}
}

func TestTSExtractorInterface(t *testing.T) {
	var e Extractor = tsExtractor{language: "typescript"}
	facts, err := e.Extract("x.ts", []byte(`const a = 1;`))
	if err != nil || facts.Language != "typescript" {
		t.Fatalf("extractor: %+v %v", facts, err)
	}
}

// Compile-time check that a type can satisfy Extractor.
type fakeExtractor struct{}

func (fakeExtractor) Extract(path string, src []byte) (FileFacts, error) {
	return FileFacts{Path: path, Language: "fake"}, nil
}

func TestExtractorInterface(t *testing.T) {
	var e Extractor = fakeExtractor{}
	got, err := e.Extract("x", []byte("y"))
	if err != nil || got.Path != "x" {
		t.Fatalf("extractor: %+v %v", got, err)
	}
}

func TestGoAdapterFunctionSpans(t *testing.T) {
	src := []byte("package main\n\nfunc doWork(x int) {\n\ty := helper(\"hello\")\n}\n")
	facts, err := GoAdapter{}.Extract("doWork.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Language != "go" || facts.Path != "doWork.go" {
		t.Fatalf("facts header: %+v", facts)
	}
	if len(facts.Functions) != 1 {
		t.Fatalf("functions: %+v", facts.Functions)
	}
	fn := facts.Functions[0]
	if fn.Name != "doWork" {
		t.Fatalf("name: %q", fn.Name)
	}
	if fn.StartLine != 3 || fn.EndLine != 5 {
		t.Fatalf("span: %d-%d", fn.StartLine, fn.EndLine)
	}
	if len(fn.Parameters) != 1 || fn.Parameters[0] != "x int" {
		t.Fatalf("params: %+v", fn.Parameters)
	}
	if len(fn.Calls) != 1 || fn.Calls[0] != "helper" {
		t.Fatalf("calls: %+v", fn.Calls)
	}
	if len(fn.Assigned) != 1 || fn.Assigned[0] != "y" {
		t.Fatalf("assigned: %+v", fn.Assigned)
	}
	if len(facts.StringLiterals) != 1 || facts.StringLiterals[0].Value != "hello" || facts.StringLiterals[0].Length != 5 || facts.StringLiterals[0].Line != 4 {
		t.Fatalf("strings: %+v", facts.StringLiterals)
	}
	if len(facts.CallExpressions) != 1 || facts.CallExpressions[0].Callee != "helper" || facts.CallExpressions[0].Line != 4 {
		t.Fatalf("callsites: %+v", facts.CallExpressions)
	}
}

func TestGoAdapterClosures(t *testing.T) {
	src := []byte("package main\n\nfunc outer() {\n\t_ = func() { }\n}\n")
	facts, err := GoAdapter{}.Extract("c.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Closures) != 1 {
		t.Fatalf("closures: %+v", facts.Closures)
	}
	if facts.Closures[0].StartLine != 4 || facts.Closures[0].EndLine != 4 {
		t.Fatalf("closure span: %+v", facts.Closures[0])
	}
}

func TestGoAdapterMethodReceiver(t *testing.T) {
	src := []byte("package main\n\ntype T struct{}\n\nfunc (t *T) M(x int) int { return x }\n")
	facts, err := GoAdapter{}.Extract("m.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Functions) != 1 {
		t.Fatalf("funcs: %+v", facts.Functions)
	}
	fn := facts.Functions[0]
	if fn.Name != "M" || fn.Receiver != "t *T" {
		t.Fatalf("method: %+v", fn)
	}
	if fn.StartLine != 5 || fn.EndLine != 5 {
		t.Fatalf("span: %d-%d", fn.StartLine, fn.EndLine)
	}
}
