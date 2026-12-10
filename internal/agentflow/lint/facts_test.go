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
		Closures: []Closure{{StartLine: 2, EndLine: 3}},
		StringLiterals: []StringLiteral{{Value: "hello", Length: 5, Line: 2}},
		CallExpressions: []CallExpression{{Callee: "helper", Line: 3}},
		Controls: []Control{{Kind: "button", Handler: "onClick", Label: "Save", Line: 5}},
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
	var e Extractor = TypeScriptExtractor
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