// Package lint holds agentflow's deterministic, multi-language diff lint.
//
// The lint works only on language-neutral facts: a parser adapter turns a
// source file into a FileFacts value, and every rule is written against
// FileFacts rather than against any language's syntax. A language with no
// adapter is reported as unchecked, never as clean.
package lint

// FileFacts is the language-neutral description of one source file that the
// lint rules consume. Every field is optional; an adapter fills only the facts
// its language can provide.
type FileFacts struct {
	// Path is the repository-relative path of the file the facts came from.
	Path string
	// Language is the adapter that produced the facts, for example "go" or
	// "typescript". Empty when unknown.
	Language string

	// Functions are the functions and methods declared in the file.
	Functions []Function
	// Closures are function literals / closures declared in the file.
	Closures []Closure
	// StringLiterals are the string literals appearing in the file.
	StringLiterals []StringLiteral
	// CallExpressions are the call expressions appearing in the file.
	CallExpressions []CallExpression
	// Controls are the UI controls (buttons, inputs and the like) created in
	// markup or in TypeScript/JavaScript, each with its handler.
	Controls []Control

	// ExportedAliases lists exported alias declarations (one-name-per-thing).
	Aliases         []string
	ExportedAliases []string
	TypeAliases     []string
	// AffixLiterals lists string-literal groups sharing an affix.
	AffixLiterals []string
	// Retries / RetryShapes describe multi-shape retry attempts.
	Retries     []string
	RetryShapes []string
	// GlobalAssignments / PackageGlobals list assignments to globals.
	GlobalAssignments []string
	PackageGlobals    []string
	// StyleAttributes lists inline style attributes.
	StyleAttributes []string
	// Line counts for the file.
	Lines      int
	LineCount  int
	TotalLines int
	FileLines  int
	NLines     int
	// Nested ternary counts.
	NestedTernaryCount int
	NestedTernaries    int
	// Closure-as-argument counts.
	ClosureAsArguments     int
	ClosureAsArgumentCount int
	// Lock discipline issues.
	LockIssues []string
	// Call chains.
	CallChains []string
}

// Function is one declared function or method.
type Function struct {
	// Name is the function's name; empty for anonymous functions, which are
	// recorded as closures instead.
	Name string
	// Receiver is the method receiver, when the language has one.
	Receiver string
	// Parameters are the function's parameters, one entry per parameter, in
	// source order. Each entry is the parameter as written (name and type).
	Parameters []string
	// StartLine and EndLine are the 1-based inclusive line span of the
	// function, including its signature and body.
	StartLine int
	EndLine   int
	// Calls are the names of the functions and methods the function calls.
	Calls []string
	// Arguments holds the argument expressions of the function's single call
	// when it makes exactly one call, in source order. Adapters populate it;
	// rules that need call arguments (such as single-call-wrapper) read it.
	// It is nil when the adapter did not record call arguments or the
	// function makes more than one call.
	Arguments []string
	// Assigned are the variables the function assigns to.
	Assigned []string
}

// Closure is one function literal / closure.
type Closure struct {
	// StartLine and EndLine are the 1-based inclusive line span.
	StartLine int
	EndLine   int
}

// StringLiteral is one string literal.
type StringLiteral struct {
	// Value is the literal's (unquoted) text.
	Value string
	// Length is the length of the literal's value. Adapters fill it from the
	// source; it is kept as a fact so rules need not recompute it.
	Length int
	// Line is the 1-based line on which the literal appears.
	Line int
}

// CallExpression is one call expression.
type CallExpression struct {
	// Callee is the name of the function or method being called.
	Callee string
	// Line is the 1-based line on which the call appears.
	Line int
}

// Control is one UI control created in markup or in TypeScript/JavaScript.
type Control struct {
	// Kind is the control kind, for example "button" or "input".
	Kind string
	// Handler is the handler bound to the control, when one is.
	Handler string
	// Label is the control's visible label or text, when one is.
	Label string
	// Style is an inline style attribute, when present.
	Style string
	// Line is the 1-based line on which the control appears.
	Line int
}

// Extractor turns one source file into language-neutral facts. An adapter for a
// language implements this interface; a language with no adapter is unchecked.
type Extractor interface {
	Extract(path string, src []byte) (FileFacts, error)
}
